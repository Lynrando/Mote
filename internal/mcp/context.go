package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

const (
	defaultContextPackChars = 12000
	minContextPackChars     = 1000
	maxContextPackChars     = 48000
)

type contextPackMemory struct {
	ID      string   `json:"id"`
	ShortID string   `json:"short_id"`
	Title   string   `json:"title"`
	Kind    string   `json:"kind"`
	Project string   `json:"project,omitempty"`
	Status  string   `json:"status"`
	Pinned  bool     `json:"pinned,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Content string   `json:"content,omitempty"`
}

type contextPackNote struct {
	ID             string   `json:"id"`
	ShortID        string   `json:"short_id"`
	Title          string   `json:"title"`
	FolderPath     string   `json:"folder_path,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	MatchedHeading string   `json:"matched_heading,omitempty"`
	Snippet        string   `json:"snippet,omitempty"`
	Excerpt        string   `json:"excerpt,omitempty"`
	Content        string   `json:"content,omitempty"`
	UpdatedAt      int64    `json:"updated_at"`
}

type contextPackSkill struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type contextPackResponse struct {
	Query       string              `json:"query,omitempty"`
	Project     string              `json:"project,omitempty"`
	Folder      string              `json:"folder,omitempty"`
	BudgetChars int                 `json:"budget_chars"`
	UsedChars   int                 `json:"used_chars"`
	Memories    []contextPackMemory `json:"memories"`
	Notes       []contextPackNote   `json:"notes"`
	Skills      []contextPackSkill  `json:"skills"`
}

func truncateRunes(s string, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		return s, false
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s, false
	}
	if maxRunes <= 1 {
		return string(r[:maxRunes]), true
	}
	return strings.TrimSpace(string(r[:maxRunes-1])) + "…", true
}

func (e *Engine) handleGetContextPack(ctx context.Context, reqID json.RawMessage, rawArgs json.RawMessage) *RPCResponse {
	var args struct {
		Query    string `json:"query"`
		Project  string `json:"project"`
		Folder   string `json:"folder"`
		MaxChars int    `json:"max_chars"`
		Hidden   string `json:"hidden"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return errorResp(reqID, ErrCodeInvalidParams, err.Error())
	}
	vis, err := parseMCPVisibility(args.Hidden)
	if err != nil {
		return errorResp(reqID, ErrCodeInvalidParams, err.Error())
	}

	budget := args.MaxChars
	if budget <= 0 {
		budget = defaultContextPackChars
	}
	if budget < minContextPackChars {
		budget = minContextPackChars
	}
	if budget > maxContextPackChars {
		budget = maxContextPackChars
	}

	query := strings.TrimSpace(args.Query)
	project := strings.TrimSpace(args.Project)
	folder := strings.TrimSpace(args.Folder)

	used := 0
	memBudget := int(float64(budget) * 0.35)
	skillBudget := int(float64(budget) * 0.12)

	// 1. Memories (Pinned rules + project/query high-relevance active memories)
	memories := make([]contextPackMemory, 0, 8)
	if memRes, mErr := e.ops.RecallMemories(ctx, noteops.RecallMemoriesInput{
		Query:   query,
		Project: project,
		Limit:   12,
	}); mErr == nil && memRes != nil {
		memUsed := 0
		for _, m := range memRes.Items {
			body := strings.TrimSpace(m.Content)
			if body == "" {
				body = strings.TrimSpace(m.Excerpt)
			}
			body, _ = truncateRunes(body, 420)
			cost := len([]rune(m.Title)) + len([]rune(body)) + 48
			if len(memories) > 0 && memUsed+cost > memBudget {
				break
			}
			memories = append(memories, contextPackMemory{
				ID:      m.ID,
				ShortID: m.ShortID,
				Title:   m.Title,
				Kind:    m.Kind,
				Project: m.Project,
				Status:  m.Status,
				Pinned:  m.Pinned,
				Tags:    m.Tags,
				Content: body,
			})
			memUsed += cost
		}
		used += memUsed
	}

	// 2. Skills (lightweight metadata summaries only; never dump full SKILL.md bodies)
	skills := make([]contextPackSkill, 0, 6)
	if skillRes, sErr := e.ops.ListSkills(ctx, ""); sErr == nil && skillRes != nil {
		terms := strings.Fields(strings.ToLower(query + " " + project))
		skillUsed := 0
		for _, sk := range skillRes.Skills {
			if !sk.Enabled {
				continue
			}
			if len(terms) > 0 {
				hay := strings.ToLower(sk.Slug + " " + sk.Name + " " + sk.Description)
				matched := false
				for _, t := range terms {
					if len(t) >= 2 && strings.Contains(hay, t) {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
			desc, _ := truncateRunes(strings.TrimSpace(sk.Description), 180)
			cost := len([]rune(sk.Slug)) + len([]rune(desc)) + 24
			if len(skills) > 0 && (skillUsed+cost > skillBudget || len(skills) >= 6) {
				break
			}
			skills = append(skills, contextPackSkill{
				Slug:        sk.Slug,
				Name:        sk.Name,
				Description: desc,
			})
			skillUsed += cost
		}
		used += skillUsed
	}

	// 3. Notes (Hybrid search hits with heading-sliced excerpts for top matches, compact summaries for rest)
	noteBudget := budget - used
	if noteBudget < 400 {
		noteBudget = 400
	}
	notes := make([]contextPackNote, 0, 8)
	var listRes *noteops.NoteListResult
	if query != "" {
		listRes, err = e.ops.SearchNotes(ctx, noteops.SearchNotesInput{
			Query:      query,
			Mode:       noteops.SearchModeHybrid,
			Folder:     folder,
			Visibility: vis,
			Limit:      8,
		})
	} else {
		listRes, err = e.ops.ListNotes(ctx, noteops.ListNotesInput{
			Folder:     folder,
			Visibility: vis,
			Limit:      8,
		})
	}
	if err != nil {
		return toolResp(reqID, nil, err)
	}
	if listRes != nil {
		noteUsed := 0
		perDetailCap := max(600, noteBudget/3)
		for idx, sum := range listRes.Notes {
			item := contextPackNote{
				ID:             sum.ID,
				ShortID:        sum.ShortID,
				Title:          sum.Title,
				FolderPath:     sum.FolderPath,
				Tags:           sum.Tags,
				MatchedHeading: sum.MatchedHeading,
				Snippet:        sum.Snippet,
				UpdatedAt:      sum.UpdatedAt,
			}
			if idx < 3 && noteUsed+200 < noteBudget {
				if detail, gErr := e.ops.GetNote(ctx, sum.ID); gErr == nil && detail != nil {
					rem := noteBudget - noteUsed - 80
					capLen := min(perDetailCap, rem)
					if capLen >= 160 {
						src := strings.TrimSpace(detail.Markdown)
						if sum.MatchedHeading != "" {
							if sec, _, ok := noteops.SliceMarkdownSection(src, sum.MatchedHeading); ok && sec != "" {
								src = sec
							}
						}
						if src != "" {
							item.Content, _ = truncateRunes(src, capLen)
						}
					}
				}
			}
			if item.Content == "" && item.Snippet == "" {
				item.Excerpt = sum.Excerpt
			}
			cost := len([]rune(item.Title)) + len([]rune(item.Content)) + len([]rune(item.Snippet)) + len([]rune(item.Excerpt)) + 64
			if len(notes) > 0 && noteUsed+cost > noteBudget {
				break
			}
			notes = append(notes, item)
			noteUsed += cost
		}
		used += noteUsed
	}

	return toolResp(reqID, contextPackResponse{
		Query:       query,
		Project:     project,
		Folder:      folder,
		BudgetChars: budget,
		UsedChars:   used,
		Memories:    memories,
		Notes:       notes,
		Skills:      skills,
	}, nil)
}

type compactNoteResponse struct {
	ID               string                        `json:"id"`
	ShortID          string                        `json:"short_id"`
	Title            string                        `json:"title"`
	FolderID         *string                       `json:"folder_id,omitempty"`
	FolderPath       string                        `json:"folder_path,omitempty"`
	DatabaseID       *string                       `json:"database_id,omitempty"`
	DatabaseName     string                        `json:"database_name,omitempty"`
	Tags             []string                      `json:"tags"`
	Pinned           bool                          `json:"pinned"`
	Hidden           bool                          `json:"hidden"`
	EffectiveHidden  bool                          `json:"effective_hidden"`
	CreatedAt        int64                         `json:"created_at"`
	UpdatedAt        int64                         `json:"updated_at"`
	View             string                        `json:"view"`
	Properties       map[string]any                `json:"properties,omitempty"`
	Headings         []noteops.NoteHeading         `json:"headings,omitempty"`
	MatchedHeading   string                        `json:"matched_heading,omitempty"`
	SectionNotFound  bool                          `json:"section_not_found,omitempty"`
	Markdown         string                        `json:"markdown,omitempty"`
	ContentJSON      json.RawMessage               `json:"content_json,omitempty"`
	Blocks           []noteops.DocumentBlockDTO      `json:"blocks,omitempty"`
	BlockCount       int                             `json:"block_count,omitempty"`
	TotalChars       int                             `json:"total_chars"`
	Truncated        bool                            `json:"truncated,omitempty"`
	Backlinks        *[]noteops.BacklinkItem         `json:"backlinks,omitempty"`
	Outlinks         *[]noteops.OutlinkItem          `json:"outlinks,omitempty"`
	UnlinkedMentions *noteops.UnlinkedMentionsResult `json:"unlinked_mentions,omitempty"`
	Comments         []model.CommentThread         `json:"comments,omitempty"`
}

func (e *Engine) handleGetNoteProgressive(ctx context.Context, reqID json.RawMessage, rawArgs json.RawMessage) *RPCResponse {
	var args struct {
		ID              string `json:"id"`
		NoteID          string `json:"note_id"`
		View            string `json:"view"`
		Heading         string `json:"heading"`
		MaxChars        int    `json:"max_chars"`
		IncludeLinks    *bool  `json:"include_links"`
		IncludeUnlinked bool   `json:"include_unlinked"`
		IncludeComments bool   `json:"include_comments"`
		Hidden          string `json:"hidden"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return errorResp(reqID, ErrCodeInvalidParams, err.Error())
	}
	ref := firstNonEmptyMCP(args.ID, args.NoteID)
	if ref == "" {
		return errorResp(reqID, ErrCodeInvalidParams, "id is required")
	}
	vis, err := parseMCPVisibility(args.Hidden)
	if err != nil {
		return errorResp(reqID, ErrCodeInvalidParams, err.Error())
	}

	view := strings.ToLower(strings.TrimSpace(args.View))
	if view == "" {
		view = "markdown"
	}
	switch view {
	case "markdown", "outline", "blocks", "full":
	default:
		return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("invalid view %q (expected markdown, outline, blocks, or full)", view))
	}

	detail, err := e.ops.GetNote(ctx, ref)
	if err != nil {
		return toolResp(reqID, nil, err)
	}

	if view == "full" && strings.TrimSpace(args.Heading) == "" && args.MaxChars <= 0 && !args.IncludeUnlinked && !args.IncludeComments {
		return toolResp(reqID, detail, nil)
	}

	includeLinks := true
	if args.IncludeLinks != nil {
		includeLinks = *args.IncludeLinks
	}

	headings := noteops.ExtractMarkdownHeadings(detail.Markdown)
	totalChars := len([]rune(detail.Markdown))

	out := compactNoteResponse{
		ID:              detail.ID,
		ShortID:         detail.ShortID,
		Title:           detail.Title,
		FolderID:        detail.FolderID,
		FolderPath:      detail.FolderPath,
		DatabaseID:      detail.DatabaseID,
		DatabaseName:    detail.DatabaseName,
		Tags:            detail.Tags,
		Pinned:          detail.Pinned,
		Hidden:          detail.Hidden,
		EffectiveHidden: detail.EffectiveHidden,
		CreatedAt:       detail.CreatedAt,
		UpdatedAt:       detail.UpdatedAt,
		View:            view,
		Properties:      detail.Properties,
		Headings:        headings,
		TotalChars:      totalChars,
	}

	switch view {
	case "outline":
		// Metadata + headings only; omits note body to minimize tokens.
	case "blocks":
		if blkRes, bErr := e.ops.ListNoteBlocks(ctx, detail.ID); bErr == nil && blkRes != nil {
			out.Blocks = blkRes.Blocks
			out.BlockCount = blkRes.BlockCount
		}
	default: // "markdown" (or "full" with slicing/extras)
		md := detail.Markdown
		if hq := strings.TrimSpace(args.Heading); hq != "" {
			if sec, matched, ok := noteops.SliceMarkdownSection(detail.Markdown, hq); ok {
				md = sec
				out.MatchedHeading = matched
			} else {
				md = ""
				out.SectionNotFound = true
			}
		}
		if args.MaxChars > 0 && md != "" {
			md, out.Truncated = truncateRunes(md, args.MaxChars)
		}
		out.Markdown = md
		if view == "full" {
			out.ContentJSON = detail.ContentJSON
		}
	}

	if includeLinks {
		var bls []noteops.BacklinkItem
		var ols []noteops.OutlinkItem
		if blRes, bErr := e.ops.GetBacklinksWithVisibility(ctx, detail.ID, vis); bErr == nil && blRes != nil {
			bls = blRes.Backlinks
			ols = blRes.Outlinks
		} else {
			bls = detail.Backlinks
			ols = detail.Outlinks
		}
		if bls == nil {
			bls = []noteops.BacklinkItem{}
		}
		if ols == nil {
			ols = []noteops.OutlinkItem{}
		}
		out.Backlinks = &bls
		out.Outlinks = &ols
	}
	if args.IncludeUnlinked {
		if um, uErr := e.ops.GetUnlinkedMentionsResult(ctx, detail.ID, vis); uErr == nil {
			out.UnlinkedMentions = um
		}
	}
	if args.IncludeComments {
		if ths, cErr := e.ops.ListComments(ctx, detail.ID, "open"); cErr == nil {
			out.Comments = ths
		}
	}

	return toolResp(reqID, out, nil)
}

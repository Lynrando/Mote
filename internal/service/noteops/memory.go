package noteops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	memoryFenceStart = "<!-- mote:memory:start -->"
	memoryFenceEnd   = "<!-- mote:memory:end -->"
)

// MemoryItem is a structured view over one record inside Mote's built-in Memory System Collection.
type MemoryItem struct {
	ID           string   `json:"id"`
	ShortID      string   `json:"short_id"`
	Title        string   `json:"title"`
	Content      string   `json:"content,omitempty"`
	Excerpt      string   `json:"excerpt"`
	Kind         string   `json:"kind"`
	Scope        string   `json:"scope"`
	Project      string   `json:"project,omitempty"`
	SourceAgent  string   `json:"source_agent"`
	Status       string   `json:"status"`
	Confidence   string   `json:"confidence"`
	Pinned       bool     `json:"pinned"`
	LastVerified string   `json:"last_verified,omitempty"`
	ExternalRef  string   `json:"external_ref,omitempty"`
	Tags         []string `json:"tags"`
	Score        float64  `json:"score,omitempty"`
	Deduplicated bool     `json:"deduplicated,omitempty"`
	CreatedAt    int64    `json:"created_at"`
	UpdatedAt    int64    `json:"updated_at"`
}

// ListMemoriesInput filters the unified Memory Collection.
type ListMemoriesInput struct {
	Kind        string `json:"kind,omitempty"`
	Scope       string `json:"scope,omitempty"`
	Project     string `json:"project,omitempty"`
	SourceAgent string `json:"source_agent,omitempty"`
	Status      string `json:"status,omitempty"`
	PinnedOnly  bool   `json:"pinned_only,omitempty"`
	Query       string `json:"query,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Offset      int    `json:"offset,omitempty"`
}

// ListMemoriesResult wraps filtered Memory entries.
type ListMemoriesResult struct {
	Items        []MemoryItem `json:"items"`
	Total        int          `json:"total"`
	CollectionID string       `json:"collection_id"`
}

// RecallMemoriesInput runs relevance-weighted cross-agent recall over Active memories.
type RecallMemoriesInput struct {
	Query   string `json:"query,omitempty"`
	Project string `json:"project,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

// RememberInput creates (or updates on dedup match) a structured Memory entry.
type RememberInput struct {
	Title        string   `json:"title"`
	Content      string   `json:"content,omitempty"`
	Kind         string   `json:"kind,omitempty"`         // preference | fact | decision | project | workflow | person | rule
	Scope        string   `json:"scope,omitempty"`        // global | project | temporary
	Project      string   `json:"project,omitempty"`
	SourceAgent  string   `json:"source_agent,omitempty"` // manual | claude | cursor | codex | agy | opencode | other
	Status       string   `json:"status,omitempty"`       // active | needs_review | superseded | archived
	Confidence   string   `json:"confidence,omitempty"`   // high | medium | low
	Pinned       bool     `json:"pinned,omitempty"`
	LastVerified string   `json:"last_verified,omitempty"`
	ExternalRef  string   `json:"external_ref,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	ForceNew     bool     `json:"force_new,omitempty"`
}

// UpdateMemoryInput patches fields on an existing Memory entry.
type UpdateMemoryInput struct {
	Title        *string  `json:"title,omitempty"`
	Content      *string  `json:"content,omitempty"`
	Kind         *string  `json:"kind,omitempty"`
	Scope        *string  `json:"scope,omitempty"`
	Project      *string  `json:"project,omitempty"`
	SourceAgent  *string  `json:"source_agent,omitempty"`
	Status       *string  `json:"status,omitempty"`
	Confidence   *string  `json:"confidence,omitempty"`
	Pinned       *bool    `json:"pinned,omitempty"`
	LastVerified *string  `json:"last_verified,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	SetTags      bool     `json:"set_tags,omitempty"`
}

// ImportExternalMemoriesInput pulls memories from external AI agent directories/files into Mote.
type ImportExternalMemoriesInput struct {
	From            []string `json:"from,omitempty"` // claude | cursor | codex | agy | all
	CustomPath      string   `json:"custom_path,omitempty"`
	MarkNeedsReview bool     `json:"mark_needs_review,omitempty"`
	DryRun          bool     `json:"dry_run,omitempty"`
	HomeDirOverride string   `json:"-"`
}

// ImportExternalMemoriesResult summarizes deduplicated external memory imports.
type ImportExternalMemoriesResult struct {
	DryRun       bool     `json:"dry_run"`
	ScannedFiles int      `json:"scanned_files"`
	Imported     int      `json:"imported"`
	Updated      int      `json:"updated"`
	Skipped      int      `json:"skipped"`
	Sources      []string `json:"sources"`
	Errors       []string `json:"errors,omitempty"`
}

// ExportMemoriesInput compiles Active/Pinned memories into fenced blocks in external agent rule files.
type ExportMemoriesInput struct {
	Targets         []string `json:"targets,omitempty"` // claude | codex | cursor | agy | all
	FilePath        string   `json:"file_path,omitempty"`
	Project         string   `json:"project,omitempty"`
	PinnedOnly      bool     `json:"pinned_only,omitempty"`
	DryRun          bool     `json:"dry_run,omitempty"`
	HomeDirOverride string   `json:"-"`
}

// ExportMemoryTargetResult reports one fenced export target.
type ExportMemoryTargetResult struct {
	Target string `json:"target"`
	Path   string `json:"path"`
	Status string `json:"status"` // updated | up_to_date | would_update | error
	Count  int    `json:"count"`
	Error  string `json:"error,omitempty"`
}

// ExportMemoriesResult summarizes fenced memory exports.
type ExportMemoriesResult struct {
	DryRun   bool                       `json:"dry_run"`
	Markdown string                     `json:"markdown"`
	Results  []ExportMemoryTargetResult `json:"results"`
}

func memoryPropString(ws *workspaceSnapshot, noteID, propID string) string {
	for _, pv := range ws.valsByNote[noteID] {
		if pv.DeletedAt != nil || pv.PropertyID != propID {
			continue
		}
		raw := strings.TrimSpace(pv.ValueJSON)
		if raw == "" || raw == "null" {
			return ""
		}
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return strings.TrimSpace(s)
		}
		return strings.Trim(raw, `"`)
	}
	return ""
}

func memoryPropBool(ws *workspaceSnapshot, noteID, propID string) bool {
	for _, pv := range ws.valsByNote[noteID] {
		if pv.DeletedAt != nil || pv.PropertyID != propID {
			continue
		}
		raw := strings.TrimSpace(pv.ValueJSON)
		return raw == "true" || raw == "1"
	}
	return false
}

func buildMemoryItemFromWS(ws *workspaceSnapshot, n model.Note, includeBody bool) MemoryItem {
	kind := memoryPropString(ws, n.ID, model.SysMemoryPropKindID)
	if kind == "" {
		kind = "fact"
	}
	scope := memoryPropString(ws, n.ID, model.SysMemoryPropScopeID)
	if scope == "" {
		scope = "global"
	}
	agent := memoryPropString(ws, n.ID, model.SysMemoryPropSourceAgentID)
	if agent == "" {
		agent = "manual"
	}
	status := memoryPropString(ws, n.ID, model.SysMemoryPropStatusID)
	if status == "" {
		status = "active"
	}
	conf := memoryPropString(ws, n.ID, model.SysMemoryPropConfidenceID)
	if conf == "" {
		conf = "high"
	}
	item := MemoryItem{
		ID:           n.ID,
		ShortID:      ws.uniqueShortID(n.ID),
		Title:        n.Title,
		Excerpt:      n.Excerpt,
		Kind:         kind,
		Scope:        scope,
		Project:      memoryPropString(ws, n.ID, model.SysMemoryPropProjectID),
		SourceAgent:  agent,
		Status:       status,
		Confidence:   conf,
		Pinned:       memoryPropBool(ws, n.ID, model.SysMemoryPropPinnedID) || bool(n.Pinned),
		LastVerified: memoryPropString(ws, n.ID, model.SysMemoryPropLastVerifiedID),
		ExternalRef:  memoryPropString(ws, n.ID, model.SysMemoryPropExternalRefID),
		Tags:         ws.noteTagLabels(n.ID),
		CreatedAt:    n.CreatedAt,
		UpdatedAt:    n.UpdatedAt,
	}
	if includeBody {
		item.Content = strings.TrimSpace(n.PlainText)
	}
	return item
}

func normalizeMemoryOption(raw, def string, allowed []string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	v = strings.ReplaceAll(v, " ", "_")
	if v == "claude_code" {
		v = "claude"
	}
	if v == "antigravity" {
		v = "agy"
	}
	for _, a := range allowed {
		if v == a {
			return a
		}
	}
	return def
}

// ListMemories returns filtered records from Mote's built-in Memory Collection.
func (s *Service) ListMemories(ctx context.Context, in ListMemoriesInput) (*ListMemoriesResult, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return nil, err
	}

	kindF := strings.ToLower(strings.TrimSpace(in.Kind))
	scopeF := strings.ToLower(strings.TrimSpace(in.Scope))
	projF := strings.ToLower(strings.TrimSpace(in.Project))
	agentF := normalizeMemoryOption(in.SourceAgent, "", []string{"manual", "claude", "cursor", "codex", "agy", "opencode", "other"})
	statusF := strings.ToLower(strings.TrimSpace(in.Status))
	q := strings.ToLower(strings.TrimSpace(in.Query))

	var matched []MemoryItem
	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || *n.DatabaseID != model.SysCollectionMemoryID {
			continue
		}
		item := buildMemoryItemFromWS(ws, n, true)
		if kindF != "" && !strings.EqualFold(item.Kind, kindF) {
			continue
		}
		if scopeF != "" && !strings.EqualFold(item.Scope, scopeF) {
			continue
		}
		if projF != "" && !strings.Contains(strings.ToLower(item.Project), projF) {
			continue
		}
		if agentF != "" && !strings.EqualFold(item.SourceAgent, agentF) {
			continue
		}
		if statusF != "" && statusF != "all" && !strings.EqualFold(item.Status, statusF) {
			continue
		}
		if in.PinnedOnly && !item.Pinned {
			continue
		}
		if q != "" {
			hay := strings.ToLower(item.Title + "\n" + item.Content + "\n" + item.Project + "\n" + strings.Join(item.Tags, " "))
			if !strings.Contains(hay, q) {
				qFields := strings.Fields(q)
				allHit := len(qFields) > 1
				for _, f := range qFields {
					if !strings.Contains(hay, f) {
						allHit = false
						break
					}
				}
				if !allHit {
					continue
				}
			}
		}
		matched = append(matched, item)
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].Pinned != matched[j].Pinned {
			return matched[i].Pinned
		}
		if matched[i].UpdatedAt != matched[j].UpdatedAt {
			return matched[i].UpdatedAt > matched[j].UpdatedAt
		}
		return matched[i].ID > matched[j].ID
	})

	total := len(matched)
	limit, offset := clampPagination(in.Limit, in.Offset)
	if in.Limit <= 0 {
		limit = 100
	}
	start := min(offset, total)
	end := min(offset+limit, total)

	return &ListMemoriesResult{
		Items:        matched[start:end],
		Total:        total,
		CollectionID: model.SysCollectionMemoryID,
	}, nil
}

// RecallMemories ranks Active memories by multilingual (CJK + Latin) hybrid FTS5 + TF-IDF
// cosine similarity, exact/token coverage, project context, pinned priority, confidence, and recency.
func (s *Service) RecallMemories(ctx context.Context, in RecallMemoriesInput) (*ListMemoriesResult, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	all, err := s.ListMemories(ctx, ListMemoriesInput{
		Kind:  in.Kind,
		Limit: 1000,
	})
	if err != nil {
		return nil, err
	}

	candidates := make([]MemoryItem, 0, len(all.Items))
	candByID := make(map[string]struct{}, len(all.Items))
	for _, it := range all.Items {
		if it.Status == "archived" || it.Status == "superseded" {
			continue
		}
		candidates = append(candidates, it)
		candByID[it.ID] = struct{}{}
	}
	if len(candidates) == 0 {
		return &ListMemoriesResult{
			Items:        []MemoryItem{},
			Total:        0,
			CollectionID: model.SysCollectionMemoryID,
		}, nil
	}

	rawQuery := strings.TrimSpace(in.Query)
	qLower := strings.ToLower(rawQuery)
	proj := strings.ToLower(strings.TrimSpace(in.Project))
	nowMs := s.nowMs()

	recencyBoost := func(updatedAt int64, maxBoost float64) float64 {
		ageDays := 0.0
		if nowMs > updatedAt && updatedAt > 0 {
			ageDays = float64(nowMs-updatedAt) / (1000.0 * 60.0 * 60.0 * 24.0)
		}
		return maxBoost / (1.0 + ageDays/30.0)
	}

	scored := make([]MemoryItem, 0, len(candidates))

	if rawQuery == "" {
		// Pure context-pack recall (no query): prioritize project-matched, pinned, global, and high-confidence memories.
		for _, it := range candidates {
			score := 0.0
			if it.Pinned {
				score += 15
			}
			switch it.Confidence {
			case "high":
				score += 6
			case "medium":
				score += 2
			}
			itProj := strings.ToLower(strings.TrimSpace(it.Project))
			if proj != "" {
				if itProj == proj {
					score += 35
				} else if itProj != "" && (strings.Contains(itProj, proj) || strings.Contains(proj, itProj)) {
					score += 22
				} else if it.Scope == "global" {
					score += 10
				} else if it.Scope == "project" && itProj != "" {
					score -= 15
				}
			} else if it.Scope == "global" {
				score += 8
			}
			if proj != "" && score < 0 {
				continue
			}
			score += recencyBoost(it.UpdatedAt, 2.0)
			it.Score = math.Round(score*100) / 100
			scored = append(scored, it)
		}
	} else {
		tokens := db.TokenizeHybridQuery(rawQuery)
		if len(tokens) == 0 {
			tokens = strings.Fields(qLower)
		}

		// Optional SQLite FTS5 BM25 recall signal scoped to active Memory entries.
		ftsByID := make(map[string]float64, 32)
		maxFTS := 0.0
		if recaller, ok := s.store.(hybridNoteRecaller); ok && len(tokens) > 0 {
			if ftsCands, fErr := recaller.HybridRecallNotes(ctx, rawQuery, tokens, false, 150); fErr == nil {
				for _, fc := range ftsCands {
					if _, isMem := candByID[fc.ID]; !isMem {
						continue
					}
					if fc.FTSScore > ftsByID[fc.ID] {
						ftsByID[fc.ID] = fc.FTSScore
					}
					if fc.FTSScore > maxFTS {
						maxFTS = fc.FTSScore
					}
				}
			}
		}

		type memBundle struct {
			item     MemoryItem
			feats    map[uint32]float32
			titleLow string
			bodyLow  string
		}
		bundles := make([]memBundle, 0, len(candidates))
		dfCounts := make(map[uint32]int, 256)
		tokDF := make([]int, len(tokens))

		for _, it := range candidates {
			titleLow := strings.ToLower(strings.TrimSpace(it.Title))
			tagsJoined := strings.Join(it.Tags, " ")
			bodyLow := strings.ToLower(it.Content + " " + tagsJoined + " " + it.Kind + " " + it.Project)

			feats := make(map[uint32]float32, 64)
			db.AccumulateHybridFeatures(feats, it.Title, 2.8)
			if tagsJoined != "" {
				db.AccumulateHybridFeatures(feats, tagsJoined, 2.2)
			}
			if it.Project != "" {
				db.AccumulateHybridFeatures(feats, it.Project, 1.8)
			}
			if it.Kind != "" {
				db.AccumulateHybridFeatures(feats, it.Kind, 1.0)
			}
			db.AccumulateHybridFeatures(feats, it.Content, 1.0)

			for h := range feats {
				dfCounts[h]++
			}
			for ti, tok := range tokens {
				if strings.Contains(titleLow, tok) || strings.Contains(bodyLow, tok) {
					tokDF[ti]++
				}
			}

			bundles = append(bundles, memBundle{
				item:     it,
				feats:    feats,
				titleLow: titleLow,
				bodyLow:  bodyLow,
			})
		}

		corpusSize := max(len(bundles), 2)
		idf := make(map[uint32]float32, len(dfCounts))
		for h, df := range dfCounts {
			idf[h] = float32(math.Log(1.0 + float64(corpusSize+1)/float64(df+1)))
		}
		tokWeights := make([]float64, len(tokens))
		totalTokWeight := 0.0
		for ti := range tokens {
			w := math.Log(1.2 + float64(corpusSize+1)/float64(tokDF[ti]+1))
			tokWeights[ti] = w
			totalTokWeight += w
		}
		if totalTokWeight <= 0 {
			totalTokWeight = 1
		}

		queryFeats := db.AccumulateHybridFeatures(nil, rawQuery, 1.5)
		for _, tok := range tokens {
			db.AccumulateHybridFeatures(queryFeats, tok, 1.0)
		}
		queryVec := db.BuildHybridFeatureVector(queryFeats, idf)

		for _, b := range bundles {
			it := b.item
			docVec := db.BuildHybridFeatureVector(b.feats, idf)
			cosine := float64(db.CosineSimilarity256(queryVec, docVec))

			var (
				matchedWeight      float64
				titleMatchedWeight float64
				matchedTokens      int
			)
			for ti, tok := range tokens {
				inTitle := strings.Contains(b.titleLow, tok)
				inBody := strings.Contains(b.bodyLow, tok)
				if inTitle || inBody {
					matchedWeight += tokWeights[ti]
					matchedTokens++
					if inTitle {
						titleMatchedWeight += tokWeights[ti]
					}
				}
			}

			coverage := matchedWeight / totalTokWeight
			titleCoverage := titleMatchedWeight / totalTokWeight

			ftsScore := ftsByID[it.ID]
			normBM25 := 0.0
			if maxFTS > 0 && ftsScore > 0 {
				normBM25 = math.Log1p(ftsScore) / math.Log1p(maxFTS)
			}

			phraseBonus := 0.0
			if strings.Contains(b.titleLow, qLower) {
				phraseBonus = 14.0
			} else if strings.Contains(b.bodyLow, qLower) {
				phraseBonus = 7.0
			}

			queryMatched := matchedTokens > 0 || ftsScore > 0 || cosine >= 0.16
			if !queryMatched && !it.Pinned {
				continue
			}

			metaScore := 0.0
			if it.Pinned {
				metaScore += 15
			}
			switch it.Confidence {
			case "high":
				metaScore += 6
			case "medium":
				metaScore += 2
			}
			itProj := strings.ToLower(strings.TrimSpace(it.Project))
			if queryMatched {
				if proj != "" {
					if itProj == proj {
						metaScore += 30
					} else if itProj != "" && (strings.Contains(itProj, proj) || strings.Contains(proj, itProj)) {
						metaScore += 20
					} else if it.Scope == "global" {
						metaScore += 8
					} else if it.Scope == "project" && itProj != "" {
						metaScore -= 12
					}
				} else if it.Scope == "global" {
					metaScore += 6
				}
			} else {
				// Unrelated Pinned fallback: keep available in context, but never outrank genuine query matches.
				if proj != "" && itProj == proj {
					metaScore += 8
				} else if it.Scope == "global" {
					metaScore += 4
				}
			}

			queryScore := 0.0
			if queryMatched {
				queryScore = 18.0 + 28.0*coverage + 14.0*titleCoverage + 30.0*cosine + 12.0*normBM25 + phraseBonus
			}

			totalScore := metaScore + queryScore + recencyBoost(it.UpdatedAt, 1.5)
			it.Score = math.Round(totalScore*100) / 100
			scored = append(scored, it)
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		if math.Abs(scored[i].Score-scored[j].Score) > 1e-9 {
			return scored[i].Score > scored[j].Score
		}
		if scored[i].UpdatedAt != scored[j].UpdatedAt {
			return scored[i].UpdatedAt > scored[j].UpdatedAt
		}
		return scored[i].ID > scored[j].ID
	})

	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > len(scored) {
		limit = len(scored)
	}
	return &ListMemoriesResult{
		Items:        scored[:limit],
		Total:        len(scored),
		CollectionID: model.SysCollectionMemoryID,
	}, nil
}

// normalizeMemoryTitleKey collapses casing, whitespace, and punctuation across Latin and CJK scripts.
func normalizeMemoryTitleKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// extractDigitSignature extracts ordered digit runs so versioned/numeric titles (e.g. "v1" vs "v2",
// "port 8080" vs "port 9090", "Go 1.23" vs "Go 1.24") are never falsely fuzzy-merged.
func extractDigitSignature(s string) string {
	var parts []string
	var cur []rune
	for _, r := range s {
		if r >= '0' && r <= '9' {
			cur = append(cur, r)
		} else if len(cur) > 0 {
			parts = append(parts, string(cur))
			cur = cur[:0]
		}
	}
	if len(cur) > 0 {
		parts = append(parts, string(cur))
	}
	return strings.Join(parts, "|")
}

// runeBigramDice computes Sorensen-Dice similarity over overlapping 2-rune shingles.
func runeBigramDice(a, b string) float64 {
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) < 2 || len(rb) < 2 {
		if a == b && a != "" {
			return 1.0
		}
		return 0.0
	}
	counts := make(map[string]int, len(ra))
	for i := 0; i+2 <= len(ra); i++ {
		counts[string(ra[i:i+2])]++
	}
	overlap := 0
	for i := 0; i+2 <= len(rb); i++ {
		bg := string(rb[i : i+2])
		if counts[bg] > 0 {
			overlap++
			counts[bg]--
		}
	}
	return (2.0 * float64(overlap)) / float64((len(ra)-1)+(len(rb)-1))
}

func confidenceRank(c string) int {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func mergeTagsCaseInsensitive(existing, incoming []string) ([]string, bool) {
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	out := make([]string, 0, len(existing)+len(incoming))
	for _, t := range existing {
		clean := strings.TrimSpace(t)
		if clean == "" {
			continue
		}
		k := strings.ToLower(clean)
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			out = append(out, clean)
		}
	}
	added := false
	for _, t := range incoming {
		clean := strings.TrimSpace(t)
		if clean == "" {
			continue
		}
		k := strings.ToLower(clean)
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			out = append(out, clean)
			added = true
		}
	}
	return out, added
}

// findDuplicateMemory locates an active/needs_review Memory entry that represents the same fact or
// preference across agents: (1) exact ExternalRef, (2) exact normalized title with compatible project,
// or (3) digit-guarded high-similarity near-duplicate title (>= 0.82 Dice) in the same project & kind.
func findDuplicateMemory(items []MemoryItem, title, kind, project, extRef string) *MemoryItem {
	normTitle := normalizeMemoryTitleKey(title)
	inProj := strings.ToLower(strings.TrimSpace(project))
	inDigits := extractDigitSignature(title)
	extRef = strings.TrimSpace(extRef)

	var (
		exactTitleMatch *MemoryItem
		exactProjMatch  bool
		bestFuzzy       *MemoryItem
		bestFuzzySim    float64
	)

	for i := range items {
		it := &items[i]
		if it.Status == "archived" || it.Status == "superseded" {
			continue
		}

		// Tier 1: exact external reference.
		if extRef != "" && strings.TrimSpace(it.ExternalRef) == extRef {
			return it
		}

		itProj := strings.ToLower(strings.TrimSpace(it.Project))
		itNorm := normalizeMemoryTitleKey(it.Title)
		if normTitle == "" || itNorm == "" {
			continue
		}

		// Tier 2: exact normalized title key with compatible project scope.
		if itNorm == normTitle {
			if inProj != "" && itProj != "" && inProj != itProj {
				continue
			}
			projExact := inProj == itProj
			if exactTitleMatch == nil || (projExact && !exactProjMatch) {
				exactTitleMatch = it
				exactProjMatch = projExact
			}
			continue
		}

		// Tier 3: high-similarity near-duplicate within the same project & kind, guarded by digit identity.
		if utf8.RuneCountInString(normTitle) < 8 || utf8.RuneCountInString(itNorm) < 8 {
			continue
		}
		if itProj != inProj || !strings.EqualFold(it.Kind, kind) {
			continue
		}
		if extractDigitSignature(it.Title) != inDigits {
			continue
		}
		sim := runeBigramDice(normTitle, itNorm)
		if sim >= 0.82 && sim > bestFuzzySim {
			bestFuzzySim = sim
			bestFuzzy = it
		}
	}

	if exactTitleMatch != nil {
		return exactTitleMatch
	}
	return bestFuzzy
}

// Remember records a structured Memory entry inside Mote's Memory System Collection.
// Unless ForceNew is set, matching active memories written by any agent are deduplicated and refreshed
// in place (preserving wikilinks, pinned status, and merged tags).
func (s *Service) Remember(ctx context.Context, in RememberInput) (*MemoryItem, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = firstLineSummary(in.Content, 80)
	}
	if title == "" || title == "Untitled" {
		return nil, &BadRequestError{Message: "memory title or content is required"}
	}

	kind := normalizeMemoryOption(in.Kind, "fact", []string{"preference", "fact", "decision", "project", "workflow", "person", "rule"})
	scope := normalizeMemoryOption(in.Scope, "global", []string{"global", "project", "temporary"})
	if strings.TrimSpace(in.Project) != "" && strings.TrimSpace(in.Scope) == "" {
		scope = "project"
	}
	agent := normalizeMemoryOption(in.SourceAgent, "manual", []string{"manual", "claude", "cursor", "codex", "agy", "opencode", "other"})
	status := normalizeMemoryOption(in.Status, "active", []string{"active", "needs_review", "superseded", "archived"})
	conf := normalizeMemoryOption(in.Confidence, "high", []string{"high", "medium", "low"})
	verified := strings.TrimSpace(in.LastVerified)
	if verified == "" {
		verified = s.nowFn().Format("2006-01-02")
	}

	if !in.ForceNew {
		if existing, lErr := s.ListMemories(ctx, ListMemoriesInput{Status: "all", Limit: 1000}); lErr == nil {
			if dup := findDuplicateMemory(existing.Items, title, kind, in.Project, in.ExternalRef); dup != nil {
				upd := UpdateMemoryInput{
					LastVerified: &verified,
				}
				inContent := strings.TrimSpace(in.Content)
				curContent := strings.TrimSpace(dup.Content)
				if inContent != "" && !strings.EqualFold(curContent, inContent) {
					// Update body if existing was empty or incoming adds genuinely new/revised details.
					if curContent == "" || !strings.Contains(strings.ToLower(curContent), strings.ToLower(inContent)) {
						c := in.Content
						upd.Content = &c
					}
				}
				if mergedTags, grew := mergeTagsCaseInsensitive(dup.Tags, in.Tags); grew {
					upd.Tags = mergedTags
					upd.SetTags = true
				}
				if dup.Project == "" && strings.TrimSpace(in.Project) != "" {
					p := strings.TrimSpace(in.Project)
					upd.Project = &p
					if dup.Scope == "global" && strings.TrimSpace(in.Scope) == "" {
						sc := "project"
						upd.Scope = &sc
					}
				}
				if in.Pinned && !dup.Pinned {
					pt := true
					upd.Pinned = &pt
				}
				if strings.TrimSpace(in.Confidence) != "" && confidenceRank(conf) > confidenceRank(dup.Confidence) {
					upd.Confidence = &conf
				}
				if strings.TrimSpace(in.Status) != "" && !strings.EqualFold(dup.Status, status) {
					upd.Status = &status
				}
				if (dup.SourceAgent == "" || dup.SourceAgent == "other") && agent != "" && agent != "other" {
					upd.SourceAgent = &agent
				}

				updated, uErr := s.UpdateMemory(ctx, dup.ID, upd)
				if uErr != nil {
					return nil, uErr
				}
				if dup.ExternalRef == "" && strings.TrimSpace(in.ExternalRef) != "" {
					_, _ = s.UpdateCollectionRecord(ctx, model.SysCollectionMemoryID, dup.ID, UpdateCollectionRecordInput{
						Properties: map[string]any{
							model.SysMemoryPropExternalRefID: strings.TrimSpace(in.ExternalRef),
						},
					})
					if refreshed, gErr := s.GetMemory(ctx, dup.ID); gErr == nil {
						updated = refreshed
					}
				}
				updated.Deduplicated = true
				return updated, nil
			}
		}
	}

	props := map[string]any{
		model.SysMemoryPropKindID:         kind,
		model.SysMemoryPropScopeID:        scope,
		model.SysMemoryPropSourceAgentID:  agent,
		model.SysMemoryPropStatusID:       status,
		model.SysMemoryPropConfidenceID:   conf,
		model.SysMemoryPropPinnedID:       in.Pinned,
		model.SysMemoryPropLastVerifiedID: verified,
	}
	if p := strings.TrimSpace(in.Project); p != "" {
		props[model.SysMemoryPropProjectID] = p
	}
	if ref := strings.TrimSpace(in.ExternalRef); ref != "" {
		props[model.SysMemoryPropExternalRefID] = ref
	}

	rec, err := s.CreateCollectionRecord(ctx, model.SysCollectionMemoryID, CreateCollectionRecordInput{
		Title:      title,
		Content:    in.Content,
		Tags:       in.Tags,
		Pinned:     model.FlexBool(in.Pinned),
		Properties: props,
	})
	if err != nil {
		return nil, err
	}
	return s.GetMemory(ctx, rec.ID)
}

// GetMemory fetches a single Memory item by UUID, short prefix, or title.
func (s *Service) GetMemory(ctx context.Context, ref string) (*MemoryItem, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	ws, note, err := s.loadMetadataAndFullNoteOrTitle(ctx, ref)
	if err != nil {
		return nil, err
	}
	if note.DatabaseID == nil || *note.DatabaseID != model.SysCollectionMemoryID {
		return nil, fmt.Errorf("%w: memory %q", ErrNotFound, ref)
	}
	item := buildMemoryItemFromWS(ws, *note, true)
	return &item, nil
}

// UpdateMemory patches metadata and/or content of an existing Memory entry.
func (s *Service) UpdateMemory(ctx context.Context, ref string, in UpdateMemoryInput) (*MemoryItem, error) {
	cur, err := s.GetMemory(ctx, ref)
	if err != nil {
		return nil, err
	}
	props := make(map[string]any)
	if in.Kind != nil {
		props[model.SysMemoryPropKindID] = normalizeMemoryOption(*in.Kind, cur.Kind, []string{"preference", "fact", "decision", "project", "workflow", "person", "rule"})
	}
	if in.Scope != nil {
		props[model.SysMemoryPropScopeID] = normalizeMemoryOption(*in.Scope, cur.Scope, []string{"global", "project", "temporary"})
	}
	if in.Project != nil {
		props[model.SysMemoryPropProjectID] = strings.TrimSpace(*in.Project)
	}
	if in.SourceAgent != nil {
		props[model.SysMemoryPropSourceAgentID] = normalizeMemoryOption(*in.SourceAgent, cur.SourceAgent, []string{"manual", "claude", "cursor", "codex", "agy", "opencode", "other"})
	}
	if in.Status != nil {
		props[model.SysMemoryPropStatusID] = normalizeMemoryOption(*in.Status, cur.Status, []string{"active", "needs_review", "superseded", "archived"})
	}
	if in.Confidence != nil {
		props[model.SysMemoryPropConfidenceID] = normalizeMemoryOption(*in.Confidence, cur.Confidence, []string{"high", "medium", "low"})
	}
	if in.Pinned != nil {
		props[model.SysMemoryPropPinnedID] = *in.Pinned
	}
	if in.LastVerified != nil {
		props[model.SysMemoryPropLastVerifiedID] = strings.TrimSpace(*in.LastVerified)
	}

	upd := UpdateCollectionRecordInput{
		Title:      in.Title,
		Content:    in.Content,
		Properties: props,
	}
	if in.Pinned != nil {
		fb := model.FlexBool(*in.Pinned)
		upd.Pinned = &fb
	}
	if in.SetTags {
		tags := in.Tags
		upd.Tags = &tags
	}
	if _, err := s.UpdateCollectionRecord(ctx, model.SysCollectionMemoryID, cur.ID, upd); err != nil {
		return nil, err
	}
	return s.GetMemory(ctx, cur.ID)
}

// VerifyMemory refreshes Last Verified to today and sets Status to Active.
func (s *Service) VerifyMemory(ctx context.Context, ref string) (*MemoryItem, error) {
	today := s.nowFn().Format("2006-01-02")
	active := "active"
	return s.UpdateMemory(ctx, ref, UpdateMemoryInput{
		Status:       &active,
		LastVerified: &today,
	})
}

// SupersedeMemory creates a replacement Memory linked to the old memory and marks the old one Superseded.
func (s *Service) SupersedeMemory(ctx context.Context, oldRef string, replacement RememberInput) (*MemoryItem, error) {
	oldMem, err := s.GetMemory(ctx, oldRef)
	if err != nil {
		return nil, err
	}
	if replacement.Kind == "" {
		replacement.Kind = oldMem.Kind
	}
	if replacement.Scope == "" {
		replacement.Scope = oldMem.Scope
	}
	if replacement.Project == "" {
		replacement.Project = oldMem.Project
	}
	if replacement.SourceAgent == "" {
		replacement.SourceAgent = oldMem.SourceAgent
	}
	if !strings.Contains(replacement.Content, "[["+oldMem.Title+"]]") {
		if strings.TrimSpace(replacement.Content) != "" {
			replacement.Content = strings.TrimSpace(replacement.Content) + fmt.Sprintf("\n\nSupersedes [[%s]].", oldMem.Title)
		} else {
			replacement.Content = fmt.Sprintf("Supersedes [[%s]].", oldMem.Title)
		}
	}

	replacement.ForceNew = true
	created, err := s.Remember(ctx, replacement)
	if err != nil {
		return nil, err
	}
	sup := "superseded"
	_, _ = s.UpdateMemory(ctx, oldMem.ID, UpdateMemoryInput{Status: &sup})
	_, _ = s.AppendNote(ctx, oldMem.ID, fmt.Sprintf("\nSuperseded by [[%s]].", created.Title))
	return created, nil
}

// DeleteMemory soft-deletes (or permanently deletes) a Memory entry.
func (s *Service) DeleteMemory(ctx context.Context, ref string, permanent bool) error {
	cur, err := s.GetMemory(ctx, ref)
	if err != nil {
		return err
	}
	_, err = s.DeleteNote(ctx, cur.ID, permanent)
	return err
}

// ImportExternalMemories scans external agent memory files (Claude, Cursor, Codex, Antigravity)
// and idempotently imports deduplicated entries into Mote's Memory Collection.
func (s *Service) ImportExternalMemories(ctx context.Context, in ImportExternalMemoriesInput) (*ImportExternalMemoriesResult, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	home := strings.TrimSpace(in.HomeDirOverride)
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
	}

	sources := in.From
	if len(sources) == 0 && strings.TrimSpace(in.CustomPath) == "" {
		sources = []string{"all"}
	}
	wantSrc := map[string]bool{}
	for _, raw := range sources {
		for _, tok := range strings.Split(raw, ",") {
			t := strings.ToLower(strings.TrimSpace(tok))
			if t == "all" {
				wantSrc["claude"] = true
				wantSrc["cursor"] = true
				wantSrc["codex"] = true
				wantSrc["agy"] = true
			} else if t != "" {
				wantSrc[t] = true
			}
		}
	}

	type candidateFile struct {
		agent string
		path  string
	}
	var files []candidateFile
	addIfExists := func(agent, p string) {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			files = append(files, candidateFile{agent: agent, path: p})
		}
	}
	addGlob := func(agent, pattern string) {
		matches, _ := filepath.Glob(pattern)
		for _, m := range matches {
			addIfExists(agent, m)
		}
	}

	if wantSrc["claude"] {
		addIfExists("claude", filepath.Join(home, ".claude", "CLAUDE.md"))
		addGlob("claude", filepath.Join(home, ".claude", "projects", "*", "memory", "*.md"))
	}
	if wantSrc["codex"] {
		addIfExists("codex", filepath.Join(home, ".codex", "AGENTS.md"))
		addGlob("codex", filepath.Join(home, ".codex", "memories", "*.md"))
	}
	if wantSrc["cursor"] {
		addGlob("cursor", filepath.Join(home, ".cursor", "rules", "*.mdc"))
		addGlob("cursor", filepath.Join(home, ".cursor", "rules", "*.md"))
	}
	if wantSrc["agy"] {
		addIfExists("agy", filepath.Join(home, ".gemini", "GEMINI.md"))
		kgRoot := filepath.Join(home, ".gemini", "antigravity", "knowledge")
		_ = filepath.WalkDir(kgRoot, func(p string, d fs.DirEntry, wErr error) error {
			if wErr == nil && !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
				files = append(files, candidateFile{agent: "agy", path: p})
			}
			return nil
		})
	}
	if cp := expandUserPath(in.CustomPath, home); cp != "" {
		if info, err := os.Stat(cp); err == nil {
			if info.IsDir() {
				_ = filepath.WalkDir(cp, func(p string, d fs.DirEntry, wErr error) error {
					if wErr == nil && !d.IsDir() {
						ext := strings.ToLower(filepath.Ext(d.Name()))
						if ext == ".md" || ext == ".mdc" || ext == ".txt" {
							files = append(files, candidateFile{agent: "other", path: p})
						}
					}
					return nil
				})
			} else {
				files = append(files, candidateFile{agent: "other", path: cp})
			}
		}
	}

	existingList, err := s.ListMemories(ctx, ListMemoriesInput{Status: "all", Limit: 1000})
	if err != nil {
		return nil, err
	}
	existingByRef := make(map[string]MemoryItem, len(existingList.Items))
	for _, it := range existingList.Items {
		if it.ExternalRef != "" {
			existingByRef[it.ExternalRef] = it
		}
	}

	res := &ImportExternalMemoriesResult{
		DryRun:       in.DryRun,
		ScannedFiles: len(files),
		Sources:      []string{},
	}
	seenSource := map[string]bool{}

	for _, f := range files {
		rawBytes, rErr := os.ReadFile(f.path)
		if rErr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", f.path, rErr))
			continue
		}
		// Strip Mote's own fenced export block so round-trip sync never creates duplicates.
		cleaned := strings.TrimSpace(stripMemoryFence(string(rawBytes)))
		if len([]rune(cleaned)) < 12 {
			res.Skipped++
			continue
		}
		if !seenSource[f.agent] {
			seenSource[f.agent] = true
			res.Sources = append(res.Sources, f.agent)
		}

		// Parse into sections (or single entry for focused files).
		sections := splitExternalMemorySections(filepath.Base(f.path), cleaned)
		for idx, sec := range sections {
			sum := sha256.Sum256([]byte(sec.body))
			contentHash := hex.EncodeToString(sum[:6])
			extRef := fmt.Sprintf("%s:%s#%d:%s", f.agent, f.path, idx, contentHash)
			// Also check stable path+idx prefix so an unchanged section is skipped even across re-runs.
			stablePrefix := fmt.Sprintf("%s:%s#%d:", f.agent, f.path, idx)

			if _, exact := existingByRef[extRef]; exact {
				res.Skipped++
				continue
			}

			// Check if same file+section existed with older hash -> update cleanly.
			var prior *MemoryItem
			for k, v := range existingByRef {
				if strings.HasPrefix(k, stablePrefix) {
					cp := v
					prior = &cp
					break
				}
			}

			if in.DryRun {
				if prior != nil {
					res.Updated++
				} else {
					res.Imported++
				}
				continue
			}

			if prior != nil {
				t := sec.title
				b := sec.body
				_, uErr := s.UpdateCollectionRecord(ctx, model.SysCollectionMemoryID, prior.ID, UpdateCollectionRecordInput{
					Title:   &t,
					Content: &b,
					Properties: map[string]any{
						model.SysMemoryPropExternalRefID: extRef,
					},
				})
				if uErr != nil {
					res.Errors = append(res.Errors, uErr.Error())
				} else {
					res.Updated++
				}
				continue
			}

			status := "active"
			if in.MarkNeedsReview {
				status = "needs_review"
			}
			createdMem, cErr := s.Remember(ctx, RememberInput{
				Title:       sec.title,
				Content:     sec.body,
				Kind:        sec.kind,
				Scope:       "global",
				SourceAgent: f.agent,
				Status:      status,
				Confidence:  "medium",
				ExternalRef: extRef,
			})
			if cErr != nil {
				res.Errors = append(res.Errors, cErr.Error())
			} else if createdMem != nil && createdMem.Deduplicated {
				res.Updated++
			} else {
				res.Imported++
			}
		}
	}

	sort.Strings(res.Sources)
	return res, nil
}

type parsedMemorySection struct {
	title string
	body  string
	kind  string
}

func stripMemoryFence(raw string) string {
	start := strings.Index(raw, memoryFenceStart)
	if start < 0 {
		return raw
	}
	end := strings.Index(raw[start:], memoryFenceEnd)
	if end < 0 {
		return raw[:start]
	}
	return strings.TrimSpace(raw[:start] + "\n" + raw[start+end+len(memoryFenceEnd):])
}

func splitExternalMemorySections(fileName, content string) []parsedMemorySection {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	// Strip optional YAML frontmatter and capture name/description if present.
	fmName, fmDesc := parseSkillFrontmatter(norm)
	if strings.HasPrefix(norm, "---\n") {
		if idx := strings.Index(norm[4:], "\n---"); idx >= 0 {
			norm = strings.TrimSpace(norm[4+idx+4:])
		}
	}

	lines := strings.Split(norm, "\n")
	var sections []parsedMemorySection
	var curTitle string
	var curBuf []string

	flush := func() {
		body := strings.TrimSpace(strings.Join(curBuf, "\n"))
		if len([]rune(body)) < 8 {
			return
		}
		t := strings.TrimSpace(curTitle)
		if t == "" {
			if fmName != "" {
				t = fmName
			} else if fmDesc != "" {
				t = firstLineSummary(fmDesc, 72)
			} else {
				t = strings.TrimSuffix(fileName, filepath.Ext(fileName))
			}
		}
		sections = append(sections, parsedMemorySection{
			title: firstLineSummary(t, 80),
			body:  body,
			kind:  inferMemoryKind(t + " " + body),
		})
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			flush()
			curTitle = strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
			curBuf = nil
			continue
		}
		curBuf = append(curBuf, line)
	}
	flush()

	if len(sections) == 0 && len([]rune(strings.TrimSpace(norm))) >= 8 {
		t := fmName
		if t == "" {
			t = strings.TrimSuffix(fileName, filepath.Ext(fileName))
		}
		sections = append(sections, parsedMemorySection{
			title: firstLineSummary(t, 80),
			body:  strings.TrimSpace(norm),
			kind:  inferMemoryKind(norm),
		})
	}
	return sections
}

func inferMemoryKind(text string) string {
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "never ") || strings.Contains(low, "always ") || strings.Contains(low, "must not") || strings.Contains(low, "rule"):
		return "rule"
	case strings.Contains(low, "prefer") || strings.Contains(low, "style") || strings.Contains(low, "favorite"):
		return "preference"
	case strings.Contains(low, "decision") || strings.Contains(low, "adr") || strings.Contains(low, "chose"):
		return "decision"
	case strings.Contains(low, "workflow") || strings.Contains(low, "release") || strings.Contains(low, "deploy"):
		return "workflow"
	default:
		return "fact"
	}
}

// ExportMemories compiles Active (and optionally Pinned-only) memories into a managed Markdown fence
// and writes it safely into external agent instruction files without touching user text outside the fence.
func (s *Service) ExportMemories(ctx context.Context, in ExportMemoriesInput) (*ExportMemoriesResult, error) {
	if err := s.EnsureSystemSpaces(ctx); err != nil {
		return nil, err
	}
	list, err := s.ListMemories(ctx, ListMemoriesInput{
		Status:     "active",
		Project:    in.Project,
		PinnedOnly: in.PinnedOnly,
		Limit:      200,
	})
	if err != nil {
		return nil, err
	}

	var b strings.Builder
	b.WriteString(memoryFenceStart + "\n")
	b.WriteString("## Mote Unified Memory\n\n")
	if len(list.Items) == 0 {
		b.WriteString("_No active memories selected._\n")
	} else {
		for _, it := range list.Items {
			scopeTag := it.Scope
			if it.Project != "" {
				scopeTag = it.Project
			}
			fmt.Fprintf(&b, "- **[%s · %s]** %s", strings.Title(it.Kind), scopeTag, it.Title)
			if summary := firstLineSummary(it.Content, 140); summary != "" && summary != "Untitled" && !strings.EqualFold(summary, it.Title) {
				fmt.Fprintf(&b, " — %s", summary)
			}
			b.WriteByte('\n')
		}
	}
	b.WriteString(memoryFenceEnd + "\n")
	compiled := b.String()

	home := strings.TrimSpace(in.HomeDirOverride)
	if home == "" {
		home, _ = os.UserHomeDir()
	}

	type expTarget struct {
		name string
		path string
	}
	var targets []expTarget
	if fp := expandUserPath(in.FilePath, home); fp != "" {
		targets = append(targets, expTarget{name: "file", path: fp})
	} else {
		targetMap := map[string]string{
			"claude": filepath.Join(home, ".claude", "CLAUDE.md"),
			"codex":  filepath.Join(home, ".codex", "AGENTS.md"),
			"cursor": filepath.Join(home, ".cursor", "rules", "mote-memory.mdc"),
			"agy":    filepath.Join(home, ".gemini", "GEMINI.md"),
		}
		rawTargets := in.Targets
		if len(rawTargets) == 0 {
			rawTargets = []string{"claude", "codex", "cursor", "agy"}
		}
		seen := map[string]bool{}
		for _, raw := range rawTargets {
			for _, tok := range strings.Split(raw, ",") {
				t := strings.ToLower(strings.TrimSpace(tok))
				if t == "all" {
					for _, k := range []string{"claude", "codex", "cursor", "agy"} {
						if !seen[k] {
							seen[k] = true
							targets = append(targets, expTarget{name: k, path: targetMap[k]})
						}
					}
					continue
				}
				if p, ok := targetMap[t]; ok && !seen[t] {
					seen[t] = true
					targets = append(targets, expTarget{name: t, path: p})
				}
			}
		}
	}

	res := &ExportMemoriesResult{
		DryRun:   in.DryRun,
		Markdown: compiled,
		Results:  make([]ExportMemoryTargetResult, 0, len(targets)),
	}

	for _, tgt := range targets {
		existingBytes, _ := os.ReadFile(tgt.path)
		existingText := string(existingBytes)
		nextText := upsertMemoryFence(existingText, compiled)
		item := ExportMemoryTargetResult{
			Target: tgt.name,
			Path:   tgt.path,
			Count:  len(list.Items),
		}
		if existingText == nextText {
			item.Status = "up_to_date"
			res.Results = append(res.Results, item)
			continue
		}
		if in.DryRun {
			item.Status = "would_update"
			res.Results = append(res.Results, item)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(tgt.path), 0o755); err != nil {
			item.Status = "error"
			item.Error = err.Error()
		} else if err := os.WriteFile(tgt.path, []byte(nextText), 0o644); err != nil {
			item.Status = "error"
			item.Error = err.Error()
		} else {
			item.Status = "updated"
		}
		res.Results = append(res.Results, item)
	}

	return res, nil
}

func upsertMemoryFence(existing, block string) string {
	start := strings.Index(existing, memoryFenceStart)
	if start >= 0 {
		end := strings.Index(existing[start:], memoryFenceEnd)
		if end >= 0 {
			afterIdx := start + end + len(memoryFenceEnd)
			if afterIdx < len(existing) && existing[afterIdx] == '\n' {
				afterIdx++
			}
			return existing[:start] + block + existing[afterIdx:]
		}
	}
	trimmed := strings.TrimRight(existing, "\n")
	if trimmed == "" {
		return block
	}
	return trimmed + "\n\n" + block
}

// MemoryStats returns compact counts of memories by status and agent for workspace health/status.
func (s *Service) MemoryStats(ctx context.Context) (active, needsReview, total int) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return 0, 0, 0
	}
	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || *n.DatabaseID != model.SysCollectionMemoryID {
			continue
		}
		total++
		st := memoryPropString(ws, n.ID, model.SysMemoryPropStatusID)
		if st == "needs_review" {
			needsReview++
		} else if st == "" || st == "active" {
			active++
		}
	}
	return active, needsReview, total
}

// suppress unused time import check if formatting changes
var _ = time.Now

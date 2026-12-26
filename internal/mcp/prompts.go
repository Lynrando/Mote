package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

type promptArgumentDef struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type promptDefinition struct {
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	Arguments   []promptArgumentDef `json:"arguments,omitempty"`
}

type promptMessageContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type promptMessage struct {
	Role    string               `json:"role"`
	Content promptMessageContent `json:"content"`
}

func (e *Engine) promptDefinitions() []promptDefinition {
	return []promptDefinition{
		{
			Name:        "render-html-dashboard",
			Description: "Author a theme-aware interactive Mote htmlBlock widget or dashboard using --mote-* CSS tokens and the window.mote bridge.",
			Arguments: []promptArgumentDef{
				{
					Name:        "goal",
					Description: "What the interactive HTML widget or dashboard should display and enable",
					Required:    true,
				},
				{
					Name:        "note_id",
					Description: "Optional target note UUID, short prefix, or title where the htmlBlock will live",
					Required:    false,
				},
				{
					Name:        "collection",
					Description: "Optional Collection UUID, short prefix, or name whose live schema should be embedded",
					Required:    false,
				},
			},
		},
		{
			Name:        "address-note-comments",
			Description: "Fetch a note's structured blocks and open inline, block, and page comment threads to guide targeted edits and thread resolution.",
			Arguments: []promptArgumentDef{
				{
					Name:        "note_id",
					Description: "Target note UUID, short prefix, or title",
					Required:    true,
				},
			},
		},
		{
			Name:        "summarize-knowledge-topic",
			Description: "Run hybrid search across the vault for a topic and prepare top matching notes with [[wikilink]] citations for synthesis.",
			Arguments: []promptArgumentDef{
				{
					Name:        "query",
					Description: "Topic, concept, or question to synthesize from local notes",
					Required:    true,
				},
				{
					Name:        "folder",
					Description: "Optional folder path or ID to scope the search",
					Required:    false,
				},
			},
		},
		{
			Name:        "diagram-to-canvas-or-mermaid",
			Description: "Guide generating native GPU-rendered Mermaid diagrams (8 families) or infinite Canvas scenes for a system or workflow.",
			Arguments: []promptArgumentDef{
				{
					Name:        "topic",
					Description: "Architecture, workflow, state machine, or concept to visualize",
					Required:    true,
				},
				{
					Name:        "format",
					Description: "Preferred visual format: 'mermaid', 'svg', 'canvas', or 'auto' (default 'auto')",
					Required:    false,
				},
			},
		},
		{
			Name:        "organize-inbox",
			Description: "Load Active and Stale Inbox memos along with vault folders, collections, and memories to propose and execute a safe Inbox triage plan.",
			Arguments: []promptArgumentDef{
				{
					Name:        "state",
					Description: "Filter: 'active', 'stale', or 'all' (default 'all')",
					Required:    false,
				},
			},
		},
		{
			Name:        "lint-workspace",
			Description: "Run deterministic workspace lint checks and assemble an actionable prioritized hygiene and repair plan.",
			Arguments: []promptArgumentDef{
				{
					Name:        "scope",
					Description: "Lint scope: 'all', 'links', 'structure', 'hygiene', 'inbox', or 'memory' (default 'all')",
					Required:    false,
				},
			},
		},
		{
			Name:        "consolidate-memories",
			Description: "Inspect all Agent Memory entries (especially Needs Review and older entries) to deduplicate, verify, supersede conflicts, and pin core rules.",
			Arguments: []promptArgumentDef{
				{
					Name:        "project",
					Description: "Optional project filter",
					Required:    false,
				},
			},
		},
	}
}

func (e *Engine) handlePromptsList(req RPCRequest) *RPCResponse {
	return okResp(req.ID, map[string]any{
		"prompts": e.promptDefinitions(),
	})
}

func (e *Engine) handlePromptsGet(ctx context.Context, req RPCRequest) *RPCResponse {
	var params struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			// Also tolerate non-string JSON scalar arguments by coercing via map[string]any.
			var loose struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			if err2 := json.Unmarshal(req.Params, &loose); err2 != nil {
				return errorResp(req.ID, ErrCodeInvalidParams, "invalid prompts/get params: "+err.Error())
			}
			params.Name = loose.Name
			params.Arguments = make(map[string]string, len(loose.Arguments))
			for k, v := range loose.Arguments {
				if v != nil {
					params.Arguments[k] = fmt.Sprint(v)
				}
			}
		}
	}

	name := strings.TrimSpace(params.Name)
	if name == "" {
		return errorResp(req.ID, ErrCodeInvalidParams, "prompt name is required")
	}
	args := params.Arguments
	if args == nil {
		args = map[string]string{}
	}

	switch name {
	case "render-html-dashboard":
		return e.buildRenderHTMLDashboardPrompt(ctx, req.ID, args)
	case "address-note-comments":
		return e.buildAddressNoteCommentsPrompt(ctx, req.ID, args)
	case "summarize-knowledge-topic":
		return e.buildSummarizeKnowledgeTopicPrompt(ctx, req.ID, args)
	case "diagram-to-canvas-or-mermaid":
		return e.buildDiagramPrompt(req.ID, args)
	case "organize-inbox":
		return e.buildOrganizeInboxPrompt(ctx, req.ID, args)
	case "lint-workspace":
		return e.buildLintWorkspacePrompt(ctx, req.ID, args)
	case "consolidate-memories":
		return e.buildConsolidateMemoriesPrompt(ctx, req.ID, args)
	default:
		return errorResp(req.ID, ErrCodeInvalidParams, fmt.Sprintf("unknown prompt: %s", name))
	}
}

func (e *Engine) buildRenderHTMLDashboardPrompt(ctx context.Context, reqID json.RawMessage, args map[string]string) *RPCResponse {
	goal := strings.TrimSpace(args["goal"])
	if goal == "" {
		return errorResp(reqID, ErrCodeInvalidParams, "argument 'goal' is required for render-html-dashboard")
	}
	noteRef := strings.TrimSpace(args["note_id"])
	colRef := strings.TrimSpace(args["collection"])

	var b strings.Builder
	fmt.Fprintf(&b, "Author a self-contained, theme-aware Mote `htmlBlock` widget for the following goal:\n\n> %s\n\n", goal)

	b.WriteString("## Mote `htmlBlock` Authoring Rules\n")
	b.WriteString("1. **Theme Tokens & Color Scheme**: Declare `color-scheme: light dark;` and style surfaces exclusively with Mote CSS custom properties so Light and Dark themes switch seamlessly with zero flash:\n")
	b.WriteString("   - `--mote-bg`: document paper background\n")
	b.WriteString("   - `--mote-page-bg`: outer page surface background\n")
	b.WriteString("   - `--mote-fg`: primary ink / foreground text\n")
	b.WriteString("   - `--mote-muted`: secondary / caption text\n")
	b.WriteString("   - `--mote-card`: elevated card / panel fill\n")
	b.WriteString("   - `--mote-border`: hairline border stroke\n")
	b.WriteString("   - `--mote-accent`: primary brand accent\n")
	b.WriteString("   - `--mote-link`: link foreground color\n")
	b.WriteString("   - `--mote-font-sans` / `--mote-font-mono`: typography stacks\n")
	b.WriteString("2. **Interactive `window.mote` Bridge**: Guard calls with `if (window.mote)` so the widget works both live inside Mote Desktop and offline when exported:\n")
	b.WriteString("   - `await window.mote.getState()` -> reads persisted per-block JSON state\n")
	b.WriteString("   - `await window.mote.setState(patch)` -> persists interactive widget state\n")
	b.WriteString("   - `window.mote.navigate(target)` -> opens a `mote://note/<ref>`, `mote://collection/<ref>`, or `mote://board/<ref>` deep link\n")
	b.WriteString("   - `await window.mote.queryCollection(collectionRef, filterObj)` -> queries live local Collection records\n")
	b.WriteString("3. **Sandbox & Offline Purity**: No external CDN scripts, stylesheets, or network requests. Use inline `<style>`, semantic HTML, inline `<svg>` / `<canvas>`, and vanilla JavaScript.\n")
	b.WriteString("4. **Insertion**: Insert or update via `edit_blocks` (`action=\"insert\"` or `\"update\"`) with `type: \"htmlBlock\"` and `html: \"...\"` (or wrap in `<!-- mote:html -->` ... `<!-- /mote:html -->` in Markdown).\n")

	if noteRef != "" && e.ops != nil {
		note, err := e.ops.GetNote(ctx, noteRef)
		if err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("target note %q not found: %v", noteRef, err))
		}
		b.WriteString("\n## Target Note Context\n")
		fmt.Fprintf(&b, "- Note ID: `%s`\n- Title: %q\n", note.ID, note.Title)
		if note.FolderPath != "" {
			fmt.Fprintf(&b, "- Folder: `%s`\n", note.FolderPath)
		}
		if len(note.Tags) > 0 {
			fmt.Fprintf(&b, "- Tags: `%s`\n", strings.Join(note.Tags, ", "))
		}
		if blocks, bErr := e.ops.ListNoteBlocks(ctx, note.ID); bErr == nil && blocks != nil {
			fmt.Fprintf(&b, "- Existing Block Count: %d\n", blocks.BlockCount)
		}
	}

	if colRef != "" && e.ops != nil {
		col, err := e.ops.GetCollection(ctx, colRef)
		if err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("target collection %q not found: %v", colRef, err))
		}
		schemaJSON, _ := json.MarshalIndent(map[string]any{
			"id":           col.ID,
			"name":         col.Name,
			"record_count": col.RecordCount,
			"properties":   col.Properties,
			"views":        col.Views,
		}, "", "  ")
		b.WriteString("\n## Target Collection Schema\n")
		b.WriteString("Use these exact property names/types when calling `window.mote.queryCollection`:\n```json\n")
		b.WriteString(string(schemaJSON))
		b.WriteString("\n```\n")
	}

	return okResp(reqID, map[string]any{
		"description": "Instructions and live workspace schema for authoring a Mote htmlBlock dashboard",
		"messages": []promptMessage{{
			Role: "user",
			Content: promptMessageContent{
				Type: "text",
				Text: b.String(),
			},
		}},
	})
}

func (e *Engine) buildAddressNoteCommentsPrompt(ctx context.Context, reqID json.RawMessage, args map[string]string) *RPCResponse {
	noteRef := strings.TrimSpace(args["note_id"])
	if noteRef == "" {
		return errorResp(reqID, ErrCodeInvalidParams, "argument 'note_id' is required for address-note-comments")
	}
	if e.ops == nil {
		return errorResp(reqID, ErrCodeInternalError, "note service unavailable")
	}

	note, err := e.ops.GetNote(ctx, noteRef)
	if err != nil {
		return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("note %q not found: %v", noteRef, err))
	}
	blocksRes, err := e.ops.ListNoteBlocks(ctx, note.ID)
	if err != nil {
		return errorResp(reqID, ErrCodeInternalError, fmt.Sprintf("list note blocks: %v", err))
	}
	openThreads, err := e.ops.ListComments(ctx, note.ID, "open")
	if err != nil {
		return errorResp(reqID, ErrCodeInternalError, fmt.Sprintf("list open comments: %v", err))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Review and address all open comment threads on note %q (`%s`).\n\n", note.Title, note.ID)
	b.WriteString("## Workflow\n")
	b.WriteString("1. Inspect each open comment thread (`inline`, `block`, or `page` scope) and locate its anchored block in the block tree below.\n")
	b.WriteString("2. Apply precise block edits using `edit_blocks` (`action=\"update\"`, `\"insert\"`, or `\"delete\"`) without clobbering unrelated blocks.\n")
	b.WriteString("3. For each addressed thread, call `manage_comments` (`action=\"resolve\"`, `thread_id`) or `action=\"reply\"` if user input is required.\n\n")

	fmt.Fprintf(&b, "## Open Comment Threads (%d)\n", len(openThreads))
	if len(openThreads) == 0 {
		b.WriteString("No open comment threads remain on this note.\n\n")
	} else {
		for i, th := range openThreads {
			fmt.Fprintf(&b, "### %d. Thread `%s` (scope: `%s`", i+1, th.ID, th.Scope)
			if th.BlockID != "" {
				fmt.Fprintf(&b, ", block_id: `%s`", th.BlockID)
			}
			b.WriteString(")\n")
			if strings.TrimSpace(th.QuoteText) != "" {
				fmt.Fprintf(&b, "- Anchored Quote: %q\n", th.QuoteText)
			}
			for _, msg := range th.Messages {
				if msg.DeletedAt != nil {
					continue
				}
				author := strings.TrimSpace(msg.Author)
				if author == "" {
					author = "Reviewer"
				}
				fmt.Fprintf(&b, "- **%s**: %s\n", author, strings.TrimSpace(msg.Body))
			}
			b.WriteByte('\n')
		}
	}

	blocksJSON, _ := json.MarshalIndent(blocksRes.Blocks, "", "  ")
	fmt.Fprintf(&b, "## Structured Note Blocks (%d top-level)\n```json\n%s\n```\n", len(blocksRes.Blocks), string(blocksJSON))

	return okResp(reqID, map[string]any{
		"description": fmt.Sprintf("Actionable review iteration prompt for %d open comment thread(s) on %s", len(openThreads), note.Title),
		"messages": []promptMessage{{
			Role: "user",
			Content: promptMessageContent{
				Type: "text",
				Text: b.String(),
			},
		}},
	})
}

func (e *Engine) buildSummarizeKnowledgeTopicPrompt(ctx context.Context, reqID json.RawMessage, args map[string]string) *RPCResponse {
	query := strings.TrimSpace(args["query"])
	if query == "" {
		return errorResp(reqID, ErrCodeInvalidParams, "argument 'query' is required for summarize-knowledge-topic")
	}
	folder := strings.TrimSpace(args["folder"])
	if e.ops == nil {
		return errorResp(reqID, ErrCodeInternalError, "note service unavailable")
	}

	res, err := e.ops.HybridSearchNotes(ctx, noteops.SearchNotesInput{
		Query:  query,
		Folder: folder,
		Limit:  8,
	})
	if err != nil {
		return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("hybrid search failed: %v", err))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Synthesize a clear, well-structured knowledge summary on **%s**", query)
	if folder != "" {
		fmt.Fprintf(&b, " (scoped to folder `%s`)", folder)
	}
	b.WriteString(".\n\n")
	b.WriteString("## Citation & Formatting Requirements\n")
	b.WriteString("- Ground every factual claim in the matching local notes below.\n")
	b.WriteString("- Cite source notes inline using native Mote `[[Note Title]]` wikilinks so bidirectional backlinks and graph edges connect automatically.\n")
	b.WriteString("- Highlight key takeaways, agreements, open questions, and concrete next steps.\n\n")

	fmt.Fprintf(&b, "## Top Hybrid Search Matches (%d)\n\n", len(res.Notes))
	if len(res.Notes) == 0 {
		b.WriteString("No matching notes were found in the workspace for this query.\n")
	} else {
		for idx, sum := range res.Notes {
			title := strings.TrimSpace(sum.Title)
			if title == "" {
				title = sum.ShortID
			}
			fmt.Fprintf(&b, "### %d. [[%s]] (`%s`)\n", idx+1, title, sum.ID)
			if sum.FolderPath != "" {
				fmt.Fprintf(&b, "- Folder: `%s`\n", sum.FolderPath)
			}
			if len(sum.Tags) > 0 {
				fmt.Fprintf(&b, "- Tags: `%s`\n", strings.Join(sum.Tags, ", "))
			}
			bodyText := sum.Excerpt
			if detail, gErr := e.ops.GetNote(ctx, sum.ID); gErr == nil && detail != nil {
				md := strings.TrimSpace(detail.Markdown)
				if md == "" {
					md = strings.TrimSpace(detail.PlainText)
				}
				if runes := []rune(md); len(runes) > 1200 {
					md = string(runes[:1200]) + "…"
				}
				if md != "" {
					bodyText = md
				}
			}
			b.WriteString("\n```markdown\n")
			b.WriteString(strings.TrimSpace(bodyText))
			b.WriteString("\n```\n\n")
		}
	}

	return okResp(reqID, map[string]any{
		"description": fmt.Sprintf("Knowledge synthesis prompt for %q with %d hybrid-matched source notes", query, len(res.Notes)),
		"messages": []promptMessage{{
			Role: "user",
			Content: promptMessageContent{
				Type: "text",
				Text: b.String(),
			},
		}},
	})
}

func (e *Engine) buildDiagramPrompt(reqID json.RawMessage, args map[string]string) *RPCResponse {
	topic := strings.TrimSpace(args["topic"])
	if topic == "" {
		return errorResp(reqID, ErrCodeInvalidParams, "argument 'topic' is required for diagram-to-canvas-or-mermaid")
	}
	format := strings.ToLower(strings.TrimSpace(args["format"]))
	if format == "" {
		format = "auto"
	}
	switch format {
	case "auto", "mermaid", "svg", "canvas":
	default:
		return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("invalid format %q (expected mermaid, svg, canvas, or auto)", format))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Create a clear visual diagram for **%s** (requested format: `%s`).\n\n", topic, format)

	if format == "auto" || format == "mermaid" {
		b.WriteString("## Option A: Native GPU Mermaid Diagram (inside a Note)\n")
		b.WriteString("Mote renders 8 Mermaid diagram families natively on the GPU and exports them as crisp inline `<svg>`:\n")
		b.WriteString("- `flowchart` (`TD` / `LR`, subgraphs, shapes `[]`, `()`, `([])`, `{}`, `[()]`, `(())`, `{{}}`)\n")
		b.WriteString("- `sequenceDiagram` (`participant`, `actor`, `->>`, `-->>`, `loop`, `alt`/`else`, `opt`, `Note over`)\n")
		b.WriteString("- `stateDiagram-v2` (`[*] --> State`, composite states, transition labels)\n")
		b.WriteString("- `classDiagram` (classes, stereotypes, fields, methods, inheritance `<|--`, composition `*--`, association `-->`)\n")
		b.WriteString("- `erDiagram` (entities with `type name PK/FK/UK \"comment\"` attributes and crow's-foot cardinality `||--o{`)\n")
		b.WriteString("- `mindmap` (indented hierarchical topic tree)\n")
		b.WriteString("- `gantt` (`title`, `dateFormat YYYY-MM-DD`, `section`, tasks with status/dates)\n")
		b.WriteString("- `pie` (`pie showData`, `title`, `\"Label\" : value`)\n")
		b.WriteString("Insert into any note using `edit_blocks` (`action=\"insert\"`, `block: {\"type\": \"codeBlock\", \"language\": \"mermaid\", \"code\": \"...\"}`) or a ```mermaid fenced block.\n\n")
	}

	if format == "auto" || format == "canvas" {
		b.WriteString("## Option B: Infinite Canvas Scene (Whiteboard)\n")
		b.WriteString("Use Canvas when spatial freeform layout, sticky notes, frames, or live attached `noteCard` references fit better:\n")
		b.WriteString("1. Call `manage_whiteboards` (`action=\"create\"`) to create a standalone or embedded canvas.\n")
		b.WriteString("2. Add structured shapes (`rectangle`, `ellipse`, `diamond`, `sticky`, `text`, `frame`) with `manage_whiteboards` (`action=\"add_element\"`), spacing nodes cleanly on a grid (e.g. 240x120px cards with 80px gaps).\n")
		b.WriteString("3. Link related nodes with `manage_whiteboards` (`action=\"connect_elements\"`) and attach relevant vault notes via `action=\"attach_note\"`.\n")
	}

	if format == "auto" || format == "svg" {
		if format == "auto" {
			b.WriteString("\n")
		}
		b.WriteString("## Option C: Direct Inline SVG Diagram (inside a Note)\n")
		b.WriteString("Mote natively renders raw SVG markup directly as crisp, zoomable, dark-mode-adaptive vector diagrams—no image upload or `htmlBlock` wrapper needed.\n")
		b.WriteString("- Pass raw `<svg viewBox=\"0 0 W H\" xmlns=\"http://www.w3.org/2000/svg\">...</svg>` directly via `edit_blocks` (`action=\"insert\"`, `block: {\"type\": \"svg\", \"svg\": \"...\"}` or `\"code\"`).\n")
		b.WriteString("- Or include a ```` ```svg ```` fenced block or a standalone `<svg>...</svg>` block directly in `create_note` or `edit_note` (`action=\"append\"` / `\"update_meta\"`).\n")
		b.WriteString("- Always include a valid `viewBox`, and avoid `<script>`, inline `on*` event handlers, `<foreignObject>`, or external URLs (stripped automatically for security).\n")
	}

	return okResp(reqID, map[string]any{
		"description": fmt.Sprintf("Visual diagram authoring guide for %q (%s)", topic, format),
		"messages": []promptMessage{{
			Role: "user",
			Content: promptMessageContent{
				Type: "text",
				Text: b.String(),
			},
		}},
	})
}

func (e *Engine) buildOrganizeInboxPrompt(ctx context.Context, reqID json.RawMessage, args map[string]string) *RPCResponse {
	state := strings.TrimSpace(args["state"])
	if state == "" {
		state = "all"
	}
	inboxRes, err := e.ops.ListInbox(ctx, noteops.ListInboxInput{State: state, Limit: 50})
	if err != nil {
		return errorResp(reqID, ErrCodeInternalError, err.Error())
	}
	folders, _ := e.ops.ListFolders(ctx, false)
	cols, _ := e.ops.ListCollections(ctx, false, false)

	var b strings.Builder
	fmt.Fprintf(&b, "Organize the user's Mote Inbox (`%d` active, `%d` stale; policy: stale after %dd, trash after %dd).\n\n",
		inboxRes.ActiveCount, inboxRes.StaleCount, inboxRes.Policy.StaleAfterDays, inboxRes.Policy.AutoDeleteAfterDays)
	b.WriteString("## Workflow\n")
	b.WriteString("1. Review each Inbox memo below and classify it: **Move** to a permanent Folder/Collection, **Merge** into an existing note, **Promote to Memory** (`manage_inbox` action=`promote_memory`), **Snooze** (`manage_inbox` action=`snooze`), or **Trash**.\n")
	b.WriteString("2. Always present a concise Markdown triage table first and wait for user approval before executing destructive trashing or batch moves unless the user explicitly requested auto-triage.\n\n")
	if len(folders) > 0 {
		b.WriteString("### Available Folders\n")
		for _, f := range folders {
			fmt.Fprintf(&b, "- `%s` (%s)\n", f.Path, f.ID)
		}
		b.WriteString("\n")
	}
	if len(cols) > 0 {
		b.WriteString("### Available Collections\n")
		for _, c := range cols {
			fmt.Fprintf(&b, "- `%s` (%s)\n", c.Name, c.ID)
		}
		b.WriteString("\n")
	}
	b.WriteString("### Inbox Items\n")
	if len(inboxRes.Items) == 0 {
		b.WriteString("_Inbox is currently empty._\n")
	}
	for _, it := range inboxRes.Items {
		title := it.Title
		if title == "" {
			title = "(untitled memo)"
		}
		fmt.Fprintf(&b, "- **[%s]** `%s` (%s, age %dd) — %s\n", it.InboxState, it.ShortID, title, it.AgeDays, it.Excerpt)
	}
	return okResp(reqID, map[string]any{
		"description": fmt.Sprintf("Inbox organization guide (%d items)", len(inboxRes.Items)),
		"messages": []promptMessage{{
			Role:    "user",
			Content: promptMessageContent{Type: "text", Text: b.String()},
		}},
	})
}

func (e *Engine) buildLintWorkspacePrompt(ctx context.Context, reqID json.RawMessage, args map[string]string) *RPCResponse {
	scope := strings.TrimSpace(args["scope"])
	if scope == "" {
		scope = "all"
	}
	report, err := e.ops.LintWorkspace(ctx, scope)
	if err != nil {
		return errorResp(reqID, ErrCodeInternalError, err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Audit and repair the Mote workspace based on this deterministic Lint Report (`scope=%s`, scanned `%d` notes in `%dms`).\n\n",
		report.Scope, report.ScannedNotes, report.DurationMs)
	fmt.Fprintf(&b, "**Summary:** %d total (%d errors, %d warnings, %d suggestions; %d auto-fixable)\n\n",
		report.Summary.Total, report.Summary.Errors, report.Summary.Warnings, report.Summary.Suggestions, report.Summary.AutoFixable)
	b.WriteString("## Instructions\n")
	b.WriteString("1. Group issues by priority (Errors → Warnings → Suggestions).\n")
	b.WriteString("2. Offer to run `manage_workspace` (`action=\"apply_lint_fixes\"`, first with `dry_run=true`, then `dry_run=false`) for deterministic safe fixes (unlinked mentions, tag case drift).\n")
	b.WriteString("3. For broken links, duplicates, and orphan notes, propose concrete edits and execute only after confirmation.\n\n")
	b.WriteString("## Findings (up to 40)\n")
	limit := len(report.Findings)
	if limit > 40 {
		limit = 40
	}
	for _, f := range report.Findings[:limit] {
		fixTag := ""
		if f.AutoFixable {
			fixTag = " [auto-fixable]"
		}
		fmt.Fprintf(&b, "- `[%s/%s]`%s **%s**: %s\n", f.Severity, f.Category, fixTag, f.NoteTitle, f.Message)
	}
	return okResp(reqID, map[string]any{
		"description": fmt.Sprintf("Workspace lint audit (%d findings)", report.Summary.Total),
		"messages": []promptMessage{{
			Role:    "user",
			Content: promptMessageContent{Type: "text", Text: b.String()},
		}},
	})
}

func (e *Engine) buildConsolidateMemoriesPrompt(ctx context.Context, reqID json.RawMessage, args map[string]string) *RPCResponse {
	proj := strings.TrimSpace(args["project"])
	res, err := e.ops.ListMemories(ctx, noteops.ListMemoriesInput{Project: proj, Limit: 100})
	if err != nil {
		return errorResp(reqID, ErrCodeInternalError, err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Consolidate and verify the user's unified Agent Memory Collection (%d entries).\n\n", len(res.Items))
	b.WriteString("## Instructions\n")
	b.WriteString("1. Identify near-duplicates, outdated facts, or contradictions across agents (Claude, Cursor, Codex, Antigravity, Manual).\n")
	b.WriteString("2. Use `manage_memory` with `action=\"supersede\"` to replace outdated entries, `action=\"verify\"` for confirmed entries, and `action=\"update\"` to pin durable rules.\n")
	b.WriteString("3. Optionally call `manage_memory` (`action=\"export\"`, `dry_run=true`) to preview fenced syncing to external agent rule files.\n\n")
	b.WriteString("## Current Memory Entries\n")
	for _, m := range res.Items {
		pin := ""
		if m.Pinned {
			pin = " [pinned]"
		}
		fmt.Fprintf(&b, "- `%s` [%s/%s/%s/%s]%s **%s** (verified: %s)\n",
			m.ShortID, m.Status, m.Kind, m.Scope, m.SourceAgent, pin, m.Title, m.LastVerified)
	}
	return okResp(reqID, map[string]any{
		"description": fmt.Sprintf("Memory consolidation guide (%d entries)", len(res.Items)),
		"messages": []promptMessage{{
			Role:    "user",
			Content: promptMessageContent{Type: "text", Text: b.String()},
		}},
	})
}

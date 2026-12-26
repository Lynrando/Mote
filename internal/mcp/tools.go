package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

// ConsolidatedToolCount is the exact number of streamlined MCP tools exposed via tools/list.
const ConsolidatedToolCount = 16

func mcpVisibilityFilterSchema() map[string]any {
	return map[string]any{
		"type":        "string",
		"enum":        []string{"exclude", "all", "only"},
		"default":     "exclude",
		"description": "Hidden Space filter: exclude (default, keeps hidden items private), all (include hidden), or only (hidden items only)",
	}
}

// consolidatedToolDefinitions returns Mote's streamlined 16-tool MCP surface:
// 5 pure read-only discovery/context tools + 11 action-dispatched domain tools.
func (e *Engine) consolidatedToolDefinitions() []toolDefinition {
	ro := makeToolAnnotations(true, false, true)
	mut := makeToolAnnotations(false, false, false)

	return []toolDefinition{
		// ==================== Read-Only Context & Discovery (5) ====================
		{
			Name:        "get_context_pack",
			Description: "Assemble a budget-aware context bundle in one call: relevant Memories (pinned rules + project/query recall), top hybrid-matched note sections (with matched_heading), and matching Skill summaries.",
			Annotations: ro,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":     map[string]any{"type": "string", "description": "Task, question, or topic keywords (optional; omit for project/pinned overview)"},
					"project":   map[string]any{"type": "string", "description": "Optional project name to boost project-scoped memories"},
					"folder":    map[string]any{"type": "string", "description": "Optional folder path or ID to scope note retrieval"},
					"max_chars": map[string]any{"type": "integer", "default": defaultContextPackChars, "description": "Character budget (1000..48000, default 12000)"},
					"hidden":    mcpVisibilityFilterSchema(),
				},
			},
		},
		{
			Name:        "search_notes",
			Description: "Search notes (hybrid or FTS5, with snippets and matched_heading) or list notes when query is omitted.",
			Annotations: ro,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":              map[string]any{"type": "string", "description": "Keywords or phrase; omit to list notes"},
					"mode":               map[string]any{"type": "string", "enum": []string{"hybrid", "fts"}, "default": "hybrid", "description": "Search mode when query is set"},
					"folder":             map[string]any{"type": "string", "description": "Optional folder path or ID"},
					"include_subfolders": map[string]any{"type": "boolean", "default": true},
					"tag":                map[string]any{"type": "string", "description": "Optional tag label or ID"},
					"scope":              map[string]any{"type": "string", "enum": []string{"all", "inbox", "folder", "database", "pinned", "trash"}, "default": "all"},
					"hidden":             mcpVisibilityFilterSchema(),
					"limit":              map[string]any{"type": "integer", "default": 20},
					"offset":             map[string]any{"type": "integer", "default": 0},
				},
			},
		},
		{
			Name:        "get_note",
			Description: "Read a note with progressive disclosure: view='markdown' (default, compact without redundant AST/plain_text), 'outline' (headings only), 'blocks' (structured block IDs before edit_blocks), or 'full' (raw TipTap JSON). Supports heading section slicing and max_chars.",
			Annotations: ro,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":               map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"view":             map[string]any{"type": "string", "enum": []string{"markdown", "outline", "blocks", "full"}, "default": "markdown"},
					"heading":          map[string]any{"type": "string", "description": "Optional heading title to extract only that section"},
					"max_chars":        map[string]any{"type": "integer", "description": "Optional character cap for markdown output"},
					"include_links":    map[string]any{"type": "boolean", "default": true, "description": "Include backlinks and outlinks"},
					"include_unlinked": map[string]any{"type": "boolean", "default": false, "description": "Also include unlinked plain-text mentions"},
					"include_comments": map[string]any{"type": "boolean", "default": false, "description": "Also include open comment threads"},
					"hidden":           mcpVisibilityFilterSchema(),
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "recall_memories",
			Description: "Recall relevance-ranked Agent Memories (pinned rules, project context, and hybrid matches) or list memories with exact filters.",
			Annotations: ro,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":        map[string]any{"type": "string", "description": "Optional recall query; omit for top pinned/project memories"},
					"project":      map[string]any{"type": "string", "description": "Optional project context"},
					"kind":         map[string]any{"type": "string", "enum": []string{"preference", "fact", "decision", "project", "workflow", "person", "rule"}},
					"status":       map[string]any{"type": "string", "enum": []string{"active", "needs_review", "superseded", "archived"}},
					"source_agent": map[string]any{"type": "string", "enum": []string{"manual", "claude", "cursor", "codex", "agy", "opencode", "other"}},
					"pinned_only":  map[string]any{"type": "boolean"},
					"mode":         map[string]any{"type": "string", "enum": []string{"recall", "list"}, "default": "recall"},
					"limit":        map[string]any{"type": "integer", "default": 10},
					"offset":       map[string]any{"type": "integer", "default": 0},
				},
			},
		},
		{
			Name:        "get_workspace_overview",
			Description: "Read-only workspace inspection: status (default), folders, tags, graph, trash, lint, templates, get_template, sync_status, vaults, or config.",
			Annotations: ro,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":    "string",
						"enum":    []string{"status", "folders", "tags", "graph", "trash", "lint", "templates", "get_template", "sync_status", "vaults", "config"},
						"default": "status",
					},
					"focus":  map[string]any{"type": "string", "description": "Optional note ref for graph focus"},
					"hops":   map[string]any{"type": "integer", "description": "Graph neighborhood depth (1..3)"},
					"scope":  map[string]any{"type": "string", "description": "Scope filter for lint (all|links|structure|hygiene|inbox|memory) or templates (note|database|any)"},
					"id":     map[string]any{"type": "string", "description": "Template ref when action=get_template"},
					"hidden": mcpVisibilityFilterSchema(),
				},
			},
		},

		// ==================== Note & Block Authoring (3) ====================
		{
			Name:        "create_note",
			Description: "Create a note from Markdown (supports ```mermaid, ```svg or raw <svg>...</svg>, LaTeX, callouts, toggles, and htmlBlock) or instantiate a template when template is specified.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":            map[string]any{"type": "string"},
					"content":          map[string]any{"type": "string", "description": "Markdown body (Mermaid and raw SVG render natively)"},
					"folder":           map[string]any{"type": "string", "description": "Folder path or ID"},
					"database":         map[string]any{"type": "boolean", "description": "Place into default database"},
					"tags":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"pinned":           map[string]any{"type": "boolean"},
					"hidden":           map[string]any{"type": "boolean"},
					"template":         map[string]any{"type": "string", "description": "Optional template ID/prefix/name to instantiate"},
					"extra_tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"extra_properties": map[string]any{"type": "object"},
				},
			},
		},
		{
			Name:        "edit_note",
			Description: "Note-level actions: append, update_meta (title/folder/tags/pin/hidden/content), delete, restore, link_mention, export, import_markdown, list_revisions, get_revision, create_revision, restore_revision.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{"append", "update_meta", "delete", "restore", "link_mention", "export", "import_markdown", "list_revisions", "get_revision", "create_revision", "restore_revision"},
					},
					"id":             map[string]any{"type": "string", "description": "Note UUID, prefix, or title"},
					"content":        map[string]any{"type": "string", "description": "Markdown content for append/update_meta/import_markdown"},
					"title":          map[string]any{"type": "string"},
					"folder":         map[string]any{"type": "string"},
					"tags":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"add_tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"remove_tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"pinned":         map[string]any{"type": "boolean"},
					"hidden":         map[string]any{"type": "boolean"},
					"permanent":      map[string]any{"type": "boolean"},
					"source_note_id": map[string]any{"type": "string", "description": "For link_mention"},
					"target_note_id": map[string]any{"type": "string", "description": "For link_mention"},
					"revision_id":    map[string]any{"type": "string", "description": "For get_revision/restore_revision"},
					"label":          map[string]any{"type": "string", "description": "Optional label for create_revision"},
					"format":         map[string]any{"type": "string", "description": "For export: html or pdf"},
					"theme":          map[string]any{"type": "string", "description": "For export: auto|light|dark"},
					"output_path":    map[string]any{"type": "string", "description": "For export"},
					"path":           map[string]any{"type": "string", "description": "Local file/dir path for import_markdown"},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "edit_blocks",
			Description: "Surgical block-level note editing: list, get, insert, update, convert, move, delete. Supports native inline SVG diagrams (block {\"type\": \"svg\", \"svg\": \"<svg ...>\"}; no htmlBlock wrapper needed), Mermaid (codeBlock language='mermaid'), htmlBlock, callout, toggleBlock, toggleHeading, table, and math.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":    map[string]any{"type": "string", "enum": []string{"list", "get", "insert", "update", "convert", "move", "delete"}},
					"note_id":   map[string]any{"type": "string", "description": "Target note UUID, prefix, or title"},
					"block_ref": map[string]any{"type": "string", "description": "Block ID or path (e.g. '2.1')"},
					"target":    map[string]any{"type": "string", "description": "Anchor block_ref for insert/move"},
					"position":  map[string]any{"type": "string", "enum": []string{"before", "after", "start", "end"}},
					"block":     map[string]any{"type": "object", "description": "Single block spec ({type, text|markdown|svg|code|html|language|level|variant|emoji|items})"},
					"blocks":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Multiple block specs for insert"},
					"markdown":  map[string]any{"type": "string", "description": "Markdown shortcut for insert/update"},
					"text":      map[string]any{"type": "string"},
					"svg":       map[string]any{"type": "string", "description": "Raw inline <svg> markup for type='svg'"},
					"html":      map[string]any{"type": "string", "description": "HTML markup for htmlBlock"},
					"type":      map[string]any{"type": "string", "description": "Target block type for convert/update"},
					"level":     map[string]any{"type": "integer"},
					"language":  map[string]any{"type": "string"},
					"variant":   map[string]any{"type": "string"},
					"emoji":     map[string]any{"type": "string"},
				},
				"required": []string{"action", "note_id"},
			},
		},

		// ==================== Agent Context Spaces (4) ====================
		{
			Name:        "manage_memory",
			Description: "Mutate or sync Agent Memories: remember, update, supersede, verify, delete, import (from external agent files), or export (fenced blocks to external agent rules).",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":      map[string]any{"type": "string", "enum": []string{"remember", "update", "supersede", "verify", "delete", "import", "export"}},
					"id":          map[string]any{"type": "string", "description": "Memory ID or prefix"},
					"title":       map[string]any{"type": "string", "description": "Concise one-line memory rule/fact"},
					"content":     map[string]any{"type": "string", "description": "Supporting Markdown details"},
					"kind":        map[string]any{"type": "string", "enum": []string{"preference", "fact", "decision", "project", "workflow", "person", "rule"}},
					"project":     map[string]any{"type": "string"},
					"source_agent": map[string]any{"type": "string"},
					"status":      map[string]any{"type": "string", "enum": []string{"active", "needs_review", "superseded", "archived"}},
					"pinned":      map[string]any{"type": "boolean"},
					"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"force_new":   map[string]any{"type": "boolean"},
					"permanent":   map[string]any{"type": "boolean"},
					"from":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Import sources (claude|cursor|codex|agy|all)"},
					"targets":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Export targets (claude|codex|cursor|agy|all)"},
					"dry_run":     map[string]any{"type": "boolean"},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "manage_inbox",
			Description: "Inbox capture & triage: list, capture, triage (set triage_action or pass move|archive|restore_active|trash|promote_memory directly), snooze, sweep, get_policy, update_policy.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":                 map[string]any{"type": "string", "enum": []string{"list", "capture", "triage", "move", "archive", "restore_active", "trash", "promote_memory", "snooze", "sweep", "get_policy", "update_policy"}},
					"triage_action":          map[string]any{"type": "string", "enum": []string{"move", "archive", "restore_active", "snooze", "trash", "promote_memory"}},
					"id":                     map[string]any{"type": "string"},
					"title":                  map[string]any{"type": "string"},
					"content":                map[string]any{"type": "string"},
					"tags":                   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"state":                  map[string]any{"type": "string", "enum": []string{"active", "stale", "all"}},
					"target_folder":          map[string]any{"type": "string"},
					"target_collection":      map[string]any{"type": "string"},
					"memory_kind":            map[string]any{"type": "string"},
					"project":                map[string]any{"type": "string"},
					"days":                   map[string]any{"type": "integer"},
					"dry_run":                map[string]any{"type": "boolean"},
					"stale_after_days":       map[string]any{"type": "integer"},
					"auto_delete_after_days": map[string]any{"type": "integer"},
					"limit":                  map[string]any{"type": "integer"},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "manage_comments",
			Description: "Note comment threads (inline, block, or page scope): list, get, create, reply, edit, resolve, delete.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":     map[string]any{"type": "string", "enum": []string{"list", "get", "create", "reply", "edit", "resolve", "delete"}},
					"note_id":    map[string]any{"type": "string"},
					"thread_id":  map[string]any{"type": "string"},
					"message_id": map[string]any{"type": "string"},
					"body":       map[string]any{"type": "string"},
					"author":     map[string]any{"type": "string"},
					"scope":      map[string]any{"type": "string", "enum": []string{"inline", "block", "page"}},
					"block_id":   map[string]any{"type": "string"},
					"quote":      map[string]any{"type": "string"},
					"status":     map[string]any{"type": "string", "enum": []string{"open", "resolved", "all"}},
					"resolved":   map[string]any{"type": "boolean"},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "manage_skills",
			Description: "Agent Skills Hub: list, get, create, update, delete, sync, sync_status, import, reset_builtin.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":      map[string]any{"type": "string", "enum": []string{"list", "get", "create", "update", "delete", "sync", "sync_status", "import", "reset_builtin"}},
					"slug":        map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string"},
					"enabled":     map[string]any{"type": "boolean"},
					"targets":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"skill":       map[string]any{"type": "string"},
					"source_dir":  map[string]any{"type": "string"},
					"prune":       map[string]any{"type": "boolean"},
					"force":       map[string]any{"type": "boolean"},
					"dry_run":     map[string]any{"type": "boolean"},
					"permanent":   map[string]any{"type": "boolean"},
				},
				"required": []string{"action"},
			},
		},

		// ==================== Structured Spaces & Workspace Ops (4) ====================
		{
			Name:        "manage_collections",
			Description: "Structured Collections (databases), properties, views, records, and collection templates via action.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{
							"list", "get", "create", "update", "delete", "restore",
							"list_records", "create_record", "upsert_records", "update_record", "delete_record",
							"create_property", "update_property", "delete_property",
							"create_view", "update_view", "duplicate_view", "reorder_views", "delete_view",
							"list_templates", "get_template", "create_template", "update_template", "duplicate_template", "set_default_template", "delete_template", "instantiate_template",
						},
					},
					"collection":       map[string]any{"type": "string", "description": "Collection ID, prefix, or name"},
					"record":           map[string]any{"type": "string", "description": "Record ID, prefix, or title"},
					"property":         map[string]any{"type": "string"},
					"view":             map[string]any{"type": "string"},
					"template":         map[string]any{"type": "string"},
					"name":             map[string]any{"type": "string"},
					"title":            map[string]any{"type": "string"},
					"content":          map[string]any{"type": "string"},
					"folder":           map[string]any{"type": "string"},
					"type":             map[string]any{"type": "string"},
					"properties":       map[string]any{"type": "object"},
					"records":          map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
					"match_property":   map[string]any{"type": "string"},
					"options":          map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
					"tags":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"hidden":           map[string]any{"description": "Boolean on mutations or exclude|all|only on list"},
					"include_embedded": map[string]any{"type": "boolean"},
					"include_deleted":  map[string]any{"type": "boolean"},
					"limit":            map[string]any{"type": "integer"},
					"offset":           map[string]any{"type": "integer"},
				},
				"required": []string{"action"},
				"additionalProperties": true,
			},
		},
		{
			Name:        "manage_whiteboards",
			Description: "Infinite whiteboards (Canvas), shapes/connectors, note attachments, and Mermaid <-> Canvas conversion via action.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{
							"list", "get", "create", "update", "delete", "restore",
							"attach_note", "detach_note",
							"list_elements", "add_element", "update_element", "connect_elements", "delete_element", "clear_elements",
							"from_mermaid", "to_mermaid",
						},
					},
					"id":               map[string]any{"type": "string", "description": "Whiteboard ID, prefix, or title"},
					"whiteboard_id":    map[string]any{"type": "string"},
					"note_id":          map[string]any{"type": "string"},
					"element_id":       map[string]any{"type": "string"},
					"from_id":          map[string]any{"type": "string"},
					"to_id":            map[string]any{"type": "string"},
					"title":            map[string]any{"type": "string"},
					"folder":           map[string]any{"type": "string"},
					"type":             map[string]any{"type": "string"},
					"text":             map[string]any{"type": "string"},
					"label":            map[string]any{"type": "string"},
					"code":             map[string]any{"type": "string", "description": "Mermaid diagram code for from_mermaid"},
					"mermaid":          map[string]any{"type": "string", "description": "Alias for code in from_mermaid"},
					"routing":          map[string]any{"type": "string", "enum": []string{"straight", "curved", "orthogonal"}, "description": "Connector routing style for connect_elements"},
					"x":                map[string]any{"type": "number"},
					"y":                map[string]any{"type": "number"},
					"width":            map[string]any{"type": "number"},
					"height":           map[string]any{"type": "number"},
					"include_svg":      map[string]any{"type": "boolean"},
					"hidden":           map[string]any{"description": "Boolean on mutations or exclude|all|only on list"},
					"include_embedded": map[string]any{"type": "boolean"},
				},
				"required": []string{"action"},
				"additionalProperties": true,
			},
		},
		{
			Name:        "manage_media",
			Description: "Binary media & image uploads into the vault: upload (small base64 or local path), create_upload_url (preferred for large images via HTTP PUT multipart/raw), or fetch_url (download remote HTTP/HTTPS image directly).",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":      map[string]any{"type": "string", "enum": []string{"upload", "create_upload_url", "fetch_url"}},
					"file_path":   map[string]any{"type": "string"},
					"data_base64": map[string]any{"type": "string"},
					"url":         map[string]any{"type": "string"},
					"filename":    map[string]any{"type": "string"},
					"mime_type":   map[string]any{"type": "string"},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "manage_workspace",
			Description: "Folders, tags, note templates, lint auto-fixes, trash cleanup, sync, backup export, config, and app deep links via action.",
			Annotations: mut,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{
							"create_folder", "update_folder", "delete_folder", "restore_folder",
							"rename_tag", "delete_tag",
							"create_template", "update_template", "delete_template",
							"apply_lint_fixes", "empty_trash",
							"trigger_sync", "run_sync_gc", "export_zip", "update_config", "open_in_app", "seed_demo",
						},
					},
					"name":      map[string]any{"type": "string"},
					"folder":    map[string]any{"type": "string"},
					"parent":    map[string]any{"type": "string"},
					"icon":      map[string]any{"type": "string"},
					"id":        map[string]any{"type": "string"},
					"old_name":  map[string]any{"type": "string"},
					"new_name":  map[string]any{"type": "string"},
					"tag":       map[string]any{"type": "string"},
					"content":   map[string]any{"type": "string"},
					"scope":     map[string]any{"type": "string"},
					"url":       map[string]any{"type": "string"},
					"out_path":  map[string]any{"type": "string"},
					"hidden":    map[string]any{"type": "boolean"},
					"permanent": map[string]any{"type": "boolean"},
					"dry_run":   map[string]any{"type": "boolean"},
				},
				"required": []string{"action"},
				"additionalProperties": true,
			},
		},
	}
}

func extractAction(rawArgs json.RawMessage) (string, error) {
	var a struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(a.Action)), nil
}

func rewriteJSONField(rawArgs json.RawMessage, key string, val any) json.RawMessage {
	var m map[string]any
	if err := json.Unmarshal(rawArgs, &m); err != nil || m == nil {
		m = map[string]any{}
	}
	if val == nil {
		delete(m, key)
	} else {
		m[key] = val
	}
	b, _ := json.Marshal(m)
	return b
}

func (e *Engine) dispatchConsolidatedTool(ctx context.Context, reqID json.RawMessage, name string, rawArgs json.RawMessage) (*RPCResponse, bool) {
	switch name {
	case "get_context_pack":
		return e.handleGetContextPack(ctx, reqID, rawArgs), true

	case "get_note":
		return e.handleGetNoteProgressive(ctx, reqID, rawArgs), true

	case "search_notes":
		var probe struct {
			Query string `json:"query"`
			Mode  string `json:"mode"`
		}
		if err := json.Unmarshal(rawArgs, &probe); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if strings.TrimSpace(probe.Query) == "" {
			return e.dispatchLegacyToolCall(ctx, reqID, "list_notes", rawArgs), true
		}
		if strings.TrimSpace(probe.Mode) == "" {
			rawArgs = rewriteJSONField(rawArgs, "mode", "hybrid")
		}
		return e.dispatchLegacyToolCall(ctx, reqID, "search_notes", rawArgs), true

	case "recall_memories":
		var probe struct {
			Query       string `json:"query"`
			Project     string `json:"project"`
			Kind        string `json:"kind"`
			Mode        string `json:"mode"`
			Status      string `json:"status"`
			SourceAgent string `json:"source_agent"`
			Limit       int    `json:"limit"`
			Offset      int    `json:"offset"`
			PinnedOnly  bool   `json:"pinned_only"`
		}
		if err := json.Unmarshal(rawArgs, &probe); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		mode := strings.ToLower(strings.TrimSpace(probe.Mode))
		hasQuery := strings.TrimSpace(probe.Query) != ""
		if mode == "list" || (!hasQuery && (probe.Status != "" || probe.SourceAgent != "" || probe.Offset > 0 || probe.PinnedOnly)) {
			return e.dispatchLegacyToolCall(ctx, reqID, "list_memories", rawArgs), true
		}
		if probe.Status == "" && probe.SourceAgent == "" && !probe.PinnedOnly {
			return e.dispatchLegacyToolCall(ctx, reqID, "recall_memories", rawArgs), true
		}
		recallLimit := probe.Limit
		if recallLimit <= 0 {
			recallLimit = 10
		}
		res, err := e.ops.RecallMemories(ctx, noteops.RecallMemoriesInput{
			Query:   probe.Query,
			Project: probe.Project,
			Kind:    probe.Kind,
			Limit:   max(recallLimit*3, 30),
		})
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		wantStatus := strings.ToLower(strings.TrimSpace(probe.Status))
		wantAgent := strings.ToLower(strings.TrimSpace(probe.SourceAgent))
		filtered := make([]noteops.MemoryItem, 0, min(len(res.Items), recallLimit))
		for _, it := range res.Items {
			if wantStatus != "" && !strings.EqualFold(it.Status, wantStatus) {
				continue
			}
			if wantAgent != "" && !strings.EqualFold(it.SourceAgent, wantAgent) {
				continue
			}
			if probe.PinnedOnly && !it.Pinned {
				continue
			}
			filtered = append(filtered, it)
			if len(filtered) >= recallLimit {
				break
			}
		}
		res.Items = filtered
		res.Total = len(filtered)
		return toolResp(reqID, res, nil), true

	case "get_workspace_overview":
		act, err := extractAction(rawArgs)
		if err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if act == "" {
			act = "status"
		}
		overviewMap := map[string]string{
			"status":       "get_workspace_status",
			"folders":      "list_folders",
			"tags":         "list_tags",
			"graph":        "get_graph",
			"trash":        "list_trash",
			"lint":         "lint_workspace",
			"templates":    "list_templates",
			"get_template": "get_template",
			"sync_status":  "get_sync_status",
			"vaults":       "list_vaults",
			"config":       "get_workspace_config",
		}
		target, ok := overviewMap[act]
		if !ok {
			return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("unknown get_workspace_overview action %q", act)), true
		}
		if act == "graph" || act == "trash" {
			var hv struct {
				Hidden string `json:"hidden"`
			}
			if err := json.Unmarshal(rawArgs, &hv); err != nil {
				return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
			}
			if _, err := parseMCPVisibility(hv.Hidden); err != nil {
				return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
			}
		}
		return e.dispatchLegacyToolCall(ctx, reqID, target, rawArgs), true

	case "create_note":
		var probe struct {
			Template string `json:"template"`
		}
		if err := json.Unmarshal(rawArgs, &probe); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if strings.TrimSpace(probe.Template) != "" {
			return e.dispatchLegacyToolCall(ctx, reqID, "create_note_from_template", rawArgs), true
		}
		return e.dispatchLegacyToolCall(ctx, reqID, "create_note", rawArgs), true

	case "edit_note":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"append":           "append_note",
			"update_meta":      "update_note_meta",
			"delete":           "delete_note",
			"restore":          "restore_note",
			"link_mention":     "link_unlinked_mention",
			"export":           "export_note",
			"import_markdown":  "import_markdown",
			"list_revisions":   "list_note_revisions",
			"get_revision":     "get_note_revision",
			"create_revision":  "create_note_revision",
			"restore_revision": "restore_note_revision",
		}), true

	case "edit_blocks":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"list":    "list_note_blocks",
			"get":     "get_note_block",
			"insert":  "insert_note_blocks",
			"update":  "update_note_block",
			"convert": "convert_note_block",
			"move":    "move_note_block",
			"delete":  "delete_note_block",
		}), true

	case "manage_memory":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"remember":  "remember",
			"update":    "update_memory",
			"supersede": "supersede_memory",
			"verify":    "verify_memory",
			"delete":    "delete_memory",
			"import":    "import_external_memories",
			"export":    "export_memories",
			"list":      "list_memories",
			"recall":    "recall_memories",
		}), true

	case "manage_inbox":
		act, err := extractAction(rawArgs)
		if err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		switch act {
		case "triage":
			var tr struct {
				TriageAction string `json:"triage_action"`
			}
			_ = json.Unmarshal(rawArgs, &tr)
			if strings.TrimSpace(tr.TriageAction) == "" {
				return errorResp(reqID, ErrCodeInvalidParams, "triage_action is required when action=triage"), true
			}
			forwarded := rewriteJSONField(rawArgs, "action", strings.TrimSpace(tr.TriageAction))
			return e.dispatchLegacyToolCall(ctx, reqID, "triage_inbox_item", forwarded), true
		case "move", "archive", "restore_active", "trash", "promote_memory":
			forwarded := rewriteJSONField(rawArgs, "action", act)
			return e.dispatchLegacyToolCall(ctx, reqID, "triage_inbox_item", forwarded), true
		default:
			return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
				"list":          "list_inbox",
				"capture":       "capture_inbox",
				"snooze":        "snooze_inbox_item",
				"sweep":         "sweep_inbox",
				"get_policy":    "get_inbox_policy",
				"update_policy": "update_inbox_policy",
			}), true
		}

	case "manage_comments":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"list":    "list_comments",
			"get":     "get_comment_thread",
			"create":  "create_comment",
			"reply":   "reply_comment",
			"edit":    "edit_comment",
			"resolve": "resolve_comment",
			"delete":  "delete_comment",
		}), true

	case "manage_skills":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"list":          "list_skills",
			"get":           "get_skill",
			"create":        "create_skill",
			"update":        "update_skill",
			"delete":        "delete_skill",
			"sync":          "sync_skills",
			"sync_status":   "get_skill_sync_status",
			"import":        "import_skill",
			"reset_builtin": "reset_builtin_skill",
		}), true

	case "manage_collections":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"list":                 "list_collections",
			"get":                  "get_collection",
			"create":               "create_collection",
			"update":               "update_collection",
			"delete":               "delete_collection",
			"restore":              "restore_collection",
			"list_records":         "list_collection_records",
			"create_record":        "create_collection_record",
			"upsert_records":       "upsert_collection_records",
			"update_record":        "update_collection_record",
			"delete_record":        "delete_collection_record",
			"create_property":      "create_collection_property",
			"update_property":      "update_collection_property",
			"delete_property":      "delete_collection_property",
			"create_view":          "create_collection_view",
			"update_view":          "update_collection_view",
			"duplicate_view":       "duplicate_collection_view",
			"reorder_views":        "reorder_collection_views",
			"delete_view":          "delete_collection_view",
			"list_templates":       "collection_template_list",
			"get_template":         "collection_template_get",
			"create_template":      "collection_template_create",
			"update_template":      "collection_template_update",
			"duplicate_template":   "collection_template_duplicate",
			"set_default_template": "collection_template_set_default",
			"delete_template":      "collection_template_delete",
			"instantiate_template": "collection_template_instantiate",
		}), true

	case "manage_whiteboards":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"list":             "list_whiteboards",
			"get":              "get_whiteboard",
			"create":           "create_whiteboard",
			"update":           "update_whiteboard",
			"delete":           "delete_whiteboard",
			"restore":          "restore_whiteboard",
			"attach_note":      "attach_note_to_whiteboard",
			"detach_note":      "detach_note_from_whiteboard",
			"list_elements":    "list_whiteboard_elements",
			"add_element":      "add_whiteboard_element",
			"update_element":   "update_whiteboard_element",
			"connect_elements": "connect_whiteboard_elements",
			"delete_element":   "delete_whiteboard_element",
			"clear_elements":   "clear_whiteboard_elements",
			"from_mermaid":     "convert_mermaid_to_whiteboard",
			"to_mermaid":       "export_whiteboard_mermaid",
		}), true

	case "manage_media":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"upload":            "upload_blob",
			"create_upload_url": "create_blob_upload_url",
			"fetch_url":         "fetch_blob_url",
		}), true

	case "manage_workspace":
		return e.routeActionMap(ctx, reqID, name, rawArgs, map[string]string{
			"create_folder":    "create_folder",
			"update_folder":    "update_folder",
			"delete_folder":    "delete_folder",
			"restore_folder":   "restore_folder",
			"rename_tag":       "rename_tag",
			"delete_tag":       "delete_tag",
			"create_template":  "create_template",
			"update_template":  "update_template",
			"delete_template":  "delete_template",
			"apply_lint_fixes": "apply_lint_fixes",
			"empty_trash":      "empty_trash",
			"trigger_sync":     "trigger_sync",
			"run_sync_gc":      "run_sync_gc",
			"export_zip":       "export_workspace_zip",
			"update_config":    "update_workspace_config",
			"open_in_app":      "open_in_app",
			"seed_demo":        "seed_demo_workspace",
		}), true
	}
	return nil, false
}

func (e *Engine) routeActionMap(ctx context.Context, reqID json.RawMessage, toolName string, rawArgs json.RawMessage, mapping map[string]string) *RPCResponse {
	act, err := extractAction(rawArgs)
	if err != nil {
		return errorResp(reqID, ErrCodeInvalidParams, err.Error())
	}
	if act == "" {
		return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("action is required for %s", toolName))
	}
	target, ok := mapping[act]
	if !ok {
		return errorResp(reqID, ErrCodeInvalidParams, fmt.Sprintf("unknown %s action %q", toolName, act))
	}
	return e.dispatchLegacyToolCall(ctx, reqID, target, rawArgs)
}

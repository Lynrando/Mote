package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// EngineExtras attaches optional non-noteops capabilities (blobs, sync, vaults, desktop deep links)
// so MCP tools can manage the entire Mote application surface in both HTTP and direct stdio modes.
type EngineExtras struct {
	BlobService   *blob.Service
	UploadManager *blob.UploadManager
	PublicBaseURL string
	SyncStatusFn  func() any
	SyncNowFn     func(ctx context.Context) (any, error)
	SyncGCFn      func(ctx context.Context, dryRun bool) (any, error)
	DataDir       string
	OpenURLFn     func(rawURL string) error
}

func (e *Engine) uploadManager() *blob.UploadManager {
	if e.extras.UploadManager != nil {
		return e.extras.UploadManager
	}
	e.uploadMgrMu.Lock()
	defer e.uploadMgrMu.Unlock()
	if e.fallbackUploadMgr == nil {
		e.fallbackUploadMgr = blob.NewUploadManager(0, "")
	}
	return e.fallbackUploadMgr
}

// SetExtras configures optional host capabilities on the MCP Engine.
func (e *Engine) SetExtras(ext EngineExtras) {
	if e == nil {
		return
	}
	e.extras = ext
}

func (e *Engine) workspaceExtToolDefinitions() []toolDefinition {
	return []toolDefinition{
		// --- Skills ---
		{
			Name:        "list_skills",
			Description: "List all managed Agent Skills in Mote's Skills system folder along with sync configuration and per-app sync status.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "get_skill",
			Description: "Read a Skill from Mote's Skills system folder by slug or ID, including full SKILL.md and reference file contents.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug": map[string]any{"type": "string", "description": "Skill slug (e.g. 'mote', 'mote-inbox-organizer') or ID"},
				},
				"required": []string{"slug"},
			},
		},
		{
			Name:        "create_skill",
			Description: "Create a new custom Agent Skill inside Mote's Skills system folder.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug":        map[string]any{"type": "string", "description": "Kebab-case skill identifier (e.g. 'weekly-review')"},
					"description": map[string]any{"type": "string", "description": "Short description written into YAML frontmatter"},
					"content":     map[string]any{"type": "string", "description": "Full Markdown body for SKILL.md"},
					"enabled":     map[string]any{"type": "boolean", "description": "Whether the skill is enabled for external sync (default true)"},
					"targets":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional target app overrides (agents, claude, codex, cursor, agy, opencode, windsurf)"},
				},
				"required": []string{"slug", "content"},
			},
		},
		{
			Name:        "update_skill",
			Description: "Update an existing Skill's content, description, enabled state, or target app overrides inside Mote's Skills folder.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug":        map[string]any{"type": "string", "description": "Skill slug or ID"},
					"description": map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string"},
					"enabled":     map[string]any{"type": "boolean"},
					"targets":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"slug"},
			},
		},
		{
			Name:        "delete_skill",
			Description: "Soft-delete (or permanently delete) a Skill from Mote's Skills folder.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug":      map[string]any{"type": "string", "description": "Skill slug or ID"},
					"permanent": map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"slug"},
			},
		},
		{
			Name:        "reset_builtin_skill",
			Description: "Restore a built-in Mote Skill (mote, mote-inbox-organizer, mote-workspace-lint, mote-agent-memory) to its canonical bundled version while saving a revision backup.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug": map[string]any{"type": "string", "description": "Built-in skill slug"},
				},
				"required": []string{"slug"},
			},
		},
		{
			Name:        "sync_skills",
			Description: "Safely sync enabled Mote Skills to external agent directories (agents, claude, codex, cursor, agy, opencode, windsurf, or custom_dir) with .mote-skill.json ownership protection.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"skill":      map[string]any{"type": "string", "description": "Optional single skill slug (empty or 'all' syncs all enabled skills)"},
					"targets":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Target apps (empty uses saved workspace config)"},
					"custom_dir": map[string]any{"type": "string", "description": "Optional custom output directory"},
					"prune":      map[string]any{"type": "boolean", "default": false, "description": "Remove previously Mote-managed dirs for disabled/deleted skills"},
					"force":      map[string]any{"type": "boolean", "default": false, "description": "Override unmanaged directories without .mote-skill.json"},
					"dry_run":    map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			Name:        "get_skill_sync_status",
			Description: "Inspect the current skill sync configuration and drift status across external AI agent directories.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "import_skill",
			Description: "Import an external skill directory (containing SKILL.md) from disk into Mote's Skills system folder.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dir":  map[string]any{"type": "string", "description": "Absolute path to external skill directory"},
					"slug": map[string]any{"type": "string", "description": "Optional override slug"},
				},
				"required": []string{"dir"},
			},
		},

		// --- Inbox ---
		{
			Name:        "list_inbox",
			Description: "List memos in Mote's Inbox system folder along with lifecycle stage (active/stale), countdown days, and active policy.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"state":  map[string]any{"type": "string", "enum": []string{"active", "stale", "all"}, "default": "all"},
					"query":  map[string]any{"type": "string"},
					"tag":    map[string]any{"type": "string"},
					"limit":  map[string]any{"type": "integer", "default": 50},
					"offset": map[string]any{"type": "integer", "default": 0},
				},
			},
		},
		{
			Name:        "capture_inbox",
			Description: "Zero-friction Memos-style capture directly into Mote's Inbox system folder (starts Active lifecycle timer).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"content": map[string]any{"type": "string", "description": "Markdown memo text (inline #tags supported)"},
					"title":   map[string]any{"type": "string", "description": "Optional title"},
					"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"pinned":  map[string]any{"type": "boolean", "description": "Star/pin memo (exempts from auto-expiration when policy exempt_favorites=true)"},
				},
				"required": []string{"content"},
			},
		},
		{
			Name:        "triage_inbox_item",
			Description: "Triage an Inbox memo: move to permanent folder/collection (clears expiry timer), promote to Agent Memory, archive to Stale, restore to Active, snooze, or trash.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":             map[string]any{"type": "string", "description": "Inbox note UUID or prefix"},
					"action":         map[string]any{"type": "string", "enum": []string{"move", "archive", "restore_active", "snooze", "trash", "promote_memory"}},
					"folder":         map[string]any{"type": "string", "description": "Target folder path or ID (when action=move)"},
					"collection":     map[string]any{"type": "string", "description": "Target collection name or ID (when action=move)"},
					"title":          map[string]any{"type": "string", "description": "Optional refined title"},
					"tags":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"snooze_days":    map[string]any{"type": "integer"},
					"memory_kind":    map[string]any{"type": "string"},
					"memory_scope":   map[string]any{"type": "string"},
					"memory_project": map[string]any{"type": "string"},
				},
				"required": []string{"id", "action"},
			},
		},
		{
			Name:        "snooze_inbox_item",
			Description: "Reset an Inbox memo back to Active state and extend its lifecycle timer.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":   map[string]any{"type": "string", "description": "Inbox note UUID or prefix"},
					"days": map[string]any{"type": "integer", "description": "Snooze extension days (default policy stale_after_days)"},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "sweep_inbox",
			Description: "Run the two-stage Inbox lifecycle sweep (Active -> Stale after T1 days, Stale -> Trash after T2 days, respecting starred exemptions).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dry_run": map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			Name:        "get_inbox_policy",
			Description: "Read Mote's synced Inbox two-stage auto-transition and auto-delete policy.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "update_inbox_policy",
			Description: "Update Mote's synced Inbox lifecycle policy (stale_after_days >= 1, auto_delete_after_days >= 1, exempt_favorites, reset_timer_on_edit, quick_note_default, delete_mode). Automatic transitions (Active -> Stale -> Trash) are always enabled and cannot be turned off.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"quick_note_default":     map[string]any{"type": "boolean"},
					"stale_after_days":       map[string]any{"type": "integer", "minimum": 1, "description": "Days in Active before moving to Stale (minimum 1; cannot be disabled)"},
					"auto_delete_after_days": map[string]any{"type": "integer", "minimum": 1, "description": "Days in Stale before moving to Trash (minimum 1; cannot be disabled)"},
					"delete_after_days":      map[string]any{"type": "integer", "minimum": 1, "description": "Alias for auto_delete_after_days (minimum 1; cannot be disabled)"},
					"delete_mode":            map[string]any{"type": "string", "enum": []string{"trash", "permanent"}},
					"exempt_favorites":       map[string]any{"type": "boolean"},
					"reset_timer_on_edit":    map[string]any{"type": "boolean"},
				},
			},
		},

		// --- Workspace Lint ---
		{
			Name:        "lint_workspace",
			Description: "Run deterministic workspace lint checks (broken wikilinks, broken assets, unlinked mentions, orphan notes, duplicate titles, tag case drift, stale inbox/memory).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope": map[string]any{"type": "string", "enum": []string{"all", "links", "structure", "hygiene", "inbox", "memory"}, "default": "all"},
				},
			},
		},
		{
			Name:        "apply_lint_fixes",
			Description: "Apply safe, deterministic workspace lint auto-fixes (e.g. linking unlinked mentions, unifying tag case drift). Supports dry_run preview.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope":   map[string]any{"type": "string", "default": "all"},
					"ids":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional specific LintFinding IDs to fix"},
					"dry_run": map[string]any{"type": "boolean", "default": false},
				},
			},
		},

		// --- Unified Agent Memory ---
		{
			Name:        "list_memories",
			Description: "List entries in Mote's unified Agent Memory Collection with filtering by kind, scope, project, source_agent, status, pinned, or query.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind":         map[string]any{"type": "string"},
					"scope":        map[string]any{"type": "string"},
					"project":      map[string]any{"type": "string"},
					"source_agent": map[string]any{"type": "string"},
					"status":       map[string]any{"type": "string"},
					"pinned_only":  map[string]any{"type": "boolean"},
					"query":        map[string]any{"type": "string"},
					"limit":        map[string]any{"type": "integer", "default": 50},
					"offset":       map[string]any{"type": "integer", "default": 0},
				},
			},
		},
		{
			Name:        "recall_memories",
			Description: "Multilingual (English & CJK) hybrid FTS5 + TF-IDF relevance-weighted recall of Active cross-agent memories tailored to a task query and optional project context.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":   map[string]any{"type": "string", "description": "Current task, natural-language question, or keywords (English or CJK)"},
					"project": map[string]any{"type": "string", "description": "Optional repository or project name to boost project-scoped memories"},
					"kind":    map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer", "default": 12},
				},
			},
		},
		{
			Name:        "remember",
			Description: "Save a lean long-term memory entry into Mote's single unified Memory Collection (Kind, Source Agent, Status, Pinned, optional Project & Tags). Automatically deduplicates and refreshes matching active memories across agents unless force_new is true.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":        map[string]any{"type": "string", "description": "Concise single-sentence memory summary"},
					"content":      map[string]any{"type": "string", "description": "Supporting details, rationale, or examples in Markdown"},
					"kind":         map[string]any{"type": "string", "enum": []string{"preference", "fact", "decision", "project", "workflow", "person", "rule"}},
					"project":      map[string]any{"type": "string", "description": "Optional repository or project name (leave empty for global memory)"},
					"source_agent": map[string]any{"type": "string", "enum": []string{"manual", "claude", "cursor", "codex", "agy", "opencode", "other"}},
					"status":       map[string]any{"type": "string", "enum": []string{"active", "needs_review", "superseded", "archived"}},
					"pinned":       map[string]any{"type": "boolean"},
					"tags":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"force_new":    map[string]any{"type": "boolean", "description": "Set true to bypass cross-agent deduplication and always create a separate entry"},
				},
				"required": []string{"title"},
			},
		},
		{
			Name:        "update_memory",
			Description: "Update an existing Memory entry's title, content, kind, project, source_agent, status, pinned flag, or tags.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":           map[string]any{"type": "string", "description": "Memory note UUID or prefix"},
					"title":        map[string]any{"type": "string"},
					"content":      map[string]any{"type": "string"},
					"kind":         map[string]any{"type": "string"},
					"project":      map[string]any{"type": "string"},
					"source_agent": map[string]any{"type": "string"},
					"status":       map[string]any{"type": "string"},
					"pinned":       map[string]any{"type": "boolean"},
					"tags":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "supersede_memory",
			Description: "Replace an outdated Memory entry with a new Active memory while marking the old entry 'superseded' and linking them.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"old_id":       map[string]any{"type": "string", "description": "UUID or prefix of the outdated memory"},
					"title":        map[string]any{"type": "string"},
					"content":      map[string]any{"type": "string"},
					"kind":         map[string]any{"type": "string"},
					"project":      map[string]any{"type": "string"},
					"source_agent": map[string]any{"type": "string"},
					"pinned":       map[string]any{"type": "boolean"},
					"tags":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"old_id", "title"},
			},
		},
		{
			Name:        "verify_memory",
			Description: "Mark a Memory entry as verified today and ensure its status is Active.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Memory note UUID or prefix"},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "delete_memory",
			Description: "Soft-delete (or permanently delete) a Memory entry.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":        map[string]any{"type": "string"},
					"permanent": map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "import_external_memories",
			Description: "Scan and deduplicate external agent memory/rule files (Claude, Cursor, Codex, Antigravity, or custom_path) into Mote's Memory Collection.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"from":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Sources: claude, cursor, codex, agy, all"},
					"custom_path":       map[string]any{"type": "string", "description": "Optional custom Markdown/rule file or directory"},
					"mark_needs_review": map[string]any{"type": "boolean", "default": false},
					"dry_run":           map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			Name:        "export_memories",
			Description: "Compile Active/Pinned memories into fenced <!-- mote:memory:start/end --> blocks in external agent files (Claude, Codex, Cursor, AGY, or file_path) without disturbing surrounding user prose.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"targets":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"file_path":   map[string]any{"type": "string"},
					"project":     map[string]any{"type": "string"},
					"pinned_only": map[string]any{"type": "boolean", "default": false},
					"dry_run":     map[string]any{"type": "boolean", "default": false},
				},
			},
		},

		// --- Full Workspace Parity Tools ---
		{
			Name:        "get_graph",
			Description: "Query the workspace Knowledge Graph (nodes and edges across notes, collections, whiteboards), optionally scoped to N hops around a focus note.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"focus":          map[string]any{"type": "string", "description": "Optional note ID/prefix/title to center neighborhood subgraph"},
					"hops":           map[string]any{"type": "integer", "default": 2},
					"include_hidden": map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			Name:        "list_trash",
			Description: "List all soft-deleted Notes, Folders, Collections, and Whiteboards currently in Trash.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"include_hidden": map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			Name:        "restore_note",
			Description: "Restore a soft-deleted note from Trash (resets Inbox timer back to Active if it belongs to Inbox).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Soft-deleted note UUID or prefix"},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "empty_trash",
			Description: "Permanently purge all soft-deleted notes, folders, collections, and whiteboards from Trash.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"include_hidden": map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			Name:        "rename_tag",
			Description: "Rename or merge a global tag across all notes and inline tags.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"old_tag": map[string]any{"type": "string"},
					"new_tag": map[string]any{"type": "string"},
				},
				"required": []string{"old_tag", "new_tag"},
			},
		},
		{
			Name:        "delete_tag",
			Description: "Delete a tag globally from the workspace tag registry and all notes.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tag": map[string]any{"type": "string"},
				},
				"required": []string{"tag"},
			},
		},
		{
			Name:        "upload_blob",
			Description: "Upload an image or file into Mote's content-addressed blob store. Supports: (1) url (remote http/https image URL), (2) base64 (small files <= 100 KB; accepts raw base64 or data:...;base64,...), (3) chunked base64 (chunk_base64 + sequential chunk_index starting at 0, pass upload_id on subsequent chunks, set final=true on last chunk), or (4) file_path (local Mote server only). For large local files when shell/HTTP upload is available, prefer create_blob_upload_url for direct binary HTTP PUT/multipart upload without base64. Embed the returned sha256 into notes via Markdown `![caption](/api/v1/blobs/<sha256>)` / `![caption](assets/<sha256>)` or via insert_note_blocks `{type: 'moteImage', sha256: '<sha256>', caption: '...'}` (or `type: 'moteAttachment'` with `sha256` + `filename`).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url":          map[string]any{"type": "string", "description": "Remote http(s):// image URL to download and localize"},
					"file_path":    map[string]any{"type": "string", "description": "Absolute local file path to upload (local server only)"},
					"base64":       map[string]any{"type": "string", "description": "Single-shot base64 binary content (best for small files <= 100 KB)"},
					"upload_id":    map[string]any{"type": "string", "description": "Chunked upload session ID returned by chunk 0"},
					"chunk_base64": map[string]any{"type": "string", "description": "Base64-encoded slice for multi-step chunked upload"},
					"chunk_index":  map[string]any{"type": "integer", "description": "Zero-based sequential chunk index (0, 1, 2, ...)"},
					"final":        map[string]any{"type": "boolean", "description": "Set true on the last chunk (or alone with upload_id) to finalize and store the blob"},
					"content_type": map[string]any{"type": "string", "description": "Optional MIME type (e.g. image/png, image/webp); auto-detected if omitted"},
				},
			},
		},
		{
			Name:        "create_blob_upload_url",
			Description: "Generate a short-lived (5 min), single-use HTTP upload URL for uploading large local images or files directly via HTTP PUT (raw binary) or POST (multipart/form-data field 'file') without sending base64 in tool arguments. After uploading, embed the returned sha256 in notes using Markdown `![caption](/api/v1/blobs/<sha256>)` (or `assets/<sha256>`) or structured insert_note_blocks `{type: 'moteImage', sha256: '<sha256>', caption: '...'}` / `{type: 'moteAttachment', sha256: '<sha256>', filename: '...'}`.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"content_type": map[string]any{"type": "string", "description": "Optional MIME type hint (e.g. image/png, image/jpeg, image/webp, application/pdf)"},
					"filename":     map[string]any{"type": "string", "description": "Optional filename hint (e.g. diagram.png)"},
				},
			},
		},
		{
			Name:        "fetch_blob_url",
			Description: "Download and localize a remote http(s) image URL into Mote's content-addressed blob store. For local files, use create_blob_upload_url (direct HTTP PUT/multipart) or chunked upload_blob.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{"type": "string"},
				},
				"required": []string{"url"},
			},
		},
		{
			Name:        "create_note_revision",
			Description: "Create an explicit point-in-time version snapshot of a note.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id": map[string]any{"type": "string"},
				},
				"required": []string{"note_id"},
			},
		},
		{
			Name:        "export_workspace_zip",
			Description: "Export the entire Mote workspace (Markdown notes + assets) to a local ZIP archive file.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"out_path":      map[string]any{"type": "string", "description": "Destination .zip file path"},
					"include_trash": map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"out_path"},
			},
		},
		{
			Name:        "import_markdown",
			Description: "Import one or more Markdown files into Mote (optionally targeting a folder).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"files": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"path":    map[string]any{"type": "string"},
								"content": map[string]any{"type": "string"},
							},
						},
					},
					"folder": map[string]any{"type": "string"},
				},
				"required": []string{"files"},
			},
		},
		{
			Name:        "get_sync_status",
			Description: "Inspect E2EE cloud-folder sync configuration, lock state, and recent sync status.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "trigger_sync",
			Description: "Trigger an immediate E2EE cloud-folder sync cycle.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "run_sync_gc",
			Description: "Run garbage collection on old E2EE sync snapshots/blobs.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dry_run": map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			Name:        "get_workspace_config",
			Description: "Read synced workspace preferences (workspace_prefs) including Inbox policy and Skills sync config.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "update_workspace_config",
			Description: "Set a synced workspace preference key/value in workspace_prefs.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":   map[string]any{"type": "string"},
					"value": map[string]any{"description": "JSON value to persist"},
				},
				"required": []string{"key", "value"},
			},
		},
		{
			Name:        "list_vaults",
			Description: "List the active Mote vault directory and recent vaults registered on this machine.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "get_workspace_status",
			Description: "Return a high-level health and inventory summary of the workspace (notes, folders, collections, inbox active/stale, skills, memories, trash, comments).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "open_in_app",
			Description: "Open a note, inbox, skills hub, memory collection, or mote:// deep link directly inside the running Mote desktop window.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{"type": "string", "description": "mote:// deep link (e.g. mote://inbox, mote://skills, mote://memory, mote://note/<id>)"},
				},
				"required": []string{"url"},
			},
		},
	}
}

func (e *Engine) handleWorkspaceExtToolCall(ctx context.Context, reqID json.RawMessage, name string, rawArgs json.RawMessage) (*RPCResponse, bool) {
	switch name {
	case "list_skills":
		res, err := e.ops.ListSkills(ctx, "")
		return toolResp(reqID, res, err), true

	case "get_skill":
		var a struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.GetSkill(ctx, a.Slug, "")
		return toolResp(reqID, res, err), true

	case "create_skill":
		var in noteops.CreateSkillInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CreateSkill(ctx, in)
		return toolResp(reqID, res, err), true

	case "update_skill":
		var a struct {
			Slug        string   `json:"slug"`
			Description *string  `json:"description"`
			Content     *string  `json:"content"`
			Enabled     *bool    `json:"enabled"`
			Targets     []string `json:"targets"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		var rawMap map[string]any
		_ = json.Unmarshal(rawArgs, &rawMap)
		_, hasTargets := rawMap["targets"]
		res, err := e.ops.UpdateSkill(ctx, a.Slug, noteops.UpdateSkillInput{
			Description: a.Description,
			Content:     a.Content,
			Enabled:     a.Enabled,
			Targets:     a.Targets,
			SetTargets:  hasTargets,
		})
		return toolResp(reqID, res, err), true

	case "delete_skill":
		var a struct {
			Slug      string `json:"slug"`
			Permanent bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		err := e.ops.DeleteSkill(ctx, a.Slug, a.Permanent)
		return toolResp(reqID, map[string]any{"deleted": true, "slug": a.Slug}, err), true

	case "reset_builtin_skill":
		var a struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ResetBuiltinSkill(ctx, a.Slug)
		return toolResp(reqID, res, err), true

	case "sync_skills":
		var in noteops.SyncSkillsInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.SyncSkills(ctx, in)
		return toolResp(reqID, res, err), true

	case "get_skill_sync_status":
		res, err := e.ops.ListSkills(ctx, "")
		return toolResp(reqID, res, err), true

	case "import_skill":
		var a struct {
			Dir  string `json:"dir"`
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ImportSkillDir(ctx, a.Dir, a.Slug)
		return toolResp(reqID, res, err), true

	case "list_inbox":
		var in noteops.ListInboxInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ListInbox(ctx, in)
		return toolResp(reqID, res, err), true

	case "capture_inbox":
		var in noteops.CaptureInboxInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CaptureInbox(ctx, in)
		return toolResp(reqID, res, err), true

	case "triage_inbox_item":
		var a struct {
			ID string `json:"id"`
			noteops.TriageInboxInput
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.TriageInboxItem(ctx, a.ID, a.TriageInboxInput)
		return toolResp(reqID, res, err), true

	case "snooze_inbox_item":
		var a struct {
			ID   string `json:"id"`
			Days int    `json:"days"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.SnoozeInboxItem(ctx, a.ID, a.Days)
		return toolResp(reqID, res, err), true

	case "sweep_inbox":
		var a struct {
			DryRun bool `json:"dry_run"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.SweepInbox(ctx, a.DryRun)
		return toolResp(reqID, res, err), true

	case "get_inbox_policy":
		res, err := e.ops.GetInboxPolicy(ctx)
		return toolResp(reqID, res, err), true

	case "update_inbox_policy":
		cur, err := e.ops.GetInboxPolicy(ctx)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		var patch struct {
			Enabled             *bool   `json:"enabled"`
			QuickNoteDefault    *bool   `json:"quick_note_default"`
			StaleAfterDays      *int    `json:"stale_after_days"`
			AutoDeleteAfterDays *int    `json:"auto_delete_after_days"`
			DeleteAfterDays     *int    `json:"delete_after_days"`
			DeleteMode          *string `json:"delete_mode"`
			ExemptFavorites     *bool   `json:"exempt_favorites"`
			ResetTimerOnEdit    *bool   `json:"reset_timer_on_edit"`
		}
		if err := json.Unmarshal(rawArgs, &patch); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if patch.Enabled != nil {
			cur.Enabled = *patch.Enabled
		}
		if patch.QuickNoteDefault != nil {
			cur.QuickNoteDefault = *patch.QuickNoteDefault
		}
		if patch.StaleAfterDays != nil {
			cur.StaleAfterDays = *patch.StaleAfterDays
		}
		if patch.AutoDeleteAfterDays != nil {
			cur.AutoDeleteAfterDays = *patch.AutoDeleteAfterDays
		} else if patch.DeleteAfterDays != nil {
			cur.AutoDeleteAfterDays = *patch.DeleteAfterDays
		}
		if patch.DeleteMode != nil {
			cur.DeleteMode = *patch.DeleteMode
		}
		if patch.ExemptFavorites != nil {
			cur.ExemptFavorites = *patch.ExemptFavorites
		}
		if patch.ResetTimerOnEdit != nil {
			cur.ResetTimerOnEdit = *patch.ResetTimerOnEdit
		}
		res, err := e.ops.UpdateInboxPolicy(ctx, cur)
		return toolResp(reqID, res, err), true

	case "lint_workspace":
		var a struct {
			Scope string `json:"scope"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.LintWorkspace(ctx, a.Scope)
		return toolResp(reqID, res, err), true

	case "apply_lint_fixes":
		var in noteops.ApplyLintFixesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ApplyLintFixes(ctx, in)
		return toolResp(reqID, res, err), true

	case "list_memories":
		var in noteops.ListMemoriesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ListMemories(ctx, in)
		return toolResp(reqID, res, err), true

	case "recall_memories":
		var in noteops.RecallMemoriesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.RecallMemories(ctx, in)
		return toolResp(reqID, res, err), true

	case "remember":
		var in noteops.RememberInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.Remember(ctx, in)
		return toolResp(reqID, res, err), true

	case "update_memory":
		var a struct {
			ID string `json:"id"`
			noteops.UpdateMemoryInput
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		var rawMap map[string]any
		_ = json.Unmarshal(rawArgs, &rawMap)
		if _, hasTags := rawMap["tags"]; hasTags {
			a.SetTags = true
		}
		res, err := e.ops.UpdateMemory(ctx, a.ID, a.UpdateMemoryInput)
		return toolResp(reqID, res, err), true

	case "supersede_memory":
		var a struct {
			OldID string `json:"old_id"`
			noteops.RememberInput
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.SupersedeMemory(ctx, a.OldID, a.RememberInput)
		return toolResp(reqID, res, err), true

	case "verify_memory":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.VerifyMemory(ctx, a.ID)
		return toolResp(reqID, res, err), true

	case "delete_memory":
		var a struct {
			ID        string `json:"id"`
			Permanent bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		err := e.ops.DeleteMemory(ctx, a.ID, a.Permanent)
		return toolResp(reqID, map[string]any{"deleted": true, "id": a.ID}, err), true

	case "import_external_memories":
		var in noteops.ImportExternalMemoriesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ImportExternalMemories(ctx, in)
		return toolResp(reqID, res, err), true

	case "export_memories":
		var in noteops.ExportMemoriesInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ExportMemories(ctx, in)
		return toolResp(reqID, res, err), true

	case "get_graph":
		var a struct {
			Focus         string `json:"focus"`
			Hops          int    `json:"hops"`
			IncludeHidden bool   `json:"include_hidden"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		vis := noteops.VisibilityExcludeHidden
		if a.IncludeHidden {
			vis = noteops.VisibilityAll
		}
		res, err := e.ops.GetGraph(ctx, a.Focus, a.Hops, vis)
		return toolResp(reqID, res, err), true

	case "list_trash":
		var a struct {
			IncludeHidden bool `json:"include_hidden"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		vis := noteops.VisibilityExcludeHidden
		if a.IncludeHidden {
			vis = noteops.VisibilityAll
		}
		res, err := e.ops.ListTrash(ctx, vis)
		return toolResp(reqID, res, err), true

	case "restore_note":
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.RestoreNote(ctx, a.ID)
		return toolResp(reqID, res, err), true

	case "empty_trash":
		var a struct {
			IncludeHidden bool `json:"include_hidden"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		vis := noteops.VisibilityExcludeHidden
		if a.IncludeHidden {
			vis = noteops.VisibilityAll
		}
		inv, err := e.ops.ListTrash(ctx, vis)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		var nCnt, fCnt, cCnt, bCnt int
		for _, n := range inv.Notes {
			if _, err := e.ops.DeleteNote(ctx, n.ID, true); err == nil {
				nCnt++
			}
		}
		for _, w := range inv.Whiteboards {
			if _, err := e.ops.DeleteWhiteboard(ctx, w.ID, true); err == nil {
				bCnt++
			}
		}
		for _, c := range inv.Collections {
			if _, err := e.ops.DeleteCollection(ctx, c.ID, true); err == nil {
				cCnt++
			}
		}
		for _, f := range inv.Folders {
			if _, err := e.ops.DeleteFolder(ctx, f.ID, true); err == nil {
				fCnt++
			}
		}
		return toolResp(reqID, map[string]any{
			"deleted_notes":       nCnt,
			"deleted_folders":     fCnt,
			"deleted_collections": cCnt,
			"deleted_whiteboards": bCnt,
		}, nil), true

	case "rename_tag":
		var a struct {
			OldTag string `json:"old_tag"`
			NewTag string `json:"new_tag"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.RenameTag(ctx, a.OldTag, a.NewTag)
		return toolResp(reqID, res, err), true

	case "delete_tag":
		var a struct {
			Tag string `json:"tag"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.DeleteTag(ctx, a.Tag)
		return toolResp(reqID, res, err), true

	case "upload_blob":
		if e.extras.BlobService == nil {
			return toolResp(reqID, nil, fmt.Errorf("blob service unavailable")), true
		}
		var a struct {
			URL         string `json:"url"`
			FilePath    string `json:"file_path"`
			Base64      string `json:"base64"`
			UploadID    string `json:"upload_id"`
			ChunkBase64 string `json:"chunk_base64"`
			ChunkIndex  int    `json:"chunk_index"`
			Final       bool   `json:"final"`
			ContentType string `json:"content_type"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		// Mode 1: Disk-backed chunked base64 upload (for pure-MCP clients uploading larger binaries).
		if strings.TrimSpace(a.UploadID) != "" || strings.TrimSpace(a.ChunkBase64) != "" || a.Final {
			mgr := e.uploadManager()
			uploadID := strings.TrimSpace(a.UploadID)
			ct := strings.TrimSpace(a.ContentType)
			var progress blob.ChunkAppendResult
			if strings.TrimSpace(a.ChunkBase64) != "" || uploadID == "" {
				decoded, detectedCT, decErr := blob.DecodeBase64Payload(a.ChunkBase64, ct)
				if decErr != nil {
					return toolResp(reqID, nil, fmt.Errorf("invalid chunk_base64: %w", decErr)), true
				}
				ct = detectedCT
				if len(decoded) == 0 && !a.Final {
					return errorResp(reqID, ErrCodeInvalidParams, "chunk_base64 is required when final is false"), true
				}
				if len(decoded) > 0 || uploadID == "" {
					var appErr error
					progress, appErr = mgr.AppendChunk(uploadID, a.ChunkIndex, decoded, ct)
					if appErr != nil {
						return toolResp(reqID, nil, appErr), true
					}
					uploadID = progress.UploadID
				}
			}
			if !a.Final {
				return toolResp(reqID, progress, nil), true
			}
			res, finErr := mgr.FinalizeChunkSession(ctx, e.extras.BlobService, uploadID, ct)
			return toolResp(reqID, res, finErr), true
		}
		// Mode 2: Remote image URL localization.
		if strings.TrimSpace(a.URL) != "" {
			res, err := e.extras.BlobService.FetchURL(ctx, a.URL)
			return toolResp(reqID, res, err), true
		}
		// Mode 3: Local file path (local server only) or single-shot base64.
		var data []byte
		var err error
		ct := strings.TrimSpace(a.ContentType)
		if strings.TrimSpace(a.FilePath) != "" {
			data, err = os.ReadFile(a.FilePath)
			if err != nil {
				return toolResp(reqID, nil, err), true
			}
		} else if strings.TrimSpace(a.Base64) != "" {
			data, ct, err = blob.DecodeBase64Payload(a.Base64, ct)
			if err != nil {
				return toolResp(reqID, nil, err), true
			}
		} else {
			return errorResp(reqID, ErrCodeInvalidParams, "provide url, chunk_base64, base64, or file_path (or call create_blob_upload_url for direct HTTP upload)"), true
		}
		res, err := e.extras.BlobService.Upload(ctx, ct, bytes.NewReader(data), nil, nil)
		return toolResp(reqID, res, err), true

	case "create_blob_upload_url":
		if e.extras.BlobService == nil {
			return toolResp(reqID, nil, fmt.Errorf("blob service unavailable")), true
		}
		var a struct {
			ContentType string `json:"content_type"`
			Filename    string `json:"filename"`
		}
		if len(bytes.TrimSpace(rawArgs)) > 0 {
			if err := json.Unmarshal(rawArgs, &a); err != nil {
				return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
			}
		}
		baseURL := RequestBaseURLFromContext(ctx)
		if baseURL == "" {
			baseURL = strings.TrimRight(strings.TrimSpace(e.extras.PublicBaseURL), "/")
		}
		if baseURL == "" {
			return toolResp(reqID, nil, fmt.Errorf("HTTP upload URL is unavailable in stdio mode; use upload_blob with file_path, url, or chunk_base64")), true
		}
		ticket, err := e.uploadManager().CreateTicket("", a.ContentType, a.Filename)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		uploadURL := baseURL + "/api/v1/blobs/upload/" + ticket.Token
		ctHint := strings.TrimSpace(a.ContentType)
		if ctHint == "" {
			ctHint = "application/octet-stream"
		}
		fileHint := strings.TrimSpace(a.Filename)
		if fileHint == "" {
			fileHint = "image.png"
		}
		return toolResp(reqID, map[string]any{
			"upload_url":         uploadURL,
			"method":             "PUT",
			"accepts":            []string{"PUT (raw binary body)", "POST (multipart/form-data field 'file' or raw binary body)"},
			"content_type":       ctHint,
			"max_bytes":          ticket.MaxBytes,
			"expires_in_seconds": int(blob.UploadTicketTTL / 1e9),
			"expires_at":         ticket.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"),
			"curl_example":       fmt.Sprintf("curl -sS -X PUT --data-binary @%s -H 'Content-Type: %s' '%s'", fileHint, ctHint, uploadURL),
			"embed_hint":         "After uploading, insert into a note via Markdown `![caption](/api/v1/blobs/<sha256>)` or insert_note_blocks `{type: 'moteImage', sha256: '<sha256>', caption: '...'}` (for files: `{type: 'moteAttachment', sha256: '<sha256>', filename: '...'}`).",
		}, nil), true

	case "fetch_blob_url":
		if e.extras.BlobService == nil {
			return toolResp(reqID, nil, fmt.Errorf("blob service unavailable")), true
		}
		var a struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.extras.BlobService.FetchURL(ctx, a.URL)
		return toolResp(reqID, res, err), true

	case "create_note_revision":
		var a struct {
			NoteID string `json:"note_id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.CreateNoteRevision(ctx, a.NoteID)
		return toolResp(reqID, res, err), true

	case "export_workspace_zip":
		var a struct {
			OutPath      string `json:"out_path"`
			IncludeTrash bool   `json:"include_trash"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		if strings.TrimSpace(a.OutPath) == "" {
			return errorResp(reqID, ErrCodeInvalidParams, "out_path is required"), true
		}
		var buf bytes.Buffer
		if err := e.ops.ExportWorkspaceZip(ctx, e.extras.BlobService, &buf, a.IncludeTrash); err != nil {
			return toolResp(reqID, nil, err), true
		}
		if err := os.MkdirAll(filepath.Dir(a.OutPath), 0o755); err != nil {
			return toolResp(reqID, nil, err), true
		}
		if err := os.WriteFile(a.OutPath, buf.Bytes(), 0o644); err != nil {
			return toolResp(reqID, nil, err), true
		}
		return toolResp(reqID, map[string]any{"path": a.OutPath, "bytes": buf.Len()}, nil), true

	case "import_markdown":
		var in noteops.ImportMarkdownInput
		if err := json.Unmarshal(rawArgs, &in); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ImportMarkdown(ctx, in)
		return toolResp(reqID, res, err), true

	case "get_sync_status":
		if e.extras.SyncStatusFn == nil {
			return toolResp(reqID, map[string]any{"enabled": false, "state": "disabled"}, nil), true
		}
		return toolResp(reqID, e.extras.SyncStatusFn(), nil), true

	case "trigger_sync":
		if e.extras.SyncNowFn == nil {
			return toolResp(reqID, nil, fmt.Errorf("sync folder is not configured")), true
		}
		res, err := e.extras.SyncNowFn(ctx)
		return toolResp(reqID, res, err), true

	case "run_sync_gc":
		if e.extras.SyncGCFn == nil {
			return toolResp(reqID, nil, fmt.Errorf("sync folder is not configured")), true
		}
		var a struct {
			DryRun bool `json:"dry_run"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		rep, err := e.extras.SyncGCFn(ctx, a.DryRun)
		return toolResp(reqID, rep, err), true

	case "get_workspace_config":
		prefs, err := e.ops.ListWorkspacePrefs(ctx)
		if err != nil {
			return toolResp(reqID, nil, err), true
		}
		pol, _ := e.ops.GetInboxPolicy(ctx)
		skCfg, _ := e.ops.GetSkillSyncConfig(ctx)
		return toolResp(reqID, map[string]any{
			"prefs":        prefs,
			"inbox_policy": pol,
			"skills_sync":  skCfg,
		}, nil), true

	case "update_workspace_config":
		var a struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		k := strings.TrimSpace(a.Key)
		if k == "" {
			return errorResp(reqID, ErrCodeInvalidParams, "key is required"), true
		}
		if _, err := e.ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
			{Key: k, ValueJSON: string(a.Value)},
		}, nil); err != nil {
			return toolResp(reqID, nil, err), true
		}
		return toolResp(reqID, map[string]any{"updated": true, "key": k}, nil), true

	case "list_vaults":
		cur := config.NormalizeDataDirPath(e.extras.DataDir)
		recent := config.ListRecentVaults()
		if recent == nil {
			recent = []config.RecentVault{}
		}
		return toolResp(reqID, map[string]any{
			"current":      cur,
			"current_name": config.VaultDisplayName(cur),
			"recent":       recent,
		}, nil), true

	case "get_workspace_status":
		st, err := e.ops.GetWorkspaceStatus(ctx)
		return toolResp(reqID, st, err), true

	case "open_in_app":
		var a struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		rawURL := strings.TrimSpace(a.URL)
		if rawURL == "" {
			return errorResp(reqID, ErrCodeInvalidParams, "url is required"), true
		}
		if e.extras.OpenURLFn != nil {
			if err := e.extras.OpenURLFn(rawURL); err != nil {
				return toolResp(reqID, nil, err), true
			}
			return toolResp(reqID, map[string]any{"opened": true, "url": rawURL}, nil), true
		}
		if e.broker != nil {
			e.broker.Publish(model.ChangeEvent{Entity: "desktop", ID: rawURL, Action: "open_url"})
			return toolResp(reqID, map[string]any{"opened": true, "url": rawURL}, nil), true
		}
		return toolResp(reqID, map[string]any{"opened": false, "url": rawURL, "note": "no attached desktop window"}, nil), true

	default:
		return nil, false
	}
}

func (e *Engine) workspaceExtResourceDefinitions() []resourceDefinition {
	return []resourceDefinition{
		{
			URI:         "mote://inbox",
			Name:        "Inbox Stream",
			Description: "Active and Stale memos in Mote's Inbox along with lifecycle countdowns and policy",
			MimeType:    "application/json",
		},
		{
			URI:         "mote://skills",
			Name:        "Managed Agent Skills",
			Description: "All built-in and custom Agent Skills stored in Mote's Skills system folder",
			MimeType:    "application/json",
		},
		{
			URI:         "mote://memory",
			Name:        "Unified Agent Memory",
			Description: "Active cross-agent memories stored in Mote's Memory Collection",
			MimeType:    "application/json",
		},
		{
			URI:         "mote://graph",
			Name:        "Workspace Knowledge Graph",
			Description: "Nodes and links across notes, collections, and whiteboards",
			MimeType:    "application/json",
		},
	}
}

func (e *Engine) workspaceExtResourceTemplateDefinitions() []resourceTemplateDefinition {
	return []resourceTemplateDefinition{
		{
			URITemplate: "mote://skills/{slug}",
			Name:        "Skill by Slug",
			Description: "Read a single Agent Skill's canonical SKILL.md from Mote's Skills folder",
			MimeType:    "text/markdown",
		},
	}
}

func (e *Engine) handleWorkspaceExtResourceRead(ctx context.Context, reqID json.RawMessage, uri string) (*RPCResponse, bool) {
	switch {
	case uri == "mote://inbox":
		res, err := e.ops.ListInbox(ctx, noteops.ListInboxInput{State: "all", Limit: 100})
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	case uri == "mote://skills":
		res, err := e.ops.ListSkills(ctx, "")
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	case strings.HasPrefix(uri, "mote://skills/"):
		slug := strings.TrimPrefix(uri, "mote://skills/")
		if dec, err := url.PathUnescape(slug); err == nil {
			slug = dec
		}
		sk, err := e.ops.GetSkill(ctx, slug, "")
		if err != nil {
			return errorResp(reqID, ErrCodeResourceNotFound, err.Error()), true
		}
		text := ""
		if len(sk.FileContents) > 0 {
			text = sk.FileContents[0].Content
		}
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "text/markdown",
				"text":     text,
			}},
		}), true

	case uri == "mote://memory":
		res, err := e.ops.ListMemories(ctx, noteops.ListMemoriesInput{Status: "active", Limit: 200})
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	case uri == "mote://graph":
		res, err := e.ops.GetGraph(ctx, "", 0, noteops.VisibilityExcludeHidden)
		if err != nil {
			return errorResp(reqID, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(reqID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	default:
		return nil, false
	}
}

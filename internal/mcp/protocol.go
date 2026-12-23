package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/export"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

const (
	ProtocolVersionLatest = "2025-06-18"
	ProtocolVersionCompat = "2025-03-26"

	ErrCodeParseError       = -32700
	ErrCodeInvalidRequest   = -32600
	ErrCodeMethodNotFound   = -32601
	ErrCodeInvalidParams    = -32602
	ErrCodeInternalError    = -32603
	ErrCodeResourceNotFound = -32002
)

// RPCRequest is a standard JSON-RPC 2.0 request or notification.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// IsNotification reports whether the request omits the `id` field.
func (r RPCRequest) IsNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// RPCError is a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// RPCResponse is a standard JSON-RPC 2.0 response.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type toolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

type toolDefinition struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *toolAnnotations `json:"annotations,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

func makeToolAnnotations(readOnly, destructive, idempotent bool) *toolAnnotations {
	return &toolAnnotations{
		ReadOnlyHint:    boolPtr(readOnly),
		DestructiveHint: boolPtr(destructive),
		IdempotentHint:  boolPtr(idempotent),
		OpenWorldHint:   boolPtr(false),
	}
}

func annotationsForTool(name string) *toolAnnotations {
	switch name {
	// Pure read-only query tools (safe without destructive confirmation prompts).
	case "search_notes",
		"list_notes",
		"get_note",
		"get_backlinks",
		"get_unlinked_mentions",
		"list_folders",
		"list_tags",
		"list_templates",
		"list_whiteboards",
		"get_whiteboard",
		"list_whiteboard_elements",
		"list_collections",
		"get_collection",
		"list_collection_records",
		"collection_template_list",
		"collection_template_get",
		"list_comments",
		"get_comment_thread",
		"list_note_blocks",
		"get_note_block",
		"list_note_revisions",
		"get_note_revision",
		"get_template",
		"list_skills",
		"get_skill",
		"get_skill_sync_status",
		"list_inbox",
		"get_inbox_policy",
		"lint_workspace",
		"list_memories",
		"recall_memories",
		"get_graph",
		"list_trash",
		"get_sync_status",
		"get_workspace_config",
		"list_vaults",
		"get_workspace_status":
		return makeToolAnnotations(true, false, true)

	// Destructive delete / clear / overwrite operations.
	case "delete_note",
		"delete_folder",
		"delete_template",
		"delete_whiteboard",
		"detach_note_from_whiteboard",
		"delete_whiteboard_element",
		"clear_whiteboard_elements",
		"delete_collection",
		"delete_collection_property",
		"delete_collection_view",
		"delete_collection_record",
		"collection_template_delete",
		"delete_comment",
		"delete_note_block",
		"restore_note_revision",
		"delete_skill",
		"delete_memory",
		"empty_trash",
		"delete_tag":
		return makeToolAnnotations(false, true, false)

	// Non-destructive idempotent updates, upserts, and restores.
	case "update_note_meta",
		"attach_note_to_whiteboard",
		"update_whiteboard",
		"restore_whiteboard",
		"update_whiteboard_element",
		"update_collection",
		"restore_collection",
		"update_collection_property",
		"update_collection_view",
		"reorder_collection_views",
		"update_collection_record",
		"upsert_collection_records",
		"collection_template_update",
		"collection_template_set_default",
		"edit_comment",
		"resolve_comment",
		"update_note_block",
		"convert_note_block",
		"move_note_block",
		"update_folder",
		"restore_folder",
		"update_template",
		"link_unlinked_mention",
		"export_note",
		"export_whiteboard_mermaid",
		"seed_demo_workspace",
		"update_skill",
		"reset_builtin_skill",
		"sync_skills",
		"import_skill",
		"triage_inbox_item",
		"snooze_inbox_item",
		"sweep_inbox",
		"update_inbox_policy",
		"apply_lint_fixes",
		"update_memory",
		"verify_memory",
		"import_external_memories",
		"export_memories",
		"restore_note",
		"rename_tag",
		"export_workspace_zip",
		"trigger_sync",
		"run_sync_gc",
		"update_workspace_config",
		"open_in_app":
		return makeToolAnnotations(false, false, true)

	// Non-destructive additive create / append operations.
	default:
		return makeToolAnnotations(false, false, false)
	}
}

type resourceDefinition struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type resourceTemplateDefinition struct {
	URITemplate string `json:"uriTemplate"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type toolCallContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	Content           []toolCallContent `json:"content"`
	StructuredContent any               `json:"structuredContent,omitempty"`
	IsError           bool              `json:"isError,omitempty"`
}

// Engine implements MCP 2025-03-26 / 2025-06-18 JSON-RPC 2.0 method dispatch over noteops.Service.
type Engine struct {
	ops           *noteops.Service
	broker        *events.Broker
	extras        EngineExtras
	serverVersion string

	subMu sync.RWMutex
	subs  map[string]map[string]string

	uploadMgrMu       sync.Mutex
	fallbackUploadMgr *blob.UploadManager
}

// NewEngine constructs an MCP protocol engine backed by noteops.Service.
func NewEngine(ops *noteops.Service, serverVersion string) *Engine {
	if strings.TrimSpace(serverVersion) == "" {
		serverVersion = "0.1.0-dev"
	}
	var br *events.Broker
	if ops != nil {
		br = ops.Broker()
	}
	return &Engine{
		ops:           ops,
		broker:        br,
		serverVersion: serverVersion,
		subs:          make(map[string]map[string]string),
	}
}

// SetBroker attaches or overrides the in-process event broker used for MCP resource notifications.
func (e *Engine) SetBroker(broker *events.Broker) {
	if e != nil {
		e.broker = broker
	}
}

// Broker returns the in-process event broker attached to this Engine (if any).
func (e *Engine) Broker() *events.Broker {
	if e == nil {
		return nil
	}
	if e.broker != nil {
		return e.broker
	}
	if e.ops != nil {
		return e.ops.Broker()
	}
	return nil
}

// HandleMessage processes one raw JSON-RPC 2.0 message (single request/notification or batch array)
// and returns compact JSON bytes, or nil when the message produces no response (notifications).
func (e *Engine) HandleMessage(ctx context.Context, payload []byte) []byte {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '[' {
		var batch []RPCRequest
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			out, _ := json.Marshal(errorResp(nil, ErrCodeParseError, "invalid JSON batch: "+err.Error()))
			return out
		}
		if len(batch) == 0 {
			out, _ := json.Marshal(errorResp(nil, ErrCodeInvalidRequest, "empty JSON-RPC batch"))
			return out
		}
		responses := make([]*RPCResponse, 0, len(batch))
		for _, req := range batch {
			if resp := e.HandleRequest(ctx, req); resp != nil {
				responses = append(responses, resp)
			}
		}
		if len(responses) == 0 {
			return nil
		}
		out, _ := json.Marshal(responses)
		return out
	}

	var req RPCRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		out, _ := json.Marshal(errorResp(nil, ErrCodeParseError, "invalid JSON: "+err.Error()))
		return out
	}
	resp := e.HandleRequest(ctx, req)
	if resp == nil {
		return nil
	}
	out, _ := json.Marshal(resp)
	return out
}

// HandleRequest processes a single JSON-RPC 2.0 request.
// Returns nil when the input is a notification that expects no response.
func (e *Engine) HandleRequest(ctx context.Context, req RPCRequest) *RPCResponse {
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		if req.IsNotification() {
			return nil
		}
		return errorResp(req.ID, ErrCodeInvalidRequest, "invalid JSON-RPC 2.0 request")
	}

	if req.IsNotification() || strings.HasPrefix(req.Method, "notifications/") {
		return nil
	}

	switch req.Method {
	case "initialize":
		return e.handleInitialize(req)
	case "ping":
		return okResp(req.ID, map[string]any{})
	case "tools/list":
		return okResp(req.ID, map[string]any{"tools": e.toolDefinitions()})
	case "tools/call":
		return e.handleToolsCall(ctx, req)
	case "prompts/list":
		return e.handlePromptsList(req)
	case "prompts/get":
		return e.handlePromptsGet(ctx, req)
	case "resources/list":
		return okResp(req.ID, map[string]any{"resources": e.resourceDefinitions()})
	case "resources/templates/list":
		return okResp(req.ID, map[string]any{"resourceTemplates": e.resourceTemplateDefinitions()})
	case "resources/read":
		return e.handleResourcesRead(ctx, req)
	case "resources/subscribe":
		return e.handleResourcesSubscribe(ctx, req)
	case "resources/unsubscribe":
		return e.handleResourcesUnsubscribe(ctx, req)
	default:
		return errorResp(req.ID, ErrCodeMethodNotFound, fmt.Sprintf("method not found: %s", req.Method))
	}
}

func (e *Engine) handleInitialize(req RPCRequest) *RPCResponse {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}
	version := ProtocolVersionLatest
	if params.ProtocolVersion == ProtocolVersionCompat {
		version = ProtocolVersionCompat
	}
	return okResp(req.ID, map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": false},
			"prompts":   map[string]any{"listChanged": false},
			"resources": map[string]any{"subscribe": true, "listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    "mote",
			"version": e.serverVersion,
		},
		"instructions": "Mote local personal notes server. Use tools to search, list, read, inspect backlinks/outlinks, create, append, tag, organize, instantiate templates, manage whiteboards, and delete notes and folders. Notes natively render Mermaid (```mermaid) and raw SVG diagrams (```svg, standalone <svg>...</svg> blocks, or insert_note_blocks with type='svg') directly as scalable vector graphics—no image upload or htmlBlock wrapper needed.",
	})
}

func mcpVisibilityFilterSchema() map[string]any {
	return map[string]any{
		"type":        "string",
		"enum":        []string{"all", "only", "exclude"},
		"default":     "all",
		"description": "Visibility filter: all (default, includes hidden), only (hidden items only), or exclude (non-hidden items only)",
	}
}

func parseMCPVisibility(raw string) (noteops.VisibilityFilter, error) {
	return noteops.ParseVisibilityFilter(raw)
}

func (e *Engine) toolDefinitions() []toolDefinition {
	base := []toolDefinition{
		{
			Name:        "search_notes",
			Description: "Search active notes across title, content, tags, and folder paths with relevance ranking (supports strict FTS5 or hybrid OR-term + TF-IDF cosine reranking).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":              map[string]any{"type": "string", "description": "Search query keywords or natural-language phrase"},
					"mode":               map[string]any{"type": "string", "enum": []string{"fts", "hybrid"}, "default": "fts", "description": "Search mode: 'fts' (strict all-terms FTS5 match) or 'hybrid' (OR-term recall + character-3-gram & word TF-IDF cosine reranking)"},
					"folder":             map[string]any{"type": "string", "description": "Optional folder path or ID filter"},
					"include_subfolders": map[string]any{"type": "boolean", "description": "Include nested subfolders when filtering by folder (default true)"},
					"tag":                map[string]any{"type": "string", "description": "Optional tag label filter"},
					"scope":              map[string]any{"type": "string", "enum": []string{"all", "inbox", "folder", "database", "pinned", "trash"}},
					"hidden":             mcpVisibilityFilterSchema(),
					"limit":              map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 20},
					"offset":             map[string]any{"type": "integer", "minimum": 0, "default": 0},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "list_notes",
			Description: "List notes filtered by scope (all, inbox, folder, database, pinned, trash), folder path/ID, or tag.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope":              map[string]any{"type": "string", "enum": []string{"all", "inbox", "folder", "database", "pinned", "trash"}, "default": "all"},
					"folder":             map[string]any{"type": "string", "description": "Folder path (e.g. Work/Backend) or folder ID"},
					"include_subfolders": map[string]any{"type": "boolean", "description": "Include nested subfolders when filtering by folder (default true)"},
					"tag":                map[string]any{"type": "string", "description": "Tag label or option ID"},
					"hidden":             mcpVisibilityFilterSchema(),
					"limit":              map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 20},
					"offset":             map[string]any{"type": "integer", "minimum": 0, "default": 0},
				},
			},
		},
		{
			Name:        "get_note",
			Description: "Get full metadata, Tiptap content_json, plain_text, rendered Markdown, folder path, tags, custom properties, backlinks, and outlinks of a note by UUID or unique short prefix.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Full note UUID or unique prefix"},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "get_backlinks",
			Description: "Get incoming backlinks (with context snippets from active referring notes) and outgoing wikilinks/mentions for a note by UUID or unique short prefix.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":     map[string]any{"type": "string", "description": "Full note UUID or unique prefix"},
					"hidden": mcpVisibilityFilterSchema(),
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "get_unlinked_mentions",
			Description: "Find active notes whose plain text mentions a target note's title (word-boundary aware for Latin/ASCII, natural boundary for CJK) without yet linking to it in note_links.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":      map[string]any{"type": "string", "description": "Target note UUID, short prefix, or title"},
					"note_id": map[string]any{"type": "string", "description": "Alias for id"},
					"hidden":  mcpVisibilityFilterSchema(),
				},
			},
		},
		{
			Name:        "link_unlinked_mention",
			Description: "Convert unlinked plain-text occurrences of target_note_id's title inside source_note_id into resolved [[wikilink]] noteLink nodes (skipping code blocks, inline code, and existing links), saving a revision snapshot.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source_note_id": map[string]any{"type": "string", "description": "Source note UUID, short prefix, or title whose prose mentions the target note"},
					"target_note_id": map[string]any{"type": "string", "description": "Target note UUID, short prefix, or title to link to"},
				},
				"required": []string{"source_note_id", "target_note_id"},
			},
		},
		{
			Name:        "create_note",
			Description: "Create a new note with native Tiptap ProseMirror JSON content, automatic [[wikilink]] extraction (with concurrent/forward auto-backfill), explicit tags, and container placement (root, folder, or database).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":    map[string]any{"type": "string", "description": "Optional note title"},
					"content":  map[string]any{"type": "string", "description": "Note body (plain text or Markdown; supports #headings, - lists, - [ ] tasks, tables, code/mermaid/svg/math blocks (```svg fenced blocks or standalone <svg>...</svg> markup render directly as vector diagrams without image upload), native callouts via > [!TIP] or > 💡 ..., native toggles via <details><summary>...</summary>...</details>, >+ ..., or ># ..., and [[wikilinks]]; #tokens in body stay literal and are not auto-extracted as tags)"},
					"folder":   map[string]any{"type": "string", "description": "Optional target folder path or ID (mutually exclusive with database)"},
					"database": map[string]any{"type": "boolean", "description": "Place note in the default Database (mutually exclusive with folder)"},
					"tags":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Explicit note tags to attach (body #tokens are not auto-extracted)"},
					"pinned":   map[string]any{"type": "boolean", "description": "Pin the note"},
					"hidden":   map[string]any{"type": "boolean", "description": "Hide the note from desktop foreground views (CLI/MCP retain full access)"},
				},
				"required": []string{"content"},
			},
		},
		{
			Name:        "append_note",
			Description: "Append new paragraphs or Markdown blocks (including native callouts, toggles, ```mermaid, ```svg, or standalone <svg>...</svg> diagrams) to the end of an existing note's Tiptap document (reviving the note if it was in Trash).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":      map[string]any{"type": "string", "description": "Full note UUID or unique prefix"},
					"text":    map[string]any{"type": "string", "description": "Text or Markdown blocks to append (supports ```mermaid, ```svg, or standalone <svg>...</svg> diagrams rendered directly as vector graphics)"},
					"content": map[string]any{"type": "string", "description": "Alias for text"},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "update_note_meta",
			Description: "Update a note's title, Markdown body content, pinned state, container placement (root/folder/database), or add/remove tags.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":          map[string]any{"type": "string", "description": "Full note UUID or unique prefix"},
					"title":       map[string]any{"type": "string", "description": "New note title (pass empty string to clear)"},
					"content":     map[string]any{"type": "string", "description": "Optional replacement Markdown body (supports Markdown, ```mermaid, ```svg, and standalone <svg>...</svg> diagrams; updates projections, [[wikilinks]], and auto-snapshot; body #tokens are not auto-extracted as tags)"},
					"pinned":      map[string]any{"type": "boolean", "description": "Pin or unpin note"},
					"hidden":      map[string]any{"type": "boolean", "description": "Hide or unhide note in desktop foreground views"},
					"inbox":       map[string]any{"type": "boolean", "description": "Move note to root (unfoldered)"},
					"folder":      map[string]any{"type": "string", "description": "Move note to folder path or ID"},
					"database":    map[string]any{"type": "boolean", "description": "Move note to the default Database"},
					"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Replace the note's tags with this exact list (body #tokens are not auto-extracted)"},
					"add_tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags to add"},
					"remove_tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags to remove"},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "delete_note",
			Description: "Soft-delete a note into Trash.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Full note UUID or unique prefix"},
				},
				"required": []string{"id"},
			},
		},
		{
			Name:        "export_note",
			Description: "Export a single note into a self-contained standalone HTML document (with Light/Dark --mote-* CSS, SVG Mermaid/Math, and base64 images) or a pure-Go multi-page PDF.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":          map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"note_id":     map[string]any{"type": "string", "description": "Alias for id"},
					"format":      map[string]any{"type": "string", "enum": []string{"html", "pdf"}, "default": "html", "description": "Export format: 'html' or 'pdf'"},
					"theme":       map[string]any{"type": "string", "enum": []string{"auto", "light", "dark"}, "default": "auto", "description": "Color theme: 'auto', 'light', or 'dark'"},
					"output_path": map[string]any{"type": "string", "description": "Optional destination file path on disk to write the exported HTML/PDF"},
					"out":         map[string]any{"type": "string", "description": "Alias for output_path"},
				},
			},
		},
		{
			Name:        "list_folders",
			Description: "List all active folders with resolved hierarchical paths and note counts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"hidden": mcpVisibilityFilterSchema(),
				},
			},
		},
		{
			Name:        "create_folder",
			Description: "Create a folder by name (or nested slash-separated path) with optional parent folder path/ID and icon.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":   map[string]any{"type": "string", "description": "Folder name or slash-separated path (e.g. Projects/Mote)"},
					"parent": map[string]any{"type": "string", "description": "Optional parent folder path or ID"},
					"icon":   map[string]any{"type": "string", "description": "Optional folder emoji/icon"},
					"hidden": map[string]any{"type": "boolean", "description": "Hide the folder (and its subtree via inheritance) from desktop foreground views"},
				},
				"required": []string{"name"},
			},
		},
		{
			Name:        "list_tags",
			Description: "List all active global tags and their note counts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"hidden": mcpVisibilityFilterSchema(),
				},
			},
		},
		{
			Name:        "list_templates",
			Description: "List active reusable note and database templates, optionally filtered by scope (note, database, or any).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"note", "database", "any"},
						"description": "Optional applicability scope filter",
					},
				},
			},
		},
		{
			Name:        "create_note_from_template",
			Description: "Create a new note or database entry from a template (by ID, prefix, or name), automatically expanding {{date}}, {{time}}, {{datetime}}, and {{weekday}} variables.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"template":         map[string]any{"type": "string", "description": "Template ID, short prefix, or name"},
					"target":           map[string]any{"type": "string", "enum": []string{"note", "database"}, "description": "Target placement (note or database)"},
					"folder":           map[string]any{"type": "string", "description": "Optional target folder path or ID (when target is note)"},
					"database":         map[string]any{"type": "boolean", "description": "Shorthand to set target=database (auto-enables default database if needed)"},
					"title":            map[string]any{"type": "string", "description": "Optional title override (supports @Today/@Now/@Time/@Weekday)"},
					"extra_tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Extra tags merged with the template's tags"},
					"extra_properties": map[string]any{"type": "object", "description": "Extra custom properties merged with the template's properties"},
					"pinned":           map[string]any{"type": "boolean", "description": "Pin the created note"},
				},
				"required": []string{"template"},
			},
		},
	}
	base = append(base, e.collectionToolDefinitions()...)
	base = append(base, []toolDefinition{
		{
			Name:        "list_whiteboards",
			Description: "List local whiteboards (compact summaries with element counts and optional thumbnail_svg, omitting heavy scene_json).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"include_embedded": map[string]any{"type": "boolean", "description": "Include whiteboards embedded inside notes (default false)", "default": false},
					"include_deleted":  map[string]any{"type": "boolean", "description": "Include soft-deleted whiteboards in Trash (default false)", "default": false},
					"hidden":           mcpVisibilityFilterSchema(),
				},
			},
		},
		{
			Name:        "create_whiteboard",
			Description: "Create a new infinite whiteboard with optional title, target folder path or ID, initial scene_json, pinned state, and embedded flag.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":       map[string]any{"type": "string", "description": "Whiteboard title"},
					"folder":      map[string]any{"type": "string", "description": "Optional target folder path or ID"},
					"folder_id":   map[string]any{"type": "string", "description": "Optional target folder ID"},
					"scene_json":  map[string]any{"type": "object", "description": "Optional initial scene JSON object"},
					"pinned":      map[string]any{"type": "boolean", "description": "Pin the whiteboard"},
					"hidden":      map[string]any{"type": "boolean", "description": "Hide the whiteboard from desktop foreground views"},
					"is_embedded": map[string]any{"type": "boolean", "description": "Mark whiteboard as embedded inside a note"},
				},
			},
		},
		{
			Name:        "attach_note_to_whiteboard",
			Description: "Idempotently attach a Mote note onto a whiteboard as a noteCard element (auto-placing without overlapping existing elements when x/y are omitted).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id": map[string]any{"type": "string", "description": "Target whiteboard UUID or unique prefix"},
					"note_id":       map[string]any{"type": "string", "description": "Note UUID or unique prefix to attach"},
					"x":             map[string]any{"type": "number", "description": "Optional canvas X coordinate"},
					"y":             map[string]any{"type": "number", "description": "Optional canvas Y coordinate"},
					"display_mode":  map[string]any{"type": "string", "enum": []string{"compact", "expanded"}, "default": "compact", "description": "Card display mode (compact=280x160 or expanded=420x360)"},
				},
				"required": []string{"whiteboard_id", "note_id"},
			},
		},
	}...)
	base = append(base, e.whiteboardToolDefinitions()...)
	base = append(base, e.commentToolDefinitions()...)
	base = append(base, e.blocksAndHistoryToolDefinitions()...)
	base = append(base, e.demoToolDefinitions()...)
	base = append(base, e.workspaceExtToolDefinitions()...)
	for i := range base {
		if base[i].Annotations == nil {
			base[i].Annotations = annotationsForTool(base[i].Name)
		}
	}
	return base
}

func (e *Engine) handleToolsCall(ctx context.Context, req RPCRequest) *RPCResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResp(req.ID, ErrCodeInvalidParams, "invalid tools/call params: "+err.Error())
	}
	if len(params.Arguments) == 0 {
		params.Arguments = json.RawMessage("{}")
	}

	if resp, handled := e.handleCollectionToolsCall(ctx, req.ID, params.Name, params.Arguments); handled {
		return resp
	}
	if resp, handled := e.handleBlocksAndHistoryToolCall(ctx, req.ID, params.Name, params.Arguments); handled {
		return resp
	}

	switch params.Name {
	case "search_notes":
		var args struct {
			Query             string `json:"query"`
			Mode              string `json:"mode"`
			Folder            string `json:"folder"`
			IncludeSubfolders *bool  `json:"include_subfolders"`
			Tag               string `json:"tag"`
			Scope             string `json:"scope"`
			Hidden            string `json:"hidden"`
			Limit             int    `json:"limit"`
			Offset            int    `json:"offset"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		vis, err := parseMCPVisibility(args.Hidden)
		if err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		if _, err := noteops.ParseSearchMode(args.Mode); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.SearchNotes(ctx, noteops.SearchNotesInput{
			Query:             args.Query,
			Mode:              args.Mode,
			Scope:             args.Scope,
			Folder:            args.Folder,
			IncludeSubfolders: args.IncludeSubfolders,
			Tag:               args.Tag,
			Visibility:        vis,
			Limit:             args.Limit,
			Offset:            args.Offset,
		})
		return toolResp(req.ID, res, err)

	case "list_notes":
		var args struct {
			Scope             string `json:"scope"`
			Folder            string `json:"folder"`
			IncludeSubfolders *bool  `json:"include_subfolders"`
			Tag               string `json:"tag"`
			Hidden            string `json:"hidden"`
			Limit             int    `json:"limit"`
			Offset            int    `json:"offset"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		vis, err := parseMCPVisibility(args.Hidden)
		if err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.ListNotes(ctx, noteops.ListNotesInput{
			Scope:             args.Scope,
			Folder:            args.Folder,
			IncludeSubfolders: args.IncludeSubfolders,
			Tag:               args.Tag,
			Visibility:        vis,
			Limit:             args.Limit,
			Offset:            args.Offset,
		})
		return toolResp(req.ID, res, err)

	case "get_note":
		var args struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.GetNote(ctx, args.ID)
		return toolResp(req.ID, res, err)

	case "get_backlinks":
		var args struct {
			ID     string `json:"id"`
			Hidden string `json:"hidden"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		vis, err := parseMCPVisibility(args.Hidden)
		if err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.GetBacklinksWithVisibility(ctx, args.ID, vis)
		return toolResp(req.ID, res, err)

	case "get_unlinked_mentions":
		var args struct {
			ID     string `json:"id"`
			NoteID string `json:"note_id"`
			Hidden string `json:"hidden"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		vis, err := parseMCPVisibility(args.Hidden)
		if err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		ref := firstNonEmptyRef(args.ID, args.NoteID)
		if ref == "" {
			return errorResp(req.ID, ErrCodeInvalidParams, "id or note_id is required")
		}
		res, err := e.ops.GetUnlinkedMentionsResult(ctx, ref, vis)
		return toolResp(req.ID, res, err)

	case "link_unlinked_mention":
		var args struct {
			SourceNoteID string `json:"source_note_id"`
			SourceID     string `json:"source_id"`
			TargetNoteID string `json:"target_note_id"`
			TargetID     string `json:"target_id"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		srcRef := firstNonEmptyRef(args.SourceNoteID, args.SourceID)
		dstRef := firstNonEmptyRef(args.TargetNoteID, args.TargetID)
		if srcRef == "" || dstRef == "" {
			return errorResp(req.ID, ErrCodeInvalidParams, "source_note_id and target_note_id are required")
		}
		updated, count, err := e.ops.LinkUnlinkedMention(ctx, srcRef, dstRef)
		if err != nil {
			return toolResp(req.ID, nil, err)
		}
		resolvedTarget := dstRef
		if tgt, gErr := e.ops.GetNote(ctx, dstRef); gErr == nil && tgt != nil {
			resolvedTarget = tgt.ID
		}
		return toolResp(req.ID, noteops.LinkMentionResult{
			Note:         updated,
			SourceNoteID: updated.ID,
			TargetNoteID: resolvedTarget,
			LinkedCount:  count,
		}, nil)

	case "create_note":
		var args noteops.CreateNoteInput
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.CreateNote(ctx, args)
		return toolResp(req.ID, res, err)

	case "append_note":
		var args struct {
			ID      string `json:"id"`
			Text    string `json:"text"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		body := args.Text
		if body == "" {
			body = args.Content
		}
		res, err := e.ops.AppendNote(ctx, args.ID, body)
		return toolResp(req.ID, res, err)

	case "update_note_meta", "update_note":
		var args struct {
			ID         string          `json:"id"`
			Title      *string         `json:"title"`
			Content    *string         `json:"content"`
			Pinned     *model.FlexBool `json:"pinned"`
			Hidden     *model.FlexBool `json:"hidden"`
			Inbox      bool            `json:"inbox"`
			Folder     *string         `json:"folder"`
			Database   bool            `json:"database"`
			Tags       *[]string       `json:"tags"`
			AddTags    []string        `json:"add_tags"`
			RemoveTags []string        `json:"remove_tags"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.UpdateNote(ctx, args.ID, noteops.UpdateNoteInput{
			Title:      args.Title,
			Content:    args.Content,
			Pinned:     args.Pinned,
			Hidden:     args.Hidden,
			ToInbox:    args.Inbox,
			Folder:     args.Folder,
			ToDatabase: args.Database,
			Tags:       args.Tags,
			AddTags:    args.AddTags,
			RemoveTags: args.RemoveTags,
		})
		return toolResp(req.ID, res, err)

	case "delete_note":
		var args struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.DeleteNote(ctx, args.ID, false)
		return toolResp(req.ID, res, err)

	case "export_note":
		var args struct {
			ID         string `json:"id"`
			NoteID     string `json:"note_id"`
			Format     string `json:"format"`
			Theme      string `json:"theme"`
			OutputPath string `json:"output_path"`
			Out        string `json:"out"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		ref := firstNonEmptyRef(args.ID, args.NoteID)
		if ref == "" {
			return errorResp(req.ID, ErrCodeInvalidParams, "id or note_id is required")
		}
		outFile := firstNonEmptyRef(args.OutputPath, args.Out)
		fmtOpt := strings.TrimSpace(args.Format)
		if fmtOpt == "" && outFile != "" && strings.EqualFold(filepath.Ext(outFile), ".pdf") {
			fmtOpt = "pdf"
		}
		if fmtOpt == "" {
			fmtOpt = "html"
		}
		themeOpt := strings.TrimSpace(args.Theme)
		if themeOpt == "" {
			themeOpt = "auto"
		}
		noteID, filename, mimeType, data, err := export.ExportServiceNote(ctx, e.ops, nil, ref, fmtOpt, themeOpt)
		if err != nil {
			return toolResp(req.ID, nil, err)
		}
		respObj := map[string]any{
			"note_id":    noteID,
			"filename":   filename,
			"format":     strings.ToLower(fmtOpt),
			"theme":      strings.ToLower(themeOpt),
			"mime_type":  mimeType,
			"size_bytes": len(data),
		}
		if outFile != "" {
			if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
				return toolResp(req.ID, nil, err)
			}
			tmpPath := outFile + ".tmp"
			if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
				return toolResp(req.ID, nil, err)
			}
			if err := os.Rename(tmpPath, outFile); err != nil {
				_ = os.Remove(tmpPath)
				return toolResp(req.ID, nil, err)
			}
			respObj["output_path"] = outFile
		} else if strings.EqualFold(fmtOpt, "pdf") {
			respObj["pdf_base64"] = base64.StdEncoding.EncodeToString(data)
		} else {
			respObj["html"] = string(data)
		}
		return toolResp(req.ID, respObj, nil)

	case "list_folders":
		var args struct {
			Hidden string `json:"hidden"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		vis, err := parseMCPVisibility(args.Hidden)
		if err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		folders, err := e.ops.ListFoldersWithVisibility(ctx, false, vis)
		return toolResp(req.ID, map[string]any{"folders": folders}, err)

	case "create_folder":
		var args noteops.CreateFolderInput
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.CreateFolder(ctx, args)
		return toolResp(req.ID, res, err)

	case "list_tags":
		var args struct {
			Hidden string `json:"hidden"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		vis, err := parseMCPVisibility(args.Hidden)
		if err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		tags, err := e.ops.ListTagsWithVisibility(ctx, vis)
		return toolResp(req.ID, map[string]any{"tags": tags}, err)

	case "list_templates":
		var args struct {
			Scope string `json:"scope"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		templates, err := e.ops.ListTemplates(ctx, args.Scope)
		return toolResp(req.ID, map[string]any{"templates": templates}, err)

	case "create_note_from_template":
		var args struct {
			Template        string                     `json:"template"`
			TemplateID      string                     `json:"template_id"`
			Target          string                     `json:"target"`
			FolderID        *string                    `json:"folder_id"`
			Folder          string                     `json:"folder"`
			Database        bool                       `json:"database"`
			Title           string                     `json:"title"`
			ExtraTags       []string                   `json:"extra_tags"`
			ExtraProperties map[string]json.RawMessage `json:"extra_properties"`
			Pinned          model.FlexBool             `json:"pinned"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		ref := strings.TrimSpace(args.Template)
		if ref == "" {
			ref = strings.TrimSpace(args.TemplateID)
		}
		target := strings.TrimSpace(args.Target)
		if target == "" && args.Database {
			target = "database"
		}
		res, err := e.ops.InstantiateTemplate(ctx, ref, noteops.InstantiateTemplateInput{
			Target:          target,
			FolderID:        args.FolderID,
			Folder:          args.Folder,
			Title:           args.Title,
			ExtraTags:       args.ExtraTags,
			ExtraProperties: args.ExtraProperties,
			Pinned:          args.Pinned,
		})
		return toolResp(req.ID, res, err)

	case "list_whiteboards":
		var args struct {
			IncludeDeleted  bool   `json:"include_deleted"`
			IncludeEmbedded bool   `json:"include_embedded"`
			Hidden          string `json:"hidden"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		vis, err := parseMCPVisibility(args.Hidden)
		if err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		boards, err := e.ops.ListWhiteboardsWithVisibility(ctx, args.IncludeDeleted, args.IncludeEmbedded, vis)
		return toolResp(req.ID, map[string]any{"whiteboards": boards}, err)

	case "create_whiteboard":
		var args noteops.CreateWhiteboardInput
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		res, err := e.ops.CreateWhiteboard(ctx, args)
		return toolResp(req.ID, res, err)

	case "attach_note_to_whiteboard":
		var args struct {
			WhiteboardID string   `json:"whiteboard_id"`
			BoardID      string   `json:"board_id"`
			ID           string   `json:"id"`
			NoteID       string   `json:"note_id"`
			X            *float64 `json:"x"`
			Y            *float64 `json:"y"`
			DisplayMode  string   `json:"display_mode"`
			Mode         string   `json:"mode"`
		}
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		boardID := strings.TrimSpace(args.WhiteboardID)
		if boardID == "" {
			boardID = strings.TrimSpace(args.BoardID)
		}
		if boardID == "" {
			boardID = strings.TrimSpace(args.ID)
		}
		mode := strings.TrimSpace(args.DisplayMode)
		if mode == "" {
			mode = strings.TrimSpace(args.Mode)
		}
		res, err := e.ops.AttachNoteToWhiteboard(ctx, boardID, noteops.AttachNoteToWhiteboardInput{
			NoteID:      args.NoteID,
			X:           args.X,
			Y:           args.Y,
			DisplayMode: mode,
		})
		return toolResp(req.ID, res, err)

	default:
		if resp, handled := e.handleWhiteboardToolCall(ctx, req.ID, params.Name, params.Arguments); handled {
			return resp
		}
		if resp, handled := e.handleCommentToolCall(ctx, req.ID, params.Name, params.Arguments); handled {
			return resp
		}
		if resp, handled := e.handleDemoToolCall(ctx, req.ID, params.Name, params.Arguments); handled {
			return resp
		}
		if resp, handled := e.handleWorkspaceExtToolCall(ctx, req.ID, params.Name, params.Arguments); handled {
			return resp
		}
		return errorResp(req.ID, ErrCodeInvalidParams, fmt.Sprintf("unknown tool: %s", params.Name))
	}
}

func (e *Engine) resourceDefinitions() []resourceDefinition {
	res := []resourceDefinition{
		{
			URI:         "mote://notes/recent",
			Name:        "Recent Notes",
			Description: "Most recently updated active notes in Mote",
			MimeType:    "application/json",
		},
		{
			URI:         "mote://folders",
			Name:        "Folders",
			Description: "Resolved hierarchical folder tree",
			MimeType:    "application/json",
		},
		{
			URI:         "mote://tags",
			Name:        "Tags",
			Description: "Active global tags and usage counts",
			MimeType:    "application/json",
		},
	}
	res = append(res, e.collectionResourceDefinitions()...)
	res = append(res, e.whiteboardResourceDefinitions()...)
	res = append(res, e.workspaceExtResourceDefinitions()...)
	return res
}

func (e *Engine) resourceTemplateDefinitions() []resourceTemplateDefinition {
	tpls := []resourceTemplateDefinition{
		{
			URITemplate: "mote://notes/{id}",
			Name:        "Note by ID",
			Description: "Read a single note as Markdown with YAML frontmatter by UUID or short prefix",
			MimeType:    "text/markdown",
		},
	}
	tpls = append(tpls, e.collectionResourceTemplateDefinitions()...)
	tpls = append(tpls, e.whiteboardResourceTemplateDefinitions()...)
	tpls = append(tpls, e.workspaceExtResourceTemplateDefinitions()...)
	return tpls
}

func (e *Engine) handleResourcesRead(ctx context.Context, req RPCRequest) *RPCResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.URI) == "" {
		return errorResp(req.ID, ErrCodeInvalidParams, "uri is required")
	}

	uri := strings.TrimSpace(params.URI)
	if resp, handled := e.handleCollectionResourceRead(ctx, req.ID, uri); handled {
		return resp
	}
	switch {
	case uri == "mote://notes/recent":
		res, err := e.ops.ListNotes(ctx, noteops.ListNotesInput{Scope: "all", Limit: 20})
		if err != nil {
			return errorResp(req.ID, ErrCodeInternalError, err.Error())
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return okResp(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		})

	case uri == "mote://folders":
		folders, err := e.ops.ListFolders(ctx, false)
		if err != nil {
			return errorResp(req.ID, ErrCodeInternalError, err.Error())
		}
		raw, _ := json.MarshalIndent(map[string]any{"folders": folders}, "", "  ")
		return okResp(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		})

	case uri == "mote://tags":
		tags, err := e.ops.ListTags(ctx)
		if err != nil {
			return errorResp(req.ID, ErrCodeInternalError, err.Error())
		}
		raw, _ := json.MarshalIndent(map[string]any{"tags": tags}, "", "  ")
		return okResp(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		})

	case strings.HasPrefix(uri, "mote://notes/"):
		rawID := strings.TrimPrefix(uri, "mote://notes/")
		if decoded, err := url.PathUnescape(rawID); err == nil {
			rawID = decoded
		}
		note, err := e.ops.GetNote(ctx, rawID)
		if errors.Is(err, noteops.ErrNotFound) {
			note, err = e.ops.GetNoteByRefOrTitle(ctx, rawID)
		}
		if err != nil {
			if errors.Is(err, noteops.ErrNotFound) {
				return errorResp(req.ID, ErrCodeResourceNotFound, err.Error())
			}
			return errorResp(req.ID, ErrCodeInvalidParams, err.Error())
		}
		return okResp(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "text/markdown",
				"text":     formatNoteResourceMarkdown(note),
			}},
		})

	default:
		if resp, handled := e.handleWhiteboardResourceRead(ctx, req.ID, uri); handled {
			return resp
		}
		if resp, handled := e.handleWorkspaceExtResourceRead(ctx, req.ID, uri); handled {
			return resp
		}
		return errorResp(req.ID, ErrCodeResourceNotFound, fmt.Sprintf("unknown resource URI: %s", uri))
	}
}

func formatNoteResourceMarkdown(n *noteops.NoteDetail) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %q\n", n.ID)
	if n.Title != "" {
		fmt.Fprintf(&b, "title: %q\n", n.Title)
	}
	fmt.Fprintf(&b, "created_at: %q\n", time.UnixMilli(n.CreatedAt).UTC().Format(time.RFC3339))
	if n.Pinned {
		b.WriteString("pinned: true\n")
	}
	if n.Hidden {
		b.WriteString("hidden: true\n")
	}
	if n.EffectiveHidden {
		b.WriteString("effective_hidden: true\n")
	}
	if n.FolderPath != "" {
		fmt.Fprintf(&b, "folder: %q\n", n.FolderPath)
	}
	if n.DatabaseName != "" {
		fmt.Fprintf(&b, "database: %q\n", n.DatabaseName)
	}
	if len(n.Tags) > 0 {
		raw, _ := json.Marshal(n.Tags)
		fmt.Fprintf(&b, "tags: %s\n", string(raw))
	}
	b.WriteString("---\n\n")
	if n.Title != "" {
		fmt.Fprintf(&b, "# %s\n\n", n.Title)
	}
	b.WriteString(n.Markdown)
	if !strings.HasSuffix(n.Markdown, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

func okResp(id json.RawMessage, result any) *RPCResponse {
	return &RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

func errorResp(id json.RawMessage, code int, msg string) *RPCResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &RPCError{
			Code:    code,
			Message: msg,
		},
	}
}

func toolResp(id json.RawMessage, payload any, err error) *RPCResponse {
	if err != nil {
		return okResp(id, callToolResult{
			Content: []toolCallContent{{
				Type: "text",
				Text: "Error: " + err.Error(),
			}},
			IsError: true,
		})
	}
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return okResp(id, callToolResult{
		Content: []toolCallContent{{
			Type: "text",
			Text: string(raw),
		}},
		StructuredContent: payload,
	})
}

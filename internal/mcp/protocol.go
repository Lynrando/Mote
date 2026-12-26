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
		return okResp(req.ID, map[string]any{"tools": e.consolidatedToolDefinitions()})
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
		"instructions": "Mote local-first personal knowledge and Agent Context server (16 streamlined MCP tools). Start tasks with get_context_pack to fetch relevant memories, top hybrid note sections, and matching skills within a single character budget. Use search_notes (hybrid/FTS with matched_heading) and get_note (default compact markdown; view='outline'|'blocks'|'full', heading='...' for section slicing) to minimize tokens. Hidden Space items are excluded by default (pass hidden='all' only when explicitly needed). Notes natively render Mermaid (```mermaid) and raw SVG diagrams (```svg, standalone <svg>...</svg>, or edit_blocks action='insert' with type='svg') directly as scalable vector graphics—no image upload or htmlBlock wrapper needed.",
	})
}

func parseMCPVisibility(raw string) (noteops.VisibilityFilter, error) {
	if strings.TrimSpace(raw) == "" {
		return noteops.VisibilityExcludeHidden, nil
	}
	return noteops.ParseVisibilityFilter(raw)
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
	if resp, handled := e.dispatchConsolidatedTool(ctx, req.ID, params.Name, params.Arguments); handled {
		return resp
	}
	return e.dispatchLegacyToolCall(ctx, req.ID, params.Name, params.Arguments)
}

func (e *Engine) dispatchLegacyToolCall(ctx context.Context, reqID json.RawMessage, name string, rawArgs json.RawMessage) *RPCResponse {
	req := RPCRequest{ID: reqID}
	params := struct {
		Name      string
		Arguments json.RawMessage
	}{Name: name, Arguments: rawArgs}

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
	raw, _ := json.Marshal(payload)
	return okResp(id, callToolResult{
		Content: []toolCallContent{{
			Type: "text",
			Text: string(raw),
		}},
		StructuredContent: payload,
	})
}

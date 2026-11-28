package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (e *Engine) commentToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "list_comments",
			Description: "List inline, block, and page comment threads on a note or Collection record filtered by status (open, resolved, or all).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id": map[string]any{"type": "string", "description": "Note or Collection record UUID, unique prefix, or exact title"},
					"status":  map[string]any{"type": "string", "enum": []string{"open", "resolved", "all"}, "default": "all", "description": "Filter threads by resolution status"},
				},
				"required": []string{"note_id"},
			},
		},
		{
			Name:        "get_comment_thread",
			Description: "Get a comment thread and all its ordered messages by thread UUID or unique short prefix.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"thread_id": map[string]any{"type": "string", "description": "Comment thread UUID or unique prefix"},
				},
				"required": []string{"thread_id"},
			},
		},
		{
			Name:        "create_comment",
			Description: "Create a page-level, block-level, or inline selection comment thread on a note. When `quote` is supplied, Mote automatically anchors a ProseMirror `comment` mark onto the matching text snippet in the note.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":  map[string]any{"type": "string", "description": "Target note or Collection record UUID, unique prefix, or title"},
					"body":     map[string]any{"type": "string", "description": "Initial comment message text"},
					"quote":    map[string]any{"type": "string", "description": "Optional exact text snippet in the note to anchor an inline comment highlight"},
					"block_id": map[string]any{"type": "string", "description": "Optional block ID to anchor a block-level comment"},
					"author":   map[string]any{"type": "string", "description": "Optional author display name (default: You)"},
					"scope":    map[string]any{"type": "string", "enum": []string{"page", "inline", "block"}, "description": "Optional explicit scope (auto-inferred from quote/block_id if omitted)"},
				},
				"required": []string{"note_id", "body"},
			},
		},
		{
			Name:        "reply_comment",
			Description: "Append a reply message to an existing comment thread.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"thread_id": map[string]any{"type": "string", "description": "Comment thread UUID or unique prefix"},
					"body":      map[string]any{"type": "string", "description": "Reply message text"},
					"author":    map[string]any{"type": "string", "description": "Optional author display name (default: You)"},
				},
				"required": []string{"thread_id", "body"},
			},
		},
		{
			Name:        "edit_comment",
			Description: "Edit the body text of an existing comment message by message UUID or unique short prefix.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"message_id": map[string]any{"type": "string", "description": "Comment message UUID or unique prefix"},
					"body":       map[string]any{"type": "string", "description": "Updated comment message text"},
				},
				"required": []string{"message_id", "body"},
			},
		},
		{
			Name:        "resolve_comment",
			Description: "Resolve (`resolved: true`, default) or reopen (`resolved: false`) a comment thread.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"thread_id": map[string]any{"type": "string", "description": "Comment thread UUID or unique prefix"},
					"resolved":  map[string]any{"type": "boolean", "default": true, "description": "Pass true to resolve or false to reopen"},
					"actor":     map[string]any{"type": "string", "description": "Optional actor display name (default: You)"},
				},
				"required": []string{"thread_id"},
			},
		},
		{
			Name:        "delete_comment",
			Description: "Delete a comment thread or individual reply message by UUID or unique short prefix.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "description": "Comment thread or message UUID or unique prefix"},
				},
				"required": []string{"id"},
			},
		},
	}
}

func (e *Engine) handleCommentToolCall(ctx context.Context, reqID json.RawMessage, toolName string, rawArgs json.RawMessage) (*RPCResponse, bool) {
	switch toolName {
	case "list_comments":
		var args struct {
			NoteID string `json:"note_id"`
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		ref := strings.TrimSpace(args.NoteID)
		if ref == "" {
			ref = strings.TrimSpace(args.ID)
		}
		threads, err := e.ops.ListComments(ctx, ref, args.Status)
		return toolResp(reqID, map[string]any{"threads": threads}, err), true

	case "get_comment_thread":
		var args struct {
			ThreadID string `json:"thread_id"`
			ID       string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		ref := strings.TrimSpace(args.ThreadID)
		if ref == "" {
			ref = strings.TrimSpace(args.ID)
		}
		th, err := e.ops.GetCommentThread(ctx, ref)
		return toolResp(reqID, th, err), true

	case "create_comment":
		var args struct {
			ID        string `json:"id"`
			NoteID    string `json:"note_id"`
			Body      string `json:"body"`
			Author    string `json:"author"`
			Scope     string `json:"scope"`
			BlockID   string `json:"block_id"`
			Quote     string `json:"quote"`
			QuoteText string `json:"quote_text"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		th, err := e.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
			ID:        args.ID,
			NoteID:    args.NoteID,
			Body:      args.Body,
			Author:    args.Author,
			Scope:     args.Scope,
			BlockID:   args.BlockID,
			Quote:     args.Quote,
			QuoteText: args.QuoteText,
		})
		return toolResp(reqID, th, err), true

	case "reply_comment":
		var args struct {
			ThreadID string `json:"thread_id"`
			ID       string `json:"id"`
			Body     string `json:"body"`
			Author   string `json:"author"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		ref := strings.TrimSpace(args.ThreadID)
		if ref == "" {
			ref = strings.TrimSpace(args.ID)
		}
		th, err := e.ops.ReplyCommentThread(ctx, ref, args.Author, args.Body)
		return toolResp(reqID, th, err), true

	case "edit_comment":
		var args struct {
			MessageID string `json:"message_id"`
			ID        string `json:"id"`
			Body      string `json:"body"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		ref := strings.TrimSpace(args.MessageID)
		if ref == "" {
			ref = strings.TrimSpace(args.ID)
		}
		th, err := e.ops.EditCommentMessage(ctx, ref, args.Body)
		return toolResp(reqID, th, err), true

	case "resolve_comment":
		var args struct {
			ThreadID string `json:"thread_id"`
			ID       string `json:"id"`
			Resolved *bool  `json:"resolved"`
			Actor    string `json:"actor"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		ref := strings.TrimSpace(args.ThreadID)
		if ref == "" {
			ref = strings.TrimSpace(args.ID)
		}
		resolved := true
		if args.Resolved != nil {
			resolved = *args.Resolved
		}
		th, err := e.ops.ResolveCommentThread(ctx, ref, resolved, args.Actor)
		return toolResp(reqID, th, err), true

	case "delete_comment":
		var args struct {
			ID       string `json:"id"`
			ThreadID string `json:"thread_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
		ref := strings.TrimSpace(args.ID)
		if ref == "" {
			ref = strings.TrimSpace(args.ThreadID)
		}
		res, err := e.ops.DeleteComment(ctx, ref)
		return toolResp(reqID, res, err), true

	default:
		return nil, false
	}
}

package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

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

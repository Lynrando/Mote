package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func firstNonEmptyMCP(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func (e *Engine) handleBlocksAndHistoryToolCall(ctx context.Context, id json.RawMessage, name string, rawArgs json.RawMessage) (*RPCResponse, bool) {
	switch name {
	case "list_note_blocks":
		var args struct {
			NoteID string `json:"note_id"`
			ID     string `json:"id"`
			Note   string `json:"note"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ListNoteBlocks(ctx, firstNonEmptyMCP(args.NoteID, args.ID, args.Note))
		return toolResp(id, res, err), true

	case "get_note_block":
		var args struct {
			NoteID   string `json:"note_id"`
			ID       string `json:"id"`
			BlockRef string `json:"block_ref"`
			BlockID  string `json:"block_id"`
			Path     string `json:"path"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.GetNoteBlock(ctx,
			firstNonEmptyMCP(args.NoteID, args.ID),
			firstNonEmptyMCP(args.BlockRef, args.BlockID, args.Path))
		return toolResp(id, res, err), true

	case "insert_note_blocks":
		var args struct {
			NoteID      string                   `json:"note_id"`
			ID          string                   `json:"id"`
			Position    string                   `json:"position"`
			TargetBlock string                   `json:"target_block"`
			Target      string                   `json:"target"`
			BlockRef    string                   `json:"block_ref"`
			ColumnIndex *int                     `json:"column_index"`
			Markdown    string                   `json:"markdown"`
			Content     string                   `json:"content"`
			Block       *noteops.BlockSpecInput  `json:"block"`
			Blocks      []noteops.BlockSpecInput `json:"blocks"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		md := args.Markdown
		if md == "" {
			md = args.Content
		}
		res, err := e.ops.InsertNoteBlocks(ctx, firstNonEmptyMCP(args.NoteID, args.ID), noteops.InsertBlocksInput{
			Position:    args.Position,
			TargetBlock: firstNonEmptyMCP(args.TargetBlock, args.Target, args.BlockRef),
			ColumnIndex: args.ColumnIndex,
			Markdown:    md,
			Block:       args.Block,
			Blocks:      args.Blocks,
		})
		return toolResp(id, res, err), true

	case "update_note_block":
		var args struct {
			NoteID   string `json:"note_id"`
			ID       string `json:"id"`
			BlockRef string `json:"block_ref"`
			BlockID  string `json:"block_id"`
			Path     string `json:"path"`
			noteops.UpdateBlockInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.UpdateNoteBlock(ctx,
			firstNonEmptyMCP(args.NoteID, args.ID),
			firstNonEmptyMCP(args.BlockRef, args.BlockID, args.Path),
			args.UpdateBlockInput)
		return toolResp(id, res, err), true

	case "convert_note_block":
		var args struct {
			NoteID     string         `json:"note_id"`
			ID         string         `json:"id"`
			BlockRef   string         `json:"block_ref"`
			BlockID    string         `json:"block_id"`
			Path       string         `json:"path"`
			TargetType string         `json:"target_type"`
			Type       string         `json:"type"`
			Attrs      map[string]any `json:"attrs"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.ConvertNoteBlock(ctx,
			firstNonEmptyMCP(args.NoteID, args.ID),
			firstNonEmptyMCP(args.BlockRef, args.BlockID, args.Path),
			firstNonEmptyMCP(args.TargetType, args.Type),
			args.Attrs)
		return toolResp(id, res, err), true

	case "move_note_block":
		var args struct {
			NoteID      string `json:"note_id"`
			ID          string `json:"id"`
			BlockRef    string `json:"block_ref"`
			BlockID     string `json:"block_id"`
			TargetBlock string `json:"target_block"`
			Target      string `json:"target"`
			Position    string `json:"position"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.MoveNoteBlock(ctx,
			firstNonEmptyMCP(args.NoteID, args.ID),
			firstNonEmptyMCP(args.BlockRef, args.BlockID),
			firstNonEmptyMCP(args.TargetBlock, args.Target),
			args.Position)
		return toolResp(id, res, err), true

	case "delete_note_block":
		var args struct {
			NoteID   string `json:"note_id"`
			ID       string `json:"id"`
			BlockRef string `json:"block_ref"`
			BlockID  string `json:"block_id"`
			Path     string `json:"path"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		res, err := e.ops.DeleteNoteBlock(ctx,
			firstNonEmptyMCP(args.NoteID, args.ID),
			firstNonEmptyMCP(args.BlockRef, args.BlockID, args.Path))
		return toolResp(id, res, err), true

	case "list_note_revisions":
		var args struct {
			NoteID string `json:"note_id"`
			ID     string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		revs, err := e.ops.ListNoteRevisions(ctx, firstNonEmptyMCP(args.NoteID, args.ID))
		return toolResp(id, map[string]any{"revisions": revs}, err), true

	case "get_note_revision":
		var args struct {
			NoteID     string `json:"note_id"`
			ID         string `json:"id"`
			RevisionID string `json:"revision_id"`
			RevID      string `json:"rev_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		rev, err := e.ops.GetNoteRevision(ctx,
			firstNonEmptyMCP(args.NoteID, args.ID),
			firstNonEmptyMCP(args.RevisionID, args.RevID))
		return toolResp(id, rev, err), true

	case "restore_note_revision":
		var args struct {
			NoteID     string `json:"note_id"`
			ID         string `json:"id"`
			RevisionID string `json:"revision_id"`
			RevID      string `json:"rev_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		note, err := e.ops.RestoreNoteRevision(ctx,
			firstNonEmptyMCP(args.NoteID, args.ID),
			firstNonEmptyMCP(args.RevisionID, args.RevID))
		return toolResp(id, note, err), true

	case "update_folder":
		var args struct {
			Folder   string          `json:"folder"`
			FolderID string          `json:"folder_id"`
			ID       string          `json:"id"`
			Ref      string          `json:"ref"`
			Name     *string         `json:"name"`
			Icon     *string         `json:"icon"`
			Parent   *string         `json:"parent"`
			ParentID *string         `json:"parent_id"`
			Root     bool            `json:"root"`
			Hidden   *model.FlexBool `json:"hidden"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		var keyProbe map[string]json.RawMessage
		hasParentID := false
		if json.Unmarshal(rawArgs, &keyProbe) == nil {
			if _, ok := keyProbe["parent_id"]; ok {
				hasParentID = true
			}
		}
		ref := firstNonEmptyMCP(args.Folder, args.FolderID, args.ID, args.Ref)
		res, err := e.ops.UpdateFolder(ctx, ref, noteops.UpdateFolderInput{
			Name:        args.Name,
			Icon:        args.Icon,
			Parent:      args.Parent,
			ParentID:    args.ParentID,
			HasParentID: hasParentID,
			MoveToRoot:  args.Root,
			Hidden:      args.Hidden,
		})
		return toolResp(id, res, err), true

	case "delete_folder":
		var args struct {
			Folder    string `json:"folder"`
			FolderID  string `json:"folder_id"`
			ID        string `json:"id"`
			Ref       string `json:"ref"`
			Permanent bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := firstNonEmptyMCP(args.Folder, args.FolderID, args.ID, args.Ref)
		res, err := e.ops.DeleteFolder(ctx, ref, args.Permanent)
		return toolResp(id, res, err), true

	case "restore_folder":
		var args struct {
			Folder   string `json:"folder"`
			FolderID string `json:"folder_id"`
			ID       string `json:"id"`
			Ref      string `json:"ref"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := firstNonEmptyMCP(args.Folder, args.FolderID, args.ID, args.Ref)
		res, err := e.ops.RestoreFolder(ctx, ref)
		return toolResp(id, res, err), true

	case "get_template":
		var args struct {
			Template   string `json:"template"`
			TemplateID string `json:"template_id"`
			ID         string `json:"id"`
			Name       string `json:"name"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := firstNonEmptyMCP(args.Template, args.TemplateID, args.ID, args.Name)
		res, err := e.ops.GetTemplateDetail(ctx, ref)
		return toolResp(id, res, err), true

	case "create_template":
		var args noteops.CreateTemplateInput
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		tpl, err := e.ops.CreateTemplate(ctx, args)
		if err != nil {
			return toolResp(id, nil, err), true
		}
		d := noteops.BuildTemplateDetail(*tpl)
		return toolResp(id, &d, nil), true

	case "update_template":
		var args struct {
			Template   string `json:"template"`
			TemplateID string `json:"template_id"`
			ID         string `json:"id"`
			noteops.UpdateTemplateInput
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := firstNonEmptyMCP(args.Template, args.TemplateID, args.ID)
		tpl, err := e.ops.UpdateTemplate(ctx, ref, args.UpdateTemplateInput)
		if err != nil {
			return toolResp(id, nil, err), true
		}
		d := noteops.BuildTemplateDetail(*tpl)
		return toolResp(id, &d, nil), true

	case "delete_template":
		var args struct {
			Template   string `json:"template"`
			TemplateID string `json:"template_id"`
			ID         string `json:"id"`
			Permanent  bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := firstNonEmptyMCP(args.Template, args.TemplateID, args.ID)
		tpl, err := e.ops.DeleteTemplate(ctx, ref, args.Permanent)
		if err != nil {
			return toolResp(id, nil, err), true
		}
		return toolResp(id, map[string]any{"deleted": true, "id": tpl.ID}, nil), true
	}

	return nil, false
}

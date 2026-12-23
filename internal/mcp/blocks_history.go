package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (e *Engine) blocksAndHistoryToolDefinitions() []toolDefinition {
	return []toolDefinition{
		// --- Structured Document Block Tools (7) ---
		{
			Name:        "list_note_blocks",
			Description: "List the structured tree of all top-level and nested ProseMirror document blocks (including columns, toggles, callouts, lists, math, code, mermaid, svg, tables, and embeds) in a note by UUID, prefix, or title.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id": map[string]any{"type": "string", "description": "Note UUID, unique short prefix, or title"},
					"id":      map[string]any{"type": "string", "description": "Alias for note_id"},
				},
				"required": []string{"note_id"},
			},
		},
		{
			Name:        "get_note_block",
			Description: "Get a single document block from a note by stable block ID or hierarchical path (e.g. '0', '2.1', '1.0').",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":   map[string]any{"type": "string", "description": "Note UUID, unique short prefix, or title"},
					"block_ref": map[string]any{"type": "string", "description": "Block ID or dot-separated index path (e.g. '0', '2.1')"},
					"block_id":  map[string]any{"type": "string", "description": "Alias for block_ref"},
				},
				"required": []string{"note_id", "block_ref"},
			},
		},
		{
			Name:        "insert_note_blocks",
			Description: "Insert one or more blocks (parsed from rich Markdown or structured block specs: paragraph, heading, toggleHeading, toggleBlock, bulletList, orderedList, taskList, blockquote, callout, codeBlock, mermaid, svg, blockMath, htmlBlock/html, table, horizontalRule, columnList with 2-4 columns & ratios, moteImage/image with sha256 or /api/v1/blobs/<sha256> & optional caption/mime_type/width/height, moteAttachment/file with sha256 & filename/mime_type/size_bytes, moteCollection, moteWhiteboard) at start, end, before, after, or inside a target block. For vector diagrams, pass raw SVG directly via block: {\"type\": \"svg\", \"svg\": \"<svg viewBox='...'>...</svg>\"} (or \"code\"), or include ```svg / standalone <svg>...</svg> in markdown—no htmlBlock wrapper or image upload required. Markdown lines like `![caption](/api/v1/blobs/<sha256>)`, `![caption](assets/<sha256>)`, or `[file.pdf](/api/v1/blobs/<sha256>)` automatically create canonical moteImage/moteAttachment blocks.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":      map[string]any{"type": "string", "description": "Target note UUID, short prefix, or title"},
					"position":     map[string]any{"type": "string", "enum": []string{"start", "end", "before", "after", "inside"}, "description": "Insertion position (default 'end' when target_block omitted, 'after' when target_block set)"},
					"target_block": map[string]any{"type": "string", "description": "Target block ID or hierarchical path (required for before, after, inside)"},
					"column_index": map[string]any{"type": "integer", "description": "Optional 0-based column index when inserting inside a columnList"},
					"markdown":     map[string]any{"type": "string", "description": "Optional rich Markdown to parse into blocks"},
					"block":        map[string]any{"type": "object", "description": "Optional single structured BlockSpecInput object"},
					"blocks":       map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Optional array of structured BlockSpecInput objects"},
				},
				"required": []string{"note_id"},
			},
		},
		{
			Name:        "update_note_block",
			Description: "Update an individual block's content, Markdown, LaTeX, HTML, code, language, heading level, toggle open state, task checked state, callout variant/emoji/hue, column width ratios, table cells, or image/attachment sha256/caption/filename in-place without overwriting sibling or child blocks.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":    map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"block_ref":  map[string]any{"type": "string", "description": "Block ID or hierarchical path (e.g. '0', '2.1')"},
					"markdown":   map[string]any{"type": "string", "description": "Updated Markdown content"},
					"content":    map[string]any{"type": "string", "description": "Alias for markdown"},
					"latex":      map[string]any{"type": "string", "description": "Updated LaTeX expression for blockMath"},
					"html":       map[string]any{"type": "string", "description": "Updated raw HTML content for rendered htmlBlock"},
					"code":       map[string]any{"type": "string", "description": "Updated source code for codeBlock"},
					"svg":        map[string]any{"type": "string", "description": "Updated raw SVG markup for an svg diagram block"},
					"language":   map[string]any{"type": "string", "description": "Updated codeBlock language (including 'mermaid' and 'svg')"},
					"level":      map[string]any{"type": "integer", "minimum": 1, "maximum": 4, "description": "Updated heading or toggleHeading level"},
					"open":       map[string]any{"type": "boolean", "description": "Updated open/collapsed state for toggleHeading or toggleBlock"},
					"checked":    map[string]any{"type": "boolean", "description": "Updated checked state for taskItem or taskList"},
					"variant":    map[string]any{"type": "string", "enum": []string{"info", "tip", "warn", "note"}, "description": "Updated callout variant"},
					"emoji":      map[string]any{"type": "string", "description": "Updated callout emoji"},
					"hue":        map[string]any{"type": "string", "description": "Updated callout hue"},
					"title":      map[string]any{"type": "string", "description": "Updated summary/title for toggle or embed block"},
					"height":     map[string]any{"type": "integer", "description": "Updated height for moteWhiteboard or moteImage"},
					"width":      map[string]any{"type": "integer", "description": "Updated width for moteImage"},
					"sha256":     map[string]any{"type": "string", "description": "Updated blob SHA-256 (or /api/v1/blobs/<sha256> / assets/<sha256>) for moteImage or moteAttachment"},
					"src":        map[string]any{"type": "string", "description": "Alias for sha256 on moteImage or moteAttachment"},
					"caption":    map[string]any{"type": "string", "description": "Updated caption for moteImage"},
					"filename":   map[string]any{"type": "string", "description": "Updated filename for moteAttachment"},
					"mime_type":  map[string]any{"type": "string", "description": "Updated MIME type for moteImage or moteAttachment"},
					"size_bytes": map[string]any{"type": "integer", "description": "Updated byte size for moteAttachment"},
					"ratios":     map[string]any{"type": "array", "items": map[string]any{"type": "number"}, "description": "Updated column width ratios (e.g. [0.4, 0.6])"},
					"cells":      map[string]any{"type": "array", "items": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "description": "Updated 2D table cell strings"},
					"attrs":      map[string]any{"type": "object", "description": "Optional raw attribute overrides"},
				},
				"required": []string{"note_id", "block_ref"},
			},
		},
		{
			Name:        "convert_note_block",
			Description: "Convert a block into another Mote block kind (paragraph, h1-h3, toggleH1-toggleH3, toggleBlock, bulletList, orderedList, taskList, blockquote, callout, codeBlock, mermaid, svg, blockMath, htmlBlock, columns2, columns3) while preserving its inline content and marks.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":     map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"block_ref":   map[string]any{"type": "string", "description": "Block ID or hierarchical path to convert"},
					"target_type": map[string]any{"type": "string", "description": "Target block kind (paragraph, h1, h2, h3, toggleH1, toggleH2, toggleH3, toggleBlock, bulletList, orderedList, taskList, blockquote, callout, codeBlock, mermaid, svg, blockMath, htmlBlock, columns2, columns3)"},
					"attrs":       map[string]any{"type": "object", "description": "Optional target attributes (variant, emoji, language, level, ratios)"},
				},
				"required": []string{"note_id", "block_ref", "target_type"},
			},
		},
		{
			Name:        "move_note_block",
			Description: "Move or reorder a block before, after, or inside another block (including moving blocks into or out of columns, toggles, callouts, and lists).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":      map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"block_ref":    map[string]any{"type": "string", "description": "Source block ID or hierarchical path"},
					"target_block": map[string]any{"type": "string", "description": "Destination block ID or hierarchical path"},
					"position":     map[string]any{"type": "string", "enum": []string{"before", "after", "inside"}, "default": "after", "description": "Placement relative to target_block"},
				},
				"required": []string{"note_id", "block_ref", "target_block"},
			},
		},
		{
			Name:        "delete_note_block",
			Description: "Delete a single block from a note by ID or hierarchical path (ensuring at least 1 empty paragraph remains if the last block was deleted).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":   map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"block_ref": map[string]any{"type": "string", "description": "Block ID or hierarchical path to delete"},
				},
				"required": []string{"note_id", "block_ref"},
			},
		},

		// --- Note Revision History Tools (3) ---
		{
			Name:        "list_note_revisions",
			Description: "List local revision history snapshots for a note ordered newest first.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id": map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"id":      map[string]any{"type": "string", "description": "Alias for note_id"},
				},
				"required": []string{"note_id"},
			},
		},
		{
			Name:        "get_note_revision",
			Description: "Get a full historical revision snapshot (including content_json, rendered Markdown, and plain_text) for a note by revision ID or unique prefix.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":     map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"revision_id": map[string]any{"type": "string", "description": "Revision UUID or unique short prefix"},
				},
				"required": []string{"note_id", "revision_id"},
			},
		},
		{
			Name:        "restore_note_revision",
			Description: "Restore a note to a historical revision snapshot (automatically recording a 'before_restore' undo snapshot first).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note_id":     map[string]any{"type": "string", "description": "Note UUID, short prefix, or title"},
					"revision_id": map[string]any{"type": "string", "description": "Revision UUID or unique short prefix to restore"},
				},
				"required": []string{"note_id", "revision_id"},
			},
		},

		// --- Folder & Template Completion Tools (7) ---
		{
			Name:        "update_folder",
			Description: "Rename a folder, update its icon, or move it under another parent folder (or workspace root) with cycle protection.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"folder":    map[string]any{"type": "string", "description": "Folder path, UUID, unique prefix, or name"},
					"id":        map[string]any{"type": "string", "description": "Alias for folder"},
					"name":      map[string]any{"type": "string", "description": "New folder name"},
					"icon":      map[string]any{"type": "string", "description": "Updated folder emoji/icon"},
					"parent":    map[string]any{"type": "string", "description": "New parent folder path, UUID, or name"},
					"parent_id": map[string]any{"type": []string{"string", "null"}, "description": "New parent folder ID (or null to move to root)"},
					"root":      map[string]any{"type": "boolean", "description": "Move folder to workspace root"},
					"hidden":    map[string]any{"type": "boolean", "description": "Hide or unhide the folder (and its subtree via inheritance) in desktop foreground views"},
				},
			},
		},
		{
			Name:        "delete_folder",
			Description: "Soft-delete (or permanently delete) a folder by path, UUID, prefix, or name, safely reparenting child folders and notes.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"folder":    map[string]any{"type": "string", "description": "Folder path, UUID, unique prefix, or name"},
					"id":        map[string]any{"type": "string", "description": "Alias for folder"},
					"permanent": map[string]any{"type": "boolean", "description": "Permanently delete instead of soft-delete (default false)"},
				},
			},
		},
		{
			Name:        "restore_folder",
			Description: "Restore a soft-deleted folder by path, UUID, unique prefix, or name.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"folder": map[string]any{"type": "string", "description": "Folder path, UUID, unique prefix, or name"},
					"id":     map[string]any{"type": "string", "description": "Alias for folder"},
				},
			},
		},
		{
			Name:        "get_template",
			Description: "Get full metadata, content_json, rendered Markdown, tags, and custom property drafts of a template by ID, prefix, or name.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"template": map[string]any{"type": "string", "description": "Template UUID, unique prefix, or name"},
					"id":       map[string]any{"type": "string", "description": "Alias for template"},
				},
			},
		},
		{
			Name:        "create_template",
			Description: "Create a reusable note or database template from Markdown/content_json or by cloning an existing note via from_note_id.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":          map[string]any{"type": "string", "description": "Template name"},
					"from_note_id":  map[string]any{"type": "string", "description": "Optional source note ID or prefix to clone"},
					"icon":          map[string]any{"type": "string", "description": "Optional emoji/icon"},
					"description":   map[string]any{"type": "string", "description": "Optional description"},
					"scope":         map[string]any{"type": "string", "enum": []string{"note", "database", "any"}, "default": "any"},
					"title_pattern": map[string]any{"type": "string", "description": "Optional default title pattern (supports @Today, @Now, @Time, @Weekday)"},
					"content":       map[string]any{"type": "string", "description": "Template Markdown body"},
					"content_json":  map[string]any{"type": "object", "description": "Optional Tiptap ProseMirror JSON document"},
					"tags":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Default tags"},
					"properties":    map[string]any{"type": "object", "description": "Default custom property drafts"},
				},
			},
		},
		{
			Name:        "update_template",
			Description: "Update an existing template's name, icon, description, scope, title_pattern, Markdown content, tags, or properties.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"template":      map[string]any{"type": "string", "description": "Template UUID, unique prefix, or name"},
					"id":            map[string]any{"type": "string", "description": "Alias for template"},
					"name":          map[string]any{"type": "string", "description": "Updated template name"},
					"icon":          map[string]any{"type": "string", "description": "Updated icon"},
					"description":   map[string]any{"type": "string", "description": "Updated description"},
					"scope":         map[string]any{"type": "string", "enum": []string{"note", "database", "any"}},
					"title_pattern": map[string]any{"type": "string", "description": "Updated title pattern"},
					"content":       map[string]any{"type": "string", "description": "Replacement Markdown body"},
					"content_json":  map[string]any{"type": "object", "description": "Optional replacement ProseMirror JSON document"},
					"tags":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Replacement default tags"},
					"properties":    map[string]any{"type": "object", "description": "Replacement property drafts"},
				},
			},
		},
		{
			Name:        "delete_template",
			Description: "Soft-delete (or permanently delete) a template by ID, unique prefix, or name.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"template":  map[string]any{"type": "string", "description": "Template UUID, unique prefix, or name"},
					"id":        map[string]any{"type": "string", "description": "Alias for template"},
					"permanent": map[string]any{"type": "boolean", "description": "Permanently delete template (default false)"},
				},
			},
		},
	}
}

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

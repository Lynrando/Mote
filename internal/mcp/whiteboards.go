package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (e *Engine) whiteboardToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "get_whiteboard",
			Description: "Get full metadata, scene_json, viewport, parsed structured elements, and attached note IDs of a whiteboard by UUID, short prefix, or title.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":            map[string]any{"type": "string", "description": "Whiteboard UUID, unique prefix, or title"},
					"whiteboard_id": map[string]any{"type": "string", "description": "Alias for id"},
					"include_svg":   map[string]any{"type": "boolean", "description": "Include standalone vector SVG rendering in response (default false)"},
				},
			},
		},
		{
			Name:        "update_whiteboard",
			Description: "Update a whiteboard's title, folder placement (or root=true), pinned state, embedded flag, or scene_json.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":            map[string]any{"type": "string", "description": "Whiteboard UUID, unique prefix, or title"},
					"whiteboard_id": map[string]any{"type": "string", "description": "Alias for id"},
					"title":         map[string]any{"type": "string", "description": "New whiteboard title"},
					"folder":        map[string]any{"type": "string", "description": "Move whiteboard to target folder path or ID"},
					"folder_id":     map[string]any{"type": []string{"string", "null"}, "description": "Target folder ID (or null to move to root)"},
					"root":          map[string]any{"type": "boolean", "description": "Move whiteboard to workspace root (unfoldered)"},
					"pinned":        map[string]any{"type": "boolean", "description": "Pin or unpin whiteboard"},
					"hidden":        map[string]any{"type": "boolean", "description": "Hide or unhide whiteboard in desktop foreground views"},
					"is_embedded":   map[string]any{"type": "boolean", "description": "Mark whiteboard as embedded or standalone"},
					"scene_json":    map[string]any{"type": "object", "description": "Optional full replacement SceneJSON v1 object"},
					"thumbnail_svg": map[string]any{"type": "string", "description": "Optional custom thumbnail SVG"},
				},
			},
		},
		{
			Name:        "delete_whiteboard",
			Description: "Soft-delete a whiteboard into Trash (or permanently delete when permanent=true).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":            map[string]any{"type": "string", "description": "Whiteboard UUID, unique prefix, or title"},
					"whiteboard_id": map[string]any{"type": "string", "description": "Alias for id"},
					"permanent":     map[string]any{"type": "boolean", "description": "Permanently delete instead of moving to Trash (default false)"},
				},
			},
		},
		{
			Name:        "restore_whiteboard",
			Description: "Restore a soft-deleted whiteboard from Trash.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":            map[string]any{"type": "string", "description": "Whiteboard UUID, unique prefix, or title"},
					"whiteboard_id": map[string]any{"type": "string", "description": "Alias for id"},
				},
			},
		},
		{
			Name:        "detach_note_from_whiteboard",
			Description: "Remove all noteCard elements referencing a note from a whiteboard.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id": map[string]any{"type": "string", "description": "Target whiteboard UUID, unique prefix, or title"},
					"note_id":       map[string]any{"type": "string", "description": "Note UUID, unique prefix, or title to detach"},
				},
				"required": []string{"whiteboard_id", "note_id"},
			},
		},
		{
			Name:        "list_whiteboard_elements",
			Description: "List all structured elements, viewport, and summary counts on a whiteboard without reading raw scene_json.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id": map[string]any{"type": "string", "description": "Whiteboard UUID, unique prefix, or title"},
					"id":            map[string]any{"type": "string", "description": "Alias for whiteboard_id"},
				},
			},
		},
		{
			Name:        "add_whiteboard_element",
			Description: "Add a structured element (rect, ellipse, diamond, frame, sticky, text, line, arrow, pen, or noteCard) to a whiteboard with automatic non-overlapping placement when x/y are omitted.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id":   map[string]any{"type": "string", "description": "Target whiteboard UUID, unique prefix, or title"},
					"type":            map[string]any{"type": "string", "enum": []string{"rect", "ellipse", "diamond", "frame", "sticky", "text", "line", "arrow", "pen", "image", "noteCard"}, "description": "Element type"},
					"element_id":      map[string]any{"type": "string", "description": "Optional custom element ID"},
					"x":               map[string]any{"type": "number", "description": "Optional canvas X coordinate (auto-placed when omitted)"},
					"y":               map[string]any{"type": "number", "description": "Optional canvas Y coordinate (auto-placed when omitted)"},
					"width":           map[string]any{"type": "number", "description": "Optional element width"},
					"height":          map[string]any{"type": "number", "description": "Optional element height"},
					"text":            map[string]any{"type": "string", "description": "Text inside shape/sticky/text label"},
					"title":           map[string]any{"type": "string", "description": "Title for frame or noteCard"},
					"label":           map[string]any{"type": "string", "description": "Label on arrow or line"},
					"stroke_color":    map[string]any{"type": "string", "description": "Stroke color token (ink, slate, blue, emerald, amber, rose, violet) or #hex"},
					"fill_color":      map[string]any{"type": "string", "description": "Fill color token (transparent, paper, tint-gray, tint-blue, tint-green, tint-amber, tint-rose, tint-violet) or #hex"},
					"stroke_width":    map[string]any{"type": "number", "description": "Stroke width in DIPs (default 2)"},
					"stroke_style":    map[string]any{"type": "string", "enum": []string{"solid", "dashed"}, "default": "solid"},
					"sticky_tone":     map[string]any{"type": "string", "enum": []string{"sun", "mint", "sky", "rose", "sand"}, "default": "sun"},
					"note_id":         map[string]any{"type": "string", "description": "Note UUID, prefix, or title (required when type=noteCard)"},
					"display_mode":    map[string]any{"type": "string", "enum": []string{"compact", "expanded"}, "default": "compact"},
					"routing":         map[string]any{"type": "string", "enum": []string{"straight", "curved", "orthogonal"}, "default": "straight"},
					"start_arrowhead": map[string]any{"type": "string", "enum": []string{"none", "arrow"}},
					"end_arrowhead":   map[string]any{"type": "string", "enum": []string{"none", "arrow"}},
					"points":          map[string]any{"type": "array", "items": map[string]any{"type": "array", "items": map[string]any{"type": "number"}}, "description": "Optional pen points [[x,y],[x,y,pressure],...]"},
					"z_index":         map[string]any{"type": "integer", "description": "Optional z-order insertion index"},
				},
				"required": []string{"whiteboard_id", "type"},
			},
		},
		{
			Name:        "update_whiteboard_element",
			Description: "Partially update an element's position, size, text, colors, stroke style, sticky tone, noteCard display mode, connector routing, or z-index on a whiteboard (syncing bound connectors automatically).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id": map[string]any{"type": "string", "description": "Target whiteboard UUID, unique prefix, or title"},
					"element_id":    map[string]any{"type": "string", "description": "Element ID or unique prefix"},
					"x":             map[string]any{"type": "number", "description": "Updated X coordinate"},
					"y":             map[string]any{"type": "number", "description": "Updated Y coordinate"},
					"width":         map[string]any{"type": "number", "description": "Updated width"},
					"height":        map[string]any{"type": "number", "description": "Updated height"},
					"text":          map[string]any{"type": "string", "description": "Updated text"},
					"title":         map[string]any{"type": "string", "description": "Updated frame/noteCard title"},
					"label":         map[string]any{"type": "string", "description": "Updated connector label"},
					"stroke_color":  map[string]any{"type": "string", "description": "Updated stroke color"},
					"fill_color":    map[string]any{"type": "string", "description": "Updated fill color"},
					"stroke_width":  map[string]any{"type": "number", "description": "Updated stroke width"},
					"stroke_style":  map[string]any{"type": "string", "enum": []string{"solid", "dashed"}},
					"sticky_tone":   map[string]any{"type": "string", "enum": []string{"sun", "mint", "sky", "rose", "sand"}},
					"display_mode":  map[string]any{"type": "string", "enum": []string{"compact", "expanded"}},
					"routing":       map[string]any{"type": "string", "enum": []string{"straight", "curved", "orthogonal"}},
					"z_index":       map[string]any{"type": "integer", "description": "Updated z-order index"},
				},
				"required": []string{"whiteboard_id", "element_id"},
			},
		},
		{
			Name:        "connect_whiteboard_elements",
			Description: "Create a magnetically bound arrow or line connector between two elements on a whiteboard, auto-picking the nearest facing edge anchors when omitted.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id":   map[string]any{"type": "string", "description": "Target whiteboard UUID, unique prefix, or title"},
					"from_element_id": map[string]any{"type": "string", "description": "Source element ID or unique prefix"},
					"to_element_id":   map[string]any{"type": "string", "description": "Target element ID or unique prefix"},
					"type":            map[string]any{"type": "string", "enum": []string{"arrow", "line"}, "default": "arrow"},
					"from_anchor":     map[string]any{"type": "string", "enum": []string{"top", "right", "bottom", "left", "center"}, "description": "Optional source anchor (auto-selected when omitted)"},
					"to_anchor":       map[string]any{"type": "string", "enum": []string{"top", "right", "bottom", "left", "center"}, "description": "Optional target anchor (auto-selected when omitted)"},
					"label":           map[string]any{"type": "string", "description": "Optional connector label"},
					"routing":         map[string]any{"type": "string", "enum": []string{"straight", "curved", "orthogonal"}, "default": "straight"},
					"stroke_style":    map[string]any{"type": "string", "enum": []string{"solid", "dashed"}, "default": "solid"},
					"stroke_color":    map[string]any{"type": "string", "description": "Optional stroke color token or #hex"},
					"stroke_width":    map[string]any{"type": "number", "description": "Optional stroke width"},
					"start_arrowhead": map[string]any{"type": "string", "enum": []string{"none", "arrow"}},
					"end_arrowhead":   map[string]any{"type": "string", "enum": []string{"none", "arrow"}},
				},
				"required": []string{"whiteboard_id", "from_element_id", "to_element_id"},
			},
		},
		{
			Name:        "delete_whiteboard_element",
			Description: "Delete an element from a whiteboard by ID or unique prefix, cleaning up any connector bindings attached to it.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id": map[string]any{"type": "string", "description": "Target whiteboard UUID, unique prefix, or title"},
					"element_id":    map[string]any{"type": "string", "description": "Element ID or unique prefix to delete"},
				},
				"required": []string{"whiteboard_id", "element_id"},
			},
		},
		{
			Name:        "clear_whiteboard_elements",
			Description: "Clear all elements from a whiteboard scene while keeping the whiteboard metadata and viewport.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id": map[string]any{"type": "string", "description": "Target whiteboard UUID, unique prefix, or title"},
					"id":            map[string]any{"type": "string", "description": "Alias for whiteboard_id"},
				},
			},
		},
		{
			Name:        "convert_mermaid_to_whiteboard",
			Description: "Convert Mermaid diagram source (flowchart/graph TD/TB/LR/RL/BT, stateDiagram, mindmap, subgraph frames, shapes, and connectors) into positioned vector whiteboard elements, creating a new whiteboard or importing into an existing whiteboard.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"mermaid":       map[string]any{"type": "string", "description": "Mermaid diagram source code (optional ```mermaid fences are stripped automatically)"},
					"code":          map[string]any{"type": "string", "description": "Alias for mermaid"},
					"title":         map[string]any{"type": "string", "description": "Title for a newly created whiteboard (or optional new title when importing into an existing whiteboard)"},
					"folder":        map[string]any{"type": "string", "description": "Optional target folder path or ID"},
					"whiteboard_id": map[string]any{"type": "string", "description": "Optional existing whiteboard UUID, unique prefix, or title to import into"},
					"into":          map[string]any{"type": "string", "description": "Alias for whiteboard_id"},
					"replace":       map[string]any{"type": "boolean", "description": "When importing into an existing whiteboard, replace existing elements instead of appending below them (default false)"},
					"pinned":        map[string]any{"type": "boolean", "description": "Pin the created whiteboard"},
					"hidden":        map[string]any{"type": "boolean", "description": "Hide the created whiteboard from desktop foreground views"},
				},
			},
		},
		{
			Name:        "export_whiteboard_mermaid",
			Description: "Serialize a whiteboard's shapes, stickies, note cards, frame subgraphs, and bound connectors into clean Mermaid flowchart code.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"whiteboard_id": map[string]any{"type": "string", "description": "Whiteboard UUID, unique prefix, or title"},
					"id":            map[string]any{"type": "string", "description": "Alias for whiteboard_id"},
				},
			},
		},
	}
}

func (e *Engine) whiteboardResourceDefinitions() []resourceDefinition {
	return []resourceDefinition{
		{
			URI:         "mote://whiteboards",
			Name:        "Whiteboards",
			Description: "Active local whiteboards (canvases) with element counts and attached notes",
			MimeType:    "application/json",
		},
	}
}

func (e *Engine) whiteboardResourceTemplateDefinitions() []resourceTemplateDefinition {
	return []resourceTemplateDefinition{
		{
			URITemplate: "mote://whiteboards/{id}",
			Name:        "Whiteboard by ID",
			Description: "Read a whiteboard's metadata, viewport, and structured elements by UUID, short prefix, or title",
			MimeType:    "application/json",
		},
	}
}

func pickBoardRef(primary, secondary, tertiary string) string {
	for _, s := range []string{primary, secondary, tertiary} {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
	}
	return ""
}

type whiteboardDetailResponse struct {
	*model.Whiteboard
	Viewport noteops.WhiteboardViewport  `json:"viewport"`
	Elements []noteops.WhiteboardElement `json:"elements"`
	SVG      string                      `json:"svg,omitempty"`
}

func (e *Engine) buildWhiteboardDetailResponse(ctx context.Context, boardRef string, includeSVG bool) (*whiteboardDetailResponse, error) {
	wb, err := e.ops.GetWhiteboard(ctx, boardRef)
	if err != nil {
		return nil, err
	}
	elemsRes, err := e.ops.ListWhiteboardElements(ctx, wb.ID)
	if err != nil {
		return nil, err
	}
	out := &whiteboardDetailResponse{
		Whiteboard: wb,
		Viewport:   elemsRes.Viewport,
		Elements:   elemsRes.Elements,
	}
	if includeSVG {
		if svg, svgErr := e.ops.ExportWhiteboardSVG(ctx, wb.ID); svgErr == nil {
			out.SVG = svg
		}
	}
	return out, nil
}

func (e *Engine) handleWhiteboardToolCall(ctx context.Context, id json.RawMessage, name string, rawArgs json.RawMessage) (*RPCResponse, bool) {
	switch name {
	case "get_whiteboard":
		var args struct {
			ID           string `json:"id"`
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			IncludeSVG   bool   `json:"include_svg"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := pickBoardRef(args.ID, args.WhiteboardID, args.BoardID)
		res, err := e.buildWhiteboardDetailResponse(ctx, ref, args.IncludeSVG)
		return toolResp(id, res, err), true

	case "update_whiteboard":
		var args struct {
			ID           string           `json:"id"`
			WhiteboardID string           `json:"whiteboard_id"`
			BoardID      string           `json:"board_id"`
			Title        *string          `json:"title"`
			Folder       *string          `json:"folder"`
			FolderID     *string          `json:"folder_id"`
			Root         bool             `json:"root"`
			Pinned       *model.FlexBool  `json:"pinned"`
			Hidden       *model.FlexBool  `json:"hidden"`
			IsEmbedded   *model.FlexBool  `json:"is_embedded"`
			SceneJSON    *json.RawMessage `json:"scene_json"`
			ThumbnailSVG *string          `json:"thumbnail_svg"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		in := noteops.UpdateWhiteboardInput{
			Title:        args.Title,
			Folder:       args.Folder,
			FolderID:     args.FolderID,
			Pinned:       args.Pinned,
			Hidden:       args.Hidden,
			IsEmbedded:   args.IsEmbedded,
			SceneJSON:    args.SceneJSON,
			ThumbnailSVG: args.ThumbnailSVG,
		}
		var keyProbe map[string]json.RawMessage
		if json.Unmarshal(rawArgs, &keyProbe) == nil {
			if _, ok := keyProbe["folder_id"]; ok {
				in.HasFolderID = true
			}
		}
		if args.Root {
			in.HasFolderID = true
			in.FolderID = nil
			in.Folder = nil
		}
		ref := pickBoardRef(args.ID, args.WhiteboardID, args.BoardID)
		res, err := e.ops.UpdateWhiteboard(ctx, ref, in)
		return toolResp(id, res, err), true

	case "delete_whiteboard":
		var args struct {
			ID           string `json:"id"`
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			Permanent    bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := pickBoardRef(args.ID, args.WhiteboardID, args.BoardID)
		wb, err := e.ops.DeleteWhiteboard(ctx, ref, args.Permanent)
		if err != nil {
			return toolResp(id, nil, err), true
		}
		if args.Permanent {
			return toolResp(id, map[string]any{"deleted": true, "id": wb.ID}, nil), true
		}
		return toolResp(id, wb, nil), true

	case "restore_whiteboard":
		var args struct {
			ID           string `json:"id"`
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := pickBoardRef(args.ID, args.WhiteboardID, args.BoardID)
		res, err := e.ops.RestoreWhiteboard(ctx, ref)
		return toolResp(id, res, err), true

	case "detach_note_from_whiteboard":
		var args struct {
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			ID           string `json:"id"`
			NoteID       string `json:"note_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := pickBoardRef(args.WhiteboardID, args.BoardID, args.ID)
		res, err := e.ops.DetachNoteFromWhiteboard(ctx, ref, args.NoteID)
		return toolResp(id, res, err), true

	case "list_whiteboard_elements":
		var args struct {
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := pickBoardRef(args.WhiteboardID, args.BoardID, args.ID)
		res, err := e.ops.ListWhiteboardElements(ctx, ref)
		return toolResp(id, res, err), true

	case "add_whiteboard_element":
		var args struct {
			noteops.AddWhiteboardElementInput
			WhiteboardID string   `json:"whiteboard_id"`
			BoardID      string   `json:"board_id"`
			ElementID    string   `json:"element_id"`
			W            *float64 `json:"w"`
			H            *float64 `json:"h"`
			Color        string   `json:"color"`
			Stroke       string   `json:"stroke"`
			Fill         string   `json:"fill"`
			Style        string   `json:"style"`
			Mode         string   `json:"mode"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		boardRef := pickBoardRef(args.WhiteboardID, args.BoardID, "")
		in := args.AddWhiteboardElementInput
		if args.ElementID != "" {
			in.ID = args.ElementID
		} else if boardRef != "" && in.ID == boardRef {
			in.ID = ""
		}
		if boardRef == "" {
			boardRef = args.ID
			in.ID = args.ElementID
		}
		if in.Width == nil {
			in.Width = args.W
		}
		if in.Height == nil {
			in.Height = args.H
		}
		if in.StrokeColor == "" {
			in.StrokeColor = pickBoardRef(args.Stroke, args.Color, "")
		}
		if in.FillColor == "" {
			in.FillColor = args.Fill
		}
		if in.StrokeStyle == "" {
			in.StrokeStyle = args.Style
		}
		if in.DisplayMode == "" {
			in.DisplayMode = args.Mode
		}
		res, err := e.ops.AddWhiteboardElement(ctx, boardRef, in)
		return toolResp(id, res, err), true

	case "update_whiteboard_element":
		var args struct {
			noteops.UpdateWhiteboardElementInput
			WhiteboardID string   `json:"whiteboard_id"`
			BoardID      string   `json:"board_id"`
			ID           string   `json:"id"`
			ElementID    string   `json:"element_id"`
			ElemID       string   `json:"elem_id"`
			W            *float64 `json:"w"`
			H            *float64 `json:"h"`
			Color        *string  `json:"color"`
			Stroke       *string  `json:"stroke"`
			Fill         *string  `json:"fill"`
			Style        *string  `json:"style"`
			Mode         *string  `json:"mode"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		boardRef := pickBoardRef(args.WhiteboardID, args.BoardID, args.ID)
		elemRef := pickBoardRef(args.ElementID, args.ElemID, "")
		in := args.UpdateWhiteboardElementInput
		if in.Width == nil {
			in.Width = args.W
		}
		if in.Height == nil {
			in.Height = args.H
		}
		if in.StrokeColor == nil {
			if args.Stroke != nil {
				in.StrokeColor = args.Stroke
			} else {
				in.StrokeColor = args.Color
			}
		}
		if in.FillColor == nil {
			in.FillColor = args.Fill
		}
		if in.StrokeStyle == nil {
			in.StrokeStyle = args.Style
		}
		if in.DisplayMode == nil {
			in.DisplayMode = args.Mode
		}
		res, err := e.ops.UpdateWhiteboardElement(ctx, boardRef, elemRef, in)
		return toolResp(id, res, err), true

	case "upsert_whiteboard_element":
		var probe struct {
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			ElementID    string `json:"element_id"`
		}
		if err := json.Unmarshal(rawArgs, &probe); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		boardRef := pickBoardRef(probe.WhiteboardID, probe.BoardID, "")
		if strings.TrimSpace(probe.ElementID) != "" {
			if elemsRes, err := e.ops.ListWhiteboardElements(ctx, boardRef); err == nil {
				for _, el := range elemsRes.Elements {
					if el.ID == strings.TrimSpace(probe.ElementID) {
						return e.handleWhiteboardToolCall(ctx, id, "update_whiteboard_element", rawArgs)
					}
				}
			}
		}
		return e.handleWhiteboardToolCall(ctx, id, "add_whiteboard_element", rawArgs)

	case "connect_whiteboard_elements":
		var args struct {
			noteops.ConnectWhiteboardElementsInput
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			From         string `json:"from"`
			To           string `json:"to"`
			Style        string `json:"style"`
			Color        string `json:"color"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		boardRef := pickBoardRef(args.WhiteboardID, args.BoardID, "")
		in := args.ConnectWhiteboardElementsInput
		if in.FromElementID == "" {
			in.FromElementID = args.From
		}
		if in.ToElementID == "" {
			in.ToElementID = args.To
		}
		if in.StrokeStyle == "" {
			in.StrokeStyle = args.Style
		}
		if in.StrokeColor == "" {
			in.StrokeColor = args.Color
		}
		res, err := e.ops.ConnectWhiteboardElements(ctx, boardRef, in)
		return toolResp(id, res, err), true

	case "delete_whiteboard_element":
		var args struct {
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			ID           string `json:"id"`
			ElementID    string `json:"element_id"`
			ElemID       string `json:"elem_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		boardRef := pickBoardRef(args.WhiteboardID, args.BoardID, args.ID)
		elemRef := pickBoardRef(args.ElementID, args.ElemID, "")
		res, err := e.ops.DeleteWhiteboardElement(ctx, boardRef, elemRef)
		return toolResp(id, res, err), true

	case "clear_whiteboard_elements":
		var args struct {
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		boardRef := pickBoardRef(args.WhiteboardID, args.BoardID, args.ID)
		res, err := e.ops.ClearWhiteboardElements(ctx, boardRef)
		return toolResp(id, res, err), true

	case "convert_mermaid_to_whiteboard":
		var args struct {
			Mermaid      string         `json:"mermaid"`
			Code         string         `json:"code"`
			Source       string         `json:"source"`
			Title        string         `json:"title"`
			Folder       string         `json:"folder"`
			WhiteboardID string         `json:"whiteboard_id"`
			Into         string         `json:"into"`
			BoardID      string         `json:"board_id"`
			Replace      bool           `json:"replace"`
			Pinned       model.FlexBool `json:"pinned"`
			Hidden       model.FlexBool `json:"hidden"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		mermaidSrc := pickBoardRef(args.Mermaid, args.Code, args.Source)
		if mermaidSrc == "" {
			return toolResp(id, nil, fmt.Errorf("mermaid diagram source is required")), true
		}
		rawScene, thumb, _, err := noteops.MermaidToWhiteboardScene(mermaidSrc)
		if err != nil {
			return toolResp(id, nil, err), true
		}
		intoRef := pickBoardRef(args.WhiteboardID, args.Into, args.BoardID)
		title := strings.TrimSpace(args.Title)

		var targetWB *model.Whiteboard
		if intoRef != "" {
			existing, getErr := e.ops.GetWhiteboard(ctx, intoRef)
			if getErr != nil {
				return toolResp(id, nil, getErr), true
			}
			mergedScene, mergedThumb, _, mErr := noteops.MergeMermaidIntoWhiteboardScene(existing.SceneJSON, mermaidSrc, args.Replace)
			if mErr != nil {
				return toolResp(id, nil, mErr), true
			}
			patch := noteops.UpdateWhiteboardInput{
				SceneJSON:    &mergedScene,
				ThumbnailSVG: &mergedThumb,
			}
			if title != "" {
				patch.Title = &title
			}
			if f := strings.TrimSpace(args.Folder); f != "" {
				patch.Folder = &f
			}
			targetWB, err = e.ops.UpdateWhiteboard(ctx, existing.ID, patch)
			if err != nil {
				return toolResp(id, nil, err), true
			}
		} else {
			targetWB, err = e.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
				Title:        title,
				Folder:       strings.TrimSpace(args.Folder),
				SceneJSON:    rawScene,
				ThumbnailSVG: thumb,
				Pinned:       args.Pinned,
				Hidden:       args.Hidden,
			})
			if err != nil {
				return toolResp(id, nil, err), true
			}
		}
		detail, err := e.buildWhiteboardDetailResponse(ctx, targetWB.ID, false)
		return toolResp(id, detail, err), true

	case "export_whiteboard_mermaid":
		var args struct {
			WhiteboardID string `json:"whiteboard_id"`
			BoardID      string `json:"board_id"`
			ID           string `json:"id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		ref := pickBoardRef(args.WhiteboardID, args.BoardID, args.ID)
		wb, err := e.ops.GetWhiteboard(ctx, ref)
		if err != nil {
			return toolResp(id, nil, err), true
		}
		mermaidCode, elemCount := noteops.WhiteboardSceneToMermaid(wb.SceneJSON)
		return toolResp(id, map[string]any{
			"id":            wb.ID,
			"whiteboard_id": wb.ID,
			"title":         wb.Title,
			"element_count": elemCount,
			"mermaid":       mermaidCode,
		}, nil), true

	default:
		return nil, false
	}
}

func (e *Engine) handleWhiteboardResourceRead(ctx context.Context, id json.RawMessage, uri string) (*RPCResponse, bool) {
	switch {
	case uri == "mote://whiteboards":
		boards, err := e.ops.ListWhiteboards(ctx, false, true)
		if err != nil {
			return errorResp(id, ErrCodeInternalError, err.Error()), true
		}
		raw, _ := json.MarshalIndent(map[string]any{"whiteboards": boards}, "", "  ")
		return okResp(id, map[string]any{
			"contents": []map[string]any{{
				"uri":      uri,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		}), true

	case strings.HasPrefix(uri, "mote://whiteboards/"):
		rawID := strings.TrimPrefix(uri, "mote://whiteboards/")
		if decoded, err := url.PathUnescape(rawID); err == nil {
			rawID = decoded
		}
		detail, err := e.buildWhiteboardDetailResponse(ctx, rawID, false)
		if err != nil {
			if errors.Is(err, noteops.ErrNotFound) {
				return errorResp(id, ErrCodeResourceNotFound, err.Error()), true
			}
			return errorResp(id, ErrCodeInvalidParams, err.Error()), true
		}
		raw, _ := json.MarshalIndent(detail, "", "  ")
		return okResp(id, map[string]any{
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

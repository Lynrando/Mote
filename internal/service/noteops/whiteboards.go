package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"regexp"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	// MaxWhiteboardSceneBytes caps scene_json payload size at 16 MiB.
	MaxWhiteboardSceneBytes = 16 << 20
	// MaxWhiteboardThumbnailBytes caps thumbnail_svg payload size at 256 KiB.
	MaxWhiteboardThumbnailBytes = 256 << 10
)

var (
	svgOpenTagRe         = regexp.MustCompile(`(?is)^<svg(?:\s|>|/)`)
	svgCloseTagRe        = regexp.MustCompile(`(?is)(?:</svg\s*>|/>)$`)
	svgForbiddenTagRe    = regexp.MustCompile(`(?i)<\s*(?:script|iframe|object|embed)\b`)
	svgForbiddenSchemeRe = regexp.MustCompile(`(?i)(?:javascript|vbscript)\s*:|data\s*:\s*text/html`)
	svgEventAttrRe       = regexp.MustCompile(`(?i)[\s/"']on[a-z]+\s*=`)
)

// CreateWhiteboardInput defines parameters for creating a new whiteboard.
type CreateWhiteboardInput struct {
	ID           string          `json:"id,omitempty"`
	Title        string          `json:"title,omitempty"`
	FolderID     *string         `json:"folder_id,omitempty"`
	Folder       string          `json:"folder,omitempty"`
	SceneJSON    json.RawMessage `json:"scene_json,omitempty"`
	ThumbnailSVG string          `json:"thumbnail_svg,omitempty"`
	Pinned       model.FlexBool  `json:"pinned,omitempty"`
	IsEmbedded   model.FlexBool  `json:"is_embedded,omitempty"`
	Hidden       model.FlexBool  `json:"hidden,omitempty"`
}

// UpdateWhiteboardInput defines partial patch parameters for updating a whiteboard.
// HasFolderID distinguishes an omitted folder_id from an explicit null (move to root).
type UpdateWhiteboardInput struct {
	Title        *string          `json:"title,omitempty"`
	FolderID     *string          `json:"folder_id,omitempty"`
	Folder       *string          `json:"folder,omitempty"`
	HasFolderID  bool             `json:"-"`
	SceneJSON    *json.RawMessage `json:"scene_json,omitempty"`
	ThumbnailSVG *string          `json:"thumbnail_svg,omitempty"`
	Pinned       *model.FlexBool  `json:"pinned,omitempty"`
	IsEmbedded   *model.FlexBool  `json:"is_embedded,omitempty"`
	Hidden       *model.FlexBool  `json:"hidden,omitempty"`
}

// AttachNoteToWhiteboardInput configures attaching a Mote note as a noteCard on a whiteboard.
type AttachNoteToWhiteboardInput struct {
	NoteID      string   `json:"note_id"`
	X           *float64 `json:"x,omitempty"`
	Y           *float64 `json:"y,omitempty"`
	DisplayMode string   `json:"display_mode,omitempty"` // compact (default) | expanded
}

// ListWhiteboards returns lightweight whiteboard summaries (without scene_json),
// filtered by includeDeleted and includeEmbedded.
func (s *Service) ListWhiteboards(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.WhiteboardSummary, error) {
	return s.ListWhiteboardsWithVisibility(ctx, includeDeleted, includeEmbedded, VisibilityAll)
}

// ListWhiteboardsWithVisibility returns whiteboard summaries filtered by includeDeleted, includeEmbedded, and visibility.
func (s *Service) ListWhiteboardsWithVisibility(ctx context.Context, includeDeleted, includeEmbedded bool, vis VisibilityFilter) ([]model.WhiteboardSummary, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.store.ListWhiteboardSummaries(ctx, includeDeleted, includeEmbedded)
	if err != nil {
		return nil, err
	}
	out := make([]model.WhiteboardSummary, 0, len(items))
	for i := range items {
		if items[i].AttachedNoteIDs == nil {
			items[i].AttachedNoteIDs = []string{}
		}
		ws.hydrateWhiteboardSummaryVisibility(&items[i])
		if items[i].DeletedAt == nil && !vis.Matches(items[i].EffectiveHidden) {
			continue
		}
		out = append(out, items[i])
	}
	return out, nil
}

// GetWhiteboard fetches one full Whiteboard (including scene_json) by exact UUID or unique short prefix.
func (s *Service) GetWhiteboard(ctx context.Context, idOrPrefix string) (*model.Whiteboard, error) {
	wb, err := s.resolveWhiteboardRef(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}
	wb.Hidden = wb.HiddenAt != nil
	if wb.Hidden {
		wb.EffectiveHidden = true
	} else if wb.FolderID != nil && strings.TrimSpace(*wb.FolderID) != "" {
		if folders, fErr := s.store.ListFolders(ctx); fErr == nil {
			ws := buildWorkspaceSnapshot(nil, folders, nil, nil, nil, nil, nil)
			ws.hydrateWhiteboardVisibility(wb)
		}
	} else {
		wb.EffectiveHidden = false
	}
	return wb, nil
}

// CreateWhiteboard validates scene_json/thumbnail_svg/folder_id, persists the new whiteboard, and broadcasts SSE.
func (s *Service) CreateWhiteboard(ctx context.Context, in CreateWhiteboardInput) (*model.Whiteboard, error) {
	sceneJSON, elemCount, err := normalizeWhiteboardSceneJSON(in.SceneJSON)
	if err != nil {
		return nil, err
	}
	thumbSVG, err := validateWhiteboardThumbnailSVG(in.ThumbnailSVG)
	if err != nil {
		return nil, err
	}
	if thumbSVG == "" && elemCount > 0 {
		thumbSVG = s.renderSceneThumbnailSVG(ctx, sceneJSON)
	}

	var (
		folderID *string
		ws       *workspaceSnapshot
	)
	folderRef := ""
	if in.FolderID != nil && strings.TrimSpace(*in.FolderID) != "" {
		folderRef = strings.TrimSpace(*in.FolderID)
	} else if strings.TrimSpace(in.Folder) != "" {
		folderRef = strings.TrimSpace(in.Folder)
	}
	if folderRef != "" {
		var wsErr error
		ws, wsErr = s.loadWorkspaceMetadata(ctx)
		if wsErr != nil {
			return nil, wsErr
		}
		f, err := ws.resolveFolderRef(folderRef, false)
		if err != nil {
			return nil, err
		}
		id := f.ID
		folderID = &id
	}

	nowMs := s.nowMs()
	wbID := strings.TrimSpace(in.ID)
	if wbID == "" {
		wbID = model.NewUUIDv7()
	}
	var hiddenAt *int64
	if bool(in.Hidden) {
		ts := nowMs
		hiddenAt = &ts
	}
	wb := model.Whiteboard{
		ID:              wbID,
		FolderID:        folderID,
		Title:           strings.TrimSpace(in.Title),
		SceneJSON:       sceneJSON,
		ThumbnailSVG:    thumbSVG,
		Pinned:          bool(in.Pinned),
		IsEmbedded:      bool(in.IsEmbedded),
		ElementCount:    elemCount,
		AttachedNoteIDs: model.ExtractWhiteboardAttachedNoteIDs(sceneJSON),
		CreatedAt:       nowMs,
		UpdatedAt:       nowMs,
		HiddenAt:        hiddenAt,
		Hidden:          hiddenAt != nil,
		EffectiveHidden: hiddenAt != nil,
		DeletedAt:       nil,
	}

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, wb)
	})
	if err != nil {
		return nil, err
	}

	if ws != nil {
		ws.hydrateWhiteboardVisibility(&wb)
	} else if wb.FolderID != nil {
		if loaded, wsErr := s.loadWorkspaceMetadata(ctx); wsErr == nil {
			loaded.hydrateWhiteboardVisibility(&wb)
		}
	}
	s.publish("whiteboard", wb.ID, "upsert")
	return &wb, nil
}

// UpdateWhiteboard patches fields on an existing whiteboard and broadcasts SSE.
func (s *Service) UpdateWhiteboard(ctx context.Context, idOrPrefix string, in UpdateWhiteboardInput) (*model.Whiteboard, error) {
	existing, err := s.resolveWhiteboardRef(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}

	updated := *existing
	nowMs := s.nowMs()

	if in.Title != nil {
		updated.Title = strings.TrimSpace(*in.Title)
	}
	if in.Pinned != nil {
		updated.Pinned = bool(*in.Pinned)
	}
	if in.IsEmbedded != nil {
		updated.IsEmbedded = bool(*in.IsEmbedded)
	}
	if in.Hidden != nil {
		if bool(*in.Hidden) {
			if updated.HiddenAt == nil {
				ts := nowMs
				updated.HiddenAt = &ts
			}
		} else {
			updated.HiddenAt = nil
		}
	}
	if in.SceneJSON != nil {
		sceneJSON, elemCount, err := normalizeWhiteboardSceneJSON(*in.SceneJSON)
		if err != nil {
			return nil, err
		}
		updated.SceneJSON = sceneJSON
		updated.ElementCount = elemCount
		updated.AttachedNoteIDs = model.ExtractWhiteboardAttachedNoteIDs(sceneJSON)
	}
	if updated.AttachedNoteIDs == nil {
		updated.AttachedNoteIDs = model.ExtractWhiteboardAttachedNoteIDs(updated.SceneJSON)
	}
	if in.ThumbnailSVG != nil {
		thumbSVG, err := validateWhiteboardThumbnailSVG(*in.ThumbnailSVG)
		if err != nil {
			return nil, err
		}
		updated.ThumbnailSVG = thumbSVG
	} else if in.SceneJSON != nil {
		updated.ThumbnailSVG = s.renderSceneThumbnailSVG(ctx, updated.SceneJSON)
	}

	var ws *workspaceSnapshot
	if in.HasFolderID || in.FolderID != nil || in.Folder != nil {
		var rawRef string
		switch {
		case in.HasFolderID:
			if in.FolderID != nil {
				rawRef = strings.TrimSpace(*in.FolderID)
			}
		case in.FolderID != nil:
			rawRef = strings.TrimSpace(*in.FolderID)
		case in.Folder != nil:
			rawRef = strings.TrimSpace(*in.Folder)
		}

		if rawRef == "" {
			updated.FolderID = nil
		} else {
			var wsErr error
			ws, wsErr = s.loadWorkspaceMetadata(ctx)
			if wsErr != nil {
				return nil, wsErr
			}
			f, err := ws.resolveFolderRef(rawRef, false)
			if err != nil {
				return nil, err
			}
			id := f.ID
			updated.FolderID = &id
		}
	}

	updated.UpdatedAt = nowMs

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, updated)
	})
	if err != nil {
		return nil, err
	}

	if ws != nil {
		ws.hydrateWhiteboardVisibility(&updated)
	} else if updated.FolderID != nil {
		if loaded, wsErr := s.loadWorkspaceMetadata(ctx); wsErr == nil {
			loaded.hydrateWhiteboardVisibility(&updated)
		}
	} else {
		updated.Hidden = updated.HiddenAt != nil
		updated.EffectiveHidden = updated.Hidden
	}
	s.publish("whiteboard", updated.ID, "upsert")
	return &updated, nil
}

// DeleteWhiteboard soft-deletes a whiteboard into Trash, or permanently deletes it when permanent is true.
func (s *Service) DeleteWhiteboard(ctx context.Context, idOrPrefix string, permanent bool) (*model.Whiteboard, error) {
	existing, err := s.resolveWhiteboardRef(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	if permanent {
		err = s.store.WithTx(ctx, func(tx db.Tx) error {
			return tx.DeleteWhiteboardRow(ctx, existing.ID)
		})
		if err != nil {
			return nil, err
		}
		s.publish("whiteboard", existing.ID, "delete")
		return existing, nil
	}

	updated := *existing
	updated.DeletedAt = &nowMs
	updated.UpdatedAt = nowMs
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, updated)
	})
	if err != nil {
		return nil, err
	}

	s.publish("whiteboard", updated.ID, "delete")
	return &updated, nil
}

// RestoreWhiteboard restores a soft-deleted whiteboard from Trash.
// If its folder is missing or deleted, it safely falls back to the nearest active ancestor or root.
func (s *Service) RestoreWhiteboard(ctx context.Context, idOrPrefix string) (*model.Whiteboard, error) {
	existing, err := s.resolveWhiteboardRef(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	updated := *existing
	updated.DeletedAt = nil
	var ws *workspaceSnapshot
	if updated.FolderID != nil {
		var wsErr error
		ws, wsErr = s.loadWorkspaceMetadata(ctx)
		if wsErr != nil {
			return nil, wsErr
		}
		updated.FolderID = ws.resolveNoteFolder(updated.FolderID)
	}
	updated.UpdatedAt = nowMs

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, updated)
	})
	if err != nil {
		return nil, err
	}

	if ws != nil {
		ws.hydrateWhiteboardVisibility(&updated)
	} else {
		updated.Hidden = updated.HiddenAt != nil
		updated.EffectiveHidden = updated.Hidden
	}
	s.publish("whiteboard", updated.ID, "upsert")
	return &updated, nil
}

const (
	noteCardCompactWidth   = 280.0
	noteCardCompactHeight  = 160.0
	noteCardExpandedWidth  = 420.0
	noteCardExpandedHeight = 360.0
)

// AttachNoteToWhiteboard idempotently attaches a note as a NoteCardElement onto a whiteboard's
// scene_json, auto-placing it without overlapping existing elements when x/y are omitted, and
// broadcasts an SSE whiteboard upsert event.
func (s *Service) AttachNoteToWhiteboard(ctx context.Context, boardIDOrPrefix string, in AttachNoteToWhiteboardInput) (*model.Whiteboard, error) {
	existing, err := s.resolveWhiteboardRef(ctx, boardIDOrPrefix)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.NoteID) == "" {
		return nil, &BadRequestError{Message: "note_id is required"}
	}

	rawMode := strings.ToLower(strings.TrimSpace(in.DisplayMode))
	modeExplicit := rawMode != ""
	mode := "compact"
	switch rawMode {
	case "", "compact":
		mode = "compact"
	case "expanded":
		mode = "expanded"
	default:
		return nil, &BadRequestError{
			Code:    "invalid_display_mode",
			Message: fmt.Sprintf("display_mode must be \"compact\" or \"expanded\", got %q", in.DisplayMode),
		}
	}

	cardW, cardH := noteCardDimensions(mode)

	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	note, err := resolveNoteForWhiteboard(ws, in.NoteID)
	if err != nil {
		return nil, err
	}
	summary := ws.buildNoteSummary(*note)
	cardTitle := strings.TrimSpace(summary.Title)
	if cardTitle == "" {
		cardTitle = "Untitled"
	}

	sceneObj, elements, err := decodeWhiteboardSceneEnvelope(existing.SceneJSON)
	if err != nil {
		return nil, err
	}

	foundIdx := -1
	for i, rawEl := range elements {
		var probe struct {
			Type   string `json:"type"`
			NoteID string `json:"noteId"`
		}
		if json.Unmarshal(rawEl, &probe) == nil && probe.Type == "noteCard" && strings.TrimSpace(probe.NoteID) == summary.ID {
			foundIdx = i
			break
		}
	}

	if foundIdx >= 0 {
		var card map[string]any
		if err := json.Unmarshal(elements[foundIdx], &card); err != nil || card == nil {
			card = map[string]any{}
		}
		card["type"] = "noteCard"
		card["noteId"] = summary.ID
		card["title"] = cardTitle
		card["folderPath"] = summary.FolderPath
		card["excerpt"] = summary.Excerpt
		if in.X != nil && !math.IsNaN(*in.X) && !math.IsInf(*in.X, 0) {
			card["x"] = *in.X
		}
		if in.Y != nil && !math.IsNaN(*in.Y) && !math.IsInf(*in.Y, 0) {
			card["y"] = *in.Y
		}
		if modeExplicit {
			card["displayMode"] = mode
			card["width"] = cardW
			card["height"] = cardH
		} else if _, hasMode := card["displayMode"]; !hasMode {
			card["displayMode"] = mode
		}
		encoded, err := json.Marshal(card)
		if err != nil {
			return nil, err
		}
		elements[foundIdx] = encoded
	} else {
		x, y := computeNoteCardPosition(elements, cardW, cardH, in.X, in.Y)
		idHex := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
		if len(idHex) > 12 {
			idHex = idHex[:12]
		}
		card := map[string]any{
			"id":          "note_" + idHex,
			"type":        "noteCard",
			"x":           x,
			"y":           y,
			"width":       cardW,
			"height":      cardH,
			"strokeColor": "ink",
			"fillColor":   "paper",
			"strokeWidth": 1,
			"strokeStyle": "solid",
			"opacity":     1,
			"noteId":      summary.ID,
			"title":       cardTitle,
			"folderPath":  summary.FolderPath,
			"excerpt":     summary.Excerpt,
			"displayMode": mode,
		}
		encoded, err := json.Marshal(card)
		if err != nil {
			return nil, err
		}
		elements = append(elements, encoded)
	}

	newScene, elemCount, err := encodeWhiteboardSceneEnvelope(sceneObj, elements)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	updated := *existing
	updated.SceneJSON = newScene
	updated.ElementCount = elemCount
	updated.AttachedNoteIDs = model.ExtractWhiteboardAttachedNoteIDs(newScene)
	updated.ThumbnailSVG = s.renderSceneThumbnailSVG(ctx, newScene)
	updated.UpdatedAt = nowMs

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, updated)
	})
	if err != nil {
		return nil, err
	}

	ws.hydrateWhiteboardVisibility(&updated)
	s.publish("whiteboard", updated.ID, "upsert")
	return &updated, nil
}

// DetachNoteFromWhiteboard removes all noteCard elements referencing noteIDOrPrefix from a whiteboard
// and broadcasts an SSE whiteboard upsert event when modified.
func (s *Service) DetachNoteFromWhiteboard(ctx context.Context, boardIDOrPrefix, noteIDOrPrefix string) (*model.Whiteboard, error) {
	existing, err := s.resolveWhiteboardRef(ctx, boardIDOrPrefix)
	if err != nil {
		return nil, err
	}
	trimmedNote := strings.TrimSpace(noteIDOrPrefix)
	if trimmedNote == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}

	targetNoteID := ""
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	if note, resolveErr := resolveNoteForWhiteboard(ws, trimmedNote); resolveErr == nil {
		targetNoteID = note.ID
	} else if errors.Is(resolveErr, ErrNotFound) {
		// Allow detaching orphaned noteCards whose note was permanently deleted.
		lower := strings.ToLower(trimmedNote)
		var matches []string
		for _, attachedID := range existing.AttachedNoteIDs {
			if attachedID == trimmedNote {
				matches = []string{attachedID}
				break
			}
			if strings.HasPrefix(strings.ToLower(attachedID), lower) {
				matches = append(matches, attachedID)
			}
		}
		if len(matches) == 1 {
			targetNoteID = matches[0]
		} else if len(matches) > 1 {
			return nil, fmt.Errorf("%w: note prefix %q matched %d attached notes", ErrAmbiguousID, noteIDOrPrefix, len(matches))
		} else {
			return nil, resolveErr
		}
	} else {
		return nil, resolveErr
	}

	doc, err := parseWhiteboardSceneDoc(existing.SceneJSON)
	if err != nil {
		return nil, err
	}

	removedIDs := make(map[string]bool)
	for _, el := range doc.Elements {
		if el.Type == "noteCard" && strings.TrimSpace(el.NoteID) == targetNoteID {
			removedIDs[el.ID] = true
		}
	}
	if len(removedIDs) == 0 {
		res := *existing
		if res.AttachedNoteIDs == nil {
			res.AttachedNoteIDs = model.ExtractWhiteboardAttachedNoteIDs(res.SceneJSON)
		}
		return &res, nil
	}

	byID := indexWBElements(doc.Elements)
	filtered := make([]WhiteboardElement, 0, len(doc.Elements)-len(removedIDs))
	for _, el := range doc.Elements {
		if removedIDs[el.ID] {
			continue
		}
		if el.Type == "arrow" || el.Type == "line" {
			if el.StartBinding != nil && removedIDs[el.StartBinding.ElementID] {
				if target, ok := byID[el.StartBinding.ElementID]; ok {
					pt := getWBElementAnchorPoint(target, el.StartBinding.Anchor)
					el.StartPoint = &pt
				}
				el.StartBinding = nil
			}
			if el.EndBinding != nil && removedIDs[el.EndBinding.ElementID] {
				if target, ok := byID[el.EndBinding.ElementID]; ok {
					pt := getWBElementAnchorPoint(target, el.EndBinding.Anchor)
					el.EndPoint = &pt
				}
				el.EndBinding = nil
			}
		}
		filtered = append(filtered, el)
	}
	doc.Elements = filtered
	recomputeZIndices(doc.Elements)
	return s.persistWhiteboardSceneDoc(ctx, *existing, doc)
}

func noteCardDimensions(mode string) (float64, float64) {
	if mode == "expanded" {
		return noteCardExpandedWidth, noteCardExpandedHeight
	}
	return noteCardCompactWidth, noteCardCompactHeight
}

func decodeWhiteboardSceneEnvelope(raw json.RawMessage) (map[string]json.RawMessage, []json.RawMessage, error) {
	norm, _, err := normalizeWhiteboardSceneJSON(raw)
	if err != nil {
		return nil, nil, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(norm, &obj); err != nil {
		return nil, nil, &BadRequestError{Code: "invalid_scene_json", Message: "invalid scene_json: " + err.Error()}
	}
	if obj == nil {
		obj = make(map[string]json.RawMessage)
	}
	if _, ok := obj["version"]; !ok {
		obj["version"] = json.RawMessage(`1`)
	}
	if _, ok := obj["viewport"]; !ok {
		obj["viewport"] = json.RawMessage(`{"x":0,"y":0,"zoom":1}`)
	}
	var elems []json.RawMessage
	if rawElems, ok := obj["elements"]; ok {
		et := bytes.TrimSpace(rawElems)
		if len(et) > 0 && string(et) != "null" {
			if err := json.Unmarshal(et, &elems); err != nil {
				return nil, nil, &BadRequestError{Code: "invalid_scene_json", Message: "scene_json.elements must be a JSON array"}
			}
		}
	}
	if elems == nil {
		elems = make([]json.RawMessage, 0)
	}
	return obj, elems, nil
}

func encodeWhiteboardSceneEnvelope(obj map[string]json.RawMessage, elems []json.RawMessage) (json.RawMessage, int, error) {
	if elems == nil {
		elems = make([]json.RawMessage, 0)
	}
	rawElems, err := json.Marshal(elems)
	if err != nil {
		return nil, 0, err
	}
	obj["elements"] = json.RawMessage(rawElems)
	rawScene, err := json.Marshal(obj)
	if err != nil {
		return nil, 0, err
	}
	return normalizeWhiteboardSceneJSON(rawScene)
}

type rectBox struct {
	x, y, w, h float64
}

func rectsOverlapWithMargin(a, b rectBox, margin float64) bool {
	return a.x < b.x+b.w+margin &&
		a.x+a.w+margin > b.x &&
		a.y < b.y+b.h+margin &&
		a.y+a.h+margin > b.y
}

func computeNoteCardPosition(elements []json.RawMessage, width, height float64, optX, optY *float64) (float64, float64) {
	hasX := optX != nil && !math.IsNaN(*optX) && !math.IsInf(*optX, 0)
	hasY := optY != nil && !math.IsNaN(*optY) && !math.IsInf(*optY, 0)
	if hasX && hasY {
		return *optX, *optY
	}

	boxes := make([]rectBox, 0, len(elements))
	for _, raw := range elements {
		var b struct {
			X      float64 `json:"x"`
			Y      float64 `json:"y"`
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		}
		if json.Unmarshal(raw, &b) == nil {
			if b.Width <= 0 {
				b.Width = 160
			}
			if b.Height <= 0 {
				b.Height = 96
			}
			boxes = append(boxes, rectBox{x: b.X, y: b.Y, w: b.Width, h: b.Height})
		}
	}

	const (
		startX = 80.0
		startY = 80.0
		gap    = 32.0
		margin = 16.0
		cols   = 4
	)

	stepX := math.Ceil((width+gap)/16.0) * 16.0
	stepY := math.Ceil((height+gap)/16.0) * 16.0

	overlapsAny := func(cx, cy float64) bool {
		cand := rectBox{x: cx, y: cy, w: width, h: height}
		for _, b := range boxes {
			if rectsOverlapWithMargin(cand, b, margin) {
				return true
			}
		}
		return false
	}

	if hasX {
		cx := *optX
		for row := 0; row < 200; row++ {
			cy := startY + float64(row)*stepY
			if !overlapsAny(cx, cy) {
				return cx, cy
			}
		}
		return cx, startY
	}
	if hasY {
		cy := *optY
		for col := 0; col < 200; col++ {
			cx := startX + float64(col)*stepX
			if !overlapsAny(cx, cy) {
				return cx, cy
			}
		}
		return startX, cy
	}

	for row := 0; row < 200; row++ {
		for col := 0; col < cols; col++ {
			cx := startX + float64(col)*stepX
			cy := startY + float64(row)*stepY
			if !overlapsAny(cx, cy) {
				return cx, cy
			}
		}
	}
	// Fallback below all existing elements
	maxBottom := startY
	for _, b := range boxes {
		if bottom := b.y + b.h + gap; bottom > maxBottom {
			maxBottom = bottom
		}
	}
	return startX, math.Ceil(maxBottom/16.0) * 16.0
}

func (s *Service) resolveWhiteboardRef(ctx context.Context, idOrPrefix string) (*model.Whiteboard, error) {
	trimmed := strings.TrimSpace(idOrPrefix)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "whiteboard id is required"}
	}
	// Fast O(1) exact ID match
	exact, err := s.store.GetWhiteboard(ctx, trimmed)
	if err != nil {
		return nil, err
	}
	if exact != nil {
		return exact, nil
	}

	// Prefix match over lightweight summaries (avoids reading scene_json of all whiteboards)
	summaries, err := s.store.ListWhiteboardSummaries(ctx, true, true)
	if err != nil {
		return nil, err
	}
	lower := strings.ToLower(trimmed)
	var activeMatches []string
	var deletedMatches []string
	for _, wb := range summaries {
		if strings.HasPrefix(strings.ToLower(wb.ID), lower) {
			if wb.DeletedAt == nil {
				activeMatches = append(activeMatches, wb.ID)
			} else {
				deletedMatches = append(deletedMatches, wb.ID)
			}
		}
	}
	matches := activeMatches
	if len(matches) == 0 {
		matches = deletedMatches
	}
	if len(matches) == 1 {
		wb, err := s.store.GetWhiteboard(ctx, matches[0])
		if err != nil {
			return nil, err
		}
		if wb == nil {
			return nil, fmt.Errorf("%w: whiteboard %q", ErrNotFound, idOrPrefix)
		}
		return wb, nil
	}
	if len(matches) > 1 {
		sample := matches
		if len(sample) > 5 {
			sample = sample[:5]
		}
		return nil, fmt.Errorf("%w: whiteboard prefix %q matched %d whiteboards (%s)", ErrAmbiguousID, idOrPrefix, len(matches), strings.Join(sample, ", "))
	}

	// Case-insensitive title match (prefer active whiteboards first, then deleted whiteboards).
	var activeTitleMatches []string
	var deletedTitleMatches []string
	for _, wb := range summaries {
		if strings.EqualFold(strings.TrimSpace(wb.Title), trimmed) {
			if wb.DeletedAt == nil {
				activeTitleMatches = append(activeTitleMatches, wb.ID)
			} else {
				deletedTitleMatches = append(deletedTitleMatches, wb.ID)
			}
		}
	}
	titleMatches := activeTitleMatches
	if len(titleMatches) == 0 {
		titleMatches = deletedTitleMatches
	}
	if len(titleMatches) == 1 {
		wb, err := s.store.GetWhiteboard(ctx, titleMatches[0])
		if err != nil {
			return nil, err
		}
		if wb == nil {
			return nil, fmt.Errorf("%w: whiteboard %q", ErrNotFound, idOrPrefix)
		}
		return wb, nil
	}
	if len(titleMatches) > 1 {
		sample := titleMatches
		if len(sample) > 5 {
			sample = sample[:5]
		}
		return nil, fmt.Errorf("%w: whiteboard title %q matched %d whiteboards (%s)", ErrAmbiguousID, idOrPrefix, len(titleMatches), strings.Join(sample, ", "))
	}
	return nil, fmt.Errorf("%w: whiteboard %q", ErrNotFound, idOrPrefix)
}

func normalizeWhiteboardSceneJSON(raw json.RawMessage) (json.RawMessage, int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return json.RawMessage(model.DefaultWhiteboardSceneJSON), 0, nil
	}
	if len(trimmed) > MaxWhiteboardSceneBytes {
		return nil, 0, &BadRequestError{
			Code:    "scene_too_large",
			Message: fmt.Sprintf("scene_json exceeds %d byte limit", MaxWhiteboardSceneBytes),
		}
	}
	if trimmed[0] != '{' {
		return nil, 0, &BadRequestError{
			Code:    "invalid_scene_json",
			Message: "scene_json must be a JSON object",
		}
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, 0, &BadRequestError{
			Code:    "invalid_scene_json",
			Message: "invalid scene_json: " + err.Error(),
		}
	}
	if obj == nil {
		return json.RawMessage(model.DefaultWhiteboardSceneJSON), 0, nil
	}

	elemCount := 0
	if rawElems, ok := obj["elements"]; ok {
		et := bytes.TrimSpace(rawElems)
		if len(et) > 0 && string(et) != "null" {
			var elems []json.RawMessage
			if err := json.Unmarshal(et, &elems); err != nil {
				return nil, 0, &BadRequestError{
					Code:    "invalid_scene_json",
					Message: "scene_json.elements must be a JSON array",
				}
			}
			elemCount = len(elems)
		}
	}

	cp := make([]byte, len(trimmed))
	copy(cp, trimmed)
	return json.RawMessage(cp), elemCount, nil
}

func validateWhiteboardThumbnailSVG(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > MaxWhiteboardThumbnailBytes {
		return "", &BadRequestError{
			Code:    "thumbnail_too_large",
			Message: fmt.Sprintf("thumbnail_svg exceeds %d byte limit", MaxWhiteboardThumbnailBytes),
		}
	}
	if !svgOpenTagRe.MatchString(trimmed) || !svgCloseTagRe.MatchString(trimmed) {
		return "", &BadRequestError{
			Code:    "invalid_thumbnail_svg",
			Message: "thumbnail_svg must be a valid <svg> element",
		}
	}
	if svgForbiddenTagRe.MatchString(trimmed) {
		return "", &BadRequestError{
			Code:    "unsafe_thumbnail_svg",
			Message: "thumbnail_svg contains forbidden active element",
		}
	}
	if svgForbiddenSchemeRe.MatchString(trimmed) || svgForbiddenSchemeRe.MatchString(html.UnescapeString(trimmed)) {
		return "", &BadRequestError{
			Code:    "unsafe_thumbnail_svg",
			Message: "thumbnail_svg contains forbidden script URI scheme",
		}
	}
	if svgEventAttrRe.MatchString(trimmed) {
		return "", &BadRequestError{
			Code:    "unsafe_thumbnail_svg",
			Message: "thumbnail_svg contains forbidden inline event handler",
		}
	}
	return trimmed, nil
}

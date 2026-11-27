package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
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
	Title        string          `json:"title,omitempty"`
	FolderID     *string         `json:"folder_id,omitempty"`
	Folder       string          `json:"folder,omitempty"`
	SceneJSON    json.RawMessage `json:"scene_json,omitempty"`
	ThumbnailSVG string          `json:"thumbnail_svg,omitempty"`
	Pinned       model.FlexBool  `json:"pinned,omitempty"`
	IsEmbedded   model.FlexBool  `json:"is_embedded,omitempty"`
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
}

// ListWhiteboards returns lightweight whiteboard summaries (without scene_json),
// filtered by includeDeleted and includeEmbedded.
func (s *Service) ListWhiteboards(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.WhiteboardSummary, error) {
	items, err := s.store.ListWhiteboardSummaries(ctx, includeDeleted, includeEmbedded)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []model.WhiteboardSummary{}, nil
	}
	return items, nil
}

// GetWhiteboard fetches one full Whiteboard (including scene_json) by exact UUID or unique short prefix.
func (s *Service) GetWhiteboard(ctx context.Context, idOrPrefix string) (*model.Whiteboard, error) {
	return s.resolveWhiteboardRef(ctx, idOrPrefix)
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

	var folderID *string
	folderRef := ""
	if in.FolderID != nil && strings.TrimSpace(*in.FolderID) != "" {
		folderRef = strings.TrimSpace(*in.FolderID)
	} else if strings.TrimSpace(in.Folder) != "" {
		folderRef = strings.TrimSpace(in.Folder)
	}
	if folderRef != "" {
		ws, err := s.loadWorkspace(ctx)
		if err != nil {
			return nil, err
		}
		f, err := ws.resolveFolderRef(folderRef, false)
		if err != nil {
			return nil, err
		}
		id := f.ID
		folderID = &id
	}

	nowMs := s.nowMs()
	wb := model.Whiteboard{
		ID:           model.NewUUIDv7(),
		FolderID:     folderID,
		Title:        strings.TrimSpace(in.Title),
		SceneJSON:    sceneJSON,
		ThumbnailSVG: thumbSVG,
		Pinned:       bool(in.Pinned),
		IsEmbedded:   bool(in.IsEmbedded),
		ElementCount: elemCount,
		CreatedAt:    nowMs,
		UpdatedAt:    nowMs,
		DeletedAt:    nil,
	}

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, wb)
	})
	if err != nil {
		return nil, err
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
	if in.SceneJSON != nil {
		sceneJSON, elemCount, err := normalizeWhiteboardSceneJSON(*in.SceneJSON)
		if err != nil {
			return nil, err
		}
		updated.SceneJSON = sceneJSON
		updated.ElementCount = elemCount
	}
	if in.ThumbnailSVG != nil {
		thumbSVG, err := validateWhiteboardThumbnailSVG(*in.ThumbnailSVG)
		if err != nil {
			return nil, err
		}
		updated.ThumbnailSVG = thumbSVG
	}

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
			ws, err := s.loadWorkspace(ctx)
			if err != nil {
				return nil, err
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
	if updated.FolderID != nil {
		ws, err := s.loadWorkspace(ctx)
		if err != nil {
			return nil, err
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

	s.publish("whiteboard", updated.ID, "upsert")
	return &updated, nil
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
	var matches []string
	for _, wb := range summaries {
		if strings.HasPrefix(strings.ToLower(wb.ID), lower) {
			matches = append(matches, wb.ID)
		}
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

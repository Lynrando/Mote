package noteops

import (
	"context"
	"fmt"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
)

// VisibilityFilter controls whether hidden items (those with hidden_at set or
// inheriting hidden status from an ancestor folder or parent collection) are
// included in list, search, tag, and backlink queries.
type VisibilityFilter string

const (
	// VisibilityAll returns both visible and hidden active items (default for CLI, MCP, and API).
	VisibilityAll VisibilityFilter = "all"
	// VisibilityExcludeHidden excludes all effectively-hidden items (used by desktop foreground views & Cmd+K).
	VisibilityExcludeHidden VisibilityFilter = "exclude"
	// VisibilityOnlyHidden returns only effectively-hidden items (used by the desktop Hidden view & --hidden).
	VisibilityOnlyHidden VisibilityFilter = "only"
)

// ParseVisibilityFilter parses a query/parameter string ("", "all", "only", "exclude") into VisibilityFilter.
func ParseVisibilityFilter(raw string) (VisibilityFilter, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return VisibilityAll, nil
	case "only":
		return VisibilityOnlyHidden, nil
	case "exclude":
		return VisibilityExcludeHidden, nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_hidden_filter",
			Message: fmt.Sprintf("invalid hidden filter %q (expected all, only, or exclude)", raw),
		}
	}
}

// Matches reports whether an item with the given effectiveHidden status satisfies the filter.
func (v VisibilityFilter) Matches(effectiveHidden bool) bool {
	switch v {
	case VisibilityExcludeHidden:
		return !effectiveHidden
	case VisibilityOnlyHidden:
		return effectiveHidden
	default:
		return true
	}
}

// computeEffectiveHidden precomputes effective-hidden sets for all folders and
// collections (databases) in the workspace snapshot.
//
// Inheritance rules:
//   - A folder is effectively hidden if it has hidden_at != nil OR any active ancestor folder has hidden_at != nil.
//   - A collection (database) is effectively hidden if it has hidden_at != nil OR its active folder is effectively hidden.
//   - A note is effectively hidden if it has hidden_at != nil OR its parent collection or active folder is effectively hidden.
//   - A whiteboard is effectively hidden if it has hidden_at != nil OR its active folder is effectively hidden.
func (ws *workspaceSnapshot) computeEffectiveHidden() {
	ws.effectiveHiddenFolders = make(map[string]bool, len(ws.folders))
	var resolveFolder func(id string, guard int) bool
	resolveFolder = func(id string, guard int) bool {
		if v, done := ws.effectiveHiddenFolders[id]; done {
			return v
		}
		f, ok := ws.folderByID[id]
		if !ok || guard > 64 {
			return false
		}
		if f.HiddenAt != nil {
			ws.effectiveHiddenFolders[id] = true
			return true
		}
		if effParent := ws.effectiveParent(id); effParent != nil {
			hidden := resolveFolder(*effParent, guard+1)
			ws.effectiveHiddenFolders[id] = hidden
			return hidden
		}
		ws.effectiveHiddenFolders[id] = false
		return false
	}
	for _, f := range ws.folders {
		resolveFolder(f.ID, 0)
	}

	ws.effectiveHiddenDBs = make(map[string]bool, len(ws.databases))
	for _, d := range ws.databases {
		hidden := d.HiddenAt != nil
		if !hidden {
			if eff := ws.resolveNoteFolder(d.FolderID); eff != nil {
				hidden = ws.effectiveHiddenFolders[*eff]
			}
		}
		ws.effectiveHiddenDBs[d.ID] = hidden
	}
}

func (ws *workspaceSnapshot) isFolderEffectiveHidden(folderID string) bool {
	if ws == nil || folderID == "" {
		return false
	}
	return ws.effectiveHiddenFolders[folderID]
}

func (ws *workspaceSnapshot) isDatabaseEffectiveHidden(dbID string) bool {
	if ws == nil || dbID == "" {
		return false
	}
	return ws.effectiveHiddenDBs[dbID]
}

func (ws *workspaceSnapshot) isNoteEffectiveHidden(n model.Note) bool {
	if n.HiddenAt != nil {
		return true
	}
	if ws == nil {
		return false
	}
	if n.DatabaseID != nil && *n.DatabaseID != "" {
		return ws.effectiveHiddenDBs[*n.DatabaseID]
	}
	if eff := ws.resolveNoteFolder(n.FolderID); eff != nil {
		return ws.effectiveHiddenFolders[*eff]
	}
	return false
}

func (ws *workspaceSnapshot) isWhiteboardEffectiveHidden(hiddenAt *int64, folderID *string) bool {
	if hiddenAt != nil {
		return true
	}
	if ws == nil {
		return false
	}
	if eff := ws.resolveNoteFolder(folderID); eff != nil {
		return ws.effectiveHiddenFolders[*eff]
	}
	return false
}

func (ws *workspaceSnapshot) hydrateWhiteboardVisibility(wb *model.Whiteboard) {
	if wb == nil {
		return
	}
	wb.Hidden = wb.HiddenAt != nil
	wb.EffectiveHidden = ws.isWhiteboardEffectiveHidden(wb.HiddenAt, wb.FolderID)
}

func (ws *workspaceSnapshot) hydrateWhiteboardSummaryVisibility(s *model.WhiteboardSummary) {
	if s == nil {
		return
	}
	s.Hidden = s.HiddenAt != nil
	s.EffectiveHidden = ws.isWhiteboardEffectiveHidden(s.HiddenAt, s.FolderID)
}

// GetFolder resolves a single folder by UUID, path, prefix, or unique name and returns its FolderInfo.
func (s *Service) GetFolder(ctx context.Context, idOrRef string) (*FolderInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	f, err := ws.resolveFolderRef(idOrRef, true)
	if err != nil {
		return nil, err
	}
	for _, info := range ws.buildFolderInfosWithVisibility(true, VisibilityAll) {
		if info.ID == f.ID {
			cp := info
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("%w: folder %q", ErrNotFound, idOrRef)
}

// SetNoteHidden hides or unhides a single note (without altering folder/collection placement, tags, or links)
// and broadcasts an SSE note upsert event.
func (s *Service) SetNoteHidden(ctx context.Context, idOrPrefix string, hidden bool) (*NoteDetail, error) {
	v := model.FlexBool(hidden)
	return s.UpdateNote(ctx, idOrPrefix, UpdateNoteInput{Hidden: &v})
}

// SetFolderHidden hides or unhides a single folder (descendants inherit effective_hidden automatically)
// and broadcasts an SSE folder upsert event.
func (s *Service) SetFolderHidden(ctx context.Context, idOrRef string, hidden bool) (*FolderInfo, error) {
	v := model.FlexBool(hidden)
	return s.UpdateFolder(ctx, idOrRef, UpdateFolderInput{Hidden: &v})
}

// SetWhiteboardHidden hides or unhides a single whiteboard and broadcasts an SSE whiteboard upsert event.
func (s *Service) SetWhiteboardHidden(ctx context.Context, idOrPrefix string, hidden bool) (*model.Whiteboard, error) {
	v := model.FlexBool(hidden)
	return s.UpdateWhiteboard(ctx, idOrPrefix, UpdateWhiteboardInput{Hidden: &v})
}

// SetCollectionHidden hides or unhides a single collection (its records inherit effective_hidden automatically)
// and broadcasts an SSE database upsert event.
func (s *Service) SetCollectionHidden(ctx context.Context, ref string, hidden bool) (*CollectionDetail, error) {
	v := model.FlexBool(hidden)
	return s.UpdateCollection(ctx, ref, UpdateDatabaseInput{Hidden: &v})
}

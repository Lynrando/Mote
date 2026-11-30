package state

import (
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// DocKind distinguishes unified workspace documents without segregating them
// into separate navigation silos.
type DocKind string

const (
	DocKindNote       DocKind = "note"
	DocKindWhiteboard DocKind = "whiteboard"
	DocKindCollection DocKind = "collection"
	DocKindFolder     DocKind = "folder"
)

// DocItem is the unified projection of an active (or soft-deleted) workspace
// document — either a normal Markdown/Tiptap note or a standalone whiteboard.
type DocItem struct {
	Kind            DocKind  `json:"kind"`
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	FolderID        *string  `json:"folder_id,omitempty"`
	FolderPath      string   `json:"folder_path,omitempty"`
	Excerpt         string   `json:"excerpt,omitempty"`
	CoverBlobHash   string   `json:"cover_blob_hash,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Pinned          bool     `json:"pinned"`
	ThumbnailSVG    string   `json:"thumbnail_svg,omitempty"`
	ElementCount    int      `json:"element_count,omitempty"`
	AttachedNoteIDs []string `json:"attached_note_ids,omitempty"`
	CreatedAt       int64    `json:"created_at"`
	UpdatedAt       int64    `json:"updated_at"`
	DeletedAt       *int64   `json:"deleted_at,omitempty"`
}

// DocFilterOptions specifies criteria for FilterUnifiedDocs.
type DocFilterOptions struct {
	FolderID      string  // Non-empty matches documents directly inside this folder (ignored when RootOnly is true).
	RootOnly      bool    // True matches only root-level documents (FolderID == nil or empty).
	FavoritesOnly bool    // True matches only pinned/favorited documents.
	Tag           string  // Non-empty matches documents containing this tag (case-insensitive).
	Query         string  // Non-empty matches case-insensitive substring in title/excerpt/folder/tags.
	Kind          DocKind // Optional filter for a specific DocKind (empty matches all kinds).
}

// FolderManualOrderKey returns the canonical ManualOrder identifier for a folder.
func FolderManualOrderKey(id string) string {
	return "folder:" + strings.TrimSpace(id)
}

// NoteManualOrderKey returns the canonical ManualOrder identifier for a note.
func NoteManualOrderKey(id string) string {
	return "note:" + strings.TrimSpace(id)
}

// WhiteboardManualOrderKey returns the canonical ManualOrder identifier for a whiteboard.
func WhiteboardManualOrderKey(id string) string {
	return "wb:" + strings.TrimSpace(id)
}

// ManualOrderKey returns the canonical UIPrefs.ManualOrder key for this document.
func (d DocItem) ManualOrderKey() string {
	if d.Kind == DocKindWhiteboard {
		return WhiteboardManualOrderKey(d.ID)
	}
	return NoteManualOrderKey(d.ID)
}

// DisplayTitle returns the non-empty human-facing title for this document.
func (d DocItem) DisplayTitle() string {
	if t := strings.TrimSpace(d.Title); t != "" {
		return t
	}
	if d.Kind == DocKindWhiteboard {
		return "Untitled"
	}
	if ex := strings.TrimSpace(d.Excerpt); ex != "" {
		for _, line := range strings.Split(strings.ReplaceAll(ex, "\r\n", "\n"), "\n") {
			if l := strings.TrimSpace(line); l != "" {
				return truncateUnifiedRunes(l, 48)
			}
		}
	}
	return "Untitled"
}

// NavTarget returns the workspace navigation destination for opening this document.
func (d DocItem) NavTarget() NavTarget {
	if d.Kind == DocKindWhiteboard {
		return NavTarget{Kind: NavWhiteboard, ID: d.ID}
	}
	return NavTarget{Kind: NavNote, ID: d.ID}
}

// BuildUnifiedDocs merges all active non-database notes and all active standalone
// (non-embedded) whiteboards from snap into a unified []DocItem slice.
func BuildUnifiedDocs(snap WorkspaceSnapshot) []DocItem {
	folderPaths := buildActiveFolderPathMap(snap.Folders)

	items := make([]DocItem, 0, len(snap.Notes)+len(snap.Whiteboards))
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		if n.DatabaseID != nil && strings.TrimSpace(*n.DatabaseID) != "" {
			continue
		}
		items = append(items, noteSummaryToDocItem(n, folderPaths))
	}
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt != nil || wb.IsEmbedded {
			continue
		}
		items = append(items, whiteboardSummaryToDocItem(wb, folderPaths))
	}
	return items
}

// BuildAllActiveNoteDocs returns all active (non-deleted) notes — including notes that belong
// to a Collection — so tag browse views always stay 1:1 with workspace tag counts.
func BuildAllActiveNoteDocs(snap WorkspaceSnapshot) []DocItem {
	folderPaths := buildActiveFolderPathMap(snap.Folders)
	items := make([]DocItem, 0, len(snap.Notes))
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		items = append(items, noteSummaryToDocItem(n, folderPaths))
	}
	return items
}

// BuildDeletedUnifiedDocs merges soft-deleted notes and soft-deleted whiteboards
// from snap into a unified slice for Trash presentation.
func BuildDeletedUnifiedDocs(snap WorkspaceSnapshot) []DocItem {
	folderPaths := buildActiveFolderPathMap(snap.Folders)

	items := make([]DocItem, 0, len(snap.DeletedNotes)+len(snap.DeletedWhiteboards))
	for _, n := range snap.DeletedNotes {
		items = append(items, noteSummaryToDocItem(n, folderPaths))
	}
	for _, wb := range snap.DeletedWhiteboards {
		items = append(items, whiteboardSummaryToDocItem(wb, folderPaths))
	}
	sort.SliceStable(items, func(i, j int) bool {
		var di, dj int64
		if items[i].DeletedAt != nil {
			di = *items[i].DeletedAt
		}
		if items[j].DeletedAt != nil {
			dj = *items[j].DeletedAt
		}
		if di != dj {
			return di > dj
		}
		if items[i].UpdatedAt != items[j].UpdatedAt {
			return items[i].UpdatedAt > items[j].UpdatedAt
		}
		return items[i].ID < items[j].ID
	})
	return items
}

// FilterUnifiedDocs filters items according to opts and returns a new slice without mutating items.
func FilterUnifiedDocs(items []DocItem, opts DocFilterOptions) []DocItem {
	wantFolder := strings.TrimSpace(opts.FolderID)
	wantTag := strings.ToLower(strings.TrimSpace(opts.Tag))
	wantQuery := strings.ToLower(strings.TrimSpace(opts.Query))

	out := make([]DocItem, 0, len(items))
	for _, item := range items {
		if opts.Kind != "" && item.Kind != opts.Kind {
			continue
		}
		if opts.RootOnly {
			if item.FolderID != nil && strings.TrimSpace(*item.FolderID) != "" {
				continue
			}
		} else if wantFolder != "" {
			if item.FolderID == nil || strings.TrimSpace(*item.FolderID) != wantFolder {
				continue
			}
		}
		if opts.FavoritesOnly && !item.Pinned {
			continue
		}
		if wantTag != "" {
			matched := false
			for _, tg := range item.Tags {
				if strings.EqualFold(strings.TrimSpace(tg), wantTag) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if wantQuery != "" && !docItemMatchesQuery(item, wantQuery) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// SortUnifiedDocs sorts items in-place using mode ("manual" | "updated" | "created" | "title").
// In "manual" mode, items present in manualOrder follow their explicit user order first,
// while remaining items fall back to pinned-first then updated descending.
// In all other modes, pinned items always precede unpinned items.
func SortUnifiedDocs(items []DocItem, mode string, manualOrder []string) {
	normMode := NormalizeHomeSortMode(mode)

	var orderIndex map[string]int
	if normMode == SortModeManual && len(manualOrder) > 0 {
		orderIndex = make(map[string]int, len(manualOrder))
		for idx, raw := range manualOrder {
			k := strings.TrimSpace(raw)
			if k == "" {
				continue
			}
			if _, exists := orderIndex[k]; !exists {
				orderIndex[k] = idx
			}
		}
	}

	lookupManualPos := func(d DocItem) (int, bool) {
		if len(orderIndex) == 0 {
			return 0, false
		}
		if pos, ok := orderIndex[d.ManualOrderKey()]; ok {
			return pos, true
		}
		if pos, ok := orderIndex[d.ID]; ok {
			return pos, true
		}
		return 0, false
	}

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if normMode == SortModeManual {
			posA, okA := lookupManualPos(a)
			posB, okB := lookupManualPos(b)
			if okA && okB && posA != posB {
				return posA < posB
			}
			if okA != okB {
				return okA
			}
			if a.Pinned != b.Pinned {
				return a.Pinned
			}
			if a.UpdatedAt != b.UpdatedAt {
				return a.UpdatedAt > b.UpdatedAt
			}
			if a.Kind != b.Kind {
				return a.Kind < b.Kind
			}
			return a.ID < b.ID
		}

		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		switch normMode {
		case SortModeCreated:
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt > b.CreatedAt
			}
			if a.UpdatedAt != b.UpdatedAt {
				return a.UpdatedAt > b.UpdatedAt
			}
		case SortModeTitle:
			ta := strings.ToLower(a.DisplayTitle())
			tb := strings.ToLower(b.DisplayTitle())
			if ta != tb {
				return ta < tb
			}
			if a.UpdatedAt != b.UpdatedAt {
				return a.UpdatedAt > b.UpdatedAt
			}
		default: // SortModeUpdated
			if a.UpdatedAt != b.UpdatedAt {
				return a.UpdatedAt > b.UpdatedAt
			}
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt > b.CreatedAt
			}
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.ID < b.ID
	})
}

// FolderItemCount returns the total number of direct active items inside folderID:
// child subfolders + active non-database notes + active standalone whiteboards.
// When folderID is empty, it counts root-level folders, notes, and standalone whiteboards.
func FolderItemCount(snap WorkspaceSnapshot, folderID string) int {
	fid := strings.TrimSpace(folderID)
	count := 0

	for _, f := range snap.Folders {
		if f.DeletedAt != nil {
			continue
		}
		if fid == "" {
			if f.ParentID == nil || strings.TrimSpace(*f.ParentID) == "" {
				count++
			}
		} else if f.ParentID != nil && strings.TrimSpace(*f.ParentID) == fid {
			count++
		}
	}

	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		if n.DatabaseID != nil && strings.TrimSpace(*n.DatabaseID) != "" {
			continue
		}
		if fid == "" {
			if n.FolderID == nil || strings.TrimSpace(*n.FolderID) == "" {
				count++
			}
		} else if n.FolderID != nil && strings.TrimSpace(*n.FolderID) == fid {
			count++
		}
	}

	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt != nil || wb.IsEmbedded {
			continue
		}
		if fid == "" {
			if wb.FolderID == nil || strings.TrimSpace(*wb.FolderID) == "" {
				count++
			}
		} else if wb.FolderID != nil && strings.TrimSpace(*wb.FolderID) == fid {
			count++
		}
	}

	for _, db := range snap.Databases {
		if db.DeletedAt != nil {
			continue
		}
		if (db.ID == model.DefaultDatabaseID || db.ID == model.SysDefaultDatabaseID) && strings.TrimSpace(db.Name) == "" {
			continue
		}
		if fid == "" {
			if db.FolderID == nil || strings.TrimSpace(*db.FolderID) == "" {
				count++
			}
		} else if db.FolderID != nil && strings.TrimSpace(*db.FolderID) == fid {
			count++
		}
	}

	return count
}

// ResolveRecentDocs resolves RecentNoteIDs against both active notes (including database notes)
// and active standalone whiteboards, preserving recency order and skipping missing/deleted items.
func ResolveRecentDocs(snap WorkspaceSnapshot, recentIDs []string) []DocItem {
	if len(recentIDs) == 0 {
		return nil
	}
	folderPaths := buildActiveFolderPathMap(snap.Folders)

	noteByID := make(map[string]noteops.NoteSummary, len(snap.Notes))
	for _, n := range snap.Notes {
		if n.DeletedAt == nil {
			noteByID[n.ID] = n
		}
	}
	wbByID := make(map[string]model.WhiteboardSummary, len(snap.Whiteboards))
	for _, wb := range snap.Whiteboards {
		if wb.DeletedAt == nil && !wb.IsEmbedded {
			wbByID[wb.ID] = wb
		}
	}

	out := make([]DocItem, 0, len(recentIDs))
	seen := make(map[string]struct{}, len(recentIDs))
	for _, raw := range recentIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if strings.HasPrefix(id, "wb:") {
			wbID := strings.TrimPrefix(id, "wb:")
			if wb, ok := wbByID[wbID]; ok {
				key := WhiteboardManualOrderKey(wb.ID)
				if _, dup := seen[key]; !dup {
					seen[key] = struct{}{}
					out = append(out, whiteboardSummaryToDocItem(wb, folderPaths))
				}
			}
			continue
		}
		if strings.HasPrefix(id, "note:") {
			noteID := strings.TrimPrefix(id, "note:")
			if n, ok := noteByID[noteID]; ok {
				key := NoteManualOrderKey(n.ID)
				if _, dup := seen[key]; !dup {
					seen[key] = struct{}{}
					out = append(out, noteSummaryToDocItem(n, folderPaths))
				}
			}
			continue
		}
		if n, ok := noteByID[id]; ok {
			key := NoteManualOrderKey(n.ID)
			if _, dup := seen[key]; !dup {
				seen[key] = struct{}{}
				out = append(out, noteSummaryToDocItem(n, folderPaths))
			}
			continue
		}
		if wb, ok := wbByID[id]; ok {
			key := WhiteboardManualOrderKey(wb.ID)
			if _, dup := seen[key]; !dup {
				seen[key] = struct{}{}
				out = append(out, whiteboardSummaryToDocItem(wb, folderPaths))
			}
		}
	}
	return out
}

func buildActiveFolderPathMap(folders []noteops.FolderInfo) map[string]string {
	m := make(map[string]string, len(folders))
	for _, f := range folders {
		if f.DeletedAt != nil {
			continue
		}
		p := strings.TrimSpace(f.Path)
		if p == "" {
			p = strings.TrimSpace(f.Name)
		}
		m[f.ID] = p
	}
	return m
}

func noteSummaryToDocItem(n noteops.NoteSummary, folderPaths map[string]string) DocItem {
	var fid *string
	if n.FolderID != nil && strings.TrimSpace(*n.FolderID) != "" {
		cp := strings.TrimSpace(*n.FolderID)
		fid = &cp
	}
	fp := strings.TrimSpace(n.FolderPath)
	if fp == "" && fid != nil {
		fp = folderPaths[*fid]
	}
	var delAt *int64
	if n.DeletedAt != nil {
		cp := *n.DeletedAt
		delAt = &cp
	}
	var tags []string
	if len(n.Tags) > 0 {
		tags = append([]string(nil), n.Tags...)
	}
	return DocItem{
		Kind:          DocKindNote,
		ID:            n.ID,
		Title:         n.Title,
		FolderID:      fid,
		FolderPath:    fp,
		Excerpt:       n.Excerpt,
		CoverBlobHash: n.CoverBlobHash,
		Tags:          tags,
		Pinned:        n.Pinned,
		CreatedAt:     n.CreatedAt,
		UpdatedAt:     n.UpdatedAt,
		DeletedAt:     delAt,
	}
}

func whiteboardSummaryToDocItem(wb model.WhiteboardSummary, folderPaths map[string]string) DocItem {
	var fid *string
	fp := ""
	if wb.FolderID != nil && strings.TrimSpace(*wb.FolderID) != "" {
		cp := strings.TrimSpace(*wb.FolderID)
		fid = &cp
		fp = folderPaths[cp]
	}
	var delAt *int64
	if wb.DeletedAt != nil {
		cp := *wb.DeletedAt
		delAt = &cp
	}
	var attached []string
	if len(wb.AttachedNoteIDs) > 0 {
		attached = append([]string(nil), wb.AttachedNoteIDs...)
	}
	return DocItem{
		Kind:            DocKindWhiteboard,
		ID:              wb.ID,
		Title:           wb.Title,
		FolderID:        fid,
		FolderPath:      fp,
		Pinned:          wb.Pinned,
		ThumbnailSVG:    wb.ThumbnailSVG,
		ElementCount:    wb.ElementCount,
		AttachedNoteIDs: attached,
		CreatedAt:       wb.CreatedAt,
		UpdatedAt:       wb.UpdatedAt,
		DeletedAt:       delAt,
	}
}

func docItemMatchesQuery(item DocItem, lowerQuery string) bool {
	hay := strings.ToLower(
		item.Title + " " +
			item.DisplayTitle() + " " +
			item.Excerpt + " " +
			item.FolderPath + " " +
			strings.Join(item.Tags, " "),
	)
	if strings.Contains(hay, lowerQuery) {
		return true
	}
	if item.Kind == DocKindWhiteboard {
		switch lowerQuery {
		case "白板", "画板", "whiteboard", "board", "canvas":
			return true
		}
	}
	return false
}

func truncateUnifiedRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	rs := []rune(strings.TrimSpace(s))
	if len(rs) <= maxLen {
		return string(rs)
	}
	if maxLen <= 1 {
		return "…"
	}
	return string(rs[:maxLen-1]) + "…"
}

package shell

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type hiddenViewState struct {
	searchQuery string
	searchFocus bool
	kindFilter  string // "" (All) | "folder" | "note" | "whiteboard" | "collection"
	selectedIdx int

	folderID    string // currently browsed hidden folder inside RouteHidden ("" = Hidden root)
	openKind    string // "" | "note" | "whiteboard" | "collection"
	openID      string
	newMenuOpen bool
	newMenuRect ui.Rect
	scroll      ui.ScrollState
}

var (
	hiddenStateMu  sync.Mutex
	hiddenStateMap = make(map[*App]*hiddenViewState)
)

func (a *App) hiddenUI() *hiddenViewState {
	hiddenStateMu.Lock()
	defer hiddenStateMu.Unlock()
	st, ok := hiddenStateMap[a]
	if !ok {
		st = &hiddenViewState{}
		hiddenStateMap[a] = st
	}
	return st
}

func cleanupHiddenState(a *App) {
	hiddenStateMu.Lock()
	delete(hiddenStateMap, a)
	hiddenStateMu.Unlock()
}

// OpenHidden enters the dedicated Hidden Space view (RouteHidden) directly.
func (a *App) OpenHidden() {
	a.flushActiveWork()
	a.closeAllMenus()
	a.closeHistory()
	a.CloseCommentsDrawer()
	if a.searchOpen {
		a.searchOpen = false
	}

	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	hs.newMenuOpen = false
	hs.selectedIdx = -1
	hiddenStateMu.Unlock()

	a.route = RouteHidden
	a.st.Invalidate()
}

// CloseHidden flushes any open hidden document, resets transient hidden sub-navigation,
// and returns to the active foreground workspace route.
func (a *App) CloseHidden() {
	a.resetHiddenViewState()
	if a.route == RouteHidden {
		a.route = routeForTarget(a.st.History().Current())
		a.st.Invalidate()
	}
}

// resetHiddenViewState flushes any open hidden document/canvas and clears transient
// search, filter, and sub-navigation state when leaving RouteHidden.
func (a *App) resetHiddenViewState() {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	openKind := hs.openKind
	openID := hs.openID
	hs.searchQuery = ""
	hs.searchFocus = false
	hs.kindFilter = ""
	hs.selectedIdx = -1
	hs.folderID = ""
	hs.openKind = ""
	hs.openID = ""
	hs.newMenuOpen = false
	hiddenStateMu.Unlock()

	if openKind == "note" && openID != "" && a.activeNoteID == openID {
		a.flushActiveNote()
		a.mu.Lock()
		a.activeNoteID = ""
		a.activeNote = nil
		a.noteTitle = ""
		a.noteBacklinks = nil
		a.noteBacklinksID = ""
		a.mu.Unlock()
	}
	if openKind == "whiteboard" && openID != "" && a.wbID == openID && a.wbHandle != nil {
		_ = a.wbHandle.FlushSave()
		a.wbID = ""
		a.wbTitle = ""
	}
	if a.st != nil {
		a.st.Invalidate()
	}
}

// OnMainWindowHidden flushes pending work and exits RouteHidden back to the foreground route
// whenever the main window is hidden (Hide on Close) or minimized to tray.
func (a *App) OnMainWindowHidden() {
	a.FlushAll()
	a.resetHiddenViewState()
	if a.route == RouteHidden {
		a.route = routeForTarget(a.st.History().Current())
	}
}

// SetShowHiddenInSidebar persists the Apple Photos-style stealth sidebar toggle.
func (a *App) SetShowHiddenInSidebar(show bool) error {
	return a.UpdateDesktopSettings(config.DesktopSettingsPatch{
		ShowHiddenInSidebar: &show,
	})
}

// --- Hidden Sub-Navigation Helpers ---

func (a *App) isHiddenOpenNote() (string, bool) {
	if a.route != RouteHidden {
		return "", false
	}
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	kind, id := hs.openKind, hs.openID
	hiddenStateMu.Unlock()
	if kind == "note" && id != "" {
		return id, true
	}
	return "", false
}

func (a *App) isHiddenOpenWhiteboard() (string, bool) {
	if a.route != RouteHidden {
		return "", false
	}
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	kind, id := hs.openKind, hs.openID
	hiddenStateMu.Unlock()
	if kind == "whiteboard" && id != "" {
		return id, true
	}
	return "", false
}

func (a *App) openHiddenItem(kind, id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	a.flushActiveWork()
	a.closeAllMenus()
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	hs.openKind = kind
	hs.openID = id
	hs.newMenuOpen = false
	hiddenStateMu.Unlock()

	switch kind {
	case "note":
		a.ensureNoteLoaded(id, false)
	case "whiteboard":
		a.syncWhiteboardHeader(id)
	}
	a.st.Invalidate()
}

func (a *App) openHiddenFolder(folderID string) {
	a.flushActiveWork()
	a.closeAllMenus()
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	hs.openKind = ""
	hs.openID = ""
	hs.folderID = strings.TrimSpace(folderID)
	hs.searchQuery = ""
	hs.kindFilter = ""
	hs.selectedIdx = -1
	hs.newMenuOpen = false
	hiddenStateMu.Unlock()
	a.st.Invalidate()
}

func (a *App) stepBackInsideHidden() bool {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	openKind := hs.openKind
	folderID := hs.folderID
	if openKind != "" {
		hs.openKind = ""
		hs.openID = ""
		hiddenStateMu.Unlock()
		a.flushActiveWork()
		a.st.Invalidate()
		return true
	}
	if strings.TrimSpace(hs.searchQuery) != "" {
		hs.searchQuery = ""
		hs.selectedIdx = -1
		hiddenStateMu.Unlock()
		a.st.Invalidate()
		return true
	}
	if folderID != "" {
		parentID := ""
		if f, ok := a.st.FindHiddenFolder(folderID); ok && f.ParentID != nil {
			pid := strings.TrimSpace(*f.ParentID)
			if _, okParent := a.st.FindHiddenFolder(pid); okParent {
				parentID = pid
			}
		}
		hs.folderID = parentID
		hs.kindFilter = ""
		hs.selectedIdx = -1
		hiddenStateMu.Unlock()
		a.st.Invalidate()
		return true
	}
	hiddenStateMu.Unlock()
	return false
}

func (a *App) clearHiddenSearchIfActive() bool {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	active := hs.openKind == "" && strings.TrimSpace(hs.searchQuery) != ""
	if active {
		hs.searchQuery = ""
		hs.selectedIdx = -1
	}
	hiddenStateMu.Unlock()
	if active && a.st != nil {
		a.st.Invalidate()
	}
	return active
}

// --- Snap-Aware Lookup Helpers (Strict Foreground Isolation vs Unlocked Hidden) ---

func (a *App) findNoteForSnap(snap state.WorkspaceSnapshot, id string) (noteops.NoteSummary, bool) {
	if snap.IncludesHidden {
		return a.st.FindNoteAny(id)
	}
	return a.st.FindNote(id)
}

func (a *App) findFolderForSnap(snap state.WorkspaceSnapshot, id string) (noteops.FolderInfo, bool) {
	if snap.IncludesHidden {
		return a.st.FindFolderAny(id)
	}
	return a.st.FindFolder(id)
}

func (a *App) findWhiteboardForSnap(snap state.WorkspaceSnapshot, id string) (model.WhiteboardSummary, bool) {
	if snap.IncludesHidden {
		return a.st.FindWhiteboardAny(id)
	}
	return a.st.FindWhiteboard(id)
}

func (a *App) findDatabaseForSnap(snap state.WorkspaceSnapshot, id string) (model.Database, bool) {
	if snap.IncludesHidden {
		return a.st.FindDatabaseAny(id)
	}
	return a.st.FindDatabase(id)
}

// --- Anti-Leak Runtime Guards (Triggered on Local Hide, SSE, and Every Frame) ---

func (a *App) enforceHiddenGuards(snap state.WorkspaceSnapshot) {
	// 1. Immediately close any floating Pinned Note window whose note is now effectively hidden.
	if len(snap.HiddenNotes) > 0 {
		for _, sess := range a.snapshotPinnedSessions() {
			if sess == nil || sess.noteID == "" {
				continue
			}
			if _, isHidden := a.st.FindHiddenNote(sess.noteID); isHidden {
				a.UnpinNoteFromDesktop(sess.noteID)
			}
		}
	}

	// 2. If a foreground route is currently displaying an item that became hidden (locally or via CLI/MCP SSE),
	// immediately navigate away to a safe visible ancestor or Home and clear stale editor buffers.
	if a.route != RouteHidden && a.route != RouteSettings {
		cur := a.st.History().Current()
		var needsEscape bool
		var safeParentFolderID string

		switch cur.Kind {
		case state.NavNote:
			if hn, ok := a.st.FindHiddenNote(cur.ID); ok {
				needsEscape = true
				if hn.FolderID != nil {
					if _, visParent := a.st.FindFolder(strings.TrimSpace(*hn.FolderID)); visParent {
						safeParentFolderID = strings.TrimSpace(*hn.FolderID)
					}
				}
			}
		case state.NavFolder:
			if hf, ok := a.st.FindHiddenFolder(cur.ID); ok {
				needsEscape = true
				if hf.ParentID != nil {
					if _, visParent := a.st.FindFolder(strings.TrimSpace(*hf.ParentID)); visParent {
						safeParentFolderID = strings.TrimSpace(*hf.ParentID)
					}
				}
			}
		case state.NavWhiteboard:
			if hwb, ok := a.st.FindHiddenWhiteboard(cur.ID); ok {
				needsEscape = true
				if hwb.FolderID != nil {
					if _, visParent := a.st.FindFolder(strings.TrimSpace(*hwb.FolderID)); visParent {
						safeParentFolderID = strings.TrimSpace(*hwb.FolderID)
					}
				}
			}
		case state.NavDatabase:
			if hdb, ok := a.st.FindHiddenDatabase(cur.ID); ok {
				needsEscape = true
				if hdb.FolderID != nil {
					if _, visParent := a.st.FindFolder(strings.TrimSpace(*hdb.FolderID)); visParent {
						safeParentFolderID = strings.TrimSpace(*hdb.FolderID)
					}
				}
			}
		}

		if needsEscape {
			a.mu.Lock()
			if cur.Kind == state.NavNote && a.activeNoteID == cur.ID {
				a.activeNoteID = ""
				a.activeNote = nil
				a.noteTitle = ""
				a.noteBacklinks = nil
				a.noteBacklinksID = ""
			}
			a.mu.Unlock()
			if cur.Kind == state.NavWhiteboard && a.wbID == cur.ID {
				a.wbID = ""
				a.wbTitle = ""
			}
			if safeParentFolderID != "" {
				a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: safeParentFolderID})
			} else {
				a.NavigateTo(state.NavTarget{Kind: state.NavHome})
			}
		}
	}

	// 3. Inside RouteHidden, reconcile if the open item or folder was unhidden or deleted externally.
	if a.route == RouteHidden {
		hs := a.hiddenUI()
		hiddenStateMu.Lock()
		openKind := hs.openKind
		openID := hs.openID
		folderID := hs.folderID
		hiddenStateMu.Unlock()

		clearOpen := false
		switch openKind {
		case "note":
			if _, ok := a.st.FindHiddenNote(openID); !ok {
				clearOpen = true
			}
		case "whiteboard":
			if _, ok := a.st.FindHiddenWhiteboard(openID); !ok {
				clearOpen = true
			}
		case "collection":
			if _, ok := a.st.FindHiddenDatabase(openID); !ok {
				clearOpen = true
			}
		}
		clearFolder := folderID != ""
		if clearFolder {
			if _, ok := a.st.FindHiddenFolder(folderID); ok {
				clearFolder = false
			}
		}
		if clearOpen || clearFolder {
			hiddenStateMu.Lock()
			if clearOpen {
				hs.openKind = ""
				hs.openID = ""
			}
			if clearFolder {
				hs.folderID = ""
			}
			hiddenStateMu.Unlock()
		}
	}
}

func (a *App) stripHiddenFromRecentNotes(ids ...string) {
	if a.st == nil || len(ids) == 0 {
		return
	}
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		if clean := strings.TrimSpace(id); clean != "" {
			drop[clean] = true
		}
	}
	if len(drop) == 0 {
		return
	}
	prefs := a.st.Prefs()
	hasHit := false
	for _, rid := range prefs.RecentNoteIDs {
		if drop[rid] {
			hasHit = true
			break
		}
	}
	if !hasHit {
		return
	}
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		filtered := make([]string, 0, len(p.RecentNoteIDs))
		for _, rid := range p.RecentNoteIDs {
			if !drop[rid] {
				filtered = append(filtered, rid)
			}
		}
		p.RecentNoteIDs = filtered
	})
}

// --- One-Step Hide / Unhide Actions with ToastUndo (No Confirmation Modal) ---

// HideNote hides noteID immediately (1-step + ToastUndo), closes any pinned floating window,
// and navigates safely away if currently viewing it in foreground.
func (a *App) HideNote(noteID string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(noteID)
	if ops == nil || id == "" {
		return
	}
	title := "Untitled"
	if sum, ok := a.st.FindNoteAny(id); ok {
		title = noteDisplayTitle(sum.Title, sum.Excerpt)
	}
	if a.activeNoteID == id {
		a.flushActiveNote()
	}
	if _, err := ops.SetNoteHidden(context.Background(), id, true); err != nil {
		a.ToastError("Failed to hide note", err.Error())
		return
	}
	a.UnpinNoteFromDesktop(id)
	a.stripHiddenFromRecentNotes(id)
	_ = a.st.Refresh(context.Background())
	a.enforceHiddenGuards(a.st.Snapshot())
	a.ToastUndo(fmt.Sprintf("Hidden %q", title), func() { a.UnhideNote(id) })
}

// UnhideNote restores noteID to its original foreground location with ToastUndo.
func (a *App) UnhideNote(noteID string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(noteID)
	if ops == nil || id == "" {
		return
	}
	title := "Untitled"
	if sum, ok := a.st.FindNoteAny(id); ok {
		title = noteDisplayTitle(sum.Title, sum.Excerpt)
	}
	if _, err := ops.SetNoteHidden(context.Background(), id, false); err != nil {
		a.ToastError("Failed to unhide note", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.enforceHiddenGuards(a.st.Snapshot())
	a.ToastUndo(fmt.Sprintf("Unhidden %q", title), func() { a.HideNote(id) })
}

// HideFolder hides folderID (and automatically hides its entire subtree via inheritance) with ToastUndo.
func (a *App) HideFolder(folderID string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(folderID)
	if ops == nil || id == "" {
		return
	}
	name := "Folder"
	if f, ok := a.st.FindFolderAny(id); ok && strings.TrimSpace(f.Name) != "" {
		name = f.Name
	}
	a.flushActiveWork()
	if _, err := ops.SetFolderHidden(context.Background(), id, true); err != nil {
		a.ToastError("Failed to hide folder", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	snap := a.st.Snapshot()
	// Strip any newly hidden subtree notes/boards/collections from recents.
	var dropIDs []string
	for _, n := range snap.HiddenNotes {
		dropIDs = append(dropIDs, n.ID)
	}
	for _, wb := range snap.HiddenWhiteboards {
		dropIDs = append(dropIDs, wb.ID)
	}
	for _, db := range snap.HiddenDatabases {
		dropIDs = append(dropIDs, "col:"+db.ID)
	}
	a.stripHiddenFromRecentNotes(dropIDs...)
	a.enforceHiddenGuards(snap)
	a.ToastUndo(fmt.Sprintf("Hidden %q", name), func() { a.UnhideFolder(id) })
}

// UnhideFolder unhides folderID and restores its subtree (preserving individually hidden children) with ToastUndo.
func (a *App) UnhideFolder(folderID string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(folderID)
	if ops == nil || id == "" {
		return
	}
	name := "Folder"
	if f, ok := a.st.FindFolderAny(id); ok && strings.TrimSpace(f.Name) != "" {
		name = f.Name
	}
	if _, err := ops.SetFolderHidden(context.Background(), id, false); err != nil {
		a.ToastError("Failed to unhide folder", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.enforceHiddenGuards(a.st.Snapshot())
	a.ToastUndo(fmt.Sprintf("Unhidden %q", name), func() { a.HideFolder(id) })
}

// HideWhiteboard hides wbID immediately with ToastUndo.
func (a *App) HideWhiteboard(wbID string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(wbID)
	if ops == nil || id == "" {
		return
	}
	title := "Untitled"
	if wb, ok := a.st.FindWhiteboardAny(id); ok {
		title = whiteboardDisplayTitle(wb.Title)
	}
	if a.wbID == id && a.wbHandle != nil {
		_ = a.wbHandle.FlushSave()
	}
	if _, err := ops.SetWhiteboardHidden(context.Background(), id, true); err != nil {
		a.ToastError("Failed to hide canvas", err.Error())
		return
	}
	a.stripHiddenFromRecentNotes(id)
	_ = a.st.Refresh(context.Background())
	a.enforceHiddenGuards(a.st.Snapshot())
	a.ToastUndo(fmt.Sprintf("Hidden %q", title), func() { a.UnhideWhiteboard(id) })
}

// UnhideWhiteboard restores wbID to the foreground with ToastUndo.
func (a *App) UnhideWhiteboard(wbID string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(wbID)
	if ops == nil || id == "" {
		return
	}
	title := "Untitled"
	if wb, ok := a.st.FindWhiteboardAny(id); ok {
		title = whiteboardDisplayTitle(wb.Title)
	}
	if _, err := ops.SetWhiteboardHidden(context.Background(), id, false); err != nil {
		a.ToastError("Failed to unhide canvas", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.enforceHiddenGuards(a.st.Snapshot())
	a.ToastUndo(fmt.Sprintf("Unhidden %q", title), func() { a.HideWhiteboard(id) })
}

// HideCollection hides Collection dbID (and its records via inheritance) with ToastUndo.
func (a *App) HideCollection(dbID string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(dbID)
	if ops == nil || id == "" {
		return
	}
	name := "Collection"
	if db, ok := a.st.FindDatabaseAny(id); ok {
		name = collectionDisplayTitle(db)
	}
	a.flushActiveWork()
	if _, err := ops.SetCollectionHidden(context.Background(), id, true); err != nil {
		a.ToastError("Failed to hide collection", err.Error())
		return
	}
	a.stripHiddenFromRecentNotes("col:" + id)
	_ = a.st.Refresh(context.Background())
	a.enforceHiddenGuards(a.st.Snapshot())
	a.ToastUndo(fmt.Sprintf("Hidden %q", name), func() { a.UnhideCollection(id) })
}

// UnhideCollection restores Collection dbID to the foreground with ToastUndo.
func (a *App) UnhideCollection(dbID string) {
	ops := a.st.NoteOps()
	id := strings.TrimSpace(dbID)
	if ops == nil || id == "" {
		return
	}
	name := "Collection"
	if db, ok := a.st.FindDatabaseAny(id); ok {
		name = collectionDisplayTitle(db)
	}
	if _, err := ops.SetCollectionHidden(context.Background(), id, false); err != nil {
		a.ToastError("Failed to unhide collection", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.enforceHiddenGuards(a.st.Snapshot())
	a.ToastUndo(fmt.Sprintf("Unhidden %q", name), func() { a.HideCollection(id) })
}

func (a *App) batchHideHomeItems(selected []homeGalleryItem) {
	ops := a.st.NoteOps()
	if ops == nil || len(selected) == 0 {
		return
	}
	ctx := context.Background()
	var noteIDs, folderIDs, wbIDs, colIDs []string
	for _, it := range selected {
		switch it.Kind {
		case homeItemFolder:
			if it.Folder != nil {
				if _, err := ops.SetFolderHidden(ctx, it.Folder.Info.ID, true); err == nil {
					folderIDs = append(folderIDs, it.Folder.Info.ID)
				}
			}
		case homeItemCollection:
			if _, err := ops.SetCollectionHidden(ctx, it.Collection.ID, true); err == nil {
				colIDs = append(colIDs, it.Collection.ID)
			}
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				if _, err := ops.SetWhiteboardHidden(ctx, it.Doc.ID, true); err == nil {
					wbIDs = append(wbIDs, it.Doc.ID)
				}
			} else {
				if _, err := ops.SetNoteHidden(ctx, it.Doc.ID, true); err == nil {
					noteIDs = append(noteIDs, it.Doc.ID)
					a.UnpinNoteFromDesktop(it.Doc.ID)
				}
			}
		}
	}
	total := len(noteIDs) + len(folderIDs) + len(wbIDs) + len(colIDs)
	if total == 0 {
		return
	}
	a.homeState().exitBatchMode()
	_ = a.st.Refresh(ctx)
	a.enforceHiddenGuards(a.st.Snapshot())

	label := fmt.Sprintf("Hidden %d items", total)
	if total == 1 {
		label = "Hidden 1 item"
	}
	a.ToastUndo(label, func() {
		uCtx := context.Background()
		for _, id := range folderIDs {
			_, _ = ops.SetFolderHidden(uCtx, id, false)
		}
		for _, id := range colIDs {
			_, _ = ops.SetCollectionHidden(uCtx, id, false)
		}
		for _, id := range wbIDs {
			_, _ = ops.SetWhiteboardHidden(uCtx, id, false)
		}
		for _, id := range noteIDs {
			_, _ = ops.SetNoteHidden(uCtx, id, false)
		}
		_ = a.st.Refresh(uCtx)
	})
}

// --- RouteHidden Topbar ---

func (a *App) renderHiddenTopBar(c *ui.Context, _ state.WorkspaceSnapshot, prefs state.UIPrefs) {
	btnR := design.SurfaceRadiusControl()
	if theme.IsGlassSurface() {
		btnR = design.RadiusPill
	}
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	openKind := hs.openKind
	openID := hs.openID
	folderID := hs.folderID
	newOpen := hs.newMenuOpen
	hiddenStateMu.Unlock()

	ui.Row(c).Key("tb-hidden-left").AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		a.renderExpandSidebarSlot(c, prefs.SidebarCollapsed, 8)
		wrapGlassPill(c, "tb-hidden-crumb", 6, func() {
			design.GhostButton("tb-hidden-back").
				Size(design.ButtonXs).
				Height(24).
				Radius(btnR).
				Icon("arrow-left").
				Label("Back").
				Tooltip("Back (Esc)").
				OnClick(func() {
					if openKind != "" || folderID != "" {
						a.stepBackInsideHidden()
						return
					}
					a.CloseHidden()
				}).
				Render(c)
			renderCrumbSep(c)

			if openKind != "" || folderID != "" {
				design.GhostButton("tb-hidden-root-crumb").
					Size(design.ButtonXs).
					Height(24).
					Radius(btnR).
					Icon("eye-off").
					Label("Hidden").
					OnClick(func() { a.openHiddenFolder("") }).
					Render(c)
			} else {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Padding(0, 6, 0, 2).Children(func() {
					design.Icon(c, "eye-off", 13, design.ColorMutedForeground())
					ui.Text(c, "Hidden").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorForeground())
				})
			}

			if folderID != "" {
				if f, ok := a.st.FindHiddenFolder(folderID); ok {
					renderCrumbSep(c)
					if openKind != "" {
						design.GhostButton("tb-hidden-folder-crumb").
							Size(design.ButtonXs).
							Height(24).
							Radius(btnR).
							Label(f.Name).
							OnClick(func() { a.openHiddenFolder(folderID) }).
							Render(c)
					} else {
						ui.Text(c, f.Name).
							SingleLine().
							Padding(0, 6, 0, 2).
							Font(theme.UIFamily()).
							FontSize(12.5).
							FontWeight(600).
							TextColor(design.ColorForeground())
					}
				}
			}

			if openKind != "" && openID != "" {
				var docTitle string
				switch openKind {
				case "note":
					if n, ok := a.st.FindHiddenNote(openID); ok {
						docTitle = noteDisplayTitle(n.Title, n.Excerpt)
					}
				case "whiteboard":
					if wb, ok := a.st.FindHiddenWhiteboard(openID); ok {
						docTitle = whiteboardDisplayTitle(wb.Title)
					}
				case "collection":
					if db, ok := a.st.FindHiddenDatabase(openID); ok {
						docTitle = collectionDisplayTitle(db)
					}
				}
				if docTitle != "" {
					renderCrumbSep(c)
					ui.Text(c, docTitle).
						SingleLine().
						Padding(0, 6, 0, 2).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
				}
			}
		})
	})

	ui.Box(c).Key("tb-hidden-drag").Grow(1).FillHeight().DragWindow()

	hasUnhide := false
	var unhideLabel string
	var unhideAction func()
	switch {
	case openKind == "note" && openID != "":
		if n, ok := a.st.FindHiddenNote(openID); ok && n.Hidden {
			nid := openID
			hasUnhide = true
			unhideLabel = "Unhide"
			unhideAction = func() { a.UnhideNote(nid) }
		}
	case openKind == "whiteboard" && openID != "":
		if wb, ok := a.st.FindHiddenWhiteboard(openID); ok && wb.Hidden {
			wid := openID
			hasUnhide = true
			unhideLabel = "Unhide"
			unhideAction = func() { a.UnhideWhiteboard(wid) }
		}
	case openKind == "collection" && openID != "":
		if db, ok := a.st.FindHiddenDatabase(openID); ok && db.HiddenAt != nil {
			did := openID
			hasUnhide = true
			unhideLabel = "Unhide"
			unhideAction = func() { a.UnhideCollection(did) }
		}
	case openKind == "" && folderID != "":
		if f, ok := a.st.FindHiddenFolder(folderID); ok && f.Hidden {
			fid := folderID
			hasUnhide = true
			unhideLabel = "Unhide folder"
			unhideAction = func() { a.UnhideFolder(fid) }
		}
	}
	showNew := openKind == ""
	if !hasUnhide && !showNew {
		return
	}

	ui.Row(c).Key("tb-hidden-right").AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
		wrapGlassPill(c, "tb-hidden-actions", 5, func() {
			if hasUnhide {
				design.GhostButton("tb-hidden-unhide-item").
					Size(design.ButtonXs).
					Height(24).
					Radius(btnR).
					Icon("eye").
					Label(unhideLabel).
					OnClick(unhideAction).
					Render(c)
			}

			if hasUnhide && showNew {
				ui.Box(c).Width(0.5).Height(14).Margin(0, 2).Background(design.ColorCardBorder())
			}

			if showNew {
				var newBtn ui.Element
				newBtn = design.GhostButton("tb-hidden-new").
					Size(design.ButtonXs).
					Height(24).
					Radius(btnR).
					Icon("plus").
					Label("New").
					Selected(newOpen).
					OnClick(func() {
						hiddenStateMu.Lock()
						hs.newMenuOpen = !hs.newMenuOpen
						hs.newMenuRect = newBtn.Bounds()
						hiddenStateMu.Unlock()
						a.st.Invalidate()
					}).
					Render(c)
			}
		})
	})
}

// --- Main RouteHidden Renderer ---

func (a *App) renderHiddenView(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	openKind := hs.openKind
	openID := hs.openID
	folderID := hs.folderID
	newMenuOpen := hs.newMenuOpen
	newMenuRect := hs.newMenuRect
	hiddenStateMu.Unlock()

	if openKind != "" && openID != "" {
		hiddenSnap := snap.WithHiddenIncluded()
		switch openKind {
		case "note":
			a.renderNoteView(c, hiddenSnap, prefs, openID)
			a.renderRouteNoteCollectionSidePeek(c, hiddenSnap, prefs)
		case "whiteboard":
			a.renderWhiteboardView(c, hiddenSnap, openID)
		case "collection":
			a.renderCollectionView(c, hiddenSnap, prefs, openID)
		}
		return
	}

	a.renderHiddenBrowseView(c, snap, folderID)

	if newMenuOpen {
		a.renderHiddenNewMenu(c, folderID, newMenuRect)
	}
}

type hiddenListRow struct {
	kind       string // "folder" | "note" | "whiteboard" | "collection"
	id         string
	title      string
	subtitle   string
	directHide bool
	updatedAt  int64
}

func (a *App) buildHiddenRows(snap state.WorkspaceSnapshot, folderID, query string) []hiddenListRow {
	q := strings.ToLower(strings.TrimSpace(query))
	hiddenFolderByID := make(map[string]noteops.FolderInfo, len(snap.HiddenFolders))
	for _, f := range snap.HiddenFolders {
		hiddenFolderByID[f.ID] = f
	}

	var rows []hiddenListRow

	if q != "" {
		// Scoped Hidden search: searches ALL effectively-hidden folders, notes (incl. body via NoteOps), whiteboards, collections.
		seenNotes := make(map[string]bool)
		if ops := a.st.NoteOps(); ops != nil {
			if res, err := ops.SearchDetailedWithVisibility(context.Background(), query, 40, noteops.VisibilityOnlyHidden); err == nil && res != nil {
				for _, hit := range res.Results {
					seenNotes[hit.ID] = true
					sub := hit.FolderPath
					if hit.Snippet != "" {
						if sub != "" {
							sub += " · " + hit.Snippet
						} else {
							sub = hit.Snippet
						}
					}
					rows = append(rows, hiddenListRow{
						kind:       "note",
						id:         hit.ID,
						title:      noteDisplayTitle(hit.Title, hit.Excerpt),
						subtitle:   sub,
						directHide: hit.Hidden,
						updatedAt:  hit.UpdatedAt,
					})
				}
			}
		}
		for _, f := range snap.HiddenFolders {
			if strings.Contains(strings.ToLower(f.Name+" "+f.Path), q) {
				rows = append(rows, hiddenListRow{
					kind:       "folder",
					id:         f.ID,
					title:      f.Name,
					subtitle:   f.Path,
					directHide: f.Hidden,
					updatedAt:  f.UpdatedAt,
				})
			}
		}
		for _, n := range snap.HiddenNotes {
			if seenNotes[n.ID] {
				continue
			}
			hay := strings.ToLower(n.Title + " " + n.Excerpt + " " + n.FolderPath + " " + strings.Join(n.Tags, " "))
			if strings.Contains(hay, q) {
				rows = append(rows, hiddenListRow{
					kind:       "note",
					id:         n.ID,
					title:      noteDisplayTitle(n.Title, n.Excerpt),
					subtitle:   n.FolderPath,
					directHide: n.Hidden,
					updatedAt:  n.UpdatedAt,
				})
			}
		}
		for _, wb := range snap.HiddenWhiteboards {
			if wb.IsEmbedded {
				continue
			}
			if strings.Contains(strings.ToLower(whiteboardDisplayTitle(wb.Title)), q) {
				rows = append(rows, hiddenListRow{
					kind:       "whiteboard",
					id:         wb.ID,
					title:      whiteboardDisplayTitle(wb.Title),
					subtitle:   "Canvas",
					directHide: wb.Hidden,
					updatedAt:  wb.UpdatedAt,
				})
			}
		}
		for _, db := range snap.HiddenDatabases {
			if !isVisibleCollection(db) {
				continue
			}
			if strings.Contains(strings.ToLower(collectionDisplayTitle(db)+" "+db.Description), q) {
				rows = append(rows, hiddenListRow{
					kind:       "collection",
					id:         db.ID,
					title:      collectionDisplayTitle(db),
					subtitle:   "Collection",
					directHide: db.HiddenAt != nil,
					updatedAt:  db.UpdatedAt,
				})
			}
		}
		return rows
	}

	// Browse mode (either Hidden root or inside a specific hidden folder).
	if folderID == "" {
		// Top-level hidden folders: Hidden==true AND parent is not also hidden.
		for _, f := range snap.HiddenFolders {
			parentHidden := f.ParentID != nil && hiddenFolderByID[strings.TrimSpace(*f.ParentID)].ID != ""
			if !parentHidden {
				sub := f.Path
				if sub == "" || strings.EqualFold(strings.TrimSpace(sub), strings.TrimSpace(f.Name)) {
					if f.NoteCount == 1 {
						sub = "Folder · 1 note"
					} else if f.NoteCount > 1 {
						sub = fmt.Sprintf("Folder · %d notes", f.NoteCount)
					} else {
						sub = "Folder"
					}
				}
				rows = append(rows, hiddenListRow{
					kind:       "folder",
					id:         f.ID,
					title:      f.Name,
					subtitle:   sub,
					directHide: f.Hidden,
					updatedAt:  f.UpdatedAt,
				})
			}
		}
		// Top-level hidden collections: not inside a hidden folder.
		for _, db := range snap.HiddenDatabases {
			if !isVisibleCollection(db) {
				continue
			}
			inHiddenFolder := db.FolderID != nil && hiddenFolderByID[strings.TrimSpace(*db.FolderID)].ID != ""
			if !inHiddenFolder {
				rows = append(rows, hiddenListRow{
					kind:       "collection",
					id:         db.ID,
					title:      collectionDisplayTitle(db),
					subtitle:   "Collection",
					directHide: db.HiddenAt != nil,
					updatedAt:  db.UpdatedAt,
				})
			}
		}
		// Top-level hidden standalone whiteboards: not inside a hidden folder.
		for _, wb := range snap.HiddenWhiteboards {
			if wb.IsEmbedded {
				continue
			}
			inHiddenFolder := wb.FolderID != nil && hiddenFolderByID[strings.TrimSpace(*wb.FolderID)].ID != ""
			if !inHiddenFolder {
				rows = append(rows, hiddenListRow{
					kind:       "whiteboard",
					id:         wb.ID,
					title:      whiteboardDisplayTitle(wb.Title),
					subtitle:   "Canvas",
					directHide: wb.Hidden,
					updatedAt:  wb.UpdatedAt,
				})
			}
		}
		// Top-level hidden notes: not inside a hidden folder AND not inside a hidden collection.
		hiddenDBSet := make(map[string]bool, len(snap.HiddenDatabases))
		for _, db := range snap.HiddenDatabases {
			hiddenDBSet[db.ID] = true
		}
		for _, n := range snap.HiddenNotes {
			inHiddenFolder := n.FolderID != nil && hiddenFolderByID[strings.TrimSpace(*n.FolderID)].ID != ""
			inHiddenDB := n.DatabaseID != nil && hiddenDBSet[strings.TrimSpace(*n.DatabaseID)]
			if !inHiddenFolder && !inHiddenDB {
				sub := n.FolderPath
				if sub == "" && n.DatabaseName != "" {
					sub = n.DatabaseName
				}
				if sub == "" {
					sub = truncateRunes(strings.TrimSpace(n.Excerpt), 80)
				}
				if sub == "" {
					sub = "Note"
				}
				rows = append(rows, hiddenListRow{
					kind:       "note",
					id:         n.ID,
					title:      noteDisplayTitle(n.Title, n.Excerpt),
					subtitle:   sub,
					directHide: n.Hidden,
					updatedAt:  n.UpdatedAt,
				})
			}
		}
	} else {
		// Inside a hidden folder: show its direct children (folders, collections, whiteboards, notes).
		for _, f := range snap.HiddenFolders {
			if f.ParentID != nil && strings.TrimSpace(*f.ParentID) == folderID {
				sub := "Folder"
				if !f.Hidden {
					sub = "In hidden folder"
				}
				rows = append(rows, hiddenListRow{
					kind:       "folder",
					id:         f.ID,
					title:      f.Name,
					subtitle:   sub,
					directHide: f.Hidden,
					updatedAt:  f.UpdatedAt,
				})
			}
		}
		for _, db := range snap.HiddenDatabases {
			if !isVisibleCollection(db) {
				continue
			}
			if db.FolderID != nil && strings.TrimSpace(*db.FolderID) == folderID {
				rows = append(rows, hiddenListRow{
					kind:       "collection",
					id:         db.ID,
					title:      collectionDisplayTitle(db),
					subtitle:   "Collection",
					directHide: db.HiddenAt != nil,
					updatedAt:  db.UpdatedAt,
				})
			}
		}
		for _, wb := range snap.HiddenWhiteboards {
			if wb.IsEmbedded {
				continue
			}
			if wb.FolderID != nil && strings.TrimSpace(*wb.FolderID) == folderID {
				rows = append(rows, hiddenListRow{
					kind:       "whiteboard",
					id:         wb.ID,
					title:      whiteboardDisplayTitle(wb.Title),
					subtitle:   "Canvas",
					directHide: wb.Hidden,
					updatedAt:  wb.UpdatedAt,
				})
			}
		}
		for _, n := range snap.HiddenNotes {
			if n.DatabaseID == nil && n.FolderID != nil && strings.TrimSpace(*n.FolderID) == folderID {
				rows = append(rows, hiddenListRow{
					kind:       "note",
					id:         n.ID,
					title:      noteDisplayTitle(n.Title, n.Excerpt),
					subtitle:   strings.TrimSpace(n.Excerpt),
					directHide: n.Hidden,
					updatedAt:  n.UpdatedAt,
				})
			}
		}
	}

	kindOrder := map[string]int{"folder": 0, "collection": 1, "note": 2, "whiteboard": 3}
	sort.SliceStable(rows, func(i, j int) bool {
		if kindOrder[rows[i].kind] != kindOrder[rows[j].kind] {
			return kindOrder[rows[i].kind] < kindOrder[rows[j].kind]
		}
		if rows[i].updatedAt != rows[j].updatedAt {
			return rows[i].updatedAt > rows[j].updatedAt
		}
		return strings.ToLower(rows[i].title) < strings.ToLower(rows[j].title)
	})
	return rows
}

func hiddenKindTint(kind string, dark bool) (bg, fg ui.Color) {
	switch kind {
	case "folder":
		if dark {
			return design.Alpha(theme.Hex(0x60a5fa), 0.14), theme.Hex(0x93c5fd)
		}
		return design.Alpha(theme.Hex(0x2563eb), 0.09), theme.Hex(0x2563eb)
	case "collection":
		if dark {
			return design.Alpha(theme.Hex(0xc084fc), 0.14), theme.Hex(0xd8b4fe)
		}
		return design.Alpha(theme.Hex(0x7c3aed), 0.09), theme.Hex(0x7c3aed)
	case "whiteboard":
		if dark {
			return design.Alpha(theme.Hex(0xfbbf24), 0.14), theme.Hex(0xfcd34d)
		}
		return design.Alpha(theme.Hex(0xd97706), 0.10), theme.Hex(0xb45309)
	default: // note
		if dark {
			return design.Alpha(theme.Hex(0x94a3b8), 0.14), theme.Hex(0xcbd5e1)
		}
		return design.Alpha(theme.Hex(0x475569), 0.08), theme.Hex(0x475569)
	}
}

func (a *App) renderHiddenBrowseView(c *ui.Context, snap state.WorkspaceSnapshot, folderID string) {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	query := hs.searchQuery
	wantFocus := hs.searchFocus
	hs.searchFocus = false
	kindFilter := hs.kindFilter
	selectedIdx := hs.selectedIdx
	hiddenStateMu.Unlock()

	allRows := a.buildHiddenRows(snap, folderID, query)

	// Count entity kinds to decide whether to show the calm segmented type filter strip.
	kindCounts := map[string]int{}
	for _, r := range allRows {
		kindCounts[r.kind]++
	}
	if kindFilter != "" && kindCounts[kindFilter] == 0 {
		kindFilter = ""
		hiddenStateMu.Lock()
		hs.kindFilter = ""
		hiddenStateMu.Unlock()
	}

	rows := allRows
	if query == "" && kindFilter != "" {
		filtered := make([]hiddenListRow, 0, len(allRows))
		for _, r := range allRows {
			if r.kind == kindFilter {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}

	// Keyboard navigation (↑ / ↓ / Enter) inside Hidden browse view when not typing inside another surface.
	if len(rows) > 0 && !hs.newMenuOpen {
		if selectedIdx >= len(rows) {
			selectedIdx = len(rows) - 1
		}
		if c.Shortcut(0, ui.KeyDown) {
			if selectedIdx < len(rows)-1 {
				selectedIdx++
			} else {
				selectedIdx = 0
			}
			hiddenStateMu.Lock()
			hs.selectedIdx = selectedIdx
			hiddenStateMu.Unlock()
		} else if c.Shortcut(0, ui.KeyUp) {
			if selectedIdx > 0 {
				selectedIdx--
			} else {
				selectedIdx = len(rows) - 1
			}
			hiddenStateMu.Lock()
			hs.selectedIdx = selectedIdx
			hiddenStateMu.Unlock()
		} else if c.Shortcut(0, ui.KeyEnter) && !c.FocusTakesText() && selectedIdx >= 0 && selectedIdx < len(rows) {
			chosen := rows[selectedIdx]
			if chosen.kind == "folder" {
				a.openHiddenFolder(chosen.id)
			} else {
				a.openHiddenItem(chosen.kind, chosen.id)
			}
			return
		}
	}

	heading := "Hidden"
	if folderID != "" {
		if f, ok := a.st.FindHiddenFolder(folderID); ok && strings.TrimSpace(f.Name) != "" {
			heading = f.Name
		}
	}

	sc := ui.Scroll(c).Key("hidden-browse-scroll").TrackScroll(&hs.scroll).Fill()
	design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
	sc.Children(func() {
		ui.Column(c).Key("hidden-browse-outer").
			FillWidth().
			AlignItems(ui.Center).
			Padding(16, 32, 44, 32).
			Children(func() {
				ui.Column(c).Key("hidden-browse-inner").
					FillWidth().
					MaxWidth(840).
					Gap(14).
					Children(func() {
						// Top header row: Title + Scoped Hidden Search input (with inline clear)
						ui.Row(c).Key("hidden-header-row").
							FillWidth().
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Gap(16).
							Children(func() {
								ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
									iconName := "eye-off"
									if folderID != "" {
										iconName = "folder"
									}
									design.Icon(c, iconName, 20, design.ColorMutedForeground())
									ui.Text(c, heading).
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(22).
										FontWeight(700).
										FixedLineHeight(28).
										TextColor(design.ColorForeground())
									if len(rows) > 0 {
										ui.Text(c, fmt.Sprintf("%d", len(rows))).
											SingleLine().
											Padding(2, 8).
											Radius(design.RadiusPill).
											Background(design.ColorSurfaceSubtle()).
											Border(0.5, design.ColorCardBorder()).
											Font(theme.UIFamily()).
											FontSize(11).
											FontWeight(600).
											TextColor(design.ColorMutedForeground())
									}
								})

								// Inline scoped search bar (searches ONLY Hidden items) + clear button when non-empty
								ui.Row(c).Key("hidden-search-wrap").Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
									ui.Box(c).Key("hidden-search-box").Width(248).Shrink(0).Children(func() {
										qDraft := query
										searchR := design.SurfaceRadiusControl()
										if theme.IsGlassSurface() {
											searchR = design.RadiusPill
										}
										design.TextField(c, "hidden-search-input", &qDraft, "Search hidden items…",
											design.WithFieldSize(design.FieldSm),
											design.WithFieldRadius(searchR),
											design.WithLeadingIcon("search"),
											design.WithAutoFocus(wantFocus),
											design.WithOnChange(func(v string) {
												hiddenStateMu.Lock()
												hs.searchQuery = v
												hs.selectedIdx = -1
												hiddenStateMu.Unlock()
												a.st.Invalidate()
											}),
										)
									})
									if query != "" {
										design.GhostButton("hidden-search-clear").
											Size(design.ButtonXs).
											Height(26).
											Radius(design.RadiusPill).
											Icon("x").
											Tooltip("Clear search (Esc)").
											OnClick(func() { a.clearHiddenSearchIfActive() }).
											Render(c)
									}
								})
							})

						// Calm segmented filter pills when multiple entity types exist in the current view
						if query == "" && len(kindCounts) >= 2 {
							type filterTab struct {
								key   string
								label string
								count int
							}
							tabs := []filterTab{
								{key: "", label: "All", count: len(allRows)},
							}
							if n := kindCounts["folder"]; n > 0 {
								tabs = append(tabs, filterTab{key: "folder", label: "Folders", count: n})
							}
							if n := kindCounts["note"]; n > 0 {
								tabs = append(tabs, filterTab{key: "note", label: "Notes", count: n})
							}
							if n := kindCounts["whiteboard"]; n > 0 {
								tabs = append(tabs, filterTab{key: "whiteboard", label: "Canvases", count: n})
							}
							if n := kindCounts["collection"]; n > 0 {
								tabs = append(tabs, filterTab{key: "collection", label: "Collections", count: n})
							}

							ui.Row(c).Key("hidden-kind-filter-bar").
								FillWidth().
								Gap(4).
								AlignItems(ui.Center).
								Children(func() {
									for _, ft := range tabs {
										t := ft
										active := kindFilter == t.key
										btn := ui.ButtonBase(c.Key("hidden-filter-"+t.key)).
											Label(t.label).
											Height(28).
											Padding(0, 11).
											Radius(design.RadiusPill).
											Row().
											Center().
											Gap(5).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											Transition(design.WithMotion(c, design.TransitionColors())).
											OnClick(func() {
												hiddenStateMu.Lock()
												hs.kindFilter = t.key
												hs.selectedIdx = -1
												hiddenStateMu.Unlock()
												a.st.Invalidate()
											})
										fg := design.ColorMutedForeground()
										weight := 500
										if active {
											fg = design.ColorForeground()
										} else {
											btn.ZIndex(1)
											if btn.Hovered() {
												fg = design.ColorForeground()
												btn.Background(design.ColorWashHover())
											}
										}
										btn.Children(func() {
											if active {
												pill := ui.Box(c).Key("hidden-filter-active-pill").
													Absolute().Top(0).Right(0).Bottom(0).Left(0).
													ZIndex(-1).
													PassThrough().
													Radius(design.RadiusPill).
													Background(design.ColorSidebarActivePill()).
													Transition(design.WithMotion(c, design.TransitionMatchedIndicator("hidden-kind-filter")))
												if theme.IsGlassSurface() && !theme.Dark() {
													pill.Border(0.5, design.ColorCardBorder())
													design.ApplyShadows(pill, design.ShadowXs())
												}
											}
											ui.Text(c, t.label).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(12).
												FontWeight(weight).
												TextColor(fg)
											if t.key != "" {
												ui.Text(c, fmt.Sprintf("%d", t.count)).
													SingleLine().
													Font(theme.UIFamily()).
													FontSize(10.5).
													TextColor(design.Alpha(design.ColorMutedForeground(), 0.85))
											}
										})
									}
								})
						}

						if len(rows) == 0 {
							a.renderHiddenEmptyState(c, query != "", folderID)
							return
						}

						renderSettingsCardShell(c, "hidden-items-card", func() {
							for i, item := range rows {
								it := item
								if i > 0 {
									design.Separator(c)
								}
								a.renderHiddenItemRow(c, it, i == selectedIdx)
							}
						})
					})
			})
	})
}

func (a *App) renderHiddenEmptyState(c *ui.Context, isSearch bool, folderID string) {
	isSubfolder := folderID != ""
	title := "No hidden items"
	subtitle := "Hide any folder, note, canvas, or collection from its menu."
	iconName := "eye-off"
	if isSearch {
		title = "No matching hidden items"
		subtitle = "Try a different keyword or clear the search filter."
		iconName = "search"
	} else if isSubfolder {
		title = "This hidden folder is empty"
		subtitle = "Create a note or subfolder directly inside."
		iconName = "folder"
	}

	ui.Column(c).Key("hidden-empty-state").
		FillWidth().
		Padding(64, 24).
		Gap(12).
		AlignItems(ui.Center).
		Children(func() {
			ui.Row(c).Size(52, 52).Radius(26).Center().
				Background(design.ColorSurfaceSubtle()).
				Border(0.5, design.ColorCardBorder()).
				Children(func() {
					design.Icon(c, iconName, 20, design.ColorMutedForeground())
				})
			ui.Column(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(15.5).
					FontWeight(600).
					TextColor(design.ColorForeground())
				ui.Text(c, subtitle).
					Font(theme.UIFamily()).
					FontSize(12.5).
					TextColor(design.ColorMutedForeground())
			})
			ui.Row(c).Gap(8).Padding(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				if isSearch {
					design.OutlineButton("hidden-empty-clear-search").
						Size(design.ButtonSm).
						Label("Clear search").
						OnClick(func() { a.clearHiddenSearchIfActive() }).
						Render(c)
				} else {
					design.OutlineButton("hidden-empty-new-note").
						Size(design.ButtonSm).
						Icon("file-plus").
						Label("New Hidden Note").
						OnClick(func() { a.createHiddenNoteAndOpen(folderID) }).
						Render(c)
					design.GhostButton("hidden-empty-new-folder").
						Size(design.ButtonSm).
						Icon("folder-plus").
						Label("New Hidden Folder").
						OnClick(func() { a.createHiddenFolder(folderID) }).
						Render(c)
				}
			})
		})
}

func (a *App) renderHiddenItemRow(c *ui.Context, it hiddenListRow, selected bool) {
	iconName := "doc"
	switch it.kind {
	case "folder":
		iconName = "folder"
	case "whiteboard":
		iconName = "board"
	case "collection":
		iconName = "layers"
	}
	badgeBg, badgeFg := hiddenKindTint(it.kind, theme.Dark())

	row := ui.Row(c).Key("hidden-row-"+it.kind+"-"+it.id).
		FillWidth().
		MinHeight(56).
		Padding(10, 16).
		Gap(13).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionColors()))
	hovered := row.Hovered()
	if selected {
		row.Background(design.ColorWashActive())
	} else if hovered {
		row.Background(design.ColorWashHover())
	}

	unhideClicked := false
	row.Children(func() {
		// Tinted semantic 34×34 rounded-square icon badge
		ui.Row(c).Size(34, 34).Radius(9).Center().Shrink(0).
			Background(badgeBg).
			Children(func() {
				design.Icon(c, iconName, 16, badgeFg)
			})

		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, it.title).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(13.5).
				FontWeight(500).
				FixedLineHeight(18).
				TextColor(design.ColorForeground())
			if it.subtitle != "" {
				ui.Text(c, it.subtitle).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(11.5).
					FixedLineHeight(15).
					TextColor(design.ColorMutedForeground())
			}
		})

		// Calm right metadata & fixed-geometry action slot (0pt hover shift)
		ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			if it.updatedAt > 0 {
				if rel := formatRelativeTime(it.updatedAt); rel != "" {
					ui.Text(c, rel).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						TextColor(design.Alpha(design.ColorMutedForeground(), 0.78))
				}
			}

			if it.directHide {
				unhideBtn := ui.ButtonBase(c.Key("hidden-unhide-"+it.kind+"-"+it.id)).
					Label("Unhide").
					Height(26).
					Padding(0, 10).
					Radius(design.RadiusPill).
					Row().
					Center().
					Gap(5).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() {
						unhideClicked = true
						switch it.kind {
						case "folder":
							a.UnhideFolder(it.id)
						case "whiteboard":
							a.UnhideWhiteboard(it.id)
						case "collection":
							a.UnhideCollection(it.id)
						default:
							a.UnhideNote(it.id)
						}
					})
				btnHovered := unhideBtn.Hovered()
				fg := design.Alpha(design.ColorMutedForeground(), 0.85)
				if btnHovered {
					fg = design.ColorForeground()
					unhideBtn.Background(design.ColorSurfaceSubtle()).Border(0.5, design.ColorCardBorder())
				} else if hovered || selected {
					fg = design.ColorForeground()
					unhideBtn.Border(0.5, design.Alpha(design.ColorCardBorder(), 0.7))
				}
				unhideBtn.Children(func() {
					design.Icon(c, "eye", 12.5, fg)
					ui.Text(c, "Unhide").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(500).
						TextColor(fg)
				})
			} else {
				ui.Row(c).
					Height(22).
					Padding(0, 8).
					Radius(design.RadiusPill).
					Background(design.ColorSurfaceSubtle()).
					Border(0.5, design.ColorCardBorder()).
					Center().
					Children(func() {
						ui.Text(c, "Inherited").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(10.5).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
					})
			}

			// Fixed 14pt drill-in chevron slot for folders (0pt jitter)
			ui.Row(c).Size(14, 14).Center().Children(func() {
				if it.kind == "folder" {
					chevCol := design.Alpha(design.ColorMutedForeground(), 0.55)
					if hovered || selected {
						chevCol = design.ColorForeground()
					}
					design.Icon(c, "chevron-right", 13, chevCol)
				}
			})
		})
	})

	if row.Clicked() && !unhideClicked {
		if it.kind == "folder" {
			a.openHiddenFolder(it.id)
		} else {
			a.openHiddenItem(it.kind, it.id)
		}
	}
}

func (a *App) renderHiddenNewMenu(c *ui.Context, folderID string, anchor ui.Rect) {
	hs := a.hiddenUI()
	closeMenu := func() {
		hiddenStateMu.Lock()
		hs.newMenuOpen = false
		hiddenStateMu.Unlock()
		a.st.Invalidate()
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignEnd, design.MenuWSM, 160, 260)
	ui.Overlay(c, func() {
		design.NewPopover("hidden-new-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			OnClickOutside(closeMenu).
			Render(c, func(c *ui.Context) {
				design.NewMenuItem("hn-note").Icon("file-plus").Label("New Hidden Note").OnClick(func() {
					closeMenu()
					a.createHiddenNoteAndOpen(folderID)
				}).Render(c)
				design.NewMenuItem("hn-wb").Icon("board").Label("New Hidden Canvas").OnClick(func() {
					closeMenu()
					a.createHiddenWhiteboardAndOpen(folderID)
				}).Render(c)
				design.NewMenuItem("hn-folder").Icon("folder-plus").Label("New Hidden Folder").OnClick(func() {
					closeMenu()
					a.createHiddenFolder(folderID)
				}).Render(c)
			}).
			Absolute().
			Left(left).
			Top(top)
	})
}

func (a *App) createHiddenNoteAndOpen(folderID string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	in := noteops.CreateNoteInput{Title: ""}
	if folderID != "" {
		fid := folderID
		in.FolderID = &fid
	} else {
		in.Hidden = model.FlexBool(true)
	}
	created, err := ops.CreateNote(context.Background(), in)
	if err != nil {
		a.ToastError("Failed to create hidden note", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.openHiddenItem("note", created.ID)
	a.noteFocusRequest = true
}

func (a *App) createHiddenWhiteboardAndOpen(folderID string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	in := noteops.CreateWhiteboardInput{Title: "Untitled"}
	if folderID != "" {
		fid := folderID
		in.FolderID = &fid
	} else {
		in.Hidden = model.FlexBool(true)
	}
	created, err := ops.CreateWhiteboard(context.Background(), in)
	if err != nil {
		a.ToastError("Failed to create hidden canvas", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.openHiddenItem("whiteboard", created.ID)
}

func (a *App) createHiddenFolder(parentID string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	in := noteops.CreateFolderInput{Name: "Untitled Folder"}
	if parentID != "" {
		pid := parentID
		in.ParentID = &pid
	} else {
		in.Hidden = model.FlexBool(true)
	}
	created, err := ops.CreateFolder(context.Background(), in)
	if err != nil {
		a.ToastError("Failed to create hidden folder", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.openHiddenFolder(created.ID)
}

// --- Settings → Hidden Space Section (Lightweight Frontend Hiding inside Settings → Appearance) ---

func (a *App) renderSettingsHiddenRow(c *ui.Context, snap state.WorkspaceSnapshot) {
	showInSidebar := snap.DesktopSettings.ShowHiddenInSidebar

	ui.Row(c).Key("settings-row-hidden").
		FillWidth().
		Padding(14, 20).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(16).
		Children(func() {
			ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, "Hidden Space").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13.5).
					FontWeight(500).
					TextColor(design.ColorForeground())
				ui.Text(c, "Hide selected items from views and search (⌘⇧H).").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(11.5).
					TextColor(design.ColorMutedForeground())
			})

			ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Row(c).Key("settings-hidden-sidebar-row").Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Show in sidebar").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12).
						TextColor(design.ColorMutedForeground())
					design.Switch(c, "settings-show-hidden-sidebar", showInSidebar,
						design.WithSwitchOnChange(func(next bool) {
							_ = a.SetShowHiddenInSidebar(next)
						}),
					)
				})

				design.OutlineButton("settings-open-hidden").
					Size(design.ButtonSm).
					Icon("eye-off").
					Label("Open Hidden").
					Tooltip("Open Hidden Space (⌘⇧H)").
					OnClick(func() { a.OpenHidden() }).
					Render(c)
			})
		})
}

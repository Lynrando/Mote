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

const (
	hiddenTrashVirtThreshold         = 24
	hiddenTrashVirtOverscan          = 4
	hiddenTrashRowH          float32 = 54
	hiddenTrashSepH          float32 = 1
)

type hiddenTrashRow struct {
	kind      string
	id        string
	title     string
	deletedAt int64
}

type hiddenViewState struct {
	searchQuery string
	searchFocus bool
	kindFilter  string // "" (All) | "folder" | "note" | "whiteboard" | "collection"
	selectedIdx int
	scrollToSel bool

	folderID     string // currently browsed hidden folder inside RouteHidden ("" = Hidden root)
	openKind     string // "" | "note" | "whiteboard" | "collection"
	openID       string
	viewingTrash bool
	newMenuOpen  bool
	newMenuRect  ui.Rect
	rowMenuKind  string
	rowMenuID    string
	rowMenuTitle string
	rowMenuRect  ui.Rect
	scroll       ui.ScrollState

	rowsCacheValid          bool
	rowsCacheSnapVer        uint64
	rowsCacheIncludesHidden bool
	rowsCacheFolderID       string
	rowsCacheQuery          string
	rowsCacheRows           []hiddenListRow

	filteredCacheValid          bool
	filteredCacheSnapVer        uint64
	filteredCacheIncludesHidden bool
	filteredCacheFolderID       string
	filteredCacheQuery          string
	filteredCacheKind           string
	filteredCacheEffectiveKind  string
	filteredCacheCounts         map[string]int
	filteredCacheAllCount       int
	filteredCacheRows           []hiddenListRow

	trashCacheValid     bool
	trashCacheSnapVer   uint64
	trashCacheHidden    bool
	trashCacheFolderLen int
	trashCacheDBLen     int
	trashCacheWBLen     int
	trashCacheNoteLen   int
	trashCacheRows      []hiddenTrashRow
}

func (hs *hiddenViewState) invalidateCachesLocked() {
	hs.rowsCacheValid = false
	hs.rowsCacheRows = nil
	hs.filteredCacheValid = false
	hs.filteredCacheCounts = nil
	hs.filteredCacheRows = nil
	hs.trashCacheValid = false
	hs.trashCacheRows = nil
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

func (a *App) clearHiddenViewCaches() {
	if a == nil {
		return
	}
	hiddenStateMu.Lock()
	if st, ok := hiddenStateMap[a]; ok {
		st.invalidateCachesLocked()
	}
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

	a.setRoute(RouteHidden)
	a.st.Invalidate()
}

// CloseHidden flushes any open hidden document, resets transient hidden sub-navigation,
// and returns to the active foreground workspace route.
func (a *App) CloseHidden() {
	a.resetHiddenViewState()
	if a.route == RouteHidden {
		a.setRoute(routeForTarget(a.st.History().Current()))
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
	hs.scrollToSel = false
	hs.folderID = ""
	hs.openKind = ""
	hs.openID = ""
	hs.viewingTrash = false
	hs.newMenuOpen = false
	hs.rowMenuKind = ""
	hs.rowMenuID = ""
	hs.rowMenuTitle = ""
	hs.invalidateCachesLocked()
	hiddenStateMu.Unlock()

	if openKind == "note" && openID != "" && a.activeNoteID == openID {
		_ = a.flushActiveNoteForSwitch()
		a.maybeCleanupEphemeralBlankNote(openID)
		a.mu.Lock()
		a.activeNoteID = ""
		a.activeNote = nil
		a.noteTitle = ""
		a.noteBacklinks = nil
		a.noteBacklinksID = ""
		a.noteContentVer++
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
	a.StopMainMediaPreview()
	a.exitWhiteboardPresentationChromeIfActive()
	a.FlushAll()
	a.resetHiddenViewState()
	if a.route == RouteHidden {
		a.setRoute(routeForTarget(a.st.History().Current()))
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

func (a *App) isHiddenOpenCollection() bool {
	if a.route != RouteHidden {
		return false
	}
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	ok := hs.openKind == "collection" && hs.openID != ""
	hiddenStateMu.Unlock()
	return ok
}

func (a *App) hiddenCurrentFolderID() string {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	fid := hs.folderID
	hiddenStateMu.Unlock()
	return fid
}

func (a *App) isHiddenViewingTrash() bool {
	if a.route != RouteHidden {
		return false
	}
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	v := hs.viewingTrash
	hiddenStateMu.Unlock()
	return v
}

func (a *App) hasHiddenSearchActive() bool {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	active := hs.openKind == "" && !hs.viewingTrash && hs.searchQuery != ""
	hiddenStateMu.Unlock()
	return active
}

func (a *App) hasHiddenOpenMenus() bool {
	if a.route != RouteHidden {
		return false
	}
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	open := hs.newMenuOpen || hs.rowMenuID != ""
	hiddenStateMu.Unlock()
	return open
}

func (a *App) closeHiddenMenus() bool {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	closed := hs.newMenuOpen || hs.rowMenuID != ""
	hs.newMenuOpen = false
	hs.rowMenuKind = ""
	hs.rowMenuID = ""
	hs.rowMenuTitle = ""
	hiddenStateMu.Unlock()
	return closed
}

func (a *App) clearHiddenOpenItem(kind, id string) {
	if kind == "note" {
		if _, ok := a.st.FindHiddenNote(id); ok {
			return
		}
	} else if kind == "whiteboard" {
		if _, ok := a.st.FindHiddenWhiteboard(id); ok {
			return
		}
	}
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	if hs.openKind == kind && hs.openID == id {
		hs.openKind = ""
		hs.openID = ""
		hs.rowMenuID = ""
		hs.invalidateCachesLocked()
	}
	hiddenStateMu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) openHiddenItem(kind, id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	prevKind, prevID := hs.openKind, hs.openID
	hiddenStateMu.Unlock()
	a.flushActiveWork()
	if prevKind == "note" && prevID != "" && !(kind == "note" && prevID == id) {
		a.maybeCleanupEphemeralBlankNote(prevID)
	}
	a.closeAllMenus()
	hiddenStateMu.Lock()
	hs.openKind = kind
	hs.openID = id
	hs.viewingTrash = false
	hs.newMenuOpen = false
	hs.rowMenuID = ""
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
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	prevKind, prevID := hs.openKind, hs.openID
	hiddenStateMu.Unlock()
	a.flushActiveWork()
	if prevKind == "note" && prevID != "" {
		a.maybeCleanupEphemeralBlankNote(prevID)
	}
	a.closeAllMenus()
	hiddenStateMu.Lock()
	hs.openKind = ""
	hs.openID = ""
	hs.viewingTrash = false
	hs.folderID = strings.TrimSpace(folderID)
	hs.searchQuery = ""
	hs.kindFilter = ""
	hs.selectedIdx = -1
	hs.scrollToSel = false
	hs.newMenuOpen = false
	hs.rowMenuID = ""
	hiddenStateMu.Unlock()
	a.st.Invalidate()
}

func (a *App) stepBackInsideHidden() bool {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	openKind := hs.openKind
	openID := hs.openID
	viewingTrash := hs.viewingTrash
	folderID := hs.folderID
	hasSearch := hs.searchQuery != ""
	hiddenStateMu.Unlock()

	if openKind != "" {
		// Flush active hidden note/canvas BEFORE clearing openKind/openID!
		a.flushActiveWork()
		if openKind == "note" && openID != "" {
			a.maybeCleanupEphemeralBlankNote(openID)
		}
		hiddenStateMu.Lock()
		hs.openKind = ""
		hs.openID = ""
		hs.rowMenuID = ""
		hs.invalidateCachesLocked()
		hiddenStateMu.Unlock()
		a.st.Invalidate()
		return true
	}
	if viewingTrash {
		hiddenStateMu.Lock()
		hs.viewingTrash = false
		hs.selectedIdx = -1
		hiddenStateMu.Unlock()
		a.st.Invalidate()
		return true
	}
	if hasSearch {
		hiddenStateMu.Lock()
		hs.searchQuery = ""
		hs.selectedIdx = -1
		hs.scrollToSel = false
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
		hiddenStateMu.Lock()
		hs.folderID = parentID
		hs.kindFilter = ""
		hs.selectedIdx = -1
		hs.scrollToSel = false
		hs.rowMenuID = ""
		hiddenStateMu.Unlock()
		a.st.Invalidate()
		return true
	}
	return false
}

func (a *App) clearHiddenSearchIfActive() bool {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	active := hs.openKind == "" && !hs.viewingTrash && hs.searchQuery != ""
	if active {
		hs.searchQuery = ""
		hs.selectedIdx = -1
		hs.scrollToSel = false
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
	a.enforceSplitHiddenGuards()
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
				a.noteContentVer++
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
		_ = a.flushActiveNoteForSwitch()
	} else {
		_ = a.drainPendingSwitchSaves(id)
	}
	if _, err := ops.SetNoteHidden(context.Background(), id, true); err != nil {
		a.ToastError("Failed to hide note", err.Error())
		return
	}
	a.UnpinNoteFromDesktop(id)
	a.stripHiddenFromRecentNotes(id)
	_ = a.st.Refresh(context.Background())
	a.enforceHiddenGuards(a.st.Snapshot())
	a.ToastUndo(fmt.Sprintf("Hidden %q · Press %s to view", title, design.FormatShortcut("⌘⇧H")), func() { a.UnhideNote(id) })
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
	if _, stillHidden := a.st.FindHiddenNote(id); stillHidden {
		a.ToastUndo(fmt.Sprintf("%q is still hidden by its parent", title), func() { a.HideNote(id) })
		return
	}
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
	a.ToastUndo(fmt.Sprintf("Hidden %q · Press %s to view", name, design.FormatShortcut("⌘⇧H")), func() { a.UnhideFolder(id) })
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
	if _, stillHidden := a.st.FindHiddenFolder(id); stillHidden {
		a.ToastUndo(fmt.Sprintf("%q is still hidden by its parent folder", name), func() { a.HideFolder(id) })
		return
	}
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
	a.ToastUndo(fmt.Sprintf("Hidden %q · Press %s to view", title, design.FormatShortcut("⌘⇧H")), func() { a.UnhideWhiteboard(id) })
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
	if _, stillHidden := a.st.FindHiddenWhiteboard(id); stillHidden {
		a.ToastUndo(fmt.Sprintf("%q is still hidden by its parent folder", title), func() { a.HideWhiteboard(id) })
		return
	}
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
	_ = a.st.Refresh(context.Background())
	snap := a.st.Snapshot()
	dropIDs := []string{id, "col:" + id, "db:" + id}
	for _, n := range snap.HiddenNotes {
		if n.DatabaseID != nil && strings.TrimSpace(*n.DatabaseID) == id {
			dropIDs = append(dropIDs, n.ID)
		}
	}
	a.stripHiddenFromRecentNotes(dropIDs...)
	a.enforceHiddenGuards(snap)
	a.ToastUndo(fmt.Sprintf("Hidden %q · Press %s to view", name, design.FormatShortcut("⌘⇧H")), func() { a.UnhideCollection(id) })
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
	if _, stillHidden := a.st.FindHiddenDatabase(id); stillHidden {
		a.ToastUndo(fmt.Sprintf("%q is still hidden by its parent folder", name), func() { a.HideCollection(id) })
		return
	}
	a.ToastUndo(fmt.Sprintf("Unhidden %q", name), func() { a.HideCollection(id) })
}

func (a *App) batchHideHomeItems(selected []homeGalleryItem) {
	ops := a.st.NoteOps()
	if ops == nil || len(selected) == 0 {
		return
	}
	a.flushActiveWork()
	ctx := context.Background()
	var noteIDs, folderIDs, wbIDs, colIDs []string
	failed := 0
	var firstErr error
	for _, it := range selected {
		switch it.Kind {
		case homeItemFolder:
			if it.Folder != nil {
				if _, err := ops.SetFolderHidden(ctx, it.Folder.Info.ID, true); err == nil {
					folderIDs = append(folderIDs, it.Folder.Info.ID)
				} else {
					failed++
					if firstErr == nil {
						firstErr = err
					}
				}
			}
		case homeItemCollection:
			if _, err := ops.SetCollectionHidden(ctx, it.Collection.ID, true); err == nil {
				colIDs = append(colIDs, it.Collection.ID)
			} else {
				failed++
				if firstErr == nil {
					firstErr = err
				}
			}
		default:
			if it.Doc.Kind == state.DocKindWhiteboard {
				if _, err := ops.SetWhiteboardHidden(ctx, it.Doc.ID, true); err == nil {
					wbIDs = append(wbIDs, it.Doc.ID)
				} else {
					failed++
					if firstErr == nil {
						firstErr = err
					}
				}
			} else {
				if _, err := ops.SetNoteHidden(ctx, it.Doc.ID, true); err == nil {
					noteIDs = append(noteIDs, it.Doc.ID)
					a.UnpinNoteFromDesktop(it.Doc.ID)
				} else {
					failed++
					if firstErr == nil {
						firstErr = err
					}
				}
			}
		}
	}
	total := len(noteIDs) + len(folderIDs) + len(wbIDs) + len(colIDs)
	if total == 0 {
		if failed > 0 && firstErr != nil {
			a.ToastError("Failed to hide items", firstErr.Error())
		}
		return
	}
	a.homeState().exitBatchMode()
	_ = a.st.Refresh(ctx)
	snap := a.st.Snapshot()
	dropIDs := make([]string, 0, len(snap.HiddenNotes)+len(snap.HiddenWhiteboards)+len(snap.HiddenDatabases)*2)
	for _, n := range snap.HiddenNotes {
		dropIDs = append(dropIDs, n.ID)
	}
	for _, wb := range snap.HiddenWhiteboards {
		dropIDs = append(dropIDs, wb.ID)
	}
	for _, db := range snap.HiddenDatabases {
		dropIDs = append(dropIDs, db.ID, "col:"+db.ID, "db:"+db.ID)
	}
	a.stripHiddenFromRecentNotes(dropIDs...)
	a.enforceHiddenGuards(snap)

	if failed > 0 {
		a.ToastError(fmt.Sprintf("Failed to hide %s", formatItemCount(failed)), firstErr.Error())
	}
	label := fmt.Sprintf("Moved %s to Hidden · Press %s to view", formatItemCount(total), design.FormatShortcut("⌘⇧H"))
	a.ToastUndo(label, func() {
		uCtx := context.Background()
		uFailed := 0
		var uErr error
		rec := func(err error) {
			if err != nil {
				uFailed++
				if uErr == nil {
					uErr = err
				}
			}
		}
		for _, id := range folderIDs {
			_, err := ops.SetFolderHidden(uCtx, id, false)
			rec(err)
		}
		for _, id := range colIDs {
			_, err := ops.SetCollectionHidden(uCtx, id, false)
			rec(err)
		}
		for _, id := range wbIDs {
			_, err := ops.SetWhiteboardHidden(uCtx, id, false)
			rec(err)
		}
		for _, id := range noteIDs {
			_, err := ops.SetNoteHidden(uCtx, id, false)
			rec(err)
		}
		_ = a.st.Refresh(uCtx)
		if uFailed > 0 && uErr != nil {
			a.ToastError(fmt.Sprintf("Failed to unhide %s", formatItemCount(uFailed)), uErr.Error())
		}
	})
}

// --- RouteHidden Topbar ---

func (a *App) renderHiddenTopBar(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs) {
	btnR := design.RadiusPill
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	openKind := hs.openKind
	openID := hs.openID
	folderID := hs.folderID
	viewingTrash := hs.viewingTrash
	newOpen := hs.newMenuOpen
	hiddenStateMu.Unlock()

	hiddenTrashCount := snap.HiddenTrashCount()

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
					if openKind != "" || viewingTrash || folderID != "" {
						a.stepBackInsideHidden()
						return
					}
					a.CloseHidden()
				}).
				Render(c)
			renderCrumbSep(c)

			if openKind != "" || viewingTrash || folderID != "" {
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

			if viewingTrash {
				renderCrumbSep(c)
				ui.Text(c, "Trash").
					SingleLine().
					Padding(0, 6, 0, 2).
					Font(theme.UIFamily()).
					FontSize(12.5).
					FontWeight(600).
					TextColor(design.ColorForeground())
			} else if folderID != "" {
				chain := folderBreadcrumbChainFromMap(a.workspaceIdx(snap).getHiddenFolderByID(snap), folderID)
				renderHiddenAnc := func(anc noteops.FolderInfo) {
					renderCrumbSep(c)
					design.GhostButton("tb-hidden-folder-crumb-" + anc.ID).
						Size(design.ButtonXs).
						Height(24).
						Radius(btnR).
						Label(truncateRunes(anc.Name, 16)).
						OnClick(func() { a.openHiddenFolder(anc.ID) }).
						Render(c)
				}
				ancestors := chain
				var leafFolder *noteops.FolderInfo
				if len(chain) > 0 && openKind == "" {
					ancestors = chain[:len(chain)-1]
					lf := chain[len(chain)-1]
					leafFolder = &lf
				}
				if len(ancestors) <= 3 {
					for _, cf := range ancestors {
						renderHiddenAnc(cf)
					}
				} else {
					hiddenNames := make([]string, 0, len(ancestors)-3)
					for _, mid := range ancestors[1 : len(ancestors)-2] {
						hiddenNames = append(hiddenNames, mid.Name)
					}
					renderHiddenAnc(ancestors[0])
					renderCrumbSep(c)
					el := ui.Row(c).Key("tb-hidden-crumb-ellipsis").Height(24).Padding(0, 4).Shrink(0).Center().Children(func() {
						ui.Text(c, "…").SingleLine().Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
					})
					design.TooltipBelow(c, el, strings.Join(hiddenNames, " / "))
					for _, tail := range ancestors[len(ancestors)-2:] {
						renderHiddenAnc(tail)
					}
				}
				if leafFolder != nil {
					renderCrumbSep(c)
					ui.Text(c, truncateRunes(leafFolder.Name, 20)).
						SingleLine().
						Shrink(1).
						MinWidth(0).
						Padding(0, 6, 0, 2).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(600).
						TextColor(design.ColorForeground())
				}
			}

			if !viewingTrash && openKind != "" && openID != "" {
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
					ui.Text(c, truncateRunes(docTitle, 28)).
						SingleLine().
						Shrink(1).
						MinWidth(0).
						Padding(0, 6, 0, 2).
						Font(theme.UIFamily()).
						FontSize(12.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
				}
			}
		})
	})

	ui.Box(c).Key("tb-hidden-drag").Grow(1).Shrink(1).MinWidth(24).FillHeight().DragWindow()

	if viewingTrash {
		if hiddenTrashCount > 0 {
			ui.Row(c).Key("tb-hidden-right").AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
				wrapGlassPill(c, "tb-hidden-trash-actions", 5, func() {
					design.GhostButton("tb-hidden-empty-trash").
						Size(design.ButtonXs).
						Height(24).
						Radius(btnR).
						Icon("trash-2").
						Label("Empty Hidden Trash").
						OnClick(func() {
							a.OpenConfirmDialog(
								"Empty Hidden Trash?",
								fmt.Sprintf("Permanently delete %s from Hidden Trash? This cannot be undone.", formatItemCount(hiddenTrashCount)),
								"Delete permanently",
								true,
								func() {
									if err := a.st.EmptyHiddenTrash(context.Background()); err != nil {
										a.ToastError("Failed to empty Hidden Trash", err.Error())
										return
									}
									a.ToastInfo("Hidden Trash emptied")
								},
							)
						}).
						Render(c)
				})
			})
		}
		return
	}

	hasUnhide := false
	inheritedHidden := false
	var unhideLabel string
	var unhideAction func()
	switch {
	case openKind == "note" && openID != "":
		if n, ok := a.st.FindHiddenNote(openID); ok {
			if n.Hidden {
				nid := openID
				hasUnhide = true
				unhideLabel = "Unhide"
				unhideAction = func() { a.UnhideNote(nid) }
			} else {
				inheritedHidden = true
			}
		}
	case openKind == "whiteboard" && openID != "":
		if wb, ok := a.st.FindHiddenWhiteboard(openID); ok {
			if wb.Hidden {
				wid := openID
				hasUnhide = true
				unhideLabel = "Unhide"
				unhideAction = func() { a.UnhideWhiteboard(wid) }
			} else {
				inheritedHidden = true
			}
		}
	case openKind == "collection" && openID != "":
		if db, ok := a.st.FindHiddenDatabase(openID); ok {
			if db.HiddenAt != nil {
				did := openID
				hasUnhide = true
				unhideLabel = "Unhide"
				unhideAction = func() { a.UnhideCollection(did) }
			} else {
				inheritedHidden = true
			}
		}
	case openKind == "" && folderID != "":
		if f, ok := a.st.FindHiddenFolder(folderID); ok {
			if f.Hidden {
				fid := folderID
				hasUnhide = true
				unhideLabel = "Unhide folder"
				unhideAction = func() { a.UnhideFolder(fid) }
			} else {
				inheritedHidden = true
			}
		}
	}
	showNew := openKind == ""
	showDocMore := (openKind == "note" || openKind == "whiteboard") && openID != ""
	showTrashBtn := openKind == "" && hiddenTrashCount > 0
	if !hasUnhide && !inheritedHidden && !showDocMore && !showNew && !showTrashBtn {
		return
	}

	ui.Row(c).Key("tb-hidden-right").AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
		wrapGlassPill(c, "tb-hidden-actions", 5, func() {
			needSep := false
			if showTrashBtn {
				design.GhostButton("tb-hidden-trash-btn").
					Size(design.ButtonXs).
					Height(24).
					Radius(btnR).
					Icon("trash-2").
					Label(fmt.Sprintf("Trash (%d)", hiddenTrashCount)).
					Tooltip("Deleted hidden items").
					OnClick(func() {
						hiddenStateMu.Lock()
						hs.viewingTrash = true
						hs.newMenuOpen = false
						hs.rowMenuID = ""
						hs.selectedIdx = -1
						hiddenStateMu.Unlock()
						a.st.Invalidate()
					}).
					Render(c)
				needSep = true
			}
			if hasUnhide {
				if needSep {
					ui.Box(c).Width(0.5).Height(14).Margin(0, 2).Background(design.ColorCardBorder())
				}
				design.GhostButton("tb-hidden-unhide-item").
					Size(design.ButtonXs).
					Height(24).
					Radius(btnR).
					Icon("eye").
					Label(unhideLabel).
					OnClick(unhideAction).
					Render(c)
				needSep = true
			} else if inheritedHidden {
				if needSep {
					ui.Box(c).Width(0.5).Height(14).Margin(0, 2).Background(design.ColorCardBorder())
				}
				badge := ui.Row(c).Key("tb-hidden-from-folder").
					Height(22).
					Padding(0, 8).
					Radius(btnR).
					Background(design.ColorSurfaceSubtle()).
					Center().
					Shrink(0).
					Children(func() {
						ui.Text(c, "From folder").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(11).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
					})
				design.TooltipBelow(c, badge, "Hidden because a parent folder is hidden")
				needSep = true
			}

			if showDocMore {
				if needSep {
					ui.Box(c).Width(0.5).Height(14).Margin(0, 2).Background(design.ColorCardBorder())
				}
				var moreBtn ui.Element
				moreBtn = design.GhostButton("tb-hidden-doc-more").
					Size(design.ButtonXs).
					Width(26).
					Height(26).
					Radius(btnR).
					Icon("ellipsis").
					Selected(a.docMenuOpen).
					OnClick(func() {
						wasOpen := a.docMenuOpen
						a.closeAllMenus()
						if !wasOpen {
							a.docMenuRect = outerCapsuleRect(moreBtn.Bounds())
							a.docMenuOpen = true
							a.docMenuSubWidth = false
							a.docMenuSubShare = false
						}
					}).
					Render(c).
					Label("More actions")
				styleLightActiveTopBarBtn(moreBtn, a.docMenuOpen)
				design.TooltipBelow(c, moreBtn, "More actions")
				needSep = true
			}

			if showNew {
				if needSep {
					ui.Box(c).Width(0.5).Height(14).Margin(0, 2).Background(design.ColorCardBorder())
				}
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
						hs.rowMenuID = ""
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
	viewingTrash := hs.viewingTrash
	newMenuOpen := hs.newMenuOpen
	newMenuRect := hs.newMenuRect
	rowMenuKind := hs.rowMenuKind
	rowMenuID := hs.rowMenuID
	rowMenuTitle := hs.rowMenuTitle
	rowMenuRect := hs.rowMenuRect
	hiddenStateMu.Unlock()

	if viewingTrash {
		a.renderHiddenTrashView(c, snap)
		return
	}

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
	if rowMenuID != "" {
		a.renderHiddenRowMenu(c, rowMenuKind, rowMenuID, rowMenuTitle, rowMenuRect)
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
	trimmed := strings.TrimSpace(query)
	hs := a.hiddenUI()
	if snap.Version > 0 {
		hiddenStateMu.Lock()
		if hs.rowsCacheValid &&
			hs.rowsCacheSnapVer == snap.Version &&
			hs.rowsCacheIncludesHidden == snap.IncludesHidden &&
			hs.rowsCacheFolderID == folderID &&
			hs.rowsCacheQuery == trimmed {
			cached := hs.rowsCacheRows
			hiddenStateMu.Unlock()
			return cached
		}
		hiddenStateMu.Unlock()
	}

	storeCache := func(res []hiddenListRow) []hiddenListRow {
		if snap.Version > 0 {
			hiddenStateMu.Lock()
			hs.rowsCacheValid = true
			hs.rowsCacheSnapVer = snap.Version
			hs.rowsCacheIncludesHidden = snap.IncludesHidden
			hs.rowsCacheFolderID = folderID
			hs.rowsCacheQuery = trimmed
			hs.rowsCacheRows = res
			hiddenStateMu.Unlock()
		}
		return res
	}

	q := strings.ToLower(trimmed)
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
		return storeCache(rows)
	}

	// Browse mode (either Hidden root or inside a specific hidden folder).
	if folderID == "" {
		hiddenFolderByID := make(map[string]noteops.FolderInfo, len(snap.HiddenFolders))
		for _, f := range snap.HiddenFolders {
			hiddenFolderByID[f.ID] = f
		}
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
	return storeCache(rows)
}

func (a *App) buildHiddenFilteredRows(snap state.WorkspaceSnapshot, folderID, query, kindFilter string) (rows []hiddenListRow, kindCounts map[string]int, allCount int, effectiveFilter string) {
	trimmed := strings.TrimSpace(query)
	hs := a.hiddenUI()
	if snap.Version > 0 {
		hiddenStateMu.Lock()
		if hs.filteredCacheValid &&
			hs.filteredCacheSnapVer == snap.Version &&
			hs.filteredCacheIncludesHidden == snap.IncludesHidden &&
			hs.filteredCacheFolderID == folderID &&
			hs.filteredCacheQuery == trimmed &&
			hs.filteredCacheKind == kindFilter {
			rows = hs.filteredCacheRows
			kindCounts = hs.filteredCacheCounts
			allCount = hs.filteredCacheAllCount
			effectiveFilter = hs.filteredCacheEffectiveKind
			hiddenStateMu.Unlock()
			return rows, kindCounts, allCount, effectiveFilter
		}
		hiddenStateMu.Unlock()
	}

	allRows := a.buildHiddenRows(snap, folderID, trimmed)
	kindCounts = make(map[string]int, 4)
	for _, r := range allRows {
		kindCounts[r.kind]++
	}
	effectiveFilter = kindFilter
	if effectiveFilter != "" && kindCounts[effectiveFilter] == 0 {
		effectiveFilter = ""
	}
	rows = allRows
	if trimmed == "" && effectiveFilter != "" {
		filtered := make([]hiddenListRow, 0, kindCounts[effectiveFilter])
		for _, r := range allRows {
			if r.kind == effectiveFilter {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	allCount = len(allRows)
	if snap.Version > 0 {
		hiddenStateMu.Lock()
		hs.filteredCacheValid = true
		hs.filteredCacheSnapVer = snap.Version
		hs.filteredCacheIncludesHidden = snap.IncludesHidden
		hs.filteredCacheFolderID = folderID
		hs.filteredCacheQuery = trimmed
		hs.filteredCacheKind = kindFilter
		hs.filteredCacheEffectiveKind = effectiveFilter
		hs.filteredCacheCounts = kindCounts
		hs.filteredCacheAllCount = allCount
		hs.filteredCacheRows = rows
		hiddenStateMu.Unlock()
	}
	return rows, kindCounts, allCount, effectiveFilter
}

func (a *App) buildHiddenTrashRows(snap state.WorkspaceSnapshot) []hiddenTrashRow {
	hs := a.hiddenUI()
	fLen := len(snap.DeletedHiddenFolders)
	dbLen := len(snap.DeletedHiddenDatabases)
	wbLen := len(snap.DeletedHiddenWhiteboards)
	nLen := len(snap.DeletedHiddenNotes)
	if snap.Version > 0 {
		hiddenStateMu.Lock()
		if hs.trashCacheValid &&
			hs.trashCacheSnapVer == snap.Version &&
			hs.trashCacheHidden == snap.IncludesHidden &&
			hs.trashCacheFolderLen == fLen &&
			hs.trashCacheDBLen == dbLen &&
			hs.trashCacheWBLen == wbLen &&
			hs.trashCacheNoteLen == nLen {
			cached := hs.trashCacheRows
			hiddenStateMu.Unlock()
			return cached
		}
		hiddenStateMu.Unlock()
	}

	items := make([]hiddenTrashRow, 0, fLen+dbLen+wbLen+nLen)
	for _, f := range snap.DeletedHiddenFolders {
		var da int64
		if f.DeletedAt != nil {
			da = *f.DeletedAt
		}
		items = append(items, hiddenTrashRow{kind: "folder", id: f.ID, title: f.Name, deletedAt: da})
	}
	for _, db := range snap.DeletedHiddenDatabases {
		var da int64
		if db.DeletedAt != nil {
			da = *db.DeletedAt
		}
		items = append(items, hiddenTrashRow{kind: "collection", id: db.ID, title: collectionDisplayTitle(db), deletedAt: da})
	}
	for _, wb := range snap.DeletedHiddenWhiteboards {
		var da int64
		if wb.DeletedAt != nil {
			da = *wb.DeletedAt
		}
		items = append(items, hiddenTrashRow{kind: "whiteboard", id: wb.ID, title: whiteboardDisplayTitle(wb.Title), deletedAt: da})
	}
	for _, n := range snap.DeletedHiddenNotes {
		var da int64
		if n.DeletedAt != nil {
			da = *n.DeletedAt
		}
		items = append(items, hiddenTrashRow{kind: "note", id: n.ID, title: noteDisplayTitle(n.Title, n.Excerpt), deletedAt: da})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].deletedAt != items[j].deletedAt {
			return items[i].deletedAt > items[j].deletedAt
		}
		return items[i].id < items[j].id
	})
	if snap.Version > 0 {
		hiddenStateMu.Lock()
		hs.trashCacheValid = true
		hs.trashCacheSnapVer = snap.Version
		hs.trashCacheHidden = snap.IncludesHidden
		hs.trashCacheFolderLen = fLen
		hs.trashCacheDBLen = dbLen
		hs.trashCacheWBLen = wbLen
		hs.trashCacheNoteLen = nLen
		hs.trashCacheRows = items
		hiddenStateMu.Unlock()
	}
	return items
}

func hiddenKindTint(kind string, dark bool) (bg, fg ui.Color) {
	colorKey := "slate"
	switch kind {
	case "folder":
		colorKey = "blue"
	case "collection":
		colorKey = "purple"
	case "whiteboard":
		colorKey = "amber"
	}
	theme.WithDark(dark, func() {
		bg, fg, _ = design.SemanticTagColors(colorKey)
	})
	return bg, fg
}

func (a *App) renderHiddenBrowseView(c *ui.Context, snap state.WorkspaceSnapshot, folderID string) {
	hs := a.hiddenUI()
	hiddenStateMu.Lock()
	query := hs.searchQuery
	wantFocus := hs.searchFocus
	hs.searchFocus = false
	kindFilter := hs.kindFilter
	selectedIdx := hs.selectedIdx
	scrollToSel := hs.scrollToSel
	hs.scrollToSel = false
	newMenuOpen := hs.newMenuOpen
	rowMenuOpen := hs.rowMenuID != ""
	hiddenStateMu.Unlock()

	canHandleKeys := !newMenuOpen && !rowMenuOpen && !a.hasBlockingDialog() && !a.isSidebarHoverOpen()
	if canHandleKeys && (c.Shortcut(ui.Cmd, ui.KeyF) || (!c.FocusTakesText() && c.Shortcut(0, ui.KeySlash))) {
		wantFocus = true
	}

	trimmedQuery := strings.TrimSpace(query)
	rows, kindCounts, allCount, effectiveFilter := a.buildHiddenFilteredRows(snap, folderID, trimmedQuery, kindFilter)
	if effectiveFilter != kindFilter {
		kindFilter = effectiveFilter
		hiddenStateMu.Lock()
		hs.kindFilter = effectiveFilter
		hiddenStateMu.Unlock()
	}

	openHiddenRow := func(chosen hiddenListRow) {
		if chosen.kind == "folder" {
			a.openHiddenFolder(chosen.id)
		} else {
			a.openHiddenItem(chosen.kind, chosen.id)
		}
	}

	// Keyboard navigation (↑ / ↓ / Enter) inside Hidden browse view.
	if len(rows) > 0 && canHandleKeys {
		if selectedIdx >= len(rows) {
			selectedIdx = len(rows) - 1
		}
		if c.Shortcut(0, ui.KeyDown) {
			if selectedIdx < len(rows)-1 {
				selectedIdx++
			} else {
				selectedIdx = 0
			}
			scrollToSel = true
			hiddenStateMu.Lock()
			hs.selectedIdx = selectedIdx
			hiddenStateMu.Unlock()
		} else if c.Shortcut(0, ui.KeyUp) {
			if selectedIdx > 0 {
				selectedIdx--
			} else {
				selectedIdx = len(rows) - 1
			}
			scrollToSel = true
			hiddenStateMu.Lock()
			hs.selectedIdx = selectedIdx
			hiddenStateMu.Unlock()
		} else if c.Shortcut(0, ui.KeyEnter) && !c.FocusTakesText() && selectedIdx >= 0 && selectedIdx < len(rows) {
			openHiddenRow(rows[selectedIdx])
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
	sc.ScrollbarInsets(HeaderH+14, design.ScrollPad, design.ScrollEndsFor(design.ScrollWindowR), design.ScrollPad)
	sc.Children(func() {
		ui.Column(c).Key("hidden-browse-outer").
			FillWidth().
			AlignItems(ui.Center).
			Padding(HeaderH+26, 32, 44, 32).
			Children(func() {
				ui.Column(c).Key("hidden-browse-inner").
					FillWidth().
					MaxWidth(840).
					Gap(14).
					Children(func() {
						// Top header row: Title + Scoped Hidden Search input (dissolves cleanly before floating topbar)
						hdrRow := ui.Row(c).Key("hidden-header-row").
							FillWidth().
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Gap(16)
						if hs.scroll.Y > 2 {
							fade := max(float32(0), min(float32(1), 1-(hs.scroll.Y-2)/22))
							hdrRow.Opacity(fade)
							if fade < 0.15 {
								hdrRow.IgnoreInput(true)
							}
						}
						hdrRow.Children(func() {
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

							// Inline scoped search bar (searches ONLY Hidden items) with built-in clear button (0pt shift)
							ui.Box(c).Key("hidden-search-box").Width(248).Shrink(0).Children(func() {
								qDraft := query
								searchR := design.RadiusPill
								design.TextField(c, "hidden-search-input", &qDraft, "Search hidden items…",
									design.WithFieldSize(design.FieldSm),
									design.WithFieldRadius(searchR),
									design.WithLeadingIcon("search"),
									design.WithClearable(true),
									design.WithClearTooltip("Clear search (Esc)"),
									design.WithOnClear(func() { a.clearHiddenSearchIfActive() }),
									design.WithAutoFocus(wantFocus),
									design.WithOnChange(func(v string) {
										hiddenStateMu.Lock()
										hs.searchQuery = v
										hs.selectedIdx = -1
										hs.scrollToSel = false
										hiddenStateMu.Unlock()
										a.st.Invalidate()
									}),
									design.WithOnSubmit(func(v string) {
										trimmed := strings.TrimSpace(v)
										if trimmed == "" && selectedIdx < 0 {
											return
										}
										liveRows, _, _, _ := a.buildHiddenFilteredRows(snap, folderID, trimmed, kindFilter)
										if len(liveRows) == 0 {
											return
										}
										pick := selectedIdx
										if pick < 0 || pick >= len(liveRows) {
											pick = 0
										}
										openHiddenRow(liveRows[pick])
									}),
								)
							})
						})

						// Calm segmented filter pills when multiple entity types exist in the current view
						if trimmedQuery == "" && len(kindCounts) >= 2 {
							type filterTab struct {
								key   string
								label string
								count int
							}
							tabs := []filterTab{
								{key: "", label: "All", count: allCount},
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
												design.ApplyGlassSpecularRim(pill, 0.65, false)
												design.ApplyShadows(pill, design.ShadowGlassPill())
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
							a.renderHiddenEmptyState(c, trimmedQuery != "", folderID)
							return
						}

						renderSettingsCardShell(c, "hidden-items-card", func() {
							for i, item := range rows {
								it := item
								if i > 0 {
									design.Separator(c)
								}
								a.renderHiddenItemRow(c, it, i == selectedIdx, scrollToSel && i == selectedIdx)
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

func (a *App) renderHiddenItemRow(c *ui.Context, it hiddenListRow, selected, scrollIntoView bool) {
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
	if scrollIntoView {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
	}
	hovered := row.Hovered()
	if selected {
		row.Background(design.ColorWashActive())
	} else if hovered {
		row.Background(design.ColorWashHover())
	}

	actionClicked := false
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
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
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
						actionClicked = true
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
				} else {
					unhideBtn.Border(0.5, ui.Color{})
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
					Tooltip("Hidden because its parent folder is hidden").
					Children(func() {
						ui.Text(c, "From folder").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(10.5).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
					})
			}

			// Reserved 24×24 overflow menu trigger (Rename / Move to Trash) — 0pt hover shift
			hs := a.hiddenUI()
			hiddenStateMu.Lock()
			menuOpen := hs.rowMenuID == it.id && hs.rowMenuKind == it.kind
			hiddenStateMu.Unlock()
			moreOp := float32(0)
			if hovered || selected || menuOpen {
				moreOp = 1
			}
			var moreBtn ui.Element
			moreBtn = ui.ButtonBase(c.Key("hidden-more-"+it.kind+"-"+it.id)).
				Label("More actions for "+it.title).
				Tooltip("More actions").
				Size(24, 24).
				Radius(design.RadiusPill).
				Center().
				Opacity(moreOp).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() {
					actionClicked = true
					hiddenStateMu.Lock()
					if hs.rowMenuID == it.id && hs.rowMenuKind == it.kind {
						hs.rowMenuID = ""
						hs.rowMenuKind = ""
						hs.rowMenuTitle = ""
					} else {
						hs.newMenuOpen = false
						hs.rowMenuKind = it.kind
						hs.rowMenuID = it.id
						hs.rowMenuTitle = it.title
						hs.rowMenuRect = moreBtn.Bounds()
					}
					hiddenStateMu.Unlock()
					a.st.Invalidate()
				})
			if moreBtn.Hovered() || menuOpen {
				moreBtn.Background(design.ColorWashHover())
			}
			moreBtn.Children(func() {
				design.Icon(c, "ellipsis", 13.5, design.ColorMutedForeground())
			})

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

	if row.Clicked() && !actionClicked {
		if it.kind == "folder" {
			a.openHiddenFolder(it.id)
		} else {
			a.openHiddenItem(it.kind, it.id)
		}
	}
}

func (a *App) renderHiddenRowMenu(c *ui.Context, kind, id, title string, anchor ui.Rect) {
	closeMenu := func() {
		a.closeHiddenMenus()
		a.st.Invalidate()
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignEnd, design.MenuWSM, 120, 220)
	ui.Overlay(c, func() {
		bg := ui.Box(c).Key("hidden-row-menu-backdrop").
			Absolute().
			Top(0).Right(0).Bottom(0).Left(0).
			OnClick(closeMenu)
		sel := ui.Local(bg, "sel", func() int { return 0 })

		doRename := func() {
			closeMenu()
			a.OpenRenameDialog(kind, id, title)
		}
		doTrash := func() {
			closeMenu()
			switch kind {
			case "folder":
				a.DeleteFolderToTrash(id)
			case "whiteboard":
				a.DeleteWhiteboardToTrash(id)
			case "collection":
				a.DeleteCollection(id)
			default:
				a.DeleteNoteToTrash(id)
			}
		}

		pop := design.NewPopover("hidden-row-menu-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				if c.Shortcut(0, ui.KeyEscape) {
					closeMenu()
					return
				}
				if c.Shortcut(0, ui.KeyDown) {
					*sel = (*sel + 1) % 2
					a.st.Invalidate()
					return
				}
				if c.Shortcut(0, ui.KeyUp) {
					*sel = (*sel + 1) % 2
					a.st.Invalidate()
					return
				}
				if c.Shortcut(0, ui.KeyEnter) {
					if *sel == 0 {
						doRename()
					} else {
						doTrash()
					}
					return
				}
				design.NewMenuItem("hrm-rename").Icon("pencil").Label("Rename").Selected(*sel == 0).OnClick(doRename).Render(c)
				design.MenuSeparator(c)
				design.NewMenuItem("hrm-trash").Icon("trash-2").Label("Move to Trash").Destructive(true).Selected(*sel == 1).OnClick(doTrash).Render(c)
			})
		pop.Modal().Focusable().FocusRing(false).AutoFocus().
			Absolute().
			Left(left).
			Top(top)
	})
}

func (a *App) renderHiddenTrashView(c *ui.Context, snap state.WorkspaceSnapshot) {
	items := a.buildHiddenTrashRows(snap)

	hs := a.hiddenUI()
	sc := ui.Scroll(c).Key("hidden-trash-scroll").TrackScroll(&hs.scroll).Fill()
	vh := sc.Bounds().H
	if vh <= 0 {
		if _, winH := c.Size(); winH > 0 {
			vh = winH
		} else {
			vh = 760
		}
	}
	design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
	sc.Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(HeaderH+26, 32, 44, 32).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(840).Gap(14).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "trash-2", 20, design.ColorMutedForeground())
					ui.Text(c, "Hidden Trash").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(22).
						FontWeight(700).
						FixedLineHeight(28).
						TextColor(design.ColorForeground())
					if len(items) > 0 {
						ui.Text(c, fmt.Sprintf("%d", len(items))).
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

				if len(items) == 0 {
					ui.Column(c).Key("hidden-trash-empty").FillWidth().Padding(64, 24).Gap(12).AlignItems(ui.Center).Children(func() {
						ui.Row(c).Size(52, 52).Radius(26).Center().
							Background(design.ColorSurfaceSubtle()).
							Border(0.5, design.ColorCardBorder()).
							Children(func() {
								design.Icon(c, "trash-2", 20, design.ColorMutedForeground())
							})
						ui.Text(c, "Hidden Trash is empty").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(15.5).
							FontWeight(600).
							TextColor(design.ColorForeground())
						design.OutlineButton("hidden-trash-back-btn").
							Size(design.ButtonSm).
							Label("Back to Hidden").
							OnClick(func() { a.openHiddenFolder("") }).
							Render(c)
					})
					return
				}

				ops := a.st.NoteOps()
				renderTrashRow := func(it hiddenTrashRow, fixedHeight bool) {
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
					row := ui.Row(c).Key("hidden-trash-row-"+it.kind+"-"+it.id).
						FillWidth().Padding(10, 16).Gap(12).AlignItems(ui.Center)
					if fixedHeight {
						row.Height(hiddenTrashRowH).Shrink(0)
					} else {
						row.MinHeight(hiddenTrashRowH)
					}
					row.Children(func() {
						ui.Row(c).Size(32, 32).Radius(8).Center().Shrink(0).Background(badgeBg).Children(func() {
							design.Icon(c, iconName, 15, badgeFg)
						})
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, it.title).SingleLine().Font(theme.UIFamily()).FontSize(13.5).FontWeight(500).TextColor(design.ColorForeground())
							if it.deletedAt > 0 {
								if rel := formatRelativeTime(it.deletedAt); rel != "" {
									ui.Text(c, "Deleted "+rel).SingleLine().Font(theme.UIFamily()).FontSize(11.5).TextColor(design.ColorMutedForeground())
								}
							}
						})
						design.OutlineButton("ht-restore-" + it.kind + "-" + it.id).
							Size(design.ButtonXs).
							Label("Restore").
							OnClick(func() {
								if ops == nil {
									return
								}
								ctx := context.Background()
								var err error
								switch it.kind {
								case "folder":
									_, err = ops.RestoreFolder(ctx, it.id)
								case "whiteboard":
									_, err = ops.RestoreWhiteboard(ctx, it.id)
								case "collection":
									err = a.st.RestoreDatabase(ctx, it.id)
								default:
									_, err = ops.RestoreNote(ctx, it.id)
								}
								if err != nil {
									a.ToastError("Failed to restore item", err.Error())
									return
								}
								_ = a.st.Refresh(ctx)
								a.ToastSuccess("Restored", it.title)
							}).
							Render(c)
						design.GhostButton("ht-purge-" + it.kind + "-" + it.id).
							Size(design.ButtonXs).
							Icon("trash-2").
							Tooltip("Delete permanently").
							OnClick(func() {
								a.OpenConfirmDialog(
									fmt.Sprintf("Delete %q permanently?", it.title),
									"This hidden item will be permanently removed and cannot be recovered.",
									"Delete permanently",
									true,
									func() {
										if ops == nil {
											return
										}
										ctx := context.Background()
										var err error
										switch it.kind {
										case "folder":
											_, err = ops.DeleteFolder(ctx, it.id, true)
										case "whiteboard":
											_, err = ops.DeleteWhiteboard(ctx, it.id, true)
										case "collection":
											err = a.st.PurgeDatabase(ctx, it.id)
										default:
											_, err = ops.DeleteNote(ctx, it.id, true)
										}
										if err != nil {
											a.ToastError("Failed to delete permanently", err.Error())
											return
										}
										_ = a.st.Refresh(ctx)
										a.ToastInfo("Deleted permanently")
									},
								)
							}).
							Render(c).
							Label("Delete permanently")
					})
				}
				renderSettingsCardShell(c, "hidden-trash-card", func() {
					if len(items) > hiddenTrashVirtThreshold {
						// Outer top padding (HeaderH+26) + header row line height (28) + inner gap (14).
						listTopY := HeaderH + 26 + 28 + 14
						firstIdx, lastIdx, topH, bottomH := calcUniformVirtRange(
							len(items),
							hs.scroll.Y-listTopY,
							vh,
							hiddenTrashRowH,
							hiddenTrashSepH,
							hiddenTrashVirtOverscan,
						)
						if firstIdx >= lastIdx {
							if totalH := topH + bottomH; totalH > 0 {
								ui.Box(c).Key("hidden-trash-virt-top").FillWidth().Height(totalH).Shrink(0)
							}
							return
						}
						if firstIdx > 0 {
							if spacerH := topH - hiddenTrashSepH; spacerH > 0 {
								ui.Box(c).Key("hidden-trash-virt-top").FillWidth().Height(spacerH).Shrink(0)
							}
							design.Separator(c)
						}
						for i := firstIdx; i < lastIdx; i++ {
							if i > firstIdx {
								design.Separator(c)
							}
							renderTrashRow(items[i], true)
						}
						if bottomH > 0 {
							ui.Box(c).Key("hidden-trash-virt-bot").FillWidth().Height(bottomH).Shrink(0)
						}
						return
					}
					for i, item := range items {
						if i > 0 {
							design.Separator(c)
						}
						renderTrashRow(item, false)
					}
				})
			})
		})
	})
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
		bg := ui.Box(c).Key("hidden-new-backdrop").
			Absolute().
			Top(0).Right(0).Bottom(0).Left(0).
			OnClick(closeMenu)
		sel := ui.Local(bg, "sel", func() int { return 0 })

		doNote := func() {
			closeMenu()
			a.createHiddenNoteAndOpen(folderID)
		}
		doWB := func() {
			closeMenu()
			a.createHiddenWhiteboardAndOpen(folderID)
		}
		doFolder := func() {
			closeMenu()
			a.createHiddenFolder(folderID)
		}

		pop := design.NewPopover("hidden-new-popover").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			Render(c, func(c *ui.Context) {
				if c.Shortcut(0, ui.KeyEscape) {
					closeMenu()
					return
				}
				if c.Shortcut(0, ui.KeyDown) {
					*sel = (*sel + 1) % 3
					a.st.Invalidate()
					return
				}
				if c.Shortcut(0, ui.KeyUp) {
					*sel = (*sel + 2) % 3
					a.st.Invalidate()
					return
				}
				if c.Shortcut(0, ui.KeyEnter) {
					switch *sel {
					case 0:
						doNote()
					case 1:
						doWB()
					case 2:
						doFolder()
					}
					return
				}
				design.NewMenuItem("hn-note").Icon("file-plus").Label("New Hidden Note").Selected(*sel == 0).OnClick(doNote).Render(c)
				design.NewMenuItem("hn-wb").Icon("board").Label("New Hidden Canvas").Selected(*sel == 1).OnClick(doWB).Render(c)
				design.NewMenuItem("hn-folder").Icon("folder-plus").Label("New Hidden Folder").Selected(*sel == 2).OnClick(doFolder).Render(c)
			})
		pop.Modal().Focusable().FocusRing(false).AutoFocus().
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
	a.loadNoteDetailIntoEditor(created)
	a.noteFocusRequest = false
	a.noteFocusBodyRequest = true
	a.mu.Lock()
	a.ephemeralBlankNoteID = created.ID
	a.mu.Unlock()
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
	a.closeAllMenus()
	if strings.TrimSpace(parentID) != "" {
		cp := strings.TrimSpace(parentID)
		a.createFolderParentID = &cp
	} else {
		a.createFolderParentID = nil
	}
	a.createFolderName = ""
	a.createFolderHidden = true
	a.createFolderOpen = true
	a.createFolderFocus = true
	a.st.Invalidate()
}

func (a *App) createHiddenFolderNamed(parentID, name string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "Untitled Folder"
	}
	in := noteops.CreateFolderInput{Name: cleanName}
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

// --- Settings → Hidden Space Section (Lightweight Frontend Hiding inside Settings → Sync & Data) ---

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
				ui.Text(c, fmt.Sprintf("Hides selected items from views and search (%s). Not password-locked or encrypted.", design.FormatShortcut("⌘⇧H"))).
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
							if err := a.SetShowHiddenInSidebar(next); err != nil {
								a.ToastError("Failed to update Hidden Space setting", err.Error())
							}
						}),
					)
				})

				design.OutlineButton("settings-open-hidden").
					Size(design.ButtonSm).
					Icon("eye-off").
					Label("Open Hidden").
					Tooltip("Open Hidden Space (" + design.FormatShortcut("⌘⇧H") + ")").
					OnClick(func() { a.OpenHidden() }).
					Render(c)
			})
		})
}

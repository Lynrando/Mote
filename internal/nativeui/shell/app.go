package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	uieditor "github.com/egoist/mygo/ui/editor"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/form"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/editor"
	"github.com/Lynrando/Mote/internal/nativeui/renderers"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/nativeui/whiteboard"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const noteAutosaveDebounce = 600 * time.Millisecond

// settingsFormValues binds SettingsModal controls through lobe-mygo/pkg/form.
type settingsFormValues struct {
	ThemeMode          string
	Typography         string
	PaperWidth         int
	DatabaseEnabled    bool
	AutoLocalizeImages bool
	HideOnClose        bool
	QuickNoteHotkey    string
}

// App is Mote's pure-native Go GPU desktop shell combining the Quiet.md workspace chrome,
// all views (Home, Note Canvas, Backlinks, Whiteboards, Templates, Database, Trash, Modals),
// and the floating Quick Note window.
type App struct {
	st       *state.AppState
	renderer *renderers.Renderer

	mu           sync.Mutex
	closed       bool
	unsubChanges func()

	// Thread-safe Quiet.md top-center capsule toast queue.
	quietToasts *QuietToastQueue

	// Pluggable file-save and file-import handlers (default to native mygo.Dialog with fallbacks).
	saveFileFn        func(defaultName string, data []byte, filterName string, exts []string) (string, error)
	openImportFilesFn func() ([]field.File, error)

	// --- Active Note Editor State ---
	noteEditor         contracts.BlockEditorHandle
	activeNoteID       string
	activeNote         *noteops.NoteDetail
	noteTitle          string
	noteLastSavedTitle string
	noteLastSavedJSON  json.RawMessage
	notePendingTitle   string
	notePendingJSON    json.RawMessage
	noteSavingTitle    string
	noteSavingJSON     json.RawMessage
	noteDirty          bool
	noteSaving         bool
	noteSavingCount    int
	noteSaveTimer      *time.Timer
	noteExtVer         uint64
	noteScrollHeading  string
	noteBacklinks      []noteops.BacklinkItem
	noteBacklinksID    string
	extReloadNote      *noteops.NoteDetail
	noteFocusRequest   bool

	// --- Active Standalone Whiteboard & Modals ---
	wbHandle       contracts.WhiteboardHandle
	wbID           string
	wbTitle        string
	wbTitleEditing bool
	wbPinned       bool
	wbExportOpen   bool
	embeddedWBs    map[string]contracts.WhiteboardHandle
	wbNoteEditors  map[string]contracts.BlockEditorHandle
	wbThumbCache   map[string]*ui.SVG
	wbThumbFailed  map[string]bool
	wbRenamingID   string
	wbRenamingText string

	// Fullscreen modal for editing an embedded /whiteboard block inside a note
	wbModalOpen   bool
	wbModalID     string
	wbModalTitle  string
	wbModalHandle contracts.WhiteboardHandle

	// --- Quick Note Floating Window State ---
	qnEditor   contracts.BlockEditorHandle
	qnTitle    string
	qnTagsText string
	qnDraftSeq uint64
	qnSaving   bool
	qnCloseFn  func()

	// --- Layout & Chrome State ---
	focusMode            bool
	sidebarWidth         float32
	sidebarResizing      bool
	sidebarResizeOriginX float32
	sidebarResizeStartW  float32
	sbSortMenuOpen       bool
	sbAddMenuOpen        bool
	sbTreeFilter         string // "" | "note" | "whiteboard" | "favorites"
	folderOpen           map[string]bool
	selectedFolderID     string
	renamingFolderID     string
	renamingFolderText   string
	renamingFolderFocus  bool
	createFolderOpen     bool
	createFolderParentID *string
	createFolderName     string
	homeSortMode         string // updated | created | title
	homeFilterQuery      string
	topMenuOpen          bool
	topHomeMoreOpen      bool
	topHomeNewOpen       bool
	topDocNewOpen        bool
	topWbMoreOpen        bool
	moveNoteMenuOpen     bool
	moveDocModalOpen     bool
	moveDocKind          state.DocKind
	moveDocID            string
	manageTagsModalOpen  bool
	manageTagsNoteID     string
	manageTagsInput      string
	addTagOpen           bool
	addTagInput          string
	lastNavTarget        state.NavTarget

	// --- Command Palette (Cmd+K) ---
	cmdOpen  bool
	cmdQuery string
	cmdIndex int
	cmdFocus bool

	// --- Shortcuts Modal (Cmd+/) ---
	shortcutsOpen bool

	// --- Settings Modal ---
	settingsOpen         bool
	settingsForm         *form.Form[settingsFormValues]
	settingsHotkeyErr    string
	settingsImporting    bool
	settingsExporting    bool
	settingsLastSnapVer  uint64
	settingsSyncBaseline bool

	// --- Revision History Diff Modal ---
	revisionsOpen        bool
	revisionsNoteID      string
	revisionsList        []noteops.NoteRevisionSummary
	revisionsSelectedID  string
	revisionsDetail      *noteops.NoteRevisionDetail
	revisionsDiff        *uieditor.DiffState
	revisionsDiffLayout  uieditor.DiffLayout
	revisionsPreviewFull bool

	// --- Templates State ---
	tplScopeFilter    string // "" | "note" | "database"
	tplModalOpen      bool
	tplEditID         string
	tplName           string
	tplIcon           string
	tplDesc           string
	tplScope          string
	tplTitlePat       string
	tplContent        string
	tplTags           string
	saveAsTplOpen     bool
	saveAsTplName     string
	saveAsTplDesc     string
	saveAsTplScope    string
	saveAsTplTitlePat string

	// --- Database View State ---
	dbViewMode       string // table | board | gallery
	dbSearch         string
	dbSortField      string // updated | title
	dbSortDesc       bool
	dbTableState     ui.ListState
	dbTableSelected  int
	dbTableSort      ui.SortOrder
	dbSchemaOpen     bool
	dbNewPropName    string
	dbNewPropType    string
	dbNewPropOptions string

	// --- Trash View State ---
	trashTab int
}

// NewApp constructs the full Quiet.md native desktop App bound to st.
func NewApp(st *state.AppState) *App {
	if st == nil {
		st = state.New(state.Deps{})
	}
	prefs := st.Prefs()
	a := &App{
		st:              st,
		renderer:        renderers.New(),
		quietToasts:     NewQuietToastQueue(st.Invalidate),
		embeddedWBs:     make(map[string]contracts.WhiteboardHandle),
		wbNoteEditors:   make(map[string]contracts.BlockEditorHandle),
		wbThumbCache:    make(map[string]*ui.SVG),
		wbThumbFailed:   make(map[string]bool),
		folderOpen:      make(map[string]bool),
		sidebarWidth:    clampSidebarWidth(prefs.SidebarWidth),
		homeSortMode:    "updated",
		dbViewMode:      "table",
		dbSortField:     "updated",
		dbSortDesc:      true,
		dbTableSelected: -1,
		dbNewPropType:   "text",
		tplScope:        "any",
		saveAsTplScope:  "note",
	}
	a.dbTableState.Selected = &a.dbTableSelected
	a.dbTableState.Sort = &a.dbTableSort
	a.noteEditor = editor.New(a.buildEditorDeps())
	a.qnEditor = editor.New(a.buildQuickNoteEditorDeps())
	a.wbHandle = whiteboard.New(a.buildWhiteboardDeps())
	a.unsubChanges = st.SubscribeChanges(a.onWorkspaceChangeEvent)
	return a
}

// State returns the underlying AppState.
func (a *App) State() *state.AppState { return a.st }

// QuietToasts returns the Quiet.md top-center capsule toast queue bound to this App.
func (a *App) QuietToasts() *QuietToastQueue { return a.quietToasts }

// SetQuickNoteCloser injects the window hide/close callback invoked by QuickNoteView on Esc/Close.
func (a *App) SetQuickNoteCloser(fn func()) {
	a.mu.Lock()
	a.qnCloseFn = fn
	a.mu.Unlock()
}

// SetSaveFileFunc overrides the native file save handler (primarily for deterministic tests).
func (a *App) SetSaveFileFunc(fn func(defaultName string, data []byte, filterName string, exts []string) (string, error)) {
	a.mu.Lock()
	a.saveFileFn = fn
	a.mu.Unlock()
}

// SetOpenImportFilesFunc overrides the native file open dialog used by the topbar quick-import action.
func (a *App) SetOpenImportFilesFunc(fn func() ([]field.File, error)) {
	a.mu.Lock()
	a.openImportFilesFn = fn
	a.mu.Unlock()
}

// Close flushes pending note/whiteboard edits and releases subscriptions and timers.
func (a *App) Close() {
	a.FlushAll()
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	unsub := a.unsubChanges
	a.unsubChanges = nil
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	a.mu.Unlock()
	if unsub != nil {
		unsub()
	}
}

// FlushAll synchronously persists any unsaved edits in the active note editor and whiteboards.
func (a *App) FlushAll() {
	a.flushActiveNote()
	if a.wbHandle != nil {
		_ = a.wbHandle.FlushSave()
	}
	if a.wbModalHandle != nil {
		_ = a.wbModalHandle.FlushSave()
	}
}

// CurrentTarget returns the active navigation target.
func (a *App) CurrentTarget() state.NavTarget {
	return a.st.History().Current()
}

// FocusMode reports whether distraction-free Focus Mode (Cmd+.) is currently active.
func (a *App) FocusMode() bool {
	return a.focusMode
}

// ToggleFocusMode toggles distraction-free Focus Mode (Cmd+.).
func (a *App) ToggleFocusMode() {
	a.focusMode = !a.focusMode
	a.st.Invalidate()
}

// ToggleSidebar collapses or expands the left sidebar and persists UIPrefs.
func (a *App) ToggleSidebar() {
	prefs := a.st.Prefs()
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.SidebarCollapsed = !prefs.SidebarCollapsed
	})
}

// SetThemeMode updates and persists the theme appearance (system/light/dark).
func (a *App) SetThemeMode(mode theme.ThemeMode) {
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.ThemeMode = theme.ParseThemeMode(string(mode))
	})
}

// OpenCommandSearch opens the Cmd+K command & search palette.
func (a *App) OpenCommandSearch() {
	a.cmdOpen = true
	a.cmdQuery = ""
	a.cmdIndex = 0
	a.cmdFocus = true
	a.st.Invalidate()
}

// CommandSearchOpen reports whether the Cmd+K palette is open.
func (a *App) CommandSearchOpen() bool { return a.cmdOpen }

// OpenShortcuts opens the Cmd+/ keyboard shortcuts modal.
func (a *App) OpenShortcuts() {
	a.shortcutsOpen = true
	a.st.Invalidate()
}

// ShortcutsOpen reports whether the Cmd+/ shortcuts modal is open.
func (a *App) ShortcutsOpen() bool { return a.shortcutsOpen }

// OpenSettings opens Settings (full-page when #7 is active, modal fallback otherwise).
func (a *App) OpenSettings() {
	a.settingsOpen = true
	a.settingsHotkeyErr = ""
	a.settingsSyncBaseline = true
	a.st.Invalidate()
}

// CloseSettings closes Settings and returns to the active workspace view.
func (a *App) CloseSettings() {
	if !a.settingsOpen {
		return
	}
	a.settingsOpen = false
	a.st.Invalidate()
}

// SettingsOpen reports whether Settings is currently open.
func (a *App) SettingsOpen() bool { return a.settingsOpen }

// NavigateTo flushes active work and navigates to target.
func (a *App) NavigateTo(target state.NavTarget) {
	if target.Kind == "" {
		return
	}
	if target.Kind == state.NavWhiteboards {
		target = state.NavTarget{Kind: state.NavHome}
	}
	cur := a.st.History().Current()
	if cur.Equal(target) {
		return
	}
	a.flushActiveWork()
	a.topMenuOpen = false
	a.topHomeMoreOpen = false
	a.topHomeNewOpen = false
	a.topDocNewOpen = false
	a.topWbMoreOpen = false
	a.sbSortMenuOpen = false
	a.sbAddMenuOpen = false
	a.moveNoteMenuOpen = false
	a.moveDocModalOpen = false
	a.manageTagsModalOpen = false
	a.wbExportOpen = false
	a.addTagOpen = false
	a.st.Navigate(target)
	a.syncAfterNav(target)
}

// NavigateBack flushes active work and steps back in NavHistory.
func (a *App) NavigateBack() bool {
	if !a.st.History().CanBack() {
		return false
	}
	a.flushActiveWork()
	target, ok := a.st.NavigateBack()
	if ok {
		a.syncAfterNav(target)
	}
	return ok
}

// NavigateForward flushes active work and steps forward in NavHistory.
func (a *App) NavigateForward() bool {
	if !a.st.History().CanForward() {
		return false
	}
	a.flushActiveWork()
	target, ok := a.st.NavigateForward()
	if ok {
		a.syncAfterNav(target)
	}
	return ok
}

func (a *App) flushActiveWork() {
	cur := a.st.History().Current()
	if cur.Kind == state.NavNote {
		a.flushActiveNote()
	}
	if cur.Kind == state.NavWhiteboard && a.wbHandle != nil {
		_ = a.wbHandle.FlushSave()
	}
}

func (a *App) syncAfterNav(target state.NavTarget) {
	a.lastNavTarget = target
	switch target.Kind {
	case state.NavNote:
		if target.ID != "" {
			a.ensureNoteLoaded(target.ID, false)
		}
	case state.NavWhiteboard:
		if target.ID != "" {
			a.syncWhiteboardHeader(target.ID)
		}
	case state.NavFolder:
		a.selectedFolderID = target.ID
	}
}

func (a *App) pushToast(p feedback.ToastProps) {
	if a.quietToasts != nil {
		a.quietToasts.PushFeedback(p)
		return
	}
	a.st.Invalidate()
}

func (a *App) pushQuietToast(item QuietToastItem) string {
	if a.quietToasts == nil {
		return ""
	}
	return a.quietToasts.Push(item)
}

func (a *App) drainToasts(_ *ui.Context) {
	// MainView renders QuietToastHost directly from a.quietToasts; kept as a safe
	// no-op hook for QuickNoteView compatibility.
}

func normalizedNoteJSON(raw json.RawMessage) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = tiptap.EmptyDocBytes()
	}
	if norm, err := tiptap.NormalizeDocJSON(trimmed); err == nil && len(norm) > 0 {
		return bytes.TrimSpace(norm)
	}
	return trimmed
}

func sameNoteContent(detail *noteops.NoteDetail, title string, rawJSON json.RawMessage) bool {
	if detail == nil {
		return false
	}
	if strings.TrimSpace(detail.Title) != strings.TrimSpace(title) {
		return false
	}
	detailTrim := bytes.TrimSpace(detail.ContentJSON)
	if len(detailTrim) == 0 {
		detailTrim = tiptap.EmptyDocBytes()
	}
	rawTrim := bytes.TrimSpace(rawJSON)
	if len(rawTrim) == 0 {
		rawTrim = tiptap.EmptyDocBytes()
	}
	if bytes.Equal(detailTrim, rawTrim) {
		return true
	}
	return bytes.Equal(normalizedNoteJSON(detailTrim), normalizedNoteJSON(rawTrim))
}

func (a *App) onWorkspaceChangeEvent(ev model.ChangeEvent) {
	if ev.Entity == "note" {
		a.mu.Lock()
		activeID := a.activeNoteID
		dirty := a.noteDirty
		saving := a.noteSaving || a.noteSavingCount > 0
		lastSavedJSON := append(json.RawMessage(nil), a.noteLastSavedJSON...)
		lastSavedTitle := a.noteLastSavedTitle
		pendingJSON := append(json.RawMessage(nil), a.notePendingJSON...)
		pendingTitle := a.notePendingTitle
		savingJSON := append(json.RawMessage(nil), a.noteSavingJSON...)
		savingTitle := a.noteSavingTitle
		closed := a.closed
		a.mu.Unlock()

		if closed || activeID == "" {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		// Refresh backlinks whenever any note changes, and refresh active note content only on true external edits.
		// Never reload while a local save is pending or in flight, or when the fetched content matches our own
		// saved / pending / saving snapshot (prevents autosave self-trigger from resetting editor state).
		if ev.ID == activeID && ev.Action == "upsert" && !dirty && !saving {
			detail, err := ops.GetNote(context.Background(), activeID)
			if err == nil && detail != nil {
				matchesLocal := sameNoteContent(detail, lastSavedTitle, lastSavedJSON) ||
					sameNoteContent(detail, pendingTitle, pendingJSON) ||
					(len(savingJSON) > 0 && sameNoteContent(detail, savingTitle, savingJSON))
				if !matchesLocal {
					a.mu.Lock()
					stillExternal := !a.closed &&
						a.activeNoteID == activeID &&
						!a.noteDirty &&
						!a.noteSaving &&
						a.noteSavingCount == 0 &&
						!sameNoteContent(detail, a.noteLastSavedTitle, a.noteLastSavedJSON) &&
						!sameNoteContent(detail, a.notePendingTitle, a.notePendingJSON) &&
						!(len(a.noteSavingJSON) > 0 && sameNoteContent(detail, a.noteSavingTitle, a.noteSavingJSON))
					if stillExternal {
						a.extReloadNote = detail
					}
					a.mu.Unlock()
					if stillExternal {
						a.st.Invalidate()
					}
				}
			}
		} else if ev.ID != activeID {
			if bl, err := ops.GetBacklinks(context.Background(), activeID); err == nil && bl != nil {
				a.mu.Lock()
				if a.activeNoteID == activeID {
					a.noteBacklinks = bl.Backlinks
					a.noteBacklinksID = activeID
				}
				a.mu.Unlock()
				a.st.Invalidate()
			}
		}
	}
	if ev.Entity == "whiteboard" {
		a.mu.Lock()
		if ev.ID != "" {
			// Invalidate parsed thumbnail cache entries for this whiteboard.
			prefix := ev.ID + ":"
			for k := range a.wbThumbCache {
				if strings.HasPrefix(k, prefix) {
					delete(a.wbThumbCache, k)
				}
			}
			for k := range a.wbThumbFailed {
				if strings.HasPrefix(k, prefix) {
					delete(a.wbThumbFailed, k)
				}
			}
		}
		a.mu.Unlock()
	}
}

func (a *App) applyPendingExternalNoteReload() {
	a.mu.Lock()
	incoming := a.extReloadNote
	a.extReloadNote = nil
	if incoming == nil || incoming.ID != a.activeNoteID || a.noteDirty || a.noteSaving || a.noteSavingCount > 0 {
		a.mu.Unlock()
		return
	}
	if sameNoteContent(incoming, a.noteLastSavedTitle, a.noteLastSavedJSON) ||
		sameNoteContent(incoming, a.notePendingTitle, a.notePendingJSON) {
		a.mu.Unlock()
		return
	}
	rawJSON := incoming.ContentJSON
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		rawJSON = tiptap.EmptyDocBytes()
	}
	a.activeNote = incoming
	a.noteTitle = incoming.Title
	a.noteLastSavedTitle = incoming.Title
	a.noteLastSavedJSON = append(json.RawMessage(nil), rawJSON...)
	a.notePendingTitle = incoming.Title
	a.notePendingJSON = append(json.RawMessage(nil), rawJSON...)
	a.noteBacklinks = append([]noteops.BacklinkItem{}, incoming.Backlinks...)
	a.noteBacklinksID = incoming.ID
	a.mu.Unlock()
	a.noteExtVer++
}

// MainView renders the complete Quiet.md pure-native GPU desktop workspace window.
func (a *App) MainView(c *ui.Context) {
	prefs := a.st.Prefs()
	snap := a.st.Snapshot()

	theme.Apply(c, prefs.ThemeMode)
	pal := theme.PaletteOf(c)

	a.drainToasts(c)
	a.applyPendingExternalNoteReload()

	if !a.sidebarResizing {
		a.sidebarWidth = clampSidebarWidth(prefs.SidebarWidth)
	}

	target := a.st.History().Current()
	if !target.Equal(a.lastNavTarget) {
		a.syncAfterNav(target)
	}

	// Ensure active note is loaded if navigated directly to NavNote.
	if target.Kind == state.NavNote && target.ID != "" && a.activeNoteID != target.ID {
		a.ensureNoteLoaded(target.ID, false)
	}
	if target.Kind == state.NavWhiteboard && target.ID != "" && a.wbID != target.ID {
		a.syncWhiteboardHeader(target.ID)
	}

	// Global keyboard shortcuts (respecting text input & modal focus).
	a.handleGlobalShortcuts(c, snap, prefs, target)

	if c.Vibrancy() && !prefs.SidebarCollapsed && !a.focusMode {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(pal.BgPaper)
	}

	settingsRendered := a.renderFullPageSettings(c, pal, snap, prefs)
	if !settingsRendered {
		ui.Row(c).Key("mote-main-shell").Fill().AlignItems(ui.Stretch).Children(func() {
			// Left frameless sidebar (completely hidden when collapsed or in focus mode — zero leftover strip)
			if !prefs.SidebarCollapsed && !a.focusMode {
				a.renderSidebar(c, pal, snap, prefs, target)
				a.renderSidebarResizer(c, pal)
			}

			// Right quiet paper workspace surface
			workspace := ui.Column(c).Key("mote-workspace").
				Grow(1).
				Shrink(1).
				MinWidth(0).
				FillHeight().
				Background(pal.BgPaper)
			if !prefs.SidebarCollapsed && !a.focusMode {
				if pal.Dark {
					workspace.Shadow(-1, 0, 8, 0, ui.RGBA(0, 0, 0, 0.30))
				} else {
					workspace.Shadow(-1, 0, 8, 0, ui.RGBA(15, 23, 42, 0.04))
				}
			}

			workspace.Children(func() {
				a.renderTopBar(c, pal, snap, prefs, target)

				content := ui.Column(c).Key("mote-content").
					Grow(1).
					Shrink(1).
					MinHeight(0).
					FillWidth()
				content.Children(func() {
					switch target.Kind {
					case state.NavNote:
						a.renderNoteView(c, pal, snap, prefs, target.ID)
					case state.NavWhiteboard:
						a.renderWhiteboardWorkspaceView(c, pal, snap, target.ID)
					case state.NavTemplates:
						a.renderTemplatesView(c, pal, snap)
					case state.NavDatabase:
						a.renderDatabaseView(c, pal, snap)
					case state.NavTrash:
						a.renderTrashView(c, pal, snap)
					default:
						// NavHome, NavFolder, NavTag (deprecated NavWhiteboards falls back cleanly to NavHome)
						homeTarget := target
						if homeTarget.Kind == state.NavWhiteboards {
							homeTarget = state.NavTarget{Kind: state.NavHome}
						}
						a.renderHomeView(c, pal, snap, homeTarget)
					}
				})
			})
		})

		// Floating Modals & Overlays
		a.renderCommandSearchModal(c, pal, snap, prefs)
		a.renderShortcutsModal(c, pal)
		a.renderSettingsModal(c, pal, snap, prefs)
		a.renderRevisionsModal(c, pal, snap)
		a.renderWhiteboardEditorModal(c, pal, snap)
		a.renderSaveAsTemplateModal(c, pal)
		a.renderTemplateEditModal(c, pal)
		a.renderCreateFolderModal(c, pal)
		a.renderMoveDocModal(c, pal, snap)
		a.renderManageTagsModal(c, pal, snap)
		a.renderDatabaseSchemaModal(c, pal, snap)
	}

	// First-run / replayed full-screen Onboarding overlay hook (#8)
	a.renderOnboardingOverlay(c, pal, snap, prefs)

	// Center floating Quiet.md capsule toasts over the active content pane whenever a left
	// sidebar is visible, while keeping full-window centering during collapsed sidebar, Focus Mode, or Onboarding.
	var toastLeftOffset float32
	if !a.OnboardingOpen() {
		if settingsRendered {
			toastLeftOffset = settingsSidebarWidth
		} else if !prefs.SidebarCollapsed && !a.focusMode {
			toastLeftOffset = a.sidebarWidth + 4
		}
	}

	// Top-center frosted Quiet.md capsule toast host (Top: 52, directly below search bar)
	QuietToastHost(c, pal, a.quietToasts, toastLeftOffset)
}

func (a *App) handleGlobalShortcuts(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs, target state.NavTarget) {
	// While Settings modal is open, don't hijack shortcuts so HotkeyInput can record freely.
	if a.settingsOpen {
		return
	}

	// Cmd+K toggles Command Search Palette from anywhere (even while editing a note).
	if c.Shortcut(ui.Cmd, ui.KeyK) {
		if a.cmdOpen {
			a.cmdOpen = false
		} else {
			a.OpenCommandSearch()
		}
		return
	}

	// Cmd+/ toggles Keyboard Shortcuts cheatsheet.
	if c.Shortcut(ui.Cmd, ui.KeySlash) {
		a.shortcutsOpen = !a.shortcutsOpen
		return
	}

	// If any blocking modal is open, skip canvas/navigation shortcuts.
	if a.cmdOpen || a.shortcutsOpen || a.revisionsOpen || a.wbModalOpen ||
		a.saveAsTplOpen || a.tplModalOpen || a.createFolderOpen ||
		a.moveDocModalOpen || a.manageTagsModalOpen || a.dbSchemaOpen {
		return
	}

	// Cmd+\ toggles sidebar collapse/expand.
	if c.Shortcut(ui.Cmd, ui.KeyBackslash) {
		if a.focusMode {
			a.focusMode = false
		} else {
			a.ToggleSidebar()
		}
		return
	}

	// Cmd+. toggles distraction-free Focus Mode.
	if c.Shortcut(ui.Cmd, ui.KeyPeriod) {
		a.ToggleFocusMode()
		return
	}

	// Cmd+N creates a blank document respecting prefs.QuickCreateDefault (note / whiteboard / last).
	if c.Shortcut(ui.Cmd, ui.KeyN) {
		var folderID *string
		if target.Kind == state.NavFolder && target.ID != "" {
			id := target.ID
			folderID = &id
		}
		a.createQuickDocAndOpen(folderID)
		return
	}

	// Cmd+[ and Cmd+] navigate back/forward through NavHistory.
	if c.Shortcut(ui.Cmd, ui.KeyBracketLeft) {
		a.NavigateBack()
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyBracketRight) {
		a.NavigateForward()
		return
	}

	// Cmd+F and Cmd+Alt+F open in-page Find / Replace on Note View.
	if target.Kind == state.NavNote && a.noteEditor != nil {
		if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
			a.noteEditor.OpenFindReplace(true)
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyF) {
			a.noteEditor.OpenFindReplace(false)
			return
		}
	}

	// F2 triggers inline rename on the currently selected sidebar folder when not typing text.
	if !c.FocusTakesText() && a.selectedFolderID != "" && a.renamingFolderID == "" && c.Shortcut(0, ui.KeyF2) {
		for _, f := range snap.Folders {
			if f.ID == a.selectedFolderID && f.DeletedAt == nil {
				a.startRenameFolder(f.ID, f.Name)
				break
			}
		}
	}
}

// --- Shared Workspace Operations ---

func (a *App) createBlankNoteAndOpen(folderID *string, databaseID *string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.flushActiveWork()
	in := noteops.CreateNoteInput{
		Title:      "",
		FolderID:   folderID,
		DatabaseID: databaseID,
	}
	if databaseID != nil && *databaseID != "" {
		in.Database = true
		in.FolderID = nil
	}
	created, err := ops.CreateNote(context.Background(), in)
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "创建笔记失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.loadNoteDetailIntoEditor(created)
	a.noteFocusRequest = true
	a.st.Navigate(state.NavTarget{Kind: state.NavNote, ID: created.ID})
	a.lastNavTarget = state.NavTarget{Kind: state.NavNote, ID: created.ID}
}

func (a *App) createWhiteboardAndOpen(folderID *string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.flushActiveWork()
	wb, err := ops.CreateWhiteboard(context.Background(), noteops.CreateWhiteboardInput{
		Title:    "未命名白板",
		FolderID: folderID,
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "创建白板失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.syncWhiteboardHeader(wb.ID)
	a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: wb.ID})
}

func (a *App) createFolderNow(name string, parentID *string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	clean := strings.TrimSpace(name)
	if clean == "" {
		return
	}
	created, err := ops.CreateFolder(context.Background(), noteops.CreateFolderInput{
		Name:     clean,
		ParentID: parentID,
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "创建目录失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	if parentID != nil && *parentID != "" {
		a.folderOpen[*parentID] = true
	}
	_ = a.st.Refresh(context.Background())
	a.selectedFolderID = created.ID
	a.pushToast(feedback.ToastProps{Title: "已创建目录", Description: created.Name, Type: feedback.ToastSuccess})
}

func (a *App) moveNoteToFolder(noteID string, folderID *string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	in := noteops.UpdateNoteInput{
		FolderID:      folderID,
		DatabaseID:    nil,
		SetPlacement:  true,
		HasFolderID:   true,
		HasDatabaseID: true,
	}
	if _, err := ops.UpdateNote(context.Background(), noteID, in); err != nil {
		a.pushToast(feedback.ToastProps{Title: "移动笔记失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	if a.activeNoteID == noteID {
		a.ensureNoteLoaded(noteID, true)
	}
	a.pushToast(feedback.ToastProps{Title: "已移动笔记", Type: feedback.ToastSuccess, Timeout: 2 * time.Second})
}

func (a *App) moveNoteToDatabase(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	dbID := model.SysDefaultDatabaseID
	in := noteops.UpdateNoteInput{
		FolderID:      nil,
		DatabaseID:    &dbID,
		SetPlacement:  true,
		HasFolderID:   true,
		HasDatabaseID: true,
	}
	if _, err := ops.UpdateNote(context.Background(), noteID, in); err != nil {
		a.pushToast(feedback.ToastProps{Title: "移入数据库失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	if a.activeNoteID == noteID {
		a.ensureNoteLoaded(noteID, true)
	}
	a.pushToast(feedback.ToastProps{Title: "已移入数据库", Type: feedback.ToastSuccess, Timeout: 2 * time.Second})
}

func (a *App) moveFolderToParent(folderID string, parentID *string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(folderID) == "" {
		return
	}
	if parentID != nil && *parentID == folderID {
		return
	}
	_, err := ops.UpdateFolder(context.Background(), folderID, noteops.UpdateFolderInput{
		ParentID:    parentID,
		SetParent:   true,
		HasParentID: true,
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "移动目录失败", Description: err.Error(), Type: feedback.ToastWarning})
		return
	}
	if parentID != nil && *parentID != "" {
		a.folderOpen[*parentID] = true
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已移动目录", Type: feedback.ToastSuccess, Timeout: 2 * time.Second})
}

func (a *App) startRenameFolder(folderID, currentName string) {
	a.renamingFolderID = folderID
	a.renamingFolderText = currentName
	a.renamingFolderFocus = true
	a.st.Invalidate()
}

func (a *App) commitRenameFolder() {
	id := a.renamingFolderID
	name := strings.TrimSpace(a.renamingFolderText)
	a.renamingFolderID = ""
	a.renamingFolderText = ""
	a.renamingFolderFocus = false
	if id == "" || name == "" {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.UpdateFolder(context.Background(), id, noteops.UpdateFolderInput{Name: &name}); err != nil {
		a.pushToast(feedback.ToastProps{Title: "重命名目录失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) deleteFolderToTrash(folderID string) {
	ops := a.st.NoteOps()
	if ops == nil || folderID == "" {
		return
	}
	if _, err := ops.DeleteFolder(context.Background(), folderID, false); err != nil {
		a.pushToast(feedback.ToastProps{Title: "删除目录失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	if cur := a.st.History().Current(); cur.Kind == state.NavFolder && cur.ID == folderID {
		a.NavigateTo(state.NavTarget{Kind: state.NavHome})
	}
	a.pushToast(feedback.ToastProps{Title: "目录已移入回收站", Type: feedback.ToastInfo})
}

func (a *App) toggleNotePin(noteID string, currentlyPinned bool) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" {
		return
	}
	next := model.FlexBool(!currentlyPinned)
	if _, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{Pinned: &next}); err != nil {
		a.pushToast(feedback.ToastProps{Title: "更新置顶状态失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.mu.Lock()
	if a.activeNote != nil && a.activeNote.ID == noteID {
		cp := *a.activeNote
		cp.Pinned = !currentlyPinned
		a.activeNote = &cp
	}
	a.mu.Unlock()
}

func (a *App) deleteNoteToTrash(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	if _, err := ops.DeleteNote(context.Background(), noteID, false); err != nil {
		a.pushToast(feedback.ToastProps{Title: "删除笔记失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	if cur := a.st.History().Current(); cur.Kind == state.NavNote && cur.ID == noteID {
		a.NavigateTo(state.NavTarget{Kind: state.NavHome})
	}
	a.pushToast(feedback.ToastProps{Title: "已移入回收站", Type: feedback.ToastInfo})
}

func (a *App) saveFileWithDialog(defaultName string, data []byte, filterName string, exts []string) {
	a.mu.Lock()
	custom := a.saveFileFn
	a.mu.Unlock()
	if custom != nil {
		path, err := custom(defaultName, data, filterName, exts)
		if err != nil {
			a.pushToast(feedback.ToastProps{Title: "导出失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		if path != "" {
			a.pushToast(feedback.ToastProps{Title: "已导出", Description: path, Type: feedback.ToastSuccess})
		}
		return
	}

	dataDir := a.st.DataDir()
	go func() {
		dir := defaultExportDir(dataDir)
		defaultPath := filepath.Join(dir, defaultName)
		outPath := ""
		var saveErr error

		// Attempt native Save dialog when MyGo app runtime is active; gracefully fall back to Downloads.
		func() {
			defer func() {
				if recover() != nil {
					outPath = defaultPath
				}
			}()
			chosen, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
				Title:       "导出文件",
				DefaultPath: defaultPath,
				Filters:     []mygo.FileFilter{{Name: filterName, Extensions: exts}},
			})
			if err != nil {
				outPath = defaultPath
				return
			}
			outPath = chosen
		}()

		if outPath == "" {
			return // user cancelled
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			saveErr = err
		} else {
			saveErr = os.WriteFile(outPath, data, 0o644)
		}
		if saveErr != nil {
			a.pushToast(feedback.ToastProps{Title: "导出失败", Description: saveErr.Error(), Type: feedback.ToastError})
			return
		}
		a.pushToast(feedback.ToastProps{Title: "导出成功", Description: outPath, Type: feedback.ToastSuccess})
	}()
}

// --- Shared Editor & Whiteboard Deps Builders ---

func (a *App) buildEditorDeps() contracts.BlockEditorDeps {
	return contracts.BlockEditorDeps{
		Renderer:      a.renderer,
		GetBlobBitmap: a.st.GetBlobBitmap,
		OnOpenNoteLink: func(targetID, label, heading string) {
			a.handleOpenNoteLink(targetID, label, heading)
		},
		OnCreateAndLink: func(title string) (string, string, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return "", "", fmt.Errorf("noteops unavailable")
			}
			var folderID *string
			if _, active := a.currentActiveNote(); active != nil && active.FolderID != nil {
				id := *active.FolderID
				folderID = &id
			}
			created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
				Title:    strings.TrimSpace(title),
				FolderID: folderID,
			})
			if err != nil {
				return "", "", err
			}
			_ = a.st.Refresh(context.Background())
			return created.ID, created.Title, nil
		},
		FetchHeadings: func(noteID string) []tiptap.HeadingItem {
			ops := a.st.NoteOps()
			if ops == nil || strings.TrimSpace(noteID) == "" {
				return nil
			}
			hs, err := ops.GetNoteHeadings(context.Background(), noteID)
			if err != nil {
				return nil
			}
			return hs
		},
		ListLinkableNotes: func() []contracts.LinkableNote {
			snap := a.st.Snapshot()
			out := make([]contracts.LinkableNote, 0, len(snap.Notes))
			for _, n := range snap.Notes {
				if n.DeletedAt != nil {
					continue
				}
				out = append(out, contracts.LinkableNote{
					ID:         n.ID,
					Title:      noteDisplayTitle(n.Title, n.Excerpt),
					Excerpt:    n.Excerpt,
					FolderID:   n.FolderID,
					FolderPath: n.FolderPath,
					UpdatedAt:  n.UpdatedAt,
				})
			}
			return out
		},
		Templates: func() []contracts.TemplateSummary {
			snap := a.st.Snapshot()
			out := make([]contracts.TemplateSummary, 0, len(snap.Templates))
			for _, tpl := range snap.Templates {
				if tpl.DeletedAt != nil {
					continue
				}
				out = append(out, contracts.TemplateSummary{
					ID:          tpl.ID,
					Name:        tpl.Name,
					Icon:        tpl.Icon,
					Description: tpl.Description,
					Scope:       tpl.Scope,
				})
			}
			return out
		},
		OnInsertTemplate: func(templateID string) (json.RawMessage, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return nil, fmt.Errorf("noteops unavailable")
			}
			tpl, err := ops.GetTemplate(context.Background(), templateID)
			if err != nil {
				return nil, err
			}
			replacer := tiptap.TemplateVariableReplacer(time.Now())
			expanded, err := tiptap.ApplyTemplateReplacer(tpl.ContentJSON, replacer)
			if err != nil {
				return tpl.ContentJSON, nil
			}
			return json.RawMessage(expanded), nil
		},
		OnUploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			return a.uploadBlob(filename, mimeType, data)
		},
		OnFetchExternalImage: func(rawURL string) (*contracts.UploadedBlob, error) {
			snap := a.st.Snapshot()
			if !snap.DesktopSettings.AutoLocalizeImages {
				return nil, fmt.Errorf("外链图片自动本地化已在设置中关闭")
			}
			blobSvc := a.st.BlobService()
			if blobSvc == nil {
				return nil, fmt.Errorf("blob service unavailable")
			}
			res, err := blobSvc.FetchURL(context.Background(), rawURL)
			if err != nil {
				return nil, err
			}
			return &contracts.UploadedBlob{
				SHA256:    res.SHA256,
				URL:       res.URL,
				MimeType:  res.MimeType,
				SizeBytes: res.SizeBytes,
				Width:     res.Width,
				Height:    res.Height,
			}, nil
		},
		OnCreateWhiteboard: func() (string, string, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return "", "", fmt.Errorf("noteops unavailable")
			}
			wb, err := ops.CreateWhiteboard(context.Background(), noteops.CreateWhiteboardInput{
				Title:      "内嵌白板",
				IsEmbedded: model.FlexBool(true),
			})
			if err != nil {
				return "", "", err
			}
			_ = a.st.Refresh(context.Background())
			return wb.ID, wb.Title, nil
		},
		OnOpenWhiteboardModal: func(wbID string) {
			a.openWhiteboardModal(wbID)
		},
		GetWhiteboardSummary: func(wbID string) (*model.WhiteboardSummary, bool) {
			if wb, ok := a.st.FindWhiteboard(wbID); ok {
				cp := wb
				return &cp, true
			}
			ops := a.st.NoteOps()
			if ops != nil {
				if wb, err := ops.GetWhiteboard(context.Background(), wbID); err == nil && wb != nil {
					sum := wb.Summary()
					return &sum, true
				}
			}
			return nil, false
		},
		RenderEmbeddedWhiteboard: func(c *ui.Context, wbID string, height float32) {
			a.renderEmbeddedWhiteboardBlock(c, wbID, height)
		},
		Invalidate: a.st.Invalidate,
	}
}

func (a *App) buildQuickNoteEditorDeps() contracts.BlockEditorDeps {
	deps := a.buildEditorDeps()
	deps.OnOpenNoteLink = func(targetID, label, heading string) {
		a.handleOpenNoteLink(targetID, label, heading)
	}
	return deps
}

func (a *App) uploadBlob(_, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
	blobSvc := a.st.BlobService()
	if blobSvc == nil {
		return nil, fmt.Errorf("blob service unavailable")
	}
	res, err := blobSvc.Upload(context.Background(), mimeType, bytes.NewReader(data), nil, nil)
	if err != nil {
		return nil, err
	}
	return &contracts.UploadedBlob{
		SHA256:    res.SHA256,
		URL:       res.URL,
		MimeType:  res.MimeType,
		SizeBytes: res.SizeBytes,
		Width:     res.Width,
		Height:    res.Height,
	}, nil
}

func (a *App) handleOpenNoteLink(targetID, label, heading string) {
	id := strings.TrimSpace(targetID)
	if id != "" {
		if _, ok := a.st.FindNote(id); ok {
			a.noteScrollHeading = strings.TrimSpace(heading)
			a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: id})
			return
		}
	}
	// If unresolved, attempt title match or create the target note seamlessly.
	lbl := strings.TrimSpace(label)
	if lbl == "" {
		return
	}
	snap := a.st.Snapshot()
	for _, n := range snap.Notes {
		if strings.EqualFold(strings.TrimSpace(n.Title), lbl) {
			a.noteScrollHeading = strings.TrimSpace(heading)
			a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: n.ID})
			return
		}
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	var folderID *string
	if _, active := a.currentActiveNote(); active != nil && active.FolderID != nil {
		fid := *active.FolderID
		folderID = &fid
	}
	created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:    lbl,
		FolderID: folderID,
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "创建目标笔记失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.noteScrollHeading = strings.TrimSpace(heading)
	a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: created.ID})
}

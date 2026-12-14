package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/export"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
	"github.com/Lynrando/Mote/internal/ui/renderers"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
)

const noteAutosaveDebounce = 600 * time.Millisecond

type rowMenuTargetKind uint8

const (
	rowMenuNone rowMenuTargetKind = iota
	rowMenuFolder
	rowMenuNote
	rowMenuWhiteboard
	rowMenuCollection
)

type confirmDialogState struct {
	open         bool
	title        string
	description  string
	confirmLabel string
	destructive  bool
	onConfirm    func()
}

type docInfoData struct {
	title    string
	created  int64
	modified int64
	words    int
	chars    int
	size     int64
	location string
}

// MainMediaPreviewHooks binds the main desktop window's lazy in-app PDF preview WebView
// and zero-network inline audio controller WebView into App's BlockEditorDeps.
type MainMediaPreviewHooks struct {
	OnPreviewPDF   func(sha256, filename string, pageCount int) bool
	RenderPDFView  func(c *ui.Context, sha256 string) bool
	OnClosePDFView func()
	OnToggleAudio  func(sha256, filename string) bool
	OnSeekAudio    func(sha256 string, ratio float64)
	GetAudioState  func(sha256 string) contracts.InlineAudioState
	StopAll        func()
}

type wbPresentationChromeState struct {
	active        bool
	savedFocus    bool
	fromSplitPane bool
	handle        contracts.WhiteboardHandle
}

// App is Mote's 1:1 Mote pure-MyGo desktop application shell built strictly on
// internal/design, internal/theme, internal/assets, and internal/ui/*.
// It stores ZERO cross-frame ui.Element references.
type App struct {
	st       *state.AppState
	renderer *renderers.Renderer
	toaster  *design.Toaster

	mu           sync.Mutex
	closed       bool
	unsubChanges func()
	unsubRefresh func()

	// Route & navigation state
	route                  Route
	routeAtomic            atomic.Int32
	lastNavTarget          state.NavTarget
	settingsSection        string
	pendingSettingsSection string
	focusMode              bool
	globalHotkeyErr        string // guarded by a.mu

	// Onboarding hook state (used by onboarding_view.go)
	onboardingReplay    bool
	onboardingDismissed bool

	// Pluggable file-save and file-import handlers (for tests & native dialogs)
	saveFileFn             func(defaultName string, data []byte, filterName string, exts []string) (string, error)
	openImportFilesFn      func() ([]ImportFile, error)
	openImportFolderFn     func() (string, error)
	onOpenCreateCollection func(folderID *string)

	// --- Active Note Editor State & P0 Autosave/SSE Guard ---
	noteEditor            contracts.BlockEditorHandle
	peekEditor            contracts.BlockEditorHandle
	activeNoteID          string
	activeNote            *noteops.NoteDetail
	noteTitle             string
	noteLastSavedTitle    string
	noteLastSavedJSON     json.RawMessage
	notePendingTitle      string
	notePendingJSON       json.RawMessage
	noteSavingTitle       string
	noteSavingJSON        json.RawMessage
	noteDirty             bool
	noteSaving            bool
	noteSavingCount       int
	noteSaveTimer         *time.Timer
	noteExtVer            uint64
	noteContentVer        uint64
	notePendingFromEditor bool
	noteSaveDue           bool
	noteSaveTimerGen      uint64
	noteLastSavedVer      uint64
	noteEditorGate        editorAccessGate
	peekEditorGate        editorAccessGate
	qnEditorGate          editorAccessGate
	blankNoteCacheID      string
	blankNoteCacheVer     uint64
	blankNoteCacheExtVer  uint64
	blankNoteCacheEmpty   bool
	brokerActive          bool
	noteScrollHeading     string
	noteBacklinks         []noteops.BacklinkItem
	noteBacklinksID       string
	extReloadNote         *noteops.NoteDetail
	noteFocusRequest      bool
	noteFocusBodyRequest  bool
	ephemeralBlankNoteID  string
	ephemeralBlankWBID    string
	ephemeralBlankColID   string
	noteDetailCache       noteDetailLRU

	// Tracked background tasks (e.g. optimistic ephemeral blank note deletion), joined in Close().
	bgTasksMu     sync.Mutex
	bgTasksClosed bool
	bgTasksWG     sync.WaitGroup

	// Coalescing async worker for heavy broker/SSE change side effects.
	changeWorkerStarted   bool
	changeWorkerCancel    context.CancelFunc
	changeWorkerWake      chan struct{}
	changeWorkerWG        sync.WaitGroup
	changePendingReloadID string
	changePendingBacklink string
	changePendingComments string
	changePendingInval    bool
	changePendingSeq      uint64
	changeDoneSeq         uint64
	changeDoneCond        *sync.Cond

	// Serialized background queue for non-blocking note-switch saves (preserves write order
	// and read-your-writes via switchSaveLatest without stalling UI clicks on SQLite writes).
	switchSaveMu       sync.Mutex
	switchSaveCond     *sync.Cond
	switchSaveSeq      uint64
	switchSaveRunning  bool
	switchSaveActiveID string
	switchSaveQueue    []pendingSwitchSave
	switchSaveLatest   map[string]pendingSwitchSave
	switchSaveLastErr  error

	// --- Active Standalone & Embedded Whiteboards ---
	wbHandle           contracts.WhiteboardHandle
	wbID               string
	wbTitle            string
	wbTitleEscCanceled bool
	wbPinned           bool
	wbSavingCount      int
	embeddedWBs        map[string]contracts.WhiteboardHandle
	embeddedWBOrder    []string
	wbNoteEditors      map[string]contracts.BlockEditorHandle
	wbNoteEditorOrder  []string
	wbThumbCache       map[string]*ui.SVG
	wbThumbFailed      map[string]bool
	wbSummaryCacheVer  uint64
	wbSummaryCache     map[string]*model.WhiteboardSummary
	wbModalOpen        bool
	wbModalID          string
	wbModalTitle       string
	wbModalHandle      contracts.WhiteboardHandle
	lastClosingWBModal contracts.WhiteboardHandle

	// --- Sidebar State ---
	sidebarWidth                   float32
	sidebarPrefSynced              float32
	sidebarResizing                bool
	sidebarResizeStartX            float32
	sidebarResizeStartW            float32
	sidebarHoverOpen               bool
	sidebarSuppressHoverUntilLeave bool
	sidebarTriggerHovered          bool
	sidebarTriggerFocused          bool
	sidebarTriggerHitReady         bool
	sidebarTriggerRect             ui.Rect
	sidebarRenderingFloating       bool
	sidebarDragging                bool
	sidebarHoverCloseTimer         *time.Timer
	sidebarHoverCloseGen           uint64
	folderOpen                     map[string]bool
	selectedFolderID               string
	sbTreeFilter                   string // "" | "note" | "whiteboard" | "collection" | "favorites"
	localServerURL                 string // optional runtime local HTTP/MCP base URL (defaults to http://127.0.0.1:5230)
	wsIdx                          *workspaceIndex
	hiddenWsIdx                    *workspaceIndex
	colUI                          *collectionViewState
	frameSnap                      state.WorkspaceSnapshot
	framePrefs                     state.UIPrefs
	hasFrameSnap                   bool
	sbFilterMenuOpen               bool
	sbFilterMenuRect               ui.Rect
	sbAddMenuOpen                  bool
	sbAddMenuRect                  ui.Rect
	rowMenuKind                    rowMenuTargetKind
	rowMenuID                      string
	rowMenuTitle                   string
	rowMenuPinned                  bool
	rowMenuHasParent               bool
	rowMenuFromHome                bool
	rowMenuAnchorRect              ui.Rect
	inlineRenameKind               rowMenuTargetKind
	inlineRenameID                 string
	inlineRenameText               string
	inlineRenameFocus              bool
	inlineRenameHandle             ui.Handle
	inlineRenameFromHome           bool
	inlineCreateFolderActive       bool
	inlineCreateFolderParentID     *string
	inlineCreateFolderText         string
	inlineCreateFolderFocus        bool
	inlineCreateFolderHandle       ui.Handle

	// --- Topbar & DocMenu State ---
	topNewMenuOpen        bool
	topNewMenuRect        ui.Rect
	topNewAllowDir        bool
	colTopMoreOpen        bool
	colTopMoreRect        ui.Rect
	docMenuOpen           bool
	docMenuRect           ui.Rect
	docMenuSubWidth       bool
	docMenuWidthRow       ui.Rect
	docMenuSubShare       bool
	docMenuShareRow       ui.Rect
	noteTplSubOpen        bool
	noteTplSubSource      string // "sb" | "tb" | "folder" | "blank"
	noteTplSubRect        ui.Rect
	noteTplSubFolderID    *string
	noteTplActionID       string
	noteTplActionRect     ui.Rect
	folderMoreSubOpen     bool
	folderMoreSubSource   string // "sb-folder" | "home-folder"
	folderMoreSubRect     ui.Rect
	folderMoreSubFolderID string
	tplSaveTimer          *time.Timer

	// --- Version History Slide-Over Drawer ---
	historyOpen             bool
	historyNoteID           string
	historyList             []noteops.NoteRevisionSummary
	historySelectedID       string
	historyScrollToSelected bool
	historyFocusDrawer      bool
	historyDetail           *noteops.NoteRevisionDetail
	historyPreviewEditor    contracts.BlockEditorHandle
	historyPreviewVer       uint64
	historyBannerPressed    bool

	// --- Structured Comments & 320pt Right-Side Comments Drawer ---
	commentsDrawerOpen      bool
	commentsDrawerTab       string
	activeNoteComments      []model.CommentThread
	activeNoteCommentsID    string
	peekNoteComments        []model.CommentThread
	peekNoteCommentsID      string
	noteCommentsVer         uint64
	activeCommentThreadID   string
	hoveredDrawerCommentID  string
	pageCommentComposerOpen bool
	pageCommentNoteID       string
	pageCommentDraft        string
	pageCommentFocus        bool
	pageReplyOpenID         string
	pageReplyDraft          string
	pageReplyFocus          bool
	drawerNewCommentDraft   string
	drawerReplyDrafts       map[string]*string
	drawerEditMsgID         string
	drawerEditMsgDraft      string
	drawerEditMsgFocus      bool
	tbCommentsBtnPressed    bool

	// --- On-Demand Sandboxed HTML Block & Media Preview Renderers (bound by main desktop window) ---
	htmlRendererMu         sync.RWMutex
	mainHTMLRenderer       func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool
	mainHTMLStateRenderer  func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
	mainHTMLSnapshotLookup func(htmlHash [32]byte, dark bool) *ui.Bitmap
	mainMediaMu            sync.RWMutex
	mainMediaPreview       MainMediaPreviewHooks

	// --- Command & Search Dialog (⌘K / ⌘J) ---
	searchOpen             bool
	searchQuery            string
	searchLastQuery        string
	searchIndex            int
	searchFocus            bool
	searchInputHandle      ui.Handle
	searchScrollToSelected bool
	searchScroll           ui.ScrollState
	searchCacheValid       bool
	searchCacheQuery       string
	searchCacheSnapVer     uint64
	searchCacheNotesVer    uint64
	searchCacheWBsVer      uint64
	searchCacheIncHidden   bool
	searchCachePrefsVer    uint64
	searchCacheRoute       Route
	searchCacheActiveID    string
	searchCacheTheme       string
	searchCacheSidebarCol  bool
	searchCacheHomeNoteID  string
	searchCacheRecentIDs   []string
	searchCacheRecentKey   string
	searchCacheAsyncGen    uint64
	searchCacheItems       []searchItem
	searchCacheTruncated   bool
	searchCacheErr         string
	searchHeadingLRU       searchHeadingLRU
	searchAsyncTyped       bool
	searchAsyncActive      atomic.Bool
	searchAsyncMu          sync.Mutex
	searchAsyncClosed      bool
	searchAsyncGen         uint64
	searchAsyncTimer       *time.Timer
	searchAsyncCancel      context.CancelFunc
	searchAsyncHasPending  bool
	searchAsyncPendingKey  searchAsyncKey
	searchAsyncRes         *searchAsyncPayload
	searchAsyncWG          sync.WaitGroup

	// --- Toast Esc Dismissal Tracking (UI-thread only) ---
	toastDismissed int
	lastToastCount int

	// --- Clean Design-System Dialogs ---
	confirmDlg           confirmDialogState
	createFolderOpen     bool
	createFolderParentID *string
	createFolderName     string
	createFolderFocus    bool
	createFolderHidden   bool
	renameDlgOpen        bool
	renameDlgKind        rowMenuTargetKind
	renameDlgID          string
	renameDlgText        string
	renameDlgFocus       bool
	renameDlgHandle      ui.Handle
	moveDlgOpen          bool
	moveDlgKind          state.DocKind
	moveDlgID            string
	moveDlgQuery         string
	moveDlgSelectedIdx   int
	moveDlgScrollToSel   bool
	moveDlgFocus         bool
	docInfoOpen          bool
	docInfo              docInfoData
	shortcutsOpen        bool

	// --- Floating Quick Note Window State ---
	qnToaster            *design.Toaster
	qnEditor             contracts.BlockEditorHandle
	qnTitle              string
	qnPlainText          string
	qnTags               []string
	qnTagDraft           string
	qnTagEditing         bool
	qnTagFocus           bool
	qnTagSuggestIdx      int
	qnTagAnchorRect      ui.Rect
	qnDestKind           qnDestKind
	qnDestID             string
	qnDestMenuOpen       bool
	qnDestMenuRect       ui.Rect
	qnDestQuery          string
	qnDestSelectedIdx    int
	qnDestScrollToSel    bool
	qnDestFocus          bool
	qnPinned             bool
	qnPinToDesktopOnSave bool
	qnDraftSeq           uint64
	qnFocusTitle         bool
	qnFocusBody          bool
	qnCloseFn            func()
	onPinNoteToDesktop   func(noteID string)
	pinnedSessions       map[*PinnedNoteSession]struct{}
	externalMDSessions   map[*ExternalMDSession]struct{}

	// --- Side-by-Side Split View & Full-Bleed Canvas Presentation State ---
	split  splitViewState
	wbPres wbPresentationChromeState
}

// NewApp constructs a Mote desktop shell App bound to st.
func NewApp(st *state.AppState) *App {
	if st == nil {
		st = state.New(state.Deps{})
	}
	prefs := st.Prefs()
	initSB := prefs.SidebarWidth
	if initSB <= 0 {
		initSB = state.DefaultSidebarWidth
	}
	initSB = clampSidebarWidthForWindow(initSB, 0)

	a := &App{
		st:                 st,
		renderer:           renderers.New(),
		toaster:            design.NewToaster(),
		qnToaster:          design.NewToaster(),
		route:              RouteHome,
		settingsSection:    "appearance",
		sidebarWidth:       initSB,
		sidebarPrefSynced:  prefs.SidebarWidth,
		folderOpen:         make(map[string]bool),
		embeddedWBs:        make(map[string]contracts.WhiteboardHandle),
		wbNoteEditors:      make(map[string]contracts.BlockEditorHandle),
		wbThumbCache:       make(map[string]*ui.SVG),
		wbThumbFailed:      make(map[string]bool),
		pinnedSessions:     make(map[*PinnedNoteSession]struct{}),
		externalMDSessions: make(map[*ExternalMDSession]struct{}),
		split:              splitViewState{ratio: defaultSplitRatio},
	}
	a.routeAtomic.Store(int32(RouteHome))
	for _, fid := range prefs.ExpandedFolderIDs {
		if id := strings.TrimSpace(fid); id != "" {
			a.folderOpen[id] = true
		}
	}
	a.noteEditor = editor.New(a.buildEditorDeps())
	a.qnFocusBody = true
	a.loadQuickNoteDraft()
	a.unsubChanges = st.SubscribeChanges(a.onWorkspaceChangeEvent)
	st.SetOnPrefsSaveError(func(err error) {
		if err != nil && !a.isClosed() {
			a.ToastError("Failed to save preferences", err.Error())
		}
	})
	a.unsubRefresh = st.AddRefreshListener(func(snap state.WorkspaceSnapshot) {
		a.reconcileHiddenPinnedSessions(snap)
	})
	return a
}

// State returns the underlying AppState.
func (a *App) State() *state.AppState { return a.st }

// ensurePeekEditor lazily constructs the side-peek / template BlockEditor on first use.
func (a *App) ensurePeekEditor() contracts.BlockEditorHandle {
	if a.peekEditor == nil {
		a.peekEditor = editor.New(a.buildEditorDeps())
	}
	return a.peekEditor
}

// ensureHistoryPreviewEditor lazily constructs the read-only version-history preview editor on first use.
func (a *App) ensureHistoryPreviewEditor() contracts.BlockEditorHandle {
	if a.historyPreviewEditor == nil {
		histDeps := a.buildEditorDeps()
		if baseHTML := histDeps.RenderHTMLBlock; baseHTML != nil {
			histDeps.RenderHTMLBlock = func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
				return baseHTML(c, slotKey+":history", rawHTML, width, dark)
			}
		}
		if baseHTMLState := histDeps.RenderHTMLBlockState; baseHTMLState != nil {
			histDeps.RenderHTMLBlockState = func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, _ func(nextStateJSON string)) bool {
				return baseHTMLState(c, slotKey+":history", rawHTML, stateJSON, width, dark, nil)
			}
		}
		a.historyPreviewEditor = editor.New(histDeps)
	}
	return a.historyPreviewEditor
}

func (a *App) spawnBackgroundTask(fn func()) bool {
	a.bgTasksMu.Lock()
	if a.bgTasksClosed {
		a.bgTasksMu.Unlock()
		return false
	}
	a.bgTasksWG.Add(1)
	a.bgTasksMu.Unlock()
	go func() {
		defer a.bgTasksWG.Done()
		fn()
	}()
	return true
}

func (a *App) waitBackgroundTasks() {
	a.bgTasksWG.Wait()
}

func (a *App) closeBackgroundTasks() {
	a.bgTasksMu.Lock()
	a.bgTasksClosed = true
	a.bgTasksMu.Unlock()
	a.bgTasksWG.Wait()
}

// clearNavAndEmbedCaches drops cached navigation details, embedded whiteboard canvases,
// expanded canvas note editors, thumbnail SVG caches, command-search caches, frame snapshot,
// blob status caches, and transient per-App auxiliary map entries (used on workspace switch and Close).
func (a *App) clearNavAndEmbedCaches() {
	a.cancelAsyncSearch(true)

	a.mu.Lock()
	closing := a.closed
	var embedded []contracts.WhiteboardHandle
	if len(a.embeddedWBs) > 0 {
		embedded = make([]contracts.WhiteboardHandle, 0, len(a.embeddedWBs))
		for _, h := range a.embeddedWBs {
			if h != nil {
				embedded = append(embedded, h)
			}
		}
		clear(a.embeddedWBs)
	}
	a.embeddedWBOrder = nil
	var noteEditors []contracts.BlockEditorHandle
	if len(a.wbNoteEditors) > 0 {
		noteEditors = make([]contracts.BlockEditorHandle, 0, len(a.wbNoteEditors))
		for _, ed := range a.wbNoteEditors {
			if ed != nil {
				noteEditors = append(noteEditors, ed)
			}
		}
		clear(a.wbNoteEditors)
	}
	a.wbNoteEditorOrder = nil
	a.lastClosingWBModal = nil
	clear(a.wbThumbCache)
	clear(a.wbThumbFailed)
	clear(a.wbSummaryCache)
	a.searchCacheValid = false
	a.searchCacheQuery = ""
	a.searchCacheItems = nil
	a.searchCacheRecentIDs = nil
	a.searchCacheRecentKey = ""
	a.searchCacheHomeNoteID = ""
	a.searchCacheTruncated = false
	a.searchCacheErr = ""
	a.searchCacheAsyncGen = 0
	a.frameSnap = state.WorkspaceSnapshot{}
	a.hasFrameSnap = false
	a.mu.Unlock()

	if !closing {
		for _, h := range embedded {
			h.FlushSaveAsync()
		}
		for _, ed := range noteEditors {
			ed.Flush()
		}
	}

	a.noteDetailCache.clear()
	a.searchHeadingLRU.clear()
	a.clearNoteBlobStatusCache()

	commentsExtraMu.Lock()
	delete(commentsExtraMap, a)
	commentsExtraMu.Unlock()

	failedSwitchSavesMu.Lock()
	delete(failedSwitchSavesMap, a)
	failedSwitchSavesMu.Unlock()

	tplFlushPendingMu.Lock()
	delete(tplFlushPendingMap, a)
	tplFlushPendingMu.Unlock()
}

// Toaster returns the global Mote Sonner-style Toaster mounted at the window root.
func (a *App) Toaster() *design.Toaster { return a.toaster }

// SetGlobalHotkeyError stores (or clears) the trimmed global hotkey registration error and invalidates the UI.
func (a *App) SetGlobalHotkeyError(msg string) {
	trimmed := strings.TrimSpace(msg)
	a.mu.Lock()
	a.globalHotkeyErr = trimmed
	a.mu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

// GlobalHotkeyError returns the latest global hotkey registration error message, if any.
func (a *App) GlobalHotkeyError() string {
	a.mu.Lock()
	msg := a.globalHotkeyErr
	a.mu.Unlock()
	return msg
}

// ToastSuccess pushes a success notification toast.
func (a *App) ToastSuccess(title string, desc ...string) {
	t := design.NewToast(design.ToastSuccess, title)
	if len(desc) > 0 && strings.TrimSpace(desc[0]) != "" {
		t.Description(desc[0])
	}
	a.toaster.Show(t)
	a.st.Invalidate()
}

// ToastError pushes an error notification toast.
func (a *App) ToastError(title string, desc ...string) {
	t := design.NewToast(design.ToastError, title)
	if len(desc) > 0 && strings.TrimSpace(desc[0]) != "" {
		t.Description(desc[0])
	}
	a.toaster.Show(t)
	a.st.Invalidate()
}

// ToastInfo pushes an informational notification toast.
func (a *App) ToastInfo(title string, desc ...string) {
	t := design.NewToast(design.ToastInfo, title)
	if len(desc) > 0 && strings.TrimSpace(desc[0]) != "" {
		t.Description(desc[0])
	}
	a.toaster.Show(t)
	a.st.Invalidate()
}

// ToastUndo pushes an actionable toast with a one-click "Undo" button.
func (a *App) ToastUndo(title string, undoFn func()) {
	t := design.NewToast(design.ToastInfo, title)
	if undoFn != nil {
		t.Action("Undo", undoFn)
	}
	a.toaster.Show(t)
	a.st.Invalidate()
}

// SetQuickNoteCloser sets the callback invoked when QuickNoteView closes/hides.
func (a *App) SetQuickNoteCloser(fn func()) {
	a.mu.Lock()
	a.qnCloseFn = fn
	a.mu.Unlock()
}

// SetOnPinNoteToDesktop registers a callback invoked when the user clicks "Pin to desktop"
// from Quick Note, Note Topbar, Document menu, Sidebar, or Home cards.
func (a *App) SetOnPinNoteToDesktop(fn func(noteID string)) {
	a.mu.Lock()
	a.onPinNoteToDesktop = fn
	a.mu.Unlock()
}

// PinNoteToDesktop flushes any pending edits for noteID in the main editor and opens
// (or focuses) noteID in an independent always-on-top desktop sticky window.
func (a *App) PinNoteToDesktop(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	if _, isHidden := a.st.FindHiddenNote(id); isHidden {
		a.ToastInfo("Hidden notes cannot be pinned to desktop")
		return
	}
	a.clearEphemeralBlankNote(id)
	if a.activeNoteID == id {
		a.flushActiveNote()
	}
	a.mu.Lock()
	pinFn := a.onPinNoteToDesktop
	a.mu.Unlock()
	if pinFn != nil {
		pinFn(id)
		return
	}
	a.ToastInfo("Desktop pinning unavailable")
}

// IsNotePinnedToDesktop reports whether noteID currently has an open floating desktop sticky window.
func (a *App) IsNotePinnedToDesktop(noteID string) bool {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for s := range a.pinnedSessions {
		if s != nil && s.noteID == id {
			return true
		}
	}
	return false
}

// UnpinNoteFromDesktop flushes and closes the floating desktop sticky window for noteID, if open.
func (a *App) UnpinNoteFromDesktop(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	var target *PinnedNoteSession
	a.mu.Lock()
	for s := range a.pinnedSessions {
		if s != nil && s.noteID == id {
			target = s
			break
		}
	}
	a.mu.Unlock()
	if target == nil {
		return
	}
	target.Flush()
	if target.hooks.CloseWindow != nil {
		target.hooks.CloseWindow()
	} else {
		target.Close()
	}
	a.st.Invalidate()
}

func (a *App) clearEphemeralBlankNote(noteID string) {
	a.mu.Lock()
	if noteID == "" || a.ephemeralBlankNoteID == noteID {
		a.ephemeralBlankNoteID = ""
	}
	a.mu.Unlock()
}

// FocusPinnedNoteInMain brings noteID to the foreground in the main Mote shell,
// exiting Settings/menus and reloading the latest persisted content if already open.
func (a *App) FocusPinnedNoteInMain(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	if _, isHidden := a.st.FindHiddenNote(id); isHidden {
		a.ToastInfo("This note is in Hidden", fmt.Sprintf("Open Hidden (%s) to view it.", design.FormatShortcut("⌘⇧H")))
		return
	}
	a.closeAllMenus()
	if a.route == RouteHidden {
		a.resetHiddenViewState()
	}
	if a.route == RouteSettings {
		a.CloseSettings()
	}
	cur := a.st.History().Current()
	if cur.Kind == state.NavNote && cur.ID == id {
		a.mu.Lock()
		dirty := a.noteDirty || a.noteSaving || a.noteSavingCount > 0
		a.mu.Unlock()
		if !dirty {
			a.ensureNoteLoaded(id, true)
			a.noteExtVer++
		}
		a.setRoute(RouteNote)
		a.st.Invalidate()
		return
	}
	a.OpenNote(id)
}

func (a *App) registerPinnedSession(s *PinnedNoteSession) {
	if s == nil {
		return
	}
	a.mu.Lock()
	if a.pinnedSessions == nil {
		a.pinnedSessions = make(map[*PinnedNoteSession]struct{})
	}
	a.pinnedSessions[s] = struct{}{}
	a.mu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) unregisterPinnedSession(s *PinnedNoteSession) {
	if s == nil {
		return
	}
	a.mu.Lock()
	delete(a.pinnedSessions, s)
	a.mu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) snapshotPinnedSessions() []*PinnedNoteSession {
	a.mu.Lock()
	out := make([]*PinnedNoteSession, 0, len(a.pinnedSessions))
	for s := range a.pinnedSessions {
		out = append(out, s)
	}
	a.mu.Unlock()
	return out
}

// reconcileHiddenPinnedSessions immediately unpins any floating pinned note window
// whose note became hidden or effectively hidden (e.g. via CLI, MCP, or Sync), even
// when that pinned window is currently hidden and not rendering frames.
func (a *App) reconcileHiddenPinnedSessions(snap state.WorkspaceSnapshot) {
	if a.isClosed() || (len(snap.HiddenNotes) == 0 && len(snap.DeletedHiddenNotes) == 0) {
		return
	}
	sessions := a.snapshotPinnedSessions()
	if len(sessions) == 0 {
		return
	}
	var hiddenIDs map[string]struct{}
	if len(sessions)*(len(snap.HiddenNotes)+len(snap.DeletedHiddenNotes)) > 64 {
		hiddenIDs = make(map[string]struct{}, len(snap.HiddenNotes)+len(snap.DeletedHiddenNotes))
		for _, n := range snap.HiddenNotes {
			hiddenIDs[n.ID] = struct{}{}
		}
		for _, n := range snap.DeletedHiddenNotes {
			hiddenIDs[n.ID] = struct{}{}
		}
	}
	isNoteHidden := func(id string) bool {
		if hiddenIDs != nil {
			_, ok := hiddenIDs[id]
			return ok
		}
		for _, n := range snap.HiddenNotes {
			if n.ID == id {
				return true
			}
		}
		for _, n := range snap.DeletedHiddenNotes {
			if n.ID == id {
				return true
			}
		}
		return false
	}
	for _, sess := range sessions {
		if sess == nil || sess.noteID == "" {
			continue
		}
		if isNoteHidden(sess.noteID) {
			a.UnpinNoteFromDesktop(sess.noteID)
		}
	}
}

func (a *App) registerExternalMDSession(s *ExternalMDSession) {
	if s == nil {
		return
	}
	a.mu.Lock()
	if a.externalMDSessions == nil {
		a.externalMDSessions = make(map[*ExternalMDSession]struct{})
	}
	a.externalMDSessions[s] = struct{}{}
	a.mu.Unlock()
}

func (a *App) unregisterExternalMDSession(s *ExternalMDSession) {
	if s == nil {
		return
	}
	a.mu.Lock()
	delete(a.externalMDSessions, s)
	a.mu.Unlock()
}

func (a *App) snapshotExternalMDSessions() []*ExternalMDSession {
	a.mu.Lock()
	out := make([]*ExternalMDSession, 0, len(a.externalMDSessions))
	for s := range a.externalMDSessions {
		out = append(out, s)
	}
	a.mu.Unlock()
	return out
}

// PrepareQuickNoteForOpen refreshes focus and clears transient menus whenever the floating
// Quick Note window is revealed via hotkey or menu bar.
func (a *App) PrepareQuickNoteForOpen() {
	a.qnDestMenuOpen = false
	a.qnTagEditing = false
	a.qnTagFocus = false
	a.qnFocusTitle = false
	a.qnFocusBody = true
	a.st.Invalidate()
}

// SetSaveFileFunc overrides the native Save dialog handler (useful in tests).
func (a *App) SetSaveFileFunc(fn func(defaultName string, data []byte, filterName string, exts []string) (string, error)) {
	a.mu.Lock()
	a.saveFileFn = fn
	a.mu.Unlock()
}

// SetOpenImportFilesFunc overrides the native Open dialog handler (useful in tests).
func (a *App) SetOpenImportFilesFunc(fn func() ([]ImportFile, error)) {
	a.mu.Lock()
	a.openImportFilesFn = fn
	a.mu.Unlock()
}

// SetOpenImportFolderFunc overrides the native Open directory picker for folder imports (useful in tests).
func (a *App) SetOpenImportFolderFunc(fn func() (string, error)) {
	a.mu.Lock()
	a.openImportFolderFn = fn
	a.mu.Unlock()
}

// Close flushes active work and releases timers and subscriptions.
func (a *App) Close() {
	a.mu.Lock()
	alreadyClosed := a.closed
	a.mu.Unlock()
	if alreadyClosed {
		return
	}
	_ = a.flushAllWithErr(false)
	a.resetHiddenViewState()
	for _, s := range a.snapshotPinnedSessions() {
		s.Close()
	}
	for _, s := range a.snapshotExternalMDSessions() {
		s.Close()
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	unsub := a.unsubChanges
	a.unsubChanges = nil
	unsubRefresh := a.unsubRefresh
	a.unsubRefresh = nil
	changeCancel := a.changeWorkerCancel
	a.changeWorkerCancel = nil
	hasChangeWorker := a.changeWorkerStarted
	if a.changeDoneCond != nil {
		a.changeDoneCond.Broadcast()
	}
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	a.noteSaveDue = false
	a.notePendingFromEditor = false
	a.noteSaveTimerGen++
	if a.tplSaveTimer != nil {
		a.tplSaveTimer.Stop()
		a.tplSaveTimer = nil
	}
	if a.split.noteSaveTimer != nil {
		a.split.noteSaveTimer.Stop()
		a.split.noteSaveTimer = nil
	}
	a.split.noteSaveDue = false
	a.split.noteSaveTimerGen++
	if a.sidebarHoverCloseTimer != nil {
		a.sidebarHoverCloseTimer.Stop()
		a.sidebarHoverCloseTimer = nil
	}
	a.sidebarHoverCloseGen++
	a.sidebarHoverOpen = false
	if a.qnToaster != nil {
		a.qnToaster.DismissWhere(func(design.ToastTone, string) bool { return true })
		a.qnToaster = nil
	}
	a.mu.Unlock()
	a.StopMainMediaPreview()
	if unsub != nil {
		unsub()
	}
	if unsubRefresh != nil {
		unsubRefresh()
	}
	if changeCancel != nil {
		changeCancel()
	}
	if hasChangeWorker {
		a.changeWorkerWG.Wait()
	}
	a.closeAsyncSearch()
	a.closeBackgroundTasks()
	a.clearNavAndEmbedCaches()
	syncCtrlMu.Lock()
	delete(syncCtrlMap, a)
	syncCtrlMu.Unlock()
	updateStateMu.Lock()
	delete(updateStateMap, a)
	updateStateMu.Unlock()
	workspaceCoordMu.Lock()
	delete(workspaceCoordMap, a)
	workspaceCoordMu.Unlock()
	cleanupNoteTagsState(a)
	cleanupHiddenState(a)
	cleanupVaultSwitcherState(a)
	cleanupDeepLinkState(a)
	cleanupGraphState(a)
	cleanupQuickNoteDraftSync(a)
	a.stopPeekSaveTimer(a.colUI)
	cleanupTemplateBodySaveState(a)
	homeViewStates.Delete(a)
	sidebarViewStates.Delete(a)
	historyDrawerStates.Delete(a)
	syncCtrlMu.Lock()
	delete(syncCtrlMap, a)
	syncCtrlMu.Unlock()
	onboardingStateMu.Lock()
	delete(onboardingStateMap, a)
	onboardingStateMu.Unlock()
	settingsStateMu.Lock()
	delete(settingsStateMap, a)
	settingsStateMu.Unlock()
	wbModalTitleMu.Lock()
	delete(wbModalTitleMap, a)
	wbModalTitleMu.Unlock()
	linksPanelMu.Lock()
	delete(linksPanelByApp, a)
	linksPanelMu.Unlock()
	noteViewHooksMu.Lock()
	delete(noteViewHookMap, a)
	noteViewHooksMu.Unlock()
	shellMetricsMu.Lock()
	delete(shellMetricsBy, a)
	shellMetricsMu.Unlock()
}

// FlushAll synchronously persists pending edits in the active note, pinned windows, and whiteboards.
func (a *App) FlushAll() {
	_ = a.flushAllWithErr(true)
}

func (a *App) flushAllWithErr(reloadComments bool) error {
	var firstErr error
	recordErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	recordErr(a.flushActiveNoteWithOptions(reloadComments))
	recordErr(a.drainPendingSwitchSaves(""))
	recordErr(a.FlushSplitView())
	if !a.flushPeekNote() {
		recordErr(fmt.Errorf("failed to save side-peek note"))
	}
	if !a.flushTemplateEditor() {
		recordErr(fmt.Errorf("failed to save template"))
	}
	a.persistQuickNoteDraft()
	for _, s := range a.snapshotPinnedSessions() {
		s.Flush()
	}
	// Whiteboard Canvas.FlushSave returns errors without invoking onError internally,
	// so explicit callers own emitting a single ToastError per failing board.
	if a.wbHandle != nil {
		if err := a.wbHandle.FlushSave(); err != nil {
			a.ToastError("Save failed", err.Error())
			recordErr(err)
		}
	}
	if a.wbModalHandle != nil {
		if err := a.wbModalHandle.FlushSave(); err != nil {
			a.ToastError("Save failed", err.Error())
			recordErr(err)
		}
	}
	a.mu.Lock()
	closingModal := a.lastClosingWBModal
	a.lastClosingWBModal = nil
	a.mu.Unlock()
	if closingModal != nil {
		if err := closingModal.FlushSave(); err != nil {
			a.ToastError("Save failed", err.Error())
			recordErr(err)
		}
	}
	a.waitBackgroundTasks()
	return firstErr
}

// CurrentTarget returns the active workspace NavTarget.
func (a *App) CurrentTarget() state.NavTarget {
	return a.st.History().Current()
}

// CurrentRoute returns the active top-level Route.
func (a *App) CurrentRoute() Route {
	return a.route
}

// FocusMode reports whether distraction-free Focus Mode is active.
func (a *App) FocusMode() bool { return a.focusMode }

// ToggleFocusMode toggles distraction-free Focus Mode.
func (a *App) ToggleFocusMode() {
	a.closeAllMenus()
	a.focusMode = !a.focusMode
	a.st.Invalidate()
}

const sidebarHoverCloseDelay = 220 * time.Millisecond

func (a *App) isSidebarHoverOpen() bool {
	a.mu.Lock()
	open := a.sidebarHoverOpen
	a.mu.Unlock()
	return open
}

func (a *App) isSidebarVisible(prefs state.UIPrefs) bool {
	return (!prefs.SidebarCollapsed || a.isSidebarHoverOpen()) && !a.focusMode
}

func (a *App) setSidebarHoverOpen(open bool) {
	a.mu.Lock()
	if a.sidebarHoverCloseTimer != nil {
		a.sidebarHoverCloseTimer.Stop()
		a.sidebarHoverCloseTimer = nil
	}
	a.sidebarHoverCloseGen++
	changed := a.sidebarHoverOpen != open
	a.sidebarHoverOpen = open
	a.mu.Unlock()
	if changed && a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) closeFloatingSidebar(suppressUntilLeave bool) {
	if suppressUntilLeave {
		a.sidebarSuppressHoverUntilLeave = true
	}
	a.setSidebarHoverOpen(false)
}

func (a *App) cancelSidebarHoverCloseTimer() {
	a.mu.Lock()
	if a.sidebarHoverCloseTimer != nil {
		a.sidebarHoverCloseTimer.Stop()
		a.sidebarHoverCloseTimer = nil
		a.sidebarHoverCloseGen++
	}
	a.mu.Unlock()
}

func (a *App) scheduleSidebarHoverClose() {
	a.mu.Lock()
	if !a.sidebarHoverOpen || a.sidebarHoverCloseTimer != nil || a.closed {
		a.mu.Unlock()
		return
	}
	a.sidebarHoverCloseGen++
	gen := a.sidebarHoverCloseGen
	a.sidebarHoverCloseTimer = time.AfterFunc(sidebarHoverCloseDelay, func() {
		a.mu.Lock()
		if a.closed || a.sidebarHoverCloseGen != gen {
			a.mu.Unlock()
			return
		}
		a.sidebarHoverCloseTimer = nil
		if !a.sidebarHoverOpen {
			a.mu.Unlock()
			return
		}
		a.sidebarHoverOpen = false
		st := a.st
		a.mu.Unlock()
		if st != nil {
			st.Invalidate()
		}
	})
	a.mu.Unlock()
}

func (a *App) sidebarHasActiveInteraction() bool {
	return a.sbAddMenuOpen ||
		a.sbFilterMenuOpen ||
		(a.rowMenuKind != rowMenuNone && !a.rowMenuFromHome) ||
		(a.noteTplSubOpen && a.noteTplSubSource == "sb") ||
		(a.folderMoreSubOpen && a.folderMoreSubSource == "sb-folder") ||
		(a.inlineRenameKind != rowMenuNone && !a.inlineRenameFromHome) ||
		a.inlineCreateFolderActive ||
		a.sidebarResizing ||
		a.sidebarDragging
}

// ToggleSidebar pins (docks) or collapses (returns to hover-floating) the left sidebar and persists UIPrefs.
func (a *App) ToggleSidebar() {
	prefs := a.st.Prefs()
	collapsing := !prefs.SidebarCollapsed
	a.closeFloatingSidebar(collapsing)
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.SidebarCollapsed = collapsing
		p.SidebarHoverDefaultV1 = true
	})
}

// SetThemeMode updates and persists the theme appearance (system/light/dark).
func (a *App) SetThemeMode(mode contracts.ThemeMode) {
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.ThemeMode = contracts.ParseThemeMode(string(mode))
	})
}

// ToggleDarkMode flips light <-> dark mode and persists UIPrefs.
func (a *App) ToggleDarkMode() {
	next := contracts.ThemeDark
	if theme.Dark() {
		next = contracts.ThemeLight
	}
	a.SetThemeMode(next)
}

// SetPageWidth sets the global default document column width ("standard" | "wide" | "full") and persists UIPrefs.
// Notes with their own saved width override in NotePageWidths keep their individual width.
func (a *App) SetPageWidth(width string) {
	norm := state.NormalizePageWidth(width)
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.PageWidth = norm
		switch norm {
		case state.PageWidthWide, state.PageWidthFull:
			p.PaperWidth = contracts.WidthWide
		default:
			p.PaperWidth = contracts.WidthStandard
		}
	})
}

// SetNotePageWidth sets the document column width ("standard" | "wide" | "full") for noteID only,
// leaving the global default PageWidth and all other notes unchanged.
func (a *App) SetNotePageWidth(noteID, width string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	norm := state.NormalizePageWidth(width)
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		if p.NotePageWidths == nil {
			p.NotePageWidths = make(map[string]string, 1)
		}
		if p.NotePageWidths[id] == norm {
			return
		}
		p.NotePageWidths[id] = norm
	})
}

// NotePageWidth returns the effective page width ("standard" | "wide" | "full") for noteID.
func (a *App) NotePageWidth(noteID string) string {
	return a.st.Prefs().PageWidthForNote(noteID)
}

func (a *App) pruneNotePageWidth(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	if _, ok := a.st.Prefs().NotePageWidths[id]; !ok {
		return
	}
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		delete(p.NotePageWidths, id)
	})
}

// SetLastCodeLanguage persists the most recently chosen non-Mermaid code block language.
func (a *App) SetLastCodeLanguage(lang string) {
	norm := tiptap.NormalizeCodeLanguage(lang)
	if norm == "" || norm == "mermaid" {
		return
	}
	if a.st.Prefs().LastCodeLanguage == norm {
		return
	}
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.LastCodeLanguage = norm
	})
}

// OpenCollection navigates to a specific Collection (Database) view.
func (a *App) OpenCollection(dbID string) {
	id := strings.TrimSpace(dbID)
	if id == "" {
		return
	}
	a.NavigateTo(state.NavTarget{Kind: state.NavDatabase, ID: id})
}

// OpenCreateCollectionDialog immediately creates a blank Collection in folderID and opens it.
func (a *App) OpenCreateCollectionDialog(folderID *string) {
	a.closeAllMenus()
	if a.onOpenCreateCollection != nil {
		a.onOpenCreateCollection(folderID)
		return
	}
	a.createInstantCollectionAndOpen(folderID)
}

// OpenSettings navigates to the full-page Settings view (RouteSettings).
func (a *App) OpenSettings() {
	a.closeAllMenus()
	if a.route == RouteHidden {
		a.resetHiddenViewState()
	}
	a.setRoute(RouteSettings)
	a.SyncInBackground()
	a.st.Invalidate()
}

// OpenSettingsSection navigates to Settings at the specified section key.
func (a *App) OpenSettingsSection(section string) {
	if s := strings.TrimSpace(section); s != "" {
		a.settingsSection = s
	}
	a.OpenSettings()
}

// SettingsSection returns the active Settings section key.
func (a *App) SettingsSection() string {
	if a.settingsSection == "" {
		return "appearance"
	}
	return a.settingsSection
}

// SetSettingsSection selects a Settings section key.
func (a *App) SetSettingsSection(section string) {
	if s := strings.TrimSpace(section); s != "" {
		a.settingsSection = s
		a.st.Invalidate()
	}
}

// CloseSettings leaves RouteSettings and returns to the active workspace route.
func (a *App) CloseSettings() {
	if a.route != RouteSettings {
		return
	}
	a.resetSettingsTransientUI()
	a.setRoute(routeForTarget(a.st.History().Current()))
	a.st.Invalidate()
}

// SettingsOpen reports whether RouteSettings is currently active.
// activeRouteScrolled reports whether the currently displayed primary route viewport has scrolled
// past the top resting position so the floating topbar progressive blur edge is mounted only when
// content actually passes beneath it (saving 12 Metal backdrop blur passes at rest).
func (a *App) activeRouteScrolled(prefs state.UIPrefs, target state.NavTarget) bool {
	switch a.route {
	case RouteNote:
		return a.noteEditor != nil && a.noteEditor.ScrollY() > 1
	case RouteCollection:
		cs := a.colState()
		if cs.viewScroll.Y > 1 {
			return true
		}
		for _, sc := range cs.boardColScroll {
			if sc != nil && sc.Y > 1 {
				return true
			}
		}
		return false
	case RouteSettings:
		return a.settingsUI().scroll.Y > 1
	case RouteHidden:
		return a.hiddenUI().scroll.Y > 1
	case RouteWhiteboard:
		return false
	default:
		hs := a.homeState()
		pinnedHome := prefs.HomeNoteID != "" && !hs.showAllBrowse && target.Kind != state.NavFolder && target.Kind != state.NavTag
		if pinnedHome {
			return a.noteEditor != nil && a.noteEditor.ScrollY() > 1
		}
		return hs.scroll.Y > 1
	}
}

func (a *App) SettingsOpen() bool { return a.route == RouteSettings }

// OpenCommandSearch opens the ⌘K / ⌘J Command & Search Palette.
func (a *App) OpenCommandSearch() {
	a.closeAllMenus()
	a.searchOpen = true
	a.searchQuery = ""
	a.searchLastQuery = ""
	a.searchIndex = 0
	a.searchFocus = true
	a.searchScrollToSelected = true
	a.st.Invalidate()
}

// CommandSearchOpen reports whether the Command & Search Palette is open.
func (a *App) CommandSearchOpen() bool { return a.searchOpen }

// OpenShortcuts opens the keyboard shortcuts dialog.
func (a *App) OpenShortcuts() {
	a.closeAllMenus()
	a.shortcutsOpen = true
	a.st.Invalidate()
}

// OpenHome navigates to the Home view.
func (a *App) OpenHome() {
	hs := a.homeState()
	a.selectedFolderID = ""
	hs.showAllBrowse = false
	hs.tab = homeTabAll
	a.NavigateTo(state.NavTarget{Kind: state.NavHome})
	a.st.Invalidate()
}

// OpenWorkspaceRoot navigates to the Workspace root gallery (All items, bypassing any pinned Home note).
func (a *App) OpenWorkspaceRoot() {
	hs := a.homeState()
	_ = a.flushActiveNoteForSwitch()
	hs.showAllBrowse = true
	a.selectedFolderID = ""
	a.NavigateTo(state.NavTarget{Kind: state.NavHome})
	hs.lastContextKey = string(state.NavHome) + ":"
	hs.tab = homeTabAll
	hs.exitBatchMode()
	hs.closeMenus()
	a.st.Invalidate()
}

// OpenHomeFavorites navigates to Home and activates the Favorites tab.
func (a *App) OpenHomeFavorites() {
	hs := a.homeState()
	hs.showAllBrowse = true
	a.selectedFolderID = ""
	a.NavigateTo(state.NavTarget{Kind: state.NavHome})
	hs.lastContextKey = string(state.NavHome) + ":"
	hs.tab = homeTabFavorites
	hs.exitBatchMode()
	hs.closeMenus()
	a.st.Invalidate()
}

// OpenFolder navigates to a folder view.
func (a *App) OpenFolder(folderID string) {
	a.selectedFolderID = folderID
	a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: folderID})
}

// OpenTags navigates to the dedicated Tags index / cloud view in the main content area.
func (a *App) OpenTags() {
	a.selectedFolderID = ""
	a.NavigateTo(state.NavTarget{Kind: state.NavTags})
}

// OpenTag navigates to the workspace view filtered by a single global tag.
func (a *App) OpenTag(tag string) {
	clean := strings.TrimSpace(strings.TrimLeft(tag, "#"))
	if clean == "" {
		a.OpenTags()
		return
	}
	a.selectedFolderID = ""
	a.NavigateTo(state.NavTarget{Kind: state.NavTag, ID: clean})
}

// HasAnyExpandedFolder reports whether at least one sidebar folder is currently expanded.
func (a *App) HasAnyExpandedFolder() bool {
	for _, open := range a.folderOpen {
		if open {
			return true
		}
	}
	return false
}

// CollapseAllFolders collapses every expanded folder in the sidebar and persists the state.
func (a *App) CollapseAllFolders() {
	if !a.HasAnyExpandedFolder() {
		return
	}
	clear(a.folderOpen)
	a.persistExpandedFolders()
	a.st.Invalidate()
}

// SetHomeNote pins noteID as the user's custom Home starting page, or clears it when empty.
func (a *App) SetHomeNote(noteID string) {
	clean := strings.TrimSpace(noteID)
	if err := a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeNoteID = clean
	}); err != nil {
		a.ToastError("Failed to update Home page", err.Error())
		return
	}
	a.homeState().showAllBrowse = false
	if clean != "" {
		a.ToastSuccess("Set as Home page")
	} else {
		a.ToastInfo("Removed from Home")
	}
	a.st.Invalidate()
}

// HomeNoteID returns the currently pinned custom Home note ID, if any.
func (a *App) HomeNoteID() string {
	if a.st == nil {
		return ""
	}
	return strings.TrimSpace(a.st.Prefs().HomeNoteID)
}

// SetLocalServerURL stores the active local HTTP base URL (e.g. "http://127.0.0.1:5230")
// displayed in the read-only Settings -> CLI & MCP reference tab.
func (a *App) SetLocalServerURL(rawURL string) {
	a.localServerURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
}

func (a *App) localMCPEndpoint() string {
	base := strings.TrimRight(strings.TrimSpace(a.localServerURL), "/")
	if base == "" {
		base = "http://127.0.0.1:5230"
	}
	return base + "/mcp"
}

// OpenNote navigates to a note document view.
func (a *App) OpenNote(noteID string) {
	a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: noteID})
}

// OpenWhiteboard navigates to a standalone whiteboard document view.
func (a *App) OpenWhiteboard(wbID string) {
	a.syncWhiteboardHeader(wbID)
	a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: wbID})
}

func routeForTarget(target state.NavTarget) Route {
	switch target.Kind {
	case state.NavFolder:
		return RouteFolder
	case state.NavNote:
		return RouteNote
	case state.NavWhiteboard:
		return RouteWhiteboard
	case state.NavDatabase:
		return RouteCollection
	case state.NavGraph:
		return RouteGraph
	default:
		return RouteHome
	}
}

// NavigateTo flushes active work and navigates to target.
func (a *App) NavigateTo(target state.NavTarget) {
	if target.Kind == "" {
		return
	}
	if target.Kind == state.NavWhiteboards {
		target = state.NavTarget{Kind: state.NavHome}
	}
	// Structural anti-leak guard: never route a hidden item into foreground NavHistory.
	// If the user is already inside unlocked Hidden Space (e.g. clicking a record in a hidden Collection),
	// keep navigation scoped inside RouteHidden instead of locking or leaking out.
	switch target.Kind {
	case state.NavNote:
		if _, isHidden := a.st.FindHiddenNote(target.ID); isHidden {
			if a.route == RouteHidden {
				a.openHiddenItem("note", target.ID)
				return
			}
			a.ToastInfo("This note is in Hidden", fmt.Sprintf("Open Hidden (%s) to view it.", design.FormatShortcut("⌘⇧H")))
			return
		}
	case state.NavFolder:
		if _, isHidden := a.st.FindHiddenFolder(target.ID); isHidden {
			if a.route == RouteHidden {
				a.openHiddenFolder(target.ID)
				return
			}
			a.ToastInfo("This folder is in Hidden", fmt.Sprintf("Open Hidden (%s) to view it.", design.FormatShortcut("⌘⇧H")))
			return
		}
	case state.NavWhiteboard:
		if _, isHidden := a.st.FindHiddenWhiteboard(target.ID); isHidden {
			if a.route == RouteHidden {
				a.openHiddenItem("whiteboard", target.ID)
				return
			}
			a.ToastInfo("This canvas is in Hidden", fmt.Sprintf("Open Hidden (%s) to view it.", design.FormatShortcut("⌘⇧H")))
			return
		}
	case state.NavDatabase:
		if _, isHidden := a.st.FindHiddenDatabase(target.ID); isHidden {
			if a.route == RouteHidden {
				a.openHiddenItem("collection", target.ID)
				return
			}
			a.ToastInfo("This collection is in Hidden", fmt.Sprintf("Open Hidden (%s) to view it.", design.FormatShortcut("⌘⇧H")))
			return
		}
	}
	wasOverlay := a.route == RouteSettings || a.route == RouteHidden
	if a.route == RouteHidden {
		a.resetHiddenViewState()
	}
	cur := a.st.History().Current()
	if cur.Equal(target) {
		if wasOverlay {
			a.setRoute(routeForTarget(target))
			a.st.Invalidate()
		}
		return
	}
	a.flushActiveWorkForNavigation()
	a.closeAllMenus()
	a.closeHistory()
	a.CloseCommentsDrawer()
	a.setRoute(routeForTarget(target))
	a.st.NavigateQuiet(target)
	a.syncAfterNav(target)
	a.st.Invalidate()
}

// NavigateBack flushes active work and steps backward in NavHistory.
func (a *App) NavigateBack() bool {
	if a.route == RouteHidden {
		if a.stepBackInsideHidden() {
			return true
		}
	}
	if !a.st.History().CanBack() {
		return false
	}
	if a.route == RouteHidden {
		a.resetHiddenViewState()
	}
	a.flushActiveWorkForNavigation()
	a.closeAllMenus()
	a.closeHistory()
	a.CloseCommentsDrawer()
	target, ok := a.st.NavigateBackQuiet()
	if ok {
		a.setRoute(routeForTarget(target))
		a.syncAfterNav(target)
		a.st.Invalidate()
	}
	return ok
}

// NavigateForward flushes active work and steps forward in NavHistory.
func (a *App) NavigateForward() bool {
	if !a.st.History().CanForward() {
		return false
	}
	if a.route == RouteHidden {
		a.resetHiddenViewState()
	}
	a.flushActiveWorkForNavigation()
	a.closeAllMenus()
	a.closeHistory()
	a.CloseCommentsDrawer()
	target, ok := a.st.NavigateForwardQuiet()
	if ok {
		a.setRoute(routeForTarget(target))
		a.syncAfterNav(target)
		a.st.Invalidate()
	}
	return ok
}

func (a *App) flushActiveWork() {
	a.flushActiveWorkOpts(false)
}

func (a *App) flushActiveWorkForNavigation() {
	a.flushActiveWorkOpts(true)
}

func (a *App) flushActiveWorkOpts(asyncNote bool) {
	flushNote := func() {
		if asyncNote {
			a.flushActiveNoteAsyncForSwitch()
		} else {
			_ = a.flushActiveNoteForSwitch()
		}
	}
	if a.route == RouteHidden {
		if hidNoteID, ok := a.isHiddenOpenNote(); ok && a.activeNoteID == hidNoteID {
			flushNote()
		}
		if hidWBID, ok := a.isHiddenOpenWhiteboard(); ok && a.wbID == hidWBID && a.wbHandle != nil {
			if asyncNote {
				a.wbHandle.FlushSaveAsync()
			} else {
				_ = a.wbHandle.FlushSave()
			}
		}
	} else {
		cur := a.st.History().Current()
		if cur.Kind == state.NavNote {
			flushNote()
			a.maybeCleanupEphemeralBlankNoteOpts(cur.ID, asyncNote)
		} else if cur.Kind == state.NavHome && a.activeNoteID != "" && a.activeNoteID == a.HomeNoteID() {
			flushNote()
		}
		if cur.Kind == state.NavWhiteboard {
			if a.wbHandle != nil {
				// Keep flush synchronous when leaving an ephemeral blank canvas so a pending first
				// draw commits and clears ephemeralBlankWBID before the cleanup check queries SQLite.
				if asyncNote && !a.isEphemeralBlankWhiteboard(cur.ID) {
					a.wbHandle.FlushSaveAsync()
				} else {
					_ = a.wbHandle.FlushSave()
				}
			}
			a.maybeCleanupEphemeralBlankWhiteboard(cur.ID)
		}
		if cur.Kind == state.NavDatabase {
			a.maybeCleanupEphemeralBlankCollection(cur.ID)
		}
	}
	_ = a.flushPeekNote()
	a.flushTemplateEditor()
}

func (a *App) isEphemeralBlankWhiteboard(wbID string) bool {
	if wbID == "" {
		return false
	}
	a.mu.Lock()
	match := a.ephemeralBlankWBID == wbID
	a.mu.Unlock()
	return match
}

func isNoteDetailEphemeralBlank(detail *noteops.NoteDetail) bool {
	if detail == nil {
		return false
	}
	if detail.DatabaseID != nil && strings.TrimSpace(*detail.DatabaseID) != "" {
		return false
	}
	if detail.Pinned || strings.TrimSpace(detail.Title) != "" || strings.TrimSpace(detail.PlainText) != "" || len(detail.Tags) > 0 {
		return false
	}
	return !hasQuickNoteRichContent(detail.ContentJSON)
}

func (a *App) clearActiveNoteIfMatches(noteID string) {
	a.mu.Lock()
	if a.activeNoteID == noteID {
		a.activeNoteID = ""
		a.activeNote = nil
		a.noteContentVer++
	}
	a.mu.Unlock()
}

func (a *App) maybeCleanupEphemeralBlankNote(noteID string) {
	a.maybeCleanupEphemeralBlankNoteOpts(noteID, true)
}

func (a *App) maybeCleanupEphemeralBlankNoteOpts(noteID string, async bool) {
	a.mu.Lock()
	ephID := a.ephemeralBlankNoteID
	dirty := a.noteDirty || a.noteSaving || a.noteSavingCount > 0
	title := strings.TrimSpace(a.noteTitle)
	activeSnap := a.activeNote
	if ephID == "" || ephID != noteID {
		a.mu.Unlock()
		return
	}
	a.ephemeralBlankNoteID = ""
	a.mu.Unlock()

	if dirty || title != "" || a.hasPendingSwitchSave(noteID) {
		return
	}
	if activeSnap != nil && activeSnap.ID == noteID && !isNoteDetailEphemeralBlank(activeSnap) {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if sum, ok := a.st.FindNote(noteID); ok {
		if (sum.DatabaseID != nil && strings.TrimSpace(*sum.DatabaseID) != "") ||
			sum.Pinned || strings.TrimSpace(sum.Title) != "" || len(sum.Tags) > 0 {
			return
		}
	}
	_, isHidden := a.st.FindHiddenNote(noteID)
	deleteIfBlank := func() bool {
		ctx := context.Background()
		detail, err := ops.GetNoteSkipMarkdown(ctx, noteID)
		if err != nil {
			return errors.Is(err, noteops.ErrNotFound)
		}
		if detail == nil || !isNoteDetailEphemeralBlank(detail) {
			return false
		}
		if threads, tErr := ops.ListComments(ctx, noteID, "all"); tErr == nil && len(threads) > 0 {
			return false
		}
		_, err = ops.DeleteNote(ctx, noteID, true)
		return err == nil
	}

	if async && !isHidden {
		// Optimistically remove the untouched visible draft so route navigation does not block on SQLite.
		a.clearActiveNoteIfMatches(noteID)
		a.noteDetailCache.delete(noteID)
		a.searchHeadingLRU.invalidateNote(noteID)
		a.pruneNotePageWidth(noteID)
		a.st.RemoveNoteLocal(noteID, 0)
		if a.spawnBackgroundTask(func() {
			if !deleteIfBlank() && !a.isClosed() {
				a.st.RefreshAsync()
			}
		}) {
			return
		}
		if !deleteIfBlank() && !a.isClosed() {
			_ = a.st.Refresh(context.Background())
		}
		return
	}

	if deleteIfBlank() {
		a.clearActiveNoteIfMatches(noteID)
		a.noteDetailCache.delete(noteID)
		a.searchHeadingLRU.invalidateNote(noteID)
		a.pruneNotePageWidth(noteID)
		_ = a.st.Refresh(context.Background())
	}
}

func isDefaultUntitled(s string) bool {
	t := strings.TrimSpace(s)
	return t == "" || t == "Untitled"
}

func whiteboardSceneHasElements(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}")) {
		return false
	}
	var probe struct {
		Elements []json.RawMessage `json:"elements"`
		Nodes    []json.RawMessage `json:"nodes"`
		Strokes  []json.RawMessage `json:"strokes"`
	}
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return true
	}
	return len(probe.Elements) > 0 || len(probe.Nodes) > 0 || len(probe.Strokes) > 0
}

func (a *App) ephemeralDraftIDs() (noteID, wbID, colID string) {
	a.mu.Lock()
	noteID = a.ephemeralBlankNoteID
	wbID = a.ephemeralBlankWBID
	colID = a.ephemeralBlankColID
	a.mu.Unlock()
	return noteID, wbID, colID
}

func (a *App) clearEphemeralBlankWhiteboard(wbID string) {
	if wbID == "" {
		return
	}
	a.mu.Lock()
	cleared := a.ephemeralBlankWBID == wbID
	if cleared {
		a.ephemeralBlankWBID = ""
	}
	a.mu.Unlock()
	if cleared && a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) clearEphemeralBlankCollection(dbID string) {
	if dbID == "" {
		return
	}
	a.mu.Lock()
	cleared := a.ephemeralBlankColID == dbID
	if cleared {
		a.ephemeralBlankColID = ""
	}
	a.mu.Unlock()
	if cleared && a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) maybeCleanupEphemeralBlankWhiteboard(wbID string) {
	a.mu.Lock()
	ephID := a.ephemeralBlankWBID
	saving := a.wbSavingCount > 0
	liveTitle := ""
	if a.wbID == wbID {
		liveTitle = a.wbTitle
	}
	if ephID == "" || ephID != wbID {
		a.mu.Unlock()
		return
	}
	a.ephemeralBlankWBID = ""
	a.mu.Unlock()

	if saving || !isDefaultUntitled(liveTitle) {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	ctx := context.Background()
	wb, err := ops.GetWhiteboard(ctx, wbID)
	if err != nil || wb == nil {
		return
	}
	if wb.IsEmbedded || wb.Pinned || wb.Hidden || !isDefaultUntitled(wb.Title) {
		return
	}
	if wb.ElementCount > 0 || len(wb.AttachedNoteIDs) > 0 || whiteboardSceneHasElements(wb.SceneJSON) {
		return
	}
	if _, err := ops.DeleteWhiteboard(ctx, wbID, true); err == nil {
		if a.wbID == wbID {
			a.wbID = ""
			a.wbTitle = ""
			a.wbPinned = false
		}
		_ = a.st.Refresh(ctx)
	}
}

func (a *App) maybeCleanupEphemeralBlankCollection(dbID string) {
	a.mu.Lock()
	ephID := a.ephemeralBlankColID
	if ephID == "" || ephID != dbID {
		a.mu.Unlock()
		return
	}
	a.ephemeralBlankColID = ""
	a.mu.Unlock()

	cs := a.colState()
	if cs.titleDBID == dbID && !isDefaultUntitled(cs.collectionTitle) {
		return
	}
	if sum, ok := a.st.FindDatabaseAny(dbID); ok && sum.HiddenAt != nil {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	ctx := context.Background()
	detail, err := ops.GetCollection(ctx, dbID)
	if err != nil || detail == nil {
		return
	}
	if detail.IsEmbedded || !isDefaultUntitled(detail.Name) ||
		strings.TrimSpace(detail.Icon) != "" || strings.TrimSpace(detail.Description) != "" ||
		!detail.ContentEnabled || detail.RecordCount > 0 || len(detail.Templates) > 0 {
		return
	}
	if len(detail.Views) != 1 || detail.Views[0].Name != "Table" || detail.Views[0].ViewType != "table" ||
		detail.Views[0].GroupBy != "" || len(detail.Views[0].Filters) > 0 || len(detail.Views[0].Sorts) > 0 {
		return
	}
	fj := strings.TrimSpace(detail.Views[0].FilterJSON)
	sj := strings.TrimSpace(detail.Views[0].SortJSON)
	if (fj != "" && fj != "{}") || (sj != "" && sj != "[]") {
		return
	}
	if len(detail.Properties) != 1 || detail.Properties[0].Name != "Tags" || detail.Properties[0].Type != "select" {
		return
	}
	if _, err := ops.DeleteDatabaseByID(ctx, dbID, true); err == nil {
		if cs.activeDBID == dbID {
			cs.activeDBID = ""
			cs.activeViewID = ""
		}
		if cs.titleDBID == dbID {
			cs.titleDBID = ""
			cs.collectionTitle = ""
			cs.lastSavedTitle = ""
		}
		_ = a.st.Refresh(ctx)
	}
}

func (a *App) persistExpandedFolders() {
	if a.st == nil {
		return
	}
	var ids []string
	for id, open := range a.folderOpen {
		if open && strings.TrimSpace(id) != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.ExpandedFolderIDs = ids
	})
}

func (a *App) expandFolderAncestors(folderID *string) {
	if folderID == nil || strings.TrimSpace(*folderID) == "" || a.st == nil {
		return
	}
	fid := strings.TrimSpace(*folderID)
	snap := a.st.Snapshot()
	changed := false
	for _, f := range folderBreadcrumbChainFromMap(a.workspaceIdx(snap).folderByID, fid) {
		if !a.folderOpen[f.ID] {
			a.folderOpen[f.ID] = true
			changed = true
		}
	}
	if !a.folderOpen[fid] {
		a.folderOpen[fid] = true
		changed = true
	}
	if changed {
		a.persistExpandedFolders()
	}
}

func (a *App) syncAfterNav(target state.NavTarget) {
	a.lastNavTarget = target
	cs := a.colState()
	if cs.peekNoteID != "" || cs.editingTemplateID != "" {
		a.flushPeekNote()
		a.flushTemplateEditor()
		cs.peekNoteID = ""
		cs.peekDBID = ""
		cs.peekLoadedID = ""
		cs.editingTemplateID = ""
		cs.tplEditDBID = ""
		cs.tplEditLoadedID = ""
	}
	switch target.Kind {
	case state.NavNote:
		if target.ID != "" {
			a.ensureNoteLoaded(target.ID, false)
			if _, active := a.currentActiveNote(); active != nil && active.ID == target.ID {
				a.expandFolderAncestors(active.FolderID)
			} else if sum, ok := a.st.FindNote(target.ID); ok {
				a.expandFolderAncestors(sum.FolderID)
			}
		}
	case state.NavWhiteboard:
		if target.ID != "" {
			a.syncWhiteboardHeader(target.ID)
			if wb, ok := a.st.FindWhiteboard(target.ID); ok {
				a.expandFolderAncestors(wb.FolderID)
			}
		}
	case state.NavFolder:
		a.selectedFolderID = target.ID
		fid := target.ID
		a.expandFolderAncestors(&fid)
	case state.NavDatabase:
		if id := strings.TrimSpace(target.ID); id != "" {
			_ = a.st.RecordRecentNote("col:" + id)
			if db, ok := a.st.FindDatabase(id); ok {
				a.expandFolderAncestors(db.FolderID)
			}
		}
	}
}

// --- P0 Autosave / SSE Self-Reload Race Protection ---

func (a *App) setRoute(r Route) {
	if r != RouteWhiteboard && a.wbPres.active && !a.wbPres.fromSplitPane {
		a.exitWhiteboardPresentationChromeIfActive()
	}
	a.route = r
	a.routeAtomic.Store(int32(r))
}

func (a *App) currentBrokerSeq() uint64 {
	if a == nil || a.st == nil {
		return 0
	}
	if b := a.st.Broker(); b != nil {
		return b.Seq()
	}
	return 0
}

func trimmedNoteJSON(raw json.RawMessage) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return tiptap.EmptyDocBytes()
	}
	return trimmed
}

func normalizedNoteJSON(raw json.RawMessage) []byte {
	trimmed := trimmedNoteJSON(raw)
	if norm, err := tiptap.NormalizeDocJSON(trimmed); err == nil && len(norm) > 0 {
		return bytes.TrimSpace(norm)
	}
	return trimmed
}

func sameNoteContent(detail *noteops.NoteDetail, title string, rawJSON json.RawMessage) bool {
	if detail == nil {
		return false
	}
	var freshNorm []byte
	return sameNoteContentWithNorm(detail.Title, trimmedNoteJSON(detail.ContentJSON), &freshNorm, title, rawJSON)
}

func sameNoteContentWithNorm(freshTitle string, freshTrim []byte, freshNorm *[]byte, title string, rawJSON json.RawMessage) bool {
	if strings.TrimSpace(freshTitle) != strings.TrimSpace(title) {
		return false
	}
	rawTrim := trimmedNoteJSON(rawJSON)
	if bytes.Equal(freshTrim, rawTrim) {
		return true
	}
	if *freshNorm == nil {
		*freshNorm = normalizedNoteJSON(freshTrim)
	}
	return bytes.Equal(*freshNorm, normalizedNoteJSON(rawTrim))
}

func (a *App) enqueueChangeWorkLocked(reloadID, backlinkID, commentsID string, alwaysInvalidate bool) {
	if a.closed {
		return
	}
	if reloadID != "" {
		a.changePendingReloadID = reloadID
	}
	if backlinkID != "" {
		a.changePendingBacklink = backlinkID
	}
	if commentsID != "" {
		a.changePendingComments = commentsID
	}
	if alwaysInvalidate {
		a.changePendingInval = true
	}
	if a.changePendingReloadID == "" && a.changePendingBacklink == "" && a.changePendingComments == "" && !a.changePendingInval {
		return
	}
	a.changePendingSeq++
	if !a.changeWorkerStarted {
		ctx, cancel := context.WithCancel(context.Background())
		wake := make(chan struct{}, 1)
		a.changeWorkerStarted = true
		a.changeWorkerCancel = cancel
		a.changeWorkerWake = wake
		a.changeWorkerWG.Add(1)
		go a.runChangeWorker(ctx, wake)
	}
	select {
	case a.changeWorkerWake <- struct{}{}:
	default:
	}
}

func (a *App) runChangeWorker(ctx context.Context, wake <-chan struct{}) {
	defer a.changeWorkerWG.Done()
	for {
		a.mu.Lock()
		if a.closed {
			a.changePendingReloadID = ""
			a.changePendingBacklink = ""
			a.changePendingComments = ""
			a.changePendingInval = false
			a.changeDoneSeq = a.changePendingSeq
			if a.changeDoneCond != nil {
				a.changeDoneCond.Broadcast()
			}
			a.mu.Unlock()
			return
		}
		reloadID := a.changePendingReloadID
		backlinkID := a.changePendingBacklink
		commentsID := a.changePendingComments
		alwaysInval := a.changePendingInval
		batchSeq := a.changePendingSeq
		hasWork := reloadID != "" || backlinkID != "" || commentsID != "" || alwaysInval
		var (
			lastSavedJSON, pendingJSON, savingJSON    json.RawMessage
			lastSavedTitle, pendingTitle, savingTitle string
			runReload                                 bool
		)
		if reloadID != "" && a.activeNoteID == reloadID && !a.noteDirty && !a.noteSaving && a.noteSavingCount == 0 {
			runReload = true
			lastSavedJSON = append(json.RawMessage(nil), a.noteLastSavedJSON...)
			lastSavedTitle = a.noteLastSavedTitle
			pendingJSON = append(json.RawMessage(nil), a.notePendingJSON...)
			pendingTitle = a.notePendingTitle
			savingJSON = append(json.RawMessage(nil), a.noteSavingJSON...)
			savingTitle = a.noteSavingTitle
		}
		if backlinkID != "" && (a.activeNoteID != backlinkID || Route(a.routeAtomic.Load()) != RouteNote) {
			backlinkID = ""
		}
		if commentsID != "" && a.activeNoteID != commentsID {
			commentsID = ""
		}
		a.changePendingReloadID = ""
		a.changePendingBacklink = ""
		a.changePendingComments = ""
		a.changePendingInval = false
		a.mu.Unlock()

		if !hasWork {
			select {
			case <-ctx.Done():
				return
			case <-wake:
				continue
			}
		}

		if ops := a.st.NoteOps(); ops != nil {
			if runReload && ctx.Err() == nil {
				a.maybeQueueExternalActiveNoteReload(ctx, ops, reloadID, lastSavedTitle, lastSavedJSON, pendingTitle, pendingJSON, savingTitle, savingJSON)
			}
			if backlinkID != "" && ctx.Err() == nil {
				if bl, err := ops.GetBacklinks(ctx, backlinkID); err == nil && bl != nil {
					a.mu.Lock()
					updated := !a.closed && a.activeNoteID == backlinkID
					if updated {
						a.noteBacklinks = bl.Backlinks
						a.noteBacklinksID = backlinkID
					}
					a.mu.Unlock()
					a.noteDetailCache.updateBacklinks(backlinkID, bl.Backlinks)
					if updated && !alwaysInval {
						a.st.Invalidate()
					}
				}
			}
		}
		if commentsID != "" && ctx.Err() == nil {
			a.reloadNoteComments(commentsID)
		}
		if alwaysInval && ctx.Err() == nil && !a.isClosed() {
			a.st.Invalidate()
		}

		a.mu.Lock()
		if batchSeq > a.changeDoneSeq {
			a.changeDoneSeq = batchSeq
		}
		if a.changeDoneCond != nil {
			a.changeDoneCond.Broadcast()
		}
		a.mu.Unlock()
	}
}

func (a *App) waitForChangeWorker() {
	a.mu.Lock()
	target := a.changePendingSeq
	if a.changeDoneCond == nil {
		a.changeDoneCond = sync.NewCond(&a.mu)
	}
	for !a.closed && a.changeDoneSeq < target {
		a.changeDoneCond.Wait()
	}
	a.mu.Unlock()
}

func (a *App) maybeQueueExternalActiveNoteReload(ctx context.Context, ops *noteops.Service, activeID string, lastSavedTitle string, lastSavedJSON json.RawMessage, pendingTitle string, pendingJSON json.RawMessage, savingTitle string, savingJSON json.RawMessage) {
	fresh, err := ops.GetNoteSkipMarkdown(ctx, activeID)
	if err != nil || fresh == nil {
		return
	}
	freshTrim := trimmedNoteJSON(fresh.ContentJSON)
	var freshNorm []byte
	for {
		if fresh.Title == lastSavedTitle && bytes.Equal(fresh.ContentJSON, lastSavedJSON) {
			return
		}
		if sameNoteContentWithNorm(fresh.Title, freshTrim, &freshNorm, lastSavedTitle, lastSavedJSON) ||
			sameNoteContentWithNorm(fresh.Title, freshTrim, &freshNorm, pendingTitle, pendingJSON) ||
			(len(savingJSON) > 0 && sameNoteContentWithNorm(fresh.Title, freshTrim, &freshNorm, savingTitle, savingJSON)) {
			return
		}
		a.mu.Lock()
		if a.closed || a.activeNoteID != activeID || a.noteDirty || a.noteSaving || a.noteSavingCount > 0 {
			a.mu.Unlock()
			return
		}
		unchanged := a.noteLastSavedTitle == lastSavedTitle &&
			a.notePendingTitle == pendingTitle &&
			a.noteSavingTitle == savingTitle &&
			bytes.Equal(a.noteLastSavedJSON, lastSavedJSON) &&
			bytes.Equal(a.notePendingJSON, pendingJSON) &&
			bytes.Equal(a.noteSavingJSON, savingJSON)
		if unchanged {
			a.extReloadNote = fresh
			a.mu.Unlock()
			a.st.Invalidate()
			return
		}
		lastSavedTitle = a.noteLastSavedTitle
		lastSavedJSON = append(json.RawMessage(nil), a.noteLastSavedJSON...)
		pendingTitle = a.notePendingTitle
		pendingJSON = append(json.RawMessage(nil), a.notePendingJSON...)
		savingTitle = a.noteSavingTitle
		savingJSON = append(json.RawMessage(nil), a.noteSavingJSON...)
		a.mu.Unlock()
	}
}

func (a *App) onWorkspaceChangeEvent(ev model.ChangeEvent) {
	if ev.Entity == "workspace" && ev.Action == "sync" {
		a.mu.Lock()
		a.brokerActive = true
		activeID := a.activeNoteID
		dirty := a.noteDirty
		saving := a.noteSaving || a.noteSavingCount > 0
		closed := a.closed
		clear(a.wbThumbCache)
		clear(a.wbThumbFailed)
		clear(a.wbSummaryCache)
		if !closed && activeID != "" {
			reloadID := ""
			if !dirty && !saving {
				reloadID = activeID
			}
			backlinkID := ""
			if Route(a.routeAtomic.Load()) == RouteNote {
				backlinkID = activeID
			}
			a.enqueueChangeWorkLocked(reloadID, backlinkID, activeID, true)
		}
		a.mu.Unlock()
		a.noteDetailCache.clear()
		a.searchHeadingLRU.clear()
		a.clearNoteBlobStatusCache()

		if !closed && strings.HasPrefix(ev.ID, "sync:conflict:") {
			count, conflictIDs := parseSyncConflictEventID(ev.ID)
			a.showSyncConflictToast(count, conflictIDs)
		}
		return
	}
	if ev.Entity == "note" {
		a.mu.Lock()
		a.brokerActive = true
		if !a.closed && a.activeNoteID != "" {
			activeID := a.activeNoteID
			dirty := a.noteDirty
			saving := a.noteSaving || a.noteSavingCount > 0
			if ev.ID == activeID && ev.Action == "upsert" && !dirty && !saving {
				a.enqueueChangeWorkLocked(activeID, "", "", false)
			} else if ev.ID != activeID && Route(a.routeAtomic.Load()) == RouteNote {
				a.enqueueChangeWorkLocked("", activeID, "", false)
			}
		}
		a.mu.Unlock()
		if ev.ID != "" {
			a.noteDetailCache.delete(ev.ID)
			a.searchHeadingLRU.invalidateNote(ev.ID)
		} else {
			a.noteDetailCache.clear()
			a.searchHeadingLRU.clear()
		}
		return
	}
	if ev.Entity == "whiteboard" {
		a.mu.Lock()
		a.brokerActive = true
		a.invalidateWhiteboardThumbCacheLocked(ev.ID)
		if ev.ID != "" {
			delete(a.wbSummaryCache, ev.ID)
		} else {
			clear(a.wbSummaryCache)
		}
		a.mu.Unlock()
		return
	}
	if ev.Entity == "comment" {
		a.mu.Lock()
		a.brokerActive = true
		if !a.closed && a.activeNoteID != "" {
			a.enqueueChangeWorkLocked("", "", a.activeNoteID, true)
		}
		a.mu.Unlock()
		return
	}
	a.mu.Lock()
	a.brokerActive = true
	a.mu.Unlock()
}

func (a *App) applyPendingExternalNoteReload() {
	a.mu.Lock()
	incoming := a.extReloadNote
	a.extReloadNote = nil
	if incoming == nil || incoming.ID != a.activeNoteID || a.noteDirty || a.noteSaving || a.noteSavingCount > 0 {
		a.mu.Unlock()
		return
	}
	lastSavedTitle := a.noteLastSavedTitle
	lastSavedJSON := append(json.RawMessage(nil), a.noteLastSavedJSON...)
	pendingTitle := a.notePendingTitle
	pendingJSON := append(json.RawMessage(nil), a.notePendingJSON...)
	a.mu.Unlock()

	freshTrim := trimmedNoteJSON(incoming.ContentJSON)
	rawCopy := append(json.RawMessage(nil), freshTrim...)
	var freshNorm []byte
	for {
		if sameNoteContentWithNorm(incoming.Title, freshTrim, &freshNorm, lastSavedTitle, lastSavedJSON) ||
			sameNoteContentWithNorm(incoming.Title, freshTrim, &freshNorm, pendingTitle, pendingJSON) {
			return
		}
		a.mu.Lock()
		if a.extReloadNote != nil {
			incoming = a.extReloadNote
			a.extReloadNote = nil
			freshTrim = trimmedNoteJSON(incoming.ContentJSON)
			rawCopy = append(json.RawMessage(nil), freshTrim...)
			freshNorm = nil
		}
		if incoming == nil || incoming.ID != a.activeNoteID || a.noteDirty || a.noteSaving || a.noteSavingCount > 0 {
			a.mu.Unlock()
			return
		}
		if a.noteLastSavedTitle == lastSavedTitle &&
			a.notePendingTitle == pendingTitle &&
			bytes.Equal(a.noteLastSavedJSON, lastSavedJSON) &&
			bytes.Equal(a.notePendingJSON, pendingJSON) {
			a.activeNote = incoming
			a.noteTitle = incoming.Title
			a.noteLastSavedTitle = incoming.Title
			a.noteLastSavedJSON = rawCopy
			a.noteLastSavedVer++
			a.notePendingTitle = incoming.Title
			a.notePendingJSON = rawCopy
			a.notePendingFromEditor = false
			a.noteContentVer++
			a.noteBacklinks = append([]noteops.BacklinkItem{}, incoming.Backlinks...)
			a.noteBacklinksID = incoming.ID
			a.mu.Unlock()
			a.noteExtVer++
			return
		}
		lastSavedTitle = a.noteLastSavedTitle
		lastSavedJSON = append(json.RawMessage(nil), a.noteLastSavedJSON...)
		pendingTitle = a.notePendingTitle
		pendingJSON = append(json.RawMessage(nil), a.notePendingJSON...)
		a.mu.Unlock()
	}
}

// --- Menu & Dialog Lifecycle Helpers ---

func (a *App) hasDismissibleToast() bool {
	if a.toaster == nil {
		return false
	}
	cur := a.toaster.Count()
	if cur < a.lastToastCount {
		a.toastDismissed = max(0, a.toastDismissed-(a.lastToastCount-cur))
	}
	if a.toastDismissed > cur {
		a.toastDismissed = cur
	}
	a.lastToastCount = cur
	return cur > a.toastDismissed
}

func (a *App) dismissFrontToast() bool {
	if a.toaster == nil {
		return false
	}
	if a.toaster.DismissFront() {
		a.toastDismissed++
		return true
	}
	return false
}

func (a *App) closeAllMenus() bool {
	closed := false
	if a.docMenuOpen {
		a.docMenuOpen = false
		a.docMenuSubWidth = false
		a.docMenuSubShare = false
		closed = true
	}
	if a.rowMenuKind != rowMenuNone {
		a.rowMenuKind = rowMenuNone
		a.rowMenuID = ""
		closed = true
	}
	if a.sbFilterMenuOpen {
		a.sbFilterMenuOpen = false
		closed = true
	}
	if a.sbAddMenuOpen {
		a.sbAddMenuOpen = false
		closed = true
	}
	if a.topNewMenuOpen {
		a.topNewMenuOpen = false
		closed = true
	}
	if a.colTopMoreOpen {
		a.colTopMoreOpen = false
		closed = true
	}
	if a.noteTplSubOpen || a.noteTplActionID != "" {
		a.noteTplSubOpen = false
		a.noteTplSubSource = ""
		a.noteTplSubRect = ui.Rect{}
		a.noteTplSubFolderID = nil
		a.noteTplActionID = ""
		a.noteTplActionRect = ui.Rect{}
		closed = true
	}
	if a.folderMoreSubOpen {
		a.closeFolderMoreSubmenu()
		closed = true
	}
	if hs := a.homeState(); hs.sortMenuOpen || hs.cardMenuOpen || hs.tagMenuOpen {
		hs.closeMenus()
		closed = true
	}
	if a.closeHiddenMenus() {
		closed = true
	}
	if a.closeCollectionPopovers() {
		closed = true
	}
	if a.isNoteTagEditorOpen() {
		a.closeNoteTagEditor()
		closed = true
	}
	return closed
}

func (a *App) hasOpenMenus() bool {
	if a.docMenuOpen ||
		a.rowMenuKind != rowMenuNone ||
		a.sbFilterMenuOpen ||
		a.sbAddMenuOpen ||
		a.topNewMenuOpen ||
		a.colTopMoreOpen ||
		a.noteTplSubOpen ||
		a.noteTplActionID != "" ||
		a.folderMoreSubOpen ||
		a.hasHiddenOpenMenus() ||
		a.hasOpenCollectionShellPopover() ||
		a.isNoteTagEditorOpen() {
		return true
	}
	hs := a.homeState()
	return hs.sortMenuOpen || hs.cardMenuOpen || hs.tagMenuOpen
}

// HasFloatingGlassOverlay reports whether a transient glass sidebar, dialog, drawer, or menu is
// currently layered over the workspace canvas so native HTML WebView slots can display their cached
// Retina snapshots behind the overlay instead of exposing transparent-black punch-out holes.
func (a *App) HasFloatingGlassOverlay() bool {
	return a.isSidebarHoverOpen() ||
		a.hasDismissibleDialogForEsc() ||
		a.hasOpenMenus() ||
		a.activeEditorHasGlassOverlay()
}

type editorGlassOverlayReporter interface {
	HasGlassOverlay() bool
}

func editorHasGlassOverlay(ed contracts.BlockEditorHandle) bool {
	if ed == nil {
		return false
	}
	if rep, ok := ed.(editorGlassOverlayReporter); ok {
		return rep.HasGlassOverlay()
	}
	if rep, ok := ed.(editorOverlayReporter); ok {
		return rep.HasOpenOverlay()
	}
	return false
}

func (a *App) activeEditorHasGlassOverlay() bool {
	if a == nil {
		return false
	}
	showingNote := a.route == RouteNote
	if !showingNote && a.st != nil && (a.route == RouteHome || a.route == RouteFolder) {
		prefs := a.st.Prefs()
		target := a.st.History().Current()
		hs := a.homeState()
		showingNote = prefs.HomeNoteID != "" && !hs.showAllBrowse && target.Kind != state.NavFolder && target.Kind != state.NavTag
	}
	if showingNote {
		if a.historyOpen && editorHasGlassOverlay(a.historyPreviewEditor) {
			return true
		}
		if editorHasGlassOverlay(a.noteEditor) {
			return true
		}
	}
	if a.IsSplitOpen() && editorHasGlassOverlay(a.split.noteEditor) {
		return true
	}
	return editorHasGlassOverlay(a.peekEditor)
}

func (a *App) isSplitPDFDismissibleForEsc() bool {
	if a == nil || !a.IsSplitOpen() || a.split.target.Kind != state.NavPDF || a.route == RouteWhiteboard {
		return false
	}
	if rep, ok := a.noteEditor.(editorOverlayReporter); ok && rep.HasOpenOverlay() {
		return false
	}
	if a.peekEditorHasOpenOverlay() {
		return false
	}
	return true
}

func (a *App) hasDismissibleDialogForEsc() bool {
	cs := a.colState()
	peekDismissible := (cs.editingTemplateID != "" || cs.peekNoteID != "") && !a.peekEditorHasOpenOverlay()
	return a.confirmDlg.open ||
		peekDismissible ||
		a.searchOpen ||
		a.renameDlgOpen ||
		a.moveDlgOpen ||
		a.createFolderOpen ||
		a.docInfoOpen ||
		a.shortcutsOpen ||
		a.historyOpen ||
		a.commentsDrawerOpen ||
		a.isSplitPDFDismissibleForEsc()
}

func (a *App) hasShellEscTargetFor(c *ui.Context, prefs state.UIPrefs) bool {
	if a.hasDismissibleToast() {
		return true
	}
	if a.hasOpenMenus() {
		return true
	}
	if a.inlineRenameKind != rowMenuNone || a.inlineCreateFolderActive {
		return true
	}
	if a.isSidebarHoverOpen() {
		return true
	}
	if a.hasDismissibleDialogForEsc() {
		return true
	}
	if (a.route == RouteHome || a.route == RouteFolder) && a.homeState().batchMode {
		return true
	}
	if (a.route == RouteCollection || a.isHiddenOpenCollection()) && len(a.colState().selectedRows) > 0 {
		return true
	}
	if a.route == RouteHidden {
		if a.hasHiddenSearchActive() || a.isHiddenViewingTrash() {
			return true
		}
		// Let open hidden Canvas or focused text inputs handle Esc directly.
		if _, isWB := a.isHiddenOpenWhiteboard(); isWB {
			return false
		}
		if c != nil && c.FocusTakesText() {
			return false
		}
		return true
	}
	return a.route == RouteSettings
}

func (a *App) hasShellEscTarget() bool {
	return a.hasShellEscTargetFor(nil, a.st.Prefs())
}

func (a *App) isPrimaryEditableRouteForSave(snap state.WorkspaceSnapshot, prefs state.UIPrefs) bool {
	if a.historyOpen && a.historyDetail != nil {
		return false
	}
	if a.route != RouteSettings {
		cs := a.colState()
		if cs.editingTemplateID != "" || cs.peekNoteID != "" {
			return true
		}
	}
	switch a.route {
	case RouteNote, RouteWhiteboard:
		return true
	case RouteHome:
		if !a.homeState().showAllBrowse {
			_, ok := a.validHomeNote(snap, prefs)
			return ok
		}
		return false
	case RouteHidden:
		if _, ok := a.isHiddenOpenNote(); ok {
			return true
		}
		if _, ok := a.isHiddenOpenWhiteboard(); ok {
			return true
		}
		if a.isHiddenOpenCollection() {
			cs := a.colState()
			return cs.peekNoteID != "" || cs.editingTemplateID != ""
		}
		return false
	case RouteCollection:
		cs := a.colState()
		return cs.peekNoteID != "" || cs.editingTemplateID != ""
	default:
		return false
	}
}

func (a *App) isSplitEditableForSave() bool {
	if !a.IsSplitOpen() {
		return false
	}
	switch a.split.target.Kind {
	case state.NavNote, state.NavWhiteboard:
		return true
	default:
		return false
	}
}

func (a *App) isEditableRouteForSave(snap state.WorkspaceSnapshot, prefs state.UIPrefs) bool {
	return a.isPrimaryEditableRouteForSave(snap, prefs) || a.isSplitEditableForSave()
}

func (a *App) hasBlockingDialog() bool {
	return a.searchOpen ||
		a.IsVaultSwitcherOpen() ||
		a.confirmDlg.open ||
		a.createFolderOpen ||
		a.renameDlgOpen ||
		a.moveDlgOpen ||
		a.docInfoOpen ||
		a.shortcutsOpen ||
		a.wbModalOpen ||
		a.homeState().batchMoveOpen
}

func (a *App) closeActiveDialog() bool {
	if a.confirmDlg.open {
		a.confirmDlg.open = false
		a.confirmDlg.onConfirm = nil
		return true
	}
	if a.IsVaultSwitcherOpen() {
		return a.CloseVaultSwitcher()
	}
	if a.searchOpen {
		a.closeCommandSearch()
		return true
	}
	if a.renameDlgOpen {
		a.renameDlgOpen = false
		return true
	}
	if a.moveDlgOpen {
		a.moveDlgOpen = false
		return true
	}
	if hs := a.homeState(); hs.batchMoveOpen {
		hs.batchMoveOpen = false
		return true
	}
	if a.createFolderOpen {
		a.createFolderOpen = false
		a.createFolderHidden = false
		return true
	}
	if a.docInfoOpen {
		a.docInfoOpen = false
		return true
	}
	if a.shortcutsOpen {
		a.shortcutsOpen = false
		return true
	}
	if a.wbModalOpen {
		a.closeWhiteboardModal()
		return true
	}
	if a.historyOpen {
		a.closeHistory()
		return true
	}
	if a.commentsDrawerOpen {
		a.CloseCommentsDrawer()
		return true
	}
	if a.closeCollectionDialogsOrPeek() {
		return true
	}
	if a.isSplitPDFDismissibleForEsc() {
		a.CloseSplitView()
		return true
	}
	return false
}

// --- Main Window Entry Point ---

// MainView renders the complete 1:1 Mote two-pane pure-MyGo desktop shell.
func (a *App) MainView(c *ui.Context) {
	a.noteEditorGate.enterUI()
	defer a.noteEditorGate.leaveUI()
	a.peekEditorGate.enterUI()
	defer a.peekEditorGate.leaveUI()
	a.split.noteEditorGate.enterUI()
	defer a.split.noteEditorGate.leaveUI()

	a.applyPendingWorkspaceSwitch()
	a.applyPendingSyncAction()
	a.applyPendingDeepLinks(c)

	prefs := a.st.Prefs()
	snap := a.st.Snapshot()
	a.frameSnap = snap
	a.framePrefs = prefs
	a.hasFrameSnap = true

	// Synchronize internal/theme state (dark mode, opaque window, UI font scale, glass vibrancy).
	a.st.ApplyTheme(c)
	design.ApplyThemeScrollbar(c)
	theme.SetNativeHeaderSupported(c.Vibrancy())

	a.applyPendingExternalNoteReload()
	a.drainDueNoteAutosave()
	a.drainDueSplitNoteAutosave()

	winW, _ := c.Size()
	if a.sidebarResizing || a.split.resizing {
		// Keep every split pane, margin rail, and positioned element locked 1:1 to the pointer
		// while dragging the divider (mygo snaps AnimateTo channels synchronously on instant frames).
		c.DisableAnimations()
		if !a.sidebarResizing {
			if prefs.SidebarWidth != a.sidebarPrefSynced && prefs.SidebarWidth > 0 {
				a.sidebarPrefSynced = prefs.SidebarWidth
				a.sidebarWidth = clampSidebarWidthForWindow(prefs.SidebarWidth, winW)
			} else {
				a.sidebarWidth = clampSidebarWidthForWindow(a.sidebarWidth, winW)
			}
		}
	} else {
		if prefs.SidebarWidth != a.sidebarPrefSynced && prefs.SidebarWidth > 0 {
			a.sidebarPrefSynced = prefs.SidebarWidth
			a.sidebarWidth = clampSidebarWidthForWindow(prefs.SidebarWidth, winW)
		} else {
			a.sidebarWidth = clampSidebarWidthForWindow(a.sidebarWidth, winW)
		}
	}

	target := a.st.History().Current()
	var (
		checkedOnce    bool
		checkedSnapVer uint64
		checkedTarget  state.NavTarget
		checkedRoute   Route
	)
	refreshTarget := func(refreshPrefs bool) {
		if refreshPrefs {
			prefs = a.st.Prefs()
			a.framePrefs = prefs
		}
		curSnapVer := a.st.SnapshotVersion()
		curTarget := a.st.History().Current()
		curRoute := a.route
		if checkedOnce &&
			curSnapVer == checkedSnapVer &&
			curTarget.Equal(checkedTarget) &&
			curRoute == checkedRoute &&
			(curRoute == RouteHidden || curTarget.Kind != state.NavNote || curTarget.ID == "" || a.activeNoteID == curTarget.ID) &&
			(curRoute == RouteHidden || curTarget.Kind != state.NavWhiteboard || curTarget.ID == "" || a.wbID == curTarget.ID) {
			return
		}
		if curSnapVer != snap.Version {
			snap = a.st.Snapshot()
			a.frameSnap = snap
		}
		a.enforceHiddenGuards(snap)
		prefs = a.st.Prefs()
		a.framePrefs = prefs
		target = a.st.History().Current()
		if !target.Equal(a.lastNavTarget) {
			a.syncAfterNav(target)
		}
		if a.route != RouteSettings && a.route != RouteHidden {
			a.setRoute(routeForTarget(target))
		}
		if a.route != RouteHidden && target.Kind == state.NavNote && target.ID != "" && a.activeNoteID != target.ID {
			a.ensureNoteLoaded(target.ID, false)
		}
		if a.route != RouteHidden && target.Kind == state.NavWhiteboard && target.ID != "" && a.wbID != target.ID {
			a.syncWhiteboardHeader(target.ID)
		}
		checkedOnce = true
		checkedSnapVer = snap.Version
		checkedTarget = target
		checkedRoute = a.route
	}
	refreshTarget(false)

	showOnboarding := a.shouldShowOnboarding()

	// Global keyboard shortcuts.
	a.handleGlobalShortcuts(c, snap, prefs, target, showOnboarding)
	refreshTarget(true)

	// Per-frame hover-sidebar trigger reset (re-populated by renderExpandSidebarBtn when hovered/focused).
	a.sidebarTriggerHovered = false
	a.sidebarTriggerFocused = false
	a.sidebarTriggerHitReady = false

	// Per-frame Collection interaction tracking reset (before RouteNote / RouteCollection render).
	csFrame := a.colState()
	csFrame.peekTriggerPressed = false
	csFrame.embedBlockOrder = csFrame.embedBlockOrder[:0]

	// Full-screen mode routing: Onboarding -> Unified Two-Pane Shell (Home / Doc / Whiteboard / Collection / Settings).
	if showOnboarding {
		c.Root().Background(design.ColorBackground())
		a.renderOnboardingView(c)
		a.toaster.Render(c)
		return
	}

	showSidebar := !prefs.SidebarCollapsed && !a.focusMode && !a.isWhiteboardPresentationActive()
	if c.Vibrancy() && design.UseLiquidGlass(c) {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(design.ColorSurfaceWindowBackdrop())
	}

	shellRow := ui.Row(c.Key("calm-shell")).Fill().AlignItems(ui.Stretch)
	// Apple Liquid Glass (macOS 26 Tahoe): continuous edge-to-edge Oklab prism-aurora stage
	// spanning the entire window so every floating glass capsule, card, folder pocket, and
	// sidebar lens refracts real luminous color & tonal gradients with zero boxy outer wall.
	useGlass := design.UseLiquidGlass(c)
	useVibrant := c.Vibrancy() && useGlass
	alphaMul := float32(1.0)
	if useVibrant {
		alphaMul = 0.80
	}
	workspaceBg := design.ColorSurfaceIslandCanvas()
	effectiveBg := workspaceBg
	stageVeil := ui.Transparent
	switch a.route {
	case RouteNote, RouteCollection:
		if useGlass {
			effectiveBg = workspaceBg
		} else {
			effectiveBg = design.ColorSurfaceCanvas()
		}
		stageVeil = effectiveBg
	case RouteWhiteboard:
		effectiveBg = theme.BgBody()
		stageVeil = effectiveBg
	default:
		if !useGlass {
			effectiveBg = design.ColorSurfaceWindowBackdrop()
			stageVeil = effectiveBg
		}
	}
	if useGlass {
		shellRow.Draw(func(p *ui.Painter, r ui.Rect) {
			design.PaintGlassMeshBackdrop(p, r, alphaMul)
		})
	}

	wbModalOccludes := a.wbModalOpen && a.wbModalHandle != nil
	dockedSidebarRendered := false
	if !wbModalOccludes {
		shellRow.Children(func() {
			// Paint the route's stage veil continuously across the full window (behind both the
			// floating rounded sidebar island and calm-workspace) so no sharp vertical seam or
			// exposed aurora triangles appear behind the sidebar's 24pt top/bottom-right corners.
			ui.Box(c.Key("calm-stage-veil")).
				Absolute().Fill().
				PassThrough().
				Background(stageVeil).
				Transition(design.WithMotion(c, design.TransitionColors()))

			// Left pane: freestanding floating 24pt Liquid Glass sidebar lens hovering inset 10pt
			// above the continuous edge-to-edge stage, elevated above calm-workspace so its soft
			// rightward ambient drop shadow is never sheared vertically at the divider seam.
			sbHost := ui.Box(c.Key("mote-sidebar-host")).FillHeight().Shrink(0).ZIndex(5)
			sbTarget := float32(0)
			if showSidebar {
				sbTarget = 1
			}
			sbP := sbTarget
			if !c.Preferences().ReduceMotion {
				sbP = max(0, min(1, sbHost.AnimateTo("sb-open", sbTarget, design.AnimLayout)))
			}
			dockedSidebarW := float32(0)
			if !showSidebar && sbP <= 0.001 {
				sbHost.Width(0)
			} else {
				dockedSidebarRendered = true
				dockedSidebarW = sbP * (a.sidebarWidth + 10)
				sbHost.Width(dockedSidebarW).Padding(10, 0, 10, sbP*10)
				if sbP < 0.999 {
					sbHost.ClipX()
					if !showSidebar {
						sbHost.IgnoreInput(true)
					}
				}
				sbHost.Children(func() {
					a.renderSidebar(c, snap, prefs, target, sbP, false)
					refreshTarget(true)
				})
			}

			// Right pane: transparent stage sharing calm-stage-veil seamlessly underneath the
			// docked sidebar's rounded corners and ambient shadow.
			workspace := ui.Box(c.Key("calm-workspace")).
				Grow(1).
				Shrink(1).
				MinWidth(0).
				FillHeight().
				ZIndex(1).
				Background(ui.Transparent)

			workspace.Children(func() {
				// Keep mote-topbar first in semantic/a11y tree order while ZIndex(4) floats it above
				// the full-bleed scroll viewport (ZIndex 0) and progressive optical blur veil (ZIndex 3).
				// Hide floating topbar completely during full-bleed Canvas Frame Presentation Mode.
				if !a.isWhiteboardPresentationActive() {
					a.renderTopBar(c, snap, prefs, target)
					refreshTarget(true)
				}

				if !a.isWhiteboardPresentationActive() && a.route != RouteWhiteboard && a.activeRouteScrolled(prefs, target) {
					// Extend full-bleed across the docked sidebar slot (still underneath mote-sidebar-host
					// at ZIndex 5 and mote-topbar at ZIndex 4) so scrolled views never show a vertical veil
					// edge above the sidebar's rounded top-right corner.
					edge := ui.Box(c.Key("mote-topbar-scroll-edge")).
						Absolute().Top(0).Left(-dockedSidebarW).Right(0).
						Height(HeaderH + 28).
						PassThrough().
						ZIndex(3)
					design.ApplyScrollEdge(c, edge, false, false, effectiveBg)
				}

				content := ui.Box(c.Key("calm-content")).Fill()
				// Keep route-stage keyed solely on the coarse route kind (NOT target.ID) so Folder→Folder
				// and Note→Note switches remain instant and never unmount scroll state, while coarse route
				// switches (e.g. Home ↔ Settings ↔ Note) settle softly from Opacity 0.55 with zero blank flash.
				content.Children(func() {
					a.renderSplitWorkspaceStage(c, snap, prefs, func() {
						stage := ui.Box(c.Key("route-stage:" + strconv.Itoa(int(a.route)))).Fill()
						stage.Children(func() {
							switch a.route {
							case RouteNote:
								a.renderNoteView(c, snap, prefs, target.ID)
							case RouteWhiteboard:
								a.renderWhiteboardView(c, snap, target.ID)
							case RouteCollection:
								a.renderCollectionView(c, snap, prefs, target.ID)
							case RouteGraph:
								a.renderGraphView(c, snap, prefs)
							case RouteSettings:
								a.renderSettingsView(c)
							case RouteHidden:
								a.renderHiddenView(c, snap, prefs)
							default:
								// RouteHome, RouteFolder
								a.renderHomeView(c)
							}
						})
					})
					if a.route != RouteSettings && a.route != RouteHidden {
						if a.route != RouteCollection || a.IsSplitOpen() {
							a.renderRouteNoteCollectionSidePeek(c, snap, prefs)
						}
						a.renderNoteTemplateSidePeek(c, snap, prefs)
					}
				})
				refreshTarget(true)
			})

			// Sidebar resize hit-strip straddling the boundary between sidebar and canvas
			if showSidebar {
				a.renderSidebarResizer(c)
			}
		})
	}

	// Floating hover-revealed Liquid Glass sidebar card below the topbar (renders above workspace
	// with 0pt reflow, and below sidebar popovers, drawers, and modal dialogs).
	if !wbModalOccludes && !dockedSidebarRendered {
		a.renderFloatingSidebarOverlay(c, snap, prefs, target, func() { refreshTarget(true) })
	} else if dockedSidebarRendered && a.isSidebarHoverOpen() {
		a.closeFloatingSidebar(false)
	}

	// Floating menus, slide-over drawers, and modal dialogs (pure-value Rect anchored)
	a.renderSidebarMenus(c, snap, prefs)
	a.renderTopBarMenus(c, snap, prefs, target)
	a.renderNoteTemplateActionMenus(c, snap)
	a.renderDocMenu(c, snap, prefs, target)
	a.renderNoteTagSuggestOverlay(c, snap)
	a.renderHistoryDrawer(c, snap)
	a.renderCommentsDrawer(c, snap, target)
	a.renderSearchDialog(c, snap, prefs)
	a.renderVaultSwitcherDialog(c)
	a.renderDialogs(c, snap)
	if a.shortcutsOpen && !a.confirmDlg.open {
		ui.Overlay(c, func() {
			catcher := ui.Box(c.Key("shortcuts-toggle-catcher")).PassThrough()
			if catcher.OverlayShortcut(ui.Cmd, ui.KeySlash) {
				a.shortcutsOpen = false
			}
		})
	}
	a.renderWhiteboardEditorModal(c)

	// Global Toaster mounted at window root
	a.toaster.Render(c)
}

func (a *App) handleGlobalShortcuts(c *ui.Context, snap state.WorkspaceSnapshot, prefs state.UIPrefs, target state.NavTarget, showOnboarding bool) {
	// Layered Esc dismiss: only consume Esc when a shell layer actually handles it,
	// so nested surfaces (Standalone/Embedded Whiteboard, BlockEditor, inline editors)
	// receive Esc cleanly when no shell toast/menu/dialog/batch-mode/settings is active.
	if a.hasShellEscTargetFor(c, prefs) && c.Shortcut(0, ui.KeyEscape) {
		if a.route == RouteSettings && a.cancelSettingsInlineEdit() {
			return
		}
		if a.dismissFrontToast() {
			return
		}
		if a.dismissTopCollectionPopover() {
			return
		}
		if a.closeAllMenus() {
			return
		}
		if a.inlineCreateFolderActive {
			a.cancelInlineCreateFolder()
			a.st.Invalidate()
			return
		}
		if a.inlineRenameKind != rowMenuNone {
			a.cancelInlineRename()
			a.st.Invalidate()
			return
		}
		if a.closeActiveDialog() {
			return
		}
		if a.isSidebarHoverOpen() {
			a.closeFloatingSidebar(true)
			return
		}
		if (a.route == RouteHome || a.route == RouteFolder) && a.homeState().batchMode {
			a.homeState().exitBatchMode()
			return
		}
		if (a.route == RouteCollection || a.isHiddenOpenCollection()) && len(a.colState().selectedRows) > 0 {
			cs := a.colState()
			clear(cs.selectedRows)
			cs.lastSelectedRowID = ""
			return
		}
		if a.route == RouteSettings {
			a.CloseSettings()
			return
		}
		if a.route == RouteHidden {
			if a.clearHiddenSearchIfActive() {
				return
			}
			if !c.FocusTakesText() {
				if !a.stepBackInsideHidden() {
					a.CloseHidden()
				}
				return
			}
		}
	}

	// ⌃⌘D toggles dark mode from anywhere.
	if c.Shortcut(ui.Ctrl|ui.Cmd, ui.KeyD) {
		a.ToggleDarkMode()
		return
	}

	// ⌘⇧H opens or exits Hidden Space (stealth entry when sidebar row is disabled).
	if !showOnboarding && c.Shortcut(ui.Cmd|ui.Shift, ui.KeyH) {
		if a.route == RouteHidden {
			a.CloseHidden()
		} else {
			a.OpenHidden()
		}
		return
	}

	// ⌘, toggles full-page Settings.
	if c.Shortcut(ui.Cmd, ui.KeyComma) {
		if a.route == RouteSettings {
			a.CloseSettings()
		} else {
			a.OpenSettings()
		}
		return
	}

	// While Onboarding or Settings is full-screen, do not hijack workspace shortcuts.
	if showOnboarding || a.route == RouteSettings {
		return
	}

	// ⌘K / ⌘J opens Quick Search & Command Palette (toggle-close lives inside its .Modal() scope).
	if c.Shortcut(ui.Cmd, ui.KeyK) || c.Shortcut(ui.Cmd, ui.KeyJ) {
		if a.searchOpen {
			a.closeCommandSearch()
		} else {
			a.OpenCommandSearch()
		}
		return
	}

	// ⌘S forces immediate synchronous flush on editable routes and/or open Split View editable targets
	// (silent on Home/Folder/Graph/Settings/read-only history when no editable pane is open).
	if c.Shortcut(ui.Cmd, ui.KeyS) {
		primaryEditable := a.isPrimaryEditableRouteForSave(snap, prefs)
		splitEditable := a.isSplitEditableForSave()
		if primaryEditable || splitEditable {
			var err error
			if primaryEditable {
				err = a.flushAllWithErr(true)
			} else {
				err = a.FlushSplitView()
			}
			if err == nil {
				a.ToastInfo("Saved")
			}
		}
		return
	}

	// ⌘/ toggles Keyboard Shortcuts dialog.
	if c.Shortcut(ui.Cmd, ui.KeySlash) {
		a.shortcutsOpen = !a.shortcutsOpen
		return
	}

	if a.hasBlockingDialog() {
		return
	}

	// ⌘⌥\ (Ctrl+Alt+\) toggles Side-by-Side Split View.
	if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyBackslash) || c.Shortcut(ui.Ctrl|ui.Alt, ui.KeyBackslash) {
		a.ToggleSplitView()
		return
	}

	// ⌘\ toggles sidebar collapse (or exits Focus Mode).
	if c.Shortcut(ui.Cmd, ui.KeyBackslash) {
		if a.focusMode {
			a.focusMode = false
		} else {
			a.ToggleSidebar()
		}
		return
	}

	// ⌘. toggles Focus Mode.
	if c.Shortcut(ui.Cmd, ui.KeyPeriod) {
		a.ToggleFocusMode()
		return
	}

	// ⌘N always creates a new Note matching its "New Note" label (staying inside Hidden Space when active).
	if c.Shortcut(ui.Cmd, ui.KeyN) {
		if a.route == RouteHidden {
			a.createHiddenNoteAndOpen(a.hiddenCurrentFolderID())
			return
		}
		a.CreateNoteAndOpen(a.activeContextFolderID())
		return
	}

	// ⌘[ and ⌘] navigate back/forward.
	if c.Shortcut(ui.Cmd, ui.KeyBracketLeft) {
		a.NavigateBack()
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyBracketRight) {
		a.NavigateForward()
		return
	}

	// ⌘F and ⌘⌥F open in-page Find / Replace on the focused Split View Note (when Split View is focused)
	// or on primary Note View (and custom pinned Home page, or open hidden note).
	// Keep Hidden Space browse excluded before calling c.Shortcut so hidden_view's own ⌘F stays intact,
	// while gating validHomeNote behind the shortcut check so it never executes on non-shortcut frames.
	isDirectNoteSurface := a.route == RouteNote
	if !isDirectNoteSurface && a.route == RouteHidden {
		_, isDirectNoteSurface = a.isHiddenOpenNote()
	}
	maybePinnedHome := !isDirectNoteSurface && a.route == RouteHome && !a.homeState().showAllBrowse && strings.TrimSpace(prefs.HomeNoteID) != ""
	liveHomeChecked := false
	liveHomeValid := false
	hasLivePinnedHome := func() bool {
		if !maybePinnedHome {
			return false
		}
		if !liveHomeChecked {
			liveHomeChecked = true
			_, liveHomeValid = a.validHomeNote(snap, prefs)
		}
		return liveHomeValid
	}
	if a.IsSplitOpen() && a.split.focused {
		if a.split.target.Kind == state.NavNote {
			ed := a.ensureSplitNoteEditor()
			if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
				ed.OpenFindReplace(true)
				return
			}
			if c.Shortcut(ui.Cmd, ui.KeyF) {
				ed.OpenFindReplace(false)
				return
			}
		}
	} else if a.noteEditor != nil {
		if isDirectNoteSurface {
			if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
				a.noteEditor.OpenFindReplace(true)
				return
			}
			if c.Shortcut(ui.Cmd, ui.KeyF) {
				a.noteEditor.OpenFindReplace(false)
				return
			}
		} else if maybePinnedHome {
			if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyF) {
				if hasLivePinnedHome() {
					a.noteEditor.OpenFindReplace(true)
					return
				}
			} else if c.Shortcut(ui.Cmd, ui.KeyF) {
				if hasLivePinnedHome() {
					a.noteEditor.OpenFindReplace(false)
					return
				}
			}
		}
	}

	// Window-level Undo / Redo fallback when focus is outside a text input (e.g. after toggling
	// a checkbox, block menu action, or clicking empty canvas space). Guarded by !FocusTakesText()
	// so the Note Title TextInput, Search inputs, and inline popovers retain their own Undo stack.
	if !c.FocusTakesText() && !a.wbModalOpen && !a.historyOpen {
		type undoRedoController interface {
			Undo()
			Redo()
		}
		var undoTarget undoRedoController
		if cs := a.colState(); cs != nil && cs.peekNoteID != "" && a.peekEditor != nil {
			undoTarget = a.peekEditor
		} else if a.IsSplitOpen() && a.split.focused {
			switch a.split.target.Kind {
			case state.NavNote:
				if a.split.noteEditor != nil && (a.split.note == nil || a.split.note.DeletedAt == nil) {
					undoTarget = a.split.noteEditor
				}
			case state.NavWhiteboard:
				if a.split.wbHandle != nil {
					undoTarget = a.split.wbHandle
				}
			}
		} else if (isDirectNoteSurface || maybePinnedHome) && a.noteEditor != nil && (a.activeNote == nil || a.activeNote.DeletedAt == nil) {
			if isDirectNoteSurface {
				undoTarget = a.noteEditor
			} else {
				if c.Shortcut(ui.Cmd, ui.KeyZ) || c.Shortcut(ui.Ctrl, ui.KeyZ) {
					if hasLivePinnedHome() {
						a.noteEditor.Undo()
						return
					}
				} else if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyZ) ||
					c.Shortcut(ui.Cmd, ui.KeyY) || c.Shortcut(ui.Ctrl, ui.KeyY) {
					if hasLivePinnedHome() {
						a.noteEditor.Redo()
						return
					}
				}
			}
		}
		if undoTarget != nil {
			if c.Shortcut(ui.Cmd, ui.KeyZ) || c.Shortcut(ui.Ctrl, ui.KeyZ) {
				undoTarget.Undo()
				return
			}
			if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyZ) ||
				c.Shortcut(ui.Cmd, ui.KeyY) || c.Shortcut(ui.Ctrl, ui.KeyY) {
				undoTarget.Redo()
				return
			}
		}
	}

	// F2 triggers inline rename on the currently selected sidebar folder when visible (docked or floating).
	if a.route != RouteHidden && a.isSidebarVisible(prefs) &&
		!c.FocusTakesText() && a.selectedFolderID != "" && a.inlineRenameKind == rowMenuNone && c.Shortcut(0, ui.KeyF2) {
		for _, f := range snap.Folders {
			if f.ID == a.selectedFolderID && f.DeletedAt == nil {
				a.startInlineRename(rowMenuFolder, f.ID, f.Name)
				break
			}
		}
	}
}

// --- Shared Workspace Operations (usable by Core Shell & Wave 3B Workers) ---

func (a *App) recordLastCreatedKind(kind state.DocKind) {
	if a.st == nil {
		return
	}
	k := state.QuickCreateNote
	if kind == state.DocKindWhiteboard {
		k = state.QuickCreateWhiteboard
	}
	_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.LastCreatedKind = k
	})
}

// CreateQuickDocAndOpen creates a note or whiteboard according to UIPrefs.QuickCreateDefault / LastCreatedKind.
func (a *App) CreateQuickDocAndOpen(folderID *string) {
	if a.st != nil && a.st.Prefs().EffectiveQuickCreateKind() == state.DocKindWhiteboard {
		a.CreateWhiteboardAndOpen(folderID)
		return
	}
	a.CreateNoteAndOpen(folderID)
}

// CreateNoteAndOpen creates a blank note in folderID (nil for root) and opens it.
func (a *App) CreateNoteAndOpen(folderID *string) {
	a.createBlankNoteAndOpen(folderID, nil)
	a.recordLastCreatedKind(state.DocKindNote)
}

func (a *App) createNewNoteInCurrentContext() {
	if a == nil {
		return
	}
	if a.route == RouteHidden {
		a.createHiddenNoteAndOpen(a.hiddenCurrentFolderID())
		return
	}
	a.CreateNoteAndOpen(a.activeContextFolderID())
}

func (a *App) createBlankNoteAndOpen(folderID *string, databaseID *string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.flushActiveWork()
	a.closeAllMenus()
	a.closeCollectionDialogsOrPeek()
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
		a.ToastError("Failed to create note", err.Error())
		return
	}
	if folderID != nil && *folderID != "" {
		a.expandFolderAncestors(folderID)
	}
	_ = a.st.Refresh(context.Background())
	if a.route == RouteHidden {
		a.resetHiddenViewState()
	}
	a.closeHistory()
	a.CloseCommentsDrawer()
	a.loadNoteDetailIntoEditor(created)
	isStandalone := databaseID == nil || strings.TrimSpace(*databaseID) == ""
	a.noteFocusRequest = !isStandalone
	a.noteFocusBodyRequest = isStandalone
	a.setRoute(RouteNote)
	a.st.Navigate(state.NavTarget{Kind: state.NavNote, ID: created.ID})
	a.lastNavTarget = state.NavTarget{Kind: state.NavNote, ID: created.ID}
	if isStandalone {
		a.mu.Lock()
		a.ephemeralBlankNoteID = created.ID
		a.mu.Unlock()
	}
}

// CreateWhiteboardAndOpen creates a blank standalone whiteboard in folderID and opens it.
func (a *App) CreateWhiteboardAndOpen(folderID *string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.flushActiveWork()
	wb, err := ops.CreateWhiteboard(context.Background(), noteops.CreateWhiteboardInput{
		Title:    "Untitled",
		FolderID: folderID,
	})
	if err != nil {
		a.ToastError("Failed to create canvas", err.Error())
		return
	}
	if folderID != nil && *folderID != "" {
		a.folderOpen[*folderID] = true
	}
	_ = a.st.Refresh(context.Background())
	a.recordLastCreatedKind(state.DocKindWhiteboard)
	a.syncWhiteboardHeader(wb.ID)
	a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: wb.ID})
	a.mu.Lock()
	a.ephemeralBlankWBID = wb.ID
	a.mu.Unlock()
}

// CreateFolder creates a new folder under parentID (nil for root).
func (a *App) CreateFolder(name string, parentID *string) {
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
		a.ToastError("Failed to create folder", err.Error())
		return
	}
	if parentID != nil && *parentID != "" {
		a.folderOpen[*parentID] = true
	}
	_ = a.st.Refresh(context.Background())
	a.selectedFolderID = created.ID
	a.ToastSuccess("Folder created", created.Name)
}

// RenameFolder updates a folder's display name.
func (a *App) RenameFolder(folderID, nextName string) {
	ops := a.st.NoteOps()
	clean := strings.TrimSpace(nextName)
	if ops == nil || folderID == "" || clean == "" {
		return
	}
	if _, err := ops.UpdateFolder(context.Background(), folderID, noteops.UpdateFolderInput{Name: &clean}); err != nil {
		a.ToastError("Failed to rename folder", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

// RenameNote updates a note's title (keeping active editor state synchronized).
func (a *App) RenameNote(noteID, nextTitle string) {
	ops := a.st.NoteOps()
	clean := strings.TrimSpace(nextTitle)
	if ops == nil || noteID == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.noteTitle = clean
		var curJSON json.RawMessage
		if a.noteEditor != nil {
			curJSON = a.noteEditor.GetDocumentJSON()
		}
		a.scheduleNoteSave(noteID, clean, curJSON)
		a.flushActiveNote()
		_ = a.st.Refresh(context.Background())
		return
	}
	_ = a.drainPendingSwitchSaves(noteID)
	if _, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{Title: &clean}); err != nil {
		a.ToastError("Failed to rename note", err.Error())
		return
	}
	a.noteDetailCache.delete(noteID)
	_ = a.st.Refresh(context.Background())
}

// MoveNoteToFolder moves noteID into folderID (nil moves to root) with one-click Undo.
func (a *App) MoveNoteToFolder(noteID string, folderID *string) {
	a.moveNoteToFolderInternal(noteID, folderID, true)
}

func sameOptionalID(a, b *string) bool {
	var sa, sb string
	if a != nil {
		sa = strings.TrimSpace(*a)
	}
	if b != nil {
		sb = strings.TrimSpace(*b)
	}
	return sa == sb
}

func folderAncestorIDs(folders []noteops.FolderInfo, startID string) []string {
	cur := strings.TrimSpace(startID)
	if cur == "" {
		return nil
	}
	byID := make(map[string]noteops.FolderInfo, len(folders))
	for _, f := range folders {
		byID[f.ID] = f
	}
	var out []string
	seen := make(map[string]bool, 4)
	for cur != "" && !seen[cur] {
		seen[cur] = true
		out = append(out, cur)
		f, ok := byID[cur]
		if !ok || f.ParentID == nil {
			break
		}
		cur = strings.TrimSpace(*f.ParentID)
	}
	return out
}

func folderHasAncestor(folders []noteops.FolderInfo, folderID, ancestorID string) bool {
	target := strings.TrimSpace(ancestorID)
	if target == "" {
		return false
	}
	for _, id := range folderAncestorIDs(folders, folderID) {
		if id == target {
			return true
		}
	}
	return false
}

func (a *App) navigateToNearestVisibleFolder(candidates []string) {
	for _, id := range candidates {
		if clean := strings.TrimSpace(id); clean != "" {
			if _, ok := a.st.FindFolder(clean); ok {
				a.OpenFolder(clean)
				return
			}
		}
	}
	a.NavigateTo(state.NavTarget{Kind: state.NavHome})
}

func (a *App) moveNoteToFolderInternal(noteID string, folderID *string, offerUndo bool) bool {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return false
	}
	var prevFolderID *string
	var prevDBID *string
	if sum, ok := a.st.FindNoteAny(noteID); ok {
		if sum.FolderID != nil && strings.TrimSpace(*sum.FolderID) != "" {
			cp := *sum.FolderID
			prevFolderID = &cp
		}
		if sum.DatabaseID != nil && strings.TrimSpace(*sum.DatabaseID) != "" {
			cp := *sum.DatabaseID
			prevDBID = &cp
		}
		if prevDBID == nil && sameOptionalID(prevFolderID, folderID) {
			return false
		}
	}
	in := noteops.UpdateNoteInput{
		FolderID:      folderID,
		DatabaseID:    nil,
		SetPlacement:  true,
		HasFolderID:   true,
		HasDatabaseID: true,
	}
	if _, err := ops.UpdateNote(context.Background(), noteID, in); err != nil {
		a.ToastError("Failed to move note", err.Error())
		return false
	}
	a.noteDetailCache.delete(noteID)
	if folderID != nil && *folderID != "" {
		a.expandFolderAncestors(folderID)
	}
	_ = a.st.Refresh(context.Background())
	if a.activeNoteID == noteID {
		a.mu.Lock()
		if a.activeNote != nil {
			cp := *a.activeNote
			cp.FolderID = folderID
			cp.DatabaseID = nil
			a.activeNote = &cp
		}
		a.mu.Unlock()
	}
	if offerUndo {
		a.ToastUndo("Note moved", func() {
			if prevDBID != nil {
				if _, uErr := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
					FolderID:      nil,
					DatabaseID:    prevDBID,
					SetPlacement:  true,
					HasFolderID:   true,
					HasDatabaseID: true,
				}); uErr != nil {
					a.ToastError("Failed to undo move", uErr.Error())
					return
				}
				a.noteDetailCache.delete(noteID)
				if a.activeNoteID == noteID {
					a.mu.Lock()
					if a.activeNote != nil {
						cp := *a.activeNote
						cp.FolderID = nil
						dbCopy := *prevDBID
						cp.DatabaseID = &dbCopy
						a.activeNote = &cp
					}
					a.mu.Unlock()
				}
				_ = a.st.Refresh(context.Background())
				a.ToastSuccess("Move undone")
				return
			}
			if a.moveNoteToFolderInternal(noteID, prevFolderID, false) {
				a.ToastSuccess("Move undone")
			}
		})
	}
	return true
}

// MoveWhiteboardToFolder moves wbID into folderID (nil moves to root) with one-click Undo.
func (a *App) MoveWhiteboardToFolder(wbID string, folderID *string) {
	a.moveWhiteboardToFolderInternal(wbID, folderID, true)
}

func (a *App) moveWhiteboardToFolderInternal(wbID string, folderID *string, offerUndo bool) bool {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(wbID) == "" {
		return false
	}
	var prevFolderID *string
	if wb, ok := a.st.FindWhiteboardAny(wbID); ok {
		if wb.FolderID != nil && strings.TrimSpace(*wb.FolderID) != "" {
			cp := *wb.FolderID
			prevFolderID = &cp
		}
		if sameOptionalID(prevFolderID, folderID) {
			return false
		}
	}
	in := noteops.UpdateWhiteboardInput{
		FolderID:    folderID,
		HasFolderID: true,
	}
	if _, err := ops.UpdateWhiteboard(context.Background(), wbID, in); err != nil {
		a.ToastError("Failed to move canvas", err.Error())
		return false
	}
	if folderID != nil && *folderID != "" {
		a.expandFolderAncestors(folderID)
	}
	_ = a.st.Refresh(context.Background())
	if offerUndo {
		a.ToastUndo("Canvas moved", func() {
			if a.moveWhiteboardToFolderInternal(wbID, prevFolderID, false) {
				a.ToastSuccess("Move undone")
			}
		})
	}
	return true
}

// MoveFolderToParent moves folderID under parentID (nil moves to root) with one-click Undo.
func (a *App) MoveFolderToParent(folderID string, parentID *string) {
	a.moveFolderToParentInternal(folderID, parentID, true)
}

func (a *App) moveFolderToParentInternal(folderID string, parentID *string, offerUndo bool) bool {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(folderID) == "" {
		return false
	}
	if parentID != nil && *parentID == folderID {
		return false
	}
	var prevParentID *string
	if fld, ok := a.st.FindFolderAny(folderID); ok {
		if fld.ParentID != nil && strings.TrimSpace(*fld.ParentID) != "" {
			cp := *fld.ParentID
			prevParentID = &cp
		}
		if sameOptionalID(prevParentID, parentID) {
			return false
		}
	}
	if _, err := ops.UpdateFolder(context.Background(), folderID, noteops.UpdateFolderInput{
		ParentID:    parentID,
		SetParent:   true,
		HasParentID: true,
	}); err != nil {
		a.ToastError("Failed to move folder", err.Error())
		return false
	}
	if parentID != nil && *parentID != "" {
		a.expandFolderAncestors(parentID)
	}
	_ = a.st.Refresh(context.Background())
	if offerUndo {
		a.ToastUndo("Folder moved", func() {
			if a.moveFolderToParentInternal(folderID, prevParentID, false) {
				a.ToastSuccess("Move undone")
			}
		})
	}
	return true
}

// ToggleNotePin toggles the favorite/pinned flag on noteID.
func (a *App) ToggleNotePin(noteID string, currentlyPinned bool) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" {
		return
	}
	next := model.FlexBool(!currentlyPinned)
	if _, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{Pinned: &next}); err != nil {
		a.ToastError("Failed to update favorites", err.Error())
		return
	}
	a.noteDetailCache.delete(noteID)
	_ = a.st.Refresh(context.Background())
	a.mu.Lock()
	if a.activeNote != nil && a.activeNote.ID == noteID {
		cp := *a.activeNote
		cp.Pinned = !currentlyPinned
		a.activeNote = &cp
	}
	a.mu.Unlock()
}

// ToggleWhiteboardPin toggles the favorite/pinned flag on wbID.
func (a *App) ToggleWhiteboardPin(wbID string, currentlyPinned bool) {
	ops := a.st.NoteOps()
	if ops == nil || wbID == "" {
		return
	}
	next := model.FlexBool(!currentlyPinned)
	if _, err := ops.UpdateWhiteboard(context.Background(), wbID, noteops.UpdateWhiteboardInput{Pinned: &next}); err != nil {
		a.ToastError("Failed to update favorites", err.Error())
		return
	}
	if a.wbID == wbID {
		a.wbPinned = !currentlyPinned
	}
	_ = a.st.Refresh(context.Background())
}

// DuplicateNote creates a "<title> (Copy)" copy of noteID in the same folder and opens it.
func (a *App) DuplicateNote(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	src, err := ops.GetNote(context.Background(), noteID)
	if err != nil || src == nil {
		a.ToastError("Failed to duplicate note", "Could not read source note")
		return
	}
	copyTitle := noteDisplayTitle(src.Title, src.Excerpt) + " (Copy)"
	dupIn := noteops.CreateNoteInput{
		Title:       copyTitle,
		ContentJSON: src.ContentJSON,
		FolderID:    src.FolderID,
		DatabaseID:  src.DatabaseID,
		Database:    src.DatabaseID != nil && strings.TrimSpace(*src.DatabaseID) != "",
		Tags:        src.Tags,
		Hidden:      model.FlexBool(src.Hidden),
	}
	created, err := ops.CreateNote(context.Background(), dupIn)
	if err != nil {
		a.ToastError("Failed to duplicate note", err.Error())
		return
	}
	if w, ok := a.st.Prefs().NotePageWidths[noteID]; ok && strings.TrimSpace(w) != "" {
		a.SetNotePageWidth(created.ID, w)
	}
	_ = a.st.Refresh(context.Background())
	a.loadNoteDetailIntoEditor(created)
	a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: created.ID})
	a.ToastSuccess("Note duplicated", copyTitle)
}

// DuplicateWhiteboard creates a "<title> (Copy)" copy of wbID in the same folder and opens it.
func (a *App) DuplicateWhiteboard(wbID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(wbID) == "" {
		return
	}
	if a.wbID == wbID && a.wbHandle != nil {
		_ = a.wbHandle.FlushSave()
	}
	src, err := ops.GetWhiteboard(context.Background(), wbID)
	if err != nil || src == nil {
		a.ToastError("Failed to duplicate canvas", "Could not read source canvas")
		return
	}
	copyTitle := whiteboardDisplayTitle(src.Title) + " (Copy)"
	created, err := ops.CreateWhiteboard(context.Background(), noteops.CreateWhiteboardInput{
		Title:        copyTitle,
		FolderID:     src.FolderID,
		SceneJSON:    src.SceneJSON,
		ThumbnailSVG: src.ThumbnailSVG,
	})
	if err != nil {
		a.ToastError("Failed to duplicate canvas", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.syncWhiteboardHeader(created.ID)
	a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: created.ID})
	a.ToastSuccess("Canvas duplicated", copyTitle)
}

// DeleteNoteToTrash soft-deletes noteID and offers a one-click Undo toast.
func (a *App) DeleteNoteToTrash(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" {
		return
	}
	var parentCandidates []string
	if sum, ok := a.st.FindNote(noteID); ok && sum.FolderID != nil {
		parentCandidates = folderAncestorIDs(a.st.Snapshot().Folders, *sum.FolderID)
	}
	if a.activeNoteID == noteID {
		_ = a.flushActiveNoteForSwitch()
	} else {
		_ = a.drainPendingSwitchSaves(noteID)
	}
	if _, err := ops.DeleteNote(context.Background(), noteID, false); err != nil {
		a.ToastError("Failed to move to Trash", err.Error())
		return
	}
	a.noteDetailCache.delete(noteID)
	a.searchHeadingLRU.invalidateNote(noteID)
	_ = a.st.Refresh(context.Background())
	if cur := a.st.History().Current(); cur.Kind == state.NavNote && cur.ID == noteID {
		a.navigateToNearestVisibleFolder(parentCandidates)
	}
	id := noteID
	a.ToastUndo("Moved to Trash", func() { a.RestoreNote(id) })
}

// RestoreNote restores a soft-deleted note from Trash.
func (a *App) RestoreNote(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" {
		return
	}
	if _, err := ops.RestoreNote(context.Background(), noteID); err != nil {
		a.ToastError("Failed to restore note", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("Note restored")
}

// DeleteWhiteboardToTrash soft-deletes wbID and offers a one-click Undo toast.
func (a *App) DeleteWhiteboardToTrash(wbID string) {
	ops := a.st.NoteOps()
	if ops == nil || wbID == "" {
		return
	}
	var parentCandidates []string
	if sum, ok := a.st.FindWhiteboard(wbID); ok && sum.FolderID != nil {
		parentCandidates = folderAncestorIDs(a.st.Snapshot().Folders, *sum.FolderID)
	}
	if a.wbID == wbID && a.wbHandle != nil {
		_ = a.wbHandle.FlushSave()
	}
	if _, err := ops.DeleteWhiteboard(context.Background(), wbID, false); err != nil {
		a.ToastError("Failed to move to Trash", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	if cur := a.st.History().Current(); cur.Kind == state.NavWhiteboard && cur.ID == wbID {
		a.navigateToNearestVisibleFolder(parentCandidates)
	}
	id := wbID
	a.ToastUndo("Canvas moved to Trash", func() { a.RestoreWhiteboard(id) })
}

// RestoreWhiteboard restores a soft-deleted whiteboard from Trash.
func (a *App) RestoreWhiteboard(wbID string) {
	ops := a.st.NoteOps()
	if ops == nil || wbID == "" {
		return
	}
	if _, err := ops.RestoreWhiteboard(context.Background(), wbID); err != nil {
		a.ToastError("Failed to restore canvas", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("Canvas restored")
}

// DeleteFolderToTrash soft-deletes folderID and offers a one-click Undo toast.
func (a *App) DeleteFolderToTrash(folderID string) {
	ops := a.st.NoteOps()
	if ops == nil || folderID == "" {
		return
	}
	preSnap := a.st.Snapshot()
	var parentCandidates []string
	if fld, ok := a.st.FindFolder(folderID); ok && fld.ParentID != nil {
		parentCandidates = folderAncestorIDs(preSnap.Folders, *fld.ParentID)
	}
	cur := a.st.History().Current()
	navAffected := false
	switch cur.Kind {
	case state.NavFolder:
		navAffected = folderHasAncestor(preSnap.Folders, cur.ID, folderID)
	case state.NavNote:
		if n, ok := a.st.FindNote(cur.ID); ok {
			if n.FolderID != nil && folderHasAncestor(preSnap.Folders, *n.FolderID, folderID) {
				navAffected = true
			} else if n.DatabaseID != nil {
				if db, ok := a.st.FindDatabase(strings.TrimSpace(*n.DatabaseID)); ok && db.FolderID != nil {
					navAffected = folderHasAncestor(preSnap.Folders, *db.FolderID, folderID)
				}
			}
		}
	case state.NavWhiteboard:
		if wb, ok := a.st.FindWhiteboard(cur.ID); ok && wb.FolderID != nil {
			navAffected = folderHasAncestor(preSnap.Folders, *wb.FolderID, folderID)
		}
	case state.NavDatabase:
		if db, ok := a.st.FindDatabase(cur.ID); ok && db.FolderID != nil {
			navAffected = folderHasAncestor(preSnap.Folders, *db.FolderID, folderID)
		}
	}
	if _, err := ops.DeleteFolder(context.Background(), folderID, false); err != nil {
		a.ToastError("Failed to move to Trash", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	if navAffected {
		a.navigateToNearestVisibleFolder(parentCandidates)
	}
	id := folderID
	a.ToastUndo("Folder moved to Trash", func() { a.RestoreFolder(id) })
}

// RestoreFolder restores a soft-deleted folder from Trash.
func (a *App) RestoreFolder(folderID string) {
	ops := a.st.NoteOps()
	if ops == nil || folderID == "" {
		return
	}
	if _, err := ops.RestoreFolder(context.Background(), folderID); err != nil {
		a.ToastError("Failed to restore folder", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess("Folder restored")
}

// UpdateDesktopSettings persists a patch to DesktopSettingsStore and refreshes state.
func (a *App) UpdateDesktopSettings(patch config.DesktopSettingsPatch) error {
	store := a.st.Settings()
	if store == nil {
		return nil
	}
	if _, err := store.Update(patch); err != nil {
		a.ToastError("Failed to update settings", err.Error())
		return err
	}
	_ = a.st.Refresh(context.Background())
	return nil
}

// CopyNoteMarkdown copies noteID's Markdown representation to the system clipboard.
func (a *App) CopyNoteMarkdown(c *ui.Context, noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	_, md, err := ops.ExportNoteMarkdown(context.Background(), noteID)
	if err != nil {
		a.ToastError("Failed to copy Markdown", err.Error())
		return
	}
	if c != nil {
		c.WriteClipboard(md)
	}
	a.ToastSuccess("Copied Markdown")
}

// ExportNoteMarkdown exports noteID as a .md file using the native save dialog.
func (a *App) ExportNoteMarkdown(noteID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	a.flushNoteBeforeExport(noteID)
	filename, md, err := ops.ExportNoteMarkdown(context.Background(), noteID)
	if err != nil {
		a.ToastError("Failed to export Markdown", err.Error())
		return
	}
	a.saveFileWithDialog(filename, []byte(md), "Markdown", []string{"md"})
}

func (a *App) flushNoteBeforeExport(noteID string) {
	if a == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	if a.activeNoteID == noteID {
		a.flushActiveNote()
	}
	if a.IsSplitOpen() && a.split.noteID == noteID {
		_ = a.FlushSplitView()
	}
	if cs := a.colState(); cs != nil && cs.peekNoteID == noteID {
		_ = a.flushPeekNote()
	}
}

// ExportNoteHTML exports noteID as a standalone self-contained .html file using the native save dialog.
func (a *App) ExportNoteHTML(noteID string) {
	if a == nil || a.st == nil {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	a.flushNoteBeforeExport(noteID)
	svc := export.NewService(ops, a.st.BlobService())
	_, filename, _, data, err := svc.ExportNote(context.Background(), noteID, export.FormatHTML, export.ThemeAuto)
	if err != nil {
		a.ToastError("Failed to export HTML", err.Error())
		return
	}
	a.saveFileWithDialog(filename, data, "HTML Document", []string{"html"})
}

// ExportNotePDF exports noteID as a pure-Go .pdf document using the native save dialog.
func (a *App) ExportNotePDF(noteID string) {
	if a == nil || a.st == nil {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return
	}
	a.flushNoteBeforeExport(noteID)
	svc := export.NewService(ops, a.st.BlobService())
	_, filename, _, data, err := svc.ExportNote(context.Background(), noteID, export.FormatPDF, export.ThemeAuto)
	if err != nil {
		a.ToastError("Failed to export PDF", err.Error())
		return
	}
	a.saveFileWithDialog(filename, data, "PDF Document", []string{"pdf"})
}

// ExportWorkspaceZip exports the entire workspace to a .zip backup archive.
func (a *App) ExportWorkspaceZip() {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.FlushAll()
	var buf bytes.Buffer
	if err := ops.ExportWorkspaceZip(context.Background(), a.st.BlobService(), &buf, false); err != nil {
		a.ToastError("Failed to export workspace", err.Error())
		return
	}
	name := fmt.Sprintf("mote-backup-%s.zip", time.Now().Format("20060102-1504"))
	a.saveFileWithDialog(name, buf.Bytes(), "ZIP Archive", []string{"zip"})
}

// TriggerImportFolder opens a native folder picker, packs all Markdown files and local relative
// image assets into an archive copy, and imports them into the workspace.
func (a *App) TriggerImportFolder() {
	a.mu.Lock()
	custom := a.openImportFolderFn
	a.mu.Unlock()
	if custom != nil {
		dir, err := custom()
		if err != nil {
			a.ToastError("Failed to select import folder", err.Error())
			return
		}
		if strings.TrimSpace(dir) != "" {
			a.importMarkdownFolder(dir)
		}
		return
	}

	go func() {
		var (
			paths    []string
			err      error
			panicHit bool
		)
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:     "Import Markdown Folder",
				Directory: true,
				Multiple:  false,
			})
		}()
		if panicHit {
			a.ToastError("Failed to select import folder", "Native folder picker is unavailable")
			return
		}
		if err != nil {
			a.ToastError("Failed to select import folder", err.Error())
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		a.importMarkdownFolder(paths[0])
	}()
}

func (a *App) importMarkdownFolder(dir string) {
	cleaned := strings.TrimSpace(dir)
	if cleaned == "" {
		return
	}
	zipBytes, mdCount, err := packDirectoryMarkdownToZipCopy(cleaned)
	if err != nil {
		a.ToastError("Failed to scan folder", err.Error())
		return
	}
	if mdCount == 0 {
		a.ToastInfo("No Markdown files found", filepath.Base(cleaned))
		return
	}
	name := filepath.Base(cleaned)
	if strings.TrimSpace(name) == "" || name == "." || name == string(filepath.Separator) {
		name = "folder"
	}
	a.ImportFiles([]ImportFile{{
		Name: name + ".zip",
		Data: zipBytes,
	}})
}

// TriggerImport opens a native file picker for .md/.markdown/.zip files and imports them.
func (a *App) TriggerImport() {
	a.mu.Lock()
	custom := a.openImportFilesFn
	a.mu.Unlock()
	if custom != nil {
		files, err := custom()
		if err != nil {
			a.ToastError("Failed to select import files", err.Error())
			return
		}
		if len(files) > 0 {
			a.ImportFiles(files)
		}
		return
	}

	go func() {
		var (
			paths    []string
			err      error
			panicHit bool
		)
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    "Import Markdown or Zip Archive",
				Multiple: true,
				Filters: []mygo.FileFilter{
					{Name: "Markdown / Zip", Extensions: []string{"md", "markdown", "zip"}},
				},
			})
		}()

		if panicHit {
			a.ToastError("Failed to select import files", "Native file picker is unavailable")
			return
		}
		if err != nil {
			a.ToastError("Failed to select import files", err.Error())
			return
		}
		if len(paths) == 0 {
			return
		}
		files := make([]ImportFile, 0, len(paths))
		for _, p := range paths {
			data, readErr := os.ReadFile(p)
			if readErr != nil {
				a.ToastError("Failed to read file", filepath.Base(p)+": "+readErr.Error())
				continue
			}
			files = append(files, ImportFile{Name: filepath.Base(p), Path: p, Data: data})
		}
		if len(files) > 0 {
			a.ImportFiles(files)
		}
	}()
}

// ImportFiles imports Markdown and Zip files asynchronously into noteops.
func (a *App) ImportFiles(files []ImportFile) {
	ops := a.st.NoteOps()
	if ops == nil || len(files) == 0 {
		return
	}
	go func() {
		var (
			totalNotes   int
			totalFolders int
			totalBlobs   int
			totalLinks   int
			mdFiles      []noteops.ImportMarkdownFile
		)
		for _, f := range files {
			data, err := f.ReadAll()
			if err != nil {
				a.ToastError("Failed to read file", f.Name+": "+err.Error())
				continue
			}
			ext := strings.ToLower(filepath.Ext(f.Name))
			switch ext {
			case ".zip":
				res, err := ops.ImportZipBytes(context.Background(), a.st.BlobService(), data, "")
				if err != nil {
					a.ToastError("Failed to import Zip", err.Error())
					continue
				}
				totalNotes += res.NotesCreated
				totalFolders += res.FoldersCreated
				totalBlobs += res.BlobsCreated
				totalLinks += res.LinksResolved
			case ".md", ".markdown":
				mdFiles = append(mdFiles, noteops.ImportMarkdownFile{
					Path:    f.Name,
					Content: string(data),
				})
			}
		}
		if len(mdFiles) > 0 {
			res, err := ops.ImportMarkdown(context.Background(), noteops.ImportMarkdownInput{Files: mdFiles})
			if err != nil {
				a.ToastError("Failed to import Markdown", err.Error())
			} else if res != nil {
				totalNotes += res.NotesCreated
				totalFolders += res.FoldersCreated
				totalBlobs += res.BlobsCreated
				totalLinks += res.LinksResolved
			}
		}
		_ = a.st.Refresh(context.Background())
		if totalNotes > 0 || totalFolders > 0 {
			a.ToastSuccess("Import complete", fmt.Sprintf("Imported %d notes, %d folders, %d images, %d links resolved",
				totalNotes, totalFolders, totalBlobs, totalLinks))
		}
	}()
}

func (a *App) saveFileWithDialog(defaultName string, data []byte, filterName string, exts []string) {
	a.mu.Lock()
	custom := a.saveFileFn
	a.mu.Unlock()
	if custom != nil {
		path, err := custom(defaultName, data, filterName, exts)
		if err != nil {
			a.ToastError("Export failed", err.Error())
			return
		}
		if path != "" {
			a.ToastSuccess("Exported", path)
		}
		return
	}

	dataDir := a.st.DataDir()
	go func() {
		dir := defaultExportDir(dataDir)
		defaultPath := filepath.Join(dir, defaultName)
		outPath := ""
		var dialogErr error
		func() {
			defer func() {
				if recover() != nil {
					outPath = defaultPath
				}
			}()
			chosen, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
				Title:       "Export File",
				DefaultPath: defaultPath,
				Filters:     []mygo.FileFilter{{Name: filterName, Extensions: exts}},
			})
			if err != nil {
				dialogErr = err
				return
			}
			outPath = chosen
		}()
		if dialogErr != nil {
			a.ToastError("Export failed", dialogErr.Error())
			return
		}

		if outPath == "" {
			return
		}
		var saveErr error
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			saveErr = err
		} else {
			saveErr = os.WriteFile(outPath, data, 0o644)
		}
		if saveErr != nil {
			a.ToastError("Export failed", saveErr.Error())
			return
		}
		a.ToastSuccess("Exported", outPath)
	}()
}

// SetMainHTMLRenderer binds the main desktop window's on-demand sandboxed HTML block renderer.
func (a *App) SetMainHTMLRenderer(fn func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool) {
	a.htmlRendererMu.Lock()
	a.mainHTMLRenderer = fn
	a.htmlRendererMu.Unlock()
}

// SetMainHTMLStateRenderer binds the stateful sandboxed HTML block renderer (`window.mote.getState/setState`).
func (a *App) SetMainHTMLStateRenderer(fn func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool) {
	a.htmlRendererMu.Lock()
	a.mainHTMLStateRenderer = fn
	a.htmlRendererMu.Unlock()
}

// SetMainHTMLSnapshotLookup binds a zero-WebView Retina snapshot lookup for Home/Folder grid previews.
func (a *App) SetMainHTMLSnapshotLookup(fn func(htmlHash [32]byte, dark bool) *ui.Bitmap) {
	a.htmlRendererMu.Lock()
	a.mainHTMLSnapshotLookup = fn
	a.htmlRendererMu.Unlock()
}

func (a *App) lookupHTMLSnapshotBitmap(htmlHash [32]byte, dark bool) *ui.Bitmap {
	if a == nil || htmlHash == ([32]byte{}) {
		return nil
	}
	a.htmlRendererMu.RLock()
	fn := a.mainHTMLSnapshotLookup
	a.htmlRendererMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(htmlHash, dark)
}

// SetMainMediaPreview binds the main desktop window's lazy in-app PDF preview and inline audio controller hooks,
// refreshing any already-constructed main-window block editors so they immediately reflect in-app media support.
func (a *App) SetMainMediaPreview(hooks MainMediaPreviewHooks) {
	if a == nil {
		return
	}
	a.mainMediaMu.Lock()
	a.mainMediaPreview = hooks
	a.mainMediaMu.Unlock()

	if a.noteEditor != nil {
		var curID string
		var curDoc json.RawMessage
		a.mu.Lock()
		curID = a.activeNoteID
		if a.activeNote != nil {
			curDoc = append(json.RawMessage(nil), a.activeNote.ContentJSON...)
		}
		a.mu.Unlock()
		if curID != "" {
			if live := a.noteEditor.GetDocumentJSON(); len(live) > 0 {
				curDoc = append(json.RawMessage(nil), live...)
			}
		}
		nextEd := editor.New(a.buildEditorDeps())
		a.wireNoteEditorDirectActions(nextEd)
		if curID != "" && len(curDoc) > 0 {
			nextEd.SetDocument(curID, curDoc)
		}
		a.mu.Lock()
		a.noteEditor = nextEd
		a.noteExtVer++
		a.mu.Unlock()
	}

	if a.split.noteEditor != nil {
		var splitID string
		var splitDoc json.RawMessage
		a.mu.Lock()
		splitID = a.split.noteID
		if a.split.note != nil {
			splitDoc = append(json.RawMessage(nil), a.split.note.ContentJSON...)
		}
		a.mu.Unlock()
		if splitID != "" {
			if live := a.split.noteEditor.GetDocumentJSON(); len(live) > 0 {
				splitDoc = append(json.RawMessage(nil), live...)
			}
		}
		nextSplitEd := editor.New(a.buildEditorDeps())
		a.wireNoteEditorDirectActions(nextSplitEd)
		if splitID != "" && len(splitDoc) > 0 {
			nextSplitEd.SetDocument(splitID, splitDoc)
		}
		a.mu.Lock()
		a.split.noteEditor = nextSplitEd
		a.split.noteExtVer++
		a.mu.Unlock()
	}

	a.mu.Lock()
	a.peekEditor = nil
	a.historyPreviewEditor = nil
	clear(a.wbNoteEditors)
	a.wbNoteEditorOrder = a.wbNoteEditorOrder[:0]
	a.mu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

// StopMainMediaPreview closes any active in-app PDF preview and stops in-app audio playback.
func (a *App) StopMainMediaPreview() {
	if a == nil {
		return
	}
	a.mainMediaMu.RLock()
	stopFn := a.mainMediaPreview.StopAll
	closePDF := a.mainMediaPreview.OnClosePDFView
	a.mainMediaMu.RUnlock()
	if stopFn != nil {
		stopFn()
		return
	}
	if closePDF != nil {
		closePDF()
	}
}

func (a *App) closeMainPDFView() {
	if a == nil {
		return
	}
	a.mainMediaMu.RLock()
	closePDF := a.mainMediaPreview.OnClosePDFView
	a.mainMediaMu.RUnlock()
	if closePDF != nil {
		closePDF()
	}
}

// NavigateFromHTMLBridge handles `window.mote.navigate(target, { split })` IPC requests
// from sandboxed HTML blocks (`mote://...`, `[[Title]]`, or note ID/title).
func (a *App) NavigateFromHTMLBridge(rawTarget string, split bool) {
	if a == nil {
		return
	}
	trimmed := strings.TrimSpace(rawTarget)
	if trimmed == "" {
		return
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "mote://") {
		parsed, err := model.ParseDeepLink(trimmed)
		if err != nil {
			return
		}
		if split {
			parsed.Split = true
		}
		_ = a.EnqueueDeepLink(model.FormatDeepLink(parsed))
		return
	}
	if strings.HasPrefix(trimmed, "[[") && strings.HasSuffix(trimmed, "]]") {
		inner := strings.TrimSpace(trimmed[2 : len(trimmed)-2])
		targetPart, _, _ := strings.Cut(inner, "|")
		noteRef, heading, _ := strings.Cut(targetPart, "#")
		noteRef = strings.TrimSpace(noteRef)
		if noteRef == "" {
			return
		}
		_ = a.EnqueueDeepLink(model.FormatDeepLink(model.DeepLinkTarget{
			Kind:    model.DeepLinkNote,
			Ref:     noteRef,
			Heading: strings.TrimSpace(heading),
			Split:   split,
		}))
		return
	}
	_ = a.EnqueueDeepLink(model.FormatDeepLink(model.DeepLinkTarget{
		Kind:  model.DeepLinkNote,
		Ref:   trimmed,
		Split: split,
	}))
}

// QueryCollectionForHTMLBridge handles `window.mote.queryCollection(ref, { view, limit })`
// read-only IPC queries, strictly rejecting EffectiveHidden collections outside RouteHidden.
func (a *App) QueryCollectionForHTMLBridge(ref, view string, limit int) (json.RawMessage, error) {
	if a == nil || a.st == nil {
		return nil, fmt.Errorf("workspace is not active")
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return nil, fmt.Errorf("noteops unavailable")
	}
	inHidden := a.route == RouteHidden
	snap := a.st.Snapshot()
	db, isHidden, ok := a.resolveDeepLinkCollection(snap, ref, inHidden)
	if !ok {
		return nil, fmt.Errorf("collection %q not found", ref)
	}
	if isHidden && !inHidden {
		return nil, fmt.Errorf("collection %q is in Hidden Space", ref)
	}

	ctx := context.Background()
	detail, err := ops.GetCollection(ctx, db.ID)
	if err != nil {
		return nil, err
	}
	if detail != nil && (detail.EffectiveHidden || detail.Hidden) && !inHidden {
		return nil, fmt.Errorf("collection %q is in Hidden Space", ref)
	}

	effLimit := limit
	if effLimit <= 0 {
		effLimit = 100
	} else if effLimit > 500 {
		effLimit = 500
	}
	recRes, err := ops.ListCollectionRecords(ctx, db.ID, strings.TrimSpace(view), effLimit, 0)
	if err != nil {
		return nil, err
	}
	var records []noteops.CollectionRecord
	total := 0
	viewID, viewName, viewType := "", "", ""
	if recRes != nil {
		viewID = recRes.ViewID
		viewName = recRes.ViewName
		viewType = recRes.ViewType
		for _, rec := range recRes.Records {
			if !inHidden && (rec.EffectiveHidden || rec.Hidden) {
				continue
			}
			records = append(records, rec)
		}
		total = recRes.Total
		if !inHidden && len(records) < len(recRes.Records) {
			total = len(records)
		}
	}
	if records == nil {
		records = []noteops.CollectionRecord{}
	}

	payload := map[string]any{
		"collection": detail,
		"properties": func() any {
			if detail != nil {
				return detail.Properties
			}
			return []noteops.CollectionPropertyInfo{}
		}(),
		"views": func() any {
			if detail != nil {
				return detail.Views
			}
			return []noteops.CollectionViewInfo{}
		}(),
		"view_id":   viewID,
		"view_name": viewName,
		"view_type": viewType,
		"records":   records,
		"rows":      records,
		"total":     total,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encoded), nil
}

// --- Shared Editor Deps Builder ---

func (a *App) buildEditorDeps() contracts.BlockEditorDeps {
	a.mainMediaMu.RLock()
	media := a.mainMediaPreview
	a.mainMediaMu.RUnlock()

	return contracts.BlockEditorDeps{
		Renderer:            a.renderer,
		Now:                 a.templateNow,
		GetBlobBitmap:       a.st.GetBlobBitmap,
		GetBlobBytes:        a.getEditorBlobBytes,
		GetLastCodeLanguage: func() string { return a.st.Prefs().LastCodeLanguage },
		OnCodeLanguageUsed:  func(lang string) { a.SetLastCodeLanguage(lang) },
		RenderHTMLBlock: func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
			a.htmlRendererMu.RLock()
			fn := a.mainHTMLRenderer
			a.htmlRendererMu.RUnlock()
			if fn == nil {
				return false
			}
			return fn(c, slotKey, rawHTML, width, dark)
		},
		RenderHTMLBlockState: func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
			a.htmlRendererMu.RLock()
			stateFn := a.mainHTMLStateRenderer
			plainFn := a.mainHTMLRenderer
			a.htmlRendererMu.RUnlock()
			if stateFn != nil {
				return stateFn(c, slotKey, rawHTML, stateJSON, width, dark, onSetState)
			}
			if plainFn != nil {
				return plainFn(c, slotKey, rawHTML, width, dark)
			}
			return false
		},
		OnPreviewPDF: func() func(sha256, filename string, pageCount int) bool {
			if media.RenderPDFView == nil && media.OnPreviewPDF == nil {
				return nil
			}
			return func(sha256, filename string, pageCount int) bool {
				return a.OpenSplitPDF(sha256, filename, pageCount)
			}
		}(),
		IsPDFPreviewActive: func(sha256 string) bool {
			return a.IsSplitPDFActive(sha256)
		},
		// Workspace editors open PDFs side-by-side in the right Split View column via OnPreviewPDF
		// instead of a blocking modal lightbox; floating secondary windows (PinnedNote / ExternalMD)
		// override RenderPDFView with their own window hook.
		RenderPDFView:  nil,
		OnClosePDFView: media.OnClosePDFView,
		OnToggleAudio:  media.OnToggleAudio,
		OnSeekAudio:    media.OnSeekAudio,
		GetAudioState:  media.GetAudioState,
		OnOpenNoteLink: func(targetID, label, heading string) {
			a.handleOpenNoteLink(targetID, label, heading)
		},
		OnOpenNoteLinkSplit: func(targetID, label, heading string) {
			a.handleOpenNoteLinkSplit(targetID, label, heading)
		},
		GetNoteHoverPreview: func(targetID, label string) (*contracts.NoteHoverPreview, bool) {
			return a.getEditorNoteHoverPreview(targetID, label)
		},
		FetchNotePreview: func(target, heading, blockID string) (*contracts.TranscludedPreview, bool) {
			return a.fetchEditorNoteTransclusionPreview(target, heading, blockID)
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
			in := noteops.CreateNoteInput{
				Title:    strings.TrimSpace(title),
				FolderID: folderID,
			}
			if a.route == RouteHidden {
				inHiddenFolder := false
				if folderID != nil && *folderID != "" {
					_, inHiddenFolder = a.st.FindHiddenFolder(*folderID)
				}
				if !inHiddenFolder {
					in.Hidden = model.FlexBool(true)
				}
			}
			created, err := ops.CreateNote(context.Background(), in)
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
		OnUploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			return a.uploadBlob(filename, mimeType, data)
		},
		OnFetchExternalImage: func(rawURL string) (*contracts.UploadedBlob, error) {
			snap := a.st.Snapshot()
			if !snap.DesktopSettings.AutoLocalizeImages {
				return nil, fmt.Errorf("automatic external image localization is disabled in settings")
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
				Title:      "Embedded Canvas",
				IsEmbedded: model.FlexBool(true),
				Hidden:     model.FlexBool(a.route == RouteHidden),
			})
			if err != nil {
				return "", "", err
			}
			_ = a.st.Refresh(context.Background())
			return wb.ID, wb.Title, nil
		},
		OnConvertMermaidToWhiteboard: func(mermaidCode string) (string, string, error) {
			return a.convertMermaidToEmbeddedWhiteboard(mermaidCode)
		},
		OnOpenWhiteboardModal: func(wbID string) {
			a.openWhiteboardModal(wbID)
		},
		GetWhiteboardSummary: func(wbID string) (*model.WhiteboardSummary, bool) {
			return a.lookupWhiteboardSummaryCached(wbID)
		},
		RenderEmbeddedWhiteboard: func(c *ui.Context, wbID string, height float32) {
			a.renderEmbeddedWhiteboardBlock(c, wbID, height)
		},
		ListCollections: func() []contracts.CollectionSummary {
			snap := a.st.Snapshot()
			idx := a.workspaceIdx(snap)
			out := make([]contracts.CollectionSummary, 0, len(snap.Databases))
			for _, db := range snap.Databases {
				if !isVisibleCollection(db) {
					continue
				}
				name := strings.TrimSpace(db.Name)
				if name == "" {
					name = "Untitled"
				}
				out = append(out, contracts.CollectionSummary{
					ID:          db.ID,
					Name:        name,
					RecordCount: idx.colRowCounts[db.ID],
				})
			}
			return out
		},
		OnCreateCollection: func() (string, string, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return "", "", fmt.Errorf("noteops unavailable")
			}
			colIn := noteops.CreateDatabaseInput{
				Name:     "Untitled",
				Template: "tasks",
			}
			if a.route == RouteHidden {
				colIn.Hidden = model.FlexBool(true)
			}
			created, err := ops.CreateDatabase(context.Background(), colIn)
			if err != nil {
				return "", "", err
			}
			_ = a.st.Refresh(context.Background())
			return created.ID, created.Name, nil
		},
		OnOpenCollection: func(dbID string) {
			a.OpenCollection(dbID)
		},
		RenderEmbeddedCollection: func(c *ui.Context, blockID, dbID string, readOnly, compact bool) {
			a.renderEmbeddedCollectionBlock(c, blockID, dbID, readOnly, compact)
		},
		OnBlockDeleted: func(label string, undo func()) {
			if strings.TrimSpace(label) == "" {
				label = "block"
			}
			a.ToastUndo("Deleted "+label, undo)
		},
		OnCreateComment: func(noteID string, in noteops.CreateCommentInput) (*model.CommentThread, error) {
			return a.createCommentForNote(noteID, in)
		},
		OnReplyComment: func(threadID, body string) (*model.CommentThread, error) {
			return a.replyCommentThread(threadID, body)
		},
		OnEditCommentMessage: func(messageID, body string) (*model.CommentThread, error) {
			return a.editCommentMessage(messageID, body)
		},
		OnResolveComment: func(threadID string, resolved bool) (*model.CommentThread, error) {
			return a.resolveCommentThread(threadID, resolved)
		},
		OnDeleteComment: func(id string) error {
			return a.deleteCommentItem(id)
		},
		OnActiveCommentChange: func(threadID string) {
			a.activeCommentThreadID = threadID
			a.st.Invalidate()
		},
		OnEditTags: func() {
			if cs := a.colState(); cs != nil && cs.peekNoteID != "" {
				a.startNoteTagEditing(cs.peekNoteID)
				return
			}
			if a.activeNoteID != "" {
				a.startNoteTagEditing(a.activeNoteID)
			}
		},
		Invalidate: func() {
			if a.st != nil {
				a.st.InvalidateScoped(state.InvalidateMain, "")
			}
		},
	}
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
		if _, isHidden := a.st.FindHiddenNote(id); isHidden {
			if a.route == RouteHidden {
				a.noteScrollHeading = strings.TrimSpace(heading)
				a.openHiddenItem("note", id)
				return
			}
			a.ToastInfo("This note is in Hidden", fmt.Sprintf("Open Hidden (%s) to view it.", design.FormatShortcut("⌘⇧H")))
			return
		}
	}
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
	for _, n := range snap.HiddenNotes {
		if strings.EqualFold(strings.TrimSpace(n.Title), lbl) {
			if a.route == RouteHidden {
				a.noteScrollHeading = strings.TrimSpace(heading)
				a.openHiddenItem("note", n.ID)
				return
			}
			a.ToastInfo("This note is in Hidden", fmt.Sprintf("Open Hidden (%s) to view it.", design.FormatShortcut("⌘⇧H")))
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
	linkIn := noteops.CreateNoteInput{
		Title:    lbl,
		FolderID: folderID,
	}
	if a.route == RouteHidden {
		inHiddenFolder := false
		if folderID != nil && *folderID != "" {
			_, inHiddenFolder = a.st.FindHiddenFolder(*folderID)
		}
		if !inHiddenFolder {
			linkIn.Hidden = model.FlexBool(true)
		}
	}
	created, err := ops.CreateNote(context.Background(), linkIn)
	if err != nil {
		a.ToastError("Failed to create linked note", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.noteScrollHeading = strings.TrimSpace(heading)
	a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: created.ID})
}

func (a *App) handleOpenNoteLinkSplit(targetID, label, heading string) {
	inHidden := a.route == RouteHidden
	snap := a.st.Snapshot()

	var resolved noteops.NoteSummary
	var isHidden, ok bool
	if id := strings.TrimSpace(targetID); id != "" {
		resolved, isHidden, ok = a.resolveDeepLinkNote(snap, id, inHidden)
	}
	if !ok && strings.TrimSpace(label) != "" {
		resolved, isHidden, ok = a.resolveDeepLinkNote(snap, label, inHidden)
	}
	if ok {
		if isHidden && !inHidden {
			a.ToastInfo("Hidden Space", "Unlock or open Hidden Space (⌘⇧H) to view this item")
			return
		}
		a.OpenSplitNote(resolved.ID)
		if h := strings.TrimSpace(heading); h != "" {
			a.setPendingSplitScroll(h, "")
			if a.split.noteEditor != nil && a.split.noteID == resolved.ID {
				a.split.noteEditor.ScrollToHeading(h)
			}
		}
		return
	}

	lbl := strings.TrimSpace(label)
	ops := a.st.NoteOps()
	if lbl == "" || ops == nil {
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
		Hidden:   model.FlexBool(inHidden),
	})
	if err != nil {
		a.ToastError("Failed to create linked note", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	a.OpenSplitNote(created.ID)
}

func (a *App) getEditorNoteHoverPreview(targetID, label string) (*contracts.NoteHoverPreview, bool) {
	if a == nil || a.st == nil {
		return nil, false
	}
	inHidden := a.route == RouteHidden
	snap := a.st.Snapshot()

	var n noteops.NoteSummary
	var isHidden, ok bool
	if id := strings.TrimSpace(targetID); id != "" {
		n, isHidden, ok = a.resolveDeepLinkNote(snap, id, inHidden)
	}
	if !ok && strings.TrimSpace(label) != "" {
		n, isHidden, ok = a.resolveDeepLinkNote(snap, label, inHidden)
	}
	if !ok || (isHidden && !inHidden) {
		return nil, false
	}

	fp := strings.TrimSpace(n.FolderPath)
	if fp == "" && n.FolderID != nil && strings.TrimSpace(*n.FolderID) != "" {
		fid := strings.TrimSpace(*n.FolderID)
		for _, f := range snap.Folders {
			if f.ID == fid && f.DeletedAt == nil {
				if strings.TrimSpace(f.Path) != "" {
					fp = strings.TrimSpace(f.Path)
				} else {
					fp = strings.TrimSpace(f.Name)
				}
				break
			}
		}
	}
	return &contracts.NoteHoverPreview{
		NoteID:       n.ID,
		Title:        noteDisplayTitle(n.Title, n.Excerpt),
		FolderPath:   fp,
		Tags:         append([]string(nil), n.Tags...),
		Excerpt:      strings.TrimSpace(n.Excerpt),
		UpdatedLabel: formatRelativeTime(n.UpdatedAt),
	}, true
}

func (a *App) fetchEditorNoteTransclusionPreview(target, heading, blockID string) (*contracts.TranscludedPreview, bool) {
	if a == nil || a.st == nil {
		return nil, false
	}
	ref := strings.TrimSpace(target)
	cleanHeading := strings.TrimSpace(heading)
	cleanBlockID := strings.TrimSpace(blockID)
	if strings.HasPrefix(ref, "![[") && strings.HasSuffix(ref, "]]") {
		if t, h, b, ok := tiptap.ParseMoteEmbedSyntax(ref); ok {
			ref = strings.TrimSpace(t)
			if cleanHeading == "" {
				cleanHeading = strings.TrimSpace(h)
			}
			if cleanBlockID == "" {
				cleanBlockID = strings.TrimSpace(b)
			}
		}
	}
	if cleanHeading == "" && cleanBlockID == "" {
		if hashIdx := strings.IndexByte(ref, '#'); hashIdx >= 0 {
			frag := strings.TrimSpace(ref[hashIdx+1:])
			ref = strings.TrimSpace(ref[:hashIdx])
			if strings.HasPrefix(frag, "^") {
				cleanBlockID = strings.TrimSpace(frag[1:])
			} else {
				cleanHeading = frag
			}
		}
	}
	cleanHeading = strings.TrimSpace(strings.TrimPrefix(cleanHeading, "#"))
	if cleanBlockID == "" && strings.HasPrefix(cleanHeading, "^") {
		cleanBlockID = strings.TrimSpace(cleanHeading[1:])
		cleanHeading = ""
	}
	cleanBlockID = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(cleanBlockID, "#"), "^"))
	if ref == "" {
		return nil, false
	}
	inHidden := a.route == RouteHidden
	snap := a.st.Snapshot()

	n, isHidden, ok := a.resolveDeepLinkNote(snap, ref, inHidden)
	if !ok || (isHidden && !inHidden) {
		return nil, false
	}

	var rawJSON json.RawMessage
	title := noteDisplayTitle(n.Title, n.Excerpt)
	a.mu.Lock()
	if a.activeNoteID == n.ID && a.activeNote != nil {
		rawJSON = append(json.RawMessage(nil), a.activeNote.ContentJSON...)
		title = noteDisplayTitle(a.noteTitle, a.activeNote.Excerpt)
	} else if a.split.open && a.split.noteID == n.ID && a.split.note != nil {
		rawJSON = append(json.RawMessage(nil), a.split.note.ContentJSON...)
		title = noteDisplayTitle(a.split.noteTitle, a.split.note.Excerpt)
	}
	a.mu.Unlock()

	if len(rawJSON) == 0 {
		if cached, _ := a.noteDetailCache.getMatching(n, false); cached != nil {
			rawJSON = cached.ContentJSON
			title = noteDisplayTitle(cached.Title, cached.Excerpt)
		} else if ops := a.st.NoteOps(); ops != nil {
			if detail, err := ops.GetNoteSkipMarkdown(context.Background(), n.ID); err == nil && detail != nil {
				if !inHidden && (detail.EffectiveHidden || detail.Hidden) {
					return nil, false
				}
				rawJSON = detail.ContentJSON
				title = noteDisplayTitle(detail.Title, detail.Excerpt)
			}
		}
	}

	displayHeading := cleanHeading
	if displayHeading == "" && cleanBlockID != "" {
		displayHeading = "^" + cleanBlockID
	}

	lines, matched := extractTransclusionPreviewLines(rawJSON, cleanHeading, cleanBlockID)
	if !matched && (cleanHeading != "" || cleanBlockID != "") {
		return &contracts.TranscludedPreview{
			NoteID:     n.ID,
			Title:      title,
			Heading:    displayHeading,
			Found:      false,
			NoteExists: true,
		}, true
	}
	if len(lines) == 0 && strings.TrimSpace(n.Excerpt) != "" {
		lines = []string{strings.TrimSpace(n.Excerpt)}
	}
	return &contracts.TranscludedPreview{
		NoteID:       n.ID,
		Title:        title,
		Heading:      displayHeading,
		Lines:        lines,
		PlainExcerpt: strings.Join(lines, "\n"),
		Found:        true,
		NoteExists:   true,
	}, true
}

func extractTransclusionPreviewLines(contentJSON []byte, heading, blockID string) ([]string, bool) {
	if len(bytes.TrimSpace(contentJSON)) == 0 {
		return nil, heading == "" && blockID == ""
	}
	type pmNode struct {
		Type    string         `json:"type"`
		Text    string         `json:"text"`
		Attrs   map[string]any `json:"attrs"`
		Content []pmNode       `json:"content"`
	}
	var doc pmNode
	if err := json.Unmarshal(contentJSON, &doc); err != nil {
		return nil, false
	}

	var flattenText func(nd pmNode) string
	flattenText = func(nd pmNode) string {
		if nd.Type == "text" {
			return nd.Text
		}
		if nd.Type == "noteLink" || nd.Type == "wikilink" {
			if lbl, ok := nd.Attrs["label"].(string); ok && strings.TrimSpace(lbl) != "" {
				return lbl
			}
			if raw, ok := nd.Attrs["rawTarget"].(string); ok && strings.TrimSpace(raw) != "" {
				return raw
			}
		}
		if nd.Type == "hardBreak" {
			return "\n"
		}
		var sb strings.Builder
		for _, ch := range nd.Content {
			t := flattenText(ch)
			if t == "" {
				continue
			}
			if sb.Len() > 0 && ch.Type == "paragraph" {
				sb.WriteByte(' ')
			}
			sb.WriteString(t)
		}
		return sb.String()
	}

	nodeAttrString := func(nd pmNode, key string) string {
		if nd.Attrs == nil {
			return ""
		}
		if s, ok := nd.Attrs[key].(string); ok {
			return strings.TrimSpace(s)
		}
		return ""
	}
	nodeLevel := func(nd pmNode) int {
		if nd.Attrs == nil {
			return 1
		}
		switch v := nd.Attrs["level"].(type) {
		case float64:
			if int(v) > 0 {
				return int(v)
			}
		case int:
			if v > 0 {
				return v
			}
		}
		return 1
	}

	var collectBlockLines func(nd pmNode, out *[]string)
	collectBlockLines = func(nd pmNode, out *[]string) {
		switch nd.Type {
		case "bulletList", "orderedList", "taskList", "blockquote", "callout", "toggle":
			if nd.Type == "toggle" {
				if t := strings.TrimSpace(nodeAttrString(nd, "title")); t != "" {
					*out = append(*out, t)
				}
			}
			for _, ch := range nd.Content {
				collectBlockLines(ch, out)
			}
		default:
			for _, ln := range strings.Split(flattenText(nd), "\n") {
				trimmed := strings.TrimSpace(ln)
				if trimmed != "" {
					*out = append(*out, trimmed)
				}
			}
		}
	}

	matchBlockByID := func(rawBlk string) ([]string, bool) {
		cleanBlk := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(rawBlk, "#"), "^"))
		if cleanBlk == "" {
			return nil, false
		}
		var matchedLines []string
		var findBlk func(nodes []pmNode) bool
		findBlk = func(nodes []pmNode) bool {
			for _, nd := range nodes {
				idAttr := strings.TrimPrefix(strings.TrimPrefix(nodeAttrString(nd, "id"), "#"), "^")
				blockAttr := strings.TrimPrefix(strings.TrimPrefix(nodeAttrString(nd, "blockId"), "#"), "^")
				txt := strings.TrimSpace(flattenText(nd))
				hasTrailAnchor := false
				suffix := "^" + cleanBlk
				if len(txt) >= len(suffix) && strings.EqualFold(txt[len(txt)-len(suffix):], suffix) {
					before := txt[:len(txt)-len(suffix)]
					if before == "" || before[len(before)-1] == ' ' || before[len(before)-1] == '\t' || before[len(before)-1] == '\n' {
						hasTrailAnchor = true
					}
				}
				if (idAttr != "" && strings.EqualFold(idAttr, cleanBlk)) ||
					(blockAttr != "" && strings.EqualFold(blockAttr, cleanBlk)) ||
					hasTrailAnchor {
					collectBlockLines(nd, &matchedLines)
					for i, ln := range matchedLines {
						if len(ln) >= len(suffix) && strings.EqualFold(ln[len(ln)-len(suffix):], suffix) {
							matchedLines[i] = strings.TrimSpace(ln[:len(ln)-len(suffix)])
						}
					}
					return true
				}
				if len(nd.Content) > 0 && findBlk(nd.Content) {
					return true
				}
			}
			return false
		}
		if findBlk(doc.Content) {
			filtered := matchedLines[:0]
			for _, ln := range matchedLines {
				if ln != "" {
					filtered = append(filtered, ln)
				}
			}
			if len(filtered) > 10 {
				filtered = filtered[:10]
			}
			return filtered, true
		}
		return nil, false
	}

	if blockID != "" {
		return matchBlockByID(blockID)
	}

	if heading != "" {
		// Support matching block IDs even without a leading ^ in ![[note#blk_...]]!
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(heading)), "blk_") {
			if blkLines, ok := matchBlockByID(heading); ok {
				return blkLines, true
			}
		}
		lowHeading := strings.ToLower(heading)
		inSection := false
		secLevel := 0
		var lines []string
		for _, nd := range doc.Content {
			isHeading := nd.Type == "heading"
			lvl := nodeLevel(nd)
			txt := strings.TrimSpace(flattenText(nd))
			if !inSection {
				if isHeading && strings.EqualFold(txt, lowHeading) {
					inSection = true
					secLevel = lvl
				} else if (nd.Type == "toggle" || nd.Type == "toggleHeading" || nd.Type == "toggleBlock") && strings.EqualFold(nodeAttrString(nd, "title"), lowHeading) {
					collectBlockLines(nd, &lines)
					if len(lines) > 10 {
						lines = lines[:10]
					}
					return lines, true
				}
				continue
			}
			if isHeading && lvl <= secLevel {
				break
			}
			collectBlockLines(nd, &lines)
			if len(lines) >= 10 {
				lines = lines[:10]
				break
			}
		}
		if inSection {
			return lines, true
		}
		// Fallback: also support custom non-blk_ block IDs referenced as ![[note#blockId]] without ^.
		if blkLines, ok := matchBlockByID(heading); ok {
			return blkLines, true
		}
		return nil, false
	}

	var lines []string
	for _, nd := range doc.Content {
		collectBlockLines(nd, &lines)
		if len(lines) >= 8 {
			lines = lines[:8]
			break
		}
	}
	return lines, true
}

func (a *App) getEditorBlobBytes(sha256 string, maxBytes int) []byte {
	sha := strings.ToLower(strings.TrimSpace(sha256))
	if len(sha) < 4 || a == nil || a.st == nil {
		return nil
	}
	ctx := context.Background()
	if blobSvc := a.st.BlobService(); blobSvc != nil {
		if maxBytes > 0 {
			if meta, err := blobSvc.GetMetadata(ctx, sha); err == nil && meta != nil {
				if rc, _, openErr := blobSvc.OpenRange(ctx, meta, 0, int64(maxBytes)); openErr == nil && rc != nil {
					data, readErr := io.ReadAll(io.LimitReader(rc, int64(maxBytes)))
					_ = rc.Close()
					if readErr == nil && len(data) > 0 {
						return data
					}
				}
			}
		}
		if data, _, err := blobSvc.ReadBytes(ctx, sha); err == nil && len(data) > 0 {
			if maxBytes > 0 && len(data) > maxBytes {
				return data[:maxBytes]
			}
			return data
		}
	}

	// Fallback: direct read from <data_dir>/assets/<sha[:2]>/<sha> (or <data_dir>/assets/<sha>).
	dataDir := strings.TrimSpace(a.st.DataDir())
	if dataDir == "" {
		return nil
	}
	for _, cand := range []string{
		filepath.Join(dataDir, "assets", sha[:2], sha),
		filepath.Join(dataDir, "assets", sha[:2], sha[:4], sha),
		filepath.Join(dataDir, "assets", sha),
	} {
		f, err := os.Open(cand)
		if err != nil {
			continue
		}
		var data []byte
		if maxBytes > 0 {
			data, _ = io.ReadAll(io.LimitReader(f, int64(maxBytes)))
		} else {
			data, _ = io.ReadAll(f)
		}
		_ = f.Close()
		if len(data) > 0 {
			return data
		}
	}
	return nil
}

func (a *App) convertMermaidToEmbeddedWhiteboard(mermaidCode string) (string, string, error) {
	if a == nil || a.st == nil {
		return "", "", fmt.Errorf("workspace is not active")
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return "", "", fmt.Errorf("noteops unavailable")
	}
	scene, err := whiteboard.MermaidToScene(mermaidCode)
	if err != nil {
		return "", "", err
	}
	sceneJSON, err := whiteboard.MarshalScene(scene)
	if err != nil {
		return "", "", err
	}
	svg := whiteboard.SceneToThumbnailSVG(scene, nil)
	if strings.TrimSpace(svg) == "" {
		svg = whiteboard.SceneToSVG(scene, false)
	}

	ctx := context.Background()
	wb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:      "Mermaid Diagram",
		IsEmbedded: model.FlexBool(true),
		Hidden:     model.FlexBool(a.route == RouteHidden),
	})
	if err != nil {
		return "", "", err
	}
	updated, err := ops.UpdateWhiteboard(ctx, wb.ID, noteops.UpdateWhiteboardInput{
		SceneJSON:    &sceneJSON,
		ThumbnailSVG: &svg,
	})
	if err != nil {
		return "", "", err
	}
	_ = a.st.Refresh(ctx)
	if updated != nil {
		return updated.ID, updated.Title, nil
	}
	return wb.ID, wb.Title, nil
}

func (a *App) cacheWhiteboardSummary(snapVer uint64, wbID string, sum *model.WhiteboardSummary) {
	a.mu.Lock()
	if a.wbSummaryCache == nil || a.wbSummaryCacheVer != snapVer {
		a.wbSummaryCache = make(map[string]*model.WhiteboardSummary)
		a.wbSummaryCacheVer = snapVer
	}
	a.wbSummaryCache[wbID] = sum
	a.mu.Unlock()
}

func (a *App) lookupWhiteboardSummaryCached(wbID string) (*model.WhiteboardSummary, bool) {
	id := strings.TrimSpace(wbID)
	if id == "" || a.st == nil {
		return nil, false
	}
	if wb, ok := a.st.FindWhiteboardAny(id); ok {
		cp := wb
		return &cp, true
	}
	if _, isNote := a.st.FindNoteAny(id); isNote {
		return nil, false
	}

	snapVer := a.st.SnapshotVersion()
	a.mu.Lock()
	if a.wbSummaryCache != nil && a.wbSummaryCacheVer == snapVer {
		if cached, ok := a.wbSummaryCache[id]; ok {
			a.mu.Unlock()
			if cached == nil {
				return nil, false
			}
			cp := *cached
			return &cp, true
		}
	}
	a.mu.Unlock()

	snap := a.st.Snapshot()
	snapVer = snap.Version
	for _, dn := range snap.DeletedNotes {
		if dn.ID == id {
			a.cacheWhiteboardSummary(snapVer, id, nil)
			return nil, false
		}
	}
	for _, dn := range snap.DeletedHiddenNotes {
		if dn.ID == id {
			a.cacheWhiteboardSummary(snapVer, id, nil)
			return nil, false
		}
	}
	for _, dwb := range snap.DeletedWhiteboards {
		if dwb.ID == id {
			cp := dwb
			a.cacheWhiteboardSummary(snapVer, id, &cp)
			res := cp
			return &res, true
		}
	}
	for _, dwb := range snap.DeletedHiddenWhiteboards {
		if dwb.ID == id {
			cp := dwb
			a.cacheWhiteboardSummary(snapVer, id, &cp)
			res := cp
			return &res, true
		}
	}

	var found *model.WhiteboardSummary
	if ops := a.st.NoteOps(); ops != nil {
		if wb, err := ops.GetWhiteboard(context.Background(), id); err == nil && wb != nil {
			sum := wb.Summary()
			found = &sum
		}
	}
	a.cacheWhiteboardSummary(snapVer, id, found)
	if found == nil {
		return nil, false
	}
	cp := *found
	return &cp, true
}

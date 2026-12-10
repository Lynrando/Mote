package whiteboard

import (
	"container/list"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	autosaveDebounceMs        = 600
	kappaEllipse              = 0.5522847498
	penDraftChunkSize         = 32
	penDraftChunkOverlap      = 3
	maxPasteOffsetSteps       = 8
	whiteboardClipboardFormat = transfer.Format("application/x-mote-whiteboard-elements+json")
	clipboardJPEGFormat       = transfer.Format("image/jpeg")
)

type vpAnimAxis uint8

const (
	vpAnimX vpAnimAxis = iota
	vpAnimY
	vpAnimZ
)

// Pre-boxed constant keys guarantee at most 3 viewport motion entries in mygo's
// st.motions map for the lifetime of a canvas node, with zero interface boxing allocs.
var (
	vpAnimKeyX any = vpAnimX
	vpAnimKeyY any = vpAnimY
	vpAnimKeyZ any = vpAnimZ
)

// Compile-time check that *Canvas satisfies contracts.WhiteboardHandle.
var _ contracts.WhiteboardHandle = (*Canvas)(nil)

// Factory returns the contracts.WhiteboardFactory constructor for the native GPU whiteboard.
func Factory() contracts.WhiteboardFactory {
	return func(deps contracts.WhiteboardDeps) contracts.WhiteboardHandle {
		return New(deps)
	}
}

type dragMode int

const (
	dragNone dragMode = iota
	dragPan
	dragMove
	dragResize
	dragMarquee
	dragCreateShape
	dragCreatePen
	dragCreateConnector
	dragConnectorEndpoint
	dragErase
)

type activeDrag struct {
	mode                 dragMode
	createTool           Tool
	startedOnEmpty       bool
	startLocal           Point
	startWorld           Point
	curLocal             Point
	curWorld             Point
	startVP              Viewport
	snapshot             Scene
	hasSnapshot          bool
	moved                bool
	elementID            string
	handle               ResizeHandle
	origBounds           RectBounds
	origElems            map[string]Element
	moveIDs              map[string]bool
	movingFrame          bool
	penPoints            []PenPoint
	penStrokeWidth       float64
	penDraftChunks       []*ui.Path
	penDraftTail         *ui.Path
	penDraftTailPts      [][2]float32
	penDraftTailBuilt    bool
	penDraftTailStart    int
	penDraftCount        int
	penHasRealPressure   bool
	penPressureRealCount int
	penPressureMin       float64
	penPressureMax       float64
	startAnchor          *AnchorHit
	endAnchor            *AnchorHit
	draggingEnd          bool // false=startPoint, true=endPoint for dragConnectorEndpoint
	erasedIDs            map[string]bool
}

type inlineEditState struct {
	elementID string
	origValue string
	value     string
	isNewText bool
	snapshot  Scene
	focused   bool
}

type pendingUpload struct {
	wbID string
	el   Element
}

type saveSnapshot struct {
	wbID          string
	gen           uint64
	scene         Scene
	notes         map[string]noteops.NoteSummary
	saveFn        func(wbID string, payload contracts.WhiteboardSavePayload) (*model.Whiteboard, error)
	explicitFlush bool
	reportOnError bool
}

// Canvas is the pure-Go native GPU infinite whiteboard engine (Mote Canvas)
// implementing contracts.WhiteboardHandle with 100% SceneJSON v1 compatibility
// and Mote design chrome. It stores zero ui.Element handles across frames.
type Canvas struct {
	deps contracts.WhiteboardDeps

	mu             sync.Mutex
	saveMu         sync.Mutex
	wbID           string
	title          string
	loadedID       string
	loading        bool
	loadErr        string
	saveErr        string
	saveErrBoardID string
	dirty            bool
	saveTimer        *time.Timer
	saveGen          uint64
	autosaveDelay    time.Duration
	pendingSnap      *saveSnapshot
	asyncSaveQueue   []*saveSnapshot
	asyncSaveRunning bool
	asyncSaveIdleCh  chan struct{}
	asyncFlushNotes  bool
	zoomSettleTimer  *time.Timer
	onError        func(title, detail string)
	onToastInfo    func(msg string)
	onToastUndo    func(msg, undoLabel string, undo func())
	lastDark       bool
	expandedNotes  map[string]*expandedNoteCache

	scene   Scene
	history *History

	tool                  Tool
	gridSnap              bool
	spaceHeld             bool
	selected              map[string]bool
	clipboard             []Element
	lastCopiedRaw         []byte
	lastCopiedClipText    string
	hasCopiedClipText     bool
	clipboardUsesTransfer bool
	pasteStep             int
	hoverWorld            Point
	hoverLocal            Point
	hasHover              bool
	hoverAnchor           *AnchorHit
	guides                []AlignmentGuide

	// Style defaults for newly drawn elements.
	defaultStroke       string
	defaultFill         string
	defaultTone         StickyTone
	defaultStrokeWidth  float64
	defaultStrokeStyle  StrokeStyle
	defaultRouting      ConnectorRouting
	defaultOpacity      float64
	defaultCornerRadius float64

	// Pure-value interactive sub-states (ZERO cross-frame ui.Element references).
	drag                 *activeDrag
	cardDrag             *expandedCardDrag
	inlineEdit           *inlineEditState
	editingCardTitleElID string
	cardTitleDraft       string
	cardTitleOrig        string
	cardTitleFocus       bool
	cardTitleHandle      ui.Handle
	picker               pickerState
	ctxMenu              contextMenuState
	helpOpen             bool
	shapesMenuOpen       bool
	noteCardMenuID       string
	miniBarPopover       string // "", "stroke", "fill", "connector"
	miniBarSelKey        string

	// Last measured canvas surface dimensions (in DIPs).
	canvasW float32
	canvasH float32
	// Track last frame's readOnly prop for key/pointer guards.
	readOnly bool
	// Set on direct pan/wheel/pinch/undo/redo/scene-load so the next frame snaps via
	// root.Jump while discrete zoom actions (ZoomFit, ZoomIn, ZoomOut, ResetZoom) animate smoothly.
	vpSnapPending    bool
	displayVP        Viewport
	lastZoomAt       time.Time
	expandedBodyHeld map[string]float32
	nowFn            func() time.Time

	// Monotonic version bumped whenever cv.scene.Elements is mutated, replaced, or dragged.
	sceneVersion       uint64
	elemByID           map[string]Element
	elemByIDVersion    uint64
	elemByIDPtr        uintptr
	elemByIDLen        int
	elemPtrByID        map[string]*Element
	boundConnectors    map[string][]string
	elemPtrVersion     uint64
	elemPtrData        uintptr
	elemPtrLen         int
	sceneMetaVersion   uint64
	sceneMetaPtr       uintptr
	sceneMetaLen       int
	sceneHasNoteCards  bool
	sceneHasConnectors bool
	sceneHasFrames     bool

	// Per-canvas lazy uniform-cell spatial hash (UI thread only).
	spatial spatialGrid

	// Per-canvas fast pen path cache (UI thread only; avoids per-frame FNV hashing).
	penCache canvasPenPathCache

	// Last non-zero NotesVersion observed via Render so background save snapshots reuse the O(1) bypass.
	lastNotesVersion atomic.Uint64

	// Cached immutable notes index rebuilt only when NotesVersion (when non-zero) or
	// ListNotes length/full content digest changes.
	notesCacheMu     sync.Mutex
	notesByID        map[string]noteops.NoteSummary
	notesByIDLen     int
	notesByIDStamp   uint64
	notesByIDVersion uint64

	// Async image pick result handoff (protected by mu).
	pendingUploads []pendingUpload
}

// New creates a new native GPU Whiteboard Canvas wired to deps.
func New(deps contracts.WhiteboardDeps) *Canvas {
	return &Canvas{
		deps:                deps,
		scene:               DefaultScene(),
		history:             NewHistory(MaxHistorySteps),
		tool:                ToolSelect,
		gridSnap:            true,
		selected:            make(map[string]bool),
		defaultStroke:       "ink",
		defaultFill:         "transparent",
		defaultTone:         StickySun,
		defaultStrokeWidth:  2,
		defaultStrokeStyle:  StrokeSolid,
		defaultRouting:      RoutingStraight,
		defaultOpacity:      1,
		defaultCornerRadius: 12,
		expandedNotes:       make(map[string]*expandedNoteCache),
		vpSnapPending:       true,
		sceneVersion:        1,
	}
}

// --- Programmatic inspection & setup helpers ---

// LoadScene replaces the in-memory scene immediately (useful for tests and direct injection).
func (cv *Canvas) LoadScene(wbID string, scene Scene) {
	cv.mu.Lock()
	cv.wbID = wbID
	cv.loadedID = wbID
	cv.loading = false
	cv.loadErr = ""
	cv.clearSaveErrLocked()
	cv.dirty = false
	cv.saveGen++
	cv.pendingSnap = nil
	if cv.saveTimer != nil {
		cv.saveTimer.Stop()
		cv.saveTimer = nil
	}
	cv.pendingUploads = filterPendingUploadsForBoard(cv.pendingUploads, wbID)
	cv.mu.Unlock()

	cv.pasteStep = 0

	cv.scene = CloneScene(scene)
	stampSceneGeomVersions(cv.scene.Elements)
	if cv.scene.Version <= 0 {
		cv.scene.Version = SceneVersion
	}
	cv.scene.Viewport.Zoom = ClampZoom(cv.scene.Viewport.Zoom)
	cv.vpSnapPending = true
	cv.displayVP = cv.scene.Viewport
	cv.bumpSceneVersion()
	cv.penCache.reset()
	cv.history.Reset()
	cv.selected = make(map[string]bool)
	cv.resetTransientUI()
}

func (cv *Canvas) resetTransientUI() {
	cv.inlineEdit = nil
	cv.clearNoteCardTitleEdit()
	cv.drag = nil
	cv.cardDrag = nil
	cv.guides = nil
	cv.ctxMenu = contextMenuState{}
	cv.noteCardMenuID = ""
	cv.shapesMenuOpen = false
	cv.miniBarPopover = ""
	cv.miniBarSelKey = ""
	cv.picker.open = false
	cv.picker.selected = make(map[string]bool)
	cv.picker.focusSearch = false
	cv.picker.scrollToSelected = false
	cv.picker.preferred = nil
	cv.helpOpen = false
	cv.lastZoomAt = time.Time{}
	if len(cv.expandedBodyHeld) > 0 {
		clear(cv.expandedBodyHeld)
	}
	cv.stopZoomSettleTimer()
}

func filterPendingUploadsForBoard(items []pendingUpload, wbID string) []pendingUpload {
	if len(items) == 0 {
		return nil
	}
	kept := items[:0]
	for _, item := range items {
		if item.wbID == wbID {
			kept = append(kept, item)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// Scene returns a deep copy of the current SceneJSON v1 state.
func (cv *Canvas) Scene() Scene {
	return CloneScene(cv.scene)
}

// ActiveTool returns the currently selected tool.
func (cv *Canvas) ActiveTool() Tool { return cv.tool }

// SetTool switches the active tool programmatically.
func (cv *Canvas) SetTool(t Tool) {
	cv.shapesMenuOpen = false
	cv.miniBarPopover = ""
	cv.clearNoteCardTitleEdit()
	cv.tool = t
	if t == ToolNoteCard {
		cv.OpenNotePicker()
	}
}

// ShapesMenuOpen reports whether the bottom dock's consolidated Shapes popover is open.
func (cv *Canvas) ShapesMenuOpen() bool { return cv.shapesMenuOpen }

// SelectedIDs returns a sorted slice of currently selected element IDs.
func (cv *Canvas) SelectedIDs() []string {
	ids := make([]string, 0, len(cv.selected))
	for id, ok := range cv.selected {
		if ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// ContextMenuOpen reports whether the right-click context menu is currently displayed.
func (cv *Canvas) ContextMenuOpen() bool { return cv.ctxMenu.open }

// PickerOpen reports whether NoteCardPickerModal is currently open.
func (cv *Canvas) PickerOpen() bool { return cv.picker.open }

// HelpOpen reports whether the keyboard shortcut help dialog is currently open.
func (cv *Canvas) HelpOpen() bool { return cv.helpOpen }

// SetHelpOpen opens or closes the keyboard shortcut help dialog.
func (cv *Canvas) SetHelpOpen(open bool) { cv.helpOpen = open }

// GridSnap reports whether 16px grid snapping is enabled.
func (cv *Canvas) GridSnap() bool { return cv.gridSnap }

// SetGridSnap toggles 16px grid snapping on or off.
func (cv *Canvas) SetGridSnap(on bool) { cv.gridSnap = on }

// SetOnError registers an error callback (e.g., Shell ToastError) invoked when
// whiteboard loading, background autosaving, expanded note autosaving, or image uploading fails.
func (cv *Canvas) SetOnError(fn func(title, detail string)) {
	cv.mu.Lock()
	cv.onError = fn
	cv.mu.Unlock()
}

// SetOnToastInfo registers an optional informational toast callback (e.g., on Copy).
func (cv *Canvas) SetOnToastInfo(fn func(msg string)) {
	cv.mu.Lock()
	cv.onToastInfo = fn
	cv.mu.Unlock()
}

// SetOnToastUndo registers an optional undo toast callback invoked after destructive canvas edits
// (delete, erase, detach note card).
func (cv *Canvas) SetOnToastUndo(fn func(msg, undoLabel string, undo func())) {
	cv.mu.Lock()
	cv.onToastUndo = fn
	cv.mu.Unlock()
}

// Dirty reports whether the canvas currently has unpersisted edits.
func (cv *Canvas) Dirty() bool {
	cv.mu.Lock()
	defer cv.mu.Unlock()
	return cv.dirty
}

// LoadError returns the current load failure message (empty when loaded cleanly).
func (cv *Canvas) LoadError() string {
	cv.mu.Lock()
	defer cv.mu.Unlock()
	return cv.loadErr
}

// SaveError returns the most recent save failure message for the active board
// (empty when loaded cleanly, after switching to another board, or once a save succeeds).
func (cv *Canvas) SaveError() string {
	cv.mu.Lock()
	defer cv.mu.Unlock()
	if cv.saveErr == "" || cv.saveErrBoardID != cv.wbID {
		return ""
	}
	return cv.saveErr
}

func (cv *Canvas) setSaveErrLocked(wbID, msg string) {
	cv.saveErr = msg
	cv.saveErrBoardID = wbID
}

func (cv *Canvas) clearSaveErrLocked() {
	cv.saveErr = ""
	cv.saveErrBoardID = ""
}

// RetryLoad clears any load failure state and reloads the current whiteboard ID.
func (cv *Canvas) RetryLoad() {
	cv.mu.Lock()
	id := cv.wbID
	cv.loadedID = ""
	cv.loadErr = ""
	invalidateFn := cv.deps.Invalidate
	cv.mu.Unlock()
	if id != "" {
		cv.ensureWhiteboardLoaded(id)
	}
	if invalidateFn != nil {
		invalidateFn()
	}
}

// HasEscapeTarget reports whether pressing Esc will dismiss an active canvas layer
// (nested modal, popover, context menu, inline text edit, active drag, selection, or non-select tool).
func (cv *Canvas) HasEscapeTarget() bool {
	return cv.picker.open ||
		cv.helpOpen ||
		cv.ctxMenu.open ||
		cv.noteCardMenuID != "" ||
		cv.shapesMenuOpen ||
		cv.miniBarPopover != "" ||
		cv.inlineEdit != nil ||
		cv.editingCardTitleElID != "" ||
		cv.drag != nil ||
		cv.cardDrag != nil ||
		len(cv.selected) > 0 ||
		cv.tool != ToolSelect
}

func (cv *Canvas) invalidate() {
	cv.mu.Lock()
	invalidateFn := cv.deps.Invalidate
	cv.mu.Unlock()
	if invalidateFn != nil {
		invalidateFn()
	}
}

func (cv *Canvas) reportError(title string, err error) {
	cv.mu.Lock()
	fn := cv.onError
	invalidateFn := cv.deps.Invalidate
	cv.mu.Unlock()
	if fn != nil {
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		fn(title, detail)
	}
	if invalidateFn != nil {
		invalidateFn()
	}
}

func (cv *Canvas) notifyToastInfo(msg string) {
	cv.mu.Lock()
	fn := cv.onToastInfo
	invalidateFn := cv.deps.Invalidate
	cv.mu.Unlock()
	if fn != nil {
		fn(msg)
	}
	if invalidateFn != nil {
		invalidateFn()
	}
}

func (cv *Canvas) notifyToastUndo(msg, undoLabel string, undo func()) {
	cv.mu.Lock()
	fn := cv.onToastUndo
	invalidateFn := cv.deps.Invalidate
	cv.mu.Unlock()
	if fn != nil {
		fn(msg, undoLabel, undo)
	}
	if invalidateFn != nil {
		invalidateFn()
	}
}

// --- contracts.WhiteboardHandle implementation ---

func (cv *Canvas) OpenNotePicker() {
	cv.openNotePickerAt(nil)
}

func (cv *Canvas) ZoomIn() {
	cv.zoomAroundCenter(cv.scene.Viewport.Zoom * 1.2)
}

func (cv *Canvas) ZoomOut() {
	cv.zoomAroundCenter(cv.scene.Viewport.Zoom / 1.2)
}

func (cv *Canvas) ResetZoom() {
	cv.zoomAroundCenter(1.0)
}

func (cv *Canvas) ZoomFit() {
	w := float64(cv.canvasW)
	h := float64(cv.canvasH)
	if w <= 0 {
		w = 960
	}
	if h <= 0 {
		h = 600
	}
	cv.ensureSceneMeta()
	var byID map[string]*Element
	if cv.sceneHasConnectors {
		byID = cv.cachedElementsPtrByID()
	}
	bounds, ok := SceneBoundsWithIndex(cv.scene.Elements, byID)
	if !ok {
		cv.scene.Viewport = Viewport{X: 0, Y: 0, Zoom: 1}
		return
	}
	cv.scene.Viewport = ComputeFitViewport(bounds, w, h, 72)
}

func (cv *Canvas) ZoomPercent() int {
	return int(math.Round(ClampZoom(cv.scene.Viewport.Zoom) * 100))
}

func (cv *Canvas) Undo() {
	cv.commitInlineEdit()
	prev, ok := cv.history.UndoOwned(cv.scene)
	if !ok {
		return
	}
	cv.scene = prev
	cv.vpSnapPending = true
	cv.displayVP = cv.scene.Viewport
	cv.pruneSelection()
	cv.markDirty()
}

func (cv *Canvas) Redo() {
	cv.commitInlineEdit()
	next, ok := cv.history.RedoOwned(cv.scene)
	if !ok {
		return
	}
	cv.scene = next
	cv.vpSnapPending = true
	cv.displayVP = cv.scene.Viewport
	cv.pruneSelection()
	cv.markDirty()
}

func (cv *Canvas) CanUndo() bool { return cv.history.CanUndo() }
func (cv *Canvas) CanRedo() bool { return cv.history.CanRedo() }

func (cv *Canvas) ExportSVG() string {
	cv.mu.Lock()
	dark := cv.lastDark
	cv.mu.Unlock()
	return SceneToSVGWithOptions(cv.scene, SVGExportOptions{
		Dark:              dark,
		Padding:           32,
		IncludeBackground: true,
		NotesByID:         cv.cachedNotesIndex(),
	})
}

func (cv *Canvas) ExportPNG() ([]byte, error) {
	cv.mu.Lock()
	dark := cv.lastDark
	cv.mu.Unlock()
	return RenderSceneToPNG(cv.scene, dark, cv.deps)
}

func (cv *Canvas) enqueueSaveSnapshotLocked(snap *saveSnapshot) {
	if snap == nil || snap.wbID == "" || snap.saveFn == nil {
		return
	}
	for i, existing := range cv.asyncSaveQueue {
		if existing.wbID == snap.wbID {
			if snap.gen >= existing.gen {
				merged := *snap
				if existing.explicitFlush {
					merged.explicitFlush = true
				}
				cv.asyncSaveQueue[i] = &merged
			}
			cv.ensureAsyncSaveWorkerLocked()
			return
		}
	}
	cv.asyncSaveQueue = append(cv.asyncSaveQueue, snap)
	cv.ensureAsyncSaveWorkerLocked()
}

func (cv *Canvas) enqueueSaveSnapshot(snap *saveSnapshot) {
	if snap == nil {
		return
	}
	cv.mu.Lock()
	if !snap.explicitFlush && (cv.loadErr != "" || !cv.dirty || cv.saveGen != snap.gen || cv.wbID != snap.wbID) {
		cv.mu.Unlock()
		return
	}
	if cv.wbID == snap.wbID && cv.saveGen == snap.gen {
		cv.saveTimer = nil
	}
	cv.enqueueSaveSnapshotLocked(snap)
	cv.mu.Unlock()
}

func (cv *Canvas) ensureAsyncSaveWorkerLocked() {
	if cv.asyncSaveRunning {
		return
	}
	cv.asyncSaveRunning = true
	if cv.asyncSaveIdleCh == nil {
		cv.asyncSaveIdleCh = make(chan struct{})
	}
	go cv.runAsyncSaveWorker()
}

func (cv *Canvas) runAsyncSaveWorker() {
	for {
		cv.mu.Lock()
		flushNotes := cv.asyncFlushNotes
		cv.asyncFlushNotes = false
		var snap *saveSnapshot
		if len(cv.asyncSaveQueue) > 0 {
			snap = cv.asyncSaveQueue[0]
			cv.asyncSaveQueue[0] = nil
			cv.asyncSaveQueue = cv.asyncSaveQueue[1:]
			if len(cv.asyncSaveQueue) == 0 {
				cv.asyncSaveQueue = cv.asyncSaveQueue[:0]
			}
		}
		if !flushNotes && snap == nil {
			cv.asyncSaveRunning = false
			if cv.asyncSaveIdleCh != nil {
				close(cv.asyncSaveIdleCh)
				cv.asyncSaveIdleCh = nil
			}
			cv.mu.Unlock()
			return
		}
		cv.mu.Unlock()

		if flushNotes {
			if err := cv.flushExpandedNotes(); err != nil {
				cv.reportError("Failed to save note", err)
			}
		}
		if snap != nil {
			cv.saveMu.Lock()
			_ = cv.persistSnapshotLocked(snap, nil)
			cv.saveMu.Unlock()
		}
	}
}

func (cv *Canvas) waitForAsyncSaves() {
	for {
		cv.mu.Lock()
		if !cv.asyncSaveRunning && len(cv.asyncSaveQueue) == 0 && !cv.asyncFlushNotes {
			cv.mu.Unlock()
			return
		}
		ch := cv.asyncSaveIdleCh
		cv.mu.Unlock()
		if ch != nil {
			<-ch
		}
	}
}

// persistSnapshotLocked serializes and stores snap while cv.saveMu is held (cv.mu must NOT be held).
func (cv *Canvas) persistSnapshotLocked(snap *saveSnapshot, noteErr error) error {
	cv.mu.Lock()
	sameBoard := cv.wbID == snap.wbID
	if sameBoard {
		if cv.loadErr != "" || !cv.dirty || cv.saveGen != snap.gen {
			cv.mu.Unlock()
			return noteErr
		}
		cv.saveTimer = nil
	} else if !snap.explicitFlush {
		cv.mu.Unlock()
		return noteErr
	}
	cv.mu.Unlock()

	raw, err := MarshalScene(snap.scene)
	if err != nil {
		report := false
		cv.mu.Lock()
		if cv.wbID == snap.wbID && cv.saveGen == snap.gen {
			cv.dirty = true
			cv.setSaveErrLocked(snap.wbID, err.Error())
			report = snap.reportOnError
		} else if snap.reportOnError && snap.explicitFlush {
			report = true
		}
		cv.mu.Unlock()
		if report {
			cv.reportError("Failed to save canvas", err)
		}
		return errors.Join(err, noteErr)
	}
	thumb := SceneToThumbnailSVG(snap.scene, snap.notes)
	_, err = snap.saveFn(snap.wbID, contracts.WhiteboardSavePayload{
		SceneJSON:    raw,
		ThumbnailSVG: thumb,
	})
	if err != nil {
		report := false
		cv.mu.Lock()
		if cv.wbID == snap.wbID && cv.saveGen == snap.gen {
			cv.dirty = true
			cv.setSaveErrLocked(snap.wbID, err.Error())
			report = snap.reportOnError
		} else if snap.reportOnError && snap.explicitFlush {
			report = true
		}
		cv.mu.Unlock()
		if report {
			cv.reportError("Failed to save canvas", err)
		}
		return errors.Join(err, noteErr)
	}
	clearedErr := false
	cv.mu.Lock()
	if cv.wbID == snap.wbID && cv.saveGen == snap.gen {
		cv.dirty = false
		if cv.pendingSnap != nil && cv.pendingSnap.wbID == snap.wbID && cv.pendingSnap.gen == snap.gen {
			cv.pendingSnap = nil
		}
		if noteErr != nil {
			cv.setSaveErrLocked(snap.wbID, noteErr.Error())
		} else if cv.saveErr != "" && cv.saveErrBoardID == snap.wbID {
			cv.clearSaveErrLocked()
			clearedErr = true
		}
	}
	cv.mu.Unlock()
	if clearedErr && snap.reportOnError {
		cv.invalidate()
	}
	return noteErr
}

// FlushSaveAsync commits any active inline edit and queues the current dirty scene snapshot
// (and any pending expanded note edits) onto the serialized background save worker without
// blocking the caller. Pending snapshots for the same whiteboard ID coalesce in order, and a
// subsequent synchronous FlushSave waits for all queued async saves to finish before returning.
func (cv *Canvas) FlushSaveAsync() {
	cv.commitInlineEdit()
	hasDirtyNotes := cv.hasDirtyExpandedNotes()

	cv.mu.Lock()
	if cv.saveTimer != nil {
		cv.saveTimer.Stop()
		cv.saveTimer = nil
	}
	if hasDirtyNotes && cv.deps.SaveNoteJSON != nil {
		cv.asyncFlushNotes = true
	}
	wbID := cv.wbID
	dirty := cv.dirty
	gen := cv.saveGen
	loadErr := cv.loadErr
	saveFn := cv.deps.SaveWhiteboard
	if loadErr != "" || !dirty || wbID == "" || saveFn == nil {
		if cv.asyncFlushNotes {
			cv.ensureAsyncSaveWorkerLocked()
		}
		cv.mu.Unlock()
		return
	}
	if pending := cv.pendingSnap; pending != nil && pending.wbID == wbID && pending.gen == gen {
		snapCopy := *pending
		snapCopy.explicitFlush = true
		snapCopy.reportOnError = true
		cv.enqueueSaveSnapshotLocked(&snapCopy)
		cv.mu.Unlock()
		return
	}
	cv.mu.Unlock()

	sceneSnap := snapshotScene(cv.scene)
	var notesSnap map[string]noteops.NoteSummary
	if elementsHaveNoteCards(sceneSnap.Elements) {
		notesSnap = cv.cachedNotesIndexVersioned(cv.lastNotesVersion.Load())
	}
	snap := &saveSnapshot{
		wbID:          wbID,
		gen:           gen,
		scene:         sceneSnap,
		notes:         notesSnap,
		saveFn:        saveFn,
		explicitFlush: true,
		reportOnError: true,
	}

	cv.mu.Lock()
	if cv.loadErr == "" && cv.dirty && cv.wbID == wbID && cv.saveGen == gen {
		cv.pendingSnap = snap
		cv.enqueueSaveSnapshotLocked(snap)
	} else if cv.asyncFlushNotes {
		cv.ensureAsyncSaveWorkerLocked()
	}
	cv.mu.Unlock()
}

func (cv *Canvas) FlushSave() error {
	cv.commitInlineEdit()
	cv.waitForAsyncSaves()
	noteErr := cv.flushExpandedNotes()

	cv.saveMu.Lock()
	defer cv.saveMu.Unlock()

	cv.mu.Lock()
	if cv.saveTimer != nil {
		cv.saveTimer.Stop()
		cv.saveTimer = nil
	}
	wbID := cv.wbID
	dirty := cv.dirty
	gen := cv.saveGen
	loadErr := cv.loadErr
	saveFn := cv.deps.SaveWhiteboard
	if loadErr != "" {
		cv.mu.Unlock()
		return noteErr
	}
	if !dirty || wbID == "" || saveFn == nil {
		if noteErr != nil && wbID != "" {
			cv.setSaveErrLocked(wbID, noteErr.Error())
		}
		cv.mu.Unlock()
		return noteErr
	}
	var snap *saveSnapshot
	if pending := cv.pendingSnap; pending != nil && pending.wbID == wbID && pending.gen == gen {
		cp := *pending
		cp.explicitFlush = true
		cp.reportOnError = false
		snap = &cp
		cv.mu.Unlock()
	} else {
		sceneSnap := CloneScene(cv.scene)
		cv.mu.Unlock()
		var notesSnap map[string]noteops.NoteSummary
		if elementsHaveNoteCards(sceneSnap.Elements) {
			notesSnap = cv.cachedNotesIndexVersioned(cv.lastNotesVersion.Load())
		}
		snap = &saveSnapshot{
			wbID:          wbID,
			gen:           gen,
			scene:         sceneSnap,
			notes:         notesSnap,
			saveFn:        saveFn,
			explicitFlush: true,
			reportOnError: false,
		}
	}
	return cv.persistSnapshotLocked(snap, noteErr)
}

func (cv *Canvas) AttachNote(noteID string, x, y float64, mode string) error {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return fmt.Errorf("noteID is required")
	}
	displayMode := NoteCardCompact
	w, h := NoteCardCompactWidth, NoteCardCompactHeight
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "compact":
		displayMode = NoteCardCompact
	case "expanded":
		displayMode = NoteCardExpanded
		w, h = NoteCardExpandedDefaultWidth, NoteCardExpandedDefaultHeight
	default:
		return fmt.Errorf("invalid display mode %q", mode)
	}

	title := "Untitled"
	folderPath := ""
	excerpt := ""
	if notes := cv.cachedNotesIndex(); notes != nil {
		if live, ok := notes[id]; ok {
			if strings.TrimSpace(live.Title) != "" {
				title = strings.TrimSpace(live.Title)
			}
			folderPath = live.FolderPath
			excerpt = live.Excerpt
		}
	}

	hasExplicitPos := !math.IsNaN(x) && !math.IsNaN(y) && !math.IsInf(x, 0) && !math.IsInf(y, 0)
	cv.pushHistory()

	// Idempotent update if noteCard already exists.
	for i := range cv.scene.Elements {
		if cv.scene.Elements[i].Type == ElementNoteCard && cv.scene.Elements[i].NoteID == id {
			el := &cv.scene.Elements[i]
			el.Title = title
			el.FolderPath = folderPath
			el.Excerpt = excerpt
			if hasExplicitPos {
				el.X = x
				el.Y = y
			}
			if strings.TrimSpace(mode) != "" {
				el.DisplayMode = displayMode
				el.Width = w
				el.Height = h
			}
			if el.DisplayMode == NoteCardExpanded {
				cv.ensureNoteJSONLoaded(id)
			}
			el.bumpGeomVersion()
			SyncBoundConnectorsWithIndex(cv.scene.Elements, cv.cachedElementsPtrByID(), cv.cachedBoundConnectors(), map[string]bool{el.ID: true})
			cv.selected = map[string]bool{el.ID: true}
			cv.markDirty()
			return nil
		}
	}

	var pos Point
	if hasExplicitPos {
		pos = Point{X: x, Y: y}
	} else {
		pos = FindNonOverlappingPosition(cv.scene.Elements, w, h, nil)
	}

	card := Element{
		ID:          NewElementID("note"),
		Type:        ElementNoteCard,
		X:           pos.X,
		Y:           pos.Y,
		Width:       w,
		Height:      h,
		StrokeColor: "ink",
		FillColor:   "paper",
		StrokeWidth: 1,
		StrokeStyle: StrokeSolid,
		Opacity:     1,
		NoteID:      id,
		Title:       title,
		FolderPath:  folderPath,
		Excerpt:     excerpt,
		DisplayMode: displayMode,
		geomVersion: nextElementGeomVersion(),
	}
	cv.scene.Elements = append(cv.scene.Elements, card)
	if displayMode == NoteCardExpanded {
		cv.ensureNoteJSONLoaded(id)
	}
	cv.selected = map[string]bool{card.ID: true}
	cv.markDirty()
	return nil
}

// Render renders either the compact embedded preview card (props.Embedded == true)
// or the full GPU interactive infinite whiteboard with Mote design chrome.
func (cv *Canvas) Render(c *ui.Context, props contracts.WhiteboardProps) {
	dark := theme.Dark()
	pal := PaletteFor(dark)
	cv.mu.Lock()
	cv.lastDark = dark
	cv.mu.Unlock()
	cv.readOnly = props.ReadOnly

	// Load whiteboard if ID changed.
	cv.ensureWhiteboardLoaded(props.WhiteboardID)
	// Drain any async uploaded image elements from file picker.
	cv.drainPendingUploads()

	cv.lastNotesVersion.Store(props.NotesVersion)
	cv.ensureSceneMeta()
	var notesByID map[string]noteops.NoteSummary
	if cv.sceneHasNoteCards {
		notesByID = cv.cachedNotesIndexVersioned(props.NotesVersion)
	}
	loadErr := cv.LoadError()

	if props.Embedded {
		cv.renderEmbeddedPreview(c, props, pal, notesByID, loadErr)
		return
	}

	if loadErr != "" {
		root := ui.Box(c).Key("wb-root-" + props.WhiteboardID).
			FillWidth().
			FillHeight().
			Background(pal.CanvasBg).
			Clip()
		if props.Height > 0 {
			root.Height(props.Height)
		}
		root.Children(func() {
			cv.renderLoadErrorState(c, pal, loadErr)
		})
		return
	}

	// Clear stale NoteCard inline rename state before computing spaceHeld or window shortcuts.
	cv.pruneCardTitleEdit(props.ReadOnly)

	// Track spacebar hold state for temporary hand panning.
	cv.spaceHeld = c.KeyDown(ui.KeySpace) && cv.inlineEdit == nil && cv.editingCardTitleElID == "" && !cv.picker.open && !cv.helpOpen && !c.FocusTakesText()

	// Process keyboard shortcuts when no text input or modal holds focus.
	cv.handleWindowShortcuts(c, props.ReadOnly)

	// Root stack: canvas drop layers + GPU surface as first sibling, floating interactive overlays as subsequent siblings!
	root := ui.Box(c).Key("wb-root-" + props.WhiteboardID).
		FillWidth().
		FillHeight().
		Background(pal.CanvasBg).
		Clip()

	if props.Height > 0 {
		root.Height(props.Height)
	}

	if cv.vpSnapPending || cv.drag != nil || c.Preferences().ReduceMotion || c.Instant() {
		cv.vpSnapPending = false
		root.Jump(vpAnimKeyX, float32(cv.scene.Viewport.X))
		root.Jump(vpAnimKeyY, float32(cv.scene.Viewport.Y))
		root.Jump(vpAnimKeyZ, float32(cv.scene.Viewport.Zoom))
		cv.displayVP = cv.scene.Viewport
	} else {
		vpAnim := ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut}
		zx := root.AnimateTo(vpAnimKeyX, float32(cv.scene.Viewport.X), vpAnim)
		zy := root.AnimateTo(vpAnimKeyY, float32(cv.scene.Viewport.Y), vpAnim)
		zz := root.AnimateTo(vpAnimKeyZ, float32(cv.scene.Viewport.Zoom), vpAnim)
		cv.displayVP = Viewport{
			X:    float64(zx),
			Y:    float64(zy),
			Zoom: ClampZoom(float64(zz)),
		}
	}
	drawVP := cv.displayVP

	root.Children(func() {
		// Two nested drop targets so MyGo's hitChain supports BOTH DragNotePayload AND DragFolderPayload
		// without one overwriting the other's accepts predicate.
		folderDrop := ui.Box(c).Key("wb-drop-folder").
			Absolute().Left(0).Top(0).Right(0).Bottom(0)

		var dragOverLabel string
		if !props.ReadOnly {
			if folderPayload, ok := ui.DragOver[state.DragFolderPayload](folderDrop); ok {
				name := strings.TrimSpace(folderPayload.Name)
				if name == "" {
					name = "Folder"
				}
				dragOverLabel = fmt.Sprintf("Drop to attach folder \"%s\" as frame", truncateRunes(name, 18))
			}
			if folderPayload, ok := ui.Drop[state.DragFolderPayload](folderDrop); ok {
				dropPt := cv.currentDropLocalPoint(folderDrop)
				cv.handleDropFolder(folderPayload, dropPt)
			}
		}

		folderDrop.Children(func() {
			noteDrop := ui.Box(c).Key("wb-drop-note").
				Absolute().Left(0).Top(0).Right(0).Bottom(0)

			if !props.ReadOnly {
				if notePayload, ok := ui.DragOver[state.DragNotePayload](noteDrop); ok {
					title := strings.TrimSpace(notePayload.Title)
					if title == "" {
						title = "Untitled"
					}
					dragOverLabel = fmt.Sprintf("Drop to attach note \"%s\"", truncateRunes(title, 20))
				}
				if notePayload, ok := ui.Drop[state.DragNotePayload](noteDrop); ok {
					dropPt := cv.currentDropLocalPoint(noteDrop)
					cv.handleDropNote(notePayload, dropPt)
				}
			}

			noteDrop.Children(func() {
				// --- Layer 1: GPU Canvas Surface (owns pointer/wheel/pinch/file-drop) ---
				surface := ui.Box(c).Key("wb-surface").
					Absolute().Left(0).Top(0).Right(0).Bottom(0).
					Focusable().
					FocusRing(false).
					Cursor(cv.currentCanvasCursor()).
					HandleInput(func(ev ui.InputEvent) bool {
						return cv.handleCanvasInput(ev)
					})

				// Handle Finder image file drops.
				if !props.ReadOnly {
					if files := surface.DroppedFiles(); len(files) > 0 {
						dropPt := cv.currentDropLocalPoint(surface)
						cv.handleDroppedFiles(files, dropPt)
					}
					if surface.FileDragOver() && dragOverLabel == "" {
						dragOverLabel = "Drop to insert image"
					}
				}

				surface.Draw(func(p *ui.Painter, r ui.Rect) {
					cv.canvasW = r.W
					cv.canvasH = r.H
					p.Clip(r, 0, func() {
						drawDotGrid(p, r, drawVP, pal)
						cv.ensureSceneMeta()
						interactive := !props.ReadOnly
						var byID map[string]*Element
						if (interactive && len(cv.selected) > 0) || cv.sceneHasConnectors {
							byID = cv.cachedElementsPtrByID()
						}
						cv.penCache.sceneVersion = cv.sceneVersion
						drawSceneContentsCached(
							p, r, cv.scene, drawVP, pal, cv.deps, notesByID,
							byID, cv.cachedSpatialGrid(byID), cv.sceneHasFrames, &cv.penCache,
							cv.selected, cv.drag, cv.guides, interactive,
						)
						if cv.hoverAnchor != nil && (cv.tool == ToolArrow || cv.tool == ToolLine ||
							(cv.drag != nil && (cv.drag.mode == dragCreateConnector || cv.drag.mode == dragConnectorEndpoint))) {
							drawAnchorHighlight(p, r, drawVP, *cv.hoverAnchor, pal)
						}
					})
				})
			})
		})

		// --- Layer 1b: Calm empty-state guidance on blank interactive canvas (click-through) ---
		if len(cv.scene.Elements) == 0 && !props.ReadOnly && cv.drag == nil && cv.inlineEdit == nil && dragOverLabel == "" {
			ui.Column(c).Key("wb-empty-hint").
				Absolute().Left(24).Top(0).Right(24).Bottom(56).
				AlignItems(ui.Center).
				Justify(ui.Center).
				PassThrough().
				ZIndex(2).
				Children(func() {
					ui.Text(c, "Double-click to add text · Pick a tool below · Drop notes or images").
						Font(theme.UIFamily()).
						FontSize(13).
						TextColor(design.Alpha(design.ColorMutedForeground(), 0.92))
				})
		}

		// --- Layer 2: Drag-over Subtle dashed highlight overlay ---
		if dragOverLabel != "" {
			cv.renderDragOverOverlay(c, pal, dragOverLabel)
		}

		// --- Layer 3: Expanded Live Note Cards (siblings, pass-through during drawing/panning!) ---
		cv.renderExpandedNoteCards(c, notesByID, props.ReadOnly)
		cv.renderTopSelectionHandles(c, pal, props.ReadOnly)

		// --- Layer 4: Inline Text Editor Overlay (pure ui.TextAreaBase with full CJK IME support) ---
		cv.renderInlineTextEditor(c, pal)

		// --- Layer 5: Minimalist Floating Chrome (siblings -> 0 click-through to canvas!) ---
		cv.renderSaveErrorChip(c, props.ReadOnly)
		cv.renderSelectionMiniBar(c, pal, props.ReadOnly)
		cv.renderBottomDock(c, props.ReadOnly)
		cv.renderZoomPill(c)

		// --- Layer 6: Context Menu ---
		cv.renderContextMenu(c, props.ReadOnly)
	})

	// --- Layer 7: Modals via ui.Overlay (NoteCardPickerModal & Shortcut Help Dialog) ---
	cv.renderNoteCardPickerModal(c)
	cv.renderHelpDialog(c)
}

// renderEmbeddedPreview renders a seamless, paper-transparent fit-all overview for whiteboards
// embedded inside notes (zero dot grid, zero redundant header/badges/buttons).
func (cv *Canvas) renderEmbeddedPreview(
	c *ui.Context,
	props contracts.WhiteboardProps,
	pal BoardPalette,
	notesByID map[string]noteops.NoteSummary,
	loadErr string,
) {
	h := props.Height
	if h <= 0 {
		h = 280
	}

	card := ui.Box(c).Key("wb-embedded-" + props.WhiteboardID).
		FillWidth().
		Height(h).
		Radius(design.SurfaceRadiusCard()).
		Clip()

	card.Children(func() {
		if loadErr != "" {
			ui.Column(c).Key("wb-embedded-error-"+props.WhiteboardID).
				Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Radius(design.SurfaceRadiusCard()).
				Background(design.ColorSurfaceSubtle()).
				Border(1, design.Alpha(design.ColorDestructive(), 0.35)).
				Padding(16).
				AlignItems(ui.Center).Justify(ui.Center).Gap(8).
				Children(func() {
					design.Icon(c, resolveIconFallback("circle-alert", "triangle-alert"), 20, design.ColorDestructive())
					ui.Text(c, "Unable to load canvas").
						Font(theme.UIFamily()).
						FontSize(design.TextCompact).
						FontWeight(600).
						TextColor(design.ColorForeground())
					ui.Text(c, loadErr).
						Font(theme.UIFamily()).
						FontSize(design.TextXXS).
						TextColor(design.ColorMutedForeground())
					design.OutlineButton("wb-embedded-retry-" + props.WhiteboardID).
						Size(design.ButtonXs).
						Label("Retry").
						OnClick(func() { cv.RetryLoad() }).
						Render(c)
				})
			return
		}

		ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Cache().Draw(func(p *ui.Painter, r ui.Rect) {
			p.Clip(r, design.SurfaceRadiusCard(), func() {
				if len(cv.scene.Elements) > 0 {
					cv.ensureSceneMeta()
					var byID map[string]*Element
					if cv.sceneHasConnectors {
						byID = cv.cachedElementsPtrByID()
					}
					vp := Viewport{X: 0, Y: 0, Zoom: 1}
					if bounds, ok := SceneBoundsWithIndex(cv.scene.Elements, byID); ok {
						vp = ComputeFitViewport(bounds, float64(r.W), float64(r.H), 20)
					}
					cv.penCache.sceneVersion = cv.sceneVersion
					drawSceneContentsCached(p, r, cv.scene, vp, pal, cv.deps, notesByID, byID, cv.cachedSpatialGrid(byID), cv.sceneHasFrames, &cv.penCache, nil, nil, nil, false)
				} else {
					p.Fill(r, design.ColorSurfaceSubtle(), design.SurfaceRadiusCard())
					microPal := pal
					dotAlpha := float32(0.065)
					if pal.Dark {
						dotAlpha = 0.08
					}
					microPal.CanvasDot = design.Alpha(pal.Text, dotAlpha)
					drawDotGrid(p, r, Viewport{X: 8, Y: 8, Zoom: 1}, microPal)
				}
			})
		})

		if len(cv.scene.Elements) == 0 {
			ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Radius(design.SurfaceRadiusCard()).
				Border(1, design.ColorBorder()).
				BorderStyle(ui.BorderDashed).
				AlignItems(ui.Center).Justify(ui.Center).Gap(6).PassThrough().Children(func() {
				design.Icon(c, "board", 20, design.ColorMutedForeground())
				ui.Text(c, "Empty canvas · Click to edit").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
			})
		}
	})
}

func (cv *Canvas) renderLoadErrorState(c *ui.Context, pal BoardPalette, loadErr string) {
	ui.Column(c).Key("wb-load-error").
		Absolute().Left(0).Top(0).Right(0).Bottom(0).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Padding(24).
		Children(func() {
			card := ui.Column(c).Key("wb-load-error-card").
				Width(380).
				Padding(22, 24).
				Gap(10).
				AlignItems(ui.Center)
			design.ApplyLiquidGlass(c, card, design.GlassPopover, design.SurfaceRadiusPopover())
			card.Children(func() {
				design.InRaised(func() {
					ui.Box(c).Size(36, 36).Radius(design.RadiusPill).
						Background(design.ColorDestructiveSoft()).
						AlignItems(ui.Center).Justify(ui.Center).
						Children(func() {
							design.Icon(c, resolveIconFallback("circle-alert", "triangle-alert"), 18, design.ColorDestructive())
						})
					ui.Text(c, "Unable to load canvas").
						Font(theme.UIFamily()).
						FontSize(14).
						FontWeight(600).
						TextColor(design.ColorForeground())
					ui.Text(c, loadErr).
						Font(theme.UIFamily()).
						FontSize(12.5).
						TextColor(design.ColorMutedForeground())
					ui.Row(c).Padding(4, 0, 0, 0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						design.PrimaryButton("wb-load-retry").
							Size(design.ButtonSm).
							Label("Retry").
							OnClick(func() { cv.RetryLoad() }).
							Render(c)
					})
				})
			})
		})
}

func (cv *Canvas) renderSaveErrorChip(c *ui.Context, readOnly bool) {
	if readOnly {
		return
	}
	saveErr := cv.SaveError()
	if saveErr == "" {
		return
	}
	ui.Row(c).Key("wb-save-error-wrap").
		Absolute().
		Top(design.SurfaceHeaderBottom() + 10).
		Left(16).
		Right(16).
		Justify(ui.Center).
		PassThrough().
		ZIndex(29).
		Children(func() {
			chip := ui.Row(c).Key("wb-save-error-chip").
				Height(32).
				Padding(0, 6, 0, 12).
				Gap(8).
				AlignItems(ui.Center).
				Tooltip(saveErr)
			design.ApplyLiquidGlass(c, chip, design.GlassPill, design.RadiusPill)
			blockCanvasScroll(chip)
			chip.Children(func() {
				design.InRaised(func() {
					design.Icon(c, resolveIconFallback("circle-alert", "triangle-alert"), 14, design.ColorDestructive())
					ui.Text(c, "Couldn't save changes").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(12).
						FontWeight(500).
						TextColor(design.ColorForeground())
					design.OutlineButton("wb-save-retry").
						Size(design.ButtonXs).
						Label("Retry").
						OnClick(func() {
							if err := cv.FlushSave(); err != nil {
								cv.reportError("Failed to save canvas", err)
							}
							cv.invalidate()
						}).
						Render(c)
				})
			})
		})
}

func (cv *Canvas) renderDragOverOverlay(c *ui.Context, pal BoardPalette, message string) {
	ui.Box(c).Key("wb-dragover-hint").
		Absolute().Left(12).Top(12).Right(12).Bottom(12).
		Radius(14).
		Background(pal.Selection).
		Border(2, pal.Primary).
		BorderStyle(ui.BorderDashed).
		IgnoreInput(true).
		ZIndex(25).
		Children(func() {
			ui.Row(c).FillWidth().FillHeight().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				pill := ui.Row(c).Padding(10, 18).Radius(12).Gap(8).AlignItems(ui.Center).
					Background(design.ColorPopover()).
					Border(1, pal.Primary)
				design.ApplyShadows(pill, design.ShadowPopover())
				pill.Children(func() {
					design.Icon(c, "file-text", 16, pal.Primary)
					ui.Text(c, message).
						Font(theme.UIFamily()).
						FontSize(13.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
				})
			})
		})
}

// --- Inline Text Editor (pure ui.TextAreaBase with full CJK IME) ---

func (cv *Canvas) startInlineEdit(elID string) {
	idx := cv.findElementIndex(elID)
	if idx < 0 {
		return
	}
	el := cv.scene.Elements[idx]
	if el.Locked {
		return
	}
	var initial string
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText:
		initial = el.Text
	case ElementFrame:
		initial = el.Title
	case ElementArrow, ElementLine:
		initial = el.Label
	default:
		return
	}
	cv.inlineEdit = &inlineEditState{
		elementID: elID,
		origValue: initial,
		value:     initial,
		isNewText: false,
		snapshot:  snapshotScene(cv.scene),
	}
}

func (cv *Canvas) startInlineEditNew(elID string, preCreateSnap Scene) {
	cv.inlineEdit = &inlineEditState{
		elementID: elID,
		origValue: "",
		value:     "",
		isNewText: true,
		snapshot:  preCreateSnap,
	}
}

func (cv *Canvas) removeElementByID(id string) bool {
	idx := cv.findElementIndex(id)
	if idx < 0 {
		return false
	}
	cv.scene.Elements = append(cv.scene.Elements[:idx], cv.scene.Elements[idx+1:]...)
	cv.bumpSceneVersion()
	delete(cv.selected, id)
	return true
}

func cloneSceneWithoutElement(scene Scene, excludeID string) Scene {
	cp := snapshotScene(scene)
	kept := cp.Elements[:0]
	for _, el := range cp.Elements {
		if el.ID != excludeID {
			kept = append(kept, el)
		}
	}
	cp.Elements = kept
	return cp
}

func (cv *Canvas) createTextAndStartEdit(world Point) {
	preSnap := snapshotScene(cv.scene)
	w := defaultElementWidth(ElementText)
	h := defaultElementHeight(ElementText)
	el := cv.buildNewShapeElement(ElementText, world.X, world.Y-h/2, w, h)
	cv.scene.Elements = append(cv.scene.Elements, el)
	cv.bumpSceneVersion()
	cv.selected = map[string]bool{el.ID: true}
	cv.startInlineEditNew(el.ID, preSnap)
}

func (cv *Canvas) cancelInlineEdit() {
	ed := cv.inlineEdit
	if ed == nil {
		return
	}
	cv.inlineEdit = nil
	if ed.isNewText {
		cv.removeElementByID(ed.elementID)
		return
	}
	idx := cv.findElementIndex(ed.elementID)
	if idx < 0 {
		return
	}
	el := &cv.scene.Elements[idx]
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText:
		el.Text = ed.origValue
	case ElementFrame:
		el.Title = ed.origValue
	case ElementArrow, ElementLine:
		el.Label = ed.origValue
	}
	cv.bumpSceneVersion()
}

func (cv *Canvas) commitInlineEdit() {
	ed := cv.inlineEdit
	if ed == nil {
		return
	}
	cv.inlineEdit = nil
	if ed.isNewText && strings.TrimSpace(ed.value) == "" {
		cv.removeElementByID(ed.elementID)
		return
	}
	idx := cv.findElementIndex(ed.elementID)
	if idx < 0 {
		return
	}
	var preSnap Scene
	if ed.isNewText {
		// Strip only the newly added element so any async uploads received while typing survive Undo.
		preSnap = cloneSceneWithoutElement(cv.scene, ed.elementID)
	} else {
		preSnap = ed.snapshot
	}
	el := &cv.scene.Elements[idx]
	changed := ed.isNewText
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText:
		if el.Text != ed.value {
			el.Text = ed.value
			changed = true
		}
	case ElementFrame:
		v := strings.TrimSpace(ed.value)
		if v == "" {
			v = "Frame"
		}
		if el.Title != v {
			el.Title = v
			changed = true
		}
	case ElementArrow, ElementLine:
		if el.Label != ed.value {
			el.Label = ed.value
			changed = true
		}
	}
	if changed {
		cv.history.PushOwned(preSnap)
		cv.markDirty()
	}
}

func (cv *Canvas) renderInlineTextEditor(c *ui.Context, pal BoardPalette) {
	ed := cv.inlineEdit
	if ed == nil {
		return
	}
	idx := cv.findElementIndex(ed.elementID)
	if idx < 0 {
		cv.inlineEdit = nil
		return
	}
	el := cv.scene.Elements[idx]
	vp := cv.displayVP
	if vp.Zoom <= 0 {
		vp = cv.scene.Viewport
	}

	var box RectBounds
	var stickyBg ui.Color
	isSticky := false
	fgCol := design.ColorForeground()
	fontSize := float32(elementFontSize(el, 14) * vp.Zoom)
	fontSize = max(11, min(32, fontSize))

	switch el.Type {
	case ElementFrame:
		scr := WorldToScreen(Point{X: el.X, Y: el.Y - 28}, vp)
		box = RectBounds{X: scr.X, Y: scr.Y, Width: math.Max(160, 220*vp.Zoom), Height: 34}
	case ElementArrow, ElementLine:
		byID := cv.cachedElementsPtrByID()
		start, end := resolveConnectorEndpointsPtr(&el, byID)
		lw := math.Max(36, MeasureApproxTextWidth(strings.TrimSpace(el.Label), 11.5)+16)
		lc := ConnectorLabelPosition(start, end, el.Routing, lw, 24, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
		mid := WorldToScreen(lc, vp)
		w := 160.0
		h := 34.0
		box = RectBounds{X: mid.X - w/2, Y: mid.Y - h/2, Width: w, Height: h}
	case ElementSticky:
		scr := WorldToScreen(Point{X: el.X + 8, Y: el.Y + 8}, vp)
		box = RectBounds{
			X:      scr.X,
			Y:      scr.Y,
			Width:  math.Max(120, (el.Width-16)*vp.Zoom),
			Height: math.Max(60, (el.Height-16)*vp.Zoom),
		}
		tc := pal.StickyTone(string(el.Tone))
		stickyBg = tc.Bg
		fgCol = tc.Text
		isSticky = true
	default:
		scr := WorldToScreen(Point{X: el.X + 6, Y: el.Y + 6}, vp)
		box = RectBounds{
			X:      scr.X,
			Y:      scr.Y,
			Width:  math.Max(120, (el.Width-12)*vp.Zoom),
			Height: math.Max(42, (el.Height-12)*vp.Zoom),
		}
	}

	if cv.canvasW > 0 {
		maxW := math.Max(80, float64(cv.canvasW)-16)
		box.Width = math.Min(box.Width, maxW)
		box.X = clampFloat(box.X, 8, math.Max(8, float64(cv.canvasW)-box.Width-8))
	}
	if cv.canvasH > 0 {
		minTop := float64(design.SurfaceHeaderBottom() + 8)
		if float64(cv.canvasH) < minTop+box.Height+16 {
			minTop = 8
		}
		maxH := math.Max(34, float64(cv.canvasH)-minTop-8)
		box.Height = math.Min(box.Height, maxH)
		box.Y = clampFloat(box.Y, minTop, math.Max(minTop, float64(cv.canvasH)-box.Height-8))
	}

	wrap := ui.Box(c).Key("wb-inline-edit-"+ed.elementID).
		Absolute().
		Left(float32(box.X)).
		Top(float32(box.Y)).
		Width(float32(box.Width)).
		Height(float32(box.Height)).
		Padding(4, 6).
		ZIndex(31)
	if isSticky {
		wrap.Background(stickyBg).Radius(8)
		design.ApplyShadows(wrap, design.ShadowPopover())
	} else {
		design.ApplyLiquidGlass(c, wrap, design.GlassPopover, 8)
	}
	wrap.Border(1.5, pal.Primary)

	var textFocusLeft bool
	wrap.Children(func() {
		ta := ui.TextAreaBase(c.Key("wb-inline-ta-"+ed.elementID), &ed.value).
			FillWidth().
			FillHeight().
			Font(theme.UIFamily()).
			FontSize(fontSize).
			TextColor(fgCol).
			Placeholder("Type something…").
			PlaceholderColor(design.ColorPlaceholder()).
			CaretColor(theme.Caret()).
			SelectionColor(theme.Selection()).
			FocusRing(false).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape {
					cv.cancelInlineEdit()
					return true
				}
				if k.Key == ui.KeyEnter && (k.Mods&ui.Cmd != 0 || el.Type == ElementFrame || el.Type == ElementArrow || el.Type == ElementLine) {
					ed.value = k.Text()
					cv.commitInlineEdit()
					return true
				}
				return false
			})
		design.ApplyScrollbar(ta, 0)
		if !ed.focused {
			ta.AutoFocus()
			ed.focused = true
		} else if ta.FocusLeft() {
			textFocusLeft = true
		}
		if cv.inlineEdit != nil && ta.Shortcut(0, ui.KeyEscape) {
			cv.cancelInlineEdit()
		}
	})
	if cv.inlineEdit != nil {
		pressedOutside := wrap.PressedOutside()
		if textFocusLeft || pressedOutside {
			cv.commitInlineEdit()
			cv.invalidate()
		}
	}
}

// --- Keyboard shortcuts (100% suppressed while editing text or in modal!) ---

func (cv *Canvas) handleWindowShortcuts(c *ui.Context, readOnly bool) {
	cv.pruneCardTitleEdit(readOnly)
	if cv.picker.open || cv.helpOpen || cv.ctxMenu.open {
		return
	}
	if cv.noteCardMenuID != "" || cv.shapesMenuOpen || cv.miniBarPopover != "" {
		if c.Shortcut(0, ui.KeyEscape) {
			if cv.noteCardMenuID != "" {
				cv.noteCardMenuID = ""
			} else if cv.shapesMenuOpen {
				cv.shapesMenuOpen = false
			} else {
				cv.miniBarPopover = ""
			}
		}
		return
	}
	if cv.drag != nil || cv.cardDrag != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			if cv.drag != nil {
				cv.cancelActiveDrag()
			} else if cv.cardDrag != nil {
				cv.cancelCardDrag()
			}
		}
		return
	}
	if cv.editingCardTitleElID != "" && !c.FocusTakesText() && c.Shortcut(0, ui.KeyEscape) {
		cv.cancelNoteCardTitleEdit()
		return
	}
	if cv.inlineEdit != nil && !c.FocusTakesText() && c.Shortcut(0, ui.KeyEscape) {
		cv.cancelInlineEdit()
		return
	}
	textEditing := cv.inlineEdit != nil || cv.editingCardTitleElID != "" || c.FocusTakesText()

	if !textEditing {
		if !readOnly && c.Shortcut(ui.Cmd, ui.KeyZ) {
			cv.Undo()
			return
		}
		if !readOnly && (c.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) || c.Shortcut(ui.Cmd, ui.KeyY)) {
			cv.Redo()
			return
		}
		if !readOnly && c.Shortcut(ui.Cmd, ui.KeyD) {
			cv.duplicateSelected()
			return
		}
		if !readOnly && c.Shortcut(ui.Cmd|ui.Shift, ui.KeyL) {
			cv.toggleLockSelected()
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyA) {
			cv.selectAll()
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyC) {
			cv.copySelectedWithContext(c)
			return
		}
		if !readOnly && c.Shortcut(ui.Cmd, ui.KeyV) {
			cv.pasteFromContext(c, nil)
			return
		}
		if c.Shortcut(ui.Cmd, ui.Key0) {
			cv.ResetZoom()
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyEqual) {
			cv.ZoomIn()
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyMinus) {
			cv.ZoomOut()
			return
		}
		if c.Shortcut(ui.Shift, ui.Key1) {
			cv.ZoomFit()
			return
		}
		if c.Shortcut(ui.Shift, ui.KeySlash) {
			cv.helpOpen = true
			return
		}

		if !readOnly && len(cv.selected) > 0 && (c.Shortcut(0, ui.KeyBackspace) || c.Shortcut(0, ui.KeyDelete)) {
			cv.deleteSelected()
			return
		}

		if !readOnly && !cv.ctxMenu.open && cv.drag == nil && cv.cardDrag == nil && len(cv.selected) > 0 {
			switch {
			case c.Shortcut(0, ui.KeyUp):
				cv.nudgeSelected(0, -1)
				return
			case c.Shortcut(0, ui.KeyDown):
				cv.nudgeSelected(0, 1)
				return
			case c.Shortcut(0, ui.KeyLeft):
				cv.nudgeSelected(-1, 0)
				return
			case c.Shortcut(0, ui.KeyRight):
				cv.nudgeSelected(1, 0)
				return
			case c.Shortcut(ui.Shift, ui.KeyUp):
				cv.nudgeSelected(0, -GridSize)
				return
			case c.Shortcut(ui.Shift, ui.KeyDown):
				cv.nudgeSelected(0, GridSize)
				return
			case c.Shortcut(ui.Shift, ui.KeyLeft):
				cv.nudgeSelected(-GridSize, 0)
				return
			case c.Shortcut(ui.Shift, ui.KeyRight):
				cv.nudgeSelected(GridSize, 0)
				return
			}

			if len(cv.selected) == 1 && c.Shortcut(0, ui.KeyEnter) {
				for id := range cv.selected {
					idx := cv.findElementIndex(id)
					if idx < 0 || cv.scene.Elements[idx].Locked {
						break
					}
					el := cv.scene.Elements[idx]
					switch el.Type {
					case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText, ElementArrow, ElementLine, ElementFrame:
						cv.startInlineEdit(id)
					case ElementNoteCard:
						cv.toggleNoteCardDisplayMode(id)
					}
				}
				return
			}
		}

		if cv.drag != nil || cv.cardDrag != nil || len(cv.selected) > 0 || cv.tool != ToolSelect {
			if c.Shortcut(0, ui.KeyEscape) {
				if cv.drag != nil {
					cv.cancelActiveDrag()
					return
				}
				if cv.cardDrag != nil {
					cv.cancelCardDrag()
					return
				}
				if len(cv.selected) > 0 {
					cv.selected = make(map[string]bool)
					return
				}
				cv.tool = ToolSelect
				return
			}
		}

		if !readOnly {
			switch {
			case c.Shortcut(0, ui.KeyV):
				cv.shapesMenuOpen = false
				cv.tool = ToolSelect
			case c.Shortcut(0, ui.KeyH):
				cv.shapesMenuOpen = false
				cv.tool = ToolHand
			case c.Shortcut(0, ui.KeyP):
				cv.shapesMenuOpen = false
				cv.tool = ToolPen
			case c.Shortcut(0, ui.KeyR):
				cv.shapesMenuOpen = false
				cv.tool = ToolRect
			case c.Shortcut(0, ui.KeyO):
				cv.shapesMenuOpen = false
				cv.tool = ToolEllipse
			case c.Shortcut(0, ui.KeyD):
				cv.shapesMenuOpen = false
				cv.tool = ToolDiamond
			case c.Shortcut(0, ui.KeyS):
				cv.shapesMenuOpen = false
				cv.tool = ToolSticky
			case c.Shortcut(0, ui.KeyA):
				cv.shapesMenuOpen = false
				cv.tool = ToolArrow
			case c.Shortcut(0, ui.KeyL):
				cv.shapesMenuOpen = false
				cv.tool = ToolLine
			case c.Shortcut(0, ui.KeyT):
				cv.shapesMenuOpen = false
				cv.tool = ToolText
			case c.Shortcut(0, ui.KeyF):
				cv.shapesMenuOpen = false
				cv.tool = ToolFrame
			case c.Shortcut(0, ui.KeyE):
				cv.shapesMenuOpen = false
				cv.tool = ToolEraser
			case c.Shortcut(0, ui.KeyI):
				cv.shapesMenuOpen = false
				cv.triggerImageInsert()
			case c.Shortcut(0, ui.KeyN):
				cv.shapesMenuOpen = false
				cv.OpenNotePicker()
			}
		}
	}
}

// --- Canvas Pointer / Wheel / Pinch Input State Machine ---

func (cv *Canvas) handleCanvasInput(ev ui.InputEvent) bool {
	local := Point{X: float64(ev.X), Y: float64(ev.Y)}
	world := ScreenToWorld(local, cv.scene.Viewport)

	switch ev.Kind {
	case ui.InputScroll:
		cv.vpSnapPending = true
		if ev.Mods&(ui.Cmd|ui.Ctrl) != 0 {
			factor := math.Exp(-float64(ev.DY) * 0.008)
			if !ev.Precise {
				if ev.DY < 0 {
					factor = 1.12
				} else if ev.DY > 0 {
					factor = 1.0 / 1.12
				}
			}
			prevZoom := cv.scene.Viewport.Zoom
			cv.scene.Viewport = ZoomAroundPoint(cv.scene.Viewport, cv.scene.Viewport.Zoom*factor, local)
			cv.displayVP = cv.scene.Viewport
			if cv.scene.Viewport.Zoom != prevZoom {
				cv.recordZoomGesture()
			}
			return true
		}
		cv.scene.Viewport.X -= float64(ev.DX)
		cv.scene.Viewport.Y -= float64(ev.DY)
		cv.displayVP = cv.scene.Viewport
		return true

	case ui.InputZoom:
		cv.vpSnapPending = true
		scale := float64(ev.Scale)
		if scale > 0 && !math.IsNaN(scale) && !math.IsInf(scale, 0) {
			prevZoom := cv.scene.Viewport.Zoom
			cv.scene.Viewport = ZoomAroundPoint(cv.scene.Viewport, cv.scene.Viewport.Zoom*scale, local)
			cv.displayVP = cv.scene.Viewport
			if cv.scene.Viewport.Zoom != prevZoom {
				cv.recordZoomGesture()
			}
		}
		return true

	case ui.InputPointerMove:
		cv.hoverLocal = local
		cv.hoverWorld = world
		cv.hasHover = true
		if cv.drag != nil {
			cv.updateDrag(ev, local, world)
			return true
		}
		if cv.tool == ToolArrow || cv.tool == ToolLine {
			cv.hoverAnchor = cv.findNearestAnchor(world, nil, 24/ClampZoom(cv.scene.Viewport.Zoom))
		} else {
			cv.hoverAnchor = nil
		}
		return false

	case ui.InputPointerDown:
		cv.hoverLocal = local
		cv.hoverWorld = world
		cv.hasHover = true

		if cv.ctxMenu.open {
			cv.closeContextMenu()
		}
		cv.shapesMenuOpen = false
		cv.miniBarPopover = ""
		cv.noteCardMenuID = ""

		if cv.inlineEdit != nil {
			// Consume clicks on wb-surface outside the inline editor without eagerly
			// committing stale *value or starting a marquee drag; renderInlineTextEditor
			// commits on the next frame after ui.TextAreaBase syncs pending/IME text.
			cv.invalidate()
			return true
		}

		if ev.Button == 1 {
			tol := 8.0 / ClampZoom(cv.scene.Viewport.Zoom)
			if hit := cv.hitTestTopmost(world, tol); hit != nil {
				if !cv.selected[hit.ID] {
					cv.selected = map[string]bool{hit.ID: true}
				}
				cv.openContextMenu(local, hit.ID)
			} else {
				cv.openContextMenu(local, "")
			}
			return true
		}

		if ev.Button == 2 || cv.tool == ToolHand || cv.spaceHeld {
			cv.drag = &activeDrag{
				mode:       dragPan,
				startLocal: local,
				curLocal:   local,
				startVP:    cv.scene.Viewport,
			}
			return true
		}

		if ev.Button != 0 {
			return false
		}

		if cv.readOnly {
			cv.drag = &activeDrag{
				mode:       dragPan,
				startLocal: local,
				curLocal:   local,
				startVP:    cv.scene.Viewport,
			}
			return true
		}

		return cv.handlePrimaryPointerDown(ev, local, world)

	case ui.InputPointerUp:
		if cv.drag == nil {
			return false
		}
		if ev.Canceled {
			cv.cancelActiveDrag()
			return true
		}
		cv.finishDrag(local, world)
		return true
	}

	return false
}

func (cv *Canvas) handlePrimaryPointerDown(ev ui.InputEvent, local, world Point) bool {
	tol := 8.0 / ClampZoom(cv.scene.Viewport.Zoom)

	// --- Tool: Eraser ---
	if cv.tool == ToolEraser {
		erased := make(map[string]bool)
		cv.drag = &activeDrag{
			mode:       dragErase,
			startLocal: local,
			startWorld: world,
			curLocal:   local,
			curWorld:   world,
			erasedIDs:  erased,
		}
		cv.eraseAtWorldPoint(world, tol*1.5)
		return true
	}

	// --- Tool: Select ---
	if cv.tool == ToolSelect {
		// 1. Check connector endpoint handle drag when a single unlocked arrow/line is selected.
		if len(cv.selected) == 1 {
			byID := cv.cachedElementsPtrByID()
			for id := range cv.selected {
				if el := byID[id]; el != nil {
					if !el.Locked && (el.Type == ElementArrow || el.Type == ElementLine) {
						start, end := resolveConnectorEndpointsPtr(el, byID)
						endTol := 11.0 / ClampZoom(cv.scene.Viewport.Zoom)
						if Distance(world, end) <= endTol {
							cv.drag = &activeDrag{
								mode:        dragConnectorEndpoint,
								elementID:   el.ID,
								draggingEnd: true,
								startLocal:  local,
								startWorld:  world,
								curLocal:    local,
								curWorld:    world,
							}
							return true
						}
						if Distance(world, start) <= endTol {
							cv.drag = &activeDrag{
								mode:        dragConnectorEndpoint,
								elementID:   el.ID,
								draggingEnd: false,
								startLocal:  local,
								startWorld:  world,
								curLocal:    local,
								curWorld:    world,
							}
							return true
						}
					}
				}
			}
		}

		// 2. Check quick-connect ports & 8-way resize handles on single selected unlocked element.
		if len(cv.selected) == 1 {
			byID := cv.cachedElementsPtrByID()
			for id := range cv.selected {
				if el := byID[id]; el != nil {
					if port, ok := HitTestQuickConnectPort(world, *el, cv.scene.Viewport.Zoom); ok {
						cv.drag = &activeDrag{
							mode:        dragCreateConnector,
							createTool:  ToolArrow,
							startLocal:  local,
							startWorld:  port.AnchorPt,
							curLocal:    local,
							curWorld:    world,
							startAnchor: &AnchorHit{ElementID: el.ID, Anchor: port.Anchor, Point: port.AnchorPt},
						}
						return true
					}
					if !el.Locked && el.Type != ElementArrow && el.Type != ElementLine && el.Type != ElementPen {
						bounds := RectBounds{X: el.X, Y: el.Y, Width: el.Width, Height: el.Height}
						if h, ok := HitTestResizeHandle(world, bounds, cv.scene.Viewport.Zoom); ok {
							cv.drag = &activeDrag{
								mode:       dragResize,
								elementID:  el.ID,
								handle:     h,
								origBounds: bounds,
								moveIDs:    map[string]bool{el.ID: true},
								startLocal: local,
								startWorld: world,
								curLocal:   local,
								curWorld:   world,
							}
							return true
						}
					}
				}
			}
		}

		// 3. Check element hit test.
		if hit := cv.hitTestTopmost(world, tol); hit != nil {
			// Check compact NoteCard subtle open-note header icon first.
			if hit.Type == ElementNoteCard && hit.DisplayMode != NoteCardExpanded {
				openR := compactNoteCardOpenRect(*hit)
				if pointInBounds(world, openR) {
					cv.selected = map[string]bool{hit.ID: true}
					if cv.deps.OpenNote != nil {
						cv.deps.OpenNote(hit.NoteID)
					}
					return true
				}
			}

			// Double-click -> open native inline text editor (or toggle noteCard).
			if ev.Clicks >= 2 {
				cv.selected = map[string]bool{hit.ID: true}
				if hit.Locked {
					return true
				}
				if hit.Type == ElementNoteCard {
					cv.toggleNoteCardDisplayMode(hit.ID)
				} else {
					cv.startInlineEdit(hit.ID)
				}
				return true
			}

			// Single click selection (Shift toggles).
			if ev.Mods&ui.Shift != 0 {
				if cv.selected[hit.ID] {
					delete(cv.selected, hit.ID)
				} else {
					cv.selected[hit.ID] = true
				}
			} else if !cv.selected[hit.ID] {
				cv.selected = map[string]bool{hit.ID: true}
			}

			// Begin drag-move for unlocked elements (including enclosed unlocked children whenever a frame is moved).
			// Undo snapshot and origElems are populated lazily on the first pointer-move mutation so bare clicks
			// perform zero scene or element cloning.
			byID := cv.cachedElementsPtrByID()
			moveIDs := make(map[string]bool, len(cv.selected))
			movingFrame := false
			for id := range cv.selected {
				el := byID[id]
				if el == nil || el.Locked {
					continue
				}
				moveIDs[id] = true
				if el.Type == ElementFrame {
					movingFrame = true
					for _, childID := range ElementsInsideFrame(*el, cv.scene.Elements) {
						if child := byID[childID]; child != nil && !child.Locked {
							moveIDs[childID] = true
						}
					}
				}
			}
			if len(moveIDs) == 0 {
				return true
			}

			cv.drag = &activeDrag{
				mode:        dragMove,
				startLocal:  local,
				startWorld:  world,
				curLocal:    local,
				curWorld:    world,
				moveIDs:     moveIDs,
				movingFrame: movingFrame,
			}
			return true
		}

		// 4. Double-click blank canvas -> insert & focus an inline Text element directly.
		if ev.Clicks >= 2 {
			cv.createTextAndStartEdit(world)
			return true
		}

		// 5. Blank canvas click -> start Marquee box selection (a zero-displacement click on an
		// empty editable canvas creates and focuses an inline Text element on pointer release).
		if ev.Mods&ui.Shift == 0 {
			cv.selected = make(map[string]bool)
		}
		cv.drag = &activeDrag{
			mode:           dragMarquee,
			startedOnEmpty: len(cv.scene.Elements) == 0 && !cv.readOnly && ev.Mods&ui.Shift == 0,
			startLocal:     local,
			startWorld:     world,
			curLocal:       local,
			curWorld:       world,
		}
		return true
	}

	// --- Tool: Pressure-sensitive Pen ---
	if cv.tool == ToolPen {
		pr := float64(ev.Pressure)
		hasP := ev.Pointer == ui.PointerPen || (pr > 0 && math.Abs(pr-0.5) > 0.02)
		if !hasP {
			pr = 0.5
		}
		cv.drag = &activeDrag{
			mode:           dragCreatePen,
			createTool:     cv.tool,
			startLocal:     local,
			startWorld:     world,
			curLocal:       local,
			curWorld:       world,
			penStrokeWidth: cv.defaultStrokeWidth,
			penPoints: []PenPoint{{
				X:           world.X,
				Y:           world.Y,
				Pressure:    clampFloat(pr, 0.05, 1),
				HasPressure: hasP,
			}},
		}
		return true
	}

	// --- Tool: Smart Arrow / Line ---
	if cv.tool == ToolArrow || cv.tool == ToolLine {
		snap := cv.findNearestAnchor(world, nil, 24/ClampZoom(cv.scene.Viewport.Zoom))
		startPt := world
		if snap != nil {
			startPt = snap.Point
		} else if cv.gridSnap {
			startPt = Point{X: SnapToGrid(world.X, true), Y: SnapToGrid(world.Y, true)}
		}
		cv.drag = &activeDrag{
			mode:        dragCreateConnector,
			createTool:  cv.tool,
			startLocal:  local,
			startWorld:  startPt,
			curLocal:    local,
			curWorld:    startPt,
			startAnchor: snap,
		}
		return true
	}

	// --- Tool: Text (single click creates and immediately starts inline editing!) ---
	if cv.tool == ToolText {
		preSnap := snapshotScene(cv.scene)
		el := Element{
			ID:          NewElementID("text"),
			Type:        ElementText,
			X:           SnapToGrid(world.X, cv.gridSnap),
			Y:           SnapToGrid(world.Y-14, cv.gridSnap),
			Width:       200,
			Height:      42,
			StrokeColor: cv.defaultStroke,
			FillColor:   "transparent",
			StrokeWidth: cv.defaultStrokeWidth,
			StrokeStyle: StrokeSolid,
			Opacity:     cv.defaultOpacity,
			Text:        "",
			geomVersion: nextElementGeomVersion(),
		}
		cv.scene.Elements = append(cv.scene.Elements, el)
		cv.bumpSceneVersion()
		cv.selected = map[string]bool{el.ID: true}
		cv.tool = ToolSelect
		cv.startInlineEditNew(el.ID, preSnap)
		return true
	}

	// --- Tool: Sticky / Rect / Ellipse / Diamond / Frame ---
	if cv.tool == ToolRect || cv.tool == ToolEllipse || cv.tool == ToolDiamond ||
		cv.tool == ToolSticky || cv.tool == ToolFrame {
		sx := SnapToGrid(world.X, cv.gridSnap)
		sy := SnapToGrid(world.Y, cv.gridSnap)
		cv.drag = &activeDrag{
			mode:       dragCreateShape,
			createTool: cv.tool,
			startLocal: local,
			startWorld: Point{X: sx, Y: sy},
			curLocal:   local,
			curWorld:   Point{X: sx, Y: sy},
		}
		return true
	}

	return false
}

func (cv *Canvas) ensureDragUndoSnapshot(d *activeDrag) {
	if d == nil || d.hasSnapshot {
		return
	}
	if d.snapshot.Elements != nil {
		d.hasSnapshot = true
		return
	}
	d.snapshot = snapshotScene(cv.scene)
	d.hasSnapshot = true
}

func (cv *Canvas) cachedSpatialGrid(byID map[string]*Element) *spatialGrid {
	cv.ensureSceneMeta()
	if cv.sceneHasConnectors && byID == nil {
		byID = cv.cachedElementsPtrByID()
	}
	return cv.spatial.ensureBuilt(cv.sceneVersion, cv.scene.Elements, byID)
}

func (cv *Canvas) visibleWorldBounds() RectBounds {
	if cv.canvasW <= 0 || cv.canvasH <= 0 {
		return RectBounds{}
	}
	vp := cv.scene.Viewport
	z := ClampZoom(vp.Zoom)
	margin := math.Max(64.0/z, 32.0)
	return RectBounds{
		X:      -vp.X/z - margin,
		Y:      -vp.Y/z - margin,
		Width:  float64(cv.canvasW)/z + margin*2,
		Height: float64(cv.canvasH)/z + margin*2,
	}
}

func (cv *Canvas) findNearestAnchor(world Point, exclude map[string]bool, threshold float64) *AnchorHit {
	return findNearestAnchorWithSpatial(world, cv.scene.Elements, cv.cachedSpatialGrid(nil), exclude, threshold)
}

func (cv *Canvas) hitTestTopmost(world Point, tol float64) *Element {
	cv.ensureSceneMeta()
	var byID map[string]*Element
	if cv.sceneHasConnectors {
		byID = cv.cachedElementsPtrByID()
	}
	cv.penCache.sceneVersion = cv.sceneVersion
	return hitTestTopmostWithSpatial(world, cv.scene.Elements, byID, &cv.penCache, cv.cachedSpatialGrid(byID), tol)
}

func (cv *Canvas) eraseAtWorldPoint(world Point, tol float64) {
	if cv.drag == nil || cv.drag.mode != dragErase {
		return
	}
	hit := cv.hitTestTopmost(world, tol)
	if hit == nil || hit.Locked {
		return
	}
	cv.ensureDragUndoSnapshot(cv.drag)
	targetID := hit.ID
	kept := make([]Element, 0, len(cv.scene.Elements)-1)
	for _, el := range cv.scene.Elements {
		if el.ID == targetID {
			continue
		}
		if el.StartBinding != nil && el.StartBinding.ElementID == targetID {
			el.StartBinding = nil
		}
		if el.EndBinding != nil && el.EndBinding.ElementID == targetID {
			el.EndBinding = nil
		}
		kept = append(kept, el)
	}
	cv.scene.Elements = kept
	cv.bumpSceneVersion()
	delete(cv.selected, targetID)
	cv.drag.erasedIDs[targetID] = true
	cv.drag.moved = true
}

func (cv *Canvas) updateDrag(ev ui.InputEvent, local, world Point) {
	d := cv.drag
	if d == nil {
		return
	}
	d.curLocal = local
	d.curWorld = world

	switch d.mode {
	case dragPan:
		cv.scene.Viewport.X = d.startVP.X + (local.X - d.startLocal.X)
		cv.scene.Viewport.Y = d.startVP.Y + (local.Y - d.startLocal.Y)
		cv.vpSnapPending = true
		cv.displayVP = cv.scene.Viewport

	case dragErase:
		tol := 12.0 / ClampZoom(cv.scene.Viewport.Zoom)
		cv.eraseAtWorldPoint(world, tol)

	case dragMove:
		byID := cv.cachedElementsPtrByID()
		if d.origElems == nil {
			d.origElems = make(map[string]Element, len(d.moveIDs))
			for id := range d.moveIDs {
				if el := byID[id]; el != nil {
					d.origElems[id] = *el
				}
			}
		}
		dx := world.X - d.startWorld.X
		dy := world.Y - d.startWorld.Y
		if math.Abs(dx) > 0.5 || math.Abs(dy) > 0.5 {
			d.moved = true
		}

		var movingBounds RectBounds
		hasMoving := false
		for id := range cv.selected {
			orig, ok := d.origElems[id]
			if !ok {
				continue
			}
			b := RectBounds{X: orig.X + dx, Y: orig.Y + dy, Width: orig.Width, Height: orig.Height}
			if !hasMoving {
				movingBounds = b
				hasMoving = true
			} else {
				x0 := math.Min(movingBounds.X, b.X)
				y0 := math.Min(movingBounds.Y, b.Y)
				x1 := math.Max(movingBounds.X+movingBounds.Width, b.X+b.Width)
				y1 := math.Max(movingBounds.Y+movingBounds.Height, b.Y+b.Height)
				movingBounds = RectBounds{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
			}
		}

		cv.guides = nil
		if hasMoving && ev.Mods&ui.Alt == 0 {
			adx, ady, guides := computeAlignmentGuidesWithSpatial(
				movingBounds, cv.scene.Elements, byID,
				cv.cachedSpatialGrid(byID), cv.visibleWorldBounds(),
				d.moveIDs, 6.0/ClampZoom(cv.scene.Viewport.Zoom),
			)
			cv.guides = guides
			hasXGuide, hasYGuide := false, false
			for _, g := range guides {
				if g.Vertical {
					hasXGuide = true
				} else {
					hasYGuide = true
				}
			}
			if hasXGuide {
				dx += adx
			} else if cv.gridSnap {
				dx += SnapToGrid(movingBounds.X, true) - movingBounds.X
			}
			if hasYGuide {
				dy += ady
			} else if cv.gridSnap {
				dy += SnapToGrid(movingBounds.Y, true) - movingBounds.Y
			}
		}

		changed := false
		for id, orig := range d.origElems {
			el := byID[id]
			if el == nil {
				continue
			}
			nextX := orig.X + dx
			nextY := orig.Y + dy
			if el.X != nextX || el.Y != nextY {
				changed = true
				break
			}
		}
		if !changed {
			return
		}
		cv.ensureDragUndoSnapshot(d)
		for id, orig := range d.origElems {
			el := byID[id]
			if el == nil {
				continue
			}
			el.X = orig.X + dx
			el.Y = orig.Y + dy
			if el.Type == ElementArrow || el.Type == ElementLine {
				if el.StartBinding == nil || d.moveIDs[el.StartBinding.ElementID] {
					el.StartPoint = Point{X: orig.StartPoint.X + dx, Y: orig.StartPoint.Y + dy}
				}
				if el.EndBinding == nil || d.moveIDs[el.EndBinding.ElementID] {
					el.EndPoint = Point{X: orig.EndPoint.X + dx, Y: orig.EndPoint.Y + dy}
				}
			}
			if el.Type != ElementPen {
				el.bumpGeomVersion()
			}
		}
		SyncBoundConnectorsWithIndex(cv.scene.Elements, byID, cv.cachedBoundConnectors(), d.moveIDs)
		cv.bumpSceneGeometryVersion()

	case dragResize:
		byID := cv.cachedElementsPtrByID()
		el := byID[d.elementID]
		if el == nil {
			return
		}
		dx := world.X - d.startWorld.X
		dy := world.Y - d.startWorld.Y
		if math.Abs(dx) > 0.5 || math.Abs(dy) > 0.5 {
			d.moved = true
		}
		minW, minH := 24.0, 24.0
		if el.Type == ElementNoteCard {
			if el.DisplayMode == NoteCardExpanded {
				minW, minH = NoteCardExpandedMinWidth, NoteCardExpandedMinHeight
			} else {
				minW, minH = 220, 120
			}
		}
		keepAspect := ev.Mods&ui.Shift != 0 || el.Type == ElementImage
		next := ApplyResize(d.origBounds, d.handle, dx, dy, keepAspect, minW, minH)
		if cv.gridSnap && !keepAspect {
			origRight := d.origBounds.X + d.origBounds.Width
			origBottom := d.origBounds.Y + d.origBounds.Height
			switch d.handle {
			case HandleNW, HandleW, HandleSW:
				snappedLeft := SnapToGrid(next.X, true)
				if origRight-snappedLeft < minW {
					snappedLeft = origRight - minW
				}
				next.X = snappedLeft
				next.Width = origRight - snappedLeft
			case HandleNE, HandleE, HandleSE:
				snappedRight := SnapToGrid(next.X+next.Width, true)
				if snappedRight-d.origBounds.X < minW {
					snappedRight = d.origBounds.X + minW
				}
				next.X = d.origBounds.X
				next.Width = snappedRight - d.origBounds.X
			}
			switch d.handle {
			case HandleNW, HandleN, HandleNE:
				snappedTop := SnapToGrid(next.Y, true)
				if origBottom-snappedTop < minH {
					snappedTop = origBottom - minH
				}
				next.Y = snappedTop
				next.Height = origBottom - snappedTop
			case HandleSW, HandleS, HandleSE:
				snappedBottom := SnapToGrid(next.Y+next.Height, true)
				if snappedBottom-d.origBounds.Y < minH {
					snappedBottom = d.origBounds.Y + minH
				}
				next.Y = d.origBounds.Y
				next.Height = snappedBottom - d.origBounds.Y
			}
		}
		if el.X == next.X && el.Y == next.Y && el.Width == next.Width && el.Height == next.Height {
			return
		}
		cv.ensureDragUndoSnapshot(d)
		el.X, el.Y, el.Width, el.Height = next.X, next.Y, next.Width, next.Height
		el.bumpGeomVersion()
		if d.moveIDs == nil {
			d.moveIDs = map[string]bool{el.ID: true}
		}
		SyncBoundConnectorsWithIndex(cv.scene.Elements, byID, cv.cachedBoundConnectors(), d.moveIDs)
		cv.bumpSceneGeometryVersion()

	case dragMarquee:
		if Distance(d.startLocal, local) > 3 {
			d.moved = true
		}
		marquee := RectBounds{
			X:      d.startWorld.X,
			Y:      d.startWorld.Y,
			Width:  world.X - d.startWorld.X,
			Height: world.Y - d.startWorld.Y,
		}
		cv.ensureSceneMeta()
		var byID map[string]*Element
		if cv.sceneHasConnectors {
			byID = cv.cachedElementsPtrByID()
		}
		ids := elementsInMarqueeWithSpatial(marquee, cv.scene.Elements, byID, cv.cachedSpatialGrid(byID))
		nextSel := make(map[string]bool, len(ids))
		for _, id := range ids {
			nextSel[id] = true
		}
		cv.selected = nextSel

	case dragCreatePen:
		last := d.penPoints[len(d.penPoints)-1]
		if math.Hypot(world.X-last.X, world.Y-last.Y) >= 1.2/ClampZoom(cv.scene.Viewport.Zoom) {
			pr := float64(ev.Pressure)
			hasP := ev.Pointer == ui.PointerPen || (pr > 0 && math.Abs(pr-0.5) > 0.02)
			if !hasP {
				pr = 0.5
			}
			d.penPoints = append(d.penPoints, PenPoint{
				X:           world.X,
				Y:           world.Y,
				Pressure:    clampFloat(pr, 0.05, 1),
				HasPressure: hasP,
			})
			d.moved = true
		}

	case dragCreateShape:
		if cv.gridSnap {
			d.curWorld = Point{X: SnapToGrid(world.X, true), Y: SnapToGrid(world.Y, true)}
		}
		if Distance(d.startWorld, d.curWorld) > 3 {
			d.moved = true
		}

	case dragCreateConnector:
		var exclude map[string]bool
		if d.startAnchor != nil && d.startAnchor.ElementID != "" {
			exclude = map[string]bool{d.startAnchor.ElementID: true}
		}
		snap := cv.findNearestAnchor(world, exclude, 24/ClampZoom(cv.scene.Viewport.Zoom))
		d.endAnchor = snap
		cv.hoverAnchor = snap
		if snap != nil {
			d.curWorld = snap.Point
		} else if cv.gridSnap {
			d.curWorld = Point{X: SnapToGrid(world.X, true), Y: SnapToGrid(world.Y, true)}
		}
		if Distance(d.startWorld, d.curWorld) > 4 {
			d.moved = true
		}

	case dragConnectorEndpoint:
		idx := cv.findElementIndex(d.elementID)
		if idx < 0 {
			return
		}
		el := &cv.scene.Elements[idx]
		snap := cv.findNearestAnchor(world, map[string]bool{el.ID: true}, 24/ClampZoom(cv.scene.Viewport.Zoom))
		cv.hoverAnchor = snap
		targetPt := world
		var binding *ArrowBinding
		if snap != nil {
			targetPt = snap.Point
			binding = &ArrowBinding{ElementID: snap.ElementID, Anchor: snap.Anchor}
		} else if cv.gridSnap {
			targetPt = Point{X: SnapToGrid(world.X, true), Y: SnapToGrid(world.Y, true)}
		}
		cv.ensureDragUndoSnapshot(d)
		if d.draggingEnd {
			el.EndPoint = targetPt
			el.EndBinding = binding
		} else {
			el.StartPoint = targetPt
			el.StartBinding = binding
		}
		b := ComputeConnectorBounds(el.StartPoint, el.EndPoint)
		el.X, el.Y, el.Width, el.Height = b.X, b.Y, b.Width, b.Height
		el.bumpGeomVersion()
		cv.bumpSceneVersion()
		d.moved = true
	}
}

func (cv *Canvas) finishDrag(local, world Point) {
	d := cv.drag
	cv.drag = nil
	cv.guides = nil
	cv.hoverAnchor = nil
	if d == nil {
		return
	}

	switch d.mode {
	case dragPan:
		return

	case dragMarquee:
		if d.startedOnEmpty && !d.moved && Distance(d.startLocal, local) <= 3 && !cv.readOnly && len(cv.scene.Elements) == 0 {
			cv.createTextAndStartEdit(d.startWorld)
		}
		return

	case dragMove, dragResize, dragConnectorEndpoint, dragErase:
		if d.moved && (d.hasSnapshot || d.snapshot.Elements != nil) {
			cv.history.PushOwned(d.snapshot)
			cv.markDirty()
			if d.mode == dragErase && len(d.erasedIDs) > 0 {
				msg := "Erased item"
				if len(d.erasedIDs) > 1 {
					msg = fmt.Sprintf("Erased %d items", len(d.erasedIDs))
				}
				cv.notifyToastUndo(msg, "Undo", func() {
					cv.Undo()
					cv.invalidate()
				})
			}
		}

	case dragCreatePen:
		if len(d.penPoints) == 0 {
			return
		}
		x, y, w, h, rel := NormalizePenPoints(d.penPoints)
		el := Element{
			ID:          NewElementID("pen"),
			Type:        ElementPen,
			X:           x,
			Y:           y,
			Width:       w,
			Height:      h,
			StrokeColor: cv.defaultStroke,
			FillColor:   "transparent",
			StrokeWidth: cv.defaultStrokeWidth,
			StrokeStyle: StrokeSolid,
			Opacity:     cv.defaultOpacity,
			Points:      rel,
			geomVersion: nextElementGeomVersion(),
		}
		if d.hasSnapshot || d.snapshot.Elements != nil {
			cv.history.PushOwned(d.snapshot)
		} else {
			cv.pushHistory()
		}
		cv.scene.Elements = append(cv.scene.Elements, el)
		cv.markDirty()

	case dragCreateShape:
		elType := ElementType(d.createTool)
		if !isSupportedElementType(elType) {
			return
		}
		x := math.Min(d.startWorld.X, d.curWorld.X)
		y := math.Min(d.startWorld.Y, d.curWorld.Y)
		w := math.Abs(d.curWorld.X - d.startWorld.X)
		h := math.Abs(d.curWorld.Y - d.startWorld.Y)
		if !d.moved || (w < 12 && h < 12) {
			w = defaultElementWidth(elType)
			h = defaultElementHeight(elType)
			x = SnapToGrid(d.startWorld.X-w/2, cv.gridSnap)
			y = SnapToGrid(d.startWorld.Y-h/2, cv.gridSnap)
		}
		el := cv.buildNewShapeElement(elType, x, y, w, h)
		if d.hasSnapshot || d.snapshot.Elements != nil {
			cv.history.PushOwned(d.snapshot)
		} else {
			cv.pushHistory()
		}
		cv.scene.Elements = append(cv.scene.Elements, el)
		cv.selected = map[string]bool{el.ID: true}
		cv.tool = ToolSelect
		cv.markDirty()

	case dragCreateConnector:
		startPt := d.startWorld
		endPt := d.curWorld
		if !d.moved && Distance(startPt, endPt) < 8 {
			endPt = Point{X: startPt.X + 160, Y: startPt.Y}
		}
		b := ComputeConnectorBounds(startPt, endPt)
		elType := ElementArrow
		endHead := ArrowheadArrow
		if d.createTool == ToolLine {
			elType = ElementLine
			endHead = ArrowheadNone
		}
		var startBind, endBind *ArrowBinding
		if d.startAnchor != nil {
			startBind = &ArrowBinding{ElementID: d.startAnchor.ElementID, Anchor: d.startAnchor.Anchor}
		}
		if d.endAnchor != nil && (d.startAnchor == nil || d.endAnchor.ElementID != d.startAnchor.ElementID || d.endAnchor.Anchor != d.startAnchor.Anchor) {
			endBind = &ArrowBinding{ElementID: d.endAnchor.ElementID, Anchor: d.endAnchor.Anchor}
		}
		el := Element{
			ID:             NewElementID(string(elType)),
			Type:           elType,
			X:              b.X,
			Y:              b.Y,
			Width:          b.Width,
			Height:         b.Height,
			StrokeColor:    cv.defaultStroke,
			FillColor:      "transparent",
			StrokeWidth:    cv.defaultStrokeWidth,
			StrokeStyle:    cv.defaultStrokeStyle,
			Opacity:        cv.defaultOpacity,
			StartPoint:     startPt,
			EndPoint:       endPt,
			StartBinding:   startBind,
			EndBinding:     endBind,
			Routing:        cv.defaultRouting,
			StartArrowhead: ArrowheadNone,
			EndArrowhead:   endHead,
			geomVersion:    nextElementGeomVersion(),
		}
		if d.hasSnapshot || d.snapshot.Elements != nil {
			cv.history.PushOwned(d.snapshot)
		} else {
			cv.pushHistory()
		}
		cv.scene.Elements = append(cv.scene.Elements, el)
		cv.selected = map[string]bool{el.ID: true}
		cv.tool = ToolSelect
		cv.markDirty()
	}
}

func (cv *Canvas) cancelActiveDrag() {
	if cv.drag == nil {
		return
	}
	if (cv.drag.mode == dragMove || cv.drag.mode == dragResize ||
		cv.drag.mode == dragConnectorEndpoint || cv.drag.mode == dragErase) &&
		(cv.drag.hasSnapshot || cv.drag.snapshot.Elements != nil) {
		cv.scene = cv.drag.snapshot
		cv.bumpSceneVersion()
	}
	cv.drag = nil
	cv.guides = nil
	cv.hoverAnchor = nil
}

func (cv *Canvas) buildNewShapeElement(t ElementType, x, y, w, h float64) Element {
	el := Element{
		ID:          NewElementID(string(t)),
		Type:        t,
		X:           x,
		Y:           y,
		Width:       math.Max(24, w),
		Height:      math.Max(24, h),
		StrokeColor: cv.defaultStroke,
		FillColor:   cv.defaultFill,
		StrokeWidth: cv.defaultStrokeWidth,
		StrokeStyle: cv.defaultStrokeStyle,
		Opacity:     cv.defaultOpacity,
		geomVersion: nextElementGeomVersion(),
	}
	switch t {
	case ElementRect:
		cr := cv.defaultCornerRadius
		el.CornerRadius = &cr
	case ElementSticky:
		el.Tone = cv.defaultTone
		el.StrokeWidth = 1
	case ElementFrame:
		el.Title = "Frame"
		el.StrokeWidth = 1.5
		el.StrokeStyle = StrokeDashed
		el.FillColor = "transparent"
	}
	return el
}

// --- Style, Layer, Lock, Duplicate, Copy/Paste, Delete Mutations ---

func (cv *Canvas) nudgeSelected(dx, dy float64) {
	if len(cv.selected) == 0 || (dx == 0 && dy == 0) {
		return
	}
	moveIDs := make(map[string]bool, len(cv.selected))
	for id := range cv.selected {
		idx := cv.findElementIndex(id)
		if idx < 0 || cv.scene.Elements[idx].Locked {
			continue
		}
		moveIDs[id] = true
		if cv.scene.Elements[idx].Type == ElementFrame {
			for _, childID := range ElementsInsideFrame(cv.scene.Elements[idx], cv.scene.Elements) {
				if cIdx := cv.findElementIndex(childID); cIdx >= 0 && !cv.scene.Elements[cIdx].Locked {
					moveIDs[childID] = true
				}
			}
		}
	}
	if len(moveIDs) == 0 {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if !moveIDs[el.ID] {
			continue
		}
		el.X += dx
		el.Y += dy
		if el.Type == ElementArrow || el.Type == ElementLine {
			if el.StartBinding == nil || moveIDs[el.StartBinding.ElementID] {
				el.StartPoint.X += dx
				el.StartPoint.Y += dy
			}
			if el.EndBinding == nil || moveIDs[el.EndBinding.ElementID] {
				el.EndPoint.X += dx
				el.EndPoint.Y += dy
			}
			b := ComputeConnectorBounds(el.StartPoint, el.EndPoint)
			el.X, el.Y, el.Width, el.Height = b.X, b.Y, b.Width, b.Height
		}
	}
	SyncBoundConnectorsWithIndex(cv.scene.Elements, cv.cachedElementsPtrByID(), cv.cachedBoundConnectors(), moveIDs)
	cv.markDirty()
}

func (cv *Canvas) applyStrokeColor(token string) {
	cv.defaultStroke = token
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.StrokeColor != token {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked {
			cv.scene.Elements[i].StrokeColor = token
		}
	}
	cv.markDirty()
}

func (cv *Canvas) applyFillColor(token string) {
	cv.defaultFill = token
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.FillColor != token {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked {
			cv.scene.Elements[i].FillColor = token
		}
	}
	cv.markDirty()
}

func (cv *Canvas) applyStickyTone(tone StickyTone) {
	cv.defaultTone = normalizeStickyTone(tone)
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.Type == ElementSticky && el.Tone != cv.defaultTone {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked && cv.scene.Elements[i].Type == ElementSticky {
			cv.scene.Elements[i].Tone = cv.defaultTone
		}
	}
	cv.markDirty()
}

func (cv *Canvas) applyStrokeWidth(w float64) {
	cv.defaultStrokeWidth = clampFloat(w, 1, 16)
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.StrokeWidth != cv.defaultStrokeWidth {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked {
			cv.scene.Elements[i].StrokeWidth = cv.defaultStrokeWidth
			cv.scene.Elements[i].bumpGeomVersion()
		}
	}
	cv.markDirty()
}

func (cv *Canvas) applyStrokeStyle(style StrokeStyle) {
	cv.defaultStrokeStyle = style
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.StrokeStyle != style {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked {
			cv.scene.Elements[i].StrokeStyle = style
		}
	}
	cv.markDirty()
}

func (cv *Canvas) applyCornerRadius(radius float64) {
	r := math.Max(0, radius)
	cv.defaultCornerRadius = r
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.Type == ElementRect && (el.CornerRadius == nil || *el.CornerRadius != r) {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked && cv.scene.Elements[i].Type == ElementRect {
			v := r
			cv.scene.Elements[i].CornerRadius = &v
		}
	}
	cv.markDirty()
}

func (cv *Canvas) applyConnectorRouting(routing ConnectorRouting) {
	cv.defaultRouting = routing
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked &&
			(el.Type == ElementArrow || el.Type == ElementLine) &&
			el.Routing != routing {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked &&
			(cv.scene.Elements[i].Type == ElementArrow || cv.scene.Elements[i].Type == ElementLine) {
			cv.scene.Elements[i].Routing = routing
		}
	}
	cv.markDirty()
}

func (cv *Canvas) applyConnectorArrowheads(startHead, endHead ArrowheadType) {
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked &&
			(el.Type == ElementArrow || el.Type == ElementLine) &&
			(el.StartArrowhead != startHead || el.EndArrowhead != endHead) {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked &&
			(cv.scene.Elements[i].Type == ElementArrow || cv.scene.Elements[i].Type == ElementLine) {
			cv.scene.Elements[i].StartArrowhead = startHead
			cv.scene.Elements[i].EndArrowhead = endHead
		}
	}
	cv.markDirty()
}

func (cv *Canvas) applyOpacity(op float64) {
	cv.defaultOpacity = clampFloat(op, 0.05, 1)
	if len(cv.selected) == 0 {
		return
	}
	willChange := false
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.Opacity != cv.defaultOpacity {
			willChange = true
			break
		}
	}
	if !willChange {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] && !cv.scene.Elements[i].Locked {
			cv.scene.Elements[i].Opacity = cv.defaultOpacity
		}
	}
	cv.markDirty()
}

func (cv *Canvas) toggleLockSelected() {
	if len(cv.selected) == 0 {
		return
	}
	allLocked := true
	hasTarget := false
	for _, el := range cv.scene.Elements {
		if cv.selected[el.ID] {
			hasTarget = true
			if !el.Locked {
				allLocked = false
				break
			}
		}
	}
	if !hasTarget {
		return
	}
	nextLock := !allLocked
	// Dismiss any active inline edits on selected elements BEFORE iterating cv.scene.Elements,
	// since cancelInlineEdit removes newly created empty text elements and shortens the slice.
	if nextLock {
		if cv.editingCardTitleElID != "" && cv.selected[cv.editingCardTitleElID] {
			cv.clearNoteCardTitleEdit()
		}
		if cv.inlineEdit != nil && cv.selected[cv.inlineEdit.elementID] {
			cv.cancelInlineEdit()
		}
		willChange := false
		for _, el := range cv.scene.Elements {
			if cv.selected[el.ID] && el.Locked != nextLock {
				willChange = true
				break
			}
		}
		if !willChange {
			return
		}
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] {
			cv.scene.Elements[i].Locked = nextLock
		}
	}
	cv.markDirty()
}

func elementOrderEqual(a, b []Element) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}

func (cv *Canvas) bringSelectedToFront() {
	if len(cv.selected) == 0 {
		return
	}
	rest := make([]Element, 0, len(cv.scene.Elements))
	moved := make([]Element, 0, len(cv.selected))
	for _, el := range cv.scene.Elements {
		if cv.selected[el.ID] {
			moved = append(moved, el)
		} else {
			rest = append(rest, el)
		}
	}
	next := append(rest, moved...)
	if elementOrderEqual(cv.scene.Elements, next) {
		return
	}
	cv.pushHistory()
	cv.scene.Elements = next
	cv.markDirty()
}

func (cv *Canvas) sendSelectedToBack() {
	if len(cv.selected) == 0 {
		return
	}
	moved := make([]Element, 0, len(cv.selected))
	rest := make([]Element, 0, len(cv.scene.Elements))
	for _, el := range cv.scene.Elements {
		if cv.selected[el.ID] {
			moved = append(moved, el)
		} else {
			rest = append(rest, el)
		}
	}
	next := append(moved, rest...)
	if elementOrderEqual(cv.scene.Elements, next) {
		return
	}
	cv.pushHistory()
	cv.scene.Elements = next
	cv.markDirty()
}

func (cv *Canvas) duplicateSelected() {
	elems := cv.selectedElements()
	if len(elems) == 0 {
		return
	}
	cv.pushHistory()
	idMap := make(map[string]string, len(elems))
	clones := make([]Element, len(elems))
	for i, el := range elems {
		cp := CloneElement(el)
		cp.ID = NewElementID(string(el.Type))
		cp.Locked = false
		cp.bumpGeomVersion()
		idMap[el.ID] = cp.ID
		cp.X += 24
		cp.Y += 24
		if cp.Type == ElementArrow || cp.Type == ElementLine {
			cp.StartPoint.X += 24
			cp.StartPoint.Y += 24
			cp.EndPoint.X += 24
			cp.EndPoint.Y += 24
		}
		clones[i] = cp
	}
	newSel := make(map[string]bool, len(clones))
	for i := range clones {
		if clones[i].StartBinding != nil {
			if mapped, ok := idMap[clones[i].StartBinding.ElementID]; ok {
				clones[i].StartBinding.ElementID = mapped
			} else {
				clones[i].StartBinding = nil
			}
		}
		if clones[i].EndBinding != nil {
			if mapped, ok := idMap[clones[i].EndBinding.ElementID]; ok {
				clones[i].EndBinding.ElementID = mapped
			} else {
				clones[i].EndBinding = nil
			}
		}
		newSel[clones[i].ID] = true
	}
	cv.scene.Elements = append(cv.scene.Elements, clones...)
	cv.selected = newSel
	cv.markDirty()
}

func summarizeElementsPlainText(elems []Element) string {
	parts := make([]string, 0, len(elems))
	for _, el := range elems {
		var s string
		switch el.Type {
		case ElementFrame, ElementNoteCard:
			s = strings.TrimSpace(el.Title)
		case ElementArrow, ElementLine:
			s = strings.TrimSpace(el.Label)
		case ElementImage:
			s = strings.TrimSpace(el.Alt)
		default:
			s = strings.TrimSpace(el.Text)
		}
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}

func (cv *Canvas) copySelected() {
	cv.copySelectedWithContext(nil)
}

func (cv *Canvas) copySelectedWithContext(c *ui.Context) {
	elems := cv.selectedElements()
	if len(elems) == 0 {
		return
	}
	cv.clipboard = make([]Element, len(elems))
	for i, el := range elems {
		cv.clipboard[i] = CloneElement(el)
	}
	cv.pasteStep = 0
	cv.lastCopiedRaw = nil
	cv.hasCopiedClipText = false
	cv.clipboardUsesTransfer = false
	if c != nil {
		svc := c.Services()
		summary := summarizeElementsPlainText(elems)
		if raw, err := json.Marshal(cv.clipboard); err == nil {
			svc.WriteClipboardData(transfer.New(transfer.NewItem(
				transfer.Bytes(whiteboardClipboardFormat, raw),
				transfer.Bytes(transfer.Text, []byte(summary)),
			)))
			cv.lastCopiedRaw = raw
			if check, checkErr := svc.ReadClipboardData(whiteboardClipboardFormat).Read(whiteboardClipboardFormat); checkErr == nil && len(check) > 0 {
				cv.clipboardUsesTransfer = true
			}
		} else {
			svc.WriteClipboard(summary)
		}
		cv.lastCopiedClipText = svc.ReadClipboard()
		cv.hasCopiedClipText = true
	}
	msg := "Copied to clipboard"
	if len(elems) > 1 {
		msg = fmt.Sprintf("Copied %d items", len(elems))
	}
	cv.notifyToastInfo(msg)
}

func (cv *Canvas) canPasteFromContext(c *ui.Context) bool {
	if len(cv.clipboard) > 0 {
		return true
	}
	if c == nil {
		return false
	}
	svc := c.Services()
	for _, f := range svc.ClipboardFormats() {
		if f == whiteboardClipboardFormat {
			return true
		}
		if cv.deps.UploadBlob != nil && (f == transfer.PNG || f == clipboardJPEGFormat) {
			return true
		}
	}
	return strings.TrimSpace(svc.ReadClipboard()) != ""
}

func (cv *Canvas) pasteFromContext(c *ui.Context, worldTarget *Point) {
	if c != nil {
		svc := c.Services()
		if wbBytes, err := svc.ReadClipboardData(whiteboardClipboardFormat).Read(whiteboardClipboardFormat); err == nil && len(wbBytes) > 0 {
			var decoded []Element
			if json.Unmarshal(wbBytes, &decoded) == nil && len(decoded) > 0 {
				if string(wbBytes) != string(cv.lastCopiedRaw) {
					cv.clipboard = decoded
					cv.lastCopiedRaw = append([]byte(nil), wbBytes...)
					cv.pasteStep = 0
				}
				cv.pasteAt(worldTarget)
				return
			}
		}
		if cv.deps.UploadBlob != nil {
			imgData := svc.ReadClipboardData(transfer.PNG, clipboardJPEGFormat)
			if pngBytes, err := imgData.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
				cv.pasteImageBytes(pngBytes, "image/png", worldTarget)
				return
			}
			if jpgBytes, err := imgData.Read(clipboardJPEGFormat); err == nil && len(jpgBytes) > 0 {
				cv.pasteImageBytes(jpgBytes, "image/jpeg", worldTarget)
				return
			}
		}
		curText := svc.ReadClipboard()
		trimmed := strings.TrimSpace(curText)
		if trimmed != "" {
			externalUpdated := len(cv.clipboard) == 0 ||
				cv.clipboardUsesTransfer ||
				!cv.hasCopiedClipText ||
				curText != cv.lastCopiedClipText
			if externalUpdated {
				cv.pastePlainText(trimmed, worldTarget)
				return
			}
		}
	}
	cv.pasteAt(worldTarget)
}

func (cv *Canvas) pasteImageBytes(data []byte, mimeType string, worldTarget *Point) {
	if cv.deps.UploadBlob == nil || len(data) == 0 {
		return
	}
	filename := "pasted-image.png"
	if mimeType == "image/jpeg" {
		filename = "pasted-image.jpg"
	}
	up, err := cv.deps.UploadBlob(filename, mimeType, data)
	if err != nil || up == nil || up.SHA256 == "" {
		if err == nil {
			err = fmt.Errorf("upload returned an empty image reference")
		}
		cv.reportError("Failed to upload image", err)
		return
	}
	w, h := imageElementDimensions(up.Width, up.Height)
	pos := Point{X: 120, Y: 120}
	if worldTarget != nil {
		pos = *worldTarget
	} else if cv.canvasW > 0 && cv.canvasH > 0 {
		pos = ScreenToWorld(Point{X: float64(cv.canvasW) / 2, Y: float64(cv.canvasH) / 2}, cv.scene.Viewport)
	}
	cv.pushHistory()
	el := Element{
		ID:            NewElementID("img"),
		Type:          ElementImage,
		X:             SnapToGrid(pos.X-w/2, cv.gridSnap),
		Y:             SnapToGrid(pos.Y-h/2, cv.gridSnap),
		Width:         w,
		Height:        h,
		StrokeColor:   "ink",
		FillColor:     "transparent",
		StrokeWidth:   1,
		StrokeStyle:   StrokeSolid,
		Opacity:       1,
		SHA256:        up.SHA256,
		Alt:           filename,
		NaturalWidth:  up.Width,
		NaturalHeight: up.Height,
		geomVersion:   nextElementGeomVersion(),
	}
	cv.scene.Elements = append(cv.scene.Elements, el)
	cv.selected = map[string]bool{el.ID: true}
	cv.markDirty()
}

func (cv *Canvas) pasteAt(worldTarget *Point) {
	if len(cv.clipboard) == 0 {
		return
	}
	cv.pushHistory()
	var offsetX, offsetY float64
	if worldTarget != nil {
		offsetX, offsetY = 24.0, 24.0
		if b, ok := SceneBounds(cv.clipboard); ok {
			offsetX = worldTarget.X - (b.X + b.Width/2)
			offsetY = worldTarget.Y - (b.Y + b.Height/2)
		}
	} else {
		cv.pasteStep++
		step := ((cv.pasteStep - 1) % maxPasteOffsetSteps) + 1
		offsetX = float64(step) * 24.0
		offsetY = float64(step) * 24.0
		if cv.canvasW > 0 && cv.canvasH > 0 {
			if b, ok := SceneBounds(cv.clipboard); ok {
				visMin := ScreenToWorld(Point{X: 0, Y: 0}, cv.scene.Viewport)
				visMax := ScreenToWorld(Point{X: float64(cv.canvasW), Y: float64(cv.canvasH)}, cv.scene.Viewport)
				offscreen := b.X+b.Width < visMin.X || b.X > visMax.X || b.Y+b.Height < visMin.Y || b.Y > visMax.Y
				if offscreen {
					centerX := (visMin.X + visMax.X) * 0.5
					centerY := (visMin.Y + visMax.Y) * 0.5
					cascade := float64(step-1) * 24.0
					offsetX = centerX - (b.X + b.Width/2) + cascade
					offsetY = centerY - (b.Y + b.Height/2) + cascade
				}
			}
		}
	}
	idMap := make(map[string]string, len(cv.clipboard))
	clones := make([]Element, len(cv.clipboard))
	for i, el := range cv.clipboard {
		cp := CloneElement(el)
		cp.ID = NewElementID(string(el.Type))
		cp.Locked = false
		cp.bumpGeomVersion()
		idMap[el.ID] = cp.ID
		cp.X += offsetX
		cp.Y += offsetY
		if cp.Type == ElementArrow || cp.Type == ElementLine {
			cp.StartPoint.X += offsetX
			cp.StartPoint.Y += offsetY
			cp.EndPoint.X += offsetX
			cp.EndPoint.Y += offsetY
		}
		clones[i] = cp
	}
	newSel := make(map[string]bool, len(clones))
	for i := range clones {
		if clones[i].StartBinding != nil {
			if mapped, ok := idMap[clones[i].StartBinding.ElementID]; ok {
				clones[i].StartBinding.ElementID = mapped
			} else {
				clones[i].StartBinding = nil
			}
		}
		if clones[i].EndBinding != nil {
			if mapped, ok := idMap[clones[i].EndBinding.ElementID]; ok {
				clones[i].EndBinding.ElementID = mapped
			} else {
				clones[i].EndBinding = nil
			}
		}
		newSel[clones[i].ID] = true
	}
	cv.scene.Elements = append(cv.scene.Elements, clones...)
	cv.selected = newSel
	cv.markDirty()
}

func estimatePastedTextDimensions(text string, fontSize float64) (float64, float64) {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(normalized, "\n")
	maxLineW := 0.0
	for _, line := range rawLines {
		if w := MeasureApproxTextWidth(line, fontSize); w > maxLineW {
			maxLineW = w
		}
	}
	width := clampFloat(math.Ceil(maxLineW)+24, 160, 560)
	wrapped := wrapTextLines(normalized, math.Max(60, width-8), fontSize)
	lineCount := len(wrapped)
	if lineCount < len(rawLines) {
		lineCount = len(rawLines)
	}
	if lineCount < 1 {
		lineCount = 1
	}
	height := clampFloat(math.Ceil(float64(lineCount)*fontSize*1.4)+16, 42, 640)
	return width, height
}

func (cv *Canvas) pastePlainText(text string, worldTarget *Point) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	w, h := estimatePastedTextDimensions(trimmed, 16)
	pos := Point{X: 120, Y: 120}
	if worldTarget != nil {
		pos = *worldTarget
	} else if cv.canvasW > 0 && cv.canvasH > 0 {
		center := ScreenToWorld(Point{X: float64(cv.canvasW) / 2, Y: float64(cv.canvasH) / 2}, cv.scene.Viewport)
		pos = Point{X: center.X - w/2, Y: center.Y - h/2}
	}
	cv.pushHistory()
	el := Element{
		ID:          NewElementID("text"),
		Type:        ElementText,
		X:           SnapToGrid(pos.X, cv.gridSnap),
		Y:           SnapToGrid(pos.Y, cv.gridSnap),
		Width:       w,
		Height:      h,
		StrokeColor: cv.defaultStroke,
		FillColor:   "transparent",
		StrokeWidth: cv.defaultStrokeWidth,
		StrokeStyle: StrokeSolid,
		Opacity:     cv.defaultOpacity,
		Text:        trimmed,
		geomVersion: nextElementGeomVersion(),
	}
	cv.scene.Elements = append(cv.scene.Elements, el)
	cv.selected = map[string]bool{el.ID: true}
	cv.markDirty()
}

func (cv *Canvas) deleteSelected() {
	if len(cv.selected) == 0 {
		return
	}
	toDelete := make(map[string]bool, len(cv.selected))
	for _, el := range cv.scene.Elements {
		if cv.selected[el.ID] && !el.Locked {
			toDelete[el.ID] = true
		}
	}
	if len(toDelete) == 0 {
		return
	}
	cv.pushHistory()
	kept := make([]Element, 0, len(cv.scene.Elements))
	for _, el := range cv.scene.Elements {
		if toDelete[el.ID] {
			continue
		}
		if el.StartBinding != nil && toDelete[el.StartBinding.ElementID] {
			el.StartBinding = nil
		}
		if el.EndBinding != nil && toDelete[el.EndBinding.ElementID] {
			el.EndBinding = nil
		}
		kept = append(kept, el)
	}
	cv.scene.Elements = kept
	for id := range toDelete {
		delete(cv.selected, id)
	}
	if toDelete[cv.editingCardTitleElID] {
		cv.clearNoteCardTitleEdit()
	}
	cv.markDirty()
	msg := "Deleted item"
	if len(toDelete) > 1 {
		msg = fmt.Sprintf("Deleted %d items", len(toDelete))
	}
	cv.notifyToastUndo(msg, "Undo", func() {
		cv.Undo()
		cv.invalidate()
	})
}

func (cv *Canvas) selectAll() {
	next := make(map[string]bool, len(cv.scene.Elements))
	for _, el := range cv.scene.Elements {
		next[el.ID] = true
	}
	cv.selected = next
}

// --- Image File Drop & Native File Dialog Upload ---

var openImageDialog = mygo.Dialog.Open

func (cv *Canvas) triggerImageInsert() {
	if cv.deps.UploadBlob == nil {
		return
	}
	uploadFn := cv.deps.UploadBlob
	invalidateFn := cv.deps.Invalidate
	dialogFn := openImageDialog
	cv.mu.Lock()
	targetWBID := cv.wbID
	cv.mu.Unlock()
	center := Point{X: 120, Y: 120}
	if cv.canvasW > 0 && cv.canvasH > 0 {
		center = ScreenToWorld(Point{X: float64(cv.canvasW) / 2, Y: float64(cv.canvasH) / 2}, cv.scene.Viewport)
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				cv.reportError("Failed to select image", fmt.Errorf("%v", r))
			}
		}()
		paths, err := dialogFn(mygo.OpenDialogOptions{
			Title:    "Insert image",
			Multiple: true,
			Filters: []mygo.FileFilter{{
				Name:       "Images",
				MIMETypes:  []string{"image/*"},
				Extensions: []string{"png", "jpg", "jpeg", "gif", "webp", "bmp", "svg"},
			}},
		})
		if err != nil {
			cv.reportError("Failed to select image", err)
			return
		}
		if len(paths) == 0 {
			return
		}
		cv.mu.Lock()
		stillActive := cv.wbID == targetWBID
		cv.mu.Unlock()
		if !stillActive {
			return
		}
		var created []pendingUpload
		for i, p := range paths {
			name := filepath.Base(p)
			data, readErr := os.ReadFile(p)
			if readErr != nil {
				cv.reportError("Failed to read image", fmt.Errorf("%s: %w", name, readErr))
				continue
			}
			if len(data) == 0 {
				cv.reportError("Failed to read image", fmt.Errorf("%s is empty", name))
				continue
			}
			mimeType := http.DetectContentType(data)
			if !strings.HasPrefix(mimeType, "image/") && !strings.EqualFold(filepath.Ext(p), ".svg") {
				cv.reportError("Unsupported image format", fmt.Errorf("%s is not a supported image", name))
				continue
			}
			if strings.EqualFold(filepath.Ext(p), ".svg") {
				mimeType = "image/svg+xml"
			}
			up, upErr := uploadFn(name, mimeType, data)
			if upErr != nil || up == nil || up.SHA256 == "" {
				if upErr == nil {
					upErr = fmt.Errorf("upload returned an empty image reference for %s", name)
				}
				cv.reportError("Failed to upload image", upErr)
				continue
			}
			w, h := imageElementDimensions(up.Width, up.Height)
			el := Element{
				ID:            NewElementID("img"),
				Type:          ElementImage,
				X:             center.X - w/2 + float64(i)*28,
				Y:             center.Y - h/2 + float64(i)*28,
				Width:         w,
				Height:        h,
				StrokeColor:   "ink",
				FillColor:     "transparent",
				StrokeWidth:   1,
				StrokeStyle:   StrokeSolid,
				Opacity:       1,
				SHA256:        up.SHA256,
				Alt:           name,
				NaturalWidth:  up.Width,
				NaturalHeight: up.Height,
				geomVersion:   nextElementGeomVersion(),
			}
			created = append(created, pendingUpload{wbID: targetWBID, el: el})
		}
		if len(created) > 0 {
			cv.mu.Lock()
			enqueued := cv.wbID == targetWBID
			if enqueued {
				cv.pendingUploads = append(cv.pendingUploads, created...)
			}
			cv.mu.Unlock()
			if enqueued && invalidateFn != nil {
				invalidateFn()
			}
		}
	}()
}

func (cv *Canvas) handleDroppedFiles(paths []string, localPt Point) {
	if cv.deps.UploadBlob == nil || len(paths) == 0 {
		return
	}
	worldPt := ScreenToWorld(localPt, cv.scene.Viewport)
	var added []Element
	for i, path := range paths {
		name := filepath.Base(path)
		data, err := os.ReadFile(path)
		if err != nil {
			cv.reportError("Failed to read dropped image", fmt.Errorf("%s: %w", name, err))
			continue
		}
		if len(data) == 0 {
			cv.reportError("Failed to read dropped image", fmt.Errorf("%s is empty", name))
			continue
		}
		mimeType := http.DetectContentType(data)
		if !strings.HasPrefix(mimeType, "image/") && !strings.EqualFold(filepath.Ext(path), ".svg") {
			cv.reportError("Unsupported image format", fmt.Errorf("%s is not a supported image", name))
			continue
		}
		if strings.EqualFold(filepath.Ext(path), ".svg") {
			mimeType = "image/svg+xml"
		}
		up, err := cv.deps.UploadBlob(name, mimeType, data)
		if err != nil || up == nil || up.SHA256 == "" {
			if err == nil {
				err = fmt.Errorf("upload returned an empty image reference for %s", name)
			}
			cv.reportError("Failed to upload image", err)
			continue
		}
		w, h := imageElementDimensions(up.Width, up.Height)
		el := Element{
			ID:            NewElementID("img"),
			Type:          ElementImage,
			X:             SnapToGrid(worldPt.X-w/2+float64(i)*24, cv.gridSnap),
			Y:             SnapToGrid(worldPt.Y-h/2+float64(i)*24, cv.gridSnap),
			Width:         w,
			Height:        h,
			StrokeColor:   "ink",
			FillColor:     "transparent",
			StrokeWidth:   1,
			StrokeStyle:   StrokeSolid,
			Opacity:       1,
			SHA256:        up.SHA256,
			Alt:           name,
			NaturalWidth:  up.Width,
			NaturalHeight: up.Height,
			geomVersion:   nextElementGeomVersion(),
		}
		added = append(added, el)
	}
	if len(added) > 0 {
		cv.pushHistory()
		newSel := make(map[string]bool, len(added))
		for _, el := range added {
			cv.scene.Elements = append(cv.scene.Elements, el)
			newSel[el.ID] = true
		}
		cv.selected = newSel
		cv.markDirty()
	}
}

func (cv *Canvas) drainPendingUploads() {
	cv.mu.Lock()
	if len(cv.pendingUploads) == 0 || cv.loadErr != "" {
		cv.mu.Unlock()
		return
	}
	curWBID := cv.wbID
	var pending []Element
	for _, item := range cv.pendingUploads {
		if item.wbID == curWBID {
			pending = append(pending, item.el)
		}
	}
	cv.pendingUploads = nil
	cv.mu.Unlock()

	if len(pending) == 0 {
		return
	}

	cv.pushHistory()
	newSel := make(map[string]bool, len(pending))
	for _, el := range pending {
		cv.scene.Elements = append(cv.scene.Elements, el)
		newSel[el.ID] = true
	}
	cv.selected = newSel
	cv.markDirty()
}

func imageElementDimensions(nw, nh *int) (float64, float64) {
	const maxSide = 420.0
	if nw == nil || nh == nil || *nw <= 0 || *nh <= 0 {
		return 320, 220
	}
	w, h := float64(*nw), float64(*nh)
	scale := math.Min(1, maxSide/math.Max(w, h))
	return math.Max(80, math.Round(w*scale)), math.Max(60, math.Round(h*scale))
}

// --- GPU Painting Pipeline (shared by live canvas, embedded preview, and 2× PNG export!) ---

type dotGridTileKey struct {
	col      ui.Color
	scaleInt int
}

type dotGridTileEntry struct {
	key dotGridTileKey
	bmp *ui.Bitmap
}

const (
	dotGridTileDots       = 4
	dotGridNormSpacing    = 32.0
	dotGridNormRadius     = 1.8
	maxDotGridTileEntries = 16
)

var (
	dotGridTileMu    sync.Mutex
	dotGridTileLRU   = list.New()
	dotGridTileCache = make(map[dotGridTileKey]*list.Element, maxDotGridTileEntries)
)

// getDotGridTile returns a small canonical 4x4-cell dot texture rasterized at dotGridNormSpacing
// and integer DPI scale (256x256px = 256 KiB at 2x Retina), keyed strictly by (col, scaleInt)
// in a bounded 16-entry LRU cache so pinch/wheel zooming triggers zero CPU rasterization.
func getDotGridTile(col ui.Color, scale float32) *ui.Bitmap {
	if scale < 1 {
		scale = 1
	} else if scale > 2 {
		scale = 2
	}
	scaleInt := max(1, int(math.Round(float64(scale))))

	key := dotGridTileKey{
		col:      col,
		scaleInt: scaleInt,
	}
	dotGridTileMu.Lock()
	if elem, ok := dotGridTileCache[key]; ok {
		dotGridTileLRU.MoveToFront(elem)
		bmp := elem.Value.(*dotGridTileEntry).bmp
		dotGridTileMu.Unlock()
		return bmp
	}
	dotGridTileMu.Unlock()

	stepPx := dotGridNormSpacing * float64(scaleInt)
	pxW := max(1, int(math.Round(stepPx*dotGridTileDots)))
	pxH := pxW
	img := image.NewNRGBA(image.Rect(0, 0, pxW, pxH))

	rPx := dotGridNormRadius * float64(scaleInt)
	aa := 0.75
	for gy := 0; gy < dotGridTileDots; gy++ {
		cy := (float64(gy) + 0.5) * stepPx
		y0 := max(0, int(math.Floor(cy-rPx-1)))
		y1 := min(pxH-1, int(math.Ceil(cy+rPx+1)))
		for gx := 0; gx < dotGridTileDots; gx++ {
			cx := (float64(gx) + 0.5) * stepPx
			x0 := max(0, int(math.Floor(cx-rPx-1)))
			x1 := min(pxW-1, int(math.Ceil(cx+rPx+1)))
			for py := y0; py <= y1; py++ {
				dy := (float64(py) + 0.5) - cy
				for px := x0; px <= x1; px++ {
					dx := (float64(px) + 0.5) - cx
					dist := math.Hypot(dx, dy)
					cov := clampFloat((rPx+aa*0.5-dist)/aa, 0, 1)
					if cov <= 0 {
						continue
					}
					a := uint8(math.Round(float64(col.A) * cov))
					if a == 0 {
						continue
					}
					img.SetNRGBA(px, py, color.NRGBA{R: col.R, G: col.G, B: col.B, A: a})
				}
			}
		}
	}

	bmp := ui.NewBitmap(img)
	dotGridTileMu.Lock()
	defer dotGridTileMu.Unlock()
	if existing, ok := dotGridTileCache[key]; ok {
		dotGridTileLRU.MoveToFront(existing)
		return existing.Value.(*dotGridTileEntry).bmp
	}
	elem := dotGridTileLRU.PushFront(&dotGridTileEntry{key: key, bmp: bmp})
	dotGridTileCache[key] = elem
	for dotGridTileLRU.Len() > maxDotGridTileEntries {
		oldest := dotGridTileLRU.Back()
		if oldest == nil {
			break
		}
		dotGridTileLRU.Remove(oldest)
		delete(dotGridTileCache, oldest.Value.(*dotGridTileEntry).key)
	}
	return bmp
}

func drawDotGrid(p *ui.Painter, r ui.Rect, vp Viewport, pal BoardPalette) {
	if r.W <= 0 || r.H <= 0 || pal.CanvasDot.A == 0 {
		return
	}
	z := ClampZoom(vp.Zoom)
	spacing := GridSize * z
	for spacing < 16 {
		spacing *= 2
	}
	for spacing >= 32 {
		spacing /= 2
	}

	bmp := getDotGridTile(pal.CanvasDot, p.Scale())
	tileSize := float32(spacing * dotGridTileDots)
	if bmp == nil || tileSize <= 0 {
		return
	}

	ox := math.Mod(vp.X, spacing)
	if ox < 0 {
		ox += spacing
	}
	oy := math.Mod(vp.Y, spacing)
	if oy < 0 {
		oy += spacing
	}

	startX := r.X + float32(ox-spacing*0.5)
	startY := r.Y + float32(oy-spacing*0.5)
	endX := r.X + r.W
	endY := r.Y + r.H

	p.Clip(r, 0, func() {
		for y := startY; y < endY; y += tileSize {
			for x := startX; x < endX; x += tileSize {
				p.Image(bmp, ui.Rect{X: x, Y: y, W: tileSize, H: tileSize}, ui.Contain)
			}
		}
	})
}

const (
	maxPenPathCacheEntries  = 1024
	maxPenPathCacheVertices = 250_000
	maxTextCacheEntries     = 1024
	maxCachedTextBytes      = 4096
)

// evictOldestHalf trims m down to maxEntries/2 by tick timestamp without
// clearing active current-frame entries abruptly or allocating.
func evictOldestHalf[K comparable, V any](m map[K]V, maxEntries int, getTick func(V) uint64) {
	if len(m) < maxEntries {
		return
	}
	var minT, maxT uint64
	first := true
	for _, v := range m {
		t := getTick(v)
		if first {
			minT, maxT = t, t
			first = false
			continue
		}
		if t < minT {
			minT = t
		}
		if t > maxT {
			maxT = t
		}
	}
	target := maxEntries / 2
	if maxT > minT {
		cutoff := minT + (maxT-minT)/2
		for k, v := range m {
			if getTick(v) <= cutoff {
				delete(m, k)
				if len(m) <= target {
					return
				}
			}
		}
	}
	for k, v := range m {
		if getTick(v) < maxT {
			delete(m, k)
			if len(m) <= target {
				return
			}
		}
	}
	for k := range m {
		delete(m, k)
		if len(m) <= target {
			return
		}
	}
}

type penFastEntry struct {
	id           string
	sceneVersion uint64
	geomVersion  uint64
	count        int
	strokeW100   int
	first        PenPoint
	last         PenPoint
	hash         uint64
	vertices     int
	path         *ui.Path
	prev         *penFastEntry
	next         *penFastEntry
}

type canvasPenPathCache struct {
	entries       map[string]*penFastEntry
	head          *penFastEntry
	tail          *penFastEntry
	totalVertices int
	tick          uint64
	sceneVersion  uint64
}

func (c *canvasPenPathCache) reset() {
	if c == nil {
		return
	}
	if len(c.entries) > 0 {
		clear(c.entries)
	}
	c.head = nil
	c.tail = nil
	c.totalVertices = 0
}

func (c *canvasPenPathCache) nextFrame() {
	if c != nil {
		c.tick++
	}
}

func (c *canvasPenPathCache) moveToFront(e *penFastEntry) {
	if c.head == e {
		return
	}
	if e.prev != nil {
		e.prev.next = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	}
	if c.tail == e {
		c.tail = e.prev
	}
	e.prev = nil
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	} else {
		c.tail = e
	}
	c.head = e
}

func (c *canvasPenPathCache) pushFront(e *penFastEntry) {
	e.prev = nil
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	} else {
		c.tail = e
	}
	c.head = e
}

func (c *canvasPenPathCache) evictIfNeeded() {
	for len(c.entries) > maxPenPathCacheEntries || (c.totalVertices > maxPenPathCacheVertices && len(c.entries) > 1) {
		oldest := c.tail
		if oldest == nil {
			break
		}
		c.tail = oldest.prev
		if c.tail != nil {
			c.tail.next = nil
		} else {
			c.head = nil
		}
		oldest.prev = nil
		oldest.next = nil
		delete(c.entries, oldest.id)
		c.totalVertices -= oldest.vertices
	}
	if c.totalVertices < 0 {
		c.totalVertices = 0
	}
}

type penPathCacheKey struct {
	id         string
	count      int
	strokeW100 int
	hash       uint64
}

type penPathCacheEntry struct {
	key      penPathCacheKey
	path     *ui.Path
	vertices int
	prev     *penPathCacheEntry
	next     *penPathCacheEntry
}

var (
	penPathCacheMu       sync.Mutex
	penPathCache         = make(map[penPathCacheKey]*penPathCacheEntry, 128)
	penPathCacheHead     *penPathCacheEntry
	penPathCacheTail     *penPathCacheEntry
	penPathCacheVertices int
)

func moveGlobalPenToFrontLocked(e *penPathCacheEntry) {
	if penPathCacheHead == e {
		return
	}
	if e.prev != nil {
		e.prev.next = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	}
	if penPathCacheTail == e {
		penPathCacheTail = e.prev
	}
	e.prev = nil
	e.next = penPathCacheHead
	if penPathCacheHead != nil {
		penPathCacheHead.prev = e
	} else {
		penPathCacheTail = e
	}
	penPathCacheHead = e
}

func pushGlobalPenFrontLocked(e *penPathCacheEntry) {
	e.prev = nil
	e.next = penPathCacheHead
	if penPathCacheHead != nil {
		penPathCacheHead.prev = e
	} else {
		penPathCacheTail = e
	}
	penPathCacheHead = e
}

func evictGlobalPenIfNeededLocked() {
	for len(penPathCache) > maxPenPathCacheEntries || (penPathCacheVertices > maxPenPathCacheVertices && len(penPathCache) > 1) {
		oldest := penPathCacheTail
		if oldest == nil {
			break
		}
		penPathCacheTail = oldest.prev
		if penPathCacheTail != nil {
			penPathCacheTail.next = nil
		} else {
			penPathCacheHead = nil
		}
		oldest.prev = nil
		oldest.next = nil
		delete(penPathCache, oldest.key)
		penPathCacheVertices -= oldest.vertices
	}
	if penPathCacheVertices < 0 {
		penPathCacheVertices = 0
	}
}

func hashPenPoints(pts []PenPoint) uint64 {
	var h uint64 = 14695981039346656037
	const prime uint64 = 1099511628211
	for _, pt := range pts {
		h ^= math.Float64bits(pt.X)
		h *= prime
		h ^= math.Float64bits(pt.Y)
		h *= prime
		if pt.HasPressure {
			h ^= 1
			h *= prime
			h ^= math.Float64bits(pt.Pressure)
			h *= prime
		} else {
			h *= prime
		}
	}
	return h
}

func cachedElementPenPath(el Element) *ui.Path {
	if len(el.Points) == 0 {
		return nil
	}
	sw100 := int(math.Round(el.StrokeWidth * 100))
	path, _ := cachedElementPenPathWithHash(el, sw100, hashPenPoints(el.Points))
	return path
}

func cachedElementPenPathWithHash(el Element, sw100 int, hash uint64) (*ui.Path, int) {
	key := penPathCacheKey{
		id:         el.ID,
		count:      len(el.Points),
		strokeW100: sw100,
		hash:       hash,
	}
	penPathCacheMu.Lock()
	if ent, ok := penPathCache[key]; ok {
		moveGlobalPenToFrontLocked(ent)
		path, verts := ent.path, ent.vertices
		penPathCacheMu.Unlock()
		return path, verts
	}
	penPathCacheMu.Unlock()

	outline := GetElementPenOutline(el)
	var path *ui.Path
	if len(outline) >= 3 {
		path = BuildPenPath(outline, 0, 0)
	}
	verts := len(outline)
	if verts == 0 {
		verts = len(el.Points)
	}
	ent := &penPathCacheEntry{key: key, path: path, vertices: verts}
	penPathCacheMu.Lock()
	if existing, ok := penPathCache[key]; ok {
		moveGlobalPenToFrontLocked(existing)
		p, v := existing.path, existing.vertices
		penPathCacheMu.Unlock()
		return p, v
	}
	penPathCache[key] = ent
	pushGlobalPenFrontLocked(ent)
	penPathCacheVertices += verts
	evictGlobalPenIfNeededLocked()
	penPathCacheMu.Unlock()
	return path, verts
}

func cachedElementPenPathForCanvas(cache *canvasPenPathCache, el *Element) *ui.Path {
	pts := el.Points
	n := len(pts)
	if n == 0 {
		return nil
	}
	if cache == nil || el.ID == "" {
		return cachedElementPenPath(*el)
	}
	sw100 := int(math.Round(el.StrokeWidth * 100))
	sceneVer := cache.sceneVersion
	geomVer := el.geomVersion
	first, last := pts[0], pts[n-1]

	if ent := cache.entries[el.ID]; ent != nil {
		// Per-element geomVersion fast path: skips hashing unrelated pen strokes even when
		// dragging/editing other elements bumps cv.sceneVersion.
		if geomVer != 0 && ent.geomVersion == geomVer && ent.count == n && ent.strokeW100 == sw100 && ent.first == first && ent.last == last {
			cache.moveToFront(ent)
			return ent.path
		}
		// Unstamped external Element fallback: steady sceneVersion still hits in O(1) with 0 allocs.
		if geomVer == 0 && sceneVer != 0 && ent.sceneVersion == sceneVer && ent.count == n && ent.strokeW100 == sw100 {
			cache.moveToFront(ent)
			return ent.path
		}
		h := hashPenPoints(pts)
		if ent.count == n && ent.strokeW100 == sw100 && ent.hash == h {
			ent.sceneVersion = sceneVer
			ent.geomVersion = geomVer
			ent.first = first
			ent.last = last
			cache.moveToFront(ent)
			return ent.path
		}
		path, verts := cachedElementPenPathWithHash(*el, sw100, h)
		cache.totalVertices += verts - ent.vertices
		ent.sceneVersion = sceneVer
		ent.geomVersion = geomVer
		ent.count = n
		ent.strokeW100 = sw100
		ent.first = first
		ent.last = last
		ent.hash = h
		ent.vertices = verts
		ent.path = path
		cache.moveToFront(ent)
		cache.evictIfNeeded()
		return path
	}

	h := hashPenPoints(pts)
	path, verts := cachedElementPenPathWithHash(*el, sw100, h)
	if cache.entries == nil {
		cache.entries = make(map[string]*penFastEntry, 64)
	}
	ent := &penFastEntry{
		id:           el.ID,
		sceneVersion: sceneVer,
		geomVersion:  geomVer,
		count:        n,
		strokeW100:   sw100,
		first:        first,
		last:         last,
		hash:         h,
		vertices:     verts,
		path:         path,
	}
	cache.entries[el.ID] = ent
	cache.pushFront(ent)
	cache.totalVertices += verts
	cache.evictIfNeeded()
	return path
}

func quantizeImageMaxSide(raw float64) int {
	side := int(math.Ceil(raw))
	switch {
	case side <= 256:
		return 256
	case side <= 512:
		return 512
	case side <= 1024:
		return 1024
	default:
		return 2048
	}
}

func elementIntersectsVisibleWorld(el *Element, byID map[string]*Element, visMinX, visMinY, visMaxX, visMaxY float64) bool {
	if el.Type == ElementArrow || el.Type == ElementLine {
		start, end := resolveConnectorEndpointsPtr(el, byID)
		minX := math.Min(start.X, end.X)
		minY := math.Min(start.Y, end.Y)
		maxX := math.Max(start.X, end.X)
		maxY := math.Max(start.Y, end.Y)
		pad := 48.0
		if el.Routing == RoutingCurved {
			ctrl := ConnectorControlPoint(start, end, el.Routing)
			minX = math.Min(minX, ctrl.X)
			minY = math.Min(minY, ctrl.Y)
			maxX = math.Max(maxX, ctrl.X)
			maxY = math.Max(maxY, ctrl.Y)
			pad = math.Max(48.0, math.Hypot(end.X-start.X, end.Y-start.Y)*0.35)
		}
		return maxX+pad >= visMinX && minX-pad <= visMaxX && maxY+pad >= visMinY && minY-pad <= visMaxY
	}
	padTop := 0.0
	if el.Type == ElementFrame {
		padTop = 28.0
	}
	w := el.Width
	h := el.Height
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return el.X+w >= visMinX && el.X <= visMaxX && el.Y+h >= visMinY && el.Y-padTop <= visMaxY
}

func drawSceneContents(
	p *ui.Painter,
	r ui.Rect,
	scene Scene,
	vp Viewport,
	pal BoardPalette,
	deps contracts.WhiteboardDeps,
	notesByID map[string]noteops.NoteSummary,
	selected map[string]bool,
	drag *activeDrag,
	guides []AlignmentGuide,
	interactive bool,
) {
	needByID := interactive && len(selected) > 0
	hasFrames := false
	for i := range scene.Elements {
		t := scene.Elements[i].Type
		if t == ElementFrame {
			hasFrames = true
		} else if t == ElementArrow || t == ElementLine {
			needByID = true
		}
		if hasFrames && needByID {
			break
		}
	}
	var byID map[string]*Element
	if needByID {
		byID = indexElementsPtr(scene.Elements)
	}
	drawSceneContentsCached(p, r, scene, vp, pal, deps, notesByID, byID, nil, hasFrames, nil, selected, drag, guides, interactive)
}

func drawSceneContentsCached(
	p *ui.Painter,
	r ui.Rect,
	scene Scene,
	vp Viewport,
	pal BoardPalette,
	deps contracts.WhiteboardDeps,
	notesByID map[string]noteops.NoteSummary,
	byID map[string]*Element,
	grid *spatialGrid,
	hasFrames bool,
	penCache *canvasPenPathCache,
	selected map[string]bool,
	drag *activeDrag,
	guides []AlignmentGuide,
	interactive bool,
) {
	z := ClampZoom(vp.Zoom)
	cam := ui.Scaling(float32(z), float32(z)).Then(ui.Translation(r.X+float32(vp.X), r.Y+float32(vp.Y)))
	penCache.nextFrame()

	cull := r.W > 0 && r.H > 0
	margin := math.Max(64.0/z, 32.0)
	visMinX := -vp.X/z - margin
	visMinY := -vp.Y/z - margin
	visMaxX := (float64(r.W)-vp.X)/z + margin
	visMaxY := (float64(r.H)-vp.Y)/z + margin

	var candidates []int
	useSpatial := cull && grid != nil
	if useSpatial {
		worldRect := RectBounds{
			X:      visMinX,
			Y:      visMinY,
			Width:  visMaxX - visMinX,
			Height: visMaxY - visMinY,
		}
		candidates = grid.querySorted(worldRect, grid.scratch)
		grid.scratch = candidates
	}

	p.Transform(cam, 0, 0, func() {
		if useSpatial {
			// 1. Frames behind everything in ascending painter's order
			if hasFrames {
				for _, idx := range candidates {
					el := &scene.Elements[idx]
					if el.Type == ElementFrame && elementIntersectsVisibleWorld(el, byID, visMinX, visMinY, visMaxX, visMaxY) {
						drawElementGPU(p, el, pal, deps, notesByID, byID, penCache, selected[el.ID], interactive)
					}
				}
			}
			// 2. All non-frame elements in ascending painter's order
			for _, idx := range candidates {
				el := &scene.Elements[idx]
				if el.Type != ElementFrame && elementIntersectsVisibleWorld(el, byID, visMinX, visMinY, visMaxX, visMaxY) {
					drawElementGPU(p, el, pal, deps, notesByID, byID, penCache, selected[el.ID], interactive)
				}
			}
		} else {
			// 1. Frames behind everything
			if hasFrames {
				for i := range scene.Elements {
					el := &scene.Elements[i]
					if el.Type == ElementFrame {
						if cull && !elementIntersectsVisibleWorld(el, byID, visMinX, visMinY, visMaxX, visMaxY) {
							continue
						}
						drawElementGPU(p, el, pal, deps, notesByID, byID, penCache, selected[el.ID], interactive)
					}
				}
			}
			// 2. All non-frame elements in painter's order
			for i := range scene.Elements {
				el := &scene.Elements[i]
				if el.Type != ElementFrame {
					if cull && !elementIntersectsVisibleWorld(el, byID, visMinX, visMinY, visMaxX, visMaxY) {
						continue
					}
					drawElementGPU(p, el, pal, deps, notesByID, byID, penCache, selected[el.ID], interactive)
				}
			}
		}
		// 3. Active in-progress creation / eraser drafts
		if drag != nil {
			drawActiveDraftGPU(p, drag, pal, z)
		}
		// 4. Alignment guides
		if len(guides) > 0 {
			gw := float32(1.0 / z)
			for _, g := range guides {
				if g.Vertical {
					p.Line(float32(g.Pos), float32(g.Start), float32(g.Pos), float32(g.End), gw, pal.Primary)
				} else {
					p.Line(float32(g.Start), float32(g.Pos), float32(g.End), float32(g.Pos), gw, pal.Primary)
				}
			}
		}
		// 5. Selection outlines & 8-way resize handles
		if interactive && len(selected) > 0 {
			drawSelectionOverlayGPU(p, scene.Elements, selected, byID, pal, z)
		}
		// 6. Marquee selection box
		if drag != nil && drag.mode == dragMarquee {
			mb := normalizeRectBounds(RectBounds{
				X:      drag.startWorld.X,
				Y:      drag.startWorld.Y,
				Width:  drag.curWorld.X - drag.startWorld.X,
				Height: drag.curWorld.Y - drag.startWorld.Y,
			})
			mr := ui.Rect{X: float32(mb.X), Y: float32(mb.Y), W: float32(mb.Width), H: float32(mb.Height)}
			p.Fill(mr, pal.Selection, 2)
			p.Stroke(mr, pal.Primary, 2, float32(1.0/z))
		}
	})
}

func drawElementGPU(
	p *ui.Painter,
	el *Element,
	pal BoardPalette,
	deps contracts.WhiteboardDeps,
	notesByID map[string]noteops.NoteSummary,
	byID map[string]*Element,
	penCache *canvasPenPathCache,
	selected bool,
	interactive bool,
) {
	op := clampFloat(el.Opacity, 0.05, 1)
	strokeCol := ApplyOpacity(ResolveStrokeColor(pal, el.StrokeColor), op)
	baseFill := ResolveFillColor(pal, el.FillColor)
	fillCol := ApplyOpacity(baseFill, op)
	shapeTextCol := ApplyOpacity(pal.ResolveShapeTextColor(el.FillColor, baseFill), op)
	standaloneTextCol := ApplyOpacity(pal.ResolveTextColor(el.StrokeColor), op)
	sw := float32(math.Max(0.5, el.StrokeWidth))
	rect := ui.Rect{X: float32(el.X), Y: float32(el.Y), W: float32(el.Width), H: float32(el.Height)}

	switch el.Type {
	case ElementFrame:
		frameBg := design.Alpha(pal.CardBg, 0.48)
		if fillCol.A > 0 {
			frameBg = fillCol
		}
		p.Fill(rect, ApplyOpacity(frameBg, op), 12)
		borderCol := pal.BorderStrong
		if selected {
			borderCol = pal.Primary
		}
		p.StrokeDashed(rect, ApplyOpacity(borderCol, op), 12, 1.25)
		title := strings.TrimSpace(el.Title)
		if title == "" {
			title = "Frame"
		}
		p.Text(rect.X+6, rect.Y-20, title, 12, ApplyOpacity(pal.TextMuted, op))

	case ElementRect:
		cr := float32(12)
		if el.CornerRadius != nil {
			cr = float32(math.Max(0, *el.CornerRadius))
		}
		if fillCol.A > 0 {
			p.Fill(rect, fillCol, cr)
		}
		if el.StrokeStyle == StrokeDashed {
			p.StrokeDashed(rect, strokeCol, cr, sw)
		} else {
			p.Stroke(rect, strokeCol, cr, sw)
		}
		if strings.TrimSpace(el.Text) != "" {
			drawCenteredTextGPU(p, el.Text, rect, elementFontSize(*el, 14), shapeTextCol)
		}

	case ElementEllipse:
		path := buildEllipsePath(el.X, el.Y, el.Width, el.Height)
		if fillCol.A > 0 {
			p.FillPath(path, fillCol)
		}
		if el.StrokeStyle == StrokeDashed {
			path.Dash(0, 8, 6)
		}
		p.StrokePath(path, sw, strokeCol)
		if strings.TrimSpace(el.Text) != "" {
			inner := ui.Rect{
				X: rect.X + rect.W*0.14,
				Y: rect.Y + rect.H*0.14,
				W: rect.W * 0.72,
				H: rect.H * 0.72,
			}
			drawCenteredTextGPU(p, el.Text, inner, elementFontSize(*el, 14), shapeTextCol)
		}

	case ElementDiamond:
		path := buildDiamondPath(el.X, el.Y, el.Width, el.Height)
		if fillCol.A > 0 {
			p.FillPath(path, fillCol)
		}
		if el.StrokeStyle == StrokeDashed {
			path.Dash(0, 8, 6)
		}
		p.StrokePath(path, sw, strokeCol)
		if strings.TrimSpace(el.Text) != "" {
			inner := ui.Rect{
				X: rect.X + rect.W*0.2,
				Y: rect.Y + rect.H*0.2,
				W: rect.W * 0.6,
				H: rect.H * 0.6,
			}
			drawCenteredTextGPU(p, el.Text, inner, elementFontSize(*el, 14), shapeTextCol)
		}

	case ElementSticky:
		tc := pal.StickyTone(string(el.Tone))
		sh := ui.RGBA(15, 23, 42, 0.09)
		if pal.Dark {
			sh = ui.RGBA(0, 0, 0, 0.36)
		}
		p.Shadow(rect, 10, 0, 4, 12, 0, ApplyOpacity(sh, op))
		p.Fill(rect, ApplyOpacity(tc.Bg, op), 10)
		p.Stroke(rect, ApplyOpacity(tc.Border, op), 10, 1)
		if strings.TrimSpace(el.Text) != "" {
			drawTopLeftTextGPU(p, el.Text, ui.Rect{
				X: rect.X + 14,
				Y: rect.Y + 14,
				W: max(20, rect.W-28),
				H: max(20, rect.H-28),
			}, elementFontSize(*el, 14), ApplyOpacity(tc.Text, op))
		}

	case ElementText:
		if strings.TrimSpace(el.Text) != "" {
			drawTopLeftTextGPU(p, el.Text, rect, elementFontSize(*el, 16), standaloneTextCol)
		} else if selected {
			p.StrokeDashed(rect, pal.Primary.Alpha(0.5), 4, 1)
		}

	case ElementPen:
		if path := cachedElementPenPathForCanvas(penCache, el); path != nil {
			p.Transform(ui.Translation(float32(el.X), float32(el.Y)), 0, 0, func() {
				p.FillPath(path, strokeCol)
			})
		} else if len(el.Points) > 1 {
			pts := make([][2]float32, len(el.Points))
			for i, pt := range el.Points {
				pts[i] = [2]float32{float32(el.X + pt.X), float32(el.Y + pt.Y)}
			}
			p.StrokePolyline(pts, sw, strokeCol)
		}

	case ElementArrow, ElementLine:
		start, end := resolveConnectorEndpointsPtr(el, byID)
		drawConnectorGPU(p, start, end, el.Routing, el.StrokeStyle, el.StartArrowhead, el.EndArrowhead, sw, strokeCol, el.Label, pal, op)

	case ElementImage:
		var bmp *ui.Bitmap
		if deps.GetBlobBitmap != nil && el.SHA256 != "" {
			maxSide := quantizeImageMaxSide(math.Max(el.Width, el.Height) * 2)
			bmp = deps.GetBlobBitmap(el.SHA256, maxSide)
		}
		if bmp != nil {
			p.Clip(rect, 10, func() {
				p.Image(bmp, rect, ui.Contain)
			})
			p.Stroke(rect, ApplyOpacity(pal.Border, op), 10, 1)
		} else {
			p.Fill(rect, ApplyOpacity(pal.CardSubtle, op), 10)
			p.Stroke(rect, ApplyOpacity(pal.BorderStrong, op), 10, 1)
			icSize := float32(24)
			p.Icon(assets.MustIcon("image"), ui.Rect{
				X: rect.X + rect.W/2 - icSize/2,
				Y: rect.Y + rect.H/2 - icSize/2 - 8,
				W: icSize,
				H: icSize,
			}, ApplyOpacity(pal.TextSubtle, op))
			caption := strings.TrimSpace(el.Alt)
			if caption == "" {
				caption = "Loading image…"
			}
			p.Text(rect.X+12, rect.Y+rect.H/2+12, truncateByWidth(caption, el.Width-24, 11.5), 11.5, ApplyOpacity(pal.TextSubtle, op))
		}

	case ElementNoteCard:
		drawCompactNoteCardGPU(p, *el, pal, notesByID, selected && interactive)
	}
}

func buildEllipsePath(x, y, w, h float64) *ui.Path {
	rx := float32(math.Max(1, w/2))
	ry := float32(math.Max(1, h/2))
	cx := float32(x) + rx
	cy := float32(y) + ry
	kx := rx * kappaEllipse
	ky := ry * kappaEllipse
	var path ui.Path
	path.MoveTo(cx+rx, cy)
	path.CubeTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	path.CubeTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	path.CubeTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	path.CubeTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	path.Close()
	return &path
}

func buildDiamondPath(x, y, w, h float64) *ui.Path {
	cx := float32(x + w/2)
	cy := float32(y + h/2)
	var path ui.Path
	path.MoveTo(cx, float32(y))
	path.LineTo(float32(x+w), cy)
	path.LineTo(cx, float32(y+h))
	path.LineTo(float32(x), cy)
	path.Close()
	return &path
}

func drawConnectorGPU(
	p *ui.Painter,
	start, end Point,
	routing ConnectorRouting,
	style StrokeStyle,
	startHead, endHead ArrowheadType,
	sw float32,
	color ui.Color,
	label string,
	pal BoardPalette,
	op float64,
) {
	if routing != RoutingCurved && style != StrokeDashed && color.A == 255 {
		pts := [2][2]float32{
			{float32(start.X), float32(start.Y)},
			{float32(end.X), float32(end.Y)},
		}
		p.StrokePolyline(pts[:], sw, color)
	} else {
		var path ui.Path
		path.MoveTo(float32(start.X), float32(start.Y))
		if routing == RoutingCurved {
			ctrl := ConnectorControlPoint(start, end, routing)
			path.QuadTo(float32(ctrl.X), float32(ctrl.Y), float32(end.X), float32(end.Y))
		} else {
			path.LineTo(float32(end.X), float32(end.Y))
		}
		if style == StrokeDashed {
			path.Dash(0, 8, 6)
		}
		p.StrokePath(&path, sw, color)
	}

	if startHead == ArrowheadArrow {
		tan := ConnectorTangent(start, end, routing, true)
		drawArrowheadGPU(p, start, tan, float64(sw), color)
	}
	if endHead == ArrowheadArrow {
		tan := ConnectorTangent(start, end, routing, false)
		drawArrowheadGPU(p, end, tan, float64(sw), color)
	}

	if strings.TrimSpace(label) != "" {
		txt := strings.TrimSpace(label)
		const labelFontSize = float32(11.5)
		textW, textH := cachedMeasureText(p, txt, labelFontSize)
		if textW <= 0 {
			textW = float32(MeasureApproxTextWidth(txt, float64(labelFontSize)))
		}
		if textH <= 0 {
			textH = labelFontSize * 1.25
		}
		tw := max(36, textW+16)
		th := max(22, textH+8)
		center := ConnectorLabelPosition(
			start, end, routing,
			float64(tw), float64(th),
			startHead == ArrowheadArrow,
			endHead == ArrowheadArrow,
		)
		pill := ui.Rect{X: float32(center.X) - tw/2, Y: float32(center.Y) - th/2, W: tw, H: th}
		p.Fill(pill, ApplyOpacity(pal.CardBg, op), 6)
		p.Stroke(pill, ApplyOpacity(pal.BorderStrong, op), 6, 0.75)
		p.Text(pill.X+(pill.W-textW)/2, pill.Y+(pill.H-textH)/2, txt, labelFontSize, ApplyOpacity(pal.Text, op))
	}
}

func drawArrowheadGPU(p *ui.Painter, tip, unitTangent Point, sw float64, color ui.Color) {
	headLen := math.Max(10, sw*4.2)
	angle := math.Atan2(unitTangent.Y, unitTangent.X)
	spread := 0.45
	x1 := tip.X - headLen*math.Cos(angle-spread)
	y1 := tip.Y - headLen*math.Sin(angle-spread)
	x2 := tip.X - headLen*math.Cos(angle+spread)
	y2 := tip.Y - headLen*math.Sin(angle+spread)
	if color.A == 255 {
		pts := [3][2]float32{
			{float32(x1), float32(y1)},
			{float32(tip.X), float32(tip.Y)},
			{float32(x2), float32(y2)},
		}
		p.StrokePolyline(pts[:], float32(sw), color)
		return
	}
	var head ui.Path
	head.MoveTo(float32(x1), float32(y1))
	head.LineTo(float32(tip.X), float32(tip.Y))
	head.LineTo(float32(x2), float32(y2))
	p.StrokePath(&head, float32(sw), color)
}

func syncPenDraftPaths(d *activeDrag) {
	syncPenDraftPathsMode(d, true)
}

func syncPenDraftPathsMode(d *activeDrag, buildTailPath bool) {
	n := len(d.penPoints)
	if n == 0 {
		clear(d.penDraftChunks)
		d.penDraftChunks = d.penDraftChunks[:0]
		d.penDraftTail = nil
		d.penDraftTailBuilt = false
		d.penDraftTailStart = 0
		d.penDraftCount = 0
		return
	}
	if n == d.penDraftCount && (d.penDraftTailBuilt || !buildTailPath) {
		return
	}
	if n < d.penDraftCount {
		clear(d.penDraftChunks)
		d.penDraftChunks = d.penDraftChunks[:0]
		d.penDraftTail = nil
		d.penDraftTailBuilt = false
		d.penDraftTailStart = 0
		d.penDraftCount = 0
	}
	if d.penDraftCount == 0 {
		d.penPressureMin = 1
		d.penPressureMax = 0
		d.penPressureRealCount = 0
		d.penHasRealPressure = false
	}

	prevReal := d.penHasRealPressure
	for i := d.penDraftCount; i < n; i++ {
		pt := d.penPoints[i]
		if !pt.HasPressure {
			continue
		}
		d.penPressureRealCount++
		if pt.Pressure < d.penPressureMin {
			d.penPressureMin = pt.Pressure
		}
		if pt.Pressure > d.penPressureMax {
			d.penPressureMax = pt.Pressure
		}
		if math.Abs(pt.Pressure-0.5) > 0.03 {
			d.penHasRealPressure = true
		}
	}
	if !d.penHasRealPressure && d.penPressureRealCount > 1 && (d.penPressureMax-d.penPressureMin) > 0.03 {
		d.penHasRealPressure = true
	}
	// If stylus pressure is first detected mid-stroke, rebuild prior finalized chunks once.
	if d.penHasRealPressure != prevReal && len(d.penDraftChunks) > 0 {
		clear(d.penDraftChunks)
		d.penDraftChunks = d.penDraftChunks[:0]
		d.penDraftTailStart = 0
	}

	sw := d.penStrokeWidth
	if sw <= 0 {
		sw = 2
	}
	baseOpts := DefaultFreehandOptions(sw, !d.penHasRealPressure)

	for n-d.penDraftTailStart >= penDraftChunkSize {
		start := d.penDraftTailStart
		end := start + penDraftChunkSize
		opts := baseOpts
		if start > 0 {
			opts.TaperStart = 0
			opts.CapStart = true
		}
		opts.TaperEnd = 0
		opts.CapEnd = true
		outline := GetStrokeOutline(d.penPoints[start:end], opts)
		if len(outline) >= 3 {
			d.penDraftChunks = append(d.penDraftChunks, BuildPenPath(outline, 0, 0))
		}
		d.penDraftTailStart = end - penDraftChunkOverlap
	}

	if buildTailPath {
		tailOpts := baseOpts
		if d.penDraftTailStart > 0 {
			tailOpts.TaperStart = 0
			tailOpts.CapStart = true
		}
		tailOutline := GetStrokeOutline(d.penPoints[d.penDraftTailStart:n], tailOpts)
		if len(tailOutline) >= 3 {
			d.penDraftTail = BuildPenPath(tailOutline, 0, 0)
		} else {
			d.penDraftTail = nil
		}
		d.penDraftTailBuilt = true
	} else {
		d.penDraftTail = nil
		d.penDraftTailBuilt = false
	}
	d.penDraftCount = n
}

func drawActiveDraftGPU(p *ui.Painter, d *activeDrag, pal BoardPalette, zoom float64) {
	switch d.mode {
	case dragCreatePen:
		if len(d.penPoints) == 0 {
			return
		}
		solidInk := pal.Text.A == 255
		syncPenDraftPathsMode(d, !solidInk)
		for _, ch := range d.penDraftChunks {
			p.FillPath(ch, pal.Text)
		}
		tail := d.penPoints[d.penDraftTailStart:]
		if solidInk && len(tail) >= 2 {
			sw := float32(d.penStrokeWidth)
			if sw <= 0 {
				sw = 2
			}
			if cap(d.penDraftTailPts) < len(tail) {
				d.penDraftTailPts = make([][2]float32, len(tail))
			} else {
				d.penDraftTailPts = d.penDraftTailPts[:len(tail)]
			}
			for i, pt := range tail {
				d.penDraftTailPts[i] = [2]float32{float32(pt.X), float32(pt.Y)}
			}
			p.StrokePolyline(d.penDraftTailPts, sw, pal.Text)
		} else {
			if !d.penDraftTailBuilt {
				syncPenDraftPathsMode(d, true)
			}
			if d.penDraftTail != nil {
				p.FillPath(d.penDraftTail, pal.Text)
			}
		}
	case dragCreateShape:
		b := normalizeRectBounds(RectBounds{
			X:      d.startWorld.X,
			Y:      d.startWorld.Y,
			Width:  d.curWorld.X - d.startWorld.X,
			Height: d.curWorld.Y - d.startWorld.Y,
		})
		r := ui.Rect{X: float32(b.X), Y: float32(b.Y), W: float32(max(1, b.Width)), H: float32(max(1, b.Height))}
		p.Fill(r, pal.Selection, 8)
		p.StrokeDashed(r, pal.Primary, 8, float32(1.5/zoom))
	case dragCreateConnector:
		drawConnectorGPU(p, d.startWorld, d.curWorld, RoutingStraight, StrokeDashed, ArrowheadNone, ArrowheadArrow,
			float32(2.0), pal.Primary, "", pal, 0.9)
	case dragErase:
		rad := float32(12.0 / zoom)
		er := ui.Rect{X: float32(d.curWorld.X) - rad, Y: float32(d.curWorld.Y) - rad, W: rad * 2, H: rad * 2}
		p.Fill(er, pal.DangerSoft, rad)
		p.Stroke(er, pal.Danger, rad, float32(1.25/zoom))
	}
}

// renderTopSelectionHandles paints selection borders, 8 resize handles, and 4 quick-connect ports
// above expanded NoteCards (ZIndex 15) and mounts transparent 14x14 input hit boxes (ZIndex 16)
// forwarding pointer gestures to handleCanvasInput so nc-hdr/nc-body never clip or intercept handles.
func (cv *Canvas) renderTopSelectionHandles(c *ui.Context, pal BoardPalette, readOnly bool) {
	if readOnly || len(cv.selected) == 0 {
		return
	}

	var selectedExpanded []Element
	for i := range cv.scene.Elements {
		el := cv.scene.Elements[i]
		if el.Type == ElementNoteCard && el.DisplayMode == NoteCardExpanded && cv.selected[el.ID] {
			selectedExpanded = append(selectedExpanded, el)
		}
	}
	if len(selectedExpanded) == 0 {
		return
	}

	vp := cv.displayVP
	if vp.Zoom <= 0 {
		vp = cv.scene.Viewport
	}
	selBounds, hasSelBounds := SelectionBounds(cv.scene.Elements, cv.selected)
	if !hasSelBounds {
		return
	}

	singleSelected := len(cv.selected) == 1 && len(selectedExpanded) == 1
	var singleEl Element
	if singleSelected {
		singleEl = selectedExpanded[0]
	}

	ui.Box(c).Key("wb-top-sel-visual").
		Absolute().Left(0).Top(0).Right(0).Bottom(0).
		PassThrough().
		ZIndex(15).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.Clip(r, 0, func() {
				tl := WorldToScreen(Point{X: selBounds.X, Y: selBounds.Y}, vp)
				br := WorldToScreen(Point{X: selBounds.X + selBounds.Width, Y: selBounds.Y + selBounds.Height}, vp)
				const pad = float32(3.0)
				box := ui.Rect{
					X: r.X + float32(tl.X) - pad,
					Y: r.Y + float32(tl.Y) - pad,
					W: float32(br.X-tl.X) + pad*2,
					H: float32(br.Y-tl.Y) + pad*2,
				}
				p.Stroke(box, pal.Primary, 4, 1.25)

				if !singleSelected {
					return
				}
				if singleEl.Locked {
					const bs = float32(18.0)
					badge := ui.Rect{X: box.X + box.W - bs, Y: box.Y - bs - 2, W: bs, H: bs}
					p.Fill(badge, pal.CardBg, 4)
					p.Stroke(badge, pal.BorderStrong, 4, 1)
					const icPad = float32(3.5)
					p.Icon(assets.MustIcon("lock"), ui.Rect{X: badge.X + icPad, Y: badge.Y + icPad, W: bs - 2*icPad, H: bs - 2*icPad}, pal.TextMuted)
					return
				}

				const hs = float32(8.0)
				eb := RectBounds{X: singleEl.X, Y: singleEl.Y, Width: singleEl.Width, Height: singleEl.Height}
				for _, h := range AllResizeHandles {
					scr := WorldToScreen(ResizeHandlePos(eb, h), vp)
					hr := ui.Rect{
						X: r.X + float32(scr.X) - hs/2,
						Y: r.Y + float32(scr.Y) - hs/2,
						W: hs,
						H: hs,
					}
					p.Fill(hr, pal.CardBg, 2)
					p.Stroke(hr, pal.Primary, 2, 1.25)
				}

				if ports := QuickConnectPorts(singleEl, vp.Zoom); len(ports) > 0 {
					const pr = float32(4.2)
					for _, pt := range ports {
						scr := WorldToScreen(pt.PortPt, vp)
						prRect := ui.Rect{
							X: r.X + float32(scr.X) - pr,
							Y: r.Y + float32(scr.Y) - pr,
							W: pr * 2,
							H: pr * 2,
						}
						p.Fill(prRect, pal.CardBg, pr)
						p.Stroke(prRect, pal.Primary, pr, 1.25)
					}
				}
			})
		})

	if !singleSelected || singleEl.Locked || cv.tool != ToolSelect || cv.spaceHeld {
		return
	}

	const hitSize = float32(14.0)
	eb := RectBounds{X: singleEl.X, Y: singleEl.Y, Width: singleEl.Width, Height: singleEl.Height}
	for _, h := range AllResizeHandles {
		handle := h
		scr := WorldToScreen(ResizeHandlePos(eb, handle), vp)
		boxLeft := float32(scr.X) - hitSize/2
		boxTop := float32(scr.Y) - hitSize/2
		ui.Box(c).Key("wb-top-resize-"+singleEl.ID+"-"+string(handle)).
			Absolute().
			Left(boxLeft).
			Top(boxTop).
			Size(hitSize, hitSize).
			Cursor(CursorForResizeHandle(handle)).
			ZIndex(16).
			HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerDown, ui.InputPointerMove, ui.InputPointerUp:
					fwd := ev
					fwd.X += boxLeft
					fwd.Y += boxTop
					return cv.handleCanvasInput(fwd)
				}
				return false
			})
	}
	for _, pt := range QuickConnectPorts(singleEl, vp.Zoom) {
		port := pt
		scr := WorldToScreen(port.PortPt, vp)
		boxLeft := float32(scr.X) - hitSize/2
		boxTop := float32(scr.Y) - hitSize/2
		ui.Box(c).Key("wb-top-port-"+singleEl.ID+"-"+string(port.Anchor)).
			Absolute().
			Left(boxLeft).
			Top(boxTop).
			Size(hitSize, hitSize).
			Cursor(ui.CursorCrosshair).
			ZIndex(16).
			HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerDown, ui.InputPointerMove, ui.InputPointerUp:
					fwd := ev
					fwd.X += boxLeft
					fwd.Y += boxTop
					return cv.handleCanvasInput(fwd)
				}
				return false
			})
	}
}

func drawSelectionOverlayGPU(p *ui.Painter, elements []Element, selected map[string]bool, byID map[string]*Element, pal BoardPalette, zoom float64) {
	inv := float32(1.0 / zoom)
	selBounds, ok := SelectionBoundsWithIndex(elements, selected, byID)
	if !ok {
		return
	}

	if len(selected) == 1 {
		for id := range selected {
			if el := byID[id]; el != nil && (el.Type == ElementArrow || el.Type == ElementLine) {
				start, end := resolveConnectorEndpointsPtr(el, byID)
				r := float32(5.5) * inv
				for _, pt := range [2]Point{start, end} {
					box := ui.Rect{X: float32(pt.X) - r, Y: float32(pt.Y) - r, W: r * 2, H: r * 2}
					p.Fill(box, pal.CardBg, r)
					p.Stroke(box, pal.Primary, r, 1.5*inv)
				}
				return
			}
		}
	}

	pad := float32(3.0) * inv
	box := ui.Rect{
		X: float32(selBounds.X) - pad,
		Y: float32(selBounds.Y) - pad,
		W: float32(selBounds.Width) + pad*2,
		H: float32(selBounds.Height) + pad*2,
	}
	p.Stroke(box, pal.Primary, 4*inv, 1.25*inv)

	// Draw 8 resize handles for single unlocked resizable element, or subtle lock badge when locked.
	if len(selected) == 1 {
		for id := range selected {
			if el := byID[id]; el != nil {
				if el.Locked {
					bs := float32(18.0) * inv
					badge := ui.Rect{X: box.X + box.W - bs, Y: box.Y - bs - 2*inv, W: bs, H: bs}
					p.Fill(badge, pal.CardBg, 4*inv)
					p.Stroke(badge, pal.BorderStrong, 4*inv, 1*inv)
					icPad := float32(3.5) * inv
					p.Icon(assets.MustIcon("lock"), ui.Rect{X: badge.X + icPad, Y: badge.Y + icPad, W: bs - 2*icPad, H: bs - 2*icPad}, pal.TextMuted)
					return
				}
				if el.Type != ElementPen {
					hs := float32(8.0) * inv
					eb := RectBounds{X: el.X, Y: el.Y, Width: el.Width, Height: el.Height}
					for _, h := range AllResizeHandles {
						pos := ResizeHandlePos(eb, h)
						hr := ui.Rect{X: float32(pos.X) - hs/2, Y: float32(pos.Y) - hs/2, W: hs, H: hs}
						p.Fill(hr, pal.CardBg, 2*inv)
						p.Stroke(hr, pal.Primary, 2*inv, 1.25*inv)
					}
					if ports := QuickConnectPorts(*el, zoom); len(ports) > 0 {
						pr := float32(4.2) * inv
						for _, pt := range ports {
							prRect := ui.Rect{X: float32(pt.PortPt.X) - pr, Y: float32(pt.PortPt.Y) - pr, W: pr * 2, H: pr * 2}
							p.Fill(prRect, pal.CardBg, pr)
							p.Stroke(prRect, pal.Primary, pr, 1.25*inv)
						}
					}
				}
			}
		}
	}
}

func drawAnchorHighlight(p *ui.Painter, r ui.Rect, vp Viewport, hit AnchorHit, pal BoardPalette) {
	scr := WorldToScreen(hit.Point, vp)
	const rad = float32(7)
	box := ui.Rect{X: r.X + float32(scr.X) - rad, Y: r.Y + float32(scr.Y) - rad, W: rad * 2, H: rad * 2}
	p.Fill(box, pal.Selection, rad)
	p.Stroke(box, pal.Primary, rad, 2)
}

type wrapTextCacheKey struct {
	text        string
	widthBucket int
	fontSize10  int
}

type wrapTextCacheEntry struct {
	lines    []string // read-only; callers must not mutate
	lastUsed atomic.Uint64
}

type centeredTextCacheKey struct {
	font        string
	text        string
	widthBucket int
	fontSize10  int
}

type centeredTextCacheEntry struct {
	lines    []string  // read-only; callers must not mutate
	widths   []float32 // read-only; parallel to lines
	lastUsed atomic.Uint64
}

type textMeasureCacheKey struct {
	font       string
	text       string
	fontSize10 int
}

type textMeasureCacheEntry struct {
	w        float32
	h        float32
	lastUsed atomic.Uint64
}

var (
	wrapTextCacheMu   sync.RWMutex
	wrapTextCache     = make(map[wrapTextCacheKey]*wrapTextCacheEntry, 128)
	wrapTextCacheTick atomic.Uint64

	centeredTextCacheMu   sync.RWMutex
	centeredTextCache     = make(map[centeredTextCacheKey]*centeredTextCacheEntry, 128)
	centeredTextCacheTick atomic.Uint64

	textMeasureCacheMu   sync.RWMutex
	textMeasureCache     = make(map[textMeasureCacheKey]*textMeasureCacheEntry, 128)
	textMeasureCacheTick atomic.Uint64
)

// cachedWrapTextLines returns a cached read-only slice of wrapped lines quantized to 0.5pt width buckets.
// Callers MUST NOT mutate elements of the returned slice.
func cachedWrapTextLines(text string, maxW, fontSize float64) []string {
	widthBucket := int(math.Floor(maxW * 2))
	if len(text) > maxCachedTextBytes || widthBucket <= 0 {
		return wrapTextLines(text, maxW, fontSize)
	}
	key := wrapTextCacheKey{
		text:        text,
		widthBucket: widthBucket,
		fontSize10:  int(math.Round(fontSize * 10)),
	}
	wrapTextCacheMu.RLock()
	if ent, ok := wrapTextCache[key]; ok {
		ent.lastUsed.Store(wrapTextCacheTick.Add(1))
		wrapTextCacheMu.RUnlock()
		return ent.lines
	}
	wrapTextCacheMu.RUnlock()

	lines := wrapTextLines(text, float64(widthBucket)/2.0, fontSize)
	tick := wrapTextCacheTick.Add(1)
	ent := &wrapTextCacheEntry{lines: lines}
	ent.lastUsed.Store(tick)
	wrapTextCacheMu.Lock()
	if existing, ok := wrapTextCache[key]; ok {
		existing.lastUsed.Store(tick)
		wrapTextCacheMu.Unlock()
		return existing.lines
	}
	evictOldestHalf(wrapTextCache, maxTextCacheEntries, func(e *wrapTextCacheEntry) uint64 {
		return e.lastUsed.Load()
	})
	wrapTextCache[key] = ent
	wrapTextCacheMu.Unlock()
	return lines
}

func cachedMeasureText(p *ui.Painter, text string, fontSize float32) (float32, float32) {
	if p == nil || text == "" {
		return 0, 0
	}
	if len(text) > maxCachedTextBytes {
		return p.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	}
	key := textMeasureCacheKey{
		font:       p.Theme().Font,
		text:       text,
		fontSize10: int(math.Round(float64(fontSize) * 10)),
	}
	textMeasureCacheMu.RLock()
	if ent, ok := textMeasureCache[key]; ok {
		ent.lastUsed.Store(textMeasureCacheTick.Add(1))
		textMeasureCacheMu.RUnlock()
		return ent.w, ent.h
	}
	textMeasureCacheMu.RUnlock()

	w, h := p.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	tick := textMeasureCacheTick.Add(1)
	ent := &textMeasureCacheEntry{w: w, h: h}
	ent.lastUsed.Store(tick)
	textMeasureCacheMu.Lock()
	if existing, ok := textMeasureCache[key]; ok {
		existing.lastUsed.Store(tick)
		textMeasureCacheMu.Unlock()
		return existing.w, existing.h
	}
	evictOldestHalf(textMeasureCache, maxTextCacheEntries, func(e *textMeasureCacheEntry) uint64 {
		return e.lastUsed.Load()
	})
	textMeasureCache[key] = ent
	textMeasureCacheMu.Unlock()
	return w, h
}

func cachedCenteredTextLayout(p *ui.Painter, text string, maxW, fontSize float64) ([]string, []float32) {
	widthBucket := int(math.Floor(maxW * 2))
	if p == nil || len(text) > maxCachedTextBytes || widthBucket <= 0 {
		lines := wrapTextLines(text, maxW, fontSize)
		widths := make([]float32, len(lines))
		for i, ln := range lines {
			var estW float32
			if p != nil {
				estW, _ = p.MeasureText(0, ui.Span{Text: ln, Size: float32(fontSize)})
			}
			if estW <= 0 {
				estW = float32(MeasureApproxTextWidth(ln, fontSize))
			}
			widths[i] = estW
		}
		return lines, widths
	}
	key := centeredTextCacheKey{
		font:        p.Theme().Font,
		text:        text,
		widthBucket: widthBucket,
		fontSize10:  int(math.Round(fontSize * 10)),
	}
	centeredTextCacheMu.RLock()
	if ent, ok := centeredTextCache[key]; ok {
		ent.lastUsed.Store(centeredTextCacheTick.Add(1))
		centeredTextCacheMu.RUnlock()
		return ent.lines, ent.widths
	}
	centeredTextCacheMu.RUnlock()

	lines := cachedWrapTextLines(text, maxW, fontSize)
	widths := make([]float32, len(lines))
	for i, ln := range lines {
		estW, _ := p.MeasureText(0, ui.Span{Text: ln, Size: float32(fontSize)})
		if estW <= 0 {
			estW = float32(MeasureApproxTextWidth(ln, fontSize))
		}
		widths[i] = estW
	}
	tick := centeredTextCacheTick.Add(1)
	ent := &centeredTextCacheEntry{lines: lines, widths: widths}
	ent.lastUsed.Store(tick)
	centeredTextCacheMu.Lock()
	if existing, ok := centeredTextCache[key]; ok {
		existing.lastUsed.Store(tick)
		centeredTextCacheMu.Unlock()
		return existing.lines, existing.widths
	}
	evictOldestHalf(centeredTextCache, maxTextCacheEntries, func(e *centeredTextCacheEntry) uint64 {
		return e.lastUsed.Load()
	})
	centeredTextCache[key] = ent
	centeredTextCacheMu.Unlock()
	return lines, widths
}

func drawCenteredTextGPU(p *ui.Painter, text string, rect ui.Rect, fontSize float64, color ui.Color) {
	lines, widths := cachedCenteredTextLayout(p, text, math.Max(20, float64(rect.W)-16), fontSize)
	if len(lines) == 0 {
		return
	}
	lineH := float32(fontSize * 1.4)
	totalH := float32(len(lines)) * lineH
	startY := rect.Y + (rect.H-totalH)/2
	for i, ln := range lines {
		x := rect.X + max(6, (rect.W-widths[i])/2)
		y := startY + float32(i)*lineH
		if y+lineH > rect.Y+rect.H+4 {
			break
		}
		p.Text(x, y, ln, float32(fontSize), color)
	}
}

func drawTopLeftTextGPU(p *ui.Painter, text string, rect ui.Rect, fontSize float64, color ui.Color) {
	lines := cachedWrapTextLines(text, math.Max(20, float64(rect.W)), fontSize)
	if len(lines) == 0 {
		return
	}
	lineH := float32(fontSize * 1.45)
	for i, ln := range lines {
		y := rect.Y + float32(i)*lineH
		if y+float32(fontSize) > rect.Y+rect.H+4 {
			break
		}
		p.Text(rect.X, y, ln, float32(fontSize), color)
	}
}

// --- Autosave, Loading, and Internal Utilities ---

func (cv *Canvas) ensureWhiteboardLoaded(wbID string) {
	id := strings.TrimSpace(wbID)
	if id == "" || cv.deps.LoadWhiteboard == nil {
		return
	}
	cv.mu.Lock()
	if cv.loadedID == id || cv.loading {
		cv.mu.Unlock()
		return
	}
	prevDirty := cv.dirty
	prevID := cv.wbID
	cv.mu.Unlock()

	if prevID != "" && prevID != id && (prevDirty || cv.inlineEdit != nil || cv.hasDirtyExpandedNotes()) {
		// FlushSave leaves toast ownership to callers; report navigation-triggered failure once
		// while keeping saveErr scoped to prevID so the newly opened board starts clean.
		if prevFlushErr := cv.FlushSave(); prevFlushErr != nil {
			cv.reportError("Failed to save canvas", prevFlushErr)
		}
	}

	cv.mu.Lock()
	if cv.saveTimer != nil {
		cv.saveTimer.Stop()
		cv.saveTimer = nil
	}
	cv.saveGen++
	cv.pendingSnap = nil
	cv.wbID = id
	cv.loading = true
	cv.pendingUploads = filterPendingUploadsForBoard(cv.pendingUploads, id)
	loadFn := cv.deps.LoadWhiteboard
	cv.mu.Unlock()

	wb, err := loadFn(id)
	var parsed Scene
	if err == nil && wb != nil {
		parsed, err = ParseSceneStrict(wb.SceneJSON)
	}
	cv.mu.Lock()
	cv.loading = false
	cv.loadedID = id
	if err == nil && wb != nil {
		cv.loadErr = ""
		if cv.saveErrBoardID == id {
			cv.clearSaveErrLocked()
		}
		cv.title = wb.Title
		stampSceneGeomVersions(parsed.Elements)
		cv.scene = parsed
		cv.vpSnapPending = true
		cv.displayVP = cv.scene.Viewport
		cv.bumpSceneVersion()
		cv.penCache.reset()
		cv.history.Reset()
		cv.selected = make(map[string]bool)
		cv.dirty = false
		cv.mu.Unlock()
		cv.pasteStep = 0
		cv.resetTransientUI()
		return
	}
	if err == nil {
		err = fmt.Errorf("canvas %q was not found", id)
	}
	cv.loadErr = err.Error()
	cv.scene = DefaultScene()
	cv.vpSnapPending = true
	cv.displayVP = cv.scene.Viewport
	cv.bumpSceneVersion()
	cv.penCache.reset()
	cv.history.Reset()
	cv.selected = make(map[string]bool)
	cv.dirty = false
	cv.mu.Unlock()
	cv.pasteStep = 0
	cv.resetTransientUI()
	cv.reportError("Failed to load canvas", err)
}

func (cv *Canvas) bumpSceneVersion() {
	cv.sceneVersion++
}

// bumpSceneGeometryVersion advances sceneVersion for in-place position/size mutations that keep
// cv.scene.Elements backing storage, element IDs, element types, and connector bindings intact,
// keeping elemPtrByID, boundConnectors, and sceneMeta live without rebuilding during drag frames.
func (cv *Canvas) bumpSceneGeometryVersion() {
	prev := cv.sceneVersion
	cv.sceneVersion++
	elems := cv.scene.Elements
	var ptr uintptr
	if len(elems) > 0 {
		ptr = uintptr(unsafe.Pointer(unsafe.SliceData(elems)))
	}
	if cv.elemPtrByID != nil && cv.elemPtrVersion == prev && cv.elemPtrData == ptr && cv.elemPtrLen == len(elems) {
		cv.elemPtrVersion = cv.sceneVersion
	}
	if cv.sceneMetaVersion == prev && cv.sceneMetaPtr == ptr && cv.sceneMetaLen == len(elems) {
		cv.sceneMetaVersion = cv.sceneVersion
	}
}

func (cv *Canvas) ensureElementIndex() {
	elems := cv.scene.Elements
	var ptr uintptr
	if len(elems) > 0 {
		ptr = uintptr(unsafe.Pointer(unsafe.SliceData(elems)))
	}
	if cv.elemPtrByID != nil &&
		cv.elemPtrVersion == cv.sceneVersion &&
		cv.elemPtrData == ptr &&
		cv.elemPtrLen == len(elems) {
		return
	}
	if len(elems) == 0 {
		if len(cv.elemPtrByID) > 64 || cv.elemPtrByID == nil {
			cv.elemPtrByID = make(map[string]*Element)
		} else {
			clear(cv.elemPtrByID)
		}
		if len(cv.boundConnectors) > 64 {
			cv.boundConnectors = nil
		} else if cv.boundConnectors != nil {
			clear(cv.boundConnectors)
		}
	} else {
		if cv.elemPtrByID == nil {
			cv.elemPtrByID = make(map[string]*Element, len(elems))
		} else {
			clear(cv.elemPtrByID)
		}
		if cv.boundConnectors != nil {
			clear(cv.boundConnectors)
		}
		for i := range elems {
			el := &elems[i]
			cv.elemPtrByID[el.ID] = el
			if el.Type == ElementArrow || el.Type == ElementLine {
				var startTarget string
				if el.StartBinding != nil && el.StartBinding.ElementID != "" {
					startTarget = el.StartBinding.ElementID
					if cv.boundConnectors == nil {
						cv.boundConnectors = make(map[string][]string, 8)
					}
					cv.boundConnectors[startTarget] = append(cv.boundConnectors[startTarget], el.ID)
				}
				if el.EndBinding != nil && el.EndBinding.ElementID != "" && el.EndBinding.ElementID != startTarget {
					endTarget := el.EndBinding.ElementID
					if cv.boundConnectors == nil {
						cv.boundConnectors = make(map[string][]string, 8)
					}
					cv.boundConnectors[endTarget] = append(cv.boundConnectors[endTarget], el.ID)
				}
			}
		}
	}
	cv.elemPtrVersion = cv.sceneVersion
	cv.elemPtrData = ptr
	cv.elemPtrLen = len(elems)
}

func (cv *Canvas) cachedElementsPtrByID() map[string]*Element {
	cv.ensureElementIndex()
	return cv.elemPtrByID
}

func (cv *Canvas) cachedBoundConnectors() map[string][]string {
	cv.ensureElementIndex()
	return cv.boundConnectors
}

func (cv *Canvas) ensureSceneMeta() {
	elems := cv.scene.Elements
	var ptr uintptr
	if len(elems) > 0 {
		ptr = uintptr(unsafe.Pointer(unsafe.SliceData(elems)))
	}
	if cv.sceneMetaVersion == cv.sceneVersion && cv.sceneMetaPtr == ptr && cv.sceneMetaLen == len(elems) {
		return
	}
	hasNotes, hasConns, hasFrames := false, false, false
	for i := range elems {
		switch elems[i].Type {
		case ElementNoteCard:
			hasNotes = true
		case ElementArrow, ElementLine:
			hasConns = true
		case ElementFrame:
			hasFrames = true
		}
		if hasNotes && hasConns && hasFrames {
			break
		}
	}
	cv.sceneHasNoteCards = hasNotes
	cv.sceneHasConnectors = hasConns
	cv.sceneHasFrames = hasFrames
	cv.sceneMetaVersion = cv.sceneVersion
	cv.sceneMetaPtr = ptr
	cv.sceneMetaLen = len(elems)
}

func (cv *Canvas) cachedElementsByID() map[string]Element {
	elems := cv.scene.Elements
	var ptr uintptr
	if len(elems) > 0 {
		ptr = uintptr(unsafe.Pointer(unsafe.SliceData(elems)))
	}
	if cv.elemByID != nil &&
		cv.elemByIDVersion == cv.sceneVersion &&
		cv.elemByIDPtr == ptr &&
		cv.elemByIDLen == len(elems) {
		return cv.elemByID
	}
	if len(elems) == 0 {
		if len(cv.elemByID) > 64 {
			cv.elemByID = nil
		} else if cv.elemByID != nil {
			clear(cv.elemByID)
		}
		if cv.elemByID == nil {
			cv.elemByID = make(map[string]Element)
		}
	} else {
		if cv.elemByID == nil {
			cv.elemByID = make(map[string]Element, len(elems))
		} else {
			clear(cv.elemByID)
		}
		for i := range elems {
			cv.elemByID[elems[i].ID] = elems[i]
		}
	}
	cv.elemByIDVersion = cv.sceneVersion
	cv.elemByIDPtr = ptr
	cv.elemByIDLen = len(elems)
	return cv.elemByID
}

func (cv *Canvas) markDirty() {
	cv.bumpSceneVersion()
	cv.ensureSceneMeta()
	hasNoteCards := cv.sceneHasNoteCards

	cv.mu.Lock()
	// Lock persistence while a load/parse error is active so corrupt SceneJSON is never overwritten.
	if cv.loadErr != "" {
		cv.mu.Unlock()
		return
	}
	cv.dirty = true
	cv.saveGen++
	cv.pendingSnap = nil
	gen := cv.saveGen
	wbID := cv.wbID
	saveFn := cv.deps.SaveWhiteboard
	delay := cv.autosaveDelay
	if delay <= 0 {
		delay = autosaveDebounceMs * time.Millisecond
	}
	if cv.saveTimer != nil {
		cv.saveTimer.Stop()
		cv.saveTimer = nil
	}
	cv.mu.Unlock()

	if wbID == "" || saveFn == nil {
		return
	}

	// Capture scene snapshot and note summary index completely outside cv.mu.Lock().
	sceneSnap := snapshotScene(cv.scene)
	var notesSnap map[string]noteops.NoteSummary
	if hasNoteCards {
		notesSnap = cv.cachedNotesIndexVersioned(cv.lastNotesVersion.Load())
	}
	snap := &saveSnapshot{
		wbID:          wbID,
		gen:           gen,
		scene:         sceneSnap,
		notes:         notesSnap,
		saveFn:        saveFn,
		reportOnError: true,
	}

	cv.mu.Lock()
	if cv.loadErr != "" || !cv.dirty || cv.saveGen != gen || cv.wbID != wbID {
		cv.mu.Unlock()
		return
	}
	cv.pendingSnap = snap
	cv.saveTimer = time.AfterFunc(delay, func() {
		cv.enqueueSaveSnapshot(snap)
	})
	cv.mu.Unlock()
}

func (cv *Canvas) pushHistory() {
	cv.history.PushOwned(snapshotScene(cv.scene))
}

func (cv *Canvas) now() time.Time {
	if cv.nowFn != nil {
		return cv.nowFn()
	}
	return time.Now()
}

func (cv *Canvas) recordZoomGesture() {
	cv.lastZoomAt = cv.now()
}

func (cv *Canvas) noteZoomGestureActive(now time.Time) bool {
	return !cv.lastZoomAt.IsZero() && now.Sub(cv.lastZoomAt) < noteCardZoomSettleWindow
}

func (cv *Canvas) scheduleZoomSettleRedraw(delay time.Duration) {
	if delay <= 0 {
		delay = time.Millisecond
	}
	cv.mu.Lock()
	if cv.deps.Invalidate == nil {
		cv.mu.Unlock()
		return
	}
	if cv.zoomSettleTimer != nil {
		cv.zoomSettleTimer.Reset(delay)
		cv.mu.Unlock()
		return
	}
	cv.zoomSettleTimer = time.AfterFunc(delay, func() {
		cv.mu.Lock()
		fn := cv.deps.Invalidate
		cv.mu.Unlock()
		if fn != nil {
			fn()
		}
	})
	cv.mu.Unlock()
}

func (cv *Canvas) stopZoomSettleTimer() {
	cv.mu.Lock()
	if cv.zoomSettleTimer != nil {
		cv.zoomSettleTimer.Stop()
		cv.zoomSettleTimer = nil
	}
	cv.mu.Unlock()
}

func (cv *Canvas) findElementIndex(id string) int {
	for i := range cv.scene.Elements {
		if cv.scene.Elements[i].ID == id {
			return i
		}
	}
	return -1
}

func (cv *Canvas) selectedElements() []Element {
	if len(cv.selected) == 0 {
		return nil
	}
	out := make([]Element, 0, len(cv.selected))
	for _, el := range cv.scene.Elements {
		if cv.selected[el.ID] {
			out = append(out, el)
		}
	}
	return out
}

func (cv *Canvas) pruneSelection() {
	existing := make(map[string]bool, len(cv.scene.Elements))
	for _, el := range cv.scene.Elements {
		existing[el.ID] = true
	}
	for id := range cv.selected {
		if !existing[id] {
			delete(cv.selected, id)
		}
	}
}

func (cv *Canvas) zoomAroundCenter(nextZoom float64) {
	cx := float64(cv.canvasW) / 2
	cy := float64(cv.canvasH) / 2
	if cx <= 0 {
		cx = 480
	}
	if cy <= 0 {
		cy = 300
	}
	cv.scene.Viewport = ZoomAroundPoint(cv.scene.Viewport, nextZoom, Point{X: cx, Y: cy})
}

func (cv *Canvas) isDraggingOrDrawing() bool {
	return cv.drag != nil
}

func (cv *Canvas) currentDropLocalPoint(el ui.Element) Point {
	if x, y, ok := el.PointerPosition(); ok {
		return Point{X: float64(x), Y: float64(y)}
	}
	if cv.hasHover {
		return cv.hoverLocal
	}
	cx := float64(cv.canvasW) / 2
	cy := float64(cv.canvasH) / 2
	if cx <= 0 {
		cx = 480
	}
	if cy <= 0 {
		cy = 300
	}
	return Point{X: cx, Y: cy}
}

func (cv *Canvas) currentCanvasCursor() ui.Cursor {
	if cv.drag != nil && cv.drag.mode == dragPan {
		return ui.CursorGrabbing
	}
	if cv.tool == ToolHand || cv.spaceHeld {
		return ui.CursorGrab
	}
	if cv.tool == ToolSelect && cv.hasHover && len(cv.selected) == 1 {
		for id := range cv.selected {
			if idx := cv.findElementIndex(id); idx >= 0 {
				el := cv.scene.Elements[idx]
				if _, ok := HitTestQuickConnectPort(cv.hoverWorld, el, cv.scene.Viewport.Zoom); ok {
					return ui.CursorCrosshair
				}
				if !el.Locked && el.Type != ElementArrow && el.Type != ElementLine && el.Type != ElementPen {
					b := RectBounds{X: el.X, Y: el.Y, Width: el.Width, Height: el.Height}
					if h, ok := HitTestResizeHandle(cv.hoverWorld, b, cv.scene.Viewport.Zoom); ok {
						return CursorForResizeHandle(h)
					}
				}
			}
		}
		return ui.CursorDefault
	}
	if cv.tool == ToolText {
		return ui.CursorText
	}
	if cv.tool != ToolSelect {
		return ui.CursorCrosshair
	}
	return ui.CursorDefault
}

func hashNoteSummaryStr(h uint64, s string) uint64 {
	const prime uint64 = 1099511628211
	h ^= uint64(len(s))
	h *= prime
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime
	}
	return h
}

func hashNoteSummary(h uint64, n *noteops.NoteSummary) uint64 {
	const prime uint64 = 1099511628211
	h = hashNoteSummaryStr(h, n.ID)
	h ^= uint64(n.UpdatedAt)
	h *= prime
	h = hashNoteSummaryStr(h, n.Title)
	h = hashNoteSummaryStr(h, n.Excerpt)
	h = hashNoteSummaryStr(h, n.FolderPath)
	var flags uint64
	if n.Pinned {
		flags |= 1 << 0
	}
	if n.Hidden {
		flags |= 1 << 1
	}
	if n.EffectiveHidden {
		flags |= 1 << 2
	}
	if n.DeletedAt != nil {
		flags |= 1 << 3
	}
	h ^= flags
	h *= prime
	if n.DeletedAt != nil {
		h ^= uint64(*n.DeletedAt)
		h *= prime
	}
	h ^= uint64(len(n.Tags))
	h *= prime
	for _, tg := range n.Tags {
		h = hashNoteSummaryStr(h, tg)
	}
	return h
}

func noteSummaryListStamp(list []noteops.NoteSummary) uint64 {
	var h uint64 = 14695981039346656037
	const prime uint64 = 1099511628211
	h ^= uint64(len(list))
	h *= prime
	for i := range list {
		h = hashNoteSummary(h, &list[i])
	}
	return h
}

// cachedNotesIndex returns an immutable noteops.NoteSummary lookup map, rebuilding only when
// deps.ListNotes() returns a different length or full-slice FNV-64a content digest.
// Because returned maps are never mutated after creation, they are safe to pass to autosave timers.
func (cv *Canvas) cachedNotesIndex() map[string]noteops.NoteSummary {
	return cv.cachedNotesIndexVersioned(0)
}

func (cv *Canvas) cachedNotesIndexVersioned(notesVersion uint64) map[string]noteops.NoteSummary {
	if cv.deps.ListNotes == nil {
		return nil
	}
	list := cv.deps.ListNotes()
	if len(list) == 0 {
		cv.notesCacheMu.Lock()
		cv.notesByID = nil
		cv.notesByIDLen = 0
		cv.notesByIDStamp = 0
		cv.notesByIDVersion = notesVersion
		cv.notesCacheMu.Unlock()
		return nil
	}
	if notesVersion != 0 {
		cv.notesCacheMu.Lock()
		if cv.notesByID != nil && cv.notesByIDVersion == notesVersion && cv.notesByIDLen == len(list) {
			cached := cv.notesByID
			cv.notesCacheMu.Unlock()
			return cached
		}
		cv.notesCacheMu.Unlock()
	}
	stamp := noteSummaryListStamp(list)

	cv.notesCacheMu.Lock()
	if cv.notesByID != nil && cv.notesByIDLen == len(list) && cv.notesByIDStamp == stamp {
		if notesVersion != 0 {
			cv.notesByIDVersion = notesVersion
		}
		cached := cv.notesByID
		cv.notesCacheMu.Unlock()
		return cached
	}
	cv.notesCacheMu.Unlock()

	m := make(map[string]noteops.NoteSummary, len(list))
	for i := range list {
		m[list[i].ID] = list[i]
	}
	cv.notesCacheMu.Lock()
	cv.notesByID = m
	cv.notesByIDLen = len(list)
	cv.notesByIDStamp = stamp
	cv.notesByIDVersion = notesVersion
	cv.notesCacheMu.Unlock()
	return m
}

func buildNotesIndex(deps contracts.WhiteboardDeps) map[string]noteops.NoteSummary {
	if deps.ListNotes == nil {
		return nil
	}
	list := deps.ListNotes()
	if len(list) == 0 {
		return nil
	}
	m := make(map[string]noteops.NoteSummary, len(list))
	for _, n := range list {
		m[n.ID] = n
	}
	return m
}

// Keep unused model import referenced for Whiteboard load signature documentation clarity.
var _ *model.Whiteboard

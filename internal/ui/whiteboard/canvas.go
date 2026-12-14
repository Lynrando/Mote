package whiteboard

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const autosaveDebounceMs = 600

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

	mu                   sync.Mutex
	saveMu               sync.Mutex
	wbID                 string
	title                string
	loadedID             string
	loading              bool
	loadErr              string
	saveErr              string
	saveErrBoardID       string
	dirty                bool
	saveTimer            *time.Timer
	saveGen              uint64
	autosaveDelay        time.Duration
	pendingSnap          *saveSnapshot
	asyncSaveQueue       []*saveSnapshot
	asyncSaveRunning     bool
	asyncSaveIdleCh      chan struct{}
	asyncFlushNotes      bool
	zoomSettleTimer      *time.Timer
	onError              func(title, detail string)
	onToastInfo          func(msg string)
	onToastUndo          func(msg, undoLabel string, undo func())
	onPresentationChange func(active bool)
	lastDark             bool
	expandedNotes        map[string]*expandedNoteCache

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
	pres                 presentationState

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
	wasPresenting := cv.pres.active
	savedTool := cv.pres.savedTool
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
	cv.pres = presentationState{}
	if wasPresenting {
		if savedTool == "" {
			savedTool = ToolSelect
		}
		cv.tool = savedTool
	}
	cv.lastZoomAt = time.Time{}
	if len(cv.expandedBodyHeld) > 0 {
		clear(cv.expandedBodyHeld)
	}
	cv.stopZoomSettleTimer()
	if wasPresenting {
		cv.notifyPresentationChange(false)
	}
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

// SetOnPresentationChange registers an optional host callback invoked whenever
// Frame Presentation Mode transitions between inactive and active (e.g., so the
// host shell can hide topbar, sidebar, and split chrome for full-window immersion).
func (cv *Canvas) SetOnPresentationChange(fn func(active bool)) {
	cv.mu.Lock()
	cv.onPresentationChange = fn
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
	return cv.pres.active ||
		cv.picker.open ||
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

func (cv *Canvas) notifyPresentationChange(active bool) {
	cv.mu.Lock()
	fn := cv.onPresentationChange
	cv.mu.Unlock()
	if fn != nil {
		fn(active)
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
	if cv.pres.active {
		if frames := cv.OrderedFrames(); len(frames) == 0 {
			cv.pres.savedVP = cv.scene.Viewport
			cv.ExitPresentation()
			cv.vpSnapPending = true
			cv.displayVP = cv.scene.Viewport
		} else {
			cv.syncPresentationIndex(frames)
			cv.focusPresentationFrame(frames[cv.pres.frameIdx])
		}
	}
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
	if cv.pres.active {
		if frames := cv.OrderedFrames(); len(frames) == 0 {
			cv.pres.savedVP = cv.scene.Viewport
			cv.ExitPresentation()
			cv.vpSnapPending = true
			cv.displayVP = cv.scene.Viewport
		} else {
			cv.syncPresentationIndex(frames)
			cv.focusPresentationFrame(frames[cv.pres.frameIdx])
		}
	}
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
		if cv.pres.active {
			cv.ExitPresentation()
		}
		cv.renderEmbeddedPreview(c, props, pal, notesByID, loadErr)
		return
	}

	if loadErr != "" {
		if cv.pres.active {
			cv.ExitPresentation()
		}
		root := ui.Box(c.Key("wb-root-" + props.WhiteboardID)).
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

	if cv.pres.active && !cv.sceneHasFrames {
		cv.ExitPresentation()
	}

	// Clear stale NoteCard inline rename state before computing spaceHeld or window shortcuts.
	effectiveReadOnly := props.ReadOnly || cv.pres.active
	cv.pruneCardTitleEdit(effectiveReadOnly)

	// Track spacebar hold state for temporary hand panning (suppressed in Presentation Mode where Space advances slides).
	cv.spaceHeld = !cv.pres.active && c.KeyDown(ui.KeySpace) && cv.inlineEdit == nil && cv.editingCardTitleElID == "" && !cv.picker.open && !cv.helpOpen && !c.FocusTakesText()

	// Process keyboard shortcuts when no text input or modal holds focus.
	cv.handleWindowShortcuts(c, props.ReadOnly)

	// Root stack: canvas drop layers + GPU surface as first sibling, floating interactive overlays as subsequent siblings!
	root := ui.Box(c.Key("wb-root-" + props.WhiteboardID)).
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
		dropTarget := ui.Box(c.Key("wb-drop-target")).
			Absolute().Left(0).Top(0).Right(0).Bottom(0)

		var dragOverLabel string
		if !effectiveReadOnly {
			if folderPayload, ok := ui.DragOver[state.DragFolderPayload](dropTarget); ok {
				name := strings.TrimSpace(folderPayload.Name)
				if name == "" {
					name = "Folder"
				}
				dragOverLabel = fmt.Sprintf("Drop to attach folder \"%s\" as frame", truncateRunes(name, 18))
			}
			if folderPayload, ok := ui.Drop[state.DragFolderPayload](dropTarget); ok {
				dropPt := cv.currentDropLocalPoint(dropTarget)
				cv.handleDropFolder(folderPayload, dropPt)
			}
			if notePayload, ok := ui.DragOver[state.DragNotePayload](dropTarget); ok {
				title := strings.TrimSpace(notePayload.Title)
				if title == "" {
					title = "Untitled"
				}
				dragOverLabel = fmt.Sprintf("Drop to attach note \"%s\"", truncateRunes(title, 20))
			}
			if notePayload, ok := ui.Drop[state.DragNotePayload](dropTarget); ok {
				dropPt := cv.currentDropLocalPoint(dropTarget)
				cv.handleDropNote(notePayload, dropPt)
			}
		}

		dropTarget.Children(func() {
			// --- Layer 1: GPU Canvas Surface (owns pointer/wheel/pinch/file-drop) ---
			surface := ui.Box(c.Key("wb-surface")).
				Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Focusable().
				FocusRing(false).
				Cursor(cv.currentCanvasCursor()).
				HandleInput(func(ev ui.InputEvent) bool {
					return cv.handleCanvasInput(ev)
				})

			// Handle Finder image file drops.
			if !effectiveReadOnly {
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
				if cv.pres.active && (r.W != cv.pres.focusedW || r.H != cv.pres.focusedH) {
					cv.refreshPresentationViewportForResize()
				}
				p.Clip(r, 0, func() {
					drawDotGrid(p, r, drawVP, pal)
					cv.ensureSceneMeta()
					interactive := !effectiveReadOnly
					var byID map[string]*Element
					if (interactive && len(cv.selected) > 0) || cv.sceneHasConnectors {
						byID = cv.cachedElementsPtrByID()
					}
					sel := cv.selected
					if cv.pres.active {
						sel = nil
					}
					cv.penCache.sceneVersion = cv.sceneVersion
					drawSceneContentsCached(
						p, r, cv.scene, drawVP, pal, cv.deps, notesByID,
						byID, cv.cachedSpatialGrid(byID), cv.sceneHasFrames, &cv.penCache,
						sel, cv.drag, cv.guides, interactive,
					)
					if !cv.pres.active && cv.hoverAnchor != nil && (cv.tool == ToolArrow || cv.tool == ToolLine ||
						(cv.drag != nil && (cv.drag.mode == dragCreateConnector || cv.drag.mode == dragConnectorEndpoint))) {
						drawAnchorHighlight(p, r, drawVP, *cv.hoverAnchor, pal)
					}
				})
			})
		})

		// --- Layer 1b: Calm empty-state guidance on blank interactive canvas (click-through) ---
		if len(cv.scene.Elements) == 0 && !effectiveReadOnly && cv.drag == nil && cv.inlineEdit == nil && dragOverLabel == "" {
			ui.Column(c.Key("wb-empty-hint")).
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
		cv.renderExpandedNoteCards(c, notesByID, effectiveReadOnly)
		if cv.pres.active {
			cv.renderPresentationPill(c)
			if cv.pres.active {
				return
			}
		}
		cv.renderTopSelectionHandles(c, pal, props.ReadOnly)

		// --- Layer 4: Inline Text Editor Overlay (pure ui.TextAreaBase with full CJK IME support) ---
		cv.renderInlineTextEditor(c, pal)

		// --- Layer 5: Minimalist Floating Chrome (siblings -> 0 click-through to canvas!) ---
		cv.renderSaveErrorChip(c, props.ReadOnly)
		cv.renderTopRightBar(c, props.ReadOnly)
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

	card := ui.Box(c.Key("wb-embedded-" + props.WhiteboardID)).
		FillWidth().
		Height(h).
		Radius(design.SurfaceRadiusCard()).
		Clip()

	card.Children(func() {
		if loadErr != "" {
			ui.Column(c.Key("wb-embedded-error-"+props.WhiteboardID)).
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
	ui.Column(c.Key("wb-load-error")).
		Absolute().Left(0).Top(0).Right(0).Bottom(0).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Padding(24).
		Children(func() {
			card := ui.Column(c.Key("wb-load-error-card")).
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
	ui.Row(c.Key("wb-save-error-wrap")).
		Absolute().
		Top(design.SurfaceHeaderBottom() + 10).
		Left(16).
		Right(16).
		Justify(ui.Center).
		PassThrough().
		ZIndex(29).
		Children(func() {
			chip := ui.Row(c.Key("wb-save-error-chip")).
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
	ui.Box(c.Key("wb-dragover-hint")).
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

// --- Style and Layer Order Mutations ---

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

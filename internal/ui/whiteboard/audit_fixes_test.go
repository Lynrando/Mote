package whiteboard

import (
	"encoding/json"
	"errors"
	"image/color"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func contrastRatio(fg, bg ui.Color) float64 {
	l1 := RelativeLuminance(fg)
	l2 := RelativeLuminance(bg)
	if l2 > l1 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func TestParseSceneStrictAndCorruptAutosaveLock(t *testing.T) {
	// Empty, whitespace, and JSON null resolve to DefaultScene without error.
	for _, raw := range [][]byte{nil, []byte(""), []byte("   \n\t "), []byte("null")} {
		sc, err := ParseSceneStrict(raw)
		if err != nil {
			t.Fatalf("ParseSceneStrict(%q) returned unexpected error: %v", string(raw), err)
		}
		if sc.Version != SceneVersion || len(sc.Elements) != 0 {
			t.Fatalf("ParseSceneStrict(%q) = %+v, want empty default scene", string(raw), sc)
		}
	}

	// Malformed JSON, non-object root, and non-array elements MUST fail strictly.
	for _, raw := range [][]byte{
		[]byte("{corrupt"),
		[]byte("[]"),
		[]byte(`"oops"`),
		[]byte("42"),
		[]byte(`{"version":1,"elements":"not-an-array"}`),
	} {
		if _, err := ParseSceneStrict(raw); err == nil {
			t.Fatalf("ParseSceneStrict(%q) succeeded, expected error", string(raw))
		}
	}

	// ensureWhiteboardLoaded locks autosave and FlushSave when SceneJSON is malformed.
	var saveCalls atomic.Int32
	var loadErrReports atomic.Int32
	cv := New(contracts.WhiteboardDeps{
		LoadWhiteboard: func(id string) (*model.Whiteboard, error) {
			return &model.Whiteboard{ID: id, Title: "Broken", SceneJSON: json.RawMessage(`{"version":1, broken}`)}, nil
		},
		SaveWhiteboard: func(string, contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			saveCalls.Add(1)
			return &model.Whiteboard{}, nil
		},
	})
	cv.autosaveDelay = 10 * time.Millisecond
	cv.SetOnError(func(string, string) { loadErrReports.Add(1) })

	cv.ensureWhiteboardLoaded("wb-corrupt")
	if cv.LoadError() == "" {
		t.Fatal("expected non-empty LoadError for malformed SceneJSON")
	}
	if loadErrReports.Load() != 1 {
		t.Fatalf("expected 1 error report on corrupt load, got %d", loadErrReports.Load())
	}

	cv.scene.Elements = append(cv.scene.Elements, Element{ID: "r1", Type: ElementRect, Width: 80, Height: 60})
	cv.markDirty()
	if cv.Dirty() {
		t.Fatal("expected markDirty to remain locked (dirty=false) while loadErr is set")
	}
	if err := cv.FlushSave(); err != nil {
		t.Fatalf("expected locked FlushSave to no-op without overwriting, got %v", err)
	}
	time.Sleep(35 * time.Millisecond)
	if saveCalls.Load() != 0 {
		t.Fatalf("expected 0 SaveWhiteboard calls for corrupt canvas, got %d", saveCalls.Load())
	}
}

func TestFlushSaveErrorOwnershipNotePropagationAndSerialization(t *testing.T) {
	// 1. FlushSave propagates expanded note save failures and does NOT duplicate via onError.
	var reported atomic.Int32
	noteErr := errors.New("note write denied")
	cv := New(contracts.WhiteboardDeps{
		SaveNoteJSON: func(string, json.RawMessage) error {
			return noteErr
		},
	})
	cv.SetOnError(func(string, string) { reported.Add(1) })
	cv.LoadScene("wb-note-err", DefaultScene())
	cv.mu.Lock()
	cv.expandedNotes["n1"] = &expandedNoteCache{
		noteID:      "n1",
		loaded:      true,
		dirty:       true,
		pendingJSON: json.RawMessage(`{"type":"doc"}`),
	}
	cv.mu.Unlock()

	if err := cv.FlushSave(); !errors.Is(err, noteErr) {
		t.Fatalf("expected FlushSave to return expanded note error, got %v", err)
	}
	if reported.Load() != 0 {
		t.Fatalf("expected FlushSave not to call onError directly, got %d calls", reported.Load())
	}
	if !strings.Contains(cv.SaveError(), "note write denied") {
		t.Fatalf("expected SaveError to record note failure, got %q", cv.SaveError())
	}

	// 2. Scene save failures serialize under saveMu and only surface inline retry for active board.
	var inFlight atomic.Int32
	var maxConcurrent atomic.Int32
	var failSave atomic.Bool
	failSave.Store(true)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	cv2 := New(contracts.WhiteboardDeps{
		SaveWhiteboard: func(id string, _ contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			inFlight.Add(-1)
			if failSave.Load() {
				return nil, errors.New("busy")
			}
			return &model.Whiteboard{ID: id}, nil
		},
	})
	cv2.autosaveDelay = 5 * time.Millisecond
	cv2.LoadScene("wb-serial", DefaultScene())
	cv2.markDirty()
	<-started

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = cv2.FlushSave()
	}()
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()
	if maxConcurrent.Load() > 1 {
		t.Fatalf("expected serialized SaveWhiteboard calls, observed max concurrency %d", maxConcurrent.Load())
	}

	// Inline retry chip renders when active board has saveErr and disappears once retry succeeds.
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv2.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-serial"})
		})
	}, 900, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	if !tt.HasText("Couldn't save changes") {
		t.Fatalf("expected inline save-error chip; texts=%v", tt.Texts())
	}
	failSave.Store(false)
	retryBtn, ok := tt.Access("Retry")
	if !ok {
		t.Fatalf("expected Retry button on inline save-error chip; access=%+v", tt.AccessAll())
	}
	tt.ClickAt(retryBtn.Bounds.X+retryBtn.Bounds.W*0.5, retryBtn.Bounds.Y+retryBtn.Bounds.H*0.5)
	tt.Frame()
	if cv2.SaveError() != "" || tt.HasText("Couldn't save changes") {
		t.Fatalf("expected Retry to clear saveErr; saveErr=%q", cv2.SaveError())
	}
}

func TestInlineEditRemovalPreservesAsyncUploadAndLockNoPanic(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-inline", DefaultScene())

	// Insert new inline text at index 0, then simulate an async uploaded image appended at index 1.
	cv.createTextAndStartEdit(Point{X: 100, Y: 100})
	newTextID := cv.inlineEdit.elementID
	imgEl := Element{ID: "img-async", Type: ElementImage, X: 300, Y: 120, Width: 120, Height: 90, SHA256: "abc123"}
	cv.scene.Elements = append(cv.scene.Elements, imgEl)
	cv.bumpSceneVersion()
	cv.selected = map[string]bool{newTextID: true, imgEl.ID: true}

	// Must NOT panic with index out of range and MUST keep the async uploaded image element.
	cv.toggleLockSelected()
	if cv.inlineEdit != nil {
		t.Fatal("expected inlineEdit to be cleared when locking selected elements")
	}
	if len(cv.scene.Elements) != 1 || cv.scene.Elements[0].ID != "img-async" {
		t.Fatalf("expected only async image to remain after locking new empty text, got %+v", cv.scene.Elements)
	}
	if !cv.scene.Elements[0].Locked {
		t.Fatal("expected remaining selected async image to be locked")
	}

	// Empty commit on a new text element also preserves concurrent async uploads.
	cv.createTextAndStartEdit(Point{X: 160, Y: 160})
	cv.scene.Elements = append(cv.scene.Elements, Element{ID: "img-async-2", Type: ElementImage, Width: 60, Height: 60, SHA256: "def456"})
	cv.inlineEdit.value = "   "
	cv.commitInlineEdit()
	if cv.findElementIndex("img-async-2") < 0 {
		t.Fatal("expected empty-text commit not to discard async uploaded image")
	}
}

func TestDragCreateToolSnapshotAndShortcutIsolation(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-drag-iso", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "existing", Type: ElementRect, X: 20, Y: 20, Width: 80, Height: 60},
		},
	})

	// 1. Snapshot createTool for shapes: even if cv.tool mutates mid-drag to ToolHand, finishDrag writes ElementRect.
	cv.SetTool(ToolRect)
	cv.handlePrimaryPointerDown(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0}, Point{X: 200, Y: 200}, Point{X: 200, Y: 200})
	cv.updateDrag(ui.InputEvent{Kind: ui.InputPointerMove}, Point{X: 320, Y: 280}, Point{X: 320, Y: 280})
	cv.tool = ToolHand
	cv.finishDrag(Point{X: 320, Y: 280}, Point{X: 320, Y: 280})
	if len(cv.scene.Elements) != 2 || cv.scene.Elements[1].Type != ElementRect {
		t.Fatalf("expected ElementRect from snapshotted createTool, got %+v", cv.scene.Elements)
	}

	// 2. Snapshot createTool for connectors: starting with ToolLine ignores mid-drag mutation to ToolArrow.
	cv.SetTool(ToolLine)
	cv.handlePrimaryPointerDown(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0}, Point{X: 400, Y: 200}, Point{X: 400, Y: 200})
	cv.updateDrag(ui.InputEvent{Kind: ui.InputPointerMove}, Point{X: 520, Y: 260}, Point{X: 520, Y: 260})
	cv.tool = ToolArrow
	cv.finishDrag(Point{X: 520, Y: 260}, Point{X: 520, Y: 260})
	if len(cv.scene.Elements) != 3 || cv.scene.Elements[2].Type != ElementLine {
		t.Fatalf("expected ElementLine from snapshotted createTool, got %+v", cv.scene.Elements)
	}

	// 3. Window shortcuts are suppressed during active drag and open popovers (only Esc dismisses).
	var outerBackspaceHit bool
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-drag-iso"})
			if c.Shortcut(0, ui.KeyBackspace) {
				outerBackspaceHit = true
			}
		})
	}, 900, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	cv.selected = map[string]bool{}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if !outerBackspaceHit {
		t.Fatal("expected Backspace not to be consumed by canvas when selection is empty")
	}

	cv.SetTool(ToolRect)
	cv.selected = map[string]bool{"existing": true}
	cv.shapesMenuOpen = true
	tt.Key(0, ui.KeyH)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if cv.tool != ToolRect || len(cv.scene.Elements) != 3 || !cv.shapesMenuOpen {
		t.Fatalf("expected shortcuts blocked while shapesMenuOpen; tool=%s count=%d open=%v", cv.tool, len(cv.scene.Elements), cv.shapesMenuOpen)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.shapesMenuOpen {
		t.Fatal("expected Esc to dismiss shapesMenuOpen")
	}

	cv.handlePrimaryPointerDown(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0}, Point{X: 220, Y: 220}, Point{X: 220, Y: 220})
	tt.Key(0, ui.KeyH)
	tt.Frame()
	if cv.tool != ToolRect || cv.drag == nil {
		t.Fatalf("expected tool-switch blocked during active drag; tool=%s drag=%v", cv.tool, cv.drag)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.drag != nil {
		t.Fatal("expected Esc to cancel active drag")
	}
}

func TestLightTextContrastAndBidirectionalFillResolution(t *testing.T) {
	light := PaletteFor(false)
	dark := PaletteFor(true)
	white := ui.Hex("#ffffff")

	green := light.ResolveTextColor("#10b981")
	amber := light.ResolveTextColor("#d97706")
	if cr := contrastRatio(green, white); cr < 4.5 {
		t.Fatalf("expected Light ElementText Green contrast >= 4.5:1, got %.2f (%s)", cr, ColorToHex(green))
	}
	if cr := contrastRatio(amber, white); cr < 4.5 {
		t.Fatalf("expected Light ElementText Amber contrast >= 4.5:1, got %.2f (%s)", cr, ColorToHex(amber))
	}
	for _, sw := range light.Strokes {
		col := light.ResolveTextColor(sw.Name)
		if cr := contrastRatio(col, white); cr < 4.5 {
			t.Fatalf("expected Light ElementText %s contrast >= 4.5:1, got %.2f (%s)", sw.Label, cr, ColorToHex(col))
		}
	}

	// Bidirectional preset fill mapping across themes.
	if got, want := dark.ResolveFill("#edf3ff"), dark.ResolveFill("tint-blue"); got != want {
		t.Fatalf("expected dark ResolveFill(#edf3ff) == tint-blue (%v), got %v", want, got)
	}
	if got, want := light.ResolveFill("#1e2c44"), light.ResolveFill("tint-blue"); got != want {
		t.Fatalf("expected light ResolveFill(#1e2c44) == tint-blue (%v), got %v", want, got)
	}

	// Custom opaque fill luminance contrast helper.
	onWhite := dark.ResolveShapeTextColor("#fef08a", ui.Hex("#fef08a"))
	if contrastRatio(onWhite, ui.Hex("#fef08a")) < 4.5 {
		t.Fatalf("expected dark foreground text on custom pale yellow fill, got %s", ColorToHex(onWhite))
	}
	onNavy := light.ResolveShapeTextColor("#0f172a", ui.Hex("#0f172a"))
	if contrastRatio(onNavy, ui.Hex("#0f172a")) < 4.5 {
		t.Fatalf("expected light foreground text on custom navy fill, got %s", ColorToHex(onNavy))
	}
}

func TestAxisIndependentSnappingAnchoredResizeAndEmptyCanvasClick(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-snap", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "anchor", Type: ElementRect, X: 103, Y: 300, Width: 80, Height: 60},
			{ID: "mover", Type: ElementRect, X: 100, Y: 100, Width: 80, Height: 60},
		},
	})
	cv.selected = map[string]bool{"mover": true}
	cv.drag = &activeDrag{
		mode:       dragMove,
		startWorld: Point{X: 120, Y: 120},
		origElems:  map[string]Element{"mover": cv.scene.Elements[1]},
		moveIDs:    map[string]bool{"mover": true},
		snapshot:   CloneScene(cv.scene),
	}
	// Move near anchor X=103 (vertical guide triggers on X) while Y=107 has no guide -> Y must still snap to grid 112.
	cv.updateDrag(ui.InputEvent{Kind: ui.InputPointerMove}, Point{X: 122, Y: 127}, Point{X: 122, Y: 127})
	mover := cv.scene.Elements[1]
	if mover.X != 103 {
		t.Fatalf("expected X to align to vertical guide 103, got %.1f", mover.X)
	}
	if mover.Y != 112 {
		t.Fatalf("expected Y to independently snap to grid 112 while X used guide, got %.1f", mover.Y)
	}
	cv.drag = nil

	// NW resize with non-grid right/bottom edges keeps opposite S/E anchor fixed.
	orig := RectBounds{X: 100, Y: 100, Width: 105, Height: 87}
	cv.scene.Elements[1].X = orig.X
	cv.scene.Elements[1].Y = orig.Y
	cv.scene.Elements[1].Width = orig.Width
	cv.scene.Elements[1].Height = orig.Height
	cv.drag = &activeDrag{
		mode:       dragResize,
		elementID:  "mover",
		handle:     HandleNW,
		startWorld: Point{X: 100, Y: 100},
		origBounds: orig,
		snapshot:   CloneScene(cv.scene),
	}
	cv.updateDrag(ui.InputEvent{Kind: ui.InputPointerMove}, Point{X: 83, Y: 79}, Point{X: 83, Y: 79})
	resized := cv.scene.Elements[1]
	if math.Abs((resized.X+resized.Width)-(orig.X+orig.Width)) > 1e-6 {
		t.Fatalf("expected right anchor edge %.1f fixed during NW resize, got %.1f", orig.X+orig.Width, resized.X+resized.Width)
	}
	if math.Abs((resized.Y+resized.Height)-(orig.Y+orig.Height)) > 1e-6 {
		t.Fatalf("expected bottom anchor edge %.1f fixed during NW resize, got %.1f", orig.Y+orig.Height, resized.Y+resized.Height)
	}

	// Single zero-displacement click on empty editable canvas enters inline text edit immediately.
	cv.LoadScene("wb-empty-click", DefaultScene())
	cv.handlePrimaryPointerDown(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 1}, Point{X: 240, Y: 220}, Point{X: 240, Y: 220})
	cv.finishDrag(Point{X: 240, Y: 220}, Point{X: 240, Y: 220})
	if cv.inlineEdit == nil || len(cv.scene.Elements) != 1 || cv.scene.Elements[0].Type != ElementText {
		t.Fatalf("expected single click on empty canvas to create and edit text; inlineEdit=%v elems=%+v", cv.inlineEdit, cv.scene.Elements)
	}
}

func TestClipboardSyncImagePasteNoOpHistoryAndToasts(t *testing.T) {
	pngBytes := makeTestPNGBytes(t, 20, 12, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	var infoMsgs []string
	var undoMsgs []string
	var lastUndo func()
	cv := New(contracts.WhiteboardDeps{
		UploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			w, h := 200, 120
			return &contracts.UploadedBlob{SHA256: "clipsha", Width: &w, Height: &h}, nil
		},
	})
	cv.SetOnToastInfo(func(msg string) { infoMsgs = append(infoMsgs, msg) })
	cv.SetOnToastUndo(func(msg, _ string, undo func()) {
		undoMsgs = append(undoMsgs, msg)
		lastUndo = undo
	})
	cv.LoadScene("wb-clip", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "r1", Type: ElementRect, X: 80, Y: 80, Width: 100, Height: 60, StrokeColor: "ink", FillColor: "transparent", StrokeWidth: 2, StrokeStyle: StrokeSolid, Opacity: 1, Text: "Box"},
		},
	})
	cv.selected = map[string]bool{"r1": true}

	// No-op style and z-order mutations must NOT push empty undo steps.
	cv.applyStrokeColor("ink")
	cv.applyFillColor("transparent")
	cv.applyStrokeWidth(2)
	cv.applyStrokeStyle(StrokeSolid)
	cv.applyOpacity(1)
	cv.bringSelectedToFront()
	cv.sendSelectedToBack()
	if cv.CanUndo() {
		t.Fatal("expected no-op style and z-order operations not to push history")
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-clip"})
		})
	}, 900, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	// Cmd+C emits info toast; pasting twice progresses offset (24, 48).
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	if len(infoMsgs) != 1 {
		t.Fatalf("expected 1 copy info toast, got %v", infoMsgs)
	}
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if len(cv.scene.Elements) != 3 {
		t.Fatalf("expected 3 elements after two pastes, got %d", len(cv.scene.Elements))
	}
	if cv.scene.Elements[1].X != 104 || cv.scene.Elements[2].X != 128 {
		t.Fatalf("expected stepped paste offsets 104 and 128, got %.1f and %.1f", cv.scene.Elements[1].X, cv.scene.Elements[2].X)
	}

	// External clipboard text replaces internal element paste instead of staying trapped.
	multiline := "Line one\nLine two\nLine three\nLine four\nLine five"
	tt.SetClipboard(multiline)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	pastedText := cv.scene.Elements[len(cv.scene.Elements)-1]
	if pastedText.Type != ElementText || pastedText.Text != multiline {
		t.Fatalf("expected newer external text paste, got %+v", pastedText)
	}
	if pastedText.Height <= 64 {
		t.Fatalf("expected multi-line pasted text height > 64, got %.1f", pastedText.Height)
	}

	// Clipboard PNG pastes as ElementImage via UploadBlob.
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	pastedImg := cv.scene.Elements[len(cv.scene.Elements)-1]
	if pastedImg.Type != ElementImage || pastedImg.SHA256 != "clipsha" {
		t.Fatalf("expected clipboard PNG pasted as ElementImage, got %+v", pastedImg)
	}

	// Delete triggers undo toast callback that restores the deleted item.
	countBefore := len(cv.scene.Elements)
	cv.deleteSelected()
	if len(undoMsgs) != 1 || lastUndo == nil || len(cv.scene.Elements) != countBefore-1 {
		t.Fatalf("expected delete undo toast and removal; msgs=%v count=%d", undoMsgs, len(cv.scene.Elements))
	}
	lastUndo()
	if len(cv.scene.Elements) != countBefore {
		t.Fatalf("expected undo toast callback to restore element count %d, got %d", countBefore, len(cv.scene.Elements))
	}
}

func TestChromeClampingZoomDisableSnapToggleAndSVGFonts(t *testing.T) {
	var openedID string
	cv := New(contracts.WhiteboardDeps{
		OpenNote: func(id string) { openedID = id },
	})
	cv.LoadScene("wb-chrome", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: MinZoom},
		Elements: []Element{
			{ID: "nc1", Type: ElementNoteCard, NoteID: "n1", Title: "Spec", X: 120, Y: 120, Width: NoteCardCompactWidth, Height: NoteCardCompactHeight, DisplayMode: NoteCardCompact},
		},
	})
	cv.shapesMenuOpen = true
	cv.selected = map[string]bool{"nc1": true}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-chrome"})
		})
	}, 580, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	// Zoom out disabled at MinZoom; Zoom in disabled at MaxZoom.
	zoomOut, ok := tt.Access("Zoom out")
	if !ok || !zoomOut.Disabled {
		t.Fatalf("expected Zoom out disabled at MinZoom; found=%v acc=%+v", ok, zoomOut)
	}
	cv.scene.Viewport.Zoom = MaxZoom
	tt.Frame()
	zoomIn, ok := tt.Access("Zoom in")
	if !ok || !zoomIn.Disabled {
		t.Fatalf("expected Zoom in disabled at MaxZoom; found=%v acc=%+v", ok, zoomIn)
	}
	cv.scene.Viewport.Zoom = 1.0
	tt.Frame()

	if _, dupOpen := tt.Access("Open note"); dupOpen {
		t.Fatal("expected compact NoteCard selection mini-bar to omit duplicate 'Open note' button")
	}
	openR := compactNoteCardOpenRect(cv.scene.Elements[0])
	openScr := WorldToScreen(Point{X: openR.X + openR.Width*0.5, Y: openR.Y + openR.Height*0.5}, cv.scene.Viewport)
	tt.ClickAt(float32(openScr.X), float32(openScr.Y))
	tt.Frame()
	if openedID != "n1" {
		t.Fatalf("expected compact NoteCard top-right open icon to open 'n1', got %q", openedID)
	}
	cv.shapesMenuOpen = true
	tt.Frame()
	frameBtn, ok := tt.Access("Frame")
	if !ok {
		t.Fatal("expected Frame button inside open wb-shapes-popover")
	}
	if frameBtn.Bounds.X+frameBtn.Bounds.W > 580-12 {
		t.Fatalf("expected wb-shapes-popover clamped inside 580pt canvas right inset, got Frame right=%.1f", frameBtn.Bounds.X+frameBtn.Bounds.W)
	}

	snapBtn, ok := tt.Access("Snap to grid")
	if !ok {
		t.Fatal("expected Snap to grid toggle inside zoom pill")
	}
	if !cv.GridSnap() {
		t.Fatal("expected gridSnap true initially")
	}
	tt.ClickAt(snapBtn.Bounds.X+snapBtn.Bounds.W*0.5, snapBtn.Bounds.Y+snapBtn.Bounds.H*0.5)
	tt.Frame()
	if cv.GridSnap() {
		t.Fatal("expected clicking Snap to grid toggle to disable gridSnap")
	}

	// Context menu top edge is clamped below floating header bar.
	cv.shapesMenuOpen = false
	cv.openContextMenu(Point{X: 120, Y: 10}, "nc1")
	tt.Frame()
	copyItem, ok := tt.Access("Copy")
	if !ok {
		t.Fatal("expected Copy entry in element context menu")
	}
	if copyItem.Bounds.Y < design.SurfaceHeaderBottom()+8 {
		t.Fatalf("expected context menu top >= %.1f, got Copy row Y=%.1f", design.SurfaceHeaderBottom()+8, copyItem.Bounds.Y)
	}

	// SVG export includes cross-platform CJK fallback fonts.
	svg := cv.ExportSVG()
	for _, fam := range []string{"Segoe UI", "PingFang SC", "Microsoft YaHei UI", "Noto Sans CJK SC"} {
		if !strings.Contains(svg, fam) {
			t.Fatalf("expected SVG export font stack to include %q", fam)
		}
	}
}

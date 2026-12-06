package whiteboard

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestP012InlineEditClickAwayCommitsTypedTextWithoutMarquee(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-p012", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "rect_1",
				Type:        ElementRect,
				X:           120,
				Y:           120,
				Width:       180,
				Height:      80,
				StrokeColor: "ink",
				StrokeWidth: 2,
				Opacity:     1,
				Text:        "",
			},
		},
	})

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-p012"})
		})
	}, 1024, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	cv.startInlineEdit("rect_1")
	tt.Frame()
	if cv.inlineEdit == nil {
		t.Fatal("expected inlineEdit active")
	}

	// Press and type, then click blank canvas outside the inline editor box.
	// Notice we verify both that typed text is committed cleanly AND that the click-away
	// press does not start a marquee drag.
	tt.Type("Typed before click-away")
	tt.Press(780, 520)
	if cv.drag != nil {
		t.Fatalf("expected click-away during inline edit not to start drag/marquee, got mode=%v", cv.drag.mode)
	}
	tt.Move(860, 580)
	if cv.drag != nil {
		t.Fatalf("expected drag after click-away press to remain nil, got mode=%v", cv.drag.mode)
	}
	tt.Release(860, 580)
	tt.Frame()

	if cv.inlineEdit != nil {
		t.Fatal("expected inlineEdit to commit and close on canvas click-away")
	}
	if got := cv.Scene().Elements[0].Text; got != "Typed before click-away" {
		t.Fatalf("expected committed text %q, got %q", "Typed before click-away", got)
	}
	if !cv.Dirty() || !cv.CanUndo() {
		t.Fatalf("expected dirty=true and CanUndo=true after click-away commit; dirty=%v canUndo=%v", cv.Dirty(), cv.CanUndo())
	}

	// Verify direct handleCanvasInput(InputPointerDown) leaves inlineEdit intact for
	// renderInlineTextEditor to sync and returns true without starting a drag.
	cv.startInlineEdit("rect_1")
	cv.inlineEdit.value = "Pending draft"
	consumed := cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 760, Y: 500})
	if !consumed {
		t.Fatal("expected handleCanvasInput to consume InputPointerDown while inlineEdit is active")
	}
	if cv.inlineEdit == nil {
		t.Fatal("expected handleCanvasInput not to eagerly commit inlineEdit before TextAreaBase sync")
	}
	if cv.drag != nil {
		t.Fatalf("expected no drag started while inlineEdit active, got mode=%v", cv.drag.mode)
	}
}

func TestP123aSwitchWhiteboardFlushesEditsResetsTransientUIAndTagsUploads(t *testing.T) {
	var (
		mu            sync.Mutex
		savedBoards   = make(map[string]Scene)
		savedNoteJSON = make(map[string]string)
	)

	board1JSON, err := MarshalScene(Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "t1", Type: ElementText, X: 80, Y: 80, Width: 180, Height: 42, StrokeColor: "ink", Opacity: 1, Text: "Old"},
		},
	})
	if err != nil {
		t.Fatalf("marshal board1: %v", err)
	}
	board2JSON, err := MarshalScene(Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
	})
	if err != nil {
		t.Fatalf("marshal board2: %v", err)
	}

	boards := map[string]*model.Whiteboard{
		"wb-1": {ID: "wb-1", Title: "Board 1", SceneJSON: board1JSON},
		"wb-2": {ID: "wb-2", Title: "Board 2", SceneJSON: board2JSON},
	}

	cv := New(contracts.WhiteboardDeps{
		LoadWhiteboard: func(id string) (*model.Whiteboard, error) {
			return boards[id], nil
		},
		SaveWhiteboard: func(id string, payload contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			mu.Lock()
			savedBoards[id] = ParseScene(payload.SceneJSON)
			mu.Unlock()
			return boards[id], nil
		},
		SaveNoteJSON: func(noteID string, contentJSON json.RawMessage) error {
			mu.Lock()
			savedNoteJSON[noteID] = string(contentJSON)
			mu.Unlock()
			return nil
		},
		UploadBlob: func(filename, mime string, data []byte) (*contracts.UploadedBlob, error) {
			return &contracts.UploadedBlob{SHA256: "abc"}, nil
		},
	})

	// Load wb-1 cleanly (cv.dirty == false).
	cv.ensureWhiteboardLoaded("wb-1")
	if cv.Dirty() {
		t.Fatal("expected clean state right after initial load")
	}

	// Stage an uncommitted inline text edit + a dirty expanded note edit while cv.dirty is still false.
	cv.startInlineEdit("t1")
	cv.inlineEdit.value = "Flushed On Switch"
	cv.scheduleNoteJSONSave("note-exp", contracts.EditorChange{
		ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
	})
	if !cv.hasDirtyExpandedNotes() {
		t.Fatal("expected hasDirtyExpandedNotes() == true")
	}

	// Populate transient UI fields and a board-1 pending upload.
	cv.editingCardTitleElID = "nc-1"
	cv.cardTitleDraft = "Draft"
	cv.cardTitleOrig = "Orig"
	cv.cardTitleFocus = true
	cv.drag = &activeDrag{mode: dragMarquee}
	cv.cardDrag = &expandedCardDrag{elementID: "nc-1"}
	cv.ctxMenu = contextMenuState{open: true, elementID: "t1"}
	cv.noteCardMenuID = "nc-1"
	cv.shapesMenuOpen = true
	cv.picker.open = true
	cv.helpOpen = true
	cv.mu.Lock()
	cv.pendingUploads = append(cv.pendingUploads, pendingUpload{
		wbID: "wb-1",
		el:   Element{ID: "img-stale", Type: ElementImage, SHA256: "deadbeef"},
	})
	cv.mu.Unlock()

	// Switch to wb-2 -> must flush inline edit & dirty expanded note for wb-1, reset transient UI, drop stale upload.
	cv.ensureWhiteboardLoaded("wb-2")

	mu.Lock()
	s1, okBoard := savedBoards["wb-1"]
	nJSON, okNote := savedNoteJSON["note-exp"]
	mu.Unlock()
	if !okBoard || len(s1.Elements) != 1 || s1.Elements[0].Text != "Flushed On Switch" {
		t.Fatalf("expected wb-1 inline edit flushed on switch, ok=%v scene=%+v", okBoard, s1.Elements)
	}
	if !okNote || nJSON == "" {
		t.Fatalf("expected dirty expanded note flushed on switch, ok=%v json=%q", okNote, nJSON)
	}
	if cv.hasDirtyExpandedNotes() {
		t.Fatal("expected expanded note dirty flag cleared after flush")
	}
	if cv.inlineEdit != nil || cv.editingCardTitleElID != "" || cv.cardTitleDraft != "" || cv.cardTitleOrig != "" ||
		cv.cardTitleFocus || cv.drag != nil || cv.cardDrag != nil || cv.ctxMenu.open ||
		cv.noteCardMenuID != "" || cv.shapesMenuOpen || cv.picker.open || cv.helpOpen {
		t.Fatal("expected resetTransientUI() to clear all transient whiteboard UI state on board switch")
	}

	// Simulate an async upload finishing late for wb-1 while wb-2 is active.
	cv.mu.Lock()
	cv.pendingUploads = append(cv.pendingUploads,
		pendingUpload{wbID: "wb-1", el: Element{ID: "img-late-wb1", Type: ElementImage, SHA256: "111"}},
		pendingUpload{wbID: "wb-2", el: Element{ID: "img-wb2", Type: ElementImage, SHA256: "222"}},
	)
	cv.mu.Unlock()
	cv.drainPendingUploads()
	if len(cv.scene.Elements) != 1 || cv.scene.Elements[0].ID != "img-wb2" {
		t.Fatalf("expected only wb-2 upload applied to wb-2, got %+v", cv.scene.Elements)
	}

	// triggerImageInsert surfaces dialog errors and recovers panics via SetOnError.
	origDialog := openImageDialog
	defer func() { openImageDialog = origDialog }()

	errCh := make(chan string, 4)
	cv.SetOnError(func(title, detail string) {
		errCh <- title + ": " + detail
	})

	openImageDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		return nil, errors.New("picker unavailable")
	}
	cv.triggerImageInsert()
	select {
	case got := <-errCh:
		if got != "Failed to select image: picker unavailable" {
			t.Fatalf("unexpected dialog error: %q", got)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for triggerImageInsert error report")
	}

	openImageDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		panic("native dialog crashed")
	}
	cv.triggerImageInsert()
	select {
	case got := <-errCh:
		if got != "Failed to select image: native dialog crashed" {
			t.Fatalf("unexpected panic error: %q", got)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for triggerImageInsert panic recovery report")
	}
}

func TestP123bDoubleClickBlankCanvasEscLeavesNoOrphanAndSingleUndoStep(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-p123b", DefaultScene())

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-p123b"})
		})
	}, 1024, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Double-click blank canvas -> Esc removes empty draft with zero history push / dirty flag.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 2, X: 360, Y: 280})
	tt.Frame()
	if cv.inlineEdit == nil || !cv.inlineEdit.isNewText {
		t.Fatalf("expected double-click blank canvas to start new-text inline edit, got %+v", cv.inlineEdit)
	}
	if cv.Dirty() || cv.CanUndo() {
		t.Fatalf("expected uncommitted double-click text not to mark dirty or push undo yet; dirty=%v canUndo=%v", cv.Dirty(), cv.CanUndo())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.inlineEdit != nil {
		t.Fatal("expected Esc to close inline editor")
	}
	if len(cv.Scene().Elements) != 0 {
		t.Fatalf("expected 0 orphan elements after Esc, got %d", len(cv.Scene().Elements))
	}
	if cv.Dirty() || cv.CanUndo() {
		t.Fatalf("expected dirty=false and CanUndo=false after Esc; dirty=%v canUndo=%v", cv.Dirty(), cv.CanUndo())
	}

	// 2. Double-click blank canvas -> type text -> commit -> single Undo removes element cleanly.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 2, X: 360, Y: 280})
	tt.Frame()
	tt.Type("Hello Canvas")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if len(cv.Scene().Elements) != 1 || cv.Scene().Elements[0].Text != "Hello Canvas" {
		t.Fatalf("expected 1 committed text element 'Hello Canvas', got %+v", cv.Scene().Elements)
	}
	cv.Undo()
	if len(cv.Scene().Elements) != 0 {
		t.Fatalf("expected single Undo to remove double-clicked text element, got %d", len(cv.Scene().Elements))
	}
	if cv.CanUndo() {
		t.Fatal("expected no duplicate undo step remaining after single Undo")
	}
}

func TestP123cNoteCardRenameUntitledNoOpAndLockOrToolClearsState(t *testing.T) {
	renameCalls := 0
	invalidateCalls := 0
	notes := []noteops.NoteSummary{
		{ID: "note-untitled", Title: ""},
		{ID: "note-named", Title: "Architecture"},
	}

	cv := New(contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary { return notes },
		RenameNote: func(noteID, title string) error {
			renameCalls++
			return nil
		},
		Invalidate: func() {
			invalidateCalls++
		},
	})
	cv.LoadScene("wb-p123c", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "nc_untitled",
				Type:        ElementNoteCard,
				X:           80,
				Y:           80,
				Width:       NoteCardExpandedDefaultWidth,
				Height:      NoteCardExpandedDefaultHeight,
				NoteID:      "note-untitled",
				Title:       "Untitled", // Simulates fallback stored when attaching an untitled note.
				DisplayMode: NoteCardExpanded,
				Opacity:     1,
			},
			{
				ID:          "nc_named",
				Type:        ElementNoteCard,
				X:           520,
				Y:           80,
				Width:       NoteCardExpandedDefaultWidth,
				Height:      NoteCardExpandedDefaultHeight,
				NoteID:      "note-named",
				Title:       "Architecture",
				DisplayMode: NoteCardExpanded,
				Opacity:     1,
			},
		},
	})

	readOnly := false
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-p123c", ReadOnly: readOnly})
		})
	}, 1200, 760, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Clicking untitled card title prefills empty draft (not literal "Untitled"), and blur is a no-op.
	if err := tt.Click("Rename note: Untitled"); err != nil {
		t.Fatalf("click untitled card rename button: %v", err)
	}
	tt.Frame()
	if cv.editingCardTitleElID != "nc_untitled" {
		t.Fatalf("expected editingCardTitleElID='nc_untitled', got %q", cv.editingCardTitleElID)
	}
	if cv.cardTitleDraft != "" || cv.cardTitleOrig != "" {
		t.Fatalf("expected empty draft & orig for untitled note, got draft=%q orig=%q", cv.cardTitleDraft, cv.cardTitleOrig)
	}
	beforeInv := invalidateCalls
	cv.commitNoteCardTitleEdit("nc_untitled", "note-untitled")
	if renameCalls != 0 || cv.Dirty() || invalidateCalls != beforeInv {
		t.Fatalf("expected untitled blur to be a no-op; renameCalls=%d dirty=%v invalidateDelta=%d", renameCalls, cv.Dirty(), invalidateCalls-beforeInv)
	}

	// 2. Named card blurred with unchanged title is also a no-op.
	cv.startNoteCardTitleEdit("nc_named", "Architecture")
	beforeInv = invalidateCalls
	cv.cardTitleDraft = "  Architecture  "
	cv.commitNoteCardTitleEdit("nc_named", "note-named")
	if renameCalls != 0 || cv.Dirty() || invalidateCalls != beforeInv {
		t.Fatalf("expected unchanged rename to be a no-op; renameCalls=%d dirty=%v invalidateDelta=%d", renameCalls, cv.Dirty(), invalidateCalls-beforeInv)
	}

	// 3. Locking selected card clears editingCardTitleElID immediately.
	cv.startNoteCardTitleEdit("nc_named", "Architecture")
	cv.toggleLockSelected()
	if cv.editingCardTitleElID != "" {
		t.Fatalf("expected toggleLockSelected() to clear editingCardTitleElID, got %q", cv.editingCardTitleElID)
	}
	// Unlock back for next assertions.
	cv.toggleLockSelected()

	// 4. SetTool clears editingCardTitleElID immediately.
	cv.startNoteCardTitleEdit("nc_named", "Architecture")
	cv.SetTool(ToolRect)
	if cv.editingCardTitleElID != "" {
		t.Fatalf("expected SetTool() to clear editingCardTitleElID, got %q", cv.editingCardTitleElID)
	}

	// 5. Direct readOnly / locked / passThroughToCanvas transitions auto-clear editingCardTitleElID on render.
	cv.SetTool(ToolSelect)
	cv.startNoteCardTitleEdit("nc_named", "Architecture")
	readOnly = true
	tt.Frame()
	if cv.editingCardTitleElID != "" {
		t.Fatalf("expected readOnly frame to clear editingCardTitleElID, got %q", cv.editingCardTitleElID)
	}
	readOnly = false
	cv.startNoteCardTitleEdit("nc_named", "Architecture")
	cv.tool = ToolHand // direct mutation bypassing SetTool
	tt.Frame()
	if cv.editingCardTitleElID != "" {
		t.Fatalf("expected passThroughToCanvas frame to clear editingCardTitleElID, got %q", cv.editingCardTitleElID)
	}
}

func TestP123dNotePickerKeepsModalOpenAndReportsErrorOnCreateFailure(t *testing.T) {
	var (
		shouldFail = true
		errTitle   string
		errDetail  string
	)
	cv := New(contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary { return nil },
		CreateNoteForAttach: func(title string, folderID *string) (*noteops.NoteSummary, error) {
			if shouldFail {
				return nil, errors.New("disk full")
			}
			return &noteops.NoteSummary{ID: "note-created", Title: title}, nil
		},
	})
	cv.SetOnError(func(title, detail string) {
		errTitle = title
		errDetail = detail
	})
	cv.LoadScene("wb-p123d", DefaultScene())

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-p123d"})
		})
	}, 1024, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	cv.OpenNotePicker()
	cv.picker.query = "Sprint Notes"
	tt.Frame()

	// 1. Button click when CreateNoteForAttach fails -> reports error and keeps modal open.
	if err := tt.Click(`Create "Sprint Notes" & attach`); err != nil {
		t.Fatalf("click create & attach button: %v", err)
	}
	tt.Frame()
	if !cv.PickerOpen() {
		t.Fatal("expected NoteCardPickerModal to stay open when CreateNoteForAttach fails")
	}
	if errTitle != "Failed to create note" || errDetail != "disk full" {
		t.Fatalf("expected error ('Failed to create note', 'disk full'), got (%q, %q)", errTitle, errDetail)
	}
	if len(cv.Scene().Elements) != 0 {
		t.Fatalf("expected 0 attached elements on error, got %d", len(cv.Scene().Elements))
	}

	// 2. Pressing Enter when CreateNoteForAttach fails -> still reports error and stays open.
	errTitle, errDetail = "", ""
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !cv.PickerOpen() {
		t.Fatal("expected NoteCardPickerModal to stay open on Enter failure")
	}
	if errTitle != "Failed to create note" || errDetail != "disk full" {
		t.Fatalf("expected Enter error ('Failed to create note', 'disk full'), got (%q, %q)", errTitle, errDetail)
	}

	// 3. Once CreateNoteForAttach succeeds -> attaches note card and closes modal.
	shouldFail = false
	if err := tt.Click(`Create "Sprint Notes" & attach`); err != nil {
		t.Fatalf("click create & attach button on retry: %v", err)
	}
	tt.Frame()
	if cv.PickerOpen() {
		t.Fatal("expected NoteCardPickerModal to close once CreateNoteForAttach succeeds")
	}
	if len(cv.Scene().Elements) != 1 || cv.Scene().Elements[0].NoteID != "note-created" {
		t.Fatalf("expected created note attached, got %+v", cv.Scene().Elements)
	}
}

func TestP24InlineTextEditorTracksDisplayViewportDuringAnimatedZoom(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-p24", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "rect_zoom",
				Type:        ElementRect,
				X:           200,
				Y:           160,
				Width:       160,
				Height:      80,
				StrokeColor: "ink",
				Opacity:     1,
				Text:        "Zoom Target",
			},
		},
	})

	// Render with ReduceMotion: false so displayVP animates instead of snapping to scene.Viewport.
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-p24"})
		})
	}, 1024, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()

	cv.startInlineEdit("rect_zoom")
	tt.Frame()

	// Trigger a discrete zoom and advance halfway through the 160ms viewport animation.
	cv.ZoomIn()
	cv.ZoomIn()
	tt.Advance(50 * time.Millisecond)

	if math.Abs(cv.displayVP.Zoom-cv.scene.Viewport.Zoom) < 0.01 {
		t.Fatalf("expected displayVP (%.3f) to still be animating toward scene.Viewport (%.3f)", cv.displayVP.Zoom, cv.scene.Viewport.Zoom)
	}

	caretRect, ok := tt.TextCaret()
	if !ok {
		t.Fatal("expected active TextCaret while inline editing")
	}
	wantDisp := WorldToScreen(Point{X: 206, Y: 166}, cv.displayVP)
	rawScene := WorldToScreen(Point{X: 206, Y: 166}, cv.scene.Viewport)
	distDisp := math.Abs(float64(caretRect.Y) - wantDisp.Y)
	distRaw := math.Abs(float64(caretRect.Y) - rawScene.Y)
	if distDisp >= distRaw {
		t.Fatalf("expected inline editor caret Y (%.1f) to align closer to displayVP (%.1f, dist=%.1f) than raw scene.Viewport (%.1f, dist=%.1f)",
			caretRect.Y, wantDisp.Y, distDisp, rawScene.Y, distRaw)
	}
}

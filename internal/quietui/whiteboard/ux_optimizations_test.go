package whiteboard

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
)

func TestUXOptimizationsWhiteboardNoteCardRenameDblClickTextAndQuickConnect(t *testing.T) {
	renamedNoteID := ""
	renamedTitle := ""

	cv := New(contracts.WhiteboardDeps{
		RenameNote: func(noteID, title string) error {
			renamedNoteID = noteID
			renamedTitle = title
			return nil
		},
	})
	cv.scene = DefaultScene()
	cv.scene.Elements = []Element{
		{
			ID:          "rect_1",
			Type:        ElementRect,
			X:           120,
			Y:           140,
			Width:       160,
			Height:      90,
			StrokeColor: "ink",
			StrokeWidth: 2,
			Opacity:     1,
		},
		{
			ID:          "rect_2",
			Type:        ElementRect,
			X:           420,
			Y:           140,
			Width:       160,
			Height:      90,
			StrokeColor: "ink",
			StrokeWidth: 2,
			Opacity:     1,
		},
		{
			ID:          "nc_exp_1",
			Type:        ElementNoteCard,
			X:           120,
			Y:           300,
			Width:       NoteCardExpandedDefaultWidth,
			Height:      NoteCardExpandedDefaultHeight,
			NoteID:      "note-42",
			Title:       "Original Spec",
			DisplayMode: NoteCardExpanded,
			Opacity:     1,
		},
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-ux-opt"})
	}, 1200, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Expanded NoteCard inline title rename via header button -> commits via deps.RenameNote.
	if err := tt.Click("Rename note: Original Spec"); err != nil {
		t.Fatalf("click expanded NoteCard title rename button failed: %v", err)
	}
	tt.Frame()
	if cv.editingCardTitleElID != "nc_exp_1" {
		t.Fatalf("expected editingCardTitleElID='nc_exp_1', got %q", cv.editingCardTitleElID)
	}
	cv.cardTitleDraft = "Updated Spec Title"
	cv.commitNoteCardTitleEdit("nc_exp_1", "note-42")
	tt.Frame()
	if renamedNoteID != "note-42" || renamedTitle != "Updated Spec Title" {
		t.Fatalf("expected RenameNote('note-42', 'Updated Spec Title'), got (%q, %q)", renamedNoteID, renamedTitle)
	}
	if got := cv.scene.Elements[cv.findElementIndex("nc_exp_1")].Title; got != "Updated Spec Title" {
		t.Fatalf("expected scene element Title updated, got %q", got)
	}

	// 2. Quick-connect ports on single selected rectangle in ToolSelect -> drag to rect_2 creates bound ElementArrow!
	cv.tool = ToolSelect
	cv.selected = map[string]bool{"rect_1": true}
	ports := QuickConnectPorts(cv.scene.Elements[0], cv.scene.Viewport.Zoom)
	if len(ports) != 4 {
		t.Fatalf("expected 4 quick-connect ports, got %d", len(ports))
	}
	rightPort := ports[1] // AnchorRight
	if hit, ok := HitTestQuickConnectPort(rightPort.PortPt, cv.scene.Elements[0], cv.scene.Viewport.Zoom); !ok || hit.Anchor != AnchorRight {
		t.Fatalf("expected HitTestQuickConnectPort to hit AnchorRight, got ok=%v hit=%+v", ok, hit)
	}
	startScr := WorldToScreen(rightPort.PortPt, cv.scene.Viewport)
	endScr := WorldToScreen(Point{X: 420, Y: 185}, cv.scene.Viewport)
	beforeCount := len(cv.scene.Elements)
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: float32(startScr.X), Y: float32(startScr.Y)})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: float32(endScr.X), Y: float32(endScr.Y)})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: float32(endScr.X), Y: float32(endScr.Y)})
	if len(cv.scene.Elements) != beforeCount+1 {
		t.Fatalf("expected quick-connect drag to create 1 arrow, count %d -> %d", beforeCount, len(cv.scene.Elements))
	}
	arrow := cv.scene.Elements[len(cv.scene.Elements)-1]
	if arrow.Type != ElementArrow || arrow.StartBinding == nil || arrow.StartBinding.ElementID != "rect_1" || arrow.StartBinding.Anchor != AnchorRight {
		t.Fatalf("expected arrow bound to rect_1 right anchor, got %+v", arrow)
	}
	if cv.tool != ToolSelect {
		t.Fatalf("expected tool to remain ToolSelect after quick-connect, got %s", cv.tool)
	}

	// 3. Double-clicking empty canvas in ToolSelect inserts an ElementText and starts inline edit!
	countBeforeText := len(cv.scene.Elements)
	blankScr := WorldToScreen(Point{X: 760, Y: 520}, cv.scene.Viewport)
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 2, X: float32(blankScr.X), Y: float32(blankScr.Y)})
	if len(cv.scene.Elements) != countBeforeText+1 {
		t.Fatalf("expected double-click on blank canvas to insert ElementText, count %d -> %d", countBeforeText, len(cv.scene.Elements))
	}
	textEl := cv.scene.Elements[len(cv.scene.Elements)-1]
	if textEl.Type != ElementText {
		t.Fatalf("expected ElementText on blank canvas double-click, got %s", textEl.Type)
	}
	if cv.inlineEdit == nil || cv.inlineEdit.elementID != textEl.ID {
		t.Fatalf("expected inlineEdit active for new ElementText %s, got %+v", textEl.ID, cv.inlineEdit)
	}
}

package editor

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
)

func TestNoteLinkHoverDismissesOnLeaveAndDocumentSwitch(t *testing.T) {
	docWithLink := json.RawMessage(`{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[{
				"type":"noteLink",
				"attrs":{"targetId":"target-note-1","label":"Target Page"}
			}]
		}]
	}`)
	emptyDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`)

	ed := New(contracts.BlockEditorDeps{
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{{
				ID:         "target-note-1",
				Title:      "Target Page",
				FolderPath: "Design",
				Excerpt:    "Preview excerpt",
			}}
		},
	})
	ed.SetDocument("source-note", docWithLink)

	props := contracts.BlockEditorProps{
		NoteID:      "source-note",
		InitialJSON: docWithLink,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Simulate active hover state established on the noteLink, then pointer leaving the paragraph.
	ed.hoverNoteKey = ed.doc.Blocks[0].ID + ":nl1"
	ed.hoverNoteTargetID = "target-note-1"
	ed.hoverNoteSince = time.Now().Add(-time.Second)
	ed.hoverNoteRect = ui.Rect{X: 120, Y: 80, W: 90, H: 22}

	// Next frame without pointer hovering the link must immediately sweep stale hover state!
	tt.Move(10, 10)
	tt.Frame()
	if ed.hoverNoteKey != "" || ed.hoverNoteTargetID != "" || tt.HasText("Preview excerpt") {
		t.Fatalf("expected noteLink hover preview to clear when pointer is outside link; key=%q texts=%v", ed.hoverNoteKey, tt.Texts())
	}

	// Simulate clicking noteLink and switching documents via SetDocument: hover state must clear immediately.
	ed.hoverNoteKey = ed.doc.Blocks[0].ID + ":nl1"
	ed.hoverNoteTargetID = "target-note-1"
	ed.hoverNoteSince = time.Now().Add(-time.Second)
	props.NoteID = "target-note-1"
	props.InitialJSON = emptyDoc
	tt.Frame()
	if ed.hoverNoteKey != "" || ed.hoverNoteTargetID != "" {
		t.Fatalf("expected SetDocument to clear sticky noteLink hover state, got key=%q target=%q", ed.hoverNoteKey, ed.hoverNoteTargetID)
	}

	// Focused empty paragraph must NOT show a permanent '+' gutter button unless hovered!
	ed.focusedBlockID = ed.doc.Blocks[0].ID
	tt.Move(800, 500)
	tt.Frame()
	for _, n := range tt.AccessAll() {
		if n.Name == "Add block below" {
			t.Fatalf("expected focused empty paragraph NOT to display permanent '+' gutter button when not hovered")
		}
	}
}

package editor

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
)

func TestIssue27HeaderFooterScrollSlotsAndOnUpAtDocStart(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})

	doc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "First paragraph"}},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Second paragraph"}},
			},
		},
	}
	raw, _ := json.Marshal(doc)
	ed.SetDocument("n-scroll", raw)

	upAtStartCount := 0
	props := contracts.BlockEditorProps{
		NoteID:      "n-scroll",
		InitialJSON: raw,
		PageWidth:   "standard",
		PaperWidth:  contracts.WidthStandard,
		Header: func(c *ui.Context) {
			ui.Text(c, "InFlowHeaderSlot")
		},
		Footer: func(c *ui.Context) {
			ui.Text(c, "InFlowFooterSlot")
		},
		OnUpAtDocStart: func() {
			upAtStartCount++
		},
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1000, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	hdrRect, okHdr := tt.Find("InFlowHeaderSlot")
	ftRect, okFt := tt.Find("InFlowFooterSlot")
	var p1Rect ui.Rect
	okP1 := false
	for _, n := range tt.AccessAll() {
		if n.Name == "paragraph" {
			p1Rect = n.Bounds
			okP1 = true
			break
		}
	}
	if !okHdr || !okP1 || !okFt {
		t.Fatalf("expected Header, body paragraph, and Footer rendered inside editor scroll (hdr=%v p1=%v ft=%v)",
			okHdr, okP1, okFt)
	}
	if !(hdrRect.Y < p1Rect.Y && p1Rect.Y < ftRect.Y) {
		t.Fatalf("expected vertical order Header (%.1f) < Body (%.1f) < Footer (%.1f)", hdrRect.Y, p1Rect.Y, ftRect.Y)
	}

	// Focus second block first, then verify FocusStart() always targets block 0 at caret offset 0!
	p0 := ed.doc.Blocks[0]
	p1 := ed.doc.Blocks[1]
	ed.focusBlockWithCaret(p1, true)
	tt.Frame()
	if ed.focusedBlockID != p1.ID {
		t.Fatalf("expected focusedBlockID == p1 (%s), got %s", p1.ID, ed.focusedBlockID)
	}

	ed.FocusStart()
	tt.Frame()
	if ed.focusedBlockID != p0.ID {
		t.Fatalf("FocusStart() focusedBlockID = %s, want p0 (%s)", ed.focusedBlockID, p0.ID)
	}
	st0 := ed.getOrSyncRichState(p0)
	if a, z := st0.doc.Selection(); a != 0 || z != 0 {
		t.Fatalf("FocusStart() selection = (%d,%d), want (0,0)", a, z)
	}

	// Pressing Up on line 1 of block 1 moves to block 0 without firing OnUpAtDocStart.
	ed.focusBlockWithCaret(p1, false)
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if upAtStartCount != 0 || ed.focusedBlockID != p0.ID {
		t.Fatalf("expected Up from block 1 to focus block 0 with upAtStartCount=0, got count=%d focused=%s",
			upAtStartCount, ed.focusedBlockID)
	}

	// Pressing Up on line 1 of block 0 fires OnUpAtDocStart!
	ed.focusBlockWithCaret(p0, false)
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if upAtStartCount != 1 {
		t.Fatalf("expected Up on line 1 of block 0 to fire OnUpAtDocStart once, got %d", upAtStartCount)
	}
}

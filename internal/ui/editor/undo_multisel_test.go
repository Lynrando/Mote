package editor

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
)

func newUndoMultiSelHarness(t *testing.T, blocks []*BlockNode, readOnly bool, header func(c *ui.Context)) (*BlockEditor, *ui.Tester, *contracts.BlockEditorProps, *time.Time) {
	t.Helper()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		Now:      func() time.Time { return now },
	})
	ed.SetDocument("n_undo_ms", EncodeDocument(&DocumentAST{Blocks: blocks}))
	props := &contracts.BlockEditorProps{
		NoteID:     "n_undo_ms",
		PaperWidth: contracts.WidthStandard,
		ReadOnly:   readOnly,
		Header:     header,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, *props)
		})
	}, 960, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()
	return ed, tt, props, &now
}

func blockPlainTexts(ed *BlockEditor) []string {
	out := make([]string, 0, len(ed.doc.Blocks))
	for _, b := range ed.doc.Blocks {
		if b == nil {
			continue
		}
		if b.Type == "codeBlock" {
			out = append(out, "code:"+b.CodeText())
		} else if b.Type == "horizontalRule" {
			out = append(out, "---")
		} else {
			out = append(out, InlinesPlainText(b.Inlines))
		}
	}
	return out
}

func TestUndoRedoUnifiedShortcutsRichTextAndFormatStep(t *testing.T) {
	titleText := "Original Title"
	titleFocusReq := false
	ed, tt, _, now := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("Hello"),
	}, false, func(c *ui.Context) {
		inp := ui.TextInputBase(c.Key("test-header-title"), &titleText)
		if titleFocusReq {
			inp.Focus()
			titleFocusReq = false
		}
	})

	p0 := ed.doc.Blocks[0]
	ed.focusBlockWithCaret(p0, true)
	tt.Frame()
	tt.Frame()

	// Type " world" -> advance clock past coalesce window -> verify Ctrl+Z / Ctrl+Shift+Z / Cmd+Z / Cmd+Y / Ctrl+Y.
	tt.Type(" world")
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Hello world" {
		t.Fatalf("after typing: got %q, want %q", got, "Hello world")
	}

	// Ctrl+Z undoes even on macOS.
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Hello" {
		t.Fatalf("after Ctrl+Z: got %q, want %q", got, "Hello")
	}

	// Ctrl+Shift+Z redoes.
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyZ)
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Hello world" {
		t.Fatalf("after Ctrl+Shift+Z: got %q, want %q", got, "Hello world")
	}

	// Cmd+Z undoes, Ctrl+Y redoes.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Hello" {
		t.Fatalf("after Cmd+Z: got %q, want %q", got, "Hello")
	}
	tt.Key(ui.Ctrl, ui.KeyY)
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Hello world" {
		t.Fatalf("after Ctrl+Y: got %q, want %q", got, "Hello world")
	}

	// Cmd+Z then Cmd+Y redoes.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyY)
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Hello world" {
		t.Fatalf("after Cmd+Y: got %q, want %q", got, "Hello world")
	}

	// Inline formatting within the 1s coalesce window MUST be a distinct undo step, not merged with typing.
	*now = now.Add(200 * time.Millisecond)
	st := ed.richStates[ed.doc.Blocks[0].ID]
	st.doc.SetSelection(0, 5)
	st.doc.ToggleBold()
	tt.Frame()

	hasBold := func() bool {
		for _, in := range ed.doc.Blocks[0].Inlines {
			for _, m := range in.Marks {
				if m.Type == "bold" {
					return true
				}
			}
		}
		return false
	}
	if !hasBold() {
		t.Fatalf("expected bold mark after ToggleBold")
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if hasBold() {
		t.Fatalf("expected Ctrl+Z to undo bold mark as a separate step")
	}
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Hello world" {
		t.Fatalf("undoing bold should preserve typed text; got %q", got)
	}

	// Focus Title TextInput in Header: Ctrl+Z in Title MUST NOT undo editor body!
	titleFocusReq = true
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Hello world" {
		t.Fatalf("Ctrl+Z while Title is focused leaked into editor body: got %q", got)
	}
}

func TestUndoRedoReadOnlyBlocked(t *testing.T) {
	ed, tt, props, _ := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("Initial"),
	}, false, nil)

	ed.focusBlockWithCaret(ed.doc.Blocks[0], true)
	tt.Frame()
	tt.Type(" edited")
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Initial edited" {
		t.Fatalf("setup edit failed: got %q", got)
	}

	// Switch to ReadOnly and verify all undo chords are blocked.
	props.ReadOnly = true
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	ed.Undo()
	tt.Frame()
	if got := InlinesPlainText(ed.doc.Blocks[0].Inlines); got != "Initial edited" {
		t.Fatalf("ReadOnly editor mutated on Undo: got %q", got)
	}
}

func TestUndoRedoUnifiedCodeBlockNoLocalHijack(t *testing.T) {
	ed, tt, _, now := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("Intro"),
		NewCodeBlock("go", "x := 1"),
	}, false, nil)

	codeBlk := ed.doc.Blocks[1]
	ed.focusBlockWithCaret(codeBlk, true)
	tt.Frame()
	tt.Frame()

	// Step 1: edit code block.
	tt.Type("\ny := 2")
	tt.Frame()
	if got := ed.doc.Blocks[1].CodeText(); got != "x := 1\ny := 2" {
		t.Fatalf("after code edit 1: got %q", got)
	}

	// Step 2: advance past coalesce window and make another code edit.
	*now = now.Add(2 * time.Second)
	tt.Type("\nz := 3")
	tt.Frame()
	if got := ed.doc.Blocks[1].CodeText(); got != "x := 1\ny := 2\nz := 3" {
		t.Fatalf("after code edit 2: got %q", got)
	}

	// Undo once with Ctrl+Z -> back to step 1, Redo stack preserved!
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := ed.doc.Blocks[1].CodeText(); got != "x := 1\ny := 2" {
		t.Fatalf("after 1st Ctrl+Z in codeBlock: got %q", got)
	}
	if !ed.CanRedo() {
		t.Fatalf("expected CanRedo() == true after Ctrl+Z in codeBlock")
	}

	// Undo a second time with Cmd+Z -> back to original "x := 1"!
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if got := ed.doc.Blocks[1].CodeText(); got != "x := 1" {
		t.Fatalf("after 2nd Cmd+Z in codeBlock: got %q", got)
	}

	// Redo twice (Ctrl+Shift+Z, then Ctrl+Y) -> restores full text cleanly!
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyZ)
	tt.Frame()
	if got := ed.doc.Blocks[1].CodeText(); got != "x := 1\ny := 2" {
		t.Fatalf("after 1st Redo in codeBlock: got %q", got)
	}
	tt.Key(ui.Ctrl, ui.KeyY)
	tt.Frame()
	if got := ed.doc.Blocks[1].CodeText(); got != "x := 1\ny := 2\nz := 3" {
		t.Fatalf("after 2nd Redo in codeBlock: got %q", got)
	}
}

func TestMultiBlockShiftArrowsExtendShrinkCollapse(t *testing.T) {
	ed, tt, _, _ := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("First"),
		NewHeadingBlock(2, "Second"),
		NewCodeBlock("go", "fmt.Println(1)"),
		NewHorizontalRuleBlock(),
		NewParagraphBlock("Fifth"),
	}, false, nil)

	id0 := ed.doc.Blocks[0].ID
	id1 := ed.doc.Blocks[1].ID
	id2 := ed.doc.Blocks[2].ID
	id3 := ed.doc.Blocks[3].ID
	id4 := ed.doc.Blocks[4].ID

	// Focus first block and extend downward across heading, codeBlock, and horizontalRule.
	ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
	tt.Frame()
	tt.Frame()

	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[id0] || !ed.selectedBlockIDs[id1] {
		t.Fatalf("after 1st Shift+Down: selected=%v, want {%s, %s}", ed.selectedBlockIDs, id0, id1)
	}

	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 3 || !ed.selectedBlockIDs[id2] {
		t.Fatalf("after 2nd Shift+Down: selected=%v, want 3 blocks including codeBlock", ed.selectedBlockIDs)
	}

	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 4 || !ed.selectedBlockIDs[id3] {
		t.Fatalf("after 3rd Shift+Down: selected=%v, want 4 blocks including HR", ed.selectedBlockIDs)
	}

	// Shift+Up shrinks head back to codeBlock (id2).
	tt.Key(ui.Shift, ui.KeyUp)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 3 || ed.selectedBlockIDs[id3] || !ed.selectedBlockIDs[id2] {
		t.Fatalf("after Shift+Up shrink: selected=%v, want {0,1,2}", ed.selectedBlockIDs)
	}

	// Progressive Cmd+A from partial selection expands to ALL 5 blocks!
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 5 || !ed.selectedBlockIDs[id4] {
		t.Fatalf("after Cmd+A on partial multi-selection: selected=%v, want all 5", ed.selectedBlockIDs)
	}

	// Plain Down collapses selection to the last block.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 0 {
		t.Fatalf("expected plain Down to clear selectedBlockIDs, got %v", ed.selectedBlockIDs)
	}
	if ed.focusedBlockID != id4 {
		t.Fatalf("expected plain Down collapse to focus last block %s, got %s", id4, ed.focusedBlockID)
	}

	// Shift+Left at offset 0 of Fifth promotes upward to {HR, Fifth}.
	ed.focusBlockWithCaret(ed.doc.Blocks[4], false)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyLeft)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[id3] || !ed.selectedBlockIDs[id4] {
		t.Fatalf("after Shift+Left at offset 0: selected=%v, want {%s, %s}", ed.selectedBlockIDs, id3, id4)
	}

	// Esc clears multi-block selection.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 0 {
		t.Fatalf("expected Esc to clear selectedBlockIDs, got %v", ed.selectedBlockIDs)
	}

	// From CodeBlock on last line: Shift+Down selects {CodeBlock, HR}.
	ed.focusBlockWithCaret(ed.doc.Blocks[2], true)
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[id2] || !ed.selectedBlockIDs[id3] {
		t.Fatalf("after Shift+Down from codeBlock: selected=%v, want {%s, %s}", ed.selectedBlockIDs, id2, id3)
	}
}

func TestMultiBlockBatchActionsMoveDuplicateDeleteTypingReplace(t *testing.T) {
	ed, tt, _, _ := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("A"),
		NewParagraphBlock("B"),
		NewParagraphBlock("C"),
		NewParagraphBlock("D"),
	}, false, nil)

	idB := ed.doc.Blocks[1].ID
	idC := ed.doc.Blocks[2].ID
	idD := ed.doc.Blocks[3].ID

	// Focus B and Shift+Down to select {B, C}.
	ed.focusBlockWithCaret(ed.doc.Blocks[1], false)
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()

	// 1. Cmd+Shift+Down moves {B, C} together below D -> [A, D, B, C] while keeping {B, C} selected!
	tt.Key(ui.Cmd|ui.Shift, ui.KeyDown)
	tt.Frame()
	got := strings.Join(blockPlainTexts(ed), ",")
	if got != "A,D,B,C" {
		t.Fatalf("after Cmd+Shift+Down move: got %q, want %q", got, "A,D,B,C")
	}
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[idB] || !ed.selectedBlockIDs[idC] {
		t.Fatalf("expected {B, C} to stay selected after move, got %v", ed.selectedBlockIDs)
	}

	// Undo restores [A, B, C, D] in 1 atomic step.
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := strings.Join(blockPlainTexts(ed), ","); got != "A,B,C,D" {
		t.Fatalf("after Undo of multi-block move: got %q, want %q", got, "A,B,C,D")
	}

	// 2. Re-select {B, C} and press Cmd+D -> duplicates both right after C -> [A, B, C, B, C, D].
	ed.focusBlockWithCaret(ed.doc.Blocks[1], false)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Frame()
	if got := strings.Join(blockPlainTexts(ed), ","); got != "A,B,C,B,C,D" {
		t.Fatalf("after Cmd+D duplicate: got %q, want %q", got, "A,B,C,B,C,D")
	}
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[ed.doc.Blocks[3].ID] || !ed.selectedBlockIDs[ed.doc.Blocks[4].ID] {
		t.Fatalf("expected duplicated blocks [3,4] to be selected, got %v", ed.selectedBlockIDs)
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := strings.Join(blockPlainTexts(ed), ","); got != "A,B,C,D" {
		t.Fatalf("after Undo of duplicate: got %q, want %q", got, "A,B,C,D")
	}

	// 3. Re-select {B, C} and press Backspace -> deletes {B, C} and focuses adjacent block D (NOT A!).
	ed.focusBlockWithCaret(ed.doc.Blocks[1], false)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if got := strings.Join(blockPlainTexts(ed), ","); got != "A,D" {
		t.Fatalf("after multi-block Backspace: got %q, want %q", got, "A,D")
	}
	if ed.focusedBlockID != idD {
		t.Fatalf("expected adjacent surviving block D (%s) to receive focus, got %s", idD, ed.focusedBlockID)
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := strings.Join(blockPlainTexts(ed), ","); got != "A,B,C,D" {
		t.Fatalf("after Undo of delete: got %q, want %q", got, "A,B,C,D")
	}

	// 4. Pressing Cmd+B while multiple blocks are selected (even with an intra-block selection)
	// MUST NOT destroy the selected blocks!
	ed.focusBlockWithCaret(ed.doc.Blocks[1], false)
	tt.Frame()
	if stB := ed.richStates[ed.doc.Blocks[1].ID]; stB != nil {
		stB.doc.SetSelection(0, 1)
	}
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	if got := strings.Join(blockPlainTexts(ed), ","); got != "A,B,C,D" {
		t.Fatalf("Cmd+B during multi-block selection must not destroy blocks: got %q", got)
	}
	if len(ed.selectedBlockIDs) != 2 {
		t.Fatalf("expected multi-block selection preserved after Cmd+B, got %v", ed.selectedBlockIDs)
	}

	// 5. Typing "X" over selected {B, C} replaces {B, C} with single paragraph "X" in 1 undo step!
	tt.Type("X")
	tt.Frame()
	if got := strings.Join(blockPlainTexts(ed), ","); got != "A,X,D" {
		t.Fatalf("after typing over selected blocks: got %q, want %q", got, "A,X,D")
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := strings.Join(blockPlainTexts(ed), ","); got != "A,B,C,D" {
		t.Fatalf("after Undo of typing replacement: got %q, want %q", got, "A,B,C,D")
	}
}

func TestMultiBlockVisualLineEdgeUTF16AndCJK(t *testing.T) {
	// Multi-line CJK + emoji paragraph where UTF-16 length != rune count != byte length.
	p := NewParagraphBlock("第一行😀测试文本内容\n第二行🎉中间内容\n第三行🚀末尾内容")
	ed, tt, props, _ := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("Above"),
		p,
		NewParagraphBlock("Below"),
	}, false, nil)

	ed.focusBlockWithCaret(ed.doc.Blocks[1], false)
	tt.Frame()
	tt.Frame()

	st := ed.richStates[ed.doc.Blocks[1].ID]
	// Caret on line 1 (offset 2): first visual line = true, last visual line = false.
	st.doc.SetSelection(2, 2)
	tt.Frame()
	if !ed.isCaretOnVisualLineEdge(ed.doc.Blocks[1], st, 2, true, *props) {
		t.Fatalf("expected offset 2 to be on first visual line")
	}
	if ed.isCaretOnVisualLineEdge(ed.doc.Blocks[1], st, 2, false, *props) {
		t.Fatalf("expected offset 2 NOT to be on last visual line")
	}

	// Caret on middle line (after first '\n'): neither first nor last visual line!
	midOff := len([]rune("第一行😀测试文本内容\n第"))
	st.doc.SetSelection(midOff, midOff)
	tt.Frame()
	if ed.isCaretOnVisualLineEdge(ed.doc.Blocks[1], st, midOff, true, *props) {
		t.Fatalf("expected middle line offset %d NOT to be on first visual line", midOff)
	}
	if ed.isCaretOnVisualLineEdge(ed.doc.Blocks[1], st, midOff, false, *props) {
		t.Fatalf("expected middle line offset %d NOT to be on last visual line", midOff)
	}

	// Caret on last line: last visual line = true, first visual line = false.
	lastOff := st.doc.Text().Len() - 2
	st.doc.SetSelection(lastOff, lastOff)
	tt.Frame()
	if ed.isCaretOnVisualLineEdge(ed.doc.Blocks[1], st, lastOff, true, *props) {
		t.Fatalf("expected last line offset %d NOT to be on first visual line", lastOff)
	}
	if !ed.isCaretOnVisualLineEdge(ed.doc.Blocks[1], st, lastOff, false, *props) {
		t.Fatalf("expected last line offset %d to be on last visual line", lastOff)
	}
}

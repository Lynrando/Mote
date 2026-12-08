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

func TestPerItemListSelectionAndContainerGranularity(t *testing.T) {
	p0 := NewParagraphBlock("Intro")
	bl := NewBulletListBlock("Bullet 1", "Bullet 2", "Bullet 3")
	ol := NewOrderedListBlock(1, "Num 1", "Num 2")
	tl := NewTaskListBlock(false, "Task 1")
	tl.Children = append(tl.Children, &BlockNode{
		ID:       nextBlockID(),
		Type:     "taskItem",
		Attrs:    map[string]any{"checked": true},
		Children: []*BlockNode{NewParagraphBlock("Task 2")},
	})
	callout := NewCalloutBlock("info", "💡", "Callout text")
	quote := NewBlockquoteBlock("Quoted line")
	tail := NewParagraphBlock("Outro")

	ed, tt, _, _ := newUndoMultiSelHarness(t, []*BlockNode{p0, bl, ol, tl, callout, quote, tail}, false, nil)

	idP0 := ed.doc.Blocks[0].ID
	blItems := ed.doc.Blocks[1].Children
	olItems := ed.doc.Blocks[2].Children
	tlItems := ed.doc.Blocks[3].Children
	idCallout := ed.doc.Blocks[4].ID
	idQuote := ed.doc.Blocks[5].ID
	idTail := ed.doc.Blocks[6].ID

	// 1. Focus Intro and step with Shift+Down ONE item at a time through bulletList -> orderedList -> taskList -> Callout -> Quote.
	ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
	tt.Frame()

	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[idP0] || !ed.selectedBlockIDs[blItems[0].ID] || ed.selectedBlockIDs[blItems[1].ID] {
		t.Fatalf("1st Shift+Down should select {Intro, Bullet 1} ONLY (not whole bulletList), got %v", ed.selectedBlockIDs)
	}

	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 3 || !ed.selectedBlockIDs[blItems[1].ID] || ed.selectedBlockIDs[blItems[2].ID] {
		t.Fatalf("2nd Shift+Down should add Bullet 2 ONLY, got %v", ed.selectedBlockIDs)
	}

	// Step through Bullet 3 -> Num 1 -> Num 2 -> Task 1 -> Task 2 -> Callout (whole container!) -> Quote (whole container!).
	for step, wantID := range []string{blItems[2].ID, olItems[0].ID, olItems[1].ID, tlItems[0].ID, tlItems[1].ID, idCallout, idQuote} {
		tt.Key(ui.Shift, ui.KeyDown)
		tt.Frame()
		wantCount := 4 + step
		if len(ed.selectedBlockIDs) != wantCount || !ed.selectedBlockIDs[wantID] {
			t.Fatalf("Shift+Down step %d: expected %d units including %s, got %v", step, wantCount, wantID, ed.selectedBlockIDs)
		}
	}

	// Shrink back up by 2 steps -> drops Quote and Callout cleanly.
	tt.Key(ui.Shift, ui.KeyUp)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyUp)
	tt.Frame()
	if ed.selectedBlockIDs[idQuote] || ed.selectedBlockIDs[idCallout] || !ed.selectedBlockIDs[tlItems[1].ID] {
		t.Fatalf("Shift+Up shrink failed: selected=%v", ed.selectedBlockIDs)
	}

	// Progressive Cmd+A from partial selection selects all 11 depth-0 selectable units.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 11 || !ed.selectedBlockIDs[idTail] {
		t.Fatalf("expected Cmd+A to select all 11 selectable units, got %d (%v)", len(ed.selectedBlockIDs), ed.selectedBlockIDs)
	}

	// 2. Starting inside Ordered List Item 1 -> Shift+Down selects ONLY {Num 1, Num 2}, NOT the whole list or neighbors.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	ed.focusBlockWithCaret(olItems[0], false)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[olItems[0].ID] || !ed.selectedBlockIDs[olItems[1].ID] {
		t.Fatalf("Shift+Down from Num 1 should select {Num 1, Num 2}, got %v", ed.selectedBlockIDs)
	}

	// 3. Shift+Click onto Bullet 2 from focused Bullet 1 selects ONLY {Bullet 1, Bullet 2}.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	ed.focusBlockWithCaret(blItems[0], false)
	tt.Frame()
	rB2, ok := ed.selectableRects[blItems[1].ID]
	if !ok || rB2.H <= 0 {
		t.Fatalf("expected recorded selectableRect for Bullet 2")
	}
	winX := ed.outerContentOrigin.X + rB2.X + 40
	winY := ed.outerContentOrigin.Y + rB2.Y + rB2.H*0.5
	tt.ClickAtWith(ui.Shift, winX, winY)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[blItems[0].ID] || !ed.selectedBlockIDs[blItems[1].ID] || ed.selectedBlockIDs[blItems[2].ID] {
		t.Fatalf("Shift+Click on Bullet 2 should select {Bullet 1, Bullet 2}, got %v", ed.selectedBlockIDs)
	}
}

func TestPerItemListBatchMutationsAndAtomicUndo(t *testing.T) {
	p0 := NewParagraphBlock("Header")
	bl := NewBulletListBlock("Item 1", "Item 2", "Item 3", "Item 4")
	p1 := NewParagraphBlock("Footer")
	ed, tt, _, _ := newUndoMultiSelHarness(t, []*BlockNode{p0, bl, p1}, false, nil)

	listItemTexts := func(list *BlockNode) string {
		var out []string
		for _, ch := range list.Children {
			out = append(out, strings.TrimSpace(ch.PlainText()))
		}
		return strings.Join(out, ",")
	}

	// 1. Copy {Item 2, Item 3} -> clean valid Markdown bullet list!
	items := ed.doc.Blocks[1].Children
	ed.setMultiBlockRange(items[1].ID, items[2].ID)
	ed.requestMultiSelFocus = true
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	clip := strings.TrimSpace(tt.Clipboard())
	if !strings.Contains(clip, "- Item 2") || !strings.Contains(clip, "- Item 3") || strings.Contains(clip, "Item 1") || strings.Contains(clip, "Item 4") {
		t.Fatalf("unexpected Markdown copy of partial bullet list:\n%s", clip)
	}

	// 2. Delete {Item 2, Item 3} -> keeps bulletList with [Item 1, Item 4], focuses Item 4, 1-step Undo restores all 4!
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(ed.doc.Blocks) != 3 || ed.doc.Blocks[1].Type != "bulletList" {
		t.Fatalf("expected bulletList to survive partial delete, got blocks=%d", len(ed.doc.Blocks))
	}
	if got := listItemTexts(ed.doc.Blocks[1]); got != "Item 1,Item 4" {
		t.Fatalf("after partial list delete: got %q, want %q", got, "Item 1,Item 4")
	}
	if ed.focusedBlockID != ed.doc.Blocks[1].Children[1].Children[0].ID {
		t.Fatalf("expected surviving Item 4 paragraph focused after delete, got %s", ed.focusedBlockID)
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := listItemTexts(ed.doc.Blocks[1]); got != "Item 1,Item 2,Item 3,Item 4" {
		t.Fatalf("after Undo of partial delete: got %q, want 4 items", got)
	}

	// 3. Delete ALL 4 items -> prunes empty bulletList and focuses Footer!
	items = ed.doc.Blocks[1].Children
	ed.setMultiBlockRange(items[0].ID, items[3].ID)
	ed.requestMultiSelFocus = true
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[0].PlainText() != "Header" || ed.doc.Blocks[1].PlainText() != "Footer" {
		t.Fatalf("expected empty bulletList pruned after deleting all items, got %v", blockPlainTexts(ed))
	}
	if ed.focusedBlockID != ed.doc.Blocks[1].ID {
		t.Fatalf("expected Footer focused after full list delete, got %s", ed.focusedBlockID)
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if len(ed.doc.Blocks) != 3 || listItemTexts(ed.doc.Blocks[1]) != "Item 1,Item 2,Item 3,Item 4" {
		t.Fatalf("after Undo of full list delete: got blocks=%d", len(ed.doc.Blocks))
	}

	// 4. Duplicate {Item 2, Item 3} in-place via Cmd+D -> [Item 1, Item 2, Item 3, Item 2, Item 3, Item 4]!
	items = ed.doc.Blocks[1].Children
	ed.setMultiBlockRange(items[1].ID, items[2].ID)
	ed.requestMultiSelFocus = true
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Frame()
	if got := listItemTexts(ed.doc.Blocks[1]); got != "Item 1,Item 2,Item 3,Item 2,Item 3,Item 4" {
		t.Fatalf("after Cmd+D on list items: got %q", got)
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := listItemTexts(ed.doc.Blocks[1]); got != "Item 1,Item 2,Item 3,Item 4" {
		t.Fatalf("after Undo of Cmd+D: got %q", got)
	}

	// 5. Move {Item 2, Item 3} up inside list -> [Item 2, Item 3, Item 1, Item 4], then up PAST Header -> splits cleanly,
	//    then back down merges adjacent bullet lists losslessly!
	items = ed.doc.Blocks[1].Children
	ed.setMultiBlockRange(items[1].ID, items[2].ID)
	ed.requestMultiSelFocus = true
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyUp)
	tt.Frame()
	if got := listItemTexts(ed.doc.Blocks[1]); got != "Item 2,Item 3,Item 1,Item 4" {
		t.Fatalf("after 1st Cmd+Shift+Up inside list: got %q", got)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyUp)
	tt.Frame()
	if len(ed.doc.Blocks) != 4 || ed.doc.Blocks[0].Type != "bulletList" || ed.doc.Blocks[1].PlainText() != "Header" {
		t.Fatalf("expected {Item 2, Item 3} to cross above Header, got types: %s, %s", ed.doc.Blocks[0].Type, ed.doc.Blocks[1].PlainText())
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.doc.Blocks) != 3 || ed.doc.Blocks[1].Type != "bulletList" || listItemTexts(ed.doc.Blocks[1]) != "Item 2,Item 3,Item 1,Item 4" {
		t.Fatalf("expected moving back down to merge adjacent bullet lists losslessly, got len=%d items=%q", len(ed.doc.Blocks), listItemTexts(ed.doc.Blocks[1]))
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := listItemTexts(ed.doc.Blocks[1]); got != "Item 1,Item 2,Item 3,Item 4" {
		t.Fatalf("expected 3 Undos to restore original list order, got %q", got)
	}

	// 6. Paste same-type bullet list over {Item 2, Item 3} splices directly into the same list!
	items = ed.doc.Blocks[1].Children
	ed.setMultiBlockRange(items[1].ID, items[2].ID)
	ed.requestMultiSelFocus = true
	tt.Frame()
	tt.SetClipboard("- Replaced A\n- Replaced B")
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if len(ed.doc.Blocks) != 3 || listItemTexts(ed.doc.Blocks[1]) != "Item 1,Replaced A,Replaced B,Item 4" {
		t.Fatalf("expected same-type bullet paste to splice into list, got len=%d items=%q", len(ed.doc.Blocks), listItemTexts(ed.doc.Blocks[1]))
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()

	// 7. Typing plain text over {Item 2, Item 3} splits list into [Item 1], [Paragraph "Z"], [Item 4] in 1 atomic undo step!
	items = ed.doc.Blocks[1].Children
	ed.setMultiBlockRange(items[1].ID, items[2].ID)
	ed.requestMultiSelFocus = true
	tt.Frame()
	tt.Type("Z")
	tt.Frame()
	if len(ed.doc.Blocks) != 5 || ed.doc.Blocks[1].Type != "bulletList" || ed.doc.Blocks[2].Type != "paragraph" || ed.doc.Blocks[2].PlainText() != "Z" || ed.doc.Blocks[3].Type != "bulletList" {
		t.Fatalf("expected type-to-replace on middle list items to split list cleanly, got len=%d", len(ed.doc.Blocks))
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if len(ed.doc.Blocks) != 3 || listItemTexts(ed.doc.Blocks[1]) != "Item 1,Item 2,Item 3,Item 4" {
		t.Fatalf("expected 1 Undo to restore list after split replacement, got len=%d", len(ed.doc.Blocks))
	}
}

func TestNestedSubListHybridSelectionAndDelete(t *testing.T) {
	subList := NewBulletListBlock("Child 1", "Child 2")
	parentItem1 := &BlockNode{
		ID:       nextBlockID(),
		Type:     "listItem",
		Children: []*BlockNode{NewParagraphBlock("Parent 1"), subList},
	}
	parentItem2 := &BlockNode{
		ID:       nextBlockID(),
		Type:     "listItem",
		Children: []*BlockNode{NewParagraphBlock("Parent 2")},
	}
	topList := &BlockNode{
		ID:       nextBlockID(),
		Type:     "bulletList",
		Children: []*BlockNode{parentItem1, parentItem2},
	}
	ed, tt, _, _ := newUndoMultiSelHarness(t, []*BlockNode{topList, NewParagraphBlock("After")}, false, nil)

	p1 := ed.doc.Blocks[0].Children[0]
	p2 := ed.doc.Blocks[0].Children[1]
	nested := p1.Children[1]
	c1 := nested.Children[0]
	c2 := nested.Children[1]

	// 1. Focus Child 1 -> 1st Shift+Down selects sibling pair {Child 1, Child 2} inside the nested sub-list!
	ed.focusBlockWithCaret(c1, false)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[c1.ID] || !ed.selectedBlockIDs[c2.ID] {
		t.Fatalf("expected nested Shift+Down to select {Child 1, Child 2}, got %v", ed.selectedBlockIDs)
	}

	// 2. 2nd Shift+Down crosses past Child 2 -> promotes cleanly to depth-0 {Parent 1, Parent 2}!
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[p1.ID] || !ed.selectedBlockIDs[p2.ID] {
		t.Fatalf("expected crossing nested sub-list edge to promote to {Parent 1, Parent 2}, got %v", ed.selectedBlockIDs)
	}

	// 3. Re-select {Child 1, Child 2} and press Backspace -> prunes empty nested sub-list, focuses Parent 1, Undo restores!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	ed.focusBlockWithCaret(c1, false)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(p1.Children) != 1 {
		t.Fatalf("expected empty nested sub-list to be pruned from Parent 1, got %d children", len(p1.Children))
	}
	if ed.focusedBlockID != p1.Children[0].ID {
		t.Fatalf("expected Parent 1 paragraph focused after deleting nested sub-list, got %s", ed.focusedBlockID)
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if len(ed.doc.Blocks[0].Children[0].Children) != 2 {
		t.Fatalf("expected Undo to restore nested sub-list under Parent 1")
	}
}

func TestMouseMarqueeMultiBlockSelection(t *testing.T) {
	ed, tt, _, _ := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("Alpha"),
		NewBulletListBlock("List A", "List B", "List C"),
		NewParagraphBlock("Omega"),
	}, false, nil)

	idAlpha := ed.doc.Blocks[0].ID
	listA := ed.doc.Blocks[1].Children[0].ID
	listB := ed.doc.Blocks[1].Children[1].ID
	listC := ed.doc.Blocks[1].Children[2].ID
	idOmega := ed.doc.Blocks[2].ID

	rAlpha := ed.selectableRects[idAlpha]
	rListB := ed.selectableRects[listB]
	if rAlpha.H <= 0 || rListB.H <= 0 {
		t.Fatalf("expected recorded selectableRects for marquee test: alpha=%+v listB=%+v", rAlpha, rListB)
	}

	// 1. Downward marquee drag from blank left margin (x=12) across Alpha, List A, and List B!
	startX := float32(12)
	startY := ed.outerContentOrigin.Y + rAlpha.Y + 4
	endX := ed.outerContentOrigin.X + rListB.X + 80
	endY := ed.outerContentOrigin.Y + rListB.Y + rListB.H*0.5

	tt.Press(startX, startY)
	tt.Frame()
	tt.Move(endX, endY)
	tt.Frame()
	tt.Release(endX, endY)
	tt.Frame()

	if len(ed.selectedBlockIDs) != 3 || !ed.selectedBlockIDs[idAlpha] || !ed.selectedBlockIDs[listA] || !ed.selectedBlockIDs[listB] || ed.selectedBlockIDs[listC] {
		t.Fatalf("downward marquee should select {Alpha, List A, List B}, got %v", ed.selectedBlockIDs)
	}
	if ed.multiSelAnchorID != idAlpha || ed.multiSelHeadID != listB {
		t.Fatalf("expected directional anchor=%s head=%s, got anchor=%s head=%s", idAlpha, listB, ed.multiSelAnchorID, ed.multiSelHeadID)
	}

	// 2. Follow-up Shift+Down extends from List B to List C immediately (via focus sink)!
	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 4 || !ed.selectedBlockIDs[listC] {
		t.Fatalf("post-marquee Shift+Down should add List C, got %v", ed.selectedBlockIDs)
	}

	// 3. Immediate Cmd+C copies valid Markdown for Alpha + List A..C!
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	clip := tt.Clipboard()
	if !strings.Contains(clip, "Alpha") || !strings.Contains(clip, "- List A") || !strings.Contains(clip, "- List C") || strings.Contains(clip, "Omega") {
		t.Fatalf("unexpected post-marquee Cmd+C clipboard:\n%s", clip)
	}

	// 4. Immediate Backspace deletes all 4 selected units leaving only Omega, then Undo restores!
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].ID != idOmega {
		t.Fatalf("post-marquee Backspace should leave only Omega, got %v", blockPlainTexts(ed))
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if len(ed.doc.Blocks) != 3 {
		t.Fatalf("Undo should restore all 3 blocks after marquee delete, got %d", len(ed.doc.Blocks))
	}

	// 5. Upward marquee drag from blank tail below Omega up to List B sets anchor=Omega, head=List B!
	rOmega := ed.selectableRects[ed.doc.Blocks[2].ID]
	rListB = ed.selectableRects[ed.doc.Blocks[1].Children[1].ID]
	tailY := ed.outerContentOrigin.Y + rOmega.Y + rOmega.H + 30
	upEndY := ed.outerContentOrigin.Y + rListB.Y + rListB.H*0.5
	tt.Press(startX, tailY)
	tt.Frame()
	tt.Move(endX, upEndY)
	tt.Frame()
	tt.Release(endX, upEndY)
	tt.Frame()
	if ed.multiSelAnchorID != ed.doc.Blocks[2].ID || ed.multiSelHeadID != ed.doc.Blocks[1].Children[1].ID {
		t.Fatalf("upward marquee should preserve anchor=Omega head=List B, got anchor=%s head=%s", ed.multiSelAnchorID, ed.multiSelHeadID)
	}

	// 6. Plain click on blank tail clears selection and focuses trailing editable block (Omega).
	tt.ClickAt(endX, tailY)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 0 {
		t.Fatalf("plain blank click should clear selection, got %v", ed.selectedBlockIDs)
	}
	if ed.focusedBlockID != ed.doc.Blocks[2].ID {
		t.Fatalf("plain blank click should focus trailing Omega paragraph, got %s", ed.focusedBlockID)
	}

	// 7. ReadOnly mode marquee drag selects & copies without allowing Backspace mutation.
	roEd, roTT, _, _ := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("RO One"),
		NewParagraphBlock("RO Two"),
	}, true, nil)
	r0 := roEd.selectableRects[roEd.doc.Blocks[0].ID]
	r1 := roEd.selectableRects[roEd.doc.Blocks[1].ID]
	roTT.Press(12, roEd.outerContentOrigin.Y+r0.Y+4)
	roTT.Frame()
	roTT.Move(roEd.outerContentOrigin.X+r1.X+80, roEd.outerContentOrigin.Y+r1.Y+r1.H*0.5)
	roTT.Frame()
	roTT.Release(roEd.outerContentOrigin.X+r1.X+80, roEd.outerContentOrigin.Y+r1.Y+r1.H*0.5)
	roTT.Frame()
	if len(roEd.selectedBlockIDs) != 2 {
		t.Fatalf("expected ReadOnly marquee to select both blocks, got %d", len(roEd.selectedBlockIDs))
	}
	roTT.Key(ui.Cmd, ui.KeyC)
	roTT.Frame()
	if !strings.Contains(roTT.Clipboard(), "RO One") || !strings.Contains(roTT.Clipboard(), "RO Two") {
		t.Fatalf("expected ReadOnly marquee Cmd+C to copy both blocks, got %q", roTT.Clipboard())
	}
	roTT.Key(0, ui.KeyBackspace)
	roTT.Frame()
	if len(roEd.doc.Blocks) != 2 {
		t.Fatalf("ReadOnly Backspace must not delete blocks")
	}
}

func TestMouseCrossBlockDragSelection(t *testing.T) {
	ed, tt, _, _ := newUndoMultiSelHarness(t, []*BlockNode{
		NewParagraphBlock("First paragraph line"),
		NewBulletListBlock("Bullet Alpha", "Bullet Beta", "Bullet Gamma"),
		NewCodeBlock("go", "fmt.Println(42)"),
		NewParagraphBlock("Last paragraph line"),
	}, false, nil)

	idP0 := ed.doc.Blocks[0].ID
	idB0 := ed.doc.Blocks[1].Children[0].ID
	idB1 := ed.doc.Blocks[1].Children[1].ID
	idB2 := ed.doc.Blocks[1].Children[2].ID
	idCode := ed.doc.Blocks[2].ID
	idLast := ed.doc.Blocks[3].ID

	rP0 := ed.selectableRects[idP0]
	rB1 := ed.selectableRects[idB1]
	rCode := ed.selectableRects[idCode]
	rLast := ed.selectableRects[idLast]

	// 1. Press inside Paragraph 0 and move horizontally -> stays intra-block text selection!
	p0StartX := ed.outerContentOrigin.X + rP0.X + 12
	p0MidY := ed.outerContentOrigin.Y + rP0.Y + rP0.H*0.5
	tt.Press(p0StartX, p0MidY)
	tt.Frame()
	tt.Move(p0StartX+70, p0MidY)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 0 {
		t.Fatalf("horizontal drag inside single paragraph must stay intra-block, got selectedBlockIDs=%v", ed.selectedBlockIDs)
	}
	stP0 := ed.richStates[idP0]
	if stP0 == nil {
		t.Fatalf("expected rich state for Paragraph 0")
	}
	a0, z0 := stP0.doc.Selection()
	if a0 == z0 {
		t.Fatalf("expected non-empty intra-block text selection on horizontal drag inside Paragraph 0")
	}

	// 2. Continue dragging vertically down into Bullet Beta -> promotes to {P0, Bullet Alpha, Bullet Beta},
	//    collapses P0 intra-block highlight, and lets immediate Cmd+C / Backspace work!
	b1MidX := ed.outerContentOrigin.X + rB1.X + 50
	b1MidY := ed.outerContentOrigin.Y + rB1.Y + rB1.H*0.5
	tt.Move(b1MidX, b1MidY)
	tt.Frame()
	tt.Release(b1MidX, b1MidY)
	tt.Frame()

	if len(ed.selectedBlockIDs) != 3 || !ed.selectedBlockIDs[idP0] || !ed.selectedBlockIDs[idB0] || !ed.selectedBlockIDs[idB1] || ed.selectedBlockIDs[idB2] {
		t.Fatalf("cross-block drag P0->Bullet Beta should select {P0, Bullet Alpha, Bullet Beta}, got %v", ed.selectedBlockIDs)
	}
	a1, z1 := stP0.doc.Selection()
	if a1 != z1 {
		t.Fatalf("expected Paragraph 0 intra-block text selection collapsed after cross-block drag, got (%d,%d)", a1, z1)
	}
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	clip := tt.Clipboard()
	if !strings.Contains(clip, "First paragraph line") || !strings.Contains(clip, "- Bullet Beta") || strings.Contains(clip, "Bullet Gamma") {
		t.Fatalf("unexpected cross-block Cmd+C clipboard:\n%s", clip)
	}

	// 3. Dragging slightly below the LAST paragraph stays intra-block (never falsely enters multi-block)!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	lastX := ed.outerContentOrigin.X + rLast.X + 12
	lastY := ed.outerContentOrigin.Y + rLast.Y + rLast.H*0.5
	tt.Press(lastX, lastY)
	tt.Frame()
	tt.Move(lastX+80, ed.outerContentOrigin.Y+rLast.Y+rLast.H+16)
	tt.Frame()
	tt.Release(lastX+80, ed.outerContentOrigin.Y+rLast.Y+rLast.H+16)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 0 {
		t.Fatalf("dragging slightly below last block must stay intra-block, got %v", ed.selectedBlockIDs)
	}

	// 4. Cross-block drag starting inside CodeBlock text down into Last paragraph selects {CodeBlock, Last} cleanly!
	// Clear step 3's intra-block selection first so its floating format toolbar above Last does not cover the compact 1-line CodeBlock.
	if stLast := ed.richStates[idLast]; stLast != nil {
		stLast.doc.SetSelection(0, 0)
	}
	tt.Frame()
	codeX := ed.outerContentOrigin.X + rCode.X + 68
	codeY := ed.outerContentOrigin.Y + rCode.Y + rCode.H*0.5
	tt.Press(codeX, codeY)
	tt.Frame()
	tt.Move(lastX+20, lastY)
	tt.Frame()
	tt.Release(lastX+20, lastY)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 2 || !ed.selectedBlockIDs[idCode] || !ed.selectedBlockIDs[idLast] {
		t.Fatalf("cross-block drag from CodeBlock to Last paragraph should select {Code, Last}, got %v", ed.selectedBlockIDs)
	}
	if cs := ed.codeStates[idCode]; cs != nil && !cs.edState.Selection().Empty() {
		t.Fatalf("expected CodeBlock intra-block selection collapsed after cross-block drag, got %+v", cs.edState.Selection())
	}
}

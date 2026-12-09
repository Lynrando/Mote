package editor

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
)

func TestIssue31PerItemListGutterHandlesNoTaskHoverBoxAndZeroDeadZone(t *testing.T) {
	p0 := NewParagraphBlock("First paragraph line")
	p1 := NewParagraphBlock("Second paragraph line")
	bList := NewBulletListBlock("Bullet one", "Bullet two", "Bullet three")
	oList := NewOrderedListBlock(1, "Step one", "Step two", "Step three")
	tList := &BlockNode{
		ID:   nextBlockID(),
		Type: "taskList",
		Children: []*BlockNode{
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{NewParagraphBlock("Todo alpha")}},
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": false}, Children: []*BlockNode{NewParagraphBlock("Todo beta")}},
			{ID: nextBlockID(), Type: "taskItem", Attrs: map[string]any{"checked": true}, Children: []*BlockNode{NewParagraphBlock("Todo gamma")}},
		},
	}

	doc := &DocumentAST{
		Blocks: []*BlockNode{p0, p1, bList, oList, tList},
	}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue31_lists", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue31_lists",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1000, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Move(4, 4)
	tt.Frame()
	tt.Frame()

	// 1. Verify tight zero-dead-zone rhythm between p0 and p1 (outer gap <= 2pt, padded inside each block).
	rP0, ok0 := findAccessBlock(tt, "paragraph", 0)
	rP1, ok1 := findAccessBlock(tt, "paragraph", 1)
	if !ok0 || !ok1 {
		t.Fatalf("expected paragraphs 0 and 1 in accessibility tree")
	}
	if verticalTextGap := rP1.Y - (rP0.Y + rP0.H); verticalTextGap > 10 {
		t.Fatalf("expected tight Mote paragraph rhythm (<= 10pt text-to-text), got %.1fpt", verticalTextGap)
	}

	// 2. Verify EVERY item (items 0, 1, 2) across bulletList, orderedList, and taskList exposes its own
	//    hover '+' ("Add block below") and '⋮⋮' ("Drag or click for options") aligned with that item!
	//    Paragraph indices: 0=p0, 1=p1, 2..4=bulletList[0..2], 5..7=orderedList[0..2], 8..10=taskList[0..2].
	imgRest := tt.Image()
	for paraIdx := 2; paraIdx <= 10; paraIdx++ {
		itemRect, ok := findAccessBlock(tt, "paragraph", paraIdx)
		if !ok {
			t.Fatalf("missing list item paragraph at index %d", paraIdx)
		}
		tt.Move(itemRect.X+24, itemRect.Y+itemRect.H/2)
		tt.Frame()

		if gotAdd := countAccessByName(tt, "Add block below"); gotAdd != 1 {
			t.Fatalf("paraIdx=%d: expected strictly 1 'Add block below' handle on hovered list item, got %d", paraIdx, gotAdd)
		}
		if gotGrip := countAccessByName(tt, "Drag or click for options"); gotGrip != 1 {
			t.Fatalf("paraIdx=%d: expected strictly 1 'Drag or click for options' handle on hovered list item, got %d", paraIdx, gotGrip)
		}
		addAcc, _ := tt.Access("Add block below")
		gripAcc, _ := tt.Access("Drag or click for options")
		// Handle Y must track THIS specific item row (within 12pt of itemRect.Y), NOT stay stuck at item 0!
		if diffY := addAcc.Bounds.Y - itemRect.Y; diffY < -12 || diffY > 12 {
			t.Fatalf("paraIdx=%d: handle Y (%.1f) not aligned with hovered item Y (%.1f)", paraIdx, addAcc.Bounds.Y, itemRect.Y)
		}
		if gripAcc.Bounds.X <= addAcc.Bounds.X {
			t.Fatalf("paraIdx=%d: expected '+' left of '⋮⋮': add=%+v grip=%+v", paraIdx, addAcc.Bounds, gripAcc.Bounds)
		}

		// For taskList items (paraIdx 8..10), verify hovering does NOT paint a gray full-row background box!
		if paraIdx >= 8 {
			sampleX := int(itemRect.X + itemRect.W - 12)
			sampleY := int(itemRect.Y + itemRect.H/2)
			restPx := imgRest.RGBAAt(sampleX, sampleY)
			hoverPx := tt.Image().RGBAAt(sampleX, sampleY)
			if hoverPx != restPx {
				t.Fatalf("taskItem paraIdx=%d painted unwanted hover row background: rest=%+v hover=%+v", paraIdx, restPx, hoverPx)
			}
		}
	}

	// 3. Click '⋮⋮' on Bullet item 2 (middle item "Bullet two", paraIdx=3) -> Turn into -> Heading 2:
	//    Splits ONLY item 2 into H2 while keeping "Bullet one" above and "Bullet three" below!
	bMidRect, _ := findAccessBlock(tt, "paragraph", 3)
	tt.Move(bMidRect.X+24, bMidRect.Y+8)
	tt.Frame()
	if err := tt.Click("Drag or click for options"); err != nil {
		t.Fatalf("click '⋮⋮' on middle bullet item failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Turn into"); err != nil {
		t.Fatalf("click 'Turn into' failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Heading 2"); err != nil {
		t.Fatalf("click 'Heading 2' failed: %v", err)
	}
	tt.Frame()

	if ed.doc.Blocks[2].Type != "bulletList" || len(ed.doc.Blocks[2].Children) != 1 || ed.doc.Blocks[2].PlainText() != "Bullet one" {
		t.Fatalf("expected leading 1-item bulletList 'Bullet one', got %+v", ed.doc.Blocks[2])
	}
	if ed.doc.Blocks[3].Type != "heading" || ed.doc.Blocks[3].HeadingLevel() != 2 || ed.doc.Blocks[3].PlainText() != "Bullet two" {
		t.Fatalf("expected middle item converted to H2 'Bullet two', got %+v", ed.doc.Blocks[3])
	}
	if ed.doc.Blocks[4].Type != "bulletList" || len(ed.doc.Blocks[4].Children) != 1 || ed.doc.Blocks[4].PlainText() != "Bullet three" {
		t.Fatalf("expected trailing 1-item bulletList 'Bullet three', got %+v", ed.doc.Blocks[4])
	}

	// 4. Click '⋮⋮' on Ordered item 2 ("Step two") -> Delete: removes ONLY "Step two", keeping "Step one" & "Step three"!
	//    Paragraph indices now: 0=p0, 1=p1, 2=Bullet one, 3=Bullet three (H2 is "heading", not "paragraph"!), 4..6=Step one..three.
	step2Rect, okStep2 := findAccessBlock(tt, "paragraph", 5)
	if !okStep2 {
		t.Fatalf("missing ordered list item 'Step two'")
	}
	tt.Move(step2Rect.X+24, step2Rect.Y+8)
	tt.Frame()
	if err := tt.Click("Drag or click for options"); err != nil {
		t.Fatalf("click '⋮⋮' on 'Step two' failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete block"); err != nil {
		t.Fatalf("click 'Delete block' on 'Step two' failed: %v", err)
	}
	tt.Frame()

	ordBlk := ed.doc.Blocks[5]
	if ordBlk.Type != "orderedList" || len(ordBlk.Children) != 2 ||
		ordBlk.Children[0].PlainText() != "Step one" || ordBlk.Children[1].PlainText() != "Step three" {
		t.Fatalf("expected orderedList to retain ['Step one', 'Step three'], got %+v", ordBlk.Children)
	}

	// 5. Click '+' on Todo item 1 ("Todo alpha") -> inserts a new sibling taskItem below it and opens Slash menu!
	todoAlphaRect, okTodo0 := findAccessBlock(tt, "paragraph", 6)
	if !okTodo0 {
		t.Fatalf("missing taskItem 'Todo alpha'")
	}
	tt.Move(todoAlphaRect.X+24, todoAlphaRect.Y+8)
	tt.Frame()
	if err := tt.Click("Add block below"); err != nil {
		t.Fatalf("click '+' on 'Todo alpha' failed: %v", err)
	}
	tt.Frame()

	taskBlk := ed.doc.Blocks[6]
	if taskBlk.Type != "taskList" || len(taskBlk.Children) != 4 {
		t.Fatalf("expected 4 taskItems after clicking '+' on item 0, got %d", len(taskBlk.Children))
	}
	if !ed.slashMenu.open || !ed.slashMenu.fromHandle || ed.focusedBlockID != taskBlk.Children[1].Children[0].ID {
		t.Fatalf("expected Slash menu open and focused on newly inserted taskItem[1], got slash=%+v focus=%s",
			ed.slashMenu, ed.focusedBlockID)
	}

	// 6. Drag '⋮⋮' on Ordered item 0 ("Step one") below Ordered item 1 ("Step three") -> reorders list items!
	ed.slashMenu.open = false
	ed.slashMenu.fromHandle = false
	tt.Frame()
	ordStep1Rect, _ := findAccessBlock(tt, "paragraph", 4)
	ordStep3Rect, _ := findAccessBlock(tt, "paragraph", 5)
	tt.Move(ordStep1Rect.X+24, ordStep1Rect.Y+8)
	tt.Frame()
	gripStep1, okGrip1 := tt.Access("Drag or click for options")
	if !okGrip1 {
		t.Fatalf("expected grip handle on 'Step one'")
	}
	gx, gy := gripStep1.Bounds.X+gripStep1.Bounds.W/2, gripStep1.Bounds.Y+gripStep1.Bounds.H/2
	dropX := ordStep3Rect.X + 40
	dropY := ordStep3Rect.Y + ordStep3Rect.H - 2
	tt.Press(gx, gy)
	tt.Frame()
	tt.Move(dropX, dropY)
	tt.Frame()
	tt.Release(dropX, dropY)
	tt.Frame()
	if ordBlk.Children[0].PlainText() != "Step three" || ordBlk.Children[1].PlainText() != "Step one" {
		t.Fatalf("expected dragging 'Step one' below 'Step three' to reorder items, got [%q, %q]",
			ordBlk.Children[0].PlainText(), ordBlk.Children[1].PlainText())
	}
}

func TestIssue31TableKeyboardFlowSlashFocusAndContextRowColActions(t *testing.T) {
	upAtStart := 0
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue31_tbl", tiptap.EmptyDocBytes())
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue31_tbl",
		PaperWidth: contracts.WidthStandard,
		OnUpAtDocStart: func() {
			upAtStart++
		},
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1000, 760, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Insert Table via '/table' Slash command -> immediately focuses cell (0, 0)!
	p0 := ed.doc.Blocks[0]
	ed.focusedBlockID = p0.ID
	ed.requestFocusBlockID = p0.ID
	tt.Frame()
	tt.Type("/table")
	tt.Frame()
	if err := tt.Click("Table"); err != nil {
		t.Fatalf("click 'Table' in slash menu failed: %v", err)
	}
	tt.Frame()

	tbl := ed.doc.Blocks[0]
	if tbl.Type != "table" || len(tbl.Children) != 3 || len(tbl.Children[0].Children) != 3 {
		t.Fatalf("expected 3x3 table created by /table, got %+v", tbl)
	}
	cellPara := func(r, c int) *BlockNode {
		return tbl.Children[r].Children[c].Children[0]
	}
	if ed.focusedBlockID != cellPara(0, 0).ID {
		t.Fatalf("expected /table to immediately focus cell (0,0) (%s), got %s", cellPara(0, 0).ID, ed.focusedBlockID)
	}

	// 2. Shift+Tab at (0, 0) stays inside (0, 0); Up at row 0 of block-0 table fires OnUpAtDocStart!
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if ed.focusedBlockID != cellPara(0, 0).ID {
		t.Fatalf("expected Shift+Tab at (0,0) to keep focus on (0,0)")
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if upAtStart != 1 {
		t.Fatalf("expected Up on row 0 of doc-start table to invoke OnUpAtDocStart once, got %d", upAtStart)
	}

	// Re-focus (0, 0) and Tab across all 9 cells; 9th Tab at final cell (2, 2) auto-appends row 3 and focuses (3, 0)!
	ed.focusTableCell(tbl, 0, 0, false)
	tt.Frame()
	for step := 1; step <= 8; step++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		wantR, wantC := step/3, step%3
		if ed.focusedBlockID != cellPara(wantR, wantC).ID {
			t.Fatalf("Tab step %d: expected focus on (%d,%d) (%s), got %s",
				step, wantR, wantC, cellPara(wantR, wantC).ID, ed.focusedBlockID)
		}
	}
	// Now at final cell (2, 2) -> press Tab -> auto-appends row 3!
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(tbl.Children) != 4 {
		t.Fatalf("expected Tab at final cell (2,2) to auto-append 4th row, got %d rows", len(tbl.Children))
	}
	if ed.focusedBlockID != cellPara(3, 0).ID {
		t.Fatalf("expected focus on newly appended (3,0) (%s), got %s", cellPara(3, 0).ID, ed.focusedBlockID)
	}

	// Shift+Tab from (3, 0) steps back to (2, 2)!
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if ed.focusedBlockID != cellPara(2, 2).ID {
		t.Fatalf("expected Shift+Tab from (3,0) to focus (2,2), got %s", ed.focusedBlockID)
	}

	// 3. Up / Down vertical same-column navigation + Cmd+Enter exit below table!
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if ed.focusedBlockID != cellPara(1, 2).ID {
		t.Fatalf("expected Up from (2,2) to focus (1,2), got %s", ed.focusedBlockID)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.focusedBlockID != cellPara(2, 2).ID {
		t.Fatalf("expected Down from (1,2) to focus (2,2), got %s", ed.focusedBlockID)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.focusedBlockID != cellPara(3, 2).ID {
		t.Fatalf("expected Down from (2,2) to focus (3,2), got %s", ed.focusedBlockID)
	}

	// Cmd+Enter inside table inserts a new paragraph immediately after tbl and focuses it!
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].Type != "paragraph" || ed.focusedBlockID != ed.doc.Blocks[1].ID {
		t.Fatalf("expected Cmd+Enter inside table to insert & focus paragraph below table; blocks=%d focus=%s",
			len(ed.doc.Blocks), ed.focusedBlockID)
	}
	// Up from paragraph below table enters table, then Down from bottom row exits back to paragraph below!
	ed.focusTableCell(tbl, 3, 1, true)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.focusedBlockID != ed.doc.Blocks[1].ID {
		t.Fatalf("expected Down on final row (3,1) to exit to block below table (%s), got %s",
			ed.doc.Blocks[1].ID, ed.focusedBlockID)
	}

	// 4. Context-aware active-row / active-column actions in table-actions-popover!
	cellPara(1, 1).Inlines = []InlineNode{{Type: "text", Text: "AnchorCell"}}
	ed.rebuildRichStateFromAST(cellPara(1, 1), 0)
	ed.focusTableCell(tbl, 1, 1, true)
	tt.Frame()

	ed.tableMenuID = tbl.ID
	tt.Frame()
	for _, wantItem := range []string{
		"Header row",
		"Insert row above",
		"Insert row below",
		"Insert column left",
		"Insert column right",
		"Delete row",
		"Delete column",
		"Delete table",
	} {
		if !tt.HasText(wantItem) {
			t.Fatalf("missing %q in table-actions-popover; texts=%v", wantItem, tt.Texts())
		}
	}

	// Insert row above (1, 1) -> 5 rows, "AnchorCell" shifts down to (2, 1)!
	if err := tt.Click("Insert row above"); err != nil {
		t.Fatalf("click 'Insert row above' failed: %v", err)
	}
	tt.Frame()
	if len(tbl.Children) != 5 || cellPara(2, 1).PlainText() != "AnchorCell" {
		t.Fatalf("expected 5 rows with 'AnchorCell' shifted to (2,1), got rows=%d text=%q",
			len(tbl.Children), cellPara(2, 1).PlainText())
	}

	// Focus (2, 1), open menu -> Insert column left -> 4 cols, "AnchorCell" shifts right to (2, 2)!
	ed.focusTableCell(tbl, 2, 1, true)
	ed.tableMenuID = tbl.ID
	tt.Frame()
	if err := tt.Click("Insert column left"); err != nil {
		t.Fatalf("click 'Insert column left' failed: %v", err)
	}
	tt.Frame()
	if len(tbl.Children[0].Children) != 4 || cellPara(2, 2).PlainText() != "AnchorCell" {
		t.Fatalf("expected 4 cols with 'AnchorCell' shifted to (2,2), got cols=%d", len(tbl.Children[0].Children))
	}

	// Delete newly inserted empty row 1 & col 1 -> restores 4x3 with "AnchorCell" back at (1, 1)!
	ed.focusTableCell(tbl, 1, 1, false)
	ed.tableMenuID = tbl.ID
	tt.Frame()
	if err := tt.Click("Delete row"); err != nil {
		t.Fatalf("click 'Delete row' failed: %v", err)
	}
	tt.Frame()
	ed.focusTableCell(tbl, 1, 1, false)
	ed.tableMenuID = tbl.ID
	tt.Frame()
	if err := tt.Click("Delete column"); err != nil {
		t.Fatalf("click 'Delete column' failed: %v", err)
	}
	tt.Frame()
	if len(tbl.Children) != 4 || len(tbl.Children[0].Children) != 3 || cellPara(1, 1).PlainText() != "AnchorCell" {
		t.Fatalf("expected 4x3 table with 'AnchorCell' back at (1,1), got %dx%d text=%q",
			len(tbl.Children), len(tbl.Children[0].Children), cellPara(1, 1).PlainText())
	}
}

func TestIssue31CodeBlockEscapeMermaidDefaultPreviewCalloutExitAndToggleCmdEnter(t *testing.T) {
	pAbove := NewParagraphBlock("Above code")
	cb := NewCodeBlock("go", "line1\nline2")
	pBelow := NewParagraphBlock("Below code")
	mmdNonEmpty := NewCodeBlock("mermaid", "flowchart LR\n  A --> B")
	mmdEmpty := NewCodeBlock("mermaid", "")
	coEmpty := NewCalloutBlock("info", "ℹ️", "")
	tog := NewToggleBlock("Toggle summary", true)

	doc := &DocumentAST{
		Blocks: []*BlockNode{pAbove, cb, pBelow, mmdNonEmpty, mmdEmpty, coEmpty, tog},
	}
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
	})
	ed.SetDocument("n_issue31_code", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue31_code",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1000, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Non-empty Mermaid defaults to Preview mode (1), while empty Mermaid defaults to Split mode (0)!
	mmdLoaded := ed.doc.Blocks[3]
	mmdBlank := ed.doc.Blocks[4]
	if got := ed.codeStates[mmdLoaded.ID].mermaidMode; got != 1 {
		t.Fatalf("expected non-empty Mermaid block to default to Preview mode (1), got %d", got)
	}
	if got := ed.codeStates[mmdBlank.ID].mermaidMode; got != 0 {
		t.Fatalf("expected empty Mermaid block to default to Split mode (0), got %d", got)
	}

	// 2. Code block Up on line 0 -> pAbove; Down on last line -> pBelow; Cmd+Enter -> inserts paragraph below!
	aboveBlk := ed.doc.Blocks[0]
	codeBlk := ed.doc.Blocks[1]
	belowBlk := ed.doc.Blocks[2]

	ed.focusBlockWithCaret(codeBlk, false) // line 0, offset 0
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if ed.focusedBlockID != aboveBlk.ID {
		t.Fatalf("expected Up at line 0 of codeBlock to focus pAbove (%s), got %s", aboveBlk.ID, ed.focusedBlockID)
	}

	ed.focusBlockWithCaret(codeBlk, true) // end of line 1 (last line)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.focusedBlockID != belowBlk.ID {
		t.Fatalf("expected Down on last line of codeBlock to focus pBelow (%s), got %s", belowBlk.ID, ed.focusedBlockID)
	}

	// Cmd+Enter inside codeBlock inserts & focuses a new empty paragraph immediately after codeBlk!
	ed.focusBlockWithCaret(codeBlk, true)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	insertedAfterCode := ed.doc.Blocks[2]
	if insertedAfterCode.Type != "paragraph" || !insertedAfterCode.IsEmptyParagraph() || ed.focusedBlockID != insertedAfterCode.ID {
		t.Fatalf("expected Cmd+Enter in codeBlock to insert & focus empty paragraph at index 2, got %+v focus=%s",
			insertedAfterCode, ed.focusedBlockID)
	}

	// Empty codeBlock + Backspace converts back to empty paragraph (and Undo restores codeBlock)!
	emptyCB := NewCodeBlock("python", "")
	ed.doc.InsertBlockAfter(insertedAfterCode.ID, emptyCB)
	ed.focusBlockWithCaret(emptyCB, false)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	unwrappedCB := ed.doc.Blocks[3]
	if unwrappedCB.Type != "paragraph" || ed.focusedBlockID != unwrappedCB.ID {
		t.Fatalf("expected Backspace on empty codeBlock to convert to focused paragraph, got type=%q focus=%s",
			unwrappedCB.Type, ed.focusedBlockID)
	}
	ed.Undo()
	tt.Frame()
	if ed.doc.Blocks[3].Type != "codeBlock" {
		t.Fatalf("expected Undo to restore converted codeBlock, got %q", ed.doc.Blocks[3].Type)
	}

	// 3. Callout with 1 empty paragraph: pressing Enter exits cleanly into a new paragraph below callout!
	var coBlk *BlockNode
	var coIdx int
	for i, b := range ed.doc.Blocks {
		if b.Type == "callout" {
			coBlk = b
			coIdx = i
			break
		}
	}
	coChild := coBlk.Children[0]
	ed.focusBlockWithCaret(coChild, false)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(coBlk.Children) != 1 {
		t.Fatalf("expected empty single-child callout NOT to accumulate extra empty children, got %d", len(coBlk.Children))
	}
	afterCallout := ed.doc.Blocks[coIdx+1]
	if afterCallout.Type != "paragraph" || ed.focusedBlockID != afterCallout.ID {
		t.Fatalf("expected Enter on empty callout to focus new paragraph below callout, got %+v focus=%s",
			afterCallout, ed.focusedBlockID)
	}

	// 4. Cmd+Enter inside Toggle summary toggles open/closed state!
	togBlk := ed.doc.Blocks[len(ed.doc.Blocks)-1]
	sum, _ := togBlk.ToggleParts()
	ed.focusBlockWithCaret(sum, true)
	tt.Frame()
	if !togBlk.IsToggleOpen() {
		t.Fatalf("expected toggle initially open")
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if togBlk.IsToggleOpen() {
		t.Fatalf("expected Cmd+Enter in toggle summary to close toggle")
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if !togBlk.IsToggleOpen() {
		t.Fatalf("expected second Cmd+Enter in toggle summary to re-open toggle")
	}
}

func TestIssue31LiveInlineMarkdownAutoFormattingAndUndo(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue31_md", tiptap.EmptyDocBytes())
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue31_md",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	cases := []struct {
		typed    string
		wantText string
		wantMark string
	}{
		{"**bold**", "bold", "bold"},
		{"__strong__", "strong", "bold"},
		{"*italic*", "italic", "italic"},
		{"`code`", "code", "code"},
		{"~~strike~~", "strike", "strike"},
	}

	for _, tc := range cases {
		ed.SetDocument("n_issue31_md_"+tc.wantText, tiptap.EmptyDocBytes())
		props.NoteID = "n_issue31_md_" + tc.wantText
		tt.Frame()

		blk := ed.doc.Blocks[0]
		ed.focusBlockWithCaret(blk, false)
		tt.Frame()

		// Type character-by-character just like a real user (verifying '**bold*' never misfires italic!).
		for _, ch := range tc.typed {
			tt.Type(string(ch))
			tt.Frame()
		}

		blk = ed.doc.Blocks[0]
		if len(blk.Inlines) != 1 || blk.Inlines[0].Text != tc.wantText || !hasMarkType(blk.Inlines[0].Marks, tc.wantMark) {
			t.Fatalf("%s: expected 1 inline %q with mark %q, got %+v", tc.typed, tc.wantText, tc.wantMark, blk.Inlines)
		}

		// Verify ⌘Z undoes auto-formatting back to literal Markdown characters!
		tt.Key(ui.Cmd, ui.KeyZ)
		tt.Frame()
		if gotLit := ed.doc.Blocks[0].PlainText(); gotLit != tc.typed {
			t.Fatalf("%s: expected ⌘Z to restore literal %q, got %q", tc.typed, tc.typed, gotLit)
		}
		if len(ed.doc.Blocks[0].Inlines) > 0 && hasMarkType(ed.doc.Blocks[0].Inlines[0].Marks, tc.wantMark) {
			t.Fatalf("%s: expected literal text after ⌘Z to have no %q mark, got %+v", tc.typed, tc.wantMark, ed.doc.Blocks[0].Inlines)
		}

		// Redo re-applies the formatted mark!
		tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
		tt.Frame()
		if len(ed.doc.Blocks[0].Inlines) != 1 || !hasMarkType(ed.doc.Blocks[0].Inlines[0].Marks, tc.wantMark) {
			t.Fatalf("%s: expected Redo to restore %q mark, got %+v", tc.typed, tc.wantMark, ed.doc.Blocks[0].Inlines)
		}

		// Also verify live typing directly after closing delimiter clears the mark automatically!
		ed.SetDocument("n_issue31_md_tail_"+tc.wantText, tiptap.EmptyDocBytes())
		props.NoteID = "n_issue31_md_tail_" + tc.wantText
		tt.Frame()
		ed.focusBlockWithCaret(ed.doc.Blocks[0], false)
		tt.Frame()
		for _, ch := range tc.typed + " plain" {
			tt.Type(string(ch))
			tt.Frame()
		}
		inlines := ed.doc.Blocks[0].Inlines
		if len(inlines) != 2 || inlines[0].Text != tc.wantText || !hasMarkType(inlines[0].Marks, tc.wantMark) ||
			inlines[1].Text != " plain" || len(inlines[1].Marks) != 0 {
			t.Fatalf("%s: expected auto-cleared typing attributes so ' plain' has zero marks, got %+v", tc.typed, inlines)
		}
	}
}

func TestIssue31MultiBlockStructuredMarkdownPasteAndUndo(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue31_paste", tiptap.EmptyDocBytes())
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue31_paste",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 960, 680, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	p0 := ed.doc.Blocks[0]
	ed.focusBlockWithCaret(p0, false)
	tt.Frame()

	mdClip := "# Heading\n\n- item 1\n- item 2\n\n```go\nfmt.Println()\n```"
	tt.SetClipboard(mdClip)
	tt.Command("paste")
	tt.Frame()

	if len(ed.doc.Blocks) != 3 {
		t.Fatalf("expected 3 structured blocks from Markdown paste, got %d (%+v)", len(ed.doc.Blocks), ed.doc.Blocks)
	}
	if ed.doc.Blocks[0].Type != "heading" || ed.doc.Blocks[0].HeadingLevel() != 1 || ed.doc.Blocks[0].PlainText() != "Heading" {
		t.Fatalf("block[0] mismatch: %+v", ed.doc.Blocks[0])
	}
	if ed.doc.Blocks[1].Type != "bulletList" || len(ed.doc.Blocks[1].Children) != 2 ||
		ed.doc.Blocks[1].Children[0].PlainText() != "item 1" || ed.doc.Blocks[1].Children[1].PlainText() != "item 2" {
		t.Fatalf("block[1] bulletList mismatch: %+v", ed.doc.Blocks[1])
	}
	if ed.doc.Blocks[2].Type != "codeBlock" || ed.doc.Blocks[2].AttrString("language") != "go" ||
		strings.TrimSpace(ed.doc.Blocks[2].CodeText()) != "fmt.Println()" {
		t.Fatalf("block[2] codeBlock mismatch: type=%q lang=%q code=%q",
			ed.doc.Blocks[2].Type, ed.doc.Blocks[2].AttrString("language"), ed.doc.Blocks[2].CodeText())
	}
	if ed.focusedBlockID != ed.doc.Blocks[2].ID {
		t.Fatalf("expected focus moved to end of last pasted block (%s), got %s", ed.doc.Blocks[2].ID, ed.focusedBlockID)
	}
	if ed.history.UndoLen() != 1 {
		t.Fatalf("expected structured paste to record strictly 1 undo step, got %d", ed.history.UndoLen())
	}

	// Single Undo restores initial empty paragraph!
	ed.Undo()
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || !ed.doc.Blocks[0].IsEmptyParagraph() {
		t.Fatalf("expected single Undo to restore initial empty paragraph, got %+v", ed.doc.Blocks)
	}

	// Also verify mid-paragraph split paste with GFM pipe table!
	ed.SetDocument("n_issue31_paste_split", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{NewParagraphBlock("BeforeAfter")},
	}))
	props.NoteID = "n_issue31_paste_split"
	tt.Frame()

	midBlk := ed.doc.Blocks[0]
	stMid := ed.getOrSyncRichState(midBlk)
	ed.focusBlockWithCaret(midBlk, false)
	stMid.doc.SetSelection(6, 6) // between "Before" and "After"
	tt.Frame()

	tt.SetClipboard("| Col A | Col B |\n| --- | --- |\n| 1 | 2 |")
	tt.Command("paste")
	tt.Frame()

	if len(ed.doc.Blocks) != 3 ||
		ed.doc.Blocks[0].PlainText() != "Before" ||
		ed.doc.Blocks[1].Type != "table" ||
		ed.doc.Blocks[2].PlainText() != "After" {
		t.Fatalf("expected ['Before', table, 'After'] after mid-paragraph table paste, got %+v", ed.doc.Blocks)
	}
}

func TestIssue31ProgressiveCmdAMultiBlockCopyDeleteAndUndo(t *testing.T) {
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewHeadingBlock(1, "Architecture"),
			NewParagraphBlock("Select paragraph first"),
			NewBulletListBlock("Point A", "Point B"),
			NewCodeBlock("go", "package main"),
		},
	}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue31_cmda", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue31_cmda",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1000, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	para := ed.doc.Blocks[1]
	ed.focusBlockWithCaret(para, false)
	stPara := ed.getOrSyncRichState(para)
	stPara.doc.SetSelection(3, 3)
	tt.Frame()

	// 1. First ⌘+A selects ONLY the text [0..n] of the current paragraph!
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	a, z := stPara.doc.Selection()
	if min(a, z) != 0 || max(a, z) != stPara.doc.Text().Len() {
		t.Fatalf("expected 1st ⌘A to select full paragraph text [0..%d], got (%d,%d)",
			stPara.doc.Text().Len(), a, z)
	}
	if len(ed.selectedBlockIDs) != 0 {
		t.Fatalf("expected 0 multi-selected blocks after 1st ⌘A, got %d", len(ed.selectedBlockIDs))
	}

	// 2. Second ⌘+A elevates selection to ALL selectable units in the document
	// (Heading, Paragraph, Bullet Item A, Bullet Item B, CodeBlock = 5 units).
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 5 {
		t.Fatalf("expected 2nd ⌘A to select all 5 selectable units, got %d", len(ed.selectedBlockIDs))
	}

	// 3. ⌘+C copies all selected blocks serialized as clean Markdown!
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	copiedMD := tt.Clipboard()
	for _, wantFrag := range []string{"# Architecture", "Select paragraph first", "- Point A", "```go"} {
		if !strings.Contains(copiedMD, wantFrag) {
			t.Fatalf("expected ⌘C Markdown clipboard to contain %q, got:\n%s", wantFrag, copiedMD)
		}
	}

	// 4. Backspace deletes all selected blocks in ONE undoable step, leaving 1 focused empty paragraph!
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 0 {
		t.Fatalf("expected selectedBlockIDs cleared after Backspace delete")
	}
	if len(ed.doc.Blocks) != 1 || !ed.doc.Blocks[0].IsEmptyParagraph() {
		t.Fatalf("expected 1 empty paragraph remaining after multi-block delete, got %+v", ed.doc.Blocks)
	}
	if ed.focusedBlockID != ed.doc.Blocks[0].ID {
		t.Fatalf("expected surviving empty paragraph focused (%s), got %s", ed.doc.Blocks[0].ID, ed.focusedBlockID)
	}

	// 5. Single ⌘+Z restores all 4 blocks!
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if len(ed.doc.Blocks) != 4 ||
		ed.doc.Blocks[0].PlainText() != "Architecture" ||
		ed.doc.Blocks[1].PlainText() != "Select paragraph first" ||
		ed.doc.Blocks[2].Type != "bulletList" ||
		ed.doc.Blocks[3].Type != "codeBlock" {
		t.Fatalf("expected single ⌘Z to restore all 4 blocks, got %+v", ed.doc.Blocks)
	}

	// 6. Re-select all blocks, then verify Escape clears multi-block selection!
	ed.selectAllBlocks()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(ed.selectedBlockIDs) != 0 {
		t.Fatalf("expected Escape to clear selectedBlockIDs, got %d", len(ed.selectedBlockIDs))
	}
}

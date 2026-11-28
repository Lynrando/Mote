package editor

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/theme"
)

type issue25LayoutSnapshot struct {
	colList ui.Rect
	col0    ui.Rect
	col1    ui.Rect
	div0    ui.Rect
	above   ui.Rect
	left    ui.Rect
	right   ui.Rect
	below   ui.Rect
}

func assertExactRectEqual(t *testing.T, stateName, elemName string, want, got ui.Rect) {
	t.Helper()
	if want.X != got.X || want.Y != got.Y || want.W != got.W || want.H != got.H {
		t.Fatalf("%s: %s bounds shifted! want=%+v got=%+v (dX=%.3f dY=%.3f dW=%.3f dH=%.3f)",
			stateName, elemName, want, got,
			got.X-want.X, got.Y-want.Y, got.W-want.W, got.H-want.H)
	}
}

func assertSnapshotZeroShift(t *testing.T, stateName string, base, cur issue25LayoutSnapshot) {
	t.Helper()
	assertExactRectEqual(t, stateName, "col-list", base.colList, cur.colList)
	assertExactRectEqual(t, stateName, "col-0", base.col0, cur.col0)
	assertExactRectEqual(t, stateName, "col-1", base.col1, cur.col1)
	assertExactRectEqual(t, stateName, "col-div-0", base.div0, cur.div0)
	assertExactRectEqual(t, stateName, "Above", base.above, cur.above)
	assertExactRectEqual(t, stateName, "Left", base.left, cur.left)
	assertExactRectEqual(t, stateName, "Right", base.right, cur.right)
	assertExactRectEqual(t, stateName, "Below", base.below, cur.below)
}

func TestIssue25ColumnListZeroLayoutShiftAndFlushLeftAlignment(t *testing.T) {
	aboveBlk := NewParagraphBlock("Above")
	cl := NewColumnList(2)
	cl.Children[0].Children = []*BlockNode{NewParagraphBlock("Left")}
	cl.Children[1].Children = []*BlockNode{NewParagraphBlock("Right")}
	belowBlk := NewParagraphBlock("Below")

	doc := &DocumentAST{
		Blocks: []*BlockNode{aboveBlk, cl, belowBlk},
	}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue25_geo", EncodeDocument(doc))

	// Re-grab decoded IDs from ed.doc
	clNode := ed.doc.Blocks[1]
	col0ID := clNode.Children[0].ID
	col1ID := clNode.Children[1].ID

	props := contracts.BlockEditorProps{
		NoteID:     "n_issue25_geo",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1040, 680, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	capture := func(label string) issue25LayoutSnapshot {
		t.Helper()
		clAcc, okCL := tt.Access("col-list-" + clNode.ID)
		c0Acc, okC0 := tt.Access("col-" + col0ID)
		c1Acc, okC1 := tt.Access("col-" + col1ID)
		dvAcc, okDV := tt.Access("col-div-" + clNode.ID + "-0")
		aboveR, okP0 := findAccessBlock(tt, "paragraph", 0)
		leftR, okP1 := findAccessBlock(tt, "paragraph", 1)
		rightR, okP2 := findAccessBlock(tt, "paragraph", 2)
		belowR, okP3 := findAccessBlock(tt, "paragraph", 3)
		if !okCL || !okC0 || !okC1 || !okDV || !okP0 || !okP1 || !okP2 || !okP3 {
			t.Fatalf("%s: missing expected layout nodes: cl=%v c0=%v c1=%v dv=%v p=[%v,%v,%v,%v]",
				label, okCL, okC0, okC1, okDV, okP0, okP1, okP2, okP3)
		}
		if tt.HasText("Add column") || tt.HasText("Equalize widths") || tt.HasText("Unwrap columns") {
			t.Fatalf("%s: removed top column toolbar must never render; texts=%v", label, tt.Texts())
		}
		return issue25LayoutSnapshot{
			colList: clAcc.Bounds,
			col0:    c0Acc.Bounds,
			col1:    c1Acc.Bounds,
			div0:    dvAcc.Bounds,
			above:   aboveR,
			left:    leftR,
			right:   rightR,
			below:   belowR,
		}
	}

	// State (a): Idle with pointer far away at (2, 2)
	tt.Move(2, 2)
	tt.Frame()
	tt.Frame()
	idle := capture("idle")

	// Assert 100% flush left & right alignment with Above and Below paragraphs!
	if idle.left.X != idle.above.X {
		t.Fatalf("Column 0 'Left' paragraph X (%.2f) != 'Above' paragraph X (%.2f) — expected 0.0pt flush left alignment",
			idle.left.X, idle.above.X)
	}
	if idle.below.X != idle.above.X {
		t.Fatalf("'Below' paragraph X (%.2f) != 'Above' paragraph X (%.2f)", idle.below.X, idle.above.X)
	}
	if (idle.right.X + idle.right.W) != (idle.above.X + idle.above.W) {
		t.Fatalf("Column 1 'Right' right-edge (%.2f) != 'Above' right-edge (%.2f)",
			idle.right.X+idle.right.W, idle.above.X+idle.above.W)
	}
	if idle.div0.W != 12 {
		t.Fatalf("expected 12pt resize divider gutter, got W=%.2f", idle.div0.W)
	}

	// Verify divider is completely invisible at rest (center pixel matches background).
	idleImg := tt.Image()
	divCenterX := int(idle.div0.X + idle.div0.W/2)
	divCenterY := int(idle.div0.Y + idle.div0.H/2)
	idleDivPx := idleImg.RGBAAt(divCenterX, divCenterY)

	// State (b): Hovering "Left" paragraph inside Column 0 reveals its own [+] [⋮⋮] handle with 0.0pt shift!
	tt.Move(idle.left.X+24, idle.left.Y+8)
	tt.Frame()
	hoverLeft := capture("hover-left")
	assertSnapshotZeroShift(t, "hover-left", idle, hoverLeft)

	addAcc, hasAdd := tt.Access("Add block below")
	gripAcc, hasGrip := tt.Access("Drag or click for options")
	if !hasAdd || !hasGrip {
		t.Fatalf("expected [+] and [⋮⋮] handles when hovering 'Left' in Column 0; hasAdd=%v hasGrip=%v", hasAdd, hasGrip)
	}
	if addAcc.Bounds.W != 20 || gripAcc.Bounds.W != 18 || addAcc.Bounds.X >= gripAcc.Bounds.X || gripAcc.Bounds.X+gripAcc.Bounds.W > idle.left.X {
		t.Fatalf("expected Column 0 handles (add=%+v grip=%+v) inside left margin <= %.1f", addAcc.Bounds, gripAcc.Bounds, idle.left.X)
	}
	// Divider must NOT draw while merely hovering text inside Column 0!
	if gotPx := tt.Image().RGBAAt(divCenterX, divCenterY); gotPx != idleDivPx {
		t.Fatalf("expected divider invisible while hovering Column 0 text, idle=%+v got=%+v", idleDivPx, gotPx)
	}

	// Also verify hovering "Right" inside Column 1 shows compact 38pt inter-column handle with 0.0pt shift!
	tt.Move(idle.right.X+24, idle.right.Y+8)
	tt.Frame()
	hoverRight := capture("hover-right")
	assertSnapshotZeroShift(t, "hover-right", idle, hoverRight)
	addR, hasAddR := tt.Access("Add block below")
	gripR, hasGripR := tt.Access("Drag or click for options")
	if !hasAddR || !hasGripR {
		t.Fatalf("expected [+] and [⋮⋮] handles when hovering 'Right' in Column 1")
	}
	if addR.Bounds.X < idle.col1.X || gripR.Bounds.X+gripR.Bounds.W > idle.col1.X+columnInnerSlotW+0.5 {
		t.Fatalf("expected Column 1 handles inside compact 38pt inter-column slot [%.1f..%.1f], got add=%+v grip=%+v",
			idle.col1.X, idle.col1.X+columnInnerSlotW, addR.Bounds, gripR.Bounds)
	}

	// State (c): Focused & typing inside "Right" (Column 1) -> 0.0pt shift!
	tt.ClickAt(idle.right.X+20, idle.right.Y+8)
	tt.Frame()
	tt.Type("!")
	tt.Frame()
	focusedRight := capture("focused-typing-right")
	assertSnapshotZeroShift(t, "focused-typing-right", idle, focusedRight)

	// State (d): Hovering the 12pt resize divider -> shows EW cursor & 2pt hairline with 0.0pt shift!
	tt.Move(idle.div0.X+idle.div0.W/2, idle.div0.Y+idle.div0.H/2)
	tt.Frame()
	hoverDiv := capture("hover-divider")
	assertSnapshotZeroShift(t, "hover-divider", idle, hoverDiv)
	if gotCur := tt.Cursor(); gotCur != ui.CursorResizeEW {
		t.Fatalf("expected CursorResizeEW when hovering column divider, got %v", gotCur)
	}
	if hoverDivPx := tt.Image().RGBAAt(divCenterX, divCenterY); hoverDivPx == idleDivPx {
		t.Fatalf("expected visible 2pt resize hairline when hovering divider, pixel unchanged (%+v)", hoverDivPx)
	}
}

func TestIssue25SmoothCursorLockedDividerResizeDoubleClickAndSingleStepUndo(t *testing.T) {
	cl := NewColumnList(2)
	cl.Children[0].Children = []*BlockNode{NewParagraphBlock("Left column")}
	cl.Children[1].Children = []*BlockNode{NewParagraphBlock("Right column")}
	doc := &DocumentAST{Blocks: []*BlockNode{cl}}

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue25_resize", EncodeDocument(doc))
	clNode := ed.doc.Blocks[0]
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue25_resize",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1040, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	divInit, ok := tt.Access("col-div-" + clNode.ID + "-0")
	if !ok {
		t.Fatalf("missing divider col-div-%s-0", clNode.ID)
	}
	clInit, _ := tt.Access("col-list-" + clNode.ID)
	flexPoolW := clInit.Bounds.W - columnDividerWidth

	startX := divInit.Bounds.X + divInit.Bounds.W/2
	startY := divInit.Bounds.Y + divInit.Bounds.H/2

	// Drag divider smoothly across 6 multi-frame steps up to +120pt:
	// Every single frame must lock 1:1 to cursor delta with ZERO oscillation and ZERO intermediate Undo snapshots!
	tt.Move(startX, startY)
	tt.Frame()
	tt.Press(startX, startY)
	tt.Frame()

	for _, stepDX := range []float32{20, 40, 60, 80, 100, 120} {
		tt.Move(startX+stepDX, startY)
		tt.Frame()
		divCur, _ := tt.Access("col-div-" + clNode.ID + "-0")
		actualDX := divCur.Bounds.X - divInit.Bounds.X
		if math.Abs(float64(actualDX-stepDX)) > 0.6 {
			t.Fatalf("step +%.0fpt: divider did not track cursor 1:1! actualDX=%.2f (init=%.2f cur=%.2f)",
				stepDX, actualDX, divInit.Bounds.X, divCur.Bounds.X)
		}
		if ed.history.UndoLen() != 0 {
			t.Fatalf("step +%.0fpt: expected 0 undo entries during PointerMove, got %d", stepDX, ed.history.UndoLen())
		}
	}

	tt.Release(startX+120, startY)
	tt.Frame()

	if ed.history.UndoLen() != 1 {
		t.Fatalf("expected strictly 1 Undo snapshot committed on PointerUp, got %d", ed.history.UndoLen())
	}
	wantLeftPct := 50.0 + float64(120.0/flexPoolW)*100.0
	gotWidths := ColumnWidths(ed.doc.Blocks[0])
	if math.Abs(gotWidths[0]-wantLeftPct) > 0.15 {
		t.Fatalf("expected persisted left width ~%.2f%%, got %v", wantLeftPct, gotWidths)
	}

	// Single-step Undo restores exact 50/50 widths and pixel position!
	ed.Undo()
	tt.Frame()
	undoWidths := ColumnWidths(ed.doc.Blocks[0])
	if undoWidths[0] != 50 || undoWidths[1] != 50 {
		t.Fatalf("expected Undo() to restore exact [50, 50] in 1 step, got %v", undoWidths)
	}
	divAfterUndo, _ := tt.Access("col-div-" + ed.doc.Blocks[0].ID + "-0")
	if math.Abs(float64(divAfterUndo.Bounds.X-divInit.Bounds.X)) > 0.1 {
		t.Fatalf("expected divider X restored after Undo: want %.2f, got %.2f", divInit.Bounds.X, divAfterUndo.Bounds.X)
	}

	// Redo re-applies +120pt, then double-clicking divider equalizes back to 50/50!
	ed.Redo()
	tt.Frame()
	divShifted, _ := tt.Access("col-div-" + ed.doc.Blocks[0].ID + "-0")
	dblX := divShifted.Bounds.X + divShifted.Bounds.W/2
	dblY := divShifted.Bounds.Y + divShifted.Bounds.H/2
	tt.ClickAt(dblX, dblY)
	tt.ClickAt(dblX, dblY)
	tt.Frame()

	eqWidths := ColumnWidths(ed.doc.Blocks[0])
	if eqWidths[0] != 50 || eqWidths[1] != 50 {
		t.Fatalf("expected double-click on divider to equalize widths to [50, 50], got %v", eqWidths)
	}
}

func TestIssue25ColumnBlockMenuActionsDragReflowAndAutoUnwrap(t *testing.T) {
	cl := NewColumnList(2)
	cl.Children[0].Children = []*BlockNode{NewParagraphBlock("Left")}
	cl.Children[1].Children = []*BlockNode{NewParagraphBlock("Right")}
	doc := &DocumentAST{Blocks: []*BlockNode{cl}}

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue25_menu", EncodeDocument(doc))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue25_menu",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 1040, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	openBlockMenuOnParagraph := func(paraIdx int) {
		t.Helper()
		r, ok := findAccessBlock(tt, "paragraph", paraIdx)
		if !ok {
			t.Fatalf("paragraph %d not found", paraIdx)
		}
		tt.Move(r.X+20, r.Y+8)
		tt.Frame()
		if err := tt.Click("Drag or click for options"); err != nil {
			t.Fatalf("click 'Drag or click for options' on paragraph %d failed: %v", paraIdx, err)
		}
		tt.Frame()
	}

	// 1. Open ⋮⋮ menu on "Left" -> verify Columns section and click "Insert column right"
	openBlockMenuOnParagraph(0)
	for _, want := range []string{"Columns", "Insert column left", "Insert column right", "Equalize widths", "Unwrap columns"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in ⋮⋮ block action menu for column child; texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("Insert column right"); err != nil {
		t.Fatalf("click 'Insert column right' failed: %v", err)
	}
	tt.Frame()
	if len(ed.doc.Blocks[0].Children) != 3 {
		t.Fatalf("expected 3 columns after 'Insert column right', got %d", len(ed.doc.Blocks[0].Children))
	}
	midParaID := ed.doc.Blocks[0].Children[1].Children[0].ID
	if ed.focusedBlockID != midParaID {
		t.Fatalf("expected newly inserted middle column paragraph focused (%s), got %s", midParaID, ed.focusedBlockID)
	}
	tt.Type("Middle")
	tt.Frame()
	if got := ed.doc.Blocks[0].Children[1].Children[0].PlainText(); got != "Middle" {
		t.Fatalf("expected typed 'Middle' in inserted column, got %q", got)
	}

	// 2. Skew divider 0, then trigger "Equalize widths" via ⋮⋮ menu on "Left"
	ResizeColumnDivider(ed.doc.Blocks[0], 0, 12)
	tt.Frame()
	openBlockMenuOnParagraph(0)
	if err := tt.Click("Equalize widths"); err != nil {
		t.Fatalf("click 'Equalize widths' failed: %v", err)
	}
	tt.Frame()
	for i, w := range ColumnWidths(ed.doc.Blocks[0]) {
		if math.Abs(w-33.33) > 0.05 {
			t.Fatalf("expected equalized ~33.33%% widths across 3 columns, col[%d]=%.2f", i, w)
		}
	}

	// 3. Trigger "Unwrap columns" via ⋮⋮ menu on "Left" -> flattens cleanly into ["Left", "Middle", "Right"]
	openBlockMenuOnParagraph(0)
	if err := tt.Click("Unwrap columns"); err != nil {
		t.Fatalf("click 'Unwrap columns' failed: %v", err)
	}
	tt.Frame()
	if len(ed.doc.Blocks) != 3 ||
		ed.doc.Blocks[0].PlainText() != "Left" ||
		ed.doc.Blocks[1].PlainText() != "Middle" ||
		ed.doc.Blocks[2].PlainText() != "Right" {
		t.Fatalf("expected unwrapped top-level ['Left','Middle','Right'], got %d blocks", len(ed.doc.Blocks))
	}

	// 4. Undo unwrap -> back to 3 columns; delete "Middle" -> auto-cleans empty column to 2 columns;
	//    then delete "Right" -> auto-unwraps 2-column layout into a single top-level "Left" paragraph!
	ed.Undo()
	tt.Frame()
	if ed.doc.Blocks[0].Type != "columnList" || len(ed.doc.Blocks[0].Children) != 3 {
		t.Fatalf("expected Undo to restore 3-column columnList")
	}
	openBlockMenuOnParagraph(1) // "Middle"
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("click Delete on 'Middle' failed: %v", err)
	}
	tt.Frame()
	if ed.doc.Blocks[0].Type != "columnList" || len(ed.doc.Blocks[0].Children) != 2 {
		t.Fatalf("expected deleting sole block in middle column to leave 2-column columnList, got %+v", ed.doc.Blocks[0])
	}

	openBlockMenuOnParagraph(1) // "Right" (only block in 2nd column)
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("click Delete on 'Right' failed: %v", err)
	}
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" || ed.doc.Blocks[0].PlainText() != "Left" {
		t.Fatalf("expected deleting only block in 2nd column to auto-unwrap into top-level 'Left' paragraph, got %+v", ed.doc.Blocks)
	}

	// 5. Drag-to-Column Reflow via ⋮⋮ handle:
	//    Start with top-level ["Alpha", "Beta", "Gamma"].
	//    Drag "Beta" to right edge of "Alpha" -> wraps into 2-column [Alpha | Beta].
	//    Drag "Gamma" to right edge of "Beta" -> joins as 3-column [Alpha | Beta | Gamma].
	pAlpha := NewParagraphBlock("Alpha")
	pBeta := NewParagraphBlock("Beta")
	pGamma := NewParagraphBlock("Gamma")
	ed.SetDocument("n_issue25_drag", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{pAlpha, pBeta, pGamma}}))
	props.NoteID = "n_issue25_drag"
	tt.Frame()
	tt.Frame()

	// Hover "Beta" (paragraph 1), grab its ⋮⋮ handle, drag to right 10pt edge of "Alpha" (paragraph 0)
	alphaRect, _ := findAccessBlock(tt, "paragraph", 0)
	betaRect, _ := findAccessBlock(tt, "paragraph", 1)
	tt.Move(betaRect.X+20, betaRect.Y+8)
	tt.Frame()
	gripBeta, okGrip := tt.Access("Drag or click for options")
	if !okGrip {
		t.Fatalf("expected grip handle on Beta")
	}
	gx, gy := gripBeta.Bounds.X+gripBeta.Bounds.W/2, gripBeta.Bounds.Y+gripBeta.Bounds.H/2
	targetRightX := alphaRect.X + alphaRect.W - 8
	targetRightY := alphaRect.Y + alphaRect.H/2

	tt.Press(gx, gy)
	tt.Frame()
	tt.Move(gx+12, gy-12)
	tt.Frame()
	tt.Move(targetRightX, targetRightY)
	tt.Frame()
	if ed.lastDropSide != dropColumnRight {
		t.Fatalf("expected dropColumnRight when hovering right 28pt edge of top-level Alpha, got %v", ed.lastDropSide)
	}
	tt.Release(targetRightX, targetRightY)
	tt.Frame()

	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[0].Type != "columnList" || len(ed.doc.Blocks[0].Children) != 2 {
		t.Fatalf("expected dragging Beta to right edge of Alpha to create 2-column columnList + Gamma, got %+v", ed.doc.Blocks)
	}
	if ed.doc.Blocks[0].Children[0].Children[0].PlainText() != "Alpha" ||
		ed.doc.Blocks[0].Children[1].Children[0].PlainText() != "Beta" {
		t.Fatalf("unexpected column texts: %q | %q",
			ed.doc.Blocks[0].Children[0].Children[0].PlainText(),
			ed.doc.Blocks[0].Children[1].Children[0].PlainText())
	}

	// Now drag "Gamma" (paragraph 2) to the right 24pt edge of "Beta" (paragraph 1 inside Column 1) -> joins as 3rd column!
	betaInColRect, _ := findAccessBlock(tt, "paragraph", 1)
	gammaRect, _ := findAccessBlock(tt, "paragraph", 2)
	tt.Move(gammaRect.X+20, gammaRect.Y+8)
	tt.Frame()
	gripGamma, okGripG := tt.Access("Drag or click for options")
	if !okGripG {
		t.Fatalf("expected grip handle on Gamma")
	}
	ggx, ggy := gripGamma.Bounds.X+gripGamma.Bounds.W/2, gripGamma.Bounds.Y+gripGamma.Bounds.H/2
	colRightX := betaInColRect.X + betaInColRect.W - 6
	colRightY := betaInColRect.Y + betaInColRect.H/2

	tt.Press(ggx, ggy)
	tt.Frame()
	tt.Move(ggx, ggy-16)
	tt.Frame()
	tt.Move(colRightX, colRightY)
	tt.Frame()
	tt.Release(colRightX, colRightY)
	tt.Frame()

	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "columnList" || len(ed.doc.Blocks[0].Children) != 3 {
		t.Fatalf("expected Gamma to join as 3rd column, got blocks=%d type=%s cols=%d",
			len(ed.doc.Blocks), ed.doc.Blocks[0].Type, len(ed.doc.Blocks[0].Children))
	}

	// Drag "Gamma" out of Column 2 into Column 0 below "Alpha" -> Column 2 auto-removes (3 cols -> 2 cols);
	// then drag "Beta" out of Column 1 into Column 0 -> Column 1 empties and columnList auto-unwraps to top-level!
	alphaInCol, _ := findAccessBlock(tt, "paragraph", 0)
	gammaInCol, _ := findAccessBlock(tt, "paragraph", 2)
	tt.Move(gammaInCol.X+16, gammaInCol.Y+8)
	tt.Frame()
	gripG2, okG2 := tt.Access("Drag or click for options")
	if !okG2 {
		t.Fatalf("expected grip handle on Gamma inside Column 2")
	}
	tt.Press(gripG2.Bounds.X+gripG2.Bounds.W/2, gripG2.Bounds.Y+gripG2.Bounds.H/2)
	tt.Frame()
	dropAlphaBodyX := alphaInCol.X + alphaInCol.W/2
	dropAlphaBodyY := alphaInCol.Y + alphaInCol.H - 3
	tt.Move(dropAlphaBodyX, dropAlphaBodyY)
	tt.Frame()
	tt.Release(dropAlphaBodyX, dropAlphaBodyY)
	tt.Frame()

	if ed.doc.Blocks[0].Type != "columnList" || len(ed.doc.Blocks[0].Children) != 2 {
		t.Fatalf("expected moving Gamma out of Column 2 to auto-remove empty Column 2 (leaving 2 cols), got %+v", ed.doc.Blocks[0])
	}

	gammaNowInCol0, _ := findAccessBlock(tt, "paragraph", 1)
	betaNowInCol1, _ := findAccessBlock(tt, "paragraph", 2)
	tt.Move(betaNowInCol1.X+16, betaNowInCol1.Y+8)
	tt.Frame()
	gripB2, okB2 := tt.Access("Drag or click for options")
	if !okB2 {
		t.Fatalf("expected grip handle on Beta inside Column 1")
	}
	tt.Press(gripB2.Bounds.X+gripB2.Bounds.W/2, gripB2.Bounds.Y+gripB2.Bounds.H/2)
	tt.Frame()
	dropGammaBodyX := gammaNowInCol0.X + gammaNowInCol0.W/2
	dropGammaBodyY := gammaNowInCol0.Y + gammaNowInCol0.H - 3
	tt.Move(dropGammaBodyX, dropGammaBodyY)
	tt.Frame()
	tt.Release(dropGammaBodyX, dropGammaBodyY)
	tt.Frame()

	if len(ed.doc.Blocks) != 3 ||
		ed.doc.Blocks[0].PlainText() != "Alpha" ||
		ed.doc.Blocks[1].PlainText() != "Gamma" ||
		ed.doc.Blocks[2].PlainText() != "Beta" {
		t.Fatalf("expected moving last block out of Column 1 to auto-unwrap into ['Alpha','Gamma','Beta'], got %+v", ed.doc.Blocks)
	}

	// Also verify Backspace on an emptied sole paragraph inside a 2-column layout auto-unwraps cleanly!
	ed.SetDocument("n_issue25_bs", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			func() *BlockNode {
				c2 := NewColumnList(2)
				c2.Children[0].Children = []*BlockNode{NewParagraphBlock("KeepLeft")}
				c2.Children[1].Children = []*BlockNode{NewParagraphBlock("")}
				return c2
			}(),
		},
	}))
	props.NoteID = "n_issue25_bs"
	tt.Frame()
	emptyRight := ed.doc.Blocks[0].Children[1].Children[0]
	if !ed.handleBackspaceAtStart(emptyRight, props) {
		t.Fatalf("expected Backspace at start of empty 2nd column paragraph to unwrap")
	}
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "paragraph" || ed.doc.Blocks[0].PlainText() != "KeepLeft" {
		t.Fatalf("expected Backspace on empty 2nd column to auto-unwrap into 'KeepLeft', got %+v", ed.doc.Blocks)
	}
}

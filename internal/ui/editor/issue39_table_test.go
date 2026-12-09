package editor

import (
	"encoding/json"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func makePopulatedTestTable(rows [][]string) *BlockNode {
	if len(rows) == 0 || len(rows[0]) == 0 {
		return NewTableBlock(2, 2)
	}
	rowNodes := make([]*BlockNode, len(rows))
	for r, vals := range rows {
		cells := make([]*BlockNode, len(vals))
		ct := "tableCell"
		if r == 0 {
			ct = "tableHeader"
		}
		for c, txt := range vals {
			cells[c] = &BlockNode{
				ID:       nextBlockID(),
				Type:     ct,
				Children: []*BlockNode{NewParagraphBlock(txt)},
			}
		}
		rowNodes[r] = &BlockNode{ID: nextBlockID(), Type: "tableRow", Children: cells}
	}
	return &BlockNode{ID: nextBlockID(), Type: "table", Children: rowNodes}
}

func tableMatrixText(tbl *BlockNode) [][]string {
	out := make([][]string, len(tbl.Children))
	for r, row := range tbl.Children {
		out[r] = make([]string, len(row.Children))
		for c, cell := range row.Children {
			if len(cell.Children) > 0 && cell.Children[0] != nil {
				out[r][c] = cell.Children[0].PlainText()
			}
		}
	}
	return out
}

func TestIssue39NoOldTopBarZeroShiftEdgeStripsAndHandles(t *testing.T) {
	tbl := makePopulatedTestTable([][]string{
		{"Feature", "Owner", "Status"},
		{"Edge controls", "Design", "Ready"},
		{"Col resizing", "Core", "In progress"},
	})
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue39_ui", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("Spec Overview"),
			tbl,
			NewParagraphBlock("Footer notes"),
		},
	}))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue39_ui",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Box(c).Fill().Background(theme.BgBody()).Children(func() {
				ed.Render(c, props)
			})
		})
	}, 1020, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Move(4, 4)
	tt.Frame()
	tt.Frame()

	liveTbl := ed.doc.Blocks[1]

	// 1. At rest: no old "Add row" / "Add column" visible button text and no edge controls/handles visible.
	if tt.HasText("Add row") || tt.HasText("Add column") {
		t.Fatalf("old top-right button labels must not appear at rest; texts=%v", tt.Texts())
	}
	if _, ok := tt.Access("Row options"); ok {
		t.Fatalf("Row options handle should be hidden at rest")
	}
	if _, ok := tt.Access("Column options"); ok {
		t.Fatalf("Column options handle should be hidden at rest")
	}

	// Capture cell paragraph rects at rest to assert strict 0.0pt layout shift on hover!
	restCell00, ok00 := findAccessBlock(tt, "paragraph", 1) // index 0 is "Spec Overview", index 1 is cell (0,0)
	if !ok00 {
		t.Fatalf("missing cell (0,0) paragraph access rect")
	}
	restFooter, okF := findAccessBlock(tt, "paragraph", 10) // 1 + 9 cells = 10
	if !okF {
		t.Fatalf("missing footer paragraph access rect")
	}

	// 2. Hover over cell (1, 1) ("Design"): reveals right "+" strip, bottom "+" strip, row handle, column handle
	//    with ZERO layout shift AND zero old top-right button bar above the table!
	cell11Rect, ok11 := findAccessBlock(tt, "paragraph", 1+4)
	if !ok11 {
		t.Fatalf("missing cell (1,1) access rect")
	}
	tt.Move(cell11Rect.X+20, cell11Rect.Y+8)
	tt.Frame()
	tt.Frame()

	// Assert NO old top-right action buttons sit above the table grid (only the compact "Column options" pill).
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Bounds.Y+acc.Bounds.H <= restCell00.Y && acc.Bounds.X >= restCell00.X-8 {
			if acc.Name != "Column options" {
				t.Fatalf("unexpected button %q above table top edge (old top-right bar must be removed): %+v", acc.Name, acc.Bounds)
			}
		}
	}
	hovCell00, _ := findAccessBlock(tt, "paragraph", 1)
	hovFooter, _ := findAccessBlock(tt, "paragraph", 10)
	if math.Abs(float64(hovCell00.X-restCell00.X)) > 0.1 ||
		math.Abs(float64(hovCell00.Y-restCell00.Y)) > 0.1 ||
		math.Abs(float64(hovCell00.W-restCell00.W)) > 0.1 ||
		math.Abs(float64(hovFooter.Y-restFooter.Y)) > 0.1 {
		t.Fatalf("hover shifted table layout! cell00 rest=%+v hov=%+v footer rest=%+v hov=%+v",
			restCell00, hovCell00, restFooter, hovFooter)
	}

	// Confirm right "+" column strip, bottom "+" row strip, Row options handle, and Column options handle are rendered!
	addColAcc, hasAddCol := tt.Access("Add column")
	addRowAcc, hasAddRow := tt.Access("Add row")
	rowHandleAcc, hasRowH := tt.Access("Row options")
	colHandleAcc, hasColH := tt.Access("Column options")
	if !hasAddCol || !hasAddRow || !hasRowH || !hasColH {
		t.Fatalf("expected all Mote table hover controls; addCol=%v addRow=%v rowH=%v colH=%v",
			hasAddCol, hasAddRow, hasRowH, hasColH)
	}
	// Verify right "+" strip is narrow full-height on the right edge (NOT a top-right text button),
	// and bottom "+" strip is slim full-width along the bottom edge!
	if addColAcc.Bounds.X <= cell11Rect.X+cell11Rect.W || addColAcc.Bounds.W > 24 || addColAcc.Bounds.H < 80 {
		t.Fatalf("expected narrow full-height right '+' column strip, got %+v", addColAcc.Bounds)
	}
	if addRowAcc.Bounds.Y <= cell11Rect.Y+cell11Rect.H || addRowAcc.Bounds.H > 24 || addRowAcc.Bounds.W < 300 {
		t.Fatalf("expected slim full-width bottom '+' row strip, got %+v", addRowAcc.Bounds)
	}
	// Verify row handle sits near row 1 left border, and col handle sits near col 1 top border.
	if rowHandleAcc.Bounds.X >= restCell00.X || math.Abs(float64((rowHandleAcc.Bounds.Y+rowHandleAcc.Bounds.H/2)-(cell11Rect.Y+cell11Rect.H/2))) > 8 {
		t.Fatalf("row handle misaligned with hovered row 1: handle=%+v cell11=%+v", rowHandleAcc.Bounds, cell11Rect)
	}
	if colHandleAcc.Bounds.Y >= restCell00.Y || colHandleAcc.Bounds.X < cell11Rect.X || colHandleAcc.Bounds.X > cell11Rect.X+cell11Rect.W {
		t.Fatalf("column handle misaligned with hovered col 1: handle=%+v cell11=%+v", colHandleAcc.Bounds, cell11Rect)
	}

	// 3. Click right "+" strip -> appends 4th column, Cmd+Z undoes, Cmd+Shift+Z redoes!
	tt.ClickAt(addColAcc.Bounds.X+addColAcc.Bounds.W/2, addColAcc.Bounds.Y+addColAcc.Bounds.H/2)
	tt.Frame()
	if tableColumnCount(liveTbl) != 4 {
		t.Fatalf("clicking right '+' strip expected 4 columns, got %d", tableColumnCount(liveTbl))
	}
	ed.Undo()
	tt.Frame()
	liveTbl = ed.doc.Blocks[1]
	if tableColumnCount(liveTbl) != 3 {
		t.Fatalf("Undo after right '+' strip expected 3 columns, got %d", tableColumnCount(liveTbl))
	}
	ed.Redo()
	tt.Frame()
	liveTbl = ed.doc.Blocks[1]
	if tableColumnCount(liveTbl) != 4 {
		t.Fatalf("Redo after right '+' strip expected 4 columns, got %d", tableColumnCount(liveTbl))
	}

	// 4. Click bottom "+" strip -> appends 4th row, Undo restores 3 rows!
	tt.Move(cell11Rect.X+20, cell11Rect.Y+8)
	tt.Frame()
	addRowAcc, _ = tt.Access("Add row")
	tt.ClickAt(addRowAcc.Bounds.X+addRowAcc.Bounds.W/2, addRowAcc.Bounds.Y+addRowAcc.Bounds.H/2)
	tt.Frame()
	if len(liveTbl.Children) != 4 {
		t.Fatalf("clicking bottom '+' strip expected 4 rows, got %d", len(liveTbl.Children))
	}
	ed.Undo()
	tt.Frame()
	if len(ed.doc.Blocks[1].Children) != 3 {
		t.Fatalf("Undo after bottom '+' strip expected 3 rows, got %d", len(ed.doc.Blocks[1].Children))
	}

	// 5. ReadOnly mode hides all controls, edge strips, handles, and resize borders.
	roProps := props
	roProps.ReadOnly = true
	roTT := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, roProps)
		})
	}, 1020, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	roTT.Move(cell11Rect.X+20, cell11Rect.Y+8)
	roTT.Frame()
	roTT.Frame()
	for _, forbidden := range []string{"Add row", "Add column", "Row options", "Column options", "Resize column 1"} {
		if _, ok := roTT.Access(forbidden); ok {
			t.Fatalf("ReadOnly table must not render %q", forbidden)
		}
	}
}

func TestIssue39RowAndColumnContextualMenusWithUndoRedo(t *testing.T) {
	tbl := makePopulatedTestTable([][]string{
		{"Name", "Role", "Score"},
		{"Alice", "Eng", "95"},
		{"Bob", "Design", "92"},
	})
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue39_menus", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{tbl},
	}))
	props := contracts.BlockEditorProps{
		NoteID:     "n_issue39_menus",
		PaperWidth: contracts.WidthStandard,
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Box(c).Fill().Background(theme.BgBody()).Children(func() {
				ed.Render(c, props)
			})
		})
	}, 1020, 760, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	openRowMenu := func(rIdx int) {
		live := ed.doc.Blocks[0]
		ed.focusTableCell(live, rIdx, 0, false)
		tt.Move(4, 4)
		tt.Frame()
		tt.Frame()
		rh, ok := tt.Access("Row options")
		if !ok {
			t.Fatalf("row %d: missing Row options handle", rIdx)
		}
		tt.ClickAt(rh.Bounds.X+rh.Bounds.W/2, rh.Bounds.Y+rh.Bounds.H/2)
		tt.Frame()
		tt.Frame()
	}

	openColMenu := func(cIdx int) {
		live := ed.doc.Blocks[0]
		ed.focusTableCell(live, 0, cIdx, false)
		tt.Move(4, 4)
		tt.Frame()
		tt.Frame()
		ch, ok := tt.Access("Column options")
		if !ok {
			t.Fatalf("col %d: missing Column options handle", cIdx)
		}
		tt.ClickAt(ch.Bounds.X+ch.Bounds.W/2, ch.Bounds.Y+ch.Bounds.H/2)
		tt.Frame()
		tt.Frame()
	}

	// --- ROW CONTEXTUAL MENU ---
	openRowMenu(1) // Row 1: ["Alice", "Eng", "95"]
	for _, want := range []string{"Header row", "Insert above", "Insert below", "Duplicate row", "Clear contents", "Delete row"} {
		if !tt.HasText(want) {
			t.Fatalf("row popover missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Click outside dismisses row menu cleanly.
	tt.ClickAt(950, 700)
	tt.Frame()
	if ed.tableMenuID != "" {
		t.Fatalf("expected click outside to dismiss row popover, got tableMenuID=%q", ed.tableMenuID)
	}

	// 1. Insert above row 1 -> 4 rows, new blank row at index 1, Alice shifted to index 2!
	openRowMenu(1)
	if err := tt.Click("Insert above"); err != nil {
		t.Fatalf("click Insert above failed: %v", err)
	}
	tt.Frame()
	m := tableMatrixText(ed.doc.Blocks[0])
	if len(m) != 4 || m[1][0] != "" || m[2][0] != "Alice" {
		t.Fatalf("after Insert above row 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m) != 3 || m[1][0] != "Alice" {
		t.Fatalf("after Undo Insert above, got %v", m)
	}
	ed.Redo()
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m) != 4 || m[2][0] != "Alice" {
		t.Fatalf("after Redo Insert above, got %v", m)
	}
	ed.Undo()
	tt.Frame()

	// 2. Insert below row 1 -> 4 rows, blank row at index 2, Bob shifted to index 3!
	openRowMenu(1)
	if err := tt.Click("Insert below"); err != nil {
		t.Fatalf("click Insert below failed: %v", err)
	}
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m) != 4 || m[1][0] != "Alice" || m[2][0] != "" || m[3][0] != "Bob" {
		t.Fatalf("after Insert below row 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()

	// 3. Duplicate row 1 -> 4 rows, row 2 is a copy ["Alice", "Eng", "95"] with distinct IDs!
	openRowMenu(1)
	if err := tt.Click("Duplicate row"); err != nil {
		t.Fatalf("click Duplicate row failed: %v", err)
	}
	tt.Frame()
	live := ed.doc.Blocks[0]
	if m := tableMatrixText(live); len(m) != 4 || m[2][0] != "Alice" || m[2][1] != "Eng" || m[2][2] != "95" {
		t.Fatalf("after Duplicate row 1, got %v", m)
	}
	if live.Children[1].ID == live.Children[2].ID || live.Children[1].Children[0].ID == live.Children[2].Children[0].ID {
		t.Fatalf("Duplicate row must assign fresh unique IDs")
	}
	ed.Undo()
	tt.Frame()
	if len(ed.doc.Blocks[0].Children) != 3 {
		t.Fatalf("Undo Duplicate row expected 3 rows, got %d", len(ed.doc.Blocks[0].Children))
	}

	// 4. Clear contents on row 1 -> cells emptied, Undo restores ["Alice", "Eng", "95"]!
	openRowMenu(1)
	if err := tt.Click("Clear contents"); err != nil {
		t.Fatalf("click Clear contents (row) failed: %v", err)
	}
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); m[1][0] != "" || m[1][1] != "" || m[1][2] != "" || m[2][0] != "Bob" {
		t.Fatalf("after Clear contents row 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); m[1][0] != "Alice" || m[1][1] != "Eng" || m[1][2] != "95" {
		t.Fatalf("Undo Clear contents row 1 failed, got %v", m)
	}

	// 5. Delete row 1 -> 2 rows left, Undo restores Alice!
	openRowMenu(1)
	if err := tt.Click("Delete row"); err != nil {
		t.Fatalf("click Delete row failed: %v", err)
	}
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m) != 2 || m[1][0] != "Bob" {
		t.Fatalf("after Delete row 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m) != 3 || m[1][0] != "Alice" {
		t.Fatalf("Undo Delete row 1 failed, got %v", m)
	}

	// --- COLUMN CONTEXTUAL MENU ---
	openColMenu(1) // Col 1: ["Role", "Eng", "Design"]
	for _, want := range []string{"Header column", "Insert left", "Insert right", "Duplicate column", "Clear contents", "Delete column"} {
		if !tt.HasText(want) {
			t.Fatalf("column popover missing %q; texts=%v", want, tt.Texts())
		}
	}

	// 6. Insert left of col 1 -> 4 cols, blank col at index 1, Role shifted to index 2!
	if err := tt.Click("Insert left"); err != nil {
		t.Fatalf("click Insert left failed: %v", err)
	}
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m[0]) != 4 || m[0][1] != "" || m[0][2] != "Role" || m[1][2] != "Eng" {
		t.Fatalf("after Insert left col 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m[0]) != 3 || m[0][1] != "Role" {
		t.Fatalf("Undo Insert left col 1 failed, got %v", m)
	}

	// 7. Insert right of col 1 -> 4 cols, blank col at index 2, Score shifted to index 3!
	openColMenu(1)
	if err := tt.Click("Insert right"); err != nil {
		t.Fatalf("click Insert right failed: %v", err)
	}
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m[0]) != 4 || m[0][1] != "Role" || m[0][2] != "" || m[0][3] != "Score" {
		t.Fatalf("after Insert right col 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()

	// 8. Duplicate column 1 -> 4 cols, col 2 copies ["Role", "Eng", "Design"]!
	openColMenu(1)
	if err := tt.Click("Duplicate column"); err != nil {
		t.Fatalf("click Duplicate column failed: %v", err)
	}
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m[0]) != 4 || m[0][2] != "Role" || m[1][2] != "Eng" || m[2][2] != "Design" {
		t.Fatalf("after Duplicate column 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()

	// 9. Clear contents on column 1 -> emptied, Undo restores!
	openColMenu(1)
	if err := tt.Click("Clear contents"); err != nil {
		t.Fatalf("click Clear contents (col) failed: %v", err)
	}
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); m[0][1] != "" || m[1][1] != "" || m[2][1] != "" || m[1][0] != "Alice" {
		t.Fatalf("after Clear contents col 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); m[0][1] != "Role" || m[1][1] != "Eng" {
		t.Fatalf("Undo Clear contents col 1 failed, got %v", m)
	}

	// 10. Delete column 1 -> 2 cols left, Undo restores!
	openColMenu(1)
	if err := tt.Click("Delete column"); err != nil {
		t.Fatalf("click Delete column failed: %v", err)
	}
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m[0]) != 2 || m[0][1] != "Score" {
		t.Fatalf("after Delete column 1, got %v", m)
	}
	ed.Undo()
	tt.Frame()
	if m := tableMatrixText(ed.doc.Blocks[0]); len(m[0]) != 3 || m[0][1] != "Role" {
		t.Fatalf("Undo Delete column 1 failed, got %v", m)
	}

	// 11. Single-row / single-column safety: when only 1 row/col remains, menu offers "Delete table"!
	singleRowTbl := makePopulatedTestTable([][]string{{"OnlyCol"}})
	props.NoteID = "n_issue39_single"
	ed.SetDocument("n_issue39_single", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{NewParagraphBlock("Keep me"), singleRowTbl},
	}))
	tt.Frame()
	tt.Frame()
	// Also check single-column menu offers "Delete table" instead of "Delete column".
	ed.focusTableCell(ed.doc.Blocks[1], 0, 0, false)
	tt.Frame()
	tt.Frame()
	ch1, _ := tt.Access("Column options")
	tt.ClickAt(ch1.Bounds.X+ch1.Bounds.W/2, ch1.Bounds.Y+ch1.Bounds.H/2)
	tt.Frame()
	if !tt.HasText("Delete table") || tt.HasText("Delete column") {
		t.Fatalf("1-col table col menu should offer 'Delete table' instead of 'Delete column'; texts=%v", tt.Texts())
	}
	ed.closeTableMenu()
	tt.Frame()

	ed.focusTableCell(ed.doc.Blocks[1], 0, 0, false)
	tt.Frame()
	tt.Frame()
	rh, _ := tt.Access("Row options")
	tt.ClickAt(rh.Bounds.X+rh.Bounds.W/2, rh.Bounds.Y+rh.Bounds.H/2)
	tt.Frame()
	if !tt.HasText("Delete table") || tt.HasText("Delete row") {
		t.Fatalf("1-row table row menu should offer 'Delete table' instead of 'Delete row'; texts=%v", tt.Texts())
	}
	if err := tt.Click("Delete table"); err != nil {
		t.Fatalf("click Delete table failed: %v", err)
	}
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].PlainText() != "Keep me" {
		t.Fatalf("expected Delete table to remove 1-row table cleanly; blocks=%d", len(ed.doc.Blocks))
	}
	ed.Undo()
	tt.Frame()
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].Type != "table" {
		t.Fatalf("expected Undo to restore deleted single-row table")
	}
}

func TestIssue39HeaderRowAndHeaderColumnTogglesAndTipTapRoundTrip(t *testing.T) {
	tbl := makePopulatedTestTable([][]string{
		{"Metric", "Q1", "Q2"},
		{"Latency", "12ms", "9ms"},
		{"FPS", "120", "120"},
	})
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue39_hdr", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tbl}}))
	props := contracts.BlockEditorProps{NoteID: "n_issue39_hdr", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 980, 680, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	live := func() *BlockNode { return ed.doc.Blocks[0] }

	// Initially: Header Row ON, Header Col OFF.
	if !TableHasHeaderRow(live()) || TableHasHeaderColumn(live()) {
		t.Fatalf("initial state expected HeaderRow=true HeaderCol=false")
	}

	// Toggle Header Column ON via column handle popover -> both Header Row and Header Column active!
	ed.focusTableCell(live(), 0, 0, false)
	tt.Frame()
	tt.Frame()
	ch, ok := tt.Access("Column options")
	if !ok {
		t.Fatalf("missing Column options handle")
	}
	tt.ClickAt(ch.Bounds.X+ch.Bounds.W/2, ch.Bounds.Y+ch.Bounds.H/2)
	tt.Frame()
	if err := tt.Click("Header column (first column)"); err != nil {
		t.Fatalf("click Header column (first column) failed: %v", err)
	}
	tt.Frame()

	if !TableHasHeaderRow(live()) || !TableHasHeaderColumn(live()) {
		t.Fatalf("expected both HeaderRow and HeaderCol ON")
	}
	// Verify exact cell types: row 0 all tableHeader, col 0 all tableHeader, interior cells tableCell.
	for r, row := range live().Children {
		for c, cell := range row.Children {
			want := "tableCell"
			if r == 0 || c == 0 {
				want = "tableHeader"
			}
			if cell.Type != want {
				t.Fatalf("cell (%d,%d) type=%q, want %q", r, c, cell.Type, want)
			}
		}
	}

	// Encode -> Decode TipTap JSON round-trip preserves exact tableHeader & tableCell structure!
	encoded := EncodeDocument(ed.doc)
	if !strings.Contains(string(encoded), `"type":"tableHeader"`) || !strings.Contains(string(encoded), `"type":"tableCell"`) {
		t.Fatalf("encoded JSON missing tableHeader/tableCell: %s", string(encoded))
	}
	decoded := DecodeDocument(encoded)
	decTbl := decoded.Blocks[0]
	if !TableHasHeaderRow(decTbl) || !TableHasHeaderColumn(decTbl) {
		t.Fatalf("round-trip lost HeaderRow/HeaderCol state: row=%v col=%v", TableHasHeaderRow(decTbl), TableHasHeaderColumn(decTbl))
	}

	// Now toggle Header Row OFF while Header Column stays ON: cell (0,0) MUST stay tableHeader!
	ed.closeTableMenu()
	ed.focusTableCell(live(), 0, 1, false)
	tt.Frame()
	tt.Frame()
	rh, _ := tt.Access("Row options")
	tt.ClickAt(rh.Bounds.X+rh.Bounds.W/2, rh.Bounds.Y+rh.Bounds.H/2)
	tt.Frame()
	if err := tt.Click("Header row (first row)"); err != nil {
		t.Fatalf("click Header row (first row) toggle OFF failed: %v", err)
	}
	tt.Frame()

	if TableHasHeaderRow(live()) {
		t.Fatalf("expected HeaderRow=false after toggle OFF")
	}
	if !TableHasHeaderColumn(live()) {
		t.Fatalf("expected HeaderCol to remain true when toggling HeaderRow OFF")
	}
	if live().Children[0].Children[0].Type != "tableHeader" || live().Children[0].Children[1].Type != "tableCell" {
		t.Fatalf("expected (0,0)=tableHeader and (0,1)=tableCell; got %q and %q",
			live().Children[0].Children[0].Type, live().Children[0].Children[1].Type)
	}

	// Appending a row while Header Column is ON automatically styles new row's col 0 as tableHeader!
	AddTableRow(live())
	newRow := live().Children[len(live().Children)-1]
	if newRow.Children[0].Type != "tableHeader" || newRow.Children[1].Type != "tableCell" {
		t.Fatalf("AddTableRow with HeaderCol ON should style new col 0 as tableHeader, got %q / %q",
			newRow.Children[0].Type, newRow.Children[1].Type)
	}

	// Undo restores Header Row ON!
	ed.Undo()
	tt.Frame()
	if !TableHasHeaderRow(live()) || !TableHasHeaderColumn(live()) {
		t.Fatalf("Undo should restore HeaderRow=true and HeaderCol=true; got row=%v col=%v",
			TableHasHeaderRow(live()), TableHasHeaderColumn(live()))
	}

	// Duplicating row 0 (header row) creates data cells on row 1 while keeping col 0 as tableHeader!
	if !DuplicateTableRow(live(), 0) {
		t.Fatalf("DuplicateTableRow(0) failed")
	}
	if live().Children[1].Children[0].Type != "tableHeader" || live().Children[1].Children[1].Type != "tableCell" {
		t.Fatalf("duplicated header row should keep col 0 header and demote data cols: %q / %q",
			live().Children[1].Children[0].Type, live().Children[1].Children[1].Type)
	}
	// Duplicating col 0 (header col) creates data cells on col 1 while keeping row 0 as tableHeader!
	if !DuplicateTableColumn(live(), 0) {
		t.Fatalf("DuplicateTableColumn(0) failed")
	}
	if live().Children[0].Children[1].Type != "tableHeader" || live().Children[1].Children[1].Type != "tableCell" {
		t.Fatalf("duplicated header col should keep row 0 header and demote body rows: %q / %q",
			live().Children[0].Children[1].Type, live().Children[1].Children[1].Type)
	}
}

func TestIssue39ColumnWidthResizeColwidthPersistenceClampingUndoAndHScroll(t *testing.T) {
	tbl := makePopulatedTestTable([][]string{
		{"Col A", "Col B", "Col C"},
		{"Alpha", "Beta", "Gamma"},
	})
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue39_resize", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tbl}}))
	props := contracts.BlockEditorProps{NoteID: "n_issue39_resize", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Box(c).Fill().Background(theme.BgBody()).Children(func() {
				ed.Render(c, props)
			})
		})
	}, 1020, 680, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Hover column 0 resize border -> shows CursorResizeEW!
	res0, ok := tt.Access("Resize column 1")
	if !ok {
		t.Fatalf("missing 'Resize column 1' handle")
	}
	startX := res0.Bounds.X + res0.Bounds.W/2
	startY := res0.Bounds.Y + res0.Bounds.H/2
	tt.Move(startX, startY)
	tt.Frame()
	if got := tt.Cursor(); got != ui.CursorResizeEW {
		t.Fatalf("expected CursorResizeEW hovering column border, got %v", got)
	}

	// 2. Multi-step drag +90pt -> 1:1 cursor tracking, 0 intermediate undo snapshots, 1 snapshot on PointerUp!
	tt.Press(startX, startY)
	tt.Frame()
	for _, dx := range []float32{30, 60, 90} {
		tt.Move(startX+dx, startY)
		tt.Frame()
		curRes0, _ := tt.Access("Resize column 1")
		actualDX := (curRes0.Bounds.X + curRes0.Bounds.W/2) - startX
		if math.Abs(float64(actualDX-dx)) > 1.0 {
			t.Fatalf("step +%.0fpt: resize handle drifted (actualDX=%.2f)", dx, actualDX)
		}
		if ed.history.UndoLen() != 0 {
			t.Fatalf("expected 0 undo snapshots mid-drag, got %d", ed.history.UndoLen())
		}
	}
	tt.Release(startX+90, startY)
	tt.Frame()

	if ed.history.UndoLen() != 1 {
		t.Fatalf("expected exactly 1 undo snapshot on PointerUp, got %d", ed.history.UndoLen())
	}

	live := ed.doc.Blocks[0]
	widths := TableColumnWidths(live)
	if len(widths) != 3 || widths[0] <= widths[1]+70 {
		t.Fatalf("expected col 0 widened by ~90px relative to col 1, got widths=%v", widths)
	}

	// 3. Verify TipTap standard colwidth:[int] JSON encoding & lossless DecodeDocument round-trip!
	raw := EncodeDocument(ed.doc)
	var docMap map[string]any
	if err := json.Unmarshal(raw, &docMap); err != nil {
		t.Fatalf("invalid encoded JSON: %v", err)
	}
	if !strings.Contains(string(raw), `"colwidth":[`) {
		t.Fatalf("expected TipTap colwidth array in JSON, got %s", string(raw))
	}
	rtDoc := DecodeDocument(raw)
	rtWidths := TableColumnWidths(rtDoc.Blocks[0])
	if len(rtWidths) != 3 || rtWidths[0] != widths[0] || rtWidths[1] != widths[1] || rtWidths[2] != widths[2] {
		t.Fatalf("colwidth round-trip mismatch: orig=%v rt=%v", widths, rtWidths)
	}

	// 4. Dragging right edge of LAST column (Resize column 3) after scrolling it into view works AND clamps cleanly to min 72px!
	//    First scroll horizontally right so the overflowing last-column border is visible inside the viewport.
	cell00, _ := findAccessBlock(tt, "paragraph", 0)
	tt.Scroll(cell00.X+40, cell00.Y+10, 200, 0)
	tt.Frame()
	tt.Frame()
	resLast, okLast := tt.Access("Resize column 3")
	if !okLast {
		t.Fatalf("missing last-column 'Resize column 3' handle")
	}
	lastStartX := resLast.Bounds.X + resLast.Bounds.W/2
	lastStartY := resLast.Bounds.Y + resLast.Bounds.H/2
	tt.Press(lastStartX, lastStartY)
	tt.Frame()
	tt.Move(lastStartX-400, lastStartY) // Attempt to shrink below min 72px
	tt.Frame()
	tt.Release(lastStartX-400, lastStartY)
	tt.Frame()

	widthsAfterClamp := TableColumnWidths(ed.doc.Blocks[0])
	if widthsAfterClamp[2] != int(tableMinColWidth) {
		t.Fatalf("expected last column clamped to min %dpx, got %v", int(tableMinColWidth), widthsAfterClamp)
	}

	// Test max clamping (560px) and horizontal overflow (> paper width) cleanly!
	ed.mutateStructural(props, func() bool {
		return SetTableColumnWidths(ed.doc.Blocks[0], []int{999, 40, 320})
	})
	tt.Frame()
	clamped := TableColumnWidths(ed.doc.Blocks[0])
	if clamped[0] != int(tableMaxColWidth) || clamped[1] != int(tableMinColWidth) || clamped[2] != 320 {
		t.Fatalf("expected clamped [560 72 320], got %v", clamped)
	}
	// Total width = 560 + 72 + 320 = 952 > Standard paper width (680) -> horizontal scroll active, right "+" stays visible!
	ed.focusTableCell(ed.doc.Blocks[0], 0, 0, false)
	tt.Frame()
	tt.Frame()
	addColAcc, hasAddCol := tt.Access("Add column")
	if !hasAddCol || addColAcc.Bounds.X+addColAcc.Bounds.W > 1020 {
		t.Fatalf("right '+' strip should stay reachable within viewport during horizontal overflow, got %+v", addColAcc.Bounds)
	}

	// Distribute columns via column popover clears persisted colwidth and supports Undo!
	ch, okCH := tt.Access("Column options")
	if !okCH {
		t.Fatalf("missing Column options handle with custom colwidths")
	}
	tt.ClickAt(ch.Bounds.X+ch.Bounds.W/2, ch.Bounds.Y+ch.Bounds.H/2)
	tt.Frame()
	if !tt.HasText("Equalize widths") {
		t.Fatalf("expected 'Equalize widths' item when custom widths exist; texts=%v", tt.Texts())
	}
	if err := tt.Click("Equalize widths"); err != nil {
		t.Fatalf("click Equalize widths failed: %v", err)
	}
	tt.Frame()
	if TableHasCustomColumnWidths(ed.doc.Blocks[0]) {
		t.Fatalf("Distribute columns should clear custom colwidth attrs, got %v", TableColumnWidths(ed.doc.Blocks[0]))
	}
	ed.Undo() // restore [560, 72, 320]
	tt.Frame()
	if got := TableColumnWidths(ed.doc.Blocks[0]); got[0] != int(tableMaxColWidth) {
		t.Fatalf("Undo Distribute columns should restore custom widths, got %v", got)
	}

	// 5. Undo reverts widths step-by-step back to unset original table!
	ed.Undo() // undo [560,72,320]
	tt.Frame()
	ed.Undo() // undo last-column shrink
	tt.Frame()
	ed.Undo() // undo initial col 0 drag
	tt.Frame()
	if TableHasCustomColumnWidths(ed.doc.Blocks[0]) {
		t.Fatalf("expected Undo to restore original unset colwidths, got %v", TableColumnWidths(ed.doc.Blocks[0]))
	}
}

func TestIssue39KeyboardNavigationTabAutoAppendArrowUpDownAndIssue38EscapeDelete(t *testing.T) {
	tbl := makePopulatedTestTable([][]string{
		{"H1", "H2"},
		{"Line 1\nLine 2", "R1C1"},
	})
	ToggleTableHeaderColumn(tbl) // Also verify Tab auto-append respects Header Column!
	SetTableColumnWidths(tbl, []int{220, 180})

	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_issue39_kbd", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			NewParagraphBlock("Above table"),
			tbl,
			NewParagraphBlock("Below table"),
		},
	}))
	props := contracts.BlockEditorProps{NoteID: "n_issue39_kbd", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ed.Render(c, props)
		})
	}, 980, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	liveTbl := func() *BlockNode { return ed.doc.Blocks[1] }
	cellPara := func(r, c int) *BlockNode { return liveTbl().Children[r].Children[c].Children[0] }

	// 1. Tab walks (0,0) -> (0,1) -> (1,0) -> (1,1), then Tab at final cell (1,1) appends row 2 & focuses (2,0)!
	ed.focusTableCell(liveTbl(), 0, 0, false)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if ed.focusedBlockID != cellPara(0, 1).ID {
		t.Fatalf("Tab from (0,0) expected (0,1), got %q", ed.focusedBlockID)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if ed.focusedBlockID != cellPara(1, 0).ID {
		t.Fatalf("Tab from (0,1) expected (1,0), got %q", ed.focusedBlockID)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if ed.focusedBlockID != cellPara(1, 1).ID {
		t.Fatalf("Tab from (1,0) expected (1,1), got %q", ed.focusedBlockID)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(liveTbl().Children) != 3 || ed.focusedBlockID != cellPara(2, 0).ID {
		t.Fatalf("Tab at final cell (1,1) expected 3 rows focused on (2,0), got rows=%d focus=%q",
			len(liveTbl().Children), ed.focusedBlockID)
	}
	// Auto-appended row preserves Header Column (col 0 = tableHeader) AND persisted colwidth!
	if liveTbl().Children[2].Children[0].Type != "tableHeader" || cellColWidth(liveTbl().Children[2].Children[0]) != 220 {
		t.Fatalf("Tab-appended row lost HeaderCol/colwidth: type=%q w=%d",
			liveTbl().Children[2].Children[0].Type, cellColWidth(liveTbl().Children[2].Children[0]))
	}

	// 2. Shift+Tab from (2,0) wraps cleanly back to (1,1)!
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if ed.focusedBlockID != cellPara(1, 1).ID {
		t.Fatalf("Shift+Tab from (2,0) expected (1,1), got %q", ed.focusedBlockID)
	}

	// 3. ArrowUp / ArrowDown vertical navigation + multi-line boundary awareness + block exit above/below!
	//    Focus (1,0) at end of "Line 1\nLine 2" (line 2): 1st ArrowUp stays inside (1,0) moving to line 1;
	//    2nd ArrowUp moves to (0,0); 3rd ArrowUp exits to "Above table"!
	ed.focusTableCell(liveTbl(), 1, 0, true)
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if ed.focusedBlockID != cellPara(1, 0).ID {
		t.Fatalf("1st ArrowUp from line 2 of multi-line cell (1,0) should move to line 1 within cell, got %q", ed.focusedBlockID)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if ed.focusedBlockID != cellPara(0, 0).ID {
		t.Fatalf("2nd ArrowUp from line 1 of (1,0) expected (0,0), got %q", ed.focusedBlockID)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if ed.focusedBlockID != ed.doc.Blocks[0].ID {
		t.Fatalf("ArrowUp on row 0 expected exit to 'Above table' (%q), got %q", ed.doc.Blocks[0].ID, ed.focusedBlockID)
	}

	// ArrowDown on final row (2,1) exits smoothly to "Below table"!
	ed.focusTableCell(liveTbl(), 2, 1, false)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if ed.focusedBlockID != ed.doc.Blocks[2].ID {
		t.Fatalf("ArrowDown on final row expected exit to 'Below table' (%q), got %q", ed.doc.Blocks[2].ID, ed.focusedBlockID)
	}

	// 4. Esc & 2-step Backspace deletion (#38 harmony):
	//    Open row menu -> 1st Esc closes popover -> 2nd Esc selects entire table -> Backspace deletes table -> Cmd+Z restores!
	ed.focusTableCell(liveTbl(), 1, 1, false)
	tt.Frame()
	tt.Frame()
	rh, _ := tt.Access("Row options")
	tt.ClickAt(rh.Bounds.X+rh.Bounds.W/2, rh.Bounds.Y+rh.Bounds.H/2)
	tt.Frame()
	if ed.tableMenuID == "" {
		t.Fatalf("expected row menu open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.tableMenuID != "" || ed.selectedBlockID != "" {
		t.Fatalf("1st Esc should dismiss open table menu without selecting table; menu=%q sel=%q", ed.tableMenuID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.selectedBlockID != liveTbl().ID {
		t.Fatalf("2nd Esc inside cell should select entire table %q, got %q", liveTbl().ID, ed.selectedBlockID)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(ed.doc.Blocks) != 2 || ed.doc.Blocks[1].PlainText() != "Below table" {
		t.Fatalf("Backspace on selected table should delete entire table; blocks=%d", len(ed.doc.Blocks))
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if len(ed.doc.Blocks) != 3 || ed.doc.Blocks[1].Type != "table" {
		t.Fatalf("Cmd+Z should restore deleted table cleanly")
	}
}

func TestIssue39VisualRetinaVerify(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("MOTE_ISSUE39_SHOT_DIR"))
	if shotDir != "" {
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", shotDir, err)
		}
	}

	saveShot := func(tt *ui.Tester, name string) {
		if shotDir == "" {
			return
		}
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(shotDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	for _, tc := range []struct {
		prefix string
		dark   bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.prefix, func(t *testing.T) {
			popTbl := makePopulatedTestTable([][]string{
				{"Capability", "Shortcut / Trigger", "Notes"},
				{"Edge + strips", "Hover right / bottom", "Appends column or row with zero shift"},
				{"Row & col menus", "Click 6-dot handle", "Insert, duplicate, clear, header toggle"},
				{"Column resize", "Drag vertical border", "Persists TipTap colwidth + Undo"},
			})
			ToggleTableHeaderColumn(popTbl)
			emptyTbl := NewTableBlock(3, 3)

			doc := &DocumentAST{
				Blocks: []*BlockNode{
					NewHeadingBlock(2, "Document Tables"),
					NewParagraphBlock("Populated table with Header Row + Header Column, followed by an empty 3x3 table:"),
					popTbl,
					NewParagraphBlock("Empty table density check:"),
					emptyTbl,
				},
			}

			ed := New(contracts.BlockEditorDeps{})
			noteID := "n_issue39_vis_" + tc.prefix
			ed.SetDocument(noteID, EncodeDocument(doc))
			props := contracts.BlockEditorProps{
				NoteID:     noteID,
				PaperWidth: contracts.WidthStandard,
			}

			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(tc.dark, func() {
					ui.Box(c).Fill().Background(theme.BgBody()).Children(func() {
						ed.Render(c, props)
					})
				})
			}, 920, 740, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetScale(2.0)

			// 1. Rest state (populated + empty tables, clean borders, no floating top-right bar)
			tt.Move(4, 4)
			tt.Frame()
			tt.Frame()
			saveShot(tt, tc.prefix+"_01_populated_and_empty_rest.png")

			// 2. Hover cell (1, 1) of populated table -> reveals right/bottom "+" strips + row & column grip pills
			//    Index 0: intro para, indices 1..12: 4x3 cells -> cell (1,1) is index 1+4=5.
			cell11, ok := findAccessBlock(tt, "paragraph", 5)
			if !ok {
				t.Fatalf("missing cell (1,1) rect in %s", tc.prefix)
			}
			tt.Move(cell11.X+24, cell11.Y+10)
			tt.Frame()
			tt.Frame()
			saveShot(tt, tc.prefix+"_02_hover_edges_and_handles.png")

			// 3. Click row grip pill -> Row contextual popover + targeted row wash
			rh, ok := tt.Access("Row options")
			if !ok {
				t.Fatalf("missing Row options handle in %s", tc.prefix)
			}
			tt.ClickAt(rh.Bounds.X+rh.Bounds.W/2, rh.Bounds.Y+rh.Bounds.H/2)
			tt.Frame()
			tt.Frame()
			saveShot(tt, tc.prefix+"_03_row_menu_open.png")

			// 4. Apply custom column widths & open Column contextual popover on column 1
			ed.closeTableMenu()
			livePop := ed.doc.Blocks[2]
			SetTableColumnWidths(livePop, []int{170, 185, 295})
			tt.Frame()
			tt.Move(cell11.X+24, cell11.Y+10)
			tt.Frame()
			tt.Frame()
			ch, ok := tt.Access("Column options")
			if !ok {
				t.Fatalf("missing Column options handle in %s", tc.prefix)
			}
			tt.ClickAt(ch.Bounds.X+ch.Bounds.W/2, ch.Bounds.Y+ch.Bounds.H/2)
			tt.Frame()
			tt.Frame()
			saveShot(tt, tc.prefix+"_04_col_menu_and_resized.png")

			// 5. Hover column border resize hairline on populated table + Esc-select empty table below
			ed.closeTableMenu()
			ed.selectBlock(ed.doc.Blocks[4].ID)
			tt.Frame()
			tt.Frame()
			res0, ok := tt.Access("Resize column 1")
			if !ok {
				t.Fatalf("missing Resize column 1 handle in %s", tc.prefix)
			}
			tt.Move(res0.Bounds.X+res0.Bounds.W/2, res0.Bounds.Y+res0.Bounds.H/2)
			tt.Frame()
			tt.Frame()
			saveShot(tt, tc.prefix+"_05_resize_guide_and_selected.png")
		})
	}
}

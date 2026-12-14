package editor

import (
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

const (
	tableMinColWidth     float32 = 72
	tableMaxColWidth     float32 = 560
	tableDefaultColWidth float32 = 160
	tableAutoMinColWidth float32 = 96

	tableTopHandleStripH float32 = 16
	tableRightStripW     float32 = 14
	tableBottomStripH    float32 = 16
	tableStripGap        float32 = 3

	tableRowPillW float32 = 14
	tableRowPillH float32 = 22
	tableColPillW float32 = 26
	tableColPillH float32 = 14
)

type tableMenuKind uint8

const (
	tableMenuAll tableMenuKind = iota // Full table actions menu (preserves direct tableMenuID callers)
	tableMenuRow                      // Per-row grip handle contextual menu
	tableMenuCol                      // Per-column grip handle contextual menu
)

type tableColResizeState struct {
	active      bool
	tableID     string
	colIdx      int
	startX      float32
	startWidths []float32
	liveWidths  []float32
	beforeDoc   *DocumentAST
	mutated     bool
}

const tableAxisDragThreshold float32 = 4

type tableAxisDragState struct {
	pressed   bool
	dragging  bool
	kind      tableMenuKind
	tableID   string
	fromIdx   int
	targetGap int
	startX    float32
	startY    float32
}

func (e *BlockEditor) closeTableMenu() {
	e.tableMenuID = ""
	e.tableMenuKind = tableMenuAll
	e.tableMenuRow = 0
	e.tableMenuCol = 0
	e.tableMenuIdx = 0
	e.tableMenuAnchorRect = ui.Rect{}
}

func stepMenuNavIndex(cur, delta int, disabled []bool) int {
	n := len(disabled)
	if n == 0 {
		return 0
	}
	if delta == 0 {
		delta = 1
	}
	idx := cur
	for range n {
		idx = ((idx+delta)%n + n) % n
		if !disabled[idx] {
			return idx
		}
	}
	return clampInt(cur, 0, n-1)
}

func clampEnabledMenuIndex(cur int, disabled []bool) int {
	n := len(disabled)
	if n == 0 {
		return 0
	}
	cur = clampInt(cur, 0, n-1)
	if !disabled[cur] {
		return cur
	}
	for i := range n {
		if !disabled[i] {
			return i
		}
	}
	return 0
}

func (e *BlockEditor) tableScrollState(tableID string) *ui.ScrollState {
	if e.tableScrolls == nil {
		e.tableScrolls = make(map[string]*ui.ScrollState)
	}
	st, ok := e.tableScrolls[tableID]
	if !ok {
		st = &ui.ScrollState{}
		e.tableScrolls[tableID] = st
	}
	return st
}

// --- Table AST Helpers (Header Row/Column, Row/Column CRUD, TipTap colwidth) ---

func tableColumnCount(tbl *BlockNode) int {
	if tbl == nil || tbl.Type != "table" {
		return 0
	}
	maxCols := 0
	for _, row := range tbl.Children {
		if row != nil && len(row.Children) > maxCols {
			maxCols = len(row.Children)
		}
	}
	return maxCols
}

func cellColWidth(cell *BlockNode) int {
	if cell == nil || len(cell.Attrs) == 0 {
		return 0
	}
	raw, ok := cell.Attrs["colwidth"]
	if !ok || raw == nil {
		return 0
	}
	var w int
	switch v := raw.(type) {
	case []int:
		if len(v) > 0 {
			w = v[0]
		}
	case []float64:
		if len(v) > 0 {
			w = int(math.Round(v[0]))
		}
	case []any:
		if len(v) > 0 {
			switch n := v[0].(type) {
			case float64:
				w = int(math.Round(n))
			case int:
				w = n
			case int64:
				w = int(n)
			case json.Number:
				if f, err := n.Float64(); err == nil {
					w = int(math.Round(f))
				}
			}
		}
	}
	if w <= 0 {
		return 0
	}
	return clampInt(w, int(tableMinColWidth), int(tableMaxColWidth))
}

func setCellColWidth(cell *BlockNode, width int) {
	if cell == nil {
		return
	}
	if width <= 0 {
		if cell.Attrs != nil {
			delete(cell.Attrs, "colwidth")
			if len(cell.Attrs) == 0 {
				cell.Attrs = nil
			}
		}
		return
	}
	w := clampInt(width, int(tableMinColWidth), int(tableMaxColWidth))
	cell.SetAttr("colwidth", []int{w})
}

// TableColumnWidths returns the persisted TipTap colwidth (in px, 0 if unset) for each column.
func TableColumnWidths(tbl *BlockNode) []int {
	numCols := tableColumnCount(tbl)
	if numCols == 0 {
		return nil
	}
	out := make([]int, numCols)
	for c := 0; c < numCols; c++ {
		for _, row := range tbl.Children {
			if row == nil || c >= len(row.Children) {
				continue
			}
			if w := cellColWidth(row.Children[c]); w > 0 {
				out[c] = w
				break
			}
		}
	}
	return out
}

// TableHasCustomColumnWidths reports whether any column in tbl has a persisted TipTap colwidth.
func TableHasCustomColumnWidths(tbl *BlockNode) bool {
	for _, w := range TableColumnWidths(tbl) {
		if w > 0 {
			return true
		}
	}
	return false
}

// SetTableColumnWidth persists TipTap-compatible colwidth:[w] on every cell in column colIdx.
func SetTableColumnWidth(tbl *BlockNode, colIdx, width int) bool {
	if tbl == nil || tbl.Type != "table" || colIdx < 0 {
		return false
	}
	w := clampInt(width, int(tableMinColWidth), int(tableMaxColWidth))
	changed := false
	for _, row := range tbl.Children {
		if row == nil || colIdx >= len(row.Children) || row.Children[colIdx] == nil {
			continue
		}
		if cellColWidth(row.Children[colIdx]) != w {
			changed = true
		}
		setCellColWidth(row.Children[colIdx], w)
	}
	return changed
}

// SetTableColumnWidths persists TipTap-compatible colwidth:[w] across all columns in tbl.
func SetTableColumnWidths(tbl *BlockNode, widths []int) bool {
	if tbl == nil || tbl.Type != "table" || len(widths) == 0 {
		return false
	}
	changed := false
	for _, row := range tbl.Children {
		if row == nil {
			continue
		}
		for c, cell := range row.Children {
			if cell == nil || c >= len(widths) || widths[c] <= 0 {
				continue
			}
			w := clampInt(widths[c], int(tableMinColWidth), int(tableMaxColWidth))
			if cellColWidth(cell) != w {
				changed = true
			}
			setCellColWidth(cell, w)
		}
	}
	return changed
}

// ClearTableColumnWidths removes persisted colwidth attributes from every cell in tbl.
func ClearTableColumnWidths(tbl *BlockNode) bool {
	if tbl == nil || tbl.Type != "table" {
		return false
	}
	changed := false
	for _, row := range tbl.Children {
		if row == nil {
			continue
		}
		for _, cell := range row.Children {
			if cell == nil || cell.Attrs == nil {
				continue
			}
			if _, ok := cell.Attrs["colwidth"]; ok {
				setCellColWidth(cell, 0)
				changed = true
			}
		}
	}
	return changed
}

// TableHasHeaderRow reports whether row 0 of tbl is styled as a TipTap tableHeader row.
func TableHasHeaderRow(tbl *BlockNode) bool {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 {
		return false
	}
	first := tbl.Children[0]
	if first == nil || len(first.Children) == 0 {
		return false
	}
	for _, cell := range first.Children {
		if cell == nil || cell.Type != "tableHeader" {
			return false
		}
	}
	return true
}

// TableHasHeaderColumn reports whether column 0 of tbl is styled as a TipTap tableHeader column.
func TableHasHeaderColumn(tbl *BlockNode) bool {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 {
		return false
	}
	numRows := len(tbl.Children)
	if numRows == 1 {
		row0 := tbl.Children[0]
		if row0 == nil || len(row0.Children) == 0 || row0.Children[0] == nil {
			return false
		}
		if len(row0.Children) == 1 {
			return row0.Children[0].Type == "tableHeader"
		}
		// Single-row multi-column table: header column is only distinct when col 0 is header
		// while remaining cells are not all headers.
		return row0.Children[0].Type == "tableHeader" && !TableHasHeaderRow(tbl)
	}
	for _, row := range tbl.Children {
		if row == nil || len(row.Children) == 0 || row.Children[0] == nil || row.Children[0].Type != "tableHeader" {
			return false
		}
	}
	return true
}

// ToggleTableHeaderRow switches row 0 between tableHeader and tableCell nodes,
// preserving cell (0,0) as tableHeader when Header Column is active on multi-row tables.
func ToggleTableHeaderRow(tbl *BlockNode) {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 {
		return
	}
	first := tbl.Children[0]
	if first == nil || len(first.Children) == 0 {
		return
	}
	hadRow := TableHasHeaderRow(tbl)
	hadCol := TableHasHeaderColumn(tbl)
	if hadRow {
		for cIdx, cell := range first.Children {
			if cell == nil {
				continue
			}
			if cIdx == 0 && hadCol && len(tbl.Children) > 1 {
				cell.Type = "tableHeader"
			} else {
				cell.Type = "tableCell"
			}
		}
		return
	}
	for _, cell := range first.Children {
		if cell != nil {
			cell.Type = "tableHeader"
		}
	}
}

// ToggleTableHeaderColumn switches column 0 across every row between tableHeader and tableCell nodes,
// preserving cell (0,0) as tableHeader when Header Row is active on multi-column tables.
func ToggleTableHeaderColumn(tbl *BlockNode) {
	toggleTableHeaderColumnChanged(tbl)
}

func toggleTableHeaderColumnChanged(tbl *BlockNode) bool {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 {
		return false
	}
	hadRow := TableHasHeaderRow(tbl)
	hadCol := TableHasHeaderColumn(tbl)
	changed := false
	if hadCol {
		for rIdx, row := range tbl.Children {
			if row == nil || len(row.Children) == 0 || row.Children[0] == nil {
				continue
			}
			nextType := "tableCell"
			if rIdx == 0 && hadRow && len(row.Children) > 1 {
				nextType = "tableHeader"
			}
			if row.Children[0].Type != nextType {
				row.Children[0].Type = nextType
				changed = true
			}
		}
		return changed
	}
	for _, row := range tbl.Children {
		if row != nil && len(row.Children) > 0 && row.Children[0] != nil {
			if row.Children[0].Type != "tableHeader" {
				row.Children[0].Type = "tableHeader"
				changed = true
			}
		}
	}
	return changed
}

// TableSortState returns the currently recorded sort column index and direction on tbl.
func TableSortState(tbl *BlockNode) (col int, asc bool, ok bool) {
	if tbl == nil || tbl.Type != "table" || tbl.Attrs == nil {
		return -1, true, false
	}
	dir := strings.ToLower(strings.TrimSpace(tbl.AttrString("sortDir")))
	if dir != "asc" && dir != "desc" {
		return -1, true, false
	}
	col = tbl.AttrInt("sortCol", -1)
	if col < 0 || col >= tableColumnCount(tbl) {
		return -1, true, false
	}
	return col, dir == "asc", true
}

func tableCellSortText(row *BlockNode, colIdx int) string {
	if row == nil || colIdx < 0 || colIdx >= len(row.Children) || row.Children[colIdx] == nil {
		return ""
	}
	return strings.TrimSpace(row.Children[colIdx].PlainText())
}

// SortTableByColumn stably sorts data rows of tbl by colIdx (preserving row 0 when TableHasHeaderRow is true).
func SortTableByColumn(tbl *BlockNode, colIdx int, asc bool) bool {
	if tbl == nil || tbl.Type != "table" || colIdx < 0 || colIdx >= tableColumnCount(tbl) {
		return false
	}
	startRow := 0
	if TableHasHeaderRow(tbl) {
		startRow = 1
	}
	if len(tbl.Children)-startRow < 2 {
		return false
	}
	rows := slices.Clone(tbl.Children[startRow:])
	keys := make([]string, len(rows))
	nums := make([]float64, len(rows))
	isNum := make([]bool, len(rows))
	idxOf := make(map[*BlockNode]int, len(rows))
	for i, r := range rows {
		idxOf[r] = i
		k := tableCellSortText(r, colIdx)
		keys[i] = k
		if k != "" {
			if f, err := strconv.ParseFloat(strings.ReplaceAll(k, ",", ""), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				nums[i] = f
				isNum[i] = true
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		ai, bi := idxOf[rows[i]], idxOf[rows[j]]
		ka, kb := keys[ai], keys[bi]
		if ka == "" && kb == "" {
			return false
		}
		if ka == "" {
			return false
		}
		if kb == "" {
			return true
		}
		var cmp int
		if isNum[ai] && isNum[bi] {
			switch {
			case nums[ai] < nums[bi]:
				cmp = -1
			case nums[ai] > nums[bi]:
				cmp = 1
			}
		} else {
			la, lb := strings.ToLower(ka), strings.ToLower(kb)
			switch {
			case la < lb:
				cmp = -1
			case la > lb:
				cmp = 1
			}
		}
		if asc {
			return cmp < 0
		}
		return cmp > 0
	})
	dirStr := "desc"
	if asc {
		dirStr = "asc"
	}
	prevCol, prevAsc, hasPrev := TableSortState(tbl)
	orderChanged := false
	for i, r := range rows {
		if tbl.Children[startRow+i] != r {
			orderChanged = true
			break
		}
	}
	if !orderChanged && hasPrev && prevCol == colIdx && prevAsc == asc {
		return false
	}
	copy(tbl.Children[startRow:], rows)
	tbl.SetAttr("sortCol", colIdx)
	tbl.SetAttr("sortDir", dirStr)
	return true
}

// TableColumnAlign returns the persisted alignment ("left", "center", or "right") for colIdx.
func TableColumnAlign(tbl *BlockNode, colIdx int) string {
	if tbl == nil || tbl.Type != "table" || colIdx < 0 {
		return "left"
	}
	for _, row := range tbl.Children {
		if row == nil || colIdx >= len(row.Children) || row.Children[colIdx] == nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(row.Children[colIdx].AttrString("textAlign"))) {
		case "center":
			return "center"
		case "right":
			return "right"
		}
	}
	return "left"
}

// SetTableColumnAlign stores column alignment ("left", "center", or "right") on every cell in colIdx.
func SetTableColumnAlign(tbl *BlockNode, colIdx int, align string) bool {
	if tbl == nil || tbl.Type != "table" || colIdx < 0 || colIdx >= tableColumnCount(tbl) {
		return false
	}
	norm := strings.ToLower(strings.TrimSpace(align))
	if norm != "center" && norm != "right" {
		norm = ""
	}
	changed := false
	for _, row := range tbl.Children {
		if row == nil || colIdx >= len(row.Children) || row.Children[colIdx] == nil {
			continue
		}
		cell := row.Children[colIdx]
		cur := strings.ToLower(strings.TrimSpace(cell.AttrString("textAlign")))
		if cur != "center" && cur != "right" {
			cur = ""
		}
		if cur == norm {
			continue
		}
		if norm == "" {
			delete(cell.Attrs, "textAlign")
		} else {
			cell.SetAttr("textAlign", norm)
		}
		changed = true
	}
	return changed
}

// InsertTableRowAt inserts a new row at idx (clamped to [0..len(tbl.Children)]),
// preserving header-row, header-column, and persisted colwidth attributes.
func InsertTableRowAt(tbl *BlockNode, idx int) bool {
	if tbl == nil || tbl.Type != "table" {
		return false
	}
	idx = clampInt(idx, 0, len(tbl.Children))
	cols := tableColumnCount(tbl)
	if cols == 0 {
		cols = 2
	}
	hasHeaderRow := TableHasHeaderRow(tbl)
	hasHeaderCol := TableHasHeaderColumn(tbl)
	colWidths := TableColumnWidths(tbl)

	if idx == 0 && hasHeaderRow && len(tbl.Children) > 0 {
		for cIdx, c := range tbl.Children[0].Children {
			if c == nil {
				continue
			}
			if cIdx == 0 && hasHeaderCol {
				c.Type = "tableHeader"
			} else {
				c.Type = "tableCell"
			}
		}
	}

	cells := make([]*BlockNode, cols)
	for i := 0; i < cols; i++ {
		ct := "tableCell"
		if (idx == 0 && hasHeaderRow) || (i == 0 && hasHeaderCol) {
			ct = "tableHeader"
		}
		cell := &BlockNode{
			ID:       nextBlockID(),
			Type:     ct,
			Children: []*BlockNode{NewParagraphBlock("")},
		}
		if i < len(colWidths) && colWidths[i] > 0 {
			setCellColWidth(cell, colWidths[i])
		}
		cells[i] = cell
	}
	newRow := &BlockNode{ID: nextBlockID(), Type: "tableRow", Children: cells}
	tbl.Children = slices.Insert(tbl.Children, idx, newRow)
	return true
}

// AddTableRow appends a new data row matching the table's column count, header-column, and colwidths.
func AddTableRow(tbl *BlockNode) {
	if tbl == nil || tbl.Type != "table" {
		return
	}
	InsertTableRowAt(tbl, len(tbl.Children))
}

// DuplicateTableRow clones row at idx with fresh IDs and inserts it immediately below (at idx+1).
// When duplicating row 0 (header row), the cloned row becomes data cells (preserving header col 0 if active).
func DuplicateTableRow(tbl *BlockNode, idx int) bool {
	if tbl == nil || tbl.Type != "table" || idx < 0 || idx >= len(tbl.Children) || tbl.Children[idx] == nil {
		return false
	}
	hasHeaderRow := TableHasHeaderRow(tbl)
	hasHeaderCol := TableHasHeaderColumn(tbl)
	dup := tbl.Children[idx].CloneWithNewIDs()
	if idx == 0 && hasHeaderRow {
		for cIdx, cell := range dup.Children {
			if cell == nil {
				continue
			}
			if cIdx == 0 && hasHeaderCol {
				cell.Type = "tableHeader"
			} else {
				cell.Type = "tableCell"
			}
		}
	}
	tbl.Children = slices.Insert(tbl.Children, idx+1, dup)
	return true
}

// ClearTableRow empties the content of every cell in row idx while preserving cell types and attributes.
func ClearTableRow(tbl *BlockNode, idx int) bool {
	if tbl == nil || tbl.Type != "table" || idx < 0 || idx >= len(tbl.Children) || tbl.Children[idx] == nil {
		return false
	}
	changed := false
	for _, cell := range tbl.Children[idx].Children {
		if cell == nil {
			continue
		}
		if cellHasContent(cell) {
			changed = true
		}
		cell.Children = []*BlockNode{NewParagraphBlock("")}
	}
	return changed
}

// DeleteTableRow removes row at idx (keeps at least 1 row, preserving header row if row 0 was deleted).
func DeleteTableRow(tbl *BlockNode, idx int) {
	if tbl == nil || len(tbl.Children) <= 1 || idx < 0 || idx >= len(tbl.Children) {
		return
	}
	hadHeader := TableHasHeaderRow(tbl)
	tbl.Children = slices.Delete(tbl.Children, idx, idx+1)
	if idx == 0 && hadHeader && len(tbl.Children) > 0 && tbl.Children[0] != nil {
		for _, c := range tbl.Children[0].Children {
			if c != nil {
				c.Type = "tableHeader"
			}
		}
	}
}

// InsertTableColumnAt inserts a new column at colIdx across every row in tbl,
// preserving header-row, header-column, and custom colwidth settings.
func InsertTableColumnAt(tbl *BlockNode, colIdx int) bool {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 {
		return false
	}
	hasHeaderRow := TableHasHeaderRow(tbl)
	hasHeaderCol := TableHasHeaderColumn(tbl)
	hasCustomW := TableHasCustomColumnWidths(tbl)
	newColW := 0
	if hasCustomW {
		newColW = int(tableDefaultColWidth)
		if existing := TableColumnWidths(tbl); len(existing) > 0 {
			ref := clampInt(colIdx-1, 0, len(existing)-1)
			if existing[ref] > 0 {
				newColW = clampInt(existing[ref], 100, 240)
			}
		}
	}

	for rIdx, row := range tbl.Children {
		if row == nil {
			continue
		}
		at := clampInt(colIdx, 0, len(row.Children))
		if at == 0 && hasHeaderCol && len(row.Children) > 0 && row.Children[0] != nil {
			if rIdx == 0 && hasHeaderRow {
				row.Children[0].Type = "tableHeader"
			} else {
				row.Children[0].Type = "tableCell"
			}
		}
		ct := "tableCell"
		if (rIdx == 0 && hasHeaderRow) || (at == 0 && hasHeaderCol) {
			ct = "tableHeader"
		}
		newCell := &BlockNode{
			ID:       nextBlockID(),
			Type:     ct,
			Children: []*BlockNode{NewParagraphBlock("")},
		}
		if newColW > 0 {
			setCellColWidth(newCell, newColW)
		}
		row.Children = slices.Insert(row.Children, at, newCell)
	}
	return true
}

// AddTableColumn appends a column to every row in tbl.
func AddTableColumn(tbl *BlockNode) {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 {
		return
	}
	InsertTableColumnAt(tbl, tableColumnCount(tbl))
}

// DuplicateTableColumn clones column colIdx across every row with fresh IDs and inserts it at colIdx+1.
// When duplicating column 0 (header column), cloned body cells become tableCell (preserving header row 0 if active).
func DuplicateTableColumn(tbl *BlockNode, colIdx int) bool {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 || colIdx < 0 {
		return false
	}
	hasHeaderRow := TableHasHeaderRow(tbl)
	hasHeaderCol := TableHasHeaderColumn(tbl)
	mutated := false
	for rIdx, row := range tbl.Children {
		if row == nil || colIdx >= len(row.Children) || row.Children[colIdx] == nil {
			continue
		}
		dup := row.Children[colIdx].CloneWithNewIDs()
		if colIdx == 0 && hasHeaderCol {
			if rIdx == 0 && hasHeaderRow {
				dup.Type = "tableHeader"
			} else {
				dup.Type = "tableCell"
			}
		}
		row.Children = slices.Insert(row.Children, colIdx+1, dup)
		mutated = true
	}
	return mutated
}

// ClearTableColumn empties the content of every cell in column colIdx while preserving cell types and attributes.
func ClearTableColumn(tbl *BlockNode, colIdx int) bool {
	if tbl == nil || tbl.Type != "table" || colIdx < 0 {
		return false
	}
	changed := false
	for _, row := range tbl.Children {
		if row == nil || colIdx >= len(row.Children) || row.Children[colIdx] == nil {
			continue
		}
		cell := row.Children[colIdx]
		if cellHasContent(cell) {
			changed = true
		}
		cell.Children = []*BlockNode{NewParagraphBlock("")}
	}
	return changed
}

// DeleteTableColumn removes column at idx from every row (keeps at least 1 column,
// preserving header column styling when column 0 is deleted).
func DeleteTableColumn(tbl *BlockNode, idx int) {
	if tbl == nil || tbl.Type != "table" || idx < 0 {
		return
	}
	hadHeaderCol := TableHasHeaderColumn(tbl)
	for _, row := range tbl.Children {
		if row == nil || len(row.Children) <= 1 || idx >= len(row.Children) {
			continue
		}
		row.Children = slices.Delete(row.Children, idx, idx+1)
		if idx == 0 && hadHeaderCol && len(row.Children) > 0 && row.Children[0] != nil {
			row.Children[0].Type = "tableHeader"
		}
	}
}

func normalizeTableHeaderCellTypes(tbl *BlockNode, hasHeaderRow, hasHeaderCol bool) {
	if tbl == nil || tbl.Type != "table" {
		return
	}
	for rIdx, row := range tbl.Children {
		if row == nil {
			continue
		}
		for cIdx, cell := range row.Children {
			if cell == nil {
				continue
			}
			if (rIdx == 0 && hasHeaderRow) || (cIdx == 0 && hasHeaderCol) {
				cell.Type = "tableHeader"
			} else {
				cell.Type = "tableCell"
			}
		}
	}
}

// MoveTableRow reorders row fromRow to position toRow within blk, preserving header-row
// and header-column cell types on row 0 / col 0 according to the table's header settings.
func MoveTableRow(blk *BlockNode, fromRow, toRow int) bool {
	if blk == nil || blk.Type != "table" || len(blk.Children) < 2 {
		return false
	}
	if fromRow < 0 || fromRow >= len(blk.Children) || toRow < 0 || toRow >= len(blk.Children) || fromRow == toRow {
		return false
	}
	hasHeaderRow := TableHasHeaderRow(blk)
	hasHeaderCol := TableHasHeaderColumn(blk)

	row := blk.Children[fromRow]
	blk.Children = slices.Delete(blk.Children, fromRow, fromRow+1)
	blk.Children = slices.Insert(blk.Children, toRow, row)
	normalizeTableHeaderCellTypes(blk, hasHeaderRow, hasHeaderCol)
	return true
}

// MoveTableColumn reorders column fromCol to position toCol across every row of blk,
// preserving header-row and header-column cell types on row 0 / col 0 and permuting
// persisted colwidth attributes to follow the moved column.
func MoveTableColumn(blk *BlockNode, fromCol, toCol int) bool {
	if blk == nil || blk.Type != "table" || len(blk.Children) == 0 {
		return false
	}
	numCols := tableColumnCount(blk)
	if numCols < 2 || fromCol < 0 || fromCol >= numCols || toCol < 0 || toCol >= numCols || fromCol == toCol {
		return false
	}
	hasHeaderRow := TableHasHeaderRow(blk)
	hasHeaderCol := TableHasHeaderColumn(blk)
	colWidths := TableColumnWidths(blk)
	hasCustomW := TableHasCustomColumnWidths(blk)

	for _, row := range blk.Children {
		if row == nil || fromCol >= len(row.Children) || toCol >= len(row.Children) {
			continue
		}
		cell := row.Children[fromCol]
		row.Children = slices.Delete(row.Children, fromCol, fromCol+1)
		row.Children = slices.Insert(row.Children, toCol, cell)
	}
	if hasCustomW && len(colWidths) == numCols {
		w := colWidths[fromCol]
		colWidths = slices.Delete(colWidths, fromCol, fromCol+1)
		colWidths = slices.Insert(colWidths, toCol, w)
		for _, row := range blk.Children {
			if row == nil {
				continue
			}
			for cIdx, cell := range row.Children {
				if cell == nil || cIdx >= len(colWidths) {
					continue
				}
				setCellColWidth(cell, colWidths[cIdx])
			}
		}
	}
	normalizeTableHeaderCellTypes(blk, hasHeaderRow, hasHeaderCol)
	return true
}

func cellHasContent(cell *BlockNode) bool {
	if cell == nil || len(cell.Children) == 0 {
		return false
	}
	if len(cell.Children) > 1 {
		return true
	}
	ch := cell.Children[0]
	if ch == nil {
		return false
	}
	if ch.Type != "paragraph" {
		return true
	}
	return len(ch.Inlines) > 0 || len(ch.Children) > 0
}

func (e *BlockEditor) clearTableRowWithCleanup(tbl *BlockNode, rowIdx int) bool {
	if tbl == nil || rowIdx < 0 || rowIdx >= len(tbl.Children) || tbl.Children[rowIdx] == nil {
		return false
	}
	for _, cell := range tbl.Children[rowIdx].Children {
		if cell != nil {
			for _, ch := range cell.Children {
				e.deleteSubtreeStates(ch)
			}
		}
	}
	return ClearTableRow(tbl, rowIdx)
}

func (e *BlockEditor) clearTableColumnWithCleanup(tbl *BlockNode, colIdx int) bool {
	if tbl == nil || colIdx < 0 {
		return false
	}
	for _, row := range tbl.Children {
		if row == nil || colIdx >= len(row.Children) || row.Children[colIdx] == nil {
			continue
		}
		for _, ch := range row.Children[colIdx].Children {
			e.deleteSubtreeStates(ch)
		}
	}
	return ClearTableColumn(tbl, colIdx)
}

func (e *BlockEditor) deleteTableRowWithCleanup(tbl *BlockNode, rowIdx int) bool {
	if tbl == nil || len(tbl.Children) <= 1 || rowIdx < 0 || rowIdx >= len(tbl.Children) {
		return false
	}
	e.deleteSubtreeStates(tbl.Children[rowIdx])
	DeleteTableRow(tbl, rowIdx)
	return true
}

func (e *BlockEditor) deleteTableColumnWithCleanup(tbl *BlockNode, colIdx int) bool {
	if tbl == nil || tableColumnCount(tbl) <= 1 || colIdx < 0 {
		return false
	}
	for _, row := range tbl.Children {
		if row != nil && colIdx < len(row.Children) && row.Children[colIdx] != nil {
			e.deleteSubtreeStates(row.Children[colIdx])
		}
	}
	DeleteTableColumn(tbl, colIdx)
	return true
}

func (e *BlockEditor) deleteWholeTable(blk *BlockNode, props contracts.BlockEditorProps) {
	if blk == nil {
		return
	}
	e.closeTableMenu()
	var nextID string
	deleted := e.mutateStructural(props, func() bool {
		e.deleteSubtreeStates(blk)
		var delOK bool
		nextID, delOK = e.doc.DeleteBlock(blk.ID)
		if delOK && e.focusedTableID == blk.ID {
			e.focusedTableID = ""
			e.focusedTableRow = 0
			e.focusedTableCol = 0
		}
		if delOK && e.tableHoverID == blk.ID {
			e.tableHoverID = ""
			e.tableHoverRow = -1
			e.tableHoverCol = -1
		}
		return delOK
	})
	if nextID != "" {
		if nextLoc, found := e.doc.FindBlock(nextID); found {
			e.focusBlockWithCaret(nextLoc.Block, true)
		}
	}
	if deleted && e.deps.OnBlockDeleted != nil {
		e.deps.OnBlockDeleted(blockDisplayName("table"), func() {
			e.Undo()
		})
	}
}

func resolveTableColumnWidths(tbl *BlockNode, availInnerW float32, activeDrag *tableColResizeState) []float32 {
	numCols := tableColumnCount(tbl)
	if numCols == 0 {
		return nil
	}
	if activeDrag != nil && activeDrag.active && activeDrag.tableID == tbl.ID && len(activeDrag.liveWidths) == numCols {
		return slices.Clone(activeDrag.liveWidths)
	}
	stored := TableColumnWidths(tbl)
	hasCustom := false
	for _, w := range stored {
		if w > 0 {
			hasCustom = true
			break
		}
	}
	out := make([]float32, numCols)
	if hasCustom {
		for i, w := range stored {
			if w > 0 {
				out[i] = float32(clampInt(w, int(tableMinColWidth), int(tableMaxColWidth)))
			} else {
				out[i] = tableDefaultColWidth
			}
		}
		return out
	}
	if availInnerW < tableMinColWidth {
		availInnerW = float32(numCols) * tableDefaultColWidth
	}
	eq := availInnerW / float32(numCols)
	if eq < tableAutoMinColWidth {
		for i := range out {
			out[i] = tableAutoMinColWidth
		}
		return out
	}
	base := float32(math.Floor(float64(eq)))
	rem := availInnerW - base*float32(numCols)
	for i := range out {
		out[i] = base
		if i == numCols-1 {
			out[i] += rem
		}
	}
	return out
}

func clampFloat32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// --- Structured Document Table Block Renderer ---

func (e *BlockEditor) renderTable(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	if len(blk.Children) == 0 {
		blk.Children = NewTableBlock(2, 2).Children
	}
	numRows := len(blk.Children)
	numCols := tableColumnCount(blk)
	if numCols == 0 {
		blk.Children = NewTableBlock(2, 2).Children
		numRows = len(blk.Children)
		numCols = tableColumnCount(blk)
	}

	outer := ui.Column(c.Key("tbl-outer-" + blk.ID)).FillWidth()
	outerBounds := outer.Bounds()

	availOuterW := outerBounds.W
	if availOuterW <= 0 {
		paperW, fullBleed := resolvePaperWidth(props)
		if fullBleed || paperW <= 0 {
			if winW, _ := c.Size(); winW > 0 {
				paperW = max(360, winW-2*EditorHorizontalPadding-EditorTopHandleGutterWidth)
			} else {
				paperW = float32(contracts.WidthStandard)
			}
		}
		availOuterW = max(240, paperW)
	}

	showTableChrome := !props.ReadOnly && !props.Compact
	rightReserveW := float32(0)
	if showTableChrome {
		rightReserveW = tableRightStripW + tableStripGap
	}
	availGridW := max(tableMinColWidth+2, availOuterW-rightReserveW)
	availInnerW := max(tableMinColWidth, availGridW-2)

	resizingThis := e.tableResize.active && e.tableResize.tableID == blk.ID
	draggingThis := e.tableDrag.pressed && e.tableDrag.tableID == blk.ID
	colWidths := resolveTableColumnWidths(blk, availInnerW, &e.tableResize)
	colLefts := make([]float32, numCols)
	colAligns := make([]string, numCols)
	var innerTotalW float32
	for i, w := range colWidths {
		colLefts[i] = innerTotalW
		innerTotalW += w
		colAligns[i] = TableColumnAlign(blk, i)
	}
	sortCol, sortAsc, hasSort := TableSortState(blk)
	gridOuterW := innerTotalW + 2
	viewportW := min(gridOuterW, availGridW)
	scrollSt := e.tableScrollState(blk.ID)
	if gridOuterW <= availGridW+0.5 {
		scrollSt.X = 0
	}
	if e.pendingTableScrollID == blk.ID && e.pendingTableScrollCol >= 0 && numCols > 0 {
		tc := clampInt(e.pendingTableScrollCol, 0, numCols-1)
		colL := colLefts[tc]
		colR := colL + colWidths[tc] + 2
		maxX := max(float32(0), gridOuterW-viewportW)
		if colL < scrollSt.X {
			scrollSt.X = colL
		} else if colR > scrollSt.X+viewportW {
			scrollSt.X = colR - viewportW
		}
		scrollSt.X = clampFloat32(scrollSt.X, 0, maxX)
		e.pendingTableScrollID = ""
		e.pendingTableScrollCol = -1
	}

	menuOpenThis := e.tableMenuID == blk.ID
	outerHovered := outer.Hovered()
	outerFocused := outer.FocusWithin()
	showControls := showTableChrome && (outerHovered || outerFocused || menuOpenThis || resizingThis || draggingThis)
	gridRad := design.SurfaceRadiusBlock()

	ctrlFade := design.WithMotion(c, ui.ElementTransition{
		Duration:     110 * time.Millisecond,
		ExitDuration: 90 * time.Millisecond,
		Ease:         ui.EaseOut,
		Colors:       true,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	})
	handleSlide := design.WithMotion(c, ui.ElementTransition{
		Animation:    &design.AnimMicro,
		ExitDuration: 90 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Position:     true,
		Colors:       true,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	})

	hoveredRow := -1
	hoveredCol := -1
	highlightRow := -1
	highlightCol := -1
	anyResizeHovered := false
	rowRects := make([]ui.Rect, numRows)
	var gridBounds ui.Rect

	lineCol := theme.TableLine()
	headerBg := tableHeaderBg()
	accentCol := design.ColorBrandAccent()
	hlFill := design.Alpha(accentCol, 0.06)
	hlStroke := design.Alpha(accentCol, 0.34)
	isTableSelected := e.selectedBlockID == blk.ID && e.mathEditBlockID != blk.ID
	isTableMultiSel := e.selectedBlockIDs[blk.ID]
	isTableBlockMenu := e.blockMenuID == blk.ID

	outer.Children(func() {
		// 1. Compact reserved top handle strip (zero layout shift on hover; also preserves #38 top-strip block selection click).
		if showTableChrome {
			ui.Box(c.Key("tbl-top-strip-" + blk.ID)).FillWidth().Height(tableTopHandleStripH).Shrink(0)
		}

		// 2. Main row: horizontally-scrollable table grid + full-height right "+" append-column strip.
		midRow := ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(tableStripGap)
		midRow.Children(func() {
			hsc := design.ApplyScrollbar(
				ui.ScrollHorizontal(c.Key("tbl-hscroll-"+blk.ID)).
					Width(viewportW).
					Shrink(0).
					TrackScroll(scrollSt),
				0,
			)
			selTarget := float32(0)
			if isTableMultiSel {
				selTarget = 1
			}
			selAlpha := selTarget
			if !c.Preferences().ReduceMotion && !c.Instant() {
				selAlpha = hsc.AnimateTo("sel-alpha", selTarget, design.AnimMicro)
			}
			cmtDec := e.computeBlockCommentDecoration(blk, nil, 0, outerHovered, props)
			paintCombinedBlockOverlay(hsc, gridRad, selAlpha, isTableSelected, isTableBlockMenu, cmtDec)
			hsc.Children(func() {
				canvas := ui.Column(c.Key("tbl-canvas-" + blk.ID)).Width(gridOuterW).Shrink(0)
				canvas.Children(func() {
					grid := ui.Column(c.Key("tbl-grid-"+blk.ID)).
						Width(gridOuterW).
						Border(1, lineCol).
						Radius(gridRad).
						Clip()
					gridBounds = grid.Bounds()
					grid.Children(func() {
						const editorTableRowVirtThreshold = 30
						useRowVirt := !props.Compact &&
							len(blk.Children) > editorTableRowVirtThreshold &&
							e.frameViewportH > 0 &&
							!(draggingThis && e.tableDrag.dragging && e.tableDrag.kind == tableMenuRow)

						var pinnedRows map[int]bool
						var viewTop, viewBot float32
						if useRowVirt {
							e.topLevelVirtActiveThisFrame = true
							pinRow := highlightRow
							if pinRow < 0 && showControls {
								pinRow, _ = e.resolveActiveTableHandleCell(blk, outerHovered, outerFocused, numRows, numCols)
							}
							if draggingThis && e.tableDrag.kind == tableMenuRow {
								pinRow = e.tableDrag.fromIdx
							}
							pinnedRows = e.tablePinnedRowIndices(blk, pinRow, menuOpenThis)
							if gridBounds.W > 0 || gridBounds.H > 0 {
								relTop := e.frameScrollTopY - gridBounds.Y
								viewTop = relTop - 260
								viewBot = relTop + max(e.frameViewportH, 600) + 320
							} else {
								viewTop = e.scroll.Y - e.frameEstY - 260
								viewBot = e.scroll.Y - e.frameEstY + max(e.frameViewportH, 600) + 320
							}
						}

						curY := float32(0)
						skippedStart := -1
						skippedH := float32(0)
						flushSkippedRows := func() {
							if skippedStart >= 0 && skippedH > 0 {
								sp := ui.Box(c.Key("tbl-virt-" + blk.ID + "-" + itoa(skippedStart))).
									Width(innerTotalW).
									Height(skippedH).
									Shrink(0)
								if skippedStart > 0 {
									sp.BorderWidth(1, 0, 0, 0).BorderColor(lineCol)
								}
							}
							skippedStart = -1
							skippedH = 0
						}

						lastRowIdx := len(blk.Children) - 1
						for rIdx, rowNode := range blk.Children {
							if rowNode == nil {
								continue
							}
							var estRowH float32
							if useRowVirt {
								estRowH = e.estimateTableRowHeight(rowNode)
								inView := rIdx == 0 || rIdx == lastRowIdx ||
									(curY+estRowH >= viewTop && curY <= viewBot) ||
									pinnedRows[rIdx]
								if !inView {
									if skippedStart < 0 {
										skippedStart = rIdx
									}
									skippedH += estRowH
									curY += estRowH
									e.frameEstY += estRowH
									continue
								}
								flushSkippedRows()
							}
							c.Key(rowNode.ID)
							rowEl := ui.Row(c).Width(innerTotalW).AlignItems(ui.Stretch)
							if rIdx > 0 {
								rowEl.BorderWidth(1, 0, 0, 0).BorderColor(lineCol)
							}
							if rowEl.Hovered() {
								hoveredRow = rIdx
							}
							rowEl.Children(func() {
								savedTID, savedTR, savedTC := e.renderingTableID, e.renderingTableRow, e.renderingTableCol
								savedParent := e.renderingParent
								e.renderingTableID = blk.ID
								e.renderingTableRow = rIdx
								for cIdx, cell := range rowNode.Children {
									if cell == nil {
										continue
									}
									e.renderingTableCol = cIdx
									e.renderingParent = cell
									c.Key(cell.ID)
									isHeader := cell.Type == "tableHeader"
									cw := tableDefaultColWidth
									if cIdx < len(colWidths) {
										cw = colWidths[cIdx]
									}
									padLeft := float32(10)
									if cIdx == 0 {
										padLeft = 14 // breathing room beside shifted left-border row grip pill
									}
									var colAlign string
									if cIdx < len(colAligns) {
										colAlign = colAligns[cIdx]
									} else {
										colAlign = TableColumnAlign(blk, cIdx)
									}
									isSortedCol := hasSort && sortCol == cIdx
									canSortCol := !props.Compact && rIdx == 0 && isHeader && len(blk.Children) > 1
									padRight := float32(10)
									if canSortCol {
										padRight = 24 // reserved slot for hover/active sort button (0pt reflow)
									}
									cellEl := ui.Column(c).
										Width(cw).
										Shrink(0).
										Padding(6, padRight, 6, padLeft)
									if isHeader {
										cellEl.Background(headerBg)
									}
									if cIdx > 0 {
										cellEl.BorderWidth(0, 0, 0, 1).BorderColor(lineCol)
									}
									cellHovered := cellEl.Hovered()
									if cellHovered {
										hoveredRow = rIdx
										hoveredCol = cIdx
									}
									colIdxCopy := cIdx
									cellEl.Children(func() {
										prevInnerW := e.curPaperInnerW
										e.curPaperInnerW = max(float32(40), cw-padLeft-padRight)
										if len(cell.Children) == 0 {
											cell.Children = []*BlockNode{NewParagraphBlock("")}
										}
										for _, ch := range cell.Children {
											if ch.Type == "paragraph" {
												e.renderTableCellParagraphAligned(c, ch, props, isHeader, colAlign)
											} else {
												e.renderBlockContent(c, ch, props, depth+1)
											}
										}
										if canSortCol && (isSortedCol || (!props.ReadOnly && cellHovered)) {
											sortIcon := "arrow-up-down"
											sortTip := "Sort ascending"
											nextAsc := true
											if isSortedCol {
												if sortAsc {
													sortIcon = "arrow-up"
													sortTip = "Sort descending"
													nextAsc = false
												} else {
													sortIcon = "arrow-down"
													sortTip = "Sort ascending"
													nextAsc = true
												}
											}
											sortBtn := ui.ButtonBase(c.Key("tbl-sort-"+blk.ID+"-"+itoa(colIdxCopy))).
												Absolute().
												Right(4).
												Top(6).
												ZIndex(4).
												Size(18, 18).
												Radius(4).
												Center().
												FocusRing(false).
												KeepFocus().
												Label("Sort column").
												Tooltip(sortTip)
											if !props.ReadOnly {
												sortBtn.Cursor(ui.CursorPointer).OnClick(func() {
													e.mutateStructural(props, func() bool {
														return SortTableByColumn(blk, colIdxCopy, nextAsc)
													})
												})
												if sortBtn.Hovered() {
													sortBtn.Background(design.ColorWashHover())
												}
											}
											iconCol := design.ColorMutedForeground()
											if isSortedCol {
												iconCol = design.ColorBrandAccent()
											}
											sortBtn.Children(func() {
												design.Icon(c, sortIcon, 11, iconCol)
											})
										}
										e.curPaperInnerW = prevInnerW
									})
								}
								e.renderingTableID, e.renderingTableRow, e.renderingTableCol = savedTID, savedTR, savedTC
								e.renderingParent = savedParent
							})
							rb := rowEl.Bounds()
							rowRects[rIdx] = rb
							if useRowVirt {
								if rb.H > 0 {
									e.recordTableRowHeight(rowNode.ID, rb.H)
									curY += rb.H
								} else {
									curY += estRowH
								}
							}
						}
						if useRowVirt {
							flushSkippedRows()
						}
					})
					// Paint targeted row / column selection wash and active drag-reorder insertion line.
					grid.DrawOver(func(pt *ui.Painter, r ui.Rect) {
						if highlightRow >= 0 && highlightRow < len(rowRects) {
							rr := rowRects[highlightRow]
							if rr.H > 0 && gridBounds.H > 0 {
								relY := rr.Y - gridBounds.Y
								rect := ui.Rect{X: r.X + 1, Y: r.Y + relY, W: max(0, r.W-2), H: rr.H}
								pt.Fill(rect, hlFill, 0)
								pt.Stroke(rect, hlStroke, 0, 1)
							}
						}
						if highlightCol >= 0 && highlightCol < len(colWidths) {
							cx := r.X + 1 + colLefts[highlightCol]
							rect := ui.Rect{X: cx, Y: r.Y + 1, W: colWidths[highlightCol], H: max(0, r.H-2)}
							pt.Fill(rect, hlFill, 0)
							pt.Stroke(rect, hlStroke, 0, 1)
						}
						if draggingThis && e.tableDrag.dragging {
							switch e.tableDrag.kind {
							case tableMenuRow:
								gap := clampInt(e.tableDrag.targetGap, 0, numRows)
								var lineY float32
								switch {
								case gap <= 0:
									lineY = r.Y + 1
								case gap < len(rowRects) && rowRects[gap].H > 0 && gridBounds.H > 0:
									lineY = r.Y + (rowRects[gap].Y - gridBounds.Y) - 1
								default:
									lineY = r.Y + max(1, r.H-3)
								}
								pt.Fill(ui.Rect{X: r.X + 1, Y: lineY, W: max(0, r.W-2), H: 2}, accentCol, 1)
							case tableMenuCol:
								gap := clampInt(e.tableDrag.targetGap, 0, numCols)
								var lineX float32
								switch {
								case gap <= 0:
									lineX = r.X + 1
								case gap < len(colLefts):
									lineX = r.X + 1 + colLefts[gap] - 1
								default:
									lineX = r.X + max(1, r.W-3)
								}
								pt.Fill(ui.Rect{X: lineX, Y: r.Y + 1, W: 2, H: max(0, r.H-2)}, accentCol, 1)
							}
						}
					})

					// Interactive column-border resize handles (between columns + right edge of last column).
					if !props.ReadOnly {
						for cIdx := 0; cIdx < numCols; cIdx++ {
							colI := cIdx
							borderX := 1 + colLefts[colI] + colWidths[colI]
							handleW := float32(9)
							handleLeft := borderX - handleW/2
							lineOffX := (handleW - 2) / 2
							if colI == numCols-1 {
								handleW = 8
								handleLeft = borderX - handleW + 0.5
								lineOffX = handleW - 2.5
							}
							isActiveDrag := resizingThis && e.tableResize.colIdx == colI
							resHandle := ui.Box(c.Key("tbl-col-resize-" + blk.ID + "-" + itoa(colI))).
								Label("Resize column " + itoa(colI+1)).
								Tooltip("Drag to resize · Double-click to reset all columns").
								Absolute().
								Left(handleLeft).
								Top(0).
								Bottom(0).
								Width(handleW).
								Cursor(ui.CursorResizeEW)
							resHovered := resHandle.Hovered()
							if resHovered {
								anyResizeHovered = true
							}
							guideCol := design.Alpha(accentCol, 0.72)
							if isActiveDrag {
								guideCol = accentCol
							}
							resHandle.Draw(func(pt *ui.Painter, r ui.Rect) {
								if !resHovered && !isActiveDrag {
									return
								}
								pt.Fill(ui.Rect{
									X: r.X + lineOffX,
									Y: r.Y + 1,
									W: 2,
									H: max(0, r.H-2),
								}, guideCol, 1)
							})
							resHandle.HandleInput(func(ev ui.InputEvent) bool {
								switch ev.Kind {
								case ui.InputPointerDown:
									if ev.Button != 0 {
										return false
									}
									if ev.Clicks >= 2 {
										e.tableResize = tableColResizeState{}
										e.mutateStructural(props, func() bool {
											return ClearTableColumnWidths(blk)
										})
										return true
									}
									e.closeTableMenu()
									e.flushPendingEditsToHistory(false)
									startW := slices.Clone(colWidths)
									e.tableResize = tableColResizeState{
										active:      true,
										tableID:     blk.ID,
										colIdx:      colI,
										startX:      handleLeft - scrollSt.X + ev.X,
										startWidths: startW,
										liveWidths:  slices.Clone(startW),
										beforeDoc:   e.snapshotBeforeArbitraryMutation(),
									}
									e.invalidate()
									return true
								case ui.InputPointerMove:
									if !e.tableResize.active || e.tableResize.tableID != blk.ID || e.tableResize.colIdx != colI {
										return false
									}
									if colI >= len(e.tableResize.startWidths) {
										return true
									}
									curX := handleLeft - scrollSt.X + ev.X
									dx := curX - e.tableResize.startX
									nextW := clampFloat32(e.tableResize.startWidths[colI]+dx, tableMinColWidth, tableMaxColWidth)
									if math.Abs(float64(nextW-e.tableResize.liveWidths[colI])) >= 0.25 {
										e.tableResize.liveWidths[colI] = nextW
										e.tableResize.mutated = true
										e.invalidate()
									}
									return true
								case ui.InputPointerUp:
									if !e.tableResize.active || e.tableResize.tableID != blk.ID || e.tableResize.colIdx != colI {
										return false
									}
									drag := e.tableResize
									e.tableResize = tableColResizeState{}
									if !ev.Canceled && drag.mutated && len(drag.liveWidths) == tableColumnCount(blk) {
										intW := make([]int, len(drag.liveWidths))
										for i, w := range drag.liveWidths {
											intW[i] = clampInt(int(math.Round(float64(w))), int(tableMinColWidth), int(tableMaxColWidth))
										}
										if e.flushPendingEditsToHistory(false) {
											drag.beforeDoc = e.snapshotBeforeArbitraryMutation()
										}
										if SetTableColumnWidths(blk, intW) {
											if drag.beforeDoc != nil {
												e.history.PushOwned(drag.beforeDoc, e.focusedBlockID, 0, 0, "", e.now())
												e.history.BreakCoalescing()
											}
											e.emitChange(props)
										}
									}
									e.invalidate()
									return true
								}
								return false
							})
						}
					}
				})
			})

			// Right-edge full-height "+" strip to append a column (zero layout shift on hover).
			if showTableChrome {
				rightSlot := ui.Column(c).Width(tableRightStripW).Shrink(0).AlignSelf(ui.Stretch)
				if showControls {
					rightSlot.Children(func() {
						addColBtn := ui.ButtonBase(c.Key("tbl-edge-add-col-" + blk.ID)).
							Width(tableRightStripW).
							Grow(1).
							AlignSelf(ui.Stretch).
							Radius(5).
							Center().
							FocusRing(false).
							KeepFocus().
							Cursor(ui.CursorPointer).
							Label("Add column").
							Tooltip("Add column").
							Transition(ctrlFade)
						btnHov := addColBtn.Hovered()
						restBg := tableEdgeStripBg(false)
						hovBg := tableEdgeStripBg(true)
						iconCol := design.ColorMutedForeground()
						if btnHov {
							addColBtn.Background(hovBg).Border(1, design.ColorBorder())
							iconCol = design.ColorForeground()
						} else {
							addColBtn.Background(restBg).Border(1, design.Alpha(design.ColorForeground(), 0.05))
						}
						addColBtn.OnClick(func() {
							e.closeTableMenu()
							if e.mutateStructural(props, func() bool {
								AddTableColumn(blk)
								return true
							}) {
								e.pendingTableScrollID = blk.ID
								e.pendingTableScrollCol = max(0, tableColumnCount(blk)-1)
							}
						})
						addColBtn.Children(func() {
							design.Icon(c, "plus", 11, iconCol)
						})
					})
				}
			}
		})

		// 3. Bottom-edge full-width "+" strip to append a row (aligned strictly to grid viewport width).
		if showTableChrome {
			botRow := ui.Row(c).Width(viewportW).Padding(tableStripGap, 0, 0, 0).Shrink(0)
			botRow.Children(func() {
				botSlot := ui.Row(c).Width(viewportW).Height(tableBottomStripH).Shrink(0)
				if showControls {
					botSlot.Children(func() {
						addRowBtn := ui.ButtonBase(c.Key("tbl-edge-add-row-" + blk.ID)).
							Width(viewportW).
							Height(tableBottomStripH).
							Radius(5).
							Center().
							FocusRing(false).
							KeepFocus().
							Cursor(ui.CursorPointer).
							Label("Add row").
							Tooltip("Add row").
							Transition(ctrlFade)
						btnHov := addRowBtn.Hovered()
						iconCol := design.ColorMutedForeground()
						if btnHov {
							addRowBtn.Background(tableEdgeStripBg(true)).Border(1, design.ColorBorder())
							iconCol = design.ColorForeground()
						} else {
							addRowBtn.Background(tableEdgeStripBg(false)).Border(1, design.Alpha(design.ColorForeground(), 0.05))
						}
						addRowBtn.OnClick(func() {
							e.closeTableMenu()
							e.mutateStructural(props, func() bool {
								AddTableRow(blk)
								return true
							})
						})
						addRowBtn.Children(func() {
							design.Icon(c, "plus", 11, iconCol)
						})
					})
				}
			})
		}

		// 4. Update sticky hovered (row, col) and render floating per-row & per-column grip pills.
		if hoveredRow >= 0 {
			e.tableHoverID = blk.ID
			e.tableHoverRow = hoveredRow
			if hoveredCol >= 0 {
				e.tableHoverCol = hoveredCol
			}
		} else if !outerHovered && e.tableHoverID == blk.ID && !menuOpenThis && !resizingThis && !draggingThis {
			e.tableHoverID = ""
			e.tableHoverRow = -1
			e.tableHoverCol = -1
		}

		showHandles := showControls && !resizingThis && (!anyResizeHovered || draggingThis)
		if showHandles {
			activeRow, activeCol := e.resolveActiveTableHandleCell(blk, outerHovered, outerFocused, numRows, numCols)

			// 4a. Per-row grip handle pill (vertical 6-dot pill straddling left table border).
			//     Hidden while the column popover or column drag is active so visual focus stays on the active handle.
			rowMenuOpen := menuOpenThis && e.tableMenuKind == tableMenuRow && e.tableMenuRow == activeRow
			rowDragActive := draggingThis && e.tableDrag.kind == tableMenuRow && e.tableDrag.dragging
			colMenuActive := (menuOpenThis && e.tableMenuKind == tableMenuCol) || (draggingThis && e.tableDrag.kind == tableMenuCol && e.tableDrag.dragging)
			if !colMenuActive {
				rowTop := tableTopHandleStripH + float32(activeRow)*34 + (34-tableRowPillH)/2
				if activeRow >= 0 && activeRow < len(rowRects) && rowRects[activeRow].H > 0 && outerBounds.H > 0 {
					rowTop = (rowRects[activeRow].Y - outerBounds.Y) + (rowRects[activeRow].H-tableRowPillH)/2
				}
				rowTop = max(tableTopHandleStripH+2, rowTop)

				rowCursor := ui.CursorGrab
				if rowDragActive {
					rowCursor = ui.CursorGrabbing
				}
				rowPill := ui.ButtonBase(c.Key("tbl-row-handle-" + blk.ID)).
					Absolute().
					Left(-3).
					Top(rowTop).
					Width(tableRowPillW).
					Height(tableRowPillH).
					Radius(4).
					FocusRing(false).
					KeepFocus().
					Cursor(rowCursor).
					Label("Row options").
					Tooltip("Drag to move or click for row options").
					Transition(handleSlide)
				rowPillRect := rowPill.Bounds()
				rowPillHov := rowPill.Hovered()
				if rowPillHov || rowMenuOpen || rowDragActive {
					highlightRow = activeRow
				}
				styleTableGripPill(rowPill, rowPillHov, rowMenuOpen || rowDragActive, false)
				toggleRowMenu := func() {
					if e.tableMenuID == blk.ID && e.tableMenuKind == tableMenuRow && e.tableMenuRow == activeRow {
						e.closeTableMenu()
					} else {
						e.blockMenuID = ""
						e.calloutMenuID = ""
						e.codeLangMenuID = ""
						e.tableMenuID = blk.ID
						e.tableMenuKind = tableMenuRow
						e.tableMenuRow = activeRow
						e.tableMenuIdx = 0
						e.tableMenuCol = activeCol
						e.tableMenuAnchorRect = rowPillRect
					}
					e.invalidate()
				}
				rowPill.HandleInput(func(ev ui.InputEvent) bool {
					switch ev.Kind {
					case ui.InputPointerDown:
						if ev.Button != 0 {
							return false
						}
						winX := rowPillRect.X + ev.X
						winY := rowPillRect.Y + ev.Y
						e.tableDrag = tableAxisDragState{
							pressed:   true,
							dragging:  false,
							kind:      tableMenuRow,
							tableID:   blk.ID,
							fromIdx:   activeRow,
							targetGap: activeRow,
							startX:    winX,
							startY:    winY,
						}
						return true
					case ui.InputPointerMove:
						if !e.tableDrag.pressed || e.tableDrag.tableID != blk.ID || e.tableDrag.kind != tableMenuRow {
							return false
						}
						winX := rowPillRect.X + ev.X
						winY := rowPillRect.Y + ev.Y
						if !e.tableDrag.dragging {
							if numRows <= 1 || math.Hypot(float64(winX-e.tableDrag.startX), float64(winY-e.tableDrag.startY)) < float64(tableAxisDragThreshold) {
								return true
							}
							e.tableDrag.dragging = true
							e.closeTableMenu()
						}
						gap := numRows
						for rIdx := 0; rIdx < numRows; rIdx++ {
							var midY float32
							if rIdx < len(rowRects) && rowRects[rIdx].H > 0 {
								midY = rowRects[rIdx].Y + rowRects[rIdx].H/2
							} else {
								midY = gridBounds.Y + float32(rIdx)*34 + 17
							}
							if winY < midY {
								gap = rIdx
								break
							}
						}
						if gap != e.tableDrag.targetGap {
							e.tableDrag.targetGap = gap
						}
						e.invalidate()
						return true
					case ui.InputPointerUp:
						if !e.tableDrag.pressed || e.tableDrag.tableID != blk.ID || e.tableDrag.kind != tableMenuRow {
							return false
						}
						drag := e.tableDrag
						e.tableDrag = tableAxisDragState{}
						if ev.Canceled {
							e.invalidate()
							return true
						}
						if !drag.dragging {
							toggleRowMenu()
							return true
						}
						toIdx := drag.targetGap
						if toIdx > drag.fromIdx {
							toIdx--
						}
						toIdx = clampInt(toIdx, 0, numRows-1)
						if toIdx != drag.fromIdx {
							if e.mutateStructural(props, func() bool {
								return MoveTableRow(blk, drag.fromIdx, toIdx)
							}) {
								e.tableHoverID = blk.ID
								e.tableHoverRow = toIdx
								e.focusTableCell(blk, toIdx, activeCol, false)
							}
						}
						e.invalidate()
						return true
					}
					return false
				})
				if e.tableMenuID == blk.ID && e.tableMenuKind == tableMenuRow && e.tableMenuRow == activeRow && (rowPillRect.W > 0 || rowPillRect.H > 0) {
					anchorRect := rowPillRect
					if outerBounds.H > 0 {
						wantY := outerBounds.Y + rowTop
						if absFloat32(anchorRect.Y-wantY) > 1.0 {
							anchorRect.Y = wantY
						}
					}
					e.tableMenuAnchorRect = anchorRect
				}
			}

			// 4b. Per-column grip handle pill (horizontal 6-dot pill straddling top table border).
			//     Hidden while the row popover or row drag is active so visual focus stays on the active handle.
			colMenuOpen := menuOpenThis && e.tableMenuKind == tableMenuCol && e.tableMenuCol == activeCol
			colDragActive := draggingThis && e.tableDrag.kind == tableMenuCol && e.tableDrag.dragging
			rowMenuActive := (menuOpenThis && e.tableMenuKind == tableMenuRow) || (draggingThis && e.tableDrag.kind == tableMenuRow && e.tableDrag.dragging)
			colCenterX := 1 + colLefts[activeCol] + colWidths[activeCol]/2 - scrollSt.X
			if !rowMenuActive && colCenterX >= -4 && colCenterX <= viewportW+4 {
				colLeft := clampFloat32(colCenterX-tableColPillW/2, 2, max(2, viewportW-tableColPillW-2))
				colTop := tableTopHandleStripH - tableColPillH + 2 // sits neatly on top border, 5pt clear of row 0 text

				colCursor := ui.CursorGrab
				if colDragActive {
					colCursor = ui.CursorGrabbing
				}
				colPill := ui.ButtonBase(c.Key("tbl-col-handle-" + blk.ID)).
					Absolute().
					Left(colLeft).
					Top(colTop).
					Width(tableColPillW).
					Height(tableColPillH).
					Radius(4).
					FocusRing(false).
					KeepFocus().
					Cursor(colCursor).
					Label("Column options").
					Tooltip("Drag to move or click for column options").
					Transition(handleSlide)
				colPillRect := colPill.Bounds()
				colPillHov := colPill.Hovered()
				if colPillHov || colMenuOpen || colDragActive {
					highlightCol = activeCol
				}
				styleTableGripPill(colPill, colPillHov, colMenuOpen || colDragActive, true)
				toggleColMenu := func() {
					if e.tableMenuID == blk.ID && e.tableMenuKind == tableMenuCol && e.tableMenuCol == activeCol {
						e.closeTableMenu()
					} else {
						e.blockMenuID = ""
						e.calloutMenuID = ""
						e.codeLangMenuID = ""
						e.tableMenuID = blk.ID
						e.tableMenuKind = tableMenuCol
						e.tableMenuRow = activeRow
						e.tableMenuCol = activeCol
						e.tableMenuIdx = 0
						e.tableMenuAnchorRect = colPillRect
					}
					e.invalidate()
				}
				colPill.HandleInput(func(ev ui.InputEvent) bool {
					switch ev.Kind {
					case ui.InputPointerDown:
						if ev.Button != 0 {
							return false
						}
						winX := colPillRect.X + ev.X
						winY := colPillRect.Y + ev.Y
						e.tableDrag = tableAxisDragState{
							pressed:   true,
							dragging:  false,
							kind:      tableMenuCol,
							tableID:   blk.ID,
							fromIdx:   activeCol,
							targetGap: activeCol,
							startX:    winX,
							startY:    winY,
						}
						return true
					case ui.InputPointerMove:
						if !e.tableDrag.pressed || e.tableDrag.tableID != blk.ID || e.tableDrag.kind != tableMenuCol {
							return false
						}
						winX := colPillRect.X + ev.X
						winY := colPillRect.Y + ev.Y
						if !e.tableDrag.dragging {
							if numCols <= 1 || math.Hypot(float64(winX-e.tableDrag.startX), float64(winY-e.tableDrag.startY)) < float64(tableAxisDragThreshold) {
								return true
							}
							e.tableDrag.dragging = true
							e.closeTableMenu()
						}
						colOriginX := gridBounds.X + 1
						if gridBounds.W <= 0 {
							colOriginX = outerBounds.X + 1 - scrollSt.X
						}
						gap := numCols
						for cIdx := 0; cIdx < numCols; cIdx++ {
							midX := colOriginX + colLefts[cIdx] + colWidths[cIdx]/2
							if winX < midX {
								gap = cIdx
								break
							}
						}
						if gap != e.tableDrag.targetGap {
							e.tableDrag.targetGap = gap
						}
						e.invalidate()
						return true
					case ui.InputPointerUp:
						if !e.tableDrag.pressed || e.tableDrag.tableID != blk.ID || e.tableDrag.kind != tableMenuCol {
							return false
						}
						drag := e.tableDrag
						e.tableDrag = tableAxisDragState{}
						if ev.Canceled {
							e.invalidate()
							return true
						}
						if !drag.dragging {
							toggleColMenu()
							return true
						}
						toIdx := drag.targetGap
						if toIdx > drag.fromIdx {
							toIdx--
						}
						toIdx = clampInt(toIdx, 0, numCols-1)
						if toIdx != drag.fromIdx {
							if e.mutateStructural(props, func() bool {
								return MoveTableColumn(blk, drag.fromIdx, toIdx)
							}) {
								e.tableHoverID = blk.ID
								e.tableHoverCol = toIdx
								e.focusTableCell(blk, activeRow, toIdx, false)
							}
						}
						e.invalidate()
						return true
					}
					return false
				})
				if e.tableMenuID == blk.ID && e.tableMenuKind == tableMenuCol && e.tableMenuCol == activeCol && (colPillRect.W > 0 || colPillRect.H > 0) {
					e.tableMenuAnchorRect = colPillRect
				}
			}
		}
	})
}

func (e *BlockEditor) resolveActiveTableHandleCell(
	blk *BlockNode,
	outerHovered, outerFocused bool,
	numRows, numCols int,
) (int, int) {
	r, col := 0, 0
	switch {
	case e.tableDrag.pressed && e.tableDrag.tableID == blk.ID:
		if e.tableDrag.kind == tableMenuRow {
			r = e.tableDrag.fromIdx
			if e.tableHoverID == blk.ID && e.tableHoverCol >= 0 {
				col = e.tableHoverCol
			} else if e.focusedTableID == blk.ID {
				col = e.focusedTableCol
			}
		} else {
			col = e.tableDrag.fromIdx
			if e.tableHoverID == blk.ID && e.tableHoverRow >= 0 {
				r = e.tableHoverRow
			} else if e.focusedTableID == blk.ID {
				r = e.focusedTableRow
			}
		}
	case e.tableMenuID == blk.ID:
		r, col = e.tableMenuRow, e.tableMenuCol
	case outerHovered && e.tableHoverID == blk.ID && e.tableHoverRow >= 0:
		r = e.tableHoverRow
		if e.tableHoverCol >= 0 {
			col = e.tableHoverCol
		}
	case outerFocused && e.focusedTableID == blk.ID:
		r, col = e.focusedTableRow, e.focusedTableCol
	case e.focusedTableID == blk.ID:
		r, col = e.focusedTableRow, e.focusedTableCol
	}
	return clampInt(r, 0, max(0, numRows-1)), clampInt(col, 0, max(0, numCols-1))
}

func tableHeaderBg() ui.Color {
	if theme.Dark() {
		return design.Alpha(design.ColorForeground(), 0.055)
	}
	return theme.TableHeader()
}

func tableEdgeStripBg(hovered bool) ui.Color {
	if hovered {
		return design.ColorWashHover()
	}
	if theme.Dark() {
		return design.Alpha(design.ColorForeground(), 0.045)
	}
	return design.Alpha(design.ColorForeground(), 0.03)
}

func styleTableGripPill(el ui.Element, hovered, active, horizontal bool) {
	accent := design.ColorBrandAccent()
	var dotCol ui.Color
	switch {
	case active:
		el.Background(accent).Border(1, accent)
		dotCol = design.ColorBrandAccentForeground()
	case hovered:
		el.Background(design.ColorPopover()).Border(1, design.Alpha(accent, 0.7))
		dotCol = accent
	default:
		el.Background(design.ColorPopover()).Border(1, design.ColorBorder())
		dotCol = design.ColorMutedForeground()
	}
	design.ApplyShadows(el, design.ShadowXs())
	el.Draw(func(pt *ui.Painter, r ui.Rect) {
		const dot float32 = 1.6
		const gap float32 = 1.8
		cols, rows := 2, 3
		if horizontal {
			cols, rows = 3, 2
		}
		gridW := float32(cols)*dot + float32(cols-1)*gap
		gridH := float32(rows)*dot + float32(rows-1)*gap
		x0 := r.X + (r.W-gridW)/2
		y0 := r.Y + (r.H-gridH)/2
		for ri := 0; ri < rows; ri++ {
			for ci := 0; ci < cols; ci++ {
				pt.Fill(ui.Rect{
					X: x0 + float32(ci)*(dot+gap),
					Y: y0 + float32(ri)*(dot+gap),
					W: dot,
					H: dot,
				}, dotCol, dot/2)
			}
		}
	})
}

// --- Contextual Table Row / Column / Legacy Popover Overlay ---

func (e *BlockEditor) renderTablePopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.tableMenuID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.tableMenuID)
	if !ok || loc.Block.Type != "table" {
		e.closeTableMenu()
		return
	}
	blk := loc.Block
	numRows := len(blk.Children)
	numCols := tableColumnCount(blk)
	if numRows == 0 || numCols == 0 {
		e.closeTableMenu()
		return
	}

	hasHeaderRow := TableHasHeaderRow(blk)
	hasHeaderCol := TableHasHeaderColumn(blk)
	anchor := e.tableMenuAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 360, Y: 140, W: 24, H: 24}
	}

	switch e.tableMenuKind {
	case tableMenuRow:
		targetRow := clampInt(e.tableMenuRow, 0, numRows-1)
		targetCol := clampInt(e.tableMenuCol, 0, numCols-1)
		targetNoteID := e.noteID
		type rowMenuAct struct {
			id          string
			icon        string
			label       string
			isSwitch    bool
			switchOn    bool
			disabled    bool
			destructive bool
			sepBefore   bool
			run         func()
		}
		rowActions := []rowMenuAct{
			{
				id: "tbl-row-hdr", icon: "header-row", label: "Header row (first row)",
				isSwitch: true, switchOn: hasHeaderRow,
				run: func() {
					e.mutateStructural(props, func() bool {
						ToggleTableHeaderRow(blk)
						return true
					})
				},
			},
			{
				id: "tbl-row-ins-above", icon: "arrow-up", label: "Insert above", sepBefore: true,
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return InsertTableRowAt(blk, targetRow)
					})
					e.focusTableCell(blk, targetRow, targetCol, false)
				},
			},
			{
				id: "tbl-row-ins-below", icon: "arrow-down", label: "Insert below",
				run: func() {
					e.closeTableMenu()
					nextRow := targetRow + 1
					e.mutateStructural(props, func() bool {
						return InsertTableRowAt(blk, nextRow)
					})
					e.focusTableCell(blk, nextRow, targetCol, false)
				},
			},
			{
				id: "tbl-row-move-up", icon: "arrow-up", label: "Move row up", disabled: targetRow <= 0,
				run: func() {
					e.closeTableMenu()
					dst := targetRow - 1
					if e.mutateStructural(props, func() bool {
						return MoveTableRow(blk, targetRow, dst)
					}) {
						e.focusTableCell(blk, dst, targetCol, false)
					}
				},
			},
			{
				id: "tbl-row-move-down", icon: "arrow-down", label: "Move row down", disabled: targetRow >= numRows-1,
				run: func() {
					e.closeTableMenu()
					dst := targetRow + 1
					if e.mutateStructural(props, func() bool {
						return MoveTableRow(blk, targetRow, dst)
					}) {
						e.focusTableCell(blk, dst, targetCol, false)
					}
				},
			},
			{
				id: "tbl-row-dup", icon: "copy", label: "Duplicate row",
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return DuplicateTableRow(blk, targetRow)
					})
					e.focusTableCell(blk, targetRow+1, targetCol, false)
				},
			},
			{
				id: "tbl-row-clear", icon: "eraser", label: "Clear contents",
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return e.clearTableRowWithCleanup(blk, targetRow)
					})
					e.focusTableCell(blk, targetRow, targetCol, false)
				},
			},
		}
		if numRows > 1 {
			rowActions = append(rowActions, rowMenuAct{
				id: "tbl-row-del", icon: "trash-2", label: "Delete row", destructive: true, sepBefore: true,
				run: func() {
					e.closeTableMenu()
					deleted := e.mutateStructural(props, func() bool {
						return e.deleteTableRowWithCleanup(blk, targetRow)
					})
					survivingRow := min(targetRow, max(0, len(blk.Children)-1))
					e.focusTableCell(blk, survivingRow, targetCol, true)
					if deleted {
						e.notifyDeleteUndo(props, "Row deleted", "Table row", func() {
							if e.noteID == targetNoteID {
								e.Undo()
							}
						})
					}
				},
			})
		} else {
			rowActions = append(rowActions, rowMenuAct{
				id: "tbl-row-del-table", icon: "trash-2", label: "Delete table", destructive: true, sepBefore: true,
				run: func() {
					e.deleteWholeTable(blk, props)
				},
			})
		}
		rowDisabled := make([]bool, len(rowActions))
		for i, a := range rowActions {
			rowDisabled[i] = a.disabled
		}
		e.tableMenuIdx = clampEnabledMenuIndex(e.tableMenuIdx, rowDisabled)
		ui.Overlay(c, func() {
			const menuW float32 = 244
			left, top, fitH, _ := e.placePopover(c, anchor, design.AlignStart, menuW, 344, 420)
			pop := design.NewPopover("table-row-popover").
				Menu().
				Width(menuW).
				Fit(fitH).
				OnClickOutside(func() {
					e.closeTableMenu()
				}).
				Render(c, func(c *ui.Context) {
					e.bindEditorMenuNav(c, design.MenuNav{
						Count:      len(rowActions),
						Index:      e.tableMenuIdx,
						KeepFocus:  true,
						ScrollAnim: true,
						OnIndex: func(next int) {
							delta := 1
							if (e.tableMenuIdx == 0 && next == len(rowActions)-1) || (next < e.tableMenuIdx && !(e.tableMenuIdx == len(rowActions)-1 && next == 0)) {
								delta = -1
							}
							e.tableMenuIdx = stepMenuNavIndex(e.tableMenuIdx, delta, rowDisabled)
							e.invalidate()
						},
						OnSelect: func(idx int) {
							if idx >= 0 && idx < len(rowActions) && !rowActions[idx].disabled {
								rowActions[idx].run()
							}
						},
						OnClose: func() {
							e.closeTableMenu()
							e.invalidate()
						},
					})
					for i, act := range rowActions {
						idx := i
						item := act
						if item.sepBefore {
							design.MenuSeparator(c)
						}
						mb := design.NewMenuItem(item.id).
							Icon(item.icon).
							Label(item.label).
							Disabled(item.disabled).
							Destructive(item.destructive).
							Selected(idx == e.tableMenuIdx).
							KeepFocus().
							OnClick(item.run)
						if item.isSwitch {
							mb.Switch(item.switchOn)
						}
						el := mb.Render(c)
						if idx == e.tableMenuIdx && e.menuNavScrollPending {
							design.ScrollMenuRowIntoView(c, el, true)
							e.menuNavScrollPending = false
						}
						if el.Hovered() && !item.disabled && e.tableMenuIdx != idx {
							e.tableMenuIdx = idx
						}
					}
				})
			pop.Absolute().Left(left).Top(top).KeepFocus()
			e.trackOverlay(pop)
		})

	case tableMenuCol:
		targetRow := clampInt(e.tableMenuRow, 0, numRows-1)
		targetCol := clampInt(e.tableMenuCol, 0, numCols-1)
		targetNoteID := e.noteID
		hasCustomW := TableHasCustomColumnWidths(blk)
		colAlign := TableColumnAlign(blk, targetCol)
		canSort := (numRows > 2) || (numRows > 1 && !hasHeaderRow)
		type colMenuAct struct {
			id          string
			icon        string
			label       string
			isSwitch    bool
			switchOn    bool
			checked     bool
			disabled    bool
			destructive bool
			sepBefore   bool
			run         func()
		}
		colActions := []colMenuAct{
			{
				id: "tbl-col-hdr", icon: "header-col", label: "Header column (first column)",
				isSwitch: true, switchOn: hasHeaderCol,
				disabled: numRows <= 1 && hasHeaderRow && numCols > 1,
				run: func() {
					e.mutateStructural(props, func() bool {
						return toggleTableHeaderColumnChanged(blk)
					})
				},
			},
			{
				id: "tbl-col-sort-asc", icon: "arrow-up", label: "Sort ascending",
				disabled: !canSort, sepBefore: true,
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return SortTableByColumn(blk, targetCol, true)
					})
				},
			},
			{
				id: "tbl-col-sort-desc", icon: "arrow-down", label: "Sort descending",
				disabled: !canSort,
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return SortTableByColumn(blk, targetCol, false)
					})
				},
			},
			{
				id: "tbl-col-align-left", icon: "align-left", label: "Align left",
				checked: colAlign == "left", sepBefore: true,
				run: func() {
					e.mutateStructural(props, func() bool {
						return SetTableColumnAlign(blk, targetCol, "left")
					})
				},
			},
			{
				id: "tbl-col-align-center", icon: "align-center", label: "Align center",
				checked: colAlign == "center",
				run: func() {
					e.mutateStructural(props, func() bool {
						return SetTableColumnAlign(blk, targetCol, "center")
					})
				},
			},
			{
				id: "tbl-col-align-right", icon: "align-right", label: "Align right",
				checked: colAlign == "right",
				run: func() {
					e.mutateStructural(props, func() bool {
						return SetTableColumnAlign(blk, targetCol, "right")
					})
				},
			},
			{
				id: "tbl-col-ins-left", icon: "arrow-left", label: "Insert left", sepBefore: true,
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return InsertTableColumnAt(blk, targetCol)
					})
					e.focusTableCell(blk, targetRow, targetCol, false)
				},
			},
			{
				id: "tbl-col-ins-right", icon: "arrow-right", label: "Insert right",
				run: func() {
					e.closeTableMenu()
					nextCol := targetCol + 1
					e.mutateStructural(props, func() bool {
						return InsertTableColumnAt(blk, nextCol)
					})
					e.focusTableCell(blk, targetRow, nextCol, false)
				},
			},
			{
				id: "tbl-col-move-left", icon: "arrow-left", label: "Move column left", disabled: targetCol <= 0,
				run: func() {
					e.closeTableMenu()
					dst := targetCol - 1
					if e.mutateStructural(props, func() bool {
						return MoveTableColumn(blk, targetCol, dst)
					}) {
						e.focusTableCell(blk, targetRow, dst, false)
					}
				},
			},
			{
				id: "tbl-col-move-right", icon: "arrow-right", label: "Move column right", disabled: targetCol >= numCols-1,
				run: func() {
					e.closeTableMenu()
					dst := targetCol + 1
					if e.mutateStructural(props, func() bool {
						return MoveTableColumn(blk, targetCol, dst)
					}) {
						e.focusTableCell(blk, targetRow, dst, false)
					}
				},
			},
			{
				id: "tbl-col-dup", icon: "copy", label: "Duplicate column",
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return DuplicateTableColumn(blk, targetCol)
					})
					e.focusTableCell(blk, targetRow, targetCol+1, false)
				},
			},
			{
				id: "tbl-col-clear", icon: "eraser", label: "Clear contents",
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return e.clearTableColumnWithCleanup(blk, targetCol)
					})
					e.focusTableCell(blk, targetRow, targetCol, false)
				},
			},
		}
		if hasCustomW {
			colActions = append(colActions, colMenuAct{
				id: "tbl-col-reset-w", icon: "distribute-cols", label: "Equalize widths",
				run: func() {
					e.closeTableMenu()
					e.mutateStructural(props, func() bool {
						return ClearTableColumnWidths(blk)
					})
				},
			})
		}
		if numCols > 1 {
			colActions = append(colActions, colMenuAct{
				id: "tbl-col-del", icon: "trash-2", label: "Delete column", destructive: true, sepBefore: true,
				run: func() {
					e.closeTableMenu()
					deleted := e.mutateStructural(props, func() bool {
						return e.deleteTableColumnWithCleanup(blk, targetCol)
					})
					remCols := tableColumnCount(blk)
					survivingCol := min(targetCol, max(0, remCols-1))
					e.focusTableCell(blk, targetRow, survivingCol, true)
					if deleted {
						e.notifyDeleteUndo(props, "Column deleted", "Table column", func() {
							if e.noteID == targetNoteID {
								e.Undo()
							}
						})
					}
				},
			})
		} else {
			colActions = append(colActions, colMenuAct{
				id: "tbl-col-del-table", icon: "trash-2", label: "Delete table", destructive: true, sepBefore: true,
				run: func() {
					e.deleteWholeTable(blk, props)
				},
			})
		}
		colDisabled := make([]bool, len(colActions))
		for i, a := range colActions {
			colDisabled[i] = a.disabled
		}
		e.tableMenuIdx = clampEnabledMenuIndex(e.tableMenuIdx, colDisabled)
		ui.Overlay(c, func() {
			const menuW float32 = 256
			estH := float32(len(colActions))*design.MenuRowH + 40
			left, top, fitH, _ := e.placePopover(c, anchor, design.AlignStart, menuW, estH, 480)
			pop := design.NewPopover("table-col-popover").
				Menu().
				Width(menuW).
				Fit(fitH).
				OnClickOutside(func() {
					e.closeTableMenu()
				}).
				Render(c, func(c *ui.Context) {
					e.bindEditorMenuNav(c, design.MenuNav{
						Count:      len(colActions),
						Index:      e.tableMenuIdx,
						KeepFocus:  true,
						ScrollAnim: true,
						OnIndex: func(next int) {
							delta := 1
							if (e.tableMenuIdx == 0 && next == len(colActions)-1) || (next < e.tableMenuIdx && !(e.tableMenuIdx == len(colActions)-1 && next == 0)) {
								delta = -1
							}
							e.tableMenuIdx = stepMenuNavIndex(e.tableMenuIdx, delta, colDisabled)
							e.invalidate()
						},
						OnSelect: func(idx int) {
							if idx >= 0 && idx < len(colActions) && !colActions[idx].disabled {
								colActions[idx].run()
							}
						},
						OnClose: func() {
							e.closeTableMenu()
							e.invalidate()
						},
					})
					for i, act := range colActions {
						idx := i
						item := act
						if item.sepBefore {
							design.MenuSeparator(c)
						}
						mb := design.NewMenuItem(item.id).
							Icon(item.icon).
							Label(item.label).
							Checked(item.checked).
							Disabled(item.disabled).
							Destructive(item.destructive).
							Selected(idx == e.tableMenuIdx).
							KeepFocus().
							OnClick(item.run)
						if item.isSwitch {
							mb.Switch(item.switchOn)
						}
						el := mb.Render(c)
						if idx == e.tableMenuIdx && e.menuNavScrollPending {
							design.ScrollMenuRowIntoView(c, el, true)
							e.menuNavScrollPending = false
						}
						if el.Hovered() && !item.disabled && e.tableMenuIdx != idx {
							e.tableMenuIdx = idx
						}
					}
				})
			pop.Absolute().Left(left).Top(top).KeepFocus()
			e.trackOverlay(pop)
		})

	default:
		// Full table-actions popover (retained for backward compatibility with direct tableMenuID opening).
		activeRow := max(0, numRows-1)
		activeCol := max(0, numCols-1)
		if e.focusedBlockID != "" {
			if fLoc, okF := e.doc.FindBlock(e.focusedBlockID); okF {
				if fTbl, rI, cI, inT := EnclosingTableCell(fLoc); inT && fTbl.ID == blk.ID {
					activeRow, activeCol = rI, cI
				} else if e.focusedTableID == blk.ID {
					activeRow, activeCol = e.focusedTableRow, e.focusedTableCol
				}
			} else if e.focusedTableID == blk.ID {
				activeRow, activeCol = e.focusedTableRow, e.focusedTableCol
			}
		} else if e.focusedTableID == blk.ID {
			activeRow, activeCol = e.focusedTableRow, e.focusedTableCol
		}
		activeRow = clampInt(activeRow, 0, numRows-1)
		activeCol = clampInt(activeCol, 0, max(0, len(blk.Children[activeRow].Children)-1))

		ui.Overlay(c, func() {
			const menuW float32 = 256
			left, top, fitH, _ := e.placePopover(c, anchor, design.AlignEnd, menuW, 348, 420)
			pop := design.NewPopover("table-actions-popover").
				Menu().
				Width(menuW).
				Fit(fitH).
				OnClickOutside(func() {
					e.closeTableMenu()
				}).
				Render(c, func(c *ui.Context) {
					design.NewMenuItem("tbl-hdr-toggle").
						Icon("header-row").
						Label("Header row (first row)").
						Switch(hasHeaderRow).
						KeepFocus().
						OnClick(func() {
							e.mutateStructural(props, func() bool {
								ToggleTableHeaderRow(blk)
								return true
							})
						}).
						Render(c)

					design.NewMenuItem("tbl-hdr-col-toggle").
						Icon("header-col").
						Label("Header column (first column)").
						Switch(hasHeaderCol).
						Disabled(numRows <= 1 && hasHeaderRow && numCols > 1).
						KeepFocus().
						OnClick(func() {
							e.mutateStructural(props, func() bool {
								return toggleTableHeaderColumnChanged(blk)
							})
						}).
						Render(c)

					design.MenuSeparator(c)

					design.NewMenuItem("tbl-ins-row-above").
						Icon("arrow-up").
						Label("Insert row above").
						KeepFocus().
						OnClick(func() {
							e.closeTableMenu()
							e.mutateStructural(props, func() bool {
								return InsertTableRowAt(blk, activeRow)
							})
							e.focusTableCell(blk, activeRow, activeCol, false)
						}).
						Render(c)

					design.NewMenuItem("tbl-ins-row-below").
						Icon("arrow-down").
						Label("Insert row below").
						KeepFocus().
						OnClick(func() {
							e.closeTableMenu()
							targetRow := activeRow + 1
							e.mutateStructural(props, func() bool {
								return InsertTableRowAt(blk, targetRow)
							})
							e.focusTableCell(blk, targetRow, activeCol, false)
						}).
						Render(c)

					design.NewMenuItem("tbl-ins-col-left").
						Icon("arrow-left").
						Label("Insert column left").
						KeepFocus().
						OnClick(func() {
							e.closeTableMenu()
							e.mutateStructural(props, func() bool {
								return InsertTableColumnAt(blk, activeCol)
							})
							e.focusTableCell(blk, activeRow, activeCol, false)
						}).
						Render(c)

					design.NewMenuItem("tbl-ins-col-right").
						Icon("arrow-right").
						Label("Insert column right").
						KeepFocus().
						OnClick(func() {
							e.closeTableMenu()
							targetCol := activeCol + 1
							e.mutateStructural(props, func() bool {
								return InsertTableColumnAt(blk, targetCol)
							})
							e.focusTableCell(blk, activeRow, targetCol, false)
						}).
						Render(c)

					design.MenuSeparator(c)

					design.NewMenuItem("tbl-m-del-row").
						Icon("trash-2").
						Label("Delete row").
						Disabled(numRows <= 1).
						Destructive(true).
						KeepFocus().
						OnClick(func() {
							targetNoteID := e.noteID
							e.closeTableMenu()
							deleted := e.mutateStructural(props, func() bool {
								return e.deleteTableRowWithCleanup(blk, activeRow)
							})
							survivingRow := min(activeRow, max(0, len(blk.Children)-1))
							e.focusTableCell(blk, survivingRow, activeCol, true)
							if deleted {
								e.notifyDeleteUndo(props, "Row deleted", "Table row", func() {
									if e.noteID == targetNoteID {
										e.Undo()
									}
								})
							}
						}).
						Render(c)

					design.NewMenuItem("tbl-m-del-col").
						Icon("trash-2").
						Label("Delete column").
						Disabled(numCols <= 1).
						Destructive(true).
						KeepFocus().
						OnClick(func() {
							targetNoteID := e.noteID
							e.closeTableMenu()
							deleted := e.mutateStructural(props, func() bool {
								return e.deleteTableColumnWithCleanup(blk, activeCol)
							})
							remCols := tableColumnCount(blk)
							survivingCol := min(activeCol, max(0, remCols-1))
							e.focusTableCell(blk, activeRow, survivingCol, true)
							if deleted {
								e.notifyDeleteUndo(props, "Column deleted", "Table column", func() {
									if e.noteID == targetNoteID {
										e.Undo()
									}
								})
							}
						}).
						Render(c)

					design.NewMenuItem("tbl-m-del-table").
						Icon("trash-2").
						Label("Delete table").
						Destructive(true).
						KeepFocus().
						OnClick(func() {
							e.deleteWholeTable(blk, props)
						}).
						Render(c)
				})
			pop.Absolute().Left(left).Top(top).KeepFocus()
			e.trackOverlay(pop)
		})
	}
}

func (e *BlockEditor) estimateTableRowHeight(rowNode *BlockNode) float32 {
	if rowNode == nil {
		return 36
	}
	if h, ok := e.tableRowHeights[rowNode.ID]; ok && h > 0 {
		return h
	}
	return 36
}

func (e *BlockEditor) tablePinnedRowIndices(tbl *BlockNode, highlightRow int, menuOpenThis bool) map[int]bool {
	if e.tablePinnedRows == nil {
		e.tablePinnedRows = make(map[int]bool, 8)
	} else {
		clear(e.tablePinnedRows)
	}
	pinned := e.tablePinnedRows
	if tbl == nil {
		return pinned
	}
	n := len(tbl.Children)
	if highlightRow >= 0 && highlightRow < n {
		pinned[highlightRow] = true
	}
	if menuOpenThis && e.tableMenuRow >= 0 && e.tableMenuRow < n {
		pinned[e.tableMenuRow] = true
	}
	if e.focusedTableID == tbl.ID && e.focusedTableRow >= 0 && e.focusedTableRow < n {
		pinned[e.focusedTableRow] = true
	}
	if e.tableHoverID == tbl.ID && e.tableHoverRow >= 0 && e.tableHoverRow < n {
		pinned[e.tableHoverRow] = true
	}
	pinBlock := func(id string) {
		if id == "" || e.doc == nil {
			return
		}
		loc, ok := e.doc.FindBlock(id)
		if !ok || loc == nil {
			return
		}
		if fTbl, rIdx, _, inT := EnclosingTableCell(loc); inT && fTbl == tbl && rIdx >= 0 && rIdx < n {
			pinned[rIdx] = true
			return
		}
		if loc.Parent == tbl && loc.Index >= 0 && loc.Index < n {
			pinned[loc.Index] = true
		}
	}
	pinBlock(e.focusedBlockID)
	pinBlock(e.requestFocusBlockID)
	pinBlock(e.selectedBlockID)
	pinBlock(e.requestSelectFocusID)
	pinBlock(e.scrollTargetBlockID)
	pinBlock(e.scrollTargetSettleID)
	pinBlock(e.scrollNearestBlockID)
	pinBlock(e.pulseBlockID)
	pinBlock(e.blockMenuID)
	pinBlock(e.mathEditBlockID)
	pinBlock(e.inlineMathEditBlockID)
	if e.slashMenu.open {
		pinBlock(e.slashMenu.blockID)
	}
	if e.linkMenu.open {
		pinBlock(e.linkMenu.blockID)
	}
	if e.collectionPicker.open {
		pinBlock(e.collectionPicker.blockID)
	}
	e.pinActiveCommentAnchors(pinBlock)
	return pinned
}

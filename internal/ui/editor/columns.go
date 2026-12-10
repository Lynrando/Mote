package editor

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

const (
	minColumns                   = 2
	maxColumns                   = 4
	minColumnWidthPct            = 15.0
	columnDividerWidth   float32 = 12
	columnInnerGutterW   float32 = 42 // 38pt handle slot (20 '+' + 18 '⋮⋮') + 4pt gap
	columnInnerSlotW     float32 = 38
	topLevelColDropEdgeW float32 = 28
	nestedColDropEdgeW   float32 = 24
)

type blockDropSide uint8

const (
	dropNone blockDropSide = iota
	dropBefore
	dropAfter
	dropColumnLeft
	dropColumnRight
)

// NewColumnList creates a columnList block with n equal-width columns (clamped to 2..4),
// each containing an initial empty paragraph.
func NewColumnList(n int) *BlockNode {
	n = clampInt(n, minColumns, maxColumns)
	cols := make([]*BlockNode, n)
	equal := roundPct(100.0 / float64(n))
	sum := 0.0
	for i := 0; i < n; i++ {
		w := equal
		if i == n-1 {
			w = roundPct(100.0 - sum)
		}
		sum += w
		cols[i] = &BlockNode{
			ID:       nextBlockID(),
			Type:     "column",
			Attrs:    map[string]any{"width": w},
			Children: []*BlockNode{NewParagraphBlock("")},
		}
	}
	return &BlockNode{
		ID:       nextBlockID(),
		Type:     "columnList",
		Attrs:    map[string]any{"columns": n},
		Children: cols,
	}
}

// ColumnWidths computes normalized percentage widths (summing to 100%, each >= minColumnWidthPct)
// for every column inside a columnList block.
func ColumnWidths(cl *BlockNode) []float64 {
	if cl == nil || len(cl.Children) == 0 {
		return nil
	}
	n := len(cl.Children)
	widths := make([]float64, n)
	knownSum := 0.0
	unsetCount := 0
	for i, col := range cl.Children {
		if wp := col.AttrFloatPtr("width"); wp != nil && *wp > 0 {
			widths[i] = *wp
			knownSum += *wp
		} else {
			unsetCount++
		}
	}
	if unsetCount > 0 {
		rem := max(0.0, 100.0-knownSum)
		fill := 100.0 / float64(n)
		if rem > float64(unsetCount)*minColumnWidthPct {
			fill = rem / float64(unsetCount)
		}
		for i := range widths {
			if widths[i] <= 0 {
				widths[i] = fill
			}
		}
	}
	total := 0.0
	for _, w := range widths {
		total += w
	}
	if total <= 0 {
		eq := 100.0 / float64(n)
		for i := range widths {
			widths[i] = eq
		}
		return widths
	}
	for i := range widths {
		widths[i] = widths[i] / total * 100.0
	}
	deficit := 0.0
	surplus := 0.0
	for i := range widths {
		if widths[i] < minColumnWidthPct {
			deficit += minColumnWidthPct - widths[i]
			widths[i] = minColumnWidthPct
		} else {
			surplus += widths[i] - minColumnWidthPct
		}
	}
	if deficit > 0 && surplus > 0 {
		for i := range widths {
			if widths[i] > minColumnWidthPct {
				take := (widths[i] - minColumnWidthPct) / surplus * deficit
				widths[i] -= take
			}
		}
	}
	return widths
}

// EqualizeColumnWidths sets every column in cl to an equal percentage width summing to 100%.
func EqualizeColumnWidths(cl *BlockNode) bool {
	if cl == nil || len(cl.Children) == 0 {
		return false
	}
	n := len(cl.Children)
	eq := roundPct(100.0 / float64(n))
	sum := 0.0
	for i, col := range cl.Children {
		w := eq
		if i == n-1 {
			w = roundPct(100.0 - sum)
		}
		sum += w
		col.SetAttr("width", w)
	}
	cl.SetAttr("columns", n)
	return true
}

// InsertColumnAt inserts a new column with an initial empty paragraph at insertIdx (0..len),
// up to maxColumns (4), rebalancing widths >= 15%.
func InsertColumnAt(cl *BlockNode, insertIdx int) (*BlockNode, bool) {
	return InsertColumnWithBlocksAt(cl, insertIdx, []*BlockNode{NewParagraphBlock("")})
}

// InsertColumnWithBlocksAt inserts a new column populated with blocks at insertIdx (0..len),
// up to maxColumns (4), rebalancing widths >= 15%.
func InsertColumnWithBlocksAt(cl *BlockNode, insertIdx int, blocks []*BlockNode) (*BlockNode, bool) {
	if cl == nil || cl.Type != "columnList" || len(cl.Children) >= maxColumns {
		return nil, false
	}
	if len(blocks) == 0 {
		blocks = []*BlockNode{NewParagraphBlock("")}
	}
	insertIdx = clampInt(insertIdx, 0, len(cl.Children))
	oldWidths := ColumnWidths(cl)
	newCount := len(cl.Children) + 1
	newColWidth := roundPct(100.0 / float64(newCount))
	scale := (100.0 - newColWidth) / 100.0

	sum := 0.0
	for i, col := range cl.Children {
		w := roundPct(max(minColumnWidthPct, oldWidths[i]*scale))
		col.SetAttr("width", w)
		sum += w
	}
	rem := roundPct(max(minColumnWidthPct, 100.0-sum))
	newCol := &BlockNode{
		ID:       nextBlockID(),
		Type:     "column",
		Attrs:    map[string]any{"width": rem},
		Children: blocks,
	}
	cl.Children = slices.Insert(cl.Children, insertIdx, newCol)
	cl.SetAttr("columns", len(cl.Children))
	persistColumnWidths(cl, ColumnWidths(cl))
	return newCol, true
}

// AddColumn appends a new column to cl (up to maxColumns = 4), rebalancing widths >= 15%.
func AddColumn(cl *BlockNode) bool {
	if cl == nil {
		return false
	}
	_, ok := InsertColumnAt(cl, len(cl.Children))
	return ok
}

// EnclosingColumn walks loc's ancestor chain to find the nearest enclosing column
// and its parent columnList + column index.
func EnclosingColumn(loc *BlockLocation) (cl *BlockNode, col *BlockNode, colIdx int, ok bool) {
	if loc == nil {
		return nil, nil, -1, false
	}
	for i := len(loc.Ancestors) - 1; i >= 1; i-- {
		if loc.Ancestors[i].Type == "column" && loc.Ancestors[i-1].Type == "columnList" {
			col = loc.Ancestors[i]
			cl = loc.Ancestors[i-1]
			colIdx = slices.Index(cl.Children, col)
			if colIdx >= 0 {
				return cl, col, colIdx, true
			}
		}
	}
	return nil, nil, -1, false
}

// ResizeColumnDivider adjusts the width between column dividerIdx and dividerIdx+1 by deltaPct,
// clamping both neighbors to >= minColumnWidthPct (15%) and persisting exact widths.
func ResizeColumnDivider(cl *BlockNode, dividerIdx int, deltaPct float64) bool {
	if cl == nil || dividerIdx < 0 || dividerIdx+1 >= len(cl.Children) {
		return false
	}
	widths := ColumnWidths(cl)
	left := widths[dividerIdx]
	right := widths[dividerIdx+1]
	pair := left + right

	nextLeft := clampFloat64(left+deltaPct, minColumnWidthPct, max(minColumnWidthPct, pair-minColumnWidthPct))
	nextRight := pair - nextLeft
	if math.Abs(nextLeft-left) < 0.05 {
		return false
	}
	widths[dividerIdx] = roundPct(nextLeft)
	widths[dividerIdx+1] = roundPct(nextRight)
	persistColumnWidths(cl, widths)
	return true
}

// SplitColumnsToSingleColumn flattens all child blocks from every column of colListID
// back into the parent block list in reading order, preserving 100% of child content.
func SplitColumnsToSingleColumn(doc *DocumentAST, colListID string) bool {
	if doc == nil {
		return false
	}
	loc, ok := doc.FindBlock(colListID)
	if !ok || loc.Block.Type != "columnList" {
		return false
	}
	var flattened []*BlockNode
	for _, col := range loc.Block.Children {
		for _, ch := range col.Children {
			if ch != nil {
				flattened = append(flattened, ch)
			}
		}
	}
	var nonEmpty []*BlockNode
	for _, b := range flattened {
		if b.Type == "paragraph" && len(b.Inlines) == 0 && len(b.Children) == 0 {
			continue
		}
		nonEmpty = append(nonEmpty, b)
	}
	if len(nonEmpty) > 0 {
		flattened = nonEmpty
	} else if len(flattened) == 0 {
		flattened = []*BlockNode{NewParagraphBlock("")}
	} else {
		flattened = flattened[:1]
	}
	return doc.ReplaceBlock(colListID, flattened...)
}

// RemoveColumn removes column colIdx from colListID, moving its non-empty children into
// the adjacent column so no user data is lost.
func RemoveColumn(doc *DocumentAST, colListID string, colIdx int) bool {
	if doc == nil {
		return false
	}
	loc, ok := doc.FindBlock(colListID)
	if !ok || loc.Block.Type != "columnList" {
		return false
	}
	cl := loc.Block
	if colIdx < 0 || colIdx >= len(cl.Children) {
		return false
	}
	if len(cl.Children) <= minColumns {
		return SplitColumnsToSingleColumn(doc, colListID)
	}
	removed := cl.Children[colIdx]
	targetIdx := colIdx - 1
	if targetIdx < 0 {
		targetIdx = 1
	}
	target := cl.Children[targetIdx]
	var moved []*BlockNode
	for _, ch := range removed.Children {
		if ch != nil && !(ch.Type == "paragraph" && len(ch.Inlines) == 0) {
			moved = append(moved, ch)
		}
	}
	if len(moved) > 0 {
		if colIdx == 0 {
			if isColumnVisuallyEmpty(target) {
				target.Children = moved
			} else {
				target.Children = append(moved, target.Children...)
			}
		} else {
			if isColumnVisuallyEmpty(target) {
				target.Children = moved
			} else {
				target.Children = append(target.Children, moved...)
			}
		}
	}
	cl.Children = slices.Delete(cl.Children, colIdx, colIdx+1)
	cl.SetAttr("columns", len(cl.Children))
	// Proportionally re-normalize remaining column widths to 100% rather than flattening custom splits.
	persistColumnWidths(cl, ColumnWidths(cl))
	return true
}

// CleanupColumnAfterRemoval checks whether colID is now empty, removes it from its parent
// columnList, rebalances remaining column widths, and automatically unwraps columnList back into
// top-level blocks if <= 1 column remains.
func (d *DocumentAST) CleanupColumnAfterRemoval(colID string) (nextFocusID string) {
	defer d.InvalidateIndex()
	if d == nil || colID == "" {
		return ""
	}
	colLoc, ok := d.FindBlock(colID)
	if !ok || colLoc.Block.Type != "column" || len(colLoc.Block.Children) > 0 {
		return ""
	}
	if colLoc.Parent == nil || colLoc.Parent.Type != "columnList" {
		return ""
	}
	return d.deleteColumnNode(colLoc.Parent, colLoc.Index)
}

func (d *DocumentAST) deleteColumnNode(cl *BlockNode, removedIdx int) (nextFocusID string) {
	defer d.InvalidateIndex()
	if d == nil || cl == nil || removedIdx < 0 || removedIdx >= len(cl.Children) {
		return ""
	}
	clLoc, okCL := d.FindBlock(cl.ID)
	cl.Children = slices.Delete(cl.Children, removedIdx, removedIdx+1)

	if len(cl.Children) == 0 {
		p := NewParagraphBlock("")
		if okCL {
			d.ReplaceBlock(cl.ID, p)
		}
		return p.ID
	}

	if len(cl.Children) == 1 {
		remCol := cl.Children[0]
		var focusBlk *BlockNode
		if removedIdx > 0 {
			focusBlk = lastInlineBearingBlock(remCol)
		} else {
			focusBlk = firstInlineBearingBlock(remCol)
		}
		SplitColumnsToSingleColumn(d, cl.ID)
		if focusBlk != nil {
			if _, stillExists := d.FindBlock(focusBlk.ID); stillExists {
				return focusBlk.ID
			}
		}
		if okCL && clLoc.List != nil && len(*clLoc.List) > 0 {
			idx := clampInt(clLoc.Index, 0, len(*clLoc.List)-1)
			if fb := firstInlineBearingBlock((*clLoc.List)[idx]); fb != nil {
				return fb.ID
			}
			return (*clLoc.List)[idx].ID
		}
		return ""
	}

	// >= 2 columns remain: rebalance normalized widths cleanly to 100%.
	cl.SetAttr("columns", len(cl.Children))
	persistColumnWidths(cl, ColumnWidths(cl))

	adjIdx := removedIdx - 1
	atEnd := true
	if adjIdx < 0 {
		adjIdx = 0
		atEnd = false
	}
	adjCol := cl.Children[adjIdx]
	if atEnd {
		if fb := lastInlineBearingBlock(adjCol); fb != nil {
			return fb.ID
		}
	} else {
		if fb := firstInlineBearingBlock(adjCol); fb != nil {
			return fb.ID
		}
	}
	if len(adjCol.Children) > 0 {
		return adjCol.Children[0].ID
	}
	return ""
}

// MoveBlockToTarget moves or reflows srcID relative to dstID according to side:
// - dropColumnLeft / dropColumnRight on a top-level block wraps [src, dst] into a 2-column columnList.
// - dropColumnLeft / dropColumnRight on a block inside a column inserts a new sibling column (up to 4).
// - dropBefore / dropAfter moves src before/after dst (including across columns or out to top-level).
// Empty source columns are automatically removed and <= 1-column columnLists auto-unwrap.
func (d *DocumentAST) MoveBlockToTarget(srcID, dstID string, side blockDropSide) bool {
	defer d.InvalidateIndex()
	if d == nil || srcID == "" || dstID == "" || srcID == dstID || side == dropNone {
		return false
	}
	srcLoc, okS := d.FindBlock(srcID)
	dstLoc, okD := d.FindBlock(dstID)
	if !okS || !okD || srcLoc.List == nil || dstLoc.List == nil {
		return false
	}
	if (srcLoc.Block.Type == "toggleHeadingSummary" || srcLoc.Block.Type == "toggleBlockSummary") && srcLoc.Parent != nil {
		return d.MoveBlockToTarget(srcLoc.Parent.ID, dstID, side)
	}
	if srcLoc.Block.Type == "column" {
		return false
	}
	// Never move a block into its own descendant.
	for _, anc := range dstLoc.Ancestors {
		if anc.ID == srcID {
			return false
		}
	}

	oldParent := srcLoc.Parent
	oldColID := ""
	if oldParent != nil && oldParent.Type == "column" {
		oldColID = oldParent.ID
	}

	origSrc := srcLoc.Block
	origSrcIdx := srcLoc.Index
	if origSrcIdx < 0 || origSrcIdx >= len(*srcLoc.List) {
		return false
	}
	removeSrc := func() {
		*srcLoc.List = slices.Delete(*srcLoc.List, origSrcIdx, origSrcIdx+1)
		d.InvalidateIndex()
	}
	restoreSrc := func() {
		*srcLoc.List = slices.Insert(*srcLoc.List, origSrcIdx, origSrc)
		d.InvalidateIndex()
	}

	srcIsListItem := origSrc.Type == "listItem" || origSrc.Type == "taskItem"
	dstIsListItem := dstLoc.Block.Type == "listItem" || dstLoc.Block.Type == "taskItem"

	// 0a. Both source and target are list items: reorder within the same list or move across lists.
	if srcIsListItem && dstIsListItem {
		if side == dropColumnLeft {
			side = dropBefore
		} else if side == dropColumnRight {
			side = dropAfter
		}
		if srcLoc.List == dstLoc.List {
			if (side == dropBefore && srcLoc.Index == dstLoc.Index-1) ||
				(side == dropAfter && srcLoc.Index == dstLoc.Index+1) {
				return false
			}
		}
		movedItem := origSrc
		removeSrc()
		dstAfter, okAfter := d.FindBlock(dstID)
		if !okAfter || dstAfter.List == nil {
			restoreSrc()
			return false
		}
		if dstAfter.Parent != nil {
			if dstAfter.Parent.Type == "taskList" && movedItem.Type != "taskItem" {
				movedItem.Type = "taskItem"
				movedItem.SetAttr("checked", false)
			} else if dstAfter.Parent.Type != "taskList" && movedItem.Type == "taskItem" {
				movedItem.Type = "listItem"
				movedItem.Attrs = nil
			}
		}
		insertIdx := dstAfter.Index
		if side == dropAfter {
			insertIdx++
		}
		*dstAfter.List = slices.Insert(*dstAfter.List, insertIdx, movedItem)
		d.cleanupNonColumnParent(oldParent)
		if len(d.Blocks) == 0 {
			d.Blocks = []*BlockNode{NewParagraphBlock("")}
		}
		return true
	}

	// 0b. Non-list block dropped onto a listItem: join list if paragraph on vertical drop, else target parent list.
	if !srcIsListItem && dstIsListItem {
		if origSrc.Type == "paragraph" && (side == dropBefore || side == dropAfter) && dstLoc.Parent != nil {
			movedP := origSrc
			removeSrc()
			dstAfter, okAfter := d.FindBlock(dstID)
			if !okAfter || dstAfter.List == nil || dstAfter.Parent == nil {
				restoreSrc()
				return false
			}
			itemType := "listItem"
			var itemAttrs map[string]any
			if dstAfter.Parent.Type == "taskList" {
				itemType = "taskItem"
				itemAttrs = map[string]any{"checked": false}
			}
			newItem := &BlockNode{
				ID:       nextBlockID(),
				Type:     itemType,
				Attrs:    itemAttrs,
				Children: []*BlockNode{movedP},
			}
			insertIdx := dstAfter.Index
			if side == dropAfter {
				insertIdx++
			}
			*dstAfter.List = slices.Insert(*dstAfter.List, insertIdx, newItem)
			if oldColID != "" {
				d.CleanupColumnAfterRemoval(oldColID)
			} else {
				d.cleanupNonColumnParent(oldParent)
			}
			if len(d.Blocks) == 0 {
				d.Blocks = []*BlockNode{NewParagraphBlock("")}
			}
			return true
		}
		if dstLoc.Parent != nil {
			return d.MoveBlockToTarget(srcID, dstLoc.Parent.ID, side)
		}
		return false
	}

	wrapMovedBlock := func(raw *BlockNode) *BlockNode {
		if !srcIsListItem || oldParent == nil {
			return raw
		}
		return &BlockNode{
			ID:       nextBlockID(),
			Type:     oldParent.Type,
			Attrs:    cloneAttrMap(oldParent.Attrs),
			Children: []*BlockNode{raw},
		}
	}

	// 1. Side-by-side column creation / joining
	if side == dropColumnLeft || side == dropColumnRight {
		// Prevent nesting a columnList inside another columnList.
		if origSrc.Type == "columnList" {
			if side == dropColumnLeft {
				side = dropBefore
			} else {
				side = dropAfter
			}
		}
	}
	if side == dropColumnLeft || side == dropColumnRight {
		// 1a. Target is a top-level non-columnList block -> wrap into new 2-column columnList.
		if dstLoc.Parent == nil && dstLoc.Block.Type != "columnList" {
			moved := wrapMovedBlock(origSrc)
			removeSrc()
			dstAfter, okAfter := d.FindBlock(dstID)
			if !okAfter || dstAfter.List == nil {
				restoreSrc()
				return false
			}
			target := dstAfter.Block
			cl := NewColumnList(2)
			if side == dropColumnLeft {
				cl.Children[0].Children = []*BlockNode{moved}
				cl.Children[1].Children = []*BlockNode{target}
			} else {
				cl.Children[0].Children = []*BlockNode{target}
				cl.Children[1].Children = []*BlockNode{moved}
			}
			(*dstAfter.List)[dstAfter.Index] = cl
			if oldColID != "" {
				d.CleanupColumnAfterRemoval(oldColID)
			} else {
				d.cleanupNonColumnParent(oldParent)
			}
			if len(d.Blocks) == 0 {
				d.Blocks = []*BlockNode{NewParagraphBlock("")}
			}
			return true
		}

		// 1b. Target is inside a column -> insert new column before/after that column if within maxColumns.
		if dstCl, dstCol, _, inCol := EnclosingColumn(dstLoc); inCol {
			sameCLSingleSrc := oldParent != nil && oldParent.Type == "column" &&
				len(oldParent.Children) == 1 && slices.Contains(dstCl.Children, oldParent)
			if (len(dstCl.Children) < maxColumns || sameCLSingleSrc) && slices.Index(dstCl.Children, dstCol) >= 0 {
				origCLChildren := slices.Clone(dstCl.Children)
				moved := wrapMovedBlock(origSrc)
				removeSrc()
				if oldColID != "" && sameCLSingleSrc {
					// Free the emptied slot in dstCl first so InsertColumnWithBlocksAt stays <= maxColumns.
					if emptyIdx := slices.IndexFunc(dstCl.Children, func(c *BlockNode) bool { return c.ID == oldColID && len(c.Children) == 0 }); emptyIdx >= 0 {
						dstCl.Children = slices.Delete(dstCl.Children, emptyIdx, emptyIdx+1)
					}
				}
				curColIdx := slices.Index(dstCl.Children, dstCol)
				if curColIdx < 0 {
					dstCl.Children = origCLChildren
					restoreSrc()
					return false
				}
				insertIdx := curColIdx
				if side == dropColumnRight {
					insertIdx = curColIdx + 1
				}
				if _, okIns := InsertColumnWithBlocksAt(dstCl, insertIdx, []*BlockNode{moved}); !okIns {
					dstCl.Children = origCLChildren
					restoreSrc()
					return false
				}
				if oldColID != "" && !sameCLSingleSrc {
					d.CleanupColumnAfterRemoval(oldColID)
				} else if !sameCLSingleSrc {
					d.cleanupNonColumnParent(oldParent)
				}
				if len(d.Blocks) == 0 {
					d.Blocks = []*BlockNode{NewParagraphBlock("")}
				}
				return true
			}
			// At 4-column cap: fall through cleanly to vertical before/after move inside target column.
			if side == dropColumnLeft {
				side = dropBefore
			} else {
				side = dropAfter
			}
		} else {
			if side == dropColumnLeft {
				side = dropBefore
			} else {
				side = dropAfter
			}
		}
	}

	// 2. Vertical reorder / cross-container move (dropBefore / dropAfter)
	if srcLoc.List == dstLoc.List {
		if (side == dropBefore && srcLoc.Index == dstLoc.Index-1) ||
			(side == dropAfter && srcLoc.Index == dstLoc.Index+1) {
			return false
		}
	}
	if origSrc.Type == "columnList" {
		if _, _, _, inCol := EnclosingColumn(dstLoc); inCol {
			return false
		}
	}
	moved := wrapMovedBlock(origSrc)
	removeSrc()

	dstAfter, okAfter := d.FindBlock(dstID)
	if !okAfter || dstAfter.List == nil {
		restoreSrc()
		return false
	}
	insertIdx := dstAfter.Index
	if side == dropAfter {
		insertIdx++
	}
	*dstAfter.List = slices.Insert(*dstAfter.List, insertIdx, moved)

	if oldColID != "" {
		d.CleanupColumnAfterRemoval(oldColID)
	} else {
		d.cleanupNonColumnParent(oldParent)
	}
	if len(d.Blocks) == 0 {
		d.Blocks = []*BlockNode{NewParagraphBlock("")}
	}
	return true
}

// MoveBlockIntoContainer moves srcID into the end of containerID's Children slice,
// wrapping moved listItem/taskItem nodes into their source list kind and cleaning up
// any emptied source column or non-column container.
func (d *DocumentAST) MoveBlockIntoContainer(srcID, containerID string) bool {
	defer d.InvalidateIndex()
	if d == nil || srcID == "" || containerID == "" || srcID == containerID {
		return false
	}
	srcLoc, okS := d.FindBlock(srcID)
	dstLoc, okD := d.FindBlock(containerID)
	if !okS || !okD || srcLoc.List == nil || dstLoc.Block == nil {
		return false
	}
	if (srcLoc.Block.Type == "toggleHeadingSummary" || srcLoc.Block.Type == "toggleBlockSummary") && srcLoc.Parent != nil {
		return d.MoveBlockIntoContainer(srcLoc.Parent.ID, containerID)
	}
	if srcLoc.Block.Type == "column" {
		return false
	}
	if dstLoc.Block.ID == srcID {
		return false
	}
	for _, anc := range dstLoc.Ancestors {
		if anc != nil && anc.ID == srcID {
			return false
		}
	}
	// Check nesting invariants relative to destination container + its ancestors.
	checkLoc := &BlockLocation{
		Ancestors: append(slices.Clone(dstLoc.Ancestors), dstLoc.Block),
	}
	if !canNestTargetKindInLocation(checkLoc, srcLoc.Block.Type) {
		return false
	}

	oldParent := srcLoc.Parent
	oldColID := ""
	if oldParent != nil && oldParent.Type == "column" {
		oldColID = oldParent.ID
	}
	moved := srcLoc.Block
	if moved.Type == "listItem" || moved.Type == "taskItem" {
		listType := "bulletList"
		if moved.Type == "taskItem" {
			listType = "taskList"
		} else if oldParent != nil && (oldParent.Type == "bulletList" || oldParent.Type == "orderedList" || oldParent.Type == "taskList") {
			listType = oldParent.Type
		}
		moved = &BlockNode{
			ID:       nextBlockID(),
			Type:     listType,
			Children: []*BlockNode{moved},
		}
		if listType == "orderedList" {
			moved.Attrs = map[string]any{"start": 1}
		}
	}

	*srcLoc.List = slices.Delete(*srcLoc.List, srcLoc.Index, srcLoc.Index+1)
	dstLoc.Block.Children = append(dstLoc.Block.Children, moved)

	if oldColID != "" {
		d.CleanupColumnAfterRemoval(oldColID)
	} else {
		d.cleanupNonColumnParent(oldParent)
	}
	if len(d.Blocks) == 0 {
		d.Blocks = []*BlockNode{NewParagraphBlock("")}
	}
	return true
}

func (d *DocumentAST) cleanupNonColumnParent(parent *BlockNode) {
	if d == nil || parent == nil || len(parent.Children) > 0 {
		return
	}
	switch parent.Type {
	case "blockquote", "callout", "bulletList", "orderedList", "taskList":
		d.DeleteBlock(parent.ID)
	}
}

func persistColumnWidths(cl *BlockNode, widths []float64) {
	sum := 0.0
	for i, col := range cl.Children {
		w := roundPct(widths[i])
		if i == len(cl.Children)-1 {
			w = roundPct(100.0 - sum)
		}
		sum += w
		col.SetAttr("width", w)
	}
	cl.SetAttr("columns", len(cl.Children))
}

func roundPct(v float64) float64 {
	return math.Round(v*100) / 100
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type columnDragState struct {
	active      bool
	colListID   string
	dividerIdx  int
	startX      float32
	flexPoolW   float32
	startWidths []float64
	liveWidths  []float64
	beforeDoc   *DocumentAST
	mutated     bool
}

// renderColumnList renders a strictly frameless, zero-layout-shift 2-4 column layout block.
// Column 0 uses the 48pt top-level handle gutter so its text aligns 0.0pt flush with normal
// paragraphs above and below; inter-column dividers are 12pt wide (invisible at rest, centered
// 2pt line on hover/drag); Columns 1..N-1 use a compact 42pt handle gutter (38pt slot + 4pt gap).
func (e *BlockEditor) renderColumnList(c *ui.Context, cl *BlockNode, props contracts.BlockEditorProps, depth int) {
	if cl == nil || len(cl.Children) == 0 {
		return
	}
	draggingThis := e.colDrag.active && e.colDrag.colListID == cl.ID
	cols := slices.Clone(cl.Children)
	var widths []float64
	if draggingThis && len(e.colDrag.liveWidths) == len(cols) {
		widths = e.colDrag.liveWidths
	} else {
		widths = ColumnWidths(cl)
	}

	stackVert := e.curPaperInnerW > 0 && e.curPaperInnerW < 540
	var colsRow ui.Element
	if stackVert {
		colsRow = ui.Column(c).
			Key("col-list-" + cl.ID).
			Label("Columns").
			FillWidth().
			Gap(10).
			AlignItems(ui.Stretch)
	} else {
		colsRow = ui.Row(c).
			Key("col-list-" + cl.ID).
			Label("Columns").
			FillWidth().
			AlignItems(ui.Stretch)
	}
	colsRowHovered := !props.ReadOnly && (colsRow.Hovered() || e.draggingBlockID != "")
	restEmptyGuideCol := design.Alpha(design.ColorBorder(), 0.34)
	emptyGuideCol := design.Alpha(design.ColorBorder(), 0.72)
	hoverColGuideCol := design.Alpha(design.ColorBorder(), 0.38)

	totalDivW := float32(max(0, len(cols)-1)) * columnDividerWidth
	flexPoolW := colsRow.Bounds().W - totalDivW
	if flexPoolW <= 0 {
		paperW, _ := resolvePaperWidth(props)
		baseW := max(400, paperW)
		if !props.Compact && !props.SidePeek && !props.ReadOnly {
			baseW += EditorTopHandleGutterWidth
		}
		flexPoolW = max(200, baseW-totalDivW)
	}

	colsRow.Children(func() {
		startEstY := e.frameEstY
		if cb := colsRow.Bounds(); cb.H > 0 && (e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0) {
			startEstY = cb.Y - e.outerContentOrigin.Y
			if stackVert {
				e.frameEstY = startEstY
			}
		}
		maxEstY := startEstY
		cumPct := 0.0
		for i, col := range cols {
			if col == nil {
				continue
			}
			colIdx := i
			c.Key(col.ID)
			wPct := float32(widths[colIdx])
			colBox := ui.Column(c).
				Key("col-" + col.ID).
				Label(fmt.Sprintf("Column %d", colIdx+1)).
				MinWidth(0)
			if stackVert {
				colBox.FillWidth()
			} else {
				colBox.Grow(wPct).Shrink(1).Basis(0)
			}
			colHovered := !props.ReadOnly && colBox.Hovered()
			isEmptyCol := isColumnVisuallyEmpty(col)
			var guideCol ui.Color
			if !props.ReadOnly {
				if isEmptyCol {
					if colsRowHovered || colHovered {
						guideCol = emptyGuideCol
					} else {
						guideCol = restEmptyGuideCol
					}
				} else if colHovered && e.draggingBlockID != "" {
					guideCol = hoverColGuideCol
				}
			}
			if guideCol.A > 0 {
				drawCol := guideCol
				guidePadL := float32(0)
				if !props.Compact {
					if colIdx == 0 || stackVert {
						guidePadL = EditorTopHandleGutterWidth
					} else {
						guidePadL = columnInnerGutterW
					}
				}
				colBox.Draw(func(pt *ui.Painter, r ui.Rect) {
					w := r.W - guidePadL
					if w <= 12 || r.H <= 8 {
						return
					}
					pt.StrokeDashed(ui.Rect{X: r.X + guidePadL, Y: r.Y + 1, W: w, H: r.H - 2}, drawCol, 6, 1)
				})
			}
			colBox.Children(func() {
				prevCL := e.renderingColList
				prevIdx := e.renderingColIdx
				prevInnerW := e.curPaperInnerW
				colW := colBox.Bounds().W
				if colW <= 0 {
					colW = flexPoolW * float32(widths[colIdx]/100.0)
				}
				gutterPad := float32(0)
				if !props.ReadOnly && !props.Compact {
					if colIdx == 0 {
						gutterPad = EditorTopHandleGutterWidth
					} else {
						gutterPad = columnInnerGutterW
					}
				}
				if colW > 0 {
					e.curPaperInnerW = max(float32(120), colW-gutterPad)
				}
				e.renderingColList = cl
				e.renderingColIdx = colIdx
				if !stackVert {
					e.frameEstY = startEstY
				} else if cb := colBox.Bounds(); cb.H > 0 && (e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0) {
					e.frameEstY = cb.Y - e.outerContentOrigin.Y
				} else if colIdx > 0 {
					e.frameEstY += 10
				}
				e.renderBlockListIn(c, col, &col.Children, props, depth+1)
				if !stackVert && e.frameEstY > maxEstY {
					maxEstY = e.frameEstY
				}
				e.renderingColList = prevCL
				e.renderingColIdx = prevIdx
				e.curPaperInnerW = prevInnerW
			})
			cumPct += widths[colIdx]

			if !stackVert && colIdx < len(cols)-1 {
				divIdx := colIdx
				divRelX := float32(cumPct/100.0)*flexPoolW + float32(divIdx)*columnDividerWidth
				isActiveDrag := draggingThis && e.colDrag.dividerIdx == divIdx
				divLabel := "Resize columns"
				if len(cols) > 2 {
					divLabel = fmt.Sprintf("Resize columns %d and %d", divIdx+1, divIdx+2)
				}
				div := ui.Box(c).
					Key(cl.ID + "_div_" + itoa(divIdx)).
					Label(divLabel).
					Width(columnDividerWidth).
					Shrink(0).
					AlignSelf(ui.Stretch)
				if !props.ReadOnly {
					div.Cursor(ui.CursorResizeEW).
						Tooltip("Drag to resize · Double-click to equalize")
				}
				divHovered := !props.ReadOnly && div.Hovered()
				borderCol := design.ColorBorder()
				accentCol := design.ColorBrandAccent()
				div.Draw(func(pt *ui.Painter, r ui.Rect) {
					if !divHovered && !isActiveDrag {
						return
					}
					lineCol := borderCol
					if isActiveDrag {
						lineCol = accentCol
					}
					const lineW float32 = 2
					cx := r.X + (r.W-lineW)/2
					pt.Fill(ui.Rect{X: cx, Y: r.Y + 2, W: lineW, H: max(0, r.H-4)}, lineCol, 1)
				})
				if !props.ReadOnly {
					div.HandleInput(func(ev ui.InputEvent) bool {
						switch ev.Kind {
						case ui.InputPointerDown:
							if ev.Button != 0 {
								return false
							}
							if ev.Clicks >= 2 {
								e.colDrag = columnDragState{}
								e.mutateStructural(props, func() bool {
									return EqualizeColumnWidths(cl)
								})
								return true
							}
							e.flushPendingEditsToHistory(false)
							startW := slices.Clone(ColumnWidths(cl))
							e.colDrag = columnDragState{
								active:      true,
								colListID:   cl.ID,
								dividerIdx:  divIdx,
								startX:      divRelX + ev.X,
								flexPoolW:   flexPoolW,
								startWidths: startW,
								liveWidths:  slices.Clone(startW),
								beforeDoc:   e.snapshotBeforeArbitraryMutation(),
							}
							e.invalidate()
							return true
						case ui.InputPointerMove:
							if !e.colDrag.active || e.colDrag.colListID != cl.ID || e.colDrag.dividerIdx != divIdx {
								return false
							}
							if e.colDrag.flexPoolW <= 0 || divIdx+1 >= len(e.colDrag.startWidths) {
								return true
							}
							curX := divRelX + ev.X
							dx := curX - e.colDrag.startX
							deltaPct := float64(dx) / float64(e.colDrag.flexPoolW) * 100.0
							left0 := e.colDrag.startWidths[divIdx]
							right0 := e.colDrag.startWidths[divIdx+1]
							pair := left0 + right0
							nextLeft := clampFloat64(left0+deltaPct, minColumnWidthPct, max(minColumnWidthPct, pair-minColumnWidthPct))
							nextRight := pair - nextLeft
							e.colDrag.liveWidths[divIdx] = nextLeft
							e.colDrag.liveWidths[divIdx+1] = nextRight
							if math.Abs(nextLeft-left0) >= 0.01 {
								e.colDrag.mutated = true
							}
							e.invalidate()
							return true
						case ui.InputPointerUp:
							if !e.colDrag.active || e.colDrag.colListID != cl.ID || e.colDrag.dividerIdx != divIdx {
								return false
							}
							drag := e.colDrag
							e.colDrag = columnDragState{}
							if !ev.Canceled && drag.mutated && len(drag.liveWidths) == len(cl.Children) {
								if e.flushPendingEditsToHistory(false) {
									drag.beforeDoc = e.snapshotBeforeArbitraryMutation()
								}
								persistColumnWidths(cl, drag.liveWidths)
								if drag.beforeDoc != nil {
									e.history.PushOwned(drag.beforeDoc, e.focusedBlockID, 0, 0, "", e.now())
									e.history.BreakCoalescing()
								}
								e.emitChange(props)
							}
							e.invalidate()
							return true
						}
						return false
					})
				}
			}
		}
		if !stackVert {
			e.frameEstY = maxEstY
		}
	})
}

func isColumnVisuallyEmpty(col *BlockNode) bool {
	if col == nil || len(col.Children) == 0 {
		return true
	}
	if len(col.Children) > 1 {
		return false
	}
	only := col.Children[0]
	if only == nil {
		return true
	}
	return only.Type == "paragraph" && len(only.Children) == 0 && strings.TrimSpace(only.PlainText()) == "" && !hasInlineObjectNode(only.Inlines)
}

func hasInlineObjectNode(inlines []InlineNode) bool {
	for _, in := range inlines {
		if in.Type != "text" && in.Type != "hardBreak" {
			return true
		}
	}
	return false
}

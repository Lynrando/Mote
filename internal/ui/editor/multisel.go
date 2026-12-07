package editor

import (
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

type mouseSelMode uint8

const (
	mouseSelNone mouseSelMode = iota
	mouseSelMarquee    // rubber-band drag starting from blank margin / gutter / tail
	mouseSelCrossBlock // drag starting inside a block and crossing into another unit
)

type mouseSelState struct {
	active              bool
	mode                mouseSelMode
	anchorUnitID        string
	pressBlockID        string
	pressAliveThisFrame bool
	crossedBlock        bool
	startContentX       float32
	startContentY       float32
	curContentX         float32
	curContentY         float32
	movedPastThreshold  bool
	clickedBlankTail    bool
}

// isFlatListContainer reports whether blkType is a flat list container whose direct
// listItem / taskItem children are selected individually rather than as one container box.
// True visual containers (blockquote, callout, toggleBlock, toggleHeading, table, columnList)
// remain single selectable container units.
func isFlatListContainer(blkType string) bool {
	return blkType == "bulletList" || blkType == "orderedList" || blkType == "taskList"
}

type selectableUnit struct {
	ID         string
	Node       *BlockNode
	TopBlock   *BlockNode
	TopIdx     int
	ListParent *BlockNode // non-nil when Node is a direct child of a top-level flat list
	ItemIdx    int        // index inside ListParent.Children, else -1
}

// selectableUnits returns the flat document-order stream of depth-0 selectable units:
// direct listItem/taskItem children for top-level bullet/ordered/task lists, and top-level
// blocks for everything else (including true containers such as callout, quote, toggle, table, columns).
func (e *BlockEditor) selectableUnits() []selectableUnit {
	if e.doc == nil || len(e.doc.Blocks) == 0 {
		return nil
	}
	units := make([]selectableUnit, 0, len(e.doc.Blocks))
	for i, b := range e.doc.Blocks {
		if b == nil {
			continue
		}
		if isFlatListContainer(b.Type) && len(b.Children) > 0 {
			for j, item := range b.Children {
				if item == nil {
					continue
				}
				units = append(units, selectableUnit{
					ID:         item.ID,
					Node:       item,
					TopBlock:   b,
					TopIdx:     i,
					ListParent: b,
					ItemIdx:    j,
				})
			}
			continue
		}
		units = append(units, selectableUnit{
			ID:       b.ID,
			Node:     b,
			TopBlock: b,
			TopIdx:   i,
			ItemIdx:  -1,
		})
	}
	return units
}

// nestedListItemScope reports whether id is (or lies inside) a listItem/taskItem belonging
// to a nested sub-list (depth >= 1), returning that nested sub-list, the item, and its index.
func (e *BlockEditor) nestedListItemScope(id string) (subList *BlockNode, item *BlockNode, itemIdx int, ok bool) {
	if e.doc == nil || id == "" {
		return nil, nil, -1, false
	}
	loc, found := e.doc.FindBlock(id)
	if !found || loc.Block == nil {
		return nil, nil, -1, false
	}
	// Walk upward through loc.Block then loc.Ancestors in reverse (single FindBlock call).
	ancs := loc.Ancestors
	nAnc := len(ancs)
	for depthIdx := nAnc; depthIdx >= 1; depthIdx-- {
		var node *BlockNode
		if depthIdx == nAnc {
			node = loc.Block
		} else {
			node = ancs[depthIdx]
		}
		parent := ancs[depthIdx-1]
		if node == nil || parent == nil {
			continue
		}
		if (node.Type == "listItem" || node.Type == "taskItem") && isFlatListContainer(parent.Type) {
			if depthIdx >= 2 {
				// Parent list is itself nested inside ancs[depthIdx-2].
				idx := loc.Index
				if depthIdx != nAnc {
					idx = -1
					for i, ch := range parent.Children {
						if ch == node {
							idx = i
							break
						}
					}
					if idx < 0 {
						return nil, nil, -1, false
					}
				}
				return parent, node, idx, true
			}
			return nil, nil, -1, false
		}
	}
	return nil, nil, -1, false
}

// selectedNestedListScope returns the nested sub-list and index bounds if e.selectedBlockIDs
// currently selects sibling items within a single nested sub-list (Hybrid Model A+).
func (e *BlockEditor) selectedNestedListScope() (subList *BlockNode, firstIdx, lastIdx int, ok bool) {
	if e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return nil, -1, -1, false
	}
	var candidate *BlockNode
	for id := range e.selectedBlockIDs {
		sl, _, _, isNested := e.nestedListItemScope(id)
		if !isNested || sl == nil {
			return nil, -1, -1, false
		}
		if candidate == nil {
			candidate = sl
		} else if candidate.ID != sl.ID {
			return nil, -1, -1, false
		}
	}
	if candidate == nil {
		return nil, -1, -1, false
	}
	firstIdx, lastIdx = -1, -1
	for i, ch := range candidate.Children {
		if ch != nil && e.selectedBlockIDs[ch.ID] {
			if firstIdx < 0 {
				firstIdx = i
			}
			lastIdx = i
		}
	}
	return candidate, firstIdx, lastIdx, firstIdx >= 0
}

// selectableUnitForID maps any block ID (top-level block, listItem/taskItem, or nested text child)
// to its owning depth-0 selectableUnit and index in e.selectableUnits().
func (e *BlockEditor) selectableUnitForID(id string) (unit selectableUnit, idx int, ok bool) {
	units := e.selectableUnits()
	if len(units) == 0 || id == "" {
		return selectableUnit{}, -1, false
	}
	for i, u := range units {
		if u.ID == id {
			return u, i, true
		}
	}
	loc, found := e.doc.FindBlock(id)
	if !found || loc.Block == nil {
		return selectableUnit{}, -1, false
	}
	unitIdxByID := make(map[string]int, len(units))
	for i, u := range units {
		unitIdxByID[u.ID] = i
	}
	if ui, exists := unitIdxByID[loc.Block.ID]; exists {
		return units[ui], ui, true
	}
	for i := len(loc.Ancestors) - 1; i >= 0; i-- {
		if anc := loc.Ancestors[i]; anc != nil {
			if ui, exists := unitIdxByID[anc.ID]; exists {
				return units[ui], ui, true
			}
		}
	}
	return selectableUnit{}, -1, false
}

// topLevelBlockForID maps any block ID to its owning top-level block ID and index in e.doc.Blocks.
func (e *BlockEditor) topLevelBlockForID(id string) (topID string, idx int, ok bool) {
	u, _, found := e.selectableUnitForID(id)
	if !found || u.TopBlock == nil {
		return "", -1, false
	}
	return u.TopBlock.ID, u.TopIdx, true
}

// selectedUnitBounds returns the first and last indices in e.selectableUnits() currently
// present in e.selectedBlockIDs.
func (e *BlockEditor) selectedUnitBounds() (units []selectableUnit, firstIdx, lastIdx int, ok bool) {
	units = e.selectableUnits()
	firstIdx, lastIdx = -1, -1
	if len(units) == 0 || len(e.selectedBlockIDs) == 0 {
		return units, -1, -1, false
	}
	for i, u := range units {
		if e.selectedBlockIDs[u.ID] {
			if firstIdx < 0 {
				firstIdx = i
			}
			lastIdx = i
		}
	}
	return units, firstIdx, lastIdx, firstIdx >= 0
}

// allSelectableUnitsSelected reports whether every depth-0 selectable unit is currently selected.
func (e *BlockEditor) allSelectableUnitsSelected() bool {
	units := e.selectableUnits()
	if len(units) == 0 || len(e.selectedBlockIDs) < len(units) {
		return false
	}
	for _, u := range units {
		if !e.selectedBlockIDs[u.ID] {
			return false
		}
	}
	return true
}

// collapseActiveIntraBlockSelection collapses any non-empty text selection on the currently
// focused or actively pointer-pressed rich-text/code block so no stale intra-block text
// highlight competes with the multi-block selection wash.
func (e *BlockEditor) collapseActiveIntraBlockSelection() {
	collapseID := func(id string) {
		if id == "" {
			return
		}
		if st, ok := e.richStates[id]; ok && st != nil && st.doc != nil {
			a, z := st.doc.Selection()
			if a != z {
				st.doc.SetSelection(z, z)
				st.lastSelAnchor, st.lastSelCaret = z, z
			}
		} else if cs, ok := e.codeStates[id]; ok && cs != nil && cs.edState != nil {
			sel := cs.edState.Selection()
			if !sel.Empty() {
				cs.edState.Select(sel.Head, sel.Head)
				cs.lastSelAnchor, cs.lastSelCaret = sel.Head, sel.Head
			}
		}
	}
	collapseID(e.focusedBlockID)
	if e.mouseSel.pressBlockID != "" && e.mouseSel.pressBlockID != e.focusedBlockID {
		collapseID(e.mouseSel.pressBlockID)
	}
}

func (e *BlockEditor) setNestedListRange(subList *BlockNode, anchorID, headID string) bool {
	if subList == nil || len(subList.Children) == 0 {
		return false
	}
	aIdx, hIdx := -1, -1
	for i, ch := range subList.Children {
		if ch == nil {
			continue
		}
		if ch.ID == anchorID {
			aIdx = i
		}
		if ch.ID == headID {
			hIdx = i
		}
	}
	if aIdx < 0 || hIdx < 0 {
		return false
	}
	lo, hi := min(aIdx, hIdx), max(aIdx, hIdx)
	e.collapseActiveIntraBlockSelection()
	e.selectedBlockID = ""
	clear(e.selectedBlockIDs)
	for i := lo; i <= hi; i++ {
		if ch := subList.Children[i]; ch != nil {
			e.selectedBlockIDs[ch.ID] = true
		}
	}
	e.multiSelAnchorID = subList.Children[aIdx].ID
	e.multiSelHeadID = subList.Children[hIdx].ID
	e.scrollNearestBlockID = e.multiSelHeadID
	e.toolbarDropdown = tbDropNone
	e.closeInlineMenus()
	e.invalidate()
	return true
}

// setMultiBlockRange selects the inclusive selectable-unit range [anchor..head]
// and records anchor/head so subsequent Shift+Arrow presses extend or shrink cleanly.
// When both anchor and head lie in the same nested sub-list, sibling items inside that
// sub-list are selected directly (Hybrid Model A+).
func (e *BlockEditor) setMultiBlockRange(anchorID, headID string) bool {
	if e.doc == nil || len(e.doc.Blocks) == 0 {
		return false
	}
	if subA, itemA, _, okA := e.nestedListItemScope(anchorID); okA {
		if subB, itemB, _, okB := e.nestedListItemScope(headID); okB && subA.ID == subB.ID {
			return e.setNestedListRange(subA, itemA.ID, itemB.ID)
		}
	}
	units := e.selectableUnits()
	if len(units) == 0 {
		return false
	}
	aUnit, aIdx, okA := e.selectableUnitForID(anchorID)
	hUnit, hIdx, okH := e.selectableUnitForID(headID)
	if !okA || !okH {
		return false
	}
	lo, hi := min(aIdx, hIdx), max(aIdx, hIdx)
	e.collapseActiveIntraBlockSelection()
	e.selectedBlockID = ""
	clear(e.selectedBlockIDs)
	for i := lo; i <= hi; i++ {
		e.selectedBlockIDs[units[i].ID] = true
	}
	e.multiSelAnchorID = aUnit.ID
	e.multiSelHeadID = hUnit.ID
	e.scrollNearestBlockID = hUnit.ID
	e.toolbarDropdown = tbDropNone
	e.closeInlineMenus()
	e.invalidate()
	return true
}

// startMultiBlockSelectionFrom promotes single-block focus/selection on blkID into a
// two-unit range [cur, cur+delta]. Inside a nested sub-list it steps across siblings first
// before seamlessly promoting to the depth-0 stream.
func (e *BlockEditor) startMultiBlockSelectionFrom(blkID string, delta int) bool {
	if e.doc == nil || delta == 0 {
		return false
	}
	if subList, item, itemIdx, isNested := e.nestedListItemScope(blkID); isNested && subList != nil {
		nextIdx := itemIdx + delta
		if nextIdx >= 0 && nextIdx < len(subList.Children) && subList.Children[nextIdx] != nil {
			return e.setNestedListRange(subList, item.ID, subList.Children[nextIdx].ID)
		}
	}
	units := e.selectableUnits()
	u, idx, ok := e.selectableUnitForID(blkID)
	if !ok {
		return false
	}
	nextIdx := idx + delta
	if nextIdx < 0 || nextIdx >= len(units) {
		return false
	}
	return e.setMultiBlockRange(u.ID, units[nextIdx].ID)
}

// extendMultiBlockSelection moves the active multi-block selection head by delta (-1 or +1),
// extending away from anchor or shrinking back toward anchor.
func (e *BlockEditor) extendMultiBlockSelection(delta int) bool {
	if e.doc == nil || len(e.selectedBlockIDs) == 0 || delta == 0 {
		return false
	}
	if subList, firstIdx, lastIdx, inNested := e.selectedNestedListScope(); inNested && subList != nil {
		anchorID := e.multiSelAnchorID
		headID := e.multiSelHeadID
		if anchorID == "" || headID == "" {
			if delta < 0 {
				anchorID = subList.Children[lastIdx].ID
				headID = subList.Children[firstIdx].ID
			} else {
				anchorID = subList.Children[firstIdx].ID
				headID = subList.Children[lastIdx].ID
			}
		}
		hIdx := -1
		for i, ch := range subList.Children {
			if ch != nil && ch.ID == headID {
				hIdx = i
				break
			}
		}
		if hIdx >= 0 {
			next := hIdx + delta
			if next >= 0 && next < len(subList.Children) && subList.Children[next] != nil {
				return e.setNestedListRange(subList, anchorID, subList.Children[next].ID)
			}
			// Crossed past the first/last sibling of this nested sub-list: seamlessly promote
			// to the depth-0 stream starting from the owning depth-0 list item.
			units := e.selectableUnits()
			if u, uIdx, okU := e.selectableUnitForID(anchorID); okU {
				nextU := clampInt(uIdx+delta, 0, len(units)-1)
				return e.setMultiBlockRange(u.ID, units[nextU].ID)
			}
		}
	}

	units, firstIdx, lastIdx, ok := e.selectedUnitBounds()
	if !ok || len(units) == 0 {
		return false
	}
	anchorID := e.multiSelAnchorID
	headID := e.multiSelHeadID
	if anchorID == "" || headID == "" {
		if delta < 0 {
			anchorID = units[lastIdx].ID
			headID = units[firstIdx].ID
		} else {
			anchorID = units[firstIdx].ID
			headID = units[lastIdx].ID
		}
	}
	_, hIdx, okH := e.selectableUnitForID(headID)
	if !okH {
		return false
	}
	nextIdx := clampInt(hIdx+delta, 0, len(units)-1)
	return e.setMultiBlockRange(anchorID, units[nextIdx].ID)
}

// collapseMultiBlockSelection clears multi-block selection and places the caret at the
// start of the first selected unit (toEnd == false) or the end of the last selected unit (toEnd == true).
func (e *BlockEditor) collapseMultiBlockSelection(toEnd bool) bool {
	if subList, firstIdx, lastIdx, inNested := e.selectedNestedListScope(); inNested && subList != nil {
		targetIdx := firstIdx
		if toEnd {
			targetIdx = lastIdx
		}
		target := subList.Children[targetIdx]
		e.clearMultiBlockSelection()
		if target == nil {
			return false
		}
		e.focusBlockWithCaret(target, toEnd)
		return true
	}
	units, firstIdx, lastIdx, ok := e.selectedUnitBounds()
	e.clearMultiBlockSelection()
	if !ok || len(units) == 0 {
		return false
	}
	targetIdx := firstIdx
	if toEnd {
		targetIdx = lastIdx
	}
	if targetIdx < 0 || targetIdx >= len(units) || units[targetIdx].Node == nil {
		return false
	}
	e.focusBlockWithCaret(units[targetIdx].Node, toEnd)
	return true
}

// cloneSelectedAsTopBlocks clones all selected units into valid top-level ProseMirror blocks
// (grouping contiguous selected listItem/taskItem nodes into matching list containers).
func (e *BlockEditor) cloneSelectedAsTopBlocks(newIDs bool) []*BlockNode {
	if e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return nil
	}
	cloneNode := func(n *BlockNode) *BlockNode {
		if newIDs {
			return n.CloneWithNewIDs()
		}
		return n.Clone()
	}
	makeListShell := func(srcList *BlockNode, items []*BlockNode) *BlockNode {
		shell := &BlockNode{
			ID:       nextBlockID(),
			Type:     srcList.Type,
			Attrs:    cloneAttrMap(srcList.Attrs),
			Children: items,
		}
		if srcList.Type == "orderedList" {
			shell.SetAttr("start", 1)
		}
		return shell
	}

	if subList, _, _, inNested := e.selectedNestedListScope(); inNested && subList != nil {
		var run []*BlockNode
		var out []*BlockNode
		for _, ch := range subList.Children {
			if ch != nil && e.selectedBlockIDs[ch.ID] {
				run = append(run, cloneNode(ch))
			} else if len(run) > 0 {
				out = append(out, makeListShell(subList, run))
				run = nil
			}
		}
		if len(run) > 0 {
			out = append(out, makeListShell(subList, run))
		}
		return out
	}

	var out []*BlockNode
	for _, b := range e.doc.Blocks {
		if b == nil {
			continue
		}
		if isFlatListContainer(b.Type) && len(b.Children) > 0 {
			var run []*BlockNode
			for _, item := range b.Children {
				if item != nil && e.selectedBlockIDs[item.ID] {
					run = append(run, cloneNode(item))
				} else if len(run) > 0 {
					out = append(out, makeListShell(b, run))
					run = nil
				}
			}
			if len(run) > 0 {
				out = append(out, makeListShell(b, run))
			}
			continue
		}
		if e.selectedBlockIDs[b.ID] {
			out = append(out, cloneNode(b))
		}
	}
	return out
}

func cloneListContainerWithItems(src *BlockNode, items []*BlockNode) *BlockNode {
	return &BlockNode{
		ID:       nextBlockID(),
		Type:     src.Type,
		Attrs:    cloneAttrMap(src.Attrs),
		Children: items,
	}
}

func canMergeAdjacentFlatLists(a, b *BlockNode) bool {
	if a == nil || b == nil || a.Type != b.Type || !isFlatListContainer(a.Type) {
		return false
	}
	if a.Type == "orderedList" && b.AttrInt("start", 1) != 1 {
		return false
	}
	return true
}

// singleSelectedFlatList returns the single list container L if every selected ID is a direct
// child of L (works for both top-level flat lists and nested sub-lists).
func (e *BlockEditor) singleSelectedFlatList() (listNode *BlockNode, firstIdx, lastIdx int, allItems bool, ok bool) {
	if e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return nil, -1, -1, false, false
	}
	if subList, fIdx, lIdx, inNested := e.selectedNestedListScope(); inNested && subList != nil {
		selCount := 0
		for _, ch := range subList.Children {
			if ch != nil && e.selectedBlockIDs[ch.ID] {
				selCount++
			}
		}
		return subList, fIdx, lIdx, selCount == len(subList.Children), true
	}
	units, fU, lU, hasU := e.selectedUnitBounds()
	if !hasU {
		return nil, -1, -1, false, false
	}
	var parent *BlockNode
	selCount := 0
	firstIdx, lastIdx = -1, -1
	for i := fU; i <= lU; i++ {
		u := units[i]
		if !e.selectedBlockIDs[u.ID] {
			continue
		}
		if u.ListParent == nil {
			return nil, -1, -1, false, false
		}
		if parent == nil {
			parent = u.ListParent
		} else if parent.ID != u.ListParent.ID {
			return nil, -1, -1, false, false
		}
		if firstIdx < 0 {
			firstIdx = u.ItemIdx
		}
		lastIdx = u.ItemIdx
		selCount++
	}
	if parent == nil {
		return nil, -1, -1, false, false
	}
	return parent, firstIdx, lastIdx, selCount == len(parent.Children), true
}

// replaceSelectedUnitsInDoc removes all currently selected units (splitting partially selected
// lists cleanly) and splices replacements in their place. Caller handles history, focus, and emitChange.
func (e *BlockEditor) replaceSelectedUnitsInDoc(replacements []*BlockNode) bool {
	if e.doc == nil || len(e.selectedBlockIDs) == 0 || len(replacements) == 0 {
		return false
	}

	// Fast path: all selected units belong to a single list L (top-level or nested).
	if listNode, _, _, _, isSingleList := e.singleSelectedFlatList(); isSingleList && listNode != nil {
		// Same-type list replacement splices items directly inside L without fragmenting L.
		if len(replacements) == 1 && replacements[0] != nil && replacements[0].Type == listNode.Type {
			insertAt := -1
			var kept []*BlockNode
			for _, ch := range listNode.Children {
				if ch == nil {
					continue
				}
				if e.selectedBlockIDs[ch.ID] {
					if insertAt < 0 {
						insertAt = len(kept)
					}
					e.deleteSubtreeStates(ch)
					continue
				}
				kept = append(kept, ch)
			}
			if insertAt < 0 {
				return false
			}
			listNode.Children = slices.Insert(kept, insertAt, replacements[0].Children...)
			return true
		}
		// Nested sub-list ProseMirror invariant: a nested list may only contain listItem/taskItem children.
		if _, _, _, inNested := e.selectedNestedListScope(); inNested {
			insertAt := -1
			var kept []*BlockNode
			for _, ch := range listNode.Children {
				if ch == nil {
					continue
				}
				if e.selectedBlockIDs[ch.ID] {
					if insertAt < 0 {
						insertAt = len(kept)
					}
					e.deleteSubtreeStates(ch)
					continue
				}
				kept = append(kept, ch)
			}
			if insertAt < 0 {
				return false
			}
			itemType := "listItem"
			if listNode.Type == "taskList" {
				itemType = "taskItem"
			}
			var wrapped []*BlockNode
			for _, rep := range replacements {
				if rep == nil {
					continue
				}
				if isFlatListContainer(rep.Type) && len(rep.Children) > 0 {
					for _, sub := range rep.Children {
						if sub != nil {
							sub.Type = itemType
							if itemType == "taskItem" && sub.Attrs == nil {
								sub.Attrs = map[string]any{"checked": false}
							}
							wrapped = append(wrapped, sub)
						}
					}
					continue
				}
				item := &BlockNode{
					ID:       nextBlockID(),
					Type:     itemType,
					Children: []*BlockNode{rep},
				}
				if itemType == "taskItem" {
					item.Attrs = map[string]any{"checked": false}
				}
				wrapped = append(wrapped, item)
			}
			if len(wrapped) == 0 {
				return false
			}
			listNode.Children = slices.Insert(kept, insertAt, wrapped...)
			return true
		}
	}

	// General top-level / partial-list split pass.
	inserted := false
	var nextBlocks []*BlockNode
	for _, b := range e.doc.Blocks {
		if b == nil {
			continue
		}
		if isFlatListContainer(b.Type) && len(b.Children) > 0 {
			anySel := false
			for _, item := range b.Children {
				if item != nil && e.selectedBlockIDs[item.ID] {
					anySel = true
					break
				}
			}
			if !anySel {
				nextBlocks = append(nextBlocks, b)
				continue
			}
			var run []*BlockNode
			for _, item := range b.Children {
				if item == nil {
					continue
				}
				if e.selectedBlockIDs[item.ID] {
					if len(run) > 0 {
						nextBlocks = append(nextBlocks, cloneListContainerWithItems(b, run))
						run = nil
					}
					if !inserted {
						nextBlocks = append(nextBlocks, replacements...)
						inserted = true
					}
					e.deleteSubtreeStates(item)
					continue
				}
				run = append(run, item)
			}
			if len(run) > 0 {
				nextBlocks = append(nextBlocks, cloneListContainerWithItems(b, run))
			}
			continue
		}
		if e.selectedBlockIDs[b.ID] {
			if !inserted {
				nextBlocks = append(nextBlocks, replacements...)
				inserted = true
			}
			e.deleteSubtreeStates(b)
			continue
		}
		nextBlocks = append(nextBlocks, b)
	}
	if !inserted {
		return false
	}
	e.doc.Blocks = nextBlocks
	return true
}

// moveSelectedBlocksByShortcut shifts all selected units up (delta < 0) or
// down (delta > 0) by one position in a single atomic undo step, preserving selection.
func (e *BlockEditor) moveSelectedBlocksByShortcut(delta int, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || len(e.selectedBlockIDs) == 0 || delta == 0 {
		return false
	}

	selSnap := make(map[string]bool, len(e.selectedBlockIDs))
	for id := range e.selectedBlockIDs {
		selSnap[id] = true
	}
	anchorSnap := e.multiSelAnchorID
	headSnap := e.multiSelHeadID

	// Case 1: All selected units are items inside a single list L and can move strictly within L.
	if listNode, firstIdx, lastIdx, _, isSingle := e.singleSelectedFlatList(); isSingle && listNode != nil {
		canMoveInternal := (delta < 0 && firstIdx > 0) || (delta > 0 && lastIdx < len(listNode.Children)-1)
		if canMoveInternal {
			changed := e.mutateStructural(props, func() bool {
				moved := false
				if delta < 0 {
					for i := 1; i < len(listNode.Children); i++ {
						cur := listNode.Children[i]
						prev := listNode.Children[i-1]
						if cur != nil && selSnap[cur.ID] && (prev == nil || !selSnap[prev.ID]) {
							listNode.Children[i-1], listNode.Children[i] = cur, prev
							moved = true
						}
					}
				} else {
					for i := len(listNode.Children) - 2; i >= 0; i-- {
						cur := listNode.Children[i]
						next := listNode.Children[i+1]
						if cur != nil && selSnap[cur.ID] && (next == nil || !selSnap[next.ID]) {
							listNode.Children[i+1], listNode.Children[i] = cur, next
							moved = true
						}
					}
				}
				return moved
			})
			if changed {
				e.restoreMultiSelectionSnapshot(selSnap, anchorSnap, headSnap)
			}
			return true
		}
		// Nested sub-list hitting its own edge stays cleanly inside its parent item.
		if _, _, _, inNested := e.selectedNestedListScope(); inNested {
			return true
		}
	}

	// Case 2: Top-level / boundary / mixed selection.
	units := e.selectableUnits()
	if len(units) < 2 {
		return true
	}
	if delta < 0 && selSnap[units[0].ID] {
		return true
	}
	if delta > 0 && selSnap[units[len(units)-1].ID] {
		return true
	}

	blockContainsSelected := func(b *BlockNode) bool {
		if b == nil {
			return false
		}
		if isFlatListContainer(b.Type) && len(b.Children) > 0 {
			for _, ch := range b.Children {
				if ch != nil && selSnap[ch.ID] {
					return true
				}
			}
			return false
		}
		return selSnap[b.ID]
	}

	changed := e.mutateStructural(props, func() bool {
		// Split any partially selected top-level list so selected items move independently
		// while preserving their exact item IDs.
		var split []*BlockNode
		for _, b := range e.doc.Blocks {
			if b == nil {
				continue
			}
			if isFlatListContainer(b.Type) && len(b.Children) > 0 {
				var selCount int
				for _, ch := range b.Children {
					if ch != nil && selSnap[ch.ID] {
						selCount++
					}
				}
				if selCount > 0 && selCount < len(b.Children) {
					var run []*BlockNode
					runSel := false
					for idx, ch := range b.Children {
						if ch == nil {
							continue
						}
						isSel := selSnap[ch.ID]
						if idx > 0 && isSel != runSel && len(run) > 0 {
							split = append(split, cloneListContainerWithItems(b, run))
							run = nil
						}
						runSel = isSel
						run = append(run, ch)
					}
					if len(run) > 0 {
						split = append(split, cloneListContainerWithItems(b, run))
					}
					continue
				}
			}
			split = append(split, b)
		}

		moved := false
		if delta < 0 {
			for i := 1; i < len(split); i++ {
				if blockContainsSelected(split[i]) && !blockContainsSelected(split[i-1]) {
					split[i-1], split[i] = split[i], split[i-1]
					moved = true
				}
			}
		} else {
			for i := len(split) - 2; i >= 0; i-- {
				if blockContainsSelected(split[i]) && !blockContainsSelected(split[i+1]) {
					split[i+1], split[i] = split[i], split[i+1]
					moved = true
				}
			}
		}
		if !moved {
			return false
		}

		// Merge adjacent same-type flat lists so moving items out and back is 100% lossless.
		var merged []*BlockNode
		for _, b := range split {
			if len(merged) > 0 && canMergeAdjacentFlatLists(merged[len(merged)-1], b) {
				merged[len(merged)-1].Children = append(merged[len(merged)-1].Children, b.Children...)
				continue
			}
			merged = append(merged, b)
		}
		e.doc.Blocks = merged
		return true
	})
	if changed {
		e.restoreMultiSelectionSnapshot(selSnap, anchorSnap, headSnap)
	}
	return true
}

func (e *BlockEditor) restoreMultiSelectionSnapshot(selSnap map[string]bool, anchorSnap, headSnap string) {
	clear(e.selectedBlockIDs)
	for id := range selSnap {
		e.selectedBlockIDs[id] = true
	}
	e.multiSelAnchorID = anchorSnap
	e.multiSelHeadID = headSnap
	if headSnap != "" {
		e.scrollNearestBlockID = headSnap
	}
	e.invalidate()
}

// duplicateSelectedBlocks clones every selected unit with fresh IDs immediately after
// the last selected unit in a single undo step, then selects the duplicated range.
func (e *BlockEditor) duplicateSelectedBlocks(props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return false
	}

	// Case 1: All selected units are direct items of a single list L (top-level or nested).
	if listNode, _, lastIdx, _, isSingle := e.singleSelectedFlatList(); isSingle && listNode != nil && lastIdx >= 0 {
		var dupItems []*BlockNode
		changed := e.mutateStructural(props, func() bool {
			for _, ch := range listNode.Children {
				if ch != nil && e.selectedBlockIDs[ch.ID] {
					dupItems = append(dupItems, ch.CloneWithNewIDs())
				}
			}
			if len(dupItems) == 0 {
				return false
			}
			listNode.Children = slices.Insert(listNode.Children, lastIdx+1, dupItems...)
			return true
		})
		if !changed || len(dupItems) == 0 {
			return false
		}
		e.selectedBlockID = ""
		clear(e.selectedBlockIDs)
		for _, d := range dupItems {
			e.selectedBlockIDs[d.ID] = true
		}
		e.multiSelAnchorID = dupItems[0].ID
		e.multiSelHeadID = dupItems[len(dupItems)-1].ID
		e.scrollNearestBlockID = e.multiSelHeadID
		e.invalidate()
		return true
	}

	// Case 2: Non-list or mixed selection across top-level blocks & list items.
	units, _, lastUIdx, ok := e.selectedUnitBounds()
	if !ok || lastUIdx < 0 {
		return false
	}
	lastUnit := units[lastUIdx]
	var dupBlocks []*BlockNode
	changed := e.mutateStructural(props, func() bool {
		dupBlocks = e.cloneSelectedAsTopBlocks(true)
		if len(dupBlocks) == 0 {
			return false
		}
		if lastUnit.ListParent != nil && lastUnit.ItemIdx < len(lastUnit.ListParent.Children)-1 {
			// Split the trailing list right after lastUnit.ItemIdx so duplicates land immediately below it.
			tailItems := append([]*BlockNode(nil), lastUnit.ListParent.Children[lastUnit.ItemIdx+1:]...)
			lastUnit.ListParent.Children = lastUnit.ListParent.Children[:lastUnit.ItemIdx+1]
			tailList := cloneListContainerWithItems(lastUnit.ListParent, tailItems)
			ins := append(append([]*BlockNode(nil), dupBlocks...), tailList)
			e.doc.Blocks = slices.Insert(e.doc.Blocks, lastUnit.TopIdx+1, ins...)
			return true
		}
		e.doc.Blocks = slices.Insert(e.doc.Blocks, lastUnit.TopIdx+1, dupBlocks...)
		return true
	})
	if !changed || len(dupBlocks) == 0 {
		return false
	}
	var dupUnitIDs []string
	for _, b := range dupBlocks {
		if b == nil {
			continue
		}
		if isFlatListContainer(b.Type) && len(b.Children) > 0 {
			for _, ch := range b.Children {
				if ch != nil {
					dupUnitIDs = append(dupUnitIDs, ch.ID)
				}
			}
		} else {
			dupUnitIDs = append(dupUnitIDs, b.ID)
		}
	}
	if len(dupUnitIDs) == 0 {
		return false
	}
	e.selectedBlockID = ""
	clear(e.selectedBlockIDs)
	for _, id := range dupUnitIDs {
		e.selectedBlockIDs[id] = true
	}
	e.multiSelAnchorID = dupUnitIDs[0]
	e.multiSelHeadID = dupUnitIDs[len(dupUnitIDs)-1]
	e.scrollNearestBlockID = e.multiSelHeadID
	e.invalidate()
	return true
}

// replaceSelectedBlocksWithText replaces all selected units with a single new
// paragraph containing text in one atomic undo step.
func (e *BlockEditor) replaceSelectedBlocksWithText(text string, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return false
	}
	newP := NewParagraphBlock("")
	newP.Inlines = plainTextToInlines(text)
	changed := e.mutateStructural(props, func() bool {
		return e.replaceSelectedUnitsInDoc([]*BlockNode{newP})
	})
	if !changed {
		return false
	}
	e.clearMultiBlockSelection()
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.dismissedSelectedBlockID = ""
	endRunes := utf8.RuneCountInString(text)
	e.rebuildRichStateFromAST(newP, endRunes)
	e.focusedBlockID = newP.ID
	e.requestFocusBlockID = newP.ID
	e.closeInlineMenus()
	e.invalidate()
	return true
}

// handleMultiSelectionKey handles keyboard actions while len(e.selectedBlockIDs) > 0,
// shared identically across rich-text blocks, code blocks, selected non-text blocks, and the focus sink.
func (e *BlockEditor) handleMultiSelectionKey(c *ui.Context, key ui.Key, mods ui.Modifiers, props contracts.BlockEditorProps) bool {
	if len(e.selectedBlockIDs) == 0 {
		return false
	}
	if mods == ui.Shift {
		switch key {
		case ui.KeyUp, ui.KeyLeft:
			return e.extendMultiBlockSelection(-1)
		case ui.KeyDown, ui.KeyRight:
			return e.extendMultiBlockSelection(+1)
		}
	}
	if mods == 0 {
		switch key {
		case ui.KeyUp, ui.KeyLeft:
			return e.collapseMultiBlockSelection(false)
		case ui.KeyDown, ui.KeyRight, ui.KeyEnter:
			return e.collapseMultiBlockSelection(true)
		case ui.KeyBackspace, ui.KeyDelete:
			if !props.ReadOnly {
				return e.deleteSelectedBlocks(props)
			}
			return true
		case ui.KeyTab:
			return true
		case ui.KeyEscape:
			return e.handleEscape(props)
		}
	}
	if mods == ui.Shift && key == ui.KeyTab {
		return true
	}
	if mods == ui.Cmd && key == ui.KeyA {
		if !e.allSelectableUnitsSelected() {
			e.selectAllBlocks()
		}
		return true
	}
	if mods == ui.Cmd && key == ui.KeyC {
		e.copySelectedBlocks(c)
		return true
	}
	if !props.ReadOnly && mods == ui.Cmd && key == ui.KeyX {
		e.copySelectedBlocks(c)
		e.deleteSelectedBlocks(props)
		return true
	}
	if !props.ReadOnly && key == ui.KeyV {
		if mods == (ui.Cmd|ui.Shift) || mods == (ui.Cmd|ui.Shift|ui.Alt) {
			return e.pasteOverSelectedBlocks(c, true, props)
		}
		if mods == ui.Cmd {
			return e.pasteOverSelectedBlocks(c, false, props)
		}
	}
	if !props.ReadOnly && mods == ui.Cmd && key == ui.KeyD {
		return e.duplicateSelectedBlocks(props)
	}
	if !props.ReadOnly && mods == (ui.Cmd|ui.Shift) && key == ui.KeyUp {
		return e.moveSelectedBlocksByShortcut(-1, props)
	}
	if !props.ReadOnly && mods == (ui.Cmd|ui.Shift) && key == ui.KeyDown {
		return e.moveSelectedBlocksByShortcut(+1, props)
	}
	// Do not let single-block inline formatting shortcuts mutate only one block inside a multi-block selection.
	if mods == ui.Cmd && (key == ui.KeyB || key == ui.KeyI || key == ui.KeyU || key == ui.KeyE) {
		return true
	}
	if mods == (ui.Cmd|ui.Shift) && key == ui.KeyS {
		return true
	}
	return false
}

// --- Mouse Multi-Block Selection (Marquee Rubber-Band + Cross-Block Drag) ---

func (e *BlockEditor) recordSelectableRect(unitID string, winRect ui.Rect) {
	if unitID == "" || (winRect.W <= 0 && winRect.H <= 0) {
		return
	}
	if e.selectableRects == nil {
		e.selectableRects = make(map[string]ui.Rect, 32)
	}
	e.selectableRects[unitID] = ui.Rect{
		X: winRect.X - e.outerContentOrigin.X,
		Y: winRect.Y - e.outerContentOrigin.Y,
		W: winRect.W,
		H: winRect.H,
	}
}

func (e *BlockEditor) cancelMouseSelection() {
	e.mouseSel = mouseSelState{}
}

func (e *BlockEditor) canStartMouseSelection() bool {
	return e.draggingBlockID == "" &&
		e.pressedHandleBlockID == "" &&
		!e.tableResize.active &&
		!e.tableDrag.pressed &&
		!e.colDrag.active &&
		!e.hasActiveOverlay() &&
		e.focusedCaptionBlockID == ""
}

func (e *BlockEditor) armCrossBlockMouseDrag(unitID, pressBlockID string, ev ui.InputEvent) {
	if unitID == "" || pressBlockID == "" || ev.Button != 0 || ev.Clicks != 1 || ev.Mods != 0 || !e.canStartMouseSelection() {
		return
	}
	e.mouseSel = mouseSelState{
		active:       true,
		mode:         mouseSelCrossBlock,
		anchorUnitID: unitID,
		pressBlockID: pressBlockID,
	}
}

func (e *BlockEditor) autoScrollEdgeForMouseSel(c *ui.Context, scBounds ui.Rect, scPtrY float32) {
	if scBounds.H <= 64 {
		return
	}
	const edgeBand float32 = 28
	if scPtrY < edgeBand && e.scroll.Y > 0 {
		t := clampFloat32((edgeBand-scPtrY)/edgeBand, 0, 1)
		step := 8 + 10*t
		e.scroll.Y = max(0, e.scroll.Y-step)
		c.AnimationFrame()
	} else if scPtrY > scBounds.H-edgeBand && e.scroll.Y < e.scroll.MaxY {
		t := clampFloat32((scPtrY-(scBounds.H-edgeBand))/edgeBand, 0, 1)
		step := 8 + 10*t
		e.scroll.Y = min(e.scroll.MaxY, e.scroll.Y+step)
		c.AnimationFrame()
	}
}

func (e *BlockEditor) updateMarqueeSelection(c *ui.Context, scBounds ui.Rect, scPtrX, scPtrY float32) {
	if !e.mouseSel.active || e.mouseSel.mode != mouseSelMarquee {
		return
	}
	e.mouseSel.curContentX = scPtrX + e.scroll.X
	e.mouseSel.curContentY = scPtrY + e.scroll.Y
	dx := e.mouseSel.curContentX - e.mouseSel.startContentX
	dy := e.mouseSel.curContentY - e.mouseSel.startContentY
	if !e.mouseSel.movedPastThreshold && dx*dx+dy*dy >= 16 {
		e.mouseSel.movedPastThreshold = true
		e.collapseActiveIntraBlockSelection()
		e.selectedBlockID = ""
		e.requestMultiSelFocus = true
	}
	if !e.mouseSel.movedPastThreshold {
		return
	}
	e.autoScrollEdgeForMouseSel(c, scBounds, scPtrY)
	// Refresh content coordinates after any auto-scroll adjustment.
	e.mouseSel.curContentX = scPtrX + e.scroll.X
	e.mouseSel.curContentY = scPtrY + e.scroll.Y

	mx0 := min(e.mouseSel.startContentX, e.mouseSel.curContentX)
	my0 := min(e.mouseSel.startContentY, e.mouseSel.curContentY)
	mx1 := max(e.mouseSel.startContentX, e.mouseSel.curContentX)
	my1 := max(e.mouseSel.startContentY, e.mouseSel.curContentY)

	units := e.selectableUnits()
	minIdx, maxIdx := -1, -1
	for i, u := range units {
		r, ok := e.selectableRects[u.ID]
		if !ok || (r.W <= 0 && r.H <= 0) {
			continue
		}
		if r.X <= mx1 && r.X+r.W >= mx0 && r.Y <= my1 && r.Y+r.H >= my0 {
			if minIdx < 0 {
				minIdx = i
			}
			maxIdx = i
		}
	}
	if minIdx < 0 {
		clear(e.selectedBlockIDs)
		e.multiSelAnchorID = ""
		e.multiSelHeadID = ""
		return
	}
	// Preserve directional anchor/head so post-marquee Shift+Up/Down extends from the release edge.
	anchorIdx, headIdx := minIdx, maxIdx
	if e.mouseSel.curContentY < e.mouseSel.startContentY {
		anchorIdx, headIdx = maxIdx, minIdx
	}
	e.selectedBlockID = ""
	clear(e.selectedBlockIDs)
	for i := minIdx; i <= maxIdx; i++ {
		e.selectedBlockIDs[units[i].ID] = true
	}
	e.multiSelAnchorID = units[anchorIdx].ID
	e.multiSelHeadID = units[headIdx].ID
	e.toolbarDropdown = tbDropNone
	e.closeInlineMenus()
}

func (e *BlockEditor) targetUnitIndexForContentY(units []selectableUnit, contentY float32) (int, bool) {
	if len(units) == 0 {
		return -1, false
	}
	firstValid, lastValid := -1, -1
	for i, u := range units {
		r, ok := e.selectableRects[u.ID]
		if !ok || r.H <= 0 {
			continue
		}
		if firstValid < 0 {
			firstValid = i
		}
		lastValid = i
		if contentY >= r.Y && contentY <= r.Y+r.H {
			return i, true
		}
	}
	if firstValid < 0 {
		return -1, false
	}
	firstR := e.selectableRects[units[firstValid].ID]
	if contentY < firstR.Y {
		return firstValid, true
	}
	lastR := e.selectableRects[units[lastValid].ID]
	if contentY > lastR.Y+lastR.H {
		return lastValid, true
	}
	// Pointer sits in the small vertical gap between two blocks: pick nearest midpoint.
	bestIdx := firstValid
	bestDist := float32(1e9)
	for i, u := range units {
		r, ok := e.selectableRects[u.ID]
		if !ok || r.H <= 0 {
			continue
		}
		mid := r.Y + r.H*0.5
		d := contentY - mid
		if d < 0 {
			d = -d
		}
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return bestIdx, true
}

func (e *BlockEditor) updateCrossBlockDrag(c *ui.Context, scBounds ui.Rect, scPtrY float32) {
	if !e.mouseSel.active || e.mouseSel.mode != mouseSelCrossBlock {
		return
	}
	if !e.canStartMouseSelection() {
		e.cancelMouseSelection()
		return
	}
	curContentY := scPtrY + e.scroll.Y
	e.mouseSel.curContentY = curContentY

	anchorRect, hasAnchorRect := e.selectableRects[e.mouseSel.anchorUnitID]
	if !hasAnchorRect || anchorRect.H <= 0 {
		return
	}

	if !e.mouseSel.crossedBlock {
		// Stay completely passive inside anchor unit's vertical band (+4pt tolerance) before
		// building selectableUnits(), so normal intra-block text selection pays zero overhead.
		if curContentY >= anchorRect.Y-4 && curContentY <= anchorRect.Y+anchorRect.H+4 {
			return
		}
	}

	units := e.selectableUnits()
	if len(units) < 2 {
		return
	}
	anchorIdx := -1
	for i := range units {
		if units[i].ID == e.mouseSel.anchorUnitID {
			anchorIdx = i
			break
		}
	}
	if anchorIdx < 0 {
		return
	}

	if !e.mouseSel.crossedBlock {
		targetIdx, okT := e.targetUnitIndexForContentY(units, curContentY)
		// Require an actual different unit in the drag direction so dragging slightly past the
		// top of the first block or bottom of the last block stays intra-block!
		if !okT || targetIdx == anchorIdx {
			return
		}
		e.mouseSel.crossedBlock = true
		e.collapseActiveIntraBlockSelection()
		e.requestMultiSelFocus = true
		e.setMultiBlockRange(e.mouseSel.anchorUnitID, units[targetIdx].ID)
		return
	}

	if c != nil {
		e.autoScrollEdgeForMouseSel(c, scBounds, scPtrY)
		curContentY = scPtrY + e.scroll.Y
		e.mouseSel.curContentY = curContentY
	}
	if targetIdx, okT := e.targetUnitIndexForContentY(units, curContentY); okT {
		e.setMultiBlockRange(e.mouseSel.anchorUnitID, units[targetIdx].ID)
	}
}

func (e *BlockEditor) finishCrossBlockDrag(canceled bool) {
	if !e.mouseSel.active || e.mouseSel.mode != mouseSelCrossBlock {
		return
	}
	wasCrossed := e.mouseSel.crossedBlock
	if wasCrossed {
		e.collapseActiveIntraBlockSelection()
	}
	e.mouseSel = mouseSelState{}
	if canceled && wasCrossed {
		e.clearMultiBlockSelection()
		e.invalidate()
		return
	}
	if wasCrossed && len(e.selectedBlockIDs) > 0 {
		e.requestMultiSelFocus = true
		e.invalidate()
	}
}

func (e *BlockEditor) paintMarqueeOverlay(pt *ui.Painter, scViewport ui.Rect) {
	if !e.mouseSel.active || e.mouseSel.mode != mouseSelMarquee || !e.mouseSel.movedPastThreshold {
		return
	}
	x0 := scViewport.X + min(e.mouseSel.startContentX, e.mouseSel.curContentX) - e.scroll.X
	y0 := scViewport.Y + min(e.mouseSel.startContentY, e.mouseSel.curContentY) - e.scroll.Y
	x1 := scViewport.X + max(e.mouseSel.startContentX, e.mouseSel.curContentX) - e.scroll.X
	y1 := scViewport.Y + max(e.mouseSel.startContentY, e.mouseSel.curContentY) - e.scroll.Y
	w := x1 - x0
	h := y1 - y0
	if w < 1 && h < 1 {
		return
	}
	fillCol := design.Alpha(design.ColorBrandAccent(), 0.10)
	strokeCol := design.Alpha(design.ColorBrandAccent(), 0.45)
	pt.Clip(scViewport, 0, func() {
		r := ui.Rect{X: x0, Y: y0, W: max(1, w), H: max(1, h)}
		pt.Fill(r, fillCol, 3)
		pt.Stroke(r, strokeCol, 3, 1)
	})
}

// runeOffsetToUTF16Offset converts a rune index into s into the UTF-16 code unit offset
// used by ui.TextLayout.Lines() (accurate for BMP CJK and non-BMP emoji surrogate pairs).
func runeOffsetToUTF16Offset(s string, runeOff int) int {
	if runeOff <= 0 {
		return 0
	}
	u16 := 0
	seen := 0
	for _, r := range s {
		if seen >= runeOff {
			break
		}
		if r > 0xFFFF {
			u16 += len(utf16.Encode([]rune{r}))
		} else {
			u16++
		}
		seen++
	}
	return u16
}

// isCaretOnVisualLineEdge reports whether the active caret in st lies on the first visual
// line (wantFirst == true) or last visual line (wantFirst == false) of blk.
// Uses painted CaretRect()/ContentHeight() when available and UTF-16-accurate TextLayout fallback otherwise.
func (e *BlockEditor) isCaretOnVisualLineEdge(blk *BlockNode, st *blockRichState, caret int, wantFirst bool, props contracts.BlockEditorProps) bool {
	if st == nil || st.doc == nil {
		return true
	}
	total := st.doc.Text().Len()
	if wantFirst && caret <= 0 {
		return true
	}
	if !wantFirst && caret >= total {
		return true
	}

	// Primary accurate geometry path (handles wrapped lines, inline math, pills, and CJK identically to paint).
	if cr, okR := st.doc.CaretRect(); okR && cr.H > 0 {
		if wantFirst {
			return cr.Y < cr.H*0.5
		}
		if ch, okH := st.doc.ContentHeight(); okH && ch > 0 {
			return cr.Y+cr.H >= ch-cr.H*0.5
		}
	}

	// Fallback before first paint or in headless unit tests.
	plain := st.doc.Text().String()
	loc, _ := e.doc.FindBlock(blk.ID)
	font := e.blockSelectionFont(blk, loc, props)
	if e.focusedAnchorBounds.W > 16 {
		tl := ui.ShapeText(plain, font, e.focusedAnchorBounds.W)
		if tl != nil {
			lines := tl.Lines()
			if len(lines) <= 1 {
				return true
			}
			u16 := runeOffsetToUTF16Offset(plain, caret)
			if wantFirst {
				return u16 <= lines[0].End
			}
			return u16 >= lines[len(lines)-1].Start
		}
	}

	byteOff := min(len(plain), runeOffsetToByteOffset(plain, caret))
	if wantFirst {
		return !strings.ContainsRune(plain[:byteOff], '\n')
	}
	return !strings.ContainsRune(plain[byteOff:], '\n')
}

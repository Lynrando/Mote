package editor

import (
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/ui/contracts"
)

// topLevelBlockForID maps any block ID (top-level or nested inside a list, quote, callout,
// toggle, table, or column) to its owning top-level block ID and index in e.doc.Blocks.
func (e *BlockEditor) topLevelBlockForID(id string) (topID string, idx int, ok bool) {
	if e.doc == nil || id == "" {
		return "", -1, false
	}
	for i, b := range e.doc.Blocks {
		if b != nil && b.ID == id {
			return b.ID, i, true
		}
	}
	loc, found := e.doc.FindBlock(id)
	if !found || loc.Block == nil {
		return "", -1, false
	}
	cur := loc
	for cur.Parent != nil {
		parentLoc, okP := e.doc.FindBlock(cur.Parent.ID)
		if !okP || parentLoc.Block == nil {
			break
		}
		cur = parentLoc
	}
	if cur.Block == nil {
		return "", -1, false
	}
	for i, b := range e.doc.Blocks {
		if b != nil && b.ID == cur.Block.ID {
			return b.ID, i, true
		}
	}
	return "", -1, false
}

// selectedTopLevelBounds returns the first and last indices in e.doc.Blocks currently
// present in e.selectedBlockIDs.
func (e *BlockEditor) selectedTopLevelBounds() (firstIdx, lastIdx int, ok bool) {
	firstIdx, lastIdx = -1, -1
	if e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return -1, -1, false
	}
	for i, b := range e.doc.Blocks {
		if b != nil && e.selectedBlockIDs[b.ID] {
			if firstIdx < 0 {
				firstIdx = i
			}
			lastIdx = i
		}
	}
	return firstIdx, lastIdx, firstIdx >= 0
}

// setMultiBlockRange selects the inclusive top-level block range [anchor..head]
// and records anchor/head so subsequent Shift+Arrow presses extend or shrink cleanly.
func (e *BlockEditor) setMultiBlockRange(anchorID, headID string) bool {
	if e.doc == nil || len(e.doc.Blocks) == 0 {
		return false
	}
	aTop, aIdx, okA := e.topLevelBlockForID(anchorID)
	hTop, hIdx, okH := e.topLevelBlockForID(headID)
	if !okA || !okH {
		return false
	}
	lo, hi := min(aIdx, hIdx), max(aIdx, hIdx)
	e.selectedBlockID = ""
	clear(e.selectedBlockIDs)
	for i := lo; i <= hi; i++ {
		if b := e.doc.Blocks[i]; b != nil {
			e.selectedBlockIDs[b.ID] = true
		}
	}
	e.multiSelAnchorID = aTop
	e.multiSelHeadID = hTop
	e.scrollNearestBlockID = hTop
	e.toolbarDropdown = tbDropNone
	e.closeInlineMenus()
	e.invalidate()
	return true
}

// startMultiBlockSelectionFrom promotes single-block focus/selection on blkID into a
// two-block range [curTop, curTop+delta]. Returns false at document boundaries so the
// active text editor can finish intra-block selection cleanly.
func (e *BlockEditor) startMultiBlockSelectionFrom(blkID string, delta int) bool {
	if e.doc == nil || delta == 0 {
		return false
	}
	topID, idx, ok := e.topLevelBlockForID(blkID)
	if !ok {
		return false
	}
	nextIdx := idx + delta
	if nextIdx < 0 || nextIdx >= len(e.doc.Blocks) || e.doc.Blocks[nextIdx] == nil {
		return false
	}
	return e.setMultiBlockRange(topID, e.doc.Blocks[nextIdx].ID)
}

// extendMultiBlockSelection moves the active multi-block selection head by delta (-1 or +1),
// extending away from anchor or shrinking back toward anchor.
func (e *BlockEditor) extendMultiBlockSelection(delta int) bool {
	if e.doc == nil || len(e.selectedBlockIDs) == 0 || delta == 0 {
		return false
	}
	anchorID := e.multiSelAnchorID
	headID := e.multiSelHeadID
	if anchorID == "" || headID == "" {
		firstIdx, lastIdx, ok := e.selectedTopLevelBounds()
		if !ok {
			return false
		}
		if delta < 0 {
			anchorID = e.doc.Blocks[lastIdx].ID
			headID = e.doc.Blocks[firstIdx].ID
		} else {
			anchorID = e.doc.Blocks[firstIdx].ID
			headID = e.doc.Blocks[lastIdx].ID
		}
	}
	_, hIdx, okH := e.topLevelBlockForID(headID)
	if !okH {
		return false
	}
	nextIdx := clampInt(hIdx+delta, 0, len(e.doc.Blocks)-1)
	if e.doc.Blocks[nextIdx] == nil {
		return false
	}
	return e.setMultiBlockRange(anchorID, e.doc.Blocks[nextIdx].ID)
}

// collapseMultiBlockSelection clears multi-block selection and places the caret at the
// start of the first selected block (toEnd == false) or the end of the last selected block (toEnd == true).
func (e *BlockEditor) collapseMultiBlockSelection(toEnd bool) bool {
	firstIdx, lastIdx, ok := e.selectedTopLevelBounds()
	e.clearMultiBlockSelection()
	if !ok || e.doc == nil {
		return false
	}
	targetIdx := firstIdx
	if toEnd {
		targetIdx = lastIdx
	}
	if targetIdx < 0 || targetIdx >= len(e.doc.Blocks) || e.doc.Blocks[targetIdx] == nil {
		return false
	}
	e.focusBlockWithCaret(e.doc.Blocks[targetIdx], toEnd)
	return true
}

// moveSelectedBlocksByShortcut shifts all selected top-level blocks up (delta < 0) or
// down (delta > 0) by one position in a single atomic undo step, preserving selection.
func (e *BlockEditor) moveSelectedBlocksByShortcut(delta int, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || len(e.selectedBlockIDs) == 0 || delta == 0 {
		return false
	}
	blocks := e.doc.Blocks
	if len(blocks) < 2 {
		return true
	}
	// Check whether any selected block can actually move in the requested direction.
	if delta < 0 && blocks[0] != nil && e.selectedBlockIDs[blocks[0].ID] {
		return true
	}
	if delta > 0 && blocks[len(blocks)-1] != nil && e.selectedBlockIDs[blocks[len(blocks)-1].ID] {
		return true
	}

	selSnap := make(map[string]bool, len(e.selectedBlockIDs))
	for id := range e.selectedBlockIDs {
		selSnap[id] = true
	}
	anchorSnap := e.multiSelAnchorID
	headSnap := e.multiSelHeadID

	changed := e.mutateStructural(props, func() bool {
		moved := false
		if delta < 0 {
			for i := 1; i < len(e.doc.Blocks); i++ {
				cur := e.doc.Blocks[i]
				prev := e.doc.Blocks[i-1]
				if cur != nil && selSnap[cur.ID] && (prev == nil || !selSnap[prev.ID]) {
					e.doc.Blocks[i-1], e.doc.Blocks[i] = cur, prev
					moved = true
				}
			}
		} else {
			for i := len(e.doc.Blocks) - 2; i >= 0; i-- {
				cur := e.doc.Blocks[i]
				next := e.doc.Blocks[i+1]
				if cur != nil && selSnap[cur.ID] && (next == nil || !selSnap[next.ID]) {
					e.doc.Blocks[i+1], e.doc.Blocks[i] = cur, next
					moved = true
				}
			}
		}
		return moved
	})
	if changed {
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
	return true
}

// duplicateSelectedBlocks clones every selected top-level block with fresh IDs immediately
// after the last selected block in a single undo step, then selects the duplicated range.
func (e *BlockEditor) duplicateSelectedBlocks(props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return false
	}
	var dups []*BlockNode
	lastIdx := -1
	changed := e.mutateStructural(props, func() bool {
		for i, b := range e.doc.Blocks {
			if b != nil && e.selectedBlockIDs[b.ID] {
				dups = append(dups, b.CloneWithNewIDs())
				lastIdx = i
			}
		}
		if len(dups) == 0 || lastIdx < 0 {
			return false
		}
		e.doc.Blocks = slices.Insert(e.doc.Blocks, lastIdx+1, dups...)
		return true
	})
	if !changed || len(dups) == 0 {
		return false
	}
	e.selectedBlockID = ""
	clear(e.selectedBlockIDs)
	for _, d := range dups {
		e.selectedBlockIDs[d.ID] = true
	}
	e.multiSelAnchorID = dups[0].ID
	e.multiSelHeadID = dups[len(dups)-1].ID
	e.scrollNearestBlockID = e.multiSelHeadID
	e.invalidate()
	return true
}

// replaceSelectedBlocksWithText replaces all selected top-level blocks with a single new
// paragraph containing text in one atomic undo step.
func (e *BlockEditor) replaceSelectedBlocksWithText(text string, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return false
	}
	var newP *BlockNode
	changed := e.mutateStructural(props, func() bool {
		insertAt := -1
		var kept []*BlockNode
		for _, b := range e.doc.Blocks {
			if b == nil {
				continue
			}
			if e.selectedBlockIDs[b.ID] {
				if insertAt < 0 {
					insertAt = len(kept)
				}
				e.deleteSubtreeStates(b)
				continue
			}
			kept = append(kept, b)
		}
		if insertAt < 0 {
			return false
		}
		newP = NewParagraphBlock("")
		newP.Inlines = plainTextToInlines(text)
		e.doc.Blocks = slices.Insert(kept, insertAt, newP)
		return true
	})
	if !changed || newP == nil {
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
// shared identically across rich-text blocks, code blocks, and selected non-text blocks.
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
		if e.doc != nil && len(e.selectedBlockIDs) < len(e.doc.Blocks) {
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

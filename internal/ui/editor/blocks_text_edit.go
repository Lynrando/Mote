package editor

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func (e *BlockEditor) pasteStructuredBlocks(blk *BlockNode, st *blockRichState, pasted []*BlockNode, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || blk == nil || st == nil || len(pasted) == 0 {
		return false
	}
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return false
	}
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	full := st.doc.Text()
	if st.doc.Version() != st.syncedVer {
		blk.Inlines = RichTextToInlines(full, st.reg)
	}
	before := e.snapshotBeforeArbitraryMutation()
	leftInlines := RichTextToInlines(full.Slice(0, lo), st.reg)
	rightInlines := RichTextToInlines(full.Slice(hi, full.Len()), st.reg)

	// If pasting inside a listItem / taskItem, unwrap that item into a paragraph first so multi-block
	// Markdown (headings, code blocks, tables, lists) inserts cleanly at the parent block list level.
	targetBlk := blk
	targetLoc := loc
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0 {
		if unwrappedID, did := e.doc.ConvertBlock(blk.ID, "paragraph"); did {
			if uLoc, okU := e.doc.FindBlock(unwrappedID); okU && uLoc.List != nil {
				targetBlk = uLoc.Block
				targetLoc = uLoc
			}
		}
	} else if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") && loc.Parent != nil {
		targetBlk.Inlines = leftInlines
		e.rebuildRichStateFromAST(targetBlk, lo)
		insertAfter := loc.Parent.ID
		for _, pb := range pasted {
			e.doc.InsertBlockAfter(insertAfter, pb)
			insertAfter = pb.ID
		}
		if len(rightInlines) > 0 {
			tailP := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: rightInlines}
			e.doc.InsertBlockAfter(insertAfter, tailP)
		}
		lastPasted := pasted[len(pasted)-1]
		e.focusEndOfPastedBlock(lastPasted, props)
		e.history.PushOwned(before, blk.ID, a, z, "", e.now())
		if e.find.open {
			e.recomputeFindMatches()
		}
		e.closeInlineMenus()
		e.emitChange(props)
		e.invalidate()
		return true
	}

	var replacements []*BlockNode
	if !(targetBlk.Type == "paragraph" && len(leftInlines) == 0) {
		headCopy := targetBlk.Clone()
		headCopy.Inlines = leftInlines
		replacements = append(replacements, headCopy)
	}
	replacements = append(replacements, pasted...)
	if len(rightInlines) > 0 {
		replacements = append(replacements, &BlockNode{
			ID:      nextBlockID(),
			Type:    "paragraph",
			Inlines: rightInlines,
		})
	}
	delete(e.richStates, blk.ID)
	delete(e.richStates, targetBlk.ID)
	*targetLoc.List = slices.Replace(*targetLoc.List, targetLoc.Index, targetLoc.Index+1, replacements...)

	lastPasted := pasted[len(pasted)-1]
	e.focusEndOfPastedBlock(lastPasted, props)
	e.history.PushOwned(before, blk.ID, a, z, "", e.now())
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.closeInlineMenus()
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) focusEndOfPastedBlock(lastPasted *BlockNode, props contracts.BlockEditorProps) {
	if lastPasted == nil {
		return
	}
	if lastTarget := lastInlineBearingBlock(lastPasted); lastTarget != nil {
		if lastTarget.Type == "codeBlock" {
			cs := e.getOrSyncCodeState(lastTarget, props.ReadOnly)
			end := cs.edState.Buffer.Len()
			cs.edState.Select(end, end)
			e.focusedBlockID = lastTarget.ID
			e.requestFocusBlockID = lastTarget.ID
			return
		}
		endRunes := inlinesRichRuneLen(lastTarget.Inlines)
		e.rebuildRichStateFromAST(lastTarget, endRunes)
		e.focusedBlockID = lastTarget.ID
		e.requestFocusBlockID = lastTarget.ID
		if tLoc, okT := e.doc.FindBlock(lastTarget.ID); okT {
			if tbl, rI, cI, inT := EnclosingTableCell(tLoc); inT {
				e.focusedTableID = tbl.ID
				e.focusedTableRow = rI
				e.focusedTableCol = cI
			}
		}
		return
	}
	e.focusBlockWithCaret(lastPasted, true)
}

func (e *BlockEditor) handleRichBlockKey(c *ui.Context, blk *BlockNode, st *blockRichState, key ui.Key, mods ui.Modifiers, props contracts.BlockEditorProps) bool {
	if blk != nil && st != nil && st.doc != nil && st.doc.Version() != st.syncedVer {
		e.markRichBlockDirty(blk.ID)
	}
	if e.slashMenu.open && e.slashMenu.blockID == blk.ID {
		if e.handleSlashMenuKeyWithContext(c, key, props) {
			return true
		}
	}
	if e.linkMenu.open && e.linkMenu.blockID == blk.ID {
		if e.handleNoteLinkMenuKey(key, props) {
			return true
		}
	}

	if mods == ui.Cmd && key == ui.KeyF {
		e.OpenFindReplace(false)
		return true
	}
	if mods == (ui.Cmd|ui.Alt) && key == ui.KeyF {
		e.OpenFindReplace(true)
		return true
	}
	if isUndoKey(key, mods) {
		if !props.ReadOnly {
			e.Undo()
		}
		return true
	}
	if isRedoKey(key, mods) {
		if !props.ReadOnly {
			e.Redo()
		}
		return true
	}

	// Multi-block selection shortcuts (Shift+Arrows extend/shrink, Arrows collapse, Backspace/Delete, ⌘C/X/V/D/A, ⌘⇧↑/↓)
	if len(e.selectedBlockIDs) > 0 {
		if e.handleMultiSelectionKey(c, key, mods, props) {
			return true
		}
	}

	// Progressive ⌘+A:
	// 1st press selects all text [0..n] in the current block (when n > 0 and not already fully selected);
	// 2nd press (or 1st press on an empty block) selects all top-level blocks in the document!
	if mods == ui.Cmd && key == ui.KeyA {
		a, z := st.doc.Selection()
		lo, hi := min(a, z), max(a, z)
		n := st.doc.Text().Len()
		if n > 0 && !(lo == 0 && hi == n) {
			return false
		}
		e.selectAllBlocks()
		return true
	}

	if mods == ui.Cmd && key == ui.KeyEnter {
		if props.OnSubmitShortcut != nil {
			props.OnSubmitShortcut()
			return true
		}
		if !props.ReadOnly {
			if loc, ok := e.doc.FindBlock(blk.ID); ok {
				if tbl, _, _, inTbl := EnclosingTableCell(loc); inTbl {
					var newP *BlockNode
					e.mutateStructural(props, func() bool {
						blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
						st.syncedVer = st.doc.Version()
						newP = NewParagraphBlock("")
						e.doc.InsertBlockAfter(tbl.ID, newP)
						return true
					})
					if newP != nil {
						e.rebuildRichStateFromAST(newP, 0)
						e.focusedBlockID = newP.ID
						e.requestFocusBlockID = newP.ID
						e.invalidate()
					}
					return true
				}
				if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") &&
					loc.Parent != nil && (loc.Parent.Type == "toggleBlock" || loc.Parent.Type == "toggleHeading") {
					toggle := loc.Parent
					a, z := st.doc.Selection()
					e.mutateStructural(props, func() bool {
						blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
						st.syncedVer = st.doc.Version()
						toggle.SetToggleOpen(!toggle.IsToggleOpen())
						return true
					})
					st.doc.SetSelection(a, z)
					e.focusedBlockID = blk.ID
					e.requestFocusBlockID = blk.ID
					return true
				}
				if loc.Parent != nil && loc.Parent.Type == "taskItem" {
					taskItem := loc.Parent
					a, z := st.doc.Selection()
					e.mutateStructural(props, func() bool {
						blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
						st.syncedVer = st.doc.Version()
						taskItem.SetAttr("checked", !taskItem.AttrBool("checked", false))
						return true
					})
					st.doc.SetSelection(a, z)
					e.focusedBlockID = blk.ID
					e.requestFocusBlockID = blk.ID
					return true
				}
			}
		}
	}

	if key == ui.KeyEscape {
		return e.handleEscape(props)
	}

	// Shift+Arrow boundary promotion into multi-block selection (even in ReadOnly mode so
	// users can Shift-select and copy multiple blocks cleanly).
	if mods == ui.Shift && (key == ui.KeyUp || key == ui.KeyDown || key == ui.KeyLeft || key == ui.KeyRight) {
		_, z := st.doc.Selection()
		total := st.doc.Text().Len()
		switch key {
		case ui.KeyUp:
			if e.isCaretOnVisualLineEdge(blk, st, z, true, props) {
				if e.startMultiBlockSelectionFrom(blk.ID, -1) {
					return true
				}
			}
		case ui.KeyDown:
			if e.isCaretOnVisualLineEdge(blk, st, z, false, props) {
				if e.startMultiBlockSelectionFrom(blk.ID, +1) {
					return true
				}
			}
		case ui.KeyLeft:
			if z <= 0 {
				if e.startMultiBlockSelectionFrom(blk.ID, -1) {
					return true
				}
			}
		case ui.KeyRight:
			if z >= total {
				if e.startMultiBlockSelectionFrom(blk.ID, +1) {
					return true
				}
			}
		}
	}

	if props.ReadOnly {
		return false
	}

	// Block-level shortcuts (⌘D duplicate, ⌘⇧↑ / ⌘⇧↓ reorder)
	if mods == ui.Cmd && key == ui.KeyD {
		return e.duplicateBlockByID(blk.ID, false, props)
	}
	if mods == (ui.Cmd|ui.Shift) && key == ui.KeyUp {
		return e.moveBlockByShortcut(blk.ID, -1, false, props)
	}
	if mods == (ui.Cmd|ui.Shift) && key == ui.KeyDown {
		return e.moveBlockByShortcut(blk.ID, +1, false, props)
	}

	// Paste shortcuts (⌘V = smart Markdown paste, ⌘⇧V / ⌘⇧⌥V = raw plain-text paste).
	// Handled here as well as OnCommand so keyboard-driven paste never bypasses OnCommand on
	// platforms or test harnesses where richtext.view.key handles KeyV directly.
	if key == ui.KeyV {
		if mods == (ui.Cmd|ui.Shift) || mods == (ui.Cmd|ui.Shift|ui.Alt) {
			return e.handleRichBlockPaste(c, blk, st, true, props)
		}
		if mods == ui.Cmd {
			return e.handleRichBlockPaste(c, blk, st, false, props)
		}
	}

	e.markTypingHideHandles()

	// Inline formatting & equation shortcuts (⌘E, ⌘⇧S, ⌘⇧E)
	if mods == ui.Cmd && key == ui.KeyE {
		a, z := st.doc.Selection()
		if a != z {
			hadComment := blockHasAnyCommentMark(blk)
			before, w, overhead := e.cowForkBlock(blk.ID)
			if w != nil {
				blk = w
			}
			if before == nil {
				before = e.snapshotBeforeArbitraryMutation()
			}
			st.doc.ToggleCode()
			blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
			st.syncedVer = st.doc.Version()
			e.history.PushOwnedBytes(before, blk.ID, a, z, "", e.now(), overhead+estimateBlockShallowBytes(blk))
			e.emitInlineTypingChange(blk, hadComment, props)
			e.invalidate()
		}
		return true
	}
	if mods == (ui.Cmd|ui.Shift) && key == ui.KeyS {
		a, z := st.doc.Selection()
		if a != z {
			hadComment := blockHasAnyCommentMark(blk)
			before, w, overhead := e.cowForkBlock(blk.ID)
			if w != nil {
				blk = w
			}
			if before == nil {
				before = e.snapshotBeforeArbitraryMutation()
			}
			st.doc.ToggleStrikethrough()
			blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
			st.syncedVer = st.doc.Version()
			e.history.PushOwnedBytes(before, blk.ID, a, z, "", e.now(), overhead+estimateBlockShallowBytes(blk))
			e.emitInlineTypingChange(blk, hadComment, props)
			e.invalidate()
		}
		return true
	}
	if mods == (ui.Cmd|ui.Shift) && key == ui.KeyE {
		e.toolbarDropdown = tbDropNone
		e.convertSelectionToInlineMath(blk, st, props)
		return true
	}
	if mods == (ui.Cmd|ui.Shift) && key == ui.KeyM {
		if props.DisableComments {
			return false
		}
		var loc *BlockLocation
		if foundLoc, ok := e.doc.FindBlock(blk.ID); ok {
			loc = foundLoc
		}
		e.handleCommentShortcutInBlock(blk, loc, st, props)
		return true
	}

	// Tab & Shift+Tab: table cell navigation (with auto row append at final cell) or indent / outdent!
	if key == ui.KeyTab && mods == 0 {
		if loc, ok := e.doc.FindBlock(blk.ID); ok {
			if tbl, rIdx, cIdx, inTbl := EnclosingTableCell(loc); inTbl {
				e.flushPendingEditsToHistory(true)
				numRows := len(tbl.Children)
				numCols := len(tbl.Children[rIdx].Children)
				if cIdx+1 < numCols {
					e.focusTableCell(tbl, rIdx, cIdx+1, true)
					return true
				}
				if rIdx+1 < numRows {
					e.focusTableCell(tbl, rIdx+1, 0, true)
					return true
				}
				var newRowIdx int
				e.mutateStructural(props, func() bool {
					AddTableRow(tbl)
					newRowIdx = len(tbl.Children) - 1
					return true
				})
				e.focusTableCell(tbl, newRowIdx, 0, false)
				return true
			}
		}
		return e.handleTabIndent(blk, st, props)
	}
	if key == ui.KeyTab && mods == ui.Shift {
		if loc, ok := e.doc.FindBlock(blk.ID); ok {
			if tbl, rIdx, cIdx, inTbl := EnclosingTableCell(loc); inTbl {
				e.flushPendingEditsToHistory(true)
				if cIdx > 0 {
					e.focusTableCell(tbl, rIdx, cIdx-1, true)
					return true
				}
				if rIdx > 0 {
					prevCols := len(tbl.Children[rIdx-1].Children)
					e.focusTableCell(tbl, rIdx-1, max(0, prevCols-1), true)
					return true
				}
				return true
			}
		}
		return e.handleShiftTabOutdent(blk, st, props)
	}

	if key == ui.KeyEnter && mods == 0 {
		e.splitRichBlockAtCaret(blk, st, props)
		return true
	}

	if key == ui.KeyBackspace && mods == 0 {
		if e.selectedBlockID != "" {
			return e.deleteSelectedBlock(props)
		}
		a, z := st.doc.Selection()
		if a == 0 && z == 0 {
			return e.handleBackspaceAtStart(blk, props)
		}
		if e.handleAtomicNoteLinkDelete(blk, st, true, props) {
			return true
		}
	}

	if key == ui.KeyDelete && mods == 0 {
		if e.selectedBlockID != "" {
			return e.deleteSelectedBlock(props)
		}
		a, z := st.doc.Selection()
		end := st.doc.Text().Len()
		if a == end && z == end {
			return e.handleDeleteAtEnd(blk, props)
		}
		if e.handleAtomicNoteLinkDelete(blk, st, false, props) {
			return true
		}
	}

	if (key == ui.KeyUp || key == ui.KeyDown) && mods == 0 {
		return e.handleUpDownCrossBlock(blk, st, key, props)
	}

	if (key == ui.KeyLeft || key == ui.KeyRight) && mods == 0 {
		if e.handleAtomicNoteLinkArrow(st, key) {
			return true
		}
		return e.handleLeftRightCrossBlock(blk, st, key)
	}

	return false
}

func (e *BlockEditor) handleRichBlockCommand(c *ui.Context, blk *BlockNode, st *blockRichState, name string, props contracts.BlockEditorProps) bool {
	switch name {
	case "undo":
		if !props.ReadOnly {
			e.Undo()
		}
		return true
	case "redo":
		if !props.ReadOnly {
			e.Redo()
		}
		return true
	case "selectAll":
		if len(e.selectedBlockIDs) > 0 {
			if !e.allSelectableUnitsSelected() {
				e.selectAllBlocks()
			}
			return true
		}
		if st != nil && st.doc != nil {
			a, z := st.doc.Selection()
			lo, hi := min(a, z), max(a, z)
			n := st.doc.Text().Len()
			if n > 0 && !(lo == 0 && hi == n) {
				return false
			}
		}
		e.selectAllBlocks()
		return true
	case "copy":
		if len(e.selectedBlockIDs) > 0 {
			e.copySelectedBlocks(c)
			return true
		}
		return false
	case "cut":
		if len(e.selectedBlockIDs) > 0 && !props.ReadOnly {
			if e.copySelectedBlocks(c) {
				e.deleteSelectedBlocks(props)
			}
			return true
		}
		return false
	case "paste":
		return e.handleRichBlockPaste(c, blk, st, false, props)
	case "pasteAndMatchStyle":
		return e.handleRichBlockPaste(c, blk, st, true, props)
	}
	return false
}

func readPlainClipboardTextFrom(svc ui.Services, data transfer.Data) string {
	if s := svc.ReadClipboard(); s != "" {
		return s
	}
	if b, err := data.Read(transfer.Text); err == nil && len(b) > 0 {
		return string(b)
	}
	return ""
}

func (e *BlockEditor) pasteImageResolver() tiptap.ImageResolver {
	if e.deps.OnFetchExternalImage == nil {
		return nil
	}
	return func(rawTarget, alt string) *tiptap.ImageNodeAttrs {
		target := strings.TrimSpace(rawTarget)
		low := strings.ToLower(target)
		if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
			return nil
		}
		uploaded, err := e.deps.OnFetchExternalImage(target)
		if err != nil || uploaded == nil || strings.TrimSpace(uploaded.SHA256) == "" {
			return nil
		}
		return &tiptap.ImageNodeAttrs{
			SHA256:  uploaded.SHA256,
			Caption: alt,
			Width:   uploaded.Width,
			Height:  uploaded.Height,
		}
	}
}

func (e *BlockEditor) handleRichBlockPaste(c *ui.Context, blk *BlockNode, st *blockRichState, plainOnly bool, props contracts.BlockEditorProps) bool {
	if props.ReadOnly {
		return true
	}
	if len(e.selectedBlockIDs) > 0 {
		return e.pasteOverSelectedBlocks(c, plainOnly, props)
	}
	svc := c.Services()
	if plainOnly {
		data := svc.ReadClipboardData(transfer.Text)
		rawClip := readPlainClipboardTextFrom(svc, data)
		return e.pastePlainTextInBlock(blk, st, rawClip, props)
	}

	data := svc.ReadClipboardData(transfer.PNG, transfer.Markdown, richtext.Format, transfer.Text)
	if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 && e.deps.OnUploadBlob != nil {
		uploaded, upErr := e.deps.OnUploadBlob("pasted-image.png", "image/png", pngBytes)
		if upErr != nil {
			e.notifyToast("error", "Failed to upload image", upErr.Error())
			return true
		}
		if uploaded != nil {
			e.mutateStructural(props, func() bool {
				imgBlk := NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, "")
				e.doc.InsertBlockAfter(blk.ID, imgBlk)
				return true
			})
			return true
		}
	}

	rawClip := ""
	explicitMarkdown := false
	if mdBytes, err := data.Read(transfer.Markdown); err == nil && len(mdBytes) > 0 {
		rawClip = string(mdBytes)
		explicitMarkdown = true
	} else {
		rawClip = readPlainClipboardTextFrom(svc, data)
	}

	if !explicitMarkdown {
		// Preserve lossless in-app rich-text copies (colors, highlights, noteLinks, inlineMath)
		// when the clipboard carries styled mygo/ui/richtext runs.
		if rtBytes, err := data.Read(richtext.Format); err == nil && hasStyledRichClipboard(rtBytes) {
			return false
		}
		clipText := strings.TrimSpace(rawClip)
		if looksLikeExternalImageURL(clipText) && e.deps.OnFetchExternalImage != nil {
			if uploaded, err := e.deps.OnFetchExternalImage(clipText); err == nil && uploaded != nil {
				e.mutateStructural(props, func() bool {
					imgBlk := NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, "")
					e.doc.InsertBlockAfter(blk.ID, imgBlk)
					return true
				})
				return true
			}
		}
		// Smart URL Paste: single http(s) URL wraps selected text as a link, or inserts a clickable link when collapsed.
		if st != nil && clipText != "" && !strings.ContainsAny(clipText, " \t\r\n") && looksLikeLinkURL(clipText) {
			a, z := st.doc.Selection()
			lo, hi := min(a, z), max(a, z)
			if lo != hi {
				full := st.doc.Text()
				if st.doc.Version() != st.syncedVer {
					blk.Inlines = RichTextToInlines(full, st.reg)
				}
				before := e.snapshotBeforeArbitraryMutation()
				leftInlines := RichTextToInlines(full.Slice(0, lo), st.reg)
				midInlines := RichTextToInlines(full.Slice(lo, hi), st.reg)
				rightInlines := RichTextToInlines(full.Slice(hi, full.Len()), st.reg)
				for i := range midInlines {
					if midInlines[i].Type == "text" {
						midInlines[i].Marks = setLinkMark(midInlines[i].Marks, clipText)
					}
				}
				blk.Inlines = mergeInlineNodes(leftInlines, midInlines, rightInlines)
				e.rebuildRichStateFromAST(blk, hi)
				if nextSt, okSt := e.richStates[blk.ID]; okSt && nextSt != nil && nextSt.doc != nil {
					nextSt.doc.SetTypingAttributes(richtext.Attributes{})
				}
				e.focusedBlockID = blk.ID
				e.requestFocusBlockID = blk.ID
				e.history.PushOwned(before, blk.ID, a, z, "", e.now())
				if e.find.open {
					e.recomputeFindMatches()
				}
				e.closeInlineMenus()
				e.emitChange(props)
				e.invalidate()
				return true
			}
			linkNode := []InlineNode{{
				Type:  "text",
				Text:  clipText,
				Marks: []Mark{{Type: "link", Attrs: map[string]any{"href": clipText}}},
			}}
			return e.pasteInlineNodes(blk, st, linkNode, props)
		}
	}

	if st == nil || strings.TrimSpace(rawClip) == "" {
		return false
	}

	pasted := ParseMarkdownBlocksWithImages(rawClip, e.pasteImageResolver())
	if len(pasted) == 0 {
		return false
	}
	if len(pasted) == 1 && pasted[0].Type == "paragraph" {
		if inlinesHaveFormatting(pasted[0].Inlines) {
			return e.pasteInlineNodes(blk, st, pasted[0].Inlines, props)
		}
		return false
	}
	return e.pasteStructuredBlocks(blk, st, pasted, props)
}

// inheritCommentMarksForPaste mirrors Notion & typingAttributes semantics on inline paste:
//   - Replacing a selection starting inside a commented span keeps those comment marks on pasted text.
//   - Pasting strictly between two runes carrying the same comment mark keeps that comment mark.
//   - Pasting at the outer left/right edge never bleeds a comment highlight onto pasted text.
func inheritCommentMarksForPaste(full richtext.Text, lo, hi int, pasted []InlineNode) []InlineNode {
	if len(pasted) == 0 || full.Len() == 0 {
		return pasted
	}
	var inheritIDs []string
	if lo < hi && lo >= 0 && lo < full.Len() {
		inheritIDs = ParseCommentTagIDs(full.AttributesAt(lo).Tag)
	} else if lo == hi && lo > 0 && lo < full.Len() {
		leftIDs := ParseCommentTagIDs(full.AttributesAt(lo - 1).Tag)
		rightIDs := ParseCommentTagIDs(full.AttributesAt(lo).Tag)
		if len(leftIDs) > 0 && len(rightIDs) > 0 {
			for _, id := range leftIDs {
				if slices.Contains(rightIDs, id) {
					inheritIDs = append(inheritIDs, id)
				}
			}
		}
	}
	if len(inheritIDs) == 0 {
		return pasted
	}
	out := make([]InlineNode, len(pasted))
	for i, n := range pasted {
		cp := n.Clone()
		if cp.Type == "text" && cp.Text != "" {
			for _, tid := range inheritIDs {
				exists := false
				for _, m := range cp.Marks {
					if m.Type == "comment" && strings.TrimSpace(attrStr(m.Attrs, "threadId")) == tid {
						exists = true
						break
					}
				}
				if !exists {
					cp.Marks = append(cp.Marks, Mark{Type: "comment", Attrs: map[string]any{"threadId": tid}})
				}
			}
		}
		out[i] = cp
	}
	return out
}

func (e *BlockEditor) pasteInlineNodes(blk *BlockNode, st *blockRichState, pastedInlines []InlineNode, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || blk == nil || st == nil || len(pastedInlines) == 0 {
		return false
	}
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	full := st.doc.Text()
	if st.doc.Version() != st.syncedVer {
		blk.Inlines = RichTextToInlines(full, st.reg)
	}
	before := e.snapshotBeforeArbitraryMutation()
	leftInlines := RichTextToInlines(full.Slice(0, lo), st.reg)
	rightInlines := RichTextToInlines(full.Slice(hi, full.Len()), st.reg)
	pastedWithMarks := inheritCommentMarksForPaste(full, lo, hi, pastedInlines)

	blk.Inlines = mergeInlineNodes(leftInlines, pastedWithMarks, rightInlines)
	newCaret := lo + inlinesRichRuneLen(pastedInlines)
	e.rebuildRichStateFromAST(blk, newCaret)
	if len(rightInlines) == 0 {
		if nextSt, okSt := e.richStates[blk.ID]; okSt && nextSt != nil && nextSt.doc != nil {
			nextSt.doc.SetTypingAttributes(richtext.Attributes{})
		}
	}
	e.focusedBlockID = blk.ID
	e.requestFocusBlockID = blk.ID
	e.history.PushOwned(before, blk.ID, a, z, "", e.now())
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.closeInlineMenus()
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) pastePlainTextInBlock(blk *BlockNode, st *blockRichState, rawText string, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || blk == nil || st == nil {
		return false
	}
	plainInlines := plainTextToInlines(rawText)
	if len(plainInlines) == 0 {
		return true
	}
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	full := st.doc.Text()
	if st.doc.Version() != st.syncedVer {
		blk.Inlines = RichTextToInlines(full, st.reg)
	}
	before := e.snapshotBeforeArbitraryMutation()
	leftInlines := RichTextToInlines(full.Slice(0, lo), st.reg)
	rightInlines := RichTextToInlines(full.Slice(hi, full.Len()), st.reg)
	plainWithMarks := inheritCommentMarksForPaste(full, lo, hi, plainInlines)

	blk.Inlines = mergeInlineNodes(leftInlines, plainWithMarks, rightInlines)
	newCaret := lo + inlinesRichRuneLen(plainInlines)
	e.rebuildRichStateFromAST(blk, newCaret)
	e.focusedBlockID = blk.ID
	e.requestFocusBlockID = blk.ID
	e.history.PushOwned(before, blk.ID, a, z, "", e.now())
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.closeInlineMenus()
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) pasteOverSelectedBlocks(c *ui.Context, plainOnly bool, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return false
	}
	svc := c.Services()
	var pasted []*BlockNode
	if plainOnly {
		data := svc.ReadClipboardData(transfer.Text)
		rawClip := readPlainClipboardTextFrom(svc, data)
		if rawClip == "" {
			return true
		}
		p := NewParagraphBlock("")
		p.Inlines = plainTextToInlines(rawClip)
		pasted = []*BlockNode{p}
	} else {
		data := svc.ReadClipboardData(transfer.PNG, transfer.Markdown, transfer.Text)
		if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 && e.deps.OnUploadBlob != nil {
			uploaded, upErr := e.deps.OnUploadBlob("pasted-image.png", "image/png", pngBytes)
			if upErr != nil {
				e.notifyToast("error", "Failed to upload image", upErr.Error())
				return true
			}
			if uploaded != nil {
				pasted = []*BlockNode{NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, "")}
			}
		}
		if len(pasted) == 0 {
			rawClip := ""
			explicitMarkdown := false
			if mdBytes, err := data.Read(transfer.Markdown); err == nil && len(mdBytes) > 0 {
				rawClip = string(mdBytes)
				explicitMarkdown = true
			} else {
				rawClip = readPlainClipboardTextFrom(svc, data)
			}
			clipText := strings.TrimSpace(rawClip)
			if !explicitMarkdown && looksLikeExternalImageURL(clipText) && e.deps.OnFetchExternalImage != nil {
				if uploaded, err := e.deps.OnFetchExternalImage(clipText); err == nil && uploaded != nil {
					pasted = []*BlockNode{NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, "")}
				}
			}
			if len(pasted) == 0 {
				if clipText != "" {
					pasted = ParseMarkdownBlocksWithImages(rawClip, e.pasteImageResolver())
				} else if rawClip != "" {
					p := NewParagraphBlock("")
					p.Inlines = plainTextToInlines(rawClip)
					pasted = []*BlockNode{p}
				}
			}
		}
	}
	if len(pasted) == 0 {
		return true
	}

	e.flushPendingEditsToHistory(true)
	before := e.snapshotBeforeArbitraryMutation()
	prevFocus := e.focusedBlockID
	if prevFocus == "" {
		prevFocus = e.multiSelAnchorID
	}
	if !e.replaceSelectedUnitsInDoc(pasted) {
		return false
	}
	e.clearMultiBlockSelection()
	e.selectedBlockID = ""
	e.focusEndOfPastedBlock(pasted[len(pasted)-1], props)
	e.history.PushOwned(before, prevFocus, 0, 0, "", e.now())
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.closeInlineMenus()
	e.emitChange(props)
	e.invalidate()
	return true
}

func looksLikeExternalImageURL(s string) bool {
	if strings.ContainsAny(s, " \t\n\r") {
		return false
	}
	low := strings.ToLower(s)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		return false
	}
	pathPart := low
	if q := strings.IndexByte(pathPart, '?'); q >= 0 {
		pathPart = pathPart[:q]
	}
	switch filepath.Ext(pathPart) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".avif":
		return true
	default:
		return false
	}
}

func (e *BlockEditor) splitRichBlockAtCaret(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) {
	e.flushPendingEditsToHistory(true)
	before := e.snapshotBeforeArbitraryMutation()
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	full := st.doc.Text()
	leftText := full.Slice(0, lo)
	rightText := full.Slice(hi, full.Len())

	leftInlines := RichTextToInlines(leftText, st.reg)
	rightInlines := RichTextToInlines(rightText, st.reg)

	if loc, ok := e.doc.FindBlock(blk.ID); ok && loc.Parent != nil {
		// Pressing Enter inside a Toggle summary keeps leftInlines in summary and never corrupts [summary, content]:
		// - Open toggle: inserts/focuses at index 0 inside toggleHeadingContent.
		// - Closed toggle: inserts a sibling paragraph immediately after the parent toggle.
		if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") &&
			(loc.Parent.Type == "toggleBlock" || loc.Parent.Type == "toggleHeading") {
			e.history.PushOwned(before, blk.ID, a, z, "", e.now())
			blk.Inlines = leftInlines
			e.rebuildRichStateFromAST(blk, lo)

			toggle := loc.Parent
			ensureToggleChildren(toggle)
			_, content := toggle.ToggleParts()
			if toggle.IsToggleOpen() && content != nil {
				if len(rightInlines) == 0 && len(content.Children) == 1 && content.Children[0].IsEmptyParagraph() {
					target := content.Children[0]
					e.rebuildRichStateFromAST(target, 0)
					e.focusedBlockID = target.ID
					e.requestFocusBlockID = target.ID
				} else {
					newP := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: rightInlines}
					content.Children = append([]*BlockNode{newP}, content.Children...)
					e.rebuildRichStateFromAST(newP, 0)
					e.focusedBlockID = newP.ID
					e.requestFocusBlockID = newP.ID
				}
			} else {
				newP := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: rightInlines}
				e.doc.InsertBlockAfter(toggle.ID, newP)
				e.rebuildRichStateFromAST(newP, 0)
				e.focusedBlockID = newP.ID
				e.requestFocusBlockID = newP.ID
			}
			e.closeInlineMenus()
			e.emitChange(props)
			e.invalidate()
			return
		}

		if (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0 {
			itemLoc, okItem := e.doc.FindBlock(loc.Parent.ID)
			if okItem && itemLoc.List != nil && itemLoc.Parent != nil {
				if full.Len() == 0 {
					e.outdentListItem(blk, st, loc.Parent, itemLoc, before, a, z, props)
					return
				}
				e.history.PushOwned(before, blk.ID, a, z, "", e.now())
				blk.Inlines = leftInlines
				e.rebuildRichStateFromAST(blk, lo)
				newP := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: rightInlines}
				newItem := &BlockNode{
					ID:       nextBlockID(),
					Type:     loc.Parent.Type,
					Children: []*BlockNode{newP},
				}
				if loc.Parent.Type == "taskItem" {
					newItem.Attrs = map[string]any{"checked": false}
				}
				*itemLoc.List = slices.Insert(*itemLoc.List, itemLoc.Index+1, newItem)
				e.focusedBlockID = newP.ID
				e.requestFocusBlockID = newP.ID
				e.emitChange(props)
				return
			}
		}

		// Enter on an empty trailing paragraph inside listItem, taskItem, blockquote, callout, or toggleHeadingContent
		// exits cleanly into a new normal paragraph immediately after the container!
		if blk.Type == "paragraph" && full.Len() == 0 && loc.List != nil && loc.Index == len(*loc.List)-1 {
			switch loc.Parent.Type {
			case "listItem", "taskItem":
				if loc.Index > 0 && e.liftChildOutOfListItem(blk, loc) {
					e.history.PushOwned(before, blk.ID, a, z, "", e.now())
					e.rebuildRichStateFromAST(blk, 0)
					e.focusedBlockID = blk.ID
					e.requestFocusBlockID = blk.ID
					e.closeInlineMenus()
					if e.find.open {
						e.recomputeFindMatches()
					}
					e.emitChange(props)
					e.invalidate()
					return
				}
			case "blockquote":
				bq := loc.Parent
				e.history.PushOwned(before, blk.ID, a, z, "", e.now())
				newP := NewParagraphBlock("")
				if len(*loc.List) <= 1 {
					e.doc.ReplaceBlock(bq.ID, newP)
				} else {
					*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
					e.doc.InsertBlockAfter(bq.ID, newP)
				}
				delete(e.richStates, blk.ID)
				e.rebuildRichStateFromAST(newP, 0)
				e.focusedBlockID = newP.ID
				e.requestFocusBlockID = newP.ID
				e.closeInlineMenus()
				e.emitChange(props)
				e.invalidate()
				return
			case "callout":
				co := loc.Parent
				e.history.PushOwned(before, blk.ID, a, z, "", e.now())
				if len(*loc.List) > 1 {
					*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
					delete(e.richStates, blk.ID)
				}
				newP := NewParagraphBlock("")
				e.doc.InsertBlockAfter(co.ID, newP)
				e.rebuildRichStateFromAST(newP, 0)
				e.focusedBlockID = newP.ID
				e.requestFocusBlockID = newP.ID
				e.closeInlineMenus()
				e.emitChange(props)
				e.invalidate()
				return
			case "toggleHeadingContent", "toggleBlockContent":
				if contentLoc, okC := e.doc.FindBlock(loc.Parent.ID); okC && contentLoc.Parent != nil &&
					(contentLoc.Parent.Type == "toggleBlock" || contentLoc.Parent.Type == "toggleHeading") {
					toggle := contentLoc.Parent
					e.history.PushOwned(before, blk.ID, a, z, "", e.now())
					*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
					newP := NewParagraphBlock("")
					e.doc.InsertBlockAfter(toggle.ID, newP)
					delete(e.richStates, blk.ID)
					e.rebuildRichStateFromAST(newP, 0)
					e.focusedBlockID = newP.ID
					e.requestFocusBlockID = newP.ID
					e.closeInlineMenus()
					e.emitChange(props)
					e.invalidate()
					return
				}
			}
		}
	}

	e.history.PushOwned(before, blk.ID, a, z, "", e.now())
	blk.Inlines = leftInlines
	e.rebuildRichStateFromAST(blk, lo)

	newP := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: rightInlines}
	e.doc.InsertBlockAfter(blk.ID, newP)
	e.requestFocusBlockID = newP.ID
	e.closeInlineMenus()
	e.emitChange(props)
}

func (e *BlockEditor) handleBackspaceAtStart(blk *BlockNode, props contracts.BlockEditorProps) bool {
	e.flushPendingEditsToHistory(true)
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return false
	}
	// 1. Heading degrades to paragraph first (preserving persisted block id attr for comments).
	if blk.Type == "heading" {
		e.mutateStructural(props, func() bool {
			persistedID := strings.TrimSpace(blk.AttrString("id"))
			blk.Type = "paragraph"
			blk.Attrs = nil
			if persistedID != "" {
				blk.SetAttr("id", persistedID)
			}
			e.rebuildRichStateFromAST(blk, 0)
			e.requestFocusBlockID = blk.ID
			return true
		})
		return true
	}

	// 1b. Toggle summary at (0, 0) unwraps toggle cleanly into heading/paragraph while preserving children below it.
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") &&
		loc.Parent != nil && (loc.Parent.Type == "toggleHeading" || loc.Parent.Type == "toggleBlock") {
		toggle := loc.Parent
		toggleLoc, okT := e.doc.FindBlock(toggle.ID)
		if okT && toggleLoc.List != nil {
			e.mutateStructural(props, func() bool {
				var unwrapped *BlockNode
				if toggle.Type == "toggleHeading" {
					unwrapped = &BlockNode{
						ID:      blk.ID,
						Type:    "heading",
						Attrs:   map[string]any{"level": toggle.HeadingLevel()},
						Inlines: cloneInlines(blk.Inlines),
					}
				} else {
					unwrapped = &BlockNode{
						ID:      blk.ID,
						Type:    "paragraph",
						Inlines: cloneInlines(blk.Inlines),
					}
				}
				replacements := []*BlockNode{unwrapped}
				if _, content := toggle.ToggleParts(); content != nil {
					for i, ch := range content.Children {
						if ch == nil {
							continue
						}
						if len(content.Children) == 1 && i == 0 && ch.IsEmptyParagraph() {
							continue
						}
						replacements = append(replacements, ch)
					}
				}
				*toggleLoc.List = slices.Replace(*toggleLoc.List, toggleLoc.Index, toggleLoc.Index+1, replacements...)
				e.rebuildRichStateFromAST(unwrapped, 0)
				e.focusedBlockID = unwrapped.ID
				e.requestFocusBlockID = unwrapped.ID
				return true
			})
			return true
		}
	}

	// 1c. First child inside toggleHeadingContent at (0, 0) merges back into the toggle summary.
	if loc.Parent != nil && (loc.Parent.Type == "toggleHeadingContent" || loc.Parent.Type == "toggleBlockContent") && loc.Index == 0 {
		if contentLoc, okC := e.doc.FindBlock(loc.Parent.ID); okC && contentLoc.Parent != nil {
			if sum, _ := contentLoc.Parent.ToggleParts(); sum != nil {
				e.mutateStructural(props, func() bool {
					joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(sum.Inlines))
					sum.Inlines = append(sum.Inlines, blk.Inlines...)
					*loc.List = slices.Delete(*loc.List, 0, 1)
					delete(e.richStates, blk.ID)
					e.rebuildRichStateFromAST(sum, joinAt)
					e.focusedBlockID = sum.ID
					e.requestFocusBlockID = sum.ID
					return true
				})
				return true
			}
		}
	}

	// 2. Inside listItem / taskItem: unwrap to paragraph or merge with previous sibling item.
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0 {
		itemLoc, okItem := e.doc.FindBlock(loc.Parent.ID)
		if okItem && itemLoc.List != nil && itemLoc.Parent != nil {
			listNode := itemLoc.Parent
			listLoc, okList := e.doc.FindBlock(listNode.ID)
			if okList && listLoc.List != nil {
				// Empty item OR first item in list: unwrap cleanly into a normal paragraph.
				if blk.IsEmptyParagraph() || itemLoc.Index == 0 {
					e.mutateStructural(props, func() bool {
						newP := &BlockNode{ID: blk.ID, Type: "paragraph", Inlines: cloneInlines(blk.Inlines)}
						items := *itemLoc.List
						idx := itemLoc.Index
						var replacements []*BlockNode
						if idx > 0 {
							beforeList := &BlockNode{
								ID:       nextBlockID(),
								Type:     listNode.Type,
								Attrs:    cloneAttrMap(listNode.Attrs),
								Children: slices.Clone(items[:idx]),
							}
							replacements = append(replacements, beforeList)
						}
						replacements = append(replacements, newP)
						if len(loc.Parent.Children) > 1 {
							for _, extra := range loc.Parent.Children[1:] {
								if extra != nil {
									replacements = append(replacements, extra)
								}
							}
						}
						if idx+1 < len(items) {
							afterList := &BlockNode{
								ID:       nextBlockID(),
								Type:     listNode.Type,
								Attrs:    cloneAttrMap(listNode.Attrs),
								Children: slices.Clone(items[idx+1:]),
							}
							replacements = append(replacements, afterList)
						}
						*listLoc.List = slices.Replace(*listLoc.List, listLoc.Index, listLoc.Index+1, replacements...)
						e.rebuildRichStateFromAST(newP, 0)
						e.focusedBlockID = newP.ID
						e.requestFocusBlockID = newP.ID
						return true
					})
					return true
				}
				// Non-empty non-first list item: merge into end of previous sibling item's trailing rich block (or select non-text block).
				prevItem := (*itemLoc.List)[itemLoc.Index-1]
				if prevTarget := lastVisibleNavigableBlock(prevItem); prevTarget != nil {
					if isBlockSelectable(prevTarget) {
						if e.selectedBlockID == prevTarget.ID {
							return e.deleteSelectedBlock(props)
						}
						e.selectBlock(prevTarget.ID)
						return true
					}
					if isRichTextBlock(prevTarget.Type) {
						e.mutateStructural(props, func() bool {
							joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(prevTarget.Inlines))
							prevTarget.Inlines = append(prevTarget.Inlines, blk.Inlines...)
							if len(loc.Parent.Children) > 1 {
								appendMergedListItemChildren(prevItem, loc.Parent.Children[1:])
							}
							*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index, itemLoc.Index+1)
							delete(e.richStates, blk.ID)
							e.rebuildRichStateFromAST(prevTarget, joinAt)
							e.focusedBlockID = prevTarget.ID
							e.requestFocusBlockID = prevTarget.ID
							return true
						})
						return true
					}
				}
			}
		}
	}

	// 3. Inside blockquote / callout at first child: unwrap container into normal paragraph.
	if loc.Parent != nil && (loc.Parent.Type == "blockquote" || loc.Parent.Type == "callout") && loc.Index == 0 {
		parentLoc, okParent := e.doc.FindBlock(loc.Parent.ID)
		if okParent && parentLoc.List != nil {
			e.mutateStructural(props, func() bool {
				newP := &BlockNode{ID: blk.ID, Type: "paragraph", Inlines: cloneInlines(blk.Inlines)}
				if len(*loc.List) <= 1 {
					*parentLoc.List = slices.Replace(*parentLoc.List, parentLoc.Index, parentLoc.Index+1, newP)
				} else {
					*loc.List = slices.Delete(*loc.List, 0, 1)
					*parentLoc.List = slices.Insert(*parentLoc.List, parentLoc.Index, newP)
				}
				e.rebuildRichStateFromAST(newP, 0)
				e.focusedBlockID = newP.ID
				e.requestFocusBlockID = newP.ID
				return true
			})
			return true
		}
	}

	// 3b. Inside column at first child: delete empty paragraph (auto-cleaning empty column / unwrapping <= 1 col),
	// merge into previous column if non-empty, or unwrap columnList at start of Column 0.
	if loc.Parent != nil && loc.Parent.Type == "column" && loc.Index == 0 {
		col := loc.Parent
		if blk.IsEmptyParagraph() {
			var nextID string
			changed := e.mutateStructural(props, func() bool {
				var delOK bool
				nextID, delOK = e.doc.DeleteBlock(blk.ID)
				delete(e.richStates, blk.ID)
				return delOK
			})
			if changed && nextID != "" {
				if nextLoc, found := e.doc.FindBlock(nextID); found {
					e.focusBlockWithCaret(nextLoc.Block, true)
				}
			}
			return changed
		}
		if colLoc, okCol := e.doc.FindBlock(col.ID); okCol && colLoc.Parent != nil && colLoc.Parent.Type == "columnList" {
			cl := colLoc.Parent
			if colLoc.Index > 0 {
				prevCol := cl.Children[colLoc.Index-1]
				if prevTarget := lastVisibleNavigableBlock(prevCol); prevTarget != nil {
					if isBlockSelectable(prevTarget) {
						if e.selectedBlockID == prevTarget.ID {
							return e.deleteSelectedBlock(props)
						}
						e.selectBlock(prevTarget.ID)
						return true
					}
					if isRichTextBlock(prevTarget.Type) {
						e.mutateStructural(props, func() bool {
							joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(prevTarget.Inlines))
							prevTarget.Inlines = append(prevTarget.Inlines, blk.Inlines...)
							*loc.List = slices.Delete(*loc.List, 0, 1)
							delete(e.richStates, blk.ID)
							if len(*loc.List) == 0 {
								e.doc.CleanupColumnAfterRemoval(col.ID)
							}
							e.rebuildRichStateFromAST(prevTarget, joinAt)
							e.focusedBlockID = prevTarget.ID
							e.requestFocusBlockID = prevTarget.ID
							return true
						})
						return true
					}
				}
			} else {
				e.mutateStructural(props, func() bool {
					if !SplitColumnsToSingleColumn(e.doc, cl.ID) {
						return false
					}
					if _, stillExists := e.doc.FindBlock(blk.ID); stillExists {
						e.rebuildRichStateFromAST(blk, 0)
						e.focusedBlockID = blk.ID
						e.requestFocusBlockID = blk.ID
					}
					return true
				})
				return true
			}
		}
	}

	// 4. Preceding sibling in the same list.
	if loc.Index > 0 {
		prev := (*loc.List)[loc.Index-1]
		if prev != nil {
			// Direct text block: merge or remove empty paragraph.
			if prev.Type == "paragraph" || prev.Type == "heading" {
				e.mutateStructural(props, func() bool {
					joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(prev.Inlines))
					prev.Inlines = append(prev.Inlines, blk.Inlines...)
					*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
					delete(e.richStates, blk.ID)
					e.rebuildRichStateFromAST(prev, joinAt)
					e.focusedBlockID = prev.ID
					e.requestFocusBlockID = prev.ID
					return true
				})
				return true
			}
			// Non-text selectable block (whiteboard, image, HR, math, attachment, code, table, collection):
			// First Backspace selects it; second Backspace deletes it (with Undo toast).
			if isBlockSelectable(prev) {
				if e.selectedBlockID == prev.ID {
					return e.deleteSelectedBlock(props)
				}
				e.selectBlock(prev.ID)
				return true
			}
			// Container with trailing navigable block (list, quote, callout, toggle, columns):
			if prevTarget := lastVisibleNavigableBlock(prev); prevTarget != nil {
				if isBlockSelectable(prevTarget) {
					if e.selectedBlockID == prevTarget.ID {
						return e.deleteSelectedBlock(props)
					}
					e.selectBlock(prevTarget.ID)
					return true
				}
				if isRichTextBlock(prevTarget.Type) {
					e.mutateStructural(props, func() bool {
						joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(prevTarget.Inlines))
						prevTarget.Inlines = append(prevTarget.Inlines, blk.Inlines...)
						*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
						delete(e.richStates, blk.ID)
						e.rebuildRichStateFromAST(prevTarget, joinAt)
						e.focusedBlockID = prevTarget.ID
						e.requestFocusBlockID = prevTarget.ID
						return true
					})
					return true
				}
			}
		}
	}

	// 5. At offset 0 of first top-level paragraph: BackspaceToTitle hook.
	if loc.Parent == nil && loc.Index == 0 && blk.Type == "paragraph" && e.onBackspaceAtDocStart != nil {
		e.onBackspaceAtDocStart()
		return true
	}
	return false
}

func (e *BlockEditor) handleDeleteAtEnd(blk *BlockNode, props contracts.BlockEditorProps) bool {
	e.flushPendingEditsToHistory(true)
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return false
	}

	// 0. Toggle summary at end: if toggle is open with children, act on content[0];
	//    if closed or empty content, skip content and act on the sibling after the toggle!
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") &&
		loc.Parent != nil && (loc.Parent.Type == "toggleBlock" || loc.Parent.Type == "toggleHeading") {
		toggle := loc.Parent
		if toggle.IsToggleOpen() {
			if _, content := toggle.ToggleParts(); content != nil && len(content.Children) > 0 {
				firstCh := content.Children[0]
				if isBlockSelectable(firstCh) {
					if e.selectedBlockID == firstCh.ID {
						return e.deleteSelectedBlock(props)
					}
					e.selectBlock(firstCh.ID)
					return true
				}
				if firstRich := firstVisibleNavigableBlock(firstCh); firstRich != nil && isRichTextBlock(firstRich.Type) {
					e.mutateStructural(props, func() bool {
						joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(blk.Inlines))
						blk.Inlines = append(blk.Inlines, firstRich.Inlines...)
						if fLoc, found := e.doc.FindBlock(firstRich.ID); found && fLoc.List != nil {
							*fLoc.List = slices.Delete(*fLoc.List, fLoc.Index, fLoc.Index+1)
							if len(*fLoc.List) == 0 && fLoc.Parent != nil && fLoc.Parent != content {
								e.doc.DeleteBlock(fLoc.Parent.ID)
							}
						}
						delete(e.richStates, firstRich.ID)
						e.rebuildRichStateFromAST(blk, joinAt)
						e.focusedBlockID = blk.ID
						e.requestFocusBlockID = blk.ID
						return true
					})
					return true
				}
			}
		}
		if tLoc, okT := e.doc.FindBlock(toggle.ID); okT && tLoc.List != nil {
			loc = tLoc
		}
	}

	// 1. Inside listItem / taskItem: merge with next sibling listItem if present.
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == len(*loc.List)-1 {
		itemLoc, okItem := e.doc.FindBlock(loc.Parent.ID)
		if okItem && itemLoc.List != nil && itemLoc.Index+1 < len(*itemLoc.List) {
			nextItem := (*itemLoc.List)[itemLoc.Index+1]
			if nextP := firstVisibleNavigableBlock(nextItem); nextP != nil {
				if isBlockSelectable(nextP) {
					if e.selectedBlockID == nextP.ID {
						return e.deleteSelectedBlock(props)
					}
					e.selectBlock(nextP.ID)
					return true
				}
				if isRichTextBlock(nextP.Type) {
					e.mutateStructural(props, func() bool {
						joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(blk.Inlines))
						blk.Inlines = append(blk.Inlines, nextP.Inlines...)
						if len(nextItem.Children) > 1 {
							appendMergedListItemChildren(loc.Parent, nextItem.Children[1:])
						}
						*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index+1, itemLoc.Index+2)
						delete(e.richStates, nextP.ID)
						e.rebuildRichStateFromAST(blk, joinAt)
						e.focusedBlockID = blk.ID
						e.requestFocusBlockID = blk.ID
						return true
					})
					return true
				}
			}
		}
	}

	// 2. Determine next sibling in loc.List (or walk up if at end of a container like list/blockquote/callout).
	targetList := loc.List
	nextIdx := loc.Index + 1
	if nextIdx >= len(*targetList) && loc.Parent != nil {
		cur := loc.Parent
		for cur != nil {
			pLoc, okP := e.doc.FindBlock(cur.ID)
			if !okP || pLoc.List == nil {
				break
			}
			if pLoc.Index+1 < len(*pLoc.List) {
				targetList = pLoc.List
				nextIdx = pLoc.Index + 1
				break
			}
			cur = pLoc.Parent
		}
	}
	if nextIdx >= len(*targetList) {
		return false
	}

	next := (*targetList)[nextIdx]
	if next == nil {
		return false
	}
	if next.Type == "paragraph" || next.Type == "heading" {
		e.mutateStructural(props, func() bool {
			joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(blk.Inlines))
			blk.Inlines = append(blk.Inlines, next.Inlines...)
			*targetList = slices.Delete(*targetList, nextIdx, nextIdx+1)
			delete(e.richStates, next.ID)
			e.rebuildRichStateFromAST(blk, joinAt)
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = blk.ID
			return true
		})
		return true
	}
	if isBlockSelectable(next) {
		if e.selectedBlockID == next.ID {
			return e.deleteSelectedBlock(props)
		}
		e.selectBlock(next.ID)
		return true
	}
	if nextTarget := firstVisibleNavigableBlock(next); nextTarget != nil {
		if isBlockSelectable(nextTarget) {
			if e.selectedBlockID == nextTarget.ID {
				return e.deleteSelectedBlock(props)
			}
			e.selectBlock(nextTarget.ID)
			return true
		}
		if isRichTextBlock(nextTarget.Type) {
			e.mutateStructural(props, func() bool {
				joinAt := utf8.RuneCountInString(InlinesDisplayPlainText(blk.Inlines))
				blk.Inlines = append(blk.Inlines, nextTarget.Inlines...)
				// Remove the consumed block (and empty ancestor listItem/list if needed).
				if nextLoc, found := e.doc.FindBlock(nextTarget.ID); found && nextLoc.List != nil {
					if nextLoc.Parent != nil && (nextLoc.Parent.Type == "listItem" || nextLoc.Parent.Type == "taskItem") && len(*nextLoc.List) <= 1 {
						if itemLoc, okI := e.doc.FindBlock(nextLoc.Parent.ID); okI && itemLoc.List != nil {
							*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index, itemLoc.Index+1)
							if len(*itemLoc.List) == 0 && itemLoc.Parent != nil {
								e.doc.DeleteBlock(itemLoc.Parent.ID)
							}
						}
					} else {
						*nextLoc.List = slices.Delete(*nextLoc.List, nextLoc.Index, nextLoc.Index+1)
						if len(*nextLoc.List) == 0 && nextLoc.Parent != nil {
							e.doc.DeleteBlock(nextLoc.Parent.ID)
						}
					}
				}
				delete(e.richStates, nextTarget.ID)
				e.rebuildRichStateFromAST(blk, joinAt)
				e.focusedBlockID = blk.ID
				e.requestFocusBlockID = blk.ID
				return true
			})
			return true
		}
	}
	return false
}

func isIndentableBlockType(t string) bool {
	switch t {
	case "paragraph", "heading", "toggleBlock", "toggleHeading",
		"blockquote", "callout", "codeBlock", "table",
		"blockMath", "htmlBlock", "horizontalRule",
		"moteImage", "moteAttachment", "moteWhiteboard", "moteCollection",
		"bulletList", "orderedList", "taskList":
		return true
	default:
		return false
	}
}

func appendListItemToTargetList(curItem, listNode *BlockNode, target *[]*BlockNode) {
	if n := len(*target); n > 0 && (*target)[n-1] != nil && (*target)[n-1].Type == listNode.Type {
		(*target)[n-1].Children = append((*target)[n-1].Children, curItem)
		return
	}
	var subAttrs map[string]any
	if listNode.Type == "orderedList" {
		subAttrs = map[string]any{"start": 1}
	}
	*target = append(*target, &BlockNode{
		ID:       nextBlockID(),
		Type:     listNode.Type,
		Attrs:    subAttrs,
		Children: []*BlockNode{curItem},
	})
}

// indentBlockIntoPrecedingContainer moves moveBlk into the end of an immediately preceding
// list item (bulletList / orderedList / taskList) or open toggle (toggleBlock / toggleHeading).
func (e *BlockEditor) indentBlockIntoPrecedingContainer(moveBlk *BlockNode, moveLoc *BlockLocation) bool {
	if moveBlk == nil || moveLoc == nil || moveLoc.List == nil || moveLoc.Index <= 0 || !isIndentableBlockType(moveBlk.Type) {
		return false
	}
	prev := (*moveLoc.List)[moveLoc.Index-1]
	if prev == nil {
		return false
	}
	if (prev.Type == "toggleBlock" || prev.Type == "toggleHeading") && prev.IsToggleOpen() {
		ensureToggleChildren(prev)
		if _, content := prev.ToggleParts(); content != nil {
			*moveLoc.List = slices.Delete(*moveLoc.List, moveLoc.Index, moveLoc.Index+1)
			content.Children = append(content.Children, moveBlk)
			return true
		}
		return false
	}
	if isFlatListContainer(prev.Type) && len(prev.Children) > 0 {
		lastItem := prev.Children[len(prev.Children)-1]
		if lastItem == nil {
			return false
		}
		*moveLoc.List = slices.Delete(*moveLoc.List, moveLoc.Index, moveLoc.Index+1)
		if isFlatListContainer(moveBlk.Type) && len(lastItem.Children) > 0 {
			if tail := lastItem.Children[len(lastItem.Children)-1]; tail != nil && tail.Type == moveBlk.Type {
				tail.Children = append(tail.Children, moveBlk.Children...)
				return true
			}
		}
		lastItem.Children = append(lastItem.Children, moveBlk)
		return true
	}
	return false
}

// liftChildOutOfListItem lifts a non-primary child block (liftLoc.Index > 0) out of its enclosing
// listItem / taskItem to sit directly after the owning list (splitting the list when trailing items
// remain so visual reading order and orderedList numbering stay intact).
func (e *BlockEditor) liftChildOutOfListItem(liftBlk *BlockNode, liftLoc *BlockLocation) bool {
	if liftBlk == nil || liftLoc == nil || liftLoc.List == nil || liftLoc.Parent == nil || liftLoc.Index <= 0 {
		return false
	}
	if liftLoc.Parent.Type != "listItem" && liftLoc.Parent.Type != "taskItem" {
		return false
	}
	curItem := liftLoc.Parent
	itemLoc, okItem := e.doc.FindBlock(curItem.ID)
	if !okItem || itemLoc.List == nil || itemLoc.Parent == nil {
		return false
	}
	listNode := itemLoc.Parent
	listLoc, okList := e.doc.FindBlock(listNode.ID)
	if !okList || listLoc.List == nil {
		return false
	}

	trailing := slices.Clone((*liftLoc.List)[liftLoc.Index+1:])
	*liftLoc.List = (*liftLoc.List)[:liftLoc.Index]

	var lifted []*BlockNode
	lifted = append(lifted, liftBlk)
	for _, extra := range trailing {
		if extra != nil {
			lifted = append(lifted, extra)
		}
	}

	items := *itemLoc.List
	if itemLoc.Index == len(items)-1 {
		*listLoc.List = slices.Insert(*listLoc.List, listLoc.Index+1, lifted...)
		return true
	}

	beforeList := &BlockNode{
		ID:       listNode.ID,
		Type:     listNode.Type,
		Attrs:    cloneAttrMap(listNode.Attrs),
		Children: slices.Clone(items[:itemLoc.Index+1]),
	}
	afterAttrs := cloneAttrMap(listNode.Attrs)
	if listNode.Type == "orderedList" {
		if afterAttrs == nil {
			afterAttrs = make(map[string]any, 1)
		}
		afterAttrs["start"] = listNode.AttrInt("start", 1) + itemLoc.Index + 1
	}
	afterList := &BlockNode{
		ID:       nextBlockID(),
		Type:     listNode.Type,
		Attrs:    afterAttrs,
		Children: slices.Clone(items[itemLoc.Index+1:]),
	}
	reps := make([]*BlockNode, 0, len(lifted)+2)
	reps = append(reps, beforeList)
	reps = append(reps, lifted...)
	reps = append(reps, afterList)
	*listLoc.List = slices.Replace(*listLoc.List, listLoc.Index, listLoc.Index+1, reps...)
	return true
}

func (e *BlockEditor) liftChildOutOfToggle(liftBlk *BlockNode, liftLoc *BlockLocation) bool {
	if liftBlk == nil || liftLoc == nil || liftLoc.List == nil || liftLoc.Parent == nil {
		return false
	}
	if liftLoc.Parent.Type != "toggleHeadingContent" && liftLoc.Parent.Type != "toggleBlockContent" {
		return false
	}
	contentLoc, okC := e.doc.FindBlock(liftLoc.Parent.ID)
	if !okC || contentLoc.Parent == nil ||
		(contentLoc.Parent.Type != "toggleBlock" && contentLoc.Parent.Type != "toggleHeading") {
		return false
	}
	toggleLoc, okT := e.doc.FindBlock(contentLoc.Parent.ID)
	if !okT || toggleLoc.List == nil {
		return false
	}
	*liftLoc.List = slices.Delete(*liftLoc.List, liftLoc.Index, liftLoc.Index+1)
	*toggleLoc.List = slices.Insert(*toggleLoc.List, toggleLoc.Index+1, liftBlk)
	return true
}

func (e *BlockEditor) handleSelectedBlockTab(blk *BlockNode, outdent bool, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || blk == nil || e.doc == nil {
		return true
	}
	e.flushPendingEditsToHistory(true)
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return true
	}
	before := e.snapshotBeforeArbitraryMutation()
	var moved bool
	if outdent {
		moved = e.liftChildOutOfListItem(blk, loc) || e.liftChildOutOfToggle(blk, loc)
	} else {
		moved = e.indentBlockIntoPrecedingContainer(blk, loc)
	}
	if !moved {
		return true
	}
	e.selectedBlockID = blk.ID
	e.requestSelectFocusID = blk.ID
	e.focusedBlockID = ""
	e.history.PushOwned(before, "", 0, 0, blk.ID, e.now())
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) handleTabIndent(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) bool {
	e.flushPendingEditsToHistory(true)
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return true
	}
	a, z := st.doc.Selection()

	// 1. Primary paragraph (loc.Index == 0) inside listItem / taskItem:
	// nest curItem into prevItem's sublist, or (when first item) into an immediately preceding
	// list container (e.g. bulletList after orderedList / taskList) or open toggle.
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0 {
		curItem := loc.Parent
		itemLoc, okItem := e.doc.FindBlock(curItem.ID)
		if !okItem || itemLoc.List == nil || itemLoc.Parent == nil {
			return true
		}
		listNode := itemLoc.Parent
		if itemLoc.Index > 0 {
			prevItem := (*itemLoc.List)[itemLoc.Index-1]
			if prevItem == nil {
				return true
			}
			before := e.snapshotBeforeArbitraryMutation()
			blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
			st.syncedVer = st.doc.Version()

			*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index, itemLoc.Index+1)
			appendListItemToTargetList(curItem, listNode, &prevItem.Children)

			st.doc.SetSelection(a, z)
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = blk.ID
			e.history.PushOwned(before, blk.ID, a, z, "", e.now())
			if e.find.open {
				e.recomputeFindMatches()
			}
			e.emitChange(props)
			e.invalidate()
			return true
		}
		// First item in list: allow nesting into an immediately preceding different list or open toggle.
		if listLoc, okList := e.doc.FindBlock(listNode.ID); okList && listLoc.List != nil && listLoc.Index > 0 {
			prevBlock := (*listLoc.List)[listLoc.Index-1]
			var targetChildren *[]*BlockNode
			if prevBlock != nil && isFlatListContainer(prevBlock.Type) && len(prevBlock.Children) > 0 {
				if lastItem := prevBlock.Children[len(prevBlock.Children)-1]; lastItem != nil {
					targetChildren = &lastItem.Children
				}
			} else if prevBlock != nil && (prevBlock.Type == "toggleBlock" || prevBlock.Type == "toggleHeading") && prevBlock.IsToggleOpen() {
				ensureToggleChildren(prevBlock)
				if _, content := prevBlock.ToggleParts(); content != nil {
					targetChildren = &content.Children
				}
			}
			if targetChildren != nil {
				before := e.snapshotBeforeArbitraryMutation()
				blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
				st.syncedVer = st.doc.Version()

				*itemLoc.List = slices.Delete(*itemLoc.List, itemLoc.Index, itemLoc.Index+1)
				if len(*itemLoc.List) == 0 {
					*listLoc.List = slices.Delete(*listLoc.List, listLoc.Index, listLoc.Index+1)
				}
				appendListItemToTargetList(curItem, listNode, targetChildren)

				st.doc.SetSelection(a, z)
				e.focusedBlockID = blk.ID
				e.requestFocusBlockID = blk.ID
				e.history.PushOwned(before, blk.ID, a, z, "", e.now())
				if e.find.open {
					e.recomputeFindMatches()
				}
				e.emitChange(props)
				e.invalidate()
				return true
			}
		}
		// Consume Tab so editor never loses focus.
		return true
	}

	// 2. Paragraph / heading (including secondary blocks inside a listItem), toggle (via summary),
	// or blockquote / callout (via first child): tuck into an immediately preceding list item or open toggle!
	moveBlk := blk
	moveLoc := loc
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") && loc.Parent != nil {
		if pLoc, okP := e.doc.FindBlock(loc.Parent.ID); okP && pLoc.List != nil {
			moveBlk = loc.Parent
			moveLoc = pLoc
		}
	} else if loc.Index == 0 && loc.Parent != nil && (loc.Parent.Type == "blockquote" || loc.Parent.Type == "callout") {
		if pLoc, okP := e.doc.FindBlock(loc.Parent.ID); okP && pLoc.List != nil {
			moveBlk = loc.Parent
			moveLoc = pLoc
		}
	}
	if moveLoc.Index > 0 {
		before := e.snapshotBeforeArbitraryMutation()
		blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
		st.syncedVer = st.doc.Version()
		if e.indentBlockIntoPrecedingContainer(moveBlk, moveLoc) {
			st.doc.SetSelection(a, z)
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = blk.ID
			e.history.PushOwned(before, blk.ID, a, z, "", e.now())
			if e.find.open {
				e.recomputeFindMatches()
			}
			e.emitChange(props)
			e.invalidate()
			return true
		}
	}

	// Consume Tab as no-op so focus is never lost from the editor.
	return true
}

func (e *BlockEditor) handleShiftTabOutdent(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) bool {
	e.flushPendingEditsToHistory(true)
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return true
	}
	a, z := st.doc.Selection()

	// 1. Primary paragraph (loc.Index == 0) inside listItem / taskItem:
	// lift out of nested sublist, or unwrap to paragraph if top-level list.
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0 {
		curItem := loc.Parent
		itemLoc, okItem := e.doc.FindBlock(curItem.ID)
		if okItem && itemLoc.List != nil && itemLoc.Parent != nil {
			before := e.snapshotBeforeArbitraryMutation()
			blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
			st.syncedVer = st.doc.Version()
			e.outdentListItem(blk, st, curItem, itemLoc, before, a, z, props)
			return true
		}
		return true
	}

	// 2. Non-primary child of listItem / taskItem, or direct child of toggleHeadingContent / toggleBlockContent
	// (including nested toggle via summary, or blockquote / callout via first child): lift one level out!
	liftBlk := blk
	liftLoc := loc
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") && loc.Parent != nil {
		if pLoc, okP := e.doc.FindBlock(loc.Parent.ID); okP && pLoc.List != nil {
			liftBlk = loc.Parent
			liftLoc = pLoc
		}
	} else if loc.Index == 0 && loc.Parent != nil && (loc.Parent.Type == "blockquote" || loc.Parent.Type == "callout") {
		if pLoc, okP := e.doc.FindBlock(loc.Parent.ID); okP && pLoc.List != nil {
			liftBlk = loc.Parent
			liftLoc = pLoc
		}
	}
	if liftLoc.Parent != nil {
		before := e.snapshotBeforeArbitraryMutation()
		blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
		st.syncedVer = st.doc.Version()
		if e.liftChildOutOfListItem(liftBlk, liftLoc) || e.liftChildOutOfToggle(liftBlk, liftLoc) {
			st.doc.SetSelection(a, z)
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = blk.ID
			e.history.PushOwned(before, blk.ID, a, z, "", e.now())
			if e.find.open {
				e.recomputeFindMatches()
			}
			e.emitChange(props)
			e.invalidate()
			return true
		}
	}

	return true
}

func (e *BlockEditor) outdentListItem(
	blk *BlockNode,
	st *blockRichState,
	curItem *BlockNode,
	itemLoc *BlockLocation,
	before *DocumentAST,
	a, z int,
	props contracts.BlockEditorProps,
) {
	listNode := itemLoc.Parent
	listLoc, okList := e.doc.FindBlock(listNode.ID)
	if !okList || listLoc.List == nil {
		return
	}

	// Case A: listNode is nested inside a parent listItem / taskItem -> ProseMirror/Mote liftListItem!
	if listLoc.Parent != nil && (listLoc.Parent.Type == "listItem" || listLoc.Parent.Type == "taskItem") {
		parentItem := listLoc.Parent
		parentItemLoc, okPI := e.doc.FindBlock(parentItem.ID)
		if okPI && parentItemLoc.List != nil && parentItemLoc.Parent != nil {
			grandParentList := parentItemLoc.Parent
			items := *itemLoc.List
			trailing := slices.Clone(items[itemLoc.Index+1:])
			*itemLoc.List = items[:itemLoc.Index]
			if len(*itemLoc.List) == 0 {
				*listLoc.List = slices.Delete(*listLoc.List, listLoc.Index, listLoc.Index+1)
			}
			if len(trailing) > 0 {
				if n := len(curItem.Children); n > 0 && curItem.Children[n-1] != nil && curItem.Children[n-1].Type == listNode.Type {
					curItem.Children[n-1].Children = append(curItem.Children[n-1].Children, trailing...)
				} else {
					var subAttrs map[string]any
					if listNode.Type == "orderedList" {
						subAttrs = map[string]any{"start": 1}
					}
					curItem.Children = append(curItem.Children, &BlockNode{
						ID:       nextBlockID(),
						Type:     listNode.Type,
						Attrs:    subAttrs,
						Children: trailing,
					})
				}
			}
			if grandParentList.Type == "taskList" && curItem.Type != "taskItem" {
				curItem.Type = "taskItem"
				curItem.SetAttr("checked", false)
			} else if grandParentList.Type != "taskList" && curItem.Type == "taskItem" {
				curItem.Type = "listItem"
				curItem.Attrs = nil
			}
			*parentItemLoc.List = slices.Insert(*parentItemLoc.List, parentItemLoc.Index+1, curItem)

			st.doc.SetSelection(a, z)
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = blk.ID
			e.history.PushOwned(before, blk.ID, a, z, "", e.now())
			if e.find.open {
				e.recomputeFindMatches()
			}
			e.emitChange(props)
			e.invalidate()
			return
		}
	}

	// Case B: listNode is already top-level in its container -> unwrap curItem into a normal paragraph!
	newP := &BlockNode{ID: blk.ID, Type: "paragraph", Inlines: cloneInlines(blk.Inlines)}
	items := *itemLoc.List
	idx := itemLoc.Index
	var reps []*BlockNode
	if idx > 0 {
		beforeList := &BlockNode{
			ID:       nextBlockID(),
			Type:     listNode.Type,
			Attrs:    cloneAttrMap(listNode.Attrs),
			Children: slices.Clone(items[:idx]),
		}
		reps = append(reps, beforeList)
	}
	reps = append(reps, newP)
	if len(curItem.Children) > 1 {
		for _, extra := range curItem.Children[1:] {
			if extra != nil {
				reps = append(reps, extra)
			}
		}
	}
	if idx+1 < len(items) {
		afterList := &BlockNode{
			ID:       nextBlockID(),
			Type:     listNode.Type,
			Attrs:    cloneAttrMap(listNode.Attrs),
			Children: slices.Clone(items[idx+1:]),
		}
		reps = append(reps, afterList)
	}
	*listLoc.List = slices.Replace(*listLoc.List, listLoc.Index, listLoc.Index+1, reps...)

	stNew := e.getOrSyncRichState(newP)
	n := stNew.doc.Text().Len()
	stNew.doc.SetSelection(clampInt(a, 0, n), clampInt(z, 0, n))
	e.focusedBlockID = newP.ID
	e.requestFocusBlockID = newP.ID
	e.history.PushOwned(before, blk.ID, a, z, "", e.now())
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.emitChange(props)
	e.invalidate()
}

func (e *BlockEditor) handleAtomicNoteLinkDelete(blk *BlockNode, st *blockRichState, backward bool, props contracts.BlockEditorProps) bool {
	if blk == nil || st == nil || st.doc == nil || st.reg == nil {
		return false
	}
	full := st.doc.Text()
	ranges := findNoteLinkRuneRanges(full, st.reg)
	if len(ranges) == 0 {
		return false
	}
	a, z := st.doc.Selection()
	delStart, delEnd := -1, -1
	if a == z {
		probe := a
		if backward {
			if a <= 0 {
				return false
			}
			probe = a - 1
		} else if a >= full.Len() {
			return false
		}
		for _, r := range ranges {
			if probe >= r.start && probe < r.end {
				delStart, delEnd = r.start, r.end
				break
			}
		}
	} else {
		lo, hi := min(a, z), max(a, z)
		expLo, expHi := lo, hi
		overlapped := false
		for _, r := range ranges {
			if lo < r.end && hi > r.start {
				overlapped = true
				if r.start < expLo {
					expLo = r.start
				}
				if r.end > expHi {
					expHi = r.end
				}
			}
		}
		if overlapped {
			delStart, delEnd = expLo, expHi
		}
	}
	if delStart < 0 || delEnd <= delStart {
		return false
	}

	before := e.snapshotBeforeArbitraryMutation()
	leftInlines := RichTextToInlines(full.Slice(0, delStart), st.reg)
	rightInlines := RichTextToInlines(full.Slice(delEnd, full.Len()), st.reg)
	merged := append(leftInlines, rightInlines...)
	// Coalesce adjacent plain text runs with identical marks after removing the wikilink.
	compact := make([]InlineNode, 0, len(merged))
	for _, in := range merged {
		if in.Type == "text" {
			if in.Text == "" {
				continue
			}
			if n := len(compact); n > 0 && compact[n-1].Type == "text" && marksEqual(compact[n-1].Marks, in.Marks) {
				compact[n-1].Text += in.Text
				continue
			}
		}
		compact = append(compact, in)
	}

	blk.Inlines = compact
	e.history.PushOwned(before, blk.ID, a, z, "", e.now())
	e.rebuildRichStateFromAST(blk, delStart)
	if nextSt, ok := e.richStates[blk.ID]; ok && nextSt != nil && nextSt.doc != nil {
		nextSt.doc.SetTypingAttributes(richtext.Attributes{})
	}
	e.clearNoteLinkHover()
	e.closeInlineMenus()
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) handleAtomicNoteLinkArrow(st *blockRichState, key ui.Key) bool {
	if st == nil || st.doc == nil || st.reg == nil {
		return false
	}
	a, z := st.doc.Selection()
	if a != z {
		return false
	}
	full := st.doc.Text()
	ranges := findNoteLinkRuneRanges(full, st.reg)
	if len(ranges) == 0 {
		return false
	}
	if key == ui.KeyLeft && a > 0 {
		for _, r := range ranges {
			if a > r.start && a <= r.end {
				st.doc.SetSelection(r.start, r.start)
				st.doc.SetTypingAttributes(richtext.Attributes{})
				return true
			}
		}
	}
	if key == ui.KeyRight && a < full.Len() {
		for _, r := range ranges {
			if a >= r.start && a < r.end {
				st.doc.SetSelection(r.end, r.end)
				st.doc.SetTypingAttributes(richtext.Attributes{})
				return true
			}
		}
	}
	return false
}

func (e *BlockEditor) handleLeftRightCrossBlock(blk *BlockNode, st *blockRichState, key ui.Key) bool {
	a, z := st.doc.Selection()
	if a != z {
		return false
	}
	total := st.doc.Text().Len()
	if key == ui.KeyLeft && a == 0 && z == 0 {
		var navs []*BlockNode
		collectNavigableBlocks(e.doc.Blocks, &navs)
		for i, nb := range navs {
			if nb.ID == blk.ID {
				if i > 0 {
					e.focusBlockWithCaret(navs[i-1], true)
					return true
				}
				return false
			}
		}
	}
	if key == ui.KeyRight && a == total && z == total {
		var navs []*BlockNode
		collectNavigableBlocks(e.doc.Blocks, &navs)
		for i, nb := range navs {
			if nb.ID == blk.ID {
				if i+1 < len(navs) {
					e.focusBlockWithCaret(navs[i+1], false)
					return true
				}
				return false
			}
		}
	}
	return false
}

func (e *BlockEditor) handleUpDownCrossBlock(blk *BlockNode, st *blockRichState, key ui.Key, props contracts.BlockEditorProps) bool {
	a, z := st.doc.Selection()
	if a != z {
		return false
	}
	onBoundary := e.isCaretOnVisualLineEdge(blk, st, a, key == ui.KeyUp, props)
	if !onBoundary {
		return false
	}
	loc, hasLoc := e.doc.FindBlock(blk.ID)

	var navs []*BlockNode
	collectNavigableBlocks(e.doc.Blocks, &navs)
	idx := -1
	for i, nb := range navs {
		if nb.ID == blk.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}

	// Table-cell-aware ↑ / ↓ navigation:
	// - Move vertically in the same column (rowIdx-1 / rowIdx+1).
	// - On row 0, Up moves to the navigable block immediately above the table (or OnUpAtDocStart).
	// - On the final row, Down moves to the navigable block immediately below the table.
	if hasLoc {
		if tbl, rIdx, cIdx, inTbl := EnclosingTableCell(loc); inTbl {
			if key == ui.KeyUp && loc.List != nil && loc.Index > 0 {
				e.focusBlockWithCaret((*loc.List)[loc.Index-1], true)
				return true
			}
			if key == ui.KeyDown && loc.List != nil && loc.Index+1 < len(*loc.List) {
				e.focusBlockWithCaret((*loc.List)[loc.Index+1], false)
				return true
			}
			tblFirstIdx, tblLastIdx := e.navigableSpanForBlock(navs, tbl)
			if key == ui.KeyUp {
				if rIdx > 0 {
					e.focusTableCell(tbl, rIdx-1, cIdx, true)
					return true
				}
				if cl, col, _, inCol := EnclosingColumn(loc); inCol {
					var colNavs []*BlockNode
					collectNavigableBlocks(col.Children, &colNavs)
					colTblFirst, _ := e.navigableSpanForBlock(colNavs, tbl)
					if colTblFirst > 0 {
						e.focusBlockWithCaret(colNavs[colTblFirst-1], true)
						return true
					}
					clFirstIdx, _ := e.navigableSpanForBlock(navs, cl)
					if clFirstIdx > 0 {
						e.focusBlockWithCaret(navs[clFirstIdx-1], true)
						return true
					}
					if clFirstIdx == 0 && props.OnUpAtDocStart != nil {
						e.closeInlineMenus()
						e.selectedBlockID = ""
						clear(e.selectedBlockIDs)
						e.focusedBlockID = ""
						props.OnUpAtDocStart()
						return true
					}
					return false
				}
				if tblFirstIdx > 0 {
					e.focusBlockWithCaret(navs[tblFirstIdx-1], true)
					return true
				}
				if tblFirstIdx == 0 && props.OnUpAtDocStart != nil {
					e.closeInlineMenus()
					e.selectedBlockID = ""
					clear(e.selectedBlockIDs)
					e.focusedBlockID = ""
					props.OnUpAtDocStart()
					return true
				}
				return false
			}
			if key == ui.KeyDown {
				if rIdx+1 < len(tbl.Children) {
					e.focusTableCell(tbl, rIdx+1, cIdx, false)
					return true
				}
				if cl, col, _, inCol := EnclosingColumn(loc); inCol {
					var colNavs []*BlockNode
					collectNavigableBlocks(col.Children, &colNavs)
					_, colTblLast := e.navigableSpanForBlock(colNavs, tbl)
					if colTblLast >= 0 && colTblLast+1 < len(colNavs) {
						e.focusBlockWithCaret(colNavs[colTblLast+1], false)
						return true
					}
					_, clLastIdx := e.navigableSpanForBlock(navs, cl)
					if clLastIdx >= 0 && clLastIdx+1 < len(navs) {
						e.focusBlockWithCaret(navs[clLastIdx+1], false)
						return true
					}
					return false
				}
				if tblLastIdx >= 0 && tblLastIdx+1 < len(navs) {
					e.focusBlockWithCaret(navs[tblLastIdx+1], false)
					return true
				}
				return false
			}
		}
	}

	// Column-aware ↑ / ↓ navigation:
	// - Inside a column, move within that column's own navigable blocks first.
	// - At the top of ANY column, move to the block visually above columnList (never bottom of colIdx-1).
	// - At the bottom of ANY column, move to the block visually below columnList (never top of colIdx+1).
	if hasLoc {
		if cl, col, _, inCol := EnclosingColumn(loc); inCol {
			var colNavs []*BlockNode
			collectNavigableBlocks(col.Children, &colNavs)
			colNavIdx := -1
			for i, nb := range colNavs {
				if nb.ID == blk.ID {
					colNavIdx = i
					break
				}
			}
			clFirstIdx, clLastIdx := e.navigableSpanForBlock(navs, cl)
			if key == ui.KeyUp {
				if colNavIdx > 0 {
					e.focusBlockWithCaret(colNavs[colNavIdx-1], true)
					return true
				}
				if clFirstIdx > 0 {
					e.focusBlockWithCaret(navs[clFirstIdx-1], true)
					return true
				}
				if clFirstIdx == 0 && props.OnUpAtDocStart != nil {
					e.closeInlineMenus()
					e.selectedBlockID = ""
					e.focusedBlockID = ""
					props.OnUpAtDocStart()
					return true
				}
				return false
			}
			if key == ui.KeyDown {
				if colNavIdx >= 0 && colNavIdx+1 < len(colNavs) {
					e.focusBlockWithCaret(colNavs[colNavIdx+1], false)
					return true
				}
				if clLastIdx >= 0 && clLastIdx+1 < len(navs) {
					e.focusBlockWithCaret(navs[clLastIdx+1], false)
					return true
				}
				return false
			}
		}
	}

	if key == ui.KeyUp {
		if idx > 0 {
			e.focusBlockWithCaret(navs[idx-1], true)
			return true
		}
		if idx == 0 && props.OnUpAtDocStart != nil {
			e.closeInlineMenus()
			e.selectedBlockID = ""
			e.focusedBlockID = ""
			props.OnUpAtDocStart()
			return true
		}
	}
	if key == ui.KeyDown && idx+1 < len(navs) {
		e.focusBlockWithCaret(navs[idx+1], false)
		return true
	}
	return false
}

func runeOffsetToByteOffset(s string, runeOff int) int {
	if runeOff <= 0 {
		return 0
	}
	n := 0
	for i := range s {
		if n == runeOff {
			return i
		}
		n++
	}
	return len(s)
}

func cloneInlines(in []InlineNode) []InlineNode {
	if len(in) == 0 {
		return nil
	}
	out := make([]InlineNode, len(in))
	for i, n := range in {
		out[i] = n.Clone()
	}
	return out
}

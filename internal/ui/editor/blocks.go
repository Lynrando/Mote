package editor

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func itoa(n int) string { return strconv.Itoa(n) }

// blockKindIcon returns the canonical Lucide/Mote icon name for blk.
func blockKindIcon(blk *BlockNode) string {
	if blk == nil {
		return "type"
	}
	switch blk.Type {
	case "paragraph":
		return "type"
	case "heading":
		lvl := clampInt(blk.HeadingLevel(), 1, 6)
		return fmt.Sprintf("heading-%d", lvl)
	case "toggleHeading":
		lvl := clampInt(blk.HeadingLevel(), 1, 6)
		return fmt.Sprintf("heading-%d", lvl)
	case "toggleBlock":
		return "chevron-right"
	case "bulletList":
		return "list"
	case "orderedList":
		return "list-ordered"
	case "taskList":
		return "todo"
	case "blockquote":
		return "quote"
	case "callout":
		return "callout"
	case "codeBlock":
		if tiptap.NormalizeCodeLanguage(blk.AttrString("language")) == "mermaid" {
			return "list-tree"
		}
		return "braces"
	case "horizontalRule":
		return "divider"
	case "table":
		return "table"
	case "columnList":
		return "columns-2"
	case "blockMath":
		return "sigma"
	case "htmlBlock":
		return "code"
	case "moteImage":
		return "image"
	case "moteAttachment":
		return "paperclip"
	case "moteWhiteboard":
		return "board"
	case "moteCollection":
		return "layers"
	case "moteEmbed":
		return "quote"
	default:
		return "file-text"
	}
}

// blockKindColor returns the Mote per-family icon tint derived exclusively from internal/theme.
func blockKindColor(blk *BlockNode) ui.Color {
	if blk == nil {
		return themeHueOrText("blue")
	}
	switch blk.Type {
	case "bulletList", "orderedList", "taskList", "columnList":
		return themeHueOrText("purple")
	case "codeBlock", "moteWhiteboard":
		return themeHueOrText("green")
	case "horizontalRule", "callout":
		return themeHueOrText("orange")
	case "moteImage":
		return themeHueOrText("yellow")
	case "table", "htmlBlock":
		return themeHueOrText("blue")
	case "blockMath":
		return theme.Text()
	default:
		return themeHueOrText("blue")
	}
}

func themeHueOrText(hue string) ui.Color {
	if col, ok := theme.TextColor(hue); ok {
		return col
	}
	return theme.Text()
}

// renderBlockList renders a vertical sequence of sibling blocks (top-level or nested).
func (e *BlockEditor) renderBlockList(c *ui.Context, list *[]*BlockNode, props contracts.BlockEditorProps, depth int) {
	e.renderBlockListIn(c, nil, list, props, depth)
}

const editorTopLevelVirtThreshold = 48

func (e *BlockEditor) estimateTopLevelBlockHeight(blk *BlockNode) float32 {
	if blk == nil {
		return 30
	}
	if h, ok := e.topBlockHeights[blk.ID]; ok && h > 0 {
		return h
	}
	switch blk.Type {
	case "heading":
		switch blk.HeadingLevel() {
		case 1:
			return 54
		case 2:
			return 44
		default:
			return 36
		}
	case "toggleHeading":
		h := float32(36)
		switch blk.HeadingLevel() {
		case 1:
			h = 54
		case 2:
			h = 44
		}
		if blk.IsToggleOpen() {
			if _, body := blk.ToggleParts(); body != nil {
				if len(body.Children) == 0 {
					h += 32
				} else {
					for _, ch := range body.Children {
						h += e.estimateToggleChildHeight(ch) + 2
					}
				}
			}
		}
		return h
	case "toggleBlock":
		h := float32(34)
		if blk.IsToggleOpen() {
			if _, body := blk.ToggleParts(); body != nil {
				if len(body.Children) == 0 {
					h += 32
				} else {
					for _, ch := range body.Children {
						h += e.estimateToggleChildHeight(ch) + 2
					}
				}
			}
		}
		return h
	case "moteAttachment":
		return 60
	case "columnList":
		var maxH float32 = 40
		for _, col := range blk.Children {
			if col == nil {
				continue
			}
			var colH float32
			for _, ch := range col.Children {
				colH += e.estimateTopLevelBlockHeight(ch) + 2
			}
			if colH > maxH {
				maxH = colH
			}
		}
		return maxH
	case "codeBlock":
		var lines int
		if st, ok := e.codeStates[blk.ID]; ok && st != nil && st.edState != nil && st.edState.Buffer != nil {
			lines = st.edState.Buffer.LineCount()
		} else {
			lines = strings.Count(blk.CodeText(), "\n") + 1
		}
		if tiptap.NormalizeCodeLanguage(blk.AttrString("language")) == "mermaid" {
			return float32(min(2400, max(96, 48+lines*21)))
		}
		// Matches codeBlock card padding (12*2) + 1pt border (2) + top-level breathing pad (12) + 20pt lines.
		return float32(min(2400, max(60, 38+lines*20)))
	case "moteImage":
		w := float32(blk.AttrInt("width", 0))
		h := float32(blk.AttrInt("height", 0))
		if h > 0 {
			if w > 0 {
				maxW := e.imageBlockMaxWidth(e.lastProps, 0)
				if w > maxW {
					h *= maxW / w
				}
			}
			return clampFloat32(h+6, 80, 1200)
		}
		return 260
	case "moteWhiteboard":
		if h := blk.AttrInt("height", 280); h > 0 {
			return float32(h + 44)
		}
		return 320
	case "moteCollection":
		if h, ok := e.embedInnerHeights[blk.ID]; ok && h > 0 {
			return h + 12
		}
		return 320
	case "moteEmbed":
		return 96
	case "htmlBlock":
		if h, ok := e.embedInnerHeights[blk.ID]; ok && h > 0 {
			return h + 12
		}
		return float32(max(80, cachedSummarizeHTMLBlock(blk.AttrString("html")).EstimatedHeight)) + 14
	case "table":
		return float32(max(84, len(blk.Children)*36+12))
	case "blockMath":
		return 72
	case "horizontalRule":
		return 20
	case "callout", "blockquote":
		return float32(max(52, len(blk.Children)*32+20))
	case "bulletList", "orderedList", "taskList":
		return float32(max(32, len(blk.Children)*30))
	default:
		if st, ok := e.richStates[blk.ID]; ok && st != nil {
			if h, hasH := st.doc.ContentHeight(); hasH && h > 0 {
				return h + 10
			}
			if st.estH > 0 {
				return st.estH + 10
			}
		}
		return 32
	}
}

func (e *BlockEditor) topLevelPinnedIDs(_ []*BlockNode) map[string]bool {
	if e.virtPinnedIDs == nil {
		e.virtPinnedIDs = make(map[string]bool, 8)
	} else {
		clear(e.virtPinnedIDs)
	}
	pinned := e.virtPinnedIDs
	pinID := func(id string) {
		if id == "" || e.doc == nil {
			return
		}
		if loc, ok := e.doc.FindBlock(id); ok {
			if len(loc.Ancestors) > 0 && loc.Ancestors[0] != nil {
				pinned[loc.Ancestors[0].ID] = true
			} else if loc.Block != nil {
				pinned[loc.Block.ID] = true
			}
		}
	}
	pinID(e.focusedBlockID)
	pinID(e.selectedBlockID)
	pinID(e.requestFocusBlockID)
	pinID(e.requestSelectFocusID)
	pinID(e.scrollTargetBlockID)
	pinID(e.scrollTargetSettleID)
	pinID(e.scrollNearestBlockID)
	pinID(e.multiSelAnchorID)
	pinID(e.multiSelHeadID)
	pinID(e.mouseSel.anchorUnitID)
	pinID(e.mouseSel.pressBlockID)
	pinID(e.pulseBlockID)
	pinID(e.draggingBlockID)
	pinID(e.pressedHandleBlockID)
	pinID(e.lastDropTargetID)
	pinID(e.blockMenuID)
	pinID(e.calloutMenuID)
	pinID(e.codeLangMenuID)
	pinID(e.tableMenuID)
	pinID(e.mathEditBlockID)
	pinID(e.inlineMathEditBlockID)
	if e.slashMenu.open {
		pinID(e.slashMenu.blockID)
	}
	if e.linkMenu.open {
		pinID(e.linkMenu.blockID)
	}
	if e.collectionPicker.open {
		pinID(e.collectionPicker.blockID)
	}
	if e.embedPicker.open {
		pinID(e.embedPicker.blockID)
	}
	e.pinActiveCommentAnchors(pinID)
	if len(e.selectedBlockIDs) > 0 {
		pinID(e.multiSelAnchorID)
		pinID(e.multiSelHeadID)
	}
	return pinned
}

func isToggleContentType(t string) bool {
	return t == "toggleHeadingContent" || t == "toggleBlockContent"
}

func (e *BlockEditor) estimateToggleChildHeight(blk *BlockNode) float32 {
	if blk == nil {
		return 30
	}
	if h, ok := e.toggleChildHeights[blk.ID]; ok && h > 0 {
		return h
	}
	return e.estimateTopLevelBlockHeight(blk)
}

func (e *BlockEditor) containerPinnedChildIDs(container *BlockNode) map[string]bool {
	pinned := make(map[string]bool, 4)
	if container == nil || e.doc == nil {
		return pinned
	}
	pinID := func(id string) {
		if id == "" {
			return
		}
		loc, ok := e.doc.FindBlock(id)
		if !ok || loc == nil {
			return
		}
		if loc.Parent == container && loc.Block != nil {
			pinned[loc.Block.ID] = true
			return
		}
		for i, anc := range loc.Ancestors {
			if anc == container {
				if i+1 < len(loc.Ancestors) && loc.Ancestors[i+1] != nil {
					pinned[loc.Ancestors[i+1].ID] = true
				} else if loc.Block != nil {
					pinned[loc.Block.ID] = true
				}
				return
			}
		}
	}
	pinID(e.focusedBlockID)
	pinID(e.selectedBlockID)
	pinID(e.requestFocusBlockID)
	pinID(e.requestSelectFocusID)
	pinID(e.scrollTargetBlockID)
	pinID(e.scrollTargetSettleID)
	pinID(e.scrollNearestBlockID)
	pinID(e.multiSelAnchorID)
	pinID(e.multiSelHeadID)
	pinID(e.mouseSel.anchorUnitID)
	pinID(e.mouseSel.pressBlockID)
	pinID(e.pulseBlockID)
	pinID(e.draggingBlockID)
	pinID(e.pressedHandleBlockID)
	pinID(e.lastDropTargetID)
	pinID(e.blockMenuID)
	pinID(e.calloutMenuID)
	pinID(e.codeLangMenuID)
	pinID(e.tableMenuID)
	pinID(e.mathEditBlockID)
	pinID(e.inlineMathEditBlockID)
	if e.slashMenu.open {
		pinID(e.slashMenu.blockID)
	}
	if e.linkMenu.open {
		pinID(e.linkMenu.blockID)
	}
	if e.collectionPicker.open {
		pinID(e.collectionPicker.blockID)
	}
	if e.embedPicker.open {
		pinID(e.embedPicker.blockID)
	}
	e.pinActiveCommentAnchors(pinID)
	for id, sel := range e.selectedBlockIDs {
		if sel {
			pinID(id)
		}
	}
	return pinned
}

func (e *BlockEditor) renderTopBlockItem(c *ui.Context, parent *BlockNode, list *[]*BlockNode, idx int, blk *BlockNode, blockTop, estH float32, props contracts.BlockEditorProps, depth int) {
	prevIdx, prevID, prevTop, prevEst, prevKnown, prevHas := e.curTopBlockIdx, e.curTopBlockID, e.curTopBlockTopY, e.curTopBlockEstH, e.curTopBlockKnownH, e.hasCurTopBlock
	e.curTopBlockIdx = idx
	e.curTopBlockID = ""
	if blk != nil {
		e.curTopBlockID = blk.ID
	}
	e.curTopBlockTopY = blockTop
	e.curTopBlockEstH = estH
	e.curTopBlockKnownH = 0
	e.hasCurTopBlock = true
	e.renderBlockItem(c, parent, list, idx, blk, props, depth)
	e.curTopBlockIdx, e.curTopBlockID, e.curTopBlockTopY, e.curTopBlockEstH, e.curTopBlockKnownH, e.hasCurTopBlock = prevIdx, prevID, prevTop, prevEst, prevKnown, prevHas
}

func (e *BlockEditor) renderBlockListIn(c *ui.Context, parent *BlockNode, list *[]*BlockNode, props contracts.BlockEditorProps, depth int) {
	if list == nil {
		return
	}
	gap := float32(2)
	if props.Compact {
		gap = 1
	}
	col := ui.Column(c).Gap(gap)
	colBounds := col.Bounds()
	col.Children(func() {
		blocks := e.acquireBlockSlice(*list)
		defer e.releaseBlockSlice(blocks)
		useTopVirt := depth == 0 && parent == nil && !props.Compact &&
			len(blocks) > editorTopLevelVirtThreshold &&
			e.frameViewportH > 0
		useToggleVirt := !useTopVirt && depth > 0 && parent != nil && isToggleContentType(parent.Type) &&
			!props.Compact && e.renderingTableID == "" &&
			len(blocks) > editorTopLevelVirtThreshold &&
			e.frameViewportH > 0
		if useToggleVirt {
			pinned := e.containerPinnedChildIDs(parent)
			containerStartEstY := e.frameEstY
			var relTop float32
			if colBounds.W > 0 || colBounds.H > 0 {
				relTop = e.frameScrollTopY - colBounds.Y
				if e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0 {
					containerStartEstY = colBounds.Y - e.outerContentOrigin.Y
				}
			} else {
				relTop = e.scroll.Y - containerStartEstY
			}
			viewTop := relTop - 600
			viewBot := relTop + max(e.frameViewportH, 600) + 800
			curY := float32(0)
			skippedStart := -1
			skippedH := float32(0)
			skippedCount := 0
			flushSkipped := func() {
				if skippedCount > 0 {
					totalH := skippedH + float32(skippedCount-1)*gap
					if totalH > 0 {
						ui.Box(c.Key("ed-toggle-virt-" + parent.ID + "-" + itoa(skippedStart))).Height(totalH).Shrink(0)
					}
					skippedStart = -1
					skippedH = 0
					skippedCount = 0
				}
			}
			lastIdx := len(blocks) - 1
			for idx, blk := range blocks {
				if blk == nil {
					continue
				}
				estH := e.estimateToggleChildHeight(blk)
				inView := (curY+estH >= viewTop && curY <= viewBot) || idx == 0 || idx == lastIdx || pinned[blk.ID]
				if !inView {
					if skippedStart < 0 {
						skippedStart = idx
					}
					skippedH += estH
					skippedCount++
					curY += estH + gap
					continue
				}
				flushSkipped()
				e.frameEstY = containerStartEstY + curY
				e.renderBlockItem(c, parent, list, idx, blk, props, depth)
				if h, ok := e.toggleChildHeights[blk.ID]; ok && h > 0 {
					curY += h + gap
				} else {
					curY += estH + gap
				}
			}
			flushSkipped()
			e.frameEstY = containerStartEstY + curY
			return
		}
		if !useTopVirt {
			isTop := depth == 0 && parent == nil
			for idx, blk := range blocks {
				if blk == nil {
					continue
				}
				if isTop {
					estH := e.estimateTopLevelBlockHeight(blk)
					e.renderTopBlockItem(c, parent, list, idx, blk, e.frameEstY, estH, props, depth)
				} else {
					e.renderBlockItem(c, parent, list, idx, blk, props, depth)
				}
			}
			return
		}
		e.topLevelVirtActiveThisFrame = true
		e.ensureTopBIT(blocks, gap)

		pinned := e.topLevelPinnedIDs(blocks)
		scrollInPaper := max(float32(0), e.scroll.Y-e.frameHeaderH)
		viewTop := scrollInPaper - 600
		viewBot := scrollInPaper + max(e.frameViewportH, 600) + 800
		firstVis, lastVis := e.topBIT.visibleRange(viewTop, viewBot)

		n := len(blocks)
		lastIdx := n - 1
		extras := e.virtExtraIndices[:0]
		extras = append(extras, 0)
		if lastIdx > 0 {
			extras = append(extras, lastIdx)
		}
		for id := range pinned {
			if loc, ok := e.doc.FindBlock(id); ok && loc.Parent == nil && loc.Index >= 0 && loc.Index < n {
				extras = append(extras, loc.Index)
			}
		}
		slices.Sort(extras)
		extras = slices.Compact(extras)
		e.virtExtraIndices = extras

		emitSpacer := func(lo, hi int) {
			if hi <= lo {
				return
			}
			keyStart := lo
			if e.topBIT.hasNil {
				found := false
				for i := lo; i < hi; i++ {
					if blocks[i] != nil {
						keyStart = i
						found = true
						break
					}
				}
				if !found {
					return
				}
			}
			totalH := float32(e.topBIT.rangeSum(lo, hi)) - gap
			if totalH > 0 {
				ui.Box(c.Key("ed-virt-gap-" + itoa(keyStart))).Height(totalH).Shrink(0)
			}
		}

		cursor := 0
		var bitDelta float64
		renderAt := func(idx int) {
			if idx < cursor || idx >= n {
				return
			}
			blk := blocks[idx]
			if blk == nil {
				return
			}
			emitSpacer(cursor, idx)
			prevSlot := e.topBIT.values[idx]
			blockTop := e.frameHeaderH + float32(e.topBIT.prefixSum(idx)-bitDelta)
			estH := max(float32(0), float32(prevSlot)-gap)
			e.frameEstY = blockTop
			e.renderTopBlockItem(c, parent, list, idx, blk, blockTop, estH, props, depth)
			if e.topBITValid && idx < e.topBIT.n && e.topBITDoc == e.doc {
				if h, ok := e.topBlockHeights[blk.ID]; ok && h > 0 {
					e.topBIT.set(idx, float64(h)+float64(gap))
				}
				bitDelta += e.topBIT.values[idx] - prevSlot
				e.topBITMeasuredLen = len(e.topBlockHeights)
			}
			cursor = idx + 1
		}

		for _, idx := range extras {
			if firstVis <= lastVis && idx >= firstVis {
				break
			}
			renderAt(idx)
		}
		if firstVis <= lastVis {
			for idx := firstVis; idx <= lastVis; idx++ {
				renderAt(idx)
			}
		}
		for _, idx := range extras {
			if firstVis <= lastVis && idx <= lastVis {
				continue
			}
			renderAt(idx)
		}
		emitSpacer(cursor, n)
		e.frameEstY = e.frameHeaderH + float32(e.topBIT.prefixSum(n))
	})
}

func isVisualBreathingBlock(t string) bool {
	switch t {
	case "moteImage", "moteWhiteboard", "callout", "codeBlock", "table", "blockMath", "htmlBlock", "moteAttachment", "moteCollection", "moteEmbed":
		return true
	default:
		return false
	}
}

func isRichTextBlock(t string) bool {
	switch t {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary":
		return true
	default:
		return false
	}
}

func isLeafNonTextBlock(b *BlockNode) bool {
	if b == nil {
		return false
	}
	switch b.Type {
	case "moteImage", "moteWhiteboard", "horizontalRule", "blockMath", "htmlBlock", "moteAttachment", "moteCollection", "moteEmbed":
		return true
	}
	return !isInlineBearingBlock(b.Type) && len(b.Children) == 0
}

func isNonTextSelectableBlock(t string) bool {
	switch t {
	case "moteImage", "moteWhiteboard", "horizontalRule", "blockMath", "htmlBlock", "moteAttachment", "codeBlock", "table", "moteCollection", "moteEmbed":
		return true
	default:
		return false
	}
}

func blockHighlightRadius(blk *BlockNode) float32 {
	if blk == nil {
		return design.SurfaceRadiusControl()
	}
	switch blk.Type {
	// Tier 4: Interactive Embeds
	case "moteCollection", "moteWhiteboard", "htmlBlock":
		return design.SurfaceRadiusCard()
	// Tier 1: Prose & Flow
	case "paragraph", "heading", "toggleHeading", "toggleBlock",
		"toggleHeadingSummary", "toggleBlockSummary",
		"bulletList", "orderedList", "taskList", "listItem", "taskItem",
		"blockquote", "columnList", "column", "horizontalRule":
		return design.SurfaceRadiusControl()
	// Tier 2/3: Content Frames, Media & default unsupported blocks
	default:
		return design.SurfaceRadiusBlock()
	}
}

func isBlockSelectable(b *BlockNode) bool {
	return b != nil && (isNonTextSelectableBlock(b.Type) || isLeafNonTextBlock(b))
}

func (e *BlockEditor) selectBlock(blkID string) {
	if blkID == "" {
		return
	}
	if e.suppressSelectBlockFrames > 0 && e.suppressSelectBlockID == blkID {
		e.suppressSelectBlockID = ""
		e.suppressSelectBlockFrames = 0
		return
	}
	e.closeInlineMenus()
	e.blockMenuID = ""
	e.blockMenuSubTurn = false
	e.calloutMenuID = ""
	e.codeLangMenuID = ""
	e.closeTableMenu()
	e.toolbarDropdown = tbDropNone
	e.clearMultiBlockSelection()
	e.selectedBlockID = blkID
	e.dismissedSelectedBlockID = ""
	e.focusedBlockID = ""
	e.requestFocusBlockID = ""
	e.requestSelectFocusID = blkID
	e.invalidate()
}

func blockDisplayName(t string) string {
	switch t {
	case "paragraph":
		return "Paragraph"
	case "heading":
		return "Heading"
	case "toggleHeading", "toggleHeadingSummary":
		return "Toggle heading"
	case "toggleBlock", "toggleBlockSummary":
		return "Toggle list"
	case "bulletList":
		return "Bulleted list"
	case "orderedList":
		return "Numbered list"
	case "taskList":
		return "To-do list"
	case "listItem":
		return "List item"
	case "taskItem":
		return "To-do item"
	case "blockquote":
		return "Quote"
	case "callout":
		return "Callout"
	case "columnList":
		return "Columns"
	case "column":
		return "Column"
	case "moteImage":
		return "Image"
	case "moteWhiteboard":
		return "Canvas"
	case "horizontalRule":
		return "Divider"
	case "blockMath":
		return "Math equation"
	case "htmlBlock":
		return "HTML block"
	case "moteAttachment":
		return "Attachment"
	case "codeBlock":
		return "Code block"
	case "table":
		return "Table"
	case "moteCollection":
		return "Collection"
	case "moteEmbed":
		return "Embedded note"
	default:
		return "Block"
	}
}

// renderBlockItem wraps a block with structured calm hover gutter handles (+ / ⋮⋮), drag-and-drop
// reorder target, scroll-into-view, visual-block breathing rhythm, non-text selection ring, and TOC/Find pulse.
func (e *BlockEditor) renderBlockItem(c *ui.Context, parent *BlockNode, list *[]*BlockNode, idx int, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	c.Key(blk.ID)
	row := ui.Column(c).Radius(design.SurfaceRadiusControl())
	if !props.Compact && isVisualBreathingBlock(blk.Type) {
		// Inside-item vertical padding around visual blocks so hover detection has zero dead-zones.
		if depth == 0 {
			row.Padding(6, 0, 6, 0)
		} else {
			row.Padding(4, 0, 4, 0)
		}
	}
	isColList := blk.Type == "columnList"
	isListContainer := isFlatListContainer(blk.Type)
	if depth == 0 && !isListContainer {
		row.ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
				if ev.Mods == ui.Shift {
					anchor := e.multiSelAnchorID
					if anchor == "" {
						anchor = e.focusedBlockID
					}
					if anchor == "" {
						anchor = e.selectedBlockID
					}
					if anchor != "" {
						aUnit, _, okA := e.selectableUnitForID(anchor)
						bUnit, _, okB := e.selectableUnitForID(blk.ID)
						if okA && okB && (aUnit.ID != bUnit.ID || len(e.selectedBlockIDs) > 0) {
							if e.setMultiBlockRange(aUnit.ID, bUnit.ID) {
								// Prevent non-text child click handlers on this same Shift+Click
								// from invoking selectBlock() and wiping out the new range.
								e.suppressSelectBlockID = blk.ID
								e.suppressSelectBlockFrames = 2
								e.requestMultiSelFocus = true
							}
						}
					}
					return
				}
				if len(e.selectedBlockIDs) > 0 {
					e.clearMultiBlockSelection()
					e.invalidate()
				}
			}
		})
	}

	if e.scrollNearestBlockID == blk.ID {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
		e.scrollNearestBlockID = ""
	}

	isPulsing := e.pulseBlockID == blk.ID
	if isPulsing && c.Now().Sub(e.pulseStart) >= 1200*time.Millisecond {
		e.pulseBlockID = ""
		isPulsing = false
	}

	reserveGutter := !props.ReadOnly && !props.Compact && !isColList
	if reserveGutter && depth > 0 && parent != nil &&
		(parent.Type == "blockquote" || parent.Type == "callout") &&
		len(*list) == 1 && blk.Type == "paragraph" {
		// Single-paragraph Quote / Callout behaves as one top-level block for handle actions.
		reserveGutter = false
	}
	// List containers delegate per-item '+' and '⋮⋮' gutter handles to each listItem / taskItem.
	showGutter := reserveGutter && !isListContainer

	inCol := parent != nil && parent.Type == "column" && e.renderingColList != nil
	colIdx := -1
	if inCol {
		colIdx = e.renderingColIdx
	}

	lineLeftPad := float32(0)
	if reserveGutter {
		if depth == 0 || (inCol && colIdx == 0) {
			lineLeftPad = EditorTopHandleGutterWidth
		} else if inCol && colIdx > 0 {
			lineLeftPad = columnInnerGutterW
		}
	}

	if !props.ReadOnly && !isColList && !isListContainer {
		activeDragID := e.draggingBlockID
		if activeDragID == "" {
			activeDragID = e.pressedHandleBlockID
		}
		var overSide blockDropSide
		if _, over := ui.DragOver[state.DragBlockPayload](row); over && activeDragID != "" && activeDragID != blk.ID {
			overSide = e.computeBlockDropSide(row, parent, list, idx, blk, depth, lineLeftPad, activeDragID)
			if overSide != dropNone {
				e.lastDropTargetID = blk.ID
				e.lastDropSide = overSide
			}
		}
		if overSide != dropNone {
			indicatorCol := design.ColorBrandAccent()
			padL := lineLeftPad
			sideSnap := overSide
			row.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				switch sideSnap {
				case dropColumnLeft:
					ix := r.X + max(0, padL-3)
					pt.Fill(ui.Rect{X: ix, Y: r.Y + 1, W: 2.5, H: max(4, r.H-2)}, indicatorCol, 1.25)
				case dropColumnRight:
					ix := max(r.X, r.X+r.W-2.5)
					pt.Fill(ui.Rect{X: ix, Y: r.Y + 1, W: 2.5, H: max(4, r.H-2)}, indicatorCol, 1.25)
				case dropBefore:
					pt.Fill(ui.Rect{X: r.X + padL, Y: r.Y, W: max(0, r.W-padL), H: 2}, indicatorCol, 1)
				case dropAfter:
					pt.Fill(ui.Rect{X: r.X + padL, Y: max(r.Y, r.Y+r.H-2), W: max(0, r.W-padL), H: 2}, indicatorCol, 1)
				}
			})
		}
		if payload, dropped := ui.Drop[state.DragBlockPayload](row); dropped {
			srcID := activeDragID
			if srcID == "" && payload.NoteID == e.noteID && payload.BlockIndex >= 0 && payload.BlockIndex < len(*list) {
				srcID = (*list)[payload.BlockIndex].ID
			}
			dropSide := e.computeBlockDropSide(row, parent, list, idx, blk, depth, lineLeftPad, srcID)
			if dropSide == dropNone && e.lastDropTargetID == blk.ID && e.lastDropSide != dropNone {
				dropSide = e.lastDropSide
			}
			if dropSide == dropNone {
				dropSide = dropBefore
			}
			e.draggingBlockID = ""
			e.pressedHandleBlockID = ""
			e.lastDropTargetID = ""
			e.lastDropSide = dropNone
			if srcID != "" && srcID != blk.ID {
				e.mutateStructural(props, func() bool {
					return e.doc.MoveBlockToTarget(srcID, blk.ID, dropSide)
				})
			}
		}
	}

	isHovered := row.Hovered()
	rowBounds := row.Bounds()
	if e.scrollTargetBlockID == blk.ID || e.scrollTargetSettleID == blk.ID {
		e.applyScrollTargetForBlock(c, blk.ID, row, rowBounds)
	}
	topIdx, topY, topEst, hasTop := e.curTopBlockIdx, e.curTopBlockTopY, e.curTopBlockEstH, e.hasCurTopBlock
	isTopLevel := depth == 0 && parent == nil
	isContainer := len(blk.Children) > 0
	anchorTop := topY
	if isTopLevel {
		anchorTop = e.computeTopBlockAnchorTop(topY, rowBounds)
	}
	isHeavyEmbed := isHeavyEmbedBlockType(blk.Type)
	wasHeavyMounted := isHeavyEmbed && e.heavyEmbedMounted[blk.ID]
	var topKnownH float32
	var topGatedOffscreen bool
	isSelected := e.selectedBlockID == blk.ID && e.mathEditBlockID != blk.ID
	isMultiSelected := !isListContainer && e.selectedBlockIDs[blk.ID]
	blockMenuOpen := e.blockMenuID == blk.ID

	row.Children(func() {
		line := ui.Row(c).AlignItems(ui.Start)
		if lineLeftPad > 0 {
			line.Padding(0, 0, 0, lineLeftPad)
		}
		line.Children(func() {
			savedInner := e.innerHoveredThisFrame
			e.innerHoveredThisFrame = false

			highlightRad := blockHighlightRadius(blk)
			body := ui.Column(c.Key("blk-body")).Grow(1).Shrink(1).MinWidth(0)
			bodyBounds := body.Bounds()
			if depth == 0 && parent == nil && !isListContainer {
				e.recordSelectableRect(blk.ID, bodyBounds)
			}
			if wasHeavyMounted {
				// Bounds() reports the previous frame's layout, which was live. Recording before
				// renderBlockContent ensures an immediate offscreen transition uses the exact latest
				// live inner height without ever feeding row's vertical breathing padding back in.
				if bodyBounds.H > 0 {
					e.recordEmbedInnerHeight(blk.ID, bodyBounds.H)
				}
				if isTopLevel && rowBounds.H > 0 {
					if hasTop {
						e.recordTopBlockHeightAt(topIdx, blk.ID, anchorTop, topEst, rowBounds.H)
					} else {
						e.recordTopBlockHeight(blk.ID, rowBounds.H)
					}
				} else if depth > 0 && parent != nil && isToggleContentType(parent.Type) && rowBounds.H > 0 {
					e.recordToggleChildHeight(blk.ID, rowBounds.H)
				}
			}
			// table paints its combined overlay directly on hsc (wrapping the grid, excluding "+" strips);
			// moteImage paints its combined overlay directly on its rendered image frame / state card.
			selfPaintedOverlay := blk.Type == "table" || blk.Type == "moteImage"
			selTarget := float32(0)
			if isMultiSelected && !selfPaintedOverlay {
				selTarget = 1
			}
			selAlpha := selTarget
			if !isListContainer && !selfPaintedOverlay && !c.Preferences().ReduceMotion && !c.Instant() {
				selAlpha = body.AnimateTo("sel-alpha", selTarget, design.AnimMicro)
			}
			if blockMenuOpen && !selfPaintedOverlay && !isSelected && selAlpha <= 0.01 {
				body.Radius(highlightRad).Background(theme.BlockHover())
			} else if isPulsing && !isSelected && selAlpha <= 0.01 {
				pulseStart := e.pulseStart
				pulseCol := theme.Primary()
				pulseID := blk.ID
				// Paint underneath children via Draw so the combined DrawOver never overwrites the pulse or pt.After timer.
				body.Draw(func(pt *ui.Painter, r ui.Rect) {
					elapsed := pt.Now().Sub(pulseStart)
					if elapsed < 0 {
						elapsed = 0
					}
					if elapsed < 1200*time.Millisecond {
						alpha := float32(1.0 - float64(elapsed)/float64(1200*time.Millisecond))
						pt.Fill(r, design.Alpha(pulseCol, 0.14*alpha), highlightRad)
						pt.After(40 * time.Millisecond)
					} else if e.pulseBlockID == pulseID {
						e.pulseBlockID = ""
					}
				})
			}
			if !selfPaintedOverlay {
				cmtDec := e.computeBlockCommentDecoration(blk, parent, len(*list), body.Hovered(), props)
				paintCombinedBlockOverlay(body, highlightRad, selAlpha, isSelected, false, cmtDec)
			}
			if !props.ReadOnly && isBlockSelectable(blk) {
				body.TabStop(false).FocusRing(false)
				if e.requestSelectFocusID == blk.ID {
					body.Focus()
					e.requestSelectFocusID = ""
				}
				if body.Focused() && e.requestFocusBlockID == "" && e.requestSelectFocusID == "" {
					e.selectedBodyFocusedThisFrame = true
					e.lastSelectedFocusedID = blk.ID
					if len(e.selectedBlockIDs) == 0 && e.dismissedSelectedBlockID != blk.ID && e.selectedBlockID != blk.ID {
						e.selectedBlockID = blk.ID
						e.recordIfBlockBufferDirty(e.focusedBlockID)
						e.focusedBlockID = ""
						e.closeInlineMenus()
					}
					e.anyEditorFocused = true
				} else if !body.Focused() && e.dismissedSelectedBlockID == blk.ID {
					e.dismissedSelectedBlockID = ""
				}
				if e.selectedBlockID == blk.ID {
					if b := body.Bounds(); b.W > 0 || b.H > 0 {
						e.selectedBlockAnchorRect = b
					}
				}
				body.HandleInput(func(ev ui.InputEvent) bool {
					return e.handleSelectedBlockInput(c, blk, ev, props)
				})
			}
			body.Children(func() {
				savedParent := e.renderingParent
				savedBodyBounds := e.curBlockBodyBounds
				savedGated := e.curBlockGatedOffscreen
				if isTopLevel && hasTop {
					e.curTopBlockKnownH = 0
				}
				e.renderingParent = parent
				e.curBlockBodyBounds = bodyBounds
				e.curBlockGatedOffscreen = false
				e.renderBlockContent(c, blk, props, depth)
				gatedOffscreen := e.curBlockGatedOffscreen
				if isTopLevel && hasTop {
					topKnownH = e.curTopBlockKnownH
					topGatedOffscreen = gatedOffscreen
				}
				e.renderingParent = savedParent
				e.curBlockBodyBounds = savedBodyBounds
				e.curBlockGatedOffscreen = savedGated
				if isHeavyEmbed {
					if gatedOffscreen {
						delete(e.heavyEmbedMounted, blk.ID)
					} else {
						if e.heavyEmbedMounted == nil {
							e.heavyEmbedMounted = make(map[string]bool, 8)
						}
						e.heavyEmbedMounted[blk.ID] = true
						if e.frameHeavyEmbedSeen == nil {
							e.frameHeavyEmbedSeen = make(map[string]struct{}, 8)
						}
						e.frameHeavyEmbedSeen[blk.ID] = struct{}{}
					}
				}
			})
			childClaimedHover := e.innerHoveredThisFrame

			thisClaimed := false
			if showGutter {
				thisClaimed = e.renderBlockHandle(c, parent, idx, blk, props, depth, inCol, colIdx, isHovered && !childClaimedHover, blockMenuOpen)
			}
			if b := line.Bounds(); b.W > 0 || b.H > 0 {
				e.recordCommentBlockAnchor(blk, b)
			}
			e.innerHoveredThisFrame = savedInner || childClaimedHover || thisClaimed
		})
	})
	if isTopLevel {
		if !isHeavyEmbed && rowBounds.H > 0 {
			if hasTop {
				e.recordTopBlockHeightAt(topIdx, blk.ID, anchorTop, topEst, rowBounds.H)
			} else {
				e.recordTopBlockHeight(blk.ID, rowBounds.H)
			}
		}
		if hasTop {
			persistMeasured := !isHeavyEmbed || !topGatedOffscreen
			enteringLiveHeavy := isHeavyEmbed && !wasHeavyMounted && !topGatedOffscreen
			e.applyTopBlockKnownHeight(topIdx, blk.ID, isContainer, anchorTop, topEst, rowBounds.H, topKnownH, persistMeasured, enteringLiveHeavy)
		}
	} else if depth > 0 && parent != nil && !isHeavyEmbed && isToggleContentType(parent.Type) && rowBounds.H > 0 {
		e.recordToggleChildHeight(blk.ID, rowBounds.H)
	}
}

func (e *BlockEditor) computeBlockDropSide(
	row ui.Element,
	parent *BlockNode,
	list *[]*BlockNode,
	idx int,
	blk *BlockNode,
	depth int,
	lineLeftPad float32,
	srcID string,
) blockDropSide {
	if blk == nil || blk.Type == "columnList" || srcID == "" || srcID == blk.ID {
		return dropNone
	}
	b := row.Bounds()
	px, py, ok := row.PointerPosition()
	if !ok {
		return dropNone
	}
	w := b.W
	h := b.H
	if w <= 0 {
		w = 400
	}
	if h <= 0 {
		h = 26
	}

	// 1. Top-level block: left/right 28pt edge creates a 2-column columnList.
	if depth == 0 && parent == nil {
		if px <= lineLeftPad+topLevelColDropEdgeW {
			return dropColumnLeft
		}
		if px >= w-topLevelColDropEdgeW {
			return dropColumnRight
		}
	} else if parent != nil && parent.Type == "column" && e.renderingColList != nil {
		// 2. Block inside a column: far left/right 24pt edge inserts a sibling column (up to maxColumns = 4).
		cl := e.renderingColList
		canAddCol := len(cl.Children) < maxColumns
		if !canAddCol {
			if srcLoc, okS := e.doc.FindBlock(srcID); okS && srcLoc.Parent != nil && srcLoc.Parent.Type == "column" &&
				len(srcLoc.Parent.Children) == 1 && slices.Contains(cl.Children, srcLoc.Parent) {
				canAddCol = true
			}
		}
		if canAddCol {
			if px <= lineLeftPad+nestedColDropEdgeW {
				return dropColumnLeft
			}
			if px >= w-nestedColDropEdgeW {
				return dropColumnRight
			}
		}
	}

	// 3. Normal body region: vertical before/after reorder or move across columns/containers.
	if list != nil {
		if srcLoc, okS := e.doc.FindBlock(srcID); okS && srcLoc.List == list {
			if srcLoc.Index < idx && py >= h*0.35 {
				return dropAfter
			}
			if srcLoc.Index > idx && py <= h*0.65 {
				return dropBefore
			}
		}
	}
	if py < h*0.5 {
		return dropBefore
	}
	return dropAfter
}

func handleTopMargin(blk *BlockNode, compact bool) float32 {
	if blk == nil {
		return 2
	}
	var m float32 = 2
	switch blk.Type {
	case "heading":
		switch blk.HeadingLevel() {
		case 1:
			m = 16
		case 2:
			m = 13
		case 3:
			m = 8
		default:
			m = 6
		}
	case "toggleHeading":
		base := toggleHeadingTopPad(blk, true, compact)
		switch blk.HeadingLevel() {
		case 1:
			return base + 4
		case 2:
			return base + 2
		default:
			return base
		}
	case "table":
		if compact {
			return 2
		}
		return tableTopHandleStripH + 6
	case "callout", "moteAttachment":
		m = 8
	}
	if compact {
		return m * 0.5
	}
	return m
}

func nestedGutterLeftOffset(parent *BlockNode, depth int) float32 {
	if depth <= 0 {
		return 0
	}
	if parent != nil {
		switch parent.Type {
		case "callout":
			return -99
		case "blockquote":
			return -65
		}
	}
	return -46
}

func (e *BlockEditor) renderBlockHandle(
	c *ui.Context,
	parent *BlockNode,
	idx int,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	depth int,
	inCol bool,
	colIdx int,
	isHovered bool,
	menuOpen bool,
) bool {
	const gutterW float32 = 44
	topM := handleTopMargin(blk, props.Compact)
	leftOff := float32(0)
	slotW := gutterW
	rightBridge := float32(0)
	slotGap := float32(1)
	if inCol && colIdx == 0 {
		leftOff = 0
		slotW = gutterW
	} else if inCol && colIdx > 0 {
		leftOff = 0
		slotW = columnInnerSlotW
		slotGap = 0
	} else if depth > 0 {
		leftOff = nestedGutterLeftOffset(parent, depth)
		if gap := -leftOff - gutterW; gap > 0 {
			slotW = -leftOff
			rightBridge = gap
		}
	}
	return e.renderBlockHandleSlot(c, parent, idx, blk, props, leftOff, topM, slotW, rightBridge, slotGap, isHovered, menuOpen)
}

func (e *BlockEditor) renderBlockHandleSlot(
	c *ui.Context,
	parent *BlockNode,
	idx int,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	leftOff float32,
	topM float32,
	slotW float32,
	rightBridge float32,
	slotGap float32,
	isHovered bool,
	menuOpen bool,
) bool {
	slot := ui.Row(c.Key("blk-gutter-"+blk.ID)).
		Absolute().
		Left(leftOff).
		Top(topM).
		Width(slotW).
		Height(design.HandleH).
		Padding(0, rightBridge, 0, 0).
		Gap(slotGap).
		Justify(ui.End).
		AlignItems(ui.Center).
		Shrink(0)

	slotHovered := slot.Hovered()
	slashTargetID := blk.ID
	if (blk.Type == "listItem" || blk.Type == "taskItem") && len(blk.Children) > 0 && blk.Children[0] != nil {
		slashTargetID = blk.Children[0].ID
	}
	slashFromHandle := e.slashMenu.open && e.slashMenu.fromHandle && (e.slashMenu.blockID == blk.ID || e.slashMenu.blockID == slashTargetID)
	showHandle := ((isHovered || slotHovered) && !e.typingHideHandles) || menuOpen || e.draggingBlockID == blk.ID || e.pressedHandleBlockID == blk.ID || slashFromHandle
	if !showHandle {
		return false
	}

	slot.Children(func() {
		var addRect, gripRect ui.Rect
		gutterFade := design.WithMotion(c, ui.ElementTransition{
			Duration:     90 * time.Millisecond,
			ExitDuration: 75 * time.Millisecond,
			Ease:         ui.EaseOut,
			Colors:       true,
			Enter:        &ui.Motion{Opacity: 0},
			Exit:         &ui.Motion{Opacity: 0},
		})

		// 1. Calm borderless "+" button (20x22, Radius 5, muted foreground, wash hover only)
		addBtn := ui.ButtonBase(c.Key("blk-add-" + blk.ID)).
			Width(20).
			Height(22).
			Radius(5).
			Center().
			Shrink(0).
			FocusRing(false).
			KeepFocus().
			Cursor(ui.CursorPointer).
			Label("Add block below").
			Tooltip("Click to add below").
			Transition(gutterFade)
		if addBtn.Hovered() || slashFromHandle {
			addBtn.Background(design.ColorWashHover())
		}
		addBtn.OnClick(func() {
			e.blockMenuID = ""
			e.blockMenuSubTurn = false
			e.calloutMenuID = ""
			e.codeLangMenuID = ""
			e.closeTableMenu()

			if blk.Type == "listItem" || blk.Type == "taskItem" {
				if len(blk.Children) == 1 && blk.Children[0].IsEmptyParagraph() {
					p := blk.Children[0]
					if e.slashMenu.open && e.slashMenu.fromHandle && e.slashMenu.blockID == p.ID {
						e.slashMenu.open = false
						e.slashMenu.fromHandle = false
						e.invalidate()
						return
					}
					e.slashMenu = slashMenuState{
						open:             true,
						blockID:          p.ID,
						startRune:        0,
						endRune:          0,
						query:            "",
						selectedIdx:      0,
						fromHandle:       true,
						handleAnchorRect: addRect,
					}
					e.focusedBlockID = p.ID
					e.requestFocusBlockID = p.ID
					e.invalidate()
					return
				}
				var newP *BlockNode
				e.mutateStructural(props, func() bool {
					itemLoc, okItem := e.doc.FindBlock(blk.ID)
					if !okItem || itemLoc.List == nil {
						return false
					}
					newP = NewParagraphBlock("")
					newItem := &BlockNode{
						ID:       nextBlockID(),
						Type:     blk.Type,
						Children: []*BlockNode{newP},
					}
					if blk.Type == "taskItem" {
						newItem.Attrs = map[string]any{"checked": false}
					}
					*itemLoc.List = slices.Insert(*itemLoc.List, itemLoc.Index+1, newItem)
					return true
				})
				if newP != nil {
					e.rebuildRichStateFromAST(newP, 0)
					anchor := addRect
					if anchor.H > 0 {
						anchor.Y += anchor.H + 4
					}
					e.slashMenu = slashMenuState{
						open:             true,
						blockID:          newP.ID,
						startRune:        0,
						endRune:          0,
						query:            "",
						selectedIdx:      0,
						fromHandle:       true,
						handleAnchorRect: anchor,
					}
					e.focusedBlockID = newP.ID
					e.requestFocusBlockID = newP.ID
					e.invalidate()
				}
				return
			}

			if blk.IsEmptyParagraph() {
				if e.slashMenu.open && e.slashMenu.fromHandle && e.slashMenu.blockID == blk.ID {
					e.slashMenu.open = false
					e.slashMenu.fromHandle = false
					e.invalidate()
					return
				}
				e.slashMenu = slashMenuState{
					open:             true,
					blockID:          blk.ID,
					startRune:        0,
					endRune:          0,
					query:            "",
					selectedIdx:      0,
					fromHandle:       true,
					handleAnchorRect: addRect,
				}
				e.focusedBlockID = blk.ID
				e.requestFocusBlockID = blk.ID
				e.invalidate()
				return
			}

			var newP *BlockNode
			e.mutateStructural(props, func() bool {
				newP = NewParagraphBlock("")
				if (blk.Type == "toggleHeading" || blk.Type == "toggleBlock") && blk.IsToggleOpen() {
					ensureToggleChildren(blk)
					if _, content := blk.ToggleParts(); content != nil {
						content.Children = append([]*BlockNode{newP}, content.Children...)
						return true
					}
				}
				e.doc.InsertBlockAfter(blk.ID, newP)
				return true
			})
			if newP != nil {
				e.rebuildRichStateFromAST(newP, 0)
				anchor := addRect
				if anchor.H > 0 {
					anchor.Y += anchor.H + 4
				}
				e.slashMenu = slashMenuState{
					open:             true,
					blockID:          newP.ID,
					startRune:        0,
					endRune:          0,
					query:            "",
					selectedIdx:      0,
					fromHandle:       true,
					handleAnchorRect: anchor,
				}
				e.focusedBlockID = newP.ID
				e.requestFocusBlockID = newP.ID
				e.invalidate()
			}
		})
		addBtn.Children(func() {
			design.Icon(c, "plus", 13, design.ColorMutedForeground())
		})

		// 2. Calm borderless "⋮⋮" drag & options handle (18x22, Radius 5, muted foreground, wash hover only)
		gripBtn := ui.ButtonBase(c.Key("blk-handle-" + blk.ID)).
			Width(18).
			Height(22).
			Radius(5).
			Transition(gutterFade).
			Center().
			Shrink(0).
			FocusRing(false).
			KeepFocus().
			Cursor(ui.CursorGrab).
			Label("Drag or click for options").
			Tooltip("Drag to move · Click for options").
			Drag(state.DragBlockPayload{NoteID: e.noteID, BlockIndex: idx})
		if gripBtn.Hovered() || menuOpen {
			gripBtn.Background(design.ColorWashHover())
		}
		if gripBtn.Pressed() {
			e.pressedHandleBlockID = blk.ID
			e.handlePressedThisFrame = true
		}
		if gripBtn.Dragging() {
			e.draggingBlockID = blk.ID
			e.dragActiveThisFrame = true
		}
		gripBtn.OnClick(func() {
			if e.blockMenuID == blk.ID {
				e.blockMenuID = ""
				e.blockMenuSubTurn = false
			} else {
				e.slashMenu.open = false
				e.slashMenu.fromHandle = false
				e.calloutMenuID = ""
				e.codeLangMenuID = ""
				e.closeTableMenu()
				e.blockMenuID = blk.ID
				e.blockMenuSubTurn = false
				e.blockMenuIdx = 0
				e.blockMenuSubIdx = 0
				e.blockMenuAnchorRect = gripRect
			}
			e.invalidate()
		})
		gripBtn.Children(func() {
			design.Icon(c, "grip-vertical", 13, design.ColorMutedForeground())
		})

		addRect = addBtn.Bounds()
		if addRect.W == 0 && addRect.H == 0 {
			addRect = slot.Bounds()
		}
		gripRect = gripBtn.Bounds()
		if gripRect.W == 0 && gripRect.H == 0 {
			gripRect = slot.Bounds()
		}
		if e.blockMenuID == blk.ID && (gripRect.W > 0 || gripRect.H > 0) {
			e.blockMenuAnchorRect = gripRect
		}
		if slashFromHandle && (addRect.W > 0 || addRect.H > 0) {
			e.slashMenu.handleAnchorRect = addRect
		}
	})
	_ = parent
	return true
}

type blockTurnItem struct {
	Kind  string
	Icon  string
	Label string
}

func blockTurnIntoItems() []blockTurnItem {
	return []blockTurnItem{
		{Kind: "paragraph", Icon: "type", Label: "Text"},
		{Kind: "h1", Icon: "heading-1", Label: "Heading 1"},
		{Kind: "h2", Icon: "heading-2", Label: "Heading 2"},
		{Kind: "h3", Icon: "heading-3", Label: "Heading 3"},
		{Kind: "toggleBlock", Icon: "chevron-right", Label: "Toggle list"},
		{Kind: "toggleH1", Icon: "heading-1", Label: "Toggle heading 1"},
		{Kind: "toggleH2", Icon: "heading-2", Label: "Toggle heading 2"},
		{Kind: "toggleH3", Icon: "heading-3", Label: "Toggle heading 3"},
		{Kind: "taskList", Icon: "todo", Label: "To-do list"},
		{Kind: "bulletList", Icon: "list", Label: "Bulleted list"},
		{Kind: "orderedList", Icon: "list-ordered", Label: "Numbered list"},
		{Kind: "blockquote", Icon: "quote", Label: "Quote"},
		{Kind: "callout", Icon: "callout", Label: "Callout"},
		{Kind: "codeBlock", Icon: "braces", Label: "Code block"},
		{Kind: "columns2", Icon: "columns-2", Label: "Two columns"},
		{Kind: "columns3", Icon: "columns-3", Label: "Three columns"},
	}
}

func blockMatchesTurnKind(blk *BlockNode, kind string) bool {
	if blk == nil {
		return false
	}
	switch kind {
	case "paragraph":
		return blk.Type == "paragraph"
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return blk.Type == "heading" && blk.HeadingLevel() == int(kind[1]-'0')
	case "toggleBlock":
		return blk.Type == "toggleBlock"
	case "toggleH1", "toggleH2", "toggleH3", "toggleH4":
		return blk.Type == "toggleHeading" && blk.HeadingLevel() == int(kind[7]-'0')
	case "columns2":
		return blk.Type == "columnList" && len(blk.Children) == 2
	case "columns3":
		return blk.Type == "columnList" && len(blk.Children) == 3
	default:
		return blk.Type == kind
	}
}

// renderBlockActionPopoverOverlay renders Mote's design.Popover.Menu (Width 224) for the active BlockHandle.
func (e *BlockEditor) renderBlockActionPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.blockMenuID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.blockMenuID)
	if !ok {
		e.blockMenuID = ""
		e.blockMenuSubTurn = false
		return
	}
	blk := loc.Block
	isListItem := blk.Type == "listItem" || blk.Type == "taskItem"
	turnCheckBlk := blk
	if isListItem && loc.Parent != nil {
		turnCheckBlk = loc.Parent
	}
	moveLoc := loc
	moveTargetID := blk.ID
	if isListItem && loc.List != nil && len(*loc.List) == 1 && loc.Parent != nil {
		if pLoc, okP := e.doc.FindBlock(loc.Parent.ID); okP && pLoc.List != nil {
			moveLoc = pLoc
			moveTargetID = loc.Parent.ID
		}
	}
	encColList, _, encColIdx, inColumn := EnclosingColumn(loc)
	anchor := e.blockMenuAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 48, Y: 100, W: 42, H: design.HandleH}
	}

	ui.Overlay(c, func() {
		_, winH, minTop, availRight := e.popoverBounds(c, props)
		estH := float32(268)
		maxH := float32(392)
		if inColumn {
			estH = 420
			maxH = 468
		}
		left, top, fitH, _ := e.placePopover(c, anchor, design.AlignStart, design.MenuWSM, estH, maxH)

		subW := design.MenuWSM
		subOpenLeft := e.blockMenuSubTurn && (left+design.MenuWSM+4+subW > availRight)
		subLeft := left + design.MenuWSM + 4
		if subOpenLeft {
			subLeft = left - subW - 4
			if subLeft < design.MenuEdge {
				subLeft = design.MenuEdge
				if avail := left - subLeft - 4; avail >= design.MenuMinW && avail < subW {
					subW = avail
				}
			}
		}

		allTurn := blockTurnIntoItems()
		turnItems := make([]blockTurnItem, 0, len(allTurn))
		for _, cv := range allTurn {
			if canNestTargetKindInLocation(loc, cv.Kind) {
				turnItems = append(turnItems, cv)
			}
		}
		applyBlockTurn := func(kind string) {
			e.blockMenuID = ""
			e.blockMenuSubTurn = false
			var targetBlk *BlockNode
			prevLang := ""
			if blk.Type == "codeBlock" {
				if nl := tiptap.NormalizeCodeLanguage(blk.AttrString("language")); nl != "mermaid" {
					prevLang = nl
				}
			}
			e.mutateStructural(props, func() bool {
				e.deleteSubtreeStates(blk)
				nextID, ok := e.doc.ConvertBlock(blk.ID, kind)
				if ok {
					delete(e.richStates, nextID)
					if tLoc, found := e.doc.FindBlock(nextID); found {
						targetBlk = tLoc.Block
						if kind == "codeBlock" && targetBlk.Type == "codeBlock" {
							if prevLang != "" {
								targetBlk.SetAttr("language", prevLang)
							} else {
								targetBlk.SetAttr("language", e.preferredCodeLanguage())
							}
						}
					}
					e.focusedBlockID = nextID
					e.requestFocusBlockID = nextID
				}
				return ok
			})
			if targetBlk != nil && targetBlk.Type != "codeBlock" && isInlineBearingBlock(targetBlk.Type) {
				e.rebuildRichStateFromAST(targetBlk, 0)
			}
		}

		renderTurnSubmenu := func() ui.Element {
			subEstH := float32(len(turnItems))*design.MenuRowH + design.MenuLabelH + 2*design.GeoOf().MenuPad + 6
			subTop := top
			if subTop+subEstH > winH-design.MenuEdge {
				subTop = max(minTop, winH-subEstH-design.MenuEdge)
			}
			subMaxH := max(design.MenuRowHMin, min(float32(540), winH-subTop-design.MenuEdge))
			if len(turnItems) > 0 {
				e.blockMenuSubIdx = clampInt(e.blockMenuSubIdx, 0, len(turnItems)-1)
			}
			subPop := design.NewPopover("block-turn-submenu").
				Menu().
				Width(subW).
				Fit(subMaxH).
				Render(c, func(c *ui.Context) {
					e.bindEditorMenuNav(c, design.MenuNav{
						Count:      len(turnItems),
						Index:      e.blockMenuSubIdx,
						KeepFocus:  true,
						ScrollAnim: true,
						OnIndex: func(next int) {
							e.blockMenuSubIdx = next
							e.invalidate()
						},
						OnSelect: func(idx int) {
							if idx >= 0 && idx < len(turnItems) {
								applyBlockTurn(turnItems[idx].Kind)
							}
						},
						OnParentMenu: func() {
							e.blockMenuSubTurn = false
							e.invalidate()
						},
						OnClose: func() {
							e.blockMenuSubTurn = false
							e.invalidate()
						},
					})
					design.MenuLabel(c, "Turn into")
					for idx, cv := range turnItems {
						rowIdx := idx
						kind := cv.Kind
						el := design.NewMenuItem("bm-turn-" + kind).
							Icon(cv.Icon).
							Label(cv.Label).
							Checked(blockMatchesTurnKind(turnCheckBlk, kind)).
							Selected(rowIdx == e.blockMenuSubIdx).
							KeepFocus().
							OnClick(func() {
								applyBlockTurn(kind)
							}).
							Render(c)
						if rowIdx == e.blockMenuSubIdx && e.menuNavScrollPending {
							design.ScrollMenuRowIntoView(c, el, true)
							e.menuNavScrollPending = false
						}
						if el.Hovered() && e.blockMenuSubIdx != rowIdx {
							e.blockMenuSubIdx = rowIdx
						}
					}
				})
			subPop.Absolute().Left(subLeft).Top(subTop).KeepFocus()
			e.trackOverlay(subPop)
			return subPop
		}

		allowTurnInto := isTurnIntoSupported(blk.Type) && len(turnItems) > 0
		if !allowTurnInto {
			e.blockMenuSubTurn = false
		}
		targetNoteID := e.noteID
		type blockMenuAct struct {
			id          string
			icon        string
			label       string
			shortcut    string
			tooltip     string
			submenu     bool
			disabled    bool
			destructive bool
			sepBefore   bool
			sectionLbl  string
			run         func()
		}
		var acts []blockMenuAct
		if allowTurnInto {
			acts = append(acts, blockMenuAct{
				id: "bm-turn", icon: "chevrons-left-right", label: "Turn into", submenu: true,
				run: func() {
					e.blockMenuSubTurn = !e.blockMenuSubTurn
					e.blockMenuSubIdx = 0
					e.invalidate()
				},
			})
		}
		canConvertMermaid := e.canConvertMermaidBlockToCanvas(blk, props)
		if canConvertMermaid {
			acts = append(acts, blockMenuAct{
				id: "bm-mermaid-canvas", icon: "shapes", label: "Convert to Canvas",
				run: func() {
					e.blockMenuID = ""
					e.blockMenuSubTurn = false
					e.convertMermaidBlockToCanvas(blk, props)
				},
			})
		}
		acts = append(acts,
			blockMenuAct{
				id: "bm-up", icon: "arrow-up", label: "Move up", shortcut: "⌘⇧↑",
				disabled: moveLoc.Index <= 0, sepBefore: allowTurnInto || canConvertMermaid,
				run: func() {
					e.blockMenuID = ""
					e.blockMenuSubTurn = false
					e.mutateStructural(props, func() bool {
						return e.doc.MoveBlockByID(moveTargetID, -1)
					})
				},
			},
			blockMenuAct{
				id: "bm-down", icon: "arrow-down", label: "Move down", shortcut: "⌘⇧↓",
				disabled: moveLoc.List == nil || moveLoc.Index >= len(*moveLoc.List)-1,
				run: func() {
					e.blockMenuID = ""
					e.blockMenuSubTurn = false
					e.mutateStructural(props, func() bool {
						return e.doc.MoveBlockByID(moveTargetID, +1)
					})
				},
			},
			blockMenuAct{
				id: "bm-dup", icon: "copy", label: "Duplicate", shortcut: "⌘D",
				run: func() {
					e.blockMenuID = ""
					e.blockMenuSubTurn = false
					var dupFocus *BlockNode
					e.mutateStructural(props, func() bool {
						dupID, ok := e.doc.DuplicateBlock(blk.ID)
						if ok {
							if dupLoc, found := e.doc.FindBlock(dupID); found {
								dupFocus = dupLoc.Block
							}
						}
						return ok
					})
					if dupFocus != nil {
						e.focusBlockWithCaret(dupFocus, true)
					}
				},
			},
			blockMenuAct{
				id: "bm-copy-link", icon: "link", label: "Copy link",
				run: func() {
					linkRef := "mote://note/" + e.noteID + "#" + blk.ID
					if blk.Type == "heading" || blk.Type == "toggleHeading" {
						if headingTxt := strings.TrimSpace(blk.PlainText()); headingTxt != "" {
							linkRef = "#" + headingTxt
						}
					}
					c.WriteClipboard(linkRef)
					e.blockMenuID = ""
					e.blockMenuSubTurn = false
					e.notifyToast("info", "Link copied", "")
				},
			},
		)
		if !props.DisableComments {
			acts = append(acts, blockMenuAct{
				id: "bm-comment", icon: "message-square", label: "Comment", shortcut: "⌘⇧M",
				run: func() {
					rect := e.blockMenuAnchorRect
					e.blockMenuID = ""
					e.blockMenuSubTurn = false
					e.openBlockCommentComposer(blk.ID, rect)
				},
			})
		}
		if inColumn && encColList != nil {
			cl := encColList
			colAt := encColIdx
			atMaxCols := len(cl.Children) >= maxColumns
			maxTip := ""
			if atMaxCols {
				maxTip = "Maximum 4 columns"
			}
			acts = append(acts,
				blockMenuAct{
					id: "bm-col-insert-left", icon: "plus", label: "Insert column left",
					disabled: atMaxCols, tooltip: maxTip, sepBefore: true, sectionLbl: "Columns",
					run: func() {
						e.blockMenuID = ""
						e.blockMenuSubTurn = false
						var focusID string
						e.mutateStructural(props, func() bool {
							newCol, ok := InsertColumnAt(cl, colAt)
							if !ok || len(newCol.Children) == 0 {
								return false
							}
							p := newCol.Children[0]
							e.rebuildRichStateFromAST(p, 0)
							focusID = p.ID
							return true
						})
						if focusID != "" {
							e.focusedBlockID = focusID
							e.requestFocusBlockID = focusID
							e.invalidate()
						}
					},
				},
				blockMenuAct{
					id: "bm-col-insert-right", icon: "plus", label: "Insert column right",
					disabled: atMaxCols, tooltip: maxTip,
					run: func() {
						e.blockMenuID = ""
						e.blockMenuSubTurn = false
						var focusID string
						e.mutateStructural(props, func() bool {
							newCol, ok := InsertColumnAt(cl, colAt+1)
							if !ok || len(newCol.Children) == 0 {
								return false
							}
							p := newCol.Children[0]
							e.rebuildRichStateFromAST(p, 0)
							focusID = p.ID
							return true
						})
						if focusID != "" {
							e.focusedBlockID = focusID
							e.requestFocusBlockID = focusID
							e.invalidate()
						}
					},
				},
				blockMenuAct{
					id: "bm-col-equalize", icon: "distribute-cols", label: "Equalize widths",
					run: func() {
						e.blockMenuID = ""
						e.blockMenuSubTurn = false
						e.mutateStructural(props, func() bool {
							return EqualizeColumnWidths(cl)
						})
					},
				},
				blockMenuAct{
					id: "bm-col-unwrap", icon: "table-cells-split", label: "Stack vertically",
					run: func() {
						e.blockMenuID = ""
						e.blockMenuSubTurn = false
						e.mutateStructural(props, func() bool {
							return SplitColumnsToSingleColumn(e.doc, cl.ID)
						})
					},
				},
				blockMenuAct{
					id: "bm-col-delete", icon: "trash-2", label: "Delete column", destructive: true,
					run: func() {
						e.blockMenuID = ""
						e.blockMenuSubTurn = false
						removed := e.mutateStructural(props, func() bool {
							return RemoveColumn(e.doc, cl.ID, colAt)
						})
						if removed {
							e.notifyDeleteUndo(props, "Column deleted", "Column", func() {
								if e.noteID == targetNoteID {
									e.Undo()
								}
							})
						}
					},
				},
			)
		}
		acts = append(acts, blockMenuAct{
			id: "bm-del", icon: "trash-2", label: "Delete block", destructive: true, sepBefore: true,
			run: func() {
				e.blockMenuID = ""
				e.blockMenuSubTurn = false
				deletedType := blk.Type
				var nextID string
				deleted := e.mutateStructural(props, func() bool {
					var ok bool
					e.deleteSubtreeStates(blk)
					nextID, ok = e.doc.DeleteBlock(blk.ID)
					return ok
				})
				if nextID != "" {
					if nextLoc, found := e.doc.FindBlock(nextID); found {
						e.focusBlockWithCaret(nextLoc.Block, true)
					} else {
						e.focusedBlockID = nextID
						e.requestFocusBlockID = nextID
					}
				}
				if deleted && e.deps.OnBlockDeleted != nil {
					e.deps.OnBlockDeleted(blockDisplayName(deletedType), func() {
						e.Undo()
					})
				}
			},
		})
		actDisabled := make([]bool, len(acts))
		for i, a := range acts {
			actDisabled[i] = a.disabled
		}
		e.blockMenuIdx = clampEnabledMenuIndex(e.blockMenuIdx, actDisabled)

		var subPop ui.Element
		hasSub := false
		if allowTurnInto && e.blockMenuSubTurn && subOpenLeft {
			subPop = renderTurnSubmenu()
			hasSub = true
		}
		popBuilder := design.NewPopover("block-action-menu").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH)
		pop := popBuilder.Render(c, func(c *ui.Context) {
			if !e.blockMenuSubTurn {
				e.bindEditorMenuNav(c, design.MenuNav{
					Count:      len(acts),
					Index:      e.blockMenuIdx,
					KeepFocus:  true,
					ScrollAnim: true,
					OnIndex: func(next int) {
						delta := 1
						if (e.blockMenuIdx == 0 && next == len(acts)-1) || (next < e.blockMenuIdx && !(e.blockMenuIdx == len(acts)-1 && next == 0)) {
							delta = -1
						}
						e.blockMenuIdx = stepMenuNavIndex(e.blockMenuIdx, delta, actDisabled)
						e.invalidate()
					},
					OnSelect: func(idx int) {
						if idx >= 0 && idx < len(acts) && !acts[idx].disabled {
							acts[idx].run()
						}
					},
					OnSubmenu: func(idx int) {
						if idx >= 0 && idx < len(acts) && acts[idx].submenu {
							e.blockMenuSubTurn = true
							e.blockMenuSubIdx = 0
							e.invalidate()
						}
					},
					OnClose: func() {
						e.blockMenuID = ""
						e.blockMenuSubTurn = false
						e.invalidate()
					},
				})
			}
			otherHovered := false
			for i, act := range acts {
				idx := i
				item := act
				if item.sepBefore {
					design.MenuSeparator(c)
				}
				if item.sectionLbl != "" {
					design.MenuLabel(c, item.sectionLbl)
				}
				mb := design.NewMenuItem(item.id).
					Icon(item.icon).
					Label(item.label).
					Disabled(item.disabled).
					Destructive(item.destructive).
					Selected(idx == e.blockMenuIdx).
					KeepFocus().
					OnClick(item.run)
				if item.shortcut != "" {
					mb.Shortcut(item.shortcut)
				}
				if item.submenu {
					mb.Submenu(true).Open(e.blockMenuSubTurn)
				}
				el := mb.Render(c)
				if idx == e.blockMenuIdx && !e.blockMenuSubTurn && e.menuNavScrollPending {
					design.ScrollMenuRowIntoView(c, el, true)
					e.menuNavScrollPending = false
				}
				if item.tooltip != "" {
					el.Tooltip(item.tooltip)
				}
				if el.Hovered() && !item.disabled {
					e.blockMenuIdx = idx
					if item.submenu {
						if !e.blockMenuSubTurn {
							e.blockMenuSubTurn = true
							e.invalidate()
						}
					} else {
						otherHovered = true
					}
				}
			}
			if e.blockMenuSubTurn && otherHovered {
				e.blockMenuSubTurn = false
				e.invalidate()
			}
		})
		pop.Absolute().Left(left).Top(top).KeepFocus()
		e.trackOverlay(pop)

		if allowTurnInto && e.blockMenuSubTurn && !subOpenLeft {
			subPop = renderTurnSubmenu()
			hasSub = true
		}

		if pop.PressedOutside() && (!hasSub || subPop.PressedOutside()) {
			e.blockMenuID = ""
			e.blockMenuSubTurn = false
		}
	})
}

// renderBlockContent dispatches rendering to the specialized GPU renderer for blk.Type.
func (e *BlockEditor) renderBlockContent(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	switch blk.Type {
	case "paragraph":
		placeholder := ""
		if depth == 0 && len(e.doc.Blocks) == 1 && e.doc.Blocks[0].ID == blk.ID {
			placeholder = props.Placeholder
			if placeholder == "" {
				placeholder = "Press '/' for commands, or start writing…"
			}
		} else if len(blk.Inlines) == 0 && !e.slashMenu.open {
			if depth > 0 {
				parentBlk := e.renderingParent
				if parentBlk != nil && len(parentBlk.Children) == 1 {
					switch parentBlk.Type {
					case "blockquote":
						placeholder = "Empty quote"
					case "callout":
						placeholder = "Callout…"
					}
				} else if parentBlk == nil {
					if loc, ok := e.doc.FindBlock(blk.ID); ok && loc.Parent != nil && len(*loc.List) == 1 {
						switch loc.Parent.Type {
						case "blockquote":
							placeholder = "Empty quote"
						case "callout":
							placeholder = "Callout…"
						}
					}
				}
			}
			if placeholder == "" && e.focusedBlockID == blk.ID {
				placeholder = "Press '/' for commands…"
			}
		}
		e.renderRichTextBlock(c, blk, props, placeholder, 0, false)
	case "heading":
		lvl := blk.HeadingLevel()
		e.renderRichTextBlock(c, blk, props, fmt.Sprintf("Heading %d", lvl), lvl, false)
	case "toggleHeading":
		e.renderToggleContainer(c, blk, props, depth, true)
	case "toggleBlock":
		e.renderToggleContainer(c, blk, props, depth, false)
	case "bulletList":
		e.renderListBlock(c, blk, props, depth, "bullet")
	case "orderedList":
		e.renderListBlock(c, blk, props, depth, "ordered")
	case "taskList":
		e.renderListBlock(c, blk, props, depth, "task")
	case "blockquote":
		e.renderBlockquote(c, blk, props, depth)
	case "callout":
		e.renderCallout(c, blk, props, depth)
	case "codeBlock":
		e.renderCodeBlock(c, blk, props)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "horizontalRule":
		e.renderHorizontalRule(c, blk, props)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "blockMath":
		e.renderBlockMath(c, blk, props)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "htmlBlock":
		e.renderHTMLBlock(c, blk, props, depth)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "table":
		beforeY := e.frameEstY
		e.renderTable(c, blk, props, depth)
		e.frameEstY = beforeY + e.estimateTopLevelBlockHeight(blk) + 2
	case "moteImage":
		e.renderImageBlock(c, blk, props)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "moteAttachment":
		e.renderAttachmentBlock(c, blk, props)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "moteWhiteboard":
		e.renderWhiteboardBlock(c, blk, props, depth)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "moteCollection":
		e.renderCollectionBlock(c, blk, props, depth)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "moteEmbed":
		e.renderEmbedBlock(c, blk, props)
		e.frameEstY += e.estimateTopLevelBlockHeight(blk) + 2
	case "columnList":
		beforeY := e.frameEstY
		e.renderColumnList(c, blk, props, depth)
		if h, ok := e.topBlockHeights[blk.ID]; ok && h > 0 && depth == 0 {
			e.frameEstY = beforeY + h + 2
		} else if e.frameEstY <= beforeY {
			e.frameEstY = beforeY + e.estimateTopLevelBlockHeight(blk) + 2
		} else {
			e.frameEstY += 2
		}
	default:
		box := ui.Row(c).
			Background(design.ColorSurfaceSubtle()).
			Border(1, design.ColorSurfaceRim()).
			Radius(design.SurfaceRadiusBlock()).
			Padding(10, 14).
			Gap(8).
			AlignItems(ui.Center)
		box.Children(func() {
			design.Icon(c, "file-text", 14, design.ColorMutedForeground())
			ui.Text(c, "Unsupported block").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
			ui.Text(c, blk.Type).Font(theme.MonoFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground())
		})
	}
}

func (e *BlockEditor) withNarrowedWidth(delta float32, fn func()) {
	prev := e.curPaperInnerW
	if prev > 0 && delta > 0 {
		e.curPaperInnerW = max(100, prev-delta)
	}
	fn()
	e.curPaperInnerW = prev
}

func (e *BlockEditor) deleteSubtreeStates(blk *BlockNode) {
	if blk == nil {
		return
	}
	delete(e.richStates, blk.ID)
	delete(e.codeStates, blk.ID)
	for _, ch := range blk.Children {
		e.deleteSubtreeStates(ch)
	}
}

func (e *BlockEditor) selectAllBlocks() {
	if e.doc == nil || len(e.doc.Blocks) == 0 {
		return
	}
	units := e.selectableUnits()
	if len(units) == 0 {
		return
	}
	e.collapseActiveIntraBlockSelection()
	e.selectedBlockID = ""
	e.clearMultiBlockSelection()
	for _, u := range units {
		e.selectedBlockIDs[u.ID] = true
	}
	e.multiSelAnchorID = units[0].ID
	e.multiSelHeadID = units[len(units)-1].ID
	e.toolbarDropdown = tbDropNone
	e.closeInlineMenus()
	e.invalidate()
}

func (e *BlockEditor) copySelectedBlocks(c *ui.Context) bool {
	if c == nil || e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return false
	}
	e.flushPendingEditsToHistory(true)
	chosen := e.cloneSelectedAsTopBlocks(false)
	if len(chosen) == 0 {
		return false
	}
	md := tiptap.DocToMarkdown(EncodeDocument(&DocumentAST{Blocks: chosen}))
	c.WriteClipboard(md)
	return true
}

func (e *BlockEditor) deleteSelectedBlocks(props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || len(e.selectedBlockIDs) == 0 {
		return false
	}
	var nextFocus *BlockNode
	focusAtEnd := false

	// Hybrid Model A+: deleting sibling items inside a nested sub-list.
	if subList, firstIdx, _, inNested := e.selectedNestedListScope(); inNested && subList != nil {
		subID := subList.ID
		removedCount := 0
		singleType := ""
		changed := e.mutateStructural(props, func() bool {
			loc, ok := e.doc.FindBlock(subID)
			if !ok || loc.Block == nil {
				return false
			}
			curList := loc.Block
			var kept []*BlockNode
			removed := 0
			for _, ch := range curList.Children {
				if ch == nil {
					continue
				}
				if e.selectedBlockIDs[ch.ID] {
					singleType = ch.Type
					e.deleteSubtreeStates(ch)
					removed++
					continue
				}
				kept = append(kept, ch)
			}
			if removed == 0 {
				return false
			}
			removedCount = removed
			if len(kept) > 0 {
				curList.Children = kept
				if firstIdx >= 0 && firstIdx < len(kept) {
					nextFocus = kept[firstIdx]
					focusAtEnd = false
				} else {
					nextFocus = kept[len(kept)-1]
					focusAtEnd = true
				}
				return true
			}
			// Nested sub-list became empty: prune it from its parent listItem and focus parent item.
			e.deleteSubtreeStates(curList)
			if loc.List != nil && loc.Index >= 0 && loc.Index < len(*loc.List) {
				*loc.List = slices.Delete(*loc.List, loc.Index, loc.Index+1)
			}
			if loc.Parent != nil {
				nextFocus = loc.Parent
				focusAtEnd = true
			}
			return true
		})
		e.clearMultiBlockSelection()
		e.selectedBlockID = ""
		if changed && nextFocus != nil {
			e.focusBlockWithCaret(nextFocus, focusAtEnd)
		}
		if changed && removedCount > 0 && e.deps.OnBlockDeleted != nil {
			label := blockDisplayName(singleType)
			if removedCount > 1 {
				label = fmt.Sprintf("%d items", removedCount)
			}
			e.deps.OnBlockDeleted(label, func() { e.Undo() })
		}
		return changed
	}

	units, firstU, _, hasUnits := e.selectedUnitBounds()
	if !hasUnits {
		return false
	}
	// Pre-select the closest surviving depth-0 unit so focus lands naturally right where deletion occurred.
	for i := firstU + 1; i < len(units); i++ {
		if !e.selectedBlockIDs[units[i].ID] && units[i].Node != nil {
			nextFocus = units[i].Node
			focusAtEnd = false
			break
		}
	}
	if nextFocus == nil {
		for i := firstU - 1; i >= 0; i-- {
			if !e.selectedBlockIDs[units[i].ID] && units[i].Node != nil {
				nextFocus = units[i].Node
				focusAtEnd = true
				break
			}
		}
	}

	removedCount := 0
	singleType := ""
	changed := e.mutateStructural(props, func() bool {
		var kept []*BlockNode
		removed := 0
		for _, b := range e.doc.Blocks {
			if b == nil {
				continue
			}
			if isFlatListContainer(b.Type) && len(b.Children) > 0 {
				var keptItems []*BlockNode
				for _, item := range b.Children {
					if item == nil {
						continue
					}
					if e.selectedBlockIDs[item.ID] {
						singleType = item.Type
						e.deleteSubtreeStates(item)
						removed++
						continue
					}
					keptItems = append(keptItems, item)
				}
				if len(keptItems) > 0 {
					b.Children = keptItems
					kept = append(kept, b)
				} else {
					e.deleteSubtreeStates(b)
				}
				continue
			}
			if e.selectedBlockIDs[b.ID] {
				singleType = b.Type
				e.deleteSubtreeStates(b)
				removed++
				continue
			}
			kept = append(kept, b)
		}
		if removed == 0 {
			return false
		}
		removedCount = removed
		if len(kept) == 0 {
			newP := NewParagraphBlock("")
			kept = []*BlockNode{newP}
			nextFocus = newP
			focusAtEnd = false
		}
		e.doc.Blocks = kept
		return true
	})
	e.clearMultiBlockSelection()
	e.selectedBlockID = ""
	if changed && nextFocus != nil {
		e.focusBlockWithCaret(nextFocus, focusAtEnd)
	}
	if changed && removedCount > 0 && e.deps.OnBlockDeleted != nil {
		label := blockDisplayName(singleType)
		if removedCount > 1 {
			label = fmt.Sprintf("%d blocks", removedCount)
		}
		e.deps.OnBlockDeleted(label, func() { e.Undo() })
	}
	return changed
}

func (e *BlockEditor) focusTableCell(tbl *BlockNode, rIdx, cIdx int, atEnd bool) {
	if tbl == nil || tbl.Type != "table" || len(tbl.Children) == 0 {
		return
	}
	rIdx = clampInt(rIdx, 0, len(tbl.Children)-1)
	row := tbl.Children[rIdx]
	if row == nil || len(row.Children) == 0 {
		return
	}
	cIdx = clampInt(cIdx, 0, len(row.Children)-1)
	cell := row.Children[cIdx]
	if cell == nil {
		return
	}
	if len(cell.Children) == 0 {
		cell.Children = []*BlockNode{NewParagraphBlock("")}
	}
	e.focusedTableID = tbl.ID
	e.focusedTableRow = rIdx
	e.focusedTableCol = cIdx
	e.pendingTableScrollID = tbl.ID
	e.pendingTableScrollCol = cIdx
	e.focusBlockWithCaret(cell, atEnd)
}

func firstInlineBearingBlock(blk *BlockNode) *BlockNode {
	if blk == nil {
		return nil
	}
	if isInlineBearingBlock(blk.Type) {
		return blk
	}
	for _, ch := range blk.Children {
		if found := firstInlineBearingBlock(ch); found != nil {
			return found
		}
	}
	return nil
}

func lastInlineBearingBlock(blk *BlockNode) *BlockNode {
	if blk == nil {
		return nil
	}
	if isInlineBearingBlock(blk.Type) {
		return blk
	}
	for i := len(blk.Children) - 1; i >= 0; i-- {
		if found := lastInlineBearingBlock(blk.Children[i]); found != nil {
			return found
		}
	}
	return nil
}

func firstVisibleNavigableBlock(blk *BlockNode) *BlockNode {
	if blk == nil {
		return nil
	}
	if isInlineBearingBlock(blk.Type) || isLeafNonTextBlock(blk) {
		return blk
	}
	if (blk.Type == "toggleHeading" || blk.Type == "toggleBlock") && !blk.IsToggleOpen() {
		sum, _ := blk.ToggleParts()
		return sum
	}
	for _, ch := range blk.Children {
		if found := firstVisibleNavigableBlock(ch); found != nil {
			return found
		}
	}
	return nil
}

func lastVisibleNavigableBlock(blk *BlockNode) *BlockNode {
	if blk == nil {
		return nil
	}
	if isInlineBearingBlock(blk.Type) || isLeafNonTextBlock(blk) {
		return blk
	}
	if (blk.Type == "toggleHeading" || blk.Type == "toggleBlock") && !blk.IsToggleOpen() {
		sum, _ := blk.ToggleParts()
		return sum
	}
	for i := len(blk.Children) - 1; i >= 0; i-- {
		if found := lastVisibleNavigableBlock(blk.Children[i]); found != nil {
			return found
		}
	}
	return nil
}

func (e *BlockEditor) focusBlockWithCaret(blk *BlockNode, atEnd bool) {
	if blk == nil {
		return
	}
	e.clearMultiBlockSelection()
	e.dismissedSelectedBlockID = ""
	if isLeafNonTextBlock(blk) {
		e.selectBlock(blk.ID)
		return
	}
	target := blk
	if !isInlineBearingBlock(target.Type) {
		if atEnd {
			target = lastVisibleNavigableBlock(blk)
		} else {
			target = firstVisibleNavigableBlock(blk)
		}
	}
	if target == nil {
		if isBlockSelectable(blk) {
			e.selectBlock(blk.ID)
		}
		return
	}
	if isLeafNonTextBlock(target) {
		e.selectBlock(target.ID)
		return
	}
	if target.Type == "codeBlock" {
		if e.isMermaidPreviewCodeBlock(target) {
			e.selectBlock(target.ID)
			return
		}
		readOnly := e.hasLastProps && e.lastProps.ReadOnly
		cs := e.getOrSyncCodeState(target, readOnly)
		pos := 0
		if atEnd {
			pos = cs.edState.Buffer.Len()
		}
		cs.edState.Select(pos, pos)
		e.selectedBlockID = ""
		e.requestSelectFocusID = ""
		e.lastSelectedFocusedID = ""
		e.focusedBlockID = target.ID
		e.requestFocusBlockID = target.ID
		e.invalidate()
		return
	}
	st := e.getOrSyncRichState(target)
	pos := 0
	if atEnd {
		pos = st.doc.Text().Len()
	}
	st.doc.SetSelection(pos, pos)
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.focusedBlockID = target.ID
	e.requestFocusBlockID = target.ID
	if tLoc, okT := e.doc.FindBlock(target.ID); okT {
		if tbl, rI, cI, inT := EnclosingTableCell(tLoc); inT {
			e.focusedTableID = tbl.ID
			e.focusedTableRow = rI
			e.focusedTableCol = cI
		}
	}
	e.invalidate()
}

func (e *BlockEditor) flushPendingBlockText(blk *BlockNode) {
	if blk == nil {
		return
	}
	if blk.Type == "codeBlock" {
		if cs, ok := e.codeStates[blk.ID]; ok && cs != nil && cs.edState != nil && cs.edState.Buffer != nil {
			cur := cs.edState.Buffer.String()
			if cur != cs.lastCode {
				blk.SetCodeText(cur)
				cs.lastCode = cur
			}
		}
		return
	}
	if isRichTextBlock(blk.Type) {
		if st, ok := e.richStates[blk.ID]; ok && st != nil && st.doc != nil && st.doc.Version() != st.syncedVer {
			blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
			st.syncedVer = st.doc.Version()
		}
	}
}

func (e *BlockEditor) resolveActionBlockID(blkID string, forMove bool) string {
	if e.doc == nil || blkID == "" {
		return ""
	}
	loc, ok := e.doc.FindBlock(blkID)
	if !ok || loc.Block == nil {
		return blkID
	}
	blk := loc.Block
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") && loc.Parent != nil {
		return loc.Parent.ID
	}
	if tbl, _, _, inTbl := EnclosingTableCell(loc); inTbl && tbl != nil {
		return tbl.ID
	}
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0 {
		itemLoc, okItem := e.doc.FindBlock(loc.Parent.ID)
		if okItem && itemLoc.List != nil {
			if forMove && len(*itemLoc.List) == 1 && itemLoc.Parent != nil {
				return itemLoc.Parent.ID
			}
			return loc.Parent.ID
		}
	}
	if loc.Parent != nil && (loc.Parent.Type == "blockquote" || loc.Parent.Type == "callout") &&
		loc.List != nil && len(*loc.List) == 1 && blk.Type == "paragraph" {
		return loc.Parent.ID
	}
	return blk.ID
}

func (e *BlockEditor) duplicateBlockByID(blkID string, keepSelected bool, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || blkID == "" {
		return false
	}
	if loc, ok := e.doc.FindBlock(blkID); ok {
		e.flushPendingBlockText(loc.Block)
	}
	targetID := e.resolveActionBlockID(blkID, false)
	var dupBlk *BlockNode
	changed := e.mutateStructural(props, func() bool {
		dupID, ok := e.doc.DuplicateBlock(targetID)
		if !ok {
			return false
		}
		if dupLoc, found := e.doc.FindBlock(dupID); found {
			dupBlk = dupLoc.Block
		}
		return true
	})
	if !changed || dupBlk == nil {
		return false
	}
	if keepSelected && isBlockSelectable(dupBlk) {
		e.selectBlock(dupBlk.ID)
	} else {
		e.focusBlockWithCaret(dupBlk, true)
	}
	return true
}

func (e *BlockEditor) moveBlockByShortcut(blkID string, delta int, keepSelected bool, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || blkID == "" || delta == 0 {
		return false
	}
	if loc, ok := e.doc.FindBlock(blkID); ok {
		e.flushPendingBlockText(loc.Block)
	}
	targetID := e.resolveActionBlockID(blkID, true)
	changed := e.mutateStructural(props, func() bool {
		return e.doc.MoveBlockByID(targetID, delta)
	})
	if !changed {
		return true
	}
	if keepSelected {
		e.selectBlock(blkID)
	} else {
		e.focusedBlockID = blkID
		e.requestFocusBlockID = blkID
		e.invalidate()
	}
	return true
}

func (e *BlockEditor) insertParagraphAfterAndFocus(blkID string, props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil || blkID == "" {
		return false
	}
	var newP *BlockNode
	changed := e.mutateStructural(props, func() bool {
		newP = NewParagraphBlock("")
		e.doc.InsertBlockAfter(blkID, newP)
		return true
	})
	if !changed || newP == nil {
		return false
	}
	e.rebuildRichStateFromAST(newP, 0)
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.dismissedSelectedBlockID = ""
	e.focusedBlockID = newP.ID
	e.requestFocusBlockID = newP.ID
	e.invalidate()
	return true
}

func (e *BlockEditor) openSelectedBlockSecondaryAction(blk *BlockNode, props contracts.BlockEditorProps) bool {
	if blk == nil {
		return false
	}
	switch blk.Type {
	case "blockMath":
		if !props.ReadOnly {
			e.openBlockMathEditor(blk)
			return true
		}
	case "moteImage":
		if sha := blk.AttrString("sha256"); sha != "" {
			e.lightboxImageSHA = sha
			e.lightboxImageCaption = blk.AttrString("caption")
			e.invalidate()
			return true
		}
		if !props.ReadOnly && e.onPickImageFile != nil {
			e.pickImageForBlock(blk.ID, props)
			return true
		}
	case "moteAttachment":
		if sha := strings.TrimSpace(blk.AttrString("sha256")); sha != "" {
			if e.activateAttachmentBlock(blk) {
				return true
			}
		}
		if sha := strings.TrimSpace(blk.AttrString("sha256")); sha == "" && !props.ReadOnly && e.onPickAttachmentFile != nil {
			e.pickAttachmentForBlock(blk.ID, props)
			return true
		}
	case "htmlBlock":
		rawHTML := blk.AttrString("html")
		sum := cachedSummarizeHTMLBlock(rawHTML)
		e.lightboxHTMLKey = e.instanceID + ":" + e.noteID + ":" + blk.ID + ":lightbox"
		e.lightboxHTMLTitle = sum.Title
		e.lightboxHTMLRaw = rawHTML
		e.invalidate()
		return true
	case "moteWhiteboard":
		wbID := strings.TrimSpace(blk.AttrString("whiteboardId"))
		if wbID == "" {
			wbID = strings.TrimSpace(blk.AttrString("id"))
		}
		if wbID != "" {
			if !props.ReadOnly && e.deps.OnOpenWhiteboardModal != nil {
				e.deps.OnOpenWhiteboardModal(wbID)
				return true
			}
			title := blk.AttrString("title")
			if e.deps.GetWhiteboardSummary != nil {
				if sum, ok := e.deps.GetWhiteboardSummary(wbID); ok && sum != nil && strings.TrimSpace(sum.Title) != "" {
					title = sum.Title
				}
			}
			e.previewWhiteboardID = wbID
			e.previewWhiteboardTitle = title
			e.invalidate()
			return true
		}
	case "moteCollection":
		if dbID := blk.AttrString("databaseId"); dbID != "" && e.deps.OnOpenCollection != nil {
			e.deps.OnOpenCollection(dbID)
			return true
		}
	case "moteEmbed":
		return e.openEmbedBlockTarget(blk, false)
	}
	return false
}

func (e *BlockEditor) copySingleBlock(c *ui.Context, blk *BlockNode) bool {
	if c == nil || blk == nil {
		return false
	}
	e.flushPendingBlockText(blk)
	md := tiptap.DocToMarkdown(EncodeDocument(&DocumentAST{Blocks: []*BlockNode{blk.Clone()}}))
	c.WriteClipboard(md)
	return true
}

func (e *BlockEditor) pasteAfterSelectedBlock(c *ui.Context, blk *BlockNode, plainOnly bool, props contracts.BlockEditorProps) bool {
	if c == nil || props.ReadOnly || blk == nil || e.doc == nil {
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
				if blk.Type == "moteImage" && strings.TrimSpace(blk.AttrString("sha256")) == "" {
					e.applyPickedImage(blk.ID, uploaded, nil, props)
					return true
				}
				pasted = []*BlockNode{NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, "")}
			}
		}
		if len(pasted) == 0 {
			rawClip := ""
			if mdBytes, err := data.Read(transfer.Markdown); err == nil && len(mdBytes) > 0 {
				rawClip = string(mdBytes)
			} else {
				rawClip = readPlainClipboardTextFrom(svc, data)
			}
			if strings.TrimSpace(rawClip) != "" {
				pasted = ParseMarkdownBlocksWithImages(rawClip, e.pasteImageResolver())
			}
		}
	}
	if len(pasted) == 0 {
		return true
	}
	e.mutateStructural(props, func() bool {
		anchor := blk.ID
		for _, pb := range pasted {
			e.doc.InsertBlockAfter(anchor, pb)
			anchor = pb.ID
		}
		return true
	})
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.focusEndOfPastedBlock(pasted[len(pasted)-1], props)
	return true
}

func (e *BlockEditor) handleSelectedBlockInput(c *ui.Context, blk *BlockNode, ev ui.InputEvent, props contracts.BlockEditorProps) bool {
	if blk == nil {
		return false
	}
	if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
		if e.dismissedSelectedBlockID == blk.ID {
			e.dismissedSelectedBlockID = ""
			e.selectedBlockID = blk.ID
			e.focusedBlockID = ""
			e.invalidate()
		}
		return false
	}
	if ev.Kind == ui.InputCommand {
		switch ev.Text {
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
			e.selectAllBlocks()
			return true
		case "delete":
			if !props.ReadOnly {
				if len(e.selectedBlockIDs) > 0 {
					return e.deleteSelectedBlocks(props)
				}
				if e.selectedBlockID == blk.ID {
					return e.deleteSelectedBlock(props)
				}
			}
			return true
		case "copy":
			if len(e.selectedBlockIDs) > 0 {
				return e.copySelectedBlocks(c)
			}
			if e.selectedBlockID == blk.ID {
				return e.copySingleBlock(c, blk)
			}
		case "cut":
			if !props.ReadOnly {
				if len(e.selectedBlockIDs) > 0 {
					if e.copySelectedBlocks(c) {
						e.deleteSelectedBlocks(props)
					}
					return true
				}
				if e.selectedBlockID == blk.ID {
					if e.copySingleBlock(c, blk) {
						e.deleteSelectedBlock(props)
					}
					return true
				}
			}
		case "paste":
			if !props.ReadOnly {
				if len(e.selectedBlockIDs) > 0 {
					return e.pasteOverSelectedBlocks(c, false, props)
				}
				if e.selectedBlockID == blk.ID {
					return e.pasteAfterSelectedBlock(c, blk, false, props)
				}
			}
		case "pasteAndMatchStyle":
			if !props.ReadOnly {
				if len(e.selectedBlockIDs) > 0 {
					return e.pasteOverSelectedBlocks(c, true, props)
				}
				if e.selectedBlockID == blk.ID {
					return e.pasteAfterSelectedBlock(c, blk, true, props)
				}
			}
		}
		return false
	}
	if ev.Kind == ui.InputText {
		if len(e.selectedBlockIDs) > 0 && !props.ReadOnly && ev.Text != "" {
			return e.replaceSelectedBlocksWithText(ev.Text, props)
		}
		return false
	}
	if ev.Kind != ui.InputKeyDown {
		return false
	}

	if ev.Mods == ui.Cmd && ev.Key == ui.KeyF {
		e.OpenFindReplace(false)
		return true
	}
	if ev.Mods == (ui.Cmd|ui.Alt) && ev.Key == ui.KeyF {
		e.OpenFindReplace(true)
		return true
	}
	if isUndoKey(ev.Key, ev.Mods) {
		if !props.ReadOnly {
			e.Undo()
		}
		return true
	}
	if isRedoKey(ev.Key, ev.Mods) {
		if !props.ReadOnly {
			e.Redo()
		}
		return true
	}
	if !props.ReadOnly && !props.DisableComments && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyM {
		e.OpenSelectionOrBlockComment(props)
		return true
	}

	if len(e.selectedBlockIDs) > 0 {
		if e.handleMultiSelectionKey(c, ev.Key, ev.Mods, props) {
			return true
		}
	}

	if ev.Mods == 0 && ev.Key == ui.KeyEscape {
		return e.handleEscape(props)
	}

	if ev.Mods == ui.Shift && (ev.Key == ui.KeyUp || ev.Key == ui.KeyDown || ev.Key == ui.KeyLeft || ev.Key == ui.KeyRight) {
		if ev.Key == ui.KeyUp || ev.Key == ui.KeyLeft {
			if e.startMultiBlockSelectionFrom(blk.ID, -1) {
				return true
			}
		} else {
			if e.startMultiBlockSelectionFrom(blk.ID, +1) {
				return true
			}
		}
	}

	// Arrow navigation works whether blk is actively selected or just deselected while keeping focus.
	if ev.Mods == 0 && (ev.Key == ui.KeyUp || ev.Key == ui.KeyDown || ev.Key == ui.KeyLeft || ev.Key == ui.KeyRight) {
		e.dismissedSelectedBlockID = ""
		return e.navigateFromSelectedBlock(blk, ev.Key, props)
	}

	// If body holds native keyboard focus from a fresh click before the next frame rebuilt,
	// promote blk to selectedBlockID unless it was explicitly dismissed via Esc.
	if e.selectedBlockID == "" && len(e.selectedBlockIDs) == 0 && e.dismissedSelectedBlockID != blk.ID {
		e.selectedBlockID = blk.ID
		e.focusedBlockID = ""
	}

	if e.selectedBlockID != blk.ID {
		return false
	}

	if !props.ReadOnly && ev.Mods == 0 && (ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete) {
		return e.deleteSelectedBlock(props)
	}
	if ev.Mods == ui.Cmd && ev.Key == ui.KeyA {
		e.selectAllBlocks()
		return true
	}
	if ev.Mods == ui.Cmd && ev.Key == ui.KeyC {
		e.copySingleBlock(c, blk)
		return true
	}
	if !props.ReadOnly && ev.Mods == ui.Cmd && ev.Key == ui.KeyX {
		e.copySingleBlock(c, blk)
		e.deleteSelectedBlock(props)
		return true
	}
	if !props.ReadOnly && ev.Key == ui.KeyV {
		if ev.Mods == (ui.Cmd|ui.Shift) || ev.Mods == (ui.Cmd|ui.Shift|ui.Alt) {
			return e.pasteAfterSelectedBlock(c, blk, true, props)
		}
		if ev.Mods == ui.Cmd {
			return e.pasteAfterSelectedBlock(c, blk, false, props)
		}
	}
	if !props.ReadOnly && ev.Mods == ui.Cmd && ev.Key == ui.KeyD {
		return e.duplicateBlockByID(blk.ID, true, props)
	}
	if !props.ReadOnly && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyUp {
		return e.moveBlockByShortcut(blk.ID, -1, true, props)
	}
	if !props.ReadOnly && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyDown {
		return e.moveBlockByShortcut(blk.ID, +1, true, props)
	}
	if !props.ReadOnly && ev.Key == ui.KeyTab && ev.Mods == 0 {
		return e.handleSelectedBlockTab(blk, false, props)
	}
	if !props.ReadOnly && ev.Key == ui.KeyTab && ev.Mods == ui.Shift {
		return e.handleSelectedBlockTab(blk, true, props)
	}

	if ev.Mods == 0 && ev.Key == ui.KeyEnter {
		switch blk.Type {
		case "blockMath":
			if !props.ReadOnly {
				e.openBlockMathEditor(blk)
				return true
			}
		case "codeBlock":
			if !props.ReadOnly {
				if tiptap.NormalizeCodeLanguage(blk.AttrString("language")) == "mermaid" {
					cs := e.getOrSyncCodeState(blk, props.ReadOnly)
					if cs != nil && cs.mermaidMode == 1 {
						cs.mermaidMode = 0
					}
				}
				e.focusBlockWithCaret(blk, false)
				return true
			}
		case "table":
			e.focusTableCell(blk, 0, 0, false)
			return true
		default:
			if !props.ReadOnly {
				return e.insertParagraphAfterAndFocus(blk.ID, props)
			}
		}
		return true
	}

	if ev.Mods == ui.Cmd && ev.Key == ui.KeyEnter {
		if props.OnSubmitShortcut != nil {
			props.OnSubmitShortcut()
			return true
		}
		switch blk.Type {
		case "blockMath", "codeBlock", "table":
			if !props.ReadOnly {
				return e.insertParagraphAfterAndFocus(blk.ID, props)
			}
		default:
			if e.openSelectedBlockSecondaryAction(blk, props) {
				return true
			}
			if !props.ReadOnly {
				return e.insertParagraphAfterAndFocus(blk.ID, props)
			}
		}
		return true
	}

	if ev.Mods == 0 && ev.Key == ui.KeySpace {
		e.openSelectedBlockSecondaryAction(blk, props)
		return true
	}

	return false
}

func (e *BlockEditor) navigableSpanForBlock(navs []*BlockNode, blk *BlockNode) (firstIdx, lastIdx int) {
	firstIdx, lastIdx = -1, -1
	if blk == nil {
		return -1, -1
	}
	for i, nb := range navs {
		if nb != nil && nb.ID == blk.ID {
			return i, i
		}
	}
	var subNavs []*BlockNode
	collectNavigableBlocks(blk.Children, &subNavs)
	if len(subNavs) == 0 {
		return -1, -1
	}
	firstID := subNavs[0].ID
	lastID := subNavs[len(subNavs)-1].ID
	for i, nb := range navs {
		if nb == nil {
			continue
		}
		if nb.ID == firstID && firstIdx < 0 {
			firstIdx = i
		}
		if nb.ID == lastID {
			lastIdx = i
		}
	}
	return firstIdx, lastIdx
}

func (e *BlockEditor) navigateFromSelectedBlock(blk *BlockNode, key ui.Key, props contracts.BlockEditorProps) bool {
	if blk == nil || e.doc == nil {
		return false
	}
	var navs []*BlockNode
	collectNavigableBlocks(e.doc.Blocks, &navs)
	firstIdx, lastIdx := e.navigableSpanForBlock(navs, blk)
	if firstIdx < 0 {
		return false
	}

	// Column-aware vertical navigation when a selected non-text block lives inside a column.
	if key == ui.KeyUp || key == ui.KeyDown {
		if loc, hasLoc := e.doc.FindBlock(blk.ID); hasLoc {
			if cl, col, _, inCol := EnclosingColumn(loc); inCol {
				var colNavs []*BlockNode
				collectNavigableBlocks(col.Children, &colNavs)
				colFirst, colLast := e.navigableSpanForBlock(colNavs, blk)
				clFirst, clLast := e.navigableSpanForBlock(navs, cl)
				if key == ui.KeyUp {
					if colFirst > 0 {
						e.focusBlockWithCaret(colNavs[colFirst-1], true)
						return true
					}
					if clFirst > 0 {
						e.focusBlockWithCaret(navs[clFirst-1], true)
						return true
					}
					if clFirst == 0 && props.OnUpAtDocStart != nil {
						e.closeInlineMenus()
						e.selectedBlockID = ""
						e.requestSelectFocusID = ""
						e.lastSelectedFocusedID = ""
						e.dismissedSelectedBlockID = ""
						clear(e.selectedBlockIDs)
						e.focusedBlockID = ""
						props.OnUpAtDocStart()
						return true
					}
					return true
				}
				if key == ui.KeyDown {
					if colLast >= 0 && colLast+1 < len(colNavs) {
						e.focusBlockWithCaret(colNavs[colLast+1], false)
						return true
					}
					if clLast >= 0 && clLast+1 < len(navs) {
						e.focusBlockWithCaret(navs[clLast+1], false)
						return true
					}
					return true
				}
			}
		}
	}

	if key == ui.KeyUp || key == ui.KeyLeft {
		if firstIdx > 0 {
			e.focusBlockWithCaret(navs[firstIdx-1], true)
			return true
		}
		if firstIdx == 0 && key == ui.KeyUp && props.OnUpAtDocStart != nil {
			e.closeInlineMenus()
			e.selectedBlockID = ""
			e.requestSelectFocusID = ""
			e.lastSelectedFocusedID = ""
			e.dismissedSelectedBlockID = ""
			clear(e.selectedBlockIDs)
			e.focusedBlockID = ""
			props.OnUpAtDocStart()
			return true
		}
		return true
	}
	if key == ui.KeyDown || key == ui.KeyRight {
		if lastIdx >= 0 && lastIdx+1 < len(navs) {
			e.focusBlockWithCaret(navs[lastIdx+1], false)
			return true
		}
		return true
	}
	return false
}

func (e *BlockEditor) deleteSelectedBlock(props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.selectedBlockID == "" || e.doc == nil {
		return false
	}
	loc, ok := e.doc.FindBlock(e.selectedBlockID)
	if !ok {
		e.selectedBlockID = ""
		e.requestSelectFocusID = ""
		e.lastSelectedFocusedID = ""
		e.dismissedSelectedBlockID = ""
		return false
	}
	deletedBlk := loc.Block
	deletedID := deletedBlk.ID
	deletedType := deletedBlk.Type
	hadPrev := loc.Index > 0
	var nextID string
	changed := e.mutateStructural(props, func() bool {
		var delOK bool
		e.deleteSubtreeStates(deletedBlk)
		nextID, delOK = e.doc.DeleteBlock(deletedID)
		if delOK && e.focusedTableID == deletedID {
			e.focusedTableID = ""
			e.focusedTableRow = 0
			e.focusedTableCol = 0
		}
		return delOK
	})
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.dismissedSelectedBlockID = ""
	if !changed {
		return false
	}
	if nextID != "" {
		if nextLoc, found := e.doc.FindBlock(nextID); found {
			e.focusBlockWithCaret(nextLoc.Block, hadPrev)
		}
	}
	if e.deps.OnBlockDeleted != nil {
		e.deps.OnBlockDeleted(blockDisplayName(deletedType), func() {
			e.Undo()
		})
	}
	return true
}

func collectFocusableBlocks(blocks []*BlockNode, out *[]*BlockNode) {
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if isInlineBearingBlock(b.Type) {
			*out = append(*out, b)
			continue
		}
		if (b.Type == "toggleHeading" || b.Type == "toggleBlock") && !b.IsToggleOpen() {
			if sum, _ := b.ToggleParts(); sum != nil {
				*out = append(*out, sum)
			}
			continue
		}
		if len(b.Children) > 0 {
			collectFocusableBlocks(b.Children, out)
		}
	}
}

func collectNavigableBlocks(blocks []*BlockNode, out *[]*BlockNode) {
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if isInlineBearingBlock(b.Type) || isLeafNonTextBlock(b) {
			*out = append(*out, b)
			continue
		}
		if (b.Type == "toggleHeading" || b.Type == "toggleBlock") && !b.IsToggleOpen() {
			if sum, _ := b.ToggleParts(); sum != nil {
				*out = append(*out, sum)
			}
			continue
		}
		if len(b.Children) > 0 {
			collectNavigableBlocks(b.Children, out)
		}
	}
}

// --- First-Line Optical Alignment Metrics ---

type shapedLineBaseMetrics struct {
	ascent  float32
	descent float32
	lineH   float32
}

var (
	shapedLineMetricsMu sync.Mutex
	shapedLineMetrics   = make(map[ui.Font]shapedLineBaseMetrics)
)

func baseLineMetricsForFont(font ui.Font) shapedLineBaseMetrics {
	shapedLineMetricsMu.Lock()
	if m, ok := shapedLineMetrics[font]; ok {
		shapedLineMetricsMu.Unlock()
		return m
	}
	shapedLineMetricsMu.Unlock()

	m := shapedLineBaseMetrics{
		ascent:  font.Size * 0.8,
		descent: font.Size * 0.2,
		lineH:   font.Size * max(font.LineHeight, 1.2),
	}
	if tl := ui.ShapeText("Ag中", font, 0); tl != nil {
		if lines := tl.Lines(); len(lines) > 0 {
			l := lines[0]
			if l.Ascent > 0 {
				m.ascent = l.Ascent
			}
			if l.Descent > 0 {
				m.descent = l.Descent
			}
			if l.Rect.H > 0 {
				m.lineH = l.Rect.H
			}
		}
	}

	shapedLineMetricsMu.Lock()
	shapedLineMetrics[font] = m
	shapedLineMetricsMu.Unlock()
	return m
}

// firstLineOpticalMetrics computes the exact Y baseline and glyph optical center
// inside richtext.EditorBase for the first line of a paragraph, matching mygo's
// half-leading line positioning (internal/text/layout.go) even when inline math
// attachments expand the line's ascent or descent.
func firstLineOpticalMetrics(font ui.Font, extraAscent, extraDescent float32) (baseline, centerY float32) {
	base := baseLineMetricsForFont(font)
	ascent := max(base.ascent, extraAscent)
	descent := max(base.descent, extraDescent)
	lineH := max(base.lineH, ascent+descent)
	baseline = (lineH-ascent-descent)/2 + ascent
	// Optical midpoint across Latin x-height/cap-height and CJK glyphs sitting on baseline
	// (uses base.ascent so taller superscript math still centers markers on the text glyphs).
	centerY = baseline - base.ascent*0.35
	return baseline, centerY
}

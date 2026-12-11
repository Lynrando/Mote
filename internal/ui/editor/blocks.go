package editor

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	mygoeditor "github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
	"github.com/Lynrando/Mote/internal/ui/state"
)

// codeBlockState caches the mygo/ui/editor.State and Mermaid view mode for a codeBlock node.
type codeBlockState struct {
	edState                 *mygoeditor.State
	mermaidMode             int // 0 = Split, 1 = Preview, 2 = Code
	mermaidPreviewSrc       string
	mermaidPreviewReady     bool
	mermaidPendingSrc       string
	mermaidPendingSince     time.Time
	lastCode                string
	lastLang                string
	lastBufVer              uint64
	lastSelAnchor           int
	lastSelCaret            int
	copiedUntil             time.Time
	lastFindScrolledMatch   int
	lastFindScrolledVersion int
	findHLBufVer            uint64
	findHLGen               int
	findHLActive            int
	findHLDark              bool
	findHLHadMatch          bool
	lastUsedFrame           uint64
}

type codeLanguageOption struct {
	Value string
	Label string
}

var supportedCodeLanguages = []codeLanguageOption{
	{Value: "plaintext", Label: "Plaintext"},
	{Value: "mermaid", Label: "Mermaid"},
	{Value: "go", Label: "Go"},
	{Value: "typescript", Label: "TypeScript"},
	{Value: "javascript", Label: "JavaScript"},
	{Value: "python", Label: "Python"},
	{Value: "rust", Label: "Rust"},
	{Value: "sql", Label: "SQL"},
	{Value: "json", Label: "JSON"},
	{Value: "yaml", Label: "YAML"},
	{Value: "bash", Label: "Bash"},
	{Value: "markdown", Label: "Markdown"},
	{Value: "html", Label: "HTML"},
	{Value: "css", Label: "CSS"},
	{Value: "cpp", Label: "C++"},
	{Value: "c", Label: "C"},
	{Value: "java", Label: "Java"},
	{Value: "kotlin", Label: "Kotlin"},
	{Value: "swift", Label: "Swift"},
	{Value: "ruby", Label: "Ruby"},
	{Value: "php", Label: "PHP"},
	{Value: "csharp", Label: "C#"},
	{Value: "toml", Label: "TOML"},
	{Value: "xml", Label: "XML"},
	{Value: "dockerfile", Label: "Dockerfile"},
	{Value: "graphql", Label: "GraphQL"},
	{Value: "diff", Label: "Diff"},
}

var calloutQuickEmojis = []string{"ℹ️", "💡", "⚠️", "📝", "✨", "📌", "🔥", "✅"}

var calloutQuickEmojiNames = []string{"Info", "Idea", "Warning", "Note", "Highlight", "Pin", "Important", "Done"}

var calloutVariantMeta = []struct {
	Key   string
	Label string
	Hue   string
}{
	{Key: "info", Label: "Info", Hue: "blue"},
	{Key: "tip", Label: "Tip", Hue: "green"},
	{Key: "warn", Label: "Warning", Hue: "orange"},
	{Key: "note", Label: "Note", Hue: "purple"},
}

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
						ui.Box(c).Key("ed-toggle-virt-" + parent.ID + "-" + itoa(skippedStart)).Height(totalH).Shrink(0)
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
				ui.Box(c).Key("ed-virt-gap-" + itoa(keyStart)).Height(totalH).Shrink(0)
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
	case "moteImage", "moteWhiteboard", "callout", "codeBlock", "table", "blockMath", "htmlBlock", "moteAttachment", "moteCollection":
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
	case "moteImage", "moteWhiteboard", "horizontalRule", "blockMath", "htmlBlock", "moteAttachment", "moteCollection":
		return true
	}
	return !isInlineBearingBlock(b.Type) && len(b.Children) == 0
}

func isNonTextSelectableBlock(t string) bool {
	switch t {
	case "moteImage", "moteWhiteboard", "horizontalRule", "blockMath", "htmlBlock", "moteAttachment", "codeBlock", "table", "moteCollection":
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

	if e.scrollTargetBlockID == blk.ID {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter, Animation: &design.AnimSmoothScroll})
		e.scrollTargetBlockID = ""
	} else if e.scrollNearestBlockID == blk.ID {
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
			body := ui.Column(c).Key("blk-body").Grow(1).Shrink(1).MinWidth(0)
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
	slot := ui.Row(c).
		Key("blk-gutter-"+blk.ID).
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
		acts = append(acts,
			blockMenuAct{
				id: "bm-up", icon: "arrow-up", label: "Move up", shortcut: "⌘⇧↑",
				disabled: moveLoc.Index <= 0, sepBefore: allowTurnInto,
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

// --- RichText Block Renderer (Paragraph / Heading / Toggle Summary) ---

func (e *BlockEditor) getOrSyncRichState(blk *BlockNode) *blockRichState {
	dark := theme.Dark()
	st, ok := e.richStates[blk.ID]
	if !ok {
		st = newBlockRichState(blk.Inlines)
		st.lastUsedFrame = e.frameSeq
		e.richStates[blk.ID] = st
		return st
	}
	st.lastUsedFrame = e.frameSeq
	if st.darkCached != dark {
		anchor, caret := st.doc.Selection()
		reg := newInlineRegistry()
		txt := InlinesToRichText(blk.Inlines, reg)
		st.reg = reg
		st.doc.SetText(txt)
		st.doc.SetSelection(anchor, caret)
		st.syncedVer = st.doc.Version()
		st.darkCached = dark
		st.spansVersion++
	}
	return st
}

func (e *BlockEditor) resetAllRichStates() {
	clear(e.richStates)
	clear(e.codeStates)
	clear(e.dirtyRichIDs)
	clear(e.dirtyCodeIDs)
}

type richBlockRenderOpts struct {
	placeholder   string
	headingLevel  int
	checkedStrike bool
	tightVertical bool
	tableCell     bool
	tableHeader   bool
	tableAlign    string
}

func (e *BlockEditor) renderRichTextBlock(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	placeholder string,
	headingLevel int,
	checkedStrike bool,
) {
	e.renderRichTextBlockOpts(c, blk, props, richBlockRenderOpts{
		placeholder:   placeholder,
		headingLevel:  headingLevel,
		checkedStrike: checkedStrike,
	})
}

func (e *BlockEditor) renderRichTextBlockWithPad(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	placeholder string,
	headingLevel int,
	checkedStrike bool,
	tightVertical bool,
) {
	e.renderRichTextBlockOpts(c, blk, props, richBlockRenderOpts{
		placeholder:   placeholder,
		headingLevel:  headingLevel,
		checkedStrike: checkedStrike,
		tightVertical: tightVertical,
	})
}

func (e *BlockEditor) renderTableCellParagraph(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	isHeader bool,
) {
	e.renderTableCellParagraphAligned(c, blk, props, isHeader, "")
}

func (e *BlockEditor) renderTableCellParagraphAligned(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	isHeader bool,
	align string,
) {
	e.renderRichTextBlockOpts(c, blk, props, richBlockRenderOpts{
		tableCell:   true,
		tableHeader: isHeader,
		tableAlign:  align,
	})
}

func (e *BlockEditor) renderRichTextBlockOpts(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	ro richBlockRenderOpts,
) {
	placeholder := ro.placeholder
	headingLevel := ro.headingLevel
	checkedStrike := ro.checkedStrike
	tightVertical := ro.tightVertical

	st := e.getOrSyncRichState(blk)
	if st.reg != nil {
		if e.inlineMathEditBlockID == blk.ID {
			st.reg.activeMathKey = e.inlineMathEditKey
		} else {
			st.reg.activeMathKey = ""
		}
	}
	metrics := contracts.DefaultTypographyMetrics()

	fontSize := metrics.BodySize
	fontWeight := 400
	lineHeight := metrics.LineHeight
	topPad := float32(3)
	bottomPad := float32(3)
	if ro.tableCell {
		fontSize = max(13, metrics.BodySize-1)
		lineHeight = 1.45
		topPad = 0
		bottomPad = 0
		if ro.tableHeader {
			fontWeight = 600
		}
	}
	switch headingLevel {
	case 1:
		fontSize = metrics.H1Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.32
		topPad = 14
		bottomPad = 4
	case 2:
		fontSize = metrics.H2Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.35
		topPad = 12
		bottomPad = 3
	case 3:
		fontSize = metrics.H3Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.38
		topPad = 8
		bottomPad = 2
	case 4:
		fontSize = metrics.H4Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.4
		topPad = 6
		bottomPad = 2
	case 5, 6:
		hm := theme.HeadingMetrics(headingLevel)
		fontSize = hm.Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.44
		topPad = 4
		bottomPad = 2
	}
	if st.reg != nil {
		st.reg.mathFontSize = fontSize
		if len(st.reg.inlineMaths) > 0 && st.mathFontSize != fontSize {
			anchor, caret := st.doc.Selection()
			reg := newInlineRegistry()
			reg.mathFontSize = fontSize
			reg.activeMathKey = st.reg.activeMathKey
			txt := InlinesToRichText(blk.Inlines, reg)
			st.reg = reg
			st.doc.SetText(txt)
			st.doc.SetSelection(anchor, caret)
			st.syncedVer = st.doc.Version()
			st.spansVersion++
			st.mathFontSize = fontSize
		} else if st.mathFontSize == 0 {
			st.mathFontSize = fontSize
		}
	}
	if tightVertical {
		topPad = 2
		bottomPad = 2
	}
	if props.Compact {
		topPad *= 0.5
		bottomPad *= 0.5
	}

	e.ensureFrameRTThemes()
	rtTheme := e.frameRTThemeNormal
	if checkedStrike {
		rtTheme = e.frameRTThemeTodoDone
	}

	blockMatches := e.matchesForBlock(blk.ID)
	isTemplateDoc := strings.HasPrefix(props.NoteID, "tpl:") || strings.HasPrefix(e.noteID, "tpl:")
	hasCommentMarks := blockHasAnyCommentMark(blk)
	spansVer := 1
	if len(blockMatches) > 0 || st.hadFindMatches {
		spansVer += e.findVersion * 100000
		activeLocal := -1
		if len(blockMatches) > 0 &&
			e.find.Current >= blockMatches[0].GlobalIndex &&
			e.find.Current <= blockMatches[len(blockMatches)-1].GlobalIndex {
			for i, m := range blockMatches {
				if m.GlobalIndex == e.find.Current {
					activeLocal = i
					break
				}
			}
		}
		if activeLocal >= 0 {
			spansVer += (activeLocal + 1) * 31
			st.hadActiveFindMatch = true
		} else if st.hadActiveFindMatch {
			st.hadActiveFindMatch = false
		}
		st.hadFindMatches = len(blockMatches) > 0
	}
	if hasCommentMarks || st.hadCommentMarks {
		cVer := e.frameCommentStyleVer
		if !e.frameCommentIndexReady {
			cVer = e.commentStyleVersion(props)
		}
		spansVer += cVer * 17
		st.hadCommentMarks = hasCommentMarks
	}
	if ro.tableHeader {
		spansVer += 3
	}
	if isTemplateDoc {
		spansVer += 7
	}
	activeCommentTID := e.frameActiveCommentID
	if !e.frameCommentIndexReady {
		activeCommentTID = e.activeCommentThreadID(props)
	}

	opts := richtext.EditorOptions{
		Label:        blk.Type,
		Placeholder:  placeholder,
		ReadOnly:     props.ReadOnly,
		NoMarkdown:   true,
		NoScrollbar:  true,
		Font:         ui.Font{Family: theme.UIFamily(), Size: fontSize, Weight: fontWeight, LineHeight: lineHeight},
		Theme:        rtTheme,
		SpansVersion: spansVer,
		TagStyle: func(tag string, s *ui.Span) {
			StyleNoteLinkSpan(tag, s)
			StyleInlineMathSpan(tag, s, st.reg)
			StyleCommentSpan(tag, s, func(tid string) bool {
				return e.isOpenCommentThread(tid, props)
			}, activeCommentTID)
		},
		Spans: func(paraIdx int, _ richtext.ParagraphStyle, spans []ui.Span) []ui.Span {
			spans = NormalizeAttachmentBaselineSpans(spans)
			if isTemplateDoc {
				spans = StyleTemplateMentionSpans(spans)
			}
			// Note: checkedStrike uses an optically centered DrawOver line instead of
			// spans[i].Strikethrough, because native baseline strikethrough sits too low on CJK glyphs.
			if len(blockMatches) == 0 {
				return spans
			}
			paraStart := 0
			idx := 0
			for start := range st.doc.Text().Paragraphs() {
				if idx == paraIdx {
					paraStart = start
					break
				}
				idx++
			}
			return HighlightSpansForMatches(spans, paraStart, blockMatches, e.find.Current)
		},
		OnLink: func(rawURL string) {
			if strings.HasPrefix(rawURL, noteLinkScheme) {
				key := strings.TrimPrefix(rawURL, noteLinkScheme)
				if nl, ok := st.reg.noteLinks[key]; ok && e.deps.OnOpenNoteLink != nil {
					e.clearNoteLinkHover()
					e.deps.OnOpenNoteLink(
						attrStr(nl.Attrs, "targetId"),
						attrStr(nl.Attrs, "label"),
						attrStr(nl.Attrs, "heading"),
					)
				}
				return
			}
			if strings.HasPrefix(rawURL, inlineMathScheme) {
				if !props.ReadOnly {
					key := strings.TrimPrefix(rawURL, inlineMathScheme)
					if im, ok := st.reg.inlineMaths[key]; ok {
						e.openInlineMathPopover(blk.ID, key, attrStr(im.Attrs, "latex"))
					}
				}
				return
			}
			if ui.SafeToOpen(rawURL) {
				c.Services().OpenURL(rawURL)
			}
		},
		OnLinkCommand: func() {
			if !props.ReadOnly {
				e.toolbarDropdown = tbDropLink
				e.linkInputBlock = blk.ID
				e.linkInputText = initialLinkInputText(st, st.doc.Formatting().Link)
				e.linkInputFocus = true
				e.linkSelectedIdx = 0
				e.linkNoteNavigated = false
				e.linkScrollToSelected = false
				e.invalidate()
			}
		},
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			handled := e.handleRichBlockKey(c, blk, st, key, mods, props)
			if !handled {
				e.markRichBlockDirty(blk.ID)
			}
			return handled
		},
		OnCommand: func(name string) bool {
			e.markRichBlockDirty(blk.ID)
			return e.handleRichBlockCommand(c, blk, st, name, props)
		},
	}

	wrap := ui.Column(c).Padding(topPad, 0, bottomPad, 0).Gap(4)
	wrap.ObserveInput(func(ev ui.InputEvent) {
		if isBufferMutatingInput(ev.Kind) {
			e.markRichBlockDirty(blk.ID)
		}
		if ev.Kind == ui.InputPointerDown && ev.Button == 0 && ev.Clicks == 1 && ev.Mods == 0 {
			if u, _, ok := e.selectableUnitForID(blk.ID); ok {
				e.armCrossBlockMouseDrag(u.ID, blk.ID, ev)
			}
		}
	})
	wrap.Children(func() {
		ed := richtext.EditorBase(c.Key("rt-"+blk.ID), st.doc, opts)
		if e.mouseSel.active && e.mouseSel.mode == mouseSelCrossBlock && e.mouseSel.pressBlockID == blk.ID {
			if btn, ok := ed.PressedButton(); ok && btn == 0 {
				e.mouseSel.pressAliveThisFrame = true
			}
		}
		minH := max(22, fontSize*lineHeight+4)
		extraH := float32(4)
		if ro.tableCell {
			minH = max(20, fontSize*lineHeight)
			extraH = 2
		}
		var blockH float32
		if h, ok := st.doc.ContentHeight(); ok && h > 0 {
			blockH = max(minH, h+extraH)
			ed.Height(blockH)
			availW := e.estimateRichBlockWidth(ro)
			st.estH = h
			st.estW = availW
			st.estFontSize = fontSize
			st.estVer = st.doc.Version()
			st.estExact = true
			delete(e.restoredRichHeights, blk.ID)
		} else {
			availW := e.estimateRichBlockWidth(ro)
			viewTop := e.scroll.Y - 620
			viewBot := e.scroll.Y + max(e.frameViewportH, 800) + 500
			nearViewport := e.frameEstY >= viewTop && e.frameEstY <= viewBot
			docVer := st.doc.Version()
			if rh, hasRestored := e.restoredRichHeights[blk.ID]; hasRestored && rh.h > 0 {
				rdw := rh.w - availW
				if rdw < 0 {
					rdw = -rdw
				}
				rdf := rh.fontSize - fontSize
				if rdf < 0 {
					rdf = -rdf
				}
				if rdw < 1 && rdf < 0.01 {
					st.estH = rh.h
					st.estW = availW
					st.estFontSize = fontSize
					st.estVer = docVer
					st.estExact = true
					// Exact measured height from prior visit matches width & font; skip forced
					// double-frame measure settle unless content/width changes.
					st.settleRequested = true
				}
				delete(e.restoredRichHeights, blk.ID)
			}
			dw := st.estW - availW
			if dw < 0 {
				dw = -dw
			}
			df := st.estFontSize - fontSize
			if df < 0 {
				df = -df
			}
			if st.estH > 0 && st.estVer == docVer && dw < 1 && df < 0.01 && (!nearViewport || st.estExact) {
				blockH = max(minH, st.estH+extraH)
			} else {
				var estH float32
				useExact := nearViewport && !c.Instant()
				if useExact {
					estH = e.estimateRichBlockFirstFrameHeight(st.doc.Text(), opts, rtTheme, availW, minH)
				} else {
					estH = estimateRichBlockFastHeight(st.doc.Text(), opts.Font, availW, minH)
				}
				st.estH = estH
				st.estW = availW
				st.estFontSize = fontSize
				st.estVer = docVer
				st.estExact = useExact
				blockH = max(minH, estH+extraH)
			}
			ed.Height(blockH)
			if !st.settleRequested {
				visH := e.frameViewportH
				if visH <= 0 {
					visH = 800
				}
				if eb := ed.Bounds(); eb.H > 0 && (e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0) {
					contentY := eb.Y - e.outerContentOrigin.Y
					if contentY+eb.H > e.scroll.Y && contentY < e.scroll.Y+visH {
						st.settleRequested = true
						e.needsMeasureSettle = true
					}
				} else {
					blkBottom := e.frameEstY + blockH + topPad + bottomPad
					if blkBottom > e.scroll.Y && e.frameEstY < e.scroll.Y+visH {
						if props.Header == nil || e.frameHeaderH > 0 || e.frameEstY < e.scroll.Y+visH-220 {
							st.settleRequested = true
						}
						e.needsMeasureSettle = true
					}
				}
			}
		}
		e.setTopBlockKnownHeight(blk.ID, blockH+topPad+bottomPad)
		if !ro.tableCell {
			e.frameEstY += blockH + topPad + bottomPad + 2
		}

		if ro.tableCell && ro.tableAlign != "" && ro.tableAlign != "left" {
			switch ro.tableAlign {
			case "center":
				ed.TextAlign(ui.Center)
				wrap.AlignItems(ui.Center)
			case "right":
				ed.TextAlign(ui.End)
				wrap.AlignItems(ui.End)
			}
		}
		if e.requestFocusBlockID == blk.ID {
			ed.Focus()
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = ""
		}

		if ed.Focused() && (e.requestFocusBlockID == "" || e.requestFocusBlockID == blk.ID) && e.requestSelectFocusID == "" {
			if e.selectedBlockID != "" {
				e.selectedBlockID = ""
			}
			e.dismissedSelectedBlockID = ""
			e.lastSelectedFocusedID = ""
			if e.focusedBlockID != "" && e.focusedBlockID != blk.ID {
				if e.slashMenu.open && e.slashMenu.blockID != blk.ID {
					e.slashMenu.open = false
				}
				if e.linkMenu.open && e.linkMenu.blockID != blk.ID {
					e.linkMenu.open = false
				}
			}
			if e.focusedBlockID != blk.ID {
				e.recordIfBlockBufferDirty(e.focusedBlockID)
			}
			e.focusedBlockID = blk.ID
			if e.renderingTableID != "" {
				e.focusedTableID = e.renderingTableID
				e.focusedTableRow = e.renderingTableRow
				e.focusedTableCol = e.renderingTableCol
			} else if ro.tableCell {
				if fLoc, okF := e.doc.FindBlock(blk.ID); okF {
					if fTbl, rI, cI, inT := EnclosingTableCell(fLoc); inT {
						e.focusedTableID = fTbl.ID
						e.focusedTableRow = rI
						e.focusedTableCol = cI
					}
				}
			}
			if b := ed.Bounds(); b.W > 0 || b.H > 0 {
				e.focusedAnchorBounds = b
			}
			if r, ok := st.doc.CaretRect(); ok {
				e.focusedCaretRect = r
			}
			e.anyEditorFocused = true
		} else if ed.Focused() {
			e.anyEditorFocused = true
		} else if e.focusedBlockID == blk.ID {
			if b := ed.Bounds(); b.W > 0 || b.H > 0 {
				e.focusedAnchorBounds = b
			}
		}

		if b := ed.Bounds(); b.W > 0 || b.H > 0 {
			// Record every rendered rich-text node (including paragraphs inside list items,
			// table cells, toggle summaries, callouts, and blockquotes) so inline comment
			// composers and thread cards stay anchored beside the selection instead of jumping to y=16.
			e.recordCommentBlockAnchor(blk, b)
			if isHeadingTextBlockType(blk.Type) {
				e.recordHeadingContentY(blk.ID, b)
				if blk.Type == "toggleHeadingSummary" && e.doc != nil {
					if hLoc, okH := e.doc.FindBlock(blk.ID); okH && hLoc.Parent != nil {
						e.recordHeadingContentY(hLoc.Parent.ID, b)
					}
				}
			}
		}

		if ed.Changed() || st.doc.Version() != st.syncedVer {
			e.syncRichDocToAST(blk, st, props)
		}
		if curSt, okCur := e.richStates[blk.ID]; okCur && curSt != nil && curSt.doc != nil {
			if curSt.doc.Version() == curSt.syncedVer {
				delete(e.dirtyRichIDs, blk.ID)
			} else {
				e.markRichBlockDirty(blk.ID)
			}
			curSt.lastSelAnchor, curSt.lastSelCaret = curSt.doc.Selection()
		} else {
			delete(e.dirtyRichIDs, blk.ID)
		}

		hasLinks := hasAnyNoteLink(blk.Inlines)
		hasOpenComments := hasAnyOpenCommentInlines(blk.Inlines, func(tid string) bool {
			return e.isOpenCommentThread(tid, props)
		})
		if hasOpenComments {
			edFont := opts.Font
			e.recordAndTrackInlineComments(c, blk, st, ed, edFont, props)
			wrap.HandleInput(func(ev ui.InputEvent) bool {
				e.checkInlineCommentClick(blk, st, ed, edFont, ev, props)
				return false
			})
		}
		if hasLinks || checkedStrike || hasOpenComments {
			drawFont := opts.Font
			hasStrikeText := checkedStrike && st.doc.Text().Len() > 0
			strikeCol := design.Alpha(theme.TodoDone(), 0.85)
			ed.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				if hasOpenComments {
					e.drawInlineCommentUnderlines(pt, r, st, drawFont, props)
				}
				if hasStrikeText {
					for _, lr := range st.todoStrikeLines(drawFont, r.W) {
						pt.Fill(ui.Rect{
							X: r.X + lr.X,
							Y: r.Y + lr.Y,
							W: lr.W,
							H: lr.H,
						}, strikeCol, 0.5)
					}
				}
				if hasLinks {
					e.drawInlineNoteLinkIcons(pt, r, st, drawFont)
				}
			})
		}

		if hasResolvedNoteLink(blk.Inlines) {
			e.trackInlineNoteLinkHover(c, blk, st, ed, opts.Font)
		}
	})
}

func trimLeadingRunesFromInlines(inlines []InlineNode, dropRunes int) []InlineNode {
	if dropRunes <= 0 {
		return cloneInlines(inlines)
	}
	var out []InlineNode
	rem := dropRunes
	for _, in := range inlines {
		if rem <= 0 {
			out = append(out, in.Clone())
			continue
		}
		if in.Type != "text" {
			n := utf8.RuneCountInString(InlinesPlainText([]InlineNode{in}))
			if n <= rem {
				rem -= n
			} else {
				rem = 0
				out = append(out, in.Clone())
			}
			continue
		}
		rs := []rune(in.Text)
		if len(rs) <= rem {
			rem -= len(rs)
			continue
		}
		cp := in.Clone()
		cp.Text = string(rs[rem:])
		rem = 0
		out = append(out, cp)
	}
	return out
}

func (e *BlockEditor) withNarrowedWidth(delta float32, fn func()) {
	prev := e.curPaperInnerW
	if prev > 0 && delta > 0 {
		e.curPaperInnerW = max(100, prev-delta)
	}
	fn()
	e.curPaperInnerW = prev
}

func (e *BlockEditor) estimateRichBlockWidth(ro richBlockRenderOpts) float32 {
	w := e.curPaperInnerW
	if w <= 0 {
		w = 680
		if e.renderingColList != nil && e.renderingColIdx >= 0 && e.renderingColIdx < len(e.renderingColList.Children) {
			col := e.renderingColList.Children[e.renderingColIdx]
			n := len(e.renderingColList.Children)
			if n > 1 {
				pct := 100.0 / float64(n)
				if col != nil {
					if v, ok := col.Attrs["width"].(float64); ok && v > 0 && v <= 100 {
						pct = v
					}
				}
				w = (w - float32(n-1)*16) * float32(pct/100.0)
			}
		}
		if ro.tableCell {
			return max(100, w/3)
		}
		return max(120, w)
	}
	if ro.tableCell {
		return max(40, w)
	}
	return max(120, w)
}

func estimateRichBlockFastHeight(
	txt richtext.Text,
	baseFont ui.Font,
	availW float32,
	minH float32,
) float32 {
	if txt.Len() == 0 {
		if lineH := baseFont.Size * baseFont.LineHeight; lineH > 0 {
			return lineH
		}
		return minH
	}
	lineH := baseFont.Size * baseFont.LineHeight
	if lineH <= 0 {
		lineH = minH
	}
	if availW < 40 {
		availW = 40
	}
	var totalH float32
	for _, para := range txt.Paragraphs() {
		if len(para.Runs) == 0 {
			totalH += lineH
			continue
		}
		var runW float32
		for _, r := range para.Runs {
			if at := r.Attributes.Attachment; at != nil && at.Width > 0 {
				runW += min(at.Width, availW)
				continue
			}
			for _, ch := range r.Text {
				if ch >= 0x1100 {
					runW += baseFont.Size
				} else {
					runW += baseFont.Size * 0.56
				}
			}
		}
		lines := int(runW/availW) + 1
		if lines < 1 {
			lines = 1
		}
		totalH += float32(lines) * lineH
	}
	if totalH < lineH {
		return lineH
	}
	return totalH
}

func (e *BlockEditor) estimateRichBlockFirstFrameHeight(
	txt richtext.Text,
	opts richtext.EditorOptions,
	rtTheme *richtext.Theme,
	availW float32,
	minH float32,
) float32 {
	baseFont := opts.Font
	lineH := baseFont.Size * baseFont.LineHeight
	if lineH <= 0 {
		lineH = minH
	}
	if txt.Len() == 0 {
		return lineH
	}
	codeFamily := ""
	codeScale := float32(0.90)
	if rtTheme != nil {
		codeFamily = rtTheme.CodeFont
		if rtTheme.CodeSize > 0 {
			codeScale = rtTheme.CodeSize
		}
	}
	wrapW := richtextWrapWidth(availW)
	var totalH float32
	for _, para := range txt.Paragraphs() {
		if len(para.Runs) == 0 {
			totalH += baseFont.Size * baseFont.LineHeight
			continue
		}
		spans := make([]ui.Span, 0, len(para.Runs))
		for _, r := range para.Runs {
			if r.Text == "" {
				continue
			}
			sp := ui.Span{
				Text:   r.Text,
				Font:   r.Attributes.Font,
				Size:   r.Attributes.Size,
				Weight: r.Attributes.Weight,
				Italic: r.Attributes.Italic,
			}
			if r.Attributes.Code {
				if codeFamily != "" {
					sp.Font = codeFamily
				}
				if sp.Size == 0 {
					sp.Size = baseFont.Size * codeScale
				}
				sp.Radius = max(3, sp.Size/4)
			}
			if r.Attributes.Tag != "" && opts.TagStyle != nil {
				opts.TagStyle(r.Attributes.Tag, &sp)
			}
			if at := r.Attributes.Attachment; at != nil && at.Width > 0 {
				w, h := at.Width, at.Height
				if wrapW > 0 && w > wrapW {
					h = h * wrapW / w
					w = wrapW
				}
				sp.ObjectWidth = w
				sp.ObjectHeight = h
			}
			spans = append(spans, sp)
		}
		if len(spans) == 0 {
			totalH += baseFont.Size * baseFont.LineHeight
			continue
		}
		layout := ui.ShapeRichTextWith(spans, baseFont, ui.TextShape{Width: wrapW})
		_, lh := layout.Size()
		if lh <= 0 {
			lh = baseFont.Size * baseFont.LineHeight
		}
		totalH += lh
	}
	if totalH < lineH {
		return lineH
	}
	return totalH
}

func (e *BlockEditor) syncRichDocToAST(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) {
	e.markTypingHideHandles()
	now := e.now()
	anchor, caret := st.doc.Selection()
	prevAnchor, prevCaret := st.lastSelAnchor, st.lastSelCaret
	rawText := st.doc.Text()
	hadComment := blockHasAnyCommentMark(blk)
	nlModified, nlDeletedCaret := hasModifiedNoteLinkRun(rawText, st.reg)
	newInlines := RichTextToInlines(rawText, st.reg)
	oldPlain := InlinesPlainText(blk.Inlines)
	newPlain := InlinesPlainText(newInlines)

	if len(e.selectedBlockIDs) > 0 {
		// Only replace multi-selected blocks when the plain text actually changed (typing / IME
		// commit), never on inline-format shortcuts (e.g. Cmd+B/I/U) that leave plain text identical.
		if oldPlain == newPlain {
			e.rebuildRichStateFromAST(blk, caret)
			return
		}
		prevLo := min(prevAnchor, prevCaret)
		if !props.ReadOnly && caret > prevLo && caret <= rawText.Len() {
			if inserted := rawText.Slice(prevLo, caret).String(); inserted != "" {
				// Mark st clean before mutateStructural so flushPendingEditsToHistory does not
				// copy the transient keystroke onto blk prior to cloning the pre-replace Undo snapshot.
				st.syncedVer = st.doc.Version()
				e.replaceSelectedBlocksWithText(inserted, props)
				return
			}
		}
		e.clearMultiBlockSelection()
	}

	if !nlModified && oldPlain == newPlain && inlineSlicesEqual(blk.Inlines, newInlines) {
		st.syncedVer = st.doc.Version()
		st.lastSelAnchor, st.lastSelCaret = anchor, caret
		return
	}

	coalesceKey := "type:" + blk.ID
	if oldPlain == newPlain {
		// Pure inline formatting change (Bold/Italic/Underline/Color/Link): distinct undo step.
		coalesceKey = ""
	}
	canCoalesce := e.history.CanCoalesce(coalesceKey, now)
	var before *DocumentAST
	ensureBefore := func() *DocumentAST {
		if before == nil {
			before = e.snapshotBeforeArbitraryMutation()
		}
		return before
	}
	forkSingle := func() (*DocumentAST, int64) {
		b, w, overhead := e.cowForkBlock(blk.ID)
		if w != nil {
			blk = w
		}
		if b == nil {
			b = e.snapshotBeforeArbitraryMutation()
			return b, estimateDocumentBytes(b)
		}
		return b, overhead
	}

	if nlModified {
		snap, overhead := forkSingle()
		nextCaret := caret
		if nlDeletedCaret >= 0 {
			nextCaret = nlDeletedCaret
		}
		blk.Inlines = newInlines
		e.history.PushOwnedBytes(snap, blk.ID, anchor, caret, "", now, overhead+estimateBlockShallowBytes(blk))
		e.rebuildRichStateFromAST(blk, nextCaret)
		if nextSt, okSt := e.richStates[blk.ID]; okSt && nextSt != nil && nextSt.doc != nil {
			nextSt.doc.SetTypingAttributes(richtext.Attributes{})
			if nlDeletedCaret < 0 {
				e.updateInlineMenuTrigger(blk, nextSt)
			}
		}
		e.emitInlineTypingChange(blk, hadComment, props)
		e.invalidate()
		return
	}

	// 1a. Check inline math shortcut ($...$)
	if converted, didMath := ConvertInlineMathShortcut(newInlines); didMath {
		snap, overhead := forkSingle()
		blk.Inlines = converted
		e.history.PushOwnedBytes(snap, blk.ID, anchor, caret, "", now, overhead+estimateBlockShallowBytes(blk))
		e.rebuildRichStateFromAST(blk, -1)
		e.emitInlineTypingChange(blk, hadComment, props)
		return
	}

	// 1b. Check live inline Markdown delimiters (**bold**, __bold__, *italic*, `code`, ~~strike~~)
	if mdConverted, newCaret, baseMarks, didMD := ConvertInlineMarkdownShortcut(newInlines, caret); didMD {
		// Push the exact literal state right before auto-formatting using a CoW path fork so a single
		// ⌘Z restores the literal Markdown characters without cloning unmodified sibling blocks.
		if w := e.ensureBlockWritable(blk.ID); w != nil {
			blk = w
		}
		blk.Inlines = newInlines
		if canCoalesce {
			e.history.TouchCoalesce(now)
		}
		beforeAuto, overhead := forkSingle()
		blk.Inlines = mdConverted
		e.history.PushOwnedBytes(beforeAuto, blk.ID, caret, caret, "", now, overhead+estimateBlockShallowBytes(blk))

		e.rebuildRichStateFromAST(blk, newCaret)
		if nextSt, okSt := e.richStates[blk.ID]; okSt && nextSt != nil && nextSt.doc != nil {
			nextSt.doc.SetTypingAttributes(marksToRichAttrs(baseMarks, nextSt.reg))
		}
		e.closeInlineMenus()
		e.emitInlineTypingChange(blk, hadComment, props)
		e.invalidate()
		return
	}

	// 1c. Check live inline Markdown link shortcut ([label](https://...))
	if linkConverted, newCaret, baseMarks, didLink := ConvertInlineLinkShortcut(newInlines, caret); didLink {
		if w := e.ensureBlockWritable(blk.ID); w != nil {
			blk = w
		}
		blk.Inlines = newInlines
		if canCoalesce {
			e.history.TouchCoalesce(now)
		}
		beforeAuto, overhead := forkSingle()
		blk.Inlines = linkConverted
		e.history.PushOwnedBytes(beforeAuto, blk.ID, caret, caret, "", now, overhead+estimateBlockShallowBytes(blk))

		e.rebuildRichStateFromAST(blk, newCaret)
		if nextSt, okSt := e.richStates[blk.ID]; okSt && nextSt != nil && nextSt.doc != nil {
			nextSt.doc.SetTypingAttributes(marksToRichAttrs(baseMarks, nextSt.reg))
		}
		e.closeInlineMenus()
		e.emitInlineTypingChange(blk, hadComment, props)
		e.invalidate()
		return
	}

	// 1d. Check live closed wikilink shortcut ([[Title]], [[Title#Heading]], [[Title|Alias]])
	if wl, okWL := findClosedWikilinkAtCaret(newInlines, caret); okWL {
		ensureBefore()
		blk.Inlines = newInlines
		st.syncedVer = st.doc.Version()
		if e.tryConvertClosedWikilink(blk, st, before, anchor, caret, wl, props) {
			return
		}
	}

	// 2a. Check instant Markdown heading shortcuts (# .. ####) inside any Toggle summary!
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") && len(newInlines) > 0 {
		plain := newPlain
		if len(plain) >= 2 && (plain[0] == '#' || plain[0] == '>') && strings.IndexByte(plain, '\n') < 0 {
			matchedLvl := 0
			prefixRunes := 0
			startOff := 0
			if plain[0] == '>' {
				startOff = 1
			}
			lvl := 0
			for startOff+lvl < len(plain) && plain[startOff+lvl] == '#' && lvl < 4 {
				lvl++
			}
			if lvl >= 1 && startOff+lvl < len(plain) && plain[startOff+lvl] == ' ' {
				matchedLvl = lvl
				prefixRunes = startOff + lvl + 1
			}
			if matchedLvl > 0 {
				if loc, ok := e.doc.FindBlock(blk.ID); ok && loc.Parent != nil &&
					(loc.Parent.Type == "toggleBlock" || loc.Parent.Type == "toggleHeading") {
					ensureBefore()
					parent := loc.Parent
					open := parent.IsToggleOpen()
					parent.Type = "toggleHeading"
					parent.SetAttr("level", matchedLvl)
					parent.SetAttr("open", open)
					blk.Inlines = trimLeadingRunesFromInlines(newInlines, prefixRunes)
					st.syncedVer = st.doc.Version()
					newCaret := max(0, caret-prefixRunes)
					e.history.PushOwned(before, blk.ID, anchor, caret, "", now)
					e.rebuildRichStateFromAST(blk, newCaret)
					e.closeInlineMenus()
					e.emitChange(props)
					e.invalidate()
					return
				}
			}
		}
	}

	// 2b. Check instant Markdown block shortcuts when editing a paragraph
	if blk.Type == "paragraph" && len(newInlines) > 0 {
		plain := newPlain
		if strings.IndexByte(plain, '\n') < 0 {
			if sc := DetectMarkdownBlockShortcut(plain); sc.Matched {
				ensureBefore()
				blk.Inlines = newInlines
				st.syncedVer = st.doc.Version()
				e.history.PushOwned(before, blk.ID, anchor, caret, "", now)
				e.applyMarkdownShortcut(blk, sc, props)
				return
			}
		}
	}

	// 3. Push coalesced typing undo entry (zero node clone when coalescing within 1s, CoW path fork otherwise!)
	if canCoalesce {
		if w := e.ensureBlockWritable(blk.ID); w != nil {
			blk = w
		}
		blk.Inlines = newInlines
		st.syncedVer = st.doc.Version()
		st.lastSelAnchor, st.lastSelCaret = anchor, caret
		e.history.TouchCoalesce(now)
	} else if before != nil {
		blk.Inlines = newInlines
		st.syncedVer = st.doc.Version()
		st.lastSelAnchor, st.lastSelCaret = anchor, caret
		e.history.PushOwned(before, blk.ID, prevAnchor, prevCaret, coalesceKey, now)
	} else {
		snap, overhead := forkSingle()
		blk.Inlines = newInlines
		st.syncedVer = st.doc.Version()
		st.lastSelAnchor, st.lastSelCaret = anchor, caret
		e.history.PushOwnedBytes(snap, blk.ID, prevAnchor, prevCaret, coalesceKey, now, overhead+estimateBlockShallowBytes(blk))
	}
	e.emitInlineTypingChange(blk, hadComment, props)

	// 4. Detect "/", "[[", "@" completion triggers at caret
	e.updateInlineMenuTrigger(blk, st)
}

func (e *BlockEditor) applyMarkdownShortcut(blk *BlockNode, sc MarkdownShortcutResult, props contracts.BlockEditorProps) {
	loc, ok := e.doc.FindBlock(blk.ID)
	if !ok || loc.List == nil {
		return
	}
	var next *BlockNode
	focusID := ""
	switch sc.TargetKind {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		lvl := int(sc.TargetKind[1] - '0')
		next = NewHeadingBlock(lvl, sc.Remaining)
		focusID = next.ID
	case "toggleH1", "toggleH2", "toggleH3", "toggleH4":
		lvl := int(sc.TargetKind[7] - '0')
		next = NewToggleHeadingBlock(lvl, sc.Remaining, true)
		if sum, _ := next.ToggleParts(); sum != nil {
			focusID = sum.ID
		}
	case "blockquote":
		next = NewBlockquoteBlock(sc.Remaining)
		focusID = next.Children[0].ID
	case "bulletList":
		next = NewBulletListBlock(sc.Remaining)
		focusID = next.Children[0].Children[0].ID
	case "orderedList":
		next = NewOrderedListBlock(sc.StartNum, sc.Remaining)
		focusID = next.Children[0].Children[0].ID
	case "taskList":
		next = NewTaskListBlock(sc.Checked, sc.Remaining)
		focusID = next.Children[0].Children[0].ID
	case "codeBlock":
		lang := sc.Language
		if sc.LanguageExplicit {
			e.rememberCodeLanguage(lang)
		} else {
			lang = e.preferredCodeLanguage()
		}
		next = NewCodeBlock(lang, "")
		focusID = next.ID
	case "horizontalRule":
		hr := NewHorizontalRuleBlock()
		after := NewParagraphBlock("")
		e.doc.ReplaceBlock(blk.ID, hr, after)
		delete(e.richStates, blk.ID)
		e.requestFocusBlockID = after.ID
		e.closeInlineMenus()
		e.emitChange(props)
		return
	case "blockMath":
		next = NewBlockMathBlock("")
		focusID = next.ID
		e.beginBlockMathEdit(next, e.focusedAnchorBounds)
	default:
		return
	}
	delete(e.richStates, blk.ID)
	(*loc.List)[loc.Index] = next
	e.doc.InvalidateIndex()
	if focusID != "" {
		e.requestFocusBlockID = focusID
	}
	e.closeInlineMenus()
	e.emitChange(props)
}

func (e *BlockEditor) rebuildRichStateFromAST(blk *BlockNode, caretAt int) {
	reg := newInlineRegistry()
	txt := InlinesToRichText(blk.Inlines, reg)
	st, ok := e.richStates[blk.ID]
	if !ok {
		st = &blockRichState{doc: richtext.NewDocument(txt), reg: reg, darkCached: theme.Dark()}
		e.richStates[blk.ID] = st
	} else {
		st.reg = reg
		st.doc.SetText(txt)
		st.darkCached = theme.Dark()
	}
	if caretAt >= 0 {
		pos := min(caretAt, txt.Len())
		st.doc.SetSelection(pos, pos)
	}
	st.syncedVer = st.doc.Version()
	st.lastSelAnchor, st.lastSelCaret = st.doc.Selection()
	st.lastUsedFrame = e.frameSeq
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

func (st *blockRichState) todoStrikeLines(font ui.Font, width float32) []ui.Rect {
	if st == nil || st.doc == nil || width <= 0 {
		return nil
	}
	ver := st.doc.Version()
	wBkt := layoutWidthBucket(width)
	if st.todoStrikeValid &&
		st.todoStrikeVer == ver &&
		st.todoStrikeWidthBkt == wBkt &&
		st.todoStrikeFontSz == font.Size &&
		st.todoStrikeLineH == font.LineHeight &&
		st.todoStrikeFamily == font.Family &&
		st.todoStrikeWeight == font.Weight {
		return st.todoStrikeRects
	}
	rects := computeTodoStrikeLines(st.doc.Text().String(), font, width)
	st.todoStrikeValid = true
	st.todoStrikeVer = ver
	st.todoStrikeWidthBkt = wBkt
	st.todoStrikeFontSz = font.Size
	st.todoStrikeLineH = font.LineHeight
	st.todoStrikeFamily = font.Family
	st.todoStrikeWeight = font.Weight
	st.todoStrikeRects = rects
	return rects
}

// computeTodoStrikeLines returns optically centered strikethrough line rectangles (relative to
// the editor's top-left corner) for each rendered line of a completed todo item.
func computeTodoStrikeLines(text string, font ui.Font, width float32) []ui.Rect {
	if strings.TrimSpace(text) == "" || width <= 0 {
		return nil
	}
	tl := ui.ShapeText(text, font, richtextWrapWidth(width))
	if tl == nil {
		return nil
	}
	lines := tl.Lines()
	out := make([]ui.Rect, 0, len(lines))
	for _, line := range lines {
		if line.Rect.W <= 0 {
			continue
		}
		var y float32
		if line.Baseline > 0 && line.Ascent > 0 {
			// Optical center across CJK ideographs and Latin x-height/cap-height.
			y = line.Baseline - line.Ascent*0.34
		} else {
			y = line.Rect.Y + line.Rect.H*0.50
		}
		minY := line.Rect.Y + 1
		maxY := line.Rect.Y + line.Rect.H - 1
		if maxY > minY {
			if y < minY {
				y = minY
			}
			if y > maxY {
				y = maxY
			}
		}
		w := min(line.Rect.W, width)
		out = append(out, ui.Rect{X: line.Rect.X, Y: y, W: w, H: 1.15})
	}
	return out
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

func (e *BlockEditor) isMermaidPreviewCodeBlock(blk *BlockNode) bool {
	if blk == nil || blk.Type != "codeBlock" {
		return false
	}
	if tiptap.NormalizeCodeLanguage(blk.AttrString("language")) != "mermaid" {
		return false
	}
	readOnly := e.hasLastProps && e.lastProps.ReadOnly
	cs := e.getOrSyncCodeState(blk, readOnly)
	return cs != nil && cs.mermaidMode == 1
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

func (e *BlockEditor) beginBlockMathEdit(blk *BlockNode, anchor ui.Rect) {
	if blk == nil || blk.Type != "blockMath" {
		return
	}
	orig := blk.AttrString("latex")
	e.history.BreakCoalescing()
	e.mathEditBlockID = blk.ID
	e.mathEditLatex = orig
	e.mathEditOrigLatex = orig
	e.mathEditHadLiveMut = false
	e.mathEditFocusInput = true
	if anchor.W > 0 || anchor.H > 0 {
		e.mathEditAnchorRect = anchor
	}
}

func (e *BlockEditor) cancelBlockMathEdit(props contracts.BlockEditorProps) {
	mathID := e.mathEditBlockID
	orig := e.mathEditOrigLatex
	hadLiveMut := e.mathEditHadLiveMut
	e.mathEditBlockID = ""
	e.mathEditLatex = ""
	e.mathEditOrigLatex = ""
	e.mathEditHadLiveMut = false
	e.mathEditFocusInput = false
	e.mathEditLayout = nil
	e.mathEditLayoutText = ""
	e.mathEditLayoutFont = ""
	e.mathEditLayoutSize = 0
	if mathID == "" {
		return
	}
	if loc, ok := e.doc.FindBlock(mathID); ok && loc.Block != nil && loc.Block.Type == "blockMath" {
		changed := loc.Block.AttrString("latex") != orig
		if changed {
			if w := e.ensureBlockWritable(mathID); w != nil {
				w.SetAttr("latex", orig)
			} else {
				loc.Block.SetAttr("latex", orig)
			}
		}
		if hadLiveMut {
			cKey := "math:" + mathID
			e.history.DropUndoWithCoalesceKey(cKey)
			e.history.BreakCoalescing()
		}
		if changed {
			if e.find.open {
				e.recomputeFindMatches()
			}
			e.emitChangeWithFlags(props, false, false)
		}
		e.selectBlock(mathID)
		return
	}
	e.invalidate()
}

func (e *BlockEditor) openBlockMathEditor(blk *BlockNode) {
	if blk == nil || blk.Type != "blockMath" {
		return
	}
	e.closeInlineMenus()
	e.blockMenuID = ""
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.lastSelectedFocusedID = ""
	e.dismissedSelectedBlockID = ""
	e.focusedBlockID = ""
	e.beginBlockMathEdit(blk, e.selectedBlockAnchorRect)
	e.invalidate()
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
		if sha := blk.AttrString("sha256"); sha != "" && e.onOpenAttachment != nil {
			e.openAttachment(sha, blk.AttrString("filename"), blk.AttrString("mimeType"), AttachmentActionOpen)
			return true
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
		if wbID := blk.AttrString("whiteboardId"); wbID != "" {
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

func (e *BlockEditor) blockInlineMathExtents(blk *BlockNode) (maxAscent, maxDescent float32) {
	if blk == nil || !hasInlineMathNode(blk.Inlines) {
		return 0, 0
	}
	st := e.getOrSyncRichState(blk)
	if st == nil || st.reg == nil {
		return 0, 0
	}
	for _, m := range st.reg.mathMetrics {
		if m.ascent > maxAscent {
			maxAscent = m.ascent
		}
		if m.descent > maxDescent {
			maxDescent = m.descent
		}
	}
	return maxAscent, maxDescent
}

func hasInlineMathNode(inlines []InlineNode) bool {
	for _, in := range inlines {
		if in.Type == "inlineMath" {
			return true
		}
	}
	return false
}

// --- Toggle Heading & Toggle Block ---

func toggleSummaryFont(blk *BlockNode, isHeading bool, props contracts.BlockEditorProps) ui.Font {
	metrics := contracts.DefaultTypographyMetrics()
	fontSize := metrics.BodySize
	fontWeight := 400
	lineHeight := metrics.LineHeight
	if isHeading && blk != nil {
		switch blk.HeadingLevel() {
		case 1:
			fontSize = metrics.H1Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.32
		case 2:
			fontSize = metrics.H2Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.35
		case 3:
			fontSize = metrics.H3Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.38
		case 4:
			fontSize = metrics.H4Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.4
		case 5, 6:
			hm := theme.HeadingMetrics(blk.HeadingLevel())
			fontSize = hm.Size
			fontWeight = int(metrics.HeadingWeight)
			lineHeight = 1.44
		}
	}
	return ui.Font{Family: theme.UIFamily(), Size: fontSize, Weight: fontWeight, LineHeight: lineHeight}
}

func (e *BlockEditor) toggleChevronTopMargin(blk *BlockNode, summary *BlockNode, isHeading bool, props contracts.BlockEditorProps) float32 {
	font := toggleSummaryFont(blk, isHeading, props)
	extraA, extraD := e.blockInlineMathExtents(summary)
	_, centerY := firstLineOpticalMetrics(font, extraA, extraD)
	summaryTopPad := float32(2) // tightVertical=true in renderToggleContainer
	if props.Compact {
		summaryTopPad *= 0.5
	}
	return max(0, summaryTopPad+centerY-11) // 22×22 trigger centered on centerY
}

func (e *BlockEditor) renderToggleContainer(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int, isHeading bool) {
	ensureToggleChildren(blk)
	summary, content := blk.ToggleParts()
	open := blk.IsToggleOpen()

	topPad := toggleHeadingTopPad(blk, isHeading, props.Compact)
	chevronTopM := e.toggleChevronTopMargin(blk, summary, isHeading, props)
	col := ui.Column(c).Gap(0).Padding(topPad, 0, 0, 0)
	col.Children(func() {
		header := ui.Row(c).AlignItems(ui.Start).Gap(6)
		header.Children(func() {
			toggleLabel := "Expand toggle"
			if open {
				toggleLabel = "Collapse toggle"
			}
			trig := ui.ButtonBase(c.Key("toggle-trig-"+blk.ID)).
				Label(toggleLabel).
				Size(22, 22).
				Margin(chevronTopM, 0, 0, 0).
				Shrink(0).
				Radius(5).
				Justify(ui.Center).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				FocusRing(false).
				KeepFocus().
				Transition(design.WithMotion(c, design.TransitionColors())).
				OnClick(func() {
					nextOpen := !open
					if w := e.ensureBlockWritable(blk.ID); w != nil {
						w.SetToggleOpen(nextOpen)
					} else {
						blk.SetToggleOpen(nextOpen)
					}
					e.topBITValid = false
					if !props.ReadOnly {
						// Persist toggle fold state without pushing onto Undo or clearing Redo.
						e.emitChangeWithFlags(props, false, true)
					}
					e.invalidate()
				})
			if trig.Hovered() {
				trig.Background(design.ColorWashHover())
			}
			targetDeg := float32(0)
			if open {
				targetDeg = 90
			}
			deg := targetDeg
			if !c.Preferences().ReduceMotion && !c.Instant() {
				anim := design.AnimDisclosure
				if !open {
					anim = design.AnimDisclosureOut
				}
				deg = trig.AnimateTo("chev-rot", targetDeg, anim)
			}
			trig.Children(func() {
				ui.Box(c).Size(14, 14).Draw(func(pt *ui.Painter, r ui.Rect) {
					drawChevronTriangle(pt, r, deg, design.ColorMutedForeground())
				})
			})

			sumBox := ui.Column(c).Grow(1).Shrink(1).MinWidth(0)
			sumBox.Children(func() {
				lvl := 0
				ph := "Toggle"
				if isHeading {
					lvl = blk.HeadingLevel()
					ph = fmt.Sprintf("Toggle heading %d", lvl)
				}
				e.withNarrowedWidth(28, func() {
					e.renderRichTextBlockWithPad(c, summary, props, ph, lvl, false, true)
				})
			})
		})

		hasToggleBody := content != nil && (len(content.Children) > 0 || !props.ReadOnly)
		design.Disclosure(c, "toggle-body-"+blk.ID, open && hasToggleBody, func() {
			if !hasToggleBody {
				return
			}
			ui.Column(c).FillWidth().Padding(4, 0, 2, 28).Children(func() {
				if len(content.Children) == 0 {
					if !props.ReadOnly {
						emptyRow := ui.ButtonBase(c.Key("toggle-empty-"+blk.ID)).
							FillWidth().
							MinHeight(26).
							Padding(3, 6).
							Radius(5).
							AlignItems(ui.Center).
							Justify(ui.Start).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Label("Empty toggle. Click or drop blocks inside.").
							KeepFocus().
							Transition(design.WithMotion(c, design.TransitionColors()))
						if emptyRow.Hovered() {
							emptyRow.Background(design.ColorWashHover())
						}
						activeDragID := e.draggingBlockID
						if activeDragID == "" {
							activeDragID = e.pressedHandleBlockID
						}
						if _, over := ui.DragOver[state.DragBlockPayload](emptyRow); over && activeDragID != "" && activeDragID != blk.ID {
							emptyRow.Background(design.ColorBrandAccentSoft())
						}
						if _, dropped := ui.Drop[state.DragBlockPayload](emptyRow); dropped && activeDragID != "" && activeDragID != blk.ID {
							srcID := activeDragID
							e.draggingBlockID = ""
							e.pressedHandleBlockID = ""
							e.lastDropTargetID = ""
							e.lastDropSide = dropNone
							e.mutateStructural(props, func() bool {
								return e.doc.MoveBlockIntoContainer(srcID, content.ID)
							})
						}
						emptyRow.Children(func() {
							ui.Text(c, "Empty toggle. Click or drop blocks inside.").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(contracts.DefaultTypographyMetrics().BodySize).
								TextColor(design.ColorPlaceholder())
						})
						if emptyRow.Clicked() {
							e.mutateStructural(props, func() bool {
								newP := NewParagraphBlock("")
								content.Children = append(content.Children, newP)
								e.rebuildRichStateFromAST(newP, 0)
								e.focusedBlockID = newP.ID
								e.requestFocusBlockID = newP.ID
								return true
							})
						}
					}
					return
				}
				e.frameEstY += 4
				e.withNarrowedWidth(28, func() {
					e.renderBlockListIn(c, content, &content.Children, props, depth+1)
				})
				e.frameEstY += 2
			})
		})
	})
}

func toggleHeadingTopPad(blk *BlockNode, isHeading bool, compact bool) float32 {
	// Subtract the 2pt tightVertical topPad already applied inside renderRichTextBlockWithPad
	// so toggleHeading matches heading (14/12/8/6/4) and toggleBlock matches paragraph (3).
	pad := float32(1)
	if isHeading {
		switch blk.HeadingLevel() {
		case 1:
			pad = 12
		case 2:
			pad = 10
		case 3:
			pad = 6
		case 4:
			pad = 4
		default:
			pad = 2
		}
	}
	if compact {
		pad *= 0.5
	}
	return pad
}

func drawChevronTriangle(pt *ui.Painter, r ui.Rect, deg float32, col ui.Color) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	rad := float64(deg) * 3.141592653589793 / 180.0
	sinA := float32(sinApprox(rad))
	cosA := float32(cosApprox(rad))
	rot := func(x, y float32) (float32, float32) {
		return cx + x*cosA - y*sinA, cy + x*sinA + y*cosA
	}
	var path ui.Path
	x0, y0 := rot(-2.5, -4)
	x1, y1 := rot(3.5, 0)
	x2, y2 := rot(-2.5, 4)
	path.MoveTo(x0, y0).LineTo(x1, y1).LineTo(x2, y2).Close()
	pt.FillPath(&path, col)
}

func sinApprox(rad float64) float64 {
	const pi = 3.141592653589793
	for rad > pi {
		rad -= 2 * pi
	}
	for rad < -pi {
		rad += 2 * pi
	}
	x2 := rad * rad
	return rad * (1 - x2/6*(1-x2/20*(1-x2/42)))
}

func cosApprox(rad float64) float64 {
	const pi = 3.141592653589793
	return sinApprox(pi/2 - rad)
}

// --- Lists (Bullet / Ordered / Task using design.Checkbox) ---

const editorListVirtThreshold = 48

func (e *BlockEditor) estimateListItemHeight(item *BlockNode) float32 {
	if item == nil {
		return 30
	}
	if h, ok := e.listItemHeights[item.ID]; ok && h > 0 {
		return h
	}
	if len(item.Children) == 1 && item.Children[0] != nil && item.Children[0].Type == "paragraph" {
		if st, ok := e.richStates[item.Children[0].ID]; ok && st != nil {
			if ch, hasH := st.doc.ContentHeight(); hasH && ch > 0 {
				return ch + 8
			}
			if st.estH > 0 {
				return st.estH + 8
			}
		}
		return 30
	}
	total := float32(0)
	for _, ch := range item.Children {
		if ch == nil {
			continue
		}
		if ch.Type == "paragraph" {
			if st, ok := e.richStates[ch.ID]; ok && st != nil {
				if ph, hasH := st.doc.ContentHeight(); hasH && ph > 0 {
					total += ph + 8
					continue
				}
				if st.estH > 0 {
					total += st.estH + 8
					continue
				}
			}
			total += 30
		} else {
			total += e.estimateTopLevelBlockHeight(ch)
		}
	}
	if total < 30 {
		return 30
	}
	return total
}

func (e *BlockEditor) listPinnedItemIDs(listBlk *BlockNode) map[string]bool {
	if e.listPinnedIDs == nil {
		e.listPinnedIDs = make(map[string]bool, 8)
	} else {
		clear(e.listPinnedIDs)
	}
	pinned := e.listPinnedIDs
	if listBlk == nil || e.doc == nil {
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
		if loc.Parent == listBlk && loc.Block != nil {
			pinned[loc.Block.ID] = true
			return
		}
		for i, anc := range loc.Ancestors {
			if anc == listBlk {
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
	e.pinActiveCommentAnchors(pinID)
	if len(e.selectedBlockIDs) > 0 {
		pinID(e.multiSelAnchorID)
		pinID(e.multiSelHeadID)
	}
	return pinned
}

func (e *BlockEditor) listItemGutterSpec(listBlk, listParent *BlockNode, depth int) (showGutter bool, leftOff, slotW, rightBridge, slotGap float32) {
	inCol := e.renderingColList != nil && e.renderingColIdx >= 0
	const gutterW float32 = 44
	slotW = gutterW
	slotGap = 1
	if depth == 0 {
		return true, -EditorTopHandleGutterWidth, gutterW, 0, 1
	}
	if inCol {
		if depth == 1 && e.renderingColIdx == 0 {
			return true, -EditorTopHandleGutterWidth, gutterW, 0, 1
		}
		if depth == 1 && e.renderingColIdx > 0 {
			return true, -columnInnerGutterW, columnInnerSlotW, 0, 0
		}
	}
	if listParent == nil && listBlk != nil && e.doc != nil {
		if loc, ok := e.doc.FindBlock(listBlk.ID); ok {
			listParent = loc.Parent
		}
	}
	leftOff = nestedGutterLeftOffset(listParent, depth)
	if leftOff == -46 {
		slotW = 46
		rightBridge = 2
	}
	return true, leftOff, slotW, rightBridge, slotGap
}

func (e *BlockEditor) renderListBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int, kind string) {
	start := blk.AttrInt("start", 1)
	listDepth := e.renderingListDepth
	gap := float32(2)
	if props.Compact {
		gap = 1
	}
	showItemGutter := false
	var gutterLeftOff, gutterSlotW, gutterBridge, gutterGap float32
	if !props.ReadOnly && !props.Compact {
		showItemGutter, gutterLeftOff, gutterSlotW, gutterBridge, gutterGap = e.listItemGutterSpec(blk, e.renderingParent, depth)
	}

	col := ui.Column(c).Gap(gap)
	colBounds := col.Bounds()
	col.Children(func() {
		items := e.acquireBlockSlice(blk.Children)
		defer e.releaseBlockSlice(items)

		useListVirt := depth == 0 && !props.Compact &&
			len(items) > editorListVirtThreshold &&
			e.frameViewportH > 0
		var pinned map[string]bool
		var viewTop, viewBot float32
		if useListVirt {
			e.topLevelVirtActiveThisFrame = true
			pinned = e.listPinnedItemIDs(blk)
			if colBounds.W > 0 || colBounds.H > 0 {
				relTop := e.frameScrollTopY - colBounds.Y
				viewTop = relTop - 600
				viewBot = relTop + max(e.frameViewportH, 600) + 800
			} else {
				viewTop = e.scroll.Y - e.frameEstY - 600
				viewBot = e.scroll.Y - e.frameEstY + max(e.frameViewportH, 600) + 800
			}
		}

		curY := float32(0)
		skippedStart := -1
		skippedH := float32(0)
		skippedCount := 0
		flushSkipped := func() {
			if skippedCount > 0 {
				totalH := skippedH + float32(skippedCount-1)*gap
				if totalH > 0 {
					ui.Box(c).Key("ed-list-virt-" + blk.ID + "-" + itoa(skippedStart)).Height(totalH).Shrink(0)
				}
				skippedStart = -1
				skippedH = 0
				skippedCount = 0
			}
		}

		lastIdx := len(items) - 1
		for idx, item := range items {
			if item == nil {
				continue
			}
			var estH float32
			if useListVirt {
				estH = e.estimateListItemHeight(item)
				inView := (curY+estH >= viewTop && curY <= viewBot) || idx == 0 || idx == lastIdx || pinned[item.ID]
				if !inView {
					if skippedStart < 0 {
						skippedStart = idx
					}
					skippedH += estH
					skippedCount++
					curY += estH + gap
					e.frameEstY += estH + gap
					continue
				}
				flushSkipped()
			}
			c.Key(item.ID)
			checked := kind == "task" && item.AttrBool("checked", false)

			itemWrap := ui.Column(c).Radius(design.SurfaceRadiusControl())
			if e.scrollTargetBlockID == item.ID {
				itemWrap.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter, Animation: &design.AnimSmoothScroll})
				e.scrollTargetBlockID = ""
			} else if e.scrollNearestBlockID == item.ID {
				itemWrap.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
				e.scrollNearestBlockID = ""
			}
			itemBounds := itemWrap.Bounds()
			if itemBounds.W > 0 || itemBounds.H > 0 {
				e.recordCommentBlockAnchor(item, itemBounds)
				if depth == 0 {
					e.recordSelectableRect(item.ID, itemBounds)
				}
				if useListVirt && itemBounds.H > 0 {
					e.recordListItemHeight(item.ID, itemBounds.H)
				}
			}
			itemID := item.ID
			itemDepth := depth
			itemWrap.ObserveInput(func(ev ui.InputEvent) {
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
							if subA, itemA, _, okA := e.nestedListItemScope(anchor); okA {
								if subB, itemB, _, okB := e.nestedListItemScope(itemID); okB && subA.ID == subB.ID {
									if itemA.ID != itemB.ID || len(e.selectedBlockIDs) > 0 {
										if e.setMultiBlockRange(anchor, itemID) {
											e.requestMultiSelFocus = true
										}
									}
									return
								}
							}
							if itemDepth == 0 {
								aUnit, _, okA := e.selectableUnitForID(anchor)
								bUnit, _, okB := e.selectableUnitForID(itemID)
								if okA && okB && (aUnit.ID != bUnit.ID || len(e.selectedBlockIDs) > 0) {
									if e.setMultiBlockRange(aUnit.ID, bUnit.ID) {
										e.requestMultiSelFocus = true
									}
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

			var overSide blockDropSide
			if !props.ReadOnly {
				activeDragID := e.draggingBlockID
				if activeDragID == "" {
					activeDragID = e.pressedHandleBlockID
				}
				if _, over := ui.DragOver[state.DragBlockPayload](itemWrap); over && activeDragID != "" && activeDragID != item.ID {
					b := itemWrap.Bounds()
					_, py, okPtr := itemWrap.PointerPosition()
					h := b.H
					if h <= 0 {
						h = 26
					}
					if okPtr {
						overSide = listItemDropSide(e.doc, &blk.Children, activeDragID, idx, py, h)
						e.lastDropTargetID = item.ID
						e.lastDropSide = overSide
					}
				}
				if payload, dropped := ui.Drop[state.DragBlockPayload](itemWrap); dropped {
					srcID := activeDragID
					if srcID == "" && payload.NoteID == e.noteID && payload.BlockIndex >= 0 && payload.BlockIndex < len(blk.Children) {
						srcID = blk.Children[payload.BlockIndex].ID
					}
					dropSide := dropBefore
					if _, py, okPtr := itemWrap.PointerPosition(); okPtr {
						h := max(float32(26), itemWrap.Bounds().H)
						dropSide = listItemDropSide(e.doc, &blk.Children, srcID, idx, py, h)
					} else if e.lastDropTargetID == item.ID && e.lastDropSide != dropNone {
						dropSide = e.lastDropSide
					}
					e.draggingBlockID = ""
					e.pressedHandleBlockID = ""
					e.lastDropTargetID = ""
					e.lastDropSide = dropNone
					if srcID != "" && srcID != item.ID {
						e.mutateStructural(props, func() bool {
							return e.doc.MoveBlockToTarget(srcID, item.ID, dropSide)
						})
					}
				}
			}

			isItemMultiSel := e.selectedBlockIDs[item.ID]
			selTarget := float32(0)
			if isItemMultiSel {
				selTarget = 1
			}
			selAlpha := selTarget
			if !c.Preferences().ReduceMotion && !c.Instant() {
				selAlpha = itemWrap.AnimateTo("sel-alpha", selTarget, design.AnimMicro)
			}
			if overSide != dropNone || selAlpha > 0.01 {
				indicatorCol := design.ColorBrandAccent()
				selWash := design.Alpha(indicatorCol, 0.08*selAlpha)
				selRad := design.SurfaceRadiusControl()
				drawSel := selAlpha > 0.01
				sideSnap := overSide
				itemWrap.DrawOver(func(pt *ui.Painter, r ui.Rect) {
					if drawSel {
						pt.Fill(r, selWash, selRad)
					}
					if sideSnap == dropBefore {
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, indicatorCol, 1)
					} else if sideSnap == dropAfter {
						pt.Fill(ui.Rect{X: r.X, Y: max(r.Y, r.Y+r.H-2), W: r.W, H: 2}, indicatorCol, 1)
					}
				})
			}

			itemHovered := itemWrap.Hovered()
			itemMenuOpen := e.blockMenuID == item.ID
			if itemMenuOpen {
				itemWrap.Background(theme.BlockHover())
			}

			itemWrap.Children(func() {
				savedInner := e.innerHoveredThisFrame
				e.innerHoveredThisFrame = false

				// Zero outer vertical padding so list items match paragraph block height/pitch exactly
				// and never accumulate extra bottom gap across nested sublists.
				// Unified 28pt left text-start (2pt pad + 20pt marker slot + 6pt gap = 28pt, matching toggleBlock).
				row := ui.Row(c).AlignItems(ui.Start).Gap(6).Padding(0, 0, 0, 2)
				e.decorateBlockForComments(row, item, blk, len(blk.Children), design.SurfaceRadiusControl(), itemHovered, props)
				row.Children(func() {
					metrics := contracts.DefaultTypographyMetrics()
					bodyFont := ui.Font{
						Family:     theme.UIFamily(),
						Size:       metrics.BodySize,
						Weight:     400,
						LineHeight: metrics.LineHeight,
					}
					var firstPara *BlockNode
					if len(item.Children) > 0 && item.Children[0] != nil && item.Children[0].Type == "paragraph" {
						firstPara = item.Children[0]
					}
					extraA, extraD := e.blockInlineMathExtents(firstPara)
					textBaseline, textCenterY := firstLineOpticalMetrics(bodyFont, extraA, extraD)
					itemTextTopPad := float32(3) // matches normal paragraph topPad in renderRichTextBlockOpts
					if props.Compact {
						itemTextTopPad *= 0.5
					}
					markerCenterY := itemTextTopPad + textCenterY

					switch kind {
					case "bullet":
						dotSize := float32(5)
						if listDepth%3 == 2 {
							dotSize = 4.5
						}
						dotTop := max(0, markerCenterY-dotSize/2)
						dotInk := design.Alpha(theme.Text(), 0.72)
						ui.Column(c).Width(20).Shrink(0).Padding(dotTop, 0, 0, 0).AlignItems(ui.Center).Children(func() {
							switch listDepth % 3 {
							case 0:
								ui.Box(c).Size(5, 5).Radius(3).Background(dotInk)
							case 1:
								ui.Box(c).Size(5, 5).Radius(3).Border(1, dotInk)
							default:
								ui.Box(c).Size(4.5, 4.5).Radius(1).Background(dotInk)
							}
						})
					case "ordered":
						numBaseline, _ := firstLineOpticalMetrics(bodyFont, 0, 0)
						numTop := max(0, itemTextTopPad+textBaseline-numBaseline)
						ui.Text(c, fmt.Sprintf("%d.", start+idx)).
							Font(theme.UIFamily()).
							FontSize(metrics.BodySize).
							LineHeight(metrics.LineHeight).
							TextColor(design.ColorMutedForeground()).
							MinWidth(20).
							Padding(numTop, 0, 0, 0).
							SingleLine()
					case "task":
						it := item
						nextVal := !checked
						cbTopPad := max(0, markerCenterY-design.GeoOf().Checkbox/2)
						cbBox := ui.Column(c).Width(20).Padding(cbTopPad, 0, 0, 0).AlignItems(ui.Center).Shrink(0)
						cbBox.Children(func() {
							cb := design.Checkbox(
								c,
								checked,
								design.WithCheckboxID("task-cb-"+it.ID),
								design.WithSurfaceStyle(),
								design.WithCheckboxDisabled(props.ReadOnly),
								design.WithCheckboxOnClick(func() {
									if props.ReadOnly {
										return
									}
									e.mutateBlockSingle(props, it.ID, false, false, func(w *BlockNode) bool {
										w.SetAttr("checked", nextVal)
										return true
									})
								}),
							)
							cb.KeepFocus()
						})
					}

					contentCol := ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(gap)
					contentCol.Children(func() {
						if len(item.Children) == 0 {
							item.Children = []*BlockNode{NewParagraphBlock("")}
						}
						markerDelta := float32(28)
						e.withNarrowedWidth(markerDelta, func() {
							savedListDepth := e.renderingListDepth
							savedParent := e.renderingParent
							e.renderingListDepth = listDepth + 1
							e.renderingParent = item
							children := e.acquireBlockSlice(item.Children)
							for cIdx, child := range children {
								if child == nil {
									continue
								}
								if cIdx == 0 && child.Type == "paragraph" {
									c.Key(child.ID)
									e.renderRichTextBlock(c, child, props, "", 0, checked)
								} else if isFlatListContainer(child.Type) {
									c.Key(child.ID)
									e.renderBlockContent(c, child, props, depth+1)
								} else {
									e.renderBlockItem(c, item, &item.Children, cIdx, child, props, depth+1)
								}
							}
							e.releaseBlockSlice(children)
							e.renderingListDepth = savedListDepth
							e.renderingParent = savedParent
						})
					})
				})

				childClaimedHover := e.innerHoveredThisFrame
				thisClaimed := false
				if showItemGutter {
					thisClaimed = e.renderBlockHandleSlot(
						c,
						blk,
						idx,
						item,
						props,
						gutterLeftOff,
						handleTopMargin(item, props.Compact),
						gutterSlotW,
						gutterBridge,
						gutterGap,
						itemHovered && !childClaimedHover,
						itemMenuOpen,
					)
				}
				e.innerHoveredThisFrame = savedInner || childClaimedHover || thisClaimed
			})
			if useListVirt {
				if itemBounds.H > 0 {
					curY += itemBounds.H + gap
				} else {
					curY += estH + gap
				}
			}
		}
		if useListVirt {
			flushSkipped()
		}
	})
}

// appendMergedListItemChildren re-parents surviving nested children (sublists, secondary
// paragraphs, cards) onto dstItem when two sibling listItem/taskItem nodes merge, coalescing
// adjacent same-type sublists so ProseMirror list invariants remain clean.
func appendMergedListItemChildren(dstItem *BlockNode, extras []*BlockNode) {
	if dstItem == nil || len(extras) == 0 {
		return
	}
	for _, ch := range extras {
		if ch == nil {
			continue
		}
		if n := len(dstItem.Children); n > 0 && isFlatListContainer(ch.Type) &&
			dstItem.Children[n-1] != nil && dstItem.Children[n-1].Type == ch.Type {
			dstItem.Children[n-1].Children = append(dstItem.Children[n-1].Children, ch.Children...)
			continue
		}
		dstItem.Children = append(dstItem.Children, ch)
	}
}

// --- Blockquote & Callout (theme.QuoteBar, theme.CalloutBg / theme.CalloutBorder) ---

func (e *BlockEditor) renderBlockquote(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	barCol := theme.QuoteBar()
	box := ui.Column(c).
		PaddingStart(14).
		PaddingY(4).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			if r.H <= 2 {
				return
			}
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + 2, W: 3, H: max(4, r.H-4)}, barCol, 1.5)
		})
	box.Children(func() {
		if len(blk.Children) == 0 {
			blk.Children = []*BlockNode{NewParagraphBlock("")}
		}
		e.withNarrowedWidth(17, func() {
			e.renderBlockListIn(c, blk, &blk.Children, props, depth+1)
		})
	})
}

func resolveCalloutColors(blk *BlockNode) (bg, border ui.Color, hue string) {
	variant := normalizeCalloutVariant(blk.AttrString("variant"))
	hue = strings.TrimSpace(blk.AttrString("hue"))
	if hue == "" {
		hue = calloutHueForVariant(variant)
	}
	var okBg, okBd bool
	bg, okBg = theme.CalloutBg("light-" + hue)
	if !okBg {
		bg, _ = theme.CalloutBg("light-orange")
	}
	border, okBd = theme.CalloutBorder(hue)
	if !okBd {
		border, _ = theme.CalloutBorder("orange")
	}
	return bg, border, hue
}

func (e *BlockEditor) renderCallout(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	variant := normalizeCalloutVariant(blk.AttrString("variant"))
	emoji := blk.AttrString("emoji")
	if emoji == "" {
		emoji = defaultCalloutEmoji(variant)
	}
	bgCol, borderCol, _ := resolveCalloutColors(blk)

	card := ui.Row(c).
		Background(bgCol).
		Border(1, design.Alpha(borderCol, 0.55)).
		Radius(design.SurfaceRadiusBlock()).
		Padding(10, 14).
		Gap(10).
		AlignItems(ui.Start)

	card.Children(func() {
		var emojiRect ui.Rect
		emojiBtn := design.GhostButton("callout-emoji-" + blk.ID).
			Size(design.ButtonXs).
			Width(26).
			Height(26).
			PaddingX(0).
			Selected(e.calloutMenuID == blk.ID).
			Disabled(props.ReadOnly).
			Tooltip("Change icon & style").
			KeepFocus().
			Child(func(c *ui.Context) {
				ui.Text(c, emoji).FontSize(16).SingleLine()
			}).
			OnClick(func() {
				if e.calloutMenuID == blk.ID {
					e.calloutMenuID = ""
				} else {
					e.blockMenuID = ""
					e.codeLangMenuID = ""
					e.closeTableMenu()
					e.calloutMenuID = blk.ID
					e.calloutMenuIdx = 0
					e.calloutMenuAnchorRect = emojiRect
				}
				e.invalidate()
			}).
			Render(c)
		emojiBtn.Label("Callout style")

		emojiRect = emojiBtn.Bounds()
		if e.calloutMenuID == blk.ID && (emojiRect.W > 0 || emojiRect.H > 0) {
			e.calloutMenuAnchorRect = emojiRect
		}

		body := ui.Column(c).Grow(1).Shrink(1).MinWidth(0)
		body.Children(func() {
			if len(blk.Children) == 0 {
				blk.Children = []*BlockNode{NewParagraphBlock("")}
			}
			e.withNarrowedWidth(66, func() {
				e.renderBlockListIn(c, blk, &blk.Children, props, depth+1)
			})
		})
	})
}

func (e *BlockEditor) renderCalloutPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.calloutMenuID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.calloutMenuID)
	if !ok || loc.Block.Type != "callout" {
		e.calloutMenuID = ""
		return
	}
	blk := loc.Block
	variant := normalizeCalloutVariant(blk.AttrString("variant"))
	_, _, curHue := resolveCalloutColors(blk)

	anchor := e.calloutMenuAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 80, Y: 140, W: 26, H: 26}
	}

	ui.Overlay(c, func() {
		left, top, _, _ := e.placePopover(c, anchor, design.AlignStart, 252, 168, 220)
		numVars := len(calloutVariantMeta)
		numHues := len(theme.Hues)
		numEmojis := len(calloutQuickEmojis)
		totalCalloutItems := numVars + numHues + numEmojis
		e.calloutMenuIdx = clampInt(e.calloutMenuIdx, 0, totalCalloutItems-1)
		applyCalloutIdx := func(idx int) {
			if idx < numVars {
				v := calloutVariantMeta[idx]
				e.mutateStructural(props, func() bool {
					blk.SetAttr("variant", v.Key)
					blk.SetAttr("hue", v.Hue)
					blk.SetAttr("emoji", defaultCalloutEmoji(v.Key))
					return true
				})
			} else if idx < numVars+numHues {
				hueName := theme.Hues[idx-numVars]
				e.mutateStructural(props, func() bool {
					blk.SetAttr("hue", hueName)
					return true
				})
			} else {
				nextEm := calloutQuickEmojis[idx-numVars-numHues]
				e.mutateStructural(props, func() bool {
					blk.SetAttr("emoji", nextEm)
					return true
				})
			}
			e.calloutMenuID = ""
		}
		pop := design.NewPopover("callout-menu").
			Width(252).
			OnClickOutside(func() {
				e.calloutMenuID = ""
			}).
			Render(c, func(c *ui.Context) {
				e.bindEditorMenuNav(c, design.MenuNav{
					Count:     totalCalloutItems,
					Index:     e.calloutMenuIdx,
					KeepFocus: true,
					OnIndex: func(next int) {
						e.calloutMenuIdx = next
						e.invalidate()
					},
					OnSelect: func(idx int) {
						applyCalloutIdx(idx)
					},
					OnClose: func() {
						e.calloutMenuID = ""
						e.invalidate()
					},
				})
				ui.Column(c).Padding(10, 12).Gap(10).Children(func() {
					// Variant presets
					ui.Row(c).Gap(4).Children(func() {
						for i, vm := range calloutVariantMeta {
							idx := i
							v := vm
							isSel := (v.Key == variant && (blk.AttrString("hue") == "" || blk.AttrString("hue") == v.Hue)) || e.calloutMenuIdx == idx
							el := design.GhostButton("co-var-" + v.Key).
								Size(design.ButtonXs).
								Label(v.Label).
								Selected(isSel).
								KeepFocus().
								OnClick(func() {
									applyCalloutIdx(idx)
								}).
								Render(c)
							if el.Hovered() {
								e.calloutMenuIdx = idx
							}
						}
					})

					// Hue swatches (design.Swatch)
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						for i, h := range theme.Hues {
							idx := numVars + i
							hueName := h
							hueLabel := friendlyColorName(hueName, "Default")
							fill, _ := theme.CalloutBg("light-" + hueName)
							el := design.Swatch(c, "co-hue-"+hueName, fill, 22, curHue == hueName || e.calloutMenuIdx == idx, func() {
								applyCalloutIdx(idx)
							}, nil).Tooltip(hueLabel).Label("Callout color: " + hueLabel).KeepFocus()
							if el.Hovered() {
								e.calloutMenuIdx = idx
							}
						}
					})

					design.Separator(c)

					// Quick emoji picker
					ui.Row(c).Gap(2).Wrap().Children(func() {
						for i, em := range calloutQuickEmojis {
							idx := numVars + numHues + i
							nextEm := em
							emLabel := nextEm
							if i < len(calloutQuickEmojiNames) {
								emLabel = calloutQuickEmojiNames[i]
							}
							el := design.GhostButton("co-em-" + itoa(i)).
								Size(design.ButtonXs).
								Width(26).
								Height(26).
								PaddingX(0).
								Selected(e.calloutMenuIdx == idx).
								Tooltip(emLabel).
								KeepFocus().
								Child(func(c *ui.Context) {
									ui.Text(c, nextEm).FontSize(14).SingleLine()
								}).
								OnClick(func() {
									applyCalloutIdx(idx)
								}).
								Render(c).
								Label(emLabel)
							if el.Hovered() {
								e.calloutMenuIdx = idx
							}
						}
					})
				})
			})
		pop.Absolute().Left(left).Top(top).KeepFocus()
		e.trackOverlay(pop)
	})
}

// --- Code Block & Mermaid Tri-Mode (theme.CodeBg / theme.CodeBorder + design.Popover + design.GhostButton) ---

var (
	moteCodeThemeMu        sync.Mutex
	moteCodeThemeDark      bool
	moteCodeThemeBg        ui.Color
	moteCodeThemeText      ui.Color
	moteCodeThemeFocused   *mygoeditor.Theme
	moteCodeThemeUnfocused *mygoeditor.Theme
)

func moteCodeTheme(focused bool) *mygoeditor.Theme {
	dark := theme.Dark()
	bg := theme.CodeBg()
	fg := theme.Text()
	moteCodeThemeMu.Lock()
	if moteCodeThemeFocused != nil && moteCodeThemeUnfocused != nil &&
		moteCodeThemeDark == dark && moteCodeThemeBg == bg && moteCodeThemeText == fg {
		ct := moteCodeThemeUnfocused
		if focused {
			ct = moteCodeThemeFocused
		}
		moteCodeThemeMu.Unlock()
		return ct
	}
	moteCodeThemeMu.Unlock()

	ct := &mygoeditor.Theme{Background: bg, Text: fg}
	set := func(k mygoeditor.TokenKind, col ui.Color) { ct.Tokens[k] = mygoeditor.TokenStyle{Color: col} }

	blue := themeHueOrText("blue")
	green := themeHueOrText("green")
	orange := themeHueOrText("orange")
	purple := themeHueOrText("purple")
	red := themeHueOrText("red")
	yellow := themeHueOrText("yellow")

	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenText, mygoeditor.TokenVariable, mygoeditor.TokenEscape} {
		set(k, fg)
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenKeyword, mygoeditor.TokenOperator, mygoeditor.TokenPunctuation, mygoeditor.TokenConstant, mygoeditor.TokenHeading} {
		set(k, blue)
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenString, mygoeditor.TokenRegexp, mygoeditor.TokenInserted, mygoeditor.TokenCode} {
		set(k, green)
	}
	for _, k := range []mygoeditor.TokenKind{mygoeditor.TokenProperty, mygoeditor.TokenNumber, mygoeditor.TokenTag, mygoeditor.TokenLink, mygoeditor.TokenDeleted} {
		set(k, orange)
	}
	set(mygoeditor.TokenType, yellow)
	set(mygoeditor.TokenFunction, blue)
	set(mygoeditor.TokenAttribute, purple)
	set(mygoeditor.TokenMeta, theme.TextCaption())
	set(mygoeditor.TokenInvalid, red)
	ct.Tokens[mygoeditor.TokenComment] = mygoeditor.TokenStyle{Color: theme.TextCaption(), Italic: true}

	// Non-zero RGB with A=0 bypasses mygoeditor Theme.resolve's `== (ui.Color{})` default fill
	// so resting unfocused code blocks paint zero active-line band or bracket-match box.
	ctUnfocused := *ct
	transparentSentinel := ui.Color{R: 1, G: 0, B: 0, A: 0}
	ctUnfocused.ActiveLine = transparentSentinel
	ctUnfocused.MatchingBracket = transparentSentinel

	moteCodeThemeMu.Lock()
	moteCodeThemeDark = dark
	moteCodeThemeBg = bg
	moteCodeThemeText = fg
	moteCodeThemeFocused = ct
	moteCodeThemeUnfocused = &ctUnfocused
	out := moteCodeThemeUnfocused
	if focused {
		out = moteCodeThemeFocused
	}
	moteCodeThemeMu.Unlock()
	return out
}

func codeLanguageName(lang string) string {
	norm := tiptap.NormalizeCodeLanguage(lang)
	for _, opt := range supportedCodeLanguages {
		if opt.Value == norm {
			return opt.Label
		}
	}
	if l := mygoeditor.LanguageNamed(norm); l != nil {
		return l.Name
	}
	return "Plaintext"
}

func (e *BlockEditor) getOrSyncCodeState(blk *BlockNode, readOnly bool) *codeBlockState {
	lang := tiptap.NormalizeCodeLanguage(blk.AttrString("language"))
	src := blk.CodeText()
	softWrap := blk.AttrBool("wrap", true)
	lineNums := mygoeditor.LineNumbersOff
	if blk.AttrBool("lineNumbers", false) {
		lineNums = mygoeditor.LineNumbersOn
	}
	st, ok := e.codeStates[blk.ID]
	if !ok {
		buf := mygoeditor.NewBuffer(src)
		if l := mygoeditor.LanguageNamed(lang); l != nil {
			buf.SetLanguage(l)
		}
		initMermaidMode := 0
		if lang == "mermaid" && strings.TrimSpace(src) != "" {
			initMermaidMode = 1
		}
		st = &codeBlockState{
			edState: &mygoeditor.State{
				Buffer:       buf,
				Font:         ui.Font{Family: theme.MonoFamily(), Size: 13},
				LineHeight:   1.55,
				SoftWrap:     softWrap,
				FitContent:   true,
				NoScrollbars: softWrap,
				NoFolding:    true,
				ReadOnly:     readOnly,
				LineNumbers:  lineNums,
				NoActiveLine: e.focusedBlockID != blk.ID,
				Theme:        moteCodeTheme(e.focusedBlockID == blk.ID),
				Placeholder:  "Write code…",
			},
			mermaidMode:           initMermaidMode,
			mermaidPreviewSrc:     src,
			mermaidPreviewReady:   true,
			mermaidPendingSrc:     src,
			lastCode:              src,
			lastLang:              lang,
			lastBufVer:            buf.Version(),
			lastFindScrolledMatch: -1,
			lastUsedFrame:         e.frameSeq,
		}
		e.codeStates[blk.ID] = st
		return st
	}
	st.lastUsedFrame = e.frameSeq
	isFocused := e.focusedBlockID == blk.ID
	st.edState.ReadOnly = readOnly
	st.edState.SoftWrap = softWrap
	st.edState.NoScrollbars = softWrap
	st.edState.LineNumbers = lineNums
	st.edState.NoActiveLine = !isFocused
	st.edState.Theme = moteCodeTheme(isFocused)
	if st.lastLang != lang {
		st.edState.Buffer.SetLanguage(mygoeditor.LanguageNamed(lang))
		st.lastLang = lang
	}
	if src != st.lastCode && st.edState.Buffer.String() != src {
		st.edState.Buffer.Reset(src)
		st.lastCode = src
		st.mermaidPreviewSrc = src
		st.mermaidPreviewReady = true
		st.mermaidPendingSrc = src
		st.lastBufVer = st.edState.Buffer.Version()
		sel := st.edState.Selection()
		st.lastSelAnchor, st.lastSelCaret = sel.Anchor, sel.Head
	}
	return st
}

func (e *BlockEditor) navigateFromCodeBlock(blk *BlockNode, key ui.Key, props contracts.BlockEditorProps) bool {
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
	if key == ui.KeyUp || key == ui.KeyDown {
		if loc, hasLoc := e.doc.FindBlock(blk.ID); hasLoc {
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
						clear(e.selectedBlockIDs)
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
	}
	if key == ui.KeyUp || key == ui.KeyLeft {
		if idx > 0 {
			e.focusBlockWithCaret(navs[idx-1], true)
			return true
		}
		if idx == 0 && key == ui.KeyUp && props.OnUpAtDocStart != nil {
			e.closeInlineMenus()
			e.selectedBlockID = ""
			clear(e.selectedBlockIDs)
			e.focusedBlockID = ""
			props.OnUpAtDocStart()
			return true
		}
	}
	if (key == ui.KeyDown || key == ui.KeyRight) && idx+1 < len(navs) {
		e.focusBlockWithCaret(navs[idx+1], false)
		return true
	}
	return false
}

func (e *BlockEditor) renderCodeBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	lang := tiptap.NormalizeCodeLanguage(blk.AttrString("language"))
	st := e.getOrSyncCodeState(blk, props.ReadOnly)
	isMermaid := lang == "mermaid"
	isMermaidPreview := isMermaid && st.mermaidMode == 1

	st.edState.OnInput = func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerMove && e.mouseSel.active && e.mouseSel.crossedBlock {
			return true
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
				if len(e.selectedBlockIDs) > 0 {
					if !e.allSelectableUnitsSelected() {
						e.selectAllBlocks()
					}
					return true
				}
				sel := st.edState.Selection()
				n := st.edState.Buffer.Len()
				if n > 0 && !(sel.Start() == 0 && sel.End() == n) {
					return false
				}
				e.selectAllBlocks()
				return true
			case "copy":
				if len(e.selectedBlockIDs) > 0 {
					e.copySelectedBlocks(c)
					return true
				}
			case "cut":
				if len(e.selectedBlockIDs) > 0 && !props.ReadOnly {
					if e.copySelectedBlocks(c) {
						e.deleteSelectedBlocks(props)
					}
					return true
				}
			case "paste":
				if len(e.selectedBlockIDs) > 0 && !props.ReadOnly {
					return e.pasteOverSelectedBlocks(c, false, props)
				}
			case "pasteAndMatchStyle":
				if len(e.selectedBlockIDs) > 0 && !props.ReadOnly {
					return e.pasteOverSelectedBlocks(c, true, props)
				}
			}
			return false
		}
		if ev.Kind != ui.InputKeyDown {
			if ev.Kind == ui.InputText && len(e.selectedBlockIDs) > 0 {
				if !props.ReadOnly && ev.Text != "" {
					return e.replaceSelectedBlocksWithText(ev.Text, props)
				}
				e.clearMultiBlockSelection()
			}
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
		if (e.find.open || e.find.query != "") && ev.Key == ui.KeyG && (ev.Mods == ui.Cmd || ev.Mods == (ui.Cmd|ui.Shift)) {
			if !e.find.open {
				e.find.open = true
				e.recomputeFindMatches()
			}
			if ev.Mods&ui.Shift != 0 {
				e.FindNavigate(-1, props)
			} else {
				e.FindNavigate(1, props)
			}
			return true
		}
		if !props.ReadOnly && !props.DisableComments && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyM {
			e.OpenSelectionOrBlockComment(props)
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
		if len(e.selectedBlockIDs) > 0 {
			if e.handleMultiSelectionKey(c, ev.Key, ev.Mods, props) {
				return true
			}
		}
		if ev.Key == ui.KeyEscape && ev.Mods == 0 {
			return e.handleEscape(props)
		}
		if ev.Mods == ui.Cmd && ev.Key == ui.KeyA {
			sel := st.edState.Selection()
			n := st.edState.Buffer.Len()
			if n > 0 && !(sel.Start() == 0 && sel.End() == n) {
				return false
			}
			e.selectAllBlocks()
			return true
		}
		if ev.Mods == ui.Shift && (ev.Key == ui.KeyUp || ev.Key == ui.KeyDown || ev.Key == ui.KeyLeft || ev.Key == ui.KeyRight) {
			switch ev.Key {
			case ui.KeyUp:
				if st.edState.CursorPos().Line == 0 {
					if e.startMultiBlockSelectionFrom(blk.ID, -1) {
						return true
					}
				}
			case ui.KeyDown:
				lastLine := max(0, st.edState.Buffer.LineCount()-1)
				if st.edState.CursorPos().Line >= lastLine {
					if e.startMultiBlockSelectionFrom(blk.ID, +1) {
						return true
					}
				}
			case ui.KeyLeft:
				if st.edState.Selection().Head <= 0 {
					if e.startMultiBlockSelectionFrom(blk.ID, -1) {
						return true
					}
				}
			case ui.KeyRight:
				if st.edState.Selection().Head >= st.edState.Buffer.Len() {
					if e.startMultiBlockSelectionFrom(blk.ID, +1) {
						return true
					}
				}
			}
		}
		if !props.ReadOnly && ev.Mods == ui.Cmd && ev.Key == ui.KeyD {
			return e.duplicateBlockByID(blk.ID, false, props)
		}
		if !props.ReadOnly && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyUp {
			return e.moveBlockByShortcut(blk.ID, -1, false, props)
		}
		if !props.ReadOnly && ev.Mods == (ui.Cmd|ui.Shift) && ev.Key == ui.KeyDown {
			return e.moveBlockByShortcut(blk.ID, +1, false, props)
		}
		if ev.Mods == ui.Cmd && ev.Key == ui.KeyEnter {
			if props.OnSubmitShortcut != nil {
				props.OnSubmitShortcut()
				return true
			}
			if !props.ReadOnly {
				e.flushPendingEditsToHistory(false)
				e.history.BreakCoalescing()
				var newP *BlockNode
				e.mutateStructural(props, func() bool {
					newP = NewParagraphBlock("")
					e.doc.InsertBlockAfter(blk.ID, newP)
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
		}
		if props.ReadOnly {
			return false
		}
		if ev.Mods == 0 && ev.Key == ui.KeyBackspace && st.edState.Buffer.Len() == 0 {
			var nextID string
			e.mutateStructural(props, func() bool {
				var ok bool
				nextID, ok = e.doc.ConvertBlock(blk.ID, "paragraph")
				if ok {
					delete(e.codeStates, blk.ID)
				}
				return ok
			})
			if nextID != "" {
				if tLoc, found := e.doc.FindBlock(nextID); found {
					e.rebuildRichStateFromAST(tLoc.Block, 0)
					e.focusedBlockID = nextID
					e.requestFocusBlockID = nextID
					e.invalidate()
				}
			}
			return true
		}
		if ev.Mods == 0 && ev.Key == ui.KeyUp {
			sel := st.edState.Selection()
			if sel.Empty() && st.edState.CursorPos().Line == 0 {
				return e.navigateFromCodeBlock(blk, ui.KeyUp, props)
			}
		}
		if ev.Mods == 0 && ev.Key == ui.KeyDown {
			sel := st.edState.Selection()
			lastLine := max(0, st.edState.Buffer.LineCount()-1)
			if sel.Empty() && st.edState.CursorPos().Line >= lastLine {
				return e.navigateFromCodeBlock(blk, ui.KeyDown, props)
			}
		}
		if ev.Mods == 0 && ev.Key == ui.KeyLeft {
			sel := st.edState.Selection()
			if sel.Empty() && sel.Start() == 0 {
				return e.navigateFromCodeBlock(blk, ui.KeyLeft, props)
			}
		}
		if ev.Mods == 0 && ev.Key == ui.KeyRight {
			sel := st.edState.Selection()
			if sel.Empty() && sel.End() >= st.edState.Buffer.Len() {
				return e.navigateFromCodeBlock(blk, ui.KeyRight, props)
			}
		}
		return false
	}

	isSelected := e.selectedBlockID == blk.ID
	copied := c.Now().Before(st.copiedUntil)
	if copied {
		c.After(st.copiedUntil.Sub(c.Now()))
	}

	card := ui.Column(c).
		Key("code-card-" + blk.ID).
		Radius(design.SurfaceRadiusBlock()).
		Clip().
		Transition(design.WithMotion(c, design.TransitionColors()))

	// Reveal floating corner pill on hover, block selection, active language menu, or brief Copy confirmation —
	// NOT while typing inside the code editor, so lines 1-2 stay unobstructed on long lines.
	cardHovered := card.Hovered()
	showChrome := cardHovered || isSelected || e.codeLangMenuID == blk.ID || copied

	cardBg := theme.CodeBg()
	cardBorder := theme.CodeBorder()
	if isMermaidPreview {
		cardBg = ui.Color{}
		// Keep populated Mermaid preview borderless at rest (matching whiteboard & display math);
		// reveal subtle rim only on hover, selection, or open header controls.
		cardBorder = ui.Color{}
		if showChrome {
			cardBorder = design.ColorSurfaceRim()
		}
	}
	card.Background(cardBg).Border(1, cardBorder)

	card.Children(func() {
		cardW := card.Bounds().W
		if cardW <= 0 {
			if e.curPaperInnerW > 0 {
				cardW = e.curPaperInnerW
			} else {
				cardW = float32(max(460, props.PaperWidth-48))
			}
		}
		minCodeH := float32(22)
		if isMermaid {
			minCodeH = 44
		}
		renderCodeEditor := func() {
			e.syncCodeBlockFindHighlights(blk, st)
			ev := mygoeditor.View(c, st.edState).MinHeight(minCodeH)
			ev.ObserveInput(func(ie ui.InputEvent) {
				if isBufferMutatingInput(ie.Kind) {
					e.markCodeBlockDirty(blk.ID)
				}
				if ie.Kind == ui.InputPointerDown && ie.Button == 0 && ie.Clicks == 1 && ie.Mods == 0 {
					if u, _, ok := e.selectableUnitForID(blk.ID); ok {
						e.armCrossBlockMouseDrag(u.ID, blk.ID, ie)
					}
				}
			})
			if e.mouseSel.active && e.mouseSel.mode == mouseSelCrossBlock && e.mouseSel.pressBlockID == blk.ID {
				if btn, ok := ev.PressedButton(); ok && btn == 0 {
					e.mouseSel.pressAliveThisFrame = true
				}
			}
			if e.requestFocusBlockID == blk.ID {
				ev.Focus()
				e.requestFocusBlockID = ""
			}
			if ev.Focused() && (e.requestFocusBlockID == "" || e.requestFocusBlockID == blk.ID) && e.requestSelectFocusID == "" {
				if e.selectedBlockID != "" {
					e.selectedBlockID = ""
				}
				e.dismissedSelectedBlockID = ""
				e.lastSelectedFocusedID = ""
				if e.focusedBlockID != blk.ID {
					e.recordIfBlockBufferDirty(e.focusedBlockID)
				}
				e.focusedBlockID = blk.ID
				e.anyEditorFocused = true
			} else if ev.Focused() {
				e.anyEditorFocused = true
			}
			if curVer := st.edState.Buffer.Version(); curVer != st.lastBufVer {
				cur := st.edState.Buffer.String()
				st.lastBufVer = curVer
				if cur != st.lastCode {
					now := e.now()
					key := "code:" + blk.ID
					canCoalesce := e.history.CanCoalesce(key, now)
					prevA, prevZ := st.lastSelAnchor, st.lastSelCaret
					if canCoalesce {
						if w := e.ensureBlockWritable(blk.ID); w != nil {
							blk = w
						}
						st.lastCode = cur
						blk.SetCodeText(cur)
						e.history.TouchCoalesce(now)
					} else {
						before, w, overhead := e.cowForkBlock(blk.ID)
						if w != nil {
							blk = w
						}
						if before == nil {
							before = e.snapshotBeforeArbitraryMutation()
						}
						st.lastCode = cur
						blk.SetCodeText(cur)
						e.history.PushOwnedBytes(before, blk.ID, prevA, prevZ, key, now, overhead+estimateBlockShallowBytes(blk))
					}
					e.emitChangeWithFlags(props, false, false)
				}
			}
			delete(e.dirtyCodeIDs, blk.ID)
			sel := st.edState.Selection()
			st.lastSelAnchor, st.lastSelCaret = sel.Anchor, sel.Head
		}

		var mermaidZoomFn func()
		if isMermaid {
			renderer := e.activeRenderer(props)
			src := blk.CodeText()
			dark := theme.Dark()
			ui.Column(c).
				Key(fmt.Sprintf("mmd-stage-%s-%d", blk.ID, st.mermaidMode)).
				FillWidth().
				Children(func() {
					switch st.mermaidMode {
					case 0:
						ui.Row(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
							ui.Column(c).Grow(1).Shrink(1).Basis(0).Padding(12, 14).
								BorderWidth(0, 1, 0, 0).BorderColor(theme.CodeBorder()).
								Children(func() {
									renderCodeEditor()
								})
							ui.Column(c).Grow(1).Shrink(1).Basis(0).Padding(10, 12).
								AlignItems(ui.Center).Justify(ui.Center).
								Children(func() {
									const mermaidSplitDebounce = 150 * time.Millisecond
									curSrc := blk.CodeText()
									previewSrc := curSrc
									if !st.mermaidPreviewReady {
										st.mermaidPreviewSrc = curSrc
										st.mermaidPreviewReady = true
										st.mermaidPendingSrc = curSrc
									} else if curSrc != st.mermaidPreviewSrc {
										now := e.now()
										if curSrc != st.mermaidPendingSrc {
											st.mermaidPendingSrc = curSrc
											st.mermaidPendingSince = now
										}
										elapsed := now.Sub(st.mermaidPendingSince)
										if elapsed >= mermaidSplitDebounce {
											st.mermaidPreviewSrc = curSrc
										} else {
											c.After(mermaidSplitDebounce - elapsed)
										}
										previewSrc = st.mermaidPreviewSrc
									} else {
										st.mermaidPendingSrc = curSrc
									}
									renderer.RenderMermaid(c, previewSrc, max(180, cardW/2-24), dark)
								})
						})
					case 1:
						st.mermaidPreviewSrc = src
						st.mermaidPreviewReady = true
						st.mermaidPendingSrc = src
						prevBox := ui.Box(c).Key("mmd-prev-"+blk.ID).FillWidth().Padding(12, 12).Center()
						prevBox.Children(func() {
							// Consolidate Zoom into the single floating corner pill so hovering anywhere
							// on the preview diagram reveals every control cleanly with zero clipping.
							if emb, ok := renderer.(interface {
								RenderMermaidEmbedded(c *ui.Context, source string, maxWidth float32, dark, suppressZoomPill bool) func()
							}); ok && !props.ReadOnly {
								mermaidZoomFn = emb.RenderMermaidEmbedded(c, src, max(240, cardW-24), dark, true)
							} else {
								renderer.RenderMermaid(c, src, max(240, cardW-24), dark)
							}
							if !props.ReadOnly {
								// Intercept clicks on the diagram surface so 1× selects the block and
								// 2× switches straight into Split editing; corner pill sits above at ZIndex(10).
								shield := ui.Box(c).
									Key("mmd-click-" + blk.ID).
									Absolute().
									Top(0).Left(0).Right(0).Bottom(0).
									Cursor(ui.CursorPointer).
									Tooltip("Double-click to edit diagram")
								if mermaidZoomFn == nil {
									shield.HitTest(func(x, y float32, r ui.Rect) bool {
										return !(x >= r.X+r.W-52 && y <= r.Y+44)
									})
								}
								shield.HandleInput(func(ev ui.InputEvent) bool {
									if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
										if ev.Clicks >= 2 {
											st.mermaidMode = 0
											e.selectedBlockID = ""
											e.focusedBlockID = blk.ID
											e.requestFocusBlockID = blk.ID
											e.invalidate()
											return true
										}
										e.selectBlock(blk.ID)
										return true
									}
									return false
								})
							}
						})
					default:
						ui.Column(c).FillWidth().Padding(12, 14).Children(func() {
							renderCodeEditor()
						})
					}
				})
		} else {
			ui.Column(c).FillWidth().Padding(12, 14).Children(func() {
				renderCodeEditor()
			})
		}

		// Unified floating corner pill revealed progressively on hover / selection
		// (0pt layout jitter and balanced vertical padding at rest). When Zoom is consolidated
		// into the pill in Mermaid preview mode, keep it top-right like every other block pill.
		alignPillLeft := isMermaidPreview && mermaidZoomFn == nil
		renderBlockCornerPillAt(c, "code-hdr-"+blk.ID, showChrome, alignPillLeft, func(btnR float32) {
			if props.ReadOnly {
				ui.Box(c).Padding(0, 6).Center().Children(func() {
					ui.Text(c, codeLanguageName(lang)).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.TextCaption())
				})
			} else {
				var langRect ui.Rect
				btn := design.GhostButton("code-lang-" + blk.ID).
					Size(design.ButtonXs).
					Radius(btnR).
					Label(codeLanguageName(lang)).
					IconEnd("chevron-down").
					Tooltip("Change language").
					Selected(e.codeLangMenuID == blk.ID).
					KeepFocus().
					OnClick(func() {
						if !showChrome {
							return
						}
						if e.codeLangMenuID == blk.ID {
							e.codeLangMenuID = ""
						} else {
							e.blockMenuID = ""
							e.calloutMenuID = ""
							e.closeTableMenu()
							e.codeLangMenuID = blk.ID
							e.codeLangQuery = ""
							e.codeLangSelectedIdx = 0
							e.codeLangLastHovered = 0
							e.codeLangScrollToSel = false
							e.codeLangFocusSearch = true
							e.codeLangAnchorRect = langRect
						}
						e.invalidate()
					}).
					Render(c)
				langRect = btn.Bounds()
				if e.codeLangMenuID == blk.ID && (langRect.W > 0 || langRect.H > 0) {
					e.codeLangAnchorRect = langRect
				}
			}
			if isMermaid {
				design.SegmentedCompactOf(c, "mmd-mode-"+blk.ID, []string{"Split", "Preview", "Code"}, st.mermaidMode, func(idx int) {
					if !showChrome {
						return
					}
					st.mermaidMode = idx
					e.invalidate()
				})
				if mermaidZoomFn != nil {
					zoomAction := mermaidZoomFn
					design.GhostButton("mmd-zoom-" + blk.ID).
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("zoom-in").
						Tooltip("Zoom diagram").
						KeepFocus().
						OnClick(func() {
							if !showChrome {
								return
							}
							zoomAction()
						}).
						Render(c).
						Label("Expand diagram")
				}
			}
			if !isMermaidPreview {
				wrapOn := blk.AttrBool("wrap", true)
				linesOn := blk.AttrBool("lineNumbers", false)
				design.GhostButton("code-wrap-" + blk.ID).
					Size(design.ButtonXs).
					Radius(btnR).
					Icon("text-wrap").
					Tooltip("Toggle word wrap").
					Selected(wrapOn).
					KeepFocus().
					OnClick(func() {
						if !showChrome {
							return
						}
						if w := e.ensureBlockWritable(blk.ID); w != nil {
							w.SetAttr("wrap", !wrapOn)
						} else {
							blk.SetAttr("wrap", !wrapOn)
						}
						if !props.ReadOnly {
							e.emitChangeWithFlags(props, false, false)
						}
						e.invalidate()
					}).
					Render(c).
					Label("Toggle word wrap")
				design.GhostButton("code-lines-" + blk.ID).
					Size(design.ButtonXs).
					Radius(btnR).
					Icon("hash").
					Tooltip("Toggle line numbers").
					Selected(linesOn).
					KeepFocus().
					OnClick(func() {
						if !showChrome {
							return
						}
						if w := e.ensureBlockWritable(blk.ID); w != nil {
							w.SetAttr("lineNumbers", !linesOn)
						} else {
							blk.SetAttr("lineNumbers", !linesOn)
						}
						if !props.ReadOnly {
							e.emitChangeWithFlags(props, false, false)
						}
						e.invalidate()
					}).
					Render(c).
					Label("Toggle line numbers")
			}
			if strings.TrimSpace(blk.CodeText()) != "" || copied {
				copyLabel := "Copy"
				copyIcon := "copy"
				if copied {
					copyLabel = "Copied"
					copyIcon = "check"
				}
				design.GhostButton("code-copy-" + blk.ID).
					Size(design.ButtonXs).
					Radius(btnR).
					Width(68).
					Icon(copyIcon).
					Label(copyLabel).
					Tooltip("Copy code").
					KeepFocus().
					OnClick(func() {
						if !showChrome {
							return
						}
						c.WriteClipboard(blk.CodeText())
						st.copiedUntil = c.Now().Add(1500 * time.Millisecond)
					}).
					Render(c)
			}
		})
	})
}

func runeRangeToUTF8ByteRange(s string, startRune, endRune int) (int, int, bool) {
	if startRune < 0 || endRune <= startRune {
		return 0, 0, false
	}
	startByte := -1
	endByte := -1
	rIdx := 0
	for bIdx := range s {
		if rIdx == startRune {
			startByte = bIdx
		}
		if rIdx == endRune {
			endByte = bIdx
			break
		}
		rIdx++
	}
	if startByte < 0 && rIdx == startRune {
		startByte = len(s)
	}
	if endByte < 0 && rIdx == endRune {
		endByte = len(s)
	}
	if startByte < 0 {
		return 0, 0, false
	}
	if endByte < 0 {
		endByte = len(s)
	}
	if endByte <= startByte {
		return 0, 0, false
	}
	return startByte, endByte, true
}

func (e *BlockEditor) syncCodeBlockFindHighlights(blk *BlockNode, st *codeBlockState) {
	if blk == nil || st == nil || st.edState == nil || st.edState.Buffer == nil {
		return
	}
	matches := e.matchesForBlock(blk.ID)
	if len(matches) == 0 {
		if st.findHLHadMatch || len(st.edState.TextBackgrounds) > 0 {
			st.edState.TextBackgrounds = nil
			st.lastFindScrolledMatch = -1
			st.findHLHadMatch = false
		}
		return
	}
	bufVer := st.edState.Buffer.Version()
	dark := theme.Dark()
	activeMatch := -1
	if e.find.Current >= matches[0].GlobalIndex && e.find.Current <= matches[len(matches)-1].GlobalIndex {
		activeMatch = e.find.Current
	}
	if st.findHLHadMatch &&
		st.findHLBufVer == bufVer &&
		st.findHLGen == e.findVersion &&
		st.findHLActive == activeMatch &&
		st.findHLDark == dark {
		return
	}
	normalBg, okN := theme.BgColor("light-yellow")
	if !okN {
		normalBg = theme.Selection()
	}
	activeBg, okA := theme.BgColor("orange")
	if !okA {
		activeBg = theme.Selection()
	}
	cur := st.edState.Buffer.String()
	bgs := make([]mygoeditor.TextBackground, 0, len(matches))
	activeFound := false
	activeStartByte := 0

	// Single forward pass over UTF-8 bytes for sorted matches: O(L + M) instead of O(M * L).
	cursorByte := 0
	cursorRune := 0
	advanceToRune := func(target int) (int, bool) {
		if target < cursorRune {
			return 0, false
		}
		for cursorRune < target && cursorByte < len(cur) {
			if cur[cursorByte] < utf8.RuneSelf {
				cursorByte++
			} else {
				_, sz := utf8.DecodeRuneInString(cur[cursorByte:])
				cursorByte += sz
			}
			cursorRune++
		}
		return cursorByte, true
	}
	for _, m := range matches {
		if m.StartRune < 0 || m.EndRune <= m.StartRune {
			continue
		}
		var sb, eb int
		var ok bool
		if m.StartRune >= cursorRune {
			if sb, ok = advanceToRune(m.StartRune); ok {
				eb, ok = advanceToRune(m.EndRune)
				ok = ok && eb > sb
			}
		} else {
			sb, eb, ok = runeRangeToUTF8ByteRange(cur, m.StartRune, m.EndRune)
		}
		if !ok {
			continue
		}
		col := normalBg
		if m.GlobalIndex == e.find.Current {
			col = activeBg
			activeFound = true
			activeStartByte = sb
		}
		bgs = append(bgs, mygoeditor.TextBackground{
			Start: sb,
			End:   eb,
			Color: col,
		})
	}
	st.edState.TextBackgrounds = bgs
	st.findHLBufVer = bufVer
	st.findHLGen = e.findVersion
	st.findHLActive = activeMatch
	st.findHLDark = dark
	st.findHLHadMatch = true
	if e.find.open && activeFound {
		if st.lastFindScrolledMatch != e.find.Current || st.lastFindScrolledVersion != e.findVersion {
			st.edState.ScrollTo(st.edState.Buffer.Pos(activeStartByte).Line)
			st.lastFindScrolledMatch = e.find.Current
			st.lastFindScrolledVersion = e.findVersion
		}
	} else {
		st.lastFindScrolledMatch = -1
	}
}

func (e *BlockEditor) renderCodeLangPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.codeLangMenuID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.codeLangMenuID)
	if !ok || loc.Block.Type != "codeBlock" {
		e.codeLangMenuID = ""
		return
	}
	blk := loc.Block
	curLang := tiptap.NormalizeCodeLanguage(blk.AttrString("language"))
	anchor := e.codeLangAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 80, Y: 140, W: 90, H: 24}
	}

	filterCodeLangs := func(query string) []codeLanguageOption {
		return filterSupportedCodeLanguages(query)
	}
	filtered := filterCodeLangs(e.codeLangQuery)

	if len(filtered) > 0 {
		e.codeLangSelectedIdx = clampInt(e.codeLangSelectedIdx, 0, len(filtered)-1)
	} else {
		e.codeLangSelectedIdx = 0
	}

	applyCodeLang := func(chosen codeLanguageOption) {
		e.codeLangMenuID = ""
		e.codeLangQuery = ""
		e.codeLangSelectedIdx = 0
		e.codeLangLastHovered = 0
		e.codeLangScrollToSel = false
		if chosen.Value != curLang {
			e.mutateStructural(props, func() bool {
				blk.SetAttr("language", chosen.Value)
				return true
			})
		}
		e.rememberCodeLanguage(chosen.Value)
		e.focusBlockWithCaret(blk, false)
	}

	ui.Overlay(c, func() {
		align := design.AlignEnd
		if curLang == "mermaid" {
			if st := e.codeStates[blk.ID]; st != nil && st.mermaidMode == 1 {
				align = design.AlignStart
			}
		}
		left, top, fitH, _ := e.placePopover(c, anchor, align, 224, 300, 320)
		pop := design.NewPopover("code-lang-popover").
			Menu().
			Width(224).
			OnClickOutside(func() {
				e.codeLangMenuID = ""
				e.codeLangQuery = ""
				e.codeLangSelectedIdx = 0
				e.codeLangLastHovered = 0
				e.codeLangScrollToSel = false
			}).
			Render(c, func(c *ui.Context) {
				ui.Box(c).Padding(4, 6, 6, 6).Children(func() {
					var langIn ui.Element
					langField := design.NewField("code-lang-search").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("code-lang-search-input"), &e.codeLangQuery).
								Grow(1).FillHeight().MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.GeoOf().Text).
								TextColor(design.ColorForeground()).
								Placeholder("Search languages…").PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
								FocusRing(false).
								Label("Search languages…")
							langIn = in
							if e.codeLangFocusSearch {
								in.Focus()
								e.codeLangFocusSearch = false
							}
							if e.codeLangQuery != "" {
								design.FieldClearButton(c, "code-lang-search-clear", "Clear", func() {
									e.codeLangQuery = ""
									filtered = filterCodeLangs("")
									e.codeLangSelectedIdx = 0
									e.codeLangLastHovered = 0
									e.codeLangScrollToSel = true
									in.Focus()
								})
							}
							if in.Changed() {
								filtered = filterCodeLangs(e.codeLangQuery)
								e.codeLangSelectedIdx = 0
								e.codeLangLastHovered = 0
								e.codeLangScrollToSel = true
							}
							if in.Shortcut(0, ui.KeyEscape) {
								e.codeLangMenuID = ""
								e.codeLangQuery = ""
								e.codeLangSelectedIdx = 0
								e.codeLangLastHovered = 0
								e.codeLangScrollToSel = false
								e.focusBlockWithCaret(blk, false)
							}
							if len(filtered) > 0 && in.Shortcut(0, ui.KeyDown) {
								e.codeLangSelectedIdx = (e.codeLangSelectedIdx + 1) % len(filtered)
								e.codeLangScrollToSel = true
								e.invalidate()
							}
							if len(filtered) > 0 && in.Shortcut(0, ui.KeyUp) {
								e.codeLangSelectedIdx = (e.codeLangSelectedIdx - 1 + len(filtered)) % len(filtered)
								e.codeLangScrollToSel = true
								e.invalidate()
							}
							if in.Shortcut(0, ui.KeyEnter) || in.Submitted() {
								filtered = filterCodeLangs(e.codeLangQuery)
								if len(filtered) > 0 {
									idx := clampInt(e.codeLangSelectedIdx, 0, len(filtered)-1)
									applyCodeLang(filtered[idx])
								}
							}
						})
					design.AttachFieldFocus(langField, langIn)
				})

				sc := ui.Scroll(c).MaxHeight(max(design.MenuRowHMin, fitH-52))
				design.ApplyScrollbar(sc, design.GeoOf().MenuR)
				sc.Children(func() {
					ui.Column(c).Children(func() {
						if len(filtered) == 0 {
							ui.Row(c).Height(design.MenuRowH).Padding(0, 12).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "No matching languages").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
							})
							return
						}
						activeIdx := clampInt(e.codeLangSelectedIdx, 0, len(filtered)-1)
						hoveredRow := 0
						for idx, opt := range filtered {
							chosen := opt
							el := design.NewMenuItem("lang-" + chosen.Value).
								Label(chosen.Label).
								Checked(chosen.Value == curLang).
								Selected(idx == activeIdx).
								KeepFocus().
								OnClick(func() {
									applyCodeLang(chosen)
								}).
								Render(c)
							if idx == activeIdx && e.codeLangScrollToSel {
								el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								e.codeLangScrollToSel = false
							}
							if el.Hovered() {
								hoveredRow = idx + 1
							}
						}
						if hoveredRow != e.codeLangLastHovered {
							e.codeLangLastHovered = hoveredRow
							if hoveredRow > 0 {
								e.codeLangSelectedIdx = hoveredRow - 1
								e.codeLangScrollToSel = false
								e.invalidate()
							}
						}
					})
				})
			})
		pop.Absolute().Left(left).Top(top)
		e.trackOverlay(pop)
	})
}

// --- Horizontal Rule (design.Separator) ---

func (e *BlockEditor) renderHorizontalRule(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	hr := ui.Box(c).Key("hr-" + blk.ID).PaddingY(10)
	if !props.ReadOnly {
		hr.Cursor(ui.CursorPointer)
	}
	hr.Children(func() {
		design.Separator(c)
	})
}

// --- Shared Block State Card, Corner Action Pill & Lightbox Helpers ---

type blockStateCardOpts struct {
	key        string
	radius     float32
	bg         ui.Color
	border     ui.Color
	dashed     bool
	height     float32
	minWidth   float32
	padV       float32
	padH       float32
	gap        float32
	justify    ui.Align
	fillWidth  bool
	hoverTint  bool
	pointerCur bool
}

func renderBlockStateCard(c *ui.Context, o blockStateCardOpts) ui.Element {
	if o.radius <= 0 {
		o.radius = design.SurfaceRadiusBlock()
	}
	if o.bg == (ui.Color{}) {
		o.bg = design.ColorSurfaceSubtle()
	}
	if o.border == (ui.Color{}) {
		if o.dashed {
			o.border = design.ColorBorder()
		} else {
			o.border = design.ColorSurfaceRim()
		}
	}
	if o.justify == 0 {
		o.justify = ui.Center
	}
	el := ui.Row(c).
		Key(o.key).
		Background(o.bg).
		Border(1, o.border).
		Radius(o.radius).
		Justify(o.justify).
		AlignItems(ui.Center).
		Gap(o.gap).
		Padding(o.padV, o.padH).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if o.dashed {
		el.BorderStyle(ui.BorderDashed)
	}
	if o.fillWidth {
		el.FillWidth()
	}
	if o.height > 0 {
		el.Height(o.height)
	}
	if o.minWidth > 0 {
		el.MinWidth(o.minWidth)
	}
	if o.pointerCur {
		el.Cursor(ui.CursorPointer)
	}
	if o.hoverTint && el.Hovered() {
		el.Background(design.ColorWashHover())
	}
	return el
}

func renderBlockCornerPill(c *ui.Context, key string, visible bool, renderBtns func(btnR float32)) {
	renderBlockCornerPillAt(c, key, visible, false, renderBtns)
}

func renderBlockCornerPillAt(c *ui.Context, key string, visible, alignLeft bool, renderBtns func(btnR float32)) {
	pillR := design.SurfaceRadiusPopover()
	btnR := design.InnerRadius(pillR, 3)
	op := float32(0)
	if visible {
		op = 1
	}
	bar := ui.Row(c).
		Key(key).
		Absolute().
		Top(8)
	if alignLeft {
		bar.Left(8)
	} else {
		bar.Right(8)
	}
	bar.ZIndex(10).
		Padding(3).
		Gap(2).
		AlignItems(ui.Center).
		IgnoreInput(!visible).
		AccessHidden(!visible)
	curOp := op
	if !c.Preferences().ReduceMotion && !c.Instant() {
		curOp = bar.AnimateTo("pill-op", op, design.AnimMicro)
	}
	bar.Opacity(curOp)
	if curOp <= 0.01 && !visible {
		return
	}
	design.ApplyLiquidGlass(c, bar, design.GlassPopover, pillR)
	bar.Children(func() {
		design.InRaised(func() {
			renderBtns(btnR)
		})
	})
}

type blockLightboxOpts struct {
	prefix       string
	title        string
	leadingIcon  string
	closeLabel   string
	width        float32
	maxWidth     float32
	onClose      func()
	extraActions func(c *ui.Context)
	body         func(c *ui.Context, winW, winH float32)
}

func (e *BlockEditor) renderBlockLightbox(c *ui.Context, o blockLightboxOpts) {
	ui.Overlay(c, func() {
		winW, winH := c.Size()
		if winW <= 0 {
			winW = 1040
		}
		if winH <= 0 {
			winH = 740
		}
		closeLabel := o.closeLabel
		if closeLabel == "" {
			closeLabel = "Close"
		}
		stage := design.Scrim(c, o.prefix+"-lightbox-stage", o.onClose, func(c *ui.Context) {
			if c.Shortcut(0, ui.KeyEscape) && !c.FocusTakesText() {
				o.onClose()
				return
			}
			card := ui.Column(c).Key(o.prefix + "-lightbox-card").Clip()
			if o.width > 0 {
				card.Width(o.width)
			}
			if o.maxWidth > 0 {
				card.MaxWidth(o.maxWidth)
			}
			design.ApplyLiquidGlass(c, card, design.GlassSheet, design.SurfaceRadiusSheet)
			card.OnClick(func() {})
			card.Children(func() {
				design.InRaised(func() {
					ui.Row(c).
						Key(o.prefix+"-lightbox-header").
						FillWidth().
						Height(44).
						Padding(0, 14).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Gap(8).
						BorderWidth(0, 0, 1, 0).
						BorderColor(design.ColorSurfaceRim()).
						Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).MinWidth(0).Children(func() {
								if o.leadingIcon != "" {
									design.Icon(c, o.leadingIcon, 15, design.ColorMutedForeground())
								}
								ui.Text(c, o.title).
									SingleLine().
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(design.TextSM).
									FontWeight(600).
									TextColor(design.ColorForeground())
							})
							ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
								if o.extraActions != nil {
									o.extraActions(c)
								}
								design.GhostButton(o.prefix + "-lightbox-close").
									Size(design.ButtonXs).
									Icon("x").
									Tooltip("Close (Esc)").
									OnClick(o.onClose).
									Render(c).
									Label(closeLabel)
							})
						})
					if o.body != nil {
						o.body(c, winW, winH)
					}
				})
			})
			e.trackOverlay(card)
		})
		if stage.OverlayShortcut(0, ui.KeyEscape) {
			o.onClose()
		}
		e.trackOverlay(stage)
	})
}

// --- Block Math & Streamlined Mote Equation Bar (Single Live Preview on Canvas) ---

func (e *BlockEditor) renderBlockMath(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	latex := blk.AttrString("latex")
	renderer := e.activeRenderer(props)
	empty := strings.TrimSpace(latex) == ""
	dark := theme.Dark()
	active := !props.ReadOnly && e.mathEditBlockID == blk.ID
	isSelected := e.selectedBlockID == blk.ID
	rad := design.SurfaceRadiusBlock()

	box := ui.ButtonBase(c.Key("bmath-" + blk.ID)).
		WidthPercent(100).
		Radius(rad).
		FocusRing(false).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if !props.ReadOnly {
		box.Cursor(ui.CursorPointer)
	}
	hovered := !props.ReadOnly && box.Hovered()

	if empty {
		box.Padding(10, 14).
			Justify(ui.Start).
			AlignItems(ui.Center).
			Gap(10).
			Border(1, design.ColorBorder()).
			BorderStyle(ui.BorderDashed).
			Label("Add an equation")
		if hovered || active {
			box.Background(design.ColorWashHover())
		} else {
			box.Background(design.ColorSurfaceSubtle())
		}
	} else {
		// Populated blockMath stays borderless & transparent at rest (blending into document paper);
		// reserve constant 1pt border for 0pt jitter and reveal subtle rim + hover wash on hover/active/select.
		box.Justify(ui.Center).
			AlignItems(ui.Center).
			Padding(8, 12).
			Label("Equation")
		if !props.ReadOnly {
			box.Tooltip("Click to edit equation")
		}
		if hovered || active {
			box.Background(design.ColorWashHover()).Border(1, design.ColorSurfaceRim())
		} else if isSelected {
			box.Border(1, design.ColorSurfaceRim())
		} else {
			box.Border(1, ui.Color{})
		}
	}

	maxW := box.Bounds().W
	if maxW <= 0 {
		if e.curPaperInnerW > 0 {
			maxW = max(float32(160), e.curPaperInnerW-24)
		} else {
			maxW = float32(max(360, props.PaperWidth-64))
		}
	}
	box.Children(func() {
		if empty {
			muted := design.ColorMutedForeground()
			ui.Text(c, "TeX").
				SingleLine().
				Font("Times New Roman, Georgia, STIXGeneral, serif").
				FontSize(design.TextCompact).
				TextColor(muted)
			ui.Text(c, "Add an equation").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextCompact).
				TextColor(muted)
		} else {
			mathErr := validateBlockMathLatex(latex, renderer)
			if mathErr != "" {
				ui.Column(c).AlignItems(ui.Center).Gap(4).Children(func() {
					renderer.RenderBlockMath(c, latex, maxW, dark)
					ui.Text(c, mathErr).
						Font(theme.UIFamily()).
						FontSize(11).
						TextColor(design.ColorDestructive())
				})
			} else {
				renderer.RenderBlockMath(c, latex, maxW, dark)
			}
		}
	})

	boxRect := box.Bounds()
	if box.Clicked() && !props.ReadOnly {
		e.beginBlockMathEdit(blk, boxRect)
	}
	if e.mathEditBlockID == blk.ID && (boxRect.W > 0 || boxRect.H > 0) {
		e.mathEditAnchorRect = boxRect
	}
}

func renderEquationDoneButton(c *ui.Context, id string, onClick func()) ui.Element {
	fg := design.ColorBrandAccentForeground()
	btn := design.AccentButton(id).
		Height(28).
		Radius(6).
		PaddingX(10).
		Tooltip("Done (Enter)").
		OnClick(onClick).
		Child(func(c *ui.Context) {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Text(c, "Done").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13).
					FontWeight(500).
					TextColor(fg)
				ui.Text(c, "↵").
					SingleLine().
					Font(theme.MonoFamily()).
					FontSize(12).
					TextColor(design.Alpha(fg, 0.78))
			})
		}).
		Render(c)
	btn.Label("Done")
	return btn
}

func (e *BlockEditor) renderBlockMathPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.mathEditBlockID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.mathEditBlockID)
	if !ok || loc.Block.Type != "blockMath" {
		e.mathEditBlockID = ""
		return
	}
	blk := loc.Block

	anchor := e.mathEditAnchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.focusedAnchorBounds
	}
	if anchor.W == 0 && anchor.H == 0 {
		anchor = ui.Rect{X: 120, Y: 160, W: 360, H: 44}
	}

	const popW float32 = 420
	const mathFontSize float32 = 13
	const mathWrapW float32 = 312
	monoFam := theme.MonoFamily()
	lineCount := 1 + strings.Count(e.mathEditLatex, "\n")
	if strings.TrimSpace(e.mathEditLatex) != "" {
		if e.mathEditLayout == nil ||
			e.mathEditLayoutText != e.mathEditLatex ||
			e.mathEditLayoutFont != monoFam ||
			e.mathEditLayoutSize != mathFontSize {
			e.mathEditLayout = ui.ShapeText(e.mathEditLatex, ui.Font{Family: monoFam, Size: mathFontSize}, mathWrapW)
			e.mathEditLayoutText = e.mathEditLatex
			e.mathEditLayoutFont = monoFam
			e.mathEditLayoutSize = mathFontSize
		}
		if e.mathEditLayout != nil {
			if n := len(e.mathEditLayout.Lines()); n > lineCount {
				lineCount = n
			}
		}
	}
	visLines := min(max(lineCount, 1), 8)
	taH := float32(visLines)*19 + 4
	estH := max(66, taH+36)

	commitAndClose := func(nextLatex string, restoreFocus bool) {
		if nextLatex != blk.AttrString("latex") {
			e.mathEditLatex = nextLatex
			e.mutateBlockCoalesced(props, blk.ID, "math:"+blk.ID, false, false, func(w *BlockNode) bool {
				w.SetAttr("latex", nextLatex)
				return true
			})
		}
		e.history.BreakCoalescing()
		e.mathEditBlockID = ""
		e.mathEditOrigLatex = ""
		e.mathEditHadLiveMut = false
		e.mathEditFocusInput = false
		e.mathEditLayout = nil
		e.mathEditLayoutText = ""
		e.mathEditLayoutFont = ""
		e.mathEditLayoutSize = 0
		if restoreFocus {
			e.selectBlock(blk.ID)
		} else {
			e.invalidate()
		}
	}

	ui.Overlay(c, func() {
		left, top, _, _ := e.placePopover(c, anchor, design.AlignStart, popW, estH, 240)
		pop := design.NewPopover("block-math-popover").
			Width(popW).
			OnClickOutside(func() {
				shouldRestore := !e.anyEditorFocused && e.requestFocusBlockID == ""
				commitAndClose(e.mathEditLatex, shouldRestore)
			}).
			Render(c, func(c *ui.Context) {
				rowAlign := ui.Center
				if lineCount > 1 {
					rowAlign = ui.Start
				}
				ui.Column(c).Padding(10, 12, 7, 12).Gap(5).Children(func() {
					ui.Row(c).FillWidth().Gap(10).AlignItems(rowAlign).Children(func() {
						ui.Box(c).Grow(1).MinWidth(0).Children(func() {
							ta := ui.TextAreaBase(c.Key("bmath-input-"+blk.ID+":textarea"), &e.mathEditLatex).
								FillWidth().
								Height(taH).
								Font(theme.MonoFamily()).
								FontSize(13).
								FixedLineHeight(19).
								TextColor(design.ColorForeground()).
								Placeholder(`E = mc^2`).
								PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								Label("LaTeX equation").
								OnChange(func() {
									nextLatex := e.mathEditLatex
									if e.mutateBlockCoalesced(props, blk.ID, "math:"+blk.ID, false, false, func(w *BlockNode) bool {
										w.SetAttr("latex", nextLatex)
										return true
									}) {
										e.mathEditHadLiveMut = true
									}
								}).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										k.SetText("")
										e.cancelBlockMathEdit(props)
										return true
									}
									if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
										commitAndClose(k.Text(), true)
										return true
									}
									return false
								})
							design.ApplyScrollbar(ta, 0)
							if ta.Shortcut(0, ui.KeyEscape) {
								e.cancelBlockMathEdit(props)
							}
							if e.mathEditFocusInput {
								ta.Focus()
								e.mathEditFocusInput = false
							}
						})

						renderEquationDoneButton(c, "bmath-done", func() {
							commitAndClose(e.mathEditLatex, true)
						})
					})
					if mathErr := validateBlockMathLatex(e.mathEditLatex, e.activeRenderer(props)); mathErr != "" {
						ui.Text(c, mathErr).
							Font(theme.UIFamily()).
							FontSize(11).
							TextColor(design.ColorDestructive())
					}
					ui.Text(c, "⇧↵ newline · Esc cancel").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(10.5).
						TextColor(design.ColorMutedForeground())
				})
			})
		pop.Absolute().Left(left).Top(top)
		if pop.Shortcut(0, ui.KeyEscape) {
			e.cancelBlockMathEdit(props)
		}
		e.trackOverlay(pop)
	})
}

// --- Table Block (implemented in table.go) ---

// --- Image Block (Pure MyGo ui.Image + Lightbox + Calm Caption + Interactive Picker / Error State) ---

const imageLoadFailTimeout = 1500 * time.Millisecond

func (e *BlockEditor) imageBlockMaxWidth(props contracts.BlockEditorProps, containerW float32) float32 {
	limit := float32(0)
	if e.curPaperInnerW > 0 {
		limit = e.curPaperInnerW
	}
	if containerW > 0 && (limit <= 0 || containerW < limit) {
		limit = containerW
	}
	if limit > 0 {
		return max(float32(60), limit)
	}
	if props.PaperWidth > 0 {
		return float32(max(240, props.PaperWidth-48))
	}
	return 680
}

func (e *BlockEditor) renderImageBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	sha := strings.TrimSpace(blk.AttrString("sha256"))
	caption := blk.AttrString("caption")
	w := float32(blk.AttrInt("width", 0))
	h := float32(blk.AttrInt("height", 0))
	isSelected := e.selectedBlockID == blk.ID
	isMultiSel := e.selectedBlockIDs[blk.ID]
	blockMenuOpen := e.blockMenuID == blk.ID
	imgRad := design.SurfaceRadiusBlock()

	imgCol := ui.Column(c).Key("img-blk-col-"+blk.ID).Gap(4).AlignItems(ui.Center).Padding(4, 0, 2, 0)
	imgHovered := imgCol.Hovered() || imgCol.FocusWithin()
	parentListLen := 0
	if e.renderingParent != nil {
		parentListLen = len(e.renderingParent.Children)
	}
	cmtDec := e.computeBlockCommentDecoration(blk, e.renderingParent, parentListLen, imgHovered, props)
	paintImgOverlay := func(target ui.Element) {
		selTarget := float32(0)
		if isMultiSel {
			selTarget = 1
		}
		selAlpha := selTarget
		if !c.Preferences().ReduceMotion && !c.Instant() {
			selAlpha = target.AnimateTo("sel-alpha", selTarget, design.AnimMicro)
		}
		paintCombinedBlockOverlay(target, imgRad, selAlpha, isSelected, blockMenuOpen, cmtDec)
	}

	imgCol.Children(func() {
		var bmp *ui.Bitmap
		if sha != "" && e.deps.GetBlobBitmap != nil {
			bmp = e.deps.GetBlobBitmap(sha, 1600)
		}
		if bmp != nil {
			delete(e.imageLoadStarted, sha)
			bw, bh := bmp.Size()
			dispW := w
			dispH := h
			if dispW <= 0 && bw > 0 {
				dispW = float32(bw)
			}
			if dispH <= 0 && bh > 0 {
				dispH = float32(bh)
			}
			maxW := e.imageBlockMaxWidth(props, imgCol.Bounds().W)
			if dispW > maxW && dispW > 0 {
				ratio := maxW / dispW
				dispW *= ratio
				dispH *= ratio
			}
			if props.ReadOnly {
				imgWrap := ui.ButtonBase(c.Key("img-btn-"+blk.ID)).
					Radius(imgRad).
					Border(1, design.ColorSurfaceRim()).
					Clip().
					FocusRing(false).
					Cursor(ui.CursorPointer)
				paintImgOverlay(imgWrap)
				imgWrap.Children(func() {
					imgEl := ui.Image(c, bmp).Fit(ui.Contain)
					if dispW > 0 {
						imgEl.Width(dispW)
					}
					if dispH > 0 {
						imgEl.Height(dispH)
					}
					showImgPill := imgHovered
					renderBlockCornerPill(c, "img-hdr-"+blk.ID, showImgPill, func(btnR float32) {
						design.GhostButton("img-expand-" + blk.ID).
							Size(design.ButtonXs).
							Radius(btnR).
							Icon("maximize").
							Tooltip("Expand image").
							KeepFocus().
							OnClick(func() {
								if !showImgPill {
									return
								}
								e.lightboxImageSHA = sha
								e.lightboxImageCaption = caption
								e.invalidate()
							}).
							Render(c).
							Label("Expand image")
					})
				})
				if imgWrap.Clicked() {
					e.lightboxImageSHA = sha
					e.lightboxImageCaption = caption
				}
			} else {
				imgWrap := ui.Box(c).Key("img-btn-"+blk.ID).
					Radius(imgRad).
					Border(1, design.ColorSurfaceRim()).
					Clip().
					Cursor(ui.CursorPointer)
				paintImgOverlay(imgWrap)
				imgWrap.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
						if ev.Clicks >= 2 {
							e.lightboxImageSHA = sha
							e.lightboxImageCaption = caption
							e.invalidate()
							return true
						}
						e.selectBlock(blk.ID)
						return false
					}
					return false
				})
				imgWrap.Children(func() {
					imgEl := ui.Image(c, bmp).Fit(ui.Contain)
					if dispW > 0 {
						imgEl.Width(dispW)
					}
					if dispH > 0 {
						imgEl.Height(dispH)
					}
					showImgPill := imgHovered || isSelected
					effImgW := imgWrap.Bounds().W
					if effImgW <= 0 {
						effImgW = dispW
					}
					compactImgPill := effImgW > 0 && effImgW < 110
					renderBlockCornerPill(c, "img-hdr-"+blk.ID, showImgPill, func(btnR float32) {
						design.GhostButton("img-expand-" + blk.ID).
							Size(design.ButtonXs).
							Radius(btnR).
							Icon("maximize").
							Tooltip("Expand image (double-click)").
							KeepFocus().
							OnClick(func() {
								if !showImgPill {
									return
								}
								e.lightboxImageSHA = sha
								e.lightboxImageCaption = caption
								e.lightboxImageFailedNotified = ""
								e.invalidate()
							}).
							Render(c).
							Label("Expand image")
						if !compactImgPill {
							design.GhostButton("img-replace-pop-" + blk.ID).
								Size(design.ButtonXs).
								Radius(btnR).
								Icon("image").
								Tooltip("Replace image").
								KeepFocus().
								OnClick(func() {
									if !showImgPill {
										return
									}
									e.pickImageForBlock(blk.ID, props)
								}).
								Render(c).
								Label("Replace image")
							design.GhostButton("img-del-pop-" + blk.ID).
								Size(design.ButtonXs).
								Radius(btnR).
								Icon("trash-2").
								Tooltip("Delete image").
								KeepFocus().
								OnClick(func() {
									if !showImgPill {
										return
									}
									e.selectedBlockID = blk.ID
									e.deleteSelectedBlock(props)
								}).
								Render(c).
								Label("Delete image")
						}
					})
				})
			}

			// Calm caption: reserve compact fixed 20pt slot (0pt hover shift); give input full available width
			// so long captions never clip at 180pt. Esc reverts pre-edit caption (UX #7).
			if props.ReadOnly {
				if strings.TrimSpace(caption) != "" {
					ui.Text(c, caption).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						TextAlign(ui.Center).
						MaxWidth(maxW)
				} else if dispH > 0 {
					e.setTopBlockKnownHeight(blk.ID, dispH+8+visualBreathingPadV(blk.Type, 0, props.Compact))
				}
			} else {
				showCaption := strings.TrimSpace(caption) != "" || imgHovered || isSelected || e.focusedCaptionBlockID == blk.ID
				capSlot := ui.Box(c).Key("img-cap-slot-" + blk.ID).Height(20).Center()
				if maxW > 0 {
					capSlot.Width(maxW)
				} else {
					capSlot.FillWidth()
				}
				capSlot.Children(func() {
					if !showCaption {
						return
					}
					revertCaption := func() {
						if e.captionOrigBlockID == blk.ID {
							changed := blk.AttrString("caption") != e.captionOrigText
							if changed {
								if w := e.ensureBlockWritable(blk.ID); w != nil {
									w.SetAttr("caption", e.captionOrigText)
								} else {
									blk.SetAttr("caption", e.captionOrigText)
								}
							}
							cKey := "imgcap:" + blk.ID
							e.history.DropUndoWithCoalesceKey(cKey)
							e.history.BreakCoalescing()
							if changed {
								if e.find.open {
									e.recomputeFindMatches()
								}
								e.emitChange(props)
							}
						}
						e.captionOrigBlockID = ""
						e.captionOrigText = ""
						e.selectBlock(blk.ID)
					}
					capVal := caption
					capIn := ui.TextInputBase(c.Key("img-cap-"+blk.ID), &capVal).
						Label("Image caption").
						FillWidth().
						TextAlign(ui.Center).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						Placeholder("Write a caption…").
						PlaceholderColor(design.ColorPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						Padding(1, 6).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								revertCaption()
								return true
							}
							if (k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0) || (k.Key == ui.KeyUp && k.Mods == 0) {
								e.captionOrigBlockID = ""
								e.captionOrigText = ""
								e.selectBlock(blk.ID)
								return true
							}
							if k.Key == ui.KeyDown && k.Mods == 0 {
								e.captionOrigBlockID = ""
								e.captionOrigText = ""
								return e.navigateFromSelectedBlock(blk, ui.KeyDown, props)
							}
							return false
						})
					if capIn.Focused() && e.requestSelectFocusID == "" {
						if e.captionOrigBlockID != blk.ID {
							e.history.BreakCoalescing()
							e.captionOrigBlockID = blk.ID
							e.captionOrigText = caption
						}
						if e.selectedBlockID != "" {
							e.selectedBlockID = ""
						}
						e.dismissedSelectedBlockID = ""
						e.lastSelectedFocusedID = ""
						e.focusedCaptionBlockID = blk.ID
						e.anyEditorFocused = true
					}
					if capIn.Shortcut(0, ui.KeyEscape) {
						revertCaption()
					}
					if capIn.Changed() {
						nextCap := capVal
						e.mutateBlockCoalesced(props, blk.ID, "imgcap:"+blk.ID, true, true, func(w *BlockNode) bool {
							w.SetAttr("caption", nextCap)
							return true
						})
					}
				})
				if dispH > 0 {
					e.setTopBlockKnownHeight(blk.ID, dispH+32+visualBreathingPadV(blk.Type, 0, props.Compact))
				}
			}
			return
		}

		// Empty image placeholder (/image without clipboard image): clickable whole card on 1× click, never a dead end!
		if sha == "" {
			e.setTopBlockKnownHeight(blk.ID, 112+6+visualBreathingPadV(blk.Type, 0, props.Compact))
			card := renderBlockStateCard(c, blockStateCardOpts{
				key:        "img-empty-" + blk.ID,
				radius:     imgRad,
				dashed:     true,
				fillWidth:  true,
				height:     112,
				padH:       16,
				gap:        10,
				hoverTint:  !props.ReadOnly,
				pointerCur: !props.ReadOnly,
			})
			paintImgOverlay(card)
			if !props.ReadOnly {
				card.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
						e.selectBlock(blk.ID)
						if e.onPickImageFile != nil {
							e.pickImageForBlock(blk.ID, props)
							return true
						}
						return false
					}
					return false
				})
			}
			card.Children(func() {
				if props.ReadOnly {
					design.Icon(c, "image", 18, design.ColorMutedForeground())
					ui.Text(c, "Empty image").Font(theme.UIFamily()).FontSize(design.TextCompact).TextColor(design.ColorMutedForeground())
					return
				}
				design.OutlineButton("img-pick-" + blk.ID).
					Size(design.ButtonSm).
					Icon("upload").
					Label("Choose image…").
					KeepFocus().
					OnClick(func() {
						e.pickImageForBlock(blk.ID, props)
					}).
					Render(c)
				ui.Text(c, "or paste / drop here").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
			})
			return
		}

		// Non-empty sha with bmp == nil: distinguish brief async decode from load failure / missing blob.
		loadFailed := e.deps.GetBlobBitmap == nil
		if !loadFailed && e.onCheckBlobFailed != nil && e.onCheckBlobFailed(sha) {
			loadFailed = true
		}
		if !loadFailed {
			if e.imageLoadStarted == nil {
				e.imageLoadStarted = make(map[string]time.Time)
			}
			started, seen := e.imageLoadStarted[sha]
			if !seen {
				started = e.now()
				e.imageLoadStarted[sha] = started
			}
			elapsed := e.now().Sub(started)
			if elapsed >= imageLoadFailTimeout {
				loadFailed = true
			} else {
				c.After(imageLoadFailTimeout - elapsed)
			}
		}

		if loadFailed {
			e.setTopBlockKnownHeight(blk.ID, 96+6+visualBreathingPadV(blk.Type, 0, props.Compact))
			errCard := renderBlockStateCard(c, blockStateCardOpts{
				key:       "img-err-" + blk.ID,
				radius:    imgRad,
				border:    design.Alpha(design.ColorDestructive(), 0.35),
				fillWidth: true,
				height:    96,
				padV:      12,
				padH:      16,
				gap:       12,
				justify:   ui.SpaceBetween,
			})
			paintImgOverlay(errCard)
			errCard.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Grow(1).MinWidth(0).Children(func() {
					design.Icon(c, "image-off", 18, design.ColorDestructive())
					ui.Column(c).Gap(2).MinWidth(0).Children(func() {
						ui.Text(c, "Image unavailable").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextCompact).
							FontWeight(600).
							TextColor(design.ColorForeground())
						ui.Text(c, "The image file is missing or could not be loaded.").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXXS).
							TextColor(design.ColorMutedForeground())
					})
				})
				if !props.ReadOnly {
					design.InRaised(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
							design.OutlineButton("img-replace-" + blk.ID).
								Size(design.ButtonXs).
								Label("Replace").
								KeepFocus().
								OnClick(func() {
									e.pickImageForBlock(blk.ID, props)
								}).
								Render(c)
							design.GhostButton("img-remove-" + blk.ID).
								Size(design.ButtonXs).
								Icon("trash-2").
								Label("Delete").
								KeepFocus().
								OnClick(func() {
									e.selectedBlockID = blk.ID
									e.deleteSelectedBlock(props)
								}).
								Render(c)
						})
					})
				}
			})
			return
		}

		loadingEl := renderBlockStateCard(c, blockStateCardOpts{
			key:       "img-loading-" + blk.ID,
			radius:    imgRad,
			border:    design.ColorSurfaceRim(),
			fillWidth: !(w > 0 && h > 0),
			gap:       8,
		})
		paintImgOverlay(loadingEl)
		showLoadingLabel := true
		maxW := e.imageBlockMaxWidth(props, imgCol.Bounds().W)
		phOuterH := float32(120)
		if w > 0 && h > 0 {
			dispW, dispH := w, h
			if dispW > maxW {
				ratio := maxW / dispW
				dispW *= ratio
				dispH *= ratio
			}
			// Match loaded imgWrap's 1pt border around imgEl(dispW, dispH) under border-box sizing.
			phOuterH = dispH + 2
			loadingEl.Width(dispW + 2).Height(phOuterH)
			showLoadingLabel = dispW >= 160 && dispH >= 48
		} else {
			loadingEl.Height(phOuterH).PaddingX(16)
		}
		loadingEl.Children(func() {
			if !showLoadingLabel {
				return
			}
			design.Icon(c, "image", 18, design.ColorMutedForeground())
			ui.Text(c, "Loading image…").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
		})
		if props.ReadOnly {
			if strings.TrimSpace(caption) != "" {
				ui.Text(c, caption).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground()).
					TextAlign(ui.Center).
					MaxWidth(maxW)
			} else {
				e.setTopBlockKnownHeight(blk.ID, phOuterH+6+visualBreathingPadV(blk.Type, 0, props.Compact))
			}
		} else {
			capSlot := ui.Box(c).Key("img-cap-slot-" + blk.ID).Height(20)
			if maxW > 0 {
				capSlot.Width(maxW)
			} else {
				capSlot.FillWidth()
			}
			e.setTopBlockKnownHeight(blk.ID, phOuterH+30+visualBreathingPadV(blk.Type, 0, props.Compact))
		}
	})
}

func (e *BlockEditor) renderImageLightboxOverlay(c *ui.Context) {
	if e.lightboxImageSHA == "" || e.deps.GetBlobBitmap == nil {
		return
	}
	sha := e.lightboxImageSHA
	bmp := e.deps.GetBlobBitmap(sha, 2400)
	if bmp == nil {
		bmp = e.deps.GetBlobBitmap(sha, 1600)
	}
	blobFailed := bmp == nil && e.onCheckBlobFailed != nil && e.onCheckBlobFailed(sha)
	if blobFailed && e.lightboxImageFailedNotified != sha {
		e.lightboxImageFailedNotified = sha
		e.notifyToast("error", "Failed to load image", "The image file could not be loaded.")
	}
	title := strings.TrimSpace(e.lightboxImageCaption)
	if title == "" {
		title = "Image preview"
	}
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 960
	}
	e.renderBlockLightbox(c, blockLightboxOpts{
		prefix:      "img",
		title:       title,
		leadingIcon: "image",
		closeLabel:  "Close",
		maxWidth:    max(320, winW-80),
		onClose: func() {
			e.lightboxImageSHA = ""
			e.lightboxImageCaption = ""
			e.lightboxImageFailedNotified = ""
			if e.selectedBlockID != "" {
				e.requestSelectFocusID = e.selectedBlockID
			}
			e.invalidate()
		},
		body: func(c *ui.Context, ww, wh float32) {
			ui.Box(c).Padding(12).Center().Children(func() {
				if bmp != nil {
					ui.Image(c, bmp).Fit(ui.Contain).MaxWidth(max(280, ww-120)).MaxHeight(max(220, wh-168))
				} else if blobFailed {
					ui.Column(c).Key("img-lightbox-error").
						Width(min(float32(420), max(260, ww-160))).
						Height(200).
						Center().
						Gap(10).
						Children(func() {
							design.Icon(c, "image-off", 22, design.ColorMutedForeground())
							ui.Text(c, "Failed to load image").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground())
							design.OutlineButton("img-lightbox-retry").
								Size(design.ButtonSm).
								Icon("rotate-cw").
								Label("Retry").
								OnClick(func() {
									delete(e.imageLoadStarted, sha)
									e.lightboxImageFailedNotified = ""
									if e.deps.GetBlobBitmap != nil {
										_ = e.deps.GetBlobBitmap(sha, 2400)
									}
									e.invalidate()
								}).
								Render(c)
						})
				} else {
					ui.Row(c).Key("img-lightbox-loading").
						Width(min(float32(420), max(260, ww-160))).
						Height(200).
						Center().
						Gap(8).
						Children(func() {
							design.Icon(c, "image", 18, design.ColorMutedForeground())
							ui.Text(c, "Loading image…").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorMutedForeground())
						})
				}
			})
		},
	})
}

// --- Attachment Block ---

func (e *BlockEditor) renderAttachmentBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	sha := strings.TrimSpace(blk.AttrString("sha256"))
	attRad := design.SurfaceRadiusBlock()

	// Empty attachment placeholder (/attachment without file): calm interactive dashed card, never "Untitled attachment / 0 B".
	if sha == "" {
		emptyCard := renderBlockStateCard(c, blockStateCardOpts{
			key:        "att-empty-" + blk.ID,
			radius:     attRad,
			dashed:     true,
			fillWidth:  true,
			height:     64,
			padH:       16,
			gap:        10,
			hoverTint:  !props.ReadOnly,
			pointerCur: !props.ReadOnly,
		})
		if !props.ReadOnly {
			emptyCard.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					e.selectBlock(blk.ID)
					if e.onPickAttachmentFile != nil {
						e.pickAttachmentForBlock(blk.ID, props)
						return true
					}
					return false
				}
				return false
			})
		}
		emptyCard.Children(func() {
			if props.ReadOnly {
				design.Icon(c, "paperclip", 16, design.ColorMutedForeground())
				ui.Text(c, "Empty attachment").Font(theme.UIFamily()).FontSize(design.TextCompact).TextColor(design.ColorMutedForeground())
				return
			}
			design.OutlineButton("att-pick-" + blk.ID).
				Size(design.ButtonSm).
				Icon("paperclip").
				Label("Attach a file…").
				KeepFocus().
				OnClick(func() {
					e.pickAttachmentForBlock(blk.ID, props)
				}).
				Render(c)
			ui.Text(c, "or drop file here").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())
		})
		return
	}

	filename := strings.TrimSpace(blk.AttrString("filename"))
	if filename == "" {
		filename = "Attachment"
	}
	sizeBytes := blk.AttrInt64("sizeBytes", 0)
	mimeType := strings.TrimSpace(blk.AttrString("mimeType"))
	canOpen := e.onOpenAttachment != nil
	isSelected := e.selectedBlockID == blk.ID

	card := ui.Row(c).Key("att-card-"+blk.ID).
		FillWidth().
		Background(design.ColorSurfaceSubtle()).
		Border(1, design.ColorSurfaceRim()).
		Radius(attRad).
		Padding(10, 12).
		Gap(10).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Transition(design.WithMotion(c, design.TransitionColors()))
	cardHovered := card.Hovered() || card.FocusWithin()
	if cardHovered {
		card.Background(design.ColorWashHover())
	}
	showActions := cardHovered || isSelected

	iconBadgeRad := design.InnerRadius(attRad, 10)
	card.Children(func() {
		mainArea := ui.Row(c).Key("att-open-area-" + blk.ID).
			Grow(1).MinWidth(0).
			AlignItems(ui.Center).
			Gap(10)
		if canOpen || !props.ReadOnly {
			mainArea.Cursor(ui.CursorPointer)
		}
		mainArea.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
				if props.ReadOnly {
					if canOpen {
						e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
						return true
					}
					return false
				}
				if ev.Clicks >= 2 && canOpen {
					e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
					return true
				}
				e.selectBlock(blk.ID)
				return false
			}
			return false
		})
		mainArea.Children(func() {
			ui.Box(c).Size(32, 32).Radius(iconBadgeRad).
				Background(design.ColorSurfaceCard()).
				Border(1, design.ColorSurfaceRim()).
				Center().
				Shrink(0).
				Children(func() {
					design.Icon(c, "paperclip", 15, design.ColorMutedForeground())
				})
			ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, filename).Font(theme.UIFamily()).FontSize(design.TextCompact).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
				var subParts []string
				if sizeBytes > 0 {
					subParts = append(subParts, formatBytes(sizeBytes))
				}
				if typeLabel := friendlyFileType(mimeType, filename); typeLabel != "" {
					subParts = append(subParts, typeLabel)
				}
				if len(subParts) > 0 {
					ui.Text(c, strings.Join(subParts, " · ")).Font(theme.UIFamily()).FontSize(design.TextXXS).TextColor(design.ColorMutedForeground()).SingleLine()
				}
			})
		})

		// Reserve right-side action buttons up front (0pt reflow); reveal progressively on hover/select/focus.
		actionOp := float32(0)
		if showActions {
			actionOp = 1
		}
		actionsRow := ui.Row(c).
			Key("att-actions-" + blk.ID).
			Gap(2).
			AlignItems(ui.Center).
			Shrink(0).
			IgnoreInput(!showActions)
		design.AnimateOpacity(c, actionsRow, actionOp).Children(func() {
			design.InRaised(func() {
				if canOpen {
					design.GhostButton("att-open-" + blk.ID).
						Size(design.ButtonXs).
						Icon("external-link").
						Label("Open").
						Tooltip("Open attachment").
						KeepFocus().
						OnClick(func() {
							if !showActions {
								return
							}
							e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
						}).
						Render(c)
					design.GhostButton("att-reveal-" + blk.ID).
						Size(design.ButtonXs).
						Icon("folder-open").
						Label("Reveal").
						Tooltip("Reveal in Finder").
						KeepFocus().
						OnClick(func() {
							if !showActions {
								return
							}
							e.openAttachment(sha, filename, mimeType, AttachmentActionReveal)
						}).
						Render(c)
				}
				if !props.ReadOnly && props.Compact {
					design.GhostButton("att-del-" + blk.ID).
						Size(design.ButtonXs).
						Icon("trash-2").
						Tooltip("Delete attachment").
						KeepFocus().
						OnClick(func() {
							if !showActions {
								return
							}
							e.selectedBlockID = blk.ID
							e.deleteSelectedBlock(props)
						}).
						Render(c).
						Label("Delete attachment")
				}
			})
		})
	})
}

// --- Seamless Transparent Embedded Whiteboard Block + Lightbox Preview ---

func isHeavyEmbedBlockType(t string) bool {
	return t == "htmlBlock" || t == "moteWhiteboard" || t == "moteCollection"
}

func visualBreathingPadV(blkType string, depth int, compact bool) float32 {
	if compact || !isVisualBreathingBlock(blkType) {
		return 0
	}
	if depth == 0 {
		return 12
	}
	return 8
}

// embedOffscreenInnerHeight returns the inner body height (excluding renderBlockItem's vertical
// breathing padding) to reserve while a heavy embed is gated offscreen, guaranteeing 0.0pt drift
// and preventing padding feedback loops across both top-level and nested (depth > 0) blocks.
func (e *BlockEditor) embedOffscreenInnerHeight(blk *BlockNode, depth int, props contracts.BlockEditorProps, fallbackH float32) float32 {
	if blk != nil {
		if h, ok := e.embedInnerHeights[blk.ID]; ok && h > 0 {
			return h
		}
		if depth == 0 {
			if th, ok := e.topBlockHeights[blk.ID]; ok && th > 0 {
				padV := visualBreathingPadV(blk.Type, depth, props.Compact)
				if inner := th - padV; inner > 0 {
					return inner
				}
			}
		}
	}
	return fallbackH
}

// isHeavyEmbedNearViewport reports whether an expensive embed (htmlBlock WebView, embedded
// whiteboard, embedded collection) falls near the active scroll viewport. Even on <= 48-block
// notes where top-level prose stays unvirtualized, far off-screen embeds render an exact
// inner-height placeholder until scrolled closer so opening a document never spawns unseen
// WebViews or DB loads. Uses previous-frame layout bounds (when available) plus wide mount/unmount
// hysteresis so boundary jitter never flaps live <-> offscreen.
func (e *BlockEditor) isHeavyEmbedNearViewport(blk *BlockNode, props contracts.BlockEditorProps, estH float32) bool {
	if blk == nil || props.Compact || e.frameViewportH <= 0 || e.renderingTableID != "" || (e.renderingColList != nil && e.renderingColIdx < 0) {
		return true
	}
	if e.selectedBlockID == blk.ID || e.focusedBlockID == blk.ID || e.selectedBlockIDs[blk.ID] ||
		e.scrollTargetBlockID == blk.ID || e.scrollNearestBlockID == blk.ID ||
		e.blockMenuID == blk.ID {
		return true
	}
	wasMounted := e.heavyEmbedMounted[blk.ID]
	var topMargin, botMargin float32
	if wasMounted {
		// Generous unmount hysteresis deadband prevents flapping on micro-scrolls or height settles.
		topMargin = 560
		botMargin = 640
	} else if blk.Type == "htmlBlock" {
		// Keep htmlBlock mount margin tight enough that hidden off-screen WKWebViews don't
		// consume live pool slots far below the fold while still warming just before visibility.
		topMargin = 120
		botMargin = 160
	} else {
		topMargin = 240
		botMargin = 320
	}
	viewH := max(e.frameViewportH, 600)
	viewTop := e.scroll.Y - topMargin
	viewBot := e.scroll.Y + viewH + botMargin
	blockTop := e.frameEstY
	blockH := estH
	if e.curBlockBodyBounds.H > 0 && (e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0) {
		// Convert previous-frame window coordinates to scroll-content Y so fast jumps/wheel ticks
		// take effect on the very same frame without header or estimate drift.
		blockTop = e.curBlockBodyBounds.Y - e.outerContentOrigin.Y
		blockH = e.curBlockBodyBounds.H
	}
	return blockTop+blockH >= viewTop && blockTop <= viewBot
}

func (e *BlockEditor) renderWhiteboardBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	wbID := strings.TrimSpace(blk.AttrString("whiteboardId"))
	title := blk.AttrString("title")
	height := float32(clampInt(blk.AttrInt("height", 280), 200, 420))
	if wbID != "" && e.previewWhiteboardID != wbID {
		phH := e.embedOffscreenInnerHeight(blk, depth, props, height)
		if !e.isHeavyEmbedNearViewport(blk, props, phH) {
			e.curBlockGatedOffscreen = true
			ui.Box(c).Key("wb-blk-offscreen-" + blk.ID).FillWidth().Height(phH).Radius(design.SurfaceRadiusCard())
			return
		}
	}
	cardRad := design.SurfaceRadiusCard()

	summaryTitle := title
	hasSummary := false
	isEmptyCanvas := wbID == ""
	if wbID != "" && e.deps.GetWhiteboardSummary != nil {
		if sum, ok := e.deps.GetWhiteboardSummary(wbID); ok && sum != nil {
			hasSummary = true
			if strings.TrimSpace(sum.Title) != "" {
				summaryTitle = sum.Title
			}
			isEmptyCanvas = sum.ElementCount == 0
		}
	}
	previewUnavailable := wbID != "" && e.deps.RenderEmbeddedWhiteboard == nil && !hasSummary
	if strings.TrimSpace(summaryTitle) == "" {
		summaryTitle = "Untitled"
	}

	isSelected := e.selectedBlockID == blk.ID
	frame := ui.Box(c).Key("wb-blk-" + blk.ID).
		FillWidth().
		Height(height).
		Radius(cardRad).
		Clip().
		Transition(design.WithMotion(c, design.TransitionColors()))
	hovered := frame.Hovered() || frame.FocusWithin()
	// Populated canvas stays borderless & transparent at rest (constant 1pt border for 0pt jitter).
	borderCol := ui.Color{}
	if hovered || isSelected {
		borderCol = design.ColorSurfaceRim()
	}
	frame.Border(1, borderCol)

	canEditCanvas := !props.ReadOnly && wbID != "" && e.deps.OnOpenWhiteboardModal != nil
	canCreateCanvas := !props.ReadOnly && wbID == "" && e.deps.OnCreateWhiteboard != nil

	frame.Children(func() {
		body := ui.Box(c).Key("wb-blk-body-" + blk.ID).Fill().Justify(ui.Center).AlignItems(ui.Center)
		if canCreateCanvas || (canEditCanvas && isEmptyCanvas) || (props.ReadOnly && wbID != "" && !isEmptyCanvas && !previewUnavailable) {
			body.Cursor(ui.CursorPointer)
		}
		if wbID != "" || !props.ReadOnly {
			body.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					// ReadOnly 1× click opens preview lightbox (consistent with moteImage).
					if props.ReadOnly {
						if wbID != "" && !isEmptyCanvas && !previewUnavailable {
							e.previewWhiteboardID = wbID
							e.previewWhiteboardTitle = summaryTitle
							e.invalidate()
							return true
						}
						return false
					}
					if canCreateCanvas {
						e.selectBlock(blk.ID)
						newID, newTitle, err := e.deps.OnCreateWhiteboard()
						if err != nil {
							e.notifyToast("error", "Failed to create canvas", err.Error())
							return true
						}
						if newID != "" {
							e.mutateStructural(props, func() bool {
								blk.SetAttr("whiteboardId", newID)
								if strings.TrimSpace(newTitle) != "" {
									blk.SetAttr("title", strings.TrimSpace(newTitle))
								}
								return true
							})
							if e.deps.OnOpenWhiteboardModal != nil {
								e.deps.OnOpenWhiteboardModal(newID)
							}
						}
						return true
					}
					// Empty canvas single-click OR any canvas double-click opens the Canvas editor in 1 step.
					if canEditCanvas && (isEmptyCanvas || ev.Clicks >= 2) {
						e.selectBlock(blk.ID)
						e.deps.OnOpenWhiteboardModal(wbID)
						return true
					}
					if wbID != "" && !isEmptyCanvas && !previewUnavailable && ev.Clicks >= 2 {
						e.previewWhiteboardID = wbID
						e.previewWhiteboardTitle = summaryTitle
						e.invalidate()
						return true
					}
					e.selectBlock(blk.ID)
					return false
				}
				return false
			})
		}
		if e.deps.RenderEmbeddedWhiteboard != nil && wbID != "" {
			body.Children(func() {
				e.deps.RenderEmbeddedWhiteboard(c, wbID, height)
			})
		} else if previewUnavailable {
			body.Children(func() {
				stCard := renderBlockStateCard(c, blockStateCardOpts{
					key:       "wb-unavail-" + blk.ID,
					radius:    cardRad,
					fillWidth: true,
					height:    height - 2,
					gap:       8,
				})
				stCard.Children(func() {
					ui.Column(c).Center().Gap(6).Children(func() {
						design.Icon(c, "board", 20, design.ColorMutedForeground())
						ui.Text(c, "Canvas preview unavailable").
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorMutedForeground())
					})
				})
			})
		} else {
			body.Children(func() {
				stCard := renderBlockStateCard(c, blockStateCardOpts{
					key:       "wb-empty-" + blk.ID,
					radius:    cardRad,
					dashed:    isEmptyCanvas,
					fillWidth: true,
					height:    height - 2,
					gap:       8,
					hoverTint: (canEditCanvas && isEmptyCanvas) || canCreateCanvas,
				})
				stCard.Children(func() {
					ui.Column(c).Center().Gap(6).Children(func() {
						design.Icon(c, "board", 20, design.ColorMutedForeground())
						emptyLabel := summaryTitle
						if wbID == "" || emptyLabel == "Untitled" || isEmptyCanvas {
							if canEditCanvas {
								emptyLabel = "Empty canvas · Click to edit"
							} else if canCreateCanvas {
								emptyLabel = "Empty canvas · Click to create"
							} else {
								emptyLabel = "Empty canvas"
							}
						}
						ui.Text(c, emptyLabel).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorMutedForeground())
					})
				})
			})
		}

		// Unified floating corner pill in top-right (Edit primary; Preview for populated canvases).
		showPreviewBtn := !isEmptyCanvas && !previewUnavailable
		if wbID != "" && (canEditCanvas || showPreviewBtn) {
			showPill := e.previewWhiteboardID == "" && (hovered || isSelected)
			renderBlockCornerPill(c, "wb-hover-bar-"+blk.ID, showPill, func(btnR float32) {
				if showPreviewBtn {
					design.GhostButton("wb-preview-" + blk.ID).
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("eye").
						Tooltip("Preview canvas").
						KeepFocus().
						OnClick(func() {
							if !showPill {
								return
							}
							e.previewWhiteboardID = wbID
							e.previewWhiteboardTitle = summaryTitle
							e.invalidate()
						}).
						Render(c).
						Label("Preview canvas")
				}
				if canEditCanvas {
					design.GhostButton("wb-edit-" + blk.ID).
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("pencil").
						Tooltip("Edit canvas").
						KeepFocus().
						OnClick(func() {
							if !showPill {
								return
							}
							e.deps.OnOpenWhiteboardModal(wbID)
						}).
						Render(c).
						Label("Edit canvas")
				}
			})
		}
	})
}

func (e *BlockEditor) renderWhiteboardLightboxOverlay(c *ui.Context) {
	if e.previewWhiteboardID == "" {
		return
	}
	wbID := e.previewWhiteboardID
	title := strings.TrimSpace(e.previewWhiteboardTitle)
	if title == "" {
		title = "Untitled"
	}
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1040
	}
	closeWBLightbox := func() {
		e.previewWhiteboardID = ""
		e.previewWhiteboardTitle = ""
		if e.selectedBlockID != "" {
			e.requestSelectFocusID = e.selectedBlockID
		}
		e.invalidate()
	}
	e.renderBlockLightbox(c, blockLightboxOpts{
		prefix:      "wb",
		title:       title,
		leadingIcon: "board",
		closeLabel:  "Close",
		width:       max(480, min(1160, winW-96)),
		onClose:     closeWBLightbox,
		extraActions: func(c *ui.Context) {
			if !e.lastProps.ReadOnly && e.deps.OnOpenWhiteboardModal != nil {
				design.GhostButton("wb-lightbox-edit").
					Size(design.ButtonXs).
					Icon("pencil").
					Tooltip("Edit canvas").
					OnClick(func() {
						target := wbID
						closeWBLightbox()
						e.deps.OnOpenWhiteboardModal(target)
					}).
					Render(c).
					Label("Edit canvas")
			}
		},
		body: func(c *ui.Context, _, wh float32) {
			canvasH := max(320, min(680, wh-168))
			ui.Box(c).FillWidth().Height(canvasH).Background(design.ColorBackground()).Center().Children(func() {
				if e.deps.RenderEmbeddedWhiteboard != nil {
					e.deps.RenderEmbeddedWhiteboard(c, wbID, canvasH)
				}
			})
		},
	})
}

// --- Embedded Collection View Block ---

func (e *BlockEditor) renderCollectionBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	dbID := strings.TrimSpace(blk.AttrString("databaseId"))
	title := strings.TrimSpace(blk.AttrString("title"))
	if title == "" {
		title = "Untitled"
	}
	if e.deps.RenderEmbeddedCollection != nil && dbID != "" {
		estH := e.embedOffscreenInnerHeight(blk, depth, props, 320)
		if !e.isHeavyEmbedNearViewport(blk, props, estH) {
			e.curBlockGatedOffscreen = true
			ui.Box(c).Key("col-blk-offscreen-" + blk.ID).FillWidth().Height(estH).Radius(design.SurfaceRadiusCard())
			return
		}
		e.deps.RenderEmbeddedCollection(c, blk.ID, dbID, props.ReadOnly, props.Compact)
		return
	}
	bg := design.ColorSurfaceCard()
	hint := "Collection preview unavailable"
	if dbID == "" {
		bg = design.ColorSurfaceSubtle()
		hint = "No collection linked"
	}
	canLinkCol := dbID == "" && !props.ReadOnly && (e.deps.ListCollections != nil || e.deps.OnCreateCollection != nil)
	card := renderBlockStateCard(c, blockStateCardOpts{
		key:        "col-embed-fallback-" + blk.ID,
		radius:     design.SurfaceRadiusCard(),
		bg:         bg,
		dashed:     dbID == "",
		fillWidth:  true,
		padV:       14,
		padH:       16,
		gap:        10,
		justify:    ui.SpaceBetween,
		hoverTint:  canLinkCol,
		pointerCur: !props.ReadOnly,
	})
	var linkBtnRect ui.Rect
	triggerLinkCollection := func() {
		if e.deps.ListCollections != nil {
			cols := e.deps.ListCollections()
			if len(cols) > 0 || e.deps.OnCreateCollection == nil {
				e.blockMenuID = ""
				e.calloutMenuID = ""
				e.codeLangMenuID = ""
				e.closeTableMenu()
				anchor := linkBtnRect
				if anchor.W == 0 && anchor.H == 0 {
					anchor = card.Bounds()
				}
				e.collectionPicker = collectionPickerState{
					open:           true,
					blockID:        blk.ID,
					replaceBlockID: blk.ID,
					anchorRect:     anchor,
					focusSearch:    true,
				}
				e.invalidate()
				return
			}
		}
		if e.deps.OnCreateCollection != nil {
			id, newTitle, err := e.deps.OnCreateCollection()
			if err != nil {
				e.notifyToast("error", "Failed to create collection", err.Error())
				return
			}
			if id != "" {
				e.mutateStructural(props, func() bool {
					blk.SetAttr("databaseId", id)
					if strings.TrimSpace(newTitle) != "" {
						blk.SetAttr("title", strings.TrimSpace(newTitle))
					}
					return true
				})
			}
		}
	}
	if !props.ReadOnly {
		card.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
				e.selectBlock(blk.ID)
				return false
			}
			return false
		})
		if canLinkCol {
			card.OnClick(triggerLinkCollection)
		}
	}
	card.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Grow(1).MinWidth(0).Children(func() {
			design.Icon(c, "layers", 16, design.ColorBrandAccent())
			ui.Column(c).Gap(2).MinWidth(0).Children(func() {
				ui.Text(c, title).SingleLine().Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).TextColor(design.ColorForeground())
				ui.Text(c, hint).SingleLine().Font(theme.UIFamily()).FontSize(design.TextXXS).TextColor(design.ColorMutedForeground())
			})
		})
		if dbID == "" && !props.ReadOnly {
			design.InRaised(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					if e.deps.ListCollections != nil || e.deps.OnCreateCollection != nil {
						linkBtn := design.OutlineButton("col-embed-link-" + blk.ID).
							Size(design.ButtonXs).
							Icon("layers").
							Label("Link collection…").
							Tooltip("Link an existing or new collection").
							KeepFocus().
							OnClick(triggerLinkCollection).
							Render(c)
						linkBtnRect = linkBtn.Bounds()
					}
					design.GhostButton("col-embed-rm-" + blk.ID).
						Size(design.ButtonXs).
						Icon("trash-2").
						Label("Remove").
						Tooltip("Remove unlinked collection block").
						KeepFocus().
						OnClick(func() {
							e.selectedBlockID = blk.ID
							e.deleteSelectedBlock(props)
						}).
						Render(c)
				})
			})
		} else if e.deps.OnOpenCollection != nil && dbID != "" {
			design.InRaised(func() {
				design.GhostButton("col-embed-open-" + blk.ID).
					Size(design.ButtonXs).
					Icon("external-link").
					Tooltip("Open collection").
					OnClick(func() { e.deps.OnOpenCollection(dbID) }).
					Render(c).
					Label("Open collection")
			})
		}
	})
}

// --- Pure-Preview Rendered HTML Block (Zero Code / Edit Chrome) ---

func (e *BlockEditor) renderHTMLBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	rawHTML := blk.AttrString("html")
	isSelected := e.selectedBlockID == blk.ID
	if !isSelected && e.lightboxHTMLKey == "" {
		fallbackH := float32(max(80, cachedSummarizeHTMLBlock(rawHTML).EstimatedHeight)) + 2
		estH := e.embedOffscreenInnerHeight(blk, depth, props, fallbackH)
		if !e.isHeavyEmbedNearViewport(blk, props, estH) {
			e.curBlockGatedOffscreen = true
			e.setTopBlockKnownHeight(blk.ID, estH+visualBreathingPadV(blk.Type, depth, props.Compact))
			ui.Box(c).Key("html-blk-offscreen-" + blk.ID).FillWidth().Height(estH)
			return
		}
	}

	availW := e.curPaperInnerW
	if availW < 200 {
		availW = 740
	}
	slotKey := e.instanceID + ":" + e.noteID + ":" + blk.ID

	// Keep outer frame border transparent — body's single combined DrawOver renders the crisp 1.5pt
	// selection ring (and/or comment amber overlay) with zero double stroke!
	// Do not force a rounded .Clip() onto transparent HTML WebViews so self-styled HTML cards with
	// smaller CSS border-radius never have corner arcs sliced off.
	frame := ui.Box(c).Key("html-blk-"+blk.ID).
		FillWidth().
		Radius(design.SurfaceRadiusCard()).
		Border(1, ui.Color{}).
		Transition(design.WithMotion(c, design.TransitionColors()))
	hovered := frame.Hovered() || frame.FocusWithin()
	frame.Children(func() {
		renderedLive := false
		// Yield inline native WebViews while the full-size HTML lightbox is open so
		// background platform views never paint above the dimmed modal overlay.
		if e.deps.RenderHTMLBlock != nil && e.lightboxHTMLKey == "" {
			var htmlH float32
			renderedLive, htmlH = contracts.CaptureHTMLBlockHeight(c, slotKey, func() bool {
				return e.deps.RenderHTMLBlock(c, slotKey, rawHTML, availW, theme.Dark())
			})
			if renderedLive && htmlH > 0 {
				e.setTopBlockKnownHeight(blk.ID, htmlH+2+visualBreathingPadV(blk.Type, depth, props.Compact))
			}
		}
		if !renderedLive {
			e.renderNativeHTMLPreviewFallback(c, blk, rawHTML, props)
		}

		// Unified floating corner pill (0pt layout jitter, invisible at rest, zero code/edit chrome).
		showExpand := e.lightboxHTMLKey == "" && (hovered || isSelected)
		renderBlockCornerPill(c, "html-blk-expand-wrap-"+blk.ID, showExpand, func(btnR float32) {
			design.GhostButton("html-blk-expand-" + blk.ID).
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("maximize").
				Tooltip("Expand preview").
				KeepFocus().
				OnClick(func() {
					if !showExpand {
						return
					}
					sum := cachedSummarizeHTMLBlock(rawHTML)
					e.lightboxHTMLKey = slotKey + ":lightbox"
					e.lightboxHTMLTitle = sum.Title
					e.lightboxHTMLRaw = rawHTML
					e.invalidate()
				}).
				Render(c).
				Label("Expand preview")
		})
	})
}

func (e *BlockEditor) renderHTMLLightboxOverlay(c *ui.Context) {
	if e.lightboxHTMLKey == "" {
		return
	}
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1080
	}
	cardW := min(max(460, winW-96), 1120)
	title := strings.TrimSpace(e.lightboxHTMLTitle)
	if title == "" {
		title = "HTML preview"
	}
	e.renderBlockLightbox(c, blockLightboxOpts{
		prefix:      "html",
		title:       title,
		leadingIcon: "code",
		closeLabel:  "Close preview",
		width:       cardW,
		onClose: func() {
			e.lightboxHTMLKey = ""
			e.lightboxHTMLTitle = ""
			e.lightboxHTMLRaw = ""
			if e.selectedBlockID != "" {
				e.requestSelectFocusID = e.selectedBlockID
			}
			e.invalidate()
		},
		body: func(c *ui.Context, _, wh float32) {
			maxBodyH := max(260, wh-168)
			bodyW := max(300, cardW-32)
			ui.Box(c).FillWidth().Padding(12, 16, 16, 16).Children(func() {
				sc := ui.Scroll(c).Key("html-lightbox-scroll").FillWidth().MaxHeight(maxBodyH)
				design.ApplyScrollbar(sc, 0)
				sc.Children(func() {
					renderedLive := false
					if e.deps.RenderHTMLBlock != nil {
						renderedLive = e.deps.RenderHTMLBlock(c, e.lightboxHTMLKey, e.lightboxHTMLRaw, bodyW, theme.Dark())
					}
					if !renderedLive {
						fakeBlk := &BlockNode{ID: "lightbox", Type: "htmlBlock"}
						e.renderNativeHTMLPreviewFallback(c, fakeBlk, e.lightboxHTMLRaw, contracts.BlockEditorProps{ReadOnly: true})
					}
				})
			})
		},
	})
}

const maxHTMLSummaryCacheEntries = 256

var htmlSummaryCache = newBoundedFIFOCache[htmlCacheKey, tiptap.HTMLPreviewSummary](maxHTMLSummaryCacheEntries)

func cachedSummarizeHTMLBlock(rawHTML string) tiptap.HTMLPreviewSummary {
	key := makeHTMLCacheKey(rawHTML)
	if sum, ok := htmlSummaryCache.Get(key); ok {
		return sum
	}
	sum := tiptap.SummarizeHTMLBlock(rawHTML)
	htmlSummaryCache.Set(key, sum)
	return sum
}

// renderNativeHTMLPreviewFallback renders a clean, zero-tag, theme-adaptive native GPU visual preview
// for headless tests, pre-first-paint frames, or overflow blocks without a live WebView slot.
func (e *BlockEditor) renderNativeHTMLPreviewFallback(c *ui.Context, blk *BlockNode, rawHTML string, props contracts.BlockEditorProps) {
	sum := cachedSummarizeHTMLBlock(rawHTML)
	card := ui.Column(c).Key("html-fallback-"+blk.ID).
		FillWidth().
		Background(design.ColorSurfaceCard()).
		Border(1, design.ColorSurfaceRim()).
		Radius(design.SurfaceRadiusCard()).
		Padding(14, 16).
		Gap(8).
		OnClick(func() {
			if !props.ReadOnly {
				e.selectBlock(blk.ID)
			}
		})

	card.Children(func() {
		if sum.Title != "" {
			ui.Text(c, sum.Title).
				Font(theme.UIFamily()).
				FontSize(14.5).
				FontWeight(600).
				TextColor(design.ColorForeground())
		}

		if sum.HasTable && len(sum.TableRows) > 0 {
			tbl := ui.Column(c).
				FillWidth().
				Radius(design.SurfaceRadiusControl()).
				Border(1, design.ColorBorder()).
				Clip()
			tbl.Children(func() {
				for rIdx, row := range sum.TableRows {
					if rIdx > 0 {
						ui.Box(c).FillWidth().Height(1).Background(design.ColorBorder())
					}
					rowEl := ui.Row(c).FillWidth().Padding(6, 10).Gap(10).AlignItems(ui.Center)
					if rIdx == 0 {
						rowEl.Background(design.ColorMuted())
					}
					rCells := row
					isHeader := rIdx == 0
					rowEl.Children(func() {
						for _, cell := range rCells {
							txt := ui.Text(c, cell).
								Grow(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM)
							if isHeader {
								txt.FontWeight(600).TextColor(design.ColorForeground())
							} else {
								txt.TextColor(design.ColorMutedForeground())
							}
						}
					})
				}
			})
		}

		if len(sum.Lines) > 0 && (!sum.HasTable || len(sum.TableRows) == 0) {
			for idx, line := range sum.Lines {
				col := design.ColorForeground()
				if idx > 0 || sum.Title != "" {
					col = design.ColorMutedForeground()
				}
				ui.Text(c, line).
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					TextColor(col)
			}
		}

		if sum.Title == "" && len(sum.Lines) == 0 && len(sum.TableRows) == 0 {
			emptyRow := ui.Row(c).FillWidth().Height(56).Center().Gap(8).Radius(design.SurfaceRadiusControl())
			canEditHTML := !props.ReadOnly && blk.ID != "lightbox"
			if canEditHTML {
				emptyRow.Cursor(ui.CursorPointer)
				if emptyRow.Hovered() {
					emptyRow.Background(design.ColorWashHover())
				}
				emptyRow.OnClick(func() {
					var target *BlockNode
					e.mutateStructural(props, func() bool {
						codeBlk := NewCodeBlock("html", rawHTML)
						if !e.doc.ReplaceBlock(blk.ID, codeBlk) {
							return false
						}
						target = codeBlk
						return true
					})
					if target != nil {
						e.selectedBlockID = ""
						e.focusedBlockID = target.ID
						e.requestFocusBlockID = target.ID
						e.invalidate()
					}
				})
			}
			emptyRow.Children(func() {
				design.Icon(c, "code", 15, design.ColorMutedForeground())
				label := "Empty HTML block"
				if canEditHTML {
					label = "Empty HTML block · Click to edit HTML"
				}
				ui.Text(c, label).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
			})
		}
	})
}

// friendlyFileType converts raw MIME types (and optional filename extensions) into concise
// user-facing labels so attachment cards never dump raw "application/..." strings.
func friendlyFileType(mimeType, filename string) string {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if semi := strings.IndexByte(m, ';'); semi >= 0 {
		m = strings.TrimSpace(m[:semi])
	}
	switch m {
	case "application/pdf":
		return "PDF"
	case "application/zip", "application/x-zip-compressed", "application/gzip", "application/x-gzip", "application/x-tar", "application/x-7z-compressed", "application/vnd.rar":
		return "ZIP"
	case "application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "Word"
	case "application/vnd.ms-excel", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "Excel"
	case "application/vnd.ms-powerpoint", "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return "PowerPoint"
	case "text/markdown", "text/x-markdown":
		return "Markdown"
	case "text/plain":
		return "Text"
	case "text/csv":
		return "CSV"
	case "text/html":
		return "HTML"
	case "application/json", "text/json":
		return "JSON"
	case "application/xml", "text/xml":
		return "XML"
	case "application/octet-stream":
		if ext := friendlyExtLabel(filename); ext != "" {
			return ext
		}
		return "File"
	}
	switch {
	case strings.HasPrefix(m, "image/"):
		return "Image"
	case strings.HasPrefix(m, "audio/"):
		return "Audio"
	case strings.HasPrefix(m, "video/"):
		return "Video"
	case strings.HasPrefix(m, "text/"):
		return "Text"
	}
	if ext := friendlyExtLabel(filename); ext != "" {
		return ext
	}
	if m != "" {
		return "File"
	}
	return ""
}

func friendlyExtLabel(filename string) string {
	base := strings.TrimSpace(filename)
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 || dot >= len(base)-1 {
		return ""
	}
	ext := strings.ToLower(base[dot+1:])
	switch ext {
	case "pdf":
		return "PDF"
	case "zip", "gz", "tar", "tgz", "7z", "rar":
		return "ZIP"
	case "doc", "docx":
		return "Word"
	case "xls", "xlsx":
		return "Excel"
	case "ppt", "pptx":
		return "PowerPoint"
	case "md", "markdown":
		return "Markdown"
	case "txt", "log":
		return "Text"
	case "csv":
		return "CSV"
	case "json":
		return "JSON"
	case "png", "jpg", "jpeg", "gif", "webp", "svg", "heic":
		return "Image"
	case "mp3", "wav", "m4a", "flac", "ogg":
		return "Audio"
	case "mp4", "mov", "webm", "mkv", "avi":
		return "Video"
	default:
		if len(ext) <= 5 {
			return strings.ToUpper(ext)
		}
		return ""
	}
}

// --- Inline Math & Clean Inline [[Wikilink]] Micro-Icon / Hover Preview ---

func hasAnyNoteLink(inlines []InlineNode) bool {
	for _, in := range inlines {
		if in.Type == "noteLink" {
			return true
		}
	}
	return false
}

func hasResolvedNoteLink(inlines []InlineNode) bool {
	for _, in := range inlines {
		if in.Type == "noteLink" && strings.TrimSpace(attrStr(in.Attrs, "targetId")) != "" {
			return true
		}
	}
	return false
}

func findInlineMathASTIndex(blk *BlockNode, st *blockRichState, key string) int {
	if blk == nil || st == nil || key == "" {
		return -1
	}
	occurrence := -1
	seen := 0
	for _, para := range st.doc.Text().Paragraphs() {
		for _, r := range para.Runs {
			if r.Attributes.Attachment != nil {
				if k, ok := r.Attributes.Attachment.Data.(string); ok {
					if _, isMath := st.reg.inlineMaths[k]; isMath {
						if k == key {
							occurrence = seen
							break
						}
						seen++
					}
				}
			}
		}
		if occurrence >= 0 {
			break
		}
	}
	if occurrence < 0 {
		return -1
	}
	cur := 0
	for i, in := range blk.Inlines {
		if in.Type == "inlineMath" {
			if cur == occurrence {
				return i
			}
			cur++
		}
	}
	return -1
}

func findInlineMathRuneOffset(st *blockRichState, key string) int {
	if st == nil || st.doc == nil || key == "" {
		return -1
	}
	txt := st.doc.Text()
	for start, r := range txt.Runs(0, txt.Len()) {
		if r.Attributes.Attachment != nil {
			if k, ok := r.Attributes.Attachment.Data.(string); ok && k == key {
				return start
			}
		}
	}
	return -1
}

func (e *BlockEditor) openInlineMathPopover(blockID, key, latex string) {
	idx := -1
	anchor := e.caretAnchorRect(64, 120)
	if loc, ok := e.doc.FindBlock(blockID); ok {
		if st, has := e.richStates[blockID]; has {
			idx = findInlineMathASTIndex(loc.Block, st, key)
			if st.reg != nil {
				if r, okRect := st.reg.mathRects[key]; okRect && (r.W > 0 || r.H > 0) {
					anchor = r
				}
			}
		}
	}
	e.inlineMathEditBlockID = blockID
	e.inlineMathEditKey = key
	e.inlineMathEditIndex = idx
	e.inlineMathEditLatex = latex
	e.inlineMathOrigLatex = latex
	e.inlineMathHadLiveMut = false
	e.inlineMathEditFocus = true
	e.inlineMathAnchorRect = anchor
}

func (e *BlockEditor) convertSelectionToInlineMath(blk *BlockNode, st *blockRichState, props contracts.BlockEditorProps) {
	if props.ReadOnly || blk == nil || st == nil {
		return
	}
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	selectedText := ""
	if lo < hi {
		selInlines := RichTextToInlines(st.doc.Text().Slice(lo, hi), st.reg)
		selectedText = strings.ReplaceAll(InlinesPlainText(selInlines), "\n", " ")
	}
	initialAnchor := e.caretAnchorRect(64, 120)

	before := e.snapshotBeforeArbitraryMutation()
	imNode := InlineNode{
		Type:  "inlineMath",
		Attrs: map[string]any{"latex": selectedText},
	}
	key := st.reg.nextKey("im_")
	st.reg.setInlineMath(key, imNode.Clone())
	att := makeInlineMathAttachmentWithReg(st.reg, key, selectedText)

	textLen := st.doc.Text().Len()
	s := clampInt(lo, 0, textLen)
	en := clampInt(hi, s, textLen)
	st.doc.Edit(func(ed *richtext.Edit) {
		ed.ReplaceString(s, en, string(richtext.ObjectReplacement), richtext.Attributes{
			Tag:        inlineMathTag + key,
			Link:       inlineMathScheme + key,
			Attachment: att,
		})
		ed.Select(s+1, s+1)
	})
	blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
	st.syncedVer = st.doc.Version()

	e.history.PushOwned(before, blk.ID, a, z, "", e.now())
	e.openInlineMathPopover(blk.ID, key, selectedText)
	if e.inlineMathAnchorRect.W == 0 && e.inlineMathAnchorRect.H == 0 {
		e.inlineMathAnchorRect = initialAnchor
	}
	if e.find.open {
		e.recomputeFindMatches()
	}
	e.emitChange(props)
	e.invalidate()
}

type inlineNoteLinkHit struct {
	key          string
	targetID     string
	resolved     bool
	isWhiteboard bool
	startU16     int
	endU16       int
}

func (e *BlockEditor) isWhiteboardNoteLink(nl InlineNode) bool {
	if strings.EqualFold(strings.TrimSpace(attrStr(nl.Attrs, "kind")), "whiteboard") {
		return true
	}
	if tid := strings.TrimSpace(attrStr(nl.Attrs, "targetId")); tid != "" && e.deps.GetWhiteboardSummary != nil {
		if _, ok := e.deps.GetWhiteboardSummary(tid); ok {
			return true
		}
	}
	return false
}

func (e *BlockEditor) buildInlineNoteLinkLayout(st *blockRichState, font ui.Font, width float32) (*ui.TextLayout, []inlineNoteLinkHit) {
	if st == nil || st.doc == nil || width <= 0 {
		return nil, nil
	}
	wrapW := richtextWrapWidth(width)
	textVer := st.doc.Version()
	wBkt := layoutWidthBucket(wrapW)
	dark := theme.Dark()
	var mathVer uint32
	if st.reg != nil {
		mathVer = st.reg.mathMetricsVer
	}
	if st.noteLinkLayoutValid &&
		st.noteLinkLayoutVer == textVer &&
		st.noteLinkLayoutWidthBkt == wBkt &&
		st.noteLinkLayoutFontSz == font.Size &&
		st.noteLinkLayoutLineH == font.LineHeight &&
		st.noteLinkLayoutFamily == font.Family &&
		st.noteLinkLayoutWeight == font.Weight &&
		st.noteLinkLayoutDark == dark &&
		st.noteLinkLayoutMathVer == mathVer {
		return st.noteLinkLayout, st.noteLinkLayoutHits
	}

	var (
		spans    []ui.Span
		hits     []inlineNoteLinkHit
		u16Pos   int
		firstPar = true
	)
	for _, para := range st.doc.Text().Paragraphs() {
		if !firstPar {
			spans = append(spans, ui.Span{Text: "\n"})
			u16Pos++
		}
		firstPar = false
		for _, r := range para.Runs {
			sp := ui.Span{
				Text:          r.Text,
				Weight:        r.Attributes.Weight,
				Italic:        r.Attributes.Italic,
				Underline:     r.Attributes.Underline,
				Strikethrough: r.Attributes.Strikethrough,
				Color:         r.Attributes.Color,
				Background:    r.Attributes.Background,
			}
			if r.Attributes.Code {
				sp.Font = theme.MonoFamily()
				sp.Size = font.Size * 0.90
				sp.Radius = max(3, sp.Size/4)
			}
			if r.Attributes.Tag != "" {
				StyleNoteLinkSpan(r.Attributes.Tag, &sp)
				StyleInlineMathSpan(r.Attributes.Tag, &sp, st.reg)
			}
			if at := r.Attributes.Attachment; at != nil {
				sp.ObjectWidth, sp.ObjectHeight = at.Width, at.Height
				if sp.ObjectDescent > 0 && sp.ObjectDescent < sp.ObjectHeight {
					sp.ObjectHeight -= sp.ObjectDescent
				}
			}
			u16Len := 0
			for _, rn := range r.Text {
				u16Len += utf16.RuneLen(rn)
			}
			if strings.HasPrefix(r.Attributes.Link, noteLinkScheme) {
				key := strings.TrimPrefix(r.Attributes.Link, noteLinkScheme)
				if nl, exists := st.reg.noteLinks[key]; exists {
					tid := strings.TrimSpace(attrStr(nl.Attrs, "targetId"))
					hits = append(hits, inlineNoteLinkHit{
						key:          key,
						targetID:     tid,
						resolved:     tid != "",
						isWhiteboard: e.isWhiteboardNoteLink(nl),
						startU16:     u16Pos,
						endU16:       u16Pos + u16Len,
					})
				}
			}
			spans = append(spans, sp)
			u16Pos += u16Len
		}
	}
	var tl *ui.TextLayout
	if len(hits) > 0 {
		tl = ui.ShapeRichTextWith(spans, font, ui.TextShape{Width: wrapW})
	} else {
		hits = nil
	}
	st.noteLinkLayoutValid = true
	st.noteLinkLayoutVer = textVer
	st.noteLinkLayoutWidthBkt = wBkt
	st.noteLinkLayoutFontSz = font.Size
	st.noteLinkLayoutLineH = font.LineHeight
	st.noteLinkLayoutFamily = font.Family
	st.noteLinkLayoutWeight = font.Weight
	st.noteLinkLayoutDark = dark
	st.noteLinkLayoutMathVer = mathVer
	st.noteLinkLayout = tl
	st.noteLinkLayoutHits = hits
	return tl, hits
}

func (e *BlockEditor) drawInlineNoteLinkIcons(pt *ui.Painter, r ui.Rect, st *blockRichState, font ui.Font) {
	if r.W <= 0 {
		return
	}
	tl, hits := e.buildInlineNoteLinkLayout(st, font, r.W)
	if tl == nil || len(hits) == 0 {
		return
	}
	iconSz := min(float32(13), max(float32(11), font.Size*0.78))
	unresCol, _ := unresolvedNoteLinkColors()
	docIcon := assets.MustIcon("doc-blue-lines")
	boardIcon := assets.MustIcon("board")
	linkCol := theme.Link()

	for _, h := range hits {
		rects := tl.SelectionRects(ui.TextInputRange{Start: h.startU16, End: h.endU16})
		if len(rects) == 0 {
			continue
		}
		first := rects[0]
		iconSVG := docIcon
		if h.isWhiteboard {
			iconSVG = boardIcon
		}
		col := linkCol
		if !h.resolved {
			col = unresCol
		}
		ix := r.X + first.X - noteLinkIconPadStart + 0.5
		iy := r.Y + first.Y + (first.H-iconSz)/2 + 0.5
		pt.Icon(iconSVG, ui.Rect{X: ix, Y: iy, W: iconSz, H: iconSz}, col)
	}
}

func (e *BlockEditor) clearNoteLinkHover() {
	e.hoverNoteKey = ""
	e.hoverNoteTargetID = ""
	e.hoverNoteSince = time.Time{}
	e.hoverNoteRect = ui.Rect{}
	e.hoverNoteMatchedThisFrame = false
}

func (e *BlockEditor) trackInlineNoteLinkHover(c *ui.Context, blk *BlockNode, st *blockRichState, ed ui.Element, font ui.Font) {
	prefix := blk.ID + ":"
	if !ed.Hovered() {
		if strings.HasPrefix(e.hoverNoteKey, prefix) {
			e.clearNoteLinkHover()
		}
		return
	}
	px, py, ok := ed.PointerPosition()
	bounds := ed.Bounds()
	if !ok || bounds.W <= 0 {
		return
	}

	tl, hits := e.buildInlineNoteLinkLayout(st, font, bounds.W)
	if tl == nil || len(hits) == 0 {
		return
	}
	for _, h := range hits {
		if !h.resolved || h.targetID == "" {
			continue
		}
		for idx, rect := range tl.SelectionRects(ui.TextInputRange{Start: h.startU16, End: h.endU16}) {
			leftPad := float32(3)
			if idx == 0 {
				leftPad = noteLinkIconPadStart + 2
			}
			if px >= rect.X-leftPad && px <= rect.X+rect.W+3 && py >= rect.Y-2 && py <= rect.Y+rect.H+2 {
				hoverKey := prefix + h.key
				winRect := ui.Rect{X: bounds.X + rect.X - leftPad, Y: bounds.Y + rect.Y, W: rect.W + leftPad, H: rect.H}
				e.hoverNoteRect = winRect
				e.hoverNoteMatchedThisFrame = true
				if e.hoverNoteKey != hoverKey {
					e.hoverNoteKey = hoverKey
					e.hoverNoteTargetID = h.targetID
					e.hoverNoteSince = c.Now()
					c.After(250 * time.Millisecond)
				} else if elapsed := c.Now().Sub(e.hoverNoteSince); elapsed < 250*time.Millisecond {
					c.After(250*time.Millisecond - elapsed)
				}
				return
			}
		}
	}
	if strings.HasPrefix(e.hoverNoteKey, prefix) {
		e.clearNoteLinkHover()
	}
}

func (e *BlockEditor) renderNoteLinkHoverOverlay(c *ui.Context) {
	if e.hoverNoteKey == "" || e.hoverNoteTargetID == "" {
		return
	}
	if c.Now().Sub(e.hoverNoteSince) < 250*time.Millisecond {
		return
	}
	note, ok := e.findLinkableNoteByID(e.hoverNoteTargetID)
	if !ok {
		e.clearNoteLinkHover()
		return
	}
	ui.Overlay(c, func() {
		e.glassOverlayRenderedThisFrame = true
		left, top, _, _ := e.placePopover(c, e.hoverNoteRect, design.AlignStart, 300, 108, 180)
		pop := design.NewPopover("notelink-hover-card").
			Width(300).
			Render(c, func(c *ui.Context) {
				ui.Column(c).Padding(10, 12).Gap(4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						design.Icon(c, "doc-blue-lines", 14, theme.Link())
						ui.Text(c, note.Title).Font(theme.UIFamily()).FontSize(13).FontWeight(600).TextColor(design.ColorForeground()).SingleLine()
					})
					if note.FolderPath != "" {
						ui.Text(c, note.FolderPath).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
					}
					if strings.TrimSpace(note.Excerpt) != "" {
						ui.Text(c, note.Excerpt).Font(theme.UIFamily()).FontSize(12).TextColor(design.ColorMutedForeground()).MaxLines(3)
					}
				})
			})
		pop.Absolute().Left(left).Top(top).IgnoreInput(true).PassThrough()
	})
}

// listItemDropSide resolves vertical drop placement inside a list with 35%/65% hysteresis
// for same-list drags, shared identically by DragOver and Drop handlers.
func listItemDropSide(doc *DocumentAST, list *[]*BlockNode, activeDragID string, targetIdx int, py, h float32) blockDropSide {
	if h <= 0 {
		h = 26
	}
	side := dropBefore
	if py >= h*0.5 {
		side = dropAfter
	}
	if doc != nil && list != nil && activeDragID != "" {
		if srcLoc, okS := doc.FindBlock(activeDragID); okS && srcLoc.List == list {
			if srcLoc.Index < targetIdx && py >= h*0.35 {
				side = dropAfter
			} else if srcLoc.Index > targetIdx && py <= h*0.65 {
				side = dropBefore
			}
		}
	}
	return side
}

var codeLanguageSearchAliases = map[string][]string{
	"plaintext":  {"txt", "text", "plain"},
	"mermaid":    {"mmd", "diagram"},
	"go":         {"golang"},
	"typescript": {"ts", "tsx", "mts", "cts"},
	"javascript": {"js", "jsx", "mjs", "cjs", "node"},
	"python":     {"py", "py3"},
	"rust":       {"rs"},
	"yaml":       {"yml"},
	"bash":       {"sh", "zsh", "shell"},
	"markdown":   {"md", "mkd"},
	"cpp":        {"c++", "cxx", "cc", "hpp"},
	"csharp":     {"cs", "c#"},
	"kotlin":     {"kt", "kts"},
	"ruby":       {"rb"},
	"dockerfile": {"docker"},
	"graphql":    {"gql"},
	"diff":       {"patch"},
}

func filterSupportedCodeLanguages(query string) []codeLanguageOption {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return slices.Clone(supportedCodeLanguages)
	}
	normQ := tiptap.NormalizeCodeLanguage(q)
	var exact, rest []codeLanguageOption
	for _, opt := range supportedCodeLanguages {
		valLow := strings.ToLower(opt.Value)
		lblLow := strings.ToLower(opt.Label)
		aliases := codeLanguageSearchAliases[opt.Value]
		isExact := valLow == q || lblLow == q || (normQ != "" && normQ != "plaintext" && valLow == normQ)
		if !isExact {
			for _, al := range aliases {
				if al == q {
					isExact = true
					break
				}
			}
		}
		if isExact {
			exact = append(exact, opt)
			continue
		}
		matched := strings.Contains(lblLow, q) || strings.Contains(valLow, q)
		if !matched {
			for _, al := range aliases {
				if strings.HasPrefix(al, q) || strings.Contains(al, q) {
					matched = true
					break
				}
			}
		}
		if matched {
			rest = append(rest, opt)
		}
	}
	return append(exact, rest...)
}

const maxBlockMathValidationCacheEntries = 256

type blockMathValidationKey struct {
	renderer *renderers.Renderer
	latex    string
}

var blockMathValidationCache = newBoundedFIFOCache[blockMathValidationKey, string](maxBlockMathValidationCacheEntries)

func validateBlockMathLatex(latex string, renderer contracts.MathMermaidRenderer) string {
	trimmed := strings.TrimSpace(latex)
	if trimmed == "" {
		return ""
	}
	v, hasValidator := renderer.(interface{ ValidateBlockMath(string) error })
	var cacheKey blockMathValidationKey
	cacheable := true
	if hasValidator {
		if defR, ok := renderer.(*renderers.Renderer); ok {
			cacheKey = blockMathValidationKey{renderer: defR, latex: trimmed}
		} else {
			cacheable = false
		}
	} else {
		cacheKey = blockMathValidationKey{latex: trimmed}
	}
	if cacheable {
		if cached, ok := blockMathValidationCache.Get(cacheKey); ok {
			return cached
		}
	}
	res := computeBlockMathLatexValidation(trimmed, v)
	if cacheable {
		blockMathValidationCache.Set(cacheKey, res)
	}
	return res
}

func computeBlockMathLatexValidation(trimmed string, v interface{ ValidateBlockMath(string) error }) string {
	if v != nil {
		if err := v.ValidateBlockMath(trimmed); err != nil {
			return "Syntax error: " + err.Error()
		}
	}
	braceDepth := 0
	unescapedDollars := 0
	var envStack []string
	n := len(trimmed)
	for i := 0; i < n; i++ {
		ch := trimmed[i]
		if ch == '\\' {
			if strings.HasPrefix(trimmed[i:], `\begin{`) {
				start := i + len(`\begin{`)
				end := strings.IndexByte(trimmed[start:], '}')
				if end < 0 {
					return "LaTeX syntax error: unterminated \\begin{...}"
				}
				env := strings.TrimSpace(trimmed[start : start+end])
				if env == "" {
					return "LaTeX syntax error: empty \\begin{} environment"
				}
				envStack = append(envStack, env)
				i = start + end
				continue
			}
			if strings.HasPrefix(trimmed[i:], `\end{`) {
				start := i + len(`\end{`)
				end := strings.IndexByte(trimmed[start:], '}')
				if end < 0 {
					return "LaTeX syntax error: unterminated \\end{...}"
				}
				env := strings.TrimSpace(trimmed[start : start+end])
				if len(envStack) == 0 {
					return "LaTeX syntax error: unexpected \\end{" + env + "}"
				}
				top := envStack[len(envStack)-1]
				envStack = envStack[:len(envStack)-1]
				if top != env {
					return fmt.Sprintf("LaTeX syntax error: expected \\end{%s}, got \\end{%s}", top, env)
				}
				i = start + end
				continue
			}
			// Skip escaped single character (e.g. \{, \}, \$, \\).
			i++
			continue
		}
		switch ch {
		case '{':
			braceDepth++
		case '}':
			braceDepth--
			if braceDepth < 0 {
				return "LaTeX syntax error: unmatched closing '}'"
			}
		case '$':
			unescapedDollars++
		}
	}
	if braceDepth > 0 {
		return "LaTeX syntax error: missing closing '}'"
	}
	if unescapedDollars > 0 {
		return "LaTeX syntax error: unexpected '$' delimiter inside equation"
	}
	if len(envStack) > 0 {
		return "LaTeX syntax error: missing \\end{" + envStack[len(envStack)-1] + "}"
	}
	return ""
}

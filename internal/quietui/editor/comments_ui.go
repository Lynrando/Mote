package editor

import (
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

type commentPopoverMode uint8

const (
	commentPopNone commentPopoverMode = iota
	commentPopCompose
	commentPopThread
)

type commentPopoverState struct {
	mode           commentPopoverMode
	blockID        string
	startRune      int
	endRune        int
	quoteText      string
	scope          string // "inline" | "block"
	threadID       string
	fromGutterPill bool
	anchorRect     ui.Rect
	draftText      string
	focusDraft     bool
	editingMsgID   string
	editingMsgText string
	focusEditMsg   bool
}

type inlineCommentSpanHit struct {
	threadID string
	active   bool
	startU16 int
	endU16   int
}

const commentPopoverWidth float32 = 340

func (e *BlockEditor) effectiveCommentThreads(props contracts.BlockEditorProps) []model.CommentThread {
	if len(props.CommentThreads) > 0 || e.deps.OnCreateComment != nil {
		return props.CommentThreads
	}
	return e.localComments
}

func (e *BlockEditor) isOpenCommentThread(threadID string, props contracts.BlockEditorProps) bool {
	tid := strings.TrimSpace(threadID)
	if tid == "" {
		return false
	}
	if props.OpenCommentThreads != nil {
		return props.OpenCommentThreads[tid]
	}
	for _, th := range e.effectiveCommentThreads(props) {
		if th.ID == tid {
			return th.IsOpen()
		}
	}
	return false
}

func (e *BlockEditor) findCommentThread(threadID string, props contracts.BlockEditorProps) (model.CommentThread, bool) {
	tid := strings.TrimSpace(threadID)
	if tid == "" {
		return model.CommentThread{}, false
	}
	for _, th := range e.effectiveCommentThreads(props) {
		if th.ID == tid && th.DeletedAt == nil {
			return th, true
		}
	}
	return model.CommentThread{}, false
}

func (e *BlockEditor) activeCommentThreadID(props contracts.BlockEditorProps) string {
	if e.commentPop.mode == commentPopThread && e.commentPop.threadID != "" {
		return e.commentPop.threadID
	}
	return strings.TrimSpace(props.ActiveCommentThreadID)
}

func (e *BlockEditor) notifyActiveComment(threadID string) {
	if e.deps.OnActiveCommentChange != nil {
		e.deps.OnActiveCommentChange(threadID)
	}
}

func (e *BlockEditor) closeCommentPopover() {
	wasThread := e.commentPop.threadID
	e.commentPop = commentPopoverState{}
	if wasThread != "" {
		e.notifyActiveComment("")
	}
	e.invalidate()
}

// commentStyleVersion computes a compact version int over current open comment IDs, active thread ID,
// and dark mode so richtext.EditorBase immediately refreshes span washes whenever comments change.
func (e *BlockEditor) commentStyleVersion(props contracts.BlockEditorProps) int {
	h := fnv.New32a()
	if theme.Dark() {
		_, _ = h.Write([]byte{1})
	} else {
		_, _ = h.Write([]byte{0})
	}
	_, _ = h.Write([]byte(e.activeCommentThreadID(props)))
	_, _ = h.Write([]byte{0})

	var openIDs []string
	if props.OpenCommentThreads != nil {
		openIDs = make([]string, 0, len(props.OpenCommentThreads))
		for id, open := range props.OpenCommentThreads {
			if open {
				openIDs = append(openIDs, id)
			}
		}
		sort.Strings(openIDs)
	} else {
		threads := e.effectiveCommentThreads(props)
		openIDs = make([]string, 0, len(threads))
		for _, th := range threads {
			if th.IsOpen() {
				openIDs = append(openIDs, th.ID)
			}
		}
		sort.Strings(openIDs)
	}
	for _, id := range openIDs {
		_, _ = h.Write([]byte(id))
		_, _ = h.Write([]byte{','})
	}
	return int(h.Sum32() & 0x3fffffff)
}

func hasAnyOpenCommentInlines(inlines []InlineNode, isOpen func(string) bool) bool {
	if isOpen == nil {
		return false
	}
	for _, in := range inlines {
		if in.Type != "text" {
			continue
		}
		for _, m := range in.Marks {
			if m.Type == "comment" {
				if tid := strings.TrimSpace(attrStr(m.Attrs, "threadId")); tid != "" && isOpen(tid) {
					return true
				}
			}
		}
	}
	return false
}

func collectDirectCommentMarkIDs(blk *BlockNode) []string {
	if blk == nil {
		return nil
	}
	var ids []string
	addID := func(tid string) {
		if tid == "" {
			return
		}
		for _, ex := range ids {
			if ex == tid {
				return
			}
		}
		ids = append(ids, tid)
	}
	scanInlines := func(inlines []InlineNode) {
		for _, in := range inlines {
			if in.Type != "text" {
				continue
			}
			for _, m := range in.Marks {
				if m.Type == "comment" {
					addID(strings.TrimSpace(attrStr(m.Attrs, "threadId")))
				}
			}
		}
	}
	scanInlines(blk.Inlines)
	// Single-paragraph listItem / taskItem / toggle summary delegates its gutter row to blk.
	if (blk.Type == "listItem" || blk.Type == "taskItem") && len(blk.Children) > 0 && blk.Children[0] != nil {
		scanInlines(blk.Children[0].Inlines)
	}
	if (blk.Type == "toggleBlock" || blk.Type == "toggleHeading") && len(blk.Children) > 0 && blk.Children[0] != nil {
		scanInlines(blk.Children[0].Inlines)
	}
	return ids
}

func (e *BlockEditor) openThreadsForBlock(blk *BlockNode, props contracts.BlockEditorProps) []model.CommentThread {
	if blk == nil {
		return nil
	}
	// Container blocks that delegate per-row rendering to child blocks do not duplicate child badges.
	switch blk.Type {
	case "bulletList", "orderedList", "taskList", "columnList", "column", "toggleHeadingContent", "toggleBlockContent":
		return nil
	}
	threads := e.effectiveCommentThreads(props)
	if len(threads) == 0 {
		return nil
	}
	markIDs := collectDirectCommentMarkIDs(blk)
	markSet := make(map[string]bool, len(markIDs))
	for _, id := range markIDs {
		markSet[id] = true
	}

	matchIDs := map[string]bool{blk.ID: true}
	if persistedID := strings.TrimSpace(blk.AttrString("id")); persistedID != "" {
		matchIDs[persistedID] = true
	}
	if (blk.Type == "listItem" || blk.Type == "taskItem" || blk.Type == "toggleBlock" || blk.Type == "toggleHeading") &&
		len(blk.Children) > 0 && blk.Children[0] != nil {
		matchIDs[blk.Children[0].ID] = true
		if pid := strings.TrimSpace(blk.Children[0].AttrString("id")); pid != "" {
			matchIDs[pid] = true
		}
	}

	var out []model.CommentThread
	seen := make(map[string]bool)
	for _, th := range threads {
		if !th.IsOpen() || th.Scope == model.CommentScopePage {
			continue
		}
		matched := markSet[th.ID] || (th.BlockID != "" && matchIDs[th.BlockID] && th.Scope == model.CommentScopeBlock) ||
			(th.BlockID != "" && matchIDs[th.BlockID] && len(markIDs) == 0 && !e.docContainsCommentMark(th.ID))
		if matched && !seen[th.ID] {
			seen[th.ID] = true
			out = append(out, th)
		}
	}
	return out
}

func (e *BlockEditor) docContainsCommentMark(threadID string) bool {
	if e.doc == nil || threadID == "" {
		return false
	}
	return blocksContainCommentMark(e.doc.Blocks, threadID)
}

func blocksContainCommentMark(blocks []*BlockNode, threadID string) bool {
	for _, b := range blocks {
		if b == nil {
			continue
		}
		for _, in := range b.Inlines {
			if in.Type != "text" {
				continue
			}
			for _, m := range in.Marks {
				if m.Type == "comment" && strings.TrimSpace(attrStr(m.Attrs, "threadId")) == threadID {
					return true
				}
			}
		}
		if blocksContainCommentMark(b.Children, threadID) {
			return true
		}
	}
	return false
}

func findBlockByCommentThread(blocks []*BlockNode, threadID, blockID string) *BlockNode {
	if blockID != "" {
		for _, b := range blocks {
			if b == nil {
				continue
			}
			if b.ID == blockID || strings.TrimSpace(b.AttrString("id")) == blockID {
				return b
			}
			if found := findBlockByCommentThread(b.Children, "", blockID); found != nil {
				return found
			}
		}
	}
	if threadID != "" {
		for _, b := range blocks {
			if b == nil {
				continue
			}
			for _, in := range b.Inlines {
				if in.Type != "text" {
					continue
				}
				for _, m := range in.Marks {
					if m.Type == "comment" && strings.TrimSpace(attrStr(m.Attrs, "threadId")) == threadID {
						return b
					}
				}
			}
			if found := findBlockByCommentThread(b.Children, threadID, ""); found != nil {
				return found
			}
		}
	}
	return nil
}

// ScrollToCommentThread scrolls smoothly to the block anchored by threadID/blockID, auto-expanding
// any collapsed Toggle ancestors, pulsing the block, and optionally opening the anchored thread popover.
func (e *BlockEditor) ScrollToCommentThread(threadID, blockID string, openPopover bool) {
	if e.doc == nil {
		return
	}
	target := findBlockByCommentThread(e.doc.Blocks, strings.TrimSpace(threadID), strings.TrimSpace(blockID))
	if target != nil {
		if loc, ok := e.doc.FindBlock(target.ID); ok {
			changed := false
			for _, anc := range loc.Ancestors {
				if (anc.Type == "toggleHeading" || anc.Type == "toggleBlock") && !anc.IsToggleOpen() {
					anc.SetToggleOpen(true)
					changed = true
				}
			}
			if changed && e.hasLastProps {
				e.emitChange(e.lastProps)
			}
		}
		e.scrollTargetBlockID = target.ID
		e.pulseBlockID = target.ID
		e.pulseStart = e.now()
	}
	if threadID != "" {
		e.notifyActiveComment(threadID)
		if openPopover {
			anchor := e.commentSpanRects[threadID]
			blkID := blockID
			if target != nil {
				blkID = target.ID
			}
			e.openCommentThreadPopover(threadID, blkID, anchor)
		}
	}
	e.invalidate()
}

// OpenSelectionOrBlockComment opens the floating Comment Composer for the active inline text selection
// (or anchored to the focused/selected block when selection is empty).
func (e *BlockEditor) OpenSelectionOrBlockComment(props contracts.BlockEditorProps) bool {
	if props.ReadOnly || e.doc == nil {
		return false
	}
	if e.focusedBlockID != "" {
		if loc, ok := e.doc.FindBlock(e.focusedBlockID); ok && loc.Block != nil {
			if st, hasSt := e.richStates[loc.Block.ID]; hasSt && st != nil && st.doc != nil {
				a, z := st.doc.Selection()
				if a != z {
					e.openInlineCommentComposer(loc.Block, loc, st, props)
					return true
				}
			}
			anchor := e.caretAnchorRect(64, 120)
			e.openBlockCommentComposer(loc.Block.ID, anchor)
			return true
		}
	}
	if e.selectedBlockID != "" {
		if loc, ok := e.doc.FindBlock(e.selectedBlockID); ok && loc.Block != nil {
			e.openBlockCommentComposer(loc.Block.ID, ui.Rect{X: 120, Y: 140, W: 160, H: 26})
			return true
		}
	}
	if len(e.doc.Blocks) > 0 && e.doc.Blocks[0] != nil {
		e.openBlockCommentComposer(e.doc.Blocks[0].ID, ui.Rect{X: 120, Y: 140, W: 160, H: 26})
		return true
	}
	return false
}

func (e *BlockEditor) handleCommentShortcutInBlock(blk *BlockNode, loc *BlockLocation, st *blockRichState, props contracts.BlockEditorProps) {
	if props.ReadOnly || blk == nil {
		return
	}
	if st != nil && st.doc != nil {
		a, z := st.doc.Selection()
		if a != z {
			e.openInlineCommentComposer(blk, loc, st, props)
			return
		}
	}
	e.openBlockCommentComposer(blk.ID, e.caretAnchorRect(64, 120))
}

func (e *BlockEditor) openInlineCommentComposer(blk *BlockNode, loc *BlockLocation, st *blockRichState, props contracts.BlockEditorProps) {
	if blk == nil || st == nil || st.doc == nil {
		return
	}
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	if lo >= hi {
		e.openBlockCommentComposer(blk.ID, e.caretAnchorRect(64, 120))
		return
	}
	runes := []rune(st.doc.Text().String())
	lo = clampInt(lo, 0, len(runes))
	hi = clampInt(hi, lo, len(runes))
	quote := string(runes[lo:hi])

	selTopY, selBottomY, selCenterX := e.selectionAnchorBounds(blk, loc, st, props)
	anchor := ui.Rect{
		X: max(16, selCenterX-80),
		Y: selTopY,
		W: 160,
		H: max(20, selBottomY-selTopY),
	}

	e.closeInlineMenus()
	e.toolbarDropdown = tbDropNone
	e.blockMenuID = ""
	e.blockMenuSubTurn = false
	e.commentPop = commentPopoverState{
		mode:       commentPopCompose,
		blockID:    blk.ID,
		startRune:  lo,
		endRune:    hi,
		quoteText:  quote,
		scope:      model.CommentScopeInline,
		anchorRect: anchor,
		draftText:  "",
		focusDraft: true,
	}
	e.invalidate()
}

func (e *BlockEditor) openBlockCommentComposer(blockID string, anchor ui.Rect) {
	if blockID == "" {
		return
	}
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.caretAnchorRect(64, 120)
	}
	e.closeInlineMenus()
	e.toolbarDropdown = tbDropNone
	e.blockMenuID = ""
	e.blockMenuSubTurn = false
	e.commentPop = commentPopoverState{
		mode:       commentPopCompose,
		blockID:    blockID,
		scope:      model.CommentScopeBlock,
		anchorRect: anchor,
		draftText:  "",
		focusDraft: true,
	}
	e.invalidate()
}

func (e *BlockEditor) openCommentThreadPopover(threadID, blockID string, anchor ui.Rect) {
	tid := strings.TrimSpace(threadID)
	if tid == "" {
		return
	}
	if (anchor.W == 0 && anchor.H == 0) && e.commentSpanRects != nil {
		if r, ok := e.commentSpanRects[tid]; ok {
			anchor = r
		}
	}
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.caretAnchorRect(80, 120)
	}
	e.closeInlineMenus()
	e.toolbarDropdown = tbDropNone
	e.blockMenuID = ""
	e.blockMenuSubTurn = false
	e.commentPop = commentPopoverState{
		mode:       commentPopThread,
		blockID:    blockID,
		threadID:   tid,
		anchorRect: anchor,
		draftText:  "",
		focusDraft: false,
	}
	e.notifyActiveComment(tid)
	e.invalidate()
}

// --- Inline Underline Layout, Drawing & Click Hit-Testing ---

func (e *BlockEditor) buildInlineCommentLayout(
	st *blockRichState,
	font ui.Font,
	width float32,
	props contracts.BlockEditorProps,
) (*ui.TextLayout, []inlineCommentSpanHit) {
	if st == nil || width <= 0 {
		return nil, nil
	}
	activeTID := e.activeCommentThreadID(props)
	var (
		spans    []ui.Span
		hits     []inlineCommentSpanHit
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
				StyleCommentSpan(r.Attributes.Tag, &sp, func(tid string) bool {
					return e.isOpenCommentThread(tid, props)
				}, activeTID)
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
			if u16Len > 0 {
				var chosenOpenTID string
				isActive := false
				for _, tid := range ParseCommentTagIDs(r.Attributes.Tag) {
					if e.isOpenCommentThread(tid, props) {
						if chosenOpenTID == "" {
							chosenOpenTID = tid
						}
						if activeTID != "" && tid == activeTID {
							chosenOpenTID = tid
							isActive = true
						}
					}
				}
				if chosenOpenTID != "" {
					hits = append(hits, inlineCommentSpanHit{
						threadID: chosenOpenTID,
						active:   isActive,
						startU16: u16Pos,
						endU16:   u16Pos + u16Len,
					})
				}
			}
			spans = append(spans, sp)
			u16Pos += u16Len
		}
	}
	if len(hits) == 0 {
		return nil, nil
	}
	return ui.ShapeRichTextWith(spans, font, ui.TextShape{Width: width}), hits
}

func (e *BlockEditor) drawInlineCommentUnderlines(
	pt *ui.Painter,
	r ui.Rect,
	st *blockRichState,
	font ui.Font,
	props contracts.BlockEditorProps,
) {
	if r.W <= 0 {
		return
	}
	tl, hits := e.buildInlineCommentLayout(st, font, r.W, props)
	if tl == nil || len(hits) == 0 {
		return
	}
	recorded := make(map[string]bool, len(hits))
	for _, h := range hits {
		col := CommentAmberUnderlineColor(h.active)
		rects := tl.SelectionRects(ui.TextInputRange{Start: h.startU16, End: h.endU16})
		for _, lr := range rects {
			if lr.W <= 0 {
				continue
			}
			pt.Fill(ui.Rect{
				X: r.X + lr.X,
				Y: r.Y + lr.Y + max(0, lr.H-1.5),
				W: lr.W,
				H: 1.5,
			}, col, 0.75)
			if !recorded[h.threadID] && e.commentSpanRects != nil {
				recorded[h.threadID] = true
				e.commentSpanRects[h.threadID] = ui.Rect{
					X: r.X + lr.X,
					Y: r.Y + lr.Y,
					W: lr.W,
					H: max(18, lr.H),
				}
			}
		}
	}
}

func (e *BlockEditor) checkInlineCommentClick(
	blk *BlockNode,
	st *blockRichState,
	ed ui.Element,
	font ui.Font,
	ev ui.InputEvent,
	props contracts.BlockEditorProps,
) {
	if ev.Kind != ui.InputPointerDown || ev.Button != 0 || blk == nil || st == nil {
		return
	}
	px, py, ok := ed.PointerPosition()
	bounds := ed.Bounds()
	if !ok || bounds.W <= 0 {
		return
	}
	tl, hits := e.buildInlineCommentLayout(st, font, bounds.W, props)
	if tl == nil || len(hits) == 0 {
		return
	}
	for _, h := range hits {
		for _, lr := range tl.SelectionRects(ui.TextInputRange{Start: h.startU16, End: h.endU16}) {
			if px >= lr.X-2 && px <= lr.X+lr.W+2 && py >= lr.Y-2 && py <= lr.Y+lr.H+2 {
				winRect := ui.Rect{
					X: bounds.X + lr.X,
					Y: bounds.Y + lr.Y,
					W: max(16, lr.W),
					H: max(18, lr.H),
				}
				e.openCommentThreadPopover(h.threadID, blk.ID, winRect)
				return
			}
		}
	}
}

// --- Right-Margin Quiet Block Comment Indicator (0.0pt text reflow) ---

func (e *BlockEditor) renderBlockCommentGutterPill(
	c *ui.Context,
	blk *BlockNode,
	props contracts.BlockEditorProps,
	topM float32,
	depth int,
	inCol bool,
) {
	if props.Compact || blk == nil {
		return
	}
	openThreads := e.openThreadsForBlock(blk, props)
	if len(openThreads) == 0 {
		return
	}

	firstThread := openThreads[0]
	activeID := e.activeCommentThreadID(props)
	isActive := false
	for _, th := range openThreads {
		if activeID != "" && th.ID == activeID {
			isActive = true
			firstThread = th
			break
		}
	}

	rightOff := float32(-42)
	if props.SidePeek || props.ReadOnly || inCol || depth > 0 || strings.EqualFold(strings.TrimSpace(props.PageWidth), "full") {
		rightOff = 4
	}

	var pillEl ui.Element
	pillEl = ui.ButtonBase(c.Key("blk-comment-pill-" + blk.ID)).
		Absolute().
		Right(rightOff).
		Top(topM).
		Height(22).
		Padding(0, 6).
		Radius(design.RadiusPill).
		Row().
		Gap(3).
		AlignItems(ui.Center).
		FocusRing(false).
		KeepFocus().
		Cursor(ui.CursorPointer).
		Label(fmt.Sprintf("Block comments (%d)", len(openThreads))).
		Tooltip("View comments").
		OnClick(func() {
			rect := pillEl.Bounds()
			e.openCommentThreadPopover(firstThread.ID, blk.ID, rect)
			e.commentPop.fromGutterPill = true
		})

	fg := design.ColorMutedForeground()
	if isActive {
		pillEl.Background(CommentAmberWashColor(true))
		fg = design.ColorForeground()
	} else if pillEl.Hovered() {
		pillEl.Background(design.ColorWashHover())
		fg = design.ColorForeground()
	}

	pillEl.Children(func() {
		design.Icon(c, "message-square", 12, fg)
		ui.Text(c, strconv.Itoa(len(openThreads))).
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(11.5).
			FontWeight(500).
			TextColor(fg)
	})
}

// --- Comment Mutations from Editor ---

func (e *BlockEditor) submitCommentComposer(props contracts.BlockEditorProps) {
	body := strings.TrimSpace(e.commentPop.draftText)
	if body == "" {
		return
	}
	blkID := e.commentPop.blockID
	scope := e.commentPop.scope
	quote := e.commentPop.quoteText
	lo := e.commentPop.startRune
	hi := e.commentPop.endRune
	if scope == "" {
		if quote != "" {
			scope = model.CommentScopeInline
		} else {
			scope = model.CommentScopeBlock
		}
	}

	threadID := model.NewUUIDv7()
	persistedBlockID := blkID

	// 1. Attach inline `comment` mark (or persist block id attr for block-level comment) onto AST first!
	if loc, ok := e.doc.FindBlock(blkID); ok && loc.Block != nil {
		blk := loc.Block
		e.mutateStructural(props, func() bool {
			if scope == model.CommentScopeInline && hi > lo {
				st := e.getOrSyncRichState(blk)
				textLen := st.doc.Text().Len()
				s := clampInt(lo, 0, textLen)
				en := clampInt(hi, s, textLen)
				if en > s {
					st.doc.Edit(func(ed *richtext.Edit) {
						ed.Format(s, en, func(at *richtext.Attributes) {
							at.Tag = appendCommentTag(at.Tag, threadID)
						})
						ed.Select(en, en)
					})
					blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
					st.syncedVer = st.doc.Version()
					return true
				}
			}
			if strings.TrimSpace(blk.AttrString("id")) == "" {
				blk.SetAttr("id", blk.ID)
			}
			persistedBlockID = blk.AttrString("id")
			if persistedBlockID == "" {
				persistedBlockID = blk.ID
			}
			return true
		})
	}

	// 2. Persist thread via host NoteOps callback (or local in-memory fallback for standalone editor tests).
	in := noteops.CreateCommentInput{
		ID:      threadID,
		NoteID:  e.noteID,
		Body:    body,
		Scope:   scope,
		BlockID: persistedBlockID,
		Quote:   quote,
	}
	if e.deps.OnCreateComment != nil {
		created, err := e.deps.OnCreateComment(e.noteID, in)
		if err != nil {
			return
		}
		if created != nil {
			threadID = created.ID
		}
	} else {
		nowMs := e.now().UnixMilli()
		e.localComments = append(e.localComments, model.CommentThread{
			ID:        threadID,
			ShortID:   threadID[:min(8, len(threadID))],
			NoteID:    e.noteID,
			Scope:     scope,
			BlockID:   persistedBlockID,
			QuoteText: quote,
			CreatedAt: nowMs,
			UpdatedAt: nowMs,
			Messages: []model.CommentMessage{{
				ID:        model.NewUUIDv7(),
				ThreadID:  threadID,
				Author:    "You",
				Body:      body,
				CreatedAt: nowMs,
				UpdatedAt: nowMs,
			}},
		})
	}

	e.commentPop = commentPopoverState{
		mode:       commentPopThread,
		blockID:    blkID,
		threadID:   threadID,
		quoteText:  quote,
		scope:      scope,
		anchorRect: e.commentPop.anchorRect,
		draftText:  "",
	}
	e.notifyActiveComment(threadID)
	e.invalidate()
}

func (e *BlockEditor) submitCommentReply(threadID string, props contracts.BlockEditorProps) {
	body := strings.TrimSpace(e.commentPop.draftText)
	if body == "" || threadID == "" {
		return
	}
	if e.deps.OnReplyComment != nil {
		if _, err := e.deps.OnReplyComment(threadID, body); err != nil {
			return
		}
	} else {
		nowMs := e.now().UnixMilli()
		for i := range e.localComments {
			if e.localComments[i].ID == threadID {
				e.localComments[i].Messages = append(e.localComments[i].Messages, model.CommentMessage{
					ID:        model.NewUUIDv7(),
					ThreadID:  threadID,
					Author:    "You",
					Body:      body,
					CreatedAt: nowMs,
					UpdatedAt: nowMs,
				})
				e.localComments[i].UpdatedAt = nowMs
				break
			}
		}
	}
	e.commentPop.draftText = ""
	e.invalidate()
}

func (e *BlockEditor) saveEditedCommentMessage(msgID string) {
	body := strings.TrimSpace(e.commentPop.editingMsgText)
	if body == "" || msgID == "" {
		return
	}
	if e.deps.OnEditCommentMessage != nil {
		_, _ = e.deps.OnEditCommentMessage(msgID, body)
	} else {
		nowMs := e.now().UnixMilli()
		for i := range e.localComments {
			for j := range e.localComments[i].Messages {
				if e.localComments[i].Messages[j].ID == msgID {
					e.localComments[i].Messages[j].Body = body
					e.localComments[i].Messages[j].UpdatedAt = nowMs
					e.localComments[i].UpdatedAt = nowMs
				}
			}
		}
	}
	e.commentPop.editingMsgID = ""
	e.commentPop.editingMsgText = ""
	e.invalidate()
}

func (e *BlockEditor) resolveCommentThreadFromPopover(threadID string, resolved bool) {
	if threadID == "" {
		return
	}
	if e.deps.OnResolveComment != nil {
		_, _ = e.deps.OnResolveComment(threadID, resolved)
	} else {
		nowMs := e.now().UnixMilli()
		for i := range e.localComments {
			if e.localComments[i].ID == threadID {
				if resolved {
					e.localComments[i].Resolved = true
					e.localComments[i].ResolvedAt = &nowMs
					e.localComments[i].ResolvedBy = "You"
				} else {
					e.localComments[i].Resolved = false
					e.localComments[i].ResolvedAt = nil
					e.localComments[i].ResolvedBy = ""
				}
				e.localComments[i].UpdatedAt = nowMs
			}
		}
	}
	if resolved {
		e.closeCommentPopover()
	} else {
		e.invalidate()
	}
}

func (e *BlockEditor) deleteCommentFromPopover(id string, closesThread bool) {
	if id == "" {
		return
	}
	if e.deps.OnDeleteComment != nil {
		_ = e.deps.OnDeleteComment(id)
	} else {
		nowMs := e.now().UnixMilli()
		for i := range e.localComments {
			if e.localComments[i].ID == id {
				e.localComments[i].DeletedAt = &nowMs
				closesThread = true
				break
			}
			msgs := e.localComments[i].Messages
			for j := range msgs {
				if msgs[j].ID == id {
					if j == 0 || len(msgs) <= 1 {
						e.localComments[i].DeletedAt = &nowMs
						closesThread = true
					} else {
						e.localComments[i].Messages = append(msgs[:j], msgs[j+1:]...)
					}
					break
				}
			}
		}
	}
	if closesThread {
		e.closeCommentPopover()
	} else {
		e.invalidate()
	}
}

// --- Anchored Comment Thread Popover & Composer Renderer ---

func (e *BlockEditor) renderCommentPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.commentPop.mode == commentPopNone {
		return
	}

	var (
		thread         model.CommentThread
		hasTh          bool
		siblingThreads []model.CommentThread
		siblingIdx     = -1
		quote          = e.commentPop.quoteText
		isView         = e.commentPop.mode == commentPopThread
	)
	if isView {
		thread, hasTh = e.findCommentThread(e.commentPop.threadID, props)
		if !hasTh || thread.Resolved {
			e.closeCommentPopover()
			return
		}
		quote = thread.QuoteText
		if !e.commentPop.fromGutterPill {
			if r, ok := e.commentSpanRects[thread.ID]; ok && (r.W > 0 || r.H > 0) {
				e.commentPop.anchorRect = r
			}
		}
		if e.commentPop.blockID != "" && e.doc != nil {
			if blkLoc, okBlk := e.doc.FindBlock(e.commentPop.blockID); okBlk && blkLoc.Block != nil {
				siblingThreads = e.openThreadsForBlock(blkLoc.Block, props)
				for i, st := range siblingThreads {
					if st.ID == thread.ID {
						siblingIdx = i
						break
					}
				}
			}
		}
	}

	hasModifiedEdit := false
	if isView && e.commentPop.editingMsgID != "" {
		for _, m := range thread.Messages {
			if m.ID == e.commentPop.editingMsgID {
				hasModifiedEdit = strings.TrimSpace(e.commentPop.editingMsgText) != strings.TrimSpace(m.Body)
				break
			}
		}
	}

	anchor := e.commentPop.anchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.caretAnchorRect(80, 120)
	}

	estH := float32(120)
	if quote != "" {
		estH += 34
	}
	if isView {
		estH += 36 + float32(len(thread.Messages))*58
	}

	ui.Overlay(c, func() {
		left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, commentPopoverWidth, estH, 420)
		pop := design.NewPopover("comment-thread-popover").
			Width(commentPopoverWidth).
			Fit(fitH).
			OnClickOutside(func() {
				if !hasModifiedEdit {
					e.closeCommentPopover()
				}
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).Key("comment-pop-col").FillWidth().Children(func() {
					// 1. Thread Header with multi-thread switcher (when >1 thread on block), ✓ Resolve & Trash Delete actions
					if isView {
						ui.Row(c).Key("comment-pop-hdr").
							FillWidth().
							Padding(8, 10, 6, 12).
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							BorderWidth(0, 0, 0.5, 0).
							BorderColor(design.ColorBorder()).
							Children(func() {
								if len(siblingThreads) > 1 && siblingIdx >= 0 {
									ui.Row(c).Key("comment-pop-switcher").Gap(4).AlignItems(ui.Center).Children(func() {
										ui.Text(c, fmt.Sprintf("%d / %d", siblingIdx+1, len(siblingThreads))).
											SingleLine().
											Font(theme.MonoFamily()).
											FontSize(11.5).
											FontWeight(600).
											TextColor(design.ColorForeground())
										switchThread := func(delta int) {
											n := len(siblingThreads)
											next := siblingThreads[((siblingIdx+delta)%n+n)%n]
											e.commentPop.threadID = next.ID
											e.commentPop.draftText = ""
											e.commentPop.editingMsgID = ""
											e.commentPop.editingMsgText = ""
											e.notifyActiveComment(next.ID)
											e.invalidate()
										}
										design.GhostButton("comment-pop-prev-thread").
											Size(design.ButtonXs).
											Icon("chevron-left").
											Tooltip("Previous thread").
											KeepFocus().
											OnClick(func() { switchThread(-1) }).
											Render(c).
											Label("Previous thread")
										design.GhostButton("comment-pop-next-thread").
											Size(design.ButtonXs).
											Icon("chevron-right").
											Tooltip("Next thread").
											KeepFocus().
											OnClick(func() { switchThread(+1) }).
											Render(c).
											Label("Next thread")
									})
								} else {
									hdrLabel := "Comment"
									if len(thread.Messages) > 1 {
										hdrLabel = fmt.Sprintf("%d comments", len(thread.Messages))
									}
									ui.Text(c, hdrLabel).
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(12).
										FontWeight(600).
										TextColor(design.ColorMutedForeground())
								}

								ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
									if !props.ReadOnly {
										design.GhostButton("comment-pop-resolve").
											Size(design.ButtonXs).
											Icon("check").
											Tooltip("Resolve").
											OnClick(func() {
												e.resolveCommentThreadFromPopover(thread.ID, true)
											}).
											Render(c).
											Label("Resolve")

										design.GhostButton("comment-pop-delete").
											Size(design.ButtonXs).
											Icon("bin").
											Tooltip("Delete comment thread").
											OnClick(func() {
												e.deleteCommentFromPopover(thread.ID, true)
											}).
											Render(c).
											Label("Delete thread")
									}
								})
							})
					}

					// 2. Quoted text snippet with 2.5pt warm amber vertical bar
					if strings.TrimSpace(quote) != "" {
						ui.Row(c).Key("comment-pop-quote").
							FillWidth().
							Padding(8, 12, 4, 12).
							Gap(8).
							AlignItems(ui.Stretch).
							Children(func() {
								ui.Box(c).
									Width(2.5).
									Radius(1.25).
									Shrink(0).
									Background(theme.Hex(0xEAB308))
								ui.Text(c, truncateCommentQuote(quote, 80)).
									MaxLines(2).
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(12).
									FixedLineHeight(17).
									TextColor(design.ColorMutedForeground())
							})
					}

					// 3. Thread messages
					if isView && len(thread.Messages) > 0 {
						ui.Column(c).Key("comment-pop-msgs").
							FillWidth().
							Padding(6, 12, 6, 12).
							Gap(10).
							Children(func() {
								now := e.now()
								for idx, msg := range thread.Messages {
									m := msg
									isFirst := idx == 0 || len(thread.Messages) == 1
									e.renderPopoverCommentMessage(c, m, isFirst, now, props.ReadOnly)
								}
							})
					}

					// 4. Bottom borderless composer / reply row + 26x26 Brand Accent blue submit button
					if !props.ReadOnly {
						placeholder := "Add a comment…"
						submitFn := func() { e.submitCommentComposer(props) }
						if isView {
							placeholder = "Reply…"
							tid := thread.ID
							submitFn = func() { e.submitCommentReply(tid, props) }
						}

						ui.Row(c).Key("comment-pop-composer").
							FillWidth().
							Padding(8, 10, 10, 12).
							Gap(8).
							AlignItems(ui.End).
							BorderWidth(boolToBorderTop(isView), 0, 0, 0).
							BorderColor(design.ColorBorder()).
							Children(func() {
								lineCount := max(1, min(4, strings.Count(e.commentPop.draftText, "\n")+1))
								taH := float32(22 + (lineCount-1)*18)
								ui.Box(c).Grow(1).MinWidth(0).Children(func() {
									ta := ui.TextAreaBase(c.Key("comment-pop-input:textarea"), &e.commentPop.draftText).
										FillWidth().
										Height(taH).
										Font(theme.UIFamily()).
										FontSize(13.5).
										FixedLineHeight(19).
										TextColor(design.ColorForeground()).
										Placeholder(placeholder).
										PlaceholderColor(design.ColorPlaceholder()).
										CaretColor(theme.Caret()).
										SelectionColor(theme.Selection()).
										FocusRing(false).
										Label(placeholder).
										OnTextKey(func(k ui.TextKey) bool {
											if k.Key == ui.KeyEscape {
												e.closeCommentPopover()
												return true
											}
											if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
												e.commentPop.draftText = k.Text()
												if strings.TrimSpace(e.commentPop.draftText) != "" {
													submitFn()
												}
												return true
											}
											return false
										})
									if e.commentPop.focusDraft {
										ta.Focus()
										e.commentPop.focusDraft = false
									}
								})

								canSubmit := strings.TrimSpace(e.commentPop.draftText) != ""
								renderCommentSubmitBtn(c, "comment-pop-submit", canSubmit, submitFn)
							})
					}
				})
			})
		pop.Border(1, design.ColorBorder()).Absolute().Left(left).Top(top)
		e.trackOverlay(pop)
	})
}

func (e *BlockEditor) renderPopoverCommentMessage(
	c *ui.Context,
	m model.CommentMessage,
	closesThreadOnDelete bool,
	now time.Time,
	readOnly bool,
) {
	msgBox := ui.Column(c).Key("cmsg-" + m.ID).FillWidth().Gap(4)
	hovered := msgBox.Hovered()
	msgBox.Children(func() {
		// Fixed 24pt header height + reserved right action slot ensures 0pt vertical/horizontal jitter on hover.
		ui.Row(c).FillWidth().Height(24).AlignItems(ui.Center).Gap(7).Children(func() {
			renderAuthorAvatar(c, m.Author, 22)
			ui.Text(c, authorOrDefault(m.Author)).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(12.5).
				FontWeight(600).
				TextColor(design.ColorForeground())
			ui.Text(c, formatCommentRelTime(m.CreatedAt, now)).
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(11.5).
				TextColor(design.ColorMutedForeground())

			if !readOnly {
				ui.Row(c).Height(24).MinWidth(50).Justify(ui.End).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
					if hovered || e.commentPop.editingMsgID == m.ID {
						design.GhostButton("cmsg-edit-" + m.ID).
							Size(design.ButtonXs).
							Icon("pencil").
							Tooltip("Edit comment").
							OnClick(func() {
								e.commentPop.editingMsgID = m.ID
								e.commentPop.editingMsgText = m.Body
								e.commentPop.focusEditMsg = true
								e.invalidate()
							}).
							Render(c).
							Label("Edit comment")

						design.GhostButton("cmsg-del-" + m.ID).
							Size(design.ButtonXs).
							Icon("bin").
							Tooltip("Delete comment").
							OnClick(func() {
								e.deleteCommentFromPopover(m.ID, closesThreadOnDelete)
							}).
							Render(c).
							Label("Delete comment")
					}
				})
			}
		})

		if e.commentPop.editingMsgID == m.ID {
			editCol := ui.Column(c).Key("cmsg-edit-box-"+m.ID).FillWidth().Padding(2, 0, 0, 29).Gap(6)
			var editBlur bool
			editLines := max(2, min(6, strings.Count(e.commentPop.editingMsgText, "\n")+1))
			editH := float32(max(44, 12+editLines*18))
			editCol.Children(func() {
				ta := ui.TextAreaBase(c.Key("cmsg-edit-ta-"+m.ID), &e.commentPop.editingMsgText).
					FillWidth().
					Height(editH).
					Padding(4, 6).
					Radius(6).
					Background(design.ColorField()).
					Border(1, design.ColorRing()).
					Font(theme.UIFamily()).
					FontSize(13).
					FixedLineHeight(18).
					TextColor(design.ColorForeground()).
					CaretColor(theme.Caret()).
					SelectionColor(theme.Selection()).
					FocusRing(false).
					Label("Edit comment text").
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEscape {
							e.commentPop.editingMsgID = ""
							e.commentPop.editingMsgText = ""
							e.invalidate()
							return true
						}
						if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
							e.commentPop.editingMsgText = k.Text()
							e.saveEditedCommentMessage(m.ID)
							return true
						}
						return false
					})
				if e.commentPop.focusEditMsg {
					ta.Focus()
					e.commentPop.focusEditMsg = false
				}
				if ta.FocusLeft() {
					editBlur = true
				}
				ui.Row(c).Gap(6).Justify(ui.End).FillWidth().Children(func() {
					design.GhostButton("cmsg-edit-cancel-" + m.ID).
						Size(design.ButtonXs).
						Label("Cancel").
						OnClick(func() {
							e.commentPop.editingMsgID = ""
							e.commentPop.editingMsgText = ""
							e.invalidate()
						}).
						Render(c)
					design.PrimaryButton("cmsg-edit-save-" + m.ID).
						Size(design.ButtonXs).
						Label("Save").
						OnClick(func() {
							e.saveEditedCommentMessage(m.ID)
						}).
						Render(c)
				})
			})
			// Preserve modified edits on accidental outside click; only auto-dismiss if unchanged.
			unchanged := strings.TrimSpace(e.commentPop.editingMsgText) == strings.TrimSpace(m.Body)
			if unchanged && (editCol.PressedOutside() || editBlur) {
				e.commentPop.editingMsgID = ""
				e.commentPop.editingMsgText = ""
				e.invalidate()
			}
		} else {
			ui.Box(c).FillWidth().Padding(0, 0, 0, 29).Children(func() {
				ui.Text(c, m.Body).
					Font(theme.UIFamily()).
					FontSize(13.5).
					FixedLineHeight(19).
					TextColor(design.ColorForeground())
			})
		}
	})
}

func renderAuthorAvatar(c *ui.Context, author string, size float32) {
	initial := authorInitial(author)
	ui.Box(c).
		Size(size, size).
		Radius(size / 2).
		Background(design.ColorBrandAccentSoft()).
		Center().
		Shrink(0).
		Children(func() {
			ui.Text(c, initial).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(max(10, size*0.50)).
				FontWeight(600).
				TextColor(design.ColorBrandAccent())
		})
}

func renderCommentSubmitBtn(c *ui.Context, key string, enabled bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(26, 26).
		Radius(13).
		Center().
		Shrink(0).
		FocusRing(false).
		Label("Send comment").
		Tooltip("Send (Enter)")
	if enabled {
		btn.Background(design.ColorBrandAccent()).
			Cursor(ui.CursorPointer).
			OnClick(onClick)
	} else {
		btn.Background(design.ColorMuted()).
			Disabled(true)
	}
	iconCol := ui.RGB(255, 255, 255)
	if !enabled {
		iconCol = design.ColorMutedForeground()
	}
	btn.Children(func() {
		design.Icon(c, "arrow-up", 13.5, iconCol)
	})
}

func authorOrDefault(author string) string {
	a := strings.TrimSpace(author)
	if a == "" {
		return "You"
	}
	return a
}

func authorInitial(author string) string {
	a := authorOrDefault(author)
	for _, r := range a {
		if !unicode.IsSpace(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return "Y"
}

func truncateCommentQuote(s string, maxRunes int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(clean) <= maxRunes {
		return clean
	}
	rs := []rune(clean)
	return string(rs[:maxRunes-1]) + "…"
}

func formatCommentRelTime(ms int64, now time.Time) string {
	if ms <= 0 {
		return "Just now"
	}
	diff := now.Sub(time.UnixMilli(ms))
	if diff < 0 {
		diff = 0
	}
	switch {
	case diff < time.Minute:
		return "Just now"
	case diff < time.Hour:
		return fmt.Sprintf("%dm ago", int(diff.Minutes()))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(diff.Hours()))
	case diff < 48*time.Hour:
		return "Yesterday"
	case diff < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(diff.Hours()/24))
	default:
		return time.UnixMilli(ms).Format("2006-01-02")
	}
}

func boolToBorderTop(on bool) float32 {
	if on {
		return 0.5
	}
	return 0
}

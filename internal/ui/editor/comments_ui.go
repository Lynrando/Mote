package editor

import (
	"fmt"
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
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

type commentPopoverMode uint8

const (
	commentPopNone commentPopoverMode = iota
	commentPopCompose
	commentPopThread
)

type commentPopoverState struct {
	mode                  commentPopoverMode
	blockID               string
	startRune             int
	endRune               int
	quoteText             string
	scope                 string // "inline" | "block"
	threadID              string
	fromGutterPill        bool
	anchorRect            ui.Rect
	anchorBlockOffsetY    float32
	draftText             string
	focusDraft            bool
	editingMsgID          string
	editingMsgText        string
	focusEditMsg          bool
	marginFocusedThreadID string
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
	if e.frameCommentIndexReady {
		return e.frameOpenCommentSet[tid]
	}
	if props.OpenCommentThreads != nil {
		if !props.OpenCommentThreads[tid] {
			return false
		}
		for _, th := range e.effectiveCommentThreads(props) {
			if th.ID == tid {
				return th.DeletedAt == nil && !th.Resolved
			}
		}
		return true
	}
	for _, th := range e.effectiveCommentThreads(props) {
		if th.ID == tid {
			return th.DeletedAt == nil && !th.Resolved
		}
	}
	return false
}

func docContainsBlockID(blocks []*BlockNode, targetID string) bool {
	if targetID == "" {
		return false
	}
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if b.ID == targetID || strings.TrimSpace(b.AttrString("id")) == targetID {
			return true
		}
		if len(b.Children) > 0 && docContainsBlockID(b.Children, targetID) {
			return true
		}
	}
	return false
}

func blockHasAnyCommentMark(blk *BlockNode) bool {
	if blk == nil {
		return false
	}
	for _, in := range blk.Inlines {
		if in.Type != "text" || len(in.Marks) == 0 {
			continue
		}
		for _, m := range in.Marks {
			if m.Type == "comment" {
				return true
			}
		}
	}
	return false
}

func collectCommentAnchorsAndBlockIDs(blocks []*BlockNode, marks map[string]string, blockIDs map[string]bool) {
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if b.ID != "" {
			blockIDs[b.ID] = true
		}
		if pid := strings.TrimSpace(b.AttrString("id")); pid != "" {
			blockIDs[pid] = true
		}
		for _, in := range b.Inlines {
			if in.Type != "text" || len(in.Marks) == 0 {
				continue
			}
			for _, m := range in.Marks {
				if m.Type == "comment" {
					if tid := strings.TrimSpace(attrStr(m.Attrs, "threadId")); tid != "" {
						if _, exists := marks[tid]; !exists {
							marks[tid] = b.ID
						}
					}
				}
			}
		}
		if len(b.Children) > 0 {
			collectCommentAnchorsAndBlockIDs(b.Children, marks, blockIDs)
		}
	}
}

const (
	commentFNVOffset64 uint64 = 14695981039346656037
	commentFNVPrime64  uint64 = 1099511628211
)

func commentHashByte(h uint64, b byte) uint64 {
	return (h ^ uint64(b)) * commentFNVPrime64
}

func commentHashStr(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * commentFNVPrime64
	}
	return (h ^ 0xff) * commentFNVPrime64
}

func commentHashInt64(h uint64, v int64) uint64 {
	u := uint64(v)
	for i := 0; i < 8; i++ {
		h = (h ^ (u & 0xff)) * commentFNVPrime64
		u >>= 8
	}
	return h
}

func digestCommentThreads(threads []model.CommentThread) uint64 {
	h := commentFNVOffset64
	h = commentHashInt64(h, int64(len(threads)))
	for i := range threads {
		th := &threads[i]
		h = commentHashStr(h, th.ID)
		h = commentHashStr(h, string(th.Scope))
		h = commentHashStr(h, th.BlockID)
		h = commentHashStr(h, th.QuoteText)
		if th.Resolved {
			h = commentHashByte(h, 1)
		} else {
			h = commentHashByte(h, 0)
		}
		h = commentHashStr(h, th.ResolvedBy)
		if th.DeletedAt != nil {
			h = commentHashByte(h, 1)
			h = commentHashInt64(h, *th.DeletedAt)
		} else {
			h = commentHashByte(h, 0)
		}
		if th.ResolvedAt != nil {
			h = commentHashByte(h, 1)
			h = commentHashInt64(h, *th.ResolvedAt)
		} else {
			h = commentHashByte(h, 0)
		}
		h = commentHashInt64(h, th.CreatedAt)
		h = commentHashInt64(h, th.UpdatedAt)
		h = commentHashInt64(h, int64(len(th.Messages)))
		for j := range th.Messages {
			m := &th.Messages[j]
			h = commentHashStr(h, m.ID)
			h = commentHashStr(h, m.Author)
			h = commentHashStr(h, m.Body)
			h = commentHashInt64(h, m.CreatedAt)
			h = commentHashInt64(h, m.UpdatedAt)
			if m.DeletedAt != nil {
				h = commentHashByte(h, 1)
				h = commentHashInt64(h, *m.DeletedAt)
			} else {
				h = commentHashByte(h, 0)
			}
		}
	}
	return h
}

func digestOpenCommentMap(openMap map[string]bool) (hasMap bool, count int, sum uint64, xor uint64) {
	if openMap == nil {
		return false, 0, 0, 0
	}
	for id, open := range openMap {
		if !open {
			continue
		}
		eh := commentHashStr(commentFNVOffset64, id)
		// Mix bits so sum+xor collision risk is negligible regardless of map iteration order.
		eh ^= eh >> 33
		eh *= 0xff51afd7ed558ccd
		eh ^= eh >> 33
		count++
		sum += eh
		xor ^= eh
	}
	return true, count, sum, xor
}

// prepareFrameCommentIndex builds O(1) lookup tables once per Render frame and caches them
// across unchanged frames keyed by (doc, commentAnchorVersion, threadsDigest, openThreadsDigest, activeID, dark).
func (e *BlockEditor) prepareFrameCommentIndex(props contracts.BlockEditorProps) {
	activeID := e.activeCommentThreadID(props)
	dark := theme.Dark()
	threads := e.effectiveCommentThreads(props)
	threadsLen := len(threads)
	docLen := 0
	if e.doc != nil {
		docLen = len(e.doc.Blocks)
	}

	usingPropsThreads := len(props.CommentThreads) > 0 || e.deps.OnCreateComment != nil
	useThreadsVer := usingPropsThreads && props.CommentThreadsVersion != 0
	var threadsSig uint64
	if !useThreadsVer && threadsLen > 0 {
		threadsSig = digestCommentThreads(threads)
	}
	hasOpenMap, openCount, openSum, openXor := digestOpenCommentMap(props.OpenCommentThreads)

	threadsMatch := e.commentIndexUsedThreadsVer == useThreadsVer &&
		e.commentIndexThreadsLen == threadsLen &&
		((useThreadsVer && e.commentIndexThreadsVer == props.CommentThreadsVersion) ||
			(!useThreadsVer && e.commentIndexThreadsSig == threadsSig))

	if e.frameCommentIndexReady &&
		e.commentIndexDoc == e.doc &&
		e.commentIndexDocVer == e.docVersion &&
		e.commentIndexAnchorVer == e.commentAnchorVersion &&
		e.commentIndexDocLen == docLen &&
		e.commentIndexDark == dark &&
		e.commentIndexActiveID == activeID &&
		threadsMatch &&
		e.commentIndexHasOpenMap == hasOpenMap &&
		e.commentIndexOpenCount == openCount &&
		e.commentIndexOpenSum == openSum &&
		e.commentIndexOpenXor == openXor {
		e.frameOpenCommentSet = e.cachedFilteredOpenComments
		return
	}

	needASTRebuild := !e.frameCommentIndexReady ||
		e.commentIndexDoc != e.doc ||
		e.commentIndexAnchorVer != e.commentAnchorVersion ||
		e.commentIndexDocLen != docLen ||
		(threadsLen > 0 && e.commentIndexThreadsLen == 0)

	e.frameActiveCommentID = activeID
	if props.OpenCommentThreads != nil && threadsLen == 0 {
		e.frameOpenCommentSet = props.OpenCommentThreads
	} else if props.OpenCommentThreads != nil {
		if e.frameOpenCommentOwned == nil {
			e.frameOpenCommentOwned = make(map[string]bool, len(props.OpenCommentThreads))
		} else {
			clear(e.frameOpenCommentOwned)
		}
		var suppressed map[string]bool
		for _, th := range threads {
			if th.DeletedAt != nil || th.Resolved {
				if suppressed == nil {
					suppressed = make(map[string]bool, 4)
				}
				suppressed[th.ID] = true
			}
		}
		for id, open := range props.OpenCommentThreads {
			if open && !suppressed[id] {
				e.frameOpenCommentOwned[id] = true
			}
		}
		e.frameOpenCommentSet = e.frameOpenCommentOwned
	} else if threadsLen == 0 {
		e.frameOpenCommentSet = nil
	} else {
		if e.frameOpenCommentOwned == nil {
			e.frameOpenCommentOwned = make(map[string]bool, threadsLen)
		} else {
			clear(e.frameOpenCommentOwned)
		}
		for _, th := range threads {
			if th.DeletedAt == nil && !th.Resolved {
				e.frameOpenCommentOwned[th.ID] = true
			}
		}
		e.frameOpenCommentSet = e.frameOpenCommentOwned
	}
	e.cachedFilteredOpenComments = e.frameOpenCommentSet

	if needASTRebuild {
		if e.frameCommentMarkBlocks == nil {
			e.frameCommentMarkBlocks = make(map[string]string)
		} else {
			clear(e.frameCommentMarkBlocks)
		}
		if e.frameDocBlockIDs == nil {
			e.frameDocBlockIDs = make(map[string]bool)
		} else {
			clear(e.frameDocBlockIDs)
		}
		if e.doc != nil && threadsLen > 0 {
			collectCommentAnchorsAndBlockIDs(e.doc.Blocks, e.frameCommentMarkBlocks, e.frameDocBlockIDs)
		}
	}

	if e.frameBlockCommentMap == nil {
		e.frameBlockCommentMap = make(map[string][]model.CommentThread)
	} else {
		clear(e.frameBlockCommentMap)
	}

	e.frameCommentIndexReady = true
	if threadsLen == 0 {
		e.frameVisibleThreads = nil
	} else {
		e.frameVisibleThreads = e.visibleMarginCommentThreads(props)
	}
	e.frameCommentStyleVer = e.commentStyleVersionFromDigest(dark, activeID, threads, hasOpenMap, openCount, openSum, openXor)

	if len(e.frameVisibleThreads) > 0 && e.doc != nil {
		for _, th := range e.frameVisibleThreads {
			if th.Scope != model.CommentScopeBlock {
				continue
			}
			targetID := strings.TrimSpace(th.BlockID)
			if targetID == "" {
				continue
			}
			e.frameBlockCommentMap[targetID] = append(e.frameBlockCommentMap[targetID], th)
		}
	}

	e.commentIndexDoc = e.doc
	e.commentIndexDocVer = e.docVersion
	e.commentIndexAnchorVer = e.commentAnchorVersion
	e.commentIndexDocLen = docLen
	e.commentIndexDark = dark
	e.commentIndexActiveID = activeID
	e.commentIndexThreadsLen = threadsLen
	e.commentIndexThreadsSig = threadsSig
	e.commentIndexThreadsVer = props.CommentThreadsVersion
	e.commentIndexUsedThreadsVer = useThreadsVer
	e.commentIndexHasOpenMap = hasOpenMap
	e.commentIndexOpenCount = openCount
	e.commentIndexOpenSum = openSum
	e.commentIndexOpenXor = openXor
}

// isCommentThreadAnchoredInDoc enforces Notion-style anchoring:
//   - Page comments are always valid.
//   - Inline comments require at least one live `comment` mark in the document (never degrading to full-block yellow wash or floating at y=16).
//   - Block comments require their target block ID to still exist in the document.
func (e *BlockEditor) isCommentThreadAnchoredInDoc(th model.CommentThread) bool {
	if th.Scope == model.CommentScopePage || e.doc == nil {
		return true
	}
	if th.Scope == model.CommentScopeBlock {
		bid := strings.TrimSpace(th.BlockID)
		if bid == "" {
			return false
		}
		if e.frameCommentIndexReady {
			return e.frameDocBlockIDs[bid]
		}
		return docContainsBlockID(e.doc.Blocks, bid)
	}
	if e.frameCommentIndexReady {
		return e.frameCommentMarkBlocks[th.ID] != ""
	}
	return blocksContainCommentMark(e.doc.Blocks, th.ID)
}

func (e *BlockEditor) isVisibleCommentThread(th model.CommentThread, props contracts.BlockEditorProps) bool {
	if th.DeletedAt != nil || th.Resolved {
		return false
	}
	if !e.isCommentThreadAnchoredInDoc(th) {
		return false
	}
	if props.OpenCommentThreads != nil {
		return props.OpenCommentThreads[th.ID]
	}
	return true
}

func (e *BlockEditor) visibleMarginCommentThreads(props contracts.BlockEditorProps) []model.CommentThread {
	threads := e.effectiveCommentThreads(props)
	if len(threads) == 0 {
		return nil
	}
	out := make([]model.CommentThread, 0, len(threads))
	for _, th := range threads {
		if th.Scope == model.CommentScopePage {
			continue
		}
		if !e.isVisibleCommentThread(th, props) {
			continue
		}
		out = append(out, th)
	}
	return out
}

func (e *BlockEditor) findCommentThread(threadID string, props contracts.BlockEditorProps) (model.CommentThread, bool) {
	tid := strings.TrimSpace(threadID)
	if tid == "" {
		return model.CommentThread{}, false
	}
	for _, th := range e.effectiveCommentThreads(props) {
		if th.ID == tid && th.DeletedAt == nil && !th.Resolved {
			return th, true
		}
	}
	return model.CommentThread{}, false
}

func (e *BlockEditor) activeCommentThreadID(props contracts.BlockEditorProps) string {
	if e.hoveredCommentThreadID != "" {
		return e.hoveredCommentThreadID
	}
	if e.hoverPreviewThreadID != "" {
		return e.hoverPreviewThreadID
	}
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
	e.hoverPreviewThreadID = ""
	e.hoverPreviewBlockID = ""
	e.hoverPreviewAnchor = ui.Rect{}
	if wasThread != "" {
		e.notifyActiveComment("")
	}
	e.invalidate()
}

// commentStyleVersion computes a compact order-independent version int over current visible
// comment IDs, active/hovered thread ID, and dark mode without slice allocation or sorting.
func (e *BlockEditor) commentStyleVersion(props contracts.BlockEditorProps) int {
	hasOpenMap, openCount, openSum, openXor := digestOpenCommentMap(props.OpenCommentThreads)
	return e.commentStyleVersionFromDigest(theme.Dark(), e.activeCommentThreadID(props), e.effectiveCommentThreads(props), hasOpenMap, openCount, openSum, openXor)
}

func (e *BlockEditor) commentStyleVersionFromDigest(
	dark bool,
	activeID string,
	threads []model.CommentThread,
	hasOpenMap bool,
	openCount int,
	openSum, openXor uint64,
) int {
	h := commentFNVOffset64
	if dark {
		h = commentHashByte(h, 1)
	} else {
		h = commentHashByte(h, 0)
	}
	h = commentHashStr(h, activeID)
	if !hasOpenMap {
		openCount = 0
		openSum = 0
		openXor = 0
		for i := range threads {
			if threads[i].DeletedAt != nil {
				continue
			}
			eh := commentHashStr(commentFNVOffset64, threads[i].ID)
			eh ^= eh >> 33
			eh *= 0xff51afd7ed558ccd
			eh ^= eh >> 33
			openCount++
			openSum += eh
			openXor ^= eh
		}
	}
	h = commentHashInt64(h, int64(openCount))
	h = commentHashInt64(h, int64(openSum))
	h = commentHashInt64(h, int64(openXor))
	return int((h ^ (h >> 32)) & 0x3fffffff)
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
	if blk.Type == "table" {
		var collectCellIDs func(n *BlockNode)
		collectCellIDs = func(n *BlockNode) {
			if n == nil {
				return
			}
			matchIDs[n.ID] = true
			if pid := strings.TrimSpace(n.AttrString("id")); pid != "" {
				matchIDs[pid] = true
			}
			for _, ch := range n.Children {
				collectCellIDs(ch)
			}
		}
		for _, row := range blk.Children {
			collectCellIDs(row)
		}
	}

	var out []model.CommentThread
	seen := make(map[string]bool)
	for _, th := range threads {
		if !e.isVisibleCommentThread(th, props) || th.Scope == model.CommentScopePage {
			continue
		}
		matched := markSet[th.ID] || (th.BlockID != "" && matchIDs[th.BlockID] && th.Scope == model.CommentScopeBlock)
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
	e.gate.enter()
	defer e.gate.leave()
	if e.doc == nil {
		return
	}
	target := findBlockByCommentThread(e.doc.Blocks, strings.TrimSpace(threadID), strings.TrimSpace(blockID))
	if target != nil {
		if loc, ok := e.doc.FindBlock(target.ID); ok {
			changed := e.expandAncestorsOf(loc.Block.ID)
			if changed {
				e.topBITValid = false
				if e.hasLastProps && !e.lastProps.ReadOnly {
					e.emitChange(e.lastProps)
				}
			}
		}
		e.programmaticScrollActive = true
		e.programmaticScrollGrace = true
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
	if props.ReadOnly || props.DisableComments || e.doc == nil {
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
			anchor := e.selectedBlockAnchorRect
			if anchor.W == 0 && anchor.H == 0 {
				if e.commentBlockRects != nil {
					anchor = e.commentBlockRects[loc.Block.ID]
				}
			}
			if anchor.W == 0 && anchor.H == 0 {
				anchor = ui.Rect{X: 120, Y: 140, W: 160, H: 26}
			}
			e.openBlockCommentComposer(loc.Block.ID, anchor)
			return true
		}
	}
	if len(e.selectedBlockIDs) > 0 {
		// Never silently comment on Blocks[0] during marquee/multi-block selection.
		return false
	}
	return false
}

func (e *BlockEditor) handleCommentShortcutInBlock(blk *BlockNode, loc *BlockLocation, st *blockRichState, props contracts.BlockEditorProps) {
	if props.ReadOnly || props.DisableComments || blk == nil {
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
	if props.ReadOnly || props.DisableComments || blk == nil || st == nil || st.doc == nil {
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

	var blockOffY float32
	if e.commentBlockRects != nil {
		if br, ok := e.commentBlockRects[blk.ID]; ok && (br.W > 0 || br.H > 0) {
			blockOffY = max(0, anchor.Y-br.Y)
		} else if e.focusedAnchorBounds.W > 0 || e.focusedAnchorBounds.H > 0 {
			blockOffY = max(0, anchor.Y-e.focusedAnchorBounds.Y)
		}
	} else if e.focusedAnchorBounds.W > 0 || e.focusedAnchorBounds.H > 0 {
		blockOffY = max(0, anchor.Y-e.focusedAnchorBounds.Y)
	}

	e.closeInlineMenus()
	e.toolbarDropdown = tbDropNone
	e.blockMenuID = ""
	e.blockMenuSubTurn = false
	e.commentPop = commentPopoverState{
		mode:               commentPopCompose,
		blockID:            blk.ID,
		startRune:          lo,
		endRune:            hi,
		quoteText:          quote,
		scope:              model.CommentScopeInline,
		anchorRect:         anchor,
		anchorBlockOffsetY: blockOffY,
		draftText:          "",
		focusDraft:         true,
	}
	e.invalidate()
}

func (e *BlockEditor) openBlockCommentComposer(blockID string, anchor ui.Rect) {
	if blockID == "" || (e.hasLastProps && (e.lastProps.ReadOnly || e.lastProps.DisableComments)) {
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
	if st == nil || st.doc == nil || width <= 0 {
		return nil, nil
	}
	cStyleVer := e.frameCommentStyleVer
	activeTID := e.frameActiveCommentID
	if !e.frameCommentIndexReady {
		cStyleVer = e.commentStyleVersion(props)
		activeTID = e.activeCommentThreadID(props)
	}
	wrapW := richtextWrapWidth(width)
	textVer := st.doc.Version()
	wBkt := layoutWidthBucket(wrapW)
	dark := theme.Dark()
	var mathVer uint32
	if st.reg != nil {
		mathVer = st.reg.mathMetricsVer
	}
	if st.commentLayoutValid &&
		st.commentLayoutVer == textVer &&
		st.commentLayoutWidthBkt == wBkt &&
		st.commentLayoutFontSz == font.Size &&
		st.commentLayoutLineH == font.LineHeight &&
		st.commentLayoutFamily == font.Family &&
		st.commentLayoutWeight == font.Weight &&
		st.commentLayoutStyleVer == cStyleVer &&
		st.commentLayoutDark == dark &&
		st.commentLayoutMathVer == mathVer {
		return st.commentLayout, st.commentLayoutHits
	}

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
	var tl *ui.TextLayout
	if len(hits) > 0 {
		tl = ui.ShapeRichTextWith(spans, font, ui.TextShape{Width: wrapW})
	} else {
		hits = nil
	}
	st.commentLayoutValid = true
	st.commentLayoutVer = textVer
	st.commentLayoutWidthBkt = wBkt
	st.commentLayoutFontSz = font.Size
	st.commentLayoutLineH = font.LineHeight
	st.commentLayoutFamily = font.Family
	st.commentLayoutWeight = font.Weight
	st.commentLayoutStyleVer = cStyleVer
	st.commentLayoutDark = dark
	st.commentLayoutMathVer = mathVer
	st.commentLayout = tl
	st.commentLayoutHits = hits
	return tl, hits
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
	var singleRecordedTID string
	var recorded map[string]bool
	if len(hits) > 1 {
		recorded = make(map[string]bool, len(hits))
	}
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
			if e.commentSpanRects != nil {
				already := false
				if recorded != nil {
					already = recorded[h.threadID]
					if !already {
						recorded[h.threadID] = true
					}
				} else {
					already = singleRecordedTID == h.threadID
					if !already {
						singleRecordedTID = h.threadID
					}
				}
				if !already {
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
}

func (e *BlockEditor) recordCommentBlockAnchor(blk *BlockNode, b ui.Rect) {
	if blk == nil || (b.W <= 0 && b.H <= 0) {
		return
	}
	if e.commentBlockRects == nil {
		e.commentBlockRects = make(map[string]ui.Rect)
	}
	if blk.ID != "" {
		e.commentBlockRects[blk.ID] = b
	}
	if pid := strings.TrimSpace(blk.AttrString("id")); pid != "" && pid != blk.ID {
		e.commentBlockRects[pid] = b
	}
}

func (e *BlockEditor) recordAndTrackInlineComments(
	c *ui.Context,
	blk *BlockNode,
	st *blockRichState,
	ed ui.Element,
	font ui.Font,
	props contracts.BlockEditorProps,
) {
	if blk == nil || st == nil {
		return
	}
	bounds := ed.Bounds()
	if bounds.W <= 0 {
		return
	}
	if e.commentSpanRects == nil {
		e.commentSpanRects = make(map[string]ui.Rect)
	}
	tl, hits := e.buildInlineCommentLayout(st, font, bounds.W, props)
	if tl == nil || len(hits) == 0 {
		return
	}
	hovered := ed.Hovered()
	px, py, okPtr := ed.PointerPosition()
	for _, h := range hits {
		rects := tl.SelectionRects(ui.TextInputRange{Start: h.startU16, End: h.endU16})
		for _, lr := range rects {
			winRect := ui.Rect{
				X: bounds.X + lr.X,
				Y: bounds.Y + lr.Y,
				W: max(16, lr.W),
				H: max(18, lr.H),
			}
			if _, exists := e.commentSpanRects[h.threadID]; !exists {
				e.commentSpanRects[h.threadID] = winRect
			}
			if hovered && okPtr && px >= lr.X-2 && px <= lr.X+lr.W+2 && py >= lr.Y-2 && py <= lr.Y+lr.H+2 {
				ed.Cursor(ui.CursorPointer)
				e.hoverCommentSpanThisFrame = h.threadID
				e.hoverCommentBlockThisFrame = blk.ID
				e.hoverCommentAnchorThisFrame = winRect
			}
		}
	}
}

func (e *BlockEditor) findBlockIDForCommentThread(th model.CommentThread) string {
	if e.frameCommentIndexReady {
		if id := e.frameCommentMarkBlocks[th.ID]; id != "" {
			return id
		}
		if strings.TrimSpace(th.BlockID) != "" {
			return strings.TrimSpace(th.BlockID)
		}
		return ""
	}
	if e.doc != nil {
		if id := findBlockIDContainingCommentMark(e.doc.Blocks, th.ID); id != "" {
			return id
		}
	}
	if strings.TrimSpace(th.BlockID) != "" {
		return strings.TrimSpace(th.BlockID)
	}
	return ""
}

func findBlockIDContainingCommentMark(blocks []*BlockNode, threadID string) string {
	if threadID == "" {
		return ""
	}
	for _, b := range blocks {
		if b == nil {
			continue
		}
		for _, in := range b.Inlines {
			for _, m := range in.Marks {
				if m.Type == "comment" && strings.TrimSpace(attrStr(m.Attrs, "threadId")) == threadID {
					return b.ID
				}
			}
		}
		if len(b.Children) > 0 {
			if found := findBlockIDContainingCommentMark(b.Children, threadID); found != "" {
				return found
			}
		}
	}
	return ""
}

func (e *BlockEditor) isBlockInsideCollapsedAncestor(blkID string) bool {
	if e.doc == nil || blkID == "" {
		return false
	}
	loc, ok := e.doc.FindBlock(blkID)
	if !ok {
		return false
	}
	for _, anc := range loc.Ancestors {
		if anc != nil && (anc.Type == "toggleHeading" || anc.Type == "toggleBlock") && !anc.IsToggleOpen() {
			return true
		}
	}
	return false
}

func (e *BlockEditor) rewriteInlineCommentThreadID(blkID, oldID, newID string, props contracts.BlockEditorProps) {
	if e.doc == nil || blkID == "" || oldID == "" || newID == "" || oldID == newID {
		return
	}
	loc, ok := e.doc.FindBlock(blkID)
	if !ok || loc.Block == nil {
		return
	}
	blk := loc.Block
	hasMatch := false
	for i := range blk.Inlines {
		for j := range blk.Inlines[i].Marks {
			m := &blk.Inlines[i].Marks[j]
			if m.Type == "comment" && strings.TrimSpace(attrStr(m.Attrs, "threadId")) == oldID {
				hasMatch = true
				break
			}
		}
		if hasMatch {
			break
		}
	}
	if !hasMatch {
		return
	}
	if w := e.ensureBlockWritable(blkID); w != nil {
		blk = w
	}
	changed := false
	for i := range blk.Inlines {
		for j := range blk.Inlines[i].Marks {
			m := &blk.Inlines[i].Marks[j]
			if m.Type == "comment" && strings.TrimSpace(attrStr(m.Attrs, "threadId")) == oldID {
				if m.Attrs == nil {
					m.Attrs = map[string]any{}
				}
				m.Attrs["threadId"] = newID
				changed = true
			}
		}
	}
	if !changed {
		return
	}
	if isRichTextBlock(blk.Type) {
		e.rebuildRichStateFromAST(blk, -1)
	}
	e.emitChangeWithFlags(props, false, true)
}

func (e *BlockEditor) anchorRectForCommentThread(th model.CommentThread) (ui.Rect, bool) {
	if e.commentSpanRects != nil {
		if r, ok := e.commentSpanRects[th.ID]; ok && (r.W > 0 || r.H > 0) {
			return r, true
		}
	}
	if e.commentBlockRects != nil {
		if th.BlockID != "" {
			if r, ok := e.commentBlockRects[th.BlockID]; ok && (r.W > 0 || r.H > 0) {
				return r, true
			}
		}
		if blkID := e.findBlockIDForCommentThread(th); blkID != "" {
			if r, ok := e.commentBlockRects[blkID]; ok && (r.W > 0 || r.H > 0) {
				return r, true
			}
		}
	}
	return ui.Rect{}, false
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
				if e.useMarginRailThisFrame {
					e.notifyActiveComment(h.threadID)
					e.invalidate()
				} else {
					e.openCommentThreadPopover(h.threadID, blk.ID, winRect)
				}
				return
			}
		}
	}
	if props.RightOverlayWidth == 0 && strings.TrimSpace(props.ActiveCommentThreadID) != "" {
		e.notifyActiveComment("")
	}
}

func (e *BlockEditor) finalizeCommentHoverState() {
	nextHover := e.hoverCommentSpanThisFrame
	if nextHover == "" {
		nextHover = e.hoverCommentCardThisFrame
	}
	if nextHover != e.hoveredCommentThreadID {
		e.hoveredCommentThreadID = nextHover
	}
	if e.useMarginRailThisFrame {
		e.hoverPreviewThreadID = ""
		e.hoverPreviewBlockID = ""
		e.hoverPreviewAnchor = ui.Rect{}
		return
	}
	if e.commentPop.mode == commentPopNone && e.hoverCommentSpanThisFrame != "" {
		e.hoverPreviewThreadID = e.hoverCommentSpanThisFrame
		e.hoverPreviewBlockID = e.hoverCommentBlockThisFrame
		e.hoverPreviewAnchor = e.hoverCommentAnchorThisFrame
		e.hoverPreviewUntil = e.now().Add(240 * time.Millisecond)
	}
}

func (e *BlockEditor) marginReplyDraftPtr(threadID string) *string {
	if e.marginReplyDrafts == nil {
		e.marginReplyDrafts = make(map[string]*string)
	}
	if p, ok := e.marginReplyDrafts[threadID]; ok && p != nil {
		return p
	}
	s := ""
	e.marginReplyDrafts[threadID] = &s
	return &s
}

// --- Paper-Level Outer Right-Gutter Comment Badges (Narrow / Full / Side-Peek Mode, 0pt Text Overlap) ---

func (e *BlockEditor) renderPaperRightGutterCommentPills(c *ui.Context, paperEl ui.Element, props contracts.BlockEditorProps) {
	if props.Compact {
		return
	}
	threads := e.frameVisibleThreads
	if !e.frameCommentIndexReady {
		threads = e.visibleMarginCommentThreads(props)
	}
	if len(threads) == 0 {
		return
	}
	paperBounds := paperEl.Bounds()

	type gutterGroup struct {
		blkID   string
		relY    float32
		threads []model.CommentThread
	}
	groupByBlock := make(map[string]*gutterGroup)
	var groups []*gutterGroup
	for _, th := range threads {
		blkID := e.findBlockIDForCommentThread(th)
		if blkID != "" && e.isBlockInsideCollapsedAncestor(blkID) {
			continue
		}
		r, hasR := e.anchorRectForCommentThread(th)
		if !hasR {
			// Skip threads whose anchor block is virtualized out, offscreen, or inside a collapsed toggle
			// instead of stacking all unmeasured pills at relY = 4.
			continue
		}
		if blkID == "" {
			blkID = th.ID
		}
		g, ok := groupByBlock[blkID]
		if !ok {
			relY := float32(4)
			if paperBounds.H > 0 {
				relY = max(0, r.Y-paperBounds.Y)
			}
			g = &gutterGroup{blkID: blkID, relY: relY}
			groupByBlock[blkID] = g
			groups = append(groups, g)
		}
		g.threads = append(g.threads, th)
	}
	if len(groups) == 0 {
		return
	}
	sort.SliceStable(groups, func(i, j int) bool {
		return groups[i].relY < groups[j].relY
	})

	// Place strictly in paper's outer right gutter (never overlapping Callout/Blockquote/Column/Prose text),
	// and clamp away from any floating right host drawer (Comments / History).
	rightOff := float32(6)
	if props.SidePeek {
		rightOff = -36
	} else if props.ReadOnly {
		rightOff = -38
	}
	if rightOff < 0 && props.RightOverlayWidth > 0 && paperBounds.W > 0 {
		if winW, _ := c.Size(); winW > 0 {
			availRight := winW - props.RightOverlayWidth - design.MenuEdge
			pillRight := paperBounds.X + paperBounds.W - rightOff
			if pillRight > availRight {
				rightOff += pillRight - availRight
			}
		}
	}

	activeID := e.activeCommentThreadID(props)
	prevBottom := float32(-100)
	for _, g := range groups {
		grp := g
		placedY := max(grp.relY, prevBottom+4)
		prevBottom = placedY + 22

		firstThread := grp.threads[0]
		isActive := false
		for _, th := range grp.threads {
			if activeID != "" && th.ID == activeID {
				isActive = true
				firstThread = th
				break
			}
		}

		var pillEl ui.Element
		pillEl = ui.ButtonBase(c.Key("blk-comment-pill-"+grp.blkID)).
			Absolute().
			Right(rightOff).
			Top(placedY).
			Height(22).
			Padding(0, 6).
			Radius(design.RadiusPill).
			Row().
			Gap(3).
			AlignItems(ui.Center).
			FocusRing(false).
			KeepFocus().
			Cursor(ui.CursorPointer).
			Label(fmt.Sprintf("Block comments (%d)", len(grp.threads))).
			Tooltip("View comments").
			OnClick(func() {
				rect := pillEl.Bounds()
				e.openCommentThreadPopover(firstThread.ID, grp.blkID, rect)
				e.commentPop.fromGutterPill = true
			})

		fg := design.ColorMutedForeground()
		if pillEl.Hovered() {
			pillEl.Background(CommentAmberWashColor(true))
			fg = design.ColorForeground()
			e.hoverCommentSpanThisFrame = firstThread.ID
			e.hoverCommentBlockThisFrame = grp.blkID
			e.hoverCommentAnchorThisFrame = pillEl.Bounds()
		} else if isActive {
			pillEl.Background(CommentAmberWashColor(true))
			fg = design.ColorForeground()
		} else {
			pillEl.Background(design.ColorSurfaceSubtle()).Border(0.5, design.ColorBorder())
		}

		pillEl.Children(func() {
			design.Icon(c, "message-square", 12, fg)
			ui.Text(c, strconv.Itoa(len(grp.threads))).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(11.5).
				FontWeight(500).
				TextColor(fg)
		})
	}
}

// --- Bidirectional Block-Comment Visual Decoration (0.0pt Layout Reflow) ---

func blockMatchesTargetID(blk *BlockNode, targetID string) bool {
	if blk == nil || targetID == "" {
		return false
	}
	if blk.ID == targetID {
		return true
	}
	if pid := strings.TrimSpace(blk.AttrString("id")); pid != "" && pid == targetID {
		return true
	}
	return false
}

type blockCommentDecoration struct {
	hasComment bool
	active     bool
	padX       float32
	padY       float32
}

func visitCommentAssociatedNodes(blk *BlockNode, fn func(n *BlockNode) bool) {
	if blk == nil {
		return
	}
	if fn(blk) {
		return
	}
	switch blk.Type {
	case "callout", "blockquote":
		if len(blk.Children) == 1 && blk.Children[0] != nil {
			fn(blk.Children[0])
		}
	case "listItem", "taskItem", "toggleBlock", "toggleHeading":
		if len(blk.Children) > 0 && blk.Children[0] != nil {
			fn(blk.Children[0])
		}
	case "table":
		var walk func(n *BlockNode) bool
		walk = func(n *BlockNode) bool {
			if n == nil {
				return false
			}
			if fn(n) {
				return true
			}
			for _, ch := range n.Children {
				if walk(ch) {
					return true
				}
			}
			return false
		}
		for _, row := range blk.Children {
			if walk(row) {
				return
			}
		}
	}
}

func (e *BlockEditor) computeBlockCommentDecoration(
	blk *BlockNode,
	parent *BlockNode,
	listLen int,
	blkHovered bool,
	props contracts.BlockEditorProps,
) blockCommentDecoration {
	if blk == nil || props.Compact || props.DisableComments {
		return blockCommentDecoration{}
	}
	// Single-child callout/blockquote containers promote block-comment decoration to the outer card.
	if parent != nil && (parent.Type == "callout" || parent.Type == "blockquote") && listLen == 1 {
		return blockCommentDecoration{}
	}
	matchesBlock := func(targetID string) bool {
		if targetID == "" {
			return false
		}
		matched := false
		visitCommentAssociatedNodes(blk, func(n *BlockNode) bool {
			if blockMatchesTargetID(n, targetID) {
				matched = true
				return true
			}
			return false
		})
		return matched
	}

	hasBlockComment := false
	isActive := false
	firstThreadID := ""
	activeID := e.frameActiveCommentID
	if !e.frameCommentIndexReady {
		activeID = e.activeCommentThreadID(props)
	}

	if e.commentPop.mode == commentPopCompose && e.commentPop.scope == model.CommentScopeBlock && matchesBlock(e.commentPop.blockID) {
		hasBlockComment = true
		isActive = true
	}

	if e.frameCommentIndexReady {
		if len(e.frameBlockCommentMap) > 0 {
			checkKey := func(k string) {
				if k == "" {
					return
				}
				for _, th := range e.frameBlockCommentMap[k] {
					hasBlockComment = true
					if firstThreadID == "" {
						firstThreadID = th.ID
					}
					if (activeID != "" && th.ID == activeID) || (e.hoveredCommentThreadID != "" && th.ID == e.hoveredCommentThreadID) {
						isActive = true
					}
				}
			}
			visitCommentAssociatedNodes(blk, func(n *BlockNode) bool {
				checkKey(n.ID)
				if pid := strings.TrimSpace(n.AttrString("id")); pid != "" && pid != n.ID {
					checkKey(pid)
				}
				return false
			})
		}
	} else {
		for _, th := range e.visibleMarginCommentThreads(props) {
			if th.Scope != model.CommentScopeBlock || !matchesBlock(strings.TrimSpace(th.BlockID)) {
				continue
			}
			hasBlockComment = true
			if firstThreadID == "" {
				firstThreadID = th.ID
			}
			if (activeID != "" && th.ID == activeID) || (e.hoveredCommentThreadID != "" && th.ID == e.hoveredCommentThreadID) {
				isActive = true
			}
		}
	}

	if !hasBlockComment {
		return blockCommentDecoration{}
	}

	if blkHovered && e.useMarginRailThisFrame && firstThreadID != "" {
		isActive = true
		if e.hoverCommentCardThisFrame == "" {
			e.hoverCommentCardThisFrame = firstThreadID
		}
	}

	padX, padY := float32(4), float32(2)
	if isVisualBreathingBlock(blk.Type) {
		padX, padY = 0, 0
	}
	return blockCommentDecoration{
		hasComment: true,
		active:     isActive,
		padX:       padX,
		padY:       padY,
	}
}

// paintCombinedBlockOverlay installs at most ONE DrawOver callback combining block-comment amber
// fill/stroke AND multi-select/single-select/menu-wash overlays (because mygo Element.DrawOver
// overwrites any prior paintAfterFn).
func paintCombinedBlockOverlay(
	targetEl ui.Element,
	rad float32,
	selAlpha float32,
	isSelected bool,
	menuWash bool,
	cmt blockCommentDecoration,
) {
	hasMultiSel := selAlpha > 0.01
	if !hasMultiSel && !isSelected && !menuWash && !cmt.hasComment {
		return
	}
	accent := design.ColorBrandAccent()
	dark := theme.Dark()
	amberStroke := design.ColorCommentAmberStroke()
	amberFillBase := design.ColorCommentAmberFill(cmt.active)
	var amberWash ui.Color
	if cmt.hasComment {
		a := float32(0.05)
		if dark {
			a = 0.065
		}
		if cmt.active {
			a = 0.135
			if dark {
				a = 0.165
			}
		}
		amberWash = design.Alpha(amberFillBase, a)
	}
	selWash := design.Alpha(accent, 0.08*selAlpha)
	selFill := design.Alpha(accent, 0.06)
	blkHover := theme.BlockHover()

	targetEl.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if cmt.hasComment {
			hr := ui.Rect{
				X: r.X - cmt.padX,
				Y: r.Y - cmt.padY,
				W: r.W + 2*cmt.padX,
				H: r.H + 2*cmt.padY,
			}
			pt.Fill(hr, amberWash, rad)
			if cmt.active {
				if isSelected {
					// Keep active amber comment outline visible alongside the outer brand selection ring.
					inset := ui.Rect{X: hr.X + 1.5, Y: hr.Y + 1.5, W: max(0, hr.W-3), H: max(0, hr.H-3)}
					pt.Stroke(inset, amberStroke, max(0, rad-1.5), 1.25)
				} else {
					pt.Stroke(hr, amberStroke, rad, 1.5)
				}
			} else {
				barX := hr.X + hr.W + 3
				barY := hr.Y + 2
				barH := max(8, hr.H-4)
				pt.Fill(ui.Rect{X: barX, Y: barY, W: 2.5, H: barH}, design.Alpha(amberStroke, 0.65), 1.25)
			}
		}
		if hasMultiSel {
			pt.Fill(r, selWash, rad)
		} else if isSelected {
			pt.Fill(r, selFill, rad)
			pt.Stroke(r, accent, rad, 1.5)
		} else if menuWash {
			pt.Fill(r, blkHover, rad)
		}
	})
}

func (e *BlockEditor) decorateBlockForComments(
	targetEl ui.Element,
	blk *BlockNode,
	parent *BlockNode,
	listLen int,
	highlightRad float32,
	blkHovered bool,
	props contracts.BlockEditorProps,
) {
	cmt := e.computeBlockCommentDecoration(blk, parent, listLen, blkHovered, props)
	paintCombinedBlockOverlay(targetEl, highlightRad, 0, false, false, cmt)
}

// --- Wide-Viewport Side-by-Side Right-Margin Comment Rail ---

func (e *BlockEditor) resolveBlockIDForThreadID(tid string) string {
	if tid == "" {
		return ""
	}
	if e.frameCommentIndexReady {
		if id := e.frameCommentMarkBlocks[tid]; id != "" {
			return id
		}
	}
	for i := range e.frameVisibleThreads {
		if e.frameVisibleThreads[i].ID == tid {
			if bid := strings.TrimSpace(e.frameVisibleThreads[i].BlockID); bid != "" {
				return bid
			}
			break
		}
	}
	return ""
}

func (e *BlockEditor) isEditingMessageInThread(th model.CommentThread) bool {
	if e.commentPop.editingMsgID == "" {
		return false
	}
	for i := range th.Messages {
		if th.Messages[i].ID == e.commentPop.editingMsgID {
			return true
		}
	}
	return false
}

// pinActiveCommentAnchors keeps the anchor block mounted during top-level/list/table
// virtualization whenever a comment popover is open or the user is actively focused/editing
// inside a margin comment card, so its real document Y stays measured and focus is never lost.
func (e *BlockEditor) pinActiveCommentAnchors(pin func(string)) {
	if e.commentPop.mode != commentPopNone {
		pin(e.commentPop.blockID)
		if e.commentPop.threadID != "" {
			pin(e.resolveBlockIDForThreadID(e.commentPop.threadID))
		}
	}
	if e.commentPop.marginFocusedThreadID != "" {
		pin(e.resolveBlockIDForThreadID(e.commentPop.marginFocusedThreadID))
	}
	if e.commentPop.editingMsgID != "" {
		for i := range e.frameVisibleThreads {
			th := &e.frameVisibleThreads[i]
			if e.isEditingMessageInThread(*th) {
				pin(e.findBlockIDForCommentThread(*th))
				return
			}
		}
	}
}

func (e *BlockEditor) renderCommentMarginRail(
	c *ui.Context,
	spreadBounds ui.Rect,
	cardW float32,
	railOverlapLeft float32,
	threads []model.CommentThread,
	props contracts.BlockEditorProps,
) {
	if e.marginCardHeights == nil {
		e.marginCardHeights = make(map[string]float32)
	}
	hasSpread := spreadBounds.W > 0 || spreadBounds.H > 0
	spreadTopY := spreadBounds.Y
	composeInMargin := !props.DisableComments && e.commentPop.mode == commentPopCompose && e.commentPop.scope != model.CommentScopePage

	type marginItem struct {
		id        string
		isCompose bool
		thread    model.CommentThread
		naturalY  float32
		estH      float32
		createdAt int64
	}
	activeID := e.activeCommentThreadID(props)
	items := make([]marginItem, 0, len(threads)+1)
	for _, th := range threads {
		if blkID := e.findBlockIDForCommentThread(th); blkID != "" && e.isBlockInsideCollapsedAncestor(blkID) {
			continue
		}
		r, hasAnchor := e.anchorRectForCommentThread(th)
		isActivelyFocusedInCard := e.commentPop.marginFocusedThreadID == th.ID ||
			e.isEditingMessageInThread(th)
		if !hasAnchor && (e.topLevelVirtActiveThisFrame || hasSpread) && !isActivelyFocusedInCard {
			// Skip off-screen comment cards whose anchor block is virtualized out of view,
			// inside a collapsed toggle, or not mounted this frame instead of piling them at Y=16.
			continue
		}
		natY := float32(16)
		if hasAnchor {
			if hasSpread {
				natY = max(8, r.Y-spreadTopY)
			} else {
				natY = max(8, r.Y)
			}
		}
		h := e.marginCardHeights[th.ID]
		if h <= 20 {
			h = float32(86 + max(0, len(th.Messages)-1)*46)
		}
		items = append(items, marginItem{
			id:        th.ID,
			thread:    th,
			naturalY:  natY,
			estH:      h,
			createdAt: th.CreatedAt,
		})
	}
	if composeInMargin {
		natY := float32(16)
		matched := false
		if e.commentPop.blockID != "" && e.commentBlockRects != nil {
			if br, ok := e.commentBlockRects[e.commentPop.blockID]; ok && (br.W > 0 || br.H > 0) {
				targetY := br.Y + e.commentPop.anchorBlockOffsetY
				if hasSpread {
					natY = max(8, targetY-spreadTopY)
				} else {
					natY = max(8, targetY)
				}
				matched = true
			}
		}
		if !matched && (e.commentPop.anchorRect.W > 0 || e.commentPop.anchorRect.H > 0) {
			if hasSpread {
				natY = max(8, e.commentPop.anchorRect.Y-spreadTopY)
			} else {
				natY = max(8, e.commentPop.anchorRect.Y)
			}
		}
		h := e.marginCardHeights["__compose__"]
		if h <= 20 {
			h = 64
		}
		items = append(items, marginItem{
			id:        "__compose__",
			isCompose: true,
			naturalY:  natY,
			estH:      h,
			createdAt: e.now().UnixMilli(),
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].naturalY != items[j].naturalY {
			return items[i].naturalY < items[j].naturalY
		}
		return items[i].createdAt < items[j].createdAt
	})

	// Single deterministic top-to-bottom non-overlapping pass independent of hover/active state:
	// guarantees 0.0pt vertical jump on comment switch and zero 60Hz hover oscillation.
	const cardGap float32 = 10
	placedY := make([]float32, len(items))
	curBottom := float32(0)
	for i, it := range items {
		y := max(8, it.naturalY)
		if i > 0 {
			y = max(y, curBottom+cardGap)
		}
		placedY[i] = y
		curBottom = y + it.estH
	}

	// Keep all margin cards mounted on small non-virtualized notes with few comments
	// so every anchored thread stays accessible and pre-measured regardless of platform
	// font metrics; cull far off-screen cards once block virtualization is active or
	// the note has many comments.
	const editorMarginRailVirtThreshold = 16
	railViewCull := hasSpread && e.frameViewportH > 0 &&
		(e.topLevelVirtActiveThisFrame || len(items) > editorMarginRailVirtThreshold)
	railViewTop := (e.frameScrollTopY - spreadTopY) - 600
	railViewBot := (e.frameScrollTopY - spreadTopY) + max(e.frameViewportH, 600) + 800

	maxBottom := float32(0)
	for i, it := range items {
		if b := placedY[i] + it.estH; b > maxBottom {
			maxBottom = b
		}
	}

	rail := ui.Box(c).Key("comment-margin-rail").Width(cardW).MinHeight(maxBottom + 24).Shrink(0).ZIndex(5)
	if railOverlapLeft > 0 {
		rail.Margin(0, 0, 0, -railOverlapLeft)
	}
	focusedMarginThread := ""
	rail.Children(func() {
		for i, it := range items {
			item := it
			topY := placedY[i]
			if !item.isCompose && railViewCull {
				thID := item.thread.ID
				isPinned := activeID == thID || e.hoveredCommentThreadID == thID ||
					e.commentPop.marginFocusedThreadID == thID ||
					e.isEditingMessageInThread(item.thread) ||
					(e.commentPop.mode == commentPopThread && e.commentPop.threadID == thID)
				if !isPinned && (topY+item.estH < railViewTop || topY > railViewBot) {
					continue
				}
			}
			if item.isCompose {
				card := ui.Column(c).Key("margin-comment-composer").
					Absolute().
					Left(0).
					Top(topY).
					Width(cardW).
					Transition(design.WithMotion(c, design.TransitionPopover()))
				design.ApplyLiquidGlass(c, card, design.GlassPopover, design.SurfaceRadiusPopover())
				card.Shadow(0, 0, 0, 1, design.ColorCommentAmberStroke())
				var composeOverlayOpen bool
				card.Children(func() {
					composeOverlayOpen = e.renderCommentCardBody(c, model.CommentThread{}, false, nil, -1, &e.commentPop.draftText, &e.commentPop.focusDraft, func() {
						e.submitCommentComposer(props)
					}, true, cardW, props)
				})
				if !composeOverlayOpen && card.PressedOutside() && strings.TrimSpace(e.commentPop.draftText) == "" {
					e.closeCommentPopover()
				}
				if hb := card.Bounds().H; hb > 20 {
					prev := e.marginCardHeights["__compose__"]
					e.marginCardHeights["__compose__"] = hb
					if (prev > 0 && absFloat32(hb-prev) > 0.5) || (prev == 0 && absFloat32(hb-item.estH) > 1.0) {
						c.Services().Invalidate()
					}
				}
				continue
			}

			th := item.thread
			isHighlighted := activeID == th.ID || e.hoveredCommentThreadID == th.ID
			cardKey := "margin-comment-card-" + th.ID
			card := ui.Column(c).Key(cardKey).
				Absolute().
				Left(0).
				Top(topY).
				Width(cardW).
				Radius(12).
				Background(design.ColorCard()).
				Border(1, design.ColorBorder()).
				Transition(design.WithMotion(c, ui.ElementTransition{
					Animation:    &design.AnimPanel,
					ExitDuration: design.MotionOverlayOut,
					ExitEase:     ui.EaseOut,
					Position:     true,
					Colors:       true,
					Shadows:      true,
					Enter:        &ui.Motion{Y: 6, Scale: 0.98, Opacity: 0},
					Exit:         &ui.Motion{Y: -4, Scale: 0.98, Opacity: 0},
				}))
			if card.Hovered() {
				e.hoverCommentCardThisFrame = th.ID
				isHighlighted = true
			}
			if isHighlighted {
				card.Border(1, design.ColorCommentAmberStroke())
				design.ApplyShadows(card, design.ShadowPopover()[:min(1, len(design.ShadowPopover()))])
			} else {
				design.ApplyShadows(card, design.ShadowCardRest())
			}
			card.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					e.notifyActiveComment(th.ID)
				}
				return false
			})

			draftPtr := e.marginReplyDraftPtr(th.ID)
			var noAutoFocus bool
			card.Children(func() {
				e.renderCommentCardBody(c, th, true, nil, -1, draftPtr, &noAutoFocus, func() {
					e.submitCommentReplyText(th.ID, draftPtr, props)
				}, true, cardW, props)
			})
			if card.FocusWithin() {
				focusedMarginThread = th.ID
			}
			if hb := card.Bounds().H; hb > 20 {
				prev := e.marginCardHeights[th.ID]
				e.marginCardHeights[th.ID] = hb
				if (prev > 0 && absFloat32(hb-prev) > 0.5) || (prev == 0 && absFloat32(hb-item.estH) > 1.0) {
					c.Services().Invalidate()
				}
			}
		}
	})
	e.commentPop.marginFocusedThreadID = focusedMarginThread
}

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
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
	didMutateAST := false
	var prevInlines []InlineNode
	var prevBlockIDAttr any
	hadBlockIDAttr := false
	if loc, ok := e.doc.FindBlock(blkID); ok && loc.Block != nil {
		blk := loc.Block
		didMutateAST = e.mutateStructural(props, func() bool {
			// Snapshot inside mutateStructural so any pending typing edits flushed first are preserved on rollback.
			prevInlines = make([]InlineNode, len(blk.Inlines))
			for i, in := range blk.Inlines {
				prevInlines[i] = in.Clone()
			}
			if blk.Attrs != nil {
				prevBlockIDAttr, hadBlockIDAttr = blk.Attrs["id"]
			}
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
			if didMutateAST {
				e.history.DropLastUndo()
				if loc, ok := e.doc.FindBlock(blkID); ok && loc.Block != nil {
					blk := loc.Block
					if w := e.ensureBlockWritable(blkID); w != nil {
						blk = w
					}
					blk.Inlines = prevInlines
					if hadBlockIDAttr {
						blk.SetAttr("id", prevBlockIDAttr)
					} else if blk.Attrs != nil {
						delete(blk.Attrs, "id")
					}
					if isRichTextBlock(blk.Type) {
						e.rebuildRichStateFromAST(blk, -1)
						if st := e.richStates[blk.ID]; st != nil && st.doc != nil && scope == model.CommentScopeInline && hi > lo {
							n := st.doc.Text().Len()
							s := clampInt(lo, 0, n)
							en := clampInt(hi, s, n)
							st.doc.SetSelection(s, en)
							st.lastSelAnchor, st.lastSelCaret = s, en
						}
					}
				}
				e.emitChange(props)
			}
			// Host OnCreateComment is responsible for displaying ToastError (avoid duplicate toasts).
			e.invalidate()
			return
		}
		if created != nil && strings.TrimSpace(created.ID) != "" && created.ID != threadID {
			oldID := threadID
			threadID = created.ID
			if scope == model.CommentScopeInline && didMutateAST {
				e.rewriteInlineCommentThreadID(blkID, oldID, threadID, props)
			}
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

	if e.useMarginRailThisFrame {
		e.commentPop = commentPopoverState{}
	} else {
		e.commentPop = commentPopoverState{
			mode:       commentPopThread,
			blockID:    blkID,
			threadID:   threadID,
			quoteText:  quote,
			scope:      scope,
			anchorRect: e.commentPop.anchorRect,
			draftText:  "",
		}
	}
	e.notifyActiveComment(threadID)
	e.invalidate()
}

func (e *BlockEditor) submitCommentReply(threadID string, props contracts.BlockEditorProps) {
	e.submitCommentReplyText(threadID, &e.commentPop.draftText, props)
}

func (e *BlockEditor) submitCommentReplyText(threadID string, draftPtr *string, props contracts.BlockEditorProps) {
	if draftPtr == nil {
		return
	}
	body := strings.TrimSpace(*draftPtr)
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
	*draftPtr = ""
	e.invalidate()
}

func (e *BlockEditor) saveEditedCommentMessage(msgID string) {
	body := strings.TrimSpace(e.commentPop.editingMsgText)
	if body == "" || msgID == "" {
		return
	}
	if e.deps.OnEditCommentMessage != nil {
		if _, err := e.deps.OnEditCommentMessage(msgID, body); err != nil {
			return
		}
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
		if _, err := e.deps.OnResolveComment(threadID, resolved); err != nil {
			return
		}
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
		if err := e.deps.OnDeleteComment(id); err != nil {
			return
		}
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

// --- Anchored Comment Thread Popover & Unified Deduplicated Card Body ---

func (e *BlockEditor) renderCommentPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if props.DisableComments {
		if e.commentPop.mode == commentPopCompose {
			e.closeCommentPopover()
		}
		return
	}
	// In Wide Margin Rail mode, threads and inline/block composers live directly in the right margin!
	if e.useMarginRailThisFrame {
		if e.commentPop.mode == commentPopThread {
			if e.commentPop.threadID != "" && strings.TrimSpace(e.commentPop.draftText) != "" {
				if mp := e.marginReplyDraftPtr(e.commentPop.threadID); mp != nil && strings.TrimSpace(*mp) == "" {
					*mp = e.commentPop.draftText
				}
			}
			editID := e.commentPop.editingMsgID
			editText := e.commentPop.editingMsgText
			editFocus := e.commentPop.focusEditMsg
			marginFocused := e.commentPop.marginFocusedThreadID
			e.commentPop = commentPopoverState{
				editingMsgID:          editID,
				editingMsgText:        editText,
				focusEditMsg:          editFocus,
				marginFocusedThreadID: marginFocused,
			}
		}
		e.hoverPreviewThreadID = ""
		e.hoverPreviewBlockID = ""
		e.hoverPreviewAnchor = ui.Rect{}
		return
	}
	e.commentPop.marginFocusedThreadID = ""

	isHoverPreview := false
	if e.commentPop.mode == commentPopNone {
		if e.hoverPreviewThreadID == "" {
			return
		}
		isHoverPreview = true
	}

	var (
		thread         model.CommentThread
		hasTh          bool
		siblingThreads []model.CommentThread
		siblingIdx     = -1
		isView         = isHoverPreview || e.commentPop.mode == commentPopThread
		targetThreadID = e.commentPop.threadID
		targetBlockID  = e.commentPop.blockID
		anchor         = e.commentPop.anchorRect
	)
	if isHoverPreview {
		targetThreadID = e.hoverPreviewThreadID
		targetBlockID = e.hoverPreviewBlockID
		anchor = e.hoverPreviewAnchor
	}

	if isView {
		thread, hasTh = e.findCommentThread(targetThreadID, props)
		if !hasTh || !e.isVisibleCommentThread(thread, props) {
			if isHoverPreview {
				e.hoverPreviewThreadID = ""
			} else {
				e.closeCommentPopover()
			}
			return
		}
		if r, ok := e.anchorRectForCommentThread(thread); ok && (r.W > 0 || r.H > 0) {
			if isHoverPreview {
				anchor.Y = r.Y
				anchor.H = max(18, r.H)
			} else if e.commentPop.fromGutterPill {
				anchor.Y = r.Y
				anchor.H = max(18, r.H)
				e.commentPop.anchorRect = anchor
			} else {
				anchor = r
				e.commentPop.anchorRect = r
			}
		}
		if targetBlockID != "" && e.doc != nil {
			if blkLoc, okBlk := e.doc.FindBlock(targetBlockID); okBlk && blkLoc.Block != nil {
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

	if !isView && targetBlockID != "" && e.commentBlockRects != nil {
		if br, ok := e.commentBlockRects[targetBlockID]; ok && (br.W > 0 || br.H > 0) {
			anchor.Y = br.Y + e.commentPop.anchorBlockOffsetY
			e.commentPop.anchorRect = anchor
		}
	}

	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.caretAnchorRect(80, 120)
	}

	estH := float32(72)
	if isView {
		estH += float32(len(thread.Messages)) * 52
		if len(siblingThreads) > 1 {
			estH += 34
		}
	}

	promoteHoverToPinned := func() {
		if isHoverPreview {
			e.commentPop = commentPopoverState{
				mode:       commentPopThread,
				blockID:    targetBlockID,
				threadID:   thread.ID,
				anchorRect: anchor,
			}
			e.hoverPreviewThreadID = ""
			e.notifyActiveComment(thread.ID)
		}
	}

	draftPtr := &e.commentPop.draftText
	if isHoverPreview {
		draftPtr = e.marginReplyDraftPtr(thread.ID)
	}
	hasUnsentDraft := draftPtr != nil && strings.TrimSpace(*draftPtr) != ""
	if draftPtr != nil && *draftPtr != "" {
		estH += editorCommentTextareaHeight(*draftPtr, 20, 18, 1, 5, commentPopoverWidth-56, 13) - 20
	}

	ui.Overlay(c, func() {
		left, top, fitH, _ := e.placePopover(c, anchor, design.AlignEnd, commentPopoverWidth, estH, 420)
		popOverlayOpen := false
		pop := design.NewPopover("comment-thread-popover").
			Width(commentPopoverWidth).
			Fit(fitH).
			OnClickOutside(func() {
				if !isHoverPreview && !hasModifiedEdit && !hasUnsentDraft && !popOverlayOpen {
					e.closeCommentPopover()
				}
			}).
			Render(c, func(c *ui.Context) {
				var focusRef *bool
				var dummyFocus bool
				if !isHoverPreview {
					focusRef = &e.commentPop.focusDraft
				} else {
					focusRef = &dummyFocus
				}
				submitFn := func() {
					if isView {
						promoteHoverToPinned()
						e.submitCommentReplyText(thread.ID, draftPtr, props)
					} else {
						e.submitCommentComposer(props)
					}
				}
				popOverlayOpen = e.renderCommentCardBody(c, thread, isView, siblingThreads, siblingIdx, draftPtr, focusRef, submitFn, false, commentPopoverWidth, props)
			})
		pop.Absolute().Left(left).Top(top)
		if isHoverPreview {
			if pop.Hovered() || pop.PressedInside() || e.commentPop.editingMsgID != "" || strings.TrimSpace(*draftPtr) != "" {
				e.hoverPreviewUntil = e.now().Add(240 * time.Millisecond)
				if pop.PressedInside() {
					promoteHoverToPinned()
				}
			} else if e.hoverCommentSpanThisFrame == "" && e.now().After(e.hoverPreviewUntil) {
				e.hoverPreviewThreadID = ""
				e.hoverPreviewBlockID = ""
				e.hoverPreviewAnchor = ui.Rect{}
			}
		}
		e.trackOverlay(pop)
	})
}

func editorCommentTextareaHeight(draft string, baseH, lineH float32, minLines, maxLines int, wrapW, fontSize float32) float32 {
	lines := strings.Count(draft, "\n") + 1
	if wrapW > 24 && strings.TrimSpace(draft) != "" {
		if tl := ui.ShapeText(draft, ui.Font{Family: theme.UIFamily(), Size: fontSize}, wrapW); tl != nil {
			if n := len(tl.Lines()); n > lines {
				lines = n
			}
		}
	}
	lines = max(minLines, min(maxLines, lines))
	return baseH + float32(lines-1)*lineH
}

func (e *BlockEditor) renderCommentCardBody(
	c *ui.Context,
	thread model.CommentThread,
	isView bool,
	siblingThreads []model.CommentThread,
	siblingIdx int,
	draftPtr *string,
	focusDraft *bool,
	submitFn func(),
	inMargin bool,
	cardW float32,
	props contracts.BlockEditorProps,
) bool {
	anyOverlayOpen := false
	if cardW <= 0 {
		cardW = commentPopoverWidth
	}
	editingInThisThread := false
	if isView && e.commentPop.editingMsgID != "" {
		for _, m := range thread.Messages {
			if m.ID == e.commentPop.editingMsgID {
				editingInThisThread = true
				break
			}
		}
	}

	colKey := "comment-pop-col"
	if inMargin && isView {
		colKey = "margin-col-" + thread.ID
	} else if inMargin {
		colKey = "margin-compose-col"
	}

	ui.Column(c).Key(colKey).FillWidth().Children(func() {
		// 1. Multi-thread switcher ONLY when >1 thread shares a narrow gutter badge (zero Resolve/Delete header clutter!)
		if isView && !inMargin && len(siblingThreads) > 1 && siblingIdx >= 0 {
			ui.Row(c).Key("comment-pop-hdr").
				FillWidth().
				Padding(6, 10, 6, 12).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorBorder()).
				Children(func() {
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
				})
		}

		// 2. Thread messages (single Edit + Delete on hover, zero duplicate quote/header clutter)
		if isView && len(thread.Messages) > 0 {
			msgsKey := "comment-pop-msgs"
			if inMargin {
				msgsKey = "margin-msgs-" + thread.ID
			}
			ui.Column(c).Key(msgsKey).
				FillWidth().
				Padding(9, 10, 6, 10).
				Gap(8).
				Children(func() {
					now := e.now()
					for idx, msg := range thread.Messages {
						m := msg
						isFirst := idx == 0 || len(thread.Messages) == 1
						if e.renderPopoverCommentMessage(c, thread.ID, m, isFirst, now, cardW, props.ReadOnly) {
							anyOverlayOpen = true
						}
					}
				})
		}

		// 4. Bottom borderless composer / reply row (hidden while editing a message in this thread)
		if !props.ReadOnly && !editingInThisThread && draftPtr != nil {
			placeholder := "Add a comment…"
			if isView {
				placeholder = "Reply…"
			}
			compKey := "comment-pop-composer"
			taKey := "comment-pop-input:textarea"
			subKey := "comment-pop-submit"
			if inMargin && isView {
				compKey = "margin-composer-" + thread.ID
				taKey = "margin-reply-ta-" + thread.ID
				subKey = "margin-reply-sub-" + thread.ID
			}
			compWrap := ui.Column(c).Key(compKey).
				FillWidth().
				Padding(7, 8, 8, 10).
				Gap(4).
				BorderWidth(boolToBorderTop(isView), 0, 0, 0).
				BorderColor(design.ColorBorder())
			fmtOpen := ui.Local(compWrap, "fmt-open", func() bool { return false })
			replyExpanded := ui.Local(compWrap, "reply-expanded", func() bool { return false })
			replyAutoFocus := ui.Local(compWrap, "reply-autofocus", func() bool { return false })
			activePropTID := strings.TrimSpace(props.ActiveCommentThreadID)
			mountLiveComposer := !inMargin || !isView ||
				*replyExpanded || *replyAutoFocus || *fmtOpen ||
				(focusDraft != nil && *focusDraft) ||
				*draftPtr != "" ||
				(activePropTID != "" && activePropTID == thread.ID)
			compWrap.Children(func() {
				if !mountLiveComposer {
					ui.Row(c).FillWidth().Gap(4).AlignItems(ui.End).Children(func() {
						ui.ButtonBase(c.Key(taKey + "-placeholder")).
							Grow(1).
							MinWidth(0).
							Height(18).
							AlignItems(ui.Center).
							Justify(ui.Start).
							FocusRing(false).
							Cursor(ui.CursorText).
							Label(placeholder).
							OnClick(func() {
								*replyExpanded = true
								*replyAutoFocus = true
								e.notifyActiveComment(thread.ID)
								e.invalidate()
							}).
							Children(func() {
								ui.Text(c, placeholder).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(13).
									FixedLineHeight(18).
									TextColor(design.ColorPlaceholder())
							})
						renderCommentSubmitBtn(c, subKey, false, nil)
					})
					return
				}
				if focusDraft != nil && *focusDraft {
					*replyAutoFocus = true
					*focusDraft = false
				}
				taWrapW := max(float32(60), cardW-80)
				dismissComposer := func() {
					*fmtOpen = false
					*replyExpanded = false
					*replyAutoFocus = false
					if !inMargin || !isView {
						e.closeCommentPopover()
						return
					}
					e.notifyActiveComment("")
					targetID := e.findBlockIDForCommentThread(thread)
					if targetID == "" {
						targetID = e.focusedBlockID
					}
					if e.doc != nil {
						if targetID != "" {
							if loc, ok := e.doc.FindBlock(targetID); ok && loc.Block != nil {
								e.focusBlockWithCaret(loc.Block, false)
								e.invalidate()
								return
							}
						}
						if len(e.doc.Blocks) > 0 {
							e.focusBlockWithCaret(e.doc.Blocks[0], false)
						}
					}
					e.invalidate()
				}
				var compRes CommentComposerResult
				ui.Row(c).FillWidth().Gap(4).AlignItems(ui.End).Children(func() {
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						compRes = RenderCommentRichComposer(c, CommentComposerConfig{
							Key:          taKey,
							Draft:        draftPtr,
							Label:        placeholder,
							Placeholder:  placeholder,
							FontSize:     13,
							LineHeight:   18,
							MinLines:     1,
							MaxLines:     6,
							WrapWidth:    taWrapW,
							AutoFocus:    replyAutoFocus,
							ClearOnEsc:   !inMargin || !isView,
							ShowFmtStrip: *fmtOpen,
							OnSubmit: func() {
								if submitFn != nil {
									submitFn()
									if *draftPtr == "" {
										*fmtOpen = false
										*replyExpanded = false
									}
								}
							},
							OnEscape:     dismissComposer,
							OnInvalidate: e.invalidate,
							TrackOverlay: e.trackOverlay,
						})
					})
					if compRes.FocusLeft && inMargin && isView && *draftPtr == "" && !*fmtOpen && !compRes.OverlayOpen {
						*replyExpanded = false
					}
					if compRes.OverlayOpen {
						anyOverlayOpen = true
					}
					showFmtToggle := compRes.Focused || compRes.HasDraft || *fmtOpen || !isView
					fmtSlot := ui.Box(c).Size(22, 26).Center().Shrink(0)
					if showFmtToggle {
						fmtSlot.Children(func() {
							design.GhostButton(subKey + "-fmt").
								Size(design.ButtonXs).
								Width(22).
								Height(26).
								Icon("type").
								Selected(*fmtOpen).
								KeepFocus().
								Tooltip("Text formatting (⌘B, ⌘I, ⌘E, ⌘K)").
								OnClick(func() {
									*fmtOpen = !*fmtOpen
									e.invalidate()
								}).
								Render(c).
								Label("Formatting")
						})
					}
					canSubmit := strings.TrimSpace(*draftPtr) != ""
					renderCommentSubmitBtn(c, subKey, canSubmit, func() {
						if submitFn != nil {
							submitFn()
							if *draftPtr == "" {
								*fmtOpen = false
								*replyExpanded = false
							}
						}
					})
				})
			})
		}
	})
	return anyOverlayOpen
}

func (e *BlockEditor) renderPopoverCommentMessage(
	c *ui.Context,
	threadID string,
	m model.CommentMessage,
	closesThreadOnDelete bool,
	now time.Time,
	cardW float32,
	readOnly bool,
) bool {
	overlayOpen := false
	msgBox := ui.Column(c).Key("cmsg-" + m.ID).FillWidth().Gap(3)
	hovered := msgBox.Hovered()
	msgBox.Children(func() {
		// Fixed 22pt header height + reserved right action slot ensures 0pt vertical/horizontal jitter on hover.
		ui.Row(c).FillWidth().Height(22).AlignItems(ui.Center).Gap(6).Children(func() {
			renderAuthorAvatar(c, m.Author, 20)
			ui.Text(c, authorOrDefault(m.Author)).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(12).
				FontWeight(600).
				TextColor(design.ColorForeground())
			ui.Text(c, formatCommentRelTime(m.CreatedAt, now)).
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(11).
				TextColor(design.ColorMutedForeground())

			if !readOnly {
				showActions := hovered && e.commentPop.editingMsgID == ""
				actionOp := float32(0)
				if showActions {
					actionOp = 1
				}
				actionRow := ui.Row(c).Key("cmsg-actions-" + m.ID).
					Height(24).
					MinWidth(52).
					Justify(ui.End).
					Gap(2).
					AlignItems(ui.Center).
					Shrink(0)
				design.AnimateOpacity(c, actionRow, actionOp)
				if !showActions {
					actionRow.IgnoreInput(true)
				}
				actionRow.Children(func() {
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

					delTarget := m.ID
					delLabel := "Delete reply"
					if closesThreadOnDelete && threadID != "" {
						delTarget = threadID
						delLabel = "Delete comment"
					}
					design.GhostButton("cmsg-del-" + m.ID).
						Size(design.ButtonXs).
						Icon("bin").
						Tooltip(delLabel).
						OnClick(func() {
							e.deleteCommentFromPopover(delTarget, closesThreadOnDelete)
						}).
						Render(c).
						Label(delLabel)
				})
			}
		})

		if e.commentPop.editingMsgID == m.ID {
			editCol := ui.Column(c).Key("cmsg-edit-box-"+m.ID).FillWidth().Padding(2, 0, 0, 26).Gap(6)
			var editRes CommentComposerResult
			editWrapW := max(float32(60), cardW-64)
			editCol.Children(func() {
				fieldBox := ui.Box(c).Key("cmsg-edit-field-" + m.ID).
					FillWidth().
					Radius(6).
					Transition(design.WithMotion(c, design.TransitionColors()))
				fieldBox.Children(func() {
					editRes = RenderCommentRichComposer(c, CommentComposerConfig{
						Key:          "cmsg-edit-ta-" + m.ID,
						Draft:        &e.commentPop.editingMsgText,
						Label:        "Edit comment text",
						Placeholder:  "Edit comment…",
						FontSize:     12.5,
						LineHeight:   17,
						MinLines:     2,
						MaxLines:     6,
						WrapWidth:    editWrapW,
						PadX:         6,
						PadY:         4,
						AutoFocus:    &e.commentPop.focusEditMsg,
						ClearOnEsc:   false,
						ShowFmtStrip: true,
						OnSubmit: func() {
							e.saveEditedCommentMessage(m.ID)
						},
						OnEscape: func() {
							e.commentPop.editingMsgID = ""
							e.commentPop.editingMsgText = ""
							e.invalidate()
						},
						OnInvalidate: e.invalidate,
						TrackOverlay: e.trackOverlay,
					})
				})
				design.ApplyFieldSurface(fieldBox, fieldBox.Hovered(), editRes.Focused, false)
				if editRes.OverlayOpen {
					overlayOpen = true
				}
				canSaveEdit := strings.TrimSpace(e.commentPop.editingMsgText) != ""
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
						Disabled(!canSaveEdit).
						OnClick(func() {
							e.saveEditedCommentMessage(m.ID)
						}).
						Render(c)
				})
			})
			// Preserve modified edits on accidental outside click; only auto-dismiss if unchanged.
			unchanged := strings.TrimSpace(e.commentPop.editingMsgText) == strings.TrimSpace(m.Body)
			if unchanged && !editRes.OverlayOpen && (editCol.PressedOutside() || editRes.FocusLeft) {
				e.commentPop.editingMsgID = ""
				e.commentPop.editingMsgText = ""
				e.invalidate()
			}
		} else {
			ui.Box(c).FillWidth().Padding(0, 0, 0, 26).Children(func() {
				RenderCommentMarkdown(c, "cmsg-md-"+m.ID, m.Body, CommentBodyOptions{
					FontSize:   13,
					LineHeight: 18,
				})
			})
		}
	})
	return overlayOpen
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
	iconCol := design.ColorBrandAccentForeground()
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

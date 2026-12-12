package editor

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	maxHistorySteps        = 200
	defaultMaxHistoryBytes = 32 << 20
	coalesceWindow         = time.Second
)

var (
	blockIDSeq                      atomic.Uint64
	astGenSeq                       atomic.Uint64
	decodeFullLosslessFallbackCount atomic.Int64
)

func nextBlockID() string {
	return "blk_" + strconv.FormatUint(blockIDSeq.Add(1), 36)
}

func nextASTGen() uint64 {
	return astGenSeq.Add(1)
}

// Mark represents a Tiptap/ProseMirror inline mark (bold, italic, strike, underline,
// code, link, textStyle, highlight, or any unrecognized mark preserved losslessly).
type Mark struct {
	Type    string          `json:"type"`
	Attrs   map[string]any  `json:"attrs,omitempty"`
	RawJSON json.RawMessage `json:"-"`
}

// Clone deep-copies the mark.
func (m Mark) Clone() Mark {
	out := Mark{
		Type:  m.Type,
		Attrs: cloneAttrMap(m.Attrs),
	}
	if len(m.RawJSON) > 0 {
		out.RawJSON = bytes.Clone(m.RawJSON)
	}
	return out
}

// InlineNode represents an inline ProseMirror node (text, hardBreak, inlineMath,
// noteLink, or an unrecognized inline node preserved verbatim in RawJSON).
type InlineNode struct {
	Type    string          `json:"type"`
	Text    string          `json:"text,omitempty"`
	Marks   []Mark          `json:"marks,omitempty"`
	Attrs   map[string]any  `json:"attrs,omitempty"`
	RawJSON json.RawMessage `json:"-"`
}

// Clone deep-copies the inline node.
func (in InlineNode) Clone() InlineNode {
	out := InlineNode{
		Type:  in.Type,
		Text:  in.Text,
		Attrs: cloneAttrMap(in.Attrs),
	}
	if len(in.Marks) > 0 {
		out.Marks = make([]Mark, len(in.Marks))
		for i, m := range in.Marks {
			out.Marks[i] = m.Clone()
		}
	}
	if len(in.RawJSON) > 0 {
		out.RawJSON = bytes.Clone(in.RawJSON)
	}
	return out
}

func attrValuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	switch va := a.(type) {
	case string:
		if vb, ok := b.(string); ok {
			return va == vb
		}
	case bool:
		if vb, ok := b.(bool); ok {
			return va == vb
		}
	case float64:
		if vb, ok := b.(float64); ok {
			return va == vb
		}
	case int:
		if vb, ok := b.(int); ok {
			return va == vb
		}
	case int64:
		if vb, ok := b.(int64); ok {
			return va == vb
		}
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func attrMapsEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok {
			return false
		}
		if !attrValuesEqual(va, vb) {
			return false
		}
	}
	return true
}

func inlineSlicesEqual(a, b []InlineNode) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || a[i].Text != b[i].Text || !bytes.Equal(a[i].RawJSON, b[i].RawJSON) {
			return false
		}
		if len(a[i].Marks) != len(b[i].Marks) || !attrMapsEqual(a[i].Attrs, b[i].Attrs) {
			return false
		}
		for j := range a[i].Marks {
			ma, mb := a[i].Marks[j], b[i].Marks[j]
			if ma.Type != mb.Type || !bytes.Equal(ma.RawJSON, mb.RawJSON) || !attrMapsEqual(ma.Attrs, mb.Attrs) {
				return false
			}
		}
	}
	return true
}

// BlockNode represents a ProseMirror block node in the Calm native block editor AST.
// All known Mote block types are decoded into structured Inlines/Children/Attrs,
// while unrecognized block types are preserved verbatim via RawJSON so round-tripping
// never loses user data.
type BlockNode struct {
	ID         string
	Type       string
	Attrs      map[string]any
	Inlines    []InlineNode
	Children   []*BlockNode
	RawJSON    json.RawMessage
	cachedJSON []byte `json:"-"` // unexported cached serialized ProseMirror JSON; cleared on copy/mutation
	ownerGen   uint64 `json:"-"` // non-zero DocumentAST.gen exclusively owning this node for CoW writes
}

// DocumentAST is the root native AST corresponding to a Tiptap {"type":"doc",...} JSON document.
type DocumentAST struct {
	Attrs    map[string]any
	Blocks   []*BlockNode
	idIndex  map[string]BlockLocation
	gen      uint64 // non-zero unique generation for exclusive CoW ownership of matching BlockNodes
	cowEpoch uint64 // identifies the contiguous structural topology shared across CoW snapshots
	shared   bool   // true when any subtree may be structurally shared with another DocumentAST snapshot
}

// InvalidateIndex drops the lazy block-ID lookup map so the next FindBlock rebuilds it.
func (d *DocumentAST) InvalidateIndex() {
	if d != nil {
		d.idIndex = nil
	}
}

// Clone returns an immutable deep copy of the document AST (preserving stable BlockNode IDs).
func (d *DocumentAST) Clone() *DocumentAST {
	if d == nil {
		return NewEmptyDocumentAST()
	}
	out := &DocumentAST{
		Attrs:  cloneAttrMap(d.Attrs),
		Blocks: make([]*BlockNode, len(d.Blocks)),
	}
	for i, b := range d.Blocks {
		out.Blocks[i] = b.Clone()
	}
	return out
}

// Clone returns a deep copy of the block preserving its runtime ID.
func (b *BlockNode) Clone() *BlockNode {
	if b == nil {
		return nil
	}
	out := &BlockNode{
		ID:    b.ID,
		Type:  b.Type,
		Attrs: cloneAttrMap(b.Attrs),
	}
	if len(b.Inlines) > 0 {
		out.Inlines = make([]InlineNode, len(b.Inlines))
		for i, in := range b.Inlines {
			out.Inlines[i] = in.Clone()
		}
	}
	if len(b.Children) > 0 {
		out.Children = make([]*BlockNode, len(b.Children))
		for i, ch := range b.Children {
			out.Children[i] = ch.Clone()
		}
	}
	if len(b.RawJSON) > 0 {
		out.RawJSON = bytes.Clone(b.RawJSON)
	}
	return out
}

func (b *BlockNode) cloneShallowSnapshot(children []*BlockNode) *BlockNode {
	if b == nil {
		return nil
	}
	out := &BlockNode{
		ID:         b.ID,
		Type:       b.Type,
		Attrs:      cloneAttrMap(b.Attrs),
		Inlines:    cloneInlineSlice(b.Inlines),
		Children:   children,
		cachedJSON: b.cachedJSON,
	}
	if len(b.RawJSON) > 0 {
		out.RawJSON = bytes.Clone(b.RawJSON)
	}
	return out
}

func (b *BlockNode) invalidateCachedJSON() {
	if b != nil {
		b.cachedJSON = nil
	}
}

func invalidateBlockSubtreeCachedJSON(b *BlockNode) {
	if b == nil || (len(b.cachedJSON) == 0 && len(b.Children) == 0) {
		return
	}
	b.cachedJSON = nil
	for _, ch := range b.Children {
		invalidateBlockSubtreeCachedJSON(ch)
	}
}

func (d *DocumentAST) invalidateAllCachedJSON() {
	if d == nil {
		return
	}
	for _, b := range d.Blocks {
		invalidateBlockSubtreeCachedJSON(b)
	}
}

func invalidateLocationCachedJSON(loc *BlockLocation) {
	if loc == nil {
		return
	}
	for _, anc := range loc.Ancestors {
		if anc != nil {
			anc.cachedJSON = nil
		}
	}
	if loc.Block != nil {
		loc.Block.cachedJSON = nil
	}
}

func (d *DocumentAST) invalidateCachedJSONPath(blockID string) {
	if d == nil || blockID == "" {
		return
	}
	if loc, ok := d.FindBlock(blockID); ok {
		invalidateLocationCachedJSON(loc)
	}
}

func findLocationPath(d *DocumentAST, loc *BlockLocation) ([]*BlockNode, []int, bool) {
	depth := len(loc.Ancestors)
	nodes := make([]*BlockNode, depth+1)
	indices := make([]int, depth+1)
	cur := d.Blocks
	for i, anc := range loc.Ancestors {
		idx := -1
		if d.idIndex != nil {
			if aLoc, ok := d.idIndex[anc.ID]; ok && aLoc.Index >= 0 && aLoc.Index < len(cur) && cur[aLoc.Index] == anc {
				idx = aLoc.Index
			}
		}
		if idx < 0 {
			idx = slices.Index(cur, anc)
		}
		if idx < 0 {
			return nil, nil, false
		}
		nodes[i] = anc
		indices[i] = idx
		cur = anc.Children
	}
	if loc.Index < 0 || loc.Index >= len(cur) || cur[loc.Index] != loc.Block {
		return nil, nil, false
	}
	nodes[depth] = loc.Block
	indices[depth] = loc.Index
	return nodes, indices, true
}

func pathAllOwned(nodes []*BlockNode, gen uint64) bool {
	if gen == 0 {
		return false
	}
	for _, n := range nodes {
		if n == nil || n.ownerGen != gen {
			return false
		}
	}
	return true
}

func buildSnapshotPath(pathNodes []*BlockNode, pathIndices []int) ([]*BlockNode, int64) {
	depth := len(pathNodes) - 1
	snapNodes := make([]*BlockNode, len(pathNodes))
	var leafChildren []*BlockNode
	if len(pathNodes[depth].Children) > 0 {
		leafChildren = slices.Clone(pathNodes[depth].Children)
	}
	snapNodes[depth] = pathNodes[depth].cloneShallowSnapshot(leafChildren)
	var ancestorBytes int64
	for i := depth - 1; i >= 0; i-- {
		ch := slices.Clone(pathNodes[i].Children)
		ch[pathIndices[i+1]] = snapNodes[i+1]
		snapNodes[i] = pathNodes[i].cloneShallowSnapshot(ch)
		ancestorBytes += estimateBlockShallowBytes(snapNodes[i])
	}
	return snapNodes, ancestorBytes
}

func (h *HistoryStack) rewriteSharedPath(d *DocumentAST, pathNodes, snapNodes []*BlockNode, pathIndices []int) bool {
	epoch := d.cowEpoch
	rootLen := len(d.Blocks)
	checkLen := func(entries []historyEntry) bool {
		for i := range entries {
			doc := entries[i].Doc
			if doc == nil || !doc.shared || doc.cowEpoch != epoch {
				continue
			}
			cur := doc.Blocks
			if len(cur) != rootLen {
				return false
			}
			for lvl := 0; lvl < len(pathIndices)-1; lvl++ {
				idx := pathIndices[lvl]
				if idx < 0 || idx >= len(cur) {
					return false
				}
				if cur[idx] == pathNodes[lvl] {
					break
				}
				if cur[idx] == nil || len(cur[idx].Children) != len(pathNodes[lvl].Children) {
					return false
				}
				cur = cur[idx].Children
			}
		}
		return true
	}
	if epoch == 0 || !checkLen(h.undo) || !checkLen(h.redo) {
		return false
	}
	rewrite := func(entries []historyEntry) {
		for i := range entries {
			doc := entries[i].Doc
			if doc == nil || !doc.shared || doc.cowEpoch != epoch {
				continue
			}
			doc.idIndex = nil
			cur := doc.Blocks
			for lvl, idx := range pathIndices {
				if idx < 0 || idx >= len(cur) {
					break
				}
				if cur[idx] == pathNodes[lvl] {
					cur[idx] = snapNodes[lvl]
					break
				}
				if cur[idx] == nil {
					break
				}
				cur = cur[idx].Children
			}
		}
	}
	rewrite(h.undo)
	rewrite(h.redo)
	return true
}

// cowSnapshotForBlockEdit creates a structurally shared pre-edit snapshot `before` for mutating
// blockID in place while keeping live *BlockNode pointers and d.idIndex stable in d. Only the
// modified node and its ancestor chain are copied (plus a shallow copy of d.Blocks), and any
// active CoW snapshots in h sharing a node along that path are repointed to the immutable copy.
func (h *HistoryStack) cowSnapshotForBlockEdit(d *DocumentAST, blockID string) (before *DocumentAST, target *BlockNode, pathOverhead int64) {
	if d == nil || blockID == "" {
		return nil, nil, 0
	}
	loc, ok := d.FindBlock(blockID)
	if !ok || loc.Block == nil {
		return nil, nil, 0
	}
	pathNodes, pathIndices, ok := findLocationPath(d, loc)
	if !ok {
		d.InvalidateIndex()
		loc, ok = d.FindBlock(blockID)
		if !ok || loc.Block == nil {
			return nil, nil, 0
		}
		pathNodes, pathIndices, ok = findLocationPath(d, loc)
		if !ok {
			return nil, nil, 0
		}
	}
	snapNodes, ancBytes := buildSnapshotPath(pathNodes, pathIndices)
	if d.shared && !pathAllOwned(pathNodes, d.gen) {
		if !h.rewriteSharedPath(d, pathNodes, snapNodes, pathIndices) {
			before = h.detachFromLive(d)
			invalidateLocationCachedJSON(loc)
			return before, loc.Block, estimateDocumentBytes(before)
		}
	}
	if d.cowEpoch == 0 {
		d.cowEpoch = nextASTGen()
	}
	beforeBlocks := slices.Clone(d.Blocks)
	beforeBlocks[pathIndices[0]] = snapNodes[0]
	before = &DocumentAST{
		Attrs:    cloneAttrMap(d.Attrs),
		Blocks:   beforeBlocks,
		gen:      0,
		cowEpoch: d.cowEpoch,
		shared:   true,
	}
	newGen := nextASTGen()
	d.gen = newGen
	d.shared = true
	for _, n := range pathNodes {
		n.ownerGen = newGen
		n.cachedJSON = nil
	}
	pathOverhead = 64 + int64(len(beforeBlocks))*8 + ancBytes
	return before, loc.Block, pathOverhead
}

// ensureBlockWritableInLive guarantees that mutating blockID in place on d cannot alias any
// snapshot stored in h (without changing live *BlockNode pointers) and clears cachedJSON along
// its ancestor path. Coalesced repeat edits on the exclusively owned path execute in O(depth)
// with zero allocations.
func (h *HistoryStack) ensureBlockWritableInLive(d *DocumentAST, blockID string) *BlockNode {
	if d == nil || blockID == "" {
		return nil
	}
	loc, ok := d.FindBlock(blockID)
	if !ok || loc.Block == nil {
		return nil
	}
	if !d.shared {
		invalidateLocationCachedJSON(loc)
		return loc.Block
	}
	pathNodes, pathIndices, ok := findLocationPath(d, loc)
	if !ok {
		d.InvalidateIndex()
		loc, ok = d.FindBlock(blockID)
		if !ok || loc.Block == nil {
			return nil
		}
		pathNodes, pathIndices, ok = findLocationPath(d, loc)
		if !ok {
			_ = h.detachFromLive(d)
			invalidateLocationCachedJSON(loc)
			return loc.Block
		}
	}
	if pathAllOwned(pathNodes, d.gen) {
		for _, n := range pathNodes {
			n.cachedJSON = nil
		}
		return loc.Block
	}
	snapNodes, _ := buildSnapshotPath(pathNodes, pathIndices)
	if !h.rewriteSharedPath(d, pathNodes, snapNodes, pathIndices) {
		_ = h.detachFromLive(d)
		invalidateLocationCachedJSON(loc)
		return loc.Block
	}
	if d.gen == 0 {
		d.gen = nextASTGen()
	}
	for _, n := range pathNodes {
		n.ownerGen = d.gen
		n.cachedJSON = nil
	}
	return loc.Block
}

func estimateAttrValueBytes(v any) int64 {
	switch tv := v.(type) {
	case nil:
		return 0
	case string:
		return 16 + int64(len(tv))
	case map[string]any:
		return estimateAttrMapBytes(tv)
	case []any:
		n := int64(24) + int64(len(tv))*16
		for _, item := range tv {
			n += estimateAttrValueBytes(item)
		}
		return n
	case []int:
		return 24 + int64(len(tv))*8
	case []float64:
		return 24 + int64(len(tv))*8
	default:
		return 16
	}
}

func estimateAttrMapBytes(m map[string]any) int64 {
	if len(m) == 0 {
		return 0
	}
	n := int64(48)
	for k, v := range m {
		n += 32 + int64(len(k)) + estimateAttrValueBytes(v)
	}
	return n
}

func estimateBlockShallowBytes(b *BlockNode) int64 {
	if b == nil {
		return 0
	}
	n := int64(128) + int64(len(b.ID)+len(b.Type)+len(b.RawJSON)+len(b.cachedJSON))
	n += int64(len(b.Children)) * 8
	n += estimateAttrMapBytes(b.Attrs)
	for i := range b.Inlines {
		in := &b.Inlines[i]
		n += 64 + int64(len(in.Type)+len(in.Text)+len(in.RawJSON)) + estimateAttrMapBytes(in.Attrs)
		for j := range in.Marks {
			m := &in.Marks[j]
			n += 48 + int64(len(m.Type)+len(m.RawJSON)) + estimateAttrMapBytes(m.Attrs)
		}
	}
	return n
}

func estimateDocumentBytes(doc *DocumentAST) int64 {
	if doc == nil {
		return 0
	}
	total := int64(64) + estimateAttrMapBytes(doc.Attrs) + int64(len(doc.Blocks))*8
	if !doc.shared {
		var walk func(nodes []*BlockNode)
		walk = func(nodes []*BlockNode) {
			for _, b := range nodes {
				if b == nil {
					continue
				}
				total += estimateBlockShallowBytes(b)
				if len(b.Children) > 0 {
					walk(b.Children)
				}
			}
		}
		walk(doc.Blocks)
		return total
	}
	seen := make(map[*BlockNode]struct{}, len(doc.Blocks))
	var walkShared func(nodes []*BlockNode)
	walkShared = func(nodes []*BlockNode) {
		for _, b := range nodes {
			if b == nil {
				continue
			}
			if _, ok := seen[b]; ok {
				continue
			}
			seen[b] = struct{}{}
			total += estimateBlockShallowBytes(b)
			if len(b.Children) > 0 {
				walkShared(b.Children)
			}
		}
	}
	walkShared(doc.Blocks)
	return total
}

// CloneWithNewIDs returns a deep copy of the block with fresh runtime IDs and stripped
// persisted comment identifiers (Attrs["id"] and inline comment marks) for duplication.
func (b *BlockNode) CloneWithNewIDs() *BlockNode {
	cp := b.Clone()
	reassignBlockIDs(cp)
	return cp
}

func cloneForConversion(b *BlockNode) *BlockNode {
	cp := b.Clone()
	reassignRuntimeIDs(cp)
	return cp
}

func reassignRuntimeIDs(b *BlockNode) {
	if b == nil {
		return
	}
	b.ID = nextBlockID()
	for _, ch := range b.Children {
		reassignRuntimeIDs(ch)
	}
}

func reassignBlockIDs(b *BlockNode) {
	if b == nil {
		return
	}
	b.ID = nextBlockID()
	if b.Attrs != nil {
		delete(b.Attrs, "id")
		if len(b.Attrs) == 0 {
			b.Attrs = nil
		}
	}
	for i := range b.Inlines {
		if len(b.Inlines[i].Marks) == 0 {
			continue
		}
		var kept []Mark
		for _, m := range b.Inlines[i].Marks {
			if m.Type == "comment" {
				continue
			}
			kept = append(kept, m)
		}
		if len(kept) != len(b.Inlines[i].Marks) {
			b.Inlines[i].Marks = kept
		}
	}
	for _, ch := range b.Children {
		reassignBlockIDs(ch)
	}
}

// NewEmptyDocumentAST returns a valid document with a single empty paragraph.
func NewEmptyDocumentAST() *DocumentAST {
	return &DocumentAST{
		Blocks: []*BlockNode{NewParagraphBlock("")},
	}
}

// --- Constructors for all Mote block types ---

func NewParagraphBlock(text string) *BlockNode {
	b := &BlockNode{ID: nextBlockID(), Type: "paragraph"}
	if text != "" {
		b.Inlines = []InlineNode{{Type: "text", Text: text}}
	}
	return b
}

func NewHeadingBlock(level int, text string) *BlockNode {
	level = clampInt(level, 1, 6)
	b := &BlockNode{
		ID:    nextBlockID(),
		Type:  "heading",
		Attrs: map[string]any{"level": level},
	}
	if text != "" {
		b.Inlines = []InlineNode{{Type: "text", Text: text}}
	}
	return b
}

func NewToggleHeadingBlock(level int, summary string, open bool) *BlockNode {
	level = clampInt(level, 1, 6)
	sum := &BlockNode{ID: nextBlockID(), Type: "toggleHeadingSummary"}
	if summary != "" {
		sum.Inlines = []InlineNode{{Type: "text", Text: summary}}
	}
	content := &BlockNode{
		ID:   nextBlockID(),
		Type: "toggleHeadingContent",
	}
	return &BlockNode{
		ID:       nextBlockID(),
		Type:     "toggleHeading",
		Attrs:    map[string]any{"level": level, "open": open},
		Children: []*BlockNode{sum, content},
	}
}

func NewToggleBlock(summary string, open bool) *BlockNode {
	sum := &BlockNode{ID: nextBlockID(), Type: "toggleHeadingSummary"}
	if summary != "" {
		sum.Inlines = []InlineNode{{Type: "text", Text: summary}}
	}
	content := &BlockNode{
		ID:   nextBlockID(),
		Type: "toggleHeadingContent",
	}
	return &BlockNode{
		ID:       nextBlockID(),
		Type:     "toggleBlock",
		Attrs:    map[string]any{"open": open},
		Children: []*BlockNode{sum, content},
	}
}

func NewBulletListBlock(items ...string) *BlockNode {
	if len(items) == 0 {
		items = []string{""}
	}
	children := make([]*BlockNode, len(items))
	for i, txt := range items {
		children[i] = &BlockNode{
			ID:       nextBlockID(),
			Type:     "listItem",
			Children: []*BlockNode{NewParagraphBlock(txt)},
		}
	}
	return &BlockNode{ID: nextBlockID(), Type: "bulletList", Children: children}
}

func NewOrderedListBlock(start int, items ...string) *BlockNode {
	if start < 1 {
		start = 1
	}
	if len(items) == 0 {
		items = []string{""}
	}
	children := make([]*BlockNode, len(items))
	for i, txt := range items {
		children[i] = &BlockNode{
			ID:       nextBlockID(),
			Type:     "listItem",
			Children: []*BlockNode{NewParagraphBlock(txt)},
		}
	}
	return &BlockNode{
		ID:       nextBlockID(),
		Type:     "orderedList",
		Attrs:    map[string]any{"start": start},
		Children: children,
	}
}

func NewTaskListBlock(checked bool, text string) *BlockNode {
	return &BlockNode{
		ID:   nextBlockID(),
		Type: "taskList",
		Children: []*BlockNode{
			{
				ID:       nextBlockID(),
				Type:     "taskItem",
				Attrs:    map[string]any{"checked": checked},
				Children: []*BlockNode{NewParagraphBlock(text)},
			},
		},
	}
}

func NewBlockquoteBlock(text string) *BlockNode {
	return &BlockNode{
		ID:       nextBlockID(),
		Type:     "blockquote",
		Children: []*BlockNode{NewParagraphBlock(text)},
	}
}

func NewCalloutBlock(variant, emoji, text string) *BlockNode {
	variant = normalizeCalloutVariant(variant)
	if emoji == "" {
		emoji = defaultCalloutEmoji(variant)
	}
	return &BlockNode{
		ID:       nextBlockID(),
		Type:     "callout",
		Attrs:    map[string]any{"variant": variant, "emoji": emoji},
		Children: []*BlockNode{NewParagraphBlock(text)},
	}
}

func NewCodeBlock(language, code string) *BlockNode {
	lang := tiptap.NormalizeCodeLanguage(language)
	b := &BlockNode{
		ID:    nextBlockID(),
		Type:  "codeBlock",
		Attrs: map[string]any{"language": lang},
	}
	if code != "" {
		b.Inlines = []InlineNode{{Type: "text", Text: code}}
	}
	return b
}

func NewHorizontalRuleBlock() *BlockNode {
	return &BlockNode{ID: nextBlockID(), Type: "horizontalRule"}
}

func NewBlockMathBlock(latex string) *BlockNode {
	return &BlockNode{
		ID:    nextBlockID(),
		Type:  "blockMath",
		Attrs: map[string]any{"latex": latex},
	}
}

// NewHTMLBlock creates a pure-preview rendered HTML block node.
func NewHTMLBlock(rawHTML string) *BlockNode {
	return NewHTMLBlockWithState(rawHTML, "")
}

// NewHTMLBlockWithState creates a pure-preview rendered HTML block node with optional JSON state.
func NewHTMLBlockWithState(rawHTML, stateJSON string) *BlockNode {
	attrs := map[string]any{"html": rawHTML}
	if trimmed := strings.TrimSpace(stateJSON); trimmed != "" && trimmed != "{}" {
		attrs["state"] = trimmed
	}
	return &BlockNode{
		ID:    nextBlockID(),
		Type:  "htmlBlock",
		Attrs: attrs,
	}
}

func NewTableBlock(rows, cols int) *BlockNode {
	rows = max(2, rows)
	cols = max(2, cols)
	rowNodes := make([]*BlockNode, rows)
	for r := 0; r < rows; r++ {
		cells := make([]*BlockNode, cols)
		cellType := "tableCell"
		if r == 0 {
			cellType = "tableHeader"
		}
		for c := 0; c < cols; c++ {
			cells[c] = &BlockNode{
				ID:       nextBlockID(),
				Type:     cellType,
				Children: []*BlockNode{NewParagraphBlock("")},
			}
		}
		rowNodes[r] = &BlockNode{ID: nextBlockID(), Type: "tableRow", Children: cells}
	}
	return &BlockNode{ID: nextBlockID(), Type: "table", Children: rowNodes}
}

func NewImageBlock(sha256 string, width, height *int, caption string) *BlockNode {
	attrs := map[string]any{
		"sha256":  strings.ToLower(strings.TrimSpace(sha256)),
		"caption": caption,
	}
	if width != nil && *width > 0 {
		attrs["width"] = *width
	}
	if height != nil && *height > 0 {
		attrs["height"] = *height
	}
	return &BlockNode{ID: nextBlockID(), Type: "moteImage", Attrs: attrs}
}

func NewAttachmentBlock(sha256, filename string, sizeBytes int64, mimeType string) *BlockNode {
	return &BlockNode{
		ID:   nextBlockID(),
		Type: "moteAttachment",
		Attrs: map[string]any{
			"sha256":    strings.ToLower(strings.TrimSpace(sha256)),
			"filename":  filename,
			"sizeBytes": sizeBytes,
			"mimeType":  mimeType,
		},
	}
}

func NewWhiteboardBlock(wbID, title string, height int) *BlockNode {
	if height <= 0 {
		height = 280
	}
	return &BlockNode{
		ID:   nextBlockID(),
		Type: "moteWhiteboard",
		Attrs: map[string]any{
			"whiteboardId": wbID,
			"title":        title,
			"height":       height,
		},
	}
}

// NewCollectionBlock creates a document-embedded live Collection view block.
func NewCollectionBlock(databaseID, title string) *BlockNode {
	return &BlockNode{
		ID:   nextBlockID(),
		Type: "moteCollection",
		Attrs: map[string]any{
			"databaseId": databaseID,
			"title":      title,
		},
	}
}

// NewEmbedBlock creates a note/section transclusion block (`![[Target#Heading]]`).
func NewEmbedBlock(target, heading, blockID string) *BlockNode {
	return &BlockNode{
		ID:   nextBlockID(),
		Type: "moteEmbed",
		Attrs: map[string]any{
			"target":  strings.TrimSpace(target),
			"heading": strings.TrimSpace(heading),
			"blockId": strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(blockID), "^")),
		},
	}
}

// --- Lossless JSON Decode & Encode ---

type pmDocMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type pmDocNode struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Text    string         `json:"text,omitempty"`
	Marks   []pmDocMark    `json:"marks,omitempty"`
	Content []pmDocNode    `json:"content,omitempty"`
}

type rawPMNode struct {
	Type    string            `json:"type"`
	Attrs   map[string]any    `json:"attrs,omitempty"`
	Text    string            `json:"text,omitempty"`
	Marks   []json.RawMessage `json:"marks,omitempty"`
	Content []json.RawMessage `json:"content,omitempty"`
}

func isKnownMarkType(t string) bool {
	switch t {
	case "bold", "italic", "strike", "underline", "code", "link", "textStyle", "highlight", "comment":
		return true
	default:
		return false
	}
}

func isKnownBlockType(t string) bool {
	switch t {
	case "paragraph", "heading", "toggleHeading", "toggleHeadingSummary", "toggleHeadingContent",
		"toggleBlock", "toggleBlockSummary", "toggleBlockContent",
		"bulletList", "orderedList", "listItem", "taskList", "taskItem",
		"blockquote", "callout", "codeBlock", "horizontalRule",
		"table", "tableRow", "tableHeader", "tableCell",
		"blockMath", "htmlBlock", "moteImage", "moteAttachment", "moteWhiteboard", "moteCollection", "moteEmbed",
		"columnList", "column":
		return true
	default:
		return false
	}
}

func isInlineBearingBlock(t string) bool {
	switch t {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary", "codeBlock":
		return true
	default:
		return false
	}
}

func isKnownInlineType(t string) bool {
	switch t {
	case "text", "hardBreak", "inlineMath", "noteLink":
		return true
	default:
		return false
	}
}

// DecodeDocument decodes a Tiptap ProseMirror JSON document into a lossless DocumentAST.
// Empty or invalid inputs fall back safely to an empty document with one paragraph.
func DecodeDocument(raw json.RawMessage) *DocumentAST {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return NewEmptyDocumentAST()
	}
	if trimmed[0] == '"' {
		var unwrapped string
		if err := json.Unmarshal(trimmed, &unwrapped); err == nil {
			trimmed = bytes.TrimSpace([]byte(unwrapped))
		}
	}
	var root pmDocNode
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return decodeDocumentLosslessRaw(trimmed)
	}
	if root.Type != "doc" {
		return NewEmptyDocumentAST()
	}
	doc := &DocumentAST{
		Attrs:  root.Attrs,
		Blocks: make([]*BlockNode, 0, len(root.Content)),
	}
	var rawIdx rawDocIndex
	var pathBuf [16]int
	for i := range root.Content {
		path := append(pathBuf[:0], i)
		blk, ok := convertPMBlockNode(&root.Content[i], trimmed, &rawIdx, path)
		if !ok {
			return decodeDocumentLosslessRaw(trimmed)
		}
		if blk != nil {
			doc.Blocks = append(doc.Blocks, blk)
		}
	}
	if len(doc.Blocks) == 0 {
		doc.Blocks = []*BlockNode{NewParagraphBlock("")}
	}
	return doc
}

// rawDocIndex lazily slices verbatim JSON elements from the original trimmed document buffer
// only when convertPMBlockNode encounters an individual unknown block, inline node, or mark.
type rawDocIndex struct {
	topParsed  bool
	topOK      bool
	topContent [][]byte
}

func (r *rawDocIndex) blockRaw(root []byte, path []int) ([]byte, bool) {
	if len(path) == 0 {
		return nil, false
	}
	if !r.topParsed {
		r.topParsed = true
		arr, ok := findJSONObjectFieldRaw(root, "content")
		if ok {
			r.topContent, r.topOK = splitJSONArrayRaw(arr)
		}
	}
	if !r.topOK || path[0] < 0 || path[0] >= len(r.topContent) {
		return nil, false
	}
	cur := r.topContent[path[0]]
	for _, idx := range path[1:] {
		arr, ok := findJSONObjectFieldRaw(cur, "content")
		if !ok {
			return nil, false
		}
		elem, ok := findJSONArrayElemRaw(arr, idx)
		if !ok {
			return nil, false
		}
		cur = elem
	}
	return cur, true
}

func (r *rawDocIndex) inlineRaw(root []byte, blockPath []int, inlineIdx int) ([]byte, bool) {
	blkRaw, ok := r.blockRaw(root, blockPath)
	if !ok {
		return nil, false
	}
	arr, ok := findJSONObjectFieldRaw(blkRaw, "content")
	if !ok {
		return nil, false
	}
	return findJSONArrayElemRaw(arr, inlineIdx)
}

func (r *rawDocIndex) markRaw(root []byte, blockPath []int, inlineIdx, markIdx int) ([]byte, bool) {
	inRaw, ok := r.inlineRaw(root, blockPath, inlineIdx)
	if !ok {
		return nil, false
	}
	arr, ok := findJSONObjectFieldRaw(inRaw, "marks")
	if !ok {
		return nil, false
	}
	return findJSONArrayElemRaw(arr, markIdx)
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func skipJSONString(b []byte, i int) (int, bool) {
	if i >= len(b) || b[i] != '"' {
		return 0, false
	}
	i++
	for i < len(b) {
		c := b[i]
		if c == '\\' {
			i += 2
			continue
		}
		if c == '"' {
			return i + 1, true
		}
		i++
	}
	return 0, false
}

func skipJSONValue(b []byte, i int) (int, bool) {
	i = skipJSONWS(b, i)
	if i >= len(b) {
		return 0, false
	}
	switch b[i] {
	case '"':
		return skipJSONString(b, i)
	case '{', '[':
		depth := 0
		for i < len(b) {
			switch b[i] {
			case '"':
				next, ok := skipJSONString(b, i)
				if !ok {
					return 0, false
				}
				i = next
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return 0, false
	default:
		start := i
		for i < len(b) {
			switch b[i] {
			case ' ', '\t', '\r', '\n', ',', ']', '}':
				return i, i > start
			}
			i++
		}
		return i, i > start
	}
}

// findJSONObjectFieldRaw returns the raw value sub-slice for wantKey inside a JSON object,
// mirroring encoding/json precedence (exact match over case-insensitive match, last key wins).
func findJSONObjectFieldRaw(obj []byte, wantKey string) ([]byte, bool) {
	i := skipJSONWS(obj, 0)
	if i >= len(obj) || obj[i] != '{' {
		return nil, false
	}
	i = skipJSONWS(obj, i+1)
	if i < len(obj) && obj[i] == '}' {
		return nil, false
	}
	var exactVal, foldVal []byte
	var hasExact, hasFold bool
	for i < len(obj) {
		i = skipJSONWS(obj, i)
		kStart := i
		kEnd, ok := skipJSONString(obj, kStart)
		if !ok {
			return nil, false
		}
		i = skipJSONWS(obj, kEnd)
		if i >= len(obj) || obj[i] != ':' {
			return nil, false
		}
		vStart := skipJSONWS(obj, i+1)
		vEnd, ok := skipJSONValue(obj, vStart)
		if !ok {
			return nil, false
		}
		rawKey := obj[kStart+1 : kEnd-1]
		if bytes.IndexByte(rawKey, '\\') < 0 {
			if string(rawKey) == wantKey {
				exactVal, hasExact = obj[vStart:vEnd], true
			} else if !hasExact && strings.EqualFold(string(rawKey), wantKey) {
				foldVal, hasFold = obj[vStart:vEnd], true
			}
		} else {
			var decoded string
			if err := json.Unmarshal(obj[kStart:kEnd], &decoded); err == nil {
				if decoded == wantKey {
					exactVal, hasExact = obj[vStart:vEnd], true
				} else if !hasExact && strings.EqualFold(decoded, wantKey) {
					foldVal, hasFold = obj[vStart:vEnd], true
				}
			}
		}
		i = skipJSONWS(obj, vEnd)
		if i >= len(obj) {
			return nil, false
		}
		if obj[i] == '}' {
			if hasExact {
				return exactVal, true
			}
			return foldVal, hasFold
		}
		if obj[i] != ',' {
			return nil, false
		}
		i++
	}
	return nil, false
}

func splitJSONArrayRaw(arr []byte) ([][]byte, bool) {
	i := skipJSONWS(arr, 0)
	if i >= len(arr) || arr[i] != '[' {
		return nil, false
	}
	i = skipJSONWS(arr, i+1)
	if i < len(arr) && arr[i] == ']' {
		return nil, true
	}
	var out [][]byte
	for i < len(arr) {
		eStart := skipJSONWS(arr, i)
		eEnd, ok := skipJSONValue(arr, eStart)
		if !ok {
			return nil, false
		}
		out = append(out, arr[eStart:eEnd])
		i = skipJSONWS(arr, eEnd)
		if i >= len(arr) {
			return nil, false
		}
		if arr[i] == ']' {
			return out, true
		}
		if arr[i] != ',' {
			return nil, false
		}
		i++
	}
	return nil, false
}

func findJSONArrayElemRaw(arr []byte, targetIdx int) ([]byte, bool) {
	if targetIdx < 0 {
		return nil, false
	}
	i := skipJSONWS(arr, 0)
	if i >= len(arr) || arr[i] != '[' {
		return nil, false
	}
	i = skipJSONWS(arr, i+1)
	if i < len(arr) && arr[i] == ']' {
		return nil, false
	}
	for idx := 0; i < len(arr); idx++ {
		eStart := skipJSONWS(arr, i)
		eEnd, ok := skipJSONValue(arr, eStart)
		if !ok {
			return nil, false
		}
		if idx == targetIdx {
			return arr[eStart:eEnd], true
		}
		i = skipJSONWS(arr, eEnd)
		if i >= len(arr) || arr[i] != ',' {
			return nil, false
		}
		i++
	}
	return nil, false
}

func convertPMBlockNode(n *pmDocNode, root []byte, rawIdx *rawDocIndex, path []int) (*BlockNode, bool) {
	if !isKnownBlockType(n.Type) {
		// Fall back losslessly for just this block node without discarding the whole document.
		rawElem, ok := rawIdx.blockRaw(root, path)
		if !ok {
			return nil, false
		}
		return decodeBlockNode(rawElem), true
	}
	blkID := ""
	if n.Attrs != nil {
		if s, ok := n.Attrs["id"].(string); ok {
			if trimmedID := strings.TrimSpace(s); trimmedID != "" {
				wbID, _ := n.Attrs["whiteboardId"].(string)
				wbID = strings.TrimSpace(wbID)
				if n.Type != "moteWhiteboard" || (wbID != "" && wbID != trimmedID) {
					blkID = trimmedID
				}
			}
		}
	}
	if blkID == "" {
		blkID = nextBlockID()
	}
	blk := &BlockNode{
		ID:    blkID,
		Type:  n.Type,
		Attrs: n.Attrs,
	}
	if isInlineBearingBlock(n.Type) {
		if len(n.Content) > 0 {
			blk.Inlines = make([]InlineNode, len(n.Content))
			for i := range n.Content {
				in, ok := convertPMInlineNode(&n.Content[i], root, rawIdx, path, i)
				if !ok {
					return nil, false
				}
				blk.Inlines[i] = in
			}
		}
		return blk, true
	}
	if len(n.Content) > 0 {
		blk.Children = make([]*BlockNode, 0, len(n.Content))
		for i := range n.Content {
			child, ok := convertPMBlockNode(&n.Content[i], root, rawIdx, append(path, i))
			if !ok {
				return nil, false
			}
			if child != nil {
				blk.Children = append(blk.Children, child)
			}
		}
	}
	switch blk.Type {
	case "toggleHeading", "toggleBlock":
		ensureToggleChildren(blk)
	case "column":
		if len(blk.Children) == 0 {
			blk.Children = []*BlockNode{NewParagraphBlock("")}
		}
	}
	return blk, true
}

func convertPMInlineNode(n *pmDocNode, root []byte, rawIdx *rawDocIndex, blockPath []int, inlineIdx int) (InlineNode, bool) {
	if !isKnownInlineType(n.Type) {
		rawElem, ok := rawIdx.inlineRaw(root, blockPath, inlineIdx)
		if !ok {
			return InlineNode{}, false
		}
		return decodeInlineNode(rawElem), true
	}
	in := InlineNode{
		Type:  n.Type,
		Text:  n.Text,
		Attrs: n.Attrs,
	}
	if len(n.Marks) > 0 {
		in.Marks = make([]Mark, len(n.Marks))
		for i := range n.Marks {
			pm := &n.Marks[i]
			if !isKnownMarkType(pm.Type) {
				rawMark, ok := rawIdx.markRaw(root, blockPath, inlineIdx, i)
				if !ok {
					return InlineNode{}, false
				}
				in.Marks[i] = decodeMark(rawMark)
				continue
			}
			in.Marks[i] = Mark{Type: pm.Type, Attrs: pm.Attrs}
		}
	}
	return in, true
}

func decodeDocumentLosslessRaw(trimmed []byte) *DocumentAST {
	decodeFullLosslessFallbackCount.Add(1)
	var root rawPMNode
	if err := json.Unmarshal(trimmed, &root); err != nil || root.Type != "doc" {
		return NewEmptyDocumentAST()
	}
	doc := &DocumentAST{
		Attrs:  root.Attrs,
		Blocks: make([]*BlockNode, 0, len(root.Content)),
	}
	for _, rawChild := range root.Content {
		if blk := decodeBlockNode(rawChild); blk != nil {
			doc.Blocks = append(doc.Blocks, blk)
		}
	}
	if len(doc.Blocks) == 0 {
		doc.Blocks = []*BlockNode{NewParagraphBlock("")}
	}
	return doc
}

func decodeBlockNode(raw json.RawMessage) *BlockNode {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var n rawPMNode
	if err := json.Unmarshal(trimmed, &n); err != nil || n.Type == "" {
		return &BlockNode{
			ID:      nextBlockID(),
			Type:    "unknown",
			RawJSON: bytes.Clone(trimmed),
		}
	}
	if !isKnownBlockType(n.Type) {
		return &BlockNode{
			ID:      nextBlockID(),
			Type:    n.Type,
			Attrs:   n.Attrs,
			RawJSON: bytes.Clone(trimmed),
		}
	}
	blkID := ""
	if s, ok := n.Attrs["id"].(string); ok && strings.TrimSpace(s) != "" {
		trimmedID := strings.TrimSpace(s)
		wbID, _ := n.Attrs["whiteboardId"].(string)
		wbID = strings.TrimSpace(wbID)
		if n.Type != "moteWhiteboard" || (wbID != "" && wbID != trimmedID) {
			blkID = trimmedID
		}
	}
	if blkID == "" {
		blkID = nextBlockID()
	}
	blk := &BlockNode{
		ID:    blkID,
		Type:  n.Type,
		Attrs: n.Attrs,
	}
	if isInlineBearingBlock(n.Type) {
		if len(n.Content) > 0 {
			blk.Inlines = make([]InlineNode, 0, len(n.Content))
			for _, rc := range n.Content {
				blk.Inlines = append(blk.Inlines, decodeInlineNode(rc))
			}
		}
		return blk
	}
	if len(n.Content) > 0 {
		blk.Children = make([]*BlockNode, 0, len(n.Content))
		for _, rc := range n.Content {
			if child := decodeBlockNode(rc); child != nil {
				blk.Children = append(blk.Children, child)
			}
		}
	}
	switch blk.Type {
	case "toggleHeading", "toggleBlock":
		ensureToggleChildren(blk)
	case "column":
		if len(blk.Children) == 0 {
			blk.Children = []*BlockNode{NewParagraphBlock("")}
		}
	}
	return blk
}

func ensureToggleChildren(blk *BlockNode) {
	var summary, body *BlockNode
	for _, ch := range blk.Children {
		switch ch.Type {
		case "toggleHeadingSummary", "toggleBlockSummary":
			if summary == nil {
				summary = ch
			}
		case "toggleHeadingContent", "toggleBlockContent":
			if body == nil {
				body = ch
			}
		}
	}
	if summary == nil {
		summary = &BlockNode{ID: nextBlockID(), Type: "toggleHeadingSummary"}
		if len(blk.Children) > 0 && blk.Children[0].Type == "paragraph" {
			summary.Inlines = blk.Children[0].Inlines
			blk.Children = blk.Children[1:]
		}
		blk.Children = append([]*BlockNode{summary}, blk.Children...)
	}
	if body == nil {
		var extra []*BlockNode
		for _, ch := range blk.Children {
			if ch != summary {
				extra = append(extra, ch)
			}
		}
		body = &BlockNode{ID: nextBlockID(), Type: "toggleHeadingContent", Children: extra}
		blk.Children = []*BlockNode{summary, body}
	}
}

func decodeInlineNode(raw json.RawMessage) InlineNode {
	trimmed := bytes.TrimSpace(raw)
	var n rawPMNode
	if err := json.Unmarshal(trimmed, &n); err != nil || !isKnownInlineType(n.Type) {
		return InlineNode{
			Type:    n.Type,
			RawJSON: bytes.Clone(trimmed),
		}
	}
	in := InlineNode{
		Type:  n.Type,
		Text:  n.Text,
		Attrs: n.Attrs,
	}
	if len(n.Marks) > 0 {
		in.Marks = make([]Mark, 0, len(n.Marks))
		for _, rm := range n.Marks {
			in.Marks = append(in.Marks, decodeMark(rm))
		}
	}
	return in
}

func decodeMark(raw json.RawMessage) Mark {
	trimmed := bytes.TrimSpace(raw)
	var m struct {
		Type  string         `json:"type"`
		Attrs map[string]any `json:"attrs,omitempty"`
	}
	if err := json.Unmarshal(trimmed, &m); err != nil || m.Type == "" {
		return Mark{RawJSON: bytes.Clone(trimmed)}
	}
	switch m.Type {
	case "bold", "italic", "strike", "underline", "code", "link", "textStyle", "highlight", "comment":
		return Mark{Type: m.Type, Attrs: m.Attrs}
	default:
		return Mark{Type: m.Type, Attrs: m.Attrs, RawJSON: bytes.Clone(trimmed)}
	}
}

// EncodeDocument serializes DocumentAST back to standard Tiptap ProseMirror JSON.
// Unrecognized block/inline nodes and unknown attributes are emitted losslessly.
func EncodeDocument(doc *DocumentAST) json.RawMessage {
	return json.RawMessage(EncodeDocumentWithCap(doc, 0))
}

func encodeDocumentWithOptions(doc *DocumentAST, capHint int, useCache bool) []byte {
	if doc == nil || len(doc.Blocks) == 0 {
		return tiptap.EmptyDocBytes()
	}
	defaultCap := len(doc.Blocks)*96 + 64
	if capHint < defaultCap {
		capHint = defaultCap
	}
	var buf bytes.Buffer
	buf.Grow(capHint)
	buf.WriteString(`{"type":"doc"`)
	if len(doc.Attrs) > 0 {
		if ab, err := json.Marshal(doc.Attrs); err == nil {
			buf.WriteString(`,"attrs":`)
			buf.Write(ab)
		}
	}
	buf.WriteString(`,"content":[`)
	written := 0
	for _, b := range doc.Blocks {
		if written > 0 {
			mark := buf.Len()
			buf.WriteByte(',')
			if !writeBlockNodeJSONWithCache(&buf, b, useCache) {
				buf.Truncate(mark)
				continue
			}
			written++
		} else {
			if writeBlockNodeJSONWithCache(&buf, b, useCache) {
				written++
			}
		}
	}
	if written == 0 {
		return tiptap.EmptyDocBytes()
	}
	buf.WriteString("]}")
	return buf.Bytes()
}

// EncodeDocumentWithCap serializes DocumentAST back to standard Tiptap ProseMirror JSON,
// pre-sizing the staging buffer to at least capHint bytes to avoid repeated doublings on large notes.
func EncodeDocumentWithCap(doc *DocumentAST, capHint int) []byte {
	return encodeDocumentWithOptions(doc, capHint, true)
}

func writeJSONString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' {
			continue
		}
		if start < i {
			buf.WriteString(s[start:i])
		}
		switch c {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		default:
			const hex = "0123456789abcdef"
			buf.WriteString(`\u00`)
			buf.WriteByte(hex[c>>4])
			buf.WriteByte(hex[c&0x0f])
		}
		start = i + 1
	}
	if start < len(s) {
		buf.WriteString(s[start:])
	}
	buf.WriteByte('"')
}

func writeBlockNodeJSON(buf *bytes.Buffer, b *BlockNode) bool {
	return writeBlockNodeJSONWithCache(buf, b, true)
}

func writeBlockNodeJSONWithCache(buf *bytes.Buffer, b *BlockNode, useCache bool) bool {
	if b == nil {
		return false
	}
	if len(b.RawJSON) > 0 && !isKnownBlockType(b.Type) {
		buf.Write(b.RawJSON)
		return true
	}
	if useCache && len(b.cachedJSON) > 0 {
		buf.Write(b.cachedJSON)
		return true
	}
	start := buf.Len()
	buf.WriteString(`{"type":`)
	writeJSONString(buf, b.Type)
	if len(b.Attrs) > 0 {
		if ab, err := json.Marshal(b.Attrs); err == nil {
			buf.WriteString(`,"attrs":`)
			buf.Write(ab)
		}
	}
	if isInlineBearingBlock(b.Type) {
		if len(b.Inlines) > 0 {
			beforeContent := buf.Len()
			buf.WriteString(`,"content":[`)
			written := 0
			for _, in := range b.Inlines {
				if written > 0 {
					mark := buf.Len()
					buf.WriteByte(',')
					if !writeInlineNodeJSON(buf, in) {
						buf.Truncate(mark)
						continue
					}
					written++
				} else {
					if writeInlineNodeJSON(buf, in) {
						written++
					}
				}
			}
			if written == 0 {
				buf.Truncate(beforeContent)
			} else {
				buf.WriteByte(']')
			}
		}
	} else if len(b.Children) > 0 {
		beforeContent := buf.Len()
		buf.WriteString(`,"content":[`)
		written := 0
		for _, ch := range b.Children {
			if written > 0 {
				mark := buf.Len()
				buf.WriteByte(',')
				if !writeBlockNodeJSONWithCache(buf, ch, useCache) {
					buf.Truncate(mark)
					continue
				}
				written++
			} else {
				if writeBlockNodeJSONWithCache(buf, ch, useCache) {
					written++
				}
			}
		}
		if written == 0 {
			buf.Truncate(beforeContent)
		} else {
			buf.WriteByte(']')
		}
	}
	buf.WriteByte('}')
	if useCache && buf.Len() > start {
		b.cachedJSON = bytes.Clone(buf.Bytes()[start:])
	}
	return true
}

func writeInlineNodeJSON(buf *bytes.Buffer, in InlineNode) bool {
	if len(in.RawJSON) > 0 && !isKnownInlineType(in.Type) {
		buf.Write(in.RawJSON)
		return true
	}
	if in.Type == "text" && in.Text == "" {
		return false
	}
	buf.WriteString(`{"type":`)
	writeJSONString(buf, in.Type)
	if in.Type == "text" {
		buf.WriteString(`,"text":`)
		writeJSONString(buf, in.Text)
	}
	if len(in.Attrs) > 0 {
		if ab, err := json.Marshal(in.Attrs); err == nil {
			buf.WriteString(`,"attrs":`)
			buf.Write(ab)
		}
	}
	if len(in.Marks) > 0 {
		buf.WriteString(`,"marks":[`)
		for i, m := range in.Marks {
			if i > 0 {
				buf.WriteByte(',')
			}
			if len(m.RawJSON) > 0 {
				buf.Write(m.RawJSON)
				continue
			}
			buf.WriteString(`{"type":`)
			writeJSONString(buf, m.Type)
			if len(m.Attrs) > 0 {
				if ab, err := json.Marshal(m.Attrs); err == nil {
					buf.WriteString(`,"attrs":`)
					buf.Write(ab)
				}
			}
			buf.WriteByte('}')
		}
		buf.WriteByte(']')
	}
	buf.WriteByte('}')
	return true
}

func normalizeValidSHA256(s string) string {
	s = strings.TrimSpace(s)
	if len(s) != 64 {
		return ""
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return ""
		}
	}
	return strings.ToLower(s)
}

type boundedFIFOCache[K comparable, V any] struct {
	mu    sync.RWMutex
	cap   int
	items map[K]V
	order []K
	head  int
}

func newBoundedFIFOCache[K comparable, V any](capacity int) *boundedFIFOCache[K, V] {
	return &boundedFIFOCache[K, V]{
		cap:   capacity,
		items: make(map[K]V, min(capacity, 32)),
	}
}

func (c *boundedFIFOCache[K, V]) Get(key K) (V, bool) {
	c.mu.RLock()
	val, ok := c.items[key]
	c.mu.RUnlock()
	return val, ok
}

func (c *boundedFIFOCache[K, V]) Set(key K, val V) {
	c.mu.Lock()
	if _, exists := c.items[key]; exists {
		c.items[key] = val
		c.mu.Unlock()
		return
	}
	if len(c.order) >= c.cap {
		delete(c.items, c.order[c.head])
		c.order[c.head] = key
		c.head++
		if c.head == c.cap {
			c.head = 0
		}
	} else {
		c.order = append(c.order, key)
	}
	c.items[key] = val
	c.mu.Unlock()
}

type htmlCacheKey struct {
	sum    [32]byte
	length int
}

func makeHTMLCacheKey(raw string) htmlCacheKey {
	return htmlCacheKey{
		sum:    sha256.Sum256([]byte(raw)),
		length: len(raw),
	}
}

type htmlProjectionEntry struct {
	plain  string
	hashes []string
}

const maxHTMLProjectionCacheEntries = 256

var htmlProjectionCache = newBoundedFIFOCache[htmlCacheKey, htmlProjectionEntry](maxHTMLProjectionCacheEntries)

func cachedHTMLProjection(raw string) (string, []string) {
	if raw == "" {
		return "", nil
	}
	key := makeHTMLCacheKey(raw)
	if ent, ok := htmlProjectionCache.Get(key); ok {
		return ent.plain, ent.hashes
	}
	plain := tiptap.ExtractHTMLPlainText(raw)
	hashes := tiptap.ExtractHTMLAssetHashes(raw)
	htmlProjectionCache.Set(key, htmlProjectionEntry{plain: plain, hashes: hashes})
	return plain, hashes
}

func astHasUnknownBlock(blocks []*BlockNode) bool {
	for _, b := range blocks {
		if b == nil {
			continue
		}
		if len(b.RawJSON) > 0 && !isKnownBlockType(b.Type) {
			return true
		}
		if astHasUnknownBlock(b.Children) {
			return true
		}
	}
	return false
}

func collectASTProjection(b *BlockNode, lines *[]string, cover *string, seen map[string]struct{}, blobs *[]string) {
	if b == nil {
		return
	}
	switch b.Type {
	case "columnList", "column":
		for _, ch := range b.Children {
			collectASTProjection(ch, lines, cover, seen, blobs)
		}
		return
	case "moteImage":
		if sha := normalizeValidSHA256(b.AttrString("sha256")); sha != "" {
			if *cover == "" {
				*cover = sha
			}
			if _, ok := seen[sha]; !ok {
				seen[sha] = struct{}{}
				*blobs = append(*blobs, sha)
			}
		}
		if t := strings.TrimSpace(b.AttrString("caption")); t != "" {
			*lines = append(*lines, t)
		}
		return
	case "moteAttachment":
		if sha := normalizeValidSHA256(b.AttrString("sha256")); sha != "" {
			if _, ok := seen[sha]; !ok {
				seen[sha] = struct{}{}
				*blobs = append(*blobs, sha)
			}
		}
		if t := strings.TrimSpace(b.AttrString("filename")); t != "" {
			*lines = append(*lines, t)
		}
		return
	case "moteWhiteboard", "moteCollection":
		if t := strings.TrimSpace(b.AttrString("title")); t != "" {
			*lines = append(*lines, t)
		}
		return
	case "moteEmbed":
		target := strings.TrimSpace(b.AttrString("target"))
		heading := strings.TrimSpace(b.AttrString("heading"))
		if target != "" && heading != "" {
			*lines = append(*lines, target+"#"+heading)
		} else if target != "" {
			*lines = append(*lines, target)
		}
		return
	case "horizontalRule":
		return
	case "blockMath":
		if t := strings.TrimSpace(b.AttrString("latex")); t != "" {
			*lines = append(*lines, t)
		}
		return
	case "htmlBlock":
		if raw := b.AttrString("html"); raw != "" {
			plain, hashes := cachedHTMLProjection(raw)
			for _, sha := range hashes {
				if _, ok := seen[sha]; !ok {
					seen[sha] = struct{}{}
					*blobs = append(*blobs, sha)
				}
			}
			if plain != "" {
				*lines = append(*lines, plain)
			}
		}
		return
	case "table":
		for _, row := range b.Children {
			if row == nil {
				continue
			}
			var cells []string
			for _, cell := range row.Children {
				if cell == nil {
					continue
				}
				txt := strings.Join(strings.Fields(astCellPlainText(cell)), " ")
				if txt != "" {
					cells = append(cells, txt)
				}
			}
			if len(cells) > 0 {
				*lines = append(*lines, strings.Join(cells, " | "))
			}
		}
		return
	case "paragraph", "heading", "codeBlock", "toggleHeadingSummary", "toggleBlockSummary":
		txt := strings.TrimRightFunc(astInlinesProjectionText(b.Inlines), unicode.IsSpace)
		if strings.TrimSpace(txt) != "" {
			*lines = append(*lines, txt)
		}
		return
	}
	for _, ch := range b.Children {
		collectASTProjection(ch, lines, cover, seen, blobs)
	}
}

func astCellPlainText(cell *BlockNode) string {
	if cell == nil {
		return ""
	}
	if len(cell.Inlines) > 0 {
		return astInlinesProjectionText(cell.Inlines)
	}
	var sb strings.Builder
	for _, ch := range cell.Children {
		if ch == nil {
			continue
		}
		if len(ch.Inlines) > 0 {
			sb.WriteString(astInlinesProjectionText(ch.Inlines))
		} else if len(ch.Children) > 0 {
			sb.WriteString(astCellPlainText(ch))
		}
	}
	return sb.String()
}

func astInlinesProjectionText(inlines []InlineNode) string {
	if len(inlines) == 0 {
		return ""
	}
	if len(inlines) == 1 && inlines[0].Type == "text" {
		return inlines[0].Text
	}
	var sb strings.Builder
	for _, in := range inlines {
		switch in.Type {
		case "text":
			sb.WriteString(in.Text)
		case "hardBreak":
			sb.WriteByte('\n')
		case "inlineMath":
			sb.WriteString(attrStr(in.Attrs, "latex"))
		case "noteLink":
			if label := attrStr(in.Attrs, "label"); label != "" {
				sb.WriteString(label)
			} else {
				sb.WriteString(attrStr(in.Attrs, "rawTarget"))
			}
		}
	}
	return sb.String()
}

// ComputeEditorChange encodes doc and derives PlainText, Excerpt, CoverBlobHash, and BlobHashes
// directly from DocumentAST (falling back to tiptap.ExtractProjection only when unknown raw nodes exist).
func ComputeEditorChange(doc *DocumentAST) contracts.EditorChange {
	return computeEditorChangeWithCap(doc, 0)
}

func computeEditorChangeWithCap(doc *DocumentAST, capHint int) contracts.EditorChange {
	raw := json.RawMessage(EncodeDocumentWithCap(doc, capHint))
	if doc == nil || len(doc.Blocks) == 0 || astHasUnknownBlock(doc.Blocks) {
		plain, excerpt, cover, blobs := tiptap.ExtractProjection(raw)
		return contracts.EditorChange{
			ContentJSON:   raw,
			PlainText:     plain,
			Excerpt:       excerpt,
			CoverBlobHash: cover,
			BlobHashes:    blobs,
		}
	}
	lines := make([]string, 0, len(doc.Blocks))
	var cover string
	var blobs []string
	seen := make(map[string]struct{})
	for _, b := range doc.Blocks {
		collectASTProjection(b, &lines, &cover, seen, &blobs)
	}
	plain := strings.TrimSpace(strings.Join(lines, "\n"))
	excerpt := tiptap.BuildExcerpt(plain, 200)
	return contracts.EditorChange{
		ContentJSON:   raw,
		PlainText:     plain,
		Excerpt:       excerpt,
		CoverBlobHash: cover,
		BlobHashes:    blobs,
	}
}

// --- Typed attribute accessors & mutators ---

func (b *BlockNode) ensureAttrs() map[string]any {
	if b.Attrs == nil {
		b.Attrs = map[string]any{}
	}
	return b.Attrs
}

func (b *BlockNode) AttrString(key string) string {
	if b == nil || b.Attrs == nil {
		return ""
	}
	s, _ := b.Attrs[key].(string)
	return s
}

func (b *BlockNode) AttrInt(key string, fallback int) int {
	if b == nil || b.Attrs == nil {
		return fallback
	}
	switch v := b.Attrs[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(math.Round(v))
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return fallback
}

func (b *BlockNode) AttrInt64(key string, fallback int64) int64 {
	if b == nil || b.Attrs == nil {
		return fallback
	}
	switch v := b.Attrs[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(math.Round(v))
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return n
		}
	}
	return fallback
}

func (b *BlockNode) AttrFloatPtr(key string) *float64 {
	if b == nil || b.Attrs == nil {
		return nil
	}
	raw, ok := b.Attrs[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case float64:
		f := v
		return &f
	case float32:
		f := float64(v)
		return &f
	case int:
		f := float64(v)
		return &f
	case int64:
		f := float64(v)
		return &f
	case *float64:
		if v == nil {
			return nil
		}
		f := *v
		return &f
	}
	return nil
}

func (b *BlockNode) AttrBool(key string, fallback bool) bool {
	if b == nil || b.Attrs == nil {
		return fallback
	}
	switch v := b.Attrs[key].(type) {
	case bool:
		return v
	case string:
		if v == "true" {
			return true
		}
		if v == "false" {
			return false
		}
	}
	return fallback
}

func (b *BlockNode) SetAttr(key string, val any) {
	b.cachedJSON = nil
	b.ensureAttrs()[key] = val
}

func (b *BlockNode) HeadingLevel() int {
	fallback := 1
	if b != nil && b.Type == "toggleHeading" {
		fallback = 2
	}
	return clampInt(b.AttrInt("level", fallback), 1, 6)
}

func (b *BlockNode) IsToggleOpen() bool {
	return b.AttrBool("open", true)
}

func (b *BlockNode) SetToggleOpen(open bool) {
	b.SetAttr("open", open)
}

func (b *BlockNode) IsEmptyParagraph() bool {
	return b != nil && b.Type == "paragraph" && len(b.Inlines) == 0 && len(b.Children) == 0
}

func (b *BlockNode) ToggleParts() (summary *BlockNode, content *BlockNode) {
	if b == nil {
		return nil, nil
	}
	for _, ch := range b.Children {
		switch ch.Type {
		case "toggleHeadingSummary", "toggleBlockSummary":
			summary = ch
		case "toggleHeadingContent", "toggleBlockContent":
			content = ch
		}
	}
	return summary, content
}

func (b *BlockNode) CodeText() string {
	if len(b.Inlines) == 0 {
		return ""
	}
	if len(b.Inlines) == 1 && b.Inlines[0].Type == "text" {
		return b.Inlines[0].Text
	}
	var sb strings.Builder
	for _, in := range b.Inlines {
		if in.Type == "text" {
			sb.WriteString(in.Text)
		} else if in.Type == "hardBreak" {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func (b *BlockNode) SetCodeText(code string) {
	b.cachedJSON = nil
	if code == "" {
		b.Inlines = nil
		return
	}
	b.Inlines = []InlineNode{{Type: "text", Text: code}}
}

func (b *BlockNode) PlainText() string {
	if b == nil {
		return ""
	}
	switch b.Type {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary", "codeBlock":
		return InlinesPlainText(b.Inlines)
	case "blockMath":
		return b.AttrString("latex")
	case "htmlBlock":
		plain, _ := cachedHTMLProjection(b.AttrString("html"))
		return plain
	case "moteImage":
		return b.AttrString("caption")
	case "moteAttachment":
		return b.AttrString("filename")
	case "moteWhiteboard":
		return b.AttrString("title")
	case "moteCollection":
		return b.AttrString("title")
	case "moteEmbed":
		target := strings.TrimSpace(b.AttrString("target"))
		heading := strings.TrimSpace(b.AttrString("heading"))
		if target != "" && heading != "" {
			return target + "#" + heading
		}
		return target
	}
	var parts []string
	for _, ch := range b.Children {
		if t := ch.PlainText(); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

// InlinesPlainText flattens a slice of InlineNodes into plain text.
func InlinesPlainText(inlines []InlineNode) string {
	switch len(inlines) {
	case 0:
		return ""
	case 1:
		in := inlines[0]
		switch in.Type {
		case "text":
			return in.Text
		case "hardBreak":
			return "\n"
		case "inlineMath":
			s, _ := in.Attrs["latex"].(string)
			return s
		case "noteLink":
			if s, _ := in.Attrs["label"].(string); s != "" {
				return s
			}
			s, _ := in.Attrs["rawTarget"].(string)
			return s
		default:
			return ""
		}
	}
	var sb strings.Builder
	for _, in := range inlines {
		switch in.Type {
		case "text":
			sb.WriteString(in.Text)
		case "hardBreak":
			sb.WriteByte('\n')
		case "inlineMath":
			if s, _ := in.Attrs["latex"].(string); s != "" {
				sb.WriteString(s)
			}
		case "noteLink":
			if s, _ := in.Attrs["label"].(string); s != "" {
				sb.WriteString(s)
			} else if s, _ := in.Attrs["rawTarget"].(string); s != "" {
				sb.WriteString(s)
			}
		}
	}
	return sb.String()
}

// --- Tree Search & Mutation Helpers ---

// BlockLocation identifies the slice and index holding a BlockNode in the document tree.
type BlockLocation struct {
	Parent    *BlockNode    // nil when directly in DocumentAST.Blocks
	List      *[]*BlockNode // pointer to the slice containing the block
	Index     int
	Block     *BlockNode
	Ancestors []*BlockNode
}

// FindBlock locates a block by ID anywhere in the document tree in amortized O(1) time.
// Cached locations verify pointer and slice integrity so direct AST mutations never return stale results.
func (d *DocumentAST) FindBlock(id string) (*BlockLocation, bool) {
	if d == nil || id == "" {
		return nil, false
	}
	if d.idIndex == nil {
		d.rebuildIndex()
	}
	if loc, ok := d.idIndex[id]; ok {
		if d.isValidCachedLocation(id, loc) {
			cp := loc
			return &cp, true
		}
		d.rebuildIndex()
		if loc2, ok2 := d.idIndex[id]; ok2 {
			cp := loc2
			return &cp, true
		}
		return nil, false
	}
	// Cache miss: verify via DFS in case caller inserted a node directly into the AST without InvalidateIndex.
	if found, ok := findBlockInSlice(nil, &d.Blocks, id, nil); ok {
		d.rebuildIndex()
		return found, true
	}
	return nil, false
}

func (d *DocumentAST) rebuildIndex() {
	if d.idIndex == nil {
		d.idIndex = make(map[string]BlockLocation, max(8, len(d.Blocks)))
	} else {
		clear(d.idIndex)
	}
	indexBlockSlice(d.idIndex, nil, &d.Blocks, nil)
}

func indexBlockSlice(idx map[string]BlockLocation, parent *BlockNode, list *[]*BlockNode, ancestors []*BlockNode) {
	for i, blk := range *list {
		if blk == nil {
			continue
		}
		if blk.ID != "" {
			if _, exists := idx[blk.ID]; !exists {
				idx[blk.ID] = BlockLocation{
					Parent:    parent,
					List:      list,
					Index:     i,
					Block:     blk,
					Ancestors: ancestors,
				}
			}
		}
		if len(blk.Children) > 0 {
			childAnc := make([]*BlockNode, len(ancestors)+1)
			copy(childAnc, ancestors)
			childAnc[len(ancestors)] = blk
			indexBlockSlice(idx, blk, &blk.Children, childAnc)
		}
	}
}

func (d *DocumentAST) isValidCachedLocation(id string, loc BlockLocation) bool {
	if loc.Block == nil || loc.Block.ID != id || loc.List == nil {
		return false
	}
	slice := *loc.List
	if loc.Index < 0 || loc.Index >= len(slice) || slice[loc.Index] != loc.Block {
		return false
	}
	if len(loc.Ancestors) == 0 {
		return loc.Parent == nil && loc.List == &d.Blocks
	}
	if loc.Parent != loc.Ancestors[len(loc.Ancestors)-1] || loc.List != &loc.Parent.Children {
		return false
	}
	root := loc.Ancestors[0]
	if root == nil {
		return false
	}
	rootLoc, ok := d.idIndex[root.ID]
	if !ok || rootLoc.Block != root || rootLoc.List != &d.Blocks || rootLoc.Index < 0 || rootLoc.Index >= len(d.Blocks) || d.Blocks[rootLoc.Index] != root {
		return false
	}
	for i := 1; i < len(loc.Ancestors); i++ {
		anc := loc.Ancestors[i]
		prev := loc.Ancestors[i-1]
		if anc == nil || prev == nil {
			return false
		}
		aLoc, okA := d.idIndex[anc.ID]
		if !okA || aLoc.Block != anc || aLoc.List != &prev.Children || aLoc.Index < 0 || aLoc.Index >= len(prev.Children) || prev.Children[aLoc.Index] != anc {
			return false
		}
	}
	return true
}

func findBlockInSlice(parent *BlockNode, list *[]*BlockNode, id string, ancestors []*BlockNode) (*BlockLocation, bool) {
	for i, blk := range *list {
		if blk == nil {
			continue
		}
		if blk.ID == id {
			return &BlockLocation{
				Parent:    parent,
				List:      list,
				Index:     i,
				Block:     blk,
				Ancestors: slices.Clone(ancestors),
			}, true
		}
		if len(blk.Children) > 0 {
			nextAnc := append(ancestors, blk)
			if loc, ok := findBlockInSlice(blk, &blk.Children, id, nextAnc); ok {
				return loc, true
			}
		}
	}
	return nil, false
}

// ExpandAncestorsOf ensures every closed toggleHeading or toggleBlock ancestor of blockID is opened.
// Returns true if any toggle changed state.
func (d *DocumentAST) ExpandAncestorsOf(blockID string) bool {
	loc, ok := d.FindBlock(blockID)
	if !ok {
		return false
	}
	changed := false
	for _, anc := range loc.Ancestors {
		if (anc.Type == "toggleHeading" || anc.Type == "toggleBlock") && !anc.IsToggleOpen() {
			anc.SetToggleOpen(true)
			changed = true
		}
	}
	if changed {
		invalidateLocationCachedJSON(loc)
	}
	return changed
}

// InsertBlockAfter inserts newBlk immediately after targetID (or appends to root if not found).
func (d *DocumentAST) InsertBlockAfter(targetID string, newBlk *BlockNode) {
	if newBlk == nil {
		return
	}
	defer d.InvalidateIndex()
	if loc, ok := d.FindBlock(targetID); ok && loc.List != nil {
		invalidateLocationCachedJSON(loc)
		if loc.Block.Type == "toggleHeadingSummary" || loc.Block.Type == "toggleBlockSummary" {
			if loc.Parent != nil {
				_, body := loc.Parent.ToggleParts()
				if body != nil {
					loc.Parent.SetToggleOpen(true)
					body.cachedJSON = nil
					body.Children = append([]*BlockNode{newBlk}, body.Children...)
					return
				}
			}
		}
		idx := loc.Index + 1
		*loc.List = slices.Insert(*loc.List, idx, newBlk)
		return
	}
	d.Blocks = append(d.Blocks, newBlk)
}

// ReplaceBlock replaces the block with targetID with one or more replacement blocks.
func (d *DocumentAST) ReplaceBlock(targetID string, replacements ...*BlockNode) bool {
	loc, ok := d.FindBlock(targetID)
	if !ok || loc.List == nil {
		return false
	}
	invalidateLocationCachedJSON(loc)
	*loc.List = slices.Replace(*loc.List, loc.Index, loc.Index+1, replacements...)
	if len(d.Blocks) == 0 {
		d.Blocks = []*BlockNode{NewParagraphBlock("")}
	}
	d.InvalidateIndex()
	return true
}

// DeleteBlock removes the block with targetID, maintaining container invariants.
func (d *DocumentAST) DeleteBlock(targetID string) (nextFocusID string, ok bool) {
	loc, found := d.FindBlock(targetID)
	if !found || loc.List == nil {
		return "", false
	}
	invalidateLocationCachedJSON(loc)
	if loc.Block.Type == "toggleHeadingSummary" || loc.Block.Type == "toggleHeadingContent" ||
		loc.Block.Type == "toggleBlockSummary" || loc.Block.Type == "toggleBlockContent" {
		if loc.Parent != nil {
			return d.DeleteBlock(loc.Parent.ID)
		}
		return "", false
	}
	if loc.Block.Type == "column" && loc.Parent != nil && loc.Parent.Type == "columnList" {
		return d.deleteColumnNode(loc.Parent, loc.Index), true
	}
	list := *loc.List
	idx := loc.Index
	*loc.List = slices.Delete(list, idx, idx+1)
	d.InvalidateIndex()
	if len(*loc.List) == 0 {
		if loc.Parent != nil && loc.Parent.Type == "column" {
			return d.CleanupColumnAfterRemoval(loc.Parent.ID), true
		}
		if loc.Parent != nil && (loc.Parent.Type == "bulletList" || loc.Parent.Type == "orderedList" || loc.Parent.Type == "taskList") {
			return d.DeleteBlock(loc.Parent.ID)
		}
		if loc.Parent != nil && (loc.Parent.Type == "toggleHeadingContent" || loc.Parent.Type == "toggleBlockContent") {
			if toggleLoc, okT := d.FindBlock(loc.Parent.ID); okT && toggleLoc.Parent != nil {
				if sum, _ := toggleLoc.Parent.ToggleParts(); sum != nil {
					return sum.ID, true
				}
			}
			return "", true
		}
		if loc.Parent == nil || loc.Parent.Type == "blockquote" ||
			loc.Parent.Type == "callout" || loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem" ||
			loc.Parent.Type == "tableCell" || loc.Parent.Type == "tableHeader" {
			p := NewParagraphBlock("")
			*loc.List = []*BlockNode{p}
			return p.ID, true
		}
		return "", true
	}
	if idx > 0 {
		return (*loc.List)[idx-1].ID, true
	}
	return (*loc.List)[0].ID, true
}

// MoveSiblingBlock moves a block from fromIdx to toIdx within the same sibling slice.
func MoveSiblingBlock(list *[]*BlockNode, fromIdx, toIdx int) bool {
	if list == nil {
		return false
	}
	n := len(*list)
	if fromIdx < 0 || fromIdx >= n || toIdx < 0 || toIdx >= n || fromIdx == toIdx {
		return false
	}
	item := (*list)[fromIdx]
	*list = slices.Delete(*list, fromIdx, fromIdx+1)
	*list = slices.Insert(*list, toIdx, item)
	return true
}

// MoveBlockByID moves a block up (delta=-1) or down (delta=+1) within its sibling list.
func (d *DocumentAST) MoveBlockByID(blockID string, delta int) bool {
	loc, ok := d.FindBlock(blockID)
	if !ok || loc.List == nil {
		return false
	}
	if MoveSiblingBlock(loc.List, loc.Index, loc.Index+delta) {
		invalidateLocationCachedJSON(loc)
		d.InvalidateIndex()
		return true
	}
	return false
}

// ReorderSiblingByID moves srcID to the position of dstID if they share the same parent slice.
func (d *DocumentAST) ReorderSiblingByID(srcID, dstID string) bool {
	if srcID == "" || dstID == "" || srcID == dstID {
		return false
	}
	srcLoc, ok1 := d.FindBlock(srcID)
	dstLoc, ok2 := d.FindBlock(dstID)
	if !ok1 || !ok2 || srcLoc.List != dstLoc.List {
		return false
	}
	if MoveSiblingBlock(srcLoc.List, srcLoc.Index, dstLoc.Index) {
		invalidateLocationCachedJSON(srcLoc)
		d.InvalidateIndex()
		return true
	}
	return false
}

// DuplicateBlock duplicates blockID immediately after itself and returns the new block's ID.
func (d *DocumentAST) DuplicateBlock(blockID string) (string, bool) {
	loc, ok := d.FindBlock(blockID)
	if !ok || loc.List == nil {
		return "", false
	}
	invalidateLocationCachedJSON(loc)
	dup := loc.Block.CloneWithNewIDs()
	*loc.List = slices.Insert(*loc.List, loc.Index+1, dup)
	d.InvalidateIndex()
	return dup.ID, true
}

// extractRichLines collects every text-bearing line's rich inline runs from blk in reading order,
// preserving inline marks (bold, italic, color, highlight, links, code, noteLinks, inlineMath).
func extractRichLines(blk *BlockNode) [][]InlineNode {
	if blk == nil {
		return nil
	}
	switch blk.Type {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary":
		return [][]InlineNode{cloneInlineSlice(blk.Inlines)}
	case "codeBlock":
		src := blk.CodeText()
		if src == "" {
			return [][]InlineNode{nil}
		}
		parts := strings.Split(src, "\n")
		out := make([][]InlineNode, 0, len(parts))
		for _, line := range parts {
			if line == "" {
				out = append(out, nil)
			} else {
				out = append(out, []InlineNode{{Type: "text", Text: line}})
			}
		}
		return out
	case "toggleHeading", "toggleBlock":
		var out [][]InlineNode
		sum, body := blk.ToggleParts()
		if sum != nil {
			out = append(out, cloneInlineSlice(sum.Inlines))
		}
		if body != nil {
			for _, ch := range body.Children {
				out = append(out, extractRichLines(ch)...)
			}
		}
		if len(out) == 0 {
			return [][]InlineNode{nil}
		}
		return out
	case "bulletList", "orderedList", "taskList", "listItem", "taskItem", "blockquote", "callout", "columnList", "column":
		var out [][]InlineNode
		for _, ch := range blk.Children {
			out = append(out, extractRichLines(ch)...)
		}
		if len(out) == 0 {
			return [][]InlineNode{nil}
		}
		return out
	default:
		if plain := blk.PlainText(); plain != "" {
			return [][]InlineNode{{{Type: "text", Text: plain}}}
		}
		return [][]InlineNode{nil}
	}
}

func cloneInlineSlice(inlines []InlineNode) []InlineNode {
	if len(inlines) == 0 {
		return nil
	}
	out := make([]InlineNode, len(inlines))
	for i, in := range inlines {
		out[i] = in.Clone()
	}
	return out
}

// extractContainerBlocks preserves full nested block structure when converting between
// container types (blockquote, callout, toggle, columns, lists).
func extractContainerBlocks(blk *BlockNode) []*BlockNode {
	if blk == nil {
		return []*BlockNode{NewParagraphBlock("")}
	}
	switch blk.Type {
	case "blockquote", "callout":
		if len(blk.Children) == 0 {
			return []*BlockNode{NewParagraphBlock("")}
		}
		out := make([]*BlockNode, 0, len(blk.Children))
		for _, ch := range blk.Children {
			if ch != nil {
				out = append(out, cloneForConversion(ch))
			}
		}
		if len(out) == 0 {
			return []*BlockNode{NewParagraphBlock("")}
		}
		return out
	case "toggleHeading", "toggleBlock":
		var out []*BlockNode
		sum, body := blk.ToggleParts()
		if sum != nil && (len(sum.Inlines) > 0 || body == nil || len(body.Children) == 0) {
			p := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: cloneInlineSlice(sum.Inlines)}
			if pid := strings.TrimSpace(sum.AttrString("id")); pid != "" {
				p.SetAttr("id", pid)
			}
			out = append(out, p)
		}
		if body != nil {
			for _, ch := range body.Children {
				if ch != nil {
					out = append(out, cloneForConversion(ch))
				}
			}
		}
		if len(out) == 0 {
			return []*BlockNode{NewParagraphBlock("")}
		}
		return out
	case "bulletList", "orderedList", "taskList":
		var out []*BlockNode
		for _, item := range blk.Children {
			if item == nil {
				continue
			}
			for _, ch := range item.Children {
				if ch != nil {
					out = append(out, cloneForConversion(ch))
				}
			}
		}
		if len(out) == 0 {
			return []*BlockNode{NewParagraphBlock("")}
		}
		return out
	case "codeBlock", "table", "blockMath", "moteImage", "moteAttachment", "moteWhiteboard", "moteCollection", "moteEmbed", "htmlBlock", "horizontalRule":
		return []*BlockNode{cloneForConversion(blk)}
	default:
		lines := extractRichLines(blk)
		out := make([]*BlockNode, 0, max(1, len(lines)))
		for _, ln := range lines {
			out = append(out, &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: ln})
		}
		if len(out) == 0 {
			return []*BlockNode{NewParagraphBlock("")}
		}
		return out
	}
}

func extractListItemsForTarget(blk *BlockNode, itemType string) []*BlockNode {
	if blk == nil {
		p := NewParagraphBlock("")
		item := &BlockNode{ID: nextBlockID(), Type: itemType, Children: []*BlockNode{p}}
		if itemType == "taskItem" {
			item.Attrs = map[string]any{"checked": false}
		}
		return []*BlockNode{item}
	}
	if blk.Type == "bulletList" || blk.Type == "orderedList" || blk.Type == "taskList" {
		items := make([]*BlockNode, 0, max(1, len(blk.Children)))
		for _, ch := range blk.Children {
			if ch == nil {
				continue
			}
			cp := cloneForConversion(ch)
			cp.Type = itemType
			persistedID := strings.TrimSpace(ch.AttrString("id"))
			if itemType == "taskItem" {
				checked := ch.AttrBool("checked", false)
				cp.Attrs = map[string]any{"checked": checked}
			} else {
				cp.Attrs = nil
			}
			if persistedID != "" {
				cp.SetAttr("id", persistedID)
			}
			if len(cp.Children) == 0 {
				cp.Children = []*BlockNode{NewParagraphBlock("")}
			}
			items = append(items, cp)
		}
		if len(items) > 0 {
			return items
		}
	}
	lines := extractRichLines(blk)
	items := make([]*BlockNode, 0, max(1, len(lines)))
	for _, ln := range lines {
		p := &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: ln}
		item := &BlockNode{ID: nextBlockID(), Type: itemType, Children: []*BlockNode{p}}
		if itemType == "taskItem" {
			item.Attrs = map[string]any{"checked": false}
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		p := NewParagraphBlock("")
		item := &BlockNode{ID: nextBlockID(), Type: itemType, Children: []*BlockNode{p}}
		if itemType == "taskItem" {
			item.Attrs = map[string]any{"checked": false}
		}
		items = append(items, item)
	}
	return items
}

func linesToPlainCode(lines [][]InlineNode) string {
	parts := make([]string, len(lines))
	for i, ln := range lines {
		parts[i] = InlinesPlainText(ln)
	}
	return strings.Join(parts, "\n")
}

// canNestTargetKindInLocation enforces container nesting invariants so tables/callouts/code blocks
// cannot be placed inside table cells and columnLists cannot be nested inside columns or table cells.
func canNestTargetKindInLocation(loc *BlockLocation, targetKind string) bool {
	if loc == nil {
		return true
	}
	inCol := false
	inTableCell := false
	for _, anc := range loc.Ancestors {
		if anc == nil {
			continue
		}
		switch anc.Type {
		case "column", "columnList":
			inCol = true
		case "tableCell", "tableHeader":
			inTableCell = true
		}
	}
	if inTableCell {
		switch targetKind {
		case "columns2", "columns3", "columns4", "columnList", "table", "callout", "codeBlock", "mermaid":
			return false
		}
	}
	if inCol {
		switch targetKind {
		case "columns2", "columns3", "columns4", "columnList":
			return false
		}
	}
	return true
}

// isTurnIntoSupported reports whether blkType can safely be converted via "Turn into"
// without silently destroying atomic media, embed, table, or math payloads.
func isTurnIntoSupported(blkType string) bool {
	switch blkType {
	case "paragraph", "heading", "toggleHeading", "toggleBlock",
		"toggleHeadingSummary", "toggleBlockSummary",
		"bulletList", "orderedList", "taskList", "listItem", "taskItem",
		"blockquote", "callout", "codeBlock":
		return true
	default:
		return false
	}
}

// ConvertBlock losslessly converts a block into another block kind while preserving
// rich inline marks, multi-item list structures, persisted block IDs, and nested container children.
func (d *DocumentAST) ConvertBlock(blockID, targetKind string) (newFocusID string, ok bool) {
	loc, found := d.FindBlock(blockID)
	if !found || loc.List == nil {
		return "", false
	}
	blk := loc.Block
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") && loc.Parent != nil {
		return d.ConvertBlock(loc.Parent.ID, targetKind)
	}
	if !canNestTargetKindInLocation(loc, targetKind) {
		return "", false
	}
	invalidateLocationCachedJSON(loc)
	persistedID := strings.TrimSpace(blk.AttrString("id"))
	// Converting a listItem / taskItem (or the primary paragraph inside it) cleanly converts
	// that single item and splits surrounding list items so ProseMirror list invariants hold.
	if blk.Type == "listItem" || blk.Type == "taskItem" ||
		(loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0) {
		item := blk
		if item.Type != "listItem" && item.Type != "taskItem" {
			item = loc.Parent
		}
		if focusID, did := d.convertSingleListItem(item, targetKind); did {
			return focusID, true
		}
	}
	if blk.Type == "toggleBlock" || blk.Type == "toggleHeading" {
		switch targetKind {
		case "toggleBlock":
			ensureToggleChildren(blk)
			open := blk.IsToggleOpen()
			blk.Type = "toggleBlock"
			blk.Attrs = map[string]any{"open": open}
			if persistedID != "" {
				blk.Attrs["id"] = persistedID
			}
			if sum, _ := blk.ToggleParts(); sum != nil {
				return sum.ID, true
			}
			return blk.ID, true
		case "toggleH1", "toggleH2", "toggleH3", "toggleH4":
			lvl := int(targetKind[7] - '0')
			ensureToggleChildren(blk)
			open := blk.IsToggleOpen()
			blk.Type = "toggleHeading"
			blk.Attrs = map[string]any{"level": lvl, "open": open}
			if persistedID != "" {
				blk.Attrs["id"] = persistedID
			}
			if sum, _ := blk.ToggleParts(); sum != nil {
				return sum.ID, true
			}
			return blk.ID, true
		case "paragraph", "h1", "h2", "h3", "h4", "h5", "h6":
			ensureToggleChildren(blk)
			sum, body := blk.ToggleParts()
			headID := blk.ID
			headPersistedID := persistedID
			var headInlines []InlineNode
			if sum != nil {
				headID = sum.ID
				headInlines = cloneInlineSlice(sum.Inlines)
				if spid := strings.TrimSpace(sum.AttrString("id")); spid != "" && headPersistedID == "" {
					headPersistedID = spid
				}
			}
			var headBlk *BlockNode
			if targetKind == "paragraph" {
				headBlk = &BlockNode{ID: headID, Type: "paragraph", Inlines: headInlines}
			} else {
				lvl := int(targetKind[1] - '0')
				headBlk = &BlockNode{ID: headID, Type: "heading", Attrs: map[string]any{"level": lvl}, Inlines: headInlines}
			}
			if headPersistedID != "" {
				headBlk.SetAttr("id", headPersistedID)
			}
			reps := []*BlockNode{headBlk}
			if body != nil {
				for i, ch := range body.Children {
					if ch == nil {
						continue
					}
					if len(body.Children) == 1 && i == 0 && ch.IsEmptyParagraph() {
						continue
					}
					reps = append(reps, ch)
				}
			}
			*loc.List = slices.Replace(*loc.List, loc.Index, loc.Index+1, reps...)
			d.InvalidateIndex()
			return headBlk.ID, true
		}
	}
	lines := extractRichLines(blk)
	firstInlines := []InlineNode(nil)
	if len(lines) > 0 {
		firstInlines = lines[0]
	}
	plain := linesToPlainCode(lines)

	var replacements []*BlockNode
	switch targetKind {
	case "paragraph":
		if len(lines) <= 1 {
			p := &BlockNode{ID: blk.ID, Type: "paragraph", Inlines: firstInlines}
			replacements = []*BlockNode{p}
			newFocusID = p.ID
		} else {
			for i, ln := range lines {
				id := nextBlockID()
				if i == 0 {
					id = blk.ID
				}
				replacements = append(replacements, &BlockNode{ID: id, Type: "paragraph", Inlines: ln})
			}
			newFocusID = replacements[0].ID
		}
	case "h1", "h2", "h3", "h4", "h5", "h6":
		lvl := int(targetKind[1] - '0')
		h := &BlockNode{ID: blk.ID, Type: "heading", Attrs: map[string]any{"level": lvl}, Inlines: firstInlines}
		replacements = append(replacements, h)
		for _, ln := range lines[1:] {
			replacements = append(replacements, &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: ln})
		}
		newFocusID = h.ID
	case "toggleH1", "toggleH2", "toggleH3", "toggleH4":
		lvl := int(targetKind[7] - '0')
		next := NewToggleHeadingBlock(lvl, "", true)
		sum, body := next.ToggleParts()
		if sum != nil {
			sum.Inlines = firstInlines
			newFocusID = sum.ID
		}
		if body != nil {
			if blk.Type == "blockquote" || blk.Type == "callout" {
				children := extractContainerBlocks(blk)
				if len(children) > 1 {
					body.Children = children[1:]
				}
			} else if len(lines) > 1 {
				body.Children = nil
				for _, ln := range lines[1:] {
					body.Children = append(body.Children, &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: ln})
				}
			}
		}
		replacements = []*BlockNode{next}
	case "toggleBlock":
		next := NewToggleBlock("", true)
		sum, body := next.ToggleParts()
		if sum != nil {
			sum.Inlines = firstInlines
			newFocusID = sum.ID
		}
		if body != nil {
			if blk.Type == "blockquote" || blk.Type == "callout" {
				children := extractContainerBlocks(blk)
				if len(children) > 1 {
					body.Children = children[1:]
				}
			} else if len(lines) > 1 {
				body.Children = nil
				for _, ln := range lines[1:] {
					body.Children = append(body.Children, &BlockNode{ID: nextBlockID(), Type: "paragraph", Inlines: ln})
				}
			}
		}
		replacements = []*BlockNode{next}
	case "bulletList":
		items := extractListItemsForTarget(blk, "listItem")
		next := &BlockNode{ID: nextBlockID(), Type: "bulletList", Children: items}
		replacements = []*BlockNode{next}
		if len(items) > 0 && len(items[0].Children) > 0 {
			newFocusID = items[0].Children[0].ID
		}
	case "orderedList":
		items := extractListItemsForTarget(blk, "listItem")
		start := blk.AttrInt("start", 1)
		next := &BlockNode{ID: nextBlockID(), Type: "orderedList", Attrs: map[string]any{"start": start}, Children: items}
		replacements = []*BlockNode{next}
		if len(items) > 0 && len(items[0].Children) > 0 {
			newFocusID = items[0].Children[0].ID
		}
	case "taskList":
		items := extractListItemsForTarget(blk, "taskItem")
		next := &BlockNode{ID: nextBlockID(), Type: "taskList", Children: items}
		replacements = []*BlockNode{next}
		if len(items) > 0 && len(items[0].Children) > 0 {
			newFocusID = items[0].Children[0].ID
		}
	case "blockquote":
		children := extractContainerBlocks(blk)
		next := &BlockNode{ID: nextBlockID(), Type: "blockquote", Children: children}
		replacements = []*BlockNode{next}
		if len(children) > 0 {
			newFocusID = children[0].ID
		}
	case "callout":
		children := extractContainerBlocks(blk)
		variant := "info"
		emoji := defaultCalloutEmoji(variant)
		hue := ""
		if blk.Type == "callout" {
			if v := blk.AttrString("variant"); v != "" {
				variant = v
			}
			if em := blk.AttrString("emoji"); em != "" {
				emoji = em
			}
			hue = strings.TrimSpace(blk.AttrString("hue"))
		}
		attrs := map[string]any{"variant": variant, "emoji": emoji}
		if hue != "" {
			attrs["hue"] = hue
		}
		next := &BlockNode{
			ID:       nextBlockID(),
			Type:     "callout",
			Attrs:    attrs,
			Children: children,
		}
		replacements = []*BlockNode{next}
		if len(children) > 0 {
			newFocusID = children[0].ID
		}
	case "codeBlock":
		next := NewCodeBlock("plaintext", plain)
		replacements = []*BlockNode{next}
		newFocusID = next.ID
	case "mermaid":
		src := plain
		if strings.TrimSpace(src) == "" {
			src = "flowchart TD\n  A[Start] --> B[Done]"
		}
		next := NewCodeBlock("mermaid", src)
		replacements = []*BlockNode{next}
		newFocusID = next.ID
	case "blockMath":
		latex := strings.TrimSpace(plain)
		next := NewBlockMathBlock(latex)
		replacements = []*BlockNode{next}
		newFocusID = next.ID
	case "horizontalRule":
		next := NewHorizontalRuleBlock()
		replacements = []*BlockNode{next}
		newFocusID = next.ID
	case "table":
		next := NewTableBlock(3, 3)
		if len(firstInlines) > 0 {
			next.Children[0].Children[0].Children[0].Inlines = firstInlines
		}
		replacements = []*BlockNode{next}
		newFocusID = next.Children[0].Children[0].Children[0].ID
	case "columns2", "columns3", "columns4":
		cols := int(targetKind[7] - '0')
		next := NewColumnList(cols)
		children := extractContainerBlocks(blk)
		if len(children) > 0 {
			next.Children[0].Children = children
		}
		replacements = []*BlockNode{next}
		newFocusID = next.Children[0].Children[0].ID
	case "image":
		next := NewImageBlock("", nil, nil, plain)
		replacements = []*BlockNode{next}
		newFocusID = next.ID
	default:
		return "", false
	}
	if len(replacements) == 0 {
		return "", false
	}
	if persistedID != "" && replacements[0] != nil && strings.TrimSpace(replacements[0].AttrString("id")) == "" {
		replacements[0].SetAttr("id", persistedID)
	}
	if newFocusID == "" {
		newFocusID = replacements[0].ID
	}
	*loc.List = slices.Replace(*loc.List, loc.Index, loc.Index+1, replacements...)
	d.InvalidateIndex()
	return newFocusID, true
}

func (d *DocumentAST) convertSingleListItem(item *BlockNode, targetKind string) (string, bool) {
	if item == nil {
		return "", false
	}
	itemLoc, okItem := d.FindBlock(item.ID)
	if !okItem || itemLoc.List == nil || itemLoc.Parent == nil {
		return "", false
	}
	listNode := itemLoc.Parent
	listLoc, okList := d.FindBlock(listNode.ID)
	if !okList || listLoc.List == nil {
		return "", false
	}
	var primary *BlockNode
	var extraChildren []*BlockNode
	for i, ch := range item.Children {
		if i == 0 && ch != nil && isInlineBearingBlock(ch.Type) {
			primary = ch
		} else if ch != nil {
			extraChildren = append(extraChildren, ch)
		}
	}
	if primary == nil {
		primary = NewParagraphBlock("")
	}
	if targetKind == listNode.Type {
		return primary.ID, true
	}

	seed := &BlockNode{
		ID:      primary.ID,
		Type:    "paragraph",
		Inlines: cloneInlineSlice(primary.Inlines),
	}
	if pid := strings.TrimSpace(primary.AttrString("id")); pid != "" {
		seed.SetAttr("id", pid)
	} else if ipid := strings.TrimSpace(item.AttrString("id")); ipid != "" {
		seed.SetAttr("id", ipid)
	}
	tmpDoc := &DocumentAST{Blocks: []*BlockNode{seed}}
	focusID, ok := tmpDoc.ConvertBlock(seed.ID, targetKind)
	if !ok || len(tmpDoc.Blocks) == 0 {
		return "", false
	}

	converted := tmpDoc.Blocks
	if len(extraChildren) > 0 {
		first := converted[0]
		switch first.Type {
		case "bulletList", "orderedList", "taskList":
			if len(first.Children) > 0 {
				first.Children[0].Children = append(first.Children[0].Children, extraChildren...)
				extraChildren = nil
			}
		case "toggleBlock", "toggleHeading":
			if _, body := first.ToggleParts(); body != nil {
				body.Children = append(body.Children, extraChildren...)
				extraChildren = nil
			}
		case "blockquote", "callout":
			first.Children = append(first.Children, extraChildren...)
			extraChildren = nil
		}
	}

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
	reps = append(reps, converted...)
	if len(extraChildren) > 0 {
		reps = append(reps, extraChildren...)
	}
	if idx+1 < len(items) {
		afterAttrs := cloneAttrMap(listNode.Attrs)
		afterList := &BlockNode{
			ID:       nextBlockID(),
			Type:     listNode.Type,
			Attrs:    afterAttrs,
			Children: slices.Clone(items[idx+1:]),
		}
		reps = append(reps, afterList)
	}
	*listLoc.List = slices.Replace(*listLoc.List, listLoc.Index, listLoc.Index+1, reps...)
	d.InvalidateIndex()
	return focusID, true
}

// --- Immutable 200-step CoW Undo/Redo History Stack (32 MiB soft budget) ---

type historyEntry struct {
	Doc             *DocumentAST
	FocusBlockID    string
	SelectedBlockID string
	SelAnchor       int
	SelCaret        int
	CoalesceKey     string
	Timestamp       time.Time
	EstBytes        int64
}

// HistoryStack stores up to 200 immutable (optionally CoW-shared) DocumentAST snapshots
// bounded by a soft memory budget (default 32 MiB) with amortized O(1) oldest-entry eviction.
type HistoryStack struct {
	undo        []historyEntry
	undoBase    []historyEntry
	undoDropped int
	undoBytes   int64
	redo        []historyEntry
	redoBase    []historyEntry
	redoDropped int
	redoBytes   int64
	maxBytes    int64
	coalesce    bool
}

func (h *HistoryStack) byteLimit() int64 {
	if h.maxBytes > 0 {
		return h.maxBytes
	}
	return defaultMaxHistoryBytes
}

func compactHistorySlice(stack, base *[]historyEntry, dropped *int) {
	if *dropped <= 0 || len(*base) == 0 {
		return
	}
	n := len(*stack)
	copy(*base, *stack)
	clearEnd := min(len(*base), n+*dropped)
	if clearEnd > n {
		clear((*base)[n:clearEnd])
	}
	*stack = (*base)[:n]
	*dropped = 0
}

func appendHistorySlice(stack, base *[]historyEntry, dropped *int, stackBytes *int64, otherBytes int64, entry historyEntry, maxSteps int, maxBytes int64) {
	if entry.EstBytes < 64 {
		entry.EstBytes = 64
	}
	if entry.Doc != nil {
		entry.Doc.gen = 0
	}
	if *dropped >= maxSteps/2 && len(*stack) == cap(*stack) {
		compactHistorySlice(stack, base, dropped)
	}
	oldCap := cap(*stack)
	*stack = append(*stack, entry)
	if *dropped == 0 || cap(*stack) != oldCap {
		*base = (*stack)[:cap(*stack)]
		*dropped = 0
	}
	*stackBytes += entry.EstBytes
	for len(*stack) > maxSteps || (len(*stack) > 1 && *stackBytes+otherBytes > maxBytes) {
		*stackBytes -= (*stack)[0].EstBytes
		if *stackBytes < 0 {
			*stackBytes = 0
		}
		(*stack)[0] = historyEntry{}
		*stack = (*stack)[1:]
		*dropped++
	}
	if *dropped >= maxSteps {
		compactHistorySlice(stack, base, dropped)
	}
}

func popHistorySlice(stack, base *[]historyEntry, dropped *int, stackBytes *int64) (historyEntry, bool) {
	n := len(*stack)
	if n == 0 {
		return historyEntry{}, false
	}
	entry := (*stack)[n-1]
	(*stack)[n-1] = historyEntry{}
	*stack = (*stack)[:n-1]
	*stackBytes -= entry.EstBytes
	if *stackBytes < 0 {
		*stackBytes = 0
	}
	if len(*stack) == 0 && *dropped > 0 && len(*base) > 0 {
		*stack = (*base)[:0]
		*dropped = 0
	}
	return entry, true
}

func (h *HistoryStack) clearRedo() {
	if len(h.redo) > 0 {
		clear(h.redo)
	}
	if h.redoDropped > 0 && len(h.redoBase) > 0 {
		h.redo = h.redoBase[:0]
		h.redoDropped = 0
	} else {
		h.redo = h.redo[:0]
	}
	h.redoBytes = 0
}

// DropLastUndo discards the most recent undo entry while keeping memory accounting consistent.
func (h *HistoryStack) DropLastUndo() bool {
	_, ok := popHistorySlice(&h.undo, &h.undoBase, &h.undoDropped, &h.undoBytes)
	return ok
}

// DropUndoWithCoalesceKey pops trailing undo entries matching coalesceKey.
func (h *HistoryStack) DropUndoWithCoalesceKey(coalesceKey string) {
	for len(h.undo) > 0 && h.undo[len(h.undo)-1].CoalesceKey == coalesceKey {
		h.DropLastUndo()
	}
}

// detachFromLive rewrites any CoW-shared references inside undo/redo pointing into live with
// memoized detached copies (preserving structural sharing and cachedJSON across history entries)
// and returns an isolated snapshot of live built from the same memo table.
func (h *HistoryStack) detachFromLive(live *DocumentAST) *DocumentAST {
	if live == nil {
		return NewEmptyDocumentAST()
	}
	if !live.shared {
		return live.Clone()
	}
	liveNodes := make(map[*BlockNode]struct{}, max(8, len(live.Blocks)))
	var collectLive func(nodes []*BlockNode)
	collectLive = func(nodes []*BlockNode) {
		for _, b := range nodes {
			if b == nil {
				continue
			}
			liveNodes[b] = struct{}{}
			if len(b.Children) > 0 {
				collectLive(b.Children)
			}
		}
	}
	collectLive(live.Blocks)

	memo := make(map[*BlockNode]*BlockNode, len(liveNodes))
	visited := make(map[*BlockNode]struct{}, len(liveNodes))
	var detachNode func(n *BlockNode) *BlockNode
	detachNode = func(n *BlockNode) *BlockNode {
		if n == nil {
			return nil
		}
		if rep, ok := memo[n]; ok {
			return rep
		}
		if _, isLive := liveNodes[n]; isLive {
			cp := &BlockNode{
				ID:         n.ID,
				Type:       n.Type,
				Attrs:      cloneAttrMap(n.Attrs),
				Inlines:    cloneInlineSlice(n.Inlines),
				cachedJSON: n.cachedJSON,
			}
			if len(n.RawJSON) > 0 {
				cp.RawJSON = bytes.Clone(n.RawJSON)
			}
			memo[n] = cp
			if len(n.Children) > 0 {
				cp.Children = make([]*BlockNode, len(n.Children))
				for i, ch := range n.Children {
					cp.Children[i] = detachNode(ch)
				}
			}
			return cp
		}
		if _, done := visited[n]; done {
			return n
		}
		visited[n] = struct{}{}
		for i, ch := range n.Children {
			if rep := detachNode(ch); rep != ch {
				n.Children[i] = rep
			}
		}
		return n
	}

	rewriteStack := func(entries []historyEntry) {
		for i := range entries {
			doc := entries[i].Doc
			if doc == nil || !doc.shared {
				continue
			}
			if len(doc.Blocks) > 0 && len(live.Blocks) > 0 && &doc.Blocks[0] == &live.Blocks[0] {
				doc.Blocks = slices.Clone(doc.Blocks)
			}
			replaced := false
			for j, b := range doc.Blocks {
				if rep := detachNode(b); rep != b {
					doc.Blocks[j] = rep
					replaced = true
				}
			}
			if replaced || doc.idIndex != nil {
				doc.idIndex = nil
			}
			doc.gen = 0
		}
	}
	rewriteStack(h.undo)
	rewriteStack(h.redo)

	before := &DocumentAST{
		Attrs:    cloneAttrMap(live.Attrs),
		Blocks:   make([]*BlockNode, len(live.Blocks)),
		cowEpoch: live.cowEpoch,
		shared:   len(h.undo) > 0 || len(h.redo) > 0,
	}
	for i, b := range live.Blocks {
		before.Blocks[i] = detachNode(b)
	}
	live.shared = false
	live.gen = 0
	live.cowEpoch = nextASTGen()
	return before
}

// CanCoalesce reports whether a push with coalesceKey at now would coalesce into the
// latest undo entry without storing a new DocumentAST snapshot.
func (h *HistoryStack) CanCoalesce(coalesceKey string, now time.Time) bool {
	if coalesceKey == "" || !h.coalesce || len(h.undo) == 0 {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	last := &h.undo[len(h.undo)-1]
	return last.CoalesceKey == coalesceKey && now.Sub(last.Timestamp) < coalesceWindow
}

// TouchCoalesce refreshes the coalesced entry's timestamp and clears redo.
func (h *HistoryStack) TouchCoalesce(now time.Time) {
	if len(h.undo) == 0 {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	h.undo[len(h.undo)-1].Timestamp = now
	h.clearRedo()
}

// Push records the state *before* a mutation (cloning before defensively).
func (h *HistoryStack) Push(before *DocumentAST, focusID string, anchor, caret int, coalesceKey string, now time.Time) {
	h.PushWithSelection(before, focusID, "", anchor, caret, coalesceKey, now)
}

// PushOwned records an already-cloned DocumentAST without cloning it a second time.
func (h *HistoryStack) PushOwned(before *DocumentAST, focusID string, anchor, caret int, coalesceKey string, now time.Time) {
	h.PushWithSelectionOwned(before, focusID, "", anchor, caret, coalesceKey, now)
}

// PushOwnedBytes records an already-isolated (or CoW-forked) snapshot using an explicit incremental byte estimate.
func (h *HistoryStack) PushOwnedBytes(before *DocumentAST, focusID string, anchor, caret int, coalesceKey string, now time.Time, estBytes int64) {
	h.PushWithSelectionOwnedBytes(before, focusID, "", anchor, caret, coalesceKey, now, estBytes)
}

// PushWithSelection records the state *before* a mutation, preserving either a focused
// text block ID or a selected non-text block ID so Undo/Redo restores keyboard focus cleanly.
func (h *HistoryStack) PushWithSelection(before *DocumentAST, focusID, selectedID string, anchor, caret int, coalesceKey string, now time.Time) {
	if before == nil {
		return
	}
	if h.CanCoalesce(coalesceKey, now) {
		h.TouchCoalesce(now)
		return
	}
	h.PushWithSelectionOwned(before.Clone(), focusID, selectedID, anchor, caret, coalesceKey, now)
}

// PushWithSelectionOwned records an already-cloned DocumentAST without cloning it again.
func (h *HistoryStack) PushWithSelectionOwned(before *DocumentAST, focusID, selectedID string, anchor, caret int, coalesceKey string, now time.Time) {
	if before == nil {
		return
	}
	h.PushWithSelectionOwnedBytes(before, focusID, selectedID, anchor, caret, coalesceKey, now, estimateDocumentBytes(before))
}

// PushWithSelectionOwnedBytes records an owned (or CoW-forked) DocumentAST with its estimated incremental memory footprint.
func (h *HistoryStack) PushWithSelectionOwnedBytes(before *DocumentAST, focusID, selectedID string, anchor, caret int, coalesceKey string, now time.Time, estBytes int64) {
	if before == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if h.CanCoalesce(coalesceKey, now) {
		h.TouchCoalesce(now)
		return
	}
	h.clearRedo()
	appendHistorySlice(&h.undo, &h.undoBase, &h.undoDropped, &h.undoBytes, 0, historyEntry{
		Doc:             before,
		FocusBlockID:    focusID,
		SelectedBlockID: selectedID,
		SelAnchor:       anchor,
		SelCaret:        caret,
		CoalesceKey:     coalesceKey,
		Timestamp:       now,
		EstBytes:        estBytes,
	}, maxHistorySteps, h.byteLimit())
	h.coalesce = coalesceKey != ""
}

// BreakCoalescing forces the next edit to start a fresh undo step.
func (h *HistoryStack) BreakCoalescing() {
	h.coalesce = false
}

// Clear resets both undo and redo stacks.
func (h *HistoryStack) Clear() {
	h.undo = nil
	h.undoBase = nil
	h.undoDropped = 0
	h.undoBytes = 0
	h.redo = nil
	h.redoBase = nil
	h.redoDropped = 0
	h.redoBytes = 0
	h.coalesce = false
}

func (h *HistoryStack) CanUndo() bool { return len(h.undo) > 0 }
func (h *HistoryStack) CanRedo() bool { return len(h.redo) > 0 }
func (h *HistoryStack) UndoLen() int  { return len(h.undo) }
func (h *HistoryStack) RedoLen() int  { return len(h.redo) }

// Undo pops the latest undo entry, pushing current onto redo.
func (h *HistoryStack) Undo(current *DocumentAST, focusID string, anchor, caret int) (historyEntry, bool) {
	return h.UndoWithSelection(current, focusID, "", anchor, caret)
}

// UndoWithSelection pops the latest undo entry while saving both focusID and selectedID onto redo.
func (h *HistoryStack) UndoWithSelection(current *DocumentAST, focusID, selectedID string, anchor, caret int) (historyEntry, bool) {
	if len(h.undo) == 0 {
		return historyEntry{}, false
	}
	return h.UndoWithSelectionOwned(current.Clone(), focusID, selectedID, anchor, caret)
}

// UndoWithSelectionOwned pops the latest undo entry, taking ownership of current (no clone).
func (h *HistoryStack) UndoWithSelectionOwned(current *DocumentAST, focusID, selectedID string, anchor, caret int) (historyEntry, bool) {
	entry, ok := popHistorySlice(&h.undo, &h.undoBase, &h.undoDropped, &h.undoBytes)
	if !ok {
		return historyEntry{}, false
	}
	redoEst := entry.EstBytes
	if current != nil && !current.shared {
		redoEst = estimateDocumentBytes(current)
	}
	if entry.Doc != nil && entry.Doc.shared {
		entry.Doc.gen = 0
	}
	appendHistorySlice(&h.redo, &h.redoBase, &h.redoDropped, &h.redoBytes, h.undoBytes, historyEntry{
		Doc:             current,
		FocusBlockID:    focusID,
		SelectedBlockID: selectedID,
		SelAnchor:       anchor,
		SelCaret:        caret,
		EstBytes:        redoEst,
	}, maxHistorySteps, h.byteLimit())
	h.coalesce = false
	return entry, true
}

// Redo pops the latest redo entry, pushing current onto undo.
func (h *HistoryStack) Redo(current *DocumentAST, focusID string, anchor, caret int) (historyEntry, bool) {
	return h.RedoWithSelection(current, focusID, "", anchor, caret)
}

// RedoWithSelection pops the latest redo entry while saving both focusID and selectedID onto undo.
func (h *HistoryStack) RedoWithSelection(current *DocumentAST, focusID, selectedID string, anchor, caret int) (historyEntry, bool) {
	if len(h.redo) == 0 {
		return historyEntry{}, false
	}
	return h.RedoWithSelectionOwned(current.Clone(), focusID, selectedID, anchor, caret)
}

// RedoWithSelectionOwned pops the latest redo entry, taking ownership of current (no clone).
func (h *HistoryStack) RedoWithSelectionOwned(current *DocumentAST, focusID, selectedID string, anchor, caret int) (historyEntry, bool) {
	entry, ok := popHistorySlice(&h.redo, &h.redoBase, &h.redoDropped, &h.redoBytes)
	if !ok {
		return historyEntry{}, false
	}
	undoEst := entry.EstBytes
	if current != nil && !current.shared {
		undoEst = estimateDocumentBytes(current)
	}
	if entry.Doc != nil && entry.Doc.shared {
		entry.Doc.gen = 0
	}
	appendHistorySlice(&h.undo, &h.undoBase, &h.undoDropped, &h.undoBytes, h.redoBytes, historyEntry{
		Doc:             current,
		FocusBlockID:    focusID,
		SelectedBlockID: selectedID,
		SelAnchor:       anchor,
		SelCaret:        caret,
		EstBytes:        undoEst,
	}, maxHistorySteps, h.byteLimit())
	h.coalesce = false
	return entry, true
}

// --- Helpers ---

func cloneAttrMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAttrValue(v)
	}
	return out
}

func cloneAttrValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneAttrMap(tv)
	case []any:
		cp := make([]any, len(tv))
		for i, item := range tv {
			cp[i] = cloneAttrValue(item)
		}
		return cp
	case []int:
		return slices.Clone(tv)
	case []float64:
		return slices.Clone(tv)
	case *float64:
		if tv == nil {
			return nil
		}
		f := *tv
		return &f
	case *int:
		if tv == nil {
			return nil
		}
		n := *tv
		return &n
	default:
		return v
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func normalizeCalloutVariant(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "tip", "warn", "note":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "info"
	}
}

func defaultCalloutEmoji(variant string) string {
	switch normalizeCalloutVariant(variant) {
	case "tip":
		return "💡"
	case "warn":
		return "⚠️"
	case "note":
		return "📝"
	default:
		return "ℹ️"
	}
}

func calloutHueForVariant(variant string) string {
	switch normalizeCalloutVariant(variant) {
	case "tip":
		return "green"
	case "warn":
		return "orange"
	case "note":
		return "purple"
	default:
		return "blue"
	}
}

// HeadingRef pairs an extracted TOC heading with its BlockNode ID for jump/scroll navigation.
type HeadingRef struct {
	BlockID string
	Item    tiptap.HeadingItem
}

// ExtractHeadingRefs walks DocumentAST in document order and returns every non-empty
// heading and toggleHeading paired with its BlockNode ID.
func ExtractHeadingRefs(doc *DocumentAST) []HeadingRef {
	if doc == nil {
		return nil
	}
	var out []HeadingRef
	for _, b := range doc.Blocks {
		collectHeadingRefs(b, &out)
	}
	return out
}

func collectHeadingRefs(b *BlockNode, out *[]HeadingRef) {
	if b == nil || b.Type == "codeBlock" {
		return
	}
	switch b.Type {
	case "heading":
		lvl := b.HeadingLevel()
		txt := strings.TrimSpace(strings.Join(strings.Fields(InlinesPlainText(b.Inlines)), " "))
		if txt != "" {
			*out = append(*out, HeadingRef{
				BlockID: b.ID,
				Item:    tiptap.HeadingItem{Text: txt, Level: lvl, Kind: "heading"},
			})
		}
		return
	case "toggleHeading":
		lvl := b.HeadingLevel()
		sum, body := b.ToggleParts()
		if sum != nil {
			txt := strings.TrimSpace(strings.Join(strings.Fields(InlinesPlainText(sum.Inlines)), " "))
			if txt != "" {
				*out = append(*out, HeadingRef{
					BlockID: b.ID,
					Item:    tiptap.HeadingItem{Text: txt, Level: lvl, Kind: "toggleHeading"},
				})
			}
		}
		if body != nil {
			for _, ch := range body.Children {
				collectHeadingRefs(ch, out)
			}
		}
		return
	}
	for _, ch := range b.Children {
		collectHeadingRefs(ch, out)
	}
}

func formatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KB", "MB", "GB", "TB"}
	if exp >= len(suffixes) {
		exp = len(suffixes) - 1
	}
	return fmt.Sprintf("%.1f %s", float64(n)/float64(div), suffixes[exp])
}

// EnclosingTableCell walks loc (and its ancestor chain) to find the nearest enclosing
// tableCell / tableHeader, returning its parent table BlockNode and (rowIdx, colIdx).
func EnclosingTableCell(loc *BlockLocation) (tbl *BlockNode, rowIdx, colIdx int, ok bool) {
	if loc == nil {
		return nil, -1, -1, false
	}
	chain := make([]*BlockNode, 0, len(loc.Ancestors)+1)
	chain = append(chain, loc.Ancestors...)
	if loc.Block != nil {
		chain = append(chain, loc.Block)
	}
	for i := len(chain) - 1; i >= 2; i-- {
		cell := chain[i]
		row := chain[i-1]
		table := chain[i-2]
		if (cell.Type == "tableCell" || cell.Type == "tableHeader") && row.Type == "tableRow" && table.Type == "table" {
			rIdx := slices.Index(table.Children, row)
			cIdx := slices.Index(row.Children, cell)
			if rIdx >= 0 && cIdx >= 0 {
				return table, rIdx, cIdx, true
			}
		}
	}
	return nil, -1, -1, false
}

// ParseMarkdownBlocks converts Markdown text (including GFM headings, inline marks, nested lists,
// blockquotes, callouts, fenced code/Mermaid blocks, GFM pipe tables, display/inline math,
// horizontal rules, toggles, columns, and CAS media) into AST BlockNodes.
func ParseMarkdownBlocks(md string) []*BlockNode {
	return ParseMarkdownBlocksWithImages(md, nil)
}

// ParseMarkdownBlocksWithImages converts Markdown text into AST BlockNodes, optionally resolving
// Markdown images (`![alt](url)`) via resolveImage into moteImage block nodes.
func ParseMarkdownBlocksWithImages(md string, resolveImage tiptap.ImageResolver) []*BlockNode {
	normalized := normalizePasteLineEndings(md)
	if strings.TrimSpace(normalized) == "" {
		return nil
	}
	parsed := DecodeDocument(tiptap.MarkdownToDocBytesWithImages(normalized, resolveImage))
	if parsed == nil || len(parsed.Blocks) == 0 {
		return nil
	}
	return parsed.Blocks
}

func normalizePasteLineEndings(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// inlinesHaveFormatting reports whether inlines contain any inline marks or non-text inline nodes
// (such as inlineMath, noteLink, hardBreak, or preserved unknown inline nodes).
func inlinesHaveFormatting(inlines []InlineNode) bool {
	for _, in := range inlines {
		if in.Type != "text" || len(in.Marks) > 0 {
			return true
		}
	}
	return false
}

// inlinesRichRuneLen returns the exact rune length of inlines when converted to richtext.Text.
func inlinesRichRuneLen(inlines []InlineNode) int {
	total := 0
	for _, in := range inlines {
		total += inlineRichRuneLen(in)
	}
	return total
}

// mergeInlineNodes concatenates inline slices while coalescing adjacent text nodes with identical marks.
func mergeInlineNodes(parts ...[]InlineNode) []InlineNode {
	var out []InlineNode
	for _, part := range parts {
		for _, in := range part {
			if in.Type == "text" && in.Text == "" {
				continue
			}
			cp := in.Clone()
			if cp.Type == "text" && len(out) > 0 && out[len(out)-1].Type == "text" && marksEqual(out[len(out)-1].Marks, cp.Marks) {
				out[len(out)-1].Text += cp.Text
				continue
			}
			out = append(out, cp)
		}
	}
	return out
}

// plainTextToInlines converts raw plain text into unformatted text and hardBreak InlineNodes.
func plainTextToInlines(s string) []InlineNode {
	norm := normalizePasteLineEndings(s)
	if norm == "" {
		return nil
	}
	lines := strings.Split(norm, "\n")
	var out []InlineNode
	for i, line := range lines {
		if i > 0 {
			out = append(out, InlineNode{Type: "hardBreak"})
		}
		if line != "" {
			out = append(out, InlineNode{Type: "text", Text: line})
		}
	}
	return out
}

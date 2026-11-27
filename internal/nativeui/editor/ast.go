package editor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	maxHistorySteps = 200
	coalesceWindow  = time.Second
)

var blockIDSeq atomic.Uint64

func nextBlockID() string {
	return "blk_" + strconv.FormatUint(blockIDSeq.Add(1), 36)
}

// Mark represents a Tiptap/ProseMirror inline mark (bold, italic, strike, underline,
// code, link, textStyle, highlight, or any unrecognized mark preserved losslessly).
type Mark struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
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

// BlockNode represents a ProseMirror block node in the native block editor AST.
// All known Mote block types are decoded into structured Inlines/Children/Attrs,
// while unrecognized block types are preserved verbatim via RawJSON so round-tripping
// never loses user data.
type BlockNode struct {
	ID       string
	Type     string
	Attrs    map[string]any
	Inlines  []InlineNode
	Children []*BlockNode
	RawJSON  json.RawMessage
}

// DocumentAST is the root native AST corresponding to a Tiptap {"type":"doc",...} JSON document.
type DocumentAST struct {
	Attrs  map[string]any
	Blocks []*BlockNode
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

// CloneWithNewIDs returns a deep copy of the block with fresh runtime IDs (for duplication).
func (b *BlockNode) CloneWithNewIDs() *BlockNode {
	cp := b.Clone()
	reassignBlockIDs(cp)
	return cp
}

func reassignBlockIDs(b *BlockNode) {
	if b == nil {
		return
	}
	b.ID = nextBlockID()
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
	level = clampInt(level, 1, 4)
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
	level = clampInt(level, 1, 4)
	sum := &BlockNode{ID: nextBlockID(), Type: "toggleHeadingSummary"}
	if summary != "" {
		sum.Inlines = []InlineNode{{Type: "text", Text: summary}}
	}
	content := &BlockNode{
		ID:       nextBlockID(),
		Type:     "toggleHeadingContent",
		Children: []*BlockNode{NewParagraphBlock("")},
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
		ID:       nextBlockID(),
		Type:     "toggleHeadingContent",
		Children: []*BlockNode{NewParagraphBlock("")},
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
		height = 360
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

// --- Lossless JSON Decode & Encode ---

type rawPMNode struct {
	Type    string            `json:"type"`
	Attrs   map[string]any    `json:"attrs,omitempty"`
	Text    string            `json:"text,omitempty"`
	Marks   []json.RawMessage `json:"marks,omitempty"`
	Content []json.RawMessage `json:"content,omitempty"`
}

func isKnownBlockType(t string) bool {
	switch t {
	case "paragraph", "heading", "toggleHeading", "toggleHeadingSummary", "toggleHeadingContent",
		"toggleBlock", "toggleBlockSummary", "toggleBlockContent",
		"bulletList", "orderedList", "listItem", "taskList", "taskItem",
		"blockquote", "callout", "codeBlock", "horizontalRule",
		"table", "tableRow", "tableHeader", "tableCell",
		"blockMath", "moteImage", "moteAttachment", "moteWhiteboard",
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
	blk := &BlockNode{
		ID:    nextBlockID(),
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
	// Ensure structural invariants for containers when empty.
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
		// If first child was a paragraph, lift its inlines into summary.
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
		if len(extra) == 0 {
			extra = []*BlockNode{NewParagraphBlock("")}
		}
		body = &BlockNode{ID: nextBlockID(), Type: "toggleHeadingContent", Children: extra}
		blk.Children = []*BlockNode{summary, body}
	} else if len(body.Children) == 0 {
		body.Children = []*BlockNode{NewParagraphBlock("")}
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
	case "bold", "italic", "strike", "underline", "code", "link", "textStyle", "highlight":
		return Mark{Type: m.Type, Attrs: m.Attrs}
	default:
		return Mark{Type: m.Type, Attrs: m.Attrs, RawJSON: bytes.Clone(trimmed)}
	}
}

// EncodeDocument serializes DocumentAST back to standard Tiptap ProseMirror JSON.
// Unrecognized block/inline nodes and unknown attributes are emitted losslessly.
func EncodeDocument(doc *DocumentAST) json.RawMessage {
	if doc == nil || len(doc.Blocks) == 0 {
		return json.RawMessage(tiptap.EmptyDocBytes())
	}
	content := make([]json.RawMessage, 0, len(doc.Blocks))
	for _, b := range doc.Blocks {
		if encoded := encodeBlockNode(b); len(encoded) > 0 {
			content = append(content, encoded)
		}
	}
	if len(content) == 0 {
		return json.RawMessage(tiptap.EmptyDocBytes())
	}
	root := map[string]any{
		"type":    "doc",
		"content": content,
	}
	if len(doc.Attrs) > 0 {
		root["attrs"] = doc.Attrs
	}
	out, err := json.Marshal(root)
	if err != nil {
		return json.RawMessage(tiptap.EmptyDocBytes())
	}
	return json.RawMessage(out)
}

func encodeBlockNode(b *BlockNode) json.RawMessage {
	if b == nil {
		return nil
	}
	if len(b.RawJSON) > 0 && !isKnownBlockType(b.Type) {
		return bytes.Clone(b.RawJSON)
	}
	node := map[string]any{
		"type": b.Type,
	}
	if len(b.Attrs) > 0 {
		node["attrs"] = b.Attrs
	}
	if isInlineBearingBlock(b.Type) {
		if len(b.Inlines) > 0 {
			inlines := make([]json.RawMessage, 0, len(b.Inlines))
			for _, in := range b.Inlines {
				if enc := encodeInlineNode(in); len(enc) > 0 {
					inlines = append(inlines, enc)
				}
			}
			if len(inlines) > 0 {
				node["content"] = inlines
			}
		}
	} else if len(b.Children) > 0 {
		children := make([]json.RawMessage, 0, len(b.Children))
		for _, ch := range b.Children {
			if enc := encodeBlockNode(ch); len(enc) > 0 {
				children = append(children, enc)
			}
		}
		if len(children) > 0 {
			node["content"] = children
		}
	}
	out, err := json.Marshal(node)
	if err != nil {
		return nil
	}
	return out
}

func encodeInlineNode(in InlineNode) json.RawMessage {
	if len(in.RawJSON) > 0 && !isKnownInlineType(in.Type) {
		return bytes.Clone(in.RawJSON)
	}
	if in.Type == "text" && in.Text == "" {
		return nil
	}
	node := map[string]any{
		"type": in.Type,
	}
	if in.Type == "text" {
		node["text"] = in.Text
	}
	if len(in.Attrs) > 0 {
		node["attrs"] = in.Attrs
	}
	if len(in.Marks) > 0 {
		marks := make([]json.RawMessage, 0, len(in.Marks))
		for _, m := range in.Marks {
			if len(m.RawJSON) > 0 {
				marks = append(marks, bytes.Clone(m.RawJSON))
				continue
			}
			mo := map[string]any{"type": m.Type}
			if len(m.Attrs) > 0 {
				mo["attrs"] = m.Attrs
			}
			if raw, err := json.Marshal(mo); err == nil {
				marks = append(marks, raw)
			}
		}
		if len(marks) > 0 {
			node["marks"] = marks
		}
	}
	out, err := json.Marshal(node)
	if err != nil {
		return nil
	}
	return out
}

// ComputeEditorChange encodes doc and derives PlainText, Excerpt, CoverBlobHash, and BlobHashes
// using internal/tiptap.ExtractProjection.
func ComputeEditorChange(doc *DocumentAST) contracts.EditorChange {
	raw := EncodeDocument(doc)
	plain, excerpt, cover, blobs := tiptap.ExtractProjection(raw)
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
	b.ensureAttrs()[key] = val
}

func (b *BlockNode) HeadingLevel() int {
	fallback := 1
	if b != nil && b.Type == "toggleHeading" {
		fallback = 2
	}
	return clampInt(b.AttrInt("level", fallback), 1, 4)
}

func (b *BlockNode) IsToggleOpen() bool {
	return b.AttrBool("open", true)
}

func (b *BlockNode) SetToggleOpen(open bool) {
	b.SetAttr("open", open)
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
	case "moteImage":
		return b.AttrString("caption")
	case "moteAttachment":
		return b.AttrString("filename")
	case "moteWhiteboard":
		return b.AttrString("title")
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
	Parent   *BlockNode    // nil when directly in DocumentAST.Blocks
	List     *[]*BlockNode // pointer to the slice containing the block
	Index    int
	Block    *BlockNode
	Ancestors []*BlockNode
}

// FindBlock locates a block by ID anywhere in the document tree.
func (d *DocumentAST) FindBlock(id string) (*BlockLocation, bool) {
	if d == nil || id == "" {
		return nil, false
	}
	return findBlockInSlice(nil, &d.Blocks, id, nil)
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
	return changed
}

// InsertBlockAfter inserts newBlk immediately after targetID (or appends to root if not found).
func (d *DocumentAST) InsertBlockAfter(targetID string, newBlk *BlockNode) {
	if newBlk == nil {
		return
	}
	if loc, ok := d.FindBlock(targetID); ok && loc.List != nil {
		// If target is a toggleHeadingSummary, insert at the start of toggleHeadingContent instead.
		if loc.Block.Type == "toggleHeadingSummary" || loc.Block.Type == "toggleBlockSummary" {
			if loc.Parent != nil {
				_, body := loc.Parent.ToggleParts()
				if body != nil {
					loc.Parent.SetToggleOpen(true)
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
	*loc.List = slices.Replace(*loc.List, loc.Index, loc.Index+1, replacements...)
	if len(d.Blocks) == 0 {
		d.Blocks = []*BlockNode{NewParagraphBlock("")}
	}
	return true
}

// DeleteBlock removes the block with targetID, maintaining container invariants (never leaving doc/column/toggle body empty).
func (d *DocumentAST) DeleteBlock(targetID string) (nextFocusID string, ok bool) {
	loc, found := d.FindBlock(targetID)
	if !found || loc.List == nil {
		return "", false
	}
	// Never delete structural summary/content wrappers directly; delete the parent toggle instead.
	if loc.Block.Type == "toggleHeadingSummary" || loc.Block.Type == "toggleHeadingContent" ||
		loc.Block.Type == "toggleBlockSummary" || loc.Block.Type == "toggleBlockContent" {
		if loc.Parent != nil {
			return d.DeleteBlock(loc.Parent.ID)
		}
		return "", false
	}
	list := *loc.List
	idx := loc.Index
	*loc.List = slices.Delete(list, idx, idx+1)
	if len(*loc.List) == 0 {
		// Keep a valid empty paragraph in doc, column, callout, blockquote, toggle content, or table cell.
		if loc.Parent == nil || loc.Parent.Type == "column" || loc.Parent.Type == "toggleHeadingContent" ||
			loc.Parent.Type == "toggleBlockContent" || loc.Parent.Type == "blockquote" ||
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
	return MoveSiblingBlock(loc.List, loc.Index, loc.Index+delta)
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
	return MoveSiblingBlock(srcLoc.List, srcLoc.Index, dstLoc.Index)
}

// DuplicateBlock duplicates blockID immediately after itself and returns the new block's ID.
func (d *DocumentAST) DuplicateBlock(blockID string) (string, bool) {
	loc, ok := d.FindBlock(blockID)
	if !ok || loc.List == nil {
		return "", false
	}
	dup := loc.Block.CloneWithNewIDs()
	*loc.List = slices.Insert(*loc.List, loc.Index+1, dup)
	return dup.ID, true
}

// ConvertBlock converts a text-bearing block into another block kind while preserving its text/inlines.
func (d *DocumentAST) ConvertBlock(blockID, targetKind string) (newFocusID string, ok bool) {
	loc, found := d.FindBlock(blockID)
	if !found || loc.List == nil {
		return "", false
	}
	blk := loc.Block
	plain := blk.PlainText()
	var inlines []InlineNode
	if isInlineBearingBlock(blk.Type) && len(blk.Inlines) > 0 {
		inlines = make([]InlineNode, len(blk.Inlines))
		for i, in := range blk.Inlines {
			inlines[i] = in.Clone()
		}
	} else if plain != "" {
		inlines = []InlineNode{{Type: "text", Text: plain}}
	}

	var next *BlockNode
	switch targetKind {
	case "paragraph":
		next = &BlockNode{ID: blk.ID, Type: "paragraph", Inlines: inlines}
	case "h1", "h2", "h3", "h4":
		lvl := int(targetKind[1] - '0')
		next = &BlockNode{ID: blk.ID, Type: "heading", Attrs: map[string]any{"level": lvl}, Inlines: inlines}
	case "toggleH1", "toggleH2", "toggleH3", "toggleH4":
		lvl := int(targetKind[7] - '0')
		next = NewToggleHeadingBlock(lvl, "", true)
		sum, _ := next.ToggleParts()
		if sum != nil {
			sum.Inlines = inlines
			newFocusID = sum.ID
		}
	case "toggleBlock":
		next = NewToggleBlock("", true)
		sum, _ := next.ToggleParts()
		if sum != nil {
			sum.Inlines = inlines
			newFocusID = sum.ID
		}
	case "bulletList":
		next = NewBulletListBlock("")
		next.Children[0].Children[0].Inlines = inlines
		newFocusID = next.Children[0].Children[0].ID
	case "orderedList":
		next = NewOrderedListBlock(1, "")
		next.Children[0].Children[0].Inlines = inlines
		newFocusID = next.Children[0].Children[0].ID
	case "taskList":
		next = NewTaskListBlock(false, "")
		next.Children[0].Children[0].Inlines = inlines
		newFocusID = next.Children[0].Children[0].ID
	case "blockquote":
		next = NewBlockquoteBlock("")
		next.Children[0].Inlines = inlines
		newFocusID = next.Children[0].ID
	case "callout":
		next = NewCalloutBlock("info", "", "")
		next.Children[0].Inlines = inlines
		newFocusID = next.Children[0].ID
	case "codeBlock":
		next = NewCodeBlock("plaintext", plain)
		newFocusID = next.ID
	case "mermaid":
		src := plain
		if strings.TrimSpace(src) == "" {
			src = "flowchart TD\n  A[开始] --> B[完成]"
		}
		next = NewCodeBlock("mermaid", src)
		newFocusID = next.ID
	case "blockMath":
		latex := strings.TrimSpace(plain)
		if latex == "" {
			latex = `E = mc^2`
		}
		next = NewBlockMathBlock(latex)
		newFocusID = next.ID
	case "horizontalRule":
		next = NewHorizontalRuleBlock()
		newFocusID = next.ID
	case "table":
		next = NewTableBlock(3, 3)
		if plain != "" {
			next.Children[0].Children[0].Children[0].Inlines = inlines
		}
		newFocusID = next.Children[0].Children[0].Children[0].ID
	case "columns2", "columns3", "columns4":
		cols := int(targetKind[7] - '0')
		next = NewColumnList(cols)
		if len(inlines) > 0 {
			next.Children[0].Children[0].Inlines = inlines
		}
		newFocusID = next.Children[0].Children[0].ID
	default:
		return "", false
	}
	if newFocusID == "" {
		newFocusID = next.ID
	}
	(*loc.List)[loc.Index] = next
	return newFocusID, true
}

// --- Immutable 200-step Undo/Redo History Stack ---

type historyEntry struct {
	Doc          *DocumentAST
	FocusBlockID string
	SelAnchor    int
	SelCaret     int
	CoalesceKey  string
	Timestamp    time.Time
}

// HistoryStack stores up to 200 immutable DocumentAST snapshots with typing coalescing.
type HistoryStack struct {
	undo     []historyEntry
	redo     []historyEntry
	coalesce bool
}

// Push records the state *before* a mutation. When coalesceKey != "" and matches the
// previous typing step within coalesceWindow, the previous undo snapshot is kept so
// consecutive typing undoes as a single step.
func (h *HistoryStack) Push(before *DocumentAST, focusID string, anchor, caret int, coalesceKey string, now time.Time) {
	if before == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if coalesceKey != "" && h.coalesce && len(h.undo) > 0 {
		last := &h.undo[len(h.undo)-1]
		if last.CoalesceKey == coalesceKey && now.Sub(last.Timestamp) < coalesceWindow {
			last.Timestamp = now
			h.redo = h.redo[:0]
			return
		}
	}
	h.undo = append(h.undo, historyEntry{
		Doc:          before.Clone(),
		FocusBlockID: focusID,
		SelAnchor:    anchor,
		SelCaret:     caret,
		CoalesceKey:  coalesceKey,
		Timestamp:    now,
	})
	if len(h.undo) > maxHistorySteps {
		copy(h.undo, h.undo[1:])
		h.undo[len(h.undo)-1] = historyEntry{}
		h.undo = h.undo[:maxHistorySteps]
	}
	h.redo = h.redo[:0]
	h.coalesce = coalesceKey != ""
}

// BreakCoalescing forces the next edit to start a fresh undo step.
func (h *HistoryStack) BreakCoalescing() {
	h.coalesce = false
}

// Clear resets both undo and redo stacks (e.g. when opening a new note).
func (h *HistoryStack) Clear() {
	h.undo = nil
	h.redo = nil
	h.coalesce = false
}

func (h *HistoryStack) CanUndo() bool { return len(h.undo) > 0 }
func (h *HistoryStack) CanRedo() bool { return len(h.redo) > 0 }
func (h *HistoryStack) UndoLen() int  { return len(h.undo) }
func (h *HistoryStack) RedoLen() int  { return len(h.redo) }

// Undo pops the latest undo entry, pushing current onto redo.
func (h *HistoryStack) Undo(current *DocumentAST, focusID string, anchor, caret int) (historyEntry, bool) {
	if len(h.undo) == 0 {
		return historyEntry{}, false
	}
	h.redo = append(h.redo, historyEntry{
		Doc:          current.Clone(),
		FocusBlockID: focusID,
		SelAnchor:    anchor,
		SelCaret:     caret,
	})
	if len(h.redo) > maxHistorySteps {
		h.redo = h.redo[1:]
	}
	n := len(h.undo) - 1
	entry := h.undo[n]
	h.undo[n] = historyEntry{}
	h.undo = h.undo[:n]
	h.coalesce = false
	return entry, true
}

// Redo pops the latest redo entry, pushing current onto undo.
func (h *HistoryStack) Redo(current *DocumentAST, focusID string, anchor, caret int) (historyEntry, bool) {
	if len(h.redo) == 0 {
		return historyEntry{}, false
	}
	h.undo = append(h.undo, historyEntry{
		Doc:          current.Clone(),
		FocusBlockID: focusID,
		SelAnchor:    anchor,
		SelCaret:     caret,
	})
	if len(h.undo) > maxHistorySteps {
		h.undo = h.undo[1:]
	}
	n := len(h.redo) - 1
	entry := h.redo[n]
	h.redo[n] = historyEntry{}
	h.redo = h.redo[:n]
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

// HeadingsWithBlocks walks DocumentAST in document order (recursing through columnList/column,
// toggleHeadingContent, callout, blockquote, etc.) and returns every non-empty H1-H4 heading and
// toggleHeading paired with its BlockNode ID for TOC navigation and ScrollToHeading.
type HeadingRef struct {
	BlockID string
	Item    tiptap.HeadingItem
}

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

// formatBytes formats byte counts cleanly for attachment cards.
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

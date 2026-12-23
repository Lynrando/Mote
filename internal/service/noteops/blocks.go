package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// --- Public DTOs & Inputs for Structured Document Block Operations ---

// DocumentBlockDTO represents a single top-level or nested ProseMirror block in a Mote note.
type DocumentBlockDTO struct {
	ID       string             `json:"id"`
	Path     string             `json:"path"`
	Type     string             `json:"type"`
	Attrs    map[string]any     `json:"attrs,omitempty"`
	Text     string             `json:"text"`
	Markdown string             `json:"markdown"`
	Children []DocumentBlockDTO `json:"children,omitempty"`
}

// NoteBlocksResult wraps the structured block tree of a note.
type NoteBlocksResult struct {
	NoteID     string             `json:"note_id"`
	Title      string             `json:"title"`
	BlockCount int                `json:"block_count"`
	Blocks     []DocumentBlockDTO `json:"blocks"`
}

// NoteBlockMutationResult returns the mutated block(s) alongside the updated block tree of the note.
type NoteBlockMutationResult struct {
	NoteID     string             `json:"note_id"`
	Title      string             `json:"title"`
	Block      *DocumentBlockDTO  `json:"block,omitempty"`
	Inserted   []DocumentBlockDTO `json:"inserted,omitempty"`
	BlockCount int                `json:"block_count"`
	Blocks     []DocumentBlockDTO `json:"blocks"`
}

// DeleteNoteBlockResult reports the outcome of deleting a single block from a note.
type DeleteNoteBlockResult struct {
	Deleted    bool               `json:"deleted"`
	DeletedID  string             `json:"deleted_id"`
	NoteID     string             `json:"note_id"`
	Title      string             `json:"title"`
	BlockCount int                `json:"block_count"`
	Blocks     []DocumentBlockDTO `json:"blocks"`
}

// BlockSpecInput describes a structured block to create/insert without requiring raw ProseMirror JSON.
type BlockSpecInput struct {
	Type           string             `json:"type"`
	Text           string             `json:"text,omitempty"`
	Markdown       string             `json:"markdown,omitempty"`
	Content        string             `json:"content,omitempty"`
	Level          int                `json:"level,omitempty"`
	Open           *bool              `json:"open,omitempty"`
	Checked        *bool              `json:"checked,omitempty"`
	Language       string             `json:"language,omitempty"`
	Code           string             `json:"code,omitempty"`
	SVG            string             `json:"svg,omitempty"`
	Latex          string             `json:"latex,omitempty"`
	HTML           string             `json:"html,omitempty"`
	Variant        string             `json:"variant,omitempty"`
	Emoji          string             `json:"emoji,omitempty"`
	Hue            string             `json:"hue,omitempty"`
	Items          []string           `json:"items,omitempty"`
	Start          int                `json:"start,omitempty"`
	Rows           int                `json:"rows,omitempty"`
	Cols           int                `json:"cols,omitempty"`
	Cells          [][]string         `json:"cells,omitempty"`
	Columns        int                `json:"columns,omitempty"`
	Ratios         []float64          `json:"ratios,omitempty"`
	ColumnBlocks   [][]BlockSpecInput `json:"column_blocks,omitempty"`
	ColumnMarkdown []string           `json:"column_markdown,omitempty"`
	CollectionID   string             `json:"collection_id,omitempty"`
	DatabaseID     string             `json:"database_id,omitempty"`
	WhiteboardID   string             `json:"whiteboard_id,omitempty"`
	Title          string             `json:"title,omitempty"`
	Height         int                `json:"height,omitempty"`
	SHA256         string             `json:"sha256,omitempty"`
	Src            string             `json:"src,omitempty"`
	URL            string             `json:"url,omitempty"`
	Caption        string             `json:"caption,omitempty"`
	Filename       string             `json:"filename,omitempty"`
	MimeType       string             `json:"mime_type,omitempty"`
	Width          *int               `json:"width,omitempty"`
	SizeBytes      int64              `json:"size_bytes,omitempty"`
	Children       []BlockSpecInput   `json:"children,omitempty"`
	Attrs          map[string]any     `json:"attrs,omitempty"`
}

// InsertBlocksInput specifies blocks (via Markdown or structured BlockSpecInput) and target placement.
type InsertBlocksInput struct {
	Position    string           `json:"position,omitempty"`     // start | end | before | after | inside
	TargetBlock string           `json:"target_block,omitempty"` // block id or path ("0", "2.1", "1.0")
	ColumnIndex *int             `json:"column_index,omitempty"` // optional column index when inserting inside a columnList
	Markdown    string           `json:"markdown,omitempty"`
	Blocks      []BlockSpecInput `json:"blocks,omitempty"`
	Block       *BlockSpecInput  `json:"block,omitempty"`
}

// UpdateBlockInput patches a single block's content or typed attributes in-place.
type UpdateBlockInput struct {
	Content  *string        `json:"content,omitempty"`
	Markdown *string        `json:"markdown,omitempty"`
	Latex    *string        `json:"latex,omitempty"`
	HTML     *string        `json:"html,omitempty"`
	Code     *string        `json:"code,omitempty"`
	SVG      *string        `json:"svg,omitempty"`
	Language *string        `json:"language,omitempty"`
	Level    *int           `json:"level,omitempty"`
	Open     *bool          `json:"open,omitempty"`
	Checked  *bool          `json:"checked,omitempty"`
	Variant  *string        `json:"variant,omitempty"`
	Emoji    *string        `json:"emoji,omitempty"`
	Hue      *string        `json:"hue,omitempty"`
	Title     *string        `json:"title,omitempty"`
	Height    *int           `json:"height,omitempty"`
	Width     *int           `json:"width,omitempty"`
	SHA256    *string        `json:"sha256,omitempty"`
	Src       *string        `json:"src,omitempty"`
	URL       *string        `json:"url,omitempty"`
	Caption   *string        `json:"caption,omitempty"`
	Filename  *string        `json:"filename,omitempty"`
	MimeType  *string        `json:"mime_type,omitempty"`
	SizeBytes *int64         `json:"size_bytes,omitempty"`
	Ratios    []float64      `json:"ratios,omitempty"`
	Cells    [][]string     `json:"cells,omitempty"`
	Attrs    map[string]any `json:"attrs,omitempty"`
}

// --- Lossless Raw ProseMirror AST for Block Operations ---

type docBlockTree struct {
	Attrs  map[string]any
	Blocks []*docBlockNode
}

type docBlockNode struct {
	Type     string
	Attrs    map[string]any
	Inlines  []json.RawMessage // populated for inline-bearing blocks (preserves unknown marks like "comment" verbatim)
	Children []*docBlockNode   // populated for container blocks
	RawJSON  json.RawMessage   // populated only for completely unrecognized block node types
}

func isInlineLeafBlockType(t string) bool {
	switch t {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary", "codeBlock":
		return true
	default:
		return false
	}
}

func isKnownDocBlockType(t string) bool {
	switch t {
	case "paragraph", "heading", "toggleHeading", "toggleHeadingSummary", "toggleHeadingContent",
		"toggleBlock", "toggleBlockSummary", "toggleBlockContent",
		"bulletList", "orderedList", "listItem", "taskList", "taskItem",
		"blockquote", "callout", "codeBlock", "horizontalRule",
		"table", "tableRow", "tableHeader", "tableCell",
		"blockMath", "htmlBlock", "moteImage", "moteAttachment", "moteWhiteboard", "moteCollection",
		"columnList", "column":
		return true
	default:
		return false
	}
}

func isInternalTogglePart(t string) bool {
	switch t {
	case "toggleHeadingSummary", "toggleBlockSummary", "toggleHeadingContent", "toggleBlockContent":
		return true
	default:
		return false
	}
}

func decodeDocBlockTree(docJSON []byte) (*docBlockTree, error) {
	norm, err := tiptap.NormalizeDocJSON(docJSON)
	if err != nil {
		return nil, err
	}
	var root struct {
		Type    string            `json:"type"`
		Attrs   map[string]any    `json:"attrs,omitempty"`
		Content []json.RawMessage `json:"content,omitempty"`
	}
	if err := json.Unmarshal(norm, &root); err != nil {
		return nil, err
	}
	tree := &docBlockTree{
		Attrs:  cloneAnyMap(root.Attrs),
		Blocks: make([]*docBlockNode, 0, len(root.Content)),
	}
	for _, rc := range root.Content {
		if b := decodeDocBlockNode(rc); b != nil {
			tree.Blocks = append(tree.Blocks, b)
		}
	}
	if len(tree.Blocks) == 0 {
		tree.Blocks = []*docBlockNode{newEmptyParagraphNode()}
	}
	return tree, nil
}

func decodeDocBlockNode(raw json.RawMessage) *docBlockNode {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var obj struct {
		Type    string            `json:"type"`
		Attrs   map[string]any    `json:"attrs,omitempty"`
		Content []json.RawMessage `json:"content,omitempty"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj.Type == "" {
		return &docBlockNode{Type: "unknown", RawJSON: bytes.Clone(trimmed)}
	}
	if !isKnownDocBlockType(obj.Type) {
		return &docBlockNode{
			Type:    obj.Type,
			Attrs:   cloneAnyMap(obj.Attrs),
			RawJSON: bytes.Clone(trimmed),
		}
	}
	node := &docBlockNode{
		Type:  obj.Type,
		Attrs: cloneAnyMap(obj.Attrs),
	}
	if isInlineLeafBlockType(obj.Type) {
		if len(obj.Content) > 0 {
			node.Inlines = make([]json.RawMessage, len(obj.Content))
			for i, rc := range obj.Content {
				node.Inlines[i] = bytes.Clone(bytes.TrimSpace(rc))
			}
		}
		return node
	}
	if len(obj.Content) > 0 {
		node.Children = make([]*docBlockNode, 0, len(obj.Content))
		for _, rc := range obj.Content {
			if ch := decodeDocBlockNode(rc); ch != nil {
				node.Children = append(node.Children, ch)
			}
		}
	}
	if node.Type == "toggleHeading" || node.Type == "toggleBlock" {
		normalizeToggleStructure(node)
	} else if node.Type == "column" && len(node.Children) == 0 {
		node.Children = []*docBlockNode{newEmptyParagraphNode()}
	}
	return node
}

func normalizeToggleStructure(node *docBlockNode) {
	var sum, body *docBlockNode
	for _, ch := range node.Children {
		if ch == nil {
			continue
		}
		switch ch.Type {
		case "toggleHeadingSummary", "toggleBlockSummary":
			if sum == nil {
				sum = ch
			}
		case "toggleHeadingContent", "toggleBlockContent":
			if body == nil {
				body = ch
			}
		}
	}
	if sum == nil {
		sum = &docBlockNode{Type: "toggleHeadingSummary"}
		if len(node.Children) > 0 && node.Children[0] != nil && node.Children[0].Type == "paragraph" {
			sum.Inlines = cloneRawSlice(node.Children[0].Inlines)
			node.Children = node.Children[1:]
		}
	}
	if body == nil {
		var extra []*docBlockNode
		for _, ch := range node.Children {
			if ch != nil && ch != sum {
				extra = append(extra, ch)
			}
		}
		if len(extra) == 0 {
			extra = []*docBlockNode{newEmptyParagraphNode()}
		}
		body = &docBlockNode{Type: "toggleHeadingContent", Children: extra}
	} else if len(body.Children) == 0 {
		body.Children = []*docBlockNode{newEmptyParagraphNode()}
	}
	node.Children = []*docBlockNode{sum, body}
}

func (node *docBlockNode) toggleParts() (summary, content *docBlockNode) {
	normalizeToggleStructure(node)
	return node.Children[0], node.Children[1]
}

func encodeDocBlockTree(tree *docBlockTree) ([]byte, error) {
	if tree == nil || len(tree.Blocks) == 0 {
		return tiptap.EmptyDocBytes(), nil
	}
	content := make([]json.RawMessage, 0, len(tree.Blocks))
	for _, b := range tree.Blocks {
		if raw := encodeDocBlockNode(b); len(raw) > 0 {
			content = append(content, raw)
		}
	}
	if len(content) == 0 {
		return tiptap.EmptyDocBytes(), nil
	}
	root := map[string]any{
		"type":    "doc",
		"content": content,
	}
	if len(tree.Attrs) > 0 {
		root["attrs"] = tree.Attrs
	}
	return json.Marshal(root)
}

func encodeDocBlockNode(node *docBlockNode) json.RawMessage {
	if node == nil {
		return nil
	}
	if len(node.RawJSON) > 0 && !isKnownDocBlockType(node.Type) {
		return bytes.Clone(node.RawJSON)
	}
	m := map[string]any{
		"type": node.Type,
	}
	if len(node.Attrs) > 0 {
		m["attrs"] = node.Attrs
	}
	if isInlineLeafBlockType(node.Type) {
		if len(node.Inlines) > 0 {
			m["content"] = node.Inlines
		}
	} else if len(node.Children) > 0 {
		children := make([]json.RawMessage, 0, len(node.Children))
		for _, ch := range node.Children {
			if enc := encodeDocBlockNode(ch); len(enc) > 0 {
				children = append(children, enc)
			}
		}
		if len(children) > 0 {
			m["content"] = children
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return raw
}

func newStableBlockID(used map[string]bool) string {
	for {
		u := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
		cand := "blk_" + u[len(u)-10:]
		if !used[cand] {
			if used != nil {
				used[cand] = true
			}
			return cand
		}
	}
}

func collectExistingBlockIDs(nodes []*docBlockNode, used map[string]bool) {
	for _, n := range nodes {
		if n == nil {
			continue
		}
		if id, ok := n.Attrs["id"].(string); ok && strings.TrimSpace(id) != "" {
			used[strings.TrimSpace(id)] = true
		}
		collectExistingBlockIDs(n.Children, used)
	}
}

func ensureStableBlockIDs(tree *docBlockTree) {
	if tree == nil {
		return
	}
	used := map[string]bool{}
	collectExistingBlockIDs(tree.Blocks, used)
	var walk func(nodes []*docBlockNode)
	walk = func(nodes []*docBlockNode) {
		for _, n := range nodes {
			if n == nil || isInternalTogglePart(n.Type) {
				if n != nil {
					walk(n.Children)
				}
				continue
			}
			if n.Attrs == nil {
				n.Attrs = map[string]any{}
			}
			id, _ := n.Attrs["id"].(string)
			if strings.TrimSpace(id) == "" {
				n.Attrs["id"] = newStableBlockID(used)
			}
			walk(n.Children)
		}
	}
	walk(tree.Blocks)
}

func isEmptyPlaceholderParagraph(n *docBlockNode) bool {
	if n == nil || n.Type != "paragraph" || len(n.Children) > 0 {
		return false
	}
	return len(n.Inlines) == 0 || strings.TrimSpace(extractInlinesPlain(n.Inlines)) == "" && len(n.Inlines) == 0
}

func isEffectivelyEmptyRoot(blocks []*docBlockNode) bool {
	return len(blocks) == 1 && isEmptyPlaceholderParagraph(blocks[0]) && blockExplicitID(blocks[0]) == ""
}

func blockExplicitID(n *docBlockNode) string {
	if n == nil || n.Attrs == nil {
		return ""
	}
	s, _ := n.Attrs["id"].(string)
	return strings.TrimSpace(s)
}

func blockEffectiveID(n *docBlockNode, path string) string {
	if id := blockExplicitID(n); id != "" {
		return id
	}
	return "b" + strings.ReplaceAll(path, ".", "_")
}

// logicalChildrenSlice returns a pointer to the logical child slice for path traversal & DTO building.
// For toggleHeading and toggleBlock, children live inside toggleHeadingContent (hiding internal wrapper plumbing).
func logicalChildrenSlice(n *docBlockNode) *[]*docBlockNode {
	if n == nil {
		return nil
	}
	switch n.Type {
	case "toggleHeading", "toggleBlock":
		_, body := n.toggleParts()
		return &body.Children
	default:
		return &n.Children
	}
}

// --- DTO Construction ---

func buildBlockDTOs(nodes []*docBlockNode, prefix string) []DocumentBlockDTO {
	out := make([]DocumentBlockDTO, 0, len(nodes))
	for i, n := range nodes {
		if n == nil || isInternalTogglePart(n.Type) {
			continue
		}
		path := strconv.Itoa(i)
		if prefix != "" {
			path = prefix + "." + strconv.Itoa(i)
		}
		out = append(out, buildSingleBlockDTO(n, path))
	}
	return out
}

func buildSingleBlockDTO(n *docBlockNode, path string) DocumentBlockDTO {
	id := blockEffectiveID(n, path)
	var attrs map[string]any
	if len(n.Attrs) > 0 {
		attrs = cloneAnyMap(n.Attrs)
		delete(attrs, "id")
		if len(attrs) == 0 {
			attrs = nil
		}
	}

	raw := encodeDocBlockNode(n)
	md := tiptap.BlockToMarkdown(raw)
	text := extractDocBlockText(n)

	var childDTOs []DocumentBlockDTO
	switch n.Type {
	case "toggleHeading", "toggleBlock":
		_, body := n.toggleParts()
		if !(len(body.Children) == 1 && isEmptyPlaceholderParagraph(body.Children[0])) {
			childDTOs = buildBlockDTOs(body.Children, path)
		}
	case "listItem", "taskItem":
		// Expose nested sub-blocks (e.g. nested sub-lists) beyond the primary paragraph if present.
		if len(n.Children) > 1 {
			childDTOs = make([]DocumentBlockDTO, 0, len(n.Children)-1)
			for idx := 1; idx < len(n.Children); idx++ {
				if n.Children[idx] != nil {
					childPath := path + "." + strconv.Itoa(idx)
					childDTOs = append(childDTOs, buildSingleBlockDTO(n.Children[idx], childPath))
				}
			}
		}
	default:
		if len(n.Children) > 0 {
			childDTOs = buildBlockDTOs(n.Children, path)
		}
	}

	return DocumentBlockDTO{
		ID:       id,
		Path:     path,
		Type:     n.Type,
		Attrs:    attrs,
		Text:     text,
		Markdown: md,
		Children: childDTOs,
	}
}

func extractDocBlockText(n *docBlockNode) string {
	if n == nil {
		return ""
	}
	switch n.Type {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary", "codeBlock":
		return extractInlinesPlain(n.Inlines)
	case "toggleHeading", "toggleBlock":
		sum, _ := n.toggleParts()
		return extractInlinesPlain(sum.Inlines)
	case "listItem", "taskItem":
		if len(n.Children) > 0 && n.Children[0] != nil && isInlineLeafBlockType(n.Children[0].Type) {
			return extractInlinesPlain(n.Children[0].Inlines)
		}
	case "blockMath":
		s, _ := n.Attrs["latex"].(string)
		return s
	case "htmlBlock":
		s, _ := n.Attrs["html"].(string)
		return tiptap.ExtractHTMLPlainText(s)
	case "moteImage":
		s, _ := n.Attrs["caption"].(string)
		return s
	case "moteAttachment":
		s, _ := n.Attrs["filename"].(string)
		return s
	case "moteWhiteboard", "moteCollection":
		s, _ := n.Attrs["title"].(string)
		return s
	}
	raw := encodeDocBlockNode(n)
	plain, _, _, _ := tiptap.ExtractProjection(wrapSingleBlockInDoc(raw))
	return plain
}

func wrapSingleBlockInDoc(blockRaw json.RawMessage) []byte {
	out, _ := json.Marshal(map[string]any{
		"type":    "doc",
		"content": []json.RawMessage{blockRaw},
	})
	return out
}

func extractInlinesPlain(inlines []json.RawMessage) string {
	var sb strings.Builder
	for _, raw := range inlines {
		var node struct {
			Type  string         `json:"type"`
			Text  string         `json:"text"`
			Attrs map[string]any `json:"attrs"`
		}
		if err := json.Unmarshal(raw, &node); err != nil {
			continue
		}
		switch node.Type {
		case "text":
			sb.WriteString(node.Text)
		case "hardBreak":
			sb.WriteByte('\n')
		case "inlineMath":
			if s, _ := node.Attrs["latex"].(string); s != "" {
				sb.WriteString(s)
			}
		case "noteLink":
			if s, _ := node.Attrs["label"].(string); s != "" {
				sb.WriteString(s)
			} else if s, _ := node.Attrs["rawTarget"].(string); s != "" {
				sb.WriteString(s)
			}
		}
	}
	return sb.String()
}

// --- Block Location & Resolution ---

type docBlockLoc struct {
	Parent    *docBlockNode
	SlicePtr  *[]*docBlockNode
	Index     int
	Node      *docBlockNode
	Path      string
	Ancestors []*docBlockNode
}

func collectAllBlockLocs(tree *docBlockTree) []*docBlockLoc {
	var all []*docBlockLoc
	var walk func(parent *docBlockNode, slicePtr *[]*docBlockNode, prefix string, ancestors []*docBlockNode)
	walk = func(parent *docBlockNode, slicePtr *[]*docBlockNode, prefix string, ancestors []*docBlockNode) {
		if slicePtr == nil {
			return
		}
		list := *slicePtr
		for i, n := range list {
			if n == nil || isInternalTogglePart(n.Type) {
				continue
			}
			path := strconv.Itoa(i)
			if prefix != "" {
				path = prefix + "." + strconv.Itoa(i)
			}
			loc := &docBlockLoc{
				Parent:    parent,
				SlicePtr:  slicePtr,
				Index:     i,
				Node:      n,
				Path:      path,
				Ancestors: slices.Clone(ancestors),
			}
			all = append(all, loc)
			childSlice := logicalChildrenSlice(n)
			if childSlice != nil && len(*childSlice) > 0 {
				if (n.Type == "toggleHeading" || n.Type == "toggleBlock") &&
					len(*childSlice) == 1 && isEmptyPlaceholderParagraph((*childSlice)[0]) {
					continue
				}
				walk(n, childSlice, path, append(ancestors, n))
			}
		}
	}
	walk(nil, &tree.Blocks, "", nil)
	return all
}

func resolveBlockLoc(tree *docBlockTree, blockRef string) (*docBlockLoc, error) {
	trimmed := strings.TrimSpace(blockRef)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "block reference is required"}
	}
	all := collectAllBlockLocs(tree)
	if len(all) == 0 {
		return nil, fmt.Errorf("%w: block %q", ErrNotFound, blockRef)
	}

	// Support "-1" shorthand for the last top-level block
	if trimmed == "-1" && len(tree.Blocks) > 0 {
		targetPath := strconv.Itoa(len(tree.Blocks) - 1)
		for _, loc := range all {
			if loc.Path == targetPath {
				return loc, nil
			}
		}
	}

	// 1. Exact explicit attrs.id match OR exact effective ID ("b0", "b2_1") OR exact hierarchical path ("0", "2.1")
	for _, loc := range all {
		if blockExplicitID(loc.Node) == trimmed {
			return loc, nil
		}
	}
	for _, loc := range all {
		if loc.Path == trimmed || blockEffectiveID(loc.Node, loc.Path) == trimmed {
			return loc, nil
		}
	}

	// 2. Unique explicit ID prefix match (at least 4 chars)
	if len(trimmed) >= 4 {
		lower := strings.ToLower(trimmed)
		var matches []*docBlockLoc
		for _, loc := range all {
			if id := blockExplicitID(loc.Node); id != "" && strings.HasPrefix(strings.ToLower(id), lower) {
				matches = append(matches, loc)
			}
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf("%w: block prefix %q matched %d blocks", ErrAmbiguousID, blockRef, len(matches))
		}
	}

	return nil, fmt.Errorf("%w: block %q", ErrNotFound, blockRef)
}

func findBlockDTOByID(dtos []DocumentBlockDTO, id string) *DocumentBlockDTO {
	for i := range dtos {
		if dtos[i].ID == id {
			cp := dtos[i]
			return &cp
		}
		if found := findBlockDTOByID(dtos[i].Children, id); found != nil {
			return found
		}
	}
	return nil
}

// --- Service Methods ---

// ListNoteBlocks returns the structured tree of all top-level and nested blocks in a note.
func (s *Service) ListNoteBlocks(ctx context.Context, noteRef string) (*NoteBlocksResult, error) {
	note, err := s.getFullNoteByRefOrTitle(ctx, noteRef)
	if err != nil {
		return nil, err
	}
	tree, err := decodeDocBlockTree(note.ContentJSON)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	blocks := buildBlockDTOs(tree.Blocks, "")
	return &NoteBlocksResult{
		NoteID:     note.ID,
		Title:      note.Title,
		BlockCount: len(blocks),
		Blocks:     blocks,
	}, nil
}

// GetNoteBlock fetches a single block from a note by stable block ID, prefix, or hierarchical path (e.g. "0", "2.1").
func (s *Service) GetNoteBlock(ctx context.Context, noteRef, blockRef string) (*DocumentBlockDTO, error) {
	note, err := s.getFullNoteByRefOrTitle(ctx, noteRef)
	if err != nil {
		return nil, err
	}
	tree, err := decodeDocBlockTree(note.ContentJSON)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	loc, err := resolveBlockLoc(tree, blockRef)
	if err != nil {
		return nil, err
	}
	dto := buildSingleBlockDTO(loc.Node, loc.Path)
	return &dto, nil
}

// InsertNoteBlocks inserts one or more blocks (from Markdown or structured BlockSpecInput) into a note
// at position "start", "end" (append), "before", "after", or "inside" relative to target_block.
func (s *Service) InsertNoteBlocks(ctx context.Context, noteRef string, in InsertBlocksInput) (*NoteBlockMutationResult, error) {
	ws, existing, err := s.loadMetadataAndFullNoteOrTitle(ctx, noteRef)
	if err != nil {
		return nil, err
	}

	newNodes, _, err := s.buildNodesFromInsertInput(ctx, ws, in)
	if err != nil {
		return nil, err
	}
	if len(newNodes) == 0 {
		return nil, &BadRequestError{Message: "at least one block or non-empty markdown is required"}
	}

	tree, err := decodeDocBlockTree(existing.ContentJSON)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	ensureStableBlockIDs(tree)

	usedIDs := map[string]bool{}
	collectExistingBlockIDs(tree.Blocks, usedIDs)
	insertedIDs := make([]string, 0, len(newNodes))
	for _, nn := range newNodes {
		stampBlockSubtreeIDs(nn, usedIDs)
		insertedIDs = append(insertedIDs, blockExplicitID(nn))
	}

	pos := strings.ToLower(strings.TrimSpace(in.Position))
	targetRef := strings.TrimSpace(in.TargetBlock)
	if pos == "" {
		if targetRef != "" {
			pos = "after"
		} else {
			pos = "end"
		}
	}

	switch pos {
	case "start", "prepend":
		if isEffectivelyEmptyRoot(tree.Blocks) {
			tree.Blocks = slices.Clone(newNodes)
		} else {
			tree.Blocks = append(slices.Clone(newNodes), tree.Blocks...)
		}

	case "end", "append":
		if targetRef != "" {
			// If target_block is provided with "end"/"append", treat as appending inside target container if container, else after target.
			loc, err := resolveBlockLoc(tree, targetRef)
			if err != nil {
				return nil, err
			}
			if canInsertInsideBlock(loc.Node.Type) {
				if err := insertIntoContainer(loc.Node, newNodes, in.ColumnIndex); err != nil {
					return nil, err
				}
			} else {
				*loc.SlicePtr = slices.Insert(*loc.SlicePtr, loc.Index+1, newNodes...)
			}
		} else {
			if isEffectivelyEmptyRoot(tree.Blocks) {
				tree.Blocks = slices.Clone(newNodes)
			} else {
				tree.Blocks = append(tree.Blocks, newNodes...)
			}
		}

	case "before":
		if targetRef == "" {
			return nil, &BadRequestError{Message: "target_block is required when position is \"before\""}
		}
		loc, err := resolveBlockLoc(tree, targetRef)
		if err != nil {
			return nil, err
		}
		if loc.Node.Type == "column" {
			return nil, &BadRequestError{Message: "cannot insert a block as a sibling of a column; target the column with position=\"inside\" or target a block inside the column"}
		}
		prepared := adaptNodesForSliceParent(loc.Parent, newNodes, usedIDs)
		*loc.SlicePtr = slices.Insert(*loc.SlicePtr, loc.Index, prepared...)

	case "after":
		if targetRef == "" {
			return nil, &BadRequestError{Message: "target_block is required when position is \"after\""}
		}
		loc, err := resolveBlockLoc(tree, targetRef)
		if err != nil {
			return nil, err
		}
		if loc.Node.Type == "column" {
			return nil, &BadRequestError{Message: "cannot insert a block as a sibling of a column; target the column with position=\"inside\" or target a block inside the column"}
		}
		prepared := adaptNodesForSliceParent(loc.Parent, newNodes, usedIDs)
		*loc.SlicePtr = slices.Insert(*loc.SlicePtr, loc.Index+1, prepared...)

	case "inside", "in":
		if targetRef == "" {
			return nil, &BadRequestError{Message: "target_block is required when position is \"inside\""}
		}
		loc, err := resolveBlockLoc(tree, targetRef)
		if err != nil {
			return nil, err
		}
		if err := insertIntoContainer(loc.Node, newNodes, in.ColumnIndex); err != nil {
			return nil, err
		}

	default:
		return nil, &BadRequestError{Message: fmt.Sprintf("invalid position %q (expected start, end, before, after, or inside)", in.Position)}
	}

	ensureStableBlockIDs(tree)
	encoded, err := encodeDocBlockTree(tree)
	if err != nil {
		return nil, err
	}
	if err := s.commitNoteDocMutation(ctx, ws, *existing, encoded, ""); err != nil {
		return nil, err
	}

	dtos := buildBlockDTOs(tree.Blocks, "")
	insertedDTOs := make([]DocumentBlockDTO, 0, len(insertedIDs))
	for _, id := range insertedIDs {
		if found := findBlockDTOByID(dtos, id); found != nil {
			insertedDTOs = append(insertedDTOs, *found)
		}
	}
	var first *DocumentBlockDTO
	if len(insertedDTOs) > 0 {
		cp := insertedDTOs[0]
		first = &cp
	}
	return &NoteBlockMutationResult{
		NoteID:     existing.ID,
		Title:      existing.Title,
		Block:      first,
		Inserted:   insertedDTOs,
		BlockCount: len(dtos),
		Blocks:     dtos,
	}, nil
}

// UpdateNoteBlock updates a block's content or typed attributes in-place while preserving sibling and child blocks.
func (s *Service) UpdateNoteBlock(ctx context.Context, noteRef, blockRef string, in UpdateBlockInput) (*NoteBlockMutationResult, error) {
	ws, existing, err := s.loadMetadataAndFullNoteOrTitle(ctx, noteRef)
	if err != nil {
		return nil, err
	}
	tree, err := decodeDocBlockTree(existing.ContentJSON)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	loc, err := resolveBlockLoc(tree, blockRef)
	if err != nil {
		return nil, err
	}
	ensureStableBlockIDs(tree)
	targetID := blockExplicitID(loc.Node)

	if _, err := applyUpdateToBlockNode(loc, in); err != nil {
		return nil, err
	}
	ensureStableBlockIDs(tree)

	encoded, err := encodeDocBlockTree(tree)
	if err != nil {
		return nil, err
	}
	reanchorID := ""
	if in.Content != nil || in.Markdown != nil {
		reanchorID = targetID
	}
	if err := s.commitNoteDocMutation(ctx, ws, *existing, encoded, reanchorID); err != nil {
		return nil, err
	}

	dtos := buildBlockDTOs(tree.Blocks, "")
	mutated := findBlockDTOByID(dtos, targetID)
	return &NoteBlockMutationResult{
		NoteID:     existing.ID,
		Title:      existing.Title,
		Block:      mutated,
		BlockCount: len(dtos),
		Blocks:     dtos,
	}, nil
}

// ConvertNoteBlock converts a block into another Mote block kind while preserving its inline content and marks.
func (s *Service) ConvertNoteBlock(ctx context.Context, noteRef, blockRef string, targetType string, attrs map[string]any) (*NoteBlockMutationResult, error) {
	ws, existing, err := s.loadMetadataAndFullNoteOrTitle(ctx, noteRef)
	if err != nil {
		return nil, err
	}
	tree, err := decodeDocBlockTree(existing.ContentJSON)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	loc, err := resolveBlockLoc(tree, blockRef)
	if err != nil {
		return nil, err
	}
	ensureStableBlockIDs(tree)

	primaryID, err := convertDocBlockAt(loc, targetType, attrs)
	if err != nil {
		return nil, err
	}
	ensureStableBlockIDs(tree)

	encoded, err := encodeDocBlockTree(tree)
	if err != nil {
		return nil, err
	}
	if err := s.commitNoteDocMutation(ctx, ws, *existing, encoded, ""); err != nil {
		return nil, err
	}

	dtos := buildBlockDTOs(tree.Blocks, "")
	converted := findBlockDTOByID(dtos, primaryID)
	return &NoteBlockMutationResult{
		NoteID:     existing.ID,
		Title:      existing.Title,
		Block:      converted,
		BlockCount: len(dtos),
		Blocks:     dtos,
	}, nil
}

// MoveNoteBlock moves/reorders a block before, after, or inside targetBlockRef (including into/out of columns and toggles).
func (s *Service) MoveNoteBlock(ctx context.Context, noteRef, blockRef string, targetBlockRef string, position string) (*NoteBlockMutationResult, error) {
	ws, existing, err := s.loadMetadataAndFullNoteOrTitle(ctx, noteRef)
	if err != nil {
		return nil, err
	}
	tree, err := decodeDocBlockTree(existing.ContentJSON)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	ensureStableBlockIDs(tree)

	srcLoc, err := resolveBlockLoc(tree, blockRef)
	if err != nil {
		return nil, err
	}
	dstLoc, err := resolveBlockLoc(tree, targetBlockRef)
	if err != nil {
		return nil, err
	}
	if srcLoc.Node == dstLoc.Node {
		return nil, &BadRequestError{Message: "cannot move a block relative to itself"}
	}
	if srcLoc.Node.Type == "column" {
		return nil, &BadRequestError{Message: "cannot move a column structural node directly; move blocks inside the column"}
	}
	for _, anc := range dstLoc.Ancestors {
		if anc == srcLoc.Node {
			return nil, &BadRequestError{Message: "cannot move a container block inside one of its own descendants"}
		}
	}

	pos := strings.ToLower(strings.TrimSpace(position))
	if pos == "" {
		pos = "after"
	}
	if pos != "before" && pos != "after" && pos != "inside" && pos != "in" {
		return nil, &BadRequestError{Message: fmt.Sprintf("invalid move position %q (expected before, after, or inside)", position)}
	}
	if (pos == "before" || pos == "after") && dstLoc.Node.Type == "column" {
		return nil, &BadRequestError{Message: "cannot move a block as a sibling of a column; use position=\"inside\" to move into that column"}
	}
	if (pos == "inside" || pos == "in") && !canInsertInsideBlock(dstLoc.Node.Type) {
		return nil, &BadRequestError{Message: fmt.Sprintf("block type %q cannot contain nested blocks (position=\"inside\")", dstLoc.Node.Type)}
	}

	movingNode := srcLoc.Node
	movingID := blockExplicitID(movingNode)
	dstID := blockExplicitID(dstLoc.Node)

	// Remove movingNode from source slice and repair empty container invariants
	*srcLoc.SlicePtr = slices.Delete(*srcLoc.SlicePtr, srcLoc.Index, srcLoc.Index+1)
	repairContainerAfterRemoval(tree, srcLoc.Parent, srcLoc.SlicePtr)

	// Re-resolve destination in the updated tree
	newDstLoc, err := resolveBlockLoc(tree, dstID)
	if err != nil {
		return nil, err
	}

	usedIDs := map[string]bool{}
	collectExistingBlockIDs(tree.Blocks, usedIDs)

	// If moving a listItem/taskItem into a non-list container, unwrap its content blocks cleanly.
	unwrapIfNeeded := func(targetParent *docBlockNode, item *docBlockNode) []*docBlockNode {
		isTargetList := targetParent != nil && (targetParent.Type == "bulletList" || targetParent.Type == "orderedList" || targetParent.Type == "taskList")
		if (item.Type == "listItem" || item.Type == "taskItem") && !isTargetList {
			if len(item.Children) > 0 {
				item.Children[0].ensureID(movingID)
				return item.Children
			}
			p := newEmptyParagraphNode()
			p.ensureID(movingID)
			return []*docBlockNode{p}
		}
		return adaptNodesForSliceParent(targetParent, []*docBlockNode{item}, usedIDs)
	}

	switch pos {
	case "before":
		prepared := unwrapIfNeeded(newDstLoc.Parent, movingNode)
		*newDstLoc.SlicePtr = slices.Insert(*newDstLoc.SlicePtr, newDstLoc.Index, prepared...)
	case "after":
		prepared := unwrapIfNeeded(newDstLoc.Parent, movingNode)
		*newDstLoc.SlicePtr = slices.Insert(*newDstLoc.SlicePtr, newDstLoc.Index+1, prepared...)
	case "inside", "in":
		toInsert := []*docBlockNode{movingNode}
		if (movingNode.Type == "listItem" || movingNode.Type == "taskItem") &&
			newDstLoc.Node.Type != "bulletList" && newDstLoc.Node.Type != "orderedList" && newDstLoc.Node.Type != "taskList" {
			toInsert = unwrapIfNeeded(newDstLoc.Node, movingNode)
		}
		if err := insertIntoContainer(newDstLoc.Node, toInsert, nil); err != nil {
			return nil, err
		}
	}

	if len(tree.Blocks) == 0 {
		tree.Blocks = []*docBlockNode{newEmptyParagraphNode()}
	}
	ensureStableBlockIDs(tree)

	encoded, err := encodeDocBlockTree(tree)
	if err != nil {
		return nil, err
	}
	if err := s.commitNoteDocMutation(ctx, ws, *existing, encoded, ""); err != nil {
		return nil, err
	}

	dtos := buildBlockDTOs(tree.Blocks, "")
	movedDTO := findBlockDTOByID(dtos, movingID)
	return &NoteBlockMutationResult{
		NoteID:     existing.ID,
		Title:      existing.Title,
		Block:      movedDTO,
		BlockCount: len(dtos),
		Blocks:     dtos,
	}, nil
}

// DeleteNoteBlock deletes a single block cleanly, maintaining container invariants and ensuring at least 1 empty paragraph remains.
func (s *Service) DeleteNoteBlock(ctx context.Context, noteRef, blockRef string) (*DeleteNoteBlockResult, error) {
	ws, existing, err := s.loadMetadataAndFullNoteOrTitle(ctx, noteRef)
	if err != nil {
		return nil, err
	}
	tree, err := decodeDocBlockTree(existing.ContentJSON)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	ensureStableBlockIDs(tree)

	loc, err := resolveBlockLoc(tree, blockRef)
	if err != nil {
		return nil, err
	}
	deletedID := blockExplicitID(loc.Node)

	if loc.Node.Type == "column" && loc.Parent != nil && loc.Parent.Type == "columnList" {
		removeColumnFromList(tree, loc.Parent, loc.Index)
	} else {
		*loc.SlicePtr = slices.Delete(*loc.SlicePtr, loc.Index, loc.Index+1)
		repairContainerAfterRemoval(tree, loc.Parent, loc.SlicePtr)
	}

	if len(tree.Blocks) == 0 {
		tree.Blocks = []*docBlockNode{newEmptyParagraphNode()}
	}
	ensureStableBlockIDs(tree)

	encoded, err := encodeDocBlockTree(tree)
	if err != nil {
		return nil, err
	}
	if err := s.commitNoteDocMutation(ctx, ws, *existing, encoded, ""); err != nil {
		return nil, err
	}

	dtos := buildBlockDTOs(tree.Blocks, "")
	return &DeleteNoteBlockResult{
		Deleted:    true,
		DeletedID:  deletedID,
		NoteID:     existing.ID,
		Title:      existing.Title,
		BlockCount: len(dtos),
		Blocks:     dtos,
	}, nil
}

// --- Persistence Helper (Revisions + Links + Projections + SSE) ---

func (s *Service) commitNoteDocMutation(ctx context.Context, ws *workspaceSnapshot, existing model.Note, newDoc []byte, reanchorBlockID string) error {
	normDoc, err := tiptap.NormalizeDocJSON(newDoc)
	if err != nil {
		return &BadRequestError{Message: err.Error()}
	}
	nowMs := s.nowMs()
	resolvedDoc, noteLinks, _, err := ws.resolveAndBuildNoteLinks(existing.ID, existing.FolderID, existing.DatabaseID, normDoc, nowMs)
	if err != nil {
		return &BadRequestError{Message: err.Error()}
	}
	plainText, excerpt, coverHash, _ := tiptap.ExtractProjection(resolvedDoc)

	updated := existing
	updated.ContentJSON = json.RawMessage(resolvedDoc)
	updated.PlainText = plainText
	updated.Excerpt = excerpt
	updated.CoverBlobHash = coverHash
	updated.UpdatedAt = nowMs

	var commentRec commentReconcileResult
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if err := s.maybeSnapshotRevisionTx(ctx, tx, existing, updated, nowMs); err != nil {
			return err
		}
		if reanchorBlockID != "" {
			reanchored := reanchorInlineCommentsForMarkdownDoc(ctx, tx, updated.ID, existing.ContentJSON, updated.ContentJSON, reanchorBlockID)
			updated.ContentJSON = json.RawMessage(reanchored)
		}
		if err := tx.UpsertNote(ctx, updated); err != nil {
			return err
		}
		if err := tx.ReplaceNoteLinks(ctx, updated.ID, noteLinks); err != nil {
			return err
		}
		rec, recErr := reconcileDocumentCommentsTx(ctx, tx, updated.ID, existing.ContentJSON, updated.ContentJSON, nowMs)
		if recErr != nil {
			return recErr
		}
		commentRec = rec
		return nil
	})
	if err != nil {
		return err
	}
	if updated.DeletedAt == nil && effectiveNoteTitle(existing) != effectiveNoteTitle(updated) {
		_, _ = s.ResolvePendingLinksForNote(ctx, updated.ID)
	}
	s.publish("note", updated.ID, "upsert")
	if commentRec.changed() {
		s.publish("comment", updated.ID, commentRec.eventAction())
	}
	return nil
}

// --- Block Construction, Insertion, Update & Conversion Helpers ---

func (n *docBlockNode) ensureID(id string) {
	if n == nil || id == "" {
		return
	}
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	n.Attrs["id"] = id
}

func stampBlockSubtreeIDs(n *docBlockNode, used map[string]bool) {
	if n == nil {
		return
	}
	if !isInternalTogglePart(n.Type) {
		if n.Attrs == nil {
			n.Attrs = map[string]any{}
		}
		id, _ := n.Attrs["id"].(string)
		id = strings.TrimSpace(id)
		if id == "" || used[id] {
			n.Attrs["id"] = newStableBlockID(used)
		} else {
			used[id] = true
		}
	}
	for _, ch := range n.Children {
		stampBlockSubtreeIDs(ch, used)
	}
}

func newEmptyParagraphNode() *docBlockNode {
	return &docBlockNode{Type: "paragraph"}
}

func parseInlineRawSlice(md string) []json.RawMessage {
	nodes := tiptap.ParseInlineMarkdownNodes(md)
	if len(nodes) == 0 {
		return nil
	}
	out := make([]json.RawMessage, 0, len(nodes))
	for _, n := range nodes {
		if b, err := json.Marshal(n); err == nil {
			out = append(out, b)
		}
	}
	return out
}

func parseMarkdownToDocBlockNodes(md string) []*docBlockNode {
	rawDoc := tiptap.MarkdownToDocBytes(md)
	tree, err := decodeDocBlockTree(rawDoc)
	if err != nil || tree == nil {
		return nil
	}
	if len(tree.Blocks) == 1 && isEmptyPlaceholderParagraph(tree.Blocks[0]) && strings.TrimSpace(md) == "" {
		return nil
	}
	return tree.Blocks
}

func (s *Service) buildNodesFromInsertInput(ctx context.Context, ws *workspaceSnapshot, in InsertBlocksInput) ([]*docBlockNode, string, error) {
	var specs []BlockSpecInput
	if in.Block != nil {
		specs = append(specs, *in.Block)
	}
	specs = append(specs, in.Blocks...)

	var nodes []*docBlockNode
	var tagTexts []string

	if len(specs) > 0 {
		for _, sp := range specs {
			built, tt, err := s.buildDocBlocksFromSpec(ctx, ws, sp)
			if err != nil {
				return nil, "", err
			}
			nodes = append(nodes, built...)
			if tt != "" {
				tagTexts = append(tagTexts, tt)
			}
		}
	}
	if strings.TrimSpace(in.Markdown) != "" {
		parsed := parseMarkdownToDocBlockNodes(in.Markdown)
		nodes = append(nodes, parsed...)
		tagTexts = append(tagTexts, in.Markdown)
	}
	return nodes, strings.Join(tagTexts, "\n"), nil
}

func normalizeBlockKindAlias(raw string, explicitLevel int) (kind string, level int, cols int) {
	t := strings.TrimSpace(raw)
	lower := strings.ToLower(t)
	switch lower {
	case "", "paragraph", "p", "text":
		return "paragraph", 0, 0
	case "heading", "h":
		lv := explicitLevel
		if lv < 1 || lv > 4 {
			lv = 1
		}
		return "heading", lv, 0
	case "h1", "h2", "h3", "h4":
		return "heading", int(lower[1] - '0'), 0
	case "h5", "h6":
		return "heading", 4, 0
	case "toggleheading", "toggle-heading", "toggle_heading":
		lv := explicitLevel
		if lv < 1 || lv > 4 {
			lv = 2
		}
		return "toggleHeading", lv, 0
	case "toggleh1", "toggle-h1", "toggle_h1":
		return "toggleHeading", 1, 0
	case "toggleh2", "toggle-h2", "toggle_h2":
		return "toggleHeading", 2, 0
	case "toggleh3", "toggle-h3", "toggle_h3":
		return "toggleHeading", 3, 0
	case "toggleh4", "toggle-h4", "toggle_h4":
		return "toggleHeading", 4, 0
	case "toggleblock", "toggle", "toggle-block", "toggle_block":
		return "toggleBlock", 0, 0
	case "bulletlist", "bullet", "bullet-list", "bullet_list", "ul":
		return "bulletList", 0, 0
	case "orderedlist", "ordered", "numbered", "ordered-list", "ordered_list", "ol":
		return "orderedList", 0, 0
	case "tasklist", "task", "todo", "task-list", "task_list", "checklist":
		return "taskList", 0, 0
	case "blockquote", "quote":
		return "blockquote", 0, 0
	case "callout", "alert":
		return "callout", 0, 0
	case "codeblock", "code", "code-block", "code_block":
		return "codeBlock", 0, 0
	case "mermaid", "diagram":
		return "mermaid", 0, 0
	case "svg", "svgdiagram", "svg-diagram", "svg_diagram":
		return "svg", 0, 0
	case "blockmath", "math", "math-block", "math_block", "equation":
		return "blockMath", 0, 0
	case "htmlblock", "html", "html-block", "html_block":
		return "htmlBlock", 0, 0
	case "table":
		return "table", 0, 0
	case "horizontalrule", "divider", "hr", "horizontal-rule", "horizontal_rule":
		return "horizontalRule", 0, 0
	case "columnlist", "columns", "column-list", "column_list":
		return "columnList", 0, 0
	case "columns2", "cols2", "2columns":
		return "columnList", 0, 2
	case "columns3", "cols3", "3columns":
		return "columnList", 0, 3
	case "columns4", "cols4", "4columns":
		return "columnList", 0, 4
	case "motecollection", "collection", "database":
		return "moteCollection", 0, 0
	case "motewhiteboard", "whiteboard", "canvas", "board":
		return "moteWhiteboard", 0, 0
	case "moteimage", "image", "img":
		return "moteImage", 0, 0
	case "moteattachment", "attachment", "file":
		return "moteAttachment", 0, 0
	default:
		return t, explicitLevel, 0
	}
}

func (s *Service) buildDocBlocksFromSpec(ctx context.Context, ws *workspaceSnapshot, sp BlockSpecInput) ([]*docBlockNode, string, error) {
	kind, level, aliasCols := normalizeBlockKindAlias(sp.Type, sp.Level)
	bodyText := sp.Markdown
	if bodyText == "" {
		bodyText = sp.Content
	}
	if bodyText == "" {
		bodyText = sp.Text
	}

	buildNestedChildren := func() ([]*docBlockNode, error) {
		var kids []*docBlockNode
		for _, ch := range sp.Children {
			built, _, err := s.buildDocBlocksFromSpec(ctx, ws, ch)
			if err != nil {
				return nil, err
			}
			kids = append(kids, built...)
		}
		return kids, nil
	}

	switch kind {
	case "paragraph":
		n := &docBlockNode{
			Type:    "paragraph",
			Attrs:   cloneAnyMap(sp.Attrs),
			Inlines: parseInlineRawSlice(bodyText),
		}
		return []*docBlockNode{n}, bodyText, nil

	case "heading":
		attrs := cloneAnyMap(sp.Attrs)
		if attrs == nil {
			attrs = map[string]any{}
		}
		attrs["level"] = clampBlockInt(level, 1, 4)
		n := &docBlockNode{
			Type:    "heading",
			Attrs:   attrs,
			Inlines: parseInlineRawSlice(bodyText),
		}
		return []*docBlockNode{n}, bodyText, nil

	case "toggleHeading", "toggleBlock":
		open := true
		if sp.Open != nil {
			open = *sp.Open
		}
		attrs := cloneAnyMap(sp.Attrs)
		if attrs == nil {
			attrs = map[string]any{}
		}
		attrs["open"] = open
		if kind == "toggleHeading" {
			attrs["level"] = clampBlockInt(level, 1, 4)
		}
		sumText := sp.Title
		if sumText == "" {
			sumText = sp.Text
		}
		var bodyKids []*docBlockNode
		if sumText == "" && bodyText != "" {
			lines := strings.Split(strings.ReplaceAll(bodyText, "\r\n", "\n"), "\n")
			sumText = lines[0]
			if len(lines) > 1 && strings.TrimSpace(strings.Join(lines[1:], "\n")) != "" {
				bodyKids = parseMarkdownToDocBlockNodes(strings.Join(lines[1:], "\n"))
			}
		} else if sp.Markdown != "" && sp.Title != "" {
			bodyKids = parseMarkdownToDocBlockNodes(sp.Markdown)
		}
		extraKids, err := buildNestedChildren()
		if err != nil {
			return nil, "", err
		}
		bodyKids = append(bodyKids, extraKids...)
		if len(bodyKids) == 0 {
			bodyKids = []*docBlockNode{newEmptyParagraphNode()}
		}
		n := &docBlockNode{
			Type:  kind,
			Attrs: attrs,
			Children: []*docBlockNode{
				{Type: "toggleHeadingSummary", Inlines: parseInlineRawSlice(sumText)},
				{Type: "toggleHeadingContent", Children: bodyKids},
			},
		}
		return []*docBlockNode{n}, sumText + "\n" + bodyText, nil

	case "bulletList", "orderedList", "taskList":
		items := sp.Items
		if len(items) == 0 && bodyText != "" {
			// If Markdown already starts with list markers, parse via Markdown parser directly
			parsed := parseMarkdownToDocBlockNodes(bodyText)
			if len(parsed) == 1 && parsed[0].Type == kind {
				return parsed, bodyText, nil
			}
			for _, ln := range strings.Split(strings.ReplaceAll(bodyText, "\r\n", "\n"), "\n") {
				if strings.TrimSpace(ln) != "" {
					items = append(items, strings.TrimSpace(ln))
				}
			}
		}
		if len(items) == 0 {
			items = []string{""}
		}
		checked := false
		if sp.Checked != nil {
			checked = *sp.Checked
		}
		itemNodes := make([]*docBlockNode, len(items))
		for i, it := range items {
			itType := "listItem"
			var itAttrs map[string]any
			if kind == "taskList" {
				itType = "taskItem"
				itemChk := checked
				if strings.HasPrefix(it, "[x] ") || strings.HasPrefix(it, "[X] ") {
					itemChk = true
					it = strings.TrimSpace(it[4:])
				} else if strings.HasPrefix(it, "[ ] ") {
					itemChk = false
					it = strings.TrimSpace(it[4:])
				}
				itAttrs = map[string]any{"checked": itemChk}
			}
			itemNodes[i] = &docBlockNode{
				Type:  itType,
				Attrs: itAttrs,
				Children: []*docBlockNode{
					{Type: "paragraph", Inlines: parseInlineRawSlice(it)},
				},
			}
		}
		var listAttrs map[string]any
		if kind == "orderedList" {
			st := sp.Start
			if st < 1 {
				st = 1
			}
			listAttrs = map[string]any{"start": st}
		}
		return []*docBlockNode{{
			Type:     kind,
			Attrs:    listAttrs,
			Children: itemNodes,
		}}, strings.Join(items, "\n"), nil

	case "blockquote":
		kids, err := buildNestedChildren()
		if err != nil {
			return nil, "", err
		}
		if len(kids) == 0 && bodyText != "" {
			kids = parseMarkdownToDocBlockNodes(bodyText)
		}
		if len(kids) == 0 {
			kids = []*docBlockNode{newEmptyParagraphNode()}
		}
		return []*docBlockNode{{
			Type:     "blockquote",
			Attrs:    cloneAnyMap(sp.Attrs),
			Children: kids,
		}}, bodyText, nil

	case "callout":
		variant := normalizeCalloutVariantKey(sp.Variant)
		emoji := strings.TrimSpace(sp.Emoji)
		if emoji == "" {
			emoji = defaultCalloutEmojiForVariant(variant)
		}
		attrs := cloneAnyMap(sp.Attrs)
		if attrs == nil {
			attrs = map[string]any{}
		}
		attrs["variant"] = variant
		attrs["emoji"] = emoji
		if strings.TrimSpace(sp.Hue) != "" {
			attrs["hue"] = strings.TrimSpace(sp.Hue)
		}
		kids, err := buildNestedChildren()
		if err != nil {
			return nil, "", err
		}
		if len(kids) == 0 && bodyText != "" {
			kids = parseMarkdownToDocBlockNodes(bodyText)
		}
		if len(kids) == 0 {
			kids = []*docBlockNode{newEmptyParagraphNode()}
		}
		return []*docBlockNode{{
			Type:     "callout",
			Attrs:    attrs,
			Children: kids,
		}}, bodyText, nil

	case "codeBlock", "mermaid", "svg":
		lang := sp.Language
		if kind == "mermaid" {
			lang = "mermaid"
		} else if kind == "svg" {
			lang = "svg"
		}
		normLang := tiptap.NormalizeCodeLanguage(lang)
		code := sp.Code
		if kind == "svg" && sp.SVG != "" {
			code = sp.SVG
		}
		if code == "" {
			code = sp.SVG
		}
		if code == "" {
			code = bodyText
		}
		code = unwrapOptionalCodeFence(code, &normLang, sp.Language == "" && kind == "codeBlock")
		var inlines []json.RawMessage
		if code != "" {
			b, _ := json.Marshal(map[string]any{"type": "text", "text": code})
			inlines = []json.RawMessage{b}
		}
		return []*docBlockNode{{
			Type:    "codeBlock",
			Attrs:   map[string]any{"language": normLang},
			Inlines: inlines,
		}}, "", nil

	case "blockMath":
		latex := sp.Latex
		if latex == "" {
			latex = bodyText
		}
		latex = stripDisplayMathDelimiters(latex)
		return []*docBlockNode{{
			Type:  "blockMath",
			Attrs: map[string]any{"latex": latex},
		}}, "", nil

	case "htmlBlock":
		rawHTML := sp.HTML
		if rawHTML == "" {
			rawHTML = bodyText
		}
		rawHTML = tiptap.StripMoteHTMLDelimiters(rawHTML)
		return []*docBlockNode{{
			Type:  "htmlBlock",
			Attrs: map[string]any{"html": rawHTML},
		}}, "", nil

	case "horizontalRule":
		return []*docBlockNode{{Type: "horizontalRule"}}, "", nil

	case "table":
		if len(sp.Cells) > 0 {
			return []*docBlockNode{buildTableFromCells(sp.Cells)}, "", nil
		}
		if bodyText != "" && strings.Contains(bodyText, "|") {
			parsed := parseMarkdownToDocBlockNodes(bodyText)
			if len(parsed) > 0 && parsed[0].Type == "table" {
				return parsed, bodyText, nil
			}
		}
		rows := max(2, sp.Rows)
		cols := max(2, sp.Cols)
		emptyCells := make([][]string, rows)
		for r := 0; r < rows; r++ {
			emptyCells[r] = make([]string, cols)
		}
		return []*docBlockNode{buildTableFromCells(emptyCells)}, "", nil

	case "columnList":
		numCols := sp.Columns
		if numCols == 0 {
			numCols = aliasCols
		}
		if numCols == 0 {
			numCols = max(len(sp.Ratios), max(len(sp.ColumnBlocks), len(sp.ColumnMarkdown)))
		}
		if numCols == 0 {
			numCols = 2
		}
		if numCols < 2 || numCols > 4 {
			return nil, "", &BadRequestError{Message: fmt.Sprintf("columnList requires 2 to 4 columns, got %d", numCols)}
		}
		widths, err := computeNormalizedWidthsPct(numCols, sp.Ratios)
		if err != nil {
			return nil, "", err
		}
		cols := make([]*docBlockNode, numCols)
		for i := 0; i < numCols; i++ {
			var colKids []*docBlockNode
			if i < len(sp.ColumnBlocks) && len(sp.ColumnBlocks[i]) > 0 {
				for _, cb := range sp.ColumnBlocks[i] {
					built, _, err := s.buildDocBlocksFromSpec(ctx, ws, cb)
					if err != nil {
						return nil, "", err
					}
					colKids = append(colKids, built...)
				}
			} else if i < len(sp.ColumnMarkdown) && strings.TrimSpace(sp.ColumnMarkdown[i]) != "" {
				colKids = parseMarkdownToDocBlockNodes(sp.ColumnMarkdown[i])
			} else if i == 0 && strings.TrimSpace(bodyText) != "" {
				colKids = parseMarkdownToDocBlockNodes(bodyText)
			}
			if len(colKids) == 0 {
				colKids = []*docBlockNode{newEmptyParagraphNode()}
			}
			cols[i] = &docBlockNode{
				Type:     "column",
				Attrs:    map[string]any{"width": widths[i]},
				Children: colKids,
			}
		}
		return []*docBlockNode{{
			Type:     "columnList",
			Attrs:    map[string]any{"columns": numCols},
			Children: cols,
		}}, "", nil

	case "moteCollection":
		colRef := strings.TrimSpace(sp.CollectionID)
		if colRef == "" {
			colRef = strings.TrimSpace(sp.DatabaseID)
		}
		if colRef == "" && sp.Attrs != nil {
			colRef, _ = sp.Attrs["databaseId"].(string)
		}
		if colRef == "" {
			colRef = strings.TrimSpace(bodyText)
		}
		if colRef == "" {
			return nil, "", &BadRequestError{Message: "collection_id or database_id is required for moteCollection block"}
		}
		dbID := colRef
		title := strings.TrimSpace(sp.Title)
		if colDetail, err := s.GetCollection(ctx, colRef); err == nil && colDetail != nil {
			dbID = colDetail.ID
			if title == "" {
				title = colDetail.Name
			}
		}
		return []*docBlockNode{{
			Type: "moteCollection",
			Attrs: map[string]any{
				"databaseId": dbID,
				"title":      title,
			},
		}}, "", nil

	case "moteWhiteboard":
		wbRef := strings.TrimSpace(sp.WhiteboardID)
		if wbRef == "" && sp.Attrs != nil {
			wbRef, _ = sp.Attrs["whiteboardId"].(string)
		}
		if wbRef == "" {
			wbRef = strings.TrimSpace(bodyText)
		}
		if wbRef == "" {
			return nil, "", &BadRequestError{Message: "whiteboard_id is required for moteWhiteboard block"}
		}
		wbID := wbRef
		title := strings.TrimSpace(sp.Title)
		if wb, err := s.GetWhiteboard(ctx, wbRef); err == nil && wb != nil {
			wbID = wb.ID
			if title == "" {
				title = wb.Title
			}
		}
		height := sp.Height
		if height <= 0 {
			height = 280
		}
		return []*docBlockNode{{
			Type: "moteWhiteboard",
			Attrs: map[string]any{
				"whiteboardId": wbID,
				"title":        title,
				"height":       height,
			},
		}}, "", nil

	case "moteImage":
		attrs := cloneAnyMap(sp.Attrs)
		if attrs == nil {
			attrs = map[string]any{}
		}
		sha := ""
		for _, candidate := range []string{sp.SHA256, sp.Src, sp.URL} {
			if s := tiptap.ExtractBlobSHA256(candidate); s != "" {
				sha = s
				break
			}
		}
		if sha != "" {
			attrs["sha256"] = sha
		} else if rawExt := strings.TrimSpace(firstNonEmptyStr(sp.Src, sp.URL)); rawExt != "" {
			attrs["src"] = rawExt
		}
		tiptap.NormalizeMediaNodeAttrs("moteImage", attrs)
		caption := sp.Caption
		if caption == "" {
			if existingCap, ok := attrs["caption"].(string); ok && existingCap != "" {
				caption = existingCap
			} else {
				caption = bodyText
			}
		}
		attrs["caption"] = caption
		if strings.TrimSpace(sp.MimeType) != "" {
			attrs["mimeType"] = strings.TrimSpace(sp.MimeType)
		}
		if sp.Width != nil && *sp.Width > 0 {
			attrs["width"] = *sp.Width
		}
		if sp.Height > 0 {
			attrs["height"] = sp.Height
		}
		return []*docBlockNode{{Type: "moteImage", Attrs: attrs}}, "", nil

	case "moteAttachment":
		attrs := cloneAnyMap(sp.Attrs)
		if attrs == nil {
			attrs = map[string]any{}
		}
		sha := ""
		for _, candidate := range []string{sp.SHA256, sp.Src, sp.URL} {
			if s := tiptap.ExtractBlobSHA256(candidate); s != "" {
				sha = s
				break
			}
		}
		if sha != "" {
			attrs["sha256"] = sha
		} else if rawExt := strings.TrimSpace(firstNonEmptyStr(sp.Src, sp.URL)); rawExt != "" {
			attrs["src"] = rawExt
		}
		tiptap.NormalizeMediaNodeAttrs("moteAttachment", attrs)
		fn := sp.Filename
		if fn == "" {
			if existingFn, ok := attrs["filename"].(string); ok && existingFn != "" {
				fn = existingFn
			} else {
				fn = bodyText
			}
		}
		attrs["filename"] = fn
		if strings.TrimSpace(sp.MimeType) != "" {
			attrs["mimeType"] = strings.TrimSpace(sp.MimeType)
		}
		if sp.SizeBytes > 0 {
			attrs["sizeBytes"] = sp.SizeBytes
		}
		return []*docBlockNode{{Type: "moteAttachment", Attrs: attrs}}, "", nil

	default:
		return nil, "", &BadRequestError{Message: fmt.Sprintf("unsupported block type %q", sp.Type)}
	}
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func canInsertInsideBlock(blockType string) bool {
	switch blockType {
	case "toggleHeading", "toggleBlock", "callout", "blockquote", "column", "columnList",
		"bulletList", "orderedList", "taskList":
		return true
	default:
		return false
	}
}

func insertIntoContainer(container *docBlockNode, newNodes []*docBlockNode, colIdx *int) error {
	if container == nil {
		return &BadRequestError{Message: "target container is nil"}
	}
	used := map[string]bool{}
	collectExistingBlockIDs([]*docBlockNode{container}, used)

	switch container.Type {
	case "toggleHeading", "toggleBlock":
		_, body := container.toggleParts()
		if len(body.Children) == 1 && isEmptyPlaceholderParagraph(body.Children[0]) {
			body.Children = slices.Clone(newNodes)
		} else {
			body.Children = append(body.Children, newNodes...)
		}
		return nil

	case "callout", "blockquote", "column":
		if len(container.Children) == 1 && isEmptyPlaceholderParagraph(container.Children[0]) {
			container.Children = slices.Clone(newNodes)
		} else {
			container.Children = append(container.Children, newNodes...)
		}
		return nil

	case "columnList":
		if len(container.Children) == 0 {
			return &BadRequestError{Message: "columnList has no columns"}
		}
		idx := 0
		if colIdx != nil {
			if *colIdx < 0 || *colIdx >= len(container.Children) {
				return &BadRequestError{Message: fmt.Sprintf("column_index %d out of range (0..%d)", *colIdx, len(container.Children)-1)}
			}
			idx = *colIdx
		}
		return insertIntoContainer(container.Children[idx], newNodes, nil)

	case "bulletList", "orderedList", "taskList":
		adapted := adaptNodesForSliceParent(container, newNodes, used)
		container.Children = append(container.Children, adapted...)
		return nil

	default:
		return &BadRequestError{Message: fmt.Sprintf("block type %q cannot contain nested blocks", container.Type)}
	}
}

func adaptNodesForSliceParent(parent *docBlockNode, nodes []*docBlockNode, used map[string]bool) []*docBlockNode {
	if parent == nil {
		return nodes
	}
	if parent.Type != "bulletList" && parent.Type != "orderedList" && parent.Type != "taskList" {
		return nodes
	}
	itemType := "listItem"
	if parent.Type == "taskList" {
		itemType = "taskItem"
	}
	var out []*docBlockNode
	for _, n := range nodes {
		if n == nil {
			continue
		}
		if n.Type == "bulletList" || n.Type == "orderedList" || n.Type == "taskList" {
			for _, ch := range n.Children {
				if ch == nil {
					continue
				}
				ch.Type = itemType
				if itemType == "taskItem" {
					if ch.Attrs == nil {
						ch.Attrs = map[string]any{"checked": false}
					} else if _, has := ch.Attrs["checked"]; !has {
						ch.Attrs["checked"] = false
					}
				}
				stampBlockSubtreeIDs(ch, used)
				out = append(out, ch)
			}
			continue
		}
		if n.Type == "listItem" || n.Type == "taskItem" {
			n.Type = itemType
			if itemType == "taskItem" {
				if n.Attrs == nil {
					n.Attrs = map[string]any{"checked": false}
				} else if _, has := n.Attrs["checked"]; !has {
					n.Attrs["checked"] = false
				}
			}
			out = append(out, n)
			continue
		}
		wrap := &docBlockNode{
			Type:     itemType,
			Attrs:    map[string]any{"id": newStableBlockID(used)},
			Children: []*docBlockNode{n},
		}
		if itemType == "taskItem" {
			wrap.Attrs["checked"] = false
		}
		out = append(out, wrap)
	}
	return out
}

func applyUpdateToBlockNode(loc *docBlockLoc, in UpdateBlockInput) (string, error) {
	n := loc.Node
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	for k, v := range in.Attrs {
		if k == "id" {
			continue
		}
		n.Attrs[k] = v
	}

	var textInput *string
	if in.Markdown != nil {
		textInput = in.Markdown
	} else if in.Content != nil {
		textInput = in.Content
	}

	tagText := ""
	if textInput != nil {
		tagText = *textInput
	}

	if len(in.Ratios) > 0 {
		cl := n
		if n.Type == "column" && loc.Parent != nil && loc.Parent.Type == "columnList" {
			cl = loc.Parent
		}
		if cl.Type != "columnList" {
			return "", &BadRequestError{Message: fmt.Sprintf("ratios are only valid on columnList blocks (got %q)", n.Type)}
		}
		widths, err := computeNormalizedWidthsPct(len(cl.Children), in.Ratios)
		if err != nil {
			return "", err
		}
		for i, col := range cl.Children {
			if col.Attrs == nil {
				col.Attrs = map[string]any{}
			}
			col.Attrs["width"] = widths[i]
		}
	}

	switch n.Type {
	case "paragraph":
		if textInput != nil {
			n.Inlines = parseInlineRawSlice(*textInput)
		}

	case "heading":
		if in.Level != nil {
			n.Attrs["level"] = clampBlockInt(*in.Level, 1, 4)
		}
		if textInput != nil {
			n.Inlines = parseInlineRawSlice(*textInput)
		}

	case "toggleHeading", "toggleBlock":
		if in.Level != nil && n.Type == "toggleHeading" {
			n.Attrs["level"] = clampBlockInt(*in.Level, 1, 4)
		}
		if in.Open != nil {
			n.Attrs["open"] = *in.Open
		}
		if in.Title != nil {
			sum, _ := n.toggleParts()
			sum.Inlines = parseInlineRawSlice(*in.Title)
		} else if textInput != nil {
			sum, _ := n.toggleParts()
			sum.Inlines = parseInlineRawSlice(*textInput)
		}

	case "codeBlock":
		lang, _ := n.Attrs["language"].(string)
		if lang == "" {
			lang = "plaintext"
		}
		if in.Language != nil {
			lang = tiptap.NormalizeCodeLanguage(*in.Language)
			n.Attrs["language"] = lang
		} else if in.SVG != nil && (lang == "" || lang == "plaintext") {
			lang = "svg"
			n.Attrs["language"] = lang
		}
		codeSrc := in.SVG
		if codeSrc == nil {
			codeSrc = in.Code
		}
		if codeSrc == nil {
			codeSrc = textInput
		}
		if codeSrc != nil {
			code := unwrapOptionalCodeFence(*codeSrc, &lang, in.Language == nil && in.SVG == nil)
			n.Attrs["language"] = lang
			if code == "" {
				n.Inlines = nil
			} else {
				b, _ := json.Marshal(map[string]any{"type": "text", "text": code})
				n.Inlines = []json.RawMessage{b}
			}
		}

	case "blockMath":
		src := in.Latex
		if src == nil {
			src = textInput
		}
		if src != nil {
			n.Attrs["latex"] = stripDisplayMathDelimiters(*src)
		}

	case "htmlBlock":
		src := in.HTML
		if src == nil {
			src = textInput
		}
		if src != nil {
			if n.Attrs == nil {
				n.Attrs = map[string]any{}
			}
			n.Attrs["html"] = tiptap.StripMoteHTMLDelimiters(*src)
		}

	case "callout":
		oldVariant, _ := n.Attrs["variant"].(string)
		if in.Variant != nil {
			newVar := normalizeCalloutVariantKey(*in.Variant)
			n.Attrs["variant"] = newVar
			if in.Emoji == nil {
				curEmoji, _ := n.Attrs["emoji"].(string)
				if curEmoji == "" || curEmoji == defaultCalloutEmojiForVariant(oldVariant) {
					n.Attrs["emoji"] = defaultCalloutEmojiForVariant(newVar)
				}
			}
		}
		if in.Emoji != nil {
			n.Attrs["emoji"] = strings.TrimSpace(*in.Emoji)
		}
		if in.Hue != nil {
			if strings.TrimSpace(*in.Hue) == "" {
				delete(n.Attrs, "hue")
			} else {
				n.Attrs["hue"] = strings.TrimSpace(*in.Hue)
			}
		}
		if textInput != nil {
			if len(n.Children) == 1 && n.Children[0].Type == "paragraph" && !strings.Contains(*textInput, "\n") {
				n.Children[0].Inlines = parseInlineRawSlice(*textInput)
			} else {
				kids := parseMarkdownToDocBlockNodes(*textInput)
				if len(kids) == 0 {
					kids = []*docBlockNode{newEmptyParagraphNode()}
				}
				n.Children = kids
			}
		}

	case "blockquote":
		if textInput != nil {
			if len(n.Children) == 1 && n.Children[0].Type == "paragraph" && !strings.Contains(*textInput, "\n") {
				n.Children[0].Inlines = parseInlineRawSlice(*textInput)
			} else {
				kids := parseMarkdownToDocBlockNodes(*textInput)
				if len(kids) == 0 {
					kids = []*docBlockNode{newEmptyParagraphNode()}
				}
				n.Children = kids
			}
		}

	case "taskItem", "listItem":
		if in.Checked != nil && n.Type == "taskItem" {
			n.Attrs["checked"] = *in.Checked
		}
		if textInput != nil {
			if len(n.Children) > 0 && n.Children[0].Type == "paragraph" {
				n.Children[0].Inlines = parseInlineRawSlice(*textInput)
			} else {
				p := &docBlockNode{Type: "paragraph", Inlines: parseInlineRawSlice(*textInput)}
				n.Children = append([]*docBlockNode{p}, n.Children...)
			}
		}

	case "taskList", "bulletList", "orderedList":
		if in.Checked != nil && n.Type == "taskList" {
			for _, item := range n.Children {
				if item != nil {
					if item.Attrs == nil {
						item.Attrs = map[string]any{}
					}
					item.Attrs["checked"] = *in.Checked
				}
			}
		}
		if textInput != nil {
			parsed := parseMarkdownToDocBlockNodes(*textInput)
			if len(parsed) == 1 && parsed[0].Type == n.Type {
				n.Children = parsed[0].Children
			} else if len(n.Children) > 0 && len(n.Children[0].Children) > 0 && !strings.Contains(*textInput, "\n") {
				n.Children[0].Children[0].Inlines = parseInlineRawSlice(*textInput)
			} else {
				var items []*docBlockNode
				for _, ln := range strings.Split(strings.ReplaceAll(*textInput, "\r\n", "\n"), "\n") {
					if strings.TrimSpace(ln) == "" {
						continue
					}
					itType := "listItem"
					var itAttrs map[string]any
					if n.Type == "taskList" {
						itType = "taskItem"
						chk := false
						if in.Checked != nil {
							chk = *in.Checked
						}
						itAttrs = map[string]any{"checked": chk}
					}
					items = append(items, &docBlockNode{
						Type:     itType,
						Attrs:    itAttrs,
						Children: []*docBlockNode{{Type: "paragraph", Inlines: parseInlineRawSlice(strings.TrimSpace(ln))}},
					})
				}
				if len(items) > 0 {
					n.Children = items
				}
			}
		}

	case "table":
		if len(in.Cells) > 0 {
			built := buildTableFromCells(in.Cells)
			n.Children = built.Children
		} else if textInput != nil {
			parsed := parseMarkdownToDocBlockNodes(*textInput)
			if len(parsed) > 0 && parsed[0].Type == "table" {
				n.Children = parsed[0].Children
			}
		}

	case "tableCell", "tableHeader":
		if textInput != nil {
			if len(n.Children) > 0 && n.Children[0].Type == "paragraph" {
				n.Children[0].Inlines = parseInlineRawSlice(*textInput)
			} else {
				n.Children = []*docBlockNode{{Type: "paragraph", Inlines: parseInlineRawSlice(*textInput)}}
			}
		}

	case "moteWhiteboard":
		if in.Title != nil {
			n.Attrs["title"] = strings.TrimSpace(*in.Title)
		} else if textInput != nil {
			n.Attrs["title"] = strings.TrimSpace(*textInput)
		}
		if in.Height != nil && *in.Height > 0 {
			n.Attrs["height"] = *in.Height
		}

	case "moteCollection":
		if in.Title != nil {
			n.Attrs["title"] = strings.TrimSpace(*in.Title)
		} else if textInput != nil {
			n.Attrs["title"] = strings.TrimSpace(*textInput)
		}

	case "moteImage":
		if in.SHA256 != nil {
			n.Attrs["sha256"] = strings.TrimSpace(*in.SHA256)
		} else if in.Src != nil {
			if s := tiptap.ExtractBlobSHA256(*in.Src); s != "" {
				n.Attrs["sha256"] = s
				delete(n.Attrs, "src")
			} else {
				n.Attrs["src"] = strings.TrimSpace(*in.Src)
			}
		} else if in.URL != nil {
			if s := tiptap.ExtractBlobSHA256(*in.URL); s != "" {
				n.Attrs["sha256"] = s
				delete(n.Attrs, "url")
			} else {
				n.Attrs["src"] = strings.TrimSpace(*in.URL)
			}
		} else if in.Attrs != nil {
			if _, hasExplicitSha := in.Attrs["sha256"]; !hasExplicitSha {
				for _, k := range []string{"src", "url"} {
					if raw, ok := in.Attrs[k].(string); ok {
						if s := tiptap.ExtractBlobSHA256(raw); s != "" {
							n.Attrs["sha256"] = s
							delete(n.Attrs, k)
							break
						}
					}
				}
			}
		}
		tiptap.NormalizeMediaNodeAttrs("moteImage", n.Attrs)
		if in.Caption != nil {
			n.Attrs["caption"] = strings.TrimSpace(*in.Caption)
		} else if textInput != nil {
			n.Attrs["caption"] = strings.TrimSpace(*textInput)
		}
		if in.MimeType != nil {
			n.Attrs["mimeType"] = strings.TrimSpace(*in.MimeType)
		}
		if in.Width != nil && *in.Width > 0 {
			n.Attrs["width"] = *in.Width
		}
		if in.Height != nil && *in.Height > 0 {
			n.Attrs["height"] = *in.Height
		}

	case "moteAttachment":
		if in.SHA256 != nil {
			n.Attrs["sha256"] = strings.TrimSpace(*in.SHA256)
		} else if in.Src != nil {
			if s := tiptap.ExtractBlobSHA256(*in.Src); s != "" {
				n.Attrs["sha256"] = s
				delete(n.Attrs, "src")
			} else {
				n.Attrs["src"] = strings.TrimSpace(*in.Src)
			}
		} else if in.URL != nil {
			if s := tiptap.ExtractBlobSHA256(*in.URL); s != "" {
				n.Attrs["sha256"] = s
				delete(n.Attrs, "url")
			} else {
				n.Attrs["src"] = strings.TrimSpace(*in.URL)
			}
		} else if in.Attrs != nil {
			if _, hasExplicitSha := in.Attrs["sha256"]; !hasExplicitSha {
				for _, k := range []string{"src", "url"} {
					if raw, ok := in.Attrs[k].(string); ok {
						if s := tiptap.ExtractBlobSHA256(raw); s != "" {
							n.Attrs["sha256"] = s
							delete(n.Attrs, k)
							break
						}
					}
				}
			}
		}
		tiptap.NormalizeMediaNodeAttrs("moteAttachment", n.Attrs)
		if in.Filename != nil {
			n.Attrs["filename"] = strings.TrimSpace(*in.Filename)
		} else if textInput != nil {
			n.Attrs["filename"] = strings.TrimSpace(*textInput)
		}
		if in.MimeType != nil {
			n.Attrs["mimeType"] = strings.TrimSpace(*in.MimeType)
		}
		if in.SizeBytes != nil && *in.SizeBytes > 0 {
			n.Attrs["sizeBytes"] = *in.SizeBytes
		}
	}

	return tagText, nil
}

// extractRichInlineLines preserves 100% of raw inline nodes (including unknown marks such as "comment")
// across block conversions.
func extractRichInlineLines(n *docBlockNode) [][]json.RawMessage {
	if n == nil {
		return nil
	}
	switch n.Type {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary":
		return [][]json.RawMessage{cloneRawSlice(n.Inlines)}
	case "codeBlock":
		src := extractInlinesPlain(n.Inlines)
		if src == "" {
			return [][]json.RawMessage{nil}
		}
		parts := strings.Split(src, "\n")
		out := make([][]json.RawMessage, len(parts))
		for i, ln := range parts {
			if ln != "" {
				b, _ := json.Marshal(map[string]any{"type": "text", "text": ln})
				out[i] = []json.RawMessage{b}
			}
		}
		return out
	case "toggleHeading", "toggleBlock":
		var out [][]json.RawMessage
		sum, body := n.toggleParts()
		out = append(out, cloneRawSlice(sum.Inlines))
		for _, ch := range body.Children {
			if !isEmptyPlaceholderParagraph(ch) {
				out = append(out, extractRichInlineLines(ch)...)
			}
		}
		return out
	case "bulletList", "orderedList", "taskList", "listItem", "taskItem", "blockquote", "callout", "columnList", "column":
		var out [][]json.RawMessage
		for _, ch := range n.Children {
			out = append(out, extractRichInlineLines(ch)...)
		}
		if len(out) == 0 {
			return [][]json.RawMessage{nil}
		}
		return out
	default:
		if txt := extractDocBlockText(n); txt != "" {
			b, _ := json.Marshal(map[string]any{"type": "text", "text": txt})
			return [][]json.RawMessage{{b}}
		}
		return [][]json.RawMessage{nil}
	}
}

func extractContainerChildBlocks(n *docBlockNode) []*docBlockNode {
	if n == nil {
		return []*docBlockNode{newEmptyParagraphNode()}
	}
	switch n.Type {
	case "blockquote", "callout":
		if len(n.Children) > 0 {
			return cloneNodeSlice(n.Children)
		}
	case "toggleHeading", "toggleBlock":
		var out []*docBlockNode
		sum, body := n.toggleParts()
		if len(sum.Inlines) > 0 {
			out = append(out, &docBlockNode{Type: "paragraph", Inlines: cloneRawSlice(sum.Inlines)})
		}
		for _, ch := range body.Children {
			if !isEmptyPlaceholderParagraph(ch) {
				out = append(out, cloneDocBlockNode(ch))
			}
		}
		if len(out) > 0 {
			return out
		}
	case "columnList":
		var out []*docBlockNode
		for _, col := range n.Children {
			for _, ch := range col.Children {
				if !isEmptyPlaceholderParagraph(ch) {
					out = append(out, cloneDocBlockNode(ch))
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	lines := extractRichInlineLines(n)
	out := make([]*docBlockNode, 0, max(1, len(lines)))
	for _, ln := range lines {
		out = append(out, &docBlockNode{Type: "paragraph", Inlines: ln})
	}
	if len(out) == 0 {
		out = []*docBlockNode{newEmptyParagraphNode()}
	}
	return out
}

func convertDocBlockAt(loc *docBlockLoc, targetType string, extraAttrs map[string]any) (string, error) {
	explicitLvl := 0
	if extraAttrs != nil {
		if lv, ok := extractIntFromMap(extraAttrs, "level"); ok {
			explicitLvl = lv
		}
	}
	kind, level, aliasCols := normalizeBlockKindAlias(targetType, explicitLvl)
	src := loc.Node
	origID := blockExplicitID(src)

	lines := extractRichInlineLines(src)
	var firstInlines []json.RawMessage
	if len(lines) > 0 {
		firstInlines = lines[0]
	}
	var plainParts []string
	for _, ln := range lines {
		plainParts = append(plainParts, extractInlinesPlain(ln))
	}
	plainAll := strings.Join(plainParts, "\n")

	var reps []*docBlockNode

	switch kind {
	case "paragraph":
		if src.Type == "columnList" {
			reps = extractContainerChildBlocks(src)
			reps[0].ensureID(origID)
		} else if src.Type == "toggleHeading" || src.Type == "toggleBlock" {
			sum, body := src.toggleParts()
			head := &docBlockNode{
				Type:    "paragraph",
				Attrs:   map[string]any{"id": origID},
				Inlines: cloneRawSlice(sum.Inlines),
			}
			reps = []*docBlockNode{head}
			for _, ch := range body.Children {
				if !isEmptyPlaceholderParagraph(ch) {
					reps = append(reps, cloneDocBlockNode(ch))
				}
			}
		} else if len(lines) <= 1 {
			reps = []*docBlockNode{{
				Type:    "paragraph",
				Attrs:   map[string]any{"id": origID},
				Inlines: firstInlines,
			}}
		} else {
			for i, ln := range lines {
				p := &docBlockNode{Type: "paragraph", Inlines: ln}
				if i == 0 {
					p.ensureID(origID)
				}
				reps = append(reps, p)
			}
		}

	case "heading":
		lvl := clampBlockInt(level, 1, 4)
		if src.Type == "toggleHeading" || src.Type == "toggleBlock" {
			sum, body := src.toggleParts()
			head := &docBlockNode{
				Type:    "heading",
				Attrs:   map[string]any{"id": origID, "level": lvl},
				Inlines: cloneRawSlice(sum.Inlines),
			}
			reps = []*docBlockNode{head}
			for _, ch := range body.Children {
				if !isEmptyPlaceholderParagraph(ch) {
					reps = append(reps, cloneDocBlockNode(ch))
				}
			}
		} else {
			h := &docBlockNode{
				Type:    "heading",
				Attrs:   map[string]any{"id": origID, "level": lvl},
				Inlines: firstInlines,
			}
			reps = append(reps, h)
			for _, ln := range lines[1:] {
				reps = append(reps, &docBlockNode{Type: "paragraph", Inlines: ln})
			}
		}

	case "toggleHeading", "toggleBlock":
		open := true
		if b, ok := src.Attrs["open"].(bool); ok {
			open = b
		}
		if extraAttrs != nil {
			if b, ok := extraAttrs["open"].(bool); ok {
				open = b
			}
		}
		attrs := map[string]any{"id": origID, "open": open}
		if kind == "toggleHeading" {
			attrs["level"] = clampBlockInt(level, 1, 4)
		}
		var sumInlines []json.RawMessage
		var bodyKids []*docBlockNode
		if src.Type == "toggleHeading" || src.Type == "toggleBlock" {
			sum, body := src.toggleParts()
			sumInlines = cloneRawSlice(sum.Inlines)
			bodyKids = cloneNodeSlice(body.Children)
		} else {
			sumInlines = firstInlines
			for _, ln := range lines[1:] {
				bodyKids = append(bodyKids, &docBlockNode{Type: "paragraph", Inlines: ln})
			}
			if len(bodyKids) == 0 {
				bodyKids = []*docBlockNode{newEmptyParagraphNode()}
			}
		}
		reps = []*docBlockNode{{
			Type:  kind,
			Attrs: attrs,
			Children: []*docBlockNode{
				{Type: "toggleHeadingSummary", Inlines: sumInlines},
				{Type: "toggleHeadingContent", Children: bodyKids},
			},
		}}

	case "bulletList", "orderedList", "taskList":
		itemType := "listItem"
		if kind == "taskList" {
			itemType = "taskItem"
		}
		var items []*docBlockNode
		if src.Type == "bulletList" || src.Type == "orderedList" || src.Type == "taskList" {
			for _, ch := range src.Children {
				if ch == nil {
					continue
				}
				cp := cloneDocBlockNode(ch)
				cp.Type = itemType
				if itemType == "taskItem" {
					chk, _ := ch.Attrs["checked"].(bool)
					cp.Attrs = map[string]any{"checked": chk}
				} else {
					cp.Attrs = nil
				}
				items = append(items, cp)
			}
		} else {
			for _, ln := range lines {
				it := &docBlockNode{
					Type:     itemType,
					Children: []*docBlockNode{{Type: "paragraph", Inlines: ln}},
				}
				if itemType == "taskItem" {
					it.Attrs = map[string]any{"checked": false}
				}
				items = append(items, it)
			}
		}
		if len(items) == 0 {
			it := &docBlockNode{
				Type:     itemType,
				Children: []*docBlockNode{newEmptyParagraphNode()},
			}
			if itemType == "taskItem" {
				it.Attrs = map[string]any{"checked": false}
			}
			items = []*docBlockNode{it}
		}
		attrs := map[string]any{"id": origID}
		if kind == "orderedList" {
			attrs["start"] = 1
		}
		reps = []*docBlockNode{{
			Type:     kind,
			Attrs:    attrs,
			Children: items,
		}}

	case "blockquote":
		kids := extractContainerChildBlocks(src)
		for _, k := range kids {
			if k.Attrs != nil {
				delete(k.Attrs, "id")
			}
		}
		reps = []*docBlockNode{{
			Type:     "blockquote",
			Attrs:    map[string]any{"id": origID},
			Children: kids,
		}}

	case "callout":
		kids := extractContainerChildBlocks(src)
		for _, k := range kids {
			if k.Attrs != nil {
				delete(k.Attrs, "id")
			}
		}
		variant := "info"
		if v, _ := src.Attrs["variant"].(string); v != "" {
			variant = normalizeCalloutVariantKey(v)
		}
		if extraAttrs != nil {
			if v, _ := extraAttrs["variant"].(string); v != "" {
				variant = normalizeCalloutVariantKey(v)
			}
		}
		emoji := defaultCalloutEmojiForVariant(variant)
		if em, _ := src.Attrs["emoji"].(string); em != "" && extraAttrs == nil {
			emoji = em
		}
		if extraAttrs != nil {
			if em, _ := extraAttrs["emoji"].(string); em != "" {
				emoji = em
			}
		}
		attrs := map[string]any{"id": origID, "variant": variant, "emoji": emoji}
		if extraAttrs != nil {
			if hue, _ := extraAttrs["hue"].(string); hue != "" {
				attrs["hue"] = hue
			}
		}
		reps = []*docBlockNode{{
			Type:     "callout",
			Attrs:    attrs,
			Children: kids,
		}}

	case "codeBlock", "mermaid", "svg":
		lang := "plaintext"
		if kind == "mermaid" {
			lang = "mermaid"
		} else if kind == "svg" {
			lang = "svg"
		} else if extraAttrs != nil {
			if l, _ := extraAttrs["language"].(string); l != "" {
				lang = tiptap.NormalizeCodeLanguage(l)
			}
		}
		var inlines []json.RawMessage
		if plainAll != "" {
			b, _ := json.Marshal(map[string]any{"type": "text", "text": plainAll})
			inlines = []json.RawMessage{b}
		}
		reps = []*docBlockNode{{
			Type:    "codeBlock",
			Attrs:   map[string]any{"id": origID, "language": lang},
			Inlines: inlines,
		}}

	case "blockMath":
		reps = []*docBlockNode{{
			Type:  "blockMath",
			Attrs: map[string]any{"id": origID, "latex": strings.TrimSpace(plainAll)},
		}}

	case "htmlBlock":
		rawHTML := plainAll
		if src.Type == "htmlBlock" {
			if existing, _ := src.Attrs["html"].(string); existing != "" {
				rawHTML = existing
			}
		}
		reps = []*docBlockNode{{
			Type:  "htmlBlock",
			Attrs: map[string]any{"id": origID, "html": tiptap.StripMoteHTMLDelimiters(rawHTML)},
		}}

	case "horizontalRule":
		reps = []*docBlockNode{{
			Type:  "horizontalRule",
			Attrs: map[string]any{"id": origID},
		}}

	case "columnList":
		numCols := aliasCols
		if numCols == 0 && extraAttrs != nil {
			if c, ok := extractIntFromMap(extraAttrs, "columns"); ok {
				numCols = c
			}
		}
		if numCols == 0 {
			numCols = 2
		}
		numCols = clampBlockInt(numCols, 2, 4)
		var ratios []float64
		if extraAttrs != nil {
			ratios = extractFloatSliceFromMap(extraAttrs, "ratios")
		}
		widths, err := computeNormalizedWidthsPct(numCols, ratios)
		if err != nil {
			return "", err
		}
		kids := extractContainerChildBlocks(src)
		for _, k := range kids {
			if k.Attrs != nil {
				delete(k.Attrs, "id")
			}
		}
		cols := make([]*docBlockNode, numCols)
		for i := 0; i < numCols; i++ {
			colChildren := []*docBlockNode{newEmptyParagraphNode()}
			if i == 0 && len(kids) > 0 {
				colChildren = kids
			}
			cols[i] = &docBlockNode{
				Type:     "column",
				Attrs:    map[string]any{"width": widths[i]},
				Children: colChildren,
			}
		}
		reps = []*docBlockNode{{
			Type:     "columnList",
			Attrs:    map[string]any{"id": origID, "columns": numCols},
			Children: cols,
		}}

	default:
		return "", &BadRequestError{Message: fmt.Sprintf("unsupported convert target type %q", targetType)}
	}

	*loc.SlicePtr = slices.Replace(*loc.SlicePtr, loc.Index, loc.Index+1, reps...)
	return origID, nil
}

// --- Container Repair & Utility Helpers ---

func repairContainerAfterRemoval(tree *docBlockTree, parent *docBlockNode, slicePtr *[]*docBlockNode) {
	if slicePtr == nil || len(*slicePtr) > 0 {
		return
	}
	if parent == nil {
		return
	}
	switch parent.Type {
	case "toggleHeading", "toggleBlock", "callout", "blockquote", "column",
		"listItem", "taskItem", "tableCell", "tableHeader":
		*slicePtr = []*docBlockNode{newEmptyParagraphNode()}
	case "bulletList", "orderedList", "taskList":
		// Remove empty list from its own parent
		if pLoc, err := resolveBlockLoc(tree, blockExplicitID(parent)); err == nil {
			*pLoc.SlicePtr = slices.Delete(*pLoc.SlicePtr, pLoc.Index, pLoc.Index+1)
			repairContainerAfterRemoval(tree, pLoc.Parent, pLoc.SlicePtr)
		}
	}
}

func removeColumnFromList(tree *docBlockTree, cl *docBlockNode, colIdx int) {
	if cl == nil || colIdx < 0 || colIdx >= len(cl.Children) {
		return
	}
	clLoc, err := resolveBlockLoc(tree, blockExplicitID(cl))
	if err != nil {
		return
	}
	if len(cl.Children) <= 2 {
		// Flatten remaining columns into parent slice so >= 2 columns invariant holds
		var flattened []*docBlockNode
		for idx, col := range cl.Children {
			if idx == colIdx {
				continue
			}
			for _, ch := range col.Children {
				if !isEmptyPlaceholderParagraph(ch) {
					flattened = append(flattened, ch)
				}
			}
		}
		if len(flattened) == 0 {
			flattened = []*docBlockNode{newEmptyParagraphNode()}
		}
		*clLoc.SlicePtr = slices.Replace(*clLoc.SlicePtr, clLoc.Index, clLoc.Index+1, flattened...)
		return
	}
	cl.Children = slices.Delete(cl.Children, colIdx, colIdx+1)
	widths, _ := computeNormalizedWidthsPct(len(cl.Children), nil)
	for i, col := range cl.Children {
		if col.Attrs == nil {
			col.Attrs = map[string]any{}
		}
		col.Attrs["width"] = widths[i]
	}
	cl.Attrs["columns"] = len(cl.Children)
}

func buildTableFromCells(cells [][]string) *docBlockNode {
	if len(cells) == 0 {
		cells = [][]string{{"", ""}, {"", ""}}
	}
	maxCols := 1
	for _, r := range cells {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}
	rows := make([]*docBlockNode, len(cells))
	for rIdx, r := range cells {
		cellType := "tableCell"
		if rIdx == 0 {
			cellType = "tableHeader"
		}
		rowCells := make([]*docBlockNode, maxCols)
		for cIdx := 0; cIdx < maxCols; cIdx++ {
			txt := ""
			if cIdx < len(r) {
				txt = r[cIdx]
			}
			rowCells[cIdx] = &docBlockNode{
				Type:     cellType,
				Children: []*docBlockNode{{Type: "paragraph", Inlines: parseInlineRawSlice(txt)}},
			}
		}
		rows[rIdx] = &docBlockNode{Type: "tableRow", Children: rowCells}
	}
	return &docBlockNode{Type: "table", Children: rows}
}

func computeNormalizedWidthsPct(n int, ratios []float64) ([]float64, error) {
	if n < 1 {
		return nil, &BadRequestError{Message: "column count must be >= 1"}
	}
	if len(ratios) > 0 && len(ratios) != n {
		return nil, &BadRequestError{Message: fmt.Sprintf("expected %d column ratios, got %d", n, len(ratios))}
	}
	widths := make([]float64, n)
	if len(ratios) == 0 {
		eq := math.Round((100.0/float64(n))*100) / 100
		sum := 0.0
		for i := 0; i < n; i++ {
			if i == n-1 {
				widths[i] = math.Round((100.0-sum)*100) / 100
			} else {
				widths[i] = eq
				sum += eq
			}
		}
		return widths, nil
	}
	total := 0.0
	for _, r := range ratios {
		if math.IsNaN(r) || math.IsInf(r, 0) || r <= 0 {
			return nil, &BadRequestError{Message: "column ratios must be positive numbers"}
		}
		total += r
	}
	sum := 0.0
	for i, r := range ratios {
		if i == n-1 {
			widths[i] = math.Round((100.0-sum)*100) / 100
		} else {
			w := math.Round((r/total*100.0)*100) / 100
			widths[i] = w
			sum += w
		}
	}
	return widths, nil
}

func normalizeCalloutVariantKey(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "tip":
		return "tip"
	case "warn", "warning", "caution":
		return "warn"
	case "note", "important":
		return "note"
	default:
		return "info"
	}
}

func defaultCalloutEmojiForVariant(v string) string {
	switch normalizeCalloutVariantKey(v) {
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

func stripDisplayMathDelimiters(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "$$") && strings.HasSuffix(t, "$$") && len(t) >= 4 {
		return strings.TrimSpace(t[2 : len(t)-2])
	}
	return t
}

func unwrapOptionalCodeFence(raw string, lang *string, allowLangOverride bool) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "```") {
		return raw
	}
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	if len(lines) < 2 {
		return raw
	}
	openLine := strings.TrimSpace(lines[0])
	closeLine := strings.TrimSpace(lines[len(lines)-1])
	if !strings.HasPrefix(closeLine, "```") || strings.Trim(closeLine, "`") != "" {
		return raw
	}
	ticks := 0
	for ticks < len(openLine) && openLine[ticks] == '`' {
		ticks++
	}
	fenceLang := strings.TrimSpace(openLine[ticks:])
	if fenceLang != "" && allowLangOverride && lang != nil {
		*lang = tiptap.NormalizeCodeLanguage(fenceLang)
	}
	return strings.Join(lines[1:len(lines)-1], "\n")
}

func clampBlockInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func cloneAnyMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if sub, ok := v.(map[string]any); ok {
			out[k] = cloneAnyMap(sub)
		} else {
			out[k] = v
		}
	}
	return out
}

func cloneRawSlice(s []json.RawMessage) []json.RawMessage {
	if len(s) == 0 {
		return nil
	}
	out := make([]json.RawMessage, len(s))
	for i, b := range s {
		out[i] = bytes.Clone(b)
	}
	return out
}

func cloneDocBlockNode(n *docBlockNode) *docBlockNode {
	if n == nil {
		return nil
	}
	return &docBlockNode{
		Type:     n.Type,
		Attrs:    cloneAnyMap(n.Attrs),
		Inlines:  cloneRawSlice(n.Inlines),
		Children: cloneNodeSlice(n.Children),
		RawJSON:  bytes.Clone(n.RawJSON),
	}
}

func cloneNodeSlice(s []*docBlockNode) []*docBlockNode {
	if len(s) == 0 {
		return nil
	}
	out := make([]*docBlockNode, len(s))
	for i, n := range s {
		out[i] = cloneDocBlockNode(n)
	}
	return out
}

func extractIntFromMap(m map[string]any, key string) (int, bool) {
	switch v := m[key].(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(math.Round(v)), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n, true
		}
	}
	return 0, false
}

func extractFloatSliceFromMap(m map[string]any, key string) []float64 {
	switch v := m[key].(type) {
	case []float64:
		return v
	case []any:
		var out []float64
		for _, item := range v {
			switch fv := item.(type) {
			case float64:
				out = append(out, fv)
			case int:
				out = append(out, float64(fv))
			}
		}
		return out
	}
	return nil
}

package tiptap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	sha256Re           = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	blobRefSHA256Re    = regexp.MustCompile(`^(?:(?:https?://[^/\s]+)?(?:/api/v1/blobs/|/blobs/[a-zA-Z0-9_-]{1,64}/)|mote-asset://|(?:\.?/)?assets/)([0-9a-fA-F]{64})(?:\.[a-zA-Z0-9]+)?$`)
	orderedItemRe      = regexp.MustCompile(`^(\d+)\.\s+(.*)$`)
	hrRe           = regexp.MustCompile(`^(?:(?:\*[ \t]*){3,}|(?:-[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	backtickRunRe  = regexp.MustCompile("`+")
	fenceRunRe     = regexp.MustCompile("`{3,}")
	multiSpaceRe   = regexp.MustCompile(`\s+`)
	horizSpaceRe   = regexp.MustCompile(`[ \t]+`)
	pureCurrencyRe = regexp.MustCompile(`^\d+(?:,\d{3})*(?:\.\d+)?$`)
)

var codeLanguageAliases = map[string]string{
	"ts":      "typescript",
	"js":      "javascript",
	"py":      "python",
	"sh":      "bash",
	"shell":   "bash",
	"zsh":     "bash",
	"yml":     "yaml",
	"md":      "markdown",
	"rs":      "rust",
	"c++":     "cpp",
	"cs":      "csharp",
	"mermaid": "mermaid",
	"mmd":     "mermaid",
	"svg":     "svg",
	"svg+xml": "svg",
}

var calloutGFMTags = map[string]string{
	"info": "INFO",
	"tip":  "TIP",
	"warn": "WARNING",
	"note": "NOTE",
}

// EmptyDoc returns a minimal valid Tiptap ProseMirror JSON document.
func EmptyDoc() map[string]any {
	return map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{"type": "paragraph"},
		},
	}
}

// EmptyDocBytes returns the serialized JSON bytes of an empty Tiptap document.
func EmptyDocBytes() []byte {
	return []byte(`{"type":"doc","content":[{"type":"paragraph"}]}`)
}

// NormalizeCodeLanguage normalizes short code fence language aliases to canonical highlight names.
func NormalizeCodeLanguage(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == "" {
		return "plaintext"
	}
	if canonical, ok := codeLanguageAliases[norm]; ok {
		return canonical
	}
	return norm
}

// NormalizeDocJSON ensures raw represents a valid Tiptap `{"type":"doc",...}` JSON object.
// Accepts either a JSON object or a JSON-encoded string containing that object.
func NormalizeDocJSON(raw []byte) ([]byte, error) {
	trimmed, empty, err := unwrapDocJSON(raw)
	if err != nil {
		return nil, err
	}
	if empty {
		return EmptyDocBytes(), nil
	}
	if !needsMediaAttrNormalization(trimmed) && isCanonicalDocJSON(trimmed) {
		return bytes.Clone(trimmed), nil
	}
	doc, err := unmarshalNormalizedDocObject(trimmed)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return EmptyDocBytes(), nil
	}
	normalizeDocMediaNodes(doc)
	return json.Marshal(doc)
}

// ExtractBlobSHA256 extracts a canonical lowercase 64-hex blob SHA-256 digest from:
//   - a bare 64-hex digest
//   - assets/<sha256>[.ext] (optional ./ or / prefix)
//   - mote-asset://<sha256>[.ext]
//   - /api/v1/blobs/<sha256> or http(s)://<host>/api/v1/blobs/<sha256>
//   - /blobs/<tenant>/<sha256> or http(s)://<host>/blobs/<tenant>/<sha256>
//
// Any query string or fragment is stripped before matching. Returns "" if no digest is found.
func ExtractBlobSHA256(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	if sha256Re.MatchString(s) {
		return strings.ToLower(s)
	}
	if m := blobRefSHA256Re.FindStringSubmatch(s); len(m) == 2 {
		return strings.ToLower(m[1])
	}
	return ""
}

// NormalizeMediaNodeAttrs normalizes sha256/src/url attributes on moteImage and moteAttachment
// nodes in-place so URL-style references become canonical lowercase sha256 digests.
func NormalizeMediaNodeAttrs(nodeType string, attrs map[string]any) bool {
	if attrs == nil || (nodeType != "moteImage" && nodeType != "moteAttachment") {
		return false
	}
	changed := false
	rawSha, _ := attrs["sha256"].(string)
	sha := ExtractBlobSHA256(rawSha)
	if sha == "" {
		for _, k := range []string{"src", "url"} {
			if raw, ok := attrs[k].(string); ok {
				if extracted := ExtractBlobSHA256(raw); extracted != "" {
					sha = extracted
					break
				}
			}
		}
	}
	if sha != "" {
		if rawSha != sha {
			attrs["sha256"] = sha
			changed = true
		}
		for _, k := range []string{"src", "url"} {
			if raw, ok := attrs[k].(string); ok && ExtractBlobSHA256(raw) == sha {
				delete(attrs, k)
				changed = true
			}
		}
		if autoPick, ok := attrs["autoPick"].(bool); ok && autoPick {
			attrs["autoPick"] = false
			changed = true
		}
	}
	return changed
}

func needsMediaAttrNormalization(b []byte) bool {
	if !bytes.Contains(b, []byte(`"moteImage"`)) && !bytes.Contains(b, []byte(`"moteAttachment"`)) {
		return false
	}
	return bytes.Contains(b, []byte(`"src"`)) ||
		bytes.Contains(b, []byte(`"url"`)) ||
		bytes.Contains(b, []byte(`mote-asset://`)) ||
		bytes.Contains(b, []byte(`/api/v1/blobs/`)) ||
		bytes.Contains(b, []byte(`assets/`)) ||
		bytes.Contains(b, []byte(`/blobs/`))
}

func normalizeDocMediaNodes(node map[string]any) {
	if node == nil {
		return
	}
	t, _ := node["type"].(string)
	if t == "moteImage" || t == "moteAttachment" {
		if attrs, ok := node["attrs"].(map[string]any); ok {
			NormalizeMediaNodeAttrs(t, attrs)
		}
	}
	if children, ok := node["content"].([]any); ok {
		for _, ch := range children {
			if m, ok := ch.(map[string]any); ok {
				normalizeDocMediaNodes(m)
			}
		}
	}
}

func unwrapDocJSON(raw []byte) (trimmed []byte, empty bool, err error) {
	trimmed = bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, true, nil
	}
	// If the caller sent a JSON-encoded string, unwrap it first.
	if trimmed[0] == '"' {
		var unwrapped string
		if err := json.Unmarshal(trimmed, &unwrapped); err != nil {
			return nil, false, fmt.Errorf("invalid content_json string: %w", err)
		}
		trimmed = bytes.TrimSpace([]byte(unwrapped))
		if len(trimmed) == 0 || string(trimmed) == "null" {
			return nil, true, nil
		}
	}
	return trimmed, false, nil
}

func unmarshalNormalizedDocObject(trimmed []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return nil, fmt.Errorf("invalid content_json object: %w", err)
	}
	if doc == nil {
		return nil, nil
	}
	if t, _ := doc["type"].(string); t != "doc" {
		return nil, fmt.Errorf("content_json root type must be \"doc\", got %q", t)
	}
	if _, hasContent := doc["content"]; !hasContent {
		doc["content"] = []any{map[string]any{"type": "paragraph"}}
	}
	return doc, nil
}

func decodeNormalizedDocMap(raw []byte) (map[string]any, error) {
	trimmed, empty, err := unwrapDocJSON(raw)
	if err != nil {
		return nil, err
	}
	if empty {
		return EmptyDoc(), nil
	}
	doc, err := unmarshalNormalizedDocObject(trimmed)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return EmptyDoc(), nil
	}
	return doc, nil
}

const maxCanonicalJSONDepth = 256

// isCanonicalDocJSON reports whether b is strictly identical to what
// json.Marshal(doc) produces for a validated map[string]any Tiptap doc
// (root type == "doc" and top-level "content" present). Any ambiguous or
// non-trivial syntax conservatively returns false so NormalizeDocJSON falls
// back to json.Unmarshal + json.Marshal.
func isCanonicalDocJSON(b []byte) bool {
	if len(b) < 2 || b[0] != '{' || b[len(b)-1] != '}' {
		return false
	}
	pos, typeIsDoc, hasContent := scanCanonicalObject(b, 0, 0)
	return pos == len(b) && typeIsDoc && hasContent
}

func scanCanonicalObject(b []byte, i, depth int) (next int, typeIsDoc, hasContent bool) {
	if depth > maxCanonicalJSONDepth || i >= len(b) || b[i] != '{' {
		return -1, false, false
	}
	i++
	if i < len(b) && b[i] == '}' {
		return i + 1, false, false
	}
	var prevKey []byte
	hasPrev := false
	for {
		keyStart := i
		keyEnd, hasEscape := scanCanonicalString(b, i)
		if keyEnd < 0 || hasEscape {
			// Fall back when keys contain escapes so byte comparison always equals decoded string order.
			return -1, false, false
		}
		key := b[keyStart+1 : keyEnd-1]
		if hasPrev && bytes.Compare(prevKey, key) >= 0 {
			return -1, false, false
		}
		prevKey = key
		hasPrev = true

		i = keyEnd
		if i >= len(b) || b[i] != ':' {
			return -1, false, false
		}
		i++

		valStart := i
		valEnd := scanCanonicalValue(b, i, depth+1)
		if valEnd < 0 {
			return -1, false, false
		}
		if depth == 0 {
			switch string(key) {
			case "type":
				typeIsDoc = string(b[valStart:valEnd]) == `"doc"`
			case "content":
				hasContent = true
			}
		}
		i = valEnd
		if i >= len(b) {
			return -1, false, false
		}
		if b[i] == '}' {
			return i + 1, typeIsDoc, hasContent
		}
		if b[i] != ',' {
			return -1, false, false
		}
		i++
	}
}

func scanCanonicalArray(b []byte, i, depth int) int {
	if depth > maxCanonicalJSONDepth || i >= len(b) || b[i] != '[' {
		return -1
	}
	i++
	if i < len(b) && b[i] == ']' {
		return i + 1
	}
	for {
		i = scanCanonicalValue(b, i, depth+1)
		if i < 0 || i >= len(b) {
			return -1
		}
		if b[i] == ']' {
			return i + 1
		}
		if b[i] != ',' {
			return -1
		}
		i++
	}
}

func scanCanonicalValue(b []byte, i, depth int) int {
	if depth > maxCanonicalJSONDepth || i >= len(b) {
		return -1
	}
	switch b[i] {
	case '{':
		end, _, _ := scanCanonicalObject(b, i, depth)
		return end
	case '[':
		return scanCanonicalArray(b, i, depth)
	case '"':
		end, _ := scanCanonicalString(b, i)
		return end
	case 't':
		if i+4 <= len(b) && string(b[i:i+4]) == "true" {
			return i + 4
		}
		return -1
	case 'f':
		if i+5 <= len(b) && string(b[i:i+5]) == "false" {
			return i + 5
		}
		return -1
	case 'n':
		if i+4 <= len(b) && string(b[i:i+4]) == "null" {
			return i + 4
		}
		return -1
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return scanCanonicalInt(b, i)
	default:
		return -1
	}
}

// scanCanonicalString checks that b[i:] starts with a valid UTF-8 JSON string
// escaped exactly as Go's encoding/json.Marshal escapes strings (default EscapeHTML=true).
func scanCanonicalString(b []byte, i int) (end int, hasEscape bool) {
	if i >= len(b) || b[i] != '"' {
		return -1, false
	}
	i++
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return i + 1, hasEscape
		}
		if c == '\\' {
			hasEscape = true
			if i+1 >= len(b) {
				return -1, true
			}
			switch b[i+1] {
			case '"', '\\', 'n', 'r', 't':
				i += 2
			case 'u':
				if i+6 > len(b) {
					return -1, true
				}
				switch string(b[i+2 : i+6]) {
				case "003c", "003e", "0026", "2028", "2029":
					i += 6
				default:
					return -1, true
				}
			default:
				return -1, true
			}
			continue
		}
		if c < 0x20 || c == '<' || c == '>' || c == '&' {
			return -1, hasEscape
		}
		if c < utf8.RuneSelf {
			i++
			continue
		}
		r, sz := utf8.DecodeRune(b[i:])
		if (r == utf8.RuneError && sz == 1) || r == '\u2028' || r == '\u2029' {
			return -1, hasEscape
		}
		i += sz
	}
	return -1, hasEscape
}

// scanCanonicalInt accepts exact float64-representable decimal integers up to 15 digits
// (excluding -0), which encoding/json always marshals identically. Fractional/exponent
// numbers fall back to json.Unmarshal + json.Marshal.
func scanCanonicalInt(b []byte, i int) int {
	if i >= len(b) {
		return -1
	}
	neg := false
	if b[i] == '-' {
		neg = true
		i++
		if i >= len(b) {
			return -1
		}
	}
	if b[i] == '0' {
		if neg {
			return -1
		}
		i++
	} else if b[i] >= '1' && b[i] <= '9' {
		digits := 1
		i++
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			digits++
			if digits > 15 {
				return -1
			}
			i++
		}
	} else {
		return -1
	}
	if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E' || (b[i] >= '0' && b[i] <= '9')) {
		return -1
	}
	return i
}

// ImageNodeAttrs describes the attributes of a Tiptap moteImage block node.
type ImageNodeAttrs struct {
	SHA256  string
	Caption string
	Width   *int
	Height  *int
}

// ImageResolver maps a Markdown image target (or Obsidian ![[image]] target) to a local CAS moteImage.
// Returning nil leaves the original Markdown token untouched.
type ImageResolver func(rawTarget, alt string) *ImageNodeAttrs

// MarkdownToDoc converts plain text or Markdown into standard Tiptap ProseMirror JSON.
// Supports paragraphs, H1-H4 headings, structured toggle headings (># .. >####),
// bullet/ordered/task lists, blockquotes, horizontal rules, fenced code blocks
// (with language alias normalization including mermaid), block/inline math ($$...$$, $...$),
// and common inline marks (bold, italic, strike, inline code, links).
func MarkdownToDoc(text string) map[string]any {
	return MarkdownToDocWithImages(text, nil)
}

// MarkdownToDocWithImages converts Markdown into Tiptap ProseMirror JSON, turning resolved
// local Markdown images (![alt](path)) and Obsidian image embeds (![[image]]) into moteImage block nodes.
func MarkdownToDocWithImages(text string, resolveImage ImageResolver) map[string]any {
	blocks := parseMarkdownBlocksWithImages(text, resolveImage)
	if len(blocks) == 0 {
		return EmptyDoc()
	}
	return map[string]any{
		"type":    "doc",
		"content": blocks,
	}
}

// MarkdownToDocBytes marshals MarkdownToDoc(text) to JSON bytes.
func MarkdownToDocBytes(text string) []byte {
	return MarkdownToDocBytesWithImages(text, nil)
}

// MarkdownToDocBytesWithImages marshals MarkdownToDocWithImages(text, resolveImage) to JSON bytes.
func MarkdownToDocBytesWithImages(text string, resolveImage ImageResolver) []byte {
	raw, err := json.Marshal(MarkdownToDocWithImages(text, resolveImage))
	if err != nil {
		return EmptyDocBytes()
	}
	return raw
}

// AppendBlocks losslessly appends parsed Markdown/plain-text blocks to the end of an existing Tiptap JSON doc.
func AppendBlocks(docJSON []byte, text string) ([]byte, error) {
	newBlocks := parseMarkdownBlocks(text)
	doc, err := decodeNormalizedDocMap(docJSON)
	if err != nil {
		return nil, err
	}

	if len(newBlocks) == 0 {
		return json.Marshal(doc)
	}

	var existing []any
	if rawList, ok := doc["content"].([]any); ok {
		existing = rawList
	}
	if isEffectivelyEmptyContent(existing) {
		existing = nil
	}
	doc["content"] = append(existing, newBlocks...)
	return json.Marshal(doc)
}

func isEffectivelyEmptyContent(content []any) bool {
	if len(content) == 0 {
		return true
	}
	if len(content) != 1 {
		return false
	}
	m, ok := content[0].(map[string]any)
	if !ok {
		return false
	}
	if m["type"] != "paragraph" {
		return false
	}
	inner, ok := m["content"].([]any)
	return !ok || len(inner) == 0
}

// ExtractProjection walks a Tiptap ProseMirror JSON document and extracts:
// - plainText: newline-separated block text for full-text search
// - excerpt: line-preserving preview (horizontal whitespace collapsed per non-empty line, joined by "\n", up to 200 runes)
// - coverBlobHash: first valid 64-hex SHA-256 from moteImage
// - blobHashes: deduplicated SHA-256 digests from moteImage & moteAttachment
func ExtractProjection(docJSON []byte) (plainText, excerpt, coverBlobHash string, blobHashes []string) {
	doc := decodePlainNode(docJSON)
	if doc == nil {
		return "", "", "", nil
	}

	var (
		lines []string
		seen  = make(map[string]struct{})
	)
	collectBlobs(doc, &coverBlobHash, seen, &blobHashes)
	collectBlockText(doc, &lines)

	plainText = strings.TrimSpace(strings.Join(lines, "\n"))
	excerpt = buildExcerpt(plainText, 200)
	return plainText, excerpt, coverBlobHash, blobHashes
}

// BuildExcerpt collapses horizontal whitespace per non-empty line and truncates to maxRunes.
func BuildExcerpt(plainText string, maxRunes int) string {
	return buildExcerpt(plainText, maxRunes)
}

func buildExcerpt(plainText string, maxRunes int) string {
	if plainText == "" || maxRunes <= 0 {
		return ""
	}
	var sb strings.Builder
	sb.Grow(min(len(plainText), maxRunes*3))
	runesWritten := 0
	inLine := false
	pendingSpace := false
	needNewline := false

	for i := 0; i < len(plainText); {
		r, size := utf8.DecodeRuneInString(plainText[i:])
		i += size
		if r == '\r' || r == '\n' {
			if inLine {
				needNewline = true
				inLine = false
				pendingSpace = false
			}
			continue
		}
		if r == ' ' || r == '\t' || r == '\f' || r == '\v' || r == '\u00a0' {
			if inLine {
				pendingSpace = true
			}
			continue
		}
		if needNewline {
			if runesWritten >= maxRunes {
				break
			}
			sb.WriteByte('\n')
			runesWritten++
			needNewline = false
		} else if pendingSpace {
			if runesWritten >= maxRunes {
				break
			}
			sb.WriteByte(' ')
			runesWritten++
			pendingSpace = false
		}
		if runesWritten >= maxRunes {
			break
		}
		sb.WriteRune(r)
		runesWritten++
		inLine = true
	}
	return sb.String()
}

// DocToMarkdown renders a Tiptap ProseMirror JSON document into clean GitHub-Flavored Markdown.
func DocToMarkdown(docJSON []byte) string {
	return DocToMarkdownWithAssets(docJSON, nil)
}

// DocToMarkdownWithAssets renders a Tiptap ProseMirror JSON document into Markdown,
// rewriting blob SHA-256 targets via assetURL (defaults to "assets/<sha256>").
func DocToMarkdownWithAssets(docJSON []byte, assetURL func(sha string) string) string {
	doc := decodeNode(docJSON)
	if doc == nil {
		return ""
	}
	if assetURL == nil {
		assetURL = func(sha string) string { return "assets/" + sha }
	}
	if doc.Type == "doc" {
		return serializeBlocks(doc.Content, assetURL)
	}
	return strings.TrimSpace(serializeBlock(doc, "", assetURL))
}

// --- Markdown -> Tiptap JSON parser ---

func parseMarkdownBlocks(text string) []any {
	return parseMarkdownBlocksWithImages(text, nil)
}

func parseMarkdownBlocksWithImages(text string, resolveImage ImageResolver) []any {
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")

	var blocks []any
	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++
			continue
		}

		// Fenced code block: ```lang or ~~~lang (CommonMark: backtick fence info string cannot contain backticks)
		if (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) &&
			(trimmed[0] == '~' || !strings.ContainsRune(trimmed[countLeadingChar(trimmed, '`'):], '`')) {
			fenceChar := trimmed[0]
			fenceLen := countLeadingChar(trimmed, fenceChar)
			info := strings.TrimSpace(trimmed[fenceLen:])
			if fields := strings.Fields(info); len(fields) > 0 {
				info = fields[0]
			}
			lang := NormalizeCodeLanguage(info)
			closePrefix := strings.Repeat(string(fenceChar), fenceLen)
			i++
			var codeLines []string
			for i < len(lines) {
				closeTrimmed := strings.TrimSpace(lines[i])
				if strings.HasPrefix(closeTrimmed, closePrefix) &&
					strings.Trim(closeTrimmed, string(fenceChar)) == "" {
					i++
					break
				}
				codeLines = append(codeLines, lines[i])
				i++
			}
			codeText := strings.Join(codeLines, "\n")
			node := map[string]any{
				"type":  "codeBlock",
				"attrs": map[string]any{"language": lang},
			}
			if codeText != "" {
				node["content"] = []any{map[string]any{"type": "text", "text": codeText}}
			}
			blocks = append(blocks, node)
			continue
		}

		// Block math: $$...$$ (single-line or multi-line)
		if strings.HasPrefix(trimmed, "$$") {
			if len(trimmed) > 4 && strings.HasSuffix(trimmed, "$$") {
				latex := strings.TrimSpace(trimmed[2 : len(trimmed)-2])
				if latex != "" {
					blocks = append(blocks, map[string]any{
						"type":  "blockMath",
						"attrs": map[string]any{"latex": latex},
					})
					i++
					continue
				}
			} else if closeIdx := findBlockMathClose(lines, i+1); closeIdx != -1 {
				var mathLines []string
				if firstRest := strings.TrimSpace(trimmed[2:]); firstRest != "" {
					mathLines = append(mathLines, firstRest)
				}
				for j := i + 1; j < closeIdx; j++ {
					mathLines = append(mathLines, lines[j])
				}
				closeTrimmed := strings.TrimSpace(lines[closeIdx])
				if closePrefix := strings.TrimSpace(strings.TrimSuffix(closeTrimmed, "$$")); closePrefix != "" {
					mathLines = append(mathLines, closePrefix)
				}
				latex := strings.TrimSpace(strings.Join(mathLines, "\n"))
				blocks = append(blocks, map[string]any{
					"type":  "blockMath",
					"attrs": map[string]any{"latex": latex},
				})
				i = closeIdx + 1
				continue
			}
		}

		// Horizontal rule
		if hrRe.MatchString(trimmed) {
			blocks = append(blocks, map[string]any{"type": "horizontalRule"})
			i++
			continue
		}

		// Headings H1 - H4 (clamp H5-H6 to H4 for Tiptap StarterKit H1-H4 compatibility)
		if level, headingText, ok := parseHeadingLine(trimmed); ok {
			node := map[string]any{
				"type":  "heading",
				"attrs": map[string]any{"level": level},
			}
			if inline := parseInlineNodes(headingText); len(inline) > 0 {
				node["content"] = inline
			}
			blocks = append(blocks, node)
			i++
			continue
		}

		// structured toggle heading: ># / >## / >### / >#### (checked before generic blockquote)
		if level, summaryText, ok := parseToggleHeadingLine(trimmed); ok {
			bodyLines, nextIdx := consumeIndentedToggleBody(lines, i+1)
			i = nextIdx
			bodyBlocks := parseMarkdownBlocksWithImages(strings.Join(bodyLines, "\n"), resolveImage)
			if len(bodyBlocks) == 0 {
				bodyBlocks = []any{map[string]any{"type": "paragraph"}}
			}
			summaryNode := map[string]any{"type": "toggleHeadingSummary"}
			if inline := parseInlineNodes(summaryText); len(inline) > 0 {
				summaryNode["content"] = inline
			}
			blocks = append(blocks, map[string]any{
				"type":  "toggleHeading",
				"attrs": map[string]any{"level": level, "open": true},
				"content": []any{
					summaryNode,
					map[string]any{
						"type":    "toggleHeadingContent",
						"content": bodyBlocks,
					},
				},
			})
			continue
		}

		// Rich blocks: container directives (columns/toggle/collection/whiteboard), <details> toggles,
		// callouts (> [!INFO/TIP/WARNING/NOTE]), embedded quotes, GFM pipe tables, nested lists, CAS media.
		if richBlocks, nextIdx, ok := tryParseRichBlock(lines, i, resolveImage); ok {
			blocks = append(blocks, richBlocks...)
			i = nextIdx
			continue
		}

		// Blockquote: group consecutive quote lines
		if isBlockquoteStartLine(trimmed) {
			var quoteParas []any
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if !isBlockquoteContinueLine(t) {
					break
				}
				if _, _, isToggle := parseToggleHeadingLine(t); isToggle {
					break
				}
				body := strings.TrimPrefix(t, ">")
				body = strings.TrimPrefix(body, " ")
				if resolveImage != nil {
					quoteParas = append(quoteParas, parseParagraphLineWithImages(body, resolveImage)...)
				} else {
					quoteParas = append(quoteParas, makeParagraphNode(body))
				}
				i++
			}
			blocks = append(blocks, map[string]any{
				"type":    "blockquote",
				"content": quoteParas,
			})
			continue
		}

		// Task list: - [ ] / - [x] / * [ ] / * [x]
		if _, _, ok := parseTaskItemLine(trimmed); ok {
			var items []any
			for i < len(lines) {
				checked, body, ok := parseTaskItemLine(strings.TrimSpace(lines[i]))
				if !ok {
					break
				}
				items = append(items, map[string]any{
					"type":    "taskItem",
					"attrs":   map[string]any{"checked": checked},
					"content": []any{makeParagraphNode(body)},
				})
				i++
			}
			blocks = append(blocks, map[string]any{
				"type":    "taskList",
				"content": items,
			})
			continue
		}

		// Bullet list: - / * / +
		if _, ok := parseBulletItemLine(trimmed); ok {
			var items []any
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if _, _, isTask := parseTaskItemLine(t); isTask {
					break
				}
				body, ok := parseBulletItemLine(t)
				if !ok {
					break
				}
				items = append(items, map[string]any{
					"type":    "listItem",
					"content": []any{makeParagraphNode(body)},
				})
				i++
			}
			blocks = append(blocks, map[string]any{
				"type":    "bulletList",
				"content": items,
			})
			continue
		}

		// Ordered list: 1. item
		if start, _, ok := parseOrderedItemLine(trimmed); ok {
			var items []any
			for i < len(lines) {
				_, body, ok := parseOrderedItemLine(strings.TrimSpace(lines[i]))
				if !ok {
					break
				}
				items = append(items, map[string]any{
					"type":    "listItem",
					"content": []any{makeParagraphNode(body)},
				})
				i++
			}
			blocks = append(blocks, map[string]any{
				"type":    "orderedList",
				"attrs":   map[string]any{"start": start},
				"content": items,
			})
			continue
		}

		// Plain paragraph (splitting out resolved local images into moteImage block nodes when resolver is set)
		if resolveImage != nil {
			blocks = append(blocks, parseParagraphLineWithImages(line, resolveImage)...)
		} else {
			blocks = append(blocks, makeParagraphNode(line))
		}
		i++
	}
	return blocks
}

func makeMoteImageNode(img *ImageNodeAttrs) map[string]any {
	attrs := map[string]any{
		"sha256":  strings.ToLower(strings.TrimSpace(img.SHA256)),
		"caption": strings.TrimSpace(img.Caption),
	}
	if img.Width != nil && *img.Width > 0 {
		attrs["width"] = *img.Width
	}
	if img.Height != nil && *img.Height > 0 {
		attrs["height"] = *img.Height
	}
	return map[string]any{
		"type":  "moteImage",
		"attrs": attrs,
	}
}

// parseParagraphLineWithImages splits a Markdown line around resolved ![alt](target) and ![[target]] tokens,
// emitting moteImage block nodes while keeping unresolved tokens intact in surrounding paragraphs.
func parseParagraphLineWithImages(line string, resolveImage ImageResolver) []any {
	if resolveImage == nil || !strings.Contains(line, "![") {
		return []any{makeParagraphNode(line)}
	}
	var (
		blocks []any
		text   strings.Builder
		n      = len(line)
		i      = 0
	)
	flushText := func() {
		if t := strings.TrimSpace(text.String()); t != "" {
			blocks = append(blocks, makeParagraphNode(t))
		}
		text.Reset()
	}

	for i < n {
		// Skip inline code spans so image syntax inside backticks stays literal.
		if line[i] == '`' {
			ticks := countLeadingChar(line[i:], '`')
			delim := line[i : i+ticks]
			if closeIdx := findInlineCodeClose(line, i+ticks, delim); closeIdx > i+ticks {
				text.WriteString(line[i : closeIdx+ticks])
				i = closeIdx + ticks
				continue
			}
		}

		if i+1 < n && line[i] == '!' && line[i+1] == '[' && (i == 0 || line[i-1] != '\\') {
			// Obsidian image embed: ![[target]] or ![[target|alt]]
			if i+2 < n && line[i+2] == '[' {
				if closeRel := strings.Index(line[i+3:], "]]"); closeRel > 0 {
					inner := line[i+3 : i+3+closeRel]
					if !strings.ContainsAny(inner, "[]\r\n") {
						target := inner
						alt := ""
						if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
							target = inner[:pipe]
							alt = strings.TrimSpace(inner[pipe+1:])
						}
						target = strings.TrimSpace(target)
						if img := resolveImage(target, alt); img != nil && normalizeSHA256(img.SHA256) != "" {
							flushText()
							blocks = append(blocks, makeMoteImageNode(img))
							i = i + 3 + closeRel + 2
							continue
						}
					}
				}
			}

			// Standard Markdown image: ![alt](target) or ![alt](<target>) or ![alt](target "title")
			if closeBracket := strings.IndexByte(line[i+2:], ']'); closeBracket >= 0 {
				afterBracket := i + 2 + closeBracket + 1
				if afterBracket < n && line[afterBracket] == '(' {
					urlStart := afterBracket + 1
					if closeParen := findMarkdownImageParenClose(line, urlStart); closeParen > urlStart {
						alt := strings.TrimSpace(line[i+2 : i+2+closeBracket])
						rawSpec := strings.TrimSpace(line[urlStart:closeParen])
						target := extractMarkdownImageTarget(rawSpec)
						if target != "" {
							if img := resolveImage(target, alt); img != nil && normalizeSHA256(img.SHA256) != "" {
								flushText()
								blocks = append(blocks, makeMoteImageNode(img))
								i = closeParen + 1
								continue
							}
						}
					}
				}
			}
		}

		text.WriteByte(line[i])
		i++
	}
	flushText()
	if len(blocks) == 0 {
		return []any{makeParagraphNode(line)}
	}
	return blocks
}

func findMarkdownImageParenClose(s string, start int) int {
	depth := 0
	for j := start; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return j
			}
			depth--
		}
	}
	return -1
}

func extractMarkdownImageTarget(rawSpec string) string {
	s := strings.TrimSpace(rawSpec)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "<") {
		if end := strings.IndexByte(s[1:], '>'); end >= 0 {
			return strings.TrimSpace(s[1 : 1+end])
		}
	}
	// Strip optional title like: path/to/img.png "title" or 'title'
	for _, q := range []string{` "`, ` '`} {
		if idx := strings.Index(s, q); idx > 0 {
			return strings.TrimSpace(s[:idx])
		}
	}
	return s
}

func makeParagraphNode(text string) map[string]any {
	node := map[string]any{"type": "paragraph"}
	if inline := parseInlineNodes(text); len(inline) > 0 {
		node["content"] = inline
	}
	return node
}

func countLeadingChar(s string, ch byte) int {
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	return n
}

func findBlockMathClose(lines []string, start int) int {
	for j := start; j < len(lines); j++ {
		t := strings.TrimSpace(lines[j])
		if t == "$$" || (strings.HasSuffix(t, "$$") && !strings.HasPrefix(t, "$$")) {
			return j
		}
	}
	return -1
}

func parseHeadingLine(trimmed string) (level int, body string, ok bool) {
	if !strings.HasPrefix(trimmed, "#") {
		return 0, "", false
	}
	hashes := countLeadingChar(trimmed, '#')
	if hashes < 1 || hashes > 6 || len(trimmed) <= hashes || trimmed[hashes] != ' ' {
		return 0, "", false
	}
	if hashes > 4 {
		hashes = 4
	}
	return hashes, strings.TrimSpace(trimmed[hashes+1:]), true
}

func parseToggleHeadingLine(trimmed string) (level int, body string, ok bool) {
	if !strings.HasPrefix(trimmed, ">#") {
		return 0, "", false
	}
	rest := trimmed[1:]
	hashes := countLeadingChar(rest, '#')
	if hashes < 1 || hashes > 6 || len(rest) <= hashes || rest[hashes] != ' ' {
		return 0, "", false
	}
	if hashes > 4 {
		hashes = 4
	}
	return hashes, strings.TrimSpace(rest[hashes+1:]), true
}

func parseTaskItemLine(trimmed string) (checked bool, body string, ok bool) {
	for _, prefix := range []string{"- [ ] ", "* [ ] ", "+ [ ] "} {
		if strings.HasPrefix(trimmed, prefix) {
			return false, trimmed[len(prefix):], true
		}
	}
	for _, prefix := range []string{"- [x] ", "- [X] ", "* [x] ", "* [X] ", "+ [x] ", "+ [X] "} {
		if strings.HasPrefix(trimmed, prefix) {
			return true, trimmed[len(prefix):], true
		}
	}
	switch trimmed {
	case "- [ ]", "* [ ]", "+ [ ]":
		return false, "", true
	case "- [x]", "- [X]", "* [x]", "* [X]", "+ [x]", "+ [X]":
		return true, "", true
	}
	return false, "", false
}

func parseBulletItemLine(trimmed string) (body string, ok bool) {
	for _, prefix := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(trimmed, prefix) {
			return trimmed[len(prefix):], true
		}
	}
	return "", false
}

func parseOrderedItemLine(trimmed string) (start int, body string, ok bool) {
	m := orderedItemRe.FindStringSubmatch(trimmed)
	if len(m) != 3 {
		return 0, "", false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 1 {
		n = 1
	}
	return n, m[2], true
}

// parseInlineNodes parses inline Markdown (`code`, $math$, [[wikilink]], ***bold italic***, **bold**, __bold__,
// ~~strike~~, *italic*, _italic_, [label](url), <u>underline</u>, ==highlight==) into Tiptap text and inline
// atomic nodes while preserving plain text, snake_case identifiers, ordinary URLs, and currency strings unchanged.
func parseInlineNodes(s string) []any {
	if s == "" {
		return nil
	}
	var nodes []any
	var plain strings.Builder
	flushPlain := func() {
		if plain.Len() > 0 {
			nodes = append(nodes, map[string]any{"type": "text", "text": plain.String()})
			plain.Reset()
		}
	}

	n := len(s)
	i := 0
	for i < n {
		// Bare URL protection: keep ordinary http(s):// and mailto: URLs verbatim so underscores,
		// asterisks, tildes, or '$' inside URLs are never mangled into inline marks.
		if endURL, ok := scanBareURLToken(s, i); ok {
			plain.WriteString(s[i:endURL])
			i = endURL
			continue
		}

		// Inline code: `...` or ``...`` (checked first so [[...]] / $...$ / *...* inside code stays literal)
		if s[i] == '`' && (i == 0 || s[i-1] != '\\') {
			ticks := countLeadingChar(s[i:], '`')
			delim := s[i : i+ticks]
			if closeIdx := findInlineCodeClose(s, i+ticks, delim); closeIdx > i+ticks {
				codeContent := s[i+ticks : closeIdx]
				if ticks > 1 && len(codeContent) >= 2 && codeContent[0] == ' ' && codeContent[len(codeContent)-1] == ' ' && strings.TrimSpace(codeContent) != "" {
					codeContent = codeContent[1 : len(codeContent)-1]
				}
				flushPlain()
				nodes = append(nodes, map[string]any{
					"type":  "text",
					"text":  codeContent,
					"marks": []any{map[string]any{"type": "code"}},
				})
				i = closeIdx + ticks
				continue
			}
		}

		// Inline math: $...$ (must be closed on same line, not $$ and not currency/shell vars;
		// tolerates an accidental trailing space before closing $ such as "$K $" when the
		// trimmed content is clearly a math expression).
		if s[i] == '$' && (i == 0 || (s[i-1] != '\\' && !isASCIIAlnum(s[i-1]))) &&
			i+1 < n && s[i+1] != '$' && !isInlineSpaceByte(s[i+1]) {
			if closeIdx := findInlineMathClose(s, i+1); closeIdx > i+1 {
				inner := strings.TrimSpace(s[i+1 : closeIdx])
				if inner != "" && !pureCurrencyRe.MatchString(inner) {
					flushPlain()
					nodes = append(nodes, map[string]any{
						"type":  "inlineMath",
						"attrs": map[string]any{"latex": inner},
					})
					i = closeIdx + 1
					continue
				}
			}
		}

		// Extra inline tokens: hardBreak, unknown marks (<!-- mote:mark ... -->), <u>underline</u>, ==highlight==
		if extraNodes, nextIdx, ok := tryParseExtraInline(s, i); ok {
			flushPlain()
			nodes = append(nodes, extraNodes...)
			i = nextIdx
			continue
		}

		// Wikilink: [[note]], [[dir/note]], [[note#heading]], [[dir/note#heading]], [[note|alias]]
		if i+1 < n && s[i] == '[' && s[i+1] == '[' && (i == 0 || (s[i-1] != '\\' && s[i-1] != '!')) {
			if node, nextIdx, ok := parseWikilinkAt(s, i); ok {
				flushPlain()
				nextIdx = consumeOptionalNoteLinkComment(s, nextIdx, node)
				nodes = append(nodes, node)
				i = nextIdx
				continue
			}
		}

		// Preserve unresolved Markdown image tokens ![alt](url) verbatim instead of splitting off [alt](url) as a link.
		if i+1 < n && s[i] == '!' && s[i+1] == '[' && (i == 0 || s[i-1] != '\\') {
			if closeBracket := findInlineLinkBracketClose(s, i+2); closeBracket >= i+2 &&
				closeBracket+1 < n && s[closeBracket+1] == '(' {
				if closeParen := findMarkdownImageParenClose(s, closeBracket+2); closeParen > closeBracket+2 {
					plain.WriteString(s[i : closeParen+1])
					i = closeParen + 1
					continue
				}
			}
		}

		// Link: [label](url) (supports balanced parens in URL and optional title)
		if s[i] == '[' && (i == 0 || (s[i-1] != '\\' && s[i-1] != '!')) {
			if closeBracket := findInlineLinkBracketClose(s, i+1); closeBracket > i+1 &&
				closeBracket+1 < n && s[closeBracket+1] == '(' {
				urlStart := closeBracket + 2
				if closeParen := findMarkdownImageParenClose(s, urlStart); closeParen > urlStart {
					label := s[i+1 : closeBracket]
					href := extractMarkdownImageTarget(s[urlStart:closeParen])
					if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "mailto:") {
						flushPlain()
						inner := parseInlineNodes(label)
						nodes = append(nodes, addMarkToInlineNodes(inner, map[string]any{
							"type":  "link",
							"attrs": map[string]any{"href": href},
						})...)
						i = closeParen + 1
						continue
					}
				}
			}
		}

		// Bold + Italic: ***...***
		if i+3 < n && s[i] == '*' && s[i+1] == '*' && s[i+2] == '*' &&
			(i == 0 || (s[i-1] != '*' && s[i-1] != '\\')) &&
			s[i+3] != '*' && !isInlineSpaceByte(s[i+3]) {
			if closeIdx := findClosingTripleDelim(s, i+3, '*'); closeIdx > i+3 {
				flushPlain()
				inner := parseInlineNodes(s[i+3 : closeIdx])
				inner = addMarkToInlineNodes(inner, map[string]any{"type": "italic"})
				inner = addMarkToInlineNodes(inner, map[string]any{"type": "bold"})
				nodes = append(nodes, inner...)
				i = closeIdx + 3
				continue
			}
		}

		// Bold + Italic: ___...___ (strict word-boundary guard for snake_case safety)
		if i+3 < n && s[i] == '_' && s[i+1] == '_' && s[i+2] == '_' &&
			(i == 0 || (s[i-1] != '_' && s[i-1] != '\\' && !isASCIIAlnum(s[i-1]))) &&
			s[i+3] != '_' && !isInlineSpaceByte(s[i+3]) {
			if closeIdx := findClosingTripleDelim(s, i+3, '_'); closeIdx > i+3 {
				flushPlain()
				inner := parseInlineNodes(s[i+3 : closeIdx])
				inner = addMarkToInlineNodes(inner, map[string]any{"type": "italic"})
				inner = addMarkToInlineNodes(inner, map[string]any{"type": "bold"})
				nodes = append(nodes, inner...)
				i = closeIdx + 3
				continue
			}
		}

		// Bold: **...**
		if i+2 < n && s[i] == '*' && s[i+1] == '*' &&
			(i == 0 || (s[i-1] != '*' && s[i-1] != '\\')) &&
			s[i+2] != '*' && !isInlineSpaceByte(s[i+2]) {
			if closeIdx := findClosingDoubleDelim(s, i+2, '*'); closeIdx > i+2 {
				flushPlain()
				inner := parseInlineNodes(s[i+2 : closeIdx])
				nodes = append(nodes, addMarkToInlineNodes(inner, map[string]any{"type": "bold"})...)
				i = closeIdx + 2
				continue
			}
		}

		// Bold: __...__ (strict word-boundary guard so foo__bar__baz stays literal)
		if i+2 < n && s[i] == '_' && s[i+1] == '_' &&
			(i == 0 || (s[i-1] != '_' && s[i-1] != '\\' && !isASCIIAlnum(s[i-1]))) &&
			s[i+2] != '_' && !isInlineSpaceByte(s[i+2]) {
			if closeIdx := findClosingDoubleDelim(s, i+2, '_'); closeIdx > i+2 {
				flushPlain()
				inner := parseInlineNodes(s[i+2 : closeIdx])
				nodes = append(nodes, addMarkToInlineNodes(inner, map[string]any{"type": "bold"})...)
				i = closeIdx + 2
				continue
			}
		}

		// Strike: ~~...~~
		if i+2 < n && s[i] == '~' && s[i+1] == '~' &&
			(i == 0 || (s[i-1] != '~' && s[i-1] != '\\')) &&
			s[i+2] != '~' && !isInlineSpaceByte(s[i+2]) {
			if closeIdx := findClosingDoubleDelim(s, i+2, '~'); closeIdx > i+2 {
				flushPlain()
				inner := parseInlineNodes(s[i+2 : closeIdx])
				nodes = append(nodes, addMarkToInlineNodes(inner, map[string]any{"type": "strike"})...)
				i = closeIdx + 2
				continue
			}
		}

		// Italic: *...* (not **, not leading space, not preceded by *)
		if i+1 < n && s[i] == '*' &&
			(i == 0 || (s[i-1] != '*' && s[i-1] != '\\')) &&
			s[i+1] != '*' && !isInlineSpaceByte(s[i+1]) {
			if closeIdx := findClosingSingleDelim(s, i+1, '*'); closeIdx > i+1 {
				flushPlain()
				inner := parseInlineNodes(s[i+1 : closeIdx])
				nodes = append(nodes, addMarkToInlineNodes(inner, map[string]any{"type": "italic"})...)
				i = closeIdx + 1
				continue
			}
		}

		// Italic: _..._ (strict CommonMark intraword guard so foo_bar_baz stays literal)
		if i+1 < n && s[i] == '_' &&
			(i == 0 || (s[i-1] != '_' && s[i-1] != '\\' && !isASCIIAlnum(s[i-1]))) &&
			s[i+1] != '_' && !isInlineSpaceByte(s[i+1]) {
			if closeIdx := findClosingSingleDelim(s, i+1, '_'); closeIdx > i+1 {
				flushPlain()
				inner := parseInlineNodes(s[i+1 : closeIdx])
				nodes = append(nodes, addMarkToInlineNodes(inner, map[string]any{"type": "italic"})...)
				i = closeIdx + 1
				continue
			}
		}

		plain.WriteByte(s[i])
		i++
	}
	flushPlain()
	return nodes
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIAlnum(b byte) bool {
	return isASCIIAlpha(b) || isASCIIDigit(b)
}

func isInlineSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func scanBareURLToken(s string, i int) (int, bool) {
	if i > 0 && (isASCIIAlnum(s[i-1]) || s[i-1] == '_' || s[i-1] == '-') {
		return i, false
	}
	rest := s[i:]
	prefixLen := 0
	switch {
	case strings.HasPrefix(rest, "https://"):
		prefixLen = len("https://")
	case strings.HasPrefix(rest, "http://"):
		prefixLen = len("http://")
	case strings.HasPrefix(rest, "mailto:"):
		prefixLen = len("mailto:")
	default:
		return i, false
	}
	j := i + prefixLen
	n := len(s)
	parenDepth := 0
	for j < n {
		b := s[j]
		if isInlineSpaceByte(b) || b == '<' || b == '>' || b == '"' || b == '\'' || b == '`' || b == '[' || b == ']' {
			break
		}
		if b == '(' {
			parenDepth++
		} else if b == ')' {
			if parenDepth == 0 {
				break
			}
			parenDepth--
		}
		j++
	}
	for j > i+prefixLen {
		last := s[j-1]
		if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' {
			j--
			continue
		}
		break
	}
	if j <= i+prefixLen {
		return i, false
	}
	return j, true
}

func findInlineLinkBracketClose(s string, start int) int {
	n := len(s)
	for j := start; j < n; j++ {
		if s[j] == '\n' || s[j] == '\r' {
			return -1
		}
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '`' {
			ticks := countLeadingChar(s[j:], '`')
			if closeIdx := findInlineCodeClose(s, j+ticks, s[j:j+ticks]); closeIdx > j+ticks {
				j = closeIdx + ticks - 1
				continue
			}
		}
		if s[j] == '[' {
			return -1
		}
		if s[j] == ']' {
			return j
		}
	}
	return -1
}

func findClosingTripleDelim(s string, start int, ch byte) int {
	n := len(s)
	for j := start; j+2 < n; j++ {
		if s[j] == '\n' || s[j] == '\r' {
			return -1
		}
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '`' {
			ticks := countLeadingChar(s[j:], '`')
			if closeIdx := findInlineCodeClose(s, j+ticks, s[j:j+ticks]); closeIdx > j+ticks {
				j = closeIdx + ticks - 1
				continue
			}
		}
		if s[j] == ch {
			run := countLeadingChar(s[j:], ch)
			if run == 3 && j > start && !isInlineSpaceByte(s[j-1]) {
				if ch != '_' || j+3 >= n || (!isASCIIAlnum(s[j+3]) && s[j+3] != '_') {
					return j
				}
			}
			j += run - 1
		}
	}
	return -1
}

func findClosingDoubleDelim(s string, start int, ch byte) int {
	n := len(s)
	for j := start; j+1 < n; j++ {
		if s[j] == '\n' || s[j] == '\r' {
			return -1
		}
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '`' {
			ticks := countLeadingChar(s[j:], '`')
			if closeIdx := findInlineCodeClose(s, j+ticks, s[j:j+ticks]); closeIdx > j+ticks {
				j = closeIdx + ticks - 1
				continue
			}
		}
		if s[j] == ch {
			run := countLeadingChar(s[j:], ch)
			if run == 2 && j > start && !isInlineSpaceByte(s[j-1]) {
				if ch != '_' || j+2 >= n || (!isASCIIAlnum(s[j+2]) && s[j+2] != '_') {
					return j
				}
			}
			// Support nested single-delim ending right at the double-delim close, e.g. `**bold *italic***`.
			if run == 3 && (ch == '*' || ch == '_') && j > start && !isInlineSpaceByte(s[j-1]) {
				closePos := j + 1
				if ch != '_' || closePos+2 >= n || (!isASCIIAlnum(s[closePos+2]) && s[closePos+2] != '_') {
					return closePos
				}
			}
			j += run - 1
		}
	}
	return -1
}

func findClosingSingleDelim(s string, start int, ch byte) int {
	n := len(s)
	for j := start; j < n; j++ {
		if s[j] == '\n' || s[j] == '\r' {
			return -1
		}
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '`' {
			ticks := countLeadingChar(s[j:], '`')
			if closeIdx := findInlineCodeClose(s, j+ticks, s[j:j+ticks]); closeIdx > j+ticks {
				j = closeIdx + ticks - 1
				continue
			}
		}
		if s[j] == ch {
			run := countLeadingChar(s[j:], ch)
			if run == 1 {
				if j > start && !isInlineSpaceByte(s[j-1]) {
					if ch != '_' || j+1 >= n || (!isASCIIAlnum(s[j+1]) && s[j+1] != '_') {
						return j
					}
				}
				continue
			}
			// Support nested double-delim ending right at the single-delim close, e.g. `*italic **bold***`.
			if run == 3 && j > start && !isInlineSpaceByte(s[j-1]) {
				closePos := j + 2
				if ch != '_' || closePos+1 >= n || (!isASCIIAlnum(s[closePos+1]) && s[closePos+1] != '_') {
					return closePos
				}
			}
			j += run - 1
		}
	}
	return -1
}

func findInlineCodeClose(s string, start int, delim string) int {
	ticks := len(delim)
	n := len(s)
	for j := start; j+ticks <= n; j++ {
		if s[j] == '`' {
			run := countLeadingChar(s[j:], '`')
			if run == ticks {
				return j
			}
			j += run - 1
		}
	}
	return -1
}

func parseWikilinkAt(s string, start int) (map[string]any, int, bool) {
	if start+4 > len(s) || s[start] != '[' || s[start+1] != '[' {
		return nil, 0, false
	}
	closeRel := strings.Index(s[start+2:], "]]")
	if closeRel <= 0 {
		return nil, 0, false
	}
	inner := s[start+2 : start+2+closeRel]
	if strings.ContainsAny(inner, "[]\r\n") {
		return nil, 0, false
	}
	rawTarget, heading, label, ok := parseWikilinkInner(inner)
	if !ok {
		return nil, 0, false
	}
	attrs := map[string]any{
		"targetId": nil,
		"label":    label,
		"heading":  heading,
		"trigger":  "wikilink",
	}
	if rawTarget != label {
		attrs["rawTarget"] = rawTarget
	}
	return map[string]any{
		"type":  "noteLink",
		"attrs": attrs,
	}, start + 2 + closeRel + 2, true
}

func parseWikilinkInner(inner string) (rawTarget, heading, label string, ok bool) {
	left := inner
	alias := ""
	if pipeIdx := strings.IndexByte(inner, '|'); pipeIdx >= 0 {
		left = inner[:pipeIdx]
		alias = strings.TrimSpace(inner[pipeIdx+1:])
	}
	targetPart := left
	if hashIdx := strings.IndexByte(left, '#'); hashIdx >= 0 {
		targetPart = left[:hashIdx]
		heading = strings.TrimSpace(left[hashIdx+1:])
	}
	rawTarget = strings.TrimSpace(targetPart)
	if rawTarget == "" {
		return "", "", "", false
	}
	label = rawTarget
	if alias != "" {
		label = alias
	}
	return rawTarget, heading, label, true
}

func findInlineMathClose(s string, start int) int {
	n := len(s)
	for j := start; j < n; j++ {
		if s[j] == '\n' || s[j] == '\r' {
			return -1
		}
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '$' {
			if j == start {
				return -1
			}
			// Reject doubled $$
			if j+1 < n && s[j+1] == '$' {
				return -1
			}
			// Reject currency ranges ($100-$200) and shell variable patterns ($HOME/$USER, ${FOO}/${BAR})
			if j+1 < n && (isASCIIAlnum(s[j+1]) || s[j+1] == '{') {
				return -1
			}
			// Tolerate trailing whitespace before closing $ (e.g. "$K $") ONLY when the trimmed
			// inner content is unambiguously math (not prose/currency like "$5 and $").
			if s[j-1] == ' ' || s[j-1] == '\t' {
				trimmed := strings.TrimSpace(s[start:j])
				if !isUnambiguousSpacedInlineMath(trimmed) {
					return -1
				}
			}
			return j
		}
	}
	return -1
}

// isUnambiguousSpacedInlineMath reports whether a trimmed candidate from a $... $ span
// with edge whitespace is clearly a math expression rather than currency prose.
func isUnambiguousSpacedInlineMath(trimmed string) bool {
	if trimmed == "" || pureCurrencyRe.MatchString(trimmed) {
		return false
	}
	// Reject prose starting with a number followed by whitespace (e.g. "$5 and $").
	if trimmed[0] >= '0' && trimmed[0] <= '9' && strings.ContainsAny(trimmed, " \t") {
		return false
	}
	// Single math token without internal spaces (e.g. "K", "x_1", "\alpha", "p(x)").
	if !strings.ContainsAny(trimmed, " \t") {
		return true
	}
	// Multi-token spaced expression requires explicit math/LaTeX operators.
	return strings.ContainsAny(trimmed, `\^_=<>+-*/{}`)
}

// --- Typed AST for projection & Markdown serialization ---

type pmMark struct {
	Type  string          `json:"type"`
	Attrs map[string]any  `json:"attrs,omitempty"`
	Raw   json.RawMessage `json:"-"`
}

func (m *pmMark) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	// Fast path for common zero-attr built-in marks (avoids nested json.Unmarshal and bytes.Clone).
	switch string(trimmed) {
	case `{"type":"bold"}`:
		m.Type, m.Attrs, m.Raw = "bold", nil, nil
		return nil
	case `{"type":"italic"}`:
		m.Type, m.Attrs, m.Raw = "italic", nil, nil
		return nil
	case `{"type":"code"}`:
		m.Type, m.Attrs, m.Raw = "code", nil, nil
		return nil
	case `{"type":"strike"}`:
		m.Type, m.Attrs, m.Raw = "strike", nil, nil
		return nil
	case `{"type":"underline"}`:
		m.Type, m.Attrs, m.Raw = "underline", nil, nil
		return nil
	case `{"type":"highlight"}`:
		m.Type, m.Attrs, m.Raw = "highlight", nil, nil
		return nil
	}
	var tmp struct {
		Type  string         `json:"type"`
		Attrs map[string]any `json:"attrs,omitempty"`
	}
	if err := json.Unmarshal(trimmed, &tmp); err != nil {
		return err
	}
	m.Type = tmp.Type
	m.Attrs = tmp.Attrs
	// Only preserve Raw for unknown marks (the sole reader is wrapUnknownMarks).
	if tmp.Type != "" && !isBuiltInRenderedMark(tmp.Type) {
		m.Raw = bytes.Clone(trimmed)
	} else {
		m.Raw = nil
	}
	return nil
}

type pmNode struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Text    string         `json:"text,omitempty"`
	Marks   []pmMark       `json:"marks,omitempty"`
	Content []*pmNode      `json:"content,omitempty"`
}

// pmPlainNode mirrors pmNode without Marks so ExtractProjection, ExtractHeadings,
// and ExtractNoteLinks skip mark decoding completely with zero allocations.
type pmPlainNode struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Text    string         `json:"text,omitempty"`
	Content []*pmPlainNode `json:"content,omitempty"`
}

func unwrapOptionalJSONString(raw []byte) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	if trimmed[0] == '"' {
		var unwrapped string
		if err := json.Unmarshal(trimmed, &unwrapped); err != nil {
			return nil
		}
		trimmed = bytes.TrimSpace([]byte(unwrapped))
		if len(trimmed) == 0 || string(trimmed) == "null" {
			return nil
		}
	}
	return trimmed
}

func decodeNode(raw []byte) *pmNode {
	trimmed := unwrapOptionalJSONString(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var n pmNode
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return nil
	}
	return &n
}

func decodePlainNode(raw []byte) *pmPlainNode {
	trimmed := unwrapOptionalJSONString(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var n pmPlainNode
	if err := json.Unmarshal(trimmed, &n); err != nil {
		return nil
	}
	return &n
}

func normalizeSHA256(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return ExtractBlobSHA256(s)
}

func extractNodeMediaSHA256(attrs map[string]any) string {
	if attrs == nil {
		return ""
	}
	for _, k := range []string{"sha256", "src", "url"} {
		if sha := normalizeSHA256(attrs[k]); sha != "" {
			return sha
		}
	}
	return ""
}

func collectBlobs(node *pmPlainNode, cover *string, seen map[string]struct{}, out *[]string) {
	if node == nil {
		return
	}
	switch node.Type {
	case "moteImage":
		if sha := extractNodeMediaSHA256(node.Attrs); sha != "" {
			if *cover == "" {
				*cover = sha
			}
			if _, ok := seen[sha]; !ok {
				seen[sha] = struct{}{}
				*out = append(*out, sha)
			}
		}
		return
	case "moteAttachment":
		if sha := extractNodeMediaSHA256(node.Attrs); sha != "" {
			if _, ok := seen[sha]; !ok {
				seen[sha] = struct{}{}
				*out = append(*out, sha)
			}
		}
		return
	case "moteWhiteboard", "moteCollection":
		return
	case "htmlBlock":
		if raw, ok := node.Attrs["html"].(string); ok {
			for _, sha := range ExtractHTMLAssetHashes(raw) {
				if _, exists := seen[sha]; !exists {
					seen[sha] = struct{}{}
					*out = append(*out, sha)
				}
			}
		}
		return
	case "columnList", "column":
		// Recurse into multi-column containers below.
	}
	for _, child := range node.Content {
		collectBlobs(child, cover, seen, out)
	}
}

func collectBlockText(node *pmPlainNode, lines *[]string) {
	if node == nil {
		return
	}
	switch node.Type {
	case "columnList", "column":
		for _, child := range node.Content {
			collectBlockText(child, lines)
		}
		return
	case "moteImage":
		if caption, ok := node.Attrs["caption"].(string); ok {
			if t := strings.TrimSpace(caption); t != "" {
				*lines = append(*lines, t)
			}
		}
		return
	case "moteAttachment":
		if fn, ok := node.Attrs["filename"].(string); ok {
			if t := strings.TrimSpace(fn); t != "" {
				*lines = append(*lines, t)
			}
		}
		return
	case "moteWhiteboard", "moteCollection":
		if title, ok := node.Attrs["title"].(string); ok {
			if t := strings.TrimSpace(title); t != "" {
				*lines = append(*lines, t)
			}
		}
		return
	case "moteEmbed":
		target, _ := node.Attrs["target"].(string)
		target = strings.TrimSpace(target)
		heading, _ := node.Attrs["heading"].(string)
		heading = strings.TrimSpace(heading)
		if target != "" && heading != "" {
			*lines = append(*lines, target+"#"+heading)
		} else if target != "" {
			*lines = append(*lines, target)
		}
		return
	case "horizontalRule":
		return
	case "blockMath":
		if latex, ok := node.Attrs["latex"].(string); ok {
			if t := strings.TrimSpace(latex); t != "" {
				*lines = append(*lines, t)
			}
		}
		return
	case "htmlBlock":
		if raw, ok := node.Attrs["html"].(string); ok {
			if t := ExtractHTMLPlainText(raw); t != "" {
				*lines = append(*lines, t)
			}
		}
		return
	case "table":
		for _, row := range node.Content {
			var cells []string
			for _, cell := range row.Content {
				txt := strings.TrimSpace(multiSpaceRe.ReplaceAllString(extractPlainInline(cell), " "))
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
		txt := strings.TrimRightFunc(extractPlainInline(node), unicode.IsSpace)
		if strings.TrimSpace(txt) != "" {
			*lines = append(*lines, txt)
		}
		return
	}
	for _, child := range node.Content {
		collectBlockText(child, lines)
	}
}

func extractPlainInline(node *pmPlainNode) string {
	if node == nil {
		return ""
	}
	switch node.Type {
	case "text":
		return node.Text
	case "hardBreak":
		return "\n"
	case "inlineMath":
		if latex, ok := node.Attrs["latex"].(string); ok {
			return latex
		}
		return ""
	case "noteLink":
		if label, ok := node.Attrs["label"].(string); ok && label != "" {
			return label
		}
		if rawTarget, ok := node.Attrs["rawTarget"].(string); ok {
			return rawTarget
		}
		return ""
	}
	var b strings.Builder
	for _, child := range node.Content {
		b.WriteString(extractPlainInline(child))
	}
	return b.String()
}

// HeadingItem represents a single H1-H4 heading or toggleHeading extracted in document order.
type HeadingItem struct {
	Text  string `json:"text"`
	Level int    `json:"level"`
	Kind  string `json:"kind"` // "heading" | "toggleHeading"
}

// ExtractHeadings walks docJSON in document order (recursing through columnList/column,
// toggleHeadingContent, callout, blockquote, etc.) and returns all non-empty H1-H4 headings
// and Toggle H1-H4 headings.
func ExtractHeadings(docJSON []byte) []HeadingItem {
	doc := decodePlainNode(docJSON)
	if doc == nil {
		return []HeadingItem{}
	}
	out := make([]HeadingItem, 0)
	collectHeadings(doc, &out)
	return out
}

func collectHeadings(node *pmPlainNode, out *[]HeadingItem) {
	if node == nil || node.Type == "codeBlock" {
		return
	}
	switch node.Type {
	case "heading":
		level := extractHeadingLevel(node.Attrs, 1)
		if level >= 1 && level <= 4 {
			text := strings.TrimSpace(multiSpaceRe.ReplaceAllString(extractPlainInline(node), " "))
			if text != "" {
				*out = append(*out, HeadingItem{
					Text:  text,
					Level: level,
					Kind:  "heading",
				})
			}
		}
		return
	case "toggleHeading":
		level := extractHeadingLevel(node.Attrs, 2)
		if level >= 1 && level <= 4 {
			for _, child := range node.Content {
				if child != nil && child.Type == "toggleHeadingSummary" {
					text := strings.TrimSpace(multiSpaceRe.ReplaceAllString(extractPlainInline(child), " "))
					if text != "" {
						*out = append(*out, HeadingItem{
							Text:  text,
							Level: level,
							Kind:  "toggleHeading",
						})
					}
					break
				}
			}
		}
		for _, child := range node.Content {
			if child != nil && child.Type != "toggleHeadingSummary" {
				collectHeadings(child, out)
			}
		}
		return
	}
	for _, child := range node.Content {
		collectHeadings(child, out)
	}
}

func extractHeadingLevel(attrs map[string]any, fallback int) int {
	if attrs == nil {
		return fallback
	}
	switch v := attrs["level"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return fallback
}

// TemplateReplacer expands natural @-mention date/time tokens (@Today, @Tomorrow,
// @Yesterday, @Now, @Time, @Weekday, @Date, @Datetime) with email and word-boundary
// protection, while retaining backward compatibility with legacy {{date}} placeholders.
type TemplateReplacer struct {
	now    time.Time
	legacy *strings.Replacer
}

// StringReplacer is implemented by both *TemplateReplacer and *strings.Replacer.
type StringReplacer interface {
	Replace(s string) string
}

// TemplateVariableReplacer builds the standard @Today / @Now / @Time / @Weekday replacer
// (also expanding @Tomorrow, @Yesterday, @Date, @Datetime, and legacy {{...}} tokens).
func TemplateVariableReplacer(now time.Time) *TemplateReplacer {
	weekdays := [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	return &TemplateReplacer{
		now: now,
		legacy: strings.NewReplacer(
			"{{date}}", now.Format("2006-01-02"),
			"{{time}}", now.Format("15:04"),
			"{{datetime}}", now.Format("2006-01-02 15:04"),
			"{{weekday}}", weekdays[now.Weekday()],
		),
	}
}

var templateMentionTokens = []string{
	"yesterday",
	"tomorrow",
	"datetime",
	"weekday",
	"today",
	"date",
	"time",
	"now",
}

func isTemplateEmailBeforeChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-'
}

func isTemplateWordAfterChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// FindTemplateMentionByteRanges returns sorted non-overlapping [start, end) UTF-8 byte ranges
// of natural @-mention date/time tokens (@Today, @Now, @Time, @Weekday, @Tomorrow, @Yesterday,
// @Date, @Datetime; case-insensitive) matching TemplateReplacer's exact email-safe and
// word-boundary rules.
func FindTemplateMentionByteRanges(s string) [][2]int {
	if s == "" || !strings.ContainsRune(s, '@') {
		return nil
	}
	var out [][2]int
	for i := 0; i < len(s); i++ {
		if s[i] != '@' {
			continue
		}
		if i > 0 && isTemplateEmailBeforeChar(s[i-1]) {
			continue
		}
		rest := s[i+1:]
		for _, tok := range templateMentionTokens {
			n := len(tok)
			if len(rest) < n || !strings.EqualFold(rest[:n], tok) {
				continue
			}
			if len(rest) > n && isTemplateWordAfterChar(rest[n]) {
				continue
			}
			out = append(out, [2]int{i, i + 1 + n})
			i += n // loop i++ advances past matched token
			break
		}
	}
	return out
}

// Replace substitutes natural @-mention date/time variables (email-safe and word-boundary-safe)
// as well as legacy {{date}}/{{time}}/{{datetime}}/{{weekday}} placeholders.
func (r *TemplateReplacer) Replace(s string) string {
	if r == nil || s == "" {
		return s
	}
	out := s
	if strings.ContainsRune(out, '@') {
		weekdays := [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
		type tokenRule struct {
			name string // lowercase ASCII after '@'
			val  string
		}
		rules := []tokenRule{
			{"yesterday", r.now.AddDate(0, 0, -1).Format("2006-01-02")},
			{"tomorrow", r.now.AddDate(0, 0, 1).Format("2006-01-02")},
			{"datetime", r.now.Format("2006-01-02 15:04")},
			{"weekday", weekdays[r.now.Weekday()]},
			{"today", r.now.Format("2006-01-02")},
			{"date", r.now.Format("2006-01-02")},
			{"time", r.now.Format("15:04")},
			{"now", r.now.Format("2006-01-02 15:04")},
		}
		var b strings.Builder
		b.Grow(len(out))
		last := 0
		for i := 0; i < len(out); i++ {
			if out[i] != '@' {
				continue
			}
			if i > 0 && isTemplateEmailBeforeChar(out[i-1]) {
				continue
			}
			rest := out[i+1:]
			matched := false
			for _, rule := range rules {
				n := len(rule.name)
				if len(rest) < n || !strings.EqualFold(rest[:n], rule.name) {
					continue
				}
				if len(rest) > n && isTemplateWordAfterChar(rest[n]) {
					continue
				}
				b.WriteString(out[last:i])
				b.WriteString(rule.val)
				i += n // loop i++ advances past matched token
				last = i + 1
				matched = true
				break
			}
			_ = matched
		}
		if last > 0 {
			b.WriteString(out[last:])
			out = b.String()
		}
	}
	if r.legacy != nil && strings.Contains(out, "{{") {
		out = r.legacy.Replace(out)
	}
	return out
}

// ApplyTemplateVariables recursively substitutes @Today, @Now, @Time, @Weekday (and legacy {{...}})
// throughout docJSON (including inside columnList/column, callout, toggleHeading, tables, noteLink attrs, and captions).
func ApplyTemplateVariables(docJSON []byte, now time.Time) ([]byte, error) {
	return ApplyTemplateReplacer(docJSON, TemplateVariableReplacer(now))
}

// ApplyTemplateReplacer recursively applies replacer across all text, noteLink, and caption nodes in docJSON.
func ApplyTemplateReplacer(docJSON []byte, replacer StringReplacer) ([]byte, error) {
	if replacer == nil {
		return NormalizeDocJSON(docJSON)
	}
	root, err := decodeNormalizedDocMap(docJSON)
	if err != nil {
		return nil, err
	}
	walkApplyTemplateVars(root, replacer)
	return json.Marshal(root)
}

func walkApplyTemplateVars(v any, replacer StringReplacer) {
	switch node := v.(type) {
	case map[string]any:
		t, _ := node["type"].(string)
		switch t {
		case "text":
			if txt, ok := node["text"].(string); ok {
				node["text"] = replacer.Replace(txt)
			}
		case "noteLink":
			if attrs, ok := node["attrs"].(map[string]any); ok {
				for _, key := range []string{"label", "rawTarget", "heading"} {
					if s, ok := attrs[key].(string); ok && s != "" {
						attrs[key] = replacer.Replace(s)
					}
				}
			}
		case "moteImage":
			if attrs, ok := node["attrs"].(map[string]any); ok {
				if s, ok := attrs["caption"].(string); ok && s != "" {
					attrs["caption"] = replacer.Replace(s)
				}
			}
		case "moteEmbed":
			if attrs, ok := node["attrs"].(map[string]any); ok {
				for _, key := range []string{"target", "heading"} {
					if s, ok := attrs[key].(string); ok && s != "" {
						attrs[key] = replacer.Replace(s)
					}
				}
			}
			return
		case "moteWhiteboard", "moteCollection", "htmlBlock":
			return
		}
		if content, ok := node["content"].([]any); ok {
			for _, child := range content {
				walkApplyTemplateVars(child, replacer)
			}
		}
	case []any:
		for _, child := range node {
			walkApplyTemplateVars(child, replacer)
		}
	}
}

// ExtractedNoteLink represents a noteLink node extracted from a Tiptap ProseMirror JSON document.
type ExtractedNoteLink struct {
	TargetID  string
	Label     string
	Heading   string
	RawTarget string
	Context   string
}

const maxLinkContextRunes = 160

// ExtractNoteLinks walks a Tiptap ProseMirror JSON document and returns all noteLink and
// moteEmbed nodes in document order (deduplicated by target and heading) along with an
// enclosing paragraph/block plain-text context snippet (<=160 runes).
func ExtractNoteLinks(docJSON []byte) []ExtractedNoteLink {
	if !bytes.Contains(docJSON, []byte("noteLink")) &&
		!bytes.Contains(docJSON, []byte("moteEmbed")) &&
		!bytes.Contains(docJSON, []byte(`\u`)) {
		return nil
	}
	doc := decodePlainNode(docJSON)
	if doc == nil {
		return nil
	}
	var out []ExtractedNoteLink
	collectNoteLinks(doc, nil, &out)
	return out
}

func isLinkContextBlock(nodeType string) bool {
	switch nodeType {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary", "tableCell", "tableHeader":
		return true
	default:
		return false
	}
}

type lazyPlainBlockText struct {
	node  *pmPlainNode
	text  string
	ready bool
}

func (l *lazyPlainBlockText) get() string {
	if l == nil || l.node == nil {
		return ""
	}
	if !l.ready {
		l.text = extractPlainInline(l.node)
		l.ready = true
	}
	return l.text
}

func collectNoteLinks(node *pmPlainNode, ctx *lazyPlainBlockText, out *[]ExtractedNoteLink) {
	if node == nil || node.Type == "codeBlock" {
		return
	}
	if isLinkContextBlock(node.Type) {
		local := lazyPlainBlockText{node: node}
		ctx = &local
	}
	switch node.Type {
	case "noteLink":
		link := noteLinkFromAttrs(node.Attrs, ctx.get())
		appendDedupedExtractedNoteLink(out, link, true)
		return
	case "moteEmbed":
		if link, ok := moteEmbedFromAttrs(node.Attrs, ctx.get()); ok {
			appendDedupedExtractedNoteLink(out, link, false)
		}
		return
	}
	for _, child := range node.Content {
		collectNoteLinks(child, ctx, out)
	}
}

func isUUIDLikeString(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

func moteEmbedFromAttrs(attrs map[string]any, blockText string) (ExtractedNoteLink, bool) {
	if len(attrs) == 0 {
		return ExtractedNoteLink{}, false
	}
	targetID, _ := attrs["targetId"].(string)
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		if noteID, ok := attrs["noteId"].(string); ok {
			targetID = strings.TrimSpace(noteID)
		}
	}

	rawTarget, _ := attrs["target"].(string)
	rawTarget = strings.TrimSpace(rawTarget)

	idAttr, _ := attrs["id"].(string)
	idAttr = strings.TrimSpace(idAttr)
	if strings.HasPrefix(idAttr, "blk_") {
		idAttr = ""
	}

	if rawTarget == "" && idAttr != "" {
		rawTarget = idAttr
		if targetID == "" && isUUIDLikeString(idAttr) {
			targetID = idAttr
		}
	} else if rawTarget != "" && idAttr != "" && targetID == "" && idAttr != rawTarget {
		targetID = idAttr
	}

	heading, _ := attrs["heading"].(string)
	heading = strings.TrimSpace(heading)
	blockID, _ := attrs["blockId"].(string)
	blockID = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(blockID), "^"))

	if heading == "" && blockID == "" && strings.Contains(rawTarget, "#") {
		if hashIdx := strings.IndexByte(rawTarget, '#'); hashIdx >= 0 {
			left := strings.TrimSpace(rawTarget[:hashIdx])
			frag := strings.TrimSpace(rawTarget[hashIdx+1:])
			if left != "" {
				rawTarget = left
				if strings.HasPrefix(frag, "^") {
					blockID = strings.TrimSpace(frag[1:])
				} else {
					heading = frag
				}
			}
		}
	}

	if rawTarget == "" && targetID != "" {
		rawTarget = targetID
	}
	if rawTarget == "" && targetID == "" {
		return ExtractedNoteLink{}, false
	}

	if targetID == "" && isUUIDLikeString(rawTarget) {
		targetID = rawTarget
	}

	label, _ := attrs["label"].(string)
	label = strings.TrimSpace(label)
	if label == "" {
		label = rawTarget
	}

	ctxSource := strings.TrimSpace(blockText)
	if ctxSource == "" {
		switch {
		case blockID != "" && rawTarget != "":
			ctxSource = rawTarget + "#^" + blockID
		case heading != "" && rawTarget != "":
			ctxSource = rawTarget + "#" + heading
		default:
			ctxSource = label
		}
	}

	return ExtractedNoteLink{
		TargetID:  targetID,
		Label:     label,
		Heading:   heading,
		RawTarget: rawTarget,
		Context:   buildLinkContext(ctxSource, label, maxLinkContextRunes),
	}, true
}

func extractedLinkRawRef(l ExtractedNoteLink) string {
	if r := strings.TrimSpace(l.RawTarget); r != "" {
		return strings.ToLower(r)
	}
	return strings.ToLower(strings.TrimSpace(l.Label))
}

func appendDedupedExtractedNoteLink(out *[]ExtractedNoteLink, link ExtractedNoteLink, hasInlineContext bool) {
	tid := strings.TrimSpace(link.TargetID)
	rawRef := extractedLinkRawRef(link)
	if tid == "" && rawRef == "" {
		return
	}
	heading := strings.TrimSpace(link.Heading)
	existing := *out
	for i := range existing {
		cur := &existing[i]
		if !strings.EqualFold(strings.TrimSpace(cur.Heading), heading) {
			continue
		}
		curTID := strings.TrimSpace(cur.TargetID)
		if tid != "" && curTID != "" {
			if tid != curTID {
				continue
			}
		} else {
			curRaw := extractedLinkRawRef(*cur)
			if rawRef == "" || curRaw == "" || rawRef != curRaw {
				continue
			}
		}
		if curTID == "" && tid != "" {
			cur.TargetID = tid
		}
		if hasInlineContext && strings.TrimSpace(link.Context) != "" &&
			(cur.Context == "" || cur.Context == cur.Label || cur.Context == cur.RawTarget) {
			cur.Context = link.Context
		}
		return
	}
	*out = append(*out, link)
}

func noteLinkFromAttrs(attrs map[string]any, blockText string) ExtractedNoteLink {
	targetID, _ := attrs["targetId"].(string)
	targetID = strings.TrimSpace(targetID)
	label, _ := attrs["label"].(string)
	label = strings.TrimSpace(label)
	heading, _ := attrs["heading"].(string)
	heading = strings.TrimSpace(heading)
	rawTarget, _ := attrs["rawTarget"].(string)
	rawTarget = strings.TrimSpace(rawTarget)
	if rawTarget == "" {
		rawTarget = label
	}
	if label == "" {
		label = rawTarget
	}
	ctxSource := blockText
	if strings.TrimSpace(ctxSource) == "" {
		ctxSource = label
	}
	return ExtractedNoteLink{
		TargetID:  targetID,
		Label:     label,
		Heading:   heading,
		RawTarget: rawTarget,
		Context:   buildLinkContext(ctxSource, label, maxLinkContextRunes),
	}
}

func buildLinkContext(blockText, label string, maxRunes int) string {
	collapsed := strings.TrimSpace(multiSpaceRe.ReplaceAllString(blockText, " "))
	if collapsed == "" {
		return ""
	}
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	if label != "" {
		lowerCollapsed := strings.ToLower(collapsed)
		lowerLabel := strings.ToLower(label)
		if byteIdx := strings.Index(lowerCollapsed, lowerLabel); byteIdx >= 0 {
			runePos := len([]rune(collapsed[:byteIdx]))
			if runePos > maxRunes-40 {
				start := max(0, runePos-50)
				avail := maxRunes
				prefix := ""
				if start > 0 {
					prefix = "…"
					avail--
				}
				end := start + avail
				suffix := ""
				if end < len(runes) {
					end--
					suffix = "…"
				} else {
					end = len(runes)
				}
				return prefix + string(runes[start:end]) + suffix
			}
		}
	}
	return string(runes[:maxRunes-1]) + "…"
}

// ResolveNoteLinks walks docJSON losslessly, invoking resolver for every noteLink node.
// When resolver returns (newTargetID, true) and newTargetID differs from the node's current targetId,
// attrs.targetId is updated in-place and changed is returned as true.
func ResolveNoteLinks(docJSON []byte, resolver func(link ExtractedNoteLink) (targetID string, update bool)) (updatedJSON []byte, links []ExtractedNoteLink, changed bool, err error) {
	trimmed := bytes.TrimSpace(docJSON)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return EmptyDocBytes(), nil, false, nil
	}
	var (
		norm []byte
		root map[string]any
	)
	// Fast path: canonical doc JSON is already validated (root type == "doc", top-level "content"
	// present, valid JSON, no non-canonical \u escapes such as \u006eoteLink).
	if isCanonicalDocJSON(trimmed) {
		if !bytes.Contains(trimmed, []byte(`"noteLink"`)) && !bytes.Contains(trimmed, []byte(`"moteEmbed"`)) {
			return bytes.Clone(trimmed), nil, false, nil
		}
		if err := json.Unmarshal(trimmed, &root); err != nil {
			return nil, nil, false, fmt.Errorf("invalid content_json object: %w", err)
		}
		norm = bytes.Clone(trimmed)
	} else {
		norm, err = NormalizeDocJSON(trimmed)
		if err != nil {
			return nil, nil, false, err
		}
		if !bytes.Contains(norm, []byte(`"noteLink"`)) && !bytes.Contains(norm, []byte(`"moteEmbed"`)) {
			return norm, nil, false, nil
		}
		if err := json.Unmarshal(norm, &root); err != nil {
			return nil, nil, false, err
		}
	}

	walkResolveNoteLinks(root, nil, resolver, &links, &changed)
	if !changed {
		return norm, links, false, nil
	}
	out, err := json.Marshal(root)
	if err != nil {
		return nil, nil, false, err
	}
	return out, links, true, nil
}

type lazyRawBlockText struct {
	node  map[string]any
	text  string
	ready bool
}

func (l *lazyRawBlockText) get() string {
	if l == nil || l.node == nil {
		return ""
	}
	if !l.ready {
		l.text = extractRawNodePlainText(l.node)
		l.ready = true
	}
	return l.text
}

func walkResolveNoteLinks(node map[string]any, ctx *lazyRawBlockText, resolver func(ExtractedNoteLink) (string, bool), out *[]ExtractedNoteLink, changed *bool) {
	if node == nil {
		return
	}
	nodeType, _ := node["type"].(string)
	if nodeType == "codeBlock" {
		return
	}
	if isLinkContextBlock(nodeType) {
		local := lazyRawBlockText{node: node}
		ctx = &local
	}
	switch nodeType {
	case "noteLink":
		attrs, _ := node["attrs"].(map[string]any)
		if attrs == nil {
			attrs = map[string]any{}
			node["attrs"] = attrs
		}
		link := noteLinkFromAttrs(attrs, ctx.get())
		if resolver != nil {
			if newID, update := resolver(link); update {
				newID = strings.TrimSpace(newID)
				if newID != link.TargetID {
					if newID == "" {
						attrs["targetId"] = nil
					} else {
						attrs["targetId"] = newID
					}
					*changed = true
				}
				link.TargetID = newID
			}
		}
		appendDedupedExtractedNoteLink(out, link, true)
		return
	case "moteEmbed":
		attrs, _ := node["attrs"].(map[string]any)
		link, ok := moteEmbedFromAttrs(attrs, ctx.get())
		if !ok {
			return
		}
		if resolver != nil {
			if newID, update := resolver(link); update {
				newID = strings.TrimSpace(newID)
				curAttrID, _ := attrs["targetId"].(string)
				curAttrID = strings.TrimSpace(curAttrID)
				if newID != curAttrID {
					if attrs == nil {
						attrs = map[string]any{}
						node["attrs"] = attrs
					}
					if newID == "" {
						delete(attrs, "targetId")
					} else {
						attrs["targetId"] = newID
					}
					*changed = true
				}
				link.TargetID = newID
			}
		}
		appendDedupedExtractedNoteLink(out, link, false)
		return
	}
	children, _ := node["content"].([]any)
	for _, rawChild := range children {
		if childMap, ok := rawChild.(map[string]any); ok {
			walkResolveNoteLinks(childMap, ctx, resolver, out, changed)
		}
	}
}

func extractRawNodePlainText(node map[string]any) string {
	if node == nil {
		return ""
	}
	nodeType, _ := node["type"].(string)
	switch nodeType {
	case "text":
		s, _ := node["text"].(string)
		return s
	case "hardBreak":
		return "\n"
	case "inlineMath":
		attrs, _ := node["attrs"].(map[string]any)
		s, _ := attrs["latex"].(string)
		return s
	case "noteLink":
		attrs, _ := node["attrs"].(map[string]any)
		if label, ok := attrs["label"].(string); ok && label != "" {
			return label
		}
		if rawTarget, ok := attrs["rawTarget"].(string); ok {
			return rawTarget
		}
		return ""
	}
	children, _ := node["content"].([]any)
	var b strings.Builder
	for _, rawChild := range children {
		if childMap, ok := rawChild.(map[string]any); ok {
			b.WriteString(extractRawNodePlainText(childMap))
		}
	}
	return b.String()
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

// --- Tiptap JSON -> Markdown serializer ---

func serializeBlocks(nodes []*pmNode, assetURL func(sha string) string) string {
	var blocks []string
	for _, n := range nodes {
		rendered := serializeBlock(n, "", assetURL)
		if len(rendered) > 0 {
			blocks = append(blocks, rendered)
		}
	}
	return strings.TrimSpace(strings.Join(blocks, "\n\n"))
}

func serializeBlock(node *pmNode, indent string, assetURL func(sha string) string) string {
	if node == nil {
		return ""
	}
	switch node.Type {
	case "columnList":
		return serializeColumnList(node, assetURL)
	case "column":
		return serializeBlocks(node.Content, assetURL)
	case "paragraph":
		return serializeInline(node.Content)
	case "heading":
		level := 1
		if v, ok := node.Attrs["level"].(float64); ok && v >= 1 && v <= 6 {
			level = int(v)
		}
		return strings.Repeat("#", level) + " " + serializeInline(node.Content)
	case "toggleHeading", "toggleBlock":
		return serializeToggleNode(node, assetURL)
	case "toggleHeadingSummary", "toggleBlockSummary":
		return serializeInline(node.Content)
	case "toggleHeadingContent", "toggleBlockContent":
		return serializeBlocks(node.Content, assetURL)
	case "blockMath":
		latex, _ := node.Attrs["latex"].(string)
		latex = strings.TrimSpace(latex)
		if latex == "" {
			return ""
		}
		return "$$\n" + latex + "\n$$"
	case "bulletList", "orderedList", "taskList":
		return serializeList(node, indent, assetURL)
	case "blockquote":
		inner := serializeBlocks(node.Content, assetURL)
		if inner == "" {
			return ">"
		}
		lines := strings.Split(inner, "\n")
		for i, l := range lines {
			if l != "" {
				lines[i] = "> " + l
			} else {
				lines[i] = ">"
			}
		}
		return strings.Join(lines, "\n")
	case "callout":
		variant, _ := node.Attrs["variant"].(string)
		if variant == "" {
			variant = "info"
		}
		emoji, _ := node.Attrs["emoji"].(string)
		hue, _ := node.Attrs["hue"].(string)
		tag, ok := calloutGFMTags[variant]
		if !ok {
			tag = "INFO"
		}
		header := "> [!" + tag + "]"
		if emoji != "" {
			header += " " + emoji
		}
		if strings.TrimSpace(hue) != "" {
			header += " <!-- hue:" + strings.TrimSpace(hue) + " -->"
		}
		inner := serializeBlocks(node.Content, assetURL)
		if inner == "" {
			return header
		}
		lines := []string{header}
		for _, l := range strings.Split(inner, "\n") {
			if l != "" {
				lines = append(lines, "> "+l)
			} else {
				lines = append(lines, ">")
			}
		}
		return strings.Join(lines, "\n")
	case "codeBlock":
		lang, _ := node.Attrs["language"].(string)
		if lang == "plaintext" {
			lang = ""
		}
		var code strings.Builder
		for _, c := range node.Content {
			code.WriteString(c.Text)
		}
		rawCode := code.String()
		maxTicks := 2
		for _, run := range fenceRunRe.FindAllString(rawCode, -1) {
			if len(run) > maxTicks {
				maxTicks = len(run)
			}
		}
		fence := strings.Repeat("`", max(3, maxTicks+1))
		return fence + lang + "\n" + rawCode + "\n" + fence
	case "table":
		return serializeTable(node)
	case "horizontalRule":
		return "---"
	case "moteImage":
		sha := normalizeSHA256(node.Attrs["sha256"])
		if sha == "" {
			return ""
		}
		caption, _ := node.Attrs["caption"].(string)
		alt := strings.NewReplacer("[", `\[`, "]", `\]`).Replace(caption)
		return fmt.Sprintf("![%s](%s)", alt, assetURL(sha))
	case "moteAttachment":
		sha := normalizeSHA256(node.Attrs["sha256"])
		filename, _ := node.Attrs["filename"].(string)
		if filename == "" {
			if sha != "" {
				filename = sha
			} else {
				filename = "attachment"
			}
		}
		safeLabel := strings.NewReplacer("[", `\[`, "]", `\]`).Replace(filename)
		if sha == "" {
			return safeLabel
		}
		return fmt.Sprintf("[%s](%s)", safeLabel, assetURL(sha))
	case "moteWhiteboard":
		return serializeMoteWhiteboard(node)
	case "moteCollection":
		return serializeMoteCollection(node)
	case "moteEmbed":
		return serializeMoteEmbed(node)
	case "htmlBlock":
		return serializeMoteHTMLBlock(node)
	default:
		if len(node.Content) > 0 {
			return serializeBlocks(node.Content, assetURL)
		}
		return ""
	}
}

func serializeList(node *pmNode, indent string, assetURL func(sha string) string) string {
	var lines []string
	switch node.Type {
	case "bulletList":
		for _, item := range node.Content {
			lines = append(lines, serializeListItem(item, "- ", indent, assetURL))
		}
	case "orderedList":
		start := 1
		if v, ok := node.Attrs["start"].(float64); ok && v >= 1 {
			start = int(v)
		}
		for idx, item := range node.Content {
			lines = append(lines, serializeListItem(item, fmt.Sprintf("%d. ", start+idx), indent, assetURL))
		}
	case "taskList":
		for _, item := range node.Content {
			checked := false
			if b, ok := item.Attrs["checked"].(bool); ok {
				checked = b
			} else if s, ok := item.Attrs["checked"].(string); ok {
				checked = s == "true"
			}
			box := "- [ ] "
			if checked {
				box = "- [x] "
			}
			lines = append(lines, serializeListItem(item, box, indent, assetURL))
		}
	}
	return strings.Join(lines, "\n")
}

func serializeListItem(item *pmNode, prefix, indent string, assetURL func(sha string) string) string {
	if len(item.Content) == 0 {
		return indent + prefix
	}
	childIndent := indent + "  "
	var parts []string
	for idx, child := range item.Content {
		if idx == 0 && child.Type == "paragraph" {
			parts = append(parts, indent+prefix+serializeInline(child.Content))
		} else if child.Type == "bulletList" || child.Type == "orderedList" || child.Type == "taskList" {
			parts = append(parts, serializeList(child, childIndent, assetURL))
		} else {
			rendered := serializeBlock(child, childIndent, assetURL)
			if rendered == "" {
				continue
			}
			if idx == 0 {
				parts = append(parts, indent+prefix+strings.TrimLeft(rendered, " "))
			} else {
				subLines := strings.Split(rendered, "\n")
				for i, sl := range subLines {
					if sl != "" {
						subLines[i] = childIndent + sl
					}
				}
				parts = append(parts, strings.Join(subLines, "\n"))
			}
		}
	}
	return strings.Join(parts, "\n")
}

func serializeTable(node *pmNode) string {
	if len(node.Content) == 0 {
		return ""
	}
	var matrix [][]string
	maxCols := 0
	for _, row := range node.Content {
		var cells []string
		for _, cell := range row.Content {
			var parts []string
			for _, child := range cell.Content {
				parts = append(parts, serializeInline(child.Content))
			}
			txt := strings.TrimSpace(strings.Join(parts, " "))
			txt = strings.ReplaceAll(txt, "|", `\|`)
			txt = strings.ReplaceAll(txt, "\r\n", "<br>")
			txt = strings.ReplaceAll(txt, "\n", "<br>")
			cells = append(cells, txt)
		}
		if len(cells) > maxCols {
			maxCols = len(cells)
		}
		matrix = append(matrix, cells)
	}
	if maxCols == 0 {
		return ""
	}
	for i := range matrix {
		for len(matrix[i]) < maxCols {
			matrix[i] = append(matrix[i], "")
		}
	}
	sep := make([]string, maxCols)
	for i := range sep {
		sep[i] = "---"
	}
	lines := []string{
		"| " + strings.Join(matrix[0], " | ") + " |",
		"| " + strings.Join(sep, " | ") + " |",
	}
	for _, r := range matrix[1:] {
		lines = append(lines, "| "+strings.Join(r, " | ")+" |")
	}
	return strings.Join(lines, "\n")
}

func serializeInline(nodes []*pmNode) string {
	var b strings.Builder
	for _, n := range nodes {
		switch n.Type {
		case "text":
			b.WriteString(applyMarks(n.Text, n.Marks))
		case "hardBreak":
			b.WriteString("  \n")
		case "inlineMath":
			if latex, ok := n.Attrs["latex"].(string); ok {
				if trimmed := strings.TrimSpace(latex); trimmed != "" {
					b.WriteString("$")
					b.WriteString(trimmed)
					b.WriteString("$")
				}
			}
		case "noteLink":
			b.WriteString(serializeNoteLinkInline(n))
		default:
			if len(n.Content) > 0 {
				b.WriteString(serializeInline(n.Content))
			}
		}
	}
	return b.String()
}

func applyMarks(raw string, marks []pmMark) string {
	if len(marks) == 0 {
		return raw
	}
	out := raw
	for _, m := range marks {
		if m.Type == "code" {
			out = wrapInlineCode(out)
			break
		}
	}
	for _, m := range marks {
		switch m.Type {
		case "code", "textStyle":
			// code already applied above; textStyle (color/font metadata) passes through safely without corrupting Markdown
		case "bold":
			out = wrapKeepingEdgeSpaces(out, "**")
		case "italic":
			out = wrapKeepingEdgeSpaces(out, "*")
		case "strike":
			out = wrapKeepingEdgeSpaces(out, "~~")
		case "underline":
			out = "<u>" + out + "</u>"
		case "highlight":
			out = wrapKeepingEdgeSpaces(out, "==")
		case "link":
			if href, ok := m.Attrs["href"].(string); ok && href != "" {
				out = fmt.Sprintf("[%s](%s)", out, href)
			}
		}
	}
	return wrapUnknownMarks(out, marks)
}

func wrapInlineCode(s string) string {
	maxRun := 0
	for _, run := range backtickRunRe.FindAllString(s, -1) {
		if len(run) > maxRun {
			maxRun = len(run)
		}
	}
	fence := strings.Repeat("`", maxRun+1)
	needsPad := strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") ||
		(strings.HasPrefix(s, " ") && strings.HasSuffix(s, " ") && strings.TrimSpace(s) != "")
	if needsPad {
		return fence + " " + s + " " + fence
	}
	return fence + s + fence
}

func wrapKeepingEdgeSpaces(s, marker string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	leadEnd := 0
	for leadEnd < len(s) {
		r, size := utf8.DecodeRuneInString(s[leadEnd:])
		if !unicode.IsSpace(r) {
			break
		}
		leadEnd += size
	}
	trailStart := len(s)
	for trailStart > leadEnd {
		r, size := utf8.DecodeLastRuneInString(s[:trailStart])
		if !unicode.IsSpace(r) {
			break
		}
		trailStart -= size
	}
	return s[:leadEnd] + marker + s[leadEnd:trailStart] + marker + s[trailStart:]
}

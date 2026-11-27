package tiptap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	sha256Re       = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	orderedItemRe  = regexp.MustCompile(`^(\d+)\.\s+(.*)$`)
	hrRe           = regexp.MustCompile(`^(\*{3,}|-{3,}|_{3,})$`)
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
}

var calloutGFMTags = map[string]string{
	"info": "NOTE",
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
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return EmptyDocBytes(), nil
	}
	// If the caller sent a JSON-encoded string, unwrap it first.
	if trimmed[0] == '"' {
		var unwrapped string
		if err := json.Unmarshal(trimmed, &unwrapped); err != nil {
			return nil, fmt.Errorf("invalid content_json string: %w", err)
		}
		trimmed = bytes.TrimSpace([]byte(unwrapped))
		if len(trimmed) == 0 {
			return EmptyDocBytes(), nil
		}
	}
	var doc map[string]any
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return nil, fmt.Errorf("invalid content_json object: %w", err)
	}
	if doc == nil {
		return EmptyDocBytes(), nil
	}
	if t, _ := doc["type"].(string); t != "doc" {
		return nil, fmt.Errorf("content_json root type must be \"doc\", got %q", t)
	}
	if _, hasContent := doc["content"]; !hasContent {
		doc["content"] = []any{map[string]any{"type": "paragraph"}}
	}
	return json.Marshal(doc)
}

// MarkdownToDoc converts plain text or Markdown into standard Tiptap ProseMirror JSON.
// Supports paragraphs, H1-H4 headings, Notion-style toggle headings (># .. >####),
// bullet/ordered/task lists, blockquotes, horizontal rules, fenced code blocks
// (with language alias normalization including mermaid), block/inline math ($$...$$, $...$),
// and common inline marks (bold, italic, strike, inline code, links).
func MarkdownToDoc(text string) map[string]any {
	blocks := parseMarkdownBlocks(text)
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
	raw, err := json.Marshal(MarkdownToDoc(text))
	if err != nil {
		return EmptyDocBytes()
	}
	return raw
}

// AppendBlocks losslessly appends parsed Markdown/plain-text blocks to the end of an existing Tiptap JSON doc.
func AppendBlocks(docJSON []byte, text string) ([]byte, error) {
	newBlocks := parseMarkdownBlocks(text)
	var doc map[string]any
	trimmed := bytes.TrimSpace(docJSON)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		doc = EmptyDoc()
	} else {
		norm, err := NormalizeDocJSON(trimmed)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(norm, &doc); err != nil {
			return nil, err
		}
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
	doc := decodeNode(docJSON)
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

func buildExcerpt(plainText string, maxRunes int) string {
	if plainText == "" {
		return ""
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(plainText, "\r\n", "\n"), "\r", "\n")
	rawLines := strings.Split(normalized, "\n")
	cleaned := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		line = strings.TrimSpace(horizSpaceRe.ReplaceAllString(line, " "))
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	return truncateRunes(strings.Join(cleaned, "\n"), maxRunes)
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

		// Fenced code block: ```lang
		if strings.HasPrefix(trimmed, "```") {
			fenceLen := countLeadingChar(trimmed, '`')
			lang := NormalizeCodeLanguage(strings.TrimSpace(trimmed[fenceLen:]))
			i++
			var codeLines []string
			for i < len(lines) {
				closeTrimmed := strings.TrimSpace(lines[i])
				if strings.HasPrefix(closeTrimmed, strings.Repeat("`", fenceLen)) &&
					strings.Trim(closeTrimmed, "`") == "" {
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

		// Notion-style toggle heading: ># / >## / >### / >#### (checked before generic blockquote)
		if level, summaryText, ok := parseToggleHeadingLine(trimmed); ok {
			i++
			var bodyLines []string
			for i < len(lines) {
				nextLine := lines[i]
				if strings.HasPrefix(nextLine, "  ") {
					bodyLines = append(bodyLines, nextLine[2:])
					i++
					continue
				}
				if strings.HasPrefix(nextLine, "\t") {
					bodyLines = append(bodyLines, nextLine[1:])
					i++
					continue
				}
				if strings.TrimSpace(nextLine) == "" && i+1 < len(lines) &&
					(strings.HasPrefix(lines[i+1], "  ") || strings.HasPrefix(lines[i+1], "\t")) {
					bodyLines = append(bodyLines, "")
					i++
					continue
				}
				break
			}
			bodyBlocks := parseMarkdownBlocks(strings.Join(bodyLines, "\n"))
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

		// Blockquote: group consecutive lines starting with >
		if strings.HasPrefix(trimmed, ">") {
			var quoteParas []any
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if !strings.HasPrefix(t, ">") {
					break
				}
				if _, _, isToggle := parseToggleHeadingLine(t); isToggle {
					break
				}
				body := strings.TrimPrefix(t, ">")
				body = strings.TrimPrefix(body, " ")
				quoteParas = append(quoteParas, makeParagraphNode(body))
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

		// Plain paragraph (each non-empty line is a paragraph to preserve quick-capture line breaks)
		blocks = append(blocks, makeParagraphNode(line))
		i++
	}
	return blocks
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

// parseInlineNodes parses basic inline Markdown (`code`, **bold**, ~~strike~~, *italic*, [label](url))
// into Tiptap text nodes while preserving plain text unchanged when no complete delimiters match.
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
		// Inline code: `...`
		if s[i] == '`' {
			end := strings.IndexByte(s[i+1:], '`')
			if end > 0 {
				flushPlain()
				nodes = append(nodes, map[string]any{
					"type":  "text",
					"text":  s[i+1 : i+1+end],
					"marks": []any{map[string]any{"type": "code"}},
				})
				i += end + 2
				continue
			}
		}

		// Inline math: $...$ (must be closed, no edge spaces, not $$ and not currency like $100 / $100-$200)
		if s[i] == '$' && (i == 0 || (s[i-1] != '\\' && !isASCIIDigit(s[i-1]))) &&
			i+1 < n && s[i+1] != '$' && s[i+1] != ' ' && s[i+1] != '\t' {
			if closeIdx := findInlineMathClose(s, i+1); closeIdx > i+1 {
				inner := s[i+1 : closeIdx]
				if !pureCurrencyRe.MatchString(inner) {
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

		// Link: [label](url)
		if s[i] == '[' {
			closeBracket := strings.IndexByte(s[i+1:], ']')
			if closeBracket > 0 && i+1+closeBracket+1 < n && s[i+1+closeBracket+1] == '(' {
				urlStart := i + 1 + closeBracket + 2
				closeParen := strings.IndexByte(s[urlStart:], ')')
				if closeParen > 0 {
					label := s[i+1 : i+1+closeBracket]
					href := strings.TrimSpace(s[urlStart : urlStart+closeParen])
					if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "mailto:") {
						flushPlain()
						nodes = append(nodes, map[string]any{
							"type": "text",
							"text": label,
							"marks": []any{map[string]any{
								"type":  "link",
								"attrs": map[string]any{"href": href},
							}},
						})
						i = urlStart + closeParen + 1
						continue
					}
				}
			}
		}

		// Bold: **...**
		if i+1 < n && s[i] == '*' && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "**")
			if end > 0 {
				flushPlain()
				nodes = append(nodes, map[string]any{
					"type":  "text",
					"text":  s[i+2 : i+2+end],
					"marks": []any{map[string]any{"type": "bold"}},
				})
				i += end + 4
				continue
			}
		}

		// Strike: ~~...~~
		if i+1 < n && s[i] == '~' && s[i+1] == '~' {
			end := strings.Index(s[i+2:], "~~")
			if end > 0 {
				flushPlain()
				nodes = append(nodes, map[string]any{
					"type":  "text",
					"text":  s[i+2 : i+2+end],
					"marks": []any{map[string]any{"type": "strike"}},
				})
				i += end + 4
				continue
			}
		}

		// Italic: *...* (not ** and not leading space)
		if s[i] == '*' && (i+1 >= n || s[i+1] != '*') && (i+1 < n && s[i+1] != ' ') {
			end := strings.IndexByte(s[i+1:], '*')
			if end > 0 && s[i+end] != ' ' {
				flushPlain()
				nodes = append(nodes, map[string]any{
					"type":  "text",
					"text":  s[i+1 : i+1+end],
					"marks": []any{map[string]any{"type": "italic"}},
				})
				i += end + 2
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

func findInlineMathClose(s string, start int) int {
	n := len(s)
	for j := start; j < n; j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '$' {
			if j == start {
				return -1
			}
			// Reject trailing whitespace before closing $ or doubled $$
			if s[j-1] == ' ' || s[j-1] == '\t' || (j+1 < n && s[j+1] == '$') {
				return -1
			}
			// Reject currency ranges like $100-$200 where closing $ is followed by a digit
			if j+1 < n && isASCIIDigit(s[j+1]) {
				return -1
			}
			return j
		}
	}
	return -1
}

// --- Typed AST for projection & Markdown serialization ---

type pmMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type pmNode struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Text    string         `json:"text,omitempty"`
	Marks   []pmMark       `json:"marks,omitempty"`
	Content []*pmNode      `json:"content,omitempty"`
}

func decodeNode(raw []byte) *pmNode {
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
	}
	var n pmNode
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
	s = strings.TrimSpace(s)
	if !sha256Re.MatchString(s) {
		return ""
	}
	return strings.ToLower(s)
}

func collectBlobs(node *pmNode, cover *string, seen map[string]struct{}, out *[]string) {
	if node == nil {
		return
	}
	switch node.Type {
	case "moteImage":
		if sha := normalizeSHA256(node.Attrs["sha256"]); sha != "" {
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
		if sha := normalizeSHA256(node.Attrs["sha256"]); sha != "" {
			if _, ok := seen[sha]; !ok {
				seen[sha] = struct{}{}
				*out = append(*out, sha)
			}
		}
		return
	}
	for _, child := range node.Content {
		collectBlobs(child, cover, seen, out)
	}
}

func collectBlockText(node *pmNode, lines *[]string) {
	if node == nil {
		return
	}
	switch node.Type {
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
	case "horizontalRule":
		return
	case "blockMath":
		if latex, ok := node.Attrs["latex"].(string); ok {
			if t := strings.TrimSpace(latex); t != "" {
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
	case "paragraph", "heading", "codeBlock", "toggleHeadingSummary":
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

func extractPlainInline(node *pmNode) string {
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
	}
	var b strings.Builder
	for _, child := range node.Content {
		b.WriteString(extractPlainInline(child))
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
	case "paragraph":
		return serializeInline(node.Content)
	case "heading":
		level := 1
		if v, ok := node.Attrs["level"].(float64); ok && v >= 1 && v <= 6 {
			level = int(v)
		}
		return strings.Repeat("#", level) + " " + serializeInline(node.Content)
	case "toggleHeading", "toggleBlock":
		var summary, body string
		for _, child := range node.Content {
			switch child.Type {
			case "toggleHeadingSummary":
				summary = strings.TrimSpace(serializeInline(child.Content))
			case "toggleHeadingContent":
				body = serializeBlocks(child.Content, assetURL)
			}
		}
		if body == "" {
			return fmt.Sprintf("<details><summary>%s</summary></details>", summary)
		}
		return fmt.Sprintf("<details><summary>%s</summary>\n\n%s\n\n</details>", summary, body)
	case "toggleHeadingSummary":
		return serializeInline(node.Content)
	case "toggleHeadingContent":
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
		tag, ok := calloutGFMTags[variant]
		if !ok {
			tag = "NOTE"
		}
		header := "> [!" + tag + "]"
		if emoji != "" {
			header += " " + emoji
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
	return out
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
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return s
	}
	leadEnd := 0
	for leadEnd < len(s) && unicode.IsSpace(rune(s[leadEnd])) {
		leadEnd++
	}
	trailStart := len(s)
	for trailStart > leadEnd && unicode.IsSpace(rune(s[trailStart-1])) {
		trailStart--
	}
	return s[:leadEnd] + marker + s[leadEnd:trailStart] + marker + s[trailStart:]
}

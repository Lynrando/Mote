package tiptap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	calloutHeaderRe     = regexp.MustCompile(`^>\s*\[!([A-Za-z]+)\](.*)$`)
	hueCommentRe        = regexp.MustCompile(`<!--\s*hue:([^\s>]+)\s*-->`)
	toggleMetaCommentRe = regexp.MustCompile(`<!--\s*toggle:([a-zA-Z0-9]+)(?:\s+open=(true|false))?\s*-->`)
	wbLineRe            = regexp.MustCompile(`^>\s*\[(?:白板|Canvas|Whiteboard):\s*([^\]]*?)\s*\](?:\s*<!--\s*mote:whiteboard\s+(.*?)\s*-->)?\s*$`)
	colQuoteLineRe      = regexp.MustCompile(`^>\s*\[(?:数据集|Collection|Database):\s*([^\]]*?)\s*\](?:\s*<!--\s*mote:collection\s+(.*?)\s*-->)?\s*$`)
	directiveKVRe       = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_-]*)=("[^"]*"|'[^']*'|[^\s:]+)`)
	casImageLineRe      = regexp.MustCompile(`^!\[((?:\\.|[^\]])*)\]\(([^)]+)\)$`)
	casAttachLineRe     = regexp.MustCompile(`^\[((?:\\.|[^\]])+)\]\(([^)]+)\)$`)
)

const (
	moteMarkOpenPrefix = "<!-- mote:mark "
	moteMarkOpenSuffix = " -->"
	moteMarkCloseTag   = "<!-- /mote:mark -->"
	moteLinkPrefix     = "<!-- mote:link "
	moteLinkSuffix     = " -->"
)

// ToMarkdown renders a Tiptap ProseMirror JSON document into lossless rich Markdown.
func ToMarkdown(docJSON []byte) string {
	return DocToMarkdown(docJSON)
}

// FromMarkdown parses rich Markdown into Tiptap ProseMirror JSON bytes.
func FromMarkdown(markdown string) []byte {
	return MarkdownToDocBytes(markdown)
}

// BlockToMarkdown renders a single ProseMirror block JSON object into rich Markdown.
func BlockToMarkdown(blockJSON []byte) string {
	node := decodeNode(blockJSON)
	if node == nil {
		return ""
	}
	assetURL := func(sha string) string { return "assets/" + sha }
	if node.Type == "doc" {
		return serializeBlocks(node.Content, assetURL)
	}
	return strings.TrimSpace(serializeBlock(node, "", assetURL))
}

// ParseMarkdownBlockNodes parses rich Markdown into ProseMirror block node maps.
func ParseMarkdownBlockNodes(markdown string) []map[string]any {
	raw := parseMarkdownBlocks(markdown)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// ParseInlineMarkdownNodes parses inline rich Markdown into ProseMirror inline node maps.
func ParseInlineMarkdownNodes(text string) []any {
	return parseInlineNodes(text)
}

// --- Rich Block Parsers ---

// tryParseRichBlock attempts to parse container directives, <details> toggles,
// GFM pipe tables, callouts, embedded whiteboards/collections, and standalone CAS media
// starting at lines[i]. Returns (parsedBlocks, nextLineIdx, matched).
func tryParseRichBlock(lines []string, i int, resolveImage ImageResolver) ([]any, int, bool) {
	line := lines[i]
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil, i, false
	}

	// 0. Rendered HTML block: <!-- mote:html [state=...] --> ... <!-- /mote:html -->
	if stateJSON, ok := ParseMoteHTMLOpenComment(trimmed); ok {
		var htmlLines []string
		j := i + 1
		for j < len(lines) {
			if IsMoteHTMLCloseLine(strings.TrimSpace(lines[j])) {
				j++
				break
			}
			htmlLines = append(htmlLines, lines[j])
			j++
		}
		attrs := map[string]any{"html": strings.Join(htmlLines, "\n")}
		if stateJSON != "" {
			attrs["state"] = stateJSON
		}
		return []any{map[string]any{
			"type":  "htmlBlock",
			"attrs": attrs,
		}}, j, true
	}

	// 0b. Standalone raw SVG block: <svg ...>...</svg> (optional leading <?xml ...?>)
	if svgBlk, nextIdx, ok := tryParseRawSVGBlock(lines, i); ok {
		return []any{svgBlk}, nextIdx, true
	}

	// 1. Container directives: ::: columns / ::: toggle / ::: collection / ::: whiteboard
	if colons := countLeadingChar(trimmed, ':'); colons >= 3 {
		if blk, nextIdx, ok := tryParseDirectiveBlock(lines, i, colons, resolveImage); ok {
			return []any{blk}, nextIdx, true
		}
	}

	// 2. HTML <details><summary>...</summary>...</details> toggleHeading / toggleBlock
	if strings.HasPrefix(trimmed, "<details") {
		if blk, nextIdx, ok := tryParseDetailsToggle(lines, i, resolveImage); ok {
			return []any{blk}, nextIdx, true
		}
	}

	// 3. structured toggle block shorthand: >+ Summary (with 2-space or tab indented body)
	if summaryText, ok := parseToggleBlockShorthandLine(trimmed); ok {
		bodyLines, nextIdx := consumeIndentedToggleBody(lines, i+1)
		bodyBlocks := parseMarkdownBlocksWithImages(strings.Join(bodyLines, "\n"), resolveImage)
		if len(bodyBlocks) == 0 {
			bodyBlocks = []any{map[string]any{"type": "paragraph"}}
		}
		summaryNode := map[string]any{"type": "toggleHeadingSummary"}
		if inline := parseInlineNodes(summaryText); len(inline) > 0 {
			summaryNode["content"] = inline
		}
		return []any{map[string]any{
			"type":  "toggleBlock",
			"attrs": map[string]any{"open": true},
			"content": []any{
				summaryNode,
				map[string]any{
					"type":    "toggleHeadingContent",
					"content": bodyBlocks,
				},
			},
		}}, nextIdx, true
	}

	// 4. Embedded whiteboard / collection quote line: > [白板: ...] / > [数据集: ...]
	if blk, ok := tryParseEmbeddedQuoteLine(trimmed); ok {
		return []any{blk}, i + 1, true
	}

	// 5. Callout: > [!INFO] / > [!TIP] / > [!WARNING] / > [!NOTE]
	if m := calloutHeaderRe.FindStringSubmatch(trimmed); len(m) == 3 {
		blk, nextIdx := parseCalloutBlock(lines, i, m[1], m[2], resolveImage)
		return []any{blk}, nextIdx, true
	}

	// 5b. structured emoji callout: > 💡 ... / > ⚠️ ... / > 📌 ...
	if emoji, rest, ok := parseEmojiCalloutStart(trimmed); ok {
		blk, nextIdx := parseEmojiCalloutBlock(lines, i, emoji, rest, resolveImage)
		return []any{blk}, nextIdx, true
	}

	// 6. GFM Pipe Table: | H1 | H2 | followed by | --- | --- |
	if i+1 < len(lines) && isGFMPipeRow(trimmed) && isGFMPipeSeparator(lines[i+1]) {
		if tbl, nextIdx, ok := parseGFMTableBlock(lines, i); ok {
			return []any{tbl}, nextIdx, true
		}
	}

	// 7. Rich multi-block blockquote (handles nested lists/code/blank > lines cleanly, avoiding >= or >100 false positives)
	if isBlockquoteStartLine(trimmed) {
		if _, _, isToggle := parseToggleHeadingLine(trimmed); !isToggle {
			blk, nextIdx := parseRichBlockquote(lines, i, resolveImage)
			return []any{blk}, nextIdx, true
		}
	}

	// 8. Nested-capable task/bullet/ordered lists when indented child items exist
	if hasIndentedListContinuation(lines, i) {
		if lst, nextIdx, ok := parseNestedListBlock(lines, i, 0, resolveImage); ok {
			return []any{lst}, nextIdx, true
		}
	}

	// 9. Standalone CAS moteImage / moteAttachment lines (64-hex SHA-256 targets)
	if blk, ok := tryParseStandaloneCASMedia(trimmed); ok {
		return []any{blk}, i + 1, true
	}

	// 10. Standalone Block Transclusion: ![[Target Note]], ![[Target Note#Heading]], or ![[Target Note#^blockId]]
	if blk, ok := tryParseStandaloneMoteEmbed(trimmed, resolveImage); ok {
		return []any{blk}, i + 1, true
	}

	return nil, i, false
}

// ParseMoteEmbedSyntax parses a standalone `![[Target]]`, `![[Target#Heading]]`, or
// `![[Target#^blockId]]` line into `(target, heading, blockID, true)`.
// Standard Markdown images `![alt](url)` are never matched.
func ParseMoteEmbedSyntax(trimmed string) (target, heading, blockID string, ok bool) {
	if !strings.HasPrefix(trimmed, "![[") || !strings.HasSuffix(trimmed, "]]") {
		return "", "", "", false
	}
	inner := trimmed[3 : len(trimmed)-2]
	if strings.ContainsAny(inner, "[]\r\n") {
		return "", "", "", false
	}
	spec := inner
	if pipe := strings.IndexByte(spec, '|'); pipe >= 0 {
		spec = spec[:pipe]
	}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", "", "", false
	}
	if hashIdx := strings.IndexByte(spec, '#'); hashIdx >= 0 {
		target = strings.TrimSpace(spec[:hashIdx])
		frag := strings.TrimSpace(spec[hashIdx+1:])
		if strings.HasPrefix(frag, "^") {
			blockID = strings.TrimSpace(frag[1:])
		} else {
			heading = frag
		}
	} else {
		target = spec
	}
	if target == "" {
		return "", "", "", false
	}
	return target, heading, blockID, true
}

func tryParseStandaloneMoteEmbed(trimmed string, resolveImage ImageResolver) (map[string]any, bool) {
	if !strings.HasPrefix(trimmed, "![[") || !strings.HasSuffix(trimmed, "]]") {
		return nil, false
	}
	inner := trimmed[3 : len(trimmed)-2]
	if strings.ContainsAny(inner, "[]\r\n") {
		return nil, false
	}
	if resolveImage != nil {
		imgTarget := inner
		imgAlt := ""
		if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
			imgTarget = inner[:pipe]
			imgAlt = strings.TrimSpace(inner[pipe+1:])
		}
		if img := resolveImage(strings.TrimSpace(imgTarget), imgAlt); img != nil && normalizeSHA256(img.SHA256) != "" {
			return nil, false
		}
	}
	target, heading, blockID, ok := ParseMoteEmbedSyntax(trimmed)
	if !ok {
		return nil, false
	}
	return map[string]any{
		"type": "moteEmbed",
		"attrs": map[string]any{
			"target":  target,
			"heading": heading,
			"blockId": blockID,
		},
	}, true
}

func parseToggleBlockShorthandLine(trimmed string) (string, bool) {
	if strings.HasPrefix(trimmed, ">+ ") {
		return strings.TrimSpace(trimmed[3:]), true
	}
	if trimmed == ">+" {
		return "", true
	}
	return "", false
}

func consumeIndentedToggleBody(lines []string, start int) ([]string, int) {
	i := start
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
	return bodyLines, i
}

// --- Directive Container Parsing (columns, toggle, collection, whiteboard) ---

func tryParseDirectiveBlock(lines []string, startIdx, openColons int, resolveImage ImageResolver) (map[string]any, int, bool) {
	trimmed := strings.TrimSpace(lines[startIdx])
	rest := strings.TrimSpace(trimmed[openColons:])
	if rest == "" {
		return nil, startIdx, false
	}

	// Check single-line directive: ::: collection id="..." title="..." :::
	singleLine := false
	if endColons := countTrailingColons(rest); endColons >= 3 {
		candidate := strings.TrimSpace(rest[:len(rest)-endColons])
		if candidate != "" {
			rest = candidate
			singleLine = true
		}
	}

	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return nil, startIdx, false
	}
	kind := strings.ToLower(fields[0])
	argStr := strings.TrimSpace(rest[len(fields[0]):])

	switch kind {
	case "collection", "database", "motecollection":
		attrs := parseDirectiveKV(argStr)
		dbID := firstNonEmptyStr(attrs["id"], attrs["databaseId"], attrs["database_id"])
		if dbID == "" && len(fields) >= 2 && !strings.Contains(fields[1], "=") {
			dbID = strings.Trim(fields[1], `"'`)
		}
		title := attrs["title"]
		nextIdx := startIdx + 1
		if !singleLine {
			// Consume optional closing ::: if immediately following or after empty lines
			if closeIdx, ok := findSimpleDirectiveClose(lines, startIdx+1, openColons); ok {
				nextIdx = closeIdx + 1
			}
		}
		nodeAttrs := map[string]any{
			"databaseId": dbID,
			"title":      title,
		}
		return map[string]any{
			"type":  "moteCollection",
			"attrs": nodeAttrs,
		}, nextIdx, true

	case "whiteboard", "canvas", "motewhiteboard":
		attrs := parseDirectiveKV(argStr)
		wbID := firstNonEmptyStr(attrs["id"], attrs["whiteboardId"], attrs["whiteboard_id"])
		if wbID == "" && len(fields) >= 2 && !strings.Contains(fields[1], "=") {
			wbID = strings.Trim(fields[1], `"'`)
		}
		title := attrs["title"]
		height := 280
		if hStr := attrs["height"]; hStr != "" {
			if h, err := strconv.Atoi(hStr); err == nil && h > 0 {
				height = h
			}
		}
		nextIdx := startIdx + 1
		if !singleLine {
			if closeIdx, ok := findSimpleDirectiveClose(lines, startIdx+1, openColons); ok {
				nextIdx = closeIdx + 1
			}
		}
		nodeAttrs := map[string]any{
			"whiteboardId": wbID,
			"title":        title,
			"height":       height,
		}
		return map[string]any{
			"type":  "moteWhiteboard",
			"attrs": nodeAttrs,
		}, nextIdx, true

	case "columns", "columnlist", "column-list":
		if singleLine {
			return nil, startIdx, false
		}
		return parseColumnsDirective(lines, startIdx, openColons, resolveImage)

	case "toggle", "toggle-block", "toggleblock",
		"toggle-h1", "toggle-h2", "toggle-h3", "toggle-h4",
		"toggle-heading", "toggleheading":
		if singleLine {
			return buildToggleDirectiveNode(kind, argStr, nil, resolveImage), startIdx + 1, true
		}
		bodyLines, closeIdx, ok := collectFencedDirectiveBody(lines, startIdx+1, openColons)
		if !ok {
			return nil, startIdx, false
		}
		return buildToggleDirectiveNode(kind, argStr, bodyLines, resolveImage), closeIdx + 1, true
	}

	return nil, startIdx, false
}

func buildToggleDirectiveNode(kind, argStr string, bodyLines []string, resolveImage ImageResolver) map[string]any {
	kv := parseDirectiveKV(argStr)
	open := true
	if v, ok := kv["open"]; ok && strings.EqualFold(v, "false") {
		open = false
	}
	level := 0
	switch kind {
	case "toggle-h1":
		level = 1
	case "toggle-h2":
		level = 2
	case "toggle-h3":
		level = 3
	case "toggle-h4":
		level = 4
	case "toggle-heading", "toggleheading":
		level = 2
		if lv, err := strconv.Atoi(kv["level"]); err == nil && lv >= 1 && lv <= 4 {
			level = lv
		}
	case "toggle":
		// Support `::: toggle h2 Summary` as well as `::: toggle Summary`
		fields := strings.Fields(argStr)
		if len(fields) > 0 {
			switch strings.ToLower(fields[0]) {
			case "h1", "h2", "h3", "h4":
				level = int(fields[0][1] - '0')
				argStr = strings.TrimSpace(argStr[len(fields[0]):])
			}
		}
		if lv, err := strconv.Atoi(kv["level"]); err == nil && lv >= 1 && lv <= 4 {
			level = lv
		}
	}

	summaryText := stripDirectiveKVTokens(argStr)
	if s, ok := kv["summary"]; ok && summaryText == "" {
		summaryText = s
	}
	if s, ok := kv["title"]; ok && summaryText == "" {
		summaryText = s
	}

	summaryNode := map[string]any{"type": "toggleHeadingSummary"}
	if inline := parseInlineNodes(summaryText); len(inline) > 0 {
		summaryNode["content"] = inline
	}
	bodyBlocks := parseMarkdownBlocksWithImages(strings.Join(bodyLines, "\n"), resolveImage)
	if len(bodyBlocks) == 0 {
		bodyBlocks = []any{map[string]any{"type": "paragraph"}}
	}

	if level >= 1 && level <= 4 {
		return map[string]any{
			"type":  "toggleHeading",
			"attrs": map[string]any{"level": level, "open": open},
			"content": []any{
				summaryNode,
				map[string]any{
					"type":    "toggleHeadingContent",
					"content": bodyBlocks,
				},
			},
		}
	}
	return map[string]any{
		"type":  "toggleBlock",
		"attrs": map[string]any{"open": open},
		"content": []any{
			summaryNode,
			map[string]any{
				"type":    "toggleHeadingContent",
				"content": bodyBlocks,
			},
		},
	}
}

type parsedCol struct {
	width float64
	hasW  bool
	lines []string
}

func parseColumnsDirective(lines []string, startIdx, outerColons int, resolveImage ImageResolver) (map[string]any, int, bool) {
	var cols []parsedCol
	var cur *parsedCol
	inCodeFence := false
	codeFenceTicks := 0
	inMoteHTML := false
	nestedFenceDepth := 0
	explicitColCloseUsed := false
	implicitDividerUsed := false

	flushCol := func() {
		if cur != nil {
			cols = append(cols, *cur)
			cur = nil
		}
	}

	i := startIdx + 1
	for i < len(lines) {
		rawLine := lines[i]
		t := strings.TrimSpace(rawLine)

		// Track rendered HTML blocks so `:::`, `---`, or fences inside htmlBlock never terminate columns.
		if !inCodeFence {
			if !inMoteHTML && IsMoteHTMLOpenLine(t) {
				inMoteHTML = true
				if cur != nil {
					cur.lines = append(cur.lines, rawLine)
				}
				i++
				continue
			}
			if inMoteHTML {
				if IsMoteHTMLCloseLine(t) {
					inMoteHTML = false
				}
				if cur != nil {
					cur.lines = append(cur.lines, rawLine)
				}
				i++
				continue
			}
		}

		// Track fenced code blocks so `:::` inside code blocks never terminates columns.
		if strings.HasPrefix(t, "```") {
			ticks := countLeadingChar(t, '`')
			if !inCodeFence {
				inCodeFence = true
				codeFenceTicks = ticks
			} else if ticks >= codeFenceTicks && strings.Trim(t, "`") == "" {
				inCodeFence = false
				codeFenceTicks = 0
			}
			if cur != nil {
				cur.lines = append(cur.lines, rawLine)
			}
			i++
			continue
		}
		if inCodeFence {
			if cur != nil {
				cur.lines = append(cur.lines, rawLine)
			}
			i++
			continue
		}

		colons := countLeadingChar(t, ':')
		if colons >= 3 {
			after := strings.TrimSpace(t[colons:])
			isPureClose := after == ""
			isSingleLineDir := !isPureClose && countTrailingColons(after) >= 3

			if nestedFenceDepth > 0 {
				if isPureClose {
					nestedFenceDepth--
				} else if !isSingleLineDir {
					nestedFenceDepth++
				}
				if cur != nil {
					cur.lines = append(cur.lines, rawLine)
				}
				i++
				continue
			}

			// At column/columns level (nestedFenceDepth == 0):
			fields := strings.Fields(after)
			head := ""
			if len(fields) > 0 {
				head = strings.ToLower(fields[0])
			}

			if head == "column" || head == "col" {
				if cur != nil {
					implicitDividerUsed = true
					flushCol()
				}
				argStr := strings.TrimSpace(after[len(fields[0]):])
				w, hasW := parseColumnWidthArg(argStr)
				cur = &parsedCol{width: w, hasW: hasW}
				i++
				continue
			}

			if isPureClose {
				if cur != nil {
					flushCol()
					i++
					// Check whether this single `:::` closed an implicit-divider column list
					if implicitDividerUsed && !explicitColCloseUsed {
						// Peek next non-empty line: if it's another `:::`, consume it as outer close; otherwise done!
						j := i
						for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
							j++
						}
						if j < len(lines) {
							nt := strings.TrimSpace(lines[j])
							nc := countLeadingChar(nt, ':')
							if nc >= outerColons && strings.TrimSpace(nt[nc:]) == "" {
								return buildColumnListNode(cols, resolveImage), j + 1, true
							}
							if nc >= 3 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(nt[nc:])), "column") {
								explicitColCloseUsed = true
								continue
							}
						}
						return buildColumnListNode(cols, resolveImage), i, true
					}
					explicitColCloseUsed = true
					continue
				}
				// cur == nil -> closes outer `::: columns`!
				return buildColumnListNode(cols, resolveImage), i + 1, true
			}

			// Nested multi-line directive inside a column (e.g. `::: toggle` or nested `::: columns`)
			if cur != nil {
				if !isSingleLineDir {
					nestedFenceDepth++
				}
				cur.lines = append(cur.lines, rawLine)
				i++
				continue
			}
		}

		if cur != nil {
			cur.lines = append(cur.lines, rawLine)
		} else if t != "" {
			// Implicit first column if content appears directly under `::: columns`
			cur = &parsedCol{lines: []string{rawLine}}
		}
		i++
	}

	flushCol()
	if len(cols) == 0 {
		return nil, startIdx, false
	}
	return buildColumnListNode(cols, resolveImage), i, true
}

func parseColumnWidthArg(argStr string) (float64, bool) {
	kv := parseDirectiveKV(argStr)
	raw := firstNonEmptyStr(kv["width"], kv["ratio"], kv["w"])
	if raw == "" {
		fields := strings.Fields(argStr)
		if len(fields) == 1 && !strings.Contains(fields[0], "=") {
			raw = fields[0]
		}
	}
	if raw == "" {
		return 0, false
	}
	isPct := strings.HasSuffix(raw, "%")
	raw = strings.TrimSuffix(raw, "%")
	val, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
		return 0, false
	}
	if !isPct && val <= 1.0 {
		val = val * 100.0
	}
	return math.Round(val*100) / 100, true
}

func buildColumnListNode(cols []parsedCol, resolveImage ImageResolver) map[string]any {
	for len(cols) < 2 {
		cols = append(cols, parsedCol{})
	}
	if len(cols) > 4 {
		cols = cols[:4]
	}
	n := len(cols)
	widths := normalizeColumnWidthsPct(n, func(idx int) (float64, bool) {
		return cols[idx].width, cols[idx].hasW
	})

	colNodes := make([]any, n)
	for idx, c := range cols {
		children := parseMarkdownBlocksWithImages(strings.Join(c.lines, "\n"), resolveImage)
		if len(children) == 0 {
			children = []any{map[string]any{"type": "paragraph"}}
		}
		colNodes[idx] = map[string]any{
			"type":    "column",
			"attrs":   map[string]any{"width": widths[idx]},
			"content": children,
		}
	}
	return map[string]any{
		"type":    "columnList",
		"attrs":   map[string]any{"columns": n},
		"content": colNodes,
	}
}

func normalizeColumnWidthsPct(n int, get func(int) (float64, bool)) []float64 {
	if n <= 0 {
		return nil
	}
	widths := make([]float64, n)
	knownSum := 0.0
	unset := 0
	for i := 0; i < n; i++ {
		if w, ok := get(i); ok && w > 0 {
			widths[i] = w
			knownSum += w
		} else {
			unset++
		}
	}
	if unset > 0 {
		rem := max(0.0, 100.0-knownSum)
		fill := 100.0 / float64(n)
		if rem > float64(unset)*15.0 {
			fill = rem / float64(unset)
		}
		for i := range widths {
			if widths[i] <= 0 {
				widths[i] = fill
			}
		}
	}
	total := 0.0
	for _, w := range widths {
		total += w
	}
	if total <= 0 {
		eq := math.Round((100.0/float64(n))*100) / 100
		sum := 0.0
		for i := range widths {
			if i == n-1 {
				widths[i] = math.Round((100.0-sum)*100) / 100
			} else {
				widths[i] = eq
				sum += eq
			}
		}
		return widths
	}
	sum := 0.0
	for i := range widths {
		if i == n-1 {
			widths[i] = math.Round((100.0-sum)*100) / 100
		} else {
			w := math.Round((widths[i]/total*100.0)*100) / 100
			widths[i] = w
			sum += w
		}
	}
	return widths
}

func collectFencedDirectiveBody(lines []string, startIdx, openColons int) ([]string, int, bool) {
	inCode := false
	codeTicks := 0
	inMoteHTML := false
	depth := 1
	var body []string
	for i := startIdx; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if !inCode {
			if !inMoteHTML && IsMoteHTMLOpenLine(t) {
				inMoteHTML = true
				body = append(body, lines[i])
				continue
			}
			if inMoteHTML {
				if IsMoteHTMLCloseLine(t) {
					inMoteHTML = false
				}
				body = append(body, lines[i])
				continue
			}
		}
		if strings.HasPrefix(t, "```") {
			ticks := countLeadingChar(t, '`')
			if !inCode {
				inCode = true
				codeTicks = ticks
			} else if ticks >= codeTicks && strings.Trim(t, "`") == "" {
				inCode = false
				codeTicks = 0
			}
			body = append(body, lines[i])
			continue
		}
		if !inCode {
			c := countLeadingChar(t, ':')
			if c >= 3 {
				after := strings.TrimSpace(t[c:])
				if after == "" {
					depth--
					if depth == 0 {
						return body, i, true
					}
				} else if countTrailingColons(after) < 3 {
					depth++
				}
			}
		}
		body = append(body, lines[i])
	}
	return nil, startIdx, false
}

func findSimpleDirectiveClose(lines []string, startIdx, openColons int) (int, bool) {
	for i := startIdx; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		c := countLeadingChar(t, ':')
		if c >= openColons && strings.TrimSpace(t[c:]) == "" {
			return i, true
		}
		return startIdx, false
	}
	return startIdx, false
}

// --- HTML <details> Toggle Parsing ---

func tryParseDetailsToggle(lines []string, startIdx int, resolveImage ImageResolver) (map[string]any, int, bool) {
	first := strings.TrimSpace(lines[startIdx])
	openTagEnd := strings.IndexByte(first, '>')
	if !strings.HasPrefix(first, "<details") || openTagEnd < 0 {
		return nil, startIdx, false
	}
	openTag := strings.ToLower(first[:openTagEnd+1])
	if openTag != "<details>" && !strings.HasPrefix(openTag, "<details ") && !strings.HasPrefix(openTag, "<details\t") {
		return nil, startIdx, false
	}

	summaryLineIdx := startIdx
	summaryLine := first[openTagEnd+1:]
	if !strings.Contains(summaryLine, "<summary>") {
		// Support standard multi-line Markdown:
		// <details>
		// <summary>Title</summary>
		// ...
		// </details>
		found := false
		for j := startIdx + 1; j < len(lines); j++ {
			t := strings.TrimSpace(lines[j])
			if t == "" {
				continue
			}
			if strings.Contains(t, "<summary>") && strings.Contains(t, "</summary>") {
				summaryLineIdx = j
				summaryLine = t
				found = true
			}
			break
		}
		if !found {
			return nil, startIdx, false
		}
	}

	sumStart := strings.Index(summaryLine, "<summary>")
	sumEnd := strings.Index(summaryLine, "</summary>")
	if sumStart < 0 || sumEnd < sumStart+len("<summary>") {
		return nil, startIdx, false
	}

	rawSummary := summaryLine[sumStart+len("<summary>") : sumEnd]
	afterSummary := strings.TrimSpace(summaryLine[sumEnd+len("</summary>"):])

	nodeType := "toggleBlock"
	level := 0
	open := true

	if m := toggleMetaCommentRe.FindStringSubmatch(afterSummary); len(m) >= 2 {
		kindTag := strings.ToLower(m[1])
		if strings.HasPrefix(kindTag, "h") && len(kindTag) == 2 && kindTag[1] >= '1' && kindTag[1] <= '4' {
			nodeType = "toggleHeading"
			level = int(kindTag[1] - '0')
		}
		if len(m) >= 3 && m[2] == "false" {
			open = false
		}
		afterSummary = strings.TrimSpace(toggleMetaCommentRe.ReplaceAllString(afterSummary, ""))
	} else if lvl, stripped, ok := parseHeadingLine(strings.TrimSpace(rawSummary)); ok {
		nodeType = "toggleHeading"
		level = lvl
		rawSummary = stripped
	}

	// Single-line <details><summary>...</summary>...</details>
	if strings.HasSuffix(afterSummary, "</details>") {
		inlineBody := strings.TrimSpace(strings.TrimSuffix(afterSummary, "</details>"))
		var bodyBlocks []any
		if inlineBody != "" {
			bodyBlocks = parseMarkdownBlocksWithImages(inlineBody, resolveImage)
		}
		if len(bodyBlocks) == 0 {
			bodyBlocks = []any{map[string]any{"type": "paragraph"}}
		}
		return makeToggleASTNode(nodeType, level, open, rawSummary, bodyBlocks), summaryLineIdx + 1, true
	}

	// Multi-line <details> ... </details> with nested <details> depth tracking
	depth := 1
	inCode := false
	codeTicks := 0
	inMoteHTML := false
	var bodyLines []string
	if afterSummary != "" {
		bodyLines = append(bodyLines, afterSummary)
	}

	for i := summaryLineIdx + 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if !inCode {
			if !inMoteHTML && IsMoteHTMLOpenLine(t) {
				inMoteHTML = true
				bodyLines = append(bodyLines, lines[i])
				continue
			}
			if inMoteHTML {
				if IsMoteHTMLCloseLine(t) {
					inMoteHTML = false
				}
				bodyLines = append(bodyLines, lines[i])
				continue
			}
		}
		if strings.HasPrefix(t, "```") {
			ticks := countLeadingChar(t, '`')
			if !inCode {
				inCode = true
				codeTicks = ticks
			} else if ticks >= codeTicks && strings.Trim(t, "`") == "" {
				inCode = false
				codeTicks = 0
			}
			bodyLines = append(bodyLines, lines[i])
			continue
		}
		if !inCode {
			if strings.HasPrefix(t, "<details") && !strings.HasSuffix(t, "</details>") {
				depth++
			} else if t == "</details>" {
				depth--
				if depth == 0 {
					bodyBlocks := parseMarkdownBlocksWithImages(strings.Join(bodyLines, "\n"), resolveImage)
					if len(bodyBlocks) == 0 {
						bodyBlocks = []any{map[string]any{"type": "paragraph"}}
					}
					return makeToggleASTNode(nodeType, level, open, rawSummary, bodyBlocks), i + 1, true
				}
			}
		}
		bodyLines = append(bodyLines, lines[i])
	}

	return nil, startIdx, false
}

func makeToggleASTNode(nodeType string, level int, open bool, summaryText string, bodyBlocks []any) map[string]any {
	summaryNode := map[string]any{"type": "toggleHeadingSummary"}
	if inline := parseInlineNodes(strings.TrimSpace(summaryText)); len(inline) > 0 {
		summaryNode["content"] = inline
	}
	attrs := map[string]any{"open": open}
	if nodeType == "toggleHeading" {
		if level < 1 || level > 4 {
			level = 2
		}
		attrs["level"] = level
	}
	return map[string]any{
		"type":  nodeType,
		"attrs": attrs,
		"content": []any{
			summaryNode,
			map[string]any{
				"type":    "toggleHeadingContent",
				"content": bodyBlocks,
			},
		},
	}
}

// --- Embedded Quote Line Parsing (moteWhiteboard / moteCollection) ---

func tryParseEmbeddedQuoteLine(trimmed string) (map[string]any, bool) {
	if m := wbLineRe.FindStringSubmatch(trimmed); len(m) == 3 {
		label := strings.TrimSpace(m[1])
		metaRaw := strings.TrimSpace(m[2])
		attrs := map[string]any{
			"height": 280,
		}
		if metaRaw != "" {
			var decoded map[string]any
			if err := json.Unmarshal([]byte(unescapeHTMLCommentJSON(metaRaw)), &decoded); err == nil && decoded != nil {
				for k, v := range decoded {
					attrs[k] = v
				}
				return map[string]any{"type": "moteWhiteboard", "attrs": attrs}, true
			}
		}
		if looksLikeUUIDOrShortID(label) {
			attrs["whiteboardId"] = label
		} else if label != "" && label != "未命名白板" {
			attrs["title"] = label
			attrs["whiteboardId"] = ""
		} else {
			attrs["whiteboardId"] = ""
		}
		return map[string]any{"type": "moteWhiteboard", "attrs": attrs}, true
	}

	if m := colQuoteLineRe.FindStringSubmatch(trimmed); len(m) == 3 {
		label := strings.TrimSpace(m[1])
		metaRaw := strings.TrimSpace(m[2])
		attrs := map[string]any{}
		if metaRaw != "" {
			var decoded map[string]any
			if err := json.Unmarshal([]byte(unescapeHTMLCommentJSON(metaRaw)), &decoded); err == nil && decoded != nil {
				return map[string]any{"type": "moteCollection", "attrs": decoded}, true
			}
		}
		if looksLikeUUIDOrShortID(label) {
			attrs["databaseId"] = label
		} else {
			attrs["databaseId"] = ""
			attrs["title"] = label
		}
		return map[string]any{"type": "moteCollection", "attrs": attrs}, true
	}

	return nil, false
}

func looksLikeUUIDOrShortID(s string) bool {
	if len(s) == 36 && strings.Count(s, "-") == 4 {
		return true
	}
	return false
}

// --- Callout & Rich Blockquote Parsing ---

func parseCalloutBlock(lines []string, startIdx int, rawTag, headerRest string, resolveImage ImageResolver) (map[string]any, int) {
	variant := "info"
	switch strings.ToUpper(strings.TrimSpace(rawTag)) {
	case "INFO":
		variant = "info"
	case "TIP":
		variant = "tip"
	case "WARNING", "WARN", "CAUTION":
		variant = "warn"
	case "NOTE", "IMPORTANT":
		variant = "note"
	}

	hue := ""
	if hm := hueCommentRe.FindStringSubmatch(headerRest); len(hm) == 2 {
		hue = strings.TrimSpace(hm[1])
		headerRest = hueCommentRe.ReplaceAllString(headerRest, "")
	}
	headerRest = strings.TrimSpace(headerRest)

	emoji := defaultRichCalloutEmoji(variant)
	var innerLines []string
	if headerRest != "" {
		if leadEmoji, rem, ok := splitLeadingEmojiToken(headerRest); ok {
			emoji = leadEmoji
			if rem != "" {
				innerLines = append(innerLines, rem)
			}
		} else {
			innerLines = append(innerLines, headerRest)
		}
	}

	i := startIdx + 1
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if !isBlockquoteContinueLine(t) {
			break
		}
		if _, _, isToggle := parseToggleHeadingLine(t); isToggle {
			break
		}
		if calloutHeaderRe.MatchString(t) {
			break
		}
		if _, isEmbed := tryParseEmbeddedQuoteLine(t); isEmbed {
			break
		}
		body := strings.TrimPrefix(t, ">")
		body = strings.TrimPrefix(body, " ")
		innerLines = append(innerLines, body)
		i++
	}

	children := parseMarkdownBlocksWithImages(strings.Join(innerLines, "\n"), resolveImage)
	if len(children) == 0 {
		children = []any{map[string]any{"type": "paragraph"}}
	}
	attrs := map[string]any{
		"variant": variant,
		"emoji":   emoji,
	}
	if hue != "" {
		attrs["hue"] = hue
	}
	return map[string]any{
		"type":    "callout",
		"attrs":   attrs,
		"content": children,
	}, i
}

// parseEmojiCalloutStart recognizes Markdown emoji callouts like `> 💡 Tip text` or `> ⚠️ Caution`
// (excluding nested quotes `>> ...` and math/arrow symbols like `> → next`).
func parseEmojiCalloutStart(trimmed string) (emoji, rest string, ok bool) {
	if !strings.HasPrefix(trimmed, "> ") && !strings.HasPrefix(trimmed, ">\t") {
		return "", "", false
	}
	body := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
	if body == "" || strings.HasPrefix(body, ">") {
		return "", "", false
	}
	return splitLeadingCalloutEmoji(body)
}

func splitLeadingCalloutEmoji(s string) (emoji, rest string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", false
	}
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError || size == 0 {
		return "", "", false
	}
	end := size
	// Include trailing variation selector-16 / skin-tone modifiers / ZWJ sequences belonging to the single emoji cluster.
	for end < len(s) {
		nr, ns := utf8.DecodeRuneInString(s[end:])
		if nr == '\uFE0F' || nr == '\u20E3' || (nr >= 0x1F3FB && nr <= 0x1F3FF) {
			end += ns
			continue
		}
		if nr == '\u200D' && end+ns < len(s) {
			end += ns
			jr, js := utf8.DecodeRuneInString(s[end:])
			if jr != utf8.RuneError && js > 0 {
				end += js
				continue
			}
		}
		break
	}
	tok := s[:end]
	if !isCalloutEmojiToken(tok, r) {
		return "", "", false
	}
	after := s[end:]
	// Require either end-of-line, whitespace after the emoji, or a supplementary pictograph/VS16 emoji directly before text.
	if after != "" && !strings.HasPrefix(after, " ") && !strings.HasPrefix(after, "\t") {
		if !(r >= 0x1F000 && r <= 0x1FAFF) && !strings.ContainsRune(tok, '\uFE0F') {
			return "", "", false
		}
	}
	return tok, strings.TrimSpace(after), true
}

func isCalloutEmojiToken(tok string, first rune) bool {
	if tok == "" {
		return false
	}
	if first >= 0x1F000 && first <= 0x1FAFF {
		return true
	}
	if strings.ContainsRune(tok, '\uFE0F') && (first >= 0x2100 && first <= 0x2BFF || first == 0x203C || first == 0x2049) {
		return true
	}
	switch first {
	case '⚠', 'ℹ', '✅', '❌', '❗', '❕', '❓', '❔', '⭐', '⚡', '✨', '⛔', '❤', '☑', '✏', '⏰', '⏳', '⚙', '✔', '✖':
		return true
	}
	return false
}

func inferCalloutVariantFromEmoji(emoji string) string {
	switch emoji {
	case "💡", "✨", "✅", "🎯", "🚀", "💎", "👍", "🌟", "⭐", "🎉", "✔", "✔️", "☑", "☑️":
		return "tip"
	case "⚠️", "⚠", "❗", "❕", "🚨", "❌", "🔥", "🛑", "⛔", "⚡", "💀", "🚫", "✖", "✖️":
		return "warn"
	case "📝", "📌", "📍", "🔖", "📖", "📚", "🗒️", "🗒", "💬", "📋", "✏️", "✏":
		return "note"
	default:
		return "info"
	}
}

func parseEmojiCalloutBlock(lines []string, startIdx int, emoji, firstRest string, resolveImage ImageResolver) (map[string]any, int) {
	variant := inferCalloutVariantFromEmoji(emoji)
	var innerLines []string
	if firstRest != "" {
		innerLines = append(innerLines, firstRest)
	}
	i := startIdx + 1
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if !isBlockquoteContinueLine(t) {
			break
		}
		if _, _, isToggle := parseToggleHeadingLine(t); isToggle {
			break
		}
		if calloutHeaderRe.MatchString(t) {
			break
		}
		if _, isEmbed := tryParseEmbeddedQuoteLine(t); isEmbed {
			break
		}
		body := strings.TrimPrefix(t, ">")
		body = strings.TrimPrefix(body, " ")
		innerLines = append(innerLines, body)
		i++
	}
	children := parseMarkdownBlocksWithImages(strings.Join(innerLines, "\n"), resolveImage)
	if len(children) == 0 {
		children = []any{map[string]any{"type": "paragraph"}}
	}
	return map[string]any{
		"type": "callout",
		"attrs": map[string]any{
			"variant": variant,
			"emoji":   emoji,
		},
		"content": children,
	}, i
}

func isBlockquoteStartLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "> ") ||
		strings.HasPrefix(trimmed, ">\t") ||
		strings.HasPrefix(trimmed, ">> ") ||
		strings.HasPrefix(trimmed, ">>\t")
}

func isBlockquoteContinueLine(trimmed string) bool {
	return trimmed == ">" || isBlockquoteStartLine(trimmed)
}

func parseRichBlockquote(lines []string, startIdx int, resolveImage ImageResolver) (map[string]any, int) {
	var innerLines []string
	i := startIdx
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if !isBlockquoteContinueLine(t) {
			break
		}
		if _, _, isToggle := parseToggleHeadingLine(t); isToggle {
			break
		}
		if _, isToggleShort := parseToggleBlockShorthandLine(t); isToggleShort {
			break
		}
		if calloutHeaderRe.MatchString(t) {
			break
		}
		if _, isEmbed := tryParseEmbeddedQuoteLine(t); isEmbed {
			break
		}
		body := strings.TrimPrefix(t, ">")
		body = strings.TrimPrefix(body, " ")
		innerLines = append(innerLines, body)
		i++
	}
	children := parseMarkdownBlocksWithImages(strings.Join(innerLines, "\n"), resolveImage)
	if len(children) == 0 {
		children = []any{map[string]any{"type": "paragraph"}}
	}
	return map[string]any{
		"type":    "blockquote",
		"content": children,
	}, i
}

func defaultRichCalloutEmoji(variant string) string {
	switch variant {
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

func splitLeadingEmojiToken(s string) (emoji, rest string, ok bool) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return "", "", false
	}
	tok := fields[0]
	if !isEmojiToken(tok) {
		return "", s, false
	}
	rem := strings.TrimSpace(strings.TrimPrefix(s, tok))
	return tok, rem, true
}

func isEmojiToken(tok string) bool {
	if tok == "" {
		return false
	}
	// Variation Selector-16 (e.g. ℹ️, ⚠️) marks emoji presentation explicitly.
	if strings.ContainsRune(tok, '\uFE0F') {
		return true
	}
	r, _ := utf8.DecodeRuneInString(tok)
	if r == utf8.RuneError {
		return false
	}
	// Symbols, arrows, dingbats, technical/misc symbols (includes U+2139 ℹ, U+26A0 ⚠, etc.)
	if r >= 0x2100 && r <= 0x2BFF {
		return true
	}
	// Supplementary Pictographs / Emoticons / Transport / Supplemental Symbols (💡, 📝, 🔥, etc.)
	if r >= 0x1F000 && r <= 0x1FAFF {
		return true
	}
	return false
}

// --- GFM Pipe Table Parsing ---

func isGFMPipeRow(line string) bool {
	t := strings.TrimSpace(line)
	return t != "" && strings.Contains(t, "|") && !strings.HasPrefix(t, ">")
}

func isGFMPipeSeparator(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" || !strings.Contains(t, "|") {
		return false
	}
	cells := splitGFMPipeCells(t)
	if len(cells) == 0 {
		return false
	}
	for _, cell := range cells {
		c := strings.TrimSpace(cell)
		c = strings.TrimPrefix(c, ":")
		c = strings.TrimSuffix(c, ":")
		if len(c) < 1 || strings.Trim(c, "-") != "" {
			return false
		}
	}
	return true
}

func splitGFMPipeCells(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	var cells []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(t); i++ {
		if t[i] == '`' {
			inCode = !inCode
			cur.WriteByte(t[i])
			continue
		}
		if !inCode && t[i] == '\\' && i+1 < len(t) && t[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if !inCode && t[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(t[i])
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func parseGFMTableBlock(lines []string, startIdx int) (map[string]any, int, bool) {
	hdrCells := splitGFMPipeCells(lines[startIdx])
	sepCells := splitGFMPipeCells(lines[startIdx+1])
	cols := max(len(hdrCells), len(sepCells))
	if cols < 1 {
		return nil, startIdx, false
	}
	var rows []any
	rows = append(rows, buildGFMTableRow(hdrCells, cols, true))
	i := startIdx + 2
	for i < len(lines) && isGFMPipeRow(lines[i]) && !isGFMPipeSeparator(lines[i]) {
		rows = append(rows, buildGFMTableRow(splitGFMPipeCells(lines[i]), cols, false))
		i++
	}
	return map[string]any{
		"type":    "table",
		"content": rows,
	}, i, true
}

func buildGFMTableRow(rawCells []string, cols int, header bool) map[string]any {
	cellType := "tableCell"
	if header {
		cellType = "tableHeader"
	}
	cells := make([]any, cols)
	for c := 0; c < cols; c++ {
		raw := ""
		if c < len(rawCells) {
			raw = rawCells[c]
		}
		cells[c] = map[string]any{
			"type":    cellType,
			"content": []any{makeCellParagraphNode(raw)},
		}
	}
	return map[string]any{
		"type":    "tableRow",
		"content": cells,
	}
}

func makeCellParagraphNode(raw string) map[string]any {
	if raw == "" {
		return map[string]any{"type": "paragraph"}
	}
	norm := strings.NewReplacer("<br/>", "<br>", "<br />", "<br>", "<BR>", "<br>", "<BR/>", "<br>", "<BR />", "<br>").Replace(raw)
	parts := strings.Split(norm, "<br>")
	if len(parts) == 1 {
		return makeParagraphNode(raw)
	}
	var content []any
	for idx, p := range parts {
		if idx > 0 {
			content = append(content, map[string]any{"type": "hardBreak"})
		}
		if inl := parseInlineNodes(p); len(inl) > 0 {
			content = append(content, inl...)
		}
	}
	node := map[string]any{"type": "paragraph"}
	if len(content) > 0 {
		node["content"] = content
	}
	return node
}

// --- Indented Nested Lists ---

func lineIndentWidth(s string) int {
	w := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			w++
		} else if s[i] == '\t' {
			w += 2
		} else {
			break
		}
	}
	return w
}

func classifyListLine(trimmed string) (listType string, checked bool, start int, body string, ok bool) {
	if chk, b, isTask := parseTaskItemLine(trimmed); isTask {
		return "taskList", chk, 1, b, true
	}
	if b, isBullet := parseBulletItemLine(trimmed); isBullet {
		return "bulletList", false, 1, b, true
	}
	if st, b, isOrd := parseOrderedItemLine(trimmed); isOrd {
		return "orderedList", false, st, b, true
	}
	return "", false, 0, "", false
}

func hasIndentedListContinuation(lines []string, startIdx int) bool {
	baseIndent := lineIndentWidth(lines[startIdx])
	listType, _, _, _, ok := classifyListLine(strings.TrimSpace(lines[startIdx]))
	if !ok {
		return false
	}
	_ = listType
	for i := startIdx + 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			break
		}
		if _, _, _, _, isItem := classifyListLine(t); !isItem {
			break
		}
		if lineIndentWidth(lines[i]) > baseIndent {
			return true
		}
	}
	return false
}

func parseNestedListBlock(lines []string, startIdx, minIndent int, resolveImage ImageResolver) (map[string]any, int, bool) {
	firstTrim := strings.TrimSpace(lines[startIdx])
	listType, _, firstStart, _, ok := classifyListLine(firstTrim)
	if !ok {
		return nil, startIdx, false
	}
	baseIndent := max(minIndent, lineIndentWidth(lines[startIdx]))

	var items []any
	i := startIdx
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			break
		}
		ind := lineIndentWidth(lines[i])
		if ind < baseIndent {
			break
		}
		lt, chk, _, body, isItem := classifyListLine(t)
		if !isItem || (ind == baseIndent && lt != listType) {
			break
		}
		if ind > baseIndent {
			// Attach nested list onto previous item
			subList, nextIdx, subOK := parseNestedListBlock(lines, i, ind, resolveImage)
			if !subOK {
				break
			}
			if len(items) > 0 {
				if prev, ok := items[len(items)-1].(map[string]any); ok {
					prevContent, _ := prev["content"].([]any)
					prev["content"] = append(prevContent, subList)
				}
			}
			i = nextIdx
			continue
		}

		itemType := "listItem"
		var itemAttrs map[string]any
		if listType == "taskList" {
			itemType = "taskItem"
			itemAttrs = map[string]any{"checked": chk}
		}
		item := map[string]any{
			"type":    itemType,
			"content": []any{makeParagraphNode(body)},
		}
		if itemAttrs != nil {
			item["attrs"] = itemAttrs
		}
		items = append(items, item)
		i++
	}

	if len(items) == 0 {
		return nil, startIdx, false
	}
	out := map[string]any{
		"type":    listType,
		"content": items,
	}
	if listType == "orderedList" {
		out["attrs"] = map[string]any{"start": firstStart}
	}
	return out, i, true
}

// --- Standalone CAS Media Lines ---

func stripMarkdownLinkTitle(rawTarget string) string {
	t := strings.TrimSpace(rawTarget)
	if strings.HasPrefix(t, "<") {
		if end := strings.IndexByte(t, '>'); end > 1 {
			return strings.TrimSpace(t[1:end])
		}
	}
	if sp := strings.IndexAny(t, " \t"); sp > 0 {
		rest := strings.TrimSpace(t[sp:])
		if len(rest) >= 2 && ((rest[0] == '"' && rest[len(rest)-1] == '"') || (rest[0] == '\'' && rest[len(rest)-1] == '\'')) {
			return strings.TrimSpace(t[:sp])
		}
	}
	return t
}

func tryParseStandaloneCASMedia(trimmed string) (map[string]any, bool) {
	if m := casImageLineRe.FindStringSubmatch(trimmed); len(m) == 3 {
		if sha := ExtractBlobSHA256(stripMarkdownLinkTitle(m[2])); sha != "" {
			alt := strings.NewReplacer(`\[`, "[", `\]`, "]").Replace(m[1])
			return map[string]any{
				"type": "moteImage",
				"attrs": map[string]any{
					"sha256":  sha,
					"caption": alt,
				},
			}, true
		}
	}
	if m := casAttachLineRe.FindStringSubmatch(trimmed); len(m) == 3 {
		if sha := ExtractBlobSHA256(stripMarkdownLinkTitle(m[2])); sha != "" {
			fn := strings.NewReplacer(`\[`, "[", `\]`, "]").Replace(m[1])
			return map[string]any{
				"type": "moteAttachment",
				"attrs": map[string]any{
					"sha256":   sha,
					"filename": fn,
				},
			}, true
		}
	}
	return nil, false
}

// --- Rich Block Serializers ---

func serializeColumnList(node *pmNode, assetURL func(sha string) string) string {
	var colBlocks []string
	maxInnerColons := 2
	for _, col := range node.Content {
		if col == nil {
			continue
		}
		inner := serializeBlocks(col.Content, assetURL)
		for _, ln := range strings.Split(inner, "\n") {
			t := strings.TrimSpace(ln)
			if c := countLeadingChar(t, ':'); c > maxInnerColons {
				maxInnerColons = c
			}
		}
		header := "::: column"
		if w, ok := extractFloatAttr(col.Attrs, "width"); ok && w > 0 {
			ratio := w
			if ratio > 1.0 {
				ratio = ratio / 100.0
			}
			ratio = math.Round(ratio*10000) / 10000
			header += " width=" + strconv.FormatFloat(ratio, 'f', -1, 64)
		}
		if inner == "" {
			colBlocks = append(colBlocks, header+"\n:::")
		} else {
			colBlocks = append(colBlocks, header+"\n"+inner+"\n:::")
		}
	}
	outerFence := ":::"
	if maxInnerColons >= 3 {
		// Still use `::: columns` when maxInnerColons == 3 (normal single-level columns),
		// escalating to `::::` only when nested column/toggle directives exist inside a column.
		if maxInnerColons > 3 || containsNestedDirectiveInColumns(node, assetURL) {
			outerFence = strings.Repeat(":", maxInnerColons+1)
		}
	}
	return outerFence + " columns\n" + strings.Join(colBlocks, "\n") + "\n" + outerFence
}

func containsNestedDirectiveInColumns(node *pmNode, assetURL func(sha string) string) bool {
	for _, col := range node.Content {
		if col == nil {
			continue
		}
		for _, ch := range col.Content {
			if ch != nil && ch.Type == "columnList" {
				return true
			}
		}
	}
	return false
}

func serializeToggleNode(node *pmNode, assetURL func(sha string) string) string {
	var summary, body string
	for _, child := range node.Content {
		if child == nil {
			continue
		}
		switch child.Type {
		case "toggleHeadingSummary", "toggleBlockSummary":
			summary = strings.TrimSpace(serializeInline(child.Content))
		case "toggleHeadingContent", "toggleBlockContent":
			body = serializeBlocks(child.Content, assetURL)
		}
	}
	open := true
	if b, ok := node.Attrs["open"].(bool); ok {
		open = b
	} else if s, ok := node.Attrs["open"].(string); ok && s == "false" {
		open = false
	}

	meta := ""
	if node.Type == "toggleHeading" {
		lvl := extractHeadingLevel(node.Attrs, 2)
		if lvl < 1 {
			lvl = 1
		}
		if lvl > 4 {
			lvl = 4
		}
		if open {
			meta = fmt.Sprintf("<!-- toggle:h%d -->", lvl)
		} else {
			meta = fmt.Sprintf("<!-- toggle:h%d open=false -->", lvl)
		}
	} else if !open {
		meta = "<!-- toggle:block open=false -->"
	}

	if body == "" {
		return fmt.Sprintf("<details><summary>%s</summary>%s</details>", summary, meta)
	}
	return fmt.Sprintf("<details><summary>%s</summary>%s\n\n%s\n\n</details>", summary, meta, body)
}

func serializeMoteWhiteboard(node *pmNode) string {
	id, _ := node.Attrs["whiteboardId"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		altID, _ := node.Attrs["id"].(string)
		id = strings.TrimSpace(altID)
	}
	title, _ := node.Attrs["title"].(string)
	title = strings.TrimSpace(title)
	label := title
	if label == "" {
		label = id
	}
	if label == "" {
		label = "未命名白板"
	}
	base := fmt.Sprintf("> [白板: %s]", label)
	if len(node.Attrs) == 0 {
		return base
	}
	rawMeta, err := json.Marshal(node.Attrs)
	if err != nil {
		return base
	}
	return fmt.Sprintf("%s <!-- mote:whiteboard %s -->", base, escapeHTMLCommentJSON(string(rawMeta)))
}

func serializeMoteCollection(node *pmNode) string {
	dbID, _ := node.Attrs["databaseId"].(string)
	dbID = strings.TrimSpace(dbID)
	title, _ := node.Attrs["title"].(string)
	title = strings.TrimSpace(title)
	if title != "" {
		return fmt.Sprintf("::: collection id=%q title=%q :::", dbID, title)
	}
	return fmt.Sprintf("::: collection id=%q :::", dbID)
}

func serializeMoteHTMLBlock(node *pmNode) string {
	raw, _ := node.Attrs["html"].(string)
	state, _ := node.Attrs["state"].(string)
	openComment := FormatMoteHTMLOpenComment(state)
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	raw = strings.TrimRight(raw, "\n")
	if raw == "" {
		return openComment + "\n" + MoteHTMLCloseComment
	}
	return openComment + "\n" + raw + "\n" + MoteHTMLCloseComment
}

func serializeMoteEmbed(node *pmNode) string {
	target, _ := node.Attrs["target"].(string)
	target = strings.TrimSpace(target)
	heading, _ := node.Attrs["heading"].(string)
	heading = strings.TrimSpace(heading)
	blockID, _ := node.Attrs["blockId"].(string)
	blockID = strings.TrimSpace(strings.TrimPrefix(blockID, "^"))
	if target == "" && heading == "" && blockID == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("![[")
	b.WriteString(target)
	if blockID != "" {
		b.WriteString("#^")
		b.WriteString(blockID)
	} else if heading != "" {
		b.WriteString("#")
		b.WriteString(heading)
	}
	b.WriteString("]]")
	return b.String()
}

// --- Rich Inline Extensions (noteLink metadata, highlight, underline, nested & unknown marks) ---

func serializeNoteLinkInline(n *pmNode) string {
	label, _ := n.Attrs["label"].(string)
	label = strings.TrimSpace(label)
	rawTarget, _ := n.Attrs["rawTarget"].(string)
	rawTarget = strings.TrimSpace(rawTarget)
	if label == "" {
		label = rawTarget
	}
	if label == "" {
		return ""
	}
	heading, _ := n.Attrs["heading"].(string)
	heading = strings.TrimSpace(heading)
	targetID, _ := n.Attrs["targetId"].(string)
	targetID = strings.TrimSpace(targetID)

	var b strings.Builder
	b.WriteString("[[")
	b.WriteString(label)
	if heading != "" {
		b.WriteString("#")
		b.WriteString(heading)
	}
	b.WriteString("]]")

	if (rawTarget != "" && rawTarget != label) || targetID != "" {
		meta := map[string]any{}
		if rawTarget != "" && rawTarget != label {
			meta["rawTarget"] = rawTarget
		}
		if targetID != "" {
			meta["targetId"] = targetID
		}
		if rawMeta, err := json.Marshal(meta); err == nil {
			b.WriteString(moteLinkPrefix)
			b.WriteString(escapeHTMLCommentJSON(string(rawMeta)))
			b.WriteString(moteLinkSuffix)
		}
	}
	return b.String()
}

func consumeOptionalNoteLinkComment(s string, pos int, node map[string]any) int {
	if !strings.HasPrefix(s[pos:], moteLinkPrefix) {
		return pos
	}
	endRel := strings.Index(s[pos+len(moteLinkPrefix):], moteLinkSuffix)
	if endRel <= 0 {
		return pos
	}
	rawJSON := unescapeHTMLCommentJSON(s[pos+len(moteLinkPrefix) : pos+len(moteLinkPrefix)+endRel])
	var meta map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &meta); err != nil {
		return pos
	}
	attrs, _ := node["attrs"].(map[string]any)
	if attrs == nil {
		attrs = map[string]any{}
		node["attrs"] = attrs
	}
	if rt, ok := meta["rawTarget"].(string); ok && rt != "" {
		attrs["rawTarget"] = rt
	}
	if tid, ok := meta["targetId"].(string); ok && tid != "" {
		attrs["targetId"] = tid
	}
	return pos + len(moteLinkPrefix) + endRel + len(moteLinkSuffix)
}

func isBuiltInRenderedMark(markType string) bool {
	switch markType {
	case "code", "textStyle", "bold", "italic", "strike", "underline", "highlight", "link":
		return true
	default:
		return false
	}
}

func wrapUnknownMarks(out string, marks []pmMark) string {
	for _, m := range marks {
		if m.Type == "" || isBuiltInRenderedMark(m.Type) {
			continue
		}
		var raw []byte
		if len(m.Raw) > 0 {
			raw = m.Raw
		} else {
			obj := map[string]any{"type": m.Type}
			if len(m.Attrs) > 0 {
				obj["attrs"] = m.Attrs
			}
			raw, _ = json.Marshal(obj)
		}
		if len(raw) > 0 {
			out = moteMarkOpenPrefix + escapeHTMLCommentJSON(string(raw)) + moteMarkOpenSuffix + out + moteMarkCloseTag
		}
	}
	return out
}

// tryParseExtraInline handles unknown mark comments (`<!-- mote:mark ... -->`),
// `<u>underline</u>`, `==highlight==`, and `  \n` hard breaks, as well as nested marks!
func tryParseExtraInline(s string, i int) ([]any, int, bool) {
	n := len(s)

	// Hard break: two spaces + \n
	if i+2 < n && s[i] == ' ' && s[i+1] == ' ' && s[i+2] == '\n' {
		return []any{map[string]any{"type": "hardBreak"}}, i + 3, true
	}

	// Unknown / custom mark wrapper: <!-- mote:mark {...} -->...<!-- /mote:mark -->
	if strings.HasPrefix(s[i:], moteMarkOpenPrefix) {
		openEndRel := strings.Index(s[i+len(moteMarkOpenPrefix):], moteMarkOpenSuffix)
		if openEndRel > 0 {
			metaStr := unescapeHTMLCommentJSON(s[i+len(moteMarkOpenPrefix) : i+len(moteMarkOpenPrefix)+openEndRel])
			bodyStart := i + len(moteMarkOpenPrefix) + openEndRel + len(moteMarkOpenSuffix)
			if bodyEnd, nextIdx, ok := findMatchingMoteMarkClose(s, bodyStart); ok {
				var markObj map[string]any
				if err := json.Unmarshal([]byte(metaStr), &markObj); err == nil && markObj["type"] != nil {
					innerNodes := parseInlineNodes(s[bodyStart:bodyEnd])
					if len(innerNodes) == 0 && bodyEnd == bodyStart {
						return nil, nextIdx, true
					}
					return addMarkToInlineNodes(innerNodes, markObj), nextIdx, true
				}
			}
		}
	}

	// Underline: <u>...</u>
	if strings.HasPrefix(s[i:], "<u>") {
		if endRel := strings.Index(s[i+3:], "</u>"); endRel > 0 {
			inner := parseInlineNodes(s[i+3 : i+3+endRel])
			return addMarkToInlineNodes(inner, map[string]any{"type": "underline"}), i + 3 + endRel + 4, true
		}
	}

	// Highlight: ==...== (strict flanking & boundary guards so `a == 1 && b == 2` never misfires)
	if i+2 < n && s[i] == '=' && s[i+1] == '=' &&
		(i == 0 || (s[i-1] != '=' && s[i-1] != '\\' && !isASCIIAlnum(s[i-1]))) &&
		s[i+2] != '=' && !isInlineSpaceByte(s[i+2]) {
		if closeIdx := findClosingDoubleDelim(s, i+2, '='); closeIdx > i+2 &&
			(closeIdx+2 >= n || (!isASCIIAlnum(s[closeIdx+2]) && s[closeIdx+2] != '=')) {
			inner := parseInlineNodes(s[i+2 : closeIdx])
			return addMarkToInlineNodes(inner, map[string]any{"type": "highlight"}), closeIdx + 2, true
		}
	}

	return nil, i, false
}

func findMatchingMoteMarkClose(s string, start int) (bodyEnd, nextIdx int, ok bool) {
	depth := 1
	j := start
	for j < len(s) {
		if strings.HasPrefix(s[j:], moteMarkOpenPrefix) {
			if rel := strings.Index(s[j+len(moteMarkOpenPrefix):], moteMarkOpenSuffix); rel > 0 {
				depth++
				j += len(moteMarkOpenPrefix) + rel + len(moteMarkOpenSuffix)
				continue
			}
		}
		if strings.HasPrefix(s[j:], moteMarkCloseTag) {
			depth--
			if depth == 0 {
				return j, j + len(moteMarkCloseTag), true
			}
			j += len(moteMarkCloseTag)
			continue
		}
		j++
	}
	return 0, 0, false
}

func addMarkToInlineNodes(nodes []any, mark map[string]any) []any {
	for _, item := range nodes {
		m, ok := item.(map[string]any)
		if !ok || m["type"] != "text" {
			continue
		}
		existing, _ := m["marks"].([]any)
		m["marks"] = append(existing, mark)
	}
	return nodes
}

// --- Helpers ---

func countTrailingColons(s string) int {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == ':'; i-- {
		n++
	}
	return n
}

func parseDirectiveKV(s string) map[string]string {
	out := map[string]string{}
	for _, m := range directiveKVRe.FindAllStringSubmatch(s, -1) {
		if len(m) == 3 {
			val := strings.TrimSpace(m[2])
			if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
				if unq, err := strconv.Unquote(val); err == nil {
					val = unq
				} else {
					val = val[1 : len(val)-1]
				}
			}
			out[m[1]] = val
		}
	}
	return out
}

func stripDirectiveKVTokens(s string) string {
	cleaned := directiveKVRe.ReplaceAllString(s, "")
	return strings.TrimSpace(horizSpaceRe.ReplaceAllString(cleaned, " "))
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func extractFloatAttr(attrs map[string]any, key string) (float64, bool) {
	if attrs == nil {
		return 0, false
	}
	switch v := attrs[key].(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

func escapeHTMLCommentJSON(raw string) string {
	return strings.ReplaceAll(raw, "--", `\u002d\u002d`)
}

func unescapeHTMLCommentJSON(raw string) string {
	return strings.ReplaceAll(bytes.NewBufferString(raw).String(), `\u002d\u002d`, "--")
}

func isSVGOpenPrefix(s string) bool {
	if len(s) < 4 || !strings.EqualFold(s[:4], "<svg") {
		return false
	}
	if len(s) == 4 {
		return false
	}
	c := s[4]
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '>' || c == '/'
}

func tryParseRawSVGBlock(lines []string, i int) (map[string]any, int, bool) {
	trimmed := strings.TrimSpace(lines[i])
	svgStart := i

	if strings.HasPrefix(strings.ToLower(trimmed), "<?xml") && strings.Contains(trimmed, "?>") {
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		if j >= len(lines) || !isSVGOpenPrefix(strings.TrimSpace(lines[j])) {
			return nil, i, false
		}
		svgStart = j
	} else if !isSVGOpenPrefix(trimmed) {
		return nil, i, false
	}

	depth := 0
	sawOpen := false
	inComment := false
	for j := svgStart; j < len(lines); j++ {
		line := lines[j]
		k := 0
		for k < len(line) {
			if inComment {
				if end := strings.Index(line[k:], "-->"); end >= 0 {
					k += end + 3
					inComment = false
					continue
				}
				break
			}
			if strings.HasPrefix(line[k:], "<!--") {
				inComment = true
				k += 4
				continue
			}
			rest := line[k:]
			if len(rest) >= 6 && strings.EqualFold(rest[:6], "</svg>") {
				if !sawOpen {
					return nil, i, false
				}
				depth--
				k += 6
				if depth == 0 {
					if strings.TrimSpace(line[k:]) != "" {
						return nil, i, false
					}
					svgSource := strings.Join(lines[svgStart:j+1], "\n")
					return map[string]any{
						"type":    "codeBlock",
						"attrs":   map[string]any{"language": "svg"},
						"content": []any{map[string]any{"type": "text", "text": svgSource}},
					}, j + 1, true
				}
				continue
			}
			if isSVGOpenPrefix(rest) {
				// Find the end of the opening <svg ...> tag (may span multiple lines)
				sawOpen = true
				tagClosed := false
				selfClosing := false
				quote := byte(0)
				scanLine := j
				scanPos := k + 4
				for scanLine < len(lines) {
					s := lines[scanLine]
					for scanPos < len(s) {
						ch := s[scanPos]
						if quote != 0 {
							if ch == quote {
								quote = 0
							}
						} else if ch == '"' || ch == '\'' {
							quote = ch
						} else if ch == '>' {
							prev := scanPos - 1
							for prev >= 0 && (s[prev] == ' ' || s[prev] == '\t') {
								prev--
							}
							if prev >= 0 && s[prev] == '/' {
								selfClosing = true
							}
							tagClosed = true
							j = scanLine
							line = s
							k = scanPos + 1
							break
						}
						scanPos++
					}
					if tagClosed {
						break
					}
					scanLine++
					scanPos = 0
				}
				if !tagClosed {
					return nil, i, false
				}
				if selfClosing {
					if depth == 0 {
						if strings.TrimSpace(line[k:]) != "" {
							return nil, i, false
						}
						svgSource := strings.Join(lines[svgStart:j+1], "\n")
						return map[string]any{
							"type":    "codeBlock",
							"attrs":   map[string]any{"language": "svg"},
							"content": []any{map[string]any{"type": "text", "text": svgSource}},
						}, j + 1, true
					}
				} else {
					depth++
				}
				continue
			}
			k++
		}
	}
	return nil, i, false
}

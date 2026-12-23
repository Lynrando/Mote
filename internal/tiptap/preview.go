package tiptap

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var svgTitleTagRe = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title>`)

// PreviewInlineSeg represents one styled inline run (or inline LaTeX math expression)
// inside a miniature Home card block preview.
type PreviewInlineSeg struct {
	Text        string `json:"text"`
	IsMath      bool   `json:"is_math,omitempty"`
	Bold        bool   `json:"bold,omitempty"`
	Italic      bool   `json:"italic,omitempty"`
	Strike      bool   `json:"strike,omitempty"`
	Underline   bool   `json:"underline,omitempty"`
	Code        bool   `json:"code,omitempty"`
	Link        bool   `json:"link,omitempty"`
	NoteLink    bool   `json:"note_link,omitempty"`
	TextColor   string `json:"text_color,omitempty"`
	HighlightBg string `json:"highlight_bg,omitempty"`
}

// PreviewBlock is a compact, structured representation of a TipTap document block
// optimized for 5:6 Home gallery Note Cards and Folder Pocket peeking front-sheets.
type PreviewBlock struct {
	Kind       string             `json:"kind"` // heading|paragraph|bullet|ordered|task|quote|callout|code|mermaid|svg|table|image|divider|math|whiteboard|attachment|collection|embed|html
	Level      int                `json:"level,omitempty"`
	Text       string             `json:"text,omitempty"`
	Inlines    []PreviewInlineSeg `json:"inlines,omitempty"`
	Variant    string             `json:"variant,omitempty"`
	Checked    bool               `json:"checked,omitempty"`
	BlobHash   string             `json:"blob_hash,omitempty"`
	HTML       string             `json:"html,omitempty"`
	HTMLState  string             `json:"html_state,omitempty"`
	HTMLHeight int                `json:"html_height,omitempty"`
	TableRows  int                `json:"table_rows,omitempty"`
	TableCols  int                `json:"table_cols,omitempty"`
	TableCells [][]string         `json:"table_cells,omitempty"`
}

const (
	maxPreviewHTMLBytes      = 64 * 1024
	maxPreviewHTMLStateBytes = 16 * 1024
	maxPreviewHTMLPerNote    = 2
)

type rawPreviewMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type rawPreviewNode struct {
	Type    string           `json:"type"`
	Text    string           `json:"text,omitempty"`
	Attrs   map[string]any   `json:"attrs,omitempty"`
	Marks   []rawPreviewMark `json:"marks,omitempty"`
	Content []rawPreviewNode `json:"content,omitempty"`
}

// ExtractPreviewBlocks converts TipTap ProseMirror JSON into at most limit compact
// miniature preview blocks along with the first embedded image blob hash (if any).
func ExtractPreviewBlocks(rawJSON json.RawMessage, limit int) ([]PreviewBlock, string) {
	if len(rawJSON) == 0 || limit <= 0 {
		return nil, ""
	}
	var root rawPreviewNode
	if err := json.Unmarshal(rawJSON, &root); err != nil {
		return nil, ""
	}
	blocks := make([]PreviewBlock, 0, min(limit, 9))
	var firstImage string
	var htmlCount int
	collectPreviewBlocks(root.Content, &blocks, &firstImage, &htmlCount, limit)
	return blocks, firstImage
}

func collectPreviewBlocks(nodes []rawPreviewNode, out *[]PreviewBlock, firstImg *string, htmlCount *int, limit int) {
	for _, n := range nodes {
		if len(*out) >= limit {
			return
		}
		switch n.Type {
		case "heading":
			txt, segs := extractPreviewInlineContent(n, 48, "")
			if txt == "" {
				continue
			}
			lvl := previewIntAttr(n.Attrs, "level", 2)
			*out = append(*out, PreviewBlock{Kind: "heading", Level: lvl, Text: txt, Inlines: segs})

		case "toggleHeading", "toggleBlock":
			var sumText string
			var sumSegs []PreviewInlineSeg
			for _, ch := range n.Content {
				if ch.Type == "toggleHeadingSummary" || ch.Type == "toggleBlockSummary" {
					sumText, sumSegs = extractPreviewInlineContent(ch, 44, "▸ ")
				}
			}
			if sumText == "" {
				sumText, sumSegs = extractPreviewInlineContent(n, 44, "▸ ")
			}
			if sumText != "" {
				lvl := previewIntAttr(n.Attrs, "level", 3)
				*out = append(*out, PreviewBlock{Kind: "heading", Level: lvl, Text: sumText, Inlines: sumSegs})
			}
			for _, ch := range n.Content {
				if len(*out) >= limit {
					return
				}
				if ch.Type == "toggleHeadingContent" || ch.Type == "toggleBlockContent" {
					collectPreviewBlocks(ch.Content, out, firstImg, htmlCount, limit)
				}
			}

		case "paragraph":
			rawPlain := extractPreviewInlineText(n)
			if rawPlain == "" {
				continue
			}
			if strings.HasPrefix(rawPlain, "$$") && strings.HasSuffix(rawPlain, "$$") && len(rawPlain) > 4 {
				inner := strings.TrimSpace(rawPlain[2 : len(rawPlain)-2])
				if inner != "" {
					*out = append(*out, PreviewBlock{Kind: "math", Text: truncatePreviewRunes(inner, 64)})
					continue
				}
			}
			txt, segs := extractPreviewInlineContent(n, 110, "")
			if txt == "" {
				continue
			}
			*out = append(*out, PreviewBlock{Kind: "paragraph", Text: txt, Inlines: segs})

		case "bulletList":
			for idx, li := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractPreviewInlineContent(li, 60, "")
				if txt == "" {
					continue
				}
				*out = append(*out, PreviewBlock{Kind: "bullet", Text: txt, Inlines: segs})
			}

		case "orderedList":
			start := previewIntAttr(n.Attrs, "start", 1)
			for idx, li := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractPreviewInlineContent(li, 60, "")
				if txt == "" {
					continue
				}
				*out = append(*out, PreviewBlock{
					Kind:    "ordered",
					Variant: fmt.Sprintf("%d.", start+idx),
					Text:    txt,
					Inlines: segs,
				})
			}

		case "taskList":
			for idx, ti := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractPreviewInlineContent(ti, 56, "")
				if txt == "" {
					continue
				}
				checked, _ := ti.Attrs["checked"].(bool)
				*out = append(*out, PreviewBlock{Kind: "task", Checked: checked, Text: txt, Inlines: segs})
			}

		case "blockquote":
			txt, segs := extractPreviewInlineContent(n, 80, "")
			if txt == "" {
				continue
			}
			*out = append(*out, PreviewBlock{Kind: "quote", Text: txt, Inlines: segs})

		case "callout":
			txt, segs := extractPreviewInlineContent(n, 70, "")
			hue, _ := n.Attrs["hue"].(string)
			variant, _ := n.Attrs["variant"].(string)
			if strings.TrimSpace(hue) != "" {
				variant = hue
			}
			if strings.TrimSpace(variant) == "" {
				variant = "info"
			}
			if txt == "" {
				txt = "Note"
			}
			*out = append(*out, PreviewBlock{Kind: "callout", Variant: strings.TrimSpace(variant), Text: txt, Inlines: segs})

		case "codeBlock":
			lang, _ := n.Attrs["language"].(string)
			normLang := NormalizeCodeLanguage(lang)
			codeTxt := extractPreviewCodeText(n)
			if normLang == "mermaid" && strings.TrimSpace(codeTxt) != "" {
				lines := splitPreviewLines(codeTxt, 2)
				*out = append(*out, PreviewBlock{
					Kind:    "mermaid",
					Variant: "mermaid",
					Text:    truncatePreviewRunes(strings.Join(lines, "\n"), 72),
				})
				continue
			}
			if normLang == "svg" && strings.TrimSpace(codeTxt) != "" {
				label := extractSVGPreviewTitle(codeTxt)
				*out = append(*out, PreviewBlock{
					Kind:    "svg",
					Variant: "svg",
					Text:    truncatePreviewRunes(label, 72),
				})
				continue
			}
			lines := splitPreviewLines(codeTxt, 3)
			preview := strings.Join(lines, "\n")
			if preview == "" {
				if normLang != "" {
					preview = normLang + " code"
				} else {
					preview = "Code block"
				}
			}
			*out = append(*out, PreviewBlock{
				Kind:    "code",
				Variant: strings.TrimSpace(normLang),
				Text:    truncatePreviewRunes(preview, 96),
			})

		case "table":
			rows := min(len(n.Content), 3)
			if rows == 0 {
				continue
			}
			cols := 0
			cells := make([][]string, 0, rows)
			for r := 0; r < rows; r++ {
				rowNode := n.Content[r]
				if len(rowNode.Content) > cols {
					cols = len(rowNode.Content)
				}
				maxC := min(len(rowNode.Content), 3)
				rowTexts := make([]string, 0, maxC)
				for cIdx := 0; cIdx < maxC; cIdx++ {
					rowTexts = append(rowTexts, truncatePreviewRunes(extractPreviewInlineText(rowNode.Content[cIdx]), 14))
				}
				cells = append(cells, rowTexts)
			}
			if cols < 2 {
				cols = 2
			}
			if cols > 3 {
				cols = 3
			}
			*out = append(*out, PreviewBlock{
				Kind:       "table",
				TableRows:  max(rows, 2),
				TableCols:  cols,
				TableCells: cells,
			})

		case "moteImage":
			sha, _ := n.Attrs["sha256"].(string)
			sha = strings.TrimSpace(sha)
			if sha != "" {
				if *firstImg == "" {
					*firstImg = sha
				}
				*out = append(*out, PreviewBlock{Kind: "image", BlobHash: sha})
			}

		case "horizontalRule":
			*out = append(*out, PreviewBlock{Kind: "divider"})

		case "blockMath":
			latex, _ := n.Attrs["latex"].(string)
			latex = strings.TrimSpace(latex)
			if latex != "" {
				*out = append(*out, PreviewBlock{Kind: "math", Text: truncatePreviewRunes(latex, 64)})
			}

		case "moteWhiteboard":
			wbTitle, _ := n.Attrs["title"].(string)
			if strings.TrimSpace(wbTitle) == "" {
				wbTitle = "Embedded Canvas"
			}
			*out = append(*out, PreviewBlock{Kind: "whiteboard", Text: truncatePreviewRunes(strings.TrimSpace(wbTitle), 32)})

		case "moteAttachment":
			name, _ := n.Attrs["name"].(string)
			if strings.TrimSpace(name) == "" {
				name, _ = n.Attrs["filename"].(string)
			}
			if strings.TrimSpace(name) == "" {
				name = "Attachment"
			}
			*out = append(*out, PreviewBlock{Kind: "attachment", Text: truncatePreviewRunes(strings.TrimSpace(name), 36)})

		case "moteCollection":
			colTitle, _ := n.Attrs["title"].(string)
			if strings.TrimSpace(colTitle) == "" {
				colTitle = "Collection"
			}
			*out = append(*out, PreviewBlock{Kind: "collection", Text: truncatePreviewRunes(strings.TrimSpace(colTitle), 32)})

		case "moteEmbed":
			target, _ := n.Attrs["target"].(string)
			heading, _ := n.Attrs["heading"].(string)
			lbl := strings.TrimSpace(target)
			if lbl == "" {
				lbl = "Embedded Note"
			}
			if strings.TrimSpace(heading) != "" {
				lbl += " · #" + strings.TrimSpace(heading)
			}
			*out = append(*out, PreviewBlock{Kind: "embed", Text: truncatePreviewRunes(lbl, 36)})

		case "htmlBlock":
			rawHTML, _ := n.Attrs["html"].(string)
			if strings.TrimSpace(rawHTML) == "" {
				continue
			}
			sum := SummarizeHTMLBlock(rawHTML)
			mb := PreviewBlock{
				Kind:       "html",
				HTMLHeight: sum.EstimatedHeight,
			}
			if *htmlCount < maxPreviewHTMLPerNote && len(rawHTML) <= maxPreviewHTMLBytes {
				mb.HTML = rawHTML
				if stateJSON, _ := n.Attrs["state"].(string); strings.TrimSpace(stateJSON) != "" && len(stateJSON) <= maxPreviewHTMLStateBytes {
					mb.HTMLState = stateJSON
				}
				*htmlCount++
			}
			if sum.Title != "" {
				mb.Text = truncatePreviewRunes(sum.Title, 44)
			} else if len(sum.Lines) > 0 {
				mb.Text = truncatePreviewRunes(sum.Lines[0], 48)
			} else if sum.HasSVG {
				mb.Text = "SVG Diagram"
			} else if sum.HasCanvas {
				mb.Text = "Interactive Chart"
			} else if sum.HasTable {
				mb.Text = "HTML Table"
			} else {
				mb.Text = "HTML Block"
			}
			if sum.Title != "" && len(sum.Lines) > 0 {
				mb.Variant = truncatePreviewRunes(sum.Lines[0], 64)
			} else if len(sum.Lines) > 1 {
				mb.Variant = truncatePreviewRunes(sum.Lines[1], 64)
			}
			if sum.HasTable && len(sum.TableRows) > 0 {
				maxRows := min(len(sum.TableRows), 3)
				maxCols := 0
				cells := make([][]string, 0, maxRows)
				for _, r := range sum.TableRows[:maxRows] {
					cols := min(len(r), 3)
					if cols > maxCols {
						maxCols = cols
					}
					rowOut := make([]string, cols)
					for ci := 0; ci < cols; ci++ {
						rowOut[ci] = truncatePreviewRunes(strings.TrimSpace(r[ci]), 14)
					}
					cells = append(cells, rowOut)
				}
				if maxCols > 0 {
					mb.TableRows = len(cells)
					mb.TableCols = maxCols
					mb.TableCells = cells
				}
			}
			*out = append(*out, mb)

		case "columnList":
			for _, col := range n.Content {
				if len(*out) >= limit {
					return
				}
				collectPreviewBlocks(col.Content, out, firstImg, htmlCount, limit)
			}

		default:
			if len(n.Content) > 0 {
				collectPreviewBlocks(n.Content, out, firstImg, htmlCount, limit)
			}
		}
	}
}

func extractPreviewInlineText(n rawPreviewNode) string {
	var b strings.Builder
	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
		switch node.Type {
		case "text":
			b.WriteString(node.Text)
		case "hardBreak":
			b.WriteByte(' ')
		case "inlineMath":
			if latex, _ := node.Attrs["latex"].(string); strings.TrimSpace(latex) != "" {
				b.WriteString(strings.TrimSpace(latex))
			}
		case "noteLink":
			lbl, _ := node.Attrs["label"].(string)
			if strings.TrimSpace(lbl) == "" {
				lbl, _ = node.Attrs["rawTarget"].(string)
			}
			if strings.TrimSpace(lbl) != "" {
				b.WriteString(strings.TrimSpace(lbl))
			}
		default:
			for i, ch := range node.Content {
				if i > 0 && (ch.Type == "paragraph" || ch.Type == "heading") && b.Len() > 0 {
					b.WriteByte(' ')
				}
				walk(ch)
			}
		}
	}
	walk(n)
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}

func extractPreviewCodeText(n rawPreviewNode) string {
	var b strings.Builder
	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
		if node.Type == "text" {
			b.WriteString(node.Text)
			return
		}
		if node.Type == "hardBreak" {
			b.WriteByte('\n')
			return
		}
		for _, ch := range node.Content {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

func parsePreviewMarks(marks []rawPreviewMark) PreviewInlineSeg {
	var seg PreviewInlineSeg
	for _, m := range marks {
		switch m.Type {
		case "bold":
			seg.Bold = true
		case "italic":
			seg.Italic = true
		case "strike":
			seg.Strike = true
		case "underline":
			seg.Underline = true
		case "code":
			seg.Code = true
		case "link":
			seg.Link = true
		case "textStyle":
			if c, _ := m.Attrs["color"].(string); strings.TrimSpace(c) != "" {
				seg.TextColor = strings.TrimSpace(c)
			}
		case "highlight":
			if c, _ := m.Attrs["color"].(string); strings.TrimSpace(c) != "" {
				seg.HighlightBg = strings.TrimSpace(c)
			} else {
				seg.HighlightBg = "yellow"
			}
		}
	}
	return seg
}

func previewSegStyleEqual(a, b PreviewInlineSeg) bool {
	return a.IsMath == b.IsMath &&
		a.Bold == b.Bold &&
		a.Italic == b.Italic &&
		a.Strike == b.Strike &&
		a.Underline == b.Underline &&
		a.Code == b.Code &&
		a.Link == b.Link &&
		a.NoteLink == b.NoteLink &&
		a.TextColor == b.TextColor &&
		a.HighlightBg == b.HighlightBg
}

func previewSegHasRich(s PreviewInlineSeg) bool {
	return s.IsMath || s.Bold || s.Italic || s.Strike || s.Underline || s.Code || s.Link || s.NoteLink || s.TextColor != "" || s.HighlightBg != ""
}

func extractPreviewInlineContent(n rawPreviewNode, maxRunes int, prefix string) (string, []PreviewInlineSeg) {
	var raw []PreviewInlineSeg
	appendSeg := func(seg PreviewInlineSeg) {
		if seg.Text == "" {
			return
		}
		if !seg.IsMath && len(raw) > 0 && !raw[len(raw)-1].IsMath && previewSegStyleEqual(raw[len(raw)-1], seg) {
			raw[len(raw)-1].Text += seg.Text
			return
		}
		raw = append(raw, seg)
	}
	appendMath := func(latex string) {
		latex = strings.TrimSpace(latex)
		if latex == "" {
			return
		}
		raw = append(raw, PreviewInlineSeg{Text: latex, IsMath: true})
	}

	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
		switch node.Type {
		case "text":
			style := parsePreviewMarks(node.Marks)
			if style.Code {
				style.Text = node.Text
				appendSeg(style)
				return
			}
			for _, part := range scanPreviewDollarMath(node.Text) {
				if part.IsMath {
					appendMath(part.Text)
				} else {
					s := style
					s.Text = part.Text
					appendSeg(s)
				}
			}
		case "hardBreak":
			appendSeg(PreviewInlineSeg{Text: " "})
		case "inlineMath":
			if latex, _ := node.Attrs["latex"].(string); strings.TrimSpace(latex) != "" {
				appendMath(latex)
			}
		case "noteLink":
			lbl, _ := node.Attrs["label"].(string)
			if strings.TrimSpace(lbl) == "" {
				lbl, _ = node.Attrs["rawTarget"].(string)
			}
			if strings.TrimSpace(lbl) != "" {
				appendSeg(PreviewInlineSeg{Text: strings.TrimSpace(lbl), NoteLink: true})
			}
		default:
			for i, ch := range node.Content {
				if i > 0 && (ch.Type == "paragraph" || ch.Type == "heading") && len(raw) > 0 {
					appendSeg(PreviewInlineSeg{Text: " "})
				}
				walk(ch)
			}
		}
	}
	walk(n)

	return finalizePreviewInlines(raw, maxRunes, prefix)
}

func finalizePreviewInlines(raw []PreviewInlineSeg, maxRunes int, prefix string) (string, []PreviewInlineSeg) {
	norm := make([]PreviewInlineSeg, 0, len(raw))
	hasRich := false
	for _, seg := range raw {
		if seg.IsMath {
			if strings.TrimSpace(seg.Text) == "" {
				continue
			}
			hasRich = true
			norm = append(norm, seg)
			continue
		}
		cleaned := collapsePreviewWhitespace(seg.Text)
		if cleaned == "" {
			continue
		}
		if previewSegHasRich(seg) {
			hasRich = true
		}
		seg.Text = cleaned
		if len(norm) > 0 && !norm[len(norm)-1].IsMath && previewSegStyleEqual(norm[len(norm)-1], seg) {
			norm[len(norm)-1].Text = collapsePreviewWhitespace(norm[len(norm)-1].Text + seg.Text)
		} else {
			norm = append(norm, seg)
		}
	}
	for len(norm) > 0 && !norm[0].IsMath {
		norm[0].Text = strings.TrimLeftFunc(norm[0].Text, unicode.IsSpace)
		if norm[0].Text == "" {
			norm = norm[1:]
		} else {
			break
		}
	}
	for len(norm) > 0 && !norm[len(norm)-1].IsMath {
		norm[len(norm)-1].Text = strings.TrimRightFunc(norm[len(norm)-1].Text, unicode.IsSpace)
		if norm[len(norm)-1].Text == "" {
			norm = norm[:len(norm)-1]
		} else {
			break
		}
	}
	if len(norm) == 0 {
		return "", nil
	}
	if prefix != "" {
		norm = append([]PreviewInlineSeg{{Text: prefix}}, norm...)
	}

	var plainB strings.Builder
	var out []PreviewInlineSeg
	remaining := maxRunes
	if remaining <= 0 {
		remaining = 96
	}
	for _, seg := range norm {
		if remaining <= 0 {
			break
		}
		rc := utf8.RuneCountInString(seg.Text)
		if rc <= remaining {
			plainB.WriteString(seg.Text)
			if hasRich {
				out = append(out, seg)
			}
			remaining -= rc
		} else {
			if seg.IsMath {
				break
			}
			cut := truncatePreviewRunes(seg.Text, remaining)
			plainB.WriteString(cut)
			if hasRich && cut != "" {
				cp := seg
				cp.Text = cut
				out = append(out, cp)
			}
			remaining = 0
		}
	}
	plain := strings.TrimSpace(plainB.String())
	if !hasRich {
		return plain, nil
	}
	return plain, out
}

func collapsePreviewWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
		} else {
			b.WriteRune(r)
			inSpace = false
		}
	}
	return b.String()
}

func scanPreviewDollarMath(s string) []PreviewInlineSeg {
	if !strings.ContainsRune(s, '$') {
		return []PreviewInlineSeg{{Text: s}}
	}
	var out []PreviewInlineSeg
	n := len(s)
	i := 0
	plainStart := 0
	for i < n {
		if s[i] != '$' {
			i++
			continue
		}
		if i > 0 && s[i-1] == '\\' {
			i++
			continue
		}
		if i+1 < n && s[i+1] == '$' {
			i += 2
			continue
		}
		if i+1 < n && (s[i+1] == ' ' || s[i+1] == '\t') {
			i++
			continue
		}
		closeIdx := -1
		for j := i + 1; j < n; j++ {
			if s[j] == '\n' {
				break
			}
			if s[j] == '$' && s[j-1] != '\\' {
				if j > i+1 && s[j-1] != ' ' && s[j-1] != '\t' {
					closeIdx = j
				}
				break
			}
		}
		if closeIdx > i+1 {
			if i > plainStart {
				out = append(out, PreviewInlineSeg{Text: s[plainStart:i]})
			}
			out = append(out, PreviewInlineSeg{Text: s[i+1 : closeIdx], IsMath: true})
			i = closeIdx + 1
			plainStart = i
			continue
		}
		i++
	}
	if plainStart < n {
		out = append(out, PreviewInlineSeg{Text: s[plainStart:]})
	}
	return out
}

func splitPreviewLines(raw string, maxLines int) []string {
	if maxLines <= 0 {
		return nil
	}
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	parts := strings.Split(raw, "\n")
	out := make([]string, 0, min(maxLines, len(parts)))
	for _, ln := range parts {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			continue
		}
		out = append(out, truncatePreviewRunes(trimmed, 60))
		if len(out) >= maxLines {
			break
		}
	}
	return out
}

func previewIntAttr(attrs map[string]any, key string, fallback int) int {
	if attrs == nil {
		return fallback
	}
	switch v := attrs[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return fallback
	}
}

func truncatePreviewRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if maxRunes <= 1 {
		return string(r[:maxRunes])
	}
	return strings.TrimRightFunc(string(r[:maxRunes-1]), unicode.IsSpace) + "…"
}

func extractSVGPreviewTitle(raw string) string {
	if m := svgTitleTagRe.FindStringSubmatch(raw); len(m) == 2 {
		cleaned := strings.Join(strings.Fields(m[1]), " ")
		if cleaned != "" {
			return cleaned
		}
	}
	return "SVG Diagram"
}

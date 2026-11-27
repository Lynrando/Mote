package editor

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	noteLinkScheme       = "mote-notelink:"
	inlineMathScheme     = "mote-inlinemath:"
	noteLinkTagRes       = "nl:res:"
	noteLinkTagUnres     = "nl:unres:"
	inlineMathTag        = "im:"
	noteLinkIconPadStart = float32(15)
)

// inlineRegistry preserves rich metadata (noteLink attrs, inlineMath latex, extra mark attrs,
// unknown inline nodes, and exact hex colors) across richtext.Document round-trips for a block.
type inlineRegistry struct {
	noteLinks    map[string]InlineNode
	inlineMaths  map[string]InlineNode
	unknownNodes map[string]InlineNode
	linkExtra    map[string]map[string]any // href -> extra attrs
	colorHex     map[ui.Color]string       // ui.Color -> canonical persisted hex
	bgHex        map[ui.Color]string       // highlight ui.Color -> canonical persisted hex
	seq          int
}

func newInlineRegistry() *inlineRegistry {
	return &inlineRegistry{
		noteLinks:    make(map[string]InlineNode),
		inlineMaths:  make(map[string]InlineNode),
		unknownNodes: make(map[string]InlineNode),
		linkExtra:    make(map[string]map[string]any),
		colorHex:     make(map[ui.Color]string),
		bgHex:        make(map[ui.Color]string),
	}
}

func (r *inlineRegistry) nextKey(prefix string) string {
	r.seq++
	return prefix + strconv.Itoa(r.seq)
}

// blockRichState caches the mygo/ui/richtext.Document for an inline-bearing BlockNode.
type blockRichState struct {
	doc          *richtext.Document
	reg          *inlineRegistry
	syncedVer    uint64
	darkCached   bool
	spansVersion int
	lastDigest   string
}

func newBlockRichState(inlines []InlineNode, p theme.Palette) *blockRichState {
	reg := newInlineRegistry()
	txt := InlinesToRichText(inlines, p, reg)
	doc := richtext.NewDocument(txt)
	return &blockRichState{
		doc:        doc,
		reg:        reg,
		syncedVer:  doc.Version(),
		darkCached: p.Dark,
	}
}

// InlinesToRichText converts Mote ProseMirror InlineNodes into a mygo/ui/richtext.Text
// while recording exact metadata in reg so RichTextToInlines is lossless.
func InlinesToRichText(inlines []InlineNode, p theme.Palette, reg *inlineRegistry) richtext.Text {
	if reg == nil {
		reg = newInlineRegistry()
	}
	if len(inlines) == 0 {
		return richtext.Text{}
	}
	var runs []richtext.Run
	for _, in := range inlines {
		switch in.Type {
		case "text":
			if in.Text == "" {
				continue
			}
			attrs := marksToRichAttrs(in.Marks, p, reg)
			runs = append(runs, richtext.Run{Text: in.Text, Attributes: attrs})
		case "hardBreak":
			runs = append(runs, richtext.Run{Text: "\n"})
		case "noteLink":
			key := reg.nextKey("nl_")
			reg.noteLinks[key] = in.Clone()
			display := noteLinkDisplayLabel(in.Attrs)
			if display == "" {
				display = "未命名笔记"
			}
			resolved := strings.TrimSpace(attrStr(in.Attrs, "targetId")) != ""
			tag := noteLinkTagUnres + key
			if resolved {
				tag = noteLinkTagRes + key
			}
			runs = append(runs, richtext.Run{
				Text: display,
				Attributes: richtext.Attributes{
					Tag:  tag,
					Link: noteLinkScheme + key,
				},
			})
		case "inlineMath":
			key := reg.nextKey("im_")
			cp := in.Clone()
			reg.inlineMaths[key] = cp
			latex := strings.TrimSpace(attrStr(cp.Attrs, "latex"))
			att := makeInlineMathAttachment(key, latex, p)
			runs = append(runs, richtext.Run{
				Text: string(richtext.ObjectReplacement),
				Attributes: richtext.Attributes{
					Tag:        inlineMathTag + key,
					Link:       inlineMathScheme + key,
					Attachment: att,
				},
			})
		default:
			if len(in.RawJSON) > 0 {
				key := reg.nextKey("uk_")
				reg.unknownNodes[key] = in.Clone()
				att := &richtext.Attachment{
					Width:  48,
					Height: 20,
					Name:   in.Type,
					Data:   key,
					Draw: func(pt *ui.Painter, r ui.Rect) {
						pt.Fill(r, p.BgSubtle, 4)
						pt.Stroke(r, p.Border, 4, 0.5)
						pt.Text(r.X+4, r.Y+3, in.Type, 11, p.TextTertiary)
					},
				}
				runs = append(runs, richtext.Run{
					Text:       string(richtext.ObjectReplacement),
					Attributes: richtext.Attributes{Attachment: att},
				})
			}
		}
	}
	if len(runs) == 0 {
		return richtext.Text{}
	}
	return richtext.TextOf(richtext.Paragraph{Runs: runs})
}

var inlineMathPrettyReplacer = strings.NewReplacer(
	`\alpha`, "α", `\beta`, "β", `\gamma`, "γ", `\delta`, "δ",
	`\epsilon`, "ε", `\theta`, "θ", `\lambda`, "λ", `\mu`, "μ",
	`\pi`, "π", `\sigma`, "σ", `\phi`, "φ", `\omega`, "ω",
	`\Delta`, "Δ", `\Sigma`, "Σ", `\Omega`, "Ω",
	`\infty`, "∞", `\pm`, "±", `\times`, "×", `\div`, "÷",
	`\cdot`, "·", `\leq`, "≤", `\geq`, "≥", `\neq`, "≠",
	`\approx`, "≈", `\to`, "→", `\rightarrow`, "→", `\leftarrow`, "←",
	`\sum`, "∑", `\int`, "∫", `\sqrt`, "√",
	`^0`, "⁰", `^1`, "¹", `^2`, "²", `^3`, "³", `^4`, "⁴",
	`^5`, "⁵", `^6`, "⁶", `^7`, "⁷", `^8`, "⁸", `^9`, "⁹",
	`^n`, "ⁿ", `^i`, "ⁱ",
	`_0`, "₀", `_1`, "₁", `_2`, "₂", `_3`, "₃", `_i`, "ᵢ", `_n`, "ₙ",
)

func formatInlineMathDisplay(latex string) string {
	s := strings.TrimSpace(latex)
	if s == "" {
		return "f(x)"
	}
	return inlineMathPrettyReplacer.Replace(s)
}

func makeInlineMathAttachment(key, latex string, p theme.Palette) *richtext.Attachment {
	displayText := formatInlineMathDisplay(latex)
	font := ui.Font{Size: 13.5, Italic: true}
	tl := ui.ShapeText(displayText, font, 0)
	tw, th := tl.Size()
	w := max(float32(28), min(float32(320), tw+14))
	h := max(float32(20), th+4)
	return &richtext.Attachment{
		Width:  w,
		Height: h,
		Name:   "$" + strings.TrimSpace(latex) + "$",
		Data:   key,
		Draw: func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(r, p.BgInlineCode, 4)
			pt.Stroke(r, p.BorderCode, 4, 0.5)
			dx := r.X + max(float32(4), (r.W-tw)/2)
			dy := r.Y + max(float32(1), (r.H-th)/2)
			pt.TextLayout(tl, dx, dy, p.Text)
		},
	}
}

// RichTextToInlines converts an edited richtext.Text back into lossless Mote ProseMirror InlineNodes.
func RichTextToInlines(t richtext.Text, p theme.Palette, reg *inlineRegistry) []InlineNode {
	if t.Len() == 0 {
		return nil
	}
	var out []InlineNode
	firstPara := true
	for _, para := range t.Paragraphs() {
		if !firstPara {
			out = append(out, InlineNode{Type: "hardBreak"})
		}
		firstPara = false
		for _, r := range para.Runs {
			if r.Text == "" {
				continue
			}
			// Handle inline attachments (inlineMath or unknown inline nodes).
			if r.Attributes.Attachment != nil {
				if key, ok := r.Attributes.Attachment.Data.(string); ok && reg != nil {
					if im, exists := reg.inlineMaths[key]; exists {
						out = append(out, im.Clone())
						continue
					}
					if uk, exists := reg.unknownNodes[key]; exists {
						out = append(out, uk.Clone())
						continue
					}
				}
				continue
			}
			// Handle noteLink pills.
			if strings.HasPrefix(r.Attributes.Link, noteLinkScheme) {
				key := strings.TrimPrefix(r.Attributes.Link, noteLinkScheme)
				if reg != nil {
					if nl, exists := reg.noteLinks[key]; exists {
						cp := nl.Clone()
						out = append(out, cp)
						continue
					}
				}
			}
			if strings.HasPrefix(r.Attributes.Tag, noteLinkTagRes) || strings.HasPrefix(r.Attributes.Tag, noteLinkTagUnres) {
				key := strings.TrimPrefix(strings.TrimPrefix(r.Attributes.Tag, noteLinkTagRes), noteLinkTagUnres)
				if reg != nil {
					if nl, exists := reg.noteLinks[key]; exists {
						out = append(out, nl.Clone())
						continue
					}
				}
			}
			marks := richAttrsToMarks(r.Attributes, p, reg)
			// Coalesce adjacent text runs with identical marks.
			if n := len(out); n > 0 && out[n-1].Type == "text" && marksEqual(out[n-1].Marks, marks) {
				out[n-1].Text += r.Text
				continue
			}
			out = append(out, InlineNode{
				Type:  "text",
				Text:  r.Text,
				Marks: marks,
			})
		}
	}
	return out
}

func marksToRichAttrs(marks []Mark, p theme.Palette, reg *inlineRegistry) richtext.Attributes {
	var a richtext.Attributes
	for _, m := range marks {
		switch m.Type {
		case "bold":
			a.Weight = 700
		case "italic":
			a.Italic = true
		case "underline":
			a.Underline = true
		case "strike":
			a.Strikethrough = true
		case "code":
			a.Code = true
		case "link":
			href := attrStr(m.Attrs, "href")
			if href != "" {
				a.Link = href
				if len(m.Attrs) > 1 && reg != nil {
					reg.linkExtra[href] = cloneAttrMap(m.Attrs)
				}
			}
		case "textStyle":
			if hex := strings.TrimSpace(attrStr(m.Attrs, "color")); hex != "" {
				col := resolveTextColor(hex, p)
				a.Color = col
				if reg != nil {
					reg.colorHex[col] = hex
				}
			}
		case "highlight":
			if hex := strings.TrimSpace(attrStr(m.Attrs, "color")); hex != "" {
				col := resolveHighlightColor(hex, p)
				a.Background = col
				if reg != nil {
					reg.bgHex[col] = hex
				}
			} else {
				// Default highlight swatch (sun yellow).
				col := p.HighlightColors[0].Color
				a.Background = col
				if reg != nil {
					reg.bgHex[col] = p.HighlightColors[0].Hex
				}
			}
		}
	}
	return a
}

func richAttrsToMarks(a richtext.Attributes, p theme.Palette, reg *inlineRegistry) []Mark {
	var marks []Mark
	if a.Bold() {
		marks = append(marks, Mark{Type: "bold"})
	}
	if a.Italic {
		marks = append(marks, Mark{Type: "italic"})
	}
	if a.Strikethrough {
		marks = append(marks, Mark{Type: "strike"})
	}
	if a.Underline {
		marks = append(marks, Mark{Type: "underline"})
	}
	if a.Code {
		marks = append(marks, Mark{Type: "code"})
	}
	if a.Link != "" && !strings.HasPrefix(a.Link, noteLinkScheme) && !strings.HasPrefix(a.Link, inlineMathScheme) {
		attrs := map[string]any{"href": a.Link}
		if reg != nil {
			if extra, ok := reg.linkExtra[a.Link]; ok {
				attrs = cloneAttrMap(extra)
				attrs["href"] = a.Link
			}
		}
		marks = append(marks, Mark{Type: "link", Attrs: attrs})
	}
	if a.Color.A > 0 {
		hex := canonicalColorHex(a.Color, p.TextColors, reg, false)
		if hex != "" {
			marks = append(marks, Mark{Type: "textStyle", Attrs: map[string]any{"color": hex}})
		}
	}
	if a.Background.A > 0 {
		hex := canonicalColorHex(a.Background, p.HighlightColors, reg, true)
		if hex != "" {
			marks = append(marks, Mark{Type: "highlight", Attrs: map[string]any{"color": hex}})
		}
	}
	return marks
}

func canonicalColorHex(c ui.Color, swatches []theme.ColorSwatch, reg *inlineRegistry, isBg bool) string {
	if reg != nil {
		if isBg {
			if h, ok := reg.bgHex[c]; ok {
				return h
			}
		} else {
			if h, ok := reg.colorHex[c]; ok {
				return h
			}
		}
	}
	for _, sw := range swatches {
		if sw.Color == c && sw.Hex != "" {
			return sw.Hex
		}
	}
	if c.A == 0 {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func resolveTextColor(hex string, p theme.Palette) ui.Color {
	for _, sw := range p.TextColors {
		if sw.Hex != "" && strings.EqualFold(sw.Hex, hex) {
			return sw.Color
		}
	}
	if c, ok := parseHexColor(hex); ok {
		return c
	}
	return p.Text
}

func resolveHighlightColor(hex string, p theme.Palette) ui.Color {
	for _, sw := range p.HighlightColors {
		if sw.Hex != "" && strings.EqualFold(sw.Hex, hex) {
			return sw.Color
		}
	}
	if c, ok := parseHexColor(hex); ok {
		if p.Dark && c.A == 255 {
			return ui.RGBA(c.R, c.G, c.B, 0.32)
		}
		return c
	}
	if len(p.HighlightColors) > 0 {
		return p.HighlightColors[0].Color
	}
	return ui.RGBA(254, 240, 138, 0.5)
}

func parseHexColor(s string) (ui.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) != 3 && len(h) != 6 && len(h) != 8 {
		return ui.Color{}, false
	}
	var vals [8]uint8
	for i := 0; i < len(h); i++ {
		ch := h[i]
		switch {
		case '0' <= ch && ch <= '9':
			vals[i] = ch - '0'
		case 'a' <= ch && ch <= 'f':
			vals[i] = ch - 'a' + 10
		case 'A' <= ch && ch <= 'F':
			vals[i] = ch - 'A' + 10
		default:
			return ui.Color{}, false
		}
	}
	switch len(h) {
	case 3:
		return ui.Color{R: vals[0] * 17, G: vals[1] * 17, B: vals[2] * 17, A: 255}, true
	case 6:
		return ui.Color{R: vals[0]<<4 | vals[1], G: vals[2]<<4 | vals[3], B: vals[4]<<4 | vals[5], A: 255}, true
	default:
		return ui.Color{R: vals[0]<<4 | vals[1], G: vals[2]<<4 | vals[3], B: vals[4]<<4 | vals[5], A: vals[6]<<4 | vals[7]}, true
	}
}

func marksEqual(a, b []Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || string(a[i].RawJSON) != string(b[i].RawJSON) {
			return false
		}
		if len(a[i].Attrs) != len(b[i].Attrs) {
			return false
		}
		for k, v := range a[i].Attrs {
			if fmt.Sprint(b[i].Attrs[k]) != fmt.Sprint(v) {
				return false
			}
		}
	}
	return true
}

func attrStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func noteLinkDisplayLabel(attrs map[string]any) string {
	label := strings.TrimSpace(attrStr(attrs, "label"))
	if label == "" {
		label = strings.TrimSpace(attrStr(attrs, "rawTarget"))
	}
	heading := strings.TrimSpace(attrStr(attrs, "heading"))
	if heading != "" {
		return label + " › " + heading
	}
	return label
}

func unresolvedNoteLinkColors(dark bool) (fg ui.Color, deco ui.Color) {
	if dark {
		return ui.Hex("#7da0d6"), ui.RGBA(125, 160, 214, 0.50)
	}
	return ui.Hex("#5e7eb5"), ui.RGBA(94, 126, 181, 0.50)
}

// StyleNoteLinkSpan styles a richtext Tag span for Quiet.md inline [[wikilink]] / @mention links
// (clean blue link text with reserved leading room for a micro doc/whiteboard icon, zero heavy pill fill)
// and suppresses link underlines on inlineMath attachments.
func StyleNoteLinkSpan(tag string, s *ui.Span, p theme.Palette) {
	switch {
	case strings.HasPrefix(tag, inlineMathTag):
		s.Underline = false
		s.DottedUnderline = false
		s.Color = p.Text
		s.Background = ui.Transparent
	case strings.HasPrefix(tag, noteLinkTagRes):
		s.Underline = false
		s.DottedUnderline = false
		s.Color = p.Link
		s.Background = ui.Transparent
		s.Radius = 0
		s.PaddingX = 1
		s.PaddingY = 0
		s.PaddingStart = noteLinkIconPadStart
	case strings.HasPrefix(tag, noteLinkTagUnres):
		fg, deco := unresolvedNoteLinkColors(p.Dark)
		s.Underline = false
		s.DottedUnderline = true
		s.DecorationColor = deco
		s.Color = fg
		s.Background = ui.Transparent
		s.Radius = 0
		s.PaddingX = 1
		s.PaddingY = 0
		s.PaddingStart = noteLinkIconPadStart
	}
}

// --- Markdown Instant Shortcuts ---

var (
	shortcutOrderedRe = regexp.MustCompile(`^(\d+)\.\s+(.*)$`)
	shortcutCodeRe    = regexp.MustCompile("^```([a-zA-Z0-9_+#.-]*)\\s*$")
	inlineCurrencyRe  = regexp.MustCompile(`^\d+(?:,\d{3})*(?:\.\d+)?$`)
)

// MarkdownShortcutResult describes an instant Markdown block conversion triggered by user input.
type MarkdownShortcutResult struct {
	Matched    bool
	TargetKind string // "h1".."h4", "toggleH1".."toggleH4", "blockquote", "bulletList", "orderedList", "taskList", "codeBlock", "horizontalRule", "blockMath"
	Remaining  string // remaining text after stripping the shortcut prefix
	Language   string // for codeBlock
	StartNum   int    // for orderedList
	Checked    bool   // for taskList
}

// DetectMarkdownBlockShortcut checks whether a paragraph's line-start text matches one of
// Quiet.md's instant Markdown shortcuts:
//   - `# `..`#### ` -> H1..H4
//   - `># `..`>#### ` -> Toggle H1..H4
//   - `> ` -> Blockquote
//   - `- ` / `* ` -> Bullet list
//   - `1. ` -> Ordered list
//   - `[] ` / `[ ] ` / `[x] ` -> Task list
//   - “ ```lang ” -> Code block
//   - `---` -> Horizontal rule
//   - `$$` -> Block math
func DetectMarkdownBlockShortcut(line string) MarkdownShortcutResult {
	// Toggle headings: ># .. >#### (must check before blockquote "> ")
	for lvl := 4; lvl >= 1; lvl-- {
		prefix := ">" + strings.Repeat("#", lvl) + " "
		if strings.HasPrefix(line, prefix) {
			return MarkdownShortcutResult{
				Matched:    true,
				TargetKind: fmt.Sprintf("toggleH%d", lvl),
				Remaining:  line[len(prefix):],
			}
		}
	}
	// Headings: # .. ####
	for lvl := 4; lvl >= 1; lvl-- {
		prefix := strings.Repeat("#", lvl) + " "
		if strings.HasPrefix(line, prefix) {
			return MarkdownShortcutResult{
				Matched:    true,
				TargetKind: fmt.Sprintf("h%d", lvl),
				Remaining:  line[len(prefix):],
			}
		}
	}
	// Blockquote: "> "
	if strings.HasPrefix(line, "> ") {
		return MarkdownShortcutResult{
			Matched:    true,
			TargetKind: "blockquote",
			Remaining:  line[2:],
		}
	}
	// Task list: "[] ", "[ ] ", "[x] ", "[X] ", "- [ ] ", "- [x] "
	for _, prefix := range []string{"[] ", "[ ] ", "- [ ] "} {
		if strings.HasPrefix(line, prefix) {
			return MarkdownShortcutResult{
				Matched:    true,
				TargetKind: "taskList",
				Remaining:  line[len(prefix):],
				Checked:    false,
			}
		}
	}
	for _, prefix := range []string{"[x] ", "[X] ", "- [x] ", "- [X] "} {
		if strings.HasPrefix(line, prefix) {
			return MarkdownShortcutResult{
				Matched:    true,
				TargetKind: "taskList",
				Remaining:  line[len(prefix):],
				Checked:    true,
			}
		}
	}
	// Bullet list: "- " or "* "
	if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
		return MarkdownShortcutResult{
			Matched:    true,
			TargetKind: "bulletList",
			Remaining:  line[2:],
		}
	}
	// Ordered list: "1. "
	if m := shortcutOrderedRe.FindStringSubmatch(line); len(m) == 3 {
		start, err := strconv.Atoi(m[1])
		if err != nil || start < 1 {
			start = 1
		}
		return MarkdownShortcutResult{
			Matched:    true,
			TargetKind: "orderedList",
			StartNum:   start,
			Remaining:  m[2],
		}
	}
	// Fenced code block: ```lang
	trimmed := strings.TrimSpace(line)
	if m := shortcutCodeRe.FindStringSubmatch(trimmed); len(m) == 2 {
		return MarkdownShortcutResult{
			Matched:    true,
			TargetKind: "codeBlock",
			Language:   tiptap.NormalizeCodeLanguage(m[1]),
		}
	}
	// Horizontal rule: ---
	if trimmed == "---" || trimmed == "***" {
		return MarkdownShortcutResult{
			Matched:    true,
			TargetKind: "horizontalRule",
		}
	}
	// Block math: $$
	if trimmed == "$$" {
		return MarkdownShortcutResult{
			Matched:    true,
			TargetKind: "blockMath",
		}
	}
	return MarkdownShortcutResult{}
}

// ConvertInlineMathShortcut scans inlines for completed $latex$ spans (avoiding $$ and pure currency $100)
// and converts them into inlineMath InlineNodes. Returns (converted, changed).
func ConvertInlineMathShortcut(inlines []InlineNode) ([]InlineNode, bool) {
	changed := false
	var out []InlineNode
	for _, in := range inlines {
		if in.Type != "text" || !strings.Contains(in.Text, "$") || hasCodeMark(in.Marks) {
			out = append(out, in)
			continue
		}
		parts, did := splitInlineMathText(in.Text, in.Marks)
		if did {
			changed = true
			out = append(out, parts...)
		} else {
			out = append(out, in)
		}
	}
	return out, changed
}

func hasCodeMark(marks []Mark) bool {
	for _, m := range marks {
		if m.Type == "code" {
			return true
		}
	}
	return false
}

func splitInlineMathText(s string, marks []Mark) ([]InlineNode, bool) {
	var out []InlineNode
	changed := false
	n := len(s)
	last := 0
	for i := 0; i < n; i++ {
		if s[i] != '$' {
			continue
		}
		if i > 0 && (s[i-1] == '\\' || (s[i-1] >= '0' && s[i-1] <= '9')) {
			continue
		}
		if i+1 >= n || s[i+1] == '$' || s[i+1] == ' ' || s[i+1] == '\t' {
			continue
		}
		// Find closing $
		closeIdx := -1
		for j := i + 1; j < n; j++ {
			if s[j] == '\\' {
				j++
				continue
			}
			if s[j] == '$' {
				if j > i+1 && s[j-1] != ' ' && s[j-1] != '\t' && (j+1 >= n || (s[j+1] != '$' && (s[j+1] < '0' || s[j+1] > '9'))) {
					closeIdx = j
				}
				break
			}
		}
		if closeIdx <= i+1 {
			continue
		}
		inner := s[i+1 : closeIdx]
		if inlineCurrencyRe.MatchString(inner) {
			continue
		}
		if i > last {
			out = append(out, InlineNode{Type: "text", Text: s[last:i], Marks: cloneMarks(marks)})
		}
		out = append(out, InlineNode{
			Type:  "inlineMath",
			Attrs: map[string]any{"latex": inner},
		})
		changed = true
		i = closeIdx
		last = closeIdx + 1
	}
	if !changed {
		return nil, false
	}
	if last < n {
		out = append(out, InlineNode{Type: "text", Text: s[last:], Marks: cloneMarks(marks)})
	}
	return out, true
}

func cloneMarks(ms []Mark) []Mark {
	if len(ms) == 0 {
		return nil
	}
	out := make([]Mark, len(ms))
	for i, m := range ms {
		out[i] = m.Clone()
	}
	return out
}

// --- Trigger detection for "/", "[[", and "@" ---

// MenuTriggerKind identifies an inline completion trigger at the caret.
type MenuTriggerKind uint8

const (
	TriggerNone MenuTriggerKind = iota
	TriggerSlash
	TriggerWikilink
	TriggerMention
)

// TriggerMatch locates a completion trigger right before the caret (rune offsets).
type TriggerMatch struct {
	Kind       MenuTriggerKind
	StartRune  int    // rune offset where trigger token starts (e.g. '/', '[[', '@')
	EndRune    int    // current caret rune offset
	Query      string // text typed after trigger up to caret
	NotePart   string // for [[note#heading: portion before '#'
	HeadingPart string // for [[note#heading: portion after '#'
	HasHeading bool
}

// DetectInlineTrigger examines plain text before caretRune for active "/", "[[", or "@" triggers.
// "@" includes email protection so "alice@example.com" does NOT pop up the mention menu.
func DetectInlineTrigger(plain string, caretRune int) TriggerMatch {
	runes := []rune(plain)
	if caretRune <= 0 || caretRune > len(runes) {
		return TriggerMatch{}
	}
	before := runes[:caretRune]
	// Restrict scan to the current line (after the last newline).
	lineStart := 0
	for i := len(before) - 1; i >= 0; i-- {
		if before[i] == '\n' {
			lineStart = i + 1
			break
		}
	}
	line := before[lineStart:]

	// 1. Check "[[" wikilink trigger (allows spaces and '#' inside query, stops at ']]' or '[').
	for i := len(line) - 1; i >= 1; i-- {
		if line[i] == ']' && i > 0 && line[i-1] == ']' {
			break
		}
		if line[i] == '[' && line[i-1] == '[' {
			q := string(line[i+1:])
			if !strings.ContainsAny(q, "[]\n\r") {
				m := TriggerMatch{
					Kind:      TriggerWikilink,
					StartRune: lineStart + i - 1,
					EndRune:   caretRune,
					Query:     q,
				}
				if noteP, headP, ok := strings.Cut(q, "#"); ok {
					m.HasHeading = true
					m.NotePart = strings.TrimSpace(noteP)
					m.HeadingPart = strings.TrimSpace(headP)
				} else {
					m.NotePart = q
				}
				return m
			}
			break
		}
	}

	// 2. Check "@" mention trigger with email protection.
	for i := len(line) - 1; i >= 0; i-- {
		r := line[i]
		if unicode.IsSpace(r) {
			break
		}
		if r == '@' {
			// Email protection: reject if preceded by ASCII alphanumeric, '.', '_', '%', '+', '-'.
			if i > 0 && isEmailLocalChar(line[i-1]) {
				break
			}
			q := string(line[i+1:])
			m := TriggerMatch{
				Kind:      TriggerMention,
				StartRune: lineStart + i,
				EndRune:   caretRune,
				Query:     q,
			}
			if noteP, headP, ok := strings.Cut(q, "#"); ok {
				m.HasHeading = true
				m.NotePart = strings.TrimSpace(noteP)
				m.HeadingPart = strings.TrimSpace(headP)
			} else {
				m.NotePart = q
			}
			return m
		}
	}

	// 3. Check "/" slash command trigger (at line start or after whitespace, single token).
	for i := len(line) - 1; i >= 0; i-- {
		r := line[i]
		if unicode.IsSpace(r) {
			break
		}
		if r == '/' {
			if i == 0 || unicode.IsSpace(line[i-1]) {
				return TriggerMatch{
					Kind:      TriggerSlash,
					StartRune: lineStart + i,
					EndRune:   caretRune,
					Query:     string(line[i+1:]),
				}
			}
			break
		}
	}

	return TriggerMatch{}
}

func isEmailLocalChar(r rune) bool {
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
		return true
	}
	switch r {
	case '.', '_', '%', '+', '-':
		return true
	}
	return false
}

// HighlightSpansForMatches splits spans across find-match rune ranges [Start, End) and applies
// Quiet amber/blue search highlights.
func HighlightSpansForMatches(spans []ui.Span, paraStartRune int, matches []FindMatch, activeMatchIdx int, p theme.Palette) []ui.Span {
	if len(matches) == 0 || len(spans) == 0 {
		return spans
	}
	normalBg := ui.RGBA(250, 204, 21, 0.34)
	activeBg := ui.RGBA(249, 115, 22, 0.48)
	if p.Dark {
		normalBg = ui.RGBA(250, 204, 21, 0.28)
		activeBg = ui.RGBA(249, 115, 22, 0.55)
	}
	var out []ui.Span
	cursor := paraStartRune
	for _, sp := range spans {
		runes := []rune(sp.Text)
		n := len(runes)
		spanStart := cursor
		spanEnd := cursor + n
		cursor = spanEnd

		// Collect overlapping matches in this span.
		type seg struct {
			a, b   int
			active bool
		}
		var hits []seg
		for _, m := range matches {
			if m.EndRune <= spanStart || m.StartRune >= spanEnd {
				continue
			}
			a := max(m.StartRune, spanStart) - spanStart
			b := min(m.EndRune, spanEnd) - spanStart
			if a < b {
				hits = append(hits, seg{a: a, b: b, active: m.GlobalIndex == activeMatchIdx})
			}
		}
		if len(hits) == 0 {
			out = append(out, sp)
			continue
		}
		pos := 0
		for _, h := range hits {
			if h.a > pos {
				piece := sp
				piece.Text = string(runes[pos:h.a])
				out = append(out, piece)
			}
			if h.b > h.a {
				piece := sp
				piece.Text = string(runes[max(pos, h.a):h.b])
				if h.active {
					piece.Background = activeBg
				} else {
					piece.Background = normalBg
				}
				piece.Radius = 3
				out = append(out, piece)
			}
			if h.b > pos {
				pos = h.b
			}
		}
		if pos < n {
			piece := sp
			piece.Text = string(runes[pos:])
			out = append(out, piece)
		}
	}
	return out
}

package editor

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

var commentAutoURLRe = regexp.MustCompile(`https?://[^\s<>()\[\]"'` + "`" + `]+`)

// CommentBodyOptions configures read-only Notion-style Markdown rendering for a comment message.
type CommentBodyOptions struct {
	FontSize   float32
	LineHeight float32
	TextColor  ui.Color
	MutedColor ui.Color
	MaxWidth   float32
}

// CommentComposerConfig configures a Notion-style WYSIWYG rich-text comment composer/editor
// backed by canonical GFM Markdown stored inside Draft.
type CommentComposerConfig struct {
	Key          string
	Draft        *string
	Label        string
	Placeholder  string
	FontSize     float32
	LineHeight   float32
	MinLines     int
	MaxLines     int
	WrapWidth    float32
	PadX         float32
	PadY         float32
	AutoFocus    *bool
	ClearOnEsc   bool
	ShowFmtStrip bool // when true, renders compact formatting strip inline below/inside edit box
	OnSubmit     func()
	OnEscape     func()
	OnInvalidate func()
	TrackOverlay func(ui.Element)
}

// CommentComposerResult reports live focus and overlay interaction flags for the caller.
type CommentComposerResult struct {
	Element     ui.Element
	Focused     bool
	FocusLeft   bool
	HasDraft    bool
	OverlayOpen bool // true while the floating selection toolbar or inline link bar is active
}

type commentComposerLocal struct {
	doc          *richtext.Document
	lastSyncedMD string
	lastVer      uint64
	linkOpen     bool
	linkDraft    string
	linkFocus    bool
	linkLo       int
	linkHi       int
	linkHandle   ui.Handle
	returnFocus  bool
}

type commentCachedPara struct {
	style    richtext.ParagraphStyle
	flat     []commentFlatRun
	hasLink  bool
	codeText string
	codeSkip bool
}

type commentParsedCache struct {
	raw   string
	text  richtext.Text
	paras []commentCachedPara
}

func buildCommentCachedParas(text richtext.Text) []commentCachedPara {
	var rawParas []richtext.Paragraph
	for _, p := range text.Paragraphs() {
		rawParas = append(rawParas, p)
	}
	if len(rawParas) == 0 {
		return nil
	}
	out := make([]commentCachedPara, len(rawParas))
	for i := 0; i < len(rawParas); i++ {
		p := rawParas[i]
		if p.Style.CodeBlock {
			start := i
			var codeLines []string
			for i < len(rawParas) && rawParas[i].Style.CodeBlock {
				if len(rawParas[i].Runs) == 1 {
					codeLines = append(codeLines, rawParas[i].Runs[0].Text)
				} else {
					var lb strings.Builder
					for _, r := range rawParas[i].Runs {
						lb.WriteString(r.Text)
					}
					codeLines = append(codeLines, lb.String())
				}
				if i > start {
					out[i] = commentCachedPara{style: rawParas[i].Style, codeSkip: true}
				}
				i++
			}
			out[start] = commentCachedPara{
				style:    p.Style,
				codeText: strings.Join(codeLines, "\n"),
			}
			i--
			continue
		}
		flat, hasLink := flattenCommentRunsWithAutoLinks(p.Runs)
		out[i] = commentCachedPara{
			style:   p.Style,
			flat:    flat,
			hasLink: hasLink,
		}
	}
	return out
}

// NormalizeCommentLinkURL validates and normalizes a user-supplied link URL for comments.
// Only safe web/contact schemes (http, https, mailto, tel) are allowed.
func NormalizeCommentLinkURL(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if !strings.Contains(s, "://") &&
		!strings.HasPrefix(strings.ToLower(s), "mailto:") &&
		!strings.HasPrefix(strings.ToLower(s), "tel:") {
		if strings.ContainsRune(s, '.') && !strings.ContainsAny(s, " \t\r\n") {
			s = "https://" + s
		} else {
			return "", false
		}
	}
	u, err := url.Parse(s)
	if err != nil || u == nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return s, u.Host != ""
	case "mailto", "tel":
		return s, u.Opaque != "" || u.Path != ""
	default:
		return "", false
	}
}

func isCommentBlockSyntaxLine(trimmed string) bool {
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		return true
	}
	if strings.HasPrefix(trimmed, ">") {
		return true
	}
	if strings.HasPrefix(trimmed, "#") {
		i := 0
		for i < len(trimmed) && trimmed[i] == '#' {
			i++
		}
		if i >= 1 && i <= 6 && i < len(trimmed) && trimmed[i] == ' ' {
			return true
		}
	}
	if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
		return true
	}
	// Ordered list item: digits followed by ". " or ") "
	i := 0
	for i < len(trimmed) && trimmed[i] >= '0' && trimmed[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(trimmed) && (trimmed[i] == '.' || trimmed[i] == ')') && trimmed[i+1] == ' ' {
		return true
	}
	if trimmed == "---" || trimmed == "***" || trimmed == "___" {
		return true
	}
	return false
}

// preprocessCommentMarkdownLines upgrades single '\n' breaks between consecutive plain prose
// lines (outside fenced code blocks, lists, and blockquotes) into paragraph breaks so legacy
// Shift+Enter plain-text comments preserve every line break under CommonMark parsing.
func preprocessCommentMarkdownLines(raw string) string {
	norm := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	if !strings.ContainsRune(norm, '\n') {
		return norm
	}
	lines := strings.Split(norm, "\n")
	var b strings.Builder
	b.Grow(len(norm) + len(lines))

	var fenceChar byte
	fenceLen := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		inFenceBefore := fenceChar != 0
		if fenceChar != 0 {
			if len(trimmed) >= fenceLen && trimmed[0] == fenceChar {
				cnt := 0
				for cnt < len(trimmed) && trimmed[cnt] == fenceChar {
					cnt++
				}
				if cnt >= fenceLen && strings.TrimSpace(trimmed[cnt:]) == "" {
					fenceChar = 0
					fenceLen = 0
				}
			}
		} else if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			ch := trimmed[0]
			cnt := 0
			for cnt < len(trimmed) && trimmed[cnt] == ch {
				cnt++
			}
			if cnt >= 3 && (ch == '~' || strings.IndexByte(trimmed[cnt:], '`') < 0) {
				fenceChar = ch
				fenceLen = cnt
			}
		}

		if i > 0 {
			b.WriteByte('\n')
			prevTrim := strings.TrimSpace(lines[i-1])
			if !inFenceBefore && fenceChar == 0 && !isCommentBlockSyntaxLine(prevTrim) && !isCommentBlockSyntaxLine(trimmed) {
				b.WriteByte('\n')
			}
		}
		b.WriteString(line)
	}
	return b.String()
}

// ParseCommentMarkdown converts a stored comment Markdown (or legacy plain-text) body into
// attributed richtext.Text while preserving single-newline line breaks in plain prose.
func ParseCommentMarkdown(raw string) richtext.Text {
	if raw == "" {
		return richtext.Text{}
	}
	return richtext.ParseMarkdown(preprocessCommentMarkdownLines(raw))
}

// SerializeCommentMarkdown converts an edited comment richtext.Text back into compact GFM Markdown.
func SerializeCommentMarkdown(t richtext.Text) string {
	if strings.TrimSpace(t.String()) == "" {
		return ""
	}
	return strings.TrimRight(t.Markdown(), "\n")
}

type commentRichThemeKey struct {
	dark     bool
	uiFont   string
	monoFont string
	glass    bool
	fg       ui.Color
	muted    ui.Color
	link     ui.Color
	caret    ui.Color
	sel      ui.Color
	code     ui.Color
	codeBg   ui.Color
	border   ui.Color
	accent   ui.Color
	accentFg ui.Color
	padX     float32
	padY     float32
}

var (
	commentRichThemeMu    sync.RWMutex
	commentRichThemeCache = make(map[commentRichThemeKey]*richtext.Theme)
)

func commentRichThemeCached(padX, padY float32) *richtext.Theme {
	key := commentRichThemeKey{
		dark:     theme.Dark(),
		uiFont:   theme.UIFamily(),
		monoFont: theme.MonoFamily(),
		glass:    true,
		fg:       design.ColorForeground(),
		muted:    design.ColorPlaceholder(),
		link:     theme.Link(),
		caret:    theme.Caret(),
		sel:      theme.Selection(),
		code:     theme.CodeText(),
		codeBg:   theme.CodeChip(),
		border:   design.ColorBorder(),
		accent:   design.ColorBrandAccent(),
		accentFg: design.ColorBrandAccentForeground(),
		padX:     padX,
		padY:     padY,
	}
	commentRichThemeMu.RLock()
	if cached, ok := commentRichThemeCache[key]; ok {
		commentRichThemeMu.RUnlock()
		return cached
	}
	commentRichThemeMu.RUnlock()

	mutedFg := design.ColorMutedForeground()
	built := &richtext.Theme{
		Text:                key.fg,
		Muted:               key.muted,
		Link:                key.link,
		Caret:               key.caret,
		Selection:           key.sel,
		CodeFont:            key.monoFont,
		CodeSize:            0.88,
		Code:                key.code,
		CodeBackground:      key.codeBg,
		CodeBlockBackground: key.codeBg,
		CodeBlockRadius:     0.35,
		CodeBlockPadding:    [2]float32{0.55, 0.32},
		Padding:             [2]float32{padX, padY},
		ParagraphSpacing:    0.22,
		Indent:              1.35,
		Marker:              mutedFg,
		Checkbox:            key.accent,
		Checkmark:           key.accentFg,
		QuoteBar:            key.border,
		QuoteBarWidth:       2.5,
		QuoteText:           mutedFg,
		Headings: [6]richtext.HeadingStyle{
			{Size: 1.16, Weight: 600, Top: 0.25, Bottom: 0.12},
			{Size: 1.10, Weight: 600, Top: 0.20, Bottom: 0.10},
			{Size: 1.04, Weight: 600, Top: 0.16, Bottom: 0.08},
			{Size: 1.00, Weight: 600, Top: 0.12, Bottom: 0.06},
			{Size: 0.96, Weight: 600, Top: 0.10, Bottom: 0.04},
			{Size: 0.92, Weight: 600, Top: 0.08, Bottom: 0.04},
		},
	}
	commentRichThemeMu.Lock()
	if len(commentRichThemeCache) >= 32 {
		clear(commentRichThemeCache)
	}
	commentRichThemeCache[key] = built
	commentRichThemeMu.Unlock()
	return built
}

// CommentRichTheme builds (and caches) a compact Notion-style richtext.Theme adapted to Mote's active theme.
func CommentRichTheme() *richtext.Theme {
	return commentRichThemeCached(0, 0)
}

// EstimateCommentMarkdownHeight estimates display/composer height in DIPs before the first
// richtext.Document layout pass settles (ensuring frame-1 auto-grow for multi-line drafts).
func EstimateCommentMarkdownHeight(draft string, basePad, lineH float32, minLines, maxLines int, wrapW, fontSize float32) float32 {
	if minLines < 1 {
		minLines = 1
	}
	if maxLines < minLines {
		maxLines = minLines
	}
	norm := strings.ReplaceAll(strings.ReplaceAll(draft, "\r\n", "\n"), "\r", "\n")
	lines := strings.Count(norm, "\n") + 1
	if wrapW > 24 && strings.TrimSpace(norm) != "" {
		if tl := ui.ShapeText(norm, ui.Font{Family: theme.UIFamily(), Size: fontSize}, wrapW); tl != nil {
			if n := len(tl.Lines()); n > lines {
				lines = n
			}
		}
	}
	lines = max(minLines, min(maxLines, lines))
	return basePad + float32(lines-1)*lineH
}

// CommentBodyPlainPreview strips common Markdown markers into a clean plain-text preview
// suitable for accessibility labels and single-line summaries.
func CommentBodyPlainPreview(body string) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	plain := strings.TrimSpace(ParseCommentMarkdown(body).String())
	if plain == "" {
		return strings.TrimSpace(body)
	}
	return strings.ReplaceAll(plain, "\n", " ")
}

// RenderCommentMarkdown renders a read-only Notion-style formatted comment message supporting
// bold, italic, underline, strikethrough, inline code, clickable links (explicit & auto-linked),
// headings, bullet/numbered/task lists, blockquotes, and fenced code blocks.
func RenderCommentMarkdown(c *ui.Context, key, body string, opts CommentBodyOptions) ui.Element {
	fontSize := opts.FontSize
	if fontSize <= 0 {
		fontSize = 13
	}
	lineH := opts.LineHeight
	if lineH <= 0 {
		lineH = fontSize + 5
	}
	fg := opts.TextColor
	if fg.A == 0 {
		fg = design.ColorForeground()
	}
	muted := opts.MutedColor
	if muted.A == 0 {
		muted = design.ColorMutedForeground()
	}

	root := ui.Column(c).Key(key).FillWidth().MinWidth(0).Gap(3)
	cache := ui.Local(root, "md-cache", func() commentParsedCache { return commentParsedCache{} })
	if cache.raw != body {
		cache.raw = body
		cache.text = ParseCommentMarkdown(body)
		cache.paras = buildCommentCachedParas(cache.text)
	}

	paras := cache.paras
	if len(paras) == 0 {
		root.Children(func() {
			ui.Text(c, body).
				FillWidth().
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(fontSize).
				FixedLineHeight(lineH).
				TextColor(fg)
		})
		return root
	}

	codeFont := theme.MonoFamily()
	codeColor := theme.CodeText()
	codeBg := theme.CodeChip()
	linkColor := theme.Link()
	borderCol := design.ColorBorder()
	accentCol := design.ColorBrandAccent()

	root.Children(func() {
		var listNums []int
		prevList := false
		for i := 0; i < len(paras); i++ {
			p := paras[i]
			if p.codeSkip {
				continue
			}
			st := p.style

			// Group consecutive fenced code block paragraphs into one crisp rounded box.
			if st.CodeBlock {
				prevList = false
				listNums = listNums[:0]
				codeText := p.codeText
				codeBox := ui.Box(c).
					FillWidth().
					MinWidth(0).
					Padding(5, 8).
					Radius(6).
					Background(codeBg).
					Border(0.5, borderCol)
				codeBox.Children(func() {
					ui.Text(c, codeText).
						FillWidth().
						MinWidth(0).
						Font(codeFont).
						FontSize(max(10.5, fontSize*0.86)).
						FixedLineHeight(max(14, lineH-2)).
						TextColor(codeColor)
				})
				continue
			}

			if st.List == richtext.NoList {
				prevList = false
				listNums = listNums[:0]
			} else if !prevList {
				prevList = true
				listNums = listNums[:0]
			}

			paraFontSize := fontSize
			paraLineH := lineH
			paraWeight := 0
			paraColor := fg
			if st.Heading > 0 {
				paraWeight = 600
				switch st.Heading {
				case 1:
					paraFontSize = fontSize * 1.15
					paraLineH = lineH + 2
				case 2:
					paraFontSize = fontSize * 1.09
					paraLineH = lineH + 1
				default:
					paraFontSize = fontSize * 1.03
				}
			}
			if st.Quote {
				paraColor = muted
			}
			checkedStrike := st.List == richtext.Tasks && st.Checked
			if checkedStrike {
				paraColor = muted
			}

			renderRunsEl := func() {
				renderCommentFlatRuns(c, p.flat, p.hasLink, paraFontSize, paraLineH, paraWeight, paraColor, checkedStrike, codeFont, codeColor, codeBg, linkColor)
			}

			renderBody := func() {
				if st.List == richtext.NoList {
					renderRunsEl()
					return
				}
				indentLvl := max(0, min(4, st.Indent))
				leftPad := float32(indentLvl) * 12
				ui.Row(c).FillWidth().MinWidth(0).Padding(0, 0, 0, leftPad).Gap(6).AlignItems(ui.Start).Children(func() {
					switch st.List {
					case richtext.Numbers:
						for len(listNums) <= indentLvl {
							listNums = append(listNums, 0)
						}
						listNums = listNums[:indentLvl+1]
						listNums[indentLvl]++
						ui.Text(c, fmt.Sprintf("%d.", listNums[indentLvl])).
							SingleLine().
							Shrink(0).
							Font(theme.UIFamily()).
							FontSize(paraFontSize).
							FixedLineHeight(paraLineH).
							TextColor(muted)
					case richtext.Tasks:
						boxTop := max(0, (paraLineH-13)/2)
						chk := ui.Box(c).
							Margin(boxTop, 0, 0, 0).
							Size(13, 13).
							Radius(3).
							Center().
							Shrink(0)
						if st.Checked {
							chk.Background(accentCol)
							chk.Children(func() {
								design.Icon(c, "check", 9, design.ColorBrandAccentForeground())
							})
						} else {
							chk.Border(1.1, muted)
						}
					default:
						bullets := []string{"•", "◦", "▪"}
						ui.Text(c, bullets[indentLvl%len(bullets)]).
							SingleLine().
							Shrink(0).
							Font(theme.UIFamily()).
							FontSize(paraFontSize).
							FixedLineHeight(paraLineH).
							TextColor(muted)
					}
					ui.Box(c).Grow(1).MinWidth(0).Children(renderRunsEl)
				})
			}

			if st.Quote {
				depth := max(1, min(3, st.QuoteDepth))
				if depth == 0 {
					depth = 1
				}
				ui.Box(c).
					FillWidth().
					MinWidth(0).
					Padding(1, 0, 1, 8+float32(depth-1)*6).
					BorderWidth(0, 0, 0, 2.5).
					BorderColor(borderCol).
					Children(renderBody)
			} else {
				renderBody()
			}
		}
	})
	return root
}

type commentFlatRun struct {
	text   string
	attr   richtext.Attributes
	href   string
	isCode bool
}

func flattenCommentRunsWithAutoLinks(runs []richtext.Run) ([]commentFlatRun, bool) {
	out := make([]commentFlatRun, 0, len(runs))
	hasLink := false
	for _, r := range runs {
		if r.Text == "" {
			continue
		}
		if r.Attributes.Code {
			out = append(out, commentFlatRun{text: r.Text, attr: r.Attributes, isCode: true})
			continue
		}
		if r.Attributes.Link != "" {
			if norm, ok := NormalizeCommentLinkURL(r.Attributes.Link); ok {
				hasLink = true
				out = append(out, commentFlatRun{text: r.Text, attr: r.Attributes, href: norm})
				continue
			}
		}
		if !strings.Contains(r.Text, "http://") && !strings.Contains(r.Text, "https://") {
			out = append(out, commentFlatRun{text: r.Text, attr: r.Attributes})
			continue
		}
		locs := commentAutoURLRe.FindAllStringIndex(r.Text, -1)
		if len(locs) == 0 {
			out = append(out, commentFlatRun{text: r.Text, attr: r.Attributes})
			continue
		}
		pos := 0
		for _, loc := range locs {
			start, end := loc[0], loc[1]
			// Trim trailing sentence punctuation (e.g. "https://example.com.") from auto-linked URLs.
			for end > start {
				last := r.Text[end-1]
				if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' {
					end--
					continue
				}
				break
			}
			if start > pos {
				out = append(out, commentFlatRun{text: r.Text[pos:start], attr: r.Attributes})
			}
			rawURL := r.Text[start:end]
			if norm, ok := NormalizeCommentLinkURL(rawURL); ok {
				hasLink = true
				out = append(out, commentFlatRun{text: rawURL, attr: r.Attributes, href: norm})
			} else {
				out = append(out, commentFlatRun{text: rawURL, attr: r.Attributes})
			}
			pos = end
		}
		if pos < len(r.Text) {
			out = append(out, commentFlatRun{text: r.Text[pos:], attr: r.Attributes})
		}
	}
	return out, hasLink
}

func renderCommentParagraphRuns(
	c *ui.Context,
	runs []richtext.Run,
	fontSize, lineH float32,
	baseWeight int,
	baseColor ui.Color,
	checkedStrike bool,
	codeFont string,
	codeColor, codeBg, linkColor ui.Color,
) {
	flat, hasLink := flattenCommentRunsWithAutoLinks(runs)
	renderCommentFlatRuns(c, flat, hasLink, fontSize, lineH, baseWeight, baseColor, checkedStrike, codeFont, codeColor, codeBg, linkColor)
}

func renderCommentFlatRuns(
	c *ui.Context,
	flat []commentFlatRun,
	hasLink bool,
	fontSize, lineH float32,
	baseWeight int,
	baseColor ui.Color,
	checkedStrike bool,
	codeFont string,
	codeColor, codeBg, linkColor ui.Color,
) {
	if len(flat) == 0 {
		ui.Text(c, " ").
			Font(theme.UIFamily()).
			FontSize(fontSize).
			FixedLineHeight(lineH)
		return
	}

	buildSpan := func(fr commentFlatRun) ui.Span {
		sp := ui.Span{
			Text:          fr.text,
			Weight:        fr.attr.Weight,
			Italic:        fr.attr.Italic,
			Underline:     fr.attr.Underline,
			Strikethrough: fr.attr.Strikethrough || checkedStrike,
			Color:         fr.attr.Color,
			Background:    fr.attr.Background,
		}
		if sp.Weight == 0 && baseWeight > 0 {
			sp.Weight = baseWeight
		}
		if sp.Color.A == 0 {
			sp.Color = baseColor
		}
		if fr.isCode {
			sp.Font = codeFont
			sp.Size = max(10.5, fontSize*0.88)
			sp.Color = codeColor
			sp.Background = codeBg
			sp.Radius = max(3, sp.Size/4)
		}
		if fr.href != "" {
			sp.Color = linkColor
			sp.Underline = true
		}
		return sp
	}

	if !hasLink {
		spans := make([]ui.Span, 0, len(flat))
		for _, fr := range flat {
			spans = append(spans, buildSpan(fr))
		}
		rt := ui.RichText(c, spans...).
			FillWidth().
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(fontSize).
			FixedLineHeight(lineH).
			TextColor(baseColor)
		if baseWeight > 0 {
			rt.FontWeight(baseWeight)
		}
		return
	}

	rt := ui.RichText(c).
		FillWidth().
		MinWidth(0).
		Font(theme.UIFamily()).
		FontSize(fontSize).
		FixedLineHeight(lineH).
		TextColor(baseColor)
	if baseWeight > 0 {
		rt.FontWeight(baseWeight)
	}
	rt.Children(func() {
		for _, fr := range flat {
			if fr.href != "" {
				href := fr.href
				lnk := ui.Link(c, fr.text, href).
					Font(theme.UIFamily()).
					FontSize(fontSize).
					TextColor(linkColor).
					Cursor(ui.CursorPointer)
				if fr.attr.Weight > 0 {
					lnk.FontWeight(fr.attr.Weight)
				} else if baseWeight > 0 {
					lnk.FontWeight(baseWeight)
				}
				if fr.isCode {
					lnk.Font(codeFont).FontSize(max(10.5, fontSize*0.88))
				}
				if fr.attr.Italic {
					lnk.Italic()
				}
				if fr.attr.Strikethrough || checkedStrike {
					lnk.Strikethrough()
				}
				continue
			}
			ui.RichText(c, buildSpan(fr)).TextColor(baseColor)
		}
	})
}

// RenderCommentRichComposer renders a Notion-style WYSIWYG Markdown comment input with:
//   - live Markdown shortcuts (**bold**, *italic*, ~~strike~~, `code`, - list, 1. list, - [ ] task, > quote, ```)
//   - keyboard shortcuts (⌘B, ⌘I, ⌘U, ⌘⇧S / ⌘⇧X, ⌘E inline code, ⌘K link, ⌘⇧7/8/L lists, Shift+Enter newline)
//   - floating mini formatting toolbar when text is selected (or when editing a link via ⌘K)
//   - optional compact inline formatting strip (ShowFmtStrip) for mouse-first editing
func RenderCommentRichComposer(c *ui.Context, cfg CommentComposerConfig) CommentComposerResult {
	var res CommentComposerResult
	if cfg.Draft == nil {
		return res
	}
	fontSize := cfg.FontSize
	if fontSize <= 0 {
		fontSize = 13
	}
	lineH := cfg.LineHeight
	if lineH <= 0 {
		lineH = 18
	}
	minLines := max(1, cfg.MinLines)
	maxLines := max(minLines, cfg.MaxLines)
	wrapW := max(float32(60), cfg.WrapWidth)

	host := ui.Column(c).Key(cfg.Key + ":host").FillWidth().MinWidth(0).Gap(4)
	st := ui.Local(host, "rt-state", func() commentComposerLocal {
		doc := richtext.NewDocument(ParseCommentMarkdown(*cfg.Draft))
		return commentComposerLocal{
			doc:          doc,
			lastSyncedMD: *cfg.Draft,
			lastVer:      doc.Version(),
		}
	})

	// Keep document synchronized when the caller mutates *cfg.Draft externally
	// (e.g. clearing after submit, opening edit mode, or setting a test draft).
	externalDraftChanged := false
	if *cfg.Draft != st.lastSyncedMD {
		st.doc.SetText(ParseCommentMarkdown(*cfg.Draft))
		st.lastSyncedMD = *cfg.Draft
		st.lastVer = st.doc.Version()
		st.linkOpen = false
		st.linkDraft = ""
		externalDraftChanged = true
	}

	invalidate := func() {
		if cfg.OnInvalidate != nil {
			cfg.OnInvalidate()
		} else {
			c.Services().Invalidate()
		}
	}

	syncDocToDraft := func() {
		if st.doc.Version() != st.lastVer {
			md := SerializeCommentMarkdown(st.doc.Text())
			*cfg.Draft = md
			st.lastSyncedMD = md
			st.lastVer = st.doc.Version()
		}
	}

	openLinkEditor := func() {
		a, z := st.doc.Selection()
		lo, hi := min(a, z), max(a, z)
		if lo == hi {
			// If caret sits inside an existing link, keep it editable; otherwise prompt URL to insert.
			st.linkLo, st.linkHi = lo, hi
		} else {
			st.linkLo, st.linkHi = lo, hi
		}
		st.linkDraft = st.doc.Formatting().Link
		st.linkOpen = true
		st.linkFocus = true
		invalidate()
	}

	minH := float32(minLines)*lineH + 2*cfg.PadY
	maxH := float32(maxLines)*lineH + 2*cfg.PadY
	var boxH float32
	if ch, ok := st.doc.ContentHeight(); ok && ch > 0 {
		measured := ch + 2*cfg.PadY + 2
		// When the draft was updated externally to more lines, let estH expand on frame 1 immediately.
		if externalDraftChanged && strings.IndexByte(*cfg.Draft, '\n') >= 0 {
			estH := EstimateCommentMarkdownHeight(*cfg.Draft, lineH+2*cfg.PadY, lineH, minLines, maxLines, max(40, wrapW-2*cfg.PadX), fontSize)
			if estH > measured {
				measured = estH
			}
		}
		boxH = measured
	} else {
		boxH = EstimateCommentMarkdownHeight(*cfg.Draft, lineH+2*cfg.PadY, lineH, minLines, maxLines, max(40, wrapW-2*cfg.PadX), fontSize)
	}
	if boxH < minH {
		boxH = minH
	}
	if boxH > maxH {
		boxH = maxH
	}

	needScroll := boxH >= maxH-0.5
	rtTheme := commentRichThemeCached(cfg.PadX, cfg.PadY)

	opts := richtext.EditorOptions{
		Label:       cfg.Label,
		Placeholder: cfg.Placeholder,
		NoMarkdown:  false,
		NoScrollbar: !needScroll,
		Font: ui.Font{
			Family:     theme.UIFamily(),
			Size:       fontSize,
			LineHeight: lineH / fontSize,
		},
		Theme: rtTheme,
		OnLink: func(rawURL string) {
			if norm, ok := NormalizeCommentLinkURL(rawURL); ok && ui.SafeToOpen(norm) {
				c.Services().OpenURL(norm)
			}
		},
		OnLinkCommand: func() {
			openLinkEditor()
		},
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			if key == ui.KeyEscape {
				if st.linkOpen {
					st.linkOpen = false
					st.linkDraft = ""
					invalidate()
					return true
				}
				if cfg.ClearOnEsc {
					*cfg.Draft = ""
					st.doc.SetText(richtext.Text{})
					st.lastSyncedMD = ""
					st.lastVer = st.doc.Version()
				}
				if cfg.OnEscape != nil {
					cfg.OnEscape()
				}
				return true
			}
			// Cmd+Enter always submits (including inside fenced code blocks).
			if key == ui.KeyEnter && mods == ui.Cmd {
				syncDocToDraft()
				if strings.TrimSpace(*cfg.Draft) != "" && cfg.OnSubmit != nil {
					cfg.OnSubmit()
					if *cfg.Draft == "" {
						st.doc.SetText(richtext.Text{})
						st.lastSyncedMD = ""
						st.lastVer = st.doc.Version()
					}
				}
				return true
			}
			// Plain Enter submits except inside a fenced code block where Enter adds a code line.
			if key == ui.KeyEnter && mods == 0 {
				if st.doc.Formatting().Paragraph.CodeBlock {
					return false
				}
				syncDocToDraft()
				if strings.TrimSpace(*cfg.Draft) != "" && cfg.OnSubmit != nil {
					cfg.OnSubmit()
					if *cfg.Draft == "" {
						st.doc.SetText(richtext.Text{})
						st.lastSyncedMD = ""
						st.lastVer = st.doc.Version()
					}
				}
				return true
			}
			// Cross-platform inline code shortcut (Cmd+E on macOS, Ctrl+E on Linux/Windows).
			if key == ui.KeyE && mods == ui.Cmd {
				st.doc.ToggleCode()
				syncDocToDraft()
				invalidate()
				return true
			}
			// Notion-style strikethrough shortcut Cmd+Shift+S (alongside mygo's built-in Cmd+Shift+X).
			if key == ui.KeyS && mods == (ui.Cmd|ui.Shift) {
				st.doc.ToggleStrikethrough()
				syncDocToDraft()
				invalidate()
				return true
			}
			return false
		},
	}

	var ed ui.Element
	host.Children(func() {
		ed = richtext.EditorBase(c.Key(cfg.Key), st.doc, opts).
			FillWidth().
			Height(boxH).
			FocusRing(false)
		design.ApplyScrollbar(ed, 0)

		if ed.Shortcut(0, ui.KeyEscape) {
			if st.linkOpen {
				st.linkOpen = false
				st.linkDraft = ""
				invalidate()
			} else {
				if cfg.ClearOnEsc {
					*cfg.Draft = ""
					st.doc.SetText(richtext.Text{})
					st.lastSyncedMD = ""
					st.lastVer = st.doc.Version()
				}
				if cfg.OnEscape != nil {
					cfg.OnEscape()
				}
			}
		}

		if (cfg.AutoFocus != nil && *cfg.AutoFocus) || st.returnFocus {
			ed.Focus()
			if cfg.AutoFocus != nil {
				*cfg.AutoFocus = false
			}
			st.returnFocus = false
		}

		syncDocToDraft()

		if cfg.ShowFmtStrip {
			renderCommentFormatButtonsRow(c, cfg.Key+"-inline-fmt", st, syncDocToDraft, openLinkEditor, invalidate, true, true)
		}
	})

	a, z := st.doc.Selection()
	hasSel := a != z
	edFocused := ed.Focused()
	if !edFocused && !st.linkOpen {
		hasSel = false
	}

	// Calm Notion-style floating mini formatting bar on text selection (suppressed when the
	// inline formatting strip is already visible, except for the ⌘K inline link prompt).
	if (edFocused && hasSel && !cfg.ShowFmtStrip) || st.linkOpen {
		edBounds := ed.Bounds()
		anchor := edBounds
		if cr, ok := st.doc.CaretRect(); ok && edBounds.W > 0 {
			ay := edBounds.Y + cr.Y
			if edBounds.H > 0 {
				ay = max(edBounds.Y, min(ay, edBounds.Y+max(0, edBounds.H-lineH)))
			}
			ax := max(edBounds.X, min(edBounds.X+cr.X, edBounds.X+edBounds.W))
			anchor = ui.Rect{
				X: ax,
				Y: ay,
				W: max(24, cr.W),
				H: max(lineH, cr.H),
			}
		}
		if anchor.W > 0 || anchor.H > 0 {
			res.OverlayOpen = true
			renderCommentFloatingFormatBar(c, cfg.Key+"-float-fmt", anchor, st, syncDocToDraft, openLinkEditor, invalidate, cfg.TrackOverlay)
		}
	}

	res.Element = ed
	res.Focused = edFocused
	res.FocusLeft = ed.FocusLeft() && !st.linkOpen
	res.HasDraft = strings.TrimSpace(*cfg.Draft) != ""
	return res
}

func formatStateActive(fs richtext.FormatState) bool {
	return fs == richtext.FormatOn
}

func renderCommentFormatButtonsRow(
	c *ui.Context,
	keyPrefix string,
	st *commentComposerLocal,
	syncDoc func(),
	openLink func(),
	invalidate func(),
	includeBlocks bool,
	wrapCompact bool,
) {
	fm := st.doc.Formatting()
	btnSz := float32(22)
	if wrapCompact {
		btnSz = 20
	}
	mkBtn := func(id, icon, label, tip string, active bool, fn func()) {
		design.GhostButton(keyPrefix + "-" + id).
			Size(design.ButtonXs).
			Width(btnSz).
			Height(btnSz).
			Icon(icon).
			Selected(active).
			KeepFocus().
			Tooltip(tip).
			OnClick(func() {
				fn()
				syncDoc()
				invalidate()
			}).
			Render(c).
			Label(label)
	}

	row := ui.Row(c).Key(keyPrefix).Gap(1).AlignItems(ui.Center)
	if wrapCompact {
		row.FillWidth().Wrap()
	}
	row.Children(func() {
		mkBtn("bold", "bold", "Bold", "Bold (⌘B)", formatStateActive(fm.Bold), func() { st.doc.ToggleBold() })
		mkBtn("italic", "italic", "Italic", "Italic (⌘I)", formatStateActive(fm.Italic), func() { st.doc.ToggleItalic() })
		mkBtn("underline", "underline", "Underline", "Underline (⌘U)", formatStateActive(fm.Underline), func() { st.doc.ToggleUnderline() })
		mkBtn("strike", "strikethrough", "Strikethrough", "Strikethrough (⌘⇧S)", formatStateActive(fm.Strikethrough), func() { st.doc.ToggleStrikethrough() })
		mkBtn("code", "code", "Inline code", "Inline code (⌘E)", formatStateActive(fm.Code), func() { st.doc.ToggleCode() })
		if includeBlocks {
			mkBtn("list", "list", "Bulleted list", "Bulleted list (⌘⇧8)", fm.Paragraph.List == richtext.Bullets, func() { st.doc.ToggleList(richtext.Bullets) })
			mkBtn("quote", "quote", "Quote", "Quote (> )", fm.Paragraph.Quote, func() { st.doc.ToggleQuote() })
		}
		mkBtn("link", "link", "Link", "Link (⌘K)", fm.Link != "", openLink)
	})
}

func renderCommentFloatingFormatBar(
	c *ui.Context,
	key string,
	anchor ui.Rect,
	st *commentComposerLocal,
	syncDoc func(),
	openLink func(),
	invalidate func(),
	trackOverlay func(ui.Element),
) {
	winW, winH := c.Size()
	if winW <= 0 {
		winW = 1000
	}
	if winH <= 0 {
		winH = 700
	}

	estW := float32(196)
	estH := float32(32)
	if st.linkOpen {
		estW = 240
		estH = 38
	}
	left := anchor.X + anchor.W/2 - estW/2
	if left+estW > winW-design.MenuEdge {
		left = winW - estW - design.MenuEdge
	}
	if left < design.MenuEdge {
		left = design.MenuEdge
	}
	top := anchor.Y - estH - 11
	if top < design.MenuEdge {
		top = min(winH-estH-design.MenuEdge, anchor.Y+anchor.H+11)
	}

	ui.Overlay(c, func() {
		bar := ui.Row(c).Key(key).
			Absolute().
			Left(left).
			Top(top).
			Height(estH).
			Padding(0, 5).
			AlignItems(ui.Center).
			Gap(4).
			ZIndex(90).
			KeepFocus()
		design.ApplyLiquidGlass(c, bar, design.GlassPopover, design.SurfaceRadiusPopover())
		bar.Children(func() {
			design.InRaised(func() {
				if !st.linkOpen {
					renderCommentFormatButtonsRow(c, key+"-btns", st, syncDoc, openLink, invalidate, true, false)
					return
				}

				applyLink := func() {
					raw := strings.TrimSpace(st.linkDraft)
					if raw == "" {
						st.doc.SetSelection(st.linkLo, st.linkHi)
						st.doc.SetLink("")
						syncDoc()
						st.linkOpen = false
						st.linkDraft = ""
						st.returnFocus = true
						invalidate()
						return
					}
					norm, ok := NormalizeCommentLinkURL(raw)
					if !ok {
						return
					}
					st.doc.SetSelection(st.linkLo, st.linkHi)
					if st.linkLo == st.linkHi {
						st.doc.InsertText(norm)
						end := st.linkLo + len([]rune(norm))
						st.doc.SetSelection(st.linkLo, end)
						st.doc.SetLink(norm)
						st.doc.SetSelection(end, end)
					} else {
						st.doc.SetLink(norm)
					}
					syncDoc()
					st.linkOpen = false
					st.linkDraft = ""
					st.returnFocus = true
					invalidate()
				}
				cancelLink := func() {
					st.linkOpen = false
					st.linkDraft = ""
					st.returnFocus = true
					invalidate()
				}

				_, validURL := NormalizeCommentLinkURL(st.linkDraft)
				isInvalid := strings.TrimSpace(st.linkDraft) != "" && !validURL
				box := ui.Row(c).Key(key+"-url-wrap").Width(166).Height(26).Padding(0, 7).Radius(6).AlignItems(ui.Center)
				var inp ui.Element
				box.Children(func() {
					inp = ui.TextInputBase(c.Key(key+"-url-in"), &st.linkDraft).
						Label("Comment link URL").
						Placeholder("https://…").
						PlaceholderColor(design.ColorFieldPlaceholder()).
						FillWidth().
						Height(20).
						Font(theme.UIFamily()).
						FontSize(12).
						TextColor(design.ColorForeground()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								cancelLink()
								return true
							}
							if k.Key == ui.KeyEnter {
								st.linkDraft = k.Text()
								applyLink()
								return true
							}
							return false
						})
					inp.Bind(&st.linkHandle)
					if st.linkFocus {
						design.FocusSelectAll(c, &st.linkHandle, inp)
						st.linkFocus = false
					}
					if inp.Shortcut(0, ui.KeyEscape) {
						cancelLink()
					}
				})
				design.ApplyFieldSurface(box, box.Hovered(), inp.Focused(), isInvalid)
				design.AttachFieldFocus(box, inp)

				design.GhostButton(key + "-url-apply").
					Size(design.ButtonXs).
					Width(24).
					Height(24).
					Icon("check").
					Disabled(strings.TrimSpace(st.linkDraft) != "" && !validURL).
					Tooltip("Apply link (Enter)").
					KeepFocus().
					OnClick(applyLink).
					Render(c).
					Label("Apply link")

				if st.doc.Formatting().Link != "" {
					design.GhostButton(key + "-url-remove").
						Size(design.ButtonXs).
						Width(24).
						Height(24).
						Icon("unlink").
						Tooltip("Remove link").
						KeepFocus().
						OnClick(func() {
							st.linkDraft = ""
							applyLink()
						}).
						Render(c).
						Label("Remove link")
				}
			})
		})
		if st.linkOpen && bar.PressedOutside() {
			st.linkOpen = false
			st.linkDraft = ""
			invalidate()
		}
		if trackOverlay != nil {
			trackOverlay(bar)
		}
	})
}

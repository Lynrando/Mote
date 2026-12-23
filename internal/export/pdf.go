package export

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	pdfPageWidth    = 595.28 // A4 width in points
	pdfPageHeight   = 841.89 // A4 height in points
	pdfMarginLeft   = 54.0
	pdfMarginRight  = 54.0
	pdfMarginTop    = 56.0
	pdfMarginBottom = 56.0
	pdfContentWidth = pdfPageWidth - pdfMarginLeft - pdfMarginRight
)

type pdfRGB struct {
	r, g, b float64
}

type pdfPalette struct {
	bg        pdfRGB
	fg        pdfRGB
	muted     pdfRGB
	card      pdfRGB
	border    pdfRGB
	accent    pdfRGB
	codeText  pdfRGB
	markBg    pdfRGB
	isDark    bool
}

func buildPDFPalette(themeMode string) pdfPalette {
	if themeMode == ThemeDark {
		return pdfPalette{
			bg:       pdfRGB{0.082, 0.102, 0.149},
			fg:       pdfRGB{0.902, 0.922, 0.961},
			muted:    pdfRGB{0.561, 0.608, 0.702},
			card:     pdfRGB{0.114, 0.141, 0.204},
			border:   pdfRGB{0.176, 0.212, 0.290},
			accent:   pdfRGB{0.357, 0.612, 0.976},
			codeText: pdfRGB{0.835, 0.882, 0.976},
			markBg:   pdfRGB{0.36, 0.30, 0.08},
			isDark:   true,
		}
	}
	return pdfPalette{
		bg:       pdfRGB{1.0, 1.0, 1.0},
		fg:       pdfRGB{0.098, 0.110, 0.141},
		muted:    pdfRGB{0.392, 0.431, 0.510},
		card:     pdfRGB{0.957, 0.965, 0.980},
		border:   pdfRGB{0.843, 0.867, 0.906},
		accent:   pdfRGB{0.145, 0.388, 0.922},
		codeText: pdfRGB{0.145, 0.180, 0.255},
		markBg:   pdfRGB{0.992, 0.941, 0.643},
		isDark:   false,
	}
}

type pdfFontSlot string

const (
	pdfFontRegular pdfFontSlot = "/F1" // Helvetica
	pdfFontBold    pdfFontSlot = "/F2" // Helvetica-Bold
	pdfFontItalic  pdfFontSlot = "/F3" // Helvetica-Oblique
	pdfFontMono    pdfFontSlot = "/F4" // Courier
	pdfFontCJK     pdfFontSlot = "/F5" // STSong-Light Type0 UniGB-UTF16-H
)

type pdfImageAsset struct {
	name      string
	width     int
	height    int
	colorSpc  string // "/DeviceRGB" or "/DeviceGray"
	filter    string // "/DCTDecode" or "/FlateDecode"
	data      []byte
	smaskData []byte // optional compressed alpha channel
}

// ExportNotePDF renders note into a valid multi-page %PDF-1.4 document in 100% pure Go
// (CGO_ENABLED=0, zero external tools), supporting clean page margins, word-wrapped
// headings/paragraphs/lists/tasks/code/tables/callouts/toggles, embedded JPEG/PNG images,
// and syntax-safe Unicode/CJK text via WinAnsi + UTF-16BE Type0 CID fonts.
func ExportNotePDF(ctx context.Context, note model.Note, opts Options) ([]byte, error) {
	themeMode, err := NormalizeTheme(opts.Theme)
	if err != nil {
		return nil, err
	}
	doc := parseExportDoc(note)
	pal := buildPDFPalette(themeMode)

	eng := &pdfLayoutEngine{
		ctx:        ctx,
		noteID:     note.ID,
		opts:       opts,
		pal:        pal,
		imageBySHA: make(map[string]*pdfImageAsset),
	}
	eng.startNewPage()

	// Optional cover image (if not duplicated as first image block).
	firstImgSHA := ""
	if len(doc.Content) > 0 && doc.Content[0].Type == "moteImage" {
		firstImgSHA = strings.ToLower(strings.TrimSpace(attrString(doc.Content[0].Attrs, "sha256")))
	}
	coverSHA := strings.ToLower(strings.TrimSpace(note.CoverBlobHash))
	if sha256HexRe.MatchString(coverSHA) && coverSHA != firstImgSHA {
		eng.drawImageBySHA(coverSHA, "", 180)
	}

	// Title & metadata header.
	title := strings.TrimSpace(note.Title)
	if title != "" {
		eng.drawWrappedTextBlock(title, pdfTextStyle{
			font:       pdfFontBold,
			size:       22,
			lineHeight: 28,
			color:      pal.fg,
		}, pdfMarginLeft, pdfContentWidth)
		eng.curY -= 6
	}

	var metaParts []string
	if strings.TrimSpace(opts.DatabaseName) != "" {
		metaParts = append(metaParts, strings.TrimSpace(opts.DatabaseName))
	} else if strings.TrimSpace(opts.FolderPath) != "" {
		metaParts = append(metaParts, strings.TrimSpace(opts.FolderPath))
	}
	if note.UpdatedAt > 0 {
		metaParts = append(metaParts, time.UnixMilli(note.UpdatedAt).UTC().Format("2006-01-02 15:04 UTC"))
	}
	if len(opts.Tags) > 0 {
		var tagTokens []string
		for _, tg := range opts.Tags {
			if t := strings.TrimSpace(tg); t != "" {
				tagTokens = append(tagTokens, "#"+t)
			}
		}
		if len(tagTokens) > 0 {
			metaParts = append(metaParts, strings.Join(tagTokens, " "))
		}
	}
	if len(metaParts) > 0 {
		eng.drawWrappedTextBlock(strings.Join(metaParts, "  |  "), pdfTextStyle{
			font:       pdfFontRegular,
			size:       9.5,
			lineHeight: 13.5,
			color:      pal.muted,
		}, pdfMarginLeft, pdfContentWidth)
		eng.curY -= 4
	}

	for _, prop := range opts.Properties {
		if strings.TrimSpace(prop.Name) == "" || strings.TrimSpace(prop.Value) == "" {
			continue
		}
		eng.drawWrappedTextBlock(prop.Name+": "+prop.Value, pdfTextStyle{
			font:       pdfFontRegular,
			size:       9.5,
			lineHeight: 13.5,
			color:      pal.muted,
		}, pdfMarginLeft, pdfContentWidth)
	}

	if title != "" || len(metaParts) > 0 || len(opts.Properties) > 0 {
		eng.curY -= 4
		eng.drawHRule(pdfMarginLeft, pdfContentWidth, pal.border, 0.75)
		eng.curY -= 12
	}

	eng.renderBlocks(doc.Content, pdfMarginLeft, pdfContentWidth)

	return eng.assemblePDF(title)
}

type pdfTextStyle struct {
	font       pdfFontSlot
	size       float64
	lineHeight float64
	color      pdfRGB
	highlight  bool
	strike     bool
	underline  bool
}

type pdfStyledSpan struct {
	text  string
	style pdfTextStyle
}

type pdfStyledToken struct {
	text  string
	width float64
	style pdfTextStyle
	isNL  bool
}

type pdfLayoutEngine struct {
	ctx                context.Context
	noteID             string
	opts               Options
	pal                pdfPalette
	pages              []*bytes.Buffer
	pageInitOffsets    []int
	curPage            *bytes.Buffer
	curY               float64
	images             []*pdfImageAsset
	imageBySHA         map[string]*pdfImageAsset
	usedCJK            bool
}

func (e *pdfLayoutEngine) startNewPage() {
	buf := &bytes.Buffer{}
	if e.pal.isDark {
		fmt.Fprintf(buf, "%.3f %.3f %.3f rg 0 0 %.2f %.2f re f\n",
			e.pal.bg.r, e.pal.bg.g, e.pal.bg.b, pdfPageWidth, pdfPageHeight)
	}
	e.pages = append(e.pages, buf)
	e.pageInitOffsets = append(e.pageInitOffsets, buf.Len())
	e.curPage = buf
	e.curY = pdfPageHeight - pdfMarginTop
}

func (e *pdfLayoutEngine) ensureSpace(neededH float64) {
	if e.curY-neededH < pdfMarginBottom && e.curY < pdfPageHeight-pdfMarginTop-1 {
		e.startNewPage()
	}
}

func (e *pdfLayoutEngine) drawHRule(x, w float64, col pdfRGB, lineW float64) {
	e.ensureSpace(8)
	y := e.curY - 3
	fmt.Fprintf(e.curPage, "q %.2f w %.3f %.3f %.3f RG %.2f %.2f m %.2f %.2f l S Q\n",
		lineW, col.r, col.g, col.b, x, y, x+w, y)
	e.curY -= 8
}

func (e *pdfLayoutEngine) renderBlocks(nodes []exportPMNode, x, width float64) {
	for _, n := range nodes {
		e.renderBlock(n, x, width)
	}
}

func (e *pdfLayoutEngine) renderBlock(n exportPMNode, x, width float64) {
	if width < 72 {
		width = 72
	}
	baseStyle := pdfTextStyle{
		font:       pdfFontRegular,
		size:       11,
		lineHeight: 16,
		color:      e.pal.fg,
	}

	switch n.Type {
	case "paragraph":
		spans := e.collectInlineSpans(n.Content, baseStyle)
		if len(spans) == 0 {
			e.curY -= 8
			return
		}
		e.drawStyledSpans(spans, x, width)
		e.curY -= 6

	case "heading":
		lvl := clampIntVal(attrInt(n.Attrs, "level", 1), 1, 6)
		sizes := [7]float64{0, 18.5, 15.5, 13.5, 12.0, 11.2, 11.0}
		sz := sizes[lvl]
		lh := sz * 1.35
		e.ensureSpace(lh + 22) // avoid orphaned headings at page bottom
		e.curY -= 6
		hStyle := pdfTextStyle{
			font:       pdfFontBold,
			size:       sz,
			lineHeight: lh,
			color:      e.pal.fg,
		}
		spans := e.collectInlineSpans(n.Content, hStyle)
		if len(spans) > 0 {
			e.drawStyledSpans(spans, x, width)
		}
		e.curY -= 4

	case "bulletList":
		for _, item := range n.Content {
			e.renderListItem(item, "•", false, false, x, width)
		}
		e.curY -= 3

	case "orderedList":
		start := attrInt(n.Attrs, "start", 1)
		for idx, item := range n.Content {
			e.renderListItem(item, fmt.Sprintf("%d.", start+idx), false, false, x, width)
		}
		e.curY -= 3

	case "taskList":
		for _, item := range n.Content {
			checked := attrBool(item.Attrs, "checked", false)
			e.renderListItem(item, "", true, checked, x, width)
		}
		e.curY -= 3

	case "blockquote":
		e.renderQuotedContainer(n.Content, x, width, e.pal.accent, nil, "")

	case "callout":
		variant := strings.ToUpper(strings.TrimSpace(attrString(n.Attrs, "variant")))
		if variant == "" {
			variant = "INFO"
		}
		stripe := e.pal.accent
		switch variant {
		case "TIP":
			stripe = pdfRGB{0.063, 0.725, 0.506}
		case "WARN", "WARNING":
			stripe = pdfRGB{0.961, 0.620, 0.043}
		case "NOTE":
			stripe = pdfRGB{0.545, 0.361, 0.965}
		}
		bg := e.pal.card
		e.renderQuotedContainer(n.Content, x, width, stripe, &bg, "["+variant+"]")

	case "toggleHeading", "toggleBlock":
		var summaryNodes []exportPMNode
		var bodyNodes []exportPMNode
		for _, ch := range n.Content {
			switch ch.Type {
			case "toggleHeadingSummary", "toggleBlockSummary":
				summaryNodes = ch.Content
			case "toggleHeadingContent", "toggleBlockContent":
				bodyNodes = append(bodyNodes, ch.Content...)
			default:
				bodyNodes = append(bodyNodes, ch)
			}
		}
		sz := 11.5
		if n.Type == "toggleHeading" {
			lvl := clampIntVal(attrInt(n.Attrs, "level", 2), 1, 4)
			sizes := [5]float64{0, 16.5, 14.2, 12.5, 11.5}
			sz = sizes[lvl]
		}
		sumStyle := pdfTextStyle{
			font:       pdfFontBold,
			size:       sz,
			lineHeight: sz * 1.35,
			color:      e.pal.fg,
		}
		prefix := pdfStyledSpan{text: "▾ ", style: sumStyle}
		spans := append([]pdfStyledSpan{prefix}, e.collectInlineSpans(summaryNodes, sumStyle)...)
		e.ensureSpace(sumStyle.lineHeight + 8)
		e.drawStyledSpans(spans, x, width)
		e.curY -= 2
		if len(bodyNodes) > 0 {
			e.renderBlocks(bodyNodes, x+14, width-14)
		}
		e.curY -= 4

	case "columnList":
		for _, col := range n.Content {
			e.renderBlocks(col.Content, x, width)
		}

	case "column":
		e.renderBlocks(n.Content, x, width)

	case "codeBlock":
		lang := tiptap.NormalizeCodeLanguage(attrString(n.Attrs, "language"))
		code := plainTextOfNode(n)
		if lang == "mermaid" {
			if svg, ok := renderMermaidSVG(code, 720, e.pal.isDark); ok {
				if e.drawSVGBlock(svg, x, width, 460, 0.85, e.pal.bg) {
					return
				}
			}
		}
		if lang == "svg" {
			if cleanSVG, ok := SanitizeSVGForExport(code); ok {
				if e.drawSVGBlock(cleanSVG, x, width, 460, 0.85, e.pal.bg) {
					return
				}
			}
		}
		header := ""
		if lang != "" && lang != "plaintext" {
			header = strings.ToUpper(lang)
		}
		e.drawCodeCard(code, header, x, width)

	case "blockMath":
		latex := strings.TrimSpace(attrString(n.Attrs, "latex"))
		if latex != "" {
			if svg, ok := renderMathSVG(latex, true, e.pal.isDark); ok {
				if e.drawSVGBlock(svg, x, width, 240, 0.85, e.pal.bg) {
					return
				}
			}
			e.drawCodeCard(cleanLaTeXForPDF(latex), "MATH", x, width)
		}

	case "table":
		e.drawTable(n, x, width)

	case "horizontalRule":
		e.curY -= 4
		e.drawHRule(x, width, e.pal.border, 0.75)
		e.curY -= 4

	case "moteImage":
		sha := strings.ToLower(strings.TrimSpace(attrString(n.Attrs, "sha256")))
		caption := strings.TrimSpace(attrString(n.Attrs, "caption"))
		e.drawImageBySHA(sha, caption, 320)

	case "moteAttachment":
		filename := strings.TrimSpace(attrString(n.Attrs, "filename"))
		if filename == "" {
			filename = "Attachment"
		}
		e.drawCodeCard("Attachment: "+filename, "", x, width)

	case "moteWhiteboard":
		wbID := strings.TrimSpace(attrString(n.Attrs, "whiteboardId"))
		title := strings.TrimSpace(attrString(n.Attrs, "title"))
		if e.opts.WhiteboardSVGLoader != nil && wbID != "" {
			wbTitle, svg := e.opts.WhiteboardSVGLoader(e.ctx, wbID)
			if title == "" {
				title = wbTitle
			}
			if strings.TrimSpace(svg) != "" && e.drawSVGBlock(svg, x, width, 420, 0.85, e.pal.bg) {
				if title != "" {
					e.drawWrappedTextBlock(title, pdfTextStyle{
						font:       pdfFontItalic,
						size:       9.2,
						lineHeight: 13.0,
						color:      e.pal.muted,
					}, x, width)
					e.curY -= 6
				}
				return
			}
		}
		if title == "" {
			title = "Canvas"
		}
		e.drawCodeCard("Canvas: "+title, "", x, width)

	case "moteCollection":
		title := strings.TrimSpace(attrString(n.Attrs, "title"))
		if title == "" {
			title = "Collection"
		}
		e.drawCodeCard("Collection: "+title, "", x, width)

	case "moteEmbed":
		resolved := resolveMoteEmbedNode(e.ctx, e.opts.ResolveEmbed, n)
		if resolved.title != "" || resolved.frag != "" {
			e.drawEmbedCard(resolved, x, width)
		}

	case "htmlBlock":
		rawAttrHTML := attrString(n.Attrs, "html")
		rawHTML := tiptap.StripMoteHTMLDelimiters(rawAttrHTML)
		if strings.TrimSpace(rawHTML) == "" {
			rawAttrHTML = plainTextOfNode(n)
			rawHTML = tiptap.StripMoteHTMLDelimiters(rawAttrHTML)
		}
		if strings.TrimSpace(rawHTML) == "" {
			return
		}
		blockID := strings.TrimSpace(attrString(n.Attrs, "id"))
		if blockID == "" {
			blockID = strings.TrimSpace(attrString(n.Attrs, "blockId"))
		}
		stateJSON := normalizeHTMLBlockStateJSON(n.Attrs, rawAttrHTML)
		if e.opts.ResolveHTMLSnapshot != nil {
			if pngBytes, ok := e.opts.ResolveHTMLSnapshot(e.noteID, blockID, rawHTML, stateJSON); ok && len(pngBytes) > 0 {
				if e.drawRawImageBytes(pngBytes, "", x, width, 420, 0.5) {
					return
				}
			}
		}
		e.drawHTMLBlockVisualCard(rawHTML, stateJSON, x, width)

	default:
		if len(n.Content) > 0 {
			e.renderBlocks(n.Content, x, width)
		}
	}
}

func (e *pdfLayoutEngine) renderListItem(item exportPMNode, marker string, isTask, checked bool, x, width float64) {
	const indent = 18.0
	e.ensureSpace(18)
	markerY := e.curY

	if isTask {
		boxSz := 9.0
		bx := x + 2
		by := markerY - 10.5
		if checked {
			fmt.Fprintf(e.curPage, "q %.3f %.3f %.3f rg %.2f %.2f %.2f %.2f re f ",
				e.pal.accent.r, e.pal.accent.g, e.pal.accent.b, bx, by, boxSz, boxSz)
			fmt.Fprintf(e.curPage, "1.3 w 1 1 1 RG %.2f %.2f m %.2f %.2f l %.2f %.2f l S Q\n",
				bx+2.0, by+4.5, bx+4.0, by+2.3, bx+7.3, by+7.0)
		} else {
			fmt.Fprintf(e.curPage, "q 0.9 w %.3f %.3f %.3f RG %.2f %.2f %.2f %.2f re S Q\n",
				e.pal.muted.r, e.pal.muted.g, e.pal.muted.b, bx, by, boxSz, boxSz)
		}
	} else if marker != "" {
		e.drawSingleLineText(marker, x+2, markerY-11, pdfTextStyle{
			font:       pdfFontBold,
			size:       10.5,
			lineHeight: 16,
			color:      e.pal.muted,
		})
	}

	if len(item.Content) == 0 {
		e.curY -= 16
		return
	}
	for idx, ch := range item.Content {
		if idx == 0 && ch.Type == "paragraph" {
			st := pdfTextStyle{
				font:       pdfFontRegular,
				size:       11,
				lineHeight: 16,
				color:      e.pal.fg,
			}
			if isTask && checked {
				st.color = e.pal.muted
				st.strike = true
			}
			spans := e.collectInlineSpans(ch.Content, st)
			if len(spans) == 0 {
				e.curY -= 16
			} else {
				e.drawStyledSpans(spans, x+indent, width-indent)
				e.curY -= 2
			}
		} else {
			e.renderBlock(ch, x+indent, width-indent)
		}
	}
}

func (e *pdfLayoutEngine) renderQuotedContainer(children []exportPMNode, x, width float64, stripe pdfRGB, bg *pdfRGB, badge string) {
	padX := 12.0
	innerW := max(72.0, width-padX*2)

	// Measure/render simpler callout/quote: if background fill is requested, pre-estimate height for clean single-page cards,
	// or draw stripe segment per page so multi-page callouts never clip!
	e.ensureSpace(32)
	startPage := len(e.pages) - 1
	startY := e.curY

	if bg != nil {
		e.curY -= 6
	}
	if badge != "" {
		e.drawWrappedTextBlock(badge, pdfTextStyle{
			font:       pdfFontBold,
			size:       9.0,
			lineHeight: 13,
			color:      stripe,
		}, x+padX, innerW)
		e.curY -= 2
	}
	e.renderBlocks(children, x+padX, innerW)
	if bg != nil {
		e.curY -= 4
	}
	endPage := len(e.pages) - 1
	endY := e.curY

	// Draw left accent bar across every page spanned by the quote/callout.
	for pIdx := startPage; pIdx <= endPage; pIdx++ {
		topY := pdfPageHeight - pdfMarginTop
		if pIdx == startPage {
			topY = startY
		}
		botY := pdfMarginBottom
		if pIdx == endPage {
			botY = endY + 4
		}
		if topY > botY {
			fmt.Fprintf(e.pages[pIdx], "q 2.6 w %.3f %.3f %.3f RG %.2f %.2f m %.2f %.2f l S Q\n",
				stripe.r, stripe.g, stripe.b, x+2, topY-2, x+2, botY)
		}
	}
	e.curY -= 6
}

func (e *pdfLayoutEngine) drawCodeCard(code, header string, x, width float64) {
	codeStyle := pdfTextStyle{
		font:       pdfFontMono,
		size:       9.2,
		lineHeight: 13.2,
		color:      e.pal.codeText,
	}
	padX := 10.0
	innerW := max(60.0, width-2*padX)

	rawLines := strings.Split(strings.ReplaceAll(code, "\r\n", "\n"), "\n")
	var wrapped []string
	for _, rl := range rawLines {
		rl = strings.ReplaceAll(rl, "\t", "    ")
		sub := wrapPlainLine(rl, codeStyle, innerW)
		if len(sub) == 0 {
			wrapped = append(wrapped, "")
		} else {
			wrapped = append(wrapped, sub...)
		}
	}

	hdrH := 0.0
	if header != "" {
		hdrH = 15.0
	}

	// Render in page-fitting chunks so tall code blocks paginate cleanly with card backgrounds on every page.
	idx := 0
	firstChunk := true
	for idx < len(wrapped) {
		minNeed := codeStyle.lineHeight + 14
		if firstChunk {
			minNeed += hdrH
		}
		e.ensureSpace(minNeed)

		availH := e.curY - pdfMarginBottom - 12
		if firstChunk {
			availH -= hdrH
		}
		maxLines := max(1, int(math.Floor(availH/codeStyle.lineHeight)))
		end := min(len(wrapped), idx+maxLines)
		chunk := wrapped[idx:end]

		boxH := float64(len(chunk))*codeStyle.lineHeight + 12
		if firstChunk {
			boxH += hdrH
		}
		boxBottom := e.curY - boxH

		// Card background & border.
		fmt.Fprintf(e.curPage, "q %.3f %.3f %.3f rg %.3f %.3f %.3f RG 0.7 w %.2f %.2f %.2f %.2f re B Q\n",
			e.pal.card.r, e.pal.card.g, e.pal.card.b,
			e.pal.border.r, e.pal.border.g, e.pal.border.b,
			x, boxBottom, width, boxH)

		lineY := e.curY - 6
		if firstChunk && header != "" {
			e.drawSingleLineText(header, x+padX, lineY-9, pdfTextStyle{
				font:       pdfFontBold,
				size:       8.0,
				lineHeight: 12,
				color:      e.pal.muted,
			})
			lineY -= hdrH
		}
		for _, ln := range chunk {
			if ln != "" {
				e.drawSingleLineText(ln, x+padX, lineY-codeStyle.size, codeStyle)
			}
			lineY -= codeStyle.lineHeight
		}

		e.curY = boxBottom - 8
		idx = end
		firstChunk = false
	}
}

func (e *pdfLayoutEngine) drawTable(table exportPMNode, x, width float64) {
	if len(table.Content) == 0 {
		return
	}
	numCols := 0
	for _, row := range table.Content {
		if len(row.Content) > numCols {
			numCols = len(row.Content)
		}
	}
	if numCols == 0 {
		return
	}
	colW := width / float64(numCols)
	padX := 6.0
	padY := 5.0
	cellInnerW := max(24.0, colW-2*padX)

	for rIdx, row := range table.Content {
		isHeader := rIdx == 0 && len(row.Content) > 0 && row.Content[0].Type == "tableHeader"
		cellStyle := pdfTextStyle{
			font:       pdfFontRegular,
			size:       9.5,
			lineHeight: 13.0,
			color:      e.pal.fg,
		}
		if isHeader {
			cellStyle.font = pdfFontBold
		}

		cellLines := make([][]string, numCols)
		maxLines := 1
		for cIdx := 0; cIdx < numCols; cIdx++ {
			txt := ""
			if cIdx < len(row.Content) {
				txt = strings.TrimSpace(plainTextOfNode(row.Content[cIdx]))
			}
			lines := wrapPlainLine(txt, cellStyle, cellInnerW)
			if len(lines) == 0 {
				lines = []string{""}
			}
			cellLines[cIdx] = lines
			if len(lines) > maxLines {
				maxLines = len(lines)
			}
		}

		rowH := float64(maxLines)*cellStyle.lineHeight + 2*padY
		e.ensureSpace(rowH + 4)
		rowBottom := e.curY - rowH

		if isHeader {
			fmt.Fprintf(e.curPage, "q %.3f %.3f %.3f rg %.2f %.2f %.2f %.2f re f Q\n",
				e.pal.card.r, e.pal.card.g, e.pal.card.b, x, rowBottom, width, rowH)
		}

		for cIdx := 0; cIdx < numCols; cIdx++ {
			cx := x + float64(cIdx)*colW
			fmt.Fprintf(e.curPage, "q 0.6 w %.3f %.3f %.3f RG %.2f %.2f %.2f %.2f re S Q\n",
				e.pal.border.r, e.pal.border.g, e.pal.border.b, cx, rowBottom, colW, rowH)

			ly := e.curY - padY - cellStyle.size
			for _, ln := range cellLines[cIdx] {
				if ln != "" {
					e.drawSingleLineText(ln, cx+padX, ly, cellStyle)
				}
				ly -= cellStyle.lineHeight
			}
		}
		e.curY = rowBottom
	}
	e.curY -= 10
}

func (e *pdfLayoutEngine) drawImageBySHA(sha, caption string, maxH float64) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !sha256HexRe.MatchString(sha) {
		return
	}
	asset, ok := e.loadOrDecodeImage(sha)
	if !ok || asset == nil || asset.width <= 0 || asset.height <= 0 {
		if caption != "" {
			e.drawCodeCard("[Image: "+caption+"]", "", pdfMarginLeft, pdfContentWidth)
		}
		return
	}

	dispW := float64(asset.width) * 0.75
	dispH := float64(asset.height) * 0.75
	if dispW > pdfContentWidth {
		scale := pdfContentWidth / dispW
		dispW *= scale
		dispH *= scale
	}
	if maxH > 0 && dispH > maxH {
		scale := maxH / dispH
		dispW *= scale
		dispH *= scale
	}

	extraCap := 0.0
	if caption != "" {
		extraCap = 16.0
	}
	e.ensureSpace(dispH + extraCap + 10)

	imgX := pdfMarginLeft + (pdfContentWidth-dispW)/2
	imgY := e.curY - dispH
	fmt.Fprintf(e.curPage, "q %.2f 0 0 %.2f %.2f %.2f cm %s Do Q\n",
		dispW, dispH, imgX, imgY, asset.name)
	e.curY = imgY - 4

	if caption != "" {
		e.drawWrappedTextBlock(caption, pdfTextStyle{
			font:       pdfFontItalic,
			size:       9.2,
			lineHeight: 13.0,
			color:      e.pal.muted,
		}, pdfMarginLeft, pdfContentWidth)
	}
	e.curY -= 8
}

func (e *pdfLayoutEngine) loadOrDecodeImage(sha string) (*pdfImageAsset, bool) {
	if asset, seen := e.imageBySHA[sha]; seen {
		return asset, asset != nil
	}
	if e.opts.BlobLoader == nil {
		e.imageBySHA[sha] = nil
		return nil, false
	}
	bd, err := e.opts.BlobLoader(e.ctx, sha)
	if err != nil || bd == nil || len(bd.Data) == 0 {
		e.imageBySHA[sha] = nil
		return nil, false
	}

	// Fast path for baseline RGB or Grayscale JPEG.
	if len(bd.Data) > 4 && bd.Data[0] == 0xFF && bd.Data[1] == 0xD8 {
		if cfg, jErr := jpeg.DecodeConfig(bytes.NewReader(bd.Data)); jErr == nil && cfg.Width > 0 && cfg.Height > 0 {
			cs := ""
			switch cfg.ColorModel {
			case color.YCbCrModel, color.RGBAModel, color.NRGBAModel:
				cs = "/DeviceRGB"
			case color.GrayModel:
				cs = "/DeviceGray"
			}
			if cs != "" {
				asset := &pdfImageAsset{
					name:     fmt.Sprintf("/Im%d", len(e.images)+1),
					width:    cfg.Width,
					height:   cfg.Height,
					colorSpc: cs,
					filter:   "/DCTDecode",
					data:     bd.Data,
				}
				e.images = append(e.images, asset)
				e.imageBySHA[sha] = asset
				return asset, true
			}
		}
	}

	// Generic stdlib decode (PNG, GIF, non-standard JPEG) -> zlib FlateDecode RGB + optional SMask.
	decoded, _, decErr := image.Decode(bytes.NewReader(bd.Data))
	if decErr != nil {
		e.imageBySHA[sha] = nil
		return nil, false
	}
	bounds := decoded.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		e.imageBySHA[sha] = nil
		return nil, false
	}

	rgbRaw := make([]byte, 0, w*h*3)
	alphaRaw := make([]byte, 0, w*h)
	hasTransparency := false

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			nrgba := color.NRGBAModel.Convert(decoded.At(x, y)).(color.NRGBA)
			rgbRaw = append(rgbRaw, nrgba.R, nrgba.G, nrgba.B)
			alphaRaw = append(alphaRaw, nrgba.A)
			if nrgba.A < 255 {
				hasTransparency = true
			}
		}
	}

	compRGB, err := zlibCompress(rgbRaw)
	if err != nil {
		e.imageBySHA[sha] = nil
		return nil, false
	}
	var compAlpha []byte
	if hasTransparency {
		compAlpha, _ = zlibCompress(alphaRaw)
	}

	asset := &pdfImageAsset{
		name:      fmt.Sprintf("/Im%d", len(e.images)+1),
		width:     w,
		height:    h,
		colorSpc:  "/DeviceRGB",
		filter:    "/FlateDecode",
		data:      compRGB,
		smaskData: compAlpha,
	}
	e.images = append(e.images, asset)
	e.imageBySHA[sha] = asset
	return asset, true
}

func (e *pdfLayoutEngine) decodeImageAssetFromBytes(raw []byte) (*pdfImageAsset, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	if len(raw) > 4 && raw[0] == 0xFF && raw[1] == 0xD8 {
		if cfg, jErr := jpeg.DecodeConfig(bytes.NewReader(raw)); jErr == nil && cfg.Width > 0 && cfg.Height > 0 {
			cs := ""
			switch cfg.ColorModel {
			case color.YCbCrModel, color.RGBAModel, color.NRGBAModel:
				cs = "/DeviceRGB"
			case color.GrayModel:
				cs = "/DeviceGray"
			}
			if cs != "" {
				asset := &pdfImageAsset{
					name:     fmt.Sprintf("/Im%d", len(e.images)+1),
					width:    cfg.Width,
					height:   cfg.Height,
					colorSpc: cs,
					filter:   "/DCTDecode",
					data:     raw,
				}
				e.images = append(e.images, asset)
				return asset, true
			}
		}
	}

	decoded, _, decErr := image.Decode(bytes.NewReader(raw))
	if decErr != nil {
		return nil, false
	}
	bounds := decoded.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, false
	}

	rgbRaw := make([]byte, 0, w*h*3)
	alphaRaw := make([]byte, 0, w*h)
	hasTransparency := false
	for py := bounds.Min.Y; py < bounds.Max.Y; py++ {
		for px := bounds.Min.X; px < bounds.Max.X; px++ {
			nrgba := color.NRGBAModel.Convert(decoded.At(px, py)).(color.NRGBA)
			rgbRaw = append(rgbRaw, nrgba.R, nrgba.G, nrgba.B)
			alphaRaw = append(alphaRaw, nrgba.A)
			if nrgba.A < 255 {
				hasTransparency = true
			}
		}
	}

	compRGB, err := zlibCompress(rgbRaw)
	if err != nil {
		return nil, false
	}
	var compAlpha []byte
	if hasTransparency {
		compAlpha, _ = zlibCompress(alphaRaw)
	}

	asset := &pdfImageAsset{
		name:      fmt.Sprintf("/Im%d", len(e.images)+1),
		width:     w,
		height:    h,
		colorSpc:  "/DeviceRGB",
		filter:    "/FlateDecode",
		data:      compRGB,
		smaskData: compAlpha,
	}
	e.images = append(e.images, asset)
	return asset, true
}

func (e *pdfLayoutEngine) drawRawImageBytes(raw []byte, caption string, x, width, maxH, pixelScale float64) bool {
	asset, ok := e.decodeImageAssetFromBytes(raw)
	if !ok || asset == nil || asset.width <= 0 || asset.height <= 0 {
		return false
	}
	if pixelScale <= 0 {
		pixelScale = 0.75
	}
	dispW := float64(asset.width) * pixelScale
	dispH := float64(asset.height) * pixelScale
	if dispW > width {
		s := width / dispW
		dispW *= s
		dispH *= s
	}
	if maxH > 0 && dispH > maxH {
		s := maxH / dispH
		dispW *= s
		dispH *= s
	}
	extraCap := 0.0
	if caption != "" {
		extraCap = 16.0
	}
	e.ensureSpace(dispH + extraCap + 10)
	imgX := x + (width-dispW)/2
	imgY := e.curY - dispH
	fmt.Fprintf(e.curPage, "q %.2f 0 0 %.2f %.2f %.2f cm %s Do Q\n",
		dispW, dispH, imgX, imgY, asset.name)
	e.curY = imgY - 4
	if caption != "" {
		e.drawWrappedTextBlock(caption, pdfTextStyle{
			font:       pdfFontItalic,
			size:       9.2,
			lineHeight: 13.0,
			color:      e.pal.muted,
		}, x, width)
	}
	e.curY -= 8
	return true
}

// withFramedCard renders fn inside a shaded card container (`e.pal.card` + `e.pal.border`),
// optionally painting a left accent bar (`accent != nil`), inserting the card background
// underneath the recorded content on every spanned page.
func (e *pdfLayoutEngine) withFramedCard(x, width, minH, padTop, padBottom float64, accent *pdfRGB, fn func(innerX, innerW float64)) {
	e.ensureSpace(minH)
	startPage := len(e.pages) - 1
	startOffset := e.curPage.Len()
	startY := e.curY

	padX := 12.0
	if accent != nil {
		padX = 14.0
	}
	innerX := x + padX
	innerW := max(60.0, width-padX-12.0)

	e.curY -= padTop
	fn(innerX, innerW)
	e.curY -= padBottom

	endPage := len(e.pages) - 1
	endY := e.curY

	for pIdx := startPage; pIdx <= endPage; pIdx++ {
		topY := pdfPageHeight - pdfMarginTop
		insertAt := 0
		if pIdx < len(e.pageInitOffsets) {
			insertAt = e.pageInitOffsets[pIdx]
		}
		if pIdx == startPage {
			topY = startY
			insertAt = startOffset
		}
		botY := pdfMarginBottom
		if pIdx == endPage {
			botY = endY
		}
		boxH := topY - botY
		if boxH <= 1 {
			continue
		}

		var bgOps bytes.Buffer
		fmt.Fprintf(&bgOps, "q %.3f %.3f %.3f rg %.3f %.3f %.3f RG 0.75 w %.2f %.2f %.2f %.2f re B ",
			e.pal.card.r, e.pal.card.g, e.pal.card.b,
			e.pal.border.r, e.pal.border.g, e.pal.border.b,
			x, botY, width, boxH)
		if accent != nil {
			fmt.Fprintf(&bgOps, "%.3f %.3f %.3f rg %.2f %.2f 3.20 %.2f re f ",
				accent.r, accent.g, accent.b, x, botY, boxH)
		}
		bgOps.WriteString("Q\n")

		pBuf := e.pages[pIdx]
		raw := pBuf.Bytes()
		if insertAt > len(raw) {
			insertAt = len(raw)
		}
		combined := make([]byte, 0, len(raw)+bgOps.Len())
		combined = append(combined, raw[:insertAt]...)
		combined = append(combined, bgOps.Bytes()...)
		combined = append(combined, raw[insertAt:]...)
		pBuf.Reset()
		pBuf.Write(combined)
	}
	e.curY -= 8
}

// drawEmbedCard renders a `moteEmbed` block as a shaded, left-accented callout/transclusion box
// with bold header (`Title` + `#Heading` / `#^blockId`) and wrapped excerpt lines.
func (e *pdfLayoutEngine) drawEmbedCard(resolved resolvedMoteEmbed, x, width float64) {
	stripe := e.pal.accent
	if !resolved.found {
		stripe = e.pal.muted
	}

	e.withFramedCard(x, width, 44, 8, 6, &stripe, func(innerX, innerW float64) {
		titleStyle := pdfTextStyle{
			font:       pdfFontBold,
			size:       10.5,
			lineHeight: 14.5,
			color:      e.pal.fg,
		}
		spans := []pdfStyledSpan{{text: resolved.title, style: titleStyle}}
		if resolved.frag != "" {
			fragCol := e.pal.accent
			if !resolved.found {
				fragCol = e.pal.muted
			}
			spans = append(spans, pdfStyledSpan{
				text: "  " + resolved.frag,
				style: pdfTextStyle{
					font:       pdfFontBold,
					size:       9.5,
					lineHeight: 14.5,
					color:      fragCol,
				},
			})
		}
		e.drawStyledSpans(spans, innerX, innerW)

		if len(resolved.lines) > 0 {
			e.curY -= 3
			bodyStyle := pdfTextStyle{
				font:       pdfFontRegular,
				size:       10.0,
				lineHeight: 14.2,
				color:      e.pal.fg,
			}
			for i, ln := range resolved.lines {
				e.drawWrappedTextBlock(ln, bodyStyle, innerX, innerW)
				if i+1 < len(resolved.lines) {
					e.curY -= 1.5
				}
			}
		} else if !resolved.found && e.opts.ResolveEmbed != nil {
			e.curY -= 2
			e.drawWrappedTextBlock("Referenced note or section unavailable.", pdfTextStyle{
				font:       pdfFontItalic,
				size:       9.5,
				lineHeight: 13.5,
				color:      e.pal.muted,
			}, innerX, innerW)
		}
	})
}

func (e *pdfLayoutEngine) drawHTMLBlockVisualCard(rawHTML, stateJSON string, x, width float64) {
	sum := tiptap.SummarizeHTMLBlock(rawHTML)
	inlineSVGs := extractInlineSVGs(rawHTML)
	withoutSVG := stripInlineSVGs(rawHTML)
	nonSVGText := strings.TrimSpace(tiptap.ExtractHTMLPlainText(withoutSVG))
	isPureSVG := len(inlineSVGs) > 0 && nonSVGText == "" && !sum.HasTable && !sum.HasCanvas

	header := strings.TrimSpace(sum.Title)
	if sum.HasCanvas {
		if header != "" {
			header = "[Interactive Canvas Widget] " + header
		} else {
			header = "[Interactive Canvas Widget]"
		}
	} else if header == "" && !isPureSVG {
		if sum.HasTable {
			header = "HTML Table"
		} else if sum.HasSVG {
			header = "SVG Widget"
		} else {
			header = "HTML Widget"
		}
	}

	stateLine := summarizeHTMLStateForPDF(stateJSON)

	e.withFramedCard(x, width, 48, 9, 7, nil, func(innerX, innerW float64) {
		if header != "" {
			hdrColor := e.pal.fg
			hdrSize := 10.5
			if sum.Title == "" && !sum.HasCanvas {
				hdrColor = e.pal.muted
				hdrSize = 8.8
			}
			e.drawWrappedTextBlock(header, pdfTextStyle{
				font:       pdfFontBold,
				size:       hdrSize,
				lineHeight: hdrSize * 1.35,
				color:      hdrColor,
			}, innerX, innerW)
			e.curY -= 4
		}

		// 1. Vector rendering of any inline <svg>...</svg> elements inside the HTML block.
		renderedSVG := false
		for _, svgSnippet := range inlineSVGs {
			if e.drawSVGBlock(svgSnippet, innerX, innerW, 320, 0.85, e.pal.card) {
				renderedSVG = true
			}
		}

		// 2. Structured table rows/columns when sum.HasTable.
		if sum.HasTable && len(sum.TableRows) > 0 {
			e.drawStringGridTable(sum.TableRows, innerX, innerW)
		}

		// 3. Visible summary lines (skip duplicating SVG-internal <text> on pure <svg> blocks,
		// and skip lines that only repeat table cell rows when the table was already rendered).
		if !isPureSVG || !renderedSVG {
			var linesToDraw []string
			if sum.HasTable && len(sum.TableRows) > 0 {
				if nonSVGText != "" {
					withoutTables := stripHTMLTables(withoutSVG)
					for _, ln := range strings.Split(tiptap.ExtractHTMLPlainText(withoutTables), "\n") {
						t := strings.TrimSpace(ln)
						if t != "" && t != sum.Title {
							linesToDraw = append(linesToDraw, t)
						}
					}
				}
			} else {
				linesToDraw = sum.Lines
			}
			if len(linesToDraw) > 0 {
				bodyStyle := pdfTextStyle{
					font:       pdfFontRegular,
					size:       9.8,
					lineHeight: 14.0,
					color:      e.pal.fg,
				}
				for _, ln := range linesToDraw {
					e.drawWrappedTextBlock(ln, bodyStyle, innerX, innerW)
				}
			}
		}

		// 4. Canvas / persisted state summary so <canvas> and stateful widgets are never dropped.
		if stateLine != "" && (sum.HasCanvas || (!isPureSVG && len(sum.Lines) == 0 && !sum.HasTable) || sum.HasSVG) {
			e.curY -= 2
			e.drawWrappedTextBlock("State: "+stateLine, pdfTextStyle{
				font:       pdfFontMono,
				size:       8.6,
				lineHeight: 12.4,
				color:      e.pal.muted,
			}, innerX, innerW)
		} else if sum.HasCanvas && len(sum.Lines) == 0 && !renderedSVG && !sum.HasTable {
			e.drawWrappedTextBlock("HTML5 Canvas interactive graphic", pdfTextStyle{
				font:       pdfFontItalic,
				size:       9.2,
				lineHeight: 13.0,
				color:      e.pal.muted,
			}, innerX, innerW)
		} else if !sum.HasCanvas && !renderedSVG && !sum.HasTable && len(sum.Lines) == 0 {
			if stateLine != "" {
				e.drawWrappedTextBlock("State: "+stateLine, pdfTextStyle{
					font:       pdfFontMono,
					size:       8.6,
					lineHeight: 12.4,
					color:      e.pal.muted,
				}, innerX, innerW)
			} else {
				e.drawWrappedTextBlock("Embedded HTML block", pdfTextStyle{
					font:       pdfFontItalic,
					size:       9.2,
					lineHeight: 13.0,
					color:      e.pal.muted,
				}, innerX, innerW)
			}
		}
	})
}

func (e *pdfLayoutEngine) drawStringGridTable(rows [][]string, x, width float64) {
	numCols := 0
	for _, r := range rows {
		if len(r) > numCols {
			numCols = len(r)
		}
	}
	if numCols == 0 {
		return
	}
	colW := width / float64(numCols)
	padX := 5.5
	padY := 4.5
	cellInnerW := max(20.0, colW-2*padX)

	for rIdx, row := range rows {
		isHeader := rIdx == 0 && len(rows) > 1
		cellStyle := pdfTextStyle{
			font:       pdfFontRegular,
			size:       9.2,
			lineHeight: 12.6,
			color:      e.pal.fg,
		}
		if isHeader {
			cellStyle.font = pdfFontBold
		}

		cellLines := make([][]string, numCols)
		maxLines := 1
		for cIdx := 0; cIdx < numCols; cIdx++ {
			txt := ""
			if cIdx < len(row) {
				txt = strings.TrimSpace(row[cIdx])
			}
			lines := wrapPlainLine(txt, cellStyle, cellInnerW)
			if len(lines) == 0 {
				lines = []string{""}
			}
			cellLines[cIdx] = lines
			if len(lines) > maxLines {
				maxLines = len(lines)
			}
		}

		rowH := float64(maxLines)*cellStyle.lineHeight + 2*padY
		e.ensureSpace(rowH + 4)
		rowBottom := e.curY - rowH

		if isHeader {
			fmt.Fprintf(e.curPage, "q %.3f %.3f %.3f rg %.2f %.2f %.2f %.2f re f Q\n",
				e.pal.bg.r, e.pal.bg.g, e.pal.bg.b, x, rowBottom, width, rowH)
		}

		for cIdx := 0; cIdx < numCols; cIdx++ {
			cx := x + float64(cIdx)*colW
			fmt.Fprintf(e.curPage, "q 0.55 w %.3f %.3f %.3f RG %.2f %.2f %.2f %.2f re S Q\n",
				e.pal.border.r, e.pal.border.g, e.pal.border.b, cx, rowBottom, colW, rowH)

			ly := e.curY - padY - cellStyle.size
			for _, ln := range cellLines[cIdx] {
				if ln != "" {
					e.drawSingleLineText(ln, cx+padX, ly, cellStyle)
				}
				ly -= cellStyle.lineHeight
			}
		}
		e.curY = rowBottom
	}
	e.curY -= 4
}

func extractInlineSVGs(rawHTML string) []string {
	low := strings.ToLower(rawHTML)
	var out []string
	pos := 0
	for pos < len(rawHTML) {
		rel := strings.Index(low[pos:], "<svg")
		if rel < 0 {
			break
		}
		start := pos + rel
		afterName := start + 4
		if afterName < len(low) && low[afterName] != '>' && low[afterName] != '/' && !unicode.IsSpace(rune(low[afterName])) {
			pos = afterName
			continue
		}
		// Find matching </svg> or self-closing />
		openEndRel := strings.IndexByte(low[start:], '>')
		if openEndRel < 0 {
			break
		}
		openEnd := start + openEndRel
		if openEnd > start && rawHTML[openEnd-1] == '/' {
			out = append(out, rawHTML[start:openEnd+1])
			pos = openEnd + 1
			continue
		}

		depth := 1
		scan := openEnd + 1
		endPos := -1
		for scan < len(rawHTML) && depth > 0 {
			nextOpen := strings.Index(low[scan:], "<svg")
			nextClose := strings.Index(low[scan:], "</svg")
			if nextClose < 0 {
				break
			}
			if nextOpen >= 0 && nextOpen < nextClose {
				cand := scan + nextOpen
				cAfter := cand + 4
				if cAfter < len(low) && (low[cAfter] == '>' || low[cAfter] == '/' || unicode.IsSpace(rune(low[cAfter]))) {
					cEnd := strings.IndexByte(low[cand:], '>')
					if cEnd >= 0 && rawHTML[cand+cEnd-1] != '/' {
						depth++
					}
					if cEnd >= 0 {
						scan = cand + cEnd + 1
						continue
					}
				}
				scan = cAfter
				continue
			}
			closeTag := scan + nextClose
			closeEnd := strings.IndexByte(low[closeTag:], '>')
			if closeEnd < 0 {
				break
			}
			depth--
			scan = closeTag + closeEnd + 1
			if depth == 0 {
				endPos = scan
			}
		}
		if endPos > start {
			out = append(out, rawHTML[start:endPos])
			pos = endPos
		} else {
			pos = openEnd + 1
		}
	}
	return out
}

func stripInlineSVGs(rawHTML string) string {
	svgs := extractInlineSVGs(rawHTML)
	if len(svgs) == 0 {
		return rawHTML
	}
	res := rawHTML
	for _, s := range svgs {
		res = strings.Replace(res, s, " ", 1)
	}
	return res
}

func stripHTMLTables(rawHTML string) string {
	low := strings.ToLower(rawHTML)
	if !strings.Contains(low, "<table") {
		return rawHTML
	}
	var out strings.Builder
	pos := 0
	for pos < len(rawHTML) {
		rel := strings.Index(low[pos:], "<table")
		if rel < 0 {
			out.WriteString(rawHTML[pos:])
			break
		}
		start := pos + rel
		out.WriteString(rawHTML[pos:start])
		closeRel := strings.Index(low[start:], "</table>")
		if closeRel < 0 {
			break
		}
		pos = start + closeRel + len("</table>")
	}
	return out.String()
}

func summarizeHTMLStateForPDF(stateJSON string) string {
	trimmed := strings.TrimSpace(stateJSON)
	if trimmed == "" || trimmed == "{}" {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(trimmed), &m); err == nil {
		if len(m) == 0 {
			return ""
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, min(6, len(keys)))
		for i, k := range keys {
			if i >= 6 {
				parts = append(parts, "...")
				break
			}
			b, err := json.Marshal(m[k])
			valStr := string(b)
			if err != nil {
				valStr = fmt.Sprint(m[k])
			}
			if len(valStr) > 36 {
				valStr = valStr[:33] + "..."
			}
			parts = append(parts, k+"="+valStr)
		}
		return strings.Join(parts, ", ")
	}
	if len(trimmed) > 120 {
		return trimmed[:117] + "..."
	}
	return trimmed
}

func zlibCompress(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (e *pdfLayoutEngine) collectInlineSpans(nodes []exportPMNode, base pdfTextStyle) []pdfStyledSpan {
	var spans []pdfStyledSpan
	for _, n := range nodes {
		switch n.Type {
		case "text":
			if n.Text == "" {
				continue
			}
			st := base
			hasBold := false
			hasItalic := false
			hasCode := false
			for _, m := range n.Marks {
				switch m.Type {
				case "bold":
					hasBold = true
				case "italic":
					hasItalic = true
				case "code":
					hasCode = true
				case "strike":
					st.strike = true
				case "underline":
					st.underline = true
				case "highlight":
					st.highlight = true
				case "link":
					st.color = e.pal.accent
					st.underline = true
				}
			}
			if hasCode {
				st.font = pdfFontMono
				st.size = max(8.5, base.size*0.9)
				st.color = e.pal.codeText
			} else if hasBold {
				st.font = pdfFontBold
			} else if hasItalic {
				st.font = pdfFontItalic
			}
			spans = append(spans, pdfStyledSpan{text: n.Text, style: st})

		case "hardBreak":
			spans = append(spans, pdfStyledSpan{text: "\n", style: base})

		case "inlineMath":
			latex := strings.TrimSpace(attrString(n.Attrs, "latex"))
			if latex != "" {
				st := base
				st.font = pdfFontMono
				st.size = max(8.5, base.size*0.92)
				spans = append(spans, pdfStyledSpan{text: cleanLaTeXForPDF(latex), style: st})
			}

		case "noteLink":
			lbl := strings.TrimSpace(attrString(n.Attrs, "label"))
			if lbl == "" {
				lbl = strings.TrimSpace(attrString(n.Attrs, "rawTarget"))
			}
			if lbl != "" {
				st := base
				st.color = e.pal.accent
				spans = append(spans, pdfStyledSpan{text: "[[" + lbl + "]]", style: st})
			}

		default:
			if len(n.Content) > 0 {
				spans = append(spans, e.collectInlineSpans(n.Content, base)...)
			}
		}
	}
	return spans
}

func (e *pdfLayoutEngine) drawWrappedTextBlock(text string, style pdfTextStyle, x, maxW float64) {
	if strings.TrimSpace(text) == "" {
		return
	}
	e.drawStyledSpans([]pdfStyledSpan{{text: text, style: style}}, x, maxW)
}

func (e *pdfLayoutEngine) drawStyledSpans(spans []pdfStyledSpan, x, maxW float64) {
	if len(spans) == 0 {
		return
	}
	tokens := tokenizeStyledSpans(spans, maxW)
	if len(tokens) == 0 {
		return
	}

	var curLine []pdfStyledToken
	curW := 0.0
	lineH := spans[0].style.lineHeight
	if lineH <= 0 {
		lineH = 16
	}

	flushLine := func() {
		e.ensureSpace(lineH + 2)
		baselineY := e.curY - lineH*0.76
		cx := x
		for i := 0; i < len(curLine); {
			tok := curLine[i]
			if !tok.style.highlight && !tok.style.underline && !tok.style.strike {
				var merged strings.Builder
				merged.WriteString(tok.text)
				mergedW := tok.width
				j := i + 1
				for j < len(curLine) && curLine[j].style == tok.style {
					merged.WriteString(curLine[j].text)
					mergedW += curLine[j].width
					j++
				}
				if s := merged.String(); s != "" {
					e.drawSingleLineText(s, cx, baselineY, tok.style)
				}
				cx += mergedW
				i = j
				continue
			}
			if tok.text != "" {
				if tok.style.highlight {
					fmt.Fprintf(e.curPage, "q %.3f %.3f %.3f rg %.2f %.2f %.2f %.2f re f Q\n",
						e.pal.markBg.r, e.pal.markBg.g, e.pal.markBg.b,
						cx, baselineY-tok.style.size*0.22, tok.width, tok.style.size*1.15)
				}
				e.drawSingleLineText(tok.text, cx, baselineY, tok.style)
				if tok.style.underline {
					uy := baselineY - tok.style.size*0.14
					fmt.Fprintf(e.curPage, "q 0.65 w %.3f %.3f %.3f RG %.2f %.2f m %.2f %.2f l S Q\n",
						tok.style.color.r, tok.style.color.g, tok.style.color.b, cx, uy, cx+tok.width, uy)
				}
				if tok.style.strike {
					sy := baselineY + tok.style.size*0.28
					fmt.Fprintf(e.curPage, "q 0.65 w %.3f %.3f %.3f RG %.2f %.2f m %.2f %.2f l S Q\n",
						tok.style.color.r, tok.style.color.g, tok.style.color.b, cx, sy, cx+tok.width, sy)
				}
			}
			cx += tok.width
			i++
		}
		e.curY -= lineH
		curLine = curLine[:0]
		curW = 0
	}

	for _, tok := range tokens {
		if tok.isNL {
			flushLine()
			continue
		}
		if len(curLine) == 0 && strings.TrimSpace(tok.text) == "" {
			continue
		}
		if curW+tok.width > maxW && len(curLine) > 0 {
			flushLine()
			if strings.TrimSpace(tok.text) == "" {
				continue
			}
		}
		if tok.style.lineHeight > lineH {
			lineH = tok.style.lineHeight
		}
		curLine = append(curLine, tok)
		curW += tok.width
	}
	if len(curLine) > 0 {
		flushLine()
	}
}

func tokenizeStyledSpans(spans []pdfStyledSpan, maxW float64) []pdfStyledToken {
	var out []pdfStyledToken
	for _, sp := range spans {
		var word []rune
		emitRunes := func(rs []rune) {
			if len(rs) == 0 {
				return
			}
			s := string(rs)
			w := measurePDFStringWidth(s, sp.style)
			if w <= maxW || len(rs) <= 1 {
				out = append(out, pdfStyledToken{text: s, width: w, style: sp.style})
				return
			}
			// Hard-break overlong unbroken tokens (e.g. URLs/hashes) so they never overflow margins.
			var sub []rune
			subW := 0.0
			for _, r := range rs {
				rw := measurePDFRuneWidth(r, sp.style)
				if subW+rw > maxW && len(sub) > 0 {
					out = append(out, pdfStyledToken{text: string(sub), width: subW, style: sp.style})
					sub = sub[:0]
					subW = 0
				}
				sub = append(sub, r)
				subW += rw
			}
			if len(sub) > 0 {
				out = append(out, pdfStyledToken{text: string(sub), width: subW, style: sp.style})
			}
		}

		for _, r := range sp.text {
			switch {
			case r == '\r':
				continue
			case r == '\n':
				emitRunes(word)
				word = word[:0]
				out = append(out, pdfStyledToken{isNL: true, style: sp.style})
			case r == ' ' || r == '\t':
				emitRunes(word)
				word = word[:0]
				spaceStr := " "
				if r == '\t' {
					spaceStr = "    "
				}
				out = append(out, pdfStyledToken{
					text:  spaceStr,
					width: measurePDFStringWidth(spaceStr, sp.style),
					style: sp.style,
				})
			case isCJKOrWidePDFRune(r):
				emitRunes(word)
				word = word[:0]
				emitRunes([]rune{r})
			default:
				word = append(word, r)
				if r == '-' || r == '/' {
					emitRunes(word)
					word = word[:0]
				}
			}
		}
		emitRunes(word)
	}
	return out
}

func wrapPlainLine(line string, style pdfTextStyle, maxW float64) []string {
	if line == "" {
		return []string{""}
	}
	tokens := tokenizeStyledSpans([]pdfStyledSpan{{text: line, style: style}}, maxW)
	var (
		lines []string
		cur   strings.Builder
		curW  float64
	)
	for _, tok := range tokens {
		if tok.isNL {
			lines = append(lines, cur.String())
			cur.Reset()
			curW = 0
			continue
		}
		if curW+tok.width > maxW && cur.Len() > 0 {
			lines = append(lines, strings.TrimRight(cur.String(), " "))
			cur.Reset()
			curW = 0
			if strings.TrimSpace(tok.text) == "" {
				continue
			}
		}
		cur.WriteString(tok.text)
		curW += tok.width
	}
	if cur.Len() > 0 || len(lines) == 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

// drawSingleLineText emits one horizontal line of text at (x, baselineY), switching seamlessly
// between standard WinAnsi fonts (/F1../F4) and UTF-16BE Type0 CID font (/F5) for CJK/Unicode runes
// so PDF syntax is NEVER corrupted by raw UTF-8 bytes or unescaped characters.
func (e *pdfLayoutEngine) drawSingleLineText(s string, x, baselineY float64, style pdfTextStyle) {
	if s == "" {
		return
	}
	type fontSeg struct {
		cjk     bool
		winByte []byte
		runes   []rune
		width   float64
	}

	var segs []fontSeg
	for _, r := range s {
		if r < 0x20 && r != '\t' {
			continue
		}
		if b, ok := encodeWinAnsiByte(r); ok {
			rw := measurePDFRuneWidth(r, style)
			if len(segs) > 0 && !segs[len(segs)-1].cjk {
				last := &segs[len(segs)-1]
				last.winByte = append(last.winByte, b)
				last.width += rw
			} else {
				segs = append(segs, fontSeg{
					cjk:     false,
					winByte: []byte{b},
					width:   rw,
				})
			}
		} else {
			e.usedCJK = true
			rw := measurePDFRuneWidth(r, style)
			if len(segs) > 0 && segs[len(segs)-1].cjk {
				last := &segs[len(segs)-1]
				last.runes = append(last.runes, r)
				last.width += rw
			} else {
				segs = append(segs, fontSeg{
					cjk:   true,
					runes: []rune{r},
					width: rw,
				})
			}
		}
	}
	if len(segs) == 0 {
		return
	}

	cx := x
	for _, seg := range segs {
		if seg.cjk {
			hexUTF16 := encodeUTF16BEHex(seg.runes)
			fmt.Fprintf(e.curPage, "BT %s %.2f Tf %.3f %.3f %.3f rg %.2f %.2f Td <%s> Tj ET\n",
				pdfFontCJK, style.size,
				style.color.r, style.color.g, style.color.b,
				cx, baselineY, hexUTF16)
		} else {
			lit := escapePDFLiteralBytes(seg.winByte)
			fmt.Fprintf(e.curPage, "BT %s %.2f Tf %.3f %.3f %.3f rg %.2f %.2f Td (%s) Tj ET\n",
				style.font, style.size,
				style.color.r, style.color.g, style.color.b,
				cx, baselineY, lit)
		}
		cx += seg.width
	}
}

func encodeWinAnsiByte(r rune) (byte, bool) {
	if r >= 0x20 && r <= 0x7E {
		return byte(r), true
	}
	if r >= 0xA0 && r <= 0xFF {
		return byte(r), true
	}
	switch r {
	case '•':
		return 0x95, true
	case '–':
		return 0x96, true
	case '—':
		return 0x97, true
	case '‘':
		return 0x91, true
	case '’':
		return 0x92, true
	case '“':
		return 0x93, true
	case '”':
		return 0x94, true
	case '…':
		return 0x85, true
	case '€':
		return 0x80, true
	case '™':
		return 0x99, true
	}
	return 0, false
}

func escapePDFLiteralBytes(raw []byte) string {
	var b strings.Builder
	b.Grow(len(raw) + 8)
	for _, c := range raw {
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '(':
			b.WriteString(`\(`)
		case c == ')':
			b.WriteString(`\)`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c >= 0x20 && c <= 0x7E:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, `\%03o`, c)
		}
	}
	return b.String()
}

func encodeUTF16BEHex(runes []rune) string {
	u16 := utf16.Encode(runes)
	raw := make([]byte, len(u16)*2)
	for i, v := range u16 {
		raw[i*2] = byte(v >> 8)
		raw[i*2+1] = byte(v)
	}
	return strings.ToUpper(hex.EncodeToString(raw))
}

func encodePDFUnicodeTextHex(s string) string {
	u16 := utf16.Encode([]rune(s))
	raw := make([]byte, 2+len(u16)*2)
	raw[0] = 0xFE
	raw[1] = 0xFF
	for i, v := range u16 {
		raw[2+i*2] = byte(v >> 8)
		raw[2+i*2+1] = byte(v)
	}
	return strings.ToUpper(hex.EncodeToString(raw))
}

func isCJKOrWidePDFRune(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r) ||
		(r >= 0x3000 && r <= 0x303F) ||
		(r >= 0xFF00 && r <= 0xFFEF)
}

func measurePDFRuneWidth(r rune, style pdfTextStyle) float64 {
	if style.font == pdfFontMono {
		if isCJKOrWidePDFRune(r) {
			return style.size * 1.0
		}
		return style.size * 0.60
	}
	if isCJKOrWidePDFRune(r) {
		return style.size * 1.0
	}
	if _, ok := encodeWinAnsiByte(r); !ok {
		return style.size * 0.92
	}
	switch r {
	case ' ', '\t':
		return style.size * 0.28
	case 'i', 'l', 'I', '!', '.', ',', ':', ';', '|', '\'':
		return style.size * 0.27
	case 'f', 'j', 'r', 't', '(', ')', '[', ']', '{', '}':
		return style.size * 0.34
	case 'm', 'w', 'M', 'W', '@', '%':
		return style.size * 0.80
	default:
		if unicode.IsUpper(r) {
			return style.size * 0.67
		}
		return style.size * 0.54
	}
}

func measurePDFStringWidth(s string, style pdfTextStyle) float64 {
	var total float64
	for _, r := range s {
		total += measurePDFRuneWidth(r, style)
	}
	return total
}

var latexPDFReplacements = strings.NewReplacer(
	`\alpha`, "α", `\beta`, "β", `\gamma`, "γ", `\delta`, "δ", `\epsilon`, "ε",
	`\lambda`, "λ", `\mu`, "μ", `\pi`, "π", `\sigma`, "σ", `\theta`, "θ", `\omega`, "ω",
	`\Delta`, "Δ", `\Sigma`, "Σ", `\Omega`, "Ω",
	`\rightarrow`, "→", `\leftarrow`, "←", `\Rightarrow`, "⇒", `\leftrightarrow`, "↔",
	`\leq`, "≤", `\le`, "≤", `\geq`, "≥", `\ge`, "≥", `\neq`, "≠", `\ne`, "≠",
	`\approx`, "≈", `\times`, "×", `\cdot`, "·", `\pm`, "±", `\infty`, "∞",
	`\sum`, "∑", `\prod`, "∏", `\int`, "∫", `\partial`, "∂", `\nabla`, "∇", `\in`, "∈",
)

func cleanLaTeXForPDF(latex string) string {
	return latexPDFReplacements.Replace(strings.TrimSpace(latex))
}

func (e *pdfLayoutEngine) assemblePDF(docTitle string) ([]byte, error) {
	if len(e.pages) == 0 {
		e.startNewPage()
	}

	// Stamp page numbers in footer across all pages.
	totalPages := len(e.pages)
	footerStyle := pdfTextStyle{
		font:       pdfFontRegular,
		size:       8.5,
		lineHeight: 11,
		color:      e.pal.muted,
	}
	for idx, pBuf := range e.pages {
		label := fmt.Sprintf("Page %d of %d", idx+1, totalPages)
		lw := measurePDFStringWidth(label, footerStyle)
		fx := pdfPageWidth - pdfMarginRight - lw
		fy := 26.0
		fmt.Fprintf(pBuf, "BT %s %.2f Tf %.3f %.3f %.3f rg %.2f %.2f Td (%s) Tj ET\n",
			pdfFontRegular, footerStyle.size,
			e.pal.muted.r, e.pal.muted.g, e.pal.muted.b,
			fx, fy, escapePDFLiteralBytes([]byte(label)))
	}

	// Build PDF objects table (1-indexed).
	var objects [][]byte
	addObj := func(body []byte) int {
		objects = append(objects, body)
		return len(objects)
	}
	reserveObj := func() int {
		objects = append(objects, nil)
		return len(objects)
	}
	setObj := func(id int, body []byte) {
		objects[id-1] = body
	}

	catalogID := reserveObj()
	pagesID := reserveObj()

	// Base Type1 WinAnsi fonts (/F1../F4).
	f1ID := addObj([]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"))
	f2ID := addObj([]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>"))
	f3ID := addObj([]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Oblique /Encoding /WinAnsiEncoding >>"))
	f4ID := addObj([]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>"))

	var f5ID int
	if e.usedCJK {
		cidFontID := addObj([]byte(
			"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /STSong-Light " +
				"/CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 4 >> /DW 1000 >>",
		))
		f5ID = addObj([]byte(fmt.Sprintf(
			"<< /Type /Font /Subtype /Type0 /BaseFont /STSong-Light /Encoding /UniGB-UTF16-H /DescendantFonts [ %d 0 R ] >>",
			cidFontID,
		)))
	}

	// Image XObjects.
	imgObjIDs := make(map[string]int, len(e.images))
	for _, img := range e.images {
		smaskRef := ""
		if len(img.smaskData) > 0 {
			var smBuf bytes.Buffer
			fmt.Fprintf(&smBuf,
				"<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>\nstream\n",
				img.width, img.height, len(img.smaskData))
			smBuf.Write(img.smaskData)
			smBuf.WriteString("\nendstream")
			smID := addObj(smBuf.Bytes())
			smaskRef = fmt.Sprintf(" /SMask %d 0 R", smID)
		}

		var imBuf bytes.Buffer
		fmt.Fprintf(&imBuf,
			"<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter %s%s /Length %d >>\nstream\n",
			img.width, img.height, img.colorSpc, img.filter, smaskRef, len(img.data))
		imBuf.Write(img.data)
		imBuf.WriteString("\nendstream")
		imgObjIDs[img.name] = addObj(imBuf.Bytes())
	}

	// Shared Resources dictionary.
	var resBuf strings.Builder
	resBuf.WriteString("<< /Font << ")
	fmt.Fprintf(&resBuf, "/F1 %d 0 R /F2 %d 0 R /F3 %d 0 R /F4 %d 0 R", f1ID, f2ID, f3ID, f4ID)
	if f5ID > 0 {
		fmt.Fprintf(&resBuf, " /F5 %d 0 R", f5ID)
	}
	resBuf.WriteString(" >>")
	if len(e.images) > 0 {
		resBuf.WriteString(" /XObject <<")
		for _, img := range e.images {
			fmt.Fprintf(&resBuf, " %s %d 0 R", img.name, imgObjIDs[img.name])
		}
		resBuf.WriteString(" >>")
	}
	resBuf.WriteString(" >>")
	resourcesID := addObj([]byte(resBuf.String()))

	// Page & content stream objects.
	kidRefs := make([]string, 0, len(e.pages))
	for _, pBuf := range e.pages {
		streamData := pBuf.Bytes()
		var cObj bytes.Buffer
		fmt.Fprintf(&cObj, "<< /Length %d >>\nstream\n", len(streamData))
		cObj.Write(streamData)
		if len(streamData) == 0 || streamData[len(streamData)-1] != '\n' {
			cObj.WriteByte('\n')
		}
		cObj.WriteString("endstream")
		contentID := addObj(cObj.Bytes())

		pageDict := fmt.Sprintf(
			"<< /Type /Page /Parent %d 0 R /MediaBox [ 0 0 %.2f %.2f ] /Resources %d 0 R /Contents %d 0 R >>",
			pagesID, pdfPageWidth, pdfPageHeight, resourcesID, contentID,
		)
		pageID := addObj([]byte(pageDict))
		kidRefs = append(kidRefs, fmt.Sprintf("%d 0 R", pageID))
	}

	setObj(pagesID, []byte(fmt.Sprintf(
		"<< /Type /Pages /Kids [ %s ] /Count %d >>",
		strings.Join(kidRefs, " "), len(kidRefs),
	)))
	setObj(catalogID, []byte(fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesID)))

	infoTitle := docTitle
	if infoTitle == "" {
		infoTitle = "Untitled Note"
	}
	infoID := addObj([]byte(fmt.Sprintf(
		"<< /Title <%s> /Producer (Mote Pure-Go PDF Exporter) >>",
		encodePDFUnicodeTextHex(infoTitle),
	)))

	// Serialize complete %PDF-1.4 file with exact byte offsets in xref table.
	var out bytes.Buffer
	out.Grow(32768)
	out.Write([]byte("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n"))

	offsets := make([]int, len(objects)+1)
	for i, body := range objects {
		objNum := i + 1
		offsets[objNum] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", objNum)
		out.Write(body)
		out.WriteString("\nendobj\n")
	}

	xrefOffset := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", len(objects)+1)
	out.WriteString("0000000000 65535 f \n")
	for objNum := 1; objNum <= len(objects); objNum++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[objNum])
	}

	fmt.Fprintf(&out,
		"trailer\n<< /Size %d /Root %d 0 R /Info %d 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1, catalogID, infoID, xrefOffset,
	)
	return out.Bytes(), nil
}

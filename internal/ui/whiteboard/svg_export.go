package whiteboard

import (
	"bytes"
	"fmt"
	"html"
	"image/png"
	"math"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

// SVGExportOptions customizes standalone vector SVG generation.
type SVGExportOptions struct {
	Dark              bool
	Padding           float64
	IncludeBackground bool
	NotesByID         map[string]noteops.NoteSummary
	Thumbnail         bool
}

// SceneToSVG generates a clean, self-contained, XSS-safe standalone vector SVG cropped to content bounds.
func SceneToSVG(scene Scene, dark bool) string {
	return SceneToSVGWithOptions(scene, SVGExportOptions{
		Dark:              dark,
		Padding:           32,
		IncludeBackground: true,
	})
}

// SceneToThumbnailSVG generates a compact light-surface thumbnail SVG safe for backend storage
// (strictly under backend's 256 KiB thumbnail_svg limit and free of script/event handlers).
func SceneToThumbnailSVG(scene Scene, notesByID map[string]noteops.NoteSummary) string {
	if len(scene.Elements) == 0 {
		return ""
	}
	opts := SVGExportOptions{
		Dark:              false,
		Padding:           28,
		IncludeBackground: false,
		NotesByID:         notesByID,
		Thumbnail:         true,
	}
	const (
		maxThumbBytes  = 200 * 1024
		maxThumbPenPts = 4000
	)
	totalPenPts := 0
	for i := range scene.Elements {
		if scene.Elements[i].Type == ElementPen {
			totalPenPts += len(scene.Elements[i].Points)
			if totalPenPts > maxThumbPenPts {
				break
			}
		}
	}
	if totalPenPts <= maxThumbPenPts {
		svg := SceneToSVGWithOptions(scene, opts)
		if len(svg) <= maxThumbBytes {
			return svg
		}
	}
	// Fallback: omit heavy freehand pen outlines if huge sketch exceeds thumbnail cap.
	light := make([]Element, 0, len(scene.Elements))
	for _, el := range scene.Elements {
		if el.Type != ElementPen {
			light = append(light, el)
			if len(light) >= 120 {
				break
			}
		}
	}
	if len(light) == 0 {
		return ""
	}
	trimmed := Scene{Version: scene.Version, Viewport: scene.Viewport, Elements: light}
	out := SceneToSVGWithOptions(trimmed, opts)
	if len(out) > maxThumbBytes {
		return ""
	}
	return out
}

// SceneToSVGWithOptions renders scene to a standalone vector SVG string.
func SceneToSVGWithOptions(scene Scene, opts SVGExportOptions) string {
	pad := opts.Padding
	if pad <= 0 {
		pad = 32
	}
	pal := PaletteFor(opts.Dark)
	bgHex := ColorToHex(pal.CanvasBg)

	bounds, ok := SceneBounds(scene.Elements)
	if !ok || len(scene.Elements) == 0 {
		const w, h = 480, 300
		var b strings.Builder
		fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d">`, w, h, w, h)
		if opts.IncludeBackground {
			fmt.Fprintf(&b, `<rect x="0" y="0" width="%d" height="%d" fill="%s"/>`, w, h, bgHex)
		}
		b.WriteString(`</svg>`)
		return b.String()
	}

	vx := bounds.X - pad
	vy := bounds.Y - pad
	vw := math.Max(80, bounds.Width+pad*2)
	vh := math.Max(60, bounds.Height+pad*2)

	byID := indexElements(scene.Elements)

	// Render frames first so they sit cleanly behind nested content.
	ordered := make([]Element, 0, len(scene.Elements))
	for _, el := range scene.Elements {
		if el.Type == ElementFrame {
			ordered = append(ordered, el)
		}
	}
	for _, el := range scene.Elements {
		if el.Type != ElementFrame {
			ordered = append(ordered, el)
		}
	}

	var b strings.Builder
	b.Grow(len(ordered)*256 + 256)
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="%.1f %.1f %.1f %.1f" width="%d" height="%d">`,
		vx, vy, vw, vh, int(math.Round(vw)), int(math.Round(vh)))
	if opts.IncludeBackground {
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`, vx, vy, vw, vh, bgHex)
	}
	for _, el := range ordered {
		writeElementSVG(&b, el, opts, pal, byID)
	}
	b.WriteString(`</svg>`)
	return b.String()
}

// RenderSceneToPNG renders scene directly through the MyGo GPU Painter pipeline at 2.0× Retina scale
// and encodes the resulting framebuffer to PNG bytes.
func RenderSceneToPNG(scene Scene, dark bool, deps contracts.WhiteboardDeps) ([]byte, error) {
	const (
		padding  = 36.0
		maxDimPx = 4096.0
		scale    = 2.0
	)

	var baseW, baseH float64 = 960, 600
	vp := Viewport{X: 0, Y: 0, Zoom: 1}
	if bounds, ok := SceneBounds(scene.Elements); ok && len(scene.Elements) > 0 {
		baseW = math.Max(320, bounds.Width+padding*2)
		baseH = math.Max(220, bounds.Height+padding*2)
		vp = Viewport{
			X:    padding - bounds.X,
			Y:    padding - bounds.Y,
			Zoom: 1.0,
		}
	}

	effScale := scale
	if baseW*effScale > maxDimPx {
		effScale = maxDimPx / baseW
	}
	if baseH*effScale > maxDimPx {
		effScale = math.Min(effScale, maxDimPx/baseH)
	}
	if effScale < 0.5 {
		effScale = 0.5
	}

	dipW := max(1, int(math.Round(baseW)))
	dipH := max(1, int(math.Round(baseH)))
	notesByID := buildNotesIndex(deps)

	img := ui.Render(func(c *ui.Context) {
		theme.WithDark(dark, func() {
			pal := PaletteFor(dark)
			ui.Box(c).Width(float32(dipW)).Height(float32(dipH)).Background(pal.CanvasBg).Draw(func(p *ui.Painter, r ui.Rect) {
				drawDotGrid(p, r, vp, pal)
				drawSceneContents(p, r, scene, vp, pal, deps, notesByID, nil, nil, nil, false)
			})
		})
	}, dipW, dipH, float32(effScale))

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode canvas png: %w", err)
	}
	return buf.Bytes(), nil
}

func writeElementSVG(b *strings.Builder, el Element, opts SVGExportOptions, pal BoardPalette, byID map[string]Element) {
	stroke := ColorToHex(pal.ResolveStroke(el.StrokeColor))
	fillCol := pal.ResolveFill(el.FillColor)
	fill := "none"
	if fillCol.A > 0 {
		fill = ColorToHex(fillCol)
	}
	sw := math.Max(0.5, el.StrokeWidth)
	op := clampFloat(el.Opacity, 0.05, 1)
	dashAttr := ""
	if el.StrokeStyle == StrokeDashed {
		dashAttr = ` stroke-dasharray="8 6"`
	}
	opAttr := ""
	if op < 0.999 {
		opAttr = fmt.Sprintf(` opacity="%.2f"`, op)
	}

	const fontFamily = `-apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei UI", "Noto Sans CJK SC", "Helvetica Neue", sans-serif`
	inkHex := ColorToHex(pal.Text)
	shapeTextHex := ColorToHex(pal.ResolveShapeTextColor(el.FillColor, fillCol))
	standaloneTextHex := ColorToHex(pal.ResolveTextColor(el.StrokeColor))
	mutedHex := ColorToHex(pal.TextMuted)
	subtleHex := ColorToHex(pal.TextSubtle)

	borderHex := "#e5e5e5"
	cardBorderHex := "#dcdcdc"
	if opts.Dark {
		borderHex = "#3a3a40"
		cardBorderHex = "#3f3f46"
	}

	switch el.Type {
	case ElementFrame:
		frameBg := "rgba(255,255,255,0.45)"
		if opts.Dark {
			frameBg = "rgba(38,38,38,0.45)"
		}
		if el.FillColor != "" && el.FillColor != "transparent" {
			frameBg = fill
		}
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="%s" stroke="%s" stroke-width="1.25" stroke-dasharray="6 4"/>`,
			el.X, el.Y, el.Width, el.Height, frameBg, borderHex)
		title := strings.TrimSpace(el.Title)
		if title == "" {
			title = "Frame"
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="12" font-weight="600" fill="%s">%s</text>`,
			el.X+6, el.Y-8, escapeSVGAttr(fontFamily), mutedHex, escapeSVGText(title))
		b.WriteString(`</g>`)

	case ElementRect:
		cr := 12.0
		if el.CornerRadius != nil {
			cr = math.Max(0, *el.CornerRadius)
		}
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.1f" fill="%s" stroke="%s" stroke-width="%.1f"%s/>`,
			el.X, el.Y, el.Width, el.Height, cr, fill, stroke, sw, dashAttr)
		if strings.TrimSpace(el.Text) != "" {
			fs := elementFontSize(el, 14)
			writeCenteredMultilineSVGText(b, el.Text, el.X+el.Width/2, el.Y+el.Height/2, el.Width-20, fs, shapeTextHex, fontFamily)
		}
		b.WriteString(`</g>`)

	case ElementEllipse:
		cx := el.X + el.Width/2
		cy := el.Y + el.Height/2
		rx := math.Max(1, el.Width/2)
		ry := math.Max(1, el.Height/2)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<ellipse cx="%.1f" cy="%.1f" rx="%.1f" ry="%.1f" fill="%s" stroke="%s" stroke-width="%.1f"%s/>`,
			cx, cy, rx, ry, fill, stroke, sw, dashAttr)
		if strings.TrimSpace(el.Text) != "" {
			fs := elementFontSize(el, 14)
			writeCenteredMultilineSVGText(b, el.Text, cx, cy, el.Width*0.72, fs, shapeTextHex, fontFamily)
		}
		b.WriteString(`</g>`)

	case ElementDiamond:
		cx := el.X + el.Width/2
		cy := el.Y + el.Height/2
		pts := fmt.Sprintf("%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f",
			cx, el.Y, el.X+el.Width, cy, cx, el.Y+el.Height, el.X, cy)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<polygon points="%s" fill="%s" stroke="%s" stroke-width="%.1f" stroke-linejoin="round"%s/>`,
			pts, fill, stroke, sw, dashAttr)
		if strings.TrimSpace(el.Text) != "" {
			fs := elementFontSize(el, 14)
			writeCenteredMultilineSVGText(b, el.Text, cx, cy, el.Width*0.58, fs, shapeTextHex, fontFamily)
		}
		b.WriteString(`</g>`)

	case ElementSticky:
		tc := pal.StickyTone(string(normalizeStickyTone(el.Tone)))
		bg, border, textHex := ColorToHex(tc.Bg), ColorToHex(tc.Border), ColorToHex(tc.Text)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="10" fill="rgba(15,23,42,0.08)"/>`,
			el.X+1, el.Y+3, el.Width, el.Height)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="10" fill="%s" stroke="%s" stroke-width="1"/>`,
			el.X, el.Y, el.Width, el.Height, bg, border)
		if strings.TrimSpace(el.Text) != "" {
			fs := elementFontSize(el, 14)
			writeTopLeftMultilineSVGText(b, el.Text, el.X+14, el.Y+18, el.Width-28, el.Height-28, fs, textHex, fontFamily)
		}
		b.WriteString(`</g>`)

	case ElementText:
		if strings.TrimSpace(el.Text) == "" {
			return
		}
		fs := elementFontSize(el, 16)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		writeTopLeftMultilineSVGText(b, el.Text, el.X+4, el.Y+4, math.Max(40, el.Width-8), math.Max(fs*1.5, el.Height), fs, standaloneTextHex, fontFamily)
		b.WriteString(`</g>`)

	case ElementPen:
		outline := GetElementPenOutline(el)
		d := OutlineToSVGPath(outline, el.X, el.Y)
		if d == "" {
			return
		}
		fmt.Fprintf(b, `<path d="%s" fill="%s"%s/>`, d, stroke, opAttr)

	case ElementArrow, ElementLine:
		start, end := ResolveConnectorEndpoints(el, byID)
		var orthoPts []Point
		fmt.Fprintf(b, `<g%s>`, opAttr)
		if el.Routing == RoutingOrthogonal {
			orthoPts = ResolveConnectorOrthoPoints(el, byID)
			d := buildRoundedOrthoSVGPathD(orthoPts, 6.0)
			fmt.Fprintf(b, `<path d="%s" fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round"%s/>`,
				d, stroke, sw, dashAttr)
		} else if el.Routing == RoutingCurved {
			ctrl := ConnectorControlPoint(start, end, el.Routing)
			fmt.Fprintf(b, `<path d="M %.1f %.1f Q %.1f %.1f %.1f %.1f" fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round"%s/>`,
				start.X, start.Y, ctrl.X, ctrl.Y, end.X, end.Y, stroke, sw, dashAttr)
		} else {
			fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%.1f" stroke-linecap="round"%s/>`,
				start.X, start.Y, end.X, end.Y, stroke, sw, dashAttr)
		}
		if el.StartArrowhead == ArrowheadArrow {
			var tan Point
			if el.Routing == RoutingOrthogonal && len(orthoPts) >= 2 {
				tan = OrthoConnectorTangent(orthoPts, true)
			} else {
				tan = ConnectorTangent(start, end, el.Routing, true)
			}
			writeSVGArrowhead(b, start, tan, sw, stroke)
		}
		if el.EndArrowhead == ArrowheadArrow {
			var tan Point
			if el.Routing == RoutingOrthogonal && len(orthoPts) >= 2 {
				tan = OrthoConnectorTangent(orthoPts, false)
			} else {
				tan = ConnectorTangent(start, end, el.Routing, false)
			}
			writeSVGArrowhead(b, end, tan, sw, stroke)
		}
		if strings.TrimSpace(el.Label) != "" {
			pillBg := ColorToHex(pal.CardBg)
			labelText := strings.TrimSpace(el.Label)
			estW := math.Max(36, MeasureApproxTextWidth(labelText, 11.5)+16)
			estH := 24.0
			var center Point
			if el.Routing == RoutingOrthogonal && len(orthoPts) >= 2 {
				center = OrthoConnectorLabelPosition(orthoPts, estW, estH, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
			} else {
				center = ConnectorLabelPosition(
					start, end, el.Routing, estW, estH,
					el.StartArrowhead == ArrowheadArrow,
					el.EndArrowhead == ArrowheadArrow,
				)
			}
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="6" fill="%s" stroke="%s" stroke-width="1"/>`,
				center.X-estW/2, center.Y-estH/2, estW, estH, pillBg, cardBorderHex)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="11.5" fill="%s">%s</text>`,
				center.X, center.Y, escapeSVGAttr(fontFamily), inkHex, escapeSVGText(labelText))
		}
		b.WriteString(`</g>`)

	case ElementImage:
		cardBg := ColorToHex(pal.CardSubtle)
		if cardBg == "none" {
			cardBg = ColorToHex(pal.CardBg)
		}
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="10" fill="%s" stroke="%s" stroke-width="1"/>`,
			el.X, el.Y, el.Width, el.Height, cardBg, cardBorderHex)
		caption := strings.TrimSpace(el.Alt)
		if caption == "" {
			caption = "Image"
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="12" fill="%s">%s</text>`,
			el.X+el.Width/2, el.Y+el.Height/2, escapeSVGAttr(fontFamily), subtleHex, escapeSVGText(truncateRunes(caption, 24)))
		b.WriteString(`</g>`)

	case ElementNoteCard:
		title := strings.TrimSpace(el.Title)
		folderPath := strings.TrimSpace(el.FolderPath)
		excerpt := strings.TrimSpace(el.Excerpt)
		if opts.NotesByID != nil {
			if live, ok := opts.NotesByID[el.NoteID]; ok {
				if strings.TrimSpace(live.Title) != "" {
					title = strings.TrimSpace(live.Title)
				}
				if strings.TrimSpace(live.FolderPath) != "" {
					folderPath = strings.TrimSpace(live.FolderPath)
				}
				if strings.TrimSpace(live.Excerpt) != "" {
					excerpt = strings.TrimSpace(live.Excerpt)
				}
			}
		}
		if title == "" {
			title = "Untitled"
		}
		cardBg := ColorToHex(pal.CardBg)
		accentHex := ColorToHex(pal.Primary)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="rgba(15,23,42,0.06)"/>`,
			el.X+1, el.Y+2, el.Width, el.Height)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="%s" stroke="%s" stroke-width="1"/>`,
			el.X, el.Y, el.Width, el.Height, cardBg, cardBorderHex)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="3" height="20" rx="1.5" fill="%s"/>`,
			el.X+12, el.Y+14, accentHex)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="14" font-weight="600" fill="%s">%s</text>`,
			el.X+22, el.Y+29, escapeSVGAttr(fontFamily), inkHex, escapeSVGText(truncateRunes(title, 26)))
		bodyY := el.Y + 48
		if folderPath != "" {
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="11" fill="%s">%s</text>`,
				el.X+14, bodyY, escapeSVGAttr(fontFamily), subtleHex, escapeSVGText(truncateRunes(folderPath, 34)))
			bodyY += 18
		}
		if excerpt != "" {
			writeTopLeftMultilineSVGText(b, excerpt, el.X+14, bodyY, el.Width-28, math.Max(20, el.Y+el.Height-bodyY-12), 12, mutedHex, fontFamily)
		}
		b.WriteString(`</g>`)
	}
}

func buildRoundedOrthoSVGPathD(pts []Point, cornerRadius float64) string {
	if len(pts) == 0 {
		return ""
	}
	var d strings.Builder
	fmt.Fprintf(&d, "M %.1f %.1f", pts[0].X, pts[0].Y)
	if len(pts) == 1 {
		return d.String()
	}
	if cornerRadius <= 0 || len(pts) == 2 {
		for i := 1; i < len(pts); i++ {
			fmt.Fprintf(&d, " L %.1f %.1f", pts[i].X, pts[i].Y)
		}
		return d.String()
	}
	for i := 1; i < len(pts)-1; i++ {
		prev := pts[i-1]
		cur := pts[i]
		next := pts[i+1]
		d1 := Distance(prev, cur)
		d2 := Distance(cur, next)
		r := math.Min(cornerRadius, math.Min(d1, d2)*0.45)
		if r < 1.0 || d1 < 1e-3 || d2 < 1e-3 {
			fmt.Fprintf(&d, " L %.1f %.1f", cur.X, cur.Y)
			continue
		}
		inPt := Point{
			X: cur.X - (cur.X-prev.X)/d1*r,
			Y: cur.Y - (cur.Y-prev.Y)/d1*r,
		}
		outPt := Point{
			X: cur.X + (next.X-cur.X)/d2*r,
			Y: cur.Y + (next.Y-cur.Y)/d2*r,
		}
		fmt.Fprintf(&d, " L %.1f %.1f Q %.1f %.1f %.1f %.1f",
			inPt.X, inPt.Y, cur.X, cur.Y, outPt.X, outPt.Y)
	}
	last := pts[len(pts)-1]
	fmt.Fprintf(&d, " L %.1f %.1f", last.X, last.Y)
	return d.String()
}

func writeSVGArrowhead(b *strings.Builder, tip, unitTangent Point, sw float64, stroke string) {
	headLen := math.Max(10, sw*4.2)
	angle := math.Atan2(unitTangent.Y, unitTangent.X)
	spread := 0.45
	x1 := tip.X - headLen*math.Cos(angle-spread)
	y1 := tip.Y - headLen*math.Sin(angle-spread)
	x2 := tip.X - headLen*math.Cos(angle+spread)
	y2 := tip.Y - headLen*math.Sin(angle+spread)
	fmt.Fprintf(b, `<path d="M %.1f %.1f L %.1f %.1f L %.1f %.1f" fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round"/>`,
		x1, y1, tip.X, tip.Y, x2, y2, stroke, sw)
}

func writeCenteredMultilineSVGText(b *strings.Builder, text string, cx, cy, maxW, fontSize float64, color, fontFamily string) {
	lines := wrapTextLines(text, maxW, fontSize)
	if len(lines) == 0 {
		return
	}
	lineH := fontSize * 1.4
	startY := cy - float64(len(lines)-1)*lineH/2
	for i, line := range lines {
		y := startY + float64(i)*lineH
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="%.1f" fill="%s">%s</text>`,
			cx, y, escapeSVGAttr(fontFamily), fontSize, color, escapeSVGText(line))
	}
}

func writeTopLeftMultilineSVGText(b *strings.Builder, text string, x, y, maxW, maxH, fontSize float64, color, fontFamily string) {
	lines := wrapTextLines(text, maxW, fontSize)
	if len(lines) == 0 {
		return
	}
	lineH := fontSize * 1.45
	maxLines := max(1, int(math.Floor(maxH/lineH)))
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[maxLines-1] = appendSingleEllipsis(lines[maxLines-1])
	}
	for i, line := range lines {
		ly := y + fontSize + float64(i)*lineH
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="%.1f" fill="%s">%s</text>`,
			x, ly, escapeSVGAttr(fontFamily), fontSize, color, escapeSVGText(line))
	}
}

// wrapTextLines breaks text into display lines respecting newlines, CJK rune widths,
// and ASCII/Latin word boundaries (falling back to rune breaks for ultra-long unspaced tokens).
func wrapTextLines(text string, maxW, fontSize float64) []string {
	if maxW < fontSize {
		maxW = fontSize * 4
	}
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(rawLines))
	for _, raw := range rawLines {
		if raw == "" {
			out = append(out, "")
			continue
		}
		out = append(out, wrapSingleParagraph(raw, maxW, fontSize)...)
	}
	return out
}

type wrapTokenKind uint8

const (
	wrapTokWord wrapTokenKind = iota
	wrapTokSpace
	wrapTokCJK
)

type wrapToken struct {
	kind  wrapTokenKind
	runes []rune
	width float64
}

func isWrapSpaceRune(r rune) bool {
	return r == ' ' || r == '\t'
}

func isWrapCJKRune(r rune) bool {
	return r >= 0x2E80
}

func tokenizeWrapLine(raw string, fontSize float64) []wrapToken {
	rs := []rune(raw)
	tokens := make([]wrapToken, 0, len(rs))
	for i := 0; i < len(rs); {
		r := rs[i]
		if isWrapSpaceRune(r) {
			tokens = append(tokens, wrapToken{
				kind:  wrapTokSpace,
				runes: rs[i : i+1],
				width: approxRuneWidth(r, fontSize),
			})
			i++
			continue
		}
		if isWrapCJKRune(r) {
			tokens = append(tokens, wrapToken{
				kind:  wrapTokCJK,
				runes: rs[i : i+1],
				width: approxRuneWidth(r, fontSize),
			})
			i++
			continue
		}
		start := i
		w := 0.0
		for i < len(rs) && !isWrapSpaceRune(rs[i]) && !isWrapCJKRune(rs[i]) {
			w += approxRuneWidth(rs[i], fontSize)
			i++
		}
		tokens = append(tokens, wrapToken{
			kind:  wrapTokWord,
			runes: rs[start:i],
			width: w,
		})
	}
	return tokens
}

func wrapSingleParagraph(raw string, maxW, fontSize float64) []string {
	tokens := tokenizeWrapLine(raw, fontSize)
	if len(tokens) == 0 {
		return []string{""}
	}

	var out []string
	var cur strings.Builder
	var curW float64
	wrapped := false

	flushLine := func() {
		line := strings.TrimRight(cur.String(), " \t")
		out = append(out, line)
		cur.Reset()
		curW = 0
		wrapped = true
	}

	writeRunesCharByChar := func(rs []rune) {
		for _, r := range rs {
			rw := approxRuneWidth(r, fontSize)
			if curW+rw > maxW && cur.Len() > 0 {
				flushLine()
			}
			cur.WriteRune(r)
			curW += rw
		}
	}

	for _, tok := range tokens {
		switch tok.kind {
		case wrapTokSpace:
			// Drop leading spaces right after a soft line wrap.
			if cur.Len() == 0 && wrapped {
				continue
			}
			if curW+tok.width > maxW && cur.Len() > 0 {
				flushLine()
				continue
			}
			for _, r := range tok.runes {
				cur.WriteRune(r)
			}
			curW += tok.width

		case wrapTokCJK:
			if curW+tok.width > maxW && cur.Len() > 0 {
				flushLine()
			}
			for _, r := range tok.runes {
				cur.WriteRune(r)
			}
			curW += tok.width

		case wrapTokWord:
			if curW+tok.width <= maxW {
				for _, r := range tok.runes {
					cur.WriteRune(r)
				}
				curW += tok.width
				continue
			}
			// Prefer moving the entire ASCII/Latin word to the next line rather than splitting mid-word.
			if cur.Len() > 0 {
				flushLine()
			}
			if tok.width <= maxW {
				for _, r := range tok.runes {
					cur.WriteRune(r)
				}
				curW += tok.width
			} else {
				// Ultra-long unspaced token exceeds a full line: fall back to rune-level wrapping.
				writeRunesCharByChar(tok.runes)
			}
		}
	}

	if cur.Len() > 0 || len(out) == 0 {
		out = append(out, strings.TrimRight(cur.String(), " \t"))
	}
	return out
}

func approxRuneWidth(r rune, fontSize float64) float64 {
	if r >= 0x2E80 {
		return fontSize * 1.10
	}
	if r == ' ' || r == 'i' || r == 'l' || r == '1' || r == '.' || r == ',' || r == '/' || r == ':' {
		return fontSize * 0.40
	}
	return fontSize * 0.62
}

func elementFontSize(el Element, fallback float64) float64 {
	if el.FontSize != nil && *el.FontSize > 0 {
		return *el.FontSize
	}
	return fallback
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	return strings.TrimRight(string(r[:maxRunes-1]), " \t.…") + "…"
}

// appendSingleEllipsis cleanly trims any trailing punctuation/ellipsis on an overflowed line
// and appends exactly one "…", preventing doubled "……" or ".…" artifacts.
func appendSingleEllipsis(line string) string {
	clean := strings.TrimRight(line, " \t.…")
	r := []rune(clean)
	if len(r) > 4 {
		clean = strings.TrimRight(string(r[:len(r)-1]), " \t.…")
	}
	if clean == "" {
		return "…"
	}
	return clean + "…"
}

var svgSchemeTextRe = regexp.MustCompile(`(?i)\b(javascript|vbscript)(\s*:)`)
var svgDataHTMLTextRe = regexp.MustCompile(`(?i)\b(data)(\s*:\s*text/html)`)

func escapeSVGText(s string) string {
	safe := svgSchemeTextRe.ReplaceAllString(s, "$1\u200b$2")
	safe = svgDataHTMLTextRe.ReplaceAllString(safe, "$1\u200b$2")
	escaped := html.EscapeString(safe)
	escaped = strings.ReplaceAll(escaped, "=", "&#61;")
	return escaped
}

func escapeSVGAttr(s string) string {
	return html.EscapeString(s)
}

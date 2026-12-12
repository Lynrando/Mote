package renderers

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

// RenderMermaidSVG converts any parsed & laid-out Mermaid diagram (all 8 supported
// families: Flowchart, Sequence, State, Class, ER, Mindmap, Gantt, and Pie) into a
// self-contained, crisp <svg> string matching Mote's Light or Dark theme tokens.
// Returns ("", false) when source is empty or fails Mermaid syntax parsing.
func RenderMermaidSVG(source string, maxWidth float32, dark bool) (svg string, ok bool) {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return "", false
	}
	layout := (*Renderer)(nil).LayoutMermaidCached(trimmed)
	if layout == nil || layout.Diagram == nil || layout.Diagram.Error != "" || layout.Diagram.Kind == MermaidUnknown {
		return "", false
	}

	naturalW := max(float32(1), layout.Width)
	naturalH := max(float32(1), layout.Height)
	displayW, displayH := naturalW, naturalH
	if maxWidth > 0 && naturalW > maxWidth {
		ratio := maxWidth / naturalW
		displayW = naturalW * ratio
		displayH = naturalH * ratio
	}

	mp := buildMermaidPalette(dark)

	var sb strings.Builder
	sb.Grow(4096)
	fmt.Fprintf(&sb,
		`<svg xmlns="http://www.w3.org/2000/svg" width="%.2f" height="%.2f" viewBox="0 0 %.2f %.2f" role="img" aria-label="%s" style="max-width:100%%;height:auto;">`,
		displayW, displayH, naturalW, naturalH, svgEscapeXML(layout.Diagram.Kind.Label()),
	)

	theme.WithDark(dark, func() {
		switch layout.Diagram.Kind {
		case MermaidSequence:
			svgSequenceDiagram(&sb, layout, mp)
		case MermaidMindmap:
			svgMindmapDiagram(&sb, layout, mp, dark)
		case MermaidGantt:
			svgGanttDiagram(&sb, layout, mp, dark)
		case MermaidPie:
			svgPieDiagram(&sb, layout, mp, dark)
		default:
			svgLayeredGraph(&sb, layout, mp, dark)
		}
	})

	sb.WriteString(`</svg>`)
	return sb.String(), true
}

// RenderMathSVG renders a pure-Go LaTeX equation (inline or display style) from its
// laid-out MathBox glyph/vector tree into a self-contained inline <svg> string so
// exported standalone HTML notes render math offline without any external CDN.
func RenderMathSVG(latex string, display bool, dark bool) (svg string, ok bool) {
	trimmed := strings.TrimSpace(latex)
	if trimmed == "" {
		return "", false
	}

	fontSize := float32(15)
	padX := float32(2)
	padY := float32(1)
	if display {
		fontSize = 18
		padX = 6
		padY = 4
	}

	box, _ := LayoutMathCached(trimmed, fontSize, display)
	if box == nil {
		return "", false
	}

	minH := fontSize
	if display {
		minH = fontSize * 1.4
	}
	svgW := max(float32(1), box.Width+2*padX)
	svgH := max(minH, box.Height()+2*padY)
	baselineY := (svgH-box.Height())/2 + box.Ascent

	var ink ui.Color
	theme.WithDark(dark, func() {
		ink = theme.Text()
	})

	var styleAttr string
	if display {
		styleAttr = "display:block;margin:0.5em auto;max-width:100%;height:auto;overflow:visible;"
	} else {
		belowBaseline := max(float32(0), svgH-baselineY)
		styleAttr = fmt.Sprintf("vertical-align:-%.2fpx;overflow:visible;", belowBaseline)
	}

	var sb strings.Builder
	sb.Grow(1024)
	fmt.Fprintf(&sb,
		`<svg xmlns="http://www.w3.org/2000/svg" width="%.2f" height="%.2f" viewBox="0 0 %.2f %.2f" role="math" aria-label="%s" style="%s">`,
		svgW, svgH, svgW, svgH, svgEscapeXML(trimmed), styleAttr,
	)

	svgMathBox(&sb, box, padX, baselineY, ink)

	sb.WriteString(`</svg>`)
	return sb.String(), true
}

// --- XML & SVG Primitive Helpers ---

func svgEscapeXML(s string) string {
	if s == "" {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(s) + 8)
	for _, r := range s {
		switch {
		case r == '&':
			sb.WriteString("&amp;")
		case r == '<':
			sb.WriteString("&lt;")
		case r == '>':
			sb.WriteString("&gt;")
		case r == '"':
			sb.WriteString("&quot;")
		case r == '\'':
			sb.WriteString("&#39;")
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r':
			// Drop disallowed XML 1.0 control characters.
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func svgHex(c ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func svgFillAttr(c ui.Color) string {
	if c.A == 0 {
		return `fill="none"`
	}
	if c.A == 255 {
		return fmt.Sprintf(`fill="#%02x%02x%02x"`, c.R, c.G, c.B)
	}
	return fmt.Sprintf(`fill="#%02x%02x%02x" fill-opacity="%.3f"`, c.R, c.G, c.B, float64(c.A)/255.0)
}

func svgStrokeAttr(c ui.Color, width float32) string {
	if c.A == 0 || width <= 0 {
		return `stroke="none"`
	}
	if c.A == 255 {
		return fmt.Sprintf(`stroke="#%02x%02x%02x" stroke-width="%.2f"`, c.R, c.G, c.B, width)
	}
	return fmt.Sprintf(`stroke="#%02x%02x%02x" stroke-opacity="%.3f" stroke-width="%.2f"`, c.R, c.G, c.B, float64(c.A)/255.0, width)
}

func svgRect(sb *strings.Builder, r ui.Rect, radius float32, fill ui.Color, stroke ui.Color, strokeW float32, dash string) {
	fmt.Fprintf(sb, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f"`, r.X, r.Y, max(0, r.W), max(0, r.H))
	if radius > 0 {
		rad := min(radius, min(r.W/2, r.H/2))
		fmt.Fprintf(sb, ` rx="%.2f" ry="%.2f"`, rad, rad)
	}
	sb.WriteByte(' ')
	sb.WriteString(svgFillAttr(fill))
	if stroke.A > 0 && strokeW > 0 {
		sb.WriteByte(' ')
		sb.WriteString(svgStrokeAttr(stroke, strokeW))
		if dash != "" {
			fmt.Fprintf(sb, ` stroke-dasharray="%s"`, dash)
		}
	}
	sb.WriteString(`/>`)
}

func svgRadiiPathD(r ui.Rect, radii [4]float32) string {
	x, y, w, h := r.X, r.Y, max(0, r.W), max(0, r.H)
	maxR := min(w/2, h/2)
	tl := clampFloat32(radii[0], 0, maxR)
	tr := clampFloat32(radii[1], 0, maxR)
	br := clampFloat32(radii[2], 0, maxR)
	bl := clampFloat32(radii[3], 0, maxR)

	var d strings.Builder
	fmt.Fprintf(&d, "M %.2f %.2f L %.2f %.2f", x+tl, y, x+w-tr, y)
	if tr > 0 {
		fmt.Fprintf(&d, " A %.2f %.2f 0 0 1 %.2f %.2f", tr, tr, x+w, y+tr)
	}
	fmt.Fprintf(&d, " L %.2f %.2f", x+w, y+h-br)
	if br > 0 {
		fmt.Fprintf(&d, " A %.2f %.2f 0 0 1 %.2f %.2f", br, br, x+w-br, y+h)
	}
	fmt.Fprintf(&d, " L %.2f %.2f", x+bl, y+h)
	if bl > 0 {
		fmt.Fprintf(&d, " A %.2f %.2f 0 0 1 %.2f %.2f", bl, bl, x, y+h-bl)
	}
	fmt.Fprintf(&d, " L %.2f %.2f", x, y+tl)
	if tl > 0 {
		fmt.Fprintf(&d, " A %.2f %.2f 0 0 1 %.2f %.2f", tl, tl, x+tl, y)
	}
	d.WriteString(" Z")
	return d.String()
}

func svgFillRadii(sb *strings.Builder, r ui.Rect, radii [4]float32, fill ui.Color) {
	fmt.Fprintf(sb, `<path d="%s" %s/>`, svgRadiiPathD(r, radii), svgFillAttr(fill))
}

func svgLine(sb *strings.Builder, x1, y1, x2, y2, strokeW float32, col ui.Color, dash string) {
	if col.A == 0 || strokeW <= 0 {
		return
	}
	fmt.Fprintf(sb, `<line x1="%.2f" y1="%.2f" x2="%.2f" y2="%.2f" %s`, x1, y1, x2, y2, svgStrokeAttr(col, strokeW))
	if dash != "" {
		fmt.Fprintf(sb, ` stroke-dasharray="%s"`, dash)
	}
	sb.WriteString(`/>`)
}

func svgCircle(sb *strings.Builder, cx, cy, r float32, fill, stroke ui.Color, strokeW float32) {
	fmt.Fprintf(sb, `<circle cx="%.2f" cy="%.2f" r="%.2f" %s`, cx, cy, max(0, r), svgFillAttr(fill))
	if stroke.A > 0 && strokeW > 0 {
		sb.WriteByte(' ')
		sb.WriteString(svgStrokeAttr(stroke, strokeW))
	}
	sb.WriteString(`/>`)
}

func svgPolyline(sb *strings.Builder, pts [][2]float32, strokeW float32, col ui.Color) {
	if len(pts) < 2 || col.A == 0 || strokeW <= 0 {
		return
	}
	sb.WriteString(`<polyline fill="none" stroke-linecap="round" stroke-linejoin="round" points="`)
	for i, pt := range pts {
		if i > 0 {
			sb.WriteByte(' ')
		}
		fmt.Fprintf(sb, "%.2f,%.2f", pt[0], pt[1])
	}
	fmt.Fprintf(sb, `" %s/>`, svgStrokeAttr(col, strokeW))
}

func svgFontAttrs(font ui.Font) string {
	var b strings.Builder
	fam := font.Family
	if fam == "" {
		fam = "system-ui, -apple-system, sans-serif"
	}
	fmt.Fprintf(&b, `font-family="%s" font-size="%.2f"`, svgEscapeXML(fam), font.Size)
	if font.Weight > 0 && font.Weight != 400 {
		fmt.Fprintf(&b, ` font-weight="%d"`, font.Weight)
	}
	if font.Italic {
		b.WriteString(` font-style="italic"`)
	}
	return b.String()
}

func svgLeftText(sb *strings.Builder, s string, x, baselineY float32, font ui.Font, col ui.Color) {
	if s == "" || col.A == 0 {
		return
	}
	spaceAttr := ""
	if strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") {
		spaceAttr = ` xml:space="preserve"`
	}
	fmt.Fprintf(sb, `<text x="%.2f" y="%.2f" %s %s%s>%s</text>`,
		x, baselineY, svgFontAttrs(font), svgFillAttr(col), spaceAttr, svgEscapeXML(s))
}

func svgCenteredLines(sb *strings.Builder, lines []string, box ui.Rect, font ui.Font, lineGap float32, col ui.Color) {
	if len(lines) == 0 || col.A == 0 {
		return
	}
	m := font.Metrics()
	lineH := m.Ascent + m.Descent
	asc := m.Ascent
	if lineH <= 0 {
		lineH = font.Size * 1.25
		asc = font.Size * 0.96
	} else if asc <= 0 {
		asc = lineH * 0.78
	}
	totalH := float32(len(lines))*lineH + float32(len(lines)-1)*lineGap
	curTop := box.Y + (box.H-totalH)/2
	cx := box.X + box.W/2

	for _, ln := range lines {
		if ln != "" {
			baseY := curTop + asc
			fmt.Fprintf(sb, `<text x="%.2f" y="%.2f" text-anchor="middle" %s %s>%s</text>`,
				cx, baseY, svgFontAttrs(font), svgFillAttr(col), svgEscapeXML(ln))
		}
		curTop += lineH + lineGap
	}
}

func svgCenteredText(sb *strings.Builder, s string, box ui.Rect, font ui.Font, lineGap float32, col ui.Color) {
	if s == "" {
		return
	}
	if strings.IndexByte(s, '\n') < 0 {
		svgCenteredLines(sb, []string{s}, box, font, lineGap, col)
		return
	}
	svgCenteredLines(sb, strings.Split(s, "\n"), box, font, lineGap, col)
}

func svgLeftLines(sb *strings.Builder, lines []string, box ui.Rect, font ui.Font, lineGap float32, col ui.Color) {
	if len(lines) == 0 || col.A == 0 {
		return
	}
	m := font.Metrics()
	lineH := m.Ascent + m.Descent
	asc := m.Ascent
	if lineH <= 0 {
		lineH = font.Size * 1.25
		asc = font.Size * 0.96
	} else if asc <= 0 {
		asc = lineH * 0.78
	}
	curTop := box.Y
	for _, ln := range lines {
		if ln != "" {
			svgLeftText(sb, ln, box.X, curTop+asc, font, col)
		}
		curTop += lineH + lineGap
	}
}

// --- 1..5. Layered Graph SVG (Flowchart, State, Class, ER) ---

func svgLayeredGraph(sb *strings.Builder, layout *MermaidLayout, mp mermaidPalette, dark bool) {
	if layout.Diagram != nil && layout.Diagram.Title != "" {
		hdrFont := mermaidLabelFont(14.5, 600)
		svgCenteredLines(sb, []string{layout.Diagram.Title}, ui.Rect{X: 0, Y: 6, W: layout.Width, H: 24}, hdrFont, 0, mp.nodeText)
	}

	// 1. Subgraph containers
	titleFont := mermaidLabelFont(11.5, 600)
	for _, sg := range layout.Subgraphs {
		r := ui.Rect{X: sg.X, Y: sg.Y, W: sg.W, H: sg.H}
		svgRect(sb, r, 10, mp.subgraphBg, mp.subgraphStrk, 1.0, "5 4")
		svgLeftText(sb, sg.Subgraph.Title, r.X+12, r.Y+18, titleFont, mp.mutedText)
	}

	// 2. Connector edges & endpoint markers
	for _, el := range layout.Edges {
		svgGraphEdge(sb, el, mp)
	}

	// 3. Nodes
	for _, nl := range layout.Nodes {
		svgGraphNode(sb, nl, mp, dark)
	}

	// 4. Edge midpoint label pills
	edgeFont := mermaidLabelFont(11.5, 500)
	for _, el := range layout.Edges {
		if el.Edge.Label == "" {
			continue
		}
		pill := ui.Rect{
			X: el.LabelPos[0] - el.LabelW/2,
			Y: el.LabelPos[1] - el.LabelH/2,
			W: el.LabelW,
			H: el.LabelH,
		}
		svgRect(sb, pill, el.LabelH/2, mp.labelBg, mp.labelBorder, 0.8, "")
		svgCenteredText(sb, el.Edge.Label, pill, edgeFont, 2, mp.mutedText)
	}
}

func svgGraphEdge(sb *strings.Builder, el MermaidEdgeLayout, mp mermaidPalette) {
	strokeW := float32(1.45)
	if el.Edge.Line == EdgeLineThick {
		strokeW = 2.6
	}
	dash := ""
	if el.Edge.Line == EdgeLineDotted {
		dash = ` stroke-dasharray="5 4"`
	}
	p0, c1, c2, p3 := el.P0, el.C1, el.C2, el.P3
	fmt.Fprintf(sb,
		`<path d="M %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s%s/>`,
		p0[0], p0[1], c1[0], c1[1], c2[0], c2[1], p3[0], p3[1],
		svgStrokeAttr(mp.edgeColor, strokeW), dash,
	)

	if el.Edge.EndMarker != MarkerNone {
		dir := tangentAtEnd(p0, c1, c2, p3)
		svgEdgeMarker(sb, p3, dir, el.Edge.EndMarker, mp.edgeColor, mp.canvasBg)
	}
	if el.Edge.StartMarker != MarkerNone {
		dir := tangentAtStart(p0, c1, c2, p3)
		svgEdgeMarker(sb, p0, dir, el.Edge.StartMarker, mp.edgeColor, mp.canvasBg)
	}

	if el.Edge.StartMult != "" || el.Edge.EndMult != "" {
		mf := mermaidLabelFont(10.5, 500)
		if el.Edge.StartMult != "" {
			pt := evalCubic(p0, c1, c2, p3, 0.14)
			svgLeftText(sb, el.Edge.StartMult, pt[0]+6, pt[1]-4, mf, mp.mutedText)
		}
		if el.Edge.EndMult != "" {
			pt := evalCubic(p0, c1, c2, p3, 0.86)
			svgLeftText(sb, el.Edge.EndMult, pt[0]+6, pt[1]-4, mf, mp.mutedText)
		}
	}
}

func svgEdgeMarker(sb *strings.Builder, tip, dir [2]float32, marker MermaidMarker, stroke, fillBg ui.Color) {
	ux, uy := dir[0], dir[1]
	px, py := -uy, ux

	switch marker {
	case MarkerArrow:
		const l, w float32 = 9.0, 4.2
		bx, by := tip[0]-ux*l, tip[1]-uy*l
		fmt.Fprintf(sb, `<polygon points="%.2f,%.2f %.2f,%.2f %.2f,%.2f" %s/>`,
			tip[0], tip[1], bx+px*w, by+py*w, bx-px*w, by-py*w, svgFillAttr(stroke))

	case MarkerOpenArrow:
		const l, w float32 = 9.0, 4.5
		bx, by := tip[0]-ux*l, tip[1]-uy*l
		svgPolyline(sb, [][2]float32{
			{bx + px*w, by + py*w},
			{tip[0], tip[1]},
			{bx - px*w, by - py*w},
		}, 1.5, stroke)

	case MarkerHollowTriangle:
		const l, w float32 = 11.5, 5.5
		bx, by := tip[0]-ux*l, tip[1]-uy*l
		fmt.Fprintf(sb, `<polygon points="%.2f,%.2f %.2f,%.2f %.2f,%.2f" %s %s stroke-linejoin="round"/>`,
			tip[0], tip[1], bx+px*w, by+py*w, bx-px*w, by-py*w, svgFillAttr(fillBg), svgStrokeAttr(stroke, 1.45))

	case MarkerFilledDiamond, MarkerHollowDiamond:
		const halfL, halfW float32 = 6.5, 4.5
		mx, my := tip[0]-ux*halfL, tip[1]-uy*halfL
		bx, by := tip[0]-ux*2*halfL, tip[1]-uy*2*halfL
		if marker == MarkerFilledDiamond {
			fmt.Fprintf(sb, `<polygon points="%.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f" %s/>`,
				tip[0], tip[1], mx+px*halfW, my+py*halfW, bx, by, mx-px*halfW, my-py*halfW, svgFillAttr(stroke))
		} else {
			fmt.Fprintf(sb, `<polygon points="%.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f" %s %s stroke-linejoin="round"/>`,
				tip[0], tip[1], mx+px*halfW, my+py*halfW, bx, by, mx-px*halfW, my-py*halfW, svgFillAttr(fillBg), svgStrokeAttr(stroke, 1.4))
		}

	case MarkerCross:
		const r float32 = 4.5
		cx, cy := tip[0]-ux*r, tip[1]-uy*r
		svgLine(sb, cx-r, cy-r, cx+r, cy+r, 1.6, stroke, "")
		svgLine(sb, cx-r, cy+r, cx+r, cy-r, 1.6, stroke, "")

	case MarkerCircle:
		const r float32 = 4.0
		cx, cy := tip[0]-ux*r, tip[1]-uy*r
		svgCircle(sb, cx, cy, r, fillBg, stroke, 1.4)

	case MarkerERExactlyOne, MarkerERZeroOrOne, MarkerEROneOrMore, MarkerERZeroOrMore:
		svgEREdgeMarker(sb, tip, dir, marker, stroke, fillBg)
	}
}

func svgEREdgeMarker(sb *strings.Builder, tip, dir [2]float32, marker MermaidMarker, stroke, fillBg ui.Color) {
	ux, uy := dir[0], dir[1]
	px, py := -uy, ux

	drawTee := func(dist, halfW float32) {
		cx, cy := tip[0]-ux*dist, tip[1]-uy*dist
		svgLine(sb, cx-px*halfW, cy-py*halfW, cx+px*halfW, cy+py*halfW, 1.45, stroke, "")
	}
	drawCrowFoot := func(forkDist, halfW float32) {
		fx, fy := tip[0]-ux*forkDist, tip[1]-uy*forkDist
		svgPolyline(sb, [][2]float32{
			{tip[0] + px*halfW, tip[1] + py*halfW},
			{fx, fy},
			{tip[0] - px*halfW, tip[1] - py*halfW},
		}, 1.45, stroke)
	}
	drawOpenCircle := func(dist, r float32) {
		cx, cy := tip[0]-ux*dist, tip[1]-uy*dist
		svgCircle(sb, cx, cy, r, fillBg, stroke, 1.4)
	}

	switch marker {
	case MarkerERExactlyOne:
		drawTee(4.5, 5.2)
		drawTee(9.0, 5.2)
	case MarkerERZeroOrOne:
		drawTee(4.5, 5.2)
		drawOpenCircle(12.0, 3.8)
	case MarkerEROneOrMore:
		drawCrowFoot(10.0, 5.6)
		drawTee(11.5, 5.2)
	case MarkerERZeroOrMore:
		drawCrowFoot(10.0, 5.6)
		drawOpenCircle(14.2, 3.8)
	}
}

func svgGraphNode(sb *strings.Builder, nl MermaidNodeLayout, mp mermaidPalette, dark bool) {
	nx, ny := nl.X, nl.Y
	r := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.H}
	cx, cy := nx+nl.W/2, ny+nl.H/2
	labelFont := mermaidLabelFont(13, 500)

	switch nl.Node.Shape {
	case ShapeStateStart:
		svgCircle(sb, cx, cy, min(nl.W, nl.H)/2-1, mp.nodeText, ui.Color{}, 0)

	case ShapeStateEnd:
		outerR := min(nl.W, nl.H)/2 - 1
		svgCircle(sb, cx, cy, outerR, mp.canvasBg, mp.nodeText, 1.6)
		svgCircle(sb, cx, cy, outerR*0.56, mp.nodeText, ui.Color{}, 0)

	case ShapeRect:
		svgRect(sb, r, 4, mp.nodeBg, mp.nodeStroke, 1.25, "")
		svgCenteredLines(sb, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeRound:
		svgRect(sb, r, 10, mp.accentBg, mp.accentStroke, 1.25, "")
		svgCenteredLines(sb, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeStadium:
		svgRect(sb, r, nl.H/2, mp.accentBg, mp.accentStroke, 1.25, "")
		svgCenteredLines(sb, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeSubroutine:
		svgRect(sb, r, 4, mp.nodeBg, mp.nodeStroke, 1.25, "")
		svgLine(sb, nx+8, ny, nx+8, ny+nl.H, 1.1, mp.nodeStroke, "")
		svgLine(sb, nx+nl.W-8, ny, nx+nl.W-8, ny+nl.H, 1.1, mp.nodeStroke, "")
		svgCenteredLines(sb, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeDiamond:
		fmt.Fprintf(sb, `<polygon points="%.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f" %s %s stroke-linejoin="round"/>`,
			cx, ny, nx+nl.W, cy, cx, ny+nl.H, nx, cy,
			svgFillAttr(mp.decisionBg), svgStrokeAttr(mp.decisionStrk, 1.25))
		svgCenteredLines(sb, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeHexagon:
		dx := min(float32(16), nl.W*0.18)
		fmt.Fprintf(sb, `<polygon points="%.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f" %s %s stroke-linejoin="round"/>`,
			nx+dx, ny, nx+nl.W-dx, ny, nx+nl.W, cy, nx+nl.W-dx, ny+nl.H, nx+dx, ny+nl.H, nx, cy,
			svgFillAttr(mp.accentBg), svgStrokeAttr(mp.accentStroke, 1.25))
		svgCenteredLines(sb, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeCircle:
		svgCircle(sb, cx, cy, min(nl.W, nl.H)/2, mp.accentBg, mp.accentStroke, 1.25)
		svgCenteredLines(sb, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeCylinder:
		svgCylinderNode(sb, nl, mp, labelFont)

	case ShapeState:
		svgRect(sb, r, 10, mp.nodeBg, mp.accentStroke, 1.25, "")
		hdrRect := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}
		svgCenteredLines(sb, nl.Lines, hdrRect, mermaidLabelFont(13, 600), 3, mp.nodeText)
		if len(nl.Node.Details) > 0 {
			divY := ny + nl.HeaderH
			svgLine(sb, nx+1, divY, nx+nl.W-1, divY, 0.8, mp.labelBorder, "")
			bodyRect := ui.Rect{X: nx + 10, Y: divY + 4, W: nl.W - 20, H: nl.FieldsH - 8}
			svgLeftLines(sb, nl.Node.Details, bodyRect, mermaidLabelFont(11.5, 400), 3, mp.mutedText)
		}

	case ShapeClass:
		svgClassBox(sb, nl, mp)

	case ShapeEREntity:
		svgEREntityBox(sb, nl, mp, dark)
	}
}

func svgCylinderNode(sb *strings.Builder, nl MermaidNodeLayout, mp mermaidPalette, labelFont ui.Font) {
	nx, ny := nl.X, nl.Y
	rx := nl.W / 2
	ry := min(float32(10.0), nl.H*0.18)
	topY := ny + ry
	botY := ny + nl.H - ry
	cx := nx + rx
	const k = 0.55228475

	fmt.Fprintf(sb,
		`<path d="M %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f L %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f Z" %s %s/>`,
		nx, topY,
		nx, topY-ry*k, cx-rx*k, ny, cx, ny,
		cx+rx*k, ny, nx+nl.W, topY-ry*k, nx+nl.W, topY,
		nx+nl.W, botY,
		nx+nl.W, botY+ry*k, cx+rx*k, ny+nl.H, cx, ny+nl.H,
		cx-rx*k, ny+nl.H, nx, botY+ry*k, nx, botY,
		svgFillAttr(mp.dbBg), svgStrokeAttr(mp.dbStroke, 1.25),
	)
	fmt.Fprintf(sb,
		`<path d="M %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f" fill="none" %s/>`,
		nx, topY,
		nx, topY+ry*k, cx-rx*k, topY+ry, cx, topY+ry,
		cx+rx*k, topY+ry, nx+nl.W, topY+ry*k, nx+nl.W, topY,
		svgStrokeAttr(mp.dbStroke, 1.1),
	)

	textRect := ui.Rect{X: nx + 8, Y: topY + ry*0.6, W: nl.W - 16, H: botY - topY}
	svgCenteredLines(sb, nl.Lines, textRect, labelFont, 3, mp.nodeText)
}

func svgClassBox(sb *strings.Builder, nl MermaidNodeLayout, mp mermaidPalette) {
	nx, ny := nl.X, nl.Y
	r := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.H}
	svgRect(sb, r, 8, mp.nodeBg, ui.Color{}, 0, "")
	svgFillRadii(sb, ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}, [4]float32{8, 8, 0, 0}, mp.accentBg)
	svgRect(sb, r, 8, ui.Color{}, mp.accentStroke, 1.25, "")

	titleFont := mermaidLabelFont(13, 600)
	stereoFont := mermaidLabelFont(10.5, 400)
	memberFont := mermaidLabelFont(11.5, 400)

	if nl.Node.Stereotype != "" {
		svgCenteredLines(sb, []string{nl.Node.Stereotype}, ui.Rect{X: nx, Y: ny + 4, W: nl.W, H: 16}, stereoFont, 0, mp.mutedText)
		svgCenteredLines(sb, []string{nl.Node.Label}, ui.Rect{X: nx, Y: ny + 18, W: nl.W, H: nl.HeaderH - 18}, titleFont, 0, mp.nodeText)
	} else {
		svgCenteredLines(sb, []string{nl.Node.Label}, ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}, titleFont, 0, mp.nodeText)
	}

	curY := ny + nl.HeaderH
	divCol := design.Alpha(mp.accentStroke, 0.6)
	if nl.FieldsH > 0 {
		svgLine(sb, nx+1, curY, nx+nl.W-1, curY, 0.85, divCol, "")
		if len(nl.Node.Fields) > 0 {
			svgLeftLines(sb, nl.Node.Fields, ui.Rect{X: nx + 10, Y: curY + 5, W: nl.W - 20, H: nl.FieldsH - 8}, memberFont, 4, mp.nodeText)
		}
		curY += nl.FieldsH
	}
	if nl.MethodsH > 0 {
		svgLine(sb, nx+1, curY, nx+nl.W-1, curY, 0.85, divCol, "")
		if len(nl.Node.Methods) > 0 {
			svgLeftLines(sb, nl.Node.Methods, ui.Rect{X: nx + 10, Y: curY + 5, W: nl.W - 20, H: nl.MethodsH - 8}, memberFont, 4, mp.nodeText)
		}
	}
}

func svgEREntityBox(sb *strings.Builder, nl MermaidNodeLayout, mp mermaidPalette, dark bool) {
	nx, ny := nl.X, nl.Y
	r := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.H}
	titleFont := mermaidLabelFont(13, 600)

	if len(nl.Node.ERAttrs) == 0 {
		svgRect(sb, r, 8, mp.accentBg, mp.accentStroke, 1.25, "")
		svgCenteredLines(sb, []string{nl.Node.Label}, r, titleFont, 0, mp.nodeText)
		return
	}

	svgRect(sb, r, 8, mp.nodeBg, ui.Color{}, 0, "")
	svgFillRadii(sb, ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}, [4]float32{8, 8, 0, 0}, mp.accentBg)
	svgRect(sb, r, 8, ui.Color{}, mp.accentStroke, 1.25, "")
	svgCenteredLines(sb, []string{nl.Node.Label}, ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}, titleFont, 0, mp.nodeText)

	divY := ny + nl.HeaderH
	svgLine(sb, nx+1, divY, nx+nl.W-1, divY, 0.9, design.Alpha(mp.accentStroke, 0.65), "")

	typeFont := mermaidMonoFont(10.5, 500)
	nameFont := mermaidLabelFont(12, 500)
	badgeFont := mermaidLabelFont(9.5, 700)
	commFont := mermaidLabelFont(10.5, 400)

	const padX float32 = 12
	const colGap float32 = 10
	rowH := nl.ERRowH
	if rowH <= 0 {
		rowH = 26
	}

	curY := divY + 4
	for i, attr := range nl.Node.ERAttrs {
		if i%2 == 1 {
			svgRect(sb, ui.Rect{X: nx + 2, Y: curY, W: nl.W - 4, H: rowH}, 3, design.Alpha(mp.subgraphBg, 0.55), ui.Color{}, 0, "")
		}
		if i > 0 {
			svgLine(sb, nx+6, curY, nx+nl.W-6, curY, 0.6, design.Alpha(mp.labelBorder, 0.55), "")
		}

		baselineY := curY + rowH*0.68
		colX := nx + padX
		if attr.Type != "" {
			svgLeftText(sb, attr.Type, colX, baselineY, typeFont, mp.mutedText)
		}
		colX += nl.ERTypeW + colGap

		if attr.Name != "" {
			svgLeftText(sb, attr.Name, colX, baselineY, nameFont, mp.nodeText)
		}
		colX += nl.ERNameW

		if nl.ERKeysW > 0 {
			colX += colGap
			bx := colX
			for _, k := range attr.Keys {
				bw := max(float32(22), measureSingleLineWidthCached(k, badgeFont)+10)
				bh := float32(15.5)
				by := curY + (rowH-bh)/2
				bRect := ui.Rect{X: bx, Y: by, W: bw, H: bh}
				bf, bt := erBadgeColors(k, dark)
				svgRect(sb, bRect, 4, bf, ui.Color{}, 0, "")
				svgCenteredLines(sb, []string{k}, bRect, badgeFont, 0, bt)
				bx += bw + 4
			}
			colX += nl.ERKeysW
		}

		if nl.ERCommW > 0 && attr.Comment != "" {
			colX += colGap
			comm := truncateSingleLine(attr.Comment, commFont, nl.ERCommW)
			svgLeftText(sb, comm, colX, baselineY, commFont, mp.mutedText)
		}
		curY += rowH
	}
}

// --- 2. Sequence Diagram SVG ---

func svgSequenceDiagram(sb *strings.Builder, layout *MermaidLayout, mp mermaidPalette) {
	partFont := mermaidLabelFont(13, 600)
	msgFont := mermaidLabelFont(12, 400)
	noteFont := mermaidLabelFont(11.5, 400)
	tagFont := mermaidLabelFont(11, 600)

	// 1. Loop / Alt / Opt blocks
	for _, blk := range layout.SeqBlocks {
		r := ui.Rect{X: blk.X, Y: blk.Y, W: blk.W, H: blk.H}
		svgRect(sb, r, 6, mp.blockBg, mp.blockBorder, 1.0, "")

		tagText := strings.ToUpper(blk.Block.Kind)
		tagW := max(float32(42), measureSingleLineWidthCached(tagText, tagFont)+16)
		tagRect := ui.Rect{X: blk.X, Y: blk.Y, W: tagW, H: 20}
		svgFillRadii(sb, tagRect, [4]float32{6, 0, 6, 0}, mp.blockTagBg)
		svgRect(sb, tagRect, 0, ui.Color{}, mp.blockBorder, 0.8, "")
		svgCenteredLines(sb, []string{tagText}, tagRect, tagFont, 0, mp.mutedText)

		if blk.Block.Label != "" {
			svgLeftText(sb, "["+blk.Block.Label+"]", blk.X+tagW+8, blk.Y+14, noteFont, mp.mutedText)
		}

		for idx, dy := range blk.DivYs {
			svgLine(sb, blk.X, dy, blk.X+blk.W, dy, 1.0, mp.blockBorder, "4 4")
			if idx < len(blk.DivTexts) && blk.DivTexts[idx] != "" {
				svgLeftText(sb, "["+blk.DivTexts[idx]+"]", blk.X+10, dy+15, noteFont, mp.mutedText)
			}
		}
	}

	// 2. Lifelines
	for _, pl := range layout.Participants {
		svgLine(sb, pl.CenterX, pl.LifelineY0, pl.CenterX, pl.LifelineY1, 1.15, mp.nodeStroke, "5 4")
	}

	// 3. Top & bottom participant headers
	for _, pl := range layout.Participants {
		svgSeqParticipant(sb, pl.Participant, pl.CenterX, pl.TopY, pl.BoxW, pl.BoxH, partFont, mp)
		svgSeqParticipant(sb, pl.Participant, pl.CenterX, pl.BottomY, pl.BoxW, pl.BoxH, partFont, mp)
	}

	// 4. Messages & notes
	for _, it := range layout.SeqItems {
		if it.Item.Kind == SeqNote {
			svgRect(sb, it.NoteRect, 6, mp.noteBg, mp.noteBorder, 1.0, "")
			svgCenteredLines(sb, it.NoteLines, it.NoteRect, noteFont, 2, mp.noteText)
			continue
		}

		fromX, toX, msgY := it.FromX, it.ToX, it.Y
		if it.Item.Activate {
			actRect := ui.Rect{X: toX - 4, Y: msgY, W: 8, H: 20}
			svgRect(sb, actRect, 2, mp.accentBg, mp.accentStroke, 1.0, "")
		}

		if it.IsSelf {
			const loopW float32 = 34
			x0, y0 := fromX, msgY
			y1 := y0 + it.SelfLoopH
			dash := ""
			if it.Item.Line == EdgeLineDotted {
				dash = ` stroke-dasharray="5 4"`
			}
			fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linejoin="round" %s%s/>`,
				x0, y0, x0+loopW, y0, x0+loopW, y1, x0, y1, svgStrokeAttr(mp.edgeColor, 1.45), dash)
			svgEdgeMarker(sb, [2]float32{x0, y1}, [2]float32{-1, 0}, it.Item.EndMarker, mp.edgeColor, mp.canvasBg)
			if it.Item.Label != "" {
				svgLeftText(sb, it.Item.Label, x0+loopW+8, (y0+y1)/2+4, msgFont, mp.nodeText)
			}
			continue
		}

		dash := ""
		if it.Item.Line == EdgeLineDotted {
			dash = "5 4"
		}
		svgLine(sb, fromX, msgY, toX, msgY, 1.45, mp.edgeColor, dash)

		dir := [2]float32{1, 0}
		if toX < fromX {
			dir = [2]float32{-1, 0}
		}
		svgEdgeMarker(sb, [2]float32{toX, msgY}, dir, it.Item.EndMarker, mp.edgeColor, mp.canvasBg)

		if it.Item.Label != "" {
			midX := (fromX + toX) / 2
			lw, lh := measureMultilineSizeCached(it.Item.Label, msgFont, 2)
			labelRect := ui.Rect{X: midX - lw/2 - 6, Y: msgY - lh - 6, W: lw + 12, H: lh + 4}
			svgRect(sb, labelRect, 3, design.Alpha(mp.canvasBg, 0.88), ui.Color{}, 0, "")
			svgCenteredText(sb, it.Item.Label, labelRect, msgFont, 2, mp.nodeText)
		}
	}
}

func svgSeqParticipant(sb *strings.Builder, part *SequenceParticipant, cx, topY, w, h float32, font ui.Font, mp mermaidPalette) {
	r := ui.Rect{X: cx - w/2, Y: topY, W: w, H: h}
	if part.IsActor {
		headR := float32(6.0)
		headY := topY + 8
		svgCircle(sb, cx, headY, headR, mp.accentBg, mp.accentStroke, 1.3)
		svgLine(sb, cx, headY+headR, cx, headY+headR+11, 1.3, mp.accentStroke, "")
		svgLine(sb, cx-9, headY+headR+4, cx+9, headY+headR+4, 1.3, mp.accentStroke, "")
		svgPolyline(sb, [][2]float32{
			{cx - 7, headY + headR + 19},
			{cx, headY + headR + 11},
			{cx + 7, headY + headR + 19},
		}, 1.3, mp.accentStroke)
		lblRect := ui.Rect{X: r.X, Y: topY + 34, W: w, H: h - 34}
		svgCenteredText(sb, part.Label, lblRect, font, 2, mp.nodeText)
		return
	}
	svgRect(sb, r, 8, mp.nodeBg, mp.accentStroke, 1.25, "")
	svgCenteredText(sb, part.Label, r, font, 2, mp.nodeText)
}

// --- 6. Mindmap SVG ---

func svgMindmapDiagram(sb *strings.Builder, layout *MermaidLayout, mp mermaidPalette, dark bool) {
	for _, edge := range layout.MindmapEdges {
		st := resolveMindmapStyle(dark, edge.BranchIdx, edge.Depth, mp)
		sw := float32(2.2)
		if edge.Depth == 2 {
			sw = 1.7
		} else if edge.Depth >= 3 {
			sw = 1.4
		}
		fmt.Fprintf(sb,
			`<path d="M %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			edge.P0[0], edge.P0[1], edge.C1[0], edge.C1[1], edge.C2[0], edge.C2[1], edge.P3[0], edge.P3[1],
			svgStrokeAttr(st.edgeStroke, sw),
		)
	}

	for _, nl := range layout.MindmapNodes {
		nx, ny := nl.X, nl.Y
		r := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.H}
		cx, cy := nx+nl.W/2, ny+nl.H/2
		st := resolveMindmapStyle(dark, nl.BranchIdx, nl.Depth, mp)
		font := mindmapNodeFont(nl.Depth)
		strokeW := float32(1.3)
		if nl.Depth == 0 {
			strokeW = 1.65
		}

		switch nl.Node.Shape {
		case ShapeCircle:
			svgCircle(sb, cx, cy, min(nl.W, nl.H)/2, st.fill, st.stroke, strokeW)
		case ShapeRect:
			svgRect(sb, r, 4, st.fill, st.stroke, strokeW, "")
		case ShapeRound:
			svgRect(sb, r, 11, st.fill, st.stroke, strokeW, "")
		case ShapeStadium:
			svgRect(sb, r, nl.H/2, st.fill, st.stroke, strokeW, "")
		case ShapeHexagon:
			dx := min(float32(15), nl.W*0.18)
			fmt.Fprintf(sb, `<polygon points="%.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f" %s %s stroke-linejoin="round"/>`,
				nx+dx, ny, nx+nl.W-dx, ny, nx+nl.W, cy, nx+nl.W-dx, ny+nl.H, nx+dx, ny+nl.H, nx, cy,
				svgFillAttr(st.fill), svgStrokeAttr(st.stroke, strokeW))
		case ShapeCloud:
			start, segs := computeCloudSegments(nx, ny, nl.W, nl.H)
			sb.WriteString(`<path d="`)
			fmt.Fprintf(sb, "M %.2f %.2f", start[0], start[1])
			for _, s := range segs {
				fmt.Fprintf(sb, " C %.2f %.2f, %.2f %.2f, %.2f %.2f",
					s.c1[0], s.c1[1], s.c2[0], s.c2[1], s.p[0], s.p[1])
			}
			fmt.Fprintf(sb, ` Z" %s %s stroke-linejoin="round"/>`, svgFillAttr(st.fill), svgStrokeAttr(st.stroke, strokeW))
		default:
			rad := float32(8)
			if nl.Depth == 0 {
				rad = 12
			}
			svgRect(sb, r, rad, st.fill, st.stroke, strokeW*0.85, "")
		}
		svgCenteredLines(sb, nl.Lines, r, font, 3, st.text)
	}
}

// --- 7. Gantt Chart SVG ---

func svgGanttDiagram(sb *strings.Builder, layout *MermaidLayout, mp mermaidPalette, dark bool) {
	gl := layout.Gantt
	if gl == nil {
		return
	}
	gp := buildGanttPalette(dark, mp)

	titleFont := mermaidLabelFont(14.5, 600)
	secFont := mermaidLabelFont(11.5, 600)
	taskFont := mermaidLabelFont(12, 400)
	axisFont := mermaidLabelFont(10.5, 500)

	fullLeft := gl.LabelColX
	fullW := gl.LabelColW + gl.ChartW
	chartLeft := gl.ChartX
	chartTop := gl.ChartY
	chartRight := chartLeft + gl.ChartW
	chartBot := chartTop + gl.ChartH

	if gl.Title != "" {
		svgCenteredLines(sb, []string{gl.Title}, ui.Rect{X: fullLeft, Y: gl.TitleY - 12, W: fullW, H: 24}, titleFont, 0, mp.nodeText)
	}

	svgRect(sb, ui.Rect{X: chartLeft, Y: chartTop, W: gl.ChartW, H: gl.ChartH}, 6, design.Alpha(mp.nodeBg, 0.55), ui.Color{}, 0, "")

	for _, tb := range gl.Tasks {
		if tb.Striped {
			svgRect(sb, ui.Rect{X: fullLeft, Y: tb.RowY, W: fullW, H: tb.RowH}, 0, design.Alpha(mp.subgraphBg, 0.42), ui.Color{}, 0, "")
		}
	}

	for _, sec := range gl.Sections {
		sr := ui.Rect{X: fullLeft, Y: sec.Y, W: fullW, H: sec.H}
		svgRect(sb, sr, 0, mp.subgraphBg, ui.Color{}, 0, "")
		svgLine(sb, fullLeft, sr.Y, fullLeft+fullW, sr.Y, 0.8, mp.labelBorder, "")
		svgLine(sb, fullLeft, sr.Y+sr.H, fullLeft+fullW, sr.Y+sr.H, 0.8, mp.labelBorder, "")
		lbl := truncateSingleLine(sec.Name, secFont, gl.LabelColW-16)
		svgLeftText(sb, lbl, fullLeft+8, sr.Y+sr.H*0.68, secFont, mp.nodeText)
	}

	svgLine(sb, fullLeft, chartTop, chartRight, chartTop, 1.0, mp.nodeStroke, "")
	for _, tk := range gl.Ticks {
		svgLine(sb, tk.X, chartTop-4, tk.X, chartTop, 1.0, mp.nodeStroke, "")
		svgLine(sb, tk.X, chartTop, tk.X, chartBot, 0.85, design.Alpha(mp.labelBorder, 0.9), "4 4")
		if tk.Label != "" {
			lw := measureSingleLineWidthCached(tk.Label, axisFont)
			lx := clampFloat32(tk.X-lw/2, chartLeft+2, chartRight-lw-2)
			svgLeftText(sb, tk.Label, lx, chartTop-7, axisFont, mp.mutedText)
		}
	}

	svgLine(sb, chartLeft, chartTop, chartLeft, chartBot, 1.0, mp.nodeStroke, "")
	svgRect(sb, ui.Rect{X: fullLeft, Y: chartTop, W: fullW, H: gl.ChartH}, 6, ui.Color{}, mp.nodeStroke, 1.0, "")

	for _, tb := range gl.Tasks {
		lbl := truncateSingleLine(tb.Task.Label, taskFont, gl.LabelColW-18)
		svgLeftText(sb, lbl, fullLeft+10, tb.RowY+tb.RowH*0.66, taskFont, mp.nodeText)

		if tb.Task.Milestone {
			cx, cy, rad := tb.DiamondCX, tb.DiamondCY, tb.DiamondR
			mFill := gp.milestoneFill
			mStrk := gp.milestoneStroke
			if tb.Task.IsCrit {
				mFill = gp.critFill
				mStrk = gp.critStroke
			}
			fmt.Fprintf(sb, `<polygon points="%.2f,%.2f %.2f,%.2f %.2f,%.2f %.2f,%.2f" %s %s stroke-linejoin="round"/>`,
				cx, cy-rad, cx+rad, cy, cx, cy+rad, cx-rad, cy,
				svgFillAttr(mFill), svgStrokeAttr(mStrk, 1.35))
			continue
		}

		barRect := ui.Rect{X: tb.BarX, Y: tb.BarY, W: tb.BarW, H: tb.BarH}
		fill, stroke := gp.barColors(tb.Task)
		svgRect(sb, barRect, 4.5, fill, stroke, 1.25, "")
	}
}

// --- 8. Pie Chart SVG ---

func svgPieDiagram(sb *strings.Builder, layout *MermaidLayout, mp mermaidPalette, dark bool) {
	pl := layout.Pie
	if pl == nil || len(pl.Slices) == 0 {
		return
	}
	palette := pieSlicePalette(dark)
	titleFont := mermaidLabelFont(14.5, 600)
	legLabelFont := mermaidLabelFont(12.5, 500)
	legValFont := mermaidLabelFont(12, 500)

	if pl.Title != "" {
		svgCenteredLines(sb, []string{pl.Title}, ui.Rect{X: 0, Y: pl.TitleY - 12, W: layout.Width, H: 24}, titleFont, 0, mp.nodeText)
	}

	cx, cy, r := pl.CX, pl.CY, pl.Radius

	for i, sl := range pl.Slices {
		col := palette[i%len(palette)]
		if sl.FullCircle {
			svgCircle(sb, cx, cy, r, col, mp.canvasBg, 1.5)
			continue
		}
		x0 := cx + r*float32(math.Cos(sl.StartAngle))
		y0 := cy + r*float32(math.Sin(sl.StartAngle))
		x1 := cx + r*float32(math.Cos(sl.EndAngle))
		y1 := cy + r*float32(math.Sin(sl.EndAngle))
		largeArc := 0
		if sl.EndAngle-sl.StartAngle > math.Pi {
			largeArc = 1
		}
		fmt.Fprintf(sb,
			`<path d="M %.2f %.2f L %.2f %.2f A %.2f %.2f 0 %d 1 %.2f %.2f Z" %s %s stroke-linejoin="round"/>`,
			cx, cy, x0, y0, r, r, largeArc, x1, y1,
			svgFillAttr(col), svgStrokeAttr(mp.canvasBg, 1.5),
		)
	}

	lx := pl.LegendX
	for i, sl := range pl.Slices {
		col := palette[i%len(palette)]
		midY := sl.LegendY + pl.LegendRowH/2
		baselineY := sl.LegendY + pl.LegendRowH*0.68

		svgCircle(sb, lx+5, midY, 5, col, ui.Color{}, 0)
		svgLeftText(sb, sl.LegendText, lx+19, baselineY, legLabelFont, mp.nodeText)
		fmt.Fprintf(sb, `<text x="%.2f" y="%.2f" text-anchor="end" %s %s>%s</text>`,
			lx+pl.LegendW, baselineY, svgFontAttrs(legValFont), svgFillAttr(mp.mutedText), svgEscapeXML(sl.ValueText))
	}
}

// --- Pure-Go MathBox Tree SVG Serializer ---

func svgMathBox(sb *strings.Builder, box *MathBox, x, baselineY float32, ink ui.Color) {
	if box == nil {
		return
	}
	switch box.Kind {
	case BoxGroup:
		for _, ch := range box.Children {
			svgMathBox(sb, ch.Box, x+ch.X, baselineY+ch.Y, ink)
		}
	case BoxGlyphs:
		if box.Text != "" {
			svgLeftText(sb, box.Text, x, baselineY, box.Font, ink)
		}
	case BoxRule:
		thick := max(float32(1.0), box.RuleThickness)
		svgLine(sb, x, baselineY, x+box.Width, baselineY, thick, ink, "")
	case BoxRadical:
		svgMathRadical(sb, box, x, baselineY, ink)
	case BoxDelim:
		svgMathDelim(sb, box, x, baselineY, ink)
	case BoxAccent:
		svgMathAccent(sb, box, x, baselineY, ink)
	}
}

func svgMathRadical(sb *strings.Builder, box *MathBox, x, baselineY float32, ink ui.Color) {
	hw := box.RadHookW
	sw := max(float32(1.0), box.RadStrokeW)
	topY := baselineY + box.RadTopY
	botY := baselineY + box.RadBottomY
	midY := topY + (botY-topY)*0.56

	fmt.Fprintf(sb,
		`<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
		x, midY+sw*1.2,
		x+hw*0.24, midY-sw*0.4,
		x+hw*0.54, botY,
		x+hw, topY,
		x+box.Width, topY,
		svgStrokeAttr(ink, sw),
	)
	fmt.Fprintf(sb,
		`<line x1="%.2f" y1="%.2f" x2="%.2f" y2="%.2f" stroke-linecap="round" %s/>`,
		x+hw*0.24, midY-sw*0.4,
		x+hw*0.54, botY,
		svgStrokeAttr(ink, sw*1.55),
	)
}

func svgMathDelim(sb *strings.Builder, box *MathBox, x, baselineY float32, ink ui.Color) {
	top := baselineY - box.Ascent
	bot := baselineY + box.Descent
	midY := (top + bot) / 2
	w := box.Width
	h := bot - top
	sw := max(float32(1.1), box.DelimStroke)
	strk := svgStrokeAttr(ink, sw)

	switch box.DelimChar {
	case "(":
		xOuter := x + w*0.22
		xTip := x + w*0.86
		fmt.Fprintf(sb, `<path d="M %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f" fill="none" stroke-linecap="round" %s/>`,
			xTip, top, xOuter, top+h*0.20, xOuter, bot-h*0.20, xTip, bot, strk)
	case ")":
		xOuter := x + w*0.78
		xTip := x + w*0.14
		fmt.Fprintf(sb, `<path d="M %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f" fill="none" stroke-linecap="round" %s/>`,
			xTip, top, xOuter, top+h*0.20, xOuter, bot-h*0.20, xTip, bot, strk)
	case "[":
		xL, xR := x+w*0.30, x+w*0.88
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			xR, top, xL, top, xL, bot, xR, bot, strk)
	case "]":
		xL, xR := x+w*0.12, x+w*0.70
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			xL, top, xR, top, xR, bot, xL, bot, strk)
	case "{":
		xTip, xMid, xEnd := x+w*0.15, x+w*0.52, x+w*0.88
		c := min(h*0.14, w*0.7)
		fmt.Fprintf(sb, `<path d="M %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			xEnd, top, xMid, top, xMid, top+c, xMid, midY-c, xMid, midY, xTip, midY, xMid, midY, xMid, midY+c, xMid, bot-c, xMid, bot, xEnd, bot, strk)
	case "}":
		xTip, xMid, xEnd := x+w*0.85, x+w*0.48, x+w*0.12
		c := min(h*0.14, w*0.7)
		fmt.Fprintf(sb, `<path d="M %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			xEnd, top, xMid, top, xMid, top+c, xMid, midY-c, xMid, midY, xTip, midY, xMid, midY, xMid, midY+c, xMid, bot-c, xMid, bot, xEnd, bot, strk)
	case "|":
		cx := x + w/2
		svgLine(sb, cx, top, cx, bot, sw, ink, "")
	case "‖":
		gap := max(float32(2.2), sw*2.0)
		cx := x + w/2
		svgLine(sb, cx-gap/2, top, cx-gap/2, bot, sw, ink, "")
		svgLine(sb, cx+gap/2, top, cx+gap/2, bot, sw, ink, "")
	case "⟨":
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			x+w*0.82, top, x+w*0.20, midY, x+w*0.82, bot, strk)
	case "⟩":
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			x+w*0.18, top, x+w*0.80, midY, x+w*0.18, bot, strk)
	case "⌊":
		xL, xR := x+w*0.30, x+w*0.88
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			xL, top, xL, bot, xR, bot, strk)
	case "⌋":
		xL, xR := x+w*0.12, x+w*0.70
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			xR, top, xR, bot, xL, bot, strk)
	case "⌈":
		xL, xR := x+w*0.30, x+w*0.88
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			xR, top, xL, top, xL, bot, strk)
	case "⌉":
		xL, xR := x+w*0.12, x+w*0.70
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			xL, top, xR, top, xR, bot, strk)
	case "/":
		svgLine(sb, x+w*0.85, top, x+w*0.15, bot, sw, ink, "")
	case "\\":
		svgLine(sb, x+w*0.15, top, x+w*0.85, bot, sw, ink, "")
	default:
		font := mathFontFor(min(h*0.85, 36), MathStyleRoman, false)
		fmt.Fprintf(sb, `<text x="%.2f" y="%.2f" text-anchor="middle" %s %s>%s</text>`,
			x+w/2, baselineY, svgFontAttrs(font), svgFillAttr(ink), svgEscapeXML(box.DelimChar))
	}
}

func svgMathAccent(sb *strings.Builder, box *MathBox, x, baselineY float32, ink ui.Color) {
	w := box.Width
	h := box.Ascent
	sw := max(float32(1.0), box.AccentStroke)
	top := baselineY - h
	bot := baselineY
	midY := (top + bot) / 2
	cx := x + w/2
	strk := svgStrokeAttr(ink, sw)

	switch box.AccentKind {
	case "bar", "overline", "underline":
		svgLine(sb, x, midY, x+w, midY, sw, ink, "")
	case "hat", "widehat":
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			x+w*0.08, bot, cx, top, x+w*0.92, bot, strk)
	case "check":
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			x+w*0.08, top, cx, bot, x+w*0.92, top, strk)
	case "breve":
		fmt.Fprintf(sb, `<path d="M %.2f %.2f Q %.2f %.2f %.2f %.2f" fill="none" stroke-linecap="round" %s/>`,
			x+w*0.10, top, cx, bot+h*0.35, x+w*0.90, top, strk)
	case "tilde", "widetilde":
		fmt.Fprintf(sb, `<path d="M %.2f %.2f C %.2f %.2f, %.2f %.2f, %.2f %.2f" fill="none" stroke-linecap="round" %s/>`,
			x+w*0.04, midY+h*0.25, x+w*0.32, top-h*0.35, x+w*0.68, bot+h*0.35, x+w*0.96, midY-h*0.25, strk)
	case "vec", "overrightarrow":
		svgLine(sb, x+w*0.04, midY, x+w*0.92, midY, sw, ink, "")
		head := max(float32(2.5), min(h*0.55, w*0.28))
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			x+w*0.94-head, midY-head*0.65, x+w*0.96, midY, x+w*0.94-head, midY+head*0.65, strk)
	case "overleftarrow":
		svgLine(sb, x+w*0.08, midY, x+w*0.96, midY, sw, ink, "")
		head := max(float32(2.5), min(h*0.55, w*0.28))
		fmt.Fprintf(sb, `<path d="M %.2f %.2f L %.2f %.2f L %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			x+w*0.06+head, midY-head*0.65, x+w*0.04, midY, x+w*0.06+head, midY+head*0.65, strk)
	case "dot":
		r := max(float32(1.2), sw*0.95)
		svgCircle(sb, cx, midY, r, ink, ui.Color{}, 0)
	case "ddot":
		r := max(float32(1.15), sw*0.9)
		sep := max(float32(2.8), r*2.6)
		svgCircle(sb, cx-sep/2, midY, r, ink, ui.Color{}, 0)
		svgCircle(sb, cx+sep/2, midY, r, ink, ui.Color{}, 0)
	case "acute":
		svgLine(sb, cx-w*0.18, bot, cx+w*0.22, top, sw, ink, "")
	case "grave":
		svgLine(sb, cx-w*0.22, top, cx+w*0.18, bot, sw, ink, "")
	case "overbrace":
		c := min(w*0.12, h*0.65)
		fmt.Fprintf(sb, `<path d="M %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			x, bot, x, midY, x+c, midY, cx-c, midY, cx, midY, cx, top, cx, midY, cx+c, midY, x+w-c, midY, x+w, midY, x+w, bot, strk)
	case "underbrace":
		c := min(w*0.12, h*0.65)
		fmt.Fprintf(sb, `<path d="M %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f" fill="none" stroke-linecap="round" stroke-linejoin="round" %s/>`,
			x, top, x, midY, x+c, midY, cx-c, midY, cx, midY, cx, bot, cx, midY, cx+c, midY, x+w-c, midY, x+w, midY, x+w, top, strk)
	default:
		svgLine(sb, x, midY, x+w, midY, sw, ink, "")
	}
}

var _ = svgHex

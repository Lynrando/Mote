package renderers

import (
	"math"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

// --- 5. ER Diagram Entity Box & Crow's-Foot Vector Markers ---

func erBadgeColors(key string, dark bool) (fill, text ui.Color) {
	theme.WithDark(dark, func() {
		switch key {
		case "PK":
			fill, text = design.ChipColors(2) // ChipYellow (warm gold primary key badge)
		case "FK":
			fill, text = design.ChipColors(0) // ChipBlue (foreign key badge)
		case "UK":
			fill, text = design.ChipColors(6) // ChipPurple (unique key badge)
		default:
			fill, text = design.ChipNeutral()
		}
	})
	return fill, text
}

func paintEREntityBox(p *ui.Painter, nl MermaidNodeLayout, ox, oy float32, mp mermaidPalette) {
	nx, ny := ox+nl.X, oy+nl.Y
	r := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.H}
	titleFont := mermaidLabelFont(13, 600)

	if len(nl.Node.ERAttrs) == 0 {
		p.Fill(r, mp.accentBg, 8)
		p.Stroke(r, mp.accentStroke, 8, 1.25)
		drawCenteredLines(p, []string{nl.Node.Label}, r, titleFont, 0, mp.nodeText)
		return
	}

	p.Fill(r, mp.nodeBg, 8)
	p.FillRadii(ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}, [4]float32{8, 8, 0, 0}, mp.accentBg)
	p.Stroke(r, mp.accentStroke, 8, 1.25)
	drawCenteredLines(p, []string{nl.Node.Label}, ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}, titleFont, 0, mp.nodeText)

	divY := ny + nl.HeaderH
	p.Line(nx+1, divY, nx+nl.W-1, divY, 0.9, design.Alpha(mp.accentStroke, 0.65))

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
	dark := theme.Dark()

	curY := divY + 4
	for i, attr := range nl.Node.ERAttrs {
		if i%2 == 1 {
			stripeRect := ui.Rect{X: nx + 2, Y: curY, W: nl.W - 4, H: rowH}
			p.Fill(stripeRect, design.Alpha(mp.subgraphBg, 0.55), 3)
		}
		if i > 0 {
			p.Line(nx+6, curY, nx+nl.W-6, curY, 0.6, design.Alpha(mp.labelBorder, 0.55))
		}

		baselineY := curY + rowH*0.68
		colX := nx + padX
		if attr.Type != "" {
			drawLeftText(p, attr.Type, colX, baselineY, typeFont, mp.mutedText)
		}
		colX += nl.ERTypeW + colGap

		if attr.Name != "" {
			drawLeftText(p, attr.Name, colX, baselineY, nameFont, mp.nodeText)
		}
		colX += nl.ERNameW

		if nl.ERKeysW > 0 {
			colX += colGap
			bx := colX
			for _, k := range attr.Keys {
				bw := max(22, measureSingleLineWidthCached(k, badgeFont)+10)
				bh := float32(15.5)
				by := curY + (rowH-bh)/2
				bRect := ui.Rect{X: bx, Y: by, W: bw, H: bh}
				bf, bt := erBadgeColors(k, dark)
				p.Fill(bRect, bf, 4)
				drawCenteredLines(p, []string{k}, bRect, badgeFont, 0, bt)
				bx += bw + 4
			}
			colX += nl.ERKeysW
		}

		if nl.ERCommW > 0 && attr.Comment != "" {
			colX += colGap
			comm := truncateSingleLine(attr.Comment, commFont, nl.ERCommW)
			drawLeftText(p, comm, colX, baselineY, commFont, mp.mutedText)
		}

		curY += rowH
	}
}

func paintEREdgeMarker(p *ui.Painter, tip, dir [2]float32, marker MermaidMarker, stroke, fillBg ui.Color) {
	ux, uy := dir[0], dir[1]
	px, py := -uy, ux // perpendicular unit vector

	drawTee := func(dist, halfW float32) {
		cx, cy := tip[0]-ux*dist, tip[1]-uy*dist
		p.Line(cx-px*halfW, cy-py*halfW, cx+px*halfW, cy+py*halfW, 1.45, stroke)
	}
	drawCrowFoot := func(forkDist, halfW float32) {
		fx, fy := tip[0]-ux*forkDist, tip[1]-uy*forkDist
		p.StrokePolyline([][2]float32{
			{tip[0] + px*halfW, tip[1] + py*halfW},
			{fx, fy},
			{tip[0] - px*halfW, tip[1] - py*halfW},
		}, 1.45, stroke)
	}
	drawOpenCircle := func(dist, r float32) {
		cx, cy := tip[0]-ux*dist, tip[1]-uy*dist
		var circ ui.Path
		circ.Circle(cx, cy, r)
		p.FillPath(&circ, fillBg)
		p.StrokePath(&circ, 1.4, stroke)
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

// --- 6. Mindmap Organic Chromatic Tree Painter ---

type mindmapBranchStyle struct {
	fill       ui.Color
	stroke     ui.Color
	edgeStroke ui.Color
	text       ui.Color
}

var mindmapHueNames = [6]string{"blue", "purple", "green", "orange", "red", "yellow"}

func resolveMindmapStyle(dark bool, branchIdx, depth int, mp mermaidPalette) mindmapBranchStyle {
	var st mindmapBranchStyle
	theme.WithDark(dark, func() {
		if depth == 0 || branchIdx < 0 {
			accent := calloutSwatchOr("blue", design.ColorBrandAccent())
			st = mindmapBranchStyle{
				fill:       blockBgOr("medium-blue", mp.accentBg),
				stroke:     design.Alpha(accent, 0.80),
				edgeStroke: design.Alpha(accent, 0.78),
				text:       mp.nodeText,
			}
			return
		}
		hue := mindmapHueNames[branchIdx%len(mindmapHueNames)]
		swatch := calloutSwatchOr(hue, mp.accentStroke)
		if depth == 1 {
			st = mindmapBranchStyle{
				fill:       blockBgOr("medium-"+hue, mp.accentBg),
				stroke:     design.Alpha(swatch, 0.72),
				edgeStroke: design.Alpha(swatch, 0.78),
				text:       mp.nodeText,
			}
		} else {
			st = mindmapBranchStyle{
				fill:       blockBgOr("light-"+hue, mp.nodeBg),
				stroke:     design.Alpha(swatch, 0.50),
				edgeStroke: design.Alpha(swatch, 0.60),
				text:       mp.nodeText,
			}
		}
	})
	return st
}

func paintMindmapDiagram(p *ui.Painter, layout *MermaidLayout, ox, oy float32, mp mermaidPalette, dark bool) {
	// 1. Smooth cubic Bezier branch connectors behind nodes.
	for _, edge := range layout.MindmapEdges {
		st := resolveMindmapStyle(dark, edge.BranchIdx, edge.Depth, mp)
		sw := float32(2.2)
		if edge.Depth == 2 {
			sw = 1.7
		} else if edge.Depth >= 3 {
			sw = 1.4
		}
		var curve ui.Path
		curve.Cap(ui.RoundCap).Join(ui.RoundJoin)
		curve.MoveTo(ox+edge.P0[0], oy+edge.P0[1])
		curve.CubeTo(
			ox+edge.C1[0], oy+edge.C1[1],
			ox+edge.C2[0], oy+edge.C2[1],
			ox+edge.P3[0], oy+edge.P3[1],
		)
		p.StrokePath(&curve, sw, st.edgeStroke)
	}

	// 2. Depth-accented shaped mindmap nodes.
	for _, nl := range layout.MindmapNodes {
		paintMindmapNode(p, nl, ox, oy, mp, dark)
	}
}

func paintMindmapNode(p *ui.Painter, nl MindmapNodeLayout, ox, oy float32, mp mermaidPalette, dark bool) {
	nx, ny := ox+nl.X, oy+nl.Y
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
		rad := min(nl.W, nl.H) / 2
		var circ ui.Path
		circ.Circle(cx, cy, rad)
		p.FillPath(&circ, st.fill)
		p.StrokePath(&circ, strokeW, st.stroke)
	case ShapeRect:
		p.Fill(r, st.fill, 4)
		p.Stroke(r, st.stroke, 4, strokeW)
	case ShapeRound:
		p.Fill(r, st.fill, 11)
		p.Stroke(r, st.stroke, 11, strokeW)
	case ShapeStadium:
		rad := nl.H / 2
		p.Fill(r, st.fill, rad)
		p.Stroke(r, st.stroke, rad, strokeW)
	case ShapeHexagon:
		dx := min(15, nl.W*0.18)
		var hex ui.Path
		hex.MoveTo(nx+dx, ny)
		hex.LineTo(nx+nl.W-dx, ny)
		hex.LineTo(nx+nl.W, cy)
		hex.LineTo(nx+nl.W-dx, ny+nl.H)
		hex.LineTo(nx+dx, ny+nl.H)
		hex.LineTo(nx, cy)
		hex.Close()
		p.FillPath(&hex, st.fill)
		p.StrokePath(&hex, strokeW, st.stroke)
	case ShapeCloud:
		cloud := buildCloudUIPath(nx, ny, nl.W, nl.H)
		p.FillPath(&cloud, st.fill)
		p.StrokePath(&cloud, strokeW, st.stroke)
	default: // ShapePlain
		rad := float32(8)
		if nl.Depth == 0 {
			rad = 12
		}
		p.Fill(r, st.fill, rad)
		p.Stroke(r, st.stroke, rad, strokeW*0.85)
	}

	drawCenteredLines(p, nl.Lines, r, font, 3, st.text)
}

type cloudCubicSeg struct {
	c1, c2, p [2]float32
}

func computeCloudSegments(x, y, w, h float32) (start [2]float32, segs [8]cloudCubicSeg) {
	cx, cy := x+w/2, y+h/2
	rx, ry := w*0.40, h*0.36
	bx, by := w*0.10, h*0.14
	const lobes = 8

	ptOn := func(radX, radY float32, ang float64) [2]float32 {
		return [2]float32{
			cx + radX*float32(math.Cos(ang)),
			cy + radY*float32(math.Sin(ang)),
		}
	}

	start = ptOn(rx, ry, 0)
	for i := 0; i < lobes; i++ {
		t0 := 2 * math.Pi * float64(i) / lobes
		t1 := 2 * math.Pi * float64(i+1) / lobes
		span := t1 - t0
		segs[i] = cloudCubicSeg{
			c1: ptOn(rx+bx, ry+by, t0+0.28*span),
			c2: ptOn(rx+bx, ry+by, t0+0.72*span),
			p:  ptOn(rx, ry, t1),
		}
	}
	return start, segs
}

func buildCloudUIPath(x, y, w, h float32) ui.Path {
	start, segs := computeCloudSegments(x, y, w, h)
	var path ui.Path
	path.Join(ui.RoundJoin)
	path.MoveTo(start[0], start[1])
	for _, s := range segs {
		path.CubeTo(s.c1[0], s.c1[1], s.c2[0], s.c2[1], s.p[0], s.p[1])
	}
	path.Close()
	return path
}

// --- 7. Gantt Chart Painter ---

type ganttPalette struct {
	normalFill      ui.Color
	normalStroke    ui.Color
	activeFill      ui.Color
	activeStroke    ui.Color
	doneFill        ui.Color
	doneStroke      ui.Color
	critFill        ui.Color
	critStroke      ui.Color
	milestoneFill   ui.Color
	milestoneStroke ui.Color
}

func buildGanttPalette(dark bool, mp mermaidPalette) ganttPalette {
	var gp ganttPalette
	theme.WithDark(dark, func() {
		blue := theme.Primary()
		green := design.ColorSuccess()
		red := design.ColorDestructive()
		amber := calloutSwatchOr("orange", design.ColorWarningIcon())

		gp = ganttPalette{
			normalFill:      design.Alpha(blue, 0.34),
			normalStroke:    design.Alpha(blue, 0.85),
			activeFill:      design.Alpha(blue, 0.82),
			activeStroke:    blue,
			doneFill:        design.Alpha(green, 0.24),
			doneStroke:      design.Alpha(green, 0.72),
			critFill:        design.Alpha(red, 0.72),
			critStroke:      red,
			milestoneFill:   amber,
			milestoneStroke: design.Alpha(mp.nodeText, 0.55),
		}
	})
	return gp
}

func (gp ganttPalette) barColors(t GanttTask) (fill, stroke ui.Color) {
	switch {
	case t.IsCrit && t.IsDone:
		return design.Alpha(gp.critStroke, 0.30), gp.critStroke
	case t.IsCrit:
		return gp.critFill, gp.critStroke
	case t.IsActive:
		return gp.activeFill, gp.activeStroke
	case t.IsDone:
		return gp.doneFill, gp.doneStroke
	default:
		return gp.normalFill, gp.normalStroke
	}
}

func paintGanttDiagram(p *ui.Painter, layout *MermaidLayout, ox, oy float32, mp mermaidPalette, dark bool) {
	gl := layout.Gantt
	if gl == nil {
		return
	}
	gp := buildGanttPalette(dark, mp)

	titleFont := mermaidLabelFont(14.5, 600)
	secFont := mermaidLabelFont(11.5, 600)
	taskFont := mermaidLabelFont(12, 400)
	axisFont := mermaidLabelFont(10.5, 500)

	// 1. Optional Gantt Title
	if gl.Title != "" {
		titleBox := ui.Rect{X: ox + gl.LabelColX, Y: oy + gl.TitleY - 12, W: gl.LabelColW + gl.ChartW, H: 24}
		drawCenteredLines(p, []string{gl.Title}, titleBox, titleFont, 0, mp.nodeText)
	}

	chartLeft := ox + gl.ChartX
	chartTop := oy + gl.ChartY
	chartRight := chartLeft + gl.ChartW
	chartBot := chartTop + gl.ChartH
	fullLeft := ox + gl.LabelColX
	fullW := gl.LabelColW + gl.ChartW

	// 2. Subtle timeline plot backdrop
	p.Fill(ui.Rect{X: chartLeft, Y: chartTop, W: gl.ChartW, H: gl.ChartH}, design.Alpha(mp.nodeBg, 0.55), 6)

	// 3. Alternating task row stripes
	for _, tb := range gl.Tasks {
		if tb.Striped {
			r := ui.Rect{X: fullLeft, Y: oy + tb.RowY, W: fullW, H: tb.RowH}
			p.Fill(r, design.Alpha(mp.subgraphBg, 0.42), 0)
		}
	}

	// 4. Section header bands
	for _, sec := range gl.Sections {
		sr := ui.Rect{X: fullLeft, Y: oy + sec.Y, W: fullW, H: sec.H}
		p.Fill(sr, mp.subgraphBg, 0)
		p.Line(fullLeft, sr.Y, fullLeft+fullW, sr.Y, 0.8, mp.labelBorder)
		p.Line(fullLeft, sr.Y+sr.H, fullLeft+fullW, sr.Y+sr.H, 0.8, mp.labelBorder)
		lbl := truncateSingleLine(sec.Name, secFont, gl.LabelColW-16)
		drawLeftText(p, lbl, fullLeft+8, sr.Y+sr.H*0.68, secFont, mp.nodeText)
	}

	// 5. Top date tick axis & vertical gridlines
	p.Line(fullLeft, chartTop, chartRight, chartTop, 1.0, mp.nodeStroke)
	for _, tk := range gl.Ticks {
		tx := ox + tk.X
		p.Line(tx, chartTop-4, tx, chartTop, 1.0, mp.nodeStroke)
		drawDashedVLine(p, tx, chartTop, chartBot, 0.85, 4, 4, design.Alpha(mp.labelBorder, 0.9))
		if tk.Label != "" {
			lw := measureSingleLineWidthCached(tk.Label, axisFont)
			lx := clampFloat32(tx-lw/2, chartLeft+2, chartRight-lw-2)
			drawLeftText(p, tk.Label, lx, chartTop-7, axisFont, mp.mutedText)
		}
	}

	// Left column divider and outer border
	p.Line(chartLeft, chartTop, chartLeft, chartBot, 1.0, mp.nodeStroke)
	p.Stroke(ui.Rect{X: fullLeft, Y: chartTop, W: fullW, H: gl.ChartH}, mp.nodeStroke, 6, 1.0)

	// 6. Task labels, rounded status bars, and milestone diamonds
	for _, tb := range gl.Tasks {
		rowY := oy + tb.RowY
		lbl := truncateSingleLine(tb.Task.Label, taskFont, gl.LabelColW-18)
		drawLeftText(p, lbl, fullLeft+10, rowY+tb.RowH*0.66, taskFont, mp.nodeText)

		if tb.Task.Milestone {
			cx, cy, rad := ox+tb.DiamondCX, oy+tb.DiamondCY, tb.DiamondR
			var dm ui.Path
			dm.MoveTo(cx, cy-rad)
			dm.LineTo(cx+rad, cy)
			dm.LineTo(cx, cy+rad)
			dm.LineTo(cx-rad, cy)
			dm.Close()
			mFill := gp.milestoneFill
			mStrk := gp.milestoneStroke
			if tb.Task.IsCrit {
				mFill = gp.critFill
				mStrk = gp.critStroke
			}
			p.FillPath(&dm, mFill)
			p.StrokePath(&dm, 1.35, mStrk)
			continue
		}

		barRect := ui.Rect{
			X: ox + tb.BarX,
			Y: oy + tb.BarY,
			W: tb.BarW,
			H: tb.BarH,
		}
		fill, stroke := gp.barColors(tb.Task)
		p.Fill(barRect, fill, 4.5)
		p.Stroke(barRect, stroke, 4.5, 1.25)
	}
}

// --- 8. Pie Chart Painter ---

func pieSlicePalette(dark bool) [8]ui.Color {
	if dark {
		return [8]ui.Color{
			theme.Hex(0x5d99f8), // Blue
			theme.Hex(0x34d399), // Emerald
			theme.Hex(0xfbbf24), // Amber
			theme.Hex(0xa78bfa), // Purple
			theme.Hex(0xfb7185), // Rose
			theme.Hex(0x22d3ee), // Cyan
			theme.Hex(0xfb923c), // Orange
			theme.Hex(0x818cf8), // Indigo
		}
	}
	return [8]ui.Color{
		theme.Hex(0x3a85f7), // Blue
		theme.Hex(0x10b981), // Emerald
		theme.Hex(0xf59e0b), // Amber
		theme.Hex(0x8b5cf6), // Purple
		theme.Hex(0xf43f5e), // Rose
		theme.Hex(0x06b6d4), // Cyan
		theme.Hex(0xf97316), // Orange
		theme.Hex(0x6366f1), // Indigo
	}
}

func paintPieDiagram(p *ui.Painter, layout *MermaidLayout, ox, oy float32, mp mermaidPalette, dark bool) {
	pl := layout.Pie
	if pl == nil || len(pl.Slices) == 0 {
		return
	}
	palette := pieSlicePalette(dark)
	titleFont := mermaidLabelFont(14.5, 600)
	legLabelFont := mermaidLabelFont(12.5, 500)
	legValFont := mermaidLabelFont(12, 500)

	if pl.Title != "" {
		drawCenteredLines(p, []string{pl.Title}, ui.Rect{X: ox, Y: oy + pl.TitleY - 12, W: layout.Width, H: 24}, titleFont, 0, mp.nodeText)
	}

	cx, cy, r := ox+pl.CX, oy+pl.CY, pl.Radius

	// 1. Filled vector pie wedges
	slicePaths := make([]ui.Path, len(pl.Slices))
	for i, sl := range pl.Slices {
		col := palette[i%len(palette)]
		var path ui.Path
		path.Cap(ui.RoundCap).Join(ui.RoundJoin)
		if sl.FullCircle {
			path.Circle(cx, cy, r)
		} else {
			sweep := sl.EndAngle - sl.StartAngle
			steps := max(8, int(math.Ceil(math.Abs(sweep)/(math.Pi/48))))
			path.MoveTo(cx, cy)
			for k := 0; k <= steps; k++ {
				ang := sl.StartAngle + sweep*float64(k)/float64(steps)
				px := cx + r*float32(math.Cos(ang))
				py := cy + r*float32(math.Sin(ang))
				path.LineTo(px, py)
			}
			path.Close()
		}
		p.FillPath(&path, col)
		slicePaths[i] = path
	}

	// 2. Crisp 1.5pt separator strokes painted cleanly over adjacent slice edges
	for i := range slicePaths {
		p.StrokePath(&slicePaths[i], 1.5, mp.canvasBg)
	}

	// 3. Right-hand legend (color dot, label, percentage, and [value] when showData is active)
	lx := ox + pl.LegendX
	for i, sl := range pl.Slices {
		col := palette[i%len(palette)]
		rowTop := oy + sl.LegendY
		midY := rowTop + pl.LegendRowH/2
		baselineY := rowTop + pl.LegendRowH*0.68

		var dot ui.Path
		dot.Circle(lx+5, midY, 5)
		p.FillPath(&dot, col)

		drawLeftText(p, sl.LegendText, lx+19, baselineY, legLabelFont, mp.nodeText)

		vw := measureSingleLineWidthCached(sl.ValueText, legValFont)
		drawLeftText(p, sl.ValueText, lx+pl.LegendW-vw, baselineY, legValFont, mp.mutedText)
	}
}

func truncateSingleLine(s string, font ui.Font, maxW float32) string {
	if s == "" || maxW <= 0 {
		return ""
	}
	if measureSingleLineWidthCached(s, font) <= maxW {
		return s
	}
	runes := []rune(s)
	ellW := measureSingleLineWidthCached("…", font)
	avail := maxW - ellW
	if avail <= 0 {
		return "…"
	}
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if measureSingleLineWidthCached(string(runes[:mid]), font) <= avail {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo <= 0 {
		return "…"
	}
	return string(runes[:lo]) + "…"
}

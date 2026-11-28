package renderers

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

// RenderMermaid renders a Mermaid diagram (Flowchart, Sequence, State, or Class)
// purely in Go onto the GPU using offscreen ui.Canvas caching, proportional
// fitting within maxWidth, and a click-to-open Quiet.md design.Dialog lightbox.
func (r *Renderer) RenderMermaid(c *ui.Context, source string, maxWidth float32, dark bool) {
	if c == nil {
		return
	}
	trimmed := strings.TrimSpace(source)
	layout := LayoutMermaid(trimmed)

	theme.WithDark(dark, func() {
		// Invalid / empty syntax -> graceful Quiet diagnostic card (never panics).
		if layout.Diagram.Error != "" {
			card := ui.Column(c).
				Background(theme.CodeBg()).
				Border(0.5, theme.CodeBorder()).
				Radius(10).
				Padding(12, 16).
				Gap(6)
			if maxWidth > 0 {
				card.MaxWidth(maxWidth).Width(maxWidth)
			}
			card.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "triangle-alert", 14, theme.C(theme.O500))
					ui.Text(c, "Mermaid").
						Font(theme.UIFamily()).
						FontSize(12).
						FontWeight(600).
						TextColor(design.ColorForeground())
				})
				ui.Text(c, layout.Diagram.Error).
					Font(theme.UIFamily()).
					FontSize(12.5).
					TextColor(design.ColorMutedForeground())
			})
			return
		}

		// Calculate fitted display size preserving aspect ratio within maxWidth.
		const cardPadX float32 = 16
		naturalW := max(1, layout.Width)
		naturalH := max(1, layout.Height)
		displayW, displayH := naturalW, naturalH
		if maxWidth > 0 {
			availW := max(120, maxWidth-2*cardPadX)
			if naturalW > availW {
				ratio := availW / naturalW
				displayW = naturalW * ratio
				displayH = naturalH * ratio
			}
		}

		card := ui.Column(c).
			Background(theme.BgBody()).
			Border(0.5, theme.CodeBorder()).
			Radius(10).
			Padding(10, cardPadX, 14, cardPadX).
			Gap(6).
			Cursor(ui.CursorPointer)
		if maxWidth > 0 {
			card.MaxWidth(maxWidth).Width(maxWidth)
		}
		cardID := card.ID()

		card.Children(func() {
			// Subtle Quiet header bar with diagram type & zoom hint.
			muted := design.ColorMutedForeground()
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "shapes", 12, muted)
					ui.Text(c, layout.Diagram.Kind.Label()).
						Font(theme.UIFamily()).
						FontSize(11).
						FontWeight(500).
						TextColor(muted)
				})
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "zoom-in", 12, muted)
					ui.Text(c, "Click to zoom").
						Font(theme.UIFamily()).
						FontSize(11).
						TextColor(muted)
				})
			})

			// Centered GPU canvas surface.
			buildSeq := r.nextDrawSeq()
			ui.Row(c).Justify(ui.Center).Children(func() {
				ui.Box(c).
					Size(displayW, displayH).
					Draw(func(p *ui.Painter, rect ui.Rect) {
						r.paintCachedMermaid(p, buildSeq, rect, trimmed, maxWidth, dark, layout)
					})
			})
		})

		if card.Clicked() && r != nil {
			r.lightboxMu.Lock()
			r.lightboxOpen = true
			r.lightboxID = cardID
			r.lightboxSource = trimmed
			r.lightboxDark = dark
			r.lightboxZoom = 0
			r.lightboxMu.Unlock()
		}

		// Render lightbox modal if this card owns the active lightbox.
		if r != nil {
			r.renderMermaidLightboxIfOwner(c, cardID, dark)
		}
	})
}

func (r *Renderer) renderMermaidLightboxIfOwner(c *ui.Context, cardID uint64, fallbackDark bool) {
	r.lightboxMu.Lock()
	isOwner := r.lightboxID == cardID && cardID != 0
	open := r.lightboxOpen
	src := r.lightboxSource
	dark := r.lightboxDark
	zoomIdx := r.lightboxZoom
	r.lightboxMu.Unlock()

	if !isOwner || !open || src == "" {
		return
	}
	_ = fallbackDark
	layout := LayoutMermaid(src)
	title := layout.Diagram.Kind.Label() + " Preview"

	// Modal width & scroll height comfortably fit inside the window.
	winW, winH := c.Size()
	modalW := float32(900)
	if winW > 0 && winW-64 < modalW {
		modalW = max(360, winW-64)
	}
	scrollMaxH := float32(520)
	if winH > 0 && winH-200 < scrollMaxH {
		scrollMaxH = max(200, winH-200)
	}
	contentAvailW := max(260, modalW-2*design.GeoOf().DialogPad)

	closeLightbox := func() {
		r.lightboxMu.Lock()
		if r.lightboxID == cardID {
			r.lightboxOpen = false
		}
		r.lightboxMu.Unlock()
	}
	setZoom := func(next int) {
		r.lightboxMu.Lock()
		if r.lightboxID == cardID {
			r.lightboxZoom = next
		}
		r.lightboxMu.Unlock()
	}

	ui.Overlay(c, func() {
		theme.WithDark(dark, func() {
			design.Scrim(c, fmt.Sprintf("mermaid-lightbox-scrim:%d", cardID), closeLightbox, func(c *ui.Context) {
				design.NewDialog(fmt.Sprintf("mermaid-lightbox:%d", cardID)).
					Title(title).
					Width(modalW).
					Closable(closeLightbox).
					OnEscape(closeLightbox).
					Render(c, func(c *ui.Context) {
						ui.Column(c).Gap(12).Children(func() {
							ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
								ui.Text(c, "Vector preview · Press Esc or click outside to close").
									Font(theme.UIFamily()).
									FontSize(12).
									TextColor(design.ColorMutedForeground())
								design.SegmentedOf(
									c,
									fmt.Sprintf("mermaid-zoom:%d", cardID),
									[]string{"Fit width", "100%", "150%"},
									zoomIdx,
									setZoom,
								)
							})

							zoomScale := float32(1.0)
							switch zoomIdx {
							case 0: // Fit
								if layout.Width > 0 {
									zoomScale = min(1.35, contentAvailW/layout.Width)
									if zoomScale < 0.4 {
										zoomScale = 0.4
									}
								}
							case 1: // 100%
								zoomScale = 1.0
							case 2: // 150%
								zoomScale = 1.5
							}
							viewW := max(1, layout.Width*zoomScale)
							viewH := max(1, layout.Height*zoomScale)

							scrollEl := ui.ScrollBoth(c).
								MaxWidth(contentAvailW).
								MaxHeight(scrollMaxH).
								Background(design.ColorBackground()).
								Border(0.5, design.ColorBorder()).
								Radius(8).
								Padding(12)
							design.ApplyScrollbar(scrollEl, 8)
							scrollEl.Children(func() {
								modalBuildSeq := r.nextDrawSeq()
								ui.Box(c).
									Size(viewW, viewH).
									Draw(func(p *ui.Painter, rect ui.Rect) {
										r.paintCachedMermaid(p, modalBuildSeq, rect, src, viewW, dark, layout)
									})
							})
						})
					})
			})
		})
	})
}

func (r *Renderer) paintCachedMermaid(
	p *ui.Painter,
	buildSeq uint64,
	dst ui.Rect,
	source string,
	maxWidth float32,
	dark bool,
	layout *MermaidLayout,
) {
	mp := buildMermaidPalette(dark)
	if r == nil || r.mermaidCache == nil {
		p.Transform(ui.Scaling(dst.W/max(1, layout.Width), dst.H/max(1, layout.Height)), dst.X, dst.Y, func() {
			p.Transform(ui.Translation(dst.X, dst.Y), 0, 0, func() {
				paintMermaidLayout(p, layout, mp)
			})
		})
		return
	}

	logicalW := max(1, dst.W)
	logicalH := max(1, dst.H)
	fitRatio := logicalW / max(1, layout.Width)
	scale := computeCanvasScale(p, logicalW, logicalH)
	key := mermaidCacheKey{
		source:   source,
		maxWidth: int32(math.Round(float64(maxWidth))),
		dark:     dark,
		scale:    quantizeScale(scale),
	}
	entry, _ := r.mermaidCache.GetOrInsert(key, func() *cachedCanvas {
		return &cachedCanvas{
			logicalW: logicalW,
			logicalH: logicalH,
		}
	})
	entry.ensureDrawn(p, buildSeq, scale, func(cp *ui.Painter) {
		if fitRatio != 1 {
			cp.Transform(ui.Scaling(fitRatio, fitRatio), 0, 0, func() {
				paintMermaidLayout(cp, layout, mp)
			})
		} else {
			paintMermaidLayout(cp, layout, mp)
		}
	})
	if entry.canvas != nil {
		p.Image(entry.canvas.Bitmap(), dst, ui.FillBox)
	}
}

// --- Core Vector Drawing for All 4 Mermaid Diagram Families ---

type mermaidPalette struct {
	canvasBg     ui.Color
	nodeBg       ui.Color
	nodeStroke   ui.Color
	nodeText     ui.Color
	mutedText    ui.Color
	accentBg     ui.Color
	accentStroke ui.Color
	decisionBg   ui.Color
	decisionStrk ui.Color
	dbBg         ui.Color
	dbStroke     ui.Color
	edgeColor    ui.Color
	labelBg      ui.Color
	labelBorder  ui.Color
	subgraphBg   ui.Color
	subgraphStrk ui.Color
	noteBg       ui.Color
	noteBorder   ui.Color
	noteText     ui.Color
	blockBg      ui.Color
	blockBorder  ui.Color
	blockTagBg   ui.Color
}

func blockBgOr(name string, fallback ui.Color) ui.Color {
	if c, ok := theme.BlockBg(name); ok {
		return c
	}
	return fallback
}

func calloutBorderOr(name string, fallback ui.Color) ui.Color {
	if c, ok := theme.CalloutBorder(name); ok {
		return c
	}
	return fallback
}

func calloutSwatchOr(name string, fallback ui.Color) ui.Color {
	if c, ok := theme.CalloutBorderSwatch(name); ok {
		return c
	}
	return fallback
}

func buildMermaidPalette(dark bool) mermaidPalette {
	var mp mermaidPalette
	theme.WithDark(dark, func() {
		strongBorder := theme.CA(theme.N1000, 0.18)
		muted := design.ColorMuted()
		mutedFg := design.ColorMutedForeground()

		mp = mermaidPalette{
			canvasBg:     theme.BgBody(),
			nodeBg:       design.ColorCard(),
			nodeStroke:   strongBorder,
			nodeText:     theme.Text(),
			mutedText:    mutedFg,
			accentBg:     blockBgOr("light-blue", muted),
			accentStroke: design.Alpha(calloutSwatchOr("blue", theme.Primary()), 0.55),
			decisionBg:   blockBgOr("light-orange", muted),
			decisionStrk: design.Alpha(calloutSwatchOr("orange", theme.C(theme.O500)), 0.62),
			dbBg:         blockBgOr("light-green", muted),
			dbStroke:     design.Alpha(calloutSwatchOr("green", theme.C(theme.OldG500)), 0.55),
			edgeColor:    mutedFg,
			labelBg:      theme.BgBody(),
			labelBorder:  design.ColorBorder(),
			subgraphBg:   design.Alpha(muted, 0.65),
			subgraphStrk: strongBorder,
			noteBg:       blockBgOr("yellow", muted),
			noteBorder:   calloutBorderOr("yellow", design.ColorBorder()),
			noteText:     theme.Text(),
			blockBg:      design.Alpha(muted, 0.45),
			blockBorder:  strongBorder,
			blockTagBg:   muted,
		}
	})
	return mp
}

func paintMermaidLayout(p *ui.Painter, layout *MermaidLayout, mp mermaidPalette) {
	if layout == nil || layout.Diagram == nil {
		return
	}
	// Clean Quiet background fill inside offscreen texture.
	p.Fill(ui.Rect{X: 0, Y: 0, W: layout.Width, H: layout.Height}, mp.canvasBg, 6)

	if layout.Diagram.Kind == MermaidSequence {
		paintSequenceDiagram(p, layout, mp)
		return
	}
	paintLayeredGraph(p, layout, mp)
}

func paintLayeredGraph(p *ui.Painter, layout *MermaidLayout, mp mermaidPalette) {
	// 1. Subgraph containers underneath edges and nodes.
	titleFont := mermaidLabelFont(11.5, 600)
	for _, sg := range layout.Subgraphs {
		r := ui.Rect{X: sg.X, Y: sg.Y, W: sg.W, H: sg.H}
		p.Fill(r, mp.subgraphBg, 10)
		p.StrokeDashed(r, mp.subgraphStrk, 10, 1.0)
		drawLeftText(p, sg.Subgraph.Title, sg.X+12, sg.Y+18, titleFont, mp.mutedText)
	}

	// 2. Connector edges (curves + arrowheads + edge labels).
	for _, el := range layout.Edges {
		paintGraphEdge(p, el, mp)
	}

	// 3. Nodes on top for crisp intersections.
	for _, nl := range layout.Nodes {
		paintGraphNode(p, nl, mp)
	}

	// 4. Edge label pills painted last so labels stay crisp and legible above connectors.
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
		p.Fill(pill, mp.labelBg, el.LabelH/2)
		p.Stroke(pill, mp.labelBorder, el.LabelH/2, 0.8)
		lines := strings.Split(el.Edge.Label, "\n")
		drawCenteredLines(p, lines, pill, edgeFont, 2, mp.mutedText)
	}
}

func paintGraphNode(p *ui.Painter, nl MermaidNodeLayout, mp mermaidPalette) {
	r := ui.Rect{X: nl.X, Y: nl.Y, W: nl.W, H: nl.H}
	cx, cy := nl.X+nl.W/2, nl.Y+nl.H/2
	labelFont := mermaidLabelFont(13, 500)

	switch nl.Node.Shape {
	case ShapeStateStart:
		var circle ui.Path
		circle.Circle(cx, cy, min(nl.W, nl.H)/2-1)
		p.FillPath(&circle, mp.nodeText)
	case ShapeStateEnd:
		outerR := min(nl.W, nl.H)/2 - 1
		var outer, inner ui.Path
		outer.Circle(cx, cy, outerR)
		p.FillPath(&outer, mp.canvasBg)
		p.StrokePath(&outer, 1.6, mp.nodeText)
		inner.Circle(cx, cy, outerR*0.56)
		p.FillPath(&inner, mp.nodeText)

	case ShapeRect:
		p.Fill(r, mp.nodeBg, 4)
		p.Stroke(r, mp.nodeStroke, 4, 1.25)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeRound:
		p.Fill(r, mp.accentBg, 10)
		p.Stroke(r, mp.accentStroke, 10, 1.25)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeStadium:
		rad := nl.H / 2
		p.Fill(r, mp.accentBg, rad)
		p.Stroke(r, mp.accentStroke, rad, 1.25)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeSubroutine:
		p.Fill(r, mp.nodeBg, 4)
		p.Stroke(r, mp.nodeStroke, 4, 1.25)
		p.Line(nl.X+8, nl.Y, nl.X+8, nl.Y+nl.H, 1.1, mp.nodeStroke)
		p.Line(nl.X+nl.W-8, nl.Y, nl.X+nl.W-8, nl.Y+nl.H, 1.1, mp.nodeStroke)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeDiamond:
		var path ui.Path
		path.MoveTo(cx, nl.Y)
		path.LineTo(nl.X+nl.W, cy)
		path.LineTo(cx, nl.Y+nl.H)
		path.LineTo(nl.X, cy)
		path.Close()
		p.FillPath(&path, mp.decisionBg)
		p.StrokePath(&path, 1.25, mp.decisionStrk)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeHexagon:
		dx := min(16, nl.W*0.18)
		var path ui.Path
		path.MoveTo(nl.X+dx, nl.Y)
		path.LineTo(nl.X+nl.W-dx, nl.Y)
		path.LineTo(nl.X+nl.W, cy)
		path.LineTo(nl.X+nl.W-dx, nl.Y+nl.H)
		path.LineTo(nl.X+dx, nl.Y+nl.H)
		path.LineTo(nl.X, cy)
		path.Close()
		p.FillPath(&path, mp.accentBg)
		p.StrokePath(&path, 1.25, mp.accentStroke)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeCircle:
		rad := min(nl.W, nl.H) / 2
		var path ui.Path
		path.Circle(cx, cy, rad)
		p.FillPath(&path, mp.accentBg)
		p.StrokePath(&path, 1.25, mp.accentStroke)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeCylinder:
		paintCylinderNode(p, nl, mp, labelFont)

	case ShapeState:
		p.Fill(r, mp.nodeBg, 10)
		p.Stroke(r, mp.accentStroke, 10, 1.25)
		hdrRect := ui.Rect{X: nl.X, Y: nl.Y, W: nl.W, H: nl.HeaderH}
		drawCenteredLines(p, nl.Lines, hdrRect, mermaidLabelFont(13, 600), 3, mp.nodeText)
		if len(nl.Node.Details) > 0 {
			divY := nl.Y + nl.HeaderH
			p.Line(nl.X+1, divY, nl.X+nl.W-1, divY, 0.8, mp.labelBorder)
			bodyRect := ui.Rect{X: nl.X + 10, Y: divY + 4, W: nl.W - 20, H: nl.FieldsH - 8}
			drawLeftLines(p, nl.Node.Details, bodyRect, mermaidLabelFont(11.5, 400), 3, mp.mutedText)
		}

	case ShapeClass:
		paintClassBox(p, nl, mp)
	}
}

func paintCylinderNode(p *ui.Painter, nl MermaidNodeLayout, mp mermaidPalette, labelFont ui.Font) {
	rx := nl.W / 2
	ry := min(10.0, nl.H*0.18)
	topY := nl.Y + ry
	botY := nl.Y + nl.H - ry
	cx := nl.X + rx
	const k = 0.55228475

	// Cylinder body silhouette
	var body ui.Path
	body.MoveTo(nl.X, topY)
	body.CubeTo(nl.X, topY-ry*k, cx-rx*k, nl.Y, cx, nl.Y)
	body.CubeTo(cx+rx*k, nl.Y, nl.X+nl.W, topY-ry*k, nl.X+nl.W, topY)
	body.LineTo(nl.X+nl.W, botY)
	body.CubeTo(nl.X+nl.W, botY+ry*k, cx+rx*k, nl.Y+nl.H, cx, nl.Y+nl.H)
	body.CubeTo(cx-rx*k, nl.Y+nl.H, nl.X, botY+ry*k, nl.X, botY)
	body.Close()
	p.FillPath(&body, mp.dbBg)
	p.StrokePath(&body, 1.25, mp.dbStroke)

	// Front lower rim of the top ellipse cap
	var rim ui.Path
	rim.MoveTo(nl.X, topY)
	rim.CubeTo(nl.X, topY+ry*k, cx-rx*k, topY+ry, cx, topY+ry)
	rim.CubeTo(cx+rx*k, topY+ry, nl.X+nl.W, topY+ry*k, nl.X+nl.W, topY)
	p.StrokePath(&rim, 1.1, mp.dbStroke)

	textRect := ui.Rect{X: nl.X + 8, Y: topY + ry*0.6, W: nl.W - 16, H: botY - topY}
	drawCenteredLines(p, nl.Lines, textRect, labelFont, 3, mp.nodeText)
}

func paintClassBox(p *ui.Painter, nl MermaidNodeLayout, mp mermaidPalette) {
	r := ui.Rect{X: nl.X, Y: nl.Y, W: nl.W, H: nl.H}
	p.Fill(r, mp.nodeBg, 8)
	// Subtle tinted header compartment
	p.FillRadii(ui.Rect{X: nl.X, Y: nl.Y, W: nl.W, H: nl.HeaderH}, [4]float32{8, 8, 0, 0}, mp.accentBg)
	p.Stroke(r, mp.accentStroke, 8, 1.25)

	titleFont := mermaidLabelFont(13, 600)
	stereoFont := mermaidLabelFont(10.5, 400)
	memberFont := mermaidLabelFont(11.5, 400)

	if nl.Node.Stereotype != "" {
		drawCenteredLines(p, []string{nl.Node.Stereotype}, ui.Rect{X: nl.X, Y: nl.Y + 4, W: nl.W, H: 16}, stereoFont, 0, mp.mutedText)
		drawCenteredLines(p, []string{nl.Node.Label}, ui.Rect{X: nl.X, Y: nl.Y + 18, W: nl.W, H: nl.HeaderH - 18}, titleFont, 0, mp.nodeText)
	} else {
		drawCenteredLines(p, []string{nl.Node.Label}, ui.Rect{X: nl.X, Y: nl.Y, W: nl.W, H: nl.HeaderH}, titleFont, 0, mp.nodeText)
	}

	// Divider 1: Header -> Fields (only when fields compartment exists)
	curY := nl.Y + nl.HeaderH
	if nl.FieldsH > 0 {
		p.Line(nl.X+1, curY, nl.X+nl.W-1, curY, 0.85, design.Alpha(mp.accentStroke, 0.6))
		if len(nl.Node.Fields) > 0 {
			drawLeftLines(p, nl.Node.Fields, ui.Rect{X: nl.X + 10, Y: curY + 5, W: nl.W - 20, H: nl.FieldsH - 8}, memberFont, 4, mp.nodeText)
		}
		curY += nl.FieldsH
	}

	// Divider 2: -> Methods (only when methods compartment exists)
	if nl.MethodsH > 0 {
		p.Line(nl.X+1, curY, nl.X+nl.W-1, curY, 0.85, design.Alpha(mp.accentStroke, 0.6))
		if len(nl.Node.Methods) > 0 {
			drawLeftLines(p, nl.Node.Methods, ui.Rect{X: nl.X + 10, Y: curY + 5, W: nl.W - 20, H: nl.MethodsH - 8}, memberFont, 4, mp.nodeText)
		}
	}
}

func paintGraphEdge(p *ui.Painter, el MermaidEdgeLayout, mp mermaidPalette) {
	strokeW := float32(1.45)
	if el.Edge.Line == EdgeLineThick {
		strokeW = 2.6
	}

	var curve ui.Path
	curve.Cap(ui.RoundCap).Join(ui.RoundJoin)
	if el.Edge.Line == EdgeLineDotted {
		curve.Dash(0, 5, 4)
	}
	curve.MoveTo(el.P0[0], el.P0[1])
	curve.CubeTo(el.C1[0], el.C1[1], el.C2[0], el.C2[1], el.P3[0], el.P3[1])
	p.StrokePath(&curve, strokeW, mp.edgeColor)

	// Compute tangents at endpoints for accurate marker orientation.
	if el.Edge.EndMarker != MarkerNone {
		dir := tangentAtEnd(el.P0, el.C1, el.C2, el.P3)
		paintEdgeMarker(p, el.P3, dir, el.Edge.EndMarker, mp.edgeColor, mp.canvasBg)
	}
	if el.Edge.StartMarker != MarkerNone {
		dir := tangentAtStart(el.P0, el.C1, el.C2, el.P3)
		paintEdgeMarker(p, el.P0, dir, el.Edge.StartMarker, mp.edgeColor, mp.canvasBg)
	}

	// Optional multiplicity annotations near endpoints (Class diagram).
	if el.Edge.StartMult != "" || el.Edge.EndMult != "" {
		mf := mermaidLabelFont(10.5, 500)
		if el.Edge.StartMult != "" {
			pt := evalCubic(el.P0, el.C1, el.C2, el.P3, 0.14)
			drawLeftText(p, el.Edge.StartMult, pt[0]+6, pt[1]-4, mf, mp.mutedText)
		}
		if el.Edge.EndMult != "" {
			pt := evalCubic(el.P0, el.C1, el.C2, el.P3, 0.86)
			drawLeftText(p, el.Edge.EndMult, pt[0]+6, pt[1]-4, mf, mp.mutedText)
		}
	}
}

func tangentAtEnd(p0, c1, c2, p3 [2]float32) [2]float32 {
	dx, dy := p3[0]-c2[0], p3[1]-c2[1]
	if dx == 0 && dy == 0 {
		dx, dy = p3[0]-c1[0], p3[1]-c1[1]
	}
	if dx == 0 && dy == 0 {
		dx, dy = p3[0]-p0[0], p3[1]-p0[1]
	}
	return normalize2(dx, dy)
}

func tangentAtStart(p0, c1, c2, p3 [2]float32) [2]float32 {
	dx, dy := p0[0]-c1[0], p0[1]-c1[1]
	if dx == 0 && dy == 0 {
		dx, dy = p0[0]-c2[0], p0[1]-c2[1]
	}
	if dx == 0 && dy == 0 {
		dx, dy = p0[0]-p3[0], p0[1]-p3[1]
	}
	return normalize2(dx, dy)
}

func normalize2(dx, dy float32) [2]float32 {
	d := float32(math.Hypot(float64(dx), float64(dy)))
	if d < 1e-4 {
		return [2]float32{1, 0}
	}
	return [2]float32{dx / d, dy / d}
}

func paintEdgeMarker(p *ui.Painter, tip, dir [2]float32, marker MermaidMarker, stroke, fillBg ui.Color) {
	ux, uy := dir[0], dir[1]
	px, py := -uy, ux // perpendicular unit vector

	switch marker {
	case MarkerArrow:
		const l, w float32 = 9.0, 4.2
		bx, by := tip[0]-ux*l, tip[1]-uy*l
		var tri ui.Path
		tri.MoveTo(tip[0], tip[1])
		tri.LineTo(bx+px*w, by+py*w)
		tri.LineTo(bx-px*w, by-py*w)
		tri.Close()
		p.FillPath(&tri, stroke)

	case MarkerOpenArrow:
		const l, w float32 = 9.0, 4.5
		bx, by := tip[0]-ux*l, tip[1]-uy*l
		p.StrokePolyline([][2]float32{
			{bx + px*w, by + py*w},
			{tip[0], tip[1]},
			{bx - px*w, by - py*w},
		}, 1.5, stroke)

	case MarkerHollowTriangle:
		const l, w float32 = 11.5, 5.5
		bx, by := tip[0]-ux*l, tip[1]-uy*l
		var tri ui.Path
		tri.MoveTo(tip[0], tip[1])
		tri.LineTo(bx+px*w, by+py*w)
		tri.LineTo(bx-px*w, by-py*w)
		tri.Close()
		p.FillPath(&tri, fillBg)
		p.StrokePath(&tri, 1.45, stroke)

	case MarkerFilledDiamond, MarkerHollowDiamond:
		const halfL, halfW float32 = 6.5, 4.5
		mx, my := tip[0]-ux*halfL, tip[1]-uy*halfL
		bx, by := tip[0]-ux*2*halfL, tip[1]-uy*2*halfL
		var dm ui.Path
		dm.MoveTo(tip[0], tip[1])
		dm.LineTo(mx+px*halfW, my+py*halfW)
		dm.LineTo(bx, by)
		dm.LineTo(mx-px*halfW, my-py*halfW)
		dm.Close()
		if marker == MarkerFilledDiamond {
			p.FillPath(&dm, stroke)
		} else {
			p.FillPath(&dm, fillBg)
			p.StrokePath(&dm, 1.4, stroke)
		}

	case MarkerCross:
		const r float32 = 4.5
		cx, cy := tip[0]-ux*r, tip[1]-uy*r
		p.StrokePolyline([][2]float32{{cx - r, cy - r}, {cx + r, cy + r}}, 1.6, stroke)
		p.StrokePolyline([][2]float32{{cx - r, cy + r}, {cx + r, cy - r}}, 1.6, stroke)

	case MarkerCircle:
		const r float32 = 4.0
		cx, cy := tip[0]-ux*r, tip[1]-uy*r
		var circ ui.Path
		circ.Circle(cx, cy, r)
		p.FillPath(&circ, fillBg)
		p.StrokePath(&circ, 1.4, stroke)
	}
}

// --- Sequence Diagram Painter ---

func paintSequenceDiagram(p *ui.Painter, layout *MermaidLayout, mp mermaidPalette) {
	partFont := mermaidLabelFont(13, 600)
	msgFont := mermaidLabelFont(12, 400)
	noteFont := mermaidLabelFont(11.5, 400)
	tagFont := mermaidLabelFont(11, 600)

	// 1. Loop / Alt / Opt blocks behind lifelines & messages.
	for _, blk := range layout.SeqBlocks {
		r := ui.Rect{X: blk.X, Y: blk.Y, W: blk.W, H: blk.H}
		p.Fill(r, mp.blockBg, 6)
		p.Stroke(r, mp.blockBorder, 6, 1.0)

		// Corner pentagon/badge tag for block kind (loop/alt/opt)
		tagText := strings.ToUpper(blk.Block.Kind)
		tagW := max(42, measureSingleLineWidth(tagText, tagFont)+16)
		tagRect := ui.Rect{X: blk.X, Y: blk.Y, W: tagW, H: 20}
		p.FillRadii(tagRect, [4]float32{6, 0, 6, 0}, mp.blockTagBg)
		p.Stroke(tagRect, mp.blockBorder, 0, 0.8)
		drawCenteredLines(p, []string{tagText}, tagRect, tagFont, 0, mp.mutedText)

		if blk.Block.Label != "" {
			drawLeftText(p, "["+blk.Block.Label+"]", blk.X+tagW+8, blk.Y+14, noteFont, mp.mutedText)
		}

		// Dashed dividers for else / and branches
		for idx, dy := range blk.DivYs {
			var div ui.Path
			div.Dash(0, 4, 4)
			div.MoveTo(blk.X, dy)
			div.LineTo(blk.X+blk.W, dy)
			p.StrokePath(&div, 1.0, mp.blockBorder)
			if idx < len(blk.DivTexts) && blk.DivTexts[idx] != "" {
				drawLeftText(p, "["+blk.DivTexts[idx]+"]", blk.X+10, dy+15, noteFont, mp.mutedText)
			}
		}
	}

	// 2. Vertical dashed lifelines
	for _, pl := range layout.Participants {
		var life ui.Path
		life.Dash(0, 5, 4)
		life.MoveTo(pl.CenterX, pl.LifelineY0)
		life.LineTo(pl.CenterX, pl.LifelineY1)
		p.StrokePath(&life, 1.15, mp.nodeStroke)
	}

	// 3. Top & bottom participant headers
	for _, pl := range layout.Participants {
		paintSeqParticipant(p, pl.Participant, pl.CenterX, pl.TopY, pl.BoxW, pl.BoxH, partFont, mp)
		paintSeqParticipant(p, pl.Participant, pl.CenterX, pl.BottomY, pl.BoxW, pl.BoxH, partFont, mp)
	}

	// 4. Messages & notes chronologically
	for _, it := range layout.SeqItems {
		if it.Item.Kind == SeqNote {
			p.Fill(it.NoteRect, mp.noteBg, 6)
			p.Stroke(it.NoteRect, mp.noteBorder, 6, 1.0)
			drawCenteredLines(p, it.NoteLines, it.NoteRect, noteFont, 2, mp.noteText)
			continue
		}

		// Optional small activation highlight bar at target when + shorthand is used
		if it.Item.Activate {
			p.Fill(ui.Rect{X: it.ToX - 4, Y: it.Y, W: 8, H: 20}, mp.accentBg, 2)
			p.Stroke(ui.Rect{X: it.ToX - 4, Y: it.Y, W: 8, H: 20}, mp.accentStroke, 2, 1.0)
		}

		if it.IsSelf {
			const loopW float32 = 34
			x0, y0 := it.FromX, it.Y
			y1 := y0 + it.SelfLoopH
			var lp ui.Path
			if it.Item.Line == EdgeLineDotted {
				lp.Dash(0, 5, 4)
			}
			lp.MoveTo(x0, y0)
			lp.LineTo(x0+loopW, y0)
			lp.LineTo(x0+loopW, y1)
			lp.LineTo(x0, y1)
			p.StrokePath(&lp, 1.45, mp.edgeColor)
			paintEdgeMarker(p, [2]float32{x0, y1}, [2]float32{-1, 0}, it.Item.EndMarker, mp.edgeColor, mp.canvasBg)
			if it.Item.Label != "" {
				drawLeftText(p, it.Item.Label, x0+loopW+8, (y0+y1)/2+4, msgFont, mp.nodeText)
			}
			continue
		}

		var linePath ui.Path
		if it.Item.Line == EdgeLineDotted {
			linePath.Dash(0, 5, 4)
		}
		linePath.MoveTo(it.FromX, it.Y)
		linePath.LineTo(it.ToX, it.Y)
		p.StrokePath(&linePath, 1.45, mp.edgeColor)

		dir := [2]float32{1, 0}
		if it.ToX < it.FromX {
			dir = [2]float32{-1, 0}
		}
		paintEdgeMarker(p, [2]float32{it.ToX, it.Y}, dir, it.Item.EndMarker, mp.edgeColor, mp.canvasBg)

		if it.Item.Label != "" {
			lines := strings.Split(it.Item.Label, "\n")
			midX := (it.FromX + it.ToX) / 2
			_, lw, lh := measureMultilineText(it.Item.Label, msgFont, 2)
			labelRect := ui.Rect{X: midX - lw/2 - 6, Y: it.Y - lh - 6, W: lw + 12, H: lh + 4}
			p.Fill(labelRect, design.Alpha(mp.canvasBg, 0.88), 3)
			drawCenteredLines(p, lines, labelRect, msgFont, 2, mp.nodeText)
		}
	}
}

func paintSeqParticipant(p *ui.Painter, part *SequenceParticipant, cx, topY, w, h float32, font ui.Font, mp mermaidPalette) {
	r := ui.Rect{X: cx - w/2, Y: topY, W: w, H: h}
	if part.IsActor {
		// Clean minimalist vector stick-figure actor above label
		headR := float32(6.0)
		headY := topY + 8
		var head ui.Path
		head.Circle(cx, headY, headR)
		p.FillPath(&head, mp.accentBg)
		p.StrokePath(&head, 1.3, mp.accentStroke)
		p.Line(cx, headY+headR, cx, headY+headR+11, 1.3, mp.accentStroke)
		p.Line(cx-9, headY+headR+4, cx+9, headY+headR+4, 1.3, mp.accentStroke)
		p.StrokePolyline([][2]float32{{cx - 7, headY + headR + 19}, {cx, headY + headR + 11}, {cx + 7, headY + headR + 19}}, 1.3, mp.accentStroke)
		lblRect := ui.Rect{X: r.X, Y: topY + 34, W: w, H: h - 34}
		drawCenteredLines(p, strings.Split(part.Label, "\n"), lblRect, font, 2, mp.nodeText)
		return
	}
	p.Fill(r, mp.nodeBg, 8)
	p.Stroke(r, mp.accentStroke, 8, 1.25)
	drawCenteredLines(p, strings.Split(part.Label, "\n"), r, font, 2, mp.nodeText)
}

// --- Crisp Baseline-Aligned Text Drawing Helpers ---

func drawLeftText(p *ui.Painter, s string, x, baselineY float32, font ui.Font, c ui.Color) {
	if s == "" {
		return
	}
	glyphs := ui.Shape(s, font)
	if len(glyphs) > 0 {
		p.Glyphs(glyphs, x, baselineY, c)
	} else {
		p.Text(x, baselineY-font.Size*0.8, s, font.Size, c)
	}
}

func drawCenteredLines(p *ui.Painter, lines []string, box ui.Rect, font ui.Font, lineGap float32, c ui.Color) {
	if len(lines) == 0 {
		return
	}
	m := font.Metrics()
	asc := m.Ascent
	desc := m.Descent
	if asc <= 0 {
		asc = font.Size * 0.8
		desc = font.Size * 0.22
	}
	lineH := asc + desc
	totalH := float32(len(lines))*lineH + float32(len(lines)-1)*lineGap
	curTop := box.Y + (box.H-totalH)/2

	for _, ln := range lines {
		if ln != "" {
			glyphs := ui.Shape(ln, font)
			var lw float32
			for _, g := range glyphs {
				if end := g.X + g.Advance; end > lw {
					lw = end
				}
			}
			lx := box.X + (box.W-lw)/2
			if len(glyphs) > 0 {
				p.Glyphs(glyphs, lx, curTop+asc, c)
			} else {
				p.Text(lx, curTop, ln, font.Size, c)
			}
		}
		curTop += lineH + lineGap
	}
}

func drawLeftLines(p *ui.Painter, lines []string, box ui.Rect, font ui.Font, lineGap float32, c ui.Color) {
	if len(lines) == 0 {
		return
	}
	m := font.Metrics()
	asc := m.Ascent
	desc := m.Descent
	if asc <= 0 {
		asc = font.Size * 0.8
		desc = font.Size * 0.22
	}
	lineH := asc + desc
	curTop := box.Y

	for _, ln := range lines {
		if ln != "" {
			glyphs := ui.Shape(ln, font)
			if len(glyphs) > 0 {
				p.Glyphs(glyphs, box.X, curTop+asc, c)
			} else {
				p.Text(box.X, curTop, ln, font.Size, c)
			}
		}
		curTop += lineH + lineGap
	}
}

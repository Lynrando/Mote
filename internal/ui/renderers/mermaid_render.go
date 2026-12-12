package renderers

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

// PaintMermaidLayout paints a laid-out Mermaid diagram directly onto p fitted into rect.
func PaintMermaidLayout(p *ui.Painter, rect ui.Rect, dark bool, layout *MermaidLayout) {
	if p == nil || layout == nil || layout.Diagram.Error != "" {
		return
	}
	paintDirectMermaid(p, rect, dark, layout)
}

// RenderMermaid renders a Mermaid diagram (Flowchart, Sequence, State, or Class)
// purely in Go directly onto the live GPU Painter using cached 2D graph layouts,
// proportional fitting within maxWidth, and a click-to-open Mote design.Dialog lightbox.
func (r *Renderer) RenderMermaid(c *ui.Context, source string, maxWidth float32, dark bool) {
	r.RenderMermaidEmbedded(c, source, maxWidth, dark, false)
}

// RenderMermaidEmbedded renders a Mermaid diagram and returns a callback that opens
// its zoom lightbox. When suppressZoomPill is true, the standalone top-right zoom
// button is omitted so a host editor can consolidate Zoom into its single corner pill.
func (r *Renderer) RenderMermaidEmbedded(c *ui.Context, source string, maxWidth float32, dark, suppressZoomPill bool) func() {
	if c == nil {
		return nil
	}
	trimmed := strings.TrimSpace(source)
	var openZoomFn func()

	theme.WithDark(dark, func() {
		// Empty source -> calm muted placeholder (never an orange syntax error card).
		if trimmed == "" {
			empty := ui.Column(c).
				Background(design.ColorSurfaceSubtle()).
				Border(1, design.ColorBorder()).
				BorderStyle(ui.BorderDashed).
				Radius(design.SurfaceRadiusBlock()).
				Padding(20, 16).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Gap(6)
			if maxWidth > 0 {
				empty.MaxWidth(maxWidth).Width(maxWidth)
			}
			empty.Children(func() {
				design.Icon(c, "list-tree", 16, design.ColorMutedForeground())
				ui.Text(c, "Write diagram code to preview (e.g. flowchart LR; A --> B)").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
			})
			return
		}

		layout := r.LayoutMermaidCached(trimmed)

		// Invalid syntax -> calm inline diagnostic aligned with unified block surface tokens.
		if layout.Diagram.Error != "" {
			diag := ui.Column(c).
				Background(design.ColorSurfaceSubtle()).
				Border(1, design.Alpha(design.ColorWarningIcon(), 0.35)).
				Radius(design.SurfaceRadiusBlock()).
				Padding(12, 16).
				Gap(4)
			if maxWidth > 0 {
				diag.MaxWidth(maxWidth).Width(maxWidth)
			}
			diag.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "triangle-alert", 14, design.ColorWarningIcon())
					ui.Text(c, "Mermaid syntax").
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(600).
						TextColor(design.ColorForeground())
				})
				ui.Text(c, layout.Diagram.Error).
					Font(theme.UIFamily()).
					FontSize(design.TextCompact).
					TextColor(design.ColorMutedForeground())
			})
			return
		}

		// Calculate fitted display size preserving aspect ratio within maxWidth.
		const canvasPadX float32 = 16
		naturalW := max(1, layout.Width)
		naturalH := max(1, layout.Height)
		displayW, displayH := naturalW, naturalH
		if maxWidth > 0 {
			availW := max(120, maxWidth-2*canvasPadX)
			if naturalW > availW {
				ratio := availW / naturalW
				displayW = naturalW * ratio
				displayH = naturalH * ratio
			}
		}

		// Direct borderless diagram canvas (no redundant inner card border or "Flowchart" / "Click to zoom" chrome).
		card := ui.Column(c).
			Padding(12, canvasPadX, 14, canvasPadX).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Cursor(ui.CursorPointer).
			Label("Zoom diagram")
		if maxWidth > 0 {
			card.MaxWidth(maxWidth).Width(maxWidth)
		}
		cardID := card.ID()
		hovered := card.Hovered()

		openLightbox := func() {
			if r == nil {
				return
			}
			r.lightboxMu.Lock()
			r.lightboxOpen = true
			r.lightboxID = cardID
			r.lightboxSource = trimmed
			r.lightboxDark = dark
			r.lightboxZoom = 0
			r.lightboxMu.Unlock()
		}
		openZoomFn = openLightbox

		card.Children(func() {
			// Centered cached GPU vector surface (scene-diffed retained layer; outside hover button so hover never invalidates).
			ui.Row(c).Justify(ui.Center).Children(func() {
				ui.Box(c).
					Size(displayW, displayH).
					Cache().
					Draw(func(p *ui.Painter, rect ui.Rect) {
						paintDirectMermaid(p, rect, dark, layout)
					})
			})

			if !suppressZoomPill {
				// Unified floating corner pill zoom affordance (0pt layout impact, hover-revealed with AnimateTo).
				visible := hovered
				targetOpacity := float32(0)
				if visible {
					targetOpacity = 1
				}
				zoomPill := ui.Row(c).Key("mermaid-zoom-pill").
					Absolute().
					Top(8).
					Right(8).
					Padding(3).
					AlignItems(ui.Center).
					Justify(ui.Center).
					IgnoreInput(!visible).
					AccessHidden(!visible)
				zoomOpacity := targetOpacity
				if !c.Preferences().ReduceMotion && !c.Instant() {
					zoomOpacity = zoomPill.AnimateTo("pill-op", targetOpacity, design.AnimMicro)
				}
				zoomPill.Opacity(zoomOpacity)
				if zoomOpacity > 0.01 || visible {
					pillR := design.SurfaceRadiusPopover()
					btnR := design.InnerRadius(pillR, 3)
					design.ApplyLiquidGlass(c, zoomPill, design.GlassPopover, pillR)
					zoomPill.Children(func() {
						design.InRaised(func() {
							design.GhostButton("mermaid-zoom-btn").
								Size(design.ButtonXs).
								Radius(btnR).
								Icon("zoom-in").
								Tooltip("Zoom diagram").
								KeepFocus().
								OnClick(func() {
									if !hovered {
										return
									}
									openLightbox()
								}).
								Render(c).
								Label("Expand diagram")
						})
					})
				}
			}
		})

		if !suppressZoomPill && card.Clicked() {
			openLightbox()
		}

		// Render lightbox modal if this card owns the active lightbox.
		if r != nil {
			r.renderMermaidLightboxIfOwner(c, cardID, dark)
		}
	})
	return openZoomFn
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
	layout := r.LayoutMermaidCached(src)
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
	const bodyPad float32 = 16
	contentAvailW := max(260, modalW-2*bodyPad)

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
				c.OnWindowShortcut(0, ui.KeyEscape, closeLightbox)
				sheetR := design.SurfaceRadiusSheet
				blockR := design.InnerRadius(sheetR, bodyPad)
				dlg := ui.Column(c).
					Key(fmt.Sprintf("mermaid-lightbox:%d", cardID)).
					Role(ui.RoleDialog).
					Width(modalW).
					Clip().
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FixedLineHeight(design.TextSMLine).
					TextColor(design.ColorForeground()).
					OnClick(func() {})
				design.ApplyLiquidGlass(c, dlg, design.GlassSheet, sheetR)

				dlg.Children(func() {
					design.InRaised(func() {
						// Unified lightbox header with 1pt ColorSurfaceRim divider, compact zoom segmented control, and Close (Esc).
						ui.Row(c).
							FillWidth().
							Height(46).
							Padding(0, 14, 0, 16).
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Gap(12).
							BorderWidth(0, 0, 1, 0).
							BorderColor(design.ColorSurfaceRim()).
							Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).MinWidth(0).Children(func() {
									design.Icon(c, "list-tree", 15, design.ColorMutedForeground())
									ui.Text(c, title).
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(design.TextSM).
										FontWeight(600).
										TextColor(design.ColorForeground())
								})
								ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
									design.SegmentedCompactOf(
										c,
										fmt.Sprintf("mermaid-zoom:%d", cardID),
										[]string{"Fit width", "100%", "150%"},
										zoomIdx,
										setZoom,
									)
									design.GhostButton(fmt.Sprintf("mermaid-lightbox:%d:close", cardID)).
										Size(design.ButtonXs).
										Icon("x").
										Tooltip("Close (Esc)").
										OnClick(closeLightbox).
										Render(c).
										Label("Close")
								})
							})

						ui.Column(c).FillWidth().Padding(bodyPad).Children(func() {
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
								Background(design.ColorSurfaceCanvas()).
								Border(1, design.ColorSurfaceRim()).
								Radius(blockR).
								Padding(16)
							design.ApplyScrollbar(scrollEl, blockR)
							scrollEl.Children(func() {
								ui.Box(c).
									Size(viewW, viewH).
									Cache().
									Draw(func(p *ui.Painter, rect ui.Rect) {
										paintDirectMermaid(p, rect, dark, layout)
									})
							})
						})
					})
				})
			})
		})
	})
}

func paintDirectMermaid(
	p *ui.Painter,
	dst ui.Rect,
	dark bool,
	layout *MermaidLayout,
) {
	if p == nil || layout == nil || layout.Diagram == nil {
		return
	}
	mp := buildMermaidPalette(dark)
	fitRatio := max(1, dst.W) / max(1, layout.Width)
	if math.Abs(float64(fitRatio-1)) > 1e-3 {
		p.Transform(ui.Scaling(fitRatio, fitRatio), dst.X, dst.Y, func() {
			theme.WithDark(dark, func() {
				paintMermaidLayout(p, layout, dst.X, dst.Y, mp)
			})
		})
	} else {
		theme.WithDark(dark, func() {
			paintMermaidLayout(p, layout, dst.X, dst.Y, mp)
		})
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
		surfaceBg := design.ColorSurfaceCanvas()
		nodeBg := design.ColorSurfaceCard()
		subtle := design.ColorSurfaceSubtle()
		rim := design.ColorSurfaceRim()
		nodeStroke := rim
		if !dark {
			nodeStroke = theme.CA(theme.N1000, 0.16)
		}
		mutedFg := design.ColorMutedForeground()

		mp = mermaidPalette{
			canvasBg:     surfaceBg,
			nodeBg:       nodeBg,
			nodeStroke:   nodeStroke,
			nodeText:     theme.Text(),
			mutedText:    mutedFg,
			accentBg:     blockBgOr("light-blue", subtle),
			accentStroke: design.Alpha(calloutSwatchOr("blue", design.ColorBrandAccent()), 0.55),
			decisionBg:   blockBgOr("light-orange", subtle),
			decisionStrk: design.Alpha(calloutSwatchOr("orange", design.ColorWarningIcon()), 0.62),
			dbBg:         blockBgOr("light-green", subtle),
			dbStroke:     design.Alpha(calloutSwatchOr("green", design.ColorSuccess()), 0.55),
			edgeColor:    mutedFg,
			labelBg:      nodeBg,
			labelBorder:  rim,
			subgraphBg:   subtle,
			subgraphStrk: nodeStroke,
			noteBg:       blockBgOr("yellow", subtle),
			noteBorder:   calloutBorderOr("yellow", rim),
			noteText:     theme.Text(),
			blockBg:      design.Alpha(subtle, 0.8),
			blockBorder:  nodeStroke,
			blockTagBg:   nodeBg,
		}
	})
	return mp
}

func paintMermaidLayout(p *ui.Painter, layout *MermaidLayout, ox, oy float32, mp mermaidPalette) {
	if layout == nil || layout.Diagram == nil {
		return
	}
	// Paint directly over the transparent host canvas (never an opaque BgBody cutout).
	switch layout.Diagram.Kind {
	case MermaidSequence:
		paintSequenceDiagram(p, layout, ox, oy, mp)
	case MermaidMindmap:
		paintMindmapDiagram(p, layout, ox, oy, mp, theme.Dark())
	case MermaidGantt:
		paintGanttDiagram(p, layout, ox, oy, mp, theme.Dark())
	case MermaidPie:
		paintPieDiagram(p, layout, ox, oy, mp, theme.Dark())
	default:
		paintLayeredGraph(p, layout, ox, oy, mp)
	}
}

func paintLayeredGraph(p *ui.Painter, layout *MermaidLayout, ox, oy float32, mp mermaidPalette) {
	if layout.Diagram != nil && layout.Diagram.Title != "" {
		hdrFont := mermaidLabelFont(14.5, 600)
		drawCenteredLines(p, []string{layout.Diagram.Title}, ui.Rect{X: ox, Y: oy + 6, W: layout.Width, H: 24}, hdrFont, 0, mp.nodeText)
	}

	// 1. Subgraph containers underneath edges and nodes.
	titleFont := mermaidLabelFont(11.5, 600)
	for _, sg := range layout.Subgraphs {
		r := ui.Rect{X: ox + sg.X, Y: oy + sg.Y, W: sg.W, H: sg.H}
		p.Fill(r, mp.subgraphBg, 10)
		p.StrokeDashed(r, mp.subgraphStrk, 10, 1.0)
		drawLeftText(p, sg.Subgraph.Title, r.X+12, r.Y+18, titleFont, mp.mutedText)
	}

	// 2. Connector edges (curves + arrowheads + edge labels).
	for _, el := range layout.Edges {
		paintGraphEdge(p, el, ox, oy, mp)
	}

	// 3. Nodes on top for crisp intersections.
	for _, nl := range layout.Nodes {
		paintGraphNode(p, nl, ox, oy, mp)
	}

	// 4. Edge label pills painted last so labels stay crisp and legible above connectors.
	edgeFont := mermaidLabelFont(11.5, 500)
	for _, el := range layout.Edges {
		if el.Edge.Label == "" {
			continue
		}
		pill := ui.Rect{
			X: ox + el.LabelPos[0] - el.LabelW/2,
			Y: oy + el.LabelPos[1] - el.LabelH/2,
			W: el.LabelW,
			H: el.LabelH,
		}
		p.Fill(pill, mp.labelBg, el.LabelH/2)
		p.Stroke(pill, mp.labelBorder, el.LabelH/2, 0.8)
		drawCenteredText(p, el.Edge.Label, pill, edgeFont, 2, mp.mutedText)
	}
}

func paintGraphNode(p *ui.Painter, nl MermaidNodeLayout, ox, oy float32, mp mermaidPalette) {
	nx, ny := ox+nl.X, oy+nl.Y
	r := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.H}
	cx, cy := nx+nl.W/2, ny+nl.H/2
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
		p.Line(nx+8, ny, nx+8, ny+nl.H, 1.1, mp.nodeStroke)
		p.Line(nx+nl.W-8, ny, nx+nl.W-8, ny+nl.H, 1.1, mp.nodeStroke)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeDiamond:
		var path ui.Path
		path.MoveTo(cx, ny)
		path.LineTo(nx+nl.W, cy)
		path.LineTo(cx, ny+nl.H)
		path.LineTo(nx, cy)
		path.Close()
		p.FillPath(&path, mp.decisionBg)
		p.StrokePath(&path, 1.25, mp.decisionStrk)
		drawCenteredLines(p, nl.Lines, r, labelFont, 3, mp.nodeText)

	case ShapeHexagon:
		dx := min(16, nl.W*0.18)
		var path ui.Path
		path.MoveTo(nx+dx, ny)
		path.LineTo(nx+nl.W-dx, ny)
		path.LineTo(nx+nl.W, cy)
		path.LineTo(nx+nl.W-dx, ny+nl.H)
		path.LineTo(nx+dx, ny+nl.H)
		path.LineTo(nx, cy)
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
		paintCylinderNode(p, nl, ox, oy, mp, labelFont)

	case ShapeState:
		p.Fill(r, mp.nodeBg, 10)
		p.Stroke(r, mp.accentStroke, 10, 1.25)
		hdrRect := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}
		drawCenteredLines(p, nl.Lines, hdrRect, mermaidLabelFont(13, 600), 3, mp.nodeText)
		if len(nl.Node.Details) > 0 {
			divY := ny + nl.HeaderH
			p.Line(nx+1, divY, nx+nl.W-1, divY, 0.8, mp.labelBorder)
			bodyRect := ui.Rect{X: nx + 10, Y: divY + 4, W: nl.W - 20, H: nl.FieldsH - 8}
			drawLeftLines(p, nl.Node.Details, bodyRect, mermaidLabelFont(11.5, 400), 3, mp.mutedText)
		}

	case ShapeClass:
		paintClassBox(p, nl, ox, oy, mp)

	case ShapeEREntity:
		paintEREntityBox(p, nl, ox, oy, mp)
	}
}

func paintCylinderNode(p *ui.Painter, nl MermaidNodeLayout, ox, oy float32, mp mermaidPalette, labelFont ui.Font) {
	nx, ny := ox+nl.X, oy+nl.Y
	rx := nl.W / 2
	ry := min(10.0, nl.H*0.18)
	topY := ny + ry
	botY := ny + nl.H - ry
	cx := nx + rx
	const k = 0.55228475

	// Cylinder body silhouette
	var body ui.Path
	body.MoveTo(nx, topY)
	body.CubeTo(nx, topY-ry*k, cx-rx*k, ny, cx, ny)
	body.CubeTo(cx+rx*k, ny, nx+nl.W, topY-ry*k, nx+nl.W, topY)
	body.LineTo(nx+nl.W, botY)
	body.CubeTo(nx+nl.W, botY+ry*k, cx+rx*k, ny+nl.H, cx, ny+nl.H)
	body.CubeTo(cx-rx*k, ny+nl.H, nx, botY+ry*k, nx, botY)
	body.Close()
	p.FillPath(&body, mp.dbBg)
	p.StrokePath(&body, 1.25, mp.dbStroke)

	// Front lower rim of the top ellipse cap
	var rim ui.Path
	rim.MoveTo(nx, topY)
	rim.CubeTo(nx, topY+ry*k, cx-rx*k, topY+ry, cx, topY+ry)
	rim.CubeTo(cx+rx*k, topY+ry, nx+nl.W, topY+ry*k, nx+nl.W, topY)
	p.StrokePath(&rim, 1.1, mp.dbStroke)

	textRect := ui.Rect{X: nx + 8, Y: topY + ry*0.6, W: nl.W - 16, H: botY - topY}
	drawCenteredLines(p, nl.Lines, textRect, labelFont, 3, mp.nodeText)
}

func paintClassBox(p *ui.Painter, nl MermaidNodeLayout, ox, oy float32, mp mermaidPalette) {
	nx, ny := ox+nl.X, oy+nl.Y
	r := ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.H}
	p.Fill(r, mp.nodeBg, 8)
	// Subtle tinted header compartment
	p.FillRadii(ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}, [4]float32{8, 8, 0, 0}, mp.accentBg)
	p.Stroke(r, mp.accentStroke, 8, 1.25)

	titleFont := mermaidLabelFont(13, 600)
	stereoFont := mermaidLabelFont(10.5, 400)
	memberFont := mermaidLabelFont(11.5, 400)

	if nl.Node.Stereotype != "" {
		drawCenteredLines(p, []string{nl.Node.Stereotype}, ui.Rect{X: nx, Y: ny + 4, W: nl.W, H: 16}, stereoFont, 0, mp.mutedText)
		drawCenteredLines(p, []string{nl.Node.Label}, ui.Rect{X: nx, Y: ny + 18, W: nl.W, H: nl.HeaderH - 18}, titleFont, 0, mp.nodeText)
	} else {
		drawCenteredLines(p, []string{nl.Node.Label}, ui.Rect{X: nx, Y: ny, W: nl.W, H: nl.HeaderH}, titleFont, 0, mp.nodeText)
	}

	// Divider 1: Header -> Fields (only when fields compartment exists)
	curY := ny + nl.HeaderH
	if nl.FieldsH > 0 {
		p.Line(nx+1, curY, nx+nl.W-1, curY, 0.85, design.Alpha(mp.accentStroke, 0.6))
		if len(nl.Node.Fields) > 0 {
			drawLeftLines(p, nl.Node.Fields, ui.Rect{X: nx + 10, Y: curY + 5, W: nl.W - 20, H: nl.FieldsH - 8}, memberFont, 4, mp.nodeText)
		}
		curY += nl.FieldsH
	}

	// Divider 2: -> Methods (only when methods compartment exists)
	if nl.MethodsH > 0 {
		p.Line(nx+1, curY, nx+nl.W-1, curY, 0.85, design.Alpha(mp.accentStroke, 0.6))
		if len(nl.Node.Methods) > 0 {
			drawLeftLines(p, nl.Node.Methods, ui.Rect{X: nx + 10, Y: curY + 5, W: nl.W - 20, H: nl.MethodsH - 8}, memberFont, 4, mp.nodeText)
		}
	}
}

func paintGraphEdge(p *ui.Painter, el MermaidEdgeLayout, ox, oy float32, mp mermaidPalette) {
	strokeW := float32(1.45)
	if el.Edge.Line == EdgeLineThick {
		strokeW = 2.6
	}
	p0 := [2]float32{ox + el.P0[0], oy + el.P0[1]}
	c1 := [2]float32{ox + el.C1[0], oy + el.C1[1]}
	c2 := [2]float32{ox + el.C2[0], oy + el.C2[1]}
	p3 := [2]float32{ox + el.P3[0], oy + el.P3[1]}

	var curve ui.Path
	curve.Cap(ui.RoundCap).Join(ui.RoundJoin)
	if el.Edge.Line == EdgeLineDotted {
		curve.Dash(0, 5, 4)
	}
	curve.MoveTo(p0[0], p0[1])
	curve.CubeTo(c1[0], c1[1], c2[0], c2[1], p3[0], p3[1])
	p.StrokePath(&curve, strokeW, mp.edgeColor)

	// Compute tangents at endpoints for accurate marker orientation.
	if el.Edge.EndMarker != MarkerNone {
		dir := tangentAtEnd(p0, c1, c2, p3)
		paintEdgeMarker(p, p3, dir, el.Edge.EndMarker, mp.edgeColor, mp.canvasBg)
	}
	if el.Edge.StartMarker != MarkerNone {
		dir := tangentAtStart(p0, c1, c2, p3)
		paintEdgeMarker(p, p0, dir, el.Edge.StartMarker, mp.edgeColor, mp.canvasBg)
	}

	// Optional multiplicity annotations near endpoints (Class diagram).
	if el.Edge.StartMult != "" || el.Edge.EndMult != "" {
		mf := mermaidLabelFont(10.5, 500)
		if el.Edge.StartMult != "" {
			pt := evalCubic(p0, c1, c2, p3, 0.14)
			drawLeftText(p, el.Edge.StartMult, pt[0]+6, pt[1]-4, mf, mp.mutedText)
		}
		if el.Edge.EndMult != "" {
			pt := evalCubic(p0, c1, c2, p3, 0.86)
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

	case MarkerERExactlyOne, MarkerERZeroOrOne, MarkerEROneOrMore, MarkerERZeroOrMore:
		paintEREdgeMarker(p, tip, dir, marker, stroke, fillBg)
	}
}

// --- Sequence Diagram Painter ---

func paintSequenceDiagram(p *ui.Painter, layout *MermaidLayout, ox, oy float32, mp mermaidPalette) {
	partFont := mermaidLabelFont(13, 600)
	msgFont := mermaidLabelFont(12, 400)
	noteFont := mermaidLabelFont(11.5, 400)
	tagFont := mermaidLabelFont(11, 600)

	// 1. Loop / Alt / Opt blocks behind lifelines & messages.
	for _, blk := range layout.SeqBlocks {
		bx, by := ox+blk.X, oy+blk.Y
		r := ui.Rect{X: bx, Y: by, W: blk.W, H: blk.H}
		p.Fill(r, mp.blockBg, 6)
		p.Stroke(r, mp.blockBorder, 6, 1.0)

		// Corner pentagon/badge tag for block kind (loop/alt/opt)
		tagText := strings.ToUpper(blk.Block.Kind)
		tagW := max(42, measureSingleLineWidthCached(tagText, tagFont)+16)
		tagRect := ui.Rect{X: bx, Y: by, W: tagW, H: 20}
		p.FillRadii(tagRect, [4]float32{6, 0, 6, 0}, mp.blockTagBg)
		p.Stroke(tagRect, mp.blockBorder, 0, 0.8)
		tagSingle := [1]string{tagText}
		drawCenteredLines(p, tagSingle[:], tagRect, tagFont, 0, mp.mutedText)

		if blk.Block.Label != "" {
			drawLeftText(p, "["+blk.Block.Label+"]", bx+tagW+8, by+14, noteFont, mp.mutedText)
		}

		// Dashed dividers for else / and branches
		for idx, dy := range blk.DivYs {
			divY := oy + dy
			drawDashedHLine(p, bx, bx+blk.W, divY, 1.0, 4, 4, mp.blockBorder)
			if idx < len(blk.DivTexts) && blk.DivTexts[idx] != "" {
				drawLeftText(p, "["+blk.DivTexts[idx]+"]", bx+10, divY+15, noteFont, mp.mutedText)
			}
		}
	}

	// 2. Vertical dashed lifelines
	for _, pl := range layout.Participants {
		cx := ox + pl.CenterX
		drawDashedVLine(p, cx, oy+pl.LifelineY0, oy+pl.LifelineY1, 1.15, 5, 4, mp.nodeStroke)
	}

	// 3. Top & bottom participant headers
	for _, pl := range layout.Participants {
		cx := ox + pl.CenterX
		paintSeqParticipant(p, pl.Participant, cx, oy+pl.TopY, pl.BoxW, pl.BoxH, partFont, mp)
		paintSeqParticipant(p, pl.Participant, cx, oy+pl.BottomY, pl.BoxW, pl.BoxH, partFont, mp)
	}

	// 4. Messages & notes chronologically
	for _, it := range layout.SeqItems {
		if it.Item.Kind == SeqNote {
			nr := ui.Rect{X: ox + it.NoteRect.X, Y: oy + it.NoteRect.Y, W: it.NoteRect.W, H: it.NoteRect.H}
			p.Fill(nr, mp.noteBg, 6)
			p.Stroke(nr, mp.noteBorder, 6, 1.0)
			drawCenteredLines(p, it.NoteLines, nr, noteFont, 2, mp.noteText)
			continue
		}

		fromX, toX, msgY := ox+it.FromX, ox+it.ToX, oy+it.Y

		// Optional small activation highlight bar at target when + shorthand is used
		if it.Item.Activate {
			p.Fill(ui.Rect{X: toX - 4, Y: msgY, W: 8, H: 20}, mp.accentBg, 2)
			p.Stroke(ui.Rect{X: toX - 4, Y: msgY, W: 8, H: 20}, mp.accentStroke, 2, 1.0)
		}

		if it.IsSelf {
			const loopW float32 = 34
			x0, y0 := fromX, msgY
			y1 := y0 + it.SelfLoopH
			if it.Item.Line != EdgeLineDotted && mp.edgeColor.A == 255 {
				pts := [4][2]float32{{x0, y0}, {x0 + loopW, y0}, {x0 + loopW, y1}, {x0, y1}}
				p.StrokePolyline(pts[:], 1.45, mp.edgeColor)
			} else {
				var lp ui.Path
				if it.Item.Line == EdgeLineDotted {
					lp.Dash(0, 5, 4)
				}
				lp.MoveTo(x0, y0)
				lp.LineTo(x0+loopW, y0)
				lp.LineTo(x0+loopW, y1)
				lp.LineTo(x0, y1)
				p.StrokePath(&lp, 1.45, mp.edgeColor)
			}
			paintEdgeMarker(p, [2]float32{x0, y1}, [2]float32{-1, 0}, it.Item.EndMarker, mp.edgeColor, mp.canvasBg)
			if it.Item.Label != "" {
				drawLeftText(p, it.Item.Label, x0+loopW+8, (y0+y1)/2+4, msgFont, mp.nodeText)
			}
			continue
		}

		if it.Item.Line == EdgeLineDotted {
			drawDashedHLine(p, fromX, toX, msgY, 1.45, 5, 4, mp.edgeColor)
		} else {
			x0, x1 := fromX, toX
			if x1 < x0 {
				x0, x1 = x1, x0
			}
			p.Fill(ui.Rect{X: x0, Y: msgY - 1.45*0.5, W: x1 - x0, H: 1.45}, mp.edgeColor, 0)
		}

		dir := [2]float32{1, 0}
		if toX < fromX {
			dir = [2]float32{-1, 0}
		}
		paintEdgeMarker(p, [2]float32{toX, msgY}, dir, it.Item.EndMarker, mp.edgeColor, mp.canvasBg)

		if it.Item.Label != "" {
			midX := (fromX + toX) / 2
			lw, lh := measureMultilineSizeCached(it.Item.Label, msgFont, 2)
			labelRect := ui.Rect{X: midX - lw/2 - 6, Y: msgY - lh - 6, W: lw + 12, H: lh + 4}
			p.Fill(labelRect, design.Alpha(mp.canvasBg, 0.88), 3)
			drawCenteredText(p, it.Item.Label, labelRect, msgFont, 2, mp.nodeText)
		}
	}
}

func drawDashedHLine(p *ui.Painter, x0, x1, y, strokeW, dash, gap float32, col ui.Color) {
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	step := dash + gap
	if step <= 0 || x1 <= x0 || strokeW <= 0 {
		return
	}
	top := y - strokeW*0.5
	for x := x0; x < x1; x += step {
		p.Fill(ui.Rect{X: x, Y: top, W: min(dash, x1-x), H: strokeW}, col, 0)
	}
}

func drawDashedVLine(p *ui.Painter, x, y0, y1, strokeW, dash, gap float32, col ui.Color) {
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	step := dash + gap
	if step <= 0 || y1 <= y0 || strokeW <= 0 {
		return
	}
	left := x - strokeW*0.5
	for y := y0; y < y1; y += step {
		p.Fill(ui.Rect{X: left, Y: y, W: strokeW, H: min(dash, y1-y)}, col, 0)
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
		drawCenteredText(p, part.Label, lblRect, font, 2, mp.nodeText)
		return
	}
	p.Fill(r, mp.nodeBg, 8)
	p.Stroke(r, mp.accentStroke, 8, 1.25)
	drawCenteredText(p, part.Label, r, font, 2, mp.nodeText)
}

// --- Crisp Live GPU TextLayout Helpers (bounded LRU shaped-text cache; color applied at paint time) ---

const (
	defaultShapedTextCacheCap = 512
	maxCachedShapedTextBytes  = 4096
)

type shapedTextKey struct {
	text           string
	family         string
	sizeBits       uint32
	weight         int
	italic         bool
	features       string
	lang           string
	lineHeightBits uint32
	thicken        bool
	antialiased    bool
	maxWidthBucket int32 // quantized to 0.5pt increments; 0 = unwrapped
}

type cachedShapedText struct {
	layout   *ui.TextLayout
	width    float32
	height   float32
	baseline float32 // >0 when lines[0].Baseline was reported
}

var (
	sharedShapedTextCache = newLRUCache[shapedTextKey, cachedShapedText](defaultShapedTextCacheCap)
	sharedLineWidthCache  = newLRUCache[shapedTextKey, float32](defaultShapedTextCacheCap)
)

func float32KeyBits(v float32) uint32 {
	if v == 0 {
		return 0
	}
	return math.Float32bits(v)
}

func makeShapedTextKey(s string, font ui.Font, widthBucket int32) shapedTextKey {
	return shapedTextKey{
		text:           s,
		family:         font.Family,
		sizeBits:       float32KeyBits(font.Size),
		weight:         font.Weight,
		italic:         font.Italic,
		features:       font.Features,
		lang:           font.Lang,
		lineHeightBits: float32KeyBits(font.LineHeight),
		thicken:        font.Thicken,
		antialiased:    font.Antialiased,
		maxWidthBucket: widthBucket,
	}
}

func shapeTextEntry(s string, font ui.Font, width float32) cachedShapedText {
	tl := ui.ShapeText(s, font, width)
	ct := cachedShapedText{layout: tl}
	if tl != nil {
		ct.width, ct.height = tl.Size()
		if lines := tl.Lines(); len(lines) > 0 && lines[0].Baseline > 0 {
			ct.baseline = lines[0].Baseline
		}
	}
	return ct
}

// shapeTextCached returns a cached *ui.TextLayout and precomputed size/baseline.
// Theme foreground colors are applied at paint time by Painter.TextLayout, so
// Light and Dark themes share cached layouts safely.
func shapeTextCached(s string, font ui.Font, maxWidth float32) cachedShapedText {
	if len(s) > maxCachedShapedTextBytes {
		return shapeTextEntry(s, font, maxWidth)
	}
	var bucket int32
	shapeW := float32(0)
	if maxWidth > 0 {
		bucket = quantizeHalf(maxWidth)
		shapeW = float32(bucket) * 0.5
	}
	key := makeShapedTextKey(s, font, bucket)
	ct, _ := sharedShapedTextCache.GetOrInsert(key, func() cachedShapedText {
		return shapeTextEntry(s, font, shapeW)
	})
	return ct
}

func measureSingleLineWidthCached(s string, font ui.Font) float32 {
	if s == "" {
		return 0
	}
	if len(s) > maxCachedShapedTextBytes {
		return measureSingleLineWidth(s, font)
	}
	key := makeShapedTextKey(s, font, 0)
	w, _ := sharedLineWidthCache.GetOrInsert(key, func() float32 {
		return measureSingleLineWidth(s, font)
	})
	return w
}

func measureMultilineSizeCached(text string, font ui.Font, lineGap float32) (w, h float32) {
	if text == "" {
		return 0, 0
	}
	m := font.Metrics()
	lineH := m.Ascent + m.Descent
	if lineH <= 0 {
		lineH = font.Size * 1.28
	}
	rest := text
	first := true
	for {
		var ln string
		idx := strings.IndexByte(rest, '\n')
		if idx < 0 {
			ln = strings.TrimSpace(rest)
		} else {
			ln = strings.TrimSpace(rest[:idx])
		}
		if lw := measureSingleLineWidthCached(ln, font); lw > w {
			w = lw
		}
		if !first {
			h += lineGap
		}
		h += lineH
		first = false
		if idx < 0 {
			break
		}
		rest = rest[idx+1:]
	}
	return w, h
}

func drawCenteredText(p *ui.Painter, s string, box ui.Rect, font ui.Font, lineGap float32, c ui.Color) {
	if s == "" {
		return
	}
	if strings.IndexByte(s, '\n') < 0 {
		single := [1]string{s}
		drawCenteredLines(p, single[:], box, font, lineGap, c)
		return
	}
	drawCenteredLines(p, strings.Split(s, "\n"), box, font, lineGap, c)
}

func drawLeftText(p *ui.Painter, s string, x, baselineY float32, font ui.Font, c ui.Color) {
	if s == "" {
		return
	}
	ct := shapeTextCached(s, font, 0)
	if ct.layout != nil {
		baseOff := font.Size * 0.8
		if ct.baseline > 0 {
			baseOff = ct.baseline
		}
		p.TextLayout(ct.layout, x, baselineY-baseOff, c)
		return
	}
	p.Text(x, baselineY-font.Size*0.8, s, font.Size, c)
}

func drawCenteredLines(p *ui.Painter, lines []string, box ui.Rect, font ui.Font, lineGap float32, c ui.Color) {
	if len(lines) == 0 {
		return
	}
	m := font.Metrics()
	lineH := m.Ascent + m.Descent
	if lineH <= 0 {
		lineH = font.Size * 1.05
	}
	totalH := float32(len(lines))*lineH + float32(len(lines)-1)*lineGap
	curTop := box.Y + (box.H-totalH)/2

	for _, ln := range lines {
		if ln != "" {
			ct := shapeTextCached(ln, font, 0)
			if ct.layout != nil {
				lx := box.X + (box.W-ct.width)/2
				p.TextLayout(ct.layout, lx, curTop, c)
			} else {
				p.Text(box.X, curTop, ln, font.Size, c)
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
	lineH := m.Ascent + m.Descent
	if lineH <= 0 {
		lineH = font.Size * 1.05
	}
	curTop := box.Y

	for _, ln := range lines {
		if ln != "" {
			if ct := shapeTextCached(ln, font, 0); ct.layout != nil {
				p.TextLayout(ct.layout, box.X, curTop, c)
			} else {
				p.Text(box.X, curTop, ln, font.Size, c)
			}
		}
		curTop += lineH + lineGap
	}
}

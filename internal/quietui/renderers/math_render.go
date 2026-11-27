package renderers

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

// RenderInlineMath renders an inline LaTeX formula directly on the GPU using
// an offscreen ui.Canvas LRU cache (up to 128 items).
func (r *Renderer) RenderInlineMath(c *ui.Context, latex string, fontSize float32, dark bool) {
	if c == nil {
		return
	}
	if fontSize <= 0 {
		fontSize = 15
	}
	trimmed := strings.TrimSpace(latex)

	theme.WithDark(dark, func() {
		ink := theme.Text()
		if trimmed == "" {
			ui.Text(c, " ").Font(theme.UIFamily()).FontSize(fontSize).TextColor(ink)
			return
		}

		box, _ := LayoutMath(trimmed, fontSize, false)
		const padX float32 = 3
		const padY float32 = 2
		logicalW := max(1, box.Width+2*padX)
		logicalH := max(fontSize, box.Height()+2*padY)

		buildSeq := r.nextDrawSeq()
		ui.Box(c).
			Size(logicalW, logicalH).
			Draw(func(p *ui.Painter, rect ui.Rect) {
				r.paintCachedMath(p, buildSeq, rect, trimmed, fontSize, false, dark, box, logicalW, logicalH, padX, padY+box.Ascent, ink)
			})
	})
}

// RenderBlockMath renders a centered display-style LaTeX formula inside a
// Quiet.md paper frame using an offscreen ui.Canvas LRU cache.
func (r *Renderer) RenderBlockMath(c *ui.Context, latex string, maxWidth float32, dark bool) {
	if c == nil {
		return
	}
	trimmed := strings.TrimSpace(latex)

	theme.WithDark(dark, func() {
		ink := theme.Text()
		muted := design.ColorMutedForeground()
		bg := theme.CodeBg()
		border := theme.CodeBorder()

		frame := ui.Column(c).
			Background(bg).
			Border(0.5, border).
			Radius(8).
			Padding(14, 18).
			AlignItems(ui.Center)
		if maxWidth > 0 {
			frame.MaxWidth(maxWidth).Width(maxWidth)
		}

		if trimmed == "" {
			frame.Children(func() {
				ui.Text(c, "Empty math block").
					Font(theme.UIFamily()).
					FontSize(12.5).
					TextColor(muted)
			})
			return
		}

		const baseFontSize float32 = 18
		box, _ := LayoutMath(trimmed, baseFontSize, true)

		const padX float32 = 8
		const padY float32 = 6
		naturalW := max(1, box.Width+2*padX)
		naturalH := max(baseFontSize*1.4, box.Height()+2*padY)

		// Fit cleanly within maxWidth - horizontal padding (36 DIPs) by scaling down smoothly.
		availW := maxWidth - 36
		displayW, displayH := naturalW, naturalH
		if maxWidth > 0 && availW > 40 && naturalW > availW {
			ratio := availW / naturalW
			if ratio < 0.65 {
				ratio = 0.65
			}
			displayW = naturalW * ratio
			displayH = naturalH * ratio
		}

		frame.Children(func() {
			buildSeq := r.nextDrawSeq()
			drawFormula := func() {
				ui.Box(c).
					Size(displayW, displayH).
					Draw(func(p *ui.Painter, rect ui.Rect) {
						r.paintCachedMath(p, buildSeq, rect, trimmed, baseFontSize, true, dark, box, naturalW, naturalH, padX, padY+box.Ascent, ink)
					})
			}
			if maxWidth > 0 && availW > 40 && displayW > availW {
				ui.ScrollHorizontal(c).MaxWidth(availW).Children(drawFormula)
			} else {
				drawFormula()
			}
		})
	})
}

func (r *Renderer) paintCachedMath(
	p *ui.Painter,
	buildSeq uint64,
	dst ui.Rect,
	latex string,
	fontSize float32,
	block bool,
	dark bool,
	box *MathBox,
	logicalW, logicalH float32,
	originX, baselineY float32,
	ink ui.Color,
) {
	if r == nil || r.mathCache == nil {
		paintMathBox(p, box, dst.X+originX, dst.Y+baselineY, ink)
		return
	}
	scale := computeCanvasScale(p, logicalW, logicalH)
	key := mathCacheKey{
		latex:    latex,
		fontSize: quantizeHalf(fontSize),
		block:    block,
		dark:     dark,
		scale:    quantizeScale(scale),
	}
	entry, _ := r.mathCache.GetOrInsert(key, func() *cachedCanvas {
		return &cachedCanvas{
			logicalW: logicalW,
			logicalH: logicalH,
		}
	})
	entry.ensureDrawn(p, buildSeq, scale, func(cp *ui.Painter) {
		paintMathBox(cp, box, originX, baselineY, ink)
	})
	if entry.canvas != nil {
		p.Image(entry.canvas.Bitmap(), dst, ui.FillBox)
	}
}

// paintMathBox recursively renders a laid-out MathBox onto p at (x, baselineY).
func paintMathBox(p *ui.Painter, box *MathBox, x, baselineY float32, ink ui.Color) {
	if box == nil {
		return
	}
	switch box.Kind {
	case BoxGroup:
		for _, ch := range box.Children {
			paintMathBox(p, ch.Box, x+ch.X, baselineY+ch.Y, ink)
		}
	case BoxGlyphs:
		if len(box.Glyphs) > 0 {
			p.Glyphs(box.Glyphs, x, baselineY, ink)
		} else if box.Text != "" {
			p.Text(x, baselineY-box.Ascent, box.Text, box.Font.Size, ink)
		}
	case BoxRule:
		thick := max(1.0, box.RuleThickness)
		p.Line(x, baselineY, x+box.Width, baselineY, thick, ink)
	case BoxRadical:
		paintRadical(p, box, x, baselineY, ink)
	case BoxDelim:
		paintScaledDelim(p, box, x, baselineY, ink)
	case BoxAccent:
		paintMathAccent(p, box, x, baselineY, ink)
	}
}

func paintRadical(p *ui.Painter, box *MathBox, x, baselineY float32, ink ui.Color) {
	hw := box.RadHookW
	sw := max(1.0, box.RadStrokeW)
	topY := baselineY + box.RadTopY
	botY := baselineY + box.RadBottomY
	midY := topY + (botY-topY)*0.56

	// 1. Small left uptick -> diagonal upstroke -> horizontal overbar
	var path ui.Path
	path.Cap(ui.RoundCap).Join(ui.RoundJoin)
	path.MoveTo(x, midY+sw*1.2)
	path.LineTo(x+hw*0.24, midY-sw*0.4)
	path.LineTo(x+hw*0.54, botY)
	path.LineTo(x+hw, topY)
	path.LineTo(x+box.Width, topY)
	p.StrokePath(&path, sw, ink)

	// 2. Slightly bolder downstroke for authentic TeX radical weight
	var thick ui.Path
	thick.Cap(ui.RoundCap)
	thick.MoveTo(x+hw*0.24, midY-sw*0.4)
	thick.LineTo(x+hw*0.54, botY)
	p.StrokePath(&thick, sw*1.55, ink)
}

func paintScaledDelim(p *ui.Painter, box *MathBox, x, baselineY float32, ink ui.Color) {
	top := baselineY - box.Ascent
	bot := baselineY + box.Descent
	midY := (top + bot) / 2
	w := box.Width
	h := bot - top
	sw := max(1.1, box.DelimStroke)

	var path ui.Path
	path.Cap(ui.RoundCap).Join(ui.RoundJoin)

	switch box.DelimChar {
	case "(":
		xOuter := x + w*0.22
		xTip := x + w*0.86
		path.MoveTo(xTip, top)
		path.CubeTo(xOuter, top+h*0.20, xOuter, bot-h*0.20, xTip, bot)
		p.StrokePath(&path, sw, ink)
	case ")":
		xOuter := x + w*0.78
		xTip := x + w*0.14
		path.MoveTo(xTip, top)
		path.CubeTo(xOuter, top+h*0.20, xOuter, bot-h*0.20, xTip, bot)
		p.StrokePath(&path, sw, ink)
	case "[":
		xL := x + w*0.30
		xR := x + w*0.88
		path.MoveTo(xR, top)
		path.LineTo(xL, top)
		path.LineTo(xL, bot)
		path.LineTo(xR, bot)
		p.StrokePath(&path, sw, ink)
	case "]":
		xL := x + w*0.12
		xR := x + w*0.70
		path.MoveTo(xL, top)
		path.LineTo(xR, top)
		path.LineTo(xR, bot)
		path.LineTo(xL, bot)
		p.StrokePath(&path, sw, ink)
	case "{":
		xTip := x + w*0.15
		xMid := x + w*0.52
		xEnd := x + w*0.88
		c := min(h*0.14, w*0.7)
		path.MoveTo(xEnd, top)
		path.QuadTo(xMid, top, xMid, top+c)
		path.LineTo(xMid, midY-c)
		path.QuadTo(xMid, midY, xTip, midY)
		path.QuadTo(xMid, midY, xMid, midY+c)
		path.LineTo(xMid, bot-c)
		path.QuadTo(xMid, bot, xEnd, bot)
		p.StrokePath(&path, sw, ink)
	case "}":
		xTip := x + w*0.85
		xMid := x + w*0.48
		xEnd := x + w*0.12
		c := min(h*0.14, w*0.7)
		path.MoveTo(xEnd, top)
		path.QuadTo(xMid, top, xMid, top+c)
		path.LineTo(xMid, midY-c)
		path.QuadTo(xMid, midY, xTip, midY)
		path.QuadTo(xMid, midY, xMid, midY+c)
		path.LineTo(xMid, bot-c)
		path.QuadTo(xMid, bot, xEnd, bot)
		p.StrokePath(&path, sw, ink)
	case "|":
		cx := x + w/2
		p.Line(cx, top, cx, bot, sw, ink)
	case "‖":
		gap := max(2.2, sw*2.0)
		cx := x + w/2
		p.Line(cx-gap/2, top, cx-gap/2, bot, sw, ink)
		p.Line(cx+gap/2, top, cx+gap/2, bot, sw, ink)
	case "⟨":
		path.MoveTo(x+w*0.82, top)
		path.LineTo(x+w*0.20, midY)
		path.LineTo(x+w*0.82, bot)
		p.StrokePath(&path, sw, ink)
	case "⟩":
		path.MoveTo(x+w*0.18, top)
		path.LineTo(x+w*0.80, midY)
		path.LineTo(x+w*0.18, bot)
		p.StrokePath(&path, sw, ink)
	case "⌊":
		xL := x + w*0.30
		xR := x + w*0.88
		path.MoveTo(xL, top)
		path.LineTo(xL, bot)
		path.LineTo(xR, bot)
		p.StrokePath(&path, sw, ink)
	case "⌋":
		xL := x + w*0.12
		xR := x + w*0.70
		path.MoveTo(xR, top)
		path.LineTo(xR, bot)
		path.LineTo(xL, bot)
		p.StrokePath(&path, sw, ink)
	case "⌈":
		xL := x + w*0.30
		xR := x + w*0.88
		path.MoveTo(xR, top)
		path.LineTo(xL, top)
		path.LineTo(xL, bot)
		p.StrokePath(&path, sw, ink)
	case "⌉":
		xL := x + w*0.12
		xR := x + w*0.70
		path.MoveTo(xL, top)
		path.LineTo(xR, top)
		path.LineTo(xR, bot)
		p.StrokePath(&path, sw, ink)
	case "/":
		path.MoveTo(x+w*0.85, top)
		path.LineTo(x+w*0.15, bot)
		p.StrokePath(&path, sw, ink)
	case "\\":
		path.MoveTo(x+w*0.15, top)
		path.LineTo(x+w*0.85, bot)
		p.StrokePath(&path, sw, ink)
	default:
		font := mathFontFor(min(h*0.85, 36), MathStyleRoman, false)
		gb := shapeMathText(box.DelimChar, font)
		p.Glyphs(gb.Glyphs, x+(w-gb.Width)/2, baselineY, ink)
	}
}

func paintMathAccent(p *ui.Painter, box *MathBox, x, baselineY float32, ink ui.Color) {
	w := box.Width
	h := box.Ascent
	sw := max(1.0, box.AccentStroke)
	top := baselineY - h
	bot := baselineY
	midY := (top + bot) / 2
	cx := x + w/2

	var path ui.Path
	path.Cap(ui.RoundCap).Join(ui.RoundJoin)

	switch box.AccentKind {
	case "bar", "overline", "underline":
		p.Line(x, midY, x+w, midY, sw, ink)
	case "hat", "widehat":
		path.MoveTo(x+w*0.08, bot)
		path.LineTo(cx, top)
		path.LineTo(x+w*0.92, bot)
		p.StrokePath(&path, sw, ink)
	case "check":
		path.MoveTo(x+w*0.08, top)
		path.LineTo(cx, bot)
		path.LineTo(x+w*0.92, top)
		p.StrokePath(&path, sw, ink)
	case "breve":
		path.MoveTo(x+w*0.10, top)
		path.QuadTo(cx, bot+h*0.35, x+w*0.90, top)
		p.StrokePath(&path, sw, ink)
	case "tilde", "widetilde":
		path.MoveTo(x+w*0.04, midY+h*0.25)
		path.CubeTo(x+w*0.32, top-h*0.35, x+w*0.68, bot+h*0.35, x+w*0.96, midY-h*0.25)
		p.StrokePath(&path, sw, ink)
	case "vec", "overrightarrow":
		p.Line(x+w*0.04, midY, x+w*0.92, midY, sw, ink)
		head := max(2.5, min(h*0.55, w*0.28))
		path.MoveTo(x+w*0.94-head, midY-head*0.65)
		path.LineTo(x+w*0.96, midY)
		path.LineTo(x+w*0.94-head, midY+head*0.65)
		p.StrokePath(&path, sw, ink)
	case "overleftarrow":
		p.Line(x+w*0.08, midY, x+w*0.96, midY, sw, ink)
		head := max(2.5, min(h*0.55, w*0.28))
		path.MoveTo(x+w*0.06+head, midY-head*0.65)
		path.LineTo(x+w*0.04, midY)
		path.LineTo(x+w*0.06+head, midY+head*0.65)
		p.StrokePath(&path, sw, ink)
	case "dot":
		r := max(1.2, sw*0.95)
		path.Circle(cx, midY, r)
		p.FillPath(&path, ink)
	case "ddot":
		r := max(1.15, sw*0.9)
		sep := max(2.8, r*2.6)
		path.Circle(cx-sep/2, midY, r)
		path.Circle(cx+sep/2, midY, r)
		p.FillPath(&path, ink)
	case "acute":
		path.MoveTo(cx-w*0.18, bot)
		path.LineTo(cx+w*0.22, top)
		p.StrokePath(&path, sw, ink)
	case "grave":
		path.MoveTo(cx-w*0.22, top)
		path.LineTo(cx+w*0.18, bot)
		p.StrokePath(&path, sw, ink)
	case "overbrace":
		c := min(w*0.12, h*0.65)
		path.MoveTo(x, bot)
		path.QuadTo(x, midY, x+c, midY)
		path.LineTo(cx-c, midY)
		path.QuadTo(cx, midY, cx, top)
		path.QuadTo(cx, midY, cx+c, midY)
		path.LineTo(x+w-c, midY)
		path.QuadTo(x+w, midY, x+w, bot)
		p.StrokePath(&path, sw, ink)
	case "underbrace":
		c := min(w*0.12, h*0.65)
		path.MoveTo(x, top)
		path.QuadTo(x, midY, x+c, midY)
		path.LineTo(cx-c, midY)
		path.QuadTo(cx, midY, cx, bot)
		path.QuadTo(cx, midY, cx+c, midY)
		path.LineTo(x+w-c, midY)
		path.QuadTo(x+w, midY, x+w, top)
		p.StrokePath(&path, sw, ink)
	default:
		p.Line(x, midY, x+w, midY, sw, ink)
	}
}

var _ = math.Ceil

package renderers

import (
	"math"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

// MathBoxKind describes the visual primitive represented by a laid-out MathBox.
type MathBoxKind uint8

const (
	BoxGroup MathBoxKind = iota
	BoxGlyphs
	BoxRule
	BoxRadical
	BoxDelim
	BoxAccent
)

// PlacedBox positions a child MathBox relative to its parent's left edge and baseline.
// Positive Y moves downward from the parent baseline; negative Y moves upward.
type PlacedBox struct {
	X   float32
	Y   float32
	Box *MathBox
}

// MathBox is a 2D baseline-aligned typeset math box.
// Total height is Ascent + Descent; baseline sits at Y = Ascent from the top edge.
type MathBox struct {
	Kind    MathBoxKind
	Width   float32
	Ascent  float32
	Descent float32

	// BoxGroup
	Children []PlacedBox

	// BoxGlyphs
	Text       string
	Glyphs     []ui.Glyph
	Font       ui.Font
	TextLayout *ui.TextLayout
	BaseOff    float32

	// BoxRule
	RuleThickness float32

	// BoxRadical
	RadHookW   float32
	RadStrokeW float32
	RadTopY    float32 // relative to box baseline (negative = above)
	RadBottomY float32 // relative to box baseline (positive = below)

	// BoxDelim
	DelimChar   string
	DelimStroke float32

	// BoxAccent
	AccentKind   string
	AccentStroke float32
}

// Height returns the total vertical extent (Ascent + Descent).
func (b *MathBox) Height() float32 {
	if b == nil {
		return 0
	}
	return b.Ascent + b.Descent
}

type mathLayoutCacheKey struct {
	latex    string
	fontSize float32
	display  bool
}

type mathLayoutCacheEntry struct {
	box    *MathBox
	parsed MathParseResult
}

var (
	mathLayoutCacheMu sync.RWMutex
	mathLayoutCache   = make(map[mathLayoutCacheKey]mathLayoutCacheEntry, 64)
)

const mathLayoutCacheCap = 512

// LayoutMathCached caches LayoutMath results keyed by (latex, fontSize, display) so repeated
// inline and display formula renders avoid reparsing and reshaping glyphs every frame.
func LayoutMathCached(latex string, fontSize float32, display bool) (*MathBox, MathParseResult) {
	if fontSize <= 0 {
		fontSize = 16
	}
	key := mathLayoutCacheKey{latex: latex, fontSize: fontSize, display: display}
	mathLayoutCacheMu.RLock()
	if ent, ok := mathLayoutCache[key]; ok {
		mathLayoutCacheMu.RUnlock()
		return ent.box, ent.parsed
	}
	mathLayoutCacheMu.RUnlock()

	box, parsed := LayoutMath(latex, fontSize, display)
	mathLayoutCacheMu.Lock()
	if len(mathLayoutCache) >= mathLayoutCacheCap {
		clear(mathLayoutCache)
	}
	mathLayoutCache[key] = mathLayoutCacheEntry{box: box, parsed: parsed}
	mathLayoutCacheMu.Unlock()
	return box, parsed
}

// LayoutMath parses and lays out a LaTeX formula into a 2D baseline-aligned MathBox.
func LayoutMath(latex string, fontSize float32, display bool) (*MathBox, MathParseResult) {
	if fontSize <= 0 {
		fontSize = 16
	}
	parsed := ParseMath(latex)
	ctx := mathLayoutCtx{
		fontSize: fontSize,
		display:  display,
		style:    MathStyleDefault,
	}
	box := ctx.layoutNode(parsed.Root)
	if box == nil {
		box = &MathBox{Kind: BoxGroup, Ascent: fontSize * 0.75, Descent: fontSize * 0.25}
	}
	return box, parsed
}

// MeasureMath returns (width, ascent, descent) of a LaTeX formula without requiring a UI context.
func MeasureMath(latex string, fontSize float32, display bool) (width, ascent, descent float32) {
	box, _ := LayoutMath(latex, fontSize, display)
	return box.Width, box.Ascent, box.Descent
}

type mathLayoutCtx struct {
	fontSize float32
	display  bool
	style    MathFontStyle
	depth    int
}

func (c mathLayoutCtx) axisHeight() float32 {
	// Standard math axis sits roughly at 0.28 em above the baseline.
	return c.fontSize * 0.28
}

func (c mathLayoutCtx) withSize(sz float32) mathLayoutCtx {
	minSz := float32(8.0)
	if sz < minSz {
		sz = minSz
	}
	c.fontSize = sz
	return c
}

func (c mathLayoutCtx) withStyle(st MathFontStyle) mathLayoutCtx {
	c.style = st
	return c
}

func (c mathLayoutCtx) scriptCtx() mathLayoutCtx {
	next := c.withSize(c.fontSize * 0.68)
	next.display = false
	next.depth++
	return next
}

func (c mathLayoutCtx) fracChildCtx(forceDsp, forceTxt bool) mathLayoutCtx {
	next := c
	next.depth++
	switch {
	case forceDsp:
		next.display = true
		next.fontSize = max(9, c.fontSize*0.92)
	case forceTxt:
		next.display = false
		next.fontSize = max(8.5, c.fontSize*0.74)
	case c.display && c.depth <= 1:
		next.display = false
		next.fontSize = max(9, c.fontSize*0.86)
	default:
		next.display = false
		next.fontSize = max(8, c.fontSize*0.74)
	}
	return next
}

func mathFontFor(size float32, style MathFontStyle, isVar bool) ui.Font {
	const (
		mathSerif = "Times New Roman, Georgia, STIXGeneral, serif"
		mathSans  = "system-ui, -apple-system, sans-serif"
		mathMono  = "ui-monospace, Menlo, Monaco, monospace"
	)
	f := ui.Font{
		Family: mathSerif,
		Size:   size,
		Weight: 400,
	}
	switch style {
	case MathStyleBold:
		f.Weight = 700
		f.Italic = false
	case MathStyleRoman:
		f.Weight = 400
		f.Italic = false
	case MathStyleItalic:
		f.Italic = true
	case MathStyleText:
		f.Family = mathSans
		f.Weight = 400
		f.Italic = false
	case MathStyleBlackboard:
		f.Weight = 600
		f.Italic = false
	case MathStyleCalligraphic:
		f.Italic = true
		f.Weight = 500
	case MathStyleFraktur:
		f.Weight = 600
		f.Italic = false
	case MathStyleMono:
		f.Family = mathMono
		f.Weight = 400
		f.Italic = false
	case MathStyleSans:
		f.Family = mathSans
		f.Weight = 400
		f.Italic = false
	default:
		f.Italic = isVar
	}
	return f
}

func shapeMathText(txt string, font ui.Font) *MathBox {
	if txt == "" {
		m := font.Metrics()
		return &MathBox{Kind: BoxGroup, Width: 0, Ascent: m.Ascent * 0.8, Descent: m.Descent * 0.5}
	}
	tl := ui.ShapeText(txt, font, 0)
	w, _ := tl.Size()
	var asc, desc float32
	if lines := tl.Lines(); len(lines) > 0 {
		asc = lines[0].Ascent
		desc = lines[0].Descent
	}
	if w == 0 {
		w = float32(len([]rune(txt))) * font.Size * 0.52
	}
	// Italic math variables overhang slightly on the right; add small italic correction.
	if font.Italic {
		w += font.Size * 0.05
	}
	m := font.Metrics()
	if asc <= 0 {
		asc = m.Ascent
	}
	if desc <= 0 {
		desc = m.Descent
	}
	if asc <= 0 {
		asc = font.Size * 0.78
	}
	if desc <= 0 {
		desc = font.Size * 0.22
	}
	baseOff := asc
	if lines := tl.Lines(); len(lines) > 0 && lines[0].Baseline > 0 {
		baseOff = lines[0].Baseline
	}
	return &MathBox{
		Kind:       BoxGlyphs,
		Width:      w,
		Ascent:     asc,
		Descent:    desc,
		Text:       txt,
		Font:       font,
		TextLayout: tl,
		BaseOff:    baseOff,
	}
}

func (c mathLayoutCtx) layoutNode(n *MathNode) *MathBox {
	if n == nil || c.depth > maxMathParseDepth {
		return &MathBox{Kind: BoxGroup}
	}
	switch n.Kind {
	case MathRow:
		return c.layoutRow(n.Children)
	case MathAtom:
		return c.layoutAtom(n)
	case MathFrac:
		return c.layoutFrac(n)
	case MathSqrt:
		return c.layoutSqrt(n)
	case MathScript:
		return c.layoutScript(n)
	case MathBigOp:
		return c.layoutBigOp(n)
	case MathDelim:
		return c.layoutDelim(n)
	case MathMatrix:
		return c.layoutMatrix(n)
	case MathStyle:
		return c.layoutStyle(n)
	case MathAccent:
		return c.layoutAccent(n)
	case MathSpace:
		return &MathBox{
			Kind:   BoxGroup,
			Width:  n.SpaceEM * c.fontSize,
			Ascent: c.fontSize * 0.5,
		}
	default:
		return &MathBox{Kind: BoxGroup}
	}
}

func atomClassOf(n *MathNode) MathAtomClass {
	if n == nil {
		return AtomOrd
	}
	switch n.Kind {
	case MathAtom:
		return n.Class
	case MathBigOp:
		return AtomOp
	case MathScript:
		return atomClassOf(n.Base)
	case MathStyle:
		return atomClassOf(n.Body)
	default:
		return AtomOrd
	}
}

func (c mathLayoutCtx) layoutRow(children []*MathNode) *MathBox {
	if len(children) == 0 {
		return &MathBox{Kind: BoxGroup, Ascent: c.fontSize * 0.65, Descent: c.fontSize * 0.15}
	}
	if len(children) == 1 {
		return c.layoutNode(children[0])
	}

	out := &MathBox{Kind: BoxGroup}
	var x float32
	var prevClass MathAtomClass = AtomOpen // start-of-row acts like after open delim for unary +/-
	hasPrev := false

	for _, ch := range children {
		if ch == nil {
			continue
		}
		if ch.Kind == MathSpace {
			x += ch.SpaceEM * c.fontSize
			if x < 0 {
				x = 0
			}
			continue
		}
		cls := atomClassOf(ch)
		// Contextually detect unary +/- (e.g., -b, = -x, (-a)).
		effectiveCls := cls
		if cls == AtomBin && (!hasPrev || prevClass == AtomBin || prevClass == AtomRel || prevClass == AtomOpen || prevClass == AtomPunct || prevClass == AtomOp) {
			effectiveCls = AtomOrd
		}

		if hasPrev {
			gap := pairSpacing(prevClass, effectiveCls, c.fontSize, c.depth > 0)
			x += gap
		}

		childBox := c.layoutNode(ch)
		if childBox == nil {
			continue
		}
		out.Children = append(out.Children, PlacedBox{X: x, Y: 0, Box: childBox})
		x += childBox.Width
		if childBox.Ascent > out.Ascent {
			out.Ascent = childBox.Ascent
		}
		if childBox.Descent > out.Descent {
			out.Descent = childBox.Descent
		}
		prevClass = effectiveCls
		hasPrev = true
	}
	out.Width = x
	if out.Ascent == 0 && out.Descent == 0 {
		out.Ascent = c.fontSize * 0.7
		out.Descent = c.fontSize * 0.2
	}
	return out
}

func pairSpacing(prev, cur MathAtomClass, size float32, scriptMode bool) float32 {
	thin := size * 0.15
	med := size * 0.22
	thick := size * 0.28
	if scriptMode {
		thin *= 0.5
		med = 0
		thick = 0
	}
	if cur == AtomRel || prev == AtomRel {
		if prev == AtomOpen || cur == AtomClose {
			return 0
		}
		return thick
	}
	if cur == AtomBin || prev == AtomBin {
		return med
	}
	if prev == AtomPunct {
		return thin
	}
	if prev == AtomOp && (cur == AtomOrd || cur == AtomOp) {
		return thin
	}
	if prev == AtomOrd && cur == AtomOp {
		return thin
	}
	return 0
}

func (c mathLayoutCtx) layoutAtom(n *MathNode) *MathBox {
	txt := n.Text
	style := c.style
	isVar := n.IsVar
	if n.Class == AtomOp {
		style = MathStyleRoman
		isVar = false
	}
	if style == MathStyleBlackboard {
		txt = mapBlackboardText(txt)
	} else if style == MathStyleCalligraphic {
		txt = mapCalligraphicText(txt)
	}
	font := mathFontFor(c.fontSize, style, isVar)
	return shapeMathText(txt, font)
}

func (c mathLayoutCtx) layoutStyle(n *MathNode) *MathBox {
	return c.withStyle(n.Style).layoutNode(n.Body)
}

func (c mathLayoutCtx) layoutFrac(n *MathNode) *MathBox {
	childCtx := c.fracChildCtx(n.ForceDsp, n.ForceTxt)
	num := childCtx.layoutNode(n.Num)
	den := childCtx.layoutNode(n.Den)

	axis := c.axisHeight()
	ruleThick := max(1.0, c.fontSize*0.058)
	gap := max(2.0, c.fontSize*0.16)
	if !c.display && !n.ForceDsp {
		gap = max(1.5, c.fontSize*0.11)
	}
	sidePad := max(2.0, c.fontSize*0.12)
	innerW := max(num.Width, den.Width)
	totalW := innerW + 2*sidePad

	numX := (totalW - num.Width) / 2
	denX := (totalW - den.Width) / 2

	// Numerator baseline above axis, denominator baseline below axis.
	numBaselineY := -(axis + ruleThick/2 + gap + num.Descent)
	denBaselineY := -axis + ruleThick/2 + gap + den.Ascent

	box := &MathBox{Kind: BoxGroup, Width: totalW}
	box.Children = append(box.Children, PlacedBox{X: numX, Y: numBaselineY, Box: num})
	if !n.NoBar {
		ruleBox := &MathBox{
			Kind:          BoxRule,
			Width:         totalW - sidePad*0.5,
			Ascent:        ruleThick / 2,
			Descent:       ruleThick / 2,
			RuleThickness: ruleThick,
		}
		box.Children = append(box.Children, PlacedBox{X: sidePad * 0.25, Y: -axis, Box: ruleBox})
	}
	box.Children = append(box.Children, PlacedBox{X: denX, Y: denBaselineY, Box: den})

	box.Ascent = max(-numBaselineY+num.Ascent, axis+ruleThick)
	box.Descent = max(denBaselineY+den.Descent, 0)
	return box
}

func (c mathLayoutCtx) layoutSqrt(n *MathNode) *MathBox {
	rad := c.layoutNode(n.Radicand)
	strokeW := max(1.0, c.fontSize*0.062)
	padTop := max(2.5, c.fontSize*0.16)
	padRight := max(2.0, c.fontSize*0.12)
	padLeft := max(2.0, c.fontSize*0.10)
	hookW := max(8.0, c.fontSize*0.56)

	topY := -(rad.Ascent + padTop)
	botY := rad.Descent + strokeW

	var idxBox *MathBox
	var idxOffsetX float32
	if n.Index != nil {
		idxCtx := c.withSize(c.fontSize * 0.56)
		idxCtx.display = false
		idxBox = idxCtx.layoutNode(n.Index)
		if idxBox.Width > hookW*0.55 {
			idxOffsetX = idxBox.Width - hookW*0.55
		}
	}

	radOriginX := idxOffsetX + hookW + padLeft
	totalW := radOriginX + rad.Width + padRight

	radicalGlyph := &MathBox{
		Kind:       BoxRadical,
		Width:      hookW + padLeft + rad.Width + padRight,
		Ascent:     -topY + strokeW,
		Descent:    botY,
		RadHookW:   hookW,
		RadStrokeW: strokeW,
		RadTopY:    topY,
		RadBottomY: botY,
	}

	out := &MathBox{
		Kind:    BoxGroup,
		Width:   totalW,
		Ascent:  -topY + strokeW,
		Descent: max(rad.Descent, botY),
	}
	out.Children = append(out.Children, PlacedBox{X: idxOffsetX, Y: 0, Box: radicalGlyph})
	out.Children = append(out.Children, PlacedBox{X: radOriginX, Y: 0, Box: rad})

	if idxBox != nil {
		// Position root index nestled above the left check hook.
		idxY := topY*0.42 - idxBox.Descent
		out.Children = append(out.Children, PlacedBox{X: max(0, idxOffsetX+hookW*0.48-idxBox.Width), Y: idxY, Box: idxBox})
		if top := -idxY + idxBox.Ascent; top > out.Ascent {
			out.Ascent = top
		}
	}
	return out
}

func (c mathLayoutCtx) layoutBigOp(n *MathNode) *MathBox {
	if n.OpWord != "" {
		font := mathFontFor(c.fontSize, MathStyleRoman, false)
		return shapeMathText(n.OpWord, font)
	}
	scale := float32(1.22)
	if c.display {
		scale = 1.62
	}
	// Integrals look even more elegant slightly taller.
	if n.OpSymbol == "∫" || n.OpSymbol == "∬" || n.OpSymbol == "∭" || n.OpSymbol == "∮" {
		if c.display {
			scale = 1.78
		} else {
			scale = 1.32
		}
	}
	font := mathFontFor(c.fontSize*scale, MathStyleRoman, false)
	glyphBox := shapeMathText(n.OpSymbol, font)

	// Center big operator vertically around the math axis!
	axis := c.axisHeight()
	centerOffset := (glyphBox.Ascent-glyphBox.Descent)/2 - axis
	out := &MathBox{
		Kind:    BoxGroup,
		Width:   glyphBox.Width + c.fontSize*0.08,
		Ascent:  glyphBox.Ascent - centerOffset,
		Descent: glyphBox.Descent + centerOffset,
	}
	out.Children = append(out.Children, PlacedBox{X: c.fontSize * 0.04, Y: centerOffset, Box: glyphBox})
	return out
}

func (c mathLayoutCtx) layoutScript(n *MathNode) *MathBox {
	base := c.layoutNode(n.Base)
	sc := c.scriptCtx()
	var subBox, supBox *MathBox
	if n.Sub != nil {
		subBox = sc.layoutNode(n.Sub)
	}
	if n.Sup != nil {
		supBox = sc.layoutNode(n.Sup)
	}

	// Determine whether limits stack above/below the base operator.
	stacked := false
	if n.Base != nil && n.Base.Kind == MathBigOp {
		if n.ForceLimits > 0 {
			stacked = true
		} else if n.ForceLimits < 0 {
			stacked = false
		} else if c.display && n.Base.LimitsDefault {
			stacked = true
		}
	} else if n.ForceLimits > 0 {
		stacked = true
	}

	if stacked {
		return c.layoutStackedLimits(base, subBox, supBox)
	}
	return c.layoutSideScripts(base, subBox, supBox)
}

func (c mathLayoutCtx) layoutStackedLimits(base, subBox, supBox *MathBox) *MathBox {
	gap := max(2.0, c.fontSize*0.14)
	totalW := base.Width
	if subBox != nil && subBox.Width > totalW {
		totalW = subBox.Width
	}
	if supBox != nil && supBox.Width > totalW {
		totalW = supBox.Width
	}

	out := &MathBox{
		Kind:    BoxGroup,
		Width:   totalW,
		Ascent:  base.Ascent,
		Descent: base.Descent,
	}
	out.Children = append(out.Children, PlacedBox{X: (totalW - base.Width) / 2, Y: 0, Box: base})

	if supBox != nil {
		supY := -(base.Ascent + gap + supBox.Descent)
		out.Children = append(out.Children, PlacedBox{X: (totalW - supBox.Width) / 2, Y: supY, Box: supBox})
		out.Ascent = -supY + supBox.Ascent
	}
	if subBox != nil {
		subY := base.Descent + gap + subBox.Ascent
		out.Children = append(out.Children, PlacedBox{X: (totalW - subBox.Width) / 2, Y: subY, Box: subBox})
		out.Descent = subY + subBox.Descent
	}
	return out
}

func (c mathLayoutCtx) layoutSideScripts(base, subBox, supBox *MathBox) *MathBox {
	scriptX := base.Width + c.fontSize*0.04
	var supY, subY float32
	if supBox != nil {
		supY = -max(base.Ascent*0.56, c.fontSize*0.42)
	}
	if subBox != nil {
		subY = max(base.Descent*0.52+c.fontSize*0.20, c.fontSize*0.24)
	}
	// Prevent superscript and subscript from colliding vertically.
	if supBox != nil && subBox != nil {
		minGap := max(1.5, c.fontSize*0.10)
		supBottom := supY + supBox.Descent
		subTop := subY - subBox.Ascent
		if overlap := (supBottom + minGap) - subTop; overlap > 0 {
			supY -= overlap * 0.55
			subY += overlap * 0.45
		}
	}

	scriptW := float32(0)
	if supBox != nil && supBox.Width > scriptW {
		scriptW = supBox.Width
	}
	if subBox != nil && subBox.Width > scriptW {
		scriptW = subBox.Width
	}

	out := &MathBox{
		Kind:    BoxGroup,
		Width:   scriptX + scriptW,
		Ascent:  base.Ascent,
		Descent: base.Descent,
	}
	out.Children = append(out.Children, PlacedBox{X: 0, Y: 0, Box: base})
	if supBox != nil {
		out.Children = append(out.Children, PlacedBox{X: scriptX, Y: supY, Box: supBox})
		if top := -supY + supBox.Ascent; top > out.Ascent {
			out.Ascent = top
		}
	}
	if subBox != nil {
		out.Children = append(out.Children, PlacedBox{X: scriptX, Y: subY, Box: subBox})
		if bot := subY + subBox.Descent; bot > out.Descent {
			out.Descent = bot
		}
	}
	return out
}

func (c mathLayoutCtx) makeScaledDelim(delim string, asc, desc float32) *MathBox {
	if delim == "" || delim == "." {
		return nil
	}
	axis := c.axisHeight()
	// Make delimiter symmetric about math axis, with slight vertical margin.
	halfH := max(asc-axis, desc+axis) + c.fontSize*0.08
	minHalf := c.fontSize * 0.58
	if halfH < minHalf {
		halfH = minHalf
	}
	dAsc := axis + halfH
	dDesc := max(0, halfH-axis)
	totalH := dAsc + dDesc

	w := c.fontSize * 0.34
	switch delim {
	case "(", ")":
		w = min(c.fontSize*0.62, max(c.fontSize*0.32, totalH*0.17))
	case "[", "]":
		w = min(c.fontSize*0.52, max(c.fontSize*0.30, totalH*0.13))
	case "{", "}":
		w = min(c.fontSize*0.72, max(c.fontSize*0.42, totalH*0.20))
	case "⟨", "⟩":
		w = min(c.fontSize*0.60, max(c.fontSize*0.32, totalH*0.18))
	case "⌊", "⌋", "⌈", "⌉":
		w = min(c.fontSize*0.52, max(c.fontSize*0.30, totalH*0.13))
	case "|":
		w = max(4.0, c.fontSize*0.24)
	case "‖":
		w = max(7.0, c.fontSize*0.40)
	}

	stroke := max(1.1, c.fontSize*0.068)
	return &MathBox{
		Kind:        BoxDelim,
		Width:       w,
		Ascent:      dAsc,
		Descent:     dDesc,
		DelimChar:   delim,
		DelimStroke: stroke,
	}
}

func (c mathLayoutCtx) layoutDelim(n *MathNode) *MathBox {
	body := c.layoutNode(n.Body)
	left := c.makeScaledDelim(n.LeftDelim, body.Ascent, body.Descent)
	right := c.makeScaledDelim(n.RightDelim, body.Ascent, body.Descent)

	gap := c.fontSize * 0.08
	out := &MathBox{Kind: BoxGroup}
	var x float32

	add := func(b *MathBox) {
		if b == nil {
			return
		}
		out.Children = append(out.Children, PlacedBox{X: x, Y: 0, Box: b})
		x += b.Width
		if b.Ascent > out.Ascent {
			out.Ascent = b.Ascent
		}
		if b.Descent > out.Descent {
			out.Descent = b.Descent
		}
	}

	if left != nil {
		add(left)
		x += gap
	}
	add(body)
	if right != nil {
		x += gap
		add(right)
	}
	out.Width = x
	return out
}

func (c mathLayoutCtx) layoutMatrix(n *MathNode) *MathBox {
	numRows := len(n.Rows)
	if numRows == 0 {
		return &MathBox{Kind: BoxGroup, Ascent: c.fontSize * 0.7, Descent: c.fontSize * 0.2}
	}

	cellCtx := c
	if n.Env == "smallmatrix" {
		cellCtx = c.withSize(c.fontSize * 0.72)
		cellCtx.display = false
	}
	cellCtx.depth++

	maxCols := 0
	for _, r := range n.Rows {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}
	if maxCols == 0 {
		return &MathBox{Kind: BoxGroup}
	}

	grid := make([][]*MathBox, numRows)
	colW := make([]float32, maxCols)
	rowAsc := make([]float32, numRows)
	rowDesc := make([]float32, numRows)

	for i, r := range n.Rows {
		grid[i] = make([]*MathBox, maxCols)
		rowAsc[i] = cellCtx.fontSize * 0.72
		rowDesc[i] = cellCtx.fontSize * 0.24
		for j := 0; j < maxCols; j++ {
			var cell *MathBox
			if j < len(r) {
				cell = cellCtx.layoutNode(r[j])
			} else {
				cell = &MathBox{Kind: BoxGroup}
			}
			grid[i][j] = cell
			if cell.Width > colW[j] {
				colW[j] = cell.Width
			}
			if cell.Ascent > rowAsc[i] {
				rowAsc[i] = cell.Ascent
			}
			if cell.Descent > rowDesc[i] {
				rowDesc[i] = cell.Descent
			}
		}
	}

	colGap := cellCtx.fontSize * 0.85
	rowGap := cellCtx.fontSize * 0.36
	if n.Env == "aligned" || n.Env == "align" || n.Env == "align*" {
		colGap = cellCtx.fontSize * 0.30
	} else if n.Env == "cases" || n.Env == "rcases" {
		colGap = cellCtx.fontSize * 0.95
	} else if n.Env == "smallmatrix" {
		colGap = cellCtx.fontSize * 0.50
		rowGap = cellCtx.fontSize * 0.22
	}

	var totalW float32
	for j, w := range colW {
		totalW += w
		if j+1 < maxCols {
			totalW += colGap
		}
	}

	var totalH float32
	for i := 0; i < numRows; i++ {
		totalH += rowAsc[i] + rowDesc[i]
		if i+1 < numRows {
			totalH += rowGap
		}
	}

	// Center matrix vertically around math axis.
	axis := c.axisHeight()
	topY := -axis - totalH/2

	body := &MathBox{
		Kind:    BoxGroup,
		Width:   totalW,
		Ascent:  -topY,
		Descent: max(0, totalH+topY),
	}

	curY := topY
	for i := 0; i < numRows; i++ {
		baselineY := curY + rowAsc[i]
		curX := float32(0)
		for j := 0; j < maxCols; j++ {
			cell := grid[i][j]
			var cx float32
			switch n.Env {
			case "cases", "rcases":
				cx = curX // left-aligned
			case "aligned", "align", "align*":
				if j%2 == 0 {
					cx = curX + (colW[j] - cell.Width) // right-align LHS
				} else {
					cx = curX // left-align RHS
				}
			default:
				cx = curX + (colW[j]-cell.Width)/2 // center-align matrix cells
			}
			body.Children = append(body.Children, PlacedBox{X: cx, Y: baselineY, Box: cell})
			curX += colW[j] + colGap
		}
		curY += rowAsc[i] + rowDesc[i] + rowGap
	}

	var leftDelim, rightDelim string
	switch n.Env {
	case "pmatrix":
		leftDelim, rightDelim = "(", ")"
	case "bmatrix":
		leftDelim, rightDelim = "[", "]"
	case "Bmatrix":
		leftDelim, rightDelim = "{", "}"
	case "vmatrix":
		leftDelim, rightDelim = "|", "|"
	case "Vmatrix":
		leftDelim, rightDelim = "‖", "‖"
	case "cases":
		leftDelim, rightDelim = "{", "."
	case "rcases":
		leftDelim, rightDelim = ".", "}"
	default:
		return body
	}

	left := c.makeScaledDelim(leftDelim, body.Ascent, body.Descent)
	right := c.makeScaledDelim(rightDelim, body.Ascent, body.Descent)
	gap := c.fontSize * 0.14
	wrapped := &MathBox{Kind: BoxGroup}
	var x float32
	if left != nil {
		wrapped.Children = append(wrapped.Children, PlacedBox{X: x, Y: 0, Box: left})
		x += left.Width + gap
		wrapped.Ascent = max(wrapped.Ascent, left.Ascent)
		wrapped.Descent = max(wrapped.Descent, left.Descent)
	}
	wrapped.Children = append(wrapped.Children, PlacedBox{X: x, Y: 0, Box: body})
	x += body.Width
	wrapped.Ascent = max(wrapped.Ascent, body.Ascent)
	wrapped.Descent = max(wrapped.Descent, body.Descent)
	if right != nil {
		x += gap
		wrapped.Children = append(wrapped.Children, PlacedBox{X: x, Y: 0, Box: right})
		x += right.Width
		wrapped.Ascent = max(wrapped.Ascent, right.Ascent)
		wrapped.Descent = max(wrapped.Descent, right.Descent)
	}
	wrapped.Width = x
	return wrapped
}

func (c mathLayoutCtx) layoutAccent(n *MathNode) *MathBox {
	body := c.layoutNode(n.Body)
	stroke := max(1.0, c.fontSize*0.062)
	gap := max(1.5, c.fontSize*0.12)
	accentW := max(body.Width, c.fontSize*0.42)
	accentH := max(3.5, c.fontSize*0.24)
	if n.Accent == "bar" || n.Accent == "overline" || n.Accent == "underline" {
		accentH = stroke * 1.4
	} else if n.Accent == "overbrace" || n.Accent == "underbrace" {
		accentH = max(5.0, c.fontSize*0.32)
	}

	accentBox := &MathBox{
		Kind:         BoxAccent,
		Width:        accentW,
		Ascent:       accentH,
		Descent:      0,
		AccentKind:   n.Accent,
		AccentStroke: stroke,
	}

	totalW := max(body.Width, accentW)
	out := &MathBox{
		Kind:    BoxGroup,
		Width:   totalW,
		Ascent:  body.Ascent,
		Descent: body.Descent,
	}
	out.Children = append(out.Children, PlacedBox{X: (totalW - body.Width) / 2, Y: 0, Box: body})

	isUnder := n.Accent == "underline" || n.Accent == "underbrace"
	if isUnder {
		ay := body.Descent + gap + accentH
		out.Children = append(out.Children, PlacedBox{X: (totalW - accentW) / 2, Y: ay, Box: accentBox})
		out.Descent = ay + stroke
	} else {
		ay := -(body.Ascent + gap)
		out.Children = append(out.Children, PlacedBox{X: (totalW - accentW) / 2, Y: ay, Box: accentBox})
		out.Ascent = -ay + accentH + stroke
	}
	return out
}

// Unused helper guard if strings is needed elsewhere in file.
var _ = strings.TrimSpace
var _ = math.Abs

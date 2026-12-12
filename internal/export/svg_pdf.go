package export

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// svgNode represents either an XML child element or character data inside an SVG tree.
type svgNode struct {
	elem *svgElem
	text string
}

type svgElem struct {
	Name     string
	Attrs    map[string]string
	Children []svgNode
}

// svgMatrix is a 2D affine transform in SVG space:
// x' = a*x + c*y + tx
// y' = b*x + d*y + ty
type svgMatrix struct {
	a, b, c, d, tx, ty float64
}

func svgIdentityMatrix() svgMatrix {
	return svgMatrix{a: 1, d: 1}
}

func (m svgMatrix) mul(n svgMatrix) svgMatrix {
	return svgMatrix{
		a:  m.a*n.a + m.c*n.b,
		b:  m.b*n.a + m.d*n.b,
		c:  m.a*n.c + m.c*n.d,
		d:  m.b*n.c + m.d*n.d,
		tx: m.a*n.tx + m.c*n.ty + m.tx,
		ty: m.b*n.tx + m.d*n.ty + m.ty,
	}
}

func (m svgMatrix) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.tx, m.b*x + m.d*y + m.ty
}

func (m svgMatrix) uniformScale() float64 {
	s := math.Sqrt((m.a*m.a + m.b*m.b + m.c*m.c + m.d*m.d) * 0.5)
	if s <= 0 || math.IsNaN(s) || math.IsInf(s, 0) {
		return 1
	}
	return s
}

func (m svgMatrix) isAxisAligned() bool {
	return math.Abs(m.b) < 1e-6 && math.Abs(m.c) < 1e-6 && m.a > 0 && m.d > 0
}

type svgStyle struct {
	hasFill          bool
	fill             pdfRGB
	fillOpacity      float64
	hasStroke        bool
	stroke           pdfRGB
	strokeOpacity    float64
	strokeWidth      float64
	dashArray        []float64
	lineCap          int
	lineJoin         int
	opacity          float64
	fontFamily       string
	fontSize         float64
	fontWeight       int
	fontItalic       bool
	textAnchor       string
	dominantBaseline string
	displayNone      bool
}

type svgPDFContext struct {
	eng     *pdfLayoutEngine
	bgColor pdfRGB
	minX    float64
	minY    float64
	originX float64
	topY    float64
	scale   float64
	emitted int
}

func (c *svgPDFContext) mapPoint(m svgMatrix, lx, ly float64) (float64, float64) {
	sx, sy := m.apply(lx, ly)
	px := c.originX + (sx-c.minX)*c.scale
	py := c.topY - (sy-c.minY)*c.scale
	return px, py
}

// drawSVGBlock parses a clean <svg> document and emits native PDF vector graphics operators
// (`q ... Q`, `rg`, `RG`, `w`, `d`, `re`, `m`, `l`, `c`, `h`, `f`, `S`, `B`, `BT ... ET`)
// scaled cleanly into `[x, x+availW]` and bounded vertically by `maxH`.
func (e *pdfLayoutEngine) drawSVGBlock(svgSrc string, x, availW, maxH, baseScale float64, bg pdfRGB) bool {
	root, ok := parseSVGDocument(svgSrc)
	if !ok || root == nil {
		return false
	}

	minX, minY, vbW, vbH := resolveSVGViewBox(root)
	if vbW <= 0 || vbH <= 0 || math.IsNaN(vbW) || math.IsNaN(vbH) {
		return false
	}
	if availW < 48 {
		availW = 48
	}
	if baseScale <= 0 {
		baseScale = 0.85
	}

	maxPageContentH := pdfPageHeight - pdfMarginTop - pdfMarginBottom - 24
	if maxH <= 0 || maxH > maxPageContentH {
		maxH = maxPageContentH
	}

	scale := baseScale
	if vbW*scale > availW {
		scale = availW / vbW
	}
	if vbH*scale > maxH {
		scale = maxH / vbH
	}
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return false
	}

	dispW := vbW * scale
	dispH := vbH * scale

	e.ensureSpace(dispH + 12)
	originX := x + (availW-dispW)*0.5
	topY := e.curY - 2

	sctx := &svgPDFContext{
		eng:     e,
		bgColor: bg,
		minX:    minX,
		minY:    minY,
		originX: originX,
		topY:    topY,
		scale:   scale,
	}

	initStyle := svgStyle{
		hasFill:       true,
		fill:          e.pal.fg,
		fillOpacity:   1.0,
		hasStroke:     false,
		stroke:        e.pal.fg,
		strokeOpacity: 1.0,
		strokeWidth:   1.0,
		opacity:       1.0,
		fontSize:      13.0,
		fontWeight:    400,
		textAnchor:    "start",
	}

	rootStyle := sctx.deriveStyle(initStyle, root.Attrs)
	if rootStyle.displayNone {
		return false
	}

	// Optional clipping rectangle to SVG viewport bounds so oversized paths never bleed outside margins.
	var savedBuf bytes.Buffer
	origPage := e.curPage
	e.curPage = &savedBuf

	fmt.Fprintf(e.curPage, "q %.2f %.2f %.2f %.2f re W n\n",
		originX-4, topY-dispH-4, dispW+8, dispH+8)
	sctx.renderChildren(root.Children, svgIdentityMatrix(), rootStyle)
	e.curPage.WriteString("Q\n")

	e.curPage = origPage
	if sctx.emitted == 0 {
		return false
	}

	e.curPage.Write(savedBuf.Bytes())
	e.curY = topY - dispH - 8
	return true
}

func parseSVGDocument(raw string) (*svgElem, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	lower := strings.ToLower(trimmed)
	idx := strings.Index(lower, "<svg")
	if idx < 0 {
		return nil, false
	}
	trimmed = trimmed[idx:]

	dec := xml.NewDecoder(strings.NewReader(trimmed))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity

	var stack []*svgElem
	var root *svgElem

	for {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			// If root <svg> already closed cleanly, ignore trailing content.
			if root != nil && len(stack) == 0 {
				break
			}
			return nil, false
		}

		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(strings.TrimSpace(t.Name.Local))
			attrs := make(map[string]string, len(t.Attr))
			for _, a := range t.Attr {
				k := strings.ToLower(strings.TrimSpace(a.Name.Local))
				if a.Name.Space != "" && strings.HasSuffix(strings.ToLower(a.Name.Space), "xml") && k == "space" {
					k = "xml:space"
				}
				attrs[k] = a.Value
			}
			el := &svgElem{
				Name:  name,
				Attrs: attrs,
			}
			if len(stack) == 0 {
				if name != "svg" {
					continue
				}
				root = el
			} else {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, svgNode{elem: el})
			}
			stack = append(stack, el)

		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
				if len(stack) == 0 && root != nil {
					return root, true
				}
			}

		case xml.CharData:
			if len(stack) > 0 {
				txt := string(t)
				if txt != "" {
					parent := stack[len(stack)-1]
					parent.Children = append(parent.Children, svgNode{text: txt})
				}
			}
		}
	}

	return root, root != nil
}

func resolveSVGViewBox(root *svgElem) (minX, minY, w, h float64) {
	if vb, ok := root.Attrs["viewbox"]; ok && strings.TrimSpace(vb) != "" {
		nums := parseSVGFloatList(vb)
		if len(nums) >= 4 && nums[2] > 0 && nums[3] > 0 {
			return nums[0], nums[1], nums[2], nums[3]
		}
	}
	w = parseSVGLength(root.Attrs["width"], 0)
	h = parseSVGLength(root.Attrs["height"], 0)
	if w <= 0 {
		w = 400
	}
	if h <= 0 {
		h = 200
	}
	return 0, 0, w, h
}

func parseSVGLength(raw string, def float64) float64 {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" || strings.HasSuffix(s, "%") {
		return def
	}
	for _, unit := range []string{"px", "pt", "em", "rem", "cm", "mm", "in"} {
		if strings.HasSuffix(s, unit) {
			s = strings.TrimSpace(s[:len(s)-len(unit)])
			if v, err := strconv.ParseFloat(s, 64); err == nil {
				switch unit {
				case "pt":
					return v * (96.0 / 72.0)
				case "in":
					return v * 96.0
				case "cm":
					return v * (96.0 / 2.54)
				case "mm":
					return v * (96.0 / 25.4)
				case "em", "rem":
					return v * 16.0
				default:
					return v
				}
			}
			return def
		}
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	return def
}

func parseSVGFloatList(raw string) []float64 {
	var out []float64
	i := 0
	n := len(raw)
	for i < n {
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r' || raw[i] == ',') {
			i++
		}
		if i >= n {
			break
		}
		tok, next := scanSVGNumber(raw, i)
		if next == i {
			i++
			continue
		}
		if v, err := strconv.ParseFloat(tok, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			out = append(out, v)
		}
		i = next
	}
	return out
}

func scanSVGNumber(s string, start int) (string, int) {
	i := start
	n := len(s)
	if i < n && (s[i] == '+' || s[i] == '-') {
		i++
	}
	hasDigits := false
	for i < n && s[i] >= '0' && s[i] <= '9' {
		i++
		hasDigits = true
	}
	if i < n && s[i] == '.' {
		i++
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
			hasDigits = true
		}
	}
	if !hasDigits {
		return "", start
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		expPos := i + 1
		if expPos < n && (s[expPos] == '+' || s[expPos] == '-') {
			expPos++
		}
		expDigits := false
		for expPos < n && s[expPos] >= '0' && s[expPos] <= '9' {
			expPos++
			expDigits = true
		}
		if expDigits {
			i = expPos
		}
	}
	return s[start:i], i
}

func parseSVGTransform(raw string) svgMatrix {
	res := svgIdentityMatrix()
	s := strings.TrimSpace(raw)
	for s != "" {
		openIdx := strings.IndexByte(s, '(')
		closeIdx := strings.IndexByte(s, ')')
		if openIdx <= 0 || closeIdx < openIdx {
			break
		}
		fn := strings.ToLower(strings.TrimSpace(strings.TrimLeft(s[:openIdx], ", \t\r\n")))
		args := parseSVGFloatList(s[openIdx+1 : closeIdx])
		s = strings.TrimSpace(s[closeIdx+1:])

		switch fn {
		case "translate":
			if len(args) >= 1 {
				tx := args[0]
				ty := 0.0
				if len(args) >= 2 {
					ty = args[1]
				}
				res = res.mul(svgMatrix{a: 1, d: 1, tx: tx, ty: ty})
			}
		case "scale":
			if len(args) >= 1 {
				sx := args[0]
				sy := sx
				if len(args) >= 2 {
					sy = args[1]
				}
				res = res.mul(svgMatrix{a: sx, d: sy})
			}
		case "rotate":
			if len(args) >= 1 {
				rad := args[0] * math.Pi / 180.0
				cs, sn := math.Cos(rad), math.Sin(rad)
				rot := svgMatrix{a: cs, b: sn, c: -sn, d: cs}
				if len(args) >= 3 {
					cx, cy := args[1], args[2]
					res = res.mul(svgMatrix{a: 1, d: 1, tx: cx, ty: cy}).mul(rot).mul(svgMatrix{a: 1, d: 1, tx: -cx, ty: -cy})
				} else {
					res = res.mul(rot)
				}
			}
		case "skewx":
			if len(args) >= 1 {
				res = res.mul(svgMatrix{a: 1, c: math.Tan(args[0] * math.Pi / 180.0), d: 1})
			}
		case "skewy":
			if len(args) >= 1 {
				res = res.mul(svgMatrix{a: 1, b: math.Tan(args[0] * math.Pi / 180.0), d: 1})
			}
		case "matrix":
			if len(args) >= 6 {
				res = res.mul(svgMatrix{
					a:  args[0],
					b:  args[1],
					c:  args[2],
					d:  args[3],
					tx: args[4],
					ty: args[5],
				})
			}
		}
	}
	return res
}

func (c *svgPDFContext) deriveStyle(parent svgStyle, attrs map[string]string) svgStyle {
	st := parent
	st.displayNone = false
	if len(attrs) == 0 {
		return st
	}

	merged := make(map[string]string, len(attrs)+4)
	for k, v := range attrs {
		if k != "style" {
			merged[k] = v
		}
	}
	if inline, ok := attrs["style"]; ok && inline != "" {
		for _, decl := range strings.Split(inline, ";") {
			colon := strings.IndexByte(decl, ':')
			if colon <= 0 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(decl[:colon]))
			v := strings.TrimSpace(decl[colon+1:])
			v = strings.TrimSpace(strings.TrimSuffix(v, "!important"))
			if k != "" && v != "" {
				merged[k] = v
			}
		}
	}

	if disp, ok := merged["display"]; ok && strings.EqualFold(strings.TrimSpace(disp), "none") {
		st.displayNone = true
		return st
	}
	if vis, ok := merged["visibility"]; ok && strings.EqualFold(strings.TrimSpace(vis), "hidden") {
		st.displayNone = true
		return st
	}

	if opStr, ok := merged["opacity"]; ok {
		if op, err := strconv.ParseFloat(strings.TrimSpace(opStr), 64); err == nil {
			st.opacity = parent.opacity * clampFloat64(op, 0, 1)
		}
	}
	if fopStr, ok := merged["fill-opacity"]; ok {
		if fop, err := strconv.ParseFloat(strings.TrimSpace(fopStr), 64); err == nil {
			st.fillOpacity = clampFloat64(fop, 0, 1)
		}
	}
	if sopStr, ok := merged["stroke-opacity"]; ok {
		if sop, err := strconv.ParseFloat(strings.TrimSpace(sopStr), 64); err == nil {
			st.strokeOpacity = clampFloat64(sop, 0, 1)
		}
	}

	if fillStr, ok := merged["fill"]; ok {
		col, alpha, isNone, valid := c.parseColor(fillStr, st.fill)
		if isNone {
			st.hasFill = false
		} else if valid {
			st.hasFill = true
			st.fill = col
			if alpha < 1.0 {
				st.fillOpacity *= alpha
			}
		}
	}

	if strokeStr, ok := merged["stroke"]; ok {
		col, alpha, isNone, valid := c.parseColor(strokeStr, st.fill)
		if isNone {
			st.hasStroke = false
		} else if valid {
			st.hasStroke = true
			st.stroke = col
			if alpha < 1.0 {
				st.strokeOpacity *= alpha
			}
		}
	}

	if swStr, ok := merged["stroke-width"]; ok {
		sw := parseSVGLength(swStr, st.strokeWidth)
		if sw <= 0 {
			st.hasStroke = false
			st.strokeWidth = 0
		} else {
			st.strokeWidth = sw
		}
	}

	if daStr, ok := merged["stroke-dasharray"]; ok {
		trimmed := strings.ToLower(strings.TrimSpace(daStr))
		if trimmed == "" || trimmed == "none" {
			st.dashArray = nil
		} else {
			vals := parseSVGFloatList(trimmed)
			var clean []float64
			for _, v := range vals {
				if v > 0 {
					clean = append(clean, v)
				}
			}
			st.dashArray = clean
		}
	}

	if lcStr, ok := merged["stroke-linecap"]; ok {
		switch strings.ToLower(strings.TrimSpace(lcStr)) {
		case "round":
			st.lineCap = 1
		case "square":
			st.lineCap = 2
		default:
			st.lineCap = 0
		}
	}

	if ljStr, ok := merged["stroke-linejoin"]; ok {
		switch strings.ToLower(strings.TrimSpace(ljStr)) {
		case "round":
			st.lineJoin = 1
		case "bevel":
			st.lineJoin = 2
		default:
			st.lineJoin = 0
		}
	}

	if ff, ok := merged["font-family"]; ok && strings.TrimSpace(ff) != "" {
		st.fontFamily = strings.TrimSpace(ff)
	}
	if fsStr, ok := merged["font-size"]; ok {
		if fs := parseSVGLength(fsStr, st.fontSize); fs > 0 {
			st.fontSize = fs
		}
	}
	if fwStr, ok := merged["font-weight"]; ok {
		switch strings.ToLower(strings.TrimSpace(fwStr)) {
		case "bold", "bolder":
			st.fontWeight = 700
		case "normal", "lighter":
			st.fontWeight = 400
		default:
			if w, err := strconv.Atoi(strings.TrimSpace(fwStr)); err == nil && w > 0 {
				st.fontWeight = w
			}
		}
	}
	if fstStr, ok := merged["font-style"]; ok {
		low := strings.ToLower(strings.TrimSpace(fstStr))
		st.fontItalic = low == "italic" || low == "oblique"
	}
	if taStr, ok := merged["text-anchor"]; ok {
		switch strings.ToLower(strings.TrimSpace(taStr)) {
		case "middle", "end", "start":
			st.textAnchor = strings.ToLower(strings.TrimSpace(taStr))
		}
	}
	if dbStr, ok := merged["dominant-baseline"]; ok {
		st.dominantBaseline = strings.ToLower(strings.TrimSpace(dbStr))
	} else if abStr, ok := merged["alignment-baseline"]; ok {
		st.dominantBaseline = strings.ToLower(strings.TrimSpace(abStr))
	}

	return st
}

func (c *svgPDFContext) parseColor(raw string, current pdfRGB) (col pdfRGB, alpha float64, isNone bool, ok bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return pdfRGB{}, 1, false, false
	}
	if s == "none" || s == "transparent" {
		return pdfRGB{}, 0, true, true
	}
	if s == "currentcolor" || s == "inherit" {
		return current, 1, false, true
	}
	if strings.HasPrefix(s, "url(") {
		// Gradient/pattern ref fallback: use soft accent tint so shapes remain visible.
		return c.eng.pal.accent, 0.25, false, true
	}
	if strings.HasPrefix(s, "var(") {
		inner := strings.TrimSuffix(strings.TrimPrefix(s, "var("), ")")
		parts := strings.SplitN(inner, ",", 2)
		token := strings.TrimSpace(parts[0])
		switch token {
		case "--mote-fg", "--mote-text":
			return c.eng.pal.fg, 1, false, true
		case "--mote-muted":
			return c.eng.pal.muted, 1, false, true
		case "--mote-accent", "--mote-link":
			return c.eng.pal.accent, 1, false, true
		case "--mote-card":
			return c.eng.pal.card, 1, false, true
		case "--mote-border":
			return c.eng.pal.border, 1, false, true
		case "--mote-bg", "--mote-page-bg":
			return c.eng.pal.bg, 1, false, true
		}
		if len(parts) == 2 {
			return c.parseColor(parts[1], current)
		}
		return c.eng.pal.fg, 1, false, true
	}

	if strings.HasPrefix(s, "#") {
		hexStr := s[1:]
		switch len(hexStr) {
		case 3:
			r, e1 := strconv.ParseUint(strings.Repeat(hexStr[0:1], 2), 16, 8)
			g, e2 := strconv.ParseUint(strings.Repeat(hexStr[1:2], 2), 16, 8)
			b, e3 := strconv.ParseUint(strings.Repeat(hexStr[2:3], 2), 16, 8)
			if e1 == nil && e2 == nil && e3 == nil {
				return pdfRGB{float64(r) / 255.0, float64(g) / 255.0, float64(b) / 255.0}, 1, false, true
			}
		case 4:
			r, e1 := strconv.ParseUint(strings.Repeat(hexStr[0:1], 2), 16, 8)
			g, e2 := strconv.ParseUint(strings.Repeat(hexStr[1:2], 2), 16, 8)
			b, e3 := strconv.ParseUint(strings.Repeat(hexStr[2:3], 2), 16, 8)
			a, e4 := strconv.ParseUint(strings.Repeat(hexStr[3:4], 2), 16, 8)
			if e1 == nil && e2 == nil && e3 == nil && e4 == nil {
				if a == 0 {
					return pdfRGB{}, 0, true, true
				}
				return pdfRGB{float64(r) / 255.0, float64(g) / 255.0, float64(b) / 255.0}, float64(a) / 255.0, false, true
			}
		case 6:
			r, e1 := strconv.ParseUint(hexStr[0:2], 16, 8)
			g, e2 := strconv.ParseUint(hexStr[2:4], 16, 8)
			b, e3 := strconv.ParseUint(hexStr[4:6], 16, 8)
			if e1 == nil && e2 == nil && e3 == nil {
				return pdfRGB{float64(r) / 255.0, float64(g) / 255.0, float64(b) / 255.0}, 1, false, true
			}
		case 8:
			r, e1 := strconv.ParseUint(hexStr[0:2], 16, 8)
			g, e2 := strconv.ParseUint(hexStr[2:4], 16, 8)
			b, e3 := strconv.ParseUint(hexStr[4:6], 16, 8)
			a, e4 := strconv.ParseUint(hexStr[6:8], 16, 8)
			if e1 == nil && e2 == nil && e3 == nil && e4 == nil {
				if a == 0 {
					return pdfRGB{}, 0, true, true
				}
				return pdfRGB{float64(r) / 255.0, float64(g) / 255.0, float64(b) / 255.0}, float64(a) / 255.0, false, true
			}
		}
	}

	if (strings.HasPrefix(s, "rgb(") || strings.HasPrefix(s, "rgba(")) && strings.HasSuffix(s, ")") {
		open := strings.IndexByte(s, '(')
		inner := s[open+1 : len(s)-1]
		inner = strings.ReplaceAll(inner, "/", ",")
		parts := strings.FieldsFunc(inner, func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		})
		if len(parts) >= 3 {
			parseComp := func(p string) float64 {
				p = strings.TrimSpace(p)
				if strings.HasSuffix(p, "%") {
					v, _ := strconv.ParseFloat(strings.TrimSuffix(p, "%"), 64)
					return clampFloat64(v/100.0, 0, 1)
				}
				v, _ := strconv.ParseFloat(p, 64)
				return clampFloat64(v/255.0, 0, 1)
			}
			a := 1.0
			if len(parts) >= 4 {
				ap := strings.TrimSpace(parts[3])
				if strings.HasSuffix(ap, "%") {
					v, _ := strconv.ParseFloat(strings.TrimSuffix(ap, "%"), 64)
					a = clampFloat64(v/100.0, 0, 1)
				} else if v, err := strconv.ParseFloat(ap, 64); err == nil {
					a = clampFloat64(v, 0, 1)
				}
			}
			if a <= 0 {
				return pdfRGB{}, 0, true, true
			}
			return pdfRGB{parseComp(parts[0]), parseComp(parts[1]), parseComp(parts[2])}, a, false, true
		}
	}

	if named, found := svgNamedColors[s]; found {
		return named, 1, false, true
	}
	return pdfRGB{}, 1, false, false
}

var svgNamedColors = map[string]pdfRGB{
	"black":      {0, 0, 0},
	"white":      {1, 1, 1},
	"red":        {0.937, 0.267, 0.267},
	"green":      {0.063, 0.725, 0.506},
	"blue":       {0.227, 0.522, 0.969},
	"yellow":     {0.961, 0.620, 0.043},
	"orange":     {0.976, 0.451, 0.086},
	"purple":     {0.545, 0.361, 0.965},
	"violet":     {0.545, 0.361, 0.965},
	"indigo":     {0.388, 0.400, 0.945},
	"teal":       {0.078, 0.722, 0.651},
	"cyan":       {0.024, 0.714, 0.831},
	"pink":       {0.925, 0.282, 0.600},
	"gray":       {0.5, 0.5, 0.5},
	"grey":       {0.5, 0.5, 0.5},
	"darkgray":   {0.35, 0.38, 0.44},
	"darkgrey":   {0.35, 0.38, 0.44},
	"lightgray":  {0.82, 0.84, 0.88},
	"lightgrey":  {0.82, 0.84, 0.88},
	"silver":     {0.75, 0.75, 0.75},
	"navy":       {0.11, 0.23, 0.54},
	"gold":       {0.96, 0.75, 0.14},
	"coral":      {0.98, 0.45, 0.35},
	"dodgerblue": {0.118, 0.565, 1.0},
	"steelblue":  {0.275, 0.510, 0.706},
}

func blendPDFColor(src, bg pdfRGB, alpha float64) pdfRGB {
	if alpha >= 0.999 {
		return src
	}
	if alpha <= 0 {
		return bg
	}
	inv := 1.0 - alpha
	return pdfRGB{
		r: clampFloat64(src.r*alpha+bg.r*inv, 0, 1),
		g: clampFloat64(src.g*alpha+bg.g*inv, 0, 1),
		b: clampFloat64(src.b*alpha+bg.b*inv, 0, 1),
	}
}

func (c *svgPDFContext) effectivePaint(st svgStyle, allowFill bool) (hasFill bool, fillCol pdfRGB, hasStroke bool, strokeCol pdfRGB) {
	if allowFill && st.hasFill {
		fa := st.opacity * st.fillOpacity
		if fa > 0.005 {
			hasFill = true
			fillCol = blendPDFColor(st.fill, c.bgColor, fa)
		}
	}
	if st.hasStroke && st.strokeWidth > 0 {
		sa := st.opacity * st.strokeOpacity
		if sa > 0.005 {
			hasStroke = true
			strokeCol = blendPDFColor(st.stroke, c.bgColor, sa)
		}
	}
	return
}

func (c *svgPDFContext) emitPaintedShape(pathOps string, m svgMatrix, st svgStyle, allowFill bool) {
	if strings.TrimSpace(pathOps) == "" {
		return
	}
	hasFill, fillCol, hasStroke, strokeCol := c.effectivePaint(st, allowFill)
	if !hasFill && !hasStroke {
		return
	}

	buf := c.eng.curPage
	buf.WriteString("q ")
	if hasFill {
		fmt.Fprintf(buf, "%.3f %.3f %.3f rg ", fillCol.r, fillCol.g, fillCol.b)
	}
	if hasStroke {
		sw := max(0.25, st.strokeWidth*c.scale*m.uniformScale())
		fmt.Fprintf(buf, "%.3f %.3f %.3f RG %.2f w ", strokeCol.r, strokeCol.g, strokeCol.b, sw)
		if st.lineCap > 0 {
			fmt.Fprintf(buf, "%d J ", st.lineCap)
		}
		if st.lineJoin > 0 {
			fmt.Fprintf(buf, "%d j ", st.lineJoin)
		}
		if len(st.dashArray) > 0 {
			ds := c.scale * m.uniformScale()
			buf.WriteByte('[')
			for i, d := range st.dashArray {
				if i > 0 {
					buf.WriteByte(' ')
				}
				fmt.Fprintf(buf, "%.2f", max(0.4, d*ds))
			}
			buf.WriteString("] 0 d ")
		}
	}

	buf.WriteString(pathOps)
	switch {
	case hasFill && hasStroke:
		buf.WriteString(" B Q\n")
	case hasFill:
		buf.WriteString(" f Q\n")
	default:
		buf.WriteString(" S Q\n")
	}
	c.emitted++
}

func (c *svgPDFContext) renderChildren(nodes []svgNode, parentM svgMatrix, parentStyle svgStyle) {
	for _, nd := range nodes {
		if nd.elem != nil {
			c.renderElem(nd.elem, parentM, parentStyle)
		}
	}
}

func (c *svgPDFContext) renderElem(el *svgElem, parentM svgMatrix, parentStyle svgStyle) {
	if el == nil {
		return
	}
	switch el.Name {
	case "defs", "clippath", "mask", "marker", "style", "script", "title", "desc", "metadata", "lineargradient", "radialgradient", "filter", "pattern", "symbol":
		return
	}

	st := c.deriveStyle(parentStyle, el.Attrs)
	if st.displayNone || st.opacity <= 0.005 {
		return
	}

	m := parentM
	if tf, ok := el.Attrs["transform"]; ok && strings.TrimSpace(tf) != "" {
		m = parentM.mul(parseSVGTransform(tf))
	}

	switch el.Name {
	case "g", "svg", "a":
		c.renderChildren(el.Children, m, st)

	case "rect":
		c.renderRect(el, m, st)

	case "line":
		c.renderLine(el, m, st)

	case "polyline":
		c.renderPoly(el, m, st, false)

	case "polygon":
		c.renderPoly(el, m, st, true)

	case "circle":
		cx := parseSVGLength(el.Attrs["cx"], 0)
		cy := parseSVGLength(el.Attrs["cy"], 0)
		r := parseSVGLength(el.Attrs["r"], 0)
		if r > 0 {
			c.renderEllipseGeom(cx, cy, r, r, m, st)
		}

	case "ellipse":
		cx := parseSVGLength(el.Attrs["cx"], 0)
		cy := parseSVGLength(el.Attrs["cy"], 0)
		rx := parseSVGLength(el.Attrs["rx"], 0)
		ry := parseSVGLength(el.Attrs["ry"], 0)
		if rx > 0 && ry > 0 {
			c.renderEllipseGeom(cx, cy, rx, ry, m, st)
		}

	case "path":
		if d := strings.TrimSpace(el.Attrs["d"]); d != "" {
			if ops := c.convertSVGPathToPDF(d, m); ops != "" {
				c.emitPaintedShape(ops, m, st, true)
			}
		}

	case "text":
		c.renderTextElem(el, m, st)
	}
}

func (c *svgPDFContext) renderRect(el *svgElem, m svgMatrix, st svgStyle) {
	x := parseSVGLength(el.Attrs["x"], 0)
	y := parseSVGLength(el.Attrs["y"], 0)
	w := parseSVGLength(el.Attrs["width"], 0)
	h := parseSVGLength(el.Attrs["height"], 0)
	if w <= 0 || h <= 0 {
		return
	}
	rx := parseSVGLength(el.Attrs["rx"], 0)
	ry := parseSVGLength(el.Attrs["ry"], 0)
	if rx > 0 && ry <= 0 {
		ry = rx
	} else if ry > 0 && rx <= 0 {
		rx = ry
	}
	rx = clampFloat64(rx, 0, w*0.5)
	ry = clampFloat64(ry, 0, h*0.5)

	if rx <= 0.05 && ry <= 0.05 && m.isAxisAligned() {
		px0, py0 := c.mapPoint(m, x, y)
		px1, py1 := c.mapPoint(m, x+w, y+h)
		rx0 := min(px0, px1)
		ry0 := min(py0, py1)
		rw := math.Abs(px1 - px0)
		rh := math.Abs(py1 - py0)
		ops := fmt.Sprintf("%.2f %.2f %.2f %.2f re", rx0, ry0, rw, rh)
		c.emitPaintedShape(ops, m, st, true)
		return
	}

	if rx <= 0.05 && ry <= 0.05 {
		p0x, p0y := c.mapPoint(m, x, y)
		p1x, p1y := c.mapPoint(m, x+w, y)
		p2x, p2y := c.mapPoint(m, x+w, y+h)
		p3x, p3y := c.mapPoint(m, x, y+h)
		ops := fmt.Sprintf("%.2f %.2f m %.2f %.2f l %.2f %.2f l %.2f %.2f l h",
			p0x, p0y, p1x, p1y, p2x, p2y, p3x, p3y)
		c.emitPaintedShape(ops, m, st, true)
		return
	}

	const k = 0.55228475
	kx, ky := rx*k, ry*k
	var b strings.Builder
	moveTo := func(lx, ly float64) {
		px, py := c.mapPoint(m, lx, ly)
		fmt.Fprintf(&b, "%.2f %.2f m ", px, py)
	}
	lineTo := func(lx, ly float64) {
		px, py := c.mapPoint(m, lx, ly)
		fmt.Fprintf(&b, "%.2f %.2f l ", px, py)
	}
	cubicTo := func(c1x, c1y, c2x, c2y, ex, ey float64) {
		p1x, p1y := c.mapPoint(m, c1x, c1y)
		p2x, p2y := c.mapPoint(m, c2x, c2y)
		p3x, p3y := c.mapPoint(m, ex, ey)
		fmt.Fprintf(&b, "%.2f %.2f %.2f %.2f %.2f %.2f c ", p1x, p1y, p2x, p2y, p3x, p3y)
	}

	moveTo(x+rx, y)
	lineTo(x+w-rx, y)
	cubicTo(x+w-rx+kx, y, x+w, y+ry-ky, x+w, y+ry)
	lineTo(x+w, y+h-ry)
	cubicTo(x+w, y+h-ry+ky, x+w-rx+kx, y+h, x+w-rx, y+h)
	lineTo(x+rx, y+h)
	cubicTo(x+rx-kx, y+h, x, y+h-ry+ky, x, y+h-ry)
	lineTo(x, y+ry)
	cubicTo(x, y+ry-ky, x+rx-kx, y, x+rx, y)
	b.WriteString("h")
	c.emitPaintedShape(b.String(), m, st, true)
}

func (c *svgPDFContext) renderLine(el *svgElem, m svgMatrix, st svgStyle) {
	x1 := parseSVGLength(el.Attrs["x1"], 0)
	y1 := parseSVGLength(el.Attrs["y1"], 0)
	x2 := parseSVGLength(el.Attrs["x2"], 0)
	y2 := parseSVGLength(el.Attrs["y2"], 0)
	px1, py1 := c.mapPoint(m, x1, y1)
	px2, py2 := c.mapPoint(m, x2, y2)
	ops := fmt.Sprintf("%.2f %.2f m %.2f %.2f l", px1, py1, px2, py2)
	c.emitPaintedShape(ops, m, st, false)
}

func (c *svgPDFContext) renderPoly(el *svgElem, m svgMatrix, st svgStyle, closePath bool) {
	nums := parseSVGFloatList(el.Attrs["points"])
	if len(nums) < 4 {
		return
	}
	var b strings.Builder
	px0, py0 := c.mapPoint(m, nums[0], nums[1])
	fmt.Fprintf(&b, "%.2f %.2f m", px0, py0)
	for i := 2; i+1 < len(nums); i += 2 {
		px, py := c.mapPoint(m, nums[i], nums[i+1])
		fmt.Fprintf(&b, " %.2f %.2f l", px, py)
	}
	if closePath {
		b.WriteString(" h")
	}
	c.emitPaintedShape(b.String(), m, st, true)
}

func (c *svgPDFContext) renderEllipseGeom(cx, cy, rx, ry float64, m svgMatrix, st svgStyle) {
	const k = 0.55228475
	kx, ky := rx*k, ry*k
	var b strings.Builder
	p0x, p0y := c.mapPoint(m, cx+rx, cy)
	fmt.Fprintf(&b, "%.2f %.2f m ", p0x, p0y)

	quads := [4][6]float64{
		{cx + rx, cy + ky, cx + kx, cy + ry, cx, cy + ry},
		{cx - kx, cy + ry, cx - rx, cy + ky, cx - rx, cy},
		{cx - rx, cy - ky, cx - kx, cy - ry, cx, cy - ry},
		{cx + kx, cy - ry, cx + rx, cy - ky, cx + rx, cy},
	}
	for _, q := range quads {
		c1x, c1y := c.mapPoint(m, q[0], q[1])
		c2x, c2y := c.mapPoint(m, q[2], q[3])
		ex, ey := c.mapPoint(m, q[4], q[5])
		fmt.Fprintf(&b, "%.2f %.2f %.2f %.2f %.2f %.2f c ", c1x, c1y, c2x, c2y, ex, ey)
	}
	b.WriteString("h")
	c.emitPaintedShape(b.String(), m, st, true)
}

func (c *svgPDFContext) renderTextElem(el *svgElem, m svgMatrix, st svgStyle) {
	baseX := parseSVGLength(el.Attrs["x"], 0) + parseSVGLength(el.Attrs["dx"], 0)
	baseY := parseSVGLength(el.Attrs["y"], 0) + parseSVGLength(el.Attrs["dy"], 0)
	preserveSpace := el.Attrs["xml:space"] == "preserve"

	type textRun struct {
		text  string
		x, y  float64
		hasXY bool
		style svgStyle
	}
	var runs []textRun
	curX, curY := baseX, baseY

	var collectRuns func(nodes []svgNode, curSt svgStyle, pres bool)
	collectRuns = func(nodes []svgNode, curSt svgStyle, pres bool) {
		for _, nd := range nodes {
			if nd.elem == nil {
				txt := normalizeSVGTextRun(nd.text, pres)
				if txt != "" {
					runs = append(runs, textRun{
						text:  txt,
						x:     curX,
						y:     curY,
						hasXY: len(runs) == 0,
						style: curSt,
					})
				}
				continue
			}
			if nd.elem.Name != "tspan" && nd.elem.Name != "a" {
				continue
			}
			subSt := c.deriveStyle(curSt, nd.elem.Attrs)
			if subSt.displayNone {
				continue
			}
			subPres := pres || nd.elem.Attrs["xml:space"] == "preserve"
			hasPos := false
			if xv, ok := nd.elem.Attrs["x"]; ok && strings.TrimSpace(xv) != "" {
				curX = parseSVGLength(xv, curX)
				hasPos = true
			}
			if yv, ok := nd.elem.Attrs["y"]; ok && strings.TrimSpace(yv) != "" {
				curY = parseSVGLength(yv, curY)
				hasPos = true
			}
			if dxv, ok := nd.elem.Attrs["dx"]; ok && strings.TrimSpace(dxv) != "" {
				curX += parseSVGLength(dxv, 0)
				hasPos = true
			}
			if dyv, ok := nd.elem.Attrs["dy"]; ok && strings.TrimSpace(dyv) != "" {
				curY += parseSVGLength(dyv, 0)
				hasPos = true
			}
			startIdx := len(runs)
			collectRuns(nd.elem.Children, subSt, subPres)
			if hasPos && len(runs) > startIdx {
				runs[startIdx].hasXY = true
			}
		}
	}
	collectRuns(el.Children, st, preserveSpace)
	if len(runs) == 0 {
		return
	}

	// Merge contiguous inline runs without explicit repositioning so text-anchor="middle"/"end" centers the full line.
	type lineGroup struct {
		x, y float64
		runs []textRun
	}
	var groups []lineGroup
	for _, r := range runs {
		if len(groups) == 0 || r.hasXY {
			groups = append(groups, lineGroup{x: r.x, y: r.y, runs: []textRun{r}})
		} else {
			last := &groups[len(groups)-1]
			last.runs = append(last.runs, r)
		}
	}

	for _, grp := range groups {
		px, py := c.mapPoint(m, grp.x, grp.y)
		totalW := 0.0
		pStyles := make([]pdfTextStyle, len(grp.runs))
		for i, r := range grp.runs {
			ps := c.toPDFTextStyle(r.style, m)
			pStyles[i] = ps
			totalW += measurePDFStringWidth(r.text, ps)
		}

		anchor := grp.runs[0].style.textAnchor
		drawX := px
		switch anchor {
		case "middle":
			drawX = px - totalW*0.5
		case "end":
			drawX = px - totalW
		}

		drawY := py
		switch grp.runs[0].style.dominantBaseline {
		case "middle", "central":
			drawY -= pStyles[0].size * 0.34
		case "hanging", "text-before-edge":
			drawY -= pStyles[0].size * 0.78
		}

		for i, r := range grp.runs {
			if !r.style.hasFill || r.style.opacity*r.style.fillOpacity <= 0.005 {
				continue
			}
			c.eng.drawSingleLineText(r.text, drawX, drawY, pStyles[i])
			drawX += measurePDFStringWidth(r.text, pStyles[i])
			c.emitted++
		}
	}
}

func (c *svgPDFContext) toPDFTextStyle(st svgStyle, m svgMatrix) pdfTextStyle {
	slot := pdfFontRegular
	lowFam := strings.ToLower(st.fontFamily)
	switch {
	case strings.Contains(lowFam, "mono") || strings.Contains(lowFam, "courier") || strings.Contains(lowFam, "menlo") || strings.Contains(lowFam, "consolas"):
		slot = pdfFontMono
	case st.fontWeight >= 600:
		slot = pdfFontBold
	case st.fontItalic:
		slot = pdfFontItalic
	}

	sz := clampFloat64(st.fontSize*c.scale*m.uniformScale(), 4.5, 48.0)
	col := blendPDFColor(st.fill, c.bgColor, st.opacity*st.fillOpacity)
	return pdfTextStyle{
		font:       slot,
		size:       sz,
		lineHeight: sz * 1.25,
		color:      col,
	}
}

func normalizeSVGTextRun(s string, preserve bool) string {
	if s == "" {
		return ""
	}
	if preserve {
		return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s)
	}
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
		} else {
			b.WriteRune(r)
			inSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

// --- SVG <path d="..."> Parser & PDF Bezier Converter ---

type svgPathScanner struct {
	s string
	i int
}

func (p *svgPathScanner) skipSep() {
	for p.i < len(p.s) {
		ch := p.s[p.i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == ',' {
			p.i++
		} else {
			break
		}
	}
}

func (p *svgPathScanner) hasMore() bool {
	p.skipSep()
	return p.i < len(p.s)
}

func (p *svgPathScanner) peekCmd() (byte, bool) {
	p.skipSep()
	if p.i >= len(p.s) {
		return 0, false
	}
	ch := p.s[p.i]
	if isSVGPathCmd(ch) {
		return ch, true
	}
	return 0, false
}

func (p *svgPathScanner) nextNum() (float64, bool) {
	p.skipSep()
	if p.i >= len(p.s) {
		return 0, false
	}
	tok, next := scanSVGNumber(p.s, p.i)
	if next == p.i {
		return 0, false
	}
	p.i = next
	v, err := strconv.ParseFloat(tok, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func (p *svgPathScanner) nextFlag() (bool, bool) {
	p.skipSep()
	if p.i >= len(p.s) {
		return false, false
	}
	if p.s[p.i] == '0' {
		p.i++
		return false, true
	}
	if p.s[p.i] == '1' {
		p.i++
		return true, true
	}
	return false, false
}

func isSVGPathCmd(ch byte) bool {
	switch ch {
	case 'M', 'm', 'L', 'l', 'H', 'h', 'V', 'v', 'C', 'c', 'S', 's', 'Q', 'q', 'T', 't', 'A', 'a', 'Z', 'z':
		return true
	default:
		return false
	}
}

func (c *svgPDFContext) convertSVGPathToPDF(d string, m svgMatrix) string {
	sc := svgPathScanner{s: d}
	var out strings.Builder

	var (
		curX, curY     float64
		startX, startY float64
		lastCtrlX      float64
		lastCtrlY      float64
		prevCmd        byte
		hasMove        bool
		segCount       int
	)

	emitMove := func(x, y float64) {
		px, py := c.mapPoint(m, x, y)
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		fmt.Fprintf(&out, "%.2f %.2f m", px, py)
		curX, curY = x, y
		startX, startY = x, y
		hasMove = true
	}

	emitLine := func(x, y float64) {
		if !hasMove {
			emitMove(x, y)
			return
		}
		px, py := c.mapPoint(m, x, y)
		fmt.Fprintf(&out, " %.2f %.2f l", px, py)
		curX, curY = x, y
		segCount++
	}

	emitCubic := func(c1x, c1y, c2x, c2y, x, y float64) {
		if !hasMove {
			emitMove(curX, curY)
		}
		p1x, p1y := c.mapPoint(m, c1x, c1y)
		p2x, p2y := c.mapPoint(m, c2x, c2y)
		px, py := c.mapPoint(m, x, y)
		fmt.Fprintf(&out, " %.2f %.2f %.2f %.2f %.2f %.2f c", p1x, p1y, p2x, p2y, px, py)
		curX, curY = x, y
		lastCtrlX, lastCtrlY = c2x, c2y
		segCount++
	}

	emitQuad := func(qx, qy, x, y float64) {
		c1x := curX + (2.0/3.0)*(qx-curX)
		c1y := curY + (2.0/3.0)*(qy-curY)
		c2x := x + (2.0/3.0)*(qx-x)
		c2y := y + (2.0/3.0)*(qy-y)
		emitCubic(c1x, c1y, c2x, c2y, x, y)
		lastCtrlX, lastCtrlY = qx, qy
	}

	var cmd byte
	for sc.hasMore() {
		if nextC, ok := sc.peekCmd(); ok {
			cmd = nextC
			sc.i++
		} else if cmd == 0 {
			break
		}

		switch cmd {
		case 'M', 'm':
			x, ok1 := sc.nextNum()
			y, ok2 := sc.nextNum()
			if !ok1 || !ok2 {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 'm' {
				x += curX
				y += curY
			}
			emitMove(x, y)
			prevCmd = cmd
			if cmd == 'M' {
				cmd = 'L'
			} else {
				cmd = 'l'
			}

		case 'L', 'l':
			x, ok1 := sc.nextNum()
			y, ok2 := sc.nextNum()
			if !ok1 || !ok2 {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 'l' {
				x += curX
				y += curY
			}
			emitLine(x, y)
			prevCmd = cmd

		case 'H', 'h':
			x, ok := sc.nextNum()
			if !ok {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 'h' {
				x += curX
			}
			emitLine(x, curY)
			prevCmd = cmd

		case 'V', 'v':
			y, ok := sc.nextNum()
			if !ok {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 'v' {
				y += curY
			}
			emitLine(curX, y)
			prevCmd = cmd

		case 'C', 'c':
			c1x, ok1 := sc.nextNum()
			c1y, ok2 := sc.nextNum()
			c2x, ok3 := sc.nextNum()
			c2y, ok4 := sc.nextNum()
			x, ok5 := sc.nextNum()
			y, ok6 := sc.nextNum()
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 'c' {
				c1x += curX
				c1y += curY
				c2x += curX
				c2y += curY
				x += curX
				y += curY
			}
			emitCubic(c1x, c1y, c2x, c2y, x, y)
			prevCmd = cmd

		case 'S', 's':
			c2x, ok1 := sc.nextNum()
			c2y, ok2 := sc.nextNum()
			x, ok3 := sc.nextNum()
			y, ok4 := sc.nextNum()
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 's' {
				c2x += curX
				c2y += curY
				x += curX
				y += curY
			}
			c1x, c1y := curX, curY
			if prevCmd == 'C' || prevCmd == 'c' || prevCmd == 'S' || prevCmd == 's' {
				c1x = 2*curX - lastCtrlX
				c1y = 2*curY - lastCtrlY
			}
			emitCubic(c1x, c1y, c2x, c2y, x, y)
			prevCmd = cmd

		case 'Q', 'q':
			qx, ok1 := sc.nextNum()
			qy, ok2 := sc.nextNum()
			x, ok3 := sc.nextNum()
			y, ok4 := sc.nextNum()
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 'q' {
				qx += curX
				qy += curY
				x += curX
				y += curY
			}
			emitQuad(qx, qy, x, y)
			prevCmd = cmd

		case 'T', 't':
			x, ok1 := sc.nextNum()
			y, ok2 := sc.nextNum()
			if !ok1 || !ok2 {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 't' {
				x += curX
				y += curY
			}
			qx, qy := curX, curY
			if prevCmd == 'Q' || prevCmd == 'q' || prevCmd == 'T' || prevCmd == 't' {
				qx = 2*curX - lastCtrlX
				qy = 2*curY - lastCtrlY
			}
			emitQuad(qx, qy, x, y)
			prevCmd = cmd

		case 'A', 'a':
			rx, ok1 := sc.nextNum()
			ry, ok2 := sc.nextNum()
			rotDeg, ok3 := sc.nextNum()
			largeArc, ok4 := sc.nextFlag()
			sweep, ok5 := sc.nextFlag()
			x, ok6 := sc.nextNum()
			y, ok7 := sc.nextNum()
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
				return finalizePDFPath(out.String(), segCount)
			}
			if cmd == 'a' {
				x += curX
				y += curY
			}
			cubics := svgArcToCubics(curX, curY, rx, ry, rotDeg, largeArc, sweep, x, y)
			if len(cubics) == 0 {
				emitLine(x, y)
			} else {
				for _, cb := range cubics {
					emitCubic(cb[0], cb[1], cb[2], cb[3], cb[4], cb[5])
				}
			}
			prevCmd = cmd

		case 'Z', 'z':
			if hasMove {
				out.WriteString(" h")
				curX, curY = startX, startY
				segCount++
			}
			prevCmd = cmd
			cmd = 0
		}
	}

	return finalizePDFPath(out.String(), segCount)
}

func finalizePDFPath(ops string, segCount int) string {
	if segCount == 0 {
		return ""
	}
	return ops
}

// svgArcToCubics converts an SVG endpoint-parameterized elliptical arc (SVG 1.1 F.6.5/F.6.6)
// into 1..4 cubic Bezier segments `[c1x, c1y, c2x, c2y, x, y]`.
func svgArcToCubics(x1, y1, rx, ry, phiDeg float64, largeArc, sweep bool, x2, y2 float64) [][6]float64 {
	if (math.Abs(x1-x2) < 1e-7 && math.Abs(y1-y2) < 1e-7) || rx == 0 || ry == 0 {
		return nil
	}
	rx = math.Abs(rx)
	ry = math.Abs(ry)

	phi := phiDeg * math.Pi / 180.0
	cosPhi, sinPhi := math.Cos(phi), math.Sin(phi)

	dx2 := (x1 - x2) * 0.5
	dy2 := (y1 - y2) * 0.5
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2

	rxSq := rx * rx
	rySq := ry * ry
	x1pSq := x1p * x1p
	y1pSq := y1p * y1p

	lam := x1pSq/rxSq + y1pSq/rySq
	if lam > 1.0 {
		s := math.Sqrt(lam)
		rx *= s
		ry *= s
		rxSq = rx * rx
		rySq = ry * ry
	}

	num := rxSq*rySq - rxSq*y1pSq - rySq*x1pSq
	den := rxSq*y1pSq + rySq*x1pSq
	if den <= 0 {
		return nil
	}
	sq := math.Sqrt(max(0.0, num/den))
	if largeArc == sweep {
		sq = -sq
	}
	cxp := sq * (rx * y1p / ry)
	cyp := sq * (-ry * x1p / rx)

	cx := cosPhi*cxp - sinPhi*cyp + (x1+x2)*0.5
	cy := sinPhi*cxp + cosPhi*cyp + (y1+y2)*0.5

	vecAngle := func(ux, uy, vx, vy float64) float64 {
		dot := ux*vx + uy*vy
		lenProd := math.Hypot(ux, uy) * math.Hypot(vx, vy)
		if lenProd == 0 {
			return 0
		}
		ang := math.Acos(clampFloat64(dot/lenProd, -1, 1))
		if ux*vy-uy*vx < 0 {
			ang = -ang
		}
		return ang
	}

	ux := (x1p - cxp) / rx
	uy := (y1p - cyp) / ry
	vx := (-x1p - cxp) / rx
	vy := (-y1p - cyp) / ry

	theta1 := vecAngle(1, 0, ux, uy)
	dTheta := vecAngle(ux, uy, vx, vy)
	if !sweep && dTheta > 0 {
		dTheta -= 2 * math.Pi
	} else if sweep && dTheta < 0 {
		dTheta += 2 * math.Pi
	}

	segs := max(1, int(math.Ceil(math.Abs(dTheta)/(math.Pi*0.5))))
	step := dTheta / float64(segs)
	alpha := (4.0 / 3.0) * math.Tan(step*0.25)

	mapUnit := func(px, py float64) (float64, float64) {
		sx, sy := px*rx, py*ry
		return cosPhi*sx - sinPhi*sy + cx, sinPhi*sx + cosPhi*sy + cy
	}

	out := make([][6]float64, 0, segs)
	ang := theta1
	for i := 0; i < segs; i++ {
		nextAng := ang + step
		c0, s0 := math.Cos(ang), math.Sin(ang)
		c1, s1 := math.Cos(nextAng), math.Sin(nextAng)

		cp1x, cp1y := mapUnit(c0-alpha*s0, s0+alpha*c0)
		cp2x, cp2y := mapUnit(c1+alpha*s1, s1-alpha*c1)
		epx, epy := mapUnit(c1, s1)
		out = append(out, [6]float64{cp1x, cp1y, cp2x, cp2y, epx, epy})
		ang = nextAng
	}
	return out
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

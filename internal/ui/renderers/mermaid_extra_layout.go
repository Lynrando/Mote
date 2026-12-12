package renderers

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
)

// --- 5. ER Entity Table Node Measurement ---

func mermaidMonoFont(size float32, weight int) ui.Font {
	return ui.Font{
		Family: theme.MonoFamily(),
		Size:   size,
		Weight: weight,
	}
}

func measureEREntityNode(nd *MermaidNode) MermaidNodeLayout {
	nl := MermaidNodeLayout{Node: nd}
	titleFont := mermaidLabelFont(13, 600)
	typeFont := mermaidMonoFont(10.5, 500)
	nameFont := mermaidLabelFont(12, 500)
	badgeFont := mermaidLabelFont(9.5, 700)
	commFont := mermaidLabelFont(10.5, 400)

	titleW := measureSingleLineWidthCached(nd.Label, titleFont) + 32
	if len(nd.ERAttrs) == 0 {
		nl.HeaderH = 38
		nl.W = max(132, titleW)
		nl.H = nl.HeaderH
		return nl
	}

	nl.HeaderH = 34
	nl.ERRowH = 26

	var maxTypeW, maxNameW, maxKeysW, maxCommW float32
	for _, attr := range nd.ERAttrs {
		if tw := measureSingleLineWidthCached(attr.Type, typeFont); tw > maxTypeW {
			maxTypeW = tw
		}
		if nw := measureSingleLineWidthCached(attr.Name, nameFont); nw > maxNameW {
			maxNameW = nw
		}
		if len(attr.Keys) > 0 {
			var kw float32
			for idx, k := range attr.Keys {
				kw += max(22, measureSingleLineWidthCached(k, badgeFont)+10)
				if idx > 0 {
					kw += 4
				}
			}
			if kw > maxKeysW {
				maxKeysW = kw
			}
		}
		if attr.Comment != "" {
			if cw := measureSingleLineWidthCached(attr.Comment, commFont); cw > maxCommW {
				maxCommW = cw
			}
		}
	}

	nl.ERTypeW = max(34, maxTypeW)
	nl.ERNameW = max(36, maxNameW)
	nl.ERKeysW = maxKeysW
	nl.ERCommW = min(160, maxCommW)

	const padX float32 = 12
	const colGap float32 = 10
	rowW := padX + nl.ERTypeW + colGap + nl.ERNameW + padX
	if nl.ERKeysW > 0 {
		rowW += colGap + nl.ERKeysW
	}
	if nl.ERCommW > 0 {
		rowW += colGap + nl.ERCommW
	}

	nl.W = max(152, max(titleW, rowW))
	nl.FieldsH = float32(len(nd.ERAttrs))*nl.ERRowH + 8
	nl.H = nl.HeaderH + nl.FieldsH
	return nl
}

// --- 6. Mindmap Balanced Organic Tree Layout ---

// MindmapNodeLayout holds positioned geometry and branch hue metadata for a mindmap node.
type MindmapNodeLayout struct {
	Node      *MindmapNode
	X, Y      float32
	W, H      float32
	Lines     []string
	Depth     int
	BranchIdx int // -1 for root, >=0 for top-level branch hue family
	Side      int // 0 = root, +1 = right wing, -1 = left wing
}

// MindmapEdgeLayout holds a cubic Bezier branch curve between parent and child mindmap nodes.
type MindmapEdgeLayout struct {
	P0, C1, C2, P3 [2]float32
	Depth          int
	BranchIdx      int
}

type measuredMindmap struct {
	node      *MindmapNode
	w, h      float32
	lines     []string
	depth     int
	branchIdx int
	side      int
	subH      float32
	x, y      float32
	children  []*measuredMindmap
}

func mindmapNodeFont(depth int) ui.Font {
	switch depth {
	case 0:
		return mermaidLabelFont(14, 600)
	case 1:
		return mermaidLabelFont(12.5, 600)
	default:
		return mermaidLabelFont(12, 500)
	}
}

func measureMindmapTree(n *MindmapNode, depth, branchIdx, side int) *measuredMindmap {
	font := mindmapNodeFont(depth)
	lines, tw, th := measureMultilineText(n.Label, font, 3)
	if len(lines) == 0 {
		lines = []string{n.Label}
		tw, th = 40, font.Size*1.25
	}

	var w, h float32
	switch n.Shape {
	case ShapeCircle:
		diag := float32(math.Hypot(float64(tw), float64(th)))
		minD := float32(58)
		pad := float32(24)
		if depth == 0 {
			minD = 76
			pad = 30
		}
		d := max(minD, diag+pad)
		w, h = d, d
	case ShapeHexagon:
		w = max(96, tw+40)
		h = max(38, th+18)
	case ShapeCloud:
		w = max(106, tw+44)
		h = max(46, th+24)
	case ShapeStadium:
		w = max(92, tw+34)
		h = max(36, th+16)
	case ShapeRect, ShapeRound:
		w = max(84, tw+28)
		h = max(34, th+16)
		if depth == 0 {
			w = max(116, tw+36)
			h = max(44, th+20)
		}
	default: // ShapePlain
		if depth == 0 {
			w = max(112, tw+34)
			h = max(42, th+20)
		} else {
			w = max(72, tw+24)
			h = max(30, th+14)
		}
	}

	m := &measuredMindmap{
		node:      n,
		w:         w,
		h:         h,
		lines:     lines,
		depth:     depth,
		branchIdx: branchIdx,
		side:      side,
	}

	const vGap float32 = 14
	var childrenH float32
	for i, ch := range n.Children {
		cb := branchIdx
		if depth == 0 {
			cb = i
		}
		cm := measureMindmapTree(ch, depth+1, cb, side)
		m.children = append(m.children, cm)
		childrenH += cm.subH
		if i > 0 {
			childrenH += vGap
		}
	}
	m.subH = max(m.h, childrenH)
	return m
}

func propagateMindmapSide(m *measuredMindmap, side int) {
	m.side = side
	for _, ch := range m.children {
		propagateMindmapSide(ch, side)
	}
}

func positionMindmapSubtree(m *measuredMindmap, edgeX, topY, hGap, vGap float32) {
	if m.side >= 0 {
		m.x = edgeX
	} else {
		m.x = edgeX - m.w
	}

	if len(m.children) == 0 {
		m.y = topY + (m.subH-m.h)/2
		return
	}

	var totalChildSubH float32
	for i, ch := range m.children {
		totalChildSubH += ch.subH
		if i > 0 {
			totalChildSubH += vGap
		}
	}

	childStartY := topY + (m.subH-totalChildSubH)/2
	var nextEdgeX float32
	if m.side >= 0 {
		nextEdgeX = m.x + m.w + hGap
	} else {
		nextEdgeX = m.x - hGap
	}

	curY := childStartY
	for _, ch := range m.children {
		positionMindmapSubtree(ch, nextEdgeX, curY, hGap, vGap)
		curY += ch.subH + vGap
	}

	// Center parent vertically between first and last child centers.
	firstCY := m.children[0].y + m.children[0].h/2
	lastCY := m.children[len(m.children)-1].y + m.children[len(m.children)-1].h/2
	m.y = (firstCY+lastCY)/2 - m.h/2
}

func layoutMindmapDiagram(diag *MermaidDiagram) *MermaidLayout {
	layout := &MermaidLayout{Diagram: diag}
	if diag.MindmapRoot == nil {
		layout.Width, layout.Height = 320, 80
		return layout
	}

	rootM := measureMindmapTree(diag.MindmapRoot, 0, -1, 0)

	// Partition top-level branches into balanced Right (+1) and Left (-1) wings.
	var rightWing, leftWing []*measuredMindmap
	var rightH, leftH float32
	const topBranchGap float32 = 22
	const vGap float32 = 14
	const hGap float32 = 52

	for i, ch := range rootM.children {
		if i == 0 || len(rootM.children) == 1 || rightH <= leftH {
			propagateMindmapSide(ch, +1)
			if len(rightWing) > 0 {
				rightH += topBranchGap
			}
			rightWing = append(rightWing, ch)
			rightH += ch.subH
		} else {
			propagateMindmapSide(ch, -1)
			if len(leftWing) > 0 {
				leftH += topBranchGap
			}
			leftWing = append(leftWing, ch)
			leftH += ch.subH
		}
	}

	rootM.x = -rootM.w / 2
	rootM.y = -rootM.h / 2

	if len(rightWing) > 0 {
		curY := -rightH / 2
		startX := rootM.x + rootM.w + hGap
		for _, ch := range rightWing {
			positionMindmapSubtree(ch, startX, curY, hGap, vGap)
			curY += ch.subH + topBranchGap
		}
	}
	if len(leftWing) > 0 {
		curY := -leftH / 2
		startX := rootM.x - hGap
		for _, ch := range leftWing {
			positionMindmapSubtree(ch, startX, curY, hGap, vGap)
			curY += ch.subH + topBranchGap
		}
	}

	// Collect all nodes to compute bounding box and shift into positive coordinates.
	var all []*measuredMindmap
	var collect func(m *measuredMindmap)
	collect = func(m *measuredMindmap) {
		all = append(all, m)
		for _, ch := range m.children {
			collect(ch)
		}
	}
	collect(rootM)

	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for _, m := range all {
		minX = min(minX, m.x)
		minY = min(minY, m.y)
		maxX = max(maxX, m.x+m.w)
		maxY = max(maxY, m.y+m.h)
	}

	const margin float32 = 28
	shiftX := margin - minX
	shiftY := margin - minY
	for _, m := range all {
		m.x += shiftX
		m.y += shiftY
		layout.MindmapNodes = append(layout.MindmapNodes, MindmapNodeLayout{
			Node:      m.node,
			X:         m.x,
			Y:         m.y,
			W:         m.w,
			H:         m.h,
			Lines:     m.lines,
			Depth:     m.depth,
			BranchIdx: m.branchIdx,
			Side:      m.side,
		})
	}

	// Build smooth cubic Bezier branch connectors.
	var emitEdges func(parent *measuredMindmap)
	emitEdges = func(parent *measuredMindmap) {
		pcy := parent.y + parent.h/2
		for _, ch := range parent.children {
			ccy := ch.y + ch.h/2
			anchorY := pcy
			if parent.depth == 0 {
				// Gentle vertical spread along root flank so branches fan out cleanly.
				delta := clampFloat32((ccy-pcy)*0.18, -parent.h*0.26, parent.h*0.26)
				anchorY = pcy + delta
			}
			var p0, p3 [2]float32
			if ch.side >= 0 {
				p0 = [2]float32{parent.x + parent.w, anchorY}
				p3 = [2]float32{ch.x, ccy}
			} else {
				p0 = [2]float32{parent.x, anchorY}
				p3 = [2]float32{ch.x + ch.w, ccy}
			}
			dx := p3[0] - p0[0]
			c1 := [2]float32{p0[0] + dx*0.48, p0[1]}
			c2 := [2]float32{p0[0] + dx*0.52, p3[1]}
			layout.MindmapEdges = append(layout.MindmapEdges, MindmapEdgeLayout{
				P0:        p0,
				C1:        c1,
				C2:        c2,
				P3:        p3,
				Depth:     ch.depth,
				BranchIdx: ch.branchIdx,
			})
			emitEdges(ch)
		}
	}
	emitEdges(rootM)

	layout.Width = max(160, (maxX-minX)+2*margin)
	layout.Height = max(100, (maxY-minY)+2*margin)
	return layout
}

func clampFloat32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// --- 7. Gantt Chart Timeline Layout ---

// GanttTickLayout positions a single date tick label and vertical gridline.
type GanttTickLayout struct {
	X     float32
	Label string
}

// GanttSectionRowLayout positions a section header band in a Gantt chart.
type GanttSectionRowLayout struct {
	Name string
	Y, H float32
}

// GanttTaskBarLayout positions a horizontal task bar or milestone diamond row.
type GanttTaskBarLayout struct {
	Task      GanttTask
	RowY      float32
	RowH      float32
	BarX      float32
	BarY      float32
	BarW      float32
	BarH      float32
	DiamondCX float32
	DiamondCY float32
	DiamondR  float32
	Striped   bool
}

// GanttLayout holds the complete computed geometry for a Mermaid Gantt chart.
type GanttLayout struct {
	Title     string
	TitleY    float32
	LabelColX float32
	LabelColW float32
	ChartX    float32
	ChartY    float32
	ChartW    float32
	ChartH    float32
	AxisY     float32
	Ticks     []GanttTickLayout
	Sections  []GanttSectionRowLayout
	Tasks     []GanttTaskBarLayout
}

func layoutGanttDiagram(diag *MermaidDiagram) *MermaidLayout {
	layout := &MermaidLayout{Diagram: diag}
	if len(diag.GanttTasks) == 0 {
		layout.Width, layout.Height = 360, 80
		return layout
	}

	titleFont := mermaidLabelFont(14.5, 600)
	secFont := mermaidLabelFont(11.5, 600)
	taskFont := mermaidLabelFont(12, 400)
	axisFont := mermaidLabelFont(10.5, 500)

	minT := diag.GanttTasks[0].Start
	maxT := diag.GanttTasks[0].End
	var maxLabelW float32

	for _, sec := range diag.GanttSections {
		if w := measureSingleLineWidthCached(sec.Name, secFont); w > maxLabelW {
			maxLabelW = w
		}
	}
	for _, task := range diag.GanttTasks {
		if task.Start.Before(minT) {
			minT = task.Start
		}
		if task.End.After(maxT) {
			maxT = task.End
		}
		if w := measureSingleLineWidthCached(task.Label, taskFont); w > maxLabelW {
			maxLabelW = w
		}
	}
	if !maxT.After(minT) {
		maxT = minT.Add(24 * time.Hour)
	}
	totalSpan := maxT.Sub(minT)

	const (
		margin     float32 = 24
		axisH      float32 = 26
		secRowH    float32 = 26
		taskRowH   float32 = 28
		barH       float32 = 17
		plotInsetX float32 = 14
	)

	labelColW := clampFloat32(maxLabelW+24, 130, 260)
	days := float32(totalSpan.Hours() / 24.0)
	chartW := clampFloat32(days*22+60, 420, 600)

	curY := margin
	gl := &GanttLayout{
		Title:     diag.Title,
		LabelColX: margin,
		LabelColW: labelColW,
		ChartX:    margin + labelColW,
		ChartW:    chartW,
	}

	if diag.Title != "" {
		gl.TitleY = curY + 15
		titleW := measureSingleLineWidthCached(diag.Title, titleFont)
		if needed := titleW - labelColW; needed > gl.ChartW {
			gl.ChartW = min(700, needed)
		}
		curY += 30
	}

	gl.AxisY = curY
	curY += axisH
	gl.ChartY = curY

	plotX0 := gl.ChartX + plotInsetX
	plotW := max(80, gl.ChartW-2*plotInsetX)

	xAt := func(t time.Time) float32 {
		frac := float64(t.Sub(minT)) / float64(totalSpan)
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
		return plotX0 + float32(frac)*plotW
	}

	// Build non-overlapping date axis ticks across [minT, maxT].
	gl.Ticks = buildGanttTicks(minT, maxT, totalSpan, diag.GanttAxisFmt, axisFont, xAt)

	// Position section header bands and task rows chronologically.
	lastSection := -2
	rowStripe := false
	for _, task := range diag.GanttTasks {
		if task.Section != lastSection {
			lastSection = task.Section
			rowStripe = false
			if task.Section >= 0 && task.Section < len(diag.GanttSections) {
				secName := diag.GanttSections[task.Section].Name
				if secName != "" {
					gl.Sections = append(gl.Sections, GanttSectionRowLayout{
						Name: secName,
						Y:    curY,
						H:    secRowH,
					})
					curY += secRowH
				}
			}
		}

		tb := GanttTaskBarLayout{
			Task:    task,
			RowY:    curY,
			RowH:    taskRowH,
			BarH:    barH,
			Striped: rowStripe,
		}
		rowStripe = !rowStripe

		if task.Milestone {
			tb.DiamondCX = xAt(task.Start)
			tb.DiamondCY = curY + taskRowH/2
			tb.DiamondR = 6.5
		} else {
			x0 := xAt(task.Start)
			x1 := xAt(task.End)
			w := max(8, x1-x0)
			if x0+w > gl.ChartX+gl.ChartW-4 {
				w = max(6, gl.ChartX+gl.ChartW-4-x0)
			}
			tb.BarX = x0
			tb.BarY = curY + (taskRowH-barH)/2
			tb.BarW = w
		}
		gl.Tasks = append(gl.Tasks, tb)
		curY += taskRowH
	}

	gl.ChartH = max(taskRowH, curY-gl.ChartY)
	layout.Gantt = gl
	layout.Width = gl.ChartX + gl.ChartW + margin
	layout.Height = curY + margin
	return layout
}

func buildGanttTicks(
	minT, maxT time.Time,
	totalSpan time.Duration,
	axisFmt string,
	axisFont ui.Font,
	xAt func(time.Time) float32,
) []GanttTickLayout {
	steps := []time.Duration{
		time.Hour,
		3 * time.Hour,
		6 * time.Hour,
		12 * time.Hour,
		24 * time.Hour,
		2 * 24 * time.Hour,
		3 * 24 * time.Hour,
		7 * 24 * time.Hour,
		14 * 24 * time.Hour,
		30 * 24 * time.Hour,
		60 * 24 * time.Hour,
		90 * 24 * time.Hour,
		180 * 24 * time.Hour,
		365 * 24 * time.Hour,
	}
	step := steps[len(steps)-1]
	for _, cand := range steps {
		if totalSpan/cand <= 8 {
			step = cand
			break
		}
	}
	if step <= 0 {
		step = 24 * time.Hour
	}

	var ticks []GanttTickLayout
	lastRight := float32(-1e6)

	appendTick := func(t time.Time) {
		x := xAt(t)
		lbl := formatGanttAxisTime(t, axisFmt, totalSpan)
		lw := measureSingleLineWidthCached(lbl, axisFont)
		left := x - lw/2
		if left < lastRight+10 {
			// Keep gridline tick without colliding text if too close to previous label.
			lbl = ""
		} else {
			lastRight = x + lw/2
		}
		ticks = append(ticks, GanttTickLayout{X: x, Label: lbl})
	}

	for cur := minT; !cur.After(maxT); cur = cur.Add(step) {
		appendTick(cur)
		if len(ticks) > 32 {
			break
		}
	}
	// Ensure final endpoint tick is included if noticeably past the last generated tick.
	if len(ticks) > 0 {
		endX := xAt(maxT)
		if endX-ticks[len(ticks)-1].X > 22 {
			appendTick(maxT)
		}
	}
	return ticks
}

// --- 8. Pie Chart Geometry & Legend Layout ---

// PieSliceLayout holds computed angular wedge and legend metadata for a pie slice.
type PieSliceLayout struct {
	Slice      PieSlice
	Index      int
	Percentage float64
	StartAngle float64
	EndAngle   float64
	FullCircle bool
	LegendY    float32
	LegendText string
	ValueText  string
}

// PieLayout holds computed circle center, radius, title, and right-hand legend coordinates.
type PieLayout struct {
	Title        string
	TitleY       float32
	CX, CY       float32
	Radius       float32
	LegendX      float32
	LegendW      float32
	LegendLabelW float32
	LegendRowH   float32
	Slices       []PieSliceLayout
}

func layoutPieDiagram(diag *MermaidDiagram) *MermaidLayout {
	layout := &MermaidLayout{Diagram: diag}
	if len(diag.PieSlices) == 0 {
		layout.Width, layout.Height = 320, 80
		return layout
	}

	var total float64
	for _, s := range diag.PieSlices {
		if s.Value > 0 {
			total += s.Value
		}
	}
	if total <= 0 {
		layout.Width, layout.Height = 320, 80
		return layout
	}

	titleFont := mermaidLabelFont(14.5, 600)
	legLabelFont := mermaidLabelFont(12.5, 500)
	legValFont := mermaidLabelFont(12, 500)

	const (
		margin     float32 = 24
		radius     float32 = 82
		pieLegGap  float32 = 34
		legRowH    float32 = 24
		dotSize    float32 = 10
		dotTextGap float32 = 9
		valColGap  float32 = 16
	)

	pl := &PieLayout{
		Title:      diag.Title,
		Radius:     radius,
		LegendRowH: legRowH,
	}

	var maxLblW, maxValW float32
	curAngle := -math.Pi / 2 // 12 o'clock
	n := len(diag.PieSlices)

	for i, s := range diag.PieSlices {
		frac := s.Value / total
		pct := frac * 100.0
		sweep := frac * 2 * math.Pi
		endAngle := curAngle + sweep
		if i == n-1 {
			endAngle = -math.Pi/2 + 2*math.Pi
		}

		valText := formatPiePercent(pct)
		if diag.PieShowData {
			valText += " [" + formatPieNumber(s.Value) + "]"
		}

		if lw := measureSingleLineWidthCached(s.Label, legLabelFont); lw > maxLblW {
			maxLblW = lw
		}
		if vw := measureSingleLineWidthCached(valText, legValFont); vw > maxValW {
			maxValW = vw
		}

		pl.Slices = append(pl.Slices, PieSliceLayout{
			Slice:      s,
			Index:      i,
			Percentage: pct,
			StartAngle: curAngle,
			EndAngle:   endAngle,
			FullCircle: n == 1 || frac >= 0.999999,
			LegendText: s.Label,
			ValueText:  valText,
		})
		curAngle = endAngle
	}

	pl.LegendLabelW = maxLblW
	pl.LegendW = dotSize + dotTextGap + maxLblW + valColGap + maxValW

	topY := margin
	if diag.Title != "" {
		pl.TitleY = topY + 15
		topY += 32
	}

	pieD := radius * 2
	legTotalH := float32(len(pl.Slices)) * legRowH
	bodyH := max(pieD, legTotalH)

	contentW := pieD + pieLegGap + pl.LegendW
	var titleW float32
	if diag.Title != "" {
		titleW = measureSingleLineWidthCached(diag.Title, titleFont)
	}
	totalInnerW := max(contentW, titleW)
	offsetX := margin + (totalInnerW-contentW)/2

	pl.CX = offsetX + radius
	pl.CY = topY + bodyH/2
	pl.LegendX = offsetX + pieD + pieLegGap

	legStartY := pl.CY - legTotalH/2
	for i := range pl.Slices {
		pl.Slices[i].LegendY = legStartY + float32(i)*legRowH
	}

	layout.Pie = pl
	layout.Width = totalInnerW + 2*margin
	layout.Height = topY + bodyH + margin
	return layout
}

func formatPiePercent(pct float64) string {
	rounded := math.Round(pct*10) / 10
	return strconv.FormatFloat(rounded, 'f', -1, 64) + "%"
}

func formatPieNumber(v float64) string {
	rounded := math.Round(v*100) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

var _ = strings.TrimSpace

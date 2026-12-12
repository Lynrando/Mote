package renderers

import (
	"math"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
)

// MermaidNodeLayout holds positioned geometry for a single rendered node.
type MermaidNodeLayout struct {
	Node       *MermaidNode
	X, Y, W, H float32
	Rank       int
	Order      int
	Lines      []string
	HeaderH    float32 // Class/State/ER header compartment height
	FieldsH    float32 // Class/ER fields compartment height
	MethodsH   float32 // Class methods compartment height

	// ER table aligned column widths
	ERTypeW float32
	ERNameW float32
	ERKeysW float32
	ERCommW float32
	ERRowH  float32
}

// Center returns the geometric center of the node box.
func (n MermaidNodeLayout) Center() [2]float32 {
	return [2]float32{n.X + n.W/2, n.Y + n.H/2}
}

// MermaidEdgeLayout holds computed Bezier/polyline geometry for a connector.
type MermaidEdgeLayout struct {
	Edge       MermaidEdge
	P0, C1     [2]float32
	C2, P3     [2]float32
	LabelPos   [2]float32
	LabelW     float32
	LabelH     float32
	IsBackEdge bool
	IsSelfLoop bool
}

// MermaidSubgraphLayout holds the bounding frame for a subgraph container.
type MermaidSubgraphLayout struct {
	Subgraph   *MermaidSubgraph
	X, Y, W, H float32
}

// SeqParticipantLayout holds swimlane header/footer and lifeline geometry.
type SeqParticipantLayout struct {
	Participant *SequenceParticipant
	CenterX     float32
	TopY        float32
	BottomY     float32
	BoxW        float32
	BoxH        float32
	LifelineY0  float32
	LifelineY1  float32
}

// SeqItemLayout holds positioned geometry for a sequence message or note.
type SeqItemLayout struct {
	Item      SequenceItem
	Y         float32
	FromX     float32
	ToX       float32
	IsSelf    bool
	SelfLoopH float32
	NoteRect  ui.Rect
	NoteLines []string
}

// SeqBlockLayout holds positioned frame geometry for loop/alt/opt blocks.
type SeqBlockLayout struct {
	Block    SequenceBlock
	X, Y     float32
	W, H     float32
	DivYs    []float32
	DivTexts []string
}

// MermaidLayout is the complete computed coordinate layout of a Mermaid diagram.
type MermaidLayout struct {
	Diagram *MermaidDiagram
	Width   float32
	Height  float32

	// Graph-based layout (Flowchart, State, Class)
	Nodes     []MermaidNodeLayout
	NodeByID  map[string]int
	Edges     []MermaidEdgeLayout
	Subgraphs []MermaidSubgraphLayout

	// Sequence-based layout
	Participants []SeqParticipantLayout
	SeqItems     []SeqItemLayout
	SeqBlocks    []SeqBlockLayout

	// Mindmap layout
	MindmapNodes []MindmapNodeLayout
	MindmapEdges []MindmapEdgeLayout

	// Gantt layout
	Gantt *GanttLayout

	// Pie layout
	Pie *PieLayout
}

// LayoutMermaid parses and lays out a Mermaid diagram into concrete 2D coordinates.
func LayoutMermaid(source string) *MermaidLayout {
	diag := ParseMermaid(source)
	return LayoutMermaidDiagram(diag)
}

// MeasureMermaid returns the natural (width, height) and detected diagram kind.
func MeasureMermaid(source string) (width, height float32, kind MermaidKind, parseErr string) {
	layout := LayoutMermaid(source)
	return layout.Width, layout.Height, layout.Diagram.Kind, layout.Diagram.Error
}

// LayoutMermaidDiagram lays out an already-parsed MermaidDiagram.
func LayoutMermaidDiagram(diag *MermaidDiagram) *MermaidLayout {
	if diag == nil {
		diag = &MermaidDiagram{Kind: MermaidUnknown, Error: "Nil diagram"}
	}
	if diag.Error != "" || diag.Kind == MermaidUnknown {
		return &MermaidLayout{
			Diagram: diag,
			Width:   360,
			Height:  72,
		}
	}
	switch diag.Kind {
	case MermaidSequence:
		return layoutSequenceDiagram(diag)
	case MermaidMindmap:
		return layoutMindmapDiagram(diag)
	case MermaidGantt:
		return layoutGanttDiagram(diag)
	case MermaidPie:
		return layoutPieDiagram(diag)
	default:
		return layoutLayeredGraph(diag)
	}
}

// --- Text Measurement Helpers ---

func mermaidLabelFont(size float32, weight int) ui.Font {
	return ui.Font{
		Family: "system-ui, -apple-system, PingFang SC, Segoe UI, Microsoft YaHei UI, Noto Sans CJK SC, sans-serif",
		Size:   size,
		Weight: weight,
	}
}

func measureMultilineText(text string, font ui.Font, lineGap float32) (lines []string, w, h float32) {
	if text == "" {
		return nil, 0, 0
	}
	raw := strings.Split(text, "\n")
	m := font.Metrics()
	lineH := m.Ascent + m.Descent
	if lineH <= 0 {
		lineH = font.Size * 1.28
	}
	for i, ln := range raw {
		ln = strings.TrimSpace(ln)
		lines = append(lines, ln)
		lw := measureSingleLineWidthCached(ln, font)
		if lw > w {
			w = lw
		}
		h += lineH
		if i+1 < len(raw) {
			h += lineGap
		}
	}
	return lines, w, h
}

func measureSingleLineWidth(s string, font ui.Font) float32 {
	if s == "" {
		return 0
	}
	glyphs := ui.Shape(s, font)
	var w float32
	for _, g := range glyphs {
		if end := g.X + g.Advance; end > w {
			w = end
		}
	}
	if w == 0 {
		w = float32(len([]rune(s))) * font.Size * 0.58
	}
	return w
}

// --- Layered Graph Layout (Flowchart, State, Class) ---

func layoutLayeredGraph(diag *MermaidDiagram) *MermaidLayout {
	n := len(diag.Nodes)
	layout := &MermaidLayout{
		Diagram:  diag,
		Nodes:    make([]MermaidNodeLayout, n),
		NodeByID: make(map[string]int, n),
	}
	for i, nd := range diag.Nodes {
		layout.NodeByID[nd.ID] = i
		layout.Nodes[i] = measureGraphNode(nd)
	}

	// Build indexed adjacency for cycle-safe ranking.
	adj := make([][]int, n)
	inDeg := make([]int, n)
	for _, e := range diag.Edges {
		u, okU := layout.NodeByID[e.From]
		v, okV := layout.NodeByID[e.To]
		if !okU || !okV {
			continue
		}
		adj[u] = append(adj[u], v)
		inDeg[v]++
	}

	// 1. Cycle detection via DFS (marking back-edges so ranking never loops).
	state := make([]uint8, n) // 0=unvisited, 1=visiting, 2=done
	backEdge := make([]bool, len(diag.Edges))

	edgeIdxAdj := make([][]int, n)
	for ei, e := range diag.Edges {
		u, okU := layout.NodeByID[e.From]
		_, okV := layout.NodeByID[e.To]
		if okU && okV {
			edgeIdxAdj[u] = append(edgeIdxAdj[u], ei)
		}
	}

	var dfs func(u int)
	dfs = func(u int) {
		state[u] = 1
		for _, ei := range edgeIdxAdj[u] {
			v := layout.NodeByID[diag.Edges[ei].To]
			if u == v || state[v] == 1 {
				backEdge[ei] = true
			} else if state[v] == 0 {
				dfs(v)
			}
		}
		state[u] = 2
	}
	// Visit zero-in-degree roots first for natural top-down hierarchy.
	for i := 0; i < n; i++ {
		if inDeg[i] == 0 && state[i] == 0 {
			dfs(i)
		}
	}
	for i := 0; i < n; i++ {
		if state[i] == 0 {
			dfs(i)
		}
	}

	// 2. Topological longest-path rank assignment on DAG edges.
	dagAdj := make([][]int, n)
	dagIn := make([]int, n)
	for ei, e := range diag.Edges {
		if backEdge[ei] {
			continue
		}
		u, okU := layout.NodeByID[e.From]
		v, okV := layout.NodeByID[e.To]
		if !okU || !okV || u == v {
			continue
		}
		dagAdj[u] = append(dagAdj[u], v)
		dagIn[v]++
	}

	ranks := make([]int, n)
	queue := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if dagIn[i] == 0 {
			queue = append(queue, i)
		}
	}
	for head := 0; head < len(queue); head++ {
		u := queue[head]
		for _, v := range dagAdj[u] {
			if ranks[u]+1 > ranks[v] {
				ranks[v] = ranks[u] + 1
			}
			dagIn[v]--
			if dagIn[v] == 0 {
				queue = append(queue, v)
			}
		}
	}

	// Ensure end state node sits on the deepest rank in state diagrams.
	// For ER diagrams with many isolated (0-edge) entities, wrap isolated tables into a 3-column grid.
	if diag.Kind == MermaidER && n > 3 {
		hasEdge := make([]bool, n)
		for _, e := range diag.Edges {
			if u, ok := layout.NodeByID[e.From]; ok {
				hasEdge[u] = true
			}
			if v, ok := layout.NodeByID[e.To]; ok {
				hasEdge[v] = true
			}
		}
		baseRank := 0
		hasAnyConnected := false
		for i, r := range ranks {
			if hasEdge[i] {
				hasAnyConnected = true
				if r > baseRank {
					baseRank = r
				}
			}
		}
		isoCount := 0
		startRank := 0
		if hasAnyConnected {
			startRank = baseRank + 1
		}
		for i := 0; i < n; i++ {
			if !hasEdge[i] {
				ranks[i] = startRank + isoCount/3
				isoCount++
			}
		}
	}

	maxRank := 0
	for i, r := range ranks {
		layout.Nodes[i].Rank = r
		if r > maxRank {
			maxRank = r
		}
	}
	if diag.Kind == MermaidState {
		for i, nd := range diag.Nodes {
			if nd.Shape == ShapeStateEnd && ranks[i] < maxRank {
				ranks[i] = maxRank
				layout.Nodes[i].Rank = maxRank
			}
		}
	}

	layers := make([][]int, maxRank+1)
	for i := 0; i < n; i++ {
		layers[ranks[i]] = append(layers[ranks[i]], i)
	}

	// Group initial layer ordering by SubgraphID so subgraph members stay adjacent.
	for r := range layers {
		sort.SliceStable(layers[r], func(a, b int) bool {
			sa := diag.Nodes[layers[r][a]].SubgraphID
			sb := diag.Nodes[layers[r][b]].SubgraphID
			if sa != sb {
				return sa < sb
			}
			return layers[r][a] < layers[r][b]
		})
	}

	// 3. Barycenter crossing minimization (3 forward/backward passes).
	orderOf := make([]float32, n)
	updateOrders := func() {
		for _, layer := range layers {
			for pos, idx := range layer {
				orderOf[idx] = float32(pos)
				layout.Nodes[idx].Order = pos
			}
		}
	}
	updateOrders()

	revDagAdj := make([][]int, n)
	for u := range dagAdj {
		for _, v := range dagAdj[u] {
			revDagAdj[v] = append(revDagAdj[v], u)
		}
	}

	barySort := func(layer []int, neighbors [][]int) {
		if len(layer) <= 1 {
			return
		}
		scores := make(map[int]float32, len(layer))
		for pos, u := range layer {
			nbrs := neighbors[u]
			if len(nbrs) == 0 {
				scores[u] = float32(pos)
				continue
			}
			var sum float32
			for _, v := range nbrs {
				sum += orderOf[v]
			}
			scores[u] = sum / float32(len(nbrs))
		}
		sort.SliceStable(layer, func(a, b int) bool {
			ua, ub := layer[a], layer[b]
			// Keep subgraph grouping intact to prevent overlapping subgraph boxes.
			sa, sb := diag.Nodes[ua].SubgraphID, diag.Nodes[ub].SubgraphID
			if sa != sb && (sa != "" || sb != "") {
				return sa < sb
			}
			return scores[ua] < scores[ub]
		})
	}

	for pass := 0; pass < 3; pass++ {
		for r := 1; r <= maxRank; r++ {
			barySort(layers[r], revDagAdj)
			updateOrders()
		}
		for r := maxRank - 1; r >= 0; r-- {
			barySort(layers[r], dagAdj)
			updateOrders()
		}
	}

	// 4. Compute coordinates along primary flow axis.
	horizontal := diag.Direction == DirLR || diag.Direction == DirRL
	const (
		margin      float32 = 28
		nodeGapTD   float32 = 34
		rankGapTD   float32 = 58
		nodeGapLR   float32 = 28
		rankGapLR   float32 = 74
		sgExtraGap  float32 = 26
		sgPadX      float32 = 16
		sgPadTop    float32 = 30
		sgPadBottom float32 = 16
	)

	// Check if any edge has a label so we ensure ample rank spacing.
	hasEdgeLabels := false
	for _, e := range diag.Edges {
		if e.Label != "" {
			hasEdgeLabels = true
			break
		}
	}
	effRankGapTD := rankGapTD
	effRankGapLR := rankGapLR
	if hasEdgeLabels {
		effRankGapTD += 14
		effRankGapLR += 22
	}
	if diag.Kind == MermaidER {
		effRankGapTD += 22
		effRankGapLR += 28
	}

	if !horizontal {
		// Vertical flow (TD / BT): ranks stack vertically, nodes spread horizontally.
		curY := float32(0)
		for r := 0; r <= maxRank; r++ {
			layer := layers[r]
			if len(layer) == 0 {
				continue
			}
			// Add extra top headroom when a new subgraph begins in this layer.
			if r > 0 && layerStartsSubgraph(diag, layers[r-1], layer) {
				curY += sgPadTop
			}
			var rowW, rowH float32
			for k, idx := range layer {
				nd := &layout.Nodes[idx]
				rowW += nd.W
				if nd.H > rowH {
					rowH = nd.H
				}
				if k+1 < len(layer) {
					gap := nodeGapTD
					if diag.Nodes[idx].SubgraphID != diag.Nodes[layer[k+1]].SubgraphID {
						gap += sgExtraGap
					}
					rowW += gap
				}
			}
			curX := -rowW / 2
			for k, idx := range layer {
				nd := &layout.Nodes[idx]
				nd.X = curX
				nd.Y = curY + (rowH-nd.H)/2
				curX += nd.W
				if k+1 < len(layer) {
					gap := nodeGapTD
					if diag.Nodes[idx].SubgraphID != diag.Nodes[layer[k+1]].SubgraphID {
						gap += sgExtraGap
					}
					curX += gap
				}
			}
			curY += rowH + effRankGapTD
		}
	} else {
		// Horizontal flow (LR / RL): ranks spread left-to-right, nodes stack vertically.
		curX := float32(0)
		for r := 0; r <= maxRank; r++ {
			layer := layers[r]
			if len(layer) == 0 {
				continue
			}
			if r > 0 && layerStartsSubgraph(diag, layers[r-1], layer) {
				curX += sgPadX * 1.5
			}
			var colW, colH float32
			for k, idx := range layer {
				nd := &layout.Nodes[idx]
				colH += nd.H
				if nd.W > colW {
					colW = nd.W
				}
				if k+1 < len(layer) {
					gap := nodeGapLR
					if diag.Nodes[idx].SubgraphID != diag.Nodes[layer[k+1]].SubgraphID {
						gap += sgExtraGap
					}
					colH += gap
				}
			}
			curY := -colH / 2
			for k, idx := range layer {
				nd := &layout.Nodes[idx]
				nd.X = curX + (colW-nd.W)/2
				nd.Y = curY
				curY += nd.H
				if k+1 < len(layer) {
					gap := nodeGapLR
					if diag.Nodes[idx].SubgraphID != diag.Nodes[layer[k+1]].SubgraphID {
						gap += sgExtraGap
					}
					curY += gap
				}
			}
			curX += colW + effRankGapLR
		}
	}

	// Mirror coordinates for BT or RL.
	if diag.Direction == DirBT {
		var maxY float32
		for _, nd := range layout.Nodes {
			if nd.Y+nd.H > maxY {
				maxY = nd.Y + nd.H
			}
		}
		for i := range layout.Nodes {
			layout.Nodes[i].Y = maxY - (layout.Nodes[i].Y + layout.Nodes[i].H)
		}
	} else if diag.Direction == DirRL {
		var maxX float32
		for _, nd := range layout.Nodes {
			if nd.X+nd.W > maxX {
				maxX = nd.X + nd.W
			}
		}
		for i := range layout.Nodes {
			layout.Nodes[i].X = maxX - (layout.Nodes[i].X + layout.Nodes[i].W)
		}
	}

	// 5. Compute subgraph bounding boxes (innermost first so parents enclose children).
	sgLayoutMap := make(map[string]*MermaidSubgraphLayout, len(diag.Subgraphs))
	layout.Subgraphs = make([]MermaidSubgraphLayout, 0, len(diag.Subgraphs))
	for i := len(diag.Subgraphs) - 1; i >= 0; i-- {
		sg := diag.Subgraphs[i]
		minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
		maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
		hasMember := false
		for _, nid := range sg.NodeIDs {
			idx, ok := layout.NodeByID[nid]
			if !ok {
				continue
			}
			nd := layout.Nodes[idx]
			minX = min(minX, nd.X)
			minY = min(minY, nd.Y)
			maxX = max(maxX, nd.X+nd.W)
			maxY = max(maxY, nd.Y+nd.H)
			hasMember = true
		}
		// Include any child subgraphs.
		for _, child := range sgLayoutMap {
			if child.Subgraph.Parent == sg.ID {
				minX = min(minX, child.X)
				minY = min(minY, child.Y)
				maxX = max(maxX, child.X+child.W)
				maxY = max(maxY, child.Y+child.H)
				hasMember = true
			}
		}
		if !hasMember {
			continue
		}
		sgl := MermaidSubgraphLayout{
			Subgraph: sg,
			X:        minX - sgPadX,
			Y:        minY - sgPadTop,
			W:        (maxX - minX) + 2*sgPadX,
			H:        (maxY - minY) + sgPadTop + sgPadBottom,
		}
		// Ensure subgraph is wide enough for its title text.
		titleW := measureSingleLineWidthCached(sg.Title, mermaidLabelFont(11.5, 600)) + 24
		if titleW > sgl.W {
			diff := titleW - sgl.W
			sgl.X -= diff / 2
			sgl.W = titleW
		}
		sgLayoutMap[sg.ID] = &sgl
	}
	// Emit subgraphs in outer-to-inner order so parent fills paint beneath child fills.
	for _, sg := range diag.Subgraphs {
		if sgl, ok := sgLayoutMap[sg.ID]; ok {
			layout.Subgraphs = append(layout.Subgraphs, *sgl)
		}
	}

	// 6. Compute edge Bezier paths & normalize entire diagram to positive coordinates.
	// First shift nodes + subgraphs so minimum bounding corner starts at (margin, margin).
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for _, nd := range layout.Nodes {
		minX = min(minX, nd.X)
		minY = min(minY, nd.Y)
		maxX = max(maxX, nd.X+nd.W)
		maxY = max(maxY, nd.Y+nd.H)
	}
	for _, sg := range layout.Subgraphs {
		minX = min(minX, sg.X)
		minY = min(minY, sg.Y)
		maxX = max(maxX, sg.X+sg.W)
		maxY = max(maxY, sg.Y+sg.H)
	}
	if minX == float32(math.MaxFloat32) {
		minX, minY, maxX, maxY = 0, 0, 200, 100
	}

	// Leave room for back-edge arcs on outer edge if any exist.
	hasBack := false
	for _, b := range backEdge {
		if b {
			hasBack = true
			break
		}
	}
	extraRight := float32(0)
	extraBottom := float32(0)
	if hasBack {
		if !horizontal {
			extraRight = 46
		} else {
			extraBottom = 46
		}
	}

	titleHeadroom := float32(0)
	if diag.Title != "" {
		titleHeadroom = 30
	}
	shiftX := margin - minX
	shiftY := margin + titleHeadroom - minY
	for i := range layout.Nodes {
		layout.Nodes[i].X += shiftX
		layout.Nodes[i].Y += shiftY
	}
	for i := range layout.Subgraphs {
		layout.Subgraphs[i].X += shiftX
		layout.Subgraphs[i].Y += shiftY
	}

	maxX += shiftX
	maxY += shiftY

	// Track parallel edges between same unordered node pair so curves separate nicely.
	type pairKey struct{ a, b int }
	pairCounts := make(map[pairKey]int)
	pairSeen := make(map[pairKey]int)
	for _, e := range diag.Edges {
		u, okU := layout.NodeByID[e.From]
		v, okV := layout.NodeByID[e.To]
		if !okU || !okV {
			continue
		}
		k := pairKey{min(u, v), max(u, v)}
		pairCounts[k]++
	}

	edgeFont := mermaidLabelFont(11.5, 500)
	backIdx := 0
	skipIdx := 0

	// Helper to find the outer flank across a range of ranks so back-edges and
	// skip-layer edges cleanly clear every intermediate node.
	spanOuterFlank := func(rA, rB int) float32 {
		lo, hi := min(rA, rB), max(rA, rB)
		flank := float32(0)
		for _, nd := range layout.Nodes {
			if nd.Rank >= lo && nd.Rank <= hi {
				if !horizontal {
					flank = max(flank, nd.X+nd.W)
				} else {
					flank = max(flank, nd.Y+nd.H)
				}
			}
		}
		return flank
	}

	for ei, e := range diag.Edges {
		u, okU := layout.NodeByID[e.From]
		v, okV := layout.NodeByID[e.To]
		if !okU || !okV {
			continue
		}
		src := layout.Nodes[u]
		dst := layout.Nodes[v]

		k := pairKey{min(u, v), max(u, v)}
		idxInPair := pairSeen[k]
		pairSeen[k]++
		totalPair := pairCounts[k]
		spread := float32(0)
		if totalPair > 1 {
			spread = (float32(idxInPair) - float32(totalPair-1)/2) * 24
		}

		el := MermaidEdgeLayout{
			Edge:       e,
			IsBackEdge: backEdge[ei],
			IsSelfLoop: u == v,
		}

		if e.Label != "" {
			_, lw, lh := measureMultilineText(e.Label, edgeFont, 2)
			el.LabelW = lw + 14
			el.LabelH = max(20, lh+6)
		}

		rankSpan := dst.Rank - src.Rank
		if rankSpan < 0 {
			rankSpan = -rankSpan
		}

		if u == v {
			// Self-loop on the right side of the node.
			p0 := [2]float32{src.X + src.W, src.Y + src.H*0.28}
			p3 := [2]float32{src.X + src.W, src.Y + src.H*0.72}
			loopW := float32(38)
			el.P0 = p0
			el.C1 = [2]float32{p0[0] + loopW, p0[1] - 18}
			el.C2 = [2]float32{p3[0] + loopW, p3[1] + 18}
			el.P3 = p3
			el.LabelPos = evalCubic(el.P0, el.C1, el.C2, el.P3, 0.5)
			el.LabelPos[0] += el.LabelW*0.35 + 4
		} else if backEdge[ei] {
			backIdx++
			flank := spanOuterFlank(src.Rank, dst.Rank)
			offset := float32(34 + (backIdx-1)*28)
			if !horizontal {
				// Route back-edge cleanly outside all intermediate nodes on the right flank.
				laneX := flank + offset
				el.P0 = [2]float32{src.X + src.W, src.Y + src.H/2}
				el.P3 = [2]float32{dst.X + dst.W, dst.Y + dst.H/2}
				el.C1 = [2]float32{laneX, el.P0[1]}
				el.C2 = [2]float32{laneX, el.P3[1]}
			} else {
				// Route back-edge cleanly outside all intermediate nodes on the bottom flank.
				laneY := flank + offset
				el.P0 = [2]float32{src.X + src.W/2, src.Y + src.H}
				el.P3 = [2]float32{dst.X + dst.W/2, dst.Y + dst.H}
				el.C1 = [2]float32{el.P0[0], laneY}
				el.C2 = [2]float32{el.P3[0], laneY}
			}
			el.LabelPos = evalCubic(el.P0, el.C1, el.C2, el.P3, 0.5)
		} else if rankSpan > 1 && intermediateBlocksDirect(layout.Nodes, u, v, horizontal) {
			// Skip-layer forward edge: bow cleanly around intermediate layers so it never slices through nodes.
			skipIdx++
			flank := spanOuterFlank(src.Rank, dst.Rank)
			offset := float32(32 + (skipIdx-1)*26)
			if !horizontal {
				laneX := flank + offset
				el.P0 = [2]float32{src.X + src.W, src.Y + src.H*0.58}
				el.P3 = [2]float32{dst.X + dst.W, dst.Y + dst.H*0.42}
				el.C1 = [2]float32{laneX, el.P0[1] + 10}
				el.C2 = [2]float32{laneX, el.P3[1] - 10}
			} else {
				laneY := flank + offset
				el.P0 = [2]float32{src.X + src.W*0.58, src.Y + src.H}
				el.P3 = [2]float32{dst.X + dst.W*0.42, dst.Y + dst.H}
				el.C1 = [2]float32{el.P0[0] + 10, laneY}
				el.C2 = [2]float32{el.P3[0] - 10, laneY}
			}
			el.LabelPos = evalCubic(el.P0, el.C1, el.C2, el.P3, 0.5)
		} else {
			// Standard forward edge with smooth cubic Bezier curve.
			sc := src.Center()
			dc := dst.Center()
			if !horizontal {
				goDown := dc[1] >= sc[1]
				if goDown {
					el.P0 = clipToNodeEdge(src, [2]float32{sc[0] + spread*0.3, src.Y + src.H + 100})
					el.P3 = clipToNodeEdge(dst, [2]float32{dc[0] + spread*0.3, dst.Y - 100})
				} else {
					el.P0 = clipToNodeEdge(src, [2]float32{sc[0] + spread*0.3, src.Y - 100})
					el.P3 = clipToNodeEdge(dst, [2]float32{dc[0] + spread*0.3, dst.Y + dst.H + 100})
				}
				dy := el.P3[1] - el.P0[1]
				ctrl := max(float32(22), abs32(dy)*0.45)
				sign := float32(1)
				if dy < 0 {
					sign = -1
				}
				el.C1 = [2]float32{el.P0[0] + spread, el.P0[1] + sign*ctrl}
				el.C2 = [2]float32{el.P3[0] + spread, el.P3[1] - sign*ctrl}
			} else {
				goRight := dc[0] >= sc[0]
				if goRight {
					el.P0 = clipToNodeEdge(src, [2]float32{src.X + src.W + 100, sc[1] + spread*0.3})
					el.P3 = clipToNodeEdge(dst, [2]float32{dst.X - 100, dc[1] + spread*0.3})
				} else {
					el.P0 = clipToNodeEdge(src, [2]float32{src.X - 100, sc[1] + spread*0.3})
					el.P3 = clipToNodeEdge(dst, [2]float32{dst.X + dst.W + 100, dc[1] + spread*0.3})
				}
				dx := el.P3[0] - el.P0[0]
				ctrl := max(float32(24), abs32(dx)*0.45)
				sign := float32(1)
				if dx < 0 {
					sign = -1
				}
				el.C1 = [2]float32{el.P0[0] + sign*ctrl, el.P0[1] + spread}
				el.C2 = [2]float32{el.P3[0] - sign*ctrl, el.P3[1] + spread}
			}
			el.LabelPos = evalCubic(el.P0, el.C1, el.C2, el.P3, 0.5)
		}

		// Expand diagram bounds if any Bezier control point or label extends past current bounds.
		for _, pt := range [][2]float32{el.P0, el.C1, el.C2, el.P3} {
			maxX = max(maxX, pt[0]+12)
			maxY = max(maxY, pt[1]+12)
		}
		if el.LabelW > 0 {
			maxX = max(maxX, el.LabelPos[0]+el.LabelW/2+8)
			maxY = max(maxY, el.LabelPos[1]+el.LabelH/2+8)
		}

		layout.Edges = append(layout.Edges, el)
	}

	layout.Width = max(120, maxX+margin+extraRight)
	layout.Height = max(80, maxY+margin+extraBottom)
	return layout
}

func intermediateBlocksDirect(nodes []MermaidNodeLayout, u, v int, horizontal bool) bool {
	src, dst := nodes[u], nodes[v]
	loRank, hiRank := min(src.Rank, dst.Rank), max(src.Rank, dst.Rank)
	sc, dc := src.Center(), dst.Center()
	for i, nd := range nodes {
		if i == u || i == v || nd.Rank <= loRank || nd.Rank >= hiRank {
			continue
		}
		if !horizontal {
			minX := min(sc[0], dc[0]) - 18
			maxX := max(sc[0], dc[0]) + 18
			if nd.X+nd.W >= minX && nd.X <= maxX {
				return true
			}
		} else {
			minY := min(sc[1], dc[1]) - 18
			maxY := max(sc[1], dc[1]) + 18
			if nd.Y+nd.H >= minY && nd.Y <= maxY {
				return true
			}
		}
	}
	return false
}

func layerStartsSubgraph(diag *MermaidDiagram, prevLayer, curLayer []int) bool {
	prevSGs := make(map[string]bool)
	for _, idx := range prevLayer {
		if sg := diag.Nodes[idx].SubgraphID; sg != "" {
			prevSGs[sg] = true
		}
	}
	for _, idx := range curLayer {
		if sg := diag.Nodes[idx].SubgraphID; sg != "" && !prevSGs[sg] {
			return true
		}
	}
	return false
}

func measureGraphNode(nd *MermaidNode) MermaidNodeLayout {
	nl := MermaidNodeLayout{Node: nd}
	font := mermaidLabelFont(13, 500)

	switch nd.Shape {
	case ShapeStateStart:
		nl.W, nl.H = 22, 22
		return nl
	case ShapeStateEnd:
		nl.W, nl.H = 26, 26
		return nl
	case ShapeClass:
		return measureClassNode(nd)
	case ShapeEREntity:
		return measureEREntityNode(nd)
	case ShapeState:
		lines, tw, th := measureMultilineText(nd.Label, mermaidLabelFont(13, 600), 3)
		nl.Lines = lines
		nl.HeaderH = max(36, th+16)
		w := max(108, tw+32)
		h := nl.HeaderH
		if len(nd.Details) > 0 {
			dfont := mermaidLabelFont(11.5, 400)
			_, dw, dh := measureMultilineText(strings.Join(nd.Details, "\n"), dfont, 3)
			w = max(w, dw+28)
			nl.FieldsH = dh + 14
			h += nl.FieldsH
		}
		nl.W, nl.H = w, h
		return nl
	}

	lines, tw, th := measureMultilineText(nd.Label, font, 3)
	nl.Lines = lines

	switch nd.Shape {
	case ShapeDiamond:
		nl.W = max(112, tw*1.48+38)
		nl.H = max(68, th*1.65+34)
	case ShapeCircle:
		diag := float32(math.Hypot(float64(tw), float64(th)))
		d := max(58, diag+26)
		nl.W, nl.H = d, d
	case ShapeCylinder:
		nl.W = max(108, tw+36)
		nl.H = max(58, th+34)
	case ShapeStadium:
		nl.W = max(104, tw+42)
		nl.H = max(40, th+20)
	case ShapeHexagon:
		nl.W = max(116, tw+48)
		nl.H = max(44, th+22)
	default:
		nl.W = max(96, tw+32)
		nl.H = max(40, th+20)
	}
	return nl
}

func measureClassNode(nd *MermaidNode) MermaidNodeLayout {
	nl := MermaidNodeLayout{Node: nd}
	titleFont := mermaidLabelFont(13, 600)
	stereoFont := mermaidLabelFont(10.5, 400)
	memberFont := mermaidLabelFont(11.5, 400)

	w := measureSingleLineWidthCached(nd.Label, titleFont) + 32
	if w < 140 {
		w = 140
	}
	headerH := float32(34)
	if nd.Stereotype != "" {
		sw := measureSingleLineWidthCached(nd.Stereotype, stereoFont) + 28
		if sw > w {
			w = sw
		}
		headerH = 46
	}
	nl.HeaderH = headerH

	if len(nd.Fields) > 0 {
		_, fw, fh := measureMultilineText(strings.Join(nd.Fields, "\n"), memberFont, 4)
		w = max(w, fw+28)
		nl.FieldsH = fh + 14
	}
	if len(nd.Methods) > 0 {
		_, mw, mh := measureMultilineText(strings.Join(nd.Methods, "\n"), memberFont, 4)
		w = max(w, mw+28)
		nl.MethodsH = mh + 14
	}
	if nl.FieldsH == 0 && nl.MethodsH == 0 {
		nl.FieldsH = 10
	}

	nl.W = w
	nl.H = nl.HeaderH + nl.FieldsH + nl.MethodsH
	return nl
}

func clipToNodeEdge(nd MermaidNodeLayout, toward [2]float32) [2]float32 {
	cx, cy := nd.X+nd.W/2, nd.Y+nd.H/2
	dx, dy := toward[0]-cx, toward[1]-cy
	if dx == 0 && dy == 0 {
		return [2]float32{cx, cy}
	}
	hw, hh := nd.W/2, nd.H/2

	switch nd.Node.Shape {
	case ShapeCircle, ShapeStateStart, ShapeStateEnd:
		r := min(hw, hh)
		dist := float32(math.Hypot(float64(dx), float64(dy)))
		return [2]float32{cx + dx/dist*r, cy + dy/dist*r}
	case ShapeDiamond:
		// |x|/hw + |y|/hh = 1
		denom := abs32(dx)/max(hw, 1) + abs32(dy)/max(hh, 1)
		if denom == 0 {
			return [2]float32{cx, cy}
		}
		t := 1 / denom
		return [2]float32{cx + dx*t, cy + dy*t}
	default:
		tx := float32(math.MaxFloat32)
		ty := float32(math.MaxFloat32)
		if dx != 0 {
			tx = hw / abs32(dx)
		}
		if dy != 0 {
			ty = hh / abs32(dy)
		}
		t := min(tx, ty)
		return [2]float32{cx + dx*t, cy + dy*t}
	}
}

func evalCubic(p0, c1, c2, p3 [2]float32, t float32) [2]float32 {
	u := 1 - t
	a := u * u * u
	b := 3 * u * u * t
	c := 3 * u * t * t
	d := t * t * t
	return [2]float32{
		a*p0[0] + b*c1[0] + c*c2[0] + d*p3[0],
		a*p0[1] + b*c1[1] + c*c2[1] + d*p3[1],
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// --- Sequence Diagram Layout ---

func layoutSequenceDiagram(diag *MermaidDiagram) *MermaidLayout {
	layout := &MermaidLayout{Diagram: diag}
	np := len(diag.Participants)
	if np == 0 {
		layout.Width, layout.Height = 320, 80
		return layout
	}

	partFont := mermaidLabelFont(13, 600)
	msgFont := mermaidLabelFont(12, 400)
	noteFont := mermaidLabelFont(11.5, 400)

	partIdx := make(map[string]int, np)
	boxW := make([]float32, np)
	boxH := make([]float32, np)
	var maxHeaderH float32
	for i, p := range diag.Participants {
		partIdx[p.ID] = i
		_, tw, th := measureMultilineText(p.Label, partFont, 2)
		boxW[i] = max(106, tw+28)
		if p.IsActor {
			boxH[i] = max(56, th+34)
		} else {
			boxH[i] = max(38, th+18)
		}
		if boxH[i] > maxHeaderH {
			maxHeaderH = boxH[i]
		}
	}

	// Minimum center-to-center spacing between adjacent swimlanes.
	laneGap := make([]float32, max(0, np-1))
	for i := 0; i < np-1; i++ {
		laneGap[i] = max(148, (boxW[i]+boxW[i+1])/2+34)
	}
	// Expand adjacent lane gap if direct messages between them carry long labels.
	for _, it := range diag.SeqItems {
		if it.Kind != SeqMessage || it.From == it.To {
			continue
		}
		a, okA := partIdx[it.From]
		b, okB := partIdx[it.To]
		if !okA || !okB {
			continue
		}
		if a > b {
			a, b = b, a
		}
		if b-a == 1 {
			_, lw, _ := measureMultilineText(it.Label, msgFont, 2)
			need := lw + 44
			if need > laneGap[a] {
				laneGap[a] = need
			}
		}
	}

	const margin float32 = 30
	centerX := make([]float32, np)
	curX := margin + boxW[0]/2
	// Make extra left room if any Note left of first participant exists.
	for _, it := range diag.SeqItems {
		if it.Kind == SeqNote && it.NotePos == NoteLeftOf && partIdx[it.OverA] == 0 {
			_, nw, _ := measureMultilineText(it.Label, noteFont, 2)
			curX = max(curX, margin+max(100, nw+24)+24)
		}
	}
	centerX[0] = curX
	for i := 1; i < np; i++ {
		centerX[i] = centerX[i-1] + laneGap[i-1]
	}

	topY := margin
	lifelineTop := topY + maxHeaderH
	curY := lifelineTop + 28

	// Index block starts/dividers/ends so we reserve clean vertical headroom for frame headers.
	blockStartsAt := make(map[int]int)
	blockEndsAt := make(map[int]int)
	blockDivsAt := make(map[int]int)
	for _, blk := range diag.SeqBlocks {
		blockStartsAt[blk.StartIndex]++
		blockEndsAt[blk.EndIndex]++
		for _, dv := range blk.Dividers {
			blockDivsAt[dv.ItemIndex]++
		}
	}

	itemTopY := make([]float32, len(diag.SeqItems)+1)
	itemBotY := make([]float32, len(diag.SeqItems)+1)
	maxRight := centerX[np-1] + boxW[np-1]/2

	for i, it := range diag.SeqItems {
		if cnt := blockEndsAt[i]; cnt > 0 && i > 0 {
			curY += float32(cnt) * 14
		}
		if cnt := blockStartsAt[i]; cnt > 0 {
			curY += float32(cnt) * 28
		}
		if cnt := blockDivsAt[i]; cnt > 0 {
			curY += float32(cnt) * 28
		}
		itemTopY[i] = curY

		if it.Kind == SeqNote {
			lines, nw, nh := measureMultilineText(it.Label, noteFont, 2)
			w := max(96, nw+22)
			h := max(30, nh+14)
			idxA := partIdx[it.OverA]
			var nx float32
			switch it.NotePos {
			case NoteLeftOf:
				nx = centerX[idxA] - w - 16
			case NoteRightOf:
				nx = centerX[idxA] + 16
			case NoteOver:
				if it.OverB != "" {
					idxB := partIdx[it.OverB]
					x0 := min(centerX[idxA], centerX[idxB])
					x1 := max(centerX[idxA], centerX[idxB])
					w = max(w, (x1-x0)+64)
					nx = (x0+x1)/2 - w/2
				} else {
					nx = centerX[idxA] - w/2
				}
			}
			if nx < 12 {
				nx = 12
			}
			maxRight = max(maxRight, nx+w+16)
			layout.SeqItems = append(layout.SeqItems, SeqItemLayout{
				Item:      it,
				Y:         curY,
				NoteRect:  ui.Rect{X: nx, Y: curY, W: w, H: h},
				NoteLines: lines,
			})
			itemBotY[i] = curY + h
			curY += h + 18
			continue
		}

		// Message row
		fx := centerX[partIdx[it.From]]
		tx := centerX[partIdx[it.To]]
		isSelf := it.From == it.To
		_, lw, lh := measureMultilineText(it.Label, msgFont, 2)

		if isSelf {
			loopH := max(26, lh+12)
			layout.SeqItems = append(layout.SeqItems, SeqItemLayout{
				Item:      it,
				Y:         curY + 8,
				FromX:     fx,
				ToX:       fx,
				IsSelf:    true,
				SelfLoopH: loopH,
			})
			maxRight = max(maxRight, fx+56+lw)
			itemBotY[i] = curY + 8 + loopH
			curY += loopH + 26
		} else {
			arrowY := curY + max(16, lh+4)
			layout.SeqItems = append(layout.SeqItems, SeqItemLayout{
				Item:  it,
				Y:     arrowY,
				FromX: fx,
				ToX:   tx,
			})
			itemBotY[i] = arrowY + 8
			curY = arrowY + 24
		}
	}
	itemTopY[len(diag.SeqItems)] = curY
	itemBotY[len(diag.SeqItems)] = curY

	// Compute loop/alt/opt frame boxes cleanly separated from adjacent sibling blocks.
	for _, blk := range diag.SeqBlocks {
		startI := max(0, min(blk.StartIndex, len(diag.SeqItems)))
		endI := max(startI, min(blk.EndIndex, len(diag.SeqItems)))
		minP, maxP := np-1, 0
		for i := startI; i < endI; i++ {
			it := diag.SeqItems[i]
			if it.Kind == SeqMessage {
				a, b := partIdx[it.From], partIdx[it.To]
				minP = min(minP, min(a, b))
				maxP = max(maxP, max(a, b))
			} else if it.Kind == SeqNote {
				a := partIdx[it.OverA]
				minP = min(minP, a)
				maxP = max(maxP, a)
				if it.OverB != "" {
					b := partIdx[it.OverB]
					minP = min(minP, b)
					maxP = max(maxP, b)
				}
			}
		}
		if minP > maxP {
			minP, maxP = 0, np-1
		}
		inset := float32(blk.Depth) * 8
		bx := max(10, centerX[minP]-boxW[minP]/2-12+inset)
		bx2 := centerX[maxP] + boxW[maxP]/2 + 12 - inset
		if bx2 < bx+140 {
			bx2 = bx + 140
		}
		by := itemTopY[startI] - 24
		by2 := itemTopY[endI] - 12
		if endI > startI {
			by2 = itemBotY[endI-1] + 10
		}
		if by2 < by+42 {
			by2 = by + 42
		}

		sb := SeqBlockLayout{
			Block: blk,
			X:     bx,
			Y:     by,
			W:     bx2 - bx,
			H:     by2 - by,
		}
		for _, dv := range blk.Dividers {
			di := max(startI, min(dv.ItemIndex, len(diag.SeqItems)))
			sb.DivYs = append(sb.DivYs, itemTopY[di]-18)
			sb.DivTexts = append(sb.DivTexts, dv.Label)
		}
		maxRight = max(maxRight, bx2+12)
		layout.SeqBlocks = append(layout.SeqBlocks, sb)
	}

	lifelineBottom := curY + 14
	bottomBoxY := lifelineBottom

	layout.Participants = make([]SeqParticipantLayout, np)
	for i, p := range diag.Participants {
		layout.Participants[i] = SeqParticipantLayout{
			Participant: p,
			CenterX:     centerX[i],
			TopY:        topY + (maxHeaderH - boxH[i]),
			BottomY:     bottomBoxY,
			BoxW:        boxW[i],
			BoxH:        boxH[i],
			LifelineY0:  lifelineTop,
			LifelineY1:  lifelineBottom,
		}
	}

	layout.Width = max(180, maxRight+margin)
	layout.Height = max(120, bottomBoxY+maxHeaderH+margin)
	return layout
}

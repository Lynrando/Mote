package whiteboard

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/ui/renderers"
)

const (
	mermaidRankGap    = 96.0
	mermaidSiblingGap = 36.0
	mermaidFramePadX  = 32.0
	mermaidFramePadT  = 44.0
	mermaidFramePadB  = 32.0
)

func unwrapMermaidFence(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	firstNL := strings.IndexByte(s, '\n')
	if firstNL < 0 {
		return s
	}
	header := strings.ToLower(strings.TrimSpace(s[3:firstNL]))
	if header != "" && header != "mermaid" {
		return s
	}
	body := strings.TrimSpace(s[firstNL+1:])
	if strings.HasSuffix(body, "```") {
		body = strings.TrimSpace(body[:len(body)-3])
	}
	return body
}

func compactMermaidMetaToken(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch ch {
		case ' ', '\t', '\r', '\n', '\'', '"':
			continue
		default:
			if ch >= 'A' && ch <= 'Z' {
				ch += 'a' - 'A'
			}
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func hasMermaidCurveValue(compact, val string) bool {
	needle := "curve:" + val
	idx := strings.Index(compact, needle)
	if idx < 0 {
		return false
	}
	end := idx + len(needle)
	if end < len(compact) && compact[end] >= 'a' && compact[end] <= 'z' {
		return false
	}
	return true
}

func isOrthoCurveMeta(meta string) bool {
	compact := compactMermaidMetaToken(meta)
	for _, val := range []string{"stepbefore", "stepafter", "step", "orthogonal", "ortho", "elbow"} {
		if hasMermaidCurveValue(compact, val) {
			return true
		}
	}
	return false
}

func hasMermaidOrthoCurveDirective(source string) bool {
	s := strings.ReplaceAll(source, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	rem := s
	for {
		start := strings.Index(rem, "%%{")
		if start < 0 {
			break
		}
		after := rem[start+3:]
		end := strings.Index(after, "}%%")
		if end < 0 {
			break
		}
		if isOrthoCurveMeta(after[:end]) {
			return true
		}
		rem = after[end+3:]
	}

	trimmed := strings.TrimLeft(s, " \t\n")
	if strings.HasPrefix(trimmed, "---\n") {
		rest := trimmed[4:]
		if end := strings.Index(rest, "\n---"); end >= 0 {
			if isOrthoCurveMeta(rest[:end]) {
				return true
			}
		}
	}
	return false
}

// MermaidToScene converts Mermaid flowchart/graph (TD/TB/LR/RL/BT), stateDiagram, mindmap,
// classDiagram,erDiagram, or sequenceDiagram source text into a positioned SceneJSON v1 Scene
// with ElementFrame subgraphs and magnetically bound connectors.
func MermaidToScene(source string) (Scene, error) {
	cleaned := unwrapMermaidFence(source)
	if strings.TrimSpace(cleaned) == "" {
		return Scene{}, fmt.Errorf("empty mermaid diagram")
	}

	diag := renderers.ParseMermaid(cleaned)
	if diag == nil {
		return Scene{}, fmt.Errorf("failed to parse mermaid diagram")
	}
	if diag.Error != "" {
		return Scene{}, fmt.Errorf("invalid mermaid diagram: %s", diag.Error)
	}

	orthoRouting := hasMermaidOrthoCurveDirective(cleaned)

	switch diag.Kind {
	case renderers.MermaidFlowchart, renderers.MermaidState, renderers.MermaidClass, renderers.MermaidER:
		return convertGraphMermaidToSceneWithRouting(diag, orthoRouting)
	case renderers.MermaidMindmap:
		return convertMindmapMermaidToScene(diag)
	case renderers.MermaidSequence:
		return convertSequenceMermaidToScene(diag)
	default:
		return Scene{}, fmt.Errorf("unsupported mermaid diagram kind for canvas conversion: %s", diag.Kind.Label())
	}
}

func formatMermaidNodeText(kind renderers.MermaidKind, n *renderers.MermaidNode) string {
	if n == nil {
		return ""
	}
	if kind == renderers.MermaidState && (n.Shape == renderers.ShapeStateStart || n.Shape == renderers.ShapeStateEnd) {
		return "[*]"
	}
	base := strings.TrimSpace(n.Label)
	if base == "" {
		base = strings.TrimSpace(n.ID)
	}
	var lines []string
	if n.Stereotype != "" {
		lines = append(lines, "<<"+strings.TrimSpace(n.Stereotype)+">>")
	}
	if base != "" {
		lines = append(lines, base)
	}
	for _, d := range n.Details {
		if t := strings.TrimSpace(d); t != "" {
			lines = append(lines, t)
		}
	}
	for _, f := range n.Fields {
		if t := strings.TrimSpace(f); t != "" {
			lines = append(lines, t)
		}
	}
	for _, m := range n.Methods {
		if t := strings.TrimSpace(m); t != "" {
			lines = append(lines, t)
		}
	}
	for _, attr := range n.ERAttrs {
		part := strings.TrimSpace(attr.Type + " " + attr.Name)
		if len(attr.Keys) > 0 {
			part += " " + strings.Join(attr.Keys, ",")
		}
		if part != "" {
			lines = append(lines, part)
		}
	}
	return strings.Join(lines, "\n")
}

func buildElementFromMermaidNode(kind renderers.MermaidKind, n *renderers.MermaidNode) Element {
	txt := formatMermaidNodeText(kind, n)
	rawLines := strings.Split(strings.ReplaceAll(txt, "\r\n", "\n"), "\n")
	maxLineW := 0.0
	for _, ln := range rawLines {
		if w := MeasureApproxTextWidth(ln, 14); w > maxLineW {
			maxLineW = w
		}
	}
	w := clampFloat(math.Ceil(maxLineW)+48, 144, 340)
	h := clampFloat(math.Ceil(float64(max(1, len(rawLines)))*20)+36, 68, 280)

	elType := ElementRect
	var crPtr *float64
	fillColor := "paper"
	strokeColor := "ink"

	switch n.Shape {
	case renderers.ShapeDiamond, renderers.ShapeHexagon:
		elType = ElementDiamond
		w = math.Max(156, math.Ceil(w*1.25))
		h = math.Max(96, h+16)
		fillColor = "tint-amber"
	case renderers.ShapeCircle, renderers.ShapeCloud:
		elType = ElementEllipse
		side := clampFloat(math.Max(w, h), 92, 210)
		w, h = side, side
	case renderers.ShapeStateStart, renderers.ShapeStateEnd:
		elType = ElementEllipse
		w, h = 48, 48
		fillColor = "tint-gray"
	case renderers.ShapeRound, renderers.ShapeStadium, renderers.ShapeState:
		elType = ElementRect
		cr := 24.0
		crPtr = &cr
	default:
		elType = ElementRect
		cr := 6.0
		crPtr = &cr
	}

	return Element{
		ID:           NewElementID(string(elType)),
		Type:         elType,
		Width:        SnapToGrid(w, true),
		Height:       SnapToGrid(h, true),
		StrokeColor:  strokeColor,
		FillColor:    fillColor,
		StrokeWidth:  2,
		StrokeStyle:  StrokeSolid,
		Opacity:      1,
		CornerRadius: crPtr,
		Text:         txt,
		geomVersion:  nextElementGeomVersion(),
	}
}

type layoutBoxItem struct {
	id     string
	width  float64
	height float64
	x      float64
	y      float64
}

// layoutDirectedBoxes positions items cleanly along dir (DirLR, DirRL, DirTD, DirBT) starting at (originX, originY).
func layoutDirectedBoxes(items []*layoutBoxItem, edges [][2]string, dir renderers.MermaidDirection, originX, originY float64) {
	if len(items) == 0 {
		return
	}
	byID := make(map[string]*layoutBoxItem, len(items))
	order := make([]string, 0, len(items))
	for _, it := range items {
		byID[it.id] = it
		order = append(order, it.id)
	}

	outAdj := make(map[string][]string, len(items))
	seen := make(map[[2]string]bool, len(edges))
	for _, e := range edges {
		u, v := e[0], e[1]
		if u == "" || v == "" || u == v || byID[u] == nil || byID[v] == nil {
			continue
		}
		pair := [2]string{u, v}
		if !seen[pair] {
			seen[pair] = true
			outAdj[u] = append(outAdj[u], v)
		}
	}

	// Build acyclic DAG via DFS to handle cycles safely.
	color := make(map[string]uint8, len(items))
	dagOut := make(map[string][]string, len(items))
	dagIn := make(map[string][]string, len(items))
	inDeg := make(map[string]int, len(items))
	var dfs func(u string)
	dfs = func(u string) {
		color[u] = 1
		for _, v := range outAdj[u] {
			if color[v] == 1 {
				continue
			}
			dagOut[u] = append(dagOut[u], v)
			dagIn[v] = append(dagIn[v], u)
			inDeg[v]++
			if color[v] == 0 {
				dfs(v)
			}
		}
		color[u] = 2
	}
	for _, id := range order {
		if color[id] == 0 {
			dfs(id)
		}
	}

	rank := make(map[string]int, len(items))
	var q []string
	for _, id := range order {
		if inDeg[id] == 0 {
			q = append(q, id)
		}
	}
	for len(q) > 0 {
		u := q[0]
		q = q[1:]
		for _, v := range dagOut[u] {
			if rank[u]+1 > rank[v] {
				rank[v] = rank[u] + 1
			}
			inDeg[v]--
			if inDeg[v] == 0 {
				q = append(q, v)
			}
		}
	}

	maxRank := 0
	for _, id := range order {
		if rank[id] > maxRank {
			maxRank = rank[id]
		}
	}
	layers := make([][]string, maxRank+1)
	for _, id := range order {
		r := rank[id]
		layers[r] = append(layers[r], id)
	}

	// Crossing reduction via 2 barycenter sweeps.
	posInLayer := make(map[string]int, len(items))
	refreshPos := func() {
		for _, layer := range layers {
			for idx, id := range layer {
				posInLayer[id] = idx
			}
		}
	}
	refreshPos()
	for sweep := 0; sweep < 2; sweep++ {
		for r := 1; r <= maxRank; r++ {
			bary := make(map[string]float64, len(layers[r]))
			for idx, id := range layers[r] {
				preds := dagIn[id]
				if len(preds) == 0 {
					bary[id] = float64(idx)
					continue
				}
				sum := 0.0
				for _, p := range preds {
					sum += float64(posInLayer[p])
				}
				bary[id] = sum / float64(len(preds))
			}
			sort.SliceStable(layers[r], func(i, j int) bool {
				return bary[layers[r][i]] < bary[layers[r][j]]
			})
			refreshPos()
		}
		for r := maxRank - 1; r >= 0; r-- {
			bary := make(map[string]float64, len(layers[r]))
			for idx, id := range layers[r] {
				succs := dagOut[id]
				if len(succs) == 0 {
					bary[id] = float64(idx)
					continue
				}
				sum := 0.0
				for _, s := range succs {
					sum += float64(posInLayer[s])
				}
				bary[id] = sum / float64(len(succs))
			}
			sort.SliceStable(layers[r], func(i, j int) bool {
				return bary[layers[r][i]] < bary[layers[r][j]]
			})
			refreshPos()
		}
	}

	horizontal := dir == renderers.DirLR || dir == renderers.DirRL
	if horizontal {
		orderedRanks := make([]int, maxRank+1)
		for i := 0; i <= maxRank; i++ {
			if dir == renderers.DirRL {
				orderedRanks[i] = maxRank - i
			} else {
				orderedRanks[i] = i
			}
		}
		colSpan := make([]float64, maxRank+1)
		maxColH := 0.0
		for _, r := range orderedRanks {
			h := 0.0
			for i, id := range layers[r] {
				if i > 0 {
					h += mermaidSiblingGap
				}
				h += byID[id].height
			}
			colSpan[r] = h
			if h > maxColH {
				maxColH = h
			}
		}
		curX := originX
		for _, r := range orderedRanks {
			maxW := 80.0
			for _, id := range layers[r] {
				if byID[id].width > maxW {
					maxW = byID[id].width
				}
			}
			curY := originY + (maxColH-colSpan[r])*0.5
			for _, id := range layers[r] {
				it := byID[id]
				it.x = SnapToGrid(curX, true)
				it.y = SnapToGrid(curY, true)
				curY = it.y + it.height + mermaidSiblingGap
			}
			curX += maxW + mermaidRankGap
		}
		return
	}

	// Vertical flow (DirTD or DirBT)
	orderedRanks := make([]int, maxRank+1)
	for i := 0; i <= maxRank; i++ {
		if dir == renderers.DirBT {
			orderedRanks[i] = maxRank - i
		} else {
			orderedRanks[i] = i
		}
	}
	rowSpan := make([]float64, maxRank+1)
	maxRowW := 0.0
	for _, r := range orderedRanks {
		w := 0.0
		for i, id := range layers[r] {
			if i > 0 {
				w += mermaidSiblingGap
			}
			w += byID[id].width
		}
		rowSpan[r] = w
		if w > maxRowW {
			maxRowW = w
		}
	}
	curY := originY
	for _, r := range orderedRanks {
		maxH := 60.0
		for _, id := range layers[r] {
			if byID[id].height > maxH {
				maxH = byID[id].height
			}
		}
		curX := originX + (maxRowW-rowSpan[r])*0.5
		for _, id := range layers[r] {
			it := byID[id]
			it.x = SnapToGrid(curX, true)
			it.y = SnapToGrid(curY, true)
			curX = it.x + it.width + mermaidSiblingGap
		}
		curY += maxH + mermaidRankGap
	}
}

func pickFacingAnchorsForDir(fromEl, toEl Element, dir renderers.MermaidDirection) (AnchorPosition, AnchorPosition) {
	fromCX := fromEl.X + fromEl.Width*0.5
	fromCY := fromEl.Y + fromEl.Height*0.5
	toCX := toEl.X + toEl.Width*0.5
	toCY := toEl.Y + toEl.Height*0.5
	dx := toCX - fromCX
	dy := toCY - fromCY

	switch dir {
	case renderers.DirLR:
		if fromEl.X+fromEl.Width <= toEl.X+12 {
			return AnchorRight, AnchorLeft
		}
	case renderers.DirRL:
		if toEl.X+toEl.Width <= fromEl.X+12 {
			return AnchorLeft, AnchorRight
		}
	case renderers.DirTD:
		if fromEl.Y+fromEl.Height <= toEl.Y+12 {
			return AnchorBottom, AnchorTop
		}
	case renderers.DirBT:
		if toEl.Y+toEl.Height <= fromEl.Y+12 {
			return AnchorTop, AnchorBottom
		}
	}

	if math.Abs(dx) >= math.Abs(dy) {
		if dx >= 0 {
			return AnchorRight, AnchorLeft
		}
		return AnchorLeft, AnchorRight
	}
	if dy >= 0 {
		return AnchorBottom, AnchorTop
	}
	return AnchorTop, AnchorBottom
}

func convertGraphMermaidToScene(diag *renderers.MermaidDiagram) (Scene, error) {
	return convertGraphMermaidToSceneWithRouting(diag, false)
}

func convertGraphMermaidToSceneWithRouting(diag *renderers.MermaidDiagram, orthoRouting bool) (Scene, error) {
	if len(diag.Nodes) == 0 && len(diag.Subgraphs) == 0 {
		return Scene{}, fmt.Errorf("mermaid diagram contains no nodes")
	}

	nodeElemByMID := make(map[string]*Element, len(diag.Nodes))
	orderedNodeMIDs := make([]string, 0, len(diag.Nodes))
	nodeSG := make(map[string]string, len(diag.Nodes))

	sgByID := make(map[string]*renderers.MermaidSubgraph, len(diag.Subgraphs))
	for _, sg := range diag.Subgraphs {
		sgByID[sg.ID] = sg
	}

	for _, n := range diag.Nodes {
		el := buildElementFromMermaidNode(diag.Kind, n)
		nodeElemByMID[n.ID] = &el
		orderedNodeMIDs = append(orderedNodeMIDs, n.ID)
		if n.SubgraphID != "" && sgByID[n.SubgraphID] != nil {
			nodeSG[n.ID] = n.SubgraphID
		}
	}

	frameBySGID := make(map[string]*Element, len(diag.Subgraphs))
	sgDescNodes := make(map[string][]string, len(diag.Subgraphs))
	sgDescFrames := make(map[string][]string, len(diag.Subgraphs))

	// Find which direct child of containerID ("node:<mID>" or "sg:<sgID>") owns mID.
	directChildKey := func(containerID, mID string) string {
		curSG := nodeSG[mID]
		if curSG == containerID {
			return "node:" + mID
		}
		visited := make(map[string]bool)
		for curSG != "" && !visited[curSG] {
			visited[curSG] = true
			sg := sgByID[curSG]
			if sg == nil {
				return ""
			}
			if sg.Parent == containerID {
				return "sg:" + curSG
			}
			curSG = sg.Parent
		}
		return ""
	}

	var layoutContainer func(containerID string, originX, originY float64)
	layoutContainer = func(containerID string, originX, originY float64) {
		// 1. Recursively lay out child subgraphs first in local space.
		var childSGs []*renderers.MermaidSubgraph
		for _, sg := range diag.Subgraphs {
			parent := sg.Parent
			if parent != "" && sgByID[parent] == nil {
				parent = ""
			}
			if parent == containerID {
				layoutContainer(sg.ID, 0, 0)
				childSGs = append(childSGs, sg)
			}
		}

		// 2. Collect direct items in this container.
		var items []*layoutBoxItem
		itemByKey := make(map[string]*layoutBoxItem)
		for _, sg := range childSGs {
			fr := frameBySGID[sg.ID]
			key := "sg:" + sg.ID
			it := &layoutBoxItem{id: key, width: fr.Width, height: fr.Height}
			items = append(items, it)
			itemByKey[key] = it
		}
		for _, mID := range orderedNodeMIDs {
			if nodeSG[mID] == containerID {
				el := nodeElemByMID[mID]
				key := "node:" + mID
				it := &layoutBoxItem{id: key, width: el.Width, height: el.Height}
				items = append(items, it)
				itemByKey[key] = it
			}
		}

		// 3. Project edges onto direct child items of this container.
		var projectedEdges [][2]string
		for _, e := range diag.Edges {
			ku := directChildKey(containerID, e.From)
			kv := directChildKey(containerID, e.To)
			if ku != "" && kv != "" && ku != kv && itemByKey[ku] != nil && itemByKey[kv] != nil {
				projectedEdges = append(projectedEdges, [2]string{ku, kv})
			}
		}

		layoutDirectedBoxes(items, projectedEdges, diag.Direction, originX, originY)

		// 4. Apply item positions to nodes and translate child subgraph hierarchies.
		for _, sg := range childSGs {
			key := "sg:" + sg.ID
			it := itemByKey[key]
			fr := frameBySGID[sg.ID]
			dx := it.x - fr.X
			dy := it.y - fr.Y
			fr.X += dx
			fr.Y += dy
			for _, descNode := range sgDescNodes[sg.ID] {
				ne := nodeElemByMID[descNode]
				ne.X += dx
				ne.Y += dy
			}
			for _, descSG := range sgDescFrames[sg.ID] {
				df := frameBySGID[descSG]
				df.X += dx
				df.Y += dy
			}
			if containerID != "" {
				sgDescFrames[containerID] = append(sgDescFrames[containerID], sg.ID)
				sgDescFrames[containerID] = append(sgDescFrames[containerID], sgDescFrames[sg.ID]...)
				sgDescNodes[containerID] = append(sgDescNodes[containerID], sgDescNodes[sg.ID]...)
			}
		}
		for _, mID := range orderedNodeMIDs {
			if nodeSG[mID] == containerID {
				it := itemByKey["node:"+mID]
				ne := nodeElemByMID[mID]
				ne.X = it.x
				ne.Y = it.y
				if containerID != "" {
					sgDescNodes[containerID] = append(sgDescNodes[containerID], mID)
				}
			}
		}

		// 5. Wrap non-root container in an ElementFrame enclosing all direct items.
		if containerID != "" {
			sg := sgByID[containerID]
			title := strings.TrimSpace(sg.Title)
			if title == "" {
				title = sg.ID
			}
			var fx, fy, fw, fh float64
			if len(items) == 0 {
				fx, fy, fw, fh = originX, originY, 260, 160
			} else {
				minX, minY := math.MaxFloat64, math.MaxFloat64
				maxX, maxY := -math.MaxFloat64, -math.MaxFloat64
				for _, it := range items {
					if it.x < minX {
						minX = it.x
					}
					if it.y < minY {
						minY = it.y
					}
					if it.x+it.width > maxX {
						maxX = it.x + it.width
					}
					if it.y+it.height > maxY {
						maxY = it.y + it.height
					}
				}
				fx = SnapToGrid(minX-mermaidFramePadX, true)
				fy = SnapToGrid(minY-mermaidFramePadT, true)
				fw = SnapToGrid((maxX-minX)+mermaidFramePadX*2, true)
				fh = SnapToGrid((maxY-minY)+mermaidFramePadT+mermaidFramePadB, true)
			}
			frame := Element{
				ID:          NewElementID("frame"),
				Type:        ElementFrame,
				X:           fx,
				Y:           fy,
				Width:       math.Max(180, fw),
				Height:      math.Max(120, fh),
				StrokeColor: "ink",
				FillColor:   "transparent",
				StrokeWidth: 1.5,
				StrokeStyle: StrokeDashed,
				Opacity:     1,
				Title:       title,
				geomVersion: nextElementGeomVersion(),
			}
			frameBySGID[containerID] = &frame
		}
	}

	layoutContainer("", 80, 80)

	scene := DefaultScene()
	for _, sg := range diag.Subgraphs {
		if fr := frameBySGID[sg.ID]; fr != nil {
			scene.Elements = append(scene.Elements, *fr)
		}
	}
	for _, mID := range orderedNodeMIDs {
		if el := nodeElemByMID[mID]; el != nil {
			scene.Elements = append(scene.Elements, *el)
		}
	}

	for _, edge := range diag.Edges {
		fromEl := nodeElemByMID[edge.From]
		toEl := nodeElemByMID[edge.To]
		if fromEl == nil || toEl == nil {
			continue
		}
		hasStart := edge.StartMarker != renderers.MarkerNone
		hasEnd := edge.EndMarker != renderers.MarkerNone
		elType := ElementArrow
		if !hasStart && !hasEnd {
			elType = ElementLine
		}
		startHead := ArrowheadNone
		if hasStart {
			startHead = ArrowheadArrow
		}
		endHead := ArrowheadNone
		if hasEnd {
			endHead = ArrowheadArrow
		}
		style := StrokeSolid
		if edge.Line == renderers.EdgeLineDotted {
			style = StrokeDashed
		}
		sw := 2.0
		if edge.Line == renderers.EdgeLineThick {
			sw = 3.5
		}

		fromAnchor, toAnchor := pickFacingAnchorsForDir(*fromEl, *toEl, diag.Direction)
		if fromEl.ID == toEl.ID {
			fromAnchor, toAnchor = AnchorRight, AnchorBottom
		}
		startPt := GetElementAnchorPoint(*fromEl, fromAnchor)
		endPt := GetElementAnchorPoint(*toEl, toAnchor)
		b := ComputeConnectorBounds(startPt, endPt)

		routing := RoutingStraight
		if orthoRouting {
			routing = RoutingOrthogonal
		} else if fromEl.ID == toEl.ID {
			routing = RoutingCurved
		}

		conn := Element{
			ID:             NewElementID(string(elType)),
			Type:           elType,
			X:              b.X,
			Y:              b.Y,
			Width:          b.Width,
			Height:         b.Height,
			StrokeColor:    "ink",
			FillColor:      "transparent",
			StrokeWidth:    sw,
			StrokeStyle:    style,
			Opacity:        1,
			StartPoint:     startPt,
			EndPoint:       endPt,
			StartBinding:   &ArrowBinding{ElementID: fromEl.ID, Anchor: fromAnchor},
			EndBinding:     &ArrowBinding{ElementID: toEl.ID, Anchor: toAnchor},
			Routing:        routing,
			Label:          strings.TrimSpace(edge.Label),
			StartArrowhead: startHead,
			EndArrowhead:   endHead,
			geomVersion:    nextElementGeomVersion(),
		}
		scene.Elements = append(scene.Elements, conn)
	}

	SyncBoundConnectors(scene.Elements, nil)
	return scene, nil
}

func convertMindmapMermaidToScene(diag *renderers.MermaidDiagram) (Scene, error) {
	if diag.MindmapRoot == nil {
		return Scene{}, fmt.Errorf("mindmap contains no root node")
	}

	type mmBuild struct {
		node     *renderers.MindmapNode
		el       Element
		spanH    float64
		children []*mmBuild
	}

	var measure func(n *renderers.MindmapNode, isRoot bool) *mmBuild
	measure = func(n *renderers.MindmapNode, isRoot bool) *mmBuild {
		mn := &renderers.MermaidNode{
			ID:    n.ID,
			Label: n.Label,
			Shape: n.Shape,
		}
		if n.Shape == renderers.ShapePlain {
			mn.Shape = renderers.ShapeRound
		}
		el := buildElementFromMermaidNode(renderers.MermaidMindmap, mn)
		if isRoot {
			el.FillColor = "tint-blue"
			el.StrokeColor = "blue"
		}
		b := &mmBuild{node: n, el: el}
		childrenSum := 0.0
		for i, ch := range n.Children {
			cb := measure(ch, false)
			b.children = append(b.children, cb)
			if i > 0 {
				childrenSum += mindmapSiblingGapY
			}
			childrenSum += cb.spanH
		}
		b.spanH = math.Max(el.Height, childrenSum)
		return b
	}

	rootBuild := measure(diag.MindmapRoot, true)
	var elems []Element
	var arrows []Element

	var place func(b *mmBuild, x, topY float64) string
	place = func(b *mmBuild, x, topY float64) string {
		b.el.X = SnapToGrid(x, true)
		b.el.Y = SnapToGrid(topY+(b.spanH-b.el.Height)*0.5, true)
		myEl := b.el
		elems = append(elems, myEl)

		if len(b.children) > 0 {
			childrenH := 0.0
			for i, cb := range b.children {
				if i > 0 {
					childrenH += mindmapSiblingGapY
				}
				childrenH += cb.spanH
			}
			curTop := topY + (b.spanH-childrenH)*0.5
			childX := myEl.X + myEl.Width + mindmapChildOffsetX
			for _, cb := range b.children {
				childID := place(cb, childX, curTop)
				curTop += cb.spanH + mindmapSiblingGapY

				arrows = append(arrows, Element{
					ID:             NewElementID("arrow"),
					Type:           ElementArrow,
					StrokeColor:    "ink",
					FillColor:      "transparent",
					StrokeWidth:    2,
					StrokeStyle:    StrokeSolid,
					Opacity:        1,
					StartBinding:   &ArrowBinding{ElementID: myEl.ID, Anchor: AnchorRight},
					EndBinding:     &ArrowBinding{ElementID: childID, Anchor: AnchorLeft},
					Routing:        RoutingCurved,
					StartArrowhead: ArrowheadNone,
					EndArrowhead:   ArrowheadArrow,
					geomVersion:    nextElementGeomVersion(),
				})
			}
		}
		return myEl.ID
	}

	place(rootBuild, 80, 80)
	scene := DefaultScene()
	scene.Elements = append(scene.Elements, elems...)
	scene.Elements = append(scene.Elements, arrows...)
	SyncBoundConnectors(scene.Elements, nil)
	return scene, nil
}

func convertSequenceMermaidToScene(diag *renderers.MermaidDiagram) (Scene, error) {
	if len(diag.Participants) == 0 {
		return Scene{}, fmt.Errorf("sequence diagram contains no participants")
	}
	scene := DefaultScene()
	partElemByID := make(map[string]Element, len(diag.Participants))
	curX := 80.0
	for _, p := range diag.Participants {
		lbl := strings.TrimSpace(p.Label)
		if lbl == "" {
			lbl = p.ID
		}
		cr := 10.0
		w := SnapToGrid(clampFloat(MeasureApproxTextWidth(lbl, 14)+48, 144, 280), true)
		el := Element{
			ID:           NewElementID("rect"),
			Type:         ElementRect,
			X:            curX,
			Y:            80,
			Width:        w,
			Height:       68,
			StrokeColor:  "ink",
			FillColor:    "paper",
			StrokeWidth:  2,
			StrokeStyle:  StrokeSolid,
			Opacity:      1,
			CornerRadius: &cr,
			Text:         lbl,
			geomVersion:  nextElementGeomVersion(),
		}
		scene.Elements = append(scene.Elements, el)
		partElemByID[p.ID] = el
		curX += w + 96
	}
	for _, item := range diag.SeqItems {
		if item.Kind != renderers.SeqMessage {
			continue
		}
		fromEl, okFrom := partElemByID[item.From]
		toEl, okTo := partElemByID[item.To]
		if !okFrom || !okTo {
			continue
		}
		fromAnchor, toAnchor := AnchorRight, AnchorLeft
		if fromEl.X > toEl.X {
			fromAnchor, toAnchor = AnchorLeft, AnchorRight
		} else if fromEl.ID == toEl.ID {
			fromAnchor, toAnchor = AnchorBottom, AnchorRight
		}
		style := StrokeSolid
		if item.Line == renderers.EdgeLineDotted {
			style = StrokeDashed
		}
		conn := Element{
			ID:             NewElementID("arrow"),
			Type:           ElementArrow,
			StrokeColor:    "ink",
			FillColor:      "transparent",
			StrokeWidth:    2,
			StrokeStyle:    style,
			Opacity:        1,
			StartBinding:   &ArrowBinding{ElementID: fromEl.ID, Anchor: fromAnchor},
			EndBinding:     &ArrowBinding{ElementID: toEl.ID, Anchor: toAnchor},
			Routing:        RoutingCurved,
			Label:          strings.TrimSpace(item.Label),
			StartArrowhead: ArrowheadNone,
			EndArrowhead:   ArrowheadArrow,
			geomVersion:    nextElementGeomVersion(),
		}
		scene.Elements = append(scene.Elements, conn)
	}
	SyncBoundConnectors(scene.Elements, nil)
	return scene, nil
}

// --- Scene -> Mermaid Serialization ---

var mermaidReservedKeywords = map[string]bool{
	"end": true, "subgraph": true, "graph": true, "flowchart": true,
	"direction": true, "style": true, "class": true, "classdef": true,
	"click": true, "linkstyle": true, "td": true, "tb": true,
	"lr": true, "rl": true, "bt": true,
}

func sanitizeMermaidIdentifier(raw, prefix string, seq int, used map[string]bool) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else if r == '-' {
			b.WriteByte('_')
		}
	}
	cand := strings.Trim(b.String(), "_")
	if cand == "" || unicode.IsDigit(rune(cand[0])) || mermaidReservedKeywords[strings.ToLower(cand)] {
		if cand == "" {
			cand = fmt.Sprintf("%s_%d", prefix, seq)
		} else {
			cand = prefix + "_" + cand
		}
	}
	base := cand
	suffix := 2
	for used[cand] {
		cand = fmt.Sprintf("%s_%d", base, suffix)
		suffix++
	}
	used[cand] = true
	return cand
}

func escapeMermaidQuotedLabel(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, `"`, `'`)
	s = strings.ReplaceAll(s, "\n", "<br/>")
	return s
}

func escapeMermaidEdgeLabel(raw string) string {
	s := escapeMermaidQuotedLabel(raw)
	s = strings.ReplaceAll(s, "|", "/")
	return s
}

func isMermaidSerializableNode(el Element) bool {
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText, ElementNoteCard, ElementImage:
		return true
	default:
		return false
	}
}

func formatMermaidNodeDeclaration(mID string, el Element) string {
	var label string
	switch el.Type {
	case ElementNoteCard:
		label = strings.TrimSpace(el.Title)
		if label == "" {
			label = "Untitled"
		}
	case ElementImage:
		label = strings.TrimSpace(el.Alt)
		if label == "" {
			label = "Image"
		}
	default:
		label = strings.TrimSpace(el.Text)
		if label == "" {
			label = mID
		}
	}
	esc := escapeMermaidQuotedLabel(label)
	switch el.Type {
	case ElementDiamond:
		return fmt.Sprintf(`%s{"%s"}`, mID, esc)
	case ElementEllipse:
		return fmt.Sprintf(`%s(("%s"))`, mID, esc)
	case ElementRect:
		if el.CornerRadius != nil && *el.CornerRadius >= 18 {
			return fmt.Sprintf(`%s("%s")`, mID, esc)
		}
		return fmt.Sprintf(`%s["%s"]`, mID, esc)
	default:
		return fmt.Sprintf(`%s["%s"]`, mID, esc)
	}
}

func mermaidDistancePointToRect(pt Point, r RectBounds) float64 {
	var dx, dy float64
	if pt.X < r.X {
		dx = r.X - pt.X
	} else if pt.X > r.X+r.Width {
		dx = pt.X - (r.X + r.Width)
	}
	if pt.Y < r.Y {
		dy = r.Y - pt.Y
	} else if pt.Y > r.Y+r.Height {
		dy = pt.Y - (r.Y + r.Height)
	}
	return math.Hypot(dx, dy)
}

// SceneToMermaid serializes whiteboard shapes, stickies, text nodes, note cards, ElementFrames
// (as subgraphs containing spatially enclosed elements), and bound or endpoint-adjacent
// ElementArrow/ElementLine connectors (preserving labels, dashed vs solid stroke styles, and
// orthogonal routing directives) into valid Mermaid flowchart code.
func SceneToMermaid(scene Scene) string {
	frames := OrderedFrames(scene.Elements)
	var nodes []Element
	var conns []Element
	for _, el := range scene.Elements {
		if isMermaidSerializableNode(el) {
			nodes = append(nodes, el)
		} else if el.Type == ElementArrow || el.Type == ElementLine {
			conns = append(conns, el)
		}
	}

	byID := indexElements(scene.Elements)

	// Infer LR vs TD from dominant connector orientation (counting both start/end anchors and chord delta).
	horizVotes := 0
	vertVotes := 0
	for _, c := range conns {
		start, end := ResolveConnectorEndpoints(c, byID)
		if c.StartBinding != nil {
			switch c.StartBinding.Anchor {
			case AnchorLeft, AnchorRight:
				horizVotes++
			case AnchorTop, AnchorBottom:
				vertVotes++
			}
		}
		if c.EndBinding != nil {
			switch c.EndBinding.Anchor {
			case AnchorLeft, AnchorRight:
				horizVotes++
			case AnchorTop, AnchorBottom:
				vertVotes++
			}
		}
		if math.Abs(end.X-start.X) >= math.Abs(end.Y-start.Y) {
			horizVotes++
		} else {
			vertVotes++
		}
	}
	dir := "LR"
	if vertVotes > horizVotes {
		dir = "TD"
	}

	usedIDs := make(map[string]bool, len(nodes)+len(frames))
	frameMID := make(map[string]string, len(frames))
	for i, fr := range frames {
		frameMID[fr.ID] = sanitizeMermaidIdentifier(fr.ID, "sg", i+1, usedIDs)
	}
	nodeMID := make(map[string]string, len(nodes))
	for i, nd := range nodes {
		nodeMID[nd.ID] = sanitizeMermaidIdentifier(nd.ID, "n", i+1, usedIDs)
	}

	// Sort frames smallest-area first to find tightest enclosing frame for each node & nested frame.
	framesByArea := make([]Element, len(frames))
	copy(framesByArea, frames)
	sort.SliceStable(framesByArea, func(i, j int) bool {
		return framesByArea[i].Width*framesByArea[i].Height < framesByArea[j].Width*framesByArea[j].Height
	})

	parentFrameOfFrame := make(map[string]string, len(frames))
	childFramesOf := make(map[string][]Element, len(frames))
	for _, inner := range frames {
		cx := inner.X + inner.Width*0.5
		cy := inner.Y + inner.Height*0.5
		innerArea := inner.Width * inner.Height
		for _, outer := range framesByArea {
			if outer.ID == inner.ID || outer.Width*outer.Height <= innerArea {
				continue
			}
			if cx >= outer.X && cx <= outer.X+outer.Width && cy >= outer.Y && cy <= outer.Y+outer.Height {
				parentFrameOfFrame[inner.ID] = outer.ID
				break
			}
		}
	}
	for _, fr := range frames {
		p := parentFrameOfFrame[fr.ID]
		if p != "" {
			childFramesOf[p] = append(childFramesOf[p], fr)
		}
	}

	nodesInFrame := make(map[string][]Element, len(frames))
	var topNodes []Element
	for _, nd := range nodes {
		cx := nd.X + nd.Width*0.5
		cy := nd.Y + nd.Height*0.5
		enclosingID := ""
		for _, fr := range framesByArea {
			if cx >= fr.X && cx <= fr.X+fr.Width && cy >= fr.Y && cy <= fr.Y+fr.Height {
				enclosingID = fr.ID
				break
			}
		}
		if enclosingID != "" {
			nodesInFrame[enclosingID] = append(nodesInFrame[enclosingID], nd)
		} else {
			topNodes = append(topNodes, nd)
		}
	}

	resolveEndpointMID := func(bind *ArrowBinding, pt Point) string {
		if bind != nil && bind.ElementID != "" {
			if mID, ok := nodeMID[bind.ElementID]; ok {
				return mID
			}
		}
		if hit := FindNearestAnchor(pt, nodes, nil, 24); hit != nil {
			return nodeMID[hit.ElementID]
		}
		bestID := ""
		bestDist := 20.0
		for _, nd := range nodes {
			d := mermaidDistancePointToRect(pt, RectBounds{X: nd.X, Y: nd.Y, Width: nd.Width, Height: nd.Height})
			if d <= bestDist {
				bestDist = d
				bestID = nd.ID
			}
		}
		if bestID != "" {
			return nodeMID[bestID]
		}
		return ""
	}

	type mermaidExportEdge struct {
		fromMID string
		toMID   string
		op      string
		label   string
	}
	exportEdges := make([]mermaidExportEdge, 0, len(conns))
	hasOrthoEdge := false

	for _, c := range conns {
		start, end := ResolveConnectorEndpoints(c, byID)
		fromMID := resolveEndpointMID(c.StartBinding, start)
		toMID := resolveEndpointMID(c.EndBinding, end)
		if fromMID == "" || toMID == "" {
			continue
		}
		if NormalizeConnectorRouting(string(c.Routing)) == RoutingOrthogonal {
			hasOrthoEdge = true
		}
		dashed := c.StrokeStyle == StrokeDashed
		hasStart := c.StartArrowhead == ArrowheadArrow
		hasEnd := c.EndArrowhead == ArrowheadArrow || (c.Type == ElementArrow && c.EndArrowhead != ArrowheadNone)

		if hasStart && !hasEnd {
			fromMID, toMID = toMID, fromMID
			hasStart, hasEnd = false, true
		}

		var op string
		if dashed {
			switch {
			case hasStart && hasEnd:
				op = "<-.->"
			case hasEnd:
				op = "-.->"
			default:
				op = "-.-"
			}
		} else {
			switch {
			case hasStart && hasEnd:
				op = "<-->"
			case hasEnd:
				op = "-->"
			default:
				op = "---"
			}
		}

		exportEdges = append(exportEdges, mermaidExportEdge{
			fromMID: fromMID,
			toMID:   toMID,
			op:      op,
			label:   strings.TrimSpace(c.Label),
		})
	}

	var b strings.Builder
	if hasOrthoEdge {
		b.WriteString("%%{init: {'flowchart': {'curve': 'stepBefore'}}}%%\n")
	}
	fmt.Fprintf(&b, "flowchart %s\n", dir)

	var writeFrame func(fr Element, indent string)
	writeFrame = func(fr Element, indent string) {
		title := strings.TrimSpace(fr.Title)
		if title == "" {
			title = "Frame"
		}
		fmt.Fprintf(&b, "%ssubgraph %s[\"%s\"]\n", indent, frameMID[fr.ID], escapeMermaidQuotedLabel(title))
		childIndent := indent + "  "
		for _, cfr := range childFramesOf[fr.ID] {
			writeFrame(cfr, childIndent)
		}
		for _, nd := range nodesInFrame[fr.ID] {
			fmt.Fprintf(&b, "%s%s\n", childIndent, formatMermaidNodeDeclaration(nodeMID[nd.ID], nd))
		}
		fmt.Fprintf(&b, "%send\n", indent)
	}

	for _, fr := range frames {
		if parentFrameOfFrame[fr.ID] == "" {
			writeFrame(fr, "  ")
		}
	}
	for _, nd := range topNodes {
		fmt.Fprintf(&b, "  %s\n", formatMermaidNodeDeclaration(nodeMID[nd.ID], nd))
	}

	for _, e := range exportEdges {
		if e.label != "" {
			fmt.Fprintf(&b, "  %s %s|\"%s\"| %s\n", e.fromMID, e.op, escapeMermaidEdgeLabel(e.label), e.toMID)
		} else {
			fmt.Fprintf(&b, "  %s %s %s\n", e.fromMID, e.op, e.toMID)
		}
	}

	return strings.TrimRight(b.String(), "\n") + "\n"
}

func (cv *Canvas) hasMermaidContent() bool {
	for i := range cv.scene.Elements {
		el := cv.scene.Elements[i]
		if el.Type == ElementFrame || isMermaidSerializableNode(el) {
			return true
		}
	}
	return false
}

// ExportMermaid serializes the current canvas scene into Mermaid flowchart syntax,
// hydrating attached ElementNoteCard labels with live workspace note titles when available.
func (cv *Canvas) ExportMermaid() string {
	scene := cv.scene
	cv.ensureSceneMeta()
	if cv.sceneHasNoteCards {
		if notes := cv.cachedNotesIndex(); len(notes) > 0 {
			elems := make([]Element, len(scene.Elements))
			copy(elems, scene.Elements)
			for i := range elems {
				if elems[i].Type == ElementNoteCard && elems[i].NoteID != "" {
					if live, ok := notes[elems[i].NoteID]; ok && strings.TrimSpace(live.Title) != "" {
						elems[i].Title = strings.TrimSpace(live.Title)
					}
				}
			}
			scene.Elements = elems
		}
	}
	return SceneToMermaid(scene)
}

// CopyAsMermaid serializes the canvas scene to Mermaid flowchart code, writes it to the
// system clipboard when c is non-nil, emits a single informational toast, and returns the Mermaid code.
func (cv *Canvas) CopyAsMermaid(c *ui.Context) string {
	mermaid := cv.ExportMermaid()
	if c != nil {
		c.Services().WriteClipboard(mermaid)
		cv.hasCopiedClipText = false
	}
	cv.notifyToastInfo("Copied as Mermaid")
	return mermaid
}

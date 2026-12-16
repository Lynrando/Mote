package noteops

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/Lynrando/Mote/internal/mermaid"
)

const (
	wbMermaidRankGap       = 96.0
	wbMermaidSiblingGap    = 36.0
	wbMermaidFramePadX     = 32.0
	wbMermaidFramePadT     = 44.0
	wbMermaidFramePadB     = 32.0
	wbMermaidGridSize      = 16.0
	wbMindmapChildOffsetX  = 112.0
	wbMindmapSiblingGapY   = 32.0
)

func wbSnapToGrid(v float64) float64 {
	return math.Round(v/wbMermaidGridSize) * wbMermaidGridSize
}

func unwrapWBMermaidFence(raw string) string {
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

func compactWBMermaidMetaToken(s string) string {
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

func hasWBMermaidCurveValue(compact, val string) bool {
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

func isWBOrthoCurveMeta(meta string) bool {
	compact := compactWBMermaidMetaToken(meta)
	for _, val := range []string{"stepbefore", "stepafter", "step", "orthogonal", "ortho", "elbow"} {
		if hasWBMermaidCurveValue(compact, val) {
			return true
		}
	}
	return false
}

func hasWBMermaidOrthoCurveDirective(source string) bool {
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
		if isWBOrthoCurveMeta(after[:end]) {
			return true
		}
		rem = after[end+3:]
	}

	trimmed := strings.TrimLeft(s, " \t\n")
	if strings.HasPrefix(trimmed, "---\n") {
		rest := trimmed[4:]
		if end := strings.Index(rest, "\n---"); end >= 0 {
			if isWBOrthoCurveMeta(rest[:end]) {
				return true
			}
		}
	}
	return false
}

// MermaidToWhiteboardScene converts Mermaid diagram source into a positioned SceneJSON v1
// payload and thumbnail SVG with zero GUI package dependencies.
func MermaidToWhiteboardScene(source string) (sceneJSON json.RawMessage, thumbSVG string, elemCount int, err error) {
	elems, err := mermaidToWhiteboardElements(source)
	if err != nil {
		return nil, "", 0, err
	}
	recomputeZIndices(elems)
	doc := parsedSceneDoc{
		Version:  WhiteboardSceneVersion,
		Viewport: WhiteboardViewport{Zoom: 1},
		Elements: elems,
	}
	raw, err := marshalWhiteboardSceneDoc(doc)
	if err != nil {
		return nil, "", 0, err
	}
	thumb := renderWhiteboardThumbnailSVGFromDoc(doc, nil)
	return raw, thumb, len(elems), nil
}

// MergeMermaidIntoWhiteboardScene appends (or replaces when replace is true or existing is empty)
// converted Mermaid diagram elements into an existing whiteboard SceneJSON v1 document.
func MergeMermaidIntoWhiteboardScene(existingSceneJSON json.RawMessage, source string, replace bool) (sceneJSON json.RawMessage, thumbSVG string, elemCount int, err error) {
	newElems, err := mermaidToWhiteboardElements(source)
	if err != nil {
		return nil, "", 0, err
	}
	destDoc, parseErr := parseWhiteboardSceneDoc(existingSceneJSON)
	if parseErr != nil {
		destDoc = parsedSceneDoc{
			Version:  WhiteboardSceneVersion,
			Viewport: WhiteboardViewport{Zoom: 1},
		}
	}
	if replace || len(destDoc.Elements) == 0 {
		destDoc.Elements = newElems
	} else {
		if existBounds, ok1 := wbSceneBounds(destDoc.Elements); ok1 {
			if newBounds, ok2 := wbSceneBounds(newElems); ok2 {
				dx := existBounds.x - newBounds.x
				dy := existBounds.y + existBounds.h + 96 - newBounds.y
				offsetWBElements(newElems, dx, dy)
			}
		}
		destDoc.Elements = append(destDoc.Elements, newElems...)
	}
	recomputeZIndices(destDoc.Elements)
	raw, err := marshalWhiteboardSceneDoc(destDoc)
	if err != nil {
		return nil, "", 0, err
	}
	thumb := renderWhiteboardThumbnailSVGFromDoc(destDoc, nil)
	return raw, thumb, len(destDoc.Elements), nil
}

func offsetWBElements(elems []WhiteboardElement, dx, dy float64) {
	if dx == 0 && dy == 0 {
		return
	}
	for i := range elems {
		el := &elems[i]
		el.X += dx
		el.Y += dy
		switch el.Type {
		case "arrow", "line":
			if el.StartPoint != nil {
				el.StartPoint.X += dx
				el.StartPoint.Y += dy
			}
			if el.EndPoint != nil {
				el.EndPoint.X += dx
				el.EndPoint.Y += dy
			}
		case "pen":
			for j := range el.Points {
				el.Points[j].X += dx
				el.Points[j].Y += dy
			}
		}
	}
}

func mermaidToWhiteboardElements(source string) ([]WhiteboardElement, error) {
	cleaned := unwrapWBMermaidFence(source)
	if strings.TrimSpace(cleaned) == "" {
		return nil, &BadRequestError{Code: "empty_mermaid", Message: "empty mermaid diagram"}
	}
	diag := mermaid.ParseMermaid(cleaned)
	if diag == nil {
		return nil, &BadRequestError{Code: "invalid_mermaid", Message: "failed to parse mermaid diagram"}
	}
	if diag.Error != "" {
		return nil, &BadRequestError{Code: "invalid_mermaid", Message: fmt.Sprintf("invalid mermaid diagram: %s", diag.Error)}
	}
	orthoRouting := hasWBMermaidOrthoCurveDirective(cleaned)
	switch diag.Kind {
	case mermaid.MermaidFlowchart, mermaid.MermaidState, mermaid.MermaidClass, mermaid.MermaidER:
		return convertGraphMermaidToWBElements(diag, orthoRouting)
	case mermaid.MermaidMindmap:
		return convertMindmapMermaidToWBElements(diag)
	case mermaid.MermaidSequence:
		return convertSequenceMermaidToWBElements(diag)
	default:
		return nil, &BadRequestError{
			Code:    "unsupported_mermaid_kind",
			Message: fmt.Sprintf("unsupported mermaid diagram kind for canvas conversion: %s", diag.Kind.Label()),
		}
	}
}

func formatWBMermaidNodeText(kind mermaid.MermaidKind, n *mermaid.MermaidNode) string {
	if n == nil {
		return ""
	}
	if kind == mermaid.MermaidState && (n.Shape == mermaid.ShapeStateStart || n.Shape == mermaid.ShapeStateEnd) {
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

func buildWBElementFromMermaidNode(kind mermaid.MermaidKind, n *mermaid.MermaidNode) WhiteboardElement {
	txt := formatWBMermaidNodeText(kind, n)
	rawLines := strings.Split(strings.ReplaceAll(txt, "\r\n", "\n"), "\n")
	maxLineW := 0.0
	for _, ln := range rawLines {
		if w := wbMeasureApproxTextWidth(ln, 14); w > maxLineW {
			maxLineW = w
		}
	}
	w := wbClampFloat(math.Ceil(maxLineW)+48, 144, 340)
	h := wbClampFloat(math.Ceil(float64(max(1, len(rawLines)))*20)+36, 68, 280)

	elType := "rect"
	var crPtr *float64
	fillColor := "paper"
	strokeColor := "ink"

	switch n.Shape {
	case mermaid.ShapeDiamond, mermaid.ShapeHexagon:
		elType = "diamond"
		w = math.Max(156, math.Ceil(w*1.25))
		h = math.Max(96, h+16)
		fillColor = "tint-amber"
	case mermaid.ShapeCircle, mermaid.ShapeCloud:
		elType = "ellipse"
		side := wbClampFloat(math.Max(w, h), 92, 210)
		w, h = side, side
	case mermaid.ShapeStateStart, mermaid.ShapeStateEnd:
		elType = "ellipse"
		w, h = 48, 48
		fillColor = "tint-gray"
	case mermaid.ShapeCylinder:
		elType = "rect"
		cr := 18.0
		crPtr = &cr
		fillColor = "tint-blue"
		strokeColor = "tint-blue"
	case mermaid.ShapeSubroutine:
		elType = "rect"
		cr := 8.0
		crPtr = &cr
		fillColor = "tint-gray"
	case mermaid.ShapeClass, mermaid.ShapeEREntity:
		elType = "rect"
		cr := 10.0
		crPtr = &cr
		w = wbClampFloat(math.Max(w, 180), 180, 360)
		h = wbClampFloat(math.Ceil(float64(max(2, len(rawLines)))*21)+36, 84, 340)
	case mermaid.ShapeRound, mermaid.ShapeStadium, mermaid.ShapeState:
		elType = "rect"
		cr := 24.0
		crPtr = &cr
	default:
		elType = "rect"
		cr := 10.0
		crPtr = &cr
	}

	return WhiteboardElement{
		ID:           newWhiteboardElementID(elType),
		Type:         elType,
		Width:        wbSnapToGrid(w),
		Height:       wbSnapToGrid(h),
		StrokeColor:  strokeColor,
		FillColor:    fillColor,
		StrokeWidth:  2,
		StrokeStyle:  "solid",
		Opacity:      1,
		CornerRadius: crPtr,
		Text:         txt,
	}
}

type wbLayoutBoxItem struct {
	id     string
	width  float64
	height float64
	x      float64
	y      float64
}

func wbLayoutDirectedBoxes(items []*wbLayoutBoxItem, edges [][2]string, dir mermaid.MermaidDirection, originX, originY float64) {
	if len(items) == 0 {
		return
	}
	byID := make(map[string]*wbLayoutBoxItem, len(items))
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

	horizontal := dir == mermaid.DirLR || dir == mermaid.DirRL
	if horizontal {
		orderedRanks := make([]int, maxRank+1)
		for i := 0; i <= maxRank; i++ {
			if dir == mermaid.DirRL {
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
					h += wbMermaidSiblingGap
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
				it.x = wbSnapToGrid(curX)
				it.y = wbSnapToGrid(curY)
				curY = it.y + it.height + wbMermaidSiblingGap
			}
			curX += maxW + wbMermaidRankGap
		}
		return
	}

	orderedRanks := make([]int, maxRank+1)
	for i := 0; i <= maxRank; i++ {
		if dir == mermaid.DirBT {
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
				w += wbMermaidSiblingGap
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
			it.x = wbSnapToGrid(curX)
			it.y = wbSnapToGrid(curY)
			curX = it.x + it.width + wbMermaidSiblingGap
		}
		curY += maxH + wbMermaidRankGap
	}
}

func wbPickFacingAnchorsForDir(fromEl, toEl WhiteboardElement, dir mermaid.MermaidDirection) (string, string) {
	fromCX := fromEl.X + fromEl.Width*0.5
	fromCY := fromEl.Y + fromEl.Height*0.5
	toCX := toEl.X + toEl.Width*0.5
	toCY := toEl.Y + toEl.Height*0.5
	dx := toCX - fromCX
	dy := toCY - fromCY

	switch dir {
	case mermaid.DirLR:
		if fromEl.X+fromEl.Width <= toEl.X+12 {
			return "right", "left"
		}
	case mermaid.DirRL:
		if toEl.X+toEl.Width <= fromEl.X+12 {
			return "left", "right"
		}
	case mermaid.DirTD:
		if fromEl.Y+fromEl.Height <= toEl.Y+12 {
			return "bottom", "top"
		}
	case mermaid.DirBT:
		if toEl.Y+toEl.Height <= fromEl.Y+12 {
			return "top", "bottom"
		}
	}

	if math.Abs(dx) >= math.Abs(dy) {
		if dx >= 0 {
			return "right", "left"
		}
		return "left", "right"
	}
	if dy >= 0 {
		return "bottom", "top"
	}
	return "top", "bottom"
}

func convertGraphMermaidToWBElements(diag *mermaid.MermaidDiagram, orthoRouting bool) ([]WhiteboardElement, error) {
	if len(diag.Nodes) == 0 && len(diag.Subgraphs) == 0 {
		return nil, &BadRequestError{Code: "empty_mermaid", Message: "mermaid diagram contains no nodes"}
	}

	nodeElemByMID := make(map[string]*WhiteboardElement, len(diag.Nodes))
	orderedNodeMIDs := make([]string, 0, len(diag.Nodes))
	nodeSG := make(map[string]string, len(diag.Nodes))

	sgByID := make(map[string]*mermaid.MermaidSubgraph, len(diag.Subgraphs))
	for _, sg := range diag.Subgraphs {
		sgByID[sg.ID] = sg
	}

	for _, n := range diag.Nodes {
		el := buildWBElementFromMermaidNode(diag.Kind, n)
		nodeElemByMID[n.ID] = &el
		orderedNodeMIDs = append(orderedNodeMIDs, n.ID)
		if n.SubgraphID != "" && sgByID[n.SubgraphID] != nil {
			nodeSG[n.ID] = n.SubgraphID
		}
	}

	frameBySGID := make(map[string]*WhiteboardElement, len(diag.Subgraphs))
	sgDescNodes := make(map[string][]string, len(diag.Subgraphs))
	sgDescFrames := make(map[string][]string, len(diag.Subgraphs))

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
		var childSGs []*mermaid.MermaidSubgraph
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

		var items []*wbLayoutBoxItem
		itemByKey := make(map[string]*wbLayoutBoxItem)
		for _, sg := range childSGs {
			fr := frameBySGID[sg.ID]
			key := "sg:" + sg.ID
			it := &wbLayoutBoxItem{id: key, width: fr.Width, height: fr.Height}
			items = append(items, it)
			itemByKey[key] = it
		}
		for _, mID := range orderedNodeMIDs {
			if nodeSG[mID] == containerID {
				el := nodeElemByMID[mID]
				key := "node:" + mID
				it := &wbLayoutBoxItem{id: key, width: el.Width, height: el.Height}
				items = append(items, it)
				itemByKey[key] = it
			}
		}

		var projectedEdges [][2]string
		for _, e := range diag.Edges {
			ku := directChildKey(containerID, e.From)
			kv := directChildKey(containerID, e.To)
			if ku != "" && kv != "" && ku != kv && itemByKey[ku] != nil && itemByKey[kv] != nil {
				projectedEdges = append(projectedEdges, [2]string{ku, kv})
			}
		}

		wbLayoutDirectedBoxes(items, projectedEdges, diag.Direction, originX, originY)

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
				fx = wbSnapToGrid(minX - wbMermaidFramePadX)
				fy = wbSnapToGrid(minY - wbMermaidFramePadT)
				fw = wbSnapToGrid((maxX - minX) + wbMermaidFramePadX*2)
				fh = wbSnapToGrid((maxY - minY) + wbMermaidFramePadT + wbMermaidFramePadB)
			}
			frame := WhiteboardElement{
				ID:          newWhiteboardElementID("frame"),
				Type:        "frame",
				X:           fx,
				Y:           fy,
				Width:       math.Max(180, fw),
				Height:      math.Max(120, fh),
				StrokeColor: "ink",
				FillColor:   "transparent",
				StrokeWidth: 1.5,
				StrokeStyle: "dashed",
				Opacity:     1,
				Title:       title,
			}
			frameBySGID[containerID] = &frame
		}
	}

	layoutContainer("", 80, 80)

	var out []WhiteboardElement
	for _, sg := range diag.Subgraphs {
		if fr := frameBySGID[sg.ID]; fr != nil {
			out = append(out, *fr)
		}
	}
	for _, mID := range orderedNodeMIDs {
		if el := nodeElemByMID[mID]; el != nil {
			out = append(out, *el)
		}
	}

	for _, edge := range diag.Edges {
		fromEl := nodeElemByMID[edge.From]
		toEl := nodeElemByMID[edge.To]
		if fromEl == nil || toEl == nil {
			continue
		}
		hasStart := edge.StartMarker != mermaid.MarkerNone
		hasEnd := edge.EndMarker != mermaid.MarkerNone
		elType := "arrow"
		if !hasStart && !hasEnd {
			elType = "line"
		}
		startHead := "none"
		if hasStart {
			startHead = "arrow"
		}
		endHead := "none"
		if hasEnd {
			endHead = "arrow"
		}
		style := "solid"
		if edge.Line == mermaid.EdgeLineDotted {
			style = "dashed"
		}
		sw := 2.0
		if edge.Line == mermaid.EdgeLineThick {
			sw = 3.5
		}

		fromAnchor, toAnchor := wbPickFacingAnchorsForDir(*fromEl, *toEl, diag.Direction)
		if fromEl.ID == toEl.ID {
			fromAnchor, toAnchor = "right", "bottom"
		}
		sp := getWBElementAnchorPoint(*fromEl, fromAnchor)
		ep := getWBElementAnchorPoint(*toEl, toAnchor)
		b := computeWBConnectorBounds(sp, ep)

		routing := "straight"
		if orthoRouting {
			routing = "orthogonal"
		} else if fromEl.ID == toEl.ID {
			routing = "curved"
		}

		conn := WhiteboardElement{
			ID:             newWhiteboardElementID(elType),
			Type:           elType,
			X:              b.x,
			Y:              b.y,
			Width:          b.w,
			Height:         b.h,
			StrokeColor:    "ink",
			FillColor:      "transparent",
			StrokeWidth:    sw,
			StrokeStyle:    style,
			Opacity:        1,
			StartPoint:     &WhiteboardPoint{X: sp.X, Y: sp.Y},
			EndPoint:       &WhiteboardPoint{X: ep.X, Y: ep.Y},
			StartBinding:   &WhiteboardArrowBinding{ElementID: fromEl.ID, Anchor: fromAnchor},
			EndBinding:     &WhiteboardArrowBinding{ElementID: toEl.ID, Anchor: toAnchor},
			Routing:        routing,
			Label:          strings.TrimSpace(edge.Label),
			StartArrowhead: startHead,
			EndArrowhead:   endHead,
		}
		out = append(out, conn)
	}

	syncWBConnectors(out, nil)
	return out, nil
}

func convertMindmapMermaidToWBElements(diag *mermaid.MermaidDiagram) ([]WhiteboardElement, error) {
	if diag.MindmapRoot == nil {
		return nil, &BadRequestError{Code: "empty_mermaid", Message: "mindmap contains no root node"}
	}
	type mmBuild struct {
		node     *mermaid.MindmapNode
		el       WhiteboardElement
		spanH    float64
		children []*mmBuild
	}
	var measure func(n *mermaid.MindmapNode, isRoot bool) *mmBuild
	measure = func(n *mermaid.MindmapNode, isRoot bool) *mmBuild {
		mn := &mermaid.MermaidNode{
			ID:    n.ID,
			Label: n.Label,
			Shape: n.Shape,
		}
		if n.Shape == mermaid.ShapePlain {
			mn.Shape = mermaid.ShapeRound
		}
		el := buildWBElementFromMermaidNode(mermaid.MermaidMindmap, mn)
		if isRoot {
			el.FillColor = "tint-blue"
			el.StrokeColor = "tint-blue"
		}
		b := &mmBuild{node: n, el: el}
		childrenSum := 0.0
		for i, ch := range n.Children {
			cb := measure(ch, false)
			b.children = append(b.children, cb)
			if i > 0 {
				childrenSum += wbMindmapSiblingGapY
			}
			childrenSum += cb.spanH
		}
		b.spanH = math.Max(el.Height, childrenSum)
		return b
	}

	rootBuild := measure(diag.MindmapRoot, true)
	var elems []WhiteboardElement
	var arrows []WhiteboardElement

	var place func(b *mmBuild, x, topY float64) WhiteboardElement
	place = func(b *mmBuild, x, topY float64) WhiteboardElement {
		b.el.X = wbSnapToGrid(x)
		b.el.Y = wbSnapToGrid(topY + (b.spanH-b.el.Height)*0.5)
		myEl := b.el
		elems = append(elems, myEl)

		if len(b.children) > 0 {
			childrenH := 0.0
			for i, cb := range b.children {
				if i > 0 {
					childrenH += wbMindmapSiblingGapY
				}
				childrenH += cb.spanH
			}
			curTop := topY + (b.spanH-childrenH)*0.5
			childX := myEl.X + myEl.Width + wbMindmapChildOffsetX
			for _, cb := range b.children {
				childEl := place(cb, childX, curTop)
				curTop += cb.spanH + wbMindmapSiblingGapY
				sp := getWBElementAnchorPoint(myEl, "right")
				ep := getWBElementAnchorPoint(childEl, "left")
				cbBounds := computeWBConnectorBounds(sp, ep)
				arrows = append(arrows, WhiteboardElement{
					ID:             newWhiteboardElementID("arrow"),
					Type:           "arrow",
					X:              cbBounds.x,
					Y:              cbBounds.y,
					Width:          cbBounds.w,
					Height:         cbBounds.h,
					StrokeColor:    "ink",
					FillColor:      "transparent",
					StrokeWidth:    2,
					StrokeStyle:    "solid",
					Opacity:        1,
					StartPoint:     &WhiteboardPoint{X: sp.X, Y: sp.Y},
					EndPoint:       &WhiteboardPoint{X: ep.X, Y: ep.Y},
					StartBinding:   &WhiteboardArrowBinding{ElementID: myEl.ID, Anchor: "right"},
					EndBinding:     &WhiteboardArrowBinding{ElementID: childEl.ID, Anchor: "left"},
					Routing:        "curved",
					StartArrowhead: "none",
					EndArrowhead:   "arrow",
				})
			}
		}
		return myEl
	}

	place(rootBuild, 80, 80)
	out := append(elems, arrows...)
	syncWBConnectors(out, nil)
	return out, nil
}

func convertSequenceMermaidToWBElements(diag *mermaid.MermaidDiagram) ([]WhiteboardElement, error) {
	if len(diag.Participants) == 0 {
		return nil, &BadRequestError{Code: "empty_mermaid", Message: "sequence diagram contains no participants"}
	}

	const (
		headerY   = 64.0
		headerH   = 56.0
		firstRowY = 176.0
		rowStepY  = 64.0
		colGapX   = 112.0
	)

	// 1. Place participant headers along the top row and compute lifeline centers
	partHeaders := make([]WhiteboardElement, 0, len(diag.Participants))
	partCenterX := make(map[string]float64, len(diag.Participants))
	curX := 80.0
	for _, p := range diag.Participants {
		lbl := strings.TrimSpace(p.Label)
		if lbl == "" {
			lbl = p.ID
		}
		cr := 10.0
		if p.IsActor {
			cr = 24.0
		}
		w := wbSnapToGrid(wbClampFloat(wbMeasureApproxTextWidth(lbl, 14)+48, 144, 240))
		el := WhiteboardElement{
			ID:           newWhiteboardElementID("rect"),
			Type:         "rect",
			X:            curX,
			Y:            headerY,
			Width:        w,
			Height:       headerH,
			StrokeColor:  "tint-blue",
			FillColor:    "tint-blue",
			StrokeWidth:  2,
			StrokeStyle:  "solid",
			Opacity:      1,
			CornerRadius: &cr,
			Text:         lbl,
		}
		partHeaders = append(partHeaders, el)
		partCenterX[p.ID] = curX + w*0.5
		curX += w + colGapX
	}

	rowCount := len(diag.SeqItems)
	lifelineTop := headerY + headerH
	lifelineBottom := firstRowY + float64(max(1, rowCount))*rowStepY + 32.0

	var frames []WhiteboardElement
	var lifelines []WhiteboardElement
	var itemsOut []WhiteboardElement

	// 2. Render loop / alt / opt / par sequence blocks as labeled background frames
	if len(diag.SeqBlocks) > 0 && len(partHeaders) > 0 {
		minSpanX := partHeaders[0].X - 24.0
		lastHdr := partHeaders[len(partHeaders)-1]
		maxSpanX := lastHdr.X + lastHdr.Width + 24.0
		for _, blk := range diag.SeqBlocks {
			startRow := max(0, blk.StartIndex)
			endRow := max(startRow+1, blk.EndIndex)
			fy := wbSnapToGrid(firstRowY + float64(startRow)*rowStepY - 36.0)
			fh := wbSnapToGrid(math.Max(80, float64(endRow-startRow)*rowStepY+16.0))
			inset := float64(blk.Depth) * 14.0
			title := strings.TrimSpace(strings.ToUpper(blk.Kind))
			if lbl := strings.TrimSpace(blk.Label); lbl != "" {
				if title != "" {
					title += ": " + lbl
				} else {
					title = lbl
				}
			}
			if title == "" {
				title = "Block"
			}
			frames = append(frames, WhiteboardElement{
				ID:          newWhiteboardElementID("frame"),
				Type:        "frame",
				X:           wbSnapToGrid(minSpanX + inset),
				Y:           fy,
				Width:       wbSnapToGrid(math.Max(180, (maxSpanX-minSpanX)-inset*2)),
				Height:      fh,
				StrokeColor: "tint-gray",
				FillColor:   "transparent",
				StrokeWidth: 1.5,
				StrokeStyle: "dashed",
				Opacity:     1,
				Title:       title,
			})
		}
	}

	// 3. Render vertical dashed lifelines under every participant
	for _, hdr := range partHeaders {
		cx := hdr.X + hdr.Width*0.5
		sp := WhiteboardPoint{X: cx, Y: lifelineTop}
		ep := WhiteboardPoint{X: cx, Y: lifelineBottom}
		b := computeWBConnectorBounds(sp, ep)
		lifelines = append(lifelines, WhiteboardElement{
			ID:             newWhiteboardElementID("line"),
			Type:           "line",
			X:              b.x,
			Y:              b.y,
			Width:          b.w,
			Height:         b.h,
			StrokeColor:    "tint-gray",
			FillColor:      "transparent",
			StrokeWidth:    1.5,
			StrokeStyle:    "dashed",
			Opacity:        0.7,
			StartPoint:     &sp,
			EndPoint:       &ep,
			Routing:        "straight",
			StartArrowhead: "none",
			EndArrowhead:   "none",
		})
	}

	// 4. Place chronological messages & notes along staggered Y rows
	for idx, item := range diag.SeqItems {
		rowY := firstRowY + float64(idx)*rowStepY
		if item.Kind == mermaid.SeqNote {
			noteText := strings.TrimSpace(item.Label)
			if noteText == "" {
				continue
			}
			noteW := wbSnapToGrid(wbClampFloat(wbMeasureApproxTextWidth(noteText, 13)+36, 144, 260))
			noteH := wbSnapToGrid(math.Max(48, float64(len(strings.Split(noteText, "\n")))*20+24))
			cx := partCenterX[item.OverA]
			if cx == 0 && len(partHeaders) > 0 {
				cx = partHeaders[0].X + partHeaders[0].Width*0.5
			}
			nx := cx - noteW*0.5
			switch item.NotePos {
			case mermaid.NoteRightOf:
				nx = cx + 20.0
			case mermaid.NoteLeftOf:
				nx = cx - noteW - 20.0
			case mermaid.NoteOver:
				if cxB := partCenterX[item.OverB]; cxB != 0 {
					nx = (cx+cxB)*0.5 - noteW*0.5
				}
			}
			itemsOut = append(itemsOut, WhiteboardElement{
				ID:          newWhiteboardElementID("sticky"),
				Type:        "sticky",
				X:           wbSnapToGrid(nx),
				Y:           wbSnapToGrid(rowY - noteH*0.5),
				Width:       noteW,
				Height:      noteH,
				StrokeColor: "ink",
				FillColor:   "",
				Tone:        "sun",
				StrokeWidth: 1,
				StrokeStyle: "solid",
				Opacity:     1,
				Text:        noteText,
			})
			continue
		}

		fromX, okFrom := partCenterX[item.From]
		toX, okTo := partCenterX[item.To]
		if !okFrom || !okTo {
			continue
		}
		style := "solid"
		if item.Line == mermaid.EdgeLineDotted {
			style = "dashed"
		}
		endHead := "arrow"
		if item.EndMarker == mermaid.MarkerNone {
			endHead = "none"
		}

		// Self-call message: clean curved loop to the right of the participant's lifeline
		if item.From == item.To {
			sp := WhiteboardPoint{X: fromX, Y: rowY - 12}
			ep := WhiteboardPoint{X: fromX + 4, Y: rowY + 18}
			b := computeWBConnectorBounds(sp, ep)
			itemsOut = append(itemsOut, WhiteboardElement{
				ID:             newWhiteboardElementID("arrow"),
				Type:           "arrow",
				X:              b.x,
				Y:              b.y,
				Width:          math.Max(48, b.w),
				Height:         b.h,
				StrokeColor:    "ink",
				FillColor:      "transparent",
				StrokeWidth:    2,
				StrokeStyle:    style,
				Opacity:        1,
				StartPoint:     &sp,
				EndPoint:       &ep,
				Routing:        "curved",
				Label:          strings.TrimSpace(item.Label),
				StartArrowhead: "none",
				EndArrowhead:   endHead,
			})
			continue
		}

		sp := WhiteboardPoint{X: fromX, Y: rowY}
		ep := WhiteboardPoint{X: toX, Y: rowY}
		b := computeWBConnectorBounds(sp, ep)
		itemsOut = append(itemsOut, WhiteboardElement{
			ID:             newWhiteboardElementID("arrow"),
			Type:           "arrow",
			X:              b.x,
			Y:              b.y,
			Width:          b.w,
			Height:         b.h,
			StrokeColor:    "ink",
			FillColor:      "transparent",
			StrokeWidth:    2,
			StrokeStyle:    style,
			Opacity:        1,
			StartPoint:     &sp,
			EndPoint:       &ep,
			Routing:        "straight",
			Label:          strings.TrimSpace(item.Label),
			StartArrowhead: "none",
			EndArrowhead:   endHead,
		})
	}

	out := make([]WhiteboardElement, 0, len(frames)+len(lifelines)+len(partHeaders)+len(itemsOut))
	out = append(out, frames...)
	out = append(out, lifelines...)
	out = append(out, partHeaders...)
	out = append(out, itemsOut...)
	return out, nil
}

// --- SceneJSON -> Mermaid Serialization ---

var wbMermaidReservedKeywords = map[string]bool{
	"end": true, "subgraph": true, "graph": true, "flowchart": true,
	"direction": true, "style": true, "class": true, "classdef": true,
	"click": true, "linkstyle": true, "td": true, "tb": true,
	"lr": true, "rl": true, "bt": true,
}

func sanitizeWBMermaidIdentifier(raw, prefix string, seq int, used map[string]bool) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else if r == '-' {
			b.WriteByte('_')
		}
	}
	cand := strings.Trim(b.String(), "_")
	if cand == "" || unicode.IsDigit(rune(cand[0])) || wbMermaidReservedKeywords[strings.ToLower(cand)] {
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

func escapeWBMermaidQuotedLabel(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, `"`, `'`)
	s = strings.ReplaceAll(s, "\n", "<br/>")
	return s
}

func escapeWBMermaidEdgeLabel(raw string) string {
	return strings.ReplaceAll(escapeWBMermaidQuotedLabel(raw), "|", "/")
}

func isWBMermaidSerializableNode(el WhiteboardElement) bool {
	switch el.Type {
	case "rect", "ellipse", "diamond", "sticky", "text", "noteCard", "image":
		return true
	default:
		return false
	}
}

func formatWBMermaidNodeDecl(mID string, el WhiteboardElement) string {
	var label string
	switch el.Type {
	case "noteCard":
		label = strings.TrimSpace(el.Title)
		if label == "" {
			label = "Untitled"
		}
	case "image":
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
	esc := escapeWBMermaidQuotedLabel(label)
	switch el.Type {
	case "diamond":
		return fmt.Sprintf(`%s{"%s"}`, mID, esc)
	case "ellipse":
		return fmt.Sprintf(`%s(("%s"))`, mID, esc)
	case "rect":
		if el.CornerRadius != nil && *el.CornerRadius >= 18 {
			return fmt.Sprintf(`%s("%s")`, mID, esc)
		}
		return fmt.Sprintf(`%s["%s"]`, mID, esc)
	default:
		return fmt.Sprintf(`%s["%s"]`, mID, esc)
	}
}

func wbDistancePointToRect(pt WhiteboardPoint, r rectBox) float64 {
	var dx, dy float64
	if pt.X < r.x {
		dx = r.x - pt.X
	} else if pt.X > r.x+r.w {
		dx = pt.X - (r.x + r.w)
	}
	if pt.Y < r.y {
		dy = r.y - pt.Y
	} else if pt.Y > r.y+r.h {
		dy = pt.Y - (r.y + r.h)
	}
	return math.Hypot(dx, dy)
}

func wbOrderedFrames(elements []WhiteboardElement) []WhiteboardElement {
	var frames []WhiteboardElement
	for _, el := range elements {
		if el.Type == "frame" {
			frames = append(frames, el)
		}
	}
	sort.SliceStable(frames, func(i, j int) bool {
		rowI := math.Round(frames[i].Y / 64.0)
		rowJ := math.Round(frames[j].Y / 64.0)
		if rowI != rowJ {
			return rowI < rowJ
		}
		return frames[i].X < frames[j].X
	})
	return frames
}

// WhiteboardSceneToMermaid serializes a SceneJSON v1 document into Mermaid flowchart syntax
// and returns both the Mermaid source and total parsed element count.
func WhiteboardSceneToMermaid(sceneJSON json.RawMessage) (mermaidCode string, elemCount int) {
	doc, err := parseWhiteboardSceneDoc(sceneJSON)
	if err != nil {
		return "flowchart LR\n", 0
	}
	frames := wbOrderedFrames(doc.Elements)
	var nodes []WhiteboardElement
	var conns []WhiteboardElement
	for _, el := range doc.Elements {
		if isWBMermaidSerializableNode(el) {
			nodes = append(nodes, el)
		} else if el.Type == "arrow" || el.Type == "line" {
			conns = append(conns, el)
		}
	}

	byID := indexWBElements(doc.Elements)

	horizVotes := 0
	vertVotes := 0
	for _, c := range conns {
		start, end := resolveWBConnectorEndpoints(c, byID)
		if c.StartBinding != nil {
			switch c.StartBinding.Anchor {
			case "left", "right":
				horizVotes++
			case "top", "bottom":
				vertVotes++
			}
		}
		if c.EndBinding != nil {
			switch c.EndBinding.Anchor {
			case "left", "right":
				horizVotes++
			case "top", "bottom":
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
		frameMID[fr.ID] = sanitizeWBMermaidIdentifier(fr.ID, "sg", i+1, usedIDs)
	}
	nodeMID := make(map[string]string, len(nodes))
	for i, nd := range nodes {
		nodeMID[nd.ID] = sanitizeWBMermaidIdentifier(nd.ID, "n", i+1, usedIDs)
	}

	framesByArea := make([]WhiteboardElement, len(frames))
	copy(framesByArea, frames)
	sort.SliceStable(framesByArea, func(i, j int) bool {
		return framesByArea[i].Width*framesByArea[i].Height < framesByArea[j].Width*framesByArea[j].Height
	})

	parentFrameOfFrame := make(map[string]string, len(frames))
	childFramesOf := make(map[string][]WhiteboardElement, len(frames))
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
		if p := parentFrameOfFrame[fr.ID]; p != "" {
			childFramesOf[p] = append(childFramesOf[p], fr)
		}
	}

	nodesInFrame := make(map[string][]WhiteboardElement, len(frames))
	var topNodes []WhiteboardElement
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

	resolveEndpointMID := func(bind *WhiteboardArrowBinding, pt WhiteboardPoint) string {
		if bind != nil && bind.ElementID != "" {
			if mID, ok := nodeMID[bind.ElementID]; ok {
				return mID
			}
		}
		bestAnchorID := ""
		bestAnchorDist := 24.0
		for _, nd := range nodes {
			for _, anc := range []string{"top", "right", "bottom", "left", "center"} {
				ap := getWBElementAnchorPoint(nd, anc)
				if d := math.Hypot(pt.X-ap.X, pt.Y-ap.Y); d <= bestAnchorDist {
					bestAnchorDist = d
					bestAnchorID = nd.ID
				}
			}
		}
		if bestAnchorID != "" {
			return nodeMID[bestAnchorID]
		}
		bestID := ""
		bestDist := 20.0
		for _, nd := range nodes {
			if d := wbDistancePointToRect(pt, rectBox{x: nd.X, y: nd.Y, w: nd.Width, h: nd.Height}); d <= bestDist {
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
		start, end := resolveWBConnectorEndpoints(c, byID)
		fromMID := resolveEndpointMID(c.StartBinding, start)
		toMID := resolveEndpointMID(c.EndBinding, end)
		if fromMID == "" || toMID == "" {
			continue
		}
		if normalizeConnectorRouting(c.Routing) == "orthogonal" {
			hasOrthoEdge = true
		}
		dashed := c.StrokeStyle == "dashed"
		hasStart := c.StartArrowhead == "arrow"
		hasEnd := c.EndArrowhead == "arrow" || (c.Type == "arrow" && c.EndArrowhead != "none")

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

	var writeFrame func(fr WhiteboardElement, indent string)
	writeFrame = func(fr WhiteboardElement, indent string) {
		title := strings.TrimSpace(fr.Title)
		if title == "" {
			title = "Frame"
		}
		fmt.Fprintf(&b, "%ssubgraph %s[\"%s\"]\n", indent, frameMID[fr.ID], escapeWBMermaidQuotedLabel(title))
		childIndent := indent + "  "
		for _, cfr := range childFramesOf[fr.ID] {
			writeFrame(cfr, childIndent)
		}
		for _, nd := range nodesInFrame[fr.ID] {
			fmt.Fprintf(&b, "%s%s\n", childIndent, formatWBMermaidNodeDecl(nodeMID[nd.ID], nd))
		}
		fmt.Fprintf(&b, "%send\n", indent)
	}

	for _, fr := range frames {
		if parentFrameOfFrame[fr.ID] == "" {
			writeFrame(fr, "  ")
		}
	}
	for _, nd := range topNodes {
		fmt.Fprintf(&b, "  %s\n", formatWBMermaidNodeDecl(nodeMID[nd.ID], nd))
	}
	for _, e := range exportEdges {
		if e.label != "" {
			fmt.Fprintf(&b, "  %s %s|\"%s\"| %s\n", e.fromMID, e.op, escapeWBMermaidEdgeLabel(e.label), e.toMID)
		} else {
			fmt.Fprintf(&b, "  %s %s %s\n", e.fromMID, e.op, e.toMID)
		}
	}

	return strings.TrimRight(b.String(), "\n") + "\n", len(doc.Elements)
}

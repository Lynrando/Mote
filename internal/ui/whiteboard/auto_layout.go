package whiteboard

import (
	"math"
	"sort"
)

const (
	mindmapChildOffsetX = 96.0
	mindmapSiblingGapY  = 28.0
	autoLayoutRankGapX  = 96.0
	autoLayoutNodeGapY  = 32.0
	autoLayoutCompGapY  = 64.0
)

func isMindmapBranchableElement(el Element) bool {
	if el.Locked {
		return false
	}
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText:
		return true
	default:
		return false
	}
}

func isAutoLayoutNode(el Element) bool {
	if el.Locked {
		return false
	}
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText, ElementNoteCard, ElementImage:
		return true
	default:
		return false
	}
}

func (cv *Canvas) layoutableNodeCount() int {
	count := 0
	for i := range cv.scene.Elements {
		if isAutoLayoutNode(cv.scene.Elements[i]) {
			count++
		}
	}
	return count
}

func cloneMindmapNodeFrom(src Element, x, y float64) Element {
	cp := CloneElement(src)
	cp.ID = NewElementID(string(src.Type))
	cp.X = x
	cp.Y = y
	cp.Width = math.Max(40, src.Width)
	cp.Height = math.Max(32, src.Height)
	cp.Text = ""
	cp.GroupID = ""
	cp.Locked = false
	cp.Extra = nil
	cp.bumpGeomVersion()
	return cp
}

// collectDownstreamSubtree collects rootID and all unlocked non-connector elements reachable via
// outgoing bound connectors without crossing forbiddenIDs or already-claimed nodes.
func collectDownstreamSubtree(rootID string, elements []Element, forbidden map[string]bool) []string {
	byID := indexElementsPtr(elements)
	adj := make(map[string][]string)
	for i := range elements {
		el := &elements[i]
		if (el.Type == ElementArrow || el.Type == ElementLine) && el.StartBinding != nil && el.EndBinding != nil {
			u := el.StartBinding.ElementID
			v := el.EndBinding.ElementID
			if u != "" && v != "" && u != v {
				adj[u] = append(adj[u], v)
			}
		}
	}

	visited := map[string]bool{rootID: true}
	queue := []string{rootID}
	out := []string{rootID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if visited[nxt] || forbidden[nxt] {
				continue
			}
			target := byID[nxt]
			if target == nil || target.Locked || target.Type == ElementArrow || target.Type == ElementLine || target.Type == ElementPen || target.Type == ElementFrame {
				continue
			}
			visited[nxt] = true
			out = append(out, nxt)
			queue = append(queue, nxt)
		}
	}
	return out
}

// respaceMindmapSiblings vertically centers orderedChildIDs (and their downstream subtrees)
// around parent's vertical center (or below parent when parentAnchor is bottom).
func respaceMindmapSiblings(elements []Element, parentID string, parentAnchor AnchorPosition, orderedChildIDs []string) {
	if len(orderedChildIDs) == 0 {
		return
	}
	byID := indexElementsPtr(elements)
	parent := byID[parentID]
	if parent == nil {
		return
	}

	claimed := map[string]bool{parentID: true}
	for _, cid := range orderedChildIDs {
		claimed[cid] = true
	}

	type childSpan struct {
		ids    []string
		top    float64
		bottom float64
		height float64
	}
	spans := make([]childSpan, 0, len(orderedChildIDs))
	totalH := 0.0

	for _, cid := range orderedChildIDs {
		cEl := byID[cid]
		if cEl == nil {
			continue
		}
		forbid := make(map[string]bool, len(claimed))
		for k := range claimed {
			if k != cid {
				forbid[k] = true
			}
		}
		subIDs := collectDownstreamSubtree(cid, elements, forbid)
		for _, sid := range subIDs {
			claimed[sid] = true
		}
		minY := cEl.Y
		maxB := cEl.Y + cEl.Height
		for _, sid := range subIDs {
			if sEl := byID[sid]; sEl != nil {
				if sEl.Y < minY {
					minY = sEl.Y
				}
				if sEl.Y+sEl.Height > maxB {
					maxB = sEl.Y + sEl.Height
				}
			}
		}
		h := math.Max(1, maxB-minY)
		spans = append(spans, childSpan{
			ids:    subIDs,
			top:    minY,
			bottom: maxB,
			height: h,
		})
		totalH += h
	}
	if len(spans) == 0 {
		return
	}
	totalH += float64(len(spans)-1) * mindmapSiblingGapY

	var cursorY float64
	if parentAnchor == AnchorBottom {
		cursorY = parent.Y + parent.Height + 64.0
	} else if parentAnchor == AnchorTop {
		cursorY = parent.Y - 64.0 - totalH
	} else {
		parentCenterY := parent.Y + parent.Height*0.5
		cursorY = parentCenterY - totalH*0.5
	}

	for _, sp := range spans {
		deltaY := cursorY - sp.top
		if math.Abs(deltaY) > 1e-4 {
			for _, sid := range sp.ids {
				if sEl := byID[sid]; sEl != nil && !sEl.Locked {
					sEl.Y += deltaY
					sEl.bumpGeomVersion()
				}
			}
		}
		cursorY += sp.height + mindmapSiblingGapY
	}
}

// addMindmapChild handles Tab when 1 unlocked shape/sticky/text node is selected:
// creates a child node to the right (parent.X + parent.Width + 96), binds a curved arrow
// parent:right -> child:left, vertically re-centers all sibling branches, records undo history,
// selects the new child, and opens inline text editing on it.
func (cv *Canvas) addMindmapChild() bool {
	if cv.readOnly || cv.pres.active || len(cv.selected) != 1 {
		return false
	}
	var parentID string
	for id := range cv.selected {
		parentID = id
	}
	pIdx := cv.findElementIndex(parentID)
	if pIdx < 0 {
		return false
	}
	parent := cv.scene.Elements[pIdx]
	if !isMindmapBranchableElement(parent) {
		return false
	}

	byID := cv.cachedElementsPtrByID()
	seenChild := make(map[string]bool)
	var existingChildren []Element
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if (el.Type != ElementArrow && el.Type != ElementLine) || el.StartBinding == nil || el.EndBinding == nil {
			continue
		}
		if el.StartBinding.ElementID == parent.ID && el.StartBinding.Anchor == AnchorRight {
			cid := el.EndBinding.ElementID
			if seenChild[cid] || cid == parent.ID {
				continue
			}
			if childPtr := byID[cid]; childPtr != nil && !childPtr.Locked &&
				childPtr.Type != ElementArrow && childPtr.Type != ElementLine && childPtr.Type != ElementPen && childPtr.Type != ElementFrame {
				seenChild[cid] = true
				existingChildren = append(existingChildren, *childPtr)
			}
		}
	}
	sort.Slice(existingChildren, func(i, j int) bool {
		if math.Abs(existingChildren[i].Y-existingChildren[j].Y) > 0.5 {
			return existingChildren[i].Y < existingChildren[j].Y
		}
		return existingChildren[i].ID < existingChildren[j].ID
	})

	childX := parent.X + parent.Width + mindmapChildOffsetX
	childY := parent.Y
	if len(existingChildren) > 0 {
		last := existingChildren[len(existingChildren)-1]
		childY = last.Y + last.Height + mindmapSiblingGapY
	}
	child := cloneMindmapNodeFrom(parent, childX, childY)

	strokeCol := parent.StrokeColor
	if strokeCol == "" {
		strokeCol = cv.defaultStroke
	}
	startPt := GetElementAnchorPoint(parent, AnchorRight)
	endPt := GetElementAnchorPoint(child, AnchorLeft)
	b := ComputeConnectorBounds(startPt, endPt)
	arrow := Element{
		ID:             NewElementID("arrow"),
		Type:           ElementArrow,
		X:              b.X,
		Y:              b.Y,
		Width:          b.Width,
		Height:         b.Height,
		StrokeColor:    strokeCol,
		FillColor:      "transparent",
		StrokeWidth:    2,
		StrokeStyle:    StrokeSolid,
		Opacity:        1,
		StartPoint:     startPt,
		EndPoint:       endPt,
		StartBinding:   &ArrowBinding{ElementID: parent.ID, Anchor: AnchorRight},
		EndBinding:     &ArrowBinding{ElementID: child.ID, Anchor: AnchorLeft},
		Routing:        RoutingCurved,
		StartArrowhead: ArrowheadNone,
		EndArrowhead:   ArrowheadArrow,
		geomVersion:    nextElementGeomVersion(),
	}

	orderedIDs := make([]string, 0, len(existingChildren)+1)
	for _, ec := range existingChildren {
		orderedIDs = append(orderedIDs, ec.ID)
	}
	orderedIDs = append(orderedIDs, child.ID)

	cv.pushHistory()
	cv.scene.Elements = append(cv.scene.Elements, child, arrow)
	respaceMindmapSiblings(cv.scene.Elements, parent.ID, AnchorRight, orderedIDs)
	SyncBoundConnectors(cv.scene.Elements, nil)
	cv.selected = map[string]bool{child.ID: true}
	cv.markDirty()
	cv.startInlineEdit(child.ID)
	return true
}

// addMindmapSibling handles Enter when 1 unlocked shape/sticky/text node is selected AND has an
// incoming bound connector from a parent node: creates a sibling below it bound to the same parent,
// re-spaces all siblings cleanly, records undo history, selects the new sibling, and starts inline editing.
// Returns false if the selected node has no incoming parent connector so Enter falls back to inline edit.
func (cv *Canvas) addMindmapSibling() bool {
	if cv.readOnly || cv.pres.active || len(cv.selected) != 1 {
		return false
	}
	var curID string
	for id := range cv.selected {
		curID = id
	}
	cIdx := cv.findElementIndex(curID)
	if cIdx < 0 {
		return false
	}
	cur := cv.scene.Elements[cIdx]
	if !isMindmapBranchableElement(cur) {
		return false
	}

	byID := cv.cachedElementsPtrByID()
	var inConn *Element
	var parent *Element
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if (el.Type != ElementArrow && el.Type != ElementLine) || el.StartBinding == nil || el.EndBinding == nil {
			continue
		}
		if el.EndBinding.ElementID == cur.ID && el.StartBinding.ElementID != "" && el.StartBinding.ElementID != cur.ID {
			if p := byID[el.StartBinding.ElementID]; p != nil &&
				p.Type != ElementArrow && p.Type != ElementLine && p.Type != ElementPen {
				inConn = el
				parent = p
				break
			}
		}
	}
	if inConn == nil || parent == nil {
		return false
	}

	parentID := parent.ID
	parentAnchor := inConn.StartBinding.Anchor
	childAnchor := inConn.EndBinding.Anchor
	connTemplate := *inConn

	seenSib := make(map[string]bool)
	var siblings []Element
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if (el.Type != ElementArrow && el.Type != ElementLine) || el.StartBinding == nil || el.EndBinding == nil {
			continue
		}
		if el.StartBinding.ElementID == parentID && el.StartBinding.Anchor == parentAnchor {
			sid := el.EndBinding.ElementID
			if seenSib[sid] || sid == parentID {
				continue
			}
			if sibPtr := byID[sid]; sibPtr != nil && !sibPtr.Locked &&
				sibPtr.Type != ElementArrow && sibPtr.Type != ElementLine && sibPtr.Type != ElementPen && sibPtr.Type != ElementFrame {
				seenSib[sid] = true
				siblings = append(siblings, *sibPtr)
			}
		}
	}
	sort.Slice(siblings, func(i, j int) bool {
		if math.Abs(siblings[i].Y-siblings[j].Y) > 0.5 {
			return siblings[i].Y < siblings[j].Y
		}
		return siblings[i].ID < siblings[j].ID
	})

	sibX := cur.X
	if parentAnchor == AnchorRight {
		sibX = math.Max(cur.X, parent.X+parent.Width+mindmapChildOffsetX)
	}
	sibling := cloneMindmapNodeFrom(cur, sibX, cur.Y+cur.Height+mindmapSiblingGapY)

	startPt := GetElementAnchorPoint(*parent, parentAnchor)
	endPt := GetElementAnchorPoint(sibling, childAnchor)
	b := ComputeConnectorBounds(startPt, endPt)
	sibConn := Element{
		ID:             NewElementID(string(connTemplate.Type)),
		Type:           connTemplate.Type,
		X:              b.X,
		Y:              b.Y,
		Width:          b.Width,
		Height:         b.Height,
		StrokeColor:    connTemplate.StrokeColor,
		FillColor:      "transparent",
		StrokeWidth:    connTemplate.StrokeWidth,
		StrokeStyle:    connTemplate.StrokeStyle,
		Opacity:        connTemplate.Opacity,
		StartPoint:     startPt,
		EndPoint:       endPt,
		StartBinding:   &ArrowBinding{ElementID: parentID, Anchor: parentAnchor},
		EndBinding:     &ArrowBinding{ElementID: sibling.ID, Anchor: childAnchor},
		Routing:        connTemplate.Routing,
		StartArrowhead: connTemplate.StartArrowhead,
		EndArrowhead:   connTemplate.EndArrowhead,
		geomVersion:    nextElementGeomVersion(),
	}

	// Insert new sibling immediately below cur in the sorted sibling list.
	orderedIDs := make([]string, 0, len(siblings)+1)
	inserted := false
	for _, s := range siblings {
		orderedIDs = append(orderedIDs, s.ID)
		if s.ID == cur.ID {
			orderedIDs = append(orderedIDs, sibling.ID)
			inserted = true
		}
	}
	if !inserted {
		orderedIDs = append(orderedIDs, sibling.ID)
	}

	cv.pushHistory()
	cv.scene.Elements = append(cv.scene.Elements, sibling, sibConn)
	respaceMindmapSiblings(cv.scene.Elements, parentID, parentAnchor, orderedIDs)
	SyncBoundConnectors(cv.scene.Elements, nil)
	cv.selected = map[string]bool{sibling.ID: true}
	cv.markDirty()
	cv.startInlineEdit(sibling.ID)
	return true
}

// AutoLayoutSelectedOrAll arranges the selected unlocked nodes (when >= 2 are selected) or all
// unlocked nodes on the canvas into clean left-to-right layered DAG/tree ranks with non-overlapping
// vertical spacing, syncing bound connectors and recording an undo snapshot.
func (cv *Canvas) AutoLayoutSelectedOrAll() {
	if cv.readOnly || cv.pres.active {
		return
	}
	cv.commitInlineEdit()

	targetIDs := make(map[string]bool)
	for i := range cv.scene.Elements {
		el := cv.scene.Elements[i]
		if cv.selected[el.ID] && isAutoLayoutNode(el) {
			targetIDs[el.ID] = true
		}
	}
	if len(targetIDs) < 2 {
		clear(targetIDs)
		for i := range cv.scene.Elements {
			el := cv.scene.Elements[i]
			if isAutoLayoutNode(el) {
				targetIDs[el.ID] = true
			}
		}
	}
	if len(targetIDs) < 2 {
		return
	}

	nextElems := make([]Element, len(cv.scene.Elements))
	for i := range cv.scene.Elements {
		nextElems[i] = CloneElement(cv.scene.Elements[i])
	}
	if !layoutElementSubsetLR(nextElems, targetIDs, cv.gridSnap) {
		return
	}

	cv.pushHistory()
	stampSceneGeomVersions(nextElems)
	for i := range nextElems {
		if targetIDs[nextElems[i].ID] || nextElems[i].Type == ElementArrow || nextElems[i].Type == ElementLine {
			nextElems[i].bumpGeomVersion()
		}
	}
	cv.scene.Elements = nextElems
	cv.markDirty()
}

// layoutElementSubsetLR arranges targetIDs in elements in left-to-right layered DAG order.
// Returns true if any element coordinate or connector binding changed.
func layoutElementSubsetLR(elements []Element, targetIDs map[string]bool, snapGrid bool) bool {
	byID := indexElementsPtr(elements)

	nodes := make([]string, 0, len(targetIDs))
	originX := math.MaxFloat64
	originY := math.MaxFloat64
	for i := range elements {
		el := &elements[i]
		if !targetIDs[el.ID] {
			continue
		}
		nodes = append(nodes, el.ID)
		if el.X < originX {
			originX = el.X
		}
		if el.Y < originY {
			originY = el.Y
		}
	}
	if len(nodes) < 2 {
		return false
	}
	if originX == math.MaxFloat64 {
		originX = 80
	}
	if originY == math.MaxFloat64 {
		originY = 80
	}
	originX = SnapToGrid(originX, snapGrid)
	originY = SnapToGrid(originY, snapGrid)

	// Build directed & undirected adjacency among targetIDs.
	type edgePair struct{ u, v string }
	var rawEdges []edgePair
	seenEdge := make(map[edgePair]bool)
	undir := make(map[string][]string, len(nodes))
	for i := range elements {
		el := &elements[i]
		if (el.Type != ElementArrow && el.Type != ElementLine) || el.StartBinding == nil || el.EndBinding == nil {
			continue
		}
		u := el.StartBinding.ElementID
		v := el.EndBinding.ElementID
		if !targetIDs[u] || !targetIDs[v] || u == v {
			continue
		}
		ep := edgePair{u: u, v: v}
		if !seenEdge[ep] {
			seenEdge[ep] = true
			rawEdges = append(rawEdges, ep)
			undir[u] = append(undir[u], v)
			undir[v] = append(undir[v], u)
		}
	}

	// Partition into connected components (preserving deterministic spatial order).
	sort.Slice(nodes, func(i, j int) bool {
		a, b := byID[nodes[i]], byID[nodes[j]]
		if math.Abs(a.Y-b.Y) > 0.5 {
			return a.Y < b.Y
		}
		if math.Abs(a.X-b.X) > 0.5 {
			return a.X < b.X
		}
		return a.ID < b.ID
	})

	compVisited := make(map[string]bool, len(nodes))
	var connectedComps [][]string
	var isolatedNodes []string
	for _, seed := range nodes {
		if compVisited[seed] {
			continue
		}
		if len(undir[seed]) == 0 {
			compVisited[seed] = true
			isolatedNodes = append(isolatedNodes, seed)
			continue
		}
		var comp []string
		q := []string{seed}
		compVisited[seed] = true
		for len(q) > 0 {
			cur := q[0]
			q = q[1:]
			comp = append(comp, cur)
			for _, nb := range undir[cur] {
				if !compVisited[nb] {
					compVisited[nb] = true
					q = append(q, nb)
				}
			}
		}
		connectedComps = append(connectedComps, comp)
	}

	newPos := make(map[string]Point, len(nodes))
	curCompTopY := originY

	for _, comp := range connectedComps {
		inComp := make(map[string]bool, len(comp))
		for _, id := range comp {
			inComp[id] = true
		}
		sort.Slice(comp, func(i, j int) bool {
			a, b := byID[comp[i]], byID[comp[j]]
			if math.Abs(a.X-b.X) > 0.5 {
				return a.X < b.X
			}
			if math.Abs(a.Y-b.Y) > 0.5 {
				return a.Y < b.Y
			}
			return a.ID < b.ID
		})

		// Build acyclic DAG for ranking via DFS back-edge detection.
		outAdj := make(map[string][]string, len(comp))
		for _, ep := range rawEdges {
			if inComp[ep.u] && inComp[ep.v] {
				outAdj[ep.u] = append(outAdj[ep.u], ep.v)
			}
		}
		color := make(map[string]uint8, len(comp)) // 0=unvisited, 1=visiting, 2=done
		dagOut := make(map[string][]string, len(comp))
		dagIn := make(map[string][]string, len(comp))
		inDeg := make(map[string]int, len(comp))

		var dfs func(u string)
		dfs = func(u string) {
			color[u] = 1
			for _, v := range outAdj[u] {
				if color[v] == 1 {
					// Back-edge: ignore or reverse for rank assignment so cycles terminate cleanly.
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
		for _, id := range comp {
			if color[id] == 0 {
				dfs(id)
			}
		}

		// Longest-path rank assignment via Kahn topological traversal.
		rank := make(map[string]int, len(comp))
		var topoQ []string
		for _, id := range comp {
			if inDeg[id] == 0 {
				topoQ = append(topoQ, id)
			}
		}
		processed := 0
		for len(topoQ) > 0 {
			u := topoQ[0]
			topoQ = topoQ[1:]
			processed++
			for _, v := range dagOut[u] {
				if rank[u]+1 > rank[v] {
					rank[v] = rank[u] + 1
				}
				inDeg[v]--
				if inDeg[v] == 0 {
					topoQ = append(topoQ, v)
				}
			}
		}
		if processed < len(comp) {
			for _, id := range comp {
				if _, ok := rank[id]; !ok {
					rank[id] = 0
				}
			}
		}

		maxRank := 0
		for _, id := range comp {
			if rank[id] > maxRank {
				maxRank = rank[id]
			}
		}
		layers := make([][]string, maxRank+1)
		for _, id := range comp {
			r := rank[id]
			layers[r] = append(layers[r], id)
		}
		for r := range layers {
			sort.Slice(layers[r], func(i, j int) bool {
				a, b := byID[layers[r][i]], byID[layers[r][j]]
				if math.Abs(a.Y-b.Y) > 0.5 {
					return a.Y < b.Y
				}
				return a.ID < b.ID
			})
		}

		// Two forward/backward barycenter sweeps to untangle edge crossings.
		orderIdx := make(map[string]int, len(comp))
		refreshOrder := func() {
			for _, layer := range layers {
				for idx, id := range layer {
					orderIdx[id] = idx
				}
			}
		}
		refreshOrder()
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
						sum += float64(orderIdx[p])
					}
					bary[id] = sum / float64(len(preds))
				}
				sort.SliceStable(layers[r], func(i, j int) bool {
					return bary[layers[r][i]] < bary[layers[r][j]]
				})
				refreshOrder()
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
						sum += float64(orderIdx[s])
					}
					bary[id] = sum / float64(len(succs))
				}
				sort.SliceStable(layers[r], func(i, j int) bool {
					return bary[layers[r][i]] < bary[layers[r][j]]
				})
				refreshOrder()
			}
		}

		// Compute horizontal X per rank.
		rankX := make([]float64, maxRank+1)
		curX := originX
		for r := 0; r <= maxRank; r++ {
			rankX[r] = curX
			maxW := 120.0
			for _, id := range layers[r] {
				if w := byID[id].Width; w > maxW {
					maxW = w
				}
			}
			curX += maxW + autoLayoutRankGapX
		}

		// Compute tallest layer height so thinner ranks center vertically against the main spine.
		layerHeights := make([]float64, maxRank+1)
		maxLayerH := 0.0
		for r := 0; r <= maxRank; r++ {
			hSum := 0.0
			for i, id := range layers[r] {
				if i > 0 {
					hSum += autoLayoutNodeGapY
				}
				hSum += byID[id].Height
			}
			layerHeights[r] = hSum
			if hSum > maxLayerH {
				maxLayerH = hSum
			}
		}

		// Assign initial centered Y per layer, then do a right-to-left parent centering pass
		// with strict non-overlap clamping.
		yMap := make(map[string]float64, len(comp))
		for r := 0; r <= maxRank; r++ {
			y := curCompTopY + (maxLayerH-layerHeights[r])*0.5
			for _, id := range layers[r] {
				yMap[id] = y
				y += byID[id].Height + autoLayoutNodeGapY
			}
		}
		for r := maxRank - 1; r >= 0; r-- {
			for i, id := range layers[r] {
				succs := dagOut[id]
				var sameNext []string
				for _, s := range succs {
					if rank[s] == r+1 {
						sameNext = append(sameNext, s)
					}
				}
				if len(sameNext) > 0 {
					sumCenter := 0.0
					for _, s := range sameNext {
						sumCenter += yMap[s] + byID[s].Height*0.5
					}
					idealY := sumCenter/float64(len(sameNext)) - byID[id].Height*0.5
					if i > 0 {
						prevID := layers[r][i-1]
						minAllowed := yMap[prevID] + byID[prevID].Height + autoLayoutNodeGapY
						if idealY < minAllowed {
							idealY = minAllowed
						}
					}
					yMap[id] = idealY
				} else if i > 0 {
					prevID := layers[r][i-1]
					minAllowed := yMap[prevID] + byID[prevID].Height + autoLayoutNodeGapY
					if yMap[id] < minAllowed {
						yMap[id] = minAllowed
					}
				}
			}
		}

		// Shift component so its minimum Y aligns cleanly at curCompTopY.
		minCompY := math.MaxFloat64
		maxCompB := -math.MaxFloat64
		for _, id := range comp {
			if yMap[id] < minCompY {
				minCompY = yMap[id]
			}
			if b := yMap[id] + byID[id].Height; b > maxCompB {
				maxCompB = b
			}
		}
		shiftY := curCompTopY - minCompY
		for r := 0; r <= maxRank; r++ {
			for _, id := range layers[r] {
				newPos[id] = Point{
					X: SnapToGrid(rankX[r], snapGrid),
					Y: SnapToGrid(yMap[id]+shiftY, snapGrid),
				}
			}
			// Re-verify strict non-overlap after grid snapping.
			for i := 1; i < len(layers[r]); i++ {
				prevID := layers[r][i-1]
				curID := layers[r][i]
				minY := newPos[prevID].Y + byID[prevID].Height + autoLayoutNodeGapY
				if newPos[curID].Y < minY {
					p := newPos[curID]
					p.Y = SnapToGrid(minY, snapGrid)
					if p.Y < minY {
						p.Y += GridSize
					}
					newPos[curID] = p
				}
			}
		}
		for _, id := range comp {
			if b := newPos[id].Y + byID[id].Height; b+autoLayoutCompGapY > curCompTopY {
				curCompTopY = b + autoLayoutCompGapY
			}
		}
	}

	// Arrange any isolated (unconnected) nodes in a clean multi-column grid below connected components.
	if len(isolatedNodes) > 0 {
		const cols = 3
		curY := curCompTopY
		for rowStart := 0; rowStart < len(isolatedNodes); rowStart += cols {
			rowEnd := min(len(isolatedNodes), rowStart+cols)
			curX := originX
			rowMaxH := 0.0
			for i := rowStart; i < rowEnd; i++ {
				id := isolatedNodes[i]
				el := byID[id]
				newPos[id] = Point{
					X: SnapToGrid(curX, snapGrid),
					Y: SnapToGrid(curY, snapGrid),
				}
				curX += el.Width + autoLayoutRankGapX*0.6
				if el.Height > rowMaxH {
					rowMaxH = el.Height
				}
			}
			curY += rowMaxH + autoLayoutNodeGapY
		}
	}

	changed := false
	for id, pt := range newPos {
		el := byID[id]
		if el == nil {
			continue
		}
		if math.Abs(el.X-pt.X) > 0.01 || math.Abs(el.Y-pt.Y) > 0.01 {
			el.X = pt.X
			el.Y = pt.Y
			changed = true
		}
	}

	// Orient bound connector anchors cleanly along the left-to-right flow.
	for i := range elements {
		el := &elements[i]
		if (el.Type != ElementArrow && el.Type != ElementLine) || el.StartBinding == nil || el.EndBinding == nil {
			continue
		}
		u := el.StartBinding.ElementID
		v := el.EndBinding.ElementID
		if !targetIDs[u] || !targetIDs[v] || u == v {
			continue
		}
		fromEl := byID[u]
		toEl := byID[v]
		if fromEl == nil || toEl == nil {
			continue
		}
		wantStart, wantEnd := pickFacingAnchorsLR(*fromEl, *toEl)
		if el.StartBinding.Anchor != wantStart {
			cp := *el.StartBinding
			cp.Anchor = wantStart
			el.StartBinding = &cp
			changed = true
		}
		if el.EndBinding.Anchor != wantEnd {
			cp := *el.EndBinding
			cp.Anchor = wantEnd
			el.EndBinding = &cp
			changed = true
		}
	}

	if changed {
		SyncBoundConnectors(elements, nil)
	}
	return changed
}

func pickFacingAnchorsLR(fromEl, toEl Element) (AnchorPosition, AnchorPosition) {
	if fromEl.X+fromEl.Width <= toEl.X+8 {
		return AnchorRight, AnchorLeft
	}
	if toEl.X+toEl.Width <= fromEl.X+8 {
		return AnchorLeft, AnchorRight
	}
	if fromEl.Y+fromEl.Height <= toEl.Y+8 {
		return AnchorBottom, AnchorTop
	}
	return AnchorTop, AnchorBottom
}

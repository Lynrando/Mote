package whiteboard

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

// ResizeHandle identifies one of the 8 selection resize handles around a bounding box.
type ResizeHandle string

const (
	HandleNW ResizeHandle = "nw"
	HandleN  ResizeHandle = "n"
	HandleNE ResizeHandle = "ne"
	HandleE  ResizeHandle = "e"
	HandleSE ResizeHandle = "se"
	HandleS  ResizeHandle = "s"
	HandleSW ResizeHandle = "sw"
	HandleW  ResizeHandle = "w"
)

// AllResizeHandles lists all 8 resize handles in clockwise order starting at north-west.
var AllResizeHandles = []ResizeHandle{
	HandleNW, HandleN, HandleNE, HandleE, HandleSE, HandleS, HandleSW, HandleW,
}

// AnchorHit describes a magnetic connector snap candidate on a bindable element.
type AnchorHit struct {
	ElementID string
	Anchor    AnchorPosition
	Point     Point
	Distance  float64
}

// AlignmentGuide represents a smart snap guide line rendered while dragging elements.
type AlignmentGuide struct {
	Vertical bool // true = vertical line at Pos from Start..End; false = horizontal
	Pos      float64
	Start    float64
	End      float64
}

// ClampZoom constrains zoom within [MinZoom, MaxZoom].
func ClampZoom(zoom float64) float64 {
	if math.IsNaN(zoom) || math.IsInf(zoom, 0) || zoom <= 0 {
		return 1.0
	}
	return clampFloat(zoom, MinZoom, MaxZoom)
}

// SnapToGrid snaps a world coordinate to the nearest GridSize multiple when enabled.
func SnapToGrid(value float64, enabled bool) float64 {
	if !enabled {
		return value
	}
	return math.Round(value/GridSize) * GridSize
}

// ScreenToWorld converts canvas-local DIP coordinates to infinite world coordinates.
func ScreenToWorld(localPt Point, vp Viewport) Point {
	z := ClampZoom(vp.Zoom)
	return Point{
		X: (localPt.X - vp.X) / z,
		Y: (localPt.Y - vp.Y) / z,
	}
}

// WorldToScreen converts world coordinates to canvas-local DIP coordinates.
func WorldToScreen(worldPt Point, vp Viewport) Point {
	z := ClampZoom(vp.Zoom)
	return Point{
		X: worldPt.X*z + vp.X,
		Y: worldPt.Y*z + vp.Y,
	}
}

// ZoomAroundPoint smoothly zooms vp to nextZoom while keeping localPt stationary on screen.
func ZoomAroundPoint(vp Viewport, nextZoom float64, localPt Point) Viewport {
	oldZ := ClampZoom(vp.Zoom)
	newZ := ClampZoom(nextZoom)
	worldX := (localPt.X - vp.X) / oldZ
	worldY := (localPt.Y - vp.Y) / oldZ
	return Viewport{
		X:    localPt.X - worldX*newZ,
		Y:    localPt.Y - worldY*newZ,
		Zoom: newZ,
	}
}

// Distance returns the Euclidean distance between two points.
func Distance(a, b Point) float64 {
	return math.Hypot(a.X-b.X, a.Y-b.Y)
}

// IsBindableElement reports whether connectors can magnetically bind to el.
func IsBindableElement(el Element) bool {
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky,
		ElementText, ElementFrame, ElementImage, ElementNoteCard:
		return true
	default:
		return false
	}
}

// GetElementAnchorPoint computes the world coordinate for one of the 5 anchors on el.
func GetElementAnchorPoint(el Element, anchor AnchorPosition) Point {
	cx := el.X + el.Width/2
	cy := el.Y + el.Height/2
	switch anchor {
	case AnchorTop:
		return Point{X: cx, Y: el.Y}
	case AnchorRight:
		return Point{X: el.X + el.Width, Y: cy}
	case AnchorBottom:
		return Point{X: cx, Y: el.Y + el.Height}
	case AnchorLeft:
		return Point{X: el.X, Y: cy}
	default:
		return Point{X: cx, Y: cy}
	}
}

// ElementAnchor pairs an anchor name with its world position.
type ElementAnchor struct {
	Anchor AnchorPosition
	Point  Point
}

// GetElementAnchors returns all 5 magnetic anchors for el.
func GetElementAnchors(el Element) []ElementAnchor {
	return []ElementAnchor{
		{Anchor: AnchorTop, Point: GetElementAnchorPoint(el, AnchorTop)},
		{Anchor: AnchorRight, Point: GetElementAnchorPoint(el, AnchorRight)},
		{Anchor: AnchorBottom, Point: GetElementAnchorPoint(el, AnchorBottom)},
		{Anchor: AnchorLeft, Point: GetElementAnchorPoint(el, AnchorLeft)},
		{Anchor: AnchorCenter, Point: GetElementAnchorPoint(el, AnchorCenter)},
	}
}

func checkElementNearestAnchor(pt Point, el *Element, threshold float64, best *AnchorHit) *AnchorHit {
	if !IsBindableElement(*el) {
		return best
	}
	if pt.X < el.X-threshold || pt.X > el.X+el.Width+threshold ||
		pt.Y < el.Y-threshold || pt.Y > el.Y+el.Height+threshold {
		return best
	}
	cx := el.X + el.Width/2
	cy := el.Y + el.Height/2
	anchors := [5]ElementAnchor{
		{Anchor: AnchorTop, Point: Point{X: cx, Y: el.Y}},
		{Anchor: AnchorRight, Point: Point{X: el.X + el.Width, Y: cy}},
		{Anchor: AnchorBottom, Point: Point{X: cx, Y: el.Y + el.Height}},
		{Anchor: AnchorLeft, Point: Point{X: el.X, Y: cy}},
		{Anchor: AnchorCenter, Point: Point{X: cx, Y: cy}},
	}
	for _, cand := range anchors {
		d := Distance(pt, cand.Point)
		if d <= threshold && (best == nil || d < best.Distance) {
			best = &AnchorHit{
				ElementID: el.ID,
				Anchor:    cand.Anchor,
				Point:     cand.Point,
				Distance:  d,
			}
		}
	}
	return best
}

// FindNearestAnchor finds the closest bindable element anchor within threshold (world units).
func FindNearestAnchor(pt Point, elements []Element, excludeIDs map[string]bool, threshold float64) *AnchorHit {
	return findNearestAnchorWithSpatial(pt, elements, nil, excludeIDs, threshold)
}

func findNearestAnchorWithSpatial(pt Point, elements []Element, grid *spatialGrid, excludeIDs map[string]bool, threshold float64) *AnchorHit {
	if threshold <= 0 {
		threshold = 22
	}
	var best *AnchorHit
	if grid != nil {
		queryRect := RectBounds{
			X:      pt.X - threshold,
			Y:      pt.Y - threshold,
			Width:  threshold * 2,
			Height: threshold * 2,
		}
		candidates := grid.querySorted(queryRect, grid.scratch)
		grid.scratch = candidates
		for k := len(candidates) - 1; k >= 0; k-- {
			el := &elements[candidates[k]]
			if excludeIDs[el.ID] {
				continue
			}
			best = checkElementNearestAnchor(pt, el, threshold, best)
		}
		return best
	}
	for i := len(elements) - 1; i >= 0; i-- {
		el := &elements[i]
		if excludeIDs[el.ID] {
			continue
		}
		best = checkElementNearestAnchor(pt, el, threshold, best)
	}
	return best
}

// ComputeConnectorBounds computes the minimal axis-aligned bounding box covering start and end.
func ComputeConnectorBounds(start, end Point) RectBounds {
	minX := math.Min(start.X, end.X)
	minY := math.Min(start.Y, end.Y)
	maxX := math.Max(start.X, end.X)
	maxY := math.Max(start.Y, end.Y)
	return RectBounds{
		X:      minX,
		Y:      minY,
		Width:  math.Max(1, maxX-minX),
		Height: math.Max(1, maxY-minY),
	}
}

// ResolveConnectorEndpoints resolves live world endpoints for an arrow/line, following any bound elements.
func ResolveConnectorEndpoints(el Element, byID map[string]Element) (Point, Point) {
	start := el.StartPoint
	end := el.EndPoint
	if el.StartBinding != nil {
		if target, ok := byID[el.StartBinding.ElementID]; ok {
			start = GetElementAnchorPoint(target, el.StartBinding.Anchor)
		}
	}
	if el.EndBinding != nil {
		if target, ok := byID[el.EndBinding.ElementID]; ok {
			end = GetElementAnchorPoint(target, el.EndBinding.Anchor)
		}
	}
	return start, end
}

func resolveConnectorEndpointsPtr(el *Element, byID map[string]*Element) (Point, Point) {
	start := el.StartPoint
	end := el.EndPoint
	if byID == nil {
		return start, end
	}
	if el.StartBinding != nil {
		if target := byID[el.StartBinding.ElementID]; target != nil {
			start = GetElementAnchorPoint(*target, el.StartBinding.Anchor)
		}
	}
	if el.EndBinding != nil {
		if target := byID[el.EndBinding.ElementID]; target != nil {
			end = GetElementAnchorPoint(*target, el.EndBinding.Anchor)
		}
	}
	return start, end
}

const orthoStubDistance = 24.0

func orthoAnchorNormal(anchor AnchorPosition, pt, toward Point, box *RectBounds) (dx, dy float64, explicit bool) {
	switch anchor {
	case AnchorRight:
		return 1, 0, true
	case AnchorLeft:
		return -1, 0, true
	case AnchorBottom:
		return 0, 1, true
	case AnchorTop:
		return 0, -1, true
	}
	if box != nil {
		if math.Abs(pt.X-(box.X+box.Width)) <= 1.5 {
			return 1, 0, true
		}
		if math.Abs(pt.X-box.X) <= 1.5 {
			return -1, 0, true
		}
		if math.Abs(pt.Y-(box.Y+box.Height)) <= 1.5 {
			return 0, 1, true
		}
		if math.Abs(pt.Y-box.Y) <= 1.5 {
			return 0, -1, true
		}
	}
	if math.Abs(toward.X-pt.X) >= math.Abs(toward.Y-pt.Y) {
		if toward.X >= pt.X {
			return 1, 0, false
		}
		return -1, 0, false
	}
	if toward.Y >= pt.Y {
		return 0, 1, false
	}
	return 0, -1, false
}

func collapseOrthogonalPoints(in []Point) []Point {
	if len(in) <= 2 {
		out := make([]Point, len(in))
		copy(out, in)
		return out
	}
	pts := make([]Point, 0, len(in))
	for _, p := range in {
		if len(pts) == 0 || Distance(pts[len(pts)-1], p) >= 0.5 {
			pts = append(pts, p)
		}
	}
	if len(pts) <= 2 {
		if len(pts) == 1 {
			return []Point{in[0], in[len(in)-1]}
		}
		return pts
	}
	for {
		changed := false
		next := make([]Point, 0, len(pts))
		next = append(next, pts[0])
		for i := 1; i < len(pts)-1; i++ {
			a := next[len(next)-1]
			b := pts[i]
			c := pts[i+1]
			sameX := math.Abs(a.X-b.X) < 0.5 && math.Abs(b.X-c.X) < 0.5
			sameY := math.Abs(a.Y-b.Y) < 0.5 && math.Abs(b.Y-c.Y) < 0.5
			if sameX || sameY {
				changed = true
				continue
			}
			next = append(next, b)
		}
		next = append(next, pts[len(pts)-1])
		pts = next
		if !changed || len(pts) <= 2 {
			break
		}
	}
	// Snap slight floating-point drift so horizontal/vertical segments remain strictly orthogonal.
	for i := 1; i < len(pts)-1; i++ {
		if math.Abs(pts[i].X-pts[i-1].X) < 0.5 {
			pts[i].X = pts[i-1].X
		}
		if math.Abs(pts[i].Y-pts[i-1].Y) < 0.5 {
			pts[i].Y = pts[i-1].Y
		}
	}
	return pts
}

func orthoSegmentHitsBox(a, b Point, box *RectBounds, pad float64) bool {
	if box == nil || box.Width <= 0 || box.Height <= 0 {
		return false
	}
	bx0 := box.X - pad
	by0 := box.Y - pad
	bx1 := box.X + box.Width + pad
	by1 := box.Y + box.Height + pad
	if bx1 <= bx0 || by1 <= by0 {
		return false
	}
	minX := math.Min(a.X, b.X)
	maxX := math.Max(a.X, b.X)
	minY := math.Min(a.Y, b.Y)
	maxY := math.Max(a.Y, b.Y)
	if math.Abs(a.Y-b.Y) < 0.5 {
		// Horizontal segment
		y := (a.Y + b.Y) * 0.5
		return y > by0 && y < by1 && maxX > bx0 && minX < bx1
	}
	if math.Abs(a.X-b.X) < 0.5 {
		// Vertical segment
		x := (a.X + b.X) * 0.5
		return x > bx0 && x < bx1 && maxY > by0 && minY < by1
	}
	return maxX > bx0 && minX < bx1 && maxY > by0 && minY < by1
}

// ComputeOrthogonalConnectorPoints computes smart axis-aligned elbow waypoints from start to end,
// stepping outward along startAnchor/endAnchor normals by a clean 24pt stub, routing around
// startBounds/endBounds so connectors don't cut back through boxes, and collapsing collinear segments.
func ComputeOrthogonalConnectorPoints(
	start, end Point,
	startAnchor, endAnchor AnchorPosition,
	startBounds, endBounds *RectBounds,
) []Point {
	if Distance(start, end) < 1.0 {
		return []Point{start, end}
	}

	sdx, sdy, sExp := orthoAnchorNormal(startAnchor, start, end, startBounds)
	edx, edy, eExp := orthoAnchorNormal(endAnchor, end, start, endBounds)

	if !sExp && !eExp && startBounds == nil && endBounds == nil {
		if math.Abs(start.X-end.X) < 0.5 || math.Abs(start.Y-end.Y) < 0.5 {
			return []Point{start, end}
		}
		if math.Abs(end.X-start.X) >= math.Abs(end.Y-start.Y) {
			mx := (start.X + end.X) * 0.5
			return collapseOrthogonalPoints([]Point{start, {X: mx, Y: start.Y}, {X: mx, Y: end.Y}, end})
		}
		my := (start.Y + end.Y) * 0.5
		return collapseOrthogonalPoints([]Point{start, {X: start.X, Y: my}, {X: end.X, Y: my}, end})
	}

	p1 := Point{X: start.X + sdx*orthoStubDistance, Y: start.Y + sdy*orthoStubDistance}
	if startBounds != nil {
		switch {
		case sdx > 0:
			p1 = Point{X: math.Max(start.X, startBounds.X+startBounds.Width) + orthoStubDistance, Y: start.Y}
		case sdx < 0:
			p1 = Point{X: math.Min(start.X, startBounds.X) - orthoStubDistance, Y: start.Y}
		case sdy > 0:
			p1 = Point{X: start.X, Y: math.Max(start.Y, startBounds.Y+startBounds.Height) + orthoStubDistance}
		case sdy < 0:
			p1 = Point{X: start.X, Y: math.Min(start.Y, startBounds.Y) - orthoStubDistance}
		}
	}

	p2 := Point{X: end.X + edx*orthoStubDistance, Y: end.Y + edy*orthoStubDistance}
	if endBounds != nil {
		switch {
		case edx > 0:
			p2 = Point{X: math.Max(end.X, endBounds.X+endBounds.Width) + orthoStubDistance, Y: end.Y}
		case edx < 0:
			p2 = Point{X: math.Min(end.X, endBounds.X) - orthoStubDistance, Y: end.Y}
		case edy > 0:
			p2 = Point{X: end.X, Y: math.Max(end.Y, endBounds.Y+endBounds.Height) + orthoStubDistance}
		case edy < 0:
			p2 = Point{X: end.X, Y: math.Min(end.Y, endBounds.Y) - orthoStubDistance}
		}
	}

	// Refine stub midpoints when two opposing anchors face each other across a positive gap < 2*stub.
	if sdx == 1 && edx == -1 && end.X > start.X && end.X-start.X < 2*orthoStubDistance {
		mx := (start.X + end.X) * 0.5
		p1.X, p2.X = mx, mx
	} else if sdx == -1 && edx == 1 && start.X > end.X && start.X-end.X < 2*orthoStubDistance {
		mx := (start.X + end.X) * 0.5
		p1.X, p2.X = mx, mx
	} else if sdy == 1 && edy == -1 && end.Y > start.Y && end.Y-start.Y < 2*orthoStubDistance {
		my := (start.Y + end.Y) * 0.5
		p1.Y, p2.Y = my, my
	} else if sdy == -1 && edy == 1 && start.Y > end.Y && start.Y-end.Y < 2*orthoStubDistance {
		my := (start.Y + end.Y) * 0.5
		p1.Y, p2.Y = my, my
	}

	candXs := make([]float64, 0, 12)
	candYs := make([]float64, 0, 12)
	candXs = append(candXs, (p1.X+p2.X)*0.5, p1.X, p2.X)
	candYs = append(candYs, (p1.Y+p2.Y)*0.5, p1.Y, p2.Y)
	if startBounds != nil {
		candXs = append(candXs, startBounds.X-orthoStubDistance, startBounds.X+startBounds.Width+orthoStubDistance)
		candYs = append(candYs, startBounds.Y-orthoStubDistance, startBounds.Y+startBounds.Height+orthoStubDistance)
	}
	if endBounds != nil {
		candXs = append(candXs, endBounds.X-orthoStubDistance, endBounds.X+endBounds.Width+orthoStubDistance)
		candYs = append(candYs, endBounds.Y-orthoStubDistance, endBounds.Y+endBounds.Height+orthoStubDistance)
	}
	if startBounds != nil && endBounds != nil {
		minL := math.Min(startBounds.X, endBounds.X) - orthoStubDistance
		maxR := math.Max(startBounds.X+startBounds.Width, endBounds.X+endBounds.Width) + orthoStubDistance
		minT := math.Min(startBounds.Y, endBounds.Y) - orthoStubDistance
		maxB := math.Max(startBounds.Y+startBounds.Height, endBounds.Y+endBounds.Height) + orthoStubDistance
		candXs = append(candXs, minL, maxR)
		candYs = append(candYs, minT, maxB)
		if startBounds.X+startBounds.Width < endBounds.X {
			candXs = append(candXs, (startBounds.X+startBounds.Width+endBounds.X)*0.5)
		} else if endBounds.X+endBounds.Width < startBounds.X {
			candXs = append(candXs, (endBounds.X+endBounds.Width+startBounds.X)*0.5)
		}
		if startBounds.Y+startBounds.Height < endBounds.Y {
			candYs = append(candYs, (startBounds.Y+startBounds.Height+endBounds.Y)*0.5)
		} else if endBounds.Y+endBounds.Height < startBounds.Y {
			candYs = append(candYs, (endBounds.Y+endBounds.Height+startBounds.Y)*0.5)
		}
	}

	var best []Point
	bestScore := math.MaxFloat64

	evaluate := func(raw []Point) {
		pts := collapseOrthogonalPoints(raw)
		if len(pts) < 2 {
			return
		}
		// Reject non-orthogonal candidates (only evaluate strictly axis-aligned polylines).
		for i := 1; i < len(pts); i++ {
			if math.Abs(pts[i].X-pts[i-1].X) >= 0.5 && math.Abs(pts[i].Y-pts[i-1].Y) >= 0.5 {
				return
			}
		}

		badDirs := 0
		if sExp || startBounds != nil {
			v0x := pts[1].X - pts[0].X
			v0y := pts[1].Y - pts[0].Y
			if v0x*sdx+v0y*sdy <= 0.5 {
				badDirs++
			}
		}
		if eExp || endBounds != nil {
			n := len(pts)
			vnx := pts[n-1].X - pts[n-2].X
			vny := pts[n-1].Y - pts[n-2].Y
			if vnx*(-edx)+vny*(-edy) <= 0.5 {
				badDirs++
			}
		}

		boxHits := 0
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			if i == 1 {
				if orthoSegmentHitsBox(a, b, startBounds, -2.0) {
					boxHits++
				}
				if orthoSegmentHitsBox(a, b, endBounds, 4.0) {
					if !(len(pts) == 2 && orthoSegmentHitsBox(a, b, endBounds, -2.0) == false) {
						boxHits++
					}
				}
			} else if i == len(pts)-1 {
				if orthoSegmentHitsBox(a, b, startBounds, 4.0) {
					boxHits++
				}
				if orthoSegmentHitsBox(a, b, endBounds, -2.0) {
					boxHits++
				}
			} else {
				if orthoSegmentHitsBox(a, b, startBounds, 4.0) {
					boxHits++
				}
				if orthoSegmentHitsBox(a, b, endBounds, 4.0) {
					boxHits++
				}
			}
		}

		totalLen := 0.0
		for i := 1; i < len(pts); i++ {
			totalLen += Distance(pts[i-1], pts[i])
		}
		bends := len(pts) - 2
		score := float64(badDirs)*1e7 + float64(boxHits)*1e5 + totalLen + float64(bends)*28.0
		if score < bestScore {
			bestScore = score
			best = pts
		}
	}

	if math.Abs(p1.X-p2.X) < 0.5 || math.Abs(p1.Y-p2.Y) < 0.5 {
		evaluate([]Point{start, p1, p2, end})
	}
	evaluate([]Point{start, p1, {X: p2.X, Y: p1.Y}, p2, end})
	evaluate([]Point{start, p1, {X: p1.X, Y: p2.Y}, p2, end})

	for _, cx := range candXs {
		evaluate([]Point{start, p1, {X: cx, Y: p1.Y}, {X: cx, Y: p2.Y}, p2, end})
	}
	for _, cy := range candYs {
		evaluate([]Point{start, p1, {X: p1.X, Y: cy}, {X: p2.X, Y: cy}, p2, end})
	}
	for _, cx := range candXs {
		for _, cy := range candYs {
			evaluate([]Point{start, p1, {X: cx, Y: p1.Y}, {X: cx, Y: cy}, {X: p2.X, Y: cy}, p2, end})
			evaluate([]Point{start, p1, {X: p1.X, Y: cy}, {X: cx, Y: cy}, {X: cx, Y: p2.Y}, p2, end})
		}
	}

	if len(best) >= 2 {
		return best
	}
	mx := (start.X + end.X) * 0.5
	return collapseOrthogonalPoints([]Point{start, {X: mx, Y: start.Y}, {X: mx, Y: end.Y}, end})
}

// ResolveConnectorOrthoPoints resolves the live orthogonal elbow waypoints for an arrow or line element.
func ResolveConnectorOrthoPoints(el Element, byID map[string]Element) []Point {
	start := el.StartPoint
	end := el.EndPoint
	var startAnchor, endAnchor AnchorPosition
	var startBounds, endBounds *RectBounds
	if el.StartBinding != nil {
		startAnchor = el.StartBinding.Anchor
		if byID != nil {
			if target, ok := byID[el.StartBinding.ElementID]; ok {
				start = GetElementAnchorPoint(target, el.StartBinding.Anchor)
				b := nonConnectorElementBounds(&target)
				startBounds = &b
			}
		}
	}
	if el.EndBinding != nil {
		endAnchor = el.EndBinding.Anchor
		if byID != nil {
			if target, ok := byID[el.EndBinding.ElementID]; ok {
				end = GetElementAnchorPoint(target, el.EndBinding.Anchor)
				b := nonConnectorElementBounds(&target)
				endBounds = &b
			}
		}
	}
	return ComputeOrthogonalConnectorPoints(start, end, startAnchor, endAnchor, startBounds, endBounds)
}

func resolveConnectorOrthoPointsPtr(el *Element, byID map[string]*Element) []Point {
	start := el.StartPoint
	end := el.EndPoint
	var startAnchor, endAnchor AnchorPosition
	var startBounds, endBounds *RectBounds
	if el.StartBinding != nil {
		startAnchor = el.StartBinding.Anchor
		if byID != nil {
			if target := byID[el.StartBinding.ElementID]; target != nil {
				start = GetElementAnchorPoint(*target, el.StartBinding.Anchor)
				b := nonConnectorElementBounds(target)
				startBounds = &b
			}
		}
	}
	if el.EndBinding != nil {
		endAnchor = el.EndBinding.Anchor
		if byID != nil {
			if target := byID[el.EndBinding.ElementID]; target != nil {
				end = GetElementAnchorPoint(*target, el.EndBinding.Anchor)
				b := nonConnectorElementBounds(target)
				endBounds = &b
			}
		}
	}
	return ComputeOrthogonalConnectorPoints(start, end, startAnchor, endAnchor, startBounds, endBounds)
}

// PolylineMidpoint returns the 50% arc-length point along a polyline.
func PolylineMidpoint(pts []Point) Point {
	if len(pts) == 0 {
		return Point{}
	}
	if len(pts) == 1 {
		return pts[0]
	}
	total := 0.0
	for i := 1; i < len(pts); i++ {
		total += Distance(pts[i-1], pts[i])
	}
	if total < 1e-6 {
		return pts[0]
	}
	half := total * 0.5
	acc := 0.0
	for i := 1; i < len(pts); i++ {
		seg := Distance(pts[i-1], pts[i])
		if acc+seg >= half && seg > 1e-6 {
			t := (half - acc) / seg
			return Point{
				X: pts[i-1].X + (pts[i].X-pts[i-1].X)*t,
				Y: pts[i-1].Y + (pts[i].Y-pts[i-1].Y)*t,
			}
		}
		acc += seg
	}
	return pts[len(pts)-1]
}

// OrthoConnectorTangent returns the outward unit tangent at start (atStart=true) or end (atStart=false) of an orthogonal polyline.
func OrthoConnectorTangent(pts []Point, atStart bool) Point {
	if len(pts) < 2 {
		return Point{X: 1, Y: 0}
	}
	var dx, dy float64
	if atStart {
		dx = pts[0].X - pts[1].X
		dy = pts[0].Y - pts[1].Y
	} else {
		n := len(pts)
		dx = pts[n-1].X - pts[n-2].X
		dy = pts[n-1].Y - pts[n-2].Y
	}
	l := math.Hypot(dx, dy)
	if l < 1e-6 {
		return Point{X: 1, Y: 0}
	}
	return Point{X: dx / l, Y: dy / l}
}

// OrthoConnectorLabelPosition returns the visual center for a label pill along an orthogonal polyline.
func OrthoConnectorLabelPosition(pts []Point, labelW, labelH float64, hasStartHead, hasEndHead bool) Point {
	if len(pts) < 2 {
		if len(pts) == 1 {
			return pts[0]
		}
		return Point{}
	}
	mid := PolylineMidpoint(pts)
	total := 0.0
	for i := 1; i < len(pts); i++ {
		total += Distance(pts[i-1], pts[i])
	}
	headMargin := 16.0
	if hasStartHead {
		headMargin += 18.0
	}
	if hasEndHead {
		headMargin += 18.0
	}
	if total < math.Max(labelW, labelH)+headMargin {
		return Point{X: mid.X, Y: mid.Y - (labelH*0.5 + 10.0)}
	}
	return mid
}

// ConnectorControlPoint returns the quadratic Bezier control point for a curved connector.
func ConnectorControlPoint(start, end Point, routing ConnectorRouting) Point {
	mx := (start.X + end.X) * 0.5
	my := (start.Y + end.Y) * 0.5
	if routing != RoutingCurved {
		return Point{X: mx, Y: my}
	}
	dx := end.X - start.X
	dy := end.Y - start.Y
	dist := math.Hypot(dx, dy)
	if dist < 1e-3 {
		return Point{X: mx, Y: my}
	}
	bend := math.Min(80, dist*0.22)
	nx := -dy / dist
	ny := dx / dist
	return Point{X: mx + nx*bend, Y: my + ny*bend}
}

// ConnectorMidpoint returns the visual midpoint on a straight, curved, or orthogonal connector (for labels).
func ConnectorMidpoint(start, end Point, routing ConnectorRouting) Point {
	if routing == RoutingOrthogonal {
		return PolylineMidpoint(ComputeOrthogonalConnectorPoints(start, end, "", "", nil, nil))
	}
	if routing != RoutingCurved {
		return Point{X: (start.X + end.X) * 0.5, Y: (start.Y + end.Y) * 0.5}
	}
	ctrl := ConnectorControlPoint(start, end, routing)
	return Point{
		X: 0.25*start.X + 0.5*ctrl.X + 0.25*end.X,
		Y: 0.25*start.Y + 0.5*ctrl.Y + 0.25*end.Y,
	}
}

// MeasureApproxTextWidth estimates single-line text width in DIPs with conservative
// full-width CJK metrics (>= fontSize*1.08) for non-painter contexts (hit-testing & SVG export).
func MeasureApproxTextWidth(s string, fontSize float64) float64 {
	var total float64
	for _, r := range s {
		total += approxRuneWidth(r, fontSize)
	}
	return total
}

// ConnectorLabelPosition computes the visual center for a connector's label pill.
// On short or curved connectors where a centered pill would crowd or overlap an arrowhead tip,
// it offsets smoothly along the outward normal so the pill clears both the stroke and arrowheads.
func ConnectorLabelPosition(
	start, end Point,
	routing ConnectorRouting,
	labelW, labelH float64,
	hasStartHead, hasEndHead bool,
) Point {
	if routing == RoutingOrthogonal {
		pts := ComputeOrthogonalConnectorPoints(start, end, "", "", nil, nil)
		return OrthoConnectorLabelPosition(pts, labelW, labelH, hasStartHead, hasEndHead)
	}
	mid := ConnectorMidpoint(start, end, routing)
	dx := end.X - start.X
	dy := end.Y - start.Y
	dist := math.Hypot(dx, dy)
	if dist < 1e-3 {
		return mid
	}

	ux, uy := dx/dist, dy/dist
	nx, ny := -uy, ux

	if routing != RoutingCurved && ny > 0 {
		nx, ny = -nx, -ny
	}

	headMargin := 16.0
	if hasStartHead {
		headMargin += 18.0
	}
	if hasEndHead {
		headMargin += 18.0
	}
	chordSpan := math.Abs(ux)*labelW + math.Abs(uy)*labelH
	if dist < chordSpan+headMargin {
		normalSpan := math.Abs(nx)*labelW + math.Abs(ny)*labelH
		shift := normalSpan*0.5 + 10.0
		return Point{
			X: mid.X + nx*shift,
			Y: mid.Y + ny*shift,
		}
	}

	if routing == RoutingCurved {
		return Point{
			X: mid.X + nx*6.0,
			Y: mid.Y + ny*6.0,
		}
	}
	return mid
}

// ConnectorTangent returns the incoming unit tangent vector at the end (or start if atStart) of a connector.
func ConnectorTangent(start, end Point, routing ConnectorRouting, atStart bool) Point {
	if routing == RoutingOrthogonal {
		pts := ComputeOrthogonalConnectorPoints(start, end, "", "", nil, nil)
		return OrthoConnectorTangent(pts, atStart)
	}
	var dx, dy float64
	if routing == RoutingCurved {
		ctrl := ConnectorControlPoint(start, end, routing)
		if atStart {
			dx, dy = start.X-ctrl.X, start.Y-ctrl.Y
		} else {
			dx, dy = end.X-ctrl.X, end.Y-ctrl.Y
		}
	} else {
		if atStart {
			dx, dy = start.X-end.X, start.Y-end.Y
		} else {
			dx, dy = end.X-start.X, end.Y-start.Y
		}
	}
	l := math.Hypot(dx, dy)
	if l < 1e-6 {
		return Point{X: 1, Y: 0}
	}
	return Point{X: dx / l, Y: dy / l}
}

// SyncBoundConnectors updates the persisted startPoint/endPoint and bounds of any arrow/line
// bound to elements in movedIDs (or all connectors if movedIDs is nil).
func SyncBoundConnectors(elements []Element, movedIDs map[string]bool) {
	if !hasAnyConnector(elements) {
		return
	}
	SyncBoundConnectorsWithIndex(elements, indexElementsPtr(elements), nil, movedIDs)
}

func syncSingleConnectorWithIndex(el *Element, byID map[string]*Element, movedIDs map[string]bool) {
	if el == nil || (el.Type != ElementArrow && el.Type != ElementLine) {
		return
	}
	changed := false
	if el.StartBinding != nil && (movedIDs == nil || movedIDs[el.StartBinding.ElementID]) {
		if target := byID[el.StartBinding.ElementID]; target != nil {
			el.StartPoint = GetElementAnchorPoint(*target, el.StartBinding.Anchor)
			changed = true
		}
	}
	if el.EndBinding != nil && (movedIDs == nil || movedIDs[el.EndBinding.ElementID]) {
		if target := byID[el.EndBinding.ElementID]; target != nil {
			el.EndPoint = GetElementAnchorPoint(*target, el.EndBinding.Anchor)
			changed = true
		}
	}
	if changed {
		b := ComputeConnectorBounds(el.StartPoint, el.EndPoint)
		el.X, el.Y, el.Width, el.Height = b.X, b.Y, b.Width, b.Height
	}
}

// SyncBoundConnectorsWithIndex updates bound arrows/lines using a prebuilt pointer index and
// optional reverse adjacency map (target element ID -> bound connector IDs) so dragging runs in O(deg).
func SyncBoundConnectorsWithIndex(elements []Element, byID map[string]*Element, boundConnectors map[string][]string, movedIDs map[string]bool) {
	if movedIDs != nil && boundConnectors != nil {
		if len(movedIDs) == 0 || len(boundConnectors) == 0 {
			return
		}
		for targetID := range movedIDs {
			for _, connID := range boundConnectors[targetID] {
				syncSingleConnectorWithIndex(byID[connID], byID, movedIDs)
			}
		}
		return
	}
	for i := range elements {
		syncSingleConnectorWithIndex(&elements[i], byID, movedIDs)
	}
}

func elementBoundsFromEndpoints(el *Element, start, end Point, orthoPts []Point) RectBounds {
	minX := math.Min(start.X, end.X)
	minY := math.Min(start.Y, end.Y)
	maxX := math.Max(start.X, end.X)
	maxY := math.Max(start.Y, end.Y)
	if el.Routing == RoutingOrthogonal && len(orthoPts) >= 2 {
		for _, pt := range orthoPts {
			minX = math.Min(minX, pt.X)
			minY = math.Min(minY, pt.Y)
			maxX = math.Max(maxX, pt.X)
			maxY = math.Max(maxY, pt.Y)
		}
	} else if el.Routing == RoutingCurved {
		mid := ConnectorMidpoint(start, end, el.Routing)
		minX = math.Min(minX, mid.X)
		minY = math.Min(minY, mid.Y)
		maxX = math.Max(maxX, mid.X)
		maxY = math.Max(maxY, mid.Y)
	}
	if lbl := strings.TrimSpace(el.Label); lbl != "" {
		lw := math.Max(36, MeasureApproxTextWidth(lbl, 11.5)+16)
		lh := 24.0
		var lc Point
		if el.Routing == RoutingOrthogonal && len(orthoPts) >= 2 {
			lc = OrthoConnectorLabelPosition(orthoPts, lw, lh, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
		} else {
			lc = ConnectorLabelPosition(start, end, el.Routing, lw, lh, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
		}
		minX = math.Min(minX, lc.X-lw/2)
		minY = math.Min(minY, lc.Y-lh/2)
		maxX = math.Max(maxX, lc.X+lw/2)
		maxY = math.Max(maxY, lc.Y+lh/2)
	}
	pad := math.Max(6, el.StrokeWidth*2)
	return RectBounds{
		X:      minX - pad,
		Y:      minY - pad,
		Width:  math.Max(1, maxX-minX+pad*2),
		Height: math.Max(1, maxY-minY+pad*2),
	}
}

func nonConnectorElementBounds(el *Element) RectBounds {
	if el.Type == ElementPen && len(el.Points) > 0 {
		minX, maxX := el.X+el.Points[0].X, el.X+el.Points[0].X
		minY, maxY := el.Y+el.Points[0].Y, el.Y+el.Points[0].Y
		for _, pt := range el.Points[1:] {
			wx, wy := el.X+pt.X, el.Y+pt.Y
			if wx < minX {
				minX = wx
			}
			if wx > maxX {
				maxX = wx
			}
			if wy < minY {
				minY = wy
			}
			if wy > maxY {
				maxY = wy
			}
		}
		pad := math.Max(4, el.StrokeWidth*1.5)
		return RectBounds{
			X:      minX - pad,
			Y:      minY - pad,
			Width:  math.Max(2, maxX-minX+pad*2),
			Height: math.Max(2, maxY-minY+pad*2),
		}
	}
	return RectBounds{
		X:      el.X,
		Y:      el.Y,
		Width:  math.Max(1, el.Width),
		Height: math.Max(1, el.Height),
	}
}

func elementBoundsPtr(el *Element, byID map[string]*Element) RectBounds {
	if el.Type == ElementArrow || el.Type == ElementLine {
		start, end := resolveConnectorEndpointsPtr(el, byID)
		var orthoPts []Point
		if el.Routing == RoutingOrthogonal {
			orthoPts = resolveConnectorOrthoPointsPtr(el, byID)
		}
		return elementBoundsFromEndpoints(el, start, end, orthoPts)
	}
	return nonConnectorElementBounds(el)
}

// ElementBounds computes the exact world bounding box for any element (resolving connector curves & bindings).
func ElementBounds(el Element, byID map[string]Element) RectBounds {
	if el.Type == ElementArrow || el.Type == ElementLine {
		start, end := ResolveConnectorEndpoints(el, byID)
		var orthoPts []Point
		if el.Routing == RoutingOrthogonal {
			orthoPts = ResolveConnectorOrthoPoints(el, byID)
		}
		return elementBoundsFromEndpoints(&el, start, end, orthoPts)
	}
	return nonConnectorElementBounds(&el)
}

// SceneBounds computes the combined bounding box of all elements in the scene.
func SceneBounds(elements []Element) (RectBounds, bool) {
	if len(elements) == 0 {
		return RectBounds{}, false
	}
	var byID map[string]*Element
	if hasAnyConnector(elements) {
		byID = indexElementsPtr(elements)
	}
	return SceneBoundsWithIndex(elements, byID)
}

// SceneBoundsWithIndex computes the combined bounding box of all elements using a prebuilt pointer index.
func SceneBoundsWithIndex(elements []Element, byID map[string]*Element) (RectBounds, bool) {
	if len(elements) == 0 {
		return RectBounds{}, false
	}
	first := elementBoundsPtr(&elements[0], byID)
	minX, minY := first.X, first.Y
	maxX, maxY := first.X+first.Width, first.Y+first.Height
	for i := 1; i < len(elements); i++ {
		b := elementBoundsPtr(&elements[i], byID)
		if b.X < minX {
			minX = b.X
		}
		if b.Y < minY {
			minY = b.Y
		}
		if b.X+b.Width > maxX {
			maxX = b.X + b.Width
		}
		if b.Y+b.Height > maxY {
			maxY = b.Y + b.Height
		}
	}
	return RectBounds{
		X:      minX,
		Y:      minY,
		Width:  math.Max(1, maxX-minX),
		Height: math.Max(1, maxY-minY),
	}, true
}

// SelectionBounds computes the union bounding box of selected element IDs.
func SelectionBounds(elements []Element, selected map[string]bool) (RectBounds, bool) {
	if len(selected) == 0 {
		return RectBounds{}, false
	}
	var byID map[string]*Element
	if hasAnyConnector(elements) {
		byID = indexElementsPtr(elements)
	}
	return SelectionBoundsWithIndex(elements, selected, byID)
}

// SelectionBoundsWithIndex computes the union bounding box of selected element IDs using a prebuilt pointer index.
func SelectionBoundsWithIndex(elements []Element, selected map[string]bool, byID map[string]*Element) (RectBounds, bool) {
	if len(selected) == 0 {
		return RectBounds{}, false
	}
	found := false
	var minX, minY, maxX, maxY float64
	if byID != nil {
		for id := range selected {
			el := byID[id]
			if el == nil {
				continue
			}
			b := elementBoundsPtr(el, byID)
			if !found {
				minX, minY, maxX, maxY = b.X, b.Y, b.X+b.Width, b.Y+b.Height
				found = true
			} else {
				minX = math.Min(minX, b.X)
				minY = math.Min(minY, b.Y)
				maxX = math.Max(maxX, b.X+b.Width)
				maxY = math.Max(maxY, b.Y+b.Height)
			}
		}
	} else {
		for i := range elements {
			el := &elements[i]
			if !selected[el.ID] {
				continue
			}
			b := elementBoundsPtr(el, nil)
			if !found {
				minX, minY, maxX, maxY = b.X, b.Y, b.X+b.Width, b.Y+b.Height
				found = true
			} else {
				minX = math.Min(minX, b.X)
				minY = math.Min(minY, b.Y)
				maxX = math.Max(maxX, b.X+b.Width)
				maxY = math.Max(maxY, b.Y+b.Height)
			}
		}
	}
	if !found {
		return RectBounds{}, false
	}
	return RectBounds{
		X:      minX,
		Y:      minY,
		Width:  math.Max(1, maxX-minX),
		Height: math.Max(1, maxY-minY),
	}, true
}

// ComputeFitViewport computes a centered viewport fitting bounds into viewW×viewH with padding.
func ComputeFitViewport(bounds RectBounds, viewW, viewH, padding float64) Viewport {
	if viewW <= 0 || viewH <= 0 || bounds.Width <= 0 || bounds.Height <= 0 {
		return Viewport{X: 0, Y: 0, Zoom: 1}
	}
	availW := math.Max(40, viewW-padding*2)
	availH := math.Max(40, viewH-padding*2)
	scale := math.Min(availW/bounds.Width, availH/bounds.Height)
	zoom := ClampZoom(math.Min(1.25, scale))
	cx := bounds.X + bounds.Width/2
	cy := bounds.Y + bounds.Height/2
	return Viewport{
		X:    viewW/2 - cx*zoom,
		Y:    viewH/2 - cy*zoom,
		Zoom: zoom,
	}
}

// HitTestElement checks whether world point pt hits el within tolerance (world units).
// Uses cached local-space ui.Path.Contains for freehand pen strokes and geometric precision for diamonds, ellipses, frames, and arrows.
func HitTestElement(pt Point, el Element, byID map[string]Element, tolerance float64) bool {
	if el.Type == ElementArrow || el.Type == ElementLine {
		start, end := ResolveConnectorEndpoints(el, byID)
		var orthoPts []Point
		if el.Routing == RoutingOrthogonal {
			orthoPts = ResolveConnectorOrthoPoints(el, byID)
		}
		return hitTestConnectorWithOrtho(pt, &el, start, end, orthoPts, tolerance)
	}
	return hitTestNonConnector(pt, &el, nil, tolerance)
}

func hitTestElementPtr(pt Point, el *Element, byID map[string]*Element, penCache *canvasPenPathCache, tolerance float64) bool {
	if el.Type == ElementArrow || el.Type == ElementLine {
		start, end := resolveConnectorEndpointsPtr(el, byID)
		var orthoPts []Point
		if el.Routing == RoutingOrthogonal {
			orthoPts = resolveConnectorOrthoPointsPtr(el, byID)
		}
		return hitTestConnectorWithOrtho(pt, el, start, end, orthoPts, tolerance)
	}
	return hitTestNonConnector(pt, el, penCache, tolerance)
}

func hitTestConnector(pt Point, el *Element, start, end Point, tolerance float64) bool {
	var orthoPts []Point
	if el != nil && el.Routing == RoutingOrthogonal {
		var sa, ea AnchorPosition
		if el.StartBinding != nil {
			sa = el.StartBinding.Anchor
		}
		if el.EndBinding != nil {
			ea = el.EndBinding.Anchor
		}
		orthoPts = ComputeOrthogonalConnectorPoints(start, end, sa, ea, nil, nil)
	}
	return hitTestConnectorWithOrtho(pt, el, start, end, orthoPts, tolerance)
}

func hitTestConnectorWithOrtho(pt Point, el *Element, start, end Point, orthoPts []Point, tolerance float64) bool {
	if tolerance < 4 {
		tolerance = 4
	}
	hitDist := math.Max(tolerance, el.StrokeWidth*1.5+6)
	switch el.Routing {
	case RoutingOrthogonal:
		pts := orthoPts
		if len(pts) < 2 {
			pts = ComputeOrthogonalConnectorPoints(start, end, "", "", nil, nil)
		}
		for i := 1; i < len(pts); i++ {
			if distToSegment(pt, pts[i-1], pts[i]) <= hitDist {
				return true
			}
		}
	case RoutingCurved:
		ctrl := ConnectorControlPoint(start, end, el.Routing)
		if distToQuadBezier(pt, start, ctrl, end) <= hitDist {
			return true
		}
	default:
		if distToSegment(pt, start, end) <= hitDist {
			return true
		}
	}
	if lbl := strings.TrimSpace(el.Label); lbl != "" {
		lw := math.Max(36, MeasureApproxTextWidth(lbl, 11.5)+16)
		lh := 24.0
		var lc Point
		if el.Routing == RoutingOrthogonal && len(orthoPts) >= 2 {
			lc = OrthoConnectorLabelPosition(orthoPts, lw, lh, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
		} else {
			lc = ConnectorLabelPosition(start, end, el.Routing, lw, lh, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
		}
		if pt.X >= lc.X-lw/2 && pt.X <= lc.X+lw/2 && pt.Y >= lc.Y-lh/2 && pt.Y <= lc.Y+lh/2 {
			return true
		}
	}
	return false
}

func hitTestNonConnector(pt Point, el *Element, penCache *canvasPenPathCache, tolerance float64) bool {
	if tolerance < 4 {
		tolerance = 4
	}
	switch el.Type {
	case ElementPen:
		b := nonConnectorElementBounds(el)
		if pt.X < b.X-tolerance || pt.X > b.X+b.Width+tolerance ||
			pt.Y < b.Y-tolerance || pt.Y > b.Y+b.Height+tolerance {
			return false
		}
		path := cachedElementPenPathForCanvas(penCache, el)
		if path != nil && path.Contains(float32(pt.X-el.X), float32(pt.Y-el.Y)) {
			return true
		}
		hitDist := math.Max(tolerance, el.StrokeWidth*1.5+4)
		for i := 1; i < len(el.Points); i++ {
			a := Point{X: el.X + el.Points[i-1].X, Y: el.Y + el.Points[i-1].Y}
			c := Point{X: el.X + el.Points[i].X, Y: el.Y + el.Points[i].Y}
			if distToSegment(pt, a, c) <= hitDist {
				return true
			}
		}
		if len(el.Points) == 1 {
			p0 := Point{X: el.X + el.Points[0].X, Y: el.Y + el.Points[0].Y}
			return Distance(pt, p0) <= hitDist
		}
		return false

	case ElementEllipse:
		rx := math.Max(1, el.Width/2) + tolerance*0.5
		ry := math.Max(1, el.Height/2) + tolerance*0.5
		cx := el.X + el.Width/2
		cy := el.Y + el.Height/2
		nx := (pt.X - cx) / rx
		ny := (pt.Y - cy) / ry
		return nx*nx+ny*ny <= 1.0

	case ElementDiamond:
		cx := el.X + el.Width/2
		cy := el.Y + el.Height/2
		rx := math.Max(1, el.Width/2) + tolerance*0.5
		ry := math.Max(1, el.Height/2) + tolerance*0.5
		return math.Abs(pt.X-cx)/rx+math.Abs(pt.Y-cy)/ry <= 1.0

	case ElementFrame:
		headerH := 28.0
		inHeader := pt.X >= el.X && pt.X <= el.X+math.Min(el.Width, 220) &&
			pt.Y >= el.Y-headerH && pt.Y <= el.Y+12
		if inHeader {
			return true
		}
		band := math.Max(10, tolerance)
		inOuter := pt.X >= el.X-band && pt.X <= el.X+el.Width+band &&
			pt.Y >= el.Y-band && pt.Y <= el.Y+el.Height+band
		inInner := pt.X > el.X+band && pt.X < el.X+el.Width-band &&
			pt.Y > el.Y+band && pt.Y < el.Y+el.Height-band
		return inOuter && !inInner

	default:
		return pt.X >= el.X-tolerance*0.3 && pt.X <= el.X+el.Width+tolerance*0.3 &&
			pt.Y >= el.Y-tolerance*0.3 && pt.Y <= el.Y+el.Height+tolerance*0.3
	}
}

// HitTestTopmost finds the topmost element under world point pt.
// Non-frame elements are checked front-to-back first, then frames front-to-back.
func HitTestTopmost(pt Point, elements []Element, tolerance float64) *Element {
	var byID map[string]*Element
	if hasAnyConnector(elements) {
		byID = indexElementsPtr(elements)
	}
	return HitTestTopmostWithIndex(pt, elements, byID, tolerance)
}

// HitTestTopmostWithIndex finds the topmost element under world point pt using a prebuilt pointer index.
func HitTestTopmostWithIndex(pt Point, elements []Element, byID map[string]*Element, tolerance float64) *Element {
	return hitTestTopmostWithSpatial(pt, elements, byID, nil, nil, tolerance)
}

func hitTestTopmostWithSpatial(pt Point, elements []Element, byID map[string]*Element, penCache *canvasPenPathCache, grid *spatialGrid, tolerance float64) *Element {
	if grid != nil {
		pad := math.Max(4, tolerance)
		queryRect := RectBounds{
			X:      pt.X - pad,
			Y:      pt.Y - pad,
			Width:  pad * 2,
			Height: pad * 2,
		}
		candidates := grid.querySorted(queryRect, grid.scratch)
		grid.scratch = candidates
		for k := len(candidates) - 1; k >= 0; k-- {
			el := &elements[candidates[k]]
			if el.Type == ElementFrame {
				continue
			}
			if hitTestElementPtr(pt, el, byID, penCache, tolerance) {
				cp := *el
				return &cp
			}
		}
		for k := len(candidates) - 1; k >= 0; k-- {
			el := &elements[candidates[k]]
			if el.Type != ElementFrame {
				continue
			}
			if hitTestElementPtr(pt, el, byID, penCache, tolerance) {
				cp := *el
				return &cp
			}
		}
		return nil
	}
	for i := len(elements) - 1; i >= 0; i-- {
		if elements[i].Type == ElementFrame {
			continue
		}
		if hitTestElementPtr(pt, &elements[i], byID, penCache, tolerance) {
			el := elements[i]
			return &el
		}
	}
	for i := len(elements) - 1; i >= 0; i-- {
		if elements[i].Type != ElementFrame {
			continue
		}
		if hitTestElementPtr(pt, &elements[i], byID, penCache, tolerance) {
			el := elements[i]
			return &el
		}
	}
	return nil
}

// ResizeHandlePos returns the world coordinate of handle on bounds.
func ResizeHandlePos(b RectBounds, h ResizeHandle) Point {
	cx := b.X + b.Width/2
	cy := b.Y + b.Height/2
	switch h {
	case HandleNW:
		return Point{X: b.X, Y: b.Y}
	case HandleN:
		return Point{X: cx, Y: b.Y}
	case HandleNE:
		return Point{X: b.X + b.Width, Y: b.Y}
	case HandleE:
		return Point{X: b.X + b.Width, Y: cy}
	case HandleSE:
		return Point{X: b.X + b.Width, Y: b.Y + b.Height}
	case HandleS:
		return Point{X: cx, Y: b.Y + b.Height}
	case HandleSW:
		return Point{X: b.X, Y: b.Y + b.Height}
	case HandleW:
		return Point{X: b.X, Y: cy}
	default:
		return Point{X: cx, Y: cy}
	}
}

// HitTestResizeHandle checks if worldPt hits one of the 8 resize handles around bounds.
func HitTestResizeHandle(worldPt Point, bounds RectBounds, zoom float64) (ResizeHandle, bool) {
	radius := 9.0 / ClampZoom(zoom)
	for _, h := range AllResizeHandles {
		pos := ResizeHandlePos(bounds, h)
		if math.Abs(worldPt.X-pos.X) <= radius && math.Abs(worldPt.Y-pos.Y) <= radius {
			return h, true
		}
	}
	return "", false
}

// QuickConnectPort describes one of the 4 exterior edge anchor ports shown around a single
// selected shape/card in ToolSelect so users can drag out a bound arrow without switching tools.
type QuickConnectPort struct {
	Anchor   AnchorPosition
	PortPt   Point // exterior dot center in world coordinates
	AnchorPt Point // exact shape edge binding point in world coordinates
}

func isQuickConnectableElement(el Element) bool {
	if el.Locked {
		return false
	}
	switch el.Type {
	case ElementArrow, ElementLine, ElementPen, ElementFrame:
		return false
	default:
		return true
	}
}

// QuickConnectPorts returns the 4 exterior quick-connect port points (top, right, bottom, left)
// positioned cleanly outside the selection resize handles for a single connectable element.
func QuickConnectPorts(el Element, zoom float64) []QuickConnectPort {
	if !isQuickConnectableElement(el) {
		return nil
	}
	offset := 18.0 / ClampZoom(zoom)
	cx := el.X + el.Width/2
	cy := el.Y + el.Height/2
	return []QuickConnectPort{
		{Anchor: AnchorTop, PortPt: Point{X: cx, Y: el.Y - offset}, AnchorPt: GetElementAnchorPoint(el, AnchorTop)},
		{Anchor: AnchorRight, PortPt: Point{X: el.X + el.Width + offset, Y: cy}, AnchorPt: GetElementAnchorPoint(el, AnchorRight)},
		{Anchor: AnchorBottom, PortPt: Point{X: cx, Y: el.Y + el.Height + offset}, AnchorPt: GetElementAnchorPoint(el, AnchorBottom)},
		{Anchor: AnchorLeft, PortPt: Point{X: el.X - offset, Y: cy}, AnchorPt: GetElementAnchorPoint(el, AnchorLeft)},
	}
}

// HitTestQuickConnectPort checks whether worldPt hits one of el's 4 exterior quick-connect ports.
func HitTestQuickConnectPort(worldPt Point, el Element, zoom float64) (QuickConnectPort, bool) {
	ports := QuickConnectPorts(el, zoom)
	if len(ports) == 0 {
		return QuickConnectPort{}, false
	}
	radius := 8.5 / ClampZoom(zoom)
	for _, p := range ports {
		if Distance(worldPt, p.PortPt) <= radius {
			return p, true
		}
	}
	return QuickConnectPort{}, false
}

// CursorForResizeHandle maps a ResizeHandle to the matching native OS cursor.
func CursorForResizeHandle(h ResizeHandle) ui.Cursor {
	switch h {
	case HandleNW, HandleSE:
		return ui.CursorResizeNWSE
	case HandleNE, HandleSW:
		return ui.CursorResizeNESW
	case HandleN, HandleS:
		return ui.CursorResizeNS
	case HandleE, HandleW:
		return ui.CursorResizeEW
	default:
		return ui.CursorDefault
	}
}

// ApplyResize computes new RectBounds when dragging handle by (dx, dy) in world units.
// When keepAspect is true, corner handles preserve orig's aspect ratio.
func ApplyResize(orig RectBounds, h ResizeHandle, dx, dy float64, keepAspect bool, minW, minH float64) RectBounds {
	if minW < 16 {
		minW = 16
	}
	if minH < 16 {
		minH = 16
	}
	left := orig.X
	top := orig.Y
	right := orig.X + orig.Width
	bottom := orig.Y + orig.Height

	switch h {
	case HandleNW:
		left += dx
		top += dy
	case HandleN:
		top += dy
	case HandleNE:
		right += dx
		top += dy
	case HandleE:
		right += dx
	case HandleSE:
		right += dx
		bottom += dy
	case HandleS:
		bottom += dy
	case HandleSW:
		left += dx
		bottom += dy
	case HandleW:
		left += dx
	}

	if right-left < minW {
		if h == HandleNW || h == HandleW || h == HandleSW {
			left = right - minW
		} else {
			right = left + minW
		}
	}
	if bottom-top < minH {
		if h == HandleNW || h == HandleN || h == HandleNE {
			top = bottom - minH
		} else {
			bottom = top + minH
		}
	}

	if keepAspect && orig.Width > 0 && orig.Height > 0 &&
		(h == HandleNW || h == HandleNE || h == HandleSE || h == HandleSW) {
		aspect := orig.Width / orig.Height
		w := right - left
		ht := bottom - top
		if w/ht > aspect {
			ht = math.Max(minH, w/aspect)
			w = ht * aspect
		} else {
			w = math.Max(minW, ht*aspect)
			ht = w / aspect
		}
		switch h {
		case HandleNW:
			left = orig.X + orig.Width - w
			top = orig.Y + orig.Height - ht
			right = orig.X + orig.Width
			bottom = orig.Y + orig.Height
		case HandleNE:
			left = orig.X
			right = orig.X + w
			top = orig.Y + orig.Height - ht
			bottom = orig.Y + orig.Height
		case HandleSW:
			left = orig.X + orig.Width - w
			right = orig.X + orig.Width
			top = orig.Y
			bottom = orig.Y + ht
		case HandleSE:
			left = orig.X
			right = orig.X + w
			top = orig.Y
			bottom = orig.Y + ht
		}
	}

	return RectBounds{
		X:      left,
		Y:      top,
		Width:  math.Max(minW, right-left),
		Height: math.Max(minH, bottom-top),
	}
}

// ElementsInsideFrame returns IDs of all non-frame elements enclosed by frame.
// When a frame is dragged, all enclosed elements automatically move along with it!
func ElementsInsideFrame(frame Element, all []Element) []string {
	if frame.Type != ElementFrame {
		return nil
	}
	byID := indexElements(all)
	out := make([]string, 0)
	for _, el := range all {
		if el.ID == frame.ID || el.Type == ElementFrame {
			continue
		}
		b := ElementBounds(el, byID)
		cx := b.X + b.Width/2
		cy := b.Y + b.Height/2
		if cx >= frame.X && cx <= frame.X+frame.Width &&
			cy >= frame.Y && cy <= frame.Y+frame.Height {
			out = append(out, el.ID)
		}
	}
	return out
}

// ElementsInMarquee returns all elements intersecting marquee rect.
func ElementsInMarquee(marquee RectBounds, elements []Element) []string {
	var byID map[string]*Element
	if hasAnyConnector(elements) {
		byID = indexElementsPtr(elements)
	}
	return ElementsInMarqueeWithIndex(marquee, elements, byID)
}

// ElementsInMarqueeWithIndex returns all elements intersecting marquee rect using a prebuilt pointer index.
func ElementsInMarqueeWithIndex(marquee RectBounds, elements []Element, byID map[string]*Element) []string {
	return elementsInMarqueeWithSpatial(marquee, elements, byID, nil)
}

func elementsInMarqueeWithSpatial(marquee RectBounds, elements []Element, byID map[string]*Element, grid *spatialGrid) []string {
	norm := normalizeRectBounds(marquee)
	out := make([]string, 0)
	if grid != nil {
		candidates := grid.querySorted(norm, grid.scratch)
		grid.scratch = candidates
		for _, idx := range candidates {
			el := &elements[idx]
			if rectsIntersect(norm, elementBoundsPtr(el, byID)) {
				out = append(out, el.ID)
			}
		}
		return out
	}
	for i := range elements {
		el := &elements[i]
		b := elementBoundsPtr(el, byID)
		if rectsIntersect(norm, b) {
			out = append(out, el.ID)
		}
	}
	return out
}

// ComputeAlignmentGuides snaps a moving bounding box against sibling edges & centers
// within threshold (world units) and returns the snap delta and visual guide lines.
func ComputeAlignmentGuides(moving RectBounds, others []Element, exclude map[string]bool, threshold float64) (dx, dy float64, guides []AlignmentGuide) {
	var byID map[string]*Element
	if hasAnyConnector(others) {
		byID = indexElementsPtr(others)
	}
	return ComputeAlignmentGuidesWithIndex(moving, others, byID, exclude, threshold)
}

// ComputeAlignmentGuidesWithIndex snaps a moving bounding box against sibling edges & centers
// using a prebuilt pointer index instead of copying elements into a temporary map.
func ComputeAlignmentGuidesWithIndex(moving RectBounds, others []Element, byID map[string]*Element, exclude map[string]bool, threshold float64) (dx, dy float64, guides []AlignmentGuide) {
	return computeAlignmentGuidesWithSpatial(moving, others, byID, nil, RectBounds{}, exclude, threshold)
}

func computeAlignmentGuidesWithSpatial(
	moving RectBounds,
	others []Element,
	byID map[string]*Element,
	grid *spatialGrid,
	viewport RectBounds,
	exclude map[string]bool,
	threshold float64,
) (dx, dy float64, guides []AlignmentGuide) {
	if threshold <= 0 {
		threshold = 6
	}

	mXs := [3]float64{moving.X, moving.X + moving.Width/2, moving.X + moving.Width}
	mYs := [3]float64{moving.Y, moving.Y + moving.Height/2, moving.Y + moving.Height}

	bestDX := threshold + 1
	bestDY := threshold + 1
	var bestXGuide *AlignmentGuide
	var bestYGuide *AlignmentGuide

	hasViewport := viewport.Width > 0 && viewport.Height > 0
	var paddedVP RectBounds
	if hasViewport {
		normVP := normalizeRectBounds(viewport)
		paddedVP = RectBounds{
			X:      normVP.X - threshold,
			Y:      normVP.Y - threshold,
			Width:  normVP.Width + threshold*2,
			Height: normVP.Height + threshold*2,
		}
	}

	consider := func(el *Element) {
		if exclude[el.ID] {
			return
		}
		b := elementBoundsPtr(el, byID)
		if hasViewport && !rectsIntersect(paddedVP, b) {
			return
		}
		oXs := [3]float64{b.X, b.X + b.Width/2, b.X + b.Width}
		for _, mx := range mXs {
			for _, ox := range oXs {
				diff := ox - mx
				if math.Abs(diff) <= threshold && math.Abs(diff) < math.Abs(bestDX) {
					bestDX = diff
					bestXGuide = &AlignmentGuide{
						Vertical: true,
						Pos:      ox,
						Start:    math.Min(moving.Y, b.Y) - 16,
						End:      math.Max(moving.Y+moving.Height, b.Y+b.Height) + 16,
					}
				}
			}
		}

		oYs := [3]float64{b.Y, b.Y + b.Height/2, b.Y + b.Height}
		for _, my := range mYs {
			for _, oy := range oYs {
				diff := oy - my
				if math.Abs(diff) <= threshold && math.Abs(diff) < math.Abs(bestDY) {
					bestDY = diff
					bestYGuide = &AlignmentGuide{
						Vertical: false,
						Pos:      oy,
						Start:    math.Min(moving.X, b.X) - 16,
						End:      math.Max(moving.X+moving.Width, b.X+b.Width) + 16,
					}
				}
			}
		}
	}

	if hasViewport && grid != nil {
		candidates := grid.querySorted(paddedVP, grid.scratch)
		grid.scratch = candidates
		for _, idx := range candidates {
			consider(&others[idx])
		}
	} else {
		for i := range others {
			consider(&others[i])
		}
	}

	if bestXGuide != nil {
		dx = bestDX
		guides = append(guides, *bestXGuide)
	}
	if bestYGuide != nil {
		dy = bestDY
		guides = append(guides, *bestYGuide)
	}
	return dx, dy, guides
}

// FindNonOverlappingPosition finds a clean non-overlapping world position for a card of size (width, height).
// When preferred is provided (or default origin), if occluded by existing elements it prioritizes open slots
// along the 4 sides (right, bottom, left, top) of the blocking cards before falling back to a clean grid.
func FindNonOverlappingPosition(elements []Element, width, height float64, preferred *Point) Point {
	const (
		gap    = 28.0
		margin = 16.0
		startX = 80.0
		startY = 80.0
		cols   = 4
	)
	if width <= 0 {
		width = NoteCardCompactWidth
	}
	if height <= 0 {
		height = NoteCardCompactHeight
	}

	byID := indexElements(elements)
	boxes := make([]RectBounds, 0, len(elements))
	for _, el := range elements {
		if el.Type == ElementFrame {
			continue
		}
		boxes = append(boxes, ElementBounds(el, byID))
	}

	findBlocker := func(cx, cy float64) (RectBounds, bool) {
		cand := RectBounds{X: cx, Y: cy, Width: width, Height: height}
		for _, b := range boxes {
			if rectsOverlapMargin(cand, b, margin) {
				return b, true
			}
		}
		return RectBounds{}, false
	}

	target := Point{X: startX, Y: startY}
	if preferred != nil && !math.IsNaN(preferred.X) && !math.IsNaN(preferred.Y) &&
		!math.IsInf(preferred.X, 0) && !math.IsInf(preferred.Y, 0) {
		target = *preferred
	}

	if _, blocked := findBlocker(target.X, target.Y); !blocked {
		return Point{
			X: SnapToGrid(target.X, true),
			Y: SnapToGrid(target.Y, true),
		}
	}

	type seed struct {
		box   RectBounds
		depth int
	}
	queue := make([]seed, 0, 16)
	if b, blocked := findBlocker(target.X, target.Y); blocked {
		queue = append(queue, seed{box: b, depth: 0})
	}
	visited := make(map[[2]int]bool, 32)
	var best *Point
	bestDist := math.MaxFloat64

	for len(queue) > 0 && len(visited) < 64 {
		cur := queue[0]
		queue = queue[1:]

		b := cur.box
		candidates := [4]Point{
			{X: b.X + b.Width + gap, Y: b.Y},  // Right
			{X: b.X, Y: b.Y + b.Height + gap}, // Bottom
			{X: b.X - width - gap, Y: b.Y},    // Left
			{X: b.X, Y: b.Y - height - gap},   // Top
		}
		for _, cand := range candidates {
			cx := math.Round(cand.X/GridSize) * GridSize
			cy := math.Round(cand.Y/GridSize) * GridSize
			key := [2]int{int(cx), int(cy)}
			if visited[key] {
				continue
			}
			visited[key] = true

			blocker, blocked := findBlocker(cx, cy)
			if !blocked {
				d := Distance(Point{X: cx, Y: cy}, target)
				if d < bestDist {
					bestDist = d
					pt := Point{X: cx, Y: cy}
					best = &pt
				}
			} else if cur.depth < 3 {
				queue = append(queue, seed{box: blocker, depth: cur.depth + 1})
			}
		}
		if best != nil && cur.depth >= 1 {
			return *best
		}
	}
	if best != nil {
		return *best
	}

	stepX := math.Ceil((width+gap)/GridSize) * GridSize
	stepY := math.Ceil((height+gap)/GridSize) * GridSize
	for row := 0; row < 200; row++ {
		for col := 0; col < cols; col++ {
			cx := startX + float64(col)*stepX
			cy := startY + float64(row)*stepY
			if _, blocked := findBlocker(cx, cy); !blocked {
				return Point{X: cx, Y: cy}
			}
		}
	}

	maxBottom := startY
	for _, b := range boxes {
		if bottom := b.Y + b.Height + gap; bottom > maxBottom {
			maxBottom = bottom
		}
	}
	return Point{X: startX, Y: math.Ceil(maxBottom/GridSize) * GridSize}
}

// --- internal geometry helpers ---

func hasAnyConnector(elements []Element) bool {
	for i := range elements {
		t := elements[i].Type
		if t == ElementArrow || t == ElementLine {
			return true
		}
	}
	return false
}

func indexElementsPtr(elements []Element) map[string]*Element {
	m := make(map[string]*Element, len(elements))
	for i := range elements {
		m[elements[i].ID] = &elements[i]
	}
	return m
}

func indexElements(elements []Element) map[string]Element {
	m := make(map[string]Element, len(elements))
	for _, el := range elements {
		m[el.ID] = el
	}
	return m
}

func normalizeRectBounds(r RectBounds) RectBounds {
	x, y, w, h := r.X, r.Y, r.Width, r.Height
	if w < 0 {
		x += w
		w = -w
	}
	if h < 0 {
		y += h
		h = -h
	}
	return RectBounds{X: x, Y: y, Width: w, Height: h}
}

func rectsIntersect(a, b RectBounds) bool {
	return a.X <= b.X+b.Width && a.X+a.Width >= b.X &&
		a.Y <= b.Y+b.Height && a.Y+a.Height >= b.Y
}

func rectsOverlapMargin(a, b RectBounds, margin float64) bool {
	return a.X < b.X+b.Width+margin &&
		a.X+a.Width+margin > b.X &&
		a.Y < b.Y+b.Height+margin &&
		a.Y+a.Height+margin > b.Y
}

func distToSegment(p, a, b Point) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	lenSq := dx*dx + dy*dy
	if lenSq < 1e-9 {
		return Distance(p, a)
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / lenSq
	t = clampFloat(t, 0, 1)
	proj := Point{X: a.X + t*dx, Y: a.Y + t*dy}
	return Distance(p, proj)
}

func distToQuadBezier(p, p0, p1, p2 Point) float64 {
	const samples = 24
	prev := p0
	best := math.MaxFloat64
	for i := 1; i <= samples; i++ {
		t := float64(i) / float64(samples)
		u := 1 - t
		cur := Point{
			X: u*u*p0.X + 2*u*t*p1.X + t*t*p2.X,
			Y: u*u*p0.Y + 2*u*t*p1.Y + t*t*p2.Y,
		}
		if d := distToSegment(p, prev, cur); d < best {
			best = d
		}
		prev = cur
	}
	return best
}

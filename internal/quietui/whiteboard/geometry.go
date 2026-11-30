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
		ElementFrame, ElementImage, ElementNoteCard:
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

// FindNearestAnchor finds the closest bindable element anchor within threshold (world units).
func FindNearestAnchor(pt Point, elements []Element, excludeIDs map[string]bool, threshold float64) *AnchorHit {
	if threshold <= 0 {
		threshold = 22
	}
	var best *AnchorHit
	for i := len(elements) - 1; i >= 0; i-- {
		el := elements[i]
		if !IsBindableElement(el) || excludeIDs[el.ID] {
			continue
		}
		if pt.X < el.X-threshold || pt.X > el.X+el.Width+threshold ||
			pt.Y < el.Y-threshold || pt.Y > el.Y+el.Height+threshold {
			continue
		}
		for _, cand := range GetElementAnchors(el) {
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

// ConnectorMidpoint returns the visual midpoint on a straight or curved connector (for labels).
func ConnectorMidpoint(start, end Point, routing ConnectorRouting) Point {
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
	byID := make(map[string]Element, len(elements))
	for _, el := range elements {
		byID[el.ID] = el
	}
	for i := range elements {
		el := &elements[i]
		if el.Type != ElementArrow && el.Type != ElementLine {
			continue
		}
		changed := false
		if el.StartBinding != nil && (movedIDs == nil || movedIDs[el.StartBinding.ElementID]) {
			if target, ok := byID[el.StartBinding.ElementID]; ok {
				el.StartPoint = GetElementAnchorPoint(target, el.StartBinding.Anchor)
				changed = true
			}
		}
		if el.EndBinding != nil && (movedIDs == nil || movedIDs[el.EndBinding.ElementID]) {
			if target, ok := byID[el.EndBinding.ElementID]; ok {
				el.EndPoint = GetElementAnchorPoint(target, el.EndBinding.Anchor)
				changed = true
			}
		}
		if changed {
			b := ComputeConnectorBounds(el.StartPoint, el.EndPoint)
			el.X, el.Y, el.Width, el.Height = b.X, b.Y, b.Width, b.Height
		}
	}
}

// ElementBounds computes the exact world bounding box for any element (resolving connector curves & bindings).
func ElementBounds(el Element, byID map[string]Element) RectBounds {
	if el.Type == ElementArrow || el.Type == ElementLine {
		start, end := ResolveConnectorEndpoints(el, byID)
		minX := math.Min(start.X, end.X)
		minY := math.Min(start.Y, end.Y)
		maxX := math.Max(start.X, end.X)
		maxY := math.Max(start.Y, end.Y)
		if el.Routing == RoutingCurved {
			mid := ConnectorMidpoint(start, end, el.Routing)
			minX = math.Min(minX, mid.X)
			minY = math.Min(minY, mid.Y)
			maxX = math.Max(maxX, mid.X)
			maxY = math.Max(maxY, mid.Y)
		}
		if lbl := strings.TrimSpace(el.Label); lbl != "" {
			lw := math.Max(36, MeasureApproxTextWidth(lbl, 11.5)+16)
			lh := 24.0
			lc := ConnectorLabelPosition(start, end, el.Routing, lw, lh, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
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

// SceneBounds computes the combined bounding box of all elements in the scene.
func SceneBounds(elements []Element) (RectBounds, bool) {
	if len(elements) == 0 {
		return RectBounds{}, false
	}
	byID := indexElements(elements)
	first := ElementBounds(elements[0], byID)
	minX, minY := first.X, first.Y
	maxX, maxY := first.X+first.Width, first.Y+first.Height
	for _, el := range elements[1:] {
		b := ElementBounds(el, byID)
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
	byID := indexElements(elements)
	found := false
	var minX, minY, maxX, maxY float64
	for _, el := range elements {
		if !selected[el.ID] {
			continue
		}
		b := ElementBounds(el, byID)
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
// Uses ui.Path.Contains for freehand pen strokes and geometric precision for diamonds, ellipses, frames, and arrows.
func HitTestElement(pt Point, el Element, byID map[string]Element, tolerance float64) bool {
	if tolerance < 4 {
		tolerance = 4
	}
	switch el.Type {
	case ElementArrow, ElementLine:
		start, end := ResolveConnectorEndpoints(el, byID)
		hitDist := math.Max(tolerance, el.StrokeWidth*1.5+6)
		if el.Routing == RoutingCurved {
			ctrl := ConnectorControlPoint(start, end, el.Routing)
			if distToQuadBezier(pt, start, ctrl, end) <= hitDist {
				return true
			}
		} else {
			if distToSegment(pt, start, end) <= hitDist {
				return true
			}
		}
		if lbl := strings.TrimSpace(el.Label); lbl != "" {
			lw := math.Max(36, MeasureApproxTextWidth(lbl, 11.5)+16)
			lh := 24.0
			lc := ConnectorLabelPosition(start, end, el.Routing, lw, lh, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
			if pt.X >= lc.X-lw/2 && pt.X <= lc.X+lw/2 && pt.Y >= lc.Y-lh/2 && pt.Y <= lc.Y+lh/2 {
				return true
			}
		}
		return false

	case ElementPen:
		b := ElementBounds(el, byID)
		if pt.X < b.X-tolerance || pt.X > b.X+b.Width+tolerance ||
			pt.Y < b.Y-tolerance || pt.Y > b.Y+b.Height+tolerance {
			return false
		}
		outline := GetElementPenOutline(el)
		if len(outline) >= 3 {
			path := BuildPenPath(outline, el.X, el.Y)
			if path.Contains(float32(pt.X), float32(pt.Y)) {
				return true
			}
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
	byID := indexElements(elements)
	for i := len(elements) - 1; i >= 0; i-- {
		if elements[i].Type == ElementFrame {
			continue
		}
		if HitTestElement(pt, elements[i], byID, tolerance) {
			el := elements[i]
			return &el
		}
	}
	for i := len(elements) - 1; i >= 0; i-- {
		if elements[i].Type != ElementFrame {
			continue
		}
		if HitTestElement(pt, elements[i], byID, tolerance) {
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
	norm := normalizeRectBounds(marquee)
	byID := indexElements(elements)
	out := make([]string, 0)
	for _, el := range elements {
		b := ElementBounds(el, byID)
		if rectsIntersect(norm, b) {
			out = append(out, el.ID)
		}
	}
	return out
}

// ComputeAlignmentGuides snaps a moving bounding box against sibling edges & centers
// within threshold (world units) and returns the snap delta and visual guide lines.
func ComputeAlignmentGuides(moving RectBounds, others []Element, exclude map[string]bool, threshold float64) (dx, dy float64, guides []AlignmentGuide) {
	if threshold <= 0 {
		threshold = 6
	}
	byID := indexElements(others)

	mXs := [3]float64{moving.X, moving.X + moving.Width/2, moving.X + moving.Width}
	mYs := [3]float64{moving.Y, moving.Y + moving.Height/2, moving.Y + moving.Height}

	bestDX := threshold + 1
	bestDY := threshold + 1
	var bestXGuide *AlignmentGuide
	var bestYGuide *AlignmentGuide

	for _, el := range others {
		if exclude[el.ID] {
			continue
		}
		b := ElementBounds(el, byID)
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

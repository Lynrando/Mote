package whiteboard

import (
	"math"
	"slices"
	"strings"
	"unsafe"
)

const (
	// spatialCellSize tunes uniform world-space hash buckets to typical whiteboard card/shape scales.
	spatialCellSize = 256.0
	// spatialMaxElementCells clamps elements spanning huge cell footprints into oversized overflow storage
	// so gigantic frames, connectors, or pen strokes never inflate memory or rebuild cost.
	spatialMaxElementCells = 256
	// spatialMaxQueryCells bounds map probes for extreme zoomed-out queries before scanning sequentially.
	spatialMaxQueryCells = 4096
)

type spatialCellKey struct {
	cx int64
	cy int64
}

// spatialGrid is a lazily rebuilt uniform-cell spatial hash storing element indices into a scene's
// Elements slice. Multi-cell query hits are deduplicated via a monotonic queryStamp against seen
// without per-query map allocations. Instances are owned by a single UI thread (not concurrency-safe).
type spatialGrid struct {
	cellSize   float64
	cells      map[spatialCellKey][]int
	oversized  []int
	seen       []uint64
	queryStamp uint64
	scratch    []int

	version  uint64
	dataPtr  uintptr
	elemLen  int
	hasBuilt bool
}

func (g *spatialGrid) ensureBuilt(version uint64, elements []Element, byID map[string]*Element) *spatialGrid {
	var ptr uintptr
	if len(elements) > 0 {
		ptr = uintptr(unsafe.Pointer(unsafe.SliceData(elements)))
	}
	if g.hasBuilt && g.version == version && g.dataPtr == ptr && g.elemLen == len(elements) {
		return g
	}
	g.rebuild(version, ptr, elements, byID)
	return g
}

func (g *spatialGrid) rebuild(version uint64, ptr uintptr, elements []Element, byID map[string]*Element) {
	if g.cellSize <= 0 {
		g.cellSize = spatialCellSize
	}
	n := len(elements)
	g.oversized = g.oversized[:0]
	if n == 0 {
		if len(g.cells) > 64 {
			g.cells = nil
		} else {
			clear(g.cells)
		}
		g.seen = g.seen[:0]
		g.version = version
		g.dataPtr = ptr
		g.elemLen = 0
		g.hasBuilt = true
		return
	}

	if g.cells == nil || len(g.cells) > max(256, n*8) {
		g.cells = make(map[spatialCellKey][]int, min(n*2, 1024))
	} else {
		for k, bucket := range g.cells {
			if len(bucket) > 0 {
				g.cells[k] = bucket[:0]
			}
		}
	}

	if cap(g.seen) < n {
		g.seen = make([]uint64, n)
	} else {
		g.seen = g.seen[:n]
	}

	for i := range elements {
		b := spatialElementBounds(&elements[i], byID)
		cx0, cy0, cx1, cy1, ok := g.cellRange(b)
		if !ok {
			g.oversized = append(g.oversized, i)
			continue
		}
		spanX := cx1 - cx0 + 1
		spanY := cy1 - cy0 + 1
		if spanX <= 0 || spanY <= 0 || spanX > spatialMaxElementCells || spanY > spatialMaxElementCells || spanX*spanY > spatialMaxElementCells {
			g.oversized = append(g.oversized, i)
			continue
		}
		for cy := cy0; cy <= cy1; cy++ {
			for cx := cx0; cx <= cx1; cx++ {
				key := spatialCellKey{cx: cx, cy: cy}
				g.cells[key] = append(g.cells[key], i)
			}
		}
	}

	g.version = version
	g.dataPtr = ptr
	g.elemLen = n
	g.hasBuilt = true
}

func (g *spatialGrid) cellRange(r RectBounds) (int64, int64, int64, int64, bool) {
	cellSize := g.cellSize
	if cellSize <= 0 {
		cellSize = spatialCellSize
	}
	inv := 1.0 / cellSize
	fx0 := math.Floor(r.X * inv)
	fy0 := math.Floor(r.Y * inv)
	fx1 := math.Floor((r.X + r.Width) * inv)
	fy1 := math.Floor((r.Y + r.Height) * inv)
	const maxCellCoord = 1e12
	if !(math.Abs(fx0) <= maxCellCoord && math.Abs(fy0) <= maxCellCoord &&
		math.Abs(fx1) <= maxCellCoord && math.Abs(fy1) <= maxCellCoord) {
		return 0, 0, 0, 0, false
	}
	return int64(fx0), int64(fy0), int64(fx1), int64(fy1), true
}

// queryInto appends deduplicated candidate element indices intersecting rect into dst[:0].
// The boolean reports whether the returned slice is already strictly ascending by element index.
func (g *spatialGrid) queryInto(rect RectBounds, dst []int) ([]int, bool) {
	dst = dst[:0]
	if g == nil || g.elemLen == 0 {
		return dst, true
	}
	if len(g.cells) == 0 {
		return append(dst, g.oversized...), true
	}
	norm := normalizeRectBounds(rect)
	cx0, cy0, cx1, cy1, ok := g.cellRange(norm)
	if ok {
		spanX := cx1 - cx0 + 1
		spanY := cy1 - cy0 + 1
		if spanX <= 0 || spanY <= 0 ||
			spanX > spatialMaxQueryCells || spanY > spatialMaxQueryCells ||
			spanX*spanY > spatialMaxQueryCells ||
			(spanX*spanY > 64 && spanX*spanY > int64(g.elemLen)) {
			ok = false
		}
	}
	if !ok {
		for i := 0; i < g.elemLen; i++ {
			dst = append(dst, i)
		}
		return dst, true
	}

	g.queryStamp++
	if g.queryStamp == 0 {
		clear(g.seen)
		g.queryStamp = 1
	}
	stamp := g.queryStamp
	for cy := cy0; cy <= cy1; cy++ {
		for cx := cx0; cx <= cx1; cx++ {
			for _, idx := range g.cells[spatialCellKey{cx: cx, cy: cy}] {
				if g.seen[idx] != stamp {
					g.seen[idx] = stamp
					dst = append(dst, idx)
				}
			}
		}
	}
	for _, idx := range g.oversized {
		if g.seen[idx] != stamp {
			g.seen[idx] = stamp
			dst = append(dst, idx)
		}
	}
	return dst, len(dst) <= 1
}

// querySorted returns deduplicated candidate element indices intersecting rect sorted ascending
// (matching painter's z-order) using dst's backing array when sufficient.
func (g *spatialGrid) querySorted(rect RectBounds, dst []int) []int {
	out, sorted := g.queryInto(rect, dst)
	if !sorted {
		slices.Sort(out)
	}
	return out
}

// spatialElementBounds returns a conservative world-space bounding box covering draw culling,
// curved connector geometry and labels, stroke padding, frame header/border hit bands, and pen strokes.
func spatialElementBounds(el *Element, byID map[string]*Element) RectBounds {
	switch el.Type {
	case ElementArrow, ElementLine:
		start, end := resolveConnectorEndpointsPtr(el, byID)
		minX := math.Min(start.X, end.X)
		minY := math.Min(start.Y, end.Y)
		maxX := math.Max(start.X, end.X)
		maxY := math.Max(start.Y, end.Y)
		pad := math.Max(48.0, el.StrokeWidth*2+6)
		var orthoPts []Point
		if el.Routing == RoutingOrthogonal {
			orthoPts = resolveConnectorOrthoPointsPtr(el, byID)
			for _, pt := range orthoPts {
				minX = math.Min(minX, pt.X)
				minY = math.Min(minY, pt.Y)
				maxX = math.Max(maxX, pt.X)
				maxY = math.Max(maxY, pt.Y)
			}
		} else if el.Routing == RoutingCurved {
			ctrl := ConnectorControlPoint(start, end, el.Routing)
			minX = math.Min(minX, ctrl.X)
			minY = math.Min(minY, ctrl.Y)
			maxX = math.Max(maxX, ctrl.X)
			maxY = math.Max(maxY, ctrl.Y)
			if curvePad := math.Hypot(end.X-start.X, end.Y-start.Y) * 0.35; curvePad > pad {
				pad = curvePad
			}
		}
		minX -= pad
		minY -= pad
		maxX += pad
		maxY += pad
		if lbl := strings.TrimSpace(el.Label); lbl != "" {
			lw := math.Max(36, MeasureApproxTextWidth(lbl, 11.5)+16)
			lh := 24.0
			var lc Point
			if el.Routing == RoutingOrthogonal && len(orthoPts) >= 2 {
				lc = OrthoConnectorLabelPosition(orthoPts, lw, lh, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
			} else {
				lc = ConnectorLabelPosition(start, end, el.Routing, lw, lh, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
			}
			lpad := math.Max(6, el.StrokeWidth*2)
			minX = math.Min(minX, lc.X-lw/2-lpad)
			minY = math.Min(minY, lc.Y-lh/2-lpad)
			maxX = math.Max(maxX, lc.X+lw/2+lpad)
			maxY = math.Max(maxY, lc.Y+lh/2+lpad)
		}
		return RectBounds{
			X:      minX,
			Y:      minY,
			Width:  math.Max(1, maxX-minX),
			Height: math.Max(1, maxY-minY),
		}
	case ElementFrame:
		w := math.Max(1, el.Width)
		h := math.Max(1, el.Height)
		return RectBounds{
			X:      el.X - 10,
			Y:      el.Y - 28,
			Width:  w + 20,
			Height: h + 38,
		}
	case ElementPen:
		w := math.Max(1, el.Width)
		h := math.Max(1, el.Height)
		if len(el.Points) == 0 {
			return RectBounds{X: el.X, Y: el.Y, Width: w, Height: h}
		}
		pb := nonConnectorElementBounds(el)
		minX := math.Min(el.X, pb.X)
		minY := math.Min(el.Y, pb.Y)
		maxX := math.Max(el.X+w, pb.X+pb.Width)
		maxY := math.Max(el.Y+h, pb.Y+pb.Height)
		return RectBounds{
			X:      minX,
			Y:      minY,
			Width:  math.Max(1, maxX-minX),
			Height: math.Max(1, maxY-minY),
		}
	default:
		return RectBounds{
			X:      el.X,
			Y:      el.Y,
			Width:  math.Max(1, el.Width),
			Height: math.Max(1, el.Height),
		}
	}
}

package whiteboard

import (
	"container/list"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

const (
	kappaEllipse         = 0.5522847498
	penDraftChunkSize    = 32
	penDraftChunkOverlap = 3
)

// --- GPU Painting Pipeline (shared by live canvas, embedded preview, and 2× PNG export!) ---

type dotGridTileKey struct {
	col      ui.Color
	scaleInt int
}

type dotGridTileEntry struct {
	key dotGridTileKey
	bmp *ui.Bitmap
}

const (
	dotGridTileDots       = 4
	dotGridNormSpacing    = 32.0
	dotGridNormRadius     = 1.8
	maxDotGridTileEntries = 16
)

var (
	dotGridTileMu    sync.Mutex
	dotGridTileLRU   = list.New()
	dotGridTileCache = make(map[dotGridTileKey]*list.Element, maxDotGridTileEntries)
)

// getDotGridTile returns a small canonical 4x4-cell dot texture rasterized at dotGridNormSpacing
// and integer DPI scale (256x256px = 256 KiB at 2x Retina), keyed strictly by (col, scaleInt)
// in a bounded 16-entry LRU cache so pinch/wheel zooming triggers zero CPU rasterization.
func getDotGridTile(col ui.Color, scale float32) *ui.Bitmap {
	if scale < 1 {
		scale = 1
	} else if scale > 2 {
		scale = 2
	}
	scaleInt := max(1, int(math.Round(float64(scale))))

	key := dotGridTileKey{
		col:      col,
		scaleInt: scaleInt,
	}
	dotGridTileMu.Lock()
	if elem, ok := dotGridTileCache[key]; ok {
		dotGridTileLRU.MoveToFront(elem)
		bmp := elem.Value.(*dotGridTileEntry).bmp
		dotGridTileMu.Unlock()
		return bmp
	}
	dotGridTileMu.Unlock()

	stepPx := dotGridNormSpacing * float64(scaleInt)
	pxW := max(1, int(math.Round(stepPx*dotGridTileDots)))
	pxH := pxW
	img := image.NewNRGBA(image.Rect(0, 0, pxW, pxH))

	rPx := dotGridNormRadius * float64(scaleInt)
	aa := 0.75
	for gy := 0; gy < dotGridTileDots; gy++ {
		cy := (float64(gy) + 0.5) * stepPx
		y0 := max(0, int(math.Floor(cy-rPx-1)))
		y1 := min(pxH-1, int(math.Ceil(cy+rPx+1)))
		for gx := 0; gx < dotGridTileDots; gx++ {
			cx := (float64(gx) + 0.5) * stepPx
			x0 := max(0, int(math.Floor(cx-rPx-1)))
			x1 := min(pxW-1, int(math.Ceil(cx+rPx+1)))
			for py := y0; py <= y1; py++ {
				dy := (float64(py) + 0.5) - cy
				for px := x0; px <= x1; px++ {
					dx := (float64(px) + 0.5) - cx
					dist := math.Hypot(dx, dy)
					cov := clampFloat((rPx+aa*0.5-dist)/aa, 0, 1)
					if cov <= 0 {
						continue
					}
					a := uint8(math.Round(float64(col.A) * cov))
					if a == 0 {
						continue
					}
					img.SetNRGBA(px, py, color.NRGBA{R: col.R, G: col.G, B: col.B, A: a})
				}
			}
		}
	}

	bmp := ui.NewBitmap(img)
	dotGridTileMu.Lock()
	defer dotGridTileMu.Unlock()
	if existing, ok := dotGridTileCache[key]; ok {
		dotGridTileLRU.MoveToFront(existing)
		return existing.Value.(*dotGridTileEntry).bmp
	}
	elem := dotGridTileLRU.PushFront(&dotGridTileEntry{key: key, bmp: bmp})
	dotGridTileCache[key] = elem
	for dotGridTileLRU.Len() > maxDotGridTileEntries {
		oldest := dotGridTileLRU.Back()
		if oldest == nil {
			break
		}
		dotGridTileLRU.Remove(oldest)
		delete(dotGridTileCache, oldest.Value.(*dotGridTileEntry).key)
	}
	return bmp
}

func drawDotGrid(p *ui.Painter, r ui.Rect, vp Viewport, pal BoardPalette) {
	if r.W <= 0 || r.H <= 0 || pal.CanvasDot.A == 0 {
		return
	}
	z := ClampZoom(vp.Zoom)
	spacing := GridSize * z
	for spacing < 16 {
		spacing *= 2
	}
	for spacing >= 32 {
		spacing /= 2
	}

	bmp := getDotGridTile(pal.CanvasDot, p.Scale())
	tileSize := float32(spacing * dotGridTileDots)
	if bmp == nil || tileSize <= 0 {
		return
	}

	ox := math.Mod(vp.X, spacing)
	if ox < 0 {
		ox += spacing
	}
	oy := math.Mod(vp.Y, spacing)
	if oy < 0 {
		oy += spacing
	}

	startX := r.X + float32(ox-spacing*0.5)
	startY := r.Y + float32(oy-spacing*0.5)
	endX := r.X + r.W
	endY := r.Y + r.H

	p.Clip(r, 0, func() {
		for y := startY; y < endY; y += tileSize {
			for x := startX; x < endX; x += tileSize {
				p.Image(bmp, ui.Rect{X: x, Y: y, W: tileSize, H: tileSize}, ui.Contain)
			}
		}
	})
}

const (
	maxPenPathCacheEntries  = 1024
	maxPenPathCacheVertices = 250_000
	maxTextCacheEntries     = 1024
	maxCachedTextBytes      = 4096
)

// evictOldestHalf trims m down to maxEntries/2 by tick timestamp without
// clearing active current-frame entries abruptly or allocating.
func evictOldestHalf[K comparable, V any](m map[K]V, maxEntries int, getTick func(V) uint64) {
	if len(m) < maxEntries {
		return
	}
	var minT, maxT uint64
	first := true
	for _, v := range m {
		t := getTick(v)
		if first {
			minT, maxT = t, t
			first = false
			continue
		}
		if t < minT {
			minT = t
		}
		if t > maxT {
			maxT = t
		}
	}
	target := maxEntries / 2
	if maxT > minT {
		cutoff := minT + (maxT-minT)/2
		for k, v := range m {
			if getTick(v) <= cutoff {
				delete(m, k)
				if len(m) <= target {
					return
				}
			}
		}
	}
	for k, v := range m {
		if getTick(v) < maxT {
			delete(m, k)
			if len(m) <= target {
				return
			}
		}
	}
	for k := range m {
		delete(m, k)
		if len(m) <= target {
			return
		}
	}
}

type penFastEntry struct {
	id           string
	sceneVersion uint64
	geomVersion  uint64
	count        int
	strokeW100   int
	first        PenPoint
	last         PenPoint
	hash         uint64
	vertices     int
	path         *ui.Path
	prev         *penFastEntry
	next         *penFastEntry
}

type canvasPenPathCache struct {
	entries       map[string]*penFastEntry
	head          *penFastEntry
	tail          *penFastEntry
	totalVertices int
	tick          uint64
	sceneVersion  uint64
}

func (c *canvasPenPathCache) reset() {
	if c == nil {
		return
	}
	if len(c.entries) > 0 {
		clear(c.entries)
	}
	c.head = nil
	c.tail = nil
	c.totalVertices = 0
}

func (c *canvasPenPathCache) nextFrame() {
	if c != nil {
		c.tick++
	}
}

func (c *canvasPenPathCache) moveToFront(e *penFastEntry) {
	if c.head == e {
		return
	}
	if e.prev != nil {
		e.prev.next = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	}
	if c.tail == e {
		c.tail = e.prev
	}
	e.prev = nil
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	} else {
		c.tail = e
	}
	c.head = e
}

func (c *canvasPenPathCache) pushFront(e *penFastEntry) {
	e.prev = nil
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	} else {
		c.tail = e
	}
	c.head = e
}

func (c *canvasPenPathCache) evictIfNeeded() {
	for len(c.entries) > maxPenPathCacheEntries || (c.totalVertices > maxPenPathCacheVertices && len(c.entries) > 1) {
		oldest := c.tail
		if oldest == nil {
			break
		}
		c.tail = oldest.prev
		if c.tail != nil {
			c.tail.next = nil
		} else {
			c.head = nil
		}
		oldest.prev = nil
		oldest.next = nil
		delete(c.entries, oldest.id)
		c.totalVertices -= oldest.vertices
	}
	if c.totalVertices < 0 {
		c.totalVertices = 0
	}
}

type penPathCacheKey struct {
	id         string
	count      int
	strokeW100 int
	hash       uint64
}

type penPathCacheEntry struct {
	key      penPathCacheKey
	path     *ui.Path
	vertices int
	prev     *penPathCacheEntry
	next     *penPathCacheEntry
}

var (
	penPathCacheMu       sync.Mutex
	penPathCache         = make(map[penPathCacheKey]*penPathCacheEntry, 128)
	penPathCacheHead     *penPathCacheEntry
	penPathCacheTail     *penPathCacheEntry
	penPathCacheVertices int
)

func moveGlobalPenToFrontLocked(e *penPathCacheEntry) {
	if penPathCacheHead == e {
		return
	}
	if e.prev != nil {
		e.prev.next = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	}
	if penPathCacheTail == e {
		penPathCacheTail = e.prev
	}
	e.prev = nil
	e.next = penPathCacheHead
	if penPathCacheHead != nil {
		penPathCacheHead.prev = e
	} else {
		penPathCacheTail = e
	}
	penPathCacheHead = e
}

func pushGlobalPenFrontLocked(e *penPathCacheEntry) {
	e.prev = nil
	e.next = penPathCacheHead
	if penPathCacheHead != nil {
		penPathCacheHead.prev = e
	} else {
		penPathCacheTail = e
	}
	penPathCacheHead = e
}

func evictGlobalPenIfNeededLocked() {
	for len(penPathCache) > maxPenPathCacheEntries || (penPathCacheVertices > maxPenPathCacheVertices && len(penPathCache) > 1) {
		oldest := penPathCacheTail
		if oldest == nil {
			break
		}
		penPathCacheTail = oldest.prev
		if penPathCacheTail != nil {
			penPathCacheTail.next = nil
		} else {
			penPathCacheHead = nil
		}
		oldest.prev = nil
		oldest.next = nil
		delete(penPathCache, oldest.key)
		penPathCacheVertices -= oldest.vertices
	}
	if penPathCacheVertices < 0 {
		penPathCacheVertices = 0
	}
}

func hashPenPoints(pts []PenPoint) uint64 {
	var h uint64 = 14695981039346656037
	const prime uint64 = 1099511628211
	for _, pt := range pts {
		h ^= math.Float64bits(pt.X)
		h *= prime
		h ^= math.Float64bits(pt.Y)
		h *= prime
		if pt.HasPressure {
			h ^= 1
			h *= prime
			h ^= math.Float64bits(pt.Pressure)
			h *= prime
		} else {
			h *= prime
		}
	}
	return h
}

func cachedElementPenPath(el Element) *ui.Path {
	if len(el.Points) == 0 {
		return nil
	}
	sw100 := int(math.Round(el.StrokeWidth * 100))
	path, _ := cachedElementPenPathWithHash(el, sw100, hashPenPoints(el.Points))
	return path
}

func cachedElementPenPathWithHash(el Element, sw100 int, hash uint64) (*ui.Path, int) {
	key := penPathCacheKey{
		id:         el.ID,
		count:      len(el.Points),
		strokeW100: sw100,
		hash:       hash,
	}
	penPathCacheMu.Lock()
	if ent, ok := penPathCache[key]; ok {
		moveGlobalPenToFrontLocked(ent)
		path, verts := ent.path, ent.vertices
		penPathCacheMu.Unlock()
		return path, verts
	}
	penPathCacheMu.Unlock()

	outline := GetElementPenOutline(el)
	var path *ui.Path
	if len(outline) >= 3 {
		path = BuildPenPath(outline, 0, 0)
	}
	verts := len(outline)
	if verts == 0 {
		verts = len(el.Points)
	}
	ent := &penPathCacheEntry{key: key, path: path, vertices: verts}
	penPathCacheMu.Lock()
	if existing, ok := penPathCache[key]; ok {
		moveGlobalPenToFrontLocked(existing)
		p, v := existing.path, existing.vertices
		penPathCacheMu.Unlock()
		return p, v
	}
	penPathCache[key] = ent
	pushGlobalPenFrontLocked(ent)
	penPathCacheVertices += verts
	evictGlobalPenIfNeededLocked()
	penPathCacheMu.Unlock()
	return path, verts
}

func cachedElementPenPathForCanvas(cache *canvasPenPathCache, el *Element) *ui.Path {
	pts := el.Points
	n := len(pts)
	if n == 0 {
		return nil
	}
	if cache == nil || el.ID == "" {
		return cachedElementPenPath(*el)
	}
	sw100 := int(math.Round(el.StrokeWidth * 100))
	sceneVer := cache.sceneVersion
	geomVer := el.geomVersion
	first, last := pts[0], pts[n-1]

	if ent := cache.entries[el.ID]; ent != nil {
		// Per-element geomVersion fast path: skips hashing unrelated pen strokes even when
		// dragging/editing other elements bumps cv.sceneVersion.
		if geomVer != 0 && ent.geomVersion == geomVer && ent.count == n && ent.strokeW100 == sw100 && ent.first == first && ent.last == last {
			cache.moveToFront(ent)
			return ent.path
		}
		// Unstamped external Element fallback: steady sceneVersion still hits in O(1) with 0 allocs.
		if geomVer == 0 && sceneVer != 0 && ent.sceneVersion == sceneVer && ent.count == n && ent.strokeW100 == sw100 {
			cache.moveToFront(ent)
			return ent.path
		}
		h := hashPenPoints(pts)
		if ent.count == n && ent.strokeW100 == sw100 && ent.hash == h {
			ent.sceneVersion = sceneVer
			ent.geomVersion = geomVer
			ent.first = first
			ent.last = last
			cache.moveToFront(ent)
			return ent.path
		}
		path, verts := cachedElementPenPathWithHash(*el, sw100, h)
		cache.totalVertices += verts - ent.vertices
		ent.sceneVersion = sceneVer
		ent.geomVersion = geomVer
		ent.count = n
		ent.strokeW100 = sw100
		ent.first = first
		ent.last = last
		ent.hash = h
		ent.vertices = verts
		ent.path = path
		cache.moveToFront(ent)
		cache.evictIfNeeded()
		return path
	}

	h := hashPenPoints(pts)
	path, verts := cachedElementPenPathWithHash(*el, sw100, h)
	if cache.entries == nil {
		cache.entries = make(map[string]*penFastEntry, 64)
	}
	ent := &penFastEntry{
		id:           el.ID,
		sceneVersion: sceneVer,
		geomVersion:  geomVer,
		count:        n,
		strokeW100:   sw100,
		first:        first,
		last:         last,
		hash:         h,
		vertices:     verts,
		path:         path,
	}
	cache.entries[el.ID] = ent
	cache.pushFront(ent)
	cache.totalVertices += verts
	cache.evictIfNeeded()
	return path
}

func quantizeImageMaxSide(raw float64) int {
	side := int(math.Ceil(raw))
	switch {
	case side <= 256:
		return 256
	case side <= 512:
		return 512
	case side <= 1024:
		return 1024
	default:
		return 2048
	}
}

func elementIntersectsVisibleWorld(el *Element, byID map[string]*Element, visMinX, visMinY, visMaxX, visMaxY float64) bool {
	if el.Type == ElementArrow || el.Type == ElementLine {
		start, end := resolveConnectorEndpointsPtr(el, byID)
		minX := math.Min(start.X, end.X)
		minY := math.Min(start.Y, end.Y)
		maxX := math.Max(start.X, end.X)
		maxY := math.Max(start.Y, end.Y)
		pad := 48.0
		if el.Routing == RoutingOrthogonal {
			for _, pt := range resolveConnectorOrthoPointsPtr(el, byID) {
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
			pad = math.Max(48.0, math.Hypot(end.X-start.X, end.Y-start.Y)*0.35)
		}
		return maxX+pad >= visMinX && minX-pad <= visMaxX && maxY+pad >= visMinY && minY-pad <= visMaxY
	}
	padTop := 0.0
	if el.Type == ElementFrame {
		padTop = 28.0
	}
	w := el.Width
	h := el.Height
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return el.X+w >= visMinX && el.X <= visMaxX && el.Y+h >= visMinY && el.Y-padTop <= visMaxY
}

func drawSceneContents(
	p *ui.Painter,
	r ui.Rect,
	scene Scene,
	vp Viewport,
	pal BoardPalette,
	deps contracts.WhiteboardDeps,
	notesByID map[string]noteops.NoteSummary,
	selected map[string]bool,
	drag *activeDrag,
	guides []AlignmentGuide,
	interactive bool,
) {
	needByID := interactive && len(selected) > 0
	hasFrames := false
	for i := range scene.Elements {
		t := scene.Elements[i].Type
		if t == ElementFrame {
			hasFrames = true
		} else if t == ElementArrow || t == ElementLine {
			needByID = true
		}
		if hasFrames && needByID {
			break
		}
	}
	var byID map[string]*Element
	if needByID {
		byID = indexElementsPtr(scene.Elements)
	}
	drawSceneContentsCached(p, r, scene, vp, pal, deps, notesByID, byID, nil, hasFrames, nil, selected, drag, guides, interactive)
}

func drawSceneContentsCached(
	p *ui.Painter,
	r ui.Rect,
	scene Scene,
	vp Viewport,
	pal BoardPalette,
	deps contracts.WhiteboardDeps,
	notesByID map[string]noteops.NoteSummary,
	byID map[string]*Element,
	grid *spatialGrid,
	hasFrames bool,
	penCache *canvasPenPathCache,
	selected map[string]bool,
	drag *activeDrag,
	guides []AlignmentGuide,
	interactive bool,
) {
	z := ClampZoom(vp.Zoom)
	cam := ui.Scaling(float32(z), float32(z)).Then(ui.Translation(r.X+float32(vp.X), r.Y+float32(vp.Y)))
	penCache.nextFrame()

	cull := r.W > 0 && r.H > 0
	margin := math.Max(64.0/z, 32.0)
	visMinX := -vp.X/z - margin
	visMinY := -vp.Y/z - margin
	visMaxX := (float64(r.W)-vp.X)/z + margin
	visMaxY := (float64(r.H)-vp.Y)/z + margin

	var candidates []int
	useSpatial := cull && grid != nil
	if useSpatial {
		worldRect := RectBounds{
			X:      visMinX,
			Y:      visMinY,
			Width:  visMaxX - visMinX,
			Height: visMaxY - visMinY,
		}
		candidates = grid.querySorted(worldRect, grid.scratch)
		grid.scratch = candidates
	}

	p.Transform(cam, 0, 0, func() {
		if useSpatial {
			// 1. Frames behind everything in ascending painter's order
			if hasFrames {
				for _, idx := range candidates {
					el := &scene.Elements[idx]
					if el.Type == ElementFrame && elementIntersectsVisibleWorld(el, byID, visMinX, visMinY, visMaxX, visMaxY) {
						drawElementGPU(p, el, pal, deps, notesByID, byID, penCache, selected[el.ID], interactive)
					}
				}
			}
			// 2. All non-frame elements in ascending painter's order
			for _, idx := range candidates {
				el := &scene.Elements[idx]
				if el.Type != ElementFrame && elementIntersectsVisibleWorld(el, byID, visMinX, visMinY, visMaxX, visMaxY) {
					drawElementGPU(p, el, pal, deps, notesByID, byID, penCache, selected[el.ID], interactive)
				}
			}
		} else {
			// 1. Frames behind everything
			if hasFrames {
				for i := range scene.Elements {
					el := &scene.Elements[i]
					if el.Type == ElementFrame {
						if cull && !elementIntersectsVisibleWorld(el, byID, visMinX, visMinY, visMaxX, visMaxY) {
							continue
						}
						drawElementGPU(p, el, pal, deps, notesByID, byID, penCache, selected[el.ID], interactive)
					}
				}
			}
			// 2. All non-frame elements in painter's order
			for i := range scene.Elements {
				el := &scene.Elements[i]
				if el.Type != ElementFrame {
					if cull && !elementIntersectsVisibleWorld(el, byID, visMinX, visMinY, visMaxX, visMaxY) {
						continue
					}
					drawElementGPU(p, el, pal, deps, notesByID, byID, penCache, selected[el.ID], interactive)
				}
			}
		}
		// 3. Active in-progress creation / eraser drafts
		if drag != nil {
			drawActiveDraftGPU(p, drag, pal, z)
		}
		// 4. Alignment guides
		if len(guides) > 0 {
			gw := float32(1.0 / z)
			for _, g := range guides {
				if g.Vertical {
					p.Line(float32(g.Pos), float32(g.Start), float32(g.Pos), float32(g.End), gw, pal.Primary)
				} else {
					p.Line(float32(g.Start), float32(g.Pos), float32(g.End), float32(g.Pos), gw, pal.Primary)
				}
			}
		}
		// 5. Selection outlines & 8-way resize handles
		if interactive && len(selected) > 0 {
			drawSelectionOverlayGPU(p, scene.Elements, selected, byID, pal, z)
		}
		// 6. Marquee selection box
		if drag != nil && drag.mode == dragMarquee {
			mb := normalizeRectBounds(RectBounds{
				X:      drag.startWorld.X,
				Y:      drag.startWorld.Y,
				Width:  drag.curWorld.X - drag.startWorld.X,
				Height: drag.curWorld.Y - drag.startWorld.Y,
			})
			mr := ui.Rect{X: float32(mb.X), Y: float32(mb.Y), W: float32(mb.Width), H: float32(mb.Height)}
			p.Fill(mr, pal.Selection, 2)
			p.Stroke(mr, pal.Primary, 2, float32(1.0/z))
		}
	})
}

func drawElementGPU(
	p *ui.Painter,
	el *Element,
	pal BoardPalette,
	deps contracts.WhiteboardDeps,
	notesByID map[string]noteops.NoteSummary,
	byID map[string]*Element,
	penCache *canvasPenPathCache,
	selected bool,
	interactive bool,
) {
	op := clampFloat(el.Opacity, 0.05, 1)
	strokeCol := ApplyOpacity(ResolveStrokeColor(pal, el.StrokeColor), op)
	baseFill := ResolveFillColor(pal, el.FillColor)
	fillCol := ApplyOpacity(baseFill, op)
	shapeTextCol := ApplyOpacity(pal.ResolveShapeTextColor(el.FillColor, baseFill), op)
	standaloneTextCol := ApplyOpacity(pal.ResolveTextColor(el.StrokeColor), op)
	sw := float32(math.Max(0.5, el.StrokeWidth))
	rect := ui.Rect{X: float32(el.X), Y: float32(el.Y), W: float32(el.Width), H: float32(el.Height)}

	switch el.Type {
	case ElementFrame:
		frameBg := design.Alpha(pal.CardBg, 0.48)
		if fillCol.A > 0 {
			frameBg = fillCol
		}
		p.Fill(rect, ApplyOpacity(frameBg, op), 12)
		borderCol := pal.BorderStrong
		if selected {
			borderCol = pal.Primary
		}
		p.StrokeDashed(rect, ApplyOpacity(borderCol, op), 12, 1.25)
		title := strings.TrimSpace(el.Title)
		if title == "" {
			title = "Frame"
		}
		p.Text(rect.X+6, rect.Y-20, title, 12, ApplyOpacity(pal.TextMuted, op))

	case ElementRect:
		cr := float32(12)
		if el.CornerRadius != nil {
			cr = float32(math.Max(0, *el.CornerRadius))
		}
		if fillCol.A > 0 {
			p.Fill(rect, fillCol, cr)
		}
		if el.StrokeStyle == StrokeDashed {
			p.StrokeDashed(rect, strokeCol, cr, sw)
		} else {
			p.Stroke(rect, strokeCol, cr, sw)
		}
		if strings.TrimSpace(el.Text) != "" {
			drawCenteredTextGPU(p, el.Text, rect, elementFontSize(*el, 14), shapeTextCol)
		}

	case ElementEllipse:
		path := buildEllipsePath(el.X, el.Y, el.Width, el.Height)
		if fillCol.A > 0 {
			p.FillPath(path, fillCol)
		}
		if el.StrokeStyle == StrokeDashed {
			path.Dash(0, 8, 6)
		}
		p.StrokePath(path, sw, strokeCol)
		if strings.TrimSpace(el.Text) != "" {
			inner := ui.Rect{
				X: rect.X + rect.W*0.14,
				Y: rect.Y + rect.H*0.14,
				W: rect.W * 0.72,
				H: rect.H * 0.72,
			}
			drawCenteredTextGPU(p, el.Text, inner, elementFontSize(*el, 14), shapeTextCol)
		}

	case ElementDiamond:
		path := buildDiamondPath(el.X, el.Y, el.Width, el.Height)
		if fillCol.A > 0 {
			p.FillPath(path, fillCol)
		}
		if el.StrokeStyle == StrokeDashed {
			path.Dash(0, 8, 6)
		}
		p.StrokePath(path, sw, strokeCol)
		if strings.TrimSpace(el.Text) != "" {
			inner := ui.Rect{
				X: rect.X + rect.W*0.2,
				Y: rect.Y + rect.H*0.2,
				W: rect.W * 0.6,
				H: rect.H * 0.6,
			}
			drawCenteredTextGPU(p, el.Text, inner, elementFontSize(*el, 14), shapeTextCol)
		}

	case ElementSticky:
		tc := pal.StickyTone(string(el.Tone))
		sh := ui.RGBA(15, 23, 42, 0.09)
		if pal.Dark {
			sh = ui.RGBA(0, 0, 0, 0.36)
		}
		p.Shadow(rect, 10, 0, 4, 12, 0, ApplyOpacity(sh, op))
		p.Fill(rect, ApplyOpacity(tc.Bg, op), 10)
		p.Stroke(rect, ApplyOpacity(tc.Border, op), 10, 1)
		if strings.TrimSpace(el.Text) != "" {
			drawTopLeftTextGPU(p, el.Text, ui.Rect{
				X: rect.X + 14,
				Y: rect.Y + 14,
				W: max(20, rect.W-28),
				H: max(20, rect.H-28),
			}, elementFontSize(*el, 14), ApplyOpacity(tc.Text, op))
		}

	case ElementText:
		if strings.TrimSpace(el.Text) != "" {
			drawTopLeftTextGPU(p, el.Text, rect, elementFontSize(*el, 16), standaloneTextCol)
		} else if selected {
			p.StrokeDashed(rect, pal.Primary.Alpha(0.5), 4, 1)
		}

	case ElementPen:
		if path := cachedElementPenPathForCanvas(penCache, el); path != nil {
			p.Transform(ui.Translation(float32(el.X), float32(el.Y)), 0, 0, func() {
				p.FillPath(path, strokeCol)
			})
		} else if len(el.Points) > 1 {
			pts := make([][2]float32, len(el.Points))
			for i, pt := range el.Points {
				pts[i] = [2]float32{float32(el.X + pt.X), float32(el.Y + pt.Y)}
			}
			p.StrokePolyline(pts, sw, strokeCol)
		}

	case ElementArrow, ElementLine:
		start, end := resolveConnectorEndpointsPtr(el, byID)
		var orthoPts []Point
		if el.Routing == RoutingOrthogonal {
			orthoPts = resolveConnectorOrthoPointsPtr(el, byID)
		}
		drawConnectorGPUWithOrtho(p, start, end, el.Routing, orthoPts, el.StrokeStyle, el.StartArrowhead, el.EndArrowhead, sw, strokeCol, el.Label, pal, op)

	case ElementImage:
		var bmp *ui.Bitmap
		if deps.GetBlobBitmap != nil && el.SHA256 != "" {
			maxSide := quantizeImageMaxSide(math.Max(el.Width, el.Height) * 2)
			bmp = deps.GetBlobBitmap(el.SHA256, maxSide)
		}
		if bmp != nil {
			p.Clip(rect, 10, func() {
				p.Image(bmp, rect, ui.Contain)
			})
			p.Stroke(rect, ApplyOpacity(pal.Border, op), 10, 1)
		} else {
			p.Fill(rect, ApplyOpacity(pal.CardSubtle, op), 10)
			p.Stroke(rect, ApplyOpacity(pal.BorderStrong, op), 10, 1)
			icSize := float32(24)
			p.Icon(assets.MustIcon("image"), ui.Rect{
				X: rect.X + rect.W/2 - icSize/2,
				Y: rect.Y + rect.H/2 - icSize/2 - 8,
				W: icSize,
				H: icSize,
			}, ApplyOpacity(pal.TextSubtle, op))
			caption := strings.TrimSpace(el.Alt)
			if caption == "" {
				caption = "Loading image…"
			}
			p.Text(rect.X+12, rect.Y+rect.H/2+12, truncateByWidth(caption, el.Width-24, 11.5), 11.5, ApplyOpacity(pal.TextSubtle, op))
		}

	case ElementNoteCard:
		drawCompactNoteCardGPU(p, *el, pal, notesByID, selected && interactive)
	}
}

func buildEllipsePath(x, y, w, h float64) *ui.Path {
	rx := float32(math.Max(1, w/2))
	ry := float32(math.Max(1, h/2))
	cx := float32(x) + rx
	cy := float32(y) + ry
	kx := rx * kappaEllipse
	ky := ry * kappaEllipse
	var path ui.Path
	path.MoveTo(cx+rx, cy)
	path.CubeTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	path.CubeTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	path.CubeTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	path.CubeTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	path.Close()
	return &path
}

func buildDiamondPath(x, y, w, h float64) *ui.Path {
	cx := float32(x + w/2)
	cy := float32(y + h/2)
	var path ui.Path
	path.MoveTo(cx, float32(y))
	path.LineTo(float32(x+w), cy)
	path.LineTo(cx, float32(y+h))
	path.LineTo(float32(x), cy)
	path.Close()
	return &path
}

func buildRoundedOrthoPath(pts []Point, cornerRadius float64) *ui.Path {
	var path ui.Path
	if len(pts) == 0 {
		return &path
	}
	path.MoveTo(float32(pts[0].X), float32(pts[0].Y))
	if len(pts) == 1 {
		return &path
	}
	if cornerRadius <= 0 || len(pts) == 2 {
		for i := 1; i < len(pts); i++ {
			path.LineTo(float32(pts[i].X), float32(pts[i].Y))
		}
		return &path
	}
	for i := 1; i < len(pts)-1; i++ {
		prev := pts[i-1]
		cur := pts[i]
		next := pts[i+1]
		d1 := Distance(prev, cur)
		d2 := Distance(cur, next)
		r := math.Min(cornerRadius, math.Min(d1, d2)*0.45)
		if r < 1.0 || d1 < 1e-3 || d2 < 1e-3 {
			path.LineTo(float32(cur.X), float32(cur.Y))
			continue
		}
		inX := cur.X - (cur.X-prev.X)/d1*r
		inY := cur.Y - (cur.Y-prev.Y)/d1*r
		outX := cur.X + (next.X-cur.X)/d2*r
		outY := cur.Y + (next.Y-cur.Y)/d2*r
		path.LineTo(float32(inX), float32(inY))
		path.QuadTo(float32(cur.X), float32(cur.Y), float32(outX), float32(outY))
	}
	last := pts[len(pts)-1]
	path.LineTo(float32(last.X), float32(last.Y))
	return &path
}

func drawConnectorGPU(
	p *ui.Painter,
	start, end Point,
	routing ConnectorRouting,
	style StrokeStyle,
	startHead, endHead ArrowheadType,
	sw float32,
	color ui.Color,
	label string,
	pal BoardPalette,
	op float64,
) {
	var orthoPts []Point
	if routing == RoutingOrthogonal {
		orthoPts = ComputeOrthogonalConnectorPoints(start, end, "", "", nil, nil)
	}
	drawConnectorGPUWithOrtho(p, start, end, routing, orthoPts, style, startHead, endHead, sw, color, label, pal, op)
}

func drawConnectorGPUWithOrtho(
	p *ui.Painter,
	start, end Point,
	routing ConnectorRouting,
	orthoPts []Point,
	style StrokeStyle,
	startHead, endHead ArrowheadType,
	sw float32,
	color ui.Color,
	label string,
	pal BoardPalette,
	op float64,
) {
	if routing == RoutingOrthogonal {
		if len(orthoPts) < 2 {
			orthoPts = ComputeOrthogonalConnectorPoints(start, end, "", "", nil, nil)
		}
		path := buildRoundedOrthoPath(orthoPts, 6.0)
		if style == StrokeDashed {
			path.Dash(0, 8, 6)
		}
		p.StrokePath(path, sw, color)
	} else if routing != RoutingCurved && style != StrokeDashed && color.A == 255 {
		pts := [2][2]float32{
			{float32(start.X), float32(start.Y)},
			{float32(end.X), float32(end.Y)},
		}
		p.StrokePolyline(pts[:], sw, color)
	} else {
		var path ui.Path
		path.MoveTo(float32(start.X), float32(start.Y))
		if routing == RoutingCurved {
			ctrl := ConnectorControlPoint(start, end, routing)
			path.QuadTo(float32(ctrl.X), float32(ctrl.Y), float32(end.X), float32(end.Y))
		} else {
			path.LineTo(float32(end.X), float32(end.Y))
		}
		if style == StrokeDashed {
			path.Dash(0, 8, 6)
		}
		p.StrokePath(&path, sw, color)
	}

	if startHead == ArrowheadArrow {
		var tan Point
		if routing == RoutingOrthogonal && len(orthoPts) >= 2 {
			tan = OrthoConnectorTangent(orthoPts, true)
		} else {
			tan = ConnectorTangent(start, end, routing, true)
		}
		drawArrowheadGPU(p, start, tan, float64(sw), color)
	}
	if endHead == ArrowheadArrow {
		var tan Point
		if routing == RoutingOrthogonal && len(orthoPts) >= 2 {
			tan = OrthoConnectorTangent(orthoPts, false)
		} else {
			tan = ConnectorTangent(start, end, routing, false)
		}
		drawArrowheadGPU(p, end, tan, float64(sw), color)
	}

	if strings.TrimSpace(label) != "" {
		txt := strings.TrimSpace(label)
		const labelFontSize = float32(11.5)
		textW, textH := cachedMeasureText(p, txt, labelFontSize)
		if textW <= 0 {
			textW = float32(MeasureApproxTextWidth(txt, float64(labelFontSize)))
		}
		if textH <= 0 {
			textH = labelFontSize * 1.25
		}
		tw := max(36, textW+16)
		th := max(22, textH+8)
		var center Point
		if routing == RoutingOrthogonal && len(orthoPts) >= 2 {
			center = OrthoConnectorLabelPosition(
				orthoPts,
				float64(tw), float64(th),
				startHead == ArrowheadArrow,
				endHead == ArrowheadArrow,
			)
		} else {
			center = ConnectorLabelPosition(
				start, end, routing,
				float64(tw), float64(th),
				startHead == ArrowheadArrow,
				endHead == ArrowheadArrow,
			)
		}
		pill := ui.Rect{X: float32(center.X) - tw/2, Y: float32(center.Y) - th/2, W: tw, H: th}
		p.Fill(pill, ApplyOpacity(pal.CardBg, op), 6)
		p.Stroke(pill, ApplyOpacity(pal.BorderStrong, op), 6, 0.75)
		p.Text(pill.X+(pill.W-textW)/2, pill.Y+(pill.H-textH)/2, txt, labelFontSize, ApplyOpacity(pal.Text, op))
	}
}

func drawArrowheadGPU(p *ui.Painter, tip, unitTangent Point, sw float64, color ui.Color) {
	headLen := math.Max(10, sw*4.2)
	angle := math.Atan2(unitTangent.Y, unitTangent.X)
	spread := 0.45
	x1 := tip.X - headLen*math.Cos(angle-spread)
	y1 := tip.Y - headLen*math.Sin(angle-spread)
	x2 := tip.X - headLen*math.Cos(angle+spread)
	y2 := tip.Y - headLen*math.Sin(angle+spread)
	if color.A == 255 {
		pts := [3][2]float32{
			{float32(x1), float32(y1)},
			{float32(tip.X), float32(tip.Y)},
			{float32(x2), float32(y2)},
		}
		p.StrokePolyline(pts[:], float32(sw), color)
		return
	}
	var head ui.Path
	head.MoveTo(float32(x1), float32(y1))
	head.LineTo(float32(tip.X), float32(tip.Y))
	head.LineTo(float32(x2), float32(y2))
	p.StrokePath(&head, float32(sw), color)
}

func syncPenDraftPaths(d *activeDrag) {
	syncPenDraftPathsMode(d, true)
}

func syncPenDraftPathsMode(d *activeDrag, buildTailPath bool) {
	n := len(d.penPoints)
	if n == 0 {
		clear(d.penDraftChunks)
		d.penDraftChunks = d.penDraftChunks[:0]
		d.penDraftTail = nil
		d.penDraftTailBuilt = false
		d.penDraftTailStart = 0
		d.penDraftCount = 0
		return
	}
	if n == d.penDraftCount && (d.penDraftTailBuilt || !buildTailPath) {
		return
	}
	if n < d.penDraftCount {
		clear(d.penDraftChunks)
		d.penDraftChunks = d.penDraftChunks[:0]
		d.penDraftTail = nil
		d.penDraftTailBuilt = false
		d.penDraftTailStart = 0
		d.penDraftCount = 0
	}
	if d.penDraftCount == 0 {
		d.penPressureMin = 1
		d.penPressureMax = 0
		d.penPressureRealCount = 0
		d.penHasRealPressure = false
	}

	prevReal := d.penHasRealPressure
	for i := d.penDraftCount; i < n; i++ {
		pt := d.penPoints[i]
		if !pt.HasPressure {
			continue
		}
		d.penPressureRealCount++
		if pt.Pressure < d.penPressureMin {
			d.penPressureMin = pt.Pressure
		}
		if pt.Pressure > d.penPressureMax {
			d.penPressureMax = pt.Pressure
		}
		if math.Abs(pt.Pressure-0.5) > 0.03 {
			d.penHasRealPressure = true
		}
	}
	if !d.penHasRealPressure && d.penPressureRealCount > 1 && (d.penPressureMax-d.penPressureMin) > 0.03 {
		d.penHasRealPressure = true
	}
	// If stylus pressure is first detected mid-stroke, rebuild prior finalized chunks once.
	if d.penHasRealPressure != prevReal && len(d.penDraftChunks) > 0 {
		clear(d.penDraftChunks)
		d.penDraftChunks = d.penDraftChunks[:0]
		d.penDraftTailStart = 0
	}

	sw := d.penStrokeWidth
	if sw <= 0 {
		sw = 2
	}
	baseOpts := DefaultFreehandOptions(sw, !d.penHasRealPressure)

	for n-d.penDraftTailStart >= penDraftChunkSize {
		start := d.penDraftTailStart
		end := start + penDraftChunkSize
		opts := baseOpts
		if start > 0 {
			opts.TaperStart = 0
			opts.CapStart = true
		}
		opts.TaperEnd = 0
		opts.CapEnd = true
		outline := GetStrokeOutline(d.penPoints[start:end], opts)
		if len(outline) >= 3 {
			d.penDraftChunks = append(d.penDraftChunks, BuildPenPath(outline, 0, 0))
		}
		d.penDraftTailStart = end - penDraftChunkOverlap
	}

	if buildTailPath {
		tailOpts := baseOpts
		if d.penDraftTailStart > 0 {
			tailOpts.TaperStart = 0
			tailOpts.CapStart = true
		}
		tailOutline := GetStrokeOutline(d.penPoints[d.penDraftTailStart:n], tailOpts)
		if len(tailOutline) >= 3 {
			d.penDraftTail = BuildPenPath(tailOutline, 0, 0)
		} else {
			d.penDraftTail = nil
		}
		d.penDraftTailBuilt = true
	} else {
		d.penDraftTail = nil
		d.penDraftTailBuilt = false
	}
	d.penDraftCount = n
}

func drawActiveDraftGPU(p *ui.Painter, d *activeDrag, pal BoardPalette, zoom float64) {
	switch d.mode {
	case dragCreatePen:
		if len(d.penPoints) == 0 {
			return
		}
		solidInk := pal.Text.A == 255
		syncPenDraftPathsMode(d, !solidInk)
		for _, ch := range d.penDraftChunks {
			p.FillPath(ch, pal.Text)
		}
		tail := d.penPoints[d.penDraftTailStart:]
		if solidInk && len(tail) >= 2 {
			sw := float32(d.penStrokeWidth)
			if sw <= 0 {
				sw = 2
			}
			if cap(d.penDraftTailPts) < len(tail) {
				d.penDraftTailPts = make([][2]float32, len(tail))
			} else {
				d.penDraftTailPts = d.penDraftTailPts[:len(tail)]
			}
			for i, pt := range tail {
				d.penDraftTailPts[i] = [2]float32{float32(pt.X), float32(pt.Y)}
			}
			p.StrokePolyline(d.penDraftTailPts, sw, pal.Text)
		} else {
			if !d.penDraftTailBuilt {
				syncPenDraftPathsMode(d, true)
			}
			if d.penDraftTail != nil {
				p.FillPath(d.penDraftTail, pal.Text)
			}
		}
	case dragCreateShape:
		b := normalizeRectBounds(RectBounds{
			X:      d.startWorld.X,
			Y:      d.startWorld.Y,
			Width:  d.curWorld.X - d.startWorld.X,
			Height: d.curWorld.Y - d.startWorld.Y,
		})
		r := ui.Rect{X: float32(b.X), Y: float32(b.Y), W: float32(max(1, b.Width)), H: float32(max(1, b.Height))}
		p.Fill(r, pal.Selection, 8)
		p.StrokeDashed(r, pal.Primary, 8, float32(1.5/zoom))
	case dragCreateConnector:
		routing := d.connectorRouting
		if routing == "" {
			routing = RoutingStraight
		}
		endHead := ArrowheadArrow
		if d.createTool == ToolLine {
			endHead = ArrowheadNone
		}
		var orthoPts []Point
		if routing == RoutingOrthogonal {
			var sa, ea AnchorPosition
			if d.startAnchor != nil {
				sa = d.startAnchor.Anchor
			}
			if d.endAnchor != nil {
				ea = d.endAnchor.Anchor
			}
			orthoPts = ComputeOrthogonalConnectorPoints(d.startWorld, d.curWorld, sa, ea, nil, nil)
		}
		drawConnectorGPUWithOrtho(p, d.startWorld, d.curWorld, routing, orthoPts, StrokeDashed, ArrowheadNone, endHead,
			float32(2.0), pal.Primary, "", pal, 0.9)
	case dragErase:
		rad := float32(12.0 / zoom)
		er := ui.Rect{X: float32(d.curWorld.X) - rad, Y: float32(d.curWorld.Y) - rad, W: rad * 2, H: rad * 2}
		p.Fill(er, pal.DangerSoft, rad)
		p.Stroke(er, pal.Danger, rad, float32(1.25/zoom))
	}
}

// renderTopSelectionHandles paints selection borders, 8 resize handles, and 4 quick-connect ports
// above expanded NoteCards (ZIndex 15) and mounts transparent 14x14 input hit boxes (ZIndex 16)
// forwarding pointer gestures to handleCanvasInput so nc-hdr/nc-body never clip or intercept handles.
func (cv *Canvas) renderTopSelectionHandles(c *ui.Context, pal BoardPalette, readOnly bool) {
	if readOnly || len(cv.selected) == 0 {
		return
	}

	var selectedExpanded []Element
	for i := range cv.scene.Elements {
		el := cv.scene.Elements[i]
		if el.Type == ElementNoteCard && el.DisplayMode == NoteCardExpanded && cv.selected[el.ID] {
			selectedExpanded = append(selectedExpanded, el)
		}
	}
	if len(selectedExpanded) == 0 {
		return
	}

	vp := cv.displayVP
	if vp.Zoom <= 0 {
		vp = cv.scene.Viewport
	}
	selBounds, hasSelBounds := SelectionBounds(cv.scene.Elements, cv.selected)
	if !hasSelBounds {
		return
	}

	singleSelected := len(cv.selected) == 1 && len(selectedExpanded) == 1
	var singleEl Element
	if singleSelected {
		singleEl = selectedExpanded[0]
	}

	ui.Box(c).Key("wb-top-sel-visual").
		Absolute().Left(0).Top(0).Right(0).Bottom(0).
		PassThrough().
		ZIndex(15).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.Clip(r, 0, func() {
				tl := WorldToScreen(Point{X: selBounds.X, Y: selBounds.Y}, vp)
				br := WorldToScreen(Point{X: selBounds.X + selBounds.Width, Y: selBounds.Y + selBounds.Height}, vp)
				const pad = float32(3.0)
				box := ui.Rect{
					X: r.X + float32(tl.X) - pad,
					Y: r.Y + float32(tl.Y) - pad,
					W: float32(br.X-tl.X) + pad*2,
					H: float32(br.Y-tl.Y) + pad*2,
				}
				p.Stroke(box, pal.Primary, 4, 1.25)

				if !singleSelected {
					return
				}
				if singleEl.Locked {
					const bs = float32(18.0)
					badge := ui.Rect{X: box.X + box.W - bs, Y: box.Y - bs - 2, W: bs, H: bs}
					p.Fill(badge, pal.CardBg, 4)
					p.Stroke(badge, pal.BorderStrong, 4, 1)
					const icPad = float32(3.5)
					p.Icon(assets.MustIcon("lock"), ui.Rect{X: badge.X + icPad, Y: badge.Y + icPad, W: bs - 2*icPad, H: bs - 2*icPad}, pal.TextMuted)
					return
				}

				const hs = float32(8.0)
				eb := RectBounds{X: singleEl.X, Y: singleEl.Y, Width: singleEl.Width, Height: singleEl.Height}
				for _, h := range AllResizeHandles {
					scr := WorldToScreen(ResizeHandlePos(eb, h), vp)
					hr := ui.Rect{
						X: r.X + float32(scr.X) - hs/2,
						Y: r.Y + float32(scr.Y) - hs/2,
						W: hs,
						H: hs,
					}
					p.Fill(hr, pal.CardBg, 2)
					p.Stroke(hr, pal.Primary, 2, 1.25)
				}

				if ports := QuickConnectPorts(singleEl, vp.Zoom); len(ports) > 0 {
					const pr = float32(4.2)
					for _, pt := range ports {
						scr := WorldToScreen(pt.PortPt, vp)
						prRect := ui.Rect{
							X: r.X + float32(scr.X) - pr,
							Y: r.Y + float32(scr.Y) - pr,
							W: pr * 2,
							H: pr * 2,
						}
						p.Fill(prRect, pal.CardBg, pr)
						p.Stroke(prRect, pal.Primary, pr, 1.25)
					}
				}
			})
		})

	if !singleSelected || singleEl.Locked || cv.tool != ToolSelect || cv.spaceHeld {
		return
	}

	const hitSize = float32(14.0)
	eb := RectBounds{X: singleEl.X, Y: singleEl.Y, Width: singleEl.Width, Height: singleEl.Height}
	for _, h := range AllResizeHandles {
		handle := h
		scr := WorldToScreen(ResizeHandlePos(eb, handle), vp)
		boxLeft := float32(scr.X) - hitSize/2
		boxTop := float32(scr.Y) - hitSize/2
		ui.Box(c).Key("wb-top-resize-"+singleEl.ID+"-"+string(handle)).
			Absolute().
			Left(boxLeft).
			Top(boxTop).
			Size(hitSize, hitSize).
			Cursor(CursorForResizeHandle(handle)).
			ZIndex(16).
			HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerDown, ui.InputPointerMove, ui.InputPointerUp:
					fwd := ev
					fwd.X += boxLeft
					fwd.Y += boxTop
					return cv.handleCanvasInput(fwd)
				}
				return false
			})
	}
	for _, pt := range QuickConnectPorts(singleEl, vp.Zoom) {
		port := pt
		scr := WorldToScreen(port.PortPt, vp)
		boxLeft := float32(scr.X) - hitSize/2
		boxTop := float32(scr.Y) - hitSize/2
		ui.Box(c).Key("wb-top-port-"+singleEl.ID+"-"+string(port.Anchor)).
			Absolute().
			Left(boxLeft).
			Top(boxTop).
			Size(hitSize, hitSize).
			Cursor(ui.CursorCrosshair).
			ZIndex(16).
			HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerDown, ui.InputPointerMove, ui.InputPointerUp:
					fwd := ev
					fwd.X += boxLeft
					fwd.Y += boxTop
					return cv.handleCanvasInput(fwd)
				}
				return false
			})
	}
}

func drawSelectionOverlayGPU(p *ui.Painter, elements []Element, selected map[string]bool, byID map[string]*Element, pal BoardPalette, zoom float64) {
	inv := float32(1.0 / zoom)
	selBounds, ok := SelectionBoundsWithIndex(elements, selected, byID)
	if !ok {
		return
	}

	if len(selected) == 1 {
		for id := range selected {
			if el := byID[id]; el != nil && (el.Type == ElementArrow || el.Type == ElementLine) {
				start, end := resolveConnectorEndpointsPtr(el, byID)
				if el.Locked {
					var mid Point
					if el.Routing == RoutingOrthogonal {
						mid = PolylineMidpoint(resolveConnectorOrthoPointsPtr(el, byID))
					} else {
						mid = ConnectorMidpoint(start, end, el.Routing)
					}
					bs := float32(18.0) * inv
					badge := ui.Rect{X: float32(mid.X) - bs/2, Y: float32(mid.Y) - bs - 4*inv, W: bs, H: bs}
					p.Fill(badge, pal.CardBg, 4*inv)
					p.Stroke(badge, pal.BorderStrong, 4*inv, 1*inv)
					icPad := float32(3.5) * inv
					p.Icon(assets.MustIcon("lock"), ui.Rect{X: badge.X + icPad, Y: badge.Y + icPad, W: bs - 2*icPad, H: bs - 2*icPad}, pal.TextMuted)
					return
				}
				r := float32(5.5) * inv
				for _, pt := range [2]Point{start, end} {
					box := ui.Rect{X: float32(pt.X) - r, Y: float32(pt.Y) - r, W: r * 2, H: r * 2}
					p.Fill(box, pal.CardBg, r)
					p.Stroke(box, pal.Primary, r, 1.5*inv)
				}
				return
			}
		}
	}

	pad := float32(3.0) * inv
	box := ui.Rect{
		X: float32(selBounds.X) - pad,
		Y: float32(selBounds.Y) - pad,
		W: float32(selBounds.Width) + pad*2,
		H: float32(selBounds.Height) + pad*2,
	}
	p.Stroke(box, pal.Primary, 4*inv, 1.25*inv)

	// Draw 8 resize handles for single unlocked resizable element, or subtle lock badge on locked selections.
	if len(selected) == 1 {
		for id := range selected {
			if el := byID[id]; el != nil {
				if el.Locked {
					bs := float32(18.0) * inv
					badge := ui.Rect{X: box.X + box.W - bs, Y: box.Y - bs - 2*inv, W: bs, H: bs}
					p.Fill(badge, pal.CardBg, 4*inv)
					p.Stroke(badge, pal.BorderStrong, 4*inv, 1*inv)
					icPad := float32(3.5) * inv
					p.Icon(assets.MustIcon("lock"), ui.Rect{X: badge.X + icPad, Y: badge.Y + icPad, W: bs - 2*icPad, H: bs - 2*icPad}, pal.TextMuted)
					return
				}
				if el.Type != ElementPen {
					hs := float32(8.0) * inv
					eb := RectBounds{X: el.X, Y: el.Y, Width: el.Width, Height: el.Height}
					for _, h := range AllResizeHandles {
						pos := ResizeHandlePos(eb, h)
						hr := ui.Rect{X: float32(pos.X) - hs/2, Y: float32(pos.Y) - hs/2, W: hs, H: hs}
						p.Fill(hr, pal.CardBg, 2*inv)
						p.Stroke(hr, pal.Primary, 2*inv, 1.25*inv)
					}
					if ports := QuickConnectPorts(*el, zoom); len(ports) > 0 {
						pr := float32(4.2) * inv
						for _, pt := range ports {
							prRect := ui.Rect{X: float32(pt.PortPt.X) - pr, Y: float32(pt.PortPt.Y) - pr, W: pr * 2, H: pr * 2}
							p.Fill(prRect, pal.CardBg, pr)
							p.Stroke(prRect, pal.Primary, pr, 1.25*inv)
						}
					}
				}
			}
		}
		return
	}

	// Multi-selection: render subtle lock badge on each selected locked element.
	bs := float32(16.0) * inv
	icPad := float32(3.0) * inv
	for id := range selected {
		el := byID[id]
		if el == nil || !el.Locked {
			continue
		}
		eb := elementBoundsPtr(el, byID)
		badge := ui.Rect{
			X: float32(eb.X+eb.Width) - bs,
			Y: float32(eb.Y) - bs - 2*inv,
			W: bs,
			H: bs,
		}
		p.Fill(badge, pal.CardBg, 4*inv)
		p.Stroke(badge, pal.BorderStrong, 4*inv, 1*inv)
		p.Icon(assets.MustIcon("lock"), ui.Rect{X: badge.X + icPad, Y: badge.Y + icPad, W: bs - 2*icPad, H: bs - 2*icPad}, pal.TextMuted)
	}
}

func drawAnchorHighlight(p *ui.Painter, r ui.Rect, vp Viewport, hit AnchorHit, pal BoardPalette) {
	scr := WorldToScreen(hit.Point, vp)
	const rad = float32(7)
	box := ui.Rect{X: r.X + float32(scr.X) - rad, Y: r.Y + float32(scr.Y) - rad, W: rad * 2, H: rad * 2}
	p.Fill(box, pal.Selection, rad)
	p.Stroke(box, pal.Primary, rad, 2)
}

type wrapTextCacheKey struct {
	text        string
	widthBucket int
	fontSize10  int
}

type wrapTextCacheEntry struct {
	lines    []string // read-only; callers must not mutate
	lastUsed atomic.Uint64
}

type centeredTextCacheKey struct {
	font        string
	text        string
	widthBucket int
	fontSize10  int
}

type centeredTextCacheEntry struct {
	lines    []string  // read-only; callers must not mutate
	widths   []float32 // read-only; parallel to lines
	lastUsed atomic.Uint64
}

type textMeasureCacheKey struct {
	font       string
	text       string
	fontSize10 int
}

type textMeasureCacheEntry struct {
	w        float32
	h        float32
	lastUsed atomic.Uint64
}

var (
	wrapTextCacheMu   sync.RWMutex
	wrapTextCache     = make(map[wrapTextCacheKey]*wrapTextCacheEntry, 128)
	wrapTextCacheTick atomic.Uint64

	centeredTextCacheMu   sync.RWMutex
	centeredTextCache     = make(map[centeredTextCacheKey]*centeredTextCacheEntry, 128)
	centeredTextCacheTick atomic.Uint64

	textMeasureCacheMu   sync.RWMutex
	textMeasureCache     = make(map[textMeasureCacheKey]*textMeasureCacheEntry, 128)
	textMeasureCacheTick atomic.Uint64
)

// cachedWrapTextLines returns a cached read-only slice of wrapped lines quantized to 0.5pt width buckets.
// Callers MUST NOT mutate elements of the returned slice.
func cachedWrapTextLines(text string, maxW, fontSize float64) []string {
	widthBucket := int(math.Floor(maxW * 2))
	if len(text) > maxCachedTextBytes || widthBucket <= 0 {
		return wrapTextLines(text, maxW, fontSize)
	}
	key := wrapTextCacheKey{
		text:        text,
		widthBucket: widthBucket,
		fontSize10:  int(math.Round(fontSize * 10)),
	}
	wrapTextCacheMu.RLock()
	if ent, ok := wrapTextCache[key]; ok {
		ent.lastUsed.Store(wrapTextCacheTick.Add(1))
		wrapTextCacheMu.RUnlock()
		return ent.lines
	}
	wrapTextCacheMu.RUnlock()

	lines := wrapTextLines(text, float64(widthBucket)/2.0, fontSize)
	tick := wrapTextCacheTick.Add(1)
	ent := &wrapTextCacheEntry{lines: lines}
	ent.lastUsed.Store(tick)
	wrapTextCacheMu.Lock()
	if existing, ok := wrapTextCache[key]; ok {
		existing.lastUsed.Store(tick)
		wrapTextCacheMu.Unlock()
		return existing.lines
	}
	evictOldestHalf(wrapTextCache, maxTextCacheEntries, func(e *wrapTextCacheEntry) uint64 {
		return e.lastUsed.Load()
	})
	wrapTextCache[key] = ent
	wrapTextCacheMu.Unlock()
	return lines
}

func cachedMeasureText(p *ui.Painter, text string, fontSize float32) (float32, float32) {
	if p == nil || text == "" {
		return 0, 0
	}
	if len(text) > maxCachedTextBytes {
		return p.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	}
	key := textMeasureCacheKey{
		font:       p.Theme().Font,
		text:       text,
		fontSize10: int(math.Round(float64(fontSize) * 10)),
	}
	textMeasureCacheMu.RLock()
	if ent, ok := textMeasureCache[key]; ok {
		ent.lastUsed.Store(textMeasureCacheTick.Add(1))
		textMeasureCacheMu.RUnlock()
		return ent.w, ent.h
	}
	textMeasureCacheMu.RUnlock()

	w, h := p.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	tick := textMeasureCacheTick.Add(1)
	ent := &textMeasureCacheEntry{w: w, h: h}
	ent.lastUsed.Store(tick)
	textMeasureCacheMu.Lock()
	if existing, ok := textMeasureCache[key]; ok {
		existing.lastUsed.Store(tick)
		textMeasureCacheMu.Unlock()
		return existing.w, existing.h
	}
	evictOldestHalf(textMeasureCache, maxTextCacheEntries, func(e *textMeasureCacheEntry) uint64 {
		return e.lastUsed.Load()
	})
	textMeasureCache[key] = ent
	textMeasureCacheMu.Unlock()
	return w, h
}

func cachedCenteredTextLayout(p *ui.Painter, text string, maxW, fontSize float64) ([]string, []float32) {
	widthBucket := int(math.Floor(maxW * 2))
	if p == nil || len(text) > maxCachedTextBytes || widthBucket <= 0 {
		lines := wrapTextLines(text, maxW, fontSize)
		widths := make([]float32, len(lines))
		for i, ln := range lines {
			var estW float32
			if p != nil {
				estW, _ = p.MeasureText(0, ui.Span{Text: ln, Size: float32(fontSize)})
			}
			if estW <= 0 {
				estW = float32(MeasureApproxTextWidth(ln, fontSize))
			}
			widths[i] = estW
		}
		return lines, widths
	}
	key := centeredTextCacheKey{
		font:        p.Theme().Font,
		text:        text,
		widthBucket: widthBucket,
		fontSize10:  int(math.Round(fontSize * 10)),
	}
	centeredTextCacheMu.RLock()
	if ent, ok := centeredTextCache[key]; ok {
		ent.lastUsed.Store(centeredTextCacheTick.Add(1))
		centeredTextCacheMu.RUnlock()
		return ent.lines, ent.widths
	}
	centeredTextCacheMu.RUnlock()

	lines := cachedWrapTextLines(text, maxW, fontSize)
	widths := make([]float32, len(lines))
	for i, ln := range lines {
		estW, _ := p.MeasureText(0, ui.Span{Text: ln, Size: float32(fontSize)})
		if estW <= 0 {
			estW = float32(MeasureApproxTextWidth(ln, fontSize))
		}
		widths[i] = estW
	}
	tick := centeredTextCacheTick.Add(1)
	ent := &centeredTextCacheEntry{lines: lines, widths: widths}
	ent.lastUsed.Store(tick)
	centeredTextCacheMu.Lock()
	if existing, ok := centeredTextCache[key]; ok {
		existing.lastUsed.Store(tick)
		centeredTextCacheMu.Unlock()
		return existing.lines, existing.widths
	}
	evictOldestHalf(centeredTextCache, maxTextCacheEntries, func(e *centeredTextCacheEntry) uint64 {
		return e.lastUsed.Load()
	})
	centeredTextCache[key] = ent
	centeredTextCacheMu.Unlock()
	return lines, widths
}

func drawCenteredTextGPU(p *ui.Painter, text string, rect ui.Rect, fontSize float64, color ui.Color) {
	lines, widths := cachedCenteredTextLayout(p, text, math.Max(20, float64(rect.W)-16), fontSize)
	if len(lines) == 0 {
		return
	}
	lineH := float32(fontSize * 1.4)
	totalH := float32(len(lines)) * lineH
	startY := rect.Y + (rect.H-totalH)/2
	for i, ln := range lines {
		x := rect.X + max(6, (rect.W-widths[i])/2)
		y := startY + float32(i)*lineH
		if y+lineH > rect.Y+rect.H+4 {
			break
		}
		p.Text(x, y, ln, float32(fontSize), color)
	}
}

func drawTopLeftTextGPU(p *ui.Painter, text string, rect ui.Rect, fontSize float64, color ui.Color) {
	lines := cachedWrapTextLines(text, math.Max(20, float64(rect.W)), fontSize)
	if len(lines) == 0 {
		return
	}
	lineH := float32(fontSize * 1.45)
	for i, ln := range lines {
		y := rect.Y + float32(i)*lineH
		if y+float32(fontSize) > rect.Y+rect.H+4 {
			break
		}
		p.Text(rect.X, y, ln, float32(fontSize), color)
	}
}

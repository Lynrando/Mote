package renderers

import (
	"container/list"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/contracts"
)

const (
	defaultMathCacheCap    = 128
	defaultMermaidCacheCap = 128
	maxCanvasPixels        = 2048
)

var defaultMathLayoutCache = newLRUCache[mathCacheKey, *cachedMathLayout](defaultMathCacheCap)

// Compile-time check that *Renderer satisfies contracts.MathMermaidRenderer.
var _ contracts.MathMermaidRenderer = (*Renderer)(nil)

// Renderer is a pure Go, zero-WebView GPU vector renderer for LaTeX math
// formulas (painted directly onto ui.Painter with cached 2D MathBox layouts)
// and Mermaid diagrams.
type Renderer struct {
	mathCache    *lruCache[mathCacheKey, *cachedMathLayout]
	mermaidCache *lruCache[mermaidCacheKey, *cachedCanvas]
	drawSeq      atomic.Uint64

	lightboxMu     sync.Mutex
	lightboxOpen   bool
	lightboxID     uint64
	lightboxSource string
	lightboxDark   bool
	lightboxZoom   int // 0 = Fit, 1 = 100%, 2 = 150%
}

func (r *Renderer) nextDrawSeq() uint64 {
	if r == nil {
		return 0
	}
	return r.drawSeq.Add(1)
}

// New constructs a new native GPU Math & Mermaid Renderer with bounded LRU
// caches for laid-out MathBox trees and offscreen Mermaid diagram canvases.
func New() *Renderer {
	return &Renderer{
		mathCache:    newLRUCache[mathCacheKey, *cachedMathLayout](defaultMathCacheCap),
		mermaidCache: newLRUCache[mermaidCacheKey, *cachedCanvas](defaultMermaidCacheCap),
	}
}

// MathCacheLen returns the number of cached laid-out math formula boxes.
func (r *Renderer) MathCacheLen() int {
	if r == nil || r.mathCache == nil {
		return 0
	}
	return r.mathCache.Len()
}

// LayoutMathCached returns a cached 2D baseline-aligned MathBox for latex at
// fontSize (quantized to 0.5pt increments) and display style, parsing and
// laying out at most once per LRU entry.
func (r *Renderer) LayoutMathCached(latex string, fontSize float32, display bool) *MathBox {
	if fontSize <= 0 {
		if display {
			fontSize = 18
		} else {
			fontSize = 15
		}
	}
	trimmed := strings.TrimSpace(latex)
	cache := defaultMathLayoutCache
	if r != nil && r.mathCache != nil {
		cache = r.mathCache
	}
	key := mathCacheKey{
		latex:    trimmed,
		fontSize: quantizeHalf(fontSize),
		display:  display,
	}
	entry, _ := cache.GetOrInsert(key, func() *cachedMathLayout {
		box, _ := LayoutMath(trimmed, fontSize, display)
		return &cachedMathLayout{
			box:       box,
			layoutCnt: 1,
		}
	})
	return entry.box
}

// MermaidCacheLen returns the number of cached offscreen Mermaid diagram textures.
func (r *Renderer) MermaidCacheLen() int {
	if r == nil || r.mermaidCache == nil {
		return 0
	}
	return r.mermaidCache.Len()
}

type mathCacheKey struct {
	latex    string
	fontSize int32 // quantized to 0.5pt increments
	display  bool
}

type cachedMathLayout struct {
	box       *MathBox
	layoutCnt int
}

type mermaidCacheKey struct {
	source   string
	maxWidth int32 // quantized logical width in DIPs
	dark     bool
	scale    int32 // quantized canvas pixel scale (x100)
}

type cachedCanvas struct {
	mu           sync.Mutex
	canvas       *ui.Canvas
	logicalW     float32
	logicalH     float32
	drawn        bool
	drawnInBuild uint64
	drawnAt      time.Time
	drawCnt      int
}

func (cc *cachedCanvas) ensureDrawn(p *ui.Painter, buildSeq uint64, scale float32, drawFn func(cp *ui.Painter)) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	now := p.Now()
	// Redraw when uninitialized, or when mygo/ui retries painting the exact same
	// frame after MaskAtlas MakeRoom() compacted/grew the shared glyph/path atlas.
	sameFrameRetry := cc.drawn && buildSeq != 0 && cc.drawnInBuild == buildSeq && cc.drawnAt.Equal(now)
	if cc.drawn && cc.canvas != nil && !sameFrameRetry {
		return
	}
	pw := max(1, int(math.Ceil(float64(cc.logicalW*scale))))
	ph := max(1, int(math.Ceil(float64(cc.logicalH*scale))))
	if cc.canvas == nil {
		cc.canvas = ui.NewCanvas(pw, ph)
	}
	cc.canvas.Draw(p, func(cp *ui.Painter) {
		if scale != 1 {
			cp.Transform(ui.Scaling(scale, scale), 0, 0, func() {
				drawFn(cp)
			})
		} else {
			drawFn(cp)
		}
	})
	cc.drawn = true
	cc.drawnInBuild = buildSeq
	cc.drawnAt = now
	if !sameFrameRetry {
		cc.drawCnt++
	}
}

func computeCanvasScale(p *ui.Painter, logicalW, logicalH float32) float32 {
	scale := float32(1)
	if p != nil && p.Scale() > 0 {
		scale = p.Scale()
	}
	if scale < 1 {
		scale = 1
	}
	if scale > 3 {
		scale = 3
	}
	// Cap total pixel dimensions to avoid oversized offscreen textures.
	maxSide := max(logicalW, logicalH)
	if maxSide > 0 && maxSide*scale > maxCanvasPixels {
		scale = maxCanvasPixels / maxSide
		if scale < 0.5 {
			scale = 0.5
		}
	}
	return scale
}

func quantizeHalf(v float32) int32 {
	return int32(math.Round(float64(v * 2)))
}

func quantizeScale(s float32) int32 {
	return int32(math.Round(float64(s * 100)))
}

// lruCache is a concurrency-safe bounded LRU cache.
type lruCache[K comparable, V any] struct {
	mu    sync.Mutex
	cap   int
	ll    *list.List
	items map[K]*list.Element
}

type lruEntry[K comparable, V any] struct {
	key K
	val V
}

func newLRUCache[K comparable, V any](capacity int) *lruCache[K, V] {
	if capacity <= 0 {
		capacity = 64
	}
	return &lruCache[K, V]{
		cap:   capacity,
		ll:    list.New(),
		items: make(map[K]*list.Element, capacity),
	}
}

func (c *lruCache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*lruEntry[K, V]).val, true
	}
	var zero V
	return zero, false
}

func (c *lruCache[K, V]) GetOrInsert(key K, makeVal func() V) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*lruEntry[K, V]).val, true
	}
	val := makeVal()
	elem := c.ll.PushFront(&lruEntry[K, V]{key: key, val: val})
	c.items[key] = elem
	for c.ll.Len() > c.cap {
		oldest := c.ll.Back()
		if oldest == nil {
			break
		}
		c.ll.Remove(oldest)
		delete(c.items, oldest.Value.(*lruEntry[K, V]).key)
	}
	return val, false
}

func (c *lruCache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

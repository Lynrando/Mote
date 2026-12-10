package renderers

import (
	"container/list"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Lynrando/Mote/internal/ui/contracts"
)

const (
	defaultMathCacheCap    = 128
	defaultMermaidCacheCap = 128
)

var (
	defaultMathLayoutCache    = newLRUCache[mathCacheKey, *cachedMathLayout](defaultMathCacheCap)
	defaultMermaidLayoutCache = newLRUCache[mermaidCacheKey, *cachedMermaidLayout](defaultMermaidCacheCap)
)

// Compile-time check that *Renderer satisfies contracts.MathMermaidRenderer.
var _ contracts.MathMermaidRenderer = (*Renderer)(nil)

// Renderer is a pure Go, zero-WebView GPU vector renderer for LaTeX math
// formulas and Mermaid diagrams (both painted directly onto ui.Painter with
// bounded LRU layout caches and zero offscreen FBO corruption).
type Renderer struct {
	mathCache    *lruCache[mathCacheKey, *cachedMathLayout]
	mermaidCache *lruCache[mermaidCacheKey, *cachedMermaidLayout]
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
// caches for laid-out MathBox trees and Mermaid graph layouts.
func New() *Renderer {
	return &Renderer{
		mathCache:    newLRUCache[mathCacheKey, *cachedMathLayout](defaultMathCacheCap),
		mermaidCache: newLRUCache[mermaidCacheKey, *cachedMermaidLayout](defaultMermaidCacheCap),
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

// LayoutMermaidCached returns a cached 2D MermaidLayout for source, parsing
// and running graph/sequence layout at most once per LRU entry.
func (r *Renderer) LayoutMermaidCached(source string) *MermaidLayout {
	trimmed := strings.TrimSpace(source)
	cache := defaultMermaidLayoutCache
	if r != nil && r.mermaidCache != nil {
		cache = r.mermaidCache
	}
	key := mermaidCacheKey{source: trimmed}
	entry, _ := cache.GetOrInsert(key, func() *cachedMermaidLayout {
		return &cachedMermaidLayout{
			layout:    LayoutMermaid(trimmed),
			layoutCnt: 1,
		}
	})
	return entry.layout
}

// MermaidCacheLen returns the number of cached Mermaid diagram layouts.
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
	source string
}

type cachedMermaidLayout struct {
	layout    *MermaidLayout
	layoutCnt int
}

func quantizeHalf(v float32) int32 {
	return int32(math.Round(float64(v) * 2))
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
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		val := elem.Value.(*lruEntry[K, V]).val
		c.mu.Unlock()
		return val, true
	}
	c.mu.Unlock()

	val := makeVal()

	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*lruEntry[K, V]).val, true
	}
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

package state

import (
	"container/list"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/blob"
)

const (
	defaultBitmapCacheEntries  = 128
	defaultBitmapCacheBytes    = 256 << 20 // 256 MiB estimated decoded RGBA cap
	bitmapDecodeConcurrency    = 4
	bitmapFailureRetryCooldown = 3 * time.Second
)

type bitmapKey struct {
	sha256  string
	maxSide int
}

type bitmapEntry struct {
	key    bitmapKey
	bitmap *ui.Bitmap
	bytes  int64
}

// BitmapCache provides non-blocking LRU memory caching and async background decoding
// for content-addressed CAS image blobs, shared by the native block editor and whiteboard.
type BitmapCache struct {
	blobSvc      *blob.Service
	maxEntries   int
	maxBytes     int64
	onInvalidate func()

	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}
	wg     sync.WaitGroup

	mu       sync.Mutex
	closed   bool
	lru      *list.List
	curBytes int64
	items    map[bitmapKey]*list.Element
	inflight map[bitmapKey]struct{}
	failedAt map[bitmapKey]time.Time
}

// NewBitmapCache creates a bounded LRU BitmapCache backed by blobSvc using the default byte cap (256 MiB).
func NewBitmapCache(blobSvc *blob.Service, maxEntries int, onInvalidate func()) *BitmapCache {
	return NewBitmapCacheWithLimits(blobSvc, maxEntries, defaultBitmapCacheBytes, onInvalidate)
}

// NewBitmapCacheWithLimits creates a bounded LRU BitmapCache constrained by both entry count and
// estimated decoded RGBA bytes (w * h * 4). Non-positive limits fall back to defaults.
func NewBitmapCacheWithLimits(blobSvc *blob.Service, maxEntries int, maxBytes int64, onInvalidate func()) *BitmapCache {
	if maxEntries <= 0 {
		maxEntries = defaultBitmapCacheEntries
	}
	if maxBytes <= 0 {
		maxBytes = defaultBitmapCacheBytes
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &BitmapCache{
		blobSvc:      blobSvc,
		maxEntries:   maxEntries,
		maxBytes:     maxBytes,
		onInvalidate: onInvalidate,
		ctx:          ctx,
		cancel:       cancel,
		sem:          make(chan struct{}, bitmapDecodeConcurrency),
		lru:          list.New(),
		items:        make(map[bitmapKey]*list.Element, min(maxEntries, 64)),
		inflight:     make(map[bitmapKey]struct{}),
		failedAt:     make(map[bitmapKey]time.Time),
	}
}

// Get returns the decoded *ui.Bitmap immediately if cached; otherwise it schedules an
// asynchronous background decode and returns nil until decoding completes and triggers Invalidate.
func (c *BitmapCache) Get(sha256 string, maxSide int) *ui.Bitmap {
	key, ok := normalizeBitmapKey(sha256, maxSide)
	if !ok {
		return nil
	}

	c.mu.Lock()
	if el, hit := c.items[key]; hit {
		if c.lru.Front() != el {
			c.lru.MoveToFront(el)
		}
		bmp := el.Value.(*bitmapEntry).bitmap
		c.mu.Unlock()
		return bmp
	}
	if c.closed || c.blobSvc == nil {
		c.mu.Unlock()
		return nil
	}
	if _, busy := c.inflight[key]; busy {
		c.mu.Unlock()
		return nil
	}
	if failedAt, failed := c.failedAt[key]; failed && time.Since(failedAt) < bitmapFailureRetryCooldown {
		c.mu.Unlock()
		return nil
	}
	c.inflight[key] = struct{}{}
	c.wg.Add(1)
	c.mu.Unlock()

	go c.decodeAsync(key)
	return nil
}

// Put inserts or updates a bitmap directly in the LRU cache (useful for pre-warming or tests).
func (c *BitmapCache) Put(sha256 string, maxSide int, bmp *ui.Bitmap) {
	if bmp == nil {
		return
	}
	key, ok := normalizeBitmapKey(sha256, maxSide)
	if !ok {
		return
	}
	c.mu.Lock()
	c.putLocked(key, bmp)
	delete(c.failedAt, key)
	c.mu.Unlock()
}

// Len returns the number of currently cached bitmaps.
func (c *BitmapCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Len()
}

// Bytes returns the estimated total decoded RGBA bytes currently held in the cache.
func (c *BitmapCache) Bytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curBytes
}

// Clear drops all cached entries and failure cooldowns.
func (c *BitmapCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lru.Init()
	c.curBytes = 0
	clear(c.items)
	clear(c.failedAt)
}

// ClearFailures drops failure cooldowns while retaining immutable SHA-256 bitmaps in memory.
func (c *BitmapCache) ClearFailures() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.failedAt)
}

// Close cancels pending decodes and waits for in-flight background workers to finish.
func (c *BitmapCache) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
}

func (c *BitmapCache) decodeAsync(key bitmapKey) {
	defer c.wg.Done()
	defer func() {
		c.mu.Lock()
		delete(c.inflight, key)
		c.mu.Unlock()
	}()

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-c.ctx.Done():
		return
	}

	data, _, err := c.blobSvc.ReadBytes(c.ctx, key.sha256)
	if err != nil {
		c.recordFailure(key)
		return
	}

	var bmp *ui.Bitmap
	if key.maxSide > 0 {
		bmp, err = ui.DecodeBitmapScaled(data, key.maxSide)
	} else {
		bmp, err = ui.DecodeBitmap(data)
	}
	if err != nil || bmp == nil {
		c.recordFailure(key)
		return
	}

	c.mu.Lock()
	closed := c.closed
	if !closed {
		c.putLocked(key, bmp)
		delete(c.failedAt, key)
	}
	cb := c.onInvalidate
	c.mu.Unlock()

	if !closed && cb != nil {
		cb()
	}
}

func (c *BitmapCache) recordFailure(key bitmapKey) {
	c.mu.Lock()
	if !c.closed {
		c.failedAt[key] = time.Now()
	}
	c.mu.Unlock()
}

func (c *BitmapCache) putLocked(key bitmapKey, bmp *ui.Bitmap) {
	size := bitmapEstimatedBytes(bmp)
	if el, hit := c.items[key]; hit {
		entry := el.Value.(*bitmapEntry)
		c.curBytes -= entry.bytes
		entry.bitmap = bmp
		entry.bytes = size
		c.curBytes += size
		if c.lru.Front() != el {
			c.lru.MoveToFront(el)
		}
	} else {
		el := c.lru.PushFront(&bitmapEntry{key: key, bitmap: bmp, bytes: size})
		c.items[key] = el
		c.curBytes += size
	}
	c.evictLocked()
}

func (c *BitmapCache) evictLocked() {
	for c.lru.Len() > c.maxEntries || (c.maxBytes > 0 && c.curBytes > c.maxBytes && c.lru.Len() > 1) {
		tail := c.lru.Back()
		if tail == nil {
			break
		}
		entry := tail.Value.(*bitmapEntry)
		delete(c.items, entry.key)
		c.curBytes -= entry.bytes
		c.lru.Remove(tail)
	}
	if c.curBytes < 0 {
		c.curBytes = 0
	}
}

func bitmapEstimatedBytes(bmp *ui.Bitmap) int64 {
	if bmp == nil {
		return 0
	}
	w, h := bmp.Size()
	if w <= 0 || h <= 0 {
		return 0
	}
	return int64(w) * int64(h) * 4
}

func normalizeBitmapKey(sha256 string, maxSide int) (bitmapKey, bool) {
	clean := strings.ToLower(strings.TrimSpace(sha256))
	if clean == "" {
		return bitmapKey{}, false
	}
	if maxSide < 0 {
		maxSide = 0
	}
	return bitmapKey{sha256: clean, maxSide: maxSide}, true
}

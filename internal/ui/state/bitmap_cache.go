package state

import (
	"container/list"
	"context"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
)

const (
	defaultBitmapCacheEntries  = 128
	defaultBitmapCacheBytes    = 256 << 20 // 256 MiB estimated decoded RGBA cap
	bitmapDecodeConcurrency    = 4
	bitmapDecodeQueueCap       = 64
	bitmapWorkerIdleTimeout    = 5 * time.Second
	bitmapFailureRetryCooldown = 3 * time.Second
	bitmapFailureSweepMinLen   = 64
	bitmapThumbSmallMaxSide    = 400
	bitmapThumbLargeMaxSide    = 800
)

type bitmapBlobSource interface {
	GetMetadata(ctx context.Context, sha string) (*model.Blob, error)
	GetThumbnail(ctx context.Context, b *model.Blob, spec string) ([]byte, string, error)
	ReadBytes(ctx context.Context, sha string) ([]byte, string, error)
}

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
	blobs        bitmapBlobSource
	decodeFn     func(ctx context.Context, key bitmapKey) (*ui.Bitmap, error)
	nowFn        func() time.Time
	maxEntries   int
	maxBytes     int64
	maxWorkers   int
	queueCap     int
	idleTimeout  time.Duration
	onInvalidate func()
	onReady      func(sha256 string)

	ctx      context.Context
	cancel   context.CancelFunc
	notifyCh chan struct{}
	wg       sync.WaitGroup

	mu       sync.Mutex
	closed   bool
	workers  int
	active   int
	queue    []bitmapKey // bounded LIFO stack: index 0 is oldest, len-1 is most recent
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
	var src bitmapBlobSource
	if blobSvc != nil {
		src = blobSvc
	}
	return newBitmapCacheWithSource(src, maxEntries, maxBytes, onInvalidate)
}

func newBitmapCacheWithSource(src bitmapBlobSource, maxEntries int, maxBytes int64, onInvalidate func()) *BitmapCache {
	if maxEntries <= 0 {
		maxEntries = defaultBitmapCacheEntries
	}
	if maxBytes <= 0 {
		maxBytes = defaultBitmapCacheBytes
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &BitmapCache{
		blobs:        src,
		nowFn:        time.Now,
		maxEntries:   maxEntries,
		maxBytes:     maxBytes,
		maxWorkers:   bitmapDecodeConcurrency,
		queueCap:     bitmapDecodeQueueCap,
		idleTimeout:  bitmapWorkerIdleTimeout,
		onInvalidate: onInvalidate,
		ctx:          ctx,
		cancel:       cancel,
		notifyCh:     make(chan struct{}, bitmapDecodeConcurrency),
		lru:          list.New(),
		items:        make(map[bitmapKey]*list.Element, min(maxEntries, 64)),
		inflight:     make(map[bitmapKey]struct{}),
		failedAt:     make(map[bitmapKey]time.Time),
	}
}

func (c *BitmapCache) now() time.Time {
	if c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

// Get returns the decoded *ui.Bitmap immediately if cached; otherwise it enqueues an
// asynchronous LIFO background decode and returns nil until decoding completes and triggers Invalidate.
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
	if c.closed || (c.blobs == nil && c.decodeFn == nil) {
		c.mu.Unlock()
		return nil
	}
	now := c.now()
	c.sweepExpiredFailuresLocked(now)
	if _, busy := c.inflight[key]; busy {
		// Promote already-queued keys to the LIFO top so currently visible items decode first.
		c.promoteQueuedLocked(key)
		c.mu.Unlock()
		return nil
	}
	if failedAt, failed := c.failedAt[key]; failed {
		if now.Sub(failedAt) < bitmapFailureRetryCooldown {
			c.mu.Unlock()
			return nil
		}
		delete(c.failedAt, key)
	}
	if c.queueCap > 0 && len(c.queue) >= c.queueCap {
		evicted := c.queue[0]
		copy(c.queue, c.queue[1:])
		c.queue[len(c.queue)-1] = bitmapKey{}
		c.queue = c.queue[:len(c.queue)-1]
		delete(c.inflight, evicted)
	}
	c.queue = append(c.queue, key)
	c.inflight[key] = struct{}{}
	spawn := false
	idleWorkers := c.workers - c.active
	if c.workers < c.maxWorkers && len(c.queue) > idleWorkers {
		c.workers++
		c.wg.Add(1)
		spawn = true
	}
	c.mu.Unlock()

	if spawn {
		go c.workerLoop()
	}
	c.signalWorker()
	return nil
}

func (c *BitmapCache) promoteQueuedLocked(key bitmapKey) {
	n := len(c.queue)
	if n <= 1 || c.queue[n-1] == key {
		return
	}
	for i := n - 2; i >= 0; i-- {
		if c.queue[i] == key {
			copy(c.queue[i:], c.queue[i+1:])
			c.queue[n-1] = key
			return
		}
	}
}

func (c *BitmapCache) signalWorker() {
	select {
	case c.notifyCh <- struct{}{}:
	default:
	}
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
	c.putLocked(key, bmp, true)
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

// Clear drops all cached entries, queued pending decodes, and failure cooldowns.
func (c *BitmapCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lru.Init()
	c.curBytes = 0
	clear(c.items)
	clear(c.failedAt)
	for _, k := range c.queue {
		delete(c.inflight, k)
	}
	clear(c.queue)
	c.queue = c.queue[:0]
}

// ClearFailures drops failure cooldowns while retaining immutable SHA-256 bitmaps in memory.
func (c *BitmapCache) ClearFailures() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.failedAt)
}

// Close cancels pending decodes, clears the decode queue, and waits for active background workers to finish.
func (c *BitmapCache) Close() {
	c.mu.Lock()
	c.closed = true
	for _, k := range c.queue {
		delete(c.inflight, k)
	}
	clear(c.queue)
	c.queue = nil
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
}

func (c *BitmapCache) popWork() (bitmapKey, bool) {
	c.mu.Lock()
	if c.closed || len(c.queue) == 0 {
		c.mu.Unlock()
		return bitmapKey{}, false
	}
	last := len(c.queue) - 1
	key := c.queue[last]
	c.queue[last] = bitmapKey{}
	c.queue = c.queue[:last]
	c.active++
	more := len(c.queue) > 0
	c.mu.Unlock()
	if more {
		c.signalWorker()
	}
	return key, true
}

func (c *BitmapCache) workerLoop() {
	defer c.wg.Done()
	var idleTimer *time.Timer
	defer func() {
		if idleTimer != nil {
			idleTimer.Stop()
		}
	}()

	for {
		key, ok := c.popWork()
		if !ok {
			c.mu.Lock()
			if c.closed {
				c.workers--
				c.mu.Unlock()
				return
			}
			if len(c.queue) > 0 {
				c.mu.Unlock()
				continue
			}
			timeout := c.idleTimeout
			c.mu.Unlock()

			if timeout <= 0 {
				timeout = bitmapWorkerIdleTimeout
			}
			if idleTimer == nil {
				idleTimer = time.NewTimer(timeout)
			} else {
				idleTimer.Reset(timeout)
			}
			select {
			case <-c.ctx.Done():
				c.mu.Lock()
				c.workers--
				c.mu.Unlock()
				return
			case <-c.notifyCh:
				if !idleTimer.Stop() {
					select {
					case <-idleTimer.C:
					default:
					}
				}
				continue
			case <-idleTimer.C:
				c.mu.Lock()
				if len(c.queue) > 0 && !c.closed {
					c.mu.Unlock()
					continue
				}
				c.workers--
				c.mu.Unlock()
				return
			}
		}
		c.decodeOne(key)
	}
}

func (c *BitmapCache) decodeOne(key bitmapKey) {
	finished := false
	defer func() {
		if !finished {
			c.mu.Lock()
			delete(c.inflight, key)
			c.active--
			c.mu.Unlock()
		}
	}()

	if c.ctx.Err() != nil {
		return
	}

	var (
		bmp *ui.Bitmap
		err error
	)
	if c.decodeFn != nil {
		bmp, err = c.decodeFn(c.ctx, key)
	} else {
		bmp, err = c.fetchAndDecode(c.ctx, key)
	}
	if err != nil || bmp == nil {
		if c.ctx.Err() == nil {
			c.recordFailure(key)
		}
		return
	}

	c.mu.Lock()
	closed := c.closed
	inserted := false
	if !closed {
		if c.putLocked(key, bmp, false) {
			delete(c.failedAt, key)
			inserted = true
		} else {
			now := c.now()
			c.sweepExpiredFailuresLocked(now)
			c.failedAt[key] = now
		}
	}
	delete(c.inflight, key)
	c.active--
	finished = true
	cb := c.onInvalidate
	onReady := c.onReady
	c.mu.Unlock()

	if inserted {
		if onReady != nil {
			onReady(key.sha256)
		} else if cb != nil {
			cb()
		}
	}
}

func (c *BitmapCache) fetchAndDecode(ctx context.Context, key bitmapKey) (*ui.Bitmap, error) {
	if key.maxSide > 0 && key.maxSide <= bitmapThumbLargeMaxSide {
		spec := "w800"
		if key.maxSide <= bitmapThumbSmallMaxSide {
			spec = "w400"
		}
		if meta, err := c.blobs.GetMetadata(ctx, key.sha256); err == nil && meta != nil &&
			!strings.EqualFold(strings.TrimSpace(meta.MimeType), "image/svg+xml") {
			if thumbData, _, tErr := c.blobs.GetThumbnail(ctx, meta, spec); tErr == nil && len(thumbData) > 0 {
				if bmp, dErr := decodeBitmapWithinBudget(thumbData, key.maxSide, c.maxBytes); dErr == nil && bmp != nil {
					return bmp, nil
				}
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	data, _, err := c.blobs.ReadBytes(ctx, key.sha256)
	if err != nil {
		return nil, err
	}
	return decodeBitmapWithinBudget(data, key.maxSide, c.maxBytes)
}

func decodeBitmapWithinBudget(data []byte, maxSide int, maxBytes int64) (*ui.Bitmap, error) {
	var (
		bmp *ui.Bitmap
		err error
	)
	if maxSide > 0 {
		bmp, err = ui.DecodeBitmapScaled(data, maxSide)
	} else {
		bmp, err = ui.DecodeBitmap(data)
	}
	if err != nil || bmp == nil {
		return bmp, err
	}
	if maxBytes > 0 && bitmapEstimatedBytes(bmp) > maxBytes {
		w, h := bmp.Size()
		if fit := fitMaxSideForBudget(w, h, maxBytes); fit >= 1 && (maxSide == 0 || fit < maxSide) {
			if scaled, sErr := ui.DecodeBitmapScaled(data, fit); sErr == nil && scaled != nil {
				return scaled, nil
			}
		}
	}
	return bmp, nil
}

func fitMaxSideForBudget(w, h int, maxBytes int64) int {
	if w <= 0 || h <= 0 || maxBytes < 4 {
		return 0
	}
	cur := int64(w) * int64(h) * 4
	if cur <= maxBytes {
		return max(w, h)
	}
	maxDim := max(w, h)
	scale := math.Sqrt(float64(maxBytes) / float64(cur))
	target := int(math.Floor(float64(maxDim) * scale))
	if target < 1 {
		target = 1
	}
	for target > 1 {
		sw := max(1, int(math.Round(float64(w)*float64(target)/float64(maxDim))))
		sh := max(1, int(math.Round(float64(h)*float64(target)/float64(maxDim))))
		if int64(sw)*int64(sh)*4 <= maxBytes {
			break
		}
		target--
	}
	return target
}

func (c *BitmapCache) recordFailure(key bitmapKey) {
	c.mu.Lock()
	if !c.closed {
		now := c.now()
		c.sweepExpiredFailuresLocked(now)
		c.failedAt[key] = now
	}
	c.mu.Unlock()
}

func (c *BitmapCache) sweepExpiredFailuresLocked(now time.Time) {
	if len(c.failedAt) <= bitmapFailureSweepMinLen {
		return
	}
	for k, ts := range c.failedAt {
		if now.Sub(ts) >= bitmapFailureRetryCooldown {
			delete(c.failedAt, k)
		}
	}
}

func (c *BitmapCache) putLocked(key bitmapKey, bmp *ui.Bitmap, allowSingleOversized bool) bool {
	size := bitmapEstimatedBytes(bmp)
	if !allowSingleOversized && c.maxBytes > 0 && size > c.maxBytes {
		if el, hit := c.items[key]; hit {
			entry := el.Value.(*bitmapEntry)
			delete(c.items, key)
			c.curBytes -= entry.bytes
			c.lru.Remove(el)
			if c.curBytes < 0 {
				c.curBytes = 0
			}
		}
		return false
	}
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
	c.evictLocked(allowSingleOversized)
	return true
}

func (c *BitmapCache) evictLocked(allowSingleOversized bool) {
	minKeep := 0
	if allowSingleOversized {
		minKeep = 1
	}
	for c.lru.Len() > c.maxEntries || (c.maxBytes > 0 && c.curBytes > c.maxBytes && c.lru.Len() > minKeep) {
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

package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestSharedHTMLPoolResourcesGlobalSnapshotLRUEvictionAndClose(t *testing.T) {
	shared := NewSharedHTMLPoolResources()
	defer shared.Close()

	if shared.maxSnapshotBytes != 128<<20 {
		t.Fatalf("default shared maxSnapshotBytes = %d, want %d", shared.maxSnapshotBytes, int64(128<<20))
	}

	poolA := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{SharedResources: shared})
	poolB := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{SharedResources: shared})

	const chunk int64 = 50 << 20 // 50 MiB each: 2 fit (100 MiB <= 128 MiB), 3rd evicts LRU
	k1 := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("doc-1")), widthBucket: 640}
	k2 := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("doc-2")), widthBucket: 640}
	k3 := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("doc-3")), widthBucket: 640}

	poolA.mu.Lock()
	if !poolA.storeSnapshotLocked(k1, makeTestBitmap(4, 4), chunk, 120) {
		poolA.mu.Unlock()
		t.Fatal("expected k1 stored via poolA")
	}
	poolA.mu.Unlock()

	poolB.mu.Lock()
	if !poolB.storeSnapshotLocked(k2, makeTestBitmap(4, 4), chunk, 120) {
		poolB.mu.Unlock()
		t.Fatal("expected k2 stored via poolB")
	}
	poolB.mu.Unlock()

	// Touch k1 via poolA so k2 (stored via poolB) becomes strictly LRU.
	poolA.mu.Lock()
	if _, ok := poolA.getSnapshotLocked(k1, true); !ok {
		poolA.mu.Unlock()
		t.Fatal("expected poolA to read k1")
	}
	poolA.mu.Unlock()

	// Insert k3 via poolB -> exceeds 128 MiB global cap and evicts k2.
	poolB.mu.Lock()
	if !poolB.storeSnapshotLocked(k3, makeTestBitmap(4, 4), chunk, 120) {
		poolB.mu.Unlock()
		t.Fatal("expected k3 stored via poolB")
	}
	_, hasK1 := poolB.getSnapshotLocked(k1, false)
	_, hasK2 := poolB.getSnapshotLocked(k2, false)
	_, hasK3 := poolB.getSnapshotLocked(k3, false)
	poolB.mu.Unlock()

	if !hasK1 || hasK2 || !hasK3 {
		t.Fatalf("unexpected global LRU retention: k1=%v k2=%v k3=%v, want true/false/true", hasK1, hasK2, hasK3)
	}
	stA := poolA.Stats()
	stB := poolB.Stats()
	if stA.CachedSnapshots != 2 || stA.SnapshotBytes != 2*chunk || stB.CachedSnapshots != 2 || stB.SnapshotBytes != 2*chunk {
		t.Fatalf("unexpected shared stats: A=(%d,%d) B=(%d,%d)", stA.CachedSnapshots, stA.SnapshotBytes, stB.CachedSnapshots, stB.SnapshotBytes)
	}

	// Verify global snapshot capture serialization + 250ms stagger across both pools.
	t0 := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	poolA.mu.Lock()
	okA, _ := poolA.tryAcquireSnapshotLocked(t0)
	poolA.mu.Unlock()
	if !okA {
		t.Fatal("expected poolA to acquire global snapshot gate")
	}
	poolB.mu.Lock()
	okB, waitB := poolB.tryAcquireSnapshotLocked(t0.Add(10 * time.Millisecond))
	poolB.mu.Unlock()
	if okB || waitB != htmlSnapshotStagger {
		t.Fatalf("expected poolB blocked while poolA captures, got ok=%v wait=%v", okB, waitB)
	}
	poolA.releaseSnapshot(t0.Add(20 * time.Millisecond))
	poolB.mu.Lock()
	okB, waitB = poolB.tryAcquireSnapshotLocked(t0.Add(120 * time.Millisecond))
	poolB.mu.Unlock()
	if okB || waitB != 150*time.Millisecond {
		t.Fatalf("expected poolB staggered by 150ms, got ok=%v wait=%v", okB, waitB)
	}
	poolB.mu.Lock()
	okB, _ = poolB.tryAcquireSnapshotLocked(t0.Add(20*time.Millisecond + htmlSnapshotStagger))
	poolB.mu.Unlock()
	if !okB {
		t.Fatal("expected poolB to acquire gate once 250ms stagger elapsed")
	}
	poolB.releaseSnapshot(t0.Add(300 * time.Millisecond))

	// Closing a secondary pool must retain decoded shared bitmaps so reopening avoids white flash.
	poolB.Close()
	if st := poolA.Stats(); st.CachedSnapshots != 2 || st.SnapshotBytes != 2*chunk {
		t.Fatalf("closing poolB unexpectedly dropped shared snapshots: %+v", st)
	}

	poolA.Close()
	shared.Close()
	if cnt, total := shared.snapshotStats(); cnt != 0 || total != 0 {
		t.Fatalf("expected shared.Close() to clear global snapshots, got count=%d bytes=%d", cnt, total)
	}
}

func TestSharedHTMLPoolResourcesExternalMDSkipsDiskStore(t *testing.T) {
	shared := NewSharedHTMLPoolResources()
	defer shared.Close()
	cacheDir := filepath.Join(t.TempDir(), "html-cache")

	mainPool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		SharedResources:    shared,
		UseSharedDiskStore: true,
		DiskCacheDir:       cacheDir,
	})
	defer mainPool.Close()

	pinnedPool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		MaxLiveWebViews:    DefaultSecondaryMaxLiveHTMLWebViews,
		SharedResources:    shared,
		UseSharedDiskStore: true,
	})
	defer pinnedPool.Close()

	extPool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		MaxLiveWebViews:    DefaultSecondaryMaxLiveHTMLWebViews,
		SharedResources:    shared,
		UseSharedDiskStore: false,
	})
	defer extPool.Close()

	mainPool.diskWG.Wait()
	pinnedPool.diskWG.Wait()

	mainPool.mu.Lock()
	mainStore, _ := mainPool.activeDiskStoreLocked()
	mainPool.mu.Unlock()
	pinnedPool.mu.Lock()
	pinnedStore, _ := pinnedPool.activeDiskStoreLocked()
	pinnedPool.mu.Unlock()
	extPool.mu.Lock()
	extStore, _ := extPool.activeDiskStoreLocked()
	extPool.mu.Unlock()

	if mainStore == nil || pinnedStore != mainStore {
		t.Fatalf("expected pinnedPool to reuse mainPool's shared disk store: main=%p pinned=%p", mainStore, pinnedStore)
	}
	if extStore != nil {
		t.Fatalf("expected external-MD pool to skip shared disk store, got %p", extStore)
	}
}

func TestHTMLBlockPoolGeometryBoundedLRU(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil)
	defer pool.Close()

	keys := make([]htmlHeightKey, maxCachedHTMLGeometryEntries+1)
	for i := range keys {
		keys[i] = htmlHeightKey{
			htmlHash:    sha256.Sum256([]byte(fmt.Sprintf("block-%d", i))),
			widthBucket: 640,
		}
	}

	pool.mu.Lock()
	defer pool.mu.Unlock()

	for i := 0; i < maxCachedHTMLGeometryEntries; i++ {
		pool.setHeightLocked(keys[i], float32(100+i))
		pool.setRadiiLocked(keys[i], [4]float32{8, 8, 8, 8})
	}
	// Promote keys[0] to MRU so keys[1] is strictly the least recently used entry.
	if h, ok := pool.getHeightLocked(keys[0]); !ok || h != 100 {
		t.Fatalf("getHeightLocked(keys[0]) = (%v, %v), want (100, true)", h, ok)
	}
	if r, ok := pool.getRadiiLocked(keys[0]); !ok || r[0] != 8 {
		t.Fatalf("getRadiiLocked(keys[0]) = (%v, %v), want (8, true)", r, ok)
	}

	// Insert #257: must evict only keys[1], keeping all other 255 entries plus keys[256].
	last := keys[maxCachedHTMLGeometryEntries]
	pool.setHeightLocked(last, 999)
	pool.setRadiiLocked(last, [4]float32{16, 16, 16, 16})

	if len(pool.heights) != maxCachedHTMLGeometryEntries {
		t.Fatalf("len(heights) = %d, want %d (must not flush all entries)", len(pool.heights), maxCachedHTMLGeometryEntries)
	}
	if len(pool.radii) != maxCachedHTMLGeometryEntries {
		t.Fatalf("len(radii) = %d, want %d (must not flush all entries)", len(pool.radii), maxCachedHTMLGeometryEntries)
	}
	if _, hasMRU := pool.heights[keys[0]]; !hasMRU {
		t.Fatal("expected touched MRU height entry keys[0] retained")
	}
	if _, hasLRU := pool.heights[keys[1]]; hasLRU {
		t.Fatal("expected strictly LRU height entry keys[1] evicted")
	}
	if got := pool.heights[last]; got != 999 {
		t.Fatalf("heights[256] = %v, want 999", got)
	}
	if _, hasMRU := pool.radii[keys[0]]; !hasMRU {
		t.Fatal("expected touched MRU radii entry keys[0] retained")
	}
	if _, hasLRU := pool.radii[keys[1]]; hasLRU {
		t.Fatal("expected strictly LRU radii entry keys[1] evicted")
	}
	if got := pool.radii[last]; got != ([4]float32{16, 16, 16, 16}) {
		t.Fatalf("radii[256] = %v, want [16 16 16 16]", got)
	}
}

func TestHTMLBlockPoolIdleSpareReclaimedWhenNoLiveSlots(t *testing.T) {
	base := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	curNow := base
	readNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return curNow
	}
	setNow := func(tm time.Time) {
		nowMu.Lock()
		curNow = tm
		nowMu.Unlock()
	}

	// Sub-case 1: reclaimIfIdle retains spare before 60s and reclaims at 60s with len(slots) == 0.
	pool := NewHTMLBlockPool(nil, nil)
	pool.nowFn = readNow
	defer pool.Close()

	snapKey := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("keep-snap")), widthBucket: 640}
	pool.mu.Lock()
	pool.storeSnapshotLocked(snapKey, makeTestBitmap(4, 4), 0, 100)
	pool.spare = &htmlLiveSlot{lastUsedAt: base}
	pool.mu.Unlock()

	setNow(base.Add(30 * time.Second))
	pool.BeginFrame()
	pool.EndFrame()
	if st := pool.Stats(); !st.HasPrewarmedSpare || st.TotalDestroyed != 0 {
		t.Fatalf("spare should remain warm at 30s, got %+v", st)
	}
	pool.reclaimIfIdle()
	if st := pool.Stats(); !st.HasPrewarmedSpare || st.TotalDestroyed != 0 {
		t.Fatalf("reclaimIfIdle fired early at 30s must keep spare, got %+v", st)
	}

	setNow(base.Add(DefaultHTMLSpareIdleReclaimDelay))
	pool.reclaimIfIdle()
	if st := pool.Stats(); st.HasPrewarmedSpare || st.TotalDestroyed != 1 || st.CachedSnapshots != 1 {
		t.Fatalf("expected idle spare reclaimed at 60s while preserving snapshot, got %+v", st)
	}

	// Sub-case 2: EndFrame itself reclaims an already-expired spare when len(slots) == 0.
	pool.mu.Lock()
	pool.spare = &htmlLiveSlot{lastUsedAt: base}
	pool.mu.Unlock()
	pool.BeginFrame()
	pool.EndFrame()
	if st := pool.Stats(); st.HasPrewarmedSpare || st.TotalDestroyed != 2 {
		t.Fatalf("expected EndFrame to reclaim expired spare, got %+v", st)
	}
}

func TestHTMLBlockPoolActiveOverflowHashFrameScopedAndThemeSigCache(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil)
	defer pool.Close()

	huge := strings.Repeat("h", int(maxSingleCachedHTMLHashBytes)+64)
	want := sha256.Sum256([]byte(huge))

	pool.BeginFrame()
	pool.mu.Lock()
	got, ok := pool.contentHashLocked("huge-slot", huge)
	_, inMainCache := pool.hashCache["huge-slot"]
	activeCount := len(pool.activeOverflowHashes)
	pool.mu.Unlock()
	if !ok || got != want || inMainCache || activeCount != 1 {
		t.Fatalf("initial oversized hash unexpected: ok=%v match=%v inMainCache=%v active=%d", ok, got == want, inMainCache, activeCount)
	}
	pool.EndFrame()

	// Next frame re-renders the same string -> pointer fast-path hits with 0 allocations.
	pool.BeginFrame()
	allocs := testing.AllocsPerRun(50, func() {
		pool.mu.Lock()
		h, hit := pool.contentHashLocked("huge-slot", huge)
		pool.mu.Unlock()
		if !hit || h != want {
			t.Fatalf("active overflow hash hit failed")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on active >2 MiB overflow hash hit, got %v", allocs)
	}
	pool.EndFrame()

	// Subsequent frame no longer references huge-slot -> EndFrame drops backing string reference.
	pool.BeginFrame()
	pool.EndFrame()
	pool.mu.Lock()
	remaining := len(pool.activeOverflowHashes)
	pool.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected unseen active overflow hash pruned on EndFrame, got %d", remaining)
	}

	// Theme signature cache hits with 0 allocs and invalidates when any field changes.
	tok := HTMLThemeTokens{Dark: false, Bg: "#ffffff", PageBg: "#f5f9ff", Fg: "#111111", Accent: "#0066ff"}
	pool.mu.Lock()
	sig1 := pool.themeSignatureLocked(tok)
	pool.mu.Unlock()
	themeAllocs := testing.AllocsPerRun(50, func() {
		pool.mu.Lock()
		sig := pool.themeSignatureLocked(tok)
		pool.mu.Unlock()
		if sig != sig1 {
			t.Fatalf("themeSignatureLocked mismatch: %q != %q", sig, sig1)
		}
	})
	if themeAllocs != 0 {
		t.Fatalf("expected 0 allocs on cached themeSignatureLocked, got %v", themeAllocs)
	}
	tok.Accent = "#ff3366"
	pool.mu.Lock()
	sig2 := pool.themeSignatureLocked(tok)
	pool.mu.Unlock()
	if sig2 == sig1 {
		t.Fatalf("expected themeSignatureLocked to refresh when token changed, stayed %q", sig1)
	}
}

func TestScopedWindowInvalidationPredicates(t *testing.T) {
	if shouldWakeMainWindow(state.InvalidateQuickNote) {
		t.Fatal("main window must ignore InvalidateQuickNote")
	}
	for _, sc := range []state.InvalidateScope{
		state.InvalidateAll, state.InvalidateMain, state.InvalidateNote,
		state.InvalidateAppearance, state.InvalidateBitmap,
	} {
		if !shouldWakeMainWindow(sc) {
			t.Fatalf("main window should wake for scope %v", sc)
		}
	}

	if shouldWakeQuickNoteWindow(state.InvalidateMain, "") {
		t.Fatal("quick note window must ignore InvalidateMain")
	}
	if shouldWakeQuickNoteWindow(state.InvalidateNote, "note-other") {
		t.Fatal("quick note window must ignore targeted InvalidateNote")
	}
	for _, sc := range []state.InvalidateScope{
		state.InvalidateAll, state.InvalidateQuickNote,
		state.InvalidateAppearance, state.InvalidateBitmap,
	} {
		if !shouldWakeQuickNoteWindow(sc, "") {
			t.Fatalf("quick note window should wake for scope %v", sc)
		}
	}

	if !shouldWakePinnedNoteWindow("note-1", state.InvalidateNote, "note-1") {
		t.Fatal("pinned window must wake for its own noteID")
	}
	if !shouldWakePinnedNoteWindow("note-1", state.InvalidateNote, "") {
		t.Fatal("pinned window must wake for wildcard InvalidateNote")
	}
	if shouldWakePinnedNoteWindow("note-1", state.InvalidateNote, "note-2") {
		t.Fatal("pinned window must ignore another noteID")
	}
	if shouldWakePinnedNoteWindow("note-1", state.InvalidateMain, "") || shouldWakePinnedNoteWindow("note-1", state.InvalidateQuickNote, "") {
		t.Fatal("pinned window must ignore InvalidateMain and InvalidateQuickNote")
	}
	for _, sc := range []state.InvalidateScope{
		state.InvalidateAll, state.InvalidateAppearance, state.InvalidateBitmap,
	} {
		if !shouldWakePinnedNoteWindow("note-1", sc, "") {
			t.Fatalf("pinned window should wake for scope %v", sc)
		}
	}

	// Verify PinnedWindowManager subscribes via AddScopedInvalidateSource, unsubscribes on close,
	// and destroys live HTML pool slots on hide while keeping shared decoded snapshots intact.
	var (
		listener func(state.InvalidateScope, string)
		unsubbed atomic.Bool
	)
	shared := NewSharedHTMLPoolResources()
	defer shared.Close()
	snapKey := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("pinned-card")), widthBucket: 420}

	drv := &stubScopedPinnedDriver{}
	mgr := NewPinnedWindowManager(PinnedWindowManagerConfig{
		Driver:              drv,
		SharedHTMLResources: shared,
		AddScopedInvalidateSource: func(fn func(state.InvalidateScope, string)) func() {
			listener = fn
			return func() { unsubbed.Store(true) }
		},
	})
	mgr.PinNote("note-alpha")
	if listener == nil {
		t.Fatal("expected pinned manager to register scoped invalidation listener")
	}
	win := drv.win
	pool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		MaxLiveWebViews: DefaultSecondaryMaxLiveHTMLWebViews,
		SharedResources: shared,
	})
	pool.mu.Lock()
	pool.storeSnapshotLocked(snapKey, makeTestBitmap(4, 4), 1024, 120)
	pool.slots["w:note-alpha:b1"] = &htmlLiveSlot{slotKey: "w:note-alpha:b1"}
	pool.mu.Unlock()
	mgr.mu.Lock()
	mgr.windows["note-alpha"].htmlPool = pool
	mgr.mu.Unlock()

	before := win.invalidates.Load()
	listener(state.InvalidateMain, "")
	listener(state.InvalidateQuickNote, "")
	listener(state.InvalidateNote, "note-beta")
	if got := win.invalidates.Load(); got != before {
		t.Fatalf("expected unrelated scoped events ignored, invalidates went %d -> %d", before, got)
	}
	listener(state.InvalidateNote, "note-alpha")
	listener(state.InvalidateAppearance, "")
	listener(state.InvalidateBitmap, "")
	if got := win.invalidates.Load(); got != before+3 {
		t.Fatalf("expected 3 relevant scoped invalidations, got %d", got-before)
	}

	win.triggerHide()
	if st := pool.Stats(); st.LiveWebViews != 0 || st.CachedSnapshots != 1 {
		t.Fatalf("expected hide to destroy live WebViews while keeping shared snapshot, got %+v", st)
	}

	mgr.CloseNote("note-alpha")
	if !unsubbed.Load() {
		t.Fatal("expected scoped invalidation listener unsubscribed on close")
	}
	if cnt, _ := shared.snapshotStats(); cnt != 1 {
		t.Fatalf("expected shared snapshot retained after pinned window closed, got %d", cnt)
	}
}

type stubScopedPinnedDriver struct {
	win *stubScopedPinnedWindow
}

func (d *stubScopedPinnedDriver) NewWindow(_ mygo.WindowOptions) PinnedWindow {
	d.win = &stubScopedPinnedWindow{}
	return d.win
}

func (d *stubScopedPinnedDriver) WorkArea() mygo.Rectangle {
	return mygo.Rectangle{Width: 1280, Height: 800}
}

type stubScopedPinnedWindow struct {
	mu          sync.Mutex
	alwaysOnTop bool
	destroyed   atomic.Bool
	invalidates atomic.Int64
	onHide      []func()
	onClose     []func(*mygo.CloseEvent)
	onClosed    []func()
}

func (w *stubScopedPinnedWindow) Show()                    {}
func (w *stubScopedPinnedWindow) Focus()                   {}
func (w *stubScopedPinnedWindow) Invalidate()              { w.invalidates.Add(1) }
func (w *stubScopedPinnedWindow) IsDestroyed() bool        { return w.destroyed.Load() }
func (w *stubScopedPinnedWindow) SetAlwaysOnTop(v bool)    { w.alwaysOnTop = v }
func (w *stubScopedPinnedWindow) IsAlwaysOnTop() bool      { return w.alwaysOnTop }
func (w *stubScopedPinnedWindow) SetTitle(string)          {}
func (w *stubScopedPinnedWindow) SetIcon([]byte) error     { return nil }
func (w *stubScopedPinnedWindow) OnHide(fn func()) func() {
	w.mu.Lock()
	w.onHide = append(w.onHide, fn)
	w.mu.Unlock()
	return func() {}
}
func (w *stubScopedPinnedWindow) OnClose(fn func(*mygo.CloseEvent)) func() {
	w.mu.Lock()
	w.onClose = append(w.onClose, fn)
	w.mu.Unlock()
	return func() {}
}
func (w *stubScopedPinnedWindow) OnClosed(fn func()) func() {
	w.mu.Lock()
	w.onClosed = append(w.onClosed, fn)
	w.mu.Unlock()
	return func() {}
}
func (w *stubScopedPinnedWindow) triggerHide() {
	w.mu.Lock()
	cbs := append([]func(){}, w.onHide...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}
func (w *stubScopedPinnedWindow) Close() {
	w.mu.Lock()
	closeCbs := append([]func(*mygo.CloseEvent){}, w.onClose...)
	closedCbs := append([]func(){}, w.onClosed...)
	w.mu.Unlock()
	for _, fn := range closeCbs {
		fn(&mygo.CloseEvent{})
	}
	w.destroyed.Store(true)
	for _, fn := range closedCbs {
		fn()
	}
}

func TestVaultAssetHandlerHeadMetadataAndRangeStreaming(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()
	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	blobSvc := blob.NewService(dbStore, localStore, 10<<20, filepath.Join(dir, "thumbs"), 32)

	payload := []byte("0123456789abcdef-streaming-vault-asset")
	uploaded, err := blobSvc.Upload(ctx, "application/octet-stream", bytes.NewReader(payload), nil, nil)
	if err != nil {
		t.Fatalf("blobSvc.Upload: %v", err)
	}
	handler := NewVaultAssetHandler(func() *blob.Service { return blobSvc })
	rawURL := "mote-asset://" + uploaded.SHA256

	// 1. Metadata-only HEAD returns 200, empty body, and exact Content-Length.
	headReq := httptest.NewRequest(http.MethodHead, rawURL, nil)
	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", headRec.Code)
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("HEAD body len = %d, want 0", headRec.Body.Len())
	}
	if got, want := headRec.Header().Get("Content-Length"), strconv.Itoa(len(payload)); got != want {
		t.Fatalf("HEAD Content-Length = %q, want %q", got, want)
	}
	if got := headRec.Header().Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("HEAD Accept-Ranges = %q, want bytes", got)
	}
	if got := headRec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("HEAD X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := headRec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'none'") {
		t.Fatalf("HEAD CSP = %q, want inert sandbox CSP", got)
	}

	// 2. GET with Range: bytes=0-3 returns 206 Partial Content with exact 4-byte slice.
	rangeReq := httptest.NewRequest(http.MethodGet, rawURL, nil)
	rangeReq.Header.Set("Range", "bytes=0-3")
	rangeRec := httptest.NewRecorder()
	handler.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("Range GET status = %d, want 206 (%s)", rangeRec.Code, rangeRec.Body.String())
	}
	if got := rangeRec.Body.String(); got != "0123" {
		t.Fatalf("Range GET body = %q, want %q", got, "0123")
	}
	wantCR := fmt.Sprintf("bytes 0-3/%d", len(payload))
	if got := rangeRec.Header().Get("Content-Range"); got != wantCR {
		t.Fatalf("Range GET Content-Range = %q, want %q", got, wantCR)
	}
	if got := rangeRec.Header().Get("Content-Length"); got != "4" {
		t.Fatalf("Range GET Content-Length = %q, want 4", got)
	}
	if got := rangeRec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'none'") {
		t.Fatalf("Range GET CSP = %q, want inert sandbox CSP", got)
	}

	// 3. Mid-stream byte range slice.
	midReq := httptest.NewRequest(http.MethodGet, rawURL, nil)
	midReq.Header.Set("Range", "bytes=10-15")
	midRec := httptest.NewRecorder()
	handler.ServeHTTP(midRec, midReq)
	if midRec.Code != http.StatusPartialContent || midRec.Body.String() != "abcdef" {
		t.Fatalf("mid Range GET = (%d, %q), want (206, %q)", midRec.Code, midRec.Body.String(), "abcdef")
	}

	// 4. Unsatisfiable byte range returns 416.
	badRangeReq := httptest.NewRequest(http.MethodGet, rawURL, nil)
	badRangeReq.Header.Set("Range", "bytes=99999-")
	badRangeRec := httptest.NewRecorder()
	handler.ServeHTTP(badRangeRec, badRangeReq)
	if badRangeRec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("unsatisfiable Range GET status = %d, want 416", badRangeRec.Code)
	}
}

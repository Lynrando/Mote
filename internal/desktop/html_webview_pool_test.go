package desktop

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestBuildSandboxedHTMLDocumentFragmentAndFullDoc(t *testing.T) {
	origSurface := theme.Surface()
	defer theme.SetSurface(origSurface)

	theme.SetSurface(theme.SurfaceGlass)
	lightTok := CurrentHTMLThemeTokens(false)
	darkGlassTok := CurrentHTMLThemeTokens(true)
	if lightTok.Bg != "#ffffff" {
		t.Fatalf("Glass light --mote-bg = %q, want #ffffff", lightTok.Bg)
	}
	if darkGlassTok.Bg != "#151a26" {
		t.Fatalf("Glass dark --mote-bg = %q, want #151a26", darkGlassTok.Bg)
	}
	theme.SetSurface("minimal")
	darkNormTok := CurrentHTMLThemeTokens(true)
	if darkNormTok.Bg != "#151a26" {
		t.Fatalf("normalized minimal dark --mote-bg = %q, want #151a26", darkNormTok.Bg)
	}
	theme.SetSurface(theme.SurfaceGlass)
	darkTok := darkGlassTok
	if lightTok.Fg == "" || lightTok.Fg == "#ffffff" {
		t.Fatalf("expected dark legible foreground in light theme, got %q", lightTok.Fg)
	}
	if darkTok.Fg == "" || darkTok.Fg == "#000000" {
		t.Fatalf("expected light legible foreground in dark theme, got %q", darkTok.Fg)
	}
	if lightTok.Fg == darkTok.Fg {
		t.Fatalf("expected distinct light/dark foreground tokens, both %q", lightTok.Fg)
	}
	if lightTok.Link == "" || darkTok.Link == "" || lightTok.Link == darkTok.Link {
		t.Fatalf("expected distinct light/dark --mote-link tokens, got light=%q dark=%q", lightTok.Link, darkTok.Link)
	}
	fallbackCSS := BuildHTMLThemeCSS(HTMLThemeTokens{Dark: true})
	if !strings.Contains(fallbackCSS, "--mote-bg: #151a26;") || !strings.Contains(fallbackCSS, "a { color: var(--mote-link, var(--mote-accent)); }") {
		t.Fatalf("fallback dark CSS did not resolve surface canvas bg / link rule:\n%s", fallbackCSS)
	}

	frag := `<div class="card"><h2>KPI</h2><p>42</p></div>`
	doc := BuildSandboxedHTMLDocument(frag, 7, lightTok)

	for _, want := range []string{
		`Content-Security-Policy`,
		`connect-src 'none'`,
		`frame-src 'none'`,
		`id="__mote_theme"`,
		`color-scheme: light`,
		`window.__moteGen=7;`,
		`<div id="__mote_root">`,
		frag,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("fragment doc missing %q:\n%s", want, doc)
		}
	}

	fullDoc := `<!DOCTYPE html><html><head><title>Report</title><style>.x{color:red}</style></head><body><main>Hello</main></body></html>`
	wrapped := BuildSandboxedHTMLDocument(fullDoc, 12, darkTok)
	for _, want := range []string{
		`color-scheme: dark`,
		`window.__moteGen=12;`,
		`<div id="__mote_root"><main>Hello</main></div>`,
		`<style>.x{color:red}</style>`,
	} {
		if !strings.Contains(wrapped, want) {
			t.Fatalf("full doc missing %q:\n%s", want, wrapped)
		}
	}
	// Mote's base theme style must appear BEFORE author's <style> so author rules win.
	if strings.Index(wrapped, `id="__mote_theme"`) > strings.Index(wrapped, `<style>.x{color:red}</style>`) {
		t.Fatalf("expected __mote_theme injected before author style:\n%s", wrapped)
	}
}

func TestParseHeightTitleAndSafeExternalURL(t *testing.T) {
	gen, h, ok := ParseHeightTitle("__mote_h:5:312.4")
	if !ok || gen != 5 || h != 313 {
		t.Fatalf("ParseHeightTitle = (%d, %v, %v), want (5, 313, true)", gen, h, ok)
	}
	// Clamp low and high extremes.
	_, hLow, ok := ParseHeightTitle("__mote_h:1:4")
	if !ok || hLow != htmlMinHeightDIP {
		t.Fatalf("expected min clamp %d, got %v (ok=%v)", htmlMinHeightDIP, hLow, ok)
	}
	_, hHigh, ok := ParseHeightTitle("__mote_h:1:99999")
	if !ok || hHigh != htmlMaxHeightDIP {
		t.Fatalf("expected max clamp %d, got %v (ok=%v)", htmlMaxHeightDIP, hHigh, ok)
	}
	if _, _, ok := ParseHeightTitle("Regular Page Title"); ok {
		t.Fatal("expected non-mote title rejected")
	}

	if !IsSafeExternalURL("https://example.com/docs") || !IsSafeExternalURL("http://example.com") {
		t.Fatal("expected http/https URLs allowed")
	}
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "data:text/html,hi", "about:blank", ""} {
		if IsSafeExternalURL(bad) {
			t.Fatalf("expected %q blocked", bad)
		}
	}
}

func TestHTMLBlockPoolZeroOverheadWhenUnused(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil)
	defer pool.Close()

	pool.BeginFrame()
	pool.EndFrame()

	st := pool.Stats()
	if st.LiveWebViews != 0 || st.TotalCreated != 0 || st.CachedSnapshots != 0 {
		t.Fatalf("expected zero allocations/webviews when unused, got %+v", st)
	}
}

func makeTestBitmap(w, h int) *ui.Bitmap {
	return ui.NewBitmap(image.NewNRGBA(image.Rect(0, 0, w, h)))
}

func TestHTMLBlockPoolOverflowHashCacheZeroAllocAndBounded(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		MaxCachedHashes: 4,
	})
	defer pool.Close()

	raw := `<div class="widget">` + strings.Repeat("<span>metric</span>", 64) + `</div>`
	want := sha256.Sum256([]byte(raw))

	pool.mu.Lock()
	got, ok := pool.contentHashLocked("overflow-1", raw)
	pool.mu.Unlock()
	if !ok || got != want {
		t.Fatalf("initial contentHashLocked = (%x, %v), want (%x, true)", got, ok, want)
	}

	// Unchanged overflow block (not in p.slots) must reuse cached digest with zero allocations.
	allocs := testing.AllocsPerRun(200, func() {
		pool.mu.Lock()
		h, hitOK := pool.contentHashLocked("overflow-1", raw)
		pool.mu.Unlock()
		if !hitOK || h != want {
			t.Fatalf("cached contentHashLocked mismatch: ok=%v", hitOK)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on cached overflow hash hit, got %v", allocs)
	}

	// Updating rawHTML for the same slot recomputes and updates in-place without growing map.
	updated := raw + "<p>v2</p>"
	wantUpdated := sha256.Sum256([]byte(updated))
	pool.mu.Lock()
	gotUpdated, ok := pool.contentHashLocked("overflow-1", updated)
	cacheLen := len(pool.hashCache)
	pool.mu.Unlock()
	if !ok || gotUpdated != wantUpdated || cacheLen != 1 {
		t.Fatalf("updated hash mismatch: ok=%v len=%d", ok, cacheLen)
	}

	// Fill up to MaxCachedHashes=4, touch overflow-1 to make it MRU, then insert 2 more slots.
	pool.mu.Lock()
	for i := 2; i <= 4; i++ {
		key := fmt.Sprintf("overflow-%d", i)
		if _, ok := pool.contentHashLocked(key, fmt.Sprintf("<div>%d</div>", i)); !ok {
			t.Fatalf("contentHashLocked(%s) failed", key)
		}
	}
	// Touch overflow-1 so overflow-2 and overflow-3 are the oldest entries.
	_, _ = pool.contentHashLocked("overflow-1", updated)
	_, _ = pool.contentHashLocked("overflow-5", "<div>5</div>")
	_, _ = pool.contentHashLocked("overflow-6", "<div>6</div>")
	if len(pool.hashCache) != 4 {
		pool.mu.Unlock()
		t.Fatalf("hashCache len = %d, want 4", len(pool.hashCache))
	}
	if _, kept := pool.hashCache["overflow-1"]; !kept {
		pool.mu.Unlock()
		t.Fatal("expected touched MRU slot overflow-1 retained in hashCache")
	}
	for _, evicted := range []string{"overflow-2", "overflow-3"} {
		if _, stillThere := pool.hashCache[evicted]; stillThere {
			pool.mu.Unlock()
			t.Fatalf("expected LRU slot %s evicted from hashCache", evicted)
		}
	}
	pool.mu.Unlock()

	pool.Close()
	pool.mu.Lock()
	afterClose := len(pool.hashCache)
	afterCloseBytes := pool.hashCacheBytes
	pool.mu.Unlock()
	if afterClose != 0 || afterCloseBytes != 0 {
		t.Fatalf("expected hashCache cleared on Close, got %d entries / %d bytes", afterClose, afterCloseBytes)
	}
}

func TestHTMLBlockPoolHashCacheByteCapAndOversizedRejection(t *testing.T) {
	if DefaultMaxCachedHTMLHashBytes != 16<<20 {
		t.Fatalf("DefaultMaxCachedHTMLHashBytes = %d, want %d", DefaultMaxCachedHTMLHashBytes, int64(16<<20))
	}
	if maxSingleCachedHTMLHashBytes != 2<<20 {
		t.Fatalf("maxSingleCachedHTMLHashBytes = %d, want %d", maxSingleCachedHTMLHashBytes, int64(2<<20))
	}

	// 100-byte total cap fits two 40-byte entries, evicting LRU on the third.
	pool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		MaxCachedHashes:    256,
		MaxCachedHashBytes: 100,
	})
	defer pool.Close()

	s40a := strings.Repeat("a", 40)
	s40b := strings.Repeat("b", 40)
	s40c := strings.Repeat("c", 40)
	s70 := strings.Repeat("d", 70)
	s120 := strings.Repeat("e", 120)

	pool.mu.Lock()
	_, _ = pool.contentHashLocked("slot-a", s40a)
	_, _ = pool.contentHashLocked("slot-b", s40b)
	if len(pool.hashCache) != 2 || pool.hashCacheBytes != 80 {
		pool.mu.Unlock()
		t.Fatalf("after 2 inserts: len=%d bytes=%d, want 2 / 80", len(pool.hashCache), pool.hashCacheBytes)
	}
	// Touch slot-a so slot-b is strictly LRU.
	_, _ = pool.contentHashLocked("slot-a", s40a)
	_, _ = pool.contentHashLocked("slot-c", s40c)
	_, hasA := pool.hashCache["slot-a"]
	_, hasB := pool.hashCache["slot-b"]
	_, hasC := pool.hashCache["slot-c"]
	bytesAfterEvict := pool.hashCacheBytes
	pool.mu.Unlock()
	if !hasA || hasB || !hasC || bytesAfterEvict != 80 {
		t.Fatalf("cumulative byte eviction failed: a=%v b=%v c=%v bytes=%d", hasA, hasB, hasC, bytesAfterEvict)
	}

	// Updating slot-c in place to 70 bytes evicts slot-a (40+70 > 100).
	pool.mu.Lock()
	_, _ = pool.contentHashLocked("slot-c", s70)
	_, hasA = pool.hashCache["slot-a"]
	_, hasC = pool.hashCache["slot-c"]
	bytesAfterGrow := pool.hashCacheBytes
	pool.mu.Unlock()
	if hasA || !hasC || bytesAfterGrow != 70 {
		t.Fatalf("in-place resize eviction failed: a=%v c=%v bytes=%d", hasA, hasC, bytesAfterGrow)
	}

	// Single entry exceeding MaxCachedHashBytes is still hashed correctly, rejected from cache,
	// and does NOT evict existing slot-c.
	want120 := sha256.Sum256([]byte(s120))
	pool.mu.Lock()
	got120, ok := pool.contentHashLocked("slot-over", s120)
	_, hasC = pool.hashCache["slot-c"]
	_, hasOver := pool.hashCache["slot-over"]
	bytesAfterOver := pool.hashCacheBytes
	pool.mu.Unlock()
	if !ok || got120 != want120 || !hasC || hasOver || bytesAfterOver != 70 {
		t.Fatalf("oversized budget rejection failed: ok=%v hasC=%v hasOver=%v bytes=%d", ok, hasC, hasOver, bytesAfterOver)
	}

	// Replacing an existing slot with an oversized entry removes its stale cached entry cleanly.
	pool.mu.Lock()
	_, ok = pool.contentHashLocked("slot-c", s120)
	lenAfterReplace := len(pool.hashCache)
	bytesAfterReplace := pool.hashCacheBytes
	pool.mu.Unlock()
	if !ok || lenAfterReplace != 0 || bytesAfterReplace != 0 {
		t.Fatalf("oversized replacement should drop stale slot: ok=%v len=%d bytes=%d", ok, lenAfterReplace, bytesAfterReplace)
	}

	// Default 16 MiB pool rejects single entries larger than maxSingleCachedHTMLHashBytes (2 MiB)
	// without evicting smaller entries.
	defPool := NewHTMLBlockPool(nil, nil)
	huge := strings.Repeat("x", int(maxSingleCachedHTMLHashBytes)+1)
	defPool.mu.Lock()
	_, _ = defPool.contentHashLocked("small", "<div>ok</div>")
	gotHuge, ok := defPool.contentHashLocked("huge", huge)
	_, hasSmall := defPool.hashCache["small"]
	_, hasHuge := defPool.hashCache["huge"]
	defBytes := defPool.hashCacheBytes
	defPool.mu.Unlock()
	if !ok || gotHuge != sha256.Sum256([]byte(huge)) || !hasSmall || hasHuge || defBytes != int64(len("<div>ok</div>")) {
		t.Fatalf("2 MiB single-entry cap failed: ok=%v hasSmall=%v hasHuge=%v bytes=%d", ok, hasSmall, hasHuge, defBytes)
	}

	defPool.Close()
	defPool.mu.Lock()
	closedLen := len(defPool.hashCache)
	closedBytes := defPool.hashCacheBytes
	defPool.mu.Unlock()
	if closedLen != 0 || closedBytes != 0 {
		t.Fatalf("Close did not reset hashCacheBytes: len=%d bytes=%d", closedLen, closedBytes)
	}
}

func TestHTMLBlockPoolSnapshotByteCapAndLRUEviction(t *testing.T) {
	if DefaultMaxCachedHTMLSnapshots != 24 {
		t.Fatalf("DefaultMaxCachedHTMLSnapshots = %d, want 24", DefaultMaxCachedHTMLSnapshots)
	}
	if DefaultMaxCachedHTMLSnapshotBytes != 128<<20 {
		t.Fatalf("DefaultMaxCachedHTMLSnapshotBytes = %d, want %d", DefaultMaxCachedHTMLSnapshotBytes, int64(128<<20))
	}

	// 10x10 RGBA = 400 bytes per snapshot; budget 1000 bytes fits at most 2 snapshots.
	pool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		MaxCachedSnapshots:     24,
		MaxCachedSnapshotBytes: 1000,
	})
	defer pool.Close()

	k1 := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("a")), widthBucket: 640}
	k2 := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("b")), widthBucket: 640}
	k3 := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("c")), widthBucket: 640}
	k4 := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("d")), widthBucket: 640}

	pool.mu.Lock()
	if !pool.storeSnapshotLocked(k1, makeTestBitmap(10, 10), 0, 120) {
		pool.mu.Unlock()
		t.Fatal("expected k1 stored")
	}
	if !pool.storeSnapshotLocked(k2, makeTestBitmap(10, 10), 0, 120) {
		pool.mu.Unlock()
		t.Fatal("expected k2 stored")
	}
	// Touch k1 so k2 is strictly LRU.
	pool.snapSeq++
	pool.snapshots[k1].lastUsed = pool.snapSeq

	if !pool.storeSnapshotLocked(k3, makeTestBitmap(10, 10), 0, 120) {
		pool.mu.Unlock()
		t.Fatal("expected k3 stored")
	}
	_, hasK1 := pool.snapshots[k1]
	_, hasK2 := pool.snapshots[k2]
	_, hasK3 := pool.snapshots[k3]
	pool.mu.Unlock()

	if !hasK1 || hasK2 || !hasK3 {
		t.Fatalf("unexpected LRU retention: k1=%v k2=%v k3=%v, want true/false/true", hasK1, hasK2, hasK3)
	}
	st := pool.Stats()
	if st.CachedSnapshots != 2 || st.SnapshotBytes != 800 {
		t.Fatalf("Stats = (count=%d bytes=%d), want (2, 800)", st.CachedSnapshots, st.SnapshotBytes)
	}

	// Replacing k3 with 20x10 (800 bytes) evicts k1 (400 bytes) to stay <= 1000 bytes.
	pool.mu.Lock()
	if !pool.storeSnapshotLocked(k3, makeTestBitmap(20, 10), 0, 200) {
		pool.mu.Unlock()
		t.Fatal("expected resized k3 stored")
	}
	pool.mu.Unlock()
	st = pool.Stats()
	if st.CachedSnapshots != 1 || st.SnapshotBytes != 800 {
		t.Fatalf("Stats after resize = (count=%d bytes=%d), want (1, 800)", st.CachedSnapshots, st.SnapshotBytes)
	}

	// Oversized single snapshot (20x20 = 1600 > 1000) is rejected without evicting existing k3.
	pool.mu.Lock()
	stored := pool.storeSnapshotLocked(k4, makeTestBitmap(20, 20), 0, 400)
	pool.mu.Unlock()
	if stored {
		t.Fatal("expected oversized snapshot k4 rejected")
	}
	st = pool.Stats()
	if st.CachedSnapshots != 1 || st.SnapshotBytes != 800 {
		t.Fatalf("Stats after oversized reject = (count=%d bytes=%d), want (1, 800)", st.CachedSnapshots, st.SnapshotBytes)
	}

	// Replacing an existing key with an oversized snapshot drops the stale cached bitmap cleanly.
	pool.mu.Lock()
	stored = pool.storeSnapshotLocked(k3, makeTestBitmap(20, 20), 0, 400)
	pool.mu.Unlock()
	if stored {
		t.Fatal("expected oversized replacement for k3 rejected")
	}
	st = pool.Stats()
	if st.CachedSnapshots != 0 || st.SnapshotBytes != 0 {
		t.Fatalf("Stats after oversized replacement = (count=%d bytes=%d), want (0, 0)", st.CachedSnapshots, st.SnapshotBytes)
	}

	// Verify count cap still applies when total bytes are well under byte budget.
	countPool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		MaxCachedSnapshots:     2,
		MaxCachedSnapshotBytes: 1 << 20,
	})
	defer countPool.Close()
	countPool.mu.Lock()
	countPool.storeSnapshotLocked(k1, makeTestBitmap(4, 4), 0, 80)
	countPool.storeSnapshotLocked(k2, makeTestBitmap(4, 4), 0, 80)
	countPool.storeSnapshotLocked(k3, makeTestBitmap(4, 4), 0, 80)
	_, cHasK1 := countPool.snapshots[k1]
	countPool.mu.Unlock()
	if cHasK1 || countPool.Stats().CachedSnapshots != 2 || countPool.Stats().SnapshotBytes != 128 {
		t.Fatalf("count cap failed: hasK1=%v stats=%+v", cHasK1, countPool.Stats())
	}
}

func TestHTMLBlockPoolReclaimIfIdlePreservesSnapshots(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		IdleReclaimDelay: 10 * time.Millisecond,
	})

	raw := "<div>reclaim test</div>"
	sum := sha256.Sum256([]byte(raw))
	hKey := htmlHeightKey{htmlHash: sum, widthBucket: 736}
	sKeyLight := htmlSnapshotKey{htmlHash: sum, widthBucket: 736, dark: false}
	sKeyDark := htmlSnapshotKey{htmlHash: sum, widthBucket: 736, dark: true}

	pool.mu.Lock()
	pool.heights[hKey] = 180
	pool.storeSnapshotLocked(sKeyLight, makeTestBitmap(8, 8), 0, 180)
	pool.storeSnapshotLocked(sKeyDark, makeTestBitmap(8, 8), 0, 180)
	pool.slots["slot-a"] = &htmlLiveSlot{
		slotKey:     "slot-a",
		lastRawHTML: raw,
		htmlHash:    sum,
		widthBucket: 736,
	}
	pool.mu.Unlock()

	pool.BeginFrame() // 0 htmlBlocks rendered in this frame
	pool.reclaimIfIdle()

	st := pool.Stats()
	if st.LiveWebViews != 0 || st.TotalDestroyed != 1 {
		t.Fatalf("expected live slot reclaimed, got live=%d destroyed=%d", st.LiveWebViews, st.TotalDestroyed)
	}
	if st.CachedSnapshots != 2 || st.SnapshotBytes != 512 {
		t.Fatalf("expected bounded snapshots preserved across reclaimIfIdle, got count=%d bytes=%d", st.CachedSnapshots, st.SnapshotBytes)
	}
	if st.CachedHeights != 1 {
		t.Fatalf("expected height cache preserved across reclaimIfIdle, got %d", st.CachedHeights)
	}
	pool.mu.Lock()
	_, hashWarm := pool.hashCache["slot-a"]
	// Re-insert a slot before Close to ensure Close does not repopulate hashCache via DestroyAllLive.
	pool.slots["slot-b"] = &htmlLiveSlot{
		slotKey:     "slot-b",
		lastRawHTML: "<div>close</div>",
		htmlHash:    sha256.Sum256([]byte("<div>close</div>")),
	}
	pool.mu.Unlock()
	if !hashWarm {
		t.Fatal("expected reclaimed live slot hash retained in hashCache")
	}

	pool.Close()
	st = pool.Stats()
	pool.mu.Lock()
	hashLen := len(pool.hashCache)
	pool.mu.Unlock()
	if st.LiveWebViews != 0 || st.CachedSnapshots != 0 || st.SnapshotBytes != 0 || st.CachedHeights != 0 || hashLen != 0 {
		t.Fatalf("expected Close to clear all caches, got stats=%+v hashLen=%d", st, hashLen)
	}
}

func TestHTMLBlockPoolScheduleSnapshotSkipsFreshSnapshot(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil)
	defer pool.Close()

	sum := sha256.Sum256([]byte("<div>chart</div>"))
	hKey := htmlHeightKey{htmlHash: sum, widthBucket: 640}
	sKeyLight := htmlSnapshotKey{htmlHash: sum, widthBucket: 640, dark: false}
	sKeyDark := htmlSnapshotKey{htmlHash: sum, widthBucket: 640, dark: true}

	// Non-nil placeholder WebView; every armed timer is stopped synchronously before firing.
	sl := &htmlLiveSlot{
		slotKey:     "slot-chart",
		wv:          new(mygo.WebView),
		htmlHash:    sum,
		widthBucket: 640,
		dark:        false,
		gen:         1,
	}
	stopTimer := func() {
		if sl.captureTimer != nil {
			sl.captureTimer.Stop()
			sl.captureTimer = nil
		}
	}
	defer func() {
		pool.mu.Lock()
		stopTimer()
		pool.mu.Unlock()
	}()

	pool.mu.Lock()
	defer pool.mu.Unlock()

	pool.heights[hKey] = 240

	// 1. No cached snapshot yet -> must schedule capture.
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer == nil {
		t.Fatal("expected snapshot timer armed when no cached snapshot exists")
	}

	// 2. Once an up-to-date snapshot exists, scheduling again stops any pending timer and skips capture.
	pool.storeSnapshotLocked(sKeyLight, makeTestBitmap(16, 12), 0, 240)
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer != nil {
		t.Fatal("expected pending snapshot timer cancelled and skipped when fresh snapshot matches height")
	}

	// 3. Sub-pixel height jitter (< 1 DIP) still reuses cached snapshot.
	pool.heights[hKey] = 240.4
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer != nil {
		t.Fatal("expected sub-1pt height jitter to skip redundant capture")
	}

	// 4. Meaningful height change (>= 1 DIP) must schedule a fresh capture.
	pool.heights[hKey] = 360
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer == nil {
		t.Fatal("expected height change to schedule fresh snapshot capture")
	}
	stopTimer()

	// 5. Update cached snapshot to 360 -> skipped again.
	pool.storeSnapshotLocked(sKeyLight, makeTestBitmap(16, 18), 0, 360)
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer != nil {
		t.Fatal("expected matching updated snapshot height to skip capture")
	}

	// 6. Switching to dark mode without a dark snapshot schedules capture; once cached, both themes skip.
	sl.dark = true
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer == nil {
		t.Fatal("expected dark-mode miss to schedule snapshot capture")
	}
	stopTimer()
	pool.storeSnapshotLocked(sKeyDark, makeTestBitmap(16, 18), 0, 360)
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer != nil {
		t.Fatal("expected cached dark snapshot to skip capture")
	}
	sl.dark = false
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer != nil {
		t.Fatal("expected switching back to cached light snapshot to skip capture")
	}

	// 7. Width bucket change must schedule a new capture.
	sl.widthBucket = 800
	pool.heights[htmlHeightKey{htmlHash: sum, widthBucket: 800}] = 360
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer == nil {
		t.Fatal("expected width bucket change to schedule snapshot capture")
	}
	stopTimer()

	// 8. Surface preset change (Glass <-> Minimal) must isolate snapshots and schedule capture.
	sl.widthBucket = 640
	sl.dark = false
	sl.surface = theme.SurfaceGlass
	sKeyGlass := htmlSnapshotKey{htmlHash: sum, widthBucket: 640, dark: false, surface: theme.SurfaceGlass}
	pool.storeSnapshotLocked(sKeyGlass, makeTestBitmap(16, 18), 0, 360)
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer != nil {
		t.Fatal("expected cached Glass snapshot to skip capture")
	}
	sl.surface = theme.SurfacePreset("legacy")
	pool.scheduleSnapshotLocked(sl)
	if sl.captureTimer == nil {
		t.Fatal("expected switching surface without cached snapshot to schedule capture")
	}
	stopTimer()
}

func TestHTMLThemePageBgAndLowSpecificityCanvasReset(t *testing.T) {
	origSurface := theme.Surface()
	defer theme.SetSurface(origSurface)

	cases := []struct {
		name       string
		surface    theme.SurfacePreset
		dark       bool
		wantBg     string
		wantPageBg string
		wantCard   string
	}{
		{"glass-light", theme.SurfaceGlass, false, "#ffffff", "#f1f7fd", "rgba(255, 255, 255, 0.922)"},
		{"glass-dark", theme.SurfaceGlass, true, "#151a26", "#0c1221", "rgba(30, 38, 56, 0.859)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			theme.SetSurface(tc.surface)
			tok := CurrentHTMLThemeTokens(tc.dark)
			if tok.Bg != tc.wantBg {
				t.Fatalf("Bg = %q, want %q", tok.Bg, tc.wantBg)
			}
			if tok.PageBg != tc.wantPageBg {
				t.Fatalf("PageBg = %q, want %q", tok.PageBg, tc.wantPageBg)
			}
			if tok.Card != tc.wantCard {
				t.Fatalf("Card = %q, want %q", tok.Card, tc.wantCard)
			}
			css := BuildHTMLThemeCSS(tok)
			if !strings.Contains(css, "--mote-page-bg: "+tc.wantPageBg+";") {
				t.Fatalf("missing --mote-page-bg in CSS:\n%s", css)
			}
			if !strings.Contains(css, ":where(html) {\n  background: var(--mote-page-bg, var(--mote-bg));\n}") {
				t.Fatalf("missing low-specificity :where(html) page backdrop rule:\n%s", css)
			}
			if !strings.Contains(css, ":where(body) {\n  background: transparent;\n}") {
				t.Fatalf("missing low-specificity :where(body) transparent rule:\n%s", css)
			}
		})
	}

	// Partial token callers (with Fg set, PageBg omitted) still resolve PageBg cleanly.
	theme.SetSurface(theme.SurfaceGlass)
	partialCSS := BuildHTMLThemeCSS(HTMLThemeTokens{Dark: false, Fg: "#111111"})
	if !strings.Contains(partialCSS, "--mote-page-bg: #f1f7fd;") {
		t.Fatalf("expected partial token CSS to resolve Glass light --mote-page-bg, got:\n%s", partialCSS)
	}
}

func TestParseLayoutTitleAndBackwardCompat(t *testing.T) {
	// Legacy height-only format yields zero radii.
	gen, h, radii, ok := ParseLayoutTitle("__mote_h:4:240.2")
	if !ok || gen != 4 || h != 241 || radii != ([4]float32{}) {
		t.Fatalf("legacy ParseLayoutTitle = (%d, %v, %v, %v)", gen, h, radii, ok)
	}

	// Extended format with uniform and asymmetric radii.
	gen, h, radii, ok = ParseLayoutTitle("__mote_h:9:198:12,12,12,12")
	if !ok || gen != 9 || h != 198 || radii != ([4]float32{12, 12, 12, 12}) {
		t.Fatalf("uniform ParseLayoutTitle = (%d, %v, %v, %v)", gen, h, radii, ok)
	}
	gen2, h2, ok2 := ParseHeightTitle("__mote_h:9:198:12,12,12,12")
	if !ok2 || gen2 != 9 || h2 != 198 {
		t.Fatalf("ParseHeightTitle on extended title = (%d, %v, %v)", gen2, h2, ok2)
	}

	// Sub-0.5pt radii snap to 0; huge radii clamp to htmlMaxCornerRadiusDIP.
	_, _, radii, ok = ParseLayoutTitle("__mote_h:2:300:16.5,0.2,999,8")
	if !ok || radii != ([4]float32{16.5, 0, htmlMaxCornerRadiusDIP, 8}) {
		t.Fatalf("clamped ParseLayoutTitle radii = %v (ok=%v)", radii, ok)
	}

	// Malformed radii suffixes must be rejected cleanly.
	for _, bad := range []string{
		"__mote_h:2:300:12,12,12",
		"__mote_h:2:300:12,12,12,12,12",
		"__mote_h:2:300:-4,12,12,12",
		"__mote_h:2:300:NaN,12,12,12",
		"__mote_h:2:300:abc,12,12,12",
	} {
		if _, _, _, ok := ParseLayoutTitle(bad); ok {
			t.Fatalf("expected malformed title %q rejected", bad)
		}
	}
}

func TestSafeWebViewCornerRadiiPreservesCircularBorderArc(t *testing.T) {
	// Non-darwin platforms use exact circular corners (1:1).
	exact := safeWebViewCornerRadii([4]float32{8, 12, 16, 0.3}, false)
	if exact != ([4]float32{8, 12, 16, 0}) {
		t.Fatalf("non-darwin radii = %v, want [8 12 16 0]", exact)
	}

	// macOS Core Animation continuous corner SDF (mirrors mygo/internal/raster/corner.go).
	const contExtent = 1.528665
	contDist := func(r, u, v float64) float64 {
		e := contExtent * r
		ax, ay := math.Max(0, 1-u/e), math.Max(0, 1-v/e)
		l := math.Hypot(ax, ay)
		hi, lo := math.Max(ax, ay), math.Min(ax, ay)
		rho := 0.0
		if hi > 0 {
			rho = math.Min(lo/hi, 1)
		}
		p := (((-0.926054*rho+3.15601)*rho-3.64122)*rho+1.26803)*rho + 0.268531
		f1 := l + 1 - 1/(1-rho*rho*math.Min(l, 1)*p)
		return math.Min(math.Max(e-u, e-v), 0) + e*(f1-1)
	}

	for _, rCSS := range []float32{4, 8, 10, 12, 16, 20} {
		scaled := safeWebViewCornerRadii([4]float32{rCSS, rCSS, rCSS, rCSS}, true)[0]
		if scaled <= 0 || scaled >= rCSS {
			t.Fatalf("r=%v: unexpected darwin scaled radius %v", rCSS, scaled)
		}
		maxIntrusion := 0.0
		for i := 0; i <= 200; i++ {
			angle := (math.Pi / 2) * float64(i) / 200.0
			u := float64(rCSS) * (1 - math.Cos(angle))
			v := float64(rCSS) * (1 - math.Sin(angle))
			if d := contDist(float64(scaled), u, v); d > maxIntrusion {
				maxIntrusion = d
			}
		}
		// Keep intrusion well below 0.20pt so a 1pt CSS circular border stroke is never clipped.
		if maxIntrusion > 0.20 {
			t.Fatalf("r=%v (scaled=%v): continuous corner intrusion %.3fpt exceeds 0.20pt", rCSS, scaled, maxIntrusion)
		}
	}
}

func TestHTMLBlockPoolRadiiCachePreservedOnReclaimClearedOnClose(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil)
	sum := sha256.Sum256([]byte(`<div style="border-radius:12px">Card</div>`))
	hKey := htmlHeightKey{htmlHash: sum, widthBucket: 736}

	pool.mu.Lock()
	pool.radii[hKey] = [4]float32{12, 12, 12, 12}
	pool.slots["slot-r"] = &htmlLiveSlot{
		slotKey:     "slot-r",
		htmlHash:    sum,
		widthBucket: 736,
	}
	pool.mu.Unlock()

	pool.BeginFrame()
	pool.reclaimIfIdle()

	pool.mu.Lock()
	got, ok := pool.radii[hKey]
	pool.mu.Unlock()
	if !ok || got != ([4]float32{12, 12, 12, 12}) {
		t.Fatalf("expected radii preserved across idle reclaim, got (%v, %v)", got, ok)
	}

	pool.Close()
	pool.mu.Lock()
	afterClose := len(pool.radii)
	pool.mu.Unlock()
	if afterClose != 0 {
		t.Fatalf("expected radii cleared on Close, got %d entries", afterClose)
	}
}

func TestHTMLBlockPoolDefaultsDeferredStaggerAndSameHashAdopt(t *testing.T) {
	if DefaultMaxLiveHTMLWebViews != 6 {
		t.Fatalf("DefaultMaxLiveHTMLWebViews = %d, want 6", DefaultMaxLiveHTMLWebViews)
	}
	if DefaultHTMLIdleReclaimDelay != 45*time.Second {
		t.Fatalf("DefaultHTMLIdleReclaimDelay = %v, want 45s", DefaultHTMLIdleReclaimDelay)
	}
	if DefaultMaxNewHTMLWebViewsPerFrame != 2 {
		t.Fatalf("DefaultMaxNewHTMLWebViewsPerFrame = %d, want 2", DefaultMaxNewHTMLWebViewsPerFrame)
	}
	if DefaultHTMLSnapshotDelay != 600*time.Millisecond {
		t.Fatalf("DefaultHTMLSnapshotDelay = %v, want 600ms", DefaultHTMLSnapshotDelay)
	}
	if htmlWebViewWarmDelay != 4*time.Millisecond {
		t.Fatalf("htmlWebViewWarmDelay = %v, want 4ms", htmlWebViewWarmDelay)
	}

	pool := NewHTMLBlockPool(nil, nil)
	defer pool.Close()

	func() {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		// Frame 1: all cold slots defer so note-open Frame 1 paints instantaneously.
		for _, k := range []string{"main:n1:b1", "main:n1:b2", "main:n1:b3"} {
			if !pool.shouldDeferNewWebViewLocked(k, 1) {
				t.Fatalf("expected cold slot %s deferred on first seen frame", k)
			}
		}
		// Frame 2: b1 & b2 may allocate (2-per-frame budget), b3 stays deferred until Frame 3.
		pool.frameNewWebViews = 0
		if pool.shouldDeferNewWebViewLocked("main:n1:b1", 2) {
			t.Fatal("expected previously seen slot b1 allowed on frame 2")
		}
		pool.frameNewWebViews++
		if pool.shouldDeferNewWebViewLocked("main:n1:b2", 2) {
			t.Fatal("expected previously seen slot b2 allowed on frame 2 within 2-per-frame budget")
		}
		pool.frameNewWebViews++
		if !pool.shouldDeferNewWebViewLocked("main:n1:b3", 2) {
			t.Fatal("expected slot b3 deferred after hitting per-frame WebView creation budget")
		}
		// Frame 3: b3 allowed once budget resets.
		pool.frameNewWebViews = 0
		if pool.shouldDeferNewWebViewLocked("main:n1:b3", 3) {
			t.Fatal("expected slot b3 allowed on frame 3")
		}

		// Same-note, same-HTML warm slot adoption across rotated transient block IDs.
		wvPlaceholder := new(mygo.WebView)
		alwaysAlive := func(w *mygo.WebView) bool { return w != nil }
		hash := sha256.Sum256([]byte("<div>flowchart</div>"))
		pool.slots["main:n1:blk_old"] = &htmlLiveSlot{
			slotKey:   "main:n1:blk_old",
			wv:        wvPlaceholder,
			htmlHash:  hash,
			lastFrame: 2,
			ready:     true,
		}
		defer func() {
			delete(pool.slots, "main:n1:blk_old")
			delete(pool.slots, "main:n1:blk_new")
		}()
		// Different note must NOT steal n1's warm slot via same-hash adoption.
		if got := pool.adoptWarmSameHashSlotLocked("main:n2:blk_new", hash, 3, alwaysAlive); got != nil {
			t.Fatalf("expected cross-note adoption refused, got %+v", got)
		}
		// Lightbox slot must NOT steal inline slot.
		if got := pool.adoptWarmSameHashSlotLocked("main:n1:blk_old:lightbox", hash, 3, alwaysAlive); got != nil {
			t.Fatalf("expected lightbox adoption refused, got %+v", got)
		}
		// Same frame must NOT steal an already-rendered slot (e.g. duplicate HTML blocks on same page).
		if got := pool.adoptWarmSameHashSlotLocked("main:n1:blk_dup", hash, 2, alwaysAlive); got != nil {
			t.Fatalf("expected same-frame adoption refused, got %+v", got)
		}
		// Dead WebView must NOT be adopted.
		if got := pool.adoptWarmSameHashSlotLocked("main:n1:blk_new", hash, 3, func(*mygo.WebView) bool { return false }); got != nil {
			t.Fatalf("expected destroyed WebView adoption refused, got %+v", got)
		}
		// Same note, next frame, rotated blk ID -> instant in-place re-key with zero reload!
		adopted := pool.adoptWarmSameHashSlotLocked("main:n1:blk_new", hash, 3, alwaysAlive)
		if adopted == nil || adopted.wv != wvPlaceholder || adopted.slotKey != "main:n1:blk_new" || !adopted.ready {
			t.Fatalf("expected warm same-hash slot adopted in place, got %+v", adopted)
		}
		if _, oldExists := pool.slots["main:n1:blk_old"]; oldExists {
			t.Fatal("expected old slotKey removed after adoption")
		}
		if pool.totalRecycled != 1 {
			t.Fatalf("totalRecycled = %d, want 1", pool.totalRecycled)
		}
	}()

	syncPool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{SyncCreate: true})
	defer syncPool.Close()
	syncPool.mu.Lock()
	if syncPool.shouldDeferNewWebViewLocked("main:n1:b1", 1) {
		t.Fatal("expected SyncCreate=true never to defer")
	}
	syncPool.mu.Unlock()
}

func TestHTMLBlockPreloadJSGuardsZeroWidthAndReportsSync(t *testing.T) {
	checks := []string{
		"window.innerWidth < 16",
		"rootRect.width < 16",
		"window.addEventListener('resize', scheduleReport)",
		"reportHeight();",
	}
	for _, want := range checks {
		if !strings.Contains(htmlBlockPreloadJS, want) {
			t.Fatalf("htmlBlockPreloadJS missing %q", want)
		}
	}
}

func TestHTMLBlockPoolSnapshotClearsTimerOnEarlySkip(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil)
	defer pool.Close()

	sum := sha256.Sum256([]byte("<div>diagram</div>"))
	hKey := htmlHeightKey{htmlHash: sum, widthBucket: 736}
	sKey := htmlSnapshotKey{htmlHash: sum, widthBucket: 736, dark: false}

	// Nil wv simulates an already-released slot firing after timer triggers: captureTimer must be cleared.
	sl := &htmlLiveSlot{
		slotKey:      "main:n1:b1",
		htmlHash:     sum,
		widthBucket:  736,
		gen:          1,
		lastFrame:    1,
		measured:     false,
		captureSeq:   7,
		captureTimer: time.AfterFunc(time.Hour, func() {}),
	}
	defer sl.captureTimer.Stop()

	pool.frameGen = 2
	pool.captureSnapshotAsync(sl, nil, 1, 7, sKey, hKey)
	pool.mu.Lock()
	timerAfterNil := sl.captureTimer
	pool.mu.Unlock()
	if timerAfterNil != nil {
		t.Fatal("expected captureTimer cleared when captureSnapshotAsync exits early")
	}

	// Stale seq must NOT clear a newer timer.
	newer := time.AfterFunc(time.Hour, func() {})
	defer newer.Stop()
	pool.mu.Lock()
	sl.captureSeq = 8
	sl.captureTimer = newer
	pool.mu.Unlock()
	pool.captureSnapshotAsync(sl, nil, 1, 7, sKey, hKey)
	pool.mu.Lock()
	timerAfterStale := sl.captureTimer
	pool.mu.Unlock()
	if timerAfterStale != newer {
		t.Fatal("stale captureSnapshotAsync invocation must not clear a newer captureTimer")
	}
}

func TestHTMLBlockPoolSnapshotOnlyYieldsWebViewAndLightboxSkipsOverlayMask(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil, HTMLPoolConfig{
		IsGlassOverlayActive: func() bool { return true },
	})
	defer pool.Close()

	rawHTML := `<div class="diagram">Workflow Architecture</div>`
	slotKey := "ed1:note1:blk1"
	const width float32 = 740

	// Build a vivid teal 2x snapshot bitmap and seed it in memory for (slotKey, width, light).
	rgba := image.NewRGBA(image.Rect(0, 0, 120, 80))
	teal := color.RGBA{R: 16, G: 185, B: 129, A: 255}
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			rgba.SetRGBA(x, y, teal)
		}
	}
	bmp := ui.NewBitmap(rgba)

	hash := sha256.Sum256([]byte(htmlHashSource(rawHTML, canonicalHTMLState(""))))
	wBucket := widthToBucket(width)
	curSurface := theme.Surface()
	tok := CurrentHTMLThemeTokens(false)

	pool.mu.Lock()
	themeSig := pool.themeSignatureLocked(tok)
	scalePct := normalizeScalePct(0)
	sKey := htmlSnapshotKey{
		htmlHash:    hash,
		widthBucket: wBucket,
		dark:        false,
		surface:     curSurface,
		themeSig:    themeSig,
		scalePct:    scalePct,
	}
	hKey := htmlHeightKey{htmlHash: hash, widthBucket: wBucket}
	pool.setHeightLocked(hKey, 210)
	pool.storeSnapshotLocked(sKey, bmp, bitmapByteSize(bmp), 210)
	pool.mu.Unlock()

	var rendered bool
	var reportedH float32
	tt := ui.NewTesterWith(func(c *ui.Context) {
		pool.BeginFrame()
		defer pool.EndFrame()
		rendered, reportedH = contracts.CaptureHTMLBlockHeight(c, slotKey, func() bool {
			return contracts.WithHTMLBlockSnapshotOnly(c, slotKey, func() bool {
				return pool.RenderBlockWithState(c, slotKey, rawHTML, "", width, false, nil)
			})
		})
	}, 800, 300, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if !rendered {
		t.Fatal("expected snapshot-only RenderBlockWithState to succeed without mounting a native WebView")
	}
	if math.Abs(float64(reportedH-210)) > 0.5 {
		t.Fatalf("expected reported snapshot height 210, got %.1f", reportedH)
	}
	if stats := pool.Stats(); stats.TotalCreated != 0 || stats.LiveWebViews != 0 {
		t.Fatalf("expected snapshot-only mode to allocate 0 WebViews, got %+v", stats)
	}

	// Verify the rendered frame actually painted the teal snapshot pixels (not a blank/fallback box).
	img := tt.Image()
	cAtCenter := color.RGBAModel.Convert(img.At(400, 100)).(color.RGBA)
	if cAtCenter.G < 140 || cAtCenter.R > 60 {
		t.Fatalf("expected teal cached snapshot pixels at (400,100), got %+v", cAtCenter)
	}

	// Also verify nearest-width snapshot lookup works when width shifts slightly during resize.
	var renderedNear bool
	var nearH float32
	tt2 := ui.NewTesterWith(func(c *ui.Context) {
		pool.BeginFrame()
		defer pool.EndFrame()
		renderedNear, nearH = contracts.CaptureHTMLBlockHeight(c, slotKey, func() bool {
			return contracts.WithHTMLBlockSnapshotOnly(c, slotKey, func() bool {
				return pool.RenderBlockWithState(c, slotKey, rawHTML, "", width+96, false, nil)
			})
		})
	}, 900, 300, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt2.Frame()
	if !renderedNear {
		t.Fatal("expected nearest-width snapshot fallback to render cleanly")
	}
	if math.Abs(float64(nearH-210)) > 0.5 {
		t.Fatalf("expected nearest-width snapshot height 210, got %.1f", nearH)
	}
	cNear := color.RGBAModel.Convert(tt2.Image().At(450, 100)).(color.RGBA)
	if cNear.G < 140 || cNear.R > 60 {
		t.Fatalf("expected nearest-width teal snapshot pixels at (450,100), got %+v", cNear)
	}
}

func TestHTMLBlockPoolLookupSnapshotBitmapMemoryAndDiskDecode(t *testing.T) {
	rawHTML := `<div class="flow">Workflow Pipeline</div>`
	stateJSON := `{"step":2}`
	wantHash := sha256.Sum256([]byte(htmlHashSource(rawHTML, canonicalHTMLState(stateJSON))))
	if got := tiptap.HTMLBlockContentHash(rawHTML, stateJSON); got != wantHash {
		t.Fatalf("tiptap.HTMLBlockContentHash mismatch: got %x, want %x", got, wantHash)
	}
	if got := tiptap.HTMLBlockContentHash(rawHTML, ""); got != sha256.Sum256([]byte(rawHTML)) {
		t.Fatalf("stateless HTMLBlockContentHash mismatch: got %x", got)
	}

	dir := t.TempDir()
	invalidated := make(chan struct{}, 4)
	pool := NewHTMLBlockPool(nil, func() {
		select {
		case invalidated <- struct{}{}:
		default:
		}
	})
	defer pool.Close()

	// Seed a persisted PNG directly in the on-disk store (simulating cold launch before note open).
	store := newHTMLSnapshotDiskStore(dir)
	tok := CurrentHTMLThemeTokens(false)
	pool.mu.Lock()
	themeSig := pool.themeSignatureLocked(tok)
	pool.mu.Unlock()
	dKey := htmlSnapshotDiskKey{
		HTMLHash:    wantHash,
		WidthBucket: widthToBucket(740),
		Dark:        false,
		Surface:     theme.Surface(),
		ThemeSig:    themeSig,
		ScalePct:    200,
	}
	pngData := makeValidTestPNG(t, 64, 48, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	if err := store.Put(dKey, pngData, 160, [4]float32{8, 8, 8, 8}, "note-1", time.Now()); err != nil {
		t.Fatalf("store.Put: %v", err)
	}
	pool.mu.Lock()
	pool.diskStore = store
	pool.mu.Unlock()

	// First lookup misses RAM -> triggers async disk PNG decode and invalidates window.
	if bmp := pool.LookupSnapshotBitmap(wantHash, false); bmp != nil {
		t.Fatalf("expected nil on cold RAM miss before async disk decode, got %v", bmp)
	}
	select {
	case <-invalidated:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async disk snapshot decode invalidation")
	}

	// Second lookup returns the decoded 2x Retina bitmap with 0 WebViews created.
	bmp := pool.LookupSnapshotBitmap(wantHash, false)
	if bmp == nil {
		t.Fatal("expected decoded snapshot bitmap after async disk load")
	}
	if bw, bh := bmp.Size(); bw != 64 || bh != 48 {
		t.Fatalf("expected 64x48 decoded bitmap, got %dx%d", bw, bh)
	}
	// Dark theme must not reuse a Light snapshot.
	if darkBmp := pool.LookupSnapshotBitmap(wantHash, true); darkBmp != nil {
		t.Fatalf("expected dark lookup not to return light snapshot, got %v", darkBmp)
	}
	if stats := pool.Stats(); stats.TotalCreated != 0 || stats.LiveWebViews != 0 {
		t.Fatalf("expected 0 WebViews created by grid snapshot lookup, got %+v", stats)
	}
}

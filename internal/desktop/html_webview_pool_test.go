package desktop

import (
	"crypto/sha256"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/theme"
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
	if darkGlassTok.Bg != "#161a24" {
		t.Fatalf("Glass dark --mote-bg = %q, want #161a24", darkGlassTok.Bg)
	}
	theme.SetSurface(theme.SurfaceMinimal)
	darkMinTok := CurrentHTMLThemeTokens(true)
	if darkMinTok.Bg != "#19191b" {
		t.Fatalf("Minimal dark --mote-bg = %q, want #19191b", darkMinTok.Bg)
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
	if !strings.Contains(fallbackCSS, "--mote-bg: #161a24;") || !strings.Contains(fallbackCSS, "a { color: var(--mote-link, var(--mote-accent)); }") {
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
}

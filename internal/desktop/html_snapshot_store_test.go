package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/theme"
)

func makeValidTestPNG(t *testing.T, w, h int, col color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestResolveHTMLSnapshotCacheDirOutsideDataDirAndIsolated(t *testing.T) {
	baseCache := t.TempDir()
	t.Setenv("MOTE_HTML_CACHE_DIR", baseCache)

	if got := ResolveHTMLSnapshotCacheDir(""); got != "" {
		t.Fatalf("expected empty cache dir for empty dataDir, got %q", got)
	}
	wsA := filepath.Join(t.TempDir(), "vault-a")
	wsB := filepath.Join(t.TempDir(), "vault-b")
	dirA := ResolveHTMLSnapshotCacheDir(wsA)
	dirB := ResolveHTMLSnapshotCacheDir(wsB)
	if dirA == "" || dirB == "" {
		t.Fatalf("expected non-empty cache dirs: dirA=%q dirB=%q", dirA, dirB)
	}
	if dirA == dirB {
		t.Fatalf("expected distinct cache dirs per workspace, both %q", dirA)
	}
	if strings.HasPrefix(dirA, wsA) {
		t.Fatalf("cache dir %q must live outside synced dataDir %q", dirA, wsA)
	}
	if !strings.HasPrefix(dirA, baseCache) {
		t.Fatalf("cache dir %q should respect MOTE_HTML_CACHE_DIR %q", dirA, baseCache)
	}
}

func TestHTMLSnapshotDiskStoreRoundTripPermsAndOrphanCleanup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ws-cache")
	now := time.Unix(1_700_000_000, 0)
	pngData := makeValidTestPNG(t, 40, 24, color.RGBA{R: 32, G: 110, B: 220, A: 255})
	key := htmlSnapshotDiskKey{
		HTMLHash:    sha256.Sum256([]byte("<div>flowchart</div>")),
		WidthBucket: 736,
		Dark:        false,
		Surface:     theme.SurfaceGlass,
		ThemeSig:    htmlThemeSignature(CurrentHTMLThemeTokens(false)),
		ScalePct:    200,
	}
	radii := [4]float32{14, 14, 14, 14}

	s1 := newHTMLSnapshotDiskStore(dir)
	if err := s1.Put(key, pngData, 187, radii, "note-1", now); err != nil {
		t.Fatalf("Put: %v", err)
	}
	s1.Close()

	// Check owner-only permissions on POSIX.
	if runtime.GOOS != "windows" {
		dInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat cache dir: %v", err)
		}
		if perm := dInfo.Mode().Perm(); perm != 0o700 {
			t.Fatalf("cache dir perm = %o, want 0700", perm)
		}
		idxInfo, err := os.Stat(filepath.Join(dir, htmlDiskIndexFileName))
		if err != nil {
			t.Fatalf("stat index.json: %v", err)
		}
		if perm := idxInfo.Mode().Perm(); perm != 0o600 {
			t.Fatalf("index.json perm = %o, want 0600", perm)
		}
		pngInfo, err := os.Stat(filepath.Join(dir, key.id()+".png"))
		if err != nil {
			t.Fatalf("stat png: %v", err)
		}
		if perm := pngInfo.Mode().Perm(); perm != 0o600 {
			t.Fatalf("png perm = %o, want 0600", perm)
		}
	}

	// Plant orphan PNG and interrupted .tmp file -> Load must clean them up.
	orphanPNG := filepath.Join(dir, strings.Repeat("a", 40)+".png")
	orphanTmp := filepath.Join(dir, "index.json.tmp.999.1")
	_ = os.WriteFile(orphanPNG, []byte("orphan"), 0o600)
	_ = os.WriteFile(orphanTmp, []byte("partial"), 0o600)

	s2 := newHTMLSnapshotDiskStore(dir)
	defer s2.Close()
	heights, radiiMap, count := s2.Load(now.Add(time.Minute))
	if count != 1 {
		t.Fatalf("Load count = %d, want 1", count)
	}
	hk := htmlHeightKey{htmlHash: key.HTMLHash, widthBucket: 736}
	if heights[hk] != 187 {
		t.Fatalf("restored height = %.1f, want 187", heights[hk])
	}
	if radiiMap[hk] != radii {
		t.Fatalf("restored radii = %v, want %v", radiiMap[hk], radii)
	}
	if _, err := os.Stat(orphanPNG); !os.IsNotExist(err) {
		t.Fatalf("expected orphan PNG deleted, err=%v", err)
	}
	if _, err := os.Stat(orphanTmp); !os.IsNotExist(err) {
		t.Fatalf("expected orphan tmp deleted, err=%v", err)
	}

	entry, p, ok := s2.Lookup(key, now.Add(time.Minute))
	if !ok || entry.HeightDIP != 187 || entry.Radii != radii {
		t.Fatalf("Lookup failed: ok=%v entry=%+v", ok, entry)
	}
	gotBytes, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(gotBytes, pngData) {
		t.Fatalf("PNG bytes mismatch: err=%v len=%d", err, len(gotBytes))
	}
}

func TestHTMLSnapshotDiskStoreVersionMismatchCorruptAndPathTraversal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ver-cache")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	staleFile := filepath.Join(dir, strings.Repeat("b", 40)+".png")
	_ = os.WriteFile(staleFile, []byte("stale"), 0o600)
	wrongVer, _ := json.Marshal(htmlDiskIndexFile{Version: htmlDiskCacheVersion + 99})
	_ = os.WriteFile(filepath.Join(dir, htmlDiskIndexFileName), wrongVer, 0o600)

	s := newHTMLSnapshotDiskStore(dir)
	_, _, count := s.Load(time.Now())
	if count != 0 {
		t.Fatalf("expected 0 entries on version mismatch, got %d", count)
	}
	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Fatalf("expected stale file wiped on version mismatch")
	}
	s.Close()

	// Corrupt JSON index wipes cleanly.
	_ = os.WriteFile(staleFile, []byte("stale2"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, htmlDiskIndexFileName), []byte("{not-json"), 0o600)
	s2 := newHTMLSnapshotDiskStore(dir)
	_, _, count = s2.Load(time.Now())
	if count != 0 {
		t.Fatalf("expected 0 entries on corrupt index, got %d", count)
	}
	s2.Close()

	// Path-traversal filename in index is strictly rejected.
	if isSafeSnapshotFileName("../escape.png") || isSafeSnapshotFileName("short.png") || isSafeSnapshotFileName(strings.Repeat("G", 40)+".png") {
		t.Fatal("isSafeSnapshotFileName accepted unsafe filename")
	}
}

func TestHTMLSnapshotDiskStoreLRUCountByteCapAndTTL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "lru-cache")
	now := time.Unix(1_700_000_000, 0)
	smallPNG := makeValidTestPNG(t, 20, 20, color.RGBA{R: 10, G: 20, B: 30, A: 255})

	s := newHTMLSnapshotDiskStore(dir, htmlDiskStoreConfig{
		MaxEntries: 2,
		MaxBytes:   int64(len(smallPNG))*2 + 64,
		TTL:        24 * time.Hour,
	})
	defer s.Close()

	k1 := htmlSnapshotDiskKey{HTMLHash: sha256.Sum256([]byte("1")), WidthBucket: 640, ScalePct: 200}
	k2 := htmlSnapshotDiskKey{HTMLHash: sha256.Sum256([]byte("2")), WidthBucket: 640, ScalePct: 200}
	k3 := htmlSnapshotDiskKey{HTMLHash: sha256.Sum256([]byte("3")), WidthBucket: 640, ScalePct: 200}

	_ = s.Put(k1, smallPNG, 100, [4]float32{}, "n1", now)
	_ = s.Put(k2, smallPNG, 100, [4]float32{}, "n1", now.Add(2*time.Minute))
	// Touch k1 so k2 becomes the oldest.
	if _, _, ok := s.Lookup(k1, now.Add(5*time.Minute)); !ok {
		t.Fatal("expected k1 present")
	}
	_ = s.Put(k3, smallPNG, 100, [4]float32{}, "n1", now.Add(6*time.Minute))

	if _, _, ok := s.Lookup(k2, now.Add(6*time.Minute)); ok {
		t.Fatal("expected LRU k2 evicted")
	}
	if _, err := os.Stat(filepath.Join(dir, k2.id()+".png")); !os.IsNotExist(err) {
		t.Fatalf("expected evicted k2 PNG removed from disk")
	}
	if _, _, ok := s.Lookup(k1, now.Add(6*time.Minute)); !ok {
		t.Fatal("expected recently touched k1 retained")
	}
	// Oversized single entry must be ignored without evicting k1 or k3.
	huge := make([]byte, int(s.maxBytes)+1024)
	kHuge := htmlSnapshotDiskKey{HTMLHash: sha256.Sum256([]byte("huge")), WidthBucket: 640, ScalePct: 200}
	_ = s.Put(kHuge, huge, 100, [4]float32{}, "n1", now.Add(7*time.Minute))
	if cnt, _ := s.Stats(); cnt != 2 {
		t.Fatalf("expected oversized Put ignored preserving 2 entries, got %d", cnt)
	}
	// TTL expiration removes stale entry on Lookup.
	if _, _, ok := s.Lookup(k1, now.Add(48*time.Hour)); ok {
		t.Fatal("expected k1 expired past TTL")
	}
}

func TestHTMLSnapshotDiskStoreThemeSigScaleAndDynamicRefresh(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sig-cache")
	now := time.Unix(1_700_000_000, 0)
	pngData := makeValidTestPNG(t, 32, 32, color.RGBA{R: 50, G: 180, B: 90, A: 255})
	kBase := htmlSnapshotDiskKey{
		HTMLHash:    sha256.Sum256([]byte("<svg></svg>")),
		WidthBucket: 736,
		Dark:        false,
		Surface:     theme.SurfaceGlass,
		ThemeSig:    "sig-v1",
		ScalePct:    200,
	}
	s := newHTMLSnapshotDiskStore(dir)
	defer s.Close()
	_ = s.Put(kBase, pngData, 200, [4]float32{12, 12, 12, 12}, "n1", now)

	// Theme token change or DPI scale change misses cleanly.
	kNewTheme := kBase
	kNewTheme.ThemeSig = "sig-v2"
	if _, _, ok := s.Lookup(kNewTheme, now); ok {
		t.Fatal("expected ThemeSig change to invalidate snapshot key")
	}
	k1x := kBase
	k1x.ScalePct = 100
	if _, _, ok := s.Lookup(k1x, now); ok {
		t.Fatal("expected ScalePct change to invalidate snapshot key")
	}

	// Static HTML/SVG remains fresh beyond dynamic refresh window; dynamic refreshes after 10m.
	if !s.HasFresh(kBase, 200, [4]float32{12, 12, 12, 12}, false, now.Add(2*time.Hour)) {
		t.Fatal("expected static HTML snapshot to stay fresh after 2h")
	}
	if !s.HasFresh(kBase, 200, [4]float32{12, 12, 12, 12}, true, now.Add(5*time.Minute)) {
		t.Fatal("expected dynamic HTML snapshot fresh within 10m")
	}
	if s.HasFresh(kBase, 200, [4]float32{12, 12, 12, 12}, true, now.Add(15*time.Minute)) {
		t.Fatal("expected dynamic HTML snapshot stale after 10m")
	}
	if isDynamicHTMLContent(`<div><svg><rect rx="8"/></svg></div>`) {
		t.Fatal("pure inline SVG flagged as dynamic")
	}
	if !isDynamicHTMLContent(`<div><SCRIPT>Date.now()</SCRIPT></div>`) || !isDynamicHTMLContent(`<img src="https://example.com/a.png">`) {
		t.Fatal("script/https HTML should be flagged as dynamic")
	}
}

func TestHTMLSnapshotDiskStorePrivacyFailClosedAndReconcile(t *testing.T) {
	if got := SlotKeyNoteID("ed-1:note-abc:blk-9"); got != "note-abc" {
		t.Fatalf("SlotKeyNoteID = %q, want note-abc", got)
	}
	for _, bad := range []string{"ed-1:note-abc:blk-9:lightbox", "ed-1:note-abc:blk-9:history", "malformed", "ed-1::blk"} {
		if got := SlotKeyNoteID(bad); got != "" {
			t.Fatalf("SlotKeyNoteID(%q) = %q, want empty (ephemeral/invalid)", bad, got)
		}
	}

	dir := filepath.Join(t.TempDir(), "privacy-cache")
	now := time.Now()
	pngData := makeValidTestPNG(t, 24, 24, color.RGBA{R: 200, G: 40, B: 40, A: 255})
	s := newHTMLSnapshotDiskStore(dir)
	defer s.Close()

	kEmpty := htmlSnapshotDiskKey{HTMLHash: sha256.Sum256([]byte("secret")), WidthBucket: 640, ScalePct: 200}
	_ = s.Put(kEmpty, pngData, 120, [4]float32{}, "", now)
	if cnt, _ := s.Stats(); cnt != 0 {
		t.Fatalf("fail-closed Put allowed empty noteID: count=%d", cnt)
	}

	kVis := htmlSnapshotDiskKey{HTMLHash: sha256.Sum256([]byte("public")), WidthBucket: 640, ScalePct: 200}
	kHidden := htmlSnapshotDiskKey{HTMLHash: sha256.Sum256([]byte("now-hidden")), WidthBucket: 640, ScalePct: 200}
	kShared := htmlSnapshotDiskKey{HTMLHash: sha256.Sum256([]byte("shared-dup")), WidthBucket: 640, ScalePct: 200}
	_ = s.Put(kVis, pngData, 120, [4]float32{}, "note-public", now)
	_ = s.Put(kHidden, pngData, 140, [4]float32{}, "note-secret", now)
	_ = s.Put(kShared, pngData, 160, [4]float32{}, "note-public", now)
	_ = s.Put(kShared, pngData, 160, [4]float32{}, "note-secret", now)

	// Reconcile when note-secret is hidden/deleted: BOTH kHidden and kShared are purged to prevent leakage.
	removed := s.ReconcileVisibleNotes(map[string]struct{}{"note-public": {}})
	if removed != 2 {
		t.Fatalf("ReconcileVisibleNotes removed = %d, want 2", removed)
	}
	if _, err := os.Stat(filepath.Join(dir, kHidden.id()+".png")); !os.IsNotExist(err) {
		t.Fatal("expected hidden note PNG removed from disk")
	}
	if _, err := os.Stat(filepath.Join(dir, kShared.id()+".png")); !os.IsNotExist(err) {
		t.Fatal("expected shared-with-hidden PNG removed from disk")
	}
	if _, _, ok := s.Lookup(kVis, now); !ok {
		t.Fatal("expected visible note PNG retained")
	}
}

func TestHTMLBlockPoolAsyncDiskLoadSelfHealAndWorkspaceSwitch(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "ws-a")
	dirB := filepath.Join(t.TempDir(), "ws-b")
	now := time.Now()
	pngData := makeValidTestPNG(t, 48, 32, color.RGBA{R: 40, G: 120, B: 240, A: 255})
	hashValid := sha256.Sum256([]byte("<div>valid</div>"))
	hashCorrupt := sha256.Sum256([]byte("<div>corrupt</div>"))

	tok := CurrentHTMLThemeTokens(false)
	sig := htmlThemeSignature(tok)
	dValid := htmlSnapshotDiskKey{HTMLHash: hashValid, WidthBucket: 736, Dark: false, Surface: theme.SurfaceGlass, ThemeSig: sig, ScalePct: 200}
	dCorrupt := htmlSnapshotDiskKey{HTMLHash: hashCorrupt, WidthBucket: 736, Dark: false, Surface: theme.SurfaceGlass, ThemeSig: sig, ScalePct: 200}

	seed := newHTMLSnapshotDiskStore(dirA)
	if err := seed.Put(dValid, pngData, 212, [4]float32{10, 10, 10, 10}, "note-a", now); err != nil {
		t.Fatal(err)
	}
	if err := seed.Put(dCorrupt, pngData, 180, [4]float32{}, "note-a", now); err != nil {
		t.Fatal(err)
	}
	seed.Close()
	// Corrupt the second PNG on disk.
	if err := os.WriteFile(filepath.Join(dirA, dCorrupt.id()+".png"), []byte("corrupted-png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	var invCalls atomic.Int64
	loadedCh := make(chan int, 1)
	pool := NewHTMLBlockPool(nil, func() { invCalls.Add(1) }, HTMLPoolConfig{
		DiskCacheDir: dirA,
		OnDiskLoaded: func(count int) {
			select {
			case loadedCh <- count:
			default:
			}
		},
	})
	defer pool.Close()

	select {
	case n := <-loadedCh:
		if n != 2 {
			t.Fatalf("OnDiskLoaded count = %d, want 2", n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async disk index load")
	}

	// Verify height & radii were pre-seeded right after Load (before PNG decode).
	hkValid := htmlHeightKey{htmlHash: hashValid, widthBucket: 736}
	skValid := htmlSnapshotKey{htmlHash: hashValid, widthBucket: 736, dark: false, surface: theme.SurfaceGlass, themeSig: sig, scalePct: 200}
	skCorrupt := htmlSnapshotKey{htmlHash: hashCorrupt, widthBucket: 736, dark: false, surface: theme.SurfaceGlass, themeSig: sig, scalePct: 200}
	pool.mu.Lock()
	if pool.heights[hkValid] != 212 {
		pool.mu.Unlock()
		t.Fatalf("seeded height = %.1f, want 212", pool.heights[hkValid])
	}
	pool.maybeStartDiskSnapshotLoadLocked(skValid, hkValid)
	pool.maybeStartDiskSnapshotLoadLocked(skCorrupt, htmlHeightKey{htmlHash: hashCorrupt, widthBucket: 736})
	pool.mu.Unlock()

	// Wait for bounded background decode workers to finish.
	pool.diskWG.Wait()

	st := pool.Stats()
	if st.TotalDiskHits != 1 {
		t.Fatalf("TotalDiskHits = %d, want 1", st.TotalDiskHits)
	}
	if st.CachedSnapshots != 1 {
		t.Fatalf("CachedSnapshots = %d, want 1 (corrupt entry rejected)", st.CachedSnapshots)
	}
	if invCalls.Load() < 1 {
		t.Fatal("expected invalidate called after async disk snapshot decode")
	}
	if _, err := os.Stat(filepath.Join(dirA, dCorrupt.id()+".png")); !os.IsNotExist(err) {
		t.Fatal("expected corrupt PNG self-healed (deleted from disk)")
	}

	// Add a memory-only (hidden note) snapshot; ClearMemoryOnlySnapshots drops ONLY it.
	pool.mu.Lock()
	skHidden := htmlSnapshotKey{htmlHash: sha256.Sum256([]byte("hidden")), widthBucket: 736}
	pool.snapshots[skHidden] = &htmlSnapshotEntry{byteSize: 16, persisted: false, noteID: "note-hidden"}
	pool.snapshotBytes += 16
	pool.mu.Unlock()
	pool.ClearMemoryOnlySnapshots()
	pool.mu.Lock()
	_, hiddenStillThere := pool.snapshots[skHidden]
	_, validStillThere := pool.snapshots[skValid]
	pool.mu.Unlock()
	if hiddenStillThere || !validStillThere {
		t.Fatalf("ClearMemoryOnlySnapshots mismatch: hidden=%v valid=%v", hiddenStillThere, validStillThere)
	}

	// Workspace switch clears old workspace memory caches immediately.
	pool.SetDiskCacheDir(dirB)
	pool.diskWG.Wait()
	stAfter := pool.Stats()
	if stAfter.CachedSnapshots != 0 || stAfter.CachedHeights != 0 || stAfter.DiskSnapshots != 0 {
		t.Fatalf("expected clean caches after workspace switch, got %+v", stAfter)
	}
}

func TestParsePaintTitleAndPreloadDoubleRAFContract(t *testing.T) {
	if gen, ok := ParsePaintTitle("__mote_p:42"); !ok || gen != 42 {
		t.Fatalf("ParsePaintTitle valid failed: gen=%d ok=%v", gen, ok)
	}
	for _, bad := range []string{"__mote_p:0", "__mote_p:", "__mote_p:abc", "__mote_h:42:200", "plain title"} {
		if _, ok := ParsePaintTitle(bad); ok {
			t.Fatalf("ParsePaintTitle(%q) unexpectedly succeeded", bad)
		}
	}
	for _, snippet := range []string{"schedulePaintCommit()", "'__mote_p:' + gen", "if (gen <= 0) return;"} {
		if !strings.Contains(htmlBlockPreloadJS, snippet) {
			t.Fatalf("htmlBlockPreloadJS missing %q", snippet)
		}
	}
}

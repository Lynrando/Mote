package shell

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestPhaseE3HomePreviewLRUPromotionAndByteCap(t *testing.T) {
	app := &App{}
	t.Cleanup(func() { homeViewStates.Delete(app) })
	hs := app.homeState()

	makeEntry := func(updatedAt int64, payloadBytes int) *notePreviewEntry {
		return &notePreviewEntry{
			UpdatedAt: updatedAt,
			Blocks: []miniBlock{
				{Kind: miniParagraph, Text: strings.Repeat("x", payloadBytes)},
			},
		}
	}

	const chunk = 6 << 20 // 6 MiB each; 3 entries exceed 16 MiB soft cap.
	hs.previewMu.Lock()
	hs.putPreviewLRULocked("note-a", makeEntry(1, chunk))
	hs.putPreviewLRULocked("note-b", makeEntry(2, chunk))
	// Promote note-a to MRU so inserting note-c evicts note-b instead of note-a.
	hs.touchPreviewLRULocked("note-a")
	hs.putPreviewLRULocked("note-c", makeEntry(3, chunk))

	if _, ok := hs.previewCache["note-b"]; ok {
		hs.previewMu.Unlock()
		t.Fatalf("expected LRU entry note-b to be evicted above 16 MiB soft byte cap")
	}
	if _, ok := hs.previewCache["note-a"]; !ok {
		hs.previewMu.Unlock()
		t.Fatalf("expected promoted entry note-a to remain cached")
	}
	if _, ok := hs.previewCache["note-c"]; !ok {
		hs.previewMu.Unlock()
		t.Fatalf("expected newest entry note-c to remain cached")
	}
	if hs.previewBytes > homePreviewCacheMaxBytes {
		got := hs.previewBytes
		hs.previewMu.Unlock()
		t.Fatalf("expected previewBytes <= %d, got %d", homePreviewCacheMaxBytes, got)
	}
	if hs.previewLRU.Len() != len(hs.previewCache) || len(hs.previewLRUIdx) != len(hs.previewCache) {
		hs.previewMu.Unlock()
		t.Fatalf("LRU bookkeeping mismatch: list=%d idx=%d cache=%d",
			hs.previewLRU.Len(), len(hs.previewLRUIdx), len(hs.previewCache))
	}

	// Replacing note-c with a tiny entry must adjust previewBytes cleanly without drift.
	hs.putPreviewLRULocked("note-c", makeEntry(4, 32))
	wantBytes := estimateNotePreviewBytes("note-a", hs.previewCache["note-a"]) +
		estimateNotePreviewBytes("note-c", hs.previewCache["note-c"])
	if hs.previewBytes != wantBytes {
		got := hs.previewBytes
		hs.previewMu.Unlock()
		t.Fatalf("previewBytes drift after replace: got %d, want %d", got, wantBytes)
	}
	hs.previewMu.Unlock()

	// Verify whiteboard thumbnail LRU promotes read hits via getOrGenerateHomeWhiteboardSVG.
	hs.wbSceneMu.Lock()
	for i := 0; i < wbThumbCacheCap; i++ {
		id := fmt.Sprintf("wb-%02d", i)
		hs.putWBThumbLRULocked(id, wbThumbEntry{UpdatedAt: 10, RawSVG: "<svg/>"})
	}
	hs.wbSceneMu.Unlock()

	if got := app.getOrGenerateHomeWhiteboardSVG("wb-00", 10); got != "<svg/>" {
		t.Fatalf("expected cached whiteboard SVG hit, got %q", got)
	}
	hs.wbSceneMu.Lock()
	hs.putWBThumbLRULocked("wb-new", wbThumbEntry{UpdatedAt: 10, RawSVG: "<svg id='new'/>"})
	_, keptHot := hs.wbThumbRaw["wb-00"]
	_, evictedCold := hs.wbThumbRaw["wb-01"]
	wbLen := len(hs.wbThumbRaw)
	hs.wbSceneMu.Unlock()

	if !keptHot {
		t.Fatalf("expected read-hit wb-00 to be promoted and retained in wbThumbRaw")
	}
	if evictedCold {
		t.Fatalf("expected unaccessed wb-01 to be evicted from wbThumbRaw")
	}
	if wbLen != wbThumbCacheCap {
		t.Fatalf("expected wbThumbRaw len %d, got %d", wbThumbCacheCap, wbLen)
	}
}

func TestPhaseE3HomePreviewNegativeBackoffExpiry(t *testing.T) {
	app := &App{}
	t.Cleanup(func() { homeViewStates.Delete(app) })
	hs := app.homeState()

	now := time.Unix(1_700_000_000, 0)
	hs.previewNow = func() time.Time { return now }

	hs.previewMu.Lock()
	defer hs.previewMu.Unlock()

	hs.recordPreviewFailureLocked("missing-note", 42, now)
	now = now.Add(9 * time.Second)
	if !hs.isPreviewInBackoffLocked("missing-note", 42, now) {
		t.Fatalf("expected failure backoff to stay active at +9s")
	}
	// A newer updatedAt immediately clears the backoff for the older revision.
	if hs.isPreviewInBackoffLocked("missing-note", 43, now) {
		t.Fatalf("expected updatedAt bump to bypass stale negative-cache backoff")
	}

	// Re-record and verify expiry exactly at the 10s boundary.
	hs.recordPreviewFailureLocked("missing-note", 43, now)
	now = now.Add(homePreviewFailBackoff)
	if hs.isPreviewInBackoffLocked("missing-note", 43, now) {
		t.Fatalf("expected negative-cache backoff to expire after %v", homePreviewFailBackoff)
	}
	if _, exists := hs.previewFailed["missing-note"]; exists {
		t.Fatalf("expected expired negative-cache entry to be deleted on check")
	}

	// Lazy prune clears expired failures once the map reaches homePreviewFailPruneCap.
	for i := 0; i < homePreviewFailPruneCap; i++ {
		hs.recordPreviewFailureLocked(fmt.Sprintf("expired-%d", i), 1, now)
	}
	later := now.Add(homePreviewFailBackoff + time.Second)
	hs.recordPreviewFailureLocked("fresh-failure", 1, later)
	if len(hs.previewFailed) != 1 {
		t.Fatalf("expected lazy pruning to drop expired failure entries, got len=%d", len(hs.previewFailed))
	}
}

func TestPhaseE3FolderBackPathCacheBound(t *testing.T) {
	reset := func() {
		folderBackPathMu.Lock()
		folderBackPathLRU.Init()
		clear(folderBackPathCache)
		folderBackPathMu.Unlock()
	}
	reset()
	t.Cleanup(reset)

	const total = folderBackPathCacheCap + 36
	for i := 0; i < total; i++ {
		w := float32(120 + i)
		if p := cachedCalmFolderBackPath(w, 180); p == nil {
			t.Fatalf("cachedCalmFolderBackPath(%v, 180) returned nil", w)
		}
	}

	folderBackPathMu.Lock()
	gotMapLen := len(folderBackPathCache)
	gotListLen := folderBackPathLRU.Len()
	oldestKey := folderBackPathLRU.Front().Value.(folderBackPathEntry).key
	secondKey := folderBackPathLRU.Front().Next().Value.(folderBackPathEntry).key
	folderBackPathMu.Unlock()

	if gotMapLen != folderBackPathCacheCap || gotListLen != folderBackPathCacheCap {
		t.Fatalf("expected cache bounded at %d (map=%d, list=%d)",
			folderBackPathCacheCap, gotMapLen, gotListLen)
	}

	// Touch oldestKey so it promotes to MRU before inserting one additional unique size.
	_ = cachedCalmFolderBackPath(float32(oldestKey.w2)/2, float32(oldestKey.h2)/2)
	_ = cachedCalmFolderBackPath(999, 999)

	folderBackPathMu.Lock()
	_, keptOldest := folderBackPathCache[oldestKey]
	_, evictedSecond := folderBackPathCache[secondKey]
	finalLen := len(folderBackPathCache)
	folderBackPathMu.Unlock()

	if !keptOldest {
		t.Fatalf("expected touched key %+v to remain cached", oldestKey)
	}
	if evictedSecond {
		t.Fatalf("expected least-recently-used key %+v to be evicted", secondKey)
	}
	if finalLen != folderBackPathCacheCap {
		t.Fatalf("expected cache len %d after eviction, got %d", folderBackPathCacheCap, finalLen)
	}
}

func TestPhaseE3FolderOpenDeleteOnCollapseAndVersionBump(t *testing.T) {
	app := &App{folderOpen: make(map[string]bool)}
	t.Cleanup(func() { sidebarViewStates.Delete(app) })
	sbs := app.sidebarState()

	app.setFolderOpen("f1", true)
	if !app.folderOpen["f1"] || len(app.folderOpen) != 1 || sbs.folderOpenVer != 1 {
		t.Fatalf("after expand: map=%v ver=%d", app.folderOpen, sbs.folderOpenVer)
	}
	// Repeating expand is a no-op with no spurious version bump.
	app.setFolderOpen("f1", true)
	if sbs.folderOpenVer != 1 {
		t.Fatalf("expected redundant expand not to bump folderOpenVer, got %d", sbs.folderOpenVer)
	}
	// Collapse deletes the key instead of storing a false tombstone.
	app.setFolderOpen("f1", false)
	if _, exists := app.folderOpen["f1"]; exists || len(app.folderOpen) != 0 {
		t.Fatalf("expected collapsed key deleted without tombstone, got map=%v", app.folderOpen)
	}
	if sbs.folderOpenVer != 2 {
		t.Fatalf("expected collapse to bump folderOpenVer to 2, got %d", sbs.folderOpenVer)
	}
	// Collapsing an absent key is a no-op.
	app.setFolderOpen("f1", false)
	if sbs.folderOpenVer != 2 {
		t.Fatalf("expected redundant collapse not to bump folderOpenVer, got %d", sbs.folderOpenVer)
	}
	// Collapsing a pre-existing external false tombstone removes it and bumps version.
	app.folderOpen["f2"] = false
	app.setFolderOpen("f2", false)
	if _, exists := app.folderOpen["f2"]; exists || sbs.folderOpenVer != 3 {
		t.Fatalf("expected tombstone removal and ver=3, got map=%v ver=%d", app.folderOpen, sbs.folderOpenVer)
	}

	// Verify trailing detached elements in sbs.flatRows backing array are zeroed on collapse.
	fid := "f1"
	snap := state.WorkspaceSnapshot{
		Version: 1,
		Folders: []noteops.FolderInfo{{ID: fid, Name: "Projects"}},
		Notes: []noteops.NoteSummary{
			{ID: "n1", Title: "Alpha", FolderID: &fid},
			{ID: "n2", Title: "Beta", FolderID: &fid},
		},
	}
	idx := app.workspaceIdx(snap)
	docsByFolder := map[string][]state.DocItem{
		fid: {
			{Kind: state.DocKindNote, ID: "n1", Title: "Alpha", FolderID: &fid},
			{Kind: state.DocKindNote, ID: "n2", Title: "Beta", FolderID: &fid},
		},
	}
	totals := map[string]int{fid: 2}

	app.setFolderOpen(fid, true)
	expanded, _ := app.getFlattenedSidebarRows(snap, idx, sbs, "", state.SortModeUpdated, "", "", "", docsByFolder, nil, totals)
	if len(expanded) != 3 {
		t.Fatalf("expected 3 expanded rows, got %d", len(expanded))
	}
	// Fast path reuses cached flatRows when folderOpenVer and map length match.
	expandedAgain, _ := app.getFlattenedSidebarRows(snap, idx, sbs, "", state.SortModeUpdated, "", "", "", docsByFolder, nil, totals)
	if len(expandedAgain) != 3 || unsafe.SliceData(expandedAgain) != unsafe.SliceData(expanded) {
		t.Fatalf("expected fast-path reuse of flattened sidebar rows")
	}
	backing := expanded[:cap(expanded)]

	app.setFolderOpen(fid, false)
	collapsed, _ := app.getFlattenedSidebarRows(snap, idx, sbs, "", state.SortModeUpdated, "", "", "", docsByFolder, nil, totals)
	if len(collapsed) != 1 {
		t.Fatalf("expected 1 collapsed row, got %d", len(collapsed))
	}
	if backing[1].doc.ID != "" || backing[1].docKey != "" || backing[2].doc.ID != "" || backing[2].docKey != "" {
		t.Fatalf("expected trailing flatRows slots cleared for GC, got slot1=%+v slot2=%+v", backing[1], backing[2])
	}

	// Direct external insertion into a.folderOpen (without setFolderOpen) is still caught via len mismatch.
	app.folderOpen[fid] = true
	reexpanded, _ := app.getFlattenedSidebarRows(snap, idx, sbs, "", state.SortModeUpdated, "", "", "", docsByFolder, nil, totals)
	if len(reexpanded) != 3 {
		t.Fatalf("expected external folderOpen insert to invalidate flatRows, got %d rows", len(reexpanded))
	}
}

func TestPhaseE3HiddenBrowseAndTrashCaches(t *testing.T) {
	app := &App{st: &state.AppState{}}
	t.Cleanup(func() { cleanupHiddenState(app) })

	delOld := int64(100)
	delMid := int64(200)
	delNew := int64(300)
	snap := state.WorkspaceSnapshot{
		Version:        1,
		IncludesHidden: true,
		HiddenFolders: []noteops.FolderInfo{
			{ID: "hf-1", Name: "Vault Folder", UpdatedAt: 150},
		},
		HiddenNotes: []noteops.NoteSummary{
			{ID: "hn-1", Title: "Secret Alpha", UpdatedAt: 250},
			{ID: "hn-2", Title: "Secret Beta", UpdatedAt: 300},
		},
		DeletedHiddenNotes: []noteops.NoteSummary{
			{ID: "dhn-1", Title: "Old Note", DeletedAt: &delOld},
			{ID: "dhn-2", Title: "New Note", DeletedAt: &delNew},
		},
		DeletedHiddenFolders: []noteops.FolderInfo{
			{ID: "dhf-1", Name: "Mid Folder", DeletedAt: &delMid},
		},
	}

	r1, counts1, all1, eff1 := app.buildHiddenFilteredRows(snap, "", "", "note")
	r2, _, all2, eff2 := app.buildHiddenFilteredRows(snap, "", "", "note")
	if len(r1) != 2 || all1 != 3 || all2 != 3 || eff1 != "note" || eff2 != "note" || counts1["folder"] != 1 || counts1["note"] != 2 {
		t.Fatalf("unexpected hidden browse rows: len=%d all=%d eff=%q counts=%v", len(r1), all1, eff1, counts1)
	}
	if unsafe.SliceData(r1) != unsafe.SliceData(r2) {
		t.Fatalf("expected hidden browse filtered cache hit to reuse slice backing array")
	}

	// Query change invalidates cache.
	rq, _, _, _ := app.buildHiddenFilteredRows(snap, "", "alpha", "note")
	if len(rq) != 1 || rq[0].id != "hn-1" {
		t.Fatalf("expected query-filtered hidden result hn-1, got %+v", rq)
	}

	// Snapshot version bump invalidates cache.
	snap2 := snap
	snap2.Version = 2
	snap2.HiddenNotes = append([]noteops.NoteSummary(nil), snap.HiddenNotes...)
	snap2.HiddenNotes = append(snap2.HiddenNotes, noteops.NoteSummary{ID: "hn-3", Title: "Secret Gamma", UpdatedAt: 400})
	rv, _, _, _ := app.buildHiddenFilteredRows(snap2, "", "", "note")
	if len(rv) != 3 || rv[0].id != "hn-3" {
		t.Fatalf("expected updated hidden rows on snap.Version=2, got %+v", rv)
	}

	// IncludesHidden toggle invalidates cache even if Version matched synthetically.
	snapLocked := snap2
	snapLocked.IncludesHidden = false
	rl, _, _, _ := app.buildHiddenFilteredRows(snapLocked, "", "", "note")
	if unsafe.SliceData(rl) == unsafe.SliceData(rv) {
		t.Fatalf("expected IncludesHidden change to bypass prior hidden browse cache entry")
	}

	// Hidden Trash cache reuse + descending deletedAt order + invalidation on version/count change.
	t1 := app.buildHiddenTrashRows(snap)
	t2 := app.buildHiddenTrashRows(snap)
	if len(t1) != 3 || t1[0].id != "dhn-2" || t1[1].id != "dhf-1" || t1[2].id != "dhn-1" {
		t.Fatalf("unexpected hidden trash sort order: %+v", t1)
	}
	if unsafe.SliceData(t1) != unsafe.SliceData(t2) {
		t.Fatalf("expected hidden trash cache hit to reuse slice backing array")
	}
	snapTrashChanged := snap
	snapTrashChanged.Version = 2
	snapTrashChanged.DeletedHiddenFolders = nil
	t3 := app.buildHiddenTrashRows(snapTrashChanged)
	if len(t3) != 2 || unsafe.SliceData(t3) == unsafe.SliceData(t1) {
		t.Fatalf("expected hidden trash cache invalidation on version change, got %+v", t3)
	}
}

func TestPhaseE3ClearHomeSidebarCachesAndVirtRange(t *testing.T) {
	// Safe on nil and partially initialized App instances.
	var nilApp *App
	nilApp.clearHomeSidebarCaches()
	(&App{}).clearHomeSidebarCaches()

	app := &App{}
	t.Cleanup(func() {
		homeViewStates.Delete(app)
		sidebarViewStates.Delete(app)
		cleanupHiddenState(app)
	})
	hs := app.homeState()
	hs.previewMu.Lock()
	hs.putPreviewLRULocked("n1", &notePreviewEntry{UpdatedAt: 1})
	hs.recordPreviewFailureLocked("n2", 2, time.Now())
	prevPreviewGen := hs.previewGen
	hs.previewMu.Unlock()

	hs.wbSceneMu.Lock()
	hs.putWBThumbLRULocked("wb1", wbThumbEntry{UpdatedAt: 1, RawSVG: "<svg/>"})
	prevWBGen := hs.wbThumbGen
	hs.wbSceneMu.Unlock()

	sbs := app.sidebarState()
	sbs.lastFavDocs = []state.DocItem{{ID: "fav-1", Title: "Fav"}}
	sbs.flatRows = []sbFlatRow{{docKey: "k1"}}
	sbs.flatVer = 5

	delAt := int64(10)
	_ = app.buildHiddenTrashRows(state.WorkspaceSnapshot{
		Version:            1,
		IncludesHidden:     true,
		DeletedHiddenNotes: []noteops.NoteSummary{{ID: "dn1", DeletedAt: &delAt}},
	})

	app.clearHomeSidebarCaches()

	hs.previewMu.Lock()
	if len(hs.previewCache) != 0 || hs.previewLRU.Len() != 0 || len(hs.previewLRUIdx) != 0 || hs.previewBytes != 0 || len(hs.previewFailed) != 0 || hs.previewGen != prevPreviewGen+1 {
		hs.previewMu.Unlock()
		t.Fatalf("expected preview cache fully reset and generation incremented")
	}
	hs.previewMu.Unlock()

	hs.wbSceneMu.Lock()
	if len(hs.wbThumbRaw) != 0 || len(hs.wbThumbLRU) != 0 || hs.wbThumbGen != prevWBGen+1 {
		hs.wbSceneMu.Unlock()
		t.Fatalf("expected whiteboard thumbnail cache fully reset and generation incremented")
	}
	hs.wbSceneMu.Unlock()

	if sbs.lastFavDocs != nil || sbs.flatRows != nil || sbs.flatVer != 0 || sbs.flatOpenValid {
		t.Fatalf("expected sidebar caches cleared, got fav=%v flat=%v ver=%d openValid=%v",
			sbs.lastFavDocs, sbs.flatRows, sbs.flatVer, sbs.flatOpenValid)
	}

	hid := app.hiddenUI()
	hiddenStateMu.Lock()
	trashValid := hid.trashCacheValid
	rowsValid := hid.rowsCacheValid
	filteredValid := hid.filteredCacheValid
	hiddenStateMu.Unlock()
	if trashValid || rowsValid || filteredValid {
		t.Fatalf("expected hidden caches invalidated")
	}

	// Verify calcUniformVirtRange preserves exact total list height across scroll positions.
	const (
		count    = 200
		rowH     = float32(54)
		gap      = float32(1)
		viewport = float32(440)
		overscan = 4
	)
	wantTotal := float32(count)*rowH + float32(count-1)*gap
	for _, scrollY := range []float32{-100, 0, 500, 4000, wantTotal - 200, wantTotal + 2000} {
		first, last, topH, botH := calcUniformVirtRange(count, scrollY, viewport, rowH, gap, overscan)
		var gotTotal float32
		if first >= last {
			gotTotal = topH + botH
		} else {
			visCount := last - first
			gotTotal = topH + float32(visCount)*rowH + float32(visCount-1)*gap + botH
			if visCount >= count {
				t.Fatalf("scrollY=%v: expected virtualized slice < %d, got %d", scrollY, count, visCount)
			}
		}
		if gotTotal != wantTotal {
			t.Fatalf("scrollY=%v: total height mismatch got=%v want=%v (first=%d last=%d top=%v bot=%v)",
				scrollY, gotTotal, wantTotal, first, last, topH, botH)
		}
	}
}

// TestSidebarHoverDockCollapseNoDualMountPanic guards against mounting both the exiting docked
// sidebar and the hover-revealed floating sidebar in the same frame (which previously panicked
// with "ui: Handle bound to two controls in one build" on sbs.treeScroll).
func TestSidebarHoverDockCollapseNoDualMountPanic(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	_ = fx.st.Refresh(context.Background())
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.SidebarCollapsed = true
		p.SidebarHoverDefaultV1 = true
	})

	tt := ui.NewTesterWith(fx.app.MainView, 1240, 820, ui.TesterOptions{})
	pump := func(n int) {
		for i := 0; i < n; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	pump(6)

	toggle, ok := tt.Access("Expand sidebar")
	if !ok {
		t.Fatal("expected Expand sidebar button")
	}
	cx := toggle.Bounds.X + toggle.Bounds.W/2
	cy := toggle.Bounds.Y + toggle.Bounds.H/2
	// 1. Hover toggle button so floating sidebar opens.
	tt.Move(cx, cy)
	pump(16)
	// 2. Click toggle to dock sidebar and settle open.
	if err := tt.Click("Expand sidebar"); err != nil {
		t.Fatalf("click Expand sidebar: %v", err)
	}
	pump(24)
	// 3. Click collapse button while pointer stays over the sidebar toggle area and step frame-by-frame.
	if err := tt.Click("Collapse sidebar"); err != nil {
		t.Fatalf("click Collapse sidebar: %v", err)
	}
	fx.app.setSidebarHoverOpen(true)
	pump(24)
}

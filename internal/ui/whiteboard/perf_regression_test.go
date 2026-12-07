package whiteboard

import (
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestViewportDragSnapAndNoMotionLeak(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-vp-leak", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "r1",
				Type:        ElementRect,
				X:           100,
				Y:           100,
				Width:       120,
				Height:      80,
				StrokeColor: "ink",
				StrokeWidth: 2,
				Opacity:     1,
			},
		},
	})
	cv.SetTool(ToolHand)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-vp-leak"})
		})
	}, 320, 240, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()

	// 1. Mid-drag pan snaps displayVP immediately with zero lag.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 200, Y: 200})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 340, Y: 260})
	tt.Frame()
	if cv.displayVP != cv.scene.Viewport || cv.displayVP.X != 140 || cv.displayVP.Y != 60 {
		t.Fatalf("expected immediate snap during drag pan, displayVP=%+v sceneVP=%+v", cv.displayVP, cv.scene.Viewport)
	}
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 340, Y: 260})
	tt.Frame()

	// 2. Fast drag (down+move+up between frames) also snaps with zero trailing animation.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 200, Y: 200})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 280, Y: 170})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 280, Y: 170})
	tt.Frame()
	if math.Abs(cv.displayVP.X-220) > 0.01 || math.Abs(cv.displayVP.Y-30) > 0.01 {
		t.Fatalf("expected immediate snap after fast between-frame drag, got displayVP=%+v", cv.displayVP)
	}
	if cv.vpSnapPending {
		t.Fatalf("expected vpSnapPending cleared after frame")
	}

	// 3. Wheel scroll and pinch zoom snap immediately.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputScroll, DX: 25, DY: -15, X: 400, Y: 300})
	tt.Frame()
	if math.Abs(cv.displayVP.X-195) > 0.01 || math.Abs(cv.displayVP.Y-45) > 0.01 {
		t.Fatalf("expected immediate snap after InputScroll, got displayVP=%+v", cv.displayVP)
	}
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputZoom, Scale: 1.25, X: 400, Y: 300})
	tt.Frame()
	if math.Abs(cv.displayVP.Zoom-1.25) > 0.01 {
		t.Fatalf("expected immediate snap after InputZoom, got displayVP=%+v", cv.displayVP)
	}

	// 4. Programmatic ZoomIn after snapping still smoothly animates over 160ms.
	startZoom := cv.displayVP.Zoom
	cv.ZoomIn()
	cv.ZoomIn()
	targetZoom := cv.scene.Viewport.Zoom
	tt.Frame() // initiates AnimateTo from startZoom -> targetZoom
	tt.Advance(50 * time.Millisecond)
	if !(cv.displayVP.Zoom > startZoom+0.01 && cv.displayVP.Zoom < targetZoom-0.01) {
		t.Fatalf("expected smooth interpolation mid-animation: start=%.3f cur=%.3f target=%.3f",
			startZoom, cv.displayVP.Zoom, targetZoom)
	}
	tt.Advance(220 * time.Millisecond)
	if math.Abs(cv.displayVP.Zoom-targetZoom) > 0.01 {
		t.Fatalf("expected animation to settle at target %.3f, got %.3f", targetZoom, cv.displayVP.Zoom)
	}

	// 5. Repeated drag + scroll + rest cycles must NOT leak unbounded motion channels in st.motions.
	runCycle := func(i int) {
		dx := float32((i % 7) + 3)
		cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 200, Y: 200})
		cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 200 + dx, Y: 200 - dx})
		tt.Frame() // Jump path (drag != nil)
		cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 200 + dx, Y: 200 - dx})
		tt.Frame() // AnimateTo path (drag == nil)
		cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputScroll, DX: dx, DY: -dx, X: 300, Y: 300})
		tt.Frame() // Jump path (vpSnapPending)
		tt.Frame() // AnimateTo path
	}

	for i := 0; i < 100; i++ {
		runCycle(i)
	}
	runtime.GC()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	const leakCycles = 1200
	for i := 0; i < leakCycles; i++ {
		runCycle(i)
	}
	runtime.GC()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	// Previously each cycle leaked 2 epochs * 3 *channel = 6 live objects (7200+ objects for 1200 cycles).
	var delta int64
	if after.HeapObjects > before.HeapObjects {
		delta = int64(after.HeapObjects - before.HeapObjects)
	}
	if delta > 1000 {
		t.Fatalf("suspected motion channel memory leak across %d drag/scroll cycles: HeapObjects %d -> %d (delta=%d)",
			leakCycles, before.HeapObjects, after.HeapObjects, delta)
	}
}

func TestHistoryPushOwnedIsolationAndZeroedSlots(t *testing.T) {
	h := NewHistory(3)

	makeScene := func(id string, x float64) Scene {
		return Scene{
			Version:  SceneVersion,
			Viewport: Viewport{X: x, Y: 0, Zoom: 1},
			Elements: []Element{{ID: id, Type: ElementRect, X: x, Y: 10, Width: 50, Height: 40}},
		}
	}

	// PushOwned takes ownership without calling CloneScene again.
	owned := CloneScene(makeScene("s0", 0))
	ownedPtr := unsafe.SliceData(owned.Elements)
	h.PushOwned(owned)
	if unsafe.SliceData(h.past[0].Elements) != ownedPtr {
		t.Fatalf("expected PushOwned to retain caller-owned Elements slice without extra clone")
	}

	// Push still clones so caller mutations stay isolated.
	unowned := makeScene("s1", 10)
	h.Push(unowned)
	unowned.Elements[0].X = 999
	if h.past[1].Elements[0].X != 10 {
		t.Fatalf("expected Push to clone snapshot, got X=%.1f", h.past[1].Elements[0].X)
	}

	// Eviction beyond maxSteps zeroes shifted-off slice tail slots.
	h.PushOwned(CloneScene(makeScene("s2", 20)))
	h.PushOwned(CloneScene(makeScene("s3", 30)))
	if h.PastLen() != 3 {
		t.Fatalf("expected PastLen=3, got %d", h.PastLen())
	}
	if h.past[0].Elements[0].ID != "s1" || h.past[2].Elements[0].ID != "s3" {
		t.Fatalf("unexpected retained past IDs: %q .. %q", h.past[0].Elements[0].ID, h.past[2].Elements[0].ID)
	}
	fullPast := h.past[:cap(h.past)]
	for i := len(h.past); i < len(fullPast); i++ {
		if fullPast[i].Elements != nil {
			t.Fatalf("expected evicted past tail slot %d to be zeroed, got non-nil Elements", i)
		}
	}

	// Undo transfers ownership without extra clone, zeroes popped slot, and isolates future.
	cur := makeScene("s4", 40)
	topPastPtr := unsafe.SliceData(h.past[len(h.past)-1].Elements)
	prev, ok := h.Undo(cur)
	if !ok {
		t.Fatal("expected Undo to succeed")
	}
	if unsafe.SliceData(prev.Elements) != topPastPtr {
		t.Fatalf("expected Undo to transfer ownership of popped slice without extra clone")
	}
	if h.past[:cap(h.past)][len(h.past)].Elements != nil {
		t.Fatalf("expected popped past slot to be zeroed after Undo")
	}
	// Mutating cur and prev must not corrupt history stacks.
	cur.Elements[0].X = -777
	if h.future[0].Elements[0].X != 40 {
		t.Fatalf("expected future copy to be isolated from caller cur mutation, got %.1f", h.future[0].Elements[0].X)
	}
	prev.Elements[0].X = 333

	// Redo transfers ownership without extra clone and zeroes popped future slot.
	topFuturePtr := unsafe.SliceData(h.future[len(h.future)-1].Elements)
	next, ok := h.Redo(prev)
	if !ok {
		t.Fatal("expected Redo to succeed")
	}
	if unsafe.SliceData(next.Elements) != topFuturePtr {
		t.Fatalf("expected Redo to transfer ownership of popped future slice without extra clone")
	}
	if h.future[:cap(h.future)][len(h.future)].Elements != nil {
		t.Fatalf("expected popped future slot to be zeroed after Redo")
	}
	if h.past[len(h.past)-1].Elements[0].X != 333 {
		t.Fatalf("expected Undo->mutate->Redo to push cloned prev onto past, got %.1f", h.past[len(h.past)-1].Elements[0].X)
	}

	// PushOwned clears redo stack backing slots.
	_, _ = h.Undo(next)
	if h.FutureLen() != 1 {
		t.Fatalf("expected FutureLen=1, got %d", h.FutureLen())
	}
	h.PushOwned(CloneScene(makeScene("s5", 50)))
	fullFuture := h.future[:cap(h.future)]
	for i := range fullFuture {
		if fullFuture[i].Elements != nil {
			t.Fatalf("expected cleared future slot %d to be zeroed on PushOwned", i)
		}
	}

	// Reset zeroes all past and future backing slots.
	_, _ = h.Undo(makeScene("s6", 60))
	h.Reset()
	for i, s := range h.past[:cap(h.past)] {
		if s.Elements != nil {
			t.Fatalf("expected Reset to zero past slot %d", i)
		}
	}
	for i, s := range h.future[:cap(h.future)] {
		if s.Elements != nil {
			t.Fatalf("expected Reset to zero future slot %d", i)
		}
	}
}

func TestIncrementalPenDraftChunksAndBoundedCacheEviction(t *testing.T) {
	d := &activeDrag{
		mode:           dragCreatePen,
		penStrokeWidth: 3,
	}
	for i := 0; i < 100; i++ {
		d.penPoints = append(d.penPoints, PenPoint{
			X:           float64(i) * 4,
			Y:           math.Sin(float64(i)*0.2) * 20,
			Pressure:    0.5,
			HasPressure: true,
		})
		syncPenDraftPaths(d)
	}
	if len(d.penDraftChunks) < 2 || d.penDraftTail == nil {
		t.Fatalf("expected finalized chunks and tail for 100 points, got chunks=%d tail=%v",
			len(d.penDraftChunks), d.penDraftTail != nil)
	}
	firstChunk := d.penDraftChunks[0]
	secondChunk := d.penDraftChunks[1]

	// Appending 1 point with uniform pressure must reuse existing finalized chunks untouched.
	d.penPoints = append(d.penPoints, PenPoint{X: 404, Y: 5, Pressure: 0.5, HasPressure: true})
	syncPenDraftPaths(d)
	if d.penDraftChunks[0] != firstChunk || d.penDraftChunks[1] != secondChunk {
		t.Fatalf("expected finalized pen draft chunks to be reused on incremental point append")
	}

	// First real stylus pressure sample triggers a single rebuild switching SimulatePressure off.
	d.penPoints = append(d.penPoints, PenPoint{X: 408, Y: 6, Pressure: 0.9, HasPressure: true})
	syncPenDraftPaths(d)
	if !d.penHasRealPressure {
		t.Fatal("expected penHasRealPressure=true after pressure=0.9 sample")
	}
	rebuiltFirst := d.penDraftChunks[0]
	d.penPoints = append(d.penPoints, PenPoint{X: 412, Y: 7, Pressure: 0.8, HasPressure: true})
	syncPenDraftPaths(d)
	if d.penDraftChunks[0] != rebuiltFirst {
		t.Fatal("expected finalized chunk to stay cached after pressure mode stabilized")
	}

	// Bounded cache eviction retains newest entries and trims down to maxEntries/2.
	m := make(map[string]uint64, 16)
	for i := 1; i <= 16; i++ {
		m[fmt.Sprintf("k-%02d", i)] = uint64(i)
	}
	evictOldestHalf(m, 16, func(v uint64) uint64 { return v })
	if len(m) != 8 {
		t.Fatalf("expected evictOldestHalf to trim 16 -> 8 entries, got %d", len(m))
	}
	for i := 9; i <= 16; i++ {
		if _, ok := m[fmt.Sprintf("k-%02d", i)]; !ok {
			t.Fatalf("expected newest entry k-%02d to survive eviction", i)
		}
	}
}

func TestCachedElementsByIDTracksLiveDragAndCancel(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-byid", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "r1", Type: ElementRect, X: 100, Y: 100, Width: 80, Height: 60, StrokeColor: "ink", StrokeWidth: 2, Opacity: 1},
		},
	})
	if got := cv.cachedElementsByID()["r1"].X; got != 100 {
		t.Fatalf("expected initial cached X=100, got %.1f", got)
	}
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 140, Y: 130})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 220, Y: 130})
	if got := cv.cachedElementsByID()["r1"].X; got != cv.scene.Elements[0].X || got == 100 {
		t.Fatalf("expected cached byID to track live drag X=%.1f, got %.1f", cv.scene.Elements[0].X, got)
	}
	cv.cancelActiveDrag()
	if got := cv.cachedElementsByID()["r1"].X; got != 100 {
		t.Fatalf("expected cached byID to revert to X=100 on cancel, got %.1f", got)
	}
}

func TestCanvasPenPathCacheSceneVersionAndMiddlePointMutation(t *testing.T) {
	pts := make([]PenPoint, 20)
	for i := range pts {
		pts[i] = PenPoint{
			X:           float64(i) * 8,
			Y:           math.Sin(float64(i)*0.3) * 20,
			Pressure:    0.5,
			HasPressure: true,
		}
	}
	el := Element{
		ID:          "pen-mid-test",
		Type:        ElementPen,
		StrokeColor: "ink",
		StrokeWidth: 3,
		Opacity:     1,
		Points:      pts,
	}
	cv := New(contracts.WhiteboardDeps{})
	cv.penCache.sceneVersion = cv.sceneVersion
	cv.penCache.nextFrame()

	p1 := cachedElementPenPathForCanvas(&cv.penCache, &el)
	if p1 == nil {
		t.Fatal("expected non-nil pen path for 20-point stroke")
	}

	// Steady pan/zoom frame (same sceneVersion) returns cached path in O(1) with 0 allocs.
	cv.penCache.nextFrame()
	if got := cachedElementPenPathForCanvas(&cv.penCache, &el); got != p1 {
		t.Fatal("expected identical cached path on steady sceneVersion")
	}
	allocs := testing.AllocsPerRun(200, func() {
		if got := cachedElementPenPathForCanvas(&cv.penCache, &el); got != p1 {
			t.Fatal("unexpected cache miss on steady sceneVersion")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on steady canvasPenPathCache hit, got %.2f", allocs)
	}

	// Unrelated sceneVersion bump verifies exact full hash and still reuses p1 without rebuilding geometry.
	cv.bumpSceneVersion()
	cv.penCache.sceneVersion = cv.sceneVersion
	cv.penCache.nextFrame()
	if got := cachedElementPenPathForCanvas(&cv.penCache, &el); got != p1 {
		t.Fatal("expected unchanged stroke to reuse cached path after unrelated sceneVersion bump")
	}

	// Mutate an unsampled middle point (index 7 is not in {0, 5, 10, 15, 19}) in-place and bump sceneVersion.
	el.Points[7].Y += 42
	cv.bumpSceneVersion()
	cv.penCache.sceneVersion = cv.sceneVersion
	cv.penCache.nextFrame()
	p2 := cachedElementPenPathForCanvas(&cv.penCache, &el)
	if p2 == nil || p2 == p1 {
		t.Fatal("expected in-place middle pen point mutation after sceneVersion bump to invalidate cached path")
	}

	// Mutate HasPressure at an unsampled middle point and bump sceneVersion.
	el.Points[13].Pressure = 0.95
	cv.bumpSceneVersion()
	cv.penCache.sceneVersion = cv.sceneVersion
	cv.penCache.nextFrame()
	p3 := cachedElementPenPathForCanvas(&cv.penCache, &el)
	if p3 == nil || p3 == p2 {
		t.Fatal("expected middle point pressure mutation after sceneVersion bump to invalidate cached path")
	}
}

func TestCachedNotesIndexInvalidatesAnyMiddleEntryInReusedSlice(t *testing.T) {
	const count = 25 // Old 5-point sample indices were {0, 6, 12, 18, 24}.
	list := make([]noteops.NoteSummary, count)
	for i := range list {
		list[i] = noteops.NoteSummary{
			ID:         fmt.Sprintf("note-%02d", i),
			Title:      fmt.Sprintf("Title %d", i),
			Excerpt:    fmt.Sprintf("Excerpt %d", i),
			FolderPath: "Inbox",
			UpdatedAt:  1700000000000,
		}
	}
	cv := New(contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary { return list },
	})

	m0 := cv.cachedNotesIndex()
	if m0["note-07"].Title != "Title 7" {
		t.Fatalf("unexpected initial cached title: %q", m0["note-07"].Title)
	}

	// Unchanged full-slice stamp scan must allocate zero heap memory.
	stampAllocs := testing.AllocsPerRun(100, func() {
		_ = noteSummaryListStamp(list)
	})
	if stampAllocs != 0 {
		t.Fatalf("expected 0 allocs in noteSummaryListStamp, got %.2f", stampAllocs)
	}
	hitAllocs := testing.AllocsPerRun(100, func() {
		_ = cv.cachedNotesIndex()
	})
	if hitAllocs != 0 {
		t.Fatalf("expected 0 allocs on cachedNotesIndex hit, got %.2f", hitAllocs)
	}

	// Edit unsampled middle entries in-place on the exact same backing array and same UpdatedAt.
	list[7].Title = "Edited Middle Title"
	if got := cv.cachedNotesIndex()["note-07"].Title; got != "Edited Middle Title" {
		t.Fatalf("missed in-place Title edit at index 7: got %q", got)
	}

	list[3].Excerpt = "Edited Excerpt"
	if got := cv.cachedNotesIndex()["note-03"].Excerpt; got != "Edited Excerpt" {
		t.Fatalf("missed in-place Excerpt edit at index 3: got %q", got)
	}

	list[13].FolderPath = "Projects/Mote"
	if got := cv.cachedNotesIndex()["note-13"].FolderPath; got != "Projects/Mote" {
		t.Fatalf("missed in-place FolderPath edit at index 13: got %q", got)
	}

	list[13].Pinned = true
	if !cv.cachedNotesIndex()["note-13"].Pinned {
		t.Fatal("missed in-place Pinned edit at index 13")
	}

	list[13].Hidden = true
	if !cv.cachedNotesIndex()["note-13"].Hidden {
		t.Fatal("missed in-place Hidden edit at index 13")
	}

	list[13].EffectiveHidden = true
	if !cv.cachedNotesIndex()["note-13"].EffectiveHidden {
		t.Fatal("missed in-place EffectiveHidden edit at index 13")
	}

	delTs := int64(1700000001234)
	list[21].DeletedAt = &delTs
	if got := cv.cachedNotesIndex()["note-21"].DeletedAt; got == nil || *got != delTs {
		t.Fatalf("missed in-place DeletedAt edit at index 21: got %v", got)
	}

	list[21].Tags = []string{"alpha", "beta"}
	if got := cv.cachedNotesIndex()["note-21"].Tags; len(got) != 2 || got[1] != "beta" {
		t.Fatalf("missed in-place Tags edit at index 21: got %v", got)
	}

	list[21].Tags[1] = "gamma"
	if got := cv.cachedNotesIndex()["note-21"].Tags; len(got) != 2 || got[1] != "gamma" {
		t.Fatalf("missed in-place tag element edit at index 21: got %v", got)
	}
}

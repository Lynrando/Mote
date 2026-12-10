package whiteboard

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestPhaseD3SpatialGridParityAndOversized(t *testing.T) {
	elements := []Element{
		{ID: "frame-huge", Type: ElementFrame, X: -4000, Y: -4000, Width: 12000, Height: 12000, Title: "World"},
		{ID: "frame-local", Type: ElementFrame, X: 40, Y: 60, Width: 360, Height: 240, Title: "Local Frame"},
		{ID: "rect-back", Type: ElementRect, X: 100, Y: 100, Width: 140, Height: 90, StrokeWidth: 2, Opacity: 1},
		{ID: "rect-front", Type: ElementRect, X: 150, Y: 120, Width: 140, Height: 90, StrokeWidth: 2, Opacity: 1},
		{ID: "ellipse-neg", Type: ElementEllipse, X: -320, Y: -210, Width: 120, Height: 80, StrokeWidth: 3, Opacity: 1},
		{ID: "diamond-mid", Type: ElementDiamond, X: 480, Y: 140, Width: 110, Height: 110, StrokeWidth: 2, Opacity: 1},
		{
			ID:           "arrow-curved",
			Type:         ElementArrow,
			StartBinding: &ArrowBinding{ElementID: "rect-front", Anchor: AnchorRight},
			EndBinding:   &ArrowBinding{ElementID: "diamond-mid", Anchor: AnchorLeft},
			Routing:      RoutingCurved,
			Label:        "flow",
			StrokeWidth:  4,
			EndArrowhead: ArrowheadArrow,
			Opacity:      1,
		},
		{
			ID:          "pen-thick",
			Type:        ElementPen,
			X:           200,
			Y:           380,
			Width:       160,
			Height:      60,
			StrokeWidth: 14,
			Opacity:     1,
			Points: []PenPoint{
				{X: 0, Y: 10, Pressure: 0.5, HasPressure: true},
				{X: 80, Y: 45, Pressure: 0.7, HasPressure: true},
				{X: 160, Y: 5, Pressure: 0.6, HasPressure: true},
			},
		},
		// Far-offscreen shape aligned horizontally (same X=100) with rect-back.
		{ID: "rect-far", Type: ElementRect, X: 100, Y: 5200, Width: 140, Height: 90, StrokeWidth: 2, Opacity: 1},
		{ID: "rect-east-far", Type: ElementRect, X: 5400, Y: 100, Width: 120, Height: 90, StrokeWidth: 2, Opacity: 1},
	}
	byID := indexElementsPtr(elements)
	var grid spatialGrid
	grid.ensureBuilt(1, elements, byID)

	if !slices.Contains(grid.oversized, 0) {
		t.Fatalf("expected huge 12000x12000 frame (index 0) in oversized overflow slice, got %v", grid.oversized)
	}
	if len(grid.cells) > 256 {
		t.Fatalf("expected oversized frame clamp to keep cell map compact, got %d buckets", len(grid.cells))
	}

	// Viewport culling parity + ascending painter's z-order.
	viewports := []RectBounds{
		{X: -40, Y: -20, Width: 700, Height: 520},
		{X: -400, Y: -300, Width: 250, Height: 200},
		{X: 2000, Y: 2000, Width: 300, Height: 300},
	}
	for _, vp := range viewports {
		var want []int
		for i := range elements {
			if elementIntersectsVisibleWorld(&elements[i], byID, vp.X, vp.Y, vp.X+vp.Width, vp.Y+vp.Height) {
				want = append(want, i)
			}
		}
		cands := grid.querySorted(vp, nil)
		if !slices.IsSorted(cands) {
			t.Fatalf("expected sorted candidate indices for viewport %+v, got %v", vp, cands)
		}
		var got []int
		for _, idx := range cands {
			if elementIntersectsVisibleWorld(&elements[idx], byID, vp.X, vp.Y, vp.X+vp.Width, vp.Y+vp.Height) {
				got = append(got, idx)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("cull mismatch for viewport %+v: got %v, want %v", vp, got, want)
		}
	}

	// Hit-test parity (including overlap z-order, frame header, curved arrow arc, pen stroke, oversized border).
	start, end := resolveConnectorEndpointsPtr(&elements[6], byID)
	curveMid := ConnectorMidpoint(start, end, RoutingCurved)
	probes := []Point{
		{X: 180, Y: 150},          // overlap rect-back & rect-front -> rect-front wins
		{X: 110, Y: 110},          // rect-back only
		{X: 80, Y: 44},            // frame-local header strip above Y=60
		{X: 42, Y: 200},           // frame-local left border
		{X: -4000, Y: 100},        // oversized frame border
		curveMid,                  // curved bound connector mid-arc
		{X: 280, Y: 425},          // thick pen stroke midpoint
		{X: -260, Y: -170},        // negative-coordinate ellipse
		{X: 5420, Y: 130},         // far shape
		{X: 1200, Y: 1200},        // empty space inside huge frame (must miss)
		{X: 256, Y: 256},          // exact grid cell boundary
	}
	for _, pt := range probes {
		want := HitTestTopmostWithIndex(pt, elements, byID, 8)
		got := hitTestTopmostWithSpatial(pt, elements, byID, nil, &grid, 8)
		wantID, gotID := "", ""
		if want != nil {
			wantID = want.ID
		}
		if got != nil {
			gotID = got.ID
		}
		if gotID != wantID {
			t.Fatalf("hit-test mismatch at %+v: got %q, want %q", pt, gotID, wantID)
		}
	}

	// Marquee parity (including reversed drag rect).
	marquees := []RectBounds{
		{X: 90, Y: 90, Width: 220, Height: 140},
		{X: 600, Y: 450, Width: -450, Height: -360},
		{X: 5350, Y: 80, Width: 200, Height: 140},
		{X: 1500, Y: 1500, Width: 100, Height: 100},
	}
	for _, mq := range marquees {
		want := ElementsInMarqueeWithIndex(mq, elements, byID)
		got := elementsInMarqueeWithSpatial(mq, elements, byID, &grid)
		if !slices.Equal(got, want) {
			t.Fatalf("marquee mismatch for %+v: got %v, want %v", mq, got, want)
		}
	}

	// Nearest-anchor parity.
	anchorProbes := []Point{
		{X: 292, Y: 165},
		{X: 102, Y: 145},
		{X: 5395, Y: 145},
		{X: 1500, Y: 1500},
	}
	exclude := map[string]bool{"diamond-mid": true}
	for _, pt := range anchorProbes {
		want := FindNearestAnchor(pt, elements, exclude, 24)
		got := findNearestAnchorWithSpatial(pt, elements, &grid, exclude, 24)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("nearest anchor mismatch at %+v: got %+v, want %+v", pt, got, want)
		}
	}

	// Alignment guides: scoped to visible viewport when supplied; full scan when zero/empty.
	moving := RectBounds{X: 102, Y: 800, Width: 140, Height: 90}
	localVP := RectBounds{X: 0, Y: 600, Width: 800, Height: 600}
	_, _, scopedGuides := computeAlignmentGuidesWithSpatial(moving, elements, byID, &grid, localVP, map[string]bool{"frame-huge": true}, 6)
	if len(scopedGuides) != 0 {
		t.Fatalf("expected offscreen aligned shapes outside viewport to produce no guides, got %+v", scopedGuides)
	}
	dx, _, unscopedGuides := computeAlignmentGuidesWithSpatial(moving, elements, byID, &grid, RectBounds{}, map[string]bool{"frame-huge": true}, 6)
	if len(unscopedGuides) == 0 || math.Abs(dx-(-2)) > 1e-6 {
		t.Fatalf("expected zero viewport rect to retain full-scene alignment snap dx=-2, got dx=%.2f guides=%+v", dx, unscopedGuides)
	}

	// Lazy rebuild tracks version advance after moving an element to a new cell.
	elements[2].X = 2400
	elements[2].Y = 2400
	grid.ensureBuilt(2, elements, byID)
	movedHit := hitTestTopmostWithSpatial(Point{X: 2450, Y: 2440}, elements, byID, nil, &grid, 8)
	if movedHit == nil || movedHit.ID != "rect-back" {
		t.Fatalf("expected rebuilt spatial grid to find moved rect-back, got %+v", movedHit)
	}

	// Steady querySorted with reused scratch slice performs zero heap allocations.
	scratch := make([]int, 0, len(elements))
	q := RectBounds{X: 0, Y: 0, Width: 600, Height: 480}
	scratch = grid.querySorted(q, scratch)
	allocs := testing.AllocsPerRun(100, func() {
		scratch = grid.querySorted(q, scratch)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs for warmed spatialGrid.querySorted, got %.2f", allocs)
	}
}

func TestPhaseD3HistorySoftMemoryBudgetAndSnapshotSharing(t *testing.T) {
	h := NewHistory(MaxHistorySteps)
	chunk := strings.Repeat("a", 4*1024*1024) // ~4 MiB per scene
	for i := 0; i < 16; i++ {
		h.PushOwned(Scene{
			Version: SceneVersion,
			Elements: []Element{{
				ID:   fmt.Sprintf("big-%02d", i),
				Type: ElementText,
				Text: chunk,
			}},
		})
	}
	if h.PastLen() >= 16 || h.PastLen() < 1 {
		t.Fatalf("expected 32 MiB soft budget to evict older 4 MiB entries while keeping recent ones, got PastLen=%d", h.PastLen())
	}
	if h.EstimatedBytes() > DefaultMaxHistoryBytes {
		t.Fatalf("expected retained bytes <= %d, got %d", DefaultMaxHistoryBytes, h.EstimatedBytes())
	}
	if newest := h.past[h.PastLen()-1].Elements[0].ID; newest != "big-15" {
		t.Fatalf("expected newest entry big-15 retained, got %q", newest)
	}
	for i := h.PastLen(); i < cap(h.past); i++ {
		if h.past[:cap(h.past)][i].Elements != nil {
			t.Fatalf("expected evicted past tail slot %d to be zeroed", i)
		}
	}

	// A single massive scene exceeding 32 MiB must still keep at least 1 undo entry.
	huge := strings.Repeat("z", int(DefaultMaxHistoryBytes)+2*1024*1024)
	h.PushOwned(Scene{
		Version:  SceneVersion,
		Elements: []Element{{ID: "massive", Type: ElementText, Text: huge}},
	})
	if h.PastLen() != 1 || h.past[0].Elements[0].ID != "massive" {
		t.Fatalf("expected single massive entry to remain undoable, got PastLen=%d", h.PastLen())
	}
	if _, ok := h.UndoOwned(DefaultScene()); !ok || h.FutureLen() != 1 {
		t.Fatalf("expected UndoOwned on massive scene to succeed, FutureLen=%d", h.FutureLen())
	}
	h.Reset()
	if h.EstimatedBytes() != 0 {
		t.Fatalf("expected EstimatedBytes=0 after Reset, got %d", h.EstimatedBytes())
	}

	// snapshotScene reuses PenPoint backing storage for stamped elements while isolating slice/field writes.
	pts := []PenPoint{{X: 0, Y: 0}, {X: 12, Y: 18}}
	orig := Scene{
		Version: SceneVersion,
		Elements: []Element{{
			ID:          "pen-1",
			Type:        ElementPen,
			X:           10,
			Y:           20,
			Points:      pts,
			geomVersion: nextElementGeomVersion(),
		}},
	}
	snap := snapshotScene(orig)
	if unsafe.SliceData(snap.Elements) == unsafe.SliceData(orig.Elements) {
		t.Fatal("expected snapshotScene to allocate a distinct Elements backing slice")
	}
	if unsafe.SliceData(snap.Elements[0].Points) != unsafe.SliceData(orig.Elements[0].Points) {
		t.Fatal("expected snapshotScene to structurally share read-only Points backing array for stamped element")
	}
	orig.Elements[0].X = 999
	if snap.Elements[0].X != 10 {
		t.Fatalf("expected snapshot scalar field isolation, got X=%.1f", snap.Elements[0].X)
	}
}

func TestPhaseD3ElementJSONFastPathAndExtraRoundTrip(t *testing.T) {
	fs := 18.0
	cr := 8.0
	nw, nh := 640, 480
	samples := []Element{
		{ID: "r1", Type: ElementRect, X: 1, Y: 2, Width: 100, Height: 50, CornerRadius: &cr, FontSize: &fs, Locked: true, Text: "box"},
		{ID: "r2", Type: ElementRect, X: 0, Y: 0, Width: 20, Height: 20},
		{ID: "e1", Type: ElementEllipse, X: 5, Y: 6, Width: 80, Height: 40, StrokeStyle: StrokeDashed, Opacity: 0.6, Text: "oval"},
		{ID: "d1", Type: ElementDiamond, X: 9, Y: 10, Width: 60, Height: 60, Text: "gate"},
		{ID: "f1", Type: ElementFrame, X: 0, Y: 0, Width: 400, Height: 300},
		{ID: "s1", Type: ElementSticky, X: 12, Y: 14, Width: 200, Height: 180, Tone: StickyMint, Text: "note \"quoted\" } ]"},
		{ID: "t1", Type: ElementText, X: 3, Y: 4, Width: 150, Height: 32, Text: "label"},
		{ID: "p1", Type: ElementPen, X: 10, Y: 20, Width: 50, Height: 30, Points: []PenPoint{{X: 1, Y: 2, Pressure: 0.75, HasPressure: true}, {X: 5, Y: 9}}},
		{ID: "p-empty", Type: ElementPen, X: 0, Y: 0, Width: 10, Height: 10},
		{
			ID:             "a1",
			Type:           ElementArrow,
			X:              10,
			Y:              20,
			Width:          100,
			Height:         50,
			StartPoint:     Point{X: 10, Y: 20},
			EndPoint:       Point{X: 110, Y: 70},
			StartBinding:   &ArrowBinding{ElementID: "r1", Anchor: AnchorRight},
			Routing:        RoutingCurved,
			Label:          "edge",
			StartArrowhead: ArrowheadArrow,
			EndArrowhead:   ArrowheadArrow,
		},
		{ID: "l1", Type: ElementLine, X: 0, Y: 0, Width: 50, Height: 10, StartPoint: Point{X: 0, Y: 0}, EndPoint: Point{X: 50, Y: 10}},
		{ID: "i1", Type: ElementImage, X: 0, Y: 0, Width: 200, Height: 120, SHA256: "ABCDEF01", Alt: "pic", NaturalWidth: &nw, NaturalHeight: &nh},
		{ID: "n1", Type: ElementNoteCard, X: 20, Y: 30, Width: 420, Height: 360, NoteID: "note-9", FolderPath: "Work", Excerpt: "hi", DisplayMode: NoteCardExpanded},
		{ID: "n2", Type: ElementNoteCard, X: 0, Y: 0, Width: 280, Height: 160, NoteID: "note-10"},
	}

	for _, in := range samples {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("Marshal(%s) error: %v", in.ID, err)
		}
		if !jsonObjectHasOnlyCanonicalElementKeys(raw) {
			t.Fatalf("expected %s marshaled JSON to take canonical fast path: %s", in.ID, string(raw))
		}
		var fastEl, mapEl Element
		if err := json.Unmarshal(raw, &fastEl); err != nil {
			t.Fatalf("fast Unmarshal(%s) error: %v", in.ID, err)
		}
		if err := mapEl.unmarshalWithMap(raw); err != nil {
			t.Fatalf("map Unmarshal(%s) error: %v", in.ID, err)
		}
		if !reflect.DeepEqual(fastEl, mapEl) {
			t.Fatalf("fast vs map unmarshal mismatch for %s:\nfast=%+v\nmap =%+v\nraw=%s", in.ID, fastEl, mapEl, string(raw))
		}
	}

	// Required canonical empty keys remain present on the typed marshal fast path.
	penEmptyRaw, _ := json.Marshal(samples[8])
	if !strings.Contains(string(penEmptyRaw), `"points":[]`) {
		t.Fatalf("expected empty pen points array to be preserved, got %s", string(penEmptyRaw))
	}
	lineRaw, _ := json.Marshal(samples[10])
	if !strings.Contains(string(lineRaw), `"startBinding":null`) || !strings.Contains(string(lineRaw), `"endBinding":null`) {
		t.Fatalf("expected null connector bindings to be preserved, got %s", string(lineRaw))
	}

	// Fast-path scanner itself performs zero allocations.
	sampleRaw, _ := json.Marshal(samples[9])
	scanAllocs := testing.AllocsPerRun(100, func() {
		if !jsonObjectHasOnlyCanonicalElementKeys(sampleRaw) {
			t.Fatal("expected canonical fast path hit")
		}
	})
	if scanAllocs != 0 {
		t.Fatalf("expected 0 allocs in jsonObjectHasOnlyCanonicalElementKeys, got %.2f", scanAllocs)
	}

	// Unknown Extra keys (including case-variant key "TEXT") round-trip intact via compatibility path.
	withExtraRaw := []byte(`{"id":"ext-1","type":"rect","x":5,"y":6,"width":80,"height":40,"text":"real","TEXT":"upper-ext","customMeta":{"rev":3,"tags":["a","b"]}}`)
	if jsonObjectHasOnlyCanonicalElementKeys(withExtraRaw) {
		t.Fatal("expected JSON with unknown/case-variant keys to bypass fast path")
	}
	var decoded Element
	if err := json.Unmarshal(withExtraRaw, &decoded); err != nil {
		t.Fatalf("Unmarshal(withExtra) error: %v", err)
	}
	if decoded.Text != "real" || string(decoded.Extra["TEXT"]) != `"upper-ext"` {
		t.Fatalf("unexpected decoded text/Extra: text=%q extra=%v", decoded.Text, decoded.Extra)
	}
	reencoded, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("Marshal(withExtra) error: %v", err)
	}
	var redecoded Element
	if err := json.Unmarshal(reencoded, &redecoded); err != nil {
		t.Fatalf("re-Unmarshal(withExtra) error: %v", err)
	}
	if !reflect.DeepEqual(decoded, redecoded) {
		t.Fatalf("Extra round-trip mismatch: got %+v, want %+v", redecoded.Extra, decoded.Extra)
	}

	// Legacy aliases and non-binding null fields fall back with identical normalization.
	legacyRaw := []byte(`{"id":"leg-1","type":"arrow","width":null,"curve":"curved","startArrow":true,"endArrow":"none"}`)
	if jsonObjectHasOnlyCanonicalElementKeys(legacyRaw) {
		t.Fatal("expected legacy alias JSON to take map fallback path")
	}
	var legFast, legMap Element
	if err := json.Unmarshal(legacyRaw, &legFast); err != nil {
		t.Fatalf("Unmarshal(legacy) error: %v", err)
	}
	if err := legMap.unmarshalWithMap(legacyRaw); err != nil {
		t.Fatalf("unmarshalWithMap(legacy) error: %v", err)
	}
	if !reflect.DeepEqual(legFast, legMap) {
		t.Fatalf("legacy mismatch: got %+v, want %+v", legFast, legMap)
	}
}

func TestPhaseD3ExpandedNoteCardZoomWidthHold(t *testing.T) {
	baseTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	now := baseTime
	var invalidations atomic.Int32
	cv := New(contracts.WhiteboardDeps{
		Invalidate: func() { invalidations.Add(1) },
	})
	cv.nowFn = func() time.Time { return now }
	cv.LoadScene("wb-zoom-card", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1.0},
		Elements: []Element{{
			ID:          "nc-1",
			Type:        ElementNoteCard,
			X:           40,
			Y:           40,
			Width:       420,
			Height:      360,
			NoteID:      "note-1",
			Title:       "Spec",
			DisplayMode: NoteCardExpanded,
		}},
	})
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-zoom-card"})
		})
	}, 1024, 768, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	if got := cv.expandedBodyHeld["nc-1"]; got != 420 {
		t.Fatalf("expected settled expanded card width 420, got %.1f", got)
	}

	// Pinch zoom changes outer card width while holding body layout width steady inside settle window.
	now = now.Add(20 * time.Millisecond)
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputZoom, Scale: 1.25, X: 200, Y: 200})
	tt.Frame()
	if got, held := cv.expandedNoteCardBodyWidth("nc-1", 525, cv.noteZoomGestureActive(now)); !held || got != 420 {
		t.Fatalf("expected body width held at 420 during active zoom, got width=%.1f held=%v", got, held)
	}
	cv.mu.Lock()
	timerArmed := cv.zoomSettleTimer != nil
	cv.mu.Unlock()
	if !timerArmed {
		t.Fatal("expected settle redraw timer to be scheduled while held width differs from target")
	}

	// After the 160ms settle window elapses, layout snaps cleanly to the exact zoomed width.
	now = now.Add(noteCardZoomSettleWindow + 10*time.Millisecond)
	tt.Frame()
	if got := cv.expandedBodyHeld["nc-1"]; math.Abs(float64(got-525)) > 0.5 {
		t.Fatalf("expected settled body width 525 after zoom ends, got %.1f", got)
	}
	cv.stopZoomSettleTimer()

	// A card first appearing mid-zoom starts quantized to a 64pt bucket.
	now = now.Add(10 * time.Millisecond)
	cv.recordZoomGesture()
	if got, held := cv.expandedNoteCardBodyWidth("nc-new", 460, cv.noteZoomGestureActive(now)); !held || got != 448 {
		t.Fatalf("expected unseen mid-zoom card width quantized to 448, got %.1f held=%v", got, held)
	}
}

func TestPhaseD3MarkDirtyLockFreeSnapshotAndFlushSaveAsync(t *testing.T) {
	// 1. Verify cv.mu is not held while markDirty reads cachedNotesIndex().
	var listNotesCalled atomic.Bool
	var cvRef *Canvas
	cvLock := New(contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary {
			listNotesCalled.Store(true)
			if !cvRef.Dirty() {
				t.Error("expected Dirty() to already be true and lock-acquirable inside ListNotes")
			}
			return []noteops.NoteSummary{{ID: "n1", Title: "Alpha"}}
		},
		SaveWhiteboard: func(id string, _ contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			return &model.Whiteboard{ID: id}, nil
		},
	})
	cvRef = cvLock
	cvLock.autosaveDelay = time.Hour
	cvLock.LoadScene("wb-lock", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{Zoom: 1},
		Elements: []Element{{ID: "nc1", Type: ElementNoteCard, NoteID: "n1", Width: 280, Height: 160}},
	})
	cvLock.markDirty()
	if !listNotesCalled.Load() {
		t.Fatal("expected ListNotes to be queried outside cv.mu.Lock during markDirty for board with noteCard")
	}
	if err := cvLock.FlushSave(); err != nil {
		t.Fatalf("FlushSave failed: %v", err)
	}

	// 2. Verify FlushSaveAsync serializes saves, coalesces queued updates for the same board,
	// persists across a subsequent board load, and synchronizes cleanly with FlushSave().
	type savedRecord struct {
		wbID string
		x    float64
	}
	var (
		recMu         sync.Mutex
		records       []savedRecord
		inFlight      atomic.Int32
		maxConcurrent atomic.Int32
	)
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var firstOnce sync.Once

	cv := New(contracts.WhiteboardDeps{
		SaveWhiteboard: func(id string, payload contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			firstOnce.Do(func() {
				close(firstStarted)
				<-releaseFirst
			})
			parsed := ParseScene(payload.SceneJSON)
			var x float64
			if len(parsed.Elements) > 0 {
				x = parsed.Elements[0].X
			}
			recMu.Lock()
			records = append(records, savedRecord{wbID: id, x: x})
			recMu.Unlock()
			inFlight.Add(-1)
			return &model.Whiteboard{ID: id}, nil
		},
	})
	cv.autosaveDelay = time.Hour
	cv.LoadScene("wb-1", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{Zoom: 1},
		Elements: []Element{{ID: "r1", Type: ElementRect, X: 10, Y: 0, Width: 60, Height: 40}},
	})

	// Kick off first async flush and hold worker inside SaveWhiteboard.
	cv.scene.Elements[0].X = 100
	cv.markDirty()
	cv.FlushSaveAsync()
	<-firstStarted

	// Enqueue three rapid updates while the first write is in flight; they must coalesce to X=400.
	for _, x := range []float64{200, 300, 400} {
		cv.scene.Elements[0].X = x
		cv.markDirty()
		cv.FlushSaveAsync()
	}

	// Switching boards immediately after FlushSaveAsync must still flush wb-1's coalesced X=400 snapshot.
	cv.LoadScene("wb-2", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{Zoom: 1},
		Elements: []Element{{ID: "r2", Type: ElementRect, X: 55, Y: 0, Width: 60, Height: 40}},
	})
	cv.scene.Elements[0].X = 77
	cv.markDirty()
	cv.FlushSaveAsync()

	flushDone := make(chan error, 1)
	go func() {
		flushDone <- cv.FlushSave()
	}()

	select {
	case err := <-flushDone:
		t.Fatalf("expected FlushSave to wait for in-flight async save worker before returning (err=%v)", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(releaseFirst)
	if err := <-flushDone; err != nil {
		t.Fatalf("FlushSave returned unexpected error: %v", err)
	}
	if maxConcurrent.Load() != 1 {
		t.Fatalf("expected strictly serialized async saves (maxConcurrent=1), got %d", maxConcurrent.Load())
	}
	if cv.Dirty() {
		t.Fatal("expected Dirty() to be false after async worker and FlushSave drained")
	}

	recMu.Lock()
	defer recMu.Unlock()
	want := []savedRecord{
		{wbID: "wb-1", x: 100},
		{wbID: "wb-1", x: 400},
		{wbID: "wb-2", x: 77},
	}
	if !reflect.DeepEqual(records, want) {
		t.Fatalf("unexpected serialized/coalesced save order: got %+v, want %+v", records, want)
	}
}

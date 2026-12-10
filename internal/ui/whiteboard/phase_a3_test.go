package whiteboard

import (
	"fmt"
	"strings"
	"testing"
	"unsafe"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestPhaseA3DotGridNormalizedTileLRU(t *testing.T) {
	col := ui.RGBA(120, 120, 128, 0.35)
	b1 := getDotGridTile(col, 2.0)
	b2 := getDotGridTile(col, 2.0)
	if b1 == nil || b1 != b2 {
		t.Fatal("expected identical cached normalized dot-grid bitmap for same color and scale")
	}
	for i := 0; i < maxDotGridTileEntries+8; i++ {
		c := ui.RGBA(uint8(i*7), uint8(i*11), uint8(i*13), 0.4)
		if bmp := getDotGridTile(c, 2.0); bmp == nil {
			t.Fatalf("expected non-nil dot-grid bitmap at index %d", i)
		}
	}
	dotGridTileMu.Lock()
	n := dotGridTileLRU.Len()
	mapN := len(dotGridTileCache)
	dotGridTileMu.Unlock()
	if n != maxDotGridTileEntries || mapN != maxDotGridTileEntries {
		t.Fatalf("expected dot-grid tile LRU bounded at %d, got list=%d map=%d", maxDotGridTileEntries, n, mapN)
	}
}

func TestPhaseA3LazyPointerDownUndoAndOwnedSwap(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-lazy", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "r1", Type: ElementRect, X: 100, Y: 100, Width: 80, Height: 60, StrokeColor: "ink", StrokeWidth: 2, Opacity: 1},
		},
	})

	// Bare click must not clone the scene on pointer-down.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 140, Y: 130})
	if cv.drag == nil {
		t.Fatal("expected dragMove state on rect pointer-down")
	}
	if cv.drag.hasSnapshot || cv.drag.snapshot.Elements != nil || cv.drag.origElems != nil {
		t.Fatal("expected zero eager scene or origElems clone on bare pointer-down")
	}
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 140, Y: 130})
	if cv.CanUndo() {
		t.Fatal("expected bare click not to push undo snapshot")
	}

	// Dragging clones lazily before first mutation, commits on release, and Undo/Redo swap slice ownership.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 140, Y: 130})
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 220, Y: 130})
	if !cv.drag.hasSnapshot || cv.drag.snapshot.Elements == nil {
		t.Fatal("expected lazy undo snapshot once dragMove mutates element")
	}
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 220, Y: 130})
	if !cv.CanUndo() {
		t.Fatal("expected committed drag to push undo snapshot")
	}

	movedPtr := unsafe.SliceData(cv.scene.Elements)
	cv.Undo()
	if cv.scene.Elements[0].X != 100 {
		t.Fatalf("expected Undo to restore X=100, got %.1f", cv.scene.Elements[0].X)
	}
	if unsafe.SliceData(cv.history.future[0].Elements) != movedPtr {
		t.Fatal("expected Canvas.Undo to transfer current scene slice ownership into redo stack without cloning")
	}
	restoredPtr := unsafe.SliceData(cv.scene.Elements)
	cv.Redo()
	if unsafe.SliceData(cv.history.past[0].Elements) != restoredPtr {
		t.Fatal("expected Canvas.Redo to transfer current scene slice ownership into undo stack without cloning")
	}
}

func TestPhaseA3PenPathGeomVersionFastPathAndVertexBudget(t *testing.T) {
	makePts := func(n int) []PenPoint {
		pts := make([]PenPoint, n)
		for i := range pts {
			pts[i] = PenPoint{X: float64(i) * 2, Y: float64(i%5) * 3, Pressure: 0.5, HasPressure: true}
		}
		return pts
	}
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-pen-fast", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "p1", Type: ElementPen, StrokeColor: "ink", StrokeWidth: 3, Opacity: 1, Points: makePts(64)},
		},
	})
	el := &cv.scene.Elements[0]
	if el.geomVersion == 0 {
		t.Fatal("expected LoadScene to stamp non-zero geomVersion")
	}
	cv.penCache.sceneVersion = cv.sceneVersion
	p1 := cachedElementPenPathForCanvas(&cv.penCache, el)
	if p1 == nil {
		t.Fatal("expected non-nil pen path")
	}
	// Unrelated sceneVersion bump still hits via geomVersion without rehashing.
	cv.bumpSceneVersion()
	cv.penCache.sceneVersion = cv.sceneVersion
	if got := cachedElementPenPathForCanvas(&cv.penCache, el); got != p1 {
		t.Fatal("expected geomVersion fast path to reuse cached path across unrelated sceneVersion bump")
	}
	// Vertex-budget LRU eviction stays at or under maxPenPathCacheVertices when >1 entry exists.
	var cache canvasPenPathCache
	for i := 0; i < 6; i++ {
		e := &penFastEntry{id: fmt.Sprintf("e-%d", i), vertices: 80_000}
		if cache.entries == nil {
			cache.entries = make(map[string]*penFastEntry)
		}
		cache.entries[e.id] = e
		cache.pushFront(e)
		cache.totalVertices += e.vertices
		cache.evictIfNeeded()
	}
	if cache.totalVertices > maxPenPathCacheVertices {
		t.Fatalf("expected totalVertices <= %d, got %d", maxPenPathCacheVertices, cache.totalVertices)
	}
	if _, ok := cache.entries["e-0"]; ok {
		t.Fatal("expected oldest LRU pen entry e-0 to be evicted")
	}
	if _, ok := cache.entries["e-5"]; !ok {
		t.Fatal("expected newest LRU pen entry e-5 to remain cached")
	}
}

func TestPhaseA3BoundConnectorsAdjacencyAndNotesVersionBypass(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-adj", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "a", Type: ElementRect, X: 0, Y: 0, Width: 100, Height: 60},
			{ID: "b", Type: ElementRect, X: 300, Y: 0, Width: 100, Height: 60},
			{
				ID:           "c1",
				Type:         ElementArrow,
				StartBinding: &ArrowBinding{ElementID: "a", Anchor: AnchorRight},
				EndBinding:   &ArrowBinding{ElementID: "b", Anchor: AnchorLeft},
			},
		},
	})
	byID := cv.cachedElementsPtrByID()
	adj := cv.cachedBoundConnectors()
	if len(adj["a"]) != 1 || adj["a"][0] != "c1" {
		t.Fatalf("unexpected boundConnectors[a]: %v", adj["a"])
	}
	byID["a"].X = 80
	SyncBoundConnectorsWithIndex(cv.scene.Elements, byID, adj, map[string]bool{"a": true})
	cv.bumpSceneGeometryVersion()
	if byID["c1"].StartPoint.X != 180 {
		t.Fatalf("expected bound arrow StartPoint.X=180, got %.1f", byID["c1"].StartPoint.X)
	}

	list := []noteops.NoteSummary{{ID: "n1", Title: "Initial"}}
	cv.deps.ListNotes = func() []noteops.NoteSummary { return list }
	m1 := cv.cachedNotesIndexVersioned(7)
	if m1["n1"].Title != "Initial" {
		t.Fatalf("unexpected initial title: %q", m1["n1"].Title)
	}
	// Mutating list in-place while holding NotesVersion constant proves the hash scan is skipped in O(1).
	list[0].Title = "MutatedWithoutVersionBump"
	m2 := cv.cachedNotesIndexVersioned(7)
	if m2["n1"].Title != "Initial" {
		t.Fatalf("expected versioned cache hit bypassing full-list stamp hash, got %q", m2["n1"].Title)
	}
	m3 := cv.cachedNotesIndexVersioned(8)
	if m3["n1"].Title != "MutatedWithoutVersionBump" {
		t.Fatalf("expected version bump to refresh notes index, got %q", m3["n1"].Title)
	}
}

func TestPhaseA3ThumbnailSVGSkipsHeavyPenPass(t *testing.T) {
	pts := make([]PenPoint, 4500)
	for i := range pts {
		pts[i] = PenPoint{X: float64(i), Y: float64(i % 17), Pressure: 0.5, HasPressure: true}
	}
	onlyPen := Scene{
		Version:  SceneVersion,
		Viewport: Viewport{Zoom: 1},
		Elements: []Element{{ID: "p1", Type: ElementPen, StrokeColor: "ink", StrokeWidth: 2, Opacity: 1, Points: pts}},
	}
	if got := SceneToThumbnailSVG(onlyPen, nil); got != "" {
		t.Fatalf("expected empty thumbnail fallback for >4000 pen-only points, got %d bytes", len(got))
	}
	mixed := Scene{
		Version:  SceneVersion,
		Viewport: Viewport{Zoom: 1},
		Elements: []Element{
			onlyPen.Elements[0],
			{ID: "r1", Type: ElementRect, X: 10, Y: 20, Width: 100, Height: 50, StrokeColor: "ink", StrokeWidth: 2, Opacity: 1},
		},
	}
	got := SceneToThumbnailSVG(mixed, nil)
	if !strings.Contains(got, "<svg") || strings.Contains(got, "<path") {
		t.Fatalf("expected compact rect-only thumbnail SVG without pen <path>, got: %s", got)
	}
}

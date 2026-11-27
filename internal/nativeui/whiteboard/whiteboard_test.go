package whiteboard

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }
func strPtr(v string) *string     { return &v }

func makeTestPNGBytes(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}

func makeRichSampleScene(noteID1, noteID2 string) Scene {
	return Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "frame_1",
				Type:        ElementFrame,
				X:           40,
				Y:           60,
				Width:       500,
				Height:      320,
				StrokeColor: "ink",
				FillColor:   "transparent",
				StrokeWidth: 1.5,
				StrokeStyle: StrokeDashed,
				Opacity:     1,
				Title:       "产品架构画框",
			},
			{
				ID:           "rect_1",
				Type:         ElementRect,
				X:            80,
				Y:            110,
				Width:        160,
				Height:       90,
				StrokeColor:  "#336df4",
				FillColor:    "tint-blue",
				StrokeWidth:  2,
				StrokeStyle:  StrokeSolid,
				Opacity:      1,
				CornerRadius: floatPtr(12),
				Text:         "核心引擎",
			},
			{
				ID:          "ellipse_1",
				Type:        ElementEllipse,
				X:           320,
				Y:           110,
				Width:       140,
				Height:      90,
				StrokeColor: "#10b981",
				FillColor:   "tint-green",
				StrokeWidth: 2,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				Text:        "GPU 渲染",
			},
			{
				ID:          "diamond_1",
				Type:        ElementDiamond,
				X:           80,
				Y:           240,
				Width:       140,
				Height:      96,
				StrokeColor: "#d97706",
				FillColor:   "tint-amber",
				StrokeWidth: 2,
				StrokeStyle: StrokeDashed,
				Opacity:     0.95,
				Text:        "决策节点",
			},
			{
				ID:          "sticky_1",
				Type:        ElementSticky,
				X:           260,
				Y:           230,
				Width:       190,
				Height:      130,
				StrokeColor: "ink",
				FillColor:   "transparent",
				StrokeWidth: 1,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				Tone:        StickySun,
				Text:        "Quiet.md 原生白板便签\n支持多行中文排版",
			},
			{
				ID:          "text_1",
				Type:        ElementText,
				X:           580,
				Y:           60,
				Width:       200,
				Height:      36,
				StrokeColor: "ink",
				FillColor:   "transparent",
				StrokeWidth: 2,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				FontSize:    floatPtr(18),
				Text:        "Mote Canvas v1",
			},
			{
				ID:          "pen_1",
				Type:        ElementPen,
				X:           580,
				Y:           120,
				Width:       150,
				Height:      60,
				StrokeColor: "#e11d48",
				FillColor:   "transparent",
				StrokeWidth: 3,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				Points: []PenPoint{
					{X: 0, Y: 30, Pressure: 0.25, HasPressure: true},
					{X: 30, Y: 10, Pressure: 0.65, HasPressure: true},
					{X: 70, Y: 50, Pressure: 0.85, HasPressure: true},
					{X: 110, Y: 15, Pressure: 0.60, HasPressure: true},
					{X: 145, Y: 35, Pressure: 0.20, HasPressure: true},
				},
			},
			{
				ID:             "arrow_1",
				Type:           ElementArrow,
				X:              240,
				Y:              155,
				Width:          80,
				Height:         1,
				StrokeColor:    "#336df4",
				FillColor:      "transparent",
				StrokeWidth:    2,
				StrokeStyle:    StrokeSolid,
				Opacity:        1,
				StartPoint:     Point{X: 240, Y: 155},
				EndPoint:       Point{X: 320, Y: 155},
				StartBinding:   &ArrowBinding{ElementID: "rect_1", Anchor: AnchorRight},
				EndBinding:     &ArrowBinding{ElementID: "ellipse_1", Anchor: AnchorLeft},
				Routing:        RoutingCurved,
				Label:          "实时管线",
				StartArrowhead: ArrowheadNone,
				EndArrowhead:   ArrowheadArrow,
			},
			{
				ID:             "line_1",
				Type:           ElementLine,
				X:              220,
				Y:              288,
				Width:          40,
				Height:         1,
				StrokeColor:    "#64748b",
				FillColor:      "transparent",
				StrokeWidth:    2,
				StrokeStyle:    StrokeDashed,
				Opacity:        1,
				StartPoint:     Point{X: 220, Y: 288},
				EndPoint:       Point{X: 260, Y: 288},
				Routing:        RoutingStraight,
				StartArrowhead: ArrowheadNone,
				EndArrowhead:   ArrowheadNone,
			},
			{
				ID:            "img_1",
				Type:          ElementImage,
				X:             580,
				Y:             200,
				Width:         160,
				Height:        110,
				StrokeColor:   "ink",
				FillColor:     "transparent",
				StrokeWidth:   1,
				StrokeStyle:   StrokeSolid,
				Opacity:       1,
				SHA256:        "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				Alt:           "架构示意图.png",
				NaturalWidth:  intPtr(320),
				NaturalHeight: intPtr(220),
			},
			{
				ID:          "note_compact_1",
				Type:        ElementNoteCard,
				X:           580,
				Y:           330,
				Width:       NoteCardCompactWidth,
				Height:      NoteCardCompactHeight,
				StrokeColor: "ink",
				FillColor:   "paper",
				StrokeWidth: 1,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				NoteID:      noteID1,
				Title:       "架构设计笔记",
				FolderPath:  "研发/白板",
				Excerpt:     "纯原生 Go + MyGo GPU 渲染管线，零 WebView 依赖。",
				DisplayMode: NoteCardCompact,
			},
			{
				ID:          "note_expanded_1",
				Type:        ElementNoteCard,
				X:           890,
				Y:           60,
				Width:       NoteCardExpandedDefaultWidth,
				Height:      NoteCardExpandedDefaultHeight,
				StrokeColor: "ink",
				FillColor:   "paper",
				StrokeWidth: 1,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				NoteID:      noteID2,
				Title:       "实时可编辑笔记卡",
				FolderPath:  "研发/规范",
				Excerpt:     "展开后可直接编辑 Tiptap JSON 正文并防抖落盘。",
				DisplayMode: NoteCardExpanded,
			},
		},
	}
}

func TestSceneJSONv1RoundTripAndCLIInterop(t *testing.T) {
	// 1. All 11 element types + unknown extension fields + connector aliases round-trip.
	rawInput := json.RawMessage(`{
		"version": 1,
		"viewport": {"x": -120.5, "y": 48.25, "zoom": 1.5},
		"futureSceneFlag": {"enabled": true},
		"elements": [
			{
				"id": "arrow_alias",
				"type": "arrow",
				"x": 10, "y": 20, "width": 100, "height": 40,
				"strokeColor": "#336df4", "fillColor": "transparent",
				"strokeWidth": 2, "strokeStyle": "dashed", "opacity": 0.9,
				"startPoint": {"x": 10, "y": 20},
				"endPoint": {"x": 110, "y": 60},
				"startBinding": {"elementId": "rect_1", "anchor": "right"},
				"endBinding": {"elementId": "ellipse_1", "anchor": "left"},
				"curve": "curved",
				"startArrow": true,
				"endArrow": "arrow",
				"label": "依赖流",
				"customExtension": {"owner": "mcp", "rev": 7}
			}
		]
	}`)

	parsed := ParseScene(rawInput)
	if parsed.Version != 1 || parsed.Viewport.Zoom != 1.5 || parsed.Viewport.X != -120.5 {
		t.Fatalf("unexpected viewport/version: %+v", parsed)
	}
	if len(parsed.Elements) != 1 {
		t.Fatalf("expected 1 element, got %d", len(parsed.Elements))
	}
	ar := parsed.Elements[0]
	if ar.Routing != RoutingCurved || ar.StartArrowhead != ArrowheadArrow || ar.EndArrowhead != ArrowheadArrow {
		t.Fatalf("alias fields not normalized: routing=%s start=%s end=%s", ar.Routing, ar.StartArrowhead, ar.EndArrowhead)
	}

	reencoded, err := MarshalScene(parsed)
	if err != nil {
		t.Fatalf("MarshalScene failed: %v", err)
	}
	if !strings.Contains(string(reencoded), `"futureSceneFlag"`) || !strings.Contains(string(reencoded), `"customExtension"`) {
		t.Fatalf("unknown extension fields lost during round-trip: %s", string(reencoded))
	}

	// Full 11-element round-trip.
	rich := makeRichSampleScene("note-1", "note-2")
	richRaw, err := MarshalScene(rich)
	if err != nil {
		t.Fatalf("MarshalScene(rich) error: %v", err)
	}
	richDecoded := ParseScene(richRaw)
	if len(richDecoded.Elements) != len(rich.Elements) {
		t.Fatalf("element count mismatch: got %d, want %d", len(richDecoded.Elements), len(rich.Elements))
	}
	if count := model.CountWhiteboardElements(richRaw); count != len(rich.Elements) {
		t.Fatalf("model.CountWhiteboardElements = %d, want %d", count, len(rich.Elements))
	}
	attached := model.ExtractWhiteboardAttachedNoteIDs(richRaw)
	if len(attached) != 2 || attached[0] != "note-1" || attached[1] != "note-2" {
		t.Fatalf("ExtractWhiteboardAttachedNoteIDs = %v, want [note-1 note-2]", attached)
	}

	// 2. Real backend noteops.Service CLI `board attach` interop test!
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer store.Close()

	broker := events.NewBroker()
	svc := noteops.NewService(store, broker)

	createdNote, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "CLI 附加笔记",
		Content: "来自后端 CLI `mote board attach` 的正文内容",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	wb, err := svc.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "互操作测试白板",
		SceneJSON: richRaw,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}

	// Simulate CLI `mote board attach` adding a noteCard via backend noteops.
	wbAfterAttach, err := svc.AttachNoteToWhiteboard(ctx, wb.ID, noteops.AttachNoteToWhiteboardInput{
		NoteID:      createdNote.ID,
		DisplayMode: "compact",
	})
	if err != nil {
		t.Fatalf("AttachNoteToWhiteboard: %v", err)
	}

	// Parse backend-generated JSON in our native whiteboard engine.
	fromBackend := ParseScene(wbAfterAttach.SceneJSON)
	foundAttached := false
	for _, el := range fromBackend.Elements {
		if el.Type == ElementNoteCard && el.NoteID == createdNote.ID {
			foundAttached = true
			if el.Title != "CLI 附加笔记" || el.DisplayMode != NoteCardCompact {
				t.Fatalf("unexpected CLI attached noteCard: %+v", el)
			}
		}
	}
	if !foundAttached {
		t.Fatalf("CLI attached noteCard %s missing after ParseScene", createdNote.ID)
	}

	// Re-save scene + generated thumbnail SVG back into noteops.Service (validates thumbnail XSS & scene rules!).
	nextRaw, err := MarshalScene(fromBackend)
	if err != nil {
		t.Fatalf("MarshalScene after backend attach: %v", err)
	}
	thumb := SceneToThumbnailSVG(fromBackend, nil)
	if thumb == "" {
		t.Fatalf("expected non-empty thumbnail SVG")
	}
	updatedWB, err := svc.UpdateWhiteboard(ctx, wb.ID, noteops.UpdateWhiteboardInput{
		SceneJSON:    &nextRaw,
		ThumbnailSVG: &thumb,
	})
	if err != nil {
		t.Fatalf("UpdateWhiteboard with native SceneJSON + ThumbnailSVG failed: %v", err)
	}
	if updatedWB.ElementCount != len(fromBackend.Elements) {
		t.Fatalf("updated ElementCount = %d, want %d", updatedWB.ElementCount, len(fromBackend.Elements))
	}
}

func TestFreehandPressureOutlineAndHitTesting(t *testing.T) {
	// 1. Single point produces valid circular ink dot outline.
	dotOutline := GetStrokeOutline([]PenPoint{{X: 10, Y: 10, Pressure: 0.5}}, DefaultFreehandOptions(3, true))
	if len(dotOutline) < 8 {
		t.Fatalf("expected >=8 outline points for ink dot, got %d", len(dotOutline))
	}

	// 2. Variable stylus pressure stroke produces wider stroke where pressure is higher.
	pts := []PenPoint{
		{X: 0, Y: 0, Pressure: 0.15, HasPressure: true},
		{X: 25, Y: 4, Pressure: 0.35, HasPressure: true},
		{X: 50, Y: 8, Pressure: 0.90, HasPressure: true},
		{X: 75, Y: 10, Pressure: 0.85, HasPressure: true},
		{X: 100, Y: 12, Pressure: 0.20, HasPressure: true},
	}
	if !HasRealStylusPressure(pts) {
		t.Fatalf("expected HasRealStylusPressure to be true")
	}
	el := Element{
		ID:          "pen_test",
		Type:        ElementPen,
		X:           100,
		Y:           100,
		Width:       100,
		Height:      12,
		StrokeWidth: 4,
		Points:      pts,
	}
	outline := GetElementPenOutline(el)
	if len(outline) < 12 {
		t.Fatalf("expected rich closed outline polygon (>=12 pts), got %d", len(outline))
	}
	for i, pt := range outline {
		if math.IsNaN(pt.X) || math.IsNaN(pt.Y) || math.IsInf(pt.X, 0) || math.IsInf(pt.Y, 0) {
			t.Fatalf("non-finite outline coordinate at %d: %+v", i, pt)
		}
	}

	path := BuildPenPath(outline, el.X, el.Y)
	if !path.Contains(150, 108) {
		t.Fatalf("expected ui.Path.Contains(150, 108) to hit pen stroke interior")
	}
	if path.Contains(400, 400) {
		t.Fatalf("expected ui.Path.Contains(400, 400) to miss pen stroke")
	}

	svgD := OutlineToSVGPath(outline, el.X, el.Y)
	if !strings.HasPrefix(svgD, "M ") || !strings.HasSuffix(svgD, " Z") {
		t.Fatalf("expected closed SVG path M ... Z, got %q", svgD)
	}
}

func TestGeometryAnchorsFrameChildrenMarqueeAndSmartPlacement(t *testing.T) {
	// 1. Coordinate transform & pointer-anchored zoom invariance.
	vp := Viewport{X: 40, Y: -20, Zoom: 1.25}
	local := Point{X: 300, Y: 220}
	worldBefore := ScreenToWorld(local, vp)
	vpZoomed := ZoomAroundPoint(vp, 2.5, local)
	worldAfter := ScreenToWorld(local, vpZoomed)
	if math.Abs(worldBefore.X-worldAfter.X) > 1e-6 || math.Abs(worldBefore.Y-worldAfter.Y) > 1e-6 {
		t.Fatalf("zoom did not preserve anchor point: before=%+v after=%+v", worldBefore, worldAfter)
	}

	// 2. 8-way resize with Shift aspect lock.
	orig := RectBounds{X: 100, Y: 100, Width: 200, Height: 100}
	resized := ApplyResize(orig, HandleSE, 100, 10, true, 24, 24)
	if math.Abs((resized.Width/resized.Height)-2.0) > 1e-4 {
		t.Fatalf("Shift aspect lock failed: w=%.2f h=%.2f", resized.Width, resized.Height)
	}

	// 3. 5-anchor snapping & live bound connector tracking when dragging a node.
	scene := makeRichSampleScene("n1", "n2")
	hit := FindNearestAnchor(Point{X: 243, Y: 152}, scene.Elements, nil, 20)
	if hit == nil || hit.ElementID != "rect_1" || hit.Anchor != AnchorRight {
		t.Fatalf("expected snap to rect_1 right anchor, got %+v", hit)
	}

	// Move rect_1 by (+60, +40) and verify arrow_1's startPoint follows!
	for i := range scene.Elements {
		if scene.Elements[i].ID == "rect_1" {
			scene.Elements[i].X += 60
			scene.Elements[i].Y += 40
		}
	}
	SyncBoundConnectors(scene.Elements, map[string]bool{"rect_1": true})
	var movedArrow Element
	for _, el := range scene.Elements {
		if el.ID == "arrow_1" {
			movedArrow = el
		}
	}
	if math.Abs(movedArrow.StartPoint.X-300) > 1e-6 || math.Abs(movedArrow.StartPoint.Y-195) > 1e-6 {
		t.Fatalf("bound arrow startPoint did not follow moved rect_1: got %+v, want (300, 195)", movedArrow.StartPoint)
	}

	// 4. Frame enclosed children detection.
	frame := scene.Elements[0]
	children := ElementsInsideFrame(frame, scene.Elements)
	childSet := make(map[string]bool, len(children))
	for _, id := range children {
		childSet[id] = true
	}
	for _, expected := range []string{"rect_1", "ellipse_1", "diamond_1", "sticky_1"} {
		if !childSet[expected] {
			t.Fatalf("expected %s to be enclosed in frame_1; children=%v", expected, children)
		}
	}
	if childSet["text_1"] || childSet["note_compact_1"] {
		t.Fatalf("external elements should not be inside frame_1; children=%v", children)
	}

	// 5. Marquee intersection.
	inBox := ElementsInMarquee(RectBounds{X: 570, Y: 50, Width: 220, Height: 270}, scene.Elements)
	inSet := make(map[string]bool, len(inBox))
	for _, id := range inBox {
		inSet[id] = true
	}
	if !inSet["text_1"] || !inSet["pen_1"] || !inSet["img_1"] {
		t.Fatalf("marquee intersection missed expected elements: %v", inBox)
	}

	// 6. Alignment guides.
	dx, dy, guides := ComputeAlignmentGuides(
		RectBounds{X: 82, Y: 400, Width: 120, Height: 60},
		scene.Elements,
		map[string]bool{},
		6,
	)
	if len(guides) == 0 || math.Abs(dx) > 6 {
		t.Fatalf("expected vertical alignment guide near x=80; got dx=%.2f dy=%.2f guides=%+v", dx, dy, guides)
	}

	// 7. Non-overlapping smart placement around blocking cards.
	blocker := Element{
		ID:     "card_0",
		Type:   ElementNoteCard,
		X:      80,
		Y:      80,
		Width:  NoteCardCompactWidth,
		Height: NoteCardCompactHeight,
	}
	placed := []Element{blocker}
	pref := Point{X: 80, Y: 80}
	for i := 1; i <= 10; i++ {
		pos := FindNonOverlappingPosition(placed, NoteCardCompactWidth, NoteCardCompactHeight, &pref)
		cand := RectBounds{X: pos.X, Y: pos.Y, Width: NoteCardCompactWidth, Height: NoteCardCompactHeight}
		for _, ex := range placed {
			exBox := RectBounds{X: ex.X, Y: ex.Y, Width: ex.Width, Height: ex.Height}
			if rectsOverlapMargin(cand, exBox, 1) {
				t.Fatalf("card %d placed at %+v overlaps existing card %s (%+v)", i, cand, ex.ID, exBox)
			}
		}
		placed = append(placed, Element{
			ID:     NewElementID("note"),
			Type:   ElementNoteCard,
			X:      pos.X,
			Y:      pos.Y,
			Width:  NoteCardCompactWidth,
			Height: NoteCardCompactHeight,
		})
	}
}

func TestHistory100StepsAndCoalescing(t *testing.T) {
	h := NewHistory(MaxHistorySteps)
	cur := DefaultScene()

	// Push 120 immutable steps; stack must retain only the latest 100.
	for i := 1; i <= 120; i++ {
		h.Push(cur)
		cur.Elements = append(cur.Elements, Element{
			ID:     NewElementID("r"),
			Type:   ElementRect,
			X:      float64(i * 10),
			Y:      0,
			Width:  40,
			Height: 40,
		})
	}
	if h.PastLen() != 100 {
		t.Fatalf("expected history cap 100, got %d", h.PastLen())
	}

	// Undo 100 times -> back to 20 elements.
	for i := 0; i < 100; i++ {
		var ok bool
		cur, ok = h.Undo(cur)
		if !ok {
			t.Fatalf("undo failed early at step %d", i)
		}
	}
	if len(cur.Elements) != 20 {
		t.Fatalf("expected 20 elements after 100 undos from 120, got %d", len(cur.Elements))
	}
	if h.CanUndo() {
		t.Fatalf("expected CanUndo() == false after exhausting 100 steps")
	}
	if !h.CanRedo() || h.FutureLen() != 100 {
		t.Fatalf("expected 100 redo steps, got %d", h.FutureLen())
	}

	// Redo 5 steps -> 25 elements, then push new mutation -> clears redo stack!
	for i := 0; i < 5; i++ {
		cur, _ = h.Redo(cur)
	}
	if len(cur.Elements) != 25 {
		t.Fatalf("expected 25 elements after 5 redos, got %d", len(cur.Elements))
	}
	h.Push(cur)
	if h.CanRedo() {
		t.Fatalf("expected redo stack cleared on new Push")
	}
}

func TestSVGExportSafetyAnd2xPNGExport(t *testing.T) {
	scene := makeRichSampleScene("note-xss", "note-2")
	// Inject XSS payloads across multiple text fields.
	scene.Elements[0].Title = `<script>alert("frame")</script>`
	scene.Elements[1].Text = `<img src=x onerror="evil()">`
	scene.Elements[4].Text = `javascript:alert(1) & <svg onload=evil()>`
	scene.Elements[7].Label = `<script>bad()</script>`
	scene.Elements[10].Title = `<b>"Unsafe"</b> & <script>x</script>`

	for _, dark := range []bool{false, true} {
		svg := SceneToSVG(scene, dark)
		if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
			t.Fatalf("invalid SVG envelope (dark=%v)", dark)
		}
		lower := strings.ToLower(svg)
		if strings.Contains(lower, "<script") || strings.Contains(lower, "<iframe") ||
			strings.Contains(lower, "onerror=") || strings.Contains(lower, "onload=") ||
			strings.Contains(lower, "javascript:") {
			t.Fatalf("XSS payload leaked unescaped into SVG: %s", svg)
		}
		// Must contain real vector geometry elements.
		for _, tag := range []string{"<rect ", "<ellipse ", "<polygon ", "<path ", "<line "} {
			if !strings.Contains(svg, tag) {
				t.Fatalf("expected vector tag %q in SVG export", tag)
			}
		}
	}

	// Verify XSS-laden scene's thumbnail SVG passes real backend noteops.Service validation.
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "xss.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer store.Close()
	svc := noteops.NewService(store, events.NewBroker())
	thumb := SceneToThumbnailSVG(scene, nil)
	if _, err := svc.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:        "XSS Safety Check",
		ThumbnailSVG: thumb,
	}); err != nil {
		t.Fatalf("backend noteops rejected generated thumbnail SVG with XSS text: %v", err)
	}

	// 2x Retina GPU PNG export in both Light & Dark modes.
	samplePNG := makeTestPNGBytes(t, 64, 48, color.RGBA{R: 47, G: 111, B: 237, A: 255})
	bmp, err := ui.DecodeBitmap(samplePNG)
	if err != nil {
		t.Fatalf("decode sample bitmap: %v", err)
	}
	deps := contracts.WhiteboardDeps{
		GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap { return bmp },
	}

	for _, dark := range []bool{false, true} {
		pngBytes, err := RenderSceneToPNG(scene, dark, deps)
		if err != nil {
			t.Fatalf("RenderSceneToPNG(dark=%v) error: %v", dark, err)
		}
		magic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
		if !bytes.HasPrefix(pngBytes, magic) {
			t.Fatalf("PNG missing valid magic header (dark=%v)", dark)
		}
		decoded, err := png.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			t.Fatalf("png.Decode failed (dark=%v): %v", dark, err)
		}
		b := decoded.Bounds()
		if b.Dx() < 600 || b.Dy() < 400 {
			t.Fatalf("expected 2x high-res PNG dimensions, got %dx%d", b.Dx(), b.Dy())
		}
	}
}

func TestHeadlessGPULightAndDarkRenderingAndInteractions(t *testing.T) {
	samplePNG := makeTestPNGBytes(t, 80, 60, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	bmp, err := ui.DecodeBitmap(samplePNG)
	if err != nil {
		t.Fatalf("decode test bitmap: %v", err)
	}

	var (
		mu               sync.Mutex
		savedPayloads    []contracts.WhiteboardSavePayload
		openedNotes      []string
		fetchedNoteIDs   []string
		embeddedRendered atomic.Int32
		createdNoteSeq   atomic.Int32
		uploadedBlobs    []string
	)

	folderID := "folder-arch"
	notes := []noteops.NoteSummary{
		{
			ID:         "note-1",
			Title:      "架构设计笔记",
			FolderID:   &folderID,
			FolderPath: "研发/白板",
			Excerpt:    "纯原生 Go + MyGo GPU 渲染管线",
			Tags:       []string{"GPU", "架构"},
		},
		{
			ID:         "note-2",
			Title:      "实时可编辑笔记卡",
			FolderID:   &folderID,
			FolderPath: "研发/规范",
			Excerpt:    "支持展开内嵌编辑与防抖保存",
			Tags:       []string{"编辑"},
		},
		{
			ID:         "note-3",
			Title:      "待附加的产品想法",
			FolderID:   &folderID,
			FolderPath: "研发/白板",
			Excerpt:    "可以从选择器多选批量附加到白板",
		},
	}
	folders := []noteops.FolderInfo{
		{ID: folderID, Name: "研发白板", Path: "研发/白板"},
	}

	var tt *ui.Tester
	deps := contracts.WhiteboardDeps{
		SaveWhiteboard: func(wbID string, payload contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			mu.Lock()
			savedPayloads = append(savedPayloads, payload)
			mu.Unlock()
			return &model.Whiteboard{ID: wbID, SceneJSON: payload.SceneJSON, ThumbnailSVG: payload.ThumbnailSVG}, nil
		},
		ListNotes:   func() []noteops.NoteSummary { return notes },
		ListFolders: func() []noteops.FolderInfo { return folders },
		FetchNoteJSON: func(noteID string) (string, json.RawMessage, error) {
			mu.Lock()
			fetchedNoteIDs = append(fetchedNoteIDs, noteID)
			mu.Unlock()
			return "实时可编辑笔记卡", json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello Native Whiteboard"}]}]}`), nil
		},
		SaveNoteJSON: func(noteID string, contentJSON json.RawMessage) error {
			return nil
		},
		CreateNoteForAttach: func(title string, fID *string) (*noteops.NoteSummary, error) {
			seq := createdNoteSeq.Add(1)
			n := noteops.NoteSummary{
				ID:         NewElementID("created"),
				Title:      title,
				FolderPath: "收件箱",
				Excerpt:    "新建于白板",
			}
			mu.Lock()
			notes = append(notes, n)
			mu.Unlock()
			_ = seq
			return &n, nil
		},
		OpenNote: func(noteID string) {
			mu.Lock()
			openedNotes = append(openedNotes, noteID)
			mu.Unlock()
		},
		UploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			mu.Lock()
			uploadedBlobs = append(uploadedBlobs, filename)
			mu.Unlock()
			return &contracts.UploadedBlob{
				SHA256:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				MimeType:  mimeType,
				SizeBytes: int64(len(data)),
				Width:     intPtr(80),
				Height:    intPtr(60),
			}, nil
		},
		GetBlobBitmap: func(sha string, maxSide int) *ui.Bitmap { return bmp },
		RenderEmbeddedNoteEditor: func(c *ui.Context, params contracts.EmbeddedNoteEditorParams) {
			embeddedRendered.Add(1)
			ui.Text(c, "EmbeddedEditor:"+params.NoteID).FontSize(12)
		},
	}

	cv := New(deps)
	cv.LoadScene("wb-test-1", makeRichSampleScene("note-1", "note-2"))

	// --- 1. Render in Light & Dark modes via ui.NewTesterWith ---
	darkMode := false
	tt = ui.NewTesterWith(func(c *ui.Context) {
		if darkMode {
			theme.Apply(c, theme.ThemeDark)
		} else {
			theme.Apply(c, theme.ThemeLight)
		}
		cv.Render(c, contracts.WhiteboardProps{
			WhiteboardID: "wb-test-1",
		})
	}, 1440, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// Wait briefly for background FetchNoteJSON goroutine for expanded noteCard & settle frame.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if embeddedRendered.Load() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if embeddedRendered.Load() == 0 {
		t.Fatalf("expected expanded noteCard to fetch note JSON and render RenderEmbeddedNoteEditor")
	}

	// Verify Light mode framebuffer encodes cleanly to PNG.
	var lightPNG bytes.Buffer
	if err := png.Encode(&lightPNG, tt.Image()); err != nil || lightPNG.Len() < 1000 {
		t.Fatalf("light mode PNG encode failed: err=%v len=%d", err, lightPNG.Len())
	}

	// Switch to Dark mode and verify clean rendering & PNG encoding.
	darkMode = true
	tt.SetDark(true)
	tt.Frame()
	var darkPNG bytes.Buffer
	if err := png.Encode(&darkPNG, tt.Image()); err != nil || darkPNG.Len() < 1000 {
		t.Fatalf("dark mode PNG encode failed: err=%v len=%d", err, darkPNG.Len())
	}
	darkMode = false
	tt.SetDark(false)
	tt.Frame()

	// --- 2. Click floating dock tools -> verify 0 click-through accidental elements! ---
	initialCount := len(cv.Scene().Elements)
	for _, tc := range []struct {
		label string
		want  Tool
	}{
		{"矩形 (R)", ToolRect},
		{"椭圆 (O)", ToolEllipse},
		{"便签 (S)", ToolSticky},
		{"压感画笔 (P)", ToolPen},
		{"智能箭头 (A)", ToolArrow},
		{"选择 (V)", ToolSelect},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click dock tool %q failed: %v", tc.label, err)
		}
		if cv.ActiveTool() != tc.want {
			t.Fatalf("after clicking %q: ActiveTool()=%s, want %s", tc.label, cv.ActiveTool(), tc.want)
		}
		if len(cv.Scene().Elements) != initialCount {
			t.Fatalf("click-through bug! clicking dock %q created element (count %d -> %d)", tc.label, initialCount, len(cv.Scene().Elements))
		}
	}

	// --- 3. Draw a new rectangle on blank area & verify Undo/Redo ---
	if err := tt.Click("矩形 (R)"); err != nil {
		t.Fatalf("select rect tool: %v", err)
	}
	tt.Press(120, 560)
	tt.Move(260, 660)
	tt.Release(260, 660)
	if len(cv.Scene().Elements) != initialCount+1 {
		t.Fatalf("expected rect creation (+1), got %d elements", len(cv.Scene().Elements))
	}
	if !cv.CanUndo() {
		t.Fatalf("expected CanUndo() after creating rect")
	}
	cv.Undo()
	if len(cv.Scene().Elements) != initialCount {
		t.Fatalf("expected Undo to restore %d elements, got %d", initialCount, len(cv.Scene().Elements))
	}
	cv.Redo()
	if len(cv.Scene().Elements) != initialCount+1 {
		t.Fatalf("expected Redo to restore %d elements, got %d", initialCount+1, len(cv.Scene().Elements))
	}

	// --- 4. Draw pressure-sensitive stylus pen stroke ---
	if err := tt.Click("压感画笔 (P)"); err != nil {
		t.Fatalf("select pen tool: %v", err)
	}
	tt.UsePointer(ui.PointerPen, 0.3)
	tt.Press(340, 560)
	tt.UsePointer(ui.PointerPen, 0.85)
	tt.Move(390, 580)
	tt.UsePointer(ui.PointerPen, 0.65)
	tt.Move(440, 570)
	tt.Release(440, 570)
	tt.UsePointer(ui.PointerMouse, 0.5)
	if len(cv.Scene().Elements) != initialCount+2 {
		t.Fatalf("expected pen stroke added, got %d elements", len(cv.Scene().Elements))
	}
	lastEl := cv.Scene().Elements[len(cv.Scene().Elements)-1]
	if lastEl.Type != ElementPen || !HasRealStylusPressure(lastEl.Points) {
		t.Fatalf("expected pen element with stylus pressure, got %+v", lastEl)
	}

	// --- 5. Expanded NoteCard pointer pass-through while drawing arrow! ---
	// Expanded noteCard is at (890, 60, 420x360). With ToolArrow active, press-drag over its interior
	// MUST pass through to the canvas surface and draw an arrow!
	if err := tt.Click("智能箭头 (A)"); err != nil {
		t.Fatalf("select arrow tool: %v", err)
	}
	beforeArrowCount := len(cv.Scene().Elements)
	tt.Press(1000, 200)
	tt.Move(1180, 240)
	tt.Release(1180, 240)
	if len(cv.Scene().Elements) != beforeArrowCount+1 {
		t.Fatalf("expected arrow drawing to pass through expanded NoteCard body; count remained %d", len(cv.Scene().Elements))
	}

	// --- 6. Marquee selection & Frame drag moving children + bound arrows ---
	if err := tt.Click("选择 (V)"); err != nil {
		t.Fatalf("select Select tool: %v", err)
	}
	// Verify clicking inside the visible top property bar does NOT leak to canvas or deselect the arrow!
	selectedBeforeBarClick := cv.SelectedIDs()
	tt.ClickAt(720, 32)
	if len(cv.SelectedIDs()) != len(selectedBeforeBarClick) {
		t.Fatalf("clicking top property bar leaked to canvas and cleared selection")
	}

	// Marquee around pen_1 (580, 120) and img_1 (580, 200), clear of top property bar.
	tt.Press(565, 110)
	tt.Move(760, 320)
	tt.Release(760, 320)
	if !cv.selected["pen_1"] || !cv.selected["img_1"] {
		t.Fatalf("expected marquee to select pen_1 and img_1, got %v", cv.SelectedIDs())
	}

	// Drag frame_1 header (40, 60) by (+32, +32) -> verify frame_1, enclosed child rect_1, AND bound arrow_1 all move in exact lockstep!
	var origFrameX, origRectX, origArrowStartX float64
	for _, el := range cv.Scene().Elements {
		switch el.ID {
		case "frame_1":
			origFrameX = el.X
		case "rect_1":
			origRectX = el.X
		case "arrow_1":
			origArrowStartX = el.StartPoint.X
		}
	}
	tt.Press(60, 56) // frame header hit zone
	tt.Move(92, 88)
	tt.Release(92, 88)
	var afterFrameX, afterRectX, afterArrowStartX float64
	var stickyCenter Point
	for _, el := range cv.Scene().Elements {
		switch el.ID {
		case "frame_1":
			afterFrameX = el.X
		case "rect_1":
			afterRectX = el.X
		case "arrow_1":
			afterArrowStartX = el.StartPoint.X
		case "sticky_1":
			stickyCenter = Point{X: el.X + el.Width/2, Y: el.Y + el.Height/2}
		}
	}
	frameDelta := afterFrameX - origFrameX
	if frameDelta < 24 || frameDelta > 44 {
		t.Fatalf("expected frame_1 to move ~32px (allowing snap/alignment), got delta=%.1f", frameDelta)
	}
	if math.Abs((afterRectX-origRectX)-frameDelta) > 1e-4 {
		t.Fatalf("dragging frame_1 did not move child rect_1 in lockstep: frameDelta=%.2f rectDelta=%.2f", frameDelta, afterRectX-origRectX)
	}
	if math.Abs((afterArrowStartX-origArrowStartX)-frameDelta) > 1e-4 {
		t.Fatalf("bound arrow_1 did not follow moved frame child in lockstep: frameDelta=%.2f arrowDelta=%.2f", frameDelta, afterArrowStartX-origArrowStartX)
	}

	// --- 7. Select sticky note & click contextual property bar tone swatch (0 click-through!) ---
	countBeforeProp := len(cv.Scene().Elements)
	tt.ClickAt(float32(stickyCenter.X), float32(stickyCenter.Y))
	if !cv.selected["sticky_1"] {
		t.Fatalf("expected sticky_1 selected, selected=%v", cv.SelectedIDs())
	}
	if err := tt.Click("便签·薄荷"); err != nil {
		t.Fatalf("click mint sticky tone in property bar failed: %v", err)
	}
	if len(cv.Scene().Elements) != countBeforeProp {
		t.Fatalf("clicking property bar caused accidental element creation")
	}
	if !cv.selected["sticky_1"] {
		t.Fatalf("clicking property bar deselected sticky_1")
	}
	for _, el := range cv.Scene().Elements {
		if el.ID == "sticky_1" && el.Tone != StickyMint {
			t.Fatalf("expected sticky_1 tone to switch to mint, got %s", el.Tone)
		}
	}

	// --- 8. Right-click blank canvas -> context menu -> create note & attach ---
	countBeforeCtx := len(cv.Scene().Elements)
	tt.RightClickAt(120, 740)
	if !cv.ContextMenuOpen() {
		t.Fatalf("expected blank canvas context menu to open")
	}
	if err := tt.Click("新建笔记并附加到此处"); err != nil {
		t.Fatalf("click blank context menu item failed: %v", err)
	}
	if cv.ContextMenuOpen() {
		t.Fatalf("expected context menu to close after clicking item")
	}
	if len(cv.Scene().Elements) != countBeforeCtx+1 {
		t.Fatalf("expected new noteCard created via context menu; count %d -> %d", countBeforeCtx, len(cv.Scene().Elements))
	}

	// --- 9. Right-click element -> duplicate ---
	countBeforeDup := len(cv.Scene().Elements)
	tt.RightClickAt(360, 320) // sticky_1
	if !cv.ContextMenuOpen() {
		t.Fatalf("expected element context menu to open")
	}
	if err := tt.Click("创建副本"); err != nil {
		t.Fatalf("click duplicate in element context menu failed: %v", err)
	}
	if len(cv.Scene().Elements) != countBeforeDup+1 {
		t.Fatalf("expected duplicate to add +1 element; count %d -> %d", countBeforeDup, len(cv.Scene().Elements))
	}

	// --- 10. Open NoteCardPickerModal -> attach note-3 ---
	countBeforePick := len(cv.Scene().Elements)
	cv.OpenNotePicker()
	tt.Frame()
	if !cv.PickerOpen() {
		t.Fatalf("expected NoteCardPickerModal to be open")
	}
	if !tt.HasText("已附加") || !tt.HasText("待附加的产品想法") {
		t.Fatalf("expected picker modal to show '已附加' badge and '待附加的产品想法'; texts=%v", tt.Texts())
	}
	if err := tt.Click("待附加的产品想法"); err != nil {
		t.Fatalf("select note row in picker failed: %v", err)
	}
	if err := tt.Click("附加选中的 1 篇笔记"); err != nil {
		t.Fatalf("confirm batch attach in picker failed: %v", err)
	}
	if cv.PickerOpen() {
		t.Fatalf("expected picker modal to close after confirming attach")
	}
	if len(cv.Scene().Elements) != countBeforePick+1 {
		t.Fatalf("expected picker attach to add +1 noteCard; count %d -> %d", countBeforePick, len(cv.Scene().Elements))
	}

	// --- 11. Pinch zoom & scroll pan ---
	prevZoom := cv.ZoomPercent()
	tt.Pinch(720, 450, 1.5)
	if cv.ZoomPercent() <= prevZoom {
		t.Fatalf("expected InputZoom pinch to increase zoom: before=%d after=%d", prevZoom, cv.ZoomPercent())
	}
	cv.ResetZoom()
	if cv.ZoomPercent() != 100 {
		t.Fatalf("expected ResetZoom -> 100%%, got %d%%", cv.ZoomPercent())
	}

	// --- 12. Native sidebar note/folder drop & Finder image file drop ---
	beforeDrop := len(cv.Scene().Elements)
	cv.handleDropNote(state.DragNotePayload{
		NoteID:     "note-dropped-1",
		Title:      "拖入的笔记",
		FolderPath: "随记",
		Excerpt:    "从侧栏直接拖放到画布",
	}, Point{X: 300, Y: 600})
	if len(cv.Scene().Elements) != beforeDrop+1 {
		t.Fatalf("expected handleDropNote to add noteCard")
	}

	beforeFolderDrop := len(cv.Scene().Elements)
	cv.handleDropFolder(state.DragFolderPayload{
		FolderID: folderID,
		Name:     "研发白板",
	}, Point{X: 700, Y: 600})
	// Creates 1 frame + 3 active notes in folderID = +4 elements.
	if len(cv.Scene().Elements) != beforeFolderDrop+4 {
		t.Fatalf("expected handleDropFolder to add frame + 3 noteCards (+4), got +%d", len(cv.Scene().Elements)-beforeFolderDrop)
	}

	tmpImg := filepath.Join(t.TempDir(), "drop.png")
	if err := os.WriteFile(tmpImg, samplePNG, 0o600); err != nil {
		t.Fatalf("write temp png: %v", err)
	}
	beforeFileDrop := len(cv.Scene().Elements)
	tt.DropFiles(400, 400, tmpImg)
	if len(cv.Scene().Elements) != beforeFileDrop+1 {
		t.Fatalf("expected Finder DropFiles to insert image element (+1), got +%d", len(cv.Scene().Elements)-beforeFileDrop)
	}

	// --- 13. Double-click inline TextArea editing (CJK + single-key shortcut suppression!) ---
	cv.startInlineEdit("text_1")
	tt.Frame()
	if cv.inlineEdit == nil {
		t.Fatalf("expected inlineEdit active")
	}
	// Pressing 'R' while inline text editing MUST NOT switch active tool to ToolRect!
	tt.Key(0, ui.KeyR)
	if cv.ActiveTool() != ToolSelect {
		t.Fatalf("single-key shortcut leaked while inline editing: tool=%s", cv.ActiveTool())
	}
	cv.inlineEdit.value = "中文输入法标题"
	cv.commitInlineEdit()
	tt.Frame()
	for _, el := range cv.Scene().Elements {
		if el.ID == "text_1" && el.Text != "中文输入法标题" {
			t.Fatalf("expected inline edit committed '中文输入法标题', got %q", el.Text)
		}
	}

	// --- 14. FlushSave persists valid SceneJSON & ThumbnailSVG ---
	if err := cv.FlushSave(); err != nil {
		t.Fatalf("FlushSave error: %v", err)
	}
	mu.Lock()
	savedCount := len(savedPayloads)
	var lastSaved contracts.WhiteboardSavePayload
	if savedCount > 0 {
		lastSaved = savedPayloads[savedCount-1]
	}
	mu.Unlock()
	if savedCount == 0 || len(lastSaved.SceneJSON) == 0 || !strings.HasPrefix(lastSaved.ThumbnailSVG, "<svg ") {
		t.Fatalf("FlushSave did not persist valid scene & thumbnail: count=%d", savedCount)
	}
}

func TestEmbeddedPreviewModeAndOpenModal(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-embed-1", makeRichSampleScene("n1", "n2"))

	openedID := ""
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeLight)
		cv.Render(c, contracts.WhiteboardProps{
			WhiteboardID: "wb-embed-1",
			Embedded:     true,
			Height:       240,
			OnOpenModal: func(wbID string) {
				openedID = wbID
			},
		})
	}, 720, 300, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	if !tt.HasText("编辑画板") {
		t.Fatalf("expected embedded preview card to show '编辑画板' button")
	}
	if err := tt.Click("编辑画板"); err != nil {
		t.Fatalf("click '编辑画板' failed: %v", err)
	}
	if openedID != "wb-embed-1" {
		t.Fatalf("expected OnOpenModal('wb-embed-1'), got %q", openedID)
	}
}

func TestAttachNoteAPIAndFactory(t *testing.T) {
	factory := Factory()
	handle := factory(contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary {
			return []noteops.NoteSummary{
				{ID: "n-api", Title: "接口测试笔记", FolderPath: "测试", Excerpt: "摘要"},
			}
		},
	})
	if err := handle.AttachNote("n-api", math.NaN(), math.NaN(), "compact"); err != nil {
		t.Fatalf("AttachNote failed: %v", err)
	}
	svg := handle.ExportSVG()
	if !strings.Contains(svg, "接口测试笔记") {
		t.Fatalf("expected ExportSVG to contain attached note title, got %s", svg)
	}
	pngData, err := handle.ExportPNG()
	if err != nil || len(pngData) < 100 {
		t.Fatalf("ExportPNG failed: err=%v len=%d", err, len(pngData))
	}
}

func TestCompactNoteCardCJKBadgeNoCollisionAndSingleEllipsis(t *testing.T) {
	// 1. Single-ellipsis guarantees: never produce "……" or ".…".
	for _, sample := range []string{
		"二进制零 CGO 交",
		"二进制零 CGO 交…",
		"二进制零 CGO 交……",
		"Single line ending...",
		"短…",
	} {
		out := appendSingleEllipsis(sample)
		if !strings.HasSuffix(out, "…") {
			t.Fatalf("appendSingleEllipsis(%q) = %q, want single trailing ellipsis", sample, out)
		}
		if strings.Contains(out, "……") || strings.Contains(out, ".…") {
			t.Fatalf("appendSingleEllipsis(%q) = %q produced double ellipsis/dot", sample, out)
		}
	}
	if tr := truncateRunes("架构设计规范……说明", 7); strings.Contains(tr, "……") {
		t.Fatalf("truncateRunes produced double ellipsis: %q", tr)
	}

	// 2. Real GPU Painter.MeasureText check on CJK folder path + #tags on a 280x160 compact note card.
	var measuredFolderW, measuredTagW float32
	var fittedFolder string
	ui.Render(func(c *ui.Context) {
		theme.Apply(c, theme.ThemeLight)
		ui.Box(c).Size(320, 200).Draw(func(p *ui.Painter, r ui.Rect) {
			fittedFolder, measuredFolderW = fitTextToPainterWidth(p, "工作空间/架构设计", 148-12, 10.5)
			_, measuredTagW = fitTextToPainterWidth(p, "#架构", 80, 10.5)
		})
	}, 320, 200, 1)

	if fittedFolder == "" || measuredFolderW <= 0 || measuredTagW <= 0 {
		t.Fatalf("expected positive shaped widths: folder=%q(%.1f) tag=%.1f", fittedFolder, measuredFolderW, measuredTagW)
	}
	// On real PingFang/system CJK font, 8 CJK chars + '/' at 10.5pt is > 82px (old broken formula was 67.5px).
	if fittedFolder == "工作空间/架构设计" && measuredFolderW < 75 {
		t.Fatalf("expected realistic CJK shaped width for '工作空间/架构设计', got %.1f", measuredFolderW)
	}
	// Folder pill + gap + first tag pill must fit inside 256px interior without collision.
	folderPillW := measuredFolderW + 12
	tagPillW := measuredTagW + 12
	if folderPillW+6+tagPillW > 256 {
		t.Fatalf("folder badge (%.1f) + gap + #架构 (%.1f) exceeded card interior 256px", folderPillW, tagPillW)
	}

	// 3. Full render check (Light & Dark) with exact QA scenario: CJK folder path, tags, long excerpt, short curved arrows.
	scene := Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:           "rect_shell",
				Type:         ElementRect,
				X:            40,
				Y:            80,
				Width:        160,
				Height:       88,
				StrokeColor:  "#336df4",
				FillColor:    "tint-blue",
				StrokeWidth:  2,
				StrokeStyle:  StrokeSolid,
				Opacity:      1,
				CornerRadius: floatPtr(12),
				Text:         "Quiet Shell 主壳",
			},
			{
				ID:          "ellipse_gpu",
				Type:        ElementEllipse,
				X:           285,
				Y:           80,
				Width:       150,
				Height:      88,
				StrokeColor: "#10b981",
				FillColor:   "tint-green",
				StrokeWidth: 2,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				Text:        "GPU 矢量渲染",
			},
			{
				ID:             "arrow_short_1",
				Type:           ElementArrow,
				X:              200,
				Y:              124,
				Width:          85,
				Height:         1,
				StrokeColor:    "#336df4",
				FillColor:      "transparent",
				StrokeWidth:    2,
				StrokeStyle:    StrokeSolid,
				Opacity:        1,
				StartPoint:     Point{X: 200, Y: 124},
				EndPoint:       Point{X: 285, Y: 124},
				StartBinding:   &ArrowBinding{ElementID: "rect_shell", Anchor: AnchorRight},
				EndBinding:     &ArrowBinding{ElementID: "ellipse_gpu", Anchor: AnchorLeft},
				Routing:        RoutingCurved,
				Label:          "零延迟管线",
				StartArrowhead: ArrowheadNone,
				EndArrowhead:   ArrowheadArrow,
			},
			{
				ID:          "nc_cjk",
				Type:        ElementNoteCard,
				X:           520,
				Y:           80,
				Width:       NoteCardCompactWidth,
				Height:      NoteCardCompactHeight,
				StrokeColor: "ink",
				FillColor:   "paper",
				StrokeWidth: 1,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				NoteID:      "n-cjk",
				Title:       "Quiet.md 纯原生架构总纲",
				FolderPath:  "工作空间/架构设计",
				Excerpt:     "纯原生架构概览\nMote 采用 纯 Go + MyGo GPU 渲染，支持行内公式 E = mc^2 与双链 GPU 渲染管线说明，单二进制零 CGO 交付零 WebView 依赖。",
				DisplayMode: NoteCardCompact,
			},
			{
				ID:             "arrow_short_2",
				Type:           ElementArrow,
				X:              435,
				Y:              124,
				Width:          85,
				Height:         36,
				StrokeColor:    "#10b981",
				FillColor:      "transparent",
				StrokeWidth:    2,
				StrokeStyle:    StrokeSolid,
				Opacity:        1,
				StartPoint:     Point{X: 435, Y: 124},
				EndPoint:       Point{X: 520, Y: 160},
				StartBinding:   &ArrowBinding{ElementID: "ellipse_gpu", Anchor: AnchorRight},
				EndBinding:     &ArrowBinding{ElementID: "nc_cjk", Anchor: AnchorLeft},
				Routing:        RoutingCurved,
				Label:          "双链映射",
				StartArrowhead: ArrowheadNone,
				EndArrowhead:   ArrowheadArrow,
			},
		},
	}

	deps := contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary {
			return []noteops.NoteSummary{
				{
					ID:         "n-cjk",
					Title:      "Quiet.md 纯原生架构总纲",
					FolderPath: "工作空间/架构设计",
					Excerpt:    scene.Elements[3].Excerpt,
					Tags:       []string{"架构", "原生 GPU"},
				},
			}
		},
	}

	for _, dark := range []bool{false, true} {
		svg := SceneToSVGWithOptions(scene, SVGExportOptions{
			Dark:              dark,
			IncludeBackground: true,
			NotesByID:         buildNotesIndex(deps),
		})
		if strings.Contains(svg, "……") {
			t.Fatalf("SVG export (dark=%v) contained double ellipsis '……'", dark)
		}
		pngBytes, err := RenderSceneToPNG(scene, dark, deps)
		if err != nil || len(pngBytes) < 1000 {
			t.Fatalf("RenderSceneToPNG(dark=%v) failed: err=%v len=%d", dark, err, len(pngBytes))
		}
	}
}

func TestShortCurvedConnectorLabelClearsArrowhead(t *testing.T) {
	cases := []struct {
		name    string
		start   Point
		end     Point
		routing ConnectorRouting
		label   string
	}{
		{
			name:    "horizontal_short_curved",
			start:   Point{X: 200, Y: 124},
			end:     Point{X: 285, Y: 124},
			routing: RoutingCurved,
			label:   "零延迟管线",
		},
		{
			name:    "diagonal_short_curved",
			start:   Point{X: 435, Y: 124},
			end:     Point{X: 520, Y: 160},
			routing: RoutingCurved,
			label:   "双链映射",
		},
		{
			name:    "horizontal_short_straight",
			start:   Point{X: 100, Y: 200},
			end:     Point{X: 175, Y: 200},
			routing: RoutingStraight,
			label:   "同步写入",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lw := math.Max(36, MeasureApproxTextWidth(tc.label, 11.5)+16)
			lh := 24.0
			center := ConnectorLabelPosition(tc.start, tc.end, tc.routing, lw, lh, false, true)
			pill := RectBounds{
				X:      center.X - lw/2,
				Y:      center.Y - lh/2,
				Width:  lw,
				Height: lh,
			}

			// Compute closest distance from arrowhead tip (tc.end) to pill rectangle.
			clampedX := clampFloat(tc.end.X, pill.X, pill.X+pill.Width)
			clampedY := clampFloat(tc.end.Y, pill.Y, pill.Y+pill.Height)
			distToTip := Distance(tc.end, Point{X: clampedX, Y: clampedY})
			if distToTip < 6.0 {
				t.Fatalf("label pill %+v too close to arrowhead tip %+v (dist=%.2f < 6.0)", pill, tc.end, distToTip)
			}

			// Verify HitTestElement still hits the offset label pill cleanly.
			el := Element{
				ID:             "ar",
				Type:           ElementArrow,
				StartPoint:     tc.start,
				EndPoint:       tc.end,
				Routing:        tc.routing,
				Label:          tc.label,
				StrokeWidth:    2,
				StartArrowhead: ArrowheadNone,
				EndArrowhead:   ArrowheadArrow,
			}
			byID := map[string]Element{el.ID: el}
			if !HitTestElement(center, el, byID, 6) {
				t.Fatalf("HitTestElement missed offset label center %+v", center)
			}
			// Verify ElementBounds encloses the offset label pill so exports never clip it.
			bounds := ElementBounds(el, byID)
			if pill.X < bounds.X-1 || pill.Y < bounds.Y-1 ||
				pill.X+pill.Width > bounds.X+bounds.Width+1 ||
				pill.Y+pill.Height > bounds.Y+bounds.Height+1 {
				t.Fatalf("ElementBounds %+v does not enclose offset label pill %+v", bounds, pill)
			}
		})
	}
}

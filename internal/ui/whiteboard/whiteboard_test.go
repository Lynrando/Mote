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

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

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

func avgImageLuma(img image.Image) float64 {
	b := img.Bounds()
	var sum float64
	var count int
	stepX := max(1, b.Dx()/64)
	stepY := max(1, b.Dy()/64)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, _ := img.At(x, y).RGBA()
			sum += 0.2126*float64(r>>8) + 0.7152*float64(g>>8) + 0.0722*float64(bl>>8)
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func makeRichSampleScene(noteID1, noteID2 string) Scene {
	return Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "frame_1",
				Type:        ElementFrame,
				X:           240,
				Y:           80,
				Width:       460,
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
				X:            270,
				Y:            120,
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
				X:           510,
				Y:           120,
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
				X:           270,
				Y:           250,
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
				X:           450,
				Y:           240,
				Width:       190,
				Height:      130,
				StrokeColor: "ink",
				FillColor:   "transparent",
				StrokeWidth: 1,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
				Tone:        StickySun,
				Text:        "Mote 原生白板便签\n支持多行中文排版",
			},
			{
				ID:          "text_1",
				Type:        ElementText,
				X:           740,
				Y:           80,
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
				X:           740,
				Y:           140,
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
				X:              430,
				Y:              165,
				Width:          80,
				Height:         1,
				StrokeColor:    "#336df4",
				FillColor:      "transparent",
				StrokeWidth:    2,
				StrokeStyle:    StrokeSolid,
				Opacity:        1,
				StartPoint:     Point{X: 430, Y: 165},
				EndPoint:       Point{X: 510, Y: 165},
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
				X:              410,
				Y:              298,
				Width:          40,
				Height:         1,
				StrokeColor:    "#64748b",
				FillColor:      "transparent",
				StrokeWidth:    2,
				StrokeStyle:    StrokeDashed,
				Opacity:        1,
				StartPoint:     Point{X: 410, Y: 298},
				EndPoint:       Point{X: 450, Y: 298},
				Routing:        RoutingStraight,
				StartArrowhead: ArrowheadNone,
				EndArrowhead:   ArrowheadNone,
			},
			{
				ID:            "img_1",
				Type:          ElementImage,
				X:             740,
				Y:             220,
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
				X:           740,
				Y:           350,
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
				X:           980,
				Y:           80,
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

func TestAllChromeIconsExistInEmbeddedAssets(t *testing.T) {
	for _, spec := range dockTools {
		icon := spec.icon
		if spec.tool == ToolArrow {
			icon = resolveIconFallback("arrow-up-right", "arrow-right")
		}
		if !assets.Has(icon) {
			t.Errorf("dockTool %s references missing icon %q", spec.tool, icon)
		}
	}
	for _, spec := range shapePopoverTools {
		if !assets.Has(spec.icon) {
			t.Errorf("shapePopoverTool %s references missing icon %q", spec.tool, spec.icon)
		}
	}
	if ic := activeShapeIcon(ToolSelect); !assets.Has(ic) {
		t.Errorf("default Shapes dock icon %q missing from assets", ic)
	}
	extraIcons := []string{
		"board", "arrow-up", "arrow-down", "copy", "lock",
		resolveIconFallback("unlock", "lock-open"),
		"trash-2", "minus", "plus", "maximize", "minimize",
		resolveIconFallback("undo-2", "undo"),
		resolveIconFallback("redo-2", "redo"),
		"external-link", "unlink", "ellipsis",
		"file-text", "file-plus", "search", "clipboard", "frame", "image", "x",
	}
	for _, name := range extraIcons {
		if !assets.Has(name) {
			t.Errorf("whiteboard chrome references missing icon %q", name)
		}
	}
}

func TestSceneJSONv1RoundTripAndCLIInterop(t *testing.T) {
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
				"locked": true,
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
	if ar.Routing != RoutingCurved || ar.StartArrowhead != ArrowheadArrow || ar.EndArrowhead != ArrowheadArrow || !ar.Locked {
		t.Fatalf("fields not normalized: routing=%s start=%s end=%s locked=%v", ar.Routing, ar.StartArrowhead, ar.EndArrowhead, ar.Locked)
	}

	reencoded, err := MarshalScene(parsed)
	if err != nil {
		t.Fatalf("MarshalScene failed: %v", err)
	}
	if !strings.Contains(string(reencoded), `"futureSceneFlag"`) ||
		!strings.Contains(string(reencoded), `"customExtension"`) ||
		!strings.Contains(string(reencoded), `"locked":true`) {
		t.Fatalf("extension or locked fields lost during round-trip: %s", string(reencoded))
	}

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

	// Real backend noteops.Service CLI `board attach` interop test!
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

	wbAfterAttach, err := svc.AttachNoteToWhiteboard(ctx, wb.ID, noteops.AttachNoteToWhiteboardInput{
		NoteID:      createdNote.ID,
		DisplayMode: "compact",
	})
	if err != nil {
		t.Fatalf("AttachNoteToWhiteboard: %v", err)
	}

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
	dotOutline := GetStrokeOutline([]PenPoint{{X: 10, Y: 10, Pressure: 0.5}}, DefaultFreehandOptions(3, true))
	if len(dotOutline) < 8 {
		t.Fatalf("expected >=8 outline points for ink dot, got %d", len(dotOutline))
	}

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
	vp := Viewport{X: 40, Y: -20, Zoom: 1.25}
	local := Point{X: 300, Y: 220}
	worldBefore := ScreenToWorld(local, vp)
	vpZoomed := ZoomAroundPoint(vp, 2.5, local)
	worldAfter := ScreenToWorld(local, vpZoomed)
	if math.Abs(worldBefore.X-worldAfter.X) > 1e-6 || math.Abs(worldBefore.Y-worldAfter.Y) > 1e-6 {
		t.Fatalf("zoom did not preserve anchor point: before=%+v after=%+v", worldBefore, worldAfter)
	}

	orig := RectBounds{X: 100, Y: 100, Width: 200, Height: 100}
	resized := ApplyResize(orig, HandleSE, 100, 10, true, 24, 24)
	if math.Abs((resized.Width/resized.Height)-2.0) > 1e-4 {
		t.Fatalf("Shift aspect lock failed: w=%.2f h=%.2f", resized.Width, resized.Height)
	}

	scene := makeRichSampleScene("n1", "n2")
	hit := FindNearestAnchor(Point{X: 433, Y: 162}, scene.Elements, nil, 20)
	if hit == nil || hit.ElementID != "rect_1" || hit.Anchor != AnchorRight {
		t.Fatalf("expected snap to rect_1 right anchor, got %+v", hit)
	}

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
	if math.Abs(movedArrow.StartPoint.X-490) > 1e-6 || math.Abs(movedArrow.StartPoint.Y-205) > 1e-6 {
		t.Fatalf("bound arrow startPoint did not follow moved rect_1: got %+v, want (490, 205)", movedArrow.StartPoint)
	}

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

	inBox := ElementsInMarquee(RectBounds{X: 730, Y: 70, Width: 220, Height: 270}, scene.Elements)
	inSet := make(map[string]bool, len(inBox))
	for _, id := range inBox {
		inSet[id] = true
	}
	if !inSet["text_1"] || !inSet["pen_1"] || !inSet["img_1"] {
		t.Fatalf("marquee intersection missed expected elements: %v", inBox)
	}

	dx, dy, guides := ComputeAlignmentGuides(
		RectBounds{X: 272, Y: 420, Width: 120, Height: 60},
		scene.Elements,
		map[string]bool{},
		6,
	)
	if len(guides) == 0 || math.Abs(dx) > 6 {
		t.Fatalf("expected vertical alignment guide near x=270; got dx=%.2f dy=%.2f guides=%+v", dx, dy, guides)
	}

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
	scene.Elements[0].Title = `<script>alert("frame")</script>`
	scene.Elements[1].Text = `<img src=x onerror="evil()">`
	scene.Elements[4].Text = `javascript:alert(1) & <svg onload=evil()>`
	scene.Elements[7].Label = `<script>bad()</script>`
	scene.Elements[10].Title = `<b>"Unsafe"</b> & <script>x</script>`

	lightSVG := SceneToSVG(scene, false)
	darkSVG := SceneToSVG(scene, true)
	if lightSVG == darkSVG {
		t.Fatalf("expected light and dark SVG exports to have distinct theme colors")
	}

	for name, svg := range map[string]string{"light": lightSVG, "dark": darkSVG} {
		if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
			t.Fatalf("invalid SVG envelope (%s)", name)
		}
		lower := strings.ToLower(svg)
		if strings.Contains(lower, "<script") || strings.Contains(lower, "<iframe") ||
			strings.Contains(lower, "onerror=") || strings.Contains(lower, "onload=") ||
			strings.Contains(lower, "javascript:") {
			t.Fatalf("XSS payload leaked unescaped into SVG (%s): %s", name, svg)
		}
		for _, tag := range []string{"<rect ", "<ellipse ", "<polygon ", "<path ", "<line "} {
			if !strings.Contains(svg, tag) {
				t.Fatalf("expected vector tag %q in SVG export (%s)", tag, name)
			}
		}
	}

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
			return "实时可编辑笔记卡", json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello Mote Whiteboard"}]}]}`), nil
		},
		SaveNoteJSON: func(noteID string, contentJSON json.RawMessage) error {
			return nil
		},
		CreateNoteForAttach: func(title string, fID *string) (*noteops.NoteSummary, error) {
			_ = createdNoteSeq.Add(1)
			n := noteops.NoteSummary{
				ID:         NewElementID("created"),
				Title:      title,
				FolderPath: "收件箱",
				Excerpt:    "新建于白板",
			}
			mu.Lock()
			notes = append(notes, n)
			mu.Unlock()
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

	// --- 1. Render in Light & Dark modes via ui.NewTesterWith + theme.WithDark ---
	darkMode := false
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(darkMode, func() {
			cv.Render(c, contracts.WhiteboardProps{
				WhiteboardID: "wb-test-1",
			})
		})
	}, 1440, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// Wait briefly for background FetchNoteJSON goroutine for expanded noteCard.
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

	lightImg := tt.Image()
	var lightPNG bytes.Buffer
	if err := png.Encode(&lightPNG, lightImg); err != nil || lightPNG.Len() < 1000 {
		t.Fatalf("light mode PNG encode failed: err=%v len=%d", err, lightPNG.Len())
	}
	lightLuma := avgImageLuma(lightImg)

	darkMode = true
	tt.SetDark(true)
	tt.Frame()
	darkImg := tt.Image()
	var darkPNG bytes.Buffer
	if err := png.Encode(&darkPNG, darkImg); err != nil || darkPNG.Len() < 1000 {
		t.Fatalf("dark mode PNG encode failed: err=%v len=%d", err, darkPNG.Len())
	}
	darkLuma := avgImageLuma(darkImg)
	if lightLuma-darkLuma < 80 {
		t.Fatalf("expected Light and Dark renders to differ clearly in luminance: light=%.1f dark=%.1f", lightLuma, darkLuma)
	}

	darkMode = false
	tt.SetDark(false)
	tt.Frame()

	// --- 2. Verify zero clutter (no left form panel, no bottom-right hint banner, single Undo/Redo) ---
	for _, legacyText := range []string{
		"Sticky color", "Arrowheads", "Opacity", "Corners", "Routing",
		"Space to pan · Double-click to edit · N to attach note",
		"Canvas shortcuts",
	} {
		if tt.HasText(legacyText) {
			t.Fatalf("legacy clutter text %q must not appear on minimalist canvas; texts=%v", legacyText, tt.Texts())
		}
	}
	undoCount, redoCount := 0, 0
	for _, acc := range tt.AccessAll() {
		switch acc.Name {
		case "Undo":
			undoCount++
		case "Redo":
			redoCount++
		}
	}
	if undoCount != 1 || redoCount != 1 {
		t.Fatalf("expected exactly 1 Undo and 1 Redo control in bottom dock, got undo=%d redo=%d", undoCount, redoCount)
	}

	// Click bottom-centered dock tools & consolidated Shapes popover -> verify 0 click-through!
	initialCount := len(cv.Scene().Elements)
	for _, shapeCase := range []struct {
		label string
		want  Tool
	}{
		{"Rectangle", ToolRect},
		{"Ellipse", ToolEllipse},
		{"Diamond", ToolDiamond},
		{"Line", ToolLine},
		{"Frame", ToolFrame},
	} {
		if err := tt.Click("Shapes"); err != nil {
			t.Fatalf("click bottom dock Shapes button failed: %v", err)
		}
		if !cv.ShapesMenuOpen() {
			t.Fatalf("expected Shapes popover to open on clicking Shapes")
		}
		for _, item := range []string{"Rectangle", "Ellipse", "Diamond", "Line", "Frame"} {
			if !tt.HasText(item) {
				t.Fatalf("Shapes popover missing %q; texts=%v", item, tt.Texts())
			}
		}
		if err := tt.Click(shapeCase.label); err != nil {
			t.Fatalf("click shape item %q in Shapes popover failed: %v", shapeCase.label, err)
		}
		if cv.ShapesMenuOpen() {
			t.Fatalf("expected Shapes popover to close after selecting %q", shapeCase.label)
		}
		if cv.ActiveTool() != shapeCase.want {
			t.Fatalf("after selecting shape %q: ActiveTool()=%s, want %s", shapeCase.label, cv.ActiveTool(), shapeCase.want)
		}
		if len(cv.Scene().Elements) != initialCount {
			t.Fatalf("click-through bug! clicking Shapes/%q created element", shapeCase.label)
		}
	}

	for _, tc := range []struct {
		label string
		want  Tool
	}{
		{"Pan", ToolHand},
		{"Sticky note", ToolSticky},
		{"Draw", ToolPen},
		{"Connector", ToolArrow},
		{"Text", ToolText},
		{"Eraser", ToolEraser},
		{"Select", ToolSelect},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click bottom dock tool %q failed: %v", tc.label, err)
		}
		if cv.ActiveTool() != tc.want {
			t.Fatalf("after clicking %q: ActiveTool()=%s, want %s", tc.label, cv.ActiveTool(), tc.want)
		}
		if len(cv.Scene().Elements) != initialCount {
			t.Fatalf("click-through bug! clicking dock %q created element (count %d -> %d)", tc.label, initialCount, len(cv.Scene().Elements))
		}
	}

	// Verify single-key tool shortcuts (V, H, R, D, O, A, L, P, T, S, F, E) still work seamlessly.
	for _, kc := range []struct {
		key  ui.Key
		want Tool
	}{
		{ui.KeyH, ToolHand},
		{ui.KeyR, ToolRect},
		{ui.KeyD, ToolDiamond},
		{ui.KeyO, ToolEllipse},
		{ui.KeyA, ToolArrow},
		{ui.KeyL, ToolLine},
		{ui.KeyP, ToolPen},
		{ui.KeyT, ToolText},
		{ui.KeyS, ToolSticky},
		{ui.KeyF, ToolFrame},
		{ui.KeyE, ToolEraser},
		{ui.KeyV, ToolSelect},
	} {
		tt.Key(0, kc.key)
		if cv.ActiveTool() != kc.want {
			t.Fatalf("shortcut key %v: ActiveTool()=%s, want %s", kc.key, cv.ActiveTool(), kc.want)
		}
	}

	// --- 3. Draw a new rectangle & verify Contextual Selection Mini-Bar + Undo/Redo in bottom dock ---
	if err := tt.Click("Shapes"); err != nil {
		t.Fatalf("open Shapes popover: %v", err)
	}
	if err := tt.Click("Rectangle"); err != nil {
		t.Fatalf("select Rectangle in Shapes popover: %v", err)
	}
	if tt.HasText("Opacity") || tt.HasText("Corners") {
		t.Fatalf("left-side properties panel must not appear when ToolRect is active; texts=%v", tt.Texts())
	}
	tt.Press(300, 560)
	tt.Move(440, 660)
	tt.Release(440, 660)
	if len(cv.Scene().Elements) != initialCount+1 {
		t.Fatalf("expected rect creation (+1), got %d elements", len(cv.Scene().Elements))
	}
	if !cv.CanUndo() {
		t.Fatalf("expected CanUndo() after creating rect")
	}
	// Newly drawn rect is selected -> verify compact Contextual Floating Selection Mini-Bar opens Stroke & Fill popovers!
	if _, ok := tt.Access("Stroke color & width"); !ok {
		t.Fatalf("expected 'Stroke color & width' trigger in compact selection mini-bar; access=%+v", tt.AccessAll())
	}
	if _, ok := tt.Access("Fill color"); !ok {
		t.Fatalf("expected 'Fill color' trigger in compact selection mini-bar; access=%+v", tt.AccessAll())
	}
	if err := tt.Click("Stroke color & width"); err != nil {
		t.Fatalf("open stroke popover in selection mini-bar failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Stroke: Green"); err != nil {
		t.Fatalf("click stroke color dot in selection mini-bar failed: %v", err)
	}
	if err := tt.Click("Fill color"); err != nil {
		t.Fatalf("open fill popover in selection mini-bar failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Fill: Green"); err != nil {
		t.Fatalf("click Fill: Green swatch in selection mini-bar failed: %v", err)
	}
	if err := tt.Click("Stroke color & width"); err != nil {
		t.Fatalf("re-open stroke popover in selection mini-bar failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Bold stroke"); err != nil {
		t.Fatalf("click Bold stroke bar in selection mini-bar failed: %v", err)
	}
	styledRect := cv.Scene().Elements[len(cv.Scene().Elements)-1]
	if styledRect.StrokeColor != "#10b981" || styledRect.FillColor != "tint-green" || styledRect.StrokeWidth != 4 {
		t.Fatalf("selection mini-bar style updates did not apply: stroke=%q fill=%q width=%.1f",
			styledRect.StrokeColor, styledRect.FillColor, styledRect.StrokeWidth)
	}

	// Use the single Undo / Redo buttons in the bottom-centered dock!
	countAfterStyle := len(cv.Scene().Elements)
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click dock Undo button failed: %v", err)
	}
	if cv.Scene().Elements[len(cv.Scene().Elements)-1].StrokeWidth != 2 {
		t.Fatalf("expected Undo to revert Bold stroke width back to 2")
	}
	if err := tt.Click("Redo"); err != nil {
		t.Fatalf("click dock Redo button failed: %v", err)
	}
	if len(cv.Scene().Elements) != countAfterStyle || cv.Scene().Elements[len(cv.Scene().Elements)-1].StrokeWidth != 4 {
		t.Fatalf("expected Redo to restore Bold stroke width")
	}

	// --- 4. Test Lock/Unlock via Contextual Selection Mini-Bar + Eraser tool ---
	createdRectID := cv.Scene().Elements[len(cv.Scene().Elements)-1].ID
	cv.selected = map[string]bool{createdRectID: true}
	tt.Frame()
	if err := tt.Click("Lock"); err != nil {
		t.Fatalf("click Lock in contextual selection mini-bar failed: %v", err)
	}
	if err := tt.Click("Eraser"); err != nil {
		t.Fatalf("select eraser tool: %v", err)
	}
	// Sweep across locked createdRect -> must NOT erase!
	countBeforeLockedErase := len(cv.Scene().Elements)
	tt.Press(360, 600)
	tt.Move(380, 620)
	tt.Release(380, 620)
	if len(cv.Scene().Elements) != countBeforeLockedErase {
		t.Fatalf("eraser erased a locked element! count %d -> %d", countBeforeLockedErase, len(cv.Scene().Elements))
	}
	// Unlock via selection mini-bar and erase!
	cv.SetTool(ToolSelect)
	cv.selected = map[string]bool{createdRectID: true}
	tt.Frame()
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("click Unlock in contextual selection mini-bar failed: %v", err)
	}
	if err := tt.Click("Eraser"); err != nil {
		t.Fatalf("reselect eraser tool: %v", err)
	}
	tt.Press(360, 600)
	tt.Move(380, 620)
	tt.Release(380, 620)
	if len(cv.Scene().Elements) != countBeforeLockedErase-1 {
		t.Fatalf("expected eraser to remove unlocked rect; count %d -> %d", countBeforeLockedErase, len(cv.Scene().Elements))
	}
	cv.Undo()
	if len(cv.Scene().Elements) != countBeforeLockedErase {
		t.Fatalf("expected Undo to restore erased rect; count=%d want %d", len(cv.Scene().Elements), countBeforeLockedErase)
	}

	// --- 5. Draw pressure-sensitive stylus pen stroke ---
	if err := tt.Click("Draw"); err != nil {
		t.Fatalf("select pen tool: %v", err)
	}
	beforePenCount := len(cv.Scene().Elements)
	tt.UsePointer(ui.PointerPen, 0.3)
	tt.Press(520, 560)
	tt.UsePointer(ui.PointerPen, 0.85)
	tt.Move(570, 580)
	tt.UsePointer(ui.PointerPen, 0.65)
	tt.Move(620, 570)
	tt.Release(620, 570)
	tt.UsePointer(ui.PointerMouse, 0.5)
	if len(cv.Scene().Elements) != beforePenCount+1 {
		t.Fatalf("expected pen stroke added, got %d elements", len(cv.Scene().Elements))
	}
	lastEl := cv.Scene().Elements[len(cv.Scene().Elements)-1]
	if lastEl.Type != ElementPen || !HasRealStylusPressure(lastEl.Points) {
		t.Fatalf("expected pen element with stylus pressure, got %+v", lastEl)
	}

	// --- 6. Expanded NoteCard pointer pass-through while drawing arrow! ---
	// Expanded noteCard is at (980, 80, 420x360). With ToolArrow active, press-drag over its interior
	// MUST pass through to the canvas surface and draw an arrow!
	if err := tt.Click("Connector"); err != nil {
		t.Fatalf("select arrow tool: %v", err)
	}
	beforeArrowCount := len(cv.Scene().Elements)
	tt.Press(1060, 220)
	tt.Move(1240, 260)
	tt.Release(1240, 260)
	if len(cv.Scene().Elements) != beforeArrowCount+1 {
		t.Fatalf("expected arrow drawing to pass through expanded NoteCard body; count remained %d", len(cv.Scene().Elements))
	}

	// --- 7. Marquee + Frame lockstep move ---
	if err := tt.Click("Select"); err != nil {
		t.Fatalf("select Select tool: %v", err)
	}
	// Marquee around pen_1 (740, 140) and img_1 (740, 220).
	tt.Press(725, 130)
	tt.Move(920, 340)
	tt.Release(920, 340)
	if !cv.selected["pen_1"] || !cv.selected["img_1"] {
		t.Fatalf("expected marquee to select pen_1 and img_1, got %v", cv.SelectedIDs())
	}

	// Drag frame_1 header (240, 80) by (+32, +32) -> verify frame_1, child rect_1, AND bound arrow_1 move in lockstep!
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
	tt.Press(260, 76)
	tt.Move(292, 108)
	tt.Release(292, 108)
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

	// --- 8. Select sticky note & click contextual mini-bar sticky tone dot (0 click-through!) ---
	countBeforeProp := len(cv.Scene().Elements)
	tt.ClickAt(float32(stickyCenter.X), float32(stickyCenter.Y))
	if !cv.selected["sticky_1"] {
		t.Fatalf("expected sticky_1 selected, selected=%v", cv.SelectedIDs())
	}
	if err := tt.Click("Sticky: Green"); err != nil {
		t.Fatalf("click mint sticky tone in contextual selection mini-bar failed: %v", err)
	}
	if len(cv.Scene().Elements) != countBeforeProp {
		t.Fatalf("clicking contextual selection mini-bar caused accidental element creation")
	}
	if !cv.selected["sticky_1"] {
		t.Fatalf("clicking contextual selection mini-bar deselected sticky_1")
	}
	for _, el := range cv.Scene().Elements {
		if el.ID == "sticky_1" && el.Tone != StickyMint {
			t.Fatalf("expected sticky_1 tone to switch to mint, got %s", el.Tone)
		}
	}

	// --- 8b. Select NoteCard & test Contextual Selection Mini-Bar (Expand/Collapse icon, Open note, Remove) ---
	cv.selected = map[string]bool{"note_compact_1": true}
	tt.Frame()
	if _, ok := tt.Access("Expand card"); !ok {
		t.Fatalf("expected NoteCard contextual selection mini-bar with 'Expand card' icon button; access=%+v", tt.AccessAll())
	}
	if _, dup := tt.Access("Open note"); dup {
		t.Fatalf("expected compact NoteCard selection mini-bar to omit duplicate 'Open note' icon button")
	}
	cv.openContextMenu(Point{X: 800, Y: 400}, "note_compact_1")
	tt.Frame()
	if err := tt.Click("Open note"); err != nil {
		t.Fatalf("click Open note in NoteCard context menu failed: %v", err)
	}
	tt.Frame()
	mu.Lock()
	gotOpened := append([]string(nil), openedNotes...)
	mu.Unlock()
	if len(gotOpened) == 0 || gotOpened[len(gotOpened)-1] != "note-1" {
		t.Fatalf("expected Open note to call deps.OpenNote('note-1'), got %v", gotOpened)
	}
	if err := tt.Click("Expand card"); err != nil {
		t.Fatalf("click Expand card toggle in NoteCard selection mini-bar failed: %v", err)
	}
	for _, el := range cv.Scene().Elements {
		if el.ID == "note_compact_1" && el.DisplayMode != NoteCardExpanded {
			t.Fatalf("expected NoteCard mode toggle to switch to NoteCardExpanded, got %s", el.DisplayMode)
		}
	}
	if _, ok := tt.Access("Collapse card"); !ok {
		t.Fatalf("expected NoteCard mini-bar toggle label to update to 'Collapse card'; access=%+v", tt.AccessAll())
	}
	if err := tt.Click("Collapse card"); err != nil {
		t.Fatalf("click Collapse card toggle in NoteCard selection mini-bar failed: %v", err)
	}
	countBeforeMiniBarDel := len(cv.Scene().Elements)
	if err := tt.Click("Remove from canvas"); err != nil {
		t.Fatalf("click Remove from canvas in NoteCard selection mini-bar failed: %v", err)
	}
	if len(cv.Scene().Elements) != countBeforeMiniBarDel-1 {
		t.Fatalf("expected NoteCard Remove from canvas in mini-bar to detach card; count %d -> %d", countBeforeMiniBarDel, len(cv.Scene().Elements))
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo after NoteCard mini-bar delete failed: %v", err)
	}
	if len(cv.Scene().Elements) != countBeforeMiniBarDel {
		t.Fatalf("expected Undo to restore deleted NoteCard")
	}

	// --- 9. Right-click blank canvas -> Calm Popover context menu -> create note & attach ---
	countBeforeCtx := len(cv.Scene().Elements)
	tt.RightClickAt(320, 760)
	if !cv.ContextMenuOpen() {
		t.Fatalf("expected blank canvas context menu to open")
	}
	if err := tt.Click("Create & attach note"); err != nil {
		t.Fatalf("click blank context menu item failed: %v", err)
	}
	if cv.ContextMenuOpen() {
		t.Fatalf("expected context menu to close after clicking item")
	}
	if len(cv.Scene().Elements) != countBeforeCtx+1 {
		t.Fatalf("expected new noteCard created via context menu; count %d -> %d", countBeforeCtx, len(cv.Scene().Elements))
	}

	// --- 10. Right-click element -> duplicate ---
	countBeforeDup := len(cv.Scene().Elements)
	tt.RightClickAt(float32(stickyCenter.X), float32(stickyCenter.Y))
	if !cv.ContextMenuOpen() {
		t.Fatalf("expected element context menu to open")
	}
	if err := tt.Click("Duplicate"); err != nil {
		t.Fatalf("click duplicate in element context menu failed: %v", err)
	}
	if len(cv.Scene().Elements) != countBeforeDup+1 {
		t.Fatalf("expected duplicate to add +1 element; count %d -> %d", countBeforeDup, len(cv.Scene().Elements))
	}

	// --- 11. Open NoteCardPickerModal (design.Dialog) via bottom dock -> search & attach note-3 ---
	countBeforePick := len(cv.Scene().Elements)
	if err := tt.Click("Attach note"); err != nil {
		t.Fatalf("click Attach note dock button failed: %v", err)
	}
	if !cv.PickerOpen() {
		t.Fatalf("expected NoteCardPickerModal to be open")
	}
	if !tt.HasText("Attach note") || !tt.HasText("Attached") || !tt.HasText("待附加的产品想法") {
		t.Fatalf("expected picker Dialog to show title, 'Attached' badge, and '待附加的产品想法'; texts=%v", tt.Texts())
	}
	if err := tt.Click("待附加的产品想法"); err != nil {
		t.Fatalf("single-click note row to attach in picker Dialog failed: %v", err)
	}
	if cv.PickerOpen() {
		t.Fatalf("expected picker Dialog to close immediately after single-click attach")
	}
	if len(cv.Scene().Elements) != countBeforePick+1 {
		t.Fatalf("expected picker attach to add +1 noteCard; count %d -> %d", countBeforePick, len(cv.Scene().Elements))
	}

	// --- 12. Help shortcut Dialog via '?' keyboard shortcut ---
	tt.Key(ui.Shift, ui.KeySlash)
	if !cv.HelpOpen() {
		t.Fatalf("expected Help shortcut Dialog to open on '?' shortcut")
	}
	if !tt.HasText("Canvas shortcuts") || !tt.HasText("Tools") || !tt.HasText("Canvas & view") {
		t.Fatalf("expected Help shortcut Dialog sections; texts=%v", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("close Help Dialog failed: %v", err)
	}
	if cv.HelpOpen() {
		t.Fatalf("expected Help Dialog to close")
	}

	// --- 13. Detach NoteCard & Undo restores it cleanly ---
	countBeforeDetach := len(cv.Scene().Elements)
	cv.detachNoteCard("note_compact_1")
	if len(cv.Scene().Elements) != countBeforeDetach-1 {
		t.Fatalf("expected detachNoteCard to remove note_compact_1; count %d -> %d", countBeforeDetach, len(cv.Scene().Elements))
	}
	cv.Undo()
	if len(cv.Scene().Elements) != countBeforeDetach {
		t.Fatalf("expected Undo to restore detached noteCard")
	}

	// --- 14. Pinch zoom & Calm Bottom-Left Zoom Pill ---
	prevZoom := cv.ZoomPercent()
	tt.Pinch(720, 450, 1.5)
	if cv.ZoomPercent() <= prevZoom {
		t.Fatalf("expected InputZoom pinch to increase zoom: before=%d after=%d", prevZoom, cv.ZoomPercent())
	}
	if err := tt.Click("Reset zoom"); err != nil {
		t.Fatalf("click bottom-left Reset zoom pill failed: %v", err)
	}
	if cv.ZoomPercent() != 100 {
		t.Fatalf("expected Reset zoom -> 100%%, got %d%%", cv.ZoomPercent())
	}
	if err := tt.Click("Zoom in"); err != nil {
		t.Fatalf("click Zoom in failed: %v", err)
	}
	if cv.ZoomPercent() <= 100 {
		t.Fatalf("expected Zoom in to increase above 100%%, got %d%%", cv.ZoomPercent())
	}
	if err := tt.Click("Zoom out"); err != nil {
		t.Fatalf("click Zoom out failed: %v", err)
	}

	// --- 15. Native sidebar note/folder drop & Finder image file drop ---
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
	if len(cv.Scene().Elements) != beforeFolderDrop+4 {
		t.Fatalf("expected handleDropFolder to add frame + 3 noteCards (+4), got +%d", len(cv.Scene().Elements)-beforeFolderDrop)
	}

	tmpImg := filepath.Join(t.TempDir(), "drop.png")
	if err := os.WriteFile(tmpImg, samplePNG, 0o600); err != nil {
		t.Fatalf("write temp png: %v", err)
	}
	beforeFileDrop := len(cv.Scene().Elements)
	tt.DropFiles(500, 500, tmpImg)
	if len(cv.Scene().Elements) != beforeFileDrop+1 {
		t.Fatalf("expected Finder DropFiles to insert image element (+1), got +%d", len(cv.Scene().Elements)-beforeFileDrop)
	}

	// --- 16. Double-click inline TextArea editing (CJK + single-key shortcut suppression!) ---
	cv.startInlineEdit("text_1")
	tt.Frame()
	if cv.inlineEdit == nil {
		t.Fatalf("expected inlineEdit active")
	}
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

	// --- 17. FlushSave persists valid SceneJSON & ThumbnailSVG ---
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

func TestCalmChromeLightAndDarkOverlays(t *testing.T) {
	deps := contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary {
			return []noteops.NoteSummary{
				{ID: "n1", Title: "产品需求评审", FolderPath: "产品/Q4", Excerpt: "核心画板 chrome 迁移与组件化"},
				{ID: "n2", Title: "GPU 渲染优化清单", FolderPath: "研发/图形", Excerpt: "减少跨帧 Element 持有"},
			}
		},
		CreateNoteForAttach: func(title string, folderID *string) (*noteops.NoteSummary, error) {
			return &noteops.NoteSummary{ID: "n-new", Title: title}, nil
		},
		OpenNote: func(noteID string) {},
	}

	cv := New(deps)
	cv.LoadScene("wb-chrome", makeRichSampleScene("n1", "n2"))
	cv.selected = map[string]bool{"rect_1": true}

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			// 1. Render main canvas + bottom Dock + contextual Selection Mini-Bar + bottom-left Zoom Pill.
			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(dark, func() {
					cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-chrome"})
				})
			}, 1280, 800, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetDark(dark)
			tt.Frame()
			if _, ok := tt.Access("Fill color"); !ok {
				t.Fatalf("missing fill popover trigger in %s mode: %+v", mode, tt.AccessAll())
			}
			if _, ok := tt.Access("Stroke color & width"); !ok {
				t.Fatalf("missing stroke popover trigger in %s mode: %+v", mode, tt.AccessAll())
			}
			if tt.HasText("Opacity") || tt.HasText("Corners") || tt.HasText("Actions") || tt.HasText("Space to pan") {
				t.Fatalf("legacy left panel or hint banner appeared in %s mode: %v", mode, tt.Texts())
			}
			cv.shapesMenuOpen = true
			tt.Frame()
			if !tt.HasText("Rectangle") || !tt.HasText("Ellipse") || !tt.HasText("Diamond") || !tt.HasText("Line") || !tt.HasText("Frame") {
				t.Fatalf("missing Shapes popover options in %s mode: %v", mode, tt.Texts())
			}
			var mainBuf bytes.Buffer
			if err := png.Encode(&mainBuf, tt.Image()); err != nil || mainBuf.Len() < 1000 {
				t.Fatalf("main board %s PNG encode failed: err=%v len=%d", mode, err, mainBuf.Len())
			}
			cv.shapesMenuOpen = false

			// 2. Render open Note Card Picker Dialog.
			cv.OpenNotePicker()
			tt.Frame()
			if !tt.HasText("Attach note") || !tt.HasText("产品需求评审") {
				t.Fatalf("missing Note Card Picker Dialog in %s mode: %v", mode, tt.Texts())
			}
			var pickerBuf bytes.Buffer
			if err := png.Encode(&pickerBuf, tt.Image()); err != nil || pickerBuf.Len() < 1000 {
				t.Fatalf("picker Dialog %s PNG encode failed: err=%v len=%d", mode, err, pickerBuf.Len())
			}
			cv.picker.open = false

			// 3. Render open Help Shortcuts Dialog.
			cv.SetHelpOpen(true)
			tt.Frame()
			if !tt.HasText("Canvas shortcuts") || !tt.HasText("Editing & actions") {
				t.Fatalf("missing Help Shortcuts Dialog in %s mode: %v", mode, tt.Texts())
			}
			var helpBuf bytes.Buffer
			if err := png.Encode(&helpBuf, tt.Image()); err != nil || helpBuf.Len() < 1000 {
				t.Fatalf("help Dialog %s PNG encode failed: err=%v len=%d", mode, err, helpBuf.Len())
			}
			cv.SetHelpOpen(false)
		})
	}
}

func TestEmbeddedPreviewModeAndOpenModal(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-embed-1", makeRichSampleScene("n1", "n2"))

	openedID := ""
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{
				WhiteboardID: "wb-embed-1",
				Embedded:     true,
				Height:       240,
				OnOpenModal: func(wbID string) {
					openedID = wbID
				},
			})
		})
	}, 720, 300, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// Seamless transparent embedded preview renders fit-all diagram without redundant header/Edit button chrome.
	if tt.Image() == nil {
		t.Fatalf("expected non-nil rendered image for embedded preview")
	}
	if tt.HasText("Edit whiteboard") || tt.HasText("Elements") {
		t.Fatalf("expected seamless embedded preview without duplicate Edit button or element count badge; texts=%v", tt.Texts())
	}
	_ = openedID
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

	var measuredFolderW, measuredTagW float32
	var fittedFolder string
	ui.Render(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Box(c).Size(320, 200).Draw(func(p *ui.Painter, r ui.Rect) {
				fittedFolder, measuredFolderW = fitTextToPainterWidth(p, "工作空间/架构设计", 148-12, 10.5)
				_, measuredTagW = fitTextToPainterWidth(p, "#架构", 80, 10.5)
			})
		})
	}, 320, 200, 1)

	if fittedFolder == "" || measuredFolderW <= 0 || measuredTagW <= 0 {
		t.Fatalf("expected positive shaped widths: folder=%q(%.1f) tag=%.1f", fittedFolder, measuredFolderW, measuredTagW)
	}
	if fittedFolder == "工作空间/架构设计" && measuredFolderW < 75 {
		t.Fatalf("expected realistic CJK shaped width for '工作空间/架构设计', got %.1f", measuredFolderW)
	}
	folderPillW := measuredFolderW + 12
	tagPillW := measuredTagW + 12
	if folderPillW+6+tagPillW > 256 {
		t.Fatalf("folder badge (%.1f) + gap + #架构 (%.1f) exceeded card interior 256px", folderPillW, tagPillW)
	}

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
				Text:         "Calm Shell 主壳",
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
				Title:       "Mote 纯原生架构总纲",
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
					Title:      "Mote 纯原生架构总纲",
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

			clampedX := clampFloat(tc.end.X, pill.X, pill.X+pill.Width)
			clampedY := clampFloat(tc.end.Y, pill.Y, pill.Y+pill.Height)
			distToTip := Distance(tc.end, Point{X: clampedX, Y: clampedY})
			if distToTip < 6.0 {
				t.Fatalf("label pill %+v too close to arrowhead tip %+v (dist=%.2f < 6.0)", pill, tc.end, distToTip)
			}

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
			bounds := ElementBounds(el, byID)
			if pill.X < bounds.X-1 || pill.Y < bounds.Y-1 ||
				pill.X+pill.Width > bounds.X+bounds.Width+1 ||
				pill.Y+pill.Height > bounds.Y+bounds.Height+1 {
				t.Fatalf("ElementBounds %+v does not enclose offset label pill %+v", bounds, pill)
			}
		})
	}
}

func TestWrapTextLinesPrefersWordBoundaries(t *testing.T) {
	assertLines := func(t *testing.T, got, want []string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %d lines %q, want %d lines %q", len(got), got, len(want), want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("line[%d] = %q, want %q (all=%q)", i, got[i], want[i], got)
			}
		}
	}

	t.Run("SQLite WAL wraps at space boundary", func(t *testing.T) {
		// At fontSize=14, "SQLite " is ~54.6 and "WAL" is ~26.0 -> total ~80.6 > 76.
		// Previously rune-wrapping produced ["SQLite WA", "L"]; word wrapping must keep WAL intact.
		got := wrapTextLines("SQLite WAL", 76, 14)
		assertLines(t, got, []string{"SQLite", "WAL"})
	})

	t.Run("MyGo GPU 管线 wraps without splitting ASCII words", func(t *testing.T) {
		// Width 76 fits "MyGo GPU" (~66.4) + space (5.6) = 72.0, while "管" (~15.4) pushes to line 2.
		got := wrapTextLines("MyGo GPU 管线", 76, 14)
		assertLines(t, got, []string{"MyGo GPU", "管线"})

		// Width 44 fits "MyGo" (~34.7), "GPU" (~26.0), and "管线" (~30.8) on separate lines without splitting any ASCII word.
		gotNarrow := wrapTextLines("MyGo GPU 管线", 44, 14)
		assertLines(t, gotNarrow, []string{"MyGo", "GPU", "管线"})

		// Width 52 keeps "MyGo" and "GPU" intact while wrapping CJK runes naturally.
		gotMid := wrapTextLines("MyGo GPU 管线", 52, 14)
		assertLines(t, gotMid, []string{"MyGo", "GPU 管", "线"})
	})

	t.Run("CJK before Latin word keeps MyGo intact", func(t *testing.T) {
		// Width 48 fits "原生 " (~36.4) + "My" but not "MyGo" (~34.7); must never emit "MyG" / "o".
		got := wrapTextLines("原生 MyGo 管线", 48, 14)
		assertLines(t, got, []string{"原生", "MyGo", "管线"})
	})

	t.Run("ultra-long unspaced ASCII token still wraps cleanly", func(t *testing.T) {
		got := wrapTextLines("SuperLongUnspacedToken", 60, 14)
		if len(got) < 2 {
			t.Fatalf("expected ultra-long unspaced token to wrap into >=2 lines, got %q", got)
		}
		if strings.Join(got, "") != "SuperLongUnspacedToken" {
			t.Fatalf("rejoined wrapped token = %q, want original", strings.Join(got, ""))
		}
	})
}

func TestIssue36DockActiveMatchedPillRendersIconAboveAccentSurface(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "Light"
		if dark {
			mode = "Dark"
		}
		t.Run(mode, func(t *testing.T) {
			theme.WithDark(dark, func() {
				cv := New(contracts.WhiteboardDeps{})
				cv.SetTool(ToolSelect)

				tt := ui.NewTesterWith(func(c *ui.Context) {
					cv.Render(c, contracts.WhiteboardProps{
						WhiteboardID: "wb-pill-zindex",
					})
				}, 960, 640, ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				tt.Frame()
				tt.Frame()

				acc, ok := tt.Access("Select")
				if !ok {
					t.Fatalf("expected Select dock tool button")
				}
				r := acc.Bounds
				img := tt.Image()
				// Active dock tool uses BrandAccent pill behind white BrandAccentForeground icon.
				// Verify BOTH pill pixels AND high-luminance icon pixels exist inside the button interior.
				brightIconPx := 0
				accentPillPx := 0
				for y := int(r.Y + 4); y < int(r.Y+r.H-4); y++ {
					for x := int(r.X + 4); x < int(r.X+r.W-4); x++ {
						px := img.RGBAAt(x, y)
						if px.R > 210 && px.G > 210 && px.B > 210 {
							brightIconPx++
						}
						if px.B > px.R+50 || (px.R < 60 && px.G < 60 && px.B < 60) {
							accentPillPx++
						}
					}
				}
				if brightIconPx < 10 {
					t.Fatalf("active Select dock button (%+v) has only %d bright icon pixels — wb-dock-active-pill is covering the icon!", r, brightIconPx)
				}
				if accentPillPx < 20 {
					t.Fatalf("active Select dock button (%+v) has only %d accent pill pixels", r, accentPillPx)
				}

				// Click Pan to confirm PassThrough() click-through works on dock tools too.
				if err := tt.Click("Pan"); err != nil {
					t.Fatalf("Click('Pan') failed: %v", err)
				}
				tt.Frame()
				if cv.tool != ToolHand {
					t.Fatalf("expected tool ToolHand after clicking Pan, got %v", cv.tool)
				}
			})
		})
	}
}

func TestStage5SelectionMiniBarStickyLockStrokeStyleAndConnectorControls(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.scene = Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:      "sticky_1",
				Type:    ElementSticky,
				X:       120,
				Y:       160,
				Width:   180,
				Height:  160,
				Tone:    StickySun,
				Opacity: 1,
			},
			{
				ID:          "rect_1",
				Type:        ElementRect,
				X:           360,
				Y:           160,
				Width:       160,
				Height:      90,
				StrokeColor: "ink",
				FillColor:   "transparent",
				StrokeWidth: 2,
				StrokeStyle: StrokeSolid,
				Opacity:     1,
			},
			{
				ID:             "arrow_1",
				Type:           ElementArrow,
				X:              600,
				Y:              200,
				Width:          180,
				Height:         1,
				StrokeColor:    "ink",
				StrokeWidth:    2,
				StrokeStyle:    StrokeSolid,
				Opacity:        1,
				StartPoint:     Point{X: 600, Y: 200},
				EndPoint:       Point{X: 780, Y: 200},
				Routing:        RoutingStraight,
				StartArrowhead: ArrowheadNone,
				EndArrowhead:   ArrowheadArrow,
			},
		},
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-stage5-bar"})
		})
	}, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. Sticky selection exposes Lock / Unlock (wb-sel-lock) between Duplicate and Delete.
	cv.selected = map[string]bool{"sticky_1": true}
	tt.Frame()
	if err := tt.Click("Lock"); err != nil {
		t.Fatalf("clicking Sticky wb-sel-lock failed: %v", err)
	}
	tt.Frame()
	if !cv.scene.Elements[0].Locked {
		t.Fatalf("expected sticky_1 to be locked after clicking Lock")
	}
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("clicking Sticky Unlock failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[0].Locked {
		t.Fatalf("expected sticky_1 to be unlocked after clicking Unlock")
	}

	// 2. Shape selection exposes Solid / Dashed stroke style buttons inside Stroke popover.
	cv.selected = map[string]bool{"rect_1": true}
	tt.Frame()
	if err := tt.Click("Stroke color & width"); err != nil {
		t.Fatalf("open shape Stroke popover failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Dashed"); err != nil {
		t.Fatalf("clicking shape Dashed toggle failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[1].StrokeStyle != StrokeDashed {
		t.Fatalf("expected rect_1 StrokeStyle=dashed, got %q", cv.scene.Elements[1].StrokeStyle)
	}
	if err := tt.Click("Solid"); err != nil {
		t.Fatalf("clicking shape Solid toggle failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[1].StrokeStyle != StrokeSolid {
		t.Fatalf("expected rect_1 StrokeStyle=solid, got %q", cv.scene.Elements[1].StrokeStyle)
	}

	// 3. Connector selection exposes Dashed (in Stroke popover), Straight/Curved routing, and None/End/Both arrowheads (in Connector popover).
	cv.selected = map[string]bool{"arrow_1": true}
	tt.Frame()
	if err := tt.Click("Connector style"); err != nil {
		t.Fatalf("open connector style popover failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Curved"); err != nil {
		t.Fatalf("clicking connector Curved routing failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[2].Routing != RoutingCurved {
		t.Fatalf("expected arrow_1 Routing=curved, got %q", cv.scene.Elements[2].Routing)
	}
	if err := tt.Click("Both ends"); err != nil {
		t.Fatalf("clicking connector Both ends arrowhead failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[2].StartArrowhead != ArrowheadArrow || cv.scene.Elements[2].EndArrowhead != ArrowheadArrow {
		t.Fatalf("expected both arrowheads=arrow, got start=%q end=%q", cv.scene.Elements[2].StartArrowhead, cv.scene.Elements[2].EndArrowhead)
	}
	if err := tt.Click("No arrowheads"); err != nil {
		t.Fatalf("clicking connector No arrowheads failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[2].StartArrowhead != ArrowheadNone || cv.scene.Elements[2].EndArrowhead != ArrowheadNone {
		t.Fatalf("expected both arrowheads=none, got start=%q end=%q", cv.scene.Elements[2].StartArrowhead, cv.scene.Elements[2].EndArrowhead)
	}
	if err := tt.Click("End arrow"); err != nil {
		t.Fatalf("clicking connector End arrow failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[2].StartArrowhead != ArrowheadNone || cv.scene.Elements[2].EndArrowhead != ArrowheadArrow {
		t.Fatalf("expected end-only arrowhead, got start=%q end=%q", cv.scene.Elements[2].StartArrowhead, cv.scene.Elements[2].EndArrowhead)
	}
	if err := tt.Click("Straight"); err != nil {
		t.Fatalf("clicking connector Straight routing failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[2].Routing != RoutingStraight {
		t.Fatalf("expected arrow_1 Routing=straight, got %q", cv.scene.Elements[2].Routing)
	}
	if err := tt.Click("Stroke color & width"); err != nil {
		t.Fatalf("open connector stroke popover failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Dashed"); err != nil {
		t.Fatalf("clicking connector Dashed stroke failed: %v", err)
	}
	tt.Frame()
	if cv.scene.Elements[2].StrokeStyle != StrokeDashed {
		t.Fatalf("expected arrow_1 StrokeStyle=dashed, got %q", cv.scene.Elements[2].StrokeStyle)
	}
}

func TestStage5KeyboardArrowNudgeAndEnterEditOrToggle(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.scene = Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "rect_1",
				Type:        ElementRect,
				X:           100,
				Y:           100,
				Width:       160,
				Height:      80,
				StrokeColor: "ink",
				StrokeWidth: 2,
				Opacity:     1,
				Text:        "Node A",
			},
			{
				ID:          "rect_2",
				Type:        ElementRect,
				X:           420,
				Y:           100,
				Width:       160,
				Height:      80,
				StrokeColor: "ink",
				StrokeWidth: 2,
				Opacity:     1,
			},
			{
				ID:          "rect_locked",
				Type:        ElementRect,
				X:           100,
				Y:           260,
				Width:       120,
				Height:      60,
				StrokeColor: "ink",
				StrokeWidth: 2,
				Opacity:     1,
				Locked:      true,
			},
			{
				ID:             "arrow_bound",
				Type:           ElementArrow,
				X:              260,
				Y:              140,
				Width:          160,
				Height:         1,
				StrokeColor:    "ink",
				StrokeWidth:    2,
				Opacity:        1,
				StartPoint:     Point{X: 260, Y: 140},
				EndPoint:       Point{X: 420, Y: 140},
				StartBinding:   &ArrowBinding{ElementID: "rect_1", Anchor: AnchorRight},
				EndBinding:     &ArrowBinding{ElementID: "rect_2", Anchor: AnchorLeft},
				StartArrowhead: ArrowheadNone,
				EndArrowhead:   ArrowheadArrow,
			},
			{
				ID:          "nc_1",
				Type:        ElementNoteCard,
				X:           320,
				Y:           260,
				Width:       NoteCardCompactWidth,
				Height:      NoteCardCompactHeight,
				NoteID:      "note-1",
				Title:       "Design Doc",
				DisplayMode: NoteCardCompact,
				Opacity:     1,
			},
		},
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-stage5-keys"})
		})
	}, 1200, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})

	// 1. ArrowRight (+1) and Shift+ArrowDown (+GridSize) nudge unlocked selection and sync bound connectors.
	cv.selected = map[string]bool{"rect_1": true, "rect_locked": true}
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if cv.scene.Elements[0].X != 101 || cv.scene.Elements[0].Y != 100 {
		t.Fatalf("after ArrowRight rect_1=(%.1f,%.1f), want (101,100)", cv.scene.Elements[0].X, cv.scene.Elements[0].Y)
	}
	if cv.scene.Elements[2].X != 100 {
		t.Fatalf("locked element must not nudge: got X=%.1f", cv.scene.Elements[2].X)
	}
	if cv.scene.Elements[3].StartPoint.X != 261 || cv.scene.Elements[3].StartPoint.Y != 140 {
		t.Fatalf("bound connector StartPoint=(%.1f,%.1f), want (261,140)", cv.scene.Elements[3].StartPoint.X, cv.scene.Elements[3].StartPoint.Y)
	}

	tt.Key(ui.Shift, ui.KeyDown)
	tt.Frame()
	if cv.scene.Elements[0].X != 101 || cv.scene.Elements[0].Y != 100+GridSize {
		t.Fatalf("after Shift+ArrowDown rect_1=(%.1f,%.1f), want (101,%.1f)", cv.scene.Elements[0].X, cv.scene.Elements[0].Y, 100+GridSize)
	}
	if cv.scene.Elements[3].StartPoint.X != 261 || cv.scene.Elements[3].StartPoint.Y != 140+GridSize {
		t.Fatalf("bound connector StartPoint after Shift+Down=(%.1f,%.1f), want (261,%.1f)", cv.scene.Elements[3].StartPoint.X, cv.scene.Elements[3].StartPoint.Y, 140+GridSize)
	}

	// Undo restores prior nudge cleanly.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if cv.scene.Elements[0].Y != 100 {
		t.Fatalf("expected Undo to revert Shift+ArrowDown nudge, got Y=%.1f", cv.scene.Elements[0].Y)
	}

	// 2. Enter on single unlocked shape starts inline edit.
	cv.selected = map[string]bool{"rect_1": true}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.inlineEdit == nil || cv.inlineEdit.elementID != "rect_1" {
		t.Fatalf("expected Enter on rect_1 to start inline edit, got %+v", cv.inlineEdit)
	}
	cv.cancelInlineEdit()
	tt.Frame()

	// 3. Enter on single unlocked NoteCard toggles compact <-> expanded.
	cv.selected = map[string]bool{"nc_1": true}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.scene.Elements[4].DisplayMode != NoteCardExpanded {
		t.Fatalf("expected Enter on compact NoteCard to expand, got %q", cv.scene.Elements[4].DisplayMode)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.scene.Elements[4].DisplayMode != NoteCardCompact {
		t.Fatalf("expected second Enter on expanded NoteCard to collapse, got %q", cv.scene.Elements[4].DisplayMode)
	}

	// 4. Enter on locked element does nothing.
	cv.selected = map[string]bool{"rect_locked": true}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.inlineEdit != nil {
		t.Fatalf("expected Enter on locked element to be ignored, got %+v", cv.inlineEdit)
	}
}

func TestStage5QuickConnectSelfSnapExclusionAndCrosshairCursor(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.scene = Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "rect_src",
				Type:        ElementRect,
				X:           140,
				Y:           160,
				Width:       160,
				Height:      90,
				StrokeColor: "ink",
				StrokeWidth: 2,
				Opacity:     1,
			},
			{
				ID:          "rect_dst",
				Type:        ElementRect,
				X:           480,
				Y:           160,
				Width:       160,
				Height:      90,
				StrokeColor: "ink",
				StrokeWidth: 2,
				Opacity:     1,
			},
		},
	}
	cv.tool = ToolSelect
	cv.selected = map[string]bool{"rect_src": true}

	ports := QuickConnectPorts(cv.scene.Elements[0], cv.scene.Viewport.Zoom)
	if len(ports) != 4 {
		t.Fatalf("expected 4 quick-connect ports, got %d", len(ports))
	}
	rightPort := ports[1]
	portScr := WorldToScreen(rightPort.PortPt, cv.scene.Viewport)

	// Hovering quick-connect port returns CursorCrosshair.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: float32(portScr.X), Y: float32(portScr.Y)})
	if cur := cv.currentCanvasCursor(); cur != ui.CursorCrosshair {
		t.Fatalf("expected CursorCrosshair when hovering quick-connect port, got %v", cur)
	}

	// Start dragging from rect_src's right port, then drag right over rect_src's own top & center anchors.
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: float32(portScr.X), Y: float32(portScr.Y)})
	if cv.drag == nil || cv.drag.mode != dragCreateConnector {
		t.Fatalf("expected dragCreateConnector to start, got %+v", cv.drag)
	}

	selfTop := GetElementAnchorPoint(cv.scene.Elements[0], AnchorTop)
	selfTopScr := WorldToScreen(selfTop, cv.scene.Viewport)
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: float32(selfTopScr.X), Y: float32(selfTopScr.Y)})
	if cv.drag.endAnchor != nil || cv.hoverAnchor != nil {
		t.Fatalf("quick-connect must never self-snap onto source element: endAnchor=%+v hoverAnchor=%+v", cv.drag.endAnchor, cv.hoverAnchor)
	}

	// Dragging onto rect_dst's left anchor snaps cleanly and binds on release.
	dstLeft := GetElementAnchorPoint(cv.scene.Elements[1], AnchorLeft)
	dstLeftScr := WorldToScreen(dstLeft, cv.scene.Viewport)
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: float32(dstLeftScr.X), Y: float32(dstLeftScr.Y)})
	if cv.drag.endAnchor == nil || cv.drag.endAnchor.ElementID != "rect_dst" {
		t.Fatalf("expected snap to rect_dst, got %+v", cv.drag.endAnchor)
	}
	cv.handleCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: float32(dstLeftScr.X), Y: float32(dstLeftScr.Y)})
	if len(cv.scene.Elements) != 3 {
		t.Fatalf("expected 3 elements after quick-connect release, got %d", len(cv.scene.Elements))
	}
	arrow := cv.scene.Elements[2]
	if arrow.StartBinding == nil || arrow.StartBinding.ElementID != "rect_src" ||
		arrow.EndBinding == nil || arrow.EndBinding.ElementID != "rect_dst" {
		t.Fatalf("expected bound arrow rect_src -> rect_dst, got start=%+v end=%+v", arrow.StartBinding, arrow.EndBinding)
	}
}

func TestStage5ExpandedNoteCardTopSelectionHandlesResizeAndQuickConnect(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.scene = Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "nc_exp",
				Type:        ElementNoteCard,
				X:           100,
				Y:           100,
				Width:       NoteCardExpandedDefaultWidth,
				Height:      NoteCardExpandedDefaultHeight,
				NoteID:      "note-exp",
				Title:       "Expanded Card",
				DisplayMode: NoteCardExpanded,
				Opacity:     1,
			},
			{
				ID:          "rect_target",
				Type:        ElementRect,
				X:           680,
				Y:           220,
				Width:       150,
				Height:      90,
				StrokeColor: "ink",
				StrokeWidth: 2,
				Opacity:     1,
			},
		},
	}
	cv.tool = ToolSelect
	cv.selected = map[string]bool{"nc_exp": true}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-stage5-top-handles"})
		})
	}, 1200, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Hover & drag SE resize handle inside nc-body overlap region (518, 458) -> (590, 520).
	seX := float32(100 + NoteCardExpandedDefaultWidth - 2)  // 518 (inside card body!)
	seY := float32(100 + NoteCardExpandedDefaultHeight - 2) // 458 (inside card body!)
	tt.Move(seX, seY)
	tt.Frame()
	if cur := tt.Cursor(); cur != ui.CursorResizeNWSE {
		t.Fatalf("expected CursorResizeNWSE over expanded NoteCard SE handle, got %v", cur)
	}

	tt.Press(seX, seY)
	tt.Move(seX+72, seY+62)
	tt.Frame()
	tt.Release(seX+72, seY+62)
	tt.Frame()

	nc := cv.scene.Elements[0]
	wantW := SnapToGrid(100+NoteCardExpandedDefaultWidth+72, cv.gridSnap) - 100
	wantH := SnapToGrid(100+NoteCardExpandedDefaultHeight+62, cv.gridSnap) - 100
	if math.Abs(nc.X-100) > 0.5 || math.Abs(nc.Y-100) > 0.5 {
		t.Fatalf("expected SE resize to keep NW anchor at (100,100), got (%.1f,%.1f)", nc.X, nc.Y)
	}
	if math.Abs(nc.Width-wantW) > 1.5 || math.Abs(nc.Height-wantH) > 1.5 {
		t.Fatalf("expected expanded NoteCard resized to %.1fx%.1f, got %.1fx%.1f", wantW, wantH, nc.Width, nc.Height)
	}

	// Undo restores original expanded NoteCard dimensions.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	nc = cv.scene.Elements[0]
	if math.Abs(nc.Width-NoteCardExpandedDefaultWidth) > 0.5 || math.Abs(nc.Height-NoteCardExpandedDefaultHeight) > 0.5 {
		t.Fatalf("expected Undo to restore %.1fx%.1f, got %.1fx%.1f", NoteCardExpandedDefaultWidth, NoteCardExpandedDefaultHeight, nc.Width, nc.Height)
	}

	// 2. Drag NW resize handle overlapping nc-hdr (102, 102) -> (82, 82) expands card up-left without nc-hdr intercepting.
	tt.Move(102, 102)
	tt.Frame()
	if cur := tt.Cursor(); cur != ui.CursorResizeNWSE {
		t.Fatalf("expected CursorResizeNWSE over expanded NoteCard NW handle, got %v", cur)
	}
	tt.Press(102, 102)
	tt.Move(82, 82)
	tt.Frame()
	tt.Release(82, 82)
	tt.Frame()
	nc = cv.scene.Elements[0]
	if math.Abs(nc.X-80) > 1.5 || math.Abs(nc.Y-80) > 1.5 {
		t.Fatalf("expected NW resize to move origin to (80,80), got (%.1f,%.1f)", nc.X, nc.Y)
	}

	// 3. Hover & drag right quick-connect port of expanded NoteCard to rect_target.
	ports := QuickConnectPorts(cv.scene.Elements[0], cv.scene.Viewport.Zoom)
	rightPort := WorldToScreen(ports[1].PortPt, cv.scene.Viewport)
	tt.Move(float32(rightPort.X), float32(rightPort.Y))
	tt.Frame()
	if cur := tt.Cursor(); cur != ui.CursorCrosshair {
		t.Fatalf("expected CursorCrosshair over expanded NoteCard quick-connect port, got %v", cur)
	}
	dstLeft := WorldToScreen(GetElementAnchorPoint(cv.scene.Elements[1], AnchorLeft), cv.scene.Viewport)
	tt.Press(float32(rightPort.X), float32(rightPort.Y))
	tt.Move(float32(dstLeft.X), float32(dstLeft.Y))
	tt.Frame()
	tt.Release(float32(dstLeft.X), float32(dstLeft.Y))
	tt.Frame()
	if len(cv.scene.Elements) != 3 {
		t.Fatalf("expected quick-connect from expanded NoteCard to create bound arrow, count=%d", len(cv.scene.Elements))
	}
	arrow := cv.scene.Elements[2]
	if arrow.StartBinding == nil || arrow.StartBinding.ElementID != "nc_exp" ||
		arrow.EndBinding == nil || arrow.EndBinding.ElementID != "rect_target" {
		t.Fatalf("expected bound arrow nc_exp -> rect_target, got start=%+v end=%+v", arrow.StartBinding, arrow.EndBinding)
	}
}

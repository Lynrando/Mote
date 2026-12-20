package noteops_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func setupWhiteboardOpsTest(t *testing.T) (*noteops.Service, <-chan any) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	broker := events.NewBroker()
	ch, unsub := broker.Subscribe()
	t.Cleanup(unsub)

	out := make(chan any, 64)
	go func() {
		for ev := range ch {
			select {
			case out <- ev:
			default:
			}
		}
	}()
	return noteops.NewService(store, broker), out
}

func f64(v float64) *float64 { return &v }
func sPtr(v string) *string  { return &v }
func iPtr(v int) *int        { return &v }

func TestWhiteboardTitleResolutionElementsConnectorsAndDesktopSceneCompat(t *testing.T) {
	ctx := context.Background()
	ops, _ := setupWhiteboardOpsTest(t)

	folder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Architecture"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Sync Protocol Spec",
		Content: "SQLite WAL + SSE sync details #arch",
		Folder:  folder.Path,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	wb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:  "System Architecture",
		Folder: folder.Path,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}

	// 1. Resolve whiteboard by exact ID, prefix, and case-insensitive title!
	for _, ref := range []string{wb.ID, wb.ID[:14], "system architecture", "  SYSTEM ARCHITECTURE  "} {
		got, err := ops.GetWhiteboard(ctx, ref)
		if err != nil || got.ID != wb.ID {
			t.Fatalf("GetWhiteboard(%q) failed: got=%+v err=%v", ref, got, err)
		}
	}

	// Duplicate active title -> ErrAmbiguousID; deleting duplicate restores unique active match.
	dupWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "System Architecture"})
	if err != nil {
		t.Fatalf("CreateWhiteboard dup: %v", err)
	}
	if _, err := ops.GetWhiteboard(ctx, "System Architecture"); !errors.Is(err, noteops.ErrAmbiguousID) {
		t.Fatalf("expected ErrAmbiguousID on duplicate title, got %v", err)
	}
	if _, err := ops.DeleteWhiteboard(ctx, dupWB.ID, false); err != nil {
		t.Fatalf("DeleteWhiteboard dup: %v", err)
	}
	if got, err := ops.GetWhiteboard(ctx, "System Architecture"); err != nil || got.ID != wb.ID {
		t.Fatalf("expected active whiteboard to win over trashed duplicate, got=%+v err=%v", got, err)
	}

	// 2. Add structured elements without raw JSON (rect, sticky, diamond, noteCard, frame, pen).
	rectRes, err := ops.AddWhiteboardElement(ctx, "system architecture", noteops.AddWhiteboardElementInput{
		Type:        "rect",
		X:           f64(100),
		Y:           f64(120),
		Width:       f64(180),
		Height:      f64(90),
		Text:        sPtr("API Gateway"),
		FillColor:   "tint-blue",
		StrokeColor: "blue",
	})
	if err != nil {
		t.Fatalf("AddWhiteboardElement rect: %v", err)
	}
	if rectRes.Element.StrokeColor != "#336df4" || rectRes.Element.FillColor != "tint-blue" {
		t.Fatalf("unexpected rect colors: %+v", rectRes.Element)
	}

	stickyRes, err := ops.AddWhiteboardElement(ctx, wb.ID[:18], noteops.AddWhiteboardElementInput{
		Type:       "sticky",
		Text:       sPtr("Keep latency < 5ms"),
		StickyTone: "mint",
	})
	if err != nil {
		t.Fatalf("AddWhiteboardElement sticky: %v", err)
	}
	if stickyRes.Element.Tone != "mint" || stickyRes.Element.Width != 200 || stickyRes.Element.Height != 180 {
		t.Fatalf("unexpected sticky defaults: %+v", stickyRes.Element)
	}

	diamondRes, err := ops.AddWhiteboardElement(ctx, "System Architecture", noteops.AddWhiteboardElementInput{
		Type:        "diamond",
		X:           f64(420),
		Y:           f64(115),
		Width:       f64(160),
		Height:      f64(100),
		Text:        sPtr("Server Online?"),
		StrokeStyle: "dashed",
		FillColor:   "amber",
	})
	if err != nil {
		t.Fatalf("AddWhiteboardElement diamond: %v", err)
	}

	cardRes, err := ops.AddWhiteboardElement(ctx, "System Architecture", noteops.AddWhiteboardElementInput{
		Type:        "noteCard",
		NoteID:      "Sync Protocol Spec", // resolved by note title!
		X:           f64(420),
		Y:           f64(320),
		DisplayMode: "compact",
	})
	if err != nil {
		t.Fatalf("AddWhiteboardElement noteCard: %v", err)
	}
	if cardRes.Element.NoteID != note.ID || cardRes.Element.DisplayMode != "compact" || cardRes.Element.Width != 280 {
		t.Fatalf("unexpected noteCard: %+v", cardRes.Element)
	}
	if len(cardRes.Whiteboard.AttachedNoteIDs) != 1 || cardRes.Whiteboard.AttachedNoteIDs[0] != note.ID {
		t.Fatalf("expected attached_note_ids=[%s], got %v", note.ID, cardRes.Whiteboard.AttachedNoteIDs)
	}
	if !strings.HasPrefix(cardRes.Whiteboard.ThumbnailSVG, "<svg ") {
		t.Fatalf("expected auto-computed thumbnail_svg, got %q", cardRes.Whiteboard.ThumbnailSVG)
	}

	// 3. Connect elements with auto-picked facing anchors AND explicit curved connector!
	conn1, err := ops.ConnectWhiteboardElements(ctx, "System Architecture", noteops.ConnectWhiteboardElementsInput{
		FromElementID: rectRes.Element.ID[:10],    // prefix resolution!
		ToElementID:   diamondRes.Element.ID[:11], // prefix resolution!
		Label:         "HTTP /healthz",
		Routing:       "straight",
	})
	if err != nil {
		t.Fatalf("ConnectWhiteboardElements straight: %v", err)
	}
	// rect center=(190,165), diamond center=(500,165) -> auto anchors MUST be right -> left!
	if conn1.Element.StartBinding == nil || conn1.Element.StartBinding.Anchor != "right" ||
		conn1.Element.EndBinding == nil || conn1.Element.EndBinding.Anchor != "left" {
		t.Fatalf("expected auto anchors right->left, got start=%+v end=%+v", conn1.Element.StartBinding, conn1.Element.EndBinding)
	}
	if conn1.Element.StartPoint.X != 280 || conn1.Element.StartPoint.Y != 165 ||
		conn1.Element.EndPoint.X != 420 || conn1.Element.EndPoint.Y != 165 {
		t.Fatalf("unexpected connector endpoints: start=%+v end=%+v", conn1.Element.StartPoint, conn1.Element.EndPoint)
	}

	conn2, err := ops.ConnectWhiteboardElements(ctx, "System Architecture", noteops.ConnectWhiteboardElementsInput{
		FromElementID: diamondRes.Element.ID,
		ToElementID:   cardRes.Element.ID,
		Label:         "Fallback WAL",
		Routing:       "curved",
		StrokeStyle:   "dashed",
		StrokeColor:   "emerald",
	})
	if err != nil {
		t.Fatalf("ConnectWhiteboardElements curved: %v", err)
	}
	// diamond center=(500,165), card center=(560,400) -> |dy|=235 > |dx|=60 -> bottom -> top!
	if conn2.Element.StartBinding.Anchor != "bottom" || conn2.Element.EndBinding.Anchor != "top" {
		t.Fatalf("expected auto anchors bottom->top, got start=%+v end=%+v", conn2.Element.StartBinding, conn2.Element.EndBinding)
	}

	// 4. Partial UpdateWhiteboardElement: move diamond & expand noteCard -> bound connectors sync automatically!
	updDiamond, err := ops.UpdateWhiteboardElement(ctx, "System Architecture", diamondRes.Element.ID[:11], noteops.UpdateWhiteboardElementInput{
		X:      f64(460),
		Text:   sPtr("Local Server Ready?"),
		ZIndex: iPtr(0),
	})
	if err != nil {
		t.Fatalf("UpdateWhiteboardElement diamond: %v", err)
	}
	if updDiamond.Element.ZIndex != 0 || updDiamond.Element.Text != "Local Server Ready?" {
		t.Fatalf("unexpected updated diamond: %+v", updDiamond.Element)
	}

	updCard, err := ops.UpdateWhiteboardElement(ctx, "System Architecture", cardRes.Element.ID[:9], noteops.UpdateWhiteboardElementInput{
		DisplayMode: sPtr("expanded"),
	})
	if err != nil {
		t.Fatalf("UpdateWhiteboardElement noteCard expanded: %v", err)
	}
	if updCard.Element.Width != 420 || updCard.Element.Height != 360 || updCard.Element.DisplayMode != "expanded" {
		t.Fatalf("expected expanded 420x360 noteCard, got %+v", updCard.Element)
	}

	listed, err := ops.ListWhiteboardElements(ctx, "System Architecture")
	if err != nil {
		t.Fatalf("ListWhiteboardElements: %v", err)
	}
	if listed.ElementCount != 6 || len(listed.Elements) != 6 {
		t.Fatalf("expected 6 elements, got %d", len(listed.Elements))
	}
	// Verify conn1 endPoint synced to moved diamond left anchor (x=460)!
	for _, el := range listed.Elements {
		if el.ID == conn1.Element.ID && el.EndPoint.X != 460 {
			t.Fatalf("expected conn1 EndPoint.X synced to 460 after moving diamond, got %+v", el.EndPoint)
		}
	}

	// 5. CRITICAL DESKTOP INTEROP CHECK: Decode SceneJSON strictly with internal/ui/whiteboard!
	fullWB, err := ops.GetWhiteboard(ctx, wb.ID)
	if err != nil {
		t.Fatalf("GetWhiteboard full: %v", err)
	}
	var strictScene noteops.WhiteboardScene
	if err := json.Unmarshal(fullWB.SceneJSON, &strictScene); err != nil {
		t.Fatalf("strict json.Unmarshal into noteops.WhiteboardScene failed: %v\nSceneJSON: %s", err, string(fullWB.SceneJSON))
	}
	parsedScene := noteops.ParseWhiteboardScene(fullWB.SceneJSON)
	if parsedScene.Version != noteops.WhiteboardSceneVersion || len(parsedScene.Elements) != 6 {
		t.Fatalf("unexpected parsedScene: version=%d elements=%d", parsedScene.Version, len(parsedScene.Elements))
	}
	desktopSVG := noteops.RenderWhiteboardSceneSVG(parsedScene, false)
	exportedSVG, err := ops.ExportWhiteboardSVG(ctx, "System Architecture")
	if err != nil {
		t.Fatalf("ExportWhiteboardSVG: %v", err)
	}
	for _, svgOut := range []string{desktopSVG, exportedSVG} {
		for _, want := range []string{"<svg ", "API Gateway", "Keep latency", "Ready?", "Sync Protocol Spec", "Fallback WAL"} {
			if !strings.Contains(svgOut, want) {
				t.Fatalf("expected %q in rendered SVG:\n%s", want, svgOut)
			}
		}
	}

	// 6. Delete element cleans up dangling bindings & updates AttachedNoteIDs; Clear resets scene.
	delRes, err := ops.DeleteWhiteboardElement(ctx, "System Architecture", cardRes.Element.ID[:9])
	if err != nil {
		t.Fatalf("DeleteWhiteboardElement noteCard: %v", err)
	}
	if !delRes.Deleted || len(delRes.Whiteboard.AttachedNoteIDs) != 0 || delRes.Whiteboard.ElementCount != 5 {
		t.Fatalf("unexpected DeleteWhiteboardElement result: %+v", delRes)
	}
	afterDelList, _ := ops.ListWhiteboardElements(ctx, wb.ID)
	for _, el := range afterDelList.Elements {
		if el.ID == conn2.Element.ID && el.EndBinding != nil {
			t.Fatalf("expected dangling EndBinding cleared on conn2, got %+v", el.EndBinding)
		}
	}

	cleared, err := ops.ClearWhiteboardElements(ctx, "System Architecture")
	if err != nil {
		t.Fatalf("ClearWhiteboardElements: %v", err)
	}
	if cleared.ElementCount != 0 || cleared.ThumbnailSVG != "" || len(cleared.AttachedNoteIDs) != 0 {
		t.Fatalf("expected empty cleared whiteboard, got %+v", cleared)
	}
}

func TestWhiteboardOrthogonalRoutingPreservationAndRESTAPI(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(tmpDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := config.Defaults()
	cfg.DataDir = tmpDir
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("cfg.Finalize: %v", err)
	}
	broker := events.NewBroker()
	ops := noteops.NewService(store, broker)

	srv := server.New(server.Dependencies{
		Config:  cfg,
		Store:   store,
		Broker:  broker,
		NoteOps: ops,
		Version: "test",
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	noteA, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Auth Service",
		Content: "JWT validation details",
	})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}
	noteB, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Audit Log",
		Content: "Append-only event log",
	})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}

	wb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title: "Orthogonal Routing Board",
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}

	box1, err := ops.AddWhiteboardElement(ctx, wb.ID, noteops.AddWhiteboardElementInput{
		Type:   "rect",
		X:      f64(100),
		Y:      f64(100),
		Width:  f64(160),
		Height: f64(90),
		Text:   sPtr("Ingress"),
	})
	if err != nil {
		t.Fatalf("AddWhiteboardElement box1: %v", err)
	}
	box2, err := ops.AddWhiteboardElement(ctx, wb.ID, noteops.AddWhiteboardElementInput{
		Type:   "rect",
		X:      f64(420),
		Y:      f64(260),
		Width:  f64(160),
		Height: f64(90),
		Text:   sPtr("Worker"),
	})
	if err != nil {
		t.Fatalf("AddWhiteboardElement box2: %v", err)
	}

	// (a1) AddWhiteboardElement with routing="orthogonal" via noteops.
	addedOrtho, err := ops.AddWhiteboardElement(ctx, wb.ID, noteops.AddWhiteboardElementInput{
		Type:       "arrow",
		Routing:    "orthogonal",
		StartPoint: &noteops.WhiteboardPoint{X: 100, Y: 300},
		EndPoint:   &noteops.WhiteboardPoint{X: 340, Y: 420},
		Label:      sPtr("Standalone Elbow"),
	})
	if err != nil {
		t.Fatalf("AddWhiteboardElement orthogonal: %v", err)
	}
	if addedOrtho.Element.Routing != "orthogonal" {
		t.Fatalf("expected added element routing='orthogonal', got %q", addedOrtho.Element.Routing)
	}

	// (a2) ConnectWhiteboardElements with routing="orthogonal" via noteops.
	connOrtho, err := ops.ConnectWhiteboardElements(ctx, wb.ID, noteops.ConnectWhiteboardElementsInput{
		FromElementID: box1.Element.ID,
		ToElementID:   box2.Element.ID,
		Routing:       "orthogonal",
		Label:         "Bound Elbow",
	})
	if err != nil {
		t.Fatalf("ConnectWhiteboardElements orthogonal: %v", err)
	}
	if connOrtho.Element.Routing != "orthogonal" {
		t.Fatalf("expected connected element routing='orthogonal', got %q", connOrtho.Element.Routing)
	}

	// (a3) UpdateWhiteboardElement switching straight -> orthogonal via noteops.
	straightLine, err := ops.AddWhiteboardElement(ctx, wb.ID, noteops.AddWhiteboardElementInput{
		Type:    "line",
		Routing: "straight",
	})
	if err != nil {
		t.Fatalf("AddWhiteboardElement straight line: %v", err)
	}
	upgradedLine, err := ops.UpdateWhiteboardElement(ctx, wb.ID, straightLine.Element.ID, noteops.UpdateWhiteboardElementInput{
		Routing: sPtr("orthogonal"),
	})
	if err != nil {
		t.Fatalf("UpdateWhiteboardElement to orthogonal: %v", err)
	}
	if upgradedLine.Element.Routing != "orthogonal" {
		t.Fatalf("expected updated line routing='orthogonal', got %q", upgradedLine.Element.Routing)
	}

	// Invalid routing value is still rejected cleanly.
	if _, err := ops.AddWhiteboardElement(ctx, wb.ID, noteops.AddWhiteboardElementInput{
		Type:    "arrow",
		Routing: "zigzag",
	}); err == nil {
		t.Fatal("expected BadRequestError for invalid routing 'zigzag'")
	}

	// (a4) REST API: POST /elements, POST /connect, and PATCH /elements/{elemId} with routing="orthogonal".
	doJSONReq := func(method, path string, payload any, wantStatus int) map[string]any {
		t.Helper()
		rawBody, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		req, err := http.NewRequestWithContext(ctx, method, ts.URL+path, bytes.NewReader(rawBody))
		if err != nil {
			t.Fatalf("NewRequest %s %s: %v", method, path, err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("HTTP %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != wantStatus {
			t.Fatalf("HTTP %s %s status=%d (want %d), body=%+v", method, path, resp.StatusCode, wantStatus, out)
		}
		return out
	}

	restAdded := doJSONReq(http.MethodPost, "/api/v1/whiteboards/"+wb.ID+"/elements", map[string]any{
		"type":        "arrow",
		"routing":     "orthogonal",
		"start_point": map[string]any{"x": 40, "y": 40},
		"end_point":   map[string]any{"x": 220, "y": 90},
		"label":       "REST Added Ortho",
	}, http.StatusCreated)
	restAddedEl := restAdded["element"].(map[string]any)
	restAddedID := restAddedEl["id"].(string)
	if restAddedEl["routing"] != "orthogonal" {
		t.Fatalf("REST POST /elements routing = %v, want 'orthogonal'", restAddedEl["routing"])
	}

	restConn := doJSONReq(http.MethodPost, "/api/v1/whiteboards/"+wb.ID+"/connect", map[string]any{
		"from_element_id": box2.Element.ID,
		"to_element_id":   box1.Element.ID,
		"routing":         "orthogonal",
		"label":           "REST Connected Ortho",
	}, http.StatusCreated)
	restConnEl := restConn["element"].(map[string]any)
	restConnID := restConnEl["id"].(string)
	if restConnEl["routing"] != "orthogonal" {
		t.Fatalf("REST POST /connect routing = %v, want 'orthogonal'", restConnEl["routing"])
	}

	// Switch upgradedLine back to curved, then back to orthogonal via REST PATCH!
	doJSONReq(http.MethodPatch, "/api/v1/whiteboards/"+wb.ID+"/elements/"+upgradedLine.Element.ID, map[string]any{
		"routing": "curved",
	}, http.StatusOK)
	restPatched := doJSONReq(http.MethodPatch, "/api/v1/whiteboards/"+wb.ID+"/elements/"+upgradedLine.Element.ID, map[string]any{
		"routing": "orthogonal",
	}, http.StatusOK)
	if restPatched["element"].(map[string]any)["routing"] != "orthogonal" {
		t.Fatalf("REST PATCH /elements routing = %v, want 'orthogonal'", restPatched["element"])
	}

	wantOrthoIDs := []string{
		addedOrtho.Element.ID,
		connOrtho.Element.ID,
		upgradedLine.Element.ID,
		restAddedID,
		restConnID,
	}

	assertAllOrthoPreserved := func(step string) {
		t.Helper()
		listed, err := ops.ListWhiteboardElements(ctx, wb.ID)
		if err != nil {
			t.Fatalf("%s: ListWhiteboardElements: %v", step, err)
		}
		byID := make(map[string]noteops.WhiteboardElement, len(listed.Elements))
		for _, el := range listed.Elements {
			byID[el.ID] = el
		}
		for _, id := range wantOrthoIDs {
			el, ok := byID[id]
			if !ok {
				t.Fatalf("%s: missing orthogonal connector %s", step, id)
			}
			if el.Routing != "orthogonal" {
				t.Fatalf("%s: connector %s routing reset to %q, want 'orthogonal'", step, id, el.Routing)
			}
		}

		fullWB, err := ops.GetWhiteboard(ctx, wb.ID)
		if err != nil {
			t.Fatalf("%s: GetWhiteboard: %v", step, err)
		}
		parsed := noteops.ParseWhiteboardScene(fullWB.SceneJSON)
		sceneByID := make(map[string]noteops.WhiteboardElement, len(parsed.Elements))
		for _, el := range parsed.Elements {
			sceneByID[el.ID] = el
		}
		for _, id := range wantOrthoIDs {
			if sceneByID[id].Routing != noteops.WhiteboardRoutingOrthogonal {
				t.Fatalf("%s: SceneJSON connector %s routing=%q, want %q", step, id, sceneByID[id].Routing, noteops.WhiteboardRoutingOrthogonal)
			}
		}
	}

	assertAllOrthoPreserved("initial creation")

	// (b1) UpdateWhiteboardElement on ANOTHER element (moving box1) must sync endpoints AND preserve all orthogonal connectors!
	if _, err := ops.UpdateWhiteboardElement(ctx, wb.ID, box1.Element.ID, noteops.UpdateWhiteboardElementInput{
		X:    f64(140),
		Text: sPtr("Ingress Moved"),
	}); err != nil {
		t.Fatalf("UpdateWhiteboardElement box1: %v", err)
	}
	assertAllOrthoPreserved("after UpdateWhiteboardElement on box1")

	// (b2) AttachNoteToWhiteboard must preserve all orthogonal connectors!
	if _, err := ops.AttachNoteToWhiteboard(ctx, wb.ID, noteops.AttachNoteToWhiteboardInput{
		NoteID:      noteA.ID,
		DisplayMode: "compact",
	}); err != nil {
		t.Fatalf("AttachNoteToWhiteboard noteA: %v", err)
	}
	assertAllOrthoPreserved("after AttachNoteToWhiteboard noteA")

	if _, err := ops.AttachNoteToWhiteboard(ctx, wb.ID, noteops.AttachNoteToWhiteboardInput{
		NoteID:      noteB.ID,
		DisplayMode: "expanded",
	}); err != nil {
		t.Fatalf("AttachNoteToWhiteboard noteB: %v", err)
	}
	assertAllOrthoPreserved("after AttachNoteToWhiteboard noteB")

	// (b3) DetachNoteFromWhiteboard must also preserve all orthogonal connectors!
	if _, err := ops.DetachNoteFromWhiteboard(ctx, wb.ID, noteB.ID); err != nil {
		t.Fatalf("DetachNoteFromWhiteboard noteB: %v", err)
	}
	assertAllOrthoPreserved("after DetachNoteFromWhiteboard noteB")

	// Verify ExportWhiteboardSVG renders orthogonal <path d="M ..."> cleanly.
	svgOut, err := ops.ExportWhiteboardSVG(ctx, wb.ID)
	if err != nil {
		t.Fatalf("ExportWhiteboardSVG: %v", err)
	}
	if !strings.Contains(svgOut, `<path d="M `) || !strings.Contains(svgOut, "Bound Elbow") {
		t.Fatalf("expected orthogonal <path> and label in SVG:\n%s", svgOut)
	}
}

func TestWhiteboardMermaidSequenceAndTintStrokesAndDarkSVG(t *testing.T) {
	ops, _ := setupWhiteboardOpsTest(t)
	ctx := context.Background()

	// 1. Sequence diagram must produce distinct staggered Y arrows, lifelines, notes, and frames
	seqSrc := `sequenceDiagram
  participant Client
  participant API
  loop Auth Check
    Client->>API: POST /login
    API-->>Client: 200 OK
  end
  Note over Client,API: Session active`

	rawScene, thumbSVG, count, err := noteops.MermaidToWhiteboardScene(seqSrc)
	if err != nil {
		t.Fatalf("MermaidToWhiteboardScene(sequence): %v", err)
	}
	if count < 7 {
		t.Fatalf("expected >= 7 elements (frame, lifelines, headers, arrows, note), got %d", count)
	}
	if !strings.Contains(thumbSVG, "#336df4") {
		t.Fatalf("expected tint-blue participant stroke (#336df4) in thumbnail SVG, got:\n%s", thumbSVG)
	}

	var parsed struct {
		Elements []noteops.WhiteboardElement `json:"elements"`
	}
	if err := json.Unmarshal(rawScene, &parsed); err != nil {
		t.Fatalf("unmarshal sequence scene: %v", err)
	}
	var arrowYs []float64
	hasFrame, hasSticky, hasLifeline := false, false, false
	for _, el := range parsed.Elements {
		switch el.Type {
		case "frame":
			hasFrame = true
		case "sticky":
			hasSticky = true
		case "line":
			if el.StrokeStyle == "dashed" {
				hasLifeline = true
			}
		case "arrow":
			if el.StartPoint != nil {
				arrowYs = append(arrowYs, el.StartPoint.Y)
			}
		}
	}
	if !hasFrame || !hasSticky || !hasLifeline {
		t.Fatalf("expected frame=%v sticky=%v lifeline=%v all true", hasFrame, hasSticky, hasLifeline)
	}
	if len(arrowYs) != 2 || arrowYs[0] == arrowYs[1] {
		t.Fatalf("expected 2 distinct staggered Y message arrows, got %v", arrowYs)
	}

	// 2. Dark SVG export must emit dark background and light ink
	wb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "Sequence Test",
		SceneJSON: rawScene,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	darkSVG, err := ops.ExportWhiteboardSVGWithTheme(ctx, wb.ID, true)
	if err != nil {
		t.Fatalf("ExportWhiteboardSVGWithTheme(dark): %v", err)
	}
	if !strings.Contains(darkSVG, "#19191b") || !strings.Contains(darkSVG, "#60a5fa") {
		t.Fatalf("expected dark bg (#19191b) and lifted dark blue stroke (#60a5fa), got:\n%s", darkSVG)
	}
}

func TestWhiteboardDarkSVGPerceptualColorAdaptation(t *testing.T) {
	ops, _ := setupWhiteboardOpsTest(t)
	ctx := context.Background()

	scene := []byte(`{
		"version": 1,
		"viewport": {"x": 0, "y": 0, "zoom": 1},
		"elements": [
			{"id": "n1", "type": "rect", "x": 0, "y": 0, "width": 160, "height": 70, "strokeColor": "#111", "fillColor": "#f8fafc", "strokeWidth": 2, "strokeStyle": "solid", "opacity": 1, "text": "Light Paper"},
			{"id": "n2", "type": "rect", "x": 220, "y": 0, "width": 160, "height": 70, "strokeColor": "#1e3a8a", "fillColor": "#e6f7ff", "strokeWidth": 2, "strokeStyle": "solid", "opacity": 1, "text": "Custom Pastel"},
			{"id": "n3", "type": "rect", "x": 440, "y": 0, "width": 160, "height": 70, "strokeColor": "#333333", "fillColor": "#facc15", "strokeWidth": 2, "strokeStyle": "solid", "opacity": 1, "text": "Bright Gold"},
			{"id": "a1", "type": "arrow", "x": 160, "y": 35, "width": 60, "height": 0, "startPoint": {"x": 160, "y": 35}, "endPoint": {"x": 220, "y": 35}, "endArrowhead": "arrow", "strokeColor": "#0f172a", "fillColor": "transparent", "strokeWidth": 2, "strokeStyle": "solid", "opacity": 1}
		]
	}`)

	wb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "Dark Contrast Audit",
		SceneJSON: scene,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}

	darkSVG, err := ops.ExportWhiteboardSVGWithTheme(ctx, wb.ID, true)
	if err != nil {
		t.Fatalf("ExportWhiteboardSVGWithTheme(dark): %v", err)
	}
	for _, forbidden := range []string{`stroke="#111"`, `stroke="#333333"`, `stroke="#0f172a"`, `stroke="#1e3a8a"`, `fill="#f8fafc"`, `fill="#e6f7ff"`} {
		if strings.Contains(darkSVG, forbidden) {
			t.Fatalf("dark SVG leaked unadapted low-contrast color %s:\n%s", forbidden, darkSVG)
		}
	}
	if !strings.Contains(darkSVG, `fill="#232326"`) || !strings.Contains(darkSVG, `stroke="#f4f4f5"`) {
		t.Fatalf("expected adapted dark surface (#232326) and light ink stroke (#f4f4f5), got:\n%s", darkSVG)
	}
	// Bright gold fill (#facc15) stays vivid and automatically gets dark ink text (#1f2329) for contrast
	if !strings.Contains(darkSVG, `fill="#facc15"`) || !strings.Contains(darkSVG, `fill="#1f2329">Bright Gold</text>`) {
		t.Fatalf("expected dark contrast text (#1f2329) on bright #facc15 fill, got:\n%s", darkSVG)
	}
}

package mcp_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func callMCPTool(t *testing.T, h http.Handler, sid string, id int, name string, args map[string]any) map[string]any {
	t.Helper()
	rec, resp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if rec.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("tool %s failed: http=%d rpcErr=%+v", name, rec.Code, resp.Error)
	}
	raw, _ := json.Marshal(resp.Result)
	var toolRes struct {
		IsError           bool           `json:"isError"`
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &toolRes); err != nil {
		t.Fatalf("decode tool %s result: %v", name, err)
	}
	if toolRes.IsError {
		t.Fatalf("tool %s returned domain error: %+v", name, toolRes.Content)
	}
	return toolRes.StructuredContent
}

func TestMCPWhiteboardLifecycleElementsConnectorsAndResources(t *testing.T) {
	h, ops := setupMCPHandler(t)

	initRec, initResp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if initRec.Code != http.StatusOK || initResp.Error != nil {
		t.Fatalf("initialize failed: %+v", initResp.Error)
	}
	sid := initRec.Header().Get(mcp.HeaderSessionID)

	// 1. Verify resources/list includes mote://whiteboards and resources/templates/list includes mote://whiteboards/{id}
	_, resListResp := postMCP(t, h, sid, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "resources/list"})
	rawResList, _ := json.Marshal(resListResp.Result)
	if !strings.Contains(string(rawResList), `"mote://whiteboards"`) {
		t.Fatalf("expected mote://whiteboards in resources/list: %s", string(rawResList))
	}

	_, tplListResp := postMCP(t, h, sid, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "resources/templates/list"})
	rawTplList, _ := json.Marshal(tplListResp.Result)
	if !strings.Contains(string(rawTplList), `"mote://whiteboards/{id}"`) {
		t.Fatalf("expected mote://whiteboards/{id} in resources/templates/list: %s", string(rawTplList))
	}

	// 2. Create folder, note, and whiteboard via MCP tools
	callMCPTool(t, h, sid, 10, "create_folder", map[string]any{"name": "Product/Canvases"})
	noteSC := callMCPTool(t, h, sid, 11, "create_note", map[string]any{
		"title":   "Agent Canvas Design",
		"content": "Structured canvas tools for MCP agents #canvas",
		"folder":  "Product/Canvases",
	})
	noteID := noteSC["id"].(string)

	wbSC := callMCPTool(t, h, sid, 12, "create_whiteboard", map[string]any{
		"title":  "Agent Flow Draft",
		"folder": "Product/Canvases",
	})
	wbID := wbSC["id"].(string)

	// 3. update_whiteboard: rename, pin, move to root
	updWB := callMCPTool(t, h, sid, 13, "update_whiteboard", map[string]any{
		"id":     "agent flow draft",
		"title":  "Agent Flow v2",
		"pinned": true,
		"root":   true,
	})
	if updWB["title"] != "Agent Flow v2" || updWB["pinned"] != true || updWB["folder_id"] != nil {
		t.Fatalf("unexpected update_whiteboard result: %+v", updWB)
	}

	// 4. Add rect, sticky, diamond, and noteCard via add_whiteboard_element
	rectSC := callMCPTool(t, h, sid, 20, "add_whiteboard_element", map[string]any{
		"whiteboard_id": "Agent Flow v2",
		"type":          "rect",
		"x":             100,
		"y":             100,
		"width":         180,
		"height":        96,
		"text":          "MCP Client",
		"fill_color":    "tint-blue",
		"stroke_color":  "blue",
	})
	rectID := rectSC["element"].(map[string]any)["id"].(string)

	stickySC := callMCPTool(t, h, sid, 21, "add_whiteboard_element", map[string]any{
		"whiteboard_id": "Agent Flow v2",
		"type":          "sticky",
		"text":          "Supports HTTP + Stdio!",
		"sticky_tone":   "sun",
	})
	stickyID := stickySC["element"].(map[string]any)["id"].(string)

	diamondSC := callMCPTool(t, h, sid, 22, "add_whiteboard_element", map[string]any{
		"whiteboard_id": "Agent Flow v2",
		"type":          "diamond",
		"x":             400,
		"y":             100,
		"width":         160,
		"height":        96,
		"text":          "Route Mode",
	})
	diamondID := diamondSC["element"].(map[string]any)["id"].(string)

	cardSC := callMCPTool(t, h, sid, 23, "add_whiteboard_element", map[string]any{
		"whiteboard_id": "Agent Flow v2",
		"type":          "noteCard",
		"note_id":       noteID[:10],
		"x":             400,
		"y":             300,
		"display_mode":  "compact",
	})
	cardID := cardSC["element"].(map[string]any)["id"].(string)

	// 5. Connect elements (straight + curved)
	conn1SC := callMCPTool(t, h, sid, 24, "connect_whiteboard_elements", map[string]any{
		"whiteboard_id":   "Agent Flow v2",
		"from_element_id": rectID[:10],
		"to_element_id":   diamondID[:11],
		"label":           "JSON-RPC 2.0",
		"routing":         "straight",
	})
	conn1El := conn1SC["element"].(map[string]any)
	if conn1El["startBinding"].(map[string]any)["anchor"] != "right" ||
		conn1El["endBinding"].(map[string]any)["anchor"] != "left" {
		t.Fatalf("unexpected conn1 bindings: %+v", conn1El)
	}

	callMCPTool(t, h, sid, 25, "connect_whiteboard_elements", map[string]any{
		"whiteboard_id":   "Agent Flow v2",
		"from_element_id": diamondID,
		"to_element_id":   cardID,
		"label":           "Reads Spec",
		"routing":         "curved",
		"stroke_style":    "dashed",
	})

	// 6. update_whiteboard_element & list_whiteboard_elements & get_whiteboard (with SVG)
	callMCPTool(t, h, sid, 26, "update_whiteboard_element", map[string]any{
		"whiteboard_id": "Agent Flow v2",
		"element_id":    stickyID[:10],
		"text":          "Updated via MCP!",
		"sticky_tone":   "mint",
	})
	callMCPTool(t, h, sid, 27, "update_whiteboard_element", map[string]any{
		"whiteboard_id": "Agent Flow v2",
		"element_id":    cardID[:9],
		"display_mode":  "expanded",
	})

	elemsList := callMCPTool(t, h, sid, 28, "list_whiteboard_elements", map[string]any{
		"whiteboard_id": wbID[:12],
	})
	if int(elemsList["element_count"].(float64)) != 6 {
		t.Fatalf("expected 6 elements, got %+v", elemsList["element_count"])
	}

	gotWB := callMCPTool(t, h, sid, 29, "get_whiteboard", map[string]any{
		"id":          "Agent Flow v2",
		"include_svg": true,
	})
	if !strings.HasPrefix(gotWB["svg"].(string), "<svg ") {
		t.Fatalf("expected svg in get_whiteboard(include_svg=true), got %v", gotWB["svg"])
	}

	// Verify desktop SceneJSON v1 strict decode!
	dbWB, err := ops.GetWhiteboard(t.Context(), wbID)
	if err != nil {
		t.Fatalf("ops.GetWhiteboard: %v", err)
	}
	var strictScene noteops.WhiteboardScene
	if err := json.Unmarshal(dbWB.SceneJSON, &strictScene); err != nil {
		t.Fatalf("strict noteops.WhiteboardScene decode failed: %v", err)
	}
	parsed := noteops.ParseWhiteboardScene(dbWB.SceneJSON)
	if len(parsed.Elements) != 6 {
		t.Fatalf("expected 6 desktop elements, got %d", len(parsed.Elements))
	}

	// 7. Read MCP resources mote://whiteboards and mote://whiteboards/{id}
	_, readListResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      30,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "mote://whiteboards"},
	})
	rawReadList, _ := json.Marshal(readListResp.Result)
	if !strings.Contains(string(rawReadList), "Agent Flow v2") {
		t.Fatalf("expected Agent Flow v2 in mote://whiteboards resource: %s", string(rawReadList))
	}

	_, readOneResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      31,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "mote://whiteboards/" + url.PathEscape("Agent Flow v2")},
	})
	rawReadOne, _ := json.Marshal(readOneResp.Result)
	if !strings.Contains(string(rawReadOne), "MCP Client") || !strings.Contains(string(rawReadOne), "Updated via MCP!") {
		t.Fatalf("expected structured elements in mote://whiteboards/{id}: %s", string(rawReadOne))
	}

	// 8. detach_note_from_whiteboard, delete_whiteboard_element, clear_whiteboard_elements, delete_whiteboard, restore_whiteboard
	afterDetach := callMCPTool(t, h, sid, 32, "detach_note_from_whiteboard", map[string]any{
		"whiteboard_id": wbID,
		"note_id":       noteID,
	})
	if int(afterDetach["element_count"].(float64)) != 5 {
		t.Fatalf("expected 5 elements after detach_note_from_whiteboard, got %v", afterDetach["element_count"])
	}

	afterDelEl := callMCPTool(t, h, sid, 33, "delete_whiteboard_element", map[string]any{
		"whiteboard_id": wbID,
		"element_id":    stickyID[:10],
	})
	if afterDelEl["deleted"] != true {
		t.Fatalf("expected deleted=true, got %+v", afterDelEl)
	}

	afterClear := callMCPTool(t, h, sid, 34, "clear_whiteboard_elements", map[string]any{
		"whiteboard_id": wbID,
	})
	if int(afterClear["element_count"].(float64)) != 0 {
		t.Fatalf("expected 0 elements after clear_whiteboard_elements, got %v", afterClear["element_count"])
	}

	delWB := callMCPTool(t, h, sid, 35, "delete_whiteboard", map[string]any{"id": wbID})
	if delWB["deleted_at"] == nil {
		t.Fatalf("expected soft-deleted deleted_at timestamp, got %+v", delWB)
	}

	restoredWB := callMCPTool(t, h, sid, 36, "restore_whiteboard", map[string]any{"id": wbID})
	if restoredWB["deleted_at"] != nil {
		t.Fatalf("expected deleted_at=nil after restore_whiteboard, got %+v", restoredWB)
	}
}

func TestMCPWhiteboardOrthogonalRoutingAndMermaidTools(t *testing.T) {
	h, ops := setupMCPHandler(t)

	initRec, initResp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if initRec.Code != http.StatusOK || initResp.Error != nil {
		t.Fatalf("initialize failed: %+v", initResp.Error)
	}
	sid := initRec.Header().Get(mcp.HeaderSessionID)

	// Verify tools/list advertises convert_mermaid_to_whiteboard, export_whiteboard_mermaid, and orthogonal routing enum.
	_, toolsResp := postMCP(t, h, sid, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	rawTools, _ := json.Marshal(toolsResp.Result)
	for _, want := range []string{`"convert_mermaid_to_whiteboard"`, `"export_whiteboard_mermaid"`, `"orthogonal"`} {
		if !strings.Contains(string(rawTools), want) {
			t.Fatalf("expected %s in tools/list: %s", want, string(rawTools))
		}
	}

	// 1. convert_mermaid_to_whiteboard creates a positioned board with subgraph frames & bound connectors.
	convSC := callMCPTool(t, h, sid, 10, "convert_mermaid_to_whiteboard", map[string]any{
		"title":   "MCP Mermaid Flow",
		"mermaid": "flowchart LR\n  subgraph Edge[\"Edge Tier\"]\n    GW[Gateway] --> Auth{Authorized?}\n  end\n  Auth -.->|\"allow\"| App((Worker))",
	})
	wbID := convSC["id"].(string)
	if int(convSC["element_count"].(float64)) < 6 {
		t.Fatalf("expected >=6 elements from convert_mermaid_to_whiteboard, got %+v", convSC)
	}

	// 2. Connect two elements with routing="orthogonal" and verify list_whiteboard_elements & get_whiteboard(include_svg=true).
	elems := convSC["elements"].([]any)
	var firstShape, lastShape string
	for _, rawEl := range elems {
		m := rawEl.(map[string]any)
		tp, _ := m["type"].(string)
		if tp == "rect" || tp == "diamond" || tp == "ellipse" {
			if firstShape == "" {
				firstShape = m["id"].(string)
			}
			lastShape = m["id"].(string)
		}
	}
	orthoConn := callMCPTool(t, h, sid, 11, "connect_whiteboard_elements", map[string]any{
		"whiteboard_id":   wbID,
		"from_element_id": lastShape,
		"to_element_id":   firstShape,
		"routing":         "orthogonal",
		"label":           "Retry Loop",
	})
	orthoEl := orthoConn["element"].(map[string]any)
	orthoID := orthoEl["id"].(string)
	if orthoEl["routing"] != "orthogonal" {
		t.Fatalf("expected routing='orthogonal', got %+v", orthoEl)
	}

	// Update label on another element or same connector and ensure orthogonal routing persists in SceneJSON!
	callMCPTool(t, h, sid, 12, "update_whiteboard_element", map[string]any{
		"whiteboard_id": wbID,
		"element_id":    orthoID,
		"label":         "Ortho Retry",
	})

	gotDetail := callMCPTool(t, h, sid, 13, "get_whiteboard", map[string]any{
		"id":          wbID,
		"include_svg": true,
	})
	if !strings.Contains(gotDetail["svg"].(string), "<path d=\"M ") || !strings.Contains(gotDetail["svg"].(string), "Ortho Retry") {
		t.Fatalf("expected orthogonal <path> in get_whiteboard SVG:\n%s", gotDetail["svg"])
	}

	dbWB, err := ops.GetWhiteboard(t.Context(), wbID)
	if err != nil {
		t.Fatalf("ops.GetWhiteboard: %v", err)
	}
	parsed := noteops.ParseWhiteboardScene(dbWB.SceneJSON)
	foundSceneOrtho := false
	for _, el := range parsed.Elements {
		if el.ID == orthoID && el.Routing == noteops.WhiteboardRoutingOrthogonal {
			foundSceneOrtho = true
			break
		}
	}
	if !foundSceneOrtho {
		t.Fatalf("expected SceneJSON to store RoutingOrthogonal for %s", orthoID)
	}

	// 3. Import additional Mermaid diagram into existing whiteboard, then export_whiteboard_mermaid.
	callMCPTool(t, h, sid, 14, "convert_mermaid_to_whiteboard", map[string]any{
		"into":    wbID,
		"mermaid": "flowchart TD\n  M[Metrics] --> L[Logs]",
	})

	expSC := callMCPTool(t, h, sid, 15, "export_whiteboard_mermaid", map[string]any{
		"whiteboard_id": wbID,
	})
	mmd, _ := expSC["mermaid"].(string)
	for _, want := range []string{"flowchart ", "subgraph ", "Edge Tier", "Gateway", "Authorized?", "Worker", "Ortho Retry", "Metrics", "Logs"} {
		if !strings.Contains(mmd, want) {
			t.Fatalf("expected %q in export_whiteboard_mermaid output:\n%s", want, mmd)
		}
	}
}

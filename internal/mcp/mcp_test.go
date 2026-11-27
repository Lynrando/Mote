package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func setupMCPHandler(t *testing.T) (*mcp.HTTPHandler, *noteops.Service) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ops := noteops.NewService(store, events.NewBroker())
	engine := mcp.NewEngine(ops, "0.2.0-test")
	return mcp.NewHTTPHandler(engine), ops
}

func postMCP(t *testing.T, h http.Handler, sessionID string, body any) (*httptest.ResponseRecorder, mcp.RPCResponse) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if sessionID != "" {
		req.Header.Set(mcp.HeaderSessionID, sessionID)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out mcp.RPCResponse
	if rec.Body.Len() > 0 && rec.Code == http.StatusOK {
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
	}
	return rec, out
}

func TestMCPStreamableHTTPAllToolsAndResources(t *testing.T) {
	h, _ := setupMCPHandler(t)

	// 1. Initialize & obtain Mcp-Session-Id
	rec, resp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if rec.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("initialize failed: code=%d resp=%+v", rec.Code, resp)
	}
	sid := rec.Header().Get(mcp.HeaderSessionID)
	if sid == "" {
		t.Fatal("expected Mcp-Session-Id header")
	}

	// 2. tools/list -> 16 tools (including get_backlinks, list_templates, create_note_from_template, list_whiteboards, create_whiteboard, attach_note_to_whiteboard)
	_, listResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	rawTools, _ := json.Marshal(listResp.Result)
	var toolsPayload struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(rawTools, &toolsPayload)
	if len(toolsPayload.Tools) != 16 {
		t.Fatalf("expected 16 MCP tools, got %d", len(toolsPayload.Tools))
	}
	toolNames := make(map[string]bool, len(toolsPayload.Tools))
	for _, tl := range toolsPayload.Tools {
		toolNames[tl.Name] = true
	}
	if !toolNames["list_templates"] || !toolNames["create_note_from_template"] || !toolNames["get_backlinks"] || !toolNames["list_whiteboards"] || !toolNames["create_whiteboard"] || !toolNames["attach_note_to_whiteboard"] {
		t.Fatalf("expected template, backlink, and whiteboard tools in tools/list, got %v", toolNames)
	}

	// 3. create_folder -> create_note -> append_note -> get_note -> resources/read
	_, cfResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "create_folder",
			"arguments": map[string]any{"name": "Projects/Mote"},
		},
	})
	if cfResp.Error != nil {
		t.Fatalf("create_folder error: %+v", cfResp.Error)
	}

	_, cnResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_note",
			"arguments": map[string]any{
				"title":   "MCP Spec",
				"content": "Native Tiptap JSON note #mcp",
				"folder":  "Projects/Mote",
			},
		},
	})
	rawCN, _ := json.Marshal(cnResp.Result)
	var cnTool struct {
		StructuredContent struct {
			ID string `json:"id"`
		} `json:"structuredContent"`
	}
	_ = json.Unmarshal(rawCN, &cnTool)
	if cnTool.StructuredContent.ID == "" {
		t.Fatalf("expected created note id, got %s", string(rawCN))
	}

	// append_note
	_, appResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "append_note",
			"arguments": map[string]any{"id": cnTool.StructuredContent.ID[:8], "text": "- Added via MCP"},
		},
	})
	if appResp.Error != nil {
		t.Fatalf("append_note failed: %+v", appResp.Error)
	}

	// resources/read mote://notes/{id}
	_, resResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      6,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "mote://notes/" + cnTool.StructuredContent.ID},
	})
	rawRes, _ := json.Marshal(resResp.Result)
	if !strings.Contains(string(rawRes), "Added via MCP") {
		t.Fatalf("expected appended markdown in resource read, got %s", string(rawRes))
	}

	// Create a second note linking to "MCP Spec" and verify get_backlinks + get_note backlinks/outlinks.
	_, cn2Resp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      51,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_note",
			"arguments": map[string]any{
				"title":   "MCP Follow-up",
				"content": "Referencing [[Projects/Mote/MCP Spec#Overview]] from MCP.",
			},
		},
	})
	if cn2Resp.Error != nil {
		t.Fatalf("create_note link source error: %+v", cn2Resp.Error)
	}
	_, gbResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      52,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "get_backlinks",
			"arguments": map[string]any{"id": cnTool.StructuredContent.ID[:18]},
		},
	})
	if gbResp.Error != nil {
		t.Fatalf("get_backlinks error: %+v", gbResp.Error)
	}
	rawGB, _ := json.Marshal(gbResp.Result)
	if !strings.Contains(string(rawGB), "MCP Follow-up") || !strings.Contains(string(rawGB), "Overview") {
		t.Fatalf("unexpected get_backlinks output: %s", string(rawGB))
	}

	_, gnResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      53,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "get_note",
			"arguments": map[string]any{"id": cnTool.StructuredContent.ID[:18]},
		},
	})
	if gnResp.Error != nil {
		t.Fatalf("get_note error: %+v", gnResp.Error)
	}
	rawGN, _ := json.Marshal(gnResp.Result)
	if !strings.Contains(string(rawGN), `"backlinks"`) || !strings.Contains(string(rawGN), `"outlinks"`) || !strings.Contains(string(rawGN), "MCP Follow-up") {
		t.Fatalf("expected get_note to include backlinks & outlinks: %s", string(rawGN))
	}

	// list_templates -> 3 seeded built-in templates
	_, ltResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      61,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "list_templates",
			"arguments": map[string]any{"scope": "note"},
		},
	})
	if ltResp.Error != nil {
		t.Fatalf("list_templates error: %+v", ltResp.Error)
	}
	rawLT, _ := json.Marshal(ltResp.Result)
	if !strings.Contains(string(rawLT), "会议纪要") || !strings.Contains(string(rawLT), "技术方案") {
		t.Fatalf("expected built-in templates in list_templates output: %s", string(rawLT))
	}

	// create_note_from_template (by Chinese name into folder & into database)
	_, cftResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      62,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_note_from_template",
			"arguments": map[string]any{
				"template":   "会议纪要",
				"folder":     "Projects/Mote",
				"extra_tags": []string{"mcp-sync"},
			},
		},
	})
	if cftResp.Error != nil {
		t.Fatalf("create_note_from_template error: %+v", cftResp.Error)
	}
	rawCFT, _ := json.Marshal(cftResp.Result)
	if !strings.Contains(string(rawCFT), "会议纪要") || !strings.Contains(string(rawCFT), "mcp-sync") || strings.Contains(string(rawCFT), "{{date}}") {
		t.Fatalf("unexpected create_note_from_template output: %s", string(rawCFT))
	}

	_, cftDBResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      63,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_note_from_template",
			"arguments": map[string]any{
				"template": "技术方案",
				"database": true,
			},
		},
	})
	if cftDBResp.Error != nil {
		t.Fatalf("create_note_from_template db error: %+v", cftDBResp.Error)
	}
	rawCFTDB, _ := json.Marshal(cftDBResp.Result)
	if !strings.Contains(string(rawCFTDB), "00000000-0000-7000-8000-000000000002") {
		t.Fatalf("expected default database_id on instantiated db note: %s", string(rawCFTDB))
	}

	// create_whiteboard (standalone + embedded) & list_whiteboards
	_, cwbResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      71,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_whiteboard",
			"arguments": map[string]any{
				"title":  "MCP Architecture Canvas",
				"folder": "Projects/Mote",
				"pinned": true,
				"scene_json": map[string]any{
					"version":  1,
					"viewport": map[string]any{"x": 0, "y": 0, "zoom": 1},
					"elements": []any{map[string]any{"id": "b1", "type": "rect"}},
				},
			},
		},
	})
	if cwbResp.Error != nil {
		t.Fatalf("create_whiteboard error: %+v", cwbResp.Error)
	}
	rawCWB, _ := json.Marshal(cwbResp.Result)
	if !strings.Contains(string(rawCWB), "MCP Architecture Canvas") || !strings.Contains(string(rawCWB), `"element_count":1`) {
		t.Fatalf("unexpected create_whiteboard output: %s", string(rawCWB))
	}

	_, cwbEmbResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      72,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_whiteboard",
			"arguments": map[string]any{
				"title":       "MCP Embedded Sketch",
				"is_embedded": true,
			},
		},
	})
	if cwbEmbResp.Error != nil {
		t.Fatalf("create_whiteboard embedded error: %+v", cwbEmbResp.Error)
	}

	_, lwbDefaultResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      73,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "list_whiteboards",
			"arguments": map[string]any{},
		},
	})
	rawLWBDefault, _ := json.Marshal(lwbDefaultResp.Result)
	if !strings.Contains(string(rawLWBDefault), "MCP Architecture Canvas") || strings.Contains(string(rawLWBDefault), "MCP Embedded Sketch") {
		t.Fatalf("expected default list_whiteboards to include standalone and exclude embedded: %s", string(rawLWBDefault))
	}
	if strings.Contains(string(rawLWBDefault), `"scene_json"`) {
		t.Fatalf("expected list_whiteboards summaries to omit scene_json: %s", string(rawLWBDefault))
	}

	_, lwbAllResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      74,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "list_whiteboards",
			"arguments": map[string]any{"include_embedded": true},
		},
	})
	rawLWBAll, _ := json.Marshal(lwbAllResp.Result)
	if !strings.Contains(string(rawLWBAll), "MCP Architecture Canvas") || !strings.Contains(string(rawLWBAll), "MCP Embedded Sketch") {
		t.Fatalf("expected include_embedded=true to return both whiteboards: %s", string(rawLWBAll))
	}

	// GET /mcp -> 405
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /mcp, got %d", getRec.Code)
	}

	// DELETE /mcp terminates session -> subsequent request returns 404
	delReq := httptest.NewRequest(http.MethodDelete, "/mcp", nil)
	delReq.Header.Set(mcp.HeaderSessionID, sid)
	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on DELETE /mcp, got %d", delRec.Code)
	}
	afterRec, _ := postMCP(t, h, sid, map[string]any{"jsonrpc": "2.0", "id": 7, "method": "ping"})
	if afterRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after session closed, got %d", afterRec.Code)
	}
}

func TestMCPStdioBridge(t *testing.T) {
	h, _ := setupMCPHandler(t)
	ts := httptest.NewServer(h)
	defer ts.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		"",
	}, "\n")
	var out, errOut bytes.Buffer
	err := mcp.RunStdioBridge(context.Background(), mcp.StdioConfig{
		ServerURL:  ts.URL,
		HTTPClient: ts.Client(),
	}, strings.NewReader(input), &out, &errOut)
	if err != nil && err != io.EOF {
		t.Fatalf("RunStdioBridge: %v stderr=%s", err, errOut.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC responses (notification skipped), got %d: %s", len(lines), out.String())
	}
}

func TestMCPStdioDirectZeroServerWorkflow(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	ops := noteops.NewService(store, events.NewBroker())
	engine := mcp.NewEngine(ops, "0.2.0-direct")

	// Phase 1: initialize -> notification -> tools/list (16) -> create_note -> create_whiteboard
	input1 := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_note","arguments":{"title":"Direct Note","content":"Initial body #direct"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"create_whiteboard","arguments":{"title":"Direct Canvas"}}}`,
		"",
	}, "\n")
	var out1, errOut1 bytes.Buffer
	if err := mcp.RunStdioDirect(ctx, engine, strings.NewReader(input1), &out1, &errOut1); err != nil {
		t.Fatalf("RunStdioDirect phase1: %v stderr=%s", err, errOut1.String())
	}
	lines1 := strings.Split(strings.TrimSpace(out1.String()), "\n")
	if len(lines1) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses, got %d:\n%s", len(lines1), out1.String())
	}

	// Verify 16 tools including attach_note_to_whiteboard
	var toolsResp mcp.RPCResponse
	if err := json.Unmarshal([]byte(lines1[1]), &toolsResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	rawTools, _ := json.Marshal(toolsResp.Result)
	var toolList struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(rawTools, &toolList)
	if len(toolList.Tools) != 16 {
		t.Fatalf("expected 16 tools in RunStdioDirect, got %d", len(toolList.Tools))
	}

	// Extract created note ID and whiteboard ID
	extractID := func(line string) string {
		var r struct {
			Result struct {
				IsError           bool `json:"isError"`
				StructuredContent struct {
					ID string `json:"id"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.Result.IsError || r.Result.StructuredContent.ID == "" {
			t.Fatalf("expected valid ID in %s (err=%v)", line, err)
		}
		return r.Result.StructuredContent.ID
	}
	noteID := extractID(lines1[2])
	boardID := extractID(lines1[3])

	// Phase 2: update_note (content + title) -> attach_note_to_whiteboard -> list_whiteboards
	reqUpdate, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "update_note",
			"arguments": map[string]any{
				"id":      noteID[:18],
				"title":   "Direct Note v2",
				"content": "## Updated\n\nReplaced via direct MCP #updated",
			},
		},
	})
	reqAttach, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      6,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "attach_note_to_whiteboard",
			"arguments": map[string]any{
				"whiteboard_id": boardID[:18],
				"note_id":       noteID[:18],
				"display_mode":  "expanded",
			},
		},
	})
	reqListBoards, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      7,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "list_whiteboards",
			"arguments": map[string]any{},
		},
	})

	input2 := string(reqUpdate) + "\n" + string(reqAttach) + "\n" + string(reqListBoards) + "\n"
	var out2, errOut2 bytes.Buffer
	if err := mcp.RunStdioDirect(ctx, engine, strings.NewReader(input2), &out2, &errOut2); err != nil {
		t.Fatalf("RunStdioDirect phase2: %v stderr=%s", err, errOut2.String())
	}
	lines2 := strings.Split(strings.TrimSpace(out2.String()), "\n")
	if len(lines2) != 3 {
		t.Fatalf("expected 3 responses in phase2, got %d:\n%s", len(lines2), out2.String())
	}
	if !strings.Contains(lines2[0], "Direct Note v2") || !strings.Contains(lines2[0], "Replaced via direct MCP") {
		t.Fatalf("unexpected update_note response: %s", lines2[0])
	}
	if !strings.Contains(lines2[1], `"attached_note_ids":["`+noteID+`"]`) || !strings.Contains(lines2[1], `"displayMode":"expanded"`) {
		t.Fatalf("unexpected attach_note_to_whiteboard response: %s", lines2[1])
	}
	if !strings.Contains(lines2[2], `"attached_note_ids":["`+noteID+`"]`) {
		t.Fatalf("expected attached_note_ids in list_whiteboards summary: %s", lines2[2])
	}
}

func TestMCPStdioAutoFallbackMidSession(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mote.db")

	// Start an HTTP MCP server backed by dbPath.
	srvStore, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open server: %v", err)
	}
	srvBroker := events.NewBroker()
	sseCh, unsub := srvBroker.Subscribe()
	defer unsub()

	srvOps := noteops.NewService(srvStore, srvBroker)
	ts := httptest.NewServer(mcp.NewHTTPHandler(mcp.NewEngine(srvOps, "0.2.0-http")))

	var serverOnline atomic.Bool
	serverOnline.Store(true)
	var directOpened, directClosed atomic.Int32

	pr, pw := io.Pipe()
	var out, errOut bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- mcp.RunStdioAuto(ctx, mcp.StdioAutoConfig{
			ResolveServerURL: func(context.Context) (string, bool) {
				if serverOnline.Load() {
					return ts.URL, true
				}
				return "", false
			},
			OpenDirectEngine: func(openCtx context.Context) (*mcp.Engine, func(), error) {
				directOpened.Add(1)
				st, err := sqlite.Open(openCtx, dbPath)
				if err != nil {
					return nil, nil, err
				}
				return mcp.NewEngine(noteops.NewService(st, events.NewBroker()), "0.2.0-direct"), func() {
					directClosed.Add(1)
					_ = st.Close()
				}, nil
			},
			HTTPClient: ts.Client(),
		}, pr, &out, &errOut)
	}()

	// Message 1 & 2 while HTTP server is online -> should go over HTTP and emit SSE!
	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`+"\n")
	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_note","arguments":{"title":"Via HTTP","content":"Live SSE note"}}}`+"\n")

	// Wait until server broker receives SSE upsert (proving HTTP route was taken).
	evt := <-sseCh
	if evt.Entity != "note" || evt.Action != "upsert" {
		t.Fatalf("expected SSE note upsert while online, got %+v", evt)
	}

	// Now shut down the HTTP server mid-session (simulating closing the desktop app)!
	serverOnline.Store(false)
	ts.Close()
	_ = srvStore.Close()

	// Message 3 after server closed -> must seamlessly fall back to local direct SQLite WAL!
	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_note","arguments":{"title":"Via Direct Fallback","content":"Created after app closed"}}}`+"\n")
	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_notes","arguments":{}}}`+"\n")
	_ = pw.Close()

	if err := <-done; err != nil {
		t.Fatalf("RunStdioAuto failed: %v stderr=%s", err, errOut.String())
	}
	if directOpened.Load() != 1 || directClosed.Load() != 1 {
		t.Fatalf("expected direct engine lazily opened once and cleanly closed once, got opened=%d closed=%d", directOpened.Load(), directClosed.Load())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[2], "Via Direct Fallback") {
		t.Fatalf("expected fallback create_note response, got %s", lines[2])
	}
	if !strings.Contains(lines[3], "Via HTTP") || !strings.Contains(lines[3], "Via Direct Fallback") {
		t.Fatalf("expected list_notes to see both HTTP and fallback notes, got %s", lines[3])
	}
}

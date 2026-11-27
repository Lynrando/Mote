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

	// 2. tools/list -> 13 tools (including get_backlinks, list_templates & create_note_from_template)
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
	if len(toolsPayload.Tools) != 13 {
		t.Fatalf("expected 13 MCP tools, got %d", len(toolsPayload.Tools))
	}
	toolNames := make(map[string]bool, len(toolsPayload.Tools))
	for _, tl := range toolsPayload.Tools {
		toolNames[tl.Name] = true
	}
	if !toolNames["list_templates"] || !toolNames["create_note_from_template"] || !toolNames["get_backlinks"] {
		t.Fatalf("expected template & backlink tools in tools/list, got %v", toolNames)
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

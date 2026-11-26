package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/hub"
	"github.com/Lynrando/Mote/internal/service/noteops"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func setupMCPHandler(t *testing.T) (*mcp.HTTPHandler, *noteops.Service) {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "mcp.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	h := hub.New()
	sSvc := syncsvc.NewService(store, h, 30)
	cSvc := crdt.NewService(store, h, 30)
	ops := noteops.NewService(store, sSvc, cSvc)
	eng := mcp.NewEngine(ops, "0.1.0-test")
	return mcp.NewHTTPHandler(eng), ops
}

func postMCP(t *testing.T, h http.Handler, body string, sessionID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5230/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if sessionID != "" {
		req.Header.Set(mcp.HeaderSessionID, sessionID)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMCPHTTPAllToolsResourcesAndSessionLifecycle(t *testing.T) {
	h, _ := setupMCPHandler(t)

	// 1. GET /mcp -> 405 Method Not Allowed
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5230/mcp", nil))
	if recGet.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp expected 405, got %d", recGet.Code)
	}

	// 2. POST /mcp with non-JSON Content-Type -> 415
	reqForm := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5230/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	reqForm.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recForm := httptest.NewRecorder()
	h.ServeHTTP(recForm, reqForm)
	if recForm.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for form Content-Type, got %d", recForm.Code)
	}

	// 3. initialize -> returns Mcp-Session-Id & capabilities
	recInit := postMCP(t, h, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"test","version":"1.0"}}}`, "")
	if recInit.Code != http.StatusOK {
		t.Fatalf("initialize failed: %d %s", recInit.Code, recInit.Body.String())
	}
	sid := recInit.Header().Get(mcp.HeaderSessionID)
	if sid == "" {
		t.Fatal("expected Mcp-Session-Id header from initialize")
	}

	// 4. notifications/initialized -> 202 Accepted
	recNotif := postMCP(t, h, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, sid)
	if recNotif.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for notification, got %d", recNotif.Code)
	}

	// 5. ping
	recPing := postMCP(t, h, `{"jsonrpc":"2.0","id":2,"method":"ping"}`, sid)
	if recPing.Code != http.StatusOK {
		t.Fatalf("ping failed: %d", recPing.Code)
	}

	// 6. tools/list -> must list all 10 tools
	recTools := postMCP(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, sid)
	var toolsResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal(recTools.Body.Bytes(), &toolsResp)
	if len(toolsResp.Result.Tools) != 10 {
		t.Fatalf("expected 10 MCP tools, got %d (%s)", len(toolsResp.Result.Tools), recTools.Body.String())
	}

	// 7. create_folder -> list_folders
	recCF := postMCP(t, h, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"create_folder","arguments":{"name":"Docs/Specs","icon":"📄"}}}`, sid)
	if recCF.Code != http.StatusOK || !strings.Contains(recCF.Body.String(), "Docs/Specs") {
		t.Fatalf("create_folder failed: %d %s", recCF.Code, recCF.Body.String())
	}
	recLF := postMCP(t, h, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_folders","arguments":{}}}`, sid)
	if recLF.Code != http.StatusOK || !strings.Contains(recLF.Body.String(), "Docs/Specs") {
		t.Fatalf("list_folders failed: %d %s", recLF.Code, recLF.Body.String())
	}

	// 8. create_note -> get_note -> append_note -> update_note_meta -> list_notes -> search_notes -> list_tags -> delete_note
	recCN := postMCP(t, h, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"create_note","arguments":{"title":"MCP Spec","content":"Hello #mcp world","folder":"Docs/Specs","tags":["go"],"pinned":true}}}`, sid)
	var createRes struct {
		Result struct {
			StructuredContent noteops.NoteDetail `json:"structuredContent"`
		} `json:"result"`
	}
	_ = json.Unmarshal(recCN.Body.Bytes(), &createRes)
	noteID := createRes.Result.StructuredContent.ID
	if noteID == "" {
		t.Fatalf("create_note missing ID: %s", recCN.Body.String())
	}

	recAN := postMCP(t, h, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"append_note","arguments":{"id":"`+noteID[:8]+`","text":"Second paragraph"}}}`, sid)
	if !strings.Contains(recAN.Body.String(), "Second paragraph") {
		t.Fatalf("append_note failed: %s", recAN.Body.String())
	}

	recGN := postMCP(t, h, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"get_note","arguments":{"id":"`+noteID[:8]+`"}}}`, sid)
	if !strings.Contains(recGN.Body.String(), "Hello #mcp world") || !strings.Contains(recGN.Body.String(), "Second paragraph") {
		t.Fatalf("get_note failed: %s", recGN.Body.String())
	}

	recUN := postMCP(t, h, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"update_note_meta","arguments":{"id":"`+noteID[:8]+`","title":"MCP Spec v2","add_tags":["v2"]}}}`, sid)
	if !strings.Contains(recUN.Body.String(), "MCP Spec v2") {
		t.Fatalf("update_note_meta failed: %s", recUN.Body.String())
	}

	recSN := postMCP(t, h, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"search_notes","arguments":{"query":"Second"}}}`, sid)
	if !strings.Contains(recSN.Body.String(), noteID) {
		t.Fatalf("search_notes failed: %s", recSN.Body.String())
	}

	recLN := postMCP(t, h, `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"list_notes","arguments":{"scope":"pinned"}}}`, sid)
	if !strings.Contains(recLN.Body.String(), noteID) {
		t.Fatalf("list_notes failed: %s", recLN.Body.String())
	}

	recLT := postMCP(t, h, `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"list_tags","arguments":{}}}`, sid)
	if !strings.Contains(recLT.Body.String(), `"mcp"`) && !strings.Contains(strings.ToLower(recLT.Body.String()), `"mcp"`) {
		t.Fatalf("list_tags failed: %s", recLT.Body.String())
	}

	// 9. resources/list, resources/templates/list, and resources/read for all 4 URIs
	recRL := postMCP(t, h, `{"jsonrpc":"2.0","id":13,"method":"resources/list"}`, sid)
	if !strings.Contains(recRL.Body.String(), "mote://notes/recent") || !strings.Contains(recRL.Body.String(), "mote://folders") || !strings.Contains(recRL.Body.String(), "mote://tags") {
		t.Fatalf("resources/list missing expected URIs: %s", recRL.Body.String())
	}
	recRTL := postMCP(t, h, `{"jsonrpc":"2.0","id":14,"method":"resources/templates/list"}`, sid)
	if !strings.Contains(recRTL.Body.String(), "mote://notes/{id}") {
		t.Fatalf("resources/templates/list missing template: %s", recRTL.Body.String())
	}
	for _, uri := range []string{"mote://notes/recent", "mote://folders", "mote://tags", "mote://notes/" + noteID[:8]} {
		recRR := postMCP(t, h, `{"jsonrpc":"2.0","id":15,"method":"resources/read","params":{"uri":"`+uri+`"}}`, sid)
		if recRR.Code != http.StatusOK || strings.Contains(recRR.Body.String(), `"error"`) {
			t.Fatalf("resources/read(%s) failed: %d %s", uri, recRR.Code, recRR.Body.String())
		}
	}

	// 10. delete_note
	recDN := postMCP(t, h, `{"jsonrpc":"2.0","id":16,"method":"tools/call","params":{"name":"delete_note","arguments":{"id":"`+noteID[:8]+`"}}}`, sid)
	if !strings.Contains(recDN.Body.String(), `"deleted_at"`) {
		t.Fatalf("delete_note failed: %s", recDN.Body.String())
	}

	// 11. DELETE /mcp closes session (204), subsequent POST with closed session returns 404
	reqDel := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:5230/mcp", nil)
	reqDel.Header.Set(mcp.HeaderSessionID, sid)
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusNoContent {
		t.Fatalf("DELETE /mcp expected 204, got %d", recDel.Code)
	}
	recAfterClose := postMCP(t, h, `{"jsonrpc":"2.0","id":17,"method":"ping"}`, sid)
	if recAfterClose.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after session close, got %d", recAfterClose.Code)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMCPStdioBridgeEndToEnd(t *testing.T) {
	h, _ := setupMCPHandler(t)

	// In-process HTTP client routed directly to mcp.HTTPHandler (no TCP port binding required).
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			return rec.Result(), nil
		}),
	}

	inputLines := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_note","arguments":{"content":"Stdio note #cli"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"mote://notes/recent"}}`,
		"",
	}, "\n")

	var outBuf, errBuf bytes.Buffer
	err := mcp.RunStdioBridge(context.Background(), mcp.StdioConfig{
		ServerURL:  "http://127.0.0.1:5230",
		HTTPClient: client,
	}, strings.NewReader(inputLines), &outBuf, &errBuf)
	if err != nil {
		t.Fatalf("RunStdioBridge error: %v (stderr=%s)", err, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	// Notification produces no output line, so 3 responses for IDs 1, 2, 3.
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC response lines, got %d:\n%s", len(lines), outBuf.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-03-26"`) {
		t.Fatalf("unexpected initialize response: %s", lines[0])
	}
	if !strings.Contains(lines[1], "Stdio note #cli") {
		t.Fatalf("unexpected create_note response: %s", lines[1])
	}
	if !strings.Contains(lines[2], "mote://notes/recent") {
		t.Fatalf("unexpected resources/read response: %s", lines[2])
	}
}

package mcp_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestMCPSeedDemoWorkspaceTool(t *testing.T) {
	h, _ := setupMCPHandler(t)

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

	_, seedResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "seed_demo_workspace",
			"arguments": map[string]any{},
		},
	})
	if seedResp.Error != nil {
		t.Fatalf("seed_demo_workspace error: %+v", seedResp.Error)
	}

	rawOut, _ := json.Marshal(seedResp.Result)
	var toolOut struct {
		StructuredContent noteops.SeedDemoResult `json:"structuredContent"`
		IsError           bool                   `json:"isError"`
	}
	if err := json.Unmarshal(rawOut, &toolOut); err != nil {
		t.Fatalf("unmarshal seed_demo_workspace output: %v", err)
	}
	if toolOut.IsError || toolOut.StructuredContent.AlreadySeeded || toolOut.StructuredContent.NotesCreated != 4 || toolOut.StructuredContent.RecordsCreated != 6 {
		t.Fatalf("unexpected seed_demo_workspace result: %+v", toolOut)
	}

	// Second call is idempotent.
	_, seedResp2 := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "seed_demo_workspace",
			"arguments": map[string]any{},
		},
	})
	rawOut2, _ := json.Marshal(seedResp2.Result)
	var toolOut2 struct {
		StructuredContent noteops.SeedDemoResult `json:"structuredContent"`
	}
	_ = json.Unmarshal(rawOut2, &toolOut2)
	if !toolOut2.StructuredContent.AlreadySeeded || toolOut2.StructuredContent.NotesCreated != 0 {
		t.Fatalf("expected second seed_demo_workspace call to be idempotent, got %+v", toolOut2.StructuredContent)
	}
}

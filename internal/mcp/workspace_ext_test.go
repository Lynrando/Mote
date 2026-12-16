package mcp_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func newTestMCPEngine(t *testing.T) (*mcp.Engine, *noteops.Service) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ops := noteops.NewService(store, events.NewBroker())
	engine := mcp.NewEngine(ops, "test")
	engine.SetExtras(mcp.EngineExtras{DataDir: dataDir})
	return engine, ops
}

func callExtMCPTool(t *testing.T, engine *mcp.Engine, name string, args map[string]any) map[string]any {
	t.Helper()
	rawArgs, _ := json.Marshal(args)
	req := mcp.RPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"` + name + `","arguments":` + string(rawArgs) + `}`),
	}
	resp := engine.HandleRequest(context.Background(), req)
	if resp == nil || resp.Error != nil {
		t.Fatalf("tool %s RPC error: %+v", name, resp)
	}
	raw, _ := json.Marshal(resp.Result)
	var parsed struct {
		IsError           bool           `json:"isError"`
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal tool %s result: %v", name, err)
	}
	if parsed.IsError {
		msg := ""
		if len(parsed.Content) > 0 {
			msg = parsed.Content[0].Text
		}
		t.Fatalf("tool %s returned isError=true: %s", name, msg)
	}
	return parsed.StructuredContent
}

func TestMCPWorkspaceExtToolsResourcesAndPrompts(t *testing.T) {
	engine, _ := newTestMCPEngine(t)
	ctx := context.Background()

	// 1. Skills: list -> create -> sync to temp dir
	skills := callExtMCPTool(t, engine, "list_skills", map[string]any{})
	if int(skills["total"].(float64)) != 4 {
		t.Fatalf("expected 4 built-in skills, got %v", skills["total"])
	}
	callExtMCPTool(t, engine, "create_skill", map[string]any{
		"slug":    "mcp-custom-skill",
		"content": "# MCP Custom Skill\n",
	})
	syncDir := t.TempDir()
	callExtMCPTool(t, engine, "sync_skills", map[string]any{
		"custom_dir": syncDir,
		"skill":      "mcp-custom-skill",
	})
	if _, err := os.Stat(filepath.Join(syncDir, "mcp-custom-skill", "SKILL.md")); err != nil {
		t.Fatalf("expected synced SKILL.md via MCP: %v", err)
	}

	// 2. Inbox: capture -> list -> policy update -> snooze -> sweep
	captured := callExtMCPTool(t, engine, "capture_inbox", map[string]any{
		"content": "Review MCP full parity #mcp",
		"tags":    []string{"parity"},
	})
	noteID := captured["id"].(string)
	inbox := callExtMCPTool(t, engine, "list_inbox", map[string]any{"state": "active"})
	if int(inbox["active_count"].(float64)) != 1 {
		t.Fatalf("expected 1 active inbox item, got %v", inbox["active_count"])
	}
	callExtMCPTool(t, engine, "update_inbox_policy", map[string]any{"stale_after_days": 10})
	pol := callExtMCPTool(t, engine, "get_inbox_policy", map[string]any{})
	if int(pol["stale_after_days"].(float64)) != 10 {
		t.Fatalf("expected stale_after_days=10, got %v", pol["stale_after_days"])
	}
	// Disabling any auto-transition via MCP must return isError=true.
	for _, badArgs := range []map[string]any{
		{"enabled": false},
		{"stale_after_days": 0},
		{"auto_delete_after_days": 0},
		{"delete_after_days": 0},
	} {
		rawArgs, _ := json.Marshal(badArgs)
		resp := engine.HandleRequest(ctx, mcp.RPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("99"),
			Method:  "tools/call",
			Params:  json.RawMessage(`{"name":"update_inbox_policy","arguments":` + string(rawArgs) + `}`),
		})
		raw, _ := json.Marshal(resp.Result)
		if !strings.Contains(string(raw), `"isError":true`) {
			t.Fatalf("expected update_inbox_policy(%v) to fail, got %s", badArgs, string(raw))
		}
	}
	callExtMCPTool(t, engine, "snooze_inbox_item", map[string]any{"id": noteID, "days": 5})

	// 3. Memory: remember -> recall -> verify -> supersede
	mem := callExtMCPTool(t, engine, "remember", map[string]any{
		"title":        "Use Go 1.24 for Mote",
		"kind":         "rule",
		"scope":        "project",
		"project":      "Mote",
		"source_agent": "claude",
		"pinned":       true,
	})
	memID := mem["id"].(string)
	recalled := callExtMCPTool(t, engine, "recall_memories", map[string]any{"query": "Go Mote", "project": "Mote"})
	if int(recalled["total"].(float64)) == 0 {
		t.Fatalf("expected recalled memory")
	}
	callExtMCPTool(t, engine, "verify_memory", map[string]any{"id": memID})

	// 4. Lint + Workspace Status + Graph + Trash + Vaults
	lint := callExtMCPTool(t, engine, "lint_workspace", map[string]any{"scope": "all"})
	if lint["scope"] != "all" {
		t.Fatalf("unexpected lint scope: %v", lint["scope"])
	}
	status := callExtMCPTool(t, engine, "get_workspace_status", map[string]any{})
	if int(status["skills_count"].(float64)) != 5 {
		t.Fatalf("expected 5 skills in workspace status, got %v", status["skills_count"])
	}
	callExtMCPTool(t, engine, "get_graph", map[string]any{})
	callExtMCPTool(t, engine, "list_trash", map[string]any{})
	callExtMCPTool(t, engine, "list_vaults", map[string]any{})

	// 5. New MCP Resources
	for _, uri := range []string{"mote://inbox", "mote://skills", "mote://skills/mote", "mote://memory", "mote://graph"} {
		resp := engine.HandleRequest(ctx, mcp.RPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("2"),
			Method:  "resources/read",
			Params:  json.RawMessage(`{"uri":"` + uri + `"}`),
		})
		if resp == nil || resp.Error != nil {
			t.Fatalf("resources/read %s failed: %+v", uri, resp)
		}
	}

	// 6. New MCP Prompts
	for _, pname := range []string{"organize-inbox", "lint-workspace", "consolidate-memories"} {
		resp := engine.HandleRequest(ctx, mcp.RPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("3"),
			Method:  "prompts/get",
			Params:  json.RawMessage(`{"name":"` + pname + `"}`),
		})
		if resp == nil || resp.Error != nil {
			t.Fatalf("prompts/get %s failed: %+v", pname, resp)
		}
		raw, _ := json.Marshal(resp.Result)
		if !strings.Contains(string(raw), "messages") {
			t.Fatalf("prompt %s missing messages: %s", pname, string(raw))
		}
	}
}

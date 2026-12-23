package mcp_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/mcp"
)

func callBlocksMCPTool(t *testing.T, h *mcp.HTTPHandler, sid string, id int, name string, args map[string]any) map[string]any {
	t.Helper()
	_, resp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if resp.Error != nil {
		t.Fatalf("tool %s RPC error: %+v", name, resp.Error)
	}
	raw, _ := json.Marshal(resp.Result)
	var envelope struct {
		IsError           bool            `json:"isError"`
		Content           []struct{ Text string } `json:"content"`
		StructuredContent map[string]any  `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("decode tool %s result: %v raw=%s", name, err, string(raw))
	}
	if envelope.IsError {
		t.Fatalf("tool %s returned isError=true: %v", name, envelope.Content)
	}
	return envelope.StructuredContent
}

func TestMCPBlocksRevisionsFoldersAndTemplatesEndToEnd(t *testing.T) {
	h, ops := setupMCPHandler(t)
	ops.SetRevisionInterval(0)

	rec, initResp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	sid := rec.Header().Get(mcp.HeaderSessionID)

	// 1. Folder CRUD: create_folder -> update_folder (move + rename) -> delete_folder -> restore_folder
	callBlocksMCPTool(t, h, sid, 10, "create_folder", map[string]any{"name": "Platform"})
	callBlocksMCPTool(t, h, sid, 11, "create_folder", map[string]any{"name": "Docs"})
	movedFolder := callBlocksMCPTool(t, h, sid, 12, "update_folder", map[string]any{
		"folder": "Docs",
		"name":   "Architecture",
		"parent": "Platform",
		"icon":   "🏛️",
	})
	if movedFolder["path"] != "Platform/Architecture" {
		t.Fatalf("expected moved folder path Platform/Architecture, got %+v", movedFolder)
	}
	callBlocksMCPTool(t, h, sid, 13, "delete_folder", map[string]any{"folder": "Platform/Architecture"})
	restoredFolder := callBlocksMCPTool(t, h, sid, 14, "restore_folder", map[string]any{"folder": "Platform/Architecture"})
	if restoredFolder["path"] != "Platform/Architecture" || restoredFolder["deleted_at"] != nil {
		t.Fatalf("expected restored folder Platform/Architecture, got %+v", restoredFolder)
	}

	// 2. Template CRUD: create_template -> get_template -> update_template -> create_note_from_template -> delete_template
	createdTpl := callBlocksMCPTool(t, h, sid, 20, "create_template", map[string]any{
		"name":          "ADR Template",
		"scope":         "note",
		"icon":          "📜",
		"description":   "Architecture Decision Record",
		"title_pattern": "ADR: {{date}}",
		"content":       "## Status\n\nProposed\n\n## Decision\n\nInitial paragraph",
		"tags":          []string{"adr"},
	})
	tplID, _ := createdTpl["id"].(string)
	if tplID == "" {
		t.Fatalf("expected template id, got %+v", createdTpl)
	}

	gotTpl := callBlocksMCPTool(t, h, sid, 21, "get_template", map[string]any{"template": "ADR Template"})
	if !strings.Contains(gotTpl["markdown"].(string), "## Status") {
		t.Fatalf("expected markdown in get_template, got %+v", gotTpl)
	}

	updatedTpl := callBlocksMCPTool(t, h, sid, 22, "update_template", map[string]any{
		"template":      tplID[:18],
		"description":   "Updated ADR",
		"title_pattern": "ADR v2: {{date}}",
	})
	if updatedTpl["description"] != "Updated ADR" {
		t.Fatalf("unexpected updated template: %+v", updatedTpl)
	}

	noteObj := callBlocksMCPTool(t, h, sid, 23, "create_note_from_template", map[string]any{
		"template": "ADR Template",
		"folder":   "Platform/Architecture",
	})
	noteID, _ := noteObj["id"].(string)
	noteShortID, _ := noteObj["short_id"].(string)
	if noteID == "" || noteShortID == "" {
		t.Fatalf("expected instantiated note id, got %+v", noteObj)
	}

	// 3. Block tools: list_note_blocks, insert_note_blocks, get_note_block, update_note_block, convert_note_block, move_note_block, delete_note_block
	initBlocks := callBlocksMCPTool(t, h, sid, 30, "list_note_blocks", map[string]any{"note_id": noteShortID})
	if int(initBlocks["block_count"].(float64)) != 4 {
		t.Fatalf("expected 4 initial blocks from ADR template, got %+v", initBlocks)
	}

	// Insert multi-columns, toggleHeading, callout, blockMath, table
	callBlocksMCPTool(t, h, sid, 31, "insert_note_blocks", map[string]any{
		"note_id":  noteShortID,
		"position": "end",
		"blocks": []map[string]any{
			{
				"type":            "columnList",
				"columns":         2,
				"ratios":          []float64{0.35, 0.65},
				"column_markdown": []string{"Left trade-offs", "Right benchmarks"},
			},
			{
				"type":  "toggleH2",
				"title": "Appendix",
				"open":  false,
			},
			{
				"type":    "callout",
				"variant": "warn",
				"text":    "Check SQLite busy_timeout",
			},
			{
				"type":  "blockMath",
				"latex": `T(n) = O(\log n)`,
			},
		},
	})

	blk4 := callBlocksMCPTool(t, h, sid, 32, "get_note_block", map[string]any{
		"note_id":   noteShortID,
		"block_ref": "4",
	})
	if blk4["type"] != "columnList" {
		t.Fatalf("expected columnList at path 4, got %+v", blk4)
	}
	time.Sleep(2 * time.Millisecond)

	// Update column ratios & callout variant
	callBlocksMCPTool(t, h, sid, 33, "update_note_block", map[string]any{
		"note_id":   noteShortID,
		"block_ref": "4",
		"ratios":    []float64{0.5, 0.5},
	})
	callBlocksMCPTool(t, h, sid, 34, "update_note_block", map[string]any{
		"note_id":   noteShortID,
		"block_ref": "6",
		"variant":   "tip",
		"markdown":  "Verified SQLite WAL concurrency",
	})

	// Convert paragraph "1" ("Proposed") into callout
	conv := callBlocksMCPTool(t, h, sid, 35, "convert_note_block", map[string]any{
		"note_id":     noteShortID,
		"block_ref":   "1",
		"target_type": "callout",
		"attrs":       map[string]any{"variant": "info"},
	})
	convBlk, _ := conv["block"].(map[string]any)
	if convBlk["type"] != "callout" {
		t.Fatalf("expected converted callout block, got %+v", conv)
	}

	// Move blockMath ("7") inside toggleH2 ("5")
	moved := callBlocksMCPTool(t, h, sid, 36, "move_note_block", map[string]any{
		"note_id":      noteShortID,
		"block_ref":    "7",
		"target_block": "5",
		"position":     "inside",
	})
	movedBlk, _ := moved["block"].(map[string]any)
	if movedBlk["path"] != "5.0" {
		t.Fatalf("expected moved block at path 5.0, got %+v", movedBlk)
	}

	// Delete block "6"
	delBlk := callBlocksMCPTool(t, h, sid, 37, "delete_note_block", map[string]any{
		"note_id":   noteShortID,
		"block_ref": "6",
	})
	if delBlk["deleted"] != true {
		t.Fatalf("expected deleted=true, got %+v", delBlk)
	}

	// 4. Revision History tools: list_note_revisions -> get_note_revision -> restore_note_revision
	revsObj := callBlocksMCPTool(t, h, sid, 40, "list_note_revisions", map[string]any{"note_id": noteShortID})
	revsSlice, _ := revsObj["revisions"].([]any)
	if len(revsSlice) < 2 {
		t.Fatalf("expected >= 2 revisions, got %+v", revsObj)
	}
	oldestRev, _ := revsSlice[len(revsSlice)-1].(map[string]any)
	oldestRevID, _ := oldestRev["id"].(string)

	revDetail := callBlocksMCPTool(t, h, sid, 41, "get_note_revision", map[string]any{
		"note_id":     noteShortID,
		"revision_id": oldestRevID[:20],
	})
	if !strings.Contains(revDetail["markdown"].(string), "Initial paragraph") {
		t.Fatalf("expected original markdown in get_note_revision, got %+v", revDetail)
	}

	restoredNote := callBlocksMCPTool(t, h, sid, 42, "restore_note_revision", map[string]any{
		"note_id":     noteShortID,
		"revision_id": oldestRevID[:20],
	})
	if strings.Contains(restoredNote["markdown"].(string), "Left trade-offs") {
		t.Fatalf("expected restored note to revert later columns, got %+v", restoredNote)
	}

	// Cleanup template
	delTpl := callBlocksMCPTool(t, h, sid, 50, "delete_template", map[string]any{"template": "ADR Template"})
	if delTpl["deleted"] != true {
		t.Fatalf("expected delete_template deleted=true, got %+v", delTpl)
	}
}

func TestMCPHTMLBlockInsertAndUpdate(t *testing.T) {
	h, _ := setupMCPHandler(t)
	rec, initResp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	sid := rec.Header().Get(mcp.HeaderSessionID)

	created := callBlocksMCPTool(t, h, sid, 2, "create_note", map[string]any{
		"title":    "MCP HTML Widget Note",
		"markdown": "Intro line",
	})
	noteID, _ := created["id"].(string)

	ins := callBlocksMCPTool(t, h, sid, 3, "insert_note_blocks", map[string]any{
		"note_id":  noteID,
		"position": "end",
		"block": map[string]any{
			"type": "html",
			"html": `<div><h2>Launch Readiness</h2><p>Green</p></div>`,
		},
	})
	blk, _ := ins["block"].(map[string]any)
	if blk == nil || blk["type"] != "htmlBlock" {
		t.Fatalf("expected htmlBlock inserted via MCP, got %+v", ins)
	}
	blkID, _ := blk["id"].(string)

	upd := callBlocksMCPTool(t, h, sid, 4, "update_note_block", map[string]any{
		"note_id":   noteID,
		"block_ref": blkID,
		"html":      `<div><h2>Launch Readiness</h2><p>Shipped</p></div>`,
	})
	updBlk, _ := upd["block"].(map[string]any)
	if updBlk == nil || !strings.Contains(updBlk["text"].(string), "Shipped") {
		t.Fatalf("expected updated htmlBlock text containing Shipped, got %+v", upd)
	}
}

func TestMCPToolSVGDescriptionsPromptAndInsert(t *testing.T) {
	h, _ := setupMCPHandler(t)
	rec, initResp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	initBytes, _ := json.Marshal(initResp.Result)
	initText := string(initBytes)
	if !strings.Contains(initText, "```svg") || !strings.Contains(initText, "type='svg'") {
		t.Fatalf("expected initialize instructions to remind LLMs about direct SVG support: %s", initText)
	}
	sid := rec.Header().Get(mcp.HeaderSessionID)

	callRPC := func(id int, method string, params any) string {
		_, resp := postMCP(t, h, sid, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if resp.Error != nil {
			t.Fatalf("%s error: %+v", method, resp.Error)
		}
		raw, _ := json.Marshal(resp.Result)
		return string(raw)
	}

	toolsList := callRPC(2, "tools/list", map[string]any{})
	for _, want := range []string{"```svg", `\"type\": \"svg\"`, `"svg":`, "no htmlBlock wrapper"} {
		if !strings.Contains(toolsList, want) {
			t.Fatalf("tools/list missing SVG guidance %q", want)
		}
	}

	promptSVG := callRPC(3, "prompts/get", map[string]any{
		"name":      "diagram-to-canvas-or-mermaid",
		"arguments": map[string]string{"topic": "Cache Flow", "format": "svg"},
	})
	if !strings.Contains(promptSVG, "Option C: Direct Inline SVG Diagram") {
		t.Fatalf("expected Option C SVG prompt section, got %s", promptSVG)
	}
	promptAuto := callRPC(4, "prompts/get", map[string]any{
		"name":      "diagram-to-canvas-or-mermaid",
		"arguments": map[string]string{"topic": "Cache Flow", "format": "auto"},
	})
	if !strings.Contains(promptAuto, "Option A:") || !strings.Contains(promptAuto, "Option B:") || !strings.Contains(promptAuto, "Option C:") {
		t.Fatalf("expected all 3 options in auto diagram prompt, got %s", promptAuto)
	}

	created := callBlocksMCPTool(t, h, sid, 5, "create_note", map[string]any{
		"title":   "SVG via MCP",
		"content": "Start",
	})
	noteID, _ := created["id"].(string)

	ins := callBlocksMCPTool(t, h, sid, 6, "insert_note_blocks", map[string]any{
		"note_id":  noteID,
		"position": "end",
		"block": map[string]any{
			"type": "svg",
			"svg":  `<svg viewBox="0 0 120 60" xmlns="http://www.w3.org/2000/svg"><title>MCP Box</title><rect width="120" height="60"/></svg>`,
		},
	})
	blk, _ := ins["block"].(map[string]any)
	attrs, _ := blk["attrs"].(map[string]any)
	if blk == nil || blk["type"] != "codeBlock" || attrs["language"] != "svg" {
		t.Fatalf("expected codeBlock(language=svg) inserted via MCP, got %+v", ins)
	}
}

package mcp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestMCPStreamlinedToolsContextPackAndProgressiveGetNote(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ops := noteops.NewService(store, events.NewBroker())
	engine := mcp.NewEngine(ops, "1.0.12-test")
	h := mcp.NewHTTPHandler(engine)

	initRec, initResp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if initRec.Code != http.StatusOK || initResp.Error != nil {
		t.Fatalf("initialize failed: %+v", initResp)
	}
	sid := initRec.Header().Get(mcp.HeaderSessionID)

	callRaw := func(id int, name string, args map[string]any) (string, map[string]any) {
		t.Helper()
		rec, resp := postMCP(t, h, sid, map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params":  map[string]any{"name": name, "arguments": args},
		})
		if rec.Code != http.StatusOK || resp.Error != nil {
			t.Fatalf("tool %s RPC failed: code=%d err=%+v", name, rec.Code, resp.Error)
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
			t.Fatalf("unmarshal %s result: %v", name, err)
		}
		if parsed.IsError {
			t.Fatalf("tool %s returned error: %+v", name, parsed.Content)
		}
		txt := ""
		if len(parsed.Content) > 0 {
			txt = parsed.Content[0].Text
		}
		return txt, parsed.StructuredContent
	}

	// 1. Verify streamlined 16-tool schema payload stays compact (< 20 KB vs previous ~130 KB).
	_, listResp := postMCP(t, h, sid, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	toolsBytes, _ := json.Marshal(listResp.Result)
	if len(toolsBytes) > 20*1024 {
		t.Fatalf("expected compact streamlined tools/list payload (< 20KB), got %d bytes", len(toolsBytes))
	}

	// 2. Seed rich notes (public + hidden), active & needs_review memories, inbox, comments, collections, whiteboards.
	_, folder := callRaw(10, "manage_workspace", map[string]any{"action": "create_folder", "name": "Macro"})
	if folder["name"] != "Macro" {
		t.Fatalf("unexpected folder: %+v", folder)
	}

	longMarkdown := strings.Join([]string{
		"## 理论起源",
		"康德拉季耶夫长波周期与技术革命驱动。",
		"",
		"## 思想延伸",
		"与马克思螺旋式发展观的同源与分歧：固定资本更新与危机周期。",
		"",
		"### 历史同源",
		"熊彼特将创新簇引入长波解释框架。",
		"",
		"## 三、多周期嵌套",
		"康波、朱格拉与基钦三周期共振分析。",
	}, "\n")

	pubTxt, pubNote := callRaw(11, "create_note", map[string]any{
		"title":   "康波周期",
		"folder":  "Macro",
		"tags":    []string{"macro", "cycle"},
		"content": longMarkdown,
	})
	// Verify compact JSON (no multi-line pretty indentation in toolResp text payload)
	if strings.Contains(pubTxt, "\n  \"") {
		t.Fatalf("expected compact JSON in toolResp content text, got indented output:\n%s", pubTxt)
	}
	pubID := pubNote["id"].(string)

	_, hiddenNote := callRaw(12, "create_note", map[string]any{
		"title":   "私密账户与康波周期配置",
		"content": "## 私人持仓\n康波周期下的私人账户秘密记录。",
		"hidden":  true,
	})
	hiddenID := hiddenNote["id"].(string)

	// Unlinked mention + comment on public note
	_, refNote := callRaw(13, "create_note", map[string]any{
		"title":   "投资备忘",
		"content": "本周复盘重点关注 康波周期 的最新拐点。",
	})
	_ = refNote

	_, _ = callRaw(14, "manage_comments", map[string]any{
		"action":  "create",
		"note_id": pubID,
		"body":    "补充第六轮 AI 算力周期案例",
		"scope":   "page",
	})

	// Seed two memories with same topic: one Active, one Needs Review -> Active must outrank Needs Review.
	_, memActive := callRaw(15, "manage_memory", map[string]any{
		"action":  "remember",
		"title":   "Macro research always cites Kondratiev cycle stages",
		"content": "Include innovation cluster and Juglar nesting when analyzing 康波周期.",
		"kind":    "rule",
		"project": "Macro",
		"status":  "active",
		"pinned":  true,
	})
	_, memReview := callRaw(16, "manage_memory", map[string]any{
		"action":    "remember",
		"title":     "Draft hypothesis about Kondratiev 康波周期 timing",
		"content":   "Unverified draft note about 康波周期.",
		"kind":      "fact",
		"project":   "Macro",
		"status":    "needs_review",
		"force_new": true,
	})
	if memActive["id"] == "" || memReview["id"] == "" {
		t.Fatalf("expected created memories, got active=%+v review=%+v", memActive, memReview)
	}

	// 3. Verify search_notes returns matched_heading and excludes hidden by default.
	_, searchRes := callRaw(20, "search_notes", map[string]any{"query": "固定资本更新"})
	notesSlice, _ := searchRes["notes"].([]any)
	if len(notesSlice) != 1 {
		t.Fatalf("expected 1 visible search hit, got %d (%+v)", len(notesSlice), searchRes)
	}
	firstHit := notesSlice[0].(map[string]any)
	if firstHit["id"] != pubID {
		t.Fatalf("expected pubID=%s, got %+v", pubID, firstHit)
	}
	if firstHit["matched_heading"] != "思想延伸" {
		t.Fatalf("expected matched_heading='思想延伸', got %q", firstHit["matched_heading"])
	}

	// search_notes with empty query acts as list_notes (and excludes hidden by default)
	_, listNotesRes := callRaw(21, "search_notes", map[string]any{"folder": "Macro"})
	if int(listNotesRes["total"].(float64)) != 1 {
		t.Fatalf("expected 1 note in Macro folder via search_notes list mode, got %+v", listNotesRes)
	}

	// 4. Verify progressive get_note views (markdown default, outline, heading slice, max_chars, blocks, full).
	_, gnDefault := callRaw(30, "get_note", map[string]any{
		"id":               pubID,
		"include_unlinked": true,
		"include_comments": true,
	})
	if _, hasAST := gnDefault["content_json"]; hasAST {
		t.Fatalf("default get_note must omit redundant content_json")
	}
	if _, hasPlain := gnDefault["plain_text"]; hasPlain {
		t.Fatalf("default get_note must omit redundant plain_text")
	}
	if gnDefault["view"] != "markdown" {
		t.Fatalf("expected view=markdown, got %+v", gnDefault["view"])
	}
	headings, _ := gnDefault["headings"].([]any)
	if len(headings) != 4 {
		t.Fatalf("expected 4 outline headings in get_note, got %+v", headings)
	}
	comments, _ := gnDefault["comments"].([]any)
	if len(comments) != 1 {
		t.Fatalf("expected 1 open comment attached via include_comments, got %+v", comments)
	}
	if gnDefault["unlinked_mentions"] == nil {
		t.Fatalf("expected unlinked_mentions attached via include_unlinked")
	}

	// view="outline" returns headings without body markdown
	_, gnOutline := callRaw(31, "get_note", map[string]any{"id": pubID, "view": "outline"})
	if md, _ := gnOutline["markdown"].(string); md != "" {
		t.Fatalf("outline view must omit markdown body, got %q", md)
	}
	if len(gnOutline["headings"].([]any)) != 4 {
		t.Fatalf("outline view missing headings: %+v", gnOutline)
	}

	// heading slicing extracts ONLY that heading + nested subsections (stops before next same-level H2)
	_, gnSection := callRaw(32, "get_note", map[string]any{"id": pubID, "heading": "思想延伸"})
	secMD, _ := gnSection["markdown"].(string)
	if !strings.Contains(secMD, "固定资本更新") || !strings.Contains(secMD, "历史同源") || strings.Contains(secMD, "多周期嵌套") {
		t.Fatalf("unexpected sliced section markdown:\n%s", secMD)
	}
	if gnSection["matched_heading"] != "思想延伸" {
		t.Fatalf("expected matched_heading='思想延伸', got %+v", gnSection["matched_heading"])
	}

	// Missing heading returns section_not_found + headings list for quick recovery
	_, gnMissing := callRaw(33, "get_note", map[string]any{"id": pubID, "heading": "不存在的章节"})
	if gnMissing["section_not_found"] != true {
		t.Fatalf("expected section_not_found=true, got %+v", gnMissing)
	}

	// max_chars truncation
	_, gnTrunc := callRaw(34, "get_note", map[string]any{"id": pubID, "max_chars": 40})
	if gnTrunc["truncated"] != true || len([]rune(gnTrunc["markdown"].(string))) > 40 {
		t.Fatalf("expected truncated markdown <= 40 runes, got %+v", gnTrunc)
	}

	// view="blocks" returns block list
	_, gnBlocks := callRaw(35, "get_note", map[string]any{"id": pubID, "view": "blocks"})
	if int(gnBlocks["block_count"].(float64)) < 4 {
		t.Fatalf("expected structured blocks in view=blocks, got %+v", gnBlocks)
	}

	// view="full" preserves raw TipTap content_json (both standalone and with extras like include_comments)
	_, gnFull := callRaw(36, "get_note", map[string]any{"id": pubID, "view": "full"})
	if _, hasAST := gnFull["content_json"]; !hasAST {
		t.Fatalf("view=full must include content_json")
	}
	_, gnFullWithComments := callRaw(37, "get_note", map[string]any{
		"id":               pubID,
		"view":             "full",
		"include_comments": true,
	})
	if _, hasAST := gnFullWithComments["content_json"]; !hasAST {
		t.Fatalf("view=full with include_comments=true must still include content_json")
	}
	if fullCmts, _ := gnFullWithComments["comments"].([]any); len(fullCmts) != 1 {
		t.Fatalf("expected 1 comment on view=full with include_comments=true, got %+v", gnFullWithComments["comments"])
	}

	// recall_memories with both query and status filter preserves semantic query recall while filtering status
	_, recActive := callRaw(38, "recall_memories", map[string]any{
		"query":  "Kondratiev 康波周期",
		"status": "active",
	})
	recItems, _ := recActive["items"].([]any)
	if len(recItems) == 0 {
		t.Fatalf("expected active recall matches for query+status, got %+v", recActive)
	}
	for _, rawItem := range recItems {
		if rawItem.(map[string]any)["status"] != "active" {
			t.Fatalf("expected only active items when status=active, got %+v", rawItem)
		}
	}

	// get_workspace_overview(action="graph") supports hidden="only" and rejects invalid hidden values
	_, graphOnly := callRaw(39, "get_workspace_overview", map[string]any{"action": "graph", "hidden": "only"})
	if nodes, _ := graphOnly["nodes"].([]any); len(nodes) != 1 || nodes[0].(map[string]any)["id"] != hiddenID {
		t.Fatalf("expected graph hidden=only to return only hidden note, got %+v", graphOnly)
	}
	_, badGraphResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      390,
		"method":  "tools/call",
		"params":  map[string]any{"name": "get_workspace_overview", "arguments": map[string]any{"action": "graph", "hidden": "bogus"}},
	})
	if badGraphResp.Error == nil || badGraphResp.Error.Code != mcp.ErrCodeInvalidParams {
		t.Fatalf("expected invalid params error for bogus hidden value on graph, got %+v", badGraphResp)
	}

	// 5. Verify get_context_pack assembles memories + notes + skills within budget and excludes hidden by default.
	_, pack := callRaw(40, "get_context_pack", map[string]any{
		"query":     "康波周期 固定资本更新",
		"project":   "Macro",
		"max_chars": 4000,
	})
	if int(pack["budget_chars"].(float64)) != 4000 {
		t.Fatalf("unexpected budget_chars: %+v", pack["budget_chars"])
	}
	if int(pack["used_chars"].(float64)) > 4500 {
		t.Fatalf("used_chars wildly exceeded budget: %+v", pack["used_chars"])
	}
	packMems := pack["memories"].([]any)
	if len(packMems) == 0 || packMems[0].(map[string]any)["status"] != "active" {
		t.Fatalf("expected active rule memory ranked first in context pack, got %+v", packMems)
	}
	packNotes := pack["notes"].([]any)
	if len(packNotes) == 0 {
		t.Fatalf("expected matched public note in context pack")
	}
	for _, rn := range packNotes {
		nm := rn.(map[string]any)
		if nm["id"] == hiddenID {
			t.Fatalf("get_context_pack leaked hidden note by default!")
		}
	}
	firstPackNote := packNotes[0].(map[string]any)
	if firstPackNote["matched_heading"] != "思想延伸" {
		t.Fatalf("expected matched_heading='思想延伸' in context pack note, got %+v", firstPackNote)
	}

	// Explicit hidden="all" opts into hidden notes when requested
	_, packAll := callRaw(41, "get_context_pack", map[string]any{
		"query":  "私人持仓 康波周期",
		"hidden": "all",
	})
	foundHidden := false
	for _, rn := range packAll["notes"].([]any) {
		if rn.(map[string]any)["id"] == hiddenID {
			foundHidden = true
		}
	}
	if !foundHidden {
		t.Fatalf("expected hidden note when get_context_pack explicitly passes hidden='all': %+v", packAll["notes"])
	}

	// 6. Verify remaining consolidated action routers end-to-end (overview, inbox, edit_blocks, edit_note, collections, whiteboards, skills).
	_, ov := callRaw(50, "get_workspace_overview", map[string]any{"action": "status"})
	if int(ov["memories_active"].(float64)) < 1 {
		t.Fatalf("unexpected overview status: %+v", ov)
	}
	_, ovFolders := callRaw(51, "get_workspace_overview", map[string]any{"action": "folders"})
	if len(ovFolders["folders"].([]any)) == 0 {
		t.Fatalf("expected folders from get_workspace_overview(action=folders)")
	}

	_, captured := callRaw(52, "manage_inbox", map[string]any{"action": "capture", "title": "Quick idea", "content": "Test inbox promotion"})
	inboxID := captured["id"].(string)
	_, promoted := callRaw(53, "manage_inbox", map[string]any{"action": "promote_memory", "id": inboxID, "memory_kind": "fact"})
	if promoted == nil {
		t.Fatalf("expected promote_memory result")
	}

	_, insertedBlk := callRaw(54, "edit_blocks", map[string]any{
		"action":   "insert",
		"note_id":  pubID,
		"position": "end",
		"block":    map[string]any{"type": "svg", "svg": `<svg viewBox="0 0 100 40" xmlns="http://www.w3.org/2000/svg"><rect width="100" height="40"/></svg>`},
	})
	if insertedBlk == nil {
		t.Fatalf("expected edit_blocks insert result")
	}

	_, appended := callRaw(55, "edit_note", map[string]any{"action": "append", "id": pubID, "content": "\n追加结论。"})
	if appended == nil {
		t.Fatalf("expected edit_note append result")
	}

	_, col := callRaw(56, "manage_collections", map[string]any{"action": "create", "name": "Signals", "template": "tasks"})
	if col["id"] == "" {
		t.Fatalf("expected created collection via manage_collections")
	}

	_, wb := callRaw(57, "manage_whiteboards", map[string]any{"action": "create", "title": "Cycle Map"})
	if wb["id"] == "" {
		t.Fatalf("expected created whiteboard via manage_whiteboards")
	}

	_, skillsList := callRaw(58, "manage_skills", map[string]any{"action": "list"})
	if int(skillsList["total"].(float64)) < 1 {
		t.Fatalf("expected bundled skills from manage_skills(action=list)")
	}
}

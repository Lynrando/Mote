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

func callHiddenMCPTool(t *testing.T, h http.Handler, sid string, id int, name string, args map[string]any) map[string]any {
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
		t.Fatalf("tool %s RPC failed: code=%d err=%+v", name, rec.Code, resp.Error)
	}
	raw, _ := json.Marshal(resp.Result)
	var tr struct {
		IsError           bool           `json:"isError"`
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &tr); err != nil {
		t.Fatalf("unmarshal tool %s result: %v", name, err)
	}
	if tr.IsError {
		t.Fatalf("tool %s returned error: %+v", name, tr.Content)
	}
	return tr.StructuredContent
}

func TestMCPHiddenVisibilityReadFilterControlAndSSE(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	broker := events.NewBroker()
	evCh, unsub := broker.Subscribe()
	defer unsub()

	ops := noteops.NewService(store, broker)
	engine := mcp.NewEngine(ops, "0.2.0-test")
	h := mcp.NewHTTPHandler(engine)

	rec, resp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if rec.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("initialize: code=%d resp=%+v", rec.Code, resp)
	}
	sid := rec.Header().Get(mcp.HeaderSessionID)

	// 1. Create visible & hidden entities via MCP tools.
	callHiddenMCPTool(t, h, sid, 2, "create_folder", map[string]any{"name": "Public"})
	secretFolder := callHiddenMCPTool(t, h, sid, 3, "create_folder", map[string]any{"name": "Vault", "hidden": true})
	if secretFolder["hidden"] != true || secretFolder["effective_hidden"] != true {
		t.Fatalf("expected hidden Vault folder, got %+v", secretFolder)
	}

	pubNote := callHiddenMCPTool(t, h, sid, 4, "create_note", map[string]any{
		"title":   "Visible Target",
		"content": "shared_kw visible body",
		"folder":  "Public",
		"tags":    []string{"publictag"},
	})
	pubNoteID, _ := pubNote["id"].(string)

	inhNote := callHiddenMCPTool(t, h, sid, 5, "create_note", map[string]any{
		"title":   "Vault Report",
		"content": "shared_kw links to [[Visible Target]]",
		"folder":  "Vault",
		"tags":    []string{"secret_only_tag"},
	})
	inhNoteID, _ := inhNote["id"].(string)
	if inhNote["hidden"] != false || inhNote["effective_hidden"] != true {
		t.Fatalf("expected inherited hidden note, got %+v", inhNote)
	}

	directNote := callHiddenMCPTool(t, h, sid, 6, "create_note", map[string]any{
		"title":   "Private Note",
		"content": "shared_kw private body",
		"hidden":  true,
	})
	directNoteID, _ := directNote["id"].(string)
	if directNote["hidden"] != true || directNote["effective_hidden"] != true {
		t.Fatalf("expected direct hidden note, got %+v", directNote)
	}

	callHiddenMCPTool(t, h, sid, 7, "create_whiteboard", map[string]any{"title": "Public Board"})
	hidWB := callHiddenMCPTool(t, h, sid, 8, "create_whiteboard", map[string]any{"title": "Hidden Board", "hidden": true})
	hidWBID, _ := hidWB["id"].(string)

	callHiddenMCPTool(t, h, sid, 9, "create_collection", map[string]any{"name": "Public Col"})
	hidCol := callHiddenMCPTool(t, h, sid, 10, "create_collection", map[string]any{"name": "Hidden Col", "hidden": true})
	hidColID, _ := hidCol["id"].(string)

	// 2. Default MCP read access excludes hidden items for privacy; hidden="all" returns everything.
	notesDefault := callHiddenMCPTool(t, h, sid, 11, "list_notes", map[string]any{})
	if int(notesDefault["total"].(float64)) != 1 {
		t.Fatalf("expected list_notes default to exclude hidden notes (1 visible), got %+v", notesDefault["total"])
	}
	notesAll := callHiddenMCPTool(t, h, sid, 110, "list_notes", map[string]any{"hidden": "all"})
	if int(notesAll["total"].(float64)) != 3 {
		t.Fatalf("expected list_notes(hidden=all) to return all 3 notes, got %+v", notesAll["total"])
	}
	notesOnly := callHiddenMCPTool(t, h, sid, 12, "list_notes", map[string]any{"hidden": "only"})
	if int(notesOnly["total"].(float64)) != 2 {
		t.Fatalf("expected list_notes(hidden=only) to return 2 notes, got %+v", notesOnly["total"])
	}
	notesExcl := callHiddenMCPTool(t, h, sid, 13, "list_notes", map[string]any{"hidden": "exclude"})
	if int(notesExcl["total"].(float64)) != 1 {
		t.Fatalf("expected list_notes(hidden=exclude) to return 1 note, got %+v", notesExcl["total"])
	}

	// Search notes defaults to hidden=exclude and supports explicit all/only/exclude.
	searchDefault := callHiddenMCPTool(t, h, sid, 140, "search_notes", map[string]any{"query": "shared_kw"})
	searchAll := callHiddenMCPTool(t, h, sid, 14, "search_notes", map[string]any{"query": "shared_kw", "hidden": "all"})
	searchOnly := callHiddenMCPTool(t, h, sid, 15, "search_notes", map[string]any{"query": "shared_kw", "hidden": "only"})
	searchExcl := callHiddenMCPTool(t, h, sid, 16, "search_notes", map[string]any{"query": "shared_kw", "hidden": "exclude"})
	if int(searchDefault["total"].(float64)) != 1 || int(searchAll["total"].(float64)) != 3 || int(searchOnly["total"].(float64)) != 2 || int(searchExcl["total"].(float64)) != 1 {
		t.Fatalf("unexpected search_notes totals: default=%v all=%v only=%v excl=%v", searchDefault["total"], searchAll["total"], searchOnly["total"], searchExcl["total"])
	}

	// get_note & resources/read read hidden notes by explicit ID and expose hidden flags.
	gotDirect := callHiddenMCPTool(t, h, sid, 17, "get_note", map[string]any{"id": directNoteID})
	if gotDirect["hidden"] != true || gotDirect["effective_hidden"] != true {
		t.Fatalf("get_note missing hidden metadata: %+v", gotDirect)
	}
	_, resResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      18,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "mote://notes/" + directNoteID},
	})
	resRaw, _ := json.Marshal(resResp.Result)
	if !strings.Contains(string(resRaw), "hidden: true") || !strings.Contains(string(resRaw), "effective_hidden: true") {
		t.Fatalf("expected hidden frontmatter in resources/read, got %s", string(resRaw))
	}

	// Backlinks: default omits hidden backlink from Vault Report; hidden=all includes it.
	blDefault := callHiddenMCPTool(t, h, sid, 190, "get_backlinks", map[string]any{"id": pubNoteID})
	blAll := callHiddenMCPTool(t, h, sid, 19, "get_backlinks", map[string]any{"id": pubNoteID, "hidden": "all"})
	blExcl := callHiddenMCPTool(t, h, sid, 20, "get_backlinks", map[string]any{"id": pubNoteID, "hidden": "exclude"})
	if len(blDefault["backlinks"].([]any)) != 0 || len(blAll["backlinks"].([]any)) != 1 || len(blExcl["backlinks"].([]any)) != 0 {
		t.Fatalf("unexpected backlinks filtering: default=%+v all=%+v excl=%+v", blDefault["backlinks"], blAll["backlinks"], blExcl["backlinks"])
	}

	// Folders, Tags, Whiteboards, Collections filtering.
	if len(callHiddenMCPTool(t, h, sid, 21, "list_folders", map[string]any{"hidden": "only"})["folders"].([]any)) != 1 {
		t.Fatal("expected 1 folder with hidden=only")
	}
	if len(callHiddenMCPTool(t, h, sid, 22, "list_tags", map[string]any{"hidden": "exclude"})["tags"].([]any)) != 1 {
		t.Fatal("expected 1 tag with hidden=exclude")
	}
	if len(callHiddenMCPTool(t, h, sid, 23, "list_whiteboards", map[string]any{"hidden": "only"})["whiteboards"].([]any)) != 1 {
		t.Fatal("expected 1 whiteboard with hidden=only")
	}
	if len(callHiddenMCPTool(t, h, sid, 24, "list_collections", map[string]any{"hidden": "only"})["collections"].([]any)) != 1 {
		t.Fatal("expected 1 collection with hidden=only")
	}

	// Invalid hidden filter returns JSON-RPC invalid params error.
	_, badResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      25,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "list_notes",
			"arguments": map[string]any{"hidden": "bogus"},
		},
	})
	if badResp.Error == nil || badResp.Error.Code != mcp.ErrCodeInvalidParams {
		t.Fatalf("expected invalid params error for hidden=bogus, got %+v", badResp)
	}

	// Drain prior broker events, then mutate hidden via MCP update_* tools and verify SSE change events fire.
	for len(evCh) > 0 {
		<-evCh
	}

	unhidNote := callHiddenMCPTool(t, h, sid, 26, "update_note_meta", map[string]any{"id": directNoteID, "hidden": false})
	if unhidNote["hidden"] != false || unhidNote["effective_hidden"] != false {
		t.Fatalf("expected directNote unhidden via MCP, got %+v", unhidNote)
	}
	unhidFolder := callHiddenMCPTool(t, h, sid, 27, "update_folder", map[string]any{"folder": "Vault", "hidden": false})
	if unhidFolder["hidden"] != false || unhidFolder["effective_hidden"] != false {
		t.Fatalf("expected Vault unhidden via MCP, got %+v", unhidFolder)
	}
	gotInhAfter := callHiddenMCPTool(t, h, sid, 28, "get_note", map[string]any{"id": inhNoteID})
	if gotInhAfter["effective_hidden"] != false {
		t.Fatalf("expected inherited note effective_hidden=false after unhiding parent folder, got %+v", gotInhAfter)
	}
	unhidWB := callHiddenMCPTool(t, h, sid, 29, "update_whiteboard", map[string]any{"id": hidWBID, "hidden": false})
	if unhidWB["hidden"] != false || unhidWB["effective_hidden"] != false {
		t.Fatalf("expected whiteboard unhidden via MCP, got %+v", unhidWB)
	}
	unhidCol := callHiddenMCPTool(t, h, sid, 30, "update_collection", map[string]any{"collection": hidColID, "hidden": false})
	if unhidCol["hidden"] != false || unhidCol["effective_hidden"] != false {
		t.Fatalf("expected collection unhidden via MCP, got %+v", unhidCol)
	}

	// Verify SSE change events were published for the mutations (so desktop app reacts live).
	if len(evCh) < 4 {
		t.Fatalf("expected >=4 SSE change events published from MCP hidden mutations, got %d", len(evCh))
	}
}

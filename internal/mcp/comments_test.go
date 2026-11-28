package mcp_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/model"
)

func TestMCPCommentToolsEndToEnd(t *testing.T) {
	h, _ := setupMCPHandler(t)

	rec, resp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if rec.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("initialize failed: %+v", resp)
	}
	sid := rec.Header().Get(mcp.HeaderSessionID)

	callTool := func(id int, name string, args map[string]any) json.RawMessage {
		t.Helper()
		_, r := postMCP(t, h, sid, map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      name,
				"arguments": args,
			},
		})
		if r.Error != nil {
			t.Fatalf("tool %s rpc error: %+v", name, r.Error)
		}
		raw, _ := json.Marshal(r.Result)
		var res struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatalf("unmarshal tool %s result: %v", name, err)
		}
		if res.IsError {
			t.Fatalf("tool %s returned IsError=true: %s", name, string(raw))
		}
		return res.StructuredContent
	}

	// 1. Create a note
	cnRaw := callTool(10, "create_note", map[string]any{
		"title":   "MCP Comments Spec",
		"content": "Anchored selection threads work seamlessly across CLI, MCP, and Desktop.",
	})
	var note struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(cnRaw, &note)

	// 2. create_comment with quote auto-anchoring
	ccRaw := callTool(11, "create_comment", map[string]any{
		"note_id": note.ID[:8],
		"body":    "Verify lossless round-trip!",
		"quote":   "Anchored selection threads",
		"author":  "Agent",
	})
	var createdTh model.CommentThread
	if err := json.Unmarshal(ccRaw, &createdTh); err != nil {
		t.Fatalf("unmarshal created thread: %v", err)
	}
	if createdTh.Scope != "inline" || createdTh.QuoteText != "Anchored selection threads" {
		t.Fatalf("unexpected created thread: %+v", createdTh)
	}

	// Verify get_note shows anchored comment mark in content_json
	gnRaw := callTool(12, "get_note", map[string]any{"id": note.ID})
	if !strings.Contains(string(gnRaw), createdTh.ID) {
		t.Fatalf("expected threadId %s in get_note content_json: %s", createdTh.ID, string(gnRaw))
	}

	// 3. reply_comment & get_comment_thread
	repRaw := callTool(13, "reply_comment", map[string]any{
		"thread_id": createdTh.ID[:8],
		"body":      "Confirmed in editor tests.",
		"author":    "Reviewer",
	})
	var repliedTh model.CommentThread
	_ = json.Unmarshal(repRaw, &repliedTh)
	if len(repliedTh.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(repliedTh.Messages))
	}

	getRaw := callTool(14, "get_comment_thread", map[string]any{"thread_id": createdTh.ID[:8]})
	if !strings.Contains(string(getRaw), "Confirmed in editor tests.") {
		t.Fatalf("unexpected get_comment_thread: %s", string(getRaw))
	}

	// 4. edit_comment
	replyMsgShort := repliedTh.Messages[1].ShortID
	editRaw := callTool(15, "edit_comment", map[string]any{
		"message_id": replyMsgShort,
		"body":       "Confirmed across all 52 MCP tools.",
	})
	if !strings.Contains(string(editRaw), "Confirmed across all 52 MCP tools.") {
		t.Fatalf("unexpected edit_comment result: %s", string(editRaw))
	}

	// 5. resolve_comment (true -> false) + list_comments
	callTool(16, "resolve_comment", map[string]any{
		"thread_id": createdTh.ID[:8],
		"resolved":  true,
	})
	listOpenRaw := callTool(17, "list_comments", map[string]any{
		"note_id": note.ID,
		"status":  "open",
	})
	if strings.Contains(string(listOpenRaw), createdTh.ID) {
		t.Fatalf("expected 0 open comments after resolve: %s", string(listOpenRaw))
	}
	listResRaw := callTool(18, "list_comments", map[string]any{
		"note_id": note.ID,
		"status":  "resolved",
	})
	if !strings.Contains(string(listResRaw), createdTh.ID) {
		t.Fatalf("expected resolved comment in status=resolved: %s", string(listResRaw))
	}

	callTool(19, "resolve_comment", map[string]any{
		"thread_id": createdTh.ID[:8],
		"resolved":  false,
	})
	listReopenRaw := callTool(20, "list_comments", map[string]any{
		"note_id": note.ID,
		"status":  "open",
	})
	if !strings.Contains(string(listReopenRaw), createdTh.ID) {
		t.Fatalf("expected reopened comment in status=open: %s", string(listReopenRaw))
	}

	// 6. delete_comment
	delRaw := callTool(21, "delete_comment", map[string]any{"id": createdTh.ID[:8]})
	if !strings.Contains(string(delRaw), `"deleted":true`) {
		t.Fatalf("unexpected delete_comment output: %s", string(delRaw))
	}
}

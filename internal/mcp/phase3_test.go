package mcp_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestMCPPhase3PromptsSubscriptionsAndTools(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	st, err := sqlite.Open(ctx, filepath.Join(tmpDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()

	broker := events.NewBroker()
	ops := noteops.NewService(st, broker)
	eng := mcp.NewEngine(ops, "0.3.0-test")

	// Seed a collection, two notes (with an unlinked mention), and an open comment thread.
	col, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:     "Roadmap",
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	noteA, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Vector Reranker",
		Content: "## Design\n\nEncrypted cloud sync architecture and hashed 3-gram TF-IDF scoring.",
		Tags:    []string{"search"},
	})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}
	noteB, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Phase 3 Summary",
		Content: "Our local search uses Vector Reranker with zero CGO.",
	})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}
	if _, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: noteA.ID,
		Body:   "Add latency benchmark numbers to this section.",
		Quote:  "hashed 3-gram TF-IDF scoring",
	}); err != nil {
		t.Fatalf("CreateComment: %v", err)
	}

	callRPC := func(id int, method string, params any) mcp.RPCResponse {
		t.Helper()
		rawParams, _ := json.Marshal(params)
		rawID, _ := json.Marshal(id)
		resp := eng.HandleRequest(ctx, mcp.RPCRequest{
			JSONRPC: "2.0",
			ID:      rawID,
			Method:  method,
			Params:  rawParams,
		})
		if resp == nil {
			t.Fatalf("%s returned nil response", method)
		}
		if resp.Error != nil {
			t.Fatalf("%s returned error: %+v", method, resp.Error)
		}
		return *resp
	}

	// 1. initialize capabilities advertise prompts + resources.subscribe=true
	initResp := callRPC(1, "initialize", map[string]any{"protocolVersion": mcp.ProtocolVersionLatest})
	rawInit, _ := json.Marshal(initResp.Result)
	if !strings.Contains(string(rawInit), `"prompts":{"listChanged":false}`) ||
		!strings.Contains(string(rawInit), `"subscribe":true`) {
		t.Fatalf("expected prompts and resources.subscribe=true in initialize result: %s", string(rawInit))
	}

	// 2. prompts/list -> 4 built-in prompts
	pList := callRPC(2, "prompts/list", map[string]any{})
	rawPList, _ := json.Marshal(pList.Result)
	for _, wantPrompt := range []string{
		"render-html-dashboard",
		"address-note-comments",
		"summarize-knowledge-topic",
		"diagram-to-canvas-or-mermaid",
	} {
		if !strings.Contains(string(rawPList), wantPrompt) {
			t.Fatalf("prompts/list missing %q: %s", wantPrompt, string(rawPList))
		}
	}

	// 3. prompts/get for all 4 built-in prompts
	pDash := callRPC(3, "prompts/get", map[string]any{
		"name": "render-html-dashboard",
		"arguments": map[string]string{
			"goal":       "Interactive task status burndown",
			"note_id":    noteA.ID,
			"collection": col.ID,
		},
	})
	rawDash, _ := json.Marshal(pDash.Result)
	for _, tok := range []string{"--mote-bg", "color-scheme: light dark", "window.mote", "queryCollection", "Roadmap"} {
		if !strings.Contains(string(rawDash), tok) {
			t.Fatalf("render-html-dashboard missing %q: %s", tok, string(rawDash))
		}
	}

	pComments := callRPC(4, "prompts/get", map[string]any{
		"name":      "address-note-comments",
		"arguments": map[string]string{"note_id": noteA.ID},
	})
	rawComments, _ := json.Marshal(pComments.Result)
	if !strings.Contains(string(rawComments), "Add latency benchmark numbers") || !strings.Contains(string(rawComments), "manage_comments") {
		t.Fatalf("address-note-comments missing comment body or instructions: %s", string(rawComments))
	}

	pSum := callRPC(5, "prompts/get", map[string]any{
		"name":      "summarize-knowledge-topic",
		"arguments": map[string]string{"query": "encrypted cloud sync TF-IDF"},
	})
	rawSum, _ := json.Marshal(pSum.Result)
	if !strings.Contains(string(rawSum), "[[Vector Reranker]]") {
		t.Fatalf("summarize-knowledge-topic missing [[wikilink]] citation: %s", string(rawSum))
	}

	pDiag := callRPC(6, "prompts/get", map[string]any{
		"name":      "diagram-to-canvas-or-mermaid",
		"arguments": map[string]string{"topic": "Sync State Machine", "format": "mermaid"},
	})
	rawDiag, _ := json.Marshal(pDiag.Result)
	for _, fam := range []string{"flowchart", "sequenceDiagram", "stateDiagram-v2", "erDiagram", "mindmap", "gantt", "pie"} {
		if !strings.Contains(string(rawDiag), fam) {
			t.Fatalf("diagram-to-canvas-or-mermaid missing Mermaid family %q", fam)
		}
	}

	// 4. Phase 3 MCP Tools: search_notes(mode=hybrid), get_unlinked_mentions, link_unlinked_mention, export_note
	hybTool := callRPC(7, "tools/call", map[string]any{
		"name":      "search_notes",
		"arguments": map[string]any{"query": "encrypted cloud sync architecture overview", "mode": "hybrid"},
	})
	rawHyb, _ := json.Marshal(hybTool.Result)
	if !strings.Contains(string(rawHyb), noteA.ID) {
		t.Fatalf("MCP search_notes(mode=hybrid) did not recall noteA: %s", string(rawHyb))
	}

	umTool := callRPC(8, "tools/call", map[string]any{
		"name":      "get_unlinked_mentions",
		"arguments": map[string]any{"id": noteA.ID},
	})
	rawUM, _ := json.Marshal(umTool.Result)
	if !strings.Contains(string(rawUM), noteB.ID) {
		t.Fatalf("MCP get_unlinked_mentions did not find noteB: %s", string(rawUM))
	}

	linkTool := callRPC(9, "tools/call", map[string]any{
		"name": "link_unlinked_mention",
		"arguments": map[string]any{
			"source_note_id": noteB.ID,
			"target_note_id": noteA.ID,
		},
	})
	rawLink, _ := json.Marshal(linkTool.Result)
	if !strings.Contains(string(rawLink), `"linked_count": 1`) && !strings.Contains(string(rawLink), `"linked_count":1`) {
		t.Fatalf("MCP link_unlinked_mention expected linked_count=1: %s", string(rawLink))
	}

	pdfOut := filepath.Join(tmpDir, "noteA.pdf")
	expTool := callRPC(10, "tools/call", map[string]any{
		"name": "export_note",
		"arguments": map[string]any{
			"id":          noteA.ID,
			"format":      "pdf",
			"theme":       "light",
			"output_path": pdfOut,
		},
	})
	rawExp, _ := json.Marshal(expTool.Result)
	if strings.Contains(string(rawExp), `"isError":true`) {
		t.Fatalf("MCP export_note failed: %s", string(rawExp))
	}
	pdfBytes, err := os.ReadFile(pdfOut)
	if err != nil || !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4\n")) {
		t.Fatalf("expected exported PDF at %s, err=%v", pdfOut, err)
	}

	// 5. Stdio resource subscription + notifications/resources/updated over in-process broker!
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	stdioCtx, stdioCancel := context.WithTimeout(ctx, 4*time.Second)
	defer stdioCancel()

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- mcp.RunStdioDirect(stdioCtx, eng, inR, outW, io.Discard)
		_ = outW.Close()
	}()

	subURI := "mote://notes/" + noteA.ID
	subReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      101,
		"method":  "resources/subscribe",
		"params":  map[string]any{"uri": subURI},
	})
	_, _ = inW.Write(append(subReq, '\n'))

	outScanner := bufio.NewScanner(outR)
	if !outScanner.Scan() {
		t.Fatalf("expected response to resources/subscribe")
	}
	if !strings.Contains(outScanner.Text(), `"id":101`) {
		t.Fatalf("unexpected subscribe response: %s", outScanner.Text())
	}

	// Publish an unrelated note event (must NOT notify) followed by noteA update (MUST notify!).
	broker.Publish(model.ChangeEvent{Entity: "note", ID: noteB.ID, Action: "upsert"})
	broker.Publish(model.ChangeEvent{Entity: "note", ID: noteA.ID, Action: "upsert"})

	if !outScanner.Scan() {
		t.Fatalf("expected notifications/resources/updated line")
	}
	notifLine := outScanner.Text()
	if !strings.Contains(notifLine, `"method":"notifications/resources/updated"`) || !strings.Contains(notifLine, subURI) {
		t.Fatalf("unexpected notification line: %s", notifLine)
	}

	// Unsubscribe and verify no further notification is emitted.
	unsubReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      102,
		"method":  "resources/unsubscribe",
		"params":  map[string]any{"uri": subURI},
	})
	_, _ = inW.Write(append(unsubReq, '\n'))
	if !outScanner.Scan() || !strings.Contains(outScanner.Text(), `"id":102`) {
		t.Fatalf("expected unsubscribe response")
	}

	_ = inW.Close()
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("RunStdioDirect returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("RunStdioDirect did not exit on EOF")
	}
}

func TestMCPStdioBridgeSSEResourceNotifications(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = tmpDir
	_ = cfg.Finalize()

	st, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()

	broker := events.NewBroker()
	ops := noteops.NewService(st, broker)
	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Live Watched Note",
		Content: "Initial prose.",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	srv := server.New(server.Dependencies{
		Config:  cfg,
		Store:   st,
		Broker:  broker,
		NoteOps: ops,
		Version: "test",
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	bridgeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- mcp.RunStdioBridge(bridgeCtx, mcp.StdioConfig{ServerURL: ts.URL}, inR, outW, io.Discard)
		_ = outW.Close()
	}()

	scanner := bufio.NewScanner(outR)

	initReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	_, _ = inW.Write(append(initReq, '\n'))
	if !scanner.Scan() {
		t.Fatalf("missing initialize response")
	}

	subURI := "mote://notes/" + note.ID
	subReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "resources/subscribe",
		"params":  map[string]any{"uri": subURI},
	})
	_, _ = inW.Write(append(subReq, '\n'))
	if !scanner.Scan() || !strings.Contains(scanner.Text(), `"id":2`) {
		t.Fatalf("unexpected subscribe response")
	}

	// Give background SSE listener a brief moment to attach, then publish update.
	time.Sleep(80 * time.Millisecond)
	broker.Publish(model.ChangeEvent{Entity: "note", ID: note.ID, Action: "upsert"})

	if !scanner.Scan() {
		t.Fatalf("expected SSE-driven notifications/resources/updated")
	}
	if !strings.Contains(scanner.Text(), `"notifications/resources/updated"`) || !strings.Contains(scanner.Text(), subURI) {
		t.Fatalf("unexpected SSE notification: %s", scanner.Text())
	}

	_ = inW.Close()
	<-doneCh
}

func TestMCPStreamableHTTPGetSSENotificationsAndSecurity(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()

	broker := events.NewBroker()
	ops := noteops.NewService(st, broker)
	eng := mcp.NewEngine(ops, "0.3.0-test")
	h := mcp.NewHTTPHandler(eng)
	h.SetKeepaliveInterval(45 * time.Millisecond)

	noteA, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Streamable SSE Target",
		Content: "Initial SSE body",
	})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}
	noteB, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Unrelated SSE Note",
		Content: "Other body",
	})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}

	// 1. Loopback Host & Origin guardrails on GET /mcp
	badHostRec := httptest.NewRecorder()
	badHostReq := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	badHostReq.Host = "attacker.example:5230"
	badHostReq.Header.Set("Accept", "text/event-stream")
	h.ServeHTTP(badHostRec, badHostReq)
	if badHostRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host header on GET /mcp, got %d", badHostRec.Code)
	}

	badOriginRec := httptest.NewRecorder()
	badOriginReq := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	badOriginReq.Header.Set("Origin", "https://evil.example")
	badOriginReq.Header.Set("Accept", "text/event-stream")
	h.ServeHTTP(badOriginRec, badOriginReq)
	if badOriginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Origin on GET /mcp, got %d", badOriginRec.Code)
	}

	// 2. GET /mcp with unknown Mcp-Session-Id -> 404
	unknownRec := httptest.NewRecorder()
	unknownReq := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	unknownReq.Header.Set("Accept", "text/event-stream")
	unknownReq.Header.Set(mcp.HeaderSessionID, "nonexistent-session-id")
	h.ServeHTTP(unknownRec, unknownReq)
	if unknownRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown Mcp-Session-Id on GET /mcp, got %d", unknownRec.Code)
	}

	// 3. Start httptest.Server and establish session + resource subscription
	ts := httptest.NewServer(h)
	defer ts.Close()

	doPost := func(sid string, payload map[string]any) (string, mcp.RPCResponse) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if sid != "" {
			req.Header.Set(mcp.HeaderSessionID, sid)
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST /mcp: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("POST /mcp status=%d body=%s", resp.StatusCode, string(body))
		}
		var out mcp.RPCResponse
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if out.Error != nil {
			t.Fatalf("POST /mcp rpc error: %+v", out.Error)
		}
		return resp.Header.Get(mcp.HeaderSessionID), out
	}

	sid1, _ := doPost("", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if sid1 == "" {
		t.Fatal("expected Mcp-Session-Id from initialize")
	}

	subURI := "mote://notes/" + noteA.ID
	_, _ = doPost(sid1, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "resources/subscribe",
		"params":  map[string]any{"uri": subURI},
	})

	// Second session subscribed only to noteB (verifying strict per-session SSE isolation).
	sid2, _ := doPost("", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	_, _ = doPost(sid2, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "resources/subscribe",
		"params":  map[string]any{"uri": "mote://notes/" + noteB.ID},
	})

	sseCtx, sseCancel := context.WithTimeout(ctx, 4*time.Second)
	defer sseCancel()

	getReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/mcp", nil)
	if err != nil {
		t.Fatalf("NewRequest GET /mcp: %v", err)
	}
	getReq.Header.Set("Accept", "text/event-stream, application/json")
	getReq.Header.Set("Origin", "http://localhost:5173")
	getReq.Header.Set(mcp.HeaderSessionID, sid1)

	sseResp, err := ts.Client().Do(getReq)
	if err != nil {
		t.Fatalf("GET /mcp failed: %v", err)
	}
	defer sseResp.Body.Close()

	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on GET /mcp SSE, got %d", sseResp.StatusCode)
	}
	if ct := sseResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream Content-Type, got %q", ct)
	}
	if gotSID := sseResp.Header.Get(mcp.HeaderSessionID); gotSID != sid1 {
		t.Fatalf("expected echoed Mcp-Session-Id %q, got %q", sid1, gotSID)
	}

	type sseFrame struct {
		comment string
		event   string
		data    string
	}
	frames := make(chan sseFrame, 32)
	streamClosed := make(chan struct{})
	go func() {
		defer close(streamClosed)
		r := bufio.NewReader(sseResp.Body)
		var curEvent string
		var dataLines []string
		for {
			line, rErr := r.ReadString('\n')
			if len(line) > 0 {
				trimmed := strings.TrimRight(line, "\r\n")
				switch {
				case strings.HasPrefix(trimmed, ":"):
					frames <- sseFrame{comment: trimmed}
				case strings.HasPrefix(trimmed, "event:"):
					curEvent = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
				case strings.HasPrefix(trimmed, "data:"):
					dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "data:")))
				case trimmed == "":
					if curEvent != "" || len(dataLines) > 0 {
						frames <- sseFrame{event: curEvent, data: strings.Join(dataLines, "\n")}
						curEvent = ""
						dataLines = nil
					}
				}
			}
			if rErr != nil {
				return
			}
		}
	}()

	// Wait for at least one ": keepalive" comment to confirm periodic keepalives.
	sawKeepalive := false
	deadline := time.After(600 * time.Millisecond)
	for !sawKeepalive {
		select {
		case f := <-frames:
			if f.comment == ": keepalive" {
				sawKeepalive = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for ': keepalive' comment on GET /mcp SSE stream")
		}
	}

	// Publish change on noteB (subscribed only by sid2) -> sid1 MUST NOT receive it; then update noteA -> sid1 MUST receive it!
	broker.Publish(model.ChangeEvent{Entity: "note", ID: noteB.ID, Action: "upsert"})
	if _, err := ops.AppendNote(ctx, noteA.ID, "\nAppended over SSE check"); err != nil {
		t.Fatalf("AppendNote: %v", err)
	}

	waitNextMessage := func() map[string]any {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for {
			select {
			case f := <-frames:
				if f.comment != "" {
					continue
				}
				if f.event != "message" {
					t.Fatalf("expected SSE event: message, got %q (data=%s)", f.event, f.data)
				}
				var msg map[string]any
				if err := json.Unmarshal([]byte(f.data), &msg); err != nil {
					t.Fatalf("invalid JSON-RPC SSE payload %q: %v", f.data, err)
				}
				return msg
			case <-timeout:
				t.Fatal("timed out waiting for SSE event: message")
			}
		}
	}

	noteNotif := waitNextMessage()
	if noteNotif["jsonrpc"] != "2.0" || noteNotif["method"] != "notifications/resources/updated" {
		t.Fatalf("unexpected note notification: %+v", noteNotif)
	}
	noteParams, _ := noteNotif["params"].(map[string]any)
	if noteParams["uri"] != subURI {
		t.Fatalf("expected notification uri %q (and not noteB), got %+v", subURI, noteParams)
	}

	// Creating a comment on noteA must also push notifications/resources/updated over GET /mcp!
	if _, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: noteA.ID,
		Body:   "Verify comment push over GET /mcp SSE",
	}); err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}
	commentNotif := waitNextMessage()
	commentParams, _ := commentNotif["params"].(map[string]any)
	if commentNotif["method"] != "notifications/resources/updated" || commentParams["uri"] != subURI {
		t.Fatalf("unexpected comment notification: %+v", commentNotif)
	}

	// Cancel client request context and verify clean teardown.
	sseCancel()
	select {
	case <-streamClosed:
	case <-time.After(1 * time.Second):
		t.Fatal("GET /mcp SSE stream did not close cleanly after context cancellation")
	}
}

func TestMCPHTTPSessionDeleteAndEvictionCleanup(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()

	eng := mcp.NewEngine(noteops.NewService(st, events.NewBroker()), "0.3.0-test")
	h := mcp.NewHTTPHandler(eng)
	ts := httptest.NewServer(h)
	defer ts.Close()

	subscribeInNewSession := func(uri string) string {
		t.Helper()
		rec, resp := postMCP(t, h, "", map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "resources/subscribe",
			"params":  map[string]any{"uri": uri},
		})
		if rec.Code != http.StatusOK || resp.Error != nil {
			t.Fatalf("resources/subscribe failed: code=%d resp=%+v", rec.Code, resp)
		}
		sid := rec.Header().Get(mcp.HeaderSessionID)
		if sid == "" {
			t.Fatal("expected session ID on subscribe")
		}
		return sid
	}

	// 1. Explicit DELETE /mcp removes session subscriptions AND terminates open GET /mcp stream.
	sidDel := subscribeInNewSession("mote://notes/recent")
	_, _ = postMCP(t, h, sidDel, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "resources/subscribe",
		"params":  map[string]any{"uri": "mote://folders"},
	})
	if len(eng.SubscribedURIs(sidDel)) != 2 || eng.ActiveSubscriptionSessions() != 1 {
		t.Fatalf("expected 2 subscriptions in 1 active session, got uris=%v sessions=%d", eng.SubscribedURIs(sidDel), eng.ActiveSubscriptionSessions())
	}

	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/mcp", nil)
	sseReq.Header.Set("Accept", "text/event-stream")
	sseReq.Header.Set(mcp.HeaderSessionID, sidDel)
	sseResp, err := ts.Client().Do(sseReq)
	if err != nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /mcp failed: err=%v resp=%v", err, sseResp)
	}
	sseClosed := make(chan struct{})
	go func() {
		defer close(sseClosed)
		_, _ = io.Copy(io.Discard, sseResp.Body)
		_ = sseResp.Body.Close()
	}()

	delRec := httptest.NewRecorder()
	delReq := httptest.NewRequest(http.MethodDelete, "/mcp", nil)
	delReq.Header.Set(mcp.HeaderSessionID, sidDel)
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on DELETE /mcp, got %d", delRec.Code)
	}
	if len(eng.SubscribedURIs(sidDel)) != 0 || eng.ActiveSubscriptionSessions() != 0 {
		t.Fatalf("expected DELETE /mcp to clean up subscriptions, got uris=%v sessions=%d", eng.SubscribedURIs(sidDel), eng.ActiveSubscriptionSessions())
	}
	select {
	case <-sseClosed:
	case <-time.After(1 * time.Second):
		t.Fatal("expected DELETE /mcp to close active GET /mcp SSE stream")
	}

	// 2. Max-active-sessions eviction cleans up oldest session's subscriptions.
	h.SetSessionLimits(time.Hour, 2)
	sidOld := subscribeInNewSession("mote://notes/recent")
	time.Sleep(5 * time.Millisecond)
	sidMid := subscribeInNewSession("mote://folders")
	time.Sleep(5 * time.Millisecond)
	if eng.ActiveSubscriptionSessions() != 2 {
		t.Fatalf("expected 2 subscribed sessions, got %d", eng.ActiveSubscriptionSessions())
	}
	sidNew := subscribeInNewSession("mote://tags")

	if len(eng.SubscribedURIs(sidOld)) != 0 {
		t.Fatalf("expected evicted oldest session %q subscriptions to be removed, got %v", sidOld, eng.SubscribedURIs(sidOld))
	}
	if len(eng.SubscribedURIs(sidMid)) != 1 || len(eng.SubscribedURIs(sidNew)) != 1 || eng.ActiveSubscriptionSessions() != 2 {
		t.Fatalf("expected remaining 2 sessions to retain subscriptions, got mid=%v new=%v total=%d",
			eng.SubscribedURIs(sidMid), eng.SubscribedURIs(sidNew), eng.ActiveSubscriptionSessions())
	}

	// Clean up sidMid and sidNew via TTL expiry (both lazy isValidSession and createSession pruning).
	h.SetSessionLimits(35*time.Millisecond, 10)
	time.Sleep(60 * time.Millisecond)

	// Probing sidMid lazily expires it and must remove its subscriptions immediately.
	expiredRec, _ := postMCP(t, h, sidMid, map[string]any{"jsonrpc": "2.0", "id": 9, "method": "ping"})
	if expiredRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for TTL-expired session, got %d", expiredRec.Code)
	}
	if len(eng.SubscribedURIs(sidMid)) != 0 || eng.ActiveSubscriptionSessions() != 1 {
		t.Fatalf("expected lazy TTL expiry to remove sidMid subscriptions, got mid=%v active=%d", eng.SubscribedURIs(sidMid), eng.ActiveSubscriptionSessions())
	}

	// Creating a new session triggers pruneSessionsLocked, removing sidNew's stale subscriptions too.
	_, _ = postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if len(eng.SubscribedURIs(sidNew)) != 0 || eng.ActiveSubscriptionSessions() != 0 {
		t.Fatalf("expected TTL pruning on session creation to remove sidNew subscriptions, got new=%v active=%d",
			eng.SubscribedURIs(sidNew), eng.ActiveSubscriptionSessions())
	}
}

func TestMCPStdioBridgeNoteTitleAndShortPrefixSubscriptions(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = tmpDir
	_ = cfg.Finalize()

	st, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()

	broker := events.NewBroker()
	ops := noteops.NewService(st, broker)

	if _, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Projects/Mote"}); err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	noteEncodedTitle, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Architecture Deep Dive",
		Content: "Initial design doc.",
		Folder:  "Projects/Mote",
	})
	if err != nil {
		t.Fatalf("CreateNote encodedTitle: %v", err)
	}
	noteRawTitle, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Sprint Retro Notes",
		Content: "Initial retro items.",
	})
	if err != nil {
		t.Fatalf("CreateNote rawTitle: %v", err)
	}
	noteShortPrefix, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Prefix Watched Note",
		Content: "Initial prefix prose.",
	})
	if err != nil {
		t.Fatalf("CreateNote shortPrefix: %v", err)
	}
	noteUnrelated, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Unrelated Scratchpad",
		Content: "Noise.",
	})
	if err != nil {
		t.Fatalf("CreateNote unrelated: %v", err)
	}
	// Pick a guaranteed-unique short prefix across ALL test notes (UUIDv7 notes created in the same ms share the first 15 chars).
	shortPrefix := noteShortPrefix.ID[:24]
	otherIDs := []string{noteEncodedTitle.ID, noteRawTitle.ID, noteUnrelated.ID}
	for k := 16; k <= len(noteShortPrefix.ID); k++ {
		cand := noteShortPrefix.ID[:k]
		unique := true
		for _, oid := range otherIDs {
			if strings.HasPrefix(oid, cand) {
				unique = false
				break
			}
		}
		if unique {
			shortPrefix = cand
			break
		}
	}

	srv := server.New(server.Dependencies{
		Config:  cfg,
		Store:   st,
		Broker:  broker,
		NoteOps: ops,
		Version: "test",
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	bridgeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- mcp.RunStdioBridge(bridgeCtx, mcp.StdioConfig{ServerURL: ts.URL}, inR, outW, io.Discard)
		_ = outW.Close()
	}()

	scanner := bufio.NewScanner(outR)
	sendRPC := func(id int, method string, params any) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		_, _ = inW.Write(append(raw, '\n'))
		if !scanner.Scan() {
			t.Fatalf("missing response for id=%d method=%s", id, method)
		}
		if !strings.Contains(scanner.Text(), `"result"`) {
			t.Fatalf("expected success response for id=%d, got %s", id, scanner.Text())
		}
	}

	sendRPC(1, "initialize", map[string]any{"protocolVersion": mcp.ProtocolVersionLatest})

	uriEncodedTitle := "mote://notes/Architecture%20Deep%20Dive"
	uriFolderTitle := "mote://notes/Projects%2FMote%2FArchitecture%20Deep%20Dive"
	uriRawTitle := "mote://notes/Sprint Retro Notes"
	uriShortPrefix := "mote://notes/" + shortPrefix

	sendRPC(2, "resources/subscribe", map[string]any{"uri": uriEncodedTitle})
	sendRPC(3, "resources/subscribe", map[string]any{"uri": uriFolderTitle})
	sendRPC(4, "resources/subscribe", map[string]any{"uri": uriRawTitle})
	sendRPC(5, "resources/subscribe", map[string]any{"uri": uriShortPrefix})

	readNotifURI := func() string {
		t.Helper()
		if !scanner.Scan() {
			t.Fatal("expected notifications/resources/updated line on stdio bridge")
		}
		var notif struct {
			Method string `json:"method"`
			Params struct {
				URI string `json:"uri"`
			} `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &notif); err != nil {
			t.Fatalf("invalid notification JSON %q: %v", scanner.Text(), err)
		}
		if notif.Method != "notifications/resources/updated" {
			t.Fatalf("expected method notifications/resources/updated, got %q (%s)", notif.Method, scanner.Text())
		}
		return notif.Params.URI
	}

	// 1. Unrelated note event must NOT trigger any notification; encoded title & folder/title note MUST trigger both subscribed URIs!
	broker.Publish(model.ChangeEvent{Entity: "note", ID: noteUnrelated.ID, Action: "upsert"})
	broker.Publish(model.ChangeEvent{Entity: "note", ID: noteEncodedTitle.ID, Action: "upsert"})

	gotPair := map[string]bool{
		readNotifURI(): true,
		readNotifURI(): true,
	}
	if !gotPair[uriEncodedTitle] || !gotPair[uriFolderTitle] {
		t.Fatalf("expected notifications for %q and %q, got %v", uriEncodedTitle, uriFolderTitle, gotPair)
	}

	// 2. Comment event on raw-title note MUST fire exact subscribed raw-title URI!
	broker.Publish(model.ChangeEvent{Entity: "comment", ID: noteRawTitle.ID, Action: "upsert"})
	if got := readNotifURI(); got != uriRawTitle {
		t.Fatalf("expected notification for raw-title URI %q, got %q", uriRawTitle, got)
	}

	// 3. Renaming raw-title note must STILL match its cached canonical ID and emit the original subscribed URI!
	newTitle := "Sprint Retro Finalized"
	if _, err := ops.UpdateNote(ctx, noteRawTitle.ID, noteops.UpdateNoteInput{Title: &newTitle}); err != nil {
		t.Fatalf("UpdateNote rename: %v", err)
	}
	if got := readNotifURI(); got != uriRawTitle {
		t.Fatalf("expected notification after rename for subscribed URI %q, got %q", uriRawTitle, got)
	}

	// 4. Canonical UUID event for short-prefix subscribed note MUST fire exact short-prefix URI!
	broker.Publish(model.ChangeEvent{Entity: "note", ID: noteShortPrefix.ID, Action: "upsert"})
	if got := readNotifURI(); got != uriShortPrefix {
		t.Fatalf("expected notification for short-prefix URI %q, got %q", uriShortPrefix, got)
	}

	_ = inW.Close()
	if err := <-doneCh; err != nil {
		t.Fatalf("RunStdioBridge exited with error: %v", err)
	}
}



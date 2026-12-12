package desktop

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestHTMLBlockBridgeCSPAndDocumentStateSeeding(t *testing.T) {
	// HTMLBlockCSP must keep connect-src 'none' 100% intact.
	if !strings.Contains(HTMLBlockCSP, "connect-src 'none';") {
		t.Fatalf("HTMLBlockCSP must enforce connect-src 'none', got %q", HTMLBlockCSP)
	}

	tok := CurrentHTMLThemeTokens(false)

	// Empty / "{}" state omits __moteInitState so existing stateless output stays minimal.
	stateless := BuildSandboxedHTMLDocumentWithState("<div>Hello</div>", "{}", 3, tok)
	if strings.Contains(stateless, "__moteInitState") {
		t.Fatalf("expected stateless doc to omit __moteInitState:\n%s", stateless)
	}

	// Non-empty state seeds __moteInitState and escapes </script> breakout attempts.
	rawState := `{"filter":"Q4","checked":[1,3],"xss":"</script><script>alert(1)</script>"}`
	seeded := BuildSandboxedHTMLDocumentWithState("<div>Chart</div>", rawState, 9, tok)
	if !strings.Contains(seeded, "window.__moteGen=9;window.__moteInitState=") {
		t.Fatalf("expected __moteInitState seeded in <head>:\n%s", seeded)
	}
	if strings.Contains(seeded, "</script><script>alert(1)") {
		t.Fatalf("inline script breakout was not escaped:\n%s", seeded)
	}
	if !strings.Contains(seeded, `\u003c/script\u003e`) {
		t.Fatalf("expected escaped script tags in seeded JSON:\n%s", seeded)
	}

	// Preload JS exposes the full controlled window.mote bridge surface and FIFO title queue.
	for _, want := range []string{
		"window.mote = {",
		"getState:",
		"setState:",
		"navigate:",
		"queryCollection:",
		"onDataChange:",
		"onThemeChange:",
		"MAX_STATE_BYTES = 65536",
		"enqueueTitle('__mote_ipc:'",
		"enqueueTitle('__mote_p:'",
		"data-wikilink",
	} {
		if !strings.Contains(htmlBlockPreloadJS, want) {
			t.Fatalf("htmlBlockPreloadJS missing %q", want)
		}
	}
}

func TestParseIPCBridgeTitleAndStateLimits(t *testing.T) {
	// 1. Valid setState via base64url with Unicode payload.
	payload := `{"op":"setState","state":"{\"filter\":\"Q4\",\"label\":\"营收\"}"}`
	b64 := base64.RawURLEncoding.EncodeToString([]byte(payload))
	gen, msg, ok := ParseIPCBridgeTitle("__mote_ipc:14:" + b64)
	if !ok || gen != 14 || msg.Op != "setState" || msg.State != `{"filter":"Q4","label":"营收"}` {
		t.Fatalf("ParseIPCBridgeTitle(setState) = (%d, %+v, %v)", gen, msg, ok)
	}

	// 2. Rejects > 64 KiB serialized state.
	oversizedState := `{"blob":"` + strings.Repeat("a", MaxHTMLBlockStateBytes) + `"}`
	overPayload, _ := json.Marshal(HTMLIPCMessage{Op: "setState", State: oversizedState})
	if _, _, ok := ParseIPCBridgeTitle("__mote_ipc:2:" + base64.RawURLEncoding.EncodeToString(overPayload)); ok {
		t.Fatal("expected >64 KiB setState payload rejected")
	}

	// 3. Rejects malformed JSON state.
	badStatePayload, _ := json.Marshal(HTMLIPCMessage{Op: "setState", State: "{not-json"})
	if _, _, ok := ParseIPCBridgeTitle("__mote_ipc:2:" + base64.RawURLEncoding.EncodeToString(badStatePayload)); ok {
		t.Fatal("expected invalid JSON state rejected")
	}

	// 4. Valid navigate (mote:// and [[Wikilink]] with split).
	navPayload, _ := json.Marshal(HTMLIPCMessage{Op: "navigate", Target: "[[Design Spec#Goals]]", Split: true})
	gen, navMsg, ok := ParseIPCBridgeTitle("__mote_ipc:5:" + base64.RawURLEncoding.EncodeToString(navPayload))
	if !ok || gen != 5 || navMsg.Op != "navigate" || navMsg.Target != "[[Design Spec#Goals]]" || !navMsg.Split {
		t.Fatalf("ParseIPCBridgeTitle(navigate) = (%d, %+v, %v)", gen, navMsg, ok)
	}
	if !IsMoteInternalURL("mote://note/n_123") || IsMoteInternalURL("https://example.com") {
		t.Fatal("IsMoteInternalURL classification mismatch")
	}

	// 5. Valid queryCollection & JS response builder.
	qPayload, _ := json.Marshal(HTMLIPCMessage{
		Op:            "queryCollection",
		ReqID:         "q_1_99",
		CollectionRef: "col_tasks",
		View:          "Active",
		Limit:         25,
	})
	gen, qMsg, ok := ParseIPCBridgeTitle("__mote_ipc:8:" + base64.RawURLEncoding.EncodeToString(qPayload))
	if !ok || gen != 8 || qMsg.ReqID != "q_1_99" || qMsg.CollectionRef != "col_tasks" || qMsg.View != "Active" || qMsg.Limit != 25 {
		t.Fatalf("ParseIPCBridgeTitle(queryCollection) = (%d, %+v, %v)", gen, qMsg, ok)
	}

	okJS := buildQueryResolveJS("q_1_99", json.RawMessage(`[{"id":"r1","tag":"</script>"}]`), nil)
	if !strings.Contains(okJS, `window.__moteResolveQuery("q_1_99",true,`) || strings.Contains(okJS, "</script>") {
		t.Fatalf("unexpected buildQueryResolveJS success output: %s", okJS)
	}
	errJS := buildQueryResolveJS("q_1_99", nil, errors.New("collection not found"))
	if !strings.Contains(errJS, `window.__moteResolveQuery("q_1_99",false,"collection not found")`) {
		t.Fatalf("unexpected buildQueryResolveJS error output: %s", errJS)
	}
}

func TestHTMLBlockPoolBridgeDispatchAndLiveStateHashSync(t *testing.T) {
	var invalidated int
	pool := NewHTMLBlockPool(nil, func() { invalidated++ })
	defer pool.Close()

	var navTarget string
	var navSplit bool
	pool.SetBridgeCallbacks(HTMLBridgeCallbacks{
		Navigate: func(target string, split bool) {
			navTarget = target
			navSplit = split
		},
	})

	var persistedState string
	rawHTML := `<div id="app">Widget</div>`
	initHash := sumSHA256String(rawHTML)
	slot := &htmlLiveSlot{
		slotKey:       "ed1:note1:blk1",
		lastRawHTML:   rawHTML,
		lastStateJSON: "{}",
		lastHashSrc:   rawHTML,
		htmlHash:      initHash,
		widthBucket:   736,
		gen:           3,
		onSetState: func(next string) {
			persistedState = next
		},
	}
	pool.mu.Lock()
	pool.slots[slot.slotKey] = slot
	pool.setHeightLocked(htmlHeightKey{htmlHash: initHash, widthBucket: 736}, 184)
	pool.mu.Unlock()

	// Dispatch setState from slot gen=3: updates persistedState, preserves measured height across hash transition,
	// and matches contentHashLocked for the new (rawHTML, state) pair so the next frame does not reload the WebView.
	nextState := `{"tab":"metrics","page":2}`
	pool.handleIPCBridgeMessage(slot, 3, HTMLIPCMessage{
		Op:    "setState",
		State: nextState,
	})
	if persistedState != nextState {
		t.Fatalf("persistedState = %q, want %q", persistedState, nextState)
	}
	if invalidated == 0 {
		t.Fatal("expected pool invalidate callback after setState")
	}

	pool.mu.Lock()
	gotHash, hashOK := pool.contentHashLocked(slot.slotKey, htmlHashSource(rawHTML, nextState))
	carriedH, hasH := pool.getHeightLocked(htmlHeightKey{htmlHash: gotHash, widthBucket: 736})
	slotHash := slot.htmlHash
	pool.mu.Unlock()
	if !hashOK || gotHash != slotHash {
		t.Fatalf("expected live slot hash synced without reload mismatch: ok=%v got=%x slot=%x", hashOK, gotHash, slotHash)
	}
	if !hasH || carriedH != 184 {
		t.Fatalf("expected measured height 184 carried over to new state hash, got (%v, %v)", carriedH, hasH)
	}

	// Stale generation IPC messages must be ignored.
	pool.handleIPCBridgeMessage(slot, 2, HTMLIPCMessage{
		Op:     "navigate",
		Target: "mote://note/stale",
		Split:  true,
	})
	if navTarget != "" {
		t.Fatalf("expected stale generation navigate ignored, got %q", navTarget)
	}

	// Current generation navigate dispatches cleanly.
	pool.handleIPCBridgeMessage(slot, 3, HTMLIPCMessage{
		Op:     "navigate",
		Target: "mote://note/n_target",
		Split:  true,
	})
	if navTarget != "mote://note/n_target" || !navSplit {
		t.Fatalf("navigate callback = (%q, %v), want (mote://note/n_target, true)", navTarget, navSplit)
	}

	// NotifyWorkspaceChanged is safe when slots have nil WebViews in headless tests.
	pool.NotifyWorkspaceChanged()
}

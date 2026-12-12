package desktop

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/egoist/mygo"
)

const (
	htmlIPCTitlePrefix = "__mote_ipc:"
	// MaxHTMLBlockStateBytes caps persisted per-block JSON state at 64 KiB.
	MaxHTMLBlockStateBytes = 64 * 1024
)

// HTMLBridgeCallbacks wires controlled host operations for `window.mote` inside sandboxed HTML blocks.
// All callbacks are optional (nil-safe) while `HTMLBlockCSP` (`connect-src 'none'`) stays strictly enforced.
type HTMLBridgeCallbacks struct {
	// Navigate opens an internal Mote target (`mote://...`, note ID, or `[[Title]]`).
	// When split is true, the host opens the target in Split View if supported.
	Navigate func(target string, split bool)
	// QueryCollection executes a read-only workspace Collection query and returns JSON data.
	QueryCollection func(ref, view string, limit int) (json.RawMessage, error)
}

// HTMLIPCMessage represents a single WebView -> Go IPC message transported over queued `document.title` updates.
type HTMLIPCMessage struct {
	Op            string `json:"op"`
	State         string `json:"state,omitempty"`
	Target        string `json:"target,omitempty"`
	Split         bool   `json:"split,omitempty"`
	ReqID         string `json:"reqId,omitempty"`
	CollectionRef string `json:"collectionRef,omitempty"`
	View          string `json:"view,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

// ValidateHTMLBlockStateJSON validates that raw is valid JSON within the 64 KiB limit.
func ValidateHTMLBlockStateJSON(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "{}", true
	}
	if len(trimmed) > MaxHTMLBlockStateBytes || !json.Valid([]byte(trimmed)) {
		return "", false
	}
	return trimmed, true
}

func canonicalHTMLState(raw string) string {
	norm, ok := ValidateHTMLBlockStateJSON(raw)
	if !ok || norm == "" || norm == "{}" {
		return "{}"
	}
	return norm
}

func htmlHashSource(rawHTML, canonState string) string {
	if canonState == "" || canonState == "{}" {
		return rawHTML
	}
	return rawHTML + "\x00__mote_state:" + canonState
}

// EscapeJSONForInlineScript escapes `<`, `>`, `&`, U+2028, and U+2029 in validated JSON
// so user state values containing `</script>` can never break out of an inline `<script>` tag.
func EscapeJSONForInlineScript(validJSON string) string {
	norm, ok := ValidateHTMLBlockStateJSON(validJSON)
	if !ok {
		return "{}"
	}
	r := strings.NewReplacer(
		"<", `\u003c`,
		">", `\u003e`,
		"&", `\u0026`,
		"\u2028", `\u2028`,
		"\u2029", `\u2029`,
	)
	return r.Replace(norm)
}

// IsMoteInternalURL reports whether raw is an internal `mote://` navigation URL.
func IsMoteInternalURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	return len(trimmed) > len("mote://") && strings.EqualFold(trimmed[:len("mote://")], "mote://")
}

// ParseIPCBridgeTitle parses a WebView IPC title of the form `__mote_ipc:<gen>:<encodedPayload>`.
// Supports base64url (unpadded or padded), URI percent-encoded JSON, and raw JSON payloads.
func ParseIPCBridgeTitle(title string) (gen uint64, msg HTMLIPCMessage, ok bool) {
	if !strings.HasPrefix(title, htmlIPCTitlePrefix) {
		return 0, HTMLIPCMessage{}, false
	}
	rest := title[len(htmlIPCTitlePrefix):]
	sep := strings.IndexByte(rest, ':')
	if sep <= 0 || sep+1 >= len(rest) {
		return 0, HTMLIPCMessage{}, false
	}
	var g uint64
	for i := 0; i < sep; i++ {
		ch := rest[i]
		if ch < '0' || ch > '9' {
			return 0, HTMLIPCMessage{}, false
		}
		g = g*10 + uint64(ch-'0')
	}
	if g == 0 {
		return 0, HTMLIPCMessage{}, false
	}
	encoded := rest[sep+1:]
	payloadBytes, decOK := decodeIPCBridgePayload(encoded)
	if !decOK {
		return 0, HTMLIPCMessage{}, false
	}
	var parsed HTMLIPCMessage
	if err := json.Unmarshal(payloadBytes, &parsed); err != nil {
		return 0, HTMLIPCMessage{}, false
	}
	parsed.Op = strings.TrimSpace(parsed.Op)
	switch parsed.Op {
	case "setState":
		norm, valid := ValidateHTMLBlockStateJSON(parsed.State)
		if !valid {
			return 0, HTMLIPCMessage{}, false
		}
		parsed.State = norm
	case "navigate":
		parsed.Target = strings.TrimSpace(parsed.Target)
		if parsed.Target == "" {
			return 0, HTMLIPCMessage{}, false
		}
	case "queryCollection":
		parsed.ReqID = strings.TrimSpace(parsed.ReqID)
		parsed.CollectionRef = strings.TrimSpace(parsed.CollectionRef)
		if parsed.ReqID == "" || parsed.CollectionRef == "" {
			return 0, HTMLIPCMessage{}, false
		}
	default:
		return 0, HTMLIPCMessage{}, false
	}
	return g, parsed, true
}

func decodeIPCBridgePayload(encoded string) ([]byte, bool) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return nil, false
	}
	if strings.HasPrefix(trimmed, "{") {
		return []byte(trimmed), true
	}
	if strings.Contains(trimmed, "%") {
		if unescaped, err := url.PathUnescape(trimmed); err == nil && strings.HasPrefix(strings.TrimSpace(unescaped), "{") {
			return []byte(unescaped), true
		}
	}
	if b, err := base64.RawURLEncoding.DecodeString(trimmed); err == nil {
		return b, true
	}
	if b, err := base64.URLEncoding.DecodeString(trimmed); err == nil {
		return b, true
	}
	if b, err := base64.RawStdEncoding.DecodeString(trimmed); err == nil {
		return b, true
	}
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return b, true
	}
	return nil, false
}

func buildQueryResolveJS(reqID string, data json.RawMessage, queryErr error) string {
	reqJSON, err := json.Marshal(reqID)
	if err != nil {
		return ""
	}
	if queryErr != nil {
		errJSON, _ := json.Marshal(queryErr.Error())
		return fmt.Sprintf("if(window.__moteResolveQuery)window.__moteResolveQuery(%s,false,%s);", string(reqJSON), string(errJSON))
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		trimmed = "null"
	} else {
		trimmed = EscapeJSONForInlineScript(trimmed)
	}
	return fmt.Sprintf("if(window.__moteResolveQuery)window.__moteResolveQuery(%s,true,%s);", string(reqJSON), trimmed)
}

// SetBridgeCallbacks registers or updates the optional host callbacks backing `window.mote`.
func (p *HTMLBlockPool) SetBridgeCallbacks(cb HTMLBridgeCallbacks) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.bridge = cb
	p.mu.Unlock()
}

// BridgeCallbacks returns the currently registered `window.mote` bridge callbacks.
func (p *HTMLBlockPool) BridgeCallbacks() HTMLBridgeCallbacks {
	if p == nil {
		return HTMLBridgeCallbacks{}
	}
	p.mu.Lock()
	cb := p.bridge
	p.mu.Unlock()
	return cb
}

// NotifyWorkspaceChanged notifies all currently mounted live HTML block WebViews via
// `window.mote.onDataChange` listeners so collection-backed widgets auto-refresh when records change.
func (p *HTMLBlockPool) NotifyWorkspaceChanged() {
	if p == nil {
		return
	}
	type targetSlot struct {
		sl  *htmlLiveSlot
		wv  *mygo.WebView
		gen uint64
	}
	p.mu.Lock()
	if p.closed || len(p.slots) == 0 {
		p.mu.Unlock()
		return
	}
	targets := make([]targetSlot, 0, len(p.slots))
	for _, sl := range p.slots {
		if sl == nil || sl.wv == nil || sl.wv.IsDestroyed() || sl.gen == 0 {
			continue
		}
		targets = append(targets, targetSlot{sl: sl, wv: sl.wv, gen: sl.gen})
	}
	if len(targets) == 0 || !p.tryEnterBgLocked() {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()

	go func() {
		defer p.bgWG.Done()
		for _, t := range targets {
			if p.isClosed() || t.wv == nil || t.wv.IsDestroyed() {
				continue
			}
			p.mu.Lock()
			stale := p.closed || t.sl.wv != t.wv || t.sl.gen != t.gen
			p.mu.Unlock()
			if stale {
				continue
			}
			_, _ = t.wv.Page().Eval("if(window.__moteNotifyDataChange)window.__moteNotifyDataChange();")
			p.mu.Lock()
			if !p.closed && t.sl.wv == t.wv && t.sl.gen == t.gen && !t.wv.IsDestroyed() {
				t.sl.snapshotFreshSet = false
				p.scheduleSnapshotLocked(t.sl)
			}
			p.mu.Unlock()
		}
	}()
}

func (p *HTMLBlockPool) dispatchNavigateTarget(target string, split bool) {
	if p == nil {
		return
	}
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return
	}
	p.mu.Lock()
	nav := p.bridge.Navigate
	inv := p.invalidate
	p.mu.Unlock()
	if nav != nil {
		nav(trimmed, split)
		if inv != nil {
			inv()
		}
	}
}

func (p *HTMLBlockPool) handleIPCBridgeMessage(sl *htmlLiveSlot, gen uint64, msg HTMLIPCMessage) {
	if p == nil || sl == nil {
		return
	}
	switch msg.Op {
	case "setState":
		canon := canonicalHTMLState(msg.State)
		p.mu.Lock()
		if p.closed || sl.gen == 0 || sl.gen != gen {
			p.mu.Unlock()
			return
		}
		rawHTML := sl.lastRawHTML
		slotKey := sl.slotKey
		onSetState := sl.onSetState
		inv := p.invalidate
		p.mu.Unlock()

		nextHash := sumSHA256String(htmlHashSource(rawHTML, canon))

		p.mu.Lock()
		if p.closed || sl.gen == 0 || sl.gen != gen {
			p.mu.Unlock()
			return
		}
		oldHKey := htmlHeightKey{htmlHash: sl.htmlHash, widthBucket: sl.widthBucket}
		newHKey := htmlHeightKey{htmlHash: nextHash, widthBucket: sl.widthBucket}
		if curH, ok := p.heights[oldHKey]; ok && curH >= htmlMinHeightDIP {
			if _, exists := p.heights[newHKey]; !exists {
				p.setHeightLocked(newHKey, curH)
			}
		}
		if curR, ok := p.radii[oldHKey]; ok && hasAnyCornerRadius(curR) {
			if _, exists := p.radii[newHKey]; !exists {
				p.setRadiiLocked(newHKey, curR)
			}
		}
		hashSrc := htmlHashSource(rawHTML, canon)
		sl.lastStateJSON = canon
		sl.lastHashSrc = hashSrc
		sl.htmlHash = nextHash
		sl.isDynamic = true
		sl.snapshotFreshSet = false
		p.putHashCacheLocked(slotKey, hashSrc, nextHash)
		if sl.measured && sl.painted && sl.loadFinished && !sl.loadFailed {
			p.scheduleSnapshotLocked(sl)
		}
		p.mu.Unlock()

		if onSetState != nil {
			persisted := canon
			if persisted == "{}" {
				persisted = ""
			}
			onSetState(persisted)
		}
		if inv != nil {
			inv()
		}

	case "navigate":
		p.mu.Lock()
		valid := !p.closed && sl.gen != 0 && sl.gen == gen
		p.mu.Unlock()
		if !valid {
			return
		}
		p.dispatchNavigateTarget(msg.Target, msg.Split)

	case "queryCollection":
		p.mu.Lock()
		if p.closed || sl.gen == 0 || sl.gen != gen || sl.wv == nil || sl.wv.IsDestroyed() {
			p.mu.Unlock()
			return
		}
		wv := sl.wv
		queryFn := p.bridge.QueryCollection
		if !p.tryEnterBgLocked() {
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()

		go func() {
			defer p.bgWG.Done()
			var (
				resJSON json.RawMessage
				err     error
			)
			if queryFn == nil {
				err = errors.New("collection query bridge not configured")
			} else {
				resJSON, err = queryFn(msg.CollectionRef, msg.View, msg.Limit)
			}
			if p.isClosed() || wv == nil || wv.IsDestroyed() {
				return
			}
			p.mu.Lock()
			stale := p.closed || sl.wv != wv || sl.gen != gen
			p.mu.Unlock()
			if stale {
				return
			}
			js := buildQueryResolveJS(msg.ReqID, resJSON, err)
			if js != "" {
				_, _ = wv.Page().Eval(js)
			}
			p.mu.Lock()
			if !p.closed && sl.wv == wv && sl.gen == gen && !wv.IsDestroyed() {
				sl.snapshotFreshSet = false
				p.scheduleSnapshotLocked(sl)
			}
			p.mu.Unlock()
		}()
	}
}

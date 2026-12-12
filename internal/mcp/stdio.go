package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/model"
)

var (
	errHTTPTransport   = errors.New("mcp http transport unreachable")
	errSessionNotFound = errors.New("mcp session not found")
)

// StdioConfig configures the `mote mcp` stdio-to-Streamable-HTTP bridge.
type StdioConfig struct {
	ServerURL  string
	Token      string
	HTTPClient *http.Client
}

// StdioAutoConfig configures `mote mcp` automatic dual-mode routing:
// forward to a live local HTTP /mcp server when running (for live SSE desktop sync),
// or lazily open an in-process SQLite WAL Engine when offline (including mid-session app shutdown).
type StdioAutoConfig struct {
	ResolveServerURL func(ctx context.Context) (string, bool)
	OpenDirectEngine func(ctx context.Context) (*Engine, func(), error)
	Token            string
	HTTPClient       *http.Client
}

// safeJSONLineWriter serializes JSON-RPC responses and asynchronous notifications
// onto out so concurrent notifications never interleave bytes mid-line.
type safeJSONLineWriter struct {
	mu      sync.Mutex
	out     io.Writer
	hold    bool
	pending [][]byte
}

func newSafeJSONLineWriter(out io.Writer) *safeJSONLineWriter {
	return &safeJSONLineWriter{out: out}
}

func (w *safeJSONLineWriter) beginRequest() {
	w.mu.Lock()
	w.hold = true
	w.mu.Unlock()
}

func (w *safeJSONLineWriter) endRequestWithResponse(resp []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hold = false
	if len(resp) > 0 {
		if err := writeCompactJSONLine(w.out, resp); err != nil {
			w.pending = nil
			return err
		}
	}
	for _, note := range w.pending {
		if err := writeCompactJSONLine(w.out, note); err != nil {
			w.pending = nil
			return err
		}
	}
	w.pending = w.pending[:0]
	return nil
}

func (w *safeJSONLineWriter) writeNotification(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hold {
		cp := make([]byte, len(raw))
		copy(cp, raw)
		w.pending = append(w.pending, cp)
		return nil
	}
	return writeCompactJSONLine(w.out, raw)
}

func (w *safeJSONLineWriter) writeLine(raw []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return writeCompactJSONLine(w.out, raw)
}

// RunStdioDirect reads newline-delimited JSON-RPC 2.0 messages from in, processes them in-process
// via engine.HandleMessage (zero HTTP/network dependency), writes single-line responses to out,
// and streams notifications/resources/updated when attached to an in-process events.Broker.
func RunStdioDirect(ctx context.Context, engine *Engine, in io.Reader, out io.Writer, errOut io.Writer) error {
	if engine == nil {
		return fmt.Errorf("mcp engine is required")
	}

	directCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	lw := newSafeJSONLineWriter(out)

	var wg sync.WaitGroup
	if broker := engine.Broker(); broker != nil {
		evCh, unsub := broker.Subscribe()
		defer unsub()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-directCtx.Done():
					return
				case ev, open := <-evCh:
					if !open {
						return
					}
					matched := engine.MatchingSubscribedURIs(directCtx, DefaultStdioSessionID, ev)
					for _, uri := range matched {
						notif, err := buildResourceUpdatedNotification(uri)
						if err == nil {
							_ = lw.writeNotification(notif)
						}
					}
				}
			}
		}()
	}
	defer func() {
		cancel()
		wg.Wait()
	}()

	reader := bufio.NewReaderSize(in, 64*1024)
	for {
		select {
		case <-directCtx.Done():
			return nil
		default:
		}

		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			lw.beginRequest()
			respBytes := engine.HandleMessage(directCtx, trimmed)
			if err := lw.endRequestWithResponse(respBytes); err != nil {
				return err
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if errOut != nil {
				_, _ = fmt.Fprintf(errOut, "mote mcp: read error: %v\n", readErr)
			}
			return readErr
		}
	}
}

// bridgeSubWatcher tracks subscribed resource URIs (and their resolved canonical entity IDs)
// in HTTP bridge mode and listens to <serverURL>/api/v1/events (falling back to GET <serverURL>/mcp)
// to emit notifications/resources/updated over stdio.
type bridgeSubWatcher struct {
	mu        sync.RWMutex
	uris      map[string]string // subscribedURI -> canonical entity ID ("" if not applicable/unresolved)
	serverURL string
	sessionID string
	token     string
	transport http.RoundTripper
	lw        *safeJSONLineWriter

	sseCancel context.CancelFunc
	sseWG     sync.WaitGroup
}

func newBridgeSubWatcher(token string, baseClient *http.Client, lw *safeJSONLineWriter) *bridgeSubWatcher {
	var rt http.RoundTripper
	if baseClient != nil {
		rt = baseClient.Transport
	}
	return &bridgeSubWatcher{
		uris:      make(map[string]string),
		token:     token,
		transport: rt,
		lw:        lw,
	}
}

func (bw *bridgeSubWatcher) snapshotURIs() []string {
	bw.mu.RLock()
	if len(bw.uris) == 0 {
		bw.mu.RUnlock()
		return nil
	}
	out := make([]string, 0, len(bw.uris))
	for u := range bw.uris {
		out = append(out, u)
	}
	bw.mu.RUnlock()
	sort.Strings(out)
	return out
}

func (bw *bridgeSubWatcher) snapshotSubscriptions() map[string]string {
	bw.mu.RLock()
	if len(bw.uris) == 0 {
		bw.mu.RUnlock()
		return nil
	}
	out := make(map[string]string, len(bw.uris))
	for u, cid := range bw.uris {
		out[u] = cid
	}
	bw.mu.RUnlock()
	return out
}

func (bw *bridgeSubWatcher) currentSessionID() string {
	bw.mu.RLock()
	sid := bw.sessionID
	bw.mu.RUnlock()
	return sid
}

func (bw *bridgeSubWatcher) hasUnresolvedNoteURIs() bool {
	bw.mu.RLock()
	defer bw.mu.RUnlock()
	for u, cid := range bw.uris {
		if cid != "" {
			continue
		}
		if _, isNote := extractNoteRefFromURI(u); isNote {
			return true
		}
	}
	return false
}

func (bw *bridgeSubWatcher) resolveUnresolvedNoteURIs(ctx context.Context, serverURL string) {
	bw.mu.RLock()
	var pending []string
	for u, cid := range bw.uris {
		if cid != "" {
			continue
		}
		if _, isNote := extractNoteRefFromURI(u); isNote {
			pending = append(pending, u)
		}
	}
	bw.mu.RUnlock()
	if len(pending) == 0 {
		return
	}

	resolved := make(map[string]string, len(pending))
	for _, u := range pending {
		if cid := bw.resolveSubscribedURI(ctx, serverURL, u); cid != "" {
			resolved[u] = cid
		}
	}
	if len(resolved) == 0 {
		return
	}

	bw.mu.Lock()
	for u, cid := range resolved {
		if cur, ok := bw.uris[u]; ok && cur == "" {
			bw.uris[u] = cid
		}
	}
	bw.mu.Unlock()
}

type subMutation struct {
	subscribe bool
	uri       string
}

func parseSuccessfulSubscriptionMutations(reqBytes, respBytes []byte) []subMutation {
	reqTrim := bytes.TrimSpace(reqBytes)
	respTrim := bytes.TrimSpace(respBytes)
	if len(reqTrim) == 0 || len(respTrim) == 0 {
		return nil
	}

	extractURI := func(rawParams json.RawMessage) string {
		var p struct {
			URI string `json:"uri"`
		}
		if json.Unmarshal(rawParams, &p) != nil {
			return ""
		}
		return strings.TrimSpace(p.URI)
	}

	if reqTrim[0] == '[' {
		var reqs []RPCRequest
		var resps []RPCResponse
		if json.Unmarshal(reqTrim, &reqs) != nil || json.Unmarshal(respTrim, &resps) != nil {
			return nil
		}
		okIDs := make(map[string]bool, len(resps))
		for _, r := range resps {
			if r.Error == nil && len(r.ID) > 0 {
				okIDs[string(bytes.TrimSpace(r.ID))] = true
			}
		}
		var out []subMutation
		for _, req := range reqs {
			if req.Method != "resources/subscribe" && req.Method != "resources/unsubscribe" {
				continue
			}
			if !okIDs[string(bytes.TrimSpace(req.ID))] {
				continue
			}
			if uri := extractURI(req.Params); uri != "" {
				out = append(out, subMutation{
					subscribe: req.Method == "resources/subscribe",
					uri:       uri,
				})
			}
		}
		return out
	}

	var req RPCRequest
	if json.Unmarshal(reqTrim, &req) != nil {
		return nil
	}
	if req.Method != "resources/subscribe" && req.Method != "resources/unsubscribe" {
		return nil
	}
	var resp RPCResponse
	if json.Unmarshal(respTrim, &resp) != nil || resp.Error != nil {
		return nil
	}
	uri := extractURI(req.Params)
	if uri == "" {
		return nil
	}
	return []subMutation{{
		subscribe: req.Method == "resources/subscribe",
		uri:       uri,
	}}
}

func (bw *bridgeSubWatcher) recordIfSubscriptionChange(parentCtx context.Context, serverURL, sessionID string, reqBytes, respBytes []byte) {
	mutations := parseSuccessfulSubscriptionMutations(reqBytes, respBytes)
	if len(mutations) == 0 {
		if sessionID != "" {
			bw.mu.Lock()
			bw.sessionID = sessionID
			bw.mu.Unlock()
		}
		return
	}

	resolvedIDs := make(map[string]string, len(mutations))
	for _, m := range mutations {
		if m.subscribe {
			resolvedIDs[m.uri] = bw.resolveSubscribedURI(parentCtx, serverURL, m.uri)
		}
	}

	bw.mu.Lock()
	for _, m := range mutations {
		if m.subscribe {
			bw.uris[m.uri] = resolvedIDs[m.uri]
		} else {
			delete(bw.uris, m.uri)
		}
	}
	if sessionID != "" {
		bw.sessionID = sessionID
	}
	hasSubs := len(bw.uris) > 0
	urlChanged := bw.serverURL != serverURL
	bw.serverURL = serverURL
	needStart := hasSubs && (bw.sseCancel == nil || urlChanged)
	needStop := !hasSubs && bw.sseCancel != nil
	var oldCancel context.CancelFunc
	if needStop || (needStart && bw.sseCancel != nil) {
		oldCancel = bw.sseCancel
		bw.sseCancel = nil
	}
	var sseCtx context.Context
	if needStart {
		sseCtx, bw.sseCancel = context.WithCancel(parentCtx)
	}
	bw.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if needStart {
		readyCh := make(chan struct{})
		bw.sseWG.Add(1)
		go func(targetURL string) {
			defer bw.sseWG.Done()
			bw.streamSSELoop(sseCtx, targetURL, readyCh)
		}(serverURL)

		select {
		case <-readyCh:
		case <-parentCtx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
}

type bridgeNoteSummary struct {
	ID         string `json:"id"`
	ShortID    string `json:"short_id"`
	Title      string `json:"title"`
	FolderPath string `json:"folder_path"`
	DeletedAt  *int64 `json:"deleted_at"`
}

func (bw *bridgeSubWatcher) resolveSubscribedURI(ctx context.Context, serverURL, uri string) string {
	rawRef, ok := extractNoteRefFromURI(uri)
	if !ok {
		return ""
	}
	if isCanonicalUUID(rawRef) {
		return strings.ToLower(rawRef)
	}
	if strings.TrimSpace(serverURL) == "" {
		return ""
	}
	return bw.resolveNoteCanonicalIDOverHTTP(ctx, strings.TrimRight(strings.TrimSpace(serverURL), "/"), rawRef)
}

func (bw *bridgeSubWatcher) resolveNoteCanonicalIDOverHTTP(ctx context.Context, baseURL, rawRef string) string {
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	httpClient := &http.Client{
		Timeout:   3 * time.Second,
		Transport: bw.transport,
	}

	doJSONGet := func(targetURL string) (int, []byte, error) {
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Accept", "application/json")
		if bw.token != "" {
			req.Header.Set("Authorization", "Bearer "+bw.token)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		body, rErr := io.ReadAll(io.LimitReader(resp.Body, maxMCPBodyBytes))
		return resp.StatusCode, body, rErr
	}

	// Step 1: Fast direct lookup via GET /api/v1/notes/<ref> (resolves UUIDs, unique short ID prefixes,
	// and any server endpoint that resolves direct note references).
	if !strings.Contains(rawRef, "/") {
		status, body, err := doJSONGet(baseURL + "/api/v1/notes/" + url.PathEscape(rawRef))
		if err == nil && status == http.StatusOK {
			var single struct {
				ID   string `json:"id"`
				Note *struct {
					ID string `json:"id"`
				} `json:"note"`
			}
			if json.Unmarshal(body, &single) == nil {
				if id := strings.TrimSpace(single.ID); id != "" {
					return id
				}
				if single.Note != nil {
					if id := strings.TrimSpace(single.Note.ID); id != "" {
						return id
					}
				}
			}
		}
	}

	// Step 2: Paginated note catalog lookup via GET /api/v1/notes (resolves note titles,
	// "Folder/Title" paths, and short ID prefixes when only the list endpoint is available).
	const (
		pageLimit = 500
		maxPages  = 20
	)
	var allNotes []bridgeNoteSummary
	offset := 0
	for page := 0; page < maxPages; page++ {
		listURL := baseURL + "/api/v1/notes?limit=" + strconv.Itoa(pageLimit) + "&offset=" + strconv.Itoa(offset)
		status, body, err := doJSONGet(listURL)
		if err != nil || status != http.StatusOK {
			break
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 {
			break
		}
		if trimmed[0] == '[' {
			var arr []bridgeNoteSummary
			if json.Unmarshal(trimmed, &arr) == nil {
				allNotes = append(allNotes, arr...)
			}
			break
		}
		var pageRes struct {
			Notes   []bridgeNoteSummary `json:"notes"`
			HasMore bool                `json:"has_more"`
		}
		if json.Unmarshal(trimmed, &pageRes) != nil {
			break
		}
		allNotes = append(allNotes, pageRes.Notes...)
		if !pageRes.HasMore || len(pageRes.Notes) == 0 {
			break
		}
		offset += len(pageRes.Notes)
	}

	return matchNoteSummariesByRefOrTitle(allNotes, rawRef)
}

func matchNoteSummariesByRefOrTitle(notes []bridgeNoteSummary, ref string) string {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" || len(notes) == 0 {
		return ""
	}
	lower := strings.ToLower(trimmed)

	// 1. Exact UUID or ShortID match.
	for _, n := range notes {
		id := strings.TrimSpace(n.ID)
		if id != "" && strings.EqualFold(id, trimmed) {
			return id
		}
	}
	var shortMatches []string
	for _, n := range notes {
		id := strings.TrimSpace(n.ID)
		if id != "" && n.ShortID != "" && strings.EqualFold(strings.TrimSpace(n.ShortID), trimmed) {
			shortMatches = append(shortMatches, id)
		}
	}
	if len(shortMatches) == 1 {
		return shortMatches[0]
	}

	// 2. Unique UUID prefix match.
	var prefixMatches []string
	for _, n := range notes {
		id := strings.TrimSpace(n.ID)
		if id != "" && strings.HasPrefix(strings.ToLower(id), lower) {
			prefixMatches = append(prefixMatches, id)
		}
	}
	if len(prefixMatches) == 1 {
		return prefixMatches[0]
	}
	if len(prefixMatches) > 1 {
		return ""
	}

	// 3. Unique active "FolderPath/Title" match.
	norm := strings.Trim(trimmed, "/")
	if strings.Contains(norm, "/") {
		var pathMatches []string
		for _, n := range notes {
			id := strings.TrimSpace(n.ID)
			title := strings.TrimSpace(n.Title)
			fp := strings.Trim(strings.TrimSpace(n.FolderPath), "/")
			if id == "" || n.DeletedAt != nil || title == "" || fp == "" {
				continue
			}
			if strings.EqualFold(fp+"/"+title, norm) {
				pathMatches = append(pathMatches, id)
			}
		}
		if len(pathMatches) == 1 {
			return pathMatches[0]
		}
		if len(pathMatches) > 1 {
			return ""
		}
	}

	// 4. Unique active case-insensitive Title match.
	var titleMatches []string
	for _, n := range notes {
		id := strings.TrimSpace(n.ID)
		if id == "" || n.DeletedAt != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(n.Title), trimmed) {
			titleMatches = append(titleMatches, id)
		}
	}
	if len(titleMatches) == 1 {
		return titleMatches[0]
	}
	return ""
}

func (bw *bridgeSubWatcher) close() {
	bw.mu.Lock()
	cancel := bw.sseCancel
	bw.sseCancel = nil
	bw.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	bw.sseWG.Wait()
}

func (bw *bridgeSubWatcher) openSSEStream(ctx context.Context, client *http.Client, endpoint string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if bw.token != "" {
		req.Header.Set("Authorization", "Bearer "+bw.token)
	}
	if sid := bw.currentSessionID(); sid != "" {
		req.Header.Set(HeaderSessionID, sid)
	}
	return client.Do(req)
}

func (bw *bridgeSubWatcher) streamSSELoop(ctx context.Context, serverURL string, readyCh chan struct{}) {
	var readyOnce sync.Once
	markReady := func() {
		readyOnce.Do(func() {
			if readyCh != nil {
				close(readyCh)
			}
		})
	}
	defer markReady()

	base := strings.TrimRight(serverURL, "/")
	eventsEndpoint := base + "/api/v1/events"
	mcpEndpoint := base + "/mcp"
	streamClient := &http.Client{Timeout: 0, Transport: bw.transport}

	for {
		if ctx.Err() != nil {
			return
		}
		resp, err := bw.openSSEStream(ctx, streamClient, eventsEndpoint)
		if err == nil && resp.StatusCode == http.StatusNotFound {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			resp, err = bw.openSSEStream(ctx, streamClient, mcpEndpoint)
		}
		if err != nil {
			markReady()
			if ctx.Err() != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
				continue
			}
		}
		if resp.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			markReady()
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
				continue
			}
		}

		markReady()

		reader := bufio.NewReaderSize(resp.Body, 16*1024)
		var (
			evName  string
			dataBuf strings.Builder
		)
		for {
			line, rErr := reader.ReadString('\n')
			if len(line) > 0 {
				trimmed := strings.TrimRight(line, "\r\n")
				switch {
				case trimmed == "":
					raw := strings.TrimSpace(dataBuf.String())
					cur := evName
					evName = ""
					dataBuf.Reset()
					if raw != "" {
						switch cur {
						case "", "change":
							var ev model.ChangeEvent
							if json.Unmarshal([]byte(raw), &ev) == nil {
								ent := strings.ToLower(strings.TrimSpace(ev.Entity))
								if (ent == "note" || ent == "comment" || ent == "property_value") && bw.hasUnresolvedNoteURIs() {
									bw.resolveUnresolvedNoteURIs(ctx, base)
								}
								subs := bw.snapshotSubscriptions()
								for _, uri := range MatchEventToResolvedURIs(ctx, nil, subs, ev) {
									if notif, nErr := buildResourceUpdatedNotification(uri); nErr == nil {
										_ = bw.lw.writeNotification(notif)
									}
								}
							}
						case "message":
							var probe struct {
								Method string `json:"method"`
							}
							if json.Unmarshal([]byte(raw), &probe) == nil && strings.HasPrefix(probe.Method, "notifications/") {
								_ = bw.lw.writeNotification([]byte(raw))
							}
						}
					}
				case strings.HasPrefix(trimmed, "event:"):
					evName = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
				case strings.HasPrefix(trimmed, "data:"):
					if dataBuf.Len() > 0 {
						dataBuf.WriteByte('\n')
					}
					dataBuf.WriteString(strings.TrimSpace(strings.TrimPrefix(trimmed, "data:")))
				}
			}
			if rErr != nil {
				_ = resp.Body.Close()
				break
			}
		}
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// RunStdioAuto reads newline-delimited JSON-RPC 2.0 messages from in and routes each message:
// 1. If a local Mote HTTP server is reachable, forwards to <server>/mcp (live SSE sync).
// 2. If no local server is running (or it stops mid-session), lazily opens a local SQLite WAL
//    Engine via OpenDirectEngine and handles the message in-process.
// All opened resources (HTTP MCP session, SSE watcher, and direct SQLite handle) are released cleanly on exit.
func RunStdioAuto(ctx context.Context, cfg StdioAutoConfig, in io.Reader, out io.Writer, errOut io.Writer) error {
	autoCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}

	lw := newSafeJSONLineWriter(out)
	watcher := newBridgeSubWatcher(cfg.Token, client, lw)

	reader := bufio.NewReaderSize(in, 64*1024)
	var (
		activeURL     string
		sessionID     string
		directEngine  *Engine
		directCleanup func()
		directBrokerW sync.WaitGroup
		directUnsub   func()
	)

	defer func() {
		cancel()
		watcher.close()
		if directUnsub != nil {
			directUnsub()
		}
		directBrokerW.Wait()
		if directCleanup != nil {
			directCleanup()
		}
		if sessionID != "" && activeURL != "" {
			closeHTTPSession(client, activeURL+"/mcp", cfg.Token, sessionID)
		}
	}()

	ensureDirect := func() (*Engine, error) {
		if directEngine != nil {
			return directEngine, nil
		}
		if cfg.OpenDirectEngine == nil {
			return nil, fmt.Errorf("local direct engine opener is not configured")
		}
		eng, cleanup, err := cfg.OpenDirectEngine(autoCtx)
		if err != nil {
			return nil, err
		}
		directEngine = eng
		directCleanup = cleanup
		// Carry over any active subscriptions (and resolved canonical IDs) from HTTP session if the server went down mid-session.
		for uri, cid := range watcher.snapshotSubscriptions() {
			eng.SubscribeResourceWithCanonical(autoCtx, DefaultStdioSessionID, uri, cid)
		}
		if broker := eng.Broker(); broker != nil {
			evCh, unsub := broker.Subscribe()
			directUnsub = unsub
			directBrokerW.Add(1)
			go func() {
				defer directBrokerW.Done()
				for {
					select {
					case <-autoCtx.Done():
						return
					case ev, open := <-evCh:
						if !open {
							return
						}
						for _, uri := range eng.MatchingSubscribedURIs(autoCtx, DefaultStdioSessionID, ev) {
							if notif, nErr := buildResourceUpdatedNotification(uri); nErr == nil {
								_ = lw.writeNotification(notif)
							}
						}
					}
				}
			}()
		}
		return directEngine, nil
	}

	tryForward := func(payload []byte) (handled bool, respLine []byte, hardErr error) {
		if activeURL == "" && cfg.ResolveServerURL != nil {
			if resolved, ok := cfg.ResolveServerURL(autoCtx); ok {
				activeURL = strings.TrimRight(strings.TrimSpace(resolved), "/")
				sessionID = ""
			}
		}
		if activeURL == "" {
			return false, nil, nil
		}

		resp, newSID, err := forwardLine(autoCtx, client, activeURL+"/mcp", cfg.Token, sessionID, payload)
		if err == nil {
			if newSID != "" {
				sessionID = newSID
			}
			return true, resp, nil
		}

		if errors.Is(err, errSessionNotFound) {
			sessionID = ""
			resp, newSID, err = forwardLine(autoCtx, client, activeURL+"/mcp", cfg.Token, "", payload)
			if err == nil {
				if newSID != "" {
					sessionID = newSID
				}
				return true, resp, nil
			}
		}

		if errors.Is(err, errHTTPTransport) {
			prevURL := activeURL
			activeURL = ""
			sessionID = ""
			if cfg.ResolveServerURL != nil {
				if resolved, ok := cfg.ResolveServerURL(autoCtx); ok {
					nextURL := strings.TrimRight(strings.TrimSpace(resolved), "/")
					if nextURL != "" && nextURL != prevURL {
						resp, newSID, retryErr := forwardLine(autoCtx, client, nextURL+"/mcp", cfg.Token, "", payload)
						if retryErr == nil {
							activeURL = nextURL
							if newSID != "" {
								sessionID = newSID
							}
							return true, resp, nil
						}
					}
				}
			}
			return false, nil, nil
		}

		return true, nil, err
	}

	for {
		select {
		case <-autoCtx.Done():
			return nil
		default:
		}

		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			lw.beginRequest()
			handled, respLine, fwdErr := tryForward(trimmed)
			if handled {
				if fwdErr != nil {
					_ = lw.endRequestWithResponse(nil)
					if err := writeBridgeErrorSafe(lw, errOut, trimmed, fwdErr); err != nil {
						return err
					}
				} else {
					watcher.recordIfSubscriptionChange(autoCtx, activeURL, sessionID, trimmed, respLine)
					if err := lw.endRequestWithResponse(respLine); err != nil {
						return err
					}
				}
			} else {
				eng, err := ensureDirect()
				if err != nil {
					_ = lw.endRequestWithResponse(nil)
					if wErr := writeBridgeErrorSafe(lw, errOut, trimmed, err); wErr != nil {
						return wErr
					}
				} else {
					respBytes := eng.HandleMessage(autoCtx, trimmed)
					if wErr := lw.endRequestWithResponse(respBytes); wErr != nil {
						return wErr
					}
				}
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// RunStdioBridge reads newline-delimited JSON-RPC 2.0 messages from in, forwards them to
// `<ServerURL>/mcp`, writes single-line JSON-RPC responses to out, and streams
// notifications/resources/updated over `<ServerURL>/api/v1/events` when resources are subscribed.
func RunStdioBridge(ctx context.Context, cfg StdioConfig, in io.Reader, out io.Writer, errOut io.Writer) error {
	bridgeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	serverURL := strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if serverURL == "" {
		serverURL = "http://127.0.0.1:5230"
	}
	endpoint := serverURL + "/mcp"

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}

	lw := newSafeJSONLineWriter(out)
	watcher := newBridgeSubWatcher(cfg.Token, client, lw)

	reader := bufio.NewReaderSize(in, 64*1024)
	var sessionID string

	defer func() {
		cancel()
		watcher.close()
		if sessionID == "" {
			return
		}
		closeHTTPSession(client, endpoint, cfg.Token, sessionID)
	}()

	for {
		select {
		case <-bridgeCtx.Done():
			return nil
		default:
		}

		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			lw.beginRequest()
			respLine, newSID, fwdErr := forwardLine(bridgeCtx, client, endpoint, cfg.Token, sessionID, trimmed)
			if newSID != "" {
				sessionID = newSID
			}
			if fwdErr != nil {
				_ = lw.endRequestWithResponse(nil)
				if err := writeBridgeErrorSafe(lw, errOut, trimmed, fwdErr); err != nil {
					return err
				}
			} else {
				watcher.recordIfSubscriptionChange(bridgeCtx, serverURL, sessionID, trimmed, respLine)
				if err := lw.endRequestWithResponse(respLine); err != nil {
					return err
				}
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

func closeHTTPSession(client *http.Client, endpoint, token, sessionID string) {
	delCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(delCtx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return
	}
	req.Header.Set(HeaderSessionID, sessionID)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func writeCompactJSONLine(out io.Writer, raw []byte) error {
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err == nil {
		raw = compact.Bytes()
	}
	_, err := out.Write(append(raw, '\n'))
	return err
}

func writeBridgeErrorSafe(lw *safeJSONLineWriter, errOut io.Writer, rawReq []byte, fwdErr error) error {
	if errOut != nil {
		_, _ = fmt.Fprintf(errOut, "mote mcp: %v\n", fwdErr)
	}
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(rawReq, &probe) == nil && len(probe.ID) > 0 && string(probe.ID) != "null" {
		errPayload, _ := json.Marshal(errorResp(probe.ID, ErrCodeInternalError, fwdErr.Error()))
		return lw.writeLine(errPayload)
	}
	return nil
}

func forwardLine(
	ctx context.Context,
	client *http.Client,
	endpoint, token, sessionID string,
	payload []byte,
) (respBody []byte, nextSessionID string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if sessionID != "" {
		req.Header.Set(HeaderSessionID, sessionID)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: request to %s failed: %v", errHTTPTransport, endpoint, err)
	}
	defer resp.Body.Close()

	nextSessionID = strings.TrimSpace(resp.Header.Get(HeaderSessionID))
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPBodyBytes))
	if err != nil {
		return nil, nextSessionID, fmt.Errorf("%w: read response from %s failed: %v", errHTTPTransport, endpoint, err)
	}

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil, nextSessionID, nil
	}
	if resp.StatusCode == http.StatusNotFound && bytes.Contains(body, []byte(`"session_not_found"`)) {
		return nil, "", errSessionNotFound
	}
	if resp.StatusCode >= 400 {
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) > 0 && trimmed[0] == '{' && bytes.Contains(trimmed, []byte(`"jsonrpc"`)) {
			return trimmed, nextSessionID, nil
		}
		return nil, nextSessionID, fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(trimmed)))
	}
	return bytes.TrimSpace(body), nextSessionID, nil
}

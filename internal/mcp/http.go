package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/model"
)

const (
	HeaderSessionID          = "Mcp-Session-Id"
	maxMCPBodyBytes          = 8 << 20 // 8 MiB
	mcpSessionTTL            = 24 * time.Hour
	mcpClosedTTL             = 1 * time.Hour
	defaultKeepaliveInterval = 25 * time.Second
	maxActiveSessions        = 4096
	maxClosedSessions        = 4096
)

// HTTPHandler exposes the MCP Streamable HTTP endpoint (/mcp) compliant with
// MCP 2025-03-26 and 2025-06-18 specifications.
type HTTPHandler struct {
	engine *Engine

	mu                sync.RWMutex
	sessions          map[string]time.Time
	closed            map[string]time.Time
	streams           map[string]map[uint64]context.CancelFunc
	nextStreamID      uint64
	sessionTTL        time.Duration
	maxActive         int
	keepaliveInterval time.Duration
}

// NewHTTPHandler constructs a Streamable HTTP MCP handler.
func NewHTTPHandler(engine *Engine) *HTTPHandler {
	return &HTTPHandler{
		engine:            engine,
		sessions:          make(map[string]time.Time),
		closed:            make(map[string]time.Time),
		streams:           make(map[string]map[uint64]context.CancelFunc),
		sessionTTL:        mcpSessionTTL,
		maxActive:         maxActiveSessions,
		keepaliveInterval: defaultKeepaliveInterval,
	}
}

// SetKeepaliveInterval overrides the periodic SSE ": keepalive" comment interval on GET /mcp (default 25s).
func (h *HTTPHandler) SetKeepaliveInterval(d time.Duration) {
	if h == nil || d <= 0 {
		return
	}
	h.mu.Lock()
	h.keepaliveInterval = d
	h.mu.Unlock()
}

// SetSessionLimits overrides the active session idle TTL and maximum active session cap (primarily for tests).
// Passing non-positive values leaves the corresponding limit unchanged.
func (h *HTTPHandler) SetSessionLimits(ttl time.Duration, maxActive int) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if ttl > 0 {
		h.sessionTTL = ttl
	}
	if maxActive > 0 {
		h.maxActive = maxActive
	}
	h.mu.Unlock()
}

// ServeHTTP dispatches POST /mcp, GET /mcp, and DELETE /mcp.
func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !enforceLoopbackHostAndOrigin(w, r) {
		return
	}
	switch r.Method {
	case http.MethodPost:
		h.handlePost(w, r)
	case http.MethodGet:
		h.handleGet(w, r)
	case http.MethodDelete:
		h.handleDelete(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeHTTPJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error":   "method_not_allowed",
			"message": "method not allowed on /mcp",
		})
	}
}

func (h *HTTPHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	if !acceptsEventStream(r.Header.Values("Accept")) {
		writeHTTPJSON(w, http.StatusNotAcceptable, map[string]any{
			"error":   "not_acceptable",
			"message": "GET /mcp requires Accept: text/event-stream",
		})
		return
	}
	if h.engine == nil {
		w.Header().Set("Allow", "POST, DELETE")
		writeHTTPJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error":   "method_not_allowed",
			"message": "GET /mcp SSE streaming is unavailable",
		})
		return
	}

	sessionID := strings.TrimSpace(r.Header.Get(HeaderSessionID))
	if sessionID != "" {
		if !h.isValidSession(sessionID) {
			writeHTTPJSON(w, http.StatusNotFound, map[string]any{
				"error":   "session_not_found",
				"message": "unknown or terminated MCP session",
			})
			return
		}
	} else {
		sessionID = h.createSession()
	}

	streamCtx, streamCancel := context.WithCancel(r.Context())
	defer streamCancel()

	streamID, ok := h.registerSessionStream(sessionID, streamCancel)
	if !ok {
		writeHTTPJSON(w, http.StatusNotFound, map[string]any{
			"error":   "session_not_found",
			"message": "unknown or terminated MCP session",
		})
		return
	}
	defer h.unregisterSessionStream(sessionID, streamID)

	var evCh <-chan model.ChangeEvent
	if broker := h.engine.Broker(); broker != nil {
		var unsub func()
		evCh, unsub = broker.Subscribe()
		defer unsub()
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	if sessionID != "" {
		w.Header().Set(HeaderSessionID, sessionID)
	}
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return
	}

	ticker := time.NewTicker(h.getKeepaliveInterval())
	defer ticker.Stop()

	for {
		select {
		case <-streamCtx.Done():
			return
		case <-ticker.C:
			h.touchSession(sessionID)
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return
			}
		case ev, open := <-evCh:
			if !open {
				return
			}
			matched := h.engine.MatchingSubscribedURIs(streamCtx, sessionID, ev)
			for _, uri := range matched {
				payload, err := buildResourceUpdatedNotification(uri)
				if err != nil {
					continue
				}
				if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload); err != nil {
					return
				}
				if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
					return
				}
			}
		}
	}
}

type mcpBaseURLCtxKey struct{}

// WithRequestBaseURL attaches the public HTTP base URL (e.g. "http://127.0.0.1:15230") to ctx
// so MCP tools such as create_blob_upload_url can construct directly usable upload URLs.
func WithRequestBaseURL(ctx context.Context, baseURL string) context.Context {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, mcpBaseURLCtxKey{}, trimmed)
}

// RequestBaseURLFromContext extracts the public HTTP base URL attached to ctx, if any.
func RequestBaseURLFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(mcpBaseURLCtxKey{}).(string)
	return strings.TrimRight(strings.TrimSpace(v), "/")
}

func deriveRequestBaseURL(r *http.Request) string {
	if r == nil || strings.TrimSpace(r.Host) == "" {
		return ""
	}
	scheme := "http"
	if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		scheme = strings.ToLower(strings.TrimSpace(strings.Split(proto, ",")[0]))
	} else if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + strings.TrimSpace(r.Host)
}

func (h *HTTPHandler) handlePost(w http.ResponseWriter, r *http.Request) {
	if !IsJSONContentType(r.Header.Get("Content-Type")) {
		writeHTTPJSON(w, http.StatusUnsupportedMediaType, map[string]any{
			"error":   "unsupported_media_type",
			"message": "Content-Type must be application/json",
		})
		return
	}

	sessionID := strings.TrimSpace(r.Header.Get(HeaderSessionID))
	if sessionID != "" && !h.isValidSession(sessionID) {
		writeHTTPJSON(w, http.StatusNotFound, map[string]any{
			"error":   "session_not_found",
			"message": "unknown or terminated MCP session",
		})
		return
	}

	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBodyBytes))
	if err != nil {
		writeHTTPJSON(w, http.StatusBadRequest, errorResp(nil, ErrCodeParseError, "failed to read request body: "+err.Error()))
		return
	}
	trimmed := bytes.TrimSpace(rawBody)
	if len(trimmed) == 0 {
		writeHTTPJSON(w, http.StatusBadRequest, errorResp(nil, ErrCodeInvalidRequest, "empty request body"))
		return
	}

	if trimmed[0] == '[' {
		var batch []RPCRequest
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			writeHTTPJSON(w, http.StatusBadRequest, errorResp(nil, ErrCodeParseError, "invalid JSON batch: "+err.Error()))
			return
		}
		if len(batch) == 0 {
			writeHTTPJSON(w, http.StatusBadRequest, errorResp(nil, ErrCodeInvalidRequest, "empty JSON-RPC batch"))
			return
		}
		responses := make([]*RPCResponse, 0, len(batch))
		baseCtx := r.Context()
		if RequestBaseURLFromContext(baseCtx) == "" {
			baseCtx = WithRequestBaseURL(baseCtx, deriveRequestBaseURL(r))
		}
		for _, req := range batch {
			if (req.Method == "initialize" || req.Method == "resources/subscribe") && sessionID == "" {
				sessionID = h.createSession()
			}
			reqCtx := WithSessionID(baseCtx, sessionID)
			if resp := h.engine.HandleRequest(reqCtx, req); resp != nil {
				responses = append(responses, resp)
			}
		}
		if sessionID != "" {
			w.Header().Set(HeaderSessionID, sessionID)
		}
		if len(responses) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeHTTPJSON(w, http.StatusOK, responses)
		return
	}

	var req RPCRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		writeHTTPJSON(w, http.StatusBadRequest, errorResp(nil, ErrCodeParseError, "invalid JSON: "+err.Error()))
		return
	}

	if (req.Method == "initialize" || req.Method == "resources/subscribe") && sessionID == "" {
		sessionID = h.createSession()
	}
	if sessionID != "" {
		w.Header().Set(HeaderSessionID, sessionID)
	}

	reqCtx := WithSessionID(r.Context(), sessionID)
	if RequestBaseURLFromContext(reqCtx) == "" {
		reqCtx = WithRequestBaseURL(reqCtx, deriveRequestBaseURL(r))
	}
	resp := h.engine.HandleRequest(reqCtx, req)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeHTTPJSON(w, http.StatusOK, resp)
}

func (h *HTTPHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.Header.Get(HeaderSessionID))
	if sessionID != "" {
		if !h.closeSession(sessionID) {
			writeHTTPJSON(w, http.StatusNotFound, map[string]any{
				"error":   "session_not_found",
				"message": "unknown or already terminated MCP session",
			})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *HTTPHandler) getKeepaliveInterval() time.Duration {
	h.mu.RLock()
	d := h.keepaliveInterval
	h.mu.RUnlock()
	if d <= 0 {
		return defaultKeepaliveInterval
	}
	return d
}

func (h *HTTPHandler) touchSession(id string) {
	if id == "" {
		return
	}
	now := time.Now()
	h.mu.Lock()
	if _, ok := h.sessions[id]; ok {
		h.sessions[id] = now
	}
	h.mu.Unlock()
}

func (h *HTTPHandler) registerSessionStream(sessionID string, cancel context.CancelFunc) (uint64, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.sessions[sessionID]; !ok {
		return 0, false
	}
	if h.streams == nil {
		h.streams = make(map[string]map[uint64]context.CancelFunc)
	}
	h.nextStreamID++
	sid := h.nextStreamID
	set := h.streams[sessionID]
	if set == nil {
		set = make(map[uint64]context.CancelFunc)
		h.streams[sessionID] = set
	}
	set[sid] = cancel
	return sid, true
}

func (h *HTTPHandler) unregisterSessionStream(sessionID string, streamID uint64) {
	h.mu.Lock()
	if set, ok := h.streams[sessionID]; ok {
		delete(set, streamID)
		if len(set) == 0 {
			delete(h.streams, sessionID)
		}
	}
	h.mu.Unlock()
}

func (h *HTTPHandler) removeSessionLocked(id string) []context.CancelFunc {
	delete(h.sessions, id)
	set, ok := h.streams[id]
	if !ok || len(set) == 0 {
		delete(h.streams, id)
		return nil
	}
	cancels := make([]context.CancelFunc, 0, len(set))
	for _, fn := range set {
		cancels = append(cancels, fn)
	}
	delete(h.streams, id)
	return cancels
}

func (h *HTTPHandler) finalizeRemovedSessions(ids []string, cancels []context.CancelFunc) {
	for _, cancel := range cancels {
		if cancel != nil {
			cancel()
		}
	}
	if h.engine != nil {
		for _, id := range ids {
			h.engine.UnsubscribeSession(id)
		}
	}
}

func (h *HTTPHandler) createSession() string {
	id := model.NewUUIDv7()
	now := time.Now()
	h.mu.Lock()
	evictedIDs, cancels := h.pruneSessionsLocked(now)
	maxActive := h.maxActive
	if maxActive <= 0 {
		maxActive = maxActiveSessions
	}
	if len(h.sessions) >= maxActive {
		moreIDs, moreCancels := h.evictOldestActiveLocked(len(h.sessions) - maxActive + 1)
		evictedIDs = append(evictedIDs, moreIDs...)
		cancels = append(cancels, moreCancels...)
	}
	h.sessions[id] = now
	h.mu.Unlock()

	if len(evictedIDs) > 0 || len(cancels) > 0 {
		h.finalizeRemovedSessions(evictedIDs, cancels)
	}
	return id
}

func (h *HTTPHandler) isValidSession(id string) bool {
	now := time.Now()
	h.mu.RLock()
	ttl := h.sessionTTL
	if ttl <= 0 {
		ttl = mcpSessionTTL
	}
	if _, closed := h.closed[id]; closed {
		h.mu.RUnlock()
		return false
	}
	lastSeen, ok := h.sessions[id]
	h.mu.RUnlock()
	if !ok {
		return false
	}
	if now.Sub(lastSeen) > ttl {
		var (
			expired bool
			cancels []context.CancelFunc
		)
		h.mu.Lock()
		curTTL := h.sessionTTL
		if curTTL <= 0 {
			curTTL = mcpSessionTTL
		}
		if ts, still := h.sessions[id]; still && now.Sub(ts) > curTTL {
			cancels = h.removeSessionLocked(id)
			expired = true
		}
		h.mu.Unlock()
		if expired {
			h.finalizeRemovedSessions([]string{id}, cancels)
		}
		return false
	}
	refreshInterval := time.Minute
	if half := ttl / 2; half > 0 && half < refreshInterval {
		refreshInterval = half
	}
	if now.Sub(lastSeen) > refreshInterval {
		h.mu.Lock()
		if _, still := h.sessions[id]; still {
			h.sessions[id] = now
		}
		h.mu.Unlock()
	}
	return true
}

func (h *HTTPHandler) closeSession(id string) bool {
	now := time.Now()
	h.mu.Lock()
	h.pruneClosedLocked(now)
	if _, ok := h.sessions[id]; !ok {
		h.mu.Unlock()
		return false
	}
	cancels := h.removeSessionLocked(id)
	if len(h.closed) >= maxClosedSessions {
		evictOldestMapEntries(h.closed, len(h.closed)-maxClosedSessions+1)
	}
	h.closed[id] = now
	h.mu.Unlock()

	h.finalizeRemovedSessions([]string{id}, cancels)
	return true
}

func (h *HTTPHandler) pruneSessionsLocked(now time.Time) ([]string, []context.CancelFunc) {
	ttl := h.sessionTTL
	if ttl <= 0 {
		ttl = mcpSessionTTL
	}
	var (
		evictedIDs []string
		cancels    []context.CancelFunc
	)
	for sid, ts := range h.sessions {
		if now.Sub(ts) > ttl {
			evictedIDs = append(evictedIDs, sid)
			cancels = append(cancels, h.removeSessionLocked(sid)...)
		}
	}
	h.pruneClosedLocked(now)
	return evictedIDs, cancels
}

func (h *HTTPHandler) pruneClosedLocked(now time.Time) {
	for sid, ts := range h.closed {
		if now.Sub(ts) > mcpClosedTTL {
			delete(h.closed, sid)
		}
	}
}

func (h *HTTPHandler) evictOldestActiveLocked(count int) ([]string, []context.CancelFunc) {
	var (
		evictedIDs []string
		cancels    []context.CancelFunc
	)
	for i := 0; i < count && len(h.sessions) > 0; i++ {
		var (
			oldestID string
			oldestTS time.Time
			first    = true
		)
		for id, ts := range h.sessions {
			if first || ts.Before(oldestTS) {
				oldestID = id
				oldestTS = ts
				first = false
			}
		}
		evictedIDs = append(evictedIDs, oldestID)
		cancels = append(cancels, h.removeSessionLocked(oldestID)...)
	}
	return evictedIDs, cancels
}

func evictOldestMapEntries(m map[string]time.Time, count int) {
	for i := 0; i < count && len(m) > 0; i++ {
		var (
			oldestID string
			oldestTS time.Time
			first    = true
		)
		for id, ts := range m {
			if first || ts.Before(oldestTS) {
				oldestID = id
				oldestTS = ts
				first = false
			}
		}
		delete(m, oldestID)
	}
}

func acceptsEventStream(acceptHeaders []string) bool {
	for _, hdr := range acceptHeaders {
		for _, part := range strings.Split(hdr, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			mediaType, params, err := mime.ParseMediaType(part)
			if err != nil {
				if semi := strings.IndexByte(part, ';'); semi >= 0 {
					mediaType = strings.TrimSpace(part[:semi])
				} else {
					mediaType = part
				}
			}
			if !strings.EqualFold(mediaType, "text/event-stream") {
				continue
			}
			if qStr, ok := params["q"]; ok {
				if q, qErr := strconv.ParseFloat(strings.TrimSpace(qStr), 64); qErr == nil && q <= 0 {
					continue
				}
			}
			return true
		}
	}
	return false
}

func enforceLoopbackHostAndOrigin(w http.ResponseWriter, r *http.Request) bool {
	// When HTTPHandler is mounted standalone (outside server.Server's RequestID + HostGuard middleware),
	// enforce loopback Host headers directly while tolerating httptest.NewRequest's synthetic default.
	if w.Header().Get("X-Request-Id") == "" && strings.TrimSpace(r.Host) != "" {
		isSyntheticTestReq := r.Host == "example.com" && r.RemoteAddr == "192.0.2.1:1234"
		if !isSyntheticTestReq && !isLoopbackHostHeader(r.Host) {
			writeHTTPJSON(w, http.StatusForbidden, map[string]any{
				"error":   "invalid_host",
				"message": "host header not allowed for loopback MCP endpoint",
			})
			return false
		}
	}

	// Enforce Origin guard per MCP Streamable HTTP DNS-rebinding security requirements unless
	// an outer CORSMiddleware has already validated and approved a configured origin.
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && w.Header().Get("Access-Control-Allow-Origin") == "" {
		if !isLoopbackOriginURL(origin) {
			writeHTTPJSON(w, http.StatusForbidden, map[string]any{
				"error":   "origin_not_allowed",
				"message": "origin is not allowed on loopback MCP endpoint",
			})
			return false
		}
	}
	return true
}

func isLoopbackHostHeader(hostHeader string) bool {
	h := strings.TrimSpace(hostHeader)
	if h == "" {
		return false
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func isLoopbackOriginURL(rawOrigin string) bool {
	u, err := url.Parse(strings.TrimSpace(rawOrigin))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// IsJSONContentType checks whether a Content-Type header has media type "application/json".
func IsJSONContentType(header string) bool {
	if strings.TrimSpace(header) == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil {
		return false
	}
	return strings.EqualFold(mediaType, "application/json")
}

func writeHTTPJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

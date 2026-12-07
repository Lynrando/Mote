package mcp

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/model"
)

const (
	HeaderSessionID   = "Mcp-Session-Id"
	maxMCPBodyBytes   = 8 << 20 // 8 MiB
	mcpSessionTTL     = 24 * time.Hour
	mcpClosedTTL      = 1 * time.Hour
	maxActiveSessions = 4096
	maxClosedSessions = 4096
)

// HTTPHandler exposes the MCP Streamable HTTP endpoint (/mcp) compliant with
// MCP 2025-03-26 and 2025-06-18 specifications.
type HTTPHandler struct {
	engine *Engine

	mu       sync.RWMutex
	sessions map[string]time.Time
	closed   map[string]time.Time
}

// NewHTTPHandler constructs a Streamable HTTP MCP handler.
func NewHTTPHandler(engine *Engine) *HTTPHandler {
	return &HTTPHandler{
		engine:   engine,
		sessions: make(map[string]time.Time),
		closed:   make(map[string]time.Time),
	}
}

// ServeHTTP dispatches POST /mcp, GET /mcp, and DELETE /mcp.
func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.handlePost(w, r)
	case http.MethodGet:
		w.Header().Set("Allow", "POST, DELETE")
		writeHTTPJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error":   "method_not_allowed",
			"message": "GET /mcp SSE streaming is not offered; use POST /mcp with application/json",
		})
	case http.MethodDelete:
		h.handleDelete(w, r)
	default:
		w.Header().Set("Allow", "POST, DELETE")
		writeHTTPJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error":   "method_not_allowed",
			"message": "method not allowed on /mcp",
		})
	}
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
		for _, req := range batch {
			if req.Method == "initialize" && sessionID == "" {
				sessionID = h.createSession()
			}
			if resp := h.engine.HandleRequest(r.Context(), req); resp != nil {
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

	if req.Method == "initialize" && sessionID == "" {
		sessionID = h.createSession()
	}
	if sessionID != "" {
		w.Header().Set(HeaderSessionID, sessionID)
	}

	resp := h.engine.HandleRequest(r.Context(), req)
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

func (h *HTTPHandler) createSession() string {
	id := model.NewUUIDv7()
	now := time.Now()
	h.mu.Lock()
	h.pruneSessionsLocked(now)
	if len(h.sessions) >= maxActiveSessions {
		evictOldestSession(h.sessions, len(h.sessions)-maxActiveSessions+1)
	}
	h.sessions[id] = now
	h.mu.Unlock()
	return id
}

func (h *HTTPHandler) isValidSession(id string) bool {
	now := time.Now()
	h.mu.RLock()
	if _, closed := h.closed[id]; closed {
		h.mu.RUnlock()
		return false
	}
	lastSeen, ok := h.sessions[id]
	h.mu.RUnlock()
	if !ok {
		return false
	}
	if now.Sub(lastSeen) > mcpSessionTTL {
		h.mu.Lock()
		if ts, still := h.sessions[id]; still && now.Sub(ts) > mcpSessionTTL {
			delete(h.sessions, id)
		}
		h.mu.Unlock()
		return false
	}
	if now.Sub(lastSeen) > time.Minute {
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
	defer h.mu.Unlock()
	h.pruneClosedLocked(now)
	if _, ok := h.sessions[id]; !ok {
		return false
	}
	delete(h.sessions, id)
	if len(h.closed) >= maxClosedSessions {
		evictOldestSession(h.closed, len(h.closed)-maxClosedSessions+1)
	}
	h.closed[id] = now
	return true
}

func (h *HTTPHandler) pruneSessionsLocked(now time.Time) {
	for sid, ts := range h.sessions {
		if now.Sub(ts) > mcpSessionTTL {
			delete(h.sessions, sid)
		}
	}
	h.pruneClosedLocked(now)
}

func (h *HTTPHandler) pruneClosedLocked(now time.Time) {
	for sid, ts := range h.closed {
		if now.Sub(ts) > mcpClosedTTL {
			delete(h.closed, sid)
		}
	}
}

func evictOldestSession(m map[string]time.Time, count int) {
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

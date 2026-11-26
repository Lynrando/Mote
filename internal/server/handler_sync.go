package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
)

func (s *Server) handleSyncBootstrap(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	stage := strings.TrimSpace(q.Get("stage"))
	afterID := q.Get("after_id")
	limit := 500
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}

	resp, err := s.syncSvc.Bootstrap(r.Context(), stage, afterID, limit)
	if err != nil {
		if syncsvc.IsBadRequest(err) {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "bootstrap_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

type syncPushReq struct {
	Ops []syncsvc.PushOp `json:"ops"`
}

func (s *Server) handleSyncPush(w http.ResponseWriter, r *http.Request) {
	var req syncPushReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))

	resp, err := s.syncSvc.Push(r.Context(), deviceID, req.Ops)
	if err != nil {
		if syncsvc.IsBadRequest(err) {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "push_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSyncPull(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var since int64
	if raw := strings.TrimSpace(q.Get("since")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_request", "since must be a non-negative integer")
			return
		}
		since = n
	}
	limit := 500
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	deviceID := strings.TrimSpace(r.Header.Get("X-Mote-Device-Id"))

	resp, err := s.syncSvc.Pull(r.Context(), deviceID, since, limit)
	if err != nil {
		if ce, ok := syncsvc.AsCursorExpired(err); ok {
			writeJSON(w, http.StatusGone, map[string]any{
				"error":             "cursor_expired",
				"min_available_seq": ce.MinAvailableSeq,
			})
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "pull_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSyncStream(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)

	// Mandatory anti-buffering SSE headers for Nginx / Cloudflare / Caddy reverse proxies.
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// Subscribe BEFORE checking latest_seq so no event is missed between catchup and stream.
	subCh, unsub := s.hub.Subscribe()
	defer unsub()

	w.WriteHeader(http.StatusOK)

	// Parse optional since / Last-Event-ID for immediate catchup wake.
	var since int64
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			since = n
		}
	} else if raw := strings.TrimSpace(r.Header.Get("Last-Event-ID")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			since = n
		}
	}

	if since > 0 {
		if latest, err := s.store.GetLatestSeq(r.Context()); err == nil && latest > since {
			wake := model.SSEEvent{
				ServerSeq:      latest,
				Kind:           "meta",
				EntityType:     "catchup",
				EntityID:       "",
				OriginDeviceID: "",
			}
			data, _ := json.Marshal(wake)
			_, _ = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", latest, data)
		}
	} else {
		_, _ = fmt.Fprint(w, ": connected\n\n")
	}
	_ = rc.Flush()

	keepalive := s.sseKeepaliveInterval
	if keepalive <= 0 {
		keepalive = 25 * time.Second
	}
	ticker := time.NewTicker(keepalive)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case ev, ok := <-subCh:
			if !ok {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", ev.ServerSeq, data); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

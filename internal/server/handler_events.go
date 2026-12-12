package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/service/events"
)

func (s *Server) handleEventsSSE(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawEvents := strings.TrimSpace(q.Get("events"))
	rawNoteRef := strings.TrimSpace(q.Get("note_id"))
	if rawNoteRef == "" {
		rawNoteRef = strings.TrimSpace(q.Get("note"))
	}
	resolvedNoteID := ""
	if rawNoteRef != "" && s.noteOps != nil {
		if n, err := s.noteOps.GetNote(r.Context(), rawNoteRef); err == nil && n != nil {
			resolvedNoteID = n.ID
		}
	}
	filter := events.ParseFilter(rawEvents, resolvedNoteID, rawNoteRef)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, unsub := s.broker.Subscribe()
	defer unsub()

	rc := http.NewResponseController(w)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	if err := rc.Flush(); err != nil {
		return
	}

	ticker := time.NewTicker(s.sseKeepaliveInterval)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case ev, open := <-ch:
			if !open {
				return
			}
			if !filter.Matches(ev) {
				continue
			}
			payload, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: change\ndata: %s\n\n", payload); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

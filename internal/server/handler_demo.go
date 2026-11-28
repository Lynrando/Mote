package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (s *Server) handleSeedDemo(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req noteops.SeedDemoInput
	if r.Body != nil {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
				return
			}
		}
	}
	res, err := s.noteOps.SeedDemoWorkspace(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

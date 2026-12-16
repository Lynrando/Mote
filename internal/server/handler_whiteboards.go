package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

// maxWhiteboardRequestBytes allows full 16 MiB scene_json + 256 KiB thumbnail_svg + JSON envelope overhead.
const maxWhiteboardRequestBytes = 20 << 20

func whiteboardRefFromRequest(r *http.Request) string {
	if qRef := strings.TrimSpace(r.URL.Query().Get("ref")); qRef != "" {
		return qRef
	}
	raw := r.PathValue("id")
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}

func elemRefFromRequest(r *http.Request) string {
	raw := r.PathValue("elemId")
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}

func (s *Server) handleListWhiteboards(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	q := r.URL.Query()
	includeDeleted, _ := strconv.ParseBool(strings.TrimSpace(q.Get("include_deleted")))
	includeEmbedded, _ := strconv.ParseBool(strings.TrimSpace(q.Get("include_embedded")))
	vis, err := noteops.ParseVisibilityFilter(q.Get("hidden"))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}

	items, err := s.noteOps.ListWhiteboardsWithVisibility(r.Context(), includeDeleted, includeEmbedded, vis)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"whiteboards": items})
}

func (s *Server) handleCreateWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWhiteboardRequestBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "whiteboard payload exceeds limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.CreateWhiteboardInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	wb, err := s.noteOps.CreateWhiteboard(r.Context(), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, wb)
}

func (s *Server) handleGetWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	wb, err := s.noteOps.GetWhiteboard(r.Context(), whiteboardRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleUpdateWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWhiteboardRequestBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "whiteboard payload exceeds limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	var req noteops.UpdateWhiteboardInput
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var keyProbe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keyProbe); err == nil {
		if _, ok := keyProbe["folder_id"]; ok {
			req.HasFolderID = true
		}
		if rawRoot, ok := keyProbe["root"]; ok {
			var toRoot bool
			if json.Unmarshal(rawRoot, &toRoot) == nil && toRoot {
				req.HasFolderID = true
				req.FolderID = nil
				req.Folder = nil
			}
		}
	}

	wb, err := s.noteOps.UpdateWhiteboard(r.Context(), whiteboardRefFromRequest(r), req)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleDeleteWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	permanent, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("permanent")))
	wb, err := s.noteOps.DeleteWhiteboard(r.Context(), whiteboardRefFromRequest(r), permanent)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if permanent {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": wb.ID})
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleRestoreWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	wb, err := s.noteOps.RestoreWhiteboard(r.Context(), whiteboardRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleAttachNoteToWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		NoteID      string   `json:"note_id"`
		NoteIDCamel string   `json:"noteId"`
		X           *float64 `json:"x"`
		Y           *float64 `json:"y"`
		DisplayMode string   `json:"display_mode"`
		ModeCamel   string   `json:"displayMode"`
		Mode        string   `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	noteID := strings.TrimSpace(req.NoteID)
	if noteID == "" {
		noteID = strings.TrimSpace(req.NoteIDCamel)
	}
	mode := strings.TrimSpace(req.DisplayMode)
	if mode == "" {
		mode = strings.TrimSpace(req.ModeCamel)
	}
	if mode == "" {
		mode = strings.TrimSpace(req.Mode)
	}

	wb, err := s.noteOps.AttachNoteToWhiteboard(r.Context(), whiteboardRefFromRequest(r), noteops.AttachNoteToWhiteboardInput{
		NoteID:      noteID,
		X:           req.X,
		Y:           req.Y,
		DisplayMode: mode,
	})
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleDetachNoteFromWhiteboard(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	noteID := strings.TrimSpace(r.URL.Query().Get("note_ref"))
	if noteID == "" {
		noteID = r.PathValue("noteId")
		if decoded, err := url.PathUnescape(noteID); err == nil {
			noteID = decoded
		}
	}
	wb, err := s.noteOps.DetachNoteFromWhiteboard(r.Context(), whiteboardRefFromRequest(r), noteID)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleExportWhiteboardSVG(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	dark, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("dark")))
	svg, err := s.noteOps.ExportWhiteboardSVGWithTheme(r.Context(), whiteboardRefFromRequest(r), dark)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("format")), "json") {
		writeJSON(w, http.StatusOK, map[string]any{"svg": svg})
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, svg)
}

func (s *Server) handleListWhiteboardElements(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	res, err := s.noteOps.ListWhiteboardElements(r.Context(), whiteboardRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAddWhiteboardElement(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		noteops.AddWhiteboardElementInput
		StrokeColorCamel    string                   `json:"strokeColor"`
		FillColorCamel      string                   `json:"fillColor"`
		StrokeWidthCamel    *float64                 `json:"strokeWidth"`
		StrokeStyleCamel    string                   `json:"strokeStyle"`
		FontSizeCamel       *float64                 `json:"fontSize"`
		CornerRadiusCamel   *float64                 `json:"cornerRadius"`
		StickyToneCamel     string                   `json:"stickyTone"`
		NoteIDCamel         string                   `json:"noteId"`
		DisplayModeCamel    string                   `json:"displayMode"`
		Mode                string                   `json:"mode"`
		StartPointCamel     *noteops.WhiteboardPoint `json:"startPoint"`
		EndPointCamel       *noteops.WhiteboardPoint `json:"endPoint"`
		StartArrowheadCamel string                   `json:"startArrowhead"`
		EndArrowheadCamel   string                   `json:"endArrowhead"`
		ZIndexCamel         *int                     `json:"zIndex"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	in := req.AddWhiteboardElementInput
	if in.StrokeColor == "" {
		in.StrokeColor = req.StrokeColorCamel
	}
	if in.FillColor == "" {
		in.FillColor = req.FillColorCamel
	}
	if in.StrokeWidth == nil {
		in.StrokeWidth = req.StrokeWidthCamel
	}
	if in.StrokeStyle == "" {
		in.StrokeStyle = req.StrokeStyleCamel
	}
	if in.FontSize == nil {
		in.FontSize = req.FontSizeCamel
	}
	if in.CornerRadius == nil {
		in.CornerRadius = req.CornerRadiusCamel
	}
	if in.StickyTone == "" {
		in.StickyTone = req.StickyToneCamel
	}
	if in.NoteID == "" {
		in.NoteID = req.NoteIDCamel
	}
	if in.DisplayMode == "" {
		in.DisplayMode = req.DisplayModeCamel
	}
	if in.DisplayMode == "" {
		in.DisplayMode = req.Mode
	}
	if in.StartPoint == nil {
		in.StartPoint = req.StartPointCamel
	}
	if in.EndPoint == nil {
		in.EndPoint = req.EndPointCamel
	}
	if in.StartArrowhead == "" {
		in.StartArrowhead = req.StartArrowheadCamel
	}
	if in.EndArrowhead == "" {
		in.EndArrowhead = req.EndArrowheadCamel
	}
	if in.ZIndex == nil {
		in.ZIndex = req.ZIndexCamel
	}

	res, err := s.noteOps.AddWhiteboardElement(r.Context(), whiteboardRefFromRequest(r), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleUpdateWhiteboardElement(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		noteops.UpdateWhiteboardElementInput
		StrokeColorCamel    *string                  `json:"strokeColor"`
		FillColorCamel      *string                  `json:"fillColor"`
		StrokeWidthCamel    *float64                 `json:"strokeWidth"`
		StrokeStyleCamel    *string                  `json:"strokeStyle"`
		FontSizeCamel       *float64                 `json:"fontSize"`
		CornerRadiusCamel   *float64                 `json:"cornerRadius"`
		StickyToneCamel     *string                  `json:"stickyTone"`
		DisplayModeCamel    *string                  `json:"displayMode"`
		Mode                *string                  `json:"mode"`
		StartPointCamel     *noteops.WhiteboardPoint `json:"startPoint"`
		EndPointCamel       *noteops.WhiteboardPoint `json:"endPoint"`
		StartArrowheadCamel *string                  `json:"startArrowhead"`
		EndArrowheadCamel   *string                  `json:"endArrowhead"`
		ZIndexCamel         *int                     `json:"zIndex"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	in := req.UpdateWhiteboardElementInput
	if in.StrokeColor == nil {
		in.StrokeColor = req.StrokeColorCamel
	}
	if in.FillColor == nil {
		in.FillColor = req.FillColorCamel
	}
	if in.StrokeWidth == nil {
		in.StrokeWidth = req.StrokeWidthCamel
	}
	if in.StrokeStyle == nil {
		in.StrokeStyle = req.StrokeStyleCamel
	}
	if in.FontSize == nil {
		in.FontSize = req.FontSizeCamel
	}
	if in.CornerRadius == nil {
		in.CornerRadius = req.CornerRadiusCamel
	}
	if in.StickyTone == nil {
		in.StickyTone = req.StickyToneCamel
	}
	if in.DisplayMode == nil {
		in.DisplayMode = req.DisplayModeCamel
	}
	if in.DisplayMode == nil {
		in.DisplayMode = req.Mode
	}
	if in.StartPoint == nil {
		in.StartPoint = req.StartPointCamel
	}
	if in.EndPoint == nil {
		in.EndPoint = req.EndPointCamel
	}
	if in.StartArrowhead == nil {
		in.StartArrowhead = req.StartArrowheadCamel
	}
	if in.EndArrowhead == nil {
		in.EndArrowhead = req.EndArrowheadCamel
	}
	if in.ZIndex == nil {
		in.ZIndex = req.ZIndexCamel
	}

	res, err := s.noteOps.UpdateWhiteboardElement(r.Context(), whiteboardRefFromRequest(r), elemRefFromRequest(r), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteWhiteboardElement(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	res, err := s.noteOps.DeleteWhiteboardElement(r.Context(), whiteboardRefFromRequest(r), elemRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConnectWhiteboardElements(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	var req struct {
		noteops.ConnectWhiteboardElementsInput
		FromElementIDCamel  string   `json:"fromElementId"`
		From                string   `json:"from"`
		ToElementIDCamel    string   `json:"toElementId"`
		To                  string   `json:"to"`
		FromAnchorCamel     string   `json:"fromAnchor"`
		ToAnchorCamel       string   `json:"toAnchor"`
		StrokeStyleCamel    string   `json:"strokeStyle"`
		Style               string   `json:"style"`
		StrokeColorCamel    string   `json:"strokeColor"`
		Color               string   `json:"color"`
		StrokeWidthCamel    *float64 `json:"strokeWidth"`
		StartArrowheadCamel string   `json:"startArrowhead"`
		EndArrowheadCamel   string   `json:"endArrowhead"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	in := req.ConnectWhiteboardElementsInput
	if in.FromElementID == "" {
		in.FromElementID = req.FromElementIDCamel
	}
	if in.FromElementID == "" {
		in.FromElementID = req.From
	}
	if in.ToElementID == "" {
		in.ToElementID = req.ToElementIDCamel
	}
	if in.ToElementID == "" {
		in.ToElementID = req.To
	}
	if in.FromAnchor == "" {
		in.FromAnchor = req.FromAnchorCamel
	}
	if in.ToAnchor == "" {
		in.ToAnchor = req.ToAnchorCamel
	}
	if in.StrokeStyle == "" {
		in.StrokeStyle = req.StrokeStyleCamel
	}
	if in.StrokeStyle == "" {
		in.StrokeStyle = req.Style
	}
	if in.StrokeColor == "" {
		in.StrokeColor = req.StrokeColorCamel
	}
	if in.StrokeColor == "" {
		in.StrokeColor = req.Color
	}
	if in.StrokeWidth == nil {
		in.StrokeWidth = req.StrokeWidthCamel
	}
	if in.StartArrowhead == "" {
		in.StartArrowhead = req.StartArrowheadCamel
	}
	if in.EndArrowhead == "" {
		in.EndArrowhead = req.EndArrowheadCamel
	}

	res, err := s.noteOps.ConnectWhiteboardElements(r.Context(), whiteboardRefFromRequest(r), in)
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleClearWhiteboardElements(w http.ResponseWriter, r *http.Request) {
	if s.noteOps == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "note service unavailable")
		return
	}
	wb, err := s.noteOps.ClearWhiteboardElements(r.Context(), whiteboardRefFromRequest(r))
	if err != nil {
		writeNoteOpsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wb)
}

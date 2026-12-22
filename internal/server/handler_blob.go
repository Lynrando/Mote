package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/store/storage"
)

func (s *Server) handleBlobUpload(w http.ResponseWriter, r *http.Request) {
	s.streamBlobUpload(w, r, "", s.cfg.MaxBlobBytes())
}

// handleBlobTicketUpload accepts a single-use capability-signed HTTP upload (raw PUT/POST or multipart/form-data)
// minted via MCP create_blob_upload_url so external tools can stream large binaries directly without base64.
func (s *Server) handleBlobTicketUpload(w http.ResponseWriter, r *http.Request) {
	if s.blobSvc == nil || s.uploadMgr == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "blob service unavailable")
		return
	}
	ticket, ok := s.uploadMgr.ConsumeTicket(r.PathValue("ticket"))
	if !ok {
		writeErrorJSON(w, http.StatusUnauthorized, "invalid_upload_ticket", blob.ErrInvalidUploadTicket.Error())
		return
	}
	maxBytes := ticket.MaxBytes
	if maxBytes <= 0 || maxBytes > s.cfg.MaxBlobBytes() {
		maxBytes = s.cfg.MaxBlobBytes()
	}
	s.streamBlobUpload(w, r, ticket.ContentType, maxBytes)
}

func (s *Server) streamBlobUpload(w http.ResponseWriter, r *http.Request, fallbackContentType string, maxBytes int64) {
	if s.blobSvc == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "blob service unavailable")
		return
	}
	q := r.URL.Query()
	var width, height *int
	if raw := strings.TrimSpace(q.Get("width")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			width = &n
		}
	}
	if raw := strings.TrimSpace(q.Get("height")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			height = &n
		}
	}

	if maxBytes <= 0 {
		maxBytes = s.cfg.MaxBlobBytes()
	}
	var (
		reader      io.Reader
		contentType string
	)

	ctHeader := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ctHeader)

	if strings.EqualFold(mediaType, "multipart/form-data") {
		// Allow small multipart envelope overhead above maxBlobBytes.
		r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(1<<20))
		mr, err := r.MultipartReader()
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_multipart", err.Error())
			return
		}
		var filePart io.Reader
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(err, &maxBytesErr) {
					writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "blob exceeds max_blob_bytes")
					return
				}
				writeErrorJSON(w, http.StatusBadRequest, "invalid_multipart", err.Error())
				return
			}
			if part.FormName() == "file" || part.FileName() != "" {
				filePart = part
				contentType = part.Header.Get("Content-Type")
				break
			}
			_ = part.Close()
		}
		if filePart == nil {
			writeErrorJSON(w, http.StatusBadRequest, "missing_file", "multipart form must include a \"file\" field")
			return
		}
		reader = filePart
	} else {
		reader = http.MaxBytesReader(w, r.Body, maxBytes+1)
		contentType = ctHeader
	}
	if strings.TrimSpace(contentType) == "" || strings.EqualFold(strings.TrimSpace(contentType), "application/x-www-form-urlencoded") {
		contentType = fallbackContentType
	}

	res, err := s.blobSvc.Upload(r.Context(), contentType, reader, width, height)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		switch {
		case errors.Is(err, blob.ErrPayloadTooLarge) || errors.As(err, &maxBytesErr):
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "blob exceeds max_blob_bytes")
		case errors.Is(err, blob.ErrEmptyPayload):
			writeErrorJSON(w, http.StatusBadRequest, "empty_payload", err.Error())
		default:
			writeErrorJSON(w, http.StatusInternalServerError, "blob_upload_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleBlobFetchURL(w http.ResponseWriter, r *http.Request) {
	if s.blobSvc == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "blob service unavailable")
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.blobSvc.FetchURL(r.Context(), req.URL)
	if err != nil {
		switch {
		case errors.Is(err, blob.ErrInvalidURL):
			writeErrorJSON(w, http.StatusBadRequest, "invalid_url", err.Error())
		case errors.Is(err, blob.ErrUnsupportedImageType):
			writeErrorJSON(w, http.StatusUnsupportedMediaType, "unsupported_media_type", err.Error())
		case errors.Is(err, blob.ErrPayloadTooLarge):
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", err.Error())
		case errors.Is(err, blob.ErrEmptyPayload):
			writeErrorJSON(w, http.StatusBadRequest, "empty_payload", err.Error())
		case errors.Is(err, blob.ErrFetchFailed):
			writeErrorJSON(w, http.StatusBadGateway, "fetch_failed", err.Error())
		default:
			writeErrorJSON(w, http.StatusInternalServerError, "blob_fetch_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleBlobGet(w http.ResponseWriter, r *http.Request) {
	if s.blobSvc == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "unavailable", "blob service unavailable")
		return
	}
	sha := r.PathValue("sha256")
	meta, err := s.blobSvc.GetMetadata(r.Context(), sha)
	if err != nil {
		switch {
		case errors.Is(err, blob.ErrInvalidHash):
			writeErrorJSON(w, http.StatusBadRequest, "invalid_sha256", err.Error())
		case errors.Is(err, storage.ErrNotFound):
			writeErrorJSON(w, http.StatusNotFound, "not_found", "blob not found")
		default:
			writeErrorJSON(w, http.StatusInternalServerError, "blob_get_failed", err.Error())
		}
		return
	}

	// Whitelisted thumbnail path (?thumb=w400|w800).
	if thumb := strings.TrimSpace(r.URL.Query().Get("thumb")); thumb != "" {
		if _, ok := blob.ThumbWhitelist[thumb]; !ok {
			writeErrorJSON(w, http.StatusBadRequest, "invalid_thumb", blob.ErrInvalidThumbSpec.Error())
			return
		}
		etag := fmt.Sprintf(`"%s-%s"`, meta.SHA256, thumb)
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		if matchesETag(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}

		data, mimeType, err := s.blobSvc.GetThumbnail(r.Context(), meta, thumb)
		if err != nil {
			if errors.Is(err, blob.ErrNotImage) {
				writeErrorJSON(w, http.StatusUnsupportedMediaType, "not_an_image", err.Error())
				return
			}
			writeErrorJSON(w, http.StatusInternalServerError, "thumb_failed", err.Error())
			return
		}
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}

	etag := fmt.Sprintf(`"%s"`, meta.SHA256)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", meta.MimeType)

	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	if rangeHdr := strings.TrimSpace(r.Header.Get("Range")); rangeHdr != "" {
		start, end, ok := parseSingleByteRange(rangeHdr, meta.SizeBytes)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", meta.SizeBytes))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		length := end - start + 1
		rc, _, err := s.blobSvc.OpenRange(r.Context(), meta, start, length)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				writeErrorJSON(w, http.StatusNotFound, "not_found", "blob object missing")
				return
			}
			writeErrorJSON(w, http.StatusInternalServerError, "blob_range_failed", err.Error())
			return
		}
		defer rc.Close()

		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, meta.SizeBytes))
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.Copy(w, rc)
		return
	}

	rc, _, err := s.blobSvc.Open(r.Context(), meta)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "not_found", "blob object missing")
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "blob_open_failed", err.Error())
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Length", strconv.FormatInt(meta.SizeBytes, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

func matchesETag(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" {
		return false
	}
	for _, part := range strings.Split(ifNoneMatch, ",") {
		p := strings.TrimSpace(part)
		if p == "*" || p == etag || strings.TrimPrefix(p, "W/") == etag {
			return true
		}
	}
	return false
}

func parseSingleByteRange(hdr string, totalSize int64) (start, end int64, ok bool) {
	if totalSize <= 0 || !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(hdr, "bytes="))
	if strings.Contains(spec, ",") {
		return 0, 0, false
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, false
	}
	left := strings.TrimSpace(spec[:dash])
	right := strings.TrimSpace(spec[dash+1:])

	if left == "" {
		suffix, err := strconv.ParseInt(right, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix >= totalSize {
			return 0, totalSize - 1, true
		}
		return totalSize - suffix, totalSize - 1, true
	}

	s, err := strconv.ParseInt(left, 10, 64)
	if err != nil || s < 0 || s >= totalSize {
		return 0, 0, false
	}
	if right == "" {
		return s, totalSize - 1, true
	}
	e, err := strconv.ParseInt(right, 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= totalSize {
		e = totalSize - 1
	}
	return s, e, true
}

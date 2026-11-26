package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/store/storage"
)

type blobsExistsReq struct {
	Hashes []string `json:"hashes"`
}

func (s *Server) handleBlobsExists(w http.ResponseWriter, r *http.Request) {
	var req blobsExistsReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.blobSvc.Exists(r.Context(), req.Hashes)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "blobs_exists_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBlobPut(w http.ResponseWriter, r *http.Request) {
	sha := r.PathValue("sha256")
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

	// Hard limit request stream size with http.MaxBytesReader (+1 byte to trigger overflow detection cleanly).
	limitedBody := http.MaxBytesReader(w, r.Body, s.cfg.MaxBlobBytes()+1)
	resp, err := s.blobSvc.PutStream(r.Context(), sha, r.Header.Get("Content-Type"), limitedBody, r.ContentLength, width, height)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		switch {
		case errors.Is(err, blob.ErrPayloadTooLarge) || errors.As(err, &maxBytesErr):
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "payload_too_large", "blob exceeds max_blob_bytes")
		case errors.Is(err, blob.ErrInvalidHash):
			writeErrorJSON(w, http.StatusBadRequest, "invalid_sha256", err.Error())
		case errors.Is(err, blob.ErrHashMismatch):
			writeErrorJSON(w, http.StatusBadRequest, "sha256_mismatch", err.Error())
		default:
			writeErrorJSON(w, http.StatusInternalServerError, "blob_put_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleBlobGet(w http.ResponseWriter, r *http.Request) {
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

// parseSingleByteRange parses "bytes=start-end", "bytes=start-", or "bytes=-suffix".
func parseSingleByteRange(hdr string, totalSize int64) (start, end int64, ok bool) {
	if totalSize <= 0 || !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(hdr, "bytes="))
	if strings.Contains(spec, ",") {
		// Multi-range not needed; reject cleanly as unsatisfiable or fall back.
		return 0, 0, false
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, false
	}
	left := strings.TrimSpace(spec[:dash])
	right := strings.TrimSpace(spec[dash+1:])

	if left == "" {
		// Suffix range: bytes=-N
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

package desktop

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
)

const (
	// VaultAssetScheme is the read-only custom URL scheme that lets sandboxed HTML blocks
	// and media preview WebViews display images, PDFs, and audio stored in the active local
	// Mote vault CAS blob store (`mote-asset://<64-hex-sha256>`) without ever exposing
	// arbitrary local `file://` paths.
	VaultAssetScheme = "mote-asset"

	// VaultAssetDefaultCSP locks generic vault assets (images, SVG, raw blobs) in a strict sandbox.
	VaultAssetDefaultCSP = "default-src 'none'; sandbox"

	// VaultMediaPreviewCSP permits WebKit/WebView2/WebKitGTK built-in native PDF viewers and
	// `<audio>` media controllers to render `mote-asset://blob/<sha256>` with zero network access
	// and zero script execution.
	VaultMediaPreviewCSP = "default-src 'none'; img-src 'self' data: blob: mote-asset:; media-src 'self' data: blob: mote-asset:; object-src 'self' mote-asset:; frame-src 'self' mote-asset:; style-src 'unsafe-inline'; connect-src 'none'; form-action 'none'"
)

// NewVaultAssetHandler returns a strictly read-only http.Handler serving CAS blobs
// from the active vault returned by getBlobSvc.
//
// Accepted URL forms:
//   - mote-asset://<64-hex-sha256>
//   - mote-asset://blob/<64-hex-sha256>
//   - mote-asset://localhost/<64-hex-sha256>
//
// HEAD responses are served strictly from blob metadata (sniffing at most 512 bytes when
// stored MIME metadata is empty). GET responses stream directly from disk via
// http.ServeContent (supporting HTTP Range requests) without buffering the full blob.
// Any non-GET/HEAD method, path traversal, non-64-hex identifier, or unknown hash is rejected.
func NewVaultAssetHandler(getBlobSvc func() *blob.Service) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		sha, ok := extractVaultAssetSHA256(r)
		if !ok {
			http.Error(w, "invalid asset hash", http.StatusBadRequest)
			return
		}
		var svc *blob.Service
		if getBlobSvc != nil {
			svc = getBlobSvc()
		}
		if svc == nil {
			http.Error(w, "vault unavailable", http.StatusNotFound)
			return
		}
		meta, err := svc.GetMetadata(r.Context(), sha)
		if err != nil {
			http.Error(w, "asset not found", http.StatusNotFound)
			return
		}
		mimeType := strings.TrimSpace(meta.MimeType)
		if mimeType == "" {
			mimeType = sniffVaultAssetMIME(r, svc, meta)
		}
		if r.Method == http.MethodHead {
			setVaultAssetHeaders(w, mimeType)
			if meta.SizeBytes >= 0 {
				w.Header().Set("Content-Length", strconv.FormatInt(meta.SizeBytes, 10))
			}
			w.WriteHeader(http.StatusOK)
			return
		}

		rc, info, err := svc.Open(r.Context(), meta)
		if err != nil {
			http.Error(w, "asset not found", http.StatusNotFound)
			return
		}
		defer rc.Close()

		setVaultAssetHeaders(w, mimeType)
		if rs, seekable := rc.(io.ReadSeekCloser); seekable {
			http.ServeContent(w, r, "", time.Time{}, rs)
			return
		}
		size := info.Size
		if size <= 0 && meta.SizeBytes > 0 {
			size = meta.SizeBytes
		}
		serveNonSeekableVaultAsset(w, r, svc, meta, rc, size, mimeType)
	})
}

func setVaultAssetHeaders(w http.ResponseWriter, mimeType string) {
	if mimeType != "" {
		w.Header().Set("Content-Type", mimeType)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if isVaultMediaPreviewMIME(mimeType) {
		w.Header().Set("Content-Security-Policy", VaultMediaPreviewCSP)
	} else {
		w.Header().Set("Content-Security-Policy", VaultAssetDefaultCSP)
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Accept-Ranges", "bytes")
}

func isVaultMediaPreviewMIME(mimeType string) bool {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(mimeType)), ";")
	base = strings.TrimSpace(base)
	return base == "application/pdf" || strings.HasPrefix(base, "audio/") || base == "application/ogg"
}

func sniffVaultAssetMIME(r *http.Request, svc *blob.Service, meta *model.Blob) string {
	rc, _, err := svc.OpenRange(r.Context(), meta, 0, 512)
	if err != nil {
		return "application/octet-stream"
	}
	defer rc.Close()
	var buf [512]byte
	n, _ := io.ReadFull(rc, buf[:])
	if n == 0 {
		return "application/octet-stream"
	}
	return http.DetectContentType(buf[:n])
}

func serveNonSeekableVaultAsset(w http.ResponseWriter, r *http.Request, svc *blob.Service, meta *model.Blob, rc io.ReadCloser, size int64, mimeType string) {
	var prefix []byte
	if mimeType == "" {
		var buf [512]byte
		n, err := io.ReadFull(rc, buf[:])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			http.Error(w, "asset not found", http.StatusNotFound)
			return
		}
		prefix = buf[:n]
		w.Header().Set("Content-Type", http.DetectContentType(prefix))
	}
	if rangeHdr := strings.TrimSpace(r.Header.Get("Range")); rangeHdr != "" && size > 0 {
		start, end, ok := parseSingleAssetByteRange(rangeHdr, size)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		length := end - start + 1
		rrc, _, err := svc.OpenRange(r.Context(), meta, start, length)
		if err != nil {
			http.Error(w, "asset not found", http.StatusNotFound)
			return
		}
		defer rrc.Close()
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.Copy(w, rrc)
		return
	}
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if len(prefix) > 0 {
		if _, err := w.Write(prefix); err != nil {
			return
		}
	}
	_, _ = io.Copy(w, rc)
}

func parseSingleAssetByteRange(hdr string, size int64) (int64, int64, bool) {
	if size <= 0 || !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(hdr, "bytes="))
	if spec == "" || strings.Contains(spec, ",") {
		return 0, 0, false
	}
	startStr, endStr, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, false
	}
	startStr = strings.TrimSpace(startStr)
	endStr = strings.TrimSpace(endStr)
	if startStr == "" {
		suffix, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix >= size {
			return 0, size - 1, true
		}
		return size - suffix, size - 1, true
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	if endStr == "" {
		return start, size - 1, true
	}
	end, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || end < start {
		return 0, 0, false
	}
	if end >= size {
		end = size - 1
	}
	return start, end, true
}

func extractVaultAssetSHA256(r *http.Request) (string, bool) {
	if r == nil || r.URL == nil {
		return "", false
	}
	host := strings.TrimSpace(r.URL.Host)
	rawPath := strings.Trim(strings.TrimSpace(r.URL.Path), "/")

	var candidate string
	switch {
	case isValidSHA256Hex(host) && rawPath == "":
		candidate = host
	case (strings.EqualFold(host, "blob") || strings.EqualFold(host, "localhost") || host == "") && isValidSHA256Hex(rawPath):
		candidate = rawPath
	default:
		return "", false
	}
	return strings.ToLower(candidate), true
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isDigit := ch >= '0' && ch <= '9'
		isLower := ch >= 'a' && ch <= 'f'
		isUpper := ch >= 'A' && ch <= 'F'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}
	return true
}

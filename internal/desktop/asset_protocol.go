package desktop

import (
	"net/http"
	"strings"

	"github.com/Lynrando/Mote/internal/service/blob"
)

// VaultAssetScheme is the read-only custom URL scheme that lets sandboxed HTML blocks
// display images and media stored in the active local Mote vault CAS blob store
// (`mote-asset://<64-hex-sha256>`) without ever exposing arbitrary local `file://` paths.
const VaultAssetScheme = "mote-asset"

// NewVaultAssetHandler returns a strictly read-only http.Handler serving CAS blobs
// from the active vault returned by getBlobSvc.
//
// Accepted URL forms:
//   - mote-asset://<64-hex-sha256>
//   - mote-asset://blob/<64-hex-sha256>
//   - mote-asset://localhost/<64-hex-sha256>
//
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
		data, mimeType, err := svc.ReadBytes(r.Context(), sha)
		if err != nil {
			http.Error(w, "asset not found", http.StatusNotFound)
			return
		}
		if strings.TrimSpace(mimeType) == "" {
			mimeType = http.DetectContentType(data)
		}
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	})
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

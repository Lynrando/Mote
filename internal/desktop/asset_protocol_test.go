package desktop

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func TestVaultAssetProtocolHandlerSecurityAndServing(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()
	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	blobSvc := blob.NewService(dbStore, localStore, 10<<20, filepath.Join(dir, "thumbs"), 32)

	// Minimal 1x1 valid PNG payload.
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
	uploaded, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(pngBytes), nil, nil)
	if err != nil {
		t.Fatalf("blobSvc.Upload: %v", err)
	}
	sha := uploaded.SHA256

	handler := NewVaultAssetHandler(func() *blob.Service { return blobSvc })

	// 1. Direct host form: mote-asset://<sha256>
	for _, rawURL := range []string{
		"mote-asset://" + sha,
		"mote-asset://" + strings.ToUpper(sha),
		"mote-asset://blob/" + sha,
		"mote-asset://localhost/" + sha,
	} {
		req := httptest.NewRequest(http.MethodGet, rawURL, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: expected 200, got %d (%s)", rawURL, rec.Code, rec.Body.String())
		}
		if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
			t.Fatalf("GET %s: returned bytes mismatch", rawURL)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "image/png") {
			t.Fatalf("GET %s: expected image/png Content-Type, got %q", rawURL, got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("GET %s: expected nosniff header, got %q", rawURL, got)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != VaultAssetDefaultCSP {
			t.Fatalf("GET %s: expected strict sandboxed asset CSP %q, got %q", rawURL, VaultAssetDefaultCSP, got)
		}
	}

	// 1b. PDF and Audio blobs receive VaultMediaPreviewCSP (no bare sandbox plugin block, strict zero-network).
	pdfPayload := []byte("%PDF-1.7\n1 0 obj << /Type /Pages /Count 2 >> endobj\n%%EOF\n")
	pdfBlob, err := blobSvc.Upload(ctx, "application/pdf", bytes.NewReader(pdfPayload), nil, nil)
	if err != nil {
		t.Fatalf("upload PDF blob: %v", err)
	}
	audioPayload := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	audioBlob, err := blobSvc.Upload(ctx, "audio/wav; codecs=1", bytes.NewReader(audioPayload), nil, nil)
	if err != nil {
		t.Fatalf("upload audio blob: %v", err)
	}
	for _, tc := range []struct {
		name string
		sha  string
		want []byte
	}{
		{name: "pdf", sha: pdfBlob.SHA256, want: pdfPayload},
		{name: "audio", sha: audioBlob.SHA256, want: audioPayload},
	} {
		rawURL := "mote-asset://blob/" + tc.sha
		for _, method := range []string{http.MethodHead, http.MethodGet} {
			req := httptest.NewRequest(method, rawURL, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s (%s): expected 200, got %d", method, rawURL, tc.name, rec.Code)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("%s %s (%s): expected nosniff, got %q", method, rawURL, tc.name, got)
			}
			csp := rec.Header().Get("Content-Security-Policy")
			if csp != VaultMediaPreviewCSP {
				t.Fatalf("%s %s (%s): expected VaultMediaPreviewCSP %q, got %q", method, rawURL, tc.name, VaultMediaPreviewCSP, csp)
			}
			if strings.Contains(csp, "sandbox") || !strings.Contains(csp, "connect-src 'none'") || !strings.Contains(csp, "form-action 'none'") {
				t.Fatalf("%s %s (%s): unexpected CSP directives: %q", method, rawURL, tc.name, csp)
			}
			if method == http.MethodGet && !bytes.Equal(rec.Body.Bytes(), tc.want) {
				t.Fatalf("GET %s (%s): body mismatch", rawURL, tc.name)
			}
		}
		// Verify HTTP Range request works for PDF/Audio seeking.
		rangeReq := httptest.NewRequest(http.MethodGet, rawURL, nil)
		rangeReq.Header.Set("Range", "bytes=0-3")
		rangeRec := httptest.NewRecorder()
		handler.ServeHTTP(rangeRec, rangeReq)
		if rangeRec.Code != http.StatusPartialContent || !bytes.Equal(rangeRec.Body.Bytes(), tc.want[:4]) {
			t.Fatalf("Range GET %s (%s): expected 206 with first 4 bytes, got %d (%q)", rawURL, tc.name, rangeRec.Code, rangeRec.Body.Bytes())
		}
	}

	// 2. HEAD returns 200 with empty body.
	headReq := httptest.NewRequest(http.MethodHead, "mote-asset://"+sha, nil)
	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD expected 200 with empty body, got %d len=%d", headRec.Code, headRec.Body.Len())
	}

	// 3. Reject mutating HTTP methods.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, "mote-asset://"+sha, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s expected 405, got %d", method, rec.Code)
		}
	}

	// 4. Reject path traversal, non-64-hex, and arbitrary file paths.
	for _, badURL := range []string{
		"mote-asset://etc/passwd",
		"mote-asset://localhost/../../etc/passwd",
		"mote-asset://short",
		"mote-asset://" + sha + "/extra",
		"mote-asset://evil/" + sha,
		"mote-asset://" + strings.Repeat("z", 64),
	} {
		req := httptest.NewRequest(http.MethodGet, badURL, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s expected 400, got %d", badURL, rec.Code)
		}
	}

	// 5. Unknown 64-hex hash returns 404.
	missingReq := httptest.NewRequest(http.MethodGet, "mote-asset://"+strings.Repeat("0", 64), nil)
	missingRec := httptest.NewRecorder()
	handler.ServeHTTP(missingRec, missingReq)
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("missing hash expected 404, got %d", missingRec.Code)
	}

	// 6. CSP permits mote-asset: for images/media while blocking exfiltration.
	if !strings.Contains(HTMLBlockCSP, "img-src mote-asset:") || !strings.Contains(HTMLBlockCSP, "media-src mote-asset:") {
		t.Fatalf("expected HTMLBlockCSP to permit mote-asset: in img-src and media-src, got %q", HTMLBlockCSP)
	}
	if !strings.Contains(HTMLBlockCSP, "connect-src 'none'") || !strings.Contains(HTMLBlockCSP, "frame-src 'none'") {
		t.Fatalf("expected HTMLBlockCSP to keep zero-exfiltration rules, got %q", HTMLBlockCSP)
	}
}

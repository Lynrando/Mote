package blob_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 60, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestBlobUploadDedupeAndThumbnails(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	ls, err := local.New(dataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	svc := blob.NewService(store, ls, 1024*1024, filepath.Join(dataDir, "cache", "thumbs"), 10)

	rawPNG := makePNG(t, 1200, 600)
	res, err := svc.Upload(ctx, "image/png", bytes.NewReader(rawPNG), nil, nil)
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if res.URL != "/api/v1/blobs/"+res.SHA256 {
		t.Fatalf("unexpected url: %s", res.URL)
	}
	if res.Width == nil || *res.Width != 1200 || res.Height == nil || *res.Height != 600 {
		t.Fatalf("expected auto-detected 1200x600, got %v x %v", res.Width, res.Height)
	}

	// Second upload deduplicates cleanly to same SHA256.
	res2, err := svc.Upload(ctx, "image/png", bytes.NewReader(rawPNG), nil, nil)
	if err != nil || res2.SHA256 != res.SHA256 {
		t.Fatalf("expected dedupe match, got %+v err=%v", res2, err)
	}

	meta, err := svc.GetMetadata(ctx, res.SHA256)
	if err != nil {
		t.Fatalf("GetMetadata: %v", err)
	}
	thumbBytes, thumbMIME, err := svc.GetThumbnail(ctx, meta, "w400")
	if err != nil {
		t.Fatalf("GetThumbnail: %v", err)
	}
	if thumbMIME != "image/jpeg" || len(thumbBytes) == 0 {
		t.Fatalf("unexpected thumb mime=%s len=%d", thumbMIME, len(thumbBytes))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(thumbBytes))
	if err != nil || cfg.Width != 400 || cfg.Height != 200 {
		t.Fatalf("expected 400x200 thumbnail, got %dx%d err=%v", cfg.Width, cfg.Height, err)
	}

	// Exceeding maxBlobBytes must return ErrPayloadTooLarge.
	tinySvc := blob.NewService(store, ls, 16, filepath.Join(dataDir, "cache", "thumbs"), 10)
	if _, err := tinySvc.Upload(ctx, "text/plain", bytes.NewReader(make([]byte, 64)), nil, nil); err != blob.ErrPayloadTooLarge {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
}

func TestFetchURLValidationSniffingAndLimits(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	ls, err := local.New(dataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}

	rawPNG := makePNG(t, 64, 32)
	rawSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16"/></svg>`)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(rawPNG)
		case "/sniff.bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(rawPNG)
		case "/vector.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write(rawSVG)
		case "/page.html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body>not an image</body></html>"))
		case "/spoofed.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("<html><body>spoofed html</body></html>"))
		case "/big.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(rawPNG)
			_, _ = w.Write(make([]byte, 4096))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := blob.NewService(store, ls, 1024*1024, filepath.Join(dataDir, "cache", "thumbs"), 10)
	svc.SetHTTPClient(ts.Client())

	// 1. Valid PNG fetch
	res, err := svc.FetchURL(ctx, ts.URL+"/ok.png")
	if err != nil {
		t.Fatalf("FetchURL ok.png: %v", err)
	}
	if res.MimeType != "image/png" || res.Width == nil || *res.Width != 64 || res.Height == nil || *res.Height != 32 {
		t.Fatalf("unexpected fetch result: %+v", res)
	}

	// 2. Octet-stream sniffed as image/png and deduplicated to same SHA256
	sniffed, err := svc.FetchURL(ctx, ts.URL+"/sniff.bin")
	if err != nil || sniffed.SHA256 != res.SHA256 || sniffed.MimeType != "image/png" {
		t.Fatalf("expected sniffed dedupe match, got %+v err=%v", sniffed, err)
	}

	// 3. Valid SVG fetch
	svgRes, err := svc.FetchURL(ctx, ts.URL+"/vector.svg")
	if err != nil || svgRes.MimeType != "image/svg+xml" {
		t.Fatalf("FetchURL vector.svg: res=%+v err=%v", svgRes, err)
	}

	// 4. Reject non-http(s) URL schemes
	for _, bad := range []string{"", "file:///etc/passwd", "ftp://example.com/a.png", "javascript:alert(1)"} {
		if _, err := svc.FetchURL(ctx, bad); !errors.Is(err, blob.ErrInvalidURL) {
			t.Fatalf("expected ErrInvalidURL for %q, got %v", bad, err)
		}
	}

	// 5. Reject HTML & spoofed image/png HTML
	if _, err := svc.FetchURL(ctx, ts.URL+"/page.html"); !errors.Is(err, blob.ErrUnsupportedImageType) {
		t.Fatalf("expected ErrUnsupportedImageType for page.html, got %v", err)
	}
	if _, err := svc.FetchURL(ctx, ts.URL+"/spoofed.png"); !errors.Is(err, blob.ErrUnsupportedImageType) {
		t.Fatalf("expected ErrUnsupportedImageType for spoofed.png, got %v", err)
	}

	// 6. Non-2xx returns ErrFetchFailed
	if _, err := svc.FetchURL(ctx, ts.URL+"/missing.png"); !errors.Is(err, blob.ErrFetchFailed) {
		t.Fatalf("expected ErrFetchFailed for 404, got %v", err)
	}

	// 7. Oversized image rejected with ErrPayloadTooLarge
	smallSvc := blob.NewService(store, ls, 1024, filepath.Join(dataDir, "cache", "thumbs"), 10)
	smallSvc.SetHTTPClient(ts.Client())
	if _, err := smallSvc.FetchURL(ctx, ts.URL+"/big.png"); !errors.Is(err, blob.ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge for big.png, got %v", err)
	}
}

package blob_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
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

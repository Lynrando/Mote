package blob

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func makeTestPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestUploadManagerTicketsSingleUseAndExpiry(t *testing.T) {
	mgr := NewUploadManager(10<<20, t.TempDir())
	defer mgr.Close()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	mgr.SetNowFunc(func() time.Time { return now })

	ticket, err := mgr.CreateTicket("default", "image/png", "chart.png")
	if err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	if ticket.Token == "" || ticket.MaxBytes != 10<<20 {
		t.Fatalf("unexpected ticket: %+v", ticket)
	}

	// First consume succeeds
	got, ok := mgr.ConsumeTicket(ticket.Token)
	if !ok || got.ContentType != "image/png" || got.Filename != "chart.png" || got.TenantID != "default" {
		t.Fatalf("first ConsumeTicket failed: ok=%v got=%+v", ok, got)
	}

	// Second consume MUST fail (strictly single-use)
	if _, ok := mgr.ConsumeTicket(ticket.Token); ok {
		t.Fatal("reused upload ticket must be rejected")
	}

	// Expiry enforcement
	t2, err := mgr.CreateTicket("default", "image/webp", "pic.webp")
	if err != nil {
		t.Fatalf("CreateTicket 2: %v", err)
	}
	now = now.Add(UploadTicketTTL + time.Second)
	if _, ok := mgr.ConsumeTicket(t2.Token); ok {
		t.Fatal("expired upload ticket must be rejected")
	}
}

func TestUploadManagerChunkedBase64AssemblyAndLimits(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	ls, err := local.New(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	svc := NewService(store, ls, 1024*1024, filepath.Join(dir, "thumbs"), 16)
	tmpDir := filepath.Join(dir, "chunks")
	mgr := NewUploadManager(1024*1024, tmpDir)
	defer mgr.Close()

	pngBytes := makeTestPNGBytes(t, 120, 80)
	if len(pngBytes) < 100 {
		t.Fatalf("expected non-trivial png, got %d bytes", len(pngBytes))
	}

	// Split PNG into 3 arbitrary chunks and verify data URI + whitespace stripping
	c0 := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes[:len(pngBytes)/3]) + "\n"
	c1 := base64.RawStdEncoding.EncodeToString(pngBytes[len(pngBytes)/3 : 2*len(pngBytes)/3])
	c2 := base64.StdEncoding.EncodeToString(pngBytes[2*len(pngBytes)/3:])

	b0, ct0, err := DecodeBase64Payload(c0, "")
	if err != nil || ct0 != "image/png" {
		t.Fatalf("DecodeBase64Payload chunk 0: ct=%q err=%v", ct0, err)
	}
	r0, err := mgr.AppendChunk("", 0, b0, ct0)
	if err != nil || r0.UploadID == "" || r0.NextIndex != 1 {
		t.Fatalf("AppendChunk 0: %+v err=%v", r0, err)
	}

	// Out-of-order chunk index must fail without corrupting session
	if _, err := mgr.AppendChunk(r0.UploadID, 2, []byte("bad"), ""); !errors.Is(err, ErrInvalidChunkIndex) {
		t.Fatalf("expected ErrInvalidChunkIndex, got %v", err)
	}

	b1, _, err := DecodeBase64Payload(c1, "")
	if err != nil {
		t.Fatalf("DecodeBase64Payload chunk 1: %v", err)
	}
	if _, err := mgr.AppendChunk(r0.UploadID, 1, b1, ""); err != nil {
		t.Fatalf("AppendChunk 1: %v", err)
	}

	b2, _, err := DecodeBase64Payload(c2, "")
	if err != nil {
		t.Fatalf("DecodeBase64Payload chunk 2: %v", err)
	}
	if _, err := mgr.AppendChunk(r0.UploadID, 2, b2, ""); err != nil {
		t.Fatalf("AppendChunk 2: %v", err)
	}

	res, err := mgr.FinalizeChunkSession(ctx, svc, r0.UploadID, "")
	if err != nil {
		t.Fatalf("FinalizeChunkSession: %v", err)
	}
	if res.MimeType != "image/png" || res.SizeBytes != int64(len(pngBytes)) || res.Width == nil || *res.Width != 120 || res.Height == nil || *res.Height != 80 {
		t.Fatalf("unexpected assembled upload result: %+v", res)
	}

	// Temp file MUST be deleted after finalize
	entries, _ := os.ReadDir(tmpDir)
	if len(entries) != 0 {
		t.Fatalf("expected temp chunk dir to be empty after finalize, found %d files", len(entries))
	}

	// Size cap enforcement
	smallMgr := NewUploadManager(32, t.TempDir())
	defer smallMgr.Close()
	s0, err := smallMgr.AppendChunk("", 0, make([]byte, 20), "application/octet-stream")
	if err != nil {
		t.Fatalf("small chunk 0: %v", err)
	}
	if _, err := smallMgr.AppendChunk(s0.UploadID, 1, make([]byte, 20), ""); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
}

package blob_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func sha256Str(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func makeTestPNG(t *testing.T, w, h int) []byte {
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

func TestBlobPutStreamSHA256AndThumbnails(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "blobs.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	loc, err := local.New("local", dataDir, false)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	reg := storage.NewRegistry()
	_ = reg.Register(loc, false)
	_ = reg.SetDefault("local")

	svc := blob.NewService(store, reg, 1024*1024, 30, filepath.Join(dataDir, "cache", "thumbs"), 64)

	// 1. Mismatched SHA-256 must fail and clean up storage + DB.
	imgBytes := makeTestPNG(t, 1000, 500)
	realSHA := sha256Str(imgBytes)
	fakeSHA := sha256Str([]byte("different-content"))

	_, err = svc.PutStream(ctx, fakeSHA, "image/png", bytes.NewReader(imgBytes), int64(len(imgBytes)), nil, nil)
	if !errors.Is(err, blob.ErrHashMismatch) {
		t.Fatalf("expected ErrHashMismatch, got %v", err)
	}
	fakeKey, _ := storage.KeyForSHA256(fakeSHA)
	if _, err := loc.Stat(ctx, fakeKey); err != storage.ErrNotFound {
		t.Fatalf("expected mismatched blob deleted from storage, got %v", err)
	}

	// 2. Valid streaming upload succeeds.
	w, h := 1000, 500
	putRes, err := svc.PutStream(ctx, realSHA, "image/png", bytes.NewReader(imgBytes), int64(len(imgBytes)), &w, &h)
	if err != nil {
		t.Fatalf("PutStream valid: %v", err)
	}
	if putRes.SHA256 != realSHA || putRes.SizeBytes != int64(len(imgBytes)) {
		t.Fatalf("unexpected PutStream result: %+v", putRes)
	}

	// 3. Exists check returns existing + missing.
	ex, err := svc.Exists(ctx, []string{realSHA, fakeSHA})
	if err != nil {
		t.Fatalf("Exists: %v", err)
	}
	if len(ex.Existing) != 1 || ex.Existing[0] != realSHA || len(ex.Missing) != 1 || ex.Missing[0] != fakeSHA {
		t.Fatalf("unexpected Exists: %+v", ex)
	}

	// 4. Concurrent thumbnail generation (singleflight + semaphore + whitelist).
	meta, err := svc.GetMetadata(ctx, realSHA)
	if err != nil {
		t.Fatalf("GetMetadata: %v", err)
	}
	if _, _, err := svc.GetThumbnail(ctx, meta, "w999"); !errors.Is(err, blob.ErrInvalidThumbSpec) {
		t.Fatalf("expected ErrInvalidThumbSpec for w999, got %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			thumbBytes, mime, err := svc.GetThumbnail(ctx, meta, "w400")
			if err != nil {
				errs <- err
				return
			}
			if mime != "image/jpeg" || len(thumbBytes) == 0 {
				errs <- errors.New("invalid thumbnail output")
				return
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(thumbBytes))
			if err != nil || cfg.Width != 400 || cfg.Height != 200 {
				errs <- errors.New("unexpected thumbnail dimensions")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent thumbnail error: %v", err)
	}
}

func TestBlobSafeGracePeriodGC(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dataDir, "blobs_gc.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	loc, _ := local.New("local", dataDir, false)
	reg := storage.NewRegistry()
	_ = reg.Register(loc, false)
	_ = reg.SetDefault("local")

	now := time.UnixMilli(1_764_201_600_000)
	svc := blob.NewService(store, reg, 1024*1024, 30, filepath.Join(dataDir, "thumbs"), 64)
	svc.SetNowFunc(func() time.Time { return now })

	// 1. Seed a pending blob (abandoned upload)
	pendingData := []byte("pending-blob")
	pendingSHA := sha256Str(pendingData)
	pendingKey, _ := storage.KeyForSHA256(pendingSHA)
	_, _ = loc.Put(ctx, pendingKey, bytes.NewReader(pendingData), int64(len(pendingData)), storage.PutOptions{})
	_ = store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertBlob(ctx, model.Blob{
			SHA256: pendingSHA, StorageID: "local", ObjectKey: pendingKey,
			SizeBytes: int64(len(pendingData)), MimeType: "application/octet-stream",
			State: "pending", CreatedAt: now.UnixMilli(),
		})
	})

	// 2. Seed two ready blobs: one referenced by a note, one unreferenced.
	refData := []byte("referenced-blob")
	refSHA := sha256Str(refData)
	_, err = svc.PutStream(ctx, refSHA, "text/plain", bytes.NewReader(refData), int64(len(refData)), nil, nil)
	if err != nil {
		t.Fatalf("PutStream ref: %v", err)
	}
	_ = store.WithTx(ctx, func(tx db.Tx) error {
		return tx.SyncNoteBlobRefs(ctx, "note-1", []string{refSHA}, now.UnixMilli(), 30*86400_000)
	})

	orphanData := []byte("orphan-blob")
	orphanSHA := sha256Str(orphanData)
	_, err = svc.PutStream(ctx, orphanSHA, "text/plain", bytes.NewReader(orphanData), int64(len(orphanData)), nil, nil)
	if err != nil {
		t.Fatalf("PutStream orphan: %v", err)
	}

	// At +25h: pending blob is deleted, BOTH ready blobs survive (<30d grace window).
	now = now.Add(25 * time.Hour)
	st1, err := svc.RunGC(ctx)
	if err != nil {
		t.Fatalf("RunGC 25h: %v", err)
	}
	if st1.PendingDeleted != 1 || st1.ReadyDeleted != 0 {
		t.Fatalf("expected 1 pending deleted and 0 ready deleted at 25h, got %+v", st1)
	}

	// At +31d: unreferenced orphan ready blob is deleted, referenced blob survives!
	now = now.Add(31 * 24 * time.Hour)
	st2, err := svc.RunGC(ctx)
	if err != nil {
		t.Fatalf("RunGC 31d: %v", err)
	}
	if st2.ReadyDeleted != 1 {
		t.Fatalf("expected 1 orphan ready blob deleted at 31d, got %+v", st2)
	}
	if _, err := svc.GetMetadata(ctx, orphanSHA); err != storage.ErrNotFound {
		t.Fatalf("expected orphan blob deleted, got err=%v", err)
	}
	if _, err := svc.GetMetadata(ctx, refSHA); err != nil {
		t.Fatalf("expected referenced blob preserved, got err=%v", err)
	}
}

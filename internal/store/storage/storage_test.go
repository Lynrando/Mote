package storage_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path/filepath"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestLocalStoragePutGetRangeStatDelete(t *testing.T) {
	ctx := context.Background()
	st, err := local.New("local", t.TempDir(), false)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	if err := st.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}

	payload := []byte("hello world from local CAS storage")
	hash := sha256Hex(payload)
	key, err := storage.KeyForSHA256(hash)
	if err != nil {
		t.Fatalf("KeyForSHA256: %v", err)
	}

	info, err := st.Put(ctx, key, bytes.NewReader(payload), int64(len(payload)), storage.PutOptions{
		ContentType: "text/plain",
		SHA256Hex:   hash,
	})
	if err != nil || info.Size != int64(len(payload)) {
		t.Fatalf("Put: info=%+v err=%v", info, err)
	}

	// Stat
	statInfo, err := st.Stat(ctx, key)
	if err != nil || statInfo.Size != int64(len(payload)) {
		t.Fatalf("Stat: info=%+v err=%v", statInfo, err)
	}

	// Full Get
	rc, _, err := st.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("Get mismatch: got %q", string(got))
	}

	// Range read: "world" at offset 6, length 5
	rrc, _, err := st.OpenRange(ctx, key, 6, 5)
	if err != nil {
		t.Fatalf("OpenRange: %v", err)
	}
	part, _ := io.ReadAll(rrc)
	_ = rrc.Close()
	if string(part) != "world" {
		t.Fatalf("OpenRange got %q, want %q", string(part), "world")
	}

	// Delete
	if err := st.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Stat(ctx, key); err != storage.ErrNotFound {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestCrossStorageMigrateWithVerificationAndDeleteSource(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "migrate.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	src, err := local.New("local-old", t.TempDir(), false)
	if err != nil {
		t.Fatalf("src local.New: %v", err)
	}
	dst, err := local.New("local-new", t.TempDir(), false)
	if err != nil {
		t.Fatalf("dst local.New: %v", err)
	}

	reg := storage.NewRegistry()
	_ = reg.Register(src, false)
	_ = reg.Register(dst, false)
	_ = reg.SetDefault("local-new")

	// Seed 5 blobs into src + DB
	var hashes []string
	for i := 0; i < 5; i++ {
		data := bytes.Repeat([]byte{byte('a' + i)}, 1024*(i+1))
		h := sha256Hex(data)
		key, _ := storage.KeyForSHA256(h)
		if _, err := src.Put(ctx, key, bytes.NewReader(data), int64(len(data)), storage.PutOptions{
			ContentType: "application/octet-stream",
			SHA256Hex:   h,
		}); err != nil {
			t.Fatalf("seed put: %v", err)
		}
		if err := store.WithTx(ctx, func(tx db.Tx) error {
			return tx.UpsertBlob(ctx, model.Blob{
				SHA256:    h,
				StorageID: "local-old",
				ObjectKey: key,
				SizeBytes: int64(len(data)),
				MimeType:  "application/octet-stream",
				State:     "ready",
				CreatedAt: 1000,
			})
		}); err != nil {
			t.Fatalf("seed db: %v", err)
		}
		hashes = append(hashes, h)
	}

	stats, err := storage.Migrate(ctx, reg, store, storage.MigrateOptions{
		FromID:       "local-old",
		ToID:         "local-new",
		Concurrency:  3,
		VerifySHA256: true,
		DeleteSource: true,
	})
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if stats.Total != 5 || stats.Migrated != 5 || stats.Failed != 0 {
		t.Fatalf("unexpected migrate stats: %+v", stats)
	}

	for _, h := range hashes {
		b, err := store.GetBlob(ctx, h)
		if err != nil || b == nil {
			t.Fatalf("GetBlob(%s): %v", h, err)
		}
		if b.StorageID != "local-new" {
			t.Fatalf("blob %s storage_id = %q, want local-new", h, b.StorageID)
		}
		if _, err := dst.Stat(ctx, b.ObjectKey); err != nil {
			t.Fatalf("blob %s missing in dst: %v", h, err)
		}
		if _, err := src.Stat(ctx, b.ObjectKey); err != storage.ErrNotFound {
			t.Fatalf("blob %s still in src after --delete-source: %v", h, err)
		}
	}
}

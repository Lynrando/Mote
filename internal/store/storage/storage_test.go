package storage_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/store/storage"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func TestKeyForSHA256AndLocalStore(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	key, err := storage.KeyForSHA256(sha)
	if err != nil {
		t.Fatalf("KeyForSHA256: %v", err)
	}
	if key != "assets/ab/ab/"+sha {
		t.Fatalf("unexpected key: %s", key)
	}
	if _, err := storage.KeyForSHA256("not-a-hash"); err == nil {
		t.Fatal("expected error for invalid sha256")
	}

	ctx := context.Background()
	st, err := local.New(t.TempDir())
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	if err := st.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}

	payload := []byte("0123456789abcdef")
	info, err := st.Put(ctx, key, bytes.NewReader(payload), int64(len(payload)), storage.PutOptions{
		ContentType: "application/octet-stream",
		SHA256Hex:   sha,
	})
	if err != nil || info.Size != int64(len(payload)) {
		t.Fatalf("Put: info=%+v err=%v", info, err)
	}

	rc, _, err := st.OpenRange(ctx, key, 4, 6)
	if err != nil {
		t.Fatalf("OpenRange: %v", err)
	}
	part, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(part) != "456789" {
		t.Fatalf("unexpected range bytes: %q", string(part))
	}

	if err := st.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Stat(ctx, key); err != storage.ErrNotFound {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

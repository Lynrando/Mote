package syncfolder_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

func TestSyncHiddenAtPropagationAndClear(t *testing.T) {
	ctx := context.Background()
	syncDir := filepath.Join(t.TempDir(), "vault")

	devA := newTestDevice(t, "devA", syncDir, 100)
	devB := newTestDevice(t, "devB", syncDir, 100)

	now := time.Now().UnixMilli()
	hidAt := now + 100
	fID := model.NewUUIDv7()
	dID := model.NewUUIDv7()
	nID := model.NewUUIDv7()
	wbID := model.NewUUIDv7()

	// Device A creates hidden folder, database, note, and whiteboard.
	err := devA.store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertFolder(ctx, model.Folder{
			ID: fID, Name: "SecretDir", SortOrder: "001", CreatedAt: now, UpdatedAt: now, HiddenAt: &hidAt,
		}); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, model.Database{
			ID: dID, Name: "SecretCol", SortOrder: "001", CreatedAt: now, UpdatedAt: now, HiddenAt: &hidAt,
		}); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, model.Note{
			ID: nID, Title: "SecretDoc", ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
			CreatedAt: now, UpdatedAt: now, HiddenAt: &hidAt,
		}); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID: wbID, Title: "SecretCanvas", SceneJSON: json.RawMessage(model.DefaultWhiteboardSceneJSON),
			CreatedAt: now, UpdatedAt: now, HiddenAt: &hidAt,
		})
	})
	if err != nil {
		t.Fatalf("devA upsert: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA SyncNow: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB SyncNow: %v", err)
	}

	fB, _ := devB.store.GetFolder(ctx, fID)
	dB, _ := devB.store.GetDatabase(ctx, dID)
	nB, _ := devB.store.GetNote(ctx, nID)
	wbB, _ := devB.store.GetWhiteboard(ctx, wbID)
	if fB == nil || fB.HiddenAt == nil || *fB.HiddenAt != hidAt {
		t.Fatalf("devB folder HiddenAt mismatch: %+v", fB)
	}
	if dB == nil || dB.HiddenAt == nil || *dB.HiddenAt != hidAt {
		t.Fatalf("devB database HiddenAt mismatch: %+v", dB)
	}
	if nB == nil || nB.HiddenAt == nil || *nB.HiddenAt != hidAt {
		t.Fatalf("devB note HiddenAt mismatch: %+v", nB)
	}
	if wbB == nil || wbB.HiddenAt == nil || *wbB.HiddenAt != hidAt {
		t.Fatalf("devB whiteboard HiddenAt mismatch: %+v", wbB)
	}

	// Device B unhides all four entities and syncs back to Device A.
	unhideNow := now + 200
	err = devB.store.WithTx(ctx, func(tx db.Tx) error {
		fB.HiddenAt = nil
		fB.UpdatedAt = unhideNow
		dB.HiddenAt = nil
		dB.UpdatedAt = unhideNow
		nB.HiddenAt = nil
		nB.UpdatedAt = unhideNow
		wbB.HiddenAt = nil
		wbB.UpdatedAt = unhideNow
		if err := tx.UpsertFolder(ctx, *fB); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, *dB); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, *nB); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, *wbB)
	})
	if err != nil {
		t.Fatalf("devB unhide: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB SyncNow 2: %v", err)
	}
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA SyncNow 2: %v", err)
	}

	fA, _ := devA.store.GetFolder(ctx, fID)
	dA, _ := devA.store.GetDatabase(ctx, dID)
	nA, _ := devA.store.GetNote(ctx, nID)
	wbA, _ := devA.store.GetWhiteboard(ctx, wbID)
	if fA.HiddenAt != nil || dA.HiddenAt != nil || nA.HiddenAt != nil || wbA.HiddenAt != nil {
		t.Fatalf("expected devA HiddenAt cleared after sync: f=%v d=%v n=%v wb=%v", fA.HiddenAt, dA.HiddenAt, nA.HiddenAt, wbA.HiddenAt)
	}
}

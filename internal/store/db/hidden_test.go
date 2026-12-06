package db_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestHiddenAtRoundTripAcrossEntities(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	now := time.Now().UnixMilli()
	hidAt := now + 500
	folderID := model.NewUUIDv7()
	dbID := model.NewUUIDv7()
	noteID := model.NewUUIDv7()
	wbID := model.NewUUIDv7()

	err = store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertFolder(ctx, model.Folder{
			ID:        folderID,
			Name:      "Private",
			SortOrder: "001",
			CreatedAt: now,
			UpdatedAt: now,
			HiddenAt:  &hidAt,
		}); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, model.Database{
			ID:        dbID,
			Name:      "Private DB",
			SortOrder: "001",
			CreatedAt: now,
			UpdatedAt: now,
			HiddenAt:  &hidAt,
		}); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, model.Note{
			ID:          noteID,
			Title:       "Secret Note",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
			CreatedAt:   now,
			UpdatedAt:   now,
			HiddenAt:    &hidAt,
		}); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, model.Whiteboard{
			ID:        wbID,
			Title:     "Secret Board",
			SceneJSON: json.RawMessage(model.DefaultWhiteboardSceneJSON),
			CreatedAt: now,
			UpdatedAt: now,
			HiddenAt:  &hidAt,
		})
	})
	if err != nil {
		t.Fatalf("Upsert entities: %v", err)
	}

	// Verify Get + List projections preserve HiddenAt.
	f, err := store.GetFolder(ctx, folderID)
	if err != nil || f == nil || f.HiddenAt == nil || *f.HiddenAt != hidAt {
		t.Fatalf("GetFolder HiddenAt mismatch: %+v err=%v", f, err)
	}
	folders, err := store.ListFolders(ctx)
	if err != nil || len(folders) != 1 || folders[0].HiddenAt == nil || *folders[0].HiddenAt != hidAt {
		t.Fatalf("ListFolders HiddenAt mismatch: %+v err=%v", folders, err)
	}

	d, err := store.GetDatabase(ctx, dbID)
	if err != nil || d == nil || d.HiddenAt == nil || *d.HiddenAt != hidAt {
		t.Fatalf("GetDatabase HiddenAt mismatch: %+v err=%v", d, err)
	}
	dbs, err := store.ListDatabases(ctx)
	if err != nil {
		t.Fatalf("ListDatabases: %v", err)
	}
	var foundDB bool
	for _, item := range dbs {
		if item.ID == dbID {
			foundDB = true
			if item.HiddenAt == nil || *item.HiddenAt != hidAt {
				t.Fatalf("ListDatabases HiddenAt mismatch: %+v", item)
			}
		}
	}
	if !foundDB {
		t.Fatalf("database %s not found in ListDatabases", dbID)
	}

	n, err := store.GetNote(ctx, noteID)
	if err != nil || n == nil || n.HiddenAt == nil || *n.HiddenAt != hidAt {
		t.Fatalf("GetNote HiddenAt mismatch: %+v err=%v", n, err)
	}
	notes, err := store.ListNotes(ctx)
	if err != nil || len(notes) != 1 || notes[0].HiddenAt == nil || *notes[0].HiddenAt != hidAt {
		t.Fatalf("ListNotes HiddenAt mismatch: %+v err=%v", notes, err)
	}
	metaNotes, err := store.ListNotesMetadata(ctx)
	if err != nil || len(metaNotes) != 1 || metaNotes[0].HiddenAt == nil || *metaNotes[0].HiddenAt != hidAt {
		t.Fatalf("ListNotesMetadata HiddenAt mismatch: %+v err=%v", metaNotes, err)
	}

	wb, err := store.GetWhiteboard(ctx, wbID)
	if err != nil || wb == nil || wb.HiddenAt == nil || *wb.HiddenAt != hidAt {
		t.Fatalf("GetWhiteboard HiddenAt mismatch: %+v err=%v", wb, err)
	}
	if sum := wb.Summary(); sum.HiddenAt == nil || *sum.HiddenAt != hidAt {
		t.Fatalf("Whiteboard.Summary() HiddenAt mismatch: %+v", sum)
	}
	wbSums, err := store.ListWhiteboardSummaries(ctx, false, false)
	if err != nil || len(wbSums) != 1 || wbSums[0].HiddenAt == nil || *wbSums[0].HiddenAt != hidAt {
		t.Fatalf("ListWhiteboardSummaries HiddenAt mismatch: %+v err=%v", wbSums, err)
	}

	// Clearing HiddenAt back to nil must clear NULL in SQLite on conflict update.
	err = store.WithTx(ctx, func(tx db.Tx) error {
		f.HiddenAt = nil
		d.HiddenAt = nil
		n.HiddenAt = nil
		wb.HiddenAt = nil
		if err := tx.UpsertFolder(ctx, *f); err != nil {
			return err
		}
		if err := tx.UpsertDatabase(ctx, *d); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, *n); err != nil {
			return err
		}
		return tx.UpsertWhiteboard(ctx, *wb)
	})
	if err != nil {
		t.Fatalf("Clear HiddenAt: %v", err)
	}
	f2, _ := store.GetFolder(ctx, folderID)
	d2, _ := store.GetDatabase(ctx, dbID)
	n2, _ := store.GetNote(ctx, noteID)
	wb2, _ := store.GetWhiteboard(ctx, wbID)
	if f2.HiddenAt != nil || d2.HiddenAt != nil || n2.HiddenAt != nil || wb2.HiddenAt != nil {
		t.Fatalf("expected nil HiddenAt after unhide: f=%v d=%v n=%v wb=%v", f2.HiddenAt, d2.HiddenAt, n2.HiddenAt, wb2.HiddenAt)
	}
}

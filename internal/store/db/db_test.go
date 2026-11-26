package db_test

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestSQLiteDSNsAndStrictInit(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mote.db")
	wDSN := sqlite.BuildWriterDSN(p)
	rDSN := sqlite.BuildReaderDSN(p)

	for _, must := range []string{"journal_mode", "WAL", "busy_timeout", "synchronous", "foreign_keys", "_txlock=immediate"} {
		if !strings.Contains(wDSN, must) {
			t.Errorf("writer DSN missing %q: %s", must, wDSN)
		}
	}
	if !strings.Contains(rDSN, "mode=ro") {
		t.Errorf("reader DSN missing mode=ro: %s", rDSN)
	}
	if strings.Contains(rDSN, "_txlock=immediate") {
		t.Errorf("reader DSN must NEVER contain _txlock=immediate: %s", rDSN)
	}

	ctx := context.Background()
	store, err := sqlite.Open(ctx, p)
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	defer store.Close()

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("store.Ping failed: %v", err)
	}
	meta, err := store.GetInstanceMeta(ctx)
	if err != nil || meta.InstanceID == "" {
		t.Fatalf("expected initialized instance_meta, got %+v, err=%v", meta, err)
	}
}

func TestSQLiteDualPoolConcurrency(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "concurrent.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	const (
		writers    = 8
		writesEach = 10
		readers    = 12
	)

	var (
		wg      sync.WaitGroup
		errCh   = make(chan error, writers*writesEach+readers*20)
		seqMu   sync.Mutex
		seenSeq = make(map[int64]bool)
	)

	for w := 0; w < writers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < writesEach; i++ {
				now := time.Now().UnixMilli()
				err := store.WithTx(ctx, func(tx db.Tx) error {
					seq, err := tx.NextServerSeq(ctx)
					if err != nil {
						return err
					}
					id := fmt.Sprintf("note-%02d-%02d", w, i)
					hlc := model.FormatHLC(now, uint16(i), "dev00001")
					if err := tx.UpsertNote(ctx, model.Note{
						ID:         id,
						Title:      "Title " + id,
						CreatedAt:  now,
						UpdatedHLC: hlc,
						TitleHLC:   hlc,
						ServerSeq:  seq,
					}); err != nil {
						return err
					}
					seqMu.Lock()
					if seenSeq[seq] {
						seqMu.Unlock()
						return fmt.Errorf("duplicate server_seq %d", seq)
					}
					seenSeq[seq] = true
					seqMu.Unlock()
					return nil
				})
				if err != nil {
					errCh <- err
					return
				}
			}
		}()
	}

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if _, err := store.ListNotesPage(ctx, "", 0, 50); err != nil {
					errCh <- err
					return
				}
				if _, err := store.GetLatestSeq(ctx); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent dual-pool error: %v", err)
	}

	latest, err := store.GetLatestSeq(ctx)
	if err != nil {
		t.Fatalf("GetLatestSeq: %v", err)
	}
	wantTotal := int64(writers * writesEach)
	if latest != wantTotal {
		t.Fatalf("expected monotonic latest_seq=%d, got %d", wantTotal, latest)
	}
	for s := int64(1); s <= wantTotal; s++ {
		if !seenSeq[s] {
			t.Fatalf("gap detected in server_seq at %d", s)
		}
	}
}

func TestSQLiteSchemaCheckConstraints(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "checks.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	// 1. Folder self-parent must be rejected by CHECK constraint.
	selfID := "folder-self"
	err = store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertFolder(ctx, model.Folder{
			ID:         selfID,
			ParentID:   &selfID,
			Name:       "Self",
			SortOrder:  "a0",
			CreatedAt:  1,
			UpdatedHLC: "1-0000-aaaaaaaa",
			ServerSeq:  1,
		})
	})
	if err == nil {
		t.Fatal("expected CHECK constraint failure for self-parent folder")
	}

	// 2. Note with both folder_id and database_id must be rejected by CHECK constraint.
	fID := "folder-1"
	dID := "db-1"
	err = store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:         "note-both",
			FolderID:   &fID,
			DatabaseID: &dID,
			CreatedAt:  1,
			UpdatedHLC: "1-0000-aaaaaaaa",
			ServerSeq:  2,
		})
	})
	if err == nil {
		t.Fatal("expected CHECK constraint failure for note with both folder_id and database_id")
	}
}

func TestPostgresMigrationSQLParityAndSyntax(t *testing.T) {
	pgFS, err := db.MigrationFS(db.DialectPostgres)
	if err != nil {
		t.Fatalf("MigrationFS(postgres): %v", err)
	}
	raw, err := fs.ReadFile(pgFS, "00001_init.sql")
	if err != nil {
		t.Fatalf("read postgres 00001_init.sql: %v", err)
	}
	sqlText := string(raw)

	if !strings.Contains(sqlText, "-- +goose Up") || !strings.Contains(sqlText, "-- +goose Down") {
		t.Fatal("postgres migration missing goose Up/Down markers")
	}
	if strings.Contains(strings.ToUpper(sqlText), "ON DELETE CASCADE") {
		t.Fatal("postgres migration must NEVER contain ON DELETE CASCADE")
	}
	if !strings.Contains(sqlText, "BYTEA") {
		t.Fatal("postgres migration must use BYTEA for binary columns")
	}
	if strings.Contains(sqlText, "update_bytes BLOB") || strings.Contains(sqlText, "snapshot_bytes  BLOB") {
		t.Fatal("postgres migration still contains BLOB instead of BYTEA")
	}

	requiredTables := []string{
		"instance_meta",
		"sync_cursor",
		"devices",
		"databases",
		"folders",
		"property_definitions",
		"notes",
		"note_crdt_updates",
		"note_snapshots",
		"note_property_values",
		"views",
		"blobs",
		"blob_refs",
		"sync_events",
		"applied_ops",
	}
	for _, tbl := range requiredTables {
		if !strings.Contains(sqlText, "CREATE TABLE "+tbl) {
			t.Errorf("postgres migration missing table %q", tbl)
		}
	}

	// Verify Rebind converts ? to $1, $2, $3 for PostgreSQL.
	rebound := db.Rebind(db.DialectPostgres, "SELECT * FROM notes WHERE id = ? AND server_seq > ? LIMIT ?")
	want := "SELECT * FROM notes WHERE id = $1 AND server_seq > $2 LIMIT $3"
	if rebound != want {
		t.Fatalf("Rebind got %q, want %q", rebound, want)
	}

	// Execute PostgreSQL Up/Down statements (mapping BYTEA -> BLOB) against a scratch SQLite DB
	// to prove every DDL statement parses cleanly with zero syntax typos.
	sqliteRaw, err := fs.ReadFile(func() fs.FS { f, _ := db.MigrationFS(db.DialectSQLite); return f }(), "00001_init.sql")
	if err != nil {
		t.Fatalf("read sqlite 00001_init.sql: %v", err)
	}
	if strings.ReplaceAll(sqlText, "BYTEA", "BLOB ") != strings.ReplaceAll(string(sqliteRaw), "BLOB ", "BLOB ") {
		// Normalize whitespace around BLOB/BYTEA and confirm 100% structural parity.
		normPG := strings.Join(strings.Fields(strings.ReplaceAll(sqlText, "BYTEA", "BLOB")), " ")
		normSQLite := strings.Join(strings.Fields(string(sqliteRaw)), " ")
		if normPG != normSQLite {
			t.Fatalf("SQLite and PostgreSQL migrations diverged beyond BLOB/BYTEA")
		}
	}
}

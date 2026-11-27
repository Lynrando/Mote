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

func TestSQLiteOpenDualPoolAndSchemaConstraints(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mote.db")
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	// Built-in global Tags property must exist immediately after Open.
	tagsDef, err := store.GetPropertyDef(ctx, model.SysPropTagsID)
	if err != nil || tagsDef == nil {
		t.Fatalf("expected builtin Tags property, got %v err=%v", tagsDef, err)
	}
	if tagsDef.Name != "Tags" || tagsDef.Type != "multi_select" {
		t.Fatalf("unexpected builtin Tags def: %+v", tagsDef)
	}

	// CHECK constraint: folder_id and database_id are mutually exclusive.
	now := time.Now().UnixMilli()
	fID := model.NewUUIDv7()
	dID := model.SysDefaultDatabaseID
	err = store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, model.Note{
			ID:          model.NewUUIDv7(),
			FolderID:    &fID,
			DatabaseID:  &dID,
			Title:       "Bad placement",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`),
			CreatedAt:   now,
			UpdatedAt:   now,
		})
	})
	if err == nil {
		t.Fatal("expected SQLite CHECK constraint error when both folder_id and database_id are set")
	}

	// Valid note roundtrip with content_json.
	noteID := model.NewUUIDv7()
	err = store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.UpsertFolder(ctx, model.Folder{
			ID:        fID,
			Name:      "Work",
			SortOrder: "a0",
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.UpsertNote(ctx, model.Note{
			ID:          noteID,
			FolderID:    &fID,
			Title:       "Local Note",
			ContentJSON: json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"hello"}]}]}`),
			PlainText:   "hello",
			Excerpt:     "hello",
			Pinned:      true,
			CreatedAt:   now,
			UpdatedAt:   now,
		})
	})
	if err != nil {
		t.Fatalf("valid insert: %v", err)
	}

	got, err := store.GetNote(ctx, noteID)
	if err != nil || got == nil {
		t.Fatalf("GetNote: %v", err)
	}
	if got.Title != "Local Note" || !bool(got.Pinned) || got.FolderID == nil || *got.FolderID != fID {
		t.Fatalf("unexpected note: %+v", got)
	}
}

func TestBuiltinTemplatesSeedingAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mote.db")

	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}

	// 1. Fresh DB must seed exactly 3 Chinese built-in templates.
	tpls, err := store.ListTemplates(ctx)
	if err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}
	if len(tpls) != 3 {
		t.Fatalf("expected 3 seeded built-in templates, got %d", len(tpls))
	}
	names := []string{tpls[0].Name, tpls[1].Name, tpls[2].Name}
	if names[0] != "会议纪要" || names[1] != "读书笔记" || names[2] != "技术方案" {
		t.Fatalf("unexpected built-in template names: %v", names)
	}
	for _, tpl := range tpls {
		if tpl.Scope != "any" || tpl.Icon == "" || len(tpl.ContentJSON) == 0 {
			t.Fatalf("unexpected built-in template metadata: %+v", tpl)
		}
	}

	// 2. Soft-delete all 3 built-in templates, close & reopen DB -> MUST NOT re-seed deleted built-ins!
	now := time.Now().UnixMilli()
	err = store.WithTx(ctx, func(tx db.Tx) error {
		for _, tpl := range tpls {
			tpl.DeletedAt = &now
			tpl.UpdatedAt = now
			if err := tx.UpsertTemplate(ctx, tpl); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("soft delete built-ins: %v", err)
	}
	_ = store.Close()

	store2, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen sqlite: %v", err)
	}
	defer store2.Close()

	afterReopen, err := store2.ListTemplates(ctx)
	if err != nil {
		t.Fatalf("ListTemplates after reopen: %v", err)
	}
	if len(afterReopen) != 3 {
		t.Fatalf("expected 3 soft-deleted rows (not re-seeded), got %d", len(afterReopen))
	}
	for _, tpl := range afterReopen {
		if tpl.DeletedAt == nil {
			t.Fatalf("expected soft-deleted template %q to stay deleted after reopen", tpl.Name)
		}
	}

	// 3. Upsert & Get custom template with tags and properties.
	customID := model.NewUUIDv7()
	err = store2.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertTemplate(ctx, model.Template{
			ID:           customID,
			Name:         "自定义周报",
			Icon:         "🗓️",
			Description:  "每周总结",
			Scope:        "database",
			TitlePattern: "{{date}} 周报",
			ContentJSON:  json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"{{weekday}}"}]}]}`),
			Tags:         []string{"周报", "复盘"},
			Properties: map[string]model.TemplatePropertyDraft{
				"prop-status": {ValueType: "select", ValueJSON: `"doing"`},
			},
			SortOrder: "a3",
			CreatedAt: now,
			UpdatedAt: now,
		})
	})
	if err != nil {
		t.Fatalf("UpsertTemplate custom: %v", err)
	}

	got, err := store2.GetTemplate(ctx, customID)
	if err != nil || got == nil {
		t.Fatalf("GetTemplate: %v", err)
	}
	if got.Name != "自定义周报" || got.Scope != "database" || len(got.Tags) != 2 || got.Properties["prop-status"].ValueJSON != `"doing"` {
		t.Fatalf("unexpected custom template round-trip: %+v", got)
	}
}

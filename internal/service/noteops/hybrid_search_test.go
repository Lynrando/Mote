package noteops_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestHybridSearchNotesRecallRerankAndVisibility(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()

	svc := noteops.NewService(st, events.NewBroker())

	// Create notes testing partial multi-concept English, CJK, tag boost, and hidden inheritance.
	fullSync, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Encrypted Cloud Sync Architecture",
		Content: "Detailed design for zero-knowledge encrypted cloud sync across devices.",
		Tags:    []string{"architecture", "sync"},
	})
	if err != nil {
		t.Fatalf("CreateNote fullSync: %v", err)
	}
	partialSync, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Offline Sync Notes",
		Content: "Encrypted local folder replication without external servers.",
		Tags:    []string{"sync"},
	})
	if err != nil {
		t.Fatalf("CreateNote partialSync: %v", err)
	}
	cjkCanvas, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "无限画布引擎",
		Content: "原生 GPU 渲染，支持一键导出高清 SVG 矢量文件。",
		Tags:    []string{"画布"},
	})
	if err != nil {
		t.Fatalf("CreateNote cjkCanvas: %v", err)
	}
	_, err = svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Weekend Menu",
		Content: "Roast chicken and lemon pasta.",
	})
	if err != nil {
		t.Fatalf("CreateNote unrelated: %v", err)
	}

	// Hidden note & note inside a hidden folder that ALSO match the query:
	// MUST never leak when VisibilityExcludeHidden is requested!
	hiddenDirect, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Secret Encrypted Cloud Sync Architecture Key",
		Content: "Confidential encrypted cloud sync architecture recovery details.",
		Hidden:  model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote hiddenDirect: %v", err)
	}
	hidFolder, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{
		Name:   "VaultSecrets",
		Hidden: model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateFolder hidFolder: %v", err)
	}
	hiddenInherited, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Inherited Encrypted Cloud Sync Architecture",
		Content: "Encrypted cloud sync architecture inside hidden folder.",
		Folder:  hidFolder.Path,
	})
	if err != nil {
		t.Fatalf("CreateNote hiddenInherited: %v", err)
	}

	// 1. Strict FTS fails on multi-concept query when a word like "blueprint" is absent,
	// whereas Hybrid Search recalls partial concept matches and ranks fullSync ahead of partialSync!
	ftsRes, err := svc.SearchNotes(ctx, noteops.SearchNotesInput{
		Query:      "encrypted cloud sync architecture blueprint",
		Mode:       noteops.SearchModeFTS,
		Visibility: noteops.VisibilityExcludeHidden,
	})
	if err != nil {
		t.Fatalf("SearchNotes FTS: %v", err)
	}
	if len(ftsRes.Notes) != 0 {
		t.Fatalf("expected strict FTS AND search to return 0 hits when 'blueprint' is absent, got %d", len(ftsRes.Notes))
	}

	hybRes, err := svc.HybridSearchNotes(ctx, noteops.SearchNotesInput{
		Query:      "encrypted cloud sync architecture blueprint",
		Visibility: noteops.VisibilityExcludeHidden,
	})
	if err != nil {
		t.Fatalf("HybridSearchNotes: %v", err)
	}
	if len(hybRes.Notes) < 2 {
		t.Fatalf("expected at least 2 hybrid hits, got %d (%+v)", len(hybRes.Notes), hybRes.Notes)
	}
	if hybRes.Notes[0].ID != fullSync.ID {
		t.Fatalf("expected best match %s first, got %s (%s)", fullSync.ID, hybRes.Notes[0].ID, hybRes.Notes[0].Title)
	}
	foundPartial := false
	for _, n := range hybRes.Notes {
		if n.ID == partialSync.ID {
			foundPartial = true
		}
		if n.ID == hiddenDirect.ID || n.ID == hiddenInherited.ID {
			t.Fatalf("hidden note %s (%s) leaked under VisibilityExcludeHidden!", n.ID, n.Title)
		}
	}
	if !foundPartial {
		t.Fatalf("expected partialSync (%s) in hybrid results", partialSync.ID)
	}

	// 2. VisibilityOnlyHidden returns ONLY direct + folder-inherited hidden notes.
	onlyHiddenRes, err := svc.HybridSearchNotes(ctx, noteops.SearchNotesInput{
		Query:      "encrypted cloud sync architecture",
		Visibility: noteops.VisibilityOnlyHidden,
	})
	if err != nil {
		t.Fatalf("HybridSearchNotes VisibilityOnlyHidden: %v", err)
	}
	if len(onlyHiddenRes.Notes) != 2 {
		t.Fatalf("expected 2 hidden hits under VisibilityOnlyHidden, got %d (%+v)", len(onlyHiddenRes.Notes), onlyHiddenRes.Notes)
	}

	// 3. CJK multi-concept natural language query ("画布 导出 矢量") recalls 2-char CJK terms cleanly.
	cjkRes, err := svc.HybridSearchNotes(ctx, noteops.SearchNotesInput{
		Query:      "画布 导出 矢量 教程",
		Visibility: noteops.VisibilityExcludeHidden,
	})
	if err != nil {
		t.Fatalf("HybridSearchNotes CJK: %v", err)
	}
	if len(cjkRes.Notes) == 0 || cjkRes.Notes[0].ID != cjkCanvas.ID {
		t.Fatalf("expected CJK canvas note %s first, got %+v", cjkCanvas.ID, cjkRes.Notes)
	}
}

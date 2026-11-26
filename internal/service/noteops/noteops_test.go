package noteops_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/hub"
	"github.com/Lynrando/Mote/internal/service/noteops"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func newTestNoteOps(t *testing.T) (*noteops.Service, *hub.Hub) {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	h := hub.New()
	sSvc := syncsvc.NewService(store, h, 30)
	cSvc := crdt.NewService(store, h, 30)
	return noteops.NewService(store, sSvc, cSvc), h
}

func TestExtractInlineTags(t *testing.T) {
	input := strings.Join([]string{
		"# Heading Not A Tag",
		"## Subheading Also Not Tag",
		"Remember #Go and #随手记/灵感, visit https://example.com#anchor and `#code_tag`",
		"```",
		"#fenced_tag",
		"```",
		"Repeat #go and (#work-2026)",
	}, "\n")
	tags := noteops.ExtractInlineTags(input)
	want := []string{"Go", "随手记/灵感", "work-2026"}
	if len(tags) != len(want) {
		t.Fatalf("got tags %v, want %v", tags, want)
	}
	for i := range want {
		if tags[i] != want[i] {
			t.Fatalf("tag[%d] = %q, want %q", i, tags[i], want[i])
		}
	}
}

func TestNoteOpsFullLifecycleAndSSE(t *testing.T) {
	ctx := context.Background()
	svc, h := newTestNoteOps(t)
	devID := "cli-test-dev"

	sseCh, unsub := h.Subscribe()
	defer unsub()

	// 1. Create nested folder path "Work/Backend"
	backend, err := svc.CreateFolder(ctx, devID, noteops.CreateFolderInput{
		Name: "Work/Backend",
		Icon: "💻",
	})
	if err != nil {
		t.Fatalf("CreateFolder nested: %v", err)
	}
	if backend.Path != "Work/Backend" || backend.Depth != 1 {
		t.Fatalf("unexpected folder info: %+v", backend)
	}

	folders, err := svc.ListFolders(ctx)
	if err != nil || len(folders) != 2 {
		t.Fatalf("ListFolders: err=%v len=%d", err, len(folders))
	}

	// 2. Create note with inline #tag + explicit tag + folder path
	created, err := svc.CreateNote(ctx, devID, noteops.CreateNoteInput{
		Title:   "Sprint Plan",
		Content: "Design #MCP protocol\n- Ship CLI\n- Ship HTTP endpoint",
		Folder:  "Work/Backend",
		Tags:    []string{"Go", "mcp"}, // "mcp" deduplicates with "#MCP" via UUIDv5!
		Pinned:  true,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if created.FolderPath != "Work/Backend" || !created.Pinned {
		t.Fatalf("unexpected created note: %+v", created)
	}
	if len(created.Tags) != 2 {
		t.Fatalf("expected 2 deduplicated tags, got %v", created.Tags)
	}
	if !strings.Contains(created.PlainText, "Ship CLI") || !strings.Contains(created.Markdown, "- Ship CLI") {
		t.Fatalf("unexpected note content: plain=%q md=%q", created.PlainText, created.Markdown)
	}

	// Verify SSE events were broadcast.
	sseCount := 0
	for len(sseCh) > 0 {
		<-sseCh
		sseCount++
	}
	if sseCount == 0 {
		t.Fatal("expected SSE events to be published on note creation")
	}

	// 3. GetNote by short UUID prefix
	fetched, err := svc.GetNote(ctx, created.ShortID)
	if err != nil || fetched.ID != created.ID {
		t.Fatalf("GetNote by prefix failed: err=%v fetched=%+v", err, fetched)
	}

	// 4. ListNotes by scope, folder (parent includes subfolder), tag, pinned
	listWork, err := svc.ListNotes(ctx, noteops.ListNotesInput{Folder: "Work"})
	if err != nil || listWork.Total != 1 {
		t.Fatalf("ListNotes folder=Work: err=%v total=%d", err, listWork.Total)
	}
	listTag, err := svc.ListNotes(ctx, noteops.ListNotesInput{Tag: "MCP"})
	if err != nil || listTag.Total != 1 {
		t.Fatalf("ListNotes tag=MCP: err=%v total=%d", err, listTag.Total)
	}
	listPinned, err := svc.ListNotes(ctx, noteops.ListNotesInput{Scope: "pinned"})
	if err != nil || listPinned.Total != 1 {
		t.Fatalf("ListNotes scope=pinned: err=%v total=%d", err, listPinned.Total)
	}

	// 5. SearchNotes
	searchRes, err := svc.SearchNotes(ctx, noteops.SearchNotesInput{Query: "Sprint CLI"})
	if err != nil || searchRes.Total != 1 || searchRes.Notes[0].ID != created.ID {
		t.Fatalf("SearchNotes failed: err=%v res=%+v", err, searchRes)
	}

	// 6. UpdateNoteMeta: move to database, update title, add/remove tags
	newTitle := "Sprint Plan v2"
	unpin := false
	updated, err := svc.UpdateNoteMeta(ctx, devID, created.ShortID, noteops.UpdateNoteMetaInput{
		Title:      &newTitle,
		Pinned:     &unpin,
		ToDatabase: true,
		AddTags:    []string{"Release"},
		RemoveTags: []string{"go"},
	})
	if err != nil {
		t.Fatalf("UpdateNoteMeta: %v", err)
	}
	if updated.Title != "Sprint Plan v2" || updated.Pinned || updated.FolderID != nil || updated.DatabaseID == nil || *updated.DatabaseID != model.SysDefaultDatabaseID {
		t.Fatalf("unexpected updated note: %+v", updated)
	}
	tagsJoined := strings.ToLower(strings.Join(updated.Tags, ","))
	if !strings.Contains(tagsJoined, "release") || strings.Contains(tagsJoined, "go") {
		t.Fatalf("unexpected tags after add/rm: %v", updated.Tags)
	}

	// 7. DeleteNote -> verify in trash -> AppendNote triggers Edit-Wins revival!
	if _, err := svc.DeleteNote(ctx, devID, created.ShortID); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
	trashList, err := svc.ListNotes(ctx, noteops.ListNotesInput{Scope: "trash"})
	if err != nil || trashList.Total != 1 {
		t.Fatalf("expected 1 note in trash, got err=%v total=%d", err, trashList.Total)
	}

	revived, err := svc.AppendNote(ctx, devID, created.ShortID, "Appended after delete #revived")
	if err != nil {
		t.Fatalf("AppendNote revival: %v", err)
	}
	if revived.DeletedAt != nil {
		t.Fatal("expected Edit-Wins revival on AppendNote")
	}
	if !strings.Contains(revived.PlainText, "Appended after delete") {
		t.Fatalf("appended text missing: %q", revived.PlainText)
	}

	// 8. Delete + explicit RestoreNote
	if _, err := svc.DeleteNote(ctx, devID, created.ShortID); err != nil {
		t.Fatalf("DeleteNote 2: %v", err)
	}
	restored, err := svc.RestoreNote(ctx, devID, created.ShortID)
	if err != nil || restored.DeletedAt != nil {
		t.Fatalf("RestoreNote failed: err=%v note=%+v", err, restored)
	}

	// 9. Non-cascading folder delete lifts child folder to root
	if _, err := svc.DeleteFolder(ctx, devID, "Work"); err != nil {
		t.Fatalf("DeleteFolder Work: %v", err)
	}
	remainingFolders, err := svc.ListFolders(ctx)
	if err != nil || len(remainingFolders) != 1 || remainingFolders[0].Path != "Backend" || remainingFolders[0].EffectiveParentID != nil {
		t.Fatalf("expected Backend lifted to root after deleting Work, got %+v (err=%v)", remainingFolders, err)
	}

	// 10. ListTags
	allTags, err := svc.ListTags(ctx)
	if err != nil || len(allTags) < 2 {
		t.Fatalf("ListTags failed: err=%v tags=%+v", err, allTags)
	}

	// 11. Mutual exclusion guard
	_, err = svc.CreateNote(ctx, devID, noteops.CreateNoteInput{
		Content:  "Bad placement",
		Folder:   "Backend",
		Database: true,
	})
	if !noteops.IsBadRequest(err) {
		t.Fatalf("expected BadRequestError for folder+database, got %v", err)
	}

	// 12. NotFound & AmbiguousID prefix errors
	_, err = svc.GetNote(ctx, "nonexistent-id")
	if !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	second, err := svc.CreateNote(ctx, devID, noteops.CreateNoteInput{Content: "Second note in same second"})
	if err != nil {
		t.Fatalf("CreateNote second: %v", err)
	}
	if created.ID[:8] == second.ID[:8] {
		if _, err := svc.GetNote(ctx, created.ID[:8]); !errors.Is(err, noteops.ErrAmbiguousID) {
			t.Fatalf("expected ErrAmbiguousID for shared 8-char UUIDv7 prefix, got %v", err)
		}
	}
	if got2, err := svc.GetNote(ctx, second.ShortID); err != nil || got2.ID != second.ID {
		t.Fatalf("expected unique ShortID %q to resolve second note, got err=%v", second.ShortID, err)
	}
}

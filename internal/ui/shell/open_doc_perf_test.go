package shell

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func TestAsyncNoteSwitchSaveReadYourWritesAndDrain(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	noteA, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Alpha", Content: "initial alpha"})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}
	noteB, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Beta", Content: "initial beta"})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Open A, make unsaved edits, immediately switch A -> B -> A before waiting on SQLite.
	fx.app.OpenNote(noteA.ID)
	editedJSON := tiptap.MarkdownToDocBytes("unsaved rapid edit payload")
	fx.app.noteTitle = "Alpha Edited"
	fx.app.scheduleNoteSave(noteA.ID, "Alpha Edited", editedJSON)

	// Navigating away hands off save asynchronously without stalling OpenNote,
	// and never invalidates before the target note is loaded into the editor.
	var invCount atomic.Int64
	var prematureInv atomic.Bool
	unsub := fx.st.AddInvalidateListener(func() {
		invCount.Add(1)
		if curID, _ := fx.app.currentActiveNoteID(); curID != noteB.ID {
			prematureInv.Store(true)
		}
	})
	defer unsub()
	fx.app.OpenNote(noteB.ID)
	if prematureInv.Load() {
		t.Fatal("OpenNote invalidated before target note B was loaded")
	}
	if got := invCount.Load(); got == 0 {
		t.Fatal("expected OpenNote to emit at least one invalidation after loading note B")
	}

	// Rapidly returning to A must reflect read-your-writes even if background save is still queued.
	fx.app.OpenNote(noteA.ID)
	if fx.app.noteTitle != "Alpha Edited" {
		t.Fatalf("reopened noteTitle = %q, want %q", fx.app.noteTitle, "Alpha Edited")
	}
	gotJSON := string(fx.app.noteEditor.GetDocumentJSON())
	if !strings.Contains(gotJSON, "unsaved rapid edit payload") {
		t.Fatalf("reopened editor missing unsaved payload: %s", gotJSON)
	}

	// Edit again, switch to B, then drain via FlushAll -> SQLite must contain the latest edit.
	editedJSON2 := tiptap.MarkdownToDocBytes("second rapid edit payload")
	fx.app.noteTitle = "Alpha Final"
	fx.app.scheduleNoteSave(noteA.ID, "Alpha Final", editedJSON2)
	fx.app.OpenNote(noteB.ID)
	fx.app.FlushAll()

	persisted, err := fx.ops.GetNote(ctx, noteA.ID)
	if err != nil {
		t.Fatalf("GetNote A: %v", err)
	}
	if persisted.Title != "Alpha Final" || !strings.Contains(string(persisted.ContentJSON), "second rapid edit payload") {
		t.Fatalf("persisted note mismatch: title=%q json=%s", persisted.Title, string(persisted.ContentJSON))
	}

	// Rapid edit on A -> switch to B -> RenameNote(A) must drain A first without clobbering body.
	fx.app.OpenNote(noteA.ID)
	editedJSON3 := tiptap.MarkdownToDocBytes("third edit before rename")
	fx.app.scheduleNoteSave(noteA.ID, "Alpha Final", editedJSON3)
	fx.app.OpenNote(noteB.ID)
	fx.app.RenameNote(noteA.ID, "Alpha Renamed")

	persisted, err = fx.ops.GetNote(ctx, noteA.ID)
	if err != nil {
		t.Fatalf("GetNote A after rename: %v", err)
	}
	if persisted.Title != "Alpha Renamed" || !strings.Contains(string(persisted.ContentJSON), "third edit before rename") {
		t.Fatalf("post-rename note mismatch: title=%q json=%s", persisted.Title, string(persisted.ContentJSON))
	}
}

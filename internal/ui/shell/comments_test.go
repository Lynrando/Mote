package shell

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestShellPageCommentsTopBarBadgeAndCommentsDrawer(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()

	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}

	broker := events.NewBroker()
	ops := noteops.NewService(dbStore, broker)
	blobSvc := blob.NewService(dbStore, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	settings := config.NewDesktopSettingsStore(cfg)

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Q4 Launch Plan",
		Content: "Ship structured inline comments and right-side drawer.",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	app := NewApp(st)
	defer app.Close()
	app.OpenNote(note.ID)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.MainView(c)
	}, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Initially 0 comments -> calm "Comments" button in TopBar & "Add comment" under Title
	if _, ok := tt.Access("Comments"); !ok {
		t.Fatalf("expected calm 'Comments' button in TopBar when count is 0")
	}
	if _, okAddPage := tt.Access("Add comment"); !okAddPage {
		t.Fatalf("expected 'Add comment' control under document Title; got %+v", tt.AccessAll())
	}

	// 2. Add a page-level comment from the header composer under Title
	tt.Click("Add comment")
	tt.Frame()
	if !app.pageCommentComposerOpen {
		t.Fatalf("expected page comment composer to open under Title")
	}
	app.pageCommentDraft = "Kickoff review scheduled for Friday."
	tt.Frame()
	if _, okSend := tt.Access("Send"); !okSend {
		t.Fatalf("expected 'Send' button in page comment composer")
	}
	tt.Click("Send")
	tt.Frame()
	tt.Frame()

	// Verify TopBar badge now shows "Comments (1)"
	if _, ok := tt.Access("Comments (1)"); !ok {
		t.Fatalf("expected TopBar button 'Comments (1)' after adding page comment; got %+v", tt.AccessAll())
	}

	// 3. Add an inline comment via NoteOps (simulating CLI/MCP quote anchoring) and reload
	inlineTh, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: note.ID,
		Body:   "Highlight this milestone.",
		Quote:  "structured inline comments",
		Author: "Alice",
	})
	if err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}
	app.reloadNoteComments(note.ID)
	_ = st.Refresh(ctx)
	tt.Frame()
	tt.Frame()

	if _, okBadge2 := tt.Access("Comments (2)"); !okBadge2 {
		t.Fatalf("expected TopBar button 'Comments (2)'; got %+v", tt.AccessAll())
	}

	// 4. Click TopBar Comments button -> opens 320pt resolved-free Comments Drawer showing all 2 comments!
	tt.Click("Comments (2)")
	tt.Frame()
	tt.Frame()
	if !app.CommentsDrawerOpen() {
		t.Fatalf("expected Comments Drawer to open on TopBar button click")
	}
	if tt.HasText("Resolved (0)") || tt.HasText("Open (2)") || tt.HasText("Resolve") {
		t.Fatalf("Comments Drawer must not expose Resolved tabs or Resolve buttons; texts=%v", tt.Texts())
	}
	if !tt.HasText("Highlight this milestone.") || !tt.HasText("Kickoff review scheduled for Friday.") {
		t.Fatalf("expected both page and inline comments visible in Comments Drawer; texts=%v", tt.Texts())
	}
	// Drawer cards expose scope badges ("Page" / "Inline") and quoted text snippet for inline threads,
	// while deduplicating the inline page-comment list below the title (shown once, not twice).
	if !tt.HasText("Page") || !tt.HasText("Inline") || !tt.HasText("structured inline comments") {
		t.Fatalf("expected scope badges and inline quote snippet in Comments Drawer; texts=%v", tt.Texts())
	}
	if _, hasInlineAdd := tt.Access("Add comment"); hasInlineAdd {
		t.Fatalf("expected inline 'Add comment' control hidden while Comments Drawer is open")
	}
	if _, hasInlineReply := tt.Access("Reply"); hasInlineReply {
		t.Fatalf("expected inline page-comment discussion row hidden while Comments Drawer is open")
	}

	// 5. Deleting a thread updates TopBar count to Comments (1) and offers 1-click Undo restoring Comments (2)!
	if err := app.deleteCommentItem(inlineTh.ID); err != nil {
		t.Fatalf("deleteCommentItem: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if _, okBadge1 := tt.Access("Comments (1)"); !okBadge1 {
		t.Fatalf("expected TopBar 'Comments (1)' after deleting one thread; accs=%+v", tt.AccessAll())
	}
	if !tt.HasText("Comment deleted") || !tt.HasText("Undo") {
		t.Fatalf("expected 'Comment deleted' ToastUndo after deleting thread; texts=%v", tt.Texts())
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo on Comment deleted toast: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if _, okBadge2 := tt.Access("Comments (2)"); !okBadge2 {
		t.Fatalf("expected TopBar 'Comments (2)' restored after Undo; accs=%+v", tt.AccessAll())
	}
}

package shell

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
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
		Content: "Ship Notion-style inline comments and right-side drawer.",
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

	// 1. Initially 0 comments -> quiet "Comments" button in TopBar & "Add comment" under Title
	if _, ok := tt.Access("Comments"); !ok {
		t.Fatalf("expected quiet 'Comments' button in TopBar when count is 0")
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
		Quote:  "Notion-style inline comments",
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

	// 4. Click TopBar Comments button -> opens 320pt Comments Drawer with Open (2) / Resolved (0)
	tt.Click("Comments (2)")
	tt.Frame()
	tt.Frame()
	if !app.CommentsDrawerOpen() {
		t.Fatalf("expected Comments Drawer to open on TopBar button click")
	}
	if _, ok := tt.Access("Open (2)"); !ok {
		t.Fatalf("expected 'Open (2)' segmented tab in Comments Drawer; got %+v", tt.AccessAll())
	}
	if _, ok := tt.Access("Resolved (0)"); !ok {
		t.Fatalf("expected 'Resolved (0)' segmented tab in Comments Drawer")
	}

	// 5. Resolve the inline thread and verify tabs update to Open (1) / Resolved (1), then switch to Resolved tab & Reopen!
	if _, err := app.resolveCommentThread(inlineTh.ID, true); err != nil {
		t.Fatalf("resolveCommentThread: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Access("Open (1)"); !ok {
		t.Fatalf("expected 'Open (1)' after resolving one thread")
	}
	if _, okResTab := tt.Access("Resolved (1)"); !okResTab {
		t.Fatalf("expected 'Resolved (1)' after resolving one thread")
	}

	tt.Click("Resolved (1)")
	tt.Frame()
	if app.CommentsDrawerTab() != "resolved" {
		t.Fatalf("expected CommentsDrawerTab()='resolved', got %q", app.CommentsDrawerTab())
	}
	if _, okReopen := tt.Access("Reopen"); !okReopen {
		t.Fatalf("expected 'Reopen' button on Resolved tab; got %+v", tt.AccessAll())
	}
	tt.Click("Reopen")
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Access("Open (2)"); !ok {
		t.Fatalf("expected 'Open (2)' after reopening resolved thread")
	}
}

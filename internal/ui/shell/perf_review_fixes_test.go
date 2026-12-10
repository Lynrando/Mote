package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type minimalShellEnv struct {
	st     *state.AppState
	ops    *noteops.Service
	broker *events.Broker
	app    *App
	dir    string
}

func newMinimalShellEnv(t *testing.T, withBroker bool) *minimalShellEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	var broker *events.Broker
	if withBroker {
		broker = events.NewBroker()
	}
	ops := noteops.NewService(dbStore, broker)
	st := state.New(state.Deps{
		DataDir: dir,
		NoteOps: ops,
		Broker:  broker,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err := st.Refresh(ctx); err != nil {
		_ = dbStore.Close()
		t.Fatalf("st.Refresh: %v", err)
	}
	app := NewApp(st)
	app.onboardingDismissed = true
	t.Cleanup(func() {
		app.Close()
		st.Close()
		_ = dbStore.Close()
	})
	return &minimalShellEnv{
		st:     st,
		ops:    ops,
		broker: broker,
		app:    app,
		dir:    dir,
	}
}

func performDrag(tt *ui.Tester, from, to ui.Rect) {
	sx, sy := from.X+from.W*0.5, from.Y+from.H*0.5
	tx, ty := to.X+to.W*0.5, to.Y+to.H*0.5
	tt.Press(sx, sy)
	tt.Frame()
	// Move past mygo's dragStart threshold first.
	midX := sx + 12
	if tx < sx {
		midX = sx - 12
	}
	tt.Move(midX, sy)
	tt.Frame()
	tt.Move(tx, ty)
	tt.Frame()
	tt.Release(tx, ty)
	tt.Frame()
	tt.Frame()
}

func TestMultiTypeDragAndDropTargets(t *testing.T) {
	ctx := context.Background()

	seed := func(t *testing.T) (*minimalShellEnv, noteops.FolderInfo, noteops.FolderInfo, *noteops.NoteDetail, *model.WhiteboardSummary, model.Database) {
		t.Helper()
		env := newMinimalShellEnv(t, false)
		targetFolder, err := env.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "DropTargetFolder"})
		if err != nil {
			t.Fatalf("CreateFolder target: %v", err)
		}
		srcFolder, err := env.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "DragSrcFolder"})
		if err != nil {
			t.Fatalf("CreateFolder src: %v", err)
		}
		srcNote, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "DragSrcNote"})
		if err != nil {
			t.Fatalf("CreateNote src: %v", err)
		}
		srcWB, err := env.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "DragSrcCanvas"})
		if err != nil {
			t.Fatalf("CreateWhiteboard src: %v", err)
		}
		srcCol, err := env.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "DragSrcCollection"})
		if err != nil {
			t.Fatalf("CreateDatabase src: %v", err)
		}
		if err := env.st.Refresh(ctx); err != nil {
			t.Fatalf("st.Refresh: %v", err)
		}
		return env, *targetFolder, *srcFolder, srcNote, &model.WhiteboardSummary{ID: srcWB.ID, Title: srcWB.Title}, *srcCol
	}

	assertFolderID := func(t *testing.T, label string, got *string, want string) {
		t.Helper()
		if want == "" {
			if got != nil && *got != "" {
				t.Fatalf("%s: expected nil/empty folderID, got %q", label, *got)
			}
			return
		}
		if got == nil || *got != want {
			var g string
			if got != nil {
				g = *got
			}
			t.Fatalf("%s: expected folderID %q, got %q", label, want, g)
		}
	}

	// Find an occurrence of text within a horizontal x-range (e.g. sidebar vs main content).
	findInXRange := func(t *testing.T, tt *ui.Tester, text string, minX, maxX float32) ui.Rect {
		t.Helper()
		r, ok := tt.Find(text)
		if ok && r.X >= minX && r.X <= maxX {
			return r
		}
		t.Fatalf("could not find %q in x=[%.0f, %.0f] (last=%+v, ok=%v, texts=%v)", text, minX, maxX, r, ok, tt.Texts())
		return ui.Rect{}
	}

	t.Run("SidebarFolderAndRootDropTargets", func(t *testing.T) {
		env, targetFolder, srcFolder, srcNote, srcWB, srcCol := seed(t)
		// Render a dedicated drag-source bar next to the real sidebar folder + root drop targets
		// so coordinates are deterministic regardless of scroll position or duplicate labels in Home.
		var activePayload any
		var srcRect, targetRect, rootRect ui.Rect
		tt := ui.NewTesterWith(func(c *ui.Context) {
			snap := env.st.Snapshot()
			idx := env.app.workspaceIdx(snap)
			ui.Row(c).Fill().Gap(16).Padding(16).Children(func() {
				src := ui.Box(c).Key("test-drag-src").Width(120).Height(36).Drag(activePayload)
				srcRect = src.Bounds()
				ui.Column(c).Width(240).Gap(8).Children(func() {
					env.app.wrapSidebarRootDropTarget(c, "test-root", func() {
						r := ui.Box(c).Key("test-root-inner").FillWidth().Height(SBRowH)
						rootRect = r.Bounds()
					})
					el := env.app.renderSidebarFolderRow(c, idx, targetFolder, 0, 0, false, false, false)
					targetRect = el.Bounds()
				})
			})
		}, 600, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		cases := []struct {
			name    string
			payload any
			check   func(wantFolderID string)
		}{
			{
				name:    "Note",
				payload: state.DragNotePayload{NoteID: srcNote.ID, Title: srcNote.Title},
				check: func(want string) {
					n, ok := env.st.FindNote(srcNote.ID)
					if !ok {
						t.Fatalf("note missing after drop")
					}
					assertFolderID(t, "sidebar note", n.FolderID, want)
				},
			},
			{
				name:    "Whiteboard",
				payload: state.DragWhiteboardPayload{WhiteboardID: srcWB.ID, Title: srcWB.Title},
				check: func(want string) {
					wb, ok := env.st.FindWhiteboard(srcWB.ID)
					if !ok {
						t.Fatalf("whiteboard missing after drop")
					}
					assertFolderID(t, "sidebar whiteboard", wb.FolderID, want)
				},
			},
			{
				name:    "Folder",
				payload: state.DragFolderPayload{FolderID: srcFolder.ID, Name: srcFolder.Name},
				check: func(want string) {
					f, ok := env.st.FindFolder(srcFolder.ID)
					if !ok {
						t.Fatalf("folder missing after drop")
					}
					assertFolderID(t, "sidebar folder", f.ParentID, want)
				},
			},
			{
				name:    "Collection",
				payload: state.DragCollectionPayload{DatabaseID: srcCol.ID, Name: srcCol.Name},
				check: func(want string) {
					db, ok := env.st.FindDatabase(srcCol.ID)
					if !ok {
						t.Fatalf("collection missing after drop")
					}
					assertFolderID(t, "sidebar collection", db.FolderID, want)
				},
			},
		}

		for _, tc := range cases {
			activePayload = tc.payload
			tt.Frame()
			tt.Frame()
			performDrag(tt, srcRect, targetRect)
			if err := env.st.Refresh(ctx); err != nil {
				t.Fatalf("refresh after %s drop to folder: %v", tc.name, err)
			}
			tc.check(targetFolder.ID)

			// Drag back to root via wrapSidebarRootDropTarget.
			performDrag(tt, srcRect, rootRect)
			if err := env.st.Refresh(ctx); err != nil {
				t.Fatalf("refresh after %s drop to root: %v", tc.name, err)
			}
			tc.check("")
		}
	})

	t.Run("HomeFolderCardDropTarget", func(t *testing.T) {
		env, targetFolder, srcFolder, srcNote, srcWB, srcCol := seed(t)
		var activePayload any
		var srcRect, cardRect ui.Rect
		tt := ui.NewTesterWith(func(c *ui.Context) {
			snap := env.st.Snapshot()
			idx := env.app.workspaceIdx(snap)
			node := idx.tree.ByID[targetFolder.ID]
			ui.Row(c).Fill().Gap(20).Padding(16).Children(func() {
				src := ui.Box(c).Key("test-card-drag-src").Width(100).Height(40).Drag(activePayload)
				srcRect = src.Bounds()
				holder := ui.Box(c).Key("test-card-holder").Width(220).Height(180)
				holder.Children(func() {
					env.app.renderFolderCard(c, snap, node, 220, 180)
				})
				cardRect = holder.Bounds()
			})
		}, 600, 320, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		// Verify self-drop is ignored via getFolderDescendants.
		activePayload = state.DragFolderPayload{FolderID: targetFolder.ID, Name: targetFolder.Name}
		tt.Frame()
		tt.Frame()
		performDrag(tt, srcRect, cardRect)
		_ = env.st.Refresh(ctx)
		if tf, ok := env.st.FindFolder(targetFolder.ID); !ok || tf.ParentID != nil {
			t.Fatalf("self-drop should not move folder: %+v", tf)
		}

		payloads := []any{
			state.DragNotePayload{NoteID: srcNote.ID, Title: srcNote.Title},
			state.DragWhiteboardPayload{WhiteboardID: srcWB.ID, Title: srcWB.Title},
			state.DragFolderPayload{FolderID: srcFolder.ID, Name: srcFolder.Name},
			state.DragCollectionPayload{DatabaseID: srcCol.ID, Name: srcCol.Name},
		}
		for _, p := range payloads {
			activePayload = p
			tt.Frame()
			tt.Frame()
			performDrag(tt, srcRect, cardRect)
			if err := env.st.Refresh(ctx); err != nil {
				t.Fatalf("refresh: %v", err)
			}
		}

		n, _ := env.st.FindNote(srcNote.ID)
		assertFolderID(t, "folder card note", n.FolderID, targetFolder.ID)
		wb, _ := env.st.FindWhiteboard(srcWB.ID)
		assertFolderID(t, "folder card whiteboard", wb.FolderID, targetFolder.ID)
		f, _ := env.st.FindFolder(srcFolder.ID)
		assertFolderID(t, "folder card folder", f.ParentID, targetFolder.ID)
		db, _ := env.st.FindDatabase(srcCol.ID)
		assertFolderID(t, "folder card collection", db.FolderID, targetFolder.ID)
	})

	t.Run("HomeListFolderRowDropTarget", func(t *testing.T) {
		env, targetFolder, srcFolder, srcNote, srcWB, srcCol := seed(t)
		env.app.setHomeViewMode(state.HomeViewList)
		// Collapse sidebar so tt.Find unambiguously resolves the Home list rows.
		if !env.st.Prefs().SidebarCollapsed {
			env.app.ToggleSidebar()
		}
		tt := ui.NewTesterWith(env.app.MainView, 1280, 840, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.Frame()
		tt.Frame()

		for _, label := range []string{"DragSrcNote", "DragSrcCanvas", "DragSrcFolder", "DragSrcCollection"} {
			srcR := findInXRange(t, tt, label, 0, 1280)
			dstR := findInXRange(t, tt, "DropTargetFolder", 0, 1280)
			// Grab the row's left name column so stacked top-center Undo toasts from earlier
			// drops do not intercept the pointer at the horizontal center of the 1120pt row.
			srcHit := ui.Rect{X: srcR.X + 40, Y: srcR.Y, W: 80, H: srcR.H}
			dstHit := ui.Rect{X: dstR.X + 40, Y: dstR.Y, W: 80, H: dstR.H}
			performDrag(tt, srcHit, dstHit)
			if err := env.st.Refresh(ctx); err != nil {
				t.Fatalf("refresh after %s: %v", label, err)
			}
			tt.Frame()
			tt.Frame()
		}

		n, _ := env.st.FindNote(srcNote.ID)
		assertFolderID(t, "home list note", n.FolderID, targetFolder.ID)
		wb, _ := env.st.FindWhiteboard(srcWB.ID)
		assertFolderID(t, "home list whiteboard", wb.FolderID, targetFolder.ID)
		f, _ := env.st.FindFolder(srcFolder.ID)
		assertFolderID(t, "home list folder", f.ParentID, targetFolder.ID)
		db, _ := env.st.FindDatabase(srcCol.ID)
		assertFolderID(t, "home list collection", db.FolderID, targetFolder.ID)
	})
}

func TestCommentsDrawerVirtualizationKeepsPinnedLastThreadMounted(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false)

	note, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Drawer Virt Note",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	var threads []*model.CommentThread
	for i := 1; i <= 25; i++ {
		th, err := env.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
			NoteID: note.ID,
			Scope:  model.CommentScopePage,
			Body:   fmt.Sprintf("UniqueThreadBody-%02d", i),
		})
		if err != nil {
			t.Fatalf("CreateCommentThread %d: %v", i, err)
		}
		threads = append(threads, th)
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	env.app.OpenNote(note.ID)
	env.app.OpenCommentsDrawer()

	// Find the thread that appears LAST in visibleThreads order at scroll Y=0.
	env.app.mu.Lock()
	loaded := append([]model.CommentThread(nil), env.app.activeNoteComments...)
	env.app.mu.Unlock()
	if len(loaded) != 25 {
		t.Fatalf("expected 25 loaded comment threads, got %d", len(loaded))
	}
	lastTh := loaded[len(loaded)-1]
	lastBody := lastTh.Messages[0].Body

	// Render the Comments Drawer directly (isolated from the inline page discussion footer in note_view.go).
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Fill().Children(func() {
			env.app.renderCommentsDrawer(c, env.st.Snapshot(), state.NavTarget{Kind: state.NavNote, ID: note.ID})
		})
	}, 1280, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Sanity check: when unpinned at scroll Y=0, thread #25 is virtualized out.
	if tt.HasText(lastBody) {
		t.Fatalf("expected unpinned last thread %q to be virtualized off-screen at Y=0", lastBody)
	}

	// 1. Pinned via activeCommentThreadID -> must stay mounted at Y=0.
	env.app.activeCommentThreadID = lastTh.ID
	tt.Frame()
	tt.Frame()
	if !tt.HasText(lastBody) {
		t.Fatalf("expected active last thread %q to stay mounted while scrolled to Y=0", lastBody)
	}

	// 2. Pinned via drawerEditMsgID (active cleared) -> editing input stays mounted at Y=0.
	env.app.activeCommentThreadID = ""
	env.app.drawerEditMsgID = lastTh.Messages[0].ID
	env.app.drawerEditMsgDraft = "EditingPinnedThread25"
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Save") {
		t.Fatalf("expected editing controls for pinned thread #25 to stay mounted at Y=0, texts=%v", tt.Texts())
	}
	_ = threads
}

func TestExternalEditImmediatelyAfterSelfSaveNotSwallowed(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, true)

	doc1 := json.RawMessage(`{"content":[{"content":[{"text":"local saved v1","type":"text"}],"type":"paragraph"}],"type":"doc"}`)
	docExt := json.RawMessage(`{"content":[{"content":[{"text":"external cli v2","type":"text"}],"type":"paragraph"}],"type":"doc"}`)
	note, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Sync Note",
		ContentJSON: doc1,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}
	env.app.OpenNote(note.ID)

	// Mark broker active and perform a local flush save.
	env.app.mu.Lock()
	env.app.brokerActive = true
	env.app.noteDirty = true
	env.app.notePendingTitle = "Sync Note Local"
	env.app.notePendingJSON = doc1
	env.app.mu.Unlock()
	if err := env.app.flushActiveNote(); err != nil {
		t.Fatalf("flushActiveNote: %v", err)
	}

	// Self-save event (content matches lastSaved) must NOT queue extReloadNote.
	env.app.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "note", Action: "upsert", ID: note.ID})
	env.app.waitForChangeWorker()
	env.app.mu.Lock()
	if env.app.extReloadNote != nil {
		env.app.mu.Unlock()
		t.Fatalf("expected self-save event not to queue extReloadNote")
	}
	env.app.mu.Unlock()

	// Simulate an immediate external CLI/MCP edit (< 250ms after local save!) whose own
	// prior self-save event might have been dropped in a burst. Must NEVER be swallowed.
	extTitle := "Sync Note External"
	if _, err := env.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{
		Title:       &extTitle,
		ContentJSON: &docExt,
	}); err != nil {
		t.Fatalf("external UpdateNote: %v", err)
	}
	env.app.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "note", Action: "upsert", ID: note.ID})
	env.app.waitForChangeWorker()

	env.app.mu.Lock()
	got := env.app.extReloadNote
	env.app.mu.Unlock()
	if got == nil || got.Title != extTitle {
		t.Fatalf("expected external edit %q to queue extReloadNote, got %+v", extTitle, got)
	}
}

func TestAppCloseAndResetAfterWorkspaceSwitchClearCachesAndListeners(t *testing.T) {
	env := newMinimalShellEnv(t, false)
	a := env.app

	// Populate sync.Maps and per-workspace caches.
	sidebarViewStates.Store(a, &sidebarViewState{})
	historyDrawerStates.Store(a, &historyDrawerState{})
	a.mu.Lock()
	a.wbSummaryCache = map[string]*model.WhiteboardSummary{"wb-1": {ID: "wb-1"}}
	a.wbSummaryCacheVer = 42
	a.blankNoteCacheID = "note-1"
	a.blankNoteCacheVer = 7
	a.blankNoteCacheExtVer = 3
	a.blankNoteCacheEmpty = true
	a.mu.Unlock()

	a.ResetAfterWorkspaceSwitch(false)

	a.mu.Lock()
	if a.wbSummaryCache != nil || a.wbSummaryCacheVer != 0 {
		a.mu.Unlock()
		t.Fatalf("expected wbSummaryCache cleared after workspace switch")
	}
	if a.blankNoteCacheID != "" || a.blankNoteCacheVer != 0 || a.blankNoteCacheExtVer != 0 {
		a.mu.Unlock()
		t.Fatalf("expected blankNoteCache cleared after workspace switch")
	}
	a.mu.Unlock()
	if _, ok := sidebarViewStates.Load(a); ok {
		t.Fatal("expected sidebarViewStates deleted on ResetAfterWorkspaceSwitch")
	}
	if _, ok := historyDrawerStates.Load(a); ok {
		t.Fatal("expected historyDrawerStates deleted on ResetAfterWorkspaceSwitch")
	}

	// Re-populate and verify App.Close() deletes them and unregisters refresh listener.
	sidebarViewStates.Store(a, &sidebarViewState{})
	historyDrawerStates.Store(a, &historyDrawerState{})
	_ = a.qnDraftSync()
	a.Close()
	if _, ok := sidebarViewStates.Load(a); ok {
		t.Fatal("expected sidebarViewStates deleted on App.Close")
	}
	if _, ok := historyDrawerStates.Load(a); ok {
		t.Fatal("expected historyDrawerStates deleted on App.Close")
	}
	qnDraftSyncMu.Lock()
	_, hasQNSync := qnDraftSyncMap[a]
	qnDraftSyncMu.Unlock()
	if hasQNSync {
		t.Fatal("expected qnDraftSyncMap deleted on App.Close")
	}
	a.mu.Lock()
	if a.unsubRefresh != nil {
		a.mu.Unlock()
		t.Fatal("expected unsubRefresh cleared on App.Close")
	}
	a.mu.Unlock()
}

func TestBlockCommentUndoReloadsSynchronouslyWithoutBroker(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false) // broker == nil

	docWithBlock := json.RawMessage(`{"content":[{"attrs":{"id":"blk-1"},"content":[{"text":"Alpha block","type":"text"}],"type":"paragraph"},{"attrs":{"id":"blk-2"},"content":[{"text":"Keep me","type":"text"}],"type":"paragraph"}],"type":"doc"}`)
	docWithoutBlock := json.RawMessage(`{"content":[{"attrs":{"id":"blk-2"},"content":[{"text":"Keep me","type":"text"}],"type":"paragraph"}],"type":"doc"}`)

	note, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Block Comment Undo",
		ContentJSON: docWithBlock,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := env.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID:  note.ID,
		Scope:   model.CommentScopeBlock,
		BlockID: "blk-1",
		Body:    "Remember this paragraph",
	}); err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	env.app.OpenNote(note.ID)
	env.app.mu.Lock()
	if len(env.app.activeNoteComments) != 1 {
		env.app.mu.Unlock()
		t.Fatalf("expected 1 active block comment initially, got %d", len(env.app.activeNoteComments))
	}
	// Delete blk-1 and flush.
	env.app.noteDirty = true
	env.app.notePendingTitle = note.Title
	env.app.notePendingJSON = docWithoutBlock
	env.app.mu.Unlock()
	if err := env.app.flushActiveNote(); err != nil {
		t.Fatalf("flush delete block: %v", err)
	}
	env.app.mu.Lock()
	if len(env.app.activeNoteComments) != 0 {
		env.app.mu.Unlock()
		t.Fatalf("expected 0 active comments after deleting block, got %d", len(env.app.activeNoteComments))
	}
	// Undo: restore blk-1 (note there is NO "comment" mark in ContentJSON!).
	env.app.noteDirty = true
	env.app.notePendingTitle = note.Title
	env.app.notePendingJSON = docWithBlock
	env.app.mu.Unlock()
	if err := env.app.flushActiveNote(); err != nil {
		t.Fatalf("flush undo block: %v", err)
	}
	env.app.mu.Lock()
	gotCount := len(env.app.activeNoteComments)
	env.app.mu.Unlock()
	if gotCount != 1 {
		t.Fatalf("expected block comment to reload synchronously via CommentsChanged on Undo, got %d", gotCount)
	}
}

func TestRefreshListenerUnpinsHiddenPinnedWindowAndPrefsErrorShowsToast(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false)

	note, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Secret Sticky"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	windowClosed := false
	sess := env.app.NewPinnedNoteSession(note.ID, PinnedNoteHooks{
		CloseWindow: func() {
			windowClosed = true
		},
	})
	defer sess.Close()

	// Hide the note externally WITHOUT ever rendering sess.View (hidden pinned window).
	if _, err := env.ops.SetNoteHidden(ctx, note.ID, true); err != nil {
		t.Fatalf("SetNoteHidden: %v", err)
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh after hide: %v", err)
	}
	if !windowClosed {
		t.Fatal("expected RefreshListener to immediately unpin/close hidden pinned note session")
	}

	// Verify SetOnPrefsSaveError is wired to ToastError by pointing DataDir at a regular file.
	blocker := filepath.Join(env.dir, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	stBad := state.New(state.Deps{
		DataDir: blocker,
		NoteOps: env.ops,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer stBad.Close()
	appBad := NewApp(stBad)
	defer appBad.Close()
	appBad.onboardingDismissed = true

	stBad.UpdatePrefs(func(p *state.UIPrefs) {
		p.SidebarCollapsed = !p.SidebarCollapsed
	})
	tt := ui.NewTesterWith(appBad.MainView, 800, 600, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	waitUntil(t, 3*time.Second, "prefs save error toast", func() bool {
		tt.Frame()
		return tt.HasText("Failed to save preferences")
	})
}

func TestPrefixSumVirtualizerZeroScrollJitterAndCacheCap(t *testing.T) {
	heights := make([]float32, 30)
	heights[0] = 240
	heights[1] = 190
	heights[2] = 160
	for i := 3; i < len(heights); i++ {
		heights[i] = 72
	}
	const gap float32 = 8
	var exactTotal float32
	for i, h := range heights {
		exactTotal += h
		if i < len(heights)-1 {
			exactTotal += gap
		}
	}

	for _, sy := range []float32{0, 120, 480, 900, 1800, 99999} {
		first, last, topH, botH := computePrefixSumWindow(len(heights), sy, 420, gap, 2, func(i int) float32 {
			return heights[i]
		})
		if first >= last {
			t.Fatalf("scrollY=%.0f: expected non-empty window, got [%d,%d)", sy, first, last)
		}
		var visH float32
		for i := first; i < last; i++ {
			visH += heights[i]
			if i < last-1 {
				visH += gap
			}
		}
		gotTotal := topH + visH + botH
		if math.Abs(float64(gotTotal-exactTotal)) > 0.01 {
			t.Fatalf("scrollY=%.0f: total height mismatch got=%.2f want=%.2f (top=%.2f vis=%.2f bot=%.2f)",
				sy, gotTotal, exactTotal, topH, visH, botH)
		}
	}

	// Mutating heights of newly visible cards at/below scrollY (first1 + overscan)
	// must NEVER shift `first` or `topH` (unlike a rolling mean of visible heights).
	const overscan = 2
	first1, _, topH1, _ := computePrefixSumWindow(len(heights), 1200, 420, gap, overscan, func(i int) float32 {
		return heights[i]
	})
	if first1 < 4 {
		t.Fatalf("expected first1 >= 4 at scrollY=1200, got %d", first1)
	}
	for i := first1 + overscan; i < len(heights); i++ {
		heights[i] = 140
	}
	first2, _, topH2, _ := computePrefixSumWindow(len(heights), 1200, 420, gap, overscan, func(i int) float32 {
		return heights[i]
	})
	if first1 != first2 || topH1 != topH2 {
		t.Fatalf("top spacer shifted when newly visible card heights changed: (%d, %.2f) -> (%d, %.2f)", first1, topH1, first2, topH2)
	}

	// Verify recordVirtHeight caps at maxVirtHeightCacheEntries without clearing on existing-key updates.
	cache := make(map[string]float32)
	for i := 0; i < maxVirtHeightCacheEntries; i++ {
		recordVirtHeight(&cache, fmt.Sprintf("k-%d", i), 80)
	}
	recordVirtHeight(&cache, "k-0", 96)
	if len(cache) != maxVirtHeightCacheEntries || cache["k-0"] != 96 {
		t.Fatalf("existing key update should not evict cache: len=%d k0=%.0f", len(cache), cache["k-0"])
	}
	recordVirtHeight(&cache, "k-overflow", 110)
	if len(cache) != 1 || cache["k-overflow"] != 110 {
		t.Fatalf("overflow should reset cache: len=%d", len(cache))
	}
}

func TestEmbeddedTableTabStepRespectsEmbedRowCap(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false)

	db, err := env.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Large Embedded Table"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	for i := 1; i <= 50; i++ {
		if _, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:      fmt.Sprintf("Row %02d", i),
			DatabaseID: &db.ID,
		}); err != nil {
			t.Fatalf("CreateNote %d: %v", i, err)
		}
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}
	snap := env.st.Snapshot()
	var activeView model.View
	for _, v := range snap.Views {
		if v.DatabaseID != nil && *v.DatabaseID == db.ID {
			activeView = v
			break
		}
	}
	var rows []noteops.NoteSummary
	for _, n := range snap.Notes {
		if n.DatabaseID != nil && *n.DatabaseID == db.ID {
			rows = append(rows, n)
		}
	}
	if len(rows) != 50 {
		t.Fatalf("expected 50 rows, got %d", len(rows))
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		curSnap := env.st.Snapshot()
		env.app.renderCollectionTableWithViewport(c, curSnap, env.st.Prefs(), *db, activeView, model.CollectionSystemProps{}, false, false, false, nil, nil, rows, len(rows), nil, true, 760)
	}, 900, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	cs := env.app.colState()
	if len(cs.tableStepRowIDs) != 40 {
		t.Fatalf("expected tableStepRowIDs capped at 40 for embedded table, got %d", len(cs.tableStepRowIDs))
	}
	lastRowID := cs.tableStepRowIDs[39]
	lastPropID := cs.tableStepPropIDs[len(cs.tableStepPropIDs)-1]
	if env.app.stepCollectionTableCell(db.ID, lastRowID, lastPropID, +1) {
		t.Fatal("expected Tab past embedded row 40 to return false instead of stepping to unmounted row 41")
	}

	// Expanding "Show all 50 rows" updates tableStepRowIDs to 50.
	cs.embedExpandedRows["tbl:"+db.ID+":"+activeView.ID] = true
	tt.Frame()
	if len(cs.tableStepRowIDs) != 50 {
		t.Fatalf("expected tableStepRowIDs to expand to 50 after Show all, got %d", len(cs.tableStepRowIDs))
	}
}

func TestSearchDialogTruncationCueAndKeyboardBounds(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false)

	for i := 1; i <= maxSearchDocItems+5; i++ {
		if _, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title: fmt.Sprintf("TruncMatch %02d", i),
		}); err != nil {
			t.Fatalf("CreateNote %d: %v", i, err)
		}
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	tt := ui.NewTesterWith(env.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()

	env.app.searchQuery = "TruncMatch"
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Showing top matches — type more to refine") {
		t.Fatalf("expected truncation cue when > %d documents match", maxSearchDocItems)
	}
	items, truncated := env.app.buildSearchItemsWithMeta(env.st.Snapshot(), env.st.Prefs())
	if !truncated {
		t.Fatal("expected truncated=true")
	}
	// Wrapping backwards from index 0 lands on len(items)-1 (the hint is NOT selectable).
	env.app.searchIndex = 0
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if env.app.searchIndex != len(items)-1 {
		t.Fatalf("expected searchIndex wrap to %d, got %d", len(items)-1, env.app.searchIndex)
	}

	// Refining to a single match hides the truncation cue.
	env.app.searchQuery = "TruncMatch 01"
	tt.Frame()
	tt.Frame()
	if tt.HasText("Showing top matches — type more to refine") {
		t.Fatal("did not expect truncation cue when results are below all section caps")
	}
}

func TestExternalMDDirtyCheckDoesNotUseFragileLengthHeuristic(t *testing.T) {
	env := newMinimalShellEnv(t, false)
	mdPath := filepath.Join(env.dir, "sample.md")
	if err := os.WriteFile(mdPath, []byte("Hello world\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	sess := env.app.NewExternalMDSession(mdPath, ExternalMDHooks{})
	defer sess.Close()

	// Construct JSON semantically identical to lastSavedNormJSON, with a different byte
	// length and NO '\n' or `": "` (e.g. space after comma `, `).
	compact := json.RawMessage(`{"content":[{"content":[{"text":"Hello world","type":"text"}],"type":"paragraph"}],"type":"doc"}`)
	spacedComma := json.RawMessage(`{"content":[{"content":[{"text":"Hello world", "type":"text"}], "type":"paragraph"}], "type":"doc"}`)
	norm := normalizedNoteJSON(compact)

	sess.mu.Lock()
	sess.lastSavedJSON = compact
	sess.lastSavedNormJSON = norm
	sess.lastSavedEditorJSON = compact
	sess.dirty = false
	sess.mu.Unlock()

	sess.onEditorChange(contracts.EditorChange{ContentJSON: spacedComma})
	if sess.IsDirty() {
		t.Fatal("expected semantically identical JSON with different length (no newline or ': ') to stay clean")
	}

	edited := json.RawMessage(`{"content":[{"content":[{"text":"Hello world!","type":"text"}],"type":"paragraph"}],"type":"doc"}`)
	sess.onEditorChange(contracts.EditorChange{ContentJSON: edited})
	if !sess.IsDirty() {
		t.Fatal("expected genuine content edit to mark session dirty")
	}
}

package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestCollectionOpenRecordDoesNotReorderListAndPeekAutoCloses(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	contentOn := true
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:           "Sprint Backlog",
		Template:       "instant",
		ContentEnabled: &contentOn,
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}

	dbID := col.ID
	r1, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Row Alpha", Content: "First", DatabaseID: &dbID})
	if err != nil {
		t.Fatalf("CreateNote Alpha: %v", err)
	}
	time.Sleep(3 * time.Millisecond)
	r2, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Row Beta", Content: "Second", DatabaseID: &dbID})
	if err != nil {
		t.Fatalf("CreateNote Beta: %v", err)
	}
	time.Sleep(3 * time.Millisecond)
	r3, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Row Gamma", Content: "Third", DatabaseID: &dbID})
	if err != nil {
		t.Fatalf("CreateNote Gamma: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	origBetaUpdated := r2.UpdatedAt

	fx.app.OpenCollection(col.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Verify initial stable order: Alpha, Beta, Gamma.
	rows0 := collectionRowsForDB(fx.st.Snapshot(), col.ID)
	if len(rows0) != 3 || rows0[0].ID != r1.ID || rows0[1].ID != r2.ID || rows0[2].ID != r3.ID {
		t.Fatalf("unexpected initial collection row order: %+v", rows0)
	}

	// Open Row Beta in Side-Peek without editing anything.
	fx.app.openCollectionSidePeek(r2.ID, false)
	tt.Frame()
	tt.Frame()
	if fx.app.colState().peekNoteID != r2.ID {
		t.Fatalf("expected Side-Peek open for Row Beta")
	}

	// Click outside Side-Peek on the left table region -> Side-Peek must auto-dismiss!
	tt.ClickAt(320, 420)
	tt.Frame()
	tt.Frame()
	if fx.app.colState().peekNoteID != "" {
		t.Fatalf("expected clicking outside Side-Peek to auto-dismiss it, got peekNoteID=%q", fx.app.colState().peekNoteID)
	}

	// Verify Row Beta's UpdatedAt was NOT dirtied merely by opening & closing Side-Peek.
	_ = fx.st.Refresh(ctx)
	betaAfterOpen, err := fx.ops.GetNote(ctx, r2.ID)
	if err != nil {
		t.Fatalf("GetNote Beta: %v", err)
	}
	if betaAfterOpen.UpdatedAt != origBetaUpdated {
		t.Fatalf("opening & closing Side-Peek without edits must NOT bump UpdatedAt: got %d, want %d",
			betaAfterOpen.UpdatedAt, origBetaUpdated)
	}

	// Even when editing Row Beta (which bumps UpdatedAt), default Collection order must remain Alpha -> Beta -> Gamma!
	time.Sleep(3 * time.Millisecond)
	fx.app.RenameNote(r2.ID, "Row Beta Edited")
	_ = fx.st.Refresh(ctx)
	rowsAfterEdit := sortCollectionRows(collectionRowsForDB(fx.st.Snapshot(), col.ID), nil, nil, nil)
	if len(rowsAfterEdit) != 3 || rowsAfterEdit[0].ID != r1.ID || rowsAfterEdit[1].ID != r2.ID || rowsAfterEdit[2].ID != r3.ID {
		t.Fatalf("editing Row Beta must NOT jump it to top of Collection: got [%s, %s, %s]",
			rowsAfterEdit[0].Title, rowsAfterEdit[1].Title, rowsAfterEdit[2].Title)
	}
}

func TestHomeBatchMultiSelectIncludesCollectionsAndTrashUndo(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Design Specs",
		Template: "instant",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenHome()
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Enter Home multi-select mode.
	if err := tt.Click("Select"); err != nil {
		t.Fatalf("Click Select failed: %v", err)
	}
	tt.Frame()

	// Click on the Collection card checkbox in Grid view -> must select Collection instead of navigating away!
	if err := tt.Click("Select Design Specs"); err != nil {
		t.Fatalf("Click 'Select Design Specs' checkbox failed: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()

	if fx.app.CurrentRoute() != RouteHome {
		t.Fatalf("clicking Collection card in batch mode must stay on RouteHome, got %v", fx.app.CurrentRoute())
	}
	if !fx.app.homeState().selectedKeys["col:"+col.ID] {
		t.Fatalf("expected Collection col:%s to be selected in batch mode; selected=%v", col.ID, fx.app.homeState().selectedKeys)
	}
	if !tt.HasText("1 selected") {
		t.Fatalf("expected floating batch toolbar '1 selected'; texts=%v", tt.Texts())
	}

	// Click Delete in floating batch toolbar -> Collection moves to Trash!
	if err := tt.Click("Move to Trash"); err != nil {
		t.Fatalf("Click Move to Trash failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if _, found := fx.st.FindDatabase(col.ID); found {
		t.Fatalf("expected Collection %s moved to Trash after batch Delete", col.ID)
	}

	// Click Undo on toast -> Collection is restored!
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("Click Undo failed: %v", err)
	}
	tt.Frame()
	if _, found := fx.st.FindDatabase(col.ID); !found {
		t.Fatalf("expected Collection %s restored after Undo", col.ID)
	}
}

func TestPageCommentComposerAndDrawersAutoDismissOnUnfocus(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenNote(fx.richNoteID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Open page-level comment composer under Title.
	if err := tt.Click("Add comment"); err != nil {
		t.Fatalf("Click Add comment failed: %v", err)
	}
	tt.Frame()
	if !fx.app.pageCommentComposerOpen {
		t.Fatal("expected pageCommentComposerOpen == true")
	}
	// Empty composer must NOT clutter the bar with a Cancel button.
	if tt.HasText("Cancel") {
		t.Fatalf("empty page comment composer should not require a Cancel button; texts=%v", tt.Texts())
	}

	// Click outside onto the document prose (below inline #tag strip + composer) -> empty composer auto-disappears immediately!
	tt.ClickAt(480, 360)
	tt.Frame()
	tt.Frame()
	if fx.app.pageCommentComposerOpen {
		t.Fatal("expected empty page comment composer to auto-dismiss on outside click / unfocus")
	}

	// 2. Open right-side Comments Drawer -> clicking document text keeps it open; Esc closes it!
	fx.app.OpenCommentsDrawer()
	tt.Frame()
	tt.Frame()
	if !fx.app.CommentsDrawerOpen() {
		t.Fatal("expected CommentsDrawerOpen() == true")
	}
	tt.ClickAt(480, 220)
	tt.Frame()
	tt.Frame()
	if !fx.app.CommentsDrawerOpen() {
		t.Fatal("expected CommentsDrawer to stay open when clicking document")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if fx.app.CommentsDrawerOpen() {
		t.Fatal("expected CommentsDrawer to close on Esc")
	}

	// 3. Open right-side Version History Drawer -> clicking document text keeps it open; Esc closes it!
	fx.app.OpenHistory(fx.richNoteID)
	tt.Frame()
	tt.Frame()
	if !fx.app.historyOpen {
		t.Fatal("expected historyOpen == true")
	}
	tt.ClickAt(480, 240)
	tt.Frame()
	tt.Frame()
	if !fx.app.historyOpen {
		t.Fatal("expected History drawer to stay open when clicking document")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if fx.app.historyOpen {
		t.Fatal("expected History drawer to close on Esc")
	}
}

func TestRetinaV12FiveFixesVisualAudit(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_RETINA_V12_DIR"))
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

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}
	defer st.Close()

	app := NewApp(st)
	defer app.Close()
	app.SetSurfaceMaterial(theme.SurfaceGlass)
	app.SetSeedDemoOnFirstOnboarding(true)
	app.onboardingUI().syncDirOverride = ""

	const winW, winH = 1280, 860
	newRetinaTester := func(dark bool) *ui.Tester {
		if dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			app.MainView(c)
		}, winW, winH, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		return tt
	}

	// 1. Onboarding Step 1 (Dark Apple Glass)
	ttDark := newRetinaTester(true)
	saveRetinaPNG(t, outDir, "v12_03_onboarding_step1_dark_glass.png", ttDark.Image())

	// 2. Onboarding Step 1 & Step 2 (Light Apple Glass) -> Finish & auto-seed Demo Workspace!
	tt := newRetinaTester(false)
	saveRetinaPNG(t, outDir, "v12_01_onboarding_step1_light_glass.png", tt.Image())

	if err := tt.Click("Next " + design.FormatShortcut("↵")); err != nil {
		t.Fatalf("Click Next ↵: %v", err)
	}
	tt.Frame()
	tt.Frame()
	saveRetinaPNG(t, outDir, "v12_02_onboarding_step2_light_glass.png", tt.Image())

	if err := tt.Click("Get started " + design.FormatShortcut("↵")); err != nil {
		t.Fatalf("Click Get started ↵: %v", err)
	}
	tt.Frame()
	tt.Frame()
	tt.Frame()

	// 3. Home Multi-Select with Product Roadmap Collection selected
	if err := tt.Click("Select"); err != nil {
		t.Fatalf("Click Select: %v", err)
	}
	tt.Frame()
	app.homeState().toggleSelected("col:" + noteops.DemoCollectionRoadmapID)
	tt.Frame()
	tt.Frame()
	saveRetinaPNG(t, outDir, "v12_05_home_multiselect_collection_light.png", tt.Image())
	app.homeState().exitBatchMode()
	tt.Frame()

	// 4. Welcome to Mote — Mermaid Flowchart crisp vector preview + clean Page Comment composer
	app.OpenNote(noteops.DemoNoteWelcomeID)
	tt.Frame()
	tt.Frame()
	tt.Frame()

	// Open clean page comment composer (no Cancel clutter when empty)
	app.pageCommentComposerOpen = true
	app.pageCommentNoteID = noteops.DemoNoteWelcomeID
	app.pageCommentDraft = ""
	tt.Frame()
	tt.Frame()
	saveRetinaPNG(t, outDir, "v12_06_page_comment_composer_clean_light.png", tt.Image())

	// Click outside -> auto-dismisses composer, then scroll to Mermaid Flowchart preview!
	tt.ClickAt(700, 500)
	tt.Frame()
	if app.pageCommentComposerOpen {
		t.Fatalf("expected page comment composer to auto-dismiss on click outside")
	}
	tt.Wheel(760, 460, 0, 260)
	tt.Frame()
	tt.Frame()
	saveRetinaPNG(t, outDir, "v12_04_mermaid_preview_crisp_light.png", tt.Image())
}

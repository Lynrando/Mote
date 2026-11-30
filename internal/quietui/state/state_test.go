package state_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
)

func setupTestStack(t *testing.T) (string, *noteops.Service, *blob.Service, *events.Broker, *config.DesktopSettingsStore) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dataDir
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("cfg.Finalize: %v", err)
	}

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ls, err := local.New(cfg.DataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(store, broker)
	settings := config.NewDesktopSettingsStore(cfg)
	return dataDir, ops, blobSvc, broker, settings
}

func TestUIPrefsPersistenceAndRecentNotes(t *testing.T) {
	dataDir := t.TempDir()

	// 1. Defaults when ui_prefs.json does not exist
	if state.DefaultSidebarWidth != 220 || state.MinSidebarWidth != 180 {
		t.Fatalf("DefaultSidebarWidth=%.1f MinSidebarWidth=%.1f, want 220 and 180",
			state.DefaultSidebarWidth, state.MinSidebarWidth)
	}
	def := state.LoadUIPrefs(dataDir)
	if def.ThemeMode != state.ThemeSystem ||
		def.Typography != state.TypographyFeishu ||
		def.PaperWidth != state.WidthStandard ||
		def.PageWidth != state.PageWidthStandard ||
		def.UIFontScale != state.UIFontScaleDefault ||
		def.OpaqueWindow ||
		def.SidebarWidth != 220 ||
		def.SidebarCollapsed ||
		len(def.RecentNoteIDs) != 0 {
		t.Fatalf("unexpected default prefs: %+v", def)
	}

	// 2. Save & reload via AppState
	var invalidations atomic.Int32
	app := state.New(state.Deps{
		DataDir:      dataDir,
		OnInvalidate: func() { invalidations.Add(1) },
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer app.Close()

	if err := app.UpdatePrefs(func(p *state.UIPrefs) {
		p.ThemeMode = state.ThemeDark
		p.Typography = state.TypographyCraft
		p.PaperWidth = state.WidthWide
		p.PageWidth = state.PageWidthFull
		p.OpaqueWindow = true
		p.UIFontScale = state.UIFontScaleLarge
		p.SidebarWidth = 280
		p.SidebarCollapsed = true
	}); err != nil {
		t.Fatalf("UpdatePrefs: %v", err)
	}

	// Push 10 notes, including duplicates -> capped at 8, most recent first
	for i := 1; i <= 10; i++ {
		if err := app.RecordRecentNote(fmt.Sprintf("note-%d", i)); err != nil {
			t.Fatalf("RecordRecentNote: %v", err)
		}
	}
	if err := app.RecordRecentNote("note-5"); err != nil {
		t.Fatalf("RecordRecentNote duplicate: %v", err)
	}

	got := app.Prefs()
	if len(got.RecentNoteIDs) != state.MaxRecentNotes {
		t.Fatalf("len(RecentNoteIDs) = %d, want %d (%v)", len(got.RecentNoteIDs), state.MaxRecentNotes, got.RecentNoteIDs)
	}
	if got.RecentNoteIDs[0] != "note-5" || got.RecentNoteIDs[1] != "note-10" {
		t.Fatalf("unexpected RecentNoteIDs order: %v", got.RecentNoteIDs)
	}

	// Verify file exists on disk and reloads identically
	if _, err := os.Stat(state.UIPrefsPath(dataDir)); err != nil {
		t.Fatalf("expected ui_prefs.json on disk: %v", err)
	}
	reloaded := state.LoadUIPrefs(dataDir)
	if reloaded.ThemeMode != state.ThemeDark ||
		reloaded.Typography != state.TypographyCraft ||
		reloaded.PaperWidth != state.WidthWide ||
		reloaded.PageWidth != state.PageWidthFull ||
		!reloaded.OpaqueWindow ||
		reloaded.UIFontScale != state.UIFontScaleLarge ||
		reloaded.SidebarWidth != 280 ||
		!reloaded.SidebarCollapsed ||
		len(reloaded.RecentNoteIDs) != state.MaxRecentNotes ||
		reloaded.RecentNoteIDs[0] != "note-5" {
		t.Fatalf("reloaded prefs mismatch: %+v", reloaded)
	}
	if invalidations.Load() == 0 {
		t.Fatal("expected Invalidate callback fired on pref updates")
	}
}

func TestUIPrefsApplyToThemeAndQuietExtensions(t *testing.T) {
	t.Cleanup(func() {
		theme.SetDark(false)
		theme.SetOpaqueWindow(false)
		theme.SetUIFontScale("")
	})

	p := state.DefaultUIPrefs()
	p.ThemeMode = state.ThemeDark
	p.OpaqueWindow = true
	p.UIFontScale = "SMALL"
	p.PageWidth = "WIDE"
	p = p.Normalize()

	if p.UIFontScale != state.UIFontScaleSmall {
		t.Fatalf("UIFontScale = %q, want %q", p.UIFontScale, state.UIFontScaleSmall)
	}
	if p.PageWidth != state.PageWidthWide || p.EffectivePaperWidth() != state.WidthWide {
		t.Fatalf("PageWidth = %q EffectivePaperWidth = %d", p.PageWidth, p.EffectivePaperWidth())
	}

	if !p.ApplyToTheme(nil) {
		t.Fatal("expected ApplyToTheme to resolve dark=true")
	}
	if !theme.Dark() || !theme.OpaqueWindow() || theme.UIFont() != 12 {
		t.Fatalf("theme state mismatch: dark=%v opaque=%v font=%.1f", theme.Dark(), theme.OpaqueWindow(), theme.UIFont())
	}

	p.ThemeMode = state.ThemeLight
	p.OpaqueWindow = false
	p.UIFontScale = state.UIFontScaleLarge
	p.PageWidth = state.PageWidthFull
	if p.ApplyToTheme(nil) {
		t.Fatal("expected ApplyToTheme to resolve dark=false")
	}
	if theme.Dark() || theme.OpaqueWindow() || theme.UIFont() != 15 {
		t.Fatalf("theme state mismatch after light/large: dark=%v opaque=%v font=%.1f", theme.Dark(), theme.OpaqueWindow(), theme.UIFont())
	}
	if p.EffectivePaperWidth() != 0 {
		t.Fatalf("full PageWidth EffectivePaperWidth = %d, want 0", p.EffectivePaperWidth())
	}

	p.UIFontScale = state.UIFontScaleDefault
	p.ApplyToTheme(nil)
	if theme.UIFont() != 13 {
		t.Fatalf("default UIFontScale expected 13pt, got %.1f", theme.UIFont())
	}
}

func TestNavHistoryDedupTruncateAndSkipDeleted(t *testing.T) {
	deleted := map[string]bool{}
	isValid := func(target state.NavTarget) bool {
		if target.Kind == state.NavNote && deleted[target.ID] {
			return false
		}
		return true
	}

	h := state.NewNavHistory(state.NavTarget{Kind: state.NavHome}, isValid)
	if h.CanBack() || h.CanForward() {
		t.Fatal("initial history should not be able to go back or forward")
	}

	// Consecutive duplicate push is ignored
	h.Push(state.NavTarget{Kind: state.NavHome})
	if h.Len() != 1 {
		t.Fatalf("expected deduped length 1, got %d", h.Len())
	}

	h.Push(state.NavTarget{Kind: state.NavNote, ID: "n1"})
	h.Push(state.NavTarget{Kind: state.NavNote, ID: "n2"})
	h.Push(state.NavTarget{Kind: state.NavNote, ID: "n3"})

	// Mark n2 deleted -> Back from n3 should skip n2 and land on n1!
	deleted["n2"] = true
	if !h.CanBack() {
		t.Fatal("expected CanBack=true")
	}
	got, ok := h.Back()
	if !ok || got != (state.NavTarget{Kind: state.NavNote, ID: "n1"}) {
		t.Fatalf("Back skipped deleted expected n1, got %+v ok=%v", got, ok)
	}

	// Forward from n1 should skip deleted n2 and land on n3!
	if !h.CanForward() {
		t.Fatal("expected CanForward=true")
	}
	got, ok = h.Forward()
	if !ok || got != (state.NavTarget{Kind: state.NavNote, ID: "n3"}) {
		t.Fatalf("Forward skipped deleted expected n3, got %+v ok=%v", got, ok)
	}

	// Back to n1 then push a new target -> forward history (n2, n3) is truncated
	_, _ = h.Back()
	h.Push(state.NavTarget{Kind: state.NavWhiteboards})
	if h.CanForward() {
		t.Fatal("expected forward history truncated after Push")
	}
	if h.Current() != (state.NavTarget{Kind: state.NavWhiteboards}) {
		t.Fatalf("unexpected current target: %+v", h.Current())
	}
}

func TestAppStateLiveBrokerSyncAndBlobBitmapCache(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupTestStack(t)

	var invalidations atomic.Int32
	app := state.New(state.Deps{
		DataDir:      dataDir,
		NoteOps:      ops,
		BlobService:  blobSvc,
		Broker:       broker,
		Settings:     settings,
		OnInvalidate: func() { invalidations.Add(1) },
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	app.Start(ctx)
	defer app.Close()

	// Create folder, note, and whiteboard through noteops -> broker should auto-refresh AppState!
	folder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Architecture"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Native GPUI Plan",
		Content:  "Zero WebView #native",
		FolderID: &folder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	wb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Canvas 1"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}

	// Wait for broker-triggered async refresh to materialize all items
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := app.Snapshot()
		if len(snap.Notes) == 1 && len(snap.Folders) == 1 && len(snap.Whiteboards) == 1 && len(snap.Tags) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	snap := app.Snapshot()
	if len(snap.Notes) != 1 || snap.Notes[0].ID != note.ID {
		t.Fatalf("expected 1 active note in snapshot, got %+v", snap.Notes)
	}
	if len(snap.Folders) != 1 || snap.Folders[0].ID != folder.ID {
		t.Fatalf("expected 1 active folder in snapshot, got %+v", snap.Folders)
	}
	if len(snap.Whiteboards) != 1 || snap.Whiteboards[0].ID != wb.ID {
		t.Fatalf("expected 1 active whiteboard in snapshot, got %+v", snap.Whiteboards)
	}
	if len(snap.Templates) != 0 {
		t.Fatalf("expected 0 legacy global templates in fresh snapshot, got %d", len(snap.Templates))
	}
	// Create a Collection + Collection Template and verify AppState live sync exposes it reactively.
	col, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Sprint Board"})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	colTpl, err := ops.CreateCollectionTemplate(ctx, col.ID, noteops.CreateCollectionTemplateInput{
		Name:      "Sprint Task",
		IsDefault: true,
	})
	if err != nil {
		t.Fatalf("CreateCollectionTemplate: %v", err)
	}
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh after template create: %v", err)
	}
	if _, ok := app.FindTemplate(colTpl.ID); !ok {
		t.Fatalf("FindTemplate(%s) expected true", colTpl.ID)
	}
	if colTpls := app.CollectionTemplates(col.ID); len(colTpls) != 1 || colTpls[0].ID != colTpl.ID {
		t.Fatalf("expected 1 Collection template for %s, got %+v", col.ID, colTpls)
	}
	if defTpl, ok := app.DefaultCollectionTemplate(col.ID); !ok || defTpl.ID != colTpl.ID {
		t.Fatalf("expected DefaultCollectionTemplate(%s) == %s, got %+v ok=%v", col.ID, colTpl.ID, defTpl, ok)
	}

	// Navigate to note, then soft-delete it -> DeletedNotes populates & NavHistory skips it!
	app.Navigate(state.NavTarget{Kind: state.NavNote, ID: note.ID})
	app.Navigate(state.NavTarget{Kind: state.NavWhiteboard, ID: wb.ID})
	if _, err := ops.DeleteNote(ctx, note.ID, false); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	snap = app.Snapshot()
	if len(snap.Notes) != 0 || len(snap.DeletedNotes) != 1 || app.TrashCount() != 1 {
		t.Fatalf("expected 0 active / 1 deleted note, got active=%d deleted=%d trash=%d", len(snap.Notes), len(snap.DeletedNotes), app.TrashCount())
	}
	backTarget, ok := app.NavigateBack()
	if !ok || backTarget.Kind != state.NavHome {
		t.Fatalf("expected NavigateBack to skip deleted note and return home, got %+v ok=%v", backTarget, ok)
	}

	// Async CAS image bitmap cache test
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	img.Set(0, 0, color.RGBA{R: 47, G: 111, B: 237, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	up, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(buf.Bytes()), nil, nil)
	if err != nil {
		t.Fatalf("blobSvc.Upload: %v", err)
	}

	// First call returns nil and starts background decode
	if bmp := app.GetBlobBitmap(up.SHA256, 60); bmp != nil {
		t.Fatal("expected initial GetBlobBitmap miss to return nil while decoding")
	}
	// Poll until async decode finishes and populates cache
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if bmp := app.GetBlobBitmap(up.SHA256, 60); bmp != nil {
			w, h := bmp.Size()
			if w != 60 || h != 40 {
				t.Fatalf("expected scaled 60x40 bitmap, got %dx%d", w, h)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for async GetBlobBitmap decode")
}

func TestBuildUnifiedDocsFilterSortAndFolderItemCount(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	i64Ptr := func(v int64) *int64 { return &v }

	snap := state.WorkspaceSnapshot{
		Folders: []noteops.FolderInfo{
			{ID: "f-work", Name: "工作", Path: "工作"},
			{ID: "f-arch", ParentID: strPtr("f-work"), Name: "架构", Path: "工作/架构"},
			{ID: "f-del", ParentID: strPtr("f-work"), Name: "已删子目录", Path: "工作/已删子目录", DeletedAt: i64Ptr(100)},
		},
		Notes: []noteops.NoteSummary{
			{ID: "n-root", Title: "Beta 笔记", Excerpt: "根级内容", Tags: []string{"Go", "Design"}, CreatedAt: 100, UpdatedAt: 300},
			{ID: "n-work", Title: "Alpha 笔记", FolderID: strPtr("f-work"), FolderPath: "工作", Pinned: true, Tags: []string{"go"}, CreatedAt: 200, UpdatedAt: 200},
			{ID: "n-db", Title: "数据库行", DatabaseID: strPtr("db-1"), CreatedAt: 500, UpdatedAt: 500},
			{ID: "n-del", Title: "已删笔记", FolderID: strPtr("f-work"), DeletedAt: i64Ptr(400)},
		},
		Whiteboards: []model.WhiteboardSummary{
			{ID: "w-root", Title: "Gamma 白板", ElementCount: 4, CreatedAt: 300, UpdatedAt: 400},
			{ID: "w-work", Title: "Delta 白板", FolderID: strPtr("f-work"), Pinned: true, ElementCount: 7, AttachedNoteIDs: []string{"n-work"}, CreatedAt: 150, UpdatedAt: 500},
			{ID: "w-embed", Title: "内嵌草图", FolderID: strPtr("f-work"), IsEmbedded: true, CreatedAt: 600, UpdatedAt: 600},
			{ID: "w-del", Title: "已删白板", FolderID: strPtr("f-work"), DeletedAt: i64Ptr(700)},
		},
		DeletedNotes: []noteops.NoteSummary{
			{ID: "n-del", Title: "已删笔记", DeletedAt: i64Ptr(400)},
		},
		DeletedWhiteboards: []model.WhiteboardSummary{
			{ID: "w-del", Title: "已删白板", ElementCount: 2, DeletedAt: i64Ptr(700)},
		},
	}

	// 1. BuildUnifiedDocs: only active non-DB notes + active standalone whiteboards
	docs := state.BuildUnifiedDocs(snap)
	if len(docs) != 4 {
		t.Fatalf("BuildUnifiedDocs len = %d, want 4 (%+v)", len(docs), docs)
	}
	var foundWB state.DocItem
	for _, d := range docs {
		if d.ID == "n-db" || d.ID == "n-del" || d.ID == "w-embed" || d.ID == "w-del" {
			t.Fatalf("unexpected excluded item in BuildUnifiedDocs: %+v", d)
		}
		if d.ID == "w-work" {
			foundWB = d
		}
	}
	if foundWB.Kind != state.DocKindWhiteboard || foundWB.FolderPath != "工作" || foundWB.ElementCount != 7 {
		t.Fatalf("expected resolved whiteboard DocItem, got %+v", foundWB)
	}

	// 2. FolderItemCount: direct active subfolders + active non-DB notes + active standalone whiteboards + visible Collections
	if got := state.FolderItemCount(snap, "f-work"); got != 3 {
		t.Fatalf("FolderItemCount(f-work) = %d, want 3", got)
	}
	if got := state.FolderItemCount(snap, "f-arch"); got != 0 {
		t.Fatalf("FolderItemCount(f-arch) = %d, want 0", got)
	}
	if got := state.FolderItemCount(snap, ""); got != 3 {
		t.Fatalf("FolderItemCount(root) = %d, want 3", got)
	}
	delColTS := int64(9999)
	snapWithCols := snap
	snapWithCols.Databases = []model.Database{
		{ID: "col-work", Name: "Roadmap", FolderID: strPtr("f-work")},
		{ID: "col-root", Name: "Reading List"},
		{ID: model.DefaultDatabaseID, Name: ""},
		{ID: "col-del", Name: "Old", FolderID: strPtr("f-work"), DeletedAt: &delColTS},
	}
	if got := state.FolderItemCount(snapWithCols, "f-work"); got != 4 {
		t.Fatalf("FolderItemCount(f-work with visible collection) = %d, want 4", got)
	}
	if got := state.FolderItemCount(snapWithCols, ""); got != 4 {
		t.Fatalf("FolderItemCount(root with visible collection) = %d, want 4", got)
	}

	// 3. FilterUnifiedDocs: FolderID, RootOnly, FavoritesOnly, Tag, Query
	inWork := state.FilterUnifiedDocs(docs, state.DocFilterOptions{FolderID: "f-work"})
	if len(inWork) != 2 {
		t.Fatalf("Filter(FolderID=f-work) len = %d, want 2", len(inWork))
	}
	atRoot := state.FilterUnifiedDocs(docs, state.DocFilterOptions{RootOnly: true})
	if len(atRoot) != 2 {
		t.Fatalf("Filter(RootOnly) len = %d, want 2", len(atRoot))
	}
	favs := state.FilterUnifiedDocs(docs, state.DocFilterOptions{FavoritesOnly: true})
	if len(favs) != 2 {
		t.Fatalf("Filter(FavoritesOnly) len = %d, want 2 (1 note + 1 whiteboard)", len(favs))
	}
	byTag := state.FilterUnifiedDocs(docs, state.DocFilterOptions{Tag: "GO"})
	if len(byTag) != 2 {
		t.Fatalf("Filter(Tag=GO) len = %d, want 2", len(byTag))
	}
	byQueryWB := state.FilterUnifiedDocs(docs, state.DocFilterOptions{Query: "白板"})
	if len(byQueryWB) != 2 {
		t.Fatalf("Filter(Query=白板) len = %d, want 2", len(byQueryWB))
	}
	byQueryDesign := state.FilterUnifiedDocs(docs, state.DocFilterOptions{Query: "design"})
	if len(byQueryDesign) != 1 || byQueryDesign[0].ID != "n-root" {
		t.Fatalf("Filter(Query=design) = %+v, want only n-root", byQueryDesign)
	}

	// 4. SortUnifiedDocs: updated / created / title / manual
	byUpdated := append([]state.DocItem(nil), docs...)
	state.SortUnifiedDocs(byUpdated, state.SortModeUpdated, nil)
	wantUpdated := []string{"w-work", "n-work", "w-root", "n-root"}
	for i, id := range wantUpdated {
		if byUpdated[i].ID != id {
			t.Fatalf("Sort(updated)[%d] = %s, want %s (full: %+v)", i, byUpdated[i].ID, id, byUpdated)
		}
	}

	byCreated := append([]state.DocItem(nil), docs...)
	state.SortUnifiedDocs(byCreated, state.SortModeCreated, nil)
	wantCreated := []string{"n-work", "w-work", "w-root", "n-root"}
	for i, id := range wantCreated {
		if byCreated[i].ID != id {
			t.Fatalf("Sort(created)[%d] = %s, want %s", i, byCreated[i].ID, id)
		}
	}

	byTitle := append([]state.DocItem(nil), docs...)
	state.SortUnifiedDocs(byTitle, state.SortModeTitle, nil)
	wantTitle := []string{"n-work", "w-work", "n-root", "w-root"}
	for i, id := range wantTitle {
		if byTitle[i].ID != id {
			t.Fatalf("Sort(title)[%d] = %s, want %s", i, byTitle[i].ID, id)
		}
	}

	byManual := append([]state.DocItem(nil), docs...)
	manualOrder := []string{"wb:w-root", "note:n-root", "wb:w-work"}
	state.SortUnifiedDocs(byManual, state.SortModeManual, manualOrder)
	wantManual := []string{"w-root", "n-root", "w-work", "n-work"}
	for i, id := range wantManual {
		if byManual[i].ID != id {
			t.Fatalf("Sort(manual)[%d] = %s, want %s", i, byManual[i].ID, id)
		}
	}

	// 5. BuildDeletedUnifiedDocs sorts by DeletedAt descending
	deleted := state.BuildDeletedUnifiedDocs(snap)
	if len(deleted) != 2 || deleted[0].ID != "w-del" || deleted[1].ID != "n-del" {
		t.Fatalf("BuildDeletedUnifiedDocs = %+v, want [w-del, n-del]", deleted)
	}
}

func TestQuietUIPrefsBackwardCompatAndPersistence(t *testing.T) {
	dataDir := t.TempDir()

	// 1. Legacy ui_prefs.json without Quiet.md fields -> safe zero-break defaults + PageWidth inferred from paper_width=1120
	legacyJSON := `{"theme_mode":"dark","typography":"craft","paper_width":1120,"sidebar_width":260,"sidebar_collapsed":false,"recent_note_ids":["n1"]}`
	if err := os.WriteFile(state.UIPrefsPath(dataDir), []byte(legacyJSON), 0o644); err != nil {
		t.Fatalf("write legacy prefs: %v", err)
	}
	loaded := state.LoadUIPrefs(dataDir)
	if loaded.ThemeMode != state.ThemeDark || loaded.Typography != state.TypographyCraft || loaded.PaperWidth != state.WidthWide {
		t.Fatalf("legacy fields not preserved: %+v", loaded)
	}
	if loaded.Language != "zh-CN" ||
		loaded.StartupOpen != "home" ||
		!loaded.BackspaceToTitle ||
		loaded.QuickCreateDefault != "last" ||
		loaded.LastCreatedKind != "note" ||
		loaded.HomeViewMode != "grid" ||
		loaded.HomeSortMode != "updated" ||
		len(loaded.ManualOrder) != 0 ||
		loaded.OnboardingCompleted ||
		loaded.OpaqueWindow ||
		loaded.UIFontScale != state.UIFontScaleDefault ||
		loaded.PageWidth != state.PageWidthWide {
		t.Fatalf("unexpected Quiet.md defaults on legacy load: %+v", loaded)
	}

	// 2. Persist all new fields including explicit BackspaceToTitle=false, OpaqueWindow, UIFontScale, PageWidth & ManualOrder dedup
	app := state.New(state.Deps{
		DataDir: dataDir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer app.Close()

	if err := app.UpdatePrefs(func(p *state.UIPrefs) {
		p.Language = "en-US"
		p.StartupOpen = "last"
		p.BackspaceToTitle = false
		p.QuickCreateDefault = "last"
		p.LastCreatedKind = "whiteboard"
		p.HomeViewMode = "list"
		p.HomeSortMode = "manual"
		p.ManualOrder = []string{"folder:f1", "wb:w1", "note:n1", "wb:w1", " "}
		p.OnboardingCompleted = true
		p.OpaqueWindow = true
		p.UIFontScale = state.UIFontScaleSmall
		p.PageWidth = state.PageWidthFull
	}); err != nil {
		t.Fatalf("UpdatePrefs: %v", err)
	}

	got := app.Prefs()
	if got.EffectiveQuickCreateKind() != state.DocKindWhiteboard {
		t.Fatalf("expected EffectiveQuickCreateKind=whiteboard, got %q", got.EffectiveQuickCreateKind())
	}
	// Mutating cloned slice must not corrupt internal state
	got.ManualOrder[0] = "mutated"

	reloaded := state.LoadUIPrefs(dataDir)
	if reloaded.Language != "en-US" ||
		reloaded.StartupOpen != "last" ||
		reloaded.BackspaceToTitle ||
		reloaded.QuickCreateDefault != "last" ||
		reloaded.LastCreatedKind != "whiteboard" ||
		reloaded.HomeViewMode != "list" ||
		reloaded.HomeSortMode != "manual" ||
		!reloaded.OnboardingCompleted ||
		!reloaded.OpaqueWindow ||
		reloaded.UIFontScale != state.UIFontScaleSmall ||
		reloaded.PageWidth != state.PageWidthFull {
		t.Fatalf("reloaded Quiet.md prefs mismatch: %+v", reloaded)
	}
	wantOrder := []string{"folder:f1", "wb:w1", "note:n1"}
	if len(reloaded.ManualOrder) != len(wantOrder) {
		t.Fatalf("ManualOrder = %v, want %v", reloaded.ManualOrder, wantOrder)
	}
	for i, w := range wantOrder {
		if reloaded.ManualOrder[i] != w {
			t.Fatalf("ManualOrder[%d] = %q, want %q", i, reloaded.ManualOrder[i], w)
		}
	}
}

func TestWhiteboardNavHistoryAndRecentDocs(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupTestStack(t)

	app := state.New(state.Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer app.Close()

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "文档 A"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	wb, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "白板 B"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	app.Navigate(state.NavTarget{Kind: state.NavNote, ID: note.ID})
	app.Navigate(state.NavTarget{Kind: state.NavWhiteboard, ID: wb.ID})

	recent := state.ResolveRecentDocs(app.Snapshot(), app.Prefs().RecentNoteIDs)
	if len(recent) != 2 || recent[0].Kind != state.DocKindWhiteboard || recent[0].ID != wb.ID || recent[1].ID != note.ID {
		t.Fatalf("ResolveRecentDocs = %+v, want [wb:%s, note:%s]", recent, wb.ID, note.ID)
	}

	// Back to note, then soft-delete whiteboard -> Forward must skip deleted whiteboard!
	prev, ok := app.NavigateBack()
	if !ok || prev.Kind != state.NavNote || prev.ID != note.ID {
		t.Fatalf("NavigateBack = %+v ok=%v, want note %s", prev, ok, note.ID)
	}
	if _, err := ops.DeleteWhiteboard(ctx, wb.ID, false); err != nil {
		t.Fatalf("DeleteWhiteboard: %v", err)
	}
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh after wb delete: %v", err)
	}
	if app.History().CanForward() {
		t.Fatal("expected NavHistory to skip soft-deleted whiteboard on CanForward")
	}
}

func TestDeletedDatabasesSnapshotRestorePurgeAndEmptyTrash(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupTestStack(t)

	app := state.New(state.Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer app.Close()

	col1, err := ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Roadmap", Template: "tasks"})
	if err != nil {
		t.Fatalf("CreateDatabase col1: %v", err)
	}
	col2, err := ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Reading List"})
	if err != nil {
		t.Fatalf("CreateDatabase col2: %v", err)
	}
	col1ID := col1.ID
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Ship v2", DatabaseID: &col1ID}); err != nil {
		t.Fatalf("CreateNote in col1: %v", err)
	}
	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Standalone Note"})
	if err != nil {
		t.Fatalf("CreateNote standalone: %v", err)
	}

	// Soft-delete both collections and the standalone note.
	if _, err := ops.DeleteDatabaseByID(ctx, col1.ID, false); err != nil {
		t.Fatalf("DeleteDatabaseByID col1: %v", err)
	}
	if _, err := ops.DeleteCollection(ctx, col2.ID, false); err != nil {
		t.Fatalf("DeleteCollection col2: %v", err)
	}
	if _, err := ops.DeleteNote(ctx, note.ID, false); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	snap := app.Snapshot()
	if len(snap.Databases) != 0 {
		t.Fatalf("expected 0 active Databases, got %d", len(snap.Databases))
	}
	if len(snap.DeletedDatabases) != 2 {
		t.Fatalf("expected 2 DeletedDatabases, got %d (%+v)", len(snap.DeletedDatabases), snap.DeletedDatabases)
	}
	if snap.TrashCount() != 3 || app.TrashCount() != 3 {
		t.Fatalf("expected TrashCount=3 (2 collections + 1 note), got snap=%d app=%d", snap.TrashCount(), app.TrashCount())
	}

	// Restore col1 -> moves back into Databases and decrements TrashCount.
	if err := app.RestoreDatabase(ctx, col1.ID); err != nil {
		t.Fatalf("RestoreDatabase col1: %v", err)
	}
	snap = app.Snapshot()
	if len(snap.Databases) != 1 || snap.Databases[0].ID != col1.ID {
		t.Fatalf("expected col1 restored into active Databases, got %+v", snap.Databases)
	}
	if len(snap.DeletedDatabases) != 1 || snap.DeletedDatabases[0].ID != col2.ID {
		t.Fatalf("expected only col2 left in DeletedDatabases, got %+v", snap.DeletedDatabases)
	}

	// Permanently purge col2.
	if err := app.PurgeDatabase(ctx, col2.ID); err != nil {
		t.Fatalf("PurgeDatabase col2: %v", err)
	}
	snap = app.Snapshot()
	if len(snap.DeletedDatabases) != 0 || snap.TrashCount() != 1 {
		t.Fatalf("expected col2 purged and TrashCount=1, got deletedDBs=%d trash=%d", len(snap.DeletedDatabases), snap.TrashCount())
	}

	// Soft-delete col1 again, then EmptyTrash purges both col1 and the deleted note.
	if _, err := ops.DeleteDatabaseByID(ctx, col1.ID, false); err != nil {
		t.Fatalf("DeleteDatabaseByID col1 again: %v", err)
	}
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if app.TrashCount() != 2 {
		t.Fatalf("expected TrashCount=2 before EmptyTrash, got %d", app.TrashCount())
	}
	if err := app.EmptyTrash(ctx); err != nil {
		t.Fatalf("EmptyTrash: %v", err)
	}
	snap = app.Snapshot()
	if snap.TrashCount() != 0 || len(snap.DeletedDatabases) != 0 || len(snap.DeletedNotes) != 0 {
		t.Fatalf("expected Trash completely empty after EmptyTrash, got trash=%d dbs=%d notes=%d",
			snap.TrashCount(), len(snap.DeletedDatabases), len(snap.DeletedNotes))
	}
}

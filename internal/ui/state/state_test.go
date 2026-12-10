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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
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
		!def.SidebarCollapsed ||
		!def.SidebarHoverDefaultV1 ||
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
		p.SidebarCollapsed = false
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

	// Verify FlushPrefs persists coalesced updates to disk and reloads identically.
	if err := app.FlushPrefs(); err != nil {
		t.Fatalf("FlushPrefs: %v", err)
	}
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
		reloaded.SidebarCollapsed ||
		!reloaded.SidebarHoverDefaultV1 ||
		len(reloaded.RecentNoteIDs) != state.MaxRecentNotes ||
		reloaded.RecentNoteIDs[0] != "note-5" {
		t.Fatalf("reloaded prefs mismatch: %+v", reloaded)
	}
	if invalidations.Load() == 0 {
		t.Fatal("expected Invalidate callback fired on pref updates")
	}
}

func TestUIPrefsApplyToThemeAndExtensions(t *testing.T) {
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

func TestNativeUIPrefsBackwardCompatAndPersistence(t *testing.T) {
	dataDir := t.TempDir()

	// 1. Legacy ui_prefs.json without Mote fields -> safe zero-break defaults + PageWidth inferred from paper_width=1120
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
		!loaded.SidebarCollapsed ||
		!loaded.SidebarHoverDefaultV1 ||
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
		t.Fatalf("unexpected Mote defaults on legacy load: %+v", loaded)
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
	// Mutating returned slice must not corrupt pending/persisted snapshot
	got.ManualOrder[0] = "mutated"

	if err := app.FlushPrefs(); err != nil {
		t.Fatalf("FlushPrefs: %v", err)
	}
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
		t.Fatalf("reloaded Mote prefs mismatch: %+v", reloaded)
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

func TestUpdatePrefsAsyncDebounceCloseAndRebindFlush(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// 1. Rapid non-milestone UpdatePrefs calls stay async (not blocking synchronously) and coalesce via debounce timer.
	dir1 := t.TempDir()
	app1 := state.New(state.Deps{DataDir: dir1, Logger: logger})
	defer app1.Close()

	for i := 0; i < 20; i++ {
		w := float32(200 + i)
		if err := app1.UpdatePrefs(func(p *state.UIPrefs) {
			p.SidebarWidth = w
		}); err != nil {
			t.Fatalf("UpdatePrefs(%d): %v", i, err)
		}
	}
	if got := app1.Prefs().SidebarWidth; got != 219 {
		t.Fatalf("in-memory SidebarWidth = %.0f, want 219", got)
	}
	if _, err := os.Stat(state.UIPrefsPath(dir1)); !os.IsNotExist(err) {
		t.Fatalf("expected debounced UpdatePrefs to defer disk write, stat err=%v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if disk := state.LoadUIPrefs(dir1); disk.SidebarWidth == 219 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if disk := state.LoadUIPrefs(dir1); disk.SidebarWidth != 219 {
		t.Fatalf("debounced disk SidebarWidth = %.0f, want 219", disk.SidebarWidth)
	}

	// 2. Close() synchronously flushes pending debounced prefs before returning.
	dir2 := t.TempDir()
	app2 := state.New(state.Deps{DataDir: dir2, Logger: logger})
	_ = app2.UpdatePrefs(func(p *state.UIPrefs) {
		p.ThemeMode = state.ThemeDark
		p.SidebarCollapsed = true
	})
	app2.Close()
	if disk := state.LoadUIPrefs(dir2); disk.ThemeMode != state.ThemeDark || !disk.SidebarCollapsed {
		t.Fatalf("expected Close() to flush pending prefs, got %+v", disk)
	}

	// 3. Rebind() flushes pending prefs to the outgoing workspace before reading nextDir.
	dirA := t.TempDir()
	dirB := t.TempDir()
	app3 := state.New(state.Deps{DataDir: dirA, Logger: logger})
	defer app3.Close()
	_ = app3.UpdatePrefs(func(p *state.UIPrefs) {
		p.Language = "en-US"
		p.SidebarWidth = 310
	})
	if err := app3.Rebind(state.Deps{DataDir: dirB, Logger: logger}); err != nil {
		t.Fatalf("Rebind: %v", err)
	}
	if diskA := state.LoadUIPrefs(dirA); diskA.Language != "en-US" || diskA.SidebarWidth != 310 {
		t.Fatalf("expected Rebind to flush outgoing dirA prefs, got %+v", diskA)
	}
	if app3.Prefs().SidebarWidth != state.DefaultSidebarWidth {
		t.Fatalf("expected Rebind to load fresh dirB defaults, got %.0f", app3.Prefs().SidebarWidth)
	}

	// 4. Concurrent UpdatePrefs + FlushPrefs never lets an older write clobber the final in-memory value.
	dir4 := t.TempDir()
	app4 := state.New(state.Deps{DataDir: dir4, Logger: logger})
	defer app4.Close()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				noteID := fmt.Sprintf("g%d-n%d", id, j)
				_ = app4.RecordRecentNote(noteID)
				if j%7 == 0 {
					_ = app4.FlushPrefs()
				}
			}
		}(g)
	}
	wg.Wait()
	if err := app4.FlushPrefs(); err != nil {
		t.Fatalf("final FlushPrefs: %v", err)
	}
	want := app4.Prefs()
	gotDisk := state.LoadUIPrefs(dir4)
	if !reflect.DeepEqual(gotDisk.RecentNoteIDs, want.RecentNoteIDs) {
		t.Fatalf("disk RecentNoteIDs = %v, want %v", gotDisk.RecentNoteIDs, want.RecentNoteIDs)
	}
}

func TestRefreshVisibleTagsMatchesNoteOpsWithHiddenItems(t *testing.T) {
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

	// Visible notes (explicit Tags populate SysPropTagsID)
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Visible 1",
		Content: "Body",
		Tags:    []string{"shared", "alpha"},
	}); err != nil {
		t.Fatalf("CreateNote visible 1: %v", err)
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Visible 2",
		Content: "Body",
		Tags:    []string{"alpha", "beta"},
	}); err != nil {
		t.Fatalf("CreateNote visible 2: %v", err)
	}

	// Fast path check: zero hidden notes
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh (no hidden): %v", err)
	}
	wantNoHidden, err := ops.ListTagsWithVisibility(ctx, noteops.VisibilityExcludeHidden)
	if err != nil {
		t.Fatalf("ListTagsWithVisibility (no hidden): %v", err)
	}
	if len(wantNoHidden) != 3 {
		t.Fatalf("expected 3 tags before hiding, got %+v", wantNoHidden)
	}
	if !reflect.DeepEqual(app.Snapshot().Tags, wantNoHidden) {
		t.Fatalf("tags (no hidden) = %+v, want %+v", app.Snapshot().Tags, wantNoHidden)
	}

	// Directly hidden note with shared + hidden-only tag
	hNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Hidden direct",
		Content: "Secret",
		Tags:    []string{"shared", "secret-only"},
	})
	if err != nil {
		t.Fatalf("CreateNote hidden direct: %v", err)
	}
	if _, err := ops.SetNoteHidden(ctx, hNote.ID, true); err != nil {
		t.Fatalf("SetNoteHidden: %v", err)
	}

	// Notes inside a hidden folder (would push "shared" above "alpha" if hidden counts were not subtracted)
	hFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Vault"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Hidden in folder 1",
		Content:  "Body",
		FolderID: &hFolder.ID,
		Tags:     []string{"shared", "folder-secret"},
	}); err != nil {
		t.Fatalf("CreateNote hidden folder 1: %v", err)
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Hidden in folder 2",
		Content:  "Body",
		FolderID: &hFolder.ID,
		Tags:     []string{"shared", "beta"},
	}); err != nil {
		t.Fatalf("CreateNote hidden folder 2: %v", err)
	}
	if _, err := ops.SetFolderHidden(ctx, hFolder.ID, true); err != nil {
		t.Fatalf("SetFolderHidden: %v", err)
	}

	// Soft-deleted hidden note (must not be double-subtracted!)
	delHidden, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Deleted in hidden folder",
		Content:  "Body",
		FolderID: &hFolder.ID,
		Tags:     []string{"alpha", "shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote delHidden: %v", err)
	}
	if _, err := ops.DeleteNote(ctx, delHidden.ID, false); err != nil {
		t.Fatalf("DeleteNote delHidden: %v", err)
	}

	// Hidden collection note
	hCol, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Private DB"})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Hidden DB row",
		Content:    "Body",
		DatabaseID: &hCol.ID,
		Tags:       []string{"beta", "db-secret"},
	}); err != nil {
		t.Fatalf("CreateNote hidden DB row: %v", err)
	}
	if _, err := ops.SetCollectionHidden(ctx, hCol.ID, true); err != nil {
		t.Fatalf("SetCollectionHidden: %v", err)
	}

	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh (with hidden): %v", err)
	}
	wantWithHidden, err := ops.ListTagsWithVisibility(ctx, noteops.VisibilityExcludeHidden)
	if err != nil {
		t.Fatalf("ListTagsWithVisibility (with hidden): %v", err)
	}
	gotWithHidden := app.Snapshot().Tags
	if len(gotWithHidden) != 3 {
		t.Fatalf("expected exactly 3 visible tags, got %+v", gotWithHidden)
	}
	if !reflect.DeepEqual(gotWithHidden, wantWithHidden) {
		t.Fatalf("tags (with hidden) = %+v, want %+v", gotWithHidden, wantWithHidden)
	}
	if gotWithHidden[0].Label != "alpha" || gotWithHidden[0].Count != 2 ||
		gotWithHidden[1].Label != "beta" || gotWithHidden[1].Count != 1 ||
		gotWithHidden[2].Label != "shared" || gotWithHidden[2].Count != 1 {
		t.Fatalf("unexpected visible tag order/counts after subtracting hidden notes: %+v", gotWithHidden)
	}
	for _, tg := range gotWithHidden {
		if tg.Label == "secret-only" || tg.Label == "folder-secret" || tg.Label == "db-secret" {
			t.Fatalf("hidden-only tag leaked into visible snapshot: %+v", tg)
		}
	}
}

func TestRefreshAsyncCoalescesBurstAndClosesImmediately(t *testing.T) {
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
	app.Start(ctx)
	defer app.Close()

	// Wait for initial async refresh triggered by Start().
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if app.SnapshotVersion() >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	baseVer := app.SnapshotVersion()
	if baseVer == 0 {
		t.Fatal("timed out waiting for initial Start() refresh")
	}

	// Burst 50 RefreshAsync calls inside a tight loop -> must collapse into ~1 refresh.
	for i := 0; i < 50; i++ {
		app.RefreshAsync()
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if app.SnapshotVersion() > baseVer {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	delta := app.SnapshotVersion() - baseVer
	if delta == 0 || delta > 2 {
		t.Fatalf("expected 50 rapid RefreshAsync signals to coalesce into 1-2 refreshes, got %d", delta)
	}

	// Trigger another RefreshAsync and immediately Close(); Close must not stall.
	app.RefreshAsync()
	start := time.Now()
	app.Close()
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("Close() during coalesce window took %v, expected immediate exit", elapsed)
	}
}

func TestBitmapCacheByteCapAndOversizedSingleEntry(t *testing.T) {
	makeBmp := func(w, h int) *ui.Bitmap {
		return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, w, h)))
	}

	// 1024-byte cap; each 10x10 RGBA bitmap is 400 bytes.
	bc := state.NewBitmapCacheWithLimits(nil, 128, 1024, nil)
	defer bc.Close()

	b1 := makeBmp(10, 10)
	b2 := makeBmp(10, 10)
	b3 := makeBmp(10, 10)
	bc.Put("aaa", 0, b1)
	bc.Put("bbb", 0, b2)
	if bc.Len() != 2 || bc.Bytes() != 800 {
		t.Fatalf("after 2 puts: len=%d bytes=%d, want 2 / 800", bc.Len(), bc.Bytes())
	}

	// Hot hit when already at front (bbb), then promote older entry (aaa).
	if got := bc.Get("bbb", 0); got != b2 {
		t.Fatal("expected cache hit for front entry bbb")
	}
	if got := bc.Get("aaa", 0); got != b1 {
		t.Fatal("expected cache hit for promoted entry aaa")
	}

	// Putting b3 (400B -> 1200B > 1024B) must evict LRU entry bbb while keeping aaa and b3.
	bc.Put("ccc", 0, b3)
	if bc.Len() != 2 || bc.Bytes() != 800 {
		t.Fatalf("after eviction: len=%d bytes=%d, want 2 / 800", bc.Len(), bc.Bytes())
	}
	if bc.Get("bbb", 0) != nil {
		t.Fatal("expected LRU entry bbb to be evicted by byte cap")
	}
	if bc.Get("aaa", 0) != b1 || bc.Get("ccc", 0) != b3 {
		t.Fatal("expected aaa and ccc to remain cached")
	}

	// Updating existing key with a larger bitmap (15x15 = 900B) evicts the other entry (900+400 > 1024).
	bBigUpdate := makeBmp(15, 15)
	bc.Put("ccc", 0, bBigUpdate)
	if bc.Len() != 1 || bc.Bytes() != 900 {
		t.Fatalf("after larger update: len=%d bytes=%d, want 1 / 900", bc.Len(), bc.Bytes())
	}
	if bc.Get("aaa", 0) != nil || bc.Get("ccc", 0) != bBigUpdate {
		t.Fatal("expected aaa evicted and updated ccc kept")
	}

	// Single oversized bitmap (32x32 = 4096B > 1024B) is still allowed when cache would otherwise be empty.
	bHuge := makeBmp(32, 32)
	bc.Put("huge", 0, bHuge)
	if bc.Len() != 1 || bc.Bytes() != 4096 {
		t.Fatalf("after oversized put: len=%d bytes=%d, want 1 / 4096", bc.Len(), bc.Bytes())
	}
	if bc.Get("huge", 0) != bHuge {
		t.Fatal("expected oversized single entry huge to stay cached")
	}

	bc.Clear()
	if bc.Len() != 0 || bc.Bytes() != 0 {
		t.Fatalf("after Clear: len=%d bytes=%d, want 0 / 0", bc.Len(), bc.Bytes())
	}
}

func TestExternalSSESyncRetainsCachedBitmaps(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupTestStack(t)

	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	up, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(buf.Bytes()), nil, nil)
	if err != nil {
		t.Fatalf("blobSvc.Upload: %v", err)
	}

	syncSent := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		<-syncSent
		_, _ = fmt.Fprint(w, "data: {\"entity\":\"workspace\",\"action\":\"sync\"}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	var sawSync atomic.Bool
	app := state.New(state.Deps{
		DataDir:        dataDir,
		NoteOps:        ops,
		BlobService:    blobSvc,
		Broker:         broker,
		Settings:       settings,
		ExternalSSEURL: srv.URL,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	unsub := app.SubscribeChanges(func(ev model.ChangeEvent) {
		if ev.Entity == "workspace" && ev.Action == "sync" {
			sawSync.Store(true)
		}
	})
	defer unsub()

	// Warm bitmap cache before SSE sync event arrives.
	_ = app.GetBlobBitmap(up.SHA256, 20)
	var cached *ui.Bitmap
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cached = app.GetBlobBitmap(up.SHA256, 20); cached != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cached == nil {
		t.Fatal("timed out warming bitmap cache")
	}

	app.Start(ctx)
	defer app.Close()
	close(syncSent)

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if sawSync.Load() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawSync.Load() {
		t.Fatal("timed out waiting for external SSE workspace sync event")
	}
	if got := app.GetBlobBitmap(up.SHA256, 20); got != cached {
		t.Fatal("expected external SSE workspace sync to retain immutable cached SHA-256 bitmap")
	}
}

func TestAppStateBitmapGenIncrementsBeforeInvalidate(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupTestStack(t)

	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	up, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(buf.Bytes()), nil, nil)
	if err != nil {
		t.Fatalf("blobSvc.Upload: %v", err)
	}

	var app *state.AppState
	var observedGen atomic.Uint64
	invCh := make(chan uint64, 4)
	app = state.New(state.Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer app.Close()

	if got := app.BitmapGen(); got != 0 {
		t.Fatalf("initial BitmapGen() = %d, want 0", got)
	}
	unsub := app.AddInvalidateListener(func() {
		g := app.BitmapGen()
		observedGen.Store(g)
		select {
		case invCh <- g:
		default:
		}
	})
	defer unsub()

	if bmp := app.GetBlobBitmap(up.SHA256, 16); bmp != nil {
		t.Fatal("expected initial cache miss")
	}
	select {
	case g := <-invCh:
		if g == 0 {
			t.Fatal("expected BitmapGen() incremented BEFORE OnInvalidate ran")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async bitmap decode invalidation")
	}
	if app.BitmapGen() != observedGen.Load() || app.BitmapGen() < 1 {
		t.Fatalf("unexpected BitmapGen()=%d observed=%d", app.BitmapGen(), observedGen.Load())
	}
}

func TestAppStateStartRefreshWindowWithBrokerEventsAndExternalSSE(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// 1. Clean Refresh() followed immediately by Start() with zero broker events skips redundant refresh.
	dataDir1, ops1, blob1, broker1, settings1 := setupTestStack(t)
	app1 := state.New(state.Deps{
		DataDir:     dataDir1,
		NoteOps:     ops1,
		BlobService: blob1,
		Broker:      broker1,
		Settings:    settings1,
		Logger:      logger,
	})
	if err := app1.Refresh(ctx); err != nil {
		t.Fatalf("app1.Refresh: %v", err)
	}
	v1 := app1.SnapshotVersion()
	app1.Start(ctx)
	defer app1.Close()
	time.Sleep(120 * time.Millisecond)
	if got := app1.SnapshotVersion(); got != v1 {
		t.Fatalf("expected Start() to skip redundant refresh when broker seq unchanged, ver=%d want %d", got, v1)
	}

	// 2. Mutation occurring BETWEEN synchronous Refresh() and Start() MUST trigger a catch-up refresh.
	dataDir2, ops2, blob2, broker2, settings2 := setupTestStack(t)
	app2 := state.New(state.Deps{
		DataDir:     dataDir2,
		NoteOps:     ops2,
		BlobService: blob2,
		Broker:      broker2,
		Settings:    settings2,
		Logger:      logger,
	})
	if err := app2.Refresh(ctx); err != nil {
		t.Fatalf("app2.Refresh: %v", err)
	}
	created, err := ops2.CreateNote(ctx, noteops.CreateNoteInput{Title: "During Startup Window"})
	if err != nil {
		t.Fatalf("CreateNote between Refresh and Start: %v", err)
	}
	app2.Start(ctx)
	defer app2.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := app2.FindNote(created.ID); ok {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, ok := app2.FindNote(created.ID); !ok {
		t.Fatal("Start() missed broker event published between synchronous Refresh() and Subscribe()")
	}

	// 3. When attaching to ExternalSSEURL, Start() MUST still kick off an initial catch-up refresh
	// even if the local broker sequence did not advance.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		<-r.Context().Done()
	}))
	defer srv.Close()

	dataDir3, ops3, blob3, broker3, settings3 := setupTestStack(t)
	app3 := state.New(state.Deps{
		DataDir:        dataDir3,
		NoteOps:        ops3,
		BlobService:    blob3,
		Broker:         broker3,
		Settings:       settings3,
		ExternalSSEURL: srv.URL,
		Logger:         logger,
	})
	if err := app3.Refresh(ctx); err != nil {
		t.Fatalf("app3.Refresh: %v", err)
	}
	v3 := app3.SnapshotVersion()
	app3.Start(ctx)
	defer app3.Close()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if app3.SnapshotVersion() > v3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if app3.SnapshotVersion() <= v3 {
		t.Fatalf("expected Start() with ExternalSSEURL to trigger initial catch-up refresh, ver=%d", app3.SnapshotVersion())
	}
}

func TestAppStateSetOnPrefsSaveError(t *testing.T) {
	// Point DataDir at a regular file so os.MkdirAll inside SaveUIPrefs fails on every OS.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	app := state.New(state.Deps{
		DataDir: blocker,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer app.Close()

	errCh := make(chan error, 4)
	app.SetOnPrefsSaveError(func(err error) {
		// Must run outside AppState locks so calling back into AppState never deadlocks.
		_ = app.Prefs()
		errCh <- err
	})

	if err := app.UpdatePrefs(func(p *state.UIPrefs) {
		p.SidebarWidth = 260
	}); err != nil {
		t.Fatalf("async UpdatePrefs returned immediate error: %v", err)
	}

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected non-nil error in SetOnPrefsSaveError callback")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async UIPrefs save error callback")
	}

	// Clearing callback stops subsequent notifications.
	app.SetOnPrefsSaveError(nil)
}

func TestAppStateAddRefreshListener(t *testing.T) {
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

	var gotVersions []uint64
	var selfUnsub func()
	selfUnsub = app.AddRefreshListener(func(snap state.WorkspaceSnapshot) {
		// Verify callback runs outside s.mu (re-entrant AppState calls must not deadlock).
		if cur := app.Snapshot().Version; cur < snap.Version {
			t.Errorf("Snapshot().Version=%d < delivered %d", cur, snap.Version)
		}
		_ = app.Prefs()
		gotVersions = append(gotVersions, snap.Version)
		if len(gotVersions) == 2 {
			selfUnsub()
		}
	})

	var persistentCalls atomic.Int32
	app.AddRefreshListener(func(snap state.WorkspaceSnapshot) {
		persistentCalls.Add(1)
	})

	// Nil listener is a safe no-op.
	app.AddRefreshListener(nil)()

	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh 1: %v", err)
	}
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh 2: %v", err)
	}
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh 3: %v", err)
	}
	if len(gotVersions) != 2 || gotVersions[0] != 1 || gotVersions[1] != 2 {
		t.Fatalf("gotVersions = %v, want [1 2] after self-unsubscribe", gotVersions)
	}
	if got := persistentCalls.Load(); got != 3 {
		t.Fatalf("persistentCalls = %d, want 3", got)
	}

	// Close() must clear registered refresh listeners.
	app.Close()
	if err := app.Refresh(ctx); err != nil {
		t.Fatalf("Refresh after Close: %v", err)
	}
	if got := persistentCalls.Load(); got != 3 {
		t.Fatalf("expected refresh listener cleared on Close, got %d calls", got)
	}

	// Also verify noteOps == nil Refresh path notifies listeners.
	nilApp := state.New(state.Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	defer nilApp.Close()
	var nilCalled atomic.Int32
	nilApp.AddRefreshListener(func(snap state.WorkspaceSnapshot) {
		if snap.Version > 0 {
			nilCalled.Add(1)
		}
	})
	if err := nilApp.Refresh(ctx); err != nil {
		t.Fatalf("nilApp.Refresh: %v", err)
	}
	if nilCalled.Load() != 1 {
		t.Fatalf("expected noteOps==nil Refresh to notify listener once, got %d", nilCalled.Load())
	}
}

func waitForWorkspacePref(t *testing.T, ops *noteops.Service, key string, wantValue string) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		prefs, err := ops.ListWorkspacePrefs(ctx)
		if err == nil {
			if p, ok := prefs[key]; ok && p.ValueJSON == wantValue {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	prefs, err := ops.ListWorkspacePrefs(ctx)
	t.Fatalf("timed out waiting for workspace_prefs[%q]=%s; got=%+v err=%v", key, wantValue, prefs[key], err)
}

func TestWorkspacePrefsBidirectionalSyncAllGroups(t *testing.T) {
	ctx := context.Background()
	dirA, ops, blobSvc, broker, settingsA := setupTestStack(t)
	dirB := t.TempDir()
	cfgB := config.Defaults()
	cfgB.DataDir = dirB
	if err := cfgB.Finalize(); err != nil {
		t.Fatalf("cfgB.Finalize: %v", err)
	}
	settingsB := config.NewDesktopSettingsStore(cfgB)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	stA := state.New(state.Deps{DataDir: dirA, NoteOps: ops, BlobService: blobSvc, Broker: broker, Settings: settingsA, Logger: logger})
	defer stA.Close()
	stB := state.New(state.Deps{DataDir: dirB, NoteOps: ops, BlobService: blobSvc, Broker: broker, Settings: settingsB, Logger: logger})
	defer stB.Close()

	if err := stA.Refresh(ctx); err != nil {
		t.Fatalf("stA initial Refresh: %v", err)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB initial Refresh: %v", err)
	}

	// Device A updates all 8 synced groups (including per-note width for note-1).
	if err := stA.UpdatePrefs(func(p *state.UIPrefs) {
		p.NotePageWidths = map[string]string{"note-1": state.PageWidthWide}
		p.ManualOrder = []string{"folder:f1", "note:note-1"}
		p.HomeNoteID = "note-1"
		p.HomeViewMode = state.HomeViewList
		p.HomeSortMode = state.SortModeTitle
		p.LastCodeLanguage = "typescript"
		p.ExpandedFolderIDs = []string{"f1", "f2"}
		p.RecentNoteIDs = []string{"note-1", "note-2"}
	}); err != nil {
		t.Fatalf("stA.UpdatePrefs: %v", err)
	}
	if err := stA.FlushPrefs(); err != nil {
		t.Fatalf("stA.FlushPrefs: %v", err)
	}

	// Device B concurrently sets a DIFFERENT note's page width (conflict-free per-note key).
	if err := stB.UpdatePrefs(func(p *state.UIPrefs) {
		p.NotePageWidths = map[string]string{"note-2": state.PageWidthFull}
	}); err != nil {
		t.Fatalf("stB.UpdatePrefs: %v", err)
	}
	if err := stB.FlushPrefs(); err != nil {
		t.Fatalf("stB.FlushPrefs: %v", err)
	}

	// Both devices refresh and converge with both note-1 and note-2 widths preserved.
	if err := stA.Refresh(ctx); err != nil {
		t.Fatalf("stA.Refresh: %v", err)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB.Refresh: %v", err)
	}

	gotA := stA.Prefs()
	gotB := stB.Prefs()
	wantWidths := map[string]string{"note-1": state.PageWidthWide, "note-2": state.PageWidthFull}
	if !reflect.DeepEqual(gotA.NotePageWidths, wantWidths) {
		t.Fatalf("stA.NotePageWidths = %v, want %v", gotA.NotePageWidths, wantWidths)
	}
	if !reflect.DeepEqual(gotB.NotePageWidths, wantWidths) {
		t.Fatalf("stB.NotePageWidths = %v, want %v", gotB.NotePageWidths, wantWidths)
	}
	if !reflect.DeepEqual(gotB.ManualOrder, []string{"folder:f1", "note:note-1"}) ||
		gotB.HomeNoteID != "note-1" ||
		gotB.HomeViewMode != state.HomeViewList ||
		gotB.HomeSortMode != state.SortModeTitle ||
		gotB.LastCodeLanguage != "typescript" ||
		!reflect.DeepEqual(gotB.ExpandedFolderIDs, []string{"f1", "f2"}) ||
		!reflect.DeepEqual(gotB.RecentNoteIDs, []string{"note-1", "note-2"}) {
		t.Fatalf("stB did not hydrate all synced prefs: %+v", gotB)
	}

	// WorkspaceSnapshot exposes synced WorkspacePrefs map.
	if snapPref, ok := stB.Snapshot().WorkspacePrefs[model.PrefKeyHomeViewMode]; !ok || snapPref.ValueJSON != `"list"` {
		t.Fatalf("expected Snapshot().WorkspacePrefs[home_view_mode]=\"list\", got %+v ok=%v", snapPref, ok)
	}

	// Mirror write persists remote prefs to dirB/ui_prefs.json without re-pushing to DB.
	seqBefore := broker.Seq()
	if err := stB.FlushPrefs(); err != nil {
		t.Fatalf("stB mirror FlushPrefs: %v", err)
	}
	if broker.Seq() != seqBefore {
		t.Fatalf("mirror FlushPrefs unexpectedly published broker event (seq %d -> %d)", seqBefore, broker.Seq())
	}
	diskB := state.LoadUIPrefs(dirB)
	if !reflect.DeepEqual(diskB.NotePageWidths, wantWidths) || diskB.HomeNoteID != "note-1" || diskB.LastCodeLanguage != "typescript" {
		t.Fatalf("dirB ui_prefs.json missing mirrored prefs: %+v", diskB)
	}

	// Update note-2 width & delete note-1 width + clear HomeNoteID on Device A -> propagates to Device B.
	if err := stA.UpdatePrefs(func(p *state.UIPrefs) {
		delete(p.NotePageWidths, "note-1")
		p.NotePageWidths["note-2"] = state.PageWidthStandard
		p.HomeNoteID = ""
		p.HomeViewMode = state.HomeViewGrid
	}); err != nil {
		t.Fatalf("stA delete width: %v", err)
	}
	if err := stA.FlushPrefs(); err != nil {
		t.Fatalf("stA.FlushPrefs after delete: %v", err)
	}
	dbPrefs, err := ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	if _, stillThere := dbPrefs[model.PrefKeyNotePageWidthPrefix+"note-1"]; stillThere {
		t.Fatalf("expected note_page_width:note-1 deleted from workspace_prefs, got %+v", dbPrefs)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB.Refresh after delete: %v", err)
	}
	gotB = stB.Prefs()
	if !reflect.DeepEqual(gotB.NotePageWidths, map[string]string{"note-2": state.PageWidthStandard}) {
		t.Fatalf("stB.NotePageWidths after delete/update = %v, want {note-2: standard}", gotB.NotePageWidths)
	}
	if gotB.HomeNoteID != "" || gotB.HomeViewMode != state.HomeViewGrid {
		t.Fatalf("expected stB HomeNoteID=\"\" HomeViewMode=\"grid\", got %q / %q", gotB.HomeNoteID, gotB.HomeViewMode)
	}

	// Corrupt / invalid remote values are safely ignored or normalized without breaking UI.
	if _, err := ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyNotePageWidthPrefix + "note-bad", ValueJSON: `"gigantic"`},
		{Key: model.PrefKeyManualOrder, ValueJSON: `{not-an-array`},
		{Key: model.PrefKeyLastCodeLanguage, ValueJSON: `"mermaid"`},
	}, nil); err != nil {
		t.Fatalf("ApplyWorkspacePrefChanges corrupt: %v", err)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB.Refresh corrupt: %v", err)
	}
	gotB = stB.Prefs()
	if _, ok := gotB.NotePageWidths["note-bad"]; ok {
		t.Fatalf("invalid note_page_width should be ignored, got %v", gotB.NotePageWidths)
	}
	if !reflect.DeepEqual(gotB.ManualOrder, []string{"folder:f1", "note:note-1"}) {
		t.Fatalf("corrupt manual_order should not wipe valid local value, got %v", gotB.ManualOrder)
	}
	if gotB.LastCodeLanguage != "" {
		t.Fatalf("mermaid language should normalize to empty string, got %q", gotB.LastCodeLanguage)
	}
}

func TestWorkspacePrefsDeviceLocalKeysNeverSynced(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupTestStack(t)
	st := state.New(state.Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer st.Close()
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	seqBefore := broker.Seq()
	if err := st.UpdatePrefs(func(p *state.UIPrefs) {
		p.ThemeMode = state.ThemeDark
		p.SurfaceMaterial = state.SurfaceMaterialGlass
		p.Typography = state.TypographyCraft
		p.SidebarWidth = 310
		p.SidebarCollapsed = true
		p.Language = "en-US"
		p.OpaqueWindow = true
		p.UIFontScale = state.UIFontScaleLarge
		p.PageWidth = state.PageWidthFull
		p.PaperWidth = state.WidthWide
		p.StartupOpen = state.StartupOpenLast
		p.BackspaceToTitle = false
		p.QuickCreateDefault = state.QuickCreateWhiteboard
		p.LastCreatedKind = state.QuickCreateWhiteboard
		p.CollectionDetailsOpen = true
		p.OnboardingCompleted = true
		p.DemoSeeded = true
	}); err != nil {
		t.Fatalf("UpdatePrefs local: %v", err)
	}
	if err := st.FlushPrefs(); err != nil {
		t.Fatalf("FlushPrefs: %v", err)
	}

	dbPrefs, err := ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	if len(dbPrefs) != 0 {
		t.Fatalf("expected 0 workspace_prefs rows for device-local updates, got %+v", dbPrefs)
	}
	if broker.Seq() != seqBefore {
		t.Fatalf("device-local UpdatePrefs should not publish broker events (seq %d -> %d)", seqBefore, broker.Seq())
	}
}

func TestWorkspacePrefsUpgradeSeedWithoutClobberingRemote(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupTestStack(t)

	// Pre-populate pre-upgrade local ui_prefs.json and desktop.json with non-default values.
	legacy := state.DefaultUIPrefs()
	legacy.ThemeMode = state.ThemeDark // device-local: must NOT be seeded
	legacy.HomeViewMode = state.HomeViewList
	legacy.HomeSortMode = state.SortModeTitle
	legacy.HomeNoteID = "legacy-home"
	legacy.LastCodeLanguage = "rust"
	legacy.ManualOrder = []string{"note:a", "note:b"}
	legacy.ExpandedFolderIDs = []string{"f-legacy"}
	legacy.RecentNoteIDs = []string{"note:a"}
	legacy.NotePageWidths = map[string]string{
		"n-conflict": state.PageWidthWide,
		"n-local":    state.PageWidthFull,
	}
	if err := state.SaveUIPrefs(dataDir, legacy); err != nil {
		t.Fatalf("SaveUIPrefs legacy: %v", err)
	}
	showTrue := true
	if _, err := settings.Update(config.DesktopSettingsPatch{ShowHiddenInSidebar: &showTrue}); err != nil {
		t.Fatalf("settings.Update legacy: %v", err)
	}

	// Pre-populate DB with existing remote values for two keys -> MUST NOT be clobbered by seed!
	if _, err := ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"grid"`},
		{Key: model.PrefKeyNotePageWidthPrefix + "n-conflict", ValueJSON: `"standard"`},
	}, nil); err != nil {
		t.Fatalf("seed remote prefs: %v", err)
	}

	st := state.New(state.Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer st.Close()

	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("first Refresh: %v", err)
	}

	// Remote keys must hydrate immediately and never be clobbered.
	got := st.Prefs()
	if got.HomeViewMode != state.HomeViewGrid {
		t.Fatalf("HomeViewMode = %q, want remote grid", got.HomeViewMode)
	}
	if got.NotePageWidths["n-conflict"] != state.PageWidthStandard {
		t.Fatalf("n-conflict width = %q, want remote standard", got.NotePageWidths["n-conflict"])
	}
	if got.ThemeMode != state.ThemeDark {
		t.Fatalf("local ThemeMode lost: got %q", got.ThemeMode)
	}

	// Missing non-default local keys must be seeded asynchronously.
	waitForWorkspacePref(t, ops, model.PrefKeyHomeSortMode, `"title"`)
	waitForWorkspacePref(t, ops, model.PrefKeyHomeNoteID, `"legacy-home"`)
	waitForWorkspacePref(t, ops, model.PrefKeyLastCodeLanguage, `"rust"`)
	waitForWorkspacePref(t, ops, model.PrefKeyManualOrder, `["note:a","note:b"]`)
	waitForWorkspacePref(t, ops, model.PrefKeyExpandedFolderIDs, `["f-legacy"]`)
	waitForWorkspacePref(t, ops, model.PrefKeyRecentNoteIDs, `["note:a"]`)
	waitForWorkspacePref(t, ops, model.PrefKeyNotePageWidthPrefix+"n-local", `"full"`)
	waitForWorkspacePref(t, ops, model.PrefKeyShowHiddenInSidebar, `true`)

	all, err := ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	if all[model.PrefKeyHomeViewMode].ValueJSON != `"grid"` {
		t.Fatalf("remote home_view_mode was clobbered: %+v", all[model.PrefKeyHomeViewMode])
	}
	if all[model.PrefKeyNotePageWidthPrefix+"n-conflict"].ValueJSON != `"standard"` {
		t.Fatalf("remote note_page_width:n-conflict was clobbered: %+v", all[model.PrefKeyNotePageWidthPrefix+"n-conflict"])
	}
	if len(all) != 10 {
		t.Fatalf("expected exactly 10 synced keys (2 remote + 8 seeded), got %d: %+v", len(all), all)
	}

	// Rebind into a second workspace resets one-time seed state cleanly.
	dir2, ops2, blob2, broker2, settings2 := setupTestStack(t)
	legacy2 := state.DefaultUIPrefs()
	legacy2.LastCodeLanguage = "python"
	if err := state.SaveUIPrefs(dir2, legacy2); err != nil {
		t.Fatalf("SaveUIPrefs ws2: %v", err)
	}
	if err := st.Rebind(state.Deps{
		DataDir:     dir2,
		NoteOps:     ops2,
		BlobService: blob2,
		Broker:      broker2,
		Settings:    settings2,
	}); err != nil {
		t.Fatalf("Rebind: %v", err)
	}
	waitForWorkspacePref(t, ops2, model.PrefKeyLastCodeLanguage, `"python"`)
}

func TestWorkspacePrefsPendingLocalNotClobberedByRefresh(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupTestStack(t)
	st := state.New(state.Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer st.Close()
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("initial Refresh: %v", err)
	}

	// Mutate synced prefs without flushing (must NOT hit SQLite synchronously).
	if err := st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeViewMode = state.HomeViewList
		p.NotePageWidths = map[string]string{"n-pending": state.PageWidthWide}
	}); err != nil {
		t.Fatalf("UpdatePrefs: %v", err)
	}
	dbBefore, err := ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs before flush: %v", err)
	}
	if len(dbBefore) != 0 {
		t.Fatalf("UpdatePrefs hit SQLite synchronously instead of debouncing: %+v", dbBefore)
	}

	// Remote changes arrive while local UpdatePrefs is still pending!
	if _, err := ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyHomeViewMode, ValueJSON: `"grid"`},
		{Key: model.PrefKeyLastCodeLanguage, ValueJSON: `"go"`},
	}, nil); err != nil {
		t.Fatalf("remote ApplyWorkspacePrefChanges: %v", err)
	}
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("concurrent Refresh: %v", err)
	}
	// Pending local edits must NOT be clobbered.
	if got := st.Prefs(); got.HomeViewMode != state.HomeViewList || got.NotePageWidths["n-pending"] != state.PageWidthWide {
		t.Fatalf("pending local prefs clobbered by Refresh: %+v", got)
	}

	// Flush pushes ONLY the locally edited keys without wiping remote last_code_language.
	if err := st.FlushPrefs(); err != nil {
		t.Fatalf("FlushPrefs: %v", err)
	}
	dbAfter, err := ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs after flush: %v", err)
	}
	if dbAfter[model.PrefKeyHomeViewMode].ValueJSON != `"list"` ||
		dbAfter[model.PrefKeyNotePageWidthPrefix+"n-pending"].ValueJSON != `"wide"` ||
		dbAfter[model.PrefKeyLastCodeLanguage].ValueJSON != `"go"` {
		t.Fatalf("unexpected DB state after flush: %+v", dbAfter)
	}

	// Subsequent Refresh merges remote last_code_language while preserving pushed local prefs.
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("post-flush Refresh: %v", err)
	}
	got := st.Prefs()
	if got.HomeViewMode != state.HomeViewList || got.NotePageWidths["n-pending"] != state.PageWidthWide || got.LastCodeLanguage != "go" {
		t.Fatalf("unexpected merged prefs after post-flush Refresh: %+v", got)
	}
}

func TestShowHiddenInSidebarBidirectionalSync(t *testing.T) {
	ctx := context.Background()
	dirA, ops, blobSvc, broker, settingsA := setupTestStack(t)
	dirB := t.TempDir()
	cfgB := config.Defaults()
	cfgB.DataDir = dirB
	if err := cfgB.Finalize(); err != nil {
		t.Fatalf("cfgB.Finalize: %v", err)
	}
	settingsB := config.NewDesktopSettingsStore(cfgB)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	stA := state.New(state.Deps{DataDir: dirA, NoteOps: ops, BlobService: blobSvc, Broker: broker, Settings: settingsA, Logger: logger})
	defer stA.Close()
	stB := state.New(state.Deps{DataDir: dirB, NoteOps: ops, BlobService: blobSvc, Broker: broker, Settings: settingsB, Logger: logger})
	defer stB.Close()

	if err := stA.Refresh(ctx); err != nil {
		t.Fatalf("stA Refresh: %v", err)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB Refresh: %v", err)
	}

	// Device A turns ShowHiddenInSidebar ON via UpdateDesktopSettings -> synced to workspace_prefs.
	showTrue := true
	if _, err := stA.UpdateDesktopSettings(ctx, config.DesktopSettingsPatch{ShowHiddenInSidebar: &showTrue}); err != nil {
		t.Fatalf("stA.UpdateDesktopSettings(true): %v", err)
	}
	prefs, err := ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	if got := prefs[model.PrefKeyShowHiddenInSidebar].ValueJSON; got != "true" {
		t.Fatalf("workspace_prefs[show_hidden_in_sidebar] = %q, want true", got)
	}

	// Device B refreshes -> reflects ShowHiddenInSidebar=true in snapshot and desktop.json.
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB Refresh(true): %v", err)
	}
	if !stB.Snapshot().DesktopSettings.ShowHiddenInSidebar || !settingsB.Get().ShowHiddenInSidebar {
		t.Fatalf("expected Device B ShowHiddenInSidebar=true, snap=%v store=%v",
			stB.Snapshot().DesktopSettings.ShowHiddenInSidebar, settingsB.Get().ShowHiddenInSidebar)
	}
	reloadedB := config.NewDesktopSettingsStore(cfgB)
	if !reloadedB.Get().ShowHiddenInSidebar {
		t.Fatal("expected ShowHiddenInSidebar=true persisted to Device B desktop.json")
	}

	// Device B toggles OFF directly via settingsStore.Update + Refresh (same path as shell.SetShowHiddenInSidebar).
	showFalse := false
	if _, err := settingsB.Update(config.DesktopSettingsPatch{ShowHiddenInSidebar: &showFalse}); err != nil {
		t.Fatalf("settingsB.Update(false): %v", err)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB Refresh(false): %v", err)
	}
	prefs, err = ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs after false: %v", err)
	}
	if got := prefs[model.PrefKeyShowHiddenInSidebar].ValueJSON; got != "false" {
		t.Fatalf("workspace_prefs[show_hidden_in_sidebar] = %q, want false", got)
	}

	// Device A refreshes -> turns OFF cleanly.
	if err := stA.Refresh(ctx); err != nil {
		t.Fatalf("stA Refresh(false): %v", err)
	}
	if stA.Snapshot().DesktopSettings.ShowHiddenInSidebar || settingsA.Get().ShowHiddenInSidebar {
		t.Fatalf("expected Device A ShowHiddenInSidebar=false, snap=%v store=%v",
			stA.Snapshot().DesktopSettings.ShowHiddenInSidebar, settingsA.Get().ShowHiddenInSidebar)
	}
}

func TestRecentNoteOnlyUpdateDefersDBPushAndSuppressesSelfRefresh(t *testing.T) {
	ctx := context.Background()
	dir, ops, blobSvc, broker, settings := setupTestStack(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      logger,
	})
	defer st.Close()
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("initial Refresh: %v", err)
	}
	st.Start(ctx)

	var refreshCount atomic.Int64
	unsubRef := st.AddRefreshListener(func(state.WorkspaceSnapshot) { refreshCount.Add(1) })
	defer unsubRef()
	var invCount atomic.Int64
	unsubInv := st.AddInvalidateListener(func() { invCount.Add(1) })
	defer unsubInv()

	// NavigateQuiet must not invalidate early.
	st.NavigateQuiet(state.NavTarget{Kind: state.NavNote, ID: "note-read-1"})
	if got := invCount.Load(); got != 0 {
		t.Fatalf("NavigateQuiet emitted %d invalidations, want 0", got)
	}

	// Poll past the 250ms local disk debounce (well before the 5s DB sync debounce):
	// ui_prefs.json saves promptly while workspace_prefs DB sync for read-only
	// RecentNoteIDs stays deferred. Polling avoids false failures under heavy CI load.
	var diskPrefs state.UIPrefs
	diskSavedAt := time.Now()
	diskDeadline := diskSavedAt.Add(2 * time.Second)
	for time.Now().Before(diskDeadline) {
		diskPrefs = state.LoadUIPrefs(dir)
		if len(diskPrefs.RecentNoteIDs) > 0 && diskPrefs.RecentNoteIDs[0] == "note-read-1" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(diskPrefs.RecentNoteIDs) == 0 || diskPrefs.RecentNoteIDs[0] != "note-read-1" {
		t.Fatalf("expected ui_prefs.json saved promptly with note-read-1, got %v", diskPrefs.RecentNoteIDs)
	}
	dbPrefs, err := ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	if _, pushedEarly := dbPrefs[model.PrefKeyRecentNoteIDs]; pushedEarly {
		t.Fatalf("expected RecentNoteIDs-only DB push deferred beyond %v, got %+v", time.Since(diskSavedAt), dbPrefs[model.PrefKeyRecentNoteIDs])
	}

	// FlushPrefs persists deferred RecentNoteIDs immediately and must NOT trigger a self RefreshAsync.
	beforeRef := refreshCount.Load()
	if err := st.FlushPrefs(); err != nil {
		t.Fatalf("FlushPrefs: %v", err)
	}
	dbPrefs, err = ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs after FlushPrefs: %v", err)
	}
	if got := dbPrefs[model.PrefKeyRecentNoteIDs].ValueJSON; got != `["note-read-1"]` {
		t.Fatalf("workspace_prefs[recent_note_ids] = %q, want [\"note-read-1\"]", got)
	}
	time.Sleep(120 * time.Millisecond)
	if afterRef := refreshCount.Load(); afterRef != beforeRef {
		t.Fatalf("expected self workspace/prefs publish not to trigger redundant RefreshAsync, before=%d after=%d", beforeRef, afterRef)
	}

	// External remote workspace/prefs publish MUST still trigger RefreshAsync.
	if _, err := ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{{
		Key:       model.PrefKeyHomeViewMode,
		ValueJSON: `"list"`,
	}}, nil); err != nil {
		t.Fatalf("external ApplyWorkspacePrefChanges: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if refreshCount.Load() > beforeRef {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected external workspace/prefs publish to trigger RefreshAsync, count stayed %d", refreshCount.Load())
}

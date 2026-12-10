package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestCalmDiscoverySidebarTagsCLIMCPAndCustomHome(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_DISCOVERY_VERIFY_DIR"))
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

	if _, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{}); err != nil {
		t.Fatalf("SeedDemoWorkspace: %v", err)
	}

	// Create a nested subfolder + note for testing auto-reveal & collapse-all.
	parentF, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Deep Projects"})
	if err != nil {
		t.Fatalf("CreateFolder parent: %v", err)
	}
	childF, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Q3 Launch", ParentID: &parentF.ID})
	if err != nil {
		t.Fatalf("CreateFolder child: %v", err)
	}
	nestedNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Launch Readiness Dashboard",
		FolderID:    &childF.ID,
		Tags:        []string{"launch", "architecture"},
		ContentJSON: tiptap.MarkdownToDocBytes("# Launch Readiness\n\nAll systems calm and green.\n\n<!-- mote:html -->\n<div style=\"padding:16px\"><h3>Release Health</h3><p>14/14 checks passing</p></div>\n<!-- /mote:html -->\n"),
	})
	if err != nil {
		t.Fatalf("CreateNote nested: %v", err)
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
		p.DemoSeeded = true
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}
	defer st.Close()

	app := NewApp(st)
	defer app.Close()
	app.SetLocalServerURL("http://127.0.0.1:5299")

	const winW, winH = 1280, 860
	newTester := func(dark bool) *ui.Tester {
		if dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		theme.SetDark(dark)
		ttr := ui.NewTesterWith(app.MainView, winW, winH, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		ttr.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		ttr.SetScale(2.0)
		ttr.Frame()
		ttr.Frame()
		return ttr
	}

	_ = st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = false })
	tt := newTester(false)

	// 1. Sidebar top Search… ⌘K trigger opens Command Palette.
	if err := tt.Click("Quick search"); err != nil {
		t.Fatalf("Click Quick search failed: %v", err)
	}
	tt.Frame()
	if !app.CommandSearchOpen() {
		t.Fatal("expected Command Palette to open after clicking Quick search")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 2. Option A: Sidebar shows single-row Tags nav + Favorites section (since Demo Workspace pins Welcome & System Architecture).
	if !tt.HasText("Favorites") || !tt.HasText("Tags") || !tt.HasText("Workspace") {
		t.Fatalf("expected Favorites, Tags, and Workspace in sidebar; texts=%v", tt.Texts())
	}
	if outDir != "" {
		saveRetinaPNG(t, outDir, "01_sidebar_home_light.png", tt.Image())
	}

	// 3. Click Tags -> dedicated Tags index view with live filtering + folder breadcrumb on NavTag.
	if err := tt.Click("Tags"); err != nil {
		t.Fatalf("Click Tags failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavTags {
		t.Fatalf("expected NavTags, got %+v", got)
	}
	if !tt.HasText("#architecture") || !tt.HasText("#launch") {
		t.Fatalf("expected #architecture and #launch in Tags index view; texts=%v", tt.Texts())
	}
	if outDir != "" {
		saveRetinaPNG(t, outDir, "02_tags_index_light.png", tt.Image())
		ttDark := newTester(true)
		saveRetinaPNG(t, outDir, "03_tags_index_dark.png", ttDark.Image())
		tt = newTester(false)
	}

	// Live filter inside Tags index view.
	if err := tt.Click("Filter tags"); err != nil {
		t.Fatalf("Click Filter tags failed: %v", err)
	}
	tt.Type("laun")
	tt.Frame()
	if !tt.HasText("#launch") || tt.HasText("#architecture") {
		t.Fatalf("expected Tags index filter 'laun' to narrow to #launch; texts=%v", tt.Texts())
	}
	if err := tt.Click("#launch"); err != nil {
		t.Fatalf("Click #launch failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := app.CurrentTarget(); got.Kind != state.NavTag || got.ID != "launch" {
		t.Fatalf("expected NavTag(launch), got %+v", got)
	}
	if !tt.HasText("Deep Projects/Q3 Launch") {
		t.Fatalf("expected folder breadcrumb 'Deep Projects/Q3 Launch' on tagged note card; texts=%v", tt.Texts())
	}

	// 4. Auto-reveal + Collapse all folders!
	app.OpenNote(nestedNote.ID)
	tt.Frame()
	tt.Frame()
	if !app.HasAnyExpandedFolder() {
		t.Fatal("expected opening nested note to auto-reveal ancestor folders")
	}
	if !app.folderOpen[parentF.ID] || !app.folderOpen[childF.ID] {
		t.Fatalf("expected both parentF and childF expanded after opening nestedNote; folderOpen=%v", app.folderOpen)
	}
	app.CollapseAllFolders()
	tt.Frame()
	if app.HasAnyExpandedFolder() {
		t.Fatalf("expected CollapseAllFolders to close all folders; folderOpen=%v", app.folderOpen)
	}

	// 5. Read-only Settings -> Sync & Data tab (legacy cli_mcp alias auto-expands Developer tools with 1-click Copy).
	app.OpenSettingsSection(settingsSecCLIMCP)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{
		"Sync & Data",
		"Developer tools",
		"CLI & Agent Skill",
		"MCP Server",
		"install_cli.sh",
		"mote skill install",
		"\"command\": \"mote\"",
		"http://127.0.0.1:5299/mcp",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in Settings -> Sync & Data (Developer tools); texts=%v", want, tt.Texts())
		}
	}
	app.settingsUI().scroll.Y = 520
	tt.Frame()
	if err := tt.Click("Copy MCP endpoint"); err != nil {
		t.Fatalf("Click Copy MCP endpoint failed: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "http://127.0.0.1:5299/mcp" {
		t.Fatalf("expected clipboard to contain MCP endpoint, got %q", got)
	}
	if outDir != "" {
		saveRetinaPNG(t, outDir, "04_settings_cli_mcp_light.png", tt.Image())
		ttDark := newTester(true)
		saveRetinaPNG(t, outDir, "05_settings_cli_mcp_dark.png", ttDark.Image())
		tt = newTester(false)
	}

	// 6. Custom Pinned Home Entry Note (Set as Home page -> sidebar reveals Home alongside Workspace -> switch & Unpin Home).
	app.CloseSettings()
	app.OpenNote(nestedNote.ID)
	tt.Frame()
	tt.Frame()
	// Before pinning a Home note, sidebar omits redundant "Home" entry.
	if tt.HasText("Home") {
		t.Fatalf("expected sidebar to omit redundant Home row when no custom Home note is pinned; texts=%v", tt.Texts())
	}
	app.SetHomeNote(nestedNote.ID)
	app.OpenHome()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Home") || !tt.HasText("Workspace") || !tt.HasText("Release Health") || !tt.HasText("Remove from Home") {
		t.Fatalf("expected Home to render pinned custom Home note with sidebar Home & Workspace entries; texts=%v", tt.Texts())
	}
	// With sidebar expanded, topbar avoids duplicating the "Home page | Workspace" switcher pill.
	for _, txt := range tt.Texts() {
		if txt == "Home page" {
			t.Fatalf("expected topbar switcher hidden while sidebar is expanded; texts=%v", tt.Texts())
		}
	}
	if outDir != "" {
		saveRetinaPNG(t, outDir, "06_custom_home_note_light.png", tt.Image())
		ttDark := newTester(true)
		saveRetinaPNG(t, outDir, "07_custom_home_note_dark.png", ttDark.Image())
		tt = newTester(false)
	}

	// Switch to Workspace root via sidebar "Workspace" header -> sees regular gallery.
	if err := tt.Click("Workspace"); err != nil {
		t.Fatalf("Click Workspace failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Deep Projects") {
		t.Fatalf("expected Workspace root gallery; texts=%v", tt.Texts())
	}
	// Return to pinned Home note via sidebar "Home" row.
	if err := tt.Click("Home"); err != nil {
		t.Fatalf("Click Home return failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Remove from Home") {
		t.Fatalf("expected return to pinned Home page; texts=%v", tt.Texts())
	}

	// When sidebar is collapsed, topbar shows the [Home page | Workspace] switcher pill for 1-click access.
	_ = st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = true })
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Home page") || !tt.HasText("Workspace") {
		t.Fatalf("expected collapsed sidebar topbar to expose Home page | Workspace switcher; texts=%v", tt.Texts())
	}
	if err := tt.Click("Workspace"); err != nil {
		t.Fatalf("Click collapsed topbar Workspace failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Deep Projects") {
		t.Fatalf("expected Workspace root gallery from collapsed topbar; texts=%v", tt.Texts())
	}
	if err := tt.Click("Home page"); err != nil {
		t.Fatalf("Click collapsed topbar Home page failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	_ = st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = false })
	tt.Frame()
	tt.Frame()

	// Remove from Home restores default Workspace gallery and hides sidebar Home row cleanly.
	if err := tt.Click("Remove from Home"); err != nil {
		t.Fatalf("Click Remove from Home failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if app.HomeNoteID() != "" {
		t.Fatalf("expected HomeNoteID cleared after Remove from Home, got %q", app.HomeNoteID())
	}
	if tt.HasText("Remove from Home") || !tt.HasText("Deep Projects") {
		t.Fatalf("expected default Workspace gallery restored after unpin; texts=%v", tt.Texts())
	}
}

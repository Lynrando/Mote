package shell

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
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

func TestFloatingHoverSidebarDefaultPeekGraceAndPin(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer func() { _ = dbStore.Close() }()
	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(dbStore, localStore, 20<<20, filepath.Join(dir, "cache", "thumbs"), 64)
	ops := noteops.NewService(dbStore, broker)
	settings := config.NewDesktopSettingsStore(cfg)

	folder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "产品研发"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	longFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Very Long Quarterly Architecture Planning"})
	if err != nil {
		t.Fatalf("CreateFolder long: %v", err)
	}
	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "架构设计草稿",
		Content:  "默认隐藏侧边栏，让注意力完整停留在内容主区域。把鼠标移到左上角侧边栏按钮时，悬浮卡片会自然展开。",
		FolderID: &folder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "发布检查清单",
		Content:  "核对浅深色玻璃与极简表面的悬浮层次与可读性。",
		FolderID: &folder.ID,
	}); err != nil {
		t.Fatalf("CreateNote 2: %v", err)
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "随手记录",
		Content: "轻量化桌面笔记体验。",
	}); err != nil {
		t.Fatalf("CreateNote root: %v", err)
	}

	// Build a fresh AppState with zero SidebarCollapsed override to verify real out-of-the-box default.
	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	defer st.Close()
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.ThemeMode = contracts.ThemeLight
	})
	if !st.Prefs().SidebarCollapsed {
		t.Fatal("expected fresh workspace sidebar to default to collapsed (hidden)")
	}
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	app := NewApp(st)
	defer app.Close()
	app.folderOpen[folder.ID] = true

	tt := ui.NewTesterWith(app.MainView, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
	tt.Frame()
	tt.Frame()

	// 1. Default collapsed state: sidebar is NOT rendered; Expand sidebar button is shown.
	if app.isSidebarHoverOpen() {
		t.Fatal("expected floating hover sidebar closed at rest")
	}
	if tt.HasText("Settings") || tt.HasText("Trash") {
		t.Fatalf("expected sidebar rows hidden by default; texts=%v", tt.Texts())
	}
	trigNode, ok := tt.Access("Expand sidebar")
	if !ok {
		t.Fatalf("missing 'Expand sidebar' button at rest; access=%+v", tt.AccessAll())
	}
	trigRect := trigNode.Bounds
	homeSortBefore, ok := tt.Find("Last edited")
	if !ok {
		t.Fatal("missing 'Last edited' button on Home workspace")
	}

	// 2. Hovering the sidebar button immediately reveals the below-topbar floating sidebar with 0pt workspace reflow.
	tt.Move(trigRect.X+trigRect.W/2, trigRect.Y+trigRect.H/2)
	tt.Frame()
	tt.Frame()
	if !app.isSidebarHoverOpen() {
		t.Fatal("expected hovering 'Expand sidebar' button to open floating sidebar")
	}
	if !tt.HasText("Settings") || !tt.HasText("Trash") || !tt.HasText("Tags") {
		t.Fatalf("expected floating sidebar items visible on hover; texts=%v", tt.Texts())
	}
	// Floating card omits the duplicate docked "Collapse sidebar" button (topbar button stays visible for pinning).
	if _, hasCollapse := tt.Access("Collapse sidebar"); hasCollapse {
		t.Fatal("expected below-topbar floating card to omit duplicate Collapse sidebar button")
	}
	homeSortAfter, ok := tt.Find("Last edited")
	if !ok || homeSortAfter != homeSortBefore {
		t.Fatalf("expected 0.0pt workspace reflow when floating sidebar appears: before=%+v after=%+v", homeSortBefore, homeSortAfter)
	}

	// 3. Moving into the invisible hover bridge directly below the trigger button keeps the sidebar open (no close timer).
	tt.Move(trigRect.X+trigRect.W/2, trigRect.Y+trigRect.H+4)
	tt.Frame()
	tt.Frame()
	app.mu.Lock()
	bridgeTimerArmed := app.sidebarHoverCloseTimer != nil
	app.mu.Unlock()
	if !app.isSidebarHoverOpen() || bridgeTimerArmed {
		t.Fatalf("expected hover bridge to keep floating sidebar open without arming close timer (open=%v timer=%v)", app.isSidebarHoverOpen(), bridgeTimerArmed)
	}

	// 4. Moving onto the floating sidebar panel keeps it open.
	tt.Move(110, 220)
	tt.Frame()
	tt.Frame()
	if !app.isSidebarHoverOpen() {
		t.Fatal("expected floating sidebar to remain open while hovered")
	}

	// 5. Opening a sidebar menu ("Filter sidebar") keeps the floating sidebar open even when pointer leaves the panel.
	if err := tt.Click("Filter sidebar"); err != nil {
		t.Fatalf("click Filter sidebar inside floating card: %v", err)
	}
	tt.Frame()
	tt.Move(820, 420)
	tt.Frame()
	time.Sleep(sidebarHoverCloseDelay + 60*time.Millisecond)
	tt.Frame()
	if !app.isSidebarHoverOpen() {
		t.Fatal("expected floating sidebar to stay open while its Filter popover menu is active")
	}
	// Move back onto the floating sidebar before dismissing Filter so a slow CI frame
	// cannot expire the real 220ms close timer between Step 5 and Step 6.
	tt.Move(110, 220)
	tt.Key(0, ui.KeyEscape) // dismiss Filter menu
	tt.Frame()

	// 6. Inline folder creation works directly inside the floating sidebar (no modal dialog) and keeps it open.
	app.BeginCreateFolder(nil)
	tt.Frame()
	if app.createFolderOpen || !app.inlineCreateFolderActive {
		t.Fatalf("expected inline folder draft row inside floating sidebar (dlg=%v inline=%v)", app.createFolderOpen, app.inlineCreateFolderActive)
	}
	tt.Move(820, 420)
	tt.Frame()
	time.Sleep(sidebarHoverCloseDelay + 60*time.Millisecond)
	tt.Frame()
	if !app.isSidebarHoverOpen() {
		t.Fatal("expected floating sidebar to stay open during inline folder creation")
	}
	tt.Key(0, ui.KeyEscape) // cancel inline folder creation
	tt.Frame()

	// 7. Leaving the floating sidebar without active interaction waits the grace delay, then hides naturally.
	//    Re-entering within the grace window cancels dismissal cleanly.
	tt.Move(110, 220)
	tt.Frame()
	leftAt := time.Now()
	tt.Move(820, 420)
	tt.Frame()
	if time.Since(leftAt) < sidebarHoverCloseDelay-30*time.Millisecond {
		if !app.isSidebarHoverOpen() {
			t.Fatal("expected floating sidebar to stay open during grace window before close delay expires")
		}
		tt.Move(110, 220)
		tt.Frame()
		if time.Since(leftAt) < sidebarHoverCloseDelay {
			time.Sleep(sidebarHoverCloseDelay + 60*time.Millisecond)
			tt.Frame()
			if !app.isSidebarHoverOpen() {
				t.Fatal("expected re-entering floating sidebar during grace window to cancel scheduled close")
			}
		}
	}
	if !app.isSidebarHoverOpen() {
		// Slow CI runner spent > sidebarHoverCloseDelay inside a single software-rendered frame;
		// re-open via the toggle trigger before asserting automatic dismissal past the grace window.
		tt.Move(trigNode.Bounds.X+trigNode.Bounds.W/2, trigNode.Bounds.Y+trigNode.Bounds.H/2)
		tt.Frame()
		tt.Frame()
	}
	tt.Move(820, 420)
	tt.Frame()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !app.isSidebarHoverOpen() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	tt.Frame()
	if app.isSidebarHoverOpen() {
		t.Fatal("expected floating sidebar to hide automatically after pointer left past grace delay")
	}

	// 8. Hovering trigger then Esc dismisses and suppresses bounce-back until pointer leaves trigger and re-enters.
	tt.Move(trigRect.X+trigRect.W/2, trigRect.Y+trigRect.H/2)
	tt.Frame()
	tt.Frame()
	if !app.isSidebarHoverOpen() {
		t.Fatal("expected floating sidebar reopened on trigger hover")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if app.isSidebarHoverOpen() {
		t.Fatal("expected Esc to dismiss floating sidebar without instant bounce-back while cursor remains on trigger")
	}
	tt.Move(820, 420)
	tt.Frame()
	tt.Move(trigRect.X+trigRect.W/2, trigRect.Y+trigRect.H/2)
	tt.Frame()
	tt.Frame()
	if !app.isSidebarHoverOpen() {
		t.Fatal("expected re-hovering trigger after leaving to open floating sidebar again")
	}

	// 9. Opening a blocking dialog (Command Palette) dismisses the floating sidebar cleanly.
	app.OpenCommandSearch()
	tt.Frame()
	if app.isSidebarHoverOpen() {
		t.Fatal("expected blocking Command Palette dialog to close floating sidebar")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 10. Clicking the sidebar button pins the sidebar docked and clears the floating card;
	//     unpinning returns to collapsed without instant bounce-back under the cursor.
	tt.Move(820, 420)
	tt.Frame()
	tt.Move(trigRect.X+trigRect.W/2, trigRect.Y+trigRect.H/2)
	tt.Frame()
	if err := tt.Click("Expand sidebar"); err != nil {
		t.Fatalf("click Expand sidebar to pin docked: %v", err)
	}
	tt.Frame()
	if st.Prefs().SidebarCollapsed {
		t.Fatal("expected clicking sidebar button to pin sidebar docked (SidebarCollapsed=false)")
	}
	if app.isSidebarHoverOpen() {
		t.Fatal("expected floating sidebar overlay cleared immediately once pinned docked")
	}
	app.ToggleSidebar()
	tt.Move(trigRect.X+trigRect.W/2, trigRect.Y+trigRect.H/2)
	tt.Frame()
	if !st.Prefs().SidebarCollapsed || app.isSidebarHoverOpen() {
		t.Fatalf("expected collapsing pinned sidebar to stay hidden until cursor leaves trigger (collapsed=%v hoverOpen=%v)",
			st.Prefs().SidebarCollapsed, app.isSidebarHoverOpen())
	}

	// Optional 2x Retina visual capture across Glass & Minimal × Light & Dark.
	outDir := os.Getenv("MOTE_FLOAT_SB_SNAP_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir snap dir: %v", err)
	}
	saveShot := func(vt *ui.Tester, filename string) {
		vt.Frame()
		vt.Frame()
		f, err := os.Create(filepath.Join(outDir, filename))
		if err != nil {
			t.Fatalf("create %s: %v", filename, err)
		}
		defer f.Close()
		if err := png.Encode(f, vt.Image()); err != nil {
			t.Fatalf("encode %s: %v", filename, err)
		}
	}
	for _, preset := range []struct {
		name    string
		surface theme.SurfacePreset
		mode    contracts.ThemeMode
		dark    bool
	}{
		{"glass_light", theme.SurfaceGlass, contracts.ThemeLight, false},
		{"glass_dark", theme.SurfaceGlass, contracts.ThemeDark, true},
	} {
		_ = st.UpdatePrefs(func(p *state.UIPrefs) {
			p.SurfaceMaterial = string(preset.surface)
			p.ThemeMode = preset.mode
			p.SidebarCollapsed = true
		})
		app.closeFloatingSidebar(false)
		app.OpenHome()
		vt := ui.NewTesterWith(app.MainView, 1280, 800, ui.TesterOptions{
			Dark:        preset.dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		vt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		vt.SetScale(2.0)
		vt.Frame()
		vt.Frame()
		if preset.surface == theme.SurfaceGlass {
			saveShot(vt, "01_default_hidden_"+preset.name+".png")
		}
		tn, ok := vt.Access("Expand sidebar")
		if !ok {
			t.Fatalf("[%s] missing Expand sidebar button", preset.name)
		}
		vt.Move(tn.Bounds.X+tn.Bounds.W/2, tn.Bounds.Y+tn.Bounds.H/2)
		saveShot(vt, "02_float_home_"+preset.name+".png")

		// Hover the long folder row inside the floating card (X < 240) to verify seamless pill masking.
		for _, n := range vt.AccessAll() {
			if n.Name == longFolder.Name && n.Bounds.X < 240 && n.Bounds.W > 0 {
				vt.Move(n.Bounds.X+24, n.Bounds.Y+n.Bounds.H/2)
				if preset.surface == theme.SurfaceGlass {
					saveShot(vt, "03_float_folder_hover_"+preset.name+".png")
				}
				break
			}
		}

		// Floating sidebar over Note view paper.
		app.OpenNote(note.ID)
		vt.Frame()
		vt.Frame()
		vt.Move(tn.Bounds.X+tn.Bounds.W/2, tn.Bounds.Y+tn.Bounds.H/2)
		if preset.surface == theme.SurfaceGlass {
			saveShot(vt, "04_float_note_"+preset.name+".png")
		}
	}

	// Capture Windows-style title bar (Left=0, Right=138) so left edge stays tight and top-right clears caption controls.
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.SurfaceMaterial = string(theme.SurfaceGlass)
		p.ThemeMode = contracts.ThemeLight
		p.SidebarCollapsed = true
	})
	app.closeFloatingSidebar(false)
	app.OpenHome()
	winVT := ui.NewTesterWith(app.MainView, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	winVT.SetTitleBar(ui.TitleBar{Height: 40, Left: 0, Right: 138, Bottom: 40})
	winVT.SetScale(2.0)
	winVT.Frame()
	winVT.Frame()
	if tn, ok := winVT.Access("Expand sidebar"); ok {
		winVT.Move(tn.Bounds.X+tn.Bounds.W/2, tn.Bounds.Y+tn.Bounds.H/2)
	}
	saveShot(winVT, "05_float_home_windows_light.png")
}

func TestTopBarTitleBarInsetsMacOSFullscreenAndWindows(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer func() { _ = dbStore.Close() }()
	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	cfg := config.Defaults()
	cfg.DataDir = dir
	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     noteops.NewService(dbStore, broker),
		BlobService: blob.NewService(dbStore, localStore, 8<<20, filepath.Join(dir, "thumbs"), 16),
		Broker:      broker,
		Settings:    config.NewDesktopSettingsStore(cfg),
	})
	defer st.Close()
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.SidebarCollapsed = true
	})
	app := NewApp(st)
	defer app.Close()

	const winW = 1280
	check := func(name string, surface theme.SurfacePreset, bar ui.TitleBar, wantLeftMin, wantLeftMax, wantRightMax float32) {
		t.Helper()
		_ = st.UpdatePrefs(func(p *state.UIPrefs) { p.SurfaceMaterial = string(surface) })
		tt := ui.NewTesterWith(app.MainView, winW, 800, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(bar)
		tt.Frame()
		tt.Frame()
		exp, ok := tt.Access("Expand sidebar")
		if !ok {
			t.Fatalf("[%s] missing Expand sidebar button", name)
		}
		if exp.Bounds.X < wantLeftMin || exp.Bounds.X > wantLeftMax {
			t.Fatalf("[%s] Expand sidebar X = %.2f, want [%.1f, %.1f]", name, exp.Bounds.X, wantLeftMin, wantLeftMax)
		}
		add, ok := tt.Access("New")
		if !ok {
			t.Fatalf("[%s] missing New button", name)
		}
		rightEdge := add.Bounds.X + add.Bounds.W
		if rightEdge > wantRightMax {
			t.Fatalf("[%s] New button right edge = %.2f, want <= %.1f (clear of bar.Right=%.1f)", name, rightEdge, wantRightMax, bar.Right)
		}
	}

	// macOS windowed: clears 78pt traffic lights closely without double-counting Glass 10pt outer padding.
	check("macos_glass", theme.SurfaceGlass, ui.TitleBar{Height: 54, Left: 78, Bottom: 43}, 88, 94, winW-28)
	// macOS fullscreen: bar.Left=0 shrinks cleanly back to standard left inset (no phantom dead block).
	check("macos_fullscreen_glass", theme.SurfaceGlass, ui.TitleBar{Height: 54, Left: 0, Right: 0}, 28, 34, winW-28)
	// Windows / Linux frameless: bar.Left=0 uses tight left inset; right controls clear 138pt caption buttons.
	check("windows_glass", theme.SurfaceGlass, ui.TitleBar{Height: 40, Left: 0, Right: 138, Bottom: 40}, 28, 34, winW-148)
}

func TestLiquidGlassVisualShowcase(t *testing.T) {
	outDir := os.Getenv("MOTE_LIQUID_GLASS_SHOTS_DIR")
	if outDir == "" {
		t.Skip("set MOTE_LIQUID_GLASS_SHOTS_DIR to render 2x Retina Liquid Glass showcase")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir outDir: %v", err)
	}
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()
	if _, err := fx.ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{}); err != nil {
		t.Fatalf("SeedDemoWorkspace: %v", err)
	}
	longFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{
		Name: "Quarterly Product Strategy Archive",
	})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Q4 Roadmap Highlights",
		FolderID: &longFolder.ID,
	}); err != nil {
		t.Fatalf("CreateNote in folder: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	saveShot := func(tt *ui.Tester, name string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	for _, scheme := range []struct {
		suffix string
		mode   contracts.ThemeMode
		dark   bool
	}{
		{"light", contracts.ThemeLight, false},
		{"dark", contracts.ThemeDark, true},
	} {
		_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
			p.OnboardingCompleted = true
			p.ThemeMode = scheme.mode
			p.SidebarCollapsed = true
		})
		fx.app.SetThemeMode(scheme.mode)
		fx.app.closeAllMenus()
		fx.app.closeFloatingSidebar(false)
		fx.app.OpenWorkspaceRoot()

		tt := ui.NewTesterWith(fx.app.MainView, 1280, 800, ui.TesterOptions{
			Dark:        scheme.dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)

		// 1. Default collapsed Home gallery (refracted folder pockets + floating topbar pills).
		saveShot(tt, "v20_glass_01_home_default_"+scheme.suffix+".png")

		// 2. Scrolled Home sliding right behind progressive blur ScrollEdge & floating Liquid Glass pills.
		tt.Scroll(640, 400, 0, 260)
		saveShot(tt, "v20_glass_02_home_scrolled_"+scheme.suffix+".png")
		tt.Scroll(640, 400, 0, -600)

		// 3. Hover-revealed floating Liquid Glass sidebar card blurring Home cards + hovered long folder fade.
		tt.Frame()
		if tn, ok := tt.Access("Expand sidebar"); ok {
			tt.Move(tn.Bounds.X+tn.Bounds.W/2, tn.Bounds.Y+tn.Bounds.H/2)
			tt.Frame()
			tt.Frame()
		}
		for _, n := range tt.AccessAll() {
			if n.Name == longFolder.Name && n.Bounds.X < 240 && n.Bounds.Y > 80 && n.Bounds.H > 0 && n.Bounds.H < 44 {
				tt.Move(n.Bounds.X+40, n.Bounds.Y+n.Bounds.H/2)
				tt.Frame()
				break
			}
		}
		saveShot(tt, "v20_glass_03_float_sidebar_"+scheme.suffix+".png")
		fx.app.closeFloatingSidebar(false)

		// 4. Docked pinned Liquid Glass sidebar island refracting the Oklab radial mesh backdrop.
		_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = false })
		tt.Move(900, 400)
		saveShot(tt, "v20_glass_04_docked_sidebar_"+scheme.suffix+".png")

		// 5. Note view with collapsed floating topbar + open '+' quick-create Liquid Glass popover.
		_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = true })
		fx.app.OpenNote(fx.richNoteID)
		tt.Frame()
		tt.Frame()
		if addBtn, ok := tt.Access("New"); ok {
			tt.ClickAt(addBtn.Bounds.X+addBtn.Bounds.W/2, addBtn.Bounds.Y+addBtn.Bounds.H/2)
		}
		saveShot(tt, "v20_glass_05_note_plus_menu_"+scheme.suffix+".png")
		fx.app.closeAllMenus()

		// 6. Command Palette (⌘K) Liquid Glass sheet over blurred scrim.
		fx.app.OpenWorkspaceRoot()
		fx.app.OpenCommandSearch()
		saveShot(tt, "v20_glass_06_command_palette_"+scheme.suffix+".png")
		fx.app.closeActiveDialog()

		// 7. Settings -> Appearance (unified Apple Liquid Glass, no Surface style switcher).
		fx.app.OpenSettings()
		saveShot(tt, "v20_glass_07_settings_"+scheme.suffix+".png")

		// 8. Onboarding Step 1 (floating Liquid Glass sheet + 3 miniature glass theme cards).
		fx.app.ReplayOnboarding()
		saveShot(tt, "v20_glass_08_onboarding_"+scheme.suffix+".png")
		fx.app.finishOnboarding(false)
	}
}

func TestLiquidGlassOverlayClearanceAndMotion(t *testing.T) {
	if design.AnimLayout.Spring.Bounce != 0 {
		t.Fatalf("AnimLayout.Spring.Bounce = %v, want 0 (critically damped)", design.AnimLayout.Spring.Bounce)
	}
	if design.AnimDisclosureLayout.Spring.Bounce != 0 {
		t.Fatalf("AnimDisclosureLayout.Spring.Bounce = %v, want 0 (critically damped)", design.AnimDisclosureLayout.Spring.Bounce)
	}

	fx := newShellFixture(t)
	defer fx.cleanup()
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.SidebarCollapsed = false
	})
	fx.app.OpenNote(fx.richNoteID)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
	tt.Frame()
	tt.Frame()

	// Grabbing slightly inside the floating docked sidebar's right glass edge (10 + sidebarWidth)
	// must engage the centered resize handle.
	startW := fx.app.sidebarWidth
	seamX := 10 + startW
	tt.Press(seamX-4, 240)
	tt.Move(seamX+36, 240)
	tt.Release(seamX+36, 240)
	tt.Frame()
	if fx.app.sidebarWidth <= startW+10 {
		t.Errorf("dragging docked sidebar edge at X=%.1f did not resize sidebar (before=%.1f, after=%.1f)", seamX-4, startW, fx.app.sidebarWidth)
	}

	// Note floating TOC trigger must sit cleanly below macOS traffic lights and mote-topbar.
	minHeaderBottom := design.SurfaceHeaderBottom()
	if toc, ok := tt.Access("Outline"); !ok {
		t.Fatalf("expected Outline trigger on rich note with headings")
	} else if toc.Bounds.Y < minHeaderBottom+16 {
		t.Errorf("Outline trigger Y = %.1f, want >= %.1f to clear floating topbar and traffic lights", toc.Bounds.Y, minHeaderBottom+16)
	}

	// Note Find & Replace popover (⌘F) must clear floating topbar and align with drawers (>= 74pt).
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Frame()
	if findInp, ok := tt.Access("Find in page…"); !ok {
		t.Fatalf("expected Find in page… input after Cmd+F")
	} else if findInp.Bounds.Y < minHeaderBottom+10 {
		t.Errorf("Find input Y = %.1f, want >= %.1f to clear floating topbar", findInp.Bounds.Y, minHeaderBottom+10)
	}
}

func TestBrowseTopBarDeepFolderBreadcrumbAndCountNeverOverlapSearchPill(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	f1, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "研发与工作项目"})
	if err != nil {
		t.Fatalf("CreateFolder f1: %v", err)
	}
	f2, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Viking Work", ParentID: &f1.ID})
	if err != nil {
		t.Fatalf("CreateFolder f2: %v", err)
	}
	f3, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "AI Workflow Tasks", ParentID: &f2.ID})
	if err != nil {
		t.Fatalf("CreateFolder f3: %v", err)
	}
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Pipeline Overview",
		FolderID: &f3.ID,
	}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	// Sidebar collapsed so topbar shows breadcrumb + count + Search pill simultaneously.
	fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.SidebarCollapsed = true
	})
	fx.app.OpenFolder(f3.ID)

	for _, winW := range []int{1024, 1180, 1280, 1440} {
		t.Run(fmt.Sprintf("w=%d", winW), func(t *testing.T) {
			for _, scheme := range []struct {
				name string
				mode contracts.ThemeMode
				dark bool
			}{
				{"light", contracts.ThemeLight, false},
				{"dark", contracts.ThemeDark, true},
			} {
				fx.app.SetThemeMode(scheme.mode)
				tt := ui.NewTesterWith(fx.app.MainView, winW, 800, ui.TesterOptions{
					Dark:        scheme.dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
				tt.Frame()
				tt.Frame()

				searchNode, ok := tt.Access("Search")
				if !ok {
					t.Fatalf("expected topbar Search pill at width %d; access=%+v", winW, tt.AccessAll())
				}
				searchRight := searchNode.Bounds.X + searchNode.Bounds.W
				// Check every visible topbar left-cluster element (breadcrumb segments & "1 item" counter)
				// stays strictly to the left of the Search pill with >= 6pt clearance, and right controls
				// stay strictly to the right of the Search pill with >= 6pt clearance.
				for _, node := range tt.AccessAll() {
					if node.Bounds.W <= 0 || node.Bounds.H <= 0 || node.Bounds.Y > 60 {
						continue
					}
					switch node.Name {
					case "Workspace", "研发与工作项目", "Viking Work", "AI Workflow Tasks", "1 item":
						rightEdge := node.Bounds.X + node.Bounds.W
						if rightEdge > searchNode.Bounds.X-6 {
							t.Errorf("w=%d %s: topbar left item %q (X=%.1f..%.1f) overlaps/crowds Search pill (X=%.1f..%.1f)",
								winW, scheme.name, node.Name, node.Bounds.X, rightEdge,
								searchNode.Bounds.X, searchRight)
						}
					case "Select", "New", "Grid view", "List view":
						if node.Bounds.X < searchRight+6 {
							t.Errorf("w=%d %s: topbar right item %q (X=%.1f) overlaps/crowds Search pill (right=%.1f)",
								winW, scheme.name, node.Name, node.Bounds.X, searchRight)
						}
					}
				}
			}
		})
	}
}

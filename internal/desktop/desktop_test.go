package desktop_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

func TestNativeWindowOptionsZeroWebView(t *testing.T) {
	mainContent := ui.View(func(c *ui.Context) {
		desktop.RenderDefaultMainView(c, nil)
	})
	mainOpts := desktop.BuildMainWindowOptions(mainContent)
	if mainOpts.URL != "" {
		t.Fatalf("main window must not set Web URL, got %q", mainOpts.URL)
	}
	if mainOpts.Content == nil {
		t.Fatal("main window must configure native ui.Content")
	}
	if mainOpts.TitleBarStyle != mygo.TitleBarHidden {
		t.Errorf("TitleBarStyle = %q, want %q", mainOpts.TitleBarStyle, mygo.TitleBarHidden)
	}
	if mainOpts.TrafficLightPosition == nil || mainOpts.TrafficLightPosition.X != 26 || mainOpts.TrafficLightPosition.Y != 31 {
		t.Errorf("TrafficLightPosition = %+v, want {X:26 Y:31}", mainOpts.TrafficLightPosition)
	}
	if got := desktop.MainWindowTrafficLightPosition(theme.SurfaceGlass); got != (mygo.Point{X: 26, Y: 31}) {
		t.Errorf("MainWindowTrafficLightPosition(Glass) = %+v, want {X:26 Y:31}", got)
	}
	if got := desktop.MainWindowTrafficLightPosition(theme.SurfaceMinimal); got != (mygo.Point{X: 16, Y: 21}) {
		t.Errorf("MainWindowTrafficLightPosition(Minimal) = %+v, want {X:16 Y:21}", got)
	}
	if got := desktop.MainWindowTrafficLightPosition("unknown"); got != (mygo.Point{X: 26, Y: 31}) {
		t.Errorf("MainWindowTrafficLightPosition(unknown) = %+v, want default Glass {X:26 Y:31}", got)
	}
	if mainOpts.Vibrancy != mygo.VibrancySidebar {
		t.Errorf("Vibrancy = %q, want %q", mainOpts.Vibrancy, mygo.VibrancySidebar)
	}
	if mainOpts.BackgroundColor != "light-dark(#eff0f1, #1c1c1c)" {
		t.Errorf("BackgroundColor = %q, want %q", mainOpts.BackgroundColor, "light-dark(#eff0f1, #1c1c1c)")
	}
	if mainOpts.Width != 1240 || mainOpts.Height != 820 || mainOpts.StateKey != "main" {
		t.Errorf("unexpected main window geometry/state: %+v", mainOpts)
	}

	quickContent := ui.View(func(c *ui.Context) {
		desktop.RenderDefaultQuickNoteView(c, nil, nil)
	})
	quickOpts := desktop.BuildQuickNoteWindowOptions(quickContent)
	if quickOpts.URL != "" {
		t.Fatalf("quick note window must not set Web URL, got %q", quickOpts.URL)
	}
	if quickOpts.Content == nil {
		t.Fatal("quick note window must configure native ui.Content")
	}
	if !quickOpts.AlwaysOnTop || quickOpts.TitleBarStyle != mygo.TitleBarHidden {
		t.Errorf("unexpected quick note window options: %+v", quickOpts)
	}
	if quickOpts.Width != 560 || quickOpts.Height != 480 || quickOpts.MinWidth != 420 || quickOpts.MinHeight != 340 {
		t.Errorf("unexpected quick note geometry: %dx%d (min %dx%d), want 560x480 (min 420x340)",
			quickOpts.Width, quickOpts.Height, quickOpts.MinWidth, quickOpts.MinHeight)
	}
	if quickOpts.TrafficLightPosition == nil || quickOpts.TrafficLightPosition.X != 16 || quickOpts.TrafficLightPosition.Y != 18 {
		t.Errorf("quick TrafficLightPosition = %+v, want {X:16 Y:18}", quickOpts.TrafficLightPosition)
	}
	if quickOpts.CornerRadius != 16 {
		t.Errorf("quick CornerRadius = %d, want 16", quickOpts.CornerRadius)
	}
	if quickOpts.StateKey != "quick-note" {
		t.Errorf("quick StateKey = %q, want %q", quickOpts.StateKey, "quick-note")
	}
	if quickOpts.Vibrancy != mygo.VibrancySidebar {
		t.Errorf("quick Vibrancy = %q, want %q", quickOpts.Vibrancy, mygo.VibrancySidebar)
	}
	if quickOpts.BackgroundColor != "light-dark(#ffffff, #1c1c1c)" {
		t.Errorf("quick BackgroundColor = %q, want %q", quickOpts.BackgroundColor, "light-dark(#ffffff, #1c1c1c)")
	}
}

func TestSyncThemeFromPrefs(t *testing.T) {
	t.Cleanup(func() {
		theme.SetDark(false)
		theme.SetOpaqueWindow(false)
		theme.SetUIFontScale("")
	})

	prefs := state.DefaultUIPrefs()
	prefs.ThemeMode = state.ThemeDark
	prefs.OpaqueWindow = true
	prefs.UIFontScale = state.UIFontScaleLarge
	if got := desktop.SyncThemeFromPrefs(prefs, false); got != mygo.ThemeDark {
		t.Fatalf("ThemeDark source = %q, want %q", got, mygo.ThemeDark)
	}
	if !theme.Dark() || !theme.OpaqueWindow() || theme.UIFont() != 15 {
		t.Fatalf("unexpected theme state after dark/opaque/large sync: dark=%v opaque=%v font=%v", theme.Dark(), theme.OpaqueWindow(), theme.UIFont())
	}

	prefs.ThemeMode = state.ThemeLight
	prefs.OpaqueWindow = false
	prefs.UIFontScale = state.UIFontScaleSmall
	if got := desktop.SyncThemeFromPrefs(prefs, true); got != mygo.ThemeLight {
		t.Fatalf("ThemeLight source = %q, want %q", got, mygo.ThemeLight)
	}
	if theme.Dark() || theme.OpaqueWindow() || theme.UIFont() != 12 {
		t.Fatalf("unexpected theme state after light/translucent/small sync: dark=%v opaque=%v font=%v", theme.Dark(), theme.OpaqueWindow(), theme.UIFont())
	}

	prefs.ThemeMode = state.ThemeSystem
	prefs.UIFontScale = state.UIFontScaleDefault
	if got := desktop.SyncThemeFromPrefs(prefs, true); got != mygo.ThemeSystem {
		t.Fatalf("ThemeSystem source = %q, want %q", got, mygo.ThemeSystem)
	}
	if !theme.Dark() || theme.UIFont() != 13 {
		t.Fatalf("unexpected theme state after system-dark sync: dark=%v font=%v", theme.Dark(), theme.UIFont())
	}
}

func TestDefaultNativeViewsRenderWithoutPanic(t *testing.T) {
	t.Cleanup(func() {
		theme.SetDark(false)
		theme.SetOpaqueWindow(false)
		theme.SetUIFontScale("")
		theme.SetNativeHeaderSupported(false)
	})

	app := state.New(state.Deps{DataDir: t.TempDir()})
	defer app.Close()

	var appliedScrollbar ui.ScrollbarStyle
	ttMain := ui.NewTester(func(c *ui.Context) {
		desktop.RenderDefaultMainView(c, app)
		if th := c.Theme(); th != nil {
			appliedScrollbar = th.ScrollbarStyle
		}
	}, 1240, 820)
	if appliedScrollbar.TrackWidth != design.ScrollBarW || appliedScrollbar.ThumbWidth != design.ScrollThumb {
		t.Errorf("RenderDefaultMainView did not apply theme scrollbar style: got %+v", appliedScrollbar)
	}
	ttMain.SetDark(true)
	_ = app.UpdatePrefs(func(p *state.UIPrefs) {
		p.OpaqueWindow = true
	})
	ttMain.SetDark(false)

	ttQuick := ui.NewTester(func(c *ui.Context) {
		desktop.RenderDefaultQuickNoteView(c, app, func() {})
	}, 560, 480)
	ttQuick.SetDark(true)
}

func TestBaseURLForAddr(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:5230": "http://127.0.0.1:5230",
		"0.0.0.0:5230":   "http://127.0.0.1:5230",
		":5230":          "http://127.0.0.1:5230",
		"[::1]:5230":     "http://[::1]:5230",
	}
	for in, want := range cases {
		if got := desktop.BaseURLForAddr(in); got != want {
			t.Errorf("BaseURLForAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProbeExistingServer(t *testing.T) {
	// 1. Valid Mote server
	moteTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/meta" {
			_ = json.NewEncoder(w).Encode(map[string]any{"app": "mote", "mode": "local"})
			return
		}
		http.NotFound(w, r)
	}))
	defer moteTS.Close()

	addr := strings.TrimPrefix(moteTS.URL, "http://")
	gotURL, ok := desktop.ProbeExistingServer(context.Background(), addr)
	if !ok || gotURL != moteTS.URL {
		t.Fatalf("expected existing mote server detected, got ok=%v url=%q", ok, gotURL)
	}

	// 2. Non-Mote server on port -> must return false
	otherTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"app": "other"})
	}))
	defer otherTS.Close()

	if _, ok := desktop.ProbeExistingServer(context.Background(), strings.TrimPrefix(otherTS.URL, "http://")); ok {
		t.Fatal("expected non-mote server to return ok=false")
	}
}

func TestTrayIconPNGAndHideOnCloseDecision(t *testing.T) {
	iconBytes := desktop.BuildTrayIconPNG()
	if len(iconBytes) == 0 {
		t.Fatal("expected non-empty tray icon PNG")
	}
	img, err := png.Decode(bytes.NewReader(iconBytes))
	if err != nil {
		t.Fatalf("png.Decode tray icon: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("expected 32x32 tray icon, got %dx%d", b.Dx(), b.Dy())
	}

	// Verify pure monochrome macOS template PNG invariants:
	// transparent corners, pure black RGB on all painted pixels, and bold opaque silhouette.
	b := img.Bounds()
	for _, pt := range [][2]int{{0, 0}, {31, 0}, {0, 31}, {31, 31}} {
		c := color.NRGBAModel.Convert(img.At(pt[0], pt[1])).(color.NRGBA)
		if c.A != 0 {
			t.Errorf("tray icon corner (%d,%d) alpha = %d, want 0", pt[0], pt[1], c.A)
		}
	}
	opaquePixels := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A > 0 && (c.R != 0 || c.G != 0 || c.B != 0) {
				t.Fatalf("tray icon template pixel (%d,%d) must be monochrome black, got RGB=(%d,%d,%d)", x, y, c.R, c.G, c.B)
			}
			if c.A == 255 {
				opaquePixels++
			}
		}
	}
	if opaquePixels < 80 {
		t.Fatalf("expected substantial opaque 4-bar Mind Flow silhouette, got only %d opaque pixels", opaquePixels)
	}
	// Verify all 4 Mind Flow vertical bars render at their expected horizontal centers
	// (bar 1 softer alpha, bars 2-4 crisp opaque monochrome template pixels).
	bar1 := color.NRGBAModel.Convert(img.At(7, 18)).(color.NRGBA)
	bar2 := color.NRGBAModel.Convert(img.At(13, 14)).(color.NRGBA)
	bar3 := color.NRGBAModel.Convert(img.At(19, 17)).(color.NRGBA)
	bar4 := color.NRGBAModel.Convert(img.At(25, 15)).(color.NRGBA)
	if bar1.A < 100 || bar1.A >= 200 {
		t.Errorf("tray icon bar 1 alpha = %d, want soft monochrome alpha in [100,199]", bar1.A)
	}
	for i, c := range []color.NRGBA{bar2, bar3, bar4} {
		if c.A != 255 {
			t.Errorf("tray icon bar %d alpha = %d, want 255", i+2, c.A)
		}
	}

	if !desktop.ShouldSetRuntimeDockIcon(true, false) {
		t.Fatal("expected runtime Dock icon injection when running unpackaged on macOS")
	}
	if desktop.ShouldSetRuntimeDockIcon(true, true) {
		t.Fatal("must NOT override packaged .app bundle Dock icon")
	}
	if desktop.ShouldSetRuntimeDockIcon(false, false) {
		t.Fatal("must NOT call macOS Dock icon API on platforms without a Dock")
	}

	if !desktop.ShouldHideOnClose(true, false, true, false) {
		t.Fatal("expected hide when hideOnClose=true and tray available")
	}
	if !desktop.ShouldHideOnClose(true, false, false, true) {
		t.Fatal("expected hide on macOS dock even if tray unavailable")
	}
	if desktop.ShouldHideOnClose(true, true, true, true) {
		t.Fatal("must NOT hide when actively quitting")
	}
	if desktop.ShouldHideOnClose(false, false, true, true) {
		t.Fatal("must NOT hide when hideOnClose=false")
	}
	if desktop.ShouldHideOnClose(true, false, false, false) {
		t.Fatal("must NOT hide when neither tray nor dock is available")
	}
}

type fakeShortcutBackend struct {
	registered map[string]bool
	failOn     string
}

func (f *fakeShortcutBackend) Register(acc string, _ func()) error {
	if acc == f.failOn {
		return errors.New("hotkey already taken")
	}
	f.registered[acc] = true
	return nil
}

func (f *fakeShortcutBackend) Unregister(acc string) {
	delete(f.registered, acc)
}

func (f *fakeShortcutBackend) UnregisterAll() {
	clear(f.registered)
}

func TestShortcutManagerApplyAndRollback(t *testing.T) {
	backend := &fakeShortcutBackend{
		registered: make(map[string]bool),
		failOn:     "Bad+Combo",
	}
	mgr := desktop.NewShortcutManager(backend)

	if err := mgr.Apply("Alt+Space", func() {}); err != nil {
		t.Fatalf("initial Apply: %v", err)
	}
	if mgr.Current() != "Alt+Space" || !backend.registered["Alt+Space"] {
		t.Fatalf("expected Alt+Space registered, got current=%q map=%v", mgr.Current(), backend.registered)
	}

	// Failing hot-swap rolls back to previous shortcut.
	if err := mgr.Apply("Bad+Combo", nil); err == nil {
		t.Fatal("expected failure on Bad+Combo")
	}
	if mgr.Current() != "Alt+Space" || !backend.registered["Alt+Space"] {
		t.Fatalf("expected rollback to Alt+Space, got current=%q map=%v", mgr.Current(), backend.registered)
	}

	// Successful hot-swap unregisters old and registers new.
	if err := mgr.Apply("CmdOrCtrl+Shift+N", nil); err != nil {
		t.Fatalf("hot-swap Apply: %v", err)
	}
	if mgr.Current() != "CmdOrCtrl+Shift+N" || backend.registered["Alt+Space"] || !backend.registered["CmdOrCtrl+Shift+N"] {
		t.Fatalf("unexpected state after hot-swap: current=%q map=%v", mgr.Current(), backend.registered)
	}

	// Disabling shortcut with "" cleanly unregisters the active shortcut.
	if err := mgr.Apply("", nil); err != nil {
		t.Fatalf("disable Apply(\"\"): %v", err)
	}
	if mgr.Current() != "" || len(backend.registered) != 0 {
		t.Fatalf("expected disabled state after Apply(\"\"): current=%q map=%v", mgr.Current(), backend.registered)
	}

	// Re-enabling after disable works cleanly.
	if err := mgr.Apply("Alt+Shift+Q", nil); err != nil {
		t.Fatalf("re-enable Apply: %v", err)
	}
	if mgr.Current() != "Alt+Shift+Q" || !backend.registered["Alt+Shift+Q"] {
		t.Fatalf("expected re-enabled Alt+Shift+Q: current=%q map=%v", mgr.Current(), backend.registered)
	}

	mgr.UnregisterAll()
	if mgr.Current() != "" || len(backend.registered) != 0 {
		t.Fatalf("expected empty state after UnregisterAll: current=%q map=%v", mgr.Current(), backend.registered)
	}
}

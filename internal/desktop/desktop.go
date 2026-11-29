package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

const (
	// QuickNoteShortcut is the default global accelerator (Option+Space on macOS, Alt+Space elsewhere).
	QuickNoteShortcut = config.DefaultQuickNoteHotkey
)

// Options configures the pure native MyGo GPU desktop shell.
type Options struct {
	DataDir        string
	BaseURL        string
	ExternalSSEURL string
	Version        string
	Logger         *slog.Logger
	NoteOps        *noteops.Service
	BlobService    *blob.Service
	Broker         *events.Broker
	SettingsStore  *config.DesktopSettingsStore
	AppState            *state.AppState
	MainView            func(c *ui.Context)
	QuickNoteView       func(c *ui.Context)
	BindQuickNoteCloser func(closeWin func())
	OnQuickNoteShown    func()
	OnShutdown          func()
}

// BuildMainWindowOptions returns the canonical Quiet.md pure native GPU WindowOptions
// for the main Mote desktop window (zero WebView / zero URL).
func BuildMainWindowOptions(content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:                "Mote",
		Content:              content,
		Width:                1240,
		Height:               820,
		MinWidth:             780,
		MinHeight:            540,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 26, Y: 31},
		Vibrancy:             mygo.VibrancySidebar,
		BackgroundColor:      "light-dark(#eff0f1, #1c1c1c)",
		StateKey:             "main",
	}
}

// BuildQuickNoteWindowOptions returns the canonical pure native GPU WindowOptions
// for the floating Quick Note capture scratchpad (zero WebView / zero URL).
func BuildQuickNoteWindowOptions(content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:                "Quick Note — Mote",
		Content:              content,
		Width:                560,
		Height:               480,
		MinWidth:             420,
		MinHeight:            340,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 18},
		Vibrancy:             mygo.VibrancySidebar,
		CornerRadius:         16,
		AlwaysOnTop:          true,
		BackgroundColor:      "light-dark(#ffffff, #1c1c1c)",
		StateKey:             "quick-note",
	}
}

// ShortcutBackend abstracts global shortcut registration for testability.
type ShortcutBackend interface {
	Register(acc string, fn func()) error
	Unregister(acc string)
	UnregisterAll()
}

type mygoShortcutBackend struct{}

func (mygoShortcutBackend) Register(acc string, fn func()) error {
	return mygo.GlobalShortcut.Register(acc, fn)
}

func (mygoShortcutBackend) Unregister(acc string) {
	mygo.GlobalShortcut.Unregister(acc)
}

func (mygoShortcutBackend) UnregisterAll() {
	mygo.GlobalShortcut.UnregisterAll()
}

// ShortcutManager manages live global Quick Note shortcut registration with safe rollback on failure.
type ShortcutManager struct {
	mu      sync.Mutex
	backend ShortcutBackend
	current string
	handler func()
}

// NewShortcutManager constructs a ShortcutManager backed by backend (defaults to mygo.GlobalShortcut).
func NewShortcutManager(backend ShortcutBackend) *ShortcutManager {
	if backend == nil {
		backend = mygoShortcutBackend{}
	}
	return &ShortcutManager{backend: backend}
}

// Current returns the currently registered accelerator string (or empty if none).
func (m *ShortcutManager) Current() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current
}

// Apply registers accelerator with handler, replacing any previously registered accelerator.
// If registration fails, the previous accelerator is restored automatically.
func (m *ShortcutManager) Apply(accelerator string, handler func()) error {
	hk, err := config.ValidateQuickNoteHotkey(accelerator)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if handler != nil {
		m.handler = handler
	}
	fn := m.handler
	if fn == nil {
		return fmt.Errorf("shortcut handler is required")
	}
	if m.current == hk {
		return nil
	}

	prev := m.current
	if prev != "" {
		m.backend.Unregister(prev)
	}
	if err := m.backend.Register(hk, fn); err != nil {
		if prev != "" {
			_ = m.backend.Register(prev, fn)
		}
		return fmt.Errorf("register global shortcut %q: %w", hk, err)
	}
	m.current = hk
	return nil
}

// UnregisterAll clears all registered shortcuts.
func (m *ShortcutManager) UnregisterAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.backend.UnregisterAll()
	m.current = ""
}

// ShouldHideOnClose determines whether clicking the main window's close button should
// hide the window in the background instead of closing/destroying it.
// Hiding is only allowed when hideOnClose is enabled, the app is not actively quitting,
// and the user has a way to re-open the window (system tray or macOS Dock).
func ShouldHideOnClose(hideOnClose, quitting, trayAvailable, hasDock bool) bool {
	if quitting || !hideOnClose {
		return false
	}
	return trayAvailable || hasDock
}

// BuildTrayIconPNG renders a crisp 32x32 Retina monochrome template PNG icon for the system tray / menu bar.
// macOS tints template icons (IconIsTemplate=true) automatically for light and dark menu bars.
func BuildTrayIconPNG() []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	black := color.NRGBA{R: 0, G: 0, B: 0, A: 255}

	// Draw a clean rounded-square border (4..27) representing a quiet notebook page.
	for y := 4; y <= 27; y++ {
		for x := 4; x <= 27; x++ {
			inCorner := (x <= 5 || x >= 26) && (y <= 5 || y >= 26)
			if inCorner {
				continue
			}
			isBorder := x == 4 || x == 5 || x == 26 || x == 27 || y == 4 || y == 5 || y == 26 || y == 27
			if isBorder {
				img.SetNRGBA(x, y, black)
			}
		}
	}

	// Draw a crisp geometric "M" monogram centered inside (x: 10..21, y: 10..21).
	for y := 10; y <= 21; y++ {
		img.SetNRGBA(10, y, black)
		img.SetNRGBA(11, y, black)
		img.SetNRGBA(20, y, black)
		img.SetNRGBA(21, y, black)
	}
	for step := 0; step <= 5; step++ {
		y := 11 + step
		lx := 11 + step
		rx := 20 - step
		img.SetNRGBA(lx, y, black)
		img.SetNRGBA(lx+1, y, black)
		img.SetNRGBA(rx, y, black)
		img.SetNRGBA(rx-1, y, black)
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// ProbeExistingServer checks whether a local Mote server is already responding on addr
// by querying GET /api/v1/meta and verifying app == "mote".
func ProbeExistingServer(ctx context.Context, addr string) (string, bool) {
	baseURL := BaseURLForAddr(addr)
	probeCtx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, baseURL+"/api/v1/meta", nil)
	if err != nil {
		return "", false
	}
	client := &http.Client{Timeout: 600 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var meta struct {
		App string `json:"app"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if err != nil || json.Unmarshal(body, &meta) != nil {
		return "", false
	}
	if meta.App != "mote" {
		return "", false
	}
	return baseURL, true
}

// BaseURLForAddr converts a listen address (e.g. "127.0.0.1:5230", ":5230", "[::1]:5230")
// into a reachable local HTTP base URL.
func BaseURLForAddr(addr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		clean := strings.TrimRight(strings.TrimSpace(addr), "/")
		if strings.HasPrefix(clean, "http://") || strings.HasPrefix(clean, "https://") {
			return clean
		}
		return "http://" + clean
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// ThemeSourceForMode maps a persisted Mote ThemeMode onto the native MyGo ThemeSource.
func ThemeSourceForMode(mode state.ThemeMode) mygo.ThemeSource {
	switch mode {
	case state.ThemeLight:
		return mygo.ThemeLight
	case state.ThemeDark:
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}

// SyncThemeFromPrefs applies persisted UIPrefs (theme mode, opaque window, UI font scale)
// into internal/theme using systemDark when ThemeMode is ThemeSystem, and returns the
// matching mygo.ThemeSource for native window chrome / vibrancy synchronization.
func SyncThemeFromPrefs(prefs state.UIPrefs, systemDark bool) mygo.ThemeSource {
	src := ThemeSourceForMode(prefs.ThemeMode)
	dark := systemDark
	switch src {
	case mygo.ThemeLight:
		dark = false
	case mygo.ThemeDark:
		dark = true
	}
	theme.SetDark(dark)
	theme.SetOpaqueWindow(prefs.OpaqueWindow)
	scale := state.NormalizeUIFontScale(prefs.UIFontScale)
	if scale == state.UIFontScaleDefault {
		theme.SetUIFontScale("")
	} else {
		theme.SetUIFontScale(scale)
	}
	return src
}

// RenderDefaultMainView draws the fallback Quiet.md pure-MyGo workspace shell
// when Options.MainView is not provided.
func RenderDefaultMainView(c *ui.Context, app *state.AppState) {
	prefs := state.DefaultUIPrefs()
	var snap state.WorkspaceSnapshot
	if app != nil {
		prefs = app.Prefs()
		snap = app.Snapshot()
	}
	prefs.ApplyToTheme(c)
	theme.SetNativeHeaderSupported(c.Vibrancy())

	if c.Vibrancy() && !theme.OpaqueWindow() {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(theme.WindowBg())
	}

	bar := c.TitleBar()
	sidebarWidth := prefs.SidebarWidth
	if sidebarWidth <= 0 {
		sidebarWidth = theme.SidebarWidth
	}

	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		// Left frameless sidebar surface
		sidebar := ui.Column(c).
			Width(sidebarWidth).
			Padding(max(bar.Bottom+12, 44), 14, 16, 14).
			Gap(10)
		if !c.Vibrancy() || theme.OpaqueWindow() {
			sidebar.Background(theme.WindowBg())
		}
		sidebar.Children(func() {
			ui.Row(c).Height(24).DragWindow().Children(func() {
				ui.Text(c, "Mote").
					Font(theme.UIFamily()).
					FontSize(15).
					FontWeight(600).
					TextColor(theme.SidebarTextOn())
			})
			ui.Text(c, fmt.Sprintf("Notes  %d", len(snap.Notes))).
				Font(theme.UIFamily()).
				FontSize(theme.UIFont()).
				TextColor(theme.TextCaption())
			ui.Text(c, fmt.Sprintf("Folders  %d", len(snap.Folders))).
				Font(theme.UIFamily()).
				FontSize(theme.UIFont()).
				TextColor(theme.TextCaption())
			ui.Text(c, fmt.Sprintf("Canvases  %d", len(snap.Whiteboards))).
				Font(theme.UIFamily()).
				FontSize(theme.UIFont()).
				TextColor(theme.TextCaption())
			ui.Text(c, fmt.Sprintf("Templates  %d", len(snap.Templates))).
				Font(theme.UIFamily()).
				FontSize(theme.UIFont()).
				TextColor(theme.TextCaption())
		})

		// Right quiet paper canvas
		ui.Column(c).
			Grow(1).
			Background(theme.BgBody()).
			Shadow(-1, 0, 6, 0, theme.ShadowColor()).
			Children(func() {
				// Draggable top titlebar band
				ui.Row(c).Height(max(bar.Height, 40)).Padding(0, 20, 0, 20).DragWindow()

				// Centered Quiet.md paper skeleton
				ui.Column(c).
					Grow(1).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Padding(32).
					Gap(10).
					Children(func() {
						ui.Text(c, "Mote Native GPU").
							Font(theme.UIFamily()).
							FontSize(22).
							FontWeight(500).
							TextColor(theme.Text())
						ui.Text(c, "Pure Go + MyGo GPU Desktop Foundation").
							Font(theme.UIFamily()).
							FontSize(14).
							TextColor(theme.TextCaption())
					})
			})
	})
}

// RenderDefaultQuickNoteView draws the fallback pure-MyGo Quick Note window
// when Options.QuickNoteView is not provided.
func RenderDefaultQuickNoteView(c *ui.Context, app *state.AppState, closeWin func()) {
	prefs := state.DefaultUIPrefs()
	if app != nil {
		prefs = app.Prefs()
	}
	prefs.ApplyToTheme(c)
	theme.SetNativeHeaderSupported(c.Vibrancy())
	c.Root().Background(theme.BgBody())

	bar := c.TitleBar()
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).
			Height(max(bar.Height, 40)).
			Padding(0, 16, 0, max(bar.Left+12, 76)).
			AlignItems(ui.Center).
			DragWindow().
			Children(func() {
				ui.Text(c, "Quick Note").
					Font(theme.UIFamily()).
					FontSize(14).
					FontWeight(500).
					TextColor(theme.Text())
				ui.Spacer(c)
				if closeWin != nil && ui.Button(c, "Close").Clicked() {
					closeWin()
				}
			})

		ui.Column(c).
			Grow(1).
			Padding(20).
			Gap(8).
			Children(func() {
				ui.Text(c, "Quick Note (Native GPU Window)").
					Font(theme.UIFamily()).
					FontSize(15).
					TextColor(theme.TextCaption())
			})
	})
}

// Run launches the pure native MyGo GPU desktop application on the main OS thread.
// Must be called from the main goroutine.
func Run(opts Options) error {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	settingsStore := opts.SettingsStore
	if settingsStore == nil {
		settingsStore = config.NewDesktopSettingsStore(config.Defaults())
	}

	appState := opts.AppState
	ownsState := false
	if appState == nil {
		appState = state.New(state.Deps{
			DataDir:        opts.DataDir,
			NoteOps:        opts.NoteOps,
			BlobService:    opts.BlobService,
			Broker:         opts.Broker,
			Settings:       settingsStore,
			ExternalSSEURL: opts.ExternalSSEURL,
			Logger:         logger,
		})
		ownsState = true
	}

	mainViewFn := opts.MainView
	if mainViewFn == nil {
		mainViewFn = func(c *ui.Context) {
			RenderDefaultMainView(c, appState)
		}
	}
	quickNoteViewFn := opts.QuickNoteView

	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
			if ownsState {
				appState.Close()
			}
			if opts.OnShutdown != nil {
				opts.OnShutdown()
			}
		})
	}
	defer shutdown()

	mygo.App.SetName("Mote")
	if opts.Version != "" {
		mygo.App.SetVersion(opts.Version)
	}

	var (
		mu              sync.Mutex
		mainWin         *mygo.Window
		quickWin        *mygo.Window
		tray            *mygo.Tray
		unsubTheme      func()
		lastThemeSource mygo.ThemeSource
		trayAvailable   atomic.Bool
		quitting        atomic.Bool
		hasDock         = runtime.GOOS == "darwin"
		shortcutMgr     = NewShortcutManager(mygoShortcutBackend{})
	)

	syncNativeThemeSource := func() {
		src := ThemeSourceForMode(appState.Prefs().ThemeMode)
		mu.Lock()
		changed := src != lastThemeSource
		if changed {
			lastThemeSource = src
		}
		mu.Unlock()
		if changed {
			mygo.Theme.SetSource(src)
		}
	}

	openMainWindow := func() *mygo.Window {
		mu.Lock()
		existing := mainWin
		mu.Unlock()
		if existing != nil && !existing.IsDestroyed() {
			existing.Show()
			existing.Focus()
			return existing
		}

		w := mygo.NewWindow(BuildMainWindowOptions(ui.View(func(c *ui.Context) {
			mainViewFn(c)
			syncNativeThemeSource()
		})))
		unsubInv := appState.AddInvalidateListener(func() {
			if !w.IsDestroyed() {
				w.Invalidate()
			}
		})
		w.OnEnterFullScreen(func() {
			if theme.SetFullscreen(true) && !w.IsDestroyed() {
				w.Invalidate()
			}
		})
		w.OnLeaveFullScreen(func() {
			if theme.SetFullscreen(false) && !w.IsDestroyed() {
				w.Invalidate()
			}
		})
		w.OnClose(func(e *mygo.CloseEvent) {
			cur := settingsStore.Get()
			if ShouldHideOnClose(cur.HideOnClose, quitting.Load(), trayAvailable.Load(), hasDock) {
				e.PreventDefault()
				w.Hide()
			}
		})
		w.OnClosed(func() {
			unsubInv()
			theme.SetFullscreen(false)
			mu.Lock()
			if mainWin == w {
				mainWin = nil
			}
			mu.Unlock()
		})
		mu.Lock()
		mainWin = w
		mu.Unlock()
		return w
	}

	toggleQuickNote := func() {
		mu.Lock()
		existing := quickWin
		mu.Unlock()

		if existing != nil && !existing.IsDestroyed() {
			if existing.IsVisible() && existing.IsFocused() {
				existing.Hide()
				return
			}
			if opts.OnQuickNoteShown != nil {
				opts.OnQuickNoteShown()
			}
			existing.Show()
			existing.Focus()
			existing.Invalidate()
			return
		}

		var w *mygo.Window
		closeWin := func() {
			if w != nil && !w.IsDestroyed() {
				w.Hide()
			}
		}
		if opts.BindQuickNoteCloser != nil {
			opts.BindQuickNoteCloser(closeWin)
		}
		if opts.OnQuickNoteShown != nil {
			opts.OnQuickNoteShown()
		}
		w = mygo.NewWindow(BuildQuickNoteWindowOptions(ui.View(func(c *ui.Context) {
			if quickNoteViewFn != nil {
				quickNoteViewFn(c)
			} else {
				RenderDefaultQuickNoteView(c, appState, closeWin)
			}
			syncNativeThemeSource()
		})))
		unsubInv := appState.AddInvalidateListener(func() {
			if !w.IsDestroyed() {
				w.Invalidate()
			}
		})
		w.OnClosed(func() {
			unsubInv()
			mu.Lock()
			if quickWin == w {
				quickWin = nil
			}
			mu.Unlock()
		})
		mu.Lock()
		quickWin = w
		mu.Unlock()
		w.Focus()
	}

	requestQuit := func() {
		quitting.Store(true)
		mygo.App.Quit()
	}

	mygo.App.WhenReady(func() {
		src := SyncThemeFromPrefs(appState.Prefs(), mygo.Theme.IsDark())
		mu.Lock()
		lastThemeSource = src
		mu.Unlock()
		mygo.Theme.SetSource(src)

		offTheme := mygo.Theme.OnUpdated(func() {
			SyncThemeFromPrefs(appState.Prefs(), mygo.Theme.IsDark())
			appState.Invalidate()
		})
		mu.Lock()
		unsubTheme = offTheme
		mu.Unlock()

		appState.Start(context.Background())

		trayMenu := mygo.NewMenu([]*mygo.MenuItem{
			{
				ID:    "open-main",
				Label: "Open Mote",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					openMainWindow()
				},
			},
			{
				ID:    "quick-note",
				Label: "Quick Note",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					toggleQuickNote()
				},
			},
			mygo.Separator(),
			{
				ID:    "quit",
				Label: "Quit",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					requestQuit()
				},
			},
		})
		t, err := mygo.NewTray(mygo.TrayOptions{
			Icon:           BuildTrayIconPNG(),
			IconIsTemplate: true,
			ToolTip:        "Mote",
			Menu:           trayMenu,
		})
		if err != nil {
			logger.Warn("failed to initialize system tray; falling back to standard window lifecycle", "error", err)
		} else {
			mu.Lock()
			tray = t
			mu.Unlock()
			trayAvailable.Store(true)
		}

		openMainWindow()

		initial := settingsStore.Get()
		hotkey := initial.QuickNoteHotkey
		if hotkey == "" {
			hotkey = QuickNoteShortcut
		}
		if err := shortcutMgr.Apply(hotkey, toggleQuickNote); err != nil {
			logger.Warn("failed to register global Quick Note shortcut",
				"shortcut", hotkey,
				"error", err,
			)
		} else {
			logger.Info("registered global Quick Note shortcut", "shortcut", hotkey)
		}

		// Live-apply hotkey changes made via PATCH /api/v1/desktop/settings or native settings without restarting.
		settingsStore.SetOnApply(func(prev, next config.DesktopSettings) error {
			if next.QuickNoteHotkey != prev.QuickNoteHotkey {
				if err := shortcutMgr.Apply(next.QuickNoteHotkey, toggleQuickNote); err != nil {
					logger.Warn("failed to update global Quick Note shortcut",
						"from", prev.QuickNoteHotkey,
						"to", next.QuickNoteHotkey,
						"error", err,
					)
					return err
				}
				logger.Info("updated global Quick Note shortcut", "shortcut", next.QuickNoteHotkey)
			}
			return nil
		})
	})

	if hasDock {
		mygo.App.OnActivate(func(hasVisibleWindows bool) {
			if !hasVisibleWindows {
				openMainWindow()
			}
		})
	}

	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		quitting.Store(true)
	})

	mygo.App.OnQuit(func() {
		settingsStore.SetOnApply(nil)
		shortcutMgr.UnregisterAll()
		mu.Lock()
		t := tray
		tray = nil
		offTheme := unsubTheme
		unsubTheme = nil
		mu.Unlock()
		if offTheme != nil {
			offTheme()
		}
		if t != nil {
			t.Destroy()
		}
		shutdown()
	})

	return mygo.App.Run()
}

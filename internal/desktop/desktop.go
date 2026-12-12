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
	"math"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/updater"
)

func shouldWakeMainWindow(scope state.InvalidateScope) bool {
	return scope != state.InvalidateQuickNote
}

func shouldWakeQuickNoteWindow(scope state.InvalidateScope, targetID string) bool {
	switch scope {
	case state.InvalidateAll, state.InvalidateQuickNote, state.InvalidateAppearance, state.InvalidateBitmap:
		return true
	case state.InvalidateNote:
		return targetID == ""
	default:
		return false
	}
}

const (
	// QuickNoteShortcut is the default global accelerator (Option+Space on macOS, Alt+Space elsewhere).
	QuickNoteShortcut = config.DefaultQuickNoteHotkey
)

// Options configures the pure native MyGo GPU desktop shell.
type Options struct {
	DataDir              string
	BaseURL              string
	ExternalSSEURL       string
	Version              string
	Logger               *slog.Logger
	NoteOps              *noteops.Service
	BlobService          *blob.Service
	Broker               *events.Broker
	SettingsStore        *config.DesktopSettingsStore
	AppState             *state.AppState
	MainView                        func(c *ui.Context)
	BindMainHTMLRenderer            func(fn func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool)
	BindMainHTMLPool                func(pool *HTMLBlockPool)
	BindMainWindow                  func(win *mygo.Window, invalidate func(), shared *SharedHTMLPoolResources)
	BindFocusMainWindow             func(focusFn func())
	BindPinnedHTMLStateRenderer     func(fn func(noteID string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool)
	BindExternalMDHTMLStateRenderer func(fn func(filePath string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool)
	IsMainGlassOverlayActive        func() bool
	QuickNoteView                   func(c *ui.Context)
	BindQuickNoteCloser             func(closeWin func())
	OnQuickNoteShown                func()
	OnQuickNoteHidden               func()
	OnMainWindowHide                func()
	BuildPinnedNoteView             func(noteID string, hooks PinnedNoteHooks) func(c *ui.Context)
	BindPinNoteOpener               func(pinFn func(noteID string))
	BindPinnedCloser                func(closeAllFn func())
	BuildExternalMDView             func(filePath string, hooks ExternalMDHooks) func(c *ui.Context)
	InitialMarkdownFiles            []string
	OnOpenURL                       func(rawURL string)
	FocusMainNote                   func(noteID string)
	BindRelaunch                    func(relaunchFn func(targetPath string, flavor updater.InstallFlavor))
	OnGlobalHotkeyError             func(errMsg string)
	OnShutdown                      func()
}

// MainWindowTrafficLightPosition returns the native macOS traffic-light origin
// centered inside the 54pt HeaderH, accounting for the 10pt outer Liquid Glass island inset.
func MainWindowTrafficLightPosition(_ theme.SurfacePreset) mygo.Point {
	return mygo.Point{X: 26, Y: 31}
}

// BuildMainWindowOptions returns the canonical Mote pure native GPU WindowOptions
// for the main Mote desktop window (zero WebView / zero URL).
func BuildMainWindowOptions(content mygo.Content) mygo.WindowOptions {
	tlPos := MainWindowTrafficLightPosition(theme.SurfaceGlass)
	return mygo.WindowOptions{
		Title:                "Mote",
		Content:              content,
		Width:                1240,
		Height:               820,
		MinWidth:             780,
		MinHeight:            540,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &tlPos,
		Vibrancy:             mygo.VibrancyGlass,
		BackgroundColor:      "light-dark(#d8e6f8, #0f172a)",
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
		Vibrancy:             mygo.VibrancyGlass,
		CornerRadius:         20,
		AlwaysOnTop:          true,
		BackgroundColor:      "light-dark(#f5f9ff, #141a28)",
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
// Passing an empty accelerator ("") unregisters any active global shortcut and disables it.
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
	if hk == "" {
		if m.current != "" {
			m.backend.Unregister(m.current)
			m.current = ""
		}
		return nil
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

// ShouldSetRuntimeDockIcon reports whether Mote should inject its embedded PNG
// into the macOS Dock at runtime (unpackaged `go run` / standalone binary runs).
// Packaged .app bundles already supply the full multi-resolution AppIcon.icns.
func ShouldSetRuntimeDockIcon(hasDock, isPackaged bool) bool {
	return hasDock && !isPackaged
}

type trayVec2 struct{ x, y float64 }

func traySDRoundBox(p, c, b trayVec2, r float64) float64 {
	qx := math.Abs(p.x-c.x) - b.x + r
	qy := math.Abs(p.y-c.y) - b.y + r
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

var (
	trayIconPNGOnce sync.Once
	trayIconPNGData []byte
)

// BuildTrayIconPNG renders a crisp 32x32 Retina monochrome template PNG icon for the
// system tray / menu bar matching Mote's 4-bar Mind Flow brand mark.
// macOS tints template icons (IconIsTemplate=true) automatically for light and dark menu bars.
func BuildTrayIconPNG() []byte {
	trayIconPNGOnce.Do(func() {
		trayIconPNGData = renderTrayIconPNG()
	})
	return trayIconPNGData
}

func renderTrayIconPNG() []byte {
	const (
		size = 32
		ss   = 4 // 4x4 supersampling for smooth Retina antialiasing
	)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	type trayPill struct {
		cx, cy float64
		hx, hy float64
		alpha  float64
	}
	// Proportions mirrored from Mote's P3 Mind Flow icon (4 rounded vertical capsules,
	// equal 3.6px width and 2.4px gaps, centered optically at (16, 16)):
	// - Bar 1 (left muted stone bar) uses softer alpha (0.52) to preserve tonal hierarchy in monochrome template mode.
	// - Bars 2 & 3 (tall hero anchor bars) and Bar 4 (right active accent bar) render at full opacity (1.0).
	pills := []trayPill{
		{cx: 7.0, cy: 18.2, hx: 1.8, hy: 5.0, alpha: 0.52},
		{cx: 13.0, cy: 14.6, hx: 1.8, hy: 9.6, alpha: 1.0},
		{cx: 19.0, cy: 17.4, hx: 1.8, hy: 9.6, alpha: 1.0},
		{cx: 25.0, cy: 14.8, hx: 1.8, hy: 5.0, alpha: 1.0},
	}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var alphaAcc float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					p := trayVec2{
						x: float64(x) + (float64(sx)+0.5)/float64(ss),
						y: float64(y) + (float64(sy)+0.5)/float64(ss),
					}
					for _, bar := range pills {
						if traySDRoundBox(p, trayVec2{bar.cx, bar.cy}, trayVec2{bar.hx, bar.hy}, bar.hx) <= 0 {
							alphaAcc += bar.alpha
							break
						}
					}
				}
			}
			a := uint8(math.Round((alphaAcc / float64(ss*ss)) * 255.0))
			if a > 0 {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: a})
			}
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// ProbeExistingServer checks whether a local Mote server is already responding on addr
// by querying GET /api/v1/meta and verifying app == "mote".
func ProbeExistingServer(ctx context.Context, addr string) (string, bool) {
	return ProbeExistingServerForDataDir(ctx, addr, "")
}

// ProbeExistingServerForDataDir checks whether a local Mote server is already responding on addr
// and (when expectedDataDir is non-empty) verifies its reported data_dir matches expectedDataDir.
func ProbeExistingServerForDataDir(ctx context.Context, addr, expectedDataDir string) (string, bool) {
	baseURL := BaseURLForAddr(addr)
	probeCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, baseURL+"/api/v1/meta", nil)
	if err != nil {
		return "", false
	}
	client := &http.Client{Timeout: 150 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var meta struct {
		App     string `json:"app"`
		DataDir string `json:"data_dir"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if err != nil || json.Unmarshal(body, &meta) != nil {
		return "", false
	}
	if meta.App != "mote" {
		return "", false
	}
	if strings.TrimSpace(expectedDataDir) != "" && strings.TrimSpace(meta.DataDir) != "" {
		if !config.SameDataDirPath(meta.DataDir, expectedDataDir) {
			return "", false
		}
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

// RenderDefaultMainView draws the fallback Mote pure-MyGo workspace shell
// when Options.MainView is not provided.
func RenderDefaultMainView(c *ui.Context, app *state.AppState) {
	prefs := state.DefaultUIPrefs()
	var snap state.WorkspaceSnapshot
	if app != nil {
		prefs = app.Prefs()
		snap = app.Snapshot()
	}
	prefs.ApplyToTheme(c)
	design.ApplyThemeScrollbar(c)
	opaque := theme.OpaqueWindow() || c.Preferences().ReduceTransparency
	theme.SetNativeHeaderSupported(c.Vibrancy() && !opaque)

	if c.Vibrancy() && !opaque {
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
		if !c.Vibrancy() || opaque {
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
			ui.Text(c, fmt.Sprintf("Collections  %d", len(snap.Databases))).
				Font(theme.UIFamily()).
				FontSize(theme.UIFont()).
				TextColor(theme.TextCaption())
		})

		// Right calm paper canvas
		ui.Column(c).
			Grow(1).
			Background(theme.BgBody()).
			Shadow(-1, 0, 6, 0, theme.ShadowColor()).
			Children(func() {
				// Draggable top titlebar band
				ui.Row(c).Height(max(bar.Height, 40)).Padding(0, 20, 0, 20).DragWindow()

				// Centered Mote paper skeleton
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
	design.ApplyThemeScrollbar(c)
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

	if err := mygo.Protocol.Handle(VaultAssetScheme, NewVaultAssetHandler(func() *blob.Service {
		if appState != nil {
			if svc := appState.BlobService(); svc != nil {
				return svc
			}
		}
		return opts.BlobService
	})); err != nil {
		logger.Warn("failed to register mote-asset protocol handler", "error", err)
	}

	mainViewFn := opts.MainView
	if mainViewFn == nil {
		mainViewFn = func(c *ui.Context) {
			RenderDefaultMainView(c, appState)
		}
	}
	quickNoteViewFn := opts.QuickNoteView

	var (
		mu              sync.Mutex
		mainWin         *mygo.Window
		mainWinVisible  *atomic.Bool
		mainWinStale    *atomic.Bool
		mainHTMLPool    *HTMLBlockPool
		quickWin        *mygo.Window
		quickWinVisible *atomic.Bool
		quickWinStale   *atomic.Bool
		tray            *mygo.Tray
		unsubTheme      func()
		lastThemeSource mygo.ThemeSource
		trayAvailable   atomic.Bool
		quitting        atomic.Bool
		hasDock         = runtime.GOOS == "darwin"
		shortcutMgr     = NewShortcutManager(mygoShortcutBackend{})
		shutdownOnce    sync.Once
		pinnedMgr       *PinnedWindowManager
		extMDMgr        *ExternalMDWindowManager
		sharedHTML      = NewSharedHTMLPoolResources()
		visTracker      = newVisibleNoteTracker(appState)
	)
	shouldPersistVisibleSlot := func(slotKey string) (string, bool) {
		nid := SlotKeyNoteID(slotKey)
		if nid == "" {
			return "", false
		}
		return nid, visTracker.Contains(nid)
	}
	shutdown := func() {
		shutdownOnce.Do(func() {
			mu.Lock()
			hp := mainHTMLPool
			mainHTMLPool = nil
			mu.Unlock()
			if hp != nil {
				hp.Close()
			}
			if opts.BindPinnedHTMLStateRenderer != nil {
				opts.BindPinnedHTMLStateRenderer(nil)
			}
			if opts.BindExternalMDHTMLStateRenderer != nil {
				opts.BindExternalMDHTMLStateRenderer(nil)
			}
			if opts.BindFocusMainWindow != nil {
				opts.BindFocusMainWindow(nil)
			}
			if opts.BindMainWindow != nil {
				opts.BindMainWindow(nil, nil, nil)
			}
			if extMDMgr != nil {
				extMDMgr.Shutdown()
			}
			if pinnedMgr != nil {
				pinnedMgr.Shutdown()
			}
			if sharedHTML != nil {
				sharedHTML.Close()
			}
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
	// Single-instance locking is already acquired in cmd/mote before opening SQLite or HTTP.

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
		existingVis := mainWinVisible
		existingStale := mainWinStale
		mu.Unlock()
		if existing != nil && !existing.IsDestroyed() {
			if existingVis != nil {
				existingVis.Store(true)
			}
			if existingStale != nil {
				existingStale.Store(false)
			}
			existing.Show()
			existing.Focus()
			existing.Invalidate()
			return existing
		}

		var (
			pool       *HTMLBlockPool
			winVisible atomic.Bool
			winStale   atomic.Bool
		)
		winOpts := BuildMainWindowOptions(ui.View(func(c *ui.Context) {
			winVisible.Store(true)
			winStale.Store(false)
			if pool != nil {
				pool.BeginFrame()
			}
			mainViewFn(c)
			if pool != nil {
				pool.EndFrame()
			}
			syncNativeThemeSource()
		}))
		w := mygo.NewWindow(winOpts)
		activeDataDir := strings.TrimSpace(appState.DataDir())
		if activeDataDir == "" {
			activeDataDir = strings.TrimSpace(opts.DataDir)
		}
		var workspaceHasHTML atomic.Bool
		var initialReconcileDone atomic.Bool
		var lastIncludesHidden atomic.Bool
		lastIncludesHidden.Store(appState.Snapshot().IncludesHidden)
		probeWorkspaceHTML := func(targetPool *HTMLBlockPool) {
			ops := appState.NoteOps()
			if ops == nil || targetPool == nil {
				return
			}
			go func() {
				pctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if has, err := ops.HasVisibleHTMLBlocks(pctx); err == nil && has {
					workspaceHasHTML.Store(true)
					targetPool.SchedulePrewarm()
				}
			}()
		}

		winVisible.Store(!winOpts.Hidden)
		unsubVis := bindWindowVisibility(w, &winVisible, func() {
			if winStale.Swap(false) && !w.IsDestroyed() {
				w.Invalidate()
			}
			if pool != nil && workspaceHasHTML.Load() {
				pool.SchedulePrewarm()
			}
		})
		var poolRef atomic.Pointer[HTMLBlockPool]
		poolReady := make(chan struct{})
		curCacheDir := ResolveHTMLSnapshotCacheDir(activeDataDir)
		invalidateMainWin := func() {
			if w.IsDestroyed() {
				return
			}
			if !winVisible.Load() {
				winStale.Store(true)
				return
			}
			w.Invalidate()
		}
		pool = NewHTMLBlockPool(w, invalidateMainWin, HTMLPoolConfig{
			SharedResources:      sharedHTML,
			UseSharedDiskStore:   true,
			ShouldPersistSlot:    shouldPersistVisibleSlot,
			IsWindowVisible:      winVisible.Load,
			IsGlassOverlayActive: opts.IsMainGlassOverlayActive,
			OnDiskLoaded: func(entryCount int) {
				<-poolReady
				p := poolRef.Load()
				if p == nil {
					return
				}
				if entryCount > 0 {
					workspaceHasHTML.Store(true)
					p.SchedulePrewarm()
					if vis, ready := visTracker.CloneIfReady(); ready {
						initialReconcileDone.Store(true)
						p.ReconcileVisibleNotes(vis)
					}
					return
				}
				initialReconcileDone.Store(true)
				probeWorkspaceHTML(p)
			},
		})
		poolRef.Store(pool)
		close(poolReady)
		if curCacheDir != "" {
			pool.SetDiskCacheDir(curCacheDir)
		} else {
			probeWorkspaceHTML(pool)
		}
		var cacheDirMu sync.Mutex
		unsubRef := appState.AddRefreshListener(func(snap state.WorkspaceSnapshot) {
			nextDataDir := strings.TrimSpace(appState.DataDir())
			nextCacheDir := ResolveHTMLSnapshotCacheDir(nextDataDir)
			cacheDirMu.Lock()
			switched := nextCacheDir != curCacheDir
			if switched {
				curCacheDir = nextCacheDir
			}
			cacheDirMu.Unlock()
			if switched {
				workspaceHasHTML.Store(false)
				initialReconcileDone.Store(false)
				pool.SetDiskCacheDir(nextCacheDir)
				if nextCacheDir == "" {
					probeWorkspaceHTML(pool)
				}
			}
			prevHidden := lastIncludesHidden.Swap(snap.IncludesHidden)
			if prevHidden && !snap.IncludesHidden {
				// Hidden Space was just locked: immediately drop any memory-only snapshots from RAM.
				pool.ClearMemoryOnlySnapshots()
			}
			if appState.SnapshotVersion() > 0 {
				diskLoaded := sharedHTML.isDiskLoaded()
				needReconcile := switched || (diskLoaded && !initialReconcileDone.Load())
				removed, vis := visTracker.Update(snap, needReconcile)
				if len(removed) > 0 && !switched {
					pool.EvictNotes(removed...)
				}
				if (needReconcile || len(removed) > 0) && vis != nil {
					if diskLoaded {
						initialReconcileDone.Store(true)
					}
					pool.ReconcileVisibleNotes(vis)
				}
			}
		})
		if opts.BindMainHTMLRenderer != nil {
			opts.BindMainHTMLRenderer(pool.RenderBlock)
		}
		if opts.BindMainHTMLPool != nil {
			opts.BindMainHTMLPool(pool)
		}
		if opts.BindMainWindow != nil {
			opts.BindMainWindow(w, invalidateMainWin, sharedHTML)
		}
		if err := w.SetIcon(assets.AppIconPNG()); err != nil {
			logger.Debug("failed to set main window icon", "error", err)
		}
		unsubInv := appState.AddScopedInvalidateListener(func(scope state.InvalidateScope, _ string) {
			if !shouldWakeMainWindow(scope) {
				return
			}
			if w.IsDestroyed() {
				return
			}
			if !winVisible.Load() {
				winStale.Store(true)
				return
			}
			w.Invalidate()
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
			if opts.OnMainWindowHide != nil {
				opts.OnMainWindowHide()
			}
			cur := settingsStore.Get()
			if ShouldHideOnClose(cur.HideOnClose, quitting.Load(), trayAvailable.Load(), hasDock) {
				winVisible.Store(false)
				if pool != nil {
					pool.DestroyAllLive()
				}
				e.PreventDefault()
				w.Hide()
			}
		})
		w.OnClosed(func() {
			winVisible.Store(false)
			if unsubVis != nil {
				unsubVis()
			}
			unsubRef()
			unsubInv()
			if pool != nil {
				pool.Close()
			}
			theme.SetFullscreen(false)
			mu.Lock()
			if mainWin == w {
				mainWin = nil
				mainWinVisible = nil
				mainWinStale = nil
				if mainHTMLPool == pool {
					mainHTMLPool = nil
					if opts.BindMainHTMLRenderer != nil {
						opts.BindMainHTMLRenderer(nil)
					}
					if opts.BindMainHTMLPool != nil {
						opts.BindMainHTMLPool(nil)
					}
				}
				if opts.BindMainWindow != nil {
					opts.BindMainWindow(nil, nil, nil)
				}
			}
			mu.Unlock()
		})
		mu.Lock()
		mainWin = w
		mainWinVisible = &winVisible
		mainWinStale = &winStale
		mainHTMLPool = pool
		mu.Unlock()
		w.Focus()
		return w
	}

	toggleQuickNote := func() {
		mu.Lock()
		existing := quickWin
		existingVis := quickWinVisible
		existingStale := quickWinStale
		mu.Unlock()

		if existing != nil && !existing.IsDestroyed() {
			if existingVis != nil && existingVis.Load() && existing.IsFocused() {
				if opts.OnQuickNoteHidden != nil {
					opts.OnQuickNoteHidden()
				}
				existingVis.Store(false)
				existing.Hide()
				return
			}
			if opts.OnQuickNoteShown != nil {
				opts.OnQuickNoteShown()
			}
			if existingVis != nil {
				existingVis.Store(true)
			}
			if existingStale != nil {
				existingStale.Store(false)
			}
			existing.Show()
			existing.Focus()
			existing.Invalidate()
			return
		}

		var (
			w          *mygo.Window
			winVisible atomic.Bool
			winStale   atomic.Bool
		)
		closeWin := func() {
			if opts.OnQuickNoteHidden != nil {
				opts.OnQuickNoteHidden()
			}
			winVisible.Store(false)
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
		winOpts := BuildQuickNoteWindowOptions(ui.View(func(c *ui.Context) {
			winVisible.Store(true)
			winStale.Store(false)
			if quickNoteViewFn != nil {
				quickNoteViewFn(c)
			} else {
				RenderDefaultQuickNoteView(c, appState, closeWin)
			}
			syncNativeThemeSource()
		}))
		w = mygo.NewWindow(winOpts)
		winVisible.Store(!winOpts.Hidden)
		unsubVis := bindWindowVisibility(w, &winVisible, func() {
			if winStale.Swap(false) && !w.IsDestroyed() {
				w.Invalidate()
			}
		})
		if err := w.SetIcon(assets.AppIconPNG()); err != nil {
			logger.Debug("failed to set quick note window icon", "error", err)
		}
		unsubInv := appState.AddScopedInvalidateListener(func(scope state.InvalidateScope, targetID string) {
			if !shouldWakeQuickNoteWindow(scope, targetID) {
				return
			}
			if w.IsDestroyed() {
				return
			}
			if !winVisible.Load() {
				winStale.Store(true)
				return
			}
			w.Invalidate()
		})
		w.OnClose(func(e *mygo.CloseEvent) {
			if opts.OnQuickNoteHidden != nil {
				opts.OnQuickNoteHidden()
			}
			if !quitting.Load() {
				winVisible.Store(false)
				e.PreventDefault()
				w.Hide()
			}
		})
		w.OnClosed(func() {
			winVisible.Store(false)
			if unsubVis != nil {
				unsubVis()
			}
			unsubInv()
			mu.Lock()
			if quickWin == w {
				quickWin = nil
				quickWinVisible = nil
				quickWinStale = nil
			}
			mu.Unlock()
		})
		mu.Lock()
		quickWin = w
		quickWinVisible = &winVisible
		quickWinStale = &winStale
		mu.Unlock()
		w.Focus()
	}

	resolvePinnedNoteTitle := func(noteID string) string {
		if sum, ok := appState.FindNote(noteID); ok {
			if t := strings.TrimSpace(sum.Title); t != "" {
				return t
			}
		}
		if ops := appState.NoteOps(); ops != nil {
			if detail, err := ops.GetNote(context.Background(), noteID); err == nil && detail != nil {
				if t := strings.TrimSpace(detail.Title); t != "" {
					return t
				}
			}
		}
		return PinnedNoteDefaultTitle
	}

	focusMainWindow := func() {
		if !mygo.App.IsReady() {
			return
		}
		mygo.App.Show()
		openMainWindow()
		mygo.App.Focus()
		appState.Invalidate()
	}
	if opts.BindFocusMainWindow != nil {
		opts.BindFocusMainWindow(focusMainWindow)
	}

	focusMainNote := func(noteID string) {
		if opts.FocusMainNote != nil && strings.TrimSpace(noteID) != "" {
			opts.FocusMainNote(noteID)
		}
		mygo.App.Show()
		openMainWindow()
		mygo.App.Focus()
		appState.Invalidate()
	}

	pinnedMgr = NewPinnedWindowManager(PinnedWindowManagerConfig{
		Driver:                    mygoPinnedWindowDriver{},
		Logger:                    logger,
		ResolveTitle:              resolvePinnedNoteTitle,
		BuildView:                 opts.BuildPinnedNoteView,
		FocusMainNote:             focusMainNote,
		AddScopedInvalidateSource: appState.AddScopedInvalidateListener,
		SharedHTMLResources:       sharedHTML,
		ShouldPersistHTMLSlot:     shouldPersistVisibleSlot,
		OnAfterPaint:              syncNativeThemeSource,
		OnWindowClosed: func(_ string) {
			appState.RefreshAsync()
			appState.Invalidate()
		},
	})
	if opts.BindPinNoteOpener != nil {
		opts.BindPinNoteOpener(pinnedMgr.PinNote)
	}
	if opts.BindPinnedCloser != nil {
		opts.BindPinnedCloser(pinnedMgr.CloseAll)
	}
	if opts.BindPinnedHTMLStateRenderer != nil {
		opts.BindPinnedHTMLStateRenderer(pinnedMgr.RenderNoteHTMLBlockWithState)
	}

	extMDMgr = NewExternalMDWindowManager(ExternalMDWindowManagerConfig{
		Driver:              mygoExternalMDWindowDriver{},
		Logger:              logger,
		StartDeferred:       true,
		BuildView:           opts.BuildExternalMDView,
		FocusMainNote:       focusMainNote,
		AddInvalidateSource: appState.AddInvalidateListener,
		SharedHTMLResources: sharedHTML,
		ReadAppearance: func() ExternalMDAppearance {
			a := ExternalMDAppearanceFromPrefs(appState.Prefs())
			a.BitmapGen = appState.BitmapGen()
			return a
		},
		OnAfterPaint: syncNativeThemeSource,
		OnFileOpened: func(path string) {
			if mygo.App.IsReady() {
				if err := mygo.App.AddRecentDocument(path); err != nil {
					logger.Debug("failed to record recent markdown document", "path", path, "error", err)
				}
			}
		},
	})
	for _, p := range opts.InitialMarkdownFiles {
		extMDMgr.EnqueueOrOpen(p)
	}
	if opts.BindExternalMDHTMLStateRenderer != nil {
		opts.BindExternalMDHTMLStateRenderer(extMDMgr.RenderFileHTMLBlockWithState)
	}

	var (
		openURLMu       sync.Mutex
		openURLReady    bool
		pendingOpenURLs []string
	)
	enqueueOrDispatchOpenURL := func(rawURL string) bool {
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" {
			return false
		}
		if _, err := model.ParseDeepLink(trimmed); err != nil {
			logger.Warn("ignoring invalid mote:// URL event", "url", trimmed, "error", err)
			return false
		}
		openURLMu.Lock()
		if !openURLReady {
			pendingOpenURLs = append(pendingOpenURLs, trimmed)
			openURLMu.Unlock()
			return true
		}
		openURLMu.Unlock()

		if opts.OnOpenURL != nil {
			opts.OnOpenURL(trimmed)
		}
		if mygo.App.IsReady() {
			focusMainWindow()
		}
		return true
	}

	// Register OS open-file, open-url, and single-instance listeners BEFORE mygo.App.Run() so cold
	// macOS Finder double-clicks / application:openURLs: events and warm second-instance CLI
	// invocations are captured cleanly.
	mygo.App.OnOpenFile(func(path string) {
		if extMDMgr.EnqueueOrOpen(path) && mygo.App.IsReady() {
			mygo.App.Show()
			mygo.App.Focus()
		}
	})
	mygo.App.OnOpenURL(func(rawURL string) {
		enqueueOrDispatchOpenURL(rawURL)
	})
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		deepLinks := ExtractDeepLinkArgs(args)
		dispatchedLinks := 0
		for _, dl := range deepLinks {
			if enqueueOrDispatchOpenURL(dl) {
				dispatchedLinks++
			}
		}
		openedMD := extMDMgr.HandleSecondInstance(args, workingDir)
		if dispatchedLinks > 0 || openedMD == 0 {
			if mygo.App.IsReady() {
				focusMainWindow()
			}
		} else if mygo.App.IsReady() {
			mygo.App.Show()
			mygo.App.Focus()
		}
	})

	requestQuit := func() {
		quitting.Store(true)
		mygo.App.Quit()
	}

	if opts.BindRelaunch != nil {
		opts.BindRelaunch(func(targetPath string, flavor updater.InstallFlavor) {
			if extMDMgr != nil && !extMDMgr.AllowQuit() {
				return
			}
			if pinnedMgr != nil {
				pinnedMgr.FlushAll()
			}
			if err := updater.Relaunch(targetPath, flavor); err != nil {
				logger.Warn("failed to schedule app relaunch after update", "target", targetPath, "error", err)
				return
			}
			requestQuit()
		})
	}

	mygo.App.WhenReady(func() {
		if ShouldSetRuntimeDockIcon(hasDock, mygo.App.IsPackaged()) {
			if err := mygo.App.Dock.SetIcon(assets.AppIconPNG()); err != nil {
				logger.Warn("failed to set macOS Dock icon", "error", err)
			}
		}

		src := SyncThemeFromPrefs(appState.Prefs(), mygo.Theme.IsDark())
		mu.Lock()
		lastThemeSource = src
		mu.Unlock()
		mygo.Theme.SetSource(src)

		offTheme := mygo.Theme.OnUpdated(func() {
			SyncThemeFromPrefs(appState.Prefs(), mygo.Theme.IsDark())
			appState.InvalidateScoped(state.InvalidateAppearance, "")
		})
		mu.Lock()
		unsubTheme = offTheme
		mu.Unlock()

		appState.Start(context.Background())

		// Best-effort OS URL scheme registration for mote:// deep links (ignored in dev/unprivileged environments).
		_ = mygo.App.RegisterURLScheme("mote")

		openURLMu.Lock()
		openURLReady = true
		queuedURLs := append([]string(nil), pendingOpenURLs...)
		pendingOpenURLs = nil
		openURLMu.Unlock()
		for _, u := range queuedURLs {
			if opts.OnOpenURL != nil {
				opts.OnOpenURL(u)
			}
		}

		// Open & focus the primary window before rendering/registering the tray icon so
		// first paint appears immediately on launch.
		openedExt := extMDMgr.MarkReady()
		if len(queuedURLs) > 0 || openedExt == 0 {
			mygo.App.Show()
			openMainWindow()
		}
		mygo.App.Focus()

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

		reportHotkeyErr := func(msg string) {
			if opts.OnGlobalHotkeyError != nil {
				opts.OnGlobalHotkeyError(msg)
			}
		}
		initial := settingsStore.Get()
		hotkey := initial.QuickNoteHotkey
		if hotkey == "" {
			logger.Info("global Quick Note shortcut is disabled")
			reportHotkeyErr("")
		} else if err := shortcutMgr.Apply(hotkey, toggleQuickNote); err != nil {
			logger.Warn("failed to register global Quick Note shortcut",
				"shortcut", hotkey,
				"error", err,
			)
			reportHotkeyErr(err.Error())
		} else {
			logger.Info("registered global Quick Note shortcut", "shortcut", hotkey)
			reportHotkeyErr("")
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
				reportHotkeyErr("")
				if next.QuickNoteHotkey == "" {
					logger.Info("disabled global Quick Note shortcut")
				} else {
					logger.Info("updated global Quick Note shortcut", "shortcut", next.QuickNoteHotkey)
				}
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

	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e != nil && !e.SessionEnding && extMDMgr != nil && !extMDMgr.AllowQuit() {
			e.PreventDefault()
			return
		}
		quitting.Store(true)
		if pinnedMgr != nil {
			pinnedMgr.FlushAll()
		}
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

// visibleNoteTracker maintains a fail-closed allowlist of active foreground-visible note IDs
// (DeletedAt == nil && !EffectiveHidden) derived from AppState.WorkspaceSnapshot.
// Used by HTMLBlockPool so hidden, trashed, or external notes never write snapshots to disk.
type visibleNoteTracker struct {
	st *state.AppState

	mu    sync.RWMutex
	ready bool
	ver   uint64
	ids   map[string]struct{}
}

func newVisibleNoteTracker(st *state.AppState) *visibleNoteTracker {
	t := &visibleNoteTracker{st: st}
	if st != nil && st.SnapshotVersion() > 0 {
		t.Update(st.Snapshot(), false)
	}
	return t
}

func (t *visibleNoteTracker) Update(snap state.WorkspaceSnapshot, cloneIfUnchanged bool) (removed []string, cloned map[string]struct{}) {
	next := make(map[string]struct{}, len(snap.Notes))
	for _, n := range snap.Notes {
		if n.ID != "" {
			next[n.ID] = struct{}{}
		}
	}
	var ver uint64
	if t.st != nil {
		ver = t.st.SnapshotVersion()
	}
	t.mu.Lock()
	if t.ready {
		for oldID := range t.ids {
			if _, ok := next[oldID]; !ok {
				removed = append(removed, oldID)
			}
		}
	}
	t.ids = next
	t.ver = ver
	t.ready = true
	t.mu.Unlock()

	if cloneIfUnchanged || len(removed) > 0 {
		cloned = make(map[string]struct{}, len(next))
		for id := range next {
			cloned[id] = struct{}{}
		}
	}
	return removed, cloned
}

func (t *visibleNoteTracker) ensureFresh() {
	if t.st == nil {
		return
	}
	curVer := t.st.SnapshotVersion()
	if curVer == 0 {
		return
	}
	t.mu.RLock()
	fresh := t.ready && t.ver == curVer
	t.mu.RUnlock()
	if !fresh {
		t.Update(t.st.Snapshot(), false)
	}
}

func (t *visibleNoteTracker) Contains(noteID string) bool {
	if t == nil || noteID == "" {
		return false
	}
	t.ensureFresh()
	t.mu.RLock()
	defer t.mu.RUnlock()
	if !t.ready {
		return false
	}
	_, ok := t.ids[noteID]
	return ok
}

func (t *visibleNoteTracker) CloneIfReady() (map[string]struct{}, bool) {
	if t == nil {
		return nil, false
	}
	t.ensureFresh()
	t.mu.RLock()
	defer t.mu.RUnlock()
	if !t.ready {
		return nil, false
	}
	out := make(map[string]struct{}, len(t.ids))
	for id := range t.ids {
		out[id] = struct{}{}
	}
	return out, true
}

// ExtractDeepLinkArgs extracts valid mote:// deep-link arguments from a desktop or
// second-instance CLI argument slice while skipping desktop value flags.
func ExtractDeepLinkArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	var (
		out         []string
		afterDouble bool
	)
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if arg == "" {
			continue
		}
		if !afterDouble {
			if i == 0 && arg == "desktop" {
				continue
			}
			if arg == "--" {
				afterDouble = true
				continue
			}
			if strings.HasPrefix(arg, "-psn_") {
				continue
			}
			if IsDesktopValueFlag(arg) {
				i++
				continue
			}
			if strings.HasPrefix(arg, "-") {
				continue
			}
		}
		if strings.HasPrefix(strings.ToLower(arg), "mote://") {
			if _, err := model.ParseDeepLink(arg); err == nil {
				out = append(out, arg)
			}
		}
	}
	return out
}

// RenderNoteHTMLBlockWithState renders a stateful htmlBlock inside noteID's own floating
// pinned window HTMLBlockPool, guaranteeing secondary window WebView pool isolation.
func (m *PinnedWindowManager) RenderNoteHTMLBlockWithState(
	noteID string,
	c *ui.Context,
	slotKey, rawHTML, stateJSON string,
	width float32,
	dark bool,
	onSetState func(nextStateJSON string),
) bool {
	if m == nil {
		return false
	}
	id := strings.TrimSpace(noteID)
	m.mu.Lock()
	var hp *HTMLBlockPool
	if entry, ok := m.windows[id]; ok && entry != nil {
		hp = entry.htmlPool
	}
	m.mu.Unlock()
	if hp == nil {
		return false
	}
	return hp.RenderBlockWithState(c, slotKey, rawHTML, stateJSON, width, dark, onSetState)
}

// RenderFileHTMLBlockWithState renders a stateful htmlBlock inside filePath's own standalone
// external Markdown window HTMLBlockPool, guaranteeing secondary window WebView pool isolation.
func (m *ExternalMDWindowManager) RenderFileHTMLBlockWithState(
	filePath string,
	c *ui.Context,
	slotKey, rawHTML, stateJSON string,
	width float32,
	dark bool,
	onSetState func(nextStateJSON string),
) bool {
	if m == nil {
		return false
	}
	canon := CanonicalExternalMDPath(filePath)
	m.mu.Lock()
	var hp *HTMLBlockPool
	if entry, ok := m.windows[canon]; ok && entry != nil {
		hp = entry.htmlPool
	}
	m.mu.Unlock()
	if hp == nil {
		return false
	}
	return hp.RenderBlockWithState(c, slotKey, rawHTML, stateJSON, width, dark, onSetState)
}

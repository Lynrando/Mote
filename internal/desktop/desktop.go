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

	"github.com/Lynrando/Mote/internal/config"
)

const (
	// QuickNoteShortcut is the default global accelerator (Option+Space on macOS, Alt+Space elsewhere).
	QuickNoteShortcut = config.DefaultQuickNoteHotkey
)

// Options configures the native MyGo desktop shell.
type Options struct {
	BaseURL       string
	Version       string
	Logger        *slog.Logger
	SettingsStore *config.DesktopSettingsStore
	OnShutdown    func()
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
			// Soften the 4 outer corners for a refined rounded rectangle silhouette.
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
		// Left & right vertical stems (2px thick)
		img.SetNRGBA(10, y, black)
		img.SetNRGBA(11, y, black)
		img.SetNRGBA(20, y, black)
		img.SetNRGBA(21, y, black)
	}
	// Inner V diagonals descending from top stems to center (15..16, 16..17)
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

// Run launches the MyGo native WebView desktop application on the main OS thread.
// Must be called from the main goroutine.
//
// mygo v0.5.5 natively supports:
//   - mygo.NewTray + mygo.NewMenu for menu bar / system tray controls
//   - Window.OnClose(*mygo.CloseEvent) with PreventDefault() + Hide() for close-to-tray behavior
//   - mygo.GlobalShortcut Register/Unregister for live customizable Quick Note hotkeys
func Run(opts Options) error {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		return fmt.Errorf("desktop BaseURL is required")
	}

	settingsStore := opts.SettingsStore
	if settingsStore == nil {
		settingsStore = config.NewDesktopSettingsStore(config.Defaults())
	}

	mainURL := baseURL + "/?desktop=1"
	quickNoteURL := baseURL + "/?desktop=1&quicknote=1"

	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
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
		mu            sync.Mutex
		mainWin       *mygo.Window
		quickWin      *mygo.Window
		tray          *mygo.Tray
		trayAvailable atomic.Bool
		quitting      atomic.Bool
		hasDock       = runtime.GOOS == "darwin"
		shortcutMgr   = NewShortcutManager(mygoShortcutBackend{})
	)

	openMainWindow := func() *mygo.Window {
		mu.Lock()
		existing := mainWin
		mu.Unlock()
		if existing != nil && !existing.IsDestroyed() {
			existing.Show()
			existing.Focus()
			return existing
		}

		w := mygo.NewWindow(mygo.WindowOptions{
			Title:           "Mote",
			URL:             mainURL,
			Width:           1240,
			Height:          820,
			MinWidth:        780,
			MinHeight:       540,
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			BackgroundColor: "light-dark(#eff0f1, #141415)",
			StateKey:        "main",
		})
		w.OnClose(func(e *mygo.CloseEvent) {
			cur := settingsStore.Get()
			if ShouldHideOnClose(cur.HideOnClose, quitting.Load(), trayAvailable.Load(), hasDock) {
				e.PreventDefault()
				w.Hide()
			}
		})
		w.OnClosed(func() {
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
			existing.Show()
			existing.Focus()
			return
		}

		w := mygo.NewWindow(mygo.WindowOptions{
			Title:           "Quick Note — Mote",
			URL:             quickNoteURL,
			Width:           640,
			Height:          800,
			MinWidth:        480,
			MinHeight:       480,
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			AlwaysOnTop:     true,
			BackgroundColor: "light-dark(#ffffff, #1c1c1c)",
		})
		w.OnClosed(func() {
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
		// Initialize native system tray / macOS menu bar icon with quick actions.
		trayMenu := mygo.NewMenu([]*mygo.MenuItem{
			{
				ID:    "open-main",
				Label: "打开 Mote",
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
				Label: "退出",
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

		// Live-apply hotkey changes made via PATCH /api/v1/desktop/settings without restarting.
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
		mu.Unlock()
		if t != nil {
			t.Destroy()
		}
		shutdown()
	})

	return mygo.App.Run()
}

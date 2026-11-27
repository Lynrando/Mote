package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const (
	// QuickNoteShortcut is the global accelerator (Option+Space on macOS, Alt+Space elsewhere).
	QuickNoteShortcut = "Alt+Space"
)

// Options configures the native MyGo desktop shell.
type Options struct {
	BaseURL    string
	Version    string
	Logger     *slog.Logger
	OnShutdown func()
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
func Run(opts Options) error {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		return fmt.Errorf("desktop BaseURL is required")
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
		mu       sync.Mutex
		mainWin  *mygo.Window
		quickWin *mygo.Window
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

	mygo.App.WhenReady(func() {
		openMainWindow()
		if err := mygo.GlobalShortcut.Register(QuickNoteShortcut, toggleQuickNote); err != nil {
			logger.Warn("failed to register global Quick Note shortcut",
				"shortcut", QuickNoteShortcut,
				"error", err,
			)
		} else {
			logger.Info("registered global Quick Note shortcut", "shortcut", QuickNoteShortcut)
		}
	})

	if runtime.GOOS == "darwin" {
		mygo.App.OnActivate(func(hasVisibleWindows bool) {
			if !hasVisibleWindows {
				openMainWindow()
			}
		})
	}

	mygo.App.OnQuit(func() {
		mygo.GlobalShortcut.UnregisterAll()
		shutdown()
	})

	return mygo.App.Run()
}

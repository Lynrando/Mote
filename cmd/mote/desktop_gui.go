//go:build !cli

package main

import (
	"log/slog"
	"os"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/gallery"
	"github.com/Lynrando/Mote/internal/ui/shell"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/updater"
)

const isCLIOnlyBuild = false

func wantsGallery(args []string) bool {
	return gallery.Wanted(args)
}

func runGallery() error {
	return gallery.Run()
}

func isDesktopValueFlag(arg string) bool {
	return desktop.IsDesktopValueFlag(arg)
}

func resolveExternalMarkdownPath(arg, workingDir string) (string, bool) {
	return desktop.ResolveExternalMarkdownPath(arg, workingDir)
}

func canonicalExternalMDPath(absPath string) string {
	return desktop.CanonicalExternalMDPath(absPath)
}

func loadDesktopConfig(args []string) (*config.Config, error) {
	return config.Load(args)
}

func runDesktop(args []string, initialMarkdownFiles []string, initialDeepLinks []string, _ bool) error {
	// If invoked with mote:// deep links and a local Mote server is already running for the
	// target data directory, forward each URL over /api/v1/desktop/open-url and exit cleanly.
	if len(initialDeepLinks) > 0 {
		if forwarded, err := tryForwardDeepLinksToRunningServer(args, initialDeepLinks); err == nil && forwarded {
			return nil
		}
	}

	// Acquire single-instance lock BEFORE opening SQLite or binding the embedded HTTP server so
	// running `mote /path/to/file.md` while Mote is already active forwards paths cleanly to the
	// running instance via OnSecondInstance without spawning a second DB process.
	mygo.App.SetName("Mote")
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	sess, err := openDesktopSession(args, logger)
	if err != nil {
		return err
	}
	for _, rawURL := range initialDeepLinks {
		_ = sess.app.EnqueueDeepLink(rawURL)
	}

	// Configure background auto-update check and launch pure native MyGo GPU desktop shell
	// (must run on main goroutine).
	ver, _ := resolvedVersionInfo()
	sess.app.ConfigureUpdater(updater.NewClient(ver, false), nil)
	sess.app.StartAutoUpdateCheck()

	var (
		unsubHTMLPool   func()
		mediaPreviewMu  sync.Mutex
		mainMediaCtrl   *desktop.MediaPreviewController
		secondaryHTMLMu sync.RWMutex
		pinnedStateFn   func(noteID string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
		extMDStateFn    func(filePath string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
	)
	closeMainMediaPreview := func() {
		mediaPreviewMu.Lock()
		ctrl := mainMediaCtrl
		mainMediaCtrl = nil
		mediaPreviewMu.Unlock()
		sess.app.SetMainMediaPreview(shell.MainMediaPreviewHooks{})
		if ctrl != nil {
			ctrl.Close()
		}
	}

	return desktop.Run(desktop.Options{
		DataDir:              sess.DataDir(),
		BaseURL:              sess.BaseURL(),
		ExternalSSEURL:       sess.externalSSEURL,
		Version:              ver,
		Logger:               logger,
		SettingsStore:        sess.settings,
		AppState:             sess.appState,
		MainView:             sess.app.MainView,
		BindMainHTMLRenderer: sess.app.SetMainHTMLRenderer,
		BindMainHTMLPool: func(pool *desktop.HTMLBlockPool) {
			if unsubHTMLPool != nil {
				unsubHTMLPool()
				unsubHTMLPool = nil
			}
			unsubHTMLPool = wireMainHTMLBlockPool(pool, sess.app, sess.appState)
		},
		BindMainWindow: func(mainWin *mygo.Window, invalidate func(), shared *desktop.SharedHTMLPoolResources) {
			closeMainMediaPreview()
			if mainWin == nil {
				return
			}
			ctrl := desktop.NewMediaPreviewController(mainWin, invalidate, desktop.MediaPreviewConfig{
				SharedResources: shared,
			})
			mediaPreviewMu.Lock()
			mainMediaCtrl = ctrl
			mediaPreviewMu.Unlock()
			sess.app.SetMainMediaPreview(shell.MainMediaPreviewHooks{
				OnPreviewPDF: func(sha256, filename string, _ int) bool {
					return ctrl.OpenPDF(sha256, filename)
				},
				RenderPDFView:  ctrl.RenderPDFWebView,
				OnClosePDFView: ctrl.ClosePDF,
				OnToggleAudio:  ctrl.ToggleAudioAttachment,
				OnSeekAudio:    ctrl.SeekAudio,
				GetAudioState:  ctrl.AudioState,
				StopAll: func() {
					ctrl.ClosePDF()
					ctrl.StopAudio()
				},
			})
		},
		BindFocusMainWindow: sess.SetFocusMainWindow,
		BindPinnedHTMLStateRenderer: func(fn func(noteID string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool) {
			secondaryHTMLMu.Lock()
			pinnedStateFn = fn
			secondaryHTMLMu.Unlock()
		},
		BindExternalMDHTMLStateRenderer: func(fn func(filePath string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool) {
			secondaryHTMLMu.Lock()
			extMDStateFn = fn
			secondaryHTMLMu.Unlock()
		},
		IsMainGlassOverlayActive: sess.app.HasFloatingGlassOverlay,
		QuickNoteView:            sess.app.QuickNoteView,
		BindQuickNoteCloser:      sess.app.SetQuickNoteCloser,
		OnQuickNoteShown:         sess.app.PrepareQuickNoteForOpen,
		OnQuickNoteHidden:        sess.app.FlushQuickNoteDraft,
		OnMainWindowHide: func() {
			sess.app.StopMainMediaPreview()
			sess.app.OnMainWindowHidden()
		},
		BuildPinnedNoteView: buildPinnedNoteViewFactory(sess.app, func(noteID string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
			secondaryHTMLMu.RLock()
			fn := pinnedStateFn
			secondaryHTMLMu.RUnlock()
			if fn == nil {
				return false
			}
			return fn(noteID, c, slotKey, rawHTML, stateJSON, width, dark, onSetState)
		}),
		BindPinNoteOpener:    sess.app.SetOnPinNoteToDesktop,
		BindPinnedCloser:     sess.SetClosePinnedWindows,
		BuildExternalMDView: buildExternalMDViewFactory(sess.app, func(filePath string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
			secondaryHTMLMu.RLock()
			fn := extMDStateFn
			secondaryHTMLMu.RUnlock()
			if fn == nil {
				return false
			}
			return fn(filePath, c, slotKey, rawHTML, stateJSON, width, dark, onSetState)
		}),
		InitialMarkdownFiles: initialMarkdownFiles,
		OnOpenURL: func(rawURL string) {
			_ = sess.app.EnqueueDeepLink(rawURL)
		},
		FocusMainNote:       sess.app.FocusPinnedNoteInMain,
		BindRelaunch:        sess.app.SetOnRelaunchUpdate,
		OnGlobalHotkeyError: sess.app.SetGlobalHotkeyError,
		OnShutdown: func() {
			closeMainMediaPreview()
			if unsubHTMLPool != nil {
				unsubHTMLPool()
				unsubHTMLPool = nil
			}
			sess.Close()
		},
	})
}

func wireMainHTMLBlockPool(pool *desktop.HTMLBlockPool, app *shell.App, st *state.AppState) func() {
	if app == nil {
		return nil
	}
	if pool == nil {
		app.SetMainHTMLStateRenderer(nil)
		app.SetMainHTMLSnapshotLookup(nil)
		return nil
	}
	app.SetMainHTMLStateRenderer(pool.RenderBlockWithState)
	app.SetMainHTMLSnapshotLookup(pool.LookupSnapshotBitmap)
	pool.SetBridgeCallbacks(desktop.HTMLBridgeCallbacks{
		Navigate:        app.NavigateFromHTMLBridge,
		QueryCollection: app.QueryCollectionForHTMLBridge,
	})
	var unsub func()
	if st != nil {
		unsub = st.AddRefreshListener(func(_ state.WorkspaceSnapshot) {
			pool.NotifyWorkspaceChanged()
		})
	}
	return func() {
		if unsub != nil {
			unsub()
		}
		app.SetMainHTMLStateRenderer(nil)
		app.SetMainHTMLSnapshotLookup(nil)
	}
}

func buildPinnedNoteViewFactory(
	nativeApp *shell.App,
	renderStateFn ...func(noteID string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool,
) func(noteID string, hooks desktop.PinnedNoteHooks) func(c *ui.Context) {
	var stateRenderer func(noteID string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
	if len(renderStateFn) > 0 {
		stateRenderer = renderStateFn[0]
	}
	return func(noteID string, hooks desktop.PinnedNoteHooks) func(c *ui.Context) {
		var perNoteStateFn func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
		if stateRenderer != nil {
			perNoteStateFn = func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
				return stateRenderer(noteID, c, slotKey, rawHTML, stateJSON, width, dark, onSetState)
			}
		}
		sess := nativeApp.NewPinnedNoteSession(noteID, shell.PinnedNoteHooks{
			IsAlwaysOnTop:        hooks.IsAlwaysOnTop,
			ToggleAlwaysOnTop:    hooks.ToggleAlwaysOnTop,
			SetWindowTitle:       hooks.SetWindowTitle,
			OpenInMainWindow:     hooks.OpenInMainWindow,
			CloseWindow:          hooks.CloseWindow,
			Invalidate:           hooks.Invalidate,
			RenderHTMLBlock:      hooks.RenderHTMLBlock,
			RenderHTMLBlockState: perNoteStateFn,
		})
		if hooks.RegisterFlush != nil {
			hooks.RegisterFlush(sess.Flush)
		}
		if hooks.RegisterCloseCleanup != nil {
			hooks.RegisterCloseCleanup(sess.Close)
		}
		return sess.View
	}
}

func buildExternalMDViewFactory(
	nativeApp *shell.App,
	renderStateFn ...func(filePath string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool,
) func(filePath string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
	var stateRenderer func(filePath string, c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
	if len(renderStateFn) > 0 {
		stateRenderer = renderStateFn[0]
	}
	return func(filePath string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
		var perFileStateFn func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool
		if stateRenderer != nil {
			perFileStateFn = func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
				return stateRenderer(filePath, c, slotKey, rawHTML, stateJSON, width, dark, onSetState)
			}
		}
		sess := nativeApp.NewExternalMDSession(filePath, shell.ExternalMDHooks{
			SetWindowTitle:       hooks.SetWindowTitle,
			SetDocumentEdited:    hooks.SetDocumentEdited,
			OpenNoteInMainWindow: hooks.OpenNoteInMainWindow,
			CloseWindow:          hooks.CloseWindow,
			ForceCloseWindow:     hooks.ForceCloseWindow,
			Invalidate:           hooks.Invalidate,
			RenderHTMLBlock:      hooks.RenderHTMLBlock,
			RenderHTMLBlockState: perFileStateFn,
		})
		if hooks.RegisterCloseGuard != nil {
			hooks.RegisterCloseGuard(sess.RequestClose)
		}
		if hooks.RegisterCloseCleanup != nil {
			hooks.RegisterCloseCleanup(sess.Close)
		}
		if hooks.RegisterFocusHook != nil {
			hooks.RegisterFocusHook(sess.CheckDiskChanged)
		}
		return sess.View
	}
}

//go:build !cli

package main

import (
	"context"
	"log/slog"
	"net"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/gallery"
	"github.com/Lynrando/Mote/internal/quietui/shell"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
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

func runDesktop(args []string, initialMarkdownFiles []string, _ bool) error {
	cfg, err := loadDesktopConfig(args)
	if err != nil {
		return err
	}

	// Acquire single-instance lock BEFORE opening SQLite or binding the embedded HTTP server so
	// running `mote /path/to/file.md` while Mote is already active forwards paths cleanly to the
	// running instance via OnSecondInstance without spawning a second DB process.
	mygo.App.SetName("Mote")
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// Build direct in-process SQLite WAL + CAS + noteops + broker stack for zero-latency native GPU UI.
	srvCtx, cancelSrv := context.WithCancel(context.Background())
	stack, err := buildLocalStack(srvCtx, cfg, logger)
	if err != nil {
		cancelSrv()
		return err
	}

	var (
		baseURL        string
		externalSSEURL string
		onShutdown     func()
	)

	// 1. If a local Mote server already owns --addr, subscribe to its SSE stream without port conflict.
	if existingURL, ok := desktop.ProbeExistingServer(context.Background(), cfg.Addr); ok {
		logger.Info("connecting to existing local mote server for live SSE sync", "url", existingURL)
		baseURL = existingURL
		externalSSEURL = existingURL + "/api/v1/events"
		onShutdown = func() {
			cancelSrv()
			stack.close()
		}
	} else {
		// 2. Start embedded local Go HTTP/SSE/MCP server in background (writes server.json for CLI/MCP).
		ln, err := net.Listen("tcp", cfg.Addr)
		if err != nil {
			logger.Warn("configured addr unavailable, falling back to ephemeral loopback port",
				"addr", cfg.Addr,
				"error", err,
			)
			ln, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				cancelSrv()
				stack.close()
				return err
			}
		}

		baseURL = desktop.BaseURLForAddr(ln.Addr().String())
		srvDone := make(chan struct{})
		go func() {
			defer close(srvDone)
			if err := stack.server.ServeListener(srvCtx, ln); err != nil {
				logger.Error("embedded local server exited with error", "error", err)
			}
		}()

		onShutdown = func() {
			cancelSrv()
			<-srvDone
			stack.close()
		}
	}

	// 3. Build pure-native Quiet.md AppState + GPU Desktop Shell (MainView + QuickNoteView).
	appState := state.New(state.Deps{
		DataDir:        cfg.DataDir,
		NoteOps:        stack.noteOps,
		BlobService:    stack.blobSvc,
		Broker:         stack.broker,
		Settings:       stack.desktopSettings,
		ExternalSSEURL: externalSSEURL,
		Logger:         logger,
	})
	initPrefs := appState.Prefs()
	if initPrefs.OnboardingCompleted && !initPrefs.DemoSeeded {
		// Existing workspace that already completed onboarding: seed starter demo once without re-triggering onboarding.
		if _, err := stack.noteOps.SeedDemoWorkspace(srvCtx, noteops.SeedDemoInput{}); err != nil {
			logger.Warn("failed to seed demo workspace on launch", "error", err)
		} else {
			_ = appState.UpdatePrefs(func(p *state.UIPrefs) {
				p.DemoSeeded = true
			})
			_ = appState.Refresh(srvCtx)
		}
	}
	nativeApp := shell.NewApp(appState)
	if !initPrefs.OnboardingCompleted && !initPrefs.DemoSeeded {
		nativeApp.SetSeedDemoOnFirstOnboarding(true)
	}

	// 4. Configure background auto-update check and launch pure native MyGo GPU desktop shell
	// (must run on main goroutine).
	ver, _ := resolvedVersionInfo()
	nativeApp.ConfigureUpdater(updater.NewClient(ver, false), nil)
	nativeApp.StartAutoUpdateCheck()

	return desktop.Run(desktop.Options{
		DataDir:              cfg.DataDir,
		BaseURL:              baseURL,
		ExternalSSEURL:       externalSSEURL,
		Version:              ver,
		Logger:               logger,
		NoteOps:              stack.noteOps,
		BlobService:          stack.blobSvc,
		Broker:               stack.broker,
		SettingsStore:        stack.desktopSettings,
		AppState:             appState,
		MainView:             nativeApp.MainView,
		QuickNoteView:        nativeApp.QuickNoteView,
		BindQuickNoteCloser:  nativeApp.SetQuickNoteCloser,
		OnQuickNoteShown:     nativeApp.PrepareQuickNoteForOpen,
		BuildPinnedNoteView:  buildPinnedNoteViewFactory(nativeApp),
		BindPinNoteOpener:    nativeApp.SetOnPinNoteToDesktop,
		BuildExternalMDView:  buildExternalMDViewFactory(nativeApp),
		InitialMarkdownFiles: initialMarkdownFiles,
		FocusMainNote:        nativeApp.FocusPinnedNoteInMain,
		BindRelaunch:         nativeApp.SetOnRelaunchUpdate,
		OnShutdown: func() {
			nativeApp.Close()
			appState.Close()
			if onShutdown != nil {
				onShutdown()
			}
		},
	})
}

func buildPinnedNoteViewFactory(nativeApp *shell.App) func(noteID string, hooks desktop.PinnedNoteHooks) func(c *ui.Context) {
	return func(noteID string, hooks desktop.PinnedNoteHooks) func(c *ui.Context) {
		sess := nativeApp.NewPinnedNoteSession(noteID, shell.PinnedNoteHooks{
			IsAlwaysOnTop:     hooks.IsAlwaysOnTop,
			ToggleAlwaysOnTop: hooks.ToggleAlwaysOnTop,
			SetWindowTitle:    hooks.SetWindowTitle,
			OpenInMainWindow:  hooks.OpenInMainWindow,
			CloseWindow:       hooks.CloseWindow,
			Invalidate:        hooks.Invalidate,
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

func buildExternalMDViewFactory(nativeApp *shell.App) func(filePath string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
	return func(filePath string, hooks desktop.ExternalMDHooks) func(c *ui.Context) {
		sess := nativeApp.NewExternalMDSession(filePath, shell.ExternalMDHooks{
			SetWindowTitle:       hooks.SetWindowTitle,
			SetDocumentEdited:    hooks.SetDocumentEdited,
			OpenNoteInMainWindow: hooks.OpenNoteInMainWindow,
			CloseWindow:          hooks.CloseWindow,
			ForceCloseWindow:     hooks.ForceCloseWindow,
			Invalidate:           hooks.Invalidate,
		})
		if hooks.RegisterCloseGuard != nil {
			hooks.RegisterCloseGuard(sess.RequestClose)
		}
		if hooks.RegisterCloseCleanup != nil {
			hooks.RegisterCloseCleanup(sess.Close)
		}
		return sess.View
	}
}

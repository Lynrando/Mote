//go:build !cli

package main

import (
	"log/slog"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/gallery"
	"github.com/Lynrando/Mote/internal/ui/shell"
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

	// Configure background auto-update check and launch pure native MyGo GPU desktop shell
	// (must run on main goroutine).
	ver, _ := resolvedVersionInfo()
	sess.app.ConfigureUpdater(updater.NewClient(ver, false), nil)
	sess.app.StartAutoUpdateCheck()

	return desktop.Run(desktop.Options{
		DataDir:              sess.DataDir(),
		BaseURL:              sess.BaseURL(),
		ExternalSSEURL:       sess.externalSSEURL,
		Version:              ver,
		Logger:               logger,
		SettingsStore:        sess.settings,
		AppState:             sess.appState,
		MainView:             sess.app.MainView,
		BindMainHTMLRenderer:     sess.app.SetMainHTMLRenderer,
		IsMainGlassOverlayActive: sess.app.HasFloatingGlassOverlay,
		QuickNoteView:        sess.app.QuickNoteView,
		BindQuickNoteCloser:  sess.app.SetQuickNoteCloser,
		OnQuickNoteShown:     sess.app.PrepareQuickNoteForOpen,
		OnQuickNoteHidden:    sess.app.FlushQuickNoteDraft,
		OnMainWindowHide:     sess.app.OnMainWindowHidden,
		BuildPinnedNoteView:  buildPinnedNoteViewFactory(sess.app),
		BindPinNoteOpener:    sess.app.SetOnPinNoteToDesktop,
		BindPinnedCloser:     sess.SetClosePinnedWindows,
		BuildExternalMDView:  buildExternalMDViewFactory(sess.app),
		InitialMarkdownFiles: initialMarkdownFiles,
		FocusMainNote:        sess.app.FocusPinnedNoteInMain,
		BindRelaunch:         sess.app.SetOnRelaunchUpdate,
		OnGlobalHotkeyError:  sess.app.SetGlobalHotkeyError,
		OnShutdown:           sess.Close,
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
			RenderHTMLBlock:   hooks.RenderHTMLBlock,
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
			RenderHTMLBlock:      hooks.RenderHTMLBlock,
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

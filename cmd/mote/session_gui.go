//go:build !cli

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/syncfolder"
	"github.com/Lynrando/Mote/internal/ui/shell"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	desktopInitialSyncPollDelay = 2500 * time.Millisecond
	serverInfoReadyTimeout      = 500 * time.Millisecond
)

// desktopSession coordinates the full desktop workspace lifecycle (startup deferral,
// live in-process Data Folder activation & hot-swapping, embedded HTTP/SSE server
// lifecycle, AppState rebinding, and graceful shutdown) independently of mygo.App.Run().
type desktopSession struct {
	mu       sync.Mutex
	baseCfg  *config.Config
	logger   *slog.Logger
	settings *config.DesktopSettingsStore
	appState *state.AppState
	app      *shell.App

	activeDir         string
	stack             *localStack
	baseURL           string
	externalSSEURL    string
	stopStack         func()
	initRefreshCancel context.CancelFunc
	initRefreshDone   chan struct{}

	closePinnedWindows func()
	focusMainWindow    func()
	closed             bool
}

func openDesktopSession(args []string, logger *slog.Logger) (*desktopSession, error) {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	cfg, err := loadDesktopConfig(args)
	if err != nil {
		return nil, err
	}

	sess := &desktopSession{
		baseCfg: cfg,
		logger:  logger,
	}

	if config.ShouldDeferInitialWorkspace(cfg) {
		// Clean first run: defer creating ~/.mote until the user confirms or chooses a Data Folder.
		sess.settings = config.NewInMemoryDesktopSettingsStore(cfg)
		sess.appState = state.New(state.Deps{
			DataDir:  "",
			Settings: sess.settings,
			Logger:   logger,
		})
		sess.app = shell.NewApp(sess.appState)
		sess.app.SetProposedDataDir(cfg.DataDir)
		sess.app.SetSeedDemoOnFirstOnboarding(true)
		sess.app.SetWorkspaceSwitcher(sess.SwitchDataDir)
		sess.app.SetLocalStorageMigrator(sess.MoveLocalDataToDefault)
		return sess, nil
	}

	sess.settings = config.NewDesktopSettingsStore(cfg)
	stack, baseURL, extSSEURL, stopStack, err := startWorkspaceStack(cfg, sess.settings, logger)
	if err != nil {
		return nil, err
	}
	sess.activeDir = cfg.DataDir
	sess.stack = stack
	sess.baseURL = baseURL
	sess.externalSSEURL = extSSEURL
	sess.stopStack = stopStack

	sess.appState = state.New(state.Deps{
		DataDir:        cfg.DataDir,
		NoteOps:        stack.noteOps,
		BlobService:    stack.blobSvc,
		Broker:         stack.broker,
		Settings:       sess.settings,
		ExternalSSEURL: extSSEURL,
		Logger:         logger,
	})
	initPrefs := sess.appState.Prefs()
	sess.app = shell.NewApp(sess.appState)
	sess.app.SetLocalServerURL(baseURL)
	if stack.server != nil {
		stack.server.SetDesktopOpenURLHandler(sess.handleServerOpenURL)
	}
	if stack.syncMgr != nil {
		sess.app.SetSyncManager(stack.syncMgr)
		stack.syncMgr.SetOnStatusChange(func(_ syncfolder.SyncStatus) {
			sess.appState.Invalidate()
		})
	}
	sess.app.SetWorkspaceSwitcher(sess.SwitchDataDir)
	sess.app.SetLocalStorageMigrator(sess.MoveLocalDataToDefault)

	if initPrefs.OnboardingCompleted {
		// Returning workspace: hydrate AppState asynchronously so native window launch does not block on SQLite.
		initCtx, initCancel := context.WithCancel(context.Background())
		initDone := make(chan struct{})
		sess.initRefreshCancel = initCancel
		sess.initRefreshDone = initDone
		appState := sess.appState
		app := sess.app
		go func() {
			defer close(initDone)
			runInitialWorkspaceRefresh(initCtx, stack, appState, app, logger)
		}()
	} else {
		// Pre-existing DB without OnboardingCompleted persisted yet: hydrate synchronously so the first
		// frame never sees an empty snapshot and erroneously latches the first-run onboarding wizard.
		runInitialWorkspaceRefresh(context.Background(), stack, sess.appState, sess.app, logger)
	}
	return sess, nil
}

func runInitialWorkspaceRefresh(ctx context.Context, stack *localStack, appState *state.AppState, app *shell.App, logger *slog.Logger) {
	if err := appState.Refresh(ctx); err != nil || ctx.Err() != nil {
		return
	}
	postPrefs := appState.Prefs()
	if postPrefs.OnboardingCompleted && !postPrefs.DemoSeeded {
		// Existing workspace that already completed onboarding: seed starter demo once without re-triggering onboarding.
		if _, err := stack.noteOps.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{}); err != nil {
			if ctx.Err() == nil {
				logger.Warn("failed to seed demo workspace on launch", "error", err)
			}
		} else {
			_ = appState.UpdatePrefs(func(p *state.UIPrefs) {
				p.DemoSeeded = true
			})
			_ = appState.Refresh(ctx)
		}
	}
	if !postPrefs.OnboardingCompleted && !postPrefs.DemoSeeded && app != nil {
		app.SetSeedDemoOnFirstOnboarding(true)
	}
}

func (s *desktopSession) detachInitialRefreshLocked() (context.CancelFunc, <-chan struct{}) {
	cancel := s.initRefreshCancel
	done := s.initRefreshDone
	s.initRefreshCancel = nil
	s.initRefreshDone = nil
	return cancel, done
}

func (s *desktopSession) waitInitialRefresh() {
	s.mu.Lock()
	done := s.initRefreshDone
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

func startWorkspaceStack(
	cfg *config.Config,
	settings *config.DesktopSettingsStore,
	logger *slog.Logger,
) (stack *localStack, baseURL string, externalSSEURL string, stopFn func(), err error) {
	srvCtx, cancelSrv := context.WithCancel(context.Background())
	stack, err = buildLocalStackWithOptions(srvCtx, cfg, settings, logger, localStackOptions{
		deferSyncStartupProbe: true,
		syncInitialPollDelay:  desktopInitialSyncPollDelay,
	})
	if err != nil {
		cancelSrv()
		return nil, "", "", nil, err
	}
	baseURL, externalSSEURL, stopFn, err = attachOrServeStack(srvCtx, cancelSrv, cfg, stack, logger)
	if err != nil {
		cancelSrv()
		stack.close()
		return nil, "", "", nil, err
	}
	return stack, baseURL, externalSSEURL, stopFn, nil
}

func attachOrServeStack(
	srvCtx context.Context,
	cancelSrv context.CancelFunc,
	cfg *config.Config,
	stack *localStack,
	logger *slog.Logger,
) (baseURL string, externalSSEURL string, stopFn func(), err error) {
	// 0. Check <data_dir>/server.json first (single fast local file read; zero network cost on
	// cold start when absent). This catches an already-running server bound to a different host
	// representation (e.g. :5230 vs 127.0.0.1:5230) or an ephemeral port, avoiding duplicate
	// embedded servers and Sync Folder loops for the same DataDir.
	if info, readErr := config.ReadServerInfo(cfg.DataDir); readErr == nil && info != nil && info.URL != "" {
		if existingURL, ok := desktop.ProbeExistingServerForDataDir(context.Background(), info.URL, cfg.DataDir); ok {
			logger.Info("connecting to existing local mote server for live SSE sync", "url", existingURL, "data_dir", cfg.DataDir)
			return existingURL, existingURL + "/api/v1/events", func() {
				cancelSrv()
				stack.close()
			}, nil
		}
	}

	// 1. Try binding cfg.Addr directly first (~50us on cold start) to avoid paying an HTTP
	// probe round-trip/timeout when no other local server holds the port.
	ln, listenErr := net.Listen("tcp", cfg.Addr)
	if listenErr != nil {
		// Port is already in use: if a local Mote server for THIS EXACT DataDir owns --addr,
		// subscribe to its SSE stream instead of starting a duplicate server/sync loop.
		if existingURL, ok := desktop.ProbeExistingServerForDataDir(context.Background(), cfg.Addr, cfg.DataDir); ok {
			logger.Info("connecting to existing local mote server for live SSE sync", "url", existingURL, "data_dir", cfg.DataDir)
			return existingURL, existingURL + "/api/v1/events", func() {
				cancelSrv()
				stack.close()
			}, nil
		}
		logger.Warn("configured addr unavailable, falling back to ephemeral loopback port",
			"addr", cfg.Addr,
			"error", listenErr,
		)
		ln, listenErr = net.Listen("tcp", "127.0.0.1:0")
		if listenErr != nil {
			return "", "", nil, listenErr
		}
	}

	// 2. Start embedded local Go HTTP/SSE/MCP server in background (writes <data_dir>/server.json for CLI/MCP)
	// and start this process's single Sync Folder background loop (never duplicated when attaching to an existing server).
	if stack.syncMgr != nil {
		stack.syncMgr.Start(srvCtx)
	}

	baseURL = desktop.BaseURLForAddr(ln.Addr().String())
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		if serveErr := stack.server.ServeListener(srvCtx, ln); serveErr != nil {
			logger.Error("embedded local server exited with error", "error", serveErr)
		}
	}()

	// Wait until ServeListener finishes writing server.json (with a bounded fallback timeout)
	// so immediate CLI calls discover this workspace cleanly without blind sleep polling.
	waitTimer := time.NewTimer(serverInfoReadyTimeout)
	select {
	case <-stack.server.ServerInfoReady():
	case <-srvDone:
	case <-srvCtx.Done():
	case <-waitTimer.C:
	}
	waitTimer.Stop()

	return baseURL, "", func() {
		cancelSrv()
		<-srvDone
		stack.close()
	}, nil
}

// SetClosePinnedWindows registers the desktop window-manager hook that flushes and closes
// open Pinned Note windows before switching workspaces live.
func (s *desktopSession) SetClosePinnedWindows(fn func()) {
	s.mu.Lock()
	s.closePinnedWindows = fn
	s.mu.Unlock()
}

// SetFocusMainWindow registers the desktop window-manager hook that shows and focuses the main
// Mote window (e.g. when /api/v1/desktop/open-url receives a mote:// deep link from CLI `mote open`).
func (s *desktopSession) SetFocusMainWindow(fn func()) {
	s.mu.Lock()
	s.focusMainWindow = fn
	s.mu.Unlock()
}

func (s *desktopSession) handleServerOpenURL(rawURL string) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("desktop session is closed")
	}
	app := s.app
	focusFn := s.focusMainWindow
	s.mu.Unlock()
	if app == nil {
		return errors.New("desktop shell unavailable")
	}
	if err := app.EnqueueDeepLink(rawURL); err != nil {
		return err
	}
	if focusFn != nil {
		focusFn()
	}
	return nil
}

// Start begins AppState's background broker/SSE refresh loops (for headless tests; desktop.Run
// calls appState.Start inside mygo.App.WhenReady).
func (s *desktopSession) Start() {
	if s.appState != nil {
		s.appState.Start(context.Background())
	}
}

// DataDir returns the currently materialized DataDir (or "" while deferred).
func (s *desktopSession) DataDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeDir
}

// BaseURL returns the active local HTTP server base URL (or "" while deferred).
func (s *desktopSession) BaseURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.baseURL
}

func applyWorkspaceSwitchSyncOpts(ctx context.Context, syncMgr *syncfolder.Manager, opts shell.WorkspaceSwitchOptions) error {
	if !opts.SyncDirSet || syncMgr == nil {
		return nil
	}
	if strings.TrimSpace(opts.SyncDir) != "" {
		_, err := syncMgr.ReconfigureWithCredential(ctx, opts.SyncDir, syncfolder.AutoCredential(opts.SyncPassphrase))
		return err
	}
	return syncMgr.Disconnect(ctx)
}

// SwitchDataDir activates a deferred workspace or live hot-swaps the active workspace to rawDir
// without restarting the process. If opening or validating rawDir fails, the previous workspace
// and user bootstrap config remain untouched.
func (s *desktopSession) SwitchDataDir(rawDir string, opts shell.WorkspaceSwitchOptions) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return "", errors.New("desktop session is closed")
	}

	targetDir, err := config.ValidateDataDirCandidate(rawDir)
	if err != nil {
		return "", err
	}
	if opts.SyncDirSet && strings.TrimSpace(opts.SyncDir) != "" {
		if _, err := config.ValidateSyncDirCandidate(targetDir, opts.SyncDir); err != nil {
			return "", err
		}
	}

	// Fast path: already active on the requested DataDir.
	if s.stack != nil && config.SameDataDirPath(s.activeDir, targetDir) {
		savedDir := targetDir
		if !config.SameDataDirPath(targetDir, config.DefaultDataDir()) {
			savedDir, err = config.SaveBootstrapDataDir(targetDir)
			if err != nil {
				return "", err
			}
		}
		if opts.SyncDirSet && s.stack.syncMgr != nil {
			if err := applyWorkspaceSwitchSyncOpts(context.Background(), s.stack.syncMgr, opts); err != nil {
				return "", err
			}
			_ = s.appState.Refresh(context.Background())
		}
		if opts.OverrideQuickNoteHotkey != nil {
			hk := *opts.OverrideQuickNoteHotkey
			if _, updErr := s.settings.Update(config.DesktopSettingsPatch{QuickNoteHotkey: &hk}); updErr != nil {
				s.logger.Warn("failed to persist quick note shortcut on workspace confirmation", "error", updErr)
				if s.app != nil {
					s.app.SetGlobalHotkeyError(updErr.Error())
				}
			} else if s.app != nil {
				s.app.SetGlobalHotkeyError("")
			}
		}
		if opts.MarkOnboardingCompleted {
			_ = s.appState.UpdatePrefs(func(p *state.UIPrefs) {
				p.OnboardingCompleted = true
				p.DemoSeeded = true
			})
		}
		if !opts.KeepOnboardingOpen {
			s.app.ResetAfterWorkspaceSwitch(false)
		}
		return savedDir, nil
	}

	// Build next Config derived from baseCfg but pointing at targetDir.
	nextCfg := *s.baseCfg
	nextCfg.DataDir = targetDir
	if err := nextCfg.Finalize(); err != nil {
		return "", err
	}

	// Phase 1: Open & verify the new SQLite + CAS storage BEFORE tearing down the old workspace
	// or writing bootstrap.json, so errors leave the existing session completely intact.
	nextCtx, cancelNext := context.WithCancel(context.Background())
	nextStack, err := buildLocalStackWithSettings(nextCtx, &nextCfg, s.settings, s.logger)
	if err != nil {
		cancelNext()
		return "", err
	}

	// If a Sync Folder was chosen (e.g. during Onboarding Step 1), configure & hydrate it
	// synchronously BEFORE rebinding AppState so existing synced vaults load immediately.
	if opts.SyncDirSet && nextStack.syncMgr != nil {
		if syncErr := applyWorkspaceSwitchSyncOpts(nextCtx, nextStack.syncMgr, opts); syncErr != nil {
			cancelNext()
			nextStack.close()
			return "", syncErr
		}
	}

	// Persist user bootstrap config only when targeting a non-default local data directory;
	// when switching back to ~/.mote, clear any custom DataDir override while preserving RecentVaults.
	savedDir := nextCfg.DataDir
	if !config.SameDataDirPath(nextCfg.DataDir, config.DefaultDataDir()) {
		savedDir, err = config.SaveBootstrapDataDir(nextCfg.DataDir)
		if err != nil {
			cancelNext()
			nextStack.close()
			return "", err
		}
	} else if config.LoadBootstrapDataDir() != "" {
		if clrErr := config.ClearBootstrapDataDir(); clrErr != nil {
			s.logger.Warn("failed to clear bootstrap data dir override on switch to default vault", "error", clrErr)
		}
	}

	// Phase 2: Flush & cleanly tear down previous workspace (freeing cfg.Addr & removing old server.json).
	if initCancel, initDone := s.detachInitialRefreshLocked(); initDone != nil {
		initCancel()
		<-initDone
	}
	if s.stack != nil {
		if s.app != nil {
			s.app.FlushBeforeWorkspaceSwitch()
		}
		if s.closePinnedWindows != nil {
			s.closePinnedWindows()
		}
		if s.stopStack != nil {
			s.stopStack()
		}
		s.stack = nil
		s.stopStack = nil
		s.baseURL = ""
		s.externalSSEURL = ""
		s.activeDir = ""
	}

	// Phase 3: Rebind shared DesktopSettingsStore to <savedDir>/desktop.json (applying any staged Step 1 hotkey).
	if err := s.settings.Rebind(&nextCfg, opts.OverrideQuickNoteHotkey); err != nil {
		// Log shortcut registration errors non-fatally; the workspace switch itself still succeeds.
		s.logger.Warn("desktop settings rebind reported warning", "data_dir", savedDir, "error", err)
		if s.app != nil {
			s.app.SetGlobalHotkeyError(err.Error())
		}
	} else if s.app != nil && opts.OverrideQuickNoteHotkey != nil {
		s.app.SetGlobalHotkeyError("")
	}

	// Phase 4: Start embedded HTTP/SSE server for the new workspace (writes <savedDir>/server.json).
	baseURL, extSSEURL, stopNext, err := attachOrServeStack(nextCtx, cancelNext, &nextCfg, nextStack, s.logger)
	if err != nil {
		cancelNext()
		nextStack.close()
		return "", err
	}

	s.activeDir = savedDir
	s.stack = nextStack
	s.baseURL = baseURL
	s.externalSSEURL = extSSEURL
	s.stopStack = stopNext

	// Phase 5: Atomically rebind AppState, bind SyncManager, and reset transient shell UI state.
	if err := s.appState.Rebind(state.Deps{
		DataDir:        savedDir,
		NoteOps:        nextStack.noteOps,
		BlobService:    nextStack.blobSvc,
		Broker:         nextStack.broker,
		Settings:       s.settings,
		ExternalSSEURL: extSSEURL,
		Logger:         s.logger,
	}); err != nil {
		return "", err
	}
	if nextStack.syncMgr != nil {
		nextStack.syncMgr.SetOnStatusChange(func(_ syncfolder.SyncStatus) {
			s.appState.Invalidate()
		})
	}

	if opts.MarkOnboardingCompleted {
		_ = s.appState.UpdatePrefs(func(p *state.UIPrefs) {
			p.OnboardingCompleted = true
			p.DemoSeeded = true
		})
	}

	if s.app != nil {
		if nextStack.server != nil {
			nextStack.server.SetDesktopOpenURLHandler(s.handleServerOpenURL)
		}
		s.app.SetLocalServerURL(baseURL)
		s.app.SetSyncManager(nextStack.syncMgr)
		s.app.ResetAfterWorkspaceSwitch(opts.KeepOnboardingOpen)
	}

	return savedDir, nil
}

// MoveLocalDataToDefault safely migrates a legacy custom bootstrap.json SQLite directory
// back into default ~/.mote without deleting the old folder (leaving it untouched as backup),
// clears bootstrap.json, and live-rebinds the running desktop session to ~/.mote.
func (s *desktopSession) MoveLocalDataToDefault() (string, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", errors.New("desktop session is closed")
	}
	oldDir := s.activeDir
	s.mu.Unlock()

	defaultDir, err := config.ValidateDataDirCandidate(config.DefaultDataDir())
	if err != nil {
		return "", err
	}
	if oldDir == "" || config.SameDataDirPath(oldDir, defaultDir) {
		if err := config.ClearBootstrapDataDir(); err != nil {
			return "", err
		}
		return defaultDir, nil
	}

	s.mu.Lock()
	// 1. Flush editors and cleanly close old SQLite so WAL checkpoints into oldDir/mote.db before copying.
	if initCancel, initDone := s.detachInitialRefreshLocked(); initDone != nil {
		initCancel()
		<-initDone
	}
	if s.stack != nil {
		if s.app != nil {
			s.app.FlushBeforeWorkspaceSwitch()
		}
		if s.closePinnedWindows != nil {
			s.closePinnedWindows()
		}
		if s.stopStack != nil {
			s.stopStack()
		}
		s.stack = nil
		s.stopStack = nil
		s.baseURL = ""
		s.externalSSEURL = ""
		s.activeDir = ""
	}

	// 2. Copy SQLite DB, assets, and local settings into ~/.mote ONLY if ~/.mote/mote.db does not exist yet
	// (preserving any existing ~/.mote data and leaving oldDir untouched as backup).
	if err := copyLegacyWorkspaceIfAbsent(oldDir, defaultDir); err != nil {
		s.mu.Unlock()
		// Best-effort restore of previous workspace on copy failure.
		_, _ = s.SwitchDataDir(oldDir, shell.WorkspaceSwitchOptions{MarkOnboardingCompleted: true})
		return "", fmt.Errorf("copy local workspace to %s: %w", defaultDir, err)
	}
	s.mu.Unlock()

	// 3. Remove legacy bootstrap.json override and live-activate ~/.mote.
	if err := config.ClearBootstrapDataDir(); err != nil {
		return "", err
	}
	savedDir, err := s.SwitchDataDir(defaultDir, shell.WorkspaceSwitchOptions{
		MarkOnboardingCompleted: true,
		KeepOnboardingOpen:      false,
	})
	if err != nil {
		return "", err
	}
	if s.app != nil {
		s.app.OpenSettings()
	}
	return savedDir, nil
}

func copyLegacyWorkspaceIfAbsent(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	// If ~/.mote/mote.db already exists, do not overwrite it.
	if _, err := os.Stat(filepath.Join(dstDir, "mote.db")); err == nil {
		return nil
	}
	for _, name := range []string{"mote.db", "mote.db-wal", "mote.db-shm", "desktop.json", "ui_prefs.json", "sync.json"} {
		src := filepath.Join(srcDir, name)
		info, err := os.Stat(src)
		if err != nil || info.IsDir() {
			continue
		}
		if err := copyFileAtomic(src, filepath.Join(dstDir, name)); err != nil {
			return err
		}
	}
	if err := copySubdirIfPresent(srcDir, dstDir, "assets", 0o755, 0o644); err != nil {
		return err
	}
	if err := copySubdirIfPresent(srcDir, dstDir, "keys", 0o700, 0o600); err != nil {
		return err
	}
	return nil
}

func copySubdirIfPresent(srcDir, dstDir, subName string, dirMode, fileMode os.FileMode) error {
	srcSub := filepath.Join(srcDir, subName)
	info, err := os.Stat(srcSub)
	if err != nil || !info.IsDir() {
		return nil
	}
	dstSub := filepath.Join(dstDir, subName)
	if err := os.MkdirAll(dstSub, dirMode); err != nil {
		return err
	}
	_ = os.Chmod(dstSub, dirMode)
	return filepath.WalkDir(srcSub, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcSub, path)
		if err != nil || rel == "." {
			return err
		}
		target := filepath.Join(dstSub, rel)
		if d.IsDir() {
			if err := os.MkdirAll(target, dirMode); err != nil {
				return err
			}
			_ = os.Chmod(target, dirMode)
			return nil
		}
		if _, statErr := os.Stat(target); statErr == nil {
			return nil
		}
		if err := copyFileAtomic(path, target); err != nil {
			return err
		}
		_ = os.Chmod(target, fileMode)
		return nil
	})
}

func copyFileAtomic(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()

	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dstDir, ".mote-migrate-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// Close shuts down the native shell, AppState, and any active workspace stack cleanly.
// When called while the workspace is still deferred, zero files are created on disk.
func (s *desktopSession) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	initCancel, initDone := s.detachInitialRefreshLocked()
	stopStack := s.stopStack
	s.stopStack = nil
	s.stack = nil
	app := s.app
	appState := s.appState
	s.mu.Unlock()

	if initCancel != nil {
		initCancel()
	}
	if initDone != nil {
		<-initDone
	}
	if app != nil {
		app.Close()
	}
	if appState != nil {
		appState.Close()
	}
	if stopStack != nil {
		stopStack()
	}
}

func tryForwardDeepLinksToRunningServer(args []string, deepLinks []string) (bool, error) {
	if len(deepLinks) == 0 {
		return false, nil
	}
	cfg, err := loadDesktopConfig(args)
	if err != nil || cfg == nil {
		return false, err
	}

	probeCtx, cancelProbe := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancelProbe()

	var targetBaseURL string
	if info, readErr := config.ReadServerInfo(cfg.DataDir); readErr == nil && info != nil && strings.TrimSpace(info.URL) != "" {
		if existingURL, ok := desktop.ProbeExistingServerForDataDir(probeCtx, info.URL, cfg.DataDir); ok {
			targetBaseURL = existingURL
		}
	}
	if targetBaseURL == "" && strings.TrimSpace(cfg.Addr) != "" {
		if existingURL, ok := desktop.ProbeExistingServerForDataDir(probeCtx, cfg.Addr, cfg.DataDir); ok {
			targetBaseURL = existingURL
		}
	}
	if targetBaseURL == "" {
		return false, nil
	}

	client := &http.Client{Timeout: 3 * time.Second}
	endpoint := strings.TrimRight(targetBaseURL, "/") + "/api/v1/desktop/open-url"
	for _, rawURL := range deepLinks {
		body, err := json.Marshal(map[string]string{"url": rawURL})
		if err != nil {
			return false, err
		}
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return false, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return false, err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return false, fmt.Errorf("forward deep link %q failed with status %d", rawURL, resp.StatusCode)
		}
	}
	return true, nil
}

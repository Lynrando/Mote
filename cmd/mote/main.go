package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/desktop"
	"github.com/Lynrando/Mote/internal/gallery"
	"github.com/Lynrando/Mote/internal/quietui/shell"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

var (
	version = "0.2.0-dev"
	commit  = "none"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "mote: %v\n", err)
		os.Exit(1)
	}
}

type launchMode uint8

const (
	launchModeDesktop launchMode = iota
	launchModeServe
	launchModeCLI
	launchModeVersion
	launchModeHelp
	launchModeUnknown
)

type classifiedLaunch struct {
	Mode          launchMode
	DesktopFlags  []string
	MarkdownFiles []string
	PassArgs      []string
	UnknownArg    string
}

func classifyLaunchArgs(args []string, workingDir string) classifiedLaunch {
	if len(args) == 0 {
		return classifiedLaunch{Mode: launchModeDesktop}
	}
	switch args[0] {
	case "desktop":
		flags, mdFiles, unknown, _ := splitDesktopArgs(args[1:], workingDir)
		if len(unknown) > 0 {
			return classifiedLaunch{Mode: launchModeUnknown, UnknownArg: unknown[0]}
		}
		return classifiedLaunch{
			Mode:          launchModeDesktop,
			DesktopFlags:  flags,
			MarkdownFiles: mdFiles,
		}
	case "serve":
		return classifiedLaunch{Mode: launchModeServe, PassArgs: args[1:]}
	case "version", "-v", "--version":
		return classifiedLaunch{Mode: launchModeVersion}
	case "help", "-h", "--help":
		return classifiedLaunch{Mode: launchModeHelp}
	default:
		if cli.IsCLISubcommand(args[0]) || isLeadingCLIGlobalFlag(args) {
			return classifiedLaunch{Mode: launchModeCLI, PassArgs: args}
		}
		flags, mdFiles, unknown, hadPSN := splitDesktopArgs(args, workingDir)
		if len(unknown) > 0 {
			return classifiedLaunch{Mode: launchModeUnknown, UnknownArg: unknown[0]}
		}
		if len(mdFiles) > 0 || len(flags) > 0 || hadPSN {
			return classifiedLaunch{
				Mode:          launchModeDesktop,
				DesktopFlags:  flags,
				MarkdownFiles: mdFiles,
			}
		}
		return classifiedLaunch{Mode: launchModeUnknown, UnknownArg: args[0]}
	}
}

func splitDesktopArgs(args []string, workingDir string) (flags, mdFiles, unknown []string, hadPSN bool) {
	seen := make(map[string]struct{})
	afterDouble := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !afterDouble {
			if arg == "--" {
				afterDouble = true
				continue
			}
			if strings.HasPrefix(arg, "-psn_") {
				hadPSN = true
				continue
			}
			if desktop.IsDesktopValueFlag(arg) {
				flags = append(flags, arg)
				if i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
				continue
			}
			if strings.HasPrefix(arg, "-") {
				flags = append(flags, arg)
				continue
			}
		}
		if !cli.IsCLISubcommand(arg) {
			if absPath, ok := desktop.ResolveExternalMarkdownPath(arg, workingDir); ok {
				canon := desktop.CanonicalExternalMDPath(absPath)
				if _, dup := seen[canon]; !dup {
					seen[canon] = struct{}{}
					mdFiles = append(mdFiles, absPath)
				}
				continue
			}
		}
		unknown = append(unknown, arg)
	}
	return flags, mdFiles, unknown, hadPSN
}

func run(args []string) error {
	if gallery.Wanted(args) {
		return gallery.Run()
	}
	wd, _ := os.Getwd()
	launch := classifyLaunchArgs(args, wd)
	switch launch.Mode {
	case launchModeDesktop:
		return runDesktop(launch.DesktopFlags, launch.MarkdownFiles)
	case launchModeServe:
		return runServe(launch.PassArgs)
	case launchModeVersion:
		fmt.Printf("mote %s (commit %s, %s %s/%s)\n", version, commit, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return nil
	case launchModeHelp:
		printUsage()
		return nil
	case launchModeCLI:
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return cli.DefaultRunner().Run(ctx, launch.PassArgs)
	default:
		printUsage()
		return fmt.Errorf("unknown subcommand %q", launch.UnknownArg)
	}
}

func isLeadingCLIGlobalFlag(args []string) bool {
	if len(args) == 0 {
		return false
	}
	a := args[0]
	// CLI-only leading global flags always dispatch to the CLI runner.
	if a == "--server" || a == "-server" || strings.HasPrefix(a, "--server=") ||
		a == "--token" || a == "-token" || strings.HasPrefix(a, "--token=") ||
		a == "--json" || a == "-json" || strings.HasPrefix(a, "--json=") ||
		a == "--direct" || a == "-direct" || strings.HasPrefix(a, "--direct=") {
		return true
	}
	// --data is shared between `mote --data <dir>` (desktop) and `mote --data <dir> <subcmd>` (CLI).
	// Dispatch to CLI when a known CLI subcommand follows the leading global flags.
	if a == "--data" || a == "-data" || strings.HasPrefix(a, "--data=") {
		i := 0
		for i < len(args) && strings.HasPrefix(args[i], "-") {
			cur := args[i]
			switch {
			case cur == "--json" || cur == "-json" || strings.HasPrefix(cur, "--json="),
				cur == "--direct" || cur == "-direct" || strings.HasPrefix(cur, "--direct="):
				i++
			case strings.HasPrefix(cur, "--server=") || strings.HasPrefix(cur, "--token=") || strings.HasPrefix(cur, "--data="):
				i++
			case cur == "--server" || cur == "-server" || cur == "--token" || cur == "-token" || cur == "--data" || cur == "-data":
				i += 2
			default:
				return false
			}
		}
		return i < len(args) && cli.IsCLISubcommand(args[i])
	}
	return false
}

func printUsage() {
	fmt.Println(`Mote — Local personal notes desktop app, local HTTP server, CLI & MCP

Desktop & Local Server:
  mote [desktop] [--data ~/.mote] [--addr 127.0.0.1:5230] [file.md ...]
                                     Launch native MyGo desktop window (auto-starts local server,
                                     registers ⌥ Space / Alt+Space Quick Note window; passing
                                     .md/.markdown file paths opens them in standalone windows)
  mote serve [--data ~/.mote] [--addr 127.0.0.1:5230]
                                     Run headless local HTTP, REST API, SSE & /mcp server
  mote --components                  Open standalone interactive component gallery window
                                     (or set MOTE_COMPONENTS=1; no database or server)
  mote version                       Print build version

Notes CLI (works with or without the desktop app running!):
  By default, CLI and MCP auto-detect a running local Mote server (<data_dir>/server.json or
  127.0.0.1:5230) for live SSE UI sync, and seamlessly fall back to direct local SQLite WAL
  access when no app/server is running.

  Global flags:
    --data <dir>                     Local data directory (env: MOTE_DATA_DIR, default ~/.mote;
                                     passing --data without --server uses local direct mode)
    --direct                         Force direct in-process SQLite WAL mode (skip HTTP probe)
    --server <url>                   Target explicit Mote HTTP server (env: MOTE_SERVER)
    --token <token>                  Optional auth bearer token (env: MOTE_TOKEN)
    --json                           Emit machine-readable JSON output

  Subcommands:
    mote add [text...] [--title ...] [--folder <path|id>] [--tag t1,t2] [--pin] [--db] [--file <path>] [--template <name|id>] [--json]
    mote update|edit <id-prefix> [text...] [--title <title>] [--clear-title] [--file <path>] [--json]
    mote append <id-prefix> [text...] [--json]
    mote ls [--inbox] [--folder <path|id>] [--tag <tag>] [--pinned] [--db] [--trash] [--limit 20] [--json]
    mote show <id-prefix> [--json]
    mote backlinks <id-prefix> [--json]
    mote search <query> [--folder <path|id>] [--tag <tag>] [--limit 20] [--json]
    mote mv <id-prefix> [--inbox | --folder <path|id> | --db]
    mote tag <id-prefix> [--add t1,t2] [--rm t3]
    mote pin <id-prefix> | unpin <id-prefix>
    mote rm <id-prefix> | restore <id-prefix>
    mote block <ls|get|append|insert|update|convert|move|rm> <note-ref> [args...] [--json]
    mote history <ls|show|restore> <note-ref> [rev-id-or-prefix] [--json]
    mote folder ls [--json] | create <name> [--parent <path|id>] [--icon ...] | rename <path|id> <new-name> | mv <ref> (--parent <ref> | --root) | rm <path|id> | restore <ref>
    mote collection|db <ls|create|show|update|rm|restore> ... [--json]
    mote collection|db prop <ls|add|update|rm> <col-ref> ... [--json]
    mote collection|db view <ls|add|update|duplicate|reorder|rm> <col-ref> ... [--json]
    mote collection|db row <ls|show|add|set|unset|rm> <col-ref> ... [--json]
    mote collection|db template <ls|create|get|update|duplicate|set-default|rm|new> <col-ref> ... [--json]
    mote template <ls|show|create|update|rm|use> ... [--json]
    mote board|canvas ls [--json] | new <title> [--folder <ref>] [--json] | show <board-ref> [--json]
    mote board|canvas rename <board-ref> <new-title> | mv <board-ref> (--folder <ref> | --root) | pin <board-ref> | unpin <board-ref>
    mote board|canvas svg <board-ref> [--out <file.svg>] | clear <board-ref>
    mote board|canvas element <ls|add|update|connect|rm> <board-ref> [args...] [--json]
    mote board|canvas attach <board-ref> <note-ref> [--x N] [--y N] [--mode compact|expanded] [--json]
    mote board|canvas detach <board-ref> <note-ref> [--json]
    mote board|canvas rm <board-ref> [--permanent] | restore <board-ref>
    mote comment <ls|show|add|reply|edit|resolve|reopen|rm> ... [--json]
    mote export --out <backup.zip> [--include-trash] [--json]
    mote import <path-to-md-or-dir-or-zip> [--folder <path|id>] [--json]
    mote demo|seed [--reset] [--json]

MCP Stdio Server (works with or without the desktop app running!):
  mote mcp [--direct] [--data <dir>] [--server <url>] [--token <token>]`)
}

type localStack struct {
	server          *server.Server
	broker          *events.Broker
	blobSvc         *blob.Service
	noteOps         *noteops.Service
	desktopSettings *config.DesktopSettingsStore
	close           func()
}

func buildLocalStack(ctx context.Context, cfg *config.Config, logger *slog.Logger) (*localStack, error) {
	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		return nil, err
	}

	localStore, err := local.New(cfg.DataDir)
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("init local assets storage: %w", err)
	}

	broker := events.NewBroker()
	blobSvc := blob.NewService(store, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(store, broker)
	desktopSettings := config.NewDesktopSettingsStore(cfg)

	srv := server.New(server.Dependencies{
		Config:          cfg,
		Store:           store,
		Broker:          broker,
		BlobService:     blobSvc,
		NoteOps:         ops,
		DesktopSettings: desktopSettings,
		Logger:          logger,
		Version:         version,
	})

	return &localStack{
		server:          srv,
		broker:          broker,
		blobSvc:         blobSvc,
		noteOps:         ops,
		desktopSettings: desktopSettings,
		close: func() {
			_ = store.Close()
		},
	}, nil
}

func runServe(args []string) error {
	cfg, err := config.Load(args)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	stack, err := buildLocalStack(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer stack.close()

	return stack.server.ListenAndServe(ctx)
}

func loadDesktopConfig(args []string) (*config.Config, error) {
	return config.Load(args)
}

func runDesktop(args []string, initialMarkdownFiles []string) error {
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
				return fmt.Errorf("bind local loopback port: %w", err)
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

	// 4. Launch pure native MyGo GPU desktop shell (must run on main goroutine).
	return desktop.Run(desktop.Options{
		DataDir:             cfg.DataDir,
		BaseURL:             baseURL,
		ExternalSSEURL:      externalSSEURL,
		Version:             version,
		Logger:              logger,
		NoteOps:             stack.noteOps,
		BlobService:         stack.blobSvc,
		Broker:              stack.broker,
		SettingsStore:       stack.desktopSettings,
		AppState:            appState,
		MainView:            nativeApp.MainView,
		QuickNoteView:       nativeApp.QuickNoteView,
		BindQuickNoteCloser: nativeApp.SetQuickNoteCloser,
		OnQuickNoteShown:    nativeApp.PrepareQuickNoteForOpen,
		BuildPinnedNoteView:  buildPinnedNoteViewFactory(nativeApp),
		BindPinNoteOpener:    nativeApp.SetOnPinNoteToDesktop,
		BuildExternalMDView:  buildExternalMDViewFactory(nativeApp),
		InitialMarkdownFiles: initialMarkdownFiles,
		FocusMainNote:        nativeApp.FocusPinnedNoteInMain,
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

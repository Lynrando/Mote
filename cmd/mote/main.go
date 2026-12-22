package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

const defaultDevVersion = "1.0.10-dev"

var (
	version = defaultDevVersion
	commit  = "none"
)

func resolvedVersionInfo() (ver, rev string) {
	ver = version
	rev = commit
	if info, ok := debug.ReadBuildInfo(); ok && info != nil {
		if ver == defaultDevVersion && info.Main.Version != "" && info.Main.Version != "(devel)" {
			ver = info.Main.Version
		}
		if rev == "none" {
			for _, s := range info.Settings {
				if s.Key == "vcs.revision" && len(s.Value) >= 7 {
					rev = s.Value[:7]
					break
				}
			}
		}
	}
	return ver, rev
}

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
	Mode            launchMode
	DesktopFlags    []string
	MarkdownFiles   []string
	DeepLinks       []string
	ExplicitDesktop bool
	PassArgs        []string
	UnknownArg      string
}

func classifyLaunchArgs(args []string, workingDir string) classifiedLaunch {
	if len(args) == 0 {
		return classifiedLaunch{Mode: launchModeDesktop}
	}
	switch args[0] {
	case "desktop":
		flags, mdFiles, deepLinks, unknown, _ := splitDesktopArgs(args[1:], workingDir)
		if len(unknown) > 0 {
			return classifiedLaunch{Mode: launchModeUnknown, UnknownArg: unknown[0]}
		}
		return classifiedLaunch{
			Mode:            launchModeDesktop,
			DesktopFlags:    flags,
			MarkdownFiles:   mdFiles,
			DeepLinks:       deepLinks,
			ExplicitDesktop: true,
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
		flags, mdFiles, deepLinks, unknown, hadPSN := splitDesktopArgs(args, workingDir)
		if len(unknown) > 0 {
			return classifiedLaunch{Mode: launchModeUnknown, UnknownArg: unknown[0]}
		}
		if len(mdFiles) > 0 || len(deepLinks) > 0 || len(flags) > 0 || hadPSN {
			return classifiedLaunch{
				Mode:          launchModeDesktop,
				DesktopFlags:  flags,
				MarkdownFiles: mdFiles,
				DeepLinks:     deepLinks,
			}
		}
		return classifiedLaunch{Mode: launchModeUnknown, UnknownArg: args[0]}
	}
}

func splitDesktopArgs(args []string, workingDir string) (flags, mdFiles, deepLinks, unknown []string, hadPSN bool) {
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
			if isDesktopValueFlag(arg) {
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
		trimmed := strings.TrimSpace(arg)
		if strings.HasPrefix(strings.ToLower(trimmed), "mote://") {
			if _, err := model.ParseDeepLink(trimmed); err == nil {
				deepLinks = append(deepLinks, trimmed)
				continue
			}
		}
		if !cli.IsCLISubcommand(arg) {
			if absPath, ok := resolveExternalMarkdownPath(arg, workingDir); ok {
				canon := canonicalExternalMDPath(absPath)
				if _, dup := seen[canon]; !dup {
					seen[canon] = struct{}{}
					mdFiles = append(mdFiles, absPath)
				}
				continue
			}
		}
		unknown = append(unknown, arg)
	}
	return flags, mdFiles, deepLinks, unknown, hadPSN
}

func run(args []string) error {
	if wantsGallery(args) {
		return runGallery()
	}
	wd, _ := os.Getwd()
	launch := classifyLaunchArgs(args, wd)
	switch launch.Mode {
	case launchModeDesktop:
		return runDesktop(launch.DesktopFlags, launch.MarkdownFiles, launch.DeepLinks, launch.ExplicitDesktop)
	case launchModeServe:
		return runServe(launch.PassArgs)
	case launchModeVersion:
		ver, rev := resolvedVersionInfo()
		if isCLIOnlyBuild {
			fmt.Printf("mote %s (cli-only, commit %s, %s %s/%s)\n", ver, rev, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		} else {
			fmt.Printf("mote %s (commit %s, %s %s/%s)\n", ver, rev, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		}
		return nil
	case launchModeHelp:
		printUsage()
		return nil
	case launchModeCLI:
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		ver, _ := resolvedVersionInfo()
		runner := cli.DefaultRunner()
		runner.BuildVersion = ver
		runner.CLIOnly = isCLIOnlyBuild
		return runner.Run(ctx, launch.PassArgs)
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
	if isCLIOnlyBuild {
		fmt.Println(`Mote CLI — Standalone local personal notes CLI, headless server, MCP & Agent Skill

Server & Info:
  mote serve [--data ~/.mote] [--addr 127.0.0.1:5230]
                                     Run headless local HTTP, REST API, SSE & /mcp server
  mote version                       Print build version`)
	} else {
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
  mote version                       Print build version`)
	}
	fmt.Println(`
Notes CLI (works with or without the desktop app running!):
  By default, CLI and MCP auto-detect a running local Mote server (<data_dir>/server.json or
  127.0.0.1:5230) for live SSE UI sync, and seamlessly fall back to direct local SQLite WAL
  access when no app/server is running.

  Global flags:
    --data <dir>                     Local data directory (env: MOTE_DATA_DIR, default saved workspace or ~/.mote;
                                     auto-detects <dir>/server.json for live UI sync, falls back to local direct mode)
    --direct                         Force direct in-process SQLite WAL mode (skip HTTP probe)
    --server <url>                   Target explicit Mote HTTP server (env: MOTE_SERVER)
    --token <token>                  Optional auth bearer token (env: MOTE_TOKEN)
    --json                           Emit machine-readable JSON output

  Subcommands:
    mote add [text...] [--title ...] [--folder <path|id>] [--tag t1,t2] [--pin] [--hidden] [--db] [--file <path>] [--template <name|id>] [--json]
    mote update|edit <id-prefix> [text...] [--title <title>] [--clear-title] [--hidden[=false]] [--file <path>] [--json]
    mote append <id-prefix> [text...] [--json]
    mote ls [--inbox] [--folder <path|id>] [--tag <tag>] [--pinned] [--db] [--trash] [--hidden | --exclude-hidden] [--limit 20] [--json]
    mote show <id-prefix> [--json]
    mote backlinks <id-prefix> [--hidden | --exclude-hidden] [--json]
    mote search <query> [--folder <path|id>] [--tag <tag>] [--hidden | --exclude-hidden] [--limit 20] [--json]
    mote mv <id-prefix> [--inbox | --folder <path|id> | --db]
    mote tag <id-prefix> [--add t1,t2] [--rm t3]
    mote pin <id-prefix> | unpin <id-prefix>
    mote hide <id-prefix> | unhide <id-prefix>   (or: mote note hide|unhide <id-prefix>)
    mote rm <id-prefix> | restore <id-prefix>
    mote block <ls|get|append|insert|update|convert|move|rm> <note-ref> [args...] [--json]
    mote history <ls|show|restore> <note-ref> [rev-id-or-prefix] [--json]
    mote folder ls [--hidden | --exclude-hidden] [--json] | create <name> [--parent <path|id>] [--icon ...] [--hidden] | rename <path|id> <new-name> | mv <ref> (--parent <ref> | --root) | hide <ref> | unhide <ref> | rm <path|id> | restore <ref>
    mote collection|db <ls|create|show|update|hide|unhide|rm|restore> ... [--json]
    mote collection|db prop <ls|add|update|rm> <col-ref> ... [--json]
    mote collection|db view <ls|add|update|duplicate|reorder|rm> <col-ref> ... [--json]
    mote collection|db row <ls|show|add|set|unset|rm> <col-ref> ... [--json]
    mote collection|db template <ls|create|get|update|duplicate|set-default|rm|new> <col-ref> ... [--json]
    mote template <ls|show|create|update|rm|use> ... [--json]
    mote board|canvas ls [--hidden | --exclude-hidden] [--json] | new <title> [--folder <ref>] [--hidden] [--json] | show <board-ref> [--json]
    mote board|canvas rename <board-ref> <new-title> | mv <board-ref> (--folder <ref> | --root) | pin <board-ref> | unpin <board-ref> | hide <board-ref> | unhide <board-ref>
    mote board|canvas svg <board-ref> [--out <file.svg>] | clear <board-ref>
    mote board|canvas element <ls|add|update|connect|rm> <board-ref> [args...] [--json]
    mote board|canvas attach <board-ref> <note-ref> [--x N] [--y N] [--mode compact|expanded] [--json]
    mote board|canvas detach <board-ref> <note-ref> [--json]
    mote board|canvas rm <board-ref> [--permanent] | restore <board-ref>
    mote comment <ls|show|add|reply|edit|resolve|reopen|rm> ... [--json]
    mote export --out <backup.zip> [--include-trash] [--json]
    mote import <path-to-md-or-dir-or-zip> [--folder <path|id>] [--json]
    mote demo|seed [--reset] [--json]
    mote sync [status | now | set <folder> | unlock | lock | passwd | off] [--json]
    mote skill <show|install|status|uninstall> [--target agents|claude|codex|cursor|agy|all] [--dir <path>] [--force] [--json]
    mote upgrade [--check] [--version <vX.Y.Z>] [--no-skill-sync] [--force] [--json]

MCP Stdio Server (works with or without the desktop app running!):
  mote mcp [--direct] [--data <dir>] [--server <url>] [--token <token>]`)
}

type localStack struct {
	server          *server.Server
	broker          *events.Broker
	blobSvc         *blob.Service
	noteOps         *noteops.Service
	desktopSettings *config.DesktopSettingsStore
	syncMgr         *syncfolder.Manager
	relayMgr        *syncfolder.RelayManager
	close           func()
}

type localStackOptions struct {
	deferSyncStartupProbe bool
	syncInitialPollDelay  time.Duration
}

func buildLocalStack(ctx context.Context, cfg *config.Config, logger *slog.Logger) (*localStack, error) {
	return buildLocalStackWithOptions(ctx, cfg, nil, logger, localStackOptions{})
}

func buildLocalStackWithSettings(ctx context.Context, cfg *config.Config, desktopSettings *config.DesktopSettingsStore, logger *slog.Logger) (*localStack, error) {
	return buildLocalStackWithOptions(ctx, cfg, desktopSettings, logger, localStackOptions{})
}

func buildLocalStackWithOptions(ctx context.Context, cfg *config.Config, desktopSettings *config.DesktopSettingsStore, logger *slog.Logger, stackOpts localStackOptions) (*localStack, error) {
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
	ops.SetDataDir(cfg.DataDir)
	if desktopSettings == nil {
		desktopSettings = config.NewDesktopSettingsStore(cfg)
	}

	syncMgr, err := syncfolder.OpenForDataDirWithOptions(store, cfg.DataDir, syncfolder.Options{
		InitialPollDelay:  stackOpts.syncInitialPollDelay,
		DeferStartupProbe: stackOpts.deferSyncStartupProbe,
		OnRemoteApplied: func(rep syncfolder.SyncReport) {
			if logger != nil {
				logger.Info("applied remote sync folder changes",
					"sync_dir", rep.SyncDir,
					"pulled_ops", rep.PulledOps,
					"pulled_blobs", rep.BlobsPulled,
					"conflicts_saved", rep.ConflictsSaved,
				)
			}
			evID := "sync"
			if rep.ConflictsSaved > 0 {
				if len(rep.ConflictNoteIDs) > 0 {
					evID = fmt.Sprintf("sync:conflict:%d:%s", rep.ConflictsSaved, strings.Join(rep.ConflictNoteIDs, ","))
				} else {
					evID = fmt.Sprintf("sync:conflict:%d", rep.ConflictsSaved)
				}
			}
			broker.Publish(model.ChangeEvent{
				Entity: "workspace",
				ID:     evID,
				Action: "sync",
			})
		},
	})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("init sync folder manager: %w", err)
	}
	if syncMgr != nil && ops != nil {
		syncMgr.SetOnRemoteNotesApplied(func(rCtx context.Context) {
			_, _ = ops.ResolveAllPendingLinks(rCtx)
			_, _ = ops.AutoSyncSkillsIfEnabled(rCtx)
		})
	}

	relayMgr, err := syncfolder.NewRelayManager(syncfolder.RelayOptions{
		Store:       store,
		DataDir:     cfg.DataDir,
		SyncManager: syncMgr,
		NoteOps:     ops,
		BlobService: blobSvc,
		OnRemoteApplied: func(rep syncfolder.RelayReport) {
			if logger != nil {
				logger.Info("applied remote peer relay changes",
					"pulled_ops", rep.PulledOps,
					"pulled_blobs", rep.BlobsPulled,
					"conflicts_saved", rep.ConflictsSaved,
				)
			}
			evID := "sync"
			if rep.ConflictsSaved > 0 {
				if len(rep.ConflictNoteIDs) > 0 {
					evID = fmt.Sprintf("sync:conflict:%d:%s", rep.ConflictsSaved, strings.Join(rep.ConflictNoteIDs, ","))
				} else {
					evID = fmt.Sprintf("sync:conflict:%d", rep.ConflictsSaved)
				}
			}
			broker.Publish(model.ChangeEvent{
				Entity: "workspace",
				ID:     evID,
				Action: "sync",
			})
		},
		OnRemoteNotesApplied: func(rCtx context.Context) {
			if ops != nil {
				_, _ = ops.ResolveAllPendingLinks(rCtx)
				_, _ = ops.AutoSyncSkillsIfEnabled(rCtx)
			}
		},
		OnStatusChange: func(_ syncfolder.RelayStatus) {
			broker.Publish(model.ChangeEvent{
				Entity: "relay",
				ID:     "status",
				Action: "update",
			})
		},
	})
	if err != nil {
		if syncMgr != nil {
			syncMgr.Close()
		}
		_ = store.Close()
		return nil, fmt.Errorf("init peer relay manager: %w", err)
	}

	ver, _ := resolvedVersionInfo()
	srv := server.New(server.Dependencies{
		Config:          cfg,
		Store:           store,
		Broker:          broker,
		BlobService:     blobSvc,
		NoteOps:         ops,
		DesktopSettings: desktopSettings,
		SyncManager:     syncMgr,
		RelayManager:    relayMgr,
		Logger:          logger,
		Version:         ver,
	})

	return &localStack{
		server:          srv,
		broker:          broker,
		blobSvc:         blobSvc,
		noteOps:         ops,
		desktopSettings: desktopSettings,
		syncMgr:         syncMgr,
		relayMgr:        relayMgr,
		close: func() {
			if relayMgr != nil {
				relayMgr.Close()
			}
			if syncMgr != nil {
				syncMgr.Close()
			}
			_ = store.Close()
		},
	}, nil
}

func runServe(args []string) error {
	sidecarMode := false
	filtered := make([]string, 0, len(args))
	for _, a := range args {
		if a == "--sidecar" || a == "-sidecar" {
			sidecarMode = true
			continue
		}
		filtered = append(filtered, a)
	}

	if sidecarMode {
		// Extreme low-memory profile for embedded Electron sidecar:
		// lean SQLite page caches + tight Go heap target + periodic OS memory scavenging.
		_ = os.Setenv("MOTE_LOW_MEMORY", "1")
		debug.SetGCPercent(35)
		debug.SetMemoryLimit(36 << 20)
	}

	cfg, err := config.Load(filtered)
	if err != nil {
		return err
	}

	logOut := os.Stdout
	if sidecarMode {
		// Keep stdout strictly clean for the single JSON readiness line consumed by Electron.
		logOut = os.Stderr
	}
	logger := slog.New(slog.NewTextHandler(logOut, &slog.HandlerOptions{Level: slog.LevelInfo}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if sidecarMode {
		// Exit immediately if parent Electron process dies and closes our stdin pipe.
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}

	stack, err := buildLocalStack(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer stack.close()

	if sidecarMode {
		stack.server.SetDesktopOpenURLHandler(func(rawURL string) error {
			if stack.broker != nil {
				stack.broker.Publish(model.ChangeEvent{
					Entity: "desktop",
					ID:     rawURL,
					Action: "open_url",
				})
			}
			return nil
		})
		// Periodically return unused heap pages to OS during idle periods.
		go func() {
			t := time.NewTicker(45 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					debug.FreeOSMemory()
				}
			}
		}()
	}

	if stack.syncMgr != nil {
		stack.syncMgr.Start(ctx)
	}
	if stack.relayMgr != nil {
		stack.relayMgr.Start(ctx)
	}
	if stack.noteOps != nil {
		if err := stack.noteOps.EnsureSystemSpaces(ctx); err != nil {
			logger.Warn("ensure system spaces failed", "err", err)
		}
		stack.noteOps.StartInboxSweeper(ctx, time.Hour)
	}

	if !sidecarMode {
		return stack.server.ListenAndServe(ctx)
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		// Port busy (e.g. another Mote instance or dev server); fall back to an ephemeral loopback port.
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	ver, _ := resolvedVersionInfo()
	baseURL := config.BaseURLForAddr(ln.Addr().String())
	readyPayload, _ := json.Marshal(map[string]any{
		"ready":    true,
		"url":      baseURL,
		"addr":     ln.Addr().String(),
		"pid":      os.Getpid(),
		"data_dir": cfg.DataDir,
		"version":  ver,
	})
	_, _ = fmt.Fprintf(os.Stdout, "%s\n", readyPayload)
	return stack.server.ServeListener(ctx, ln)
}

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

var (
	version = "1.0.11-electron"
	commit  = "none"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "version" || args[0] == "-v" || args[0] == "--version") {
		fmt.Printf("mote-sidecar %s (commit %s, %s %s/%s)\n", version, commit, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return
	}
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	if err := runSidecar(args); err != nil {
		fmt.Fprintf(os.Stderr, "mote-sidecar: %v\n", err)
		os.Exit(1)
	}
}

func runSidecar(args []string) error {
	filtered := make([]string, 0, len(args))
	for _, a := range args {
		if a == "--sidecar" || a == "-sidecar" {
			continue
		}
		filtered = append(filtered, a)
	}

	// Balanced low-memory + low-latency runtime tuning:
	// lean SQLite caches + 48 MiB soft Go heap ceiling + periodic idle page return.
	_ = os.Setenv("MOTE_LOW_MEMORY", "1")
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(48 << 20)

	cfg, err := config.Load(filtered)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Exit cleanly if parent Electron process dies and closes stdin.
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		stop()
	}()

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	localStore, err := local.New(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("init local assets storage: %w", err)
	}

	broker := events.NewBroker()
	blobSvc := blob.NewService(store, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(store, broker)
	ops.SetDataDir(cfg.DataDir)
	ops.SetBlobService(blobSvc)
	if err := ops.EnsureSystemSpaces(ctx); err != nil {
		logger.Warn("ensure system spaces failed", "err", err)
	}
	ops.StartInboxSweeper(ctx, time.Hour)
	desktopSettings := config.NewDesktopSettingsStore(cfg)

	syncMgr, err := syncfolder.OpenForDataDirWithOptions(store, cfg.DataDir, syncfolder.Options{
		OnRemoteApplied: func(rep syncfolder.SyncReport) {
			evID := "sync"
			if rep.ConflictsSaved > 0 {
				if len(rep.ConflictNoteIDs) > 0 {
					evID = fmt.Sprintf("sync:conflict:%d:%s", rep.ConflictsSaved, strings.Join(rep.ConflictNoteIDs, ","))
				} else {
					evID = fmt.Sprintf("sync:conflict:%d", rep.ConflictsSaved)
				}
			}
			broker.Publish(model.ChangeEvent{Entity: "workspace", ID: evID, Action: "sync"})
		},
	})
	if err != nil {
		return fmt.Errorf("init sync folder manager: %w", err)
	}
	if syncMgr != nil {
		defer syncMgr.Close()
		syncMgr.SetOnRemoteNotesApplied(func(rCtx context.Context) {
			_, _ = ops.ResolveAllPendingLinks(rCtx)
			_, _ = ops.AutoSyncSkillsIfEnabled(rCtx)
		})
		syncMgr.Start(ctx)
	}

	relayMgr, err := syncfolder.NewRelayManager(syncfolder.RelayOptions{
		Store:       store,
		DataDir:     cfg.DataDir,
		SyncManager: syncMgr,
		NoteOps:     ops,
		BlobService: blobSvc,
		OnRemoteApplied: func(rep syncfolder.RelayReport) {
			const maxPerEntityEvents = 50
			for i, nid := range rep.AppliedNoteIDs {
				if i >= maxPerEntityEvents {
					break
				}
				broker.Publish(model.ChangeEvent{Entity: "note", ID: nid, Action: "update"})
			}
			for i, wbID := range rep.AppliedWhiteboardIDs {
				if i >= maxPerEntityEvents {
					break
				}
				broker.Publish(model.ChangeEvent{Entity: "whiteboard", ID: wbID, Action: "update"})
			}
			evID := "sync"
			if rep.ConflictsSaved > 0 {
				if len(rep.ConflictNoteIDs) > 0 {
					evID = fmt.Sprintf("sync:conflict:%d:%s", rep.ConflictsSaved, strings.Join(rep.ConflictNoteIDs, ","))
				} else {
					evID = fmt.Sprintf("sync:conflict:%d", rep.ConflictsSaved)
				}
			}
			broker.Publish(model.ChangeEvent{Entity: "workspace", ID: evID, Action: "sync"})
		},
		OnRemoteNotesApplied: func(rCtx context.Context) {
			_, _ = ops.ResolveAllPendingLinks(rCtx)
			_, _ = ops.AutoSyncSkillsIfEnabled(rCtx)
		},
		OnStatusChange: func(_ syncfolder.RelayStatus) {
			broker.Publish(model.ChangeEvent{Entity: "relay", ID: "status", Action: "update"})
		},
	})
	if err != nil {
		return fmt.Errorf("init peer relay manager: %w", err)
	}
	if relayMgr != nil {
		defer relayMgr.Close()
		relayMgr.Start(ctx)
	}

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
		Version:         version,
	})
	srv.SetDesktopOpenURLHandler(func(rawURL string) error {
		broker.Publish(model.ChangeEvent{Entity: "desktop", ID: rawURL, Action: "open_url"})
		return nil
	})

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

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	baseURL := config.BaseURLForAddr(ln.Addr().String())
	readyPayload, _ := json.Marshal(map[string]any{
		"ready":    true,
		"url":      baseURL,
		"addr":     ln.Addr().String(),
		"pid":      os.Getpid(),
		"data_dir": cfg.DataDir,
		"version":  version,
	})
	_, _ = fmt.Fprintf(os.Stdout, "%s\n", readyPayload)
	return srv.ServeListener(ctx, ln)
}

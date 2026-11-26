package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/gc"
	"github.com/Lynrando/Mote/internal/service/hub"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/postgres"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	s3store "github.com/Lynrando/Mote/internal/store/storage/s3"
	"github.com/Lynrando/Mote/web"
)

var (
	version = "0.1.0-dev"
	commit  = "none"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "mote: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return runServe(nil)
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:])
	case "storage":
		return runStorage(args[1:])
	case "healthcheck":
		return runHealthcheck(args[1:])
	case "version", "-v", "--version":
		fmt.Printf("mote %s (commit %s, %s %s/%s)\n", version, commit, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return nil
	case "help", "-h", "--help":
		printUsage()
		return nil
	default:
		if cli.IsCLISubcommand(args[0]) || isLeadingCLIGlobalFlag(args) {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return cli.DefaultRunner().Run(ctx, args)
		}
		if strings.HasPrefix(args[0], "-") {
			return runServe(args)
		}
		printUsage()
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func isLeadingCLIGlobalFlag(args []string) bool {
	if len(args) == 0 {
		return false
	}
	a := args[0]
	return a == "--server" || a == "-server" || strings.HasPrefix(a, "--server=") ||
		a == "--token" || a == "-token" || strings.HasPrefix(a, "--token=") ||
		a == "--json" || a == "-json" || strings.HasPrefix(a, "--json=")
}

func printUsage() {
	fmt.Println(`Mote — Local-first personal notes, sync server, CLI & MCP

Server & Ops:
  mote [serve] [flags]               Start HTTP, sync & Streamable HTTP /mcp server (default)
  mote storage migrate [flags]       Migrate blobs between configured storage backends
  mote healthcheck [flags]           Probe local /readyz endpoint (for Docker HEALTHCHECK)
  mote version                       Print build version

Notes CLI (targets MOTE_SERVER / --server, default http://127.0.0.1:5230):
  mote add [text...] [--title ...] [--folder <path|id>] [--tag t1,t2] [--pin] [--db] [--file <path>] [--json]
  mote append <id-prefix> [text...] [--json]
  mote ls [--inbox] [--folder <path|id>] [--tag <tag>] [--pinned] [--db] [--trash] [--limit 20] [--json]
  mote show <id-prefix> [--json]
  mote search <query> [--folder <path|id>] [--tag <tag>] [--limit 20] [--json]
  mote mv <id-prefix> [--inbox | --folder <path|id> | --db]
  mote tag <id-prefix> [--add t1,t2] [--rm t3]
  mote pin <id-prefix> | unpin <id-prefix>
  mote rm <id-prefix> | restore <id-prefix>
  mote folder ls [--json] | create <name> [--parent <path|id>] [--icon ...] | rm <path|id>
  mote export --out <backup.zip> [--include-trash] [--json]

MCP Stdio Bridge:
  mote mcp [--server <url>] [--token <token>]`)
}

func runServe(args []string) error {
	cfg, err := config.Load(args)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer store.Close()

	reg, err := buildStorageRegistry(ctx, cfg)
	if err != nil {
		return err
	}

	distFS, err := web.DistFS()
	if err != nil {
		return fmt.Errorf("load embedded web dist: %w", err)
	}

	h := hub.New()
	syncService := syncsvc.NewService(store, h, cfg.GCGraceDays)
	crdtService := crdt.NewService(store, h, cfg.GCGraceDays)
	blobService := blob.NewService(store, reg, cfg.MaxBlobBytes(), cfg.GCGraceDays, cfg.ThumbCacheDir(), cfg.ThumbCacheMB)

	gcRunner := gc.NewRunner(store, syncService, crdtService, blobService, logger)
	go gcRunner.Start(ctx)

	srv := server.New(server.Dependencies{
		Config:        cfg,
		Store:         store,
		Registry:      reg,
		Hub:           h,
		SyncService:   syncService,
		CRDTService:   crdtService,
		BlobService:   blobService,
		Authenticator: server.NoopAuthenticator{},
		DistFS:        distFS,
		Logger:        logger,
		Version:       version,
	})

	return srv.ListenAndServe(ctx)
}

func runStorage(args []string) error {
	if len(args) == 0 || args[0] != "migrate" {
		return fmt.Errorf("usage: mote storage migrate --from <id> --to <id> [--concurrency 4] [--verify-sha256] [--delete-source]")
	}
	return runStorageMigrate(args[1:])
}

func runStorageMigrate(args []string) error {
	fs := flag.NewFlagSet("storage migrate", flag.ContinueOnError)
	var (
		fromID       string
		toID         string
		concurrency  int
		verifySHA256 bool
		deleteSource bool
		configPath   string
		dataDir      string
		dbDriver     string
		dbDSN        string
	)
	fs.StringVar(&fromID, "from", "", "Source storage backend ID")
	fs.StringVar(&toID, "to", "", "Destination storage backend ID")
	fs.IntVar(&concurrency, "concurrency", 4, "Number of concurrent copy workers")
	fs.BoolVar(&verifySHA256, "verify-sha256", true, "Verify SHA-256 checksum during streaming copy")
	fs.BoolVar(&deleteSource, "delete-source", false, "Delete source objects after verified migration")
	fs.StringVar(&configPath, "config", "", "Path to YAML config file")
	fs.StringVar(&dataDir, "data", "", "Data directory path")
	fs.StringVar(&dbDriver, "db-driver", "", "Database driver (sqlite|postgres)")
	fs.StringVar(&dbDSN, "db-dsn", "", "Database DSN")

	if err := fs.Parse(args); err != nil {
		return err
	}

	var cfgArgs []string
	if configPath != "" {
		cfgArgs = append(cfgArgs, "--config", configPath)
	}
	if dataDir != "" {
		cfgArgs = append(cfgArgs, "--data", dataDir)
	}
	if dbDriver != "" {
		cfgArgs = append(cfgArgs, "--db-driver", dbDriver)
	}
	if dbDSN != "" {
		cfgArgs = append(cfgArgs, "--db-dsn", dbDSN)
	}

	cfg, err := config.Load(cfgArgs)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer store.Close()

	reg, err := buildStorageRegistry(ctx, cfg)
	if err != nil {
		return err
	}

	stats, err := storage.Migrate(ctx, reg, store, storage.MigrateOptions{
		FromID:       fromID,
		ToID:         toID,
		Concurrency:  concurrency,
		VerifySHA256: verifySHA256,
		DeleteSource: deleteSource,
	})
	fmt.Printf("migration finished: total=%d migrated=%d failed=%d bytes=%d\n",
		stats.Total, stats.Migrated, stats.Failed, stats.BytesCopied)
	return err
}

func runHealthcheck(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	defaultAddr := strings.TrimSpace(os.Getenv("MOTE_ADDR"))
	if defaultAddr == "" {
		defaultAddr = "127.0.0.1:5230"
	}
	var addr string
	var timeout time.Duration
	fs.StringVar(&addr, "addr", defaultAddr, "Target server address")
	fs.DurationVar(&timeout, "timeout", 4*time.Second, "Healthcheck request timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}

	probeHost := normalizeHealthcheckAddr(addr)
	url := fmt.Sprintf("http://%s/readyz", probeHost)
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("readyz probe failed (%s): %w", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readyz returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func normalizeHealthcheckAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func openStore(ctx context.Context, cfg *config.Config) (db.Store, error) {
	switch cfg.DB.Driver {
	case "sqlite":
		return sqlite.Open(ctx, cfg.DB.DSN)
	case "postgres":
		return postgres.Open(ctx, cfg.DB.DSN)
	default:
		return nil, fmt.Errorf("unsupported db driver %q", cfg.DB.Driver)
	}
}

func buildStorageRegistry(ctx context.Context, cfg *config.Config) (*storage.StorageRegistry, error) {
	reg := storage.NewRegistry()
	for _, b := range cfg.Storage.Backends {
		switch b.Kind {
		case "local":
			st, err := local.New(b.ID, b.RootDir, b.ReadOnly)
			if err != nil {
				return nil, fmt.Errorf("init local storage %q: %w", b.ID, err)
			}
			if err := reg.Register(st, b.ReadOnly); err != nil {
				return nil, err
			}
		case "s3":
			st, err := s3store.New(ctx, s3store.Config{
				ID:             b.ID,
				Endpoint:       b.Endpoint,
				Bucket:         b.Bucket,
				Region:         b.Region,
				AccessKey:      b.AccessKey,
				SecretKey:      b.SecretKey,
				ForcePathStyle: b.ForcePathStyle,
				Prefix:         b.Prefix,
				ReadOnly:       b.ReadOnly,
			})
			if err != nil {
				return nil, fmt.Errorf("init s3 storage %q: %w", b.ID, err)
			}
			if err := reg.Register(st, b.ReadOnly); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unsupported storage backend kind %q for %q", b.Kind, b.ID)
		}
	}
	if err := reg.SetDefault(cfg.Storage.Default); err != nil {
		return nil, err
	}
	return reg, nil
}

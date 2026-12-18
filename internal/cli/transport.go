package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

const (
	defaultLocalServerURL = "http://127.0.0.1:5230"
	localProbeTimeout     = 750 * time.Millisecond
)

type transportMode int

const (
	transportAuto transportMode = iota
	transportStrictHTTP
	transportDirectLocal
)

func resolveTransportMode(opts GlobalOptions) transportMode {
	if opts.Direct {
		return transportDirectLocal
	}
	if opts.ServerFlagExplicit {
		return transportStrictHTTP
	}
	if opts.ServerEnvExplicit {
		return transportStrictHTTP
	}
	return transportAuto
}

func normalizeDataDir(raw string) string {
	cfg := config.Defaults()
	if strings.TrimSpace(raw) != "" {
		cfg.DataDir = raw
	}
	_ = cfg.Finalize()
	return cfg.DataDir
}

// openClient resolves the transport for a CLI command according to Auto-Direct rules
// and returns a ready Client plus a cleanup function that MUST be deferred.
func (r *Runner) openClient(ctx context.Context, opts GlobalOptions) (*Client, func(), error) {
	noop := func() {}
	mode := resolveTransportMode(opts)
	switch mode {
	case transportStrictHTTP:
		return NewClient(opts.Server, opts.Token, r.HTTPClient), noop, nil
	case transportDirectLocal:
		return openDirectLocalClient(ctx, opts.DataDir, opts.Token)
	default:
		if liveURL, ok := r.probeLocalServer(ctx, opts.DataDir, !opts.DataFlagExplicit); ok {
			return NewClient(liveURL, opts.Token, r.HTTPClient), noop, nil
		}
		return openDirectLocalClient(ctx, opts.DataDir, opts.Token)
	}
}

// probeLocalServer checks whether a local Mote HTTP server is currently running for dataDir:
//  1. Reads <data_dir>/server.json and probes GET <url>/healthz (total timeout <= 750ms),
//     verifying that the server's reported data_dir (when present) matches dataDir.
//  2. Falls back to probing Runner.DefaultServerURL (when explicitly configured) or
//     http://127.0.0.1:5230 when allowDefaultFallback is true and dataDir matches the
//     active default/bootstrap directory — still verifying matching data_dir so commands
//     never route mutations to a different workspace.
func (r *Runner) probeLocalServer(ctx context.Context, dataDir string, allowDefaultFallback bool) (string, bool) {
	normDir := normalizeDataDir(dataDir)
	candidates := make([]string, 0, 2)
	addCandidate := func(raw string) {
		u := strings.TrimRight(strings.TrimSpace(raw), "/")
		if u == "" {
			return
		}
		for _, existing := range candidates {
			if existing == u {
				return
			}
		}
		candidates = append(candidates, u)
	}

	if info, err := config.ReadServerInfo(normDir); err == nil && info != nil {
		addCandidate(info.URL)
	}

	if override := strings.TrimSpace(r.DefaultServerURL); override != "" {
		addCandidate(override)
	} else if allowDefaultFallback {
		defaultEffective := config.LoadBootstrapDataDir()
		if defaultEffective == "" {
			defaultEffective = config.DefaultDataDir()
		}
		if config.SameDataDirPath(normDir, defaultEffective) {
			addCandidate(defaultLocalServerURL)
		}
	}

	for _, baseURL := range candidates {
		if probeHealthz(ctx, baseURL, normDir, r.HTTPClient) {
			return baseURL, true
		}
	}
	return "", false
}

func probeHealthz(ctx context.Context, baseURL, expectedDataDir string, baseClient *http.Client) bool {
	probeCtx, cancel := context.WithTimeout(ctx, localProbeTimeout)
	defer cancel()

	var client *http.Client
	if baseClient != nil {
		cp := *baseClient
		cp.Timeout = localProbeTimeout
		client = &cp
	} else {
		client = &http.Client{
			Timeout: localProbeTimeout,
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout:   300 * time.Millisecond,
					KeepAlive: -1,
				}).DialContext,
				DisableKeepAlives: true,
			},
		}
	}

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/healthz", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}

	// If the server advertises its active data_dir in /healthz, require it to match expectedDataDir
	// so CLI/MCP never accidentally route mutations into a different workspace.
	if strings.TrimSpace(expectedDataDir) != "" && len(bytes.TrimSpace(body)) > 0 {
		var payload struct {
			DataDir string `json:"data_dir"`
		}
		if json.Unmarshal(body, &payload) == nil && strings.TrimSpace(payload.DataDir) != "" {
			if !config.SameDataDirPath(payload.DataDir, expectedDataDir) {
				return false
			}
		}
	}
	return true
}

// openDirectLocalClient opens <data_dir>/mote.db (SQLite WAL) + <data_dir>/assets locally
// and routes all CLI HTTP requests directly through server.New(...).Handler() in-memory
// without binding any TCP port.
func openDirectLocalClient(ctx context.Context, dataDir, token string) (*Client, func(), error) {
	cfg := config.Defaults()
	if strings.TrimSpace(dataDir) != "" {
		cfg.DataDir = dataDir
	}
	if err := cfg.Finalize(); err != nil {
		return nil, nil, err
	}

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		return nil, nil, fmt.Errorf("open local mote db (%s): %w", cfg.DBPath(), err)
	}

	localStore, err := local.New(cfg.DataDir)
	if err != nil {
		_ = store.Close()
		return nil, nil, fmt.Errorf("init local assets storage (%s): %w", cfg.AssetsDir(), err)
	}

	broker := events.NewBroker()
	blobSvc := blob.NewService(store, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(store, broker)
	ops.SetDataDir(cfg.DataDir)
	desktopSettings := config.NewDesktopSettingsStore(cfg)

	syncMgr, err := syncfolder.OpenForDataDir(store, cfg.DataDir, nil)
	if err != nil {
		_ = store.Close()
		return nil, nil, fmt.Errorf("init sync folder manager: %w", err)
	}
	if syncMgr != nil && ops != nil {
		syncMgr.SetOnRemoteNotesApplied(func(rCtx context.Context) {
			_, _ = ops.ResolveAllPendingLinks(rCtx)
		})
	}

	relayMgr, err := syncfolder.NewRelayManager(syncfolder.RelayOptions{
		Store:       store,
		DataDir:     cfg.DataDir,
		SyncManager: syncMgr,
		NoteOps:     ops,
		BlobService: blobSvc,
		OnRemoteNotesApplied: func(rCtx context.Context) {
			if ops != nil {
				_, _ = ops.ResolveAllPendingLinks(rCtx)
			}
		},
	})
	if err != nil {
		if syncMgr != nil {
			syncMgr.Close()
		}
		_ = store.Close()
		return nil, nil, fmt.Errorf("init peer relay manager: %w", err)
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
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:         "cli-direct",
	})

	memClient := &http.Client{
		Transport: handlerRoundTripper{handler: srv.Handler()},
	}
	cleanup := func() {
		if relayMgr != nil {
			relayMgr.Close()
		}
		if syncMgr != nil {
			syncMgr.Close()
		}
		_ = store.Close()
	}
	return NewClient("http://127.0.0.1", token, memClient), cleanup, nil
}

// openDirectMCPEngine opens <data_dir>/mote.db (SQLite WAL) locally and returns an in-process
// mcp.Engine without binding any TCP port.
func openDirectMCPEngine(ctx context.Context, dataDir string) (*mcp.Engine, func(), error) {
	cfg := config.Defaults()
	if strings.TrimSpace(dataDir) != "" {
		cfg.DataDir = dataDir
	}
	if err := cfg.Finalize(); err != nil {
		return nil, nil, err
	}

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		return nil, nil, fmt.Errorf("open local mote db (%s): %w", cfg.DBPath(), err)
	}

	ops := noteops.NewService(store, events.NewBroker())
	ops.SetDataDir(cfg.DataDir)
	var blobSvc *blob.Service
	if localStore, lsErr := local.New(cfg.DataDir); lsErr == nil {
		blobSvc = blob.NewService(store, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
		ops.SetBlobService(blobSvc)
	}
	syncMgr, err := syncfolder.OpenForDataDir(store, cfg.DataDir, nil)
	if err != nil {
		_ = store.Close()
		return nil, nil, fmt.Errorf("init sync folder manager: %w", err)
	}
	if syncMgr != nil && ops != nil {
		syncMgr.SetOnRemoteNotesApplied(func(rCtx context.Context) {
			_, _ = ops.ResolveAllPendingLinks(rCtx)
		})
	}
	if syncMgr.Enabled() {
		syncMgr.Start(ctx)
	}

	engine := mcp.NewEngine(ops, "cli-direct")
	ext := mcp.EngineExtras{
		BlobService: blobSvc,
		DataDir:     cfg.DataDir,
	}
	if syncMgr != nil {
		sm := syncMgr
		ext.SyncStatusFn = func() any { return sm.Status() }
		ext.SyncNowFn = func(ctx context.Context) (any, error) {
			if !sm.Enabled() {
				return nil, fmt.Errorf("sync folder is not configured")
			}
			sm.InvalidateBlobCache()
			rep, err := sm.SyncNow(ctx)
			if err != nil {
				return nil, err
			}
			return map[string]any{"status": sm.Status(), "report": rep}, nil
		}
		ext.SyncGCFn = func(ctx context.Context, dryRun bool) (any, error) {
			if !sm.Enabled() {
				return nil, fmt.Errorf("sync folder is not configured")
			}
			return sm.GC(ctx, syncfolder.GCOptions{DryRun: dryRun})
		}
	}
	engine.SetExtras(ext)
	cleanup := func() {
		if syncMgr != nil {
			syncMgr.Close()
		}
		_ = store.Close()
	}
	return engine, cleanup, nil
}

// handlerRoundTripper executes http.Request directly against an in-process http.Handler
// with zero sockets and without importing net/http/httptest.
type handlerRoundTripper struct {
	handler http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	r := req.Clone(req.Context())
	if r.Host == "" {
		r.Host = r.URL.Host
	}
	if r.Host == "" {
		r.Host = "127.0.0.1"
	}
	if r.RemoteAddr == "" {
		r.RemoteAddr = "127.0.0.1:0"
	}
	if r.Body == nil {
		r.Body = http.NoBody
	}
	rw := newMemResponseWriter()
	rt.handler.ServeHTTP(rw, r)
	return rw.result(req), nil
}

type memResponseWriter struct {
	header      http.Header
	body        bytes.Buffer
	statusCode  int
	wroteHeader bool
}

func newMemResponseWriter() *memResponseWriter {
	return &memResponseWriter{
		header: make(http.Header),
	}
}

func (w *memResponseWriter) Header() http.Header {
	return w.header
}

func (w *memResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.statusCode = code
	w.wroteHeader = true
}

func (w *memResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.body.Write(p)
}

func (w *memResponseWriter) Flush() {}

func (w *memResponseWriter) result(req *http.Request) *http.Response {
	code := w.statusCode
	if code == 0 {
		code = http.StatusOK
	}
	bodyCopy := append([]byte(nil), w.body.Bytes()...)
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", code, http.StatusText(code)),
		StatusCode:    code,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        w.header.Clone(),
		Body:          io.NopCloser(bytes.NewReader(bodyCopy)),
		ContentLength: int64(len(bodyCopy)),
		Request:       req,
	}
}

func newAutoMCPHTTPClient(base *http.Client) *http.Client {
	if base != nil {
		return base
	}
	return &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   localProbeTimeout,
				KeepAlive: 30 * time.Second,
			}).DialContext,
		},
	}
}

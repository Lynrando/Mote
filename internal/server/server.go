package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/hub"
	"github.com/Lynrando/Mote/internal/service/noteops"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/storage"
)

// Dependencies bundles all services required to assemble the HTTP server.
type Dependencies struct {
	Config        *config.Config
	Store         db.Store
	Registry      *storage.StorageRegistry
	Hub           *hub.Hub
	SyncService   *syncsvc.Service
	CRDTService   *crdt.Service
	BlobService   *blob.Service
	NoteOps       *noteops.Service
	Authenticator Authenticator
	DistFS        fs.FS
	Logger        *slog.Logger
	Version       string
}

// Server wraps the standard net/http server, routing mux, and middleware chain.
type Server struct {
	cfg        *config.Config
	store      db.Store
	registry   *storage.StorageRegistry
	hub        *hub.Hub
	syncSvc    *syncsvc.Service
	crdtSvc    *crdt.Service
	blobSvc    *blob.Service
	noteOps    *noteops.Service
	mcpHandler *mcp.HTTPHandler
	auth       Authenticator
	distFS     fs.FS
	logger     *slog.Logger

	sseKeepaliveInterval time.Duration
	handler              http.Handler
}

// New constructs a configured Server using Go 1.22+ standard net/http ServeMux.
func New(deps Dependencies) *Server {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.Authenticator == nil {
		deps.Authenticator = NoopAuthenticator{}
	}
	ops := deps.NoteOps
	if ops == nil && deps.Store != nil && deps.SyncService != nil && deps.CRDTService != nil {
		ops = noteops.NewService(deps.Store, deps.SyncService, deps.CRDTService)
	}
	var mcpHandler *mcp.HTTPHandler
	if ops != nil {
		mcpHandler = mcp.NewHTTPHandler(mcp.NewEngine(ops, deps.Version))
	}
	s := &Server{
		cfg:                  deps.Config,
		store:                deps.Store,
		registry:             deps.Registry,
		hub:                  deps.Hub,
		syncSvc:              deps.SyncService,
		crdtSvc:              deps.CRDTService,
		blobSvc:              deps.BlobService,
		noteOps:              ops,
		mcpHandler:           mcpHandler,
		auth:                 deps.Authenticator,
		distFS:               deps.DistFS,
		logger:               deps.Logger,
		sseKeepaliveInterval: 25 * time.Second,
	}
	s.handler = s.buildHandler()
	return s
}

// SetSSEKeepaliveInterval overrides the 25s SSE keepalive interval (for tests).
func (s *Server) SetSSEKeepaliveInterval(d time.Duration) {
	if d > 0 {
		s.sseKeepaliveInterval = d
	}
}

// Handler returns the fully wrapped root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()

	// Health & readiness probes
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	// Meta & devices
	mux.HandleFunc("GET /api/v1/meta", s.handleMeta)
	mux.HandleFunc("POST /api/v1/devices/register", s.handleDeviceRegister)

	// Structured sync & SSE
	mux.HandleFunc("GET /api/v1/sync/bootstrap", s.handleSyncBootstrap)
	mux.HandleFunc("POST /api/v1/sync/push", s.handleSyncPush)
	mux.HandleFunc("GET /api/v1/sync/pull", s.handleSyncPull)
	mux.HandleFunc("GET /api/v1/sync/stream", s.handleSyncStream)

	// Opaque CRDT endpoints
	mux.HandleFunc("POST /api/v1/notes/{id}/crdt/updates", s.handleCRDTAppendUpdate)
	mux.HandleFunc("GET /api/v1/notes/{id}/crdt/state", s.handleCRDTGetState)
	mux.HandleFunc("POST /api/v1/notes/{id}/crdt/snapshot", s.handleCRDTSaveSnapshot)

	// High-level REST endpoints for CLI, shortcuts, and third-party scripts (zero conflict with /crdt/*)
	mux.HandleFunc("GET /api/v1/notes", s.handleListOrSearchNotes)
	mux.HandleFunc("POST /api/v1/notes", s.handleCreateNote)
	mux.HandleFunc("GET /api/v1/notes/{id}", s.handleGetNote)
	mux.HandleFunc("PATCH /api/v1/notes/{id}", s.handleUpdateNoteMeta)
	mux.HandleFunc("DELETE /api/v1/notes/{id}", s.handleDeleteNote)
	mux.HandleFunc("POST /api/v1/notes/{id}/append", s.handleAppendNote)
	mux.HandleFunc("POST /api/v1/notes/{id}/restore", s.handleRestoreNote)
	mux.HandleFunc("GET /api/v1/folders", s.handleListFolders)
	mux.HandleFunc("POST /api/v1/folders", s.handleCreateFolder)
	mux.HandleFunc("DELETE /api/v1/folders/{id}", s.handleDeleteFolder)
	mux.HandleFunc("GET /api/v1/tags", s.handleListTags)

	// Streamable HTTP MCP endpoint
	if s.mcpHandler != nil {
		mux.Handle("/mcp", s.mcpHandler)
	}

	// Content-addressed blob endpoints
	mux.HandleFunc("POST /api/v1/blobs/exists", s.handleBlobsExists)
	mux.HandleFunc("PUT /api/v1/blobs/{sha256}", s.handleBlobPut)
	mux.HandleFunc("GET /api/v1/blobs/{sha256}", s.handleBlobGet)

	// Embedded SPA static & fallback handler
	mux.Handle("/", NewSPAHandler(s.distFS))

	// Assemble middleware stack (outermost executes first):
	// Recover -> RequestID -> Logging -> HostGuard -> CORS -> CSRFDeviceHeader -> AuthMiddleware -> mux
	var h http.Handler = mux
	h = AuthMiddleware(s.auth)(h)
	h = CSRFDeviceHeaderMiddleware(h)
	h = CORSMiddleware(s.cfg.CORSOrigins)(h)
	h = HostGuardMiddleware(s.cfg.IsLoopbackAddr())(h)
	h = LoggingMiddleware(s.logger)(h)
	h = RequestIDMiddleware(h)
	h = RecoverMiddleware(s.logger)(h)
	return h
}

// ListenAndServe runs the HTTP server until ctx is cancelled, then shuts down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	LogSecurityWarningIfNeeded(s.logger, s.cfg)

	httpSrv := &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout is intentionally 0 so long-lived SSE streams are not terminated.
	}

	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("mote server starting",
			"addr", s.cfg.Addr,
			"db_driver", s.cfg.DB.Driver,
			"storage_default", s.cfg.Storage.Default,
			"auth_mode", s.cfg.AuthMode,
		)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s.logger.Info("mote server shutting down gracefully")
		return httpSrv.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

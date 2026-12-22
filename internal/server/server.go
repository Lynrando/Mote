package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/mcp"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

// Dependencies bundles all services required to assemble the local Mote HTTP server.
type Dependencies struct {
	Config          *config.Config
	Store           db.Store
	Broker          *events.Broker
	BlobService     *blob.Service
	NoteOps         *noteops.Service
	DesktopSettings *config.DesktopSettingsStore
	SyncManager     *syncfolder.Manager
	RelayManager    *syncfolder.RelayManager
	DesktopOpenURL  func(rawURL string) error
	SessionToken    string
	Logger          *slog.Logger
	Version         string
}

// Server wraps the standard net/http server, routing mux, and middleware chain.
type Server struct {
	cfg             *config.Config
	store           db.Store
	broker          *events.Broker
	blobSvc         *blob.Service
	uploadMgr       *blob.UploadManager
	noteOps         *noteops.Service
	desktopSettings *config.DesktopSettingsStore
	syncMgr         *syncfolder.Manager
	relayMgr        *syncfolder.RelayManager
	mcpHandler      *mcp.HTTPHandler
	logger          *slog.Logger
	version         string
	sessionToken    string

	sseKeepaliveInterval time.Duration
	handler              http.Handler

	desktopOpenURLMu sync.RWMutex
	desktopOpenURLFn func(rawURL string) error

	serverInfoReadyOnce sync.Once
	serverInfoReadyCh   chan struct{}

	updater      serverUpdaterState
	previewCache notePreviewCache
}

// New constructs a configured local Server using Go 1.22+ standard net/http ServeMux.
func New(deps Dependencies) *Server {
	if deps.Config == nil {
		deps.Config = config.Defaults()
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.Broker == nil {
		deps.Broker = events.NewBroker()
	}
	ops := deps.NoteOps
	if ops == nil && deps.Store != nil {
		ops = noteops.NewService(deps.Store, deps.Broker)
	}
	if ops != nil && deps.BlobService != nil {
		ops.SetBlobService(deps.BlobService)
	}
	if ops != nil && deps.Config != nil && ops.DataDir() == "" {
		ops.SetDataDir(deps.Config.DataDir)
	}
	desktopSettings := deps.DesktopSettings
	if desktopSettings == nil {
		desktopSettings = config.NewDesktopSettingsStore(deps.Config)
	}
	var mcpHandler *mcp.HTTPHandler
	var mcpEngine *mcp.Engine
	if ops != nil {
		mcpEngine = mcp.NewEngine(ops, deps.Version)
		mcpHandler = mcp.NewHTTPHandler(mcpEngine)
	}
	sessionToken := strings.TrimSpace(deps.SessionToken)
	if sessionToken == "" {
		sessionToken = strings.TrimSpace(os.Getenv("MOTE_SESSION_TOKEN"))
	}
	s := &Server{
		cfg:                  deps.Config,
		store:                deps.Store,
		broker:               deps.Broker,
		blobSvc:              deps.BlobService,
		uploadMgr:            blob.NewUploadManager(deps.Config.MaxBlobBytes(), ""),
		noteOps:              ops,
		desktopSettings:      desktopSettings,
		syncMgr:              deps.SyncManager,
		relayMgr:             deps.RelayManager,
		mcpHandler:           mcpHandler,
		logger:               deps.Logger,
		version:              deps.Version,
		sessionToken:         sessionToken,
		sseKeepaliveInterval: 25 * time.Second,
		desktopOpenURLFn:     deps.DesktopOpenURL,
		serverInfoReadyCh:    make(chan struct{}),
	}
	if mcpEngine != nil {
		dataDir := ""
		if deps.Config != nil {
			dataDir = deps.Config.DataDir
		}
		ext := mcp.EngineExtras{
			BlobService:   deps.BlobService,
			UploadManager: s.uploadMgr,
			DataDir:       dataDir,
			OpenURLFn: func(rawURL string) error {
				if fn := s.getDesktopOpenURLHandler(); fn != nil {
					return fn(rawURL)
				}
				if s.broker != nil {
					s.broker.Publish(model.ChangeEvent{Entity: "desktop", ID: rawURL, Action: "open_url"})
				}
				return nil
			},
		}
		if deps.SyncManager != nil {
			sm := deps.SyncManager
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
		mcpEngine.SetExtras(ext)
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

// SetDesktopOpenURLHandler registers or clears the callback invoked by POST /api/v1/desktop/open-url
// to navigate an attached native desktop window to a validated mote:// deep link.
func (s *Server) SetDesktopOpenURLHandler(fn func(rawURL string) error) {
	if s == nil {
		return
	}
	s.desktopOpenURLMu.Lock()
	s.desktopOpenURLFn = fn
	s.desktopOpenURLMu.Unlock()
}

func (s *Server) getDesktopOpenURLHandler() func(rawURL string) error {
	if s == nil {
		return nil
	}
	s.desktopOpenURLMu.RLock()
	fn := s.desktopOpenURLFn
	s.desktopOpenURLMu.RUnlock()
	return fn
}

// Handler returns the fully wrapped root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()

	// Health, local meta, sync folder & desktop settings
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)
	mux.HandleFunc("GET /api/v1/meta", s.handleMeta)
	mux.HandleFunc("GET /api/v1/sync/status", s.handleGetSyncStatus)
	mux.HandleFunc("POST /api/v1/sync/inspect", s.handlePostSyncInspect)
	mux.HandleFunc("PUT /api/v1/sync/config", s.handlePutSyncConfig)
	mux.HandleFunc("POST /api/v1/sync/now", s.handlePostSyncNow)
	mux.HandleFunc("POST /api/v1/sync/unlock", s.handlePostSyncUnlock)
	mux.HandleFunc("POST /api/v1/sync/lock", s.handlePostSyncLock)
	mux.HandleFunc("POST /api/v1/sync/passphrase", s.handlePostSyncPassphrase)
	mux.HandleFunc("POST /api/v1/sync/recovery/ack", s.handlePostSyncRecoveryAck)
	mux.HandleFunc("POST /api/v1/sync/gc", s.handlePostSyncGC)
	mux.HandleFunc("GET /api/v1/sync/relay/status", s.handleGetRelayStatus)
	mux.HandleFunc("POST /api/v1/sync/relay/prepare", s.handlePostRelayPrepare)
	mux.HandleFunc("POST /api/v1/sync/relay/connect", s.handlePostRelayConnect)
	mux.HandleFunc("POST /api/v1/sync/relay/now", s.handlePostRelayNow)
	mux.HandleFunc("DELETE /api/v1/sync/relay", s.handleDeleteRelay)
	mux.HandleFunc("GET /api/v1/desktop/settings", s.handleGetDesktopSettings)
	mux.HandleFunc("PATCH /api/v1/desktop/settings", s.handlePatchDesktopSettings)
	mux.HandleFunc("POST /api/v1/desktop/open-url", s.handlePostDesktopOpenURL)
	mux.HandleFunc("GET /api/v1/ui-prefs", s.handleGetUIPrefs)
	mux.HandleFunc("PATCH /api/v1/ui-prefs", s.handlePatchUIPrefs)
	mux.HandleFunc("GET /api/v1/vaults", s.handleGetVaults)
	mux.HandleFunc("POST /api/v1/vaults/record", s.handleRecordVault)
	mux.HandleFunc("POST /api/v1/vaults/remove", s.handleRemoveRecentVault)
	mux.HandleFunc("POST /api/v1/markdown/parse", s.handleMarkdownParse)
	mux.HandleFunc("POST /api/v1/markdown/stringify", s.handleMarkdownStringify)
	mux.HandleFunc("GET /api/v1/trash", s.handleListTrash)
	mux.HandleFunc("DELETE /api/v1/trash", s.handleEmptyTrash)
	mux.HandleFunc("GET /api/v1/status", s.handleWorkspaceStatus)
	mux.HandleFunc("GET /api/v1/graph", s.handleGetGraph)
	mux.HandleFunc("GET /api/v1/sidecar/metrics", s.handleSidecarMetrics)

	// Workspace snapshot & real-time SSE
	mux.HandleFunc("GET /api/v1/workspace", s.handleWorkspace)
	mux.HandleFunc("GET /api/v1/events", s.handleEventsSSE)
	mux.HandleFunc("GET /events", s.handleEventsSSE)

	// Notes CRUD + append + restore + backlinks + headings + revisions + single-note markdown export
	mux.HandleFunc("GET /api/v1/notes", s.handleListOrSearchNotes)
	mux.HandleFunc("GET /api/v1/notes/search", s.handleListOrSearchNotes)
	mux.HandleFunc("POST /api/v1/notes/previews", s.handleNotePreviews)
	mux.HandleFunc("POST /api/v1/notes", s.handleCreateNote)
	mux.HandleFunc("GET /api/v1/notes/{id}", s.handleGetNote)
	mux.HandleFunc("PATCH /api/v1/notes/{id}", s.handleUpdateNote)
	mux.HandleFunc("DELETE /api/v1/notes/{id}", s.handleDeleteNote)
	mux.HandleFunc("POST /api/v1/notes/{id}/append", s.handleAppendNote)
	mux.HandleFunc("POST /api/v1/notes/{id}/restore", s.handleRestoreNote)
	mux.HandleFunc("GET /api/v1/notes/{id}/backlinks", s.handleGetNoteBacklinks)
	mux.HandleFunc("GET /api/v1/notes/{id}/unlinked-mentions", s.handleGetNoteUnlinkedMentions)
	mux.HandleFunc("POST /api/v1/notes/{id}/link-mention", s.handleLinkNoteMention)
	mux.HandleFunc("GET /api/v1/notes/{id}/headings", s.handleGetNoteHeadings)
	mux.HandleFunc("GET /api/v1/notes/{id}/revisions", s.handleListNoteRevisions)
	mux.HandleFunc("POST /api/v1/notes/{id}/revisions", s.handleCreateNoteRevision)
	mux.HandleFunc("GET /api/v1/notes/{id}/revisions/{revId}", s.handleGetNoteRevision)
	mux.HandleFunc("POST /api/v1/notes/{id}/revisions/{revId}/restore", s.handleRestoreNoteRevision)
	mux.HandleFunc("GET /api/v1/notes/{id}/blocks", s.handleListNoteBlocks)
	mux.HandleFunc("POST /api/v1/notes/{id}/blocks", s.handleInsertNoteBlocks)
	mux.HandleFunc("GET /api/v1/notes/{id}/blocks/{blockRef}", s.handleGetNoteBlock)
	mux.HandleFunc("PATCH /api/v1/notes/{id}/blocks/{blockRef}", s.handleUpdateNoteBlock)
	mux.HandleFunc("POST /api/v1/notes/{id}/blocks/{blockRef}/convert", s.handleConvertNoteBlock)
	mux.HandleFunc("POST /api/v1/notes/{id}/blocks/{blockRef}/move", s.handleMoveNoteBlock)
	mux.HandleFunc("DELETE /api/v1/notes/{id}/blocks/{blockRef}", s.handleDeleteNoteBlock)
	mux.HandleFunc("GET /api/v1/notes/{id}/export", s.handleExportNote)
	mux.HandleFunc("GET /api/v1/notes/{id}/export/md", s.handleExportNoteMD)

	// Comments (inline selection threads, block comments, page comments)
	mux.HandleFunc("GET /api/v1/notes/{id}/comments", s.handleListNoteComments)
	mux.HandleFunc("POST /api/v1/notes/{id}/comments", s.handleCreateNoteComment)
	mux.HandleFunc("GET /api/v1/comments/{threadId}", s.handleGetCommentThread)
	mux.HandleFunc("POST /api/v1/comments/{threadId}/replies", s.handleReplyCommentThread)
	mux.HandleFunc("POST /api/v1/comments/{threadId}/resolve", s.handleResolveCommentThread)
	mux.HandleFunc("PATCH /api/v1/comments/messages/{msgId}", s.handleEditCommentMessage)
	mux.HandleFunc("DELETE /api/v1/comments/{id}", s.handleDeleteComment)

	// Folders
	mux.HandleFunc("GET /api/v1/folders", s.handleListFolders)
	mux.HandleFunc("POST /api/v1/folders", s.handleCreateFolder)
	mux.HandleFunc("GET /api/v1/folders/{id}", s.handleGetFolder)
	mux.HandleFunc("PATCH /api/v1/folders/{id}", s.handleUpdateFolder)
	mux.HandleFunc("DELETE /api/v1/folders/{id}", s.handleDeleteFolder)
	mux.HandleFunc("POST /api/v1/folders/{id}/restore", s.handleRestoreFolder)

	// Single optional database
	mux.HandleFunc("POST /api/v1/database/enable", s.handleEnableDatabase)
	mux.HandleFunc("PATCH /api/v1/database", s.handleUpdateDatabase)
	mux.HandleFunc("DELETE /api/v1/database", s.handleDisableDatabase)

	// Properties & note property values
	mux.HandleFunc("POST /api/v1/properties", s.handleCreateProperty)
	mux.HandleFunc("PATCH /api/v1/properties/{id}", s.handleUpdateProperty)
	mux.HandleFunc("DELETE /api/v1/properties/{id}", s.handleDeleteProperty)
	mux.HandleFunc("PUT /api/v1/notes/{id}/properties/{propId}", s.handleSetNotePropertyValue)
	mux.HandleFunc("DELETE /api/v1/notes/{id}/properties/{propId}", s.handleDeleteNotePropertyValue)

	// Views
	mux.HandleFunc("POST /api/v1/views", s.handleCreateView)
	mux.HandleFunc("PATCH /api/v1/views/{id}", s.handleUpdateView)
	mux.HandleFunc("DELETE /api/v1/views/{id}", s.handleDeleteView)

	// Multi-Collections, Properties, Custom Views & Records
	mux.HandleFunc("GET /api/v1/collections", s.handleListCollections)
	mux.HandleFunc("POST /api/v1/collections", s.handleCreateCollection)
	mux.HandleFunc("GET /api/v1/collections/{id}", s.handleGetCollection)
	mux.HandleFunc("PATCH /api/v1/collections/{id}", s.handleUpdateCollection)
	mux.HandleFunc("DELETE /api/v1/collections/{id}", s.handleDeleteCollection)
	mux.HandleFunc("POST /api/v1/collections/{id}/restore", s.handleRestoreCollection)
	mux.HandleFunc("GET /api/v1/collections/{id}/properties", s.handleListCollectionProperties)
	mux.HandleFunc("POST /api/v1/collections/{id}/properties", s.handleCreateCollectionProperty)
	mux.HandleFunc("PATCH /api/v1/collections/{id}/properties/{propRef}", s.handleUpdateCollectionProperty)
	mux.HandleFunc("DELETE /api/v1/collections/{id}/properties/{propRef}", s.handleDeleteCollectionProperty)
	mux.HandleFunc("GET /api/v1/collections/{id}/views", s.handleListCollectionViews)
	mux.HandleFunc("POST /api/v1/collections/{id}/views", s.handleCreateCollectionView)
	mux.HandleFunc("PATCH /api/v1/collections/{id}/views/{viewRef}", s.handleUpdateCollectionView)
	mux.HandleFunc("POST /api/v1/collections/{id}/views/{viewRef}/duplicate", s.handleDuplicateCollectionView)
	mux.HandleFunc("POST /api/v1/collections/{id}/views/reorder", s.handleReorderCollectionViews)
	mux.HandleFunc("DELETE /api/v1/collections/{id}/views/{viewRef}", s.handleDeleteCollectionView)
	mux.HandleFunc("GET /api/v1/collections/{id}/records", s.handleListCollectionRecords)
	mux.HandleFunc("POST /api/v1/collections/{id}/records", s.handleCreateCollectionRecord)
	mux.HandleFunc("POST /api/v1/collections/{id}/records/upsert", s.handleUpsertCollectionRecords)
	mux.HandleFunc("GET /api/v1/collections/{id}/records/{recordRef}", s.handleGetCollectionRecord)
	mux.HandleFunc("PATCH /api/v1/collections/{id}/records/{recordRef}", s.handleUpdateCollectionRecord)
	mux.HandleFunc("DELETE /api/v1/collections/{id}/records/{recordRef}", s.handleDeleteCollectionRecord)
	mux.HandleFunc("GET /api/v1/collections/{id}/templates", s.handleListCollectionTemplates)
	mux.HandleFunc("POST /api/v1/collections/{id}/templates", s.handleCreateCollectionTemplate)
	mux.HandleFunc("DELETE /api/v1/collections/{id}/templates/default", s.handleClearDefaultCollectionTemplate)
	mux.HandleFunc("POST /api/v1/collections/{id}/templates/instantiate", s.handleInstantiateDefaultCollectionTemplate)
	mux.HandleFunc("GET /api/v1/collections/{id}/templates/{tplRef}", s.handleGetCollectionTemplate)
	mux.HandleFunc("PATCH /api/v1/collections/{id}/templates/{tplRef}", s.handleUpdateCollectionTemplate)
	mux.HandleFunc("DELETE /api/v1/collections/{id}/templates/{tplRef}", s.handleDeleteCollectionTemplate)
	mux.HandleFunc("POST /api/v1/collections/{id}/templates/{tplRef}/duplicate", s.handleDuplicateCollectionTemplate)
	mux.HandleFunc("POST /api/v1/collections/{id}/templates/{tplRef}/default", s.handleSetDefaultCollectionTemplate)
	mux.HandleFunc("POST /api/v1/collections/{id}/templates/{tplRef}/instantiate", s.handleInstantiateCollectionTemplate)

	// Templates
	mux.HandleFunc("GET /api/v1/templates", s.handleListTemplates)
	mux.HandleFunc("POST /api/v1/templates", s.handleCreateTemplate)
	mux.HandleFunc("GET /api/v1/templates/{id}", s.handleGetTemplate)
	mux.HandleFunc("PATCH /api/v1/templates/{id}", s.handleUpdateTemplate)
	mux.HandleFunc("DELETE /api/v1/templates/{id}", s.handleDeleteTemplate)
	mux.HandleFunc("POST /api/v1/templates/{id}/instantiate", s.handleInstantiateTemplate)

	// Whiteboards
	mux.HandleFunc("GET /api/v1/whiteboards", s.handleListWhiteboards)
	mux.HandleFunc("POST /api/v1/whiteboards", s.handleCreateWhiteboard)
	mux.HandleFunc("POST /api/v1/whiteboards/from-mermaid", s.handleWhiteboardFromMermaid)
	mux.HandleFunc("GET /api/v1/whiteboards/{id}/mermaid", s.handleWhiteboardToMermaid)
	mux.HandleFunc("GET /api/v1/whiteboards/{id}", s.handleGetWhiteboard)
	mux.HandleFunc("PATCH /api/v1/whiteboards/{id}", s.handleUpdateWhiteboard)
	mux.HandleFunc("DELETE /api/v1/whiteboards/{id}", s.handleDeleteWhiteboard)
	mux.HandleFunc("POST /api/v1/whiteboards/{id}/restore", s.handleRestoreWhiteboard)
	mux.HandleFunc("POST /api/v1/whiteboards/{id}/attach-note", s.handleAttachNoteToWhiteboard)
	mux.HandleFunc("DELETE /api/v1/whiteboards/{id}/attach-note/{noteId}", s.handleDetachNoteFromWhiteboard)
	mux.HandleFunc("GET /api/v1/whiteboards/{id}/svg", s.handleExportWhiteboardSVG)
	mux.HandleFunc("GET /api/v1/whiteboards/{id}/elements", s.handleListWhiteboardElements)
	mux.HandleFunc("POST /api/v1/whiteboards/{id}/elements", s.handleAddWhiteboardElement)
	mux.HandleFunc("PATCH /api/v1/whiteboards/{id}/elements/{elemId}", s.handleUpdateWhiteboardElement)
	mux.HandleFunc("DELETE /api/v1/whiteboards/{id}/elements/{elemId}", s.handleDeleteWhiteboardElement)
	mux.HandleFunc("POST /api/v1/whiteboards/{id}/connect", s.handleConnectWhiteboardElements)
	mux.HandleFunc("POST /api/v1/whiteboards/{id}/clear", s.handleClearWhiteboardElements)

	// Search, tags, export, import & demo workspace seeder
	mux.HandleFunc("GET /api/v1/search", s.handleSearch)
	mux.HandleFunc("GET /api/v1/tags", s.handleListTags)
	mux.HandleFunc("PATCH /api/v1/tags/{tag}", s.handleRenameTag)
	mux.HandleFunc("DELETE /api/v1/tags/{tag}", s.handleDeleteTag)

	// Agent-Native System Spaces: Skills, Inbox, Lint, Unified Agent Memory
	mux.HandleFunc("GET /api/v1/skills", s.handleListSkills)
	mux.HandleFunc("POST /api/v1/skills", s.handleCreateSkill)
	mux.HandleFunc("GET /api/v1/skills/config", s.handleGetSkillSyncConfig)
	mux.HandleFunc("PATCH /api/v1/skills/config", s.handleUpdateSkillSyncConfig)
	mux.HandleFunc("POST /api/v1/skills/sync", s.handleSyncSkills)
	mux.HandleFunc("POST /api/v1/skills/import", s.handleImportSkill)
	mux.HandleFunc("GET /api/v1/skills/{slug}", s.handleGetSkill)
	mux.HandleFunc("PATCH /api/v1/skills/{slug}", s.handleUpdateSkill)
	mux.HandleFunc("DELETE /api/v1/skills/{slug}", s.handleDeleteSkill)
	mux.HandleFunc("POST /api/v1/skills/{slug}/reset", s.handleResetBuiltinSkill)

	mux.HandleFunc("GET /api/v1/inbox", s.handleListInbox)
	mux.HandleFunc("POST /api/v1/inbox", s.handleCaptureInbox)
	mux.HandleFunc("GET /api/v1/inbox/policy", s.handleGetInboxPolicy)
	mux.HandleFunc("PATCH /api/v1/inbox/policy", s.handleUpdateInboxPolicy)
	mux.HandleFunc("POST /api/v1/inbox/sweep", s.handleSweepInbox)
	mux.HandleFunc("POST /api/v1/inbox/{id}/triage", s.handleTriageInboxItem)
	mux.HandleFunc("POST /api/v1/inbox/{id}/snooze", s.handleSnoozeInboxItem)

	mux.HandleFunc("POST /api/v1/lint", s.handleLintWorkspace)
	mux.HandleFunc("POST /api/v1/lint/fix", s.handleApplyLintFixes)

	mux.HandleFunc("GET /api/v1/memory", s.handleListMemories)
	mux.HandleFunc("POST /api/v1/memory", s.handleRemember)
	mux.HandleFunc("POST /api/v1/memory/recall", s.handleRecallMemories)
	mux.HandleFunc("POST /api/v1/memory/import", s.handleImportMemories)
	mux.HandleFunc("POST /api/v1/memory/export", s.handleExportMemories)
	mux.HandleFunc("GET /api/v1/memory/{id}", s.handleGetMemory)
	mux.HandleFunc("PATCH /api/v1/memory/{id}", s.handleUpdateMemory)
	mux.HandleFunc("DELETE /api/v1/memory/{id}", s.handleDeleteMemory)
	mux.HandleFunc("POST /api/v1/memory/{id}/verify", s.handleVerifyMemory)
	mux.HandleFunc("POST /api/v1/memory/{id}/supersede", s.handleSupersedeMemory)
	mux.HandleFunc("GET /api/v1/export/zip", s.handleExportZip)
	mux.HandleFunc("POST /api/v1/import/zip", s.handleImportZip)
	mux.HandleFunc("POST /api/v1/import/markdown", s.handleImportMarkdown)
	mux.HandleFunc("POST /api/v1/demo/seed", s.handleSeedDemo)

	// Content-addressed local blobs, one-time upload tickets & external image localization
	mux.HandleFunc("POST /api/v1/blobs", s.handleBlobUpload)
	mux.HandleFunc("PUT /api/v1/blobs/upload/{ticket}", s.handleBlobTicketUpload)
	mux.HandleFunc("POST /api/v1/blobs/upload/{ticket}", s.handleBlobTicketUpload)
	mux.HandleFunc("POST /api/v1/blobs/fetch-url", s.handleBlobFetchURL)
	mux.HandleFunc("GET /api/v1/blobs/{sha256}", s.handleBlobGet)

	// Software Updater
	mux.HandleFunc("GET /api/v1/update/status", s.handleUpdateStatus)
	mux.HandleFunc("POST /api/v1/update/check", s.handleUpdateCheck)
	mux.HandleFunc("POST /api/v1/update/download", s.handleUpdateDownload)
	mux.HandleFunc("POST /api/v1/update/apply", s.handleUpdateApply)

	// Streamable HTTP MCP endpoint
	if s.mcpHandler != nil {
		mux.Handle("/mcp", s.mcpHandler)
	}

	// JSON service info at / (pure native desktop app; no embedded web SPA)
	mux.HandleFunc("/", s.handleRoot)

	// Assemble middleware stack (outermost executes first):
	// Recover -> RequestID -> Logging -> HostGuard -> CORS -> SessionToken -> MCPContentType -> mux
	var h http.Handler = mux
	h = MCPContentTypeMiddleware(h)
	h = SessionTokenMiddleware(s.sessionToken)(h)
	h = CORSMiddleware(s.cfg.CORSOrigins)(h)
	h = HostGuardMiddleware(s.cfg.IsLoopbackAddr())(h)
	h = LoggingMiddleware(s.logger)(h)
	h = RequestIDMiddleware(h)
	h = RecoverMiddleware(s.logger)(h)
	return h
}

// NewHTTPServer builds an *http.Server wired to s.handler (WriteTimeout=0 for SSE).
func (s *Server) NewHTTPServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// ServerInfoReady returns a channel that is closed immediately once ServeListener finishes
// attempting to write <data_dir>/server.json.
func (s *Server) ServerInfoReady() <-chan struct{} {
	return s.serverInfoReadyCh
}

func (s *Server) markServerInfoReady() {
	s.serverInfoReadyOnce.Do(func() {
		if s.serverInfoReadyCh != nil {
			close(s.serverInfoReadyCh)
		}
	})
}

// ServeListener serves on an already-bound net.Listener until ctx is cancelled, then shuts down gracefully.
func (s *Server) ServeListener(ctx context.Context, ln net.Listener) error {
	defer s.markServerInfoReady()

	httpSrv := s.NewHTTPServer(ln.Addr().String())
	servingStarted := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("mote local server listening",
			"addr", ln.Addr().String(),
			"data_dir", s.cfg.DataDir,
		)
		close(servingStarted)
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	<-servingStarted

	if s.cfg != nil && strings.TrimSpace(s.cfg.DataDir) != "" {
		baseURL := config.BaseURLForAddr(ln.Addr().String())
		pid := os.Getpid()
		if err := config.WriteServerInfo(s.cfg.DataDir, baseURL, pid); err != nil {
			s.logger.Warn("failed to write server.json discovery file", "path", s.cfg.ServerInfoPath(), "error", err)
		} else {
			defer config.RemoveServerInfo(s.cfg.DataDir, pid)
		}
	}
	s.markServerInfoReady()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.logger.Info("mote local server shutting down gracefully")
		return httpSrv.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

// ListenAndServe binds s.cfg.Addr and runs until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	return s.ServeListener(ctx, ln)
}

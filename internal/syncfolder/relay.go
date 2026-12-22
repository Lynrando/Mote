package syncfolder

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	builtinSystemIDPrefix = "00000000-0000-7000-8000-"
	starterDemoIDPrefix   = "01950000-0000-7"

	relayDefaultDebounceDelay  = 300 * time.Millisecond
	relayDefaultPollInterval   = 25 * time.Second
	relayDefaultSSEIdleTimeout = 65 * time.Second
	relayPullPageLimit         = 200
	relayPushBatchLimit       = 200
	relayMaxPullPages         = 500
	relayMaxJSONResponseBytes = 32 << 20
	relayMaxBlobDownloadBytes = 256 << 20
)

var (
	// ErrRelayDisabled indicates peer HTTP relay sync is not currently enabled.
	ErrRelayDisabled = errors.New("peer relay sync is not configured")
	// ErrRelayUnauthorized indicates the remote peer rejected the relay session token (HTTP 401).
	ErrRelayUnauthorized = errors.New("Relay session revoked or unauthorized")
	// ErrInvalidRelayInput indicates malformed relay pairing or configuration input.
	ErrInvalidRelayInput = errors.New("invalid relay input")

	relayBlobRefPatterns = []*regexp.Regexp{
		regexp.MustCompile(`"cover_blob_hash"\s*:\s*"([0-9a-fA-F]{64})"`),
		regexp.MustCompile(`"sha256"\s*:\s*"([0-9a-fA-F]{64})"`),
		regexp.MustCompile(`assets/([0-9a-fA-F]{64})`),
		regexp.MustCompile(`/api/v1/blobs/([0-9a-fA-F]{64})`),
	}
)

// LocalDataSummary summarizes non-system, user-authored entities in the local SQLite database.
type LocalDataSummary struct {
	HasLocalUserData    bool `json:"has_local_user_data"`
	UserNoteCount       int  `json:"user_note_count"`
	UserFolderCount     int  `json:"user_folder_count"`
	UserDatabaseCount   int  `json:"user_database_count"`
	UserWhiteboardCount int  `json:"user_whiteboard_count"`
	UserEntityCount     int  `json:"user_entity_count"`
	HasDemoOnly         bool `json:"has_demo_only"`
}

// RelayPairPreview combines remote pairing inspection metadata with local workspace state.
type RelayPairPreview struct {
	Endpoint              string           `json:"endpoint"`
	EndpointHost          string           `json:"endpoint_host"`
	Valid                 bool             `json:"valid"`
	ExpiresInSeconds      int              `json:"expires_in_seconds,omitempty"`
	RemoteLabel           string           `json:"remote_label,omitempty"`
	RemoteNoteCount       int              `json:"remote_note_count"`
	RemoteFolderCount     int              `json:"remote_folder_count"`
	RemoteDatabaseCount   int              `json:"remote_database_count"`
	RemoteWhiteboardCount int              `json:"remote_whiteboard_count"`
	RemoteEntityCount     int              `json:"remote_entity_count"`
	Local                 LocalDataSummary `json:"local"`
	HasLocalUserData      bool             `json:"has_local_user_data"`
	HasDemoOnly           bool             `json:"has_demo_only"`
	FolderSyncActive      bool             `json:"folder_sync_active"`
	RecommendedMode       string           `json:"recommended_mode"`
}

// RelayStatus is a thread-safe, secret-free snapshot of peer HTTP relay sync state.
type RelayStatus struct {
	Enabled       bool      `json:"enabled"`
	Endpoint      string    `json:"endpoint,omitempty"`
	EndpointHost  string    `json:"endpoint_host,omitempty"`
	DeviceID      string    `json:"device_id,omitempty"`
	Mode          string    `json:"mode,omitempty"`
	State         SyncState `json:"state"`
	Cursor        int64     `json:"cursor,omitempty"`
	ConnectedAt   int64     `json:"connected_at,omitempty"`
	LastSyncAt    int64     `json:"last_sync_at,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
	PendingOps    int       `json:"pending_ops"`
	LastPushedOps int       `json:"last_pushed_ops"`
	LastPulledOps int       `json:"last_pulled_ops"`
	AuthRevoked   bool      `json:"auth_revoked,omitempty"`
}

// RelayReport summarizes one bidirectional peer HTTP relay synchronization pass.
type RelayReport struct {
	PushedOps            int      `json:"pushed_ops"`
	PulledOps            int      `json:"pulled_ops"`
	BlobsPushed          int      `json:"blobs_pushed"`
	BlobsPulled          int      `json:"blobs_pulled"`
	BaselineSeeded       int      `json:"baseline_seeded,omitempty"`
	ConflictsSaved       int      `json:"conflicts_saved,omitempty"`
	ConflictNoteIDs      []string `json:"conflict_note_ids,omitempty"`
	AppliedNoteIDs       []string `json:"applied_note_ids,omitempty"`
	AppliedWhiteboardIDs []string `json:"applied_whiteboard_ids,omitempty"`
	Cursor               int64    `json:"cursor"`
}

// RelayConnectResult is returned by pairing/connecting, manual sync, and disconnect actions.
type RelayConnectResult struct {
	Status     RelayStatus  `json:"status"`
	Report     *RelayReport `json:"report,omitempty"`
	BackupPath string       `json:"backup_path,omitempty"`
}

// RelayOptions configures a RelayManager instance.
type RelayOptions struct {
	Store                *db.SQLStore
	DataDir              string
	DeviceID             string
	SyncManager          *Manager
	NoteOps              *noteops.Service
	BlobService          *blob.Service
	BackupFn             func(ctx context.Context, w io.Writer) error
	HTTPClient           *http.Client
	SSEClient            *http.Client
	DebounceDelay        time.Duration
	PollInterval         time.Duration
	SSEIdleTimeout       time.Duration
	OnRemoteApplied      func(RelayReport)
	OnRemoteNotesApplied func(context.Context)
	OnStatusChange       func(RelayStatus)
}

// RelayManager orchestrates bidirectional OpLog + CAS blob synchronization with a remote peer HTTP relay.
type RelayManager struct {
	store                *db.SQLStore
	dataDir              string
	syncMgr              *Manager
	noteOps              *noteops.Service
	blobSvc              *blob.Service
	backupFn             func(ctx context.Context, w io.Writer) error
	httpClient           *http.Client
	sseClient            *http.Client
	debounceDelay        time.Duration
	pollInterval         time.Duration
	sseIdleTimeout       time.Duration
	onRemoteApplied      func(RelayReport)
	onRemoteNotesApplied func(context.Context)
	onStatusChange       func(RelayStatus)

	syncMu              sync.Mutex // serializes SyncNow / connect / disconnect DB & network passes
	verifiedRemoteBlobs map[string]struct{}
	deferredOps         []OpRecord

	mu            sync.RWMutex
	cfg           config.RelayConfig
	deviceID      string
	status        RelayStatus
	baseCtx       context.Context
	started       bool
	closed        bool
	sessionCancel context.CancelFunc
	sessionWG     sync.WaitGroup
	wakeCh        chan struct{}
	sseWakeCh     chan struct{}
}

func isBuiltinSystemID(id string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(id)), builtinSystemIDPrefix)
}

func isStarterDemoID(id string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(id)), starterDemoIDPrefix)
}

func validateRelayCode(raw string) (string, error) {
	code := strings.TrimSpace(raw)
	if len(code) < 8 || len(code) > 128 {
		return "", fmt.Errorf("%w: pairing code must be between 8 and 128 characters", ErrInvalidRelayInput)
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return "", fmt.Errorf("%w: pairing code contains invalid character %q", ErrInvalidRelayInput, c)
		}
	}
	return code, nil
}

func normalizeRelayMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "merge":
		return "merge", nil
	case "replace":
		return "replace", nil
	case "replace_clean":
		return "replace_clean", nil
	default:
		return "", fmt.Errorf("%w: unsupported relay sync mode %q", ErrInvalidRelayInput, raw)
	}
}

func endpointHostForDisplay(endpoint string) string {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return ""
	}
	return u.Host
}

func checkSameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if len(via) >= 3 {
		return fmt.Errorf("too many redirects")
	}
	orig := via[0].URL
	if !strings.EqualFold(req.URL.Scheme, orig.Scheme) || !strings.EqualFold(req.URL.Host, orig.Host) {
		return fmt.Errorf("cross-host redirect refused (%s -> %s)", orig.Host, req.URL.Host)
	}
	return nil
}

func defaultRelayHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: checkSameHostRedirect,
	}
}

func defaultRelaySSEClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 15 * time.Second
	return &http.Client{
		Timeout:       0,
		Transport:     tr,
		CheckRedirect: checkSameHostRedirect,
	}
}

func wrapClientWithRedirectGuard(base *http.Client, timeout time.Duration) *http.Client {
	if base == nil {
		c := defaultRelayHTTPClient()
		c.Timeout = timeout
		return c
	}
	cp := *base
	if timeout >= 0 {
		cp.Timeout = timeout
	}
	cp.CheckRedirect = checkSameHostRedirect
	return &cp
}

// RelayStatusFromConfig returns a secret-free status snapshot from <data_dir>/relay.json
// for contexts where a live RelayManager is not attached.
func RelayStatusFromConfig(dataDir string) RelayStatus {
	cfg := config.LoadRelayConfig(dataDir)
	st := RelayStatus{
		Enabled:      cfg.Enabled,
		Endpoint:     cfg.Endpoint,
		EndpointHost: endpointHostForDisplay(cfg.Endpoint),
		DeviceID:     cfg.DeviceID,
		Mode:         cfg.Mode,
		Cursor:       cfg.Cursor,
		ConnectedAt:  cfg.ConnectedAt,
		LastSyncAt:   cfg.LastSyncAt,
		LastError:    cfg.LastError,
		State:        StateDisabled,
	}
	if cfg.Enabled {
		st.State = StateIdle
		if cfg.LastError != "" {
			st.State = StateError
		}
	}
	return st
}

// NewRelayManager constructs a RelayManager and hydrates any persisted <data_dir>/relay.json.
// Call this AFTER syncfolder.OpenForDataDirWithOptions so mutual exclusion and sync capture state
// initialize cleanly without clobbering each other.
func NewRelayManager(opts RelayOptions) (*RelayManager, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("syncfolder: SQLStore is required for RelayManager")
	}
	dataDir := config.NormalizeDataDirPath(opts.DataDir)
	devID := strings.TrimSpace(opts.DeviceID)
	if devID == "" {
		var err error
		devID, err = config.LoadOrCreateDeviceID()
		if err != nil {
			return nil, err
		}
	}
	debounce := opts.DebounceDelay
	if debounce <= 0 {
		debounce = relayDefaultDebounceDelay
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = relayDefaultPollInterval
	}
	sseIdleTimeout := opts.SSEIdleTimeout
	if sseIdleTimeout <= 0 {
		sseIdleTimeout = relayDefaultSSEIdleTimeout
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = defaultRelayHTTPClient()
	}
	sseClient := opts.SSEClient
	if sseClient == nil {
		sseClient = defaultRelaySSEClient()
	}

	r := &RelayManager{
		store:                opts.Store,
		dataDir:              dataDir,
		syncMgr:              opts.SyncManager,
		noteOps:              opts.NoteOps,
		blobSvc:              opts.BlobService,
		backupFn:             opts.BackupFn,
		httpClient:           httpClient,
		sseClient:            sseClient,
		debounceDelay:        debounce,
		pollInterval:         poll,
		sseIdleTimeout:       sseIdleTimeout,
		onRemoteApplied:      opts.OnRemoteApplied,
		onRemoteNotesApplied: opts.OnRemoteNotesApplied,
		onStatusChange:       opts.OnStatusChange,
		verifiedRemoteBlobs:  make(map[string]struct{}),
		deviceID:             devID,
		wakeCh:               make(chan struct{}, 1),
		sseWakeCh:            make(chan struct{}, 1),
		status: RelayStatus{
			DeviceID: devID,
			State:    StateDisabled,
		},
	}

	// Hydrate persisted relay config if folder sync is not active.
	folderActive := (opts.SyncManager != nil && opts.SyncManager.Enabled()) || config.LoadSyncConfig(dataDir).Enabled
	if dataDir != "" && !folderActive {
		cfg := config.LoadRelayConfig(dataDir)
		if cfg.Enabled && cfg.Endpoint != "" && cfg.Token != "" {
			if cfg.DeviceID != "" {
				r.deviceID = cfg.DeviceID
			} else {
				cfg.DeviceID = r.deviceID
			}
			r.cfg = cfg
			st := StateIdle
			if cfg.LastError != "" {
				st = StateError
			}
			r.status = RelayStatus{
				Enabled:      true,
				Endpoint:     cfg.Endpoint,
				EndpointHost: endpointHostForDisplay(cfg.Endpoint),
				DeviceID:     r.deviceID,
				Mode:         cfg.Mode,
				State:        st,
				Cursor:       cfg.Cursor,
				ConnectedAt:  cfg.ConnectedAt,
				LastSyncAt:   cfg.LastSyncAt,
				LastError:    cfg.LastError,
				AuthRevoked:  strings.EqualFold(cfg.LastError, ErrRelayUnauthorized.Error()),
			}
			_ = opts.Store.EnableSyncCapture(context.Background(), r.deviceID)
		}
	}

	// Register via multi-listener hook so folder sync and relay sync never clobber each other.
	opts.Store.AddOnLocalSyncWrite(r.notifyLocalWrite)
	return r, nil
}

// Start activates background SSE listening, 300ms debounced local-write push, and 25s fallback polling
// whenever relay sync is connected. Safe to call even when initially disconnected: connecting later
// automatically launches the background workers under ctx.
func (r *RelayManager) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.baseCtx = ctx
	r.started = true
	if r.cfg.Enabled && !r.status.AuthRevoked && r.sessionCancel == nil {
		r.startSessionLocked()
	}
	r.mu.Unlock()
}

// Close shuts down background relay goroutines cleanly.
func (r *RelayManager) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	cancel := r.sessionCancel
	r.sessionCancel = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	r.sessionWG.Wait()
}

func (r *RelayManager) stopSession() {
	r.mu.Lock()
	cancel := r.sessionCancel
	r.sessionCancel = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	r.sessionWG.Wait()
}

func (r *RelayManager) startSessionLocked() {
	if r.closed || !r.started || !r.cfg.Enabled || r.status.AuthRevoked {
		return
	}
	if r.sessionCancel != nil {
		return
	}
	parent := r.baseCtx
	if parent == nil {
		parent = context.Background()
	}
	sCtx, cancel := context.WithCancel(parent)
	r.sessionCancel = cancel

	r.sessionWG.Add(2)
	go r.runSyncLoop(sCtx)
	go r.runSSELoop(sCtx)
}

func (r *RelayManager) notifyLocalWrite() {
	if !r.Enabled() {
		return
	}
	select {
	case r.wakeCh <- struct{}{}:
	default:
	}
}

func (r *RelayManager) triggerSSEWake() {
	select {
	case r.sseWakeCh <- struct{}{}:
	default:
	}
}

// Enabled reports whether peer HTTP relay sync is currently connected.
func (r *RelayManager) Enabled() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg.Enabled && !r.closed
}

// Status returns a thread-safe, token-free snapshot of relay sync state.
func (r *RelayManager) Status() RelayStatus {
	r.mu.RLock()
	st := r.status
	r.mu.RUnlock()
	if st.Enabled && r.store != nil {
		if n, err := r.store.CountSyncOutbox(context.Background()); err == nil {
			st.PendingOps = n
		}
	}
	return st
}

func (r *RelayManager) emitStatus() {
	if r.onStatusChange == nil {
		return
	}
	r.onStatusChange(r.Status())
}

// InspectLocalUserData counts non-deleted user-authored Notes, Folders, Databases, and Whiteboards,
// excluding built-in system IDs and untouched starter demo entities.
func (r *RelayManager) InspectLocalUserData(ctx context.Context) (LocalDataSummary, error) {
	var summary LocalDataSummary
	demoCount := 0

	notes, err := r.store.ListNotes(ctx)
	if err != nil {
		return summary, fmt.Errorf("inspect notes: %w", err)
	}
	for _, n := range notes {
		if n.DeletedAt != nil || isBuiltinSystemID(n.ID) {
			continue
		}
		if isStarterDemoID(n.ID) {
			demoCount++
			if n.UpdatedAt <= n.CreatedAt {
				continue
			}
		}
		summary.UserNoteCount++
	}

	folders, err := r.store.ListFolders(ctx)
	if err != nil {
		return summary, fmt.Errorf("inspect folders: %w", err)
	}
	for _, f := range folders {
		if f.DeletedAt != nil || isBuiltinSystemID(f.ID) {
			continue
		}
		if isStarterDemoID(f.ID) {
			demoCount++
			if f.UpdatedAt <= f.CreatedAt {
				continue
			}
		}
		summary.UserFolderCount++
	}

	databases, err := r.store.ListDatabases(ctx)
	if err != nil {
		return summary, fmt.Errorf("inspect databases: %w", err)
	}
	for _, d := range databases {
		if d.DeletedAt != nil || isBuiltinSystemID(d.ID) {
			continue
		}
		if isStarterDemoID(d.ID) {
			demoCount++
			if d.UpdatedAt <= d.CreatedAt {
				continue
			}
		}
		summary.UserDatabaseCount++
	}

	boards, err := r.store.ListWhiteboardSummaries(ctx, false, true)
	if err != nil {
		return summary, fmt.Errorf("inspect whiteboards: %w", err)
	}
	for _, wb := range boards {
		if wb.DeletedAt != nil || isBuiltinSystemID(wb.ID) {
			continue
		}
		if isStarterDemoID(wb.ID) {
			demoCount++
			if wb.UpdatedAt <= wb.CreatedAt {
				continue
			}
		}
		summary.UserWhiteboardCount++
	}

	summary.UserEntityCount = summary.UserNoteCount + summary.UserFolderCount + summary.UserDatabaseCount + summary.UserWhiteboardCount
	summary.HasLocalUserData = summary.UserEntityCount > 0
	summary.HasDemoOnly = !summary.HasLocalUserData && demoCount > 0
	return summary, nil
}

// PreparePair validates the endpoint and pairing code, inspects remote peer summary, and combines
// it with local workspace inspection so the desktop UI can guide the user cleanly.
func (r *RelayManager) PreparePair(ctx context.Context, rawEndpoint, rawCode string) (*RelayPairPreview, error) {
	endpoint, err := config.ValidateRelayEndpoint(rawEndpoint)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRelayInput, err)
	}
	code, err := validateRelayCode(rawCode)
	if err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var remoteResp struct {
		Valid                 *bool  `json:"valid"`
		ExpiresInSeconds      int    `json:"expires_in_seconds"`
		RemoteNoteCount       int    `json:"remote_note_count"`
		RemoteFolderCount     int    `json:"remote_folder_count"`
		RemoteDatabaseCount   int    `json:"remote_database_count"`
		RemoteWhiteboardCount int    `json:"remote_whiteboard_count"`
		RemoteEntityCount     int    `json:"remote_entity_count"`
		RemoteLabel           string `json:"remote_label"`
	}
	if err := r.doRelayJSON(reqCtx, 15*time.Second, http.MethodPost, endpoint+"/api/v1/relay/inspect", "", map[string]string{
		"code": code,
	}, &remoteResp); err != nil {
		return nil, err
	}

	valid := true
	if remoteResp.Valid != nil {
		valid = *remoteResp.Valid
	}
	remoteTotal := remoteResp.RemoteEntityCount
	if remoteTotal == 0 {
		remoteTotal = remoteResp.RemoteNoteCount + remoteResp.RemoteFolderCount + remoteResp.RemoteDatabaseCount + remoteResp.RemoteWhiteboardCount
	}

	localSummary, err := r.InspectLocalUserData(ctx)
	if err != nil {
		return nil, err
	}
	folderSyncActive := (r.syncMgr != nil && r.syncMgr.Enabled()) || (r.dataDir != "" && config.LoadSyncConfig(r.dataDir).Enabled)

	recMode := "merge"
	if !localSummary.HasLocalUserData && localSummary.HasDemoOnly {
		recMode = "replace_clean"
	}

	return &RelayPairPreview{
		Endpoint:              endpoint,
		EndpointHost:          endpointHostForDisplay(endpoint),
		Valid:                 valid,
		ExpiresInSeconds:      remoteResp.ExpiresInSeconds,
		RemoteLabel:           strings.TrimSpace(remoteResp.RemoteLabel),
		RemoteNoteCount:       remoteResp.RemoteNoteCount,
		RemoteFolderCount:     remoteResp.RemoteFolderCount,
		RemoteDatabaseCount:   remoteResp.RemoteDatabaseCount,
		RemoteWhiteboardCount: remoteResp.RemoteWhiteboardCount,
		RemoteEntityCount:     remoteTotal,
		Local:                 localSummary,
		HasLocalUserData:      localSummary.HasLocalUserData,
		HasDemoOnly:           localSummary.HasDemoOnly,
		FolderSyncActive:      folderSyncActive,
		RecommendedMode:       recMode,
	}, nil
}

// ConnectWithCode exchanges a one-time pairing code for a session token, applies the requested
// sync mode (merge, replace, or replace_clean), persists relay.json (0600), runs an immediate
// bidirectional sync, and starts background SSE + debounced push + fallback polling.
func (r *RelayManager) ConnectWithCode(ctx context.Context, rawEndpoint, rawCode, rawMode string) (*RelayConnectResult, error) {
	endpoint, err := config.ValidateRelayEndpoint(rawEndpoint)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRelayInput, err)
	}
	code, err := validateRelayCode(rawCode)
	if err != nil {
		return nil, err
	}
	mode, err := normalizeRelayMode(rawMode)
	if err != nil {
		return nil, err
	}

	// Stop any prior active relay session before taking syncMu (deadlock-safe).
	r.stopSession()

	r.syncMu.Lock()
	defer r.syncMu.Unlock()

	localSummary, err := r.InspectLocalUserData(ctx)
	if err != nil {
		return nil, err
	}
	if mode == "replace_clean" && localSummary.HasLocalUserData {
		return nil, fmt.Errorf("%w: replace_clean cannot be used when local user data exists; choose merge or replace", ErrInvalidRelayInput)
	}

	// Fail closed BEFORE consuming the pairing code if local backup fails in replace mode.
	var backupPath string
	if mode == "replace" && localSummary.HasLocalUserData {
		backupPath, err = r.createPreRelayBackup(ctx)
		if err != nil {
			return nil, fmt.Errorf("backup local workspace before replace: %w", err)
		}
	}

	r.mu.RLock()
	devID := r.deviceID
	r.mu.RUnlock()
	if devID == "" {
		devID, err = config.LoadOrCreateDeviceID()
		if err != nil {
			return nil, err
		}
	}
	deviceName, _ := os.Hostname()
	deviceName = strings.TrimSpace(deviceName)
	if deviceName == "" {
		deviceName = "Mote Desktop"
	}

	exchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var exchResp struct {
		Token    string `json:"token"`
		DeviceID string `json:"device_id"`
	}
	if err := r.doRelayJSON(exchCtx, 15*time.Second, http.MethodPost, endpoint+"/api/v1/relay/exchange", "", map[string]string{
		"code":        code,
		"device_id":   devID,
		"device_name": deviceName,
	}, &exchResp); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(exchResp.Token)
	if token == "" {
		return nil, fmt.Errorf("relay exchange returned an empty session token")
	}
	if respDev := strings.TrimSpace(exchResp.DeviceID); respDev != "" {
		devID = respDev
	}

	return r.finalizeConnectLocked(ctx, endpoint, token, devID, mode, backupPath)
}

// ConnectWithToken verifies a bearer token against the remote peer, applies the requested mode,
// persists relay.json (0600), runs an immediate sync, and starts background sync workers.
func (r *RelayManager) ConnectWithToken(ctx context.Context, rawEndpoint, rawToken, rawMode string) (*RelayConnectResult, error) {
	endpoint, err := config.ValidateRelayEndpoint(rawEndpoint)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRelayInput, err)
	}
	token := strings.TrimSpace(rawToken)
	if token == "" {
		return nil, fmt.Errorf("%w: relay token is required", ErrInvalidRelayInput)
	}
	mode, err := normalizeRelayMode(rawMode)
	if err != nil {
		return nil, err
	}

	// Verify credentials against the remote peer before mutating any local state.
	verifyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var probe struct {
		Ops        []json.RawMessage `json:"ops"`
		NextCursor int64             `json:"next_cursor"`
		HasMore    bool              `json:"has_more"`
	}
	if err := r.doRelayJSON(verifyCtx, 15*time.Second, http.MethodGet, endpoint+"/api/v1/relay/pull?since=0&limit=1", token, nil, &probe); err != nil {
		return nil, err
	}

	r.stopSession()

	r.syncMu.Lock()
	defer r.syncMu.Unlock()

	localSummary, err := r.InspectLocalUserData(ctx)
	if err != nil {
		return nil, err
	}
	if mode == "replace_clean" && localSummary.HasLocalUserData {
		return nil, fmt.Errorf("%w: replace_clean cannot be used when local user data exists; choose merge or replace", ErrInvalidRelayInput)
	}

	var backupPath string
	if mode == "replace" && localSummary.HasLocalUserData {
		backupPath, err = r.createPreRelayBackup(ctx)
		if err != nil {
			return nil, fmt.Errorf("backup local workspace before replace: %w", err)
		}
	}

	r.mu.RLock()
	devID := r.deviceID
	r.mu.RUnlock()
	if devID == "" {
		devID, err = config.LoadOrCreateDeviceID()
		if err != nil {
			return nil, err
		}
	}

	return r.finalizeConnectLocked(ctx, endpoint, token, devID, mode, backupPath)
}

func (r *RelayManager) finalizeConnectLocked(ctx context.Context, endpoint, token, deviceID, mode, backupPath string) (*RelayConnectResult, error) {
	// Mutual exclusion: disconnect folder sync if currently active.
	if r.syncMgr != nil && r.syncMgr.Enabled() {
		if err := r.syncMgr.Disconnect(ctx); err != nil {
			return nil, fmt.Errorf("disable folder sync before enabling relay: %w", err)
		}
	} else if r.dataDir != "" && config.LoadSyncConfig(r.dataDir).Enabled {
		_, _ = config.SaveSyncConfig(r.dataDir, config.SyncConfig{SyncDir: "", Enabled: false})
	}

	// Suppress sync capture during any local wipe so zero tombstones are generated or pushed.
	r.store.DisableSyncCapture()

	if mode == "replace" || mode == "replace_clean" {
		if err := r.store.WipeNonBuiltinDataForSyncReplace(ctx, builtinSystemIDPrefix); err != nil {
			return nil, fmt.Errorf("wipe local data for %s mode: %w", mode, err)
		}
	}

	nowMs := time.Now().UnixMilli()
	newCfg := config.RelayConfig{
		Enabled:     true,
		Endpoint:    endpoint,
		Token:       token,
		DeviceID:    deviceID,
		Cursor:      0,
		Mode:        mode,
		ConnectedAt: nowMs,
		LastSyncAt:  0,
		LastError:   "",
	}
	if r.dataDir != "" {
		saved, err := config.SaveRelayConfig(r.dataDir, newCfg)
		if err != nil {
			return nil, err
		}
		newCfg = saved
	}

	// Enable sync capture STRICTLY AFTER any replace wipe.
	if err := r.store.EnableSyncCapture(ctx, deviceID); err != nil {
		return nil, err
	}

	r.verifiedRemoteBlobs = make(map[string]struct{})
	r.deferredOps = nil

	r.mu.Lock()
	r.cfg = newCfg
	r.deviceID = deviceID
	r.status = RelayStatus{
		Enabled:      true,
		Endpoint:     newCfg.Endpoint,
		EndpointHost: endpointHostForDisplay(newCfg.Endpoint),
		DeviceID:     deviceID,
		Mode:         mode,
		State:        StateIdle,
		Cursor:       0,
		ConnectedAt:  nowMs,
		AuthRevoked:  false,
	}
	r.mu.Unlock()

	seeded := 0
	if mode == "merge" {
		n, err := r.seedLocalUserEntitiesForMergeLocked(ctx)
		if err != nil {
			return nil, fmt.Errorf("seed local user entities for merge: %w", err)
		}
		seeded = n
	}

	rep, err := r.syncNowLocked(ctx)
	if rep != nil {
		rep.BaselineSeeded = seeded
	}

	// Start background SSE + debounced push + fallback poll unless auth was immediately revoked.
	r.mu.Lock()
	if r.started && !r.closed && r.cfg.Enabled && !r.status.AuthRevoked {
		r.startSessionLocked()
	}
	r.mu.Unlock()
	r.emitStatus()

	if err != nil {
		return &RelayConnectResult{
			Status:     r.Status(),
			Report:     rep,
			BackupPath: backupPath,
		}, err
	}
	return &RelayConnectResult{
		Status:     r.Status(),
		Report:     rep,
		BackupPath: backupPath,
	}, nil
}

func (r *RelayManager) createPreRelayBackup(ctx context.Context) (string, error) {
	if r.dataDir == "" {
		return "", fmt.Errorf("local data directory is not configured")
	}
	exportFn := r.backupFn
	if exportFn == nil {
		if r.noteOps == nil {
			return "", fmt.Errorf("workspace exporter is unavailable")
		}
		exportFn = func(eCtx context.Context, w io.Writer) error {
			return r.noteOps.ExportWorkspaceZip(eCtx, r.blobSvc, w, true)
		}
	}

	backupDir := filepath.Join(r.dataDir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", fmt.Errorf("create backups directory: %w", err)
	}
	stamp := time.Now().Format("20060102-150405")
	finalPath := filepath.Join(backupDir, fmt.Sprintf("pre-relay-%s.zip", stamp))
	for i := 1; ; i++ {
		if _, err := os.Stat(finalPath); os.IsNotExist(err) {
			break
		}
		finalPath = filepath.Join(backupDir, fmt.Sprintf("pre-relay-%s-%d.zip", stamp, i))
	}

	tmp, err := os.CreateTemp(backupDir, ".pre-relay-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp backup file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return "", fmt.Errorf("chmod backup temp file: %w", err)
	}
	if err := exportFn(ctx, tmp); err != nil {
		cleanup()
		return "", err
	}
	if err := syncFileTolerant(tmp); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := renameWithRetry(tmpName, finalPath); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	info, err := os.Stat(finalPath)
	if err != nil || info.Size() == 0 {
		return "", fmt.Errorf("backup archive verification failed")
	}
	return finalPath, nil
}

func hasNonEmptyTagOptions(configJSON string) bool {
	var parsed struct {
		Options map[string]any `json:"options"`
	}
	if err := json.Unmarshal([]byte(configJSON), &parsed); err != nil {
		return false
	}
	return len(parsed.Options) > 0
}

// seedLocalUserEntitiesForMergeLocked enqueues pre-existing local user entities into sync_outbox
// so they push cleanly to the remote peer while skipping built-in system rows and untouched starter demo rows.
func (r *RelayManager) seedLocalUserEntitiesForMergeLocked(ctx context.Context) (int, error) {
	pendingKeys, err := r.store.ListSyncOutboxKeys(ctx, 0)
	if err != nil {
		return 0, err
	}

	seededNotes := make(map[string]struct{})
	seededThreads := make(map[string]struct{})
	seededCount := 0
	batch := newOutboxBatcher(ctx, r.store, nil, func(n int) {
		seededCount += n
	})

	isUserRecord := func(id string, createdAt, updatedAt int64) bool {
		if isBuiltinSystemID(id) {
			return false
		}
		if isStarterDemoID(id) && updatedAt <= createdAt {
			return false
		}
		return true
	}

	if err := walkLocalEntities(ctx, r.store, func(entType db.SyncEntityType, entID string, _ int64, payload any) error {
		key := db.SyncEntityKey(entType, entID)
		if _, alreadyQueued := pendingKeys[key]; alreadyQueued {
			if entType == db.SyncEntityNote {
				if n, ok := payload.(model.Note); ok && isUserRecord(n.ID, n.CreatedAt, n.UpdatedAt) {
					seededNotes[n.ID] = struct{}{}
				}
			} else if entType == db.SyncEntityCommentThread {
				if th, ok := payload.(model.CommentThread); ok && isUserRecord(th.ID, th.CreatedAt, th.UpdatedAt) {
					seededThreads[th.ID] = struct{}{}
				}
			}
			return nil
		}

		include := false
		switch entType {
		case db.SyncEntityFolder:
			if f, ok := payload.(model.Folder); ok && isUserRecord(f.ID, f.CreatedAt, f.UpdatedAt) {
				include = true
			}
		case db.SyncEntityDatabase:
			if d, ok := payload.(model.Database); ok && isUserRecord(d.ID, d.CreatedAt, d.UpdatedAt) {
				include = true
			}
		case db.SyncEntityPropertyDef:
			if p, ok := payload.(model.PropertyDefinition); ok {
				if p.ID == model.SysPropTagsID && hasNonEmptyTagOptions(p.ConfigJSON) {
					include = true
				} else if isUserRecord(p.ID, p.CreatedAt, p.UpdatedAt) {
					include = true
				}
			}
		case db.SyncEntityView:
			if v, ok := payload.(model.View); ok && isUserRecord(v.ID, v.CreatedAt, v.UpdatedAt) {
				include = true
			}
		case db.SyncEntityNote:
			if n, ok := payload.(model.Note); ok && isUserRecord(n.ID, n.CreatedAt, n.UpdatedAt) {
				include = true
				seededNotes[n.ID] = struct{}{}
			}
		case db.SyncEntityNoteRevision:
			if rev, ok := payload.(model.NoteRevision); ok {
				if _, okNote := seededNotes[rev.NoteID]; okNote {
					include = true
				}
			}
		case db.SyncEntityNotePropVal:
			if pv, ok := payload.(model.NotePropertyValue); ok {
				if _, okNote := seededNotes[pv.NoteID]; okNote {
					include = true
				}
			}
		case db.SyncEntityBlob:
			include = true
		case db.SyncEntityTemplate:
			if tpl, ok := payload.(model.Template); ok && isUserRecord(tpl.ID, tpl.CreatedAt, tpl.UpdatedAt) {
				include = true
			}
		case db.SyncEntityWhiteboard:
			if wb, ok := payload.(model.Whiteboard); ok && isUserRecord(wb.ID, wb.CreatedAt, wb.UpdatedAt) {
				include = true
			}
		case db.SyncEntityCommentThread:
			if th, ok := payload.(model.CommentThread); ok && isUserRecord(th.ID, th.CreatedAt, th.UpdatedAt) {
				if _, okNote := seededNotes[th.NoteID]; okNote {
					include = true
					seededThreads[th.ID] = struct{}{}
				}
			}
		case db.SyncEntityCommentMessage:
			if msg, ok := payload.(model.CommentMessage); ok {
				if _, okTh := seededThreads[msg.ThreadID]; okTh {
					include = true
				}
			}
		case db.SyncEntityWorkspacePref:
			if pref, ok := payload.(model.WorkspacePref); ok {
				if !strings.HasPrefix(pref.Key, "skill.meta."+builtinSystemIDPrefix) &&
					!strings.HasPrefix(pref.Key, "skill_meta."+builtinSystemIDPrefix) {
					include = true
				}
			}
		}

		if !include {
			return nil
		}
		return batch.add(db.SyncOutboxEnqueueItem{
			EntityType: entType,
			EntityID:   entID,
			OpType:     db.SyncOpUpsert,
			Payload:    payload,
		})
	}); err != nil {
		return seededCount, err
	}
	if err := batch.flush(); err != nil {
		return seededCount, err
	}
	return seededCount, nil
}

// SyncNow executes one serialized bidirectional Pull + Blob Download + Blob Upload + Push pass.
func (r *RelayManager) SyncNow(ctx context.Context) (*RelayReport, error) {
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	return r.syncNowLocked(ctx)
}

func (r *RelayManager) syncNowLocked(ctx context.Context) (*RelayReport, error) {
	r.mu.RLock()
	cfg := r.cfg
	closed := r.closed
	r.mu.RUnlock()

	if closed || !cfg.Enabled || cfg.Endpoint == "" || cfg.Token == "" {
		return nil, ErrRelayDisabled
	}

	r.mu.Lock()
	r.status.State = StateSyncing
	r.mu.Unlock()
	r.emitStatus()

	rep := &RelayReport{Cursor: cfg.Cursor}

	// 1. Pull remote operations & download missing blobs.
	remoteNotesApplied, err := r.pullLoopLocked(ctx, &cfg, rep)
	if err != nil {
		r.handleSyncErrorLocked(cfg, err)
		return rep, err
	}

	// 2. Push pending local outbox ops & upload missing blobs.
	if err := r.pushLoopLocked(ctx, cfg, rep); err != nil {
		r.handleSyncErrorLocked(cfg, err)
		return rep, err
	}

	nowMs := time.Now().UnixMilli()
	cfg.LastSyncAt = nowMs
	cfg.LastError = ""
	if r.dataDir != "" {
		_, _ = config.SaveRelayConfig(r.dataDir, cfg)
	}

	r.mu.Lock()
	r.cfg = cfg
	r.status.State = StateIdle
	r.status.Cursor = cfg.Cursor
	r.status.LastSyncAt = nowMs
	r.status.LastError = ""
	r.status.AuthRevoked = false
	r.status.LastPushedOps = rep.PushedOps
	r.status.LastPulledOps = rep.PulledOps
	if r.started && !r.closed && r.cfg.Enabled && r.sessionCancel == nil {
		r.startSessionLocked()
	}
	r.mu.Unlock()

	if remoteNotesApplied && r.onRemoteNotesApplied != nil {
		r.onRemoteNotesApplied(ctx)
	}
	if (rep.PulledOps > 0 || rep.BlobsPulled > 0) && r.onRemoteApplied != nil {
		r.onRemoteApplied(*rep)
	}
	r.emitStatus()
	return rep, nil
}

func (r *RelayManager) handleSyncErrorLocked(cfg config.RelayConfig, err error) {
	if errors.Is(err, ErrRelayUnauthorized) {
		r.markUnauthorizedLocked(cfg)
		return
	}
	msg := strings.TrimSpace(err.Error())
	cfg.LastError = msg
	if r.dataDir != "" {
		_, _ = config.SaveRelayConfig(r.dataDir, cfg)
	}
	r.mu.Lock()
	r.cfg = cfg
	r.status.State = StateError
	r.status.LastError = msg
	r.mu.Unlock()
	r.emitStatus()
}

func (r *RelayManager) markUnauthorizedLocked(cfg config.RelayConfig) {
	msg := ErrRelayUnauthorized.Error()
	cfg.LastError = msg
	if r.dataDir != "" {
		_, _ = config.SaveRelayConfig(r.dataDir, cfg)
	}
	r.mu.Lock()
	r.cfg = cfg
	r.status.State = StateError
	r.status.LastError = msg
	r.status.AuthRevoked = true
	cancel := r.sessionCancel
	r.sessionCancel = nil
	r.mu.Unlock()

	// Cancel SSE & background polling non-blockingly so we never spin on HTTP 401.
	if cancel != nil {
		cancel()
	}
	r.emitStatus()
}

type relayWireOp struct {
	HLC         string            `json:"hlc"`
	DeviceID    string            `json:"device_id"`
	EntityType  db.SyncEntityType `json:"entity_type"`
	EntityID    string            `json:"entity_id"`
	OpType      db.SyncOpType     `json:"op_type"`
	BaseHLC     string            `json:"base_hlc,omitempty"`
	Payload     json.RawMessage   `json:"payload,omitempty"`
	PayloadJSON json.RawMessage   `json:"payload_json,omitempty"`
}

func (w relayWireOp) toOpRecord() OpRecord {
	payload := w.Payload
	if len(bytes.TrimSpace(payload)) == 0 {
		payload = w.PayloadJSON
	}
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var unquoted string
		if json.Unmarshal(trimmed, &unquoted) == nil && json.Valid([]byte(unquoted)) {
			payload = json.RawMessage(unquoted)
		}
	}
	return OpRecord{
		HLC:        w.HLC,
		DeviceID:   w.DeviceID,
		EntityType: w.EntityType,
		EntityID:   w.EntityID,
		OpType:     w.OpType,
		BaseHLC:    w.BaseHLC,
		Payload:    payload,
	}
}

func relayEntityApplyOrder(t db.SyncEntityType) int {
	switch t {
	case db.SyncEntityFolder:
		return 1
	case db.SyncEntityDatabase:
		return 2
	case db.SyncEntityPropertyDef:
		return 3
	case db.SyncEntityView:
		return 4
	case db.SyncEntityNote:
		return 5
	case db.SyncEntityNoteRevision:
		return 6
	case db.SyncEntityNotePropVal:
		return 7
	case db.SyncEntityBlob:
		return 8
	case db.SyncEntityTemplate:
		return 9
	case db.SyncEntityWhiteboard:
		return 10
	case db.SyncEntityCommentThread:
		return 11
	case db.SyncEntityCommentMessage:
		return 12
	case db.SyncEntityWorkspacePref:
		return 13
	default:
		return 14
	}
}

func (r *RelayManager) pullLoopLocked(ctx context.Context, cfg *config.RelayConfig, rep *RelayReport) (bool, error) {
	var (
		remoteNotesApplied bool
		conflictedNoteIDs  []string
		pulledBlobSHAs     = make(map[string]struct{})
		pendingLocalKeys   map[string]struct{}
		pendingLocalLoaded bool
	)
	loadPendingLocal := func() map[string]struct{} {
		if !pendingLocalLoaded {
			pendingLocalLoaded = true
			if keys, err := r.store.ListSyncOutboxKeys(ctx, 0); err == nil {
				pendingLocalKeys = keys
			}
		}
		return pendingLocalKeys
	}

	for page := 0; page < relayMaxPullPages; page++ {
		if err := ctx.Err(); err != nil {
			return remoteNotesApplied, err
		}

		pullURL := fmt.Sprintf("%s/api/v1/relay/pull?since=%d&limit=%d", cfg.Endpoint, cfg.Cursor, relayPullPageLimit)
		var resp struct {
			Ops        []relayWireOp `json:"ops"`
			NextCursor int64         `json:"next_cursor"`
			HasMore    bool          `json:"has_more"`
		}
		if err := r.doRelayJSON(ctx, 30*time.Second, http.MethodGet, pullURL, cfg.Token, nil, &resp); err != nil {
			return remoteNotesApplied, err
		}

		ops := make([]OpRecord, 0, len(r.deferredOps)+len(resp.Ops))
		if len(r.deferredOps) > 0 {
			ops = append(ops, r.deferredOps...)
		}
		for _, wop := range resp.Ops {
			op := wop.toOpRecord()
			ops = append(ops, op)
			for _, sha := range extractBlobSHAsFromOp(op, false) {
				pulledBlobSHAs[sha] = struct{}{}
			}
		}

		if len(ops) > 0 {
			stats, remainingDeferred, err := r.applyPulledOpsWithRetryLocked(ctx, ops, cfg.DeviceID, loadPendingLocal())
			if err != nil {
				return remoteNotesApplied, err
			}
			r.deferredOps = remainingDeferred
			r.cleanupDeletedLocalBlobs(ctx, stats.deletedBlobSHAs)
			rep.PulledOps += stats.appliedOps
			rep.ConflictsSaved += stats.conflicts
			rep.ConflictNoteIDs = appendUniqueStrings(rep.ConflictNoteIDs, stats.conflictNoteIDs)
			conflictedNoteIDs = appendUniqueStrings(conflictedNoteIDs, stats.conflictNoteIDs)
			if stats.appliedOps > 0 {
				var noteIDs, wbIDs []string
				for _, op := range ops {
					if op.EntityID == "" {
						continue
					}
					switch op.EntityType {
					case db.SyncEntityNote:
						noteIDs = append(noteIDs, op.EntityID)
					case db.SyncEntityWhiteboard:
						wbIDs = append(wbIDs, op.EntityID)
					}
				}
				rep.AppliedNoteIDs = appendUniqueStrings(rep.AppliedNoteIDs, noteIDs)
				rep.AppliedWhiteboardIDs = appendUniqueStrings(rep.AppliedWhiteboardIDs, wbIDs)
			}
			if stats.appliedNoteUpserts > 0 {
				remoteNotesApplied = true
			}
		}

		advanced := false
		if resp.NextCursor > cfg.Cursor {
			cfg.Cursor = resp.NextCursor
			rep.Cursor = cfg.Cursor
			advanced = true
			if r.dataDir != "" {
				_, _ = config.SaveRelayConfig(r.dataDir, *cfg)
			}
			r.mu.Lock()
			r.cfg.Cursor = cfg.Cursor
			r.status.Cursor = cfg.Cursor
			r.mu.Unlock()
		}

		if !resp.HasMore || (!advanced && len(resp.Ops) == 0) {
			break
		}
	}

	// Reconcile inline comment anchors for any notes that experienced a concurrent conflict.
	if len(conflictedNoteIDs) > 0 && ctx.Err() == nil {
		nowMs := time.Now().UnixMilli()
		if err := r.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
			for _, noteID := range conflictedNoteIDs {
				if _, err := reconcileConflictedNoteCommentsTx(ctx, r.store, tx, noteID, nowMs); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return remoteNotesApplied, fmt.Errorf("reconcile conflicted note comments: %w", err)
		}
	}

	// Download any missing blobs referenced by pulled ops or present in local blobs table.
	if r.dataDir != "" {
		if blobs, err := r.store.ListBlobs(ctx); err == nil {
			for _, b := range blobs {
				sha := strings.ToLower(strings.TrimSpace(b.SHA256))
				if isValidSHA256Hex(sha) {
					pulledBlobSHAs[sha] = struct{}{}
				}
			}
		}
		for sha := range pulledBlobSHAs {
			if err := ctx.Err(); err != nil {
				return remoteNotesApplied, err
			}
			dstPath, ok := localBlobPath(r.dataDir, sha)
			if !ok {
				continue
			}
			if _, statErr := os.Stat(dstPath); statErr == nil {
				continue
			}
			downloaded, err := r.downloadVerifiedBlob(ctx, cfg.Endpoint, cfg.Token, sha, dstPath)
			if err != nil {
				return remoteNotesApplied, err
			}
			if downloaded {
				rep.BlobsPulled++
				r.verifiedRemoteBlobs[sha] = struct{}{}
			}
		}
	}

	return remoteNotesApplied, nil
}

func (r *RelayManager) applyPulledOpsWithRetryLocked(
	ctx context.Context,
	ops []OpRecord,
	localDeviceID string,
	pendingLocal map[string]struct{},
) (applyStats, []OpRecord, error) {
	var totalStats applyStats

	// Fast path: try applying all ops in one transaction first.
	var batchStats applyStats
	txErr := r.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
		var aErr error
		batchStats, aErr = applyOpRecordsTx(ctx, r.store, tx, ops, applyOptions{
			fromSnapshot:  false,
			localDeviceID: localDeviceID,
			pendingLocal:  pendingLocal,
		})
		return aErr
	})
	if txErr == nil {
		return batchStats, nil, nil
	}
	if !errors.Is(txErr, errDeferredDependency) {
		return totalStats, nil, fmt.Errorf("apply pulled relay ops: %w", txErr)
	}

	// Dependency retry passes: sort in dependency order (stable within same entity type)
	// and apply individual ops in passes until no further progress is made.
	pending := make([]OpRecord, len(ops))
	copy(pending, ops)
	sort.SliceStable(pending, func(i, j int) bool {
		return relayEntityApplyOrder(pending[i].EntityType) < relayEntityApplyOrder(pending[j].EntityType)
	})

	for pass := 0; pass < 4 && len(pending) > 0; pass++ {
		var deferred []OpRecord
		progressed := false

		for _, op := range pending {
			var st applyStats
			err := r.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
				var aErr error
				st, aErr = applyOpRecordsTx(ctx, r.store, tx, []OpRecord{op}, applyOptions{
					fromSnapshot:  false,
					localDeviceID: localDeviceID,
					pendingLocal:  pendingLocal,
				})
				return aErr
			})
			if err != nil {
				if errors.Is(err, errDeferredDependency) {
					deferred = append(deferred, op)
					continue
				}
				return totalStats, nil, fmt.Errorf("apply pulled relay op %s/%s: %w", op.EntityType, op.EntityID, err)
			}
			progressed = true
			totalStats.appliedOps += st.appliedOps
			totalStats.appliedNoteUpserts += st.appliedNoteUpserts
			totalStats.blobChanged = totalStats.blobChanged || st.blobChanged
			totalStats.conflicts += st.conflicts
			totalStats.conflictNoteIDs = appendUniqueStrings(totalStats.conflictNoteIDs, st.conflictNoteIDs)
			totalStats.deletedBlobSHAs = appendUniqueStrings(totalStats.deletedBlobSHAs, st.deletedBlobSHAs)
		}
		pending = deferred
		if !progressed {
			break
		}
	}
	return totalStats, pending, nil
}

func (r *RelayManager) cleanupDeletedLocalBlobs(ctx context.Context, shas []string) {
	if len(shas) == 0 || r.dataDir == "" {
		return
	}
	for _, raw := range shas {
		sha := strings.ToLower(strings.TrimSpace(raw))
		if !isValidSHA256Hex(sha) {
			continue
		}
		if b, err := r.store.GetBlob(ctx, sha); err == nil && b != nil {
			continue
		}
		delete(r.verifiedRemoteBlobs, sha)
		if lPath, ok := localBlobPath(r.dataDir, sha); ok {
			_ = os.Remove(lPath)
		}
	}
}

func (r *RelayManager) pushLoopLocked(ctx context.Context, cfg config.RelayConfig, rep *RelayReport) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := r.store.ListSyncOutbox(ctx, relayPushBatchLimit)
		if err != nil {
			return fmt.Errorf("list sync outbox: %w", err)
		}
		if len(entries) == 0 {
			return nil
		}
		maxSeq := entries[len(entries)-1].Seq
		ops := coalesceOutbox(cfg.DeviceID, entries)
		if len(ops) == 0 {
			if err := r.store.DeleteSyncOutboxUpTo(ctx, maxSeq); err != nil {
				return err
			}
			continue
		}

		// Upload any missing local blobs referenced by outgoing ops or blobs table.
		if err := r.uploadMissingBlobsForOpsLocked(ctx, cfg, ops, rep); err != nil {
			return err
		}

		// Push coalesced ops to remote peer.
		var pushResp struct {
			OK      bool  `json:"ok"`
			Applied int   `json:"applied"`
			Cursor  int64 `json:"cursor"`
		}
		if err := r.doRelayJSON(ctx, 30*time.Second, http.MethodPost, cfg.Endpoint+"/api/v1/relay/push", cfg.Token, map[string]any{
			"device_id": cfg.DeviceID,
			"ops":       ops,
		}, &pushResp); err != nil {
			return err
		}

		// Delete ONLY up to the max seq read before HTTP push so concurrent writes are preserved.
		if err := r.store.DeleteSyncOutboxUpTo(ctx, maxSeq); err != nil {
			return fmt.Errorf("ack sync outbox up to %d: %w", maxSeq, err)
		}
		rep.PushedOps += len(ops)
	}
}

func (r *RelayManager) uploadMissingBlobsForOpsLocked(ctx context.Context, cfg config.RelayConfig, ops []OpRecord, rep *RelayReport) error {
	if r.dataDir == "" {
		return nil
	}
	candidates := make(map[string]struct{})
	for _, op := range ops {
		for _, sha := range extractBlobSHAsFromOp(op, true) {
			if _, ok := r.verifiedRemoteBlobs[sha]; ok {
				continue
			}
			if lPath, ok := localBlobPath(r.dataDir, sha); ok {
				if _, err := os.Stat(lPath); err == nil {
					candidates[sha] = struct{}{}
				}
			}
		}
	}
	if blobs, err := r.store.ListBlobs(ctx); err == nil {
		for _, b := range blobs {
			sha := strings.ToLower(strings.TrimSpace(b.SHA256))
			if !isValidSHA256Hex(sha) {
				continue
			}
			if _, ok := r.verifiedRemoteBlobs[sha]; ok {
				continue
			}
			if lPath, ok := localBlobPath(r.dataDir, sha); ok {
				if _, err := os.Stat(lPath); err == nil {
					candidates[sha] = struct{}{}
				}
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	hashes := make([]string, 0, len(candidates))
	for sha := range candidates {
		hashes = append(hashes, sha)
	}
	sort.Strings(hashes)

	var missingResp struct {
		Missing []string `json:"missing"`
	}
	if err := r.doRelayJSON(ctx, 20*time.Second, http.MethodPost, cfg.Endpoint+"/api/v1/relay/blobs/missing", cfg.Token, map[string]any{
		"hashes": hashes,
	}, &missingResp); err != nil {
		return err
	}

	missingSet := make(map[string]struct{}, len(missingResp.Missing))
	for _, raw := range missingResp.Missing {
		sha := strings.ToLower(strings.TrimSpace(raw))
		if isValidSHA256Hex(sha) {
			missingSet[sha] = struct{}{}
		}
	}
	for _, sha := range hashes {
		if _, needUpload := missingSet[sha]; !needUpload {
			r.verifiedRemoteBlobs[sha] = struct{}{}
		}
	}

	for _, sha := range hashes {
		if _, needUpload := missingSet[sha]; !needUpload {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.uploadSingleBlob(ctx, cfg.Endpoint, cfg.Token, sha); err != nil {
			return err
		}
		r.verifiedRemoteBlobs[sha] = struct{}{}
		rep.BlobsPushed++
	}
	return nil
}

func (r *RelayManager) uploadSingleBlob(ctx context.Context, endpoint, token, sha string) error {
	lPath, ok := localBlobPath(r.dataDir, sha)
	if !ok {
		return nil
	}
	f, err := os.Open(lPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("open local blob %s: %w", sha[:12], err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}

	mimeType := "application/octet-stream"
	q := url.Values{}
	if meta, err := r.store.GetBlob(ctx, sha); err == nil && meta != nil {
		if strings.TrimSpace(meta.MimeType) != "" {
			mimeType = strings.TrimSpace(meta.MimeType)
		}
		if meta.Width != nil && *meta.Width > 0 {
			q.Set("width", strconv.Itoa(*meta.Width))
		}
		if meta.Height != nil && *meta.Height > 0 {
			q.Set("height", strconv.Itoa(*meta.Height))
		}
	}

	uploadURL := endpoint + "/api/v1/blobs"
	if encoded := q.Encode(); encoded != "" {
		uploadURL += "?" + encoded
	}

	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, uploadURL, f)
	if err != nil {
		return err
	}
	req.ContentLength = info.Size()
	req.Header.Set("Content-Type", mimeType)
	req.Header.Set("Authorization", "Bearer "+token)

	client := wrapClientWithRedirectGuard(r.httpClient, 2*time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upload blob %s: %w", sha[:12], err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return ErrRelayUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("upload blob %s failed (HTTP %d): %s", sha[:12], resp.StatusCode, extractRelayErrorMessage(body))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return nil
}

func (r *RelayManager) downloadVerifiedBlob(ctx context.Context, endpoint, token, sha, dstPath string) (bool, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint+"/api/v1/blobs/"+url.PathEscape(sha), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	client := wrapClientWithRedirectGuard(r.httpClient, 2*time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("download blob %s: %w", sha[:12], err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return false, ErrRelayUnauthorized
	}
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return false, fmt.Errorf("download blob %s failed (HTTP %d): %s", sha[:12], resp.StatusCode, extractRelayErrorMessage(body))
	}

	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(dstDir, ".mote-relay-blob-*.tmp")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	h := sha256.New()
	limited := io.LimitReader(resp.Body, relayMaxBlobDownloadBytes+1)
	written, err := io.Copy(io.MultiWriter(tmp, h), limited)
	if err != nil {
		cleanup()
		return false, fmt.Errorf("write downloaded blob %s: %w", sha[:12], err)
	}
	if written > relayMaxBlobDownloadBytes {
		cleanup()
		return false, fmt.Errorf("downloaded blob %s exceeds size limit", sha[:12])
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, sha) {
		cleanup()
		return false, fmt.Errorf("%w for %s (got %s)", errBlobChecksumMismatch, sha, actual)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return false, err
	}
	if err := syncFileTolerant(tmp); err != nil {
		cleanup()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return false, err
	}
	if err := renameWithRetry(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		return false, err
	}
	return true, nil
}

func extractBlobSHAsFromOp(op OpRecord, _ bool) []string {
	if op.OpType != db.SyncOpUpsert {
		return nil
	}
	seen := make(map[string]struct{})
	add := func(raw string) {
		sha := strings.ToLower(strings.TrimSpace(raw))
		if isValidSHA256Hex(sha) {
			seen[sha] = struct{}{}
		}
	}
	if op.EntityType == db.SyncEntityBlob {
		add(op.EntityID)
	} else if (op.EntityType == db.SyncEntityNote || op.EntityType == db.SyncEntityWhiteboard) && len(op.Payload) > 0 {
		for _, re := range relayBlobRefPatterns {
			matches := re.FindAllSubmatch(op.Payload, -1)
			for _, m := range matches {
				if len(m) >= 2 {
					add(string(m[1]))
				}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for sha := range seen {
		out = append(out, sha)
	}
	sort.Strings(out)
	return out
}

// Disconnect revokes the remote session (best-effort, 5s timeout), stops background sync loops,
// removes <data_dir>/relay.json, disables sync capture if folder sync is not active, and keeps
// all local workspace data completely untouched.
func (r *RelayManager) Disconnect(ctx context.Context) error {
	// Stop background SSE and polling loops BEFORE locking syncMu.
	r.stopSession()

	r.syncMu.Lock()
	defer r.syncMu.Unlock()

	r.mu.RLock()
	endpoint := r.cfg.Endpoint
	token := r.cfg.Token
	wasEnabled := r.cfg.Enabled
	devID := r.deviceID
	r.mu.RUnlock()

	if wasEnabled && endpoint != "" && token != "" {
		revokeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = r.doRelayJSON(revokeCtx, 5*time.Second, http.MethodPost, endpoint+"/api/v1/relay/revoke", token, map[string]any{}, nil)
		cancel()
	}

	if r.dataDir != "" {
		if err := config.RemoveRelayConfig(r.dataDir); err != nil {
			return err
		}
	}

	folderActive := r.syncMgr != nil && r.syncMgr.Enabled()
	if !folderActive {
		r.store.DisableSyncCapture()
	}

	r.verifiedRemoteBlobs = make(map[string]struct{})
	r.deferredOps = nil

	r.mu.Lock()
	r.cfg = config.RelayConfig{}
	r.status = RelayStatus{
		Enabled:  false,
		DeviceID: devID,
		State:    StateDisabled,
	}
	r.mu.Unlock()

	r.emitStatus()
	return nil
}

func (r *RelayManager) runSyncLoop(ctx context.Context) {
	defer r.sessionWG.Done()

	pollTicker := time.NewTicker(r.pollInterval)
	defer pollTicker.Stop()

	var debounceTimer *time.Timer
	var debounceCh <-chan time.Time
	stopDebounce := func() {
		if debounceTimer != nil {
			if !debounceTimer.Stop() {
				select {
				case <-debounceTimer.C:
				default:
				}
			}
			debounceTimer = nil
			debounceCh = nil
		}
	}
	defer stopDebounce()

	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wakeCh:
			if debounceTimer == nil {
				debounceTimer = time.NewTimer(r.debounceDelay)
				debounceCh = debounceTimer.C
			} else {
				if !debounceTimer.Stop() {
					select {
					case <-debounceTimer.C:
					default:
					}
				}
				debounceTimer.Reset(r.debounceDelay)
			}
		case <-debounceCh:
			debounceTimer = nil
			debounceCh = nil
			_, _ = r.SyncNow(ctx)
		case <-r.sseWakeCh:
			stopDebounce()
			_, _ = r.SyncNow(ctx)
		case <-pollTicker.C:
			_, _ = r.SyncNow(ctx)
		}
	}
}

func (r *RelayManager) runSSELoop(ctx context.Context) {
	defer r.sessionWG.Done()

	backoff := time.Second
	const maxBackoff = 30 * time.Second
	hadDisconnect := false

	for {
		if ctx.Err() != nil {
			return
		}
		r.mu.RLock()
		cfg := r.cfg
		authRevoked := r.status.AuthRevoked
		r.mu.RUnlock()
		if !cfg.Enabled || cfg.Endpoint == "" || cfg.Token == "" || authRevoked {
			return
		}

		unauth, connected, err := r.consumeSSEOnce(ctx, cfg, func() {
			if hadDisconnect {
				r.triggerSSEWake()
			}
		})
		if unauth {
			r.syncMu.Lock()
			r.markUnauthorizedLocked(cfg)
			r.syncMu.Unlock()
			return
		}
		if ctx.Err() != nil {
			return
		}
		hadDisconnect = true
		if connected {
			backoff = time.Second
		}
		_ = err
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (r *RelayManager) consumeSSEOnce(ctx context.Context, cfg config.RelayConfig, onOpen func()) (unauthorized bool, connected bool, err error) {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, cfg.Endpoint+"/api/v1/events", nil)
	if err != nil {
		return false, false, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")

	client := wrapClientWithRedirectGuard(r.sseClient, 0)
	resp, err := client.Do(req)
	if err != nil {
		return false, false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return true, false, ErrRelayUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return false, false, fmt.Errorf("SSE returned HTTP %d", resp.StatusCode)
	}
	if onOpen != nil {
		onOpen()
	}

	// Guard against half-open TCP sockets after host sleep/wake or network handoffs.
	// Any incoming byte/line (including server ": keepalive" comments) resets the watchdog.
	idleTimeout := r.sseIdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = relayDefaultSSEIdleTimeout
	}
	var idleTimer *time.Timer
	idleTimer = time.AfterFunc(idleTimeout, func() {
		cancel()
		_ = resp.Body.Close()
	})
	defer idleTimer.Stop()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		idleTimer.Reset(idleTimeout)
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" {
				continue
			}
			var meta struct {
				DeviceID string `json:"device_id"`
			}
			if json.Unmarshal([]byte(payload), &meta) == nil && meta.DeviceID != "" && meta.DeviceID == cfg.DeviceID {
				continue
			}
			r.triggerSSEWake()
		}
	}
	return false, true, scanner.Err()
}

func (r *RelayManager) doRelayJSON(ctx context.Context, timeout time.Duration, method, targetURL, token string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, targetURL, bodyReader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	client := wrapClientWithRedirectGuard(r.httpClient, timeout)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("relay request failed: %w", err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, relayMaxJSONResponseBytes))
	if err != nil {
		return fmt.Errorf("read relay response: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrRelayUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("relay peer returned HTTP %d: %s", resp.StatusCode, extractRelayErrorMessage(rawResp))
	}
	if out != nil && len(bytes.TrimSpace(rawResp)) > 0 {
		if err := json.Unmarshal(rawResp, out); err != nil {
			return fmt.Errorf("decode relay response: %w", err)
		}
	}
	return nil
}

func extractRelayErrorMessage(raw []byte) string {
	var errObj struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &errObj) == nil {
		if strings.TrimSpace(errObj.Message) != "" {
			return strings.TrimSpace(errObj.Message)
		}
		if strings.TrimSpace(errObj.Error) != "" {
			return strings.TrimSpace(errObj.Error)
		}
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 240 {
		msg = msg[:240]
	}
	if msg == "" {
		return "request failed"
	}
	return msg
}

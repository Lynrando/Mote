package syncfolder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/store/db"
)

// Manager orchestrates immutable OpLog folder synchronization between a local SQLite database
// (always stored on local disk, e.g. ~/.mote) and a user-chosen Sync Folder (Google Drive,
// iCloud Drive, Dropbox, Syncthing, or any local/network folder).
type Manager struct {
	store             *db.SQLStore
	dataDir           string
	deviceID          string
	debounceDelay     time.Duration
	pollInterval      time.Duration
	snapshotThreshold int
	onRemoteApplied   func(SyncReport)
	onStatusChange    func(SyncStatus)

	syncMu sync.Mutex // serializes SyncNow / flush / pull / reconfigure passes

	mu       sync.RWMutex
	syncDir  string
	enabled  bool
	status   SyncStatus
	stopCh   chan struct{}
	wakeCh   chan struct{}
	started  bool
	closed   bool
	workerWG sync.WaitGroup
}

// New constructs a Sync Folder Manager. Call Start(ctx) to run background debounced pushing and polling,
// or call SyncNow(ctx) directly for deterministic one-shot CLI/test synchronization.
func New(opts Options) (*Manager, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("syncfolder: SQLStore is required")
	}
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
		debounce = defaultDebounceDelay
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = defaultPollInterval
	}
	snapThresh := opts.SnapshotThreshold
	if snapThresh <= 0 {
		snapThresh = defaultSnapshotThreshold
	}

	syncDir := config.NormalizeDataDirPath(opts.SyncDir)
	enabled := syncDir != ""

	m := &Manager{
		store:             opts.Store,
		dataDir:           config.NormalizeDataDirPath(opts.DataDir),
		deviceID:          devID,
		debounceDelay:     debounce,
		pollInterval:      poll,
		snapshotThreshold: snapThresh,
		onRemoteApplied:   opts.OnRemoteApplied,
		onStatusChange:    opts.OnStatusChange,
		syncDir:           syncDir,
		enabled:           enabled,
		wakeCh:            make(chan struct{}, 1),
		status: SyncStatus{
			Enabled:      enabled,
			SyncDir:      syncDir,
			LocalDataDir: config.NormalizeDataDirPath(opts.DataDir),
			DeviceID:     devID,
			State:        StateDisabled,
		},
	}
	if enabled {
		m.status.State = StateIdle
		if vid, err := opts.Store.GetSyncMeta(context.Background(), db.SyncMetaVaultID); err == nil && vid != "" {
			m.status.VaultID = vid
		}
		if tsRaw, err := opts.Store.GetSyncMeta(context.Background(), db.SyncMetaLastSyncedAt); err == nil && tsRaw != "" {
			if ts, pErr := strconv.ParseInt(tsRaw, 10, 64); pErr == nil && ts > 0 {
				m.status.LastSyncedAt = ts
			}
		}
		_ = opts.Store.EnableSyncCapture(context.Background(), devID)
	} else {
		opts.Store.DisableSyncCapture()
	}
	opts.Store.SetOnLocalSyncWrite(m.notifyLocalWrite)
	return m, nil
}

// OpenForDataDir loads <dataDir>/sync.json (honoring MOTE_SYNC_DIR) and constructs a Manager
// bound to store. Used uniformly across desktop, local server, CLI, and MCP entrypoints.
func OpenForDataDir(store *db.SQLStore, dataDir string, onRemoteApplied func(SyncReport)) (*Manager, error) {
	syncCfg := config.LoadSyncConfig(dataDir)
	syncDir := ""
	if syncCfg.Enabled {
		syncDir = syncCfg.SyncDir
	}
	return New(Options{
		Store:           store,
		DataDir:         dataDir,
		SyncDir:         syncDir,
		OnRemoteApplied: onRemoteApplied,
	})
}

// StatusFromConfig builds a read-only SyncStatus snapshot from <dataDir>/sync.json when no
// live Manager is attached (e.g. deferred first-run UI or lightweight server/UI tests).
func StatusFromConfig(dataDir string) SyncStatus {
	cfg := config.LoadSyncConfig(dataDir)
	devID, _ := config.LoadOrCreateDeviceID()
	st := SyncStatus{
		Enabled:      cfg.Enabled,
		SyncDir:      cfg.SyncDir,
		LocalDataDir: config.NormalizeDataDirPath(dataDir),
		DeviceID:     devID,
		State:        StateDisabled,
	}
	if cfg.Enabled {
		st.State = StateIdle
	}
	return st
}

// Start launches the background sync loop (debounced local push + periodic remote pull).
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	if m.started || m.closed {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.stopCh = make(chan struct{})
	stopCh := m.stopCh
	enabled := m.enabled
	m.mu.Unlock()

	if enabled {
		m.signalWake()
	}

	m.workerWG.Add(1)
	go m.runLoop(ctx, stopCh)
}

// Close stops the background sync loop and performs a best-effort final push of pending local outbox ops.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	stopCh := m.stopCh
	wasStarted := m.started
	enabled := m.enabled
	m.mu.Unlock()

	m.store.SetOnLocalSyncWrite(nil)
	if wasStarted && stopCh != nil {
		close(stopCh)
		m.workerWG.Wait()
	}
	if enabled {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = m.FlushOutbox(flushCtx)
	}
}

// Status returns a thread-safe snapshot of the current Sync Folder status.
func (m *Manager) Status() SyncStatus {
	m.mu.RLock()
	st := m.status
	m.mu.RUnlock()
	if st.Enabled && m.store != nil {
		if n, err := m.store.CountSyncOutbox(context.Background()); err == nil {
			st.PendingOps = n
		}
	}
	return st
}

// Enabled reports whether a Sync Folder is currently configured and active.
func (m *Manager) Enabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enabled
}

// SyncDir returns the active Sync Folder path (empty when local-only).
func (m *Manager) SyncDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.syncDir
}

// Reconfigure live-switches or disables the Sync Folder without restarting Mote or moving mote.db.
// Validates the target folder and manifest BEFORE persisting <data_dir>/sync.json or mutating active state,
// then immediately performs an initial sync pass when enabled.
func (m *Manager) Reconfigure(ctx context.Context, rawSyncDir string) (*SyncReport, error) {
	trimmed := strings.TrimSpace(rawSyncDir)
	if trimmed == "" {
		return nil, m.Disconnect(ctx)
	}

	validDir, err := config.ValidateSyncDirCandidate(m.dataDir, trimmed)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(validDir, 0o755); err != nil {
		return nil, fmt.Errorf("create sync folder: %w", err)
	}
	// Verify or initialize manifest BEFORE persisting sync.json so a corrupt/incomplete target
	// never breaks an existing working configuration.
	if _, err := ensureManifest(validDir, m.deviceID); err != nil {
		return nil, err
	}

	saved, err := config.SaveSyncConfig(m.dataDir, config.SyncConfig{
		SyncDir: validDir,
		Enabled: true,
	})
	if err != nil {
		return nil, err
	}

	m.syncMu.Lock()
	m.mu.Lock()
	prevDir := m.syncDir
	if prevDir == "" {
		if lastDir, _ := m.store.GetSyncMeta(ctx, db.SyncMetaLastSyncDir); lastDir != "" {
			prevDir = lastDir
		}
	}
	changedDir := prevDir != "" && !config.SameDataDirPath(prevDir, saved.SyncDir)
	m.syncDir = saved.SyncDir
	m.enabled = true
	m.status.Enabled = true
	m.status.SyncDir = saved.SyncDir
	m.status.LastError = ""
	m.status.State = StateIdle
	m.mu.Unlock()

	if changedDir {
		// Switching to a different Sync Folder clears applied remote file cursors while preserving
		// sync_entity_state, sync_tombstones, and sync_outbox; force_seed_all ensures all local entities
		// seed cleanly into the newly selected target folder.
		_ = m.store.ResetSyncBookkeeping(ctx)
		_ = m.store.SetSyncMeta(ctx, db.SyncMetaForceSeedAll, "1")
	}
	_ = m.store.SetSyncMeta(ctx, db.SyncMetaLastSyncDir, saved.SyncDir)
	_ = m.store.EnableSyncCapture(ctx, m.deviceID)
	m.syncMu.Unlock()

	m.emitStatus()
	return m.SyncNow(ctx)
}

// Disconnect disables folder synchronization and returns Mote to local-only mode (~/.mote)
// without deleting any local notes or any files already written to the Sync Folder.
func (m *Manager) Disconnect(ctx context.Context) error {
	if _, err := config.SaveSyncConfig(m.dataDir, config.SyncConfig{
		SyncDir: "",
		Enabled: false,
	}); err != nil {
		return err
	}

	m.syncMu.Lock()
	m.store.DisableSyncCapture()
	_ = m.store.SetSyncMeta(ctx, db.SyncMetaDisconnectedAt, strconv.FormatInt(time.Now().UnixMilli(), 10))
	m.mu.Lock()
	m.syncDir = ""
	m.enabled = false
	m.status.Enabled = false
	m.status.SyncDir = ""
	m.status.VaultID = ""
	m.status.LastError = ""
	m.status.PendingOps = 0
	m.status.State = StateDisabled
	m.mu.Unlock()
	m.syncMu.Unlock()

	m.emitStatus()
	return nil
}

// FlushOutbox pushes any pending local sync_outbox entries (and missing local blobs) into <sync_dir>
// without running a full remote pull. Returns immediately in O(1) when sync_outbox is empty so
// read-only direct CLI invocations do zero sync-folder I/O.
func (m *Manager) FlushOutbox(ctx context.Context) (*SyncReport, error) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	m.mu.RLock()
	enabled := m.enabled
	syncDir := m.syncDir
	m.mu.RUnlock()
	if !enabled || syncDir == "" {
		return &SyncReport{}, nil
	}

	pending, err := m.store.CountSyncOutbox(ctx)
	if err != nil {
		return nil, err
	}
	if pending == 0 {
		return &SyncReport{}, nil
	}

	manifest, err := ensureManifest(syncDir, m.deviceID)
	if err != nil {
		m.recordError(err)
		return nil, err
	}

	rep := &SyncReport{
		VaultID:  manifest.VaultID,
		DeviceID: m.deviceID,
		SyncDir:  syncDir,
	}
	if err := m.pushOutboxLocked(ctx, syncDir, rep); err != nil {
		m.recordError(err)
		return rep, err
	}
	pushedBlobs, _, malformedBlobs, err := syncBlobs(ctx, m.store, m.dataDir, syncDir)
	rep.SkippedMalformed += malformedBlobs
	if err != nil {
		m.recordError(err)
		return rep, err
	}
	rep.BlobsPushed = pushedBlobs
	return rep, nil
}

// SyncNow executes a complete serialized synchronization pass:
//  1. Ensure/validate <sync_dir>/manifest.json
//  2. Reconcile any local edits/deletes made while sync was temporarily disconnected
//  3. Pull & apply any new remote snapshots and remote device OpLog chunks (idempotent, verified)
//  4. Seed initial baseline for any local-only entities not yet represented in sync_entity_state
//  5. Coalesce & flush local sync_outbox into a single immutable gzipped JSONL chunk
//  6. Sync immutable CAS blobs bidirectionally (<data_dir>/assets ↔ <sync_dir>/blobs)
//  7. Compact a fresh snapshot if total chunk count exceeds SnapshotThreshold
func (m *Manager) SyncNow(ctx context.Context) (*SyncReport, error) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	m.mu.RLock()
	enabled := m.enabled
	syncDir := m.syncDir
	m.mu.RUnlock()

	if !enabled || syncDir == "" {
		return &SyncReport{}, nil
	}

	m.setState(StateSyncing, "")

	manifest, err := ensureManifest(syncDir, m.deviceID)
	if err != nil {
		m.recordError(err)
		return nil, err
	}

	// If this local DB was previously bound to a different vault_id, clear old applied-file cursors
	// while preserving sync_entity_state, sync_tombstones, and sync_outbox so local data is never
	// silently overwritten and deletes never resurrect.
	prevVaultID, _ := m.store.GetSyncMeta(ctx, db.SyncMetaVaultID)
	if prevVaultID != "" && prevVaultID != manifest.VaultID {
		_ = m.store.ResetSyncBookkeeping(ctx)
		_ = m.store.SetSyncMeta(ctx, db.SyncMetaForceSeedAll, "1")
	}
	_ = m.store.SetSyncMeta(ctx, db.SyncMetaVaultID, manifest.VaultID)
	_ = m.store.SetSyncMeta(ctx, db.SyncMetaLastSyncDir, syncDir)

	rep := &SyncReport{
		VaultID:  manifest.VaultID,
		DeviceID: m.deviceID,
		SyncDir:  syncDir,
	}

	// 0. If the user edited or deleted notes locally while disconnected, capture those changes
	// into sync_outbox (advancing head_hlc with BaseHLC = prior synced head) BEFORE pulling remote
	// chunks so concurrent remote edits trigger conflict preservation instead of silent overwrite.
	if discRaw, _ := m.store.GetSyncMeta(ctx, db.SyncMetaDisconnectedAt); discRaw != "" {
		discAt, _ := strconv.ParseInt(discRaw, 10, 64)
		if err := m.reconcileOfflineChangesLocked(ctx, discAt); err != nil {
			m.recordError(err)
			return rep, err
		}
		_ = m.store.SetSyncMeta(ctx, db.SyncMetaDisconnectedAt, "")
	}

	// 1. Pull remote snapshots + remote device chunks FIRST so joining an existing vault
	// hydrates before we decide which local entities need initial baseline seeding.
	pulledKeys, err := m.pullRemoteLocked(ctx, syncDir, rep)
	if err != nil {
		m.recordError(err)
		return rep, err
	}

	// 2. One-time initial baseline seed for pre-existing local entities (or full re-seed when switching vaults).
	if err := m.seedBaselineIfNeededLocked(ctx, rep, pulledKeys); err != nil {
		m.recordError(err)
		return rep, err
	}

	// 3. Flush local outbox into an immutable gzipped JSONL chunk.
	if err := m.pushOutboxLocked(ctx, syncDir, rep); err != nil {
		m.recordError(err)
		return rep, err
	}

	// 4. Bidirectional immutable CAS blob sync.
	pushedBlobs, pulledBlobs, malformedBlobs, err := syncBlobs(ctx, m.store, m.dataDir, syncDir)
	rep.SkippedMalformed += malformedBlobs
	if err != nil {
		m.recordError(err)
		return rep, err
	}
	rep.BlobsPushed = pushedBlobs
	rep.BlobsPulled = pulledBlobs

	// 5. Optional periodic snapshot compaction (non-fatal if skipped).
	m.maybeCompactSnapshotLocked(ctx, syncDir, manifest.VaultID, rep)

	pending, _ := m.store.CountSyncOutbox(ctx)
	nowMs := time.Now().UnixMilli()
	_ = m.store.SetSyncMeta(ctx, db.SyncMetaLastSyncedAt, strconv.FormatInt(nowMs, 10))

	m.mu.Lock()
	m.status.VaultID = manifest.VaultID
	m.status.State = StateIdle
	m.status.LastSyncedAt = nowMs
	m.status.LastError = ""
	m.status.PendingOps = pending
	m.status.LastPushedOps = rep.PushedOps
	m.status.LastPulledOps = rep.PulledOps
	m.status.LastConflicts = rep.ConflictsSaved
	stSnap := m.status
	onStatus := m.onStatusChange
	onRemote := m.onRemoteApplied
	m.mu.Unlock()

	if onStatus != nil {
		onStatus(stSnap)
	}
	if (rep.PulledOps > 0 || rep.BlobsPulled > 0) && onRemote != nil {
		onRemote(*rep)
	}
	return rep, nil
}

// SetOnStatusChange registers or replaces the status transition callback (thread-safe).
func (m *Manager) SetOnStatusChange(fn func(SyncStatus)) {
	m.mu.Lock()
	m.onStatusChange = fn
	m.mu.Unlock()
}

func (m *Manager) notifyLocalWrite() {
	m.mu.RLock()
	enabled := m.enabled
	closed := m.closed
	m.mu.RUnlock()
	if !enabled || closed {
		return
	}
	m.signalWake()
}

func (m *Manager) signalWake() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func (m *Manager) runLoop(ctx context.Context, stopCh <-chan struct{}) {
	defer m.workerWG.Done()

	pollTicker := time.NewTicker(m.pollInterval)
	defer pollTicker.Stop()

	var debounceTimer *time.Timer
	var debounceC <-chan time.Time

	stopDebounce := func() {
		if debounceTimer != nil {
			if !debounceTimer.Stop() {
				select {
				case <-debounceTimer.C:
				default:
				}
			}
			debounceTimer = nil
			debounceC = nil
		}
	}
	defer stopDebounce()

	// Run an initial sync shortly after startup when enabled.
	if m.Enabled() {
		_, _ = m.SyncNow(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-stopCh:
			return
		case <-m.wakeCh:
			if !m.Enabled() {
				continue
			}
			if debounceTimer == nil {
				debounceTimer = time.NewTimer(m.debounceDelay)
				debounceC = debounceTimer.C
			} else {
				if !debounceTimer.Stop() {
					select {
					case <-debounceTimer.C:
					default:
					}
				}
				debounceTimer.Reset(m.debounceDelay)
			}
		case <-debounceC:
			debounceTimer = nil
			debounceC = nil
			if m.Enabled() {
				_, _ = m.SyncNow(ctx)
			}
		case <-pollTicker.C:
			if m.Enabled() {
				_, _ = m.SyncNow(ctx)
			}
		}
	}
}

func (m *Manager) setState(state SyncState, errMsg string) {
	m.mu.Lock()
	m.status.State = state
	m.status.LastError = errMsg
	stSnap := m.status
	onStatus := m.onStatusChange
	m.mu.Unlock()
	if onStatus != nil {
		onStatus(stSnap)
	}
}

func (m *Manager) recordError(err error) {
	if err == nil {
		return
	}
	m.setState(StateError, err.Error())
}

func (m *Manager) emitStatus() {
	m.mu.RLock()
	onStatus := m.onStatusChange
	m.mu.RUnlock()
	if onStatus != nil {
		onStatus(m.Status())
	}
}

func (m *Manager) pullRemoteLocked(ctx context.Context, syncDir string, rep *SyncReport) (map[string]struct{}, error) {
	pulledKeys := make(map[string]struct{})
	appliedMap, err := m.store.ListSyncAppliedFiles(ctx)
	if err != nil {
		return pulledKeys, err
	}

	// Collect entity keys with unpushed local outbox mutations so snapshot replay distinguishes
	// genuine concurrent local edits from normal compacted fast-forwards.
	pendingLocal := make(map[string]struct{})
	if outboxEntries, oErr := m.store.ListSyncOutbox(ctx, 10000); oErr == nil {
		for _, e := range outboxEntries {
			pendingLocal[db.SyncEntityKey(e.EntityType, e.EntityID)] = struct{}{}
		}
	}

	// 1. Apply latest unapplied snapshot first (fast-path hydration for new devices).
	snapsDir := filepath.Join(syncDir, "snapshots")
	if entries, err := os.ReadDir(snapsDir); err == nil {
		var snapFiles []string
		for _, ent := range entries {
			if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") || !strings.HasSuffix(ent.Name(), ".json.gz") {
				continue
			}
			snapFiles = append(snapFiles, ent.Name())
		}
		sort.Strings(snapFiles)
		// Apply from newest valid snapshot backwards until one verifies cleanly.
		for i := len(snapFiles) - 1; i >= 0; i-- {
			name := snapFiles[i]
			if _, done := appliedMap["_snapshots/"+name]; done {
				break
			}
			fullPath := filepath.Join(snapsDir, name)
			snap, shaHex, rErr := readVerifiedSnapshot(fullPath)
			if rErr != nil {
				rep.SkippedMalformed++
				continue
			}
			ops, cErr := snapshotToOpRecords(snap)
			if cErr != nil {
				rep.SkippedMalformed++
				continue
			}
			var stats applyStats
			txErr := m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
				var aErr error
				stats, aErr = applyOpRecordsTx(ctx, m.store, tx, ops, applyOptions{
					fromSnapshot:  true,
					snapshotHLC:   snap.SnapshotHLC,
					localDeviceID: m.deviceID,
					pendingLocal:  pendingLocal,
					pulledKeys:    pulledKeys,
				})
				if aErr != nil {
					return aErr
				}
				syncTx := tx.(db.TxSyncOps)
				if err := syncTx.MarkSyncFileApplied(ctx, "_snapshots", name, shaHex, time.Now().UnixMilli()); err != nil {
					return err
				}
				return syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC, snap.SnapshotHLC)
			})
			if txErr != nil {
				return pulledKeys, fmt.Errorf("apply snapshot %s: %w", name, txErr)
			}
			rep.PulledSnapshots++
			rep.PulledOps += stats.appliedOps
			rep.ConflictsSaved += stats.conflicts
			rep.ConflictNoteIDs = appendUniqueStrings(rep.ConflictNoteIDs, stats.conflictNoteIDs)
			break
		}
	}

	lastSnapHLC, _ := m.store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC)

	// 2. Scan ops/<device_id>/*.jsonl.gz across ALL devices (skipping already-applied chunks
	// and historical chunks already subsumed by an applied snapshot).
	opsRoot := filepath.Join(syncDir, "ops")
	devEntries, err := os.ReadDir(opsRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return pulledKeys, nil
		}
		return pulledKeys, err
	}

	type pendingChunk struct {
		deviceID string
		fileName string
		fullPath string
		chunkHLC string
	}
	var pending []pendingChunk

	for _, devEnt := range devEntries {
		if !devEnt.IsDir() || strings.HasPrefix(devEnt.Name(), ".") {
			continue
		}
		devID := devEnt.Name()
		chunkEntries, err := os.ReadDir(filepath.Join(opsRoot, devID))
		if err != nil {
			continue
		}
		for _, chEnt := range chunkEntries {
			if chEnt.IsDir() || strings.HasPrefix(chEnt.Name(), ".") || !strings.HasSuffix(chEnt.Name(), ".jsonl.gz") {
				continue
			}
			key := devID + "/" + chEnt.Name()
			if _, done := appliedMap[key]; done {
				continue
			}
			pending = append(pending, pendingChunk{
				deviceID: devID,
				fileName: chEnt.Name(),
				fullPath: filepath.Join(opsRoot, devID, chEnt.Name()),
				chunkHLC: extractChunkHLC(chEnt.Name()),
			})
		}
	}

	// Sort deterministically by (HLC token in filename, deviceID, fileName) so cross-device causality replays cleanly.
	sort.Slice(pending, func(i, j int) bool {
		if cmp := db.CompareHLC(pending[i].chunkHLC, pending[j].chunkHLC); cmp != 0 {
			return cmp < 0
		}
		if pending[i].deviceID != pending[j].deviceID {
			return pending[i].deviceID < pending[j].deviceID
		}
		return pending[i].fileName < pending[j].fileName
	})

	for _, ch := range pending {
		if err := ctx.Err(); err != nil {
			return pulledKeys, err
		}
		// Skip historical chunks already completely subsumed by the applied snapshot so fresh joins
		// do not replay superseded edits and fabricate bogus sync_conflict revisions.
		if lastSnapHLC != "" && ch.chunkHLC != "" && db.CompareHLC(ch.chunkHLC, lastSnapHLC) <= 0 {
			_ = m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
				return tx.(db.TxSyncOps).MarkSyncFileApplied(ctx, ch.deviceID, ch.fileName, "subsumed-by-snapshot", time.Now().UnixMilli())
			})
			continue
		}

		ops, shaHex, rErr := readVerifiedChunk(ch.fullPath)
		if rErr != nil {
			// Do NOT mark applied; cloud drive may still be downloading this chunk.
			rep.SkippedMalformed++
			continue
		}
		var stats applyStats
		txErr := m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
			var aErr error
			stats, aErr = applyOpRecordsTx(ctx, m.store, tx, ops, applyOptions{
				fromSnapshot:  false,
				snapshotHLC:   lastSnapHLC,
				localDeviceID: m.deviceID,
				pendingLocal:  pendingLocal,
				pulledKeys:    pulledKeys,
			})
			if aErr != nil {
				return aErr
			}
			syncTx := tx.(db.TxSyncOps)
			return syncTx.MarkSyncFileApplied(ctx, ch.deviceID, ch.fileName, shaHex, time.Now().UnixMilli())
		})
		if txErr != nil {
			if errors.Is(txErr, errDeferredDependency) {
				// Parent entity chunk (e.g. comment_thread) has not arrived yet; retry on next pass.
				rep.SkippedMalformed++
				continue
			}
			return pulledKeys, fmt.Errorf("apply remote chunk %s/%s: %w", ch.deviceID, ch.fileName, txErr)
		}
		rep.PulledChunks++
		rep.PulledOps += stats.appliedOps
		rep.ConflictsSaved += stats.conflicts
		rep.ConflictNoteIDs = appendUniqueStrings(rep.ConflictNoteIDs, stats.conflictNoteIDs)
	}

	return pulledKeys, nil
}

func appendUniqueStrings(dst []string, items []string) []string {
	for _, raw := range items {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		exists := false
		for _, cur := range dst {
			if cur == id {
				exists = true
				break
			}
		}
		if !exists {
			dst = append(dst, id)
		}
	}
	return dst
}

func extractChunkHLC(fileName string) string {
	// Format: "<seq>_<hlc>_<sha8>.jsonl.gz"
	stem := strings.TrimSuffix(fileName, ".jsonl.gz")
	first := strings.IndexByte(stem, '_')
	last := strings.LastIndexByte(stem, '_')
	if first < 0 || last <= first {
		return stem
	}
	return stem[first+1 : last]
}

// walkLocalEntities iterates over every synced local entity across all 11 tables in dependency order,
// supplying (entityType, entityID, updatedAtMs, payload). updatedAtMs == 0 for tables without updated_at.
func walkLocalEntities(ctx context.Context, store *db.SQLStore, fn func(entType db.SyncEntityType, entID string, updatedAtMs int64, payload any) error) error {
	folders, err := store.ListFolders(ctx)
	if err != nil {
		return err
	}
	for _, f := range folders {
		if err := fn(db.SyncEntityFolder, f.ID, f.UpdatedAt, f); err != nil {
			return err
		}
	}
	dbs, err := store.ListDatabases(ctx)
	if err != nil {
		return err
	}
	for _, d := range dbs {
		if err := fn(db.SyncEntityDatabase, d.ID, d.UpdatedAt, d); err != nil {
			return err
		}
	}
	props, err := store.ListPropertyDefs(ctx)
	if err != nil {
		return err
	}
	for _, p := range props {
		if err := fn(db.SyncEntityPropertyDef, p.ID, p.UpdatedAt, p); err != nil {
			return err
		}
	}
	views, err := store.ListViews(ctx)
	if err != nil {
		return err
	}
	for _, v := range views {
		if err := fn(db.SyncEntityView, v.ID, v.UpdatedAt, v); err != nil {
			return err
		}
	}
	notes, err := store.ListNotes(ctx)
	if err != nil {
		return err
	}
	for _, n := range notes {
		if err := fn(db.SyncEntityNote, n.ID, n.UpdatedAt, n); err != nil {
			return err
		}
	}
	npvs, err := store.ListNotePropertyValues(ctx)
	if err != nil {
		return err
	}
	for _, pv := range npvs {
		if err := fn(db.SyncEntityNotePropVal, db.NotePropValSyncID(pv.NoteID, pv.PropertyID), 0, pv); err != nil {
			return err
		}
	}
	blobs, err := store.ListBlobs(ctx)
	if err != nil {
		return err
	}
	for _, b := range blobs {
		if err := fn(db.SyncEntityBlob, b.SHA256, b.CreatedAt, b); err != nil {
			return err
		}
	}
	templates, err := store.ListTemplates(ctx)
	if err != nil {
		return err
	}
	for _, tpl := range templates {
		if err := fn(db.SyncEntityTemplate, tpl.ID, tpl.UpdatedAt, tpl); err != nil {
			return err
		}
	}
	boards, err := store.ListWhiteboards(ctx, true, true)
	if err != nil {
		return err
	}
	for _, wb := range boards {
		if err := fn(db.SyncEntityWhiteboard, wb.ID, wb.UpdatedAt, wb); err != nil {
			return err
		}
	}
	threads, err := store.ListCommentThreads(ctx, true)
	if err != nil {
		return err
	}
	for _, th := range threads {
		if err := fn(db.SyncEntityCommentThread, th.ID, th.UpdatedAt, th); err != nil {
			return err
		}
	}
	messages, err := store.ListCommentMessages(ctx, true)
	if err != nil {
		return err
	}
	for _, msg := range messages {
		if err := fn(db.SyncEntityCommentMessage, msg.ID, msg.UpdatedAt, msg); err != nil {
			return err
		}
	}
	return nil
}

// reconcileOfflineChangesLocked captures local creations, edits, and permanent deletions made while
// folder sync was disconnected, advancing head_hlc with BaseHLC = previous synced head BEFORE pulling
// remote chunks so offline work is preserved and concurrent edits trigger sync_conflict revisions.
func (m *Manager) reconcileOfflineChangesLocked(ctx context.Context, disconnectedAt int64) error {
	heads, err := m.store.ListAllSyncEntityHeads(ctx)
	if err != nil {
		return err
	}
	headSet := make(map[string]struct{}, len(heads))
	for _, h := range heads {
		headSet[db.SyncEntityKey(h.EntityType, h.EntityID)] = struct{}{}
	}
	tombs, err := m.store.ListAllSyncTombstones(ctx)
	if err != nil {
		return err
	}
	tombSet := make(map[string]struct{}, len(tombs))
	for _, t := range tombs {
		tombSet[db.SyncEntityKey(t.EntityType, t.EntityID)] = struct{}{}
	}

	present := make(map[string]struct{}, len(heads))
	cutoff := disconnectedAt - 2000 // small clock-jitter margin
	if cutoff < 0 {
		cutoff = 0
	}

	if err := walkLocalEntities(ctx, m.store, func(entType db.SyncEntityType, entID string, updatedAtMs int64, payload any) error {
		key := db.SyncEntityKey(entType, entID)
		present[key] = struct{}{}
		_, hadHead := headSet[key]
		if !hadHead || updatedAtMs == 0 || updatedAtMs >= cutoff {
			return m.store.EnqueueSyncOutboxEntry(ctx, entType, entID, db.SyncOpUpsert, payload)
		}
		return nil
	}); err != nil {
		return err
	}

	// Any previously synced entity that disappeared locally while disconnected was permanently deleted.
	for _, h := range heads {
		key := db.SyncEntityKey(h.EntityType, h.EntityID)
		if _, exists := present[key]; exists {
			continue
		}
		if _, alreadyTomb := tombSet[key]; alreadyTomb {
			continue
		}
		if err := m.store.EnqueueSyncOutboxEntry(ctx, h.EntityType, h.EntityID, db.SyncOpTombstone, nil); err != nil {
			return err
		}
	}
	return nil
}

// seedBaselineIfNeededLocked scans all local tables once per sync folder binding and enqueues
// any pre-existing local entity that does not yet have a tracked head_hlc in sync_entity_state
// (or all local entities not just pulled from the target folder when switching to a brand-new vault).
func (m *Manager) seedBaselineIfNeededLocked(ctx context.Context, rep *SyncReport, pulledKeys map[string]struct{}) error {
	forceAll, _ := m.store.GetSyncMeta(ctx, db.SyncMetaForceSeedAll)
	if forceAll != "1" {
		if seeded, _ := m.store.GetSyncMeta(ctx, db.SyncMetaBaselineSeeded); seeded == "1" {
			return nil
		}
	}

	heads, err := m.store.ListAllSyncEntityHeads(ctx)
	if err != nil {
		return err
	}
	hasHead := make(map[string]struct{}, len(heads))
	for _, h := range heads {
		hasHead[db.SyncEntityKey(h.EntityType, h.EntityID)] = struct{}{}
	}

	if err := walkLocalEntities(ctx, m.store, func(entType db.SyncEntityType, entID string, _ int64, payload any) error {
		key := db.SyncEntityKey(entType, entID)
		if forceAll == "1" {
			if _, fromTarget := pulledKeys[key]; fromTarget {
				return nil
			}
		} else {
			if _, ok := hasHead[key]; ok {
				return nil
			}
		}
		if err := m.store.EnqueueSyncOutboxEntry(ctx, entType, entID, db.SyncOpUpsert, payload); err != nil {
			return err
		}
		hasHead[key] = struct{}{}
		rep.BaselineSeeded++
		return nil
	}); err != nil {
		return err
	}

	if forceAll == "1" {
		_ = m.store.SetSyncMeta(ctx, db.SyncMetaForceSeedAll, "")
	}
	return m.store.SetSyncMeta(ctx, db.SyncMetaBaselineSeeded, "1")
}

func (m *Manager) pushOutboxLocked(ctx context.Context, syncDir string, rep *SyncReport) error {
	for {
		entries, err := m.store.ListSyncOutbox(ctx, 2000)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return nil
		}
		maxSeq := entries[len(entries)-1].Seq
		ops := coalesceOutbox(m.deviceID, entries)
		if len(ops) == 0 {
			if err := m.store.DeleteSyncOutboxUpTo(ctx, maxSeq); err != nil {
				return err
			}
			continue
		}

		maxHLC := ops[len(ops)-1].HLC
		for _, op := range ops {
			if db.CompareHLC(op.HLC, maxHLC) > 0 {
				maxHLC = op.HLC
			}
		}

		nextChunkSeq := m.nextDeviceChunkSeq(ctx, syncDir)
		fileName, shaHex, err := writeChunkAtomic(syncDir, m.deviceID, nextChunkSeq, maxHLC, ops)
		if err != nil {
			return err
		}

		// Record our own chunk as already applied so we never replay our own writes,
		// advance outbox_seq, and clear flushed sync_outbox entries atomically.
		if err := m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
			syncTx := tx.(db.TxSyncOps)
			if err := syncTx.MarkSyncFileApplied(ctx, m.deviceID, fileName, shaHex, time.Now().UnixMilli()); err != nil {
				return err
			}
			return syncTx.SetSyncMeta(ctx, db.SyncMetaOutboxSeq, strconv.FormatUint(nextChunkSeq, 10))
		}); err != nil {
			return err
		}
		if err := m.store.DeleteSyncOutboxUpTo(ctx, maxSeq); err != nil {
			return err
		}

		rep.PushedChunks++
		rep.PushedOps += len(ops)

		if len(entries) < 2000 {
			return nil
		}
	}
}

func (m *Manager) nextDeviceChunkSeq(ctx context.Context, syncDir string) uint64 {
	var maxSeq uint64
	if raw, err := m.store.GetSyncMeta(ctx, db.SyncMetaOutboxSeq); err == nil && raw != "" {
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil && v > maxSeq {
			maxSeq = v
		}
	}
	// Also scan existing files in ops/<device_id>/ so sequence numbers never collide even after a local reset.
	if entries, err := os.ReadDir(filepath.Join(syncDir, "ops", m.deviceID)); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jsonl.gz") {
				continue
			}
			if idx := strings.IndexByte(ent.Name(), '_'); idx > 0 {
				if v, err := strconv.ParseUint(ent.Name()[:idx], 10, 64); err == nil && v > maxSeq {
					maxSeq = v
				}
			}
		}
	}
	return maxSeq + 1
}

func (m *Manager) maybeCompactSnapshotLocked(ctx context.Context, syncDir, vaultID string, rep *SyncReport) {
	if m.snapshotThreshold <= 0 {
		return
	}
	// Count total chunks newer than last_snapshot_hlc across ops/*/.
	lastSnapHLC, _ := m.store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC)
	opsRoot := filepath.Join(syncDir, "ops")
	devEntries, err := os.ReadDir(opsRoot)
	if err != nil {
		return
	}
	newerChunks := 0
	for _, dev := range devEntries {
		if !dev.IsDir() || strings.HasPrefix(dev.Name(), ".") {
			continue
		}
		files, err := os.ReadDir(filepath.Join(opsRoot, dev.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || strings.HasPrefix(f.Name(), ".") || !strings.HasSuffix(f.Name(), ".jsonl.gz") {
				continue
			}
			if lastSnapHLC == "" || db.CompareHLC(extractChunkHLC(f.Name()), lastSnapHLC) > 0 {
				newerChunks++
			}
		}
	}
	if newerChunks < m.snapshotThreshold {
		return
	}
	snap, err := buildSnapshotDoc(ctx, m.store, vaultID, m.deviceID)
	if err != nil {
		return
	}
	fileName, shaHex, err := writeSnapshotAtomic(syncDir, *snap)
	if err != nil {
		return
	}
	_ = m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
		syncTx := tx.(db.TxSyncOps)
		if err := syncTx.MarkSyncFileApplied(ctx, "_snapshots", fileName, shaHex, time.Now().UnixMilli()); err != nil {
			return err
		}
		return syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC, snap.SnapshotHLC)
	})
	rep.SnapshotWritten = true
}

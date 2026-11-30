package syncfolder

import (
	"context"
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
		_ = opts.Store.EnableSyncCapture(context.Background(), devID)
	} else {
		opts.Store.DisableSyncCapture()
	}
	opts.Store.SetOnLocalSyncWrite(m.notifyLocalWrite)
	return m, nil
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
// Persists <data_dir>/sync.json and immediately performs an initial sync pass when enabled.
func (m *Manager) Reconfigure(ctx context.Context, rawSyncDir string) (*SyncReport, error) {
	trimmed := strings.TrimSpace(rawSyncDir)
	if trimmed == "" {
		return nil, m.Disconnect(ctx)
	}

	saved, err := config.SaveSyncConfig(m.dataDir, config.SyncConfig{
		SyncDir: trimmed,
		Enabled: true,
	})
	if err != nil {
		return nil, err
	}

	m.syncMu.Lock()
	m.mu.Lock()
	prevDir := m.syncDir
	changedDir := !config.SameDataDirPath(prevDir, saved.SyncDir)
	m.syncDir = saved.SyncDir
	m.enabled = true
	m.status.Enabled = true
	m.status.SyncDir = saved.SyncDir
	m.status.LastError = ""
	m.status.State = StateIdle
	m.mu.Unlock()

	if changedDir {
		// Preserve entity_state only when staying in the same sync dir; switching to a different sync folder
		// resets applied-file cursors & baseline flag so existing local entities seed cleanly into the new target.
		_ = m.store.ResetSyncBookkeeping(ctx, false)
	}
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
// without running a full remote pull. Ideal for fast CLI/MCP shutdown flushes.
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
	pushedBlobs, _, err := syncBlobs(ctx, m.store, m.dataDir, syncDir)
	if err == nil {
		rep.BlobsPushed = pushedBlobs
	}
	return rep, nil
}

// SyncNow executes a complete serialized synchronization pass:
//  1. Ensure/validate <sync_dir>/manifest.json
//  2. Pull & apply any new remote snapshots and remote device OpLog chunks (idempotent, verified)
//  3. Seed initial baseline for any local-only entities not yet represented in sync_entity_state
//  4. Coalesce & flush local sync_outbox into a single immutable gzipped JSONL chunk
//  5. Sync immutable CAS blobs bidirectionally (<data_dir>/assets ↔ <sync_dir>/blobs)
//  6. Compact a fresh snapshot if total chunk count exceeds SnapshotThreshold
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
	// while keeping local entities intact so both sets merge cleanly without dropping data.
	prevVaultID, _ := m.store.GetSyncMeta(ctx, "vault_id")
	if prevVaultID != "" && prevVaultID != manifest.VaultID {
		_ = m.store.ResetSyncBookkeeping(ctx, false)
	}
	_ = m.store.SetSyncMeta(ctx, "vault_id", manifest.VaultID)

	rep := &SyncReport{
		VaultID:  manifest.VaultID,
		DeviceID: m.deviceID,
		SyncDir:  syncDir,
	}

	// 1. Pull remote snapshots + remote device chunks FIRST so joining an existing vault
	// hydrates before we decide which local entities need initial baseline seeding.
	if err := m.pullRemoteLocked(ctx, syncDir, rep); err != nil {
		m.recordError(err)
		return rep, err
	}

	// 2. One-time initial baseline seed for pre-existing local entities that have no head_hlc yet.
	if err := m.seedBaselineIfNeededLocked(ctx, rep); err != nil {
		m.recordError(err)
		return rep, err
	}

	// 3. Flush local outbox into an immutable gzipped JSONL chunk.
	if err := m.pushOutboxLocked(ctx, syncDir, rep); err != nil {
		m.recordError(err)
		return rep, err
	}

	// 4. Bidirectional immutable CAS blob sync.
	pushedBlobs, pulledBlobs, err := syncBlobs(ctx, m.store, m.dataDir, syncDir)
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

func (m *Manager) pullRemoteLocked(ctx context.Context, syncDir string, rep *SyncReport) error {
	appliedMap, err := m.store.ListSyncAppliedFiles(ctx)
	if err != nil {
		return err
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
				stats, aErr = applyOpRecordsTx(ctx, m.store, tx, ops)
				if aErr != nil {
					return aErr
				}
				syncTx := tx.(db.TxSyncOps)
				if err := syncTx.MarkSyncFileApplied(ctx, "_snapshots", name, shaHex, time.Now().UnixMilli()); err != nil {
					return err
				}
				return syncTx.SetSyncMeta(ctx, "last_snapshot_hlc", snap.SnapshotHLC)
			})
			if txErr != nil {
				return fmt.Errorf("apply snapshot %s: %w", name, txErr)
			}
			rep.PulledSnapshots++
			rep.PulledOps += stats.appliedOps
			rep.ConflictsSaved += stats.conflicts
			break
		}
	}

	// 2. Scan ops/<device_id>/*.jsonl.gz across ALL devices (including our own device_id if another
	// reinstall reused it, though normal replay skips already-applied chunks).
	opsRoot := filepath.Join(syncDir, "ops")
	devEntries, err := os.ReadDir(opsRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	type pendingChunk struct {
		deviceID string
		fileName string
		fullPath string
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
			})
		}
	}

	// Sort deterministically by (HLC token in filename, deviceID, fileName) so cross-device causality replays cleanly.
	sort.Slice(pending, func(i, j int) bool {
		hi := extractChunkHLC(pending[i].fileName)
		hj := extractChunkHLC(pending[j].fileName)
		if cmp := db.CompareHLC(hi, hj); cmp != 0 {
			return cmp < 0
		}
		if pending[i].deviceID != pending[j].deviceID {
			return pending[i].deviceID < pending[j].deviceID
		}
		return pending[i].fileName < pending[j].fileName
	})

	for _, ch := range pending {
		if err := ctx.Err(); err != nil {
			return err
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
			stats, aErr = applyOpRecordsTx(ctx, m.store, tx, ops)
			if aErr != nil {
				return aErr
			}
			syncTx := tx.(db.TxSyncOps)
			return syncTx.MarkSyncFileApplied(ctx, ch.deviceID, ch.fileName, shaHex, time.Now().UnixMilli())
		})
		if txErr != nil {
			return fmt.Errorf("apply remote chunk %s/%s: %w", ch.deviceID, ch.fileName, txErr)
		}
		rep.PulledChunks++
		rep.PulledOps += stats.appliedOps
		rep.ConflictsSaved += stats.conflicts
	}

	return nil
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

// seedBaselineIfNeededLocked scans all local tables once per sync folder binding and enqueues
// any pre-existing local entity that does not yet have a tracked head_hlc in sync_entity_state.
func (m *Manager) seedBaselineIfNeededLocked(ctx context.Context, rep *SyncReport) error {
	if seeded, _ := m.store.GetSyncMeta(ctx, "baseline_seeded"); seeded == "1" {
		return nil
	}

	heads, err := m.store.ListAllSyncEntityHeads(ctx)
	if err != nil {
		return err
	}
	hasHead := make(map[string]struct{}, len(heads))
	for _, h := range heads {
		hasHead[h.EntityType+"/"+h.EntityID] = struct{}{}
	}

	enqueueIfNew := func(entType, entID string, payload any) error {
		if _, ok := hasHead[entType+"/"+entID]; ok {
			return nil
		}
		if err := m.store.EnqueueSyncOutboxEntry(ctx, entType, entID, db.SyncOpUpsert, payload); err != nil {
			return err
		}
		hasHead[entType+"/"+entID] = struct{}{}
		rep.BaselineSeeded++
		return nil
	}

	folders, err := m.store.ListFolders(ctx)
	if err != nil {
		return err
	}
	for _, f := range folders {
		if err := enqueueIfNew(db.SyncEntityFolder, f.ID, f); err != nil {
			return err
		}
	}
	dbs, err := m.store.ListDatabases(ctx)
	if err != nil {
		return err
	}
	for _, d := range dbs {
		if err := enqueueIfNew(db.SyncEntityDatabase, d.ID, d); err != nil {
			return err
		}
	}
	props, err := m.store.ListPropertyDefs(ctx)
	if err != nil {
		return err
	}
	for _, p := range props {
		if err := enqueueIfNew(db.SyncEntityPropertyDef, p.ID, p); err != nil {
			return err
		}
	}
	views, err := m.store.ListViews(ctx)
	if err != nil {
		return err
	}
	for _, v := range views {
		if err := enqueueIfNew(db.SyncEntityView, v.ID, v); err != nil {
			return err
		}
	}
	notes, err := m.store.ListNotes(ctx)
	if err != nil {
		return err
	}
	for _, n := range notes {
		if err := enqueueIfNew(db.SyncEntityNote, n.ID, n); err != nil {
			return err
		}
	}
	npvs, err := m.store.ListNotePropertyValues(ctx)
	if err != nil {
		return err
	}
	for _, pv := range npvs {
		if err := enqueueIfNew(db.SyncEntityNotePropVal, db.NotePropValSyncID(pv.NoteID, pv.PropertyID), pv); err != nil {
			return err
		}
	}
	blobs, err := m.store.ListBlobs(ctx)
	if err != nil {
		return err
	}
	for _, b := range blobs {
		if err := enqueueIfNew(db.SyncEntityBlob, b.SHA256, b); err != nil {
			return err
		}
	}
	templates, err := m.store.ListTemplates(ctx)
	if err != nil {
		return err
	}
	for _, tpl := range templates {
		if err := enqueueIfNew(db.SyncEntityTemplate, tpl.ID, tpl); err != nil {
			return err
		}
	}
	boards, err := m.store.ListWhiteboards(ctx, true, true)
	if err != nil {
		return err
	}
	for _, wb := range boards {
		if err := enqueueIfNew(db.SyncEntityWhiteboard, wb.ID, wb); err != nil {
			return err
		}
	}
	threads, err := m.store.ListCommentThreads(ctx, true)
	if err != nil {
		return err
	}
	for _, th := range threads {
		if err := enqueueIfNew(db.SyncEntityCommentThread, th.ID, th); err != nil {
			return err
		}
	}
	messages, err := m.store.ListCommentMessages(ctx, true)
	if err != nil {
		return err
	}
	for _, msg := range messages {
		if err := enqueueIfNew(db.SyncEntityCommentMessage, msg.ID, msg); err != nil {
			return err
		}
	}

	return m.store.SetSyncMeta(ctx, "baseline_seeded", "1")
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
			return syncTx.SetSyncMeta(ctx, "outbox_seq", strconv.FormatUint(nextChunkSeq, 10))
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
	if raw, err := m.store.GetSyncMeta(ctx, "outbox_seq"); err == nil && raw != "" {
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
	lastSnapHLC, _ := m.store.GetSyncMeta(ctx, "last_snapshot_hlc")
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
		return syncTx.SetSyncMeta(ctx, "last_snapshot_hlc", snap.SnapshotHLC)
	})
	rep.SnapshotWritten = true
}

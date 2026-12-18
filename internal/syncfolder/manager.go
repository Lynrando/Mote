package syncfolder

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	outboxBatchSize             = 500
	lastSyncedAtPersistInterval = 5 * time.Minute
	blobCacheReverifyInterval   = 30 * time.Minute
	maxRetainedSnapshots        = 3
)

var errPairedSyncFolderMissingManifest = errors.New("manifest.json is missing from paired sync folder (waiting for drive mount or sync)")

type snapshotDeleter interface {
	deleteSnapshot(ctx context.Context, fileName string) error
}

// Manager orchestrates end-to-end encrypted OpLog folder synchronization between a local SQLite
// database (always stored on local disk, e.g. ~/.mote) and a user-chosen Sync Folder (Google Drive,
// iCloud Drive, Dropbox, Syncthing, or a custom Transport).
type Manager struct {
	store             *db.SQLStore
	dataDir           string
	deviceID          string
	kdfParams         Argon2Params
	presetCred        UnlockCredential
	customTransport   Transport
	debounceDelay        time.Duration
	pollInterval         time.Duration
	initialPollDelay     time.Duration
	startupProbeTimeout  time.Duration
	snapshotThreshold    int
	onRemoteApplied      func(SyncReport)
	onRemoteNotesApplied func(context.Context)
	onStatusChange       func(SyncStatus)

	ignored             ignoredFileLogger
	localSyncWriteEpoch atomic.Uint64

	syncMu sync.Mutex // serializes SyncNow / flush / pull / reconfigure / lock / unlock passes

	// Caches strictly guarded by syncMu.
	layoutEnsuredFor       string
	cachedManifestTr       Transport
	cachedManifestStat     manifestStat
	cachedManifest         *Manifest
	persistedVaultID       string
	persistedSyncDir       string
	persistedLastSyncedAt  int64
	metaCacheLoaded        bool
	syncedBlobs            map[string]struct{}
	syncedBlobsVerifiedAt  time.Time
	syncedBlobsVaultID     string
	blobsPendingSync       bool
	blobsDirty             bool
	blobSyncLastLocalEpoch uint64
	cachedBlobDirTr        Transport
	cachedBlobDirStat      blobDirStat
	cachedBlobDirKnown     bool

	mu                sync.RWMutex
	syncDir           string
	transport         Transport
	enabled           bool
	keyring           *vaultKeyring // non-nil iff unlocked with verified key_commitment
	status            SyncStatus
	lockStateResolved bool
	probeCancel       context.CancelFunc
	stopCh            chan struct{}
	wakeCh            chan struct{}
	started           bool
	closed            bool
	workerWG          sync.WaitGroup
}

// inspectVault is the single authoritative read-only inspector for manifest validity and local key commitment.
// If preset is non-empty and the local key is absent or mismatched, it unwraps manifest.json and caches the VEK.
func inspectVault(ctx context.Context, tr Transport, dataDir string, preset UnlockCredential) VaultInspection {
	if tr == nil {
		return VaultInspection{State: VaultInvalid, Err: fmt.Errorf("sync transport is not configured")}
	}
	raw, err := tr.ReadManifest(ctx)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			hasArtifacts, aErr := tr.HasAnySyncArtifacts(ctx)
			if aErr != nil {
				return VaultInspection{State: VaultInvalid, Err: aErr}
			}
			if hasArtifacts {
				return VaultInspection{
					State: VaultInvalid,
					Err:   fmt.Errorf("manifest.json is missing while sync folder already contains sync files (waiting for cloud sync)"),
				}
			}
			return VaultInspection{State: VaultEmpty}
		}
		return VaultInspection{State: VaultInvalid, Err: fmt.Errorf("read manifest.json: %w", err)}
	}

	manifest, pErr := parseAndValidateManifest(raw)
	if pErr != nil {
		return VaultInspection{State: VaultInvalid, Err: pErr}
	}

	if cachedVEK, ok, lErr := LoadLocalVEK(dataDir, manifest.VaultID); lErr == nil && ok {
		if kr, vErr := verifyAndBuildKeyring(manifest, cachedVEK); vErr == nil {
			return VaultInspection{
				State:    VaultUnlocked,
				Manifest: manifest,
				Keyring:  kr,
				VaultID:  manifest.VaultID,
			}
		}
	}

	if !preset.IsEmpty() {
		if kr, uErr := unwrapManifest(manifest, preset); uErr == nil {
			_ = SaveLocalVEK(dataDir, manifest.VaultID, kr.vek)
			return VaultInspection{
				State:    VaultUnlocked,
				Manifest: manifest,
				Keyring:  kr,
				VaultID:  manifest.VaultID,
			}
		}
	}

	return VaultInspection{
		State:    VaultLocked,
		Manifest: manifest,
		VaultID:  manifest.VaultID,
	}
}

// InspectSyncFolder performs an authoritative read-only check on rawSyncDir against dataDir,
// validating manifest.json and verifying any cached local VEK against key_commitment.
func InspectSyncFolder(dataDir, rawSyncDir string) VaultInspection {
	dir := config.NormalizeDataDirPath(rawSyncDir)
	if dir == "" {
		return VaultInspection{State: VaultEmpty}
	}
	insp := inspectVault(context.Background(), NewLocalDirTransport(dir), dataDir, UnlockCredential{})
	if insp.Keyring != nil {
		insp.Keyring.zeroize()
		insp.Keyring = nil
	}
	return insp
}

// New constructs an E2EE Sync Folder Manager. Call Start(ctx) to run background debounced pushing
// and polling, or call SyncNow(ctx) directly for deterministic one-shot CLI/test synchronization.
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
	initialPollDelay := opts.InitialPollDelay
	if initialPollDelay < 0 {
		initialPollDelay = 0
	}
	probeTimeout := opts.StartupProbeTimeout
	if probeTimeout <= 0 {
		probeTimeout = defaultStartupProbeTimeout
	}
	snapThresh := opts.SnapshotThreshold
	if snapThresh <= 0 {
		snapThresh = defaultSnapshotThreshold
	}
	kdf := DefaultArgon2Params
	if opts.KDFParams != nil {
		if err := validateArgon2Params(*opts.KDFParams); err != nil {
			return nil, err
		}
		kdf = *opts.KDFParams
	}

	presetSecret := opts.Passphrase
	if presetSecret == "" {
		presetSecret = os.Getenv(config.EnvSyncPassphrase)
	}

	dataDir := config.NormalizeDataDirPath(opts.DataDir)
	syncDir := config.NormalizeDataDirPath(opts.SyncDir)
	enabled := syncDir != "" || opts.Transport != nil

	var tr Transport
	if opts.Transport != nil {
		tr = opts.Transport
	} else if syncDir != "" {
		tr = NewLocalDirTransport(syncDir)
	}

	m := &Manager{
		store:             opts.Store,
		dataDir:           dataDir,
		deviceID:          devID,
		kdfParams:         kdf,
		presetCred:        AutoCredential(presetSecret),
		customTransport:   opts.Transport,
		debounceDelay:       debounce,
		pollInterval:        poll,
		initialPollDelay:    initialPollDelay,
		startupProbeTimeout: probeTimeout,
		snapshotThreshold:   snapThresh,
		onRemoteApplied:     opts.OnRemoteApplied,
		onStatusChange:      opts.OnStatusChange,
		blobsDirty:          true,
		syncDir:             syncDir,
		transport:         tr,
		enabled:           enabled,
		wakeCh:            make(chan struct{}, 1),
		status: SyncStatus{
			Enabled:      enabled,
			Encrypted:    enabled,
			SyncDir:      syncDir,
			LocalDataDir: dataDir,
			DeviceID:     devID,
			State:        StateDisabled,
		},
	}

	if enabled {
		if vid, err := opts.Store.GetSyncMeta(context.Background(), db.SyncMetaVaultID); err == nil && vid != "" {
			m.status.VaultID = vid
		}
		if tsRaw, err := opts.Store.GetSyncMeta(context.Background(), db.SyncMetaLastSyncedAt); err == nil && tsRaw != "" {
			if ts, pErr := strconv.ParseInt(tsRaw, 10, 64); pErr == nil && ts > 0 {
				m.status.LastSyncedAt = ts
			}
		}
		if opts.DeferStartupProbe {
			// Avoid stalling desktop launch on slow cloud-drive mounts; probe asynchronously with a bounded timeout.
			m.status.State = StateIdle
			m.status.Locked = false
			probeCtx, probeCancel := context.WithCancel(context.Background())
			m.probeCancel = probeCancel
			m.workerWG.Add(1)
			go m.runDeferredStartupProbe(probeCtx, tr, m.presetCred)
		} else {
			m.probeStartupLockState(context.Background())
		}
		_ = opts.Store.EnableSyncCapture(context.Background(), devID)
	} else {
		m.lockStateResolved = true
		opts.Store.DisableSyncCapture()
	}
	opts.Store.SetOnLocalSyncWrite(m.notifyLocalWrite)
	return m, nil
}

func (m *Manager) markLockStateResolvedLocked() {
	m.lockStateResolved = true
	if m.probeCancel != nil {
		m.probeCancel()
		m.probeCancel = nil
	}
}

func (m *Manager) pairedUnlockedVaultID(ctx context.Context, syncDir string) (string, bool) {
	if m.store == nil || strings.TrimSpace(m.dataDir) == "" {
		return "", false
	}
	vid, err := m.store.GetSyncMeta(ctx, db.SyncMetaVaultID)
	if err != nil || strings.TrimSpace(vid) == "" {
		return "", false
	}
	lastDir, _ := m.store.GetSyncMeta(ctx, db.SyncMetaLastSyncDir)
	if strings.TrimSpace(lastDir) != "" && strings.TrimSpace(syncDir) != "" && !config.SameDataDirPath(lastDir, syncDir) {
		return "", false
	}
	vek, ok, kErr := LoadLocalVEK(m.dataDir, vid)
	for i := range vek {
		vek[i] = 0
	}
	if kErr != nil || !ok {
		return "", false
	}
	return vid, true
}

func (m *Manager) inspectVaultBounded(ctx context.Context, tr Transport, dataDir string, preset UnlockCredential) VaultInspection {
	timeout := m.startupProbeTimeout
	if timeout <= 0 {
		timeout = defaultStartupProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var (
		mu        sync.Mutex
		abandoned bool
	)
	ch := make(chan VaultInspection, 1)
	go func() {
		insp := inspectVault(probeCtx, tr, dataDir, preset)
		mu.Lock()
		drop := abandoned
		mu.Unlock()
		if drop {
			if insp.Keyring != nil {
				insp.Keyring.zeroize()
			}
			return
		}
		ch <- insp
	}()

	select {
	case insp := <-ch:
		if insp.State == VaultEmpty {
			m.mu.RLock()
			syncDir := m.syncDir
			m.mu.RUnlock()
			if vid, paired := m.pairedUnlockedVaultID(probeCtx, syncDir); paired {
				return VaultInspection{
					State:   VaultInvalid,
					VaultID: vid,
					Err:     errPairedSyncFolderMissingManifest,
				}
			}
		}
		return insp
	case <-probeCtx.Done():
		mu.Lock()
		abandoned = true
		mu.Unlock()
		select {
		case insp := <-ch:
			if insp.Keyring != nil {
				insp.Keyring.zeroize()
			}
		default:
		}
		return VaultInspection{
			State: VaultInvalid,
			Err:   fmt.Errorf("probe sync folder lock state timed out: %w", probeCtx.Err()),
		}
	}
}

func (m *Manager) applyStartupInspectionLocked(insp VaultInspection) bool {
	prevState := m.status.State
	prevLocked := m.status.Locked
	prevVault := m.status.VaultID
	prevErr := m.status.LastError
	m.lockStateResolved = true

	switch insp.State {
	case VaultUnlocked:
		if m.keyring != nil {
			m.keyring.zeroize()
		}
		m.keyring = insp.Keyring
		m.status.VaultID = insp.VaultID
		m.status.Locked = false
		m.status.LastError = ""
		m.status.State = StateIdle
	case VaultLocked:
		if insp.Keyring != nil {
			insp.Keyring.zeroize()
		}
		m.status.VaultID = insp.VaultID
		m.status.Locked = true
		m.status.LastError = ""
		m.status.State = StateLocked
	case VaultEmpty:
		if insp.Keyring != nil {
			insp.Keyring.zeroize()
		}
		if !m.presetCred.IsEmpty() {
			m.status.Locked = false
			m.status.State = StateIdle
		} else {
			m.status.Locked = true
			m.status.State = StateLocked
		}
	case VaultInvalid:
		if insp.Keyring != nil {
			insp.Keyring.zeroize()
		}
		if insp.VaultID != "" {
			m.status.VaultID = insp.VaultID
		}
		m.status.Locked = false
		m.status.State = StateError
		if insp.Err != nil {
			m.status.LastError = insp.Err.Error()
		}
	}
	return m.status.State != prevState || m.status.Locked != prevLocked || m.status.VaultID != prevVault || m.status.LastError != prevErr
}

func (m *Manager) probeStartupLockState(ctx context.Context) {
	insp := m.inspectVaultBounded(ctx, m.transport, m.dataDir, m.presetCred)
	m.applyStartupInspectionLocked(insp)
}

func (m *Manager) runDeferredStartupProbe(ctx context.Context, tr Transport, preset UnlockCredential) {
	defer m.workerWG.Done()
	insp := m.inspectVaultBounded(ctx, tr, m.dataDir, preset)
	if ctx.Err() != nil {
		if insp.Keyring != nil {
			insp.Keyring.zeroize()
		}
		return
	}
	m.syncMu.Lock()
	m.mu.Lock()
	if m.closed || !m.enabled || m.transport != tr || m.lockStateResolved || m.keyring != nil {
		if insp.Keyring != nil {
			insp.Keyring.zeroize()
		}
		m.mu.Unlock()
		m.syncMu.Unlock()
		return
	}
	changed := m.applyStartupInspectionLocked(insp)
	stSnap := m.status
	onStatus := m.onStatusChange
	m.mu.Unlock()
	m.syncMu.Unlock()
	if changed && onStatus != nil {
		onStatus(stSnap)
	}
}

// OpenForDataDir loads <dataDir>/sync.json (honoring MOTE_SYNC_DIR and MOTE_SYNC_PASSPHRASE)
// and constructs a Manager bound to store.
func OpenForDataDir(store *db.SQLStore, dataDir string, onRemoteApplied func(SyncReport)) (*Manager, error) {
	return OpenForDataDirWithOptions(store, dataDir, Options{
		OnRemoteApplied: onRemoteApplied,
	})
}

// OpenForDataDirWithOptions loads <dataDir>/sync.json (honoring MOTE_SYNC_DIR and MOTE_SYNC_PASSPHRASE)
// and merges the caller's optional timing/probe settings into the constructed Manager.
func OpenForDataDirWithOptions(store *db.SQLStore, dataDir string, opts Options) (*Manager, error) {
	syncCfg := config.LoadSyncConfig(dataDir)
	syncDir := ""
	if syncCfg.Enabled {
		syncDir = syncCfg.SyncDir
	}
	opts.Store = store
	opts.DataDir = dataDir
	opts.SyncDir = syncDir
	if opts.Passphrase == "" {
		opts.Passphrase = os.Getenv(config.EnvSyncPassphrase)
	}
	return New(opts)
}

// SetInitialPollDelay configures the optional delay before Start's first background pollTick fires.
// A non-positive duration restores the default immediate initial poll. Call before Start.
func (m *Manager) SetInitialPollDelay(d time.Duration) {
	if d < 0 {
		d = 0
	}
	m.mu.Lock()
	m.initialPollDelay = d
	m.mu.Unlock()
}

// StatusFromConfig builds a read-only SyncStatus snapshot from <dataDir>/sync.json when no
// live Manager is attached (e.g. deferred first-run UI or lightweight server/UI tests).
func StatusFromConfig(dataDir string) SyncStatus {
	cfg := config.LoadSyncConfig(dataDir)
	devID, _ := config.LoadOrCreateDeviceID()
	cleanDataDir := config.NormalizeDataDirPath(dataDir)
	st := SyncStatus{
		Enabled:      cfg.Enabled,
		Encrypted:    cfg.Enabled,
		SyncDir:      cfg.SyncDir,
		LocalDataDir: cleanDataDir,
		DeviceID:     devID,
		State:        StateDisabled,
	}
	if !cfg.Enabled || cfg.SyncDir == "" {
		return st
	}
	insp := InspectSyncFolder(cleanDataDir, cfg.SyncDir)
	st.VaultID = insp.VaultID
	if st.VaultID != "" {
		st.PendingRecoveryKey = LoadPendingRecoveryKey(cleanDataDir, st.VaultID)
	}
	switch insp.State {
	case VaultUnlocked:
		st.Locked = false
		st.State = StateIdle
	case VaultInvalid:
		st.Locked = false
		st.State = StateError
		if insp.Err != nil {
			st.LastError = insp.Err.Error()
		}
	default:
		st.Locked = true
		st.State = StateLocked
	}
	return st
}

// ConfigureDiskSyncWithCredential initializes or unlocks an encrypted sync folder on disk and
// persists <dataDir>/sync.json + <dataDir>/keys/<vault_id>.key when no live Manager is attached.
func ConfigureDiskSyncWithCredential(ctx context.Context, dataDir, rawSyncDir string, cred UnlockCredential, kdfOverride *Argon2Params) (savedDir, recoveryKey string, err error) {
	validDir, err := config.ValidateSyncDirCandidate(dataDir, rawSyncDir)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(validDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create sync folder: %w", err)
	}
	kdf := DefaultArgon2Params
	if kdfOverride != nil {
		if err := validateArgon2Params(*kdfOverride); err != nil {
			return "", "", err
		}
		kdf = *kdfOverride
	}
	tr := NewLocalDirTransport(validDir)
	_, kr, recKey, err := prepareVaultSession(ctx, tr, dataDir, cred, AutoCredential(os.Getenv(config.EnvSyncPassphrase)), kdf)
	if kr != nil {
		kr.zeroize()
	}
	if err != nil {
		return "", "", err
	}
	saved, err := config.SaveSyncConfig(dataDir, config.SyncConfig{
		SyncDir: validDir,
		Enabled: true,
	})
	if err != nil {
		return "", "", err
	}
	return saved.SyncDir, recKey, nil
}

// UnlockDiskSyncWithCredential unlocks the configured sync folder on disk when no live Manager is attached.
func UnlockDiskSyncWithCredential(ctx context.Context, dataDir string, cred UnlockCredential) error {
	cfg := config.LoadSyncConfig(dataDir)
	if !cfg.Enabled || cfg.SyncDir == "" {
		return fmt.Errorf("sync folder is not configured")
	}
	tr := NewLocalDirTransport(cfg.SyncDir)
	raw, err := tr.ReadManifest(ctx)
	if err != nil {
		return fmt.Errorf("read manifest.json: %w", err)
	}
	manifest, err := parseAndValidateManifest(raw)
	if err != nil {
		return err
	}
	kr, err := unwrapManifest(manifest, cred)
	if err != nil {
		return err
	}
	defer kr.zeroize()
	return SaveLocalVEK(dataDir, manifest.VaultID, kr.vek)
}

// LockDiskSync removes the local cached VEK for the configured sync folder when no live Manager is attached.
func LockDiskSync(dataDir string) error {
	cfg := config.LoadSyncConfig(dataDir)
	if !cfg.Enabled || cfg.SyncDir == "" {
		return nil
	}
	insp := InspectSyncFolder(dataDir, cfg.SyncDir)
	if insp.VaultID == "" {
		return nil
	}
	return DeleteLocalVEK(dataDir, insp.VaultID)
}

// AcknowledgeDiskRecoveryKey clears the locally staged pending recovery key when no live Manager is attached.
func AcknowledgeDiskRecoveryKey(dataDir string) error {
	cfg := config.LoadSyncConfig(dataDir)
	if !cfg.Enabled || cfg.SyncDir == "" {
		return nil
	}
	insp := InspectSyncFolder(dataDir, cfg.SyncDir)
	if insp.VaultID == "" {
		return nil
	}
	return DeletePendingRecoveryKey(dataDir, insp.VaultID)
}

// ChangeDiskSyncPassphrase rotates the sync passphrase in manifest.json in O(1) when no live Manager is attached.
func ChangeDiskSyncPassphrase(ctx context.Context, dataDir, newPassphrase string, rotateRecovery bool, kdfOverride *Argon2Params) (string, error) {
	cfg := config.LoadSyncConfig(dataDir)
	if !cfg.Enabled || cfg.SyncDir == "" {
		return "", fmt.Errorf("sync folder is not configured")
	}
	kdf := DefaultArgon2Params
	if kdfOverride != nil {
		if err := validateArgon2Params(*kdfOverride); err != nil {
			return "", err
		}
		kdf = *kdfOverride
	}
	tr := NewLocalDirTransport(cfg.SyncDir)
	insp := inspectVault(ctx, tr, dataDir, UnlockCredential{})
	if insp.Keyring != nil {
		defer insp.Keyring.zeroize()
	}
	if insp.State == VaultInvalid {
		return "", insp.Err
	}
	if insp.State != VaultUnlocked || insp.Manifest == nil || insp.Keyring == nil {
		return "", ErrSyncLocked
	}
	updated, newRecKey, err := rewrapManifestPassphrase(insp.Manifest, insp.Keyring.vek, newPassphrase, rotateRecovery, kdf)
	if err != nil {
		return "", err
	}
	encoded, err := encodeManifestBytes(updated)
	if err != nil {
		return "", err
	}
	if err := tr.WriteManifest(ctx, encoded); err != nil {
		return "", fmt.Errorf("write manifest.json: %w", err)
	}
	if newRecKey != "" {
		_ = SavePendingRecoveryKey(dataDir, updated.VaultID, newRecKey)
	}
	return newRecKey, nil
}

// prepareVaultSession reads & unlocks an existing encrypted manifest or initializes a brand-new
// encrypted manifest in tr, persisting the unwrapped VEK (and pending recovery key for new vaults).
func prepareVaultSession(ctx context.Context, tr Transport, dataDir string, cred, preset UnlockCredential, kdf Argon2Params) (manifest *Manifest, kr *vaultKeyring, recoveryKey string, err error) {
	if err := tr.EnsureLayout(ctx); err != nil {
		return nil, nil, "", err
	}

	// If an explicit credential was provided and a manifest exists, validate it explicitly BEFORE falling back to cached VEK.
	insp := inspectVault(ctx, tr, dataDir, UnlockCredential{})
	switch insp.State {
	case VaultInvalid:
		return nil, nil, "", insp.Err
	case VaultUnlocked, VaultLocked:
		manifest = insp.Manifest
		if !cred.IsEmpty() {
			if insp.Keyring != nil {
				insp.Keyring.zeroize()
			}
			kr, err = unwrapManifest(manifest, cred)
			if err != nil {
				return nil, nil, "", err
			}
			if err := SaveLocalVEK(dataDir, manifest.VaultID, kr.vek); err != nil {
				kr.zeroize()
				return nil, nil, "", err
			}
			return manifest, kr, "", nil
		}
		if insp.State == VaultUnlocked && insp.Keyring != nil {
			return manifest, insp.Keyring, "", nil
		}
		if !preset.IsEmpty() {
			kr, err = unwrapManifest(manifest, preset)
			if err != nil {
				return nil, nil, "", err
			}
			if err := SaveLocalVEK(dataDir, manifest.VaultID, kr.vek); err != nil {
				kr.zeroize()
				return nil, nil, "", err
			}
			return manifest, kr, "", nil
		}
		return manifest, nil, "", ErrSyncLocked
	case VaultEmpty:
		passCred := cred
		if passCred.IsEmpty() {
			passCred = preset
		}
		if passCred.EffectiveKind() == CredentialRecovery && !passCred.IsEmpty() {
			return nil, nil, "", fmt.Errorf("cannot initialize a new sync folder with a recovery key; provide a passphrase")
		}
		if err := validatePassphrase(passCred.Secret); err != nil {
			return nil, nil, "", err
		}
		vek, gErr := generateVEK()
		if gErr != nil {
			return nil, nil, "", gErr
		}
		vaultID := model.NewUUIDv7()
		manifest, recoveryKey, err = createEncryptedManifest(vaultID, vek, passCred.Secret, kdf)
		if err != nil {
			return nil, nil, "", err
		}
		kr, err = newVaultKeyring(vek, vaultID)
		if err != nil {
			return nil, nil, "", err
		}
		encoded, err := encodeManifestBytes(manifest)
		if err != nil {
			kr.zeroize()
			return nil, nil, "", err
		}
		if err := tr.WriteManifest(ctx, encoded); err != nil {
			kr.zeroize()
			return nil, nil, "", fmt.Errorf("write manifest.json: %w", err)
		}
		if err := SaveLocalVEK(dataDir, vaultID, vek); err != nil {
			kr.zeroize()
			return nil, nil, "", err
		}
		_ = SavePendingRecoveryKey(dataDir, vaultID, recoveryKey)
		return manifest, kr, recoveryKey, nil
	default:
		return nil, nil, "", fmt.Errorf("unexpected vault inspection state")
	}
}

// Start launches the background sync loop (debounced local push + periodic remote pull/unlock probe).
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	if m.started || m.closed {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.stopCh = make(chan struct{})
	stopCh := m.stopCh
	m.mu.Unlock()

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
	probeCancel := m.probeCancel
	m.probeCancel = nil
	stopCh := m.stopCh
	wasStarted := m.started
	enabled := m.enabled
	m.mu.Unlock()

	m.store.SetOnLocalSyncWrite(nil)
	if probeCancel != nil {
		probeCancel()
	}
	if wasStarted && stopCh != nil {
		close(stopCh)
	}
	m.workerWG.Wait()
	if enabled {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = m.FlushOutbox(flushCtx)
	}
	m.syncMu.Lock()
	m.invalidateAllCachesLocked()
	m.mu.Lock()
	if m.keyring != nil {
		m.keyring.zeroize()
		m.keyring = nil
	}
	m.mu.Unlock()
	m.syncMu.Unlock()
}

// Status returns a thread-safe snapshot of the current Sync Folder status.
func (m *Manager) Status() SyncStatus {
	m.mu.RLock()
	st := m.status
	m.mu.RUnlock()
	if st.Enabled {
		if m.store != nil {
			if n, err := m.store.CountSyncOutbox(context.Background()); err == nil {
				st.PendingOps = n
			}
		}
		if st.VaultID != "" {
			st.PendingRecoveryKey = LoadPendingRecoveryKey(m.dataDir, st.VaultID)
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

// Locked reports whether the configured Sync Folder is currently awaiting unlock on this machine.
func (m *Manager) Locked() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enabled && m.status.Locked
}

// SyncDir returns the active Sync Folder path (empty when local-only).
func (m *Manager) SyncDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.syncDir
}

// AcknowledgeRecoveryKey removes the locally staged pending recovery key after the user confirms saving it.
func (m *Manager) AcknowledgeRecoveryKey() error {
	m.mu.RLock()
	vaultID := m.status.VaultID
	m.mu.RUnlock()
	if vaultID == "" {
		return nil
	}
	if err := DeletePendingRecoveryKey(m.dataDir, vaultID); err != nil {
		return err
	}
	m.emitStatus()
	return nil
}

// Reconfigure live-switches or disables the Sync Folder using the cached local key or preset passphrase.
func (m *Manager) Reconfigure(ctx context.Context, rawSyncDir string) (*SyncReport, error) {
	return m.ReconfigureWithCredential(ctx, rawSyncDir, UnlockCredential{})
}

// ReconfigureWithCredential live-switches or initializes an encrypted Sync Folder using cred.
// Validates the target folder and credentials BEFORE persisting <data_dir>/sync.json.
func (m *Manager) ReconfigureWithCredential(ctx context.Context, rawSyncDir string, cred UnlockCredential) (*SyncReport, error) {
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

	tr := Transport(NewLocalDirTransport(validDir))
	if m.customTransport != nil {
		tr = m.customTransport
	}

	m.mu.RLock()
	preset := m.presetCred
	m.mu.RUnlock()

	manifest, kr, recKey, err := prepareVaultSession(ctx, tr, m.dataDir, cred, preset, m.kdfParams)
	if err != nil {
		return nil, err
	}

	saved, err := config.SaveSyncConfig(m.dataDir, config.SyncConfig{
		SyncDir: validDir,
		Enabled: true,
	})
	if err != nil {
		kr.zeroize()
		return nil, err
	}

	m.syncMu.Lock()
	m.invalidateAllCachesLocked()
	m.mu.Lock()
	prevDir := m.syncDir
	if prevDir == "" {
		if lastDir, _ := m.store.GetSyncMeta(ctx, db.SyncMetaLastSyncDir); lastDir != "" {
			prevDir = lastDir
		}
	}
	changedDir := prevDir != "" && !config.SameDataDirPath(prevDir, saved.SyncDir)
	if m.keyring != nil {
		m.keyring.zeroize()
	}
	m.syncDir = saved.SyncDir
	m.transport = tr
	m.enabled = true
	m.keyring = kr
	m.markLockStateResolvedLocked()
	m.status.Enabled = true
	m.status.Encrypted = true
	m.status.Locked = false
	m.status.SyncDir = saved.SyncDir
	m.status.VaultID = manifest.VaultID
	m.status.LastError = ""
	m.status.State = StateIdle
	m.mu.Unlock()

	metaBatch := map[db.SyncMetaKey]string{
		db.SyncMetaLastSyncDir: saved.SyncDir,
	}
	if changedDir {
		_ = m.store.ResetSyncBookkeeping(ctx)
		metaBatch[db.SyncMetaForceSeedAll] = "1"
	}
	_ = m.store.SetSyncMetaBatch(ctx, metaBatch)
	_ = m.store.EnableSyncCapture(ctx, m.deviceID)
	m.syncMu.Unlock()

	m.emitStatus()
	rep, syncErr := m.SyncNow(ctx)
	if recKey != "" {
		if rep == nil {
			rep = &SyncReport{
				VaultID:  manifest.VaultID,
				DeviceID: m.deviceID,
				SyncDir:  saved.SyncDir,
			}
		}
		rep.RecoveryKey = recKey
	}
	return rep, syncErr
}

// Unlock unwraps the active sync vault's VEK using a passphrase or recovery key, caches it locally,
// and immediately runs a full synchronization pass to flush queued local edits and pull remote changes.
func (m *Manager) Unlock(ctx context.Context, cred UnlockCredential) (*SyncReport, error) {
	m.syncMu.Lock()
	m.mu.RLock()
	enabled := m.enabled
	tr := m.transport
	m.mu.RUnlock()
	if !enabled || tr == nil {
		m.syncMu.Unlock()
		return nil, fmt.Errorf("sync folder is not configured")
	}

	raw, err := tr.ReadManifest(ctx)
	if err != nil {
		m.syncMu.Unlock()
		return nil, fmt.Errorf("read manifest.json: %w", err)
	}
	manifest, err := parseAndValidateManifest(raw)
	if err != nil {
		m.syncMu.Unlock()
		return nil, err
	}
	kr, err := unwrapManifest(manifest, cred)
	if err != nil {
		m.syncMu.Unlock()
		return nil, err
	}
	if err := SaveLocalVEK(m.dataDir, manifest.VaultID, kr.vek); err != nil {
		kr.zeroize()
		m.syncMu.Unlock()
		return nil, err
	}

	m.invalidateManifestCacheLocked()
	m.invalidateBlobCacheLocked()
	m.mu.Lock()
	if m.keyring != nil {
		m.keyring.zeroize()
	}
	m.keyring = kr
	m.markLockStateResolvedLocked()
	m.status.VaultID = manifest.VaultID
	m.status.Locked = false
	m.status.LastError = ""
	m.status.State = StateIdle
	m.mu.Unlock()
	m.syncMu.Unlock()

	m.emitStatus()
	return m.SyncNow(ctx)
}

// Lock clears the cached local VEK from memory and <data_dir>/keys/ and transitions the Manager
// into StateLocked. Local SQLite editing and sync_outbox capture remain active while Push/Pull pause.
func (m *Manager) Lock(ctx context.Context) error {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	m.mu.RLock()
	enabled := m.enabled
	vaultID := m.status.VaultID
	tr := m.transport
	m.mu.RUnlock()

	if !enabled {
		return nil
	}
	if vaultID == "" && tr != nil {
		if raw, err := tr.ReadManifest(ctx); err == nil {
			if manifest, pErr := parseAndValidateManifest(raw); pErr == nil {
				vaultID = manifest.VaultID
			}
		}
	}
	if vaultID != "" {
		if err := DeleteLocalVEK(m.dataDir, vaultID); err != nil {
			return err
		}
	}

	m.invalidateAllCachesLocked()
	m.mu.Lock()
	if m.keyring != nil {
		m.keyring.zeroize()
		m.keyring = nil
	}
	m.presetCred = UnlockCredential{}
	m.markLockStateResolvedLocked()
	m.status.Locked = true
	m.status.LastError = ""
	m.status.State = StateLocked
	m.mu.Unlock()

	m.emitStatus()
	return nil
}

// ChangePassphrase re-wraps the existing VEK inside manifest.json in O(1) without re-encrypting
// any historical OpLog chunks, snapshots, or blobs. Optionally rotates the Recovery Key slot as well.
func (m *Manager) ChangePassphrase(ctx context.Context, newPassphrase string, rotateRecovery bool) (string, error) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	m.mu.RLock()
	enabled := m.enabled
	tr := m.transport
	m.mu.RUnlock()
	if !enabled || tr == nil {
		return "", fmt.Errorf("sync folder is not configured")
	}

	m.invalidateManifestCacheLocked()
	manifest, kr, err := m.ensureActiveKeyringLocked(ctx, tr)
	if err != nil {
		return "", err
	}

	updated, newRecKey, err := rewrapManifestPassphrase(manifest, kr.vek, newPassphrase, rotateRecovery, m.kdfParams)
	if err != nil {
		return "", err
	}
	encoded, err := encodeManifestBytes(updated)
	if err != nil {
		return "", err
	}
	if err := tr.WriteManifest(ctx, encoded); err != nil {
		return "", fmt.Errorf("write manifest.json: %w", err)
	}
	m.invalidateManifestCacheLocked()
	if newRecKey != "" {
		_ = SavePendingRecoveryKey(m.dataDir, updated.VaultID, newRecKey)
		m.emitStatus()
	}
	return newRecKey, nil
}

// Disconnect disables folder synchronization and returns Mote to local-only mode (~/.mote)
// without deleting any local notes or any encrypted files already written to the Sync Folder.
func (m *Manager) Disconnect(ctx context.Context) error {
	if _, err := config.SaveSyncConfig(m.dataDir, config.SyncConfig{
		SyncDir: "",
		Enabled: false,
	}); err != nil {
		return err
	}

	m.syncMu.Lock()
	m.invalidateAllCachesLocked()
	m.store.DisableSyncCapture()
	_ = m.store.SetSyncMeta(ctx, db.SyncMetaDisconnectedAt, strconv.FormatInt(time.Now().UnixMilli(), 10))
	m.mu.Lock()
	m.syncDir = ""
	m.transport = nil
	m.enabled = false
	m.markLockStateResolvedLocked()
	if m.keyring != nil {
		m.keyring.zeroize()
		m.keyring = nil
	}
	m.status.Enabled = false
	m.status.Encrypted = false
	m.status.Locked = false
	m.status.SyncDir = ""
	m.status.VaultID = ""
	m.status.PendingRecoveryKey = ""
	m.status.LastError = ""
	m.status.PendingOps = 0
	m.status.State = StateDisabled
	m.mu.Unlock()
	m.syncMu.Unlock()

	m.emitStatus()
	return nil
}

func (m *Manager) invalidateManifestCacheLocked() {
	m.cachedManifestTr = nil
	m.cachedManifestStat = manifestStat{}
	m.cachedManifest = nil
}

func (m *Manager) invalidateBlobCacheLocked() {
	m.syncedBlobs = nil
	m.syncedBlobsVerifiedAt = time.Time{}
	m.syncedBlobsVaultID = ""
	m.blobsDirty = true
	m.cachedBlobDirTr = nil
	m.cachedBlobDirStat = blobDirStat{}
	m.cachedBlobDirKnown = false
}

// InvalidateBlobCache clears the in-memory verified-blob cache so the next sync pass
// re-verifies all local and remote blobs immediately.
func (m *Manager) InvalidateBlobCache() {
	m.syncMu.Lock()
	m.invalidateBlobCacheLocked()
	m.syncMu.Unlock()
}

func (m *Manager) invalidateAllCachesLocked() {
	m.layoutEnsuredFor = ""
	m.invalidateManifestCacheLocked()
	m.invalidateBlobCacheLocked()
	m.blobsPendingSync = false
	m.persistedVaultID = ""
	m.persistedSyncDir = ""
	m.persistedLastSyncedAt = 0
	m.metaCacheLoaded = false
}

func (m *Manager) cleanupDeletedBlobsLocked(ctx context.Context, shas []string) {
	if len(shas) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(shas))
	for _, raw := range shas {
		sha := strings.ToLower(strings.TrimSpace(raw))
		if sha == "" {
			continue
		}
		if _, dup := seen[sha]; dup {
			continue
		}
		seen[sha] = struct{}{}
		if b, err := m.store.GetBlob(ctx, sha); err == nil && b != nil {
			// A newer upsert resurrected this blob row; keep the local CAS file.
			continue
		}
		if m.syncedBlobs != nil {
			delete(m.syncedBlobs, sha)
		}
		if m.dataDir != "" {
			if lPath, ok := localBlobPath(m.dataDir, sha); ok {
				_ = os.Remove(lPath)
			}
		}
	}
}

func (m *Manager) recordErrorLocked(err error) {
	if err == nil {
		return
	}
	m.layoutEnsuredFor = ""
	m.invalidateManifestCacheLocked()
	m.recordError(err)
}

func (m *Manager) ensureMetaCacheLocked(ctx context.Context) {
	if m.metaCacheLoaded {
		return
	}
	if v, err := m.store.GetSyncMeta(ctx, db.SyncMetaVaultID); err == nil {
		m.persistedVaultID = v
	}
	if d, err := m.store.GetSyncMeta(ctx, db.SyncMetaLastSyncDir); err == nil {
		m.persistedSyncDir = d
	}
	if tsRaw, err := m.store.GetSyncMeta(ctx, db.SyncMetaLastSyncedAt); err == nil && tsRaw != "" {
		if ts, pErr := strconv.ParseInt(tsRaw, 10, 64); pErr == nil && ts > 0 {
			m.persistedLastSyncedAt = ts
		}
	}
	m.metaCacheLoaded = true
}

func (m *Manager) syncBlobsLocked(ctx context.Context, tr Transport, vaultID string, kr *vaultKeyring, pushOnly, isBackgroundPoll bool, onTransfer func()) (pushed, pulled, malformed int, err error) {
	now := time.Now()
	curLocalEpoch := m.localSyncWriteEpoch.Load()
	sameVault := m.syncedBlobs != nil && m.syncedBlobsVaultID == vaultID

	var (
		curDirStat   blobDirStat
		hasDirStat   bool
		dirUnchanged = true
	)
	if statter, ok := tr.(blobDirStatter); ok {
		if st, sErr := statter.statBlobDir(); sErr == nil {
			curDirStat = st
			hasDirStat = true
			dirUnchanged = m.cachedBlobDirKnown && m.cachedBlobDirTr == tr && m.cachedBlobDirStat == st
		} else {
			dirUnchanged = false
		}
	}

	reverifyDue := !pushOnly && sameVault && now.Sub(m.syncedBlobsVerifiedAt) >= blobCacheReverifyInterval
	if isBackgroundPoll && !pushOnly && sameVault && !reverifyDue &&
		!m.blobsPendingSync && !m.blobsDirty &&
		curLocalEpoch == m.blobSyncLastLocalEpoch && dirUnchanged {
		return 0, 0, 0, nil
	}

	if !sameVault {
		m.syncedBlobs = make(map[string]struct{})
		m.syncedBlobsVaultID = vaultID
		m.syncedBlobsVerifiedAt = now
	} else if reverifyDue {
		clear(m.syncedBlobs)
		m.syncedBlobsVerifiedAt = now
	}
	var missing int
	pushed, pulled, malformed, missing, err = syncBlobsWithCache(ctx, m.store, m.dataDir, tr, vaultID, kr, blobSyncOptions{
		verified:   m.syncedBlobs,
		pushOnly:   pushOnly,
		onTransfer: onTransfer,
	})
	if err != nil {
		m.blobsPendingSync = true
		if !isTransientCloudIOError(err) && !errors.Is(err, context.Canceled) {
			m.invalidateBlobCacheLocked()
		}
	} else if malformed > 0 || (!pushOnly && missing > 0) {
		m.blobsPendingSync = true
	} else {
		m.blobsPendingSync = false
		if !pushOnly {
			m.blobsDirty = false
			m.blobSyncLastLocalEpoch = curLocalEpoch
			if pushed > 0 {
				if statter, ok := tr.(blobDirStatter); ok {
					if st, sErr := statter.statBlobDir(); sErr == nil {
						curDirStat = st
						hasDirStat = true
					}
				}
			}
			if hasDirStat {
				m.cachedBlobDirTr = tr
				m.cachedBlobDirStat = curDirStat
				m.cachedBlobDirKnown = true
			}
		}
	}
	return pushed, pulled, malformed, err
}

// chunkListingCache caches ops/ device and chunk filename listings across pull, push,
// and snapshot compaction within a single synchronization pass so remote directories
// are listed at most once per pass.
type chunkListingCache struct {
	tr           Transport
	devicesKnown bool
	devices      []string
	chunksByDev  map[string][]string
}

func newChunkListingCache(tr Transport) *chunkListingCache {
	return &chunkListingCache{
		tr:          tr,
		chunksByDev: make(map[string][]string),
	}
}

func (c *chunkListingCache) listDevices(ctx context.Context) ([]string, error) {
	if c.devicesKnown {
		return c.devices, nil
	}
	devs, err := c.tr.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	c.devices = devs
	c.devicesKnown = true
	return c.devices, nil
}

func (c *chunkListingCache) listDeviceChunks(ctx context.Context, deviceID string) ([]string, error) {
	if files, ok := c.chunksByDev[deviceID]; ok {
		return files, nil
	}
	files, err := c.tr.ListDeviceChunks(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	c.chunksByDev[deviceID] = files
	return files, nil
}

func (c *chunkListingCache) recordWrittenChunk(deviceID, fileName string) {
	if c == nil {
		return
	}
	found := false
	if c.devicesKnown {
		for _, d := range c.devices {
			if d == deviceID {
				found = true
				break
			}
		}
		if !found {
			c.devices = append(c.devices, deviceID)
		}
	}
	if files, ok := c.chunksByDev[deviceID]; ok {
		c.chunksByDev[deviceID] = append(files, fileName)
	} else if c.devicesKnown && !found {
		c.chunksByDev[deviceID] = []string{fileName}
	}
}

// ensureActiveKeyringLocked validates manifest.json (or initializes it if presetCred is set)
// and guarantees m.keyring is ready for encrypted Push/Pull. Returns ErrSyncLocked if locked.
func (m *Manager) ensureActiveKeyringLocked(ctx context.Context, tr Transport) (*Manifest, *vaultKeyring, error) {
	m.mu.RLock()
	curKR := m.keyring
	preset := m.presetCred
	syncDir := m.syncDir
	m.mu.RUnlock()

	lt, isLocal := tr.(*LocalDirTransport)

	ensureLayoutOnce := func() error {
		if !isLocal || m.layoutEnsuredFor != lt.root {
			if err := tr.EnsureLayout(ctx); err != nil {
				return err
			}
			if isLocal {
				m.layoutEnsuredFor = lt.root
			}
		}
		return nil
	}

	// Stat-only fast path for LocalDirTransport: skip 3x os.MkdirAll + ReadFile + json.Unmarshal
	// when manifest.json ModTime+Size and ensured layout root have not changed.
	if isLocal && curKR != nil && m.cachedManifest != nil && m.cachedManifestTr == tr && m.layoutEnsuredFor == lt.root {
		st, sErr := lt.statManifest()
		if sErr == nil && st == m.cachedManifestStat &&
			curKR.vaultID == m.cachedManifest.VaultID &&
			curKR.KeyCommitment() == m.cachedManifest.Encryption.KeyCommitment {
			return m.cachedManifest, curKR, nil
		}
		m.invalidateManifestCacheLocked()
		if sErr != nil {
			m.layoutEnsuredFor = ""
		}
	}

	// Fast path: manifest exists and matches our in-memory keyring commitment.
	if curKR != nil {
		if isLocal {
			if raw, st, rErr := lt.readManifestWithStat(); rErr == nil {
				manifest, pErr := parseAndValidateManifest(raw)
				if pErr != nil {
					m.invalidateManifestCacheLocked()
					return nil, nil, pErr
				}
				if curKR.vaultID == manifest.VaultID && curKR.KeyCommitment() == manifest.Encryption.KeyCommitment {
					if err := ensureLayoutOnce(); err != nil {
						return nil, nil, err
					}
					m.cachedManifestTr = tr
					m.cachedManifestStat = st
					m.cachedManifest = manifest
					return manifest, curKR, nil
				}
			}
		} else if raw, rErr := tr.ReadManifest(ctx); rErr == nil {
			manifest, pErr := parseAndValidateManifest(raw)
			if pErr != nil {
				return nil, nil, pErr
			}
			if curKR.vaultID == manifest.VaultID && curKR.KeyCommitment() == manifest.Encryption.KeyCommitment {
				if err := ensureLayoutOnce(); err != nil {
					return nil, nil, err
				}
				return manifest, curKR, nil
			}
		}
	}

	m.invalidateManifestCacheLocked()
	insp := inspectVault(ctx, tr, m.dataDir, preset)
	switch insp.State {
	case VaultInvalid:
		return nil, nil, insp.Err
	case VaultUnlocked:
		if err := ensureLayoutOnce(); err != nil {
			if insp.Keyring != nil {
				insp.Keyring.zeroize()
			}
			return nil, nil, err
		}
		m.mu.Lock()
		if m.keyring != nil {
			m.keyring.zeroize()
		}
		m.keyring = insp.Keyring
		m.markLockStateResolvedLocked()
		m.status.VaultID = insp.VaultID
		m.status.Locked = false
		m.mu.Unlock()
		if isLocal {
			if st, sErr := lt.statManifest(); sErr == nil {
				m.cachedManifestTr = tr
				m.cachedManifestStat = st
				m.cachedManifest = insp.Manifest
			}
		}
		return insp.Manifest, insp.Keyring, nil
	case VaultEmpty:
		if _, paired := m.pairedUnlockedVaultID(ctx, syncDir); paired {
			return nil, nil, errPairedSyncFolderMissingManifest
		}
		if preset.IsEmpty() {
			return nil, nil, ErrSyncLocked
		}
		manifest, kr, _, pErr := prepareVaultSession(ctx, tr, m.dataDir, UnlockCredential{}, preset, m.kdfParams)
		if pErr != nil {
			return nil, nil, pErr
		}
		if isLocal {
			m.layoutEnsuredFor = lt.root
		}
		m.mu.Lock()
		if m.keyring != nil {
			m.keyring.zeroize()
		}
		m.keyring = kr
		m.markLockStateResolvedLocked()
		m.status.VaultID = manifest.VaultID
		m.status.Locked = false
		m.mu.Unlock()
		if isLocal {
			if st, sErr := lt.statManifest(); sErr == nil {
				m.cachedManifestTr = tr
				m.cachedManifestStat = st
				m.cachedManifest = manifest
			}
		}
		return manifest, kr, nil
	case VaultLocked:
		m.setLockedState(insp.VaultID)
		return insp.Manifest, nil, ErrSyncLocked
	default:
		return nil, nil, ErrSyncLocked
	}
}

// FlushOutbox encrypts and pushes any pending local sync_outbox entries (and missing local blobs)
// without running a full remote pull. Returns immediately in O(1) when sync_outbox is empty.
func (m *Manager) FlushOutbox(ctx context.Context) (*SyncReport, error) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	m.mu.RLock()
	enabled := m.enabled
	syncDir := m.syncDir
	tr := m.transport
	m.mu.RUnlock()
	if !enabled || tr == nil {
		return &SyncReport{}, nil
	}

	pending, err := m.store.CountSyncOutbox(ctx)
	if err != nil {
		return nil, err
	}
	if pending == 0 && !m.blobsPendingSync {
		return &SyncReport{}, nil
	}

	manifest, kr, err := m.ensureActiveKeyringLocked(ctx, tr)
	if err != nil {
		if errors.Is(err, ErrSyncLocked) {
			vid := ""
			if manifest != nil {
				vid = manifest.VaultID
			}
			m.setLockedState(vid)
			return nil, ErrSyncLocked
		}
		m.recordErrorLocked(err)
		return nil, err
	}

	rep := &SyncReport{
		VaultID:  manifest.VaultID,
		DeviceID: m.deviceID,
		SyncDir:  syncDir,
	}
	listings := newChunkListingCache(tr)
	if err := m.pushOutboxLocked(ctx, tr, manifest.VaultID, kr, rep, listings, nil); err != nil {
		m.recordErrorLocked(err)
		return rep, err
	}
	pushedBlobs, _, malformedBlobs, err := m.syncBlobsLocked(ctx, tr, manifest.VaultID, kr, true, false, nil)
	rep.SkippedMalformed += malformedBlobs
	if err != nil {
		m.recordErrorLocked(err)
		return rep, err
	}
	rep.BlobsPushed = pushedBlobs
	return rep, nil
}

// flushLocalDebounce handles the 1.5s local-write debounce timer by pushing queued local outbox ops
// and newly uploaded local blobs without forcing a full remote snapshot/device rescan. Falls back
// to a full sync pass when vault initialization, offline reconciliation, or baseline seeding is pending.
func (m *Manager) flushLocalDebounce(ctx context.Context) {
	remoteNotesApplied := m.flushLocalDebounceLocked(ctx)
	if remoteNotesApplied {
		m.invokeOnRemoteNotesApplied(ctx)
	}
}

func (m *Manager) flushLocalDebounceLocked(ctx context.Context) bool {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	m.mu.RLock()
	enabled := m.enabled
	syncDir := m.syncDir
	tr := m.transport
	m.mu.RUnlock()
	if !enabled || tr == nil {
		return false
	}

	pending, err := m.store.CountSyncOutbox(ctx)
	if err != nil || (pending == 0 && !m.blobsPendingSync) {
		return false
	}

	m.ensureMetaCacheLocked(ctx)
	if m.persistedVaultID == "" {
		_, applied, sErr := m.syncPassLocked(ctx, true)
		return sErr == nil && applied
	}

	manifest, kr, err := m.ensureActiveKeyringLocked(ctx, tr)
	if err != nil {
		if errors.Is(err, ErrSyncLocked) {
			vid := ""
			if manifest != nil {
				vid = manifest.VaultID
			}
			m.setLockedState(vid)
			return false
		}
		m.recordErrorLocked(err)
		return false
	}

	if m.persistedVaultID != manifest.VaultID || (syncDir != "" && m.persistedSyncDir != syncDir) {
		_, applied, sErr := m.syncPassLocked(ctx, true)
		return sErr == nil && applied
	}
	if discRaw, _ := m.store.GetSyncMeta(ctx, db.SyncMetaDisconnectedAt); discRaw != "" {
		_, applied, sErr := m.syncPassLocked(ctx, true)
		return sErr == nil && applied
	}
	if forceAll, _ := m.store.GetSyncMeta(ctx, db.SyncMetaForceSeedAll); forceAll == "1" {
		_, applied, sErr := m.syncPassLocked(ctx, true)
		return sErr == nil && applied
	}
	if seeded, _ := m.store.GetSyncMeta(ctx, db.SyncMetaBaselineSeeded); seeded != "1" {
		_, applied, sErr := m.syncPassLocked(ctx, true)
		return sErr == nil && applied
	}

	syncingEmitted := false
	enterSyncing := func() {
		if !syncingEmitted {
			syncingEmitted = true
			m.setState(StateSyncing, "")
		}
	}

	rep := &SyncReport{
		VaultID:  manifest.VaultID,
		DeviceID: m.deviceID,
		SyncDir:  syncDir,
	}
	listings := newChunkListingCache(tr)
	if err := m.pushOutboxLocked(ctx, tr, manifest.VaultID, kr, rep, listings, enterSyncing); err != nil {
		m.recordErrorLocked(err)
		return false
	}
	if m.blobsPendingSync || m.blobsDirty || m.syncedBlobs == nil || m.syncedBlobsVaultID != manifest.VaultID {
		pushedBlobs, _, malformedBlobs, err := m.syncBlobsLocked(ctx, tr, manifest.VaultID, kr, true, true, enterSyncing)
		rep.SkippedMalformed += malformedBlobs
		if err != nil {
			m.recordErrorLocked(err)
			return false
		}
		rep.BlobsPushed = pushedBlobs
	}

	hadWork := rep.PushedOps > 0 || rep.PushedChunks > 0 || rep.BlobsPushed > 0
	remPending, _ := m.store.CountSyncOutbox(ctx)
	nowMs := time.Now().UnixMilli()
	if hadWork {
		if err := m.store.SetSyncMeta(ctx, db.SyncMetaLastSyncedAt, strconv.FormatInt(nowMs, 10)); err == nil {
			m.persistedLastSyncedAt = nowMs
		}
	}

	m.mu.Lock()
	prevState := m.status.State
	prevPending := m.status.PendingOps
	prevErr := m.status.LastError
	m.status.State = StateIdle
	m.status.Locked = false
	m.status.LastError = ""
	m.status.PendingOps = remPending
	if hadWork {
		m.status.LastSyncedAt = nowMs
		m.status.LastPushedOps = rep.PushedOps
	}
	stSnap := m.status
	onStatus := m.onStatusChange
	m.mu.Unlock()

	if (syncingEmitted || hadWork || prevState != StateIdle || prevPending != remPending || prevErr != "") && onStatus != nil {
		onStatus(stSnap)
	}
	return false
}

// SyncNow executes a complete serialized E2EE synchronization pass.
func (m *Manager) SyncNow(ctx context.Context) (*SyncReport, error) {
	return m.runSync(ctx, false)
}

func (m *Manager) syncPoll(ctx context.Context) (*SyncReport, error) {
	return m.runSync(ctx, true)
}

func (m *Manager) runSync(ctx context.Context, isBackgroundPoll bool) (*SyncReport, error) {
	m.syncMu.Lock()
	rep, remoteNotesApplied, err := m.syncPassLocked(ctx, isBackgroundPoll)
	m.syncMu.Unlock()
	if err == nil && remoteNotesApplied {
		m.invokeOnRemoteNotesApplied(ctx)
	}
	return rep, err
}

func (m *Manager) syncPassLocked(ctx context.Context, isBackgroundPoll bool) (*SyncReport, bool, error) {
	m.mu.RLock()
	enabled := m.enabled
	syncDir := m.syncDir
	tr := m.transport
	prevPending := m.status.PendingOps
	m.mu.RUnlock()

	if !enabled || tr == nil {
		return &SyncReport{}, false, nil
	}

	manifest, kr, err := m.ensureActiveKeyringLocked(ctx, tr)
	if err != nil {
		if errors.Is(err, ErrSyncLocked) {
			vid := ""
			if manifest != nil {
				vid = manifest.VaultID
			}
			m.setLockedState(vid)
			return nil, false, ErrSyncLocked
		}
		m.recordErrorLocked(err)
		return nil, false, err
	}

	syncingEmitted := false
	enterSyncing := func() {
		if !syncingEmitted {
			syncingEmitted = true
			m.setState(StateSyncing, "")
		}
	}

	m.ensureMetaCacheLocked(ctx)
	if m.persistedVaultID != "" && m.persistedVaultID != manifest.VaultID {
		_ = m.store.ResetSyncBookkeeping(ctx)
		m.invalidateBlobCacheLocked()
		m.blobsPendingSync = false
		m.persistedVaultID = ""
		switchBatch := map[db.SyncMetaKey]string{
			db.SyncMetaForceSeedAll: "1",
			db.SyncMetaVaultID:      manifest.VaultID,
		}
		if syncDir != "" && m.persistedSyncDir != syncDir {
			switchBatch[db.SyncMetaLastSyncDir] = syncDir
		}
		if err := m.store.SetSyncMetaBatch(ctx, switchBatch); err == nil {
			m.persistedVaultID = manifest.VaultID
			if syncDir != "" {
				m.persistedSyncDir = syncDir
			}
		}
	}

	rep := &SyncReport{
		VaultID:  manifest.VaultID,
		DeviceID: m.deviceID,
		SyncDir:  syncDir,
	}

	if discRaw, _ := m.store.GetSyncMeta(ctx, db.SyncMetaDisconnectedAt); discRaw != "" {
		discAt, _ := strconv.ParseInt(discRaw, 10, 64)
		if err := m.reconcileOfflineChangesLocked(ctx, discAt, enterSyncing); err != nil {
			m.recordErrorLocked(err)
			return rep, false, err
		}
		_ = m.store.SetSyncMeta(ctx, db.SyncMetaDisconnectedAt, "")
	}

	listings := newChunkListingCache(tr)

	pullRes, err := m.pullRemoteLocked(ctx, tr, manifest.VaultID, kr, rep, listings, enterSyncing)
	if err != nil {
		m.recordErrorLocked(err)
		return rep, false, err
	}

	if err := m.seedBaselineIfNeededLocked(ctx, rep, pullRes.pulledKeys, enterSyncing); err != nil {
		m.recordErrorLocked(err)
		return rep, false, err
	}

	if err := m.pushOutboxLocked(ctx, tr, manifest.VaultID, kr, rep, listings, enterSyncing); err != nil {
		m.recordErrorLocked(err)
		return rep, false, err
	}

	if pullRes.blobChanged || rep.BaselineSeeded > 0 {
		m.blobsDirty = true
	}

	pushedBlobs, pulledBlobs, malformedBlobs, err := m.syncBlobsLocked(ctx, tr, manifest.VaultID, kr, false, isBackgroundPoll, enterSyncing)
	rep.SkippedMalformed += malformedBlobs
	if err != nil {
		m.recordErrorLocked(err)
		return rep, false, err
	}
	rep.BlobsPushed = pushedBlobs
	rep.BlobsPulled = pulledBlobs

	m.maybeCompactSnapshotLocked(ctx, tr, manifest.VaultID, kr, rep, listings, pullRes.lastSnapHLC, pullRes.lastSnapWatermarks, enterSyncing)

	hadWork := rep.BaselineSeeded > 0 ||
		rep.PushedOps > 0 ||
		rep.PushedChunks > 0 ||
		rep.PulledSnapshots > 0 ||
		rep.PulledChunks > 0 ||
		rep.PulledOps > 0 ||
		rep.BlobsPushed > 0 ||
		rep.BlobsPulled > 0 ||
		rep.SnapshotWritten ||
		pullRes.commentsReconciled > 0

	pending := 0
	if hadWork || prevPending != 0 {
		pending, _ = m.store.CountSyncOutbox(ctx)
	}
	nowMs := time.Now().UnixMilli()

	var metaUpdates map[db.SyncMetaKey]string
	queueMeta := func(k db.SyncMetaKey, v string) {
		if metaUpdates == nil {
			metaUpdates = make(map[db.SyncMetaKey]string, 3)
		}
		metaUpdates[k] = v
	}
	if m.persistedVaultID != manifest.VaultID {
		queueMeta(db.SyncMetaVaultID, manifest.VaultID)
	}
	if syncDir != "" && m.persistedSyncDir != syncDir {
		queueMeta(db.SyncMetaLastSyncDir, syncDir)
	}
	if hadWork || m.persistedLastSyncedAt == 0 || nowMs-m.persistedLastSyncedAt >= lastSyncedAtPersistInterval.Milliseconds() {
		queueMeta(db.SyncMetaLastSyncedAt, strconv.FormatInt(nowMs, 10))
	}
	if len(metaUpdates) > 0 {
		if err := m.store.SetSyncMetaBatch(ctx, metaUpdates); err == nil {
			if v, ok := metaUpdates[db.SyncMetaVaultID]; ok {
				m.persistedVaultID = v
			}
			if d, ok := metaUpdates[db.SyncMetaLastSyncDir]; ok {
				m.persistedSyncDir = d
			}
			if _, ok := metaUpdates[db.SyncMetaLastSyncedAt]; ok {
				m.persistedLastSyncedAt = nowMs
			}
		}
	}

	recKey := LoadPendingRecoveryKey(m.dataDir, manifest.VaultID)

	m.mu.Lock()
	prevState := m.status.State
	prevLocked := m.status.Locked
	prevVault := m.status.VaultID
	prevErr := m.status.LastError
	curPending := m.status.PendingOps
	prevRecKey := m.status.PendingRecoveryKey
	prevSyncedAt := m.status.LastSyncedAt

	m.status.VaultID = manifest.VaultID
	m.status.Encrypted = true
	m.status.Locked = false
	m.status.State = StateIdle
	m.status.LastSyncedAt = nowMs
	m.status.LastError = ""
	m.status.PendingOps = pending
	m.status.LastPushedOps = rep.PushedOps
	m.status.LastPulledOps = rep.PulledOps
	m.status.LastConflicts = rep.ConflictsSaved
	m.status.PendingRecoveryKey = recKey
	stSnap := m.status
	onStatus := m.onStatusChange
	onRemote := m.onRemoteApplied
	m.mu.Unlock()

	statusChanged := syncingEmitted ||
		hadWork ||
		prevState != StateIdle ||
		prevLocked ||
		prevVault != manifest.VaultID ||
		prevErr != "" ||
		curPending != pending ||
		prevRecKey != recKey ||
		prevSyncedAt == 0

	if statusChanged && onStatus != nil {
		onStatus(stSnap)
	}
	if (rep.PulledOps > 0 || rep.BlobsPulled > 0 || pullRes.commentsReconciled > 0) && onRemote != nil {
		onRemote(*rep)
	}
	return rep, pullRes.remoteNotesApplied, nil
}

// SetOnRemoteNotesApplied registers or replaces the callback invoked outside syncMu
// after a sync pass applies at least one remote note upsert or a snapshot containing notes.
func (m *Manager) SetOnRemoteNotesApplied(fn func(context.Context)) {
	m.mu.Lock()
	m.onRemoteNotesApplied = fn
	m.mu.Unlock()
}

func (m *Manager) invokeOnRemoteNotesApplied(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	m.mu.RLock()
	fn := m.onRemoteNotesApplied
	m.mu.RUnlock()
	if fn != nil {
		fn(ctx)
	}
}

// SetOnStatusChange registers or replaces the status transition callback (thread-safe).
func (m *Manager) SetOnStatusChange(fn func(SyncStatus)) {
	m.mu.Lock()
	m.onStatusChange = fn
	m.mu.Unlock()
}

func (m *Manager) notifyLocalWrite() {
	m.localSyncWriteEpoch.Add(1)
	m.mu.RLock()
	enabled := m.enabled
	closed := m.closed
	locked := m.status.Locked
	m.mu.RUnlock()
	if !enabled || closed || locked {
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

// pollTick runs periodic background sync, and while Locked performs a lightweight read-only probe
// so cross-process CLI/MCP unlocks (<data_dir>/keys/<vault_id>.key) or delayed cloud-drive
// manifest.json arrivals self-heal automatically without requiring a manual restart.
func (m *Manager) pollTick(ctx context.Context) {
	m.mu.RLock()
	enabled := m.enabled
	locked := m.status.Locked
	tr := m.transport
	preset := m.presetCred
	m.mu.RUnlock()
	if !enabled || tr == nil {
		return
	}
	if locked {
		insp := inspectVault(ctx, tr, m.dataDir, preset)
		switch insp.State {
		case VaultUnlocked:
			if insp.Keyring != nil {
				insp.Keyring.zeroize()
			}
			_, _ = m.syncPoll(ctx)
		case VaultLocked:
			if insp.VaultID != "" {
				m.mu.RLock()
				curVID := m.status.VaultID
				m.mu.RUnlock()
				if curVID != insp.VaultID {
					m.setLockedState(insp.VaultID)
				}
			}
		case VaultInvalid:
			if insp.Err != nil {
				m.recordError(insp.Err)
			}
		}
		return
	}
	_, _ = m.syncPoll(ctx)
}

func (m *Manager) runLoop(ctx context.Context, stopCh <-chan struct{}) {
	defer m.workerWG.Done()

	var (
		pollTicker       *time.Ticker
		pollC            <-chan time.Time
		initialPollTimer *time.Timer
		initialPollC     <-chan time.Time
	)
	startPollTicker := func() {
		if pollTicker == nil {
			pollTicker = time.NewTicker(m.pollInterval)
			pollC = pollTicker.C
		}
	}
	defer func() {
		if initialPollTimer != nil {
			initialPollTimer.Stop()
		}
		if pollTicker != nil {
			pollTicker.Stop()
		}
	}()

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

	m.mu.RLock()
	initialDelay := m.initialPollDelay
	m.mu.RUnlock()
	if initialDelay > 0 {
		initialPollTimer = time.NewTimer(initialDelay)
		initialPollC = initialPollTimer.C
	} else {
		m.pollTick(ctx)
		startPollTicker()
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-stopCh:
			return
		case <-initialPollC:
			initialPollTimer = nil
			initialPollC = nil
			m.pollTick(ctx)
			startPollTicker()
		case <-m.wakeCh:
			if !m.Enabled() || m.Locked() {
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
			if m.Enabled() && !m.Locked() {
				m.flushLocalDebounce(ctx)
			}
		case <-pollC:
			m.pollTick(ctx)
		}
	}
}

func (m *Manager) setState(state SyncState, errMsg string) {
	m.mu.Lock()
	m.status.State = state
	m.status.LastError = errMsg
	if state != StateLocked {
		m.status.Locked = false
	}
	stSnap := m.status
	onStatus := m.onStatusChange
	m.mu.Unlock()
	if onStatus != nil {
		onStatus(stSnap)
	}
}

func (m *Manager) setLockedState(vaultID string) {
	m.mu.Lock()
	prevLocked := m.status.Locked
	prevState := m.status.State
	prevVault := m.status.VaultID
	prevErr := m.status.LastError
	if vaultID != "" {
		m.status.VaultID = vaultID
	}
	m.status.Encrypted = true
	m.markLockStateResolvedLocked()
	m.status.Locked = true
	m.status.State = StateLocked
	m.status.LastError = ""
	changed := !prevLocked || prevState != StateLocked || prevVault != m.status.VaultID || prevErr != ""
	stSnap := m.status
	onStatus := m.onStatusChange
	m.mu.Unlock()
	if changed && onStatus != nil {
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

type pullResult struct {
	pulledKeys         map[string]struct{}
	lastSnapHLC        string
	lastSnapWatermarks map[string]int64
	remoteNotesApplied bool
	blobChanged        bool
	commentsReconciled int
}

func (m *Manager) pullRemoteLocked(ctx context.Context, tr Transport, vaultID string, kr *vaultKeyring, rep *SyncReport, listings *chunkListingCache, onWork func()) (pullResult, error) {
	res := pullResult{
		pulledKeys: make(map[string]struct{}),
	}
	appliedMap, err := m.store.ListSyncAppliedFiles(ctx)
	if err != nil {
		return res, err
	}

	var pendingLocal map[string]struct{}
	loadPendingLocal := func() map[string]struct{} {
		if pendingLocal != nil {
			return pendingLocal
		}
		keys, oErr := m.store.ListSyncOutboxKeys(ctx, 0)
		if oErr != nil {
			keys = make(map[string]struct{})
		}
		pendingLocal = keys
		return pendingLocal
	}

	var conflictedNoteIDs []string

	// 1. Apply latest unapplied encrypted snapshot (.motesnap) first.
	if rawSnaps, err := tr.ListSnapshots(ctx); err == nil {
		var snapFiles []string
		for _, name := range rawSnaps {
			if strings.HasPrefix(name, ".") {
				continue
			}
			if _, _, ok := parseSnapshotFileName(name); !ok {
				if !isOSJunkFileName(name) {
					m.ignored.logOnce("snapshot", name)
				}
				continue
			}
			snapFiles = append(snapFiles, name)
		}
		sort.Strings(snapFiles)
		for i := len(snapFiles) - 1; i >= 0; i-- {
			name := snapFiles[i]
			if _, done := appliedMap["_snapshots/"+name]; done {
				break
			}
			if onWork != nil {
				onWork()
			}
			raw, rErr := tr.ReadSnapshot(ctx, name)
			if rErr != nil {
				rep.SkippedMalformed++
				continue
			}
			snap, shaHex, dErr := decodeVerifiedSnapshot(raw, name, vaultID, kr)
			if dErr != nil {
				rep.SkippedMalformed++
				continue
			}
			snapHasNotes := len(snap.Notes) > 0
			ops, cErr := snapshotToOpRecords(snap)
			snap.Notes = nil
			snap.NoteRevisions = nil
			if cErr != nil {
				rep.SkippedMalformed++
				continue
			}
			prevWMRaw, _ := m.store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks)
			mergedWM := mergeSnapshotWatermarks(parseSnapshotWatermarks(prevWMRaw), snap.DeviceWatermarks)
			mergedWMRaw, wmErr := encodeSnapshotWatermarks(mergedWM)
			if wmErr != nil {
				return res, fmt.Errorf("encode snapshot watermarks for %s: %w", name, wmErr)
			}

			localKeys := loadPendingLocal()
			var stats applyStats
			txErr := m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
				var aErr error
				stats, aErr = applyOpRecordsTx(ctx, m.store, tx, ops, applyOptions{
					fromSnapshot:  true,
					snapshotHLC:   snap.SnapshotHLC,
					localDeviceID: m.deviceID,
					pendingLocal:  localKeys,
					pulledKeys:    res.pulledKeys,
				})
				if aErr != nil {
					return aErr
				}
				syncTx := tx.(db.TxSyncOps)
				if err := syncTx.MarkSyncFileApplied(ctx, "_snapshots", name, shaHex, time.Now().UnixMilli()); err != nil {
					return err
				}
				if err := syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC, snap.SnapshotHLC); err != nil {
					return err
				}
				if mergedWMRaw != "" {
					if err := syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks, mergedWMRaw); err != nil {
						return err
					}
				}
				return nil
			})
			if txErr != nil {
				return res, fmt.Errorf("apply snapshot %s: %w", name, txErr)
			}
			m.cleanupDeletedBlobsLocked(ctx, stats.deletedBlobSHAs)
			rep.PulledSnapshots++
			rep.PulledOps += stats.appliedOps
			rep.ConflictsSaved += stats.conflicts
			rep.ConflictNoteIDs = appendUniqueStrings(rep.ConflictNoteIDs, stats.conflictNoteIDs)
			conflictedNoteIDs = appendUniqueStrings(conflictedNoteIDs, stats.conflictNoteIDs)
			if stats.appliedNoteUpserts > 0 || snapHasNotes {
				res.remoteNotesApplied = true
			}
			if stats.blobChanged {
				res.blobChanged = true
			}
			break
		}
	}

	res.lastSnapHLC, _ = m.store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC)
	wmRaw, _ := m.store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks)
	res.lastSnapWatermarks = parseSnapshotWatermarks(wmRaw)

	// 2. Scan ops/<device_id>/*.moteop across ALL devices (cached across pull/push/compact).
	devices, err := listings.listDevices(ctx)
	if err != nil {
		return res, err
	}

	type pendingChunk struct {
		deviceID string
		fileName string
		seq      uint64
		chunkHLC string
	}
	var pending []pendingChunk

	for _, devID := range devices {
		chunkFiles, err := listings.listDeviceChunks(ctx, devID)
		if err != nil {
			continue
		}
		for _, chName := range chunkFiles {
			if strings.HasPrefix(chName, ".") {
				continue
			}
			seq, safeHLC, _, ok := parseChunkFileName(chName)
			if !ok {
				if !isOSJunkFileName(chName) {
					m.ignored.logOnce("chunk", devID+"/"+chName)
				}
				continue
			}
			key := devID + "/" + chName
			if _, done := appliedMap[key]; done {
				continue
			}
			pending = append(pending, pendingChunk{
				deviceID: devID,
				fileName: chName,
				seq:      seq,
				chunkHLC: safeHLC,
			})
		}
	}

	sort.Slice(pending, func(i, j int) bool {
		if cmp := db.CompareHLC(pending[i].chunkHLC, pending[j].chunkHLC); cmp != 0 {
			return cmp < 0
		}
		if pending[i].deviceID != pending[j].deviceID {
			return pending[i].deviceID < pending[j].deviceID
		}
		return pending[i].fileName < pending[j].fileName
	})

	var subsumed []db.SyncAppliedFile
	flushSubsumed := func() {
		if len(subsumed) == 0 || ctx.Err() != nil {
			return
		}
		_ = m.store.MarkSyncAppliedFilesBatch(ctx, subsumed)
		subsumed = subsumed[:0]
	}

	for _, ch := range pending {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		// Only skip a chunk as subsumed when a snapshot's per-device contiguous watermark
		// explicitly covers ch.seq. Legacy unwatermarked snapshots and delayed offline chunks
		// beyond the watermark are always applied (HLC LWW + tombstones are idempotent).
		if ch.seq > 0 && ch.seq <= math.MaxInt64 && res.lastSnapWatermarks[ch.deviceID] >= int64(ch.seq) {
			subsumed = append(subsumed, db.SyncAppliedFile{
				DeviceID:  ch.deviceID,
				FileName:  ch.fileName,
				SHA256:    "subsumed-by-snapshot",
				AppliedAt: time.Now().UnixMilli(),
			})
			continue
		}
		flushSubsumed()
		if onWork != nil {
			onWork()
		}

		raw, rErr := tr.ReadChunk(ctx, ch.deviceID, ch.fileName)
		if rErr != nil {
			rep.SkippedMalformed++
			continue
		}
		ops, shaHex, dErr := decodeVerifiedChunk(raw, ch.fileName, vaultID, ch.deviceID, kr)
		if dErr != nil {
			rep.SkippedMalformed++
			continue
		}
		localKeys := loadPendingLocal()
		var stats applyStats
		txErr := m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
			var aErr error
			stats, aErr = applyOpRecordsTx(ctx, m.store, tx, ops, applyOptions{
				fromSnapshot:  false,
				snapshotHLC:   res.lastSnapHLC,
				localDeviceID: m.deviceID,
				pendingLocal:  localKeys,
				pulledKeys:    res.pulledKeys,
			})
			if aErr != nil {
				return aErr
			}
			syncTx := tx.(db.TxSyncOps)
			return syncTx.MarkSyncFileApplied(ctx, ch.deviceID, ch.fileName, shaHex, time.Now().UnixMilli())
		})
		if txErr != nil {
			if errors.Is(txErr, errDeferredDependency) {
				rep.SkippedMalformed++
				continue
			}
			return res, fmt.Errorf("apply remote chunk %s/%s: %w", ch.deviceID, ch.fileName, txErr)
		}
		m.cleanupDeletedBlobsLocked(ctx, stats.deletedBlobSHAs)
		rep.PulledChunks++
		rep.PulledOps += stats.appliedOps
		rep.ConflictsSaved += stats.conflicts
		rep.ConflictNoteIDs = appendUniqueStrings(rep.ConflictNoteIDs, stats.conflictNoteIDs)
		conflictedNoteIDs = appendUniqueStrings(conflictedNoteIDs, stats.conflictNoteIDs)
		if stats.appliedNoteUpserts > 0 {
			res.remoteNotesApplied = true
		}
		if stats.blobChanged {
			res.blobChanged = true
		}
	}
	flushSubsumed()

	// 3. Reconcile inline comment anchors ONLY for notes that underwent a genuine concurrent
	// conflict in this pass, after all chunks (including comment chunks) have been applied.
	if len(conflictedNoteIDs) > 0 && ctx.Err() == nil {
		nowMs := time.Now().UnixMilli()
		var reconciled int
		if recErr := m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
			for _, noteID := range conflictedNoteIDs {
				n, err := reconcileConflictedNoteCommentsTx(ctx, m.store, tx, noteID, nowMs)
				if err != nil {
					return err
				}
				reconciled += n
			}
			return nil
		}); recErr != nil {
			return res, fmt.Errorf("reconcile conflicted note comments: %w", recErr)
		}
		res.commentsReconciled = reconciled
	}

	return res, nil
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

// walkLocalEntities iterates over every synced local entity across all 13 tables in dependency order.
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
	noteIDs, err := walkNotesBatched(ctx, store, entityNoteBatchSize, func(n model.Note) error {
		return fn(db.SyncEntityNote, n.ID, n.UpdatedAt, n)
	})
	if err != nil {
		return err
	}
	if err := walkNoteRevisionsByNote(ctx, store, noteIDs, func(rev model.NoteRevision) error {
		return fn(db.SyncEntityNoteRevision, rev.ID, rev.CreatedAt, rev)
	}); err != nil {
		return err
	}
	noteIDs = nil
	npvs, err := store.ListNotePropertyValues(ctx)
	if err != nil {
		return err
	}
	for _, pv := range npvs {
		if err := fn(db.SyncEntityNotePropVal, db.NotePropValSyncID(pv.NoteID, pv.PropertyID), pv.UpdatedAt, pv); err != nil {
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
	messages := extractCommentMessages(threads)
	for _, th := range threads {
		if err := fn(db.SyncEntityCommentThread, th.ID, th.UpdatedAt, th); err != nil {
			return err
		}
	}
	for _, msg := range messages {
		if err := fn(db.SyncEntityCommentMessage, msg.ID, msg.UpdatedAt, msg); err != nil {
			return err
		}
	}
	prefs, err := store.ListWorkspacePrefs(ctx)
	if err != nil {
		return err
	}
	for _, p := range prefs {
		if err := fn(db.SyncEntityWorkspacePref, p.Key, p.UpdatedAt, p); err != nil {
			return err
		}
	}
	return nil
}

type outboxBatcher struct {
	ctx       context.Context
	store     *db.SQLStore
	onWork    func()
	onFlushed func(int)
	buf       []db.SyncOutboxEnqueueItem
}

func newOutboxBatcher(ctx context.Context, store *db.SQLStore, onWork func(), onFlushed func(int)) *outboxBatcher {
	return &outboxBatcher{
		ctx:       ctx,
		store:     store,
		onWork:    onWork,
		onFlushed: onFlushed,
		buf:       make([]db.SyncOutboxEnqueueItem, 0, outboxBatchSize),
	}
}

func (b *outboxBatcher) add(item db.SyncOutboxEnqueueItem) error {
	if b.onWork != nil {
		b.onWork()
		b.onWork = nil
	}
	b.buf = append(b.buf, item)
	if len(b.buf) >= outboxBatchSize {
		return b.flush()
	}
	return nil
}

func (b *outboxBatcher) flush() error {
	if len(b.buf) == 0 {
		return nil
	}
	n := len(b.buf)
	if err := b.store.EnqueueSyncOutboxBatch(b.ctx, b.buf); err != nil {
		return err
	}
	clear(b.buf)
	b.buf = b.buf[:0]
	if b.onFlushed != nil {
		b.onFlushed(n)
	}
	return nil
}

func (m *Manager) reconcileOfflineChangesLocked(ctx context.Context, disconnectedAt int64, onWork func()) error {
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
	cutoff := disconnectedAt - 2000
	if cutoff < 0 {
		cutoff = 0
	}

	batch := newOutboxBatcher(ctx, m.store, onWork, nil)
	if err := walkLocalEntities(ctx, m.store, func(entType db.SyncEntityType, entID string, updatedAtMs int64, payload any) error {
		key := db.SyncEntityKey(entType, entID)
		present[key] = struct{}{}
		_, hadHead := headSet[key]
		if !hadHead || updatedAtMs == 0 || updatedAtMs >= cutoff {
			return batch.add(db.SyncOutboxEnqueueItem{
				EntityType: entType,
				EntityID:   entID,
				OpType:     db.SyncOpUpsert,
				Payload:    payload,
			})
		}
		return nil
	}); err != nil {
		return err
	}

	for _, h := range heads {
		key := db.SyncEntityKey(h.EntityType, h.EntityID)
		if _, exists := present[key]; exists {
			continue
		}
		if _, alreadyTomb := tombSet[key]; alreadyTomb {
			continue
		}
		if err := batch.add(db.SyncOutboxEnqueueItem{
			EntityType: h.EntityType,
			EntityID:   h.EntityID,
			OpType:     db.SyncOpTombstone,
		}); err != nil {
			return err
		}
	}
	return batch.flush()
}

func (m *Manager) seedBaselineIfNeededLocked(ctx context.Context, rep *SyncReport, pulledKeys map[string]struct{}, onWork func()) error {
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

	batch := newOutboxBatcher(ctx, m.store, onWork, func(n int) {
		rep.BaselineSeeded += n
	})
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
		if err := batch.add(db.SyncOutboxEnqueueItem{
			EntityType: entType,
			EntityID:   entID,
			OpType:     db.SyncOpUpsert,
			Payload:    payload,
		}); err != nil {
			return err
		}
		hasHead[key] = struct{}{}
		return nil
	}); err != nil {
		return err
	}
	if err := batch.flush(); err != nil {
		return err
	}

	metaUpdates := map[db.SyncMetaKey]string{
		db.SyncMetaBaselineSeeded: "1",
	}
	if forceAll == "1" {
		metaUpdates[db.SyncMetaForceSeedAll] = ""
	}
	return m.store.SetSyncMetaBatch(ctx, metaUpdates)
}

func (m *Manager) pushOutboxLocked(ctx context.Context, tr Transport, vaultID string, kr *vaultKeyring, rep *SyncReport, listings *chunkListingCache, onWork func()) error {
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
		if onWork != nil {
			onWork()
		}

		maxHLC := ops[len(ops)-1].HLC
		pushedBlobUpsert := false
		pushedBlobChange := false
		for _, op := range ops {
			if db.CompareHLC(op.HLC, maxHLC) > 0 {
				maxHLC = op.HLC
			}
			if op.EntityType == db.SyncEntityBlob {
				pushedBlobChange = true
				if op.OpType == db.SyncOpUpsert {
					pushedBlobUpsert = true
				}
			}
		}

		nextChunkSeq := m.nextDeviceChunkSeq(ctx, tr, listings)
		fileName, frame, shaHex, err := encodeEncryptedChunk(vaultID, m.deviceID, nextChunkSeq, maxHLC, ops, kr)
		if err != nil {
			return err
		}
		if err := tr.WriteChunk(ctx, m.deviceID, fileName, frame); err != nil {
			return fmt.Errorf("write chunk %s: %w", fileName, err)
		}
		listings.recordWrittenChunk(m.deviceID, fileName)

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
		if pushedBlobChange {
			m.blobsDirty = true
		}
		if pushedBlobUpsert {
			m.blobsPendingSync = true
		}

		rep.PushedChunks++
		rep.PushedOps += len(ops)

		if len(entries) < 2000 {
			return nil
		}
	}
}

func (m *Manager) nextDeviceChunkSeq(ctx context.Context, tr Transport, listings *chunkListingCache) uint64 {
	var maxSeq uint64
	if raw, err := m.store.GetSyncMeta(ctx, db.SyncMetaOutboxSeq); err == nil && raw != "" {
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil && v > maxSeq {
			maxSeq = v
		}
	}
	var (
		files []string
		err   error
	)
	if listings != nil {
		files, err = listings.listDeviceChunks(ctx, m.deviceID)
	} else {
		files, err = tr.ListDeviceChunks(ctx, m.deviceID)
	}
	if err == nil {
		for _, name := range files {
			if seq, _, _, ok := parseChunkFileName(name); ok && seq > maxSeq {
				maxSeq = seq
			}
		}
	}
	return maxSeq + 1
}

func (m *Manager) maybeCompactSnapshotLocked(ctx context.Context, tr Transport, vaultID string, kr *vaultKeyring, rep *SyncReport, listings *chunkListingCache, lastSnapHLC string, lastSnapWatermarks map[string]int64, onWork func()) {
	if m.snapshotThreshold <= 0 {
		return
	}
	devices, err := listings.listDevices(ctx)
	if err != nil {
		return
	}
	newerChunks := 0
	for _, dev := range devices {
		files, err := listings.listDeviceChunks(ctx, dev)
		if err != nil {
			continue
		}
		wm := lastSnapWatermarks[dev]
		for _, f := range files {
			if strings.HasPrefix(f, ".") {
				continue
			}
			seq, safeHLC, _, ok := parseChunkFileName(f)
			if !ok {
				continue
			}
			if len(lastSnapWatermarks) > 0 {
				if seq == 0 || seq > math.MaxInt64 || int64(seq) > wm {
					newerChunks++
				}
			} else if lastSnapHLC == "" || db.CompareHLC(safeHLC, lastSnapHLC) > 0 {
				newerChunks++
			}
		}
	}
	if newerChunks < m.snapshotThreshold {
		return
	}
	if onWork != nil {
		onWork()
	}
	fileName, frame, shaHex, snapHLC, snapWatermarks, err := encodeEncryptedSnapshotFromStore(ctx, m.store, vaultID, m.deviceID, kr)
	if err != nil {
		return
	}
	if err := tr.WriteSnapshot(ctx, fileName, frame); err != nil {
		return
	}
	mergedWM := mergeSnapshotWatermarks(lastSnapWatermarks, snapWatermarks)
	mergedWMRaw, _ := encodeSnapshotWatermarks(mergedWM)
	if err := m.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
		syncTx := tx.(db.TxSyncOps)
		if err := syncTx.MarkSyncFileApplied(ctx, "_snapshots", fileName, shaHex, time.Now().UnixMilli()); err != nil {
			return err
		}
		if err := syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC, snapHLC); err != nil {
			return err
		}
		if mergedWMRaw != "" {
			if err := syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks, mergedWMRaw); err != nil {
				return err
			}
		}
		return nil
	}); err == nil {
		pruneSupersededSnapshots(ctx, tr, fileName, maxRetainedSnapshots)
	}
	rep.SnapshotWritten = true
}

// pruneSupersededSnapshots conservatively deletes only canonical snapshots older than the
// newest keep snapshots (never deleting keepFile or any .moteop chunk files).
func pruneSupersededSnapshots(ctx context.Context, tr Transport, keepFile string, keep int) {
	if keep <= 0 {
		return
	}
	deleter, ok := tr.(snapshotDeleter)
	if !ok {
		return
	}
	rawSnaps, err := tr.ListSnapshots(ctx)
	if err != nil || len(rawSnaps) <= keep {
		return
	}
	var canonical []string
	for _, name := range rawSnaps {
		if _, _, valid := parseSnapshotFileName(name); valid {
			canonical = append(canonical, name)
		}
	}
	if len(canonical) <= keep {
		return
	}
	sort.Strings(canonical)
	cutoff := len(canonical) - keep
	for _, oldName := range canonical[:cutoff] {
		if oldName == keepFile {
			continue
		}
		_ = deleter.deleteSnapshot(ctx, oldName)
	}
}

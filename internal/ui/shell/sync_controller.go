package shell

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/syncfolder"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const syncStatusCacheTTL = 2 * time.Second

type pendingSyncActionKind uint8

const (
	pendingSyncNone pendingSyncActionKind = iota
	pendingSyncConfigure
)

type syncUIState struct {
	mgr *syncfolder.Manager

	localMigrator      func() (string, error)
	saveRecoveryFileFn func(defaultPath string) (string, error)

	cachedDiskDir         string
	cachedDiskSettingsVer uint64
	cachedDiskStatus      syncfolder.SyncStatus
	cachedDiskAt          time.Time
	cachedMgrSettingsVer  uint64
	cachedMgrStatus       syncfolder.SyncStatus
	cachedMgrAt           time.Time
	cachedMgrPtr          *syncfolder.Manager
	refreshing            bool
	refreshWanted         bool

	pendingKind           pendingSyncActionKind
	pendingDir            string
	pendingFromOnboarding bool
	pendingToast          string

	paused          bool
	recentConflicts []string
}

var (
	syncCtrlMu  sync.Mutex
	syncCtrlMap = make(map[*App]*syncUIState)
)

func (a *App) syncCtrl() *syncUIState {
	syncCtrlMu.Lock()
	defer syncCtrlMu.Unlock()
	st, ok := syncCtrlMap[a]
	if !ok {
		st = &syncUIState{}
		syncCtrlMap[a] = st
	}
	return st
}

// SetSyncManager binds the live Sync Folder manager to this desktop shell App.
func (a *App) SetSyncManager(mgr *syncfolder.Manager) {
	if a == nil {
		return
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	if st.mgr != mgr {
		st.paused = false
		st.recentConflicts = nil
	}
	st.mgr = mgr
	syncCtrlMu.Unlock()
	a.invalidateSyncStatusAndUI()
}

// PauseSync pauses automatic background sync passes initiated by the desktop shell
// without removing the cached local encryption key.
func (a *App) PauseSync() {
	if a == nil {
		return
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.paused = true
	syncCtrlMu.Unlock()
	a.invalidateSyncStatusAndUI()
}

// ResumeSync re-enables automatic background sync passes and kicks off a background pass.
func (a *App) ResumeSync() {
	if a == nil {
		return
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.paused = false
	syncCtrlMu.Unlock()
	a.invalidateSyncStatusAndUI()
	a.SyncInBackground()
}

// IsSyncPaused reports whether automatic shell-initiated sync passes are currently paused.
func (a *App) IsSyncPaused() bool {
	if a == nil {
		return false
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	paused := st.paused
	syncCtrlMu.Unlock()
	return paused
}

func (a *App) recordRecentSyncConflicts(noteIDs []string) {
	if a == nil || len(noteIDs) == 0 {
		return
	}
	const maxRecentConflicts = 6
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	defer syncCtrlMu.Unlock()
	next := make([]string, 0, maxRecentConflicts)
	seen := make(map[string]struct{}, maxRecentConflicts)
	for _, raw := range noteIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		next = append(next, id)
		if len(next) >= maxRecentConflicts {
			break
		}
	}
	for _, existing := range st.recentConflicts {
		if len(next) >= maxRecentConflicts {
			break
		}
		if _, dup := seen[existing]; dup {
			continue
		}
		seen[existing] = struct{}{}
		next = append(next, existing)
	}
	st.recentConflicts = next
}

// RecentSyncConflictNoteIDs returns the most recently recorded conflict note IDs (newest first).
func (a *App) RecentSyncConflictNoteIDs() []string {
	if a == nil {
		return nil
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	defer syncCtrlMu.Unlock()
	if len(st.recentConflicts) == 0 {
		return nil
	}
	return append([]string(nil), st.recentConflicts...)
}

// ClearRecentSyncConflicts clears the recent conflict note list shown in Settings.
func (a *App) ClearRecentSyncConflicts() {
	if a == nil {
		return
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.recentConflicts = nil
	syncCtrlMu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

// SyncManager returns the live Sync Folder manager bound to this App (may be nil in deferred/headless unit tests).
func (a *App) SyncManager() *syncfolder.Manager {
	if a == nil {
		return nil
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	mgr := st.mgr
	syncCtrlMu.Unlock()
	return mgr
}

// SetLocalStorageMigrator registers the desktop session callback that safely migrates
// a legacy custom bootstrap.json SQLite directory back into default ~/.mote live.
func (a *App) SetLocalStorageMigrator(fn func() (string, error)) {
	if a == nil {
		return
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.localMigrator = fn
	syncCtrlMu.Unlock()
}

// MigrateLocalStorageToDefault moves a legacy custom local SQLite directory back to ~/.mote
// (preserving the old folder untouched as backup) and clears bootstrap.json.
func (a *App) MigrateLocalStorageToDefault() (string, error) {
	if a == nil {
		return "", fmt.Errorf("app is nil")
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	fn := st.localMigrator
	syncCtrlMu.Unlock()
	if fn != nil {
		return fn()
	}
	if err := config.ClearBootstrapDataDir(); err != nil {
		return "", err
	}
	if a.st != nil {
		a.st.Invalidate()
	}
	return config.DefaultDataDir(), nil
}

// SyncStatus returns the last cached Sync Folder status snapshot synchronously without
// blocking render frames on disk or SQLite I/O. When stale (TTL >= 2s, target changed, or
// workspace SettingsVer changed), a single-flight background refresh is scheduled and triggers
// a coalesced main-window invalidation if the probed status changes.
func (a *App) SyncStatus() syncfolder.SyncStatus {
	if a == nil {
		return syncfolder.SyncStatus{}
	}
	st := a.syncCtrl()
	now := time.Now()
	settingsVer := a.currentSettingsVer()
	if mgr := a.SyncManager(); mgr != nil {
		syncCtrlMu.Lock()
		var res syncfolder.SyncStatus
		sameTarget := st.cachedMgrPtr == mgr
		if sameTarget {
			res = st.cachedMgrStatus
		}
		stale := !sameTarget ||
			st.cachedMgrSettingsVer != settingsVer ||
			st.cachedMgrAt.IsZero() ||
			now.Sub(st.cachedMgrAt) >= syncStatusCacheTTL
		if stale {
			a.scheduleSyncStatusRefreshLocked(st)
		}
		syncCtrlMu.Unlock()
		return res
	}
	dataDir := a.ActiveOrProposedDataDir()
	syncCtrlMu.Lock()
	var res syncfolder.SyncStatus
	sameTarget := st.cachedDiskDir == dataDir
	if sameTarget {
		res = st.cachedDiskStatus
	}
	stale := !sameTarget ||
		st.cachedDiskSettingsVer != settingsVer ||
		st.cachedDiskAt.IsZero() ||
		now.Sub(st.cachedDiskAt) >= syncStatusCacheTTL
	if stale {
		a.scheduleSyncStatusRefreshLocked(st)
	}
	syncCtrlMu.Unlock()
	return res
}

func (a *App) currentSettingsVer() uint64 {
	if a == nil || a.st == nil {
		return 0
	}
	return a.st.Snapshot().SettingsVer
}

func (a *App) scheduleSyncStatusRefreshLocked(st *syncUIState) {
	if st.refreshing {
		st.refreshWanted = true
		return
	}
	st.refreshing = true
	st.refreshWanted = false
	go a.runSyncStatusRefresh(st)
}

func (a *App) runSyncStatusRefresh(st *syncUIState) {
	for {
		if a.isClosed() {
			syncCtrlMu.Lock()
			st.refreshing = false
			st.refreshWanted = false
			syncCtrlMu.Unlock()
			return
		}
		changed := a.probeAndStoreSyncStatus(st)
		if changed && a.st != nil && !a.isClosed() {
			a.st.InvalidateCoalesced(state.InvalidateMain, "")
		}
		syncCtrlMu.Lock()
		if !st.refreshWanted {
			st.refreshing = false
			syncCtrlMu.Unlock()
			return
		}
		st.refreshWanted = false
		syncCtrlMu.Unlock()
	}
}

func (a *App) probeAndStoreSyncStatus(st *syncUIState) bool {
	if a == nil || st == nil {
		return false
	}
	settingsVer := a.currentSettingsVer()
	syncCtrlMu.Lock()
	mgr := st.mgr
	syncCtrlMu.Unlock()
	if mgr != nil {
		res := mgr.Status()
		now := time.Now()
		syncCtrlMu.Lock()
		if st.mgr != mgr {
			st.refreshWanted = true
			syncCtrlMu.Unlock()
			return false
		}
		hadPrev := st.cachedMgrPtr == mgr && !st.cachedMgrAt.IsZero()
		changed := !hadPrev || st.cachedMgrStatus != res
		st.cachedMgrPtr = mgr
		st.cachedMgrSettingsVer = settingsVer
		st.cachedMgrStatus = res
		st.cachedMgrAt = now
		syncCtrlMu.Unlock()
		return changed
	}
	dataDir := a.ActiveOrProposedDataDir()
	res := syncfolder.StatusFromConfig(dataDir)
	now := time.Now()
	syncCtrlMu.Lock()
	if st.mgr != nil {
		st.refreshWanted = true
		syncCtrlMu.Unlock()
		return false
	}
	hadPrev := st.cachedDiskDir == dataDir && !st.cachedDiskAt.IsZero()
	changed := !hadPrev || st.cachedDiskStatus != res
	st.cachedDiskDir = dataDir
	st.cachedDiskSettingsVer = settingsVer
	st.cachedDiskStatus = res
	st.cachedDiskAt = now
	syncCtrlMu.Unlock()
	return changed
}

func (a *App) invalidateSyncStatusCache() {
	if a == nil {
		return
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.cachedDiskAt = time.Time{}
	st.cachedMgrAt = time.Time{}
	syncCtrlMu.Unlock()
}

func (a *App) invalidateSyncStatusAndUI() {
	if a == nil {
		return
	}
	a.invalidateSyncStatusCache()
	a.probeAndStoreSyncStatus(a.syncCtrl())
	if a.st != nil {
		a.st.Invalidate()
	}
}

// SetRecoveryFileSavePicker overrides the native save dialog used by "Save file…" on the
// Recovery Key card (primarily for deterministic headless tests).
func (a *App) SetRecoveryFileSavePicker(fn func(defaultPath string) (string, error)) {
	if a == nil {
		return
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.saveRecoveryFileFn = fn
	syncCtrlMu.Unlock()
}

// AcknowledgeSyncRecoveryKey clears the locally staged one-time recovery key after user confirmation.
func (a *App) AcknowledgeSyncRecoveryKey() error {
	if mgr := a.SyncManager(); mgr != nil {
		if err := mgr.AcknowledgeRecoveryKey(); err != nil {
			a.invalidateSyncStatusCache()
			return err
		}
		a.invalidateSyncStatusAndUI()
		return nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	if err := syncfolder.AcknowledgeDiskRecoveryKey(dataDir); err != nil {
		a.invalidateSyncStatusCache()
		return err
	}
	a.invalidateSyncStatusAndUI()
	return nil
}

// ConfigureSyncDir connects or switches the encrypted Sync Folder using the cached local key
// or MOTE_SYNC_PASSPHRASE env fallback.
func (a *App) ConfigureSyncDir(rawDir string) (string, *syncfolder.SyncReport, error) {
	savedDir, _, rep, err := a.ConfigureSyncDirWithCredential(rawDir, os.Getenv(config.EnvSyncPassphrase))
	return savedDir, rep, err
}

// ConfigureSyncDirWithCredential initializes a new encrypted Sync Folder or unlocks/connects
// an existing encrypted Sync Folder live without moving local SQLite (~/.mote).
// Returns (savedDir, oneTimeRecoveryKey, report, error).
func (a *App) ConfigureSyncDirWithCredential(rawDir, credential string) (string, string, *syncfolder.SyncReport, error) {
	clean := strings.TrimSpace(rawDir)
	if clean == "" {
		return "", "", nil, fmt.Errorf("sync folder path cannot be empty")
	}
	cred := syncfolder.AutoCredential(credential)
	if mgr := a.SyncManager(); mgr != nil {
		prevDir := mgr.SyncDir()
		rep, err := mgr.ReconfigureWithCredential(context.Background(), clean, cred)
		recKey := ""
		if rep != nil {
			recKey = rep.RecoveryKey
		}
		if err != nil {
			a.invalidateSyncStatusAndUI()
			return mgr.SyncDir(), recKey, rep, err
		}
		if mgr.SyncDir() != prevDir {
			st := a.syncCtrl()
			syncCtrlMu.Lock()
			st.paused = false
			st.recentConflicts = nil
			syncCtrlMu.Unlock()
		}
		if a.st != nil && rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
			a.st.ClearBitmapCache()
			_ = a.st.Refresh(context.Background())
		}
		a.invalidateSyncStatusAndUI()
		return mgr.SyncDir(), recKey, rep, nil
	}

	dataDir := a.ActiveOrProposedDataDir()
	savedDir, recKey, err := syncfolder.ConfigureDiskSyncWithCredential(context.Background(), dataDir, clean, cred, nil)
	if err != nil {
		a.invalidateSyncStatusCache()
		return "", "", nil, err
	}
	a.invalidateSyncStatusAndUI()
	return savedDir, recKey, nil, nil
}

// UnlockSync unlocks the currently configured encrypted Sync Folder using a passphrase or recovery key.
func (a *App) UnlockSync(credential string) (*syncfolder.SyncReport, error) {
	cred := syncfolder.AutoCredential(credential)
	if mgr := a.SyncManager(); mgr != nil {
		rep, err := mgr.Unlock(context.Background(), cred)
		if err != nil {
			a.invalidateSyncStatusAndUI()
			return nil, err
		}
		if a.st != nil && rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
			a.st.ClearBitmapCache()
			_ = a.st.Refresh(context.Background())
		}
		a.invalidateSyncStatusAndUI()
		return rep, nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	if err := syncfolder.UnlockDiskSyncWithCredential(context.Background(), dataDir, cred); err != nil {
		a.invalidateSyncStatusAndUI()
		return nil, err
	}
	a.invalidateSyncStatusAndUI()
	return nil, nil
}

// LockSync removes the cached local VEK on this machine and pauses Sync Folder push/pull
// while keeping local SQLite editing and outbox queueing active.
func (a *App) LockSync() error {
	if mgr := a.SyncManager(); mgr != nil {
		if err := mgr.Lock(context.Background()); err != nil {
			a.invalidateSyncStatusCache()
			return err
		}
		a.invalidateSyncStatusAndUI()
		return nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	if err := syncfolder.LockDiskSync(dataDir); err != nil {
		a.invalidateSyncStatusCache()
		return err
	}
	a.invalidateSyncStatusAndUI()
	return nil
}

// ChangeSyncPassphrase re-wraps the vault master key in manifest.json in O(1) without re-uploading data.
func (a *App) ChangeSyncPassphrase(newPassphrase string, rotateRecovery bool) (string, error) {
	if mgr := a.SyncManager(); mgr != nil {
		recKey, err := mgr.ChangePassphrase(context.Background(), newPassphrase, rotateRecovery)
		if err != nil {
			a.invalidateSyncStatusCache()
			return "", err
		}
		a.invalidateSyncStatusAndUI()
		return recKey, nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	recKey, err := syncfolder.ChangeDiskSyncPassphrase(context.Background(), dataDir, newPassphrase, rotateRecovery, nil)
	if err != nil {
		a.invalidateSyncStatusCache()
		return "", err
	}
	a.invalidateSyncStatusAndUI()
	return recKey, nil
}

// DisconnectSync disables Sync Folder synchronization and returns to local-only mode without deleting any data.
func (a *App) DisconnectSync() error {
	if mgr := a.SyncManager(); mgr != nil {
		if err := mgr.Disconnect(context.Background()); err != nil {
			a.invalidateSyncStatusCache()
			return err
		}
		st := a.syncCtrl()
		syncCtrlMu.Lock()
		st.paused = false
		st.recentConflicts = nil
		syncCtrlMu.Unlock()
		a.invalidateSyncStatusAndUI()
		return nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	if _, err := config.SaveSyncConfig(dataDir, config.SyncConfig{
		SyncDir: "",
		Enabled: false,
	}); err != nil {
		a.invalidateSyncStatusCache()
		return err
	}
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.paused = false
	st.recentConflicts = nil
	syncCtrlMu.Unlock()
	a.invalidateSyncStatusAndUI()
	return nil
}

// SyncInBackground initiates a silent, non-blocking sync pass when an unlocked, unpaused sync folder
// is active (e.g. when opening Settings). It refreshes the UI when remote changes arrive and surfaces
// conflict toasts, without showing noisy "Sync complete" toasts during normal automatic sync.
func (a *App) SyncInBackground() {
	if a.IsSyncPaused() {
		return
	}
	mgr := a.SyncManager()
	if mgr == nil || !mgr.Enabled() || mgr.Locked() {
		return
	}
	go func() {
		rep, err := mgr.SyncNow(context.Background())
		if err != nil {
			a.invalidateSyncStatusAndUI()
			return
		}
		if a.st != nil && rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
			a.st.ClearBitmapCache()
			a.st.RefreshAsync()
		}
		a.invalidateSyncStatusAndUI()
		if rep != nil && rep.ConflictsSaved > 0 {
			a.showSyncConflictToast(rep.ConflictsSaved, rep.ConflictNoteIDs)
		}
	}()
}

// TriggerSyncNow initiates an immediate synchronization pass in the background and surfaces honest status/toasts.
func (a *App) TriggerSyncNow() {
	mgr := a.SyncManager()
	if mgr == nil || !mgr.Enabled() {
		a.invalidateSyncStatusAndUI()
		a.ToastInfo("Sync folder not configured", "Choose a sync folder first.")
		return
	}
	go func() {
		mgr.InvalidateBlobCache()
		rep, err := mgr.SyncNow(context.Background())
		if err != nil {
			a.invalidateSyncStatusAndUI()
			a.ToastError("Sync failed", friendlySyncError(err.Error()))
			return
		}
		if a.st != nil && rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
			a.st.ClearBitmapCache()
			a.st.RefreshAsync()
		}
		a.invalidateSyncStatusAndUI()
		if rep != nil && rep.ConflictsSaved > 0 {
			a.showSyncConflictToast(rep.ConflictsSaved, rep.ConflictNoteIDs)
			return
		}
		a.ToastSuccess("Sync complete")
	}()
}

func (a *App) queueSyncConfigureFromBackground(rawDir string, fromOnboarding bool, toastTitle string) {
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.pendingKind = pendingSyncConfigure
	st.pendingDir = rawDir
	st.pendingFromOnboarding = fromOnboarding
	st.pendingToast = toastTitle
	syncCtrlMu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

// openSyncDirPicker opens the native OS directory picker (or invokes a test hook when installed)
// and routes the chosen folder back onto the UI thread. When the native dialog is unavailable
// (headless environment), onUnavailable reveals the caller's inline path editor fallback.
func (a *App) openSyncDirPicker(
	currentDir string,
	customFn func() (string, error),
	fromOnboarding bool,
	toastTitle string,
	onApplySync func(dir string),
	onUnavailable func(),
) {
	if customFn != nil {
		dir, err := customFn()
		if err != nil {
			a.ToastError("Failed to select sync folder", err.Error())
			return
		}
		if strings.TrimSpace(dir) != "" && onApplySync != nil {
			onApplySync(dir)
		}
		return
	}

	go func() {
		var (
			paths    []string
			err      error
			panicHit bool
		)
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			dialogStart := currentDir
			if dialogStart == "" {
				if home, hErr := os.UserHomeDir(); hErr == nil && home != "" {
					dialogStart = home
				}
			} else if _, statErr := os.Stat(dialogStart); statErr != nil {
				if home, hErr := os.UserHomeDir(); hErr == nil && home != "" {
					dialogStart = home
				}
			}
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:             "Choose Mote Sync Folder",
				DefaultPath:       dialogStart,
				Directory:         true,
				Multiple:          false,
				CreateDirectories: true,
			})
		}()
		if panicHit || err != nil {
			if onUnavailable != nil {
				onUnavailable()
			}
			if a.st != nil {
				a.st.Invalidate()
			}
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		a.queueSyncConfigureFromBackground(paths[0], fromOnboarding, toastTitle)
	}()
}

func (a *App) applyPendingSyncAction() {
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	kind := st.pendingKind
	dir := st.pendingDir
	fromOnboarding := st.pendingFromOnboarding
	toastTitle := st.pendingToast
	st.pendingKind = pendingSyncNone
	st.pendingDir = ""
	st.pendingFromOnboarding = false
	st.pendingToast = ""
	syncCtrlMu.Unlock()

	if kind == pendingSyncConfigure {
		if fromOnboarding {
			a.applyOnboardingSyncDir(dir)
		} else {
			a.applySettingsSyncDir(dir, toastTitle)
		}
	}
}

func parseSyncConflictEventID(evID string) (count int, noteIDs []string) {
	if !strings.HasPrefix(evID, "sync:conflict:") {
		return 0, nil
	}
	rest := strings.TrimPrefix(evID, "sync:conflict:")
	parts := strings.SplitN(rest, ":", 2)
	if n, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil && n > 0 {
		count = n
	}
	if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		for _, raw := range strings.Split(parts[1], ",") {
			if id := strings.TrimSpace(raw); id != "" {
				noteIDs = append(noteIDs, id)
			}
		}
	}
	return count, noteIDs
}

func (a *App) showSyncConflictToast(count int, conflictNoteIDs []string) {
	a.recordRecentSyncConflicts(conflictNoteIDs)
	a.mu.Lock()
	activeID := a.activeNoteID
	a.mu.Unlock()

	targetID := ""
	if activeID != "" {
		for _, cid := range conflictNoteIDs {
			if cid == activeID {
				targetID = activeID
				break
			}
		}
	}
	if targetID == "" && len(conflictNoteIDs) > 0 {
		targetID = conflictNoteIDs[0]
	}
	if targetID == "" {
		targetID = activeID
	}

	title := "Sync conflict copy saved"
	if count > 1 {
		title = fmt.Sprintf("%d sync conflict copies saved", count)
	}
	t := design.NewToast(design.ToastInfo, title)
	t.Description("Your previous version was preserved in Version History.")
	if targetID != "" {
		noteID := targetID
		t.Action("History", func() {
			a.OpenNote(noteID)
			a.OpenHistory(noteID)
		})
	}
	a.toaster.Show(t)
	if a.st != nil {
		a.st.Invalidate()
	}
}

// formatSettingsSyncPillLabel returns a calm, jargon-free status pill label for a connected
// Sync folder in Settings (hiding outbox counts and stale relative timestamps).
func formatSettingsSyncPillLabel(st syncfolder.SyncStatus) string {
	if st.State == syncfolder.StateLocked || st.Locked {
		return "Locked"
	}
	switch st.State {
	case syncfolder.StateError:
		return "Sync error"
	case syncfolder.StateSyncing:
		return "Syncing…"
	default:
		return "Encrypted"
	}
}

// formatSettingsSyncInlineDetail formats concise secondary status metadata displayed inline
// beside the sync folder path subtext in Settings (paused, pending count, or relative sync time).
func formatSettingsSyncInlineDetail(st syncfolder.SyncStatus, paused bool, now time.Time) string {
	if !st.Enabled || st.State == syncfolder.StateLocked || st.Locked {
		return ""
	}
	if paused {
		if st.PendingOps == 1 {
			return "Paused · 1 pending change"
		}
		if st.PendingOps > 1 {
			return fmt.Sprintf("Paused · %d pending changes", st.PendingOps)
		}
		return "Paused"
	}
	if st.State == syncfolder.StateSyncing {
		return "Syncing…"
	}
	if st.PendingOps == 1 {
		return "1 pending change"
	}
	if st.PendingOps > 1 {
		return fmt.Sprintf("%d pending changes", st.PendingOps)
	}
	if st.LastSyncedAt > 0 {
		return "Synced " + formatSyncRelativeTime(time.UnixMilli(st.LastSyncedAt), now)
	}
	return ""
}

func formatSyncStatusLabel(st syncfolder.SyncStatus, now time.Time) string {
	if !st.Enabled {
		return "Local only"
	}
	if st.State == syncfolder.StateLocked || st.Locked {
		if st.PendingOps > 0 {
			return fmt.Sprintf("Locked · %d pending", st.PendingOps)
		}
		return "Locked"
	}
	switch st.State {
	case syncfolder.StateSyncing:
		return "Syncing…"
	case syncfolder.StateError:
		return "Sync error"
	default:
		if st.PendingOps > 0 {
			if st.PendingOps == 1 {
				return "Pending sync · 1 change"
			}
			return fmt.Sprintf("Pending sync · %d changes", st.PendingOps)
		}
		if st.LastSyncedAt > 0 {
			return "Synced · " + formatSyncRelativeTime(time.UnixMilli(st.LastSyncedAt), now)
		}
		return "Connected"
	}
}

func formatSyncRelativeTime(t, now time.Time) string {
	if t.IsZero() {
		return "just now"
	}
	d := now.Sub(t)
	if d < 45*time.Second {
		return "just now"
	}
	if d < time.Hour {
		mins := int(d.Minutes())
		if mins < 1 {
			mins = 1
		}
		return fmt.Sprintf("%dm ago", mins)
	}
	if d < 24*time.Hour {
		hrs := int(d.Hours())
		return fmt.Sprintf("%dh ago", hrs)
	}
	days := int(d.Hours() / 24)
	if days == 1 {
		return "yesterday"
	}
	return fmt.Sprintf("%dd ago", days)
}

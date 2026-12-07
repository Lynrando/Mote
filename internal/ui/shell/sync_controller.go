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
)

type pendingSyncActionKind uint8

const (
	pendingSyncNone pendingSyncActionKind = iota
	pendingSyncConfigure
)

type syncUIState struct {
	mgr *syncfolder.Manager

	localMigrator      func() (string, error)
	saveRecoveryFileFn func(defaultPath string) (string, error)

	cachedDiskDir     string
	cachedDiskStatus  syncfolder.SyncStatus
	cachedDiskAt      time.Time
	cachedMgrVer      uint64
	cachedMgrStatus   syncfolder.SyncStatus
	cachedMgrAt       time.Time
	cachedMgrPtr      *syncfolder.Manager

	pendingKind           pendingSyncActionKind
	pendingDir            string
	pendingFromOnboarding bool
	pendingToast          string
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
	st.mgr = mgr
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

// SyncStatus returns the current Sync Folder status snapshot.
// Caches SQLite/disk status probes per workspace snapshot version (with 1s TTL) so
// 120fps desktop render frames never stall on disk or SQLite I/O.
func (a *App) SyncStatus() syncfolder.SyncStatus {
	st := a.syncCtrl()
	now := time.Now()
	var snapVer uint64
	if a != nil && a.st != nil {
		snapVer = a.st.SnapshotVersion()
	}
	if mgr := a.SyncManager(); mgr != nil {
		syncCtrlMu.Lock()
		if st.cachedMgrPtr == mgr && st.cachedMgrVer == snapVer && !st.cachedMgrAt.IsZero() && now.Sub(st.cachedMgrAt) < time.Second {
			res := st.cachedMgrStatus
			syncCtrlMu.Unlock()
			return res
		}
		syncCtrlMu.Unlock()

		res := mgr.Status()
		syncCtrlMu.Lock()
		st.cachedMgrPtr = mgr
		st.cachedMgrVer = snapVer
		st.cachedMgrStatus = res
		st.cachedMgrAt = now
		syncCtrlMu.Unlock()
		return res
	}
	dataDir := ""
	if a != nil {
		dataDir = a.ActiveOrProposedDataDir()
	}
	syncCtrlMu.Lock()
	if st.cachedDiskDir == dataDir && st.cachedMgrVer == snapVer && !st.cachedDiskAt.IsZero() && now.Sub(st.cachedDiskAt) < time.Second {
		res := st.cachedDiskStatus
		syncCtrlMu.Unlock()
		return res
	}
	syncCtrlMu.Unlock()

	res := syncfolder.StatusFromConfig(dataDir)
	syncCtrlMu.Lock()
	st.cachedDiskDir = dataDir
	st.cachedMgrVer = snapVer
	st.cachedDiskStatus = res
	st.cachedDiskAt = now
	syncCtrlMu.Unlock()
	return res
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
	defer a.invalidateSyncStatusCache()
	if mgr := a.SyncManager(); mgr != nil {
		if err := mgr.AcknowledgeRecoveryKey(); err != nil {
			return err
		}
		if a.st != nil {
			a.st.Invalidate()
		}
		return nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	if err := syncfolder.AcknowledgeDiskRecoveryKey(dataDir); err != nil {
		return err
	}
	a.invalidateSyncStatusCache()
	if a.st != nil {
		a.st.Invalidate()
	}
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
	defer a.invalidateSyncStatusCache()
	clean := strings.TrimSpace(rawDir)
	if clean == "" {
		return "", "", nil, fmt.Errorf("sync folder path cannot be empty")
	}
	cred := syncfolder.AutoCredential(credential)
	if mgr := a.SyncManager(); mgr != nil {
		rep, err := mgr.ReconfigureWithCredential(context.Background(), clean, cred)
		recKey := ""
		if rep != nil {
			recKey = rep.RecoveryKey
		}
		if err != nil {
			if a.st != nil {
				a.st.Invalidate()
			}
			return mgr.SyncDir(), recKey, rep, err
		}
		if a.st != nil {
			if rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
				a.st.ClearBitmapCache()
				_ = a.st.Refresh(context.Background())
			}
			a.st.Invalidate()
		}
		return mgr.SyncDir(), recKey, rep, nil
	}

	dataDir := a.ActiveOrProposedDataDir()
	savedDir, recKey, err := syncfolder.ConfigureDiskSyncWithCredential(context.Background(), dataDir, clean, cred, nil)
	if err != nil {
		return "", "", nil, err
	}
	a.invalidateSyncStatusCache()
	if a.st != nil {
		a.st.Invalidate()
	}
	return savedDir, recKey, nil, nil
}

// UnlockSync unlocks the currently configured encrypted Sync Folder using a passphrase or recovery key.
func (a *App) UnlockSync(credential string) (*syncfolder.SyncReport, error) {
	defer a.invalidateSyncStatusCache()
	cred := syncfolder.AutoCredential(credential)
	if mgr := a.SyncManager(); mgr != nil {
		rep, err := mgr.Unlock(context.Background(), cred)
		if err != nil {
			return nil, err
		}
		if a.st != nil {
			if rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
				a.st.ClearBitmapCache()
				_ = a.st.Refresh(context.Background())
			}
			a.st.Invalidate()
		}
		return rep, nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	if err := syncfolder.UnlockDiskSyncWithCredential(context.Background(), dataDir, cred); err != nil {
		return nil, err
	}
	a.invalidateSyncStatusCache()
	if a.st != nil {
		a.st.Invalidate()
	}
	return nil, nil
}

// LockSync removes the cached local VEK on this machine and pauses Sync Folder push/pull
// while keeping local SQLite editing and outbox queueing active.
func (a *App) LockSync() error {
	defer a.invalidateSyncStatusCache()
	if mgr := a.SyncManager(); mgr != nil {
		if err := mgr.Lock(context.Background()); err != nil {
			return err
		}
		if a.st != nil {
			a.st.Invalidate()
		}
		return nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	if err := syncfolder.LockDiskSync(dataDir); err != nil {
		return err
	}
	a.invalidateSyncStatusCache()
	if a.st != nil {
		a.st.Invalidate()
	}
	return nil
}

// ChangeSyncPassphrase re-wraps the vault master key in manifest.json in O(1) without re-uploading data.
func (a *App) ChangeSyncPassphrase(newPassphrase string, rotateRecovery bool) (string, error) {
	defer a.invalidateSyncStatusCache()
	if mgr := a.SyncManager(); mgr != nil {
		recKey, err := mgr.ChangePassphrase(context.Background(), newPassphrase, rotateRecovery)
		if err != nil {
			return "", err
		}
		if a.st != nil {
			a.st.Invalidate()
		}
		return recKey, nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	recKey, err := syncfolder.ChangeDiskSyncPassphrase(context.Background(), dataDir, newPassphrase, rotateRecovery, nil)
	if err != nil {
		return "", err
	}
	a.invalidateSyncStatusCache()
	if a.st != nil {
		a.st.Invalidate()
	}
	return recKey, nil
}

// DisconnectSync disables Sync Folder synchronization and returns to local-only mode without deleting any data.
func (a *App) DisconnectSync() error {
	defer a.invalidateSyncStatusCache()
	if mgr := a.SyncManager(); mgr != nil {
		if err := mgr.Disconnect(context.Background()); err != nil {
			return err
		}
		if a.st != nil {
			a.st.Invalidate()
		}
		return nil
	}
	dataDir := a.ActiveOrProposedDataDir()
	if _, err := config.SaveSyncConfig(dataDir, config.SyncConfig{
		SyncDir: "",
		Enabled: false,
	}); err != nil {
		return err
	}
	a.invalidateSyncStatusCache()
	if a.st != nil {
		a.st.Invalidate()
	}
	return nil
}

// SyncInBackground initiates a silent, non-blocking sync pass when an unlocked sync folder is
// active (e.g. when opening Settings). It refreshes the UI when remote changes arrive and surfaces
// conflict toasts, without showing noisy "Sync complete" toasts during normal automatic sync.
func (a *App) SyncInBackground() {
	mgr := a.SyncManager()
	if mgr == nil || !mgr.Enabled() || mgr.Locked() {
		return
	}
	go func() {
		rep, err := mgr.SyncNow(context.Background())
		if err != nil {
			if a.st != nil {
				a.st.Invalidate()
			}
			return
		}
		if a.st != nil {
			if rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
				a.st.ClearBitmapCache()
				a.st.RefreshAsync()
			}
			a.st.Invalidate()
		}
		if rep != nil && rep.ConflictsSaved > 0 {
			a.showSyncConflictToast(rep.ConflictsSaved, rep.ConflictNoteIDs)
		}
	}()
}

// TriggerSyncNow initiates an immediate synchronization pass in the background and surfaces honest status/toasts.
func (a *App) TriggerSyncNow() {
	mgr := a.SyncManager()
	if mgr == nil || !mgr.Enabled() {
		a.ToastInfo("Sync folder not configured", "Choose a sync folder first.")
		return
	}
	go func() {
		mgr.InvalidateBlobCache()
		rep, err := mgr.SyncNow(context.Background())
		if err != nil {
			a.ToastError("Sync failed", err.Error())
			return
		}
		if a.st != nil {
			if rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
				a.st.ClearBitmapCache()
				a.st.RefreshAsync()
			}
			a.st.Invalidate()
		}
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

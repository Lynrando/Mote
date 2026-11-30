package shell

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/syncfolder"
)

type pendingSyncActionKind uint8

const (
	pendingSyncNone pendingSyncActionKind = iota
	pendingSyncConfigure
	pendingSyncDisconnect
)

type syncUIState struct {
	mgr *syncfolder.Manager

	pendingKind     pendingSyncActionKind
	pendingDir      string
	pendingKeepOpen bool
	pendingToast    string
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

// SyncStatus returns the current Sync Folder status snapshot.
// Falls back cleanly to reading <data_dir>/sync.json when no live sync manager is attached.
func (a *App) SyncStatus() syncfolder.SyncStatus {
	if mgr := a.SyncManager(); mgr != nil {
		return mgr.Status()
	}
	dataDir := ""
	if a != nil {
		dataDir = a.ActiveOrProposedDataDir()
	}
	cfg := config.LoadSyncConfig(dataDir)
	status := syncfolder.SyncStatus{
		Enabled:      cfg.Enabled,
		SyncDir:      cfg.SyncDir,
		LocalDataDir: dataDir,
		State:        syncfolder.StateDisabled,
	}
	if cfg.Enabled {
		status.State = syncfolder.StateIdle
	}
	return status
}

// ConfigureSyncDir connects or switches the Sync Folder live without moving local SQLite (~/.mote).
func (a *App) ConfigureSyncDir(rawDir string) (string, *syncfolder.SyncReport, error) {
	clean := strings.TrimSpace(rawDir)
	if clean == "" {
		return "", nil, fmt.Errorf("sync folder path cannot be empty")
	}
	if mgr := a.SyncManager(); mgr != nil {
		rep, err := mgr.Reconfigure(context.Background(), clean)
		if err != nil {
			return "", nil, err
		}
		if a.st != nil {
			if rep != nil && (rep.PulledOps > 0 || rep.BlobsPulled > 0) {
				a.st.ClearBitmapCache()
				_ = a.st.Refresh(context.Background())
			}
			a.st.Invalidate()
		}
		return mgr.SyncDir(), rep, nil
	}

	dataDir := a.ActiveOrProposedDataDir()
	saved, err := config.SaveSyncConfig(dataDir, config.SyncConfig{
		SyncDir: clean,
		Enabled: true,
	})
	if err != nil {
		return "", nil, err
	}
	if a.st != nil {
		a.st.Invalidate()
	}
	return saved.SyncDir, nil, nil
}

// DisconnectSync disables Sync Folder synchronization and returns to local-only mode without deleting any data.
func (a *App) DisconnectSync() error {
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
	if a.st != nil {
		a.st.Invalidate()
	}
	return nil
}

// TriggerSyncNow initiates an immediate synchronization pass in the background and surfaces honest status/toasts.
func (a *App) TriggerSyncNow() {
	mgr := a.SyncManager()
	if mgr == nil || !mgr.Enabled() {
		a.ToastInfo("Sync folder not configured", "Choose a sync folder first.")
		return
	}
	go func() {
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
			a.ToastInfo("Sync complete", fmt.Sprintf("%d conflict copy saved to note history", rep.ConflictsSaved))
			return
		}
		a.ToastSuccess("Sync complete")
	}()
}

func (a *App) queueSyncConfigureFromBackground(rawDir string, keepOnboarding bool, toastTitle string) {
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	st.pendingKind = pendingSyncConfigure
	st.pendingDir = rawDir
	st.pendingKeepOpen = keepOnboarding
	st.pendingToast = toastTitle
	syncCtrlMu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

func (a *App) applyPendingSyncAction() {
	st := a.syncCtrl()
	syncCtrlMu.Lock()
	kind := st.pendingKind
	dir := st.pendingDir
	keepOpen := st.pendingKeepOpen
	toastTitle := st.pendingToast
	st.pendingKind = pendingSyncNone
	st.pendingDir = ""
	st.pendingKeepOpen = false
	st.pendingToast = ""
	syncCtrlMu.Unlock()

	switch kind {
	case pendingSyncConfigure:
		if keepOpen {
			a.applyOnboardingSyncDir(dir)
		} else {
			a.applySettingsSyncDir(dir, toastTitle)
		}
	case pendingSyncDisconnect:
		if err := a.DisconnectSync(); err != nil {
			a.ToastError("Failed to disconnect sync folder", err.Error())
		} else {
			a.ToastSuccess("Sync folder disconnected", "Notes stay stored locally.")
		}
	}
}

func formatSyncStatusLabel(st syncfolder.SyncStatus, now time.Time) string {
	if !st.Enabled {
		return "Local only"
	}
	switch st.State {
	case syncfolder.StateSyncing:
		return "Syncing…"
	case syncfolder.StateError:
		return "Sync error"
	default:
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

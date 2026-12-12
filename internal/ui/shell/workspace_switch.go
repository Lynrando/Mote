package shell

import (
	"strings"
	"sync"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/state"
)

// WorkspaceSwitchOptions controls how the host desktop session activates a deferred
// workspace or live hot-swaps the active workspace to a different Data Folder.
type WorkspaceSwitchOptions struct {
	// MarkOnboardingCompleted persists OnboardingCompleted=true in the target folder's
	// ui_prefs.json after opening (used when switching from Settings or skipping Onboarding).
	MarkOnboardingCompleted bool
	// KeepOnboardingOpen preserves the active Onboarding flow after switching (used when
	// advancing from Onboarding Step 1 to Step 2 or switching folders during Onboarding).
	KeepOnboardingOpen bool
	// OverrideQuickNoteHotkey, when non-nil, overrides the target workspace's QuickNoteHotkey
	// and persists it into <target>/desktop.json (used for hotkeys recorded on Step 1 before
	// workspace materialization).
	OverrideQuickNoteHotkey *string
	// SyncDirSet, when true, configures (non-empty SyncDir) or disconnects (empty SyncDir)
	// the encrypted OpLog Sync Folder immediately after opening the local SQLite database.
	SyncDirSet     bool
	SyncDir        string
	SyncPassphrase string
}

// WorkspaceSwitcherFunc activates a deferred workspace or hot-swaps the running workspace
// to targetDir without restarting the desktop process.
type WorkspaceSwitcherFunc func(targetDir string, opts WorkspaceSwitchOptions) (string, error)

type workspaceCoordState struct {
	switcher        WorkspaceSwitcherFunc
	proposedDataDir string

	// Pending switch queued from background native file-dialog goroutines so
	// flush/rebind/UI reset always execute safely on the MainView UI thread.
	pendingSwitch      bool
	pendingSwitchDir   string
	pendingSwitchOpts  WorkspaceSwitchOptions
	pendingSwitchToast string
	pendingRecordVault bool
}

var (
	workspaceCoordMu  sync.Mutex
	workspaceCoordMap = make(map[*App]*workspaceCoordState)
)

func (a *App) workspaceCoord() *workspaceCoordState {
	workspaceCoordMu.Lock()
	defer workspaceCoordMu.Unlock()
	st, ok := workspaceCoordMap[a]
	if !ok {
		st = &workspaceCoordState{}
		workspaceCoordMap[a] = st
	}
	return st
}

// SetWorkspaceSwitcher registers the live workspace activation/hot-swap callback
// provided by the desktop session coordinator.
func (a *App) SetWorkspaceSwitcher(fn WorkspaceSwitcherFunc) {
	if a == nil {
		return
	}
	st := a.workspaceCoord()
	workspaceCoordMu.Lock()
	st.switcher = fn
	workspaceCoordMu.Unlock()
}

// HasWorkspaceSwitcher reports whether a live workspace switcher has been wired.
func (a *App) HasWorkspaceSwitcher() bool {
	if a == nil {
		return false
	}
	st := a.workspaceCoord()
	workspaceCoordMu.Lock()
	ok := st.switcher != nil
	workspaceCoordMu.Unlock()
	return ok
}

// SetProposedDataDir sets the default proposed Data Folder path shown on Onboarding Step 1
// while the workspace is deferred (before anything is materialized on disk).
func (a *App) SetProposedDataDir(dir string) {
	if a == nil {
		return
	}
	st := a.workspaceCoord()
	workspaceCoordMu.Lock()
	st.proposedDataDir = strings.TrimSpace(dir)
	workspaceCoordMu.Unlock()
}

// IsWorkspaceDeferred reports whether the app is currently running in clean first-run
// deferred mode (no SQLite store or Data Folder materialized on disk yet).
func (a *App) IsWorkspaceDeferred() bool {
	if a == nil || a.st == nil {
		return false
	}
	return a.st.NoteOps() == nil && strings.TrimSpace(a.st.DataDir()) == ""
}

// ActiveOrProposedDataDir returns the active local workspace DataDir if materialized, or the
// proposed local Data Folder path (~/.mote by default) when deferred.
func (a *App) ActiveOrProposedDataDir() string {
	if a != nil && a.st != nil {
		if active := strings.TrimSpace(a.st.DataDir()); active != "" {
			return active
		}
	}
	if a != nil {
		wc := a.workspaceCoord()
		workspaceCoordMu.Lock()
		proposed := strings.TrimSpace(wc.proposedDataDir)
		workspaceCoordMu.Unlock()
		if proposed != "" {
			return proposed
		}
	}
	return config.DefaultDataDir()
}

func (a *App) applyPendingWorkspaceSwitch() {
	wc := a.workspaceCoord()
	workspaceCoordMu.Lock()
	if !wc.pendingSwitch {
		workspaceCoordMu.Unlock()
		return
	}
	dir := wc.pendingSwitchDir
	opts := wc.pendingSwitchOpts
	toastTitle := wc.pendingSwitchToast
	recordVault := wc.pendingRecordVault
	wc.pendingSwitch = false
	wc.pendingSwitchDir = ""
	wc.pendingSwitchOpts = WorkspaceSwitchOptions{}
	wc.pendingSwitchToast = ""
	wc.pendingRecordVault = false
	workspaceCoordMu.Unlock()

	if recordVault {
		_, _ = a.SwitchToVault(dir)
		return
	}

	savedDir, err := a.switchWorkspaceLive(dir, opts)
	if err != nil {
		a.ToastError("Failed to switch data folder", err.Error())
		return
	}
	if toastTitle == "" {
		toastTitle = "Switched data folder"
	}
	a.ToastSuccess(toastTitle, compactOnboardingPath(savedDir))
}

func (a *App) switchWorkspaceLive(targetDir string, opts WorkspaceSwitchOptions) (string, error) {
	wc := a.workspaceCoord()
	workspaceCoordMu.Lock()
	fn := wc.switcher
	workspaceCoordMu.Unlock()

	if fn != nil {
		return fn(targetDir, opts)
	}
	return config.SaveBootstrapDataDir(targetDir)
}

// EnsureWorkspaceActive materializes a deferred first-run workspace on demand (for example,
// when the user clicks "Save to Mote" in an External Markdown window before finishing Onboarding).
func (a *App) EnsureWorkspaceActive() error {
	if !a.IsWorkspaceDeferred() || !a.HasWorkspaceSwitcher() {
		return nil
	}
	opts, clearStaged := a.stagedOnboardingSwitchOpts(a.shouldShowOnboarding())
	_, err := a.switchWorkspaceLive(a.ActiveOrProposedDataDir(), opts)
	if err == nil {
		clearStaged()
	}
	return err
}

// FlushBeforeWorkspaceSwitch flushes all pending edits across the main editor, Side-Peek,
// template editor, standalone/modal whiteboards, and open Pinned Note sessions before
// tearing down the current workspace stack.
func (a *App) FlushBeforeWorkspaceSwitch() {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	pinned := make([]*PinnedNoteSession, 0, len(a.pinnedSessions))
	for sess := range a.pinnedSessions {
		pinned = append(pinned, sess)
	}
	a.mu.Unlock()

	a.StopMainMediaPreview()
	a.exitWhiteboardPresentationChromeIfActive()
	a.flushActiveNote()
	_ = a.drainPendingSwitchSaves("")
	_ = a.FlushSplitView()
	a.flushPeekNote()
	a.flushTemplateEditor()
	a.FlushQuickNoteDraft()
	if a.wbHandle != nil {
		_ = a.wbHandle.FlushSave()
	}
	if a.wbModalHandle != nil {
		_ = a.wbModalHandle.FlushSave()
	}
	for _, sess := range pinned {
		if sess != nil {
			sess.Flush()
		}
	}
}

// ResetAfterWorkspaceSwitch clears all transient per-workspace UI state after AppState has
// been rebound to a newly activated or switched workspace.
func (a *App) ResetAfterWorkspaceSwitch(keepOnboarding bool) {
	if a == nil {
		return
	}

	a.StopMainMediaPreview()
	a.exitWhiteboardPresentationChromeIfActive()
	a.closeAllMenus()
	a.closeNoteTagEditor()
	a.closeHistory()
	a.CloseCommentsDrawer()
	a.resetSplitStateOnly()
	a.resetGraphViewState()
	a.CloseVaultSwitcher()

	a.mu.Lock()
	if a.noteSaveTimer != nil {
		a.noteSaveTimer.Stop()
		a.noteSaveTimer = nil
	}
	a.activeNoteID = ""
	a.activeNote = nil
	a.noteTitle = ""
	a.noteLastSavedTitle = ""
	a.noteLastSavedJSON = nil
	a.notePendingTitle = ""
	a.notePendingJSON = nil
	a.noteSavingTitle = ""
	a.noteSavingJSON = nil
	a.noteDirty = false
	a.noteSaving = false
	a.noteSavingCount = 0
	a.blankNoteCacheID = ""
	a.blankNoteCacheVer = 0
	a.blankNoteCacheExtVer = 0
	a.blankNoteCacheEmpty = false
	a.noteScrollHeading = ""
	a.noteBacklinks = nil
	a.noteBacklinksID = ""
	a.extReloadNote = nil
	a.noteFocusRequest = false
	a.noteFocusBodyRequest = false
	a.ephemeralBlankNoteID = ""
	a.ephemeralBlankWBID = ""
	a.ephemeralBlankColID = ""
	a.inlineCreateFolderActive = false
	a.inlineCreateFolderParentID = nil
	a.inlineCreateFolderText = ""
	a.inlineCreateFolderFocus = false
	if a.sidebarHoverCloseTimer != nil {
		a.sidebarHoverCloseTimer.Stop()
		a.sidebarHoverCloseTimer = nil
	}
	a.sidebarHoverCloseGen++
	a.sidebarHoverOpen = false
	a.sidebarSuppressHoverUntilLeave = false

	a.wbID = ""
	a.wbTitle = ""
	a.wbPinned = false
	a.wbSavingCount = 0
	clear(a.embeddedWBs)
	clear(a.wbNoteEditors)
	clear(a.wbThumbCache)
	clear(a.wbThumbFailed)
	a.wbSummaryCache = nil
	a.wbSummaryCacheVer = 0
	a.wbModalOpen = false
	a.wbModalID = ""
	a.wbModalTitle = ""
	a.wbModalHandle = nil

	clear(a.folderOpen)
	a.selectedFolderID = ""
	a.sbTreeFilter = ""
	a.inlineRenameKind = rowMenuNone
	a.inlineRenameID = ""
	a.inlineRenameText = ""
	a.inlineRenameFocus = false

	a.activeNoteComments = nil
	a.activeNoteCommentsID = ""
	a.peekNoteComments = nil
	a.peekNoteCommentsID = ""
	a.noteCommentsVer++
	a.activeCommentThreadID = ""
	a.pageCommentComposerOpen = false
	a.pageCommentNoteID = ""
	a.pageCommentDraft = ""

	a.searchOpen = false
	a.searchQuery = ""
	a.searchLastQuery = ""
	a.searchIndex = 0
	a.searchCacheValid = false
	a.searchCacheItems = nil
	a.searchCacheTruncated = false
	a.confirmDlg = confirmDialogState{}
	a.createFolderOpen = false
	a.renameDlgOpen = false
	a.moveDlgOpen = false
	a.docInfoOpen = false
	a.shortcutsOpen = false

	a.qnDestKind = qnDestHome
	a.qnDestID = ""
	a.qnDestMenuOpen = false
	a.lastNavTarget = state.NavTarget{Kind: state.NavHome}
	a.mu.Unlock()

	a.clearHomeSidebarCaches()
	a.clearNavAndEmbedCaches()
	homeViewStates.Delete(a)
	sidebarViewStates.Delete(a)
	historyDrawerStates.Delete(a)
	cleanupQuickNoteDraftSync(a)
	a.qnTagDraft = ""
	a.applyQuickNoteDraftPayload(quickNoteDraftFile{}, true)
	a.loadQuickNoteDraft()

	if a.noteEditor != nil {
		a.noteEditor.SetDocument("workspace-reset-empty", tiptap.EmptyDocBytes())
	}
	if a.peekEditor != nil {
		a.peekEditor.SetDocument("workspace-reset-peek", tiptap.EmptyDocBytes())
	}
	a.wbHandle = nil

	// Clear collection side-peek / template editor state bound to the old workspace.
	cs := a.colState()
	cs.peekNoteID = ""
	cs.peekDBID = ""
	cs.peekLoadedID = ""
	cs.editingTemplateID = ""
	cs.tplEditDBID = ""
	cs.tplEditLoadedID = ""

	// Sync settings transient UI state to reflect the live active folder cleanly.
	ss := a.settingsUI()
	settingsStateMu.Lock()
	ss.syncDirDraft = ""
	ss.editingSyncDir = false
	ss.syncDirFocus = false
	ss.hotkeyRecording = false
	ss.hotkeyNeedFocus = false
	ss.hotkeyErr = ""
	settingsStateMu.Unlock()

	ob := a.onboardingUI()
	a.probeAndStoreSyncStatus(a.syncCtrl())
	activeSyncDir := strings.TrimSpace(a.SyncStatus().SyncDir)

	if keepOnboarding {
		existingPopulated := a.st != nil && !isFirstRunEmptyWorkspace(a.st.Snapshot(), a.st.Prefs())
		onboardingStateMu.Lock()
		wasExistingSyncVault := ob.syncDirExisting && activeSyncDir != ""
		ob.syncDirOverride = activeSyncDir
		ob.syncDirDraft = activeSyncDir
		ob.editingSyncDir = false
		ob.syncDirSaved = activeSyncDir != ""
		ob.syncDirExisting = wasExistingSyncVault || (existingPopulated && activeSyncDir != "")
		ob.syncDirTouched = false
		ob.hotkeyModified = false
		ob.hotkeyOverrideVal = ""
		if existingPopulated || wasExistingSyncVault {
			ob.seedDemoAllowed = false
			ob.seedDemoEnabled = false
		}
		onboardingStateMu.Unlock()
	} else {
		a.onboardingReplay = false
		a.onboardingDismissed = true
		a.setRoute(RouteHome)
		onboardingStateMu.Lock()
		ob.autoLatched = false
		ob.step = 0
		ob.needsStepFocus = false
		ob.syncDirOverride = ""
		ob.syncDirDraft = ""
		ob.editingSyncDir = false
		ob.syncDirSaved = false
		ob.syncDirExisting = false
		ob.syncDirTouched = false
		ob.hotkeyModified = false
		ob.hotkeyOverrideVal = ""
		ob.seedDemoAllowed = false
		ob.seedDemoEnabled = false
		onboardingStateMu.Unlock()
	}

	if a.st != nil {
		a.st.Invalidate()
	}
}

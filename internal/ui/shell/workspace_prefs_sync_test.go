package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func newPeerStateForFixture(t *testing.T, fx *shellFixture) (*state.AppState, *config.DesktopSettingsStore, string) {
	t.Helper()
	peerDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = peerDir
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("cfg.Finalize: %v", err)
	}
	peerSettings := config.NewDesktopSettingsStore(cfg)
	peerState := state.New(state.Deps{
		DataDir:     peerDir,
		NoteOps:     fx.ops,
		BlobService: fx.blobSvc,
		Broker:      fx.st.Broker(),
		Settings:    peerSettings,
	})
	t.Cleanup(func() { peerState.Close() })
	return peerState, peerSettings, peerDir
}

func TestQuickNoteDraftBidirectionalSync(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	folder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Inbox"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	// 1. Device A creates an unsaved Quick Note draft and flushes -> stored locally AND in workspace_prefs.
	fx.app.qnTitle = "Synced Scratchpad"
	fx.app.setQuickNoteBodyMarkdown("Capture from Mac A")
	fx.app.qnTags = []string{"idea", "sync"}
	fx.app.qnDestKind = qnDestFolder
	fx.app.qnDestID = folder.ID
	fx.app.qnPinned = true
	fx.app.FlushQuickNoteDraft()

	if _, err := os.Stat(filepath.Join(fx.st.DataDir(), quickNoteDraftFilename)); err != nil {
		t.Fatalf("expected local quick_note_draft.json on Device A: %v", err)
	}
	prefs, err := fx.ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	row, ok := prefs[model.PrefKeyQuickNoteDraft]
	if !ok || !strings.Contains(row.ValueJSON, "Synced Scratchpad") {
		t.Fatalf("expected quick_note_draft row in workspace_prefs, got ok=%v row=%+v", ok, row)
	}

	// 2. Device B starts with an empty local dir -> NewApp restores draft from workspace_prefs & mirrors to disk.
	stB, _, dirB := newPeerStateForFixture(t, fx)
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB.Refresh: %v", err)
	}
	appB := NewApp(stB)
	defer appB.Close()

	if appB.qnTitle != "Synced Scratchpad" ||
		!strings.Contains(appB.qnPlainText, "Capture from Mac A") ||
		len(appB.qnTags) != 2 ||
		appB.qnDestKind != qnDestFolder ||
		appB.qnDestID != folder.ID ||
		!appB.qnPinned {
		t.Fatalf("Device B failed to restore synced draft: title=%q body=%q tags=%v dest=%d/%q pinned=%v",
			appB.qnTitle, appB.qnPlainText, appB.qnTags, appB.qnDestKind, appB.qnDestID, appB.qnPinned)
	}
	if _, err := os.Stat(filepath.Join(dirB, quickNoteDraftFilename)); err != nil {
		t.Fatalf("expected mirrored quick_note_draft.json on Device B: %v", err)
	}

	// 3. Remote update arrives with newer UpdatedAt -> Device B's QuickNoteView reconciles cleanly when idle.
	newerPayload := quickNoteDraftFile{
		Title:       "Updated on Mac A",
		ContentJSON: tiptap.MarkdownToDocBytes("Fresh paragraph from Mac A"),
		Tags:        []string{"updated"},
	}
	newerJSON := canonicalQuickNoteDraftJSON(newerPayload)
	futureTS := time.Now().UnixMilli() + 5000
	if _, err := fx.ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyQuickNoteDraft, ValueJSON: newerJSON, UpdatedAt: futureTS},
	}, nil); err != nil {
		t.Fatalf("ApplyWorkspacePrefChanges newer draft: %v", err)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB.Refresh newer: %v", err)
	}
	ttB := ui.NewTesterWith(appB.QuickNoteView, 520, 400, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttB.Frame()
	if appB.qnTitle != "Updated on Mac A" || !strings.Contains(appB.qnPlainText, "Fresh paragraph from Mac A") {
		t.Fatalf("Device B did not reconcile newer remote draft: title=%q body=%q", appB.qnTitle, appB.qnPlainText)
	}

	// 4. While Device B holds active unsaved local typing, remote update must NOT clobber it.
	appB.qnTitle = "Typing Live on Mac B"
	appB.scheduleQuickNoteDraftSync(nil)
	evenNewer := canonicalQuickNoteDraftJSON(quickNoteDraftFile{Title: "Competing Remote Draft"})
	if _, err := fx.ops.ApplyWorkspacePrefChanges(ctx, []model.WorkspacePref{
		{Key: model.PrefKeyQuickNoteDraft, ValueJSON: evenNewer, UpdatedAt: futureTS + 5000},
	}, nil); err != nil {
		t.Fatalf("ApplyWorkspacePrefChanges competing: %v", err)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB.Refresh competing: %v", err)
	}
	ttB.Frame()
	if appB.qnTitle != "Typing Live on Mac B" {
		t.Fatalf("remote update clobbered active local typing: got %q", appB.qnTitle)
	}
	// Cancel/flush Device B's edit so it becomes clean again before testing clear.
	appB.FlushQuickNoteDraft()

	// 5. Saving Quick Note on Device A clears both local file and workspace_prefs row.
	created, saved := fx.app.saveQuickNote(false)
	if !saved || created == nil {
		t.Fatal("expected saveQuickNote on Device A to succeed")
	}
	if _, err := os.Stat(filepath.Join(fx.st.DataDir(), quickNoteDraftFilename)); !os.IsNotExist(err) {
		t.Fatalf("expected Device A draft file removed after save, err=%v", err)
	}
	prefs, err = fx.ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs after save: %v", err)
	}
	if _, exists := prefs[model.PrefKeyQuickNoteDraft]; exists {
		t.Fatalf("expected quick_note_draft removed from workspace_prefs after save, got %+v", prefs[model.PrefKeyQuickNoteDraft])
	}

	// 6. Device B observes remote clear and resets its clean draft + removes its local draft file.
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB.Refresh after clear: %v", err)
	}
	ttB.Frame()
	if appB.qnTitle != "" || strings.TrimSpace(appB.qnPlainText) != "" || len(appB.qnTags) != 0 {
		t.Fatalf("expected Device B draft cleared after remote save, got title=%q body=%q tags=%v",
			appB.qnTitle, appB.qnPlainText, appB.qnTags)
	}
	if _, err := os.Stat(filepath.Join(dirB, quickNoteDraftFilename)); !os.IsNotExist(err) {
		t.Fatalf("expected Device B draft file removed after remote clear, err=%v", err)
	}

	// 7. A fresh Device C loads an empty draft (also verifying snapshot.Version==0 ListWorkspacePrefs path).
	stC, _, _ := newPeerStateForFixture(t, fx)
	appC := NewApp(stC)
	defer appC.Close()
	if appC.qnTitle != "" || strings.TrimSpace(appC.qnPlainText) != "" {
		t.Fatalf("expected fresh Device C draft empty, got title=%q body=%q", appC.qnTitle, appC.qnPlainText)
	}
}

func TestQuickNoteDraftUpgradeSeedAndTimestampPrecedence(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// 1. Pre-existing local quick_note_draft.json with empty DB -> seeded once on NewApp.
	stSeed, _, dirSeed := newPeerStateForFixture(t, fx)
	legacyRaw, err := json.Marshal(quickNoteDraftFile{
		Title:       "Legacy Pre-Upgrade Draft",
		ContentJSON: tiptap.MarkdownToDocBytes("Keep me synced"),
		UpdatedAt:   1_700_000_000_000,
	})
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dirSeed, quickNoteDraftFilename), legacyRaw, 0o600); err != nil {
		t.Fatalf("write legacy draft: %v", err)
	}
	appSeed := NewApp(stSeed)
	defer appSeed.Close()
	if appSeed.qnTitle != "Legacy Pre-Upgrade Draft" {
		t.Fatalf("expected legacy draft loaded, got %q", appSeed.qnTitle)
	}
	prefs, err := fx.ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	if got := prefs[model.PrefKeyQuickNoteDraft]; !strings.Contains(got.ValueJSON, "Legacy Pre-Upgrade Draft") {
		t.Fatalf("expected legacy draft seeded into workspace_prefs, got %+v", got)
	}

	// 2. Peer with OLDER local draft -> newer remote draft wins.
	stOlder, _, dirOlder := newPeerStateForFixture(t, fx)
	olderRaw, _ := json.Marshal(quickNoteDraftFile{
		Title:     "Stale Local Draft",
		UpdatedAt: 1_600_000_000_000,
	})
	if err := os.WriteFile(filepath.Join(dirOlder, quickNoteDraftFilename), olderRaw, 0o600); err != nil {
		t.Fatalf("write older draft: %v", err)
	}
	appOlder := NewApp(stOlder)
	defer appOlder.Close()
	if appOlder.qnTitle != "Legacy Pre-Upgrade Draft" {
		t.Fatalf("expected newer remote draft to win over stale local draft, got %q", appOlder.qnTitle)
	}

	// 3. Peer with NEWER local draft -> local wins and pushes to workspace_prefs.
	stNewer, _, dirNewer := newPeerStateForFixture(t, fx)
	newerRaw, _ := json.Marshal(quickNoteDraftFile{
		Title:     "Brand New Local Draft",
		UpdatedAt: 1_800_000_000_000,
	})
	if err := os.WriteFile(filepath.Join(dirNewer, quickNoteDraftFilename), newerRaw, 0o600); err != nil {
		t.Fatalf("write newer draft: %v", err)
	}
	appNewer := NewApp(stNewer)
	defer appNewer.Close()
	if appNewer.qnTitle != "Brand New Local Draft" {
		t.Fatalf("expected newer local draft to win, got %q", appNewer.qnTitle)
	}
	prefs, err = fx.ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs after newer: %v", err)
	}
	if got := prefs[model.PrefKeyQuickNoteDraft]; !strings.Contains(got.ValueJSON, "Brand New Local Draft") {
		t.Fatalf("expected newer local draft pushed to workspace_prefs, got %+v", got)
	}

	// 4. Clearing a non-empty draft via empty edit + FlushQuickNoteDraft removes workspace_prefs key.
	appNewer.qnTitle = ""
	appNewer.setQuickNoteBodyMarkdown("")
	appNewer.FlushQuickNoteDraft()
	prefs, err = fx.ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs after discard: %v", err)
	}
	if _, exists := prefs[model.PrefKeyQuickNoteDraft]; exists {
		t.Fatalf("expected quick_note_draft deleted after clearing draft, got %+v", prefs[model.PrefKeyQuickNoteDraft])
	}
}

func TestShellShowHiddenInSidebarSyncsToWorkspacePrefs(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	stB, settingsB, _ := newPeerStateForFixture(t, fx)
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB initial Refresh: %v", err)
	}

	if err := fx.app.SetShowHiddenInSidebar(true); err != nil {
		t.Fatalf("SetShowHiddenInSidebar(true): %v", err)
	}
	prefs, err := fx.ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs: %v", err)
	}
	if got := prefs[model.PrefKeyShowHiddenInSidebar].ValueJSON; got != "true" {
		t.Fatalf("workspace_prefs[show_hidden_in_sidebar] = %q, want true", got)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB Refresh after true: %v", err)
	}
	if !stB.Snapshot().DesktopSettings.ShowHiddenInSidebar || !settingsB.Get().ShowHiddenInSidebar {
		t.Fatal("expected peer AppState to receive ShowHiddenInSidebar=true")
	}

	if err := fx.app.SetShowHiddenInSidebar(false); err != nil {
		t.Fatalf("SetShowHiddenInSidebar(false): %v", err)
	}
	prefs, err = fx.ops.ListWorkspacePrefs(ctx)
	if err != nil {
		t.Fatalf("ListWorkspacePrefs after false: %v", err)
	}
	if got := prefs[model.PrefKeyShowHiddenInSidebar].ValueJSON; got != "false" {
		t.Fatalf("workspace_prefs[show_hidden_in_sidebar] = %q, want false", got)
	}
	if err := stB.Refresh(ctx); err != nil {
		t.Fatalf("stB Refresh after false: %v", err)
	}
	if stB.Snapshot().DesktopSettings.ShowHiddenInSidebar || settingsB.Get().ShowHiddenInSidebar {
		t.Fatal("expected peer AppState to receive ShowHiddenInSidebar=false")
	}
}

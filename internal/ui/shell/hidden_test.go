package shell

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestHiddenForegroundZeroLeakAcrossAllSurfaces(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// 1. Seed rich hidden test corpus alongside visible items.
	secretFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Private Vault"})
	if err != nil {
		t.Fatalf("CreateFolder(Private Vault): %v", err)
	}
	// Child note inside Private Vault: favorited (pinned), unique tag, unique body text, and wikilink to fx.richNoteID.
	linkDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"supersecret_xyz_991 ref "},{"type":"noteLink","attrs":{"targetId":"` + fx.richNoteID + `","label":"Mote 原生桌面架构","target":"Mote 原生桌面架构"}}]}]}`)
	salaryNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Salary Sheet",
		ContentJSON: linkDoc,
		FolderID:    &secretFolder.ID,
		Tags:        []string{"confidential"},
		Pinned:      model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote(Salary Sheet): %v", err)
	}

	diaryNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Diary Entry",
		Content: "Midnight thoughts diary_token_884.",
		Pinned:  model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote(Diary Entry): %v", err)
	}

	secretWB, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title: "Secret Blueprint",
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard(Secret Blueprint): %v", err)
	}

	secretCol, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name: "Private CRM",
	})
	if err != nil {
		t.Fatalf("CreateDatabase(Private CRM): %v", err)
	}
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "VIP Client",
		DatabaseID: &secretCol.ID,
	}); err != nil {
		t.Fatalf("CreateNote(VIP Client): %v", err)
	}

	// Visible folder containing one visible note + one directly-hidden child note (tests Folder Hover Peek).
	pubFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Public Parent"})
	if err != nil {
		t.Fatalf("CreateFolder(Public Parent): %v", err)
	}
	if _, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Public Overview",
		Content:  "Safe overview visible everywhere.",
		FolderID: &pubFolder.ID,
	}); err != nil {
		t.Fatalf("CreateNote(Public Overview): %v", err)
	}
	secretSub, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Secret Subnote",
		Content:  "Must never leak in hover peek.",
		FolderID: &pubFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote(Secret Subnote): %v", err)
	}

	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Navigate to Secret Subnote, open a Pinned Note floating session for Diary Entry, then hide all secret items.
	fx.app.OpenNote(secretSub.ID)
	pinnedClosedCount := 0
	var pinnedSess *PinnedNoteSession
	pinnedSess = fx.app.NewPinnedNoteSession(diaryNote.ID, PinnedNoteHooks{
		CloseWindow: func() {
			pinnedClosedCount++
			pinnedSess.Close()
		},
	})
	defer pinnedSess.Close()
	if len(fx.app.snapshotPinnedSessions()) != 1 {
		t.Fatalf("expected 1 pinned desktop session before hide, got %d", len(fx.app.snapshotPinnedSessions()))
	}

	// Hide with one-step App actions + verify ToastUndo on Diary Entry.
	fx.app.HideFolder(secretFolder.ID)
	fx.app.HideWhiteboard(secretWB.ID)
	fx.app.HideCollection(secretCol.ID)
	fx.app.HideNote(secretSub.ID)
	fx.app.toaster = design.NewToaster()
	fx.app.HideNote(diaryNote.ID)

	// 2. Verify Pinned floating window for Diary Entry was immediately closed.
	if got := len(fx.app.snapshotPinnedSessions()); got != 0 || pinnedClosedCount == 0 {
		t.Fatalf("expected pinned floating window auto-closed on HideNote, sessions=%d closedCount=%d", got, pinnedClosedCount)
	}

	// 3. Verify active route escaped Secret Subnote to its visible parent folder ("Public Parent")
	// and NavHistory back does not return to the hidden note.
	cur := fx.st.History().Current()
	if cur.Kind != state.NavFolder || cur.ID != pubFolder.ID {
		t.Fatalf("expected escape to visible parent folder %q, got %+v", pubFolder.ID, cur)
	}
	for fx.app.NavigateBack() {
		if fx.st.History().Current().ID == secretSub.ID {
			t.Fatalf("NavHistory back leaked hidden note %q", secretSub.ID)
		}
	}

	// 4. Verify ToastUndo can restore Diary Entry in 1 click, then hide again.
	fx.app.OpenHome()
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if !tt.HasText("Undo") {
		t.Fatalf("expected Undo toast action after HideNote, texts=%v", tt.Texts())
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo failed: %v", err)
	}
	tt.Frame()
	if _, ok := fx.st.FindNote(diaryNote.ID); !ok {
		t.Fatal("expected Undo toast to restore Diary Entry to foreground")
	}
	// Hide Diary Entry again via backend NoteOps + Refresh (simulating CLI/MCP SSE hide!) while pinned.
	sseClosed := false
	var pinnedSess2 *PinnedNoteSession
	pinnedSess2 = fx.app.NewPinnedNoteSession(diaryNote.ID, PinnedNoteHooks{
		CloseWindow: func() {
			sseClosed = true
			pinnedSess2.Close()
		},
	})
	defer pinnedSess2.Close()
	if _, err := fx.ops.SetNoteHidden(ctx, diaryNote.ID, true); err != nil {
		t.Fatalf("SetNoteHidden via backend: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh after backend hide: %v", err)
	}
	tt.Frame()
	if got := len(fx.app.snapshotPinnedSessions()); got != 0 || !sseClosed {
		t.Fatalf("expected pinned window closed on backend/SSE hide, sessions=%d sseClosed=%v", got, sseClosed)
	}
	pinOpened := false
	fx.app.SetOnPinNoteToDesktop(func(noteID string) { pinOpened = true })
	fx.app.PinNoteToDesktop(diaryNote.ID)
	if pinOpened {
		t.Fatal("expected PinNoteToDesktop to refuse hidden note")
	}
	fx.app.toaster = design.NewToaster()

	// 5. Verify Home + Sidebar + stealth default (ShowHiddenInSidebar=false) leak zero hidden titles or "Hidden".
	fx.app.OpenHome()
	tt.Frame()
	forbidden := []string{
		"Private Vault",
		"Salary Sheet",
		"Diary Entry",
		"Secret Blueprint",
		"Private CRM",
		"VIP Client",
		"Secret Subnote",
		"confidential",
		"Hidden",
	}
	for _, bad := range forbidden {
		if tt.HasText(bad) {
			t.Fatalf("Home/Sidebar leaked %q while hidden (ShowHiddenInSidebar=false); texts=%v", bad, tt.Texts())
		}
	}

	// 6. Verify Folder Hover Peek on "Public Parent" shows "Public Overview" and NEVER "Secret Subnote".
	wsIdx := fx.app.workspaceIdx(fx.st.Snapshot())
	pubNode := wsIdx.tree.ByID[pubFolder.ID]
	if pubNode == nil {
		t.Fatalf("expected visible Public Parent folder in workspace tree")
	}
	peekDocs := wsIdx.peekDocsForFolder(pubNode, 10)
	if len(peekDocs) != 1 || peekDocs[0].Title != "Public Overview" {
		t.Fatalf("expected Folder Hover Peek to contain ONLY 'Public Overview' (never hidden 'Secret Subnote'), got %+v", peekDocs)
	}

	// 7. Verify Global Search (⌘K) returns "No matching results" for hidden titles, body FTS tokens, and hidden-only tags.
	fx.app.searchOpen = true
	tt.Frame()
	for _, q := range []string{"Salary", "supersecret_xyz_991", "Diary", "diary_token_884", "Private Vault", "Secret Blueprint", "Private CRM", "confidential"} {
		fx.app.searchQuery = q
		tt.Frame()
		if !tt.HasText("No matching results") {
			t.Fatalf("⌘K search for hidden query %q expected 'No matching results', got texts=%v", q, tt.Texts())
		}
	}
	fx.app.searchOpen = false
	fx.app.searchQuery = ""

	// 8. Verify Tags view omits hidden-only tag "confidential".
	fx.app.OpenTags()
	tt.Frame()
	if tt.HasText("confidential") {
		t.Fatalf("Tags view leaked hidden-only tag 'confidential'; texts=%v", tt.Texts())
	}

	// 9. Verify Backlinks on fx.richNoteID do NOT leak incoming link from hidden Salary Sheet.
	fx.app.OpenNote(fx.richNoteID)
	tt.Frame()
	tt.Frame()
	if tt.HasText("Salary Sheet") || tt.HasText("supersecret_xyz_991") {
		t.Fatalf("Backlinks panel on visible note leaked hidden Salary Sheet; texts=%v", tt.Texts())
	}

	// 10. Verify Wikilink autocomplete excludes hidden notes.
	deps := fx.app.buildEditorDeps()
	if deps.ListLinkableNotes != nil {
		for _, cand := range deps.ListLinkableNotes() {
			if cand.ID == salaryNote.ID || cand.ID == diaryNote.ID || cand.ID == secretSub.ID {
				t.Fatalf("ListLinkableNotes leaked hidden note: %+v", cand)
			}
		}
	}

	// 11. Verify Quick Note destination picker excludes hidden folders & hidden collections.
	snapNow := fx.st.Snapshot()
	for _, opt := range collectQuickNoteFolderOptions(snapNow) {
		if opt.id == secretFolder.ID || strings.Contains(opt.label, "Private") {
			t.Fatalf("Quick Note folder picker leaked hidden folder: %+v", opt)
		}
	}
	for _, db := range collectQuickNoteCollections(snapNow) {
		if db.ID == secretCol.ID || strings.Contains(db.Name, "Private") {
			t.Fatalf("Quick Note collection picker leaked hidden collection: %+v", db)
		}
	}

	// 12. Verify direct OpenNote(hiddenID) / OpenFolder(hiddenID) is blocked and does not leak into foreground.
	fx.app.OpenNote(salaryNote.ID)
	tt.Frame()
	if fx.st.History().Current().ID == salaryNote.ID {
		t.Fatalf("OpenNote(hiddenID) leaked hidden note into foreground history")
	}
	if !tt.HasText("This note is in Hidden") {
		t.Fatalf("expected 'This note is in Hidden' toast when attempting foreground open; texts=%v", tt.Texts())
	}
}

func TestHiddenSpaceBrowseScopedSearchFilterAndAutoExit(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	defer func() {
		theme.SetDark(false)
		theme.SetSurface(theme.SurfaceGlass)
	}()
	ctx := context.Background()

	// Seed a hidden folder with a child note + a directly-hidden standalone note.
	vaultFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{
		Name:   "Tax Vault",
		Hidden: model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateFolder(Tax Vault): %v", err)
	}
	taxNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "2026 Return",
		Content:  "Confidential tax_filing_code_777 inside vault.",
		FolderID: &vaultFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote(2026 Return): %v", err)
	}
	looseNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Personal Memo",
		Content: "Standalone hidden memo.",
		Hidden:  model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote(Personal Memo): %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Enable stealth sidebar entry (lightweight frontend hiding — zero passcode).
	if err := fx.app.SetShowHiddenInSidebar(true); err != nil {
		t.Fatalf("SetShowHiddenInSidebar(true): %v", err)
	}

	fx.app.OpenHome()
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Sidebar shows quiet "Hidden" entry without exposing hidden item names.
	if !tt.HasText("Hidden") {
		t.Fatalf("expected 'Hidden' row in sidebar when ShowHiddenInSidebar=true; texts=%v", tt.Texts())
	}
	if tt.HasText("Tax Vault") || tt.HasText("Personal Memo") {
		t.Fatalf("sidebar must not expose hidden item names; texts=%v", tt.Texts())
	}

	// Click "Hidden" in sidebar -> opens Hidden Space directly (no passcode screen).
	if err := tt.Click("Hidden"); err != nil {
		t.Fatalf("click sidebar Hidden: %v", err)
	}
	tt.Frame()
	if fx.app.route != RouteHidden {
		t.Fatalf("expected RouteHidden, got route=%v", fx.app.route)
	}
	if !tt.HasText("Tax Vault") || !tt.HasText("Personal Memo") {
		t.Fatalf("expected Hidden root to show Tax Vault & Personal Memo directly; texts=%v", tt.Texts())
	}
	if tt.HasText("Passcode") || tt.HasText("Unlock") || tt.HasText("Lock") {
		t.Fatalf("unexpected passcode/lock UI in lightweight Hidden Space; texts=%v", tt.Texts())
	}

	// Type filter pill narrows to Folders only, then back to All.
	if err := tt.Click("Folders"); err != nil {
		t.Fatalf("click Folders filter pill: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Tax Vault") || tt.HasText("Personal Memo") {
		t.Fatalf("expected Folders filter to show only Tax Vault; texts=%v", tt.Texts())
	}
	if err := tt.Click("All"); err != nil {
		t.Fatalf("click All filter pill: %v", err)
	}
	tt.Frame()

	// Scoped Hidden search finds nested hidden child by FTS body token and NEVER returns visible notes.
	hs := fx.app.hiddenUI()
	hiddenStateMu.Lock()
	hs.searchQuery = "tax_filing_code_777"
	hiddenStateMu.Unlock()
	tt.Frame()
	if !tt.HasText("2026 Return") {
		t.Fatalf("expected scoped Hidden search to find 2026 Return; texts=%v", tt.Texts())
	}
	hiddenStateMu.Lock()
	hs.searchQuery = "GPU 渲染引擎" // visible note title must NOT appear in Hidden-scoped search
	hiddenStateMu.Unlock()
	tt.Frame()
	if tt.HasText("GPU 渲染引擎说明") || !tt.HasText("No matching hidden items") {
		t.Fatalf("scoped Hidden search leaked visible note or missed empty state; texts=%v", tt.Texts())
	}
	if !fx.app.clearHiddenSearchIfActive() {
		t.Fatal("expected clearHiddenSearchIfActive() to clear active search query")
	}
	tt.Frame()

	// Browse into hidden folder "Tax Vault" and open child note "2026 Return" inside RouteHidden.
	fx.app.openHiddenFolder(vaultFolder.ID)
	tt.Frame()
	if !tt.HasText("2026 Return") || !tt.HasText("From folder") {
		t.Fatalf("expected 2026 Return (From folder) inside Tax Vault; texts=%v", tt.Texts())
	}
	fx.app.openHiddenItem("note", taxNote.ID)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("2026 Return") {
		t.Fatalf("expected hidden note 2026 Return rendered inside RouteHidden; texts=%v", tt.Texts())
	}

	// Return to Hidden root and unhide Personal Memo -> disappears from Hidden, returns to foreground.
	fx.app.stepBackInsideHidden()
	fx.app.stepBackInsideHidden()
	tt.Frame()
	fx.app.UnhideNote(looseNote.ID)
	tt.Frame()
	if _, ok := fx.st.FindNote(looseNote.ID); !ok {
		t.Fatal("expected unhidden Personal Memo to return to foreground snapshot")
	}
	if _, stillHidden := fx.st.FindHiddenNote(looseNote.ID); stillHidden {
		t.Fatal("expected unhidden Personal Memo removed from HiddenNotes")
	}

	// OnMainWindowHidden (Hide on Close) cleanly exits RouteHidden back to the foreground route.
	fx.app.OnMainWindowHidden()
	if fx.app.route == RouteHidden {
		t.Fatalf("expected OnMainWindowHidden to exit RouteHidden, still at %v", fx.app.route)
	}

	// Settings → Sync & Data renders lightweight single-row Hidden Space controls with zero passcode UI.
	fx.app.OpenSettingsSection(settingsSecSyncData)
	tt.Frame()
	for _, want := range []string{"Hidden Space", "Show in sidebar", "Open Hidden"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Settings Hidden row text %q; texts=%v", want, tt.Texts())
		}
	}
	for _, removed := range []string{"Passcode lock", "Set passcode", "Protected"} {
		if tt.HasText(removed) {
			t.Fatalf("expected passcode control %q removed from Settings; texts=%v", removed, tt.Texts())
		}
	}
}

func TestHiddenSpaceRetinaVerify(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_HIDDEN_VERIFY_DIR"))
	if outDir == "" {
		t.Skip("set MOTE_HIDDEN_VERIFY_DIR to export 2x Retina Hidden Space inspection PNGs")
	}
	ctx := context.Background()

	fx := newShellFixture(t)
	defer fx.cleanup()
	defer func() {
		theme.SetDark(false)
		theme.SetSurface(theme.SurfaceGlass)
	}()

	vaultFolder, _ := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Personal Vault", Hidden: model.FlexBool(true)})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "2026 Compensation Plan",
		Content:  "Confidential compensation and tax planning notes.",
		FolderID: &vaultFolder.ID,
	})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Health Checkup Notes",
		Content:  "Annual physical exam summary and follow-ups.",
		FolderID: &vaultFolder.ID,
	})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Private Reflections",
		Content: "Quiet personal journal entry kept out of foreground views.",
		Hidden:  model.FlexBool(true),
	})
	_, _ = fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:  "Unannounced Roadmap",
		Hidden: model.FlexBool(true),
	})
	_, _ = fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Private Contacts",
		Template: "tasks",
		Hidden:   model.FlexBool(true),
	})
	_ = fx.st.Refresh(ctx)
	_ = fx.app.SetShowHiddenInSidebar(true)
	fx.app.toaster = design.NewToaster()

	capture := func(surface theme.SurfacePreset, dark bool, name string, prep func()) {
		fx.app.SetSurfaceMaterial(surface)
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		if prep != nil {
			prep()
		}
		tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		saveRetinaPNG(t, outDir, name, tt.Image())
	}

	// 1. Hidden Space root browse view (Glass Light, Glass Dark, Minimal Light, Minimal Dark) — with focused search input showcase!
	capture(theme.SurfaceGlass, false, "01_hidden_glass_light.png", func() {
		fx.app.OpenHidden()
		hs := fx.app.hiddenUI()
		hiddenStateMu.Lock()
		hs.searchFocus = false
		hs.searchQuery = ""
		hs.folderID = ""
		hiddenStateMu.Unlock()
	})
	capture(theme.SurfaceGlass, false, "02_hidden_search_focused_light.png", func() {
		fx.app.OpenHidden()
		hs := fx.app.hiddenUI()
		hiddenStateMu.Lock()
		hs.searchFocus = true
		hs.searchQuery = ""
		hs.folderID = ""
		hiddenStateMu.Unlock()
	})
	capture(theme.SurfaceGlass, true, "03_hidden_search_focused_dark.png", func() {
		fx.app.OpenHidden()
		hs := fx.app.hiddenUI()
		hiddenStateMu.Lock()
		hs.searchFocus = true
		hs.searchQuery = ""
		hs.folderID = ""
		hiddenStateMu.Unlock()
	})
	capture(theme.SurfaceMinimal, false, "04_hidden_minimal_light.png", func() {
		fx.app.OpenHidden()
		hs := fx.app.hiddenUI()
		hiddenStateMu.Lock()
		hs.searchFocus = true
		hs.searchQuery = ""
		hs.folderID = ""
		hiddenStateMu.Unlock()
	})

	// 2. Inside a hidden folder (shows clean breadcrumb + Inherited pill + Unhide folder)
	capture(theme.SurfaceGlass, false, "05_hidden_subfolder_light.png", func() {
		fx.app.OpenHidden()
		fx.app.openHiddenFolder(vaultFolder.ID)
	})

	// 3. Settings → Appearance showing clean single-row Hidden Space + upgraded hairline TextFields (in Sync panel)
	capture(theme.SurfaceGlass, false, "06_settings_hidden_and_fields_light.png", func() {
		fx.app.OpenSettingsSection(settingsSecAppear)
		st := fx.app.settingsUI()
		st.lastScrollSec = settingsSecAppear
		st.scroll.Y = 380
		settingsStateMu.Lock()
		st.syncAuth.mode = syncAuthSetupNew
		st.syncAuth.pendingDir = "/Users/shaw/iCloud/MoteSync"
		st.syncAuth.focusInput = true
		settingsStateMu.Unlock()
	})
	capture(theme.SurfaceGlass, true, "07_settings_hidden_and_fields_dark.png", func() {
		fx.app.OpenSettingsSection(settingsSecAppear)
		st := fx.app.settingsUI()
		st.lastScrollSec = settingsSecAppear
		st.scroll.Y = 380
		settingsStateMu.Lock()
		st.syncAuth.mode = syncAuthSetupNew
		st.syncAuth.pendingDir = "/Users/shaw/iCloud/MoteSync"
		st.syncAuth.focusInput = true
		settingsStateMu.Unlock()
	})
}

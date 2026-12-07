package shell

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/egoist/mygo/ui"
)

func TestAuditShellTagRenameCollisionBlockedAndUndoSyncsActiveNote(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	nAlpha, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Alpha Note",
		Content: "alpha body",
		Tags:    []string{"alpha"},
	})
	if err != nil {
		t.Fatal(err)
	}
	nBeta, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Beta Note",
		Content: "beta body",
		Tags:    []string{"beta"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	// Colliding case-insensitive rename (#alpha -> #BETA) must be blocked cleanly.
	if fx.app.renameWorkspaceTagWithUndo("alpha", "BETA") {
		t.Fatal("expected case-insensitive tag rename collision to be rejected")
	}
	gotBeta, err := fx.ops.GetNote(ctx, nBeta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotBeta.Tags) != 1 || gotBeta.Tags[0] != "beta" {
		t.Fatalf("existing #beta note was mutated: tags=%v", gotBeta.Tags)
	}

	// Valid rename updates activeNote.Tags AND Undo restores activeNote.Tags.
	fx.app.OpenNote(nAlpha.ID)
	if !fx.app.renameWorkspaceTagWithUndo(" #alpha", "gamma") {
		t.Fatal("expected valid rename #alpha -> #gamma to succeed")
	}
	_, active := fx.app.currentActiveNote()
	if active == nil || len(active.Tags) != 1 || active.Tags[0] != "gamma" {
		t.Fatalf("activeNote.Tags after rename = %v, want [gamma]", active.Tags)
	}

	// Invoke Undo toast button via tester.
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo on tag rename toast: %v", err)
	}
	tt.Frame()
	_, activeAfterUndo := fx.app.currentActiveNote()
	if activeAfterUndo == nil || len(activeAfterUndo.Tags) != 1 || activeAfterUndo.Tags[0] != "alpha" {
		t.Fatalf("activeNote.Tags after Undo = %v, want [alpha]", activeAfterUndo.Tags)
	}
}

func TestAuditHiddenTrashIsolationFlushBacklinksAndCmdN(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Seed visible + hidden items and a hidden child inside a hidden folder.
	visNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Visible Trash Victim",
		Content: "visible",
	})
	if err != nil {
		t.Fatal(err)
	}
	hidFolder, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{
		Name:   "Vault Folder",
		Hidden: model.FlexBool(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	hidNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Secret Tax Return",
		Content:  "initial secret",
		FolderID: &hidFolder.ID,
		Hidden:   model.FlexBool(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	hidBoard, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:  "Secret Architecture",
		Hidden: model.FlexBool(true),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Visible note referencing BOTH hidNote and hidBoard: foreground References must NOT leak them!
	refDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"noteLink","attrs":{"targetId":"` + hidNote.ID + `","label":"Secret Tax Return"}},{"type":"text","text":" "},{"type":"noteLink","attrs":{"targetId":"` + hidBoard.ID + `","label":"Secret Architecture"}}]}]}`)
	refHost, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Public Summary",
		ContentJSON: refDoc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	snap := fx.st.Snapshot()
	if snap.IncludesHidden {
		t.Fatal("default snapshot must not include hidden items")
	}
	refs := extractOutgoingRefItems(refDoc, snap)
	if len(refs) != 0 {
		t.Fatalf("foreground outgoing References leaked hidden links: %+v", refs)
	}
	hidRefs := extractOutgoingRefItems(refDoc, snap.WithHiddenIncluded())
	if len(hidRefs) != 2 {
		t.Fatalf("hidden-included outgoing References = %d, want 2 (%+v)", len(hidRefs), hidRefs)
	}
	_ = refHost

	// P0-5: flushActiveWork flushes dirty open hidden note before stepBackInsideHidden.
	fx.app.OpenHidden()
	fx.app.openHiddenItem("note", hidNote.ID)
	updatedDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"flushed hidden edit 2026"}]}]}`)
	fx.app.scheduleNoteSave(hidNote.ID, "Secret Tax Return v2", updatedDoc)
	if !fx.app.stepBackInsideHidden() {
		t.Fatal("expected stepBackInsideHidden to return true from open hidden note")
	}
	reloaded, err := fx.ops.GetNote(ctx, hidNote.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Title != "Secret Tax Return v2" || !strings.Contains(string(reloaded.ContentJSON), "flushed hidden edit 2026") {
		t.Fatalf("hidden note edit was dropped on stepBackInsideHidden: title=%q json=%s", reloaded.Title, string(reloaded.ContentJSON))
	}

	// P1-4: Unhiding a double-hidden child inside a hidden folder reports honest "still hidden" message.
	fx.app.UnhideNote(hidNote.ID)
	if _, stillHidden := fx.st.FindHiddenNote(hidNote.ID); !stillHidden {
		t.Fatal("expected child inside hidden folder to remain effectively hidden")
	}

	// P1-3: Whitespace-only hidden search query clears cleanly via clearHiddenSearchIfActive.
	hs := fx.app.hiddenUI()
	hiddenStateMu.Lock()
	hs.searchQuery = "   "
	hiddenStateMu.Unlock()
	if !fx.app.clearHiddenSearchIfActive() {
		t.Fatal("expected whitespace-only hidden search to report active and clear")
	}
	hiddenStateMu.Lock()
	if hs.searchQuery != "" {
		t.Fatalf("expected searchQuery empty after clear, got %q", hs.searchQuery)
	}
	hiddenStateMu.Unlock()

	// P0-11: ⌘N inside RouteHidden creates a HIDDEN note, not a visible one.
	visCountBefore := len(fx.st.Snapshot().Notes)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	if len(fx.st.Snapshot().Notes) != visCountBefore {
		t.Fatalf("⌘N inside RouteHidden leaked note into visible workspace: before=%d after=%d", visCountBefore, len(fx.st.Snapshot().Notes))
	}
	if fx.app.route != RouteHidden {
		t.Fatalf("expected ⌘N inside RouteHidden to stay on RouteHidden, got %v", fx.app.route)
	}
	if _, openNote := fx.app.isHiddenOpenNote(); !openNote {
		t.Fatal("expected ⌘N inside RouteHidden to open the newly created hidden note")
	}

	// P0-8: Soft-deleted hidden items stay out of foreground Trash & survive EmptyTrash!
	if _, err := fx.ops.DeleteNote(ctx, visNote.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.ops.DeleteNote(ctx, hidNote.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	snap = fx.st.Snapshot()
	if snap.TrashCount() != 1 {
		t.Fatalf("foreground TrashCount = %d, want 1 (hidden deleted note leaked!)", snap.TrashCount())
	}
	if snap.HiddenTrashCount() != 1 {
		t.Fatalf("HiddenTrashCount = %d, want 1", snap.HiddenTrashCount())
	}
	if err := fx.st.EmptyTrash(ctx); err != nil {
		t.Fatal(err)
	}
	snap = fx.st.Snapshot()
	if snap.TrashCount() != 0 {
		t.Fatalf("foreground TrashCount after EmptyTrash = %d, want 0", snap.TrashCount())
	}
	if snap.HiddenTrashCount() != 1 {
		t.Fatalf("EmptyTrash wiped hidden deleted item! HiddenTrashCount = %d, want 1", snap.HiddenTrashCount())
	}
	if err := fx.st.EmptyHiddenTrash(ctx); err != nil {
		t.Fatal(err)
	}
	if got := fx.st.Snapshot().HiddenTrashCount(); got != 0 {
		t.Fatalf("HiddenTrashCount after EmptyHiddenTrash = %d, want 0", got)
	}
}

func TestAuditCloseActiveDialogPrefersModalsAndDrawersOverSidePeek(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	cs := fx.app.colState()
	cs.peekNoteID = fx.richNoteID
	fx.app.commentsDrawerOpen = true
	fx.app.searchOpen = true

	if !fx.app.closeActiveDialog() || fx.app.searchOpen {
		t.Fatal("first Esc must close searchOpen")
	}
	if !fx.app.commentsDrawerOpen || cs.peekNoteID == "" {
		t.Fatal("closing searchOpen must leave commentsDrawerOpen and Side-Peek open")
	}
	if !fx.app.closeActiveDialog() || fx.app.commentsDrawerOpen {
		t.Fatal("second Esc must close commentsDrawerOpen")
	}
	if cs.peekNoteID == "" {
		t.Fatal("closing commentsDrawerOpen must leave Side-Peek open")
	}
	if !fx.app.closeActiveDialog() || cs.peekNoteID != "" {
		t.Fatal("third Esc must finally close Side-Peek")
	}
}

func TestAuditUXRetinaVerify(t *testing.T) {
	outDir := os.Getenv("MOTE_AUDIT_VERIFY_DIR")
	if outDir == "" {
		t.Skip("set MOTE_AUDIT_VERIFY_DIR to export 2x Retina audit verification screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	vault, _ := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Personal Vault", Hidden: model.FlexBool(true)})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "2026 Tax Summary", Content: "Private records", Hidden: model.FlexBool(true)})
	delHidden, _ := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Old Secret Draft", Content: "deleted hidden", Hidden: model.FlexBool(true)})
	_, _ = fx.ops.DeleteNote(ctx, delHidden.ID, false)
	_ = vault
	_ = fx.st.Refresh(ctx)

	capture := func(style theme.SurfacePreset, dark bool, name string, prep func(tt *ui.Tester)) {
		t.Helper()
		fx.app.SetSurfaceMaterial(style)
		if dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(fx.app.MainView, 1280, 860, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		if prep != nil {
			prep(tt)
		}
		tt.Frame()
		tt.Frame()
		saveRetinaPNG(t, outDir, name, tt.Image())
	}

	// 1. Hidden Space showing isolated Trash (1) pill in topbar (Light & Dark)
	capture(theme.SurfaceGlass, false, "audit_01_hidden_with_trash_light.png", func(tt *ui.Tester) {
		fx.app.OpenHidden()
	})
	capture(theme.SurfaceGlass, true, "audit_02_hidden_trash_view_dark.png", func(tt *ui.Tester) {
		fx.app.OpenHidden()
		hs := fx.app.hiddenUI()
		hiddenStateMu.Lock()
		hs.viewingTrash = true
		hiddenStateMu.Unlock()
	})

	// 2. Find & Replace bar offset cleanly left of open Comments Drawer (Light)
	capture(theme.SurfaceGlass, false, "audit_03_find_beside_drawer_light.png", func(tt *ui.Tester) {
		fx.app.CloseHidden()
		fx.app.OpenNote(fx.richNoteID)
		fx.app.commentsDrawerOpen = true
		tt.Frame()
		if fx.app.noteEditor != nil {
			fx.app.noteEditor.OpenFindReplace(true)
		}
	})
	fx.app.commentsDrawerOpen = false

	// 3. Settings → Trash remains 100% empty despite deleted hidden note (Light)
	capture(theme.SurfaceGlass, false, "audit_04_settings_trash_clean_light.png", func(tt *ui.Tester) {
		fx.app.OpenSettingsSection(settingsSecTrash)
	})

	fx.app.SetThemeMode(contracts.ThemeLight)
	fx.app.SetSurfaceMaterial(theme.SurfaceGlass)
}

func TestEmptySidebarFolderExpandZeroHeightJitterAndZeroCountTagGuards(t *testing.T) {
	ctx := context.Background()
	fx := newShellFixture(t)
	defer fx.cleanup()

	emptyDir, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Empty Dir"})
	if err != nil {
		t.Fatalf("CreateFolder Empty Dir: %v", err)
	}
	siblingDir, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Sibling Dir"})
	if err != nil {
		t.Fatalf("CreateFolder Sibling Dir: %v", err)
	}
	childNote, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Child Inside Sibling",
		FolderID: &siblingDir.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote child: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	findRow := func(tt *ui.Tester, name string) ui.Rect {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleListItem && n.Name == name && n.Bounds.H > 0 {
				return n.Bounds
			}
		}
		t.Fatalf("sidebar row %q not found", name)
		return ui.Rect{}
	}

	presets := []struct {
		name    string
		surface theme.SurfacePreset
		mode    contracts.ThemeMode
		reduce  bool
	}{
		{"GlassLight_Instant", theme.SurfaceGlass, contracts.ThemeLight, true},
		{"GlassDark_Instant", theme.SurfaceGlass, contracts.ThemeDark, true},
		{"MinimalLight_Instant", theme.SurfaceMinimal, contracts.ThemeLight, true},
		{"MinimalDark_Animated", theme.SurfaceMinimal, contracts.ThemeDark, false},
	}

	for _, p := range presets {
		t.Run(p.name, func(t *testing.T) {
			fx.app.folderOpen[emptyDir.ID] = false
			fx.app.folderOpen[siblingDir.ID] = false
			fx.app.OpenHome()
			fx.app.SetSurfaceMaterial(p.surface)
			fx.app.SetThemeMode(p.mode)

			tt := ui.NewTesterWith(fx.app.MainView, 1280, 760, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: p.reduce},
			})
			tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
			tt.SetScale(2.0)
			tt.Frame()
			tt.Frame()

			beforeEmpty := findRow(tt, "Empty Dir")
			beforeSibling := findRow(tt, "Sibling Dir")

			// 1. Click chevron on Empty Dir without even switching route -> 0.0pt shift.
			tt.ClickAt(beforeEmpty.X+14, beforeEmpty.Y+beforeEmpty.H*0.5)
			for step := 0; step < 5; step++ {
				tt.Frame()
				gotEmpty := findRow(tt, "Empty Dir")
				gotSibling := findRow(tt, "Sibling Dir")
				if gotEmpty.Y != beforeEmpty.Y || gotEmpty.H != beforeEmpty.H {
					t.Fatalf("chevron frame %d: Empty Dir jumped: before=%+v after=%+v", step, beforeEmpty, gotEmpty)
				}
				if gotSibling.Y != beforeSibling.Y || gotSibling.H != beforeSibling.H {
					t.Fatalf("chevron frame %d: Sibling Dir shifted on empty folder chevron expand: before=%+v after=%+v", step, beforeSibling, gotSibling)
				}
			}
			if !fx.app.folderOpen[emptyDir.ID] {
				t.Fatal("expected folderOpen[emptyDir.ID] true after chevron click")
			}

			// Collapse via chevron and open via folder row click (NavFolder + active pill + expand).
			tt.ClickAt(beforeEmpty.X+14, beforeEmpty.Y+beforeEmpty.H*0.5)
			tt.Frame()
			tt.Frame()

			tt.ClickAt(beforeEmpty.X+beforeEmpty.W*0.5, beforeEmpty.Y+beforeEmpty.H*0.5)
			for step := 0; step < 6; step++ {
				tt.Frame()
				gotEmpty := findRow(tt, "Empty Dir")
				gotSibling := findRow(tt, "Sibling Dir")
				if gotEmpty.Y != beforeEmpty.Y || gotEmpty.H != beforeEmpty.H {
					t.Fatalf("row open frame %d: Empty Dir jumped: before=%+v after=%+v", step, beforeEmpty, gotEmpty)
				}
				if gotSibling.Y != beforeSibling.Y || gotSibling.H != beforeSibling.H {
					t.Fatalf("row open frame %d: Sibling Dir shifted when opening empty folder: before=%+v after=%+v", step, beforeSibling, gotSibling)
				}
			}
			if !fx.app.folderOpen[emptyDir.ID] {
				t.Fatal("expected folderOpen[emptyDir.ID] true after opening Empty Dir")
			}

			if outDir := strings.TrimSpace(os.Getenv("MOTE_EMPTY_FOLDER_VERIFY_DIR")); outDir != "" {
				if p.name == "GlassLight_Instant" {
					saveRetinaPNG(t, outDir, "fix_empty_folder_light.png", tt.Image())
				} else if p.name == "GlassDark_Instant" {
					saveRetinaPNG(t, outDir, "fix_empty_folder_dark.png", tt.Image())
				}
			}

			// Click active row again to collapse -> still exact 0.0pt shift.
			tt.ClickAt(beforeEmpty.X+beforeEmpty.W*0.5, beforeEmpty.Y+beforeEmpty.H*0.5)
			for step := 0; step < 6; step++ {
				tt.Frame()
				gotSibling := findRow(tt, "Sibling Dir")
				if gotSibling.Y != beforeSibling.Y || gotSibling.H != beforeSibling.H {
					t.Fatalf("row collapse frame %d: Sibling Dir shifted when collapsing empty folder: before=%+v after=%+v", step, beforeSibling, gotSibling)
				}
			}
		})
	}

	// Non-empty folder still expands normally, then becomes 0pt again once emptied.
	fx.app.SetThemeMode(contracts.ThemeLight)
	fx.app.SetSurfaceMaterial(theme.SurfaceGlass)
	fx.app.folderOpen[siblingDir.ID] = true
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 760, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()
	_ = findRow(tt, "Child Inside Sibling")

	if _, err := fx.ops.DeleteNote(ctx, childNote.ID, false); err != nil {
		t.Fatalf("DeleteNote child: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh after delete: %v", err)
	}
	fx.app.folderOpen[siblingDir.ID] = false
	tt.Frame()
	tt.Frame()
	sibClosed := findRow(tt, "Sibling Dir")
	fx.app.folderOpen[siblingDir.ID] = true
	tt.Frame()
	tt.Frame()
	sibOpenEmpty := findRow(tt, "Sibling Dir")
	if sibOpenEmpty.Y != sibClosed.Y || sibOpenEmpty.H != sibClosed.H {
		t.Fatalf("emptied Sibling Dir shifted: closed=%+v open=%+v", sibClosed, sibOpenEmpty)
	}

	// Quick Note tag suggestions must ignore 0-count orphaned tag entries.
	fakeSnap := state.WorkspaceSnapshot{
		Tags: []noteops.TagInfo{
			{ID: "tag_dead", Label: "ffffff", Count: 0},
			{ID: "tag_live", Label: "frontend", Count: 2},
		},
	}
	fx.app.qnTagDraft = "f"
	fx.app.qnTags = nil
	sugs := fx.app.quickNoteTagSuggestions(fakeSnap)
	if len(sugs) != 1 || sugs[0] != "frontend" {
		t.Fatalf("expected only active tag [frontend] from quickNoteTagSuggestions, got %v", sugs)
	}
}

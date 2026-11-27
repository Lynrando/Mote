package shell

import (
	"context"
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestUnifiedDocsSidebarHomeAndWhiteboardNavigation(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()

	// Add a root-level standalone whiteboard so both root & folder whiteboards are exercised.
	rootWB, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title: "根目录架构草图",
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard root: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Expand root folder in sidebar so its unified children (subfolder + notes + whiteboard) render.
	fx.app.folderOpen[fx.rootFolderID] = true

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
			fx.app.SetThemeMode(theme.ThemeDark)
		} else {
			fx.app.SetThemeMode(theme.ThemeLight)
		}
		fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})

		tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
		tt.Frame()

		// 1. Sidebar must NOT expose a standalone "白板" primary navigation section.
		if _, hasStandaloneWBSec := tt.Access("白板"); hasStandaloneWBSec {
			t.Fatalf("[%s] sidebar must not have a standalone '白板' nav item", mode)
		}

		// 2. Unified Home & Sidebar must display standalone whiteboards (both root & folder)
		// alongside ordinary notes, while NEVER exposing embedded whiteboards.
		if !tt.HasText("我的文档") {
			t.Fatalf("[%s] expected '我的文档' in sidebar/home", mode)
		}
		if !tt.HasText("根目录架构草图") {
			t.Fatalf("[%s] expected root standalone whiteboard '根目录架构草图' in unified tree & home", mode)
		}
		if !tt.HasText("系统全景白板") {
			t.Fatalf("[%s] expected folder standalone whiteboard '系统全景白板' in unified tree & home", mode)
		}
		if tt.HasText("内嵌架构草图") {
			t.Fatalf("[%s] embedded whiteboard '内嵌架构草图' must not appear as a standalone document", mode)
		}

		// 3. Folder stack card must show accurate FolderItemCount ("N 项": subfolder + notes + whiteboards).
		snap := fx.st.Snapshot()
		wantFolderCount := state.FolderItemCount(snap, fx.rootFolderID)
		if wantFolderCount != 4 {
			// subFolder (1) + otherNote (1) + backlinkSrc (1) + standaloneWB (1) = 4
			t.Fatalf("[%s] FolderItemCount(rootFolder) = %d, want 4", mode, wantFolderCount)
		}
		if !tt.HasText(fmt.Sprintf("%d 项", wantFolderCount)) {
			t.Fatalf("[%s] expected folder card to display '%d 项'", mode, wantFolderCount)
		}

		// 4. Clicking a standalone whiteboard navigates into state.NavWhiteboard with unified breadcrumb.
		if err := tt.Click("根目录架构草图"); err != nil {
			t.Fatalf("[%s] click standalone whiteboard failed: %v", mode, err)
		}
		tt.Frame()
		cur := fx.app.CurrentTarget()
		if cur.Kind != state.NavWhiteboard || cur.ID != rootWB.ID {
			t.Fatalf("[%s] expected NavWhiteboard(%s) after click, got %+v", mode, rootWB.ID, cur)
		}
		// Breadcrumb starts with "我的文档", NOT standalone "白板".
		if _, hasOldCrumb := tt.Access("白板"); hasOldCrumb {
			t.Fatalf("[%s] whiteboard breadcrumb must not link to standalone '白板' gallery", mode)
		}

		// Open folder-nested whiteboard -> breadcrumb includes ancestor folder name ("工作").
		fx.app.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: fx.standaloneWBID})
		tt.Frame()
		if !tt.HasText("工作") {
			t.Fatalf("[%s] expected folder whiteboard breadcrumb to include parent folder '工作'", mode)
		}

		// RecentNoteIDs must include opened whiteboards seamlessly.
		recent := state.ResolveRecentDocs(fx.st.Snapshot(), fx.st.Prefs().RecentNoteIDs)
		foundStandalone := false
		foundRootWB := false
		for _, r := range recent {
			if r.Kind == state.DocKindWhiteboard && r.ID == fx.standaloneWBID {
				foundStandalone = true
			}
			if r.Kind == state.DocKindWhiteboard && r.ID == rootWB.ID {
				foundRootWB = true
			}
		}
		if !foundStandalone || !foundRootWB {
			t.Fatalf("[%s] expected opened whiteboards in recent docs, got %+v", mode, recent)
		}

		assertValidPNG(t, mode+"/unified-wb-canvas", tt)
	}
}

func TestUnifiedDocsCreateMoveCmdKTrashAndEmbeddedCompatibility(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})

	// 1. Create a new whiteboard directly inside a subfolder -> opens immediately & records LastCreatedKind.
	subID := fx.subFolderID
	fx.app.createWhiteboardInFolderAndOpen(&subID)
	tt.Frame()
	cur := fx.app.CurrentTarget()
	if cur.Kind != state.NavWhiteboard || cur.ID == "" {
		t.Fatalf("expected NavWhiteboard after createWhiteboardInFolderAndOpen, got %+v", cur)
	}
	newWBID := cur.ID
	if got := fx.st.Prefs().LastCreatedKind; got != state.QuickCreateWhiteboard {
		t.Fatalf("LastCreatedKind = %q, want %q", got, state.QuickCreateWhiteboard)
	}
	wbSum, ok := fx.st.FindWhiteboard(newWBID)
	if !ok || wbSum.FolderID == nil || *wbSum.FolderID != fx.subFolderID {
		t.Fatalf("expected new whiteboard in subfolder %s, got %+v", fx.subFolderID, wbSum)
	}

	// Rename the whiteboard and verify it appears inside its subfolder view.
	fx.app.saveWhiteboardTitle(newWBID, "子目录联调白板")
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: fx.subFolderID})
	tt.Frame()
	if !tt.HasText("子目录联调白板") {
		t.Fatal("expected renamed whiteboard to render inside its subfolder view")
	}

	// 2. Move the whiteboard back to root -> subfolder no longer contains it, root does.
	fx.app.moveWhiteboardToFolder(newWBID, nil)
	tt.Frame()
	wbSum, ok = fx.st.FindWhiteboard(newWBID)
	if !ok || wbSum.FolderID != nil {
		t.Fatalf("expected whiteboard moved to root (FolderID==nil), got %+v", wbSum)
	}

	// 3. Cmd+K palette: recent docs includes whiteboard, no "前往「白板」画廊" command,
	// and searching puts matching whiteboard unified in "文档" section.
	fx.app.OpenCommandSearch()
	tt.Frame()
	if tt.HasText("前往「白板」画廊") {
		t.Fatal("Cmd+K must not offer removed '前往「白板」画廊' command")
	}
	if !tt.HasText("子目录联调白板") {
		t.Fatal("Cmd+K recent docs should include recently opened whiteboard")
	}
	fx.app.cmdQuery = "子目录联调"
	items := fx.app.buildCommandPaletteItems(fx.st.Snapshot(), fx.st.Prefs())
	foundUnifiedHit := false
	for _, it := range items {
		if it.section == "白板" {
			t.Fatalf("Cmd+K must not put whiteboards in a separate '白板' section: %+v", it)
		}
		if it.title == "子目录联调白板" && it.section == "文档" {
			foundUnifiedHit = true
		}
	}
	if !foundUnifiedHit {
		t.Fatalf("expected whiteboard hit in unified '文档' Cmd+K section, got %+v", items)
	}
	fx.app.cmdOpen = false

	// 4. Soft-delete whiteboard while viewing it -> redirects to NavHome (never NavWhiteboards),
	// appears in Trash unified "文档" tab, restores cleanly, then permanently deletes cleanly.
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: newWBID})
	tt.Frame()
	fx.app.deleteWhiteboardToTrash(newWBID)
	tt.Frame()
	if afterDel := fx.app.CurrentTarget(); afterDel.Kind != state.NavHome {
		t.Fatalf("expected redirect to NavHome after deleting root whiteboard, got %+v", afterDel)
	}
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavTrash})
	fx.app.trashTab = 0
	tt.Frame()
	if !tt.HasText("子目录联调白板") {
		t.Fatal("expected deleted whiteboard inside Trash unified '文档' tab")
	}
	fx.app.restoreWhiteboardFromTrash(newWBID)
	if _, ok := fx.st.FindWhiteboard(newWBID); !ok {
		t.Fatal("expected restored whiteboard back in active snapshot")
	}
	fx.app.deleteWhiteboardToTrash(newWBID)
	fx.app.permanentlyDeleteWhiteboard(newWBID)
	snap := fx.st.Snapshot()
	for _, dw := range snap.DeletedWhiteboards {
		if dw.ID == newWBID {
			t.Fatal("expected permanently deleted whiteboard to be purged from DeletedWhiteboards")
		}
	}

	// 5. Embedded /whiteboard block inside note continues working without regression.
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: fx.richNoteID})
	tt.Frame()
	if !tt.HasText("反向引用 (2)") || !tt.HasText("系统全景白板") {
		t.Fatal("expected note references card to include attached whiteboard '系统全景白板' inside '反向引用 (2)'")
	}
	fx.app.openWhiteboardModal(fx.embeddedWBID)
	tt.Frame()
	if !fx.app.wbModalOpen {
		t.Fatal("expected embedded whiteboard modal to open cleanly")
	}
	fx.app.closeWhiteboardModal()
}

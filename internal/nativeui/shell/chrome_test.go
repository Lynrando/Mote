package shell

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func saveChromeShot(t *testing.T, name string, tt *ui.Tester) {
	t.Helper()
	img := tt.Image()
	if img == nil {
		t.Fatalf("[%s] tester.Image() returned nil", name)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("[%s] png.Encode failed: %v", name, err)
	}
	if buf.Len() == 0 {
		t.Fatalf("[%s] empty PNG output", name)
	}
	if dir := os.Getenv("CHROME_SHOTS_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644)
	}
}

func TestQuietChromeSidebarMinimalCompositionAndSurfaces(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	rootWB, err := fx.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "根目录架构白板"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	fx.app.folderOpen[fx.rootFolderID] = true

	for _, tc := range []struct {
		name string
		dark bool
		mode theme.ThemeMode
	}{
		{name: "light", dark: false, mode: theme.ThemeLight},
		{name: "dark", dark: true, mode: theme.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx.app.SetThemeMode(tc.mode)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})

			tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
				Dark:        tc.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
			tt.Frame()

			// 1. Required Quiet.md minimal sidebar landmarks exist.
			if _, ok := tt.Access("收起侧栏 (⌘\\)"); !ok {
				t.Errorf("[%s] expected single sidebar collapse button '收起侧栏 (⌘\\)'", tc.name)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "主页"); !ok {
				t.Errorf("[%s] expected primary '主页' pill button in sidebar", tc.name)
			}
			if !tt.HasText("我的文档") {
				t.Errorf("[%s] expected '我的文档' section header in sidebar", tc.name)
			}
			if _, ok := tt.Access("排序与筛选"); !ok {
				t.Errorf("[%s] expected sidebar '排序与筛选' micro-icon", tc.name)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "设置"); !ok {
				t.Errorf("[%s] expected bottom '设置' button in sidebar", tc.name)
			}
			if settingsRect, ok := tt.Find("设置"); !ok {
				t.Errorf("[%s] expected '设置' text in sidebar", tc.name)
			} else if settingsRect.X > 64 {
				t.Errorf("[%s] expected bottom '设置' left-aligned near bottom-left (X=%v > 64)", tc.name, settingsRect.X)
			}

			// Unified tree shows folders, notes, and standalone whiteboards (root + nested), never embedded whiteboards.
			for _, want := range []string{"工作", "架构设计", "GPU 渲染引擎说明", "系统全景白板", rootWB.Title} {
				if !tt.HasText(want) {
					t.Errorf("[%s] expected unified tree item %q to render", tc.name, want)
				}
			}
			if tt.HasText("内嵌架构草图") {
				t.Errorf("[%s] embedded whiteboard must not appear in sidebar tree", tc.name)
			}

			// 2. Pruned redundant sidebar blocks MUST be absent.
			for _, forbiddenBtn := range []string{
				"新建文档",
				"搜索与命令 (⌘K)",
				"置顶文档",
				"白板",
				"标签",
				"模板",
				"项目数据表",
				"回收站",
				"快捷键 (⌘/)",
			} {
				if _, found := tt.AccessByRole(ui.RoleButton, forbiddenBtn); found {
					t.Errorf("[%s] pruned sidebar button %q must not exist", tc.name, forbiddenBtn)
				}
			}
			for _, forbiddenText := range []string{"置顶文档", "目录与文档", "标签 (", "回收站", "项目数据表"} {
				if tt.HasText(forbiddenText) {
					t.Errorf("[%s] pruned sidebar text %q must not render on Home", tc.name, forbiddenText)
				}
			}

			// 3. Verify Quiet.md two-tier surface contrast (BgSidebar vs BgPaper) via GPU pixel sampling.
			img := tt.Image()
			if img == nil {
				t.Fatalf("[%s] nil rendered image", tc.name)
			}
			pal := theme.PaletteFor(tc.dark)
			// Sample clean sidebar area (x=20, y=700 — below tree, above bottom Settings row).
			sbPx := img.RGBAAt(20, 700)
			// Sample clean workspace paper area (x=1250, y=700).
			paperPx := img.RGBAAt(1250, 700)

			colorDiff := func(aR, aG, aB, bR, bG, bB uint8) int {
				dr := int(aR) - int(bR)
				dg := int(aG) - int(bG)
				db := int(aB) - int(bB)
				if dr < 0 {
					dr = -dr
				}
				if dg < 0 {
					dg = -dg
				}
				if db < 0 {
					db = -db
				}
				return dr + dg + db
			}
			if d := colorDiff(sbPx.R, sbPx.G, sbPx.B, pal.BgSidebar.R, pal.BgSidebar.G, pal.BgSidebar.B); d > 12 {
				t.Errorf("[%s] sidebar pixel %+v does not match pal.BgSidebar %+v", tc.name, sbPx, pal.BgSidebar)
			}
			if d := colorDiff(paperPx.R, paperPx.G, paperPx.B, pal.BgPaper.R, pal.BgPaper.G, pal.BgPaper.B); d > 12 {
				t.Errorf("[%s] workspace pixel %+v does not match pal.BgPaper %+v", tc.name, paperPx, pal.BgPaper)
			}
			if tc.dark && sbPx.R <= paperPx.R+10 {
				t.Errorf("[%s] Dark Quiet.md sidebar (%+v) should be softly elevated above canvas (%+v)", tc.name, sbPx, paperPx)
			}
			if !tc.dark && sbPx.R >= paperPx.R-10 {
				t.Errorf("[%s] Light Quiet.md sidebar (%+v) should be warmer/deeper gray than white paper (%+v)", tc.name, sbPx, paperPx)
			}

			saveChromeShot(t, "chrome-home-"+tc.name, tt)

			// 4. Test sidebar sort & filter handler.
			fx.app.handleSidebarSortFilterChoice("sort:" + state.SortModeTitle)
			if got := fx.st.Prefs().HomeSortMode; got != state.SortModeTitle {
				t.Errorf("[%s] HomeSortMode = %q, want %q", tc.name, got, state.SortModeTitle)
			}
			fx.app.handleSidebarSortFilterChoice("filter:whiteboard")
			tt.Frame()
			if !tt.HasText(rootWB.Title) {
				t.Errorf("[%s] expected whiteboard visible under 'whiteboard' tree filter", tc.name)
			}
			fx.app.handleSidebarSortFilterChoice("filter:all")
			fx.app.handleSidebarSortFilterChoice("sort:" + state.SortModeUpdated)
			tt.Frame()

			// 5. Test F2 inline folder rename trigger on selected folder.
			fx.app.selectedFolderID = fx.rootFolderID
			tt.Key(0, ui.KeyF2)
			tt.Frame()
			if fx.app.renamingFolderID != fx.rootFolderID {
				t.Errorf("[%s] expected F2 to enter inline rename for folder %q, got %q", tc.name, fx.rootFolderID, fx.app.renamingFolderID)
			}
			fx.app.renamingFolderID = ""
			fx.app.renamingFolderText = ""
			tt.Frame()

			// 6. Test sidebar collapse -> topbar [|] expand button appears and restores sidebar.
			if err := tt.Click("收起侧栏 (⌘\\)"); err != nil {
				t.Fatalf("[%s] click collapse sidebar failed: %v", tc.name, err)
			}
			tt.Frame()
			if !fx.st.Prefs().SidebarCollapsed {
				t.Fatalf("[%s] expected SidebarCollapsed=true after clicking collapse button", tc.name)
			}
			if _, ok := tt.Access("展开侧边栏 (⌘\\)"); !ok {
				t.Errorf("[%s] expected topbar expand button '展开侧边栏 (⌘\\)' when sidebar collapsed", tc.name)
			}

			// Push a QuietToast and capture collapsed Home screenshot with centered capsule toast!
			fx.app.pushToast(feedback.ToastProps{Title: "已同步本地工作区", Type: feedback.ToastSuccess})
			tt.Frame()
			saveChromeShot(t, "chrome-home-collapsed-toast-"+tc.name, tt)
			fx.app.QuietToasts().Clear()

			if err := tt.Click("展开侧边栏 (⌘\\)"); err != nil {
				t.Fatalf("[%s] click expand sidebar failed: %v", tc.name, err)
			}
			tt.Frame()
			if fx.st.Prefs().SidebarCollapsed {
				t.Fatalf("[%s] expected SidebarCollapsed=false after clicking expand button", tc.name)
			}
		})
	}
}

func TestQuietChromeTopBarHomeNoteAndWhiteboard(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	for _, tc := range []struct {
		name string
		dark bool
		mode theme.ThemeMode
	}{
		{name: "light", dark: false, mode: theme.ThemeLight},
		{name: "dark", dark: true, mode: theme.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx.app.SetThemeMode(tc.mode)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})

			tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
				Dark:        tc.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
			tt.Frame()

			// --- A. Home TopBar ---
			// Centered search capsule ("搜索文档...   ⌘K")
			if !tt.HasText("搜索文档...") || !tt.HasText("⌘K") {
				t.Fatalf("[%s] expected centered search capsule '搜索文档...' with '⌘K' hint", tc.name)
			}
			pillNode, ok := tt.AccessByRole(ui.RoleButton, "搜索文档")
			if !ok {
				t.Fatalf("[%s] expected accessible search capsule button '搜索文档'", tc.name)
			}
			// Workspace spans x=[244..1280] -> midpoint ~762.
			workspaceCenterX := float64(fx.app.sidebarWidth+4) + float64(1280-(fx.app.sidebarWidth+4))/2
			pillCenterX := float64(pillNode.Bounds.X + pillNode.Bounds.W/2)
			if math.Abs(pillCenterX-workspaceCenterX) > 16 {
				t.Errorf("[%s] search pill centerX=%.1f not centered in workspace (want ~%.1f)", tc.name, pillCenterX, workspaceCenterX)
			}

			// Clicking search pill opens Cmd+K palette.
			tt.ClickAt(pillNode.Bounds.X+pillNode.Bounds.W/2, pillNode.Bounds.Y+pillNode.Bounds.H/2)
			tt.Frame()
			if !fx.app.CommandSearchOpen() {
				t.Errorf("[%s] clicking topbar search pill should open Cmd+K palette", tc.name)
			}
			fx.app.cmdOpen = false
			tt.Frame()

			// Strictly 3 right micro-icons on Home topbar: "更多操作", "导入文档 (.md / .zip)", "新建笔记、白板或目录".
			for _, label := range []string{"更多操作", "导入文档 (.md / .zip)"} {
				if _, ok := tt.Access(label); !ok {
					t.Errorf("[%s] expected Home topbar icon %q", tc.name, label)
				}
			}
			if _, hasOldFilledNew := tt.AccessByRole(ui.RoleButton, "+ 新建"); hasOldFilledNew {
				t.Errorf("[%s] old '+ 新建' filled button must be replaced by minimal '+' icon", tc.name)
			}

			// Clicking "📥" quick import invokes pluggable file importer & imports Markdown.
			if !tc.dark {
				beforeNotes := len(fx.st.Snapshot().Notes)
				fx.app.SetOpenImportFilesFunc(func() ([]field.File, error) {
					return []field.File{
						{Name: "quick-import.md", Data: []byte("# 顶栏快捷导入\n\n来自 Quiet.md 顶栏导入入口。")},
					}, nil
				})
				if err := tt.Click("导入文档 (.md / .zip)"); err != nil {
					t.Fatalf("click topbar import button failed: %v", err)
				}
				deadline := time.Now().Add(3 * time.Second)
				for time.Now().Before(deadline) {
					if len(fx.st.Snapshot().Notes) > beforeNotes {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if len(fx.st.Snapshot().Notes) <= beforeNotes {
					t.Fatal("expected topbar quick import button to import Markdown file")
				}
				fx.app.SetOpenImportFilesFunc(nil)
				fx.app.QuietToasts().Clear()
			}

			// --- B. Note Editing Page TopBar ---
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: fx.richNoteID})
			tt.Frame()
			saveChromeShot(t, "chrome-note-"+tc.name, tt)

			// Left: Home icon + quiet breadcrumb (我的文档 > 工作 > 架构设计 > title).
			if _, ok := tt.Access("返回主页"); !ok {
				t.Errorf("[%s] expected Home icon '返回主页' in note topbar", tc.name)
			}
			for _, crumb := range []string{"我的文档", "工作", "架构设计"} {
				if !tt.HasText(crumb) {
					t.Errorf("[%s] expected note breadcrumb segment %q", tc.name, crumb)
				}
			}

			// Right: strictly 3 minimal icons ("更多操作", "页内查找 (⌘F)", "快速新建文档"); no noisy status/pin/focus buttons.
			for _, label := range []string{"更多操作", "页内查找 (⌘F)", "快速新建文档"} {
				if _, ok := tt.Access(label); !ok {
					t.Errorf("[%s] expected note topbar icon %q", tc.name, label)
				}
			}
			if tt.HasText("已保存") {
				t.Errorf("[%s] noisy '已保存' status label should not clutter note topbar", tc.name)
			}
			if _, hasStandalonePin := tt.Access("置顶笔记"); hasStandalonePin {
				t.Errorf("[%s] standalone '置顶笔记' topbar button should be folded into '…' menu", tc.name)
			}
			if _, hasStandaloneFocus := tt.Access("专注模式 (⌘.)"); hasStandaloneFocus {
				t.Errorf("[%s] standalone '专注模式' topbar button should be folded into '…' menu", tc.name)
			}

			// Verify collapsed sidebar Note view matches Screenshot 2 layout (traffic lights + [|] + 🏠 + | + breadcrumb).
			fx.app.ToggleSidebar()
			tt.Frame()
			saveChromeShot(t, "chrome-note-collapsed-"+tc.name, tt)
			fx.app.ToggleSidebar()
			tt.Frame()

			// Verify Move Directory modal & Manage Tags modal opened from Note "…" menu work cleanly.
			fx.app.openMoveDocModal(state.DocKindNote, fx.richNoteID)
			tt.Frame()
			if !tt.HasText("移动到目录") || !tt.HasText("我的文档（根目录）") {
				t.Errorf("[%s] expected Move Directory modal to render options", tc.name)
			}
			fx.app.moveDocModalOpen = false
			tt.Frame()

			fx.app.openManageTagsModal(fx.richNoteID)
			tt.Frame()
			if !tt.HasText("标签管理") || !tt.HasText("当前标签") {
				t.Errorf("[%s] expected Manage Tags modal to render", tc.name)
			}
			fx.app.manageTagsModalOpen = false
			tt.Frame()

			// Clicking "返回主页" returns smoothly to NavHome.
			if err := tt.Click("返回主页"); err != nil {
				t.Fatalf("[%s] click '返回主页' failed: %v", tc.name, err)
			}
			tt.Frame()
			if cur := fx.app.CurrentTarget(); cur.Kind != state.NavHome {
				t.Errorf("[%s] expected NavHome after clicking '返回主页', got %+v", tc.name, cur)
			}

			// --- C. Whiteboard Workspace TopBar ---
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: fx.standaloneWBID})
			tt.Frame()
			saveChromeShot(t, "chrome-whiteboard-"+tc.name, tt)

			for _, label := range []string{"返回主页", "附加笔记", "白板操作", "搜索文档 (⌘K)", "快速新建文档"} {
				if _, ok := tt.Access(label); !ok {
					t.Errorf("[%s] expected whiteboard topbar icon %q", tc.name, label)
				}
			}
			if tt.HasText("实时保存") {
				t.Errorf("[%s] noisy '实时保存' text should be removed from whiteboard topbar", tc.name)
			}
		})
	}
}

func TestQuietChromeCmdNQuickCreateDefaultNavFallbackAndToastHost(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	fx.app.SetThemeMode(theme.ThemeDark)
	tt.Frame()

	// 1. Deprecated NavWhiteboards redirects cleanly to NavHome.
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavWhiteboards})
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavHome {
		t.Fatalf("NavWhiteboards must redirect to NavHome, got %+v", cur)
	}

	// 2. Cmd+N respects prefs.QuickCreateDefault == "whiteboard".
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.QuickCreateDefault = state.QuickCreateWhiteboard
	})
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavWhiteboard || cur.ID == "" {
		t.Fatalf("expected Cmd+N with QuickCreateDefault=whiteboard to create NavWhiteboard, got %+v", cur)
	}

	// 3. Cmd+N respects prefs.QuickCreateDefault == "note".
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.QuickCreateDefault = state.QuickCreateNote
	})
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavNote || cur.ID == "" {
		t.Fatalf("expected Cmd+N with QuickCreateDefault=note to create NavNote, got %+v", cur)
	}
	if got := fx.st.Prefs().LastCreatedKind; got != state.QuickCreateNote {
		t.Fatalf("LastCreatedKind = %q, want %q", got, state.QuickCreateNote)
	}

	// 4. Cmd+N respects prefs.QuickCreateDefault == "last" following LastCreatedKind == "whiteboard".
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.QuickCreateDefault = state.QuickCreateLast
		p.LastCreatedKind = state.QuickCreateWhiteboard
	})
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Frame()
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavWhiteboard || cur.ID == "" {
		t.Fatalf("expected Cmd+N with QuickCreateDefault=last & LastCreatedKind=whiteboard to create NavWhiteboard, got %+v", cur)
	}

	// 5. "从模板新建…" choice navigates cleanly to Templates view.
	fx.app.handleChromeNewDocChoice("from_template", nil)
	tt.Frame()
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavTemplates {
		t.Fatalf("expected from_template to navigate to NavTemplates, got %+v", cur)
	}

	// 6. App.pushToast routes into QuietToastHost rendered centered at Top: 52 inside MainView.
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})
	fx.app.pushToast(feedback.ToastProps{
		Title: "删除成功",
		Type:  feedback.ToastSuccess,
	})
	tt.Frame()
	if !tt.HasText("删除成功") {
		t.Fatal("expected pushToast to render inside MainView QuietToastHost")
	}
	rect, ok := tt.Find("删除成功")
	if !ok {
		t.Fatal("Find('删除成功') failed")
	}
	if rect.Y < QuietToastTopOffset || rect.Y > QuietToastTopOffset+22 {
		t.Errorf("toast Y=%v, expected centered capsule at Top=%v", rect.Y, QuietToastTopOffset)
	}
	toastCenterX := float64(rect.X + rect.W/2)
	workspaceCenterX := float64(fx.app.sidebarWidth+4) + float64(1280-(fx.app.sidebarWidth+4))/2
	if math.Abs(toastCenterX-workspaceCenterX) > 36 {
		t.Errorf("toast centerX=%.1f with sidebar open, expected centered over workspace near %.1f", toastCenterX, workspaceCenterX)
	}
	if !strings.Contains(fx.app.QuietToasts().Snapshot()[0].Message, "删除成功") {
		t.Errorf("expected QuietToasts queue to hold '删除成功', got %+v", fx.app.QuietToasts().Snapshot())
	}

	// When sidebar is collapsed, QuietToastHost switches smoothly back to full-window centering (640).
	fx.app.ToggleSidebar()
	tt.Frame()
	if rectCol, ok := tt.Find("删除成功"); !ok {
		t.Fatal("Find('删除成功') failed with collapsed sidebar")
	} else {
		collapsedCenterX := float64(rectCol.X + rectCol.W/2)
		if math.Abs(collapsedCenterX-640) > 36 {
			t.Errorf("toast centerX=%.1f with collapsed sidebar, expected full-window centered near 640", collapsedCenterX)
		}
	}
	fx.app.ToggleSidebar()
}

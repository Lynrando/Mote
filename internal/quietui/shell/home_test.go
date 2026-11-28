package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/quietui/whiteboard"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
)

type homeGalleryFixture struct {
	app           *App
	st            *state.AppState
	ops           *noteops.Service
	folderMainID  string
	folderEmptyID string
	subFolderID   string
	rootNoteID    string
	pinnedNoteID  string
	folderNoteID  string
	rootWBID      string
	sceneOnlyWBID string
	cleanup       func()
}

func newHomeGalleryFixture(t *testing.T) *homeGalleryFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	localStore, err := local.New(dir)
	if err != nil {
		_ = dbStore.Close()
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(dbStore, localStore, 20<<20, filepath.Join(dir, "cache", "thumbs"), 64)
	ops := noteops.NewService(dbStore, broker)
	settings := config.NewDesktopSettingsStore(cfg)

	mainFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "产品研发"})
	if err != nil {
		t.Fatalf("create main folder: %v", err)
	}
	emptyFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "空白目录"})
	if err != nil {
		t.Fatalf("create empty folder: %v", err)
	}
	subFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "架构方案", ParentID: &mainFolder.ID})
	if err != nil {
		t.Fatalf("create sub folder: %v", err)
	}

	coverBytes := makeSamplePNG(t, 48, 32, color.RGBA{R: 58, G: 133, B: 247, A: 255})
	uploaded, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(coverBytes), nil, nil)
	if err != nil {
		t.Fatalf("upload cover png: %v", err)
	}

	richDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 2},
				"content": []any{map[string]any{"type": "text", "text": "季度目标拆解"}},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "聚焦纯原生 GPU 渲染与极简安静写作体验。"}},
			},
			map[string]any{
				"type": "taskList",
				"content": []any{
					map[string]any{
						"type":    "taskItem",
						"attrs":   map[string]any{"checked": true},
						"content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "完成弹簧文件夹动效"}}}},
					},
					map[string]any{
						"type":    "taskItem",
						"attrs":   map[string]any{"checked": false},
						"content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "验收深浅色白板缩略图"}}}},
					},
				},
			},
			map[string]any{
				"type":    "callout",
				"attrs":   map[string]any{"variant": "info"},
				"content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "所有视觉严格使用 internal/design 体系"}}}},
			},
			map[string]any{
				"type":    "codeBlock",
				"attrs":   map[string]any{"language": "go"},
				"content": []any{map[string]any{"type": "text", "text": "design.NewSegmented(\"home-tab-seg\")"}},
			},
			map[string]any{
				"type": "table",
				"content": []any{
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableHeader", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "模块"}}}}},
							map[string]any{"type": "tableHeader", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "状态"}}}}},
						},
					},
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "画廊"}}}}},
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "就绪"}}}}},
						},
					},
				},
			},
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": uploaded.SHA256},
			},
		},
	}
	richJSON, _ := json.Marshal(richDoc)

	rootNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Beta 架构演进日志",
		ContentJSON: richJSON,
	})
	if err != nil {
		t.Fatalf("create root note: %v", err)
	}

	pinnedNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Alpha 置顶设计规范",
		Content: "保持界面克制，卡片底部零元数据噪音。",
		Pinned:  model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create pinned note: %v", err)
	}

	folderNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "渲染管线调研",
		Content:  "弹簧物理采用 4 步子迭代以适配 60Hz 与 120Hz 刷新率。",
		FolderID: &mainFolder.ID,
	})
	if err != nil {
		t.Fatalf("create folder note: %v", err)
	}

	// Create a second doc inside mainFolder so the folder has multiple peeking children.
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "接口契约清单",
		Content:  "零 lobe-mygo 与零 nativeui 依赖。",
		FolderID: &mainFolder.ID,
	}); err != nil {
		t.Fatalf("create second folder note: %v", err)
	}

	sampleScene := whiteboard.Scene{
		Version:  whiteboard.SceneVersion,
		Viewport: whiteboard.Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []whiteboard.Element{
			{
				ID:          "r1",
				Type:        whiteboard.ElementRect,
				X:           40,
				Y:           40,
				Width:       180,
				Height:      90,
				StrokeColor: "ink",
				FillColor:   "tint-blue",
				StrokeWidth: 2,
				Opacity:     1,
				Text:        "Quiet Shell",
			},
			{
				ID:      "s1",
				Type:    whiteboard.ElementSticky,
				X:       280,
				Y:       50,
				Width:   150,
				Height:  110,
				Tone:    "sun",
				Opacity: 1,
				Text:    "Pocket Folder",
			},
			{
				ID:           "a1",
				Type:         whiteboard.ElementArrow,
				X:            220,
				Y:            85,
				Width:        60,
				Height:       10,
				StrokeColor:  "#336df4",
				StrokeWidth:  2,
				Opacity:      1,
				EndArrowhead: whiteboard.ArrowheadArrow,
			},
		},
	}
	sceneBytes, _ := json.Marshal(sampleScene)
	thumbSVG := whiteboard.SceneToThumbnailSVG(sampleScene, nil)
	if strings.TrimSpace(thumbSVG) == "" {
		t.Fatal("expected non-empty SceneToThumbnailSVG from sample whiteboard scene")
	}

	rootWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:        "Gamma 系统拓扑白板",
		SceneJSON:    sceneBytes,
		ThumbnailSVG: thumbSVG,
	})
	if err != nil {
		t.Fatalf("create root whiteboard: %v", err)
	}

	// Standalone whiteboard with SceneJSON only (no stored ThumbnailSVG) to test live SceneToThumbnailSVG generation.
	sceneOnlyWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:     "实时矢量草图",
		FolderID:  &mainFolder.ID,
		SceneJSON: sceneBytes,
	})
	if err != nil {
		t.Fatalf("create scene-only whiteboard: %v", err)
	}

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.ThemeMode = contracts.ThemeLight
		p.HomeViewMode = state.HomeViewGrid
		p.HomeSortMode = state.SortModeUpdated
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	app := NewApp(st)
	cleanup := func() {
		app.Close()
		st.Close()
		_ = dbStore.Close()
	}

	return &homeGalleryFixture{
		app:           app,
		st:            st,
		ops:           ops,
		folderMainID:  mainFolder.ID,
		folderEmptyID: emptyFolder.ID,
		subFolderID:   subFolder.ID,
		rootNoteID:    rootNote.ID,
		pinnedNoteID:  pinnedNote.ID,
		folderNoteID:  folderNote.ID,
		rootWBID:      rootWB.ID,
		sceneOnlyWBID: sceneOnlyWB.ID,
		cleanup:       cleanup,
	}
}

func imageMeanLuminance(img *image.RGBA) float64 {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	var sum float64
	var count int
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			c := img.RGBAAt(x, y)
			sum += 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

// --- 1. Light & Dark Mixed Gallery Render (Pocket Folders + Note Previews + Whiteboard Cards) ---

func TestHomeGalleryLightAndDarkRenders(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	// Synchronously populate miniature preview & whiteboard thumbnail caches for deterministic verification.
	entry := fx.app.preloadHomePreviewSync(fx.rootNoteID)
	if entry == nil || len(entry.Blocks) < 5 {
		t.Fatalf("expected rich parsed preview blocks (>=5), got %+v", entry)
	}
	fx.app.preloadHomePreviewSync(fx.folderNoteID)
	genSVG := fx.app.preloadHomeWhiteboardThumbSync(fx.sceneOnlyWBID)
	if !strings.Contains(genSVG, "<svg") {
		t.Fatalf("expected live SceneToThumbnailSVG generation, got %q", genSVG)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1440, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Verify Quiet.md Top Action Row (icon-button-first Select & Sort) and unified mixed gallery contents.
	for _, want := range []string{
		"我的文档", "收藏",
		"产品研发", "空白目录", "4 项", "0 项",
		"Beta 架构演进日志", "季度目标拆解", "完成弹簧文件夹动效",
		"Alpha 置顶设计规范",
		"Gamma 系统拓扑白板",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected Light Home gallery to render %q, texts=%v", want, tt.Texts())
		}
	}
	for _, iconLabel := range []string{"批量管理", "排序"} {
		if _, ok := tt.Find(iconLabel); !ok {
			t.Fatalf("expected icon-only button %q to be accessible on Home action row", iconLabel)
		}
	}
	// Home topbar must be minimal (zero Import / Export / redundant Home topbar actions).
	for _, forbidden := range []string{"导入", "导出"} {
		if tt.HasText(forbidden) {
			t.Fatalf("expected Home UI to omit import/export text %q, texts=%v", forbidden, tt.Texts())
		}
	}

	// Verify NO bloated hero banner or dashed new-document card clutter.
	if tt.HasText("全部白板") || tt.HasText("独立白板") {
		t.Fatalf("expected unified mixed gallery without split whiteboard section, texts=%v", tt.Texts())
	}

	lightLum := imageMeanLuminance(tt.Image())
	if lightLum < 180 {
		t.Fatalf("expected bright Light mode canvas (mean luminance >= 180), got %.1f", lightLum)
	}

	// Verify Dark mode gallery renders cleanly with zero panics and distinct dark luminance.
	fx.app.SetThemeMode(contracts.ThemeDark)
	tt.Frame()
	tt.Frame()
	if !theme.Dark() {
		t.Fatal("expected Dark mode to be active")
	}
	if !tt.HasText("产品研发") || !tt.HasText("Gamma 系统拓扑白板") || !tt.HasText("Beta 架构演进日志") {
		t.Fatalf("expected Dark Home gallery to keep all mixed cards, texts=%v", tt.Texts())
	}
	darkLum := imageMeanLuminance(tt.Image())
	if darkLum > 85 {
		t.Fatalf("expected dark canvas in Dark mode (mean luminance <= 85), got %.1f", darkLum)
	}

	// Return to Light mode cleanly.
	fx.app.SetThemeMode(contracts.ThemeLight)
	tt.Frame()
}

// --- 2. Pocket Folder Critically Damped Spring Hover Animation ---

func TestFolderCardSpringHoverAnimation(t *testing.T) {
	fx := newFolderSpringFx()
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	restPose := computeFolderCardPose(220, 264, fx, 3)
	if len(restPose.papers) != 3 {
		t.Fatalf("expected 3 paper poses, got %d", len(restPose.papers))
	}

	// Step several frames while hovering (reduceMotion=false).
	now := t0
	stillMoving := false
	for i := 0; i < 6; i++ {
		now = now.Add(16 * time.Millisecond)
		stillMoving = fx.step(now, true, false, false)
	}
	if !stillMoving {
		t.Fatal("expected folder spring to still be animating after 96ms of hover")
	}
	// Front paper has higher stiffness than middle and rear, so it leads during rise.
	if !(fx.papers[0].p > fx.papers[1].p && fx.papers[1].p > fx.papers[2].p) {
		t.Fatalf("expected staggered paper spring rise p0 > p1 > p2, got %.3f, %.3f, %.3f",
			fx.papers[0].p, fx.papers[1].p, fx.papers[2].p)
	}

	// Step to convergence.
	for i := 0; i < 120; i++ {
		now = now.Add(16 * time.Millisecond)
		if !fx.step(now, true, false, false) {
			break
		}
	}
	if fx.open.p < 0.99 {
		t.Fatalf("expected hover spring to settle near 1.0, got %.4f", fx.open.p)
	}

	hoverPose := computeFolderCardPose(220, 264, fx, 3)
	if !(hoverPose.papers[0].cy < restPose.papers[0].cy-10) {
		t.Fatalf("expected front paper to spring-lift upward on hover (rest cy=%.1f, hover cy=%.1f)",
			restPose.papers[0].cy, hoverPose.papers[0].cy)
	}
	if !(hoverPose.papers[1].rotDeg > restPose.papers[1].rotDeg+1.0) {
		t.Fatalf("expected middle paper to fan tilt clockwise on hover (rest=%.2f, hover=%.2f)",
			restPose.papers[1].rotDeg, hoverPose.papers[1].rotDeg)
	}
	if !(hoverPose.papers[2].rotDeg < restPose.papers[2].rotDeg-1.0) {
		t.Fatalf("expected rear paper to fan tilt counter-clockwise on hover (rest=%.2f, hover=%.2f)",
			restPose.papers[2].rotDeg, hoverPose.papers[2].rotDeg)
	}

	// Drive real hover through Tester without ReduceMotion to ensure c.AnimationFrame() works smoothly.
	gf := newHomeGalleryFixture(t)
	defer gf.cleanup()
	tt := ui.NewTesterWith(gf.app.MainView, 1440, 900, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	tt.Frame()
	if rect, ok := tt.Find("产品研发"); ok {
		tt.Move(rect.X+rect.W/2, rect.Y-20)
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		tt.Advance(32 * time.Millisecond)
		tt.Frame()
	}
}

// --- 3. Favorites Tab, Subfolder Navigation & Calm Empty States ---

func TestHomeFavoritesTabSubfolderAndEmptyStates(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Switch to 收藏 tab via design.Segmented.
	fx.app.preloadHomePreviewSync(fx.rootNoteID)
	tt.Frame()
	if err := tt.Click("收藏"); err != nil {
		t.Fatalf("click 收藏 segment failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Alpha 置顶设计规范") || !tt.HasText("保持界面克制，卡片底部零元数据噪音。") {
		t.Fatalf("expected pinned note card in 收藏 tab, texts=%v", tt.Texts())
	}
	// Unpinned note preview & folder cards must be hidden from the Favorites gallery pane.
	if tt.HasText("季度目标拆解") || tt.HasText("4 项") {
		t.Fatalf("expected unpinned note and folders to be hidden in 收藏 tab, texts=%v", tt.Texts())
	}

	// Unpin the only favorited note to verify calm empty Favorites state.
	fx.app.ToggleNotePin(fx.pinnedNoteID, true)
	tt.Frame()
	if !tt.HasText("暂无收藏") || !tt.HasText("查看我的文档") {
		t.Fatalf("expected calm empty Favorites state, texts=%v", tt.Texts())
	}

	// Click "查看我的文档" to return to all docs.
	if err := tt.Click("查看我的文档"); err != nil {
		t.Fatalf("click 查看我的文档 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Beta 架构演进日志") {
		t.Fatalf("expected return to 我的文档 gallery, texts=%v", tt.Texts())
	}

	// Enter subfolder (RouteFolder): top action row shows folder title + sub-count.
	fx.app.OpenFolder(fx.folderMainID)
	tt.Frame()
	tt.Frame()
	if fx.app.CurrentRoute() != RouteFolder {
		t.Fatalf("expected RouteFolder, got %v", fx.app.CurrentRoute())
	}
	if !tt.HasText("产品研发") || !tt.HasText("4 项") || !tt.HasText("架构方案") || !tt.HasText("渲染管线调研") || !tt.HasText("实时矢量草图") {
		t.Fatalf("expected subfolder header + mixed subfolder/note/whiteboard cards, texts=%v", tt.Texts())
	}

	// Enter empty folder -> calm empty state with primary & outline actions.
	fx.app.OpenFolder(fx.folderEmptyID)
	tt.Frame()
	if !tt.HasText("文件夹为空") || !tt.HasText("新建笔记") || !tt.HasText("新建白板") {
		t.Fatalf("expected calm empty folder state, texts=%v", tt.Texts())
	}
}

// --- 4. Sort Popover Menu & Finder-Style List View ---

func TestHomeSortMenuAndFinderListView(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Open Sort design.Popover.Menu.
	if err := tt.Click("排序"); err != nil {
		t.Fatalf("click 排序 button failed: %v", err)
	}
	tt.Frame()
	for _, item := range []string{"手动排序", "最近修改", "最近创建", "标题 A→Z"} {
		if !tt.HasText(item) {
			t.Fatalf("expected sort menu item %q, texts=%v", item, tt.Texts())
		}
	}

	// Pick "标题 A→Z" and verify UIPrefs persistence + ordering.
	if err := tt.Click("标题 A→Z"); err != nil {
		t.Fatalf("click 标题 A→Z failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().HomeSortMode; got != state.SortModeTitle {
		t.Fatalf("expected HomeSortMode=title, got %q", got)
	}
	if fx.app.homeState().sortMenuOpen {
		t.Fatal("expected sort menu to close after selecting an option")
	}

	// Switch to Finder-style List View via setHomeViewMode and test Light & Dark list renders.
	fx.app.setHomeViewMode(state.HomeViewList)
	tt.Frame()
	tt.Frame()
	if got := fx.st.Prefs().HomeViewMode; got != state.HomeViewList {
		t.Fatalf("expected HomeViewMode=list, got %q", got)
	}
	for _, col := range []string{"标题", "修改时间", "创建时间", "产品研发", "Beta 架构演进日志", "Gamma 系统拓扑白板"} {
		if !tt.HasText(col) {
			t.Fatalf("expected Finder list view text %q, texts=%v", col, tt.Texts())
		}
	}

	// Clicking active "标题" column header flips sort direction Asc -> Desc.
	if fx.app.homeState().sortDir != sortDirAsc {
		t.Fatalf("expected initial title sortDir=Asc, got %v", fx.app.homeState().sortDir)
	}
	if err := tt.Click("标题"); err != nil {
		t.Fatalf("click list column header 标题 failed: %v", err)
	}
	tt.Frame()
	if fx.app.homeState().sortDir != sortDirDesc {
		t.Fatalf("expected second click on 标题 to flip sortDir=Desc, got %v", fx.app.homeState().sortDir)
	}

	// Clicking "创建时间" switches sort mode to created.
	if err := tt.Click("创建时间"); err != nil {
		t.Fatalf("click list column header 创建时间 failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().HomeSortMode; got != state.SortModeCreated {
		t.Fatalf("expected HomeSortMode=created, got %q", got)
	}

	// Render List View in Dark mode cleanly.
	fx.app.SetThemeMode(contracts.ThemeDark)
	tt.Frame()
	if !tt.HasText("修改时间") || !tt.HasText("Gamma 系统拓扑白板") {
		t.Fatalf("expected Dark list view to render cleanly, texts=%v", tt.Texts())
	}

	// Click icon-only Grid segment inside the view switcher (just right of 排序 button) to return to Grid view.
	if sortRect, ok := tt.Find("排序"); ok {
		// View switcher sits 8pt to the right of the 排序 button; first segment is view-grid.
		tt.ClickAt(sortRect.X+sortRect.W+24, sortRect.Y+sortRect.H/2)
		tt.Frame()
		if got := fx.st.Prefs().HomeViewMode; got != state.HomeViewGrid {
			t.Fatalf("expected clicking view-grid segment to persist grid mode, got %q", got)
		}
	}
}

// --- 5. Card & Folder Context Menus (design.Popover.Menu) ---

func TestHomeCardAndFolderContextMenus(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()
	fx.app.preloadHomePreviewSync(fx.rootNoteID)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Right-click inside the note card body (unique to the gallery card, not the sidebar row).
	if err := tt.RightClick("季度目标拆解"); err != nil {
		t.Fatalf("RightClick note card failed: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"打开", "收藏", "重命名", "移动到", "创建副本", "删除"} {
		if !tt.HasText(want) {
			t.Fatalf("expected doc context menu item %q, texts=%v", want, tt.Texts())
		}
	}
	// Trigger "创建副本" from the menu -> creates a duplicate and opens it.
	if err := tt.Click("创建副本"); err != nil {
		t.Fatalf("click 创建副本 failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote {
		t.Fatalf("expected DuplicateNote to open copied note, got route=%v", fx.app.CurrentRoute())
	}

	// Return Home and right-click the pocket folder card's "4 项" count label -> opens folder design.Popover.Menu.
	fx.app.OpenHome()
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("4 项"); err != nil {
		t.Fatalf("RightClick folder card failed: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"打开", "重命名", "新建子文档", "删除"} {
		if !tt.HasText(want) {
			t.Fatalf("expected folder context menu item %q, texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("打开"); err != nil {
		t.Fatalf("click folder menu 打开 failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteFolder || fx.app.CurrentTarget().ID != fx.folderMainID {
		t.Fatalf("expected folder menu 打开 to navigate to %s, got route=%v target=%+v",
			fx.folderMainID, fx.app.CurrentRoute(), fx.app.CurrentTarget())
	}
}

// --- 6. Batch Selection, Floating design.Toolbar, Batch Move & Batch Delete + Undo Toast ---

func TestHomeBatchSelectAndDeleteWithUndoToast(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()
	fx.app.preloadHomePreviewSync(fx.rootNoteID)

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Enter batch mode via top action row button.
	if err := tt.Click("批量管理"); err != nil {
		t.Fatalf("click 批量管理 failed: %v", err)
	}
	tt.Frame()
	if !fx.app.homeState().batchMode {
		t.Fatal("expected batchMode=true after clicking 批量管理")
	}
	// Floating toolbar should NOT appear while 0 items are selected.
	if tt.HasText("已选 0 项") {
		t.Fatal("expected floating batch toolbar to appear only when >= 1 item is selected")
	}

	// Click two gallery cards in batch mode (note card preview + empty pocket folder card).
	if err := tt.Click("季度目标拆解"); err != nil {
		t.Fatalf("select note card in batch mode failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("已选 1 项") {
		t.Fatalf("expected floating toolbar '已选 1 项', texts=%v", tt.Texts())
	}

	if err := tt.Click("0 项"); err != nil {
		t.Fatalf("select folder card in batch mode failed: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"已选 2 项", "收藏", "移动到", "删除", "全选", "取消"} {
		if !tt.HasText(want) {
			t.Fatalf("expected floating batch toolbar control %q, texts=%v", want, tt.Texts())
		}
	}

	// Trigger batch delete -> soft-deletes both items and shows ToastUndo with "撤销".
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("click batch 删除 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if fx.app.homeState().batchMode {
		t.Fatal("expected batchMode to exit after batch delete")
	}
	if _, ok := fx.st.FindNote(fx.rootNoteID); ok {
		t.Fatal("expected rootNote to be soft-deleted after batch delete")
	}
	if _, ok := fx.st.FindFolder(fx.folderEmptyID); ok {
		t.Fatal("expected emptyFolder to be soft-deleted after batch delete")
	}
	if !tt.HasText("撤销") {
		t.Fatalf("expected Undo toast with '撤销' action after batch delete, texts=%v", tt.Texts())
	}

	// Click "撤销" on the ToastUndo -> restores BOTH deleted items!
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("click ToastUndo 撤销 failed: %v", err)
	}
	tt.Frame()
	if _, ok := fx.st.FindNote(fx.rootNoteID); !ok {
		t.Fatal("expected Undo toast to restore deleted note")
	}
	if _, ok := fx.st.FindFolder(fx.folderEmptyID); !ok {
		t.Fatal("expected Undo toast to restore deleted folder")
	}

	// Verify batch Move dialog works cleanly too.
	if err := tt.Click("批量管理"); err != nil {
		t.Fatalf("re-enter 批量管理 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("季度目标拆解"); err != nil {
		t.Fatalf("select note for batch move failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("移动到"); err != nil {
		t.Fatalf("click batch 移动到 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("移动 1 项到") || !tt.HasText("我的文档（根目录）") {
		t.Fatalf("expected batch move dialog, texts=%v", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("close batch move dialog failed: %v", err)
	}
	tt.Frame()
	if fx.app.homeState().batchMoveOpen {
		t.Fatal("expected batch move dialog to close")
	}
}

// --- 7. Responsive 2/3/4/5 Column Grid & Exact 5:6 Card Proportions ---

func TestHomeResponsiveGridMetrics(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	prefs := fx.st.Prefs()
	prefs.SidebarCollapsed = true

	cases := []struct {
		winW     int
		wantCols int
	}{
		{560, 2},
		{760, 3},
		{1080, 4},
		{1440, 4},
	}
	for _, tc := range cases {
		var gotCols int
		var gotW, gotH float32
		tt := ui.NewTester(func(c *ui.Context) {
			gotCols, gotW, gotH = fx.app.computeHomeGridMetrics(c, prefs)
			ui.Box(c).Fill()
		}, tc.winW, 800)
		tt.Frame()
		if gotCols != tc.wantCols {
			t.Fatalf("winW=%d: expected %d cols, got %d", tc.winW, tc.wantCols, gotCols)
		}
		wantH := gotW * 6.0 / 5.0
		if diff := gotH - wantH; diff < -0.01 || diff > 0.01 {
			t.Fatalf("winW=%d: expected exact 5:6 ratio cardH=%.2f, got %.2f", tc.winW, wantH, gotH)
		}
	}
}

// --- 8. Whiteboard Light & Dark Thumbnail SVG Adaptation ---

func TestHomeWhiteboardLightDarkSVGAdaptation(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	sum, ok := fx.st.FindWhiteboard(fx.rootWBID)
	if !ok {
		t.Fatal("expected root whiteboard summary")
	}
	doc := state.DocItem{
		Kind:         state.DocKindWhiteboard,
		ID:           sum.ID,
		Title:        sum.Title,
		ThumbnailSVG: sum.ThumbnailSVG,
		UpdatedAt:    sum.UpdatedAt,
	}

	lightSVG := fx.app.resolveHomeWhiteboardThumbSVG(doc, false)
	if lightSVG == nil {
		t.Fatal("expected non-nil parsed Light whiteboard thumbnail SVG")
	}

	adapted := adaptHomeWhiteboardSVGForDark(doc.ThumbnailSVG)
	if strings.Contains(strings.ToLower(adapted), "#0a0a0a") {
		t.Fatalf("expected Dark SVG adapter to remap #0a0a0a ink, got: %s", adapted)
	}
	if !strings.Contains(strings.ToLower(adapted), "#1e2c44") {
		t.Fatalf("expected Dark SVG adapter to remap tint-blue #edf3ff -> #1e2c44, got: %s", adapted)
	}

	darkSVG := fx.app.resolveHomeWhiteboardThumbSVG(doc, true)
	if darkSVG == nil {
		t.Fatal("expected non-nil parsed Dark whiteboard thumbnail SVG")
	}
}

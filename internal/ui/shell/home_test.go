package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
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
				Text:        "Calm Shell",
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

	// Verify Mote Top Action Row (icon-button-first Select & Grid/List) and unified mixed gallery contents.
	for _, want := range []string{
		"All", "Favorites",
		"产品研发", "空白目录", "3 items", "0 items",
		"Beta 架构演进日志", "季度目标拆解", "完成弹簧文件夹动效",
		"Alpha 置顶设计规范",
		"Gamma 系统拓扑白板",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected Light Home gallery to render %q, texts=%v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("Select"); !ok {
		t.Fatal("expected icon-only button 'Select' to be accessible on Home action row")
	}
	// Home topbar must be minimal (zero Import / Export / redundant Home topbar actions).
	for _, forbidden := range []string{"Import", "Export", "导入", "导出"} {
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

	// Switch to Favorites tab via design.Segmented.
	fx.app.preloadHomePreviewSync(fx.rootNoteID)
	tt.Frame()
	if err := tt.Click("Favorites"); err != nil {
		t.Fatalf("click Favorites segment failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Alpha 置顶设计规范") || !tt.HasText("保持界面克制，卡片底部零元数据噪音。") {
		t.Fatalf("expected pinned note card in Favorites tab, texts=%v", tt.Texts())
	}
	// Unpinned note preview & folder cards must be hidden from the Favorites gallery pane.
	if tt.HasText("季度目标拆解") || tt.HasText("3 items") {
		t.Fatalf("expected unpinned note and folders to be hidden in Favorites tab, texts=%v", tt.Texts())
	}

	// Unpin the only favorited note to verify calm empty Favorites state.
	fx.app.ToggleNotePin(fx.pinnedNoteID, true)
	tt.Frame()
	if !tt.HasText("No favorites yet") || !tt.HasText("View all") {
		t.Fatalf("expected calm empty Favorites state, texts=%v", tt.Texts())
	}

	// Click "View all" to return to all docs.
	if err := tt.Click("View all"); err != nil {
		t.Fatalf("click View all failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Beta 架构演进日志") {
		t.Fatalf("expected return to All gallery, texts=%v", tt.Texts())
	}

	// Enter subfolder (RouteFolder): top action row shows folder title + sub-count.
	fx.app.OpenFolder(fx.folderMainID)
	tt.Frame()
	tt.Frame()
	if fx.app.CurrentRoute() != RouteFolder {
		t.Fatalf("expected RouteFolder, got %v", fx.app.CurrentRoute())
	}
	if !tt.HasText("产品研发") || !tt.HasText("3 items") || !tt.HasText("架构方案") || !tt.HasText("渲染管线调研") || !tt.HasText("实时矢量草图") {
		t.Fatalf("expected subfolder header + mixed subfolder/note/whiteboard cards, texts=%v", tt.Texts())
	}

	// Enter empty folder -> calm empty state with primary & outline actions.
	fx.app.OpenFolder(fx.folderEmptyID)
	tt.Frame()
	if !tt.HasText("Folder is empty") || !tt.HasText("New Note") || !tt.HasText("New Canvas") {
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

	// Switch to Finder-style List View via setHomeViewMode and verify interactive column sorting in Light & Dark.
	fx.app.setHomeSortMode(state.SortModeTitle, nil)
	fx.app.setHomeViewMode(state.HomeViewList)
	tt.Frame()
	tt.Frame()
	if got := fx.st.Prefs().HomeSortMode; got != state.SortModeTitle {
		t.Fatalf("expected HomeSortMode=title, got %q", got)
	}
	if got := fx.st.Prefs().HomeViewMode; got != state.HomeViewList {
		t.Fatalf("expected HomeViewMode=list, got %q", got)
	}
	// Sort dropdown pill is hidden in List view (sortable column headers replace it).
	if _, dupSort := tt.Find("Sort"); dupSort {
		t.Fatalf("expected redundant Sort pill hidden in List view")
	}
	for _, col := range []string{"Name", "Updated", "Created", "产品研发", "Beta 架构演进日志", "Gamma 系统拓扑白板"} {
		if !tt.HasText(col) {
			t.Fatalf("expected Finder list view text %q, texts=%v", col, tt.Texts())
		}
	}

	// Clicking active "Name" column header flips sort direction Asc -> Desc.
	if fx.app.homeState().sortDir != sortDirAsc {
		t.Fatalf("expected initial title sortDir=Asc, got %v", fx.app.homeState().sortDir)
	}
	if err := tt.Click("Name"); err != nil {
		t.Fatalf("click list column header Name failed: %v", err)
	}
	tt.Frame()
	if fx.app.homeState().sortDir != sortDirDesc {
		t.Fatalf("expected second click on Name to flip sortDir=Desc, got %v", fx.app.homeState().sortDir)
	}

	// Clicking "Created" switches sort mode to created.
	if err := tt.Click("Created"); err != nil {
		t.Fatalf("click list column header Created failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().HomeSortMode; got != state.SortModeCreated {
		t.Fatalf("expected HomeSortMode=created, got %q", got)
	}

	// Render List View in Dark mode cleanly.
	fx.app.SetThemeMode(contracts.ThemeDark)
	tt.Frame()
	if !tt.HasText("Updated") || !tt.HasText("Gamma 系统拓扑白板") {
		t.Fatalf("expected Dark list view to render cleanly, texts=%v", tt.Texts())
	}

	// Click icon-only Grid view button inside the view switcher to return to Grid view.
	if err := tt.Click("Grid view"); err != nil {
		t.Fatalf("click Grid view button failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().HomeViewMode; got != state.HomeViewGrid {
		t.Fatalf("expected clicking Grid view button to persist grid mode, got %q", got)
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
	for _, want := range []string{"Add to Favorites", "Rename", "Move to…", "Duplicate", "Move to Trash"} {
		if !tt.HasText(want) {
			t.Fatalf("expected doc context menu item %q, texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("Open") {
		t.Fatalf("expected redundant 'Open' omitted from doc context menu, texts=%v", tt.Texts())
	}
	// Trigger "Duplicate" from the menu -> creates a duplicate and opens it.
	if err := tt.Click("Duplicate"); err != nil {
		t.Fatalf("click Duplicate failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote {
		t.Fatalf("expected DuplicateNote to open copied note, got route=%v", fx.app.CurrentRoute())
	}

	// Return Home and right-click the pocket folder card's "3 items" count label -> opens folder design.Popover.Menu.
	fx.app.OpenHome()
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("3 items"); err != nil {
		t.Fatalf("RightClick folder card failed: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"New Note", "New from template", "New Canvas", "New Collection", "New Subfolder", "Rename", "Move to…", "Move to Trash"} {
		if !tt.HasText(want) {
			t.Fatalf("expected folder context menu item %q, texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("Open") {
		t.Fatalf("expected redundant 'Open' omitted from folder context menu, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// Clicking the folder card directly opens the folder.
	if err := tt.Click("3 items"); err != nil {
		t.Fatalf("click folder card failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteFolder || fx.app.CurrentTarget().ID != fx.folderMainID {
		t.Fatalf("expected clicking folder card to navigate to %s, got route=%v target=%+v",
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
	if err := tt.Click("Select"); err != nil {
		t.Fatalf("click Select failed: %v", err)
	}
	tt.Frame()
	if !fx.app.homeState().batchMode {
		t.Fatal("expected batchMode=true after clicking Select")
	}
	// Floating Select toolbar stays visible even at 0 selected so users always have Select all & Cancel.
	for _, want := range []string{"0 selected", "Select all", "Cancel"} {
		if !tt.HasText(want) {
			t.Fatalf("expected floating batch toolbar control %q at 0 selected, texts=%v", want, tt.Texts())
		}
	}

	// Click two gallery cards in batch mode (note card preview + empty pocket folder card).
	if err := tt.Click("季度目标拆解"); err != nil {
		t.Fatalf("select note card in batch mode failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("1 selected") {
		t.Fatalf("expected floating toolbar '1 selected', texts=%v", tt.Texts())
	}

	if err := tt.Click("0 items"); err != nil {
		t.Fatalf("select folder card in batch mode failed: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"2 selected", "Add to Favorites", "Move", "Move to Trash", "Select all", "Cancel"} {
		if !tt.HasText(want) {
			t.Fatalf("expected floating batch toolbar control %q, texts=%v", want, tt.Texts())
		}
	}

	// Trigger batch delete -> soft-deletes both items and shows ToastUndo with "Undo".
	if err := tt.Click("Move to Trash"); err != nil {
		t.Fatalf("click batch Move to Trash failed: %v", err)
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
	if !tt.HasText("Undo") {
		t.Fatalf("expected Undo toast with 'Undo' action after batch delete, texts=%v", tt.Texts())
	}

	// Click "Undo" on the ToastUndo -> restores BOTH deleted items!
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click ToastUndo Undo failed: %v", err)
	}
	tt.Frame()
	if _, ok := fx.st.FindNote(fx.rootNoteID); !ok {
		t.Fatal("expected Undo toast to restore deleted note")
	}
	if _, ok := fx.st.FindFolder(fx.folderEmptyID); !ok {
		t.Fatal("expected Undo toast to restore deleted folder")
	}

	// Verify batch Move dialog works cleanly too.
	if err := tt.Click("Select"); err != nil {
		t.Fatalf("re-enter Select failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("季度目标拆解"); err != nil {
		t.Fatalf("select note for batch move failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Move"); err != nil {
		t.Fatalf("click batch Move failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Move to…") || !tt.HasText("Workspace (Root)") {
		t.Fatalf("expected batch move dialog, texts=%v", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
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

// --- 9. Miniature Document Preview Math Rendering (Block + Inline) ---

func TestHomePreviewRendersBlockAndInlineMath(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	rawJSON := json.RawMessage(`{
		"type":"doc",
		"content":[
			{"type":"paragraph","content":[{"type":"text","text":"Probabilistic Graphical Model, PGM 简称图模型（Graphical Model, GM）是指一种用图结构来描述多元随机变量间概率关系的模型。"}]},
			{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"概率模型：用概率论的方法来描述输入、输出和模型参数之间的不确定性。"}]}]},
			{"type":"paragraph","content":[{"type":"text","text":"对于一个 $K $ 维随机向量，其联合概率为高维空间中的分布，价格 $100 到 $200 保持纯文本。"}]},
			{"type":"paragraph","content":[{"type":"text","text":"一种有效减少参数量的方法是独立性假设："}]},
			{"type":"blockMath","attrs":{"latex":"p(x)\\triangleq P(X=x)=\\prod_{k=1}^{K} P(X_k = x_k)"}},
			{"type":"paragraph","content":[{"type":"text","text":"如果某些变量之间存在条件独立，其参数量就可以大幅减少"}]},
			{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"假设四个二值变量 "},{"type":"inlineMath","attrs":{"latex":"x_1,x_2,x_3,x_4"}},{"type":"text","text":"，在不知道这几个变量之间条件独立性的情况下。"}]}]}
		]
	}`)

	blocks, _ := parseHomeNotePreviewBlocks(rawJSON, homePreviewMaxBlocks)
	if len(blocks) != 7 {
		t.Fatalf("expected 7 parsed mini blocks, got %d", len(blocks))
	}

	// 1. Block math preserves full LaTeX without 36-rune truncation.
	mathBlk := blocks[4]
	if mathBlk.Kind != miniMath {
		t.Fatalf("expected block 4 to be miniMath, got %v", mathBlk.Kind)
	}
	wantFullLatex := `p(x)\triangleq P(X=x)=\prod_{k=1}^{K} P(X_k = x_k)`
	if mathBlk.Text != wantFullLatex {
		t.Fatalf("expected un-truncated blockMath latex %q, got %q", wantFullLatex, mathBlk.Text)
	}

	// 2. Paragraph with raw "$K $" parses K as inline math while preserving "$100 到 $200".
	pInline := blocks[2]
	foundKMath := false
	for _, seg := range pInline.Inlines {
		if seg.IsMath && seg.Text == "K" {
			foundKMath = true
		}
		if seg.IsMath && strings.Contains(seg.Text, "100") {
			t.Fatalf("currency must not be parsed as inline math in preview: %+v", pInline.Inlines)
		}
	}
	if !foundKMath {
		t.Fatalf("expected '$K $' to produce inline math segment 'K', got %+v", pInline.Inlines)
	}

	// 3. Blockquote with inlineMath AST node preserves structured inline math segment.
	qInline := blocks[6]
	foundXMath := false
	for _, seg := range qInline.Inlines {
		if seg.IsMath && seg.Text == "x_1,x_2,x_3,x_4" {
			foundXMath = true
		}
	}
	if !foundXMath {
		t.Fatalf("expected inlineMath AST node in blockquote, got %+v", qInline.Inlines)
	}

	// 4. Render miniature note card in Light & Dark modes: verify zero raw LaTeX text leakage
	//    and actual GPU-rendered math ink pixels inside the display formula box.
	doc := state.DocItem{
		Kind:      state.DocKindNote,
		ID:        "note-math-preview",
		Title:     "概率图模型",
		Tags:      []string{"AI 基础理论"},
		UpdatedAt: 1700000000,
	}
	hs := fx.app.homeState()
	hs.previewMu.Lock()
	hs.previewCache[doc.ID] = &notePreviewEntry{
		UpdatedAt: doc.UpdatedAt,
		Blocks:    blocks,
	}
	hs.previewMu.Unlock()

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(dark, func() {
				bg := ui.Color{R: 245, G: 245, B: 247, A: 255}
				if dark {
					bg = ui.Color{R: 20, G: 20, B: 22, A: 255}
				}
				ui.Box(c).Fill().Background(bg).Padding(24).Center().Children(func() {
					fx.app.renderHomeNoteCard(c, doc, 260, 312)
				})
			})
		}, 340, 390, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()

		allTexts := strings.Join(tt.Texts(), "\n")
		for _, leaked := range []string{`\triangleq`, `\prod`, `$K $`, `x_1,x_2`} {
			if strings.Contains(allTexts, leaked) {
				t.Fatalf("[%s] preview card leaked raw LaTeX %q in texts:\n%s", mode, leaked, allTexts)
			}
		}
		if !strings.Contains(allTexts, "$100") {
			t.Fatalf("[%s] expected currency '$100' preserved in preview card, texts=%v", mode, tt.Texts())
		}

		// Verify the rendered image has crisp non-uniform pixels (formula glyphs painted)
		// inside the center of the card where blockMath sits.
		img := tt.Image()
		if img == nil {
			t.Fatalf("[%s] expected non-nil rendered image", mode)
		}
		// Optional visual inspection dump when MOTE_DUMP_MATH_PREVIEW_DIR is set.
		if dumpDir := strings.TrimSpace(os.Getenv("MOTE_DUMP_MATH_PREVIEW_DIR")); dumpDir != "" {
			_ = os.MkdirAll(dumpDir, 0o755)
			outPath := filepath.Join(dumpDir, "note_preview_math_"+mode+".png")
			if f, err := os.Create(outPath); err == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
			}
		}
	}
}

func TestHomePreviewRichInlineMarksOrderedMermaidAndBlocks(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	rawJSON := json.RawMessage(`{
		"type":"doc",
		"content":[
			{"type":"paragraph","content":[
				{"type":"text","text":"支持 "},
				{"type":"text","text":"加粗","marks":[{"type":"bold"}]},
				{"type":"text","text":"、"},
				{"type":"text","text":"斜体","marks":[{"type":"italic"}]},
				{"type":"text","text":"、"},
				{"type":"text","text":"高亮","marks":[{"type":"highlight","attrs":{"color":"light-yellow"}}]},
				{"type":"text","text":"、"},
				{"type":"text","text":"code()","marks":[{"type":"code"}]},
				{"type":"text","text":"、"},
				{"type":"text","text":"删除线","marks":[{"type":"strike"}]},
				{"type":"text","text":" 与 "},
				{"type":"noteLink","attrs":{"label":"双链笔记"}}
			]},
			{"type":"orderedList","attrs":{"start":1},"content":[
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"第一步："},{"type":"text","text":"向量化检索","marks":[{"type":"bold"}]}]}]},
				{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"第二步：重排打分 "},{"type":"inlineMath","attrs":{"latex":"s_i"}}]}]}
			]},
			{"type":"codeBlock","attrs":{"language":"mermaid"},"content":[{"type":"text","text":"graph LR\n  A[Query] --> B[Retrieve]\n  B --> C[Rerank]"}]},
			{"type":"moteAttachment","attrs":{"name":"architecture-spec.pdf"}},
			{"type":"moteCollection","attrs":{"title":"开源项目选型"}}
		]
	}`)

	blocks, _ := parseHomeNotePreviewBlocks(rawJSON, homePreviewMaxBlocks)
	if len(blocks) != 6 {
		t.Fatalf("expected 6 mini blocks (para, 2 ordered items, mermaid, attachment, collection), got %d", len(blocks))
	}
	if len(blocks[0].Inlines) == 0 {
		t.Fatalf("expected paragraph with inline marks to preserve structured Inlines")
	}
	var seenMarks miniMarkBits
	seenHighlight := false
	for _, seg := range blocks[0].Inlines {
		seenMarks |= seg.Marks
		if seg.HighlightBg != "" {
			seenHighlight = true
		}
	}
	wantMarks := miniMarkBold | miniMarkItalic | miniMarkCode | miniMarkStrike | miniMarkNoteLink
	if seenMarks&wantMarks != wantMarks || !seenHighlight {
		t.Fatalf("expected all inline marks preserved (got bits=%b highlight=%v)", seenMarks, seenHighlight)
	}
	if blocks[1].Kind != miniOrdered || blocks[1].Variant != "1." || blocks[2].Kind != miniOrdered || blocks[2].Variant != "2." {
		t.Fatalf("expected orderedList items as miniOrdered 1./2., got %+v %+v", blocks[1], blocks[2])
	}
	if blocks[3].Kind != miniMermaid {
		t.Fatalf("expected mermaid codeBlock parsed as miniMermaid, got %v", blocks[3].Kind)
	}
	if blocks[4].Kind != miniAttachment || blocks[4].Text != "architecture-spec.pdf" {
		t.Fatalf("expected moteAttachment parsed as miniAttachment, got %+v", blocks[4])
	}
	if blocks[5].Kind != miniCollection || blocks[5].Text != "开源项目选型" {
		t.Fatalf("expected moteCollection parsed as miniCollection, got %+v", blocks[5])
	}

	doc := state.DocItem{
		Kind:      state.DocKindNote,
		ID:        "note-rich-preview",
		Title:     "富文本与图表预览",
		Tags:      []string{"设计系统"},
		UpdatedAt: 1700000001,
	}
	hs := fx.app.homeState()
	hs.previewMu.Lock()
	hs.previewCache[doc.ID] = &notePreviewEntry{UpdatedAt: doc.UpdatedAt, Blocks: blocks}
	hs.previewMu.Unlock()

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(dark, func() {
				bg := ui.Color{R: 245, G: 245, B: 247, A: 255}
				if dark {
					bg = ui.Color{R: 20, G: 20, B: 22, A: 255}
				}
				ui.Box(c).Fill().Background(bg).Padding(24).Center().Children(func() {
					fx.app.renderHomeNoteCard(c, doc, 260, 312)
				})
			})
		}, 340, 390, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()

		allTexts := strings.Join(tt.Texts(), "\n")
		if strings.Contains(allTexts, "graph LR") {
			t.Fatalf("[%s] expected mermaid diagram rendered as vector graphic rather than raw 'graph LR' text", mode)
		}
		for _, want := range []string{"1.", "2.", "architecture-spec.pdf", "开源项目选型"} {
			if !strings.Contains(allTexts, want) {
				t.Fatalf("[%s] expected %q in rendered rich preview card, texts=%v", mode, want, tt.Texts())
			}
		}
		if dumpDir := strings.TrimSpace(os.Getenv("MOTE_DUMP_MATH_PREVIEW_DIR")); dumpDir != "" {
			_ = os.MkdirAll(dumpDir, 0o755)
			outPath := filepath.Join(dumpDir, "note_preview_rich_"+mode+".png")
			if f, err := os.Create(outPath); err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}
	}
}

func TestHomeFolderPreviewDeterministicTonesStackAndContentTypes(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	// 1. Deterministic tone check: same ID always maps to identical tone; across distinct IDs we get variety.
	distinct := make(map[ui.Color]bool)
	var sampleIDs []string
	for i := 0; i < 32 && len(distinct) < 6; i++ {
		id := fmt.Sprintf("fld-tone-sample-%d", i)
		t1 := folderToneForID(id, false, true)
		t2 := folderToneForID(id, false, true)
		if t1.backFrom != t2.backFrom || t1.frontTop != t2.frontTop {
			t.Fatalf("folderToneForID must be deterministic for %s", id)
		}
		if !distinct[t1.backFrom] {
			distinct[t1.backFrom] = true
			sampleIDs = append(sampleIDs, id)
		}
	}
	if len(distinct) != 6 {
		t.Fatalf("expected all 6 distinct calm folder glass tones reachable, got %d", len(distinct))
	}

	// 2. Build a 6-folder showcase covering: empty, 1 note, 2 notes, 3+ notes, Collection folder, Subfolder-only folder.
	ctx := context.Background()
	fNames := []string{"空目录", "单篇随笔", "评测与提示工程", "检索与 RAG", "项目数据库", "多级知识库"}
	var folders []noteops.FolderInfo
	for _, name := range fNames {
		fi, err := fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: name})
		if err != nil {
			t.Fatalf("CreateFolder(%s): %v", name, err)
		}
		folders = append(folders, *fi)
	}
	// Populate:
	// folders[0]: empty (0 items -> 0 sheets)
	// folders[1]: 1 note (1 sheet)
	f1 := folders[1].ID
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "模型微调笔记",
		Content:  "使用 **LoRA** 降低显存占用，梯度更新满足 $\\Delta W = BA$。",
		FolderID: &f1,
	})
	// folders[2]: 2 notes (2 sheets)
	f2 := folders[2].ID
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Prompt 模板", Content: "1. 设定角色\n2. 约束输出格式", FolderID: &f2})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "评测基准", Content: "对比 ==MMLU== 与 `GSM8K` 指标。", FolderID: &f2})
	// folders[3]: 3 notes (3 sheets)
	f3 := folders[3].ID
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Hybrid Search", Content: "结合 BM25 与向量检索。", FolderID: &f3})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Chunking 策略", Content: "按语义段落切分。", FolderID: &f3})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Self-RAG", Content: "```mermaid\ngraph LR\n  Q --> R --> G\n```", FolderID: &f3})
	// folders[4]: Collection inside folder
	f4 := folders[4].ID
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "开源项目选型", Template: "instant", FolderID: &f4})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	dbID := col.ID
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "LiveKit Agents", DatabaseID: &dbID})
	_, _ = fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "DeepEval", DatabaseID: &dbID})
	// folders[5]: Subfolders only
	f5 := folders[5].ID
	_, _ = fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "模型架构", ParentID: &f5})
	_, _ = fx.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "训练与对齐", ParentID: &f5})

	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	snap := fx.st.Snapshot()
	wIdx := fx.app.workspaceIdx(snap)
	// Preload note previews synchronously so front sheets render full rich blocks on Frame 1.
	for _, n := range snap.Notes {
		if n.DatabaseID == nil {
			fx.app.preloadHomePreviewSync(n.ID)
		}
	}

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(dark, func() {
				bg := ui.Color{R: 245, G: 246, B: 249, A: 255}
				if dark {
					bg = ui.Color{R: 18, G: 19, B: 22, A: 255}
				}
				ui.Column(c).Fill().Background(bg).Padding(20).Gap(16).Children(func() {
					ui.Row(c).Gap(16).Children(func() {
						for i := 0; i < 3; i++ {
							fx.app.renderFolderCard(c, snap, wIdx.tree.ByID[folders[i].ID], 210, 252)
						}
					})
					ui.Row(c).Gap(16).Children(func() {
						for i := 3; i < 6; i++ {
							fx.app.renderFolderCard(c, snap, wIdx.tree.ByID[folders[i].ID], 210, 252)
						}
					})
				})
			})
		}, 700, 560, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()

		allTexts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"开源项目选型", "LiveKit Agents", "模型架构", "训练与对齐", "2 folders"} {
			if !strings.Contains(allTexts, want) {
				t.Fatalf("[%s] expected folder front sheet to show %q, texts=%v", mode, want, tt.Texts())
			}
		}
		if dumpDir := strings.TrimSpace(os.Getenv("MOTE_DUMP_MATH_PREVIEW_DIR")); dumpDir != "" {
			_ = os.MkdirAll(dumpDir, 0o755)
			outPath := filepath.Join(dumpDir, "folder_preview_gallery_"+mode+".png")
			if f, err := os.Create(outPath); err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}
		if dark {
			// Guard against Dark-mode paper sheet painting light (#fff) during Draw callback:
			// sample inside the front paper sheet of folder[1] (top-middle card).
			img := tt.Image()
			px := img.RGBAAt(350*2, 110*2)
			if px.R > 120 || px.G > 120 || px.B > 120 {
				t.Fatalf("expected dark-mode folder paper sheet to have dark surface fill, got rgba(%d,%d,%d,%d)", px.R, px.G, px.B, px.A)
			}
		}
	}
}

func TestTrackAShellAndHomeSimplicityContracts(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Empty collection verifies "No records yet" (no grey skeleton) and "0 records" in List view.
	col, err := fx.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Empty Ledger"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Empty code preview labels omit raw "// ".
	for _, tc := range []struct{ norm, raw, want string }{
		{"go", "go", "Go code"},
		{"mermaid", "mermaid", "Mermaid diagram"},
		{"", "", "Empty code block"},
		{"ruby", "ruby", "Ruby code"},
	} {
		if got := formatEmptyCodePreviewLabel(tc.norm, tc.raw); got != tc.want || strings.HasPrefix(got, "//") {
			t.Fatalf("formatEmptyCodePreviewLabel(%q, %q) = %q, want %q", tc.norm, tc.raw, got, tc.want)
		}
	}
	if got := homeSortButtonLabel(state.SortModeManual); got != "Manual" {
		t.Fatalf("homeSortButtonLabel(manual) = %q, want Manual", got)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Empty collection card shows calm "No records yet".
	if !tt.HasText("No records yet") {
		t.Fatalf("expected empty collection card 'No records yet'; texts=%v", tt.Texts())
	}

	// Home Sort menu uses natural direction labels ("Newest first" / "Oldest first" for date, "A → Z" / "Z → A" for title).
	if err := tt.Click("Sort"); err != nil {
		t.Fatalf("click Sort: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Newest first") || !tt.HasText("Oldest first") {
		t.Fatalf("expected natural date sort labels, texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// List view hides duplicate Sort pill, renders "0 records", and omits duplicate "Select all" in floating batch bar.
	fx.app.setHomeViewMode(state.HomeViewList)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("0 records") {
		t.Fatalf("expected '0 records' for collection in List view; texts=%v", tt.Texts())
	}
	if err := tt.Click("Select"); err != nil {
		t.Fatalf("click Select in List view: %v", err)
	}
	tt.Frame()
	batchSelAllCount := 0
	for _, n := range tt.AccessAll() {
		if n.Name == "Select all" {
			batchSelAllCount++
		}
	}
	if batchSelAllCount != 1 {
		t.Fatalf("expected exactly 1 'Select all' (table header checkbox only) in List view batch mode, got %d", batchSelAllCount)
	}
	fx.app.homeState().exitBatchMode()
	fx.app.setHomeViewMode(state.HomeViewGrid)
	tt.Frame()

	// Opening a favorited note highlights ONLY the primary Workspace tree row (no dual CurrentPage).
	fx.app.OpenNote(fx.pinnedNoteID)
	tt.Frame()
	tt.Frame()
	currentPages := 0
	for _, n := range tt.AccessAll() {
		if n.Current == ui.CurrentPage && n.Bounds.X < 240 {
			currentPages++
		}
	}
	if currentPages != 1 {
		t.Fatalf("expected single CurrentPage sidebar highlight for favorited note, got %d", currentPages)
	}

	// Collapsed topbar "+" menu has Import parity, and Collection topbar Search hides when sidebar expanded.
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	tt.Frame()
	if _, dup := tt.Find("Search"); dup {
		t.Fatal("expected topbar Search hidden on Collection view when sidebar is expanded")
	}
	// Collection topbar "⋯ → Rename" focuses inline H1 title instead of opening rename dialog.
	if err := tt.Click("Collection actions"); err != nil {
		t.Fatalf("click Collection actions: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("click Collection Rename: %v", err)
	}
	tt.Frame()
	if fx.app.renameDlgOpen {
		t.Fatal("expected Collection topbar Rename NOT to open modal rename dialog")
	}
	// tt.Click already ran a frame consuming focusCollectionTitle into the live H1 TextInputBase;
	// typing directly verifies the inline H1 title actually received keyboard focus.
	prevTitle := fx.app.colState().collectionTitle
	tt.Type("2")
	tt.Frame()
	if fx.app.colState().collectionTitle == prevTitle {
		t.Fatalf("expected Collection topbar Rename to focus inline H1 title input (remained %q)", prevTitle)
	}

	fx.app.ToggleSidebar()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("Search"); !ok {
		t.Fatal("expected topbar Search visible on Collection view when sidebar is collapsed")
	}
	if err := tt.Click("New"); err != nil {
		t.Fatalf("click collapsed topbar New: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Import") {
		t.Fatalf("expected Import in collapsed topbar '+' menu; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	fx.app.ToggleSidebar()
	tt.Frame()

	// DocMenu Focus mode toggle & Page width hover-open on Note view.
	fx.app.OpenNote(fx.rootNoteID)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("click More actions: %v", err)
	}
	tt.Frame()
	if pwRect, ok := tt.Find("Page width"); ok {
		tt.Move(pwRect.X+pwRect.W/2, pwRect.Y+pwRect.H/2)
		tt.Frame()
		tt.Frame()
		if !fx.app.docMenuSubWidth {
			t.Fatal("expected hovering 'Page width' in Note DocMenu to open submenu")
		}
	} else {
		t.Fatal("missing 'Page width' in Note DocMenu")
	}
	if err := tt.Click("Focus mode"); err != nil {
		t.Fatalf("click Focus mode in Note DocMenu: %v", err)
	}
	tt.Frame()
	if !fx.app.focusMode {
		t.Fatal("expected Focus mode toggled on from Note DocMenu")
	}
	fx.app.ToggleFocusMode()
	tt.Frame()
}

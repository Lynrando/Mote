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

	// Verify Quiet.md Top Action Row (icon-button-first Select & Grid/List) and unified mixed gallery contents.
	for _, want := range []string{
		"All", "Favorites",
		"产品研发", "空白目录", "4 items", "0 items",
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
	if tt.HasText("季度目标拆解") || tt.HasText("4 items") {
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
	if !tt.HasText("产品研发") || !tt.HasText("4 items") || !tt.HasText("架构方案") || !tt.HasText("渲染管线调研") || !tt.HasText("实时矢量草图") {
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
	for _, want := range []string{"Open", "Add to Favorites", "Rename", "Move to…", "Duplicate", "Move to Trash"} {
		if !tt.HasText(want) {
			t.Fatalf("expected doc context menu item %q, texts=%v", want, tt.Texts())
		}
	}
	// Trigger "Duplicate" from the menu -> creates a duplicate and opens it.
	if err := tt.Click("Duplicate"); err != nil {
		t.Fatalf("click Duplicate failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteNote {
		t.Fatalf("expected DuplicateNote to open copied note, got route=%v", fx.app.CurrentRoute())
	}

	// Return Home and right-click the pocket folder card's "4 items" count label -> opens folder design.Popover.Menu.
	fx.app.OpenHome()
	tt.Frame()
	tt.Frame()
	if err := tt.RightClick("4 items"); err != nil {
		t.Fatalf("RightClick folder card failed: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"Open", "Rename", "New Note", "New Canvas", "Move to Trash"} {
		if !tt.HasText(want) {
			t.Fatalf("expected folder context menu item %q, texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("Open"); err != nil {
		t.Fatalf("click folder menu Open failed: %v", err)
	}
	tt.Frame()
	if fx.app.CurrentRoute() != RouteFolder || fx.app.CurrentTarget().ID != fx.folderMainID {
		t.Fatalf("expected folder menu Open to navigate to %s, got route=%v target=%+v",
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
	for _, want := range []string{"2 selected", "Add to Favorites", "Move", "Delete", "Select all", "Cancel"} {
		if !tt.HasText(want) {
			t.Fatalf("expected floating batch toolbar control %q, texts=%v", want, tt.Texts())
		}
	}

	// Trigger batch delete -> soft-deletes both items and shows ToastUndo with "Undo".
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("click batch Delete failed: %v", err)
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

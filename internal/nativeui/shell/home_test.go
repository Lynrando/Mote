package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/nativeui/whiteboard"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

type homeGalleryFixture struct {
	app           *App
	st            *state.AppState
	ops           *noteops.Service
	dataDir       string
	writingFolder string
	examplesDir   string
	welcomeNoteID string
	specsNoteID   string
	weeklyNoteID  string
	typoNoteID    string
	canvasWBID    string
	nestedFavID   string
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

	// Upload two clean sample images into CAS for miniature card cover/inline previews
	heroPNG := makeSamplePNG(t, 120, 72, color.RGBA{R: 120, G: 148, B: 186, A: 255})
	heroBlob, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(heroPNG), nil, nil)
	if err != nil {
		t.Fatalf("upload hero png: %v", err)
	}
	warmPNG := makeSamplePNG(t, 120, 72, color.RGBA{R: 196, G: 174, B: 146, A: 255})
	warmBlob, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(warmPNG), nil, nil)
	if err != nil {
		t.Fatalf("upload warm png: %v", err)
	}

	// Folder 1: "Writing and formatting" (6 items)
	writingF, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Writing and formatting"})
	if err != nil {
		t.Fatalf("create writing folder: %v", err)
	}
	writingTitles := []struct {
		title string
		body  string
		pin   bool
	}{
		{"Markdown Shortcuts", "Use # for headings, > for callouts, and / to open the slash command palette effortlessly.", false},
		{"Typography Presets", "Switch between spacious Feishu rhythm and crisp Craft hierarchy in Settings.", true},
		{"Multi-Column Layouts", "Arrange notes side by side with up to four resizable columns.", false},
		{"Code & Mermaid Diagrams", "Write syntax-highlighted snippets or live Mermaid flowcharts.", false},
		{"Math Equations", "Render inline and block LaTeX equations offline with pure Go.", false},
		{"Bi-directional Links", "Type [[ to connect ideas and inspect backlinks calmly.", false},
	}
	var nestedFavID string
	for _, wt := range writingTitles {
		n, createErr := ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:    wt.title,
			Content:  wt.body,
			FolderID: &writingF.ID,
			Pinned:   model.FlexBool(wt.pin),
		})
		if createErr != nil {
			t.Fatalf("create writing note %q: %v", wt.title, createErr)
		}
		if wt.pin {
			nestedFavID = n.ID
		}
	}

	// Folder 2: "Examples" (3 items: 2 notes + 1 whiteboard)
	examplesF, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Examples"})
	if err != nil {
		t.Fatalf("create examples folder: %v", err)
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Product Launch Brief",
		Content:  "Timeline, milestones, and launch checklist for Quiet.md native release.",
		FolderID: &examplesF.ID,
	}); err != nil {
		t.Fatalf("create example note 1: %v", err)
	}
	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Reading Notes: Calm Tech",
		Content:  "Technology should inform calmly and recede into the background when not needed.",
		FolderID: &examplesF.ID,
	}); err != nil {
		t.Fatalf("create example note 2: %v", err)
	}
	if _, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:    "Example Mind Map",
		FolderID: &examplesF.ID,
	}); err != nil {
		t.Fatalf("create example whiteboard: %v", err)
	}

	// Root Note 1: "Welcome to Quiet" (rich blocks: heading, paragraph, callout, blockquote, taskList, image, tags)
	welcomeDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "A calm, local-first writing space designed for focus and clarity."}},
			},
			map[string]any{
				"type":  "callout",
				"attrs": map[string]any{"variant": "tip"},
				"content": []any{
					map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Press ⌘K anytime to jump between documents instantly."}}},
				},
			},
			map[string]any{
				"type": "blockquote",
				"content": []any{
					map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Simplicity is subtracting the obvious and adding the meaningful."}}},
				},
			},
			map[string]any{
				"type": "taskList",
				"content": []any{
					map[string]any{
						"type":    "taskItem",
						"attrs":   map[string]any{"checked": true},
						"content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Explore frosted pocket folders"}}}},
					},
					map[string]any{
						"type":    "taskItem",
						"attrs":   map[string]any{"checked": false},
						"content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Create your first whiteboard"}}}},
					},
				},
			},
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": heroBlob.SHA256},
			},
		},
	}
	welcomeJSON, _ := json.Marshal(welcomeDoc)
	welcomeNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Welcome to Quiet",
		ContentJSON: welcomeJSON,
		Tags:        []string{"入门", "指南"},
	})
	if err != nil {
		t.Fatalf("create welcome note: %v", err)
	}

	// Root Note 2: "Design System Specs" (heading, mini table, mini code block, paragraph)
	specsDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 2},
				"content": []any{map[string]any{"type": "text", "text": "Surface Tokens"}},
			},
			map[string]any{
				"type": "table",
				"content": []any{
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableHeader", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Token"}}}}},
							map[string]any{"type": "tableHeader", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Light"}}}}},
							map[string]any{"type": "tableHeader", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Dark"}}}}},
						},
					},
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "BgPaper"}}}}},
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "#ffffff"}}}}},
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "#1c1c1c"}}}}},
						},
					},
					map[string]any{
						"type": "tableRow",
						"content": []any{
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "BgCard"}}}}},
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "#f7f7f8"}}}}},
							map[string]any{"type": "tableCell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "#242426"}}}}},
						},
					},
				},
			},
			map[string]any{
				"type":    "codeBlock",
				"attrs":   map[string]any{"language": "go"},
				"content": []any{map[string]any{"type": "text", "text": "pal := theme.PaletteOf(c)\ncard.Radius(14).Background(pal.BgCard)"}},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Every border uses a quiet 0.5px hairline ring with restrained elevation."}},
			},
		},
	}
	specsJSON, _ := json.Marshal(specsDoc)
	specsNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Design System Specs",
		ContentJSON: specsJSON,
		Tags:        []string{"设计规范"},
	})
	if err != nil {
		t.Fatalf("create specs note: %v", err)
	}

	// Root Note 3: "Weekly Studio Journal" (pinned, warm cover image + bullet list)
	weeklyDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": warmBlob.SHA256},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Refined the gallery proportions to 5:6 paper cards with silent hover actions."}},
			},
			map[string]any{
				"type": "bulletList",
				"content": []any{
					map[string]any{"type": "listItem", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Frosted pocket folders with live peek"}}}}},
					map[string]any{"type": "listItem", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Unified grid & Finder list view"}}}}},
				},
			},
		},
	}
	weeklyJSON, _ := json.Marshal(weeklyDoc)
	weeklyNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Weekly Studio Journal",
		ContentJSON: weeklyJSON,
		Pinned:      model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create weekly note: %v", err)
	}

	// Root Note 4: "Typography & Rhythm" (prose + divider + math)
	typoDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Good typography lets the reader forget the interface and stay inside the thought."}},
			},
			map[string]any{"type": "horizontalRule"},
			map[string]any{
				"type":  "blockMath",
				"attrs": map[string]any{"latex": `\phi = \frac{1 + \sqrt{5}}{2}`},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Balanced margins and hairline borders anchor each card cleanly on the paper canvas."}},
			},
		},
	}
	typoJSON, _ := json.Marshal(typoDoc)
	typoNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Typography & Rhythm",
		ContentJSON: typoJSON,
	})
	if err != nil {
		t.Fatalf("create typo note: %v", err)
	}

	// Root Standalone Whiteboard: "System Flow Canvas" (pinned, with real vector thumbnail SVG)
	wbScene := whiteboard.Scene{
		Version:  whiteboard.SceneVersion,
		Viewport: whiteboard.Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []whiteboard.Element{
			{
				ID:          "r1",
				Type:        whiteboard.ElementRect,
				X:           40,
				Y:           40,
				Width:       150,
				Height:      72,
				StrokeColor: "#336df4",
				FillColor:   "tint-blue",
				StrokeWidth: 2,
				StrokeStyle: whiteboard.StrokeSolid,
				Opacity:     1,
				Text:        "Quiet Shell",
			},
			{
				ID:          "r2",
				Type:        whiteboard.ElementRect,
				X:           240,
				Y:           40,
				Width:       150,
				Height:      72,
				StrokeColor: "#10b981",
				FillColor:   "tint-green",
				StrokeWidth: 2,
				StrokeStyle: whiteboard.StrokeSolid,
				Opacity:     1,
				Text:        "GPU Cards",
			},
			{
				ID:          "s1",
				Type:        whiteboard.ElementSticky,
				X:           130,
				Y:           150,
				Width:       160,
				Height:      84,
				StrokeColor: "ink",
				FillColor:   "sun",
				StrokeWidth: 1.5,
				StrokeStyle: whiteboard.StrokeSolid,
				Opacity:     1,
				Text:        "Zero WebView",
			},
		},
	}
	sceneBytes, _ := whiteboard.MarshalScene(wbScene)
	thumbSVG := whiteboard.SceneToThumbnailSVG(wbScene, nil)
	canvasWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:        "System Flow Canvas",
		SceneJSON:    sceneBytes,
		ThumbnailSVG: thumbSVG,
		Pinned:       model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create canvas whiteboard: %v", err)
	}

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("state.Refresh: %v", err)
	}

	app := NewApp(st)
	// Synchronously warm miniature previews so deterministic PNG screenshots display full structured ContentJSON blocks.
	for _, n := range st.Snapshot().Notes {
		app.preloadHomePreviewSync(n.ID)
	}

	return &homeGalleryFixture{
		app:           app,
		st:            st,
		ops:           ops,
		dataDir:       dir,
		writingFolder: writingF.ID,
		examplesDir:   examplesF.ID,
		welcomeNoteID: welcomeNote.ID,
		specsNoteID:   specsNote.ID,
		weeklyNoteID:  weeklyNote.ID,
		typoNoteID:    typoNote.ID,
		canvasWBID:    canvasWB.ID,
		nestedFavID:   nestedFavID,
		cleanup: func() {
			app.Close()
			st.Close()
			_ = dbStore.Close()
		},
	}
}

func clickWorkspaceAccess(t *testing.T, tt *ui.Tester, name string, minX float32) {
	t.Helper()
	for _, acc := range tt.AccessAll() {
		if acc.Name == name && acc.Bounds.X >= minX {
			tt.ClickAt(acc.Bounds.X+acc.Bounds.W/2, acc.Bounds.Y+acc.Bounds.H/2)
			return
		}
	}
	t.Fatalf("could not find workspace accessible control %q with X >= %v", name, minX)
}

func saveHomeShot(t *testing.T, name string, tt *ui.Tester) {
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
	if dir := os.Getenv("HOME_SHOTS_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644)
	}
}

func TestHomeGalleryMinimalToolbarMixedFlowAndPocketFoldersLightAndDark(t *testing.T) {
	fx := newHomeGalleryFixture(t)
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
			fx.app.setHomeViewMode(state.HomeViewGrid)
			fx.app.setHomeSortMode(state.SortModeUpdated)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})

			tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
				Dark:        tc.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
			tt.Frame()
			// Second frame ensures async CAS cover bitmaps have settled.
			time.Sleep(40 * time.Millisecond)
			tt.Frame()

			// 1. Legacy bloated hero banner, duplicate search bar, split section headers, and dashed "+ 新建" card MUST be gone.
			for _, forbidden := range []string{
				"静谧纸面",
				"筛选当前列表…",
				"新建白板",
				"#入门",
				"#指南",
				"#设计规范",
				"刚刚",
				"元素",
			} {
				if tt.HasText(forbidden) {
					t.Errorf("[%s] legacy clutter or card footer noise %q must not appear on Home grid", tc.name, forbidden)
				}
			}
			// Dashed "+ 新建笔记" placeholder card inside workspace must be absent (topbar "+" has title "新建笔记、白板或目录" at Y < 44).
			for _, acc := range tt.AccessAll() {
				if acc.Bounds.Y > 60 && acc.Bounds.X > 250 && (acc.Name == "新建笔记" || acc.Name == "新建白板") {
					t.Errorf("[%s] dashed create placeholder %q must not appear in Home grid", tc.name, acc.Name)
				}
			}

			// 2. Minimal secondary toolbar landmarks exist.
			for _, btnLabel := range []string{"我的文档", "收藏", "批量管理", "排序", "网格视图", "列表视图"} {
				if _, ok := tt.Access(btnLabel); !ok {
					t.Errorf("[%s] expected Home toolbar control %q", tc.name, btnLabel)
				}
			}

			// 3. Frosted pocket folders show accurate names and FolderItemCount ("6 项", "3 项"),
			// plus peeking child document preview!
			for _, want := range []string{
				"Writing and formatting",
				"6 项",
				"Examples",
				"3 项",
				"Welcome to Quiet",
				"Design System Specs",
				"Weekly Studio Journal",
				"System Flow Canvas",
			} {
				if !tt.HasText(want) {
					t.Errorf("[%s] expected mixed gallery item %q to render", tc.name, want)
				}
			}

			// 4. Structured miniature ContentJSON preview renders inside 5:6 note cards (callout / table / code / heading).
			if !tt.HasText("Surface Tokens") {
				t.Errorf("[%s] expected miniature heading 'Surface Tokens' from ContentJSON preview", tc.name)
			}
			if !tt.HasText("Press ⌘K anytime to jump between documents instantly.") {
				t.Errorf("[%s] expected miniature callout text from ContentJSON preview", tc.name)
			}

			// 5. Verify unified 4-column mixed flow: folders and first docs share the same first row!
			// On Home, Row 1 has 4 items: Writing and formatting, Examples, and the top 2 pinned root docs
			// (System Flow Canvas & Weekly Studio Journal). Check folder & doc cards sit in the same horizontal band.
			f1Rect, okF1 := tt.Find("6 项")
			f2Rect, okF2 := tt.Find("3 项")
			wbRect, okWB := tt.Find("System Flow Canvas")
			if !okF1 || !okF2 || !okWB {
				t.Fatalf("[%s] failed to locate mixed row cards: f1=%v f2=%v wb=%v", tc.name, okF1, okF2, okWB)
			}
			// Folder "6 项" and "3 项" are bottom-left of Row 1 cards; their Y should align within 4px.
			if math.Abs(float64(f1Rect.Y-f2Rect.Y)) > 4 {
				t.Errorf("[%s] folder cards should align horizontally on Row 1: f1.Y=%v, f2.Y=%v", tc.name, f1Rect.Y, f2Rect.Y)
			}
			// Whiteboard title is at top-left of Row 1 card (above bottom-left of folder card, not below Row 1!).
			if wbRect.Y >= f1Rect.Y {
				t.Errorf("[%s] expected root whiteboard card in unified Row 1 alongside folders (wb.Y=%v, folderCount.Y=%v)", tc.name, wbRect.Y, f1Rect.Y)
			}

			// 6. Hover-only "…" button must NOT be rendered in idle state (zero resting clutter on cards).
			// Note: topbar has 1 "更多操作" button; cards must NOT add extra "更多操作" buttons when unhovered.
			idleMoreCount := 0
			for _, acc := range tt.AccessAll() {
				if acc.Name == "更多操作" {
					idleMoreCount++
				}
			}
			if idleMoreCount != 1 {
				t.Errorf("[%s] expected strictly 1 '更多操作' (topbar only) while cards unhovered, got %d", tc.name, idleMoreCount)
			}

			saveHomeShot(t, "home-gallery-"+tc.name, tt)

			// 7. Capture subfolder gallery screenshot (with concise folder name + count + "全部 | 收藏")
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: fx.writingFolder})
			tt.Frame()
			if !tt.HasText("全部") || !tt.HasText("收藏") || !tt.HasText("6 项") {
				t.Errorf("[%s] expected subfolder toolbar with '全部', '收藏', and '6 项'", tc.name)
			}
			saveHomeShot(t, "home-folder-"+tc.name, tt)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})
			tt.Frame()
		})
	}
}

func TestHomeTabsViewModeAndSortPersistence(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	fx.app.SetThemeMode(theme.ThemeDark)
	tt.Frame()

	// 1. Switch to "收藏" tab -> shows ONLY favorited docs (including nested folder favorites), hides folders & unpinned notes.
	clickWorkspaceAccess(t, tt, "收藏", 250)
	tt.Frame()
	if !tt.HasText("Weekly Studio Journal") || !tt.HasText("System Flow Canvas") || !tt.HasText("Typography Presets") {
		t.Fatalf("expected all favorited docs (root + nested) in '收藏' tab, texts=%v", tt.Texts())
	}
	// Unpinned root notes are still in sidebar, so verify home-mixed-grid itself doesn't show folder counts "6 项" / "3 项".
	if tt.HasText("6 项") || tt.HasText("3 项") {
		t.Fatalf("folder cards must not render in '收藏' tab")
	}

	// Switch back to "我的文档" tab (target the Home segmented pill in workspace X >= 250, not sidebar header).
	clickWorkspaceAccess(t, tt, "我的文档", 250)
	tt.Frame()
	if !tt.HasText("6 项") || !tt.HasText("3 项") {
		t.Fatalf("expected frosted folder cards restored on '我的文档' tab")
	}

	// 2. Switch Grid -> List view and verify UIPrefs.HomeViewMode persistence to disk!
	if err := tt.Click("列表视图"); err != nil {
		t.Fatalf("click '列表视图' failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().HomeViewMode; got != state.HomeViewList {
		t.Fatalf("UIPrefs.HomeViewMode = %q, want %q", got, state.HomeViewList)
	}
	if disk := state.LoadUIPrefs(fx.dataDir); disk.HomeViewMode != state.HomeViewList {
		t.Fatalf("disk UIPrefs.HomeViewMode = %q, want %q", disk.HomeViewMode, state.HomeViewList)
	}
	if !tt.HasText("文件夹 · 2") || !tt.HasText("文档 · 5") {
		t.Fatalf("expected grouped Finder list view headers ('文件夹 · 2', '文档 · 5'), got texts=%v", tt.Texts())
	}
	saveHomeShot(t, "home-list-dark", tt)

	// Also capture Light list view screenshot.
	fx.app.SetThemeMode(theme.ThemeLight)
	tt.SetDark(false)
	tt.Frame()
	saveHomeShot(t, "home-list-light", tt)
	fx.app.SetThemeMode(theme.ThemeDark)
	tt.SetDark(true)
	tt.Frame()

	// Switch back to Grid view.
	if err := tt.Click("网格视图"); err != nil {
		t.Fatalf("click '网格视图' failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().HomeViewMode; got != state.HomeViewGrid {
		t.Fatalf("UIPrefs.HomeViewMode = %q, want %q", got, state.HomeViewGrid)
	}

	// 3. Test Sort dropdown & persistence to UIPrefs.HomeSortMode + actual mixed item ordering.
	if err := tt.Click("排序"); err != nil {
		t.Fatalf("click '排序' dropdown failed: %v", err)
	}
	tt.Frame()
	for _, opt := range []string{"手动排序", "最近更新", "创建时间", "标题"} {
		if !tt.HasText(opt) {
			t.Errorf("expected sort dropdown option %q", opt)
		}
	}
	if err := tt.Click("标题"); err != nil {
		t.Fatalf("click sort option '标题' failed: %v", err)
	}
	tt.Frame()
	if got := fx.st.Prefs().HomeSortMode; got != state.SortModeTitle {
		t.Fatalf("UIPrefs.HomeSortMode = %q, want %q", got, state.SortModeTitle)
	}
	if disk := state.LoadUIPrefs(fx.dataDir); disk.HomeSortMode != state.SortModeTitle {
		t.Fatalf("disk UIPrefs.HomeSortMode = %q, want %q", disk.HomeSortMode, state.SortModeTitle)
	}

	// Verify title sort places "Examples" before "Writing and formatting".
	exRect, okEx := tt.Find("3 项")
	wrRect, okWr := tt.Find("6 项")
	if !okEx || !okWr || exRect.X >= wrRect.X {
		t.Fatalf("expected 'Examples' (3 项) before 'Writing and formatting' (6 项) under title sort: ex=%+v wr=%+v", exRect, wrRect)
	}

	// Verify manual sort interleaves folders and docs according to UIPrefs.ManualOrder.
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeSortMode = state.SortModeManual
		p.ManualOrder = []string{
			state.NoteManualOrderKey(fx.welcomeNoteID),
			state.FolderManualOrderKey(fx.examplesDir),
		}
	})
	snap := fx.st.Snapshot()
	tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
	docs := state.FilterUnifiedDocs(state.BuildUnifiedDocs(snap), state.DocFilterOptions{RootOnly: true})
	state.SortUnifiedDocs(docs, state.SortModeManual, fx.st.Prefs().ManualOrder)
	mixed := buildHomeMixedItems(tree.RootFolders, docs, state.SortModeManual, fx.st.Prefs().ManualOrder)
	if len(mixed) < 2 || mixed[0].Key != state.NoteManualOrderKey(fx.welcomeNoteID) || mixed[1].Key != state.FolderManualOrderKey(fx.examplesDir) {
		t.Fatalf("unexpected manual mixed order: got first two = %+v", mixed[:min(len(mixed), 2)])
	}
}

func TestHomeHoverMoreMenuAndBatchManagementWithToasts(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})
	fx.app.SetThemeMode(theme.ThemeDark)
	fx.app.setHomeViewMode(state.HomeViewGrid)
	fx.app.setHomeSortMode(state.SortModeTitle)
	tt.Frame()

	// 1. Hover over a note card -> circular "…" menu button appears; clicking it opens menu WITHOUT opening the note!
	welcomeRect, ok := tt.Find("Welcome to Quiet")
	if !ok {
		t.Fatalf("could not locate 'Welcome to Quiet' card")
	}
	// Ensure we target the card in the workspace (X > 250), not the sidebar entry!
	targetX := welcomeRect.X + 40
	targetY := welcomeRect.Y + 40
	if welcomeRect.X < 250 {
		// Sidebar item matched first; locate the card using its miniature callout text (only present on the card!).
		calloutRect, okCallout := tt.Find("Press ⌘K anytime to jump between documents instantly.")
		if !okCallout {
			t.Fatalf("could not locate Welcome card interior")
		}
		targetX = calloutRect.X + 20
		targetY = calloutRect.Y + 10
	}

	tt.Move(targetX, targetY)
	tt.Frame()

	var cardMoreBtn *ui.AccessInfo
	for _, acc := range tt.AccessAll() {
		if acc.Name == "更多操作" && acc.Bounds.Y > 60 {
			cp := acc
			cardMoreBtn = &cp
			break
		}
	}
	if cardMoreBtn == nil {
		t.Fatalf("expected hover-only circular '…' button ('更多操作') to appear on hovered card")
	}
	tt.ClickAt(cardMoreBtn.Bounds.X+cardMoreBtn.Bounds.W/2, cardMoreBtn.Bounds.Y+cardMoreBtn.Bounds.H/2)
	tt.Frame()

	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavHome {
		t.Fatalf("clicking card '…' button must not navigate into note, got %+v", cur)
	}
	for _, item := range []string{"收藏", "重命名", "移动到目录", "移入回收站"} {
		if !tt.HasText(item) {
			t.Errorf("expected card '…' menu item %q", item)
		}
	}

	// Close menu via Escape
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 2. Rename via Home rename modal -> persists and shows QuietToast "已重命名"
	fx.app.openHomeRenameModal("note", fx.typoNoteID, "Typography & Rhythm")
	tt.Frame()
	if !tt.HasText("重命名笔记") {
		t.Fatalf("expected rename modal '重命名笔记'")
	}
	fx.app.homeUI().renameInput = "Typography & Quiet Grid"
	fx.app.commitHomeRename()
	tt.Frame()
	renamed, ok := fx.st.FindNote(fx.typoNoteID)
	if !ok || renamed.Title != "Typography & Quiet Grid" {
		t.Fatalf("expected renamed note title persisted, got %+v", renamed)
	}
	if !tt.HasText("已重命名") {
		t.Errorf("expected QuietToast '已重命名'")
	}
	fx.app.QuietToasts().Clear()

	// 3. Enter Batch Management mode -> toggle cards -> favorite, move, and trash with QuietToast!
	if err := tt.Click("批量管理"); err != nil {
		t.Fatalf("click '批量管理' failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("已选 0 项") || !tt.HasText("全选") {
		t.Fatalf("expected batch bar to render with '已选 0 项' and '全选'")
	}

	// Click Welcome card in batch mode -> selects card without navigating!
	tt.ClickAt(targetX, targetY)
	tt.Frame()
	if cur := fx.app.CurrentTarget(); cur.Kind != state.NavHome {
		t.Fatalf("clicking card in batch mode must select instead of navigating, got %+v", cur)
	}
	if !tt.HasText("已选 1 项") {
		t.Fatalf("expected '已选 1 项' after clicking Welcome card in batch mode, texts=%v", tt.Texts())
	}

	// Also select Design System Specs card programmatically/via click.
	specsRect, okSpecs := tt.Find("Surface Tokens")
	if !okSpecs {
		t.Fatalf("could not find 'Surface Tokens' on Design System Specs card")
	}
	tt.ClickAt(specsRect.X+20, specsRect.Y+10)
	tt.Frame()
	if !tt.HasText("已选 2 项") {
		t.Fatalf("expected '已选 2 项' after selecting second card")
	}
	saveHomeShot(t, "home-batch-dark", tt)

	// Batch Favorite ("收藏" button on the right side of the batch bar, X >= 600)
	clickWorkspaceAccess(t, tt, "收藏", 600)
	tt.Frame()

	wSum, _ := fx.st.FindNote(fx.welcomeNoteID)
	sSum, _ := fx.st.FindNote(fx.specsNoteID)
	if !wSum.Pinned || !sSum.Pinned {
		t.Fatalf("expected both selected notes pinned after batch favorite, got welcome=%v specs=%v", wSum.Pinned, sSum.Pinned)
	}
	if !tt.HasText("已收藏 2 项") {
		t.Errorf("expected QuietToast '已收藏 2 项'")
	}
	fx.app.QuietToasts().Clear()

	// Batch Move into "Examples" folder (3 items -> 5 items)
	if err := tt.Click("移动到目录"); err != nil {
		t.Fatalf("click '移动到目录' failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("移动 2 项到目录") {
		t.Fatalf("expected batch move modal '移动 2 项到目录'")
	}
	// Click "Examples" inside modal
	var modalExamples *ui.AccessInfo
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Name == "Examples" {
			cp := acc
			modalExamples = &cp
			break
		}
	}
	if modalExamples == nil {
		t.Fatalf("expected 'Examples' destination button inside batch move modal")
	}
	tt.ClickAt(modalExamples.Bounds.X+modalExamples.Bounds.W/2, modalExamples.Bounds.Y+modalExamples.Bounds.H/2)
	tt.Frame()

	if got := state.FolderItemCount(fx.st.Snapshot(), fx.examplesDir); got != 5 {
		t.Fatalf("expected Examples FolderItemCount 3 -> 5 after batch move, got %d", got)
	}
	if !tt.HasText("已移动 2 项") {
		t.Errorf("expected QuietToast '已移动 2 项'")
	}
	fx.app.QuietToasts().Clear()

	// Batch Delete to Trash -> verify soft-delete + Quiet centered capsule Toast "删除成功"!
	fx.app.homeUI().toggleSelected(state.NoteManualOrderKey(fx.typoNoteID))
	tt.Frame()
	if err := tt.Click("移入回收站"); err != nil {
		t.Fatalf("click '移入回收站' failed: %v", err)
	}
	tt.Frame()

	if _, stillActive := fx.st.FindNote(fx.typoNoteID); stillActive {
		t.Fatalf("expected batch-deleted note to be removed from active notes")
	}
	if fx.app.homeUI().batchMode {
		t.Errorf("expected batch mode to exit cleanly after batch delete")
	}
	if !tt.HasText("删除成功") {
		t.Fatalf("expected Quiet capsule Toast '删除成功' after batch delete")
	}
	saveHomeShot(t, "home-toast-aligned-dark", tt)
}

func TestDarkWhiteboardThumbnailStickyNoteContrast(t *testing.T) {
	scene := whiteboard.Scene{
		Version:  whiteboard.SceneVersion,
		Viewport: whiteboard.Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []whiteboard.Element{
			{ID: "s_sun", Type: whiteboard.ElementSticky, X: 10, Y: 10, Width: 120, Height: 70, Tone: whiteboard.StickySun, Text: "Zero WebView"},
			{ID: "s_mint", Type: whiteboard.ElementSticky, X: 140, Y: 10, Width: 120, Height: 70, Tone: whiteboard.StickyMint, Text: "Mint Note"},
			{ID: "s_sky", Type: whiteboard.ElementSticky, X: 270, Y: 10, Width: 120, Height: 70, Tone: whiteboard.StickySky, Text: "Sky Note"},
			{ID: "s_rose", Type: whiteboard.ElementSticky, X: 10, Y: 90, Width: 120, Height: 70, Tone: whiteboard.StickyRose, Text: "Rose Note"},
			{ID: "s_sand", Type: whiteboard.ElementSticky, X: 140, Y: 90, Width: 120, Height: 70, Tone: whiteboard.StickySand, Text: "Sand Note"},
		},
	}
	lightSVG := whiteboard.SceneToThumbnailSVG(scene, nil)
	darkSVG := adaptSVGForDarkSurface(lightSVG)

	// Every light sticky note ink color must be remapped to its luminous dark-mode foreground.
	for _, tc := range []struct {
		lightInk string
		darkInk  string
		darkFill string
	}{
		{"#3f3415", "#f5e7b5", "#3c341d"},
		{"#193b29", "#c5edd6", "#1e362a"},
		{"#1a3454", "#c7e0fc", "#1d2f45"},
		{"#4c1d28", "#f7cad3", "#3e222a"},
		{"#332f28", "#e6dfd3", "#312e29"},
	} {
		if strings.Contains(darkSVG, tc.lightInk) {
			t.Errorf("dark whiteboard SVG still contains low-contrast light sticky ink %s", tc.lightInk)
		}
		if !strings.Contains(darkSVG, tc.darkInk) || !strings.Contains(darkSVG, tc.darkFill) {
			t.Errorf("dark whiteboard SVG missing remapped sticky colors fill=%s ink=%s", tc.darkFill, tc.darkInk)
		}
	}
}

func TestHomeNotePreviewCacheAsyncLoadAndLRUEviction(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	hs := fx.app.homeUI()
	hs.previewMu.Lock()
	clear(hs.previewCache)
	hs.previewLRUOrder = nil
	hs.previewCacheCap = 2
	hs.previewMu.Unlock()

	noteSum, ok := fx.st.FindNote(fx.specsNoteID)
	if !ok {
		t.Fatal("missing specsNoteID")
	}

	// First call returns nil (cache miss) and schedules background load.
	if got := fx.app.getOrLoadNotePreview(noteSum.ID, noteSum.UpdatedAt); got != nil {
		t.Fatalf("expected initial cache miss to return nil, got %+v", got)
	}

	waitUntil(t, 2*time.Second, "async note preview load to populate cache", func() bool {
		entry := fx.app.getOrLoadNotePreview(noteSum.ID, noteSum.UpdatedAt)
		return entry != nil && len(entry.Blocks) >= 3
	})

	// Verify LRU cap=2 evicts oldest entry cleanly.
	fx.app.preloadHomePreviewSync(fx.welcomeNoteID)
	fx.app.preloadHomePreviewSync(fx.weeklyNoteID)
	hs.previewMu.Lock()
	cacheLen := len(hs.previewCache)
	_, specsStillPresent := hs.previewCache[fx.specsNoteID]
	hs.previewMu.Unlock()
	if cacheLen != 2 {
		t.Fatalf("expected LRU cache bounded to cap 2, got %d", cacheLen)
	}
	if specsStillPresent {
		t.Fatalf("expected oldest entry (%s) evicted by LRU", fx.specsNoteID)
	}

	// Verify folder vector path builders produce valid non-empty bounds.
	r := ui.Rect{X: 10, Y: 20, W: 228, H: 274}
	backB := buildFolderBackPath(r).Bounds()
	frontB := buildFolderFrontPocketPath(r).Bounds()
	if backB.W < 220 || backB.H < 265 {
		t.Errorf("unexpected folder back path bounds: %+v", backB)
	}
	if frontB.W < 220 || frontB.Y <= r.Y+100 {
		t.Errorf("unexpected folder front pocket path bounds: %+v", frontB)
	}
}

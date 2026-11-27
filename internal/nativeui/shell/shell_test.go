package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/field"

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

type shellFixture struct {
	app            *App
	st             *state.AppState
	ops            *noteops.Service
	blobSvc        *blob.Service
	settings       *config.DesktopSettingsStore
	rootFolderID   string
	subFolderID    string
	richNoteID     string
	otherNoteID    string
	backlinkSrcID  string
	standaloneWBID string
	embeddedWBID   string
	dbNoteID       string
	cleanup        func()
}

func makeSamplePNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	return buf.Bytes()
}

func newShellFixture(t *testing.T) *shellFixture {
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
	ops.SetRevisionInterval(0) // generate revision snapshot on every update for testing
	settings := config.NewDesktopSettingsStore(cfg)

	// 1. Folders (nested)
	rootFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "工作"})
	if err != nil {
		t.Fatalf("create root folder: %v", err)
	}
	subFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "架构设计", ParentID: &rootFolder.ID})
	if err != nil {
		t.Fatalf("create sub folder: %v", err)
	}

	// 2. Upload cover PNG into CAS
	coverBytes := makeSamplePNG(t, 64, 48, color.RGBA{R: 47, G: 111, B: 237, A: 255})
	uploaded, err := blobSvc.Upload(ctx, "image/png", bytes.NewReader(coverBytes), nil, nil)
	if err != nil {
		t.Fatalf("blob upload: %v", err)
	}

	// 3. Create linked target note
	otherNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "GPU 渲染引擎说明",
		Content:  "使用 MyGo 原生绘制管线实现零 WebView 渲染。",
		FolderID: &rootFolder.ID,
		Tags:     []string{"图形学"},
	})
	if err != nil {
		t.Fatalf("create other note: %v", err)
	}

	// 4. Create embedded whiteboard for the rich note
	embeddedWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:      "内嵌架构草图",
		IsEmbedded: model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create embedded wb: %v", err)
	}

	// 5. Create rich note containing headings, multi-column, LaTeX math, Mermaid, wikilink, cover image, embedded whiteboard
	richDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 1},
				"content": []any{map[string]any{"type": "text", "text": "核心设计概览"}},
			},
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "本文包含行内公式 "},
					map[string]any{"type": "inlineMath", "attrs": map[string]any{"latex": `E = mc^2`}},
					map[string]any{"type": "text", "text": " 与双链引用 "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId":  otherNote.ID,
						"label":     otherNote.Title,
						"rawTarget": otherNote.Title,
					}},
					map[string]any{"type": "text", "text": "。"},
				},
			},
			map[string]any{
				"type": "moteImage",
				"attrs": map[string]any{
					"sha256":  uploaded.SHA256,
					"caption": "纯原生 GPU 架构封面",
				},
			},
			map[string]any{
				"type":  "blockMath",
				"attrs": map[string]any{"latex": `\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}`},
			},
			map[string]any{
				"type": "columnList",
				"content": []any{
					map[string]any{
						"type":  "column",
						"attrs": map[string]any{"width": 50},
						"content": []any{
							map[string]any{
								"type":    "paragraph",
								"content": []any{map[string]any{"type": "text", "text": "左栏：Quiet.md 极简纸张"}},
							},
						},
					},
					map[string]any{
						"type":  "column",
						"attrs": map[string]any{"width": 50},
						"content": []any{
							map[string]any{
								"type":    "paragraph",
								"content": []any{map[string]any{"type": "text", "text": "右栏：纯 Go 零 CGO 原生体验"}},
							},
						},
					},
				},
			},
			map[string]any{
				"type":  "codeBlock",
				"attrs": map[string]any{"language": "mermaid"},
				"content": []any{
					map[string]any{"type": "text", "text": "graph TD\n  A[Quiet Shell] --> B[BlockEditor]\n  A --> C[Mote Canvas]"},
				},
			},
			map[string]any{
				"type": "moteWhiteboard",
				"attrs": map[string]any{
					"whiteboardId": embeddedWB.ID,
					"title":        embeddedWB.Title,
					"height":       240,
				},
			},
		},
	}
	richJSON, _ := json.Marshal(richDoc)
	richNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Quiet.md 原生桌面总纲",
		ContentJSON: richJSON,
		FolderID:    &subFolder.ID,
		Tags:        []string{"架构", "原生GPU"},
		Pinned:      model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create rich note: %v", err)
	}

	// Trigger a revision update so RevisionHistory has snapshots to diff!
	updatedTitle := "Quiet.md 原生桌面总纲（修订版）"
	if _, err := ops.UpdateNote(ctx, richNote.ID, noteops.UpdateNoteInput{Title: &updatedTitle}); err != nil {
		t.Fatalf("update rich note for revision: %v", err)
	}

	// 6. Create an incoming backlink source note pointing to richNote
	blDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "text", "text": "详细方案请参考 "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{
						"targetId":  richNote.ID,
						"label":     updatedTitle,
						"rawTarget": updatedTitle,
					}},
				},
			},
		},
	}
	blJSON, _ := json.Marshal(blDoc)
	backlinkSrc, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "周会讨论记录",
		ContentJSON: blJSON,
		FolderID:    &rootFolder.ID,
		Tags:        []string{"会议"},
	})
	if err != nil {
		t.Fatalf("create backlink src note: %v", err)
	}

	// 7. Create a standalone whiteboard with elements + attached richNote + thumbnail SVG
	sampleScene := whiteboard.Scene{
		Version:  whiteboard.SceneVersion,
		Viewport: whiteboard.Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []whiteboard.Element{
			{
				ID:          "rect_1",
				Type:        whiteboard.ElementRect,
				X:           60,
				Y:           60,
				Width:       180,
				Height:      90,
				StrokeColor: "#336df4",
				FillColor:   "tint-blue",
				StrokeWidth: 2,
				StrokeStyle: whiteboard.StrokeSolid,
				Opacity:     1,
				Text:        "Mote Shell",
			},
			{
				ID:          "nc_1",
				Type:        whiteboard.ElementNoteCard,
				X:           300,
				Y:           60,
				Width:       280,
				Height:      160,
				StrokeColor: "ink",
				FillColor:   "paper",
				StrokeWidth: 1,
				StrokeStyle: whiteboard.StrokeSolid,
				Opacity:     1,
				NoteID:      richNote.ID,
				Title:       updatedTitle,
				FolderPath:  "工作/架构设计",
				Excerpt:     "纯原生 Go GPU 架构设计总纲",
				DisplayMode: whiteboard.NoteCardCompact,
			},
		},
	}
	sceneBytes, err := whiteboard.MarshalScene(sampleScene)
	if err != nil {
		t.Fatalf("marshal whiteboard scene: %v", err)
	}
	thumbSVG := whiteboard.SceneToThumbnailSVG(sampleScene, nil)
	standaloneWB, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:        "系统全景白板",
		FolderID:     &rootFolder.ID,
		SceneJSON:    sceneBytes,
		ThumbnailSVG: thumbSVG,
		Pinned:       model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("create standalone wb: %v", err)
	}

	// 8. Enable single Database + custom Select property + 1 database record
	dbRec, err := ops.EnableDatabase(ctx, noteops.EnableDatabaseInput{Name: "项目数据表"})
	if err != nil {
		t.Fatalf("enable database: %v", err)
	}
	cfgJSON, _ := json.Marshal(noteops.PropertyConfig{
		Options: map[string]noteops.PropertyOption{
			"opt_doing": {ID: "opt_doing", Label: "进行中", Color: "blue", Order: "a0"},
			"opt_done":  {ID: "opt_done", Label: "已完成", Color: "emerald", Order: "a1"},
		},
	})
	propDef, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &dbRec.ID,
		Name:       "状态",
		Type:       "select",
		ConfigJSON: cfgJSON,
	})
	if err != nil {
		t.Fatalf("create db property: %v", err)
	}
	dbNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:      "Wave 3 纯原生主壳联调",
		Content:    "验证表格、看板与画廊视图。",
		DatabaseID: &dbRec.ID,
		Database:   true,
		Tags:       []string{"里程碑"},
	})
	if err != nil {
		t.Fatalf("create db note: %v", err)
	}
	valJSON := `"opt_doing"`
	if _, err := ops.SetNotePropertyValue(ctx, dbNote.ID, propDef.ID, noteops.SetPropertyValueInput{
		ValueType: "select",
		ValueJSON: &valJSON,
	}); err != nil {
		t.Fatalf("set db prop value: %v", err)
	}

	// 9. Soft-delete one note, one folder, and one whiteboard for Trash coverage
	tmpNote, _ := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "待回收笔记", Content: "临时草稿"})
	_, _ = ops.DeleteNote(ctx, tmpNote.ID, false)
	tmpFolder, _ := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "废弃目录"})
	_, _ = ops.DeleteFolder(ctx, tmpFolder.ID, false)
	tmpWB, _ := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "废弃白板"})
	_, _ = ops.DeleteWhiteboard(ctx, tmpWB.ID, false)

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
	_ = st.RecordRecentNote(richNote.ID)
	_ = st.RecordRecentNote(otherNote.ID)

	app := NewApp(st)
	return &shellFixture{
		app:            app,
		st:             st,
		ops:            ops,
		blobSvc:        blobSvc,
		settings:       settings,
		rootFolderID:   rootFolder.ID,
		subFolderID:    subFolder.ID,
		richNoteID:     richNote.ID,
		otherNoteID:    otherNote.ID,
		backlinkSrcID:  backlinkSrc.ID,
		standaloneWBID: standaloneWB.ID,
		embeddedWBID:   embeddedWB.ID,
		dbNoteID:       dbNote.ID,
		cleanup: func() {
			app.Close()
			st.Close()
			_ = dbStore.Close()
		},
	}
}

func assertValidPNG(t *testing.T, label string, tt *ui.Tester) {
	t.Helper()
	tt.Frame()
	img := tt.Image()
	if img == nil {
		t.Fatalf("[%s] tester.Image() returned nil", label)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("[%s] png.Encode failed: %v", label, err)
	}
	if buf.Len() == 0 {
		t.Fatalf("[%s] encoded PNG is empty", label)
	}
	decoded, err := png.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("[%s] png.Decode failed: %v", label, err)
	}
	if decoded.Bounds().Dx() <= 0 || decoded.Bounds().Dy() <= 0 {
		t.Fatalf("[%s] unexpected decoded bounds %v", label, decoded.Bounds())
	}
	if dir := os.Getenv("SHELL_SHOTS_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, strings.ReplaceAll(label, "/", "-")+".png"), buf.Bytes(), 0o644)
	}
}

func TestShellAllViewsLightAndDark(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	for _, mode := range []struct {
		name      string
		dark      bool
		themeMode theme.ThemeMode
	}{
		{name: "light", dark: false, themeMode: theme.ThemeLight},
		{name: "dark", dark: true, themeMode: theme.ThemeDark},
	} {
		t.Run(mode.name, func(t *testing.T) {
			fx.app.SetThemeMode(mode.themeMode)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavHome})

			tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
				Dark:        mode.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetTitleBar(ui.TitleBar{Height: 44, Left: 76, Bottom: 36})

			// 1. Home view (frosted 3-layer folder stacks + 5:6 paper cards + cover image)
			assertValidPNG(t, mode.name+"/home", tt)

			// 2. Folder view
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: fx.rootFolderID})
			assertValidPNG(t, mode.name+"/folder", tt)

			// 3. Tag view
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavTag, ID: "架构"})
			assertValidPNG(t, mode.name+"/tag", tt)

			// 4. NoteCanvas (multi-column + LaTeX + Mermaid + wikilinks + unified 反向引用/本文引用 card + embedded whiteboard)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: fx.richNoteID})
			assertValidPNG(t, mode.name+"/note-canvas", tt)
			if !tt.HasText("反向引用 (2)") {
				t.Errorf("[%s] expected BacklinksSection to render '反向引用 (2)' (1 backlink + 1 attached whiteboard)", mode.name)
			}
			if !tt.HasText("本文引用 (1)") {
				t.Errorf("[%s] expected BacklinksSection to render '本文引用 (1)'", mode.name)
			}

			// 4b. Focus mode on NoteCanvas
			fx.app.ToggleFocusMode()
			assertValidPNG(t, mode.name+"/note-focus", tt)
			fx.app.ToggleFocusMode()

			// 4c. Embedded Whiteboard fullscreen modal
			fx.app.openWhiteboardModal(fx.embeddedWBID)
			assertValidPNG(t, mode.name+"/embedded-wb-modal", tt)
			fx.app.closeWhiteboardModal()

			// 4d. Revision History Diff modal (split, unified, full preview)
			fx.app.OpenRevisions(fx.richNoteID)
			if !fx.app.RevisionsOpen() {
				t.Fatalf("[%s] expected Revisions modal to be open", mode.name)
			}
			assertValidPNG(t, mode.name+"/revisions-diff", tt)
			fx.app.revisionsPreviewFull = true
			assertValidPNG(t, mode.name+"/revisions-preview", tt)
			fx.app.revisionsOpen = false

			// 5. Whiteboards Gallery
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavWhiteboards})
			assertValidPNG(t, mode.name+"/whiteboards-gallery", tt)

			// 6. Whiteboard Workspace
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: fx.standaloneWBID})
			assertValidPNG(t, mode.name+"/whiteboard-workspace", tt)

			// 7. Templates view + Create/Edit modal
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavTemplates})
			assertValidPNG(t, mode.name+"/templates", tt)
			fx.app.openCreateTemplateModal()
			assertValidPNG(t, mode.name+"/template-modal", tt)
			fx.app.tplModalOpen = false

			// 8. Database view (Table, Board/Kanban, Gallery, Schema Modal)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavDatabase})
			fx.app.dbViewMode = "table"
			assertValidPNG(t, mode.name+"/database-table", tt)
			fx.app.dbViewMode = "board"
			assertValidPNG(t, mode.name+"/database-board", tt)
			fx.app.dbViewMode = "gallery"
			assertValidPNG(t, mode.name+"/database-gallery", tt)
			fx.app.dbSchemaOpen = true
			assertValidPNG(t, mode.name+"/database-schema", tt)
			fx.app.dbSchemaOpen = false

			// 9. Trash view (Notes, Folders, Whiteboards tabs)
			fx.app.NavigateTo(state.NavTarget{Kind: state.NavTrash})
			fx.app.trashTab = 0
			assertValidPNG(t, mode.name+"/trash-notes", tt)
			fx.app.trashTab = 1
			assertValidPNG(t, mode.name+"/trash-folders", tt)
			fx.app.trashTab = 2
			assertValidPNG(t, mode.name+"/trash-whiteboards", tt)

			// 10. Command Search Modal (⌘K) - empty recent state + query search
			fx.app.OpenCommandSearch()
			assertValidPNG(t, mode.name+"/cmdk-recent", tt)
			fx.app.cmdQuery = "原生"
			assertValidPNG(t, mode.name+"/cmdk-search", tt)
			fx.app.cmdOpen = false

			// 11. Shortcuts Cheatsheet Modal (⌘/)
			fx.app.OpenShortcuts()
			assertValidPNG(t, mode.name+"/shortcuts", tt)
			fx.app.shortcutsOpen = false

			// 12. Settings Modal
			fx.app.OpenSettings()
			assertValidPNG(t, mode.name+"/settings", tt)
			fx.app.settingsOpen = false
		})
	}
}

func TestShellInteractionsAndShortcuts(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Open Cmd+K palette & verify Recent Notes shown
	fx.app.OpenCommandSearch()
	tt.Frame()
	if !fx.app.CommandSearchOpen() {
		t.Fatal("expected CommandSearchModal open")
	}
	if !tt.HasText("最近打开") {
		t.Fatal("expected Cmd+K empty state to display '最近打开'")
	}
	fx.app.cmdOpen = false
	tt.Frame()

	// 2. Open Cmd+/ shortcuts modal
	fx.app.OpenShortcuts()
	tt.Frame()
	if !fx.app.ShortcutsOpen() || !tt.HasText("快捷键速查表") {
		t.Fatal("expected ShortcutsModal to render")
	}
	fx.app.shortcutsOpen = false
	tt.Frame()

	// 3. Open Settings modal & switch theme Light -> Dark
	fx.app.OpenSettings()
	tt.Frame()
	if !fx.app.SettingsOpen() || !tt.HasText("偏好设置") {
		t.Fatal("expected SettingsModal to render")
	}
	fx.app.SetThemeMode(theme.ThemeDark)
	tt.SetDark(true)
	tt.Frame()
	if got := fx.st.Prefs().ThemeMode; got != theme.ThemeDark {
		t.Fatalf("expected persisted ThemeDark, got %q", got)
	}
	fx.app.settingsOpen = false
	tt.Frame()

	// 4. Create new blank note & verify navigation + NavHistory back/forward
	beforeCount := len(fx.st.Snapshot().Notes)
	fx.app.createBlankNoteAndOpen(nil, nil)
	tt.Frame()
	cur := fx.app.CurrentTarget()
	if cur.Kind != state.NavNote || cur.ID == "" {
		t.Fatalf("expected NavNote after createBlankNoteAndOpen, got %+v", cur)
	}
	if afterCount := len(fx.st.Snapshot().Notes); afterCount != beforeCount+1 {
		t.Fatalf("expected note count %d -> %d, got %d", beforeCount, beforeCount+1, afterCount)
	}
	if !fx.app.NavigateBack() || fx.app.CurrentTarget().Kind != state.NavHome {
		t.Fatalf("expected NavigateBack to return to NavHome, got %+v", fx.app.CurrentTarget())
	}
	if !fx.app.NavigateForward() || fx.app.CurrentTarget().ID != cur.ID {
		t.Fatalf("expected NavigateForward to return to %s, got %+v", cur.ID, fx.app.CurrentTarget())
	}

	// 5. Toggle sidebar collapse and verify UIPrefs persisted
	fx.app.ToggleSidebar()
	tt.Frame()
	if !fx.st.Prefs().SidebarCollapsed {
		t.Fatal("expected SidebarCollapsed=true")
	}
	assertValidPNG(t, "sidebar-collapsed", tt)
	fx.app.ToggleSidebar()
	tt.Frame()

	// 6. Test Markdown import flow via importUploadedFiles
	beforeImport := len(fx.st.Snapshot().Notes)
	fx.app.importUploadedFiles([]field.File{
		{
			Name: "imported-note.md",
			Data: []byte("---\ntitle: 导入测试文档\ntags: [导入]\n---\n\n正文内容。\n"),
		},
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(fx.st.Snapshot().Notes) > beforeImport {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(fx.st.Snapshot().Notes) <= beforeImport {
		t.Fatal("expected imported Markdown note to appear in workspace snapshot")
	}

	// 7. Test full workspace Zip export with deterministic save hook
	var (
		exportMu   sync.Mutex
		exportName string
		exportData []byte
	)
	fx.app.SetSaveFileFunc(func(defaultName string, data []byte, _ string, _ []string) (string, error) {
		exportMu.Lock()
		exportName = defaultName
		exportData = append([]byte(nil), data...)
		exportMu.Unlock()
		return "/tmp/" + defaultName, nil
	})
	fx.app.exportFullWorkspaceZip()
	exportMu.Lock()
	if !strings.HasSuffix(exportName, ".zip") || len(exportData) < 64 {
		exportMu.Unlock()
		t.Fatalf("expected non-empty .zip export, got name=%q len=%d", exportName, len(exportData))
	}
	exportMu.Unlock()

	// 8. Test zero-placeholder BacklinksSection on a note with zero backlinks and zero attached whiteboards
	fx.app.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: fx.backlinkSrcID})
	tt.Frame()
	if tt.HasText("所在白板") || tt.HasText("反向链接") {
		t.Fatal("expected zero-placeholder BacklinksSection when note has neither backlinks nor attached whiteboards")
	}
}

func TestQuickNoteViewLightAndDarkAndSave(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	closed := false
	fx.app.SetQuickNoteCloser(func() {
		closed = true
	})

	for _, dark := range []bool{false, true} {
		if dark {
			fx.app.SetThemeMode(theme.ThemeDark)
		} else {
			fx.app.SetThemeMode(theme.ThemeLight)
		}
		tt := ui.NewTesterWith(fx.app.QuickNoteView, 640, 800, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 42, Left: 72, Bottom: 34})
		label := "quicknote-light"
		if dark {
			label = "quicknote-dark"
		}
		assertValidPNG(t, label, tt)
		if !tt.HasText("Quick Note") {
			t.Fatalf("[%s] expected Quick Note header text", label)
		}
	}

	// Save a quick note and verify persistence + draft reset
	beforeNotes := len(fx.st.Snapshot().Notes)
	fx.app.qnTitle = "随手记：纯原生 Quick Note 验证"
	fx.app.qnTagsText = "灵感, 闪念"
	fx.app.saveQuickNoteAndReset()

	if err := fx.st.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh after quicknote save: %v", err)
	}
	if len(fx.st.Snapshot().Notes) != beforeNotes+1 {
		t.Fatalf("expected quicknote persisted, count %d -> %d", beforeNotes, len(fx.st.Snapshot().Notes))
	}
	if fx.app.qnTitle != "" || fx.app.qnTagsText != "" {
		t.Fatalf("expected quicknote draft reset after save, got title=%q tags=%q", fx.app.qnTitle, fx.app.qnTagsText)
	}

	fx.app.closeQuickNoteWindow()
	if !closed {
		t.Fatal("expected closeQuickNoteWindow to invoke closer callback")
	}
}

func TestHotkeyConversionRoundTrip(t *testing.T) {
	cases := []struct {
		acc     string
		display string
		back    string
	}{
		{acc: "Alt+Space", display: "alt+space", back: "Alt+Space"},
		{acc: "CmdOrCtrl+Shift+N", display: "mod+shift+n", back: "CmdOrCtrl+Shift+N"},
		{acc: "Option+Space", display: "alt+space", back: "Alt+Space"},
	}
	for _, tc := range cases {
		if got := acceleratorToDisplayHotkey(tc.acc); got != tc.display {
			t.Errorf("acceleratorToDisplayHotkey(%q) = %q, want %q", tc.acc, got, tc.display)
		}
		if got := displayHotkeyToAccelerator(tc.display); got != tc.back {
			t.Errorf("displayHotkeyToAccelerator(%q) = %q, want %q", tc.display, got, tc.back)
		}
	}
}

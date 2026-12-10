package shell

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func saveRetinaPNG(t *testing.T, outDir, filename string, img *image.RGBA) {
	t.Helper()
	if img == nil {
		t.Fatalf("%s: nil screenshot image", filename)
	}
	if img.Bounds().Dx() < 2000 || img.Bounds().Dy() < 1400 {
		t.Fatalf("%s: expected 2x Retina pixel dimensions, got %dx%d", filename, img.Bounds().Dx(), img.Bounds().Dy())
	}
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", outDir, err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode(%s): %v", filename, err)
	}
	dst := filepath.Join(outDir, filename)
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", dst, err)
	}
}

func TestRetinaV11ShowcaseVisualAudit(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_RETINA_V11_DIR"))
	ctx := context.Background()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer dbStore.Close()

	localStore, err := local.New(dir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}

	broker := events.NewBroker()
	ops := noteops.NewService(dbStore, broker)
	blobSvc := blob.NewService(dbStore, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	settings := config.NewDesktopSettingsStore(cfg)

	seedRes, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{})
	if err != nil {
		t.Fatalf("SeedDemoWorkspace: %v", err)
	}
	if seedRes.NotesCreated == 0 || seedRes.CollectionID == "" || seedRes.WhiteboardID == "" {
		t.Fatalf("unexpected SeedDemoResult: %+v", seedRes)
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
		p.DemoSeeded = true
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}
	defer st.Close()

	app := NewApp(st)
	defer app.Close()
	_ = st.UpdatePrefs(func(p *state.UIPrefs) { p.SidebarCollapsed = false })

	// Verify 220pt compact default sidebar width on fresh app.
	if app.sidebarWidth != 220 {
		t.Fatalf("expected default sidebarWidth == 220pt, got %.1f", app.sidebarWidth)
	}

	const winW, winH = 1280, 860
	newRetinaTester := func(dark bool) *ui.Tester {
		if dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			app.MainView(c)
		}, winW, winH, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		return tt
	}

	// 1. Light Apple Glass — Home View with 220pt Sidebar + 54pt TopBar + Seeded Showcase items
	app.SetSurfaceMaterial(theme.SurfaceGlass)
	app.NavigateTo(state.NavTarget{Kind: state.NavHome})
	tt := newRetinaTester(false)
	if app.layoutMetrics().sbHeaderRect.H != 54 || app.layoutMetrics().topBarRect.H != 54 {
		t.Fatalf("expected 54pt unified header height, got sb=%.1f tb=%.1f",
			app.layoutMetrics().sbHeaderRect.H, app.layoutMetrics().topBarRect.H)
	}
	saveRetinaPNG(t, outDir, "v11_01_demo_home_light_glass.png", tt.Image())

	// 2. Light Apple Glass — Welcome to Mote (Top: Page comment, Callout, 2-Columns, Toggle H2 + Mermaid Preview)
	app.OpenNote(noteops.DemoNoteWelcomeID)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	saveRetinaPNG(t, outDir, "v11_02_welcome_note_top_light.png", tt.Image())

	// 3. Scroll midway (+dy scrolls down!) — Inline & Block Math (transparent vector rendering) + Inline Amber Comment Highlight + Table
	tt.Wheel(760, 460, 0, 520)
	tt.Frame()
	tt.Frame()
	saveRetinaPNG(t, outDir, "v11_03_welcome_note_math_comments_light.png", tt.Image())

	// Open the anchored inline comment popover by clicking the right-margin comment indicator button
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && strings.Contains(strings.ToLower(acc.Name), "comment") && acc.Bounds.Y > 120 {
			tt.ClickAt(acc.Bounds.X+acc.Bounds.W/2, acc.Bounds.Y+acc.Bounds.H/2)
			tt.Frame()
			tt.Frame()
			break
		}
	}
	saveRetinaPNG(t, outDir, "v11_04_inline_comment_popover_light.png", tt.Image())
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 4. Scroll all the way to bottom — Title scrolled away + Embedded Collection + In-Flow Transparent Backlinks/References
	for range 6 {
		tt.Wheel(760, 460, 0, 500)
		tt.Frame()
	}
	tt.Frame()
	if !tt.HasText("Backlinks (7)") && !tt.HasText("References (3)") {
		t.Fatalf("expected Backlinks/References in-flow at document bottom, texts=%v", tt.Texts())
	}
	saveRetinaPNG(t, outDir, "v11_05_comments_drawer_light.png", tt.Image())

	// Open Right-Side Comments Drawer (Open + Resolved threads) while at bottom so both Backlinks & Comments Drawer are visible!
	app.OpenCommentsDrawer()
	tt.Frame()
	tt.Frame()
	saveRetinaPNG(t, outDir, "v11_05_comments_drawer_light.png", tt.Image())
	app.commentsDrawerOpen = false

	// 6. Dark Mode — Mote Single-Surface Multiline Equation Popover + Empty "TeX Add a TeX equation" bar
	mathDemoNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Equation Editing Showcase",
		ContentJSON: []byte(`{"type":"doc","content":[` +
			`{"type":"paragraph","content":[{"type":"text","text":"Relativistic dispersion relation with inline momentum "},{"type":"inlineMath","attrs":{"latex":"p = \\hbar k"}},{"type":"text","text":" and empty token "},{"type":"inlineMath","attrs":{"latex":""}},{"type":"text","text":"."}]},` +
			`{"type":"blockMath","attrs":{"latex":""}},` +
			`{"type":"blockMath","attrs":{"latex":"|x| = \\begin{cases}\n  x, &\\quad x \\geq 0 \\\\\n  -x, &\\quad x < 0\n\\end{cases}"}}` +
			`]}`),
	})
	if err != nil {
		t.Fatalf("CreateNote mathDemoNote: %v", err)
	}
	_ = st.Refresh(ctx)
	app.OpenNote(mathDemoNote.ID)
	ttDark := newRetinaTester(true)
	ttDark.Frame()
	// Click the SECOND blockMath (the multiline piecewise |x| formula!) to open the multiline Mote equation popover!
	var mathBtns []ui.AccessInfo
	for _, acc := range ttDark.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Bounds.W > 300 && acc.Bounds.Y > 180 {
			mathBtns = append(mathBtns, acc)
		}
	}
	if len(mathBtns) < 2 {
		t.Fatalf("expected >= 2 blockMath buttons, got %d", len(mathBtns))
	}
	piecewiseBtn := mathBtns[len(mathBtns)-1]
	ttDark.ClickAt(piecewiseBtn.Bounds.X+piecewiseBtn.Bounds.W/2, piecewiseBtn.Bounds.Y+piecewiseBtn.Bounds.H/2)
	ttDark.Move(10, 10)
	ttDark.Frame()
	ttDark.Frame()
	saveRetinaPNG(t, outDir, "v11_06_math_popover_dark.png", ttDark.Image())

	// 7. Light Apple Glass — Product Roadmap Collection (All Specs full-width Table + By Status Board)
	ttLight2 := newRetinaTester(false)
	app.OpenCollection(noteops.DemoCollectionRoadmapID)
	ttLight2.Frame()
	ttLight2.Frame()
	saveRetinaPNG(t, outDir, "v11_07_collection_roadmap_table_light.png", ttLight2.Image())

	if err := ttLight2.Click("By Status"); err != nil {
		t.Fatalf("Click By Status view tab: %v", err)
	}
	ttLight2.Frame()
	ttLight2.Frame()
	saveRetinaPNG(t, outDir, "v11_08_collection_roadmap_board_light.png", ttLight2.Image())

	// 8. Light Apple Glass — System Architecture Canvas (Shapes + Curved Connectors + Sticky + Live NoteCard)
	app.OpenWhiteboard(noteops.DemoWhiteboardArchID)
	ttLight2.Frame()
	ttLight2.Frame()
	ttLight2.Frame()
	saveRetinaPNG(t, outDir, "v11_09_architecture_canvas_light.png", ttLight2.Image())
}

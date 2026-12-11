package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/shell"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func main() {
	htmlLightPath := flag.String("html-light", "", "Optional path to captured Light WKWebView PNG for HTML block showcase")
	htmlDarkPath := flag.String("html-dark", "", "Optional path to captured Dark WKWebView PNG for HTML block showcase")
	onlyHTML := flag.Bool("only-html", false, "Only regenerate mote-html-block-{light,dark}.png")
	flag.Parse()

	outDir := filepath.Join("docs", "assets")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		panic(err)
	}

	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "mote-readme-shots-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(tmpDir)

	dbStore, err := sqlite.Open(ctx, filepath.Join(tmpDir, "mote.db"))
	if err != nil {
		panic(err)
	}
	defer dbStore.Close()

	localStore, err := local.New(tmpDir)
	if err != nil {
		panic(err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(dbStore, localStore, 20<<20, filepath.Join(tmpDir, "cache", "thumbs"), 64)
	ops := noteops.NewService(dbStore, broker)
	cfg := config.Defaults()
	cfg.DataDir = tmpDir
	settings := config.NewDesktopSettingsStore(cfg)

	seed, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{})
	if err != nil {
		panic(err)
	}

	st := state.New(state.Deps{
		DataDir:     tmpDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	defer st.Close()
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.DemoSeeded = true
		p.SidebarCollapsed = true
		p.SurfaceMaterial = string(theme.SurfaceGlass)
		p.PageWidth = state.PageWidthStandard
	})
	if err := st.Refresh(ctx); err != nil {
		panic(err)
	}

	app := shell.NewApp(st)
	defer app.Close()
	app.SetSurfaceMaterial(theme.SurfaceGlass)

	renderMain := func(dark bool, winH int, setup func()) *image.RGBA {
		if dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		setup()
		tt := ui.NewTesterWith(app.MainView, 1240, winH, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		// Render several frames so async layout/Mermaid/math/caches settle cleanly.
		for i := 0; i < 4; i++ {
			tt.Frame()
		}
		img := tt.Image()
		drawTrafficLights(img, 2.0, 26, 37.75)
		return frameWindow(img, 20, dark, 1600)
	}

	if !*onlyHTML {
		// 0. Home Workspace Gallery (Light & Dark Apple Liquid Glass prism-aurora stage)
		homeLight := renderMain(false, 560, func() {
			app.OpenWorkspaceRoot()
		})
		writePNG(filepath.Join(outDir, "mote-home-light.png"), homeLight)

		homeDark := renderMain(true, 560, func() {
			app.OpenWorkspaceRoot()
		})
		writePNG(filepath.Join(outDir, "mote-home-dark.png"), homeDark)

		// 1. Hero Light Editor (framed cleanly below the live Mermaid diagram)
		editorLight := renderMain(false, 845, func() {
			app.OpenNote(seed.PrimaryNoteID)
		})
		writePNG(filepath.Join(outDir, "mote-editor-light.png"), editorLight)

		// 2. Hero Dark Editor
		editorDark := renderMain(true, 845, func() {
			app.OpenNote(seed.PrimaryNoteID)
		})
		writePNG(filepath.Join(outDir, "mote-editor-dark.png"), editorDark)

		// 3. Multi-View Collection (Product Roadmap)
		colLight := renderMain(false, 640, func() {
			app.OpenCollection(seed.CollectionID)
		})
		writePNG(filepath.Join(outDir, "mote-collections.png"), colLight)

		// 4. Infinite Vector Canvas (Mote Canvas)
		canvasLight := renderMain(false, 680, func() {
			app.OpenWhiteboard(seed.WhiteboardID)
		})
		writePNG(filepath.Join(outDir, "mote-canvas.png"), canvasLight)
	}

	// 4b. HTML Block + Agent Collaboration Showcase (only regenerate when explicitly requested
	// or when captured WKWebView PNGs are provided so existing real captures are preserved).
	if *onlyHTML || *htmlLightPath != "" || *htmlDarkPath != "" {
		generateHTMLBlockShowcase(ctx, ops, st, app, outDir, *htmlLightPath, *htmlDarkPath)
	}
	if *onlyHTML {
		return
	}

	// 5. Floating Windows showcase: Pinned Desktop Note (calm clean topbar) + Quick Note
	app.SetThemeMode(contracts.ThemeLight)
	app.SetSurfaceMaterial(theme.SurfaceGlass)

	pinnedSess := app.NewPinnedNoteSession(seed.PrimaryNoteID, shell.PinnedNoteHooks{
		IsAlwaysOnTop: func() bool { return true },
	})
	defer pinnedSess.Close()
	ttPin := ui.NewTesterWith(pinnedSess.View, 480, 572, ui.TesterOptions{
		Dark:        false,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttPin.SetTitleBar(ui.TitleBar{Height: 46, Left: 72, Bottom: 30})
	ttPin.SetScale(2.0)
	for i := 0; i < 4; i++ {
		ttPin.Frame()
	}
	pinRaw := ttPin.Image()
	drawTrafficLights(pinRaw, 2.0, 20, 23)

	app.PrepareQuickNoteForOpen()
	ttQuick := ui.NewTesterWith(app.QuickNoteView, 520, 440, ui.TesterOptions{
		Dark:        false,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttQuick.SetTitleBar(ui.TitleBar{Height: 46, Left: 72, Bottom: 30})
	ttQuick.SetScale(2.0)
	for i := 0; i < 3; i++ {
		ttQuick.Frame()
	}
	ttQuick.ClickAt(80, 68)
	ttQuick.Frame()
	ttQuick.Type("Quick Capture")
	ttQuick.Frame()
	ttQuick.ClickAt(120, 106)
	ttQuick.Frame()
	ttQuick.Type("Press Option+Space anywhere to jot ideas")
	ttQuick.Key(0, ui.KeyEnter)
	ttQuick.Frame()
	ttQuick.Type("Syncs live into SQLite WAL & open windows")
	ttQuick.Key(0, ui.KeyEnter)
	ttQuick.Frame()
	ttQuick.Type("Supports [[Welcome to Mote]] and #tags")
	for i := 0; i < 3; i++ {
		ttQuick.Frame()
	}
	quickRaw := ttQuick.Image()
	drawTrafficLights(quickRaw, 2.0, 20, 23)

	floatingShowcase := composeFloatingShowcase(pinRaw, quickRaw, 1600)
	writePNG(filepath.Join(outDir, "mote-floating.png"), floatingShowcase)
}

func drawTrafficLights(img *image.RGBA, scale float64, startX, centerY float64) {
	colors := []color.RGBA{
		{R: 0xFF, G: 0x5F, B: 0x57, A: 0xFF},
		{R: 0xFE, G: 0xBC, B: 0x2E, A: 0xFF},
		{R: 0x28, G: 0xC8, B: 0x40, A: 0xFF},
	}
	strokeColors := []color.RGBA{
		{R: 0xE0, G: 0x44, B: 0x3E, A: 0xFF},
		{R: 0xD8, G: 0x9E, B: 0x24, A: 0xFF},
		{R: 0x1A, G: 0xAB, B: 0x29, A: 0xFF},
	}
	r := 6.0 * scale
	spacing := 20.0 * scale
	cy := centerY * scale
	for i, c := range colors {
		cx := startX*scale + float64(i)*spacing
		drawAntialiasedDisc(img, cx, cy, r, c, strokeColors[i], 1.0*scale)
	}
}

func drawAntialiasedDisc(img *image.RGBA, cx, cy, r float64, fill, stroke color.RGBA, strokeW float64) {
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(cx-r-2)))
	maxX := min(b.Max.X-1, int(math.Ceil(cx+r+2)))
	minY := max(b.Min.Y, int(math.Floor(cy-r-2)))
	maxY := min(b.Max.Y-1, int(math.Ceil(cy+r+2)))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			alpha := clamp01(r + 0.5 - d)
			if alpha <= 0 {
				continue
			}
			col := fill
			if d > r-strokeW {
				t := clamp01((d - (r - strokeW)) / strokeW)
				col = lerpColor(fill, stroke, t*0.55)
			}
			blendOver(img, x, y, col, alpha)
		}
	}
}

func frameWindow(win *image.RGBA, radiusPt float64, dark bool, targetWidth int) *image.RGBA {
	wb := win.Bounds()
	w, h := wb.Dx(), wb.Dy()
	pad := 56
	cw, ch := w+pad*2, h+pad*2
	canvas := image.NewRGBA(image.Rect(0, 0, cw, ch))

	// Subtle calm editorial backdrop so macOS rounded corners and soft shadow read crisply on GitHub.
	for y := 0; y < ch; y++ {
		ty := float64(y) / float64(ch)
		for x := 0; x < cw; x++ {
			tx := float64(x) / float64(cw)
			var c color.RGBA
			if dark {
				c = color.RGBA{
					R: uint8(17 + 7*tx),
					G: uint8(19 + 7*ty),
					B: uint8(24 + 10*(tx+ty)*0.5),
					A: 255,
				}
			} else {
				c = color.RGBA{
					R: uint8(242 - 6*tx),
					G: uint8(244 - 5*ty),
					B: uint8(248 - 3*(1-tx)),
					A: 255,
				}
			}
			canvas.SetRGBA(x, y, c)
		}
	}

	compositeRoundedWindow(canvas, win, pad, pad, radiusPt*2.0, dark)
	return resizeWidth(canvas, targetWidth)
}

func composeFloatingShowcase(pinWin, quickWin *image.RGBA, targetWidth int) *image.RGBA {
	pw, ph := pinWin.Bounds().Dx(), pinWin.Bounds().Dy()
	qw, qh := quickWin.Bounds().Dx(), quickWin.Bounds().Dy()
	pad := 72
	gap := 56
	cw := pad*2 + pw + gap + qw
	ch := pad*2 + max(ph, qh)
	canvas := image.NewRGBA(image.Rect(0, 0, cw, ch))

	// Warm calm studio gradient matching Mote's warm cream + sky glass accents.
	for y := 0; y < ch; y++ {
		ty := float64(y) / float64(ch)
		for x := 0; x < cw; x++ {
			tx := float64(x) / float64(cw)
			c := color.RGBA{
				R: uint8(244 - 7*tx),
				G: uint8(244 - 4*ty),
				B: uint8(249 - 4*(1-tx)),
				A: 255,
			}
			canvas.SetRGBA(x, y, c)
		}
	}

	pinY := pad + (max(ph, qh)-ph)/2
	quickY := pad + (max(ph, qh)-qh)/2
	compositeRoundedWindow(canvas, pinWin, pad, pinY, 32, false)
	compositeRoundedWindow(canvas, quickWin, pad+pw+gap, quickY, 32, false)
	return resizeWidth(canvas, targetWidth)
}

func compositeRoundedWindow(dst *image.RGBA, win *image.RGBA, ox, oy int, radius float64, dark bool) {
	w, h := win.Bounds().Dx(), win.Bounds().Dy()
	// Soft analytical drop shadow around rounded rect
	shadowBlur := 34.0
	shadowDY := 14.0
	shadowMaxAlpha := 0.16
	if dark {
		shadowMaxAlpha = 0.42
	}
	sMinX := max(0, ox-int(shadowBlur))
	sMaxX := min(dst.Bounds().Dx()-1, ox+w+int(shadowBlur))
	sMinY := max(0, oy-int(shadowBlur)+int(shadowDY))
	sMaxY := min(dst.Bounds().Dy()-1, oy+h+int(shadowBlur)+int(shadowDY))
	for y := sMinY; y <= sMaxY; y++ {
		for x := sMinX; x <= sMaxX; x++ {
			d := sdRoundRect(float64(x-ox)-float64(w)/2, float64(y-oy)-shadowDY-float64(h)/2, float64(w)/2, float64(h)/2, radius)
			if d < shadowBlur {
				var a float64
				if d <= 0 {
					a = shadowMaxAlpha
				} else {
					t := 1.0 - d/shadowBlur
					a = shadowMaxAlpha * t * t * t
				}
				blendOver(dst, x, y, color.RGBA{0, 0, 0, 255}, a)
			}
		}
	}

	// Rounded window clip + 1px hairline border
	borderCol := color.RGBA{0, 0, 0, 26}
	if dark {
		borderCol = color.RGBA{255, 255, 255, 30}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			d := sdRoundRect(float64(x)+0.5-float64(w)/2, float64(y)+0.5-float64(h)/2, float64(w)/2, float64(h)/2, radius)
			cov := clamp01(0.5 - d)
			if cov <= 0 {
				continue
			}
			srcC := win.RGBAAt(x, y)
			blendOver(dst, ox+x, oy+y, srcC, cov)
			if d > -1.5 && d < 0.5 {
				bAlpha := float64(borderCol.A) / 255.0 * cov
				blendOver(dst, ox+x, oy+y, borderCol, bAlpha)
			}
		}
	}
}

func sdRoundRect(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - (bx - r)
	qy := math.Abs(py) - (by - r)
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

func resizeWidth(src *image.RGBA, targetW int) *image.RGBA {
	sb := src.Bounds()
	if sb.Dx() <= targetW {
		return src
	}
	targetH := int(math.Round(float64(sb.Dy()) * float64(targetW) / float64(sb.Dx())))
	dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, sb, draw.Src, nil)
	return dst
}

func writePNG(path string, img *image.RGBA) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("Wrote %s (%dx%d, %d KB)\n", path, img.Bounds().Dx(), img.Bounds().Dy(), len(buf.Bytes())/1024)
}

func blendOver(dst *image.RGBA, x, y int, c color.RGBA, a float64) {
	if a <= 0 {
		return
	}
	bg := dst.RGBAAt(x, y)
	inv := 1.0 - a
	dst.SetRGBA(x, y, color.RGBA{
		R: uint8(math.Round(float64(c.R)*a + float64(bg.R)*inv)),
		G: uint8(math.Round(float64(c.G)*a + float64(bg.G)*inv)),
		B: uint8(math.Round(float64(c.B)*a + float64(bg.B)*inv)),
		A: 255,
	})
}

func lerpColor(a, b color.RGBA, t float64) color.RGBA {
	inv := 1.0 - t
	return color.RGBA{
		R: uint8(math.Round(float64(a.R)*inv + float64(b.R)*t)),
		G: uint8(math.Round(float64(a.G)*inv + float64(b.G)*t)),
		B: uint8(math.Round(float64(a.B)*inv + float64(b.B)*t)),
		A: 255,
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func loadOptionalBitmap(path string) (*ui.Bitmap, float32) {
	if path == "" {
		return nil, 0
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return nil, 0
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil || bmp == nil {
		return nil, 0
	}
	w, h := bmp.Size()
	if w <= 0 || h <= 0 {
		return nil, 0
	}
	return bmp, float32(h) / float32(w)
}

func generateHTMLBlockShowcase(ctx context.Context, ops *noteops.Service, st *state.AppState, app *shell.App, outDir, lightPNGPath, darkPNGPath string) {
	lightBmp, lightAspect := loadOptionalBitmap(lightPNGPath)
	darkBmp, darkAspect := loadOptionalBitmap(darkPNGPath)

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Q4 Growth & Live Agent Brief",
		Tags:    []string{"agent", "dashboard", "metrics"},
		Content: "Markdown carries the narrative while AI agents render live, interactive HTML blocks directly inside the page — no code chrome, no switching tabs.",
	})
	if err != nil {
		panic(err)
	}

	sampleHTML := `<div class="wrap"><h3>Q4 Growth &amp; Latency Overview</h3><p>Active Teams: 14,280 (+18.4% MoM) · Net Retention: 121.5% (+3.2 pp) · Latency p95: 38 ms (-11 ms)</p></div>`
	insRes, err := ops.InsertNoteBlocks(ctx, note.ID, noteops.InsertBlocksInput{
		Position: "end",
		Blocks: []noteops.BlockSpecInput{
			{Type: "html", HTML: sampleHTML},
			{Type: "heading", Level: 3, Text: "Human–Agent Iteration Loop"},
			{Type: "taskList", Items: []string{
				"Agent publishes KPI & SVG trend block via MCP / CLI",
				"Leave a block comment directly on the visual component to request edits",
				"Agent reads comment thread and updates the HTML block live via SSE",
			}},
		},
	})
	if err != nil || len(insRes.Inserted) == 0 {
		panic(fmt.Errorf("insert html showcase blocks: %v", err))
	}
	htmlBlkID := insRes.Inserted[0].ID

	// Mark the first checklist item done for visual rhythm.
	if len(insRes.Inserted) >= 3 && len(insRes.Inserted[2].Children) > 0 {
		checked := true
		_, _ = ops.UpdateNoteBlock(ctx, note.ID, insRes.Inserted[2].Children[0].ID, noteops.UpdateBlockInput{Checked: &checked})
	}

	// Attach a realistic block-level comment directly onto the HTML block.
	_, err = ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID:  note.ID,
		Scope:   "block",
		BlockID: htmlBlkID,
		Author:  "You",
		Body:    "Add EU-Central latency breakdown and switch chart to weekly cadence.",
	})
	if err != nil {
		panic(err)
	}

	if err := st.Refresh(ctx); err != nil {
		panic(err)
	}

	app.SetMainHTMLRenderer(func(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
		bmp, aspect := lightBmp, lightAspect
		if dark && darkBmp != nil {
			bmp, aspect = darkBmp, darkAspect
		}
		if bmp == nil || aspect <= 0 {
			return false
		}
		h := width * aspect
		if h < 120 {
			h = 120
		}
		ui.Image(c.Key("shot-html-"+slotKey), bmp).FillWidth().Height(h)
		return true
	})
	defer app.SetMainHTMLRenderer(nil)

	for _, tc := range []struct {
		dark bool
		file string
	}{
		{false, "mote-html-block-light.png"},
		{true, "mote-html-block-dark.png"},
	} {
		if tc.dark {
			app.SetThemeMode(contracts.ThemeDark)
		} else {
			app.SetThemeMode(contracts.ThemeLight)
		}
		app.OpenNote(note.ID)
		tt := ui.NewTesterWith(app.MainView, 1380, 760, ui.TesterOptions{
			Dark:        tc.dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
		tt.SetScale(2.0)
		for i := 0; i < 4; i++ {
			tt.Frame()
		}
		img := tt.Image()
		drawTrafficLights(img, 2.0, 26, 37.75)
		framed := frameWindow(img, 20, tc.dark, 1600)
		writePNG(filepath.Join(outDir, tc.file), framed)
	}
}

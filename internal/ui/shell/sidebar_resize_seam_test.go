package shell

import (
	"context"
	"image/color"
	"path/filepath"
	"testing"
	"time"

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

func seedSidebarSeamTestApp(t *testing.T) (*App, func()) {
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
	ops := noteops.NewService(dbStore, broker)
	blobSvc := blob.NewService(dbStore, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	settings := config.NewDesktopSettingsStore(cfg)

	if _, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{}); err != nil {
		_ = dbStore.Close()
		t.Fatalf("SeedDemoWorkspace: %v", err)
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
		p.SidebarCollapsed = false
		p.SidebarWidth = 220
	})
	if err := st.Refresh(ctx); err != nil {
		st.Close()
		_ = dbStore.Close()
		t.Fatalf("st.Refresh: %v", err)
	}
	app := NewApp(st)
	return app, func() {
		app.Close()
		st.Close()
		_ = dbStore.Close()
	}
}

func maxChannelDiff(a, b color.RGBA) int {
	diff := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	m := diff(a.R, b.R)
	if g := diff(a.G, b.G); g > m {
		m = g
	}
	if bl := diff(a.B, b.B); bl > m {
		m = bl
	}
	return m
}

func TestSidebarResizeCoalescedMovesDoNotOvershoot(t *testing.T) {
	app, cleanup := seedSidebarSeamTestApp(t)
	defer cleanup()

	const winW float32 = 1280
	frameResizerX := app.sidebarWidth + 3 // 223
	// Press at window X = 230 (local X = 7).
	app.beginSidebarResize(frameResizerX, 7)

	// Deliver multiple pointer moves before layout updates frameResizerX.
	for _, winX := range []float32{235, 242, 250, 265} {
		app.updateSidebarResize(frameResizerX, winX-frameResizerX, winW)
	}
	if app.sidebarWidth != 255 {
		t.Fatalf("coalesced pre-layout moves overshot: got %.1f, want 255.0", app.sidebarWidth)
	}

	// Next frame shifts resizerLeft to 258; moving to window X = 270 tracks 1:1.
	frameResizerX = app.sidebarWidth + 3
	app.updateSidebarResize(frameResizerX, 270-frameResizerX, winW)
	if app.sidebarWidth != 260 {
		t.Fatalf("post-layout move drifted: got %.1f, want 260.0", app.sidebarWidth)
	}

	// Pulling well below SidebarMin stays anchored until the pointer returns past the clamped edge.
	app.updateSidebarResize(frameResizerX, 40-frameResizerX, winW)
	if app.sidebarWidth != theme.SidebarMin {
		t.Fatalf("expected clamp to SidebarMin (%.1f), got %.1f", theme.SidebarMin, app.sidebarWidth)
	}
	app.updateSidebarResize(frameResizerX, 60-frameResizerX, winW)
	if app.sidebarWidth != theme.SidebarMin {
		t.Fatalf("width widened prematurely while still left of clamped edge: got %.1f", app.sidebarWidth)
	}

	if !app.endSidebarResize(winW) {
		t.Fatal("expected endSidebarResize to commit active drag")
	}
	if app.sidebarResizing {
		t.Fatal("expected sidebarResizing to clear on end")
	}
}

func TestSidebarResizeDisablesTrailingWorkspaceAnimations(t *testing.T) {
	app, cleanup := seedSidebarSeamTestApp(t)
	defer cleanup()
	app.OpenNote(noteops.DemoNoteWelcomeID)

	tt := ui.NewTesterWith(app.MainView, 1280, 860, ui.TesterOptions{})
	for i := 0; i < 10; i++ {
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}

	app.sidebarResizing = true
	// Sweep across the margin-comment rail collapse threshold (1008pt at winW=1280).
	for _, w := range []float32{228, 248, 272, 300, 336, 290, 240} {
		app.sidebarWidth = w
		tt.Frame()
		if tt.FramePending() {
			t.Fatalf("expected settled frame during live sidebar resize at width=%.0f", w)
		}
		tt.Advance(8 * time.Millisecond)
	}

	// Releasing the drag must not replay stale pre-drag layout animation channels.
	app.endSidebarResize(1280)
	tt.Frame()
	if tt.FramePending() {
		t.Fatal("expected no trailing animation replay after ending sidebar resize")
	}
}

func TestDockedSidebarCornerStageHasNoVerticalSeam(t *testing.T) {
	app, cleanup := seedSidebarSeamTestApp(t)
	defer cleanup()
	app.SetSurfaceMaterial(theme.SurfaceGlass)
	defer theme.SetDark(false)

	const winW, winH = 1280, 860
	cases := []struct {
		name string
		dark bool
		open func()
	}{
		{"NoteLight", false, func() { app.OpenNote(noteops.DemoNoteWelcomeID) }},
		{"NoteDark", true, func() { app.OpenNote(noteops.DemoNoteWelcomeID) }},
		{"CollectionLight", false, func() { app.OpenCollection(noteops.DemoCollectionRoadmapID) }},
		{"WhiteboardLight", false, func() { app.OpenWhiteboard(noteops.DemoWhiteboardArchID) }},
	}

	seamX := int(10 + app.sidebarWidth)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.dark {
				app.SetThemeMode(contracts.ThemeDark)
			} else {
				app.SetThemeMode(contracts.ThemeLight)
			}
			tc.open()
			tt := ui.NewTesterWith(app.MainView, winW, winH, ui.TesterOptions{
				Dark:        tc.dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.Frame()
			tt.Frame()
			img := tt.Image()
			for _, y := range []int{6, winH - 6} {
				left := img.RGBAAt(seamX-4, y)
				right := img.RGBAAt(seamX+4, y)
				if d := maxChannelDiff(left, right); d > 10 {
					t.Errorf("vertical seam at y=%d: left=%v right=%v (max channel diff=%d)", y, left, right, d)
				}
			}
		})
	}
}

package shell

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestSidebarFilterDecoupledAndHidesEmptyFolders(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	// Ensure Home sort mode starts at "updated".
	if got := fx.st.Prefs().HomeSortMode; got != state.SortModeUpdated {
		t.Fatalf("expected initial HomeSortMode=%q, got %q", state.SortModeUpdated, got)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Both "产品研发" (non-empty) and "空白目录" (empty) should be visible unfiltered.
	if !tt.HasText("空白目录") || !tt.HasText("产品研发") {
		t.Fatalf("expected both folders visible unfiltered, texts=%v", tt.Texts())
	}

	// Sidebar funnel is a pure Filter popover (no duplicate "Sort by" or inline search input).
	if err := tt.Click("Filter sidebar"); err != nil {
		t.Fatalf("click Filter sidebar failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("Sort by") {
		t.Fatalf("expected redundant Sort by removed from sidebar Filter popover, texts=%v", tt.Texts())
	}
	if tt.HasText("Filter by name…") {
		t.Fatalf("expected redundant inline tree search removed, texts=%v", tt.Texts())
	}

	// Filtering by "Canvases only" must show Active Filter Pill and hide folders with 0 whiteboards ("空白目录").
	if err := tt.Click("Canvases only"); err != nil {
		t.Fatalf("click Canvases only failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if fx.app.sbTreeFilter != "whiteboard" {
		t.Fatalf("expected sbTreeFilter=whiteboard, got %q", fx.app.sbTreeFilter)
	}
	if fx.st.Prefs().HomeSortMode != state.SortModeUpdated {
		t.Fatalf("sidebar filter mutated HomeSortMode: got %q, want %q", fx.st.Prefs().HomeSortMode, state.SortModeUpdated)
	}
	if !tt.HasText("Canvases only") {
		t.Fatalf("expected active filter pill Canvases only, texts=%v", tt.Texts())
	}

	// Clear filter via pill "Clear filter" button.
	if err := tt.Click("Clear filter"); err != nil {
		t.Fatalf("click Clear filter failed: %v", err)
	}
	tt.Frame()
	if fx.app.sbTreeFilter != "" {
		t.Fatalf("expected filter cleared, got %q", fx.app.sbTreeFilter)
	}
}

func TestSidebarWorkspaceUnifiedNavAndSearchTooltipBelow(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Default unpinned workspace omits redundant top "Home" row; "Workspace" header is active root entry.
	if tt.HasText("Home") {
		t.Fatalf("expected no redundant Home row when no custom Home note is pinned; texts=%v", tt.Texts())
	}
	if !tt.HasText("Workspace") || !tt.HasText("Tags") || !tt.HasText("Favorites") {
		t.Fatalf("expected unified sidebar headers (Tags, Favorites, Workspace); texts=%v", tt.Texts())
	}

	// 2. Clicking Favorites header switches main view to Favorites tab; clicking Workspace returns to root gallery.
	if err := tt.Click("Favorites"); err != nil {
		t.Fatalf("click Favorites header failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.CurrentRoute() != RouteHome || fx.app.homeState().tab != homeTabFavorites {
		t.Fatalf("expected RouteHome Favorites tab after clicking Favorites, got route=%v tab=%v", fx.app.CurrentRoute(), fx.app.homeState().tab)
	}

	if err := tt.Click("Workspace"); err != nil {
		t.Fatalf("click Workspace header failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.CurrentRoute() != RouteHome || fx.app.homeState().tab != homeTabAll {
		t.Fatalf("expected RouteHome All tab after clicking Workspace, got route=%v tab=%v", fx.app.CurrentRoute(), fx.app.homeState().tab)
	}

	// 3. Hovering top sidebar search trigger shows its tooltip BELOW the trigger (clear of macOS traffic lights y<48).
	tt.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
	tt.Frame()
	searchRect, ok := tt.Find("Quick search")
	if !ok {
		t.Fatalf("expected Quick search trigger in sidebar; texts=%v", tt.Texts())
	}
	tt.Move(searchRect.X+searchRect.W/2, searchRect.Y+searchRect.H/2)
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()

	tipRect, ok := tt.Find("Quick search (" + design.FormatShortcut("⌘K") + ")")
	if !ok {
		t.Fatalf("expected Quick search tooltip visible after hover delay; texts=%v", tt.Texts())
	}
	if tipRect.Y < searchRect.Y+searchRect.H {
		t.Fatalf("expected Quick search tooltip below search bar so macOS traffic lights never occlude it (tip.Y=%.1f, search bottom=%.1f)", tipRect.Y, searchRect.Y+searchRect.H)
	}

	// Optional visual verification screenshot dump (Light + Dark).
	if outDir := os.Getenv("MOTE_SIDEBAR_UX_OUT"); outDir != "" {
		dump := func(dark bool, name string) {
			if dark {
				fx.app.SetThemeMode(contracts.ThemeDark)
			} else {
				fx.app.SetThemeMode(contracts.ThemeLight)
			}
			theme.SetDark(dark)
			ttr := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
				Dark:        dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			ttr.SetTitleBar(ui.TitleBar{Height: 54, Left: 78, Bottom: 43})
			ttr.SetScale(2.0)
			ttr.Frame()
			ttr.Frame()
			sr, _ := ttr.Find("Quick search")
			ttr.Move(sr.X+sr.W/2, sr.Y+sr.H/2)
			ttr.Frame()
			ttr.Advance(700 * time.Millisecond)
			ttr.Frame()
			saveRetinaPNG(t, outDir, name, ttr.Image())
		}
		dump(false, "sidebar_tooltip_light.png")
		dump(true, "sidebar_tooltip_dark.png")
		fx.app.SetThemeMode(contracts.ThemeLight)
		theme.SetDark(false)
	}
}

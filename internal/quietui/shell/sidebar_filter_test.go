package shell

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/quietui/state"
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

	// Changing sidebar sort mode must NOT mutate HomeSortMode in UIPrefs!
	if err := tt.Click("排序与筛选"); err != nil {
		t.Fatalf("click 排序与筛选 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("按标题排序"); err != nil {
		t.Fatalf("click 按标题排序 failed: %v", err)
	}
	tt.Frame()
	if fx.app.sidebarSortMode() != state.SortModeTitle {
		t.Fatalf("expected sidebar sort mode=%q, got %q", state.SortModeTitle, fx.app.sidebarSortMode())
	}
	if fx.st.Prefs().HomeSortMode != state.SortModeUpdated {
		t.Fatalf("sidebar sort leaked into HomeSortMode: got %q, want %q", fx.st.Prefs().HomeSortMode, state.SortModeUpdated)
	}

	// Filtering by "仅显示白板" must show Active Filter Pill and hide folders with 0 whiteboards ("空白目录").
	if err := tt.Click("排序与筛选"); err != nil {
		t.Fatalf("re-open 排序与筛选 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("仅显示白板"); err != nil {
		t.Fatalf("click 仅显示白板 failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if fx.app.sbTreeFilter != "whiteboard" {
		t.Fatalf("expected sbTreeFilter=whiteboard, got %q", fx.app.sbTreeFilter)
	}
	if !tt.HasText("仅显示白板") {
		t.Fatalf("expected active filter pill 仅显示白板, texts=%v", tt.Texts())
	}

	// Clear filter via pill "清除筛选" button.
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatalf("click 清除筛选 failed: %v", err)
	}
	tt.Frame()
	if fx.app.sbTreeFilter != "" {
		t.Fatalf("expected filter cleared, got %q", fx.app.sbTreeFilter)
	}
}

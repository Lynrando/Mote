package shell

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestSidebarAndHomeNavigationAccessibilityRoles(t *testing.T) {
	fx := newHomeGalleryFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	col, err := fx.ops.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name: "Sprint Tracker",
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if err := fx.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	hasListItem := func(inSidebar bool, name string) (ui.AccessInfo, bool) {
		for _, n := range tt.AccessAll() {
			if n.Role != ui.RoleListItem || n.Name != name {
				continue
			}
			isSidebar := n.Bounds.X < 240
			if isSidebar == inSidebar {
				return n, true
			}
		}
		return ui.AccessInfo{}, false
	}

	// Sidebar exposes folders, collections, notes, and whiteboards as accessible list items.
	for _, want := range []string{"产品研发", "Sprint Tracker", "Alpha 置顶设计规范", "Beta 架构演进日志", "Gamma 系统拓扑白板"} {
		if _, ok := hasListItem(true, want); !ok {
			t.Fatalf("expected sidebar RoleListItem %q; access=%+v", want, tt.AccessAll())
		}
	}

	// Home Grid cards expose folders, collections, notes, and whiteboards as accessible list items.
	for _, want := range []string{"产品研发", "Sprint Tracker", "Alpha 置顶设计规范", "Beta 架构演进日志", "Gamma 系统拓扑白板"} {
		if _, ok := hasListItem(false, want); !ok {
			t.Fatalf("expected Home Grid RoleListItem %q; access=%+v", want, tt.AccessAll())
		}
	}

	// Child buttons inside list items (e.g., folder chevron) remain accessible.
	if _, ok := tt.Access("Toggle folder"); !ok {
		t.Fatalf("expected folder Toggle folder button to remain accessible inside RoleListItem")
	}

	// Active collection row marks CurrentPage in the sidebar.
	fx.app.OpenCollection(col.ID)
	tt.Frame()
	tt.Frame()
	if node, ok := hasListItem(true, "Sprint Tracker"); !ok || node.Current != ui.CurrentPage {
		t.Fatalf("expected active collection sidebar row to report CurrentPage, got ok=%v node=%+v", ok, node)
	}

	// Switch Home to List view and verify rows also expose RoleListItem.
	fx.app.OpenWorkspaceRoot()
	_ = fx.st.UpdatePrefs(func(p *state.UIPrefs) {
		p.HomeViewMode = state.HomeViewList
	})
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"产品研发", "Sprint Tracker", "Alpha 置顶设计规范", "Beta 架构演进日志", "Gamma 系统拓扑白板"} {
		if _, ok := hasListItem(false, want); !ok {
			t.Fatalf("expected Home List RoleListItem %q", want)
		}
	}
}

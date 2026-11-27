package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

// renderFullPageSettings is the Frontier 3 (#7) extension hook for the full-page
// macOS-style Settings view (replacing the modal dialog in-place inside MainView).
//
// Contract for #7:
//   - Return true when the full-page Settings view is active and has rendered the
//     entire main window surface; MainView will then skip the regular workspace shell
//     and SettingsModal while still rendering Onboarding overlays and QuietToastHost.
//   - Return false when Settings is closed (or not yet replaced by the full-page view),
//     allowing MainView to render the normal workspace shell and fallback SettingsModal.
func (a *App) renderFullPageSettings(
	_ *ui.Context,
	_ theme.Palette,
	_ state.WorkspaceSnapshot,
	_ state.UIPrefs,
) bool {
	return false
}

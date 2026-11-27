package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

// renderOnboardingOverlay is the Frontier 4 (#8) extension hook for the two-step
// full-screen Quiet.md Onboarding flow rendered above MainView via ui.Overlay.
//
// Contract for #8:
//   - Check prefs.OnboardingCompleted (and any manual replay flag from Settings -> About).
//   - When active, render the full-screen overlay via ui.Overlay(c, ...).
//   - QuietToastHost renders after this hook so import/configuration toasts remain visible.
func (a *App) renderOnboardingOverlay(
	_ *ui.Context,
	_ theme.Palette,
	_ state.WorkspaceSnapshot,
	_ state.UIPrefs,
) {
}

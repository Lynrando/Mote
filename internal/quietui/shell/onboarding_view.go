package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

// shouldShowOnboarding reports whether the full-screen first-run / replayed onboarding flow
// should be displayed instead of the two-pane workspace shell.
// Clean extension hook for Wave 3B (`p2-onboarding-dev`).
func (a *App) shouldShowOnboarding() bool {
	if a.onboardingReplay {
		return true
	}
	if a.onboardingDismissed {
		return false
	}
	prefs := a.st.Prefs()
	if prefs.OnboardingCompleted {
		return false
	}
	snap := a.st.Snapshot()
	return len(snap.Notes) == 0 && len(snap.Folders) == 0 && len(snap.Whiteboards) == 0
}

// ReplayOnboarding opens the full-screen onboarding flow from Settings or command actions.
// Clean extension hook for Wave 3B (`p2-onboarding-dev`).
func (a *App) ReplayOnboarding() {
	a.closeAllMenus()
	a.onboardingReplay = true
	a.onboardingDismissed = false
	a.st.Invalidate()
}

// renderOnboardingView is the clean extension hook for Wave 3B (`p2-onboarding-dev`).
func (a *App) renderOnboardingView(c *ui.Context) {
	finish := func() {
		a.onboardingReplay = false
		a.onboardingDismissed = true
		_ = a.st.UpdatePrefs(func(p *state.UIPrefs) {
			p.OnboardingCompleted = true
		})
		a.route = routeForTarget(a.st.History().Current())
		a.st.Invalidate()
	}

	ui.Column(c).Key("quiet-onboarding-root").
		Fill().
		Center().
		Background(design.ColorBackground()).
		Padding(24).
		Children(func() {
			card := design.Card(c, "onboarding-card", func(c *ui.Context) {
				ui.Column(c).FillWidth().Padding(28).Gap(16).Children(func() {
					ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
						design.Icon(c, "sparkles", 20, theme.Primary())
						ui.Text(c, "欢迎使用 Mote").
							Font(theme.UIFamily()).
							FontSize(20).
							FontWeight(600).
							TextColor(design.ColorForeground())
					})
					design.MutedLabel(c, "本地优先、纯净安静的个人知识库，内置原生块编辑器与无限白板画布。")
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Margin(8, 0, 0, 0).Children(func() {
						design.PrimaryButton("onboarding-start-btn").
							Label("开始使用").
							OnClick(finish).
							Render(c)
					})
				})
			})
			card.Width(440)
		})
}

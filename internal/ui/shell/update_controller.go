package shell

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/updater"
)

type updatePhase uint8

const (
	updatePhaseIdle updatePhase = iota
	updatePhaseChecking
	updatePhaseUpToDate
	updatePhaseAvailable
	updatePhaseDownloading
	updatePhaseReadyRestart
	updatePhaseDMGOpened
	updatePhaseError
)

type updateUIState struct {
	mu               sync.Mutex
	client           *updater.Client
	relaunchFn       func(targetPath string, flavor updater.InstallFlavor)
	openURLFn        func(url string)
	phase            updatePhase
	checkResult      *updater.CheckResult
	applyResult      *updater.ApplyResult
	downloadPct      int
	downloadCancel   context.CancelFunc
	downloadCanceled bool
	applyFailed      bool
	errMsg           string
	startupFired     bool
}

var (
	updateStateMu  sync.Mutex
	updateStateMap = make(map[*App]*updateUIState)
)

func (a *App) updateState() *updateUIState {
	updateStateMu.Lock()
	defer updateStateMu.Unlock()
	st, ok := updateStateMap[a]
	if !ok {
		st = &updateUIState{}
		updateStateMap[a] = st
	}
	return st
}

// ConfigureUpdater binds an updater.Client and optional relaunch handler to App.
func (a *App) ConfigureUpdater(client *updater.Client, relaunchFn func(targetPath string, flavor updater.InstallFlavor)) {
	u := a.updateState()
	u.mu.Lock()
	u.client = client
	if relaunchFn != nil {
		u.relaunchFn = relaunchFn
	}
	u.mu.Unlock()
}

// SetOnRelaunchUpdate registers the desktop shell callback invoked when the user
// clicks "Restart Mote" after an in-place update completes.
func (a *App) SetOnRelaunchUpdate(fn func(targetPath string, flavor updater.InstallFlavor)) {
	u := a.updateState()
	u.mu.Lock()
	u.relaunchFn = fn
	u.mu.Unlock()
}

// StartAutoUpdateCheck schedules one calm, cooldown-throttled startup check when
// desktop settings allow automatic update checks.
func (a *App) StartAutoUpdateCheck() {
	u := a.updateState()
	u.mu.Lock()
	if u.startupFired || u.client == nil {
		u.mu.Unlock()
		return
	}
	u.startupFired = true
	u.mu.Unlock()

	if !a.autoCheckUpdatesEnabled() {
		return
	}
	dataDir := a.st.DataDir()
	if !updater.ShouldAutoCheck(dataDir, time.Now(), updater.DefaultCheckInterval) {
		return
	}

	go func() {
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		<-timer.C
		if a.isClosed() {
			return
		}
		if !a.autoCheckUpdatesEnabled() {
			return
		}
		a.CheckForUpdates(false)
	}()
}

func (a *App) isClosed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

func (a *App) autoCheckUpdatesEnabled() bool {
	if s := a.st.Settings(); s != nil {
		return s.Get().AutoCheckUpdates
	}
	return true
}

func (a *App) setAutoCheckUpdates(enabled bool) {
	s := a.st.Settings()
	if s == nil {
		return
	}
	if _, err := s.Update(config.DesktopSettingsPatch{
		AutoCheckUpdates: &enabled,
	}); err != nil {
		a.ToastError("Failed to save update preference", err.Error())
		return
	}
	a.st.Invalidate()
}

func (a *App) ensureUpdaterClient() *updater.Client {
	u := a.updateState()
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.client == nil {
		u.client = updater.NewClient("0.1.0-dev", false)
	}
	return u.client
}

// CheckForUpdates queries GitHub Releases asynchronously and updates the Settings UI state.
// When manual is false (background startup check), network/offline errors stay calm.
func (a *App) CheckForUpdates(manual bool) {
	client := a.ensureUpdaterClient()
	u := a.updateState()
	u.mu.Lock()
	if u.phase == updatePhaseChecking || u.phase == updatePhaseDownloading {
		u.mu.Unlock()
		return
	}
	if manual {
		u.phase = updatePhaseChecking
		u.applyFailed = false
		u.errMsg = ""
	}
	u.mu.Unlock()
	if manual {
		a.st.Invalidate()
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		chk, err := client.Check(ctx, "")
		if a.isClosed() {
			return
		}
		if err != nil {
			u.mu.Lock()
			if manual {
				u.phase = updatePhaseError
				u.applyFailed = false
				u.errMsg = conciseUpdateError(err)
			}
			u.mu.Unlock()
			if manual {
				a.st.Invalidate()
			}
			return
		}

		_ = updater.SaveState(a.st.DataDir(), updater.State{
			LastCheckedUnix: time.Now().Unix(),
			LastLatestTag:   chk.LatestVersion,
		})

		u.mu.Lock()
		u.checkResult = chk
		u.errMsg = ""
		if chk.UpdateAvailable {
			u.phase = updatePhaseAvailable
		} else {
			u.phase = updatePhaseUpToDate
		}
		u.mu.Unlock()
		a.st.Invalidate()
	}()
}

// ApplyAvailableUpdate downloads, SHA-256 verifies, and installs the discovered release.
func (a *App) ApplyAvailableUpdate() {
	client := a.ensureUpdaterClient()
	u := a.updateState()
	u.mu.Lock()
	chk := u.checkResult
	if chk == nil || u.phase == updatePhaseDownloading {
		u.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	u.phase = updatePhaseDownloading
	u.downloadPct = 0
	u.downloadCancel = cancel
	u.downloadCanceled = false
	u.applyFailed = false
	u.errMsg = ""
	u.mu.Unlock()
	a.st.Invalidate()

	go func() {
		defer cancel()

		var lastInvalidate time.Time
		res, err := client.Apply(ctx, chk, func(dl, total int64) {
			if total <= 0 {
				return
			}
			pct := int((dl * 100) / total)
			if pct > 100 {
				pct = 100
			}
			now := time.Now()
			u.mu.Lock()
			if u.downloadCanceled || u.phase != updatePhaseDownloading {
				u.mu.Unlock()
				return
			}
			changed := pct != u.downloadPct
			u.downloadPct = pct
			u.mu.Unlock()
			if changed && (pct == 100 || now.Sub(lastInvalidate) >= 120*time.Millisecond) {
				lastInvalidate = now
				a.st.Invalidate()
			}
		})
		if a.isClosed() {
			return
		}
		if err != nil {
			u.mu.Lock()
			canceled := u.downloadCanceled || errors.Is(err, context.Canceled)
			u.downloadCancel = nil
			if canceled {
				if u.phase == updatePhaseDownloading {
					if u.checkResult != nil && u.checkResult.UpdateAvailable {
						u.phase = updatePhaseAvailable
					} else {
						u.phase = updatePhaseIdle
					}
					u.downloadPct = 0
					u.errMsg = ""
				}
				u.downloadCanceled = false
				u.mu.Unlock()
				a.st.Invalidate()
				return
			}
			concise := conciseUpdateError(err)
			u.phase = updatePhaseError
			u.applyFailed = true
			u.errMsg = concise
			u.mu.Unlock()
			a.ToastError("Update failed", concise)
			a.st.Invalidate()
			return
		}

		u.mu.Lock()
		if u.downloadCanceled {
			u.downloadCancel = nil
			u.downloadCanceled = false
			u.mu.Unlock()
			a.st.Invalidate()
			return
		}
		u.downloadCancel = nil
		u.applyFailed = false
		u.applyResult = res
		u.downloadPct = 100
		if res.Method == updater.ApplyMethodDMGOpened {
			u.phase = updatePhaseDMGOpened
		} else {
			u.phase = updatePhaseReadyRestart
		}
		u.mu.Unlock()

		if res.Method == updater.ApplyMethodDMGOpened {
			a.ToastSuccess("Opened " + res.NewVersion + " installer")
		} else {
			t := design.NewToast(design.ToastSuccess, "Mote "+res.NewVersion+" ready · Restart to finish").
				Action("Restart", a.RestartToApplyUpdate)
			a.toaster.Show(t)
		}
		a.st.Invalidate()
	}()
}

// CancelUpdateDownload aborts an in-progress update download and restores the prior available state.
func (a *App) CancelUpdateDownload() {
	u := a.updateState()
	u.mu.Lock()
	if u.phase != updatePhaseDownloading {
		u.mu.Unlock()
		return
	}
	u.downloadCanceled = true
	cancel := u.downloadCancel
	u.downloadCancel = nil
	u.downloadPct = 0
	u.errMsg = ""
	if u.checkResult != nil && u.checkResult.UpdateAvailable {
		u.phase = updatePhaseAvailable
	} else {
		u.phase = updatePhaseIdle
	}
	u.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.ToastInfo("Update download canceled")
	a.st.Invalidate()
}

// RestartToApplyUpdate flushes the active note and requests the desktop shell to
// relaunch the freshly installed Mote bundle/binary.
func (a *App) RestartToApplyUpdate() {
	u := a.updateState()
	u.mu.Lock()
	res := u.applyResult
	chk := u.checkResult
	relaunchFn := u.relaunchFn
	u.mu.Unlock()
	if res == nil {
		return
	}

	a.FlushAll()

	flavor := updater.FlavorBinary
	if chk != nil {
		flavor = chk.Flavor
	}
	if relaunchFn != nil {
		relaunchFn(res.TargetPath, flavor)
		return
	}
	if err := updater.Relaunch(res.TargetPath, flavor); err != nil {
		a.ToastError("Could not restart Mote", err.Error())
	}
}

func (a *App) openUpdateReleaseURL(rawURL string) {
	clean := strings.TrimSpace(rawURL)
	if clean == "" {
		return
	}
	u := a.updateState()
	u.mu.Lock()
	fn := u.openURLFn
	u.mu.Unlock()
	if fn != nil {
		fn(clean)
		return
	}
	go func() {
		defer func() { _ = recover() }()
		mygo.Shell.OpenExternal(clean)
	}()
}

// sidebarUpdateBadge returns a calm, concise badge label for the Sidebar Settings row
// when an update is available or ready to restart, or empty when idle/up-to-date.
func (a *App) sidebarUpdateBadge() string {
	u := a.updateState()
	u.mu.Lock()
	defer u.mu.Unlock()
	switch u.phase {
	case updatePhaseAvailable:
		if u.checkResult != nil && u.checkResult.LatestVersion != "" {
			return u.checkResult.LatestVersion
		}
		return "Update"
	case updatePhaseReadyRestart:
		return "Restart"
	default:
		return ""
	}
}

func conciseUpdateError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	runes := []rune(msg)
	if len(runes) > 120 {
		return string(runes[:117]) + "…"
	}
	return msg
}

func (a *App) renderSettingsUpdatesRow(c *ui.Context) {
	u := a.updateState()
	u.mu.Lock()
	client := u.client
	phase := u.phase
	chk := u.checkResult
	res := u.applyResult
	pct := u.downloadPct
	applyFailed := u.applyFailed
	errMsg := u.errMsg
	u.mu.Unlock()

	curVer := "v0.1.0-dev"
	if client != nil && strings.TrimSpace(client.CurrentVersion) != "" {
		curVer = updater.NormalizeVersion(client.CurrentVersion)
	}
	autoCheck := a.autoCheckUpdatesEnabled()

	statusText := "Mote " + curVer
	statusColor := design.ColorMutedForeground()
	releaseURL := ""
	switch phase {
	case updatePhaseChecking:
		statusText = "Mote " + curVer + " · Checking for updates…"
	case updatePhaseUpToDate:
		statusText = "Mote " + curVer + " · Up to date"
	case updatePhaseAvailable:
		ver := ""
		if chk != nil {
			ver = chk.LatestVersion
			if chk.Release != nil {
				releaseURL = chk.Release.HTMLURL
			}
		}
		statusText = fmt.Sprintf("Mote %s · %s available", curVer, ver)
		statusColor = design.ColorBrandAccent()
	case updatePhaseDownloading:
		ver := ""
		if chk != nil {
			ver = chk.LatestVersion
		}
		if pct > 0 && pct < 100 {
			statusText = fmt.Sprintf("Downloading %s · %d%%", ver, pct)
		} else if pct >= 100 {
			statusText = fmt.Sprintf("Verifying & installing %s…", ver)
		} else {
			statusText = fmt.Sprintf("Downloading %s…", ver)
		}
		statusColor = design.ColorBrandAccent()
	case updatePhaseReadyRestart:
		ver := ""
		if res != nil {
			ver = res.NewVersion
		}
		statusText = fmt.Sprintf("%s installed · Restart to apply", ver)
		statusColor = design.ColorSuccess()
	case updatePhaseDMGOpened:
		ver := ""
		if res != nil {
			ver = res.NewVersion
		}
		statusText = fmt.Sprintf("Opened %s installer", ver)
		statusColor = design.ColorSuccess()
	case updatePhaseError:
		statusText = errMsg
		if statusText == "" {
			statusText = "Could not check for updates"
		}
		statusColor = design.ColorDestructive()
	}

	ui.Row(c).Key("settings-row-updates").
		FillWidth().
		Padding(14, 20).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(16).
		Children(func() {
			ui.Column(c).Gap(4).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, "Updates").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(13.5).
					FontWeight(500).
					TextColor(design.ColorForeground())

				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					if phase == updatePhaseError {
						ui.Text(c, "Mote "+curVer).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(12).
							TextColor(design.ColorMutedForeground())
						ui.Text(c, "·").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(12).
							TextColor(design.ColorMutedForeground())
						ui.Text(c, statusText).
							Font(theme.UIFamily()).
							FontSize(12).
							TextColor(statusColor).
							Shrink(1)
					} else {
						ui.Text(c, statusText).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(12).
							TextColor(statusColor)
					}

					if releaseURL != "" {
						notesBtn := ui.ButtonBase(c.Key("settings-update-notes")).
							Label("Release notes").
							Padding(1, 5).
							Radius(5).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								a.openUpdateReleaseURL(releaseURL)
							})
						if notesBtn.Hovered() {
							notesBtn.Background(design.ColorWashHover())
						}
						notesBtn.Children(func() {
							ui.Text(c, "Release notes ↗").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(11.5).
								TextColor(design.ColorMutedForeground())
						})
					}
				})

				if phase == updatePhaseDownloading {
					clampedPct := min(max(pct, 0), 100)
					ui.Box(c).Key("settings-update-progress").
						FillWidth().
						MaxWidth(240).
						Height(4).
						Margin(3, 0, 0, 0).
						Radius(design.RadiusPill).
						Draw(func(p *ui.Painter, r ui.Rect) {
							p.Fill(r, design.Alpha(design.ColorForeground(), 0.12), r.H*0.5)
							fillW := r.W * float32(clampedPct) / 100
							if clampedPct == 0 {
								fillW = min(r.W*0.08, 16)
							}
							if fillW > 0 {
								p.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(fillW, r.H), H: r.H}, design.ColorBrandAccent(), r.H*0.5)
							}
						})
				}
			})

			ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.ButtonBase(c.Key("settings-update-autocheck")).
					Label("Auto-check").
					Role(ui.RoleSwitch).
					Checked(autoCheck).
					Row().
					Gap(7).
					AlignItems(ui.Center).
					Padding(2, 4).
					Radius(6).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						a.setAutoCheckUpdates(!autoCheck)
					}).
					Children(func() {
						ui.Text(c, "Auto-check").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorMutedForeground())
						design.Switch(c, "settings-update-auto-switch", autoCheck)
					})

				switch phase {
				case updatePhaseChecking:
					design.OutlineButton("settings-update-action").
						Size(design.ButtonSm).
						MinWidth(136).
						Label("Checking…").
						Disabled(true).
						Render(c)
				case updatePhaseDownloading:
					design.GhostButton("settings-update-cancel").
						Size(design.ButtonSm).
						Label("Cancel").
						OnClick(func() {
							a.CancelUpdateDownload()
						}).
						Render(c)
					design.PrimaryButton("settings-update-action").
						Size(design.ButtonSm).
						MinWidth(104).
						Label("Updating…").
						Disabled(true).
						Render(c)
				case updatePhaseError:
					if applyFailed && chk != nil && chk.UpdateAvailable {
						design.PrimaryButton("settings-update-action").
							Size(design.ButtonSm).
							MinWidth(136).
							Label("Retry update").
							OnClick(func() {
								a.ApplyAvailableUpdate()
							}).
							Render(c)
					} else {
						design.OutlineButton("settings-update-action").
							Size(design.ButtonSm).
							MinWidth(136).
							Label("Check for updates").
							OnClick(func() {
								a.CheckForUpdates(true)
							}).
							Render(c)
					}
				case updatePhaseAvailable:
					label := "Update now"
					if chk != nil && chk.LatestVersion != "" {
						label = "Update to " + chk.LatestVersion
					}
					design.PrimaryButton("settings-update-action").
						Size(design.ButtonSm).
						MinWidth(136).
						Label(label).
						OnClick(func() {
							a.ApplyAvailableUpdate()
						}).
						Render(c)
				case updatePhaseReadyRestart:
					design.PrimaryButton("settings-update-action").
						Size(design.ButtonSm).
						MinWidth(136).
						Label("Restart Mote").
						OnClick(func() {
							a.RestartToApplyUpdate()
						}).
						Render(c)
				default:
					design.OutlineButton("settings-update-action").
						Size(design.ButtonSm).
						MinWidth(136).
						Label("Check for updates").
						OnClick(func() {
							a.CheckForUpdates(true)
						}).
						Render(c)
				}
			})
		})
}

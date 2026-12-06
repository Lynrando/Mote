package shell

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/syncfolder"
	"github.com/Lynrando/Mote/internal/theme"
)

type syncAuthMode uint8

const (
	syncAuthNone syncAuthMode = iota
	syncAuthSetupNew
	syncAuthUnlockExisting
	syncAuthChangePass
)

// syncAuthForm encapsulates the shared inline E2EE passphrase/unlock/rotation state
// used by both Settings → Sync folder and Onboarding Step 1.
type syncAuthForm struct {
	mode           syncAuthMode
	pendingDir     string
	pendingToast   string
	passDraft      string
	confirmDraft   string
	focusInput     bool
	focusConfirm   bool
	showPass       bool
	showConfirm    bool
	errText        string
	rotateRecovery bool
}

func (f *syncAuthForm) Reset() {
	f.mode = syncAuthNone
	f.pendingDir = ""
	f.pendingToast = ""
	f.passDraft = ""
	f.confirmDraft = ""
	f.focusInput = false
	f.focusConfirm = false
	f.showPass = false
	f.showConfirm = false
	f.errText = ""
	f.rotateRecovery = false
}

func (f *syncAuthForm) OpenSetup(dir, toastTitle string) {
	f.Reset()
	f.mode = syncAuthSetupNew
	f.pendingDir = dir
	f.pendingToast = toastTitle
	f.focusInput = true
}

func (f *syncAuthForm) OpenUnlock(dir, toastTitle string) {
	f.Reset()
	f.mode = syncAuthUnlockExisting
	f.pendingDir = dir
	f.pendingToast = toastTitle
	f.focusInput = true
}

func (f *syncAuthForm) ToggleChangePass() {
	if f.mode == syncAuthChangePass {
		f.Reset()
		return
	}
	f.Reset()
	f.mode = syncAuthChangePass
	f.focusInput = true
}

func (f *syncAuthForm) Active() bool {
	return f.mode != syncAuthNone
}

func (f *syncAuthForm) ValidatePassphrasePair() (string, string, bool) {
	if len([]rune(f.passDraft)) < syncfolder.MinPassphraseLen {
		return "", fmt.Sprintf("Passphrase must be at least %d characters.", syncfolder.MinPassphraseLen), false
	}
	if f.passDraft != f.confirmDraft {
		return "", "Passphrases do not match.", false
	}
	return f.passDraft, "", true
}

func syncLockedColors() (bg, fg, dot ui.Color) {
	return design.SemanticTagColors("amber")
}

// syncSubpanelRadii enforces Mote's global Concentric Radius Law (UI_UX_SPEC §2.1):
// outer = SurfaceRadiusCard() (16pt Glass / 12pt Minimal), pad = 8pt -> inner = InnerRadius(outer, pad) (8pt / 4pt).
func syncSubpanelRadii() (outerR, pad, innerR float32) {
	outerR = design.SurfaceRadiusCard()
	pad = 8
	innerR = design.InnerRadius(outerR, pad)
	return outerR, pad, innerR
}

type syncSetupCallbacks struct {
	keyPrefix        string
	passPlaceholder  string
	targetDir        string
	passDraft        string
	confirmDraft     string
	errText          string
	autoFocus        bool
	autoFocusConfirm bool
	showPass         bool
	showConfirm      bool
	innerRadius      float32
	onPassChange     func(string)
	onConfirmChange  func(string)
	onTogglePass     func(bool)
	onToggleConfirm  func(bool)
	onPassSubmit     func()
	onSubmit         func()
	onCancel         func()
}

func renderSyncSetupBody(c *ui.Context, cfg syncSetupCallbacks) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		design.Icon(c, "lock", 13, design.ColorBrandAccent())
		ui.Text(c, "Set sync passphrase").
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(12.5).
			FontWeight(600).
			TextColor(design.ColorForeground())
		if cfg.targetDir != "" {
			ui.Text(c, compactOnboardingPath(cfg.targetDir)).
				SingleLine().
				Font(theme.MonoFamily()).
				FontSize(11).
				TextColor(design.ColorMutedForeground())
		}
	})

	passVal := cfg.passDraft
	confirmVal := cfg.confirmDraft
	showPass := cfg.showPass
	showConfirm := cfg.showConfirm
	passInvalid := cfg.errText != ""
	confirmInvalid := cfg.errText != "" && (strings.Contains(strings.ToLower(cfg.errText), "match") || confirmVal != "")
	passPh := cfg.passPlaceholder
	if passPh == "" {
		passPh = "New passphrase (8+ characters)"
	}

	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			opts := []design.FieldOption{
				design.WithFieldSize(design.FieldSm),
				design.WithFieldPassword(true),
				design.WithPasswordVisible(&showPass),
				design.WithOnPasswordToggle(cfg.onTogglePass),
				design.WithFieldInvalid(passInvalid),
				design.WithAutoFocus(cfg.autoFocus),
				design.WithOnChange(cfg.onPassChange),
			}
			if cfg.onPassSubmit != nil {
				opts = append(opts, design.WithOnSubmit(func(v string) {
					if v != "" {
						cfg.onPassSubmit()
					}
				}))
			}
			if cfg.innerRadius > 0 {
				opts = append(opts, design.WithFieldRadius(cfg.innerRadius))
			}
			design.TextField(c, cfg.keyPrefix+"-pass-input", &passVal, passPh, opts...)
		})
		ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			opts := []design.FieldOption{
				design.WithFieldSize(design.FieldSm),
				design.WithFieldPassword(true),
				design.WithPasswordVisible(&showConfirm),
				design.WithOnPasswordToggle(cfg.onToggleConfirm),
				design.WithFieldInvalid(confirmInvalid),
				design.WithAutoFocus(cfg.autoFocusConfirm),
				design.WithOnChange(cfg.onConfirmChange),
				design.WithOnSubmit(func(_ string) {
					if cfg.onSubmit != nil {
						cfg.onSubmit()
					}
				}),
			}
			if cfg.innerRadius > 0 {
				opts = append(opts, design.WithFieldRadius(cfg.innerRadius))
			}
			design.TextField(c, cfg.keyPrefix+"-pass-confirm", &confirmVal, "Confirm passphrase", opts...)
		})
	})

	if cfg.errText != "" {
		ui.Text(c, cfg.errText).
			Key(cfg.keyPrefix + "-auth-err").
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			TextColor(design.ColorDestructive())
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		enableBtn := design.PrimaryButton(cfg.keyPrefix + "-enable-btn").
			Size(design.ButtonSm).
			Label("Enable encrypted sync").
			OnClick(cfg.onSubmit)
		cancelBtn := design.GhostButton(cfg.keyPrefix + "-auth-cancel").
			Size(design.ButtonSm).
			Label("Cancel").
			OnClick(cfg.onCancel)
		if cfg.innerRadius > 0 {
			enableBtn.Radius(cfg.innerRadius)
			cancelBtn.Radius(cfg.innerRadius)
		}
		enableBtn.Render(c)
		cancelBtn.Render(c)
	})
}

type syncUnlockCallbacks struct {
	keyPrefix    string
	targetDir    string
	credDraft    string
	errText      string
	autoFocus    bool
	showCred     bool
	showCancel   bool
	innerRadius  float32
	onChange     func(string)
	onToggleCred func(bool)
	onSubmit     func()
	onCancel     func()
}

func renderSyncUnlockBody(c *ui.Context, cfg syncUnlockCallbacks) {
	_, amberFg, _ := syncLockedColors()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		design.Icon(c, "lock", 13, amberFg)
		ui.Text(c, "Unlock encrypted sync folder").
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(12.5).
			FontWeight(600).
			TextColor(design.ColorForeground())
		if cfg.targetDir != "" {
			ui.Text(c, compactOnboardingPath(cfg.targetDir)).
				SingleLine().
				Font(theme.MonoFamily()).
				FontSize(11).
				TextColor(design.ColorMutedForeground())
		}
	})

	credVal := cfg.credDraft
	showCred := cfg.showCred
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			opts := []design.FieldOption{
				design.WithFieldSize(design.FieldSm),
				design.WithFieldPassword(true),
				design.WithPasswordVisible(&showCred),
				design.WithOnPasswordToggle(cfg.onToggleCred),
				design.WithFieldInvalid(cfg.errText != ""),
				design.WithAutoFocus(cfg.autoFocus),
				design.WithOnChange(cfg.onChange),
				design.WithOnSubmit(func(_ string) {
					if cfg.onSubmit != nil {
						cfg.onSubmit()
					}
				}),
			}
			if cfg.innerRadius > 0 {
				opts = append(opts, design.WithFieldRadius(cfg.innerRadius))
			}
			design.TextField(c, cfg.keyPrefix+"-unlock-input", &credVal, "Passphrase or recovery key", opts...)
		})

		unlockBtn := design.PrimaryButton(cfg.keyPrefix + "-unlock-btn").
			Size(design.ButtonSm).
			Label("Unlock").
			OnClick(cfg.onSubmit)
		if cfg.innerRadius > 0 {
			unlockBtn.Radius(cfg.innerRadius)
		}
		unlockBtn.Render(c)

		if cfg.showCancel {
			cancelBtn := design.GhostButton(cfg.keyPrefix + "-auth-cancel").
				Size(design.ButtonSm).
				Label("Cancel").
				OnClick(cfg.onCancel)
			if cfg.innerRadius > 0 {
				cancelBtn.Radius(cfg.innerRadius)
			}
			cancelBtn.Render(c)
		}
	})

	if cfg.errText != "" {
		ui.Text(c, cfg.errText).
			Key(cfg.keyPrefix + "-auth-err").
			Font(theme.UIFamily()).
			FontSize(design.TextXS).
			TextColor(design.ColorDestructive())
	}
}

func (a *App) renderSyncRecoveryCard(c *ui.Context, keyPrefix, recKey string, standaloneCard bool) {
	outerR, pad, innerR := syncSubpanelRadii()
	bg := design.ColorSurfaceSubtle()
	if standaloneCard {
		bg = design.ColorCard()
	}
	ui.Column(c).Key(keyPrefix + "-recovery-card").
		FillWidth().
		Padding(pad, 12).
		Radius(outerR).
		Background(bg).
		Border(0.5, design.Alpha(design.ColorBrandAccent(), 0.45)).
		Gap(8).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				design.Icon(c, "lock", 13, design.ColorBrandAccent())
				ui.Text(c, "Save your recovery key").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(12.5).
					FontWeight(600).
					TextColor(design.ColorForeground())
			})

			ui.Text(c, "Store this key safely — it unlocks your encrypted sync folder if you ever forget your passphrase.").
				Font(theme.UIFamily()).
				FontSize(11.5).
				TextColor(design.ColorMutedForeground())

			ui.Row(c).Key(keyPrefix + "-recovery-code").
				FillWidth().
				Padding(8, 10).
				Radius(innerR).
				Background(design.ColorBackground()).
				Border(0.5, design.ColorBorder()).
				AlignItems(ui.Center).
				Children(func() {
					ui.Text(c, recKey).
						Font(theme.MonoFamily()).
						FontSize(11.5).
						FontWeight(500).
						TextColor(design.ColorForeground())
				})

			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				design.OutlineButton(keyPrefix + "-recovery-copy").
					Size(design.ButtonSm).
					Radius(innerR).
					Label("Copy").
					OnClick(func() {
						c.WriteClipboard(recKey)
						a.ToastSuccess("Recovery key copied")
					}).
					Render(c)

				design.OutlineButton(keyPrefix + "-recovery-save").
					Size(design.ButtonSm).
					Radius(innerR).
					Label("Save file…").
					OnClick(func() {
						a.saveRecoveryKeyFile(recKey)
					}).
					Render(c)

				design.PrimaryButton(keyPrefix + "-recovery-done").
					Size(design.ButtonSm).
					Radius(innerR).
					Label("I've saved it").
					OnClick(func() {
						if err := a.AcknowledgeSyncRecoveryKey(); err != nil {
							a.ToastError("Failed to dismiss recovery key", err.Error())
							return
						}
					}).
					Render(c)
			})
		})
}

func (a *App) saveRecoveryKeyFile(recKey string) {
	if strings.TrimSpace(recKey) == "" {
		return
	}
	defaultPath := "mote-sync-recovery-key.txt"
	if home, hErr := os.UserHomeDir(); hErr == nil && home != "" {
		defaultPath = filepath.Join(home, "mote-sync-recovery-key.txt")
	}

	st := a.syncCtrl()
	syncCtrlMu.Lock()
	customPicker := st.saveRecoveryFileFn
	syncCtrlMu.Unlock()

	writeKit := func(targetPath string) {
		body := "Mote Sync Recovery Key\n\n" + recKey + "\n\nKeep this file in a safe place. It unlocks your end-to-end encrypted Mote sync folder if you forget your passphrase.\n"
		if wErr := os.WriteFile(targetPath, []byte(body), 0o600); wErr != nil {
			a.ToastError("Failed to save recovery key", wErr.Error())
			return
		}
		a.ToastSuccess("Recovery key saved", compactOnboardingPath(targetPath))
	}

	if customPicker != nil {
		chosen, err := customPicker(defaultPath)
		if err != nil {
			a.ToastError("Failed to save recovery key", err.Error())
			return
		}
		if strings.TrimSpace(chosen) == "" {
			return
		}
		writeKit(chosen)
		return
	}

	go func() {
		var (
			chosen   string
			err      error
			panicHit bool
		)
		func() {
			defer func() {
				if recover() != nil {
					panicHit = true
				}
			}()
			chosen, err = mygo.Dialog.Save(mygo.SaveDialogOptions{
				Title:       "Save Mote Sync Recovery Key",
				DefaultPath: defaultPath,
				Filters:     []mygo.FileFilter{{Name: "Text File", Extensions: []string{"txt"}}},
			})
		}()
		if panicHit {
			a.ToastError("Failed to save recovery key", "Native save dialog is unavailable — use Copy instead.")
			return
		}
		if err != nil {
			a.ToastError("Failed to save recovery key", err.Error())
			return
		}
		if strings.TrimSpace(chosen) == "" {
			return // User cancelled the dialog.
		}
		writeKit(chosen)
	}()
}

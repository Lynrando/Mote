package shell

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

type vaultListEntry struct {
	Path         string
	Name         string
	LastOpenedAt int64
	IsCurrent    bool
	InRecents    bool
}

type vaultSwitcherState struct {
	open        bool
	query       string
	selectedIdx int
	focusInput  bool
	scroll      ui.ScrollState
	dirPicker   func() (string, error)
}

var (
	vaultSwitcherMu  sync.Mutex
	vaultSwitcherMap = make(map[*App]*vaultSwitcherState)
)

func (a *App) vaultUI() *vaultSwitcherState {
	vaultSwitcherMu.Lock()
	defer vaultSwitcherMu.Unlock()
	st, ok := vaultSwitcherMap[a]
	if !ok {
		st = &vaultSwitcherState{}
		vaultSwitcherMap[a] = st
	}
	return st
}

func cleanupVaultSwitcherState(a *App) {
	vaultSwitcherMu.Lock()
	delete(vaultSwitcherMap, a)
	vaultSwitcherMu.Unlock()
}

// SetVaultDirPicker overrides the native directory picker used by "Open Folder…" in
// the Multi-Vault Switcher (primarily for deterministic headless UI testing).
func (a *App) SetVaultDirPicker(fn func() (string, error)) {
	if a == nil {
		return
	}
	vs := a.vaultUI()
	vaultSwitcherMu.Lock()
	vs.dirPicker = fn
	vaultSwitcherMu.Unlock()
}

// OpenVaultSwitcher opens the Multi-Vault Switcher modal dialog.
func (a *App) OpenVaultSwitcher() {
	if a == nil {
		return
	}
	a.closeAllMenus()
	if a.searchOpen {
		a.searchOpen = false
	}
	vs := a.vaultUI()
	vaultSwitcherMu.Lock()
	vs.open = true
	vs.query = ""
	vs.selectedIdx = 0
	vs.focusInput = true
	vs.scroll = ui.ScrollState{}
	vaultSwitcherMu.Unlock()
	if a.st != nil {
		a.st.Invalidate()
	}
}

// CloseVaultSwitcher closes the Multi-Vault Switcher modal dialog if open.
func (a *App) CloseVaultSwitcher() bool {
	if a == nil {
		return false
	}
	vs := a.vaultUI()
	vaultSwitcherMu.Lock()
	wasOpen := vs.open
	vs.open = false
	vs.query = ""
	vs.focusInput = false
	vaultSwitcherMu.Unlock()
	if wasOpen && a.st != nil {
		a.st.Invalidate()
	}
	return wasOpen
}

// IsVaultSwitcherOpen reports whether the Multi-Vault Switcher modal is open.
func (a *App) IsVaultSwitcherOpen() bool {
	if a == nil {
		return false
	}
	vs := a.vaultUI()
	vaultSwitcherMu.Lock()
	open := vs.open
	vaultSwitcherMu.Unlock()
	return open
}

// CurrentVaultDisplayName returns the human-readable name of the active workspace vault.
func (a *App) CurrentVaultDisplayName() string {
	dir := a.ActiveOrProposedDataDir()
	name := config.VaultDisplayName(dir)
	if name == "" {
		return "Vault"
	}
	return name
}

func (a *App) collectVaultEntries() []vaultListEntry {
	var currentDir string
	if a != nil && !a.IsWorkspaceDeferred() {
		currentDir = config.NormalizeDataDirPath(a.ActiveOrProposedDataDir())
	}
	recents := config.ListRecentVaults()
	entries := make([]vaultListEntry, 0, len(recents)+2)

	if currentDir != "" {
		name := config.VaultDisplayName(currentDir)
		inRecents := false
		var openedAt int64
		for _, r := range recents {
			if config.SameDataDirPath(r.Path, currentDir) {
				if strings.TrimSpace(r.Name) != "" {
					name = strings.TrimSpace(r.Name)
				}
				inRecents = true
				openedAt = r.LastOpenedAt
				break
			}
		}
		entries = append(entries, vaultListEntry{
			Path:         currentDir,
			Name:         name,
			LastOpenedAt: openedAt,
			IsCurrent:    true,
			InRecents:    inRecents,
		})
	}

	for _, r := range recents {
		if currentDir != "" && config.SameDataDirPath(r.Path, currentDir) {
			continue
		}
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = config.VaultDisplayName(r.Path)
		}
		entries = append(entries, vaultListEntry{
			Path:         r.Path,
			Name:         name,
			LastOpenedAt: r.LastOpenedAt,
			IsCurrent:    false,
			InRecents:    true,
		})
	}

	return entries
}

// SwitchToVault live-switches the active workspace to targetDir, recording both the
// previous active vault and the newly opened vault in RecentVaults.
func (a *App) SwitchToVault(rawTargetDir string) (string, error) {
	if a == nil {
		return "", fmt.Errorf("app is nil")
	}
	targetDir := config.NormalizeDataDirPath(rawTargetDir)
	if targetDir == "" {
		err := fmt.Errorf("vault folder path cannot be empty")
		a.ToastError("Failed to switch vault", err.Error())
		return "", err
	}

	var prevDir string
	if !a.IsWorkspaceDeferred() {
		prevDir = config.NormalizeDataDirPath(a.ActiveOrProposedDataDir())
	}
	if prevDir != "" && config.SameDataDirPath(prevDir, targetDir) {
		a.CloseVaultSwitcher()
		return prevDir, nil
	}

	savedDir, err := a.switchWorkspaceLive(targetDir, WorkspaceSwitchOptions{
		MarkOnboardingCompleted: true,
	})
	if err != nil {
		a.ToastError("Failed to switch vault", err.Error())
		return "", err
	}
	if strings.TrimSpace(savedDir) == "" {
		savedDir = targetDir
	}

	if prevDir != "" && !config.SameDataDirPath(prevDir, savedDir) {
		_ = config.RecordRecentVault(prevDir)
	}
	_ = config.RecordRecentVault(savedDir)

	a.CloseVaultSwitcher()
	if a.st != nil {
		a.st.Invalidate()
	}
	a.ToastSuccess("Switched vault", config.VaultDisplayName(savedDir))
	return savedDir, nil
}

// RemoveRecentVaultEntry removes a vault path from the persisted RecentVaults list.
func (a *App) RemoveRecentVaultEntry(dir string) {
	if a == nil {
		return
	}
	if err := config.RemoveRecentVault(dir); err != nil {
		a.ToastError("Failed to remove recent vault", err.Error())
		return
	}
	if a.st != nil {
		a.st.Invalidate()
	}
}

// ChooseAndOpenVaultFolder prompts the user to select a vault folder and switches to it.
func (a *App) ChooseAndOpenVaultFolder() {
	if a == nil {
		return
	}
	vs := a.vaultUI()
	vaultSwitcherMu.Lock()
	picker := vs.dirPicker
	vaultSwitcherMu.Unlock()

	if picker != nil {
		chosen, err := picker()
		if err != nil {
			a.ToastError("Failed to select vault folder", err.Error())
			return
		}
		chosen = strings.TrimSpace(chosen)
		if chosen == "" {
			return
		}
		_, _ = a.SwitchToVault(chosen)
		return
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.ToastError("Failed to open folder dialog", fmt.Sprint(r))
			}
		}()
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:             "Open Mote Vault Folder",
			Directory:         true,
			Multiple:          false,
			CreateDirectories: true,
		})
		if err != nil {
			a.ToastError("Failed to open folder dialog", err.Error())
			return
		}
		if len(paths) == 0 {
			return
		}
		chosen := strings.TrimSpace(paths[0])
		if chosen == "" {
			return
		}
		wc := a.workspaceCoord()
		workspaceCoordMu.Lock()
		wc.pendingSwitch = true
		wc.pendingSwitchDir = chosen
		wc.pendingSwitchOpts = WorkspaceSwitchOptions{MarkOnboardingCompleted: true}
		wc.pendingSwitchToast = "Switched vault"
		wc.pendingRecordVault = true
		workspaceCoordMu.Unlock()
		if a.st != nil {
			a.st.Invalidate()
		}
	}()
}

func filterVaultEntries(entries []vaultListEntry, rawQuery string) []vaultListEntry {
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	if q == "" {
		return entries
	}
	out := make([]vaultListEntry, 0, len(entries))
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.Name), q) || strings.Contains(strings.ToLower(e.Path), q) {
			out = append(out, e)
		}
	}
	return out
}

func (a *App) renderVaultSwitcherDialog(c *ui.Context) {
	vs := a.vaultUI()
	vaultSwitcherMu.Lock()
	open := vs.open
	query := vs.query
	selIdx := vs.selectedIdx
	focusInput := vs.focusInput
	vs.focusInput = false
	vaultSwitcherMu.Unlock()

	if !open {
		return
	}

	closeDlg := func() {
		a.CloseVaultSwitcher()
	}

	allEntries := a.collectVaultEntries()
	filtered := filterVaultEntries(allEntries, query)
	if len(filtered) == 0 {
		selIdx = -1
	} else if selIdx < 0 || selIdx >= len(filtered) {
		// Prefer pre-selecting the first non-current vault when available so pressing Enter switches immediately.
		selIdx = 0
		for i, e := range filtered {
			if !e.IsCurrent {
				selIdx = i
				break
			}
		}
	}
	vaultSwitcherMu.Lock()
	vs.selectedIdx = selIdx
	vaultSwitcherMu.Unlock()

	scrollToSel := false
	stepSelection := func(delta int) {
		if len(filtered) == 0 {
			return
		}
		next := (selIdx + delta + len(filtered)) % len(filtered)
		selIdx = next
		scrollToSel = true
		vaultSwitcherMu.Lock()
		vs.selectedIdx = next
		vaultSwitcherMu.Unlock()
	}

	activateEntry := func(e vaultListEntry) {
		if e.IsCurrent {
			closeDlg()
			return
		}
		_, _ = a.SwitchToVault(e.Path)
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "vault-switcher-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("vault-switcher-dialog").
				Width(468).
				Title("Switch Vault").
				Description("Open an existing Mote vault folder or create a fresh workspace folder.").
				Closable(closeDlg).
				OnEscape(closeDlg).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						design.OutlineButton("vault-switcher-open-folder").
							Size(design.ButtonSm).
							Icon("folder-open").
							Label("Open Folder…").
							OnClick(func() {
								a.ChooseAndOpenVaultFolder()
							}).
							Render(c)
						design.GhostButton("vault-switcher-cancel").
							Size(design.ButtonSm).
							Label("Cancel").
							OnClick(closeDlg).
							Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					localQ := query
					submitted := false
					design.TextField(c, "vault-switcher-filter", &localQ, "Filter vaults…",
						design.WithFieldSize(design.FieldSm),
						design.WithLeadingIcon("search"),
						design.WithClearable(true),
						design.WithAutoFocus(focusInput),
						design.WithOnSubmit(func(liveQ string) {
							submitted = true
							nowFiltered := filterVaultEntries(allEntries, liveQ)
							if len(nowFiltered) > 0 {
								idx := selIdx
								if idx < 0 || idx >= len(nowFiltered) {
									idx = 0
								}
								activateEntry(nowFiltered[idx])
							}
						}),
					)
					if localQ != query {
						vaultSwitcherMu.Lock()
						vs.query = localQ
						vs.selectedIdx = 0
						vaultSwitcherMu.Unlock()
						filtered = filterVaultEntries(allEntries, localQ)
						if len(filtered) > 0 {
							selIdx = 0
						} else {
							selIdx = -1
						}
					}
					if submitted {
						return
					}

					if c.Shortcut(0, ui.KeyDown) {
						stepSelection(1)
					} else if c.Shortcut(0, ui.KeyUp) {
						stepSelection(-1)
					} else if c.Shortcut(0, ui.KeyEnter) && selIdx >= 0 && selIdx < len(filtered) {
						activateEntry(filtered[selIdx])
						return
					}

					sc := ui.Scroll(c).Key("vault-switcher-list-scroll").
						TrackScroll(&vs.scroll).
						FillWidth().
						MaxHeight(268)
					design.ApplyScrollbar(sc, 0)
					sc.Children(func() {
						if len(filtered) == 0 {
							ui.Column(c).FillWidth().Padding(18, 8).Center().Gap(6).Children(func() {
								design.Icon(c, "folder-open", 20, design.ColorMutedForeground())
								ui.Text(c, "No matching recent vaults").
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							})
							return
						}

						ui.Column(c).Key("vault-switcher-rows").FillWidth().Padding(4, 0).Gap(3).Children(func() {
							for i, entry := range filtered {
								idx := i
								e := entry
								isSel := idx == selIdx
								rowWrap := ui.Row(c).Key("vault-row-wrap-" + fmt.Sprintf("%d", idx)).
									FillWidth().
									MinHeight(46).
									Padding(6, 8, 6, 10).
									Radius(design.SurfaceRadiusControl()).
									AlignItems(ui.Center).
									Gap(8)
								rowHovered := rowWrap.Hovered()
								if isSel {
									rowWrap.Background(design.ColorWashActive())
									if scrollToSel {
										rowWrap.ScrollIntoView()
									}
								} else if rowHovered {
									rowWrap.Background(design.ColorWashHover())
								}

								rowWrap.Children(func() {
									mainBtn := ui.ButtonBase(c.Key("vault-row-open-" + fmt.Sprintf("%d", idx))).
										Label(e.Name).
										Grow(1).
										Shrink(1).
										MinWidth(0).
										Row().
										AlignItems(ui.Center).
										Justify(ui.Start).
										Gap(10).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											activateEntry(e)
										})
									mainBtn.Children(func() {
										iconCol := design.ColorMutedForeground()
										if e.IsCurrent {
											iconCol = design.ColorBrandAccent()
										}
										design.Icon(c, "folder-open", 16, iconCol)
										ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).AlignItems(ui.Start).Children(func() {
											ui.Row(c).Gap(6).AlignItems(ui.Center).FillWidth().Children(func() {
												ui.Text(c, e.Name).
													SingleLine().
													Shrink(1).
													MinWidth(0).
													Font(theme.UIFamily()).
													FontSize(design.TextSM).
													FontWeight(500).
													TextColor(design.ColorForeground())
												if e.IsCurrent {
													ui.Row(c).Key("vault-active-badge").
														Height(18).
														Padding(0, 7).
														Radius(design.RadiusPill).
														Background(design.ColorBrandAccentSoft()).
														AlignItems(ui.Center).
														Shrink(0).
														Children(func() {
															ui.Text(c, "Active").
																SingleLine().
																Font(theme.UIFamily()).
																FontSize(10.5).
																FontWeight(600).
																TextColor(design.ColorBrandAccent())
														})
												}
											})
											ui.Text(c, compactOnboardingPath(e.Path)).
												SingleLine().
												Shrink(1).
												MinWidth(0).
												Font(theme.MonoFamily()).
												FontSize(11).
												TextColor(design.ColorMutedForeground())
										})
									})

									// Fixed 24×24 trailing action slot guarantees 0pt hover reflow.
									ui.Box(c).Size(24, 24).Shrink(0).Center().Children(func() {
										if !e.IsCurrent && e.InRecents {
											rmBtn := ui.ButtonBase(c.Key("vault-row-rm-" + fmt.Sprintf("%d", idx))).
												Label("Remove recent vault " + e.Name).
												Tooltip("Remove from Recent Vaults").
												Size(24, 24).
												Radius(design.SurfaceRadiusControl()).
												Center().
												FocusRing(false).
												Cursor(ui.CursorPointer).
												OnClick(func() {
													a.RemoveRecentVaultEntry(e.Path)
												})
											rmHovered := rmBtn.Hovered()
											if rmHovered {
												rmBtn.Background(design.ColorWashHover())
											}
											iconFg := design.ColorMutedForeground()
											if !rowHovered && !isSel && !rmHovered {
												iconFg = design.Alpha(iconFg, 0.45)
											} else if rmHovered {
												iconFg = design.ColorForeground()
											}
											rmBtn.Children(func() {
												design.Icon(c, "x", 13, iconFg)
											})
										}
									})
								})
							}
						})
					})
				})
		})
	})
}

func compactSettingsVaultPath(raw string) string {
	comp := compactOnboardingPath(raw)
	if strings.HasPrefix(comp, "~/") || !strings.HasPrefix(comp, "…/") {
		return comp
	}
	base := filepath.Base(strings.TrimSpace(raw))
	if len([]rune(comp)) > 28 && base != "" && base != "." && base != "/" {
		return "…/" + base
	}
	return comp
}

// renderSettingsVaultsRow renders the "Recent Vaults" section inside Settings → Sync & Data.
func (a *App) renderSettingsVaultsRow(c *ui.Context) {
	entries := a.collectVaultEntries()

	ui.Column(c).Key("settings-row-vaults").
		FillWidth().
		Padding(14, 20).
		Gap(10).
		Children(func() {
			ui.Row(c).
				FillWidth().
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Gap(16).
				Children(func() {
					ui.Column(c).Gap(3).AlignItems(ui.Start).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Text(c, "Recent Vaults").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(13.5).
							FontWeight(500).
							TextColor(design.ColorForeground())
						ui.Text(c, "Switch between multiple local Mote workspace folders.").
							Font(theme.UIFamily()).
							FontSize(11.5).
							TextColor(design.ColorMutedForeground())
					})

					design.OutlineButton("settings-vaults-open-folder").
						Size(design.ButtonSm).
						Icon("folder-open").
						Label("Open Folder…").
						OnClick(func() {
							a.ChooseAndOpenVaultFolder()
						}).
						Render(c)
				})

			if len(entries) > 0 {
				ui.Column(c).Key("settings-recent-vaults-list").
					FillWidth().
					Gap(4).
					Children(func() {
						for i, entry := range entries {
							idx := i
							e := entry
							dispName := e.Name
							dispPath := compactSettingsVaultPath(e.Path)
							if strings.Contains(dispName, ".mote") || strings.HasSuffix(strings.ToLower(e.Path), ".mote") {
								dispName = "Default Vault"
								dispPath = "Default workspace"
							}
							row := ui.Row(c).Key(fmt.Sprintf("settings-vault-item-%d", idx)).
								FillWidth().
								MinHeight(40).
								Padding(6, 10).
								Radius(design.SurfaceRadiusControl()).
								Background(design.ColorSurfaceSubtle()).
								Border(0.5, design.ColorBorder()).
								AlignItems(ui.Center).
								Gap(10)
							row.Children(func() {
								iconCol := design.ColorMutedForeground()
								if e.IsCurrent {
									iconCol = design.ColorBrandAccent()
								}
								design.Icon(c, "folder-open", 14.5, iconCol)

								ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).AlignItems(ui.Start).Children(func() {
									ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, dispName).
											SingleLine().
											Shrink(1).
											MinWidth(0).
											Font(theme.UIFamily()).
											FontSize(12.5).
											FontWeight(500).
											TextColor(design.ColorForeground())
										if e.IsCurrent {
											ui.Row(c).Key("settings-vault-active-badge").
												Height(18).
												Padding(0, 7).
												Radius(design.RadiusPill).
												Background(design.ColorBrandAccentSoft()).
												AlignItems(ui.Center).
												Shrink(0).
												Children(func() {
													ui.Text(c, "Active").
														SingleLine().
														Font(theme.UIFamily()).
														FontSize(10.5).
														FontWeight(600).
														TextColor(design.ColorBrandAccent())
												})
										}
									})
									ui.Text(c, dispPath).
										SingleLine().
										Shrink(1).
										MinWidth(0).
										Font(theme.MonoFamily()).
										FontSize(11).
										TextColor(design.ColorMutedForeground())
								})

								if !e.IsCurrent {
									design.OutlineButton(fmt.Sprintf("settings-vault-switch-%d", idx)).
										Size(design.ButtonXs).
										Label("Switch").
										OnClick(func() {
											_, _ = a.SwitchToVault(e.Path)
										}).
										Render(c)
								}

								// Fixed 24×24 trailing remove slot (0pt hover reflow).
								ui.Box(c).Size(24, 24).Shrink(0).Center().Children(func() {
									if !e.IsCurrent && e.InRecents {
										rmBtn := ui.ButtonBase(c.Key(fmt.Sprintf("settings-vault-remove-%d", idx))).
											Label("Remove " + dispName + " from recent vaults").
											Tooltip("Remove from Recent Vaults").
											Size(24, 24).
											Radius(design.SurfaceRadiusControl()).
											Center().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												a.RemoveRecentVaultEntry(e.Path)
											})
										if rmBtn.Hovered() {
											rmBtn.Background(design.ColorWashHover())
										}
										rmBtn.Children(func() {
											design.Icon(c, "x", 13, design.ColorMutedForeground())
										})
									}
								})
							})
						}
					})
			}
		})
}

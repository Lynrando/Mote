package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func (a *App) renderViewOptionsPopover(
	c *ui.Context,
	db model.Database,
	views []model.View,
	activeView model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.viewMenuOpen || cs.viewMenuDBID != db.ID || cs.viewMenuBlockID != targetBlock {
		return
	}

	var vw model.View
	viewIdx := -1
	for i, v := range views {
		if v.ID == cs.viewMenuTargetView {
			vw = v
			viewIdx = i
			break
		}
	}
	if vw.ID == "" {
		if cs.viewMenuTargetView == activeView.ID {
			vw = activeView
		} else {
			cs.viewMenuOpen = false
			return
		}
	}

	commitViewName := func(fallbackDefault bool, closeAfter bool) {
		ops := a.st.NoteOps()
		if ops == nil {
			if closeAfter {
				cs.viewMenuOpen = false
			}
			return
		}
		desired := strings.TrimSpace(cs.viewMenuName)
		if desired == "" {
			if !fallbackDefault {
				return
			}
			desired = defaultViewTypeName(vw.ViewType)
			cs.viewMenuName = desired
		}
		if desired != cs.viewMenuLastSaved {
			if vw.ID == "default-table" || strings.HasPrefix(vw.ID, "embed-default-") {
				vw.Name = desired
				realV, ok := a.ensureRealView(db, vw)
				if ok {
					vw = realV
					cs.viewMenuLastSaved = desired
					_ = a.st.Refresh(context.Background())
				}
			} else {
				if _, err := ops.UpdateView(context.Background(), vw.ID, noteops.UpdateViewInput{
					Name: &desired,
				}); err != nil {
					a.ToastError("Failed to rename view", err.Error())
				} else {
					cs.viewMenuLastSaved = desired
					_ = a.st.Refresh(context.Background())
				}
			}
		}
		if closeAfter {
			cs.viewMenuOpen = false
		}
	}

	var groupableProps []model.PropertyDefinition
	for _, p := range props {
		if isSelectLikePropType(p.Type) {
			groupableProps = append(groupableProps, p)
		}
	}
	curGroupBy := parseViewGroupByPropID(vw)
	if curGroupBy == "" && len(groupableProps) > 0 {
		curGroupBy = groupableProps[0].ID
	}

	anchor := cs.viewMenuRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 280, Y: 108, W: 80, H: 28}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 248, 320, 480)
	embedBlockID := cs.viewMenuBlockID

	ui.Overlay(c, func() {
		design.NewPopover("col-view-menu-popover").
			Padded().
			Width(248).
			Fit(fitH).
			OnClickOutside(func() { commitViewName(true, true) }).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// 1. Inline View Name TextField (buffered draft; commits on Enter/blur/outside, Esc reverts cleanly)
					var vmIn ui.Element
					vmField := design.NewField("vm-name-field").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("vm-name-field:input"), &cs.viewMenuName).
								Label("View name").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("View name…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										cs.viewMenuName = cs.viewMenuLastSaved
										cs.viewMenuEscCanceled = true
										cs.viewMenuOpen = false
										k.SetText(cs.viewMenuLastSaved)
										a.st.Invalidate()
										return true
									}
									cs.viewMenuEscCanceled = false
									return false
								})
							in.Bind(&cs.viewMenuHandle)
							vmIn = in
							if cs.viewMenuFocus {
								cs.viewMenuEscCanceled = false
								design.FocusSelectAll(c, &cs.viewMenuHandle, in)
								cs.viewMenuFocus = false
							}
							if in.Submitted() {
								cs.viewMenuEscCanceled = false
								commitViewName(true, true)
							} else if in.FocusLeft() {
								canceled := cs.viewMenuEscCanceled
								cs.viewMenuEscCanceled = false
								if !canceled {
									commitViewName(true, false)
								}
							}
						})
					design.AttachFieldFocus(vmField, vmIn)

					// 2. Layout Switcher (Table, Board, Gallery, List)
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						ui.Text(c, "Layout").
							Font(theme.UIFamily()).
							FontSize(10.5).
							FontWeight(600).
							TextColor(design.ColorMutedForeground()).
							Padding(2, 4)

						for _, l := range collectionViewLayouts {
							lay := l
							selected := vw.ViewType == lay.Key || (vw.ViewType == "" && lay.Key == "table")
							rowBtn := ui.ButtonBase(c.Key("vm-layout-"+lay.Key)).
								Label("Layout: "+lay.Label).
								FillWidth().
								Height(28).
								Padding(0, 8).
								Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									commitViewName(false, false)
									a.switchCollectionViewLayout(db, vw, lay.Key)
								})
							if selected {
								rowBtn.Background(design.ColorWashActive())
							} else if rowBtn.Hovered() {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								icCol := design.ColorMutedForeground()
								if selected {
									icCol = design.ColorBrandAccent()
								}
								ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
									design.Icon(c, lay.Icon, 13.5, icCol)
									ui.Text(c, lay.Label).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										FontWeight(500).
										TextColor(design.ColorForeground()).
										SingleLine()
								})
								if selected {
									design.Icon(c, "check", 13, design.ColorBrandAccent())
								}
							})
						}
					})

					// 3. Inline Group by selector when ViewType == "board" and groupable properties exist
					if vw.ViewType == "board" && len(groupableProps) > 0 {
						design.Separator(c)
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							ui.Text(c, "Group by").
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(design.ColorMutedForeground()).
								Padding(2, 4)
							for _, gp := range groupableProps {
								prop := gp
								isGroup := curGroupBy == prop.ID
								gbRow := ui.ButtonBase(c.Key("vm-gb-"+prop.ID)).
									Label("Group by: "+prop.Name).
									FillWidth().
									Height(28).
									Padding(0, 8).
									Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										a.setViewGroupByProp(db, vw, prop.ID)
									})
								if isGroup {
									gbRow.Background(design.ColorWashActive())
								} else if gbRow.Hovered() {
									gbRow.Background(design.ColorWashHover())
								}
								gbRow.Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
										design.Icon(c, propTypeIcon(prop.Type), 13, design.ColorMutedForeground())
										ui.Text(c, prop.Name).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											TextColor(design.ColorForeground()).
											SingleLine().Shrink(1)
									})
									if isGroup {
										design.Icon(c, "check", 13, design.ColorBrandAccent())
									}
								})
							}
						})
					}

					// 4. Duplicate, Move left/right, Delete view
					design.Separator(c)
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						renderActionRow := func(key, iconName, label string, disabled, destructive bool, onClick func()) {
							btn := ui.ButtonBase(c.Key(key)).
								Label(label).
								FillWidth().
								Height(28).
								Padding(0, 8).
								Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
								Row().Gap(8).Justify(ui.Start).AlignItems(ui.Center).
								FocusRing(false)
							if disabled {
								btn.Disabled(true).DimDisabled(false).Opacity(0.45)
							} else {
								btn.Cursor(ui.CursorPointer).OnClick(onClick)
								if btn.Hovered() {
									if destructive {
										btn.Background(design.ColorDestructiveSoft())
									} else {
										btn.Background(design.ColorWashHover())
									}
								}
							}
							fg := design.ColorForeground()
							ic := design.ColorMutedForeground()
							if destructive && !disabled {
								fg = design.ColorDestructive()
								ic = design.ColorDestructive()
							}
							btn.Children(func() {
								design.Icon(c, iconName, 13.5, ic)
								ui.Text(c, label).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(400).
									TextColor(fg).
									SingleLine()
							})
						}

						renderActionRow("vm-duplicate", "copy", "Duplicate view", false, false, func() {
							commitViewName(false, false)
							a.duplicateCollectionView(db, vw, embedBlockID)
						})
						renderActionRow("vm-move-left", "arrow-left", "Move left", viewIdx <= 0, false, func() {
							commitViewName(false, false)
							a.moveCollectionView(views, viewIdx, -1)
						})
						renderActionRow("vm-move-right", "arrow-right", "Move right", viewIdx < 0 || viewIdx >= len(views)-1, false, func() {
							commitViewName(false, false)
							a.moveCollectionView(views, viewIdx, 1)
						})
						renderActionRow("vm-delete", "trash-2", "Delete view", len(views) <= 1 || viewIdx < 0, true, func() {
							a.deleteCollectionView(db.ID, vw.ID)
						})
					})
				})
				if c.Shortcut(0, ui.KeyEscape) {
					cs.viewMenuName = cs.viewMenuLastSaved
					cs.viewMenuOpen = false
					a.st.Invalidate()
				}
			}).
			Modal().
			Absolute().Left(left).Top(top)
	})
}

func renderMiniLayoutGlyph(c *ui.Context, layoutKey string, active bool) {
	bar := design.ColorMutedForeground()
	soft := design.ColorBorder()
	if active {
		bar = design.ColorBrandAccent()
		soft = design.Alpha(design.ColorBrandAccent(), 0.35)
	}
	frame := ui.Box(c).Size(36, 22).Radius(4).Padding(3).
		Background(design.ColorSurfaceSubtle()).
		Border(0.5, soft).Shrink(0)
	frame.Children(func() {
		switch layoutKey {
		case "board":
			ui.Row(c).Fill().Gap(2).AlignItems(ui.Start).Children(func() {
				ui.Box(c).Grow(1).Basis(0).Height(14).Radius(2).Background(soft)
				ui.Box(c).Grow(1).Basis(0).Height(10).Radius(2).Background(bar)
				ui.Box(c).Grow(1).Basis(0).Height(12).Radius(2).Background(soft)
			})
		case "gallery":
			ui.Column(c).Fill().Gap(2).Children(func() {
				ui.Row(c).FillWidth().Grow(1).Gap(2).Children(func() {
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(2).Background(bar)
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(2).Background(soft)
				})
				ui.Row(c).FillWidth().Grow(1).Gap(2).Children(func() {
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(2).Background(soft)
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(2).Background(soft)
				})
			})
		case "list":
			ui.Column(c).Fill().Gap(2.5).Justify(ui.Center).Children(func() {
				for i := 0; i < 3; i++ {
					col := soft
					if i == 0 {
						col = bar
					}
					ui.Row(c).FillWidth().Gap(2).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(2.5, 2.5).Radius(1.5).Background(bar)
						ui.Box(c).Grow(1).Height(2).Radius(1).Background(col)
					})
				}
			})
		case "calendar":
			ui.Column(c).Fill().Gap(1.5).Children(func() {
				ui.Box(c).FillWidth().Height(3).Radius(1).Background(bar)
				for r := 0; r < 2; r++ {
					ui.Row(c).FillWidth().Grow(1).Gap(1.5).Children(func() {
						for col := 0; col < 4; col++ {
							bg := soft
							if r == 0 && col == 2 {
								bg = bar
							}
							ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(1).Background(bg)
						}
					})
				}
			})
		default: // table
			ui.Column(c).Fill().Gap(2).Children(func() {
				ui.Box(c).FillWidth().Height(3).Radius(1).Background(bar)
				ui.Row(c).FillWidth().Height(2.5).Gap(1.5).Children(func() {
					ui.Box(c).Grow(2).Basis(0).FillHeight().Radius(1).Background(soft)
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(1).Background(soft)
				})
				ui.Row(c).FillWidth().Height(2.5).Gap(1.5).Children(func() {
					ui.Box(c).Grow(2).Basis(0).FillHeight().Radius(1).Background(soft)
					ui.Box(c).Grow(1).Basis(0).FillHeight().Radius(1).Background(soft)
				})
			})
		}
	})
}

func (a *App) renderAddViewPopover(c *ui.Context, db model.Database, targetBlock string) {
	cs := a.colState()
	if !cs.addViewOpen || cs.addViewTargetDB != db.ID || cs.addViewTargetBlock != targetBlock {
		return
	}
	selectedLayout := cs.addViewLayout
	selectedIdx := 0
	foundLayout := false
	for i, l := range collectionViewLayouts {
		if l.Key == selectedLayout {
			selectedIdx = i
			foundLayout = true
			break
		}
	}
	if !foundLayout {
		selectedLayout = collectionViewLayouts[0].Key
		cs.addViewLayout = selectedLayout
		selectedIdx = 0
	}
	stepLayout := func(delta int) {
		n := len(collectionViewLayouts)
		next := (selectedIdx + delta + n) % n
		cs.addViewLayout = collectionViewLayouts[next].Key
		a.st.Invalidate()
	}
	closeAdd := func() {
		cs.addViewOpen = false
		cs.addViewTargetBlock = ""
		cs.addViewName = ""
		cs.addViewLayout = ""
		cs.addViewFocus = false
		a.st.Invalidate()
	}

	left, top, fitH, _ := placePopover(c, cs.addViewRect, design.AlignStart, 268, 262, 340)
	ui.Overlay(c, func() {
		design.NewPopover("col-add-view-popover").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(closeAdd).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "New view").
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					var addViewIn ui.Element
					addViewField := design.NewField("add-view-name").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("add-view-name:input"), &cs.addViewName).
								Label("View name (optional)…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("View name (optional)…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									switch k.Key {
									case ui.KeyDown:
										stepLayout(1)
										return true
									case ui.KeyUp:
										stepLayout(-1)
										return true
									case ui.KeyEscape:
										closeAdd()
										return true
									}
									return false
								}).
								OnSubmit(func() {
									a.addCollectionView(db.ID, cs.addViewLayout, cs.addViewName, targetBlock)
								})
							addViewIn = in
							if cs.addViewFocus {
								in.Focus()
								cs.addViewFocus = false
							}
						})
					design.AttachFieldFocus(addViewField, addViewIn)

					// Compact 2-column visual miniature layout cards (click selects & creates; ↑/↓ + Enter picks highlighted card)
					cardR := design.InnerRadius(design.SurfaceRadiusPopover(), 8)
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						for rowStart := 0; rowStart < len(collectionViewLayouts); rowStart += 2 {
							ui.Row(c).FillWidth().Gap(5).Children(func() {
								for col := 0; col < 2; col++ {
									idx := rowStart + col
									if idx >= len(collectionViewLayouts) {
										ui.Box(c).Grow(1).Shrink(1).Basis(0)
										continue
									}
									lay := collectionViewLayouts[idx]
									isSelected := lay.Key == cs.addViewLayout
									btn := ui.ButtonBase(c.Key("add-v-"+lay.Key)).
										Label(lay.Label+" view").
										Grow(1).Shrink(1).Basis(0).MinWidth(0).
										Padding(6, 7).
										Radius(cardR).
										Row().Gap(7).Justify(ui.Start).AlignItems(ui.Center).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											cs.addViewLayout = lay.Key
											a.addCollectionView(db.ID, lay.Key, cs.addViewName, targetBlock)
										})
									if btn.Hovered() && !isSelected {
										btn.Background(design.ColorWashHover()).Border(0.75, design.ColorBorder())
									} else if isSelected {
										btn.Background(design.ColorBrandAccentSoft()).Border(1, design.ColorBrandAccent())
									} else {
										btn.Border(0.75, design.ColorSurfaceRim())
									}
									btn.Children(func() {
										renderMiniLayoutGlyph(c, lay.Key, isSelected)
										fg := design.ColorForeground()
										if isSelected {
											fg = design.ColorBrandAccent()
										}
										ui.Text(c, lay.Label).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FontWeight(500).
											TextColor(fg).
											SingleLine().Shrink(1)
									})
								}
							})
						}
					})
				})
				if c.Shortcut(0, ui.KeyEscape) {
					closeAdd()
				}
			}).
			Modal().
			Absolute().Left(left).Top(top)
	})
}

// --- Per-View Properties Column Toggles Popover ("Shown in view") ---

func (a *App) renderCollectionPropsPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.propsMenuOpen || cs.propsTargetBlock != targetBlock {
		return
	}
	orderedProps := orderCollectionPropsForView(activeView, props)
	_, hiddenSet, showTags, showEdited, showCreated := parseViewVisibleState(activeView, sysProps, props)
	left, top, fitH, _ := placePopover(c, cs.propsMenuRect, design.AlignEnd, 268, 320, 440)

	ui.Overlay(c, func() {
		design.NewPopover("col-props-popover").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(func() {
				cs.propsMenuOpen = false
				cs.propsTargetBlock = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Row(c).FillWidth().Padding(2, 6, 4, 6).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						ui.Text(c, "Shown in view").
							Font(theme.UIFamily()).
							FontSize(11).
							FontWeight(600).
							TextColor(design.ColorMutedForeground())
					})

					renderToggleRow := func(key, label, icon string, shown bool, propKey string, customProp *model.PropertyDefinition, reorderIdx int, totalCustom int) {
						rowWrap := ui.Row(c).Key(key + "-wrap").
							FillWidth().
							Height(30).
							AlignItems(ui.Center).
							Gap(2)
						rowHovered := rowWrap.Hovered()
						rowWrap.Children(func() {
							rowBtn := ui.ButtonBase(c.Key(key)).
								Label("Toggle in view: "+label).
								Grow(1).Shrink(1).MinWidth(0).
								Height(30).
								Padding(0, 8).
								Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									a.toggleViewPropertyVisibility(db, activeView, sysProps, props, propKey)
								})
							if rowBtn.Hovered() {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
									design.Icon(c, icon, 13, design.ColorMutedForeground())
									ui.Text(c, label).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorForeground()).
										SingleLine().
										Shrink(1)
								})
								if shown {
									design.Icon(c, "eye", 13.5, design.ColorBrandAccent())
								} else {
									design.Icon(c, "eye-off", 13.5, design.ColorMutedForeground())
								}
							})
							if customProp != nil {
								cp := *customProp
								editSlot := ui.Box(c).Key("pm-edit-slot-"+cp.ID).Size(22, 22).Center().Shrink(0)
								var editHot bool
								editSlot.Children(func() {
									eb := design.GhostButton("pm-edit-" + cp.ID).
										Size(design.ButtonXs).
										Width(22).Height(22).PaddingX(0).
										Icon("pencil").
										Tooltip("Edit property").
										OnClick(func() {
											anchor := rowWrap.Bounds()
											if anchor.W <= 0 {
												anchor = cs.propsMenuRect
											}
											cs.propsMenuOpen = false
											cs.propsTargetBlock = ""
											a.openEditPropertyPopover(db.ID, cp, anchor)
										}).
										Render(c).
										Label("Edit property: " + cp.Name)
									editHot = eb.Hovered() || eb.Focused()
								})
								editOp := float32(0)
								if rowHovered || editHot {
									editOp = 1
								}
								design.AnimateOpacity(c, editSlot, editOp)
							}
							if reorderIdx >= 0 && totalCustom > 1 {
								design.GhostButton("pm-up-" + propKey).
									Size(design.ButtonXs).
									Width(22).Height(22).PaddingX(0).
									Icon("chevron-up").
									Tooltip("Move up").
									Disabled(reorderIdx == 0).
									OnClick(func() {
										a.moveViewPropertyOrder(db, activeView, sysProps, props, propKey, -1)
									}).
									Render(c).
									Label("Move " + label + " up")
								design.GhostButton("pm-dn-" + propKey).
									Size(design.ButtonXs).
									Width(22).Height(22).PaddingX(0).
									Icon("chevron-down").
									Tooltip("Move down").
									Disabled(reorderIdx >= totalCustom-1).
									OnClick(func() {
										a.moveViewPropertyOrder(db, activeView, sysProps, props, propKey, 1)
									}).
									Render(c).
									Label("Move " + label + " down")
							}
						})
					}

					for idx, p := range orderedProps {
						prop := p
						renderToggleRow("pm-vis-"+prop.ID, prop.Name, propTypeIcon(prop.Type), !hiddenSet[prop.ID], prop.ID, &prop, idx, len(orderedProps))
					}

					if len(orderedProps) > 0 {
						design.Separator(c)
					}
					sysTagsLbl := "Tags"
					for _, p := range orderedProps {
						if strings.EqualFold(strings.TrimSpace(p.Name), "Tags") {
							sysTagsLbl = "Tags (global)"
							break
						}
					}
					renderToggleRow("pm-vis-tags", sysTagsLbl, "hash", showTags, viewSysPropTags, nil, -1, 0)
					renderToggleRow("pm-vis-edited", "Last edited", "history", showEdited, viewSysPropEdited, nil, -1, 0)
					if activeView.ViewType != "board" && activeView.ViewType != "gallery" {
						renderToggleRow("pm-vis-created", "Created", "clock", showCreated, viewSysPropCreated, nil, -1, 0)
					}

					design.Separator(c)
					design.GhostButton("pm-new-prop").
						Size(design.ButtonXs).
						Height(30).
						PaddingX(8).
						Gap(8).
						Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
						JustifyStart().
						Icon("plus").
						Label("New property").
						OnClick(func() {
							anchor := cs.propsMenuRect
							cs.propsMenuOpen = false
							cs.propsTargetBlock = ""
							a.openNewPropertyPopover(db.ID, anchor)
						}).
						Render(c).
						FillWidth()
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Inline Anchored Property Popover (Replaces heavy centered modal!) ---

func (a *App) openNewPropertyPopover(dbID string, anchor ui.Rect) {
	cs := a.colState()
	a.closeCollectionPopovers()
	cs.propEditorOpen = true
	cs.propEditorRect = anchor
	cs.propEditorDBID = dbID
	cs.propEditorPropID = ""
	cs.propEditorName = ""
	cs.propEditorType = "text"
	cs.propEditorOrigType = "text"
	cs.propEditorTypeExpanded = true
	cs.propEditorVisibility = model.PropVisibilityAlwaysShow
	cs.propEditorOpts = nil
	cs.propEditorNewOpt = ""
	cs.propEditorFocus = true
	a.st.Invalidate()
}

func (a *App) openEditPropertyPopover(dbID string, prop model.PropertyDefinition, anchor ui.Rect) {
	cs := a.colState()
	a.closeCollectionPopovers()
	cs.propEditorOpen = true
	cs.propEditorRect = anchor
	cs.propEditorDBID = dbID
	cs.propEditorPropID = prop.ID
	cs.propEditorName = prop.Name
	cs.propEditorType = prop.Type
	cs.propEditorOrigType = prop.Type
	cs.propEditorTypeExpanded = false
	cs.propEditorVisibility = parsePropertyRecordVisibility(prop.ConfigJSON)
	cs.propEditorOpts = parsePropertyOptionsOrdered(prop.ConfigJSON)
	cs.propEditorNewOpt = ""
	cs.propEditorFocus = true
	a.st.Invalidate()
}

func (a *App) renderPropertyEditorPopover(c *ui.Context, db model.Database, targetBlock string) {
	cs := a.colState()
	if !cs.propEditorOpen || cs.propEditorDBID != db.ID || cs.propEditorBlockID != targetBlock {
		return
	}
	isEdit := cs.propEditorPropID != ""
	title := "New property"
	if isEdit {
		title = "Edit property"
	}
	closePop := func() {
		cs.propEditorOpen = false
		cs.propOptEditID = ""
		cs.propOptEditText = ""
		cs.propOptEditFocus = false
		cs.propColorPickerOptID = ""
	}
	commitInlineOptEdit := func() bool {
		if cs.propOptEditID == "" {
			return true
		}
		trimmed := strings.TrimSpace(cs.propOptEditText)
		if trimmed != "" {
			for i := range cs.propEditorOpts {
				if cs.propEditorOpts[i].ID != cs.propOptEditID && strings.EqualFold(strings.TrimSpace(cs.propEditorOpts[i].Label), trimmed) {
					a.ToastError("Duplicate option", fmt.Sprintf("%q already exists", trimmed))
					cs.propOptEditID = ""
					cs.propOptEditText = ""
					cs.propOptEditFocus = false
					return false
				}
			}
			for i := range cs.propEditorOpts {
				if cs.propEditorOpts[i].ID == cs.propOptEditID {
					cs.propEditorOpts[i].Label = trimmed
					break
				}
			}
		}
		cs.propOptEditID = ""
		cs.propOptEditText = ""
		cs.propOptEditFocus = false
		return true
	}
	addDraftOpt := func() bool {
		lbl := strings.TrimSpace(cs.propEditorNewOpt)
		if lbl == "" {
			return true
		}
		for _, ex := range cs.propEditorOpts {
			if strings.EqualFold(strings.TrimSpace(ex.Label), lbl) {
				a.ToastError("Duplicate option", fmt.Sprintf("%q already exists", lbl))
				return false
			}
		}
		col := collectionSemanticPalette[len(cs.propEditorOpts)%len(collectionSemanticPalette)]
		grp := ""
		if cs.propEditorType == "status" {
			grp = inferStatusGroup(lbl)
		}
		cs.propEditorOpts = append(cs.propEditorOpts, collectionPropDraftOption{
			ID:    newOptionID(),
			Label: lbl,
			Color: col,
			Group: grp,
		})
		cs.propEditorNewOpt = ""
		a.st.Invalidate()
		return true
	}
	save := func() {
		if !commitInlineOptEdit() {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			closePop()
			return
		}
		name := strings.TrimSpace(cs.propEditorName)
		if name == "" {
			name = propTypeLabel(cs.propEditorType)
		}
		hasOptions := isOptionBasedPropType(cs.propEditorType)
		// Auto-commit pending option draft if user typed one before hitting Save.
		if hasOptions && strings.TrimSpace(cs.propEditorNewOpt) != "" {
			if !addDraftOpt() {
				return
			}
		}
		if cs.propEditorType == "status" && len(cs.propEditorOpts) == 0 {
			cs.propEditorOpts = defaultStatusDraftOptions()
		}
		cfgJSON := encodePropertyConfig(cs.propEditorOpts, cs.propEditorVisibility, hasOptions)
		if isEdit {
			snap := a.st.Snapshot()
			var origProp model.PropertyDefinition
			hasOrigProp := false
			for _, p := range snap.Properties {
				if p.ID == cs.propEditorPropID && p.DeletedAt == nil {
					origProp = p
					hasOrigProp = true
					break
				}
			}
			t := cs.propEditorType
			_, err := ops.UpdateProperty(context.Background(), cs.propEditorPropID, noteops.UpdatePropertyInput{
				Name:       &name,
				Type:       &t,
				ConfigJSON: &cfgJSON,
			})
			if err != nil {
				a.ToastError("Failed to update property", err.Error())
				return
			}
			// Prune orphaned option IDs if options were removed while editing an option-based property.
			if hasOrigProp && isOptionBasedPropType(origProp.Type) && isOptionBasedPropType(t) {
				kept := make(map[string]bool, len(cs.propEditorOpts))
				for _, o := range cs.propEditorOpts {
					kept[o.ID] = true
				}
				origOpts := parsePropertyOptionsOrdered(origProp.ConfigJSON)
				removedIDs := make(map[string]bool)
				for _, o := range origOpts {
					if !kept[o.ID] {
						removedIDs[o.ID] = true
						removedIDs[o.Label] = true
					}
				}
				if len(removedIDs) > 0 {
					ctx := context.Background()
					for _, pv := range snap.PropertyValues {
						if pv.DeletedAt != nil || pv.PropertyID != origProp.ID {
							continue
						}
						if t == "multi_select" {
							ids := decodeMultiSelectIDs(pv.ValueJSON)
							filtered := make([]string, 0, len(ids))
							changed := false
							for _, id := range ids {
								if removedIDs[id] {
									changed = true
									continue
								}
								filtered = append(filtered, id)
							}
							if changed {
								vj := encodeMultiSelectJSON(filtered)
								_, _ = ops.SetNotePropertyValue(ctx, pv.NoteID, origProp.ID, noteops.SetPropertyValueInput{
									ValueType: "multi_select",
									ValueJSON: &vj,
								})
							}
						} else {
							val, _ := decodeCellRawValue(origProp.Type, pv.ValueJSON)
							if val != "" && removedIDs[val] {
								emptyVJ := encodeCellValueJSON(t, "", false)
								_, _ = ops.SetNotePropertyValue(ctx, pv.NoteID, origProp.ID, noteops.SetPropertyValueInput{
									ValueType: t,
									ValueJSON: &emptyVJ,
								})
							}
						}
					}
				}
			}
		} else {
			dbIDCopy := db.ID
			_, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
				DatabaseID: &dbIDCopy,
				Name:       name,
				Type:       cs.propEditorType,
				ConfigJSON: cfgJSON,
			})
			if err != nil {
				a.ToastError("Failed to create property", err.Error())
				return
			}
		}
		closePop()
		_ = a.st.Refresh(context.Background())
	}

	anchor := cs.propEditorRect
	if anchor.W <= 0 {
		winW, _ := c.Size()
		if winW <= 0 {
			winW = 1024
		}
		anchor = ui.Rect{X: winW - 64, Y: 132, W: 28, H: 28}
	}
	showTypeGrid := !isEdit || cs.propEditorTypeExpanded
	estH := float32(340)
	if !showTypeGrid {
		estH = 210
	}
	if isOptionBasedPropType(cs.propEditorType) {
		if showTypeGrid {
			estH = 500
		} else {
			estH = 350
		}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 324, estH, 660)

	ui.Overlay(c, func() {
		design.NewPopover("col-prop-editor-popover").
			Padded().
			Width(324).
			Fit(fitH).
			OnClickOutside(func() {
				if cs.propColorPickerOptID != "" {
					return
				}
				if isEdit || strings.TrimSpace(cs.propEditorName) != "" {
					save()
				} else {
					closePop()
				}
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					// 1. Header label ("New property" or "Edit property")
					ui.Text(c, title).
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					// 2. Auto-focused Property Name TextField (submits on Enter, cancels on Esc!)
					var peIn ui.Element
					peField := design.NewField("pe-name-field").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("pe-name-field:input"), &cs.propEditorName).
								Label("Property name…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Property name…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnSubmit(func() { save() })
							in.Bind(&cs.propEditorHandle)
							peIn = in
							if cs.propEditorFocus {
								design.FocusSelectAll(c, &cs.propEditorHandle, in)
								cs.propEditorFocus = false
							}
							if in.Shortcut(0, ui.KeyEscape) {
								closePop()
							}
						})
					design.AttachFieldFocus(peField, peIn)

					// 3. Property Type selector: expanded 2-col grid on new property; compact toggle when editing!
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						ui.Text(c, "Type").
							Font(theme.UIFamily()).
							FontSize(10.5).
							FontWeight(500).
							TextColor(design.ColorMutedForeground())
						if isEdit {
							curChev := "chevron-down"
							if cs.propEditorTypeExpanded {
								curChev = "chevron-up"
							}
							tBtn := ui.ButtonBase(c.Key("pe-type-toggle")).
								Label("Property type: "+propTypeLabel(cs.propEditorType)).
								Tooltip("Change property type").
								FillWidth().
								Height(28).
								Padding(0, 8).
								Radius(design.SurfaceRadiusControl()).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									cs.propEditorTypeExpanded = !cs.propEditorTypeExpanded
									a.st.Invalidate()
								})
							design.ApplyFieldSurface(tBtn, tBtn.Hovered(), cs.propEditorTypeExpanded, false)
							tBtn.Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
									design.Icon(c, propTypeIcon(cs.propEditorType), 13, design.ColorBrandAccent())
									ui.Text(c, propTypeLabel(cs.propEditorType)).
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										FontWeight(500).
										TextColor(design.ColorForeground()).
										SingleLine().
										Shrink(1)
								})
								design.Icon(c, curChev, 12, design.ColorMutedForeground())
							})
						}
						if showTypeGrid {
							for start := 0; start < len(collectionPropTypes); start += 2 {
								end := min(len(collectionPropTypes), start+2)
								ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
									for idx := start; idx < end; idx++ {
										m := collectionPropTypes[idx]
										selected := cs.propEditorType == m.Key
										rowBtn := ui.ButtonBase(c.Key("pe-type-"+m.Key)).
											Label("Type: "+m.Label).
											Grow(1).Shrink(1).Basis(0).MinWidth(0).
											Height(27).
											Padding(0, 7).
											Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
											Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												cs.propEditorType = m.Key
												if m.Key == "status" && len(cs.propEditorOpts) == 0 {
													cs.propEditorOpts = defaultStatusDraftOptions()
												}
												if isEdit {
													cs.propEditorTypeExpanded = false
												}
												a.st.Invalidate()
											})
										if selected {
											rowBtn.Background(design.ColorWashActive())
										} else if rowBtn.Hovered() {
											rowBtn.Background(design.ColorWashHover())
										}
										rowBtn.Children(func() {
											icCol := design.ColorMutedForeground()
											if selected {
												icCol = design.ColorBrandAccent()
											}
											ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
												design.Icon(c, m.Icon, 13, icCol)
												ui.Text(c, m.Label).
													Font(theme.UIFamily()).
													FontSize(11.5).
													FontWeight(500).
													TextColor(design.ColorForeground()).
													SingleLine().
													Shrink(1)
											})
											if selected {
												design.Icon(c, "check", 12, design.ColorBrandAccent())
											}
										})
									}
								})
							}
						}
						if isEdit && isOptionBasedPropType(cs.propEditorOrigType) && !isOptionBasedPropType(cs.propEditorType) {
							warnBg, warnFg, warnDot := design.SemanticTagColors("amber")
							ui.Row(c).Key("pe-type-loss-warn").
								FillWidth().
								Padding(4, 8).
								Gap(6).
								Radius(6).
								Background(warnBg).
								Border(0.5, design.Alpha(warnDot, 0.35)).
								AlignItems(ui.Center).
								Children(func() {
									design.Icon(c, "triangle-alert", 12, warnFg)
									ui.Text(c, "Changing type removes existing options.").
										Font(theme.UIFamily()).
										FontSize(10.5).
										FontWeight(500).
										TextColor(warnFg).
										SingleLine().
										Shrink(1)
								})
						}
					})

					// 4. Inline Options Builder (inline option rename + semantic color swatch palette popover!)
					if isOptionBasedPropType(cs.propEditorType) {
						design.Separator(c)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							ui.Text(c, "Options").
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(500).
								TextColor(design.ColorMutedForeground())

							for idx := range cs.propEditorOpts {
								i := idx
								opt := cs.propEditorOpts[i]
								_, _, dotFg := design.SemanticTagColors(opt.Color)
								ui.Row(c).Key("pe-opt-" + opt.ID).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									var dot ui.Element
									dot = ui.ButtonBase(c.Key("pe-opt-col-"+opt.ID)).
										Label("Change color: "+opt.Label).
										Tooltip("Choose color").
										Size(20, 20).Radius(10).Center().
										FocusRing(false).Cursor(ui.CursorPointer).
										OnClick(func() {
											if cs.propColorPickerOptID == opt.ID {
												cs.propColorPickerOptID = ""
											} else {
												cs.propColorPickerOptID = opt.ID
												cs.propColorPickerRect = dot.Bounds()
											}
											a.st.Invalidate()
										})
									if dot.Hovered() || cs.propColorPickerOptID == opt.ID {
										dot.Background(design.ColorWashHover())
									}
									dot.Children(func() {
										ui.Box(c).Size(10, 10).Radius(5).Background(dotFg)
									})

									if cs.propOptEditID == opt.ID {
										optInp := ui.TextInputBase(c.Key("pe-opt-edit-"+opt.ID), &cs.propOptEditText).
											Label("Edit option name").
											Grow(1).MinWidth(0).Height(24).
											Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).
											TextColor(design.ColorForeground()).
											CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
											FocusRing(false)
										optInp.Bind(&cs.propOptEditHandle)
										if cs.propOptEditFocus {
											design.FocusSelectAll(c, &cs.propOptEditHandle, optInp)
											cs.propOptEditFocus = false
										}
										if optInp.Shortcut(0, ui.KeyEscape) {
											cs.propOptEditID = ""
											cs.propOptEditText = ""
											a.st.Invalidate()
										} else if optInp.Submitted() || optInp.FocusLeft() {
											commitInlineOptEdit()
											a.st.Invalidate()
										}
									} else {
										renameBtn := ui.ButtonBase(c.Key("pe-opt-rename-"+opt.ID)).
											Label("Rename option: "+opt.Label).
											Tooltip("Click to rename option").
											Grow(1).Shrink(1).MinWidth(0).Height(24).
											Padding(0, 2).Radius(6).
											Row().Justify(ui.Start).AlignItems(ui.Center).
											FocusRing(false).Cursor(ui.CursorText).
											OnClick(func() {
												commitInlineOptEdit()
												cs.propColorPickerOptID = ""
												cs.propOptEditID = opt.ID
												cs.propOptEditText = opt.Label
												cs.propOptEditFocus = true
												a.st.Invalidate()
											})
										if renameBtn.Hovered() {
											renameBtn.Background(design.ColorWashHover())
										}
										renameBtn.Children(func() {
											renderSemanticPill(c, opt.Label, opt.Color)
										})
									}

									if cs.propEditorType == "status" {
										curGrp := opt.Group
										if curGrp == "" {
											curGrp = inferStatusGroup(opt.Label)
										}
										grpLbl, nextGrp := "In progress", model.StatusGroupComplete
										switch curGrp {
										case model.StatusGroupTodo:
											grpLbl, nextGrp = "To-do", model.StatusGroupInProgress
										case model.StatusGroupComplete:
											grpLbl, nextGrp = "Complete", model.StatusGroupTodo
										}
										grpBtn := ui.ButtonBase(c.Key("pe-opt-grp-"+opt.ID)).
											Label(fmt.Sprintf("Status group for %s: %s", opt.Label, grpLbl)).
											Tooltip("Status group · click to switch (To-do / In progress / Complete)").
											Height(20).
											Padding(0, 6).
											Radius(design.RadiusPill).
											Border(0.5, design.ColorBorder()).
											Background(design.ColorSurfaceSubtle()).
											Row().Center().
											Shrink(0).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												if i >= 0 && i < len(cs.propEditorOpts) {
													cs.propEditorOpts[i].Group = nextGrp
													a.st.Invalidate()
												}
											})
										if grpBtn.Hovered() {
											grpBtn.Background(design.ColorWashHover())
										}
										grpBtn.Children(func() {
											ui.Text(c, grpLbl).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(10).
												FontWeight(500).
												TextColor(design.ColorMutedForeground())
										})
									}

									design.GhostButton("pe-opt-rm-" + opt.ID).
										Size(design.ButtonXs).
										Icon("x").
										Tooltip("Remove option").
										OnClick(func() {
											if cs.propOptEditID == opt.ID {
												cs.propOptEditID = ""
											}
											if cs.propColorPickerOptID == opt.ID {
												cs.propColorPickerOptID = ""
											}
											removed := opt
											cs.propEditorOpts = append(cs.propEditorOpts[:i], cs.propEditorOpts[i+1:]...)
											if isEdit {
												snap := a.st.Snapshot()
												for _, sp := range snap.Properties {
													if sp.ID == cs.propEditorPropID && sp.DeletedAt == nil {
														persistedOpts := parsePropertyOptionsOrdered(sp.ConfigJSON)
														for _, po := range persistedOpts {
															if po.ID == removed.ID {
																a.deleteCollectionOptionWithUndo(sp, persistedOpts, po, "", nil, "")
																return
															}
														}
														break
													}
												}
											}
											a.st.Invalidate()
										}).
										Render(c).
										Label("Remove option: " + opt.Label)
								})
							}

							ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
								design.TextField(c, "pe-new-opt", &cs.propEditorNewOpt, "Add option…",
									design.WithFieldSize(design.FieldSm),
									design.WithOnSubmit(func(string) { addDraftOpt() }),
								).Grow(1).MinWidth(0)
								design.OutlineButton("pe-add-opt-btn").
									Size(design.ButtonXs).
									Icon("plus").
									Label("Add").
									OnClick(func() { addDraftOpt() }).
									Render(c)
							})
						})
					}

					// 5. Action footer: Delete (when editing, with 1-click ToastUndo restoring schema + cell values!) + Cancel + Save
					design.Separator(c)
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						if isEdit {
							delBtn := ui.ButtonBase(c.Key("pe-delete")).
								Label("Delete").
								Height(26).Padding(0, 8).
								Radius(design.SurfaceRadiusControl()).
								Row().Gap(5).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									ops := a.st.NoteOps()
									pid := cs.propEditorPropID
									snap := a.st.Snapshot()
									var deletedProp model.PropertyDefinition
									foundProp := false
									for _, p := range snap.Properties {
										if p.ID == pid {
											deletedProp = p
											foundProp = true
											break
										}
									}
									var deletedVals []model.NotePropertyValue
									for _, pv := range snap.PropertyValues {
										if pv.DeletedAt == nil && pv.PropertyID == pid {
											deletedVals = append(deletedVals, pv)
										}
									}
									closePop()
									if ops != nil {
										if err := ops.DeleteProperty(context.Background(), pid, false); err != nil {
											a.ToastError("Failed to delete property", err.Error())
											return
										}
										_ = a.st.Refresh(context.Background())
										if foundProp {
											propSnap := deletedProp
											valsSnap := append([]model.NotePropertyValue(nil), deletedVals...)
											dbIDCopy := db.ID
											a.ToastUndo(fmt.Sprintf("Deleted %q property", propSnap.Name), func() {
												restored, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
													ID:         propSnap.ID,
													DatabaseID: &dbIDCopy,
													Name:       propSnap.Name,
													Type:       propSnap.Type,
													ConfigJSON: json.RawMessage(propSnap.ConfigJSON),
													SortOrder:  propSnap.SortOrder,
												})
												if err != nil {
													a.ToastError("Failed to restore property", err.Error())
													return
												}
												targetPropID := propSnap.ID
												if restored != nil && restored.ID != "" {
													targetPropID = restored.ID
												}
												valFailed := 0
												var lastValErr error
												for _, pv := range valsSnap {
													vj := pv.ValueJSON
													if _, vErr := ops.SetNotePropertyValue(context.Background(), pv.NoteID, targetPropID, noteops.SetPropertyValueInput{
														ValueType: pv.ValueType,
														ValueJSON: &vj,
													}); vErr != nil {
														valFailed++
														lastValErr = vErr
													}
												}
												_ = a.st.Refresh(context.Background())
												if valFailed > 0 {
													a.ToastError(fmt.Sprintf("Property restored; %d values failed", valFailed), lastValErr.Error())
												} else {
													a.ToastSuccess("Property restored")
												}
											})
										} else {
											a.ToastSuccess("Property deleted")
										}
									}
								})
							if delBtn.Hovered() {
								delBtn.Background(design.ColorDestructiveSoft())
							}
							delBtn.Children(func() {
								design.Icon(c, "trash-2", 12.5, design.ColorDestructive())
								ui.Text(c, "Delete").
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(design.ColorDestructive()).
									SingleLine()
							})
						} else {
							ui.Box(c).Width(1)
						}

						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							design.GhostButton("pe-cancel").Size(design.ButtonXs).Label("Cancel").OnClick(closePop).Render(c)
							design.PrimaryButton("pe-save").Size(design.ButtonXs).Label("Save").OnClick(save).Render(c)
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})

	// Semantic Color Swatch Palette Popover for Select / Multi-Select / Status options
	if cs.propColorPickerOptID != "" {
		optIdx := -1
		for i := range cs.propEditorOpts {
			if cs.propEditorOpts[i].ID == cs.propColorPickerOptID {
				optIdx = i
				break
			}
		}
		if optIdx < 0 {
			cs.propColorPickerOptID = ""
		} else {
			curColor := cs.propEditorOpts[optIdx].Color
			cAnchor := cs.propColorPickerRect
			if cAnchor.W <= 0 {
				cAnchor = ui.Rect{X: left + 16, Y: top + 200, W: 20, H: 20}
			}
			cLeft, cTop, cFitH, _ := placePopover(c, cAnchor, design.AlignStart, 212, 82, 120)
			ui.Overlay(c, func() {
				design.NewPopover("col-prop-color-pop").
					Padded().
					Width(212).
					Fit(cFitH).
					OnClickOutside(func() {
						cs.propColorPickerOptID = ""
						a.st.Invalidate()
					}).
					Render(c, func(c *ui.Context) {
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							ui.Text(c, "Option color").
								Font(theme.UIFamily()).
								FontSize(10.5).
								FontWeight(600).
								TextColor(design.ColorMutedForeground())
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
								for _, colName := range collectionSemanticPalette {
									cn := colName
									selected := curColor == cn
									bg, _, dot := design.SemanticTagColors(cn)
									capName := strings.ToUpper(cn[:1]) + cn[1:]
									swBtn := ui.ButtonBase(c.Key("pe-swatch-"+cn)).
										Label("Color: "+cn).
										Tooltip(capName).
										Size(24, 24).
										Radius(12).
										Center().
										Background(bg).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											if optIdx >= 0 && optIdx < len(cs.propEditorOpts) {
												cs.propEditorOpts[optIdx].Color = cn
											}
											cs.propColorPickerOptID = ""
											a.st.Invalidate()
										})
									if selected {
										swBtn.Border(1.5, dot)
									} else if swBtn.Hovered() {
										swBtn.Border(1.5, design.Alpha(dot, 0.7))
									} else {
										swBtn.Border(1.5, ui.RGBA(0, 0, 0, 0))
									}
									swBtn.Children(func() {
										if selected {
											design.Icon(c, "check", 11, dot)
										} else {
											ui.Box(c).Size(10, 10).Radius(5).Background(dot)
										}
									})
								}
							})
						})
					}).
					Absolute().Left(cLeft).Top(cTop)
			})
		}
	}
}

// --- Structured Universal Multi-Rule Filter Popover & Multi-Rule Sort Popover ---

func (a *App) renderCollectionFilterPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.filterOpen || cs.filterTargetBlock != targetBlock {
		return
	}
	cs.filterActiveDB = db
	cs.filterActiveView = activeView

	fields := buildCollectionFilterFields(props)
	cfg := parseViewFilterConfig(activeView.FilterJSON)

	addRuleForField := func(fm filterFieldMeta) {
		next := parseViewFilterConfig(activeView.FilterJSON)
		mergeCollectionFilterDrafts(cs.filterDrafts, activeView.ID, &next)
		op := defaultFilterOpForKind(fm.Kind)
		rule := viewFilterRule{
			ID:     newFilterRuleID(),
			PropID: fm.ID,
			Op:     op,
			Value:  "",
		}
		next.Rules = append(next.Rules, rule)
		if isOptionBasedPropType(fm.Kind) || fm.Kind == "tags" {
			cs.filterSubPickerRuleID = rule.ID
			cs.filterSubPickerKind = "opt"
		} else if !isUnaryFilterOp(op) {
			cs.filterFocusRuleID = rule.ID
			cs.filterSubPickerRuleID = ""
			cs.filterSubPickerKind = ""
		} else {
			cs.filterSubPickerRuleID = ""
			cs.filterSubPickerKind = ""
		}
		a.saveViewFilterConfig(db, activeView, next)
	}

	pickNextDefaultField := func() filterFieldMeta {
		used := make(map[string]bool, len(cfg.Rules))
		for _, r := range cfg.Rules {
			used[r.PropID] = true
		}
		for _, f := range fields {
			if !used[f.ID] {
				return f
			}
		}
		return fields[0]
	}

	anchor := cs.filterRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 720, Y: 108, W: 64, H: 26}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignEnd, 440, 280, 520)

	ui.Overlay(c, func() {
		design.NewPopover("col-filter-popover").
			Padded().
			Width(440).
			Fit(fitH).
			OnClickOutside(func() {
				if cs.datePickerOpen && cs.datePickerKind == "filter" {
					return
				}
				a.flushPendingFilterDrafts()
				cs.filterOpen = false
				cs.filterTargetBlock = ""
				cs.filterFocusRuleID = ""
				cs.filterSubPickerRuleID = ""
				cs.filterSubPickerKind = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					// Header + Match: All (AND) | Any (OR) toggle when >= 2 rules exist
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Text(c, "Filters").
							Font(theme.UIFamily()).
							FontSize(11.5).
							FontWeight(600).
							TextColor(design.ColorMutedForeground())

						if len(cfg.Rules) >= 2 {
							ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
								ui.Text(c, "Match:").
									Font(theme.UIFamily()).
									FontSize(11).
									TextColor(design.ColorMutedForeground())

								for _, mode := range []struct {
									key   string
									label string
								}{
									{"and", "All (AND)"},
									{"or", "Any (OR)"},
								} {
									m := mode
									sel := cfg.MatchMode == m.key
									mBtn := ui.ButtonBase(c.Key("flt-match-"+m.key)).
										Label(m.label).
										Height(22).
										Padding(0, 8).
										Radius(design.RadiusPill).
										Row().Center().
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											if cfg.MatchMode != m.key {
												next := parseViewFilterConfig(activeView.FilterJSON)
												next.MatchMode = m.key
												a.saveViewFilterConfig(db, activeView, next)
											}
										})
									if sel {
										mBtn.Background(design.ColorBrandAccentSoft())
									} else if mBtn.Hovered() {
										mBtn.Background(design.ColorWashHover())
									}
									fg := design.ColorMutedForeground()
									if sel {
										fg = design.ColorBrandAccent()
									}
									mBtn.Children(func() {
										ui.Text(c, m.label).
											Font(theme.UIFamily()).
											FontSize(11).
											FontWeight(600).
											TextColor(fg).
											SingleLine()
									})
								}
							})
						}
					})

					// Empty state: 0 rules -> "No filters applied to this view" + quick field chips + "+ Add filter"
					if len(cfg.Rules) == 0 {
						design.MutedLabel(c, "No filters applied to this view")
						ui.Row(c).FillWidth().Wrap().Gap(4).Padding(2, 0).Children(func() {
							for _, fm := range fields {
								field := fm
								qBtn := ui.ButtonBase(c.Key("flt-quick-"+field.ID)).
									Label("Filter by: "+field.Name).
									Height(24).
									Padding(0, 8).
									Radius(design.RadiusPill).
									Background(design.ColorSurfaceSubtle()).
									Border(0.5, design.ColorBorder()).
									Row().Gap(5).AlignItems(ui.Center).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										addRuleForField(field)
									})
								if qBtn.Hovered() {
									qBtn.Background(design.ColorWashHover())
								}
								qBtn.Children(func() {
									design.Icon(c, field.Icon, 11.5, design.ColorMutedForeground())
									ui.Text(c, field.Name).
										Font(theme.UIFamily()).
										FontSize(11).
										FontWeight(500).
										TextColor(design.ColorForeground()).
										SingleLine()
								})
							}
						})
					} else {
						// Active Filter Rule Rows
						fieldCountSeen := make(map[string]int, len(cfg.Rules))
						for idx, r := range cfg.Rules {
							ruleIdx := idx
							rule := r
							fm := findFilterFieldMeta(fields, rule.PropID)
							fieldCountSeen[fm.Name]++
							occ := fieldCountSeen[fm.Name]
							suffix := ""
							if occ > 1 {
								suffix = fmt.Sprintf(" #%d", occ)
							}
							opLbl := filterOpLabel(fm.Kind, rule.Op)

							ui.Column(c).Key("flt-rule-wrap-" + rule.ID).FillWidth().Gap(4).Children(func() {
								ui.Row(c).Key("flt-rule-row-" + rule.ID).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									// Prefix ("Where" / "and" / "or")
									prefixTxt := "Where"
									if ruleIdx > 0 {
										if cfg.MatchMode == "or" {
											prefixTxt = "or"
										} else {
											prefixTxt = "and"
										}
									}
									ui.Row(c).Width(42).Shrink(0).AlignItems(ui.Center).Children(func() {
										ui.Text(c, prefixTxt).
											Font(theme.UIFamily()).
											FontSize(11.5).
											TextColor(design.ColorMutedForeground()).
											SingleLine()
									})

									// Field selector
									fieldOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind == "field"
									fBtn := ui.ButtonBase(c.Key("flt-r-field-"+rule.ID)).
										Label("Filter field: "+fm.Name+suffix).
										Width(116).Shrink(0).Height(28).
										Padding(0, 7).
										Radius(design.SurfaceRadiusControl()).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											if fieldOpen {
												cs.filterSubPickerRuleID = ""
												cs.filterSubPickerKind = ""
											} else {
												cs.filterSubPickerRuleID = rule.ID
												cs.filterSubPickerKind = "field"
											}
											a.st.Invalidate()
										})
									design.ApplyFieldSurface(fBtn, fBtn.Hovered(), fieldOpen, false)
									fBtn.Children(func() {
										ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(1).MinWidth(0).Children(func() {
											design.Icon(c, fm.Icon, 12, design.ColorMutedForeground())
											ui.Text(c, fm.Name).
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												FontWeight(500).
												TextColor(design.ColorForeground()).
												SingleLine().Shrink(1)
										})
										fChev := "chevron-down"
										if fieldOpen {
											fChev = "chevron-up"
										}
										design.Icon(c, fChev, 11, design.ColorMutedForeground())
									})

									// Operator selector
									opOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind == "op"
									opWidth := float32(96)
									if isUnaryFilterOp(rule.Op) {
										opWidth = 0
									}
									oBtn := ui.ButtonBase(c.Key("flt-r-op-"+rule.ID)).
										Label(fmt.Sprintf("Operator for %s%s: %s", fm.Name, suffix, opLbl)).
										Height(28).
										Padding(0, 7).
										Radius(design.SurfaceRadiusControl()).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											if opOpen {
												cs.filterSubPickerRuleID = ""
												cs.filterSubPickerKind = ""
											} else {
												cs.filterSubPickerRuleID = rule.ID
												cs.filterSubPickerKind = "op"
											}
											a.st.Invalidate()
										})
									if opWidth > 0 {
										oBtn.Width(opWidth).Shrink(0)
									} else {
										oBtn.Grow(1).MinWidth(0)
									}
									design.ApplyFieldSurface(oBtn, oBtn.Hovered(), opOpen, false)
									oBtn.Children(func() {
										ui.Text(c, opLbl).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											TextColor(design.ColorForeground()).
											SingleLine().Shrink(1)
										opChev := "chevron-down"
										if opOpen {
											opChev = "chevron-up"
										}
										design.Icon(c, opChev, 11, design.ColorMutedForeground())
									})

									// Value input or Option selector (hidden for unary ops!)
									if !isUnaryFilterOp(rule.Op) {
										if fm.Kind == "tags" {
											var snap state.WorkspaceSnapshot
											if a.hasFrameSnap {
												snap = a.frameSnap
											} else if a.st != nil {
												snap = a.st.Snapshot()
											}
											selTag := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rule.Value), "#"))
											optOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind == "opt"
											valDisp := "Select tag…"
											if selTag != "" {
												valDisp = "#" + selTag
											}
											valBtn := ui.ButtonBase(c.Key("flt-r-opt-"+rule.ID)).
												Label(fmt.Sprintf("Value for %s%s: %s", fm.Name, suffix, valDisp)).
												Grow(1).MinWidth(0).Height(28).
												Padding(0, 7).
												Radius(design.SurfaceRadiusControl()).
												Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
												FocusRing(false).
												Cursor(ui.CursorPointer).
												Transition(design.WithMotion(c, design.TransitionColors())).
												OnClick(func() {
													if optOpen {
														cs.filterSubPickerRuleID = ""
														cs.filterSubPickerKind = ""
													} else {
														cs.filterSubPickerRuleID = rule.ID
														cs.filterSubPickerKind = "opt"
													}
													a.st.Invalidate()
												})
											design.ApplyFieldSurface(valBtn, valBtn.Hovered(), optOpen, false)
											valBtn.Children(func() {
												if selTag != "" {
													a.renderCollectionGlobalTagPill(c, snap, selTag)
												} else {
													ui.Text(c, "Select tag…").
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(design.ColorPlaceholder()).
														SingleLine().Shrink(1)
												}
												optChev := "chevron-down"
												if optOpen {
													optChev = "chevron-up"
												}
												design.Icon(c, optChev, 11, design.ColorMutedForeground())
											})
										} else if isOptionBasedPropType(fm.Kind) {
											opts := a.cachedPropOptionsByID(db.ID, fm.ID, fm.ConfigJSON)
											selLbl, selCol := resolveSelectOptionDisplay(opts, rule.Value)
											optOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind == "opt"
											valDisp := selLbl
											if valDisp == "" {
												valDisp = "Select option…"
											}
											valBtn := ui.ButtonBase(c.Key("flt-r-opt-"+rule.ID)).
												Label(fmt.Sprintf("Value for %s%s: %s", fm.Name, suffix, valDisp)).
												Grow(1).MinWidth(0).Height(28).
												Padding(0, 7).
												Radius(design.SurfaceRadiusControl()).
												Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
												FocusRing(false).
												Cursor(ui.CursorPointer).
												Transition(design.WithMotion(c, design.TransitionColors())).
												OnClick(func() {
													if optOpen {
														cs.filterSubPickerRuleID = ""
														cs.filterSubPickerKind = ""
													} else {
														cs.filterSubPickerRuleID = rule.ID
														cs.filterSubPickerKind = "opt"
													}
													a.st.Invalidate()
												})
											design.ApplyFieldSurface(valBtn, valBtn.Hovered(), optOpen, false)
											valBtn.Children(func() {
												if selLbl != "" {
													renderSemanticPill(c, selLbl, selCol)
												} else {
													ui.Text(c, "Select option…").
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(design.ColorPlaceholder()).
														SingleLine().Shrink(1)
												}
												optChev := "chevron-down"
												if optOpen {
													optChev = "chevron-up"
												}
												design.Icon(c, optChev, 11, design.ColorMutedForeground())
											})
										} else if fm.Kind == "date" || fm.Kind == "created_time" || fm.Kind == "updated_time" {
											valDisp := formatDisplayDate(rule.Value)
											if valDisp == "" {
												valDisp = "Pick a date…"
											}
											dpActive := cs.datePickerOpen && cs.datePickerKind == "filter" && cs.datePickerPropID == rule.ID
											var dateValBtn ui.Element
											dateValBtn = ui.ButtonBase(c.Key("flt-r-date-"+rule.ID)).
												Label(fmt.Sprintf("Filter date for %s%s: %s", fm.Name, suffix, valDisp)).
												Grow(1).MinWidth(0).Height(28).
												Padding(0, 7).
												Radius(design.SurfaceRadiusControl()).
												Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(4).
												FocusRing(false).
												Cursor(ui.CursorPointer).
												Transition(design.WithMotion(c, design.TransitionColors())).
												OnClick(func() {
													cs.filterSubPickerRuleID = ""
													cs.filterSubPickerKind = ""
													a.openDatePickerPopover("filter", db.ID, "", rule.ID, activeView.ID, rule.Value, dateValBtn.Bounds())
													cs.datePickerBlockID = targetBlock
												})
											design.ApplyFieldSurface(dateValBtn, dateValBtn.Hovered(), dpActive, false)
											dateValBtn.Children(func() {
												ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(1).MinWidth(0).Children(func() {
													design.Icon(c, "calendar", 11.5, design.ColorMutedForeground())
													fg := design.ColorForeground()
													if strings.TrimSpace(rule.Value) == "" {
														fg = design.ColorPlaceholder()
													}
													ui.Text(c, valDisp).
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(fg).
														SingleLine().Shrink(1)
												})
												dpChev := "chevron-down"
												if dpActive {
													dpChev = "chevron-up"
												}
												design.Icon(c, dpChev, 11, design.ColorMutedForeground())
											})
										} else {
											draftKey := activeView.ID + ":" + rule.ID
											val, hasDraft := cs.filterDrafts[draftKey]
											if !hasDraft {
												val = rule.Value
												cs.filterDrafts[draftKey] = val
											}
											ph := "Value…"
											if fm.Kind == "number" {
												ph = "0"
											}
											var fltIn ui.Element
											valField := design.NewField("flt-val-" + rule.ID).
												Size(design.FieldSm).
												Height(28)
											valFieldEl := valField.Render(c, func(c *ui.Context) {
												escHost := ui.Row(c).Key("flt-esc-" + rule.ID).Grow(1).FillHeight().MinWidth(0)
												escFlag := ui.Local(escHost, "esc", func() bool { return false })
												escHost.Children(func() {
													in := ui.TextInputBase(c.Key("flt-val-in-"+rule.ID), &val).
														Label("Filter value for " + fm.Name + suffix).
														Grow(1).
														FillHeight().
														MinWidth(0).
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(design.ColorForeground()).
														Placeholder(ph).
														PlaceholderColor(design.ColorFieldPlaceholder()).
														CaretColor(theme.Caret()).
														SelectionColor(theme.Selection()).
														FocusRing(false).
														OnTextKey(func(k ui.TextKey) bool {
															if k.Key == ui.KeyEscape {
																*escFlag = true
																val = rule.Value
																cs.filterDrafts[draftKey] = rule.Value
																k.SetText(rule.Value)
																a.st.Invalidate()
																return true
															}
															*escFlag = false
															return false
														})
													fltIn = in
													if cs.filterFocusRuleID == rule.ID {
														in.Focus()
														cs.filterFocusRuleID = ""
													}
													if in.Submitted() || (in.FocusLeft() && !*escFlag) {
														*escFlag = false
														cs.filterDrafts[draftKey] = val
														if val != rule.Value {
															next := parseViewFilterConfig(activeView.FilterJSON)
															if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																next.Rules[ruleIdx].Value = val
																a.saveViewFilterConfig(db, activeView, next)
															}
														}
													} else if in.FocusLeft() && *escFlag {
														*escFlag = false
													} else if in.Changed() {
														*escFlag = false
														cs.filterDrafts[draftKey] = val
													}
												})
											}).Grow(1).MinWidth(0)
											design.AttachFieldFocus(valFieldEl, fltIn)
										}
									}

									// Remove rule button
									design.GhostButton("flt-rm-" + rule.ID).
										Size(design.ButtonXs).
										Width(24).Height(24).PaddingX(0).
										Icon("x").
										Tooltip("Remove rule").
										OnClick(func() {
											next := parseViewFilterConfig(activeView.FilterJSON)
											if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
												delete(cs.filterDrafts, activeView.ID+":"+rule.ID)
												next.Rules = append(next.Rules[:ruleIdx], next.Rules[ruleIdx+1:]...)
												if cs.filterSubPickerRuleID == rule.ID {
													cs.filterSubPickerRuleID = ""
													cs.filterSubPickerKind = ""
												}
												a.saveViewFilterConfig(db, activeView, next)
											}
										}).
										Render(c).
										Label("Remove filter: " + fm.Name + suffix)
								})

								// Inline Sub-Pickers for Field, Operator, or Select/Multi-select/Status/Tags Options (latches kind while closing)
								subSlot := ui.Box(c).Key("flt-subpicker-slot-" + rule.ID).FillWidth().Shrink(0)
								lastSubKind := ui.Local(subSlot, "kind", func() string { return "" })
								subOpen := cs.filterSubPickerRuleID == rule.ID && cs.filterSubPickerKind != ""
								if subOpen {
									*lastSubKind = cs.filterSubPickerKind
								}
								subSlot.Children(func() {
									design.Disclosure(c, "flt-subpicker-"+rule.ID, subOpen, func() {
										ui.Column(c).
											FillWidth().
											Padding(6, 8).
											Margin(4, 0, 2, 48).
											Radius(design.SurfaceRadiusControl()).
											Background(design.ColorSurfaceSubtle()).
											Border(0.5, design.ColorBorder()).
											Gap(3).
											Children(func() {
												switch *lastSubKind {
												case "field":
													ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
														for _, cand := range fields {
															cf := cand
															sel := cf.ID == rule.PropID
															b := ui.ButtonBase(c.Key("flt-pick-f-"+rule.ID+"-"+cf.ID)).
																Label("Select filter field: "+cf.Name).
																Height(24).Padding(0, 8).Radius(design.RadiusPill).
																Row().Gap(5).AlignItems(ui.Center).
																FocusRing(false).Cursor(ui.CursorPointer).
																OnClick(func() {
																	next := parseViewFilterConfig(activeView.FilterJSON)
																	if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																		newOp := defaultFilterOpForKind(cf.Kind)
																		next.Rules[ruleIdx].PropID = cf.ID
																		next.Rules[ruleIdx].Op = newOp
																		next.Rules[ruleIdx].Value = ""
																		delete(cs.filterDrafts, activeView.ID+":"+rule.ID)
																		if isOptionBasedPropType(cf.Kind) || cf.Kind == "tags" {
																			cs.filterSubPickerKind = "opt"
																		} else {
																			cs.filterSubPickerRuleID = ""
																			cs.filterSubPickerKind = ""
																			if !isUnaryFilterOp(newOp) {
																				cs.filterFocusRuleID = rule.ID
																			}
																		}
																		a.saveViewFilterConfig(db, activeView, next)
																	}
																})
															if sel {
																b.Background(design.ColorBrandAccentSoft())
															} else if b.Hovered() {
																b.Background(design.ColorWashHover())
															}
															b.Children(func() {
																design.Icon(c, cf.Icon, 11.5, design.ColorMutedForeground())
																ui.Text(c, cf.Name).Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
															})
														}
													})

												case "op":
													ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
														for _, om := range filterOpsForKind(fm.Kind) {
															opItem := om
															sel := opItem.Key == rule.Op
															b := ui.ButtonBase(c.Key("flt-pick-op-"+rule.ID+"-"+opItem.Key)).
																Label("Select operator: "+opItem.Label).
																Height(24).Padding(0, 8).Radius(design.RadiusPill).
																Row().AlignItems(ui.Center).
																FocusRing(false).Cursor(ui.CursorPointer).
																OnClick(func() {
																	next := parseViewFilterConfig(activeView.FilterJSON)
																	if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																		next.Rules[ruleIdx].Op = opItem.Key
																		if isUnaryFilterOp(opItem.Key) {
																			next.Rules[ruleIdx].Value = ""
																			delete(cs.filterDrafts, activeView.ID+":"+rule.ID)
																			cs.filterSubPickerRuleID = ""
																			cs.filterSubPickerKind = ""
																		} else if (isOptionBasedPropType(fm.Kind) || fm.Kind == "tags") && next.Rules[ruleIdx].Value == "" {
																			cs.filterSubPickerKind = "opt"
																		} else {
																			cs.filterSubPickerRuleID = ""
																			cs.filterSubPickerKind = ""
																			if !isOptionBasedPropType(fm.Kind) && fm.Kind != "tags" {
																				cs.filterFocusRuleID = rule.ID
																			}
																		}
																		a.saveViewFilterConfig(db, activeView, next)
																	}
																})
															if sel {
																b.Background(design.ColorBrandAccentSoft())
															} else if b.Hovered() {
																b.Background(design.ColorWashHover())
															}
															b.Children(func() {
																ui.Text(c, opItem.Label).Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
															})
														}
													})

												case "opt":
													if fm.Kind == "tags" {
														var snap state.WorkspaceSnapshot
														if a.hasFrameSnap {
															snap = a.frameSnap
														} else if a.st != nil {
															snap = a.st.Snapshot()
														}
														curRuleTag := strings.TrimLeft(strings.TrimSpace(rule.Value), "#")
														var pickableTags []noteops.TagInfo
														for _, ti := range snap.Tags {
															tagName := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(ti.Label), "#"))
															if tagName == "" || (ti.Count <= 0 && !strings.EqualFold(curRuleTag, tagName)) {
																continue
															}
															pickableTags = append(pickableTags, noteops.TagInfo{ID: ti.ID, Label: tagName, Color: ti.Color, Count: ti.Count})
														}
														if len(pickableTags) == 0 {
															design.MutedLabel(c, "No workspace tags yet.")
														} else {
															ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
																for _, ti := range pickableTags {
																	tagName := ti.Label
																	sel := strings.EqualFold(curRuleTag, tagName)
																	b := ui.ButtonBase(c.Key("flt-pick-tag-"+rule.ID+"-"+tagName)).
																		Label("Filter tag: #"+tagName).
																		Height(26).Padding(0, 6).Radius(design.RadiusPill).
																		Row().Gap(4).AlignItems(ui.Center).
																		FocusRing(false).Cursor(ui.CursorPointer).
																		OnClick(func() {
																			next := parseViewFilterConfig(activeView.FilterJSON)
																			if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																				next.Rules[ruleIdx].Value = tagName
																				cs.filterSubPickerRuleID = ""
																				cs.filterSubPickerKind = ""
																				a.saveViewFilterConfig(db, activeView, next)
																			}
																		})
																	if sel {
																		b.Background(design.ColorWashActive())
																	} else if b.Hovered() {
																		b.Background(design.ColorWashHover())
																	}
																	b.Children(func() {
																		a.renderCollectionGlobalTagPill(c, snap, tagName)
																		if sel {
																			design.Icon(c, "check", 11, design.ColorBrandAccent())
																		}
																	})
																}
															})
														}
														break
													}
													opts := a.cachedPropOptionsByID(db.ID, fm.ID, fm.ConfigJSON)
													if len(opts) == 0 {
														var targetProp *model.PropertyDefinition
														for i := range props {
															if props[i].ID == fm.ID {
																targetProp = &props[i]
																break
															}
														}
														ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
															design.MutedLabel(c, "No options defined on this property yet.")
															if targetProp != nil {
																tp := *targetProp
																design.OutlineButton("flt-edit-prop-" + rule.ID).
																	Size(design.ButtonXs).
																	Icon("pencil").
																	Label("Edit property").
																	OnClick(func() {
																		anchorRect := cs.filterRect
																		a.closeCollectionPopovers()
																		a.openEditPropertyPopover(db.ID, tp, anchorRect)
																	}).
																	Render(c)
															}
														})
													} else {
														ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
															for _, o := range opts {
																opt := o
																sel := rule.Value == opt.ID || strings.EqualFold(rule.Value, opt.Label)
																b := ui.ButtonBase(c.Key("flt-pick-opt-"+rule.ID+"-"+opt.ID)).
																	Label("Filter option: "+opt.Label).
																	Height(26).Padding(0, 6).Radius(design.RadiusPill).
																	Row().Gap(4).AlignItems(ui.Center).
																	FocusRing(false).Cursor(ui.CursorPointer).
																	OnClick(func() {
																		next := parseViewFilterConfig(activeView.FilterJSON)
																		if ruleIdx >= 0 && ruleIdx < len(next.Rules) {
																			next.Rules[ruleIdx].Value = opt.ID
																			cs.filterSubPickerRuleID = ""
																			cs.filterSubPickerKind = ""
																			a.saveViewFilterConfig(db, activeView, next)
																		}
																	})
																if sel {
																	b.Background(design.ColorWashActive())
																} else if b.Hovered() {
																	b.Background(design.ColorWashHover())
																}
																b.Children(func() {
																	renderSemanticPill(c, opt.Label, opt.Color)
																	if sel {
																		design.Icon(c, "check", 11, design.ColorBrandAccent())
																	}
																})
															}
														})
													}
												}
											})
									})
								})
							})
						}
					}

					design.Separator(c)
					// Footer: "+ Add filter" + "Clear all"
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						design.GhostButton("flt-add-rule").
							Size(design.ButtonXs).
							Icon("plus").
							Label("Add filter").
							OnClick(func() {
								addRuleForField(pickNextDefaultField())
							}).
							Render(c).
							Label("Add filter")

						if len(cfg.Rules) > 0 {
							design.GhostButton("flt-clear-all").
								Size(design.ButtonXs).
								Icon("x").
								Label("Clear all").
								OnClick(func() {
									cs.filterSubPickerRuleID = ""
									cs.filterSubPickerKind = ""
									a.clearViewFilters(db, activeView)
								}).
								Render(c).
								Label("Clear all")
						}
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderCollectionSortPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.sortOpen || cs.sortTargetBlock != targetBlock {
		return
	}

	fields := buildCollectionFilterFields(props)
	sortRules := parseViewSortRules(activeView.SortJSON)

	addSortForField := func(fm filterFieldMeta) {
		next := append([]viewSortRule(nil), sortRules...)
		next = append(next, viewSortRule{
			PropID: fm.ID,
			Dir:    "asc",
		})
		cs.sortSubPickerIdx = -1
		a.saveViewSortRules(db, activeView, next)
	}

	pickNextSortField := func() filterFieldMeta {
		used := make(map[string]bool, len(sortRules))
		for _, sr := range sortRules {
			used[sr.PropID] = true
		}
		for _, f := range fields {
			if !used[f.ID] {
				return f
			}
		}
		return fields[0]
	}

	anchor := cs.sortRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 780, Y: 108, W: 64, H: 26}
	}
	sortPopW := float32(340)
	if len(sortRules) > 1 {
		sortPopW = 384
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignEnd, sortPopW, 240, 440)

	ui.Overlay(c, func() {
		design.NewPopover("col-sort-popover").
			Padded().
			Width(sortPopW).
			Fit(fitH).
			OnClickOutside(func() {
				cs.sortOpen = false
				cs.sortSubPickerIdx = -1
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "Sort").
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					if len(sortRules) == 0 {
						design.MutedLabel(c, "No sorts applied to this view")
						ui.Row(c).FillWidth().Wrap().Gap(4).Padding(2, 0).Children(func() {
							for _, fm := range fields {
								field := fm
								qBtn := ui.ButtonBase(c.Key("srt-quick-"+field.ID)).
									Label("Sort by: "+field.Name).
									Height(24).
									Padding(0, 8).
									Radius(design.RadiusPill).
									Background(design.ColorSurfaceSubtle()).
									Border(0.5, design.ColorBorder()).
									Row().Gap(5).AlignItems(ui.Center).
									FocusRing(false).
									Cursor(ui.CursorPointer).
									OnClick(func() {
										addSortForField(field)
									})
								if qBtn.Hovered() {
									qBtn.Background(design.ColorWashHover())
								}
								qBtn.Children(func() {
									design.Icon(c, field.Icon, 11.5, design.ColorMutedForeground())
									ui.Text(c, field.Name).
										Font(theme.UIFamily()).
										FontSize(11).
										FontWeight(500).
										TextColor(design.ColorForeground()).
										SingleLine()
								})
							}
						})
					} else {
						for idx, sr := range sortRules {
							ruleIdx := idx
							rule := sr
							fm := findFilterFieldMeta(fields, rule.PropID)
							fieldOpen := cs.sortSubPickerIdx == ruleIdx

							dirTxt := "Ascending"
							dirIcon := "arrow-up"
							if rule.Dir == "desc" {
								dirTxt = "Descending"
								dirIcon = "arrow-down"
							}
							dirAccessLabel := dirTxt
							if ruleIdx > 0 {
								dirAccessLabel = fmt.Sprintf("%s (%s)", dirTxt, fm.Name)
							}

							ui.Column(c).Key(fmt.Sprintf("srt-rule-wrap-%d", ruleIdx)).FillWidth().Gap(4).Children(func() {
								ui.Row(c).Key(fmt.Sprintf("srt-rule-row-%d", ruleIdx)).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									// Field selector
									fBtn := ui.ButtonBase(c.Key(fmt.Sprintf("srt-field-%d", ruleIdx))).
										Label("Sort field: "+fm.Name).
										Grow(1).MinWidth(0).Height(28).
										Padding(0, 8).
										Radius(design.SurfaceRadiusControl()).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(5).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											if fieldOpen {
												cs.sortSubPickerIdx = -1
											} else {
												cs.sortSubPickerIdx = ruleIdx
											}
											a.st.Invalidate()
										})
									design.ApplyFieldSurface(fBtn, fBtn.Hovered(), fieldOpen, false)
									fBtn.Children(func() {
										ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(1).MinWidth(0).Children(func() {
											design.Icon(c, fm.Icon, 12.5, design.ColorMutedForeground())
											ui.Text(c, fm.Name).
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												FontWeight(500).
												TextColor(design.ColorForeground()).
												SingleLine().Shrink(1)
										})
										sChev := "chevron-down"
										if fieldOpen {
											sChev = "chevron-up"
										}
										design.Icon(c, sChev, 11, design.ColorMutedForeground())
									})

									// Direction toggle ("Ascending" / "Descending" with crisp vector arrow icon)
									dBtn := ui.ButtonBase(c.Key(fmt.Sprintf("srt-dir-%d", ruleIdx))).
										Label(dirAccessLabel).
										Width(104).Shrink(0).Height(28).
										Padding(0, 8).
										Radius(design.SurfaceRadiusControl()).
										Row().Gap(4).Center().
										FocusRing(false).
										Cursor(ui.CursorPointer).
										Transition(design.WithMotion(c, design.TransitionColors())).
										OnClick(func() {
											next := append([]viewSortRule(nil), sortRules...)
											if ruleIdx >= 0 && ruleIdx < len(next) {
												if next[ruleIdx].Dir == "desc" {
													next[ruleIdx].Dir = "asc"
												} else {
													next[ruleIdx].Dir = "desc"
												}
												a.saveViewSortRules(db, activeView, next)
											}
										})
									design.ApplyFieldSurface(dBtn, dBtn.Hovered(), false, false)
									dBtn.Children(func() {
										design.Icon(c, dirIcon, 11.5, design.ColorMutedForeground())
										ui.Text(c, dirTxt).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FontWeight(500).
											TextColor(design.ColorForeground()).
											SingleLine()
									})

									if len(sortRules) > 1 {
										design.GhostButton(fmt.Sprintf("srt-up-%d", ruleIdx)).
											Size(design.ButtonXs).
											Width(20).Height(22).PaddingX(0).
											Icon("chevron-up").
											Tooltip("Move up").
											Disabled(ruleIdx == 0).
											OnClick(func() {
												if ruleIdx > 0 && ruleIdx < len(sortRules) {
													next := append([]viewSortRule(nil), sortRules...)
													next[ruleIdx-1], next[ruleIdx] = next[ruleIdx], next[ruleIdx-1]
													cs.sortSubPickerIdx = -1
													a.saveViewSortRules(db, activeView, next)
												}
											}).
											Render(c).
											Label("Move sort up: " + fm.Name)
										design.GhostButton(fmt.Sprintf("srt-dn-%d", ruleIdx)).
											Size(design.ButtonXs).
											Width(20).Height(22).PaddingX(0).
											Icon("chevron-down").
											Tooltip("Move down").
											Disabled(ruleIdx >= len(sortRules)-1).
											OnClick(func() {
												if ruleIdx >= 0 && ruleIdx+1 < len(sortRules) {
													next := append([]viewSortRule(nil), sortRules...)
													next[ruleIdx], next[ruleIdx+1] = next[ruleIdx+1], next[ruleIdx]
													cs.sortSubPickerIdx = -1
													a.saveViewSortRules(db, activeView, next)
												}
											}).
											Render(c).
											Label("Move sort down: " + fm.Name)
									}

									// Remove sort rule
									design.GhostButton(fmt.Sprintf("srt-rm-%d", ruleIdx)).
										Size(design.ButtonXs).
										Width(24).Height(24).PaddingX(0).
										Icon("x").
										Tooltip("Remove sort").
										OnClick(func() {
											next := append([]viewSortRule(nil), sortRules...)
											if ruleIdx >= 0 && ruleIdx < len(next) {
												next = append(next[:ruleIdx], next[ruleIdx+1:]...)
												cs.sortSubPickerIdx = -1
												a.saveViewSortRules(db, activeView, next)
											}
										}).
										Render(c).
										Label("Remove sort: " + fm.Name)
								})

								design.Disclosure(c, fmt.Sprintf("srt-subpicker-%d", ruleIdx), fieldOpen, func() {
									ui.Row(c).
										FillWidth().
										Wrap().
										Padding(6, 8).
										Margin(4, 0, 0, 0).
										Radius(design.SurfaceRadiusControl()).
										Background(design.ColorSurfaceSubtle()).
										Border(0.5, design.ColorBorder()).
										Gap(4).
										Children(func() {
											for _, cand := range fields {
												cf := cand
												sel := cf.ID == rule.PropID
												b := ui.ButtonBase(c.Key(fmt.Sprintf("srt-pick-%d-%s", ruleIdx, cf.ID))).
													Label("Select sort field: "+cf.Name).
													Height(24).Padding(0, 8).Radius(design.RadiusPill).
													Row().Gap(5).AlignItems(ui.Center).
													FocusRing(false).Cursor(ui.CursorPointer).
													OnClick(func() {
														next := append([]viewSortRule(nil), sortRules...)
														if ruleIdx >= 0 && ruleIdx < len(next) {
															next[ruleIdx].PropID = cf.ID
															cs.sortSubPickerIdx = -1
															a.saveViewSortRules(db, activeView, next)
														}
													})
												if sel {
													b.Background(design.ColorBrandAccentSoft())
												} else if b.Hovered() {
													b.Background(design.ColorWashHover())
												}
												b.Children(func() {
													design.Icon(c, cf.Icon, 11.5, design.ColorMutedForeground())
													ui.Text(c, cf.Name).Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
												})
											}
										})
								})
							})
						}
					}

					design.Separator(c)
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						design.GhostButton("srt-add-rule").
							Size(design.ButtonXs).
							Icon("plus").
							Label("Add sort").
							OnClick(func() {
								addSortForField(pickNextSortField())
							}).
							Render(c).
							Label("Add sort")

						if len(sortRules) > 0 {
							design.GhostButton("srt-clear-all").
								Size(design.ButtonXs).
								Icon("x").
								Label("Clear sort").
								OnClick(func() {
									cs.sortSubPickerIdx = -1
									a.clearViewSorts(db, activeView)
								}).
								Render(c).
								Label("Clear sort")
						}
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Schema-Agnostic Floating Batch Bar (ZERO hardcoded field values!) ---

func (a *App) renderCollectionBatchBar(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	count := len(cs.selectedRows)
	if count == 0 {
		return
	}
	pillR := design.SurfaceRadiusPopover()
	btnR := design.InnerRadius(pillR, 6)

	bar := ui.Row(c).Key("col-batch-bar").
		Padding(6, 10).
		Gap(6).
		AlignItems(ui.Center).
		Transition(design.WithMotion(c, design.TransitionBatchBar()))
	design.ApplyLiquidGlass(c, bar, design.GlassPopover, pillR)
	bar.Children(func() {
		design.InRaised(func() {
			ui.Text(c, fmt.Sprintf("%d selected", count)).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(600).
				TextColor(design.ColorForeground()).
				Padding(0, 6).
				SingleLine()

			design.ButtonGroupSeparator(c)

			var editPropBtn ui.Element
			editPropBtn = design.OutlineButton("col-batch-edit-prop").
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("pencil").
				Label("Edit property").
				Tooltip("Edit property or #Tags for selected records").
				OnClick(func() {
					was := cs.batchEditOpen
					a.closeCollectionPopovers()
					if !was {
						cs.batchEditOpen = true
						cs.batchEditPropID = ""
						cs.batchEditValue = ""
						cs.batchEditMultiIDs = nil
						cs.batchEditRect = editPropBtn.Bounds()
					}
				}).
				Render(c)

			design.GhostButton("col-batch-dup").
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("copy").
				Tooltip("Duplicate").
				OnClick(func() {
					a.batchDuplicateCollectionRows()
				}).
				Render(c).
				Label("Duplicate")

			design.DestructiveButton("col-batch-del").
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("trash-2").
				Label("Move to Trash").
				Tooltip("Move to Trash").
				OnClick(func() {
					a.batchDeleteCollectionRows()
				}).
				Render(c)

			design.ButtonGroupSeparator(c)

			design.GhostButton("col-batch-clear").
				Size(design.ButtonXs).
				Radius(btnR).
				Icon("x").
				Tooltip("Cancel").
				OnClick(func() {
					clear(cs.selectedRows)
					cs.batchEditOpen = false
					a.st.Invalidate()
				}).
				Render(c).
				Label("Cancel")
		})
	})
	_ = db
}

func (a *App) renderBatchEditPropertyPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	if !cs.batchEditOpen || len(cs.selectedRows) == 0 {
		return
	}
	editableProps := editableBatchProps(props)
	count := len(cs.selectedRows)
	popW := float32(256)
	popEstH := float32(280)
	for i := range editableProps {
		if editableProps[i].ID == cs.batchEditPropID && editableProps[i].Type == "date" {
			popW = 264
			popEstH = 340
			break
		}
	}
	left, top, fitH, _ := placePopover(c, cs.batchEditRect, design.AlignStart, popW, popEstH, 380)

	ui.Overlay(c, func() {
		design.NewPopover("col-batch-edit-pop").
			Padded().
			Width(popW).
			Fit(fitH).
			OnClickOutside(func() {
				cs.batchEditOpen = false
				cs.batchEditPropID = ""
				cs.batchEditMultiIDs = nil
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Step 1: Dynamically list THIS Collection's editable custom properties + global #Tags
					if cs.batchEditPropID == "" {
						ui.Text(c, "Select property to edit").Font(theme.UIFamily()).FontSize(11.5).FontWeight(600).TextColor(design.ColorMutedForeground())
						for _, p := range editableProps {
							prop := p
							design.NewMenuItem("be-pick-" + prop.ID).
								Icon(propTypeIcon(prop.Type)).
								Label(prop.Name).
								Submenu(true).
								OnClick(func() {
									cs.batchEditPropID = prop.ID
									cs.batchEditValue = ""
									cs.batchEditMultiIDs = nil
									if prop.Type == "date" {
										now := time.Now()
										cs.batchDateYear = now.Year()
										cs.batchDateMonth = now.Month()
									}
									a.st.Invalidate()
								}).
								Render(c).
								Label("Batch edit: " + prop.Name)
						}
						if len(editableProps) > 0 {
							design.Separator(c)
						}
						design.NewMenuItem("be-pick-" + viewSysPropTags).
							Icon("hash").
							Label("Tags").
							Submenu(true).
							OnClick(func() {
								cs.batchEditPropID = viewSysPropTags
								cs.batchEditValue = ""
								cs.batchEditMultiIDs = nil
								a.st.Invalidate()
							}).
							Render(c).
							Label("Batch edit: Tags")
						return
					}

					// Step 2 (Global #Tags batch add / remove / clear with ToastUndo)
					if cs.batchEditPropID == viewSysPropTags {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
							design.GhostButton("be-back").
								Size(design.ButtonXs).
								Icon("chevron-left").
								Tooltip("Back").
								OnClick(func() {
									cs.batchEditPropID = ""
									cs.batchEditValue = ""
									a.st.Invalidate()
								}).
								Render(c).
								Label("Back to properties")
							ui.Text(c, "Edit #Tags").
								Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
						})
						design.TextField(c, "be-tags-input", &cs.batchEditValue, "Tag name (e.g. urgent)…",
							design.WithFieldSize(design.FieldSm),
							design.WithOnSubmit(func(string) {
								if strings.TrimSpace(cs.batchEditValue) != "" {
									a.applyBatchGlobalTags("add", cs.batchEditValue)
								}
							}),
						)
						snap := a.st.Snapshot()
						tagSeen := make(map[string]bool)
						var knownTags []string
						for _, n := range snap.Notes {
							for _, t := range n.Tags {
								if !tagSeen[t] {
									tagSeen[t] = true
									knownTags = append(knownTags, t)
								}
							}
						}
						sort.Strings(knownTags)
						if len(knownTags) > 10 {
							knownTags = knownTags[:10]
						}
						if len(knownTags) > 0 {
							ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
								for _, kt := range knownTags {
									tagVal := kt
									bg, fg, _ := a.resolveTagColors(snap, tagVal)
									pill := ui.ButtonBase(c.Key("be-tag-sug-"+tagVal)).
										Label("Pick tag: "+tagVal).
										Height(21).Padding(0, 7).Radius(design.RadiusPill).
										Background(bg).
										Row().Center().FocusRing(false).Cursor(ui.CursorPointer).
										OnClick(func() {
											cs.batchEditValue = tagVal
											a.st.Invalidate()
										})
									pill.Children(func() {
										ui.Text(c, "#"+tagVal).Font(theme.UIFamily()).FontSize(10.5).FontWeight(500).TextColor(fg).SingleLine()
									})
								}
							})
						}
						hasTagInput := strings.TrimSpace(cs.batchEditValue) != ""
						ui.Row(c).FillWidth().Gap(6).Children(func() {
							design.PrimaryButton("be-tags-add").
								Size(design.ButtonXs).
								Label("Add").
								Disabled(!hasTagInput).
								OnClick(func() { a.applyBatchGlobalTags("add", cs.batchEditValue) }).
								Render(c).Grow(1).Basis(0)
							design.OutlineButton("be-tags-remove").
								Size(design.ButtonXs).
								Label("Remove").
								Disabled(!hasTagInput).
								OnClick(func() { a.applyBatchGlobalTags("remove", cs.batchEditValue) }).
								Render(c).Grow(1).Basis(0)
						})
						design.GhostButton("be-tags-clear").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("Clear all tags (%d)", count)).
							OnClick(func() { a.applyBatchGlobalTags("clear", "") }).
							Render(c).FillWidth()
						return
					}

					// Step 2: Type-appropriate value editor for the chosen property
					var prop *model.PropertyDefinition
					for i := range editableProps {
						if editableProps[i].ID == cs.batchEditPropID {
							prop = &editableProps[i]
							break
						}
					}
					if prop == nil {
						cs.batchEditPropID = ""
						return
					}
					propCopy := *prop

					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
						design.GhostButton("be-back").
							Size(design.ButtonXs).
							Icon("chevron-left").
							Tooltip("Back").
							OnClick(func() {
								cs.batchEditPropID = ""
								cs.batchEditMultiIDs = nil
								a.st.Invalidate()
							}).
							Render(c).
							Label("Back to properties")
						ui.Text(c, fmt.Sprintf("Set %s", propCopy.Name)).
							Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
					})

					switch propCopy.Type {
					case "select", "status":
						opts := a.cachedPropOptions(db.ID, propCopy)
						if len(opts) == 0 {
							ui.Column(c).FillWidth().Padding(8, 6).Gap(6).AlignItems(ui.Start).Children(func() {
								design.MutedLabel(c, "No options yet.")
								design.GhostButton("be-opt-edit-prop").
									Size(design.ButtonXs).
									Icon("pencil").
									Label("Edit property").
									OnClick(func() {
										anchor := cs.batchEditRect
										cs.batchEditOpen = false
										cs.batchEditPropID = ""
										a.openEditPropertyPopover(db.ID, propCopy, anchor)
									}).
									Render(c)
							})
						}
						for _, o := range opts {
							opt := o
							rowBtn := ui.ButtonBase(c.Key("be-opt-"+opt.ID)).
								Label("Set to: "+opt.Label).
								FillWidth().Height(28).Padding(0, 6).Radius(6).
								Row().AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorPointer).
								OnClick(func() {
									a.applyBatchPropertyValue(propCopy, opt.ID, false)
								})
							if rowBtn.Hovered() {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								renderSemanticPill(c, opt.Label, opt.Color)
							})
						}
						design.GhostButton("be-opt-clear").
							Size(design.ButtonXs).
							Label("Clear property").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
							Render(c).FillWidth()

					case "multi_select":
						opts := a.cachedPropOptions(db.ID, propCopy)
						if len(opts) == 0 {
							ui.Column(c).FillWidth().Padding(8, 6).Gap(6).AlignItems(ui.Start).Children(func() {
								design.MutedLabel(c, "No options yet.")
								design.GhostButton("be-ms-edit-prop").
									Size(design.ButtonXs).
									Icon("pencil").
									Label("Edit property").
									OnClick(func() {
										anchor := cs.batchEditRect
										cs.batchEditOpen = false
										cs.batchEditPropID = ""
										a.openEditPropertyPopover(db.ID, propCopy, anchor)
									}).
									Render(c)
							})
						}
						for _, o := range opts {
							opt := o
							checked := slices.Contains(cs.batchEditMultiIDs, opt.ID)
							rowBtn := ui.ButtonBase(c.Key("be-ms-opt-"+opt.ID)).
								Label("Toggle batch option: "+opt.Label).
								FillWidth().Height(28).Padding(0, 6).Radius(6).
								Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorPointer).
								OnClick(func() {
									if slices.Contains(cs.batchEditMultiIDs, opt.ID) {
										next := make([]string, 0, len(cs.batchEditMultiIDs))
										for _, id := range cs.batchEditMultiIDs {
											if id != opt.ID {
												next = append(next, id)
											}
										}
										cs.batchEditMultiIDs = next
									} else {
										cs.batchEditMultiIDs = append(cs.batchEditMultiIDs, opt.ID)
									}
									a.st.Invalidate()
								})
							if rowBtn.Hovered() || checked {
								rowBtn.Background(design.ColorWashHover())
							}
							rowBtn.Children(func() {
								renderSemanticPill(c, opt.Label, opt.Color)
								if checked {
									design.Icon(c, "check", 13, design.ColorBrandAccent())
								}
							})
						}
						design.PrimaryButton("be-ms-apply").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("Apply to %d", count)).
							OnClick(func() { a.applyBatchMultiSelectValue(propCopy, cs.batchEditMultiIDs) }).
							Render(c).FillWidth()
						design.GhostButton("be-opt-clear").
							Size(design.ButtonXs).
							Label("Clear property").
							OnClick(func() { a.applyBatchMultiSelectValue(propCopy, nil) }).
							Render(c).FillWidth()

					case "date":
						now := time.Now()
						if cs.batchDateYear <= 0 || cs.batchDateMonth < time.January || cs.batchDateMonth > time.December {
							cs.batchDateYear = now.Year()
							cs.batchDateMonth = now.Month()
						}
						todayISO := now.Format("2006-01-02")
						tomorrowISO := now.AddDate(0, 0, 1).Format("2006-01-02")

						// Quick shortcuts: Today, Tomorrow, Clear
						ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
							design.OutlineButton("be-date-today").
								Size(design.ButtonXs).
								Label("Today").
								OnClick(func() { a.applyBatchPropertyValue(propCopy, todayISO, false) }).
								Render(c).Grow(1)
							design.OutlineButton("be-date-tomorrow").
								Size(design.ButtonXs).
								Label("Tomorrow").
								OnClick(func() { a.applyBatchPropertyValue(propCopy, tomorrowISO, false) }).
								Render(c).Grow(1)
							design.GhostButton("be-date-clear").
								Size(design.ButtonXs).
								Label("Clear").
								OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
								Render(c)
						})

						// Month navigation header
						year, month := cs.batchDateYear, cs.batchDateMonth
						ui.Row(c).FillWidth().Height(24).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							design.GhostButton("be-date-prev").
								Size(design.ButtonXs).
								Width(24).Height(24).PaddingX(0).
								Icon("chevron-left").
								Tooltip("Previous month").
								OnClick(func() {
									prev := time.Date(year, month, 1, 0, 0, 0, 0, time.Local).AddDate(0, -1, 0)
									cs.batchDateYear = prev.Year()
									cs.batchDateMonth = prev.Month()
									a.st.Invalidate()
								}).
								Render(c).
								Label("Previous month")

							ui.Text(c, fmt.Sprintf("%s %d", month.String(), year)).
								Font(theme.UIFamily()).
								FontSize(12).
								FontWeight(600).
								TextColor(design.ColorForeground()).
								SingleLine()

							design.GhostButton("be-date-next").
								Size(design.ButtonXs).
								Width(24).Height(24).PaddingX(0).
								Icon("chevron-right").
								Tooltip("Next month").
								OnClick(func() {
									next := time.Date(year, month, 1, 0, 0, 0, 0, time.Local).AddDate(0, 1, 0)
									cs.batchDateYear = next.Year()
									cs.batchDateMonth = next.Month()
									a.st.Invalidate()
								}).
								Render(c).
								Label("Next month")
						})

						// Weekday header
						ui.Row(c).FillWidth().Height(18).AlignItems(ui.Center).Children(func() {
							for _, wd := range []string{"Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"} {
								ui.Box(c).Grow(1).Shrink(1).Basis(0).Center().Children(func() {
									ui.Text(c, wd).
										Font(theme.UIFamily()).
										FontSize(10).
										FontWeight(600).
										TextColor(design.ColorMutedForeground()).
										SingleLine()
								})
							}
						})

						// Interactive 7-column calendar day grid
						firstOfMonth := time.Date(year, month, 1, 0, 0, 0, 0, time.Local)
						startWeekday := int(firstOfMonth.Weekday())
						daysInMonth := time.Date(year, month+1, 0, 0, 0, 0, 0, time.Local).Day()
						numWeeks := (startWeekday + daysInMonth + 6) / 7
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							for wk := 0; wk < numWeeks; wk++ {
								ui.Row(c).FillWidth().Gap(2).Children(func() {
									for col := 0; col < 7; col++ {
										cellIdx := wk*7 + col
										dayNum := cellIdx - startWeekday + 1
										if dayNum < 1 || dayNum > daysInMonth {
											ui.Box(c).Grow(1).Shrink(1).Basis(0).Height(26)
											continue
										}
										dayISO := fmt.Sprintf("%04d-%02d-%02d", year, int(month), dayNum)
										isToday := dayISO == todayISO
										dayBtn := ui.ButtonBase(c.Key("be-date-day-" + dayISO)).
											Label("Set date " + dayISO).
											Grow(1).Shrink(1).Basis(0).Height(26).
											Radius(6).
											Center().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												a.applyBatchPropertyValue(propCopy, dayISO, false)
											})
										fg := design.ColorForeground()
										weight := 400
										if isToday {
											dayBtn.Border(1, design.ColorBrandAccent())
											fg = design.ColorBrandAccent()
											weight = 600
										}
										if dayBtn.Hovered() {
											dayBtn.Background(design.ColorBrandAccentSoft())
											fg = design.ColorBrandAccent()
										}
										dayBtn.Children(func() {
											ui.Text(c, strconv.Itoa(dayNum)).
												Font(theme.UIFamily()).
												FontSize(11.5).
												FontWeight(weight).
												TextColor(fg).
												SingleLine()
										})
									}
								})
							}
						})

					case "checkbox":
						design.OutlineButton("be-cb-true").
							Size(design.ButtonXs).
							Icon("check").
							Label("Check all").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", true) }).
							Render(c).FillWidth()
						design.OutlineButton("be-cb-false").
							Size(design.ButtonXs).
							Icon("x").
							Label("Uncheck all").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
							Render(c).FillWidth()

					default:
						bePH := placeholderForPropType(propCopy.Type)
						if bePH == "" && propCopy.Type == "number" {
							bePH = "Enter number…"
						}
						design.TextField(c, "be-val-input", &cs.batchEditValue, bePH,
							design.WithFieldSize(design.FieldSm),
							design.WithOnSubmit(func(v string) { a.applyBatchPropertyValue(propCopy, v, false) }),
						)
						design.PrimaryButton("be-val-apply").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("Apply to %d", count)).
							OnClick(func() { a.applyBatchPropertyValue(propCopy, cs.batchEditValue, false) }).
							Render(c).FillWidth()
					}
				})
				if c.Shortcut(0, ui.KeyEscape) {
					if cs.batchEditPropID != "" {
						cs.batchEditPropID = ""
						cs.batchEditValue = ""
						cs.batchEditMultiIDs = nil
					} else {
						cs.batchEditOpen = false
					}
					a.st.Invalidate()
				}
			}).
			Modal().
			Absolute().Left(left).Top(top)
	})
}

type batchPropPrevSnapshot struct {
	noteID    string
	valueType string
	prevJSON  string
}

func snapshotBatchPropValues(snap state.WorkspaceSnapshot, rowIDs map[string]bool, prop model.PropertyDefinition) map[string]batchPropPrevSnapshot {
	out := make(map[string]batchPropPrevSnapshot, len(rowIDs))
	defaultEmpty := encodeCellValueJSON(prop.Type, "", false)
	if prop.Type == "multi_select" {
		defaultEmpty = encodeMultiSelectJSON(nil)
	}
	for id := range rowIDs {
		out[id] = batchPropPrevSnapshot{
			noteID:    id,
			valueType: prop.Type,
			prevJSON:  defaultEmpty,
		}
	}
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil || pv.PropertyID != prop.ID || !rowIDs[pv.NoteID] {
			continue
		}
		vt := pv.ValueType
		if vt == "" {
			vt = prop.Type
		}
		out[pv.NoteID] = batchPropPrevSnapshot{
			noteID:    pv.NoteID,
			valueType: vt,
			prevJSON:  pv.ValueJSON,
		}
	}
	return out
}

func (a *App) restoreBatchPropSnapshots(prop model.PropertyDefinition, prevs []batchPropPrevSnapshot) {
	ops := a.st.NoteOps()
	if ops == nil || len(prevs) == 0 {
		return
	}
	ctx := context.Background()
	patched := make([]model.NotePropertyValue, 0, len(prevs))
	failed := 0
	var lastErr error
	for _, ps := range prevs {
		vj := ps.prevJSON
		pv, err := ops.SetNotePropertyValue(ctx, ps.noteID, prop.ID, noteops.SetPropertyValueInput{
			ValueType: ps.valueType,
			ValueJSON: &vj,
		})
		if err != nil {
			failed++
			lastErr = err
			continue
		}
		if pv != nil {
			patched = append(patched, *pv)
		}
	}
	if len(patched) > 0 {
		a.st.PatchNotePropertyValues(patched...)
	} else {
		_ = a.st.Refresh(ctx)
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Restored %s; %d failed", prop.Name, failed), lastErr.Error())
	} else {
		a.ToastSuccess(fmt.Sprintf("Reverted %s on %s", prop.Name, formatItemCount(len(prevs))))
	}
}

func (a *App) applyBatchGlobalTags(mode, rawInput string) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	var tokens []string
	if mode != "clear" {
		tokens = parseTagInputTokens(rawInput)
		if len(tokens) == 0 {
			return
		}
	}
	type prevTagsSnap struct {
		noteID string
		tags   []string
	}
	ctx := context.Background()
	noteIDs := make([]string, 0, len(cs.selectedRows))
	for rowID := range cs.selectedRows {
		noteIDs = append(noteIDs, rowID)
	}
	sort.Strings(noteIDs)
	prevs := make([]prevTagsSnap, 0, len(noteIDs))
	allFound := true
	var clearRemove []string
	var clearSeen map[string]struct{}
	if mode == "clear" {
		clearSeen = make(map[string]struct{})
	}
	for _, rowID := range noteIDs {
		var orig []string
		if sum, ok := a.st.FindNoteAny(rowID); ok {
			orig = append([]string(nil), sum.Tags...)
			if mode == "clear" {
				for _, t := range orig {
					if _, dup := clearSeen[t]; !dup {
						clearSeen[t] = struct{}{}
						clearRemove = append(clearRemove, t)
					}
				}
			}
		} else {
			allFound = false
		}
		prevs = append(prevs, prevTagsSnap{noteID: rowID, tags: orig})
	}
	var (
		updated int
		failed  int
		lastErr error
	)
	switch mode {
	case "add":
		updated, lastErr = ops.BatchUpdateNoteTags(ctx, noteIDs, tokens, nil)
		if lastErr != nil {
			failed = len(noteIDs)
		}
	case "remove":
		updated, lastErr = ops.BatchUpdateNoteTags(ctx, noteIDs, nil, tokens)
		if lastErr != nil {
			failed = len(noteIDs)
		}
	case "clear":
		if allFound {
			if len(clearRemove) > 0 {
				updated, lastErr = ops.BatchUpdateNoteTags(ctx, noteIDs, nil, clearRemove)
				if lastErr != nil {
					failed = len(noteIDs)
				}
			}
		} else {
			prevs = prevs[:0]
			for _, rowID := range noteIDs {
				var orig []string
				if sum, ok := a.st.FindNoteAny(rowID); ok {
					orig = append([]string(nil), sum.Tags...)
				}
				empty := []string{}
				if _, err := ops.UpdateNote(ctx, rowID, noteops.UpdateNoteInput{Tags: &empty}); err != nil {
					failed++
					lastErr = err
					continue
				}
				updated++
				prevs = append(prevs, prevTagsSnap{noteID: rowID, tags: orig})
			}
		}
	default:
		return
	}
	if updated == 0 && failed > 0 {
		a.ToastError("Failed to update tags", lastErr.Error())
		return
	}
	selectedSet := make(map[string]struct{}, len(noteIDs))
	for _, id := range noteIDs {
		selectedSet[id] = struct{}{}
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	cs.batchEditValue = ""
	_ = a.st.Refresh(ctx)
	a.mu.Lock()
	var activeID string
	if a.activeNote != nil {
		if _, touched := selectedSet[a.activeNote.ID]; touched {
			activeID = a.activeNote.ID
		}
	}
	a.mu.Unlock()
	if activeID != "" {
		if sum, ok := a.st.FindNoteAny(activeID); ok {
			a.mu.Lock()
			if a.activeNote != nil && a.activeNote.ID == activeID {
				a.activeNote.Tags = append([]string(nil), sum.Tags...)
			}
			a.mu.Unlock()
		}
	}
	msg := fmt.Sprintf("Updated tags on %s", formatItemCount(updated))
	if mode == "clear" {
		msg = fmt.Sprintf("Cleared tags on %s", formatItemCount(updated))
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("%s; %d failed", msg, failed), lastErr.Error())
		return
	}
	if updated > 0 {
		prevsCopy := append([]prevTagsSnap(nil), prevs...)
		a.ToastUndo(msg, func() {
			for _, ps := range prevsCopy {
				tagsCopy := append([]string(nil), ps.tags...)
				if tagsCopy == nil {
					tagsCopy = []string{}
				}
				if res, err := ops.UpdateNote(context.Background(), ps.noteID, noteops.UpdateNoteInput{Tags: &tagsCopy}); err == nil && res != nil {
					a.mu.Lock()
					if a.activeNote != nil && a.activeNote.ID == ps.noteID {
						a.activeNote.Tags = append([]string(nil), res.Tags...)
					}
					a.mu.Unlock()
				}
			}
			_ = a.st.Refresh(context.Background())
		})
	}
}

func (a *App) applyBatchMultiSelectValue(prop model.PropertyDefinition, ids []string) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	prevByRow := snapshotBatchPropValues(a.st.Snapshot(), cs.selectedRows, prop)
	vj := encodeMultiSelectJSON(ids)
	noteIDs := make([]string, 0, len(cs.selectedRows))
	for rowID := range cs.selectedRows {
		noteIDs = append(noteIDs, rowID)
	}
	sort.Strings(noteIDs)
	dbID := ""
	if prop.DatabaseID != nil {
		dbID = strings.TrimSpace(*prop.DatabaseID)
	}
	if dbID == "" && len(noteIDs) > 0 {
		if sum, ok := a.st.FindNoteAny(noteIDs[0]); ok && sum.DatabaseID != nil {
			dbID = strings.TrimSpace(*sum.DatabaseID)
		}
	}
	updated := 0
	failed := 0
	var (
		lastErr      error
		postSeq      uint64
		patched      []model.NotePropertyValue
		changedPrevs []batchPropPrevSnapshot
	)
	if dbID != "" {
		res, err := ops.BatchSetNotePropertyValue(context.Background(), dbID, noteIDs, prop.ID, json.RawMessage(vj))
		postSeq = a.currentBrokerSeq()
		if err != nil {
			a.ToastError("Failed to update "+prop.Name, err.Error())
			return
		}
		patched = res
		updated = len(res)
		changedPrevs = make([]batchPropPrevSnapshot, 0, len(noteIDs))
		for _, rowID := range noteIDs {
			changedPrevs = append(changedPrevs, prevByRow[rowID])
		}
	} else {
		patched = make([]model.NotePropertyValue, 0, len(noteIDs))
		changedPrevs = make([]batchPropPrevSnapshot, 0, len(noteIDs))
		for _, rowID := range noteIDs {
			pv, err := ops.SetNotePropertyValue(context.Background(), rowID, prop.ID, noteops.SetPropertyValueInput{
				ValueType: "multi_select",
				ValueJSON: &vj,
			})
			if err != nil {
				failed++
				lastErr = err
				continue
			}
			updated++
			changedPrevs = append(changedPrevs, prevByRow[rowID])
			if pv != nil {
				patched = append(patched, *pv)
			}
		}
		postSeq = a.currentBrokerSeq()
	}
	if updated == 0 && failed > 0 {
		a.ToastError("Failed to update "+prop.Name, lastErr.Error())
		return
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	cs.batchEditMultiIDs = nil
	if len(patched) > 0 {
		a.st.PatchNotePropertyValuesSeq(patched, postSeq)
	} else {
		_ = a.st.Refresh(context.Background())
	}
	actionVerb := "Updated"
	if len(ids) == 0 {
		actionVerb = "Cleared"
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("%s %s on %s; %d failed", actionVerb, prop.Name, formatItemCount(updated), failed), lastErr.Error())
	} else if updated > 0 {
		propCopy := prop
		prevsCopy := changedPrevs
		a.ToastUndo(fmt.Sprintf("%s %s on %s", actionVerb, prop.Name, formatItemCount(updated)), func() {
			a.restoreBatchPropSnapshots(propCopy, prevsCopy)
		})
	}
}

func (a *App) applyBatchPropertyValue(prop model.PropertyDefinition, rawVal string, boolVal bool) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	vj, vErr := validateAndEncodeCellValueJSON(prop.Type, rawVal, boolVal)
	if vErr != nil {
		a.ToastError("Invalid number", vErr.Error())
		return
	}
	prevByRow := snapshotBatchPropValues(a.st.Snapshot(), cs.selectedRows, prop)
	noteIDs := make([]string, 0, len(cs.selectedRows))
	for rowID := range cs.selectedRows {
		noteIDs = append(noteIDs, rowID)
	}
	sort.Strings(noteIDs)
	dbID := ""
	if prop.DatabaseID != nil {
		dbID = strings.TrimSpace(*prop.DatabaseID)
	}
	if dbID == "" && len(noteIDs) > 0 {
		if sum, ok := a.st.FindNoteAny(noteIDs[0]); ok && sum.DatabaseID != nil {
			dbID = strings.TrimSpace(*sum.DatabaseID)
		}
	}
	updated := 0
	failed := 0
	var (
		lastErr      error
		postSeq      uint64
		patched      []model.NotePropertyValue
		changedPrevs []batchPropPrevSnapshot
	)
	if dbID != "" {
		res, err := ops.BatchSetNotePropertyValue(context.Background(), dbID, noteIDs, prop.ID, json.RawMessage(vj))
		postSeq = a.currentBrokerSeq()
		if err != nil {
			a.ToastError("Failed to update "+prop.Name, err.Error())
			return
		}
		patched = res
		updated = len(res)
		changedPrevs = make([]batchPropPrevSnapshot, 0, len(noteIDs))
		for _, rowID := range noteIDs {
			changedPrevs = append(changedPrevs, prevByRow[rowID])
		}
	} else {
		patched = make([]model.NotePropertyValue, 0, len(noteIDs))
		changedPrevs = make([]batchPropPrevSnapshot, 0, len(noteIDs))
		for _, rowID := range noteIDs {
			pv, err := ops.SetNotePropertyValue(context.Background(), rowID, prop.ID, noteops.SetPropertyValueInput{
				ValueType: prop.Type,
				ValueJSON: &vj,
			})
			if err != nil {
				failed++
				lastErr = err
				continue
			}
			updated++
			changedPrevs = append(changedPrevs, prevByRow[rowID])
			if pv != nil {
				patched = append(patched, *pv)
			}
		}
		postSeq = a.currentBrokerSeq()
	}
	if updated == 0 && failed > 0 {
		a.ToastError("Failed to update "+prop.Name, lastErr.Error())
		return
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	if len(patched) > 0 {
		a.st.PatchNotePropertyValuesSeq(patched, postSeq)
	} else {
		_ = a.st.Refresh(context.Background())
	}
	actionVerb := "Updated"
	if prop.Type != "checkbox" && strings.TrimSpace(rawVal) == "" {
		actionVerb = "Cleared"
	}
	if failed > 0 {
		a.ToastError(fmt.Sprintf("%s %s on %s; %d failed", actionVerb, prop.Name, formatItemCount(updated), failed), lastErr.Error())
	} else if updated > 0 {
		propCopy := prop
		prevsCopy := changedPrevs
		a.ToastUndo(fmt.Sprintf("%s %s on %s", actionVerb, prop.Name, formatItemCount(updated)), func() {
			a.restoreBatchPropSnapshots(propCopy, prevsCopy)
		})
	}
}

func (a *App) batchDuplicateCollectionRows() {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	ids := make([]string, 0, len(cs.selectedRows))
	for id := range cs.selectedRows {
		ids = append(ids, id)
	}
	copied := 0
	failed := 0
	var lastErr error
	for _, id := range ids {
		if _, err := ops.DuplicateNote(context.Background(), id); err != nil {
			failed++
			lastErr = err
			continue
		}
		copied++
		delete(cs.selectedRows, id)
	}
	if copied == 0 {
		if failed > 0 {
			a.ToastError("Failed to duplicate records", lastErr.Error())
		}
		return
	}
	if failed == 0 {
		clear(cs.selectedRows)
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Duplicated %s; %d failed", formatItemCount(copied), failed), lastErr.Error())
	} else {
		a.ToastSuccess(fmt.Sprintf("Duplicated %s", formatItemCount(copied)))
	}
}

func (a *App) batchDeleteCollectionRows() {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	ids := make([]string, 0, len(cs.selectedRows))
	for id := range cs.selectedRows {
		ids = append(ids, id)
	}
	var deletedIDs []string
	failed := 0
	var lastErr error
	for _, id := range ids {
		if _, err := ops.DeleteNote(context.Background(), id, false); err != nil {
			failed++
			lastErr = err
			continue
		}
		deletedIDs = append(deletedIDs, id)
		delete(cs.selectedRows, id)
		if cs.peekNoteID == id {
			cs.peekNoteID = ""
			cs.peekDBID = ""
			cs.peekLoadedID = ""
			cs.peekLoadFailedID = ""
			cs.peekDirty = false
		}
	}
	if len(deletedIDs) == 0 {
		if failed > 0 {
			a.ToastError("Failed to move records to Trash", lastErr.Error())
		}
		return
	}
	if failed == 0 {
		clear(cs.selectedRows)
	}
	_ = a.st.Refresh(context.Background())
	if failed > 0 {
		a.ToastError(fmt.Sprintf("Moved %s to Trash; %d failed", formatItemCount(len(deletedIDs)), failed), lastErr.Error())
	}
	restoreIDs := append([]string(nil), deletedIDs...)
	a.ToastUndo(fmt.Sprintf("Moved %s to Trash", formatItemCount(len(restoreIDs))), func() {
		restored := 0
		restoreFailed := 0
		var restoreErr error
		for _, rid := range restoreIDs {
			if _, err := ops.RestoreNote(context.Background(), rid); err != nil {
				restoreFailed++
				restoreErr = err
				continue
			}
			restored++
		}
		_ = a.st.Refresh(context.Background())
		if restoreFailed > 0 && restored == 0 {
			a.ToastError("Failed to restore records", restoreErr.Error())
		} else if restoreFailed > 0 {
			a.ToastError(fmt.Sprintf("Restored %s; %d failed", formatItemCount(restored), restoreFailed), restoreErr.Error())
		} else if restored > 0 {
			a.ToastSuccess(fmt.Sprintf("Restored %s", formatItemCount(restored)))
		}
	})
}

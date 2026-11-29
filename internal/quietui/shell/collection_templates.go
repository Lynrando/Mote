package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/editor"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const templateEditRowPrefix = "__tpl__:"

func templateEditRowKey(tplID string) string {
	return templateEditRowPrefix + tplID
}

func parseTemplateEditRowKey(rowID string) (string, bool) {
	if !strings.HasPrefix(rowID, templateEditRowPrefix) {
		return "", false
	}
	return strings.TrimPrefix(rowID, templateEditRowPrefix), true
}

func collectionTemplatesForDB(snap state.WorkspaceSnapshot, dbID string) []model.Template {
	var out []model.Template
	for _, tpl := range snap.Templates {
		if tpl.DeletedAt != nil {
			continue
		}
		if tpl.DatabaseID != nil && *tpl.DatabaseID == dbID {
			out = append(out, tpl)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func defaultCollectionTemplateForDB(snap state.WorkspaceSnapshot, dbID string) (model.Template, bool) {
	for _, tpl := range collectionTemplatesForDB(snap, dbID) {
		if tpl.IsDefault {
			return tpl, true
		}
	}
	return model.Template{}, false
}

func templateDraftsToPropValues(rowKey string, drafts map[string]model.TemplatePropertyDraft) map[string]model.NotePropertyValue {
	out := make(map[string]model.NotePropertyValue, len(drafts))
	for propID, draft := range drafts {
		out[propID] = model.NotePropertyValue{
			NoteID:     rowKey,
			PropertyID: propID,
			ValueType:  draft.ValueType,
			ValueJSON:  draft.ValueJSON,
		}
	}
	return out
}

// --- Split "+ New | ▾" Button (Collection Toolbar & Embedded Collection) ---

func (a *App) renderCollectionNewSplitButton(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	newBtnR float32,
) {
	cs := a.colState()
	g := design.GeoOf()
	h := g.ButtonSmH
	fg := design.ColorBrandAccentForeground()
	defaultTpl, hasDefault := defaultCollectionTemplateForDB(snap, db.ID)
	primaryTip := "Create record"
	if hasDefault && strings.TrimSpace(defaultTpl.Name) != "" {
		primaryTip = fmt.Sprintf("New from %q", defaultTpl.Name)
	}
	menuOpen := cs.tplMenuOpen && cs.tplMenuDBID == db.ID && cs.tplMenuBlockID == ""

	var splitWrap ui.Element
	splitWrap = ui.Row(c).Key("col-new-split-"+db.ID).
		AlignItems(ui.Center).
		Radius(newBtnR).
		Shrink(0).
		Clip()
	if theme.IsGlassSurface() {
		design.ApplyShadows(splitWrap, design.ShadowXs())
	}
	splitWrap.Children(func() {
		// Left primary half: "+ New" (creates from Default template if set, else blank record)
		primaryBtn := ui.ButtonBase(c.Key("col-new-record-btn")).
			Label("Create record").
			Tooltip(primaryTip).
			Height(h).
			Padding(0, 9, 0, 10).
			Radius(newBtnR, 0, 0, newBtnR).
			Row().Gap(4).AlignItems(ui.Center).Justify(ui.Center).
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				a.closeCollectionPopovers()
				a.createCollectionRecordFromView(db.ID, props, activeView, "", "")
			})
		if primaryBtn.Hovered() {
			primaryBtn.Background(design.ColorBrandAccentHover())
		} else {
			primaryBtn.Background(design.ColorBrandAccent())
		}
		if primaryBtn.Pressed() {
			cs.peekTriggerPressed = true
		}
		primaryBtn.Children(func() {
			design.Icon(c, "plus", 14, fg)
			ui.Text(c, "New").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(g.Text).
				FontWeight(500).
				TextColor(fg)
		})

		// Crisp 1px divider separating primary "+ New" from template dropdown trigger "▾"
		ui.Box(c).Width(1).Height(h).Background(ui.RGBA(255, 255, 255, 58))

		// Right chevron half: "▾" opens anchored Collection Templates Popover
		chevBtn := ui.ButtonBase(c.Key("col-new-templates-btn")).
			Label("Collection templates").
			Tooltip("Templates").
			Width(26).
			Height(h).
			Radius(0, newBtnR, newBtnR, 0).
			Center().
			FocusRing(false).
			Cursor(ui.CursorPointer).
			Transition(design.WithMotion(c, design.TransitionColors())).
			OnClick(func() {
				was := cs.tplMenuOpen && cs.tplMenuDBID == db.ID && cs.tplMenuBlockID == ""
				a.closeCollectionPopovers()
				if !was {
					cs.tplMenuOpen = true
					cs.tplMenuDBID = db.ID
					cs.tplMenuBlockID = ""
					cs.tplMenuActionTplID = ""
					cs.tplMenuRect = splitWrap.Bounds()
					a.st.Invalidate()
				}
			})
		if chevBtn.Hovered() || menuOpen {
			chevBtn.Background(design.ColorBrandAccentHover())
		} else {
			chevBtn.Background(design.ColorBrandAccent())
		}
		if chevBtn.Pressed() {
			cs.peekTriggerPressed = true
		}
		chevBtn.Children(func() {
			design.Icon(c, "chevron-down", 13, fg)
		})
	})
}

func (a *App) renderEmbeddedCollectionNewSplit(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	blockID string,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	defaultTpl, hasDefault := defaultCollectionTemplateForDB(snap, db.ID)
	primaryTip := "New record"
	if hasDefault && strings.TrimSpace(defaultTpl.Name) != "" {
		primaryTip = fmt.Sprintf("New from %q", defaultTpl.Name)
	}
	menuOpen := cs.tplMenuOpen && cs.tplMenuDBID == db.ID && cs.tplMenuBlockID == blockID

	var wrap ui.Element
	wrap = ui.Row(c).Key("embed-new-split-"+blockID).AlignItems(ui.Center).Gap(1).Shrink(0)
	wrap.Children(func() {
		newEmbedBtn := design.GhostButton("embed-new-"+blockID).
			Size(design.ButtonXs).
			Icon("plus").
			Tooltip(primaryTip).
			OnClick(func() {
				a.closeCollectionPopovers()
				a.createCollectionRecordFromView(db.ID, props, activeView, "", "")
			}).
			Render(c).
			Label("New embedded record")
		if newEmbedBtn.Pressed() {
			cs.peekTriggerPressed = true
		}

		tplEmbedBtn := design.GhostButton("embed-tpl-menu-"+blockID).
			Size(design.ButtonXs).
			Width(22).
			Icon("chevron-down").
			Tooltip("Templates").
			Selected(menuOpen).
			OnClick(func() {
				was := cs.tplMenuOpen && cs.tplMenuDBID == db.ID && cs.tplMenuBlockID == blockID
				a.closeCollectionPopovers()
				if !was {
					cs.tplMenuOpen = true
					cs.tplMenuDBID = db.ID
					cs.tplMenuBlockID = blockID
					cs.tplMenuActionTplID = ""
					cs.tplMenuRect = wrap.Bounds()
					a.st.Invalidate()
				}
			}).
			Render(c).
			Label("Embedded templates")
		if tplEmbedBtn.Pressed() {
			cs.peekTriggerPressed = true
		}
	})
}

// --- Anchored Notion-Style Templates Popover ---

func (a *App) renderCollectionTemplatesPopover(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	blockID string,
) {
	cs := a.colState()
	if !cs.tplMenuOpen || cs.tplMenuDBID != db.ID || cs.tplMenuBlockID != blockID {
		return
	}

	templates := collectionTemplatesForDB(snap, db.ID)
	popW := float32(284)
	estH := float32(130 + len(templates)*36)
	if cs.tplMenuActionTplID != "" {
		estH += 126
	}
	if estH > 440 {
		estH = 440
	}
	left, top, fitH, _ := placePopover(c, cs.tplMenuRect, design.AlignEnd, popW, estH, 440)
	closeMenu := func() {
		cs.tplMenuOpen = false
		cs.tplMenuDBID = ""
		cs.tplMenuBlockID = ""
		cs.tplMenuActionTplID = ""
	}

	ui.Overlay(c, func() {
		design.NewPopover("col-templates-pop").
			Padded().
			Width(popW).
			Fit(fitH).
			OnClickOutside(func() {
				closeMenu()
				a.st.Invalidate()
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					// Popover Header
					ui.Row(c).FillWidth().Padding(2, 6, 4, 6).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						ui.Text(c, "Templates").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(11).
							FontWeight(600).
							TextColor(design.ColorMutedForeground())
						if len(templates) > 0 {
							ui.Text(c, fmt.Sprintf("%d", len(templates))).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(10.5).
								TextColor(design.ColorPlaceholder())
						}
					})

					if len(templates) == 0 {
						ui.Column(c).FillWidth().Padding(8, 6).Children(func() {
							ui.Text(c, "No templates yet.").
								Font(theme.UIFamily()).
								FontSize(11.5).
								TextColor(design.ColorMutedForeground())
						})
					} else {
						rowR := design.InnerRadius(design.SurfaceRadiusPopover(), 6)
						for _, t := range templates {
							tpl := t
							actionsOpen := cs.tplMenuActionTplID == tpl.ID
							tplName := strings.TrimSpace(tpl.Name)
							if tplName == "" {
								tplName = "Untitled"
							}

							ui.Column(c).Key("col-tpl-item-"+tpl.ID).FillWidth().Gap(2).Children(func() {
								rowBox := ui.Row(c).
									FillWidth().
									Height(30).
									Padding(0, 4, 0, 6).
									Gap(4).
									AlignItems(ui.Center).
									Radius(rowR)
								if rowBox.Hovered() || actionsOpen {
									rowBox.Background(design.ColorWashHover())
								}
								rowBox.Children(func() {
									// Primary template click area -> instantiates new record and opens in Side-Peek
									useBtn := ui.ButtonBase(c.Key("col-tpl-use-"+tpl.ID)).
										Label("Template: "+tplName).
										Tooltip("Create record from "+tplName).
										Grow(1).Shrink(1).MinWidth(0).Height(28).
										Row().Gap(7).AlignItems(ui.Center).Justify(ui.Start).
										FocusRing(false).Cursor(ui.CursorPointer).
										OnClick(func() {
											closeMenu()
											a.instantiateCollectionTemplateFromView(db.ID, tpl.ID, props, activeView, "", "")
										})
									if useBtn.Pressed() {
										cs.peekTriggerPressed = true
									}
									useBtn.Children(func() {
										if icon := strings.TrimSpace(tpl.Icon); icon != "" {
											ui.Text(c, icon).SingleLine().Font(theme.UIFamily()).FontSize(13.5).TextColor(design.ColorForeground())
										} else {
											design.Icon(c, "file-text", 13.5, design.ColorMutedForeground())
										}
										ui.Text(c, tplName).
											SingleLine().
											Shrink(1).
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FontWeight(500).
											TextColor(design.ColorForeground())
										if tpl.IsDefault {
											ui.Row(c).
												Padding(1, 6).
												Radius(design.RadiusPill).
												Background(design.ColorBrandAccentSoft()).
												Shrink(0).
												Children(func() {
													ui.Text(c, "Default").
														SingleLine().
														Font(theme.UIFamily()).
														FontSize(10).
														FontWeight(600).
														TextColor(design.ColorBrandAccent())
												})
										}
									})

									// Trailing "..." button toggling quick actions (Edit / Duplicate / Set as default / Delete)
									moreBtn := ui.ButtonBase(c.Key("col-tpl-more-"+tpl.ID)).
										Label("Actions for "+tplName).
										Tooltip("Template options").
										Size(24, 24).
										Radius(6).
										Center().
										Shrink(0).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											if cs.tplMenuActionTplID == tpl.ID {
												cs.tplMenuActionTplID = ""
											} else {
												cs.tplMenuActionTplID = tpl.ID
											}
											a.st.Invalidate()
										})
									if moreBtn.Hovered() || actionsOpen {
										moreBtn.Background(design.ColorWashActive())
									}
									moreBtn.Children(func() {
										design.Icon(c, "ellipsis", 13, design.ColorMutedForeground())
									})
								})

								if actionsOpen {
									ui.Column(c).Key("col-tpl-actions-"+tpl.ID).
										FillWidth().
										Padding(4).
										Gap(1).
										Radius(8).
										Background(design.ColorSurfaceSubtle()).
										Border(0.5, design.ColorSurfaceRim()).
										Children(func() {
											renderTplAction := func(key, icon, label string, destructive bool, onClick func()) {
												fg := design.ColorForeground()
												iconCol := design.ColorMutedForeground()
												if destructive {
													fg = design.ColorDestructive()
													iconCol = design.ColorDestructive()
												}
												btn := ui.ButtonBase(c.Key(key)).
													Label(label).
													FillWidth().
													Height(26).
													Padding(0, 8).
													Radius(6).
													Row().Gap(7).AlignItems(ui.Center).Justify(ui.Start).
													FocusRing(false).
													Cursor(ui.CursorPointer).
													OnClick(onClick)
												if btn.Hovered() {
													if destructive {
														btn.Background(design.ColorDestructiveSoft())
													} else {
														btn.Background(design.ColorWashHover())
													}
												}
												if btn.Pressed() {
													cs.peekTriggerPressed = true
												}
												btn.Children(func() {
													design.Icon(c, icon, 12.5, iconCol)
													ui.Text(c, label).
														SingleLine().
														Font(theme.UIFamily()).
														FontSize(design.TextXS).
														TextColor(fg)
												})
											}

											renderTplAction("col-tpl-act-edit-"+tpl.ID, "pencil", "Edit", false, func() {
												closeMenu()
												a.openCollectionTemplateEditor(db.ID, tpl.ID, true)
											})
											renderTplAction("col-tpl-act-dup-"+tpl.ID, "copy", "Duplicate", false, func() {
												ops := a.st.NoteOps()
												if ops == nil {
													return
												}
												if _, err := ops.DuplicateCollectionTemplate(context.Background(), db.ID, tpl.ID); err != nil {
													a.ToastError("Failed to duplicate template", err.Error())
													return
												}
												cs.tplMenuActionTplID = ""
												_ = a.st.Refresh(context.Background())
												a.ToastSuccess("Template duplicated")
											})
											if tpl.IsDefault {
												renderTplAction("col-tpl-act-undef-"+tpl.ID, "check", "Remove default", false, func() {
													ops := a.st.NoteOps()
													if ops == nil {
														return
													}
													if _, err := ops.SetDefaultCollectionTemplate(context.Background(), db.ID, ""); err != nil {
														a.ToastError("Failed to clear default", err.Error())
														return
													}
													cs.tplMenuActionTplID = ""
													_ = a.st.Refresh(context.Background())
													a.ToastSuccess("Default template cleared")
												})
											} else {
												renderTplAction("col-tpl-act-def-"+tpl.ID, "star", "Set as default", false, func() {
													ops := a.st.NoteOps()
													if ops == nil {
														return
													}
													if _, err := ops.SetDefaultCollectionTemplate(context.Background(), db.ID, tpl.ID); err != nil {
														a.ToastError("Failed to set default template", err.Error())
														return
													}
													cs.tplMenuActionTplID = ""
													_ = a.st.Refresh(context.Background())
													a.ToastSuccess("Default template updated")
												})
											}
											renderTplAction("col-tpl-act-del-"+tpl.ID, "trash-2", "Delete", true, func() {
												ops := a.st.NoteOps()
												if ops == nil {
													return
												}
												snapTpl := tpl
												if detail, gErr := ops.GetCollectionTemplate(context.Background(), db.ID, tpl.ID); gErr == nil && detail != nil {
													snapTpl = detail.Template
												}
												snapContent := append(json.RawMessage(nil), snapTpl.ContentJSON...)
												snapTags := append([]string(nil), snapTpl.Tags...)
												snapProps := make(map[string]model.TemplatePropertyDraft, len(snapTpl.Properties))
												for k, v := range snapTpl.Properties {
													snapProps[k] = v
												}
												if _, err := ops.DeleteCollectionTemplate(context.Background(), db.ID, tpl.ID, false); err != nil {
													a.ToastError("Failed to delete template", err.Error())
													return
												}
												cs.tplMenuActionTplID = ""
												if cs.editingTemplateID == tpl.ID {
													cs.editingTemplateID = ""
													cs.tplEditDBID = ""
													cs.tplEditLoadedID = ""
												}
												_ = a.st.Refresh(context.Background())
												dbIDCopy := db.ID
												a.ToastUndo(fmt.Sprintf("Deleted %q template", tplName), func() {
													tagsCopy := append([]string(nil), snapTags...)
													propsCopy := make(map[string]model.TemplatePropertyDraft, len(snapProps))
													for k, v := range snapProps {
														propsCopy[k] = v
													}
													if _, err := ops.CreateCollectionTemplate(context.Background(), dbIDCopy, noteops.CreateCollectionTemplateInput{
														ID:           snapTpl.ID,
														Name:         snapTpl.Name,
														Icon:         snapTpl.Icon,
														Description:  snapTpl.Description,
														TitlePattern: snapTpl.TitlePattern,
														ContentJSON:  snapContent,
														Tags:         &tagsCopy,
														Properties:   &propsCopy,
														IsDefault:    snapTpl.IsDefault,
														SortOrder:    snapTpl.SortOrder,
													}); err != nil {
														a.ToastError("Failed to restore template", err.Error())
														return
													}
													_ = a.st.Refresh(context.Background())
													a.ToastSuccess("Template restored")
												})
											})
										})
								}
							})
						}
					}

					design.Separator(c)

					// "Blank record" action (always lets user bypass the Default template cleanly)
					rowR := design.InnerRadius(design.SurfaceRadiusPopover(), 6)
					blankBtn := ui.ButtonBase(c.Key("col-tpl-blank")).
						Label("Blank record").
						FillWidth().Height(28).Padding(0, 6).Radius(rowR).
						Row().Gap(7).AlignItems(ui.Center).Justify(ui.Start).
						FocusRing(false).Cursor(ui.CursorPointer).
						OnClick(func() {
							closeMenu()
							a.createBlankCollectionRecordFromView(db.ID, props, activeView, "", "")
						})
					if blankBtn.Hovered() {
						blankBtn.Background(design.ColorWashHover())
					}
					if blankBtn.Pressed() {
						cs.peekTriggerPressed = true
					}
					blankBtn.Children(func() {
						design.Icon(c, "file-plus", 13.5, design.ColorMutedForeground())
						ui.Text(c, "Blank record").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorForeground())
					})

					// "+ New template" bottom action -> creates template immediately & opens Template Editor
					newTplBtn := ui.ButtonBase(c.Key("col-tpl-new")).
						Label("New template").
						FillWidth().Height(28).Padding(0, 6).Radius(rowR).
						Row().Gap(7).AlignItems(ui.Center).Justify(ui.Start).
						FocusRing(false).Cursor(ui.CursorPointer).
						OnClick(func() {
							closeMenu()
							a.createAndOpenCollectionTemplate(db.ID)
						})
					if newTplBtn.Hovered() {
						newTplBtn.Background(design.ColorBrandAccentSoft())
					}
					if newTplBtn.Pressed() {
						cs.peekTriggerPressed = true
					}
					newTplBtn.Children(func() {
						design.Icon(c, "plus", 13.5, design.ColorBrandAccent())
						ui.Text(c, "New template").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorBrandAccent())
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Notion-Style Template Editor in Side-Peek ---

func (a *App) createAndOpenCollectionTemplate(dbID string) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" {
		return
	}
	created, err := ops.CreateCollectionTemplate(context.Background(), dbID, noteops.CreateCollectionTemplateInput{
		Name: "Untitled",
	})
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to create template", err.Error())
		}
		return
	}
	_ = a.st.Refresh(context.Background())
	a.openCollectionTemplateEditor(dbID, created.ID, true)
}

func (a *App) openCollectionTemplateEditor(dbID, tplID string, focusName bool) {
	id := strings.TrimSpace(tplID)
	if id == "" || strings.TrimSpace(dbID) == "" {
		return
	}
	a.flushPeekNote()
	a.flushTemplateEditor()
	cs := a.colState()
	cs.peekNoteID = ""
	cs.peekLoadedID = ""
	cs.editingTemplateID = id
	cs.tplEditDBID = dbID
	cs.tplEditLoadedID = ""
	cs.tplEditFocusName = focusName
	a.ensureTemplateEditorLoaded(dbID, id)
	a.st.Invalidate()
}

func (a *App) closeCollectionTemplateEditor() {
	cs := a.colState()
	if cs.editingTemplateID == "" {
		return
	}
	a.flushTemplateEditor()
	cs.editingTemplateID = ""
	cs.tplEditDBID = ""
	cs.tplEditLoadedID = ""
	cs.tplEditDirty = false
	_ = a.st.Refresh(context.Background())
	a.st.Invalidate()
}

func (a *App) ensureTemplateEditorLoaded(dbID, tplID string) {
	cs := a.colState()
	if cs.tplEditLoadedID == tplID {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	detail, err := ops.GetCollectionTemplate(context.Background(), dbID, tplID)
	if err != nil || detail == nil {
		return
	}
	raw := detail.ContentJSON
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = tiptap.EmptyDocBytes()
	}
	cs.tplEditLoadedID = detail.ID
	cs.tplEditDBID = dbID
	if detail.Name == "Untitled" {
		cs.tplEditName = ""
	} else {
		cs.tplEditName = detail.Name
	}
	cs.tplEditOrigName = detail.Name
	cs.tplEditTitlePattern = detail.TitlePattern
	cs.tplEditOrigPattern = detail.TitlePattern
	cs.tplEditIcon = detail.Icon
	cs.tplEditIsDefault = detail.IsDefault
	propsCopy := make(map[string]model.TemplatePropertyDraft, len(detail.Properties))
	for k, v := range detail.Properties {
		propsCopy[k] = v
	}
	cs.tplEditProps = propsCopy
	cs.tplEditContentJSON = append(json.RawMessage(nil), raw...)
	cs.tplEditOrigJSON = append(json.RawMessage(nil), raw...)
	cs.tplEditUpdatedAt = detail.UpdatedAt
	cs.tplEditDirty = false
	if a.peekEditor != nil {
		a.peekEditor.SetDocument("tpl:"+detail.ID, raw)
		cs.tplEditOrigJSON = append(json.RawMessage(nil), a.peekEditor.GetDocumentJSON()...)
	}
}

func (a *App) flushTemplateEditor() {
	cs := a.colState()
	if cs.tplEditLoadedID == "" || cs.tplEditDBID == "" {
		return
	}
	if a.peekEditor != nil && cs.tplEditDirty {
		a.peekEditor.Flush()
		cs.tplEditContentJSON = a.peekEditor.GetDocumentJSON()
	}
	desiredName := strings.TrimSpace(cs.tplEditName)
	if desiredName == "" {
		desiredName = "Untitled"
	}
	desiredPattern := strings.TrimSpace(cs.tplEditTitlePattern)
	nameChanged := desiredName != cs.tplEditOrigName
	patChanged := desiredPattern != cs.tplEditOrigPattern
	bodyChanged := cs.tplEditDirty && !bytes.Equal(bytes.TrimSpace(cs.tplEditContentJSON), bytes.TrimSpace(cs.tplEditOrigJSON))
	if !nameChanged && !patChanged && !bodyChanged {
		cs.tplEditDirty = false
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	in := noteops.UpdateCollectionTemplateInput{}
	if nameChanged {
		in.Name = &desiredName
	}
	if patChanged {
		in.TitlePattern = &desiredPattern
	}
	if bodyChanged {
		raw := cs.tplEditContentJSON
		in.ContentJSON = &raw
	}
	updated, err := ops.UpdateCollectionTemplate(context.Background(), cs.tplEditDBID, cs.tplEditLoadedID, in)
	if err != nil {
		cs.tplEditDirty = true
		a.ToastError("Failed to save template", err.Error())
		return
	}
	if updated != nil {
		cs.tplEditOrigName = updated.Name
		cs.tplEditOrigPattern = updated.TitlePattern
		cs.tplEditOrigJSON = append(json.RawMessage(nil), updated.ContentJSON...)
		cs.tplEditUpdatedAt = updated.UpdatedAt
		cs.tplEditDirty = false
	}
}

func (a *App) saveTemplatePropertyValue(tplID string, prop model.PropertyDefinition, rawVal string, boolVal bool) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || tplID == "" || cs.tplEditDBID == "" || prop.ID == "" {
		return
	}
	if cs.tplEditProps == nil {
		cs.tplEditProps = make(map[string]model.TemplatePropertyDraft)
	}
	vj := encodeCellValueJSON(prop.Type, rawVal, boolVal)
	if vj == "null" || vj == "" || (prop.Type != "checkbox" && vj == `""`) {
		delete(cs.tplEditProps, prop.ID)
	} else {
		cs.tplEditProps[prop.ID] = model.TemplatePropertyDraft{
			ValueType: prop.Type,
			ValueJSON: vj,
		}
	}
	propsCopy := make(map[string]model.TemplatePropertyDraft, len(cs.tplEditProps))
	for k, v := range cs.tplEditProps {
		propsCopy[k] = v
	}
	if updated, err := ops.UpdateCollectionTemplate(context.Background(), cs.tplEditDBID, tplID, noteops.UpdateCollectionTemplateInput{
		Properties: &propsCopy,
	}); err != nil {
		a.ToastError("Failed to save template property", err.Error())
		return
	} else if updated != nil {
		cs.tplEditProps = updated.Properties
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) saveTemplateMultiSelectValue(tplID string, prop model.PropertyDefinition, ids []string) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || tplID == "" || cs.tplEditDBID == "" || prop.ID == "" {
		return
	}
	if cs.tplEditProps == nil {
		cs.tplEditProps = make(map[string]model.TemplatePropertyDraft)
	}
	if len(ids) == 0 {
		delete(cs.tplEditProps, prop.ID)
	} else {
		cs.tplEditProps[prop.ID] = model.TemplatePropertyDraft{
			ValueType: "multi_select",
			ValueJSON: encodeMultiSelectJSON(ids),
		}
	}
	propsCopy := make(map[string]model.TemplatePropertyDraft, len(cs.tplEditProps))
	for k, v := range cs.tplEditProps {
		propsCopy[k] = v
	}
	if updated, err := ops.UpdateCollectionTemplate(context.Background(), cs.tplEditDBID, tplID, noteops.UpdateCollectionTemplateInput{
		Properties: &propsCopy,
	}); err != nil {
		a.ToastError("Failed to save template property", err.Error())
		return
	} else if updated != nil {
		cs.tplEditProps = updated.Properties
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) renderCollectionTemplateSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	tplID := cs.editingTemplateID
	if tplID == "" {
		return
	}
	a.ensureTemplateEditorLoaded(db.ID, tplID)

	// Keep live default badge and external updates synchronized with snapshot (e.g. CLI/MCP/menu updates).
	for _, t := range snap.Templates {
		if t.ID == tplID && t.DeletedAt == nil {
			cs.tplEditIsDefault = t.IsDefault
			if t.UpdatedAt > cs.tplEditUpdatedAt && !cs.tplEditDirty {
				cs.tplEditUpdatedAt = t.UpdatedAt
				if len(bytes.TrimSpace(t.ContentJSON)) > 0 && !bytes.Equal(bytes.TrimSpace(t.ContentJSON), bytes.TrimSpace(cs.tplEditOrigJSON)) {
					cs.tplEditContentJSON = append(json.RawMessage(nil), t.ContentJSON...)
					if a.peekEditor != nil {
						a.peekEditor.SetDocument("tpl:"+tplID, t.ContentJSON)
						cs.tplEditOrigJSON = append(json.RawMessage(nil), a.peekEditor.GetDocumentJSON()...)
					} else {
						cs.tplEditOrigJSON = append(json.RawMessage(nil), t.ContentJSON...)
					}
				}
			}
			break
		}
	}

	drawerW := float32(560)
	if winW, _ := c.Size(); winW > 380 && drawerW > winW-32 {
		drawerW = max(380, winW-32)
	}

	colLabel := strings.TrimSpace(db.Name)
	if colLabel == "" {
		colLabel = "Untitled"
	}

	drawer := ui.Column(c).Key("col-tpl-peek-"+tplID).
		Absolute().
		Top(10).
		Right(10).
		Bottom(10).
		Width(drawerW).
		ZIndex(20).
		Radius(design.SurfaceRadiusPopover()).
		Background(design.ColorSurfaceCard()).
		Border(0.75, design.ColorCardBorder()).
		Clip().
		Transition(design.WithMotion(c, design.TransitionDrawerRight()))
	design.ApplyShadows(drawer, design.ShadowDialog())

	persistName := func() {
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		desired := strings.TrimSpace(cs.tplEditName)
		if desired == "" {
			desired = "Untitled"
		}
		if desired == cs.tplEditOrigName {
			return
		}
		updated, err := ops.UpdateCollectionTemplate(context.Background(), db.ID, tplID, noteops.UpdateCollectionTemplateInput{
			Name: &desired,
		})
		if err != nil {
			a.ToastError("Failed to save template", err.Error())
			return
		}
		if updated != nil {
			cs.tplEditOrigName = updated.Name
			_ = a.st.Refresh(context.Background())
		}
	}

	persistPattern := func() {
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		desired := strings.TrimSpace(cs.tplEditTitlePattern)
		if desired == cs.tplEditOrigPattern {
			return
		}
		updated, err := ops.UpdateCollectionTemplate(context.Background(), db.ID, tplID, noteops.UpdateCollectionTemplateInput{
			TitlePattern: &desired,
		})
		if err != nil {
			a.ToastError("Failed to save template", err.Error())
			return
		}
		if updated != nil {
			cs.tplEditOrigPattern = updated.TitlePattern
			_ = a.st.Refresh(context.Background())
		}
	}

	drawer.Children(func() {
		// 1. Calm Accent-Tinted Notion Template Editing Banner
		ui.Row(c).Key("tpl-edit-banner-"+tplID).
			FillWidth().
			Padding(10, 14).
			Gap(8).
			AlignItems(ui.Center).
			Background(design.ColorBrandAccentSoft()).
			BorderWidth(0, 0, 0.5, 0).
			BorderColor(design.ColorSurfaceRim()).
			Shrink(0).
			Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					design.Icon(c, "sparkles", 14, design.ColorBrandAccent())
					ui.Text(c, fmt.Sprintf("You're editing a template in %s", truncateRunes(colLabel, 24))).
						SingleLine().
						Shrink(1).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(500).
						TextColor(design.ColorBrandAccent())
				})

				// "Set as default" / "Default" toggle pill
				defLabel := "Set as default"
				defIcon := "star"
				defTip := "Make this the default template for + New"
				if cs.tplEditIsDefault {
					defLabel = "Default"
					defIcon = "check"
					defTip = "Click to remove default template"
				}
				defBtn := ui.ButtonBase(c.Key("tpl-edit-default-btn")).
					Label(defLabel).
					Tooltip(defTip).
					Height(24).
					Padding(0, 9).
					Radius(design.RadiusPill).
					Row().Gap(4).AlignItems(ui.Center).
					Shrink(0).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						ops := a.st.NoteOps()
						if ops == nil {
							return
						}
						target := tplID
						if cs.tplEditIsDefault {
							target = ""
						}
						if _, err := ops.SetDefaultCollectionTemplate(context.Background(), db.ID, target); err != nil {
							a.ToastError("Failed to update default template", err.Error())
							return
						}
						cs.tplEditIsDefault = target != ""
						_ = a.st.Refresh(context.Background())
						if cs.tplEditIsDefault {
							a.ToastSuccess("Set as default template")
						} else {
							a.ToastSuccess("Default template cleared")
						}
					})
				if cs.tplEditIsDefault {
					defBtn.Background(design.ColorBrandAccent())
				} else if defBtn.Hovered() {
					defBtn.Background(design.ColorWashHover())
				} else {
					defBtn.Background(design.ColorSurfaceCard()).Border(0.5, design.ColorBorder())
				}
				defFg := design.ColorForeground()
				if cs.tplEditIsDefault {
					defFg = design.ColorBrandAccentForeground()
				}
				defBtn.Children(func() {
					design.Icon(c, defIcon, 11.5, defFg)
					ui.Text(c, defLabel).SingleLine().Font(theme.UIFamily()).FontSize(11).FontWeight(500).TextColor(defFg)
				})

				// "Done" button
				design.AccentButton("tpl-edit-done-btn").
					Size(design.ButtonXs).
					Label("Done").
					OnClick(func() {
						a.closeCollectionTemplateEditor()
					}).
					Render(c)
			})

		// 2. Unified Template Editor Page (Title + Title Pattern + Pre-filled Properties + Rich BlockEditor)
		ui.Box(c).Key("tpl-editor-host-"+tplID).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
			if a.peekEditor == nil {
				a.peekEditor = editor.New(a.buildEditorDeps())
			}
			a.wireNoteEditorDirectActions(a.peekEditor)
			a.peekEditor.Render(c, contracts.BlockEditorProps{
				NoteID:      "tpl:" + tplID,
				InitialJSON: cs.tplEditContentJSON,
				Compact:     false,
				SidePeek:    true,
				ReadOnly:    false,
				ShowTOC:     false,
				Typography:  prefs.Typography,
				PageWidth:   "full",
				Placeholder: "Write template content, or '/' for blocks…",
				Renderer:    a.renderer,
				Header: func(c *ui.Context) {
					ui.Column(c).Key("tpl-hdr-col-"+tplID).FillWidth().Padding(18, 0, 10, 48).Gap(10).Shrink(0).Children(func() {
						// Template Name H1 Input
						prevName := cs.tplEditName
						nameInp := ui.TextInputBase(c.Key("tpl-edit-name-"+tplID), &cs.tplEditName).
							Label("Template name").
							FillWidth().
							Font(theme.UIFamily()).
							FontSize(24).
							FontWeight(700).
							TextColor(design.ColorForeground()).
							Placeholder("Untitled template").
							PlaceholderColor(theme.BlockPlaceholder()).
							CaretColor(theme.Caret()).
							SelectionColor(theme.Selection()).
							FocusRing(false)
						if cs.tplEditFocusName {
							nameInp.Focus()
							cs.tplEditFocusName = false
						}
						if cs.tplEditName != prevName || nameInp.Submitted() || nameInp.FocusLeft() {
							persistName()
						}
						if nameInp.Submitted() && a.peekEditor != nil {
							focusEditorStart(a.peekEditor)
						}

						// Optional Title Pattern row + clickable variable chips & live resolved preview
						ui.Row(c).Key("tpl-pattern-row-"+tplID).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
							ui.Row(c).Width(132).Height(26).Shrink(0).Padding(0, 6).Gap(6).AlignItems(ui.Center).Children(func() {
								design.Icon(c, "type", 12, design.ColorMutedForeground())
								ui.Text(c, "Title pattern").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorMutedForeground())
							})
							ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(5).Children(func() {
								prevPat := cs.tplEditTitlePattern
								patInp := ui.TextInputBase(c.Key("tpl-edit-pattern-"+tplID), &cs.tplEditTitlePattern).
									Label("Template title pattern").
									FillWidth().
									Height(26).
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									TextColor(design.ColorForeground()).
									Placeholder("Optional, e.g. Feature Spec — {{date}}").
									PlaceholderColor(design.ColorPlaceholder()).
									CaretColor(theme.Caret()).
									SelectionColor(theme.Selection()).
									FocusRing(false)
								if cs.tplEditTitlePattern != prevPat || patInp.Submitted() || patInp.FocusLeft() {
									persistPattern()
								}

								// Clickable variable chips inserting {{date}}, {{time}}, {{datetime}}, {{weekday}}
								ui.Row(c).Key("tpl-var-chips-"+tplID).FillWidth().Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
									for _, token := range []string{"{{date}}", "{{time}}", "{{datetime}}", "{{weekday}}"} {
										tok := token
										chipBtn := ui.ButtonBase(c.Key("tpl-var-chip-" + tplID + "-" + tok)).
											Label(tok).
											Tooltip("Insert " + tok).
											Height(21).
											Padding(0, 7).
											Radius(design.RadiusPill).
											Row().Center().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											Transition(design.WithMotion(c, design.TransitionColors())).
											OnClick(func() {
												cur := cs.tplEditTitlePattern
												switch {
												case cur == "":
													cs.tplEditTitlePattern = tok
												case strings.HasSuffix(cur, " ") || strings.HasSuffix(cur, "-") || strings.HasSuffix(cur, "—") || strings.HasSuffix(cur, "(") || strings.HasSuffix(cur, "["):
													cs.tplEditTitlePattern = cur + tok
												default:
													cs.tplEditTitlePattern = cur + " " + tok
												}
												persistPattern()
												a.st.Invalidate()
											})
										fg := design.ColorMutedForeground()
										if chipBtn.Hovered() {
											chipBtn.Background(design.ColorBrandAccentSoft()).Border(0.5, design.ColorBrandAccent())
											fg = design.ColorBrandAccent()
										} else {
											chipBtn.Background(design.ColorSurfaceSubtle()).Border(0.5, design.ColorBorder())
										}
										chipBtn.Children(func() {
											ui.Text(c, tok).
												SingleLine().
												Font(theme.MonoFamily()).
												FontSize(10.5).
												FontWeight(500).
												TextColor(fg)
										})
									}
								})

								// Live resolved preview whenever Title pattern is non-empty
								if patTrim := strings.TrimSpace(cs.tplEditTitlePattern); patTrim != "" {
									resolved := tiptap.TemplateVariableReplacer(time.Now()).Replace(patTrim)
									ui.Row(c).Key("tpl-pattern-preview-"+tplID).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
										design.Icon(c, "sparkles", 11, design.ColorBrandAccent())
										ui.Text(c, "Preview:").
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(11).
											TextColor(design.ColorMutedForeground())
										ui.Text(c, resolved).
											SingleLine().
											Shrink(1).
											Font(theme.UIFamily()).
											FontSize(11).
											FontWeight(500).
											TextColor(design.ColorForeground())
									})
								}
							})
						})

						// Pre-filled Collection Properties (exact same property editors as Collection Records!)
						a.renderTemplatePropertiesList(c, db, tplID, props)

						ui.Box(c).FillWidth().Height(0.5).Margin(4, 0, 0, 0).Background(design.ColorSurfaceRim())
					})
				},
				OnUpAtDocStart: func() {
					cs.tplEditFocusName = true
					a.st.Invalidate()
				},
				OnChange: func(ch contracts.EditorChange) {
					if bytes.Equal(bytes.TrimSpace(ch.ContentJSON), bytes.TrimSpace(cs.tplEditOrigJSON)) {
						return
					}
					cs.tplEditContentJSON = append(json.RawMessage(nil), ch.ContentJSON...)
					cs.tplEditDirty = true
					if ops := a.st.NoteOps(); ops != nil {
						raw := ch.ContentJSON
						updated, err := ops.UpdateCollectionTemplate(context.Background(), db.ID, tplID, noteops.UpdateCollectionTemplateInput{
							ContentJSON: &raw,
						})
						if err != nil {
							cs.tplEditDirty = true
							a.ToastError("Failed to save template", err.Error())
						} else if updated != nil {
							cs.tplEditOrigJSON = append(json.RawMessage(nil), ch.ContentJSON...)
							cs.tplEditUpdatedAt = updated.UpdatedAt
							cs.tplEditDirty = false
						}
					}
				},
			})
		})
	})

	if drawer.PressedOutside() && !cs.peekTriggerPressed && !a.hasOpenCollectionPopover() && !a.peekEditorHasActiveOrInteractedOverlay() {
		a.closeCollectionTemplateEditor()
	}
}

func (a *App) renderTemplatePropertiesList(
	c *ui.Context,
	db model.Database,
	tplID string,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	rowKey := templateEditRowKey(tplID)
	rowVals := templateDraftsToPropValues(rowKey, cs.tplEditProps)
	prefix := "tpl"

	ui.Column(c).Key("tpl-props-list-"+tplID).FillWidth().Gap(3).Children(func() {
		for _, p := range props {
			prop := p
			if model.IsComputedTimestampPropType(prop.Type) {
				continue
			}
			pv := rowVals[prop.ID]
			textVal, boolVal := decodeCellRawValue(prop.Type, pv.ValueJSON)

			itemRow := ui.Row(c).Key("tpl-prop-row-"+prop.ID).FillWidth().MinHeight(30).AlignItems(ui.Center).Gap(8)
			itemRow.Children(func() {
				// Property label column
				ui.Row(c).Width(132).Shrink(0).Height(26).Padding(0, 6).Gap(6).AlignItems(ui.Center).Children(func() {
					design.Icon(c, propTypeIcon(prop.Type), 12, design.ColorMutedForeground())
					ui.Text(c, prop.Name).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						SingleLine().
						Shrink(1)
				})

				// Value control column (reuses exact Select / Status / Multi-Select popovers & inline inputs!)
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
					switch prop.Type {
					case "checkbox":
						next := !boolVal
						design.Checkbox(c, boolVal,
							design.WithCheckboxID(prefix+"-cb-"+tplID+"-"+prop.ID),
							design.WithSurfaceStyle(),
							design.WithCheckboxOnClick(func() { a.saveCollectionCellValue(rowKey, prop, "", next) }),
						)
					case "select", "status":
						opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
						optLabel, optColor := resolveSelectOptionDisplay(opts, textVal)
						selBtn := ui.ButtonBase(c.Key(prefix+"-sel-"+tplID+"-"+prop.ID)).
							Label("Template property: "+prop.Name).
							Height(26).Padding(0, 6).Radius(6).
							Row().AlignItems(ui.Center).
							FocusRing(false).Cursor(ui.CursorPointer)
						selBtn.OnClick(func() {
							a.openSelectCellPopover(db.ID, rowKey, prop.ID, selBtn.Bounds())
						})
						if selBtn.Hovered() {
							selBtn.Background(design.ColorWashHover())
						}
						selBtn.Children(func() {
							if optLabel != "" {
								renderSemanticPill(c, optLabel, optColor)
							} else {
								ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
							}
						})
					case "multi_select":
						ids := decodeMultiSelectIDs(pv.ValueJSON)
						opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
						msBtn := ui.ButtonBase(c.Key(prefix+"-ms-"+tplID+"-"+prop.ID)).
							Label("Template property: "+prop.Name).
							Grow(1).MinHeight(26).Padding(3, 6).Radius(6).
							Row().Wrap().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).Cursor(ui.CursorPointer)
						msBtn.OnClick(func() {
							a.openMultiSelectCellPopover(db.ID, rowKey, prop.ID, msBtn.Bounds())
						})
						if msBtn.Hovered() {
							msBtn.Background(design.ColorWashHover())
						}
						msBtn.Children(func() {
							if len(ids) == 0 {
								ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
								return
							}
							for _, id := range ids {
								if lbl, col := resolveSelectOptionDisplay(opts, id); lbl != "" {
									renderSemanticPill(c, lbl, col)
								}
							}
						})
					case "date":
						dateBtn := ui.ButtonBase(c.Key(prefix+"-date-"+tplID+"-"+prop.ID)).
							Label("Template property: "+prop.Name).
							Grow(1).Shrink(1).MinWidth(0).Height(26).Padding(0, 6).Radius(6).
							Row().Justify(ui.Start).AlignItems(ui.Center).Gap(5).
							FocusRing(false).Cursor(ui.CursorPointer)
						dateBtn.OnClick(func() {
							a.openDatePickerPopover("cell", db.ID, rowKey, prop.ID, "", textVal, dateBtn.Bounds())
						})
						if dateBtn.Hovered() {
							dateBtn.Background(design.ColorWashHover())
						}
						dateBtn.Children(func() {
							if textVal == "" {
								ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
							} else {
								design.Icon(c, "calendar", 11.5, design.ColorMutedForeground())
								ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
							}
						})
					default:
						editKey := prefix + ":" + rowKey
						if cs.editingRowID == editKey && cs.editingPropID == prop.ID {
							inp := ui.TextInputBase(c.Key(prefix+"-inp-"+tplID+"-"+prop.ID), &cs.editingText).
								Grow(1).MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.TextXS).
								TextColor(design.ColorForeground()).
								Placeholder(placeholderForPropType(prop.Type)).PlaceholderColor(design.ColorPlaceholder()).
								CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
								FocusRing(false)
							if cs.editingFocus {
								inp.Focus()
								cs.editingFocus = false
							}
							if inp.Submitted() || inp.FocusLeft() {
								v := cs.editingText
								cs.editingRowID = ""
								cs.editingPropID = ""
								a.saveCollectionCellValue(rowKey, prop, v, false)
							} else if inp.Shortcut(0, ui.KeyEscape) {
								cs.editingRowID = ""
								cs.editingPropID = ""
							}
						} else {
							vBtn := ui.ButtonBase(c.Key(prefix+"-val-"+tplID+"-"+prop.ID)).
								Label("Template property: "+prop.Name).
								Grow(1).Shrink(1).MinWidth(0).Height(26).Padding(0, 6).Radius(6).
								Row().Justify(ui.Start).AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorText).
								OnClick(func() {
									cs.editingRowID = editKey
									cs.editingPropID = prop.ID
									cs.editingText = textVal
									cs.editingFocus = true
									a.st.Invalidate()
								})
							if vBtn.Hovered() {
								vBtn.Background(design.ColorWashHover())
							}
							vBtn.Children(func() {
								if textVal == "" {
									ui.Text(c, "Empty").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
								} else if prop.Type == "url" {
									ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.Link()).SingleLine().Shrink(1)
								} else if prop.Type == "number" {
									ui.Text(c, textVal).Font(theme.MonoFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
								} else {
									ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
								}
							})
						}
					}
				})
			})
		}

		// "+ Add a property" button
		ui.Row(c).FillWidth().Padding(2, 0, 0, 0).Children(func() {
			var addBtn ui.Element
			addBtn = design.GhostButton("tpl-add-prop").
				Size(design.ButtonXs).
				Icon("plus").
				Label("Add a property").
				OnClick(func() { a.openNewPropertyPopover(db.ID, addBtn.Bounds()) }).
				Render(c)
		})
	})
}

// --- Template Instantiation + View Filter / Board Override Inheritance ---

func buildViewInheritedPropertyOverrides(
	props []model.PropertyDefinition,
	activeView model.View,
	overridePropID string,
	overrideVal string,
) map[string]any {
	propByID := make(map[string]model.PropertyDefinition, len(props))
	for _, p := range props {
		propByID[p.ID] = p
	}
	resolveOptID := func(prop model.PropertyDefinition, raw string) string {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ""
		}
		for _, o := range parsePropertyOptionsOrdered(prop.ConfigJSON) {
			if o.ID == trimmed || strings.EqualFold(o.Label, trimmed) {
				return o.ID
			}
		}
		return trimmed
	}

	out := make(map[string]any)
	filterCfg := parseViewFilterConfig(activeView.FilterJSON)
	if filterCfg.MatchMode != "or" || len(filterCfg.Rules) == 1 {
		multiInherited := make(map[string][]string)
		for _, rule := range filterCfg.Rules {
			if overridePropID != "" && rule.PropID == overridePropID {
				continue
			}
			p, ok := propByID[rule.PropID]
			if !ok {
				continue
			}
			switch p.Type {
			case "select", "status":
				if rule.Op == "is" && strings.TrimSpace(rule.Value) != "" {
					out[p.ID] = resolveOptID(p, rule.Value)
				}
			case "multi_select":
				if rule.Op == "contains" && strings.TrimSpace(rule.Value) != "" {
					oid := resolveOptID(p, rule.Value)
					if oid != "" && !slices.Contains(multiInherited[p.ID], oid) {
						multiInherited[p.ID] = append(multiInherited[p.ID], oid)
					}
				}
			case "checkbox":
				if rule.Op == "checked" {
					out[p.ID] = true
				}
			}
		}
		for pid, ids := range multiInherited {
			if len(ids) > 0 {
				out[pid] = ids
			}
		}
	}

	if overridePropID != "" && overrideVal != "" {
		if p, ok := propByID[overridePropID]; ok {
			switch p.Type {
			case "multi_select":
				out[p.ID] = []string{resolveOptID(p, overrideVal)}
			case "checkbox":
				out[p.ID] = overrideVal == "true"
			default:
				out[p.ID] = resolveOptID(p, overrideVal)
			}
		}
	}
	return out
}

func (a *App) instantiateCollectionTemplateFromView(
	dbID string,
	tplID string,
	props []model.PropertyDefinition,
	activeView model.View,
	overridePropID string,
	overrideVal string,
) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" || tplID == "" {
		return
	}
	overrides := buildViewInheritedPropertyOverrides(props, activeView, overridePropID, overrideVal)
	created, err := ops.InstantiateCollectionTemplate(context.Background(), dbID, tplID, noteops.InstantiateCollectionTemplateInput{
		Properties: overrides,
	})
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to apply template", err.Error())
		}
		return
	}
	_ = a.st.Refresh(context.Background())
	a.openCollectionSidePeek(created.ID, true)
}

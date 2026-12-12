package shell

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func (a *App) renderCollectionListView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	_ model.CollectionSystemProps,
	showTags bool,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	isEmbedded bool,
	blockID string,
) {
	cs := a.colState()
	idx := a.workspaceIdx(snap)
	if dbIdx == nil {
		dbIdx = idx.ensureDBIndex(snap, db.ID)
	}
	keyScope := ""
	if blockID != "" {
		keyScope = blockID + ":"
	}
	ui.Column(c).Key("col-list-"+keyScope+activeView.ID).FillWidth().Padding(4, 0, 0, 0).Gap(1).Children(func() {
		if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(idx.viewFilterConfig(activeView)) {
			ui.Row(c).
				FillWidth().
				Height(40).
				Padding(0, 10).
				Gap(10).
				AlignItems(ui.Center).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					if !(isEmbedded && cs.embedReadOnly) {
						design.OutlineButton("list-clear-flt").
							Size(design.ButtonXs).
							Label("Clear filter").
							OnClick(func() {
								a.clearViewFilters(db, activeView)
							}).
							Render(c)
					}
				})
		}

		const listRowH float32 = 39
		const listVirtThreshold = 36
		const listOverscan = 8
		const embedListRowCap = 40
		firstList := 0
		lastList := len(rows)
		var topListH, botListH float32
		embedListCapKey := "list:" + db.ID + ":" + activeView.ID
		embedListScrollKey := "list:" + keyScope + db.ID + ":" + activeView.ID
		embedListExpanded := isEmbedded && cs.embedExpandedRows[embedListCapKey]
		embedListCapped := false
		embedListVirt := false
		if isEmbedded && len(rows) > embedListRowCap && !embedListExpanded {
			lastList = embedListRowCap
			embedListCapped = true
		} else if embedListExpanded && len(rows) > embedExpandedVirtThreshold {
			embedListVirt = true
			embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedListScrollKey)
			vh := cs.embedBodyViewportH[embedListScrollKey]
			if vh <= 0 {
				vh = embedExpandedMaxHeight
			}
			firstList, lastList, topListH, botListH = cs.uniformWindowBIT(&cs.listBITs, embedListScrollKey, len(rows), listRowH, 0, embVScroll.Y, vh, listOverscan)
		} else if !isEmbedded && len(rows) > listVirtThreshold {
			vh := cs.viewViewportH
			if vh <= 0 {
				vh = 680
			}
			firstList, lastList, topListH, botListH = cs.uniformWindowBIT(&cs.listBITs, db.ID+":"+activeView.ID, len(rows), listRowH, 0, cs.viewScroll.Y, vh, listOverscan)
		}
		var visPropIdxBuf [32]int
		visPropIdxs := visPropIdxBuf[:0]
		for _, p := range visibleProps {
			visPropIdxs = append(visPropIdxs, dbIdx.propIndex(p.ID))
		}
		renderListRows := func() {
			if topListH > 0 {
				ui.Box(c).Key("col-list-virt-top").FillWidth().Height(topListH).Shrink(0)
			}

			for ri := firstList; ri < lastList; ri++ {
				row := rows[ri]
				dbRowIdx := dbIdx.rowIndex(row.ID)
				disp := noteDisplayTitle(row.Title, row.Excerpt)
				isEmptyTitle := strings.TrimSpace(row.Title) == "" && strings.TrimSpace(row.Excerpt) == ""
				isPeek := cs.peekNoteID == row.ID
				isSel := cs.selectedRows[row.ID]
				chkClicked := false

				var rowBtn ui.Element
				rowBtn = ui.ButtonBase(c.Key("list-row-"+keyScope+row.ID)).
					Label("List item: "+disp).
					FillWidth().
					Height(38).
					Padding(0, 10).
					Radius(design.SurfaceRadiusControl()).
					Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						if chkClicked {
							return
						}
						if !isEmbedded && (rowBtn.ClickModifiers()&ui.Shift != 0 || c.Modifiers()&ui.Shift != 0) {
							a.toggleCollectionRowSelection(row.ID, rows, true)
							return
						}
						a.openCollectionRecordOnClick(c, rowBtn, row.ID)
					})
				rowHovered := rowBtn.Hovered()
				if rowBtn.Pressed() {
					cs.peekTriggerPressed = true
				}
				if isPeek || isSel {
					rowBtn.Background(design.ColorBrandAccentSoft())
				} else if rowHovered {
					rowBtn.Background(design.ColorWashHover())
				}

				rowBtn.Children(func() {
					// Left: Reserved 18pt icon/checkbox slot (0pt jitter) + bold record title
					fg := design.ColorForeground()
					if isEmptyTitle {
						fg = design.ColorMutedForeground()
					}
					ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Box(c).Width(18).Height(18).Center().Shrink(0).Children(func() {
							if !isEmbedded && (isSel || rowHovered || len(cs.selectedRows) > 0) {
								design.Checkbox(c, isSel,
									design.WithCheckboxID("list-chk-"+row.ID),
									design.WithCheckboxOnClick(func() {
										chkClicked = true
										a.toggleCollectionRowSelection(row.ID, rows, c.Modifiers()&ui.Shift != 0)
									}),
								)
							} else {
								design.Icon(c, "file-text", 14, design.ColorMutedForeground())
							}
						})
						ui.Text(c, disp).
							Font(theme.UIFamily()).
							FontSize(design.TextSM).
							FontWeight(600).
							TextColor(fg).
							SingleLine().
							Shrink(1)
					})

					// Right: Compact capped inline chips/values (overflow folds into a +N badge with tooltip) + optional timestamps
					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						type listPropItem struct {
							kind    string // "pill" | "check" | "text"
							label   string
							color   string
							summary string
						}
						var inlineBuf [8]listPropItem
						inlineItems := inlineBuf[:0]
						for pi, p := range visibleProps {
							var dv decodedCellVal
							hasMeta := false
							if dbRowIdx >= 0 && visPropIdxs[pi] >= 0 {
								dv = dbIdx.decodedCellAt(dbRowIdx, visPropIdxs[pi])
								hasMeta = dbIdx.propMetaSlice[visPropIdxs[pi]].HasOptions
							} else if p.Type != "created_time" && p.Type != "updated_time" {
								dv, _ = dbIdx.decodedCell(row.ID, p.ID)
								hasMeta = dbIdx.propMeta[p.ID].HasOptions
							}
							txt := dv.Text
							switch p.Type {
							case "select", "status":
								lbl, col := dv.DisplayText, dv.DisplayColor
								if !hasMeta && txt != "" {
									lbl, col = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(p.ConfigJSON), txt)
								}
								if lbl != "" {
									inlineItems = append(inlineItems, listPropItem{kind: "pill", label: lbl, color: col, summary: p.Name + ": " + lbl})
								}
							case "multi_select":
								if hasMeta {
									for _, b := range dv.MultiBadges {
										inlineItems = append(inlineItems, listPropItem{kind: "pill", label: b.Label, color: b.Color, summary: p.Name + ": " + b.Label})
									}
								} else if len(dv.MultiIDs) > 0 {
									fallbackOpts := parsePropertyOptionsOrdered(p.ConfigJSON)
									for _, id := range dv.MultiIDs {
										if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
											inlineItems = append(inlineItems, listPropItem{kind: "pill", label: lbl, color: col, summary: p.Name + ": " + lbl})
										}
									}
								}
							case "checkbox":
								if dv.Bool {
									inlineItems = append(inlineItems, listPropItem{kind: "check", label: p.Name, summary: p.Name + ": Yes"})
								}
							case "date":
								if strings.TrimSpace(txt) != "" {
									dispDate := dv.DisplayText
									if dispDate == "" {
										dispDate = formatDisplayDate(txt)
									}
									inlineItems = append(inlineItems, listPropItem{kind: "text", label: dispDate, summary: p.Name + ": " + dispDate})
								}
							case "created_time":
								if row.CreatedAt > 0 {
									ts := formatPropertyTimestamp(row.CreatedAt)
									inlineItems = append(inlineItems, listPropItem{kind: "text", label: ts, summary: p.Name + ": " + ts})
								}
							case "updated_time":
								if row.UpdatedAt > 0 {
									ts := formatPropertyTimestamp(row.UpdatedAt)
									inlineItems = append(inlineItems, listPropItem{kind: "text", label: ts, summary: p.Name + ": " + ts})
								}
							default:
								if strings.TrimSpace(txt) != "" {
									inlineItems = append(inlineItems, listPropItem{kind: "text", label: truncateRunes(txt, 24), summary: p.Name + ": " + txt})
								}
							}
						}
						maxInline := 3
						if isEmbedded {
							maxInline = 2
						}
						shownItems := inlineItems
						var hiddenSummaries []string
						if len(inlineItems) > maxInline {
							shownItems = inlineItems[:maxInline]
							hiddenSummaries = make([]string, 0, len(inlineItems)-maxInline)
							for _, hi := range inlineItems[maxInline:] {
								hiddenSummaries = append(hiddenSummaries, hi.summary)
							}
						}
						for _, it := range shownItems {
							switch it.kind {
							case "pill":
								renderSemanticPill(c, it.label, it.color)
							case "check":
								ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
									design.Icon(c, "check", 11, design.ColorBrandAccent())
									ui.Text(c, it.label).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
								})
							default:
								ui.Text(c, it.label).
									Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
							}
						}
						if len(hiddenSummaries) > 0 {
							ui.Row(c).Key("list-more-props-"+keyScope+row.ID).
								Padding(1, 6).
								Radius(design.RadiusPill).
								Background(design.ColorSurfaceSubtle()).
								Border(0.5, design.ColorBorder()).
								Tooltip(strings.Join(hiddenSummaries, "\n")).
								AlignItems(ui.Center).
								Children(func() {
									ui.Text(c, fmt.Sprintf("+%d", len(hiddenSummaries))).
										Font(theme.UIFamily()).
										FontSize(10.5).
										FontWeight(500).
										TextColor(design.ColorMutedForeground()).
										SingleLine()
								})
						}

						if showTags && len(row.Tags) > 0 {
							shownTags := row.Tags
							extra := 0
							if len(shownTags) > 2 {
								extra = len(shownTags) - 2
								shownTags = shownTags[:2]
							}
							for _, t := range shownTags {
								a.renderCollectionGlobalTagPill(c, snap, t)
							}
							if extra > 0 {
								ui.Text(c, fmt.Sprintf("+%d", extra)).
									Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
							}
						}

						bothTimestamps := showEdited && showCreated && row.UpdatedAt > 0 && row.CreatedAt > 0
						if showEdited && row.UpdatedAt > 0 {
							ts := formatRelativeTime(row.UpdatedAt)
							if bothTimestamps {
								ts = "Edited " + ts
							}
							ui.Text(c, ts).
								Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
						}
						if showCreated && row.CreatedAt > 0 {
							ts := formatRelativeTime(row.CreatedAt)
							if bothTimestamps {
								ts = "Created " + ts
							}
							ui.Text(c, ts).
								Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
						}
					})
				})
			}
			if botListH > 0 {
				ui.Box(c).Key("col-list-virt-bot").FillWidth().Height(botListH).Shrink(0)
			}
		}
		if embedListVirt {
			embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedListScrollKey)
			vsc := ui.Scroll(c).Key("embed-list-vscroll-" + keyScope + activeView.ID).
				TrackScroll(embVScroll).
				FillWidth().
				MaxHeight(embedExpandedMaxHeight)
			if mh := vsc.Bounds().H; mh > 0 {
				cs.setViewportDim(&cs.embedBodyViewportH, embedListScrollKey, mh)
			}
			design.ApplyScrollbar(vsc, 0)
			vsc.Children(func() {
				ui.Column(c).FillWidth().Gap(1).Children(renderListRows)
			})
		} else {
			renderListRows()
		}
		if embedListCapped {
			showAllBtn := ui.ButtonBase(c.Key("embed-list-show-all-"+activeView.ID)).
				Label(fmt.Sprintf("Show all %d records", len(rows))).
				FillWidth().
				Height(34).
				Padding(0, 10).
				Radius(design.SurfaceRadiusControl()).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					if cs.embedExpandedRows == nil {
						cs.embedExpandedRows = make(map[string]bool)
					}
					cs.embedExpandedRows[embedListCapKey] = true
					a.st.Invalidate()
				})
			if showAllBtn.Hovered() {
				showAllBtn.Background(design.ColorWashHover())
			}
			showAllBtn.Children(func() {
				ui.Text(c, fmt.Sprintf("Show all %d records", len(rows))).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(500).
					TextColor(design.ColorBrandAccent()).
					SingleLine()
			})
		}

		// Calm "+ New record" bottom row (omitted in read-only previews)
		if !(isEmbedded && cs.embedReadOnly) {
			newBtn := ui.ButtonBase(c.Key("col-list-new-row-"+db.ID)).
				Label("New record").
				Tooltip(newRecordTooltipIndexed(dbIdx)).
				FillWidth().
				Height(36).
				Padding(0, 10).
				Radius(design.SurfaceRadiusControl()).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					a.createCollectionRecordFromView(db.ID, allProps, activeView, "", "")
				})
			if newBtn.Pressed() {
				cs.peekTriggerPressed = true
			}
			if newBtn.Hovered() {
				newBtn.Background(design.ColorWashHover())
			}
			newBtn.Children(func() {
				design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
				ui.Text(c, "New record").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(400).
					TextColor(design.ColorMutedForeground()).
					SingleLine()
			})
		}
	})
}

func (a *App) renderCollectionGalleryPlaceholderOrView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showTags bool,
	showEdited bool,
	showCreated bool,
	rows []noteops.NoteSummary,
	rowsVer uint64,
	totalRows int,
) {
	a.renderCollectionGalleryView(c, snap, dbIdx, db, activeView, sysProps, props, visibleProps, showTags, showEdited, showCreated, rows, rowsVer, totalRows, false, "")
}

func (a *App) renderCollectionGalleryView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showTags bool,
	showEdited bool,
	showCreated bool,
	rows []noteops.NoteSummary,
	rowsVer uint64,
	totalRows int,
	isEmbedded bool,
	blockID string,
) {
	cs := a.colState()
	idx := a.workspaceIdx(snap)
	if dbIdx == nil {
		dbIdx = idx.ensureDBIndex(snap, db.ID)
	}
	keyScope := ""
	if blockID != "" {
		keyScope = blockID + ":"
	}
	if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(idx.viewFilterConfig(activeView)) {
		ui.Column(c).FillWidth().Padding(28, 16).Center().Gap(8).
			Radius(design.SurfaceRadiusCard()).Border(1, design.ColorBorder()).
			Children(func() {
				design.MutedLabel(c, "No records match the current filter.")
				if !(isEmbedded && cs.embedReadOnly) {
					design.OutlineButton("gallery-clear-flt").
						Size(design.ButtonXs).
						Label("Clear filter").
						OnClick(func() {
							a.clearViewFilters(db, activeView)
						}).
						Render(c)
				}
			})
		return
	}

	galOuter := ui.Column(c).Key("col-gallery-outer-" + keyScope + db.ID).FillWidth()
	availW := galOuter.Bounds().W
	if availW <= 0 && !isEmbedded {
		availW = a.collectionWorkspaceWidth(c, a.st.Prefs()) - 56
		if cs.peekNoteID != "" || cs.editingTemplateID != "" {
			availW -= 536
		}
	}
	cols := 3
	if isEmbedded && cs.embedCompact {
		cols = 1
	} else if availW > 0 {
		switch {
		case availW >= 1040:
			cols = 4
		case availW >= 720:
			cols = 3
		case availW >= 440:
			cols = 2
		default:
			cols = 1
		}
	} else if cs.peekNoteID != "" || cs.editingTemplateID != "" || isEmbedded {
		cols = 2
	}

	// Find first visible Select / Status property for top tag badge (reusing pre-parsed propMeta).
	var firstSelect *model.PropertyDefinition
	firstSelectPIdx := -1
	hasFirstSelectMeta := false
	for i := range visibleProps {
		if isSelectLikePropType(visibleProps[i].Type) {
			firstSelect = &visibleProps[i]
			firstSelectPIdx = dbIdx.propIndex(firstSelect.ID)
			if meta, ok := dbIdx.propMeta[firstSelect.ID]; ok && meta.HasOptions {
				hasFirstSelectMeta = true
			}
			break
		}
	}

	const galleryVirtThreshold = 16
	const galleryGap float32 = 12
	const embedGalleryCap = 40
	embedGalCapKey := "gal:" + db.ID + ":" + activeView.ID
	embedGalScrollKey := "gal:" + keyScope + db.ID + ":" + activeView.ID
	embedGalExpanded := isEmbedded && cs.embedExpandedRows[embedGalCapKey]
	displayRows := rows
	embedCapped := false
	if isEmbedded && len(rows) > embedGalleryCap && !embedGalExpanded {
		displayRows = rows[:embedGalleryCap]
		embedCapped = true
	}

	totalSlots := len(displayRows)
	if !(isEmbedded && cs.embedReadOnly) {
		totalSlots++ // trailing "+ New" card inside the gallery grid
	}
	totalGridRows := (totalSlots + cols - 1) / cols
	firstGridRow := 0
	lastGridRow := totalGridRows
	var topSpacerH, botSpacerH float32
	embedGalVirt := embedGalExpanded && len(displayRows) > embedExpandedVirtThreshold
	virtualized := (!isEmbedded && len(displayRows) > galleryVirtThreshold) || embedGalVirt
	colsStr := strconv.Itoa(cols)
	galLRUKey := activeView.ID + ":" + colsStr
	galKeyPrefix := galLRUKey + ":"
	galleryRowItemID := func(gr int) string {
		start := gr * cols
		if start < len(displayRows) {
			return displayRows[start].ID
		}
		return "__new__"
	}
	var galHeightLRU *virtHeightLRU
	var galBIT *heightBIT
	if virtualized {
		defaultRowH := float32(98)
		if sysProps.Content {
			defaultRowH += 34
		}
		if showEdited {
			defaultRowH += 18
		}
		scrollY := cs.viewScroll.Y
		vh := cs.viewViewportH
		if embedGalVirt {
			scrollY = cs.getScrollState(&cs.embedBodyScroll, embedGalScrollKey).Y
			vh = cs.embedBodyViewportH[embedGalScrollKey]
			if vh <= 0 {
				vh = embedExpandedMaxHeight
			}
		} else if vh <= 0 {
			vh = 680
		}
		galHeightLRU = cs.getHeightLRU(&cs.galleryRowHeights, galLRUKey)
		galBITKey := keyScope + galLRUKey
		galBIT = cs.getHeightBIT(&cs.galleryBITs, galBITKey)
		if rowsVer == 0 || galBIT.gen != rowsVer || galBIT.n != totalGridRows || galBIT.defH != defaultRowH || galBIT.extraInt != cols || galBIT.gap != float64(galleryGap) {
			galBIT.gen = rowsVer
			galBIT.defH = defaultRowH
			galBIT.extraInt = cols
			galBIT.reset(totalGridRows, galleryGap, func(gr int) float32 {
				if h, ok := galHeightLRU.Get(galleryRowItemID(gr)); ok && h > 0 {
					return h
				}
				return defaultRowH
			})
		}
		firstGridRow, lastGridRow, topSpacerH, botSpacerH = galBIT.window(scrollY, vh, 2)
	}

	renderGridRows := func() {
		for gr := firstGridRow; gr < lastGridRow; gr++ {
			start := gr * cols
			end := min(totalSlots, start+cols)
			rowItemID := galleryRowItemID(gr)
			rowEl := ui.Row(c).Key("gal-row-" + galKeyPrefix + rowItemID).FillWidth().Gap(galleryGap).AlignItems(ui.Stretch)
			rowEl.Children(func() {
				for i := start; i < end; i++ {
					if i == len(displayRows) {
						newCard := ui.ButtonBase(c.Key("gal-new-card-"+keyScope+db.ID)).
							Label("New gallery record").
							Tooltip(newRecordTooltipIndexed(dbIdx)).
							Grow(1).Shrink(1).Basis(0).MinWidth(0).
							MinHeight(88).
							Padding(14, 16).
							Radius(design.SurfaceRadiusCard()).
							Row().Gap(6).Center().
							Background(design.ColorSurfaceSubtle()).
							Border(1, design.ColorBorder()).
							BorderStyle(ui.BorderDashed).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								a.createCollectionRecordFromView(db.ID, allProps, activeView, "", "")
							})
						if newCard.Pressed() {
							cs.peekTriggerPressed = true
						}
						if newCard.Hovered() {
							newCard.Background(design.ColorWashHover())
						}
						newCard.Children(func() {
							design.Icon(c, "plus", 14, design.ColorMutedForeground())
							ui.Text(c, "New").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
						continue
					}

					row := displayRows[i]
					dbRowIdx := dbIdx.rowIndex(row.ID)
					isSel := cs.selectedRows[row.ID]
					isPeek := cs.peekNoteID == row.ID
					galCardR := design.SurfaceRadiusCard()
					chkClicked := false
					var card ui.Element
					card = ui.ButtonBase(c.Key("gal-card-"+keyScope+row.ID)).
						Label("Gallery card: "+noteDisplayTitle(row.Title, row.Excerpt)).
						Grow(1).Shrink(1).Basis(0).MinWidth(0).
						Padding(14, 16).
						Radius(galCardR).
						Column().Gap(8).AlignItems(ui.Start).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						Transition(design.WithMotion(c, design.TransitionCardHover())).
						OnClick(func() {
							if chkClicked {
								return
							}
							if !isEmbedded && (card.ClickModifiers()&ui.Shift != 0 || c.Modifiers()&ui.Shift != 0) {
								a.toggleCollectionRowSelection(row.ID, rows, true)
								return
							}
							a.openCollectionRecordOnClick(c, card, row.ID)
						})
					cardHovered := card.Hovered()
					if card.Pressed() {
						cs.peekTriggerPressed = true
					}
					design.ApplyGlassCardState(c, card, galCardR, isSel || isPeek, cardHovered)
					if cardHovered && !isSel && !isPeek && !c.Preferences().ReduceMotion {
						card.Translate(0, -1.5)
					}
					card.Children(func() {
						// Cover thumbnail banner when record has a CoverBlobHash
						if coverHash := strings.TrimSpace(row.CoverBlobHash); coverHash != "" {
							bmp := a.st.GetBlobBitmap(coverHash, 640)
							covR := design.InnerRadius(galCardR, 8)
							covBox := ui.Box(c).Key("gal-cov-"+keyScope+row.ID).
								FillWidth().
								Height(112).
								Shrink(0).
								Radius(covR).
								Background(design.ColorSurfaceSubtle()).
								Border(0.5, design.ColorSurfaceRim()).
								Clip()
							covBox.Children(func() {
								if bmp != nil {
									ui.Image(c, bmp).Fill().Fit(ui.Cover)
								} else {
									ui.Row(c).Fill().Center().Children(func() {
										design.Icon(c, "image", 18, design.ColorMutedForeground())
									})
								}
							})
						}
						// Title + first visible Select pill + reserved-slot selection checkbox (0pt hover shift!)
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
							ui.Text(c, noteDisplayTitle(row.Title, row.Excerpt)).
								Font(theme.UIFamily()).FontSize(14).FontWeight(600).
								TextColor(design.ColorForeground()).SingleLine().Grow(1).Shrink(1).MinWidth(0)
							ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
								if firstSelect != nil {
									var dv decodedCellVal
									if dbRowIdx >= 0 && firstSelectPIdx >= 0 {
										dv = dbIdx.decodedCellAt(dbRowIdx, firstSelectPIdx)
									} else {
										dv, _ = dbIdx.decodedCell(row.ID, firstSelect.ID)
									}
									lbl, col := dv.DisplayText, dv.DisplayColor
									if !hasFirstSelectMeta && dv.Text != "" {
										lbl, col = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(firstSelect.ConfigJSON), dv.Text)
									}
									if lbl != "" {
										renderSemanticPill(c, lbl, col)
									}
								}
								if !isEmbedded {
									showChk := isSel || cardHovered || len(cs.selectedRows) > 0
									chkWrap := ui.Box(c).Key("gal-chk-slot-"+row.ID).
										Size(16, 16).Center().Shrink(0)
									chkWrap.Children(func() {
										if showChk {
											ui.Box(c).Key("gal-chk-inner-" + row.ID).
												Center().
												Transition(design.WithMotion(c, design.TransitionOpacity())).
												Children(func() {
													design.Checkbox(c, isSel,
														design.WithCheckboxID("gal-chk-"+row.ID),
														design.WithCheckboxOnClick(func() {
															chkClicked = true
															a.toggleCollectionRowSelection(row.ID, rows, c.Modifiers()&ui.Shift != 0)
														}),
													)
												})
										}
									})
								}
							})
						})

						if sysProps.Content && strings.TrimSpace(row.Excerpt) != "" {
							exPlain, exSegs := cs.parseMiniPlainCached(row.Excerpt, 96)
							a.renderMiniTextBlock(c, "", exPlain, exSegs, miniTextOpts{
								fontSize:   12,
								lineHeight: 17,
								maxLines:   2,
								color:      design.ColorMutedForeground(),
							})
						}

						excludeID := ""
						if firstSelect != nil {
							excludeID = firstSelect.ID
						}
						a.renderCardPropSummaryChips(c, dbIdx, row, visibleProps, excludeID)

						if showTags && len(row.Tags) > 0 {
							ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
								for _, t := range row.Tags {
									a.renderCollectionGlobalTagPill(c, snap, t)
								}
							})
						}

						if (showEdited && row.UpdatedAt > 0) || (showCreated && row.CreatedAt > 0) {
							ui.Row(c).FillWidth().Wrap().Padding(4, 0, 0, 0).AlignItems(ui.Center).Gap(8).Children(func() {
								if showEdited && row.UpdatedAt > 0 {
									ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
										design.Icon(c, "clock", 11, design.ColorMutedForeground())
										ui.Text(c, "Edited "+formatRelativeTime(row.UpdatedAt)).
											Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
									})
								}
								if showCreated && row.CreatedAt > 0 {
									ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
										if !(showEdited && row.UpdatedAt > 0) {
											design.Icon(c, "clock", 11, design.ColorMutedForeground())
										}
										ui.Text(c, "Created "+formatRelativeTime(row.CreatedAt)).
											Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine()
									})
								}
							})
						}
					})
				}
				// Pad incomplete final row so cards keep uniform column width
				for pad := end - start; pad < cols; pad++ {
					ui.Box(c).Grow(1).Shrink(1).Basis(0)
				}
			})
			if virtualized {
				if h := rowEl.Bounds().H; h > 30 {
					if prev, existed := galHeightLRU.Set(rowItemID, h); !existed || math.Abs(float64(h-prev)) >= 0.25 {
						galBIT.update(gr, h)
					}
				}
			}
		}
	}

	galOuter.Children(func() {
		if virtualized {
			renderVirtCol := func() {
				ui.Column(c).Key("col-gallery-" + keyScope + db.ID).FillWidth().Gap(0).Children(func() {
					if topSpacerH > 0 {
						ui.Box(c).Key("col-gal-virt-top-" + keyScope + db.ID).FillWidth().Height(topSpacerH).Shrink(0)
					}
					if firstGridRow < lastGridRow {
						ui.Column(c).Key("col-gal-virt-window-" + keyScope + db.ID).FillWidth().Gap(galleryGap).Children(renderGridRows)
					}
					if botSpacerH > 0 {
						ui.Box(c).Key("col-gal-virt-bot-" + keyScope + db.ID).FillWidth().Height(botSpacerH).Shrink(0)
					}
				})
			}
			if embedGalVirt {
				embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedGalScrollKey)
				vsc := ui.Scroll(c).Key("embed-gal-vscroll-" + keyScope + activeView.ID).
					TrackScroll(embVScroll).
					FillWidth().
					MaxHeight(embedExpandedMaxHeight)
				if mh := vsc.Bounds().H; mh > 0 {
					cs.setViewportDim(&cs.embedBodyViewportH, embedGalScrollKey, mh)
				}
				design.ApplyScrollbar(vsc, 0)
				vsc.Children(renderVirtCol)
			} else {
				renderVirtCol()
			}
		} else {
			ui.Column(c).Key("col-gallery-" + keyScope + db.ID).FillWidth().Gap(galleryGap).Children(func() {
				renderGridRows()
				if embedCapped {
					showAllBtn := ui.ButtonBase(c.Key("embed-gal-show-all-" + keyScope + activeView.ID)).
						Label(fmt.Sprintf("Show all %d cards", len(rows))).
						FillWidth().
						Height(32).
						Radius(design.SurfaceRadiusControl()).
						Row().Center().
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							if cs.embedExpandedRows == nil {
								cs.embedExpandedRows = make(map[string]bool)
							}
							cs.embedExpandedRows[embedGalCapKey] = true
							a.st.Invalidate()
						})
					if showAllBtn.Hovered() {
						showAllBtn.Background(design.ColorWashHover())
					}
					showAllBtn.Children(func() {
						ui.Text(c, fmt.Sprintf("Show all %d cards", len(rows))).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FontWeight(500).
							TextColor(design.ColorBrandAccent()).
							SingleLine()
					})
				}
			})
		}
	})
}

type cardSummaryChipKind uint8

const (
	summaryChipPill cardSummaryChipKind = iota
	summaryChipCheckbox
	summaryChipKV
)

type cardSummaryChip struct {
	kind  cardSummaryChipKind
	label string
	value string
	color string
}

func (a *App) renderCardPropSummaryChips(
	c *ui.Context,
	dbIdx *dbCollectionIndex,
	row noteops.NoteSummary,
	visibleProps []model.PropertyDefinition,
	excludePropID string,
) {
	dbRowIdx := dbIdx.rowIndex(row.ID)
	var chipBuf [12]cardSummaryChip
	chips := chipBuf[:0]
	for _, p := range visibleProps {
		if p.ID == excludePropID {
			continue
		}
		var dv decodedCellVal
		hasMeta := false
		if dbIdx != nil && p.Type != "created_time" && p.Type != "updated_time" {
			if pi := dbIdx.propIndex(p.ID); dbRowIdx >= 0 && pi >= 0 {
				dv = dbIdx.decodedCellAt(dbRowIdx, pi)
				hasMeta = dbIdx.propMetaSlice[pi].HasOptions
			} else {
				dv, _ = dbIdx.decodedCell(row.ID, p.ID)
				hasMeta = dbIdx.propMeta[p.ID].HasOptions
			}
		}
		switch p.Type {
		case "select", "status":
			lbl, col := dv.DisplayText, dv.DisplayColor
			if !hasMeta && dv.Text != "" {
				lbl, col = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(p.ConfigJSON), dv.Text)
			}
			if lbl != "" {
				chips = append(chips, cardSummaryChip{kind: summaryChipPill, label: lbl, color: col})
			}
		case "multi_select":
			if len(dv.MultiIDs) == 0 {
				continue
			}
			if hasMeta {
				for _, b := range dv.MultiBadges {
					chips = append(chips, cardSummaryChip{kind: summaryChipPill, label: b.Label, color: b.Color})
				}
			} else {
				fallbackOpts := parsePropertyOptionsOrdered(p.ConfigJSON)
				for _, id := range dv.MultiIDs {
					if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
						chips = append(chips, cardSummaryChip{kind: summaryChipPill, label: lbl, color: col})
					}
				}
			}
		case "checkbox":
			if dv.Bool {
				chips = append(chips, cardSummaryChip{kind: summaryChipCheckbox, label: p.Name})
			}
		case "date":
			if strings.TrimSpace(dv.Text) != "" {
				disp := dv.DisplayText
				if disp == "" {
					disp = formatDisplayDate(dv.Text)
				}
				chips = append(chips, cardSummaryChip{kind: summaryChipKV, label: p.Name, value: disp})
			}
		case "created_time":
			if row.CreatedAt > 0 {
				chips = append(chips, cardSummaryChip{kind: summaryChipKV, label: p.Name, value: formatPropertyTimestamp(row.CreatedAt)})
			}
		case "updated_time":
			if row.UpdatedAt > 0 {
				chips = append(chips, cardSummaryChip{kind: summaryChipKV, label: p.Name, value: formatPropertyTimestamp(row.UpdatedAt)})
			}
		default:
			if strings.TrimSpace(dv.Text) != "" {
				chips = append(chips, cardSummaryChip{kind: summaryChipKV, label: p.Name, value: truncateRunes(dv.Text, 20)})
			}
		}
	}
	if len(chips) == 0 {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		for _, ch := range chips {
			switch ch.kind {
			case summaryChipPill:
				renderSemanticPill(c, ch.label, ch.color)
			case summaryChipCheckbox:
				ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "check", 11, design.ColorBrandAccent())
					ui.Text(c, ch.label).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
				})
			case summaryChipKV:
				ui.Row(c).Padding(2, 6).Radius(4).Background(design.ColorSurfaceSubtle()).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Text(c, ch.label+":").Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
					ui.Text(c, ch.value).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorForeground()).SingleLine()
				})
			}
		}
	})
}

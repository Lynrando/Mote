package shell

import (
	"context"
	"fmt"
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

func (a *App) renderCollectionCalendarView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	allProps []model.PropertyDefinition,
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
	viewKey := keyScope + activeView.ID

	var dateProps []model.PropertyDefinition
	for _, p := range allProps {
		if p.Type == "date" {
			dateProps = append(dateProps, p)
		}
	}
	if len(dateProps) == 0 {
		ui.Column(c).Key("col-cal-nodate-"+viewKey).
			FillWidth().
			Padding(44, 24).
			Center().
			Gap(10).
			Radius(design.SurfaceRadiusCard()).
			Border(0.75, design.ColorSurfaceRim()).
			Children(func() {
				design.Icon(c, "calendar", 28, design.ColorMutedForeground())
				ui.Text(c, "Add a Date property to use Calendar").
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(600).
					TextColor(design.ColorForeground())
				design.MutedLabel(c, "Records with a date appear automatically on the monthly grid.")
				if !(isEmbedded && cs.embedReadOnly) {
					design.AccentButton("cal-create-date-prop-" + viewKey).
						Size(design.ButtonSm).
						Icon("plus").
						Label("Create Date property").
						OnClick(func() {
							ops := a.st.NoteOps()
							if ops == nil || db.ID == "" {
								return
							}
							dbCopy := db.ID
							cfgJSON := encodePropertyConfig(nil, model.PropVisibilityAlwaysShow, false)
							if _, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
								DatabaseID: &dbCopy,
								Name:       "Date",
								Type:       "date",
								ConfigJSON: cfgJSON,
							}); err != nil {
								a.ToastError("Failed to create Date property", err.Error())
								return
							}
							_ = a.st.Refresh(context.Background())
							a.ToastSuccess("Created Date property")
						}).
						Render(c)
				}
			})
		return
	}

	filterCfg := idx.viewFilterConfig(activeView)
	dateProp := dateProps[0]
	if filterCfg.CalendarDateProp != "" {
		for _, dp := range dateProps {
			if dp.ID == filterCfg.CalendarDateProp {
				dateProp = dp
				break
			}
		}
	}

	now := a.templateNow()
	todayISO := now.Format("2006-01-02")
	if cs.calendarYear == nil {
		cs.calendarYear = make(map[string]int)
	}
	if cs.calendarMonth == nil {
		cs.calendarMonth = make(map[string]time.Month)
	}
	year := cs.calendarYear[viewKey]
	month := cs.calendarMonth[viewKey]
	if year <= 0 || month < time.January || month > time.December {
		year = now.Year()
		month = now.Month()
		cs.calendarYear[viewKey] = year
		cs.calendarMonth[viewKey] = month
	}

	calKey := calendarBucketsCacheKey{
		effectiveRowsVer: rowsVer,
		year:             year,
		month:            month,
		datePropID:       dateProp.ID,
	}
	var byDay map[string][]noteops.NoteSummary
	undatedCount := 0
	if snap.Version > 0 && rowsVer > 0 {
		if cached := cs.calendarBucketsCache[viewKey]; cached != nil && cached.key == calKey {
			byDay = cached.byDay
			undatedCount = cached.undatedCount
		}
	}
	if byDay == nil {
		byDay = make(map[string][]noteops.NoteSummary)
		dpIdx := dbIdx.propIndex(dateProp.ID)
		for _, r := range rows {
			var raw string
			if ri := dbIdx.rowIndex(r.ID); ri >= 0 && dpIdx >= 0 {
				raw = dbIdx.decodedCellAt(ri, dpIdx).Text
			} else if dv, ok := dbIdx.decodedCell(r.ID, dateProp.ID); ok {
				raw = dv.Text
			}
			if t, ok := parseISODate(raw); ok {
				k := t.Format("2006-01-02")
				byDay[k] = append(byDay[k], r)
			} else {
				undatedCount++
			}
		}
		if snap.Version > 0 && rowsVer > 0 {
			if cs.calendarBucketsCache == nil {
				cs.calendarBucketsCache = make(map[string]*cachedCalendarBuckets, 4)
			} else if len(cs.calendarBucketsCache) >= 16 {
				clear(cs.calendarBucketsCache)
			}
			cs.calendarBucketsCache[viewKey] = &cachedCalendarBuckets{
				key:          calKey,
				byDay:        byDay,
				undatedCount: undatedCount,
			}
		}
	}

	firstOfMonth := time.Date(year, month, 1, 0, 0, 0, 0, time.Local)
	startOffset := int(firstOfMonth.Weekday()) // Sunday = 0
	gridStart := firstOfMonth.AddDate(0, 0, -startOffset)
	daysInMonth := firstOfMonth.AddDate(0, 1, -1).Day()
	numWeeks := (startOffset + daysInMonth + 6) / 7
	if numWeeks < 5 {
		numWeeks = 5
	}

	cellMinH := float32(104)
	maxChips := 3
	if isEmbedded {
		cellMinH = 78
		maxChips = 2
	}
	weekdays := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	readOnly := isEmbedded && cs.embedReadOnly
	gridR := design.SurfaceRadiusCard()

	ui.Column(c).Key("col-calendar-"+viewKey).FillWidth().Padding(8, 0, 0, 0).Gap(10).Children(func() {
		// Header bar: Month YYYY (+ optional undated count & date-property selector) | < Today >
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, firstOfMonth.Format("January 2006")).
					Font(theme.UIFamily()).
					FontSize(15).
					FontWeight(600).
					TextColor(design.ColorForeground()).
					SingleLine()
				if len(dateProps) > 1 {
					propOpen := cs.calendarPropMenuOpen && cs.calendarPropMenuView == activeView.ID && cs.calendarPropMenuBlock == blockID
					var dpBtn ui.Element
					dpBtn = design.GhostButton("cal-prop-btn-" + viewKey).
						Size(design.ButtonXs).
						Icon("calendar").
						Label(dateProp.Name).
						IconEnd("chevron-down").
						Selected(propOpen).
						Tooltip("Choose calendar date property").
						OnClick(func() {
							was := propOpen
							a.closeCollectionPopovers()
							if !was {
								cs.calendarPropMenuOpen = true
								cs.calendarPropMenuDBID = db.ID
								cs.calendarPropMenuView = activeView.ID
								cs.calendarPropMenuBlock = blockID
								cs.calendarPropMenuIdx = 0
								cs.calendarPropMenuRect = dpBtn.Bounds()
								a.st.Invalidate()
							}
						}).
						Render(c).
						Label("Calendar date property: " + dateProp.Name)
				}
				if undatedCount > 0 {
					ui.Text(c, fmt.Sprintf("%d undated", undatedCount)).
						Font(theme.UIFamily()).
						FontSize(11).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				}
			})

			navPill := ui.Row(c).Key("cal-nav-pill-"+viewKey).
				AlignItems(ui.Center).
				Gap(2).
				Padding(2).
				Radius(design.RadiusPill).
				Background(design.ColorSurfaceSubtle()).
				Border(0.5, design.ColorSurfaceRim()).
				Shrink(0)
			navPill.Children(func() {
				design.GhostButton("cal-prev-" + viewKey).
					Size(design.ButtonXs).
					Width(24).Height(22).PaddingX(0).
					Radius(design.RadiusPill).
					Icon("chevron-left").
					Tooltip("Previous month").
					OnClick(func() {
						prev := firstOfMonth.AddDate(0, -1, 0)
						cs.calendarYear[viewKey] = prev.Year()
						cs.calendarMonth[viewKey] = prev.Month()
						a.st.Invalidate()
					}).
					Render(c).
					Label("Previous month")
				design.GhostButton("cal-today-" + viewKey).
					Size(design.ButtonXs).
					Height(22).PaddingX(8).
					Radius(design.RadiusPill).
					Label("Today").
					OnClick(func() {
						cs.calendarYear[viewKey] = now.Year()
						cs.calendarMonth[viewKey] = now.Month()
						a.st.Invalidate()
					}).
					Render(c)
				design.GhostButton("cal-next-" + viewKey).
					Size(design.ButtonXs).
					Width(24).Height(22).PaddingX(0).
					Radius(design.RadiusPill).
					Icon("chevron-right").
					Tooltip("Next month").
					OnClick(func() {
						next := firstOfMonth.AddDate(0, 1, 0)
						cs.calendarYear[viewKey] = next.Year()
						cs.calendarMonth[viewKey] = next.Month()
						a.st.Invalidate()
					}).
					Render(c).
					Label("Next month")
			})
		})

		if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(filterCfg) {
			ui.Row(c).FillWidth().Padding(8, 12).Gap(10).AlignItems(ui.Center).
				Radius(design.SurfaceRadiusControl()).Border(0.5, design.ColorBorder()).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					if !readOnly {
						design.OutlineButton("cal-clear-flt-" + viewKey).
							Size(design.ButtonXs).
							Label("Clear filter").
							OnClick(func() { a.clearViewFilters(db, activeView) }).
							Render(c)
					}
				})
		}

		// 7-column Tahoe month grid
		gridBox := ui.Column(c).Key("cal-grid-" + viewKey).
			FillWidth().
			Radius(gridR).
			Clip()
		design.ApplyLiquidGlass(c, gridBox, design.GlassCard, gridR)
		gridBox.Children(func() {
			// Weekday labels row
			ui.Row(c).FillWidth().Height(28).
				Background(design.ColorSurfaceSubtle()).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				AlignItems(ui.Center).
				Children(func() {
					for _, wd := range weekdays {
						ui.Row(c).Grow(1).Shrink(1).Basis(0).MinWidth(0).
							Padding(0, 8).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, wd).
									Font(theme.UIFamily()).
									FontSize(10.5).
									FontWeight(600).
									TextColor(design.ColorMutedForeground()).
									SingleLine()
							})
					}
				})

			for w := 0; w < numWeeks; w++ {
				borderBot := float32(0.5)
				if w == numWeeks-1 {
					borderBot = 0
				}
				ui.Row(c).Key(fmt.Sprintf("cal-wk-%s-%d", viewKey, w)).
					FillWidth().
					AlignItems(ui.Stretch).
					BorderWidth(0, 0, borderBot, 0).
					BorderColor(design.ColorSurfaceRim()).
					Children(func() {
						for d := 0; d < 7; d++ {
							day := gridStart.AddDate(0, 0, w*7+d)
							iso := day.Format("2006-01-02")
							inMonth := day.Month() == month
							isToday := iso == todayISO
							dayRows := byDay[iso]
							borderRight := float32(0.5)
							if d == 6 {
								borderRight = 0
							}
							cell := ui.Column(c).Key("cal-day-"+viewKey+"-"+iso).
								Grow(1).Shrink(1).Basis(0).MinWidth(0).
								MinHeight(cellMinH).
								Padding(6, 6, 6, 6).
								Gap(4).
								BorderWidth(0, borderRight, 0, 0).
								BorderColor(design.ColorSurfaceRim())
							if !inMonth {
								cell.Background(design.Alpha(design.ColorSurfaceSubtle(), 0.45))
							}
							cellHovered := cell.Hovered()
							cell.Children(func() {
								// Day numeral + hover-revealed "+" quick-add button (reserved slot, 0pt reflow)
								ui.Row(c).FillWidth().Height(20).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
									numText := strconv.Itoa(day.Day())
									if isToday {
										ui.Row(c).Size(20, 20).Radius(10).Center().Background(design.ColorBrandAccent()).Children(func() {
											ui.Text(c, numText).
												Font(theme.UIFamily()).
												FontSize(11).
												FontWeight(600).
												TextColor(design.ColorBrandAccentForeground()).
												SingleLine()
										})
									} else {
										numCol := design.ColorForeground()
										if !inMonth {
											numCol = design.ColorPlaceholder()
										}
										ui.Text(c, numText).
											Font(theme.UIFamily()).
											FontSize(11).
											FontWeight(500).
											TextColor(numCol).
											Padding(0, 3).
											SingleLine()
									}
									if !readOnly {
										addOp := float32(0)
										if cellHovered {
											addOp = 1
										}
										addSlot := ui.Box(c).Key("cal-add-slot-"+viewKey+"-"+iso).Size(18, 18).Center().Shrink(0)
										design.AnimateOpacity(c, addSlot, addOp).Children(func() {
											isoCopy := iso
											addBtn := ui.ButtonBase(c.Key("cal-add-"+viewKey+"-"+isoCopy)).
												Label("New record on "+isoCopy).
												Tooltip("Add record on "+formatDisplayDate(isoCopy)).
												Size(18, 18).
												Radius(5).
												Center().
												FocusRing(false).
												Cursor(ui.CursorPointer).
												OnClick(func() {
													a.createCollectionRecordFromView(db.ID, allProps, activeView, dateProp.ID, isoCopy)
												})
											if addBtn.Pressed() {
												cs.peekTriggerPressed = true
											}
											if addBtn.Hovered() {
												addBtn.Background(design.ColorWashHover())
											}
											addBtn.Children(func() {
												design.Icon(c, "plus", 11, design.ColorMutedForeground())
											})
										})
									}
								})

								// Compact record chips clicking straight into Side-Peek
								expKey := viewKey + ":" + iso
								expanded := cs.calendarExpandedDays != nil && cs.calendarExpandedDays[expKey]
								limit := maxChips
								if expanded || len(dayRows) <= maxChips {
									limit = len(dayRows)
								}
								renderDayChips := func() {
									for _, r := range dayRows[:limit] {
										row := r
										isPeek := cs.peekNoteID == row.ID
										isSel := cs.selectedRows[row.ID]
										title := noteDisplayTitle(row.Title, row.Excerpt)
										var chip ui.Element
										chip = ui.ButtonBase(c.Key("cal-chip-"+viewKey+"-"+row.ID)).
											Label("Calendar record: "+title).
											Tooltip(title).
											FillWidth().
											Padding(3, 6).
											Radius(6).
											Row().AlignItems(ui.Center).Justify(ui.Start).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											Transition(design.WithMotion(c, design.TransitionColors())).
											OnClick(func() {
												a.openCollectionRecordOnClick(c, chip, row.ID)
											})
										if chip.Pressed() {
											cs.peekTriggerPressed = true
										}
										if isPeek || isSel {
											chip.Background(design.ColorBrandAccentSoft()).
												Border(0.75, design.ColorBrandAccent())
										} else if chip.Hovered() {
											chip.Background(design.ColorWashHover()).
												Border(0.5, design.ColorBorder())
										} else {
											chip.Background(design.ColorSurfaceCard()).
												Border(0.5, design.ColorSurfaceRim())
										}
										chip.Children(func() {
											ui.Text(c, title).
												Font(theme.UIFamily()).
												FontSize(11).
												FontWeight(500).
												TextColor(design.ColorForeground()).
												SingleLine().
												Shrink(1)
										})
									}
								}
								if expanded && limit > 6 {
									dayScroll := ui.Scroll(c).Key("cal-day-scroll-" + viewKey + "-" + iso).
										FillWidth().
										MaxHeight(220)
									design.ApplyScrollbar(dayScroll, 0)
									dayScroll.Children(func() {
										ui.Column(c).FillWidth().Gap(4).Children(renderDayChips)
									})
								} else {
									renderDayChips()
								}
								if rem := len(dayRows) - limit; rem > 0 {
									moreBtn := ui.ButtonBase(c.Key("cal-more-"+viewKey+"-"+iso)).
										Label(fmt.Sprintf("Show %d more on %s", rem, iso)).
										Padding(1, 4).
										Radius(4).
										Row().AlignItems(ui.Center).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											if cs.calendarExpandedDays == nil {
												cs.calendarExpandedDays = make(map[string]bool)
											}
											cs.calendarExpandedDays[expKey] = true
											a.st.Invalidate()
										})
									if moreBtn.Hovered() {
										moreBtn.Background(design.ColorWashHover())
									}
									moreBtn.Children(func() {
										ui.Text(c, fmt.Sprintf("+%d more", rem)).
											Font(theme.UIFamily()).
											FontSize(10).
											FontWeight(500).
											TextColor(design.ColorMutedForeground()).
											SingleLine()
									})
								}
							})
						}
					})
			}
		})
	})
}

func (a *App) renderCalendarDatePropPopover(
	c *ui.Context,
	db model.Database,
	views []model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.calendarPropMenuOpen || cs.calendarPropMenuDBID != db.ID || cs.calendarPropMenuBlock != targetBlock {
		return
	}
	var targetView model.View
	for _, v := range views {
		if v.ID == cs.calendarPropMenuView {
			targetView = v
			break
		}
	}
	if targetView.ID == "" {
		return
	}
	var dateProps []model.PropertyDefinition
	for _, p := range props {
		if p.Type == "date" {
			dateProps = append(dateProps, p)
		}
	}
	if len(dateProps) == 0 {
		cs.calendarPropMenuOpen = false
		return
	}
	if cs.calendarPropMenuIdx < 0 || cs.calendarPropMenuIdx >= len(dateProps) {
		cs.calendarPropMenuIdx = 0
	}
	curID := parseViewFilterConfig(targetView.FilterJSON).CalendarDateProp
	if curID == "" {
		curID = dateProps[0].ID
	}
	closePop := func() {
		cs.calendarPropMenuOpen = false
		cs.calendarPropMenuDBID = ""
		cs.calendarPropMenuView = ""
		cs.calendarPropMenuBlock = ""
		a.st.Invalidate()
	}
	pick := func(idx int) {
		if idx < 0 || idx >= len(dateProps) {
			return
		}
		next := parseViewFilterConfig(targetView.FilterJSON)
		next.CalendarDateProp = dateProps[idx].ID
		closePop()
		a.saveViewFilterConfig(db, targetView, next)
	}
	left, top, fitH, _ := placePopover(c, cs.calendarPropMenuRect, design.AlignStart, 208, 160, 260)
	ui.Overlay(c, func() {
		design.NewPopover("col-cal-prop-pop").
			Menu().
			Width(208).
			Fit(fitH).
			MenuNav(design.MenuNav{
				Count: len(dateProps),
				Index: cs.calendarPropMenuIdx,
				OnIndex: func(next int) {
					cs.calendarPropMenuIdx = next
					a.st.Invalidate()
				},
				OnSelect: pick,
				OnClose:  closePop,
			}).
			OnClickOutside(closePop).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Show calendar by")
				for i, dp := range dateProps {
					prop := dp
					idx := i
					design.NewMenuItem("cal-dp-" + prop.ID).
						Icon("calendar").
						Label(prop.Name).
						Checked(curID == prop.ID).
						Selected(idx == cs.calendarPropMenuIdx).
						OnClick(func() { pick(idx) }).
						Render(c)
				}
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Visual Calendar Date Picker Popover (Collection cells, Record details, Template defaults, Date filters) ---

func parseISODate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t, true
		}
	}
	for _, layout := range []string{"Jan 2, 2006", "January 2, 2006", "2006/01/02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func isDynamicTodayTemplateVal(v string) bool {
	trimmed := strings.TrimSpace(v)
	return strings.EqualFold(trimmed, "@Today") || trimmed == "{{date}}"
}

func (a *App) openDatePickerPopover(kind, dbID, rowID, propOrRuleID, viewID, currentVal string, anchor ui.Rect) {
	cs := a.colState()
	wasSame := cs.datePickerOpen &&
		cs.datePickerKind == kind &&
		cs.datePickerDBID == dbID &&
		cs.datePickerRowID == rowID &&
		cs.datePickerPropID == propOrRuleID &&
		cs.datePickerViewID == viewID
	if kind == "cell" {
		a.closeCollectionPopovers()
	} else {
		cs.datePickerOpen = false
	}
	if wasSame {
		a.st.Invalidate()
		return
	}
	cs.datePickerOpen = true
	cs.datePickerKind = kind
	cs.datePickerDBID = dbID
	cs.datePickerRowID = rowID
	cs.datePickerPropID = propOrRuleID
	cs.datePickerViewID = viewID
	cs.datePickerRect = anchor
	if isDynamicTodayTemplateVal(currentVal) {
		now := a.templateNow()
		cs.datePickerYear = now.Year()
		cs.datePickerMonth = now.Month()
		cs.datePickerSelected = "@Today"
		cs.datePickerDraft = "@Today"
	} else if t, ok := parseISODate(currentVal); ok {
		cs.datePickerYear = t.Year()
		cs.datePickerMonth = t.Month()
		cs.datePickerSelected = t.Format("2006-01-02")
		cs.datePickerDraft = cs.datePickerSelected
	} else {
		now := a.templateNow()
		cs.datePickerYear = now.Year()
		cs.datePickerMonth = now.Month()
		cs.datePickerSelected = ""
		cs.datePickerDraft = ""
	}
	cs.datePickerFocusInput = true
	a.st.Invalidate()
}

func (a *App) renderDatePickerPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.datePickerOpen || cs.datePickerBlockID != targetBlock {
		return
	}
	if cs.datePickerDBID != "" && cs.datePickerDBID != db.ID {
		return
	}
	if cs.datePickerYear <= 0 || cs.datePickerMonth < time.January || cs.datePickerMonth > time.December {
		now := time.Now()
		cs.datePickerYear = now.Year()
		cs.datePickerMonth = now.Month()
	}

	kind := cs.datePickerKind
	rowID := cs.datePickerRowID
	propOrRuleID := cs.datePickerPropID

	closeDP := func() {
		cs.datePickerOpen = false
		cs.datePickerDBID = ""
		cs.datePickerKind = ""
		cs.datePickerRowID = ""
		cs.datePickerPropID = ""
		cs.datePickerViewID = ""
		cs.datePickerDraft = ""
		cs.datePickerFocusInput = false
		a.st.Invalidate()
	}

	commitDate := func(iso string) {
		val := strings.TrimSpace(iso)
		if kind == "filter" {
			next := parseViewFilterConfig(activeView.FilterJSON)
			for i := range next.Rules {
				if next.Rules[i].ID == propOrRuleID {
					next.Rules[i].Value = val
					cs.filterDrafts[activeView.ID+":"+propOrRuleID] = val
					break
				}
			}
			a.saveViewFilterConfig(db, activeView, next)
			closeDP()
			return
		}
		var targetProp *model.PropertyDefinition
		for i := range props {
			if props[i].ID == propOrRuleID {
				targetProp = &props[i]
				break
			}
		}
		if targetProp != nil {
			a.saveCollectionCellValue(rowID, *targetProp, val, false)
		}
		closeDP()
	}

	_, isTplRow := parseTemplateEditRowKey(rowID)
	nowForPicker := time.Now()
	if isTplRow {
		nowForPicker = a.templateNow()
	}
	todayISO := nowForPicker.Format("2006-01-02")
	year := cs.datePickerYear
	month := cs.datePickerMonth
	firstOfMonth := time.Date(year, month, 1, 0, 0, 0, 0, time.Local)
	startOffset := int(firstOfMonth.Weekday())
	daysInMonth := time.Date(year, month+1, 0, 0, 0, 0, 0, time.Local).Day()
	numWeeks := (startOffset + daysInMonth + 6) / 7
	if numWeeks < 5 {
		numWeeks = 5
	}
	gridStart := firstOfMonth.AddDate(0, 0, -startOffset)

	anchor := cs.datePickerRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 420, Y: 200, W: 140, H: 28}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 268, 384, 420)

	ui.Overlay(c, func() {
		design.NewPopover("col-date-picker-popover").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(closeDP).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					// 0. Dynamic "@Today" option when editing a Collection template's Date property
					if isTplRow {
						dynActive := isDynamicTodayTemplateVal(cs.datePickerDraft) || isDynamicTodayTemplateVal(cs.datePickerSelected)
						dynBtn := ui.ButtonBase(c.Key("dp-tpl-dynamic-today")).
							Label("@Today").
							Tooltip("Automatically fill the creation date when using this template").
							FillWidth().
							Height(28).
							Padding(0, 10).
							Radius(design.SurfaceRadiusControl()).
							Row().Gap(6).AlignItems(ui.Center).Justify(ui.SpaceBetween).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								commitDate("@Today")
							})
						dynFg := design.ColorBrandAccent()
						dynSubFg := design.ColorMutedForeground()
						if dynActive {
							dynBtn.Background(design.ColorBrandAccent())
							dynFg = design.ColorBrandAccentForeground()
							dynSubFg = dynFg
						} else if dynBtn.Hovered() {
							dynBtn.Background(design.ColorBrandAccentSoft()).Border(0.5, design.ColorBrandAccent())
						} else {
							dynBtn.Background(design.ColorBrandAccentSoft()).Border(0.5, design.ColorBorder())
						}
						dynBtn.Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								design.Icon(c, "calendar", 12, dynFg)
								ui.Text(c, "@Today").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(600).
									TextColor(dynFg)
							})
							ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Date when created").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10.5).
									TextColor(dynSubFg)
								ui.Text(c, "· "+formatDisplayDate(todayISO)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10.5).
									TextColor(dynSubFg)
								if dynActive {
									design.Icon(c, "check", 12, dynFg)
								}
							})
						})
					}

					// 1. Compact synced date text input so power users can type/paste YYYY-MM-DD directly
					draftTrim := strings.TrimSpace(cs.datePickerDraft)
					draftValid := draftTrim == "" || (isTplRow && isDynamicTodayTemplateVal(draftTrim))
					if !draftValid {
						_, draftValid = parseISODate(draftTrim)
					}
					draftInvalid := !draftValid
					var dpIn ui.Element
					dpFieldEl := design.NewField("dp-text-input").
						Size(design.FieldSm).
						LeadingIcon("calendar").
						Invalid(draftInvalid).
						Render(c, func(c *ui.Context) {
							prevDraft := cs.datePickerDraft
							in := ui.TextInputBase(c.Key("dp-text-input:input"), &cs.datePickerDraft).
								Label("Date input").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.MonoFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorForeground()).
								Placeholder("e.g. " + formatDisplayDate(todayISO)).
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnTextKey(func(k ui.TextKey) bool {
									if kind == "cell" && k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
										cs.datePickerDraft = k.Text()
										trimmed := strings.TrimSpace(cs.datePickerDraft)
										var commitVal string
										canCommit := false
										if trimmed == "" {
											commitVal = ""
											canCommit = true
										} else if isTplRow && isDynamicTodayTemplateVal(trimmed) {
											commitVal = "@Today"
											canCommit = true
										} else if t, ok := parseISODate(trimmed); ok {
											commitVal = t.Format("2006-01-02")
											canCommit = true
										}
										if !canCommit {
											a.st.Invalidate()
											return true
										}
										for i := range props {
											if props[i].ID == propOrRuleID {
												a.saveCollectionCellValue(rowID, props[i], commitVal, false)
												break
											}
										}
										delta := 1
										if k.Mods&ui.Shift != 0 {
											delta = -1
										}
										if a.stepCollectionTableCellFromPopover(db.ID, rowID, propOrRuleID, delta) {
											return true
										}
										closeDP()
										return true
									}
									return false
								})
							dpIn = in
							if cs.datePickerFocusInput {
								in.Focus()
								cs.datePickerFocusInput = false
							}
							if cs.datePickerDraft != prevDraft {
								if t, ok := parseISODate(cs.datePickerDraft); ok {
									cs.datePickerYear = t.Year()
									cs.datePickerMonth = t.Month()
									cs.datePickerSelected = t.Format("2006-01-02")
								}
							}
							if in.Submitted() {
								trimmed := strings.TrimSpace(cs.datePickerDraft)
								if trimmed == "" {
									commitDate("")
								} else if isTplRow && isDynamicTodayTemplateVal(trimmed) {
									commitDate("@Today")
								} else if t, ok := parseISODate(trimmed); ok {
									commitDate(t.Format("2006-01-02"))
								}
							}
						})
					design.AttachFieldFocus(dpFieldEl, dpIn)
					// Reserved fixed-height slot prevents vertical layout jump when manual date text turns invalid.
					var dpErrHint string
					if curTrim := strings.TrimSpace(cs.datePickerDraft); curTrim != "" {
						curValid := isTplRow && isDynamicTodayTemplateVal(curTrim)
						if !curValid {
							_, curValid = parseISODate(curTrim)
						}
						if !curValid {
							dpErrHint = "Invalid date — e.g. " + todayISO
							if isTplRow {
								dpErrHint = "Invalid date — e.g. " + todayISO + " or @Today"
							}
						}
					}
					ui.Row(c).Key("dp-err-slot").FillWidth().Height(15).AlignItems(ui.Center).Shrink(0).Children(func() {
						if dpErrHint != "" {
							ui.Text(c, dpErrHint).
								Font(theme.UIFamily()).
								FontSize(10.5).
								TextColor(design.ColorDestructive()).
								SingleLine()
						}
					})

					// 2. Month navigation header (< Month YYYY >)
					ui.Row(c).FillWidth().Height(26).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						design.GhostButton("dp-prev-month").
							Size(design.ButtonXs).
							Width(24).Height(24).PaddingX(0).
							Icon("chevron-left").
							Tooltip("Previous month").
							OnClick(func() {
								prev := time.Date(cs.datePickerYear, cs.datePickerMonth, 1, 0, 0, 0, 0, time.Local).AddDate(0, -1, 0)
								cs.datePickerYear = prev.Year()
								cs.datePickerMonth = prev.Month()
								a.st.Invalidate()
							}).
							Render(c).
							Label("Previous month")

						ui.Text(c, fmt.Sprintf("%s %d", month.String(), year)).
							Font(theme.UIFamily()).
							FontSize(12.5).
							FontWeight(600).
							TextColor(design.ColorForeground()).
							SingleLine()

						design.GhostButton("dp-next-month").
							Size(design.ButtonXs).
							Width(24).Height(24).PaddingX(0).
							Icon("chevron-right").
							Tooltip("Next month").
							OnClick(func() {
								next := time.Date(cs.datePickerYear, cs.datePickerMonth, 1, 0, 0, 0, 0, time.Local).AddDate(0, 1, 0)
								cs.datePickerYear = next.Year()
								cs.datePickerMonth = next.Month()
								a.st.Invalidate()
							}).
							Render(c).
							Label("Next month")
					})

					// 3. 7-column weekday header (Su Mo Tu We Th Fr Sa)
					ui.Row(c).FillWidth().Height(20).AlignItems(ui.Center).Children(func() {
						for _, wd := range []string{"Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"} {
							ui.Box(c).Grow(1).Shrink(1).Basis(0).Center().Children(func() {
								ui.Text(c, wd).
									Font(theme.UIFamily()).
									FontSize(10.5).
									FontWeight(600).
									TextColor(design.ColorMutedForeground()).
									SingleLine()
							})
						}
					})

					// 4. Calendar day grid (highlights Today with subtle outline/tint & selected date with Brand Accent)
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for wk := 0; wk < numWeeks; wk++ {
							ui.Row(c).FillWidth().Gap(2).AlignItems(ui.Center).Children(func() {
								for col := 0; col < 7; col++ {
									day := gridStart.AddDate(0, 0, wk*7+col)
									iso := day.Format("2006-01-02")
									inMonth := day.Month() == month && day.Year() == year
									isToday := iso == todayISO
									isSelected := cs.datePickerSelected != "" && iso == cs.datePickerSelected

									dayBtn := ui.ButtonBase(c.Key("dp-day-" + iso)).
										Label("Date " + iso).
										Grow(1).Shrink(1).Basis(0).Height(28).
										Radius(design.RadiusPill).
										Center().
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() {
											commitDate(iso)
										})
									fg := design.ColorForeground()
									weight := 400
									if !inMonth {
										fg = design.ColorPlaceholder()
									}
									if isSelected {
										dayBtn.Background(design.ColorBrandAccent())
										fg = design.ColorBrandAccentForeground()
										weight = 600
									} else if isToday {
										dayBtn.Background(design.ColorBrandAccentSoft()).Border(1, design.ColorBrandAccent())
										fg = design.ColorBrandAccent()
										weight = 600
									} else if dayBtn.Hovered() {
										dayBtn.Background(design.ColorWashHover())
									}
									dayBtn.Children(func() {
										ui.Text(c, strconv.Itoa(day.Day())).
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

					// 5. Footer quick actions: "Today" (or "Today (fixed date)" in template mode) + "Clear"
					design.Separator(c)
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						todayLabel := "Today"
						if isTplRow {
							todayLabel = "Today (fixed date)"
						}
						todayBtn := ui.ButtonBase(c.Key("dp-today")).
							Label(todayLabel).
							Height(24).
							Padding(0, 10).
							Radius(design.RadiusPill).
							Background(design.ColorBrandAccentSoft()).
							Row().Center().
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								commitDate(todayISO)
							})
						if todayBtn.Hovered() {
							todayBtn.Background(design.ColorWashActive())
						}
						todayBtn.Children(func() {
							ui.Text(c, todayLabel).
								Font(theme.UIFamily()).
								FontSize(11).
								FontWeight(600).
								TextColor(design.ColorBrandAccent()).
								SingleLine()
						})

						design.GhostButton("dp-clear").
							Size(design.ButtonXs).
							Label("Clear").
							OnClick(func() {
								commitDate("")
							}).
							Render(c)
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

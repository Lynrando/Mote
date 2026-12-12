package shell

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type boardCardDragPayload struct {
	NoteID string
	DBID   string
}

func (a *App) renderBoardGroupByPopover(c *ui.Context, db model.Database, views []model.View, props []model.PropertyDefinition, targetBlock string) {
	cs := a.colState()
	if !cs.groupByMenuOpen || cs.groupByTargetBlock != targetBlock {
		return
	}
	if cs.groupByTargetDBID != "" && cs.groupByTargetDBID != db.ID {
		return
	}
	var targetView model.View
	for _, v := range views {
		if v.ID == cs.groupByTargetView {
			targetView = v
			break
		}
	}
	if targetView.ID == "" {
		return
	}
	var groupable []model.PropertyDefinition
	for _, p := range props {
		if isSelectLikePropType(p.Type) {
			groupable = append(groupable, p)
		}
	}
	if len(groupable) == 0 {
		cs.groupByMenuOpen = false
		return
	}
	if cs.groupByMenuIdx < 0 || cs.groupByMenuIdx >= len(groupable) {
		cs.groupByMenuIdx = 0
	}
	curGroupBy := parseViewGroupByPropID(targetView)
	left, top, fitH, _ := placePopover(c, cs.groupByMenuRect, design.AlignStart, 212, 180, 280)
	closeGB := func() {
		cs.groupByMenuOpen = false
		cs.groupByTargetDBID = ""
		cs.groupByTargetBlock = ""
		a.st.Invalidate()
	}
	ui.Overlay(c, func() {
		design.NewPopover("col-groupby-popover").
			Menu().
			Width(212).
			Fit(fitH).
			MenuNav(design.MenuNav{
				Count: len(groupable),
				Index: cs.groupByMenuIdx,
				OnIndex: func(next int) {
					cs.groupByMenuIdx = next
					a.st.Invalidate()
				},
				OnSelect: func(idx int) {
					if idx >= 0 && idx < len(groupable) {
						a.setViewGroupByProp(db, targetView, groupable[idx].ID)
					}
				},
				OnClose: closeGB,
			}).
			OnClickOutside(closeGB).
			Render(c, func(c *ui.Context) {
				design.MenuLabel(c, "Group by")
				for i, p := range groupable {
					prop := p
					design.NewMenuItem("gb-prop-" + prop.ID).
						Icon(propTypeIcon(prop.Type)).
						Label(prop.Name).
						Checked(curGroupBy == prop.ID).
						Selected(i == cs.groupByMenuIdx).
						OnClick(func() {
							a.setViewGroupByProp(db, targetView, prop.ID)
						}).
						Render(c).
						Label("Group by: " + prop.Name)
				}
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderBoardAddGroupPopover(c *ui.Context, db model.Database, views []model.View, props []model.PropertyDefinition, targetBlock string) {
	cs := a.colState()
	if !cs.boardAddGroupOpen || cs.boardAddGroupDBID != db.ID || cs.boardAddGroupBlock != targetBlock {
		return
	}
	closePop := func() {
		cs.boardAddGroupOpen = false
		cs.boardAddGroupName = ""
	}
	var groupable []model.PropertyDefinition
	for _, p := range props {
		if isSelectLikePropType(p.Type) {
			groupable = append(groupable, p)
		}
	}
	commitGroup := func() {
		lbl := strings.TrimSpace(cs.boardAddGroupName)
		if lbl == "" {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			closePop()
			return
		}
		if len(groupable) == 0 {
			newOpt := collectionPropDraftOption{
				ID:    newOptionID(),
				Label: lbl,
				Color: "blue",
				Group: inferStatusGroup(lbl),
			}
			cfgJSON := encodePropertyConfig([]collectionPropDraftOption{newOpt}, model.PropVisibilityAlwaysShow, true)
			dbIDCopy := db.ID
			if _, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
				DatabaseID: &dbIDCopy,
				Name:       "Status",
				Type:       "status",
				ConfigJSON: cfgJSON,
			}); err != nil {
				a.ToastError("Failed to create Status property", err.Error())
				return
			}
		} else {
			groupProp := groupable[0]
			for _, v := range views {
				if v.ID == cs.boardAddGroupView {
					if wantID := parseViewGroupByPropID(v); wantID != "" {
						for _, gp := range groupable {
							if gp.ID == wantID {
								groupProp = gp
								break
							}
						}
					}
					break
				}
			}
			existingOpts := parsePropertyOptionsOrdered(groupProp.ConfigJSON)
			for _, ex := range existingOpts {
				if strings.EqualFold(strings.TrimSpace(ex.Label), lbl) {
					a.ToastError("Duplicate group", fmt.Sprintf("%q already exists", lbl))
					return
				}
			}
			color := collectionSemanticPalette[len(existingOpts)%len(collectionSemanticPalette)]
			grp := ""
			if groupProp.Type == "status" {
				grp = inferStatusGroup(lbl)
			}
			newOpt := collectionPropDraftOption{
				ID:    newOptionID(),
				Label: lbl,
				Color: color,
				Group: grp,
			}
			updatedOpts := append(existingOpts, newOpt)
			cfgJSON := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(groupProp.ConfigJSON), true)
			if _, err := ops.UpdateProperty(context.Background(), groupProp.ID, noteops.UpdatePropertyInput{
				ConfigJSON: &cfgJSON,
			}); err != nil {
				a.ToastError("Failed to add group", err.Error())
				return
			}
		}
		closePop()
		_ = a.st.Refresh(context.Background())
	}

	addGroupTitle := "Create Status group"
	if len(groupable) > 0 {
		activeGP := groupable[0]
		for _, v := range views {
			if v.ID == cs.boardAddGroupView {
				if wantID := parseViewGroupByPropID(v); wantID != "" {
					for _, gp := range groupable {
						if gp.ID == wantID {
							activeGP = gp
							break
						}
					}
				}
				break
			}
		}
		if nm := strings.TrimSpace(activeGP.Name); nm != "" {
			addGroupTitle = "Add option to " + nm
		}
	}

	anchor := cs.boardAddGroupRect
	if anchor.W <= 0 {
		anchor = ui.Rect{X: 320, Y: 180, W: 220, H: 32}
	}
	left, top, fitH, _ := placePopover(c, anchor, design.AlignStart, 240, 120, 180)
	ui.Overlay(c, func() {
		design.NewPopover("col-board-add-group-popover").
			Padded().
			Width(240).
			Fit(fitH).
			OnClickOutside(closePop).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, addGroupTitle).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(11.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())

					var grpIn ui.Element
					grpField := design.NewField("board-add-group-input").
						Size(design.FieldSm).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("board-add-group-input:input"), &cs.boardAddGroupName).
								Label("Group name…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Group name…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false).
								OnSubmit(func() { commitGroup() })
							grpIn = in
							if cs.boardAddGroupFocus {
								in.Focus()
								cs.boardAddGroupFocus = false
							}
						})
					design.AttachFieldFocus(grpField, grpIn)

					ui.Row(c).FillWidth().Justify(ui.End).Gap(6).AlignItems(ui.Center).Children(func() {
						design.GhostButton("board-add-group-cancel").Size(design.ButtonXs).Label("Cancel").OnClick(closePop).Render(c)
						design.PrimaryButton("board-add-group-create").Size(design.ButtonXs).Label("Create").OnClick(commitGroup).Render(c)
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

type boardLaneSpec struct {
	colKey        string
	optID         string
	label         string
	colorName     string
	optIdx        int
	colRows       []noteops.NoteSummary
	dropClearHint bool
	collapsed     bool
	width         float32
}

func (a *App) renderCollectionBoardPlaceholderOrView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	showTags bool,
	showEdited bool,
	showCreated bool,
	rows []noteops.NoteSummary,
	rowsVer uint64,
	totalRows int,
) {
	idx := a.workspaceIdx(snap)
	a.renderCollectionBoardView(c, snap, dbIdx, db, activeView, idx.dbSystemProps(db), props, visibleProps, showTags, showEdited, showCreated, rows, rowsVer, totalRows, false, "")
}

func (a *App) renderCollectionBoardView(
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
	boardScopeKey := keyScope + activeView.ID
	filterCfg := idx.viewFilterConfig(activeView)
	var groupableProps []model.PropertyDefinition
	for _, p := range allProps {
		if isSelectLikePropType(p.Type) {
			groupableProps = append(groupableProps, p)
		}
	}

	hasGroupProp := len(groupableProps) > 0
	var groupProp model.PropertyDefinition
	var opts []collectionPropDraftOption
	if hasGroupProp {
		groupProp = groupableProps[0]
		if wantID := filterCfg.GroupBy; wantID != "" {
			for _, gp := range groupableProps {
				if gp.ID == wantID {
					groupProp = gp
					break
				}
			}
		}
		if meta, ok := dbIdx.propMeta[groupProp.ID]; ok && meta.HasOptions {
			opts = meta.Options
		} else {
			opts = parsePropertyOptionsOrdered(groupProp.ConfigJSON)
		}
	}

	toggleBoardColCollapsed := func(colKey string) {
		next := parseViewFilterConfig(activeView.FilterJSON)
		if slices.Contains(next.CollapsedCols, colKey) {
			filtered := make([]string, 0, len(next.CollapsedCols))
			for _, k := range next.CollapsedCols {
				if k != colKey {
					filtered = append(filtered, k)
				}
			}
			next.CollapsedCols = filtered
		} else {
			next.CollapsedCols = append(next.CollapsedCols, colKey)
		}
		a.saveViewFilterConfig(db, activeView, next)
	}

	wasDraggingBoard := cs.boardDraggingDBID == db.ID
	anyDraggingBoard := false

	ui.Column(c).Key("col-board-" + keyScope + activeView.ID).FillWidth().Gap(10).Children(func() {
		// Group by switcher + Hide empty columns toggle bar
		if len(groupableProps) > 1 || (hasGroupProp && !(isEmbedded && cs.embedReadOnly)) {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				if len(groupableProps) > 1 {
					gbOpen := cs.groupByMenuOpen && cs.groupByTargetView == activeView.ID && cs.groupByTargetBlock == blockID
					gbChev := "chevron-down"
					if gbOpen {
						gbChev = "chevron-up"
					}
					var gbBtn ui.Element
					gbBtn = design.GhostButton("board-groupby-" + keyScope + activeView.ID).
						Size(design.ButtonXs).
						Icon(propTypeIcon(groupProp.Type)).
						Label("Group by: " + groupProp.Name).
						IconEnd(gbChev).
						Selected(gbOpen).
						Tooltip("Change board grouping").
						OnClick(func() {
							was := cs.groupByMenuOpen && cs.groupByTargetView == activeView.ID && cs.groupByTargetBlock == blockID
							a.closeCollectionPopovers()
							if !was {
								cs.groupByMenuOpen = true
								cs.groupByTargetDBID = db.ID
								cs.groupByTargetView = activeView.ID
								cs.groupByTargetBlock = blockID
								cs.groupByMenuIdx = 0
								cs.groupByMenuRect = gbBtn.Bounds()
							}
						}).
						Render(c).
						Label("Group by")
				}
				if hasGroupProp && !(isEmbedded && cs.embedReadOnly) {
					hideIcon := "eye-off"
					if filterCfg.HideEmptyCols {
						hideIcon = "eye"
					}
					design.GhostButton("board-hide-empty-" + keyScope + activeView.ID).
						Size(design.ButtonXs).
						Icon(hideIcon).
						Label("Hide empty columns").
						Selected(filterCfg.HideEmptyCols).
						Tooltip("Hide columns with zero cards").
						OnClick(func() {
							next := parseViewFilterConfig(activeView.FilterJSON)
							next.HideEmptyCols = !next.HideEmptyCols
							a.saveViewFilterConfig(db, activeView, next)
						}).
						Render(c)
				}
			})
		}

		if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(filterCfg) {
			ui.Column(c).FillWidth().Padding(28, 16).Center().Gap(8).
				Radius(design.SurfaceRadiusCard()).Border(1, design.ColorBorder()).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					if !(isEmbedded && cs.embedReadOnly) {
						design.OutlineButton("board-clear-flt").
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

		// Memoize Board lane buckets keyed by (effectiveRowsVer, groupByPropID, propsSig).
		bKey := boardBucketsCacheKey{
			effectiveRowsVer: rowsVer,
			groupByPropID:    groupProp.ID,
			propsSig:         dbIdx.propsSig,
			hasGroupProp:     hasGroupProp,
		}
		var (
			buckets    map[string][]noteops.NoteSummary
			optIDByVal map[string]string
			ungrouped  []noteops.NoteSummary
		)
		if snap.Version > 0 && rowsVer > 0 {
			if cached := cs.boardBucketsCache[boardScopeKey]; cached != nil && cached.key == bKey {
				buckets = cached.buckets
				optIDByVal = cached.optIDByVal
				ungrouped = cached.ungrouped
			}
		}
		if optIDByVal == nil {
			buckets = make(map[string][]noteops.NoteSummary, len(opts)+1)
			optIDByVal = make(map[string]string, len(opts)*2)
			for _, o := range opts {
				optIDByVal[o.ID] = o.ID
				optIDByVal[o.Label] = o.ID
			}
			if hasGroupProp {
				gpIdx := dbIdx.propIndex(groupProp.ID)
				for _, r := range rows {
					var val string
					if ri := dbIdx.rowIndex(r.ID); ri >= 0 && gpIdx >= 0 {
						val = dbIdx.decodedCellAt(ri, gpIdx).Text
					} else if dv, ok := dbIdx.decodedCell(r.ID, groupProp.ID); ok {
						val = dv.Text
					}
					if oid, ok := optIDByVal[val]; ok {
						buckets[oid] = append(buckets[oid], r)
					} else {
						ungrouped = append(ungrouped, r)
					}
				}
			} else {
				ungrouped = rows
			}
			if snap.Version > 0 && rowsVer > 0 {
				if cs.boardBucketsCache == nil {
					cs.boardBucketsCache = make(map[string]*cachedBoardBuckets, 4)
				} else if len(cs.boardBucketsCache) >= 16 {
					clear(cs.boardBucketsCache)
				}
				cs.boardBucketsCache[boardScopeKey] = &cachedBoardBuckets{
					key:        bKey,
					buckets:    buckets,
					optIDByVal: optIDByVal,
					ungrouped:  ungrouped,
				}
			}
		}

		// Horizontal columns layout with lane virtualization (+1 lane overscan).
		var laneBuf [16]boardLaneSpec
		var laneWBuf [16]float32
		lanes := laneBuf[:0]
		laneWidths := laneWBuf[:0]
		appendLane := func(colKey, optID, label, colorName string, optIdx int, colRows []noteops.NoteSummary, dropClearHint bool) {
			collapsed := slices.Contains(filterCfg.CollapsedCols, colKey) && !dropClearHint
			colW := float32(256)
			if collapsed {
				colW = 48
			}
			lanes = append(lanes, boardLaneSpec{
				colKey:        colKey,
				optID:         optID,
				label:         label,
				colorName:     colorName,
				optIdx:        optIdx,
				colRows:       colRows,
				dropClearHint: dropClearHint,
				collapsed:     collapsed,
				width:         colW,
			})
			laneWidths = append(laneWidths, colW)
		}
		if !hasGroupProp {
			appendLane("no-status", "", "Ungrouped", "slate", -1, ungrouped, false)
		} else {
			for i, o := range opts {
				colRows := buckets[o.ID]
				if filterCfg.HideEmptyCols && len(colRows) == 0 && !wasDraggingBoard {
					continue
				}
				appendLane(o.ID, o.ID, o.Label, o.Color, i, colRows, false)
			}
			emptyGroupLabel := "Ungrouped"
			if gpName := strings.TrimSpace(groupProp.Name); gpName != "" {
				emptyGroupLabel = "No " + strings.ToLower(gpName)
			}
			if len(ungrouped) > 0 || len(opts) == 0 {
				appendLane("no-status", "", emptyGroupLabel, "slate", -1, ungrouped, false)
			} else if wasDraggingBoard {
				appendLane("no-status", "", emptyGroupLabel, "slate", -1, nil, true)
			}
		}
		boardHState := cs.getScrollState(&cs.boardHScroll, boardScopeKey)
		const boardLaneGap float32 = 12
		colScroll := ui.ScrollHorizontal(c).Key("board-hscroll-" + boardScopeKey).TrackScroll(boardHState).FillWidth()
		if bw := colScroll.Bounds().W; bw > 0 {
			cs.setViewportDim(&cs.boardViewportW, boardScopeKey, bw)
		}
		laneVPW := cs.boardViewportW[boardScopeKey]
		if wasDraggingBoard {
			laneVPW = 0 // Keep all drop-target lanes live while actively dragging a card.
		}
		firstLane, lastLane, leftLaneW, rightLaneW := computeHorizontalVisibleWindow(laneWidths, boardLaneGap, 0, boardHState.X, laneVPW, 1)
		design.ApplyScrollbar(colScroll, 0)
		colScroll.Children(func() {
			ui.Row(c).Gap(0).AlignItems(ui.Start).Padding(2, 2, 8, 2).Children(func() {
				boardHeightLRU := cs.getHeightLRU(&cs.boardCardHeights, activeView.ID)
				renderColumn := func(lane boardLaneSpec) {
					colKey, optID, label, colorName, optIdx, colRows, dropClearHint := lane.colKey, lane.optID, lane.label, lane.colorName, lane.optIdx, lane.colRows, lane.dropClearHint
					collapsed := lane.collapsed
					colW := lane.width
					colBox := ui.Column(c).Key("board-col-"+keyScope+colKey).
						Width(colW).
						Shrink(0).
						Padding(10).
						Gap(8).
						Radius(design.SurfaceRadiusCard()).
						Background(design.ColorSurfaceSubtle()).
						Border(1, design.ColorBorder()).
						Transition(design.WithMotion(c, design.TransitionColors()))
					if dropClearHint {
						colBox.BorderStyle(ui.BorderDashed)
					}

					if hasGroupProp {
						dragOver := false
						if p, ok := ui.DragOver[boardCardDragPayload](colBox); ok && p.NoteID != "" && p.DBID == db.ID {
							dragOver = true
						}
						if p, ok := ui.Drop[boardCardDragPayload](colBox); ok && p.NoteID != "" && p.DBID == db.ID {
							dv, _ := dbIdx.decodedCell(p.NoteID, groupProp.ID)
							curOptID := optIDByVal[dv.Text]
							if curOptID != optID {
								a.saveCollectionCellValue(p.NoteID, groupProp, optID, false)
							}
						}
						if dragOver {
							colBox.Background(design.ColorBrandAccentSoft()).
								Border(1, design.ColorBrandAccent())
						}
					}

					if collapsed {
						colBox.MinHeight(120).AlignItems(ui.Center).
							Tooltip(fmt.Sprintf("%s (%d) · click to expand", label, len(colRows)))
						colBox.Children(func() {
							design.GhostButton("board-col-expand-" + keyScope + colKey).
								Size(design.ButtonXs).
								Width(26).Height(26).PaddingX(0).
								Icon("chevron-right").
								Tooltip("Expand " + label).
								OnClick(func() { toggleBoardColCollapsed(colKey) }).
								Render(c).
								Label("Expand column: " + label)
							if optID != "" {
								_, _, dot := design.SemanticTagColors(colorName)
								ui.Box(c).Size(8, 8).Radius(4).Background(dot).Shrink(0)
							}
							ui.Text(c, strconv.Itoa(len(colRows))).
								Font(theme.UIFamily()).FontSize(11).FontWeight(600).
								TextColor(design.ColorMutedForeground()).SingleLine()
							ui.Text(c, truncateRunes(label, 4)).
								Font(theme.UIFamily()).FontSize(10).
								TextColor(design.ColorMutedForeground()).SingleLine()
						})
						return
					}

					cardR := design.InnerRadius(design.SurfaceRadiusCard(), 10)

					colBox.Children(func() {
						// Column Header (count pill + reserved-slot "..." column actions menu)
						colHdrRow := ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6)
						colHdrHovered := colHdrRow.Hovered()
						colMenuOpen := cs.boardColMenuOpen && cs.boardColMenuDBID == db.ID && cs.boardColMenuViewID == activeView.ID && cs.boardColMenuBlockID == blockID && cs.boardColMenuOptID == colKey
						colHdrRow.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Shrink(1).MinWidth(0).Children(func() {
								if optID != "" {
									renderSemanticPill(c, label, colorName)
								} else {
									ui.Text(c, label).Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
								}
								ui.Text(c, strconv.Itoa(len(colRows))).Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(0)
							})
							if !(isEmbedded && cs.embedReadOnly) && !dropClearHint {
								menuOp := float32(0)
								if colHdrHovered || colMenuOpen {
									menuOp = 1
								}
								menuSlot := ui.Box(c).Key("board-col-more-slot-"+keyScope+colKey).Size(22, 22).Center().Shrink(0)
								design.AnimateOpacity(c, menuSlot, menuOp).Children(func() {
									var moreBtn ui.Element
									moreBtn = design.GhostButton("board-col-more-" + keyScope + colKey).
										Size(design.ButtonXs).
										Width(22).Height(22).PaddingX(0).
										Icon("ellipsis").
										Tooltip("Column options").
										Selected(colMenuOpen).
										OnClick(func() {
											was := colMenuOpen
											a.closeCollectionPopovers()
											if !was {
												cs.boardColMenuOpen = true
												cs.boardColMenuDBID = db.ID
												cs.boardColMenuViewID = activeView.ID
												cs.boardColMenuBlockID = blockID
												cs.boardColMenuPropID = groupProp.ID
												cs.boardColMenuOptID = colKey
												cs.boardColMenuOptIdx = optIdx
												cs.boardColMenuRename = label
												cs.boardColMenuRenameOrig = label
												cs.boardColMenuFocus = false
												cs.boardColMenuRect = moreBtn.Bounds()
												a.st.Invalidate()
											}
										}).
										Render(c).
										Label("Column options: " + label)
								})
							}
						})

						if dropClearHint && len(colRows) == 0 {
							ui.Row(c).FillWidth().Padding(14, 8).Center().Children(func() {
								ui.Text(c, "Drop here to clear "+strings.ToLower(strings.TrimSpace(groupProp.Name))).
									Font(theme.UIFamily()).FontSize(11).
									TextColor(design.ColorMutedForeground())
							})
							return
						}

						// Cards in column (draggable across columns, Liquid Glass card styling + vertical-only hover lift).
						const boardColVirtThreshold = 24
						const boardColOverscan = 5
						const boardCardGap float32 = 8
						renderBoardCard := func(r noteops.NoteSummary) ui.Element {
							row := r
							isSel := cs.selectedRows[row.ID]
							isPeek := cs.peekNoteID == row.ID
							chkClicked := false
							var card ui.Element
							card = ui.ButtonBase(c.Key("board-card-"+keyScope+row.ID)).
								Label("Card: "+noteDisplayTitle(row.Title, row.Excerpt)).
								FillWidth().
								Padding(10, 12).
								Radius(cardR).
								Column().Gap(6).AlignItems(ui.Start).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionCardHover())).
								Drag(boardCardDragPayload{NoteID: row.ID, DBID: db.ID}).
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
							if card.Dragging() {
								anyDraggingBoard = true
							}
							cardHovered := card.Hovered()
							if card.Pressed() {
								cs.peekTriggerPressed = true
							}
							design.ApplyGlassCardState(c, card, cardR, isSel || isPeek, cardHovered)
							if cardHovered && !isSel && !isPeek && !c.Preferences().ReduceMotion {
								card.Translate(0, -1.5)
							}
							card.Children(func() {
								ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
									ui.Text(c, noteDisplayTitle(row.Title, row.Excerpt)).
										Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).
										TextColor(design.ColorForeground()).SingleLine().Grow(1).Shrink(1).MinWidth(0)
									if !isEmbedded {
										chkOpacity := float32(0)
										if isSel || cardHovered || len(cs.selectedRows) > 0 {
											chkOpacity = 1
										}
										chkSlot := ui.Box(c).Key("board-chk-slot-" + keyScope + row.ID).Width(16).Height(16).Center().Shrink(0)
										design.AnimateOpacity(c, chkSlot, chkOpacity).Children(func() {
											design.Checkbox(c, isSel,
												design.WithCheckboxID("board-chk-"+keyScope+row.ID),
												design.WithCheckboxOnClick(func() {
													chkClicked = true
													a.toggleCollectionRowSelection(row.ID, rows, c.Modifiers()&ui.Shift != 0)
												}),
											)
										})
									}
								})

								if sysProps.Content && strings.TrimSpace(row.Excerpt) != "" {
									exPlain, exSegs := cs.parseMiniPlainCached(row.Excerpt, 72)
									a.renderMiniTextBlock(c, "", exPlain, exSegs, miniTextOpts{
										fontSize:   11.5,
										lineHeight: 16,
										maxLines:   2,
										color:      design.ColorMutedForeground(),
									})
								}

								excludeID := ""
								if hasGroupProp {
									excludeID = groupProp.ID
								}
								a.renderCardPropSummaryChips(c, dbIdx, row, visibleProps, excludeID)

								if showTags && len(row.Tags) > 0 {
									ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
										for _, t := range row.Tags {
											a.renderCollectionGlobalTagPill(c, snap, t)
										}
									})
								}

								bothTS := showEdited && showCreated && row.UpdatedAt > 0 && row.CreatedAt > 0
								if (showEdited && row.UpdatedAt > 0) || (showCreated && row.CreatedAt > 0) {
									ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
										if showEdited && row.UpdatedAt > 0 {
											ts := formatRelativeTime(row.UpdatedAt)
											if bothTS {
												ts = "Edited " + ts
											}
											ui.Text(c, ts).
												Font(theme.UIFamily()).FontSize(10.5).
												TextColor(design.ColorMutedForeground()).SingleLine()
										}
										if showCreated && row.CreatedAt > 0 {
											ts := "Created " + formatRelativeTime(row.CreatedAt)
											ui.Text(c, ts).
												Font(theme.UIFamily()).FontSize(10.5).
												TextColor(design.ColorMutedForeground()).SingleLine()
										}
									})
								}
							})
							return card
						}

						if len(colRows) > boardColVirtThreshold {
							colStateKey := keyScope + activeView.ID + ":" + colKey
							vscState := cs.getScrollState(&cs.boardColScroll, colStateKey)
							colMaxH := float32(480)
							if !isEmbedded {
								vh := cs.viewViewportH
								if vh <= 0 {
									vh = 680
								}
								colMaxH = max(420, vh-130)
							}
							defaultCardH := float32(72)
							if sysProps.Content {
								defaultCardH += 24
							}
							if showEdited {
								defaultCardH += 16
							}
							laneBIT := cs.getHeightBIT(&cs.boardLaneBITs, colStateKey)
							if rowsVer == 0 || laneBIT.gen != rowsVer || laneBIT.n != len(colRows) || laneBIT.defH != defaultCardH || laneBIT.gap != float64(boardCardGap) {
								laneBIT.gen = rowsVer
								laneBIT.defH = defaultCardH
								laneBIT.reset(len(colRows), boardCardGap, func(i int) float32 {
									if h, ok := boardHeightLRU.Get(colRows[i].ID); ok && h > 0 {
										return h
									}
									return defaultCardH
								})
							}
							firstC, lastC, topH, botH := laneBIT.window(vscState.Y, colMaxH, boardColOverscan)

							vsc := ui.Scroll(c).Key("board-col-vscroll-" + colStateKey).TrackScroll(vscState).FillWidth().MaxHeight(colMaxH)
							design.ApplyScrollbar(vsc, 0)
							vsc.Children(func() {
								ui.Column(c).FillWidth().Gap(0).Children(func() {
									if topH > 0 {
										ui.Box(c).Key("board-col-vtop-" + colKey).FillWidth().Height(topH).Shrink(0)
									}
									if firstC < lastC {
										ui.Column(c).FillWidth().Gap(boardCardGap).Children(func() {
											for ci := firstC; ci < lastC; ci++ {
												r := colRows[ci]
												cardEl := renderBoardCard(r)
												if h := cardEl.Bounds().H; h > 20 {
													if prev, existed := boardHeightLRU.Set(r.ID, h); !existed || math.Abs(float64(h-prev)) >= 0.25 {
														laneBIT.update(ci, h)
													}
												}
											}
										})
									}
									if botH > 0 {
										ui.Box(c).Key("board-col-vbot-" + colKey).FillWidth().Height(botH).Shrink(0)
									}
								})
							})
						} else {
							for _, r := range colRows {
								renderBoardCard(r)
							}
						}

						// Calm structured bottom "+ New" button inside each column (omitted in read-only embeds)
						if !(isEmbedded && cs.embedReadOnly) {
							newCardBtn := ui.ButtonBase(c.Key("board-new-"+colKey)).
								Label("New card in "+label).
								Tooltip(newRecordTooltipIndexed(dbIdx)).
								FillWidth().
								Height(30).
								Padding(0, 8).
								Radius(cardR).
								Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
								FocusRing(false).
								Cursor(ui.CursorPointer).
								OnClick(func() {
									propID := ""
									if hasGroupProp {
										propID = groupProp.ID
									}
									a.createCollectionRecordFromView(db.ID, allProps, activeView, propID, optID)
								})
							if newCardBtn.Pressed() {
								cs.peekTriggerPressed = true
							}
							if newCardBtn.Hovered() {
								newCardBtn.Background(design.ColorWashHover())
							}
							newCardBtn.Children(func() {
								design.Icon(c, "plus", 13, design.ColorMutedForeground())
								ui.Text(c, "New").
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FontWeight(500).
									TextColor(design.ColorMutedForeground()).
									SingleLine()
							})
						}
					})
				}

				if leftLaneW > 0 {
					ui.Box(c).Width(leftLaneW).Shrink(0)
				}
				if firstLane < lastLane {
					ui.Row(c).Gap(boardLaneGap).AlignItems(ui.Start).Children(func() {
						for li := firstLane; li < lastLane; li++ {
							renderColumn(lanes[li])
						}
					})
				}
				if rightLaneW > 0 {
					ui.Box(c).Width(rightLaneW).Shrink(0)
				}

				// Trailing structured calm muted "+ Add group" column button (omitted in read-only previews)
				if !(isEmbedded && cs.embedReadOnly) {
					addCol := ui.Column(c).Key("board-add-group-col-"+keyScope+activeView.ID).Width(200).Shrink(0).Padding(4, 0, 0, 0)
					if len(lanes) > 0 {
						addCol.Margin(0, 0, 0, boardLaneGap)
					}
					addCol.Children(func() {
						addGroupBtn := ui.ButtonBase(c.Key("board-add-group-"+keyScope+activeView.ID)).
							Label("Add group").
							Height(30).
							Padding(0, 10).
							Radius(design.SurfaceRadiusControl()).
							Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer)
						addGroupBtn.OnClick(func() {
							was := cs.boardAddGroupOpen && cs.boardAddGroupDBID == db.ID && cs.boardAddGroupView == activeView.ID && cs.boardAddGroupBlock == blockID
							a.closeCollectionPopovers()
							if !was {
								cs.boardAddGroupOpen = true
								cs.boardAddGroupDBID = db.ID
								cs.boardAddGroupView = activeView.ID
								cs.boardAddGroupBlock = blockID
								cs.boardAddGroupName = ""
								cs.boardAddGroupFocus = true
								cs.boardAddGroupRect = addGroupBtn.Bounds()
								a.st.Invalidate()
							}
						})
						if addGroupBtn.Hovered() || (cs.boardAddGroupOpen && cs.boardAddGroupDBID == db.ID && cs.boardAddGroupView == activeView.ID && cs.boardAddGroupBlock == blockID) {
							addGroupBtn.Background(design.ColorWashHover())
						}
						addGroupBtn.Children(func() {
							design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
							ui.Text(c, "Add group").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						})
					})
				}
			})
		})
	})
	if anyDraggingBoard {
		cs.boardDraggingDBID = db.ID
	} else if cs.boardDraggingDBID == db.ID {
		cs.boardDraggingDBID = ""
	}
}

func (a *App) renderBoardColumnMenuPopover(
	c *ui.Context,
	db model.Database,
	views []model.View,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.boardColMenuOpen || cs.boardColMenuDBID != db.ID || cs.boardColMenuBlockID != targetBlock {
		return
	}
	var targetView model.View
	for _, v := range views {
		if v.ID == cs.boardColMenuViewID {
			targetView = v
			break
		}
	}
	if targetView.ID == "" {
		return
	}
	var groupProp *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.boardColMenuPropID {
			cp := props[i]
			groupProp = &cp
			break
		}
	}
	colKey := cs.boardColMenuOptID
	isOptionCol := groupProp != nil && colKey != "no-status" && colKey != ""
	var opts []collectionPropDraftOption
	optIdx := -1
	if isOptionCol {
		opts = a.cachedPropOptions(db.ID, *groupProp)
		for i, o := range opts {
			if o.ID == colKey {
				optIdx = i
				break
			}
		}
		if optIdx < 0 {
			isOptionCol = false
		}
	}
	filterCfg := parseViewFilterConfig(targetView.FilterJSON)
	isCollapsed := slices.Contains(filterCfg.CollapsedCols, colKey)

	closeMenu := func() {
		cs.boardColMenuOpen = false
		cs.boardColMenuDBID = ""
		cs.boardColMenuViewID = ""
		cs.boardColMenuBlockID = ""
		cs.boardColMenuPropID = ""
		cs.boardColMenuOptID = ""
		cs.boardColMenuFocus = false
		a.st.Invalidate()
	}
	saveOpts := func(nextOpts []collectionPropDraftOption) bool {
		ops := a.st.NoteOps()
		if ops == nil || groupProp == nil {
			return false
		}
		cfgJSON := encodePropertyConfig(nextOpts, parsePropertyRecordVisibility(groupProp.ConfigJSON), true)
		if _, err := ops.UpdateProperty(context.Background(), groupProp.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfgJSON,
		}); err != nil {
			a.ToastError("Failed to update column", err.Error())
			return false
		}
		_ = a.st.Refresh(context.Background())
		return true
	}
	commitRename := func() {
		if !isOptionCol || optIdx < 0 || optIdx >= len(opts) {
			return
		}
		desired := strings.TrimSpace(cs.boardColMenuRename)
		if desired == "" || desired == opts[optIdx].Label {
			return
		}
		for i, o := range opts {
			if i != optIdx && strings.EqualFold(strings.TrimSpace(o.Label), desired) {
				a.ToastError("Duplicate group", fmt.Sprintf("%q already exists", desired))
				cs.boardColMenuRename = opts[optIdx].Label
				return
			}
		}
		nextOpts := append([]collectionPropDraftOption(nil), opts...)
		nextOpts[optIdx].Label = desired
		if saveOpts(nextOpts) {
			cs.boardColMenuRenameOrig = desired
		}
	}

	estH := float32(104)
	if isOptionCol {
		estH = 228
	}
	left, top, fitH, _ := placePopover(c, cs.boardColMenuRect, design.AlignEnd, 224, estH, 320)
	ui.Overlay(c, func() {
		design.NewPopover("board-col-menu-pop").
			Padded().
			Width(224).
			Fit(fitH).
			OnClickOutside(func() {
				commitRename()
				closeMenu()
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					if isOptionCol {
						var rnIn ui.Element
						rnField := design.NewField("bcol-rename").
							Size(design.FieldSm).
							Render(c, func(c *ui.Context) {
								in := ui.TextInputBase(c.Key("bcol-rename:input"), &cs.boardColMenuRename).
									Label("Column name").
									Grow(1).FillHeight().MinWidth(0).
									Font(theme.UIFamily()).FontSize(design.TextXS).
									TextColor(design.ColorForeground()).
									Placeholder("Group name…").
									PlaceholderColor(design.ColorFieldPlaceholder()).
									CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
									FocusRing(false).
									OnTextKey(func(k ui.TextKey) bool {
										if k.Key == ui.KeyEscape {
											cs.boardColMenuRename = cs.boardColMenuRenameOrig
											k.SetText(cs.boardColMenuRenameOrig)
											closeMenu()
											return true
										}
										return false
									})
								rnIn = in
								if in.Submitted() {
									commitRename()
									closeMenu()
								} else if in.FocusLeft() {
									commitRename()
								}
							})
						design.AttachFieldFocus(rnField, rnIn)

						ui.Row(c).FillWidth().Padding(2, 2).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							curCol := opts[optIdx].Color
							for _, cn := range collectionSemanticPalette {
								colName := cn
								bg, _, dot := design.SemanticTagColors(colName)
								sw := ui.ButtonBase(c.Key("bcol-color-"+colName)).
									Label("Column color: "+colName).
									Tooltip(strings.ToUpper(colName[:1])+colName[1:]).
									Size(24, 24).Radius(design.RadiusPill).
									Center().Background(bg).
									FocusRing(false).Cursor(ui.CursorPointer).
									OnClick(func() {
										nextOpts := append([]collectionPropDraftOption(nil), opts...)
										nextOpts[optIdx].Color = colName
										saveOpts(nextOpts)
									})
								if curCol == colName {
									sw.Border(1.5, design.ColorBrandAccent())
								} else {
									sw.Border(0.5, design.ColorBorder())
								}
								sw.Children(func() {
									ui.Box(c).Size(9, 9).Radius(4.5).Background(dot)
								})
							}
						})

						design.Separator(c)

						design.NewMenuItem("bcol-move-left").
							Icon("arrow-left").
							Label("Move left").
							Disabled(optIdx <= 0).
							OnClick(func() {
								if optIdx > 0 {
									nextOpts := append([]collectionPropDraftOption(nil), opts...)
									nextOpts[optIdx-1], nextOpts[optIdx] = nextOpts[optIdx], nextOpts[optIdx-1]
									saveOpts(nextOpts)
								}
							}).
							Render(c)
						design.NewMenuItem("bcol-move-right").
							Icon("arrow-right").
							Label("Move right").
							Disabled(optIdx >= len(opts)-1).
							OnClick(func() {
								if optIdx >= 0 && optIdx < len(opts)-1 {
									nextOpts := append([]collectionPropDraftOption(nil), opts...)
									nextOpts[optIdx], nextOpts[optIdx+1] = nextOpts[optIdx+1], nextOpts[optIdx]
									saveOpts(nextOpts)
								}
							}).
							Render(c)
						design.Separator(c)
					}

					colLbl := "Collapse column"
					colIcon := "chevron-left"
					if isCollapsed {
						colLbl = "Expand column"
						colIcon = "chevron-right"
					}
					design.NewMenuItem("bcol-collapse").
						Icon(colIcon).
						Label(colLbl).
						OnClick(func() {
							next := parseViewFilterConfig(targetView.FilterJSON)
							if isCollapsed {
								filtered := make([]string, 0, len(next.CollapsedCols))
								for _, k := range next.CollapsedCols {
									if k != colKey {
										filtered = append(filtered, k)
									}
								}
								next.CollapsedCols = filtered
							} else {
								next.CollapsedCols = append(next.CollapsedCols, colKey)
							}
							closeMenu()
							a.saveViewFilterConfig(db, targetView, next)
						}).
						Render(c)

					design.NewMenuItem("bcol-hide-empty").
						Icon("eye-off").
						Label("Hide empty columns").
						Checked(filterCfg.HideEmptyCols).
						OnClick(func() {
							next := parseViewFilterConfig(targetView.FilterJSON)
							next.HideEmptyCols = !next.HideEmptyCols
							closeMenu()
							a.saveViewFilterConfig(db, targetView, next)
						}).
						Render(c)
				})
				if c.Shortcut(0, ui.KeyEscape) {
					closeMenu()
				}
			}).
			Modal().
			Absolute().Left(left).Top(top)
	})
}

package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
)

// --- Flush Full-Width Resizable Mote Table (100% width even with 0 properties, per-view column widths) ---

func (a *App) renderColumnResizeHandle(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	colKey string,
	colLabel string,
	propType string,
	curW float32,
	showAffordance bool,
) {
	cs := a.colState()
	handle := ui.Box(c).Key("col-resize-" + colKey).
		Label("Resize column: " + colLabel).
		Width(6).
		Shrink(0).
		FillHeight().
		Cursor(ui.CursorResizeEW)
	hBounds := handle.Bounds()
	handle.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			cs.resizingViewID = activeView.ID
			cs.resizingColKey = colKey
			cs.resizingStartX = hBounds.X + ev.X
			cs.resizingStartW = curW
			cs.resizingLiveW = curW
			a.st.Invalidate()
			return true
		case ui.InputPointerMove:
			if cs.resizingViewID != activeView.ID || cs.resizingColKey != colKey {
				return false
			}
			winX := hBounds.X + ev.X
			nextW := clampCollectionColumnWidth(colKey, propType, cs.resizingStartW+(winX-cs.resizingStartX))
			if nextW != cs.resizingLiveW {
				cs.resizingLiveW = nextW
				a.st.Invalidate()
			}
			return true
		case ui.InputPointerUp:
			if cs.resizingViewID != activeView.ID || cs.resizingColKey != colKey {
				return false
			}
			finalW := clampCollectionColumnWidth(colKey, propType, cs.resizingLiveW)
			cs.resizingViewID = ""
			cs.resizingColKey = ""
			if !ev.Canceled {
				a.persistViewColumnWidth(db, activeView, sysProps, allProps, colKey, propType, finalW)
			}
			a.st.Invalidate()
			return true
		}
		return false
	})

	activeDrag := cs.resizingViewID == activeView.ID && cs.resizingColKey == colKey
	hovered := handle.Hovered()
	handle.Children(func() {
		if activeDrag || hovered {
			ui.Row(c).Fill().Center().Children(func() {
				ui.Box(c).Width(2).FillHeight().Radius(1).Background(design.ColorBrandAccent())
			})
		} else if showAffordance {
			ui.Row(c).Fill().Center().Children(func() {
				ui.Box(c).Width(1).Height(16).Background(design.ColorBorder())
			})
		}
	})
}

func (a *App) toggleViewSystemHeaderSort(db model.Database, view model.View, propKey string) {
	rules := parseViewSortRules(view.SortJSON)
	initDir := "asc"
	if propKey == viewSysPropEdited || propKey == viewSysPropCreated {
		initDir = "desc"
	}
	if len(rules) > 0 && rules[0].PropID == propKey {
		nextDir := "desc"
		if rules[0].Dir == "desc" {
			nextDir = "asc"
		}
		next := append([]viewSortRule(nil), rules...)
		next[0].Dir = nextDir
		a.saveViewSortRules(db, view, next)
		return
	}
	next := []viewSortRule{{PropID: propKey, Dir: initDir}}
	for _, r := range rules {
		if r.PropID != propKey {
			next = append(next, r)
		}
	}
	a.saveViewSortRules(db, view, next)
}

func (a *App) stepCollectionTableCell(dbID, rowID, currentPropID string, delta int) bool {
	return a.stepCollectionTableCellForBlock(dbID, a.colState().tableStepBlockID, rowID, currentPropID, delta)
}

func (a *App) stepCollectionTableCellForBlock(dbID, blockID, rowID, currentPropID string, delta int) bool {
	cs := a.colState()
	stepDBID := cs.tableStepDBID
	stepRowIDs := cs.tableStepRowIDs
	stepPropIDs := cs.tableStepPropIDs
	stepPropMap := cs.tableStepPropMap
	stepLookup := cs.tableStepLookup
	stepRowTitles := cs.tableStepRowTitles
	if ctx, ok := cs.tableStepByBlock[blockID]; ok && ctx != nil {
		stepDBID = ctx.dbID
		stepRowIDs = ctx.rowIDs
		stepPropIDs = ctx.propIDs
		stepPropMap = ctx.propMap
		stepLookup = ctx.lookup
		stepRowTitles = ctx.rowTitles
	}
	if stepDBID != dbID || len(stepRowIDs) == 0 || len(stepPropIDs) == 0 {
		return false
	}
	rowIdx := slices.Index(stepRowIDs, rowID)
	colIdx := slices.Index(stepPropIDs, currentPropID)
	if rowIdx < 0 || colIdx < 0 {
		return false
	}
	nextRowIdx := rowIdx
	nextColIdx := colIdx + delta
	if nextColIdx >= len(stepPropIDs) {
		if nextRowIdx+1 >= len(stepRowIDs) {
			return false
		}
		nextRowIdx++
		nextColIdx = 0
	} else if nextColIdx < 0 {
		if nextRowIdx-1 < 0 {
			return false
		}
		nextRowIdx--
		nextColIdx = len(stepPropIDs) - 1
	}

	targetRowID := stepRowIDs[nextRowIdx]
	targetPropID := stepPropIDs[nextColIdx]
	a.closeCollectionPopovers()
	cs.tableStepBlockID = blockID
	cs.editingBlockID = blockID
	cs.editingRowID = ""
	cs.editingPropID = ""
	cs.tableStepScrollKey = cellRectKey{blockID: blockID, rowID: targetRowID, propID: targetPropID}

	if targetPropID == "__title__" {
		cs.editingRowID = targetRowID
		cs.editingPropID = "__title__"
		cs.editingText = stepRowTitles[targetRowID]
		cs.editingFocus = true
		a.st.Invalidate()
		return true
	}
	if targetPropID == viewSysPropTags {
		anchor := cs.lookupCellRect(cellRectKey{blockID: blockID, rowID: targetRowID, propID: viewSysPropTags})
		a.openMultiSelectCellPopover(dbID, targetRowID, viewSysPropTags, anchor)
		cs.multiSelectBlockID = blockID
		return true
	}

	prop, ok := stepPropMap[targetPropID]
	if !ok {
		return false
	}
	anchor := cs.lookupCellRect(cellRectKey{blockID: blockID, rowID: targetRowID, propID: prop.ID})
	dv, _ := stepLookup.get(targetRowID, prop.ID, prop.Type)
	textVal := dv.Text
	switch prop.Type {
	case "checkbox":
		cs.editingRowID = targetRowID
		cs.editingPropID = prop.ID
		cs.editingText = ""
		cs.editingFocus = true
		a.st.Invalidate()
	case "select", "status":
		a.openSelectCellPopover(dbID, targetRowID, prop.ID, anchor)
		cs.selectCellBlockID = blockID
	case "multi_select":
		a.openMultiSelectCellPopover(dbID, targetRowID, prop.ID, anchor)
		cs.multiSelectBlockID = blockID
	case "date":
		a.openDatePickerPopover("cell", dbID, targetRowID, prop.ID, "", textVal, anchor)
		cs.datePickerBlockID = blockID
	default:
		cs.editingRowID = targetRowID
		cs.editingPropID = prop.ID
		cs.editingText = textVal
		cs.editingFocus = true
		a.st.Invalidate()
	}
	return true
}

func (a *App) stepCollectionTableCellFromPopover(dbID, rowID, propID string, delta int) bool {
	cs := a.colState()
	if cs.peekNoteID != "" || cs.editingTemplateID != "" {
		return false
	}
	if rowID == "" || strings.HasPrefix(rowID, templateEditRowPrefix) {
		return false
	}
	blk := cs.tableStepBlockID
	if cs.selectCellRow == rowID && cs.selectCellProp == propID {
		blk = cs.selectCellBlockID
	} else if cs.multiSelectRow == rowID && cs.multiSelectProp == propID {
		blk = cs.multiSelectBlockID
	} else if cs.datePickerOpen && cs.datePickerRowID == rowID && cs.datePickerPropID == propID {
		blk = cs.datePickerBlockID
	}
	return a.stepCollectionTableCellForBlock(dbID, blk, rowID, propID, delta)
}

type tableScrollColKind uint8

const (
	tableColCustom tableScrollColKind = iota
	tableColTags
	tableColEdited
	tableColCreated
)

type tableScrollColSpec struct {
	kind    tableScrollColKind
	propIdx int
	dbPIdx  int
	width   float32
	propID  string
}

type tableRenderColors struct {
	uiFont      string
	fg          ui.Color
	muted       ui.Color
	placeholder ui.Color
	link        ui.Color
	accent      ui.Color
	destructive ui.Color
	surfaceCard ui.Color
	cardBorder  ui.Color
	surfaceRim  ui.Color
	accentSoft  ui.Color
	washHover   ui.Color
	fieldPH     ui.Color
	caret       ui.Color
	selection   ui.Color
}

func (a *App) renderCollectionTable(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	showTags bool,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	valMap map[string]map[string]model.NotePropertyValue,
	isEmbedded bool,
) {
	dbIdx := a.workspaceIdx(snap).ensureDBIndex(snap, db.ID)
	lookup := newDBCellLookup(dbIdx)
	if valMap != nil {
		lookup = newMapCellLookup(valMap)
		lookup.dbIdx = dbIdx
	}
	a.renderCollectionTableForBlock(c, snap, prefs, dbIdx, db, activeView, sysProps, showTags, showEdited, showCreated, allProps, visibleProps, rows, totalRows, lookup, isEmbedded, "", 0, 0, false, 0)
}

func (a *App) renderCollectionTableWithViewport(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	showTags bool,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	valMap map[string]map[string]model.NotePropertyValue,
	isEmbedded bool,
	embedViewportW float32,
) {
	dbIdx := a.workspaceIdx(snap).ensureDBIndex(snap, db.ID)
	lookup := newDBCellLookup(dbIdx)
	if valMap != nil {
		lookup = newMapCellLookup(valMap)
		lookup.dbIdx = dbIdx
	}
	a.renderCollectionTableForBlock(c, snap, prefs, dbIdx, db, activeView, sysProps, showTags, showEdited, showCreated, allProps, visibleProps, rows, totalRows, lookup, isEmbedded, "", embedViewportW, 0, false, 0)
}

func (a *App) renderCollectionTableForBlock(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	dbIdx *dbCollectionIndex,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	showTags bool,
	showEdited bool,
	showCreated bool,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	totalRows int,
	lookup cellLookup,
	isEmbedded bool,
	blockID string,
	embedViewportW float32,
	embedScrollX float32,
	pinnedHeader bool,
	bottomPad float32,
) {
	cs := a.colState()
	idx := a.workspaceIdx(snap)
	if dbIdx == nil {
		dbIdx = idx.ensureDBIndex(snap, db.ID)
	}
	if lookup.dbIdx == nil {
		lookup.dbIdx = dbIdx
	}
	keyScope := ""
	if blockID != "" {
		keyScope = blockID + ":"
	}
	quickQuery := ""
	if cs.searchQuery != nil {
		quickQuery = strings.TrimSpace(cs.searchQuery[db.ID])
	}
	const embedRowCap = 40
	embedCapKey := "tbl:" + keyScope + db.ID + ":" + activeView.ID
	embedExpanded := isEmbedded && cs.embedExpandedRows[embedCapKey]
	embedCapped := isEmbedded && len(rows) > embedRowCap && !embedExpanded
	embedVirt := embedExpanded && len(rows) > embedExpandedVirtThreshold
	stepRows := rows
	if embedCapped {
		stepRows = rows[:embedRowCap]
	}

	// Snapshot per-block row/column stepping context for Tab / Shift+Tab navigation (including checkbox cells)
	// so twin embedded instances of the same Collection never clobber one another.
	if cs.tableStepByBlock == nil {
		cs.tableStepByBlock = make(map[string]*tableStepContext)
	}
	prevStep := cs.tableStepByBlock[blockID]
	stepHit := prevStep != nil &&
		snap.Version > 0 &&
		prevStep.ver == snap.Version &&
		prevStep.dbGen == dbIdx.gen &&
		prevStep.hidden == snap.IncludesHidden &&
		prevStep.dbID == db.ID &&
		prevStep.viewID == activeView.ID &&
		prevStep.rowLen == len(stepRows) &&
		prevStep.visLen == len(visibleProps) &&
		prevStep.showTags == showTags &&
		prevStep.filterRaw == activeView.FilterJSON &&
		prevStep.sortRaw == activeView.SortJSON &&
		prevStep.visRaw == activeView.VisiblePropsJSON &&
		prevStep.quickQuery == quickQuery &&
		(len(stepRows) == 0 || (len(prevStep.rowIDs) > 0 && prevStep.rowIDs[0] == stepRows[0].ID))
	if !stepHit {
		stepCols := make([]string, 0, len(visibleProps)+2)
		stepCols = append(stepCols, "__title__")
		stepPropMap := make(map[string]model.PropertyDefinition, len(visibleProps))
		for _, p := range visibleProps {
			if model.IsComputedTimestampPropType(p.Type) {
				continue
			}
			stepCols = append(stepCols, p.ID)
			stepPropMap[p.ID] = p
		}
		if showTags {
			stepCols = append(stepCols, viewSysPropTags)
		}
		stepRowIDs := make([]string, len(stepRows))
		stepRowTitles := make(map[string]string, len(stepRows))
		for i, r := range stepRows {
			stepRowIDs[i] = r.ID
			stepRowTitles[r.ID] = r.Title
		}
		stepCtx := &tableStepContext{
			dbID:       db.ID,
			dbGen:      dbIdx.gen,
			viewID:     activeView.ID,
			rowIDs:     stepRowIDs,
			propIDs:    stepCols,
			propMap:    stepPropMap,
			lookup:     lookup,
			rowTitles:  stepRowTitles,
			ver:        snap.Version,
			hidden:     snap.IncludesHidden,
			rowLen:     len(stepRows),
			visLen:     len(visibleProps),
			showTags:   showTags,
			filterRaw:  activeView.FilterJSON,
			sortRaw:    activeView.SortJSON,
			visRaw:     activeView.VisiblePropsJSON,
			quickQuery: quickQuery,
		}
		cs.tableStepByBlock[blockID] = stepCtx
		if !isEmbedded || cs.tableStepBlockID == blockID {
			cs.tableStepDBID = db.ID
			cs.tableStepRowIDs = stepRowIDs
			cs.tableStepPropIDs = stepCols
			cs.tableStepPropMap = stepPropMap
			cs.tableStepLookup = lookup
			cs.tableStepRowTitles = stepRowTitles
		}
		if snap.Version > 0 && !isEmbedded {
			cs.stepCacheVer = snap.Version
			cs.stepCacheHidden = snap.IncludesHidden
			cs.stepCacheDBID = db.ID
			cs.stepCacheViewID = activeView.ID
			cs.stepCacheRowLen = len(stepRows)
			cs.stepCacheVisLen = len(visibleProps)
			cs.stepCacheShowTags = showTags
			cs.stepCacheFilterRaw = activeView.FilterJSON
			cs.stepCacheSortRaw = activeView.SortJSON
			cs.stepCacheVisRaw = activeView.VisiblePropsJSON
			cs.stepCacheQuickQuery = quickQuery
		}
	}

	activeSortRules := idx.viewSortRules(activeView)
	primarySortProp := ""
	primarySortDir := ""
	if len(activeSortRules) > 0 {
		primarySortProp = activeSortRules[0].PropID
		primarySortDir = activeSortRules[0].Dir
	}

	allSelected := len(rows) > 0
	if len(cs.selectedRows) < len(rows) {
		allSelected = false
	} else {
		for _, r := range rows {
			if !cs.selectedRows[r.ID] {
				allSelected = false
				break
			}
		}
	}

	viewCfg := idx.viewVisiblePropsConfig(activeView)
	resolveColW := func(colKey, propType string) float32 {
		if cs != nil && activeView.ID != "" && cs.resizingViewID == activeView.ID && cs.resizingColKey == colKey {
			return clampCollectionColumnWidth(colKey, propType, cs.resizingLiveW)
		}
		if w, ok := viewCfg.ColumnWidths[colKey]; ok && w > 0 {
			return clampCollectionColumnWidth(colKey, propType, w)
		}
		if isEmbedded {
			return defaultEmbeddedCollectionColumnWidth(colKey, propType)
		}
		return defaultCollectionColumnWidth(colKey, propType)
	}
	nameColW := resolveColW(viewSysPropTitle, "title")
	var colSpecBuf [32]tableScrollColSpec
	var scrollColWBuf [32]float32
	colSpecs := colSpecBuf[:0]
	scrollColWidths := scrollColWBuf[:0]
	var sumCustomW float32
	for i, p := range visibleProps {
		w := resolveColW(p.ID, p.Type)
		sumCustomW += w
		colSpecs = append(colSpecs, tableScrollColSpec{
			kind:    tableColCustom,
			propIdx: i,
			dbPIdx:  dbIdx.propIndex(p.ID),
			width:   w,
			propID:  p.ID,
		})
		scrollColWidths = append(scrollColWidths, w)
	}
	tagsColW := resolveColW(viewSysPropTags, "tags")
	editedColW := resolveColW(viewSysPropEdited, "date")
	createdColW := resolveColW(viewSysPropCreated, "date")
	if showTags {
		colSpecs = append(colSpecs, tableScrollColSpec{kind: tableColTags, propIdx: -1, dbPIdx: -1, width: tagsColW, propID: viewSysPropTags})
		scrollColWidths = append(scrollColWidths, tagsColW)
	}
	if showEdited {
		colSpecs = append(colSpecs, tableScrollColSpec{kind: tableColEdited, propIdx: -1, dbPIdx: -1, width: editedColW, propID: viewSysPropEdited})
		scrollColWidths = append(scrollColWidths, editedColW)
	}
	if showCreated {
		colSpecs = append(colSpecs, tableScrollColSpec{kind: tableColCreated, propIdx: -1, dbPIdx: -1, width: createdColW, propID: viewSysPropCreated})
		scrollColWidths = append(scrollColWidths, createdColW)
	}

	leadingCbW := float32(32)
	if isEmbedded {
		// Calm 12pt left breathing margin aligned with embedded card header (no dead-end batch checkboxes).
		leadingCbW = 12
	}
	prefixColW := leadingCbW + nameColW
	minTableW := prefixColW + sumCustomW + 44
	if showTags {
		minTableW += tagsColW
	}
	if showEdited {
		minTableW += editedColW
	}
	if showCreated {
		minTableW += createdColW
	}

	var tableOuter ui.Element
	availW := embedViewportW
	measuredHViewportW := float32(0)
	hScrollX := embedScrollX
	if !isEmbedded {
		hScrollX = cs.tableScrollX.X
		measuredHViewportW = cs.tableViewportW[db.ID]
		if pinnedHeader {
			tableOuter = ui.Column(c).Key("col-table-wrap-" + db.ID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
			if !a.sidebarResizing {
				if bw := tableOuter.Bounds().W; bw > 56 {
					availW = bw - 56
				}
			}
		} else {
			tableOuter = ui.Box(c).Key("col-table-wrap-" + db.ID).FillWidth()
			if !a.sidebarResizing {
				availW = tableOuter.Bounds().W
			}
		}
	} else if blockID != "" && embedViewportW > 0 {
		measuredHViewportW = embedViewportW
	}
	firstCol, lastCol, leftColW, rightColW := computeHorizontalVisibleWindow(scrollColWidths, 0, prefixColW, hScrollX, measuredHViewportW, 1)
	if measuredHViewportW > 0 && cs.tableStepScrollKey.blockID == blockID && cs.tableStepScrollKey.propID != "" && cs.tableStepScrollKey.propID != "__title__" {
		colX := prefixColW
		for ci, sp := range colSpecs {
			if sp.propID == cs.tableStepScrollKey.propID {
				if ci < firstCol || ci >= lastCol {
					targetX := max(0, colX-prefixColW)
					hScrollX = targetX
					if !isEmbedded {
						cs.tableScrollX.X = targetX
					} else if blockID != "" {
						cs.getScrollState(&cs.embedHScroll, blockID).X = targetX
					}
					firstCol, lastCol, leftColW, rightColW = computeHorizontalVisibleWindow(scrollColWidths, 0, prefixColW, hScrollX, measuredHViewportW, 1)
				}
				break
			}
			colX += sp.width
		}
	}
	sysTagsHdrLbl := "Tags"
	if showTags {
		for _, p := range allProps {
			if strings.EqualFold(strings.TrimSpace(p.Name), "Tags") {
				sysTagsHdrLbl = "Tags (global)"
				break
			}
		}
	}
	if availW <= 0 {
		scrollPad := float32(0)
		if isEmbedded {
			scrollPad = 120
		} else if pinnedHeader {
			scrollPad = 56
		}
		availW = max(320, a.homeAvailableWidth(c, prefs)-scrollPad)
	}
	targetTableW := max(minTableW, availW)

	hasSelection := len(cs.selectedRows) > 0
	renderHeaderRow := func() {
		// Header Row (Height 36, 1px bottom hairline, zero outer box)
		hdrRow := ui.Row(c).Key("col-table-hdr-"+keyScope+activeView.ID).
			FillWidth().
			Height(36).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorSurfaceRim()).
			AlignItems(ui.Center)
		if pinnedHeader {
			hdrRow.Width(targetTableW).Shrink(0)
		}
		hdrHovered := hdrRow.Hovered()
		hdrRow.Children(func() {
			if isEmbedded {
				ui.Box(c).Width(12).Shrink(0)
			} else {
				// Leading 32pt hover-revealed Select-All Checkbox (full-page only; batch bar is not shown in embeds)
				hdrCbOpacity := float32(0)
				if allSelected || hasSelection || hdrHovered {
					hdrCbOpacity = 1
				}
				hdrCbSlot := ui.Row(c).Key("col-select-all-slot").Width(32).FillHeight().Center().Shrink(0)
				design.AnimateOpacity(c, hdrCbSlot, hdrCbOpacity).Children(func() {
					design.Checkbox(c, allSelected,
						design.WithCheckboxID("col-select-all"),
						design.WithSurfaceStyle(),
						design.WithCheckboxOnClick(func() {
							if allSelected {
								clear(cs.selectedRows)
							} else {
								for _, r := range rows {
									cs.selectedRows[r.ID] = true
								}
							}
							a.st.Invalidate()
						}),
					)
				})
			}

			// Name Column Header — clickable to toggle ascending/descending sort + 6pt right-edge drag handle
			nameHdrCell := ui.Row(c).Key("col-hdr-cell-" + keyScope + "title").
				Width(nameColW).Shrink(0).FillHeight().
				AlignItems(ui.Center)
			nameHdrHovered := nameHdrCell.Hovered()
			nameHdrCell.Children(func() {
				nameSorted := primarySortProp == viewSysPropTitle
				nameBtn := ui.ButtonBase(c.Key("col-hdr-"+keyScope+"title")).
					Label("Name").
					Tooltip("Sort by Name").
					Grow(1).Shrink(1).MinWidth(0).FillHeight().
					Padding(0, 4, 0, 6).
					Row().Gap(5).Justify(ui.Start).AlignItems(ui.Center).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					OnClick(func() {
						a.toggleViewSystemHeaderSort(db, activeView, viewSysPropTitle)
					})
				if nameBtn.Hovered() {
					nameBtn.Background(design.ColorWashHover())
				}
				nameBtn.Children(func() {
					fg := design.ColorMutedForeground()
					if nameSorted {
						fg = design.ColorForeground()
					}
					ui.Text(c, "Name").
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FontWeight(500).
						TextColor(fg).
						SingleLine()
					if nameSorted {
						sIcon := "arrow-up"
						if primarySortDir == "desc" {
							sIcon = "arrow-down"
						}
						design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
					}
				})
				a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropTitle, "Name", "title", nameColW, hdrHovered || nameHdrHovered)
			})

			// Visible Scrollable Column Headers (2D horizontal virtualization with exact left/right spacers)
			if leftColW > 0 {
				ui.Box(c).Width(leftColW).Shrink(0)
			}
			for ci := firstCol; ci < lastCol; ci++ {
				spec := colSpecs[ci]
				switch spec.kind {
				case tableColCustom:
					prop := visibleProps[spec.propIdx]
					colW := spec.width
					propSorted := primarySortProp == prop.ID
					hdrCell := ui.Row(c).Key("col-hdr-cell-" + keyScope + prop.ID).
						Width(colW).Shrink(0).FillHeight().
						AlignItems(ui.Center)
					hdrCellHovered := hdrCell.Hovered()
					hdrCell.Children(func() {
						hdrBtn := ui.ButtonBase(c.Key("col-hdr-"+keyScope+prop.ID)).
							Label("Column options: "+prop.Name).
							Tooltip("Column options").
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer)
						hdrBtn.OnClick(func() {
							targetBlk := blockID
							wasSame := cs.colHdrMenuOpen && cs.colHdrMenuPropID == prop.ID && cs.colHdrMenuViewID == activeView.ID && cs.colHdrMenuTargetBlock == targetBlk
							a.closeCollectionPopovers()
							if !wasSame {
								cs.colHdrMenuOpen = true
								cs.colHdrMenuDBID = db.ID
								cs.colHdrMenuViewID = activeView.ID
								cs.colHdrMenuPropID = prop.ID
								cs.colHdrMenuTargetBlock = targetBlk
								cs.colHdrMenuRect = hdrCell.Bounds()
								cs.colHdrMenuIdx = 0
								a.st.Invalidate()
							}
						})
						if hdrBtn.Hovered() || (cs.colHdrMenuOpen && cs.colHdrMenuPropID == prop.ID && cs.colHdrMenuViewID == activeView.ID && cs.colHdrMenuTargetBlock == blockID) {
							hdrBtn.Background(design.ColorWashHover())
						}
						hdrBtn.Children(func() {
							fg := design.ColorMutedForeground()
							icCol := design.ColorMutedForeground()
							if propSorted {
								fg = design.ColorForeground()
								icCol = design.ColorBrandAccent()
							}
							design.Icon(c, propTypeIcon(prop.Type), 13, icCol)
							ui.Text(c, prop.Name).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
							if propSorted {
								sIcon := "arrow-up"
								if primarySortDir == "desc" {
									sIcon = "arrow-down"
								}
								design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
							}
						})

						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, prop.ID, prop.Name, prop.Type, colW, hdrHovered || hdrCellHovered)
					})
				case tableColTags:
					tgHdr := ui.Row(c).Key("col-hdr-cell-tags").
						Width(tagsColW).Shrink(0).FillHeight().AlignItems(ui.Center)
					tgHovered := tgHdr.Hovered()
					tgHdr.Children(func() {
						tgSorted := primarySortProp == viewSysPropTags
						tgBtn := ui.ButtonBase(c.Key("col-hdr-tags")).
							Label(sysTagsHdrLbl).
							Tooltip("Sort by global Tags").
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								a.toggleViewSystemHeaderSort(db, activeView, viewSysPropTags)
							})
						if tgBtn.Hovered() {
							tgBtn.Background(design.ColorWashHover())
						}
						tgBtn.Children(func() {
							fg := design.ColorMutedForeground()
							if tgSorted {
								fg = design.ColorForeground()
							}
							design.Icon(c, "hash", 11.5, fg)
							ui.Text(c, sysTagsHdrLbl).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
							if tgSorted {
								sIcon := "arrow-up"
								if primarySortDir == "desc" {
									sIcon = "arrow-down"
								}
								design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
							}
						})
						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropTags, sysTagsHdrLbl, "tags", tagsColW, hdrHovered || tgHovered)
					})
				case tableColEdited:
					edHdr := ui.Row(c).Key("col-hdr-cell-edited").
						Width(editedColW).Shrink(0).FillHeight().AlignItems(ui.Center)
					edHovered := edHdr.Hovered()
					edHdr.Children(func() {
						edSorted := primarySortProp == viewSysPropEdited
						edBtn := ui.ButtonBase(c.Key("col-hdr-edited")).
							Label("Last edited").
							Tooltip("Sort by Last edited").
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								a.toggleViewSystemHeaderSort(db, activeView, viewSysPropEdited)
							})
						if edBtn.Hovered() {
							edBtn.Background(design.ColorWashHover())
						}
						edBtn.Children(func() {
							fg := design.ColorMutedForeground()
							if edSorted {
								fg = design.ColorForeground()
							}
							ui.Text(c, "Last edited").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
							if edSorted {
								sIcon := "arrow-up"
								if primarySortDir == "desc" {
									sIcon = "arrow-down"
								}
								design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
							}
						})
						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropEdited, "Last edited", "date", editedColW, hdrHovered || edHovered)
					})
				case tableColCreated:
					crHdr := ui.Row(c).Key("col-hdr-cell-created").
						Width(createdColW).Shrink(0).FillHeight().AlignItems(ui.Center)
					crHovered := crHdr.Hovered()
					crHdr.Children(func() {
						crSorted := primarySortProp == viewSysPropCreated
						crBtn := ui.ButtonBase(c.Key("col-hdr-created")).
							Label("Created").
							Tooltip("Sort by Created").
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Padding(0, 4, 0, 10).
							Row().Gap(4).Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							OnClick(func() {
								a.toggleViewSystemHeaderSort(db, activeView, viewSysPropCreated)
							})
						if crBtn.Hovered() {
							crBtn.Background(design.ColorWashHover())
						}
						crBtn.Children(func() {
							fg := design.ColorMutedForeground()
							if crSorted {
								fg = design.ColorForeground()
							}
							ui.Text(c, "Created").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
							if crSorted {
								sIcon := "arrow-up"
								if primarySortDir == "desc" {
									sIcon = "arrow-down"
								}
								design.Icon(c, sIcon, 11.5, design.ColorBrandAccent())
							}
						})
						a.renderColumnResizeHandle(c, db, activeView, sysProps, allProps, viewSysPropCreated, "Created", "date", createdColW, hdrHovered || crHovered)
					})
				}
			}
			if rightColW > 0 {
				ui.Box(c).Width(rightColW).Shrink(0)
			}

			// Trailing "+" Column (Grow 1, MinWidth 44 -> places "+" right beside last column while extending header hairline 100% edge-to-edge!)
			ui.Row(c).Key("col-hdr-trailing-"+keyScope+activeView.ID).
				Grow(1).MinWidth(44).FillHeight().
				Justify(ui.Start).AlignItems(ui.Center).
				Padding(0, 6).
				Children(func() {
					if isEmbedded && cs.embedReadOnly {
						return
					}
					addPropBtn := ui.ButtonBase(c.Key("col-hdr-add-prop-"+keyScope+activeView.ID)).
						Label("Add a property").
						Tooltip("Add a property").
						Height(26).
						Padding(0, 8).
						Radius(design.SurfaceRadiusControl()).
						Row().Gap(5).AlignItems(ui.Center).
						FocusRing(false).
						Cursor(ui.CursorPointer)
					addPropBtn.OnClick(func() {
						a.openNewPropertyPopover(db.ID, addPropBtn.Bounds())
						cs.propEditorBlockID = blockID
					})
					if addPropBtn.Hovered() || (cs.propEditorOpen && cs.propEditorPropID == "" && cs.propEditorDBID == db.ID && cs.propEditorBlockID == blockID) {
						addPropBtn.Background(design.ColorWashHover())
					}
					addPropBtn.Children(func() {
						design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
						if len(visibleProps) == 0 {
							ui.Text(c, "Add property").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								FontWeight(400).
								TextColor(design.ColorMutedForeground()).
								SingleLine()
						}
					})
				})
		})
	}

	renderBodyRows := func() {
		// Quick-search empty notice (standalone collection toolbar search)
		if !isEmbedded && cs.searchQuery != nil {
			if qq := strings.TrimSpace(cs.searchQuery[db.ID]); qq != "" && len(rows) == 0 && totalRows > 0 {
				ui.Box(c).FillWidth().Padding(8, 0).Children(func() {
					a.renderCollectionSearchEmptyBanner(c, db.ID, qq)
				})
				return
			}
		}
		// Filtered-out notice when records exist in Collection but none match active filter
		if len(rows) == 0 && totalRows > 0 && hasEffectiveFilters(idx.viewFilterConfig(activeView)) {
			padLeft := float32(38)
			if isEmbedded {
				padLeft = 18
			}
			ui.Row(c).
				FillWidth().
				Height(40).
				Padding(0, 10, 0, padLeft).
				Gap(10).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				AlignItems(ui.Center).
				Children(func() {
					design.MutedLabel(c, "No records match the current filter.")
					if !(isEmbedded && cs.embedReadOnly) {
						design.OutlineButton("col-table-clear-flt").
							Size(design.ButtonXs).
							Label("Clear filter").
							OnClick(func() {
								a.clearViewFilters(db, activeView)
							}).
							Render(c)
					}
				})
		}

		// Data Rows (Height 40, 0.5px edge-to-edge hairline, hover & selected wash)
		// Virtualize large standalone tables (>36 rows) and expanded embedded tables (>20 rows)
		// using cached Fenwick tree windows so 500-20,000 rows render smoothly at 120fps.
		const tableRowH float32 = 40
		const tableVirtThreshold = 36
		const tableOverscan = 8
		if blockID == "" {
			cs.beginStandaloneCellRectPass()
		}
		firstRow := 0
		lastRow := len(rows)
		var topRowH, botRowH float32
		standaloneVirt := !isEmbedded && len(rows) > tableVirtThreshold
		if embedCapped {
			lastRow = embedRowCap
		} else if embedVirt {
			embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedCapKey)
			vh := cs.embedBodyViewportH[embedCapKey]
			if vh <= 0 {
				vh = embedExpandedMaxHeight
			}
			firstRow, lastRow, topRowH, botRowH = cs.uniformWindowBIT(&cs.tableBITs, embedCapKey, len(rows), tableRowH, 0, embVScroll.Y, vh, tableOverscan)
		} else if standaloneVirt {
			vh := cs.viewViewportH
			if vh <= 0 {
				vh = 680
			}
			hdrOff := float32(36)
			if pinnedHeader {
				hdrOff = 0
			}
			scrollY := max(0, cs.viewScroll.Y-hdrOff)
			tblBITKey := db.ID + ":" + activeView.ID
			firstRow, lastRow, topRowH, botRowH = cs.uniformWindowBIT(&cs.tableBITs, tblBITKey, len(rows), tableRowH, 0, scrollY, vh, tableOverscan)
		}
		if topRowH > 0 {
			ui.Box(c).Key("col-table-virt-top").FillWidth().Height(topRowH).Shrink(0)
		}
		colors := tableRenderColors{
			uiFont:      theme.UIFamily(),
			fg:          design.ColorForeground(),
			muted:       design.ColorMutedForeground(),
			placeholder: design.ColorPlaceholder(),
			link:        theme.Link(),
			accent:      design.ColorBrandAccent(),
			destructive: design.ColorDestructive(),
			surfaceCard: design.ColorSurfaceCard(),
			cardBorder:  design.ColorCardBorder(),
			surfaceRim:  design.ColorSurfaceRim(),
			accentSoft:  design.ColorBrandAccentSoft(),
			washHover:   design.ColorWashHover(),
			fieldPH:     design.ColorFieldPlaceholder(),
			caret:       theme.Caret(),
			selection:   theme.Selection(),
		}
		rowColorTransition := design.WithMotion(c, design.TransitionColors())
		controlRadius := design.SurfaceRadiusControl()
		dbID := db.ID
		sameDBRowOrder := len(rows) == len(dbIdx.rows) && len(rows) > 0 && &rows[0] == &dbIdx.rows[0]
		useStandaloneKeys := blockID == ""
		visibleColSpecs := colSpecs[firstCol:lastCol]
		for ri := firstRow; ri < lastRow; ri++ {
			row := &rows[ri]
			rowID := row.ID
			dbRowIdx := ri
			if !sameDBRowOrder {
				dbRowIdx = dbIdx.rowIndex(rowID)
			}
			var rk *cachedTableRowKeys
			rowKey := ""
			if useStandaloneKeys {
				rk = dbIdx.tableRowKeys(dbRowIdx, row)
			}
			if rk != nil {
				rowKey = rk.rowKey
			} else {
				rowKey = "col-row-" + keyScope + rowID
			}
			isSel := hasSelection && cs.selectedRows[rowID]
			isPeek := cs.peekNoteID == rowID
			tr := ui.Row(c).Key(rowKey).
				FillWidth().
				Height(40).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(colors.surfaceRim).
				AlignItems(ui.Center).
				Transition(rowColorTransition)
			hovered := tr.Hovered()
			if isSel || isPeek {
				tr.Background(colors.accentSoft)
				if isPeek {
					tr.InsetShadow(2.5, 0, 0, 0, colors.accent)
				}
			} else if hovered {
				tr.Background(colors.washHover)
			}

			tr.Children(func() {
				if isEmbedded {
					ui.Box(c).Width(12).Shrink(0)
				} else {
					// 1. Leading 32pt Row Selection Checkbox (strictly for full-page batch row selection!)
					cbOpacity := float32(0)
					if isSel || hovered || hasSelection {
						cbOpacity = 1
					}
					selSlotKey, selKey := "", ""
					if rk != nil {
						selSlotKey = rk.selSlotKey
						selKey = rk.selKey
					} else {
						selSlotKey = "col-sel-slot-" + rowID
						selKey = "col-sel-" + rowID
					}
					cbSlot := ui.Row(c).Key(selSlotKey).Width(32).FillHeight().Center().Shrink(0)
					design.AnimateOpacity(c, cbSlot, cbOpacity).Children(func() {
						design.Checkbox(c, isSel,
							design.WithCheckboxID(selKey),
							design.WithSurfaceStyle(),
							design.WithCheckboxOnClick(func() {
								a.toggleCollectionRowSelection(rowID, rows, c.Modifiers()&ui.Shift != 0)
							}),
						)
					})
				}

				// 2. Name Cell (explicit Width(nameColW).Shrink(0)): inline edit title + hover-revealed "Open" chip button
				titleCellKey := cellRectKey{blockID: blockID, rowID: rowID, propID: "__title__"}
				titleElKey := ""
				if rk != nil {
					titleElKey = rk.titleCellKey
				} else {
					titleElKey = "col-title-cell-" + keyScope + rowID
				}
				titleCell := ui.Row(c).Key(titleElKey).
					Width(nameColW).Shrink(0).
					FillHeight().
					Padding(0, 8, 0, 6).
					Gap(8).
					AlignItems(ui.Center)
				cs.recordCellRect(titleCellKey, titleCell.Bounds())
				if cs.tableStepScrollKey == titleCellKey {
					design.ScrollMenuRowIntoView(c, titleCell, false)
					cs.tableStepScrollKey = cellRectKey{}
				}
				titleCell.Children(func() {
					if cs.editingBlockID == blockID && cs.editingRowID == rowID && cs.editingPropID == "__title__" {
						origTitle := row.Title
						tabStepped := false
						inp := ui.TextInputBase(c.Key("col-title-inp-"+keyScope+rowID), &cs.editingText).
							Grow(1).FillHeight().MinWidth(0).
							Font(colors.uiFont).FontSize(design.TextSM).FontWeight(500).
							TextColor(colors.fg).
							Placeholder("Untitled").PlaceholderColor(colors.fieldPH).
							CaretColor(colors.caret).SelectionColor(colors.selection).
							FocusRing(false).
							OnTextKey(func(k ui.TextKey) bool {
								if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
									cs.editingText = k.Text()
									nextTitle := strings.TrimSpace(cs.editingText)
									if nextTitle != origTitle {
										a.RenameNote(rowID, nextTitle)
									}
									delta := 1
									if k.Mods&ui.Shift != 0 {
										delta = -1
									}
									if a.stepCollectionTableCellForBlock(dbID, blockID, rowID, "__title__", delta) {
										tabStepped = true
										return true
									}
									// At first/last cell boundary: already saved above, exit edit mode
									// so next frame's FocusLeft does not save a second time.
									tabStepped = true
									cs.editingRowID = ""
									cs.editingPropID = ""
									return false
								}
								return false
							})
						justFocused := false
						if cs.editingFocus {
							inp.Focus()
							cs.editingFocus = false
							justFocused = true
						}
						if !tabStepped && inp.Shortcut(0, ui.KeyEscape) {
							cs.editingRowID = ""
							cs.editingPropID = ""
						} else if !tabStepped && (inp.Submitted() || (!justFocused && inp.FocusLeft())) {
							nextTitle := strings.TrimSpace(cs.editingText)
							cs.editingRowID = ""
							cs.editingPropID = ""
							if nextTitle != origTitle {
								a.RenameNote(rowID, nextTitle)
							}
						}
					} else {
						var disp, titleBtnKey, openSlotKey, openPeekKey, openLabel string
						var isEmptyTitle bool
						if rk != nil {
							disp = rk.dispTitle
							isEmptyTitle = rk.isEmptyTitle
							titleBtnKey = rk.titleBtnKey
							openSlotKey = rk.openSlotKey
							openPeekKey = rk.openPeekKey
							openLabel = rk.openLabel
						} else {
							disp = noteDisplayTitle(row.Title, row.Excerpt)
							isEmptyTitle = strings.TrimSpace(row.Title) == "" && strings.TrimSpace(row.Excerpt) == ""
							titleBtnKey = "col-title-btn-" + keyScope + rowID
							openSlotKey = "col-open-slot-" + keyScope + rowID
							openPeekKey = "col-open-peek-" + keyScope + rowID
							openLabel = "Open: " + disp
						}
						fg := colors.fg
						if isEmptyTitle {
							fg = colors.muted
						}
						tBtn := ui.ButtonBase(c.Key(titleBtnKey)).
							Label(disp).
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Row().Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorText)
						if tBtn.Clicked() {
							cs.tableStepBlockID = blockID
							cs.editingBlockID = blockID
							cs.editingRowID = rowID
							cs.editingPropID = "__title__"
							cs.editingText = row.Title
							cs.editingFocus = true
							a.st.Invalidate()
						}
						tBtn.Children(func() {
							ui.Text(c, disp).
								Font(colors.uiFont).
								FontSize(design.TextSM).
								FontWeight(500).
								TextColor(fg).
								SingleLine().
								Shrink(1)
						})

						openOpacity := float32(0)
						if hovered || isPeek {
							openOpacity = 1
						}
						openSlot := ui.Box(c).Key(openSlotKey).Shrink(0)
						design.AnimateOpacity(c, openSlot, openOpacity).Children(func() {
							openBtn := ui.ButtonBase(c.Key(openPeekKey)).
								Label(openLabel).
								Tooltip("Open record (⌘Click for full page)").
								Height(22).
								Padding(0, 8).
								Radius(controlRadius).
								Background(colors.surfaceCard).
								Border(0.5, colors.cardBorder).
								Row().Center().
								FocusRing(false).
								Cursor(ui.CursorPointer)
							if openBtn.Clicked() {
								a.openCollectionRecordOnClick(c, openBtn, rowID)
							}
							if openBtn.Pressed() {
								cs.peekTriggerPressed = true
							}
							if openBtn.Hovered() {
								openBtn.Background(colors.washHover)
							}
							openBtn.Children(func() {
								ui.Text(c, "Open").
									Font(colors.uiFont).
									FontSize(11).
									FontWeight(500).
									TextColor(colors.muted).
									SingleLine()
							})
						})
					}
				})

				// 3. Visible Scrollable Custom & System Cells (with exact left/right spacers)
				if leftColW > 0 {
					ui.Box(c).Width(leftColW).Shrink(0)
				}
				for ci := range visibleColSpecs {
					spec := visibleColSpecs[ci]
					switch spec.kind {
					case tableColCustom:
						a.renderCollectionTableCell(c, cs, dbIdx, dbID, blockID, keyScope, row, dbRowIdx, &visibleProps[spec.propIdx], spec.dbPIdx, lookup, spec.width, &colors)
					case tableColTags:
						tagsCellKey := cellRectKey{blockID: blockID, rowID: rowID, propID: viewSysPropTags}
						tagsWrapKey, tagsBtnKey, tagsLabel := "", "", ""
						if rk != nil {
							tagsWrapKey = rk.tagsWrapKey
							tagsBtnKey = rk.tagsBtnKey
							tagsLabel = rk.tagsLabel
						} else {
							tagsWrapKey = "cell-wrap-tags-" + keyScope + rowID
							tagsBtnKey = "cell-tags-" + keyScope + rowID
							tagsLabel = "Edit Tags " + rowID
						}
						cellWrap := ui.Row(c).Key(tagsWrapKey).
							Width(tagsColW).Shrink(0).FillHeight().
							Padding(0, 10).
							AlignItems(ui.Center).
							Clip()
						cs.recordCellRect(tagsCellKey, cellWrap.Bounds())
						if cs.tableStepScrollKey == tagsCellKey {
							design.ScrollMenuRowIntoView(c, cellWrap, false)
							cs.tableStepScrollKey = cellRectKey{}
						}
						cellWrap.Children(func() {
							btn := ui.ButtonBase(c.Key(tagsBtnKey)).
								Label(tagsLabel).
								FillWidth().FillHeight().
								Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).Clip().
								FocusRing(false).
								Cursor(ui.CursorPointer)
							if btn.Clicked() {
								cs.tableStepBlockID = blockID
								a.openMultiSelectCellPopover(dbID, rowID, viewSysPropTags, btn.Bounds())
								cs.multiSelectBlockID = blockID
							}
							btn.Children(func() {
								if len(row.Tags) == 0 {
									ui.Text(c, "—").Font(colors.uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
									return
								}
								for _, tag := range row.Tags {
									a.renderCollectionGlobalTagPill(c, snap, tag)
								}
							})
						})
					case tableColEdited:
						ui.Row(c).Width(editedColW).Shrink(0).FillHeight().Padding(0, 10).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, formatRelativeTime(row.UpdatedAt)).
									Font(colors.uiFont).FontSize(design.TextXS).TextColor(colors.muted).SingleLine().Shrink(1)
							})
					case tableColCreated:
						ui.Row(c).Width(createdColW).Shrink(0).FillHeight().Padding(0, 10).AlignItems(ui.Center).
							Children(func() {
								ui.Text(c, formatRelativeTime(row.CreatedAt)).
									Font(colors.uiFont).FontSize(design.TextXS).TextColor(colors.muted).SingleLine().Shrink(1)
							})
					}
				}
				if rightColW > 0 {
					ui.Box(c).Width(rightColW).Shrink(0)
				}

				// Trailing flex cell so row hairline AND full-row hover highlight stretch 100% edge-to-edge!
				ui.Box(c).Grow(1).MinWidth(44).FillHeight()
			})
		}
		if embedCapped {
			showAllBtn := ui.ButtonBase(c.Key("embed-tbl-show-all-"+activeView.ID)).
				Label(fmt.Sprintf("Show all %d rows", len(rows))).
				FillWidth().
				Height(34).
				Padding(0, 10, 0, 10).
				BorderWidth(0, 0, 0.5, 0).
				BorderColor(design.ColorSurfaceRim()).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					if cs.embedExpandedRows == nil {
						cs.embedExpandedRows = make(map[string]bool)
					}
					cs.embedExpandedRows[embedCapKey] = true
					a.st.Invalidate()
				})
			if showAllBtn.Hovered() {
				showAllBtn.Background(design.ColorWashHover())
			}
			showAllBtn.Children(func() {
				ui.Text(c, fmt.Sprintf("Show all %d rows", len(rows))).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(500).
					TextColor(design.ColorBrandAccent()).
					SingleLine()
			})
		} else if botRowH > 0 {
			ui.Box(c).Key("col-table-virt-bot").FillWidth().Height(botRowH).Shrink(0)
		}

		// Bottom "+ New record" Row (Height 36, calm structured full-width row; omitted in read-only previews)
		if !(isEmbedded && cs.embedReadOnly) {
			newRowPadL := float32(38)
			if isEmbedded {
				newRowPadL = 18
			}
			newRowBtn := ui.ButtonBase(c.Key("col-table-new-row-"+keyScope+db.ID)).
				Label("New record").
				Tooltip(newRecordTooltipIndexed(dbIdx)).
				FillWidth().
				Height(36).
				Padding(0, 10, 0, newRowPadL).
				Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					a.createCollectionRecordFromView(db.ID, allProps, activeView, "", "")
				})
			if newRowBtn.Pressed() {
				cs.peekTriggerPressed = true
			}
			if newRowBtn.Hovered() {
				newRowBtn.Background(design.ColorWashHover())
			}
			newRowBtn.Children(func() {
				design.Icon(c, "plus", 13.5, design.ColorMutedForeground())
				ui.Text(c, "New record").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(400).
					TextColor(design.ColorMutedForeground()).
					SingleLine()
			})
		}
	}

	renderTableColumns := func() {
		tableBox := ui.Column(c).Key("col-table-" + keyScope + db.ID)
		if isEmbedded {
			tableBox.Width(targetTableW).Shrink(0)
		} else {
			tableBox.FillWidth().MinWidth(targetTableW)
		}
		cs.lastTableRect[db.ID] = tableBox.Bounds()
		tableBox.Children(func() {
			renderHeaderRow()
			if embedVirt {
				embVScroll := cs.getScrollState(&cs.embedBodyScroll, embedCapKey)
				vsc := ui.Scroll(c).Key("embed-tbl-vscroll-" + keyScope + activeView.ID).
					TrackScroll(embVScroll).
					FillWidth().
					MaxHeight(embedExpandedMaxHeight)
				if mh := vsc.Bounds().H; mh > 0 {
					cs.setViewportDim(&cs.embedBodyViewportH, embedCapKey, mh)
				}
				design.ApplyScrollbar(vsc, 0)
				vsc.Children(func() {
					ui.Column(c).FillWidth().Children(renderBodyRows)
				})
				return
			}
			renderBodyRows()
		})
	}

	if isEmbedded {
		renderTableColumns()
		return
	}
	if pinnedHeader {
		tableOuter.Children(func() {
			// Pinned header strip horizontally synchronized with body ScrollHorizontal offset.
			ui.Box(c).Key("col-table-hdr-pin-"+db.ID).
				FillWidth().
				Padding(0, 28).
				ClipX().
				Shrink(0).
				Children(func() {
					ui.Box(c).Key("col-table-hdr-track-"+db.ID).
						Width(targetTableW).
						Shrink(0).
						Translate(-cs.tableScrollX.X, 0).
						Children(renderHeaderRow)
				})

			sc := ui.Scroll(c).Key("col-scroll-" + db.ID).
				TrackScroll(&cs.viewScroll).
				Grow(1).Shrink(1).MinHeight(0).FillWidth()
			if vh := sc.Bounds().H; vh > 0 {
				cs.viewViewportH = vh
			} else if _, winH := c.Size(); winH > 0 {
				cs.viewViewportH = max(320, winH-216)
			} else {
				cs.viewViewportH = 680
			}
			design.ApplyScrollbarCorners(sc, 0, design.ScrollWindowR)
			sc.Children(func() {
				ui.Column(c).
					Key("col-view-stage:"+activeView.ID+":"+activeView.ViewType).
					FillWidth().
					Padding(0, 28, bottomPad, 28).
					Children(func() {
						hsc := design.ApplyScrollbar(
							ui.ScrollHorizontal(c).Key("col-table-hscroll-"+db.ID).TrackScroll(&cs.tableScrollX).FillWidth(),
							0,
						)
						if hw := hsc.Bounds().W; hw > 0 {
							cs.setViewportDim(&cs.tableViewportW, db.ID, hw)
						}
						hsc.Children(func() {
							bodyBox := ui.Column(c).Key("col-table-" + db.ID).FillWidth().MinWidth(targetTableW)
							cs.lastTableRect[db.ID] = bodyBox.Bounds()
							bodyBox.Children(renderBodyRows)
						})
					})
			})
		})
		return
	}
	tableOuter.Children(func() {
		hsc := design.ApplyScrollbar(ui.ScrollHorizontal(c).Key("col-table-hscroll-"+db.ID).TrackScroll(&cs.tableScrollX).FillWidth(), 0)
		if hw := hsc.Bounds().W; hw > 0 {
			cs.setViewportDim(&cs.tableViewportW, db.ID, hw)
		}
		hsc.Children(renderTableColumns)
	})
}

func (a *App) renderCellTrailingActionBtn(
	c *ui.Context,
	key string,
	prop model.PropertyDefinition,
	textVal string,
	parentHovered bool,
) {
	if strings.TrimSpace(textVal) == "" {
		return
	}
	if prop.Type != "url" && prop.Type != "email" && prop.Type != "phone" {
		return
	}
	iconName := "copy"
	tooltip := "Copy"
	label := "Copy " + prop.Name
	if prop.Type == "url" {
		iconName = "external-link"
		tooltip = "Open link"
		label = "Open link: " + prop.Name
	}
	valCopy := textVal
	propType := prop.Type

	actBtn := ui.ButtonBase(c.Key(key)).
		Label(label).
		Tooltip(tooltip).
		Size(20, 20).
		Shrink(0).
		Radius(design.SurfaceRadiusControl()).
		Center().
		FocusRing(false).
		Cursor(ui.CursorPointer).
		OnClick(func() {
			if propType == "url" {
				if target := normalizeOpenableURL(valCopy); target != "" {
					c.OpenURL(target)
				} else {
					a.ToastError("Unsupported link", "Only http, https, mailto, and tel links can be opened.")
				}
			} else {
				c.WriteClipboard(valCopy)
				a.ToastSuccess("Copied")
			}
		})
	btnHovered := actBtn.Hovered()
	if btnHovered {
		actBtn.Background(design.ColorWashHover())
	}
	opacity := float32(0)
	if parentHovered || btnHovered {
		opacity = 1
	}
	design.AnimateOpacity(c, actBtn, opacity)
	actBtn.Children(func() {
		fg := design.ColorMutedForeground()
		if btnHovered {
			fg = design.ColorForeground()
		}
		design.Icon(c, iconName, 12, fg)
	})
}

func (a *App) renderCollectionTableCell(
	c *ui.Context,
	cs *collectionViewState,
	dbIdx *dbCollectionIndex,
	dbID string,
	blockID string,
	keyScope string,
	row *noteops.NoteSummary,
	dbRowIdx int,
	prop *model.PropertyDefinition,
	dbPropIdx int,
	lookup cellLookup,
	colW float32,
	colors *tableRenderColors,
) {
	rowID := row.ID
	propID := prop.ID
	propType := prop.Type
	var wrapKey, innerKey, label string
	if blockID == "" && dbIdx != nil {
		wrapKey, innerKey, label = dbIdx.tableCellKeys(dbRowIdx, dbPropIdx, rowID, propID, propType, prop.Name)
	} else {
		suffix := keyScope + rowID + "-" + propID
		wrapKey = "cell-" + suffix
		switch propType {
		case "checkbox":
			innerKey = "cell-cb-" + suffix
			label = "cell-cb-host-" + suffix
		case "select", "status":
			innerKey = "cell-sel-" + suffix
			label = "Select " + prop.Name + " " + rowID
		case "multi_select":
			innerKey = "cell-ms-" + suffix
			label = "Select " + prop.Name + " " + rowID
		case "date":
			innerKey = "cell-date-" + suffix
			label = "Edit " + prop.Name + " " + rowID
		case "created_time", "updated_time":
		default:
			innerKey = "cell-btn-" + suffix
			label = "Edit " + prop.Name + " " + rowID
		}
	}

	cKey := cellRectKey{blockID: blockID, rowID: rowID, propID: propID}
	cell := ui.Row(c).Key(wrapKey).
		Width(colW).Shrink(0).FillHeight().
		Padding(0, 10).AlignItems(ui.Center).Gap(4)
	cs.recordCellRect(cKey, cell.Bounds())
	if cs.tableStepScrollKey == cKey {
		design.ScrollMenuRowIntoView(c, cell, false)
		cs.tableStepScrollKey = cellRectKey{}
	}

	var (
		dv      decodedCellVal
		hasMeta bool
	)
	if propType != "created_time" && propType != "updated_time" {
		if dbIdx != nil && lookup.overrideNote == "" && lookup.fallbackMap == nil && lookup.singleRow == nil && dbRowIdx >= 0 && dbPropIdx >= 0 {
			dv = dbIdx.decodedCellAt(dbRowIdx, dbPropIdx)
			hasMeta = dbIdx.propMetaSlice[dbPropIdx].HasOptions
		} else {
			dv, _ = lookup.get(rowID, propID, propType)
			if dbIdx != nil && dbPropIdx >= 0 && dbPropIdx < len(dbIdx.propMetaSlice) {
				hasMeta = dbIdx.propMetaSlice[dbPropIdx].HasOptions
			}
		}
	}
	textVal := dv.Text
	boolVal := dv.Bool
	uiFont := colors.uiFont

	cell.Children(func() {
		switch propType {
		case "checkbox":
			next := !boolVal
			cbActive := cs.editingBlockID == blockID && cs.editingRowID == rowID && cs.editingPropID == propID
			cbHost := ui.Row(c).Key(label).
				Padding(2).Radius(5).Center().Focusable().FocusRing(false)
			if cbActive || cbHost.Focused() {
				cbHost.Border(1.5, colors.accent)
			}
			justFocused := false
			if cbActive && cs.editingFocus {
				cbHost.Focus()
				cs.editingFocus = false
				justFocused = true
			}
			if cbActive {
				if cbHost.Shortcut(0, ui.KeyEscape) || (!justFocused && cbHost.FocusLeft()) {
					cs.editingRowID = ""
					cs.editingPropID = ""
				} else if cbHost.Shortcut(0, ui.KeySpace) || cbHost.Shortcut(0, ui.KeyEnter) {
					a.saveCollectionCellValue(rowID, *prop, "", next)
				} else if cbHost.Shortcut(0, ui.KeyTab) {
					if !a.stepCollectionTableCellForBlock(dbID, blockID, rowID, propID, 1) {
						cs.editingRowID = ""
						cs.editingPropID = ""
					}
				} else if cbHost.Shortcut(ui.Shift, ui.KeyTab) {
					if !a.stepCollectionTableCellForBlock(dbID, blockID, rowID, propID, -1) {
						cs.editingRowID = ""
						cs.editingPropID = ""
					}
				}
			}
			cbHost.Children(func() {
				design.Checkbox(c, boolVal,
					design.WithCheckboxID(innerKey),
					design.WithSurfaceStyle(),
					design.WithCheckboxOnClick(func() {
						cs.tableStepBlockID = blockID
						if dbIdx != nil {
							if pDef, ok := dbIdx.propByID[propID]; ok {
								a.saveCollectionCellValue(rowID, pDef, "", next)
								return
							}
						}
						a.saveCollectionCellValue(rowID, model.PropertyDefinition{ID: propID, Type: propType}, "", next)
					}),
				)
			})

		case "select", "status":
			optLabel, optColor := dv.DisplayText, dv.DisplayColor
			if !hasMeta && textVal != "" {
				optLabel, optColor = resolveSelectOptionDisplay(parsePropertyOptionsOrdered(prop.ConfigJSON), textVal)
			}
			btn := ui.ButtonBase(c.Key(innerKey)).
				Label(label).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer)
			if btn.Clicked() {
				cs.tableStepBlockID = blockID
				a.openSelectCellPopover(dbID, rowID, propID, btn.Bounds())
				cs.selectCellBlockID = blockID
			}
			btn.Children(func() {
				if optLabel != "" {
					renderSemanticPill(c, optLabel, optColor)
				} else {
					ui.Text(c, "—").Font(uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
				}
			})

		case "multi_select":
			btn := ui.ButtonBase(c.Key(innerKey)).
				Label(label).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).Clip().
				FocusRing(false).
				Cursor(ui.CursorPointer)
			if btn.Clicked() {
				cs.tableStepBlockID = blockID
				a.openMultiSelectCellPopover(dbID, rowID, propID, btn.Bounds())
				cs.multiSelectBlockID = blockID
			}
			btn.Children(func() {
				if len(dv.MultiIDs) == 0 {
					ui.Text(c, "—").Font(uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
					return
				}
				if hasMeta {
					for i := range dv.MultiBadges {
						renderSemanticPill(c, dv.MultiBadges[i].Label, dv.MultiBadges[i].Color)
					}
					return
				}
				fallbackOpts := parsePropertyOptionsOrdered(prop.ConfigJSON)
				for _, id := range dv.MultiIDs {
					if lbl, col := resolveSelectOptionDisplay(fallbackOpts, id); lbl != "" {
						renderSemanticPill(c, lbl, col)
					}
				}
			})

		case "date":
			btn := ui.ButtonBase(c.Key(innerKey)).
				Label(label).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(5).
				FocusRing(false).
				Cursor(ui.CursorPointer)
			if btn.Clicked() {
				cs.tableStepBlockID = blockID
				a.openDatePickerPopover("cell", dbID, rowID, propID, "", textVal, btn.Bounds())
				cs.datePickerBlockID = blockID
			}
			btn.Children(func() {
				if textVal == "" {
					ui.Text(c, "—").Font(uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
				} else {
					dispDate := dv.DisplayText
					if dispDate == "" {
						dispDate = formatDisplayDate(textVal)
					}
					design.Icon(c, "calendar", 11.5, colors.muted)
					ui.Text(c, dispDate).Font(uiFont).FontSize(design.TextXS).TextColor(colors.fg).SingleLine().Shrink(1)
				}
			})

		case "created_time":
			ui.Text(c, dbIdx.tableRowCreatedTS(dbRowIdx, row.CreatedAt)).
				Font(uiFont).FontSize(design.TextXS).TextColor(colors.muted).SingleLine().Shrink(1)

		case "updated_time":
			ui.Text(c, dbIdx.tableRowUpdatedTS(dbRowIdx, row.UpdatedAt)).
				Font(uiFont).FontSize(design.TextXS).TextColor(colors.muted).SingleLine().Shrink(1)

		default:
			// text, number, url, email, phone: click for inline edit + hover trailing 20x20 action icon button
			if cs.editingBlockID == blockID && cs.editingRowID == rowID && cs.editingPropID == propID {
				propCopy := *prop
				ph := placeholderForPropType(propType)
				tabStepped := false
				numInvalid := false
				if propType == "number" {
					_, nErr := validateAndEncodeCellValueJSON(propType, cs.editingText, false)
					numInvalid = nErr != nil
				}
				if numInvalid {
					cell.InsetShadow(0, -1.5, 0, 0, colors.destructive).
						Tooltip("Enter a valid number (Esc to cancel)")
				}
				inp := ui.TextInputBase(c.Key("cell-inp-"+keyScope+rowID+"-"+propID), &cs.editingText).
					Grow(1).FillHeight().MinWidth(0).
					Font(uiFont).FontSize(design.TextXS).
					TextColor(colors.fg).
					Placeholder(ph).PlaceholderColor(colors.fieldPH).
					CaretColor(colors.caret).SelectionColor(colors.selection).
					FocusRing(false).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
							val := k.Text()
							cs.editingText = val
							if _, vErr := validateAndEncodeCellValueJSON(propCopy.Type, val, false); vErr != nil {
								a.st.Invalidate()
								return true
							}
							a.saveCollectionCellValue(rowID, propCopy, val, false)
							delta := 1
							if k.Mods&ui.Shift != 0 {
								delta = -1
							}
							if a.stepCollectionTableCellForBlock(dbID, blockID, rowID, propID, delta) {
								tabStepped = true
								return true
							}
							tabStepped = true
							cs.editingRowID = ""
							cs.editingPropID = ""
							return false
						}
						return false
					})
				if numInvalid {
					ui.Text(c, "Number").
						Font(uiFont).FontSize(9.5).FontWeight(500).
						TextColor(colors.destructive).SingleLine().Shrink(0)
				}
				justFocused := false
				if cs.editingFocus {
					inp.Focus()
					cs.editingFocus = false
					justFocused = true
				}
				if !tabStepped && inp.Shortcut(0, ui.KeyEscape) {
					cs.editingRowID = ""
					cs.editingPropID = ""
				} else if !tabStepped && (inp.Submitted() || (!justFocused && inp.FocusLeft())) {
					val := cs.editingText
					if _, vErr := validateAndEncodeCellValueJSON(propCopy.Type, val, false); vErr != nil {
						if inp.Submitted() {
							cs.editingFocus = true
						}
						a.st.Invalidate()
						return
					}
					cs.editingRowID = ""
					cs.editingPropID = ""
					a.saveCollectionCellValue(rowID, propCopy, val, false)
				}
				return
			}

			btn := ui.ButtonBase(c.Key(innerKey)).
				Label(label).
				Grow(1).Shrink(1).MinWidth(0).FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).
				FocusRing(false).
				Cursor(ui.CursorText)
			if btn.Clicked() {
				cs.tableStepBlockID = blockID
				cs.editingBlockID = blockID
				cs.editingRowID = rowID
				cs.editingPropID = propID
				cs.editingText = textVal
				cs.editingFocus = true
				a.st.Invalidate()
			}
			btn.Children(func() {
				if textVal == "" {
					ui.Text(c, "—").Font(uiFont).FontSize(design.TextXS).TextColor(colors.placeholder).SingleLine()
				} else if propType == "url" {
					ui.Text(c, textVal).Font(uiFont).FontSize(design.TextXS).TextColor(colors.link).SingleLine().Shrink(1)
				} else {
					ui.Text(c, textVal).Font(uiFont).FontSize(design.TextXS).TextColor(colors.fg).SingleLine().Shrink(1)
				}
			})

			if textVal != "" && (propType == "url" || propType == "email" || propType == "phone") {
				a.renderCellTrailingActionBtn(c, "cell-act-"+rowID+"-"+propID, *prop, textVal, cell.Hovered())
			}
		}
	})
}

func resolveSelectOptionDisplay(opts []collectionPropDraftOption, val string) (label, color string) {
	v := strings.TrimSpace(val)
	if v == "" {
		return "", ""
	}
	for _, o := range opts {
		if o.ID == v || o.Label == v {
			return o.Label, o.Color
		}
	}
	return v, "slate"
}

func renderSemanticPill(c *ui.Context, label, colorName string) {
	bg, fg, dot := design.SemanticTagColors(colorName)
	ui.Row(c).
		Padding(2, 8).
		Radius(design.RadiusPill).
		Background(bg).
		AlignItems(ui.Center).
		Gap(5).
		Shrink(0).
		Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
			ui.Text(c, label).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
		})
}

// renderCollectionGlobalTagPill renders a workspace global #tag pill inside Collection cells,
// cards, and filter pickers using the Chromatic Tag palette with a leading "#" so global tags
// stay visually unmistakable from local Collection select/multi-select options.
func (a *App) renderCollectionGlobalTagPill(c *ui.Context, snap state.WorkspaceSnapshot, rawTag string) {
	clean := strings.TrimSpace(strings.TrimLeft(rawTag, "#"))
	if clean == "" {
		return
	}
	bg, fg, _ := a.resolveTagColors(snap, clean)
	ui.Row(c).
		Padding(2, 7).
		Radius(design.RadiusPill).
		Background(bg).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Text(c, "#"+clean).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
		})
}

func (a *App) renderCollectionColumnHeaderPopover(
	c *ui.Context,
	db model.Database,
	activeView model.View,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	targetBlock string,
) {
	cs := a.colState()
	if !cs.colHdrMenuOpen || cs.colHdrMenuDBID != db.ID || cs.colHdrMenuViewID != activeView.ID || cs.colHdrMenuTargetBlock != targetBlock {
		return
	}
	orderedProps := orderCollectionPropsForView(activeView, props)
	propIdx := -1
	var prop model.PropertyDefinition
	for i, p := range orderedProps {
		if p.ID == cs.colHdrMenuPropID {
			propIdx = i
			prop = p
			break
		}
	}
	if propIdx < 0 {
		cs.colHdrMenuOpen = false
		return
	}

	closeMenu := func() {
		cs.colHdrMenuOpen = false
		cs.colHdrMenuPropID = ""
		cs.colHdrMenuTargetBlock = ""
		cs.colHdrMenuIdx = 0
	}

	sortRules := parseViewSortRules(activeView.SortJSON)
	isSortAsc := len(sortRules) > 0 && sortRules[0].PropID == prop.ID && sortRules[0].Dir == "asc"
	isSortDesc := len(sortRules) > 0 && sortRules[0].PropID == prop.ID && sortRules[0].Dir == "desc"

	type colActionSpec struct {
		key      string
		icon     string
		label    string
		checked  bool
		disabled bool
		sepAfter bool
		run      func()
	}
	actions := []colActionSpec{
		{
			key:     "col-hm-sort-asc",
			icon:    "arrow-up",
			label:   "Sort ascending",
			checked: isSortAsc,
			run: func() {
				closeMenu()
				var next []viewSortRule
				if !isSortAsc {
					next = append(next, viewSortRule{PropID: prop.ID, Dir: "asc"})
				}
				for _, r := range sortRules {
					if r.PropID != prop.ID {
						next = append(next, r)
					}
				}
				a.saveViewSortRules(db, activeView, next)
			},
		},
		{
			key:     "col-hm-sort-desc",
			icon:    "arrow-down",
			label:   "Sort descending",
			checked: isSortDesc,
			run: func() {
				closeMenu()
				var next []viewSortRule
				if !isSortDesc {
					next = append(next, viewSortRule{PropID: prop.ID, Dir: "desc"})
				}
				for _, r := range sortRules {
					if r.PropID != prop.ID {
						next = append(next, r)
					}
				}
				a.saveViewSortRules(db, activeView, next)
			},
		},
		{
			key:      "col-hm-filter",
			icon:     "list-filter",
			label:    "Filter by this property",
			sepAfter: len(orderedProps) <= 1,
			run: func() {
				anchor := cs.colHdrMenuRect
				blk := cs.colHdrMenuTargetBlock
				closeMenu()
				fields := buildCollectionFilterFields(props)
				fm := findFilterFieldMeta(fields, prop.ID)
				next := parseViewFilterConfig(activeView.FilterJSON)
				op := defaultFilterOpForKind(fm.Kind)
				rule := viewFilterRule{
					ID:     newFilterRuleID(),
					PropID: fm.ID,
					Op:     op,
					Value:  "",
				}
				next.Rules = append(next.Rules, rule)
				a.closeCollectionPopovers()
				cs.filterOpen = true
				cs.filterTargetBlock = blk
				cs.filterRect = anchor
				if isOptionBasedPropType(fm.Kind) || fm.Kind == "tags" {
					cs.filterSubPickerRuleID = rule.ID
					cs.filterSubPickerKind = "opt"
				} else if !isUnaryFilterOp(op) {
					cs.filterFocusRuleID = rule.ID
				}
				a.saveViewFilterConfig(db, activeView, next)
				a.st.Invalidate()
			},
		},
	}
	if len(orderedProps) > 1 {
		actions = append(actions,
			colActionSpec{
				key:      "col-hm-move-left",
				icon:     "arrow-left",
				label:    "Move left",
				disabled: propIdx <= 0,
				run: func() {
					closeMenu()
					a.moveViewPropertyOrder(db, activeView, sysProps, props, prop.ID, -1)
				},
			},
			colActionSpec{
				key:      "col-hm-move-right",
				icon:     "arrow-right",
				label:    "Move right",
				disabled: propIdx >= len(orderedProps)-1,
				sepAfter: true,
				run: func() {
					closeMenu()
					a.moveViewPropertyOrder(db, activeView, sysProps, props, prop.ID, 1)
				},
			},
		)
	}
	actions = append(actions,
		colActionSpec{
			key:   "col-hm-edit",
			icon:  "pencil",
			label: "Edit property…",
			run: func() {
				anchor := cs.colHdrMenuRect
				blk := targetBlock
				closeMenu()
				a.openEditPropertyPopover(db.ID, prop, anchor)
				cs.propEditorBlockID = blk
			},
		},
		colActionSpec{
			key:   "col-hm-hide",
			icon:  "eye-off",
			label: "Hide in view",
			run: func() {
				closeMenu()
				a.toggleViewPropertyVisibility(db, activeView, sysProps, props, prop.ID)
			},
		},
	)

	enabled := make([]int, 0, len(actions))
	for i, act := range actions {
		if !act.disabled {
			enabled = append(enabled, i)
		}
	}
	if cs.colHdrMenuIdx < 0 || cs.colHdrMenuIdx >= len(enabled) {
		cs.colHdrMenuIdx = 0
	}

	left, top, fitH, _ := placePopover(c, cs.colHdrMenuRect, design.AlignStart, design.MenuWSM, 224, 280)
	ui.Overlay(c, func() {
		pop := design.NewPopover("col-hdr-menu-pop").
			Menu().
			Width(design.MenuWSM).
			Fit(fitH).
			OnClickOutside(closeMenu).
			Render(c, func(c *ui.Context) {
				keyUp := c.Shortcut(0, ui.KeyUp)
				keyDown := c.Shortcut(0, ui.KeyDown)
				keyEnter := c.Shortcut(0, ui.KeyEnter)
				keyEsc := c.Shortcut(0, ui.KeyEscape)
				if keyEsc {
					closeMenu()
					return
				}
				hdrNavMoved := false
				if keyDown && len(enabled) > 0 {
					cs.colHdrMenuIdx = (cs.colHdrMenuIdx + 1) % len(enabled)
					hdrNavMoved = true
				} else if keyUp && len(enabled) > 0 {
					cs.colHdrMenuIdx = (cs.colHdrMenuIdx - 1 + len(enabled)) % len(enabled)
					hdrNavMoved = true
				} else if keyEnter && len(enabled) > 0 {
					actions[enabled[cs.colHdrMenuIdx]].run()
					return
				}

				activeActIdx := -1
				if len(enabled) > 0 {
					activeActIdx = enabled[cs.colHdrMenuIdx]
				}
				for i, act := range actions {
					item := act
					mi := design.NewMenuItem(item.key).
						Icon(item.icon).
						Label(item.label).
						Checked(item.checked).
						Selected(i == activeActIdx).
						Disabled(item.disabled)
					if !item.disabled {
						mi.OnClick(item.run)
					}
					miEl := mi.Render(c)
					if i == activeActIdx && hdrNavMoved {
						design.ScrollMenuRowIntoView(c, miEl, false)
					}
					if item.sepAfter {
						design.MenuSeparator(c)
					}
				}
			})
		pop.Absolute().Left(left).Top(top).Modal().Focusable().FocusRing(false).AutoFocus()
	})
}

func (a *App) openSelectCellPopover(dbID, rowID, propID string, anchor ui.Rect) {
	cs := a.colState()
	wasSame := cs.selectCellRow == rowID && cs.selectCellProp == propID && (cs.selectCellDBID == "" || cs.selectCellDBID == dbID)
	a.closeCollectionPopovers()
	if !wasSame {
		cs.selectCellRow = rowID
		cs.selectCellProp = propID
		cs.selectCellDBID = dbID
		cs.selectCellRect = anchor
		cs.selectNewOpt = ""
		cs.selectLastQuery = ""
		cs.selectActiveIdx = 0
		cs.selectScrollToActive = false
		cs.selectFocus = true
		a.st.Invalidate()
	}
}

func (a *App) openMultiSelectCellPopover(dbID, rowID, propID string, anchor ui.Rect) {
	cs := a.colState()
	wasSame := cs.multiSelectRow == rowID && cs.multiSelectProp == propID && (cs.multiSelectDBID == "" || cs.multiSelectDBID == dbID)
	a.closeCollectionPopovers()
	if !wasSame {
		cs.multiSelectRow = rowID
		cs.multiSelectProp = propID
		cs.multiSelectDBID = dbID
		cs.multiSelectRect = anchor
		cs.multiSelectQuery = ""
		cs.multiSelectLastQuery = ""
		cs.multiSelectActiveIdx = 0
		cs.multiSelectScrollToActive = false
		cs.multiSelectFocus = true
		a.st.Invalidate()
	}
}

// --- Inline Select Cell Popover (with search, ↑/↓ keyboard navigation, and explicit Create!) ---

func (a *App) renderSelectCellPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
	lookup cellLookup,
	targetBlock string,
) {
	cs := a.colState()
	if cs.selectCellRow == "" || cs.selectCellProp == "" || cs.selectCellBlockID != targetBlock {
		return
	}
	if cs.selectCellDBID != "" && cs.selectCellDBID != db.ID {
		return
	}
	var prop *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.selectCellProp {
			prop = &props[i]
			break
		}
	}
	if prop == nil {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectCellDBID = ""
		return
	}
	opts := lookup.optionsFor(*prop)
	curDV, _ := lookup.get(cs.selectCellRow, prop.ID, prop.Type)
	curVal := curDV.Text
	rowID := cs.selectCellRow
	propCopy := *prop

	closeSelectPop := func() {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectCellDBID = ""
		cs.selectNewOpt = ""
		cs.selectLastQuery = ""
		cs.selectActiveIdx = 0
		cs.selectFocus = false
		cs.selectScrollToActive = false
	}

	addAndSelectOption := func() {
		lbl := strings.TrimSpace(cs.selectNewOpt)
		if lbl == "" {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		grp := ""
		if propCopy.Type == "status" {
			grp = inferStatusGroup(lbl)
		}
		newOpt := collectionPropDraftOption{
			ID:    newOptionID(),
			Label: lbl,
			Color: collectionSemanticPalette[len(opts)%len(collectionSemanticPalette)],
			Group: grp,
		}
		updatedOpts := append(opts, newOpt)
		cfg := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(propCopy.ConfigJSON), true)
		if _, err := ops.UpdateProperty(context.Background(), propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfg,
		}); err != nil {
			a.ToastError("Failed to add option", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		a.saveCollectionCellValue(rowID, propCopy, newOpt.ID, false)
		closeSelectPop()
	}

	queryTrim := strings.TrimSpace(cs.selectNewOpt)
	queryLower := strings.ToLower(queryTrim)
	exactMatchExists := false
	for _, o := range opts {
		if strings.EqualFold(strings.TrimSpace(o.Label), queryTrim) {
			exactMatchExists = true
			break
		}
	}

	type selectGroupBlock struct {
		label string
		opts  []collectionPropDraftOption
	}
	var groupedBlocks []selectGroupBlock
	var orderedFiltered []collectionPropDraftOption
	if propCopy.Type == "status" {
		groups := []struct {
			key   string
			label string
		}{
			{model.StatusGroupTodo, "To-do"},
			{model.StatusGroupInProgress, "In progress"},
			{model.StatusGroupComplete, "Complete"},
		}
		for _, g := range groups {
			var gOpts []collectionPropDraftOption
			for _, o := range opts {
				if effectiveStatusGroup(o) != g.key {
					continue
				}
				if queryLower == "" || strings.Contains(strings.ToLower(o.Label), queryLower) {
					gOpts = append(gOpts, o)
					orderedFiltered = append(orderedFiltered, o)
				}
			}
			if len(gOpts) > 0 {
				groupedBlocks = append(groupedBlocks, selectGroupBlock{label: g.label, opts: gOpts})
			}
		}
	} else {
		for _, o := range opts {
			if queryLower == "" || strings.Contains(strings.ToLower(o.Label), queryLower) {
				orderedFiltered = append(orderedFiltered, o)
			}
		}
	}

	showCreateRow := queryTrim != "" && !exactMatchExists
	totalItems := len(orderedFiltered)
	if showCreateRow {
		totalItems++
	}
	if cs.selectNewOpt != cs.selectLastQuery {
		cs.selectLastQuery = cs.selectNewOpt
		cs.selectActiveIdx = 0
		cs.selectScrollToActive = true
	}
	if totalItems == 0 {
		cs.selectActiveIdx = -1
	} else if cs.selectActiveIdx < 0 {
		cs.selectActiveIdx = 0
	} else if cs.selectActiveIdx >= totalItems {
		cs.selectActiveIdx = totalItems - 1
	}

	selectHighlightedOrCreate := func() {
		if cs.selectActiveIdx >= 0 && cs.selectActiveIdx < len(orderedFiltered) {
			chosen := orderedFiltered[cs.selectActiveIdx]
			a.saveCollectionCellValue(rowID, propCopy, chosen.ID, false)
			closeSelectPop()
			return
		}
		if showCreateRow && (cs.selectActiveIdx == len(orderedFiltered) || len(orderedFiltered) == 0) {
			addAndSelectOption()
		}
	}

	renderOptRow := func(c *ui.Context, idx int, opt collectionPropDraftOption) {
		active := curVal == opt.ID || curVal == opt.Label
		highlighted := idx == cs.selectActiveIdx
		canDelete := propCopy.Type != "status"
		rowWrap := ui.Row(c).Key("sel-opt-row-"+opt.ID).
			FillWidth().Height(28).Padding(0, 4, 0, 6).Gap(4).
			Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
			AlignItems(ui.Center)
		rowHovered := rowWrap.Hovered()
		if highlighted {
			rowWrap.Background(design.ColorBrandAccentSoft())
			if cs.selectScrollToActive {
				rowWrap.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
				cs.selectScrollToActive = false
			}
		} else if rowHovered || active {
			rowWrap.Background(design.ColorWashHover())
		}
		rowWrap.Children(func() {
			rowBtn := ui.ButtonBase(c.Key("sel-opt-" + opt.ID)).
				Label("Option: " + opt.Label).
				Grow(1).Shrink(1).MinWidth(0).Height(26).
				Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
				KeepFocus().
				FocusRing(false).Cursor(ui.CursorPointer).
				OnClick(func() {
					a.saveCollectionCellValue(rowID, propCopy, opt.ID, false)
					closeSelectPop()
				})
			rowBtn.Children(func() {
				renderSemanticPill(c, opt.Label, opt.Color)
				if active {
					design.Icon(c, "check", 13, design.ColorBrandAccent())
				}
			})
			if canDelete {
				delBtn := ui.ButtonBase(c.Key("sel-opt-del-"+opt.ID)).
					Label("Delete option: "+opt.Label).
					Tooltip("Delete option from all records").
					Size(20, 20).Radius(5).Center().
					KeepFocus().FocusRing(false).Cursor(ui.CursorPointer).Shrink(0).
					OnClick(func() {
						a.deleteCollectionOptionWithUndo(propCopy, opts, opt, rowID, nil, curVal)
					})
				delCol := design.Alpha(design.ColorMutedForeground(), 0.0)
				if delBtn.Hovered() {
					delBtn.Background(design.ColorDestructiveSoft())
					delCol = design.ColorDestructive()
				} else if rowHovered || highlighted {
					delCol = design.ColorMutedForeground()
				}
				delBtn.Children(func() {
					design.Icon(c, "trash-2", 11, delCol)
				})
			}
		})
	}

	left, top, fitH, _ := placePopover(c, cs.selectCellRect, design.AlignStart, 244, 290, 380)
	ui.Overlay(c, func() {
		design.NewPopover("col-select-cell-pop").
			Padded().
			Width(244).
			Fit(fitH).
			OnClickOutside(closeSelectPop).
			Render(c, func(c *ui.Context) {
				navHandled := false
				ui.Column(c).FillWidth().Gap(5).Children(func() {
					// Top search / create input with ↑/↓ keyboard navigation and smart Enter
					var selIn ui.Element
					selFieldEl := design.NewField("sel-new-opt-in").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("sel-new-opt-in:input"), &cs.selectNewOpt).
								Label("Search or create option…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorForeground()).
								Placeholder("Search or create…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false)
							selIn = in
							if cs.selectNewOpt != "" {
								design.FieldClearButton(c, "sel-new-opt-clear", "Clear", func() {
									cs.selectNewOpt = ""
									cs.selectActiveIdx = 0
									in.Focus()
								})
							}
							if cs.selectFocus {
								in.Focus()
								cs.selectFocus = false
							}
							in.HandleInput(func(ev ui.InputEvent) bool {
								if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
									delta := 1
									if ev.Mods&ui.Shift != 0 {
										delta = -1
									}
									if a.stepCollectionTableCellFromPopover(db.ID, rowID, propCopy.ID, delta) {
										return true
									}
								}
								return false
							})
							if totalItems > 0 && in.Shortcut(0, ui.KeyDown) {
								cs.selectActiveIdx = (cs.selectActiveIdx + 1) % totalItems
								cs.selectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if totalItems > 0 && in.Shortcut(0, ui.KeyUp) {
								cs.selectActiveIdx = (cs.selectActiveIdx - 1 + totalItems) % totalItems
								cs.selectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if in.Submitted() {
								navHandled = true
								selectHighlightedOrCreate()
							}
						})
					design.AttachFieldFocus(selFieldEl, selIn)

					if !navHandled && totalItems > 0 {
						if c.Shortcut(0, ui.KeyDown) {
							cs.selectActiveIdx = (cs.selectActiveIdx + 1) % totalItems
							cs.selectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyUp) {
							cs.selectActiveIdx = (cs.selectActiveIdx - 1 + totalItems) % totalItems
							cs.selectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyEnter) {
							selectHighlightedOrCreate()
						}
					}

					design.Separator(c)

					listScroll := ui.Scroll(c).Key("sel-opt-scroll").FillWidth().MaxHeight(max(120, fitH-100))
					design.ApplyScrollbar(listScroll, 4)
					listScroll.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if propCopy.Type == "status" {
								flatIdx := 0
								for _, grp := range groupedBlocks {
									ui.Text(c, grp.label).
										Font(theme.UIFamily()).
										FontSize(10.5).
										FontWeight(600).
										TextColor(design.ColorMutedForeground()).
										Padding(2, 6, 0, 6)
									for _, o := range grp.opts {
										renderOptRow(c, flatIdx, o)
										flatIdx++
									}
								}
							} else {
								for idx, o := range orderedFiltered {
									renderOptRow(c, idx, o)
								}
							}

							if len(orderedFiltered) == 0 && queryTrim == "" {
								design.MutedLabel(c, "Type to create an option…")
							}

							if showCreateRow {
								createIdx := len(orderedFiltered)
								createHighlighted := cs.selectActiveIdx == createIdx
								createBtn := ui.ButtonBase(c.Key("sel-create-opt")).
									Label("Create option: "+queryTrim).
									FillWidth().Height(28).Padding(0, 6).Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
									KeepFocus().
									FocusRing(false).Cursor(ui.CursorPointer).
									OnClick(addAndSelectOption)
								if createHighlighted {
									createBtn.Background(design.ColorBrandAccentSoft())
									if cs.selectScrollToActive {
										createBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.selectScrollToActive = false
									}
								} else if createBtn.Hovered() {
									createBtn.Background(design.ColorWashHover())
								}
								createBtn.Children(func() {
									design.Icon(c, "plus", 12.5, design.ColorBrandAccent())
									ui.Text(c, fmt.Sprintf("Create %q", queryTrim)).
										Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
								})
							}
						})
					})

					if curVal != "" {
						design.Separator(c)
						design.GhostButton("sel-opt-clear").
							Size(design.ButtonXs).
							Label("Clear").
							OnClick(func() {
								a.saveCollectionCellValue(rowID, propCopy, "", false)
								closeSelectPop()
							}).
							Render(c).FillWidth()
					}
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Inline Multi-select Cell Popover (selected pills with × removal + ↑/↓ navigation + smart Enter + explicit Create!) ---

func (a *App) deleteCollectionOptionWithUndo(
	propCopy model.PropertyDefinition,
	allOpts []collectionPropDraftOption,
	targetOpt collectionPropDraftOption,
	curRowID string,
	curMultiIDs []string,
	curSelectVal string,
) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	nextOpts := make([]collectionPropDraftOption, 0, max(0, len(allOpts)-1))
	for _, o := range allOpts {
		if o.ID != targetOpt.ID {
			nextOpts = append(nextOpts, o)
		}
	}
	origCfg := propCopy.ConfigJSON
	nextCfg := encodePropertyConfig(nextOpts, parsePropertyRecordVisibility(propCopy.ConfigJSON), isOptionBasedPropType(propCopy.Type))
	ctx := context.Background()
	if _, err := ops.UpdateProperty(ctx, propCopy.ID, noteops.UpdatePropertyInput{
		ConfigJSON: &nextCfg,
	}); err != nil {
		a.ToastError("Failed to delete option", err.Error())
		return
	}

	type clearedRowSnapshot struct {
		noteID    string
		valueType string
		prevJSON  string
	}
	var (
		clearedRows []clearedRowSnapshot
		seenNoteID  = make(map[string]bool)
		clearFailed int
		clearErr    error
	)
	snap := a.st.Snapshot()
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil || pv.PropertyID != propCopy.ID {
			continue
		}
		if propCopy.Type == "multi_select" {
			ids := decodeMultiSelectIDs(pv.ValueJSON)
			nextIDs := make([]string, 0, len(ids))
			matched := false
			for _, id := range ids {
				if id == targetOpt.ID {
					matched = true
					continue
				}
				nextIDs = append(nextIDs, id)
			}
			if !matched {
				continue
			}
			seenNoteID[pv.NoteID] = true
			vj := encodeMultiSelectJSON(nextIDs)
			if _, err := ops.SetNotePropertyValue(ctx, pv.NoteID, propCopy.ID, noteops.SetPropertyValueInput{
				ValueType: "multi_select",
				ValueJSON: &vj,
			}); err != nil {
				clearFailed++
				clearErr = err
				continue
			}
			vt := pv.ValueType
			if vt == "" {
				vt = "multi_select"
			}
			clearedRows = append(clearedRows, clearedRowSnapshot{
				noteID:    pv.NoteID,
				valueType: vt,
				prevJSON:  pv.ValueJSON,
			})
		} else {
			val, _ := decodeCellRawValue(propCopy.Type, pv.ValueJSON)
			if val != targetOpt.ID && val != targetOpt.Label {
				continue
			}
			seenNoteID[pv.NoteID] = true
			emptyVJ := encodeCellValueJSON(propCopy.Type, "", false)
			if _, err := ops.SetNotePropertyValue(ctx, pv.NoteID, propCopy.ID, noteops.SetPropertyValueInput{
				ValueType: propCopy.Type,
				ValueJSON: &emptyVJ,
			}); err != nil {
				clearFailed++
				clearErr = err
				continue
			}
			vt := pv.ValueType
			if vt == "" {
				vt = propCopy.Type
			}
			clearedRows = append(clearedRows, clearedRowSnapshot{
				noteID:    pv.NoteID,
				valueType: vt,
				prevJSON:  pv.ValueJSON,
			})
		}
	}

	hadInTpl := false
	_, isTplCur := parseTemplateEditRowKey(curRowID)
	if curRowID != "" && isTplCur {
		if propCopy.Type == "multi_select" {
			nextIDs := make([]string, 0, len(curMultiIDs))
			for _, id := range curMultiIDs {
				if id == targetOpt.ID {
					hadInTpl = true
					continue
				}
				nextIDs = append(nextIDs, id)
			}
			if hadInTpl {
				a.saveMultiSelectCellValue(curRowID, propCopy, nextIDs)
			}
		} else if curSelectVal == targetOpt.ID || curSelectVal == targetOpt.Label {
			hadInTpl = true
			a.saveCollectionCellValue(curRowID, propCopy, "", false)
		}
	} else if curRowID != "" && !seenNoteID[curRowID] {
		if propCopy.Type == "multi_select" {
			nextIDs := make([]string, 0, len(curMultiIDs))
			matched := false
			for _, id := range curMultiIDs {
				if id == targetOpt.ID {
					matched = true
					continue
				}
				nextIDs = append(nextIDs, id)
			}
			if matched {
				vj := encodeMultiSelectJSON(nextIDs)
				if _, err := ops.SetNotePropertyValue(ctx, curRowID, propCopy.ID, noteops.SetPropertyValueInput{
					ValueType: "multi_select",
					ValueJSON: &vj,
				}); err != nil {
					clearFailed++
					clearErr = err
				} else {
					clearedRows = append(clearedRows, clearedRowSnapshot{
						noteID:    curRowID,
						valueType: "multi_select",
						prevJSON:  encodeMultiSelectJSON(curMultiIDs),
					})
				}
			}
		} else if curSelectVal == targetOpt.ID || curSelectVal == targetOpt.Label {
			emptyVJ := encodeCellValueJSON(propCopy.Type, "", false)
			if _, err := ops.SetNotePropertyValue(ctx, curRowID, propCopy.ID, noteops.SetPropertyValueInput{
				ValueType: propCopy.Type,
				ValueJSON: &emptyVJ,
			}); err != nil {
				clearFailed++
				clearErr = err
			} else {
				clearedRows = append(clearedRows, clearedRowSnapshot{
					noteID:    curRowID,
					valueType: propCopy.Type,
					prevJSON:  encodeCellValueJSON(propCopy.Type, curSelectVal, false),
				})
			}
		}
	}

	_ = a.st.Refresh(ctx)
	if clearFailed > 0 {
		a.ToastError(fmt.Sprintf("Failed to clear %q on %d records", targetOpt.Label, clearFailed), clearErr.Error())
	}
	prevMulti := append([]string(nil), curMultiIDs...)
	prevSel := curSelectVal
	rowsToRestore := append([]clearedRowSnapshot(nil), clearedRows...)
	a.ToastUndo("Deleted "+targetOpt.Label, func() {
		uCtx := context.Background()
		restoreCfg := json.RawMessage(origCfg)
		if _, uErr := ops.UpdateProperty(uCtx, propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &restoreCfg,
		}); uErr != nil {
			a.ToastError("Failed to restore option", uErr.Error())
			return
		}
		restoreFailed := 0
		var lastRestoreErr error
		for _, r := range rowsToRestore {
			prevVJ := r.prevJSON
			if _, rErr := ops.SetNotePropertyValue(uCtx, r.noteID, propCopy.ID, noteops.SetPropertyValueInput{
				ValueType: r.valueType,
				ValueJSON: &prevVJ,
			}); rErr != nil {
				restoreFailed++
				lastRestoreErr = rErr
			}
		}
		if hadInTpl && curRowID != "" {
			if propCopy.Type == "multi_select" {
				a.saveMultiSelectCellValue(curRowID, propCopy, prevMulti)
			} else {
				a.saveCollectionCellValue(curRowID, propCopy, prevSel, false)
			}
		}
		_ = a.st.Refresh(uCtx)
		a.st.Invalidate()
		if restoreFailed > 0 {
			a.ToastError(fmt.Sprintf("Restored option; failed on %d records", restoreFailed), lastRestoreErr.Error())
		}
	})
}

// renderCollectionGlobalTagsPopover renders the anchored global #tag picker popover
// for the Collection system "Tags" column (__tags__), directly reading/writing the record's
// workspace-wide #tags without duplicating them into Collection-local multi_select options.
func (a *App) renderCollectionGlobalTagsPopover(
	c *ui.Context,
	db model.Database,
) {
	cs := a.colState()
	rowID := cs.multiSelectRow
	if rowID == "" {
		return
	}

	var snap state.WorkspaceSnapshot
	if a.hasFrameSnap {
		snap = a.frameSnap
	} else if a.st != nil {
		snap = a.st.Snapshot()
	}

	var rowTags []string
	if sum, ok := a.st.FindNote(rowID); ok {
		rowTags = sum.Tags
	} else {
		for i := range snap.Notes {
			if snap.Notes[i].ID == rowID {
				rowTags = snap.Notes[i].Tags
				break
			}
		}
	}

	selectedSet := make(map[string]bool, len(rowTags))
	for _, t := range rowTags {
		clean := strings.TrimSpace(strings.TrimLeft(t, "#"))
		if clean != "" {
			selectedSet[strings.ToLower(clean)] = true
		}
	}

	closeTagsPop := func() {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectDBID = ""
		cs.multiSelectQuery = ""
		cs.multiSelectLastQuery = ""
		cs.multiSelectActiveIdx = 0
		cs.multiSelectFocus = false
		cs.multiSelectScrollToActive = false
	}

	toggleTag := func(tagName string) {
		clean := strings.TrimSpace(strings.TrimLeft(tagName, "#"))
		if clean == "" {
			return
		}
		cs.multiSelectFocus = true
		if selectedSet[strings.ToLower(clean)] {
			a.removeNoteTagQuiet(rowID, clean)
		} else {
			a.addNoteTags(rowID, clean)
		}
	}

	queryTrim := strings.TrimSpace(strings.TrimLeft(cs.multiSelectQuery, "#"))
	queryLower := strings.ToLower(queryTrim)
	createTokens := parseTagInputTokens(cs.multiSelectQuery)

	var filteredTags []noteops.TagInfo
	existingTagLower := make(map[string]bool, len(snap.Tags))
	for _, ti := range snap.Tags {
		clean := strings.TrimSpace(strings.TrimLeft(ti.Label, "#"))
		if clean == "" {
			continue
		}
		lower := strings.ToLower(clean)
		if ti.Count <= 0 && !selectedSet[lower] {
			continue
		}
		existingTagLower[lower] = true
		if queryLower == "" || strings.Contains(lower, queryLower) {
			filteredTags = append(filteredTags, noteops.TagInfo{ID: ti.ID, Label: clean, Count: ti.Count, Color: ti.Color})
		}
	}

	var newCreateTokens []string
	for _, tok := range createTokens {
		if !existingTagLower[strings.ToLower(tok)] {
			newCreateTokens = append(newCreateTokens, tok)
		}
	}

	createAndAttach := func() {
		if len(createTokens) == 0 {
			return
		}
		if a.addNoteTags(rowID, createTokens...) {
			cs.multiSelectQuery = ""
			cs.multiSelectLastQuery = ""
			cs.multiSelectActiveIdx = 0
		}
		cs.multiSelectFocus = true
		a.st.Invalidate()
	}

	showCreateRow := len(newCreateTokens) > 0
	totalItems := len(filteredTags)
	if showCreateRow {
		totalItems++
	}
	if cs.multiSelectQuery != cs.multiSelectLastQuery {
		cs.multiSelectLastQuery = cs.multiSelectQuery
		cs.multiSelectActiveIdx = 0
		cs.multiSelectScrollToActive = true
	}
	if totalItems == 0 {
		cs.multiSelectActiveIdx = -1
	} else if cs.multiSelectActiveIdx < 0 {
		cs.multiSelectActiveIdx = 0
	} else if cs.multiSelectActiveIdx >= totalItems {
		cs.multiSelectActiveIdx = totalItems - 1
	}

	submitHighlightedOrCreate := func() {
		if cs.multiSelectActiveIdx >= 0 && cs.multiSelectActiveIdx < len(filteredTags) {
			toggleTag(filteredTags[cs.multiSelectActiveIdx].Label)
			if queryTrim != "" {
				cs.multiSelectQuery = ""
				cs.multiSelectLastQuery = ""
				cs.multiSelectActiveIdx = 0
			}
			cs.multiSelectFocus = true
			a.st.Invalidate()
			return
		}
		if showCreateRow && (cs.multiSelectActiveIdx == len(filteredTags) || len(filteredTags) == 0) {
			createAndAttach()
		}
	}

	left, top, fitH, _ := placePopover(c, cs.multiSelectRect, design.AlignStart, 268, 290, 380)
	ui.Overlay(c, func() {
		design.NewPopover("col-tags-cell-pop").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(closeTagsPop).
			Render(c, func(c *ui.Context) {
				navHandled := false
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Top area: currently attached global #tag pills with × detach button
					if len(rowTags) > 0 {
						ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
							for _, raw := range rowTags {
								tagName := strings.TrimSpace(strings.TrimLeft(raw, "#"))
								if tagName == "" {
									continue
								}
								bg, fg, _ := a.resolveTagColors(snap, tagName)
								ui.Row(c).Key("col-tag-sel-"+tagName).
									Padding(2, 4, 2, 7).
									Radius(design.RadiusPill).
									Background(bg).
									AlignItems(ui.Center).
									Gap(3).
									Shrink(0).
									Children(func() {
										ui.Text(c, "#"+tagName).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
										rmBtn := ui.ButtonBase(c.Key("col-tag-rm-"+tagName)).
											Label("Remove tag: #"+tagName).
											Tooltip("Remove #"+tagName+" from this record").
											Size(16, 16).
											Radius(design.RadiusPill).
											Center().
											KeepFocus().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											Transition(design.WithMotion(c, design.TransitionColors())).
											OnClick(func() {
												cs.multiSelectFocus = true
												a.removeNoteTagQuiet(rowID, tagName)
											})
										if rmBtn.Hovered() {
											rmBtn.Background(design.ColorWashActive())
										}
										rmBtn.Children(func() {
											design.Icon(c, "x", 10, fg)
										})
									})
							}
						})
					}

					var tagSearchIn ui.Element
					tagFieldEl := design.NewField("col-tag-search-in").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("col-tag-search-in:input"), &cs.multiSelectQuery).
								Label("Search or create #tag…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Search or create #tag…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false)
							tagSearchIn = in
							if cs.multiSelectQuery != "" {
								design.FieldClearButton(c, "col-tag-search-clear", "Clear", func() {
									cs.multiSelectQuery = ""
									cs.multiSelectActiveIdx = 0
									in.Focus()
								})
							}
							if cs.multiSelectFocus {
								in.Focus()
								cs.multiSelectFocus = false
							}
							in.HandleInput(func(ev ui.InputEvent) bool {
								if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
									delta := 1
									if ev.Mods&ui.Shift != 0 {
										delta = -1
									}
									if a.stepCollectionTableCellFromPopover(db.ID, rowID, viewSysPropTags, delta) {
										return true
									}
								}
								return false
							})
							if totalItems > 0 && in.Shortcut(0, ui.KeyDown) {
								cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx + 1) % totalItems
								cs.multiSelectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if totalItems > 0 && in.Shortcut(0, ui.KeyUp) {
								cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx - 1 + totalItems) % totalItems
								cs.multiSelectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if in.Submitted() {
								navHandled = true
								submitHighlightedOrCreate()
							}
						})
					design.AttachFieldFocus(tagFieldEl, tagSearchIn)

					if !navHandled && totalItems > 0 {
						if c.Shortcut(0, ui.KeyDown) {
							cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx + 1) % totalItems
							cs.multiSelectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyUp) {
							cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx - 1 + totalItems) % totalItems
							cs.multiSelectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyEnter) {
							submitHighlightedOrCreate()
						}
					}

					design.Separator(c)

					listScroll := ui.Scroll(c).Key("col-tag-opt-scroll").FillWidth().MaxHeight(max(120, fitH-110))
					design.ApplyScrollbar(listScroll, 4)
					listScroll.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if len(filteredTags) == 0 && queryTrim == "" {
								design.MutedLabel(c, "Type a tag name and press Enter to add.")
							}
							for idx, ti := range filteredTags {
								tag := ti
								active := selectedSet[strings.ToLower(tag.Label)]
								highlighted := idx == cs.multiSelectActiveIdx
								rowBtn := ui.ButtonBase(c.Key("col-tag-opt-"+tag.Label)).
									Label("Toggle tag: #"+tag.Label).
									FillWidth().Height(28).Padding(0, 8, 0, 6).
									Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
									KeepFocus().
									FocusRing(false).Cursor(ui.CursorPointer).
									Transition(design.WithMotion(c, design.TransitionColors())).
									OnClick(func() {
										toggleTag(tag.Label)
									})
								if highlighted {
									rowBtn.Background(design.ColorBrandAccentSoft())
									if cs.multiSelectScrollToActive {
										rowBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.multiSelectScrollToActive = false
									}
								} else if rowBtn.Hovered() || active {
									rowBtn.Background(design.ColorWashHover())
								}
								rowBtn.Children(func() {
									a.renderCollectionGlobalTagPill(c, snap, tag.Label)
									ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
										if tag.Count > 0 {
											ui.Text(c, fmt.Sprintf("%d", tag.Count)).
												Font(theme.UIFamily()).
												FontSize(11).
												TextColor(design.ColorMutedForeground()).
												SingleLine()
										}
										if active {
											design.Icon(c, "check", 13, design.ColorBrandAccent())
										}
									})
								})
							}
							if showCreateRow {
								createIdx := len(filteredTags)
								highlighted := createIdx == cs.multiSelectActiveIdx
								createBtn := ui.ButtonBase(c.Key("col-tag-create")).
									Label("Create tag: #"+strings.Join(newCreateTokens, " #")).
									FillWidth().Height(28).Padding(0, 8).
									Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
									KeepFocus().
									FocusRing(false).Cursor(ui.CursorPointer).
									Transition(design.WithMotion(c, design.TransitionColors())).
									OnClick(func() {
										createAndAttach()
									})
								if highlighted {
									createBtn.Background(design.ColorBrandAccentSoft())
									if cs.multiSelectScrollToActive {
										createBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.multiSelectScrollToActive = false
									}
								} else if createBtn.Hovered() {
									createBtn.Background(design.ColorWashHover())
								}
								createBtn.Children(func() {
									design.Icon(c, "plus", 12, design.ColorBrandAccent())
									ui.Text(c, "Create ").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
									for _, tok := range newCreateTokens {
										a.renderCollectionGlobalTagPill(c, snap, tok)
									}
								})
							}
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) renderMultiSelectCellPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
	lookup cellLookup,
	targetBlock string,
) {
	cs := a.colState()
	if cs.multiSelectRow == "" || cs.multiSelectProp == "" || cs.multiSelectBlockID != targetBlock {
		return
	}
	if cs.multiSelectDBID != "" && cs.multiSelectDBID != db.ID {
		return
	}
	if cs.multiSelectProp == viewSysPropTags {
		a.renderCollectionGlobalTagsPopover(c, db)
		return
	}
	var prop *model.PropertyDefinition
	for i := range props {
		if props[i].ID == cs.multiSelectProp {
			prop = &props[i]
			break
		}
	}
	if prop == nil || prop.Type != "multi_select" {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectDBID = ""
		return
	}

	rowID := cs.multiSelectRow
	propCopy := *prop
	opts := lookup.optionsFor(propCopy)
	selDV, _ := lookup.get(rowID, propCopy.ID, propCopy.Type)
	selectedIDs := selDV.MultiIDs
	selectedSet := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		selectedSet[id] = true
	}

	closeMultiSelectPop := func() {
		cs.multiSelectRow = ""
		cs.multiSelectProp = ""
		cs.multiSelectDBID = ""
		cs.multiSelectQuery = ""
		cs.multiSelectLastQuery = ""
		cs.multiSelectActiveIdx = 0
		cs.multiSelectFocus = false
		cs.multiSelectScrollToActive = false
	}

	removeOption := func(targetID string) {
		next := make([]string, 0, len(selectedIDs))
		for _, id := range selectedIDs {
			if id != targetID {
				next = append(next, id)
			}
		}
		cs.multiSelectFocus = true
		a.saveMultiSelectCellValue(rowID, propCopy, next)
	}

	toggleOption := func(targetID string) {
		if selectedSet[targetID] {
			removeOption(targetID)
			return
		}
		cs.multiSelectFocus = true
		next := append(append([]string(nil), selectedIDs...), targetID)
		a.saveMultiSelectCellValue(rowID, propCopy, next)
	}

	createOptionAndSelect := func() {
		q := strings.TrimSpace(cs.multiSelectQuery)
		if q == "" {
			return
		}
		for _, o := range opts {
			if strings.EqualFold(strings.TrimSpace(o.Label), q) {
				if !selectedSet[o.ID] {
					next := append(append([]string(nil), selectedIDs...), o.ID)
					a.saveMultiSelectCellValue(rowID, propCopy, next)
				}
				cs.multiSelectQuery = ""
				cs.multiSelectLastQuery = ""
				cs.multiSelectActiveIdx = 0
				cs.multiSelectFocus = true
				a.st.Invalidate()
				return
			}
		}
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		newOpt := collectionPropDraftOption{
			ID:    newOptionID(),
			Label: q,
			Color: collectionSemanticPalette[len(opts)%len(collectionSemanticPalette)],
		}
		updatedOpts := append(opts, newOpt)
		cfg := encodePropertyConfig(updatedOpts, parsePropertyRecordVisibility(propCopy.ConfigJSON), true)
		if _, err := ops.UpdateProperty(context.Background(), propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfg,
		}); err != nil {
			a.ToastError("Failed to add option", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		next := append(append([]string(nil), selectedIDs...), newOpt.ID)
		a.saveMultiSelectCellValue(rowID, propCopy, next)
		cs.multiSelectQuery = ""
		cs.multiSelectLastQuery = ""
		cs.multiSelectActiveIdx = 0
		cs.multiSelectFocus = true
	}

	queryTrim := strings.TrimSpace(cs.multiSelectQuery)
	queryLower := strings.ToLower(queryTrim)
	var filteredOpts []collectionPropDraftOption
	exactMatchExists := false
	for _, o := range opts {
		if strings.EqualFold(strings.TrimSpace(o.Label), queryTrim) {
			exactMatchExists = true
		}
		if queryLower == "" || strings.Contains(strings.ToLower(o.Label), queryLower) {
			filteredOpts = append(filteredOpts, o)
		}
	}

	showCreateRow := queryTrim != "" && !exactMatchExists
	totalItems := len(filteredOpts)
	if showCreateRow {
		totalItems++
	}
	if cs.multiSelectQuery != cs.multiSelectLastQuery {
		cs.multiSelectLastQuery = cs.multiSelectQuery
		cs.multiSelectActiveIdx = 0
		cs.multiSelectScrollToActive = true
	}
	if totalItems == 0 {
		cs.multiSelectActiveIdx = -1
	} else if cs.multiSelectActiveIdx < 0 {
		cs.multiSelectActiveIdx = 0
	} else if cs.multiSelectActiveIdx >= totalItems {
		cs.multiSelectActiveIdx = totalItems - 1
	}

	submitHighlightedOrCreate := func() {
		if cs.multiSelectActiveIdx >= 0 && cs.multiSelectActiveIdx < len(filteredOpts) {
			opt := filteredOpts[cs.multiSelectActiveIdx]
			toggleOption(opt.ID)
			if queryTrim != "" {
				cs.multiSelectQuery = ""
				cs.multiSelectLastQuery = ""
				cs.multiSelectActiveIdx = 0
			}
			cs.multiSelectFocus = true
			a.st.Invalidate()
			return
		}
		if showCreateRow && (cs.multiSelectActiveIdx == len(filteredOpts) || len(filteredOpts) == 0) {
			createOptionAndSelect()
		}
	}

	left, top, fitH, _ := placePopover(c, cs.multiSelectRect, design.AlignStart, 268, 290, 380)
	ui.Overlay(c, func() {
		design.NewPopover("col-multiselect-cell-pop").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(closeMultiSelectPop).
			Render(c, func(c *ui.Context) {
				navHandled := false
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Top area: currently selected pills with × remove button + search/create input
					if len(selectedIDs) > 0 {
						ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
							for _, sid := range selectedIDs {
								id := sid
								lbl, colName := resolveSelectOptionDisplay(opts, id)
								if lbl == "" {
									continue
								}
								bg, fg, dot := design.SemanticTagColors(colName)
								ui.Row(c).Key("ms-sel-pill-"+id).
									Padding(2, 4, 2, 8).
									Radius(design.RadiusPill).
									Background(bg).
									AlignItems(ui.Center).
									Gap(4).
									Shrink(0).
									Children(func() {
										ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
										ui.Text(c, lbl).Font(theme.UIFamily()).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
										rmBtn := ui.ButtonBase(c.Key("ms-rm-"+id)).
											Label("Remove option: "+lbl).
											Tooltip("Remove "+lbl).
											Size(16, 16).
											Radius(design.RadiusPill).
											Center().
											KeepFocus().
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												removeOption(id)
											})
										if rmBtn.Hovered() {
											rmBtn.Background(design.ColorWashActive())
										}
										rmBtn.Children(func() {
											design.Icon(c, "x", 10, fg)
										})
									})
							}
						})
					}

					var msSearchIn ui.Element
					msFieldEl := design.NewField("ms-search-in").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("ms-search-in:input"), &cs.multiSelectQuery).
								Label("Search or create option…").
								Grow(1).
								FillHeight().
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground()).
								Placeholder("Search or create option…").
								PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).
								SelectionColor(theme.Selection()).
								FocusRing(false)
							msSearchIn = in
							if cs.multiSelectQuery != "" {
								design.FieldClearButton(c, "ms-search-clear", "Clear", func() {
									cs.multiSelectQuery = ""
									cs.multiSelectActiveIdx = 0
									in.Focus()
								})
							}
							if cs.multiSelectFocus {
								in.Focus()
								cs.multiSelectFocus = false
							}
							in.HandleInput(func(ev ui.InputEvent) bool {
								if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
									delta := 1
									if ev.Mods&ui.Shift != 0 {
										delta = -1
									}
									if a.stepCollectionTableCellFromPopover(db.ID, rowID, propCopy.ID, delta) {
										return true
									}
								}
								return false
							})
							if totalItems > 0 && in.Shortcut(0, ui.KeyDown) {
								cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx + 1) % totalItems
								cs.multiSelectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if totalItems > 0 && in.Shortcut(0, ui.KeyUp) {
								cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx - 1 + totalItems) % totalItems
								cs.multiSelectScrollToActive = true
								navHandled = true
								a.st.Invalidate()
							}
							if in.Submitted() {
								navHandled = true
								submitHighlightedOrCreate()
							}
						})
					design.AttachFieldFocus(msFieldEl, msSearchIn)

					if !navHandled && totalItems > 0 {
						if c.Shortcut(0, ui.KeyDown) {
							cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx + 1) % totalItems
							cs.multiSelectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyUp) {
							cs.multiSelectActiveIdx = (cs.multiSelectActiveIdx - 1 + totalItems) % totalItems
							cs.multiSelectScrollToActive = true
							a.st.Invalidate()
						} else if c.Shortcut(0, ui.KeyEnter) {
							submitHighlightedOrCreate()
						}
					}

					design.Separator(c)

					// Scrollable filtered option list with keyboard highlight & scroll-into-view
					listScroll := ui.Scroll(c).Key("ms-opt-scroll").FillWidth().MaxHeight(max(120, fitH-110))
					design.ApplyScrollbar(listScroll, 4)
					listScroll.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							if len(filteredOpts) == 0 && queryTrim == "" {
								design.MutedLabel(c, "Type an option name and press Enter to create.")
							}
							for idx, o := range filteredOpts {
								opt := o
								active := selectedSet[opt.ID]
								highlighted := idx == cs.multiSelectActiveIdx
								rowWrap := ui.Row(c).Key("ms-opt-row-"+opt.ID).
									FillWidth().Height(28).Padding(0, 4, 0, 6).Gap(4).
									Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									AlignItems(ui.Center)
								rowHovered := rowWrap.Hovered()
								if highlighted {
									rowWrap.Background(design.ColorBrandAccentSoft())
									if cs.multiSelectScrollToActive {
										rowWrap.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.multiSelectScrollToActive = false
									}
								} else if rowHovered || active {
									rowWrap.Background(design.ColorWashHover())
								}
								rowWrap.Children(func() {
									rowBtn := ui.ButtonBase(c.Key("ms-opt-" + opt.ID)).
										Label("Toggle option: " + opt.Label).
										Grow(1).Shrink(1).MinWidth(0).Height(26).
										Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
										KeepFocus().
										FocusRing(false).Cursor(ui.CursorPointer).
										OnClick(func() {
											toggleOption(opt.ID)
										})
									rowBtn.Children(func() {
										renderSemanticPill(c, opt.Label, opt.Color)
										if active {
											design.Icon(c, "check", 13, design.ColorBrandAccent())
										}
									})
									delBtn := ui.ButtonBase(c.Key("ms-opt-del-"+opt.ID)).
										Label("Delete option: "+opt.Label).
										Tooltip("Delete option from all records").
										Size(20, 20).Radius(5).Center().
										KeepFocus().FocusRing(false).Cursor(ui.CursorPointer).Shrink(0).
										OnClick(func() {
											a.deleteCollectionOptionWithUndo(propCopy, opts, opt, rowID, selectedIDs, "")
										})
									delCol := design.Alpha(design.ColorMutedForeground(), 0.0)
									if delBtn.Hovered() {
										delBtn.Background(design.ColorDestructiveSoft())
										delCol = design.ColorDestructive()
									} else if rowHovered || highlighted {
										delCol = design.ColorMutedForeground()
									}
									delBtn.Children(func() {
										design.Icon(c, "trash-2", 11, delCol)
									})
								})
							}

							if showCreateRow {
								createIdx := len(filteredOpts)
								createHighlighted := cs.multiSelectActiveIdx == createIdx
								createBtn := ui.ButtonBase(c.Key("ms-create-opt")).
									Label("Create option: "+queryTrim).
									FillWidth().Height(28).Padding(0, 6).Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
									Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
									KeepFocus().
									FocusRing(false).Cursor(ui.CursorPointer).
									OnClick(createOptionAndSelect)
								if createHighlighted {
									createBtn.Background(design.ColorBrandAccentSoft())
									if cs.multiSelectScrollToActive {
										createBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
										cs.multiSelectScrollToActive = false
									}
								} else if createBtn.Hovered() {
									createBtn.Background(design.ColorWashHover())
								}
								createBtn.Children(func() {
									design.Icon(c, "plus", 12.5, design.ColorBrandAccent())
									ui.Text(c, fmt.Sprintf("Create %q", queryTrim)).
										Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
								})
							}
						})
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

func (a *App) saveMultiSelectCellValue(noteID string, prop model.PropertyDefinition, ids []string) {
	if tplID, isTpl := parseTemplateEditRowKey(noteID); isTpl {
		a.saveTemplateMultiSelectValue(tplID, prop, ids)
		return
	}
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || prop.ID == "" {
		return
	}
	vj := encodeMultiSelectJSON(ids)
	pv, err := ops.SetNotePropertyValue(context.Background(), noteID, prop.ID, noteops.SetPropertyValueInput{
		ValueType: "multi_select",
		ValueJSON: &vj,
	})
	postSeq := a.currentBrokerSeq()
	if err != nil {
		a.ToastError("Failed to save property", err.Error())
		return
	}
	if pv != nil {
		a.st.PatchNotePropertyValuesSeq([]model.NotePropertyValue{*pv}, postSeq)
	} else {
		_ = a.st.Refresh(context.Background())
	}
}

func (a *App) saveCollectionCellValue(noteID string, prop model.PropertyDefinition, rawVal string, boolVal bool) {
	if tplID, isTpl := parseTemplateEditRowKey(noteID); isTpl {
		a.saveTemplatePropertyValue(tplID, prop, rawVal, boolVal)
		return
	}
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || prop.ID == "" {
		return
	}
	vj, vErr := validateAndEncodeCellValueJSON(prop.Type, rawVal, boolVal)
	if vErr != nil {
		a.ToastError("Invalid number", vErr.Error())
		return
	}
	pv, err := ops.SetNotePropertyValue(context.Background(), noteID, prop.ID, noteops.SetPropertyValueInput{
		ValueType: prop.Type,
		ValueJSON: &vj,
	})
	postSeq := a.currentBrokerSeq()
	if err != nil {
		a.ToastError("Failed to save property", err.Error())
		return
	}
	if pv != nil {
		a.st.PatchNotePropertyValuesSeq([]model.NotePropertyValue{*pv}, postSeq)
	} else {
		_ = a.st.Refresh(context.Background())
	}
}

func (a *App) toggleCollectionSystemProp(db model.Database, key string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	sp := db.ParseSystemProps()
	switch key {
	case "content":
		sp.Content = !sp.Content
	case "edited":
		sp.Edited = !sp.Edited
	case "created":
		sp.Created = !sp.Created
	}
	encoded := model.EncodeCollectionSystemProps(sp)
	if _, err := ops.UpdateDatabaseByID(context.Background(), db.ID, noteops.UpdateDatabaseInput{
		SystemPropsJSON: &encoded,
	}); err != nil {
		a.ToastError("Failed to update system property", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

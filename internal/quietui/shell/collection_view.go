package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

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

// --- Multi-Collection Pure-Value UI State (Zero Cross-Frame ui.Element References) ---

type collectionPropDraftOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
}

type collectionViewState struct {
	activeDBID    string
	activeViewID  string
	selectedRows  map[string]bool
	hiddenPropIDs map[string]bool

	// Generic property filter (consumed by #14 + #15; active filter is inherited by "+ 新建")
	filterPropID string
	filterValue  string
	filterOpen   bool
	filterRect   ui.Rect
	filterStep   int // 0 = pick property, 1 = pick value

	// Properties visibility popover
	propsMenuOpen bool
	propsMenuRect ui.Rect

	// Visual New / Edit Property modal/popover
	propEditorOpen   bool
	propEditorDBID   string
	propEditorPropID string // empty when creating a new property
	propEditorName   string
	propEditorType   string // text | select | number | date | checkbox | url
	propEditorOpts   []collectionPropDraftOption
	propEditorNewOpt string
	propEditorFocus  bool

	// Inline Table cell editing
	editingRowID   string
	editingPropID  string // "__title__" for Title, or property ID
	editingText    string
	editingFocus   bool
	selectCellRow  string
	selectCellProp string
	selectCellRect ui.Rect
	selectNewOpt   string

	// Side-Peek Drawer (mounts the exact same editor.BlockEditor as standalone Documents)
	peekNoteID      string
	peekTitle       string
	peekFocusTitle  bool
	peekContentJSON json.RawMessage
	peekLoadedID    string

	// Schema-agnostic Floating Batch Bar -> 2-step "Edit property" popover
	batchEditOpen   bool
	batchEditPropID string // empty = Step 1 (pick property), non-empty = Step 2 (pick/enter value)
	batchEditValue  string
	batchEditRect   ui.Rect

	// Create Collection Modal
	createOpen     bool
	createName     string
	createFolderID *string
	createTemplate string // blank | tasks | reading | tracker
	createContent  bool
	createFocus    bool

	// Add View popover (#15 hook)
	addViewOpen bool
	addViewRect ui.Rect

	// Board groupBy override per view (#15 hook)
	groupByMenuOpen bool
	groupByMenuRect ui.Rect
}

var (
	colStatesMu sync.Mutex
	colStates   = make(map[*App]*collectionViewState)
)

func (a *App) colState() *collectionViewState {
	colStatesMu.Lock()
	defer colStatesMu.Unlock()
	st, ok := colStates[a]
	if !ok {
		st = &collectionViewState{
			selectedRows:   make(map[string]bool),
			hiddenPropIDs:  make(map[string]bool),
			createTemplate: "tasks",
			createContent:  true,
		}
		colStates[a] = st
	}
	return st
}

// --- Collection Semantic Tag Colors & Property Type Metadata ---

var collectionSemanticPalette = []string{"blue", "green", "amber", "purple", "rose", "slate"}

func nextSemanticColor(cur string) string {
	for i, name := range collectionSemanticPalette {
		if name == cur {
			return collectionSemanticPalette[(i+1)%len(collectionSemanticPalette)]
		}
	}
	return collectionSemanticPalette[0]
}

type propTypeMeta struct {
	Key   string
	Label string
	Icon  string
}

var collectionPropTypes = []propTypeMeta{
	{Key: "text", Label: "文本", Icon: "type"},
	{Key: "select", Label: "单选", Icon: "tag"},
	{Key: "number", Label: "数字", Icon: "hash"},
	{Key: "date", Label: "日期", Icon: "calendar"},
	{Key: "checkbox", Label: "复选框", Icon: "square-check"},
	{Key: "url", Label: "链接", Icon: "link"},
}

func propTypeIcon(t string) string {
	for _, m := range collectionPropTypes {
		if m.Key == t {
			return m.Icon
		}
	}
	return "type"
}

func propTypeLabel(t string) string {
	for _, m := range collectionPropTypes {
		if m.Key == t {
			return m.Label
		}
	}
	return "文本"
}

func parsePropertyOptionsOrdered(cfgJSON string) []collectionPropDraftOption {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return nil
	}
	// First try array format: {"options": [{"id":...,"label":...,"color":...}]}
	var arrForm struct {
		Options []collectionPropDraftOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &arrForm); err == nil && len(arrForm.Options) > 0 {
		for i := range arrForm.Options {
			if arrForm.Options[i].Color == "" {
				arrForm.Options[i].Color = collectionSemanticPalette[i%len(collectionSemanticPalette)]
			}
			if arrForm.Options[i].ID == "" {
				arrForm.Options[i].ID = "opt_" + strconv.Itoa(i+1)
			}
		}
		return arrForm.Options
	}
	// Fallback map format: {"options": {"id": {"id":...,"label":...,"color":...}}}
	var mapForm struct {
		Options map[string]collectionPropDraftOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &mapForm); err == nil && len(mapForm.Options) > 0 {
		out := make([]collectionPropDraftOption, 0, len(mapForm.Options))
		for k, opt := range mapForm.Options {
			if opt.ID == "" {
				opt.ID = k
			}
			if opt.Label == "" {
				opt.Label = k
			}
			if opt.Color == "" {
				opt.Color = "slate"
			}
			out = append(out, opt)
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Label < out[j].Label })
		return out
	}
	return nil
}

func encodePropertyOptionsConfig(opts []collectionPropDraftOption) json.RawMessage {
	if opts == nil {
		opts = []collectionPropDraftOption{}
	}
	b, err := json.Marshal(map[string]any{"options": opts})
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
}

func decodeCellRawValue(propType, valueJSON string) (textVal string, boolVal bool) {
	raw := strings.TrimSpace(valueJSON)
	if raw == "" || raw == "null" {
		return "", false
	}
	switch propType {
	case "checkbox":
		var b bool
		if json.Unmarshal([]byte(raw), &b) == nil {
			return "", b
		}
		return "", raw == "true" || raw == "1"
	case "number":
		var f float64
		if json.Unmarshal([]byte(raw), &f) == nil {
			return strconv.FormatFloat(f, 'f', -1, 64), false
		}
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	default:
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	}
}

func encodeCellValueJSON(propType, rawInput string, boolVal bool) string {
	switch propType {
	case "checkbox":
		if boolVal {
			return "true"
		}
		return "false"
	case "number":
		trimmed := strings.TrimSpace(rawInput)
		if trimmed == "" {
			return "null"
		}
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
		b, _ := json.Marshal(trimmed)
		return string(b)
	default:
		b, _ := json.Marshal(strings.TrimSpace(rawInput))
		return string(b)
	}
}

// --- Public App Collection Actions ---

func (a *App) openCreateCollectionModal(folderID *string) {
	cs := a.colState()
	cs.createOpen = true
	cs.createName = ""
	if folderID != nil && strings.TrimSpace(*folderID) != "" {
		id := strings.TrimSpace(*folderID)
		cs.createFolderID = &id
	} else {
		cs.createFolderID = nil
	}
	cs.createTemplate = "tasks"
	cs.createContent = true
	cs.createFocus = true
	a.st.Invalidate()
}

// RenameCollection renames a Collection by ID.
func (a *App) RenameCollection(dbID, newName string) {
	ops := a.st.NoteOps()
	name := strings.TrimSpace(newName)
	if ops == nil || strings.TrimSpace(dbID) == "" || name == "" {
		return
	}
	if _, err := ops.UpdateDatabaseByID(context.Background(), dbID, noteops.UpdateDatabaseInput{Name: &name}); err != nil {
		a.ToastError("重命名集合失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

// DeleteCollection soft-deletes a Collection by ID and navigates Home if currently viewing it.
func (a *App) DeleteCollection(dbID string) {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(dbID) == "" {
		return
	}
	if _, err := ops.DeleteDatabaseByID(context.Background(), dbID, false); err != nil {
		a.ToastError("删除集合失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
	if cur := a.CurrentTarget(); cur.Kind == state.NavDatabase && cur.ID == dbID {
		a.OpenHome()
	}
	a.ToastSuccess("已删除集合")
}

func (a *App) closeCollectionPopovers() bool {
	cs := a.colState()
	closed := false
	if cs.propsMenuOpen {
		cs.propsMenuOpen = false
		closed = true
	}
	if cs.propEditorOpen {
		cs.propEditorOpen = false
		closed = true
	}
	if cs.selectCellRow != "" {
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectNewOpt = ""
		closed = true
	}
	if cs.batchEditOpen {
		cs.batchEditOpen = false
		cs.batchEditPropID = ""
		closed = true
	}
	if cs.filterOpen {
		cs.filterOpen = false
		cs.filterStep = 0
		closed = true
	}
	if cs.addViewOpen {
		cs.addViewOpen = false
		closed = true
	}
	if cs.groupByMenuOpen {
		cs.groupByMenuOpen = false
		closed = true
	}
	return closed
}

func (a *App) closeCollectionDialogsOrPeek() bool {
	cs := a.colState()
	if cs.createOpen {
		cs.createOpen = false
		return true
	}
	if cs.peekNoteID != "" {
		a.flushPeekNote()
		cs.peekNoteID = ""
		cs.peekLoadedID = ""
		return true
	}
	return false
}

// --- Data Query Helpers for Active Collection ---

func collectionPropsForDB(snap state.WorkspaceSnapshot, dbID string) []model.PropertyDefinition {
	var out []model.PropertyDefinition
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID {
			continue
		}
		if p.DatabaseID != nil && *p.DatabaseID == dbID {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func collectionViewsForDB(snap state.WorkspaceSnapshot, dbID string) []model.View {
	var out []model.View
	for _, v := range snap.Views {
		if v.DeletedAt != nil {
			continue
		}
		if v.DatabaseID != nil && *v.DatabaseID == dbID {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func collectionRowsForDB(snap state.WorkspaceSnapshot, dbID string) []noteops.NoteSummary {
	var out []noteops.NoteSummary
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		if n.DatabaseID != nil && *n.DatabaseID == dbID {
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out
}

func buildPropValueMap(snap state.WorkspaceSnapshot) map[string]map[string]model.NotePropertyValue {
	res := make(map[string]map[string]model.NotePropertyValue)
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil {
			continue
		}
		m, ok := res[pv.NoteID]
		if !ok {
			m = make(map[string]model.NotePropertyValue)
			res[pv.NoteID] = m
		}
		m[pv.PropertyID] = pv
	}
	return res
}

func filterCollectionRows(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	filterPropID, filterVal string,
) []noteops.NoteSummary {
	if filterPropID == "" || filterVal == "" {
		return rows
	}
	var prop *model.PropertyDefinition
	for i := range props {
		if props[i].ID == filterPropID {
			prop = &props[i]
			break
		}
	}
	if prop == nil {
		return rows
	}
	var out []noteops.NoteSummary
	for _, r := range rows {
		pv := valMap[r.ID][filterPropID]
		txt, b := decodeCellRawValue(prop.Type, pv.ValueJSON)
		switch prop.Type {
		case "checkbox":
			if (filterVal == "true" && b) || (filterVal == "false" && !b) {
				out = append(out, r)
			}
		default:
			if txt == filterVal {
				out = append(out, r)
			}
		}
	}
	return out
}

// --- Create Collection Modal ---

func (a *App) renderCreateCollectionDialog(c *ui.Context, snap state.WorkspaceSnapshot) {
	cs := a.colState()
	if !cs.createOpen {
		return
	}
	closeDlg := func() {
		cs.createOpen = false
	}
	submit := func() {
		ops := a.st.NoteOps()
		if ops == nil {
			closeDlg()
			return
		}
		name := strings.TrimSpace(cs.createName)
		if name == "" {
			name = "未命名集合"
		}
		contentOn := cs.createContent
		created, err := ops.CreateDatabase(context.Background(), noteops.CreateDatabaseInput{
			Name:           name,
			FolderID:       cs.createFolderID,
			Template:       cs.createTemplate,
			ContentEnabled: &contentOn,
		})
		closeDlg()
		if err != nil {
			a.ToastError("创建集合失败", err.Error())
			return
		}
		_ = a.st.Refresh(context.Background())
		if created != nil {
			a.OpenCollection(created.ID)
		}
		a.ToastSuccess("已创建集合", name)
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "create-col-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("create-col-dialog").
				Width(480).
				Title("新建集合").
				Description("创建独立的结构化集合，可选附带与文档一致的块编辑器正文。").
				Closable(closeDlg).
				OnEscape(closeDlg).
				OnEnter(submit).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						design.OutlineButton("cc-cancel").
							Size(design.ButtonSm).
							Label("取消").
							OnClick(closeDlg).
							Render(c)
						design.PrimaryButton("cc-submit").
							Size(design.ButtonSm).
							Label("创建集合").
							OnClick(submit).
							Render(c)
					})
				}).
				Render(c, func(c *ui.Context) {
					ui.Column(c).FillWidth().Gap(14).Children(func() {
						// 1. Name
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.Label(c, "集合名称")
							fieldEl := design.TextField(c, "cc-name-field", &cs.createName, "例如：产品路线图、阅读清单、研发台账…",
								design.WithLeadingIcon("database"),
								design.WithOnSubmit(func(string) { submit() }),
							)
							if cs.createFocus {
								fieldEl.Focus()
								cs.createFocus = false
							}
						})

						// 2. Location (Workspace root or any Folder)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.Label(c, "所属位置")
							ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
								isRoot := cs.createFolderID == nil || strings.TrimSpace(*cs.createFolderID) == ""
								design.OutlineButton("cc-loc-root").
									Size(design.ButtonXs).
									Icon("home").
									Label("工作区根目录").
									Selected(isRoot).
									OnClick(func() { cs.createFolderID = nil }).
									Render(c)
								for _, f := range snap.Folders {
									if f.DeletedAt != nil {
										continue
									}
									fid := f.ID
									sel := cs.createFolderID != nil && *cs.createFolderID == fid
									design.OutlineButton("cc-loc-"+fid).
										Size(design.ButtonXs).
										Icon("folder").
										Label(truncateRunes(f.Name, 16)).
										Selected(sel).
										OnClick(func() {
											id := fid
											cs.createFolderID = &id
										}).
										Render(c)
								}
							})
						})

						// 3. Starting schema template
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.Label(c, "起始模板")
							templates := []struct {
								Key  string
								Name string
								Desc string
							}{
								{"blank", "空白", "仅含标题"},
								{"tasks", "任务", "状态·优先级·截止日"},
								{"reading", "阅读", "状态·类型·评分·链接"},
								{"tracker", "台账", "分类·负责人·数值·日期"},
							}
							ui.Row(c).FillWidth().Gap(6).Children(func() {
								for _, tpl := range templates {
									t := tpl
									active := cs.createTemplate == t.Key
									btn := ui.ButtonBase(c.Key("cc-tpl-" + t.Key)).
										Label("模板-" + t.Name).
										Grow(1).Shrink(1).Basis(0).
										Padding(8, 8).
										Radius(design.SurfaceRadiusControl()).
										Column().Gap(2).AlignItems(ui.Start).
										FocusRing(false).
										Cursor(ui.CursorPointer).
										OnClick(func() { cs.createTemplate = t.Key })
									if active {
										btn.Background(design.ColorWashActive()).Border(1.5, design.ColorBrandAccent())
									} else {
										btn.Background(design.ColorSurfaceSubtle()).Border(1, design.ColorBorder())
									}
									btn.Children(func() {
										ui.Text(c, t.Name).Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground()).SingleLine()
										ui.Text(c, t.Desc).Font(theme.UIFamily()).FontSize(10.5).TextColor(design.ColorMutedForeground()).SingleLine()
									})
								}
							})
						})

						// 4. Include note body (Content) toggle
						ui.Row(c).FillWidth().
							Padding(10, 12).
							Radius(design.SurfaceRadiusControl()).
							Background(design.ColorSurfaceSubtle()).
							Border(1, design.ColorBorder()).
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Gap(12).
							Children(func() {
								ui.Column(c).Grow(1).Shrink(1).Gap(2).Children(func() {
									ui.Text(c, "包含正文文档 (Content)").Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
									ui.Text(c, "开启后每条记录拥有完整的块编辑器正文；关闭后作为纯结构化表格台账。").Font(theme.UIFamily()).FontSize(11).TextColor(design.ColorMutedForeground())
								})
								design.Switch(c, "cc-content-switch", cs.createContent,
									design.WithSwitchOnClick(func() { cs.createContent = !cs.createContent }),
								).Label("包含正文文档")
							})
					})
				})
		})
	})
}

// --- Main Collection View (RouteCollection) ---

func (a *App) renderCollectionView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	dbID string,
) {
	db, found := a.st.FindDatabase(dbID)
	if !found {
		ui.Column(c).Fill().Center().Gap(10).Background(design.ColorSurfaceCanvas()).Children(func() {
			design.Icon(c, "database", 28, design.ColorMutedForeground())
			ui.Text(c, "未找到该集合").Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(500).TextColor(design.ColorForeground())
			design.OutlineButton("col-missing-home").Size(design.ButtonSm).Label("返回主页").OnClick(func() { a.OpenHome() }).Render(c)
		})
		return
	}

	cs := a.colState()
	if cs.activeDBID != db.ID {
		cs.activeDBID = db.ID
		cs.activeViewID = ""
		clear(cs.selectedRows)
		cs.filterPropID = ""
		cs.filterValue = ""
		cs.peekNoteID = ""
		cs.peekLoadedID = ""
		a.closeCollectionPopovers()
	}

	sysProps := db.ParseSystemProps()
	props := collectionPropsForDB(snap, db.ID)
	views := collectionViewsForDB(snap, db.ID)
	allRows := collectionRowsForDB(snap, db.ID)
	valMap := buildPropValueMap(snap)

	// Resolve active view (always has at least 1 default Table view).
	var activeView model.View
	if len(views) > 0 {
		activeView = views[0]
		for _, v := range views {
			if v.ID == cs.activeViewID {
				activeView = v
				break
			}
		}
		cs.activeViewID = activeView.ID
	} else {
		activeView = model.View{ID: "default-table", Name: "表格", ViewType: "table"}
	}

	rows := filterCollectionRows(allRows, props, valMap, cs.filterPropID, cs.filterValue)

	// Prune stale selections.
	if len(cs.selectedRows) > 0 {
		present := make(map[string]struct{}, len(allRows))
		for _, r := range allRows {
			present[r.ID] = struct{}{}
		}
		for id := range cs.selectedRows {
			if _, ok := present[id]; !ok {
				delete(cs.selectedRows, id)
			}
		}
	}

	// Visible custom properties for current Collection.
	var visibleProps []model.PropertyDefinition
	for _, p := range props {
		if !cs.hiddenPropIDs[p.ID] {
			visibleProps = append(visibleProps, p)
		}
	}

	ui.Box(c).Key("quiet-collection-root-" + db.ID).Fill().Background(design.ColorSurfaceCanvas()).Children(func() {
		ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
			// Left primary Collection surface
			mainCol := ui.Column(c).Grow(1).Shrink(1).MinWidth(0).FillHeight()
			mainCol.Children(func() {
				// 1. Collection Header + View Tabs + Toolbar (Single canonical "+ 新建" button!)
				a.renderCollectionHeaderAndToolbar(c, snap, db, views, activeView, props, len(allRows))

				// 2. Active Filter Chip (when filtering)
				if cs.filterPropID != "" && cs.filterValue != "" {
					a.renderCollectionActiveFilterChip(c, props)
				}

				// 3. Body (Empty State or Active View)
				sc := ui.Scroll(c).Key("col-scroll-" + db.ID).Grow(1).Shrink(1).MinHeight(0).FillWidth()
				design.ApplyScrollbar(sc, 0)
				sc.Children(func() {
					bottomPad := float32(48)
					if len(cs.selectedRows) > 0 {
						bottomPad = 92
					}
					ui.Column(c).FillWidth().Padding(8, 28, bottomPad, 28).Children(func() {
						if len(allRows) == 0 {
							a.renderCollectionEmptyState(c, db, props)
							return
						}
						switch activeView.ViewType {
						case "board":
							a.renderCollectionBoardPlaceholderOrView(c, snap, db, activeView, props, visibleProps, rows, valMap)
						case "gallery":
							a.renderCollectionGalleryPlaceholderOrView(c, snap, db, sysProps, props, visibleProps, rows, valMap)
						default:
							a.renderCollectionTable(c, snap, db, sysProps, props, visibleProps, rows, valMap)
						}
					})
				})
			})

			// Right Notion-Style Side-Peek Drawer (mounts live editor.BlockEditor identical to standalone Documents!)
			if cs.peekNoteID != "" {
				a.renderCollectionSidePeek(c, snap, prefs, db, sysProps, props, valMap)
			}
		})

		// Schema-agnostic Floating Batch Bar (bottom centered)
		if len(cs.selectedRows) > 0 {
			a.renderCollectionBatchBar(c, db, props)
		}
	})

	// Floating Popovers & Modals for Collection
	a.renderCollectionPropsPopover(c, db, sysProps, props)
	a.renderCollectionFilterPopover(c, props)
	a.renderPropertyEditorDialog(c, db)
	a.renderSelectCellPopover(c, db, props, valMap)
	a.renderBatchEditPropertyPopover(c, db, props)
}

func (a *App) renderCollectionHeaderAndToolbar(
	c *ui.Context,
	_ state.WorkspaceSnapshot,
	db model.Database,
	views []model.View,
	activeView model.View,
	props []model.PropertyDefinition,
	totalCount int,
) {
	cs := a.colState()
	title := strings.TrimSpace(db.Name)
	if title == "" {
		title = "未命名集合"
	}

	ui.Column(c).FillWidth().Padding(14, 28, 8, 28).Gap(10).Shrink(0).Children(func() {
		// Title row
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			design.Icon(c, "database", 20, design.ColorBrandAccent())
			ui.Text(c, title).
				Font(theme.UIFamily()).
				FontSize(22).
				FontWeight(700).
				TextColor(design.ColorForeground()).
				SingleLine()
			design.NewBadge(fmt.Sprintf("%d 条记录", totalCount)).Render(c)
		})

		// View tabs (left) + Icon tools & Single "+ 新建" button (right)
		ui.Row(c).
			FillWidth().
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorBorder()).
			Padding(0, 0, 6, 0).
			Children(func() {
				// View tabs
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					if len(views) == 0 {
						views = []model.View{activeView}
					}
					for _, v := range views {
						vw := v
						active := vw.ID == activeView.ID
						icon := "table"
						switch vw.ViewType {
						case "board":
							icon = "layout-dashboard"
						case "gallery":
							icon = "layout-grid"
						}
						btn := design.GhostButton("col-vtab-" + vw.ID).
							Size(design.ButtonXs).
							Icon(icon).
							Label(vw.Name).
							Selected(active).
							OnClick(func() {
								cs.activeViewID = vw.ID
								a.st.Invalidate()
							}).
							Render(c)
						_ = btn
					}
				})

				// Right toolbar: Filter icon, Properties icon, and SINGLE canonical "+ 新建" button
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					var filterBtn ui.Element
					filterBtn = design.GhostButton("col-filter-btn").
						Size(design.ButtonSm).
						Icon("list-filter").
						Selected(cs.filterOpen || cs.filterPropID != "").
						Tooltip("按属性筛选").
						OnClick(func() {
							was := cs.filterOpen
							a.closeCollectionPopovers()
							if !was {
								cs.filterOpen = true
								cs.filterStep = 0
								cs.filterRect = filterBtn.Bounds()
							}
						}).
						Render(c).
						Label("筛选")

					var propsBtn ui.Element
					propsBtn = design.GhostButton("col-props-btn").
						Size(design.ButtonSm).
						Icon("sliders-horizontal").
						Selected(cs.propsMenuOpen).
						Tooltip("属性与字段设置").
						OnClick(func() {
							was := cs.propsMenuOpen
							a.closeCollectionPopovers()
							if !was {
								cs.propsMenuOpen = true
								cs.propsMenuRect = propsBtn.Bounds()
							}
						}).
						Render(c).
						Label("属性设置")

					design.PrimaryButton("col-new-record-btn").
						Size(design.ButtonSm).
						Icon("plus").
						Label("新建").
						OnClick(func() {
							a.createCollectionRecordAndPeek(db.ID, props, cs.filterPropID, cs.filterValue)
						}).
						Render(c).
						Label("新建记录")
				})
			})
	})
}

func (a *App) renderCollectionActiveFilterChip(c *ui.Context, props []model.PropertyDefinition) {
	cs := a.colState()
	propName := "属性"
	valLabel := cs.filterValue
	for _, p := range props {
		if p.ID == cs.filterPropID {
			propName = p.Name
			if p.Type == "select" {
				for _, opt := range parsePropertyOptionsOrdered(p.ConfigJSON) {
					if opt.ID == cs.filterValue || opt.Label == cs.filterValue {
						valLabel = opt.Label
						break
					}
				}
			} else if p.Type == "checkbox" {
				if cs.filterValue == "true" {
					valLabel = "已勾选"
				} else {
					valLabel = "未勾选"
				}
			}
			break
		}
	}
	ui.Row(c).FillWidth().Padding(0, 28, 4, 28).Children(func() {
		chip := ui.Row(c).
			Padding(3, 8, 3, 10).
			Gap(6).
			Radius(design.RadiusPill).
			Background(design.ColorWashActive()).
			Border(1, design.Alpha(design.ColorBrandAccent(), 0.35)).
			AlignItems(ui.Center)
		chip.Children(func() {
			design.Icon(c, "list-filter", 12, design.ColorBrandAccent())
			ui.Text(c, fmt.Sprintf("%s: %s", propName, valLabel)).
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				FontWeight(500).
				TextColor(design.ColorBrandAccent()).
				SingleLine()
			design.GhostButton("col-clear-filter").
				Size(design.ButtonXs).
				Width(18).Height(18).PaddingX(0).
				Icon("x").
				Tooltip("清除筛选").
				OnClick(func() {
					cs.filterPropID = ""
					cs.filterValue = ""
					a.st.Invalidate()
				}).
				Render(c).
				Label("清除集合筛选")
		})
	})
}

func (a *App) renderCollectionEmptyState(c *ui.Context, db model.Database, props []model.PropertyDefinition) {
	cs := a.colState()
	ui.Column(c).FillWidth().Padding(48, 24).Center().Gap(10).Children(func() {
		design.Icon(c, "database", 28, design.ColorMutedForeground())
		ui.Text(c, "此集合还没有记录").Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).TextColor(design.ColorForeground())
		design.MutedLabel(c, "点击上方或下方按钮添加第一条记录，随时按需扩展属性字段。")
		design.PrimaryButton("col-empty-new").
			Size(design.ButtonSm).
			Icon("plus").
			Label("新建第一条记录").
			OnClick(func() {
				a.createCollectionRecordAndPeek(db.ID, props, cs.filterPropID, cs.filterValue)
			}).
			Render(c)
	})
}

// --- Table View with Full Inline Editing (Zero duplicate "+ New item" bottom row!) ---

func (a *App) renderCollectionTable(
	c *ui.Context,
	_ state.WorkspaceSnapshot,
	db model.Database,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	cs := a.colState()
	allSelected := len(rows) > 0
	for _, r := range rows {
		if !cs.selectedRows[r.ID] {
			allSelected = false
			break
		}
	}

	tableBox := ui.Column(c).Key("col-table-"+db.ID).
		FillWidth().
		Radius(design.SurfaceRadiusCard()).
		Border(1, design.ColorBorder()).
		Background(design.ColorCard()).
		Clip()

	tableBox.Children(func() {
		// Header Row
		ui.Row(c).Key("col-table-hdr").
			FillWidth().
			Height(36).
			Background(design.ColorSurfaceSubtle()).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorBorder()).
			AlignItems(ui.Center).
			Children(func() {
				// Select All Checkbox
				ui.Row(c).Width(36).FillHeight().Center().Shrink(0).Children(func() {
					design.Checkbox(c, allSelected,
						design.WithCheckboxID("col-select-all"),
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

				// Title Column Header (Locked System Property)
				ui.Row(c).MinWidth(220).Grow(2).Shrink(1).Basis(0).FillHeight().Padding(0, 10).Gap(6).AlignItems(ui.Center).
					BorderWidth(0, 1, 0, 0).BorderColor(design.ColorBorder()).
					Children(func() {
						design.Icon(c, "file-text", 13, design.ColorMutedForeground())
						ui.Text(c, "标题").Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorMutedForeground()).SingleLine()
					})

				// Custom Property Column Headers (click to open Edit Property panel!)
				for _, p := range visibleProps {
					prop := p
					hdr := ui.ButtonBase(c.Key("col-hdr-"+prop.ID)).
						Label("编辑属性-" + prop.Name).
						MinWidth(120).Grow(1).Shrink(1).Basis(0).FillHeight().
						Padding(0, 10).
						Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
						BorderWidth(0, 1, 0, 0).BorderColor(design.ColorBorder()).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						OnClick(func() {
							a.openEditPropertyDialog(db.ID, prop)
						})
					if hdr.Hovered() {
						hdr.Background(design.ColorWashHover())
					}
					hdr.Children(func() {
						design.Icon(c, propTypeIcon(prop.Type), 13, design.ColorMutedForeground())
						ui.Text(c, prop.Name).Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
					})
				}

				if sysProps.Edited {
					ui.Row(c).Width(104).FillHeight().Padding(0, 10).Gap(5).AlignItems(ui.Center).Shrink(0).
						BorderWidth(0, 1, 0, 0).BorderColor(design.ColorBorder()).
						Children(func() {
							design.Icon(c, "clock", 12, design.ColorMutedForeground())
							ui.Text(c, "最近编辑").Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).TextColor(design.ColorMutedForeground()).SingleLine()
						})
				}
				if sysProps.Created {
					ui.Row(c).Width(104).FillHeight().Padding(0, 10).Gap(5).AlignItems(ui.Center).Shrink(0).
						BorderWidth(0, 1, 0, 0).BorderColor(design.ColorBorder()).
						Children(func() {
							design.Icon(c, "calendar", 12, design.ColorMutedForeground())
							ui.Text(c, "创建时间").Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).TextColor(design.ColorMutedForeground()).SingleLine()
						})
				}

				// Rightmost "+" Column Header -> Visual New Property Panel
				ui.Row(c).Width(36).FillHeight().Center().Shrink(0).Children(func() {
					design.GhostButton("col-hdr-add-prop").
						Size(design.ButtonXs).
						Icon("plus").
						Tooltip("新建属性").
						OnClick(func() {
							a.openNewPropertyDialog(db.ID)
						}).
						Render(c).
						Label("新建属性")
				})
			})

		// Data Rows
		if len(rows) == 0 {
			ui.Row(c).FillWidth().Padding(24, 16).Justify(ui.Center).Children(func() {
				design.MutedLabel(c, "当前筛选条件下没有匹配的记录。")
			})
			return
		}

		for idx, r := range rows {
			row := r
			isSel := cs.selectedRows[row.ID]
			isPeek := cs.peekNoteID == row.ID
			tr := ui.Row(c).Key("col-row-"+row.ID).
				FillWidth().
				Height(40).
				AlignItems(ui.Center)
			if idx < len(rows)-1 {
				tr.BorderWidth(0, 0, 1, 0).BorderColor(design.ColorBorder())
			}
			hovered := tr.Hovered()
			if isSel {
				tr.Background(design.ColorWashActive())
			} else if isPeek {
				tr.Background(design.Alpha(design.ColorBrandAccent(), 0.06))
			} else if hovered {
				tr.Background(design.ColorWashHover())
			}

			tr.Children(func() {
				// 1. Row Selection Checkbox (ONLY selects row for Batch Bar, never modifies business fields!)
				ui.Row(c).Width(36).FillHeight().Center().Shrink(0).Children(func() {
					design.Checkbox(c, isSel,
						design.WithCheckboxID("col-sel-"+row.ID),
						design.WithCheckboxOnClick(func() {
							if cs.selectedRows[row.ID] {
								delete(cs.selectedRows, row.ID)
							} else {
								cs.selectedRows[row.ID] = true
							}
							a.st.Invalidate()
						}),
					)
				})

				// 2. Title Cell (inline rename on click + right-side hover Open Side-Peek button)
				titleCell := ui.Row(c).Key("col-title-cell-"+row.ID).
					MinWidth(220).Grow(2).Shrink(1).Basis(0).FillHeight().
					Padding(0, 8, 0, 10).Gap(6).
					AlignItems(ui.Center).
					BorderWidth(0, 1, 0, 0).BorderColor(design.ColorBorder())
				titleCell.Children(func() {
					if cs.editingRowID == row.ID && cs.editingPropID == "__title__" {
						inp := ui.TextInputBase(c.Key("col-title-inp-"+row.ID), &cs.editingText).
							Grow(1).MinWidth(0).
							Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(500).
							TextColor(design.ColorForeground()).
							CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
							FocusRing(false)
						if cs.editingFocus {
							inp.Focus()
							cs.editingFocus = false
						}
						if inp.Submitted() || inp.FocusLeft() {
							nextTitle := strings.TrimSpace(cs.editingText)
							cs.editingRowID = ""
							cs.editingPropID = ""
							if nextTitle != "" && nextTitle != row.Title {
								a.RenameNote(row.ID, nextTitle)
							}
						} else if inp.Shortcut(0, ui.KeyEscape) {
							cs.editingRowID = ""
							cs.editingPropID = ""
						}
					} else {
						disp := noteDisplayTitle(row.Title, row.Excerpt)
						tBtn := ui.ButtonBase(c.Key("col-title-btn-"+row.ID)).
							Label(disp).
							Grow(1).Shrink(1).MinWidth(0).FillHeight().
							Row().Justify(ui.Start).AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorText).
							OnClick(func() {
								cs.editingRowID = row.ID
								cs.editingPropID = "__title__"
								cs.editingText = row.Title
								cs.editingFocus = true
								a.st.Invalidate()
							})
						tBtn.Children(func() {
							ui.Text(c, disp).
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(500).
								TextColor(design.ColorForeground()).
								SingleLine().
								Shrink(1)
						})

						// Open Side-Peek button (visible on row hover or when active)
						if hovered || isPeek {
							design.OutlineButton("col-open-peek-"+row.ID).
								Size(design.ButtonXs).
								Icon("panel-left-open").
								Tooltip("侧边打开记录").
								OnClick(func() {
									a.openCollectionSidePeek(row.ID, false)
								}).
								Render(c).
								Label("打开-" + disp)
						}
					}
				})

				// 3. Custom Property Cells (all 6 types editable inline!)
				rowVals := valMap[row.ID]
				for _, p := range visibleProps {
					a.renderCollectionTableCell(c, db, row, p, rowVals[p.ID])
				}

				// 4. Optional System Columns (Edited / Created)
				if sysProps.Edited {
					ui.Row(c).Width(104).FillHeight().Padding(0, 10).AlignItems(ui.Center).Shrink(0).
						BorderWidth(0, 1, 0, 0).BorderColor(design.ColorBorder()).
						Children(func() {
							ui.Text(c, formatRelativeTime(row.UpdatedAt)).
								Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
						})
				}
				if sysProps.Created {
					ui.Row(c).Width(104).FillHeight().Padding(0, 10).AlignItems(ui.Center).Shrink(0).
						BorderWidth(0, 1, 0, 0).BorderColor(design.ColorBorder()).
						Children(func() {
							ui.Text(c, formatRelativeTime(row.CreatedAt)).
								Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine()
						})
				}

				// Right spacer matching "+" header width
				ui.Box(c).Width(36).FillHeight().Shrink(0)
			})
		}
		_ = allProps
	})
}

func (a *App) renderCollectionTableCell(
	c *ui.Context,
	db model.Database,
	row noteops.NoteSummary,
	prop model.PropertyDefinition,
	pv model.NotePropertyValue,
) {
	cs := a.colState()
	cell := ui.Row(c).Key("cell-"+row.ID+"-"+prop.ID).
		MinWidth(120).Grow(1).Shrink(1).Basis(0).FillHeight().
		Padding(0, 10).AlignItems(ui.Center).
		BorderWidth(0, 1, 0, 0).BorderColor(design.ColorBorder())

	textVal, boolVal := decodeCellRawValue(prop.Type, pv.ValueJSON)

	cell.Children(func() {
		switch prop.Type {
		case "checkbox":
			next := !boolVal
			design.Checkbox(c, boolVal,
				design.WithCheckboxID("cell-cb-"+row.ID+"-"+prop.ID),
				design.WithCheckboxOnClick(func() {
					a.saveCollectionCellValue(row.ID, prop, "", next)
				}),
			)

		case "select":
			opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
			optLabel, optColor := resolveSelectOptionDisplay(opts, textVal)
			var btn ui.Element
			btn = ui.ButtonBase(c.Key("cell-sel-"+row.ID+"-"+prop.ID)).
				Label("选择-"+prop.Name+"-"+row.ID).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).
				FocusRing(false).
				Cursor(ui.CursorPointer).
				OnClick(func() {
					wasSame := cs.selectCellRow == row.ID && cs.selectCellProp == prop.ID
					a.closeCollectionPopovers()
					if !wasSame {
						cs.selectCellRow = row.ID
						cs.selectCellProp = prop.ID
						cs.selectCellRect = btn.Bounds()
						cs.selectNewOpt = ""
					}
				})
			btn.Children(func() {
				if optLabel != "" {
					renderSemanticPill(c, optLabel, optColor)
				} else {
					ui.Text(c, "—").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder()).SingleLine()
				}
			})

		default:
			// text, number, date, url: click for inline edit
			if cs.editingRowID == row.ID && cs.editingPropID == prop.ID {
				ph := "输入文本…"
				switch prop.Type {
				case "number":
					ph = "0"
				case "date":
					ph = "YYYY-MM-DD"
				case "url":
					ph = "https://…"
				}
				inp := ui.TextInputBase(c.Key("cell-inp-"+row.ID+"-"+prop.ID), &cs.editingText).
					Grow(1).MinWidth(0).
					Font(theme.UIFamily()).FontSize(design.TextXS).
					TextColor(design.ColorForeground()).
					Placeholder(ph).PlaceholderColor(design.ColorPlaceholder()).
					CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
					FocusRing(false)
				if cs.editingFocus {
					inp.Focus()
					cs.editingFocus = false
				}
				if inp.Submitted() || inp.FocusLeft() {
					val := cs.editingText
					cs.editingRowID = ""
					cs.editingPropID = ""
					a.saveCollectionCellValue(row.ID, prop, val, false)
				} else if inp.Shortcut(0, ui.KeyEscape) {
					cs.editingRowID = ""
					cs.editingPropID = ""
				}
				return
			}

			btn := ui.ButtonBase(c.Key("cell-btn-"+row.ID+"-"+prop.ID)).
				Label("编辑-"+prop.Name+"-"+row.ID).
				FillWidth().FillHeight().
				Row().Justify(ui.Start).AlignItems(ui.Center).Gap(4).
				FocusRing(false).
				Cursor(ui.CursorText).
				OnClick(func() {
					cs.editingRowID = row.ID
					cs.editingPropID = prop.ID
					cs.editingText = textVal
					cs.editingFocus = true
					a.st.Invalidate()
				})
			btn.Children(func() {
				if textVal == "" {
					ui.Text(c, "—").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder()).SingleLine()
				} else if prop.Type == "url" {
					design.Icon(c, "external-link", 11, theme.Link())
					ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.Link()).SingleLine().Shrink(1)
				} else if prop.Type == "number" {
					ui.Text(c, textVal).Font(theme.MonoFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
				} else {
					ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
				}
			})
		}
		_ = db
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

// --- Placeholder dispatchers extended cleanly in #15 ---

func (a *App) renderCollectionBoardPlaceholderOrView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	activeView model.View,
	props []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	// Default fallback delegates to Table until #15 mounts full Board view.
	a.renderCollectionTable(c, snap, db, db.ParseSystemProps(), props, visibleProps, rows, valMap)
	_ = activeView
}

func (a *App) renderCollectionGalleryPlaceholderOrView(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	visibleProps []model.PropertyDefinition,
	rows []noteops.NoteSummary,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	a.renderCollectionTable(c, snap, db, sysProps, props, visibleProps, rows, valMap)
}

// --- Side-Peek Drawer (Mounts Exact Same editor.BlockEditor as Standalone Documents!) ---

func (a *App) openCollectionSidePeek(noteID string, focusTitle bool) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	a.flushPeekNote()
	cs := a.colState()
	cs.peekNoteID = id
	cs.peekFocusTitle = focusTitle
	cs.peekLoadedID = ""
	a.ensurePeekNoteLoaded(id)
	a.st.Invalidate()
}

func (a *App) ensurePeekNoteLoaded(noteID string) {
	cs := a.colState()
	if cs.peekLoadedID == noteID {
		return
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	detail, err := ops.GetNote(context.Background(), noteID)
	if err != nil || detail == nil {
		return
	}
	raw := detail.ContentJSON
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = tiptap.EmptyDocBytes()
	}
	cs.peekLoadedID = detail.ID
	cs.peekTitle = detail.Title
	cs.peekContentJSON = append(json.RawMessage(nil), raw...)
	if a.peekEditor != nil {
		a.peekEditor.SetDocument(detail.ID, raw)
	}
}

func (a *App) flushPeekNote() {
	cs := a.colState()
	if cs.peekLoadedID == "" {
		return
	}
	if a.peekEditor != nil {
		a.peekEditor.Flush()
		cs.peekContentJSON = a.peekEditor.GetDocumentJSON()
	}
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	title := cs.peekTitle
	raw := cs.peekContentJSON
	_, _ = ops.UpdateNote(context.Background(), cs.peekLoadedID, noteops.UpdateNoteInput{
		Title:       &title,
		ContentJSON: &raw,
	})
}

func (a *App) renderCollectionSidePeek(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	prefs state.UIPrefs,
	db model.Database,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	cs := a.colState()
	a.ensurePeekNoteLoaded(cs.peekNoteID)
	rowID := cs.peekNoteID

	drawer := ui.Column(c).Key("col-side-peek-"+rowID).
		Width(520).
		FillHeight().
		Shrink(0).
		Background(design.ColorBackground()).
		BorderWidth(0, 0, 0, 1).
		BorderColor(design.ColorBorder())
	design.ApplyShadows(drawer, design.ShadowDialog())

	drawer.Children(func() {
		// Top action bar: Expand to Full Page (⤢) + Close (×)
		ui.Row(c).
			FillWidth().
			Height(42).
			Padding(0, 12).
			Gap(4).
			AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorBorder()).
			Shrink(0).
			Children(func() {
				design.GhostButton("peek-expand-full").
					Size(design.ButtonXs).
					Icon("maximize").
					Tooltip("全屏打开文档").
					OnClick(func() {
						a.flushPeekNote()
						targetID := rowID
						cs.peekNoteID = ""
						cs.peekLoadedID = ""
						_ = a.st.Refresh(context.Background())
						a.OpenNote(targetID)
					}).
					Render(c).
					Label("全屏打开")

				ui.Spacer(c)

				design.GhostButton("peek-close").
					Size(design.ButtonXs).
					Icon("x").
					Tooltip("关闭侧边抽屉").
					OnClick(func() {
						a.flushPeekNote()
						cs.peekNoteID = ""
						cs.peekLoadedID = ""
						_ = a.st.Refresh(context.Background())
						a.st.Invalidate()
					}).
					Render(c).
					Label("关闭侧边预览")
			})

		// Title + Properties Key-Value List
		ui.Column(c).FillWidth().Padding(16, 20, 10, 20).Gap(12).Shrink(0).Children(func() {
			prevTitle := cs.peekTitle
			titleInp := ui.TextInputBase(c.Key("peek-title-"+rowID), &cs.peekTitle).
				Label("记录标题").
				FillWidth().
				Font(theme.UIFamily()).
				FontSize(22).
				FontWeight(700).
				TextColor(design.ColorForeground()).
				Placeholder("无标题").
				PlaceholderColor(theme.BlockPlaceholder()).
				CaretColor(theme.Caret()).
				SelectionColor(theme.Selection()).
				FocusRing(false)
			if cs.peekFocusTitle {
				titleInp.Focus()
				cs.peekFocusTitle = false
			}
			if cs.peekTitle != prevTitle {
				a.RenameNote(rowID, cs.peekTitle)
			}

			// Key-Value Schema Properties
			a.renderRecordPropertiesList(c, db, rowID, props, valMap[rowID], true)
		})

		design.Separator(c)

		// Content Area: EXACT SAME BlockEditor engine as standalone Documents when Content is enabled!
		if sysProps.Content {
			ui.Box(c).Key("peek-editor-host-"+rowID).FillWidth().Grow(1).Shrink(1).MinHeight(180).Children(func() {
				if a.peekEditor == nil {
					a.peekEditor = editor.New(a.buildEditorDeps())
				}
				a.peekEditor.Render(c, contracts.BlockEditorProps{
					NoteID:      rowID,
					InitialJSON: cs.peekContentJSON,
					Compact:     false,
					ReadOnly:    false,
					ShowTOC:     false,
					Typography:  prefs.Typography,
					PageWidth:   "full",
					Placeholder: "开始写作，输入 / 插入块，[[ 链接笔记…",
					Renderer:    a.renderer,
					OnChange: func(ch contracts.EditorChange) {
						cs.peekContentJSON = append(json.RawMessage(nil), ch.ContentJSON...)
						if ops := a.st.NoteOps(); ops != nil {
							raw := ch.ContentJSON
							_, _ = ops.UpdateNote(context.Background(), rowID, noteops.UpdateNoteInput{
								ContentJSON: &raw,
							})
						}
					},
				})
			})
		} else {
			ui.Column(c).FillWidth().Padding(24, 20).Center().Gap(8).Children(func() {
				design.MutedLabel(c, "此集合已关闭正文文档（纯结构化台账模式）。")
				design.OutlineButton("peek-enable-content").
					Size(design.ButtonXs).
					Icon("file-text").
					Label("开启正文文档").
					OnClick(func() {
						a.toggleCollectionSystemProp(db, "content")
					}).
					Render(c)
			})
		}
		_ = snap
	})
}

// renderFullPageRecordProperties mounts the exact same schema properties header inside RouteNote
// when a Collection record is expanded (⤢) to full page.
func (a *App) renderFullPageRecordProperties(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	db model.Database,
	note *noteops.NoteDetail,
	colMaxW float32,
	fullWidth bool,
) {
	props := collectionPropsForDB(snap, db.ID)
	valMap := buildPropValueMap(snap)

	ui.Column(c).Key("fullpage-rec-props-"+note.ID).
		FillWidth().
		AlignItems(ui.Center).
		Padding(4, editor.EditorHorizontalPadding, 12, editor.EditorHorizontalPadding).
		Shrink(0).
		Children(func() {
			col := ui.Column(c).FillWidth().Padding(0, editor.EditorTopHandleGutterWidth)
			if !fullWidth {
				col.MaxWidth(colMaxW + 2*editor.EditorTopHandleGutterWidth)
			}
			col.Children(func() {
				box := ui.Column(c).
					FillWidth().
					Padding(10, 12).
					Radius(design.SurfaceRadiusControl()).
					Background(design.ColorSurfaceSubtle()).
					Border(1, design.ColorBorder()).
					Gap(6)
				box.Children(func() {
					a.renderRecordPropertiesList(c, db, note.ID, props, valMap[note.ID], false)
				})
			})
		})

	// Also render popovers if user clicks a Select cell or "+ 添加属性" in full-page record view!
	a.renderSelectCellPopover(c, db, props, valMap)
	a.renderPropertyEditorDialog(c, db)
}

func (a *App) renderRecordPropertiesList(
	c *ui.Context,
	db model.Database,
	rowID string,
	props []model.PropertyDefinition,
	rowVals map[string]model.NotePropertyValue,
	inPeek bool,
) {
	cs := a.colState()
	prefix := "full"
	if inPeek {
		prefix = "peek"
	}
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		for _, p := range props {
			prop := p
			pv := rowVals[prop.ID]
			textVal, boolVal := decodeCellRawValue(prop.Type, pv.ValueJSON)
			ui.Row(c).Key(prefix+"-prop-row-"+prop.ID).FillWidth().MinHeight(28).AlignItems(ui.Center).Gap(8).Children(func() {
				// Property label (click to edit property schema)
				lblBtn := ui.ButtonBase(c.Key(prefix+"-prop-lbl-"+prop.ID)).
					Label("属性-" + prop.Name).
					Width(116).Height(26).Padding(0, 6).Radius(6).Shrink(0).
					Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
					FocusRing(false).Cursor(ui.CursorPointer).
					OnClick(func() { a.openEditPropertyDialog(db.ID, prop) })
				if lblBtn.Hovered() {
					lblBtn.Background(design.ColorWashHover())
				}
				lblBtn.Children(func() {
					design.Icon(c, propTypeIcon(prop.Type), 12, design.ColorMutedForeground())
					ui.Text(c, prop.Name).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground()).SingleLine().Shrink(1)
				})

				// Value control
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
					switch prop.Type {
					case "checkbox":
						next := !boolVal
						design.Checkbox(c, boolVal,
							design.WithCheckboxID(prefix+"-cb-"+rowID+"-"+prop.ID),
							design.WithCheckboxOnClick(func() { a.saveCollectionCellValue(rowID, prop, "", next) }),
						)
					case "select":
						opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
						optLabel, optColor := resolveSelectOptionDisplay(opts, textVal)
						var selBtn ui.Element
						selBtn = ui.ButtonBase(c.Key(prefix+"-sel-"+rowID+"-"+prop.ID)).
							Label(prefix+"-选择-"+prop.Name).
							Height(26).Padding(0, 6).Radius(6).
							Row().AlignItems(ui.Center).
							FocusRing(false).Cursor(ui.CursorPointer).
							OnClick(func() {
								cs.selectCellRow = rowID
								cs.selectCellProp = prop.ID
								cs.selectCellRect = selBtn.Bounds()
								cs.selectNewOpt = ""
								a.st.Invalidate()
							})
						if selBtn.Hovered() {
							selBtn.Background(design.ColorWashHover())
						}
						selBtn.Children(func() {
							if optLabel != "" {
								renderSemanticPill(c, optLabel, optColor)
							} else {
								ui.Text(c, "空").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
							}
						})
					default:
						editKey := prefix + ":" + rowID
						if cs.editingRowID == editKey && cs.editingPropID == prop.ID {
							inp := ui.TextInputBase(c.Key(prefix+"-inp-"+rowID+"-"+prop.ID), &cs.editingText).
								Grow(1).MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.TextXS).
								TextColor(design.ColorForeground()).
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
								a.saveCollectionCellValue(rowID, prop, v, false)
							}
						} else {
							vBtn := ui.ButtonBase(c.Key(prefix+"-val-"+rowID+"-"+prop.ID)).
								Label(prefix+"-编辑-"+prop.Name).
								Grow(1).Height(26).Padding(0, 6).Radius(6).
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
									ui.Text(c, "空").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorPlaceholder())
								} else if prop.Type == "url" {
									ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(theme.Link()).SingleLine().Shrink(1)
								} else {
									ui.Text(c, textVal).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
								}
							})
						}
					}
				})
			})
		}

		// Bottom "+ 添加属性" button
		ui.Row(c).Padding(2, 0, 0, 0).Children(func() {
			design.GhostButton(prefix + "-add-prop").
				Size(design.ButtonXs).
				Icon("plus").
				Label("添加属性").
				OnClick(func() { a.openNewPropertyDialog(db.ID) }).
				Render(c)
		})
	})
}

// --- Properties Visibility Popover (System + Custom + "+ 新建属性") ---

func (a *App) renderCollectionPropsPopover(
	c *ui.Context,
	db model.Database,
	sysProps model.CollectionSystemProps,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	if !cs.propsMenuOpen {
		return
	}
	left, top, fitH, _ := placePopover(c, cs.propsMenuRect, design.AlignEnd, 268, 340, 440)
	ui.Overlay(c, func() {
		design.NewPopover("col-props-popover").
			Padded().
			Width(268).
			Fit(fitH).
			OnClickOutside(func() { cs.propsMenuOpen = false }).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, "系统属性").Font(theme.UIFamily()).FontSize(11).FontWeight(600).TextColor(design.ColorMutedForeground())

					// Title (locked)
					ui.Row(c).FillWidth().Height(28).AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(0, 4).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							design.Icon(c, "file-text", 13, design.ColorMutedForeground())
							ui.Text(c, "标题 (Title)").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground())
						})
						design.Icon(c, "lock", 12, design.ColorMutedForeground())
					})

					renderSysRow := func(id, icon, label string, on bool, key string) {
						ui.Row(c).FillWidth().Height(28).AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(0, 4).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
								design.Icon(c, icon, 13, design.ColorMutedForeground())
								ui.Text(c, label).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground())
							})
							design.Switch(c, id, on,
								design.WithSwitchOnClick(func() { a.toggleCollectionSystemProp(db, key) }),
							).Label(label)
						})
					}
					renderSysRow("sys-prop-content", "book-open", "正文 (Content)", sysProps.Content, "content")
					renderSysRow("sys-prop-edited", "clock", "最近编辑 (Edited)", sysProps.Edited, "edited")
					renderSysRow("sys-prop-created", "calendar", "创建时间 (Created)", sysProps.Created, "created")

					design.Separator(c)
					ui.Text(c, "自定义属性").Font(theme.UIFamily()).FontSize(11).FontWeight(600).TextColor(design.ColorMutedForeground())

					if len(props) == 0 {
						design.MutedLabel(c, "暂无自定义属性")
					}
					for _, p := range props {
						prop := p
						hidden := cs.hiddenPropIDs[prop.ID]
						ui.Row(c).FillWidth().Height(28).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Children(func() {
							btn := ui.ButtonBase(c.Key("pm-edit-"+prop.ID)).
								Label("配置-"+prop.Name).
								Grow(1).FillHeight().Padding(0, 6).Radius(6).
								Row().Gap(6).Justify(ui.Start).AlignItems(ui.Center).
								FocusRing(false).Cursor(ui.CursorPointer).
								OnClick(func() {
									cs.propsMenuOpen = false
									a.openEditPropertyDialog(db.ID, prop)
								})
							if btn.Hovered() {
								btn.Background(design.ColorWashHover())
							}
							btn.Children(func() {
								design.Icon(c, propTypeIcon(prop.Type), 13, design.ColorMutedForeground())
								ui.Text(c, prop.Name).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorForeground()).SingleLine().Shrink(1)
							})

							eyeIcon := "eye"
							if hidden {
								eyeIcon = "eye-off"
							}
							design.GhostButton("pm-vis-"+prop.ID).
								Size(design.ButtonXs).
								Icon(eyeIcon).
								Tooltip("切换列显示").
								OnClick(func() {
									if cs.hiddenPropIDs[prop.ID] {
										delete(cs.hiddenPropIDs, prop.ID)
									} else {
										cs.hiddenPropIDs[prop.ID] = true
									}
									a.st.Invalidate()
								}).
								Render(c).
								Label("显隐-" + prop.Name)
						})
					}

					design.Separator(c)
					design.OutlineButton("pm-new-prop").
						Size(design.ButtonXs).
						Icon("plus").
						Label("新建属性").
						OnClick(func() {
							cs.propsMenuOpen = false
							a.openNewPropertyDialog(db.ID)
						}).
						Render(c).
						FillWidth()
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Visual 2×3 New Property / Edit Property Dialog (ZERO cramped native <select>!) ---

func (a *App) openNewPropertyDialog(dbID string) {
	cs := a.colState()
	a.closeCollectionPopovers()
	cs.propEditorOpen = true
	cs.propEditorDBID = dbID
	cs.propEditorPropID = ""
	cs.propEditorName = ""
	cs.propEditorType = "text"
	cs.propEditorOpts = nil
	cs.propEditorNewOpt = ""
	cs.propEditorFocus = true
	a.st.Invalidate()
}

func (a *App) openEditPropertyDialog(dbID string, prop model.PropertyDefinition) {
	cs := a.colState()
	a.closeCollectionPopovers()
	cs.propEditorOpen = true
	cs.propEditorDBID = dbID
	cs.propEditorPropID = prop.ID
	cs.propEditorName = prop.Name
	cs.propEditorType = prop.Type
	cs.propEditorOpts = parsePropertyOptionsOrdered(prop.ConfigJSON)
	cs.propEditorNewOpt = ""
	cs.propEditorFocus = true
	a.st.Invalidate()
}

func (a *App) renderPropertyEditorDialog(c *ui.Context, db model.Database) {
	cs := a.colState()
	if !cs.propEditorOpen || cs.propEditorDBID != db.ID {
		return
	}
	isEdit := cs.propEditorPropID != ""
	title := "新建属性"
	if isEdit {
		title = "编辑属性"
	}
	closeDlg := func() {
		cs.propEditorOpen = false
	}
	addDraftOpt := func() {
		lbl := strings.TrimSpace(cs.propEditorNewOpt)
		if lbl == "" {
			return
		}
		col := collectionSemanticPalette[len(cs.propEditorOpts)%len(collectionSemanticPalette)]
		cs.propEditorOpts = append(cs.propEditorOpts, collectionPropDraftOption{
			ID:    "opt_" + model.NewUUIDv7()[:8],
			Label: lbl,
			Color: col,
		})
		cs.propEditorNewOpt = ""
		a.st.Invalidate()
	}
	save := func() {
		ops := a.st.NoteOps()
		if ops == nil {
			closeDlg()
			return
		}
		name := strings.TrimSpace(cs.propEditorName)
		if name == "" {
			name = propTypeLabel(cs.propEditorType)
		}
		// Auto-commit pending option draft if user typed one before hitting Save.
		if cs.propEditorType == "select" && strings.TrimSpace(cs.propEditorNewOpt) != "" {
			addDraftOpt()
		}
		var cfgJSON json.RawMessage = json.RawMessage(`{}`)
		if cs.propEditorType == "select" {
			cfgJSON = encodePropertyOptionsConfig(cs.propEditorOpts)
		}
		if isEdit {
			t := cs.propEditorType
			_, err := ops.UpdateProperty(context.Background(), cs.propEditorPropID, noteops.UpdatePropertyInput{
				Name:       &name,
				Type:       &t,
				ConfigJSON: &cfgJSON,
			})
			if err != nil {
				a.ToastError("更新属性失败", err.Error())
				return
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
				a.ToastError("创建属性失败", err.Error())
				return
			}
		}
		closeDlg()
		_ = a.st.Refresh(context.Background())
	}

	ui.Overlay(c, func() {
		design.Scrim(c, "prop-editor-scrim", closeDlg, func(c *ui.Context) {
			design.NewDialog("prop-editor-dialog").
				Width(440).
				Title(title).
				Closable(closeDlg).
				OnEscape(closeDlg).
				Footer(func(c *ui.Context) {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						if isEdit {
							design.DestructiveButton("pe-delete").
								Size(design.ButtonSm).
								Icon("trash-2").
								Label("删除属性").
								OnClick(func() {
									ops := a.st.NoteOps()
									pid := cs.propEditorPropID
									closeDlg()
									if ops != nil {
										if err := ops.DeleteProperty(context.Background(), pid, false); err != nil {
											a.ToastError("删除属性失败", err.Error())
											return
										}
										_ = a.st.Refresh(context.Background())
										a.ToastSuccess("已删除属性")
									}
								}).
								Render(c)
						} else {
							ui.Box(c).Width(1)
						}

						ui.Row(c).Gap(8).Children(func() {
							design.OutlineButton("pe-cancel").Size(design.ButtonSm).Label("取消").OnClick(closeDlg).Render(c)
							design.PrimaryButton("pe-save").Size(design.ButtonSm).Label("保存").OnClick(save).Render(c)
						})
					})
				}).
				Render(c, func(c *ui.Context) {
					ui.Column(c).FillWidth().Gap(14).Children(func() {
						// 1. Property Name
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.Label(c, "属性名称")
							f := design.TextField(c, "pe-name-field", &cs.propEditorName, "例如：状态、优先级、评分、链接…",
								design.WithOnSubmit(func(string) { save() }),
							)
							if cs.propEditorFocus {
								f.Focus()
								cs.propEditorFocus = false
							}
						})

						// 2. Visual 2×3 Icon Type Grid (NO native <select>!)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.Label(c, "属性类型")
							for rowIdx := 0; rowIdx < 2; rowIdx++ {
								ui.Row(c).FillWidth().Gap(6).Children(func() {
									for colIdx := 0; colIdx < 3; colIdx++ {
										m := collectionPropTypes[rowIdx*3+colIdx]
										selected := cs.propEditorType == m.Key
										tile := ui.ButtonBase(c.Key("pe-type-"+m.Key)).
											Label("类型-"+m.Label).
											Grow(1).Shrink(1).Basis(0).
											Height(40).
											Padding(0, 10).
											Radius(design.SurfaceRadiusControl()).
											Row().Gap(8).Justify(ui.Start).AlignItems(ui.Center).
											FocusRing(false).
											Cursor(ui.CursorPointer).
											OnClick(func() {
												cs.propEditorType = m.Key
												a.st.Invalidate()
											})
										if selected {
											tile.Background(design.ColorWashActive()).Border(1.5, design.ColorBrandAccent())
										} else {
											tile.Background(design.ColorSurfaceSubtle()).Border(1, design.ColorBorder())
										}
										tile.Children(func() {
											icCol := design.ColorMutedForeground()
											if selected {
												icCol = design.ColorBrandAccent()
											}
											design.Icon(c, m.Icon, 15, icCol)
											ui.Text(c, m.Label).Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
										})
									}
								})
							}
						})

						// 3. Live Select Options Builder (when type == "select")
						if cs.propEditorType == "select" {
							ui.Column(c).FillWidth().Gap(8).
								Padding(10, 12).
								Radius(design.SurfaceRadiusControl()).
								Background(design.ColorSurfaceSubtle()).
								Border(1, design.ColorBorder()).
								Children(func() {
									ui.Text(c, "选项列表（点击色点切换颜色）").Font(theme.UIFamily()).FontSize(11.5).FontWeight(600).TextColor(design.ColorMutedForeground())

									for idx := range cs.propEditorOpts {
										i := idx
										opt := cs.propEditorOpts[i]
										_, _, dotFg := design.SemanticTagColors(opt.Color)
										ui.Row(c).Key("pe-opt-"+opt.ID).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
											dot := ui.ButtonBase(c.Key("pe-opt-col-"+opt.ID)).
												Label("切换颜色-" + opt.Label).
												Size(20, 20).Radius(10).Center().
												FocusRing(false).Cursor(ui.CursorPointer).
												OnClick(func() {
													cs.propEditorOpts[i].Color = nextSemanticColor(cs.propEditorOpts[i].Color)
													a.st.Invalidate()
												})
											if dot.Hovered() {
												dot.Background(design.ColorWashHover())
											}
											dot.Children(func() {
												ui.Box(c).Size(10, 10).Radius(5).Background(dotFg)
											})

											renderSemanticPill(c, opt.Label, opt.Color)
											ui.Spacer(c)

											design.GhostButton("pe-opt-rm-"+opt.ID).
												Size(design.ButtonXs).
												Icon("x").
												Tooltip("移除选项").
												OnClick(func() {
													cs.propEditorOpts = append(cs.propEditorOpts[:i], cs.propEditorOpts[i+1:]...)
													a.st.Invalidate()
												}).
												Render(c).
												Label("移除选项-" + opt.Label)
										})
									}

									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										design.TextField(c, "pe-new-opt", &cs.propEditorNewOpt, "添加选项…",
											design.WithFieldSize(design.FieldSm),
											design.WithOnSubmit(func(string) { addDraftOpt() }),
										).Grow(1).MinWidth(0)
										design.OutlineButton("pe-add-opt-btn").
											Size(design.ButtonSm).
											Icon("plus").
											Label("添加").
											OnClick(addDraftOpt).
											Render(c)
									})
								})
						}
					})
				})
		})
	})
}

// --- Inline Select Cell Popover (with instant "添加选项…"!) ---

func (a *App) renderSelectCellPopover(
	c *ui.Context,
	db model.Database,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
) {
	cs := a.colState()
	if cs.selectCellRow == "" || cs.selectCellProp == "" {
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
		return
	}
	opts := parsePropertyOptionsOrdered(prop.ConfigJSON)
	curVal, _ := decodeCellRawValue("select", valMap[cs.selectCellRow][prop.ID].ValueJSON)
	rowID := cs.selectCellRow
	propCopy := *prop

	addAndSelectOption := func() {
		lbl := strings.TrimSpace(cs.selectNewOpt)
		if lbl == "" {
			return
		}
		ops := a.st.NoteOps()
		if ops == nil {
			return
		}
		newOpt := collectionPropDraftOption{
			ID:    "opt_" + model.NewUUIDv7()[:8],
			Label: lbl,
			Color: collectionSemanticPalette[len(opts)%len(collectionSemanticPalette)],
		}
		updatedOpts := append(opts, newOpt)
		cfg := encodePropertyOptionsConfig(updatedOpts)
		if _, err := ops.UpdateProperty(context.Background(), propCopy.ID, noteops.UpdatePropertyInput{
			ConfigJSON: &cfg,
		}); err != nil {
			a.ToastError("添加选项失败", err.Error())
			return
		}
		a.saveCollectionCellValue(rowID, propCopy, newOpt.ID, false)
		cs.selectCellRow = ""
		cs.selectCellProp = ""
		cs.selectNewOpt = ""
	}

	left, top, fitH, _ := placePopover(c, cs.selectCellRect, design.AlignStart, 224, 240, 320)
	ui.Overlay(c, func() {
		design.NewPopover("col-select-cell-pop").
			Padded().
			Width(224).
			Fit(fitH).
			OnClickOutside(func() {
				cs.selectCellRow = ""
				cs.selectCellProp = ""
				cs.selectNewOpt = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for _, o := range opts {
						opt := o
						active := curVal == opt.ID || curVal == opt.Label
						rowBtn := ui.ButtonBase(c.Key("sel-opt-"+opt.ID)).
							Label("选项-" + opt.Label).
							FillWidth().Height(28).Padding(0, 6).Radius(design.InnerRadius(design.SurfaceRadiusPopover(), 6)).
							Row().Justify(ui.SpaceBetween).AlignItems(ui.Center).
							FocusRing(false).Cursor(ui.CursorPointer).
							OnClick(func() {
								a.saveCollectionCellValue(rowID, propCopy, opt.ID, false)
								cs.selectCellRow = ""
								cs.selectCellProp = ""
							})
						if rowBtn.Hovered() || active {
							rowBtn.Background(design.ColorWashHover())
						}
						rowBtn.Children(func() {
							renderSemanticPill(c, opt.Label, opt.Color)
							if active {
								design.Icon(c, "check", 13, design.ColorBrandAccent())
							}
						})
					}
					if curVal != "" {
						design.GhostButton("sel-opt-clear").
							Size(design.ButtonXs).
							Label("清空选项").
							OnClick(func() {
								a.saveCollectionCellValue(rowID, propCopy, "", false)
								cs.selectCellRow = ""
								cs.selectCellProp = ""
							}).
							Render(c).FillWidth()
					}
					design.Separator(c)
					ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
						design.TextField(c, "sel-new-opt-in", &cs.selectNewOpt, "添加选项…",
							design.WithFieldSize(design.FieldSm),
							design.WithOnSubmit(func(string) { addAndSelectOption() }),
						).Grow(1).MinWidth(0)
						design.OutlineButton("sel-new-opt-ok").
							Size(design.ButtonXs).
							Icon("plus").
							OnClick(addAndSelectOption).
							Render(c).
							Label("确认添加选项")
					})
				})
			}).
			Absolute().Left(left).Top(top)
	})
	_ = db
}

// --- Generic 2-Step Filter Popover ---

func (a *App) renderCollectionFilterPopover(c *ui.Context, props []model.PropertyDefinition) {
	cs := a.colState()
	if !cs.filterOpen {
		return
	}
	var filterable []model.PropertyDefinition
	for _, p := range props {
		if p.Type == "select" || p.Type == "checkbox" {
			filterable = append(filterable, p)
		}
	}

	left, top, fitH, _ := placePopover(c, cs.filterRect, design.AlignEnd, 240, 260, 360)
	ui.Overlay(c, func() {
		design.NewPopover("col-filter-popover").
			Padded().
			Width(240).
			Fit(fitH).
			OnClickOutside(func() {
				cs.filterOpen = false
				cs.filterStep = 0
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					if cs.filterStep == 0 || cs.filterPropID == "" {
						ui.Text(c, "选择筛选属性").Font(theme.UIFamily()).FontSize(11.5).FontWeight(600).TextColor(design.ColorMutedForeground())
						if len(filterable) == 0 {
							design.MutedLabel(c, "请先添加一个单选或复选框属性。")
							return
						}
						for _, p := range filterable {
							prop := p
							design.NewMenuItem("flt-p-"+prop.ID).
								Icon(propTypeIcon(prop.Type)).
								Label(prop.Name).
								Submenu(true).
								OnClick(func() {
									cs.filterPropID = prop.ID
									cs.filterStep = 1
									a.st.Invalidate()
								}).
								Render(c)
						}
						return
					}

					var activeProp *model.PropertyDefinition
					for i := range filterable {
						if filterable[i].ID == cs.filterPropID {
							activeProp = &filterable[i]
							break
						}
					}
					if activeProp == nil {
						cs.filterStep = 0
						return
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
						design.GhostButton("flt-back").
							Size(design.ButtonXs).
							Icon("chevron-left").
							OnClick(func() {
								cs.filterStep = 0
								a.st.Invalidate()
							}).
							Render(c).
							Label("返回属性列表")
						ui.Text(c, activeProp.Name).Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
					})
					if activeProp.Type == "checkbox" {
						design.NewMenuItem("flt-cb-true").Label("已勾选").Checked(cs.filterValue == "true").OnClick(func() {
							cs.filterValue = "true"
							cs.filterOpen = false
							a.st.Invalidate()
						}).Render(c)
						design.NewMenuItem("flt-cb-false").Label("未勾选").Checked(cs.filterValue == "false").OnClick(func() {
							cs.filterValue = "false"
							cs.filterOpen = false
							a.st.Invalidate()
						}).Render(c)
					} else {
						for _, o := range parsePropertyOptionsOrdered(activeProp.ConfigJSON) {
							opt := o
							design.NewMenuItem("flt-opt-"+opt.ID).
								Label(opt.Label).
								Checked(cs.filterValue == opt.ID).
								OnClick(func() {
									cs.filterValue = opt.ID
									cs.filterOpen = false
									a.st.Invalidate()
								}).
								Render(c)
						}
					}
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

	ui.Row(c).Key("col-batch-bar-wrap").
		Absolute().Left(0).Right(0).Bottom(20).
		Justify(ui.Center).
		PassThrough().
		Children(func() {
			bar := ui.Row(c).Key("col-batch-bar").
				Padding(6, 10).
				Gap(6).
				Radius(pillR).
				Background(design.ColorPopover()).
				Border(1, design.ColorBorder()).
				AlignItems(ui.Center)
			design.ApplyShadows(bar, design.ShadowPopover())
			bar.Children(func() {
				design.InRaised(func() {
					ui.Text(c, fmt.Sprintf("已选 %d 项", count)).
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
						Icon("sliders-horizontal").
						Label("批量编辑属性").
						Disabled(len(props) == 0).
						OnClick(func() {
							was := cs.batchEditOpen
							a.closeCollectionPopovers()
							if !was {
								cs.batchEditOpen = true
								cs.batchEditPropID = ""
								cs.batchEditValue = ""
								cs.batchEditRect = editPropBtn.Bounds()
							}
						}).
						Render(c)

					design.GhostButton("col-batch-dup").
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("copy").
						Tooltip("复制所选记录").
						OnClick(func() {
							a.batchDuplicateCollectionRows()
						}).
						Render(c).
						Label("批量复制")

					design.GhostButton("col-batch-del").
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("trash-2").
						Tooltip("删除所选记录").
						OnClick(func() {
							a.batchDeleteCollectionRows()
						}).
						Render(c).
						Label("批量删除")

					design.ButtonGroupSeparator(c)

					design.GhostButton("col-batch-clear").
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("x").
						Tooltip("取消选择").
						OnClick(func() {
							clear(cs.selectedRows)
							cs.batchEditOpen = false
							a.st.Invalidate()
						}).
						Render(c).
						Label("取消选择")
				})
			})
		})
	_ = db
}

func (a *App) renderBatchEditPropertyPopover(
	c *ui.Context,
	_ model.Database,
	props []model.PropertyDefinition,
) {
	cs := a.colState()
	if !cs.batchEditOpen || len(cs.selectedRows) == 0 {
		return
	}
	count := len(cs.selectedRows)
	left, top, fitH, _ := placePopover(c, cs.batchEditRect, design.AlignStart, 252, 260, 340)

	ui.Overlay(c, func() {
		design.NewPopover("col-batch-edit-pop").
			Padded().
			Width(252).
			Fit(fitH).
			OnClickOutside(func() {
				cs.batchEditOpen = false
				cs.batchEditPropID = ""
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					// Step 1: Dynamically list THIS Collection's real custom properties!
					if cs.batchEditPropID == "" {
						ui.Text(c, "选择要修改的属性").Font(theme.UIFamily()).FontSize(11.5).FontWeight(600).TextColor(design.ColorMutedForeground())
						for _, p := range props {
							prop := p
							design.NewMenuItem("be-pick-"+prop.ID).
								Icon(propTypeIcon(prop.Type)).
								Label(prop.Name).
								Submenu(true).
								OnClick(func() {
									cs.batchEditPropID = prop.ID
									cs.batchEditValue = ""
									a.st.Invalidate()
								}).
								Render(c).
								Label("批量修改-" + prop.Name)
						}
						return
					}

					// Step 2: Type-appropriate value editor for the chosen property
					var prop *model.PropertyDefinition
					for i := range props {
						if props[i].ID == cs.batchEditPropID {
							prop = &props[i]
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
							OnClick(func() {
								cs.batchEditPropID = ""
								a.st.Invalidate()
							}).
							Render(c).
							Label("返回属性选择")
						ui.Text(c, fmt.Sprintf("设置「%s」", propCopy.Name)).
							Font(theme.UIFamily()).FontSize(design.TextXS).FontWeight(600).TextColor(design.ColorForeground())
					})

					switch propCopy.Type {
					case "select":
						opts := parsePropertyOptionsOrdered(propCopy.ConfigJSON)
						for _, o := range opts {
							opt := o
							rowBtn := ui.ButtonBase(c.Key("be-opt-"+opt.ID)).
								Label("批量设为-" + opt.Label).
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
							Label("清空该属性").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
							Render(c).FillWidth()

					case "checkbox":
						design.OutlineButton("be-cb-true").
							Size(design.ButtonXs).
							Icon("check").
							Label("全部勾选").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", true) }).
							Render(c).FillWidth()
						design.OutlineButton("be-cb-false").
							Size(design.ButtonXs).
							Icon("x").
							Label("全部取消勾选").
							OnClick(func() { a.applyBatchPropertyValue(propCopy, "", false) }).
							Render(c).FillWidth()

					default:
						design.TextField(c, "be-val-input", &cs.batchEditValue, "输入新值…",
							design.WithFieldSize(design.FieldSm),
							design.WithOnSubmit(func(v string) { a.applyBatchPropertyValue(propCopy, v, false) }),
						)
						design.PrimaryButton("be-val-apply").
							Size(design.ButtonXs).
							Label(fmt.Sprintf("应用到 %d 项", count)).
							OnClick(func() { a.applyBatchPropertyValue(propCopy, cs.batchEditValue, false) }).
							Render(c).FillWidth()
					}
				})
			}).
			Absolute().Left(left).Top(top)
	})
}

// --- Collection Persistence Mutations ---

func (a *App) createCollectionRecordAndPeek(dbID string, props []model.PropertyDefinition, inheritPropID, inheritVal string) {
	ops := a.st.NoteOps()
	if ops == nil || dbID == "" {
		return
	}
	dbIDCopy := dbID
	created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:      "",
		DatabaseID: &dbIDCopy,
	})
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("新建记录失败", err.Error())
		}
		return
	}
	// Automatically inherit active filter condition when creating a record!
	if inheritPropID != "" && inheritVal != "" {
		for _, p := range props {
			if p.ID == inheritPropID {
				bVal := inheritVal == "true"
				a.saveCollectionCellValue(created.ID, p, inheritVal, bVal)
				break
			}
		}
	}
	_ = a.st.Refresh(context.Background())
	a.openCollectionSidePeek(created.ID, true)
}

func (a *App) saveCollectionCellValue(noteID string, prop model.PropertyDefinition, rawVal string, boolVal bool) {
	ops := a.st.NoteOps()
	if ops == nil || noteID == "" || prop.ID == "" {
		return
	}
	vj := encodeCellValueJSON(prop.Type, rawVal, boolVal)
	if _, err := ops.SetNotePropertyValue(context.Background(), noteID, prop.ID, noteops.SetPropertyValueInput{
		ValueType: prop.Type,
		ValueJSON: &vj,
	}); err != nil {
		a.ToastError("保存属性失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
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
		a.ToastError("更新系统属性失败", err.Error())
		return
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) applyBatchPropertyValue(prop model.PropertyDefinition, rawVal string, boolVal bool) {
	cs := a.colState()
	ops := a.st.NoteOps()
	if ops == nil || len(cs.selectedRows) == 0 {
		return
	}
	vj := encodeCellValueJSON(prop.Type, rawVal, boolVal)
	updated := 0
	for rowID := range cs.selectedRows {
		if _, err := ops.SetNotePropertyValue(context.Background(), rowID, prop.ID, noteops.SetPropertyValueInput{
			ValueType: prop.Type,
			ValueJSON: &vj,
		}); err == nil {
			updated++
		}
	}
	cs.batchEditOpen = false
	cs.batchEditPropID = ""
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess(fmt.Sprintf("已批量更新 %d 项「%s」", updated, prop.Name))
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
	for _, id := range ids {
		if _, err := ops.DuplicateNote(context.Background(), id); err == nil {
			copied++
		}
	}
	clear(cs.selectedRows)
	_ = a.st.Refresh(context.Background())
	a.ToastSuccess(fmt.Sprintf("已复制 %d 条记录", copied))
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
	for _, id := range ids {
		if _, err := ops.DeleteNote(context.Background(), id, false); err == nil {
			deletedIDs = append(deletedIDs, id)
			if cs.peekNoteID == id {
				cs.peekNoteID = ""
				cs.peekLoadedID = ""
			}
		}
	}
	clear(cs.selectedRows)
	_ = a.st.Refresh(context.Background())
	if len(deletedIDs) > 0 {
		restoreIDs := append([]string(nil), deletedIDs...)
		a.ToastUndo(fmt.Sprintf("已删除 %d 条记录", len(restoreIDs)), func() {
			for _, rid := range restoreIDs {
				_, _ = ops.RestoreNote(context.Background(), rid)
			}
			_ = a.st.Refresh(context.Background())
			a.ToastSuccess(fmt.Sprintf("已恢复 %d 条记录", len(restoreIDs)))
		})
	}
}

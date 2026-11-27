package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

var databasePropertyTypeLabels = map[string]string{
	"text":         "文本 (Text)",
	"number":       "数字 (Number)",
	"select":       "单选 (Select)",
	"multi_select": "多选 (MultiSelect)",
	"date":         "日期 (Date)",
	"checkbox":     "复选框 (Checkbox)",
	"url":          "链接 (URL)",
}

func (a *App) renderDatabaseView(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	if snap.Database == nil {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(32).Children(func() {
			display.Empty(c.Key("db-disabled-empty"), display.EmptyProps{
				Icon:        lucide.Database(),
				Title:       "单数据库尚未开启",
				Description: "可在设置中开启可选的单数据库功能，使用表格、看板与画廊视图管理结构化笔记。",
				Action: func() {
					if action.Button(c.Key("db-enable-now"), "开启数据表", action.ButtonProps{
						Variant: action.Primary,
					}).Clicked() {
						a.setDatabaseEnabled(true)
					}
				},
			})
		})
		return
	}

	dbRec := snap.Database
	// Collect database properties (excluding global Tags property).
	var props []model.PropertyDefinition
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID {
			continue
		}
		if p.DatabaseID == nil || *p.DatabaseID == dbRec.ID {
			props = append(props, p)
		}
	}
	sort.Slice(props, func(i, j int) bool {
		if props[i].SortOrder != props[j].SortOrder {
			return props[i].SortOrder < props[j].SortOrder
		}
		return props[i].Name < props[j].Name
	})

	// Index property values by (noteID, propID).
	valMap := make(map[string]map[string]*model.NotePropertyValue)
	for i := range snap.PropertyValues {
		pv := snap.PropertyValues[i]
		if pv.DeletedAt != nil {
			continue
		}
		m := valMap[pv.NoteID]
		if m == nil {
			m = make(map[string]*model.NotePropertyValue)
			valMap[pv.NoteID] = m
		}
		cp := pv
		m[pv.PropertyID] = &cp
	}

	// Collect database rows & apply filter.
	q := strings.ToLower(strings.TrimSpace(a.dbSearch))
	rows := make([]noteops.NoteSummary, 0)
	for _, n := range snap.Notes {
		if n.DeletedAt != nil || n.DatabaseID == nil || *n.DatabaseID != dbRec.ID {
			continue
		}
		if q != "" {
			hay := strings.ToLower(n.Title + " " + n.Excerpt + " " + strings.Join(n.Tags, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		rows = append(rows, n)
	}

	// Sort rows according to table sort or toolbar sort.
	sortCol := a.dbTableSort.Column
	sortDesc := a.dbTableSort.Descending
	if sortCol == "" {
		sortCol = a.dbSortField
		sortDesc = a.dbSortDesc
	}
	sort.Slice(rows, func(i, j int) bool {
		var less bool
		switch sortCol {
		case "title":
			less = strings.ToLower(noteDisplayTitle(rows[i].Title, rows[i].Excerpt)) <
				strings.ToLower(noteDisplayTitle(rows[j].Title, rows[j].Excerpt))
		case "updated":
			less = rows[i].UpdatedAt < rows[j].UpdatedAt
		default:
			// Try custom property column
			var def *model.PropertyDefinition
			for k := range props {
				if props[k].ID == sortCol {
					def = &props[k]
					break
				}
			}
			if def != nil {
				vi := formatPropertyCellValue(*def, valMap[rows[i].ID][def.ID])
				vj := formatPropertyCellValue(*def, valMap[rows[j].ID][def.ID])
				less = strings.ToLower(vi) < strings.ToLower(vj)
			} else {
				less = rows[i].UpdatedAt < rows[j].UpdatedAt
			}
		}
		if sortDesc {
			return !less
		}
		return less
	})

	ui.Column(c).Key("db-view-root").Grow(1).Shrink(1).MinHeight(0).FillWidth().Padding(18, 28, 24, 28).Gap(14).Children(func() {
		// Header + view switcher + filter/sort toolbar
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Wrap().Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				display.Icon(c, lucide.Database(), display.IconProps{Size: display.IconMiddle}).TextColor(pal.Primary)
				name := dbRec.Name
				if strings.TrimSpace(name) == "" {
					name = "数据表"
				}
				ui.Text(c, name).FontSize(22).FontWeight(600).TextColor(pal.Text)
				display.Tag(c, fmt.Sprintf("%d 条记录", len(rows)), display.TagProps{
					Variant: display.TagFilled,
					Size:    lobetheme.Small,
				})
			})

			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				viewIdx := 0
				switch a.dbViewMode {
				case "board":
					viewIdx = 1
				case "gallery":
					viewIdx = 2
				}
				nextView := viewIdx
				action.Segmented(c.Key("db-view-seg"), &nextView, []string{"表格", "看板", "画廊"}, action.SegmentedProps{
					Size: lobetheme.Small,
				})
				if nextView != viewIdx {
					switch nextView {
					case 1:
						a.dbViewMode = "board"
					case 2:
						a.dbViewMode = "gallery"
					default:
						a.dbViewMode = "table"
					}
				}

				field.SearchBar(c.Key("db-search"), &a.dbSearch, field.SearchBarProps{
					Placeholder: "筛选记录…",
					Size:        lobetheme.Small,
				}).Width(170)

				sortDirLabel := "降序"
				if !a.dbSortDesc {
					sortDirLabel = "升序"
				}
				if action.Button(c.Key("db-sort-dir"), sortDirLabel, action.ButtonProps{
					Variant: action.Default,
					Size:    lobetheme.Small,
				}).Clicked() {
					a.dbSortDesc = !a.dbSortDesc
					a.dbTableSort.Descending = a.dbSortDesc
				}
			})
		})

		// Body according to view mode
		switch a.dbViewMode {
		case "board":
			a.renderDatabaseBoardView(c, pal, dbRec, rows, props, valMap)
		case "gallery":
			a.renderDatabaseGalleryView(c, pal, rows, props, valMap)
		default:
			a.renderDatabaseTableView(c, pal, rows, props, valMap)
		}
	})
}

func (a *App) renderDatabaseTableView(
	c *ui.Context,
	pal theme.Palette,
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]*model.NotePropertyValue,
) {
	if len(rows) == 0 {
		display.Empty(c.Key("db-table-empty"), display.EmptyProps{
			Icon:        lucide.Database(),
			Title:       "数据表暂无记录",
			Description: "点击右上角「+ 新建记录」添加第一条结构化记录。",
		})
		return
	}

	cols := make([]ui.TableColumn, 0, len(props)+3)
	cols = append(cols, ui.TableColumn{ID: "title", Title: "标题", Width: 240, MinWidth: 140, Sortable: true})
	for _, p := range props {
		cols = append(cols, ui.TableColumn{ID: p.ID, Title: p.Name, Width: 150, MinWidth: 96, Sortable: true})
	}
	cols = append(cols,
		ui.TableColumn{ID: "tags", Title: "标签", Width: 150, MinWidth: 90},
		ui.TableColumn{ID: "updated", Title: "更新时间", Width: 120, MinWidth: 90, Sortable: true},
	)

	tblWrap := ui.Box(c).Key("db-table-wrap").
		FillWidth().
		Grow(1).
		Shrink(1).
		MinHeight(200).
		Radius(10).
		Background(pal.BgContainer).
		Border(0.75, pal.Border).
		Clip()

	tblWrap.Children(func() {
		tbl := ui.Table(c.Key("db-native-table"), &a.dbTableState, cols, len(rows), func(rowIdx, colIdx int) {
			if rowIdx < 0 || rowIdx >= len(rows) {
				return
			}
			n := rows[rowIdx]
			switch {
			case colIdx == 0:
				title := noteDisplayTitle(n.Title, n.Excerpt)
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("db-cell-title-%d-%s", rowIdx, n.ID))).
					Label(title).
					FillWidth().
					Justify(ui.Start).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer)
				btn.Children(func() {
					ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine()
				})
				if btn.Clicked() {
					a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: n.ID})
				}
			case colIdx > 0 && colIdx <= len(props):
				def := props[colIdx-1]
				val := valMap[n.ID][def.ID]
				txt := formatPropertyCellValue(def, val)
				if def.Type == "select" && txt != "—" {
					display.Tag(c, txt, display.TagProps{Variant: display.TagFilled, Size: lobetheme.Small})
				} else {
					ui.Text(c, txt).FontSize(12.5).TextColor(pal.TextSecondary).SingleLine()
				}
			case colIdx == len(props)+1:
				if len(n.Tags) == 0 {
					ui.Text(c, "—").FontSize(12).TextColor(pal.TextTertiary)
				} else {
					ui.Text(c, "#"+strings.Join(n.Tags, " #")).FontSize(12).TextColor(pal.TextSecondary).SingleLine()
				}
			default:
				ui.Text(c, formatRelativeTime(n.UpdatedAt)).FontSize(12).TextColor(pal.TextTertiary).SingleLine()
			}
		}).Fill()

		if tbl.Submitted() && a.dbTableSelected >= 0 && a.dbTableSelected < len(rows) {
			a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: rows[a.dbTableSelected].ID})
		}
	})
}

func (a *App) renderDatabaseBoardView(
	c *ui.Context,
	pal theme.Palette,
	_ *model.Database,
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]*model.NotePropertyValue,
) {
	// Pick first select property as Kanban group column; fall back to Tag grouping.
	var groupProp *model.PropertyDefinition
	for i := range props {
		if props[i].Type == "select" {
			groupProp = &props[i]
			break
		}
	}

	type lane struct {
		key   string
		label string
		items []noteops.NoteSummary
	}
	var lanes []lane
	laneIdx := make(map[string]int)

	if groupProp != nil {
		for _, opt := range parsePropertyOptions(groupProp.ConfigJSON) {
			laneIdx[opt.ID] = len(lanes)
			lanes = append(lanes, lane{key: opt.ID, label: opt.Label})
		}
		laneIdx[""] = len(lanes)
		lanes = append(lanes, lane{key: "", label: "未分组"})

		for _, n := range rows {
			gid := ""
			if pv := valMap[n.ID][groupProp.ID]; pv != nil {
				var s string
				if json.Unmarshal([]byte(pv.ValueJSON), &s) == nil {
					gid = s
				}
			}
			idx, ok := laneIdx[gid]
			if !ok {
				idx = laneIdx[""]
			}
			lanes[idx].items = append(lanes[idx].items, n)
		}
	} else {
		// Group by first tag or "未分类"
		laneIdx[""] = 0
		lanes = append(lanes, lane{key: "", label: "未分类"})
		for _, n := range rows {
			k := ""
			if len(n.Tags) > 0 {
				k = n.Tags[0]
			}
			idx, ok := laneIdx[k]
			if !ok {
				idx = len(lanes)
				laneIdx[k] = idx
				lanes = append(lanes, lane{key: k, label: "#" + k})
			}
			lanes[idx].items = append(lanes[idx].items, n)
		}
	}

	ui.ScrollHorizontal(c).Key("db-board-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillHeight().Gap(14).AlignItems(ui.Start).Children(func() {
			for li, ln := range lanes {
				laneCopy := ln
				col := ui.Column(c).Key(fmt.Sprintf("db-lane-%d-%s", li, laneCopy.key)).
					Width(272).
					Shrink(0).
					Padding(10).
					Gap(8).
					Radius(10).
					Background(pal.BgSubtle).
					Border(0.5, pal.Border)

				col.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).PaddingX(4).Children(func() {
						ui.Text(c, laneCopy.label).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine()
						display.Tag(c, fmt.Sprintf("%d", len(laneCopy.items)), display.TagProps{
							Variant: display.TagFilled,
							Size:    lobetheme.Small,
						})
					})

					if len(laneCopy.items) == 0 {
						ui.Text(c, "暂无记录").FontSize(12).TextColor(pal.TextTertiary).Padding(12, 6)
						return
					}
					for _, n := range laneCopy.items {
						item := n
						title := noteDisplayTitle(item.Title, item.Excerpt)
						card := ui.ButtonBase(c.Key("db-bcard-"+item.ID)).
							Label(title).
							FillWidth().
							Padding(10, 12).
							Radius(8).
							Column().
							Gap(5).
							Background(pal.BgContainer).
							Border(0.5, pal.Border).
							Cursor(ui.CursorPointer)
						if card.Hovered() {
							card.Border(0.75, pal.Primary.Alpha(0.55))
						}
						card.Children(func() {
							ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(pal.Text).SingleLine()
							if strings.TrimSpace(item.Excerpt) != "" {
								ui.Text(c, truncateRunes(item.Excerpt, 60)).FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
							}
							ui.Text(c, formatRelativeTime(item.UpdatedAt)).FontSize(10.5).TextColor(pal.TextTertiary)
						})
						if card.Clicked() {
							a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: item.ID})
						}
					}
				})
			}
		})
	})
}

func (a *App) renderDatabaseGalleryView(
	c *ui.Context,
	pal theme.Palette,
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]*model.NotePropertyValue,
) {
	if len(rows) == 0 {
		display.Empty(c.Key("db-gal-empty"), display.EmptyProps{
			Icon:        lucide.Database(),
			Title:       "暂无记录",
			Description: "点击右上角「+ 新建记录」开始使用数据表。",
		})
		return
	}

	ui.Scroll(c).Key("db-gal-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Gap(14).Wrap().AlignItems(ui.Start).Children(func() {
			for _, n := range rows {
				item := n
				title := noteDisplayTitle(item.Title, item.Excerpt)
				card := ui.ButtonBase(c.Key("db-gcard-"+item.ID)).
					Label(title).
					Width(248).
					MinHeight(176).
					Padding(14).
					Radius(12).
					Column().
					Gap(8).
					Background(pal.BgContainer).
					Border(0.75, pal.Border).
					Cursor(ui.CursorPointer)
				if card.Hovered() {
					card.Border(1, pal.Primary.Alpha(0.55))
				}
				card.Children(func() {
					ui.Text(c, title).FontSize(14.5).FontWeight(600).TextColor(pal.Text).SingleLine()
					if strings.TrimSpace(item.Excerpt) != "" {
						ui.Text(c, truncateRunes(item.Excerpt, 78)).FontSize(12).TextColor(pal.TextSecondary)
					}
					// Up to 3 custom properties
					limit := min(len(props), 3)
					for pi := 0; pi < limit; pi++ {
						def := props[pi]
						val := formatPropertyCellValue(def, valMap[item.ID][def.ID])
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, def.Name).FontSize(11).TextColor(pal.TextTertiary).Width(68).SingleLine()
							ui.Text(c, val).FontSize(11.5).TextColor(pal.TextSecondary).Grow(1).SingleLine()
						})
					}
					ui.Spacer(c)
					ui.Text(c, formatRelativeTime(item.UpdatedAt)).FontSize(10.5).TextColor(pal.TextTertiary)
				})
				if card.Clicked() {
					a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: item.ID})
				}
			}
		})
	})
}

func (a *App) renderDatabaseSchemaModal(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	if !a.dbSchemaOpen || snap.Database == nil {
		return
	}
	dbID := snap.Database.ID

	var props []model.PropertyDefinition
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID {
			continue
		}
		if p.DatabaseID == nil || *p.DatabaseID == dbID {
			props = append(props, p)
		}
	}

	feedback.Modal(c.Key("db-schema-modal"), &a.dbSchemaOpen, feedback.ModalProps{
		Title:    "管理数据表属性 Schema",
		Width:    560,
		NoFooter: true,
	}, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			// Existing properties
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, fmt.Sprintf("现有属性 (%d)", len(props))).FontSize(12).FontWeight(600).TextColor(pal.TextTertiary)
				if len(props) == 0 {
					ui.Text(c, "尚未定义自定义属性，请在下方新增。").FontSize(12.5).TextColor(pal.TextTertiary)
				}
				for _, prop := range props {
					p := prop
					ui.Row(c).Key("db-schema-row-"+p.ID).
						FillWidth().
						Padding(7, 10).
						Radius(8).
						Gap(8).
						AlignItems(ui.Center).
						Background(pal.BgSubtle).
						Border(0.5, pal.Border).
						Children(func() {
							ui.Text(c, p.Name).FontSize(13).FontWeight(500).TextColor(pal.Text).Grow(1).SingleLine()
							typeLbl := databasePropertyTypeLabels[p.Type]
							if typeLbl == "" {
								typeLbl = p.Type
							}
							display.Tag(c, typeLbl, display.TagProps{Variant: display.TagFilled, Size: lobetheme.Small})
							if action.ActionIcon(c.Key("db-prop-del-"+p.ID), lucide.Trash2(), action.ActionIconProps{
								Size:   lobetheme.Small,
								Danger: true,
								Title:  "删除属性",
							}).Clicked() {
								a.deleteDatabaseProperty(p.ID)
							}
						})
				}
			})

			ui.Box(c).FillWidth().Height(0.5).Background(pal.BorderSubtle)

			// Add new property form
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, "新增属性").FontSize(12).FontWeight(600).TextColor(pal.TextTertiary)
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, "属性名").FontSize(11.5).TextColor(pal.TextSecondary)
						field.Input(c.Key("db-np-name"), &a.dbNewPropName, field.InputProps{Placeholder: "例如：状态、优先级、截止日期"})
					})
					ui.Column(c).Width(180).Gap(4).Children(func() {
						ui.Text(c, "属性类型").FontSize(11.5).TextColor(pal.TextSecondary)
						field.Select(c.Key("db-np-type"), &a.dbNewPropType, field.SelectProps{
							Options: []field.SelectOption{
								{Value: "text", Label: "文本 (Text)"},
								{Value: "number", Label: "数字 (Number)"},
								{Value: "select", Label: "单选 (Select)"},
								{Value: "multi_select", Label: "多选 (MultiSelect)"},
								{Value: "date", Label: "日期 (Date)"},
								{Value: "checkbox", Label: "复选框 (Checkbox)"},
								{Value: "url", Label: "链接 (URL)"},
							},
						})
					})
				})

				if a.dbNewPropType == "select" || a.dbNewPropType == "multi_select" {
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						ui.Text(c, "选项（逗号分隔）").FontSize(11.5).TextColor(pal.TextSecondary)
						field.Input(c.Key("db-np-opts"), &a.dbNewPropOptions, field.InputProps{Placeholder: "待办, 进行中, 已完成"})
					})
				}

				ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
					if action.Button(c.Key("db-np-add"), "+ 添加属性", action.ButtonProps{
						Variant: action.Primary,
						Size:    lobetheme.Small,
					}).Clicked() {
						a.createDatabaseProperty(dbID)
					}
				})
			})
		})
	})
}

func (a *App) createDatabaseProperty(dbID string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	name := strings.TrimSpace(a.dbNewPropName)
	if name == "" {
		a.pushToast(feedback.ToastProps{Title: "请输入属性名称", Type: feedback.ToastWarning})
		return
	}
	var cfgJSON json.RawMessage
	if a.dbNewPropType == "select" || a.dbNewPropType == "multi_select" {
		opts := make(map[string]noteops.PropertyOption)
		colors := []string{"blue", "emerald", "amber", "rose", "violet", "teal"}
		idx := 0
		for _, raw := range strings.Split(a.dbNewPropOptions, ",") {
			lbl := strings.TrimSpace(raw)
			if lbl == "" {
				continue
			}
			id := fmt.Sprintf("opt_%d", idx+1)
			opts[id] = noteops.PropertyOption{
				ID:    id,
				Label: lbl,
				Color: colors[idx%len(colors)],
				Order: fmt.Sprintf("a%d", idx),
			}
			idx++
		}
		if len(opts) > 0 {
			cfgJSON, _ = json.Marshal(noteops.PropertyConfig{Options: opts})
		}
	}

	_, err := ops.CreateProperty(context.Background(), noteops.CreatePropertyInput{
		DatabaseID: &dbID,
		Name:       name,
		Type:       a.dbNewPropType,
		ConfigJSON: cfgJSON,
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "创建属性失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	a.dbNewPropName = ""
	a.dbNewPropOptions = ""
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "属性已添加", Description: name, Type: feedback.ToastSuccess})
}

func (a *App) deleteDatabaseProperty(propID string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if err := ops.DeleteProperty(context.Background(), propID, false); err != nil {
		a.pushToast(feedback.ToastProps{Title: "删除属性失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "属性已删除", Type: feedback.ToastInfo})
}

func (a *App) setDatabaseEnabled(enable bool) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if enable {
		if _, err := ops.EnableDatabase(context.Background(), noteops.EnableDatabaseInput{
			Name: model.SysDefaultDatabaseName,
		}); err != nil {
			a.pushToast(feedback.ToastProps{Title: "开启数据表失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		_ = a.st.Refresh(context.Background())
		a.pushToast(feedback.ToastProps{Title: "已开启单数据库", Type: feedback.ToastSuccess})
	} else {
		if _, err := ops.DisableDatabase(context.Background()); err != nil {
			a.pushToast(feedback.ToastProps{Title: "关闭数据表失败", Description: err.Error(), Type: feedback.ToastError})
			return
		}
		_ = a.st.Refresh(context.Background())
		if a.st.History().Current().Kind == state.NavDatabase {
			a.NavigateTo(state.NavTarget{Kind: state.NavHome})
		}
		a.pushToast(feedback.ToastProps{Title: "已关闭单数据库", Type: feedback.ToastInfo})
	}
}

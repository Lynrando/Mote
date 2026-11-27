package whiteboard

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

type dockToolSpec struct {
	tool     Tool
	label    string
	shortcut string
	icon     string
	sepAfter bool
}

// dockTools defines the top-centered Quiet.md board toolbar in canonical order.
// Every icon name resolves to a verified embedded ISC Lucide SVG in internal/assets.
var dockTools = []dockToolSpec{
	{tool: ToolHand, label: "抓手", shortcut: "H", icon: "hand"},
	{tool: ToolSelect, label: "选择", shortcut: "V", icon: "mouse-pointer-2", sepAfter: true},
	{tool: ToolRect, label: "矩形", shortcut: "R", icon: "square"},
	{tool: ToolDiamond, label: "菱形", shortcut: "D", icon: "diamond"},
	{tool: ToolEllipse, label: "椭圆", shortcut: "O", icon: "circle"},
	{tool: ToolArrow, label: "智能箭头", shortcut: "A", icon: "arrow-right"},
	{tool: ToolLine, label: "线条", shortcut: "L", icon: "minus"},
	{tool: ToolPen, label: "压感画笔", shortcut: "P", icon: "pencil"},
	{tool: ToolText, label: "文本", shortcut: "T", icon: "type"},
	{tool: ToolSticky, label: "便签", shortcut: "S", icon: "sticky-note"},
	{tool: ToolFrame, label: "画框", shortcut: "F", icon: "frame", sepAfter: true},
	{tool: ToolImage, label: "图片", shortcut: "I", icon: "image"},
	{tool: ToolNoteCard, label: "附加笔记", shortcut: "N", icon: "file-text"},
	{tool: ToolEraser, label: "橡皮擦", shortcut: "E", icon: "eraser"},
}

// contextMenuState tracks right-click menu coordinates and optional target element.
type contextMenuState struct {
	open      bool
	screenPt  Point
	worldPt   Point
	elementID string // empty when right-clicking blank canvas
}

func (cv *Canvas) openContextMenu(screenPt Point, elementID string) {
	cv.commitInlineEdit()
	cv.noteCardMenuID = ""
	cv.ctxMenu = contextMenuState{
		open:      true,
		screenPt:  screenPt,
		worldPt:   ScreenToWorld(screenPt, cv.scene.Viewport),
		elementID: elementID,
	}
}

func (cv *Canvas) closeContextMenu() {
	cv.ctxMenu.open = false
}

// blockCanvasScroll stops wheel/pinch events over floating chrome from panning or zooming
// the canvas underneath while keeping normal clicks routed to child controls.
func blockCanvasScroll(el ui.Element) ui.Element {
	return el.OnClick(func() {}).HandleInput(func(ev ui.InputEvent) bool {
		return ev.Kind == ui.InputScroll || ev.Kind == ui.InputZoom
	})
}

// renderToolbar renders the top-centered Quiet.md floating design.Toolbar.
// Outer centering wrapper uses PassThrough so margins stay interactive on canvas,
// while the toolbar itself is an opaque sibling blocking clicks from leaking to canvas.
func (cv *Canvas) renderToolbar(c *ui.Context, readOnly bool) {
	if readOnly {
		return
	}

	wrapper := ui.Row(c).Key("wb-toolbar-wrap").
		Absolute().
		Top(12).
		Left(0).
		Right(0).
		Justify(ui.Center).
		PassThrough().
		ZIndex(30)

	wrapper.Children(func() {
		tb := design.NewToolbar("wb-toolbar").Render(c, func(c *ui.Context) {
			for _, spec := range dockTools {
				sp := spec
				active := cv.tool == sp.tool && sp.tool != ToolNoteCard && sp.tool != ToolImage
				if sp.tool == ToolNoteCard && cv.picker.open {
					active = true
				}
				btnLabel := fmt.Sprintf("%s (%s)", sp.label, sp.shortcut)

				design.NewToggle("wb-tool-" + string(sp.tool)).
					Icon(sp.icon).
					Pressed(active).
					Tooltip(btnLabel).
					OnClick(func() {
						cv.closeContextMenu()
						cv.noteCardMenuID = ""
						cv.commitInlineEdit()
						switch sp.tool {
						case ToolNoteCard:
							cv.OpenNotePicker()
						case ToolImage:
							cv.triggerImageInsert()
						default:
							cv.tool = sp.tool
						}
					}).
					Render(c).
					Label(btnLabel)

				if sp.sepAfter {
					design.ButtonGroupSeparator(c)
				}
			}
		})
		blockCanvasScroll(tb)
	})
}

func propSection(c *ui.Context, title string, contentFn func(c *ui.Context)) {
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		design.Label(c, title).
			FontSize(design.TextXS).
			FixedLineHeight(design.TextXSLine).
			TextColor(design.ColorMutedForeground())
		if contentFn != nil {
			contentFn(c)
		}
	})
}

// renderPropertiesPanel renders the left-side floating Quiet.md properties design.Popover
// (padded, width 208, ShadowPopover) whenever a creation tool or canvas element is active.
func (cv *Canvas) renderPropertiesPanel(c *ui.Context, pal BoardPalette, readOnly bool) {
	if readOnly {
		return
	}
	selectedElems := cv.selectedElements()
	showForTool := isStyleCreationTool(cv.tool)
	if len(selectedElems) == 0 && !showForTool {
		return
	}

	hasSticky := cv.tool == ToolSticky
	hasConnector := cv.tool == ToolArrow || cv.tool == ToolLine
	hasRect := cv.tool == ToolRect
	hasNoteCard := false
	onlyPenOrText := len(selectedElems) > 0
	allLocked := len(selectedElems) > 0
	var singleNoteCard *Element

	for i := range selectedElems {
		el := selectedElems[i]
		if !el.Locked {
			allLocked = false
		}
		if el.Type != ElementPen && el.Type != ElementText {
			onlyPenOrText = false
		}
		switch el.Type {
		case ElementSticky:
			hasSticky = true
		case ElementArrow, ElementLine:
			hasConnector = true
		case ElementRect:
			hasRect = true
		case ElementNoteCard:
			hasNoteCard = true
			if len(selectedElems) == 1 {
				cp := el
				singleNoteCard = &cp
			}
		}
	}

	curStrokeToken := cv.defaultStroke
	curFillToken := cv.defaultFill
	curStickyTone := cv.defaultTone
	curStrokeWidth := cv.defaultStrokeWidth
	curStrokeStyle := cv.defaultStrokeStyle
	curRouting := cv.defaultRouting
	curOpacity := cv.defaultOpacity
	curCornerRadius := cv.defaultCornerRadius
	curStartHead := ArrowheadNone
	curEndHead := ArrowheadArrow
	if cv.tool == ToolLine {
		curEndHead = ArrowheadNone
	}

	if len(selectedElems) > 0 {
		first := selectedElems[0]
		curStrokeToken = first.StrokeColor
		curFillToken = first.FillColor
		if first.Type == ElementSticky {
			curStickyTone = normalizeStickyTone(first.Tone)
		}
		curStrokeWidth = first.StrokeWidth
		curStrokeStyle = first.StrokeStyle
		if first.Type == ElementArrow || first.Type == ElementLine {
			curRouting = first.Routing
			curStartHead = first.StartArrowhead
			curEndHead = first.EndArrowhead
		}
		if first.Type == ElementRect {
			if first.CornerRadius != nil {
				curCornerRadius = *first.CornerRadius
			} else {
				curCornerRadius = 12
			}
		}
		curOpacity = first.Opacity
	}

	showStrokeColor := !hasSticky && !hasNoteCard
	showFillColor := !hasSticky && !hasNoteCard && !hasConnector && !onlyPenOrText && cv.tool != ToolPen && cv.tool != ToolText
	showStrokeStyle := !hasSticky && !hasNoteCard && !onlyPenOrText && cv.tool != ToolPen && cv.tool != ToolText

	maxH := float32(520)
	if cv.canvasH > 0 {
		maxH = max(180, cv.canvasH-136)
	}

	panel := design.NewPopover("wb-props-panel").
		Padded().
		Width(208).
		Fit(maxH).
		Render(c, func(c *ui.Context) {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				// 1. Sticky 5-tone palette
				if hasSticky {
					propSection(c, "便签颜色", func(c *ui.Context) {
						ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
							for _, name := range StickyToneOrder {
								toneName := name
								tc := pal.StickyTone(toneName)
								selected := curStickyTone == StickyTone(toneName)
								title := "便签·" + tc.Label
								design.Swatch(c, "wb-swatch-sticky-"+toneName, tc.Bg, 24, selected, func() {
									cv.applyStickyTone(StickyTone(toneName))
								}, nil).Label(title).Tooltip(title)
							}
						})
					})
				}

				// 2. Stroke color grid (single balanced row of 7 swatches)
				if showStrokeColor {
					curStrokeCol := ResolveStrokeColor(pal, curStrokeToken)
					propSection(c, "描边", func(c *ui.Context) {
						ui.Row(c).FillWidth().Wrap().Gap(5).Children(func() {
							for _, sw := range pal.Strokes {
								swatch := sw
								selected := strings.EqualFold(curStrokeToken, swatch.Name) || swatch.Color == curStrokeCol
								title := "描边·" + swatch.Label
								design.Swatch(c, "wb-swatch-stroke-"+swatch.Name, swatch.Color, 20, selected, func() {
									cv.applyStrokeColor(swatch.Name)
								}, nil).Label(title).Tooltip(title)
							}
						})
					})
				}

				// 3. Fill color grid (2 symmetric rows of 4 swatches)
				if showFillColor {
					curFillCol := ResolveFillColor(pal, curFillToken)
					propSection(c, "填充", func(c *ui.Context) {
						renderFillRow := func(items []ColorSwatch) {
							ui.Row(c).FillWidth().Gap(6).Children(func() {
								for _, sw := range items {
									swatch := sw
									selected := strings.EqualFold(curFillToken, swatch.Name) || swatch.Color == curFillCol
									title := "填充·" + swatch.Label
									var childFn func(c *ui.Context)
									bg := swatch.Color
									if swatch.Name == "transparent" {
										bg = design.ColorBackground()
										childFn = func(c *ui.Context) {
											design.Icon(c, "swatch-none", 12, design.ColorMutedForeground())
										}
									}
									design.Swatch(c, "wb-swatch-fill-"+swatch.Name, bg, 22, selected, func() {
										cv.applyFillColor(swatch.Name)
									}, childFn).Label(title).Tooltip(title)
								}
							})
						}
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							if len(pal.Fills) > 4 {
								renderFillRow(pal.Fills[:4])
								renderFillRow(pal.Fills[4:])
							} else {
								renderFillRow(pal.Fills)
							}
						})
					})
				}

				// 4. Stroke width presets (ButtonGroup of outline Toggles)
				if showStrokeColor {
					propSection(c, "描边宽度", func(c *ui.Context) {
						presets := []struct {
							id    string
							label string
							tip   string
							val   float64
						}{
							{"thin", "细", "细 (1px)", 1},
							{"med", "中", "标准 (2px)", 2},
							{"bold", "粗", "粗 (4px)", 4},
							{"xl", "特粗", "特粗 (8px)", 8},
						}
						bg := design.NewButtonGroup("wb-prop-stroke-width")
						for _, pr := range presets {
							p := pr
							pressed := math.Abs(curStrokeWidth-p.val) < 0.75 ||
								(p.val == 8 && curStrokeWidth >= 6) ||
								(p.val == 4 && curStrokeWidth >= 3 && curStrokeWidth < 6)
							bg.Toggle(design.NewToggle("wb-sw-" + p.id).
								Outline().
								Label(p.label).
								Pressed(pressed).
								Tooltip(p.tip).
								OnClick(func() {
									cv.applyStrokeWidth(p.val)
								}))
						}
						bg.Render(c)
					})
				}

				// 5. Stroke style (solid / dashed)
				if showStrokeStyle {
					propSection(c, "线条样式", func(c *ui.Context) {
						design.NewButtonGroup("wb-prop-stroke-style").
							Toggle(design.NewToggle("wb-ss-solid").
								Outline().
								Label("实线").
								Pressed(curStrokeStyle != StrokeDashed).
								OnClick(func() { cv.applyStrokeStyle(StrokeSolid) })).
							Toggle(design.NewToggle("wb-ss-dashed").
								Outline().
								Label("虚线").
								Pressed(curStrokeStyle == StrokeDashed).
								OnClick(func() { cv.applyStrokeStyle(StrokeDashed) })).
							Render(c)
					})
				}

				// 6. Edge style for rectangles (sharp / rounded)
				if hasRect {
					propSection(c, "边角", func(c *ui.Context) {
						design.NewButtonGroup("wb-prop-edge-style").
							Toggle(design.NewToggle("wb-edge-sharp").
								Outline().
								Label("直角").
								Pressed(curCornerRadius < 1).
								OnClick(func() { cv.applyCornerRadius(0) })).
							Toggle(design.NewToggle("wb-edge-round").
								Outline().
								Label("圆角").
								Pressed(curCornerRadius >= 1).
								OnClick(func() { cv.applyCornerRadius(12) })).
							Render(c)
					})
				}

				// 7. Connector routing & arrowheads
				if hasConnector {
					propSection(c, "连线风格", func(c *ui.Context) {
						design.NewButtonGroup("wb-prop-routing").
							Toggle(design.NewToggle("wb-route-straight").
								Outline().
								Label("直线").
								Pressed(curRouting != RoutingCurved).
								OnClick(func() { cv.applyConnectorRouting(RoutingStraight) })).
							Toggle(design.NewToggle("wb-route-curved").
								Outline().
								Label("曲线").
								Pressed(curRouting == RoutingCurved).
								OnClick(func() { cv.applyConnectorRouting(RoutingCurved) })).
							Render(c)
					})

					propSection(c, "箭头端点", func(c *ui.Context) {
						noneOn := curStartHead == ArrowheadNone && curEndHead == ArrowheadNone
						bothOn := curStartHead == ArrowheadArrow && curEndHead == ArrowheadArrow
						singleOn := !noneOn && !bothOn
						design.NewButtonGroup("wb-prop-arrowheads").
							Toggle(design.NewToggle("wb-head-none").
								Outline().
								Label("无").
								Pressed(noneOn).
								OnClick(func() { cv.applyConnectorArrowheads(ArrowheadNone, ArrowheadNone) })).
							Toggle(design.NewToggle("wb-head-single").
								Outline().
								Label("单向").
								Pressed(singleOn).
								OnClick(func() { cv.applyConnectorArrowheads(ArrowheadNone, ArrowheadArrow) })).
							Toggle(design.NewToggle("wb-head-both").
								Outline().
								Label("双向").
								Pressed(bothOn).
								OnClick(func() { cv.applyConnectorArrowheads(ArrowheadArrow, ArrowheadArrow) })).
							Render(c)
					})
				}

				// 8. NoteCard display mode & quick actions
				if singleNoteCard != nil {
					ncID := singleNoteCard.ID
					ncNoteID := singleNoteCard.NoteID
					isExpanded := singleNoteCard.DisplayMode == NoteCardExpanded
					propSection(c, "笔记卡片", func(c *ui.Context) {
						design.NewButtonGroup("wb-prop-nc-mode").
							Toggle(design.NewToggle("wb-nc-compact").
								Outline().
								Label("摘要卡").
								Pressed(!isExpanded).
								OnClick(func() {
									if isExpanded {
										cv.toggleNoteCardDisplayMode(ncID)
									}
								})).
							Toggle(design.NewToggle("wb-nc-expanded").
								Outline().
								Label("展开").
								Pressed(isExpanded).
								OnClick(func() {
									if !isExpanded {
										cv.toggleNoteCardDisplayMode(ncID)
									}
								})).
							Render(c)

						ui.Row(c).FillWidth().Gap(6).Children(func() {
							if cv.deps.OpenNote != nil {
								design.OutlineButton("wb-prop-nc-open").
									Size(design.ButtonSm).
									Icon("external-link").
									Label("打开").
									Tooltip("全屏打开笔记").
									OnClick(func() { cv.deps.OpenNote(ncNoteID) }).
									Render(c)
							}
							design.OutlineButton("wb-prop-nc-detach").
								Size(design.ButtonSm).
								Icon("unlink").
								Label("移除").
								Tooltip("从画板移除此笔记卡").
								OnClick(func() { cv.detachNoteCard(ncID) }).
								Render(c)
						})
					})
				}

				// 9. Opacity slider
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						design.Label(c, "透明度").
							FontSize(design.TextXS).
							FixedLineHeight(design.TextXSLine).
							TextColor(design.ColorMutedForeground())
						ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(curOpacity*100)))).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							FixedLineHeight(design.TextXSLine).
							TextColor(design.ColorMutedForeground())
					})
					design.Slider(c, "wb-prop-opacity", float32(curOpacity),
						design.WithSliderStep(0.05),
						design.WithSliderOnChange(func(v float32) {
							cv.applyOpacity(clampFloat(float64(v), 0.10, 1.0))
						}),
					)
				})

				// 10. Layer & Element actions (front / back / duplicate / lock / delete)
				if len(selectedElems) > 0 {
					design.Separator(c)
					propSection(c, "操作", func(c *ui.Context) {
						lockIcon := "lock-open"
						lockLabel := "锁定"
						if allLocked {
							lockIcon = "lock"
							lockLabel = "解锁"
						}
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.NewButtonGroup("wb-prop-actions").
								Button(design.OutlineButton("wb-prop-front").
									Size(design.ButtonSm).
									Icon("arrow-up").
									Tooltip("置于顶层").
									OnClick(cv.bringSelectedToFront)).
								Button(design.OutlineButton("wb-prop-back").
									Size(design.ButtonSm).
									Icon("arrow-down").
									Tooltip("置于底层").
									OnClick(cv.sendSelectedToBack)).
								Button(design.OutlineButton("wb-prop-dup").
									Size(design.ButtonSm).
									Icon("copy").
									Tooltip("创建副本 (⌘D)").
									OnClick(cv.duplicateSelected)).
								Button(design.OutlineButton("wb-prop-lock").
									Size(design.ButtonSm).
									Icon(lockIcon).
									Selected(allLocked).
									Tooltip(lockLabel + " (⌘⇧L)").
									OnClick(cv.toggleLockSelected)).
								Button(design.OutlineButton("wb-prop-del").
									Size(design.ButtonSm).
									Icon("trash-2").
									Tooltip("删除 (⌫)").
									OnClick(cv.deleteSelected)).
								Render(c)
						})
					})
				}
			})
		})

	blockCanvasScroll(panel.Absolute().Left(12).Top(64).ZIndex(30))
}

// renderBottomControls renders the bottom-left floating Zoom + Undo/Redo design.Toolbars.
func (cv *Canvas) renderBottomControls(c *ui.Context, readOnly bool) {
	ui.Row(c).Key("wb-bottom-left").
		Absolute().
		Left(12).
		Bottom(12).
		Gap(8).
		AlignItems(ui.Center).
		ZIndex(30).
		Children(func() {
			zoomBar := design.NewToolbar("wb-zoom-toolbar").Render(c, func(c *ui.Context) {
				design.GhostButton("wb-zoom-out").
					Size(design.ButtonSm).
					Icon("minus").
					Tooltip("缩小 (⌘-)").
					OnClick(cv.ZoomOut).
					Render(c).
					Label("缩小")

				design.GhostButton("wb-zoom-reset").
					Size(design.ButtonSm).
					Width(58).
					PaddingX(4).
					Label(fmt.Sprintf("%d%%", cv.ZoomPercent())).
					Tooltip("重置缩放 100% (⌘0)").
					OnClick(cv.ResetZoom).
					Render(c)

				design.GhostButton("wb-zoom-in").
					Size(design.ButtonSm).
					Icon("plus").
					Tooltip("放大 (⌘+)").
					OnClick(cv.ZoomIn).
					Render(c).
					Label("放大")

				design.ButtonGroupSeparator(c)

				design.GhostButton("wb-zoom-fit").
					Size(design.ButtonSm).
					Icon("maximize").
					Tooltip("适应画布 (⇧1)").
					OnClick(cv.ZoomFit).
					Render(c).
					Label("适应画布")

				design.GhostButton("wb-grid-snap").
					Size(design.ButtonSm).
					Icon("layout-grid").
					Selected(cv.gridSnap).
					Tooltip("16px 网格吸附").
					OnClick(func() { cv.gridSnap = !cv.gridSnap }).
					Render(c).
					Label("网格吸附")
			})
			blockCanvasScroll(zoomBar)

			if !readOnly {
				histBar := design.NewToolbar("wb-history-toolbar").Render(c, func(c *ui.Context) {
					design.GhostButton("wb-undo").
						Size(design.ButtonSm).
						Icon("undo").
						Disabled(!cv.CanUndo()).
						Tooltip("撤销 (⌘Z)").
						OnClick(cv.Undo).
						Render(c).
						Label("撤销")

					design.GhostButton("wb-redo").
						Size(design.ButtonSm).
						Icon("redo").
						Disabled(!cv.CanRedo()).
						Tooltip("重做 (⌘⇧Z)").
						OnClick(cv.Redo).
						Render(c).
						Label("重做")
				})
				blockCanvasScroll(histBar)
			}
		})
}

// renderHelpControls renders the bottom-right subtle hint + "?" help design.Toolbar.
func (cv *Canvas) renderHelpControls(c *ui.Context) {
	hint := cv.subtleCanvasHint()
	ui.Row(c).Key("wb-bottom-right").
		Absolute().
		Right(12).
		Bottom(12).
		AlignItems(ui.Center).
		ZIndex(30).
		Children(func() {
			helpBar := design.NewToolbar("wb-help-toolbar").Render(c, func(c *ui.Context) {
				if hint != "" {
					ui.Text(c, hint).
						SingleLine().
						Padding(0, 8).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						FixedLineHeight(design.TextXSLine).
						TextColor(design.ColorMutedForeground())
					design.ButtonGroupSeparator(c)
				}
				design.GhostButton("wb-help-btn").
					Size(design.ButtonSm).
					Icon("circle-help").
					Selected(cv.helpOpen).
					Tooltip("快捷键与帮助 (?)").
					OnClick(func() {
						cv.closeContextMenu()
						cv.helpOpen = !cv.helpOpen
					}).
					Render(c).
					Label("快捷键帮助")
			})
			blockCanvasScroll(helpBar)
		})
}

func (cv *Canvas) subtleCanvasHint() string {
	switch cv.tool {
	case ToolHand:
		return "拖动画布平移 · 滚轮缩放"
	case ToolEraser:
		return "点击或拖过元素即可擦除"
	case ToolArrow, ToolLine:
		return "靠近元素边缘自动磁吸绑定"
	case ToolPen:
		return "支持压感画笔与平滑墨迹"
	case ToolText:
		return "点击画布任意位置输入文字"
	default:
		return "空格平移 · 双击编辑 · N 附加笔记"
	}
}

type helpShortcutRow struct {
	label  string
	chords [][]string
}

func renderHelpCardGroup(c *ui.Context, id, caption string, rows []helpShortcutRow) {
	dark := theme.Dark()
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		design.Label(c, caption).
			FontSize(design.TextXS).
			FixedLineHeight(design.TextXSLine).
			TextColor(design.ColorMutedForeground())

		design.Card(c, id, func(c *ui.Context) {
			for i, row := range rows {
				ui.Row(c).
					FillWidth().
					MinHeight(34).
					Padding(6, 12).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Gap(8).
					Children(func() {
						ui.Text(c, row.label).
							SingleLine().
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(design.TextSM).
							FixedLineHeight(design.TextSMLine).
							TextColor(design.ColorForeground())

						ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
							for ci, chord := range row.chords {
								if ci > 0 {
									ui.Text(c, "/").
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorMutedForeground())
								}
								for _, k := range chord {
									kbd := design.Kbd(c, k)
									if dark {
										kbd.Background(design.ColorAccent()).Border(0.5, design.ColorBorder())
									}
								}
							}
						})
					})
				if i+1 < len(rows) {
					design.Separator(c)
				}
			}
		}).FillWidth()
	})
}

// renderHelpDialog renders the Quiet.md keyboard shortcut help modal using
// design.Scrim + design.NewDialog + design.Card + design.Separator + design.Kbd.
func (cv *Canvas) renderHelpDialog(c *ui.Context) {
	if !cv.helpOpen {
		return
	}
	closeHelp := func() {
		cv.helpOpen = false
	}

	toolRows := []helpShortcutRow{
		{label: "选择 / 抓手", chords: [][]string{{"V"}, {"H"}}},
		{label: "矩形 / 菱形 / 椭圆", chords: [][]string{{"R"}, {"D"}, {"O"}}},
		{label: "智能箭头 / 线条", chords: [][]string{{"A"}, {"L"}}},
		{label: "压感画笔 / 文本 / 便签", chords: [][]string{{"P"}, {"T"}, {"S"}}},
		{label: "画框 / 图片 / 橡皮擦", chords: [][]string{{"F"}, {"I"}, {"E"}}},
		{label: "附加笔记卡片", chords: [][]string{{"N"}}},
	}
	viewRows := []helpShortcutRow{
		{label: "放大 / 缩小", chords: [][]string{{"⌘", "+"}, {"⌘", "-"}}},
		{label: "重置 100% 缩放", chords: [][]string{{"⌘", "0"}}},
		{label: "适应全部元素", chords: [][]string{{"⇧", "1"}}},
		{label: "临时抓手平移", chords: [][]string{{"Space", "拖动"}}},
	}
	editRows := []helpShortcutRow{
		{label: "撤销 / 重做", chords: [][]string{{"⌘", "Z"}, {"⌘", "⇧", "Z"}}},
		{label: "创建副本", chords: [][]string{{"⌘", "D"}}},
		{label: "复制 / 粘贴 / 全选", chords: [][]string{{"⌘", "C"}, {"V"}, {"A"}}},
		{label: "锁定 / 解锁选中", chords: [][]string{{"⌘", "⇧", "L"}}},
		{label: "删除选中元素", chords: [][]string{{"⌫"}}},
		{label: "打开 / 关闭帮助", chords: [][]string{{"?"}}},
	}

	dark := theme.Dark()
	ui.Overlay(c, func() {
		theme.WithDark(dark, func() {
			design.Scrim(c, "wb-help-scrim", closeHelp, func(c *ui.Context) {
				design.NewDialog("wb-help-dialog").
					Title("画板快捷键").
					Description("常用绘图工具、画布缩放与笔记卡片操作快捷键").
					Width(660).
					Closable(closeHelp).
					OnEscape(closeHelp).
					Footer(func(c *ui.Context) {
						ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
							design.PrimaryButton("wb-help-close-ok").
								Size(design.ButtonSm).
								Label("知道了").
								OnClick(closeHelp).
								Render(c)
						})
					}).
					Render(c, func(c *ui.Context) {
						scroll := ui.Scroll(c).FillWidth().MaxHeight(420)
						design.ApplyScrollbar(scroll, design.GeoOf().CardR)
						scroll.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(16).Children(func() {
								ui.Column(c).Grow(1).MinWidth(0).Gap(16).Children(func() {
									renderHelpCardGroup(c, "wb-help-tools", "工具", toolRows)
									renderHelpCardGroup(c, "wb-help-view", "画布与视图", viewRows)
								})
								ui.Column(c).Grow(1).MinWidth(0).Gap(16).Children(func() {
									renderHelpCardGroup(c, "wb-help-edit", "编辑与操作", editRows)
								})
							})
						})
					})
			})
		})
	})
}

// renderContextMenu renders the right-click menu (blank canvas or element) using
// design.NewPopover().Menu() + design.MenuItem + design.MenuSeparator.
func (cv *Canvas) renderContextMenu(c *ui.Context, readOnly bool) {
	if !cv.ctxMenu.open {
		return
	}

	type menuRow struct {
		key      string
		label    string
		hotkey   string
		icon     string
		danger   bool
		divider  bool
		disabled bool
		action   func()
	}

	var rows []menuRow
	if cv.ctxMenu.elementID == "" {
		pt := cv.ctxMenu.worldPt
		rows = []menuRow{
			{
				key:      "attach-note",
				label:    "附加已有笔记到此处…",
				hotkey:   "N",
				icon:     "file-text",
				disabled: readOnly,
				action: func() {
					cv.openNotePickerAt(&pt)
				},
			},
			{
				key:      "create-note",
				label:    "新建笔记并附加到此处",
				icon:     "plus",
				disabled: readOnly || cv.deps.CreateNoteForAttach == nil,
				action: func() {
					cv.createAndAttachNote("新建笔记", &pt)
				},
			},
			{divider: true},
			{
				key:      "paste",
				label:    "粘贴",
				hotkey:   "⌘V",
				icon:     "clipboard",
				disabled: readOnly || len(cv.clipboard) == 0,
				action: func() {
					cv.pasteAt(&pt)
				},
			},
			{
				key:    "fit",
				label:  "适应画布",
				hotkey: "⇧1",
				icon:   "maximize",
				action: func() {
					cv.ZoomFit()
				},
			},
		}
	} else {
		targetID := cv.ctxMenu.elementID
		idx := cv.findElementIndex(targetID)
		isLocked := false
		if idx >= 0 {
			el := cv.scene.Elements[idx]
			isLocked = el.Locked
			if el.Type == ElementNoteCard {
				toggleLabel := "展开实时编辑"
				toggleIcon := "maximize"
				if el.DisplayMode == NoteCardExpanded {
					toggleLabel = "收起为摘要卡"
					toggleIcon = "minimize"
				}
				rows = append(rows, menuRow{
					key:      "toggle-notecard",
					label:    toggleLabel,
					icon:     toggleIcon,
					disabled: readOnly || isLocked,
					action: func() {
						cv.toggleNoteCardDisplayMode(targetID)
					},
				})
				if cv.deps.OpenNote != nil {
					noteID := el.NoteID
					rows = append(rows, menuRow{
						key:   "open-note",
						label: "全屏打开笔记",
						icon:  "external-link",
						action: func() {
							cv.deps.OpenNote(noteID)
						},
					})
				}
				rows = append(rows, menuRow{
					key:      "detach-notecard",
					label:    "从画板移除",
					icon:     "unlink",
					danger:   true,
					disabled: readOnly || isLocked,
					action: func() {
						cv.detachNoteCard(targetID)
					},
				})
				rows = append(rows, menuRow{divider: true})
			}
		}

		lockLabel := "锁定"
		lockIcon := "lock"
		if isLocked {
			lockLabel = "解锁"
			lockIcon = "lock-open"
		}

		rows = append(rows,
			menuRow{
				key:      "duplicate",
				label:    "创建副本",
				hotkey:   "⌘D",
				icon:     "copy",
				disabled: readOnly,
				action: func() {
					cv.duplicateSelected()
				},
			},
			menuRow{
				key:      "front",
				label:    "置于顶层",
				icon:     "arrow-up",
				disabled: readOnly,
				action: func() {
					cv.bringSelectedToFront()
				},
			},
			menuRow{
				key:      "back",
				label:    "置于底层",
				icon:     "arrow-down",
				disabled: readOnly,
				action: func() {
					cv.sendSelectedToBack()
				},
			},
			menuRow{
				key:      "lock",
				label:    lockLabel,
				hotkey:   "⌘⇧L",
				icon:     lockIcon,
				disabled: readOnly,
				action: func() {
					cv.toggleLockSelected()
				},
			},
			menuRow{divider: true},
			menuRow{
				key:      "delete",
				label:    "删除",
				hotkey:   "⌫",
				icon:     "trash-2",
				danger:   true,
				disabled: readOnly || isLocked,
				action: func() {
					cv.deleteSelected()
				},
			},
		)
	}

	// Clamp menu coordinates inside canvas container so it never clips off-screen.
	menuW := design.MenuWSM
	menuH := float32(len(rows)*34 + 12)
	mx := float32(cv.ctxMenu.screenPt.X)
	my := float32(cv.ctxMenu.screenPt.Y)
	if cv.canvasW > 0 && mx+menuW > cv.canvasW-design.MenuEdge {
		mx = max(design.MenuEdge, cv.canvasW-menuW-design.MenuEdge)
	}
	if cv.canvasH > 0 && my+menuH > cv.canvasH-design.MenuEdge {
		my = max(design.MenuEdge, cv.canvasH-menuH-design.MenuEdge)
	}

	// Backdrop intercepts clicks outside menu without leaking to canvas.
	ui.Box(c).Key("wb-ctx-backdrop").
		Absolute().
		Left(0).Top(0).Right(0).Bottom(0).
		ZIndex(40).
		HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown {
				cv.closeContextMenu()
				return true
			}
			if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
				cv.closeContextMenu()
				return true
			}
			return false
		})

	pop := design.NewPopover("wb-ctx-menu").
		Menu().
		Width(menuW).
		Render(c, func(c *ui.Context) {
			for idx, r := range rows {
				rowSpec := r
				if rowSpec.divider {
					design.MenuSeparator(c).Key(fmt.Sprintf("ctx-div-%d", idx))
					continue
				}
				mi := design.NewMenuItem("ctx-item-" + rowSpec.key).
					Label(rowSpec.label).
					Disabled(rowSpec.disabled).
					Destructive(rowSpec.danger)
				if rowSpec.icon != "" {
					mi.Icon(rowSpec.icon)
				}
				if rowSpec.hotkey != "" {
					mi.Shortcut(rowSpec.hotkey)
				}
				if !rowSpec.disabled {
					mi.OnClick(func() {
						cv.closeContextMenu()
						if rowSpec.action != nil {
							rowSpec.action()
						}
					})
				}
				mi.Render(c)
			}
		})

	blockCanvasScroll(pop.Absolute().Left(mx).Top(my).ZIndex(45))
}

func isStyleCreationTool(t Tool) bool {
	switch t {
	case ToolPen, ToolRect, ToolEllipse, ToolDiamond, ToolSticky, ToolArrow, ToolLine, ToolText, ToolFrame:
		return true
	default:
		return false
	}
}

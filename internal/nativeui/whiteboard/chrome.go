package whiteboard

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

type dockToolSpec struct {
	tool     Tool
	label    string
	shortcut string
	icon     func() *ui.SVG
}

var dockTools = []dockToolSpec{
	{tool: ToolSelect, label: "选择", shortcut: "V", icon: lucide.MousePointer2},
	{tool: ToolHand, label: "抓手", shortcut: "H", icon: lucide.Hand},
	{tool: ToolPen, label: "压感画笔", shortcut: "P", icon: lucide.PenTool},
	{tool: ToolRect, label: "矩形", shortcut: "R", icon: lucide.Square},
	{tool: ToolEllipse, label: "椭圆", shortcut: "O", icon: lucide.Circle},
	{tool: ToolDiamond, label: "菱形", shortcut: "D", icon: lucide.Diamond},
	{tool: ToolSticky, label: "便签", shortcut: "S", icon: lucide.StickyNote},
	{tool: ToolArrow, label: "智能箭头", shortcut: "A", icon: lucide.ArrowUpRight},
	{tool: ToolText, label: "文本", shortcut: "T", icon: lucide.Type},
	{tool: ToolFrame, label: "画框", shortcut: "F", icon: lucide.Frame},
	{tool: ToolImage, label: "图片", shortcut: "I", icon: lucide.Image},
	{tool: ToolNoteCard, label: "附加笔记", shortcut: "N", icon: lucide.FileText},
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

// renderDock renders the Quiet.md bottom-centered floating tool dock.
// Outer centering container uses PassThrough so margins stay interactive on canvas,
// while the dock pill itself is an opaque sibling blocking clicks from leaking to the canvas.
func (cv *Canvas) renderDock(c *ui.Context, pal theme.Palette, readOnly bool) {
	if readOnly {
		return
	}

	wrapper := ui.Row(c).Key("wb-dock-wrap").
		Absolute().
		Bottom(16).
		Left(0).
		Right(0).
		Justify(ui.Center).
		PassThrough().
		ZIndex(30)

	wrapper.Children(func() {
		pill := ui.Row(c).Key("wb-dock-pill").
			Padding(5, 8).
			Gap(3).
			AlignItems(ui.Center).
			Radius(14).
			Background(pal.BgElevated).
			Border(0.75, pal.BorderStrong)

		if pal.Dark {
			pill.Shadow(0, 6, 24, 0, ui.RGBA(0, 0, 0, 0.45))
		} else {
			pill.Shadow(0, 6, 20, 0, ui.RGBA(15, 23, 42, 0.08))
		}

		pill.Children(func() {
			for i, spec := range dockTools {
				if i == 2 || i == 10 {
					ui.Box(c).Size(1, 22).MarginX(3).Background(pal.BorderSubtle)
				}
				active := cv.tool == spec.tool && spec.tool != ToolNoteCard && spec.tool != ToolImage
				if spec.tool == ToolNoteCard && cv.picker.open {
					active = true
				}

				btnLabel := fmt.Sprintf("%s (%s)", spec.label, spec.shortcut)
				btn := ui.ButtonBase(c.Key("wb-tool-"+string(spec.tool))).
					Label(btnLabel).
					Size(38, 36).
					Radius(9).
					Column().
					AlignItems(ui.Center).
					Justify(ui.Center).
					Gap(1).
					Cursor(ui.CursorPointer)

				if active {
					btn.Background(pal.PrimarySoft).Border(0.75, pal.Primary)
				} else if btn.Hovered() {
					btn.Background(pal.BgHover)
				}

				btn.Children(func() {
					iconColor := pal.TextSecondary
					badgeColor := pal.TextTertiary
					if active {
						iconColor = pal.Primary
						badgeColor = pal.Primary
					}
					ui.Icon(c, spec.icon()).FontSize(16).TextColor(iconColor)
					ui.Text(c, spec.shortcut).FontSize(9).FontWeight(600).TextColor(badgeColor).SingleLine()
				})

				if btn.Clicked() {
					cv.closeContextMenu()
					cv.commitInlineEdit()
					switch spec.tool {
					case ToolNoteCard:
						cv.OpenNotePicker()
					case ToolImage:
						cv.triggerImageInsert()
					default:
						cv.tool = spec.tool
					}
				}
			}
		})
	})
}

// renderPropertyBar renders the top-centered contextual property bar whenever
// one or more elements are selected or a creation tool is active.
func (cv *Canvas) renderPropertyBar(c *ui.Context, pal theme.Palette, readOnly bool) {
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
	hasNoteCard := false
	var singleNoteCard *Element
	for i := range selectedElems {
		switch selectedElems[i].Type {
		case ElementSticky:
			hasSticky = true
		case ElementArrow, ElementLine:
			hasConnector = true
		case ElementNoteCard:
			hasNoteCard = true
			if len(selectedElems) == 1 {
				el := selectedElems[i]
				singleNoteCard = &el
			}
		}
	}

	// Current effective values (from first selected element or active defaults).
	curStrokeToken := cv.defaultStroke
	curFillToken := cv.defaultFill
	curStickyTone := cv.defaultTone
	curStrokeWidth := cv.defaultStrokeWidth
	curStrokeStyle := cv.defaultStrokeStyle
	curRouting := cv.defaultRouting
	curOpacity := cv.defaultOpacity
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
		}
		curOpacity = first.Opacity
	}

	wrapper := ui.Row(c).Key("wb-prop-wrap").
		Absolute().
		Top(14).
		Left(0).
		Right(0).
		Justify(ui.Center).
		PassThrough().
		ZIndex(30)

	wrapper.Children(func() {
		bar := ui.Row(c).Key("wb-prop-bar").
			Padding(6, 10).
			Gap(10).
			AlignItems(ui.Center).
			Radius(12).
			Background(pal.BgElevated).
			Border(0.75, pal.BorderStrong)

		if pal.Dark {
			bar.Shadow(0, 4, 18, 0, ui.RGBA(0, 0, 0, 0.4))
		} else {
			bar.Shadow(0, 4, 16, 0, ui.RGBA(15, 23, 42, 0.08))
		}

		bar.Children(func() {
			// --- Sticky 5-tone picker ---
			if hasSticky {
				toneSwatches := make([]choice.ColorSwatch, 0, len(theme.StickyToneOrder))
				for _, name := range theme.StickyToneOrder {
					tc := pal.StickyTone(name)
					toneSwatches = append(toneSwatches, choice.ColorSwatch{
						Color: tc.Bg,
						Title: "便签·" + tc.Label,
					})
				}
				activeColor := pal.StickyTone(string(curStickyTone)).Bg
				chosenColor := activeColor
				choice.ColorSwatches(c.Key("sticky-tones"), &chosenColor, choice.ColorSwatchesProps{
					Colors: toneSwatches,
					Size:   20,
				})
				if chosenColor != activeColor {
					for _, name := range theme.StickyToneOrder {
						if pal.StickyTone(name).Bg == chosenColor {
							cv.applyStickyTone(StickyTone(name))
							break
						}
					}
				}
			}

			// --- Stroke & Fill ColorSwatches (for non-sticky / non-noteCard) ---
			if !hasSticky && !hasNoteCard {
				strokeSwatches := make([]choice.ColorSwatch, 0, len(pal.WhiteboardStrokes))
				for _, sw := range pal.WhiteboardStrokes {
					strokeSwatches = append(strokeSwatches, choice.ColorSwatch{
						Color: sw.Color,
						Title: "描边·" + sw.Label,
					})
				}
				curStrokeCol := ResolveStrokeColor(pal, curStrokeToken)
				nextStrokeCol := curStrokeCol
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "描边").FontSize(11).TextColor(pal.TextTertiary).SingleLine()
					choice.ColorSwatches(c.Key("stroke-colors"), &nextStrokeCol, choice.ColorSwatchesProps{
						Colors: strokeSwatches,
						Size:   18,
					})
				})
				if nextStrokeCol != curStrokeCol {
					for _, sw := range pal.WhiteboardStrokes {
						if sw.Color == nextStrokeCol {
							cv.applyStrokeColor(sw.Name)
							break
						}
					}
				}

				if !hasConnector && cv.tool != ToolPen && cv.tool != ToolText {
					ui.Box(c).Size(1, 20).Background(pal.BorderSubtle)
					fillSwatches := make([]choice.ColorSwatch, 0, len(pal.WhiteboardFills))
					for _, sw := range pal.WhiteboardFills {
						fillSwatches = append(fillSwatches, choice.ColorSwatch{
							Color: sw.Color,
							Title: "填充·" + sw.Label,
						})
					}
					curFillCol := ResolveFillColor(pal, curFillToken)
					nextFillCol := curFillCol
					ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "填充").FontSize(11).TextColor(pal.TextTertiary).SingleLine()
						choice.ColorSwatches(c.Key("fill-colors"), &nextFillCol, choice.ColorSwatchesProps{
							Colors: fillSwatches,
							Size:   18,
							Square: true,
						})
					})
					if nextFillCol != curFillCol {
						for _, sw := range pal.WhiteboardFills {
							if sw.Color == nextFillCol {
								cv.applyFillColor(sw.Name)
								break
							}
						}
					}
				}
			}

			// --- Stroke Width Slider & Stroke Style Segmented ---
			if !hasSticky && !hasNoteCard {
				ui.Box(c).Size(1, 20).Background(pal.BorderSubtle)
				swVal := curStrokeWidth
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("%.0fpx", curStrokeWidth)).FontSize(11).TextColor(pal.TextSecondary).Width(26).SingleLine()
					choice.Slider(c.Key("stroke-width"), &swVal, choice.SliderProps{
						Min:  1,
						Max:  12,
						Step: 1,
					}).Width(64)
				})
				if math.Abs(swVal-curStrokeWidth) >= 0.5 {
					cv.applyStrokeWidth(swVal)
				}

				if cv.tool != ToolPen && cv.tool != ToolText {
					styleIdx := 0
					if curStrokeStyle == StrokeDashed {
						styleIdx = 1
					}
					nextStyleIdx := styleIdx
					action.Segmented(c.Key("stroke-style"), &nextStyleIdx, []string{"实线", "虚线"}, action.SegmentedProps{
						Size: lobetheme.Small,
					})
					if nextStyleIdx != styleIdx {
						if nextStyleIdx == 1 {
							cv.applyStrokeStyle(StrokeDashed)
						} else {
							cv.applyStrokeStyle(StrokeSolid)
						}
					}
				}
			}

			// --- Connector Routing (直线 / 曲线) & Arrowhead Mode ---
			if hasConnector {
				ui.Box(c).Size(1, 20).Background(pal.BorderSubtle)
				routeIdx := 0
				if curRouting == RoutingCurved {
					routeIdx = 1
				}
				nextRouteIdx := routeIdx
				action.Segmented(c.Key("connector-routing"), &nextRouteIdx, []string{"直线", "曲线"}, action.SegmentedProps{
					Size: lobetheme.Small,
				})
				if nextRouteIdx != routeIdx {
					if nextRouteIdx == 1 {
						cv.applyConnectorRouting(RoutingCurved)
					} else {
						cv.applyConnectorRouting(RoutingStraight)
					}
				}

				if len(selectedElems) > 0 {
					first := selectedElems[0]
					if first.Type == ElementArrow || first.Type == ElementLine {
						headIdx := 1 // single end arrow
						if first.StartArrowhead == ArrowheadArrow && first.EndArrowhead == ArrowheadArrow {
							headIdx = 2
						} else if first.StartArrowhead == ArrowheadNone && first.EndArrowhead == ArrowheadNone {
							headIdx = 0
						}
						nextHeadIdx := headIdx
						action.Segmented(c.Key("connector-heads"), &nextHeadIdx, []string{"无箭头", "单向", "双向"}, action.SegmentedProps{
							Size: lobetheme.Small,
						})
						if nextHeadIdx != headIdx {
							switch nextHeadIdx {
							case 0:
								cv.applyConnectorArrowheads(ArrowheadNone, ArrowheadNone)
							case 2:
								cv.applyConnectorArrowheads(ArrowheadArrow, ArrowheadArrow)
							default:
								cv.applyConnectorArrowheads(ArrowheadNone, ArrowheadArrow)
							}
						}
					}
				}
			}

			// --- NoteCard Display Mode (紧凑 / 展开) ---
			if singleNoteCard != nil {
				modeIdx := 0
				if singleNoteCard.DisplayMode == NoteCardExpanded {
					modeIdx = 1
				}
				nextModeIdx := modeIdx
				action.Segmented(c.Key("notecard-mode"), &nextModeIdx, []string{"摘要卡", "展开编辑"}, action.SegmentedProps{
					Size: lobetheme.Small,
				})
				if nextModeIdx != modeIdx {
					cv.toggleNoteCardDisplayMode(singleNoteCard.ID)
				}
				if cv.deps.OpenNote != nil {
					if action.ActionIcon(c.Key("prop-open-note"), lucide.ExternalLink(), action.ActionIconProps{
						Size:  lobetheme.Small,
						Title: "全屏打开笔记",
					}).Clicked() {
						cv.deps.OpenNote(singleNoteCard.NoteID)
					}
				}
			}

			// --- Opacity Slider & Layer / Duplicate / Delete Actions (when elements selected) ---
			if len(selectedElems) > 0 {
				ui.Box(c).Size(1, 20).Background(pal.BorderSubtle)
				opPct := math.Round(curOpacity * 100)
				nextOpPct := opPct
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("%d%%", int(opPct))).FontSize(11).TextColor(pal.TextTertiary).Width(30).SingleLine()
					choice.Slider(c.Key("opacity-slider"), &nextOpPct, choice.SliderProps{
						Min:  10,
						Max:  100,
						Step: 5,
					}).Width(56)
				})
				if math.Abs(nextOpPct-opPct) >= 1 {
					cv.applyOpacity(nextOpPct / 100.0)
				}

				ui.Box(c).Size(1, 20).Background(pal.BorderSubtle)
				ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
					if action.ActionIcon(c.Key("prop-front"), lucide.BringToFront(), action.ActionIconProps{
						Size:  lobetheme.Small,
						Title: "置于顶层",
					}).Clicked() {
						cv.bringSelectedToFront()
					}
					if action.ActionIcon(c.Key("prop-back"), lucide.SendToBack(), action.ActionIconProps{
						Size:  lobetheme.Small,
						Title: "置于底层",
					}).Clicked() {
						cv.sendSelectedToBack()
					}
					if action.ActionIcon(c.Key("prop-dup"), lucide.Copy(), action.ActionIconProps{
						Size:  lobetheme.Small,
						Title: "创建副本 (⌘D)",
					}).Clicked() {
						cv.duplicateSelected()
					}
					if action.ActionIcon(c.Key("prop-del"), lucide.Trash2(), action.ActionIconProps{
						Size:   lobetheme.Small,
						Danger: true,
						Title:  "删除",
					}).Clicked() {
						cv.deleteSelected()
					}
				})
			}
		})
	})
}

// renderZoomCapsule renders the bottom-left Quiet zoom & grid-snap capsule.
func (cv *Canvas) renderZoomCapsule(c *ui.Context, pal theme.Palette) {
	pill := ui.Row(c).Key("wb-zoom-capsule").
		Absolute().
		Bottom(16).
		Left(16).
		Padding(4, 6).
		Gap(2).
		AlignItems(ui.Center).
		Radius(12).
		Background(pal.BgElevated).
		Border(0.75, pal.BorderStrong).
		ZIndex(30)

	if pal.Dark {
		pill.Shadow(0, 4, 16, 0, ui.RGBA(0, 0, 0, 0.42))
	} else {
		pill.Shadow(0, 4, 14, 0, ui.RGBA(15, 23, 42, 0.07))
	}

	pill.Children(func() {
		if action.ActionIcon(c.Key("wb-zoom-out"), lucide.Minus(), action.ActionIconProps{
			Size:  lobetheme.Small,
			Title: "缩小 (⌘-)",
		}).Clicked() {
			cv.ZoomOut()
		}

		pctBtn := ui.ButtonBase(c.Key("wb-zoom-reset")).
			Label("重置缩放 100%").
			Padding(4, 6).
			Radius(6).
			Cursor(ui.CursorPointer)
		if pctBtn.Hovered() {
			pctBtn.Background(pal.BgHover)
		}
		pctBtn.Children(func() {
			ui.Text(c, fmt.Sprintf("%d%%", cv.ZoomPercent())).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
		})
		if pctBtn.Clicked() {
			cv.ResetZoom()
		}

		if action.ActionIcon(c.Key("wb-zoom-in"), lucide.Plus(), action.ActionIconProps{
			Size:  lobetheme.Small,
			Title: "放大 (⌘+)",
		}).Clicked() {
			cv.ZoomIn()
		}

		ui.Box(c).Size(1, 16).MarginX(2).Background(pal.BorderSubtle)

		fitBtn := ui.ButtonBase(c.Key("wb-zoom-fit")).
			Label("适应画布").
			Padding(4, 7).
			Radius(6).
			Cursor(ui.CursorPointer)
		if fitBtn.Hovered() {
			fitBtn.Background(pal.BgHover)
		}
		fitBtn.Children(func() {
			ui.Text(c, "适应").FontSize(11.5).TextColor(pal.TextSecondary).SingleLine()
		})
		if fitBtn.Clicked() {
			cv.ZoomFit()
		}

		if action.ActionIcon(c.Key("wb-grid-snap"), lucide.Magnet(), action.ActionIconProps{
			Size:   lobetheme.Small,
			Active: cv.gridSnap,
			Title:  "16px 网格吸附",
		}).Clicked() {
			cv.gridSnap = !cv.gridSnap
		}
	})
}

// renderContextMenu renders the right-click menu (blank canvas or element) as an isolated floating overlay.
func (cv *Canvas) renderContextMenu(c *ui.Context, pal theme.Palette, readOnly bool) {
	if !cv.ctxMenu.open {
		return
	}

	type menuRow struct {
		key      string
		label    string
		hotkey   string
		icon     *ui.SVG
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
				icon:     lucide.FileText(),
				disabled: readOnly,
				action: func() {
					cv.openNotePickerAt(&pt)
				},
			},
			{
				key:      "create-note",
				label:    "新建笔记并附加到此处",
				icon:     lucide.Plus(),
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
				icon:     lucide.Clipboard(),
				disabled: readOnly || len(cv.clipboard) == 0,
				action: func() {
					cv.pasteAt(&pt)
				},
			},
			{
				key:    "fit",
				label:  "适应画布",
				hotkey: "⇧1",
				icon:   lucide.Maximize2(),
				action: func() {
					cv.ZoomFit()
				},
			},
		}
	} else {
		targetID := cv.ctxMenu.elementID
		idx := cv.findElementIndex(targetID)
		if idx >= 0 && cv.scene.Elements[idx].Type == ElementNoteCard {
			nc := cv.scene.Elements[idx]
			toggleLabel := "展开实时编辑"
			toggleIcon := lucide.Maximize2()
			if nc.DisplayMode == NoteCardExpanded {
				toggleLabel = "收起为摘要卡"
				toggleIcon = lucide.Minimize2()
			}
			rows = append(rows, menuRow{
				key:      "toggle-notecard",
				label:    toggleLabel,
				icon:     toggleIcon,
				disabled: readOnly,
				action: func() {
					cv.toggleNoteCardDisplayMode(targetID)
				},
			})
			if cv.deps.OpenNote != nil {
				noteID := nc.NoteID
				rows = append(rows, menuRow{
					key:   "open-note",
					label: "全屏打开笔记",
					icon:  lucide.ExternalLink(),
					action: func() {
						cv.deps.OpenNote(noteID)
					},
				})
			}
			rows = append(rows, menuRow{divider: true})
		}

		rows = append(rows,
			menuRow{
				key:      "duplicate",
				label:    "创建副本",
				hotkey:   "⌘D",
				icon:     lucide.Copy(),
				disabled: readOnly,
				action: func() {
					cv.duplicateSelected()
				},
			},
			menuRow{
				key:      "front",
				label:    "置于顶层",
				icon:     lucide.BringToFront(),
				disabled: readOnly,
				action: func() {
					cv.bringSelectedToFront()
				},
			},
			menuRow{
				key:      "back",
				label:    "置于底层",
				icon:     lucide.SendToBack(),
				disabled: readOnly,
				action: func() {
					cv.sendSelectedToBack()
				},
			},
			menuRow{divider: true},
			menuRow{
				key:      "delete",
				label:    "删除",
				hotkey:   "⌫",
				icon:     lucide.Trash2(),
				danger:   true,
				disabled: readOnly,
				action: func() {
					cv.deleteSelected()
				},
			},
		)
	}

	// Clamp menu coordinates inside canvas container so it never clips off-screen.
	menuW := float32(224)
	menuH := float32(len(rows)*34 + 12)
	mx := float32(cv.ctxMenu.screenPt.X)
	my := float32(cv.ctxMenu.screenPt.Y)
	if cv.canvasW > 0 && mx+menuW > cv.canvasW-8 {
		mx = max(8, cv.canvasW-menuW-8)
	}
	if cv.canvasH > 0 && my+menuH > cv.canvasH-8 {
		my = max(8, cv.canvasH-menuH-8)
	}

	// Backdrop intercepts clicks outside menu without leaking to canvas.
	backdrop := ui.Box(c).Key("wb-ctx-backdrop").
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
	_ = backdrop

	panel := ui.Column(c).Key("wb-ctx-menu").
		Absolute().
		Left(mx).
		Top(my).
		Width(menuW).
		Padding(5).
		Gap(2).
		Radius(10).
		Background(pal.BgElevated).
		Border(0.75, pal.BorderStrong).
		ZIndex(45)

	if pal.Dark {
		panel.Shadow(0, 8, 28, 0, ui.RGBA(0, 0, 0, 0.50))
	} else {
		panel.Shadow(0, 8, 24, 0, ui.RGBA(15, 23, 42, 0.12))
	}

	panel.Children(func() {
		for idx, r := range rows {
			rowSpec := r
			if rowSpec.divider {
				ui.Box(c).Key(fmt.Sprintf("ctx-div-%d", idx)).FillWidth().Height(1).MarginY(3).Background(pal.BorderSubtle)
				continue
			}
			btn := ui.ButtonBase(c.Key("ctx-item-"+rowSpec.key)).
				Label(rowSpec.label).
				FillWidth().
				Padding(6, 10).
				Radius(7).
				Row().
				Gap(8).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			if rowSpec.disabled {
				btn.Disabled(true).Opacity(0.45)
			} else if btn.Hovered() {
				if rowSpec.danger {
					btn.Background(pal.DangerSoft)
				} else {
					btn.Background(pal.BgHover)
				}
			}

			fg := pal.Text
			icColor := pal.TextSecondary
			if rowSpec.danger {
				fg = pal.Danger
				icColor = pal.Danger
			}

			btn.Children(func() {
				if rowSpec.icon != nil {
					display.Icon(c, rowSpec.icon, display.IconProps{Size: display.IconSmall}).TextColor(icColor)
				}
				ui.Text(c, rowSpec.label).FontSize(13).TextColor(fg).Grow(1).SingleLine()
				if rowSpec.hotkey != "" {
					ui.Text(c, rowSpec.hotkey).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
				}
			})

			if !rowSpec.disabled && btn.Clicked() {
				cv.closeContextMenu()
				if rowSpec.action != nil {
					rowSpec.action()
				}
			}
		}
	})
}

func isStyleCreationTool(t Tool) bool {
	switch t {
	case ToolPen, ToolRect, ToolEllipse, ToolDiamond, ToolSticky, ToolArrow, ToolLine, ToolText, ToolFrame:
		return true
	default:
		return false
	}
}

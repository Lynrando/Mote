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
	{tool: ToolHand, label: "Pan", shortcut: "H", icon: "hand"},
	{tool: ToolSelect, label: "Select", shortcut: "V", icon: "mouse-pointer-2", sepAfter: true},
	{tool: ToolRect, label: "Rectangle", shortcut: "R", icon: "square"},
	{tool: ToolDiamond, label: "Diamond", shortcut: "D", icon: "diamond"},
	{tool: ToolEllipse, label: "Ellipse", shortcut: "O", icon: "circle"},
	{tool: ToolArrow, label: "Connector", shortcut: "A", icon: "arrow-right"},
	{tool: ToolLine, label: "Line", shortcut: "L", icon: "minus"},
	{tool: ToolPen, label: "Draw", shortcut: "P", icon: "pencil"},
	{tool: ToolText, label: "Text", shortcut: "T", icon: "type"},
	{tool: ToolSticky, label: "Sticky note", shortcut: "S", icon: "sticky-note"},
	{tool: ToolFrame, label: "Frame", shortcut: "F", icon: "frame", sepAfter: true},
	{tool: ToolImage, label: "Image", shortcut: "I", icon: "image"},
	{tool: ToolNoteCard, label: "Attach note", shortcut: "N", icon: "file-text"},
	{tool: ToolEraser, label: "Eraser", shortcut: "E", icon: "eraser"},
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
		Width(224).
		Fit(maxH).
		Render(c, func(c *ui.Context) {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				// 1. Sticky 5-tone palette
				if hasSticky {
					propSection(c, "Sticky color", func(c *ui.Context) {
						ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
							for _, name := range StickyToneOrder {
								toneName := name
								tc := pal.StickyTone(toneName)
								selected := curStickyTone == StickyTone(toneName)
								title := "Sticky: " + tc.Label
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
					propSection(c, "Stroke", func(c *ui.Context) {
						ui.Row(c).FillWidth().Wrap().Gap(5).Children(func() {
							for _, sw := range pal.Strokes {
								swatch := sw
								selected := strings.EqualFold(curStrokeToken, swatch.Name) || swatch.Color == curStrokeCol
								title := "Stroke: " + swatch.Label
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
					propSection(c, "Fill", func(c *ui.Context) {
						renderFillRow := func(items []ColorSwatch) {
							ui.Row(c).FillWidth().Gap(6).Children(func() {
								for _, sw := range items {
									swatch := sw
									selected := strings.EqualFold(curFillToken, swatch.Name) || swatch.Color == curFillCol
									title := "Fill: " + swatch.Label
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
					propSection(c, "Stroke width", func(c *ui.Context) {
						presets := []struct {
							id    string
							label string
							tip   string
							val   float64
						}{
							{"thin", "Thin", "Thin (1px)", 1},
							{"med", "Medium", "Medium (2px)", 2},
							{"bold", "Bold", "Bold (4px)", 4},
							{"xl", "Extra bold", "Extra bold (8px)", 8},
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
					propSection(c, "Stroke style", func(c *ui.Context) {
						design.NewButtonGroup("wb-prop-stroke-style").
							Toggle(design.NewToggle("wb-ss-solid").
								Outline().
								Label("Solid").
								Pressed(curStrokeStyle != StrokeDashed).
								OnClick(func() { cv.applyStrokeStyle(StrokeSolid) })).
							Toggle(design.NewToggle("wb-ss-dashed").
								Outline().
								Label("Dashed").
								Pressed(curStrokeStyle == StrokeDashed).
								OnClick(func() { cv.applyStrokeStyle(StrokeDashed) })).
							Render(c)
					})
				}

				// 6. Edge style for rectangles (sharp / rounded)
				if hasRect {
					propSection(c, "Corners", func(c *ui.Context) {
						design.NewButtonGroup("wb-prop-edge-style").
							Toggle(design.NewToggle("wb-edge-sharp").
								Outline().
								Label("Sharp").
								Pressed(curCornerRadius < 1).
								OnClick(func() { cv.applyCornerRadius(0) })).
							Toggle(design.NewToggle("wb-edge-round").
								Outline().
								Label("Rounded").
								Pressed(curCornerRadius >= 1).
								OnClick(func() { cv.applyCornerRadius(12) })).
							Render(c)
					})
				}

				// 7. Connector routing & arrowheads
				if hasConnector {
					propSection(c, "Routing", func(c *ui.Context) {
						design.NewButtonGroup("wb-prop-routing").
							Toggle(design.NewToggle("wb-route-straight").
								Outline().
								Label("Straight").
								Pressed(curRouting != RoutingCurved).
								OnClick(func() { cv.applyConnectorRouting(RoutingStraight) })).
							Toggle(design.NewToggle("wb-route-curved").
								Outline().
								Label("Curved").
								Pressed(curRouting == RoutingCurved).
								OnClick(func() { cv.applyConnectorRouting(RoutingCurved) })).
							Render(c)
					})

					propSection(c, "Arrowheads", func(c *ui.Context) {
						noneOn := curStartHead == ArrowheadNone && curEndHead == ArrowheadNone
						bothOn := curStartHead == ArrowheadArrow && curEndHead == ArrowheadArrow
						singleOn := !noneOn && !bothOn
						design.NewButtonGroup("wb-prop-arrowheads").
							Toggle(design.NewToggle("wb-head-none").
								Outline().
								Label("None").
								Pressed(noneOn).
								OnClick(func() { cv.applyConnectorArrowheads(ArrowheadNone, ArrowheadNone) })).
							Toggle(design.NewToggle("wb-head-single").
								Outline().
								Label("Single").
								Pressed(singleOn).
								OnClick(func() { cv.applyConnectorArrowheads(ArrowheadNone, ArrowheadArrow) })).
							Toggle(design.NewToggle("wb-head-both").
								Outline().
								Label("Both").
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
					propSection(c, "Note card", func(c *ui.Context) {
						design.NewButtonGroup("wb-prop-nc-mode").
							Toggle(design.NewToggle("wb-nc-compact").
								Outline().
								Label("Compact").
								Pressed(!isExpanded).
								OnClick(func() {
									if isExpanded {
										cv.toggleNoteCardDisplayMode(ncID)
									}
								})).
							Toggle(design.NewToggle("wb-nc-expanded").
								Outline().
								Label("Expanded").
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
									Label("Open note").
									Tooltip("Open note").
									OnClick(func() { cv.deps.OpenNote(ncNoteID) }).
									Render(c)
							}
							design.OutlineButton("wb-prop-nc-detach").
								Size(design.ButtonSm).
								Icon("unlink").
								Label("Remove").
								Tooltip("Remove from canvas").
								OnClick(func() { cv.detachNoteCard(ncID) }).
								Render(c)
						})
					})
				}

				// 9. Opacity slider
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						design.Label(c, "Opacity").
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
					propSection(c, "Actions", func(c *ui.Context) {
						lockIcon := "lock-open"
						lockLabel := "Lock"
						if allLocked {
							lockIcon = "lock"
							lockLabel = "Unlock"
						}
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							design.NewButtonGroup("wb-prop-actions").
								Button(design.OutlineButton("wb-prop-front").
									Size(design.ButtonSm).
									Icon("arrow-up").
									Tooltip("Bring to front").
									OnClick(cv.bringSelectedToFront)).
								Button(design.OutlineButton("wb-prop-back").
									Size(design.ButtonSm).
									Icon("arrow-down").
									Tooltip("Send to back").
									OnClick(cv.sendSelectedToBack)).
								Button(design.OutlineButton("wb-prop-dup").
									Size(design.ButtonSm).
									Icon("copy").
									Tooltip("Duplicate (⌘D)").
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
									Tooltip("Delete (⌫)").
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
					Tooltip("Zoom out (⌘-)").
					OnClick(cv.ZoomOut).
					Render(c).
					Label("Zoom out")

				design.GhostButton("wb-zoom-reset").
					Size(design.ButtonSm).
					Width(58).
					PaddingX(4).
					Label(fmt.Sprintf("%d%%", cv.ZoomPercent())).
					Tooltip("Reset zoom (⌘0)").
					OnClick(cv.ResetZoom).
					Render(c)

				design.GhostButton("wb-zoom-in").
					Size(design.ButtonSm).
					Icon("plus").
					Tooltip("Zoom in (⌘+)").
					OnClick(cv.ZoomIn).
					Render(c).
					Label("Zoom in")

				design.ButtonGroupSeparator(c)

				design.GhostButton("wb-zoom-fit").
					Size(design.ButtonSm).
					Icon("maximize").
					Tooltip("Fit to content (⇧1)").
					OnClick(cv.ZoomFit).
					Render(c).
					Label("Fit to content")

				design.GhostButton("wb-grid-snap").
					Size(design.ButtonSm).
					Icon("layout-grid").
					Selected(cv.gridSnap).
					Tooltip("Snap to 16px grid").
					OnClick(func() { cv.gridSnap = !cv.gridSnap }).
					Render(c).
					Label("Snap to grid")
			})
			blockCanvasScroll(zoomBar)

			if !readOnly {
				histBar := design.NewToolbar("wb-history-toolbar").Render(c, func(c *ui.Context) {
					design.GhostButton("wb-undo").
						Size(design.ButtonSm).
						Icon("undo").
						Disabled(!cv.CanUndo()).
						Tooltip("Undo (⌘Z)").
						OnClick(cv.Undo).
						Render(c).
						Label("Undo")

					design.GhostButton("wb-redo").
						Size(design.ButtonSm).
						Icon("redo").
						Disabled(!cv.CanRedo()).
						Tooltip("Redo (⌘⇧Z)").
						OnClick(cv.Redo).
						Render(c).
						Label("Redo")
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
					Tooltip("Canvas shortcuts (?)").
					OnClick(func() {
						cv.closeContextMenu()
						cv.helpOpen = !cv.helpOpen
					}).
					Render(c).
					Label("Canvas shortcuts")
			})
			blockCanvasScroll(helpBar)
		})
}

func (cv *Canvas) subtleCanvasHint() string {
	switch cv.tool {
	case ToolHand:
		return "Drag to pan · Scroll to zoom"
	case ToolEraser:
		return "Click or drag across elements to erase"
	case ToolArrow, ToolLine:
		return "Snap to element edges to connect"
	case ToolPen:
		return "Draw with pressure-sensitive ink"
	case ToolText:
		return "Click anywhere on canvas to add text"
	default:
		return "Space to pan · Double-click to edit · N to attach note"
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
		{label: "Select / Pan", chords: [][]string{{"V"}, {"H"}}},
		{label: "Rectangle / Diamond / Ellipse", chords: [][]string{{"R"}, {"D"}, {"O"}}},
		{label: "Connector / Line", chords: [][]string{{"A"}, {"L"}}},
		{label: "Draw / Text / Sticky note", chords: [][]string{{"P"}, {"T"}, {"S"}}},
		{label: "Frame / Image / Eraser", chords: [][]string{{"F"}, {"I"}, {"E"}}},
		{label: "Attach note", chords: [][]string{{"N"}}},
	}
	viewRows := []helpShortcutRow{
		{label: "Zoom in / Zoom out", chords: [][]string{{"⌘", "+"}, {"⌘", "-"}}},
		{label: "Reset zoom (100%)", chords: [][]string{{"⌘", "0"}}},
		{label: "Fit to content", chords: [][]string{{"⇧", "1"}}},
		{label: "Temporary pan", chords: [][]string{{"Space", "Drag"}}},
	}
	editRows := []helpShortcutRow{
		{label: "Undo / Redo", chords: [][]string{{"⌘", "Z"}, {"⌘", "⇧", "Z"}}},
		{label: "Duplicate", chords: [][]string{{"⌘", "D"}}},
		{label: "Copy / Paste / Select all", chords: [][]string{{"⌘", "C"}, {"V"}, {"A"}}},
		{label: "Lock / Unlock selection", chords: [][]string{{"⌘", "⇧", "L"}}},
		{label: "Delete selection", chords: [][]string{{"⌫"}}},
		{label: "Toggle shortcuts", chords: [][]string{{"?"}}},
	}

	dark := theme.Dark()
	ui.Overlay(c, func() {
		theme.WithDark(dark, func() {
			design.Scrim(c, "wb-help-scrim", closeHelp, func(c *ui.Context) {
				design.NewDialog("wb-help-dialog").
					Title("Canvas shortcuts").
					Description("Keyboard shortcuts for drawing tools, viewport navigation, and note cards.").
					Width(660).
					Closable(closeHelp).
					OnEscape(closeHelp).
					Footer(func(c *ui.Context) {
						ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
							design.PrimaryButton("wb-help-close-ok").
								Size(design.ButtonSm).
								Label("Got it").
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
									renderHelpCardGroup(c, "wb-help-tools", "Tools", toolRows)
									renderHelpCardGroup(c, "wb-help-view", "Canvas & view", viewRows)
								})
								ui.Column(c).Grow(1).MinWidth(0).Gap(16).Children(func() {
									renderHelpCardGroup(c, "wb-help-edit", "Editing & actions", editRows)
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
				label:    "Attach existing note…",
				hotkey:   "N",
				icon:     "file-text",
				disabled: readOnly,
				action: func() {
					cv.openNotePickerAt(&pt)
				},
			},
			{
				key:      "create-note",
				label:    "Create & attach note",
				icon:     "plus",
				disabled: readOnly || cv.deps.CreateNoteForAttach == nil,
				action: func() {
					cv.createAndAttachNote("New note", &pt)
				},
			},
			{divider: true},
			{
				key:      "paste",
				label:    "Paste",
				hotkey:   "⌘V",
				icon:     "clipboard",
				disabled: readOnly || len(cv.clipboard) == 0,
				action: func() {
					cv.pasteAt(&pt)
				},
			},
			{
				key:    "fit",
				label:  "Fit to canvas",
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
				toggleLabel := "Expand to edit"
				toggleIcon := "maximize"
				if el.DisplayMode == NoteCardExpanded {
					toggleLabel = "Collapse to compact card"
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
						label: "Open note",
						icon:  "external-link",
						action: func() {
							cv.deps.OpenNote(noteID)
						},
					})
				}
				rows = append(rows, menuRow{
					key:      "detach-notecard",
					label:    "Remove from canvas",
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

		lockLabel := "Lock"
		lockIcon := "lock"
		if isLocked {
			lockLabel = "Unlock"
			lockIcon = "lock-open"
		}

		rows = append(rows,
			menuRow{
				key:      "duplicate",
				label:    "Duplicate",
				hotkey:   "⌘D",
				icon:     "copy",
				disabled: readOnly,
				action: func() {
					cv.duplicateSelected()
				},
			},
			menuRow{
				key:      "front",
				label:    "Bring to front",
				icon:     "arrow-up",
				disabled: readOnly,
				action: func() {
					cv.bringSelectedToFront()
				},
			},
			menuRow{
				key:      "back",
				label:    "Send to back",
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
				label:    "Delete",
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
	menuW := max(design.MenuWSM, float32(216))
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

package whiteboard

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

type dockToolSpec struct {
	tool     Tool
	label    string
	shortcut string
	icon     string
}

// shapePopoverTools defines the 5 consolidated shape tools inside the floating Shapes pill popover.
var shapePopoverTools = []dockToolSpec{
	{tool: ToolRect, label: "Rectangle", shortcut: "R", icon: "square"},
	{tool: ToolEllipse, label: "Ellipse", shortcut: "O", icon: "circle"},
	{tool: ToolDiamond, label: "Diamond", shortcut: "D", icon: "diamond"},
	{tool: ToolLine, label: "Line", shortcut: "L", icon: "minus"},
	{tool: ToolFrame, label: "Frame", shortcut: "F", icon: "frame"},
}

// dockTools defines the primary tools in the single bottom-centered floating dock
// (excluding the consolidated Shapes button, which is placed between Pan and Connector).
var dockTools = []dockToolSpec{
	{tool: ToolSelect, label: "Select", shortcut: "V", icon: "mouse-pointer-2"},
	{tool: ToolHand, label: "Pan", shortcut: "H", icon: "hand"},
	{tool: ToolArrow, label: "Connector", shortcut: "A", icon: "arrow-up-right"},
	{tool: ToolPen, label: "Draw", shortcut: "P", icon: "pencil"},
	{tool: ToolText, label: "Text", shortcut: "T", icon: "type"},
	{tool: ToolSticky, label: "Sticky note", shortcut: "S", icon: "sticky-note"},
	{tool: ToolNoteCard, label: "Attach note", shortcut: "N", icon: "file-text"},
	{tool: ToolImage, label: "Image", shortcut: "I", icon: "image"},
	{tool: ToolEraser, label: "Eraser", shortcut: "E", icon: "eraser"},
}

func isConsolidatedShapeTool(t Tool) bool {
	switch t {
	case ToolRect, ToolEllipse, ToolDiamond, ToolLine, ToolFrame:
		return true
	default:
		return false
	}
}

func activeShapeIcon(t Tool) string {
	switch t {
	case ToolRect:
		return "square"
	case ToolEllipse:
		return "circle"
	case ToolDiamond:
		return "diamond"
	case ToolLine:
		return "minus"
	case ToolFrame:
		return "frame"
	default:
		if assets.Has("shapes") {
			return "shapes"
		}
		return "board"
	}
}

func resolveIconFallback(primary, fallback string) string {
	if assets.Has(primary) {
		return primary
	}
	return fallback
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
	cv.shapesMenuOpen = false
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

func renderHairlineDivider(c *ui.Context, height, marginX float32) {
	ui.Box(c).
		Width(0.5).
		Height(height).
		Margin(0, marginX).
		Background(design.ColorSurfaceRim()).
		Shrink(0)
}

func renderDockIconButton(
	c *ui.Context,
	key, icon, label, tooltip string,
	btnRadius float32,
	active, disabled bool,
	onClick func(),
) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(32, 32).
		Radius(btnRadius).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Label(label).
		Tooltip(tooltip).
		Disabled(disabled).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if onClick != nil {
			btn.OnClick(onClick)
		}
	}

	iconCol := design.ColorMutedForeground()
	if disabled {
		iconCol = design.ColorDisabled()
	} else if active {
		iconCol = design.ColorBrandAccentForeground()
	} else if btn.Pressed() {
		btn.Background(design.ColorWashActive())
		iconCol = design.ColorForeground()
	} else if btn.Hovered() {
		btn.Background(design.ColorWashHover())
		iconCol = design.ColorForeground()
	}

	btn.Children(func() {
		if !disabled && active {
			ui.Box(c).Key("wb-dock-active-pill").
				Absolute().Top(0).Right(0).Bottom(0).Left(0).
				ZIndex(-1).
				Radius(btnRadius).
				PassThrough().
				Background(design.ColorBrandAccent()).
				Transition(design.WithMotion(c, design.TransitionMatchedIndicator("wb-dock")))
		}
		design.Icon(c, icon, 15, iconCol)
	})
}

// renderBottomDock renders the single bottom-centered floating tool dock (and its floating
// Shapes popover 10pt above the dock when toggled).
func (cv *Canvas) renderBottomDock(c *ui.Context, readOnly bool) {
	if readOnly {
		return
	}

	isGlass := theme.Surface() == theme.SurfaceGlass
	dockRadius := float32(14)
	btnRadius := float32(10)
	if isGlass {
		dockRadius = design.RadiusPill
		btnRadius = design.RadiusPill
	}

	// Consolidated Shapes popover floating 10pt ABOVE the 44pt dock (16 + 44 + 10 = 70).
	popWrap := ui.Row(c).Key("wb-shapes-popover-wrap").
		Absolute().
		Bottom(70).
		Left(0).
		Right(0).
		Justify(ui.Center).
		PassThrough().
		ZIndex(35)

	popWrap.Children(func() {
		if !cv.shapesMenuOpen {
			return
		}
		pop := ui.Row(c).Key("wb-shapes-popover").
				Height(38).
				Padding(0, 6).
				Gap(2).
				AlignItems(ui.Center).
				Radius(dockRadius).
				Background(design.ColorPopover()).
				Border(0.5, design.ColorSurfaceRim()).
				Transition(design.WithMotion(c, design.TransitionFloatingToolbar()))
			design.ApplyShadows(pop, design.ShadowPopover())
			blockCanvasScroll(pop)

			pop.Children(func() {
				for _, spec := range shapePopoverTools {
					sp := spec
					active := cv.tool == sp.tool
					tip := fmt.Sprintf("%s (%s)", sp.label, sp.shortcut)
					item := ui.ButtonBase(c.Key("wb-shape-" + string(sp.tool))).
						Height(28).
						Padding(0, 10).
						Gap(6).
						Radius(btnRadius).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label(sp.label).
						Tooltip(tip).
						OnClick(func() {
							cv.closeContextMenu()
							cv.noteCardMenuID = ""
							cv.commitInlineEdit()
							cv.tool = sp.tool
							cv.shapesMenuOpen = false
						})

					fg := design.ColorForeground()
					iconCol := design.ColorMutedForeground()
					if active {
						item.Background(design.ColorBrandAccent())
						fg = design.ColorBrandAccentForeground()
						iconCol = design.ColorBrandAccentForeground()
					} else if item.Pressed() {
						item.Background(design.ColorWashActive())
					} else if item.Hovered() {
						item.Background(design.ColorWashHover())
					}

					item.Children(func() {
						design.Icon(c, sp.icon, 14, iconCol)
						ui.Text(c, sp.label).
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(12).
							FontWeight(500).
							TextColor(fg)
					})
				}
			})
	})

	wrapper := ui.Row(c).Key("wb-dock-wrap").
		Absolute().
		Bottom(16).
		Left(0).
		Right(0).
		Justify(ui.Center).
		PassThrough().
		ZIndex(30)

	wrapper.Children(func() {
		dock := ui.Row(c).Key("wb-dock").
			Height(44).
			Padding(0, 8).
			Gap(3).
			AlignItems(ui.Center).
			Radius(dockRadius).
			Background(design.ColorPopover()).
			Border(0.5, design.ColorSurfaceRim())
		design.ApplyShadows(dock, design.ShadowPopover())
		blockCanvasScroll(dock)

		dock.Children(func() {
			activateTool := func(sp dockToolSpec) {
				cv.closeContextMenu()
				cv.shapesMenuOpen = false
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
			}

			// 1. Select & Pan
			for _, sp := range dockTools[:2] {
				spec := sp
				renderDockIconButton(
					c,
					"wb-tool-"+string(spec.tool),
					spec.icon,
					spec.label,
					fmt.Sprintf("%s (%s)", spec.label, spec.shortcut),
					btnRadius,
					cv.tool == spec.tool,
					false,
					func() { activateTool(spec) },
				)
			}

			// 2. Consolidated Shapes button
			shapesActive := isConsolidatedShapeTool(cv.tool) || cv.shapesMenuOpen
			renderDockIconButton(
				c,
				"wb-tool-shapes",
				activeShapeIcon(cv.tool),
				"Shapes",
				"Shapes (R / O / D / L / F)",
				btnRadius,
				shapesActive,
				false,
				func() {
					cv.closeContextMenu()
					cv.noteCardMenuID = ""
					cv.commitInlineEdit()
					cv.shapesMenuOpen = !cv.shapesMenuOpen
				},
			)

			// 3. Connector, Draw, Text, Sticky note, Attach note, Image, Eraser
			for _, sp := range dockTools[2:] {
				spec := sp
				iconName := spec.icon
				if spec.tool == ToolArrow {
					iconName = resolveIconFallback("arrow-up-right", "arrow-right")
				}
				active := cv.tool == spec.tool && spec.tool != ToolNoteCard && spec.tool != ToolImage
				if spec.tool == ToolNoteCard && cv.picker.open {
					active = true
				}
				renderDockIconButton(
					c,
					"wb-tool-"+string(spec.tool),
					iconName,
					spec.label,
					fmt.Sprintf("%s (%s)", spec.label, spec.shortcut),
					btnRadius,
					active,
					false,
					func() { activateTool(spec) },
				)
			}

			// 4. Hairline separator + Single Undo / Redo
			renderHairlineDivider(c, 20, 4)

			renderDockIconButton(
				c,
				"wb-dock-undo",
				resolveIconFallback("undo-2", "undo"),
				"Undo",
				"Undo (⌘Z)",
				btnRadius,
				false,
				!cv.CanUndo(),
				cv.Undo,
			)
			renderDockIconButton(
				c,
				"wb-dock-redo",
				resolveIconFallback("redo-2", "redo"),
				"Redo",
				"Redo (⇧⌘Z)",
				btnRadius,
				false,
				!cv.CanRedo(),
				cv.Redo,
			)
		})
	})
}

// renderZoomPill renders ONLY the quiet bottom-left zoom pill (−, 100%, +).
func (cv *Canvas) renderZoomPill(c *ui.Context) {
	isGlass := theme.Surface() == theme.SurfaceGlass
	pillRadius := float32(8)
	pillBg := design.ColorPopover()
	btnRadius := float32(6)
	if isGlass {
		pillRadius = design.RadiusPill
		pillBg = design.ColorSurfaceGlassPill()
		btnRadius = design.RadiusPill
	}

	pill := ui.Row(c).Key("wb-zoom-pill").
		Absolute().
		Bottom(16).
		Left(18).
		Height(32).
		Padding(0, 4).
		Gap(2).
		AlignItems(ui.Center).
		Radius(pillRadius).
		Background(pillBg).
		Border(0.5, design.ColorSurfaceRim()).
		ZIndex(25)
	design.ApplyShadows(pill, design.ShadowGlassPill())
	blockCanvasScroll(pill)

	pill.Children(func() {
		renderZoomIconBtn := func(key, icon, label, tip string, onClick func()) {
			b := ui.ButtonBase(c.Key(key)).
				Size(24, 24).
				Radius(btnRadius).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label(label).
				Tooltip(tip).
				OnClick(onClick)
			col := design.ColorMutedForeground()
			if b.Pressed() {
				b.Background(design.ColorWashActive())
				col = design.ColorForeground()
			} else if b.Hovered() {
				b.Background(design.ColorWashHover())
				col = design.ColorForeground()
			}
			b.Children(func() {
				design.Icon(c, icon, 13, col)
			})
		}

		renderZoomIconBtn("wb-zoom-out", "minus", "Zoom out", "Zoom out (⌘-)", cv.ZoomOut)

		resetBtn := ui.ButtonBase(c.Key("wb-zoom-reset")).
			Height(24).
			MinWidth(44).
			Padding(0, 6).
			Radius(btnRadius).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Cursor(ui.CursorPointer).
			Label("Reset zoom").
			Tooltip("Reset zoom (⌘0)").
			OnClick(cv.ResetZoom)
		if resetBtn.Pressed() {
			resetBtn.Background(design.ColorWashActive())
		} else if resetBtn.Hovered() {
			resetBtn.Background(design.ColorWashHover())
		}
		resetBtn.Children(func() {
			ui.Text(c, fmt.Sprintf("%d%%", cv.ZoomPercent())).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(11.5).
				FontWeight(500).
				FontFeatures("tnum").
				TextColor(design.ColorForeground())
		})

		renderZoomIconBtn("wb-zoom-in", "plus", "Zoom in", "Zoom in (⌘+)", cv.ZoomIn)
	})
}

func renderMiniBarColorDot(
	c *ui.Context,
	key, label string,
	fillCol, borderCol ui.Color,
	size float32,
	selected, disabled bool,
	onClick func(),
) {
	outer := size + 6
	btn := ui.ButtonBase(c.Key(key)).
		Size(outer, outer).
		Radius(design.RadiusPill).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Label(label).
		Tooltip(label).
		Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if onClick != nil {
			btn.OnClick(onClick)
		}
	}
	if selected {
		btn.Border(1.75, design.ColorBrandAccent())
	} else if !disabled && btn.Hovered() {
		btn.Background(design.ColorWashHover())
	}
	btn.Children(func() {
		dot := ui.Box(c).
			Size(size, size).
			Radius(design.RadiusPill).
			Background(fillCol)
		if borderCol.A > 0 {
			dot.Border(0.75, borderCol)
		}
	})
}

func renderMiniBarActionIcon(
	c *ui.Context,
	key, icon, label, tip string,
	btnRadius float32,
	danger, active, disabled bool,
	onClick func(),
) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(26, 26).
		Radius(btnRadius).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Label(label).
		Tooltip(tip).
		Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if onClick != nil {
			btn.OnClick(onClick)
		}
	}

	col := design.ColorMutedForeground()
	if disabled {
		col = design.ColorDisabled()
	} else if danger {
		col = design.ColorDestructive()
		if btn.Pressed() || btn.Hovered() {
			btn.Background(design.ColorDestructiveSoft())
		}
	} else if active {
		btn.Background(design.ColorBrandAccentSoft())
		col = design.ColorBrandAccent()
	} else if btn.Pressed() {
		btn.Background(design.ColorWashActive())
		col = design.ColorForeground()
	} else if btn.Hovered() {
		btn.Background(design.ColorWashHover())
		col = design.ColorForeground()
	}

	btn.Children(func() {
		design.Icon(c, icon, 13.5, col)
	})
}

func renderMiniBarPillBtn(
	c *ui.Context,
	key, text, label, tip string,
	btnRadius float32,
	active, accentText, disabled bool,
	onClick func(),
) {
	btn := ui.ButtonBase(c.Key(key)).
		Height(24).
		Padding(0, 8).
		Radius(btnRadius).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Label(label).
		Tooltip(tip).
		Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if onClick != nil {
			btn.OnClick(onClick)
		}
	}

	fg := design.ColorMutedForeground()
	weight := 500
	if disabled {
		fg = design.ColorDisabled()
	} else if accentText {
		fg = design.ColorBrandAccent()
		if btn.Pressed() {
			btn.Background(design.ColorWashActive())
		} else if btn.Hovered() {
			btn.Background(design.ColorWashHover())
		}
	} else if active {
		btn.Background(design.ColorWashActive())
		fg = design.ColorForeground()
		weight = 600
	} else if btn.Pressed() {
		btn.Background(design.ColorWashActive())
		fg = design.ColorForeground()
	} else if btn.Hovered() {
		btn.Background(design.ColorWashHover())
		fg = design.ColorForeground()
	}

	btn.Children(func() {
		ui.Text(c, text).
			SingleLine().
			Font(theme.UIFamily()).
			FontSize(11.5).
			FontWeight(weight).
			TextColor(fg)
	})
}

func matchingTintForStroke(strokeToken string) string {
	switch strings.ToLower(strings.TrimSpace(strokeToken)) {
	case "#336df4":
		return "tint-blue"
	case "#10b981":
		return "tint-green"
	case "#d97706":
		return "tint-amber"
	case "#e11d48":
		return "tint-rose"
	case "#7c3aed":
		return "tint-violet"
	case "#64748b":
		return "tint-gray"
	default:
		return "paper"
	}
}

// renderSelectionMiniBar renders a contextual floating mini-bar directly above the selected
// element(s) whenever !readOnly && len(cv.selected) > 0 && cv.drag == nil && cv.inlineEdit == nil.
func (cv *Canvas) renderSelectionMiniBar(c *ui.Context, pal BoardPalette, readOnly bool) {
	if readOnly || len(cv.selected) == 0 || cv.drag != nil || cv.cardDrag != nil || cv.inlineEdit != nil {
		return
	}
	selectedElems := cv.selectedElements()
	if len(selectedElems) == 0 {
		return
	}
	selWorld, ok := SelectionBounds(cv.scene.Elements, cv.selected)
	if !ok {
		return
	}

	allSticky := true
	allImage := true
	allLocked := true
	hasFillable := false
	hasStrokeWidth := false

	for _, el := range selectedElems {
		if !el.Locked {
			allLocked = false
		}
		if el.Type != ElementSticky {
			allSticky = false
		}
		if el.Type != ElementImage {
			allImage = false
		}
		switch el.Type {
		case ElementRect, ElementEllipse, ElementDiamond:
			hasFillable = true
			hasStrokeWidth = true
		case ElementArrow, ElementLine, ElementPen:
			hasStrokeWidth = true
		}
	}

	singleNoteCard := len(selectedElems) == 1 && selectedElems[0].Type == ElementNoteCard

	// Estimate bar width for horizontal edge clamping inside [12, canvasW - barW - 12].
	var estW float32
	switch {
	case singleNoteCard:
		estW = 216
	case allSticky:
		estW = 204
	default:
		estW = 86 // Duplicate + Lock + Delete + paddings
		if !allImage {
			estW += 148 // 6 stroke color dots
		}
		if hasFillable {
			estW += 50 // Fill toggle
		}
		if hasStrokeWidth {
			estW += 146 // Thin / Medium / Bold
		}
	}

	activeVP := cv.displayVP
	if activeVP.Zoom <= 0 {
		activeVP = cv.scene.Viewport
	}
	topLeft := WorldToScreen(Point{X: selWorld.X, Y: selWorld.Y}, activeVP)
	botRight := WorldToScreen(Point{X: selWorld.X + selWorld.Width, Y: selWorld.Y + selWorld.Height}, activeVP)
	selCenterX := float32((topLeft.X + botRight.X) * 0.5)
	selTopY := float32(topLeft.Y)
	selBotY := float32(botRight.Y)

	left := selCenterX - estW*0.5
	if cv.canvasW > estW+24 {
		left = max(12, min(cv.canvasW-estW-12, left))
	} else {
		left = 12
	}

	top := selTopY - 44
	if selTopY < 60 {
		if cv.canvasH <= 0 || selBotY+44 <= cv.canvasH-72 {
			top = max(54, selBotY+10)
		} else {
			top = 54
		}
	} else if cv.canvasH > 160 && top > cv.canvasH-106 {
		top = max(54, cv.canvasH-106)
	}

	isGlass := theme.Surface() == theme.SurfaceGlass
	barRadius := float32(10)
	btnRadius := float32(7)
	if isGlass {
		barRadius = design.RadiusPill
		btnRadius = design.RadiusPill
	}

	bar := ui.Row(c).Key("wb-selection-bar").
		Absolute().
		Left(left).
		Top(top).
		Height(34).
		Padding(0, 8).
		Gap(3).
		NoWrap().
		AlignItems(ui.Center).
		Radius(barRadius).
		Background(design.ColorPopover()).
		Border(0.5, design.ColorSurfaceRim()).
		ZIndex(28).
		Transition(design.WithMotion(c, design.TransitionFloatingToolbar()))
	design.ApplyShadows(bar, design.ShadowPopover())
	blockCanvasScroll(bar)

	bar.Children(func() {
		if singleNoteCard {
			nc := selectedElems[0]
			isExpanded := nc.DisplayMode == NoteCardExpanded
			modeText := "Compact"
			modeTip := "Expand note card"
			if isExpanded {
				modeText = "Expanded"
				modeTip = "Collapse to compact card"
			}
			renderMiniBarPillBtn(
				c,
				"wb-sel-nc-mode",
				modeText,
				modeText,
				modeTip,
				btnRadius,
				false,
				false,
				nc.Locked,
				func() { cv.toggleNoteCardDisplayMode(nc.ID) },
			)

			renderHairlineDivider(c, 16, 3)

			if cv.deps.OpenNote != nil {
				noteID := nc.NoteID
				renderMiniBarPillBtn(
					c,
					"wb-sel-nc-open",
					"Open ↗",
					"Open note",
					"Open note",
					btnRadius,
					false,
					true,
					false,
					func() { cv.deps.OpenNote(noteID) },
				)
				renderHairlineDivider(c, 16, 3)
			}

			renderMiniBarActionIcon(
				c,
				"wb-sel-dup",
				"copy",
				"Duplicate",
				"Duplicate (⌘D)",
				btnRadius,
				false,
				false,
				false,
				cv.duplicateSelected,
			)
			renderMiniBarActionIcon(
				c,
				"wb-sel-del",
				"trash-2",
				"Delete",
				"Remove from canvas",
				btnRadius,
				true,
				false,
				nc.Locked,
				func() { cv.detachNoteCard(nc.ID) },
			)
			return
		}

		if allSticky {
			curTone := normalizeStickyTone(selectedElems[0].Tone)
			ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
				for _, name := range StickyToneOrder {
					toneName := name
					tc := pal.StickyTone(toneName)
					selected := curTone == StickyTone(toneName)
					title := "Sticky: " + tc.Label
					renderMiniBarColorDot(
						c,
						"wb-sel-sticky-"+toneName,
						title,
						tc.Bg,
						tc.Border,
						16,
						selected,
						allLocked,
						func() { cv.applyStickyTone(StickyTone(toneName)) },
					)
				}
			})

			renderHairlineDivider(c, 16, 3)

			renderMiniBarActionIcon(
				c,
				"wb-sel-dup",
				"copy",
				"Duplicate",
				"Duplicate (⌘D)",
				btnRadius,
				false,
				false,
				false,
				cv.duplicateSelected,
			)
			renderMiniBarActionIcon(
				c,
				"wb-sel-del",
				"trash-2",
				"Delete",
				"Delete (⌫)",
				btnRadius,
				true,
				false,
				allLocked,
				cv.deleteSelected,
			)
			return
		}

		first := selectedElems[0]
		if !allImage {
			curStrokeCol := ResolveStrokeColor(pal, first.StrokeColor)
			swatches := pal.StrokeSwatches
			if len(swatches) == 0 {
				swatches = pal.Strokes
			}
			ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
				for _, sw := range swatches {
					swatch := sw
					selected := strings.EqualFold(first.StrokeColor, swatch.Name) || swatch.Color == curStrokeCol
					title := "Stroke: " + swatch.Label
					renderMiniBarColorDot(
						c,
						"wb-sel-stroke-"+swatch.Name,
						title,
						swatch.Color,
						design.Alpha(design.ColorForeground(), 0.14),
						14,
						selected,
						allLocked,
						func() { cv.applyStrokeColor(swatch.Name) },
					)
				}
			})
		}

		if hasFillable {
			renderHairlineDivider(c, 16, 3)
			curFill := strings.ToLower(strings.TrimSpace(first.FillColor))
			isFilled := curFill != "" && curFill != "transparent" && curFill != "none"
			renderMiniBarPillBtn(
				c,
				"wb-sel-fill",
				"Fill",
				"Fill",
				"Toggle shape fill",
				btnRadius,
				isFilled,
				false,
				allLocked,
				func() {
					if isFilled {
						cv.applyFillColor("transparent")
					} else {
						cv.applyFillColor(matchingTintForStroke(first.StrokeColor))
					}
				},
			)
		}

		if hasStrokeWidth {
			renderHairlineDivider(c, 16, 3)
			curSW := first.StrokeWidth
			widths := []struct {
				id     string
				label  string
				val    float64
				active bool
			}{
				{"thin", "Thin", 1, curSW < 1.6},
				{"med", "Medium", 2, curSW >= 1.6 && curSW < 3},
				{"bold", "Bold", 4, curSW >= 3},
			}
			ui.Row(c).Gap(1).AlignItems(ui.Center).Children(func() {
				for _, w := range widths {
					spec := w
					renderMiniBarPillBtn(
						c,
						"wb-sel-sw-"+spec.id,
						spec.label,
						spec.label,
						spec.label+" stroke",
						btnRadius,
						spec.active,
						false,
						allLocked,
						func() { cv.applyStrokeWidth(spec.val) },
					)
				}
			})
		}

		if !allImage || hasFillable || hasStrokeWidth {
			renderHairlineDivider(c, 16, 3)
		}

		lockIcon := "lock"
		lockLabel := "Lock"
		if allLocked {
			lockIcon = resolveIconFallback("unlock", "lock-open")
			lockLabel = "Unlock"
		}

		renderMiniBarActionIcon(
			c,
			"wb-sel-dup",
			"copy",
			"Duplicate",
			"Duplicate (⌘D)",
			btnRadius,
			false,
			false,
			false,
			cv.duplicateSelected,
		)
		renderMiniBarActionIcon(
			c,
			"wb-sel-lock",
			lockIcon,
			lockLabel,
			lockLabel+" (⌘⇧L)",
			btnRadius,
			false,
			allLocked,
			false,
			cv.toggleLockSelected,
		)
		renderMiniBarActionIcon(
			c,
			"wb-sel-del",
			"trash-2",
			"Delete",
			"Delete (⌫)",
			btnRadius,
			true,
			false,
			allLocked,
			cv.deleteSelected,
		)
	})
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

// renderHelpDialog renders the Quiet.md keyboard shortcut help modal when '?' is pressed.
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
			lockIcon = resolveIconFallback("unlock", "lock-open")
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

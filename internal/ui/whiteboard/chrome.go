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

// contextMenuState tracks right-click menu coordinates, keyboard focus, and optional target element.
type contextMenuState struct {
	open        bool
	screenPt    Point
	worldPt     Point
	elementID   string // empty when right-clicking blank canvas
	activeIndex int    // index into enabled menu items (-1 = none highlighted yet)
}

func (cv *Canvas) openContextMenu(screenPt Point, elementID string) {
	cv.commitInlineEdit()
	cv.shapesMenuOpen = false
	cv.miniBarPopover = ""
	cv.noteCardMenuID = ""
	cv.ctxMenu = contextMenuState{
		open:        true,
		screenPt:    screenPt,
		worldPt:     ScreenToWorld(screenPt, cv.scene.Viewport),
		elementID:   elementID,
		activeIndex: -1,
	}
}

func (cv *Canvas) closeContextMenu() {
	cv.ctxMenu.open = false
	cv.ctxMenu.activeIndex = -1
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
	btnSize, btnRadius float32,
	active, disabled, hasSubmenu bool,
	onClick func(),
) {
	iconSize := float32(15)
	if btnSize < 30 {
		iconSize = 14
	}
	btn := ui.ButtonBase(c.Key(key)).
		Size(btnSize, btnSize).
		Radius(btnRadius).
		AlignItems(ui.Center).
		Justify(ui.Center).
		FocusRing(false).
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
		btn.ZIndex(1)
		iconCol = design.ColorDisabled()
	} else if active {
		iconCol = design.ColorBrandAccentForeground()
	} else {
		btn.ZIndex(1)
		if btn.Pressed() {
			btn.Background(design.ColorWashActive())
			iconCol = design.ColorForeground()
		} else if btn.Hovered() {
			btn.Background(design.ColorWashHover())
			iconCol = design.ColorForeground()
		}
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
		design.Icon(c, icon, iconSize, iconCol)
		if hasSubmenu {
			cueCol := design.Alpha(iconCol, 0.72)
			ui.Box(c).
				Absolute().Right(3).Bottom(3).
				Size(4, 4).
				PassThrough().
				Draw(func(p *ui.Painter, r ui.Rect) {
					var tri ui.Path
					tri.MoveTo(r.X+r.W, r.Y)
					tri.LineTo(r.X+r.W, r.Y+r.H)
					tri.LineTo(r.X, r.Y+r.H)
					tri.Close()
					p.FillPath(&tri, cueCol)
				})
		}
	})
}

// dockChromeMetrics returns responsive sizing & horizontal offsets so the bottom dock
// and zoom pill never overlap even on narrower canvases (down below 600pt).
func (cv *Canvas) dockChromeMetrics() (narrow, ultraNarrow bool, dockBtnSize, dockGap, dockPadX, dockH, dockLeft float32, dockCentered bool) {
	w := cv.canvasW
	if w <= 0 || w >= 840 {
		return false, false, 32, 3, 8, 44, 0, true
	}
	if w < 560 {
		return true, true, 28, 1.5, 4, 40, 0, true
	}
	// Narrow single-row mode (560 <= w < 840): compact dock (~379pt) + compact zoom pill including Snap toggle.
	const (
		btnSize  = float32(28)
		gap      = float32(2)
		padX     = float32(6)
		estDockW = 12*btnSize + 12*gap + 6.5 + 2*padX // ~378.5pt
		minGap   = float32(10)
	)
	zoomRight := float32(12 + 168) // 180pt for 600 <= w < 840
	if w < 600 {
		zoomRight = float32(8 + 154) // 162pt for 560 <= w < 600
	}
	centeredLeft := (w - estDockW) * 0.5
	if centeredLeft >= zoomRight+minGap {
		return true, false, btnSize, gap, padX, 40, 0, true
	}
	availLeft := zoomRight + minGap
	availW := w - availLeft - 12
	left := availLeft
	if availW > estDockW {
		left = availLeft + (availW-estDockW)*0.5
	} else {
		left = max(availLeft, w-estDockW-8)
	}
	return true, false, btnSize, gap, padX, 40, left, false
}

// renderBottomDock renders the single bottom-centered floating tool dock (and its floating
// Shapes popover 10pt above the dock when toggled).
func (cv *Canvas) renderBottomDock(c *ui.Context, readOnly bool) {
	if readOnly {
		return
	}

	dockRadius := design.RadiusPill
	btnRadius := design.RadiusPill

	narrow, _, btnSize, dockGap, dockPadX, dockH, dockLeft, dockCentered := cv.dockChromeMetrics()
	popBottom := float32(16) + dockH + 10

	// Consolidated Shapes popover floating 10pt ABOVE the dock.
	popWrap := ui.Row(c).Key("wb-shapes-popover-wrap").
		Absolute().
		Bottom(popBottom).
		PassThrough().
		ZIndex(35)
	if dockCentered {
		popWrap.Left(0).Right(0).Justify(ui.Center)
	} else {
		const estPopW = float32(452)
		if cv.canvasW > 0 && cv.canvasW-24 < estPopW {
			popWrap.Left(12).Right(12).Justify(ui.Center)
		} else {
			popLeft := max(12, dockLeft-12)
			if cv.canvasW > 0 {
				maxLeft := max(12, cv.canvasW-estPopW-12)
				if popLeft > maxLeft {
					popLeft = maxLeft
				}
			}
			popWrap.Left(popLeft).Right(12).Justify(ui.Start)
		}
	}

	popWrap.Children(func() {
		if !cv.shapesMenuOpen {
			return
		}
		pop := ui.Row(c).Key("wb-shapes-popover").
			Height(38).
			Padding(0, 6).
			Gap(2).
			AlignItems(ui.Center).
			Transition(design.WithMotion(c, design.TransitionFloatingToolbar()))
		if cv.canvasW > 48 {
			pop.MaxWidth(cv.canvasW - 24)
		}
		design.ApplyLiquidGlass(c, pop, design.GlassPopover, dockRadius)
		blockCanvasScroll(pop)

		pop.Children(func() {
			for _, spec := range shapePopoverTools {
				sp := spec
				active := cv.tool == sp.tool
				tip := fmt.Sprintf("%s (%s)", sp.label, sp.shortcut)
				item := ui.ButtonBase(c.Key("wb-shape-"+string(sp.tool))).
					Height(28).
					Padding(0, 10).
					Gap(6).
					Radius(btnRadius).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					FocusRing(false).
					Label(sp.label).
					Tooltip(tip).
					Transition(design.WithMotion(c, design.TransitionColors())).
					OnClick(func() {
						cv.closeContextMenu()
						cv.miniBarPopover = ""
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
		PassThrough().
		ZIndex(30)
	if dockCentered {
		wrapper.Left(0).Right(0).Justify(ui.Center)
	} else {
		wrapper.Left(dockLeft)
	}

	wrapper.Children(func() {
		dock := ui.Row(c).Key("wb-dock").
			Height(dockH).
			Padding(0, dockPadX).
			Gap(dockGap).
			AlignItems(ui.Center)
		design.ApplyLiquidGlass(c, dock, design.GlassPill, dockRadius)
		blockCanvasScroll(dock)

		dock.Children(func() {
			activateTool := func(sp dockToolSpec) {
				cv.closeContextMenu()
				cv.shapesMenuOpen = false
				cv.miniBarPopover = ""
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

			// Strictly one active dock pill per frame so TransitionMatchedIndicator("wb-dock")
			// glides cleanly between tools, the Shapes popover, and the Note Picker without collision.
			pickerActive := cv.picker.open
			shapesActive := !pickerActive && (cv.shapesMenuOpen || isConsolidatedShapeTool(cv.tool))

			// 1. Select & Pan
			for _, sp := range dockTools[:2] {
				spec := sp
				renderDockIconButton(
					c,
					"wb-tool-"+string(spec.tool),
					spec.icon,
					spec.label,
					fmt.Sprintf("%s (%s)", spec.label, spec.shortcut),
					btnSize,
					btnRadius,
					!pickerActive && !cv.shapesMenuOpen && cv.tool == spec.tool,
					false,
					false,
					func() { activateTool(spec) },
				)
			}

			// 2. Consolidated Shapes button (subtle corner cue shows it opens a 5-shape menu)
			renderDockIconButton(
				c,
				"wb-tool-shapes",
				activeShapeIcon(cv.tool),
				"Shapes",
				"Shapes (R / O / D / L / F)",
				btnSize,
				btnRadius,
				shapesActive,
				false,
				true,
				func() {
					cv.closeContextMenu()
					cv.miniBarPopover = ""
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
				active := !pickerActive && !cv.shapesMenuOpen && cv.tool == spec.tool && spec.tool != ToolNoteCard && spec.tool != ToolImage
				if spec.tool == ToolNoteCard && pickerActive {
					active = true
				}
				renderDockIconButton(
					c,
					"wb-tool-"+string(spec.tool),
					iconName,
					spec.label,
					fmt.Sprintf("%s (%s)", spec.label, spec.shortcut),
					btnSize,
					btnRadius,
					active,
					false,
					false,
					func() { activateTool(spec) },
				)
			}

			// 4. Hairline separator + Single Undo / Redo
			divMargin := float32(4)
			if narrow {
				divMargin = 2.5
			}
			renderHairlineDivider(c, 20, divMargin)

			renderDockIconButton(
				c,
				"wb-dock-undo",
				resolveIconFallback("undo-2", "undo"),
				"Undo",
				"Undo (⌘Z)",
				btnSize,
				btnRadius,
				false,
				!cv.CanUndo(),
				false,
				cv.Undo,
			)
			renderDockIconButton(
				c,
				"wb-dock-redo",
				resolveIconFallback("redo-2", "redo"),
				"Redo",
				"Redo (⌘⇧Z)",
				btnSize,
				btnRadius,
				false,
				!cv.CanRedo(),
				false,
				cv.Redo,
			)
		})
	})
}

// renderZoomPill renders the calm bottom-left viewport & help cluster (−, 100%, +, Fit, Shortcuts).
func (cv *Canvas) renderZoomPill(c *ui.Context) {
	pillRadius := design.RadiusPill
	btnRadius := design.RadiusPill

	narrow, ultraNarrow, _, _, _, _, _, _ := cv.dockChromeMetrics()
	pillLeft := float32(18)
	pillBottom := float32(16)
	pillGap := float32(2)
	zoomBtnSize := float32(24)
	resetMinW := float32(44)
	resetPadX := float32(6)
	divMargin := float32(2)
	if narrow {
		pillLeft = 12
		pillGap = 1
		zoomBtnSize = 22
		resetMinW = 38
		resetPadX = 4
		divMargin = 1.5
		if !ultraNarrow && cv.canvasW > 0 && cv.canvasW < 600 {
			pillLeft = 8
			zoomBtnSize = 20
			resetMinW = 34
			resetPadX = 3
			divMargin = 1
		}
	}
	if ultraNarrow {
		pillBottom = 64
	}

	pill := ui.Row(c).Key("wb-zoom-pill").
		Absolute().
		Bottom(pillBottom).
		Left(pillLeft).
		Height(32).
		Padding(0, 4).
		Gap(pillGap).
		AlignItems(ui.Center).
		ZIndex(25)
	design.ApplyLiquidGlass(c, pill, design.GlassPill, pillRadius)
	blockCanvasScroll(pill)

	pill.Children(func() {
		renderZoomIconBtn := func(key, icon, label, tip string, active, disabled bool, onClick func()) {
			cursor := ui.CursorPointer
			if disabled {
				cursor = ui.CursorDefault
			}
			b := ui.ButtonBase(c.Key(key)).
				Size(zoomBtnSize, zoomBtnSize).
				Radius(btnRadius).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(cursor).
				Disabled(disabled).
				FocusRing(false).
				Label(label).
				Tooltip(tip).
				Transition(design.WithMotion(c, design.TransitionColors()))
			if !disabled {
				b.OnClick(onClick)
			}
			col := design.ColorMutedForeground()
			if disabled {
				col = design.Alpha(col, 0.38)
			} else if active {
				b.Background(design.ColorBrandAccentSoft())
				col = design.ColorBrandAccent()
			} else if b.Pressed() {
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

		curZoom := ClampZoom(cv.scene.Viewport.Zoom)
		atMinZoom := curZoom <= MinZoom+1e-6
		atMaxZoom := curZoom >= MaxZoom-1e-6

		renderZoomIconBtn("wb-zoom-out", "minus", "Zoom out", "Zoom out (⌘-)", false, atMinZoom, cv.ZoomOut)

		resetBtn := ui.ButtonBase(c.Key("wb-zoom-reset")).
			Height(zoomBtnSize).
			MinWidth(resetMinW).
			Padding(0, resetPadX).
			Radius(btnRadius).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Cursor(ui.CursorPointer).
			FocusRing(false).
			Label("Reset zoom").
			Tooltip("Reset zoom (⌘0)").
			Transition(design.WithMotion(c, design.TransitionColors())).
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

		renderZoomIconBtn("wb-zoom-in", "plus", "Zoom in", "Zoom in (⌘+)", false, atMaxZoom, cv.ZoomIn)

		renderHairlineDivider(c, 16, divMargin)

		renderZoomIconBtn(
			"wb-zoom-fit",
			resolveIconFallback("scan", "maximize"),
			"Fit to canvas",
			"Fit to canvas (⇧1)",
			false,
			false,
			cv.ZoomFit,
		)
		snapTip := "Snap to grid: Off"
		if cv.gridSnap {
			snapTip = "Snap to grid: On"
		}
		renderZoomIconBtn(
			"wb-zoom-snap",
			resolveIconFallback("layout-grid", "hash"),
			"Snap to grid",
			snapTip,
			cv.gridSnap,
			false,
			func() { cv.gridSnap = !cv.gridSnap },
		)
		renderZoomIconBtn(
			"wb-zoom-help",
			resolveIconFallback("help-circle", "circle-help"),
			"Keyboard shortcuts",
			"Keyboard shortcuts (?)",
			cv.helpOpen,
			false,
			func() { cv.helpOpen = !cv.helpOpen },
		)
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
		FocusRing(false).
		Label(label).
		Tooltip(label).
		Disabled(disabled).
		Border(1.75, ui.Color{}).
		Transition(design.WithMotion(c, design.TransitionColors()))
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
		FocusRing(false).
		Label(label).
		Tooltip(tip).
		Disabled(disabled).
		Transition(design.WithMotion(c, design.TransitionColors()))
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

func renderMiniBarFillSwatch(
	c *ui.Context,
	key, label, tip string,
	fillCol ui.Color,
	isNone, selected, disabled bool,
	onClick func(),
) {
	const (
		swatchSize = float32(14)
		outerSize  = float32(20)
	)
	btn := ui.ButtonBase(c.Key(key)).
		Size(outerSize, outerSize).
		Radius(6).
		AlignItems(ui.Center).
		Justify(ui.Center).
		FocusRing(false).
		Label(label).
		Tooltip(tip).
		Disabled(disabled).
		Border(1.75, ui.Color{}).
		Transition(design.WithMotion(c, design.TransitionColors()))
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

	borderCol := design.Alpha(design.ColorForeground(), 0.22)
	bgNone := design.ColorBackground()
	slashCol := design.Alpha(design.ColorDestructive(), 0.85)
	if disabled {
		slashCol = design.ColorDisabled()
	}

	btn.Children(func() {
		if isNone {
			ui.Box(c).Size(swatchSize, swatchSize).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, bgNone, 3.5)
				p.Stroke(r, borderCol, 3.5, 0.9)
				var slash ui.Path
				slash.MoveTo(r.X+2.5, r.Y+r.H-2.5)
				slash.LineTo(r.X+r.W-2.5, r.Y+2.5)
				p.StrokePath(&slash, 1.35, slashCol)
			})
			return
		}
		ui.Box(c).
			Size(swatchSize, swatchSize).
			Radius(3.5).
			Background(fillCol).
			Border(0.75, borderCol)
	})
}

func renderMiniBarStrokeWidthBtn(
	c *ui.Context,
	key, label, tip string,
	barHeight, btnRadius float32,
	active, disabled bool,
	onClick func(),
) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(26, 24).
		Radius(btnRadius).
		AlignItems(ui.Center).
		Justify(ui.Center).
		FocusRing(false).
		Label(label).
		Tooltip(tip).
		Disabled(disabled).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if onClick != nil {
			btn.OnClick(onClick)
		}
	}

	barCol := design.ColorMutedForeground()
	if disabled {
		barCol = design.ColorDisabled()
	} else if active {
		btn.Background(design.ColorBrandAccentSoft())
		barCol = design.ColorBrandAccent()
	} else if btn.Pressed() {
		btn.Background(design.ColorWashActive())
		barCol = design.ColorForeground()
	} else if btn.Hovered() {
		btn.Background(design.ColorWashHover())
		barCol = design.ColorForeground()
	}

	btn.Children(func() {
		ui.Box(c).
			Width(14).
			Height(barHeight).
			Radius(barHeight / 2).
			Background(barCol)
	})
}

func renderMiniBarPainterBtn(
	c *ui.Context,
	key, label, tip string,
	btnRadius float32,
	active, disabled bool,
	onClick func(),
	draw func(p *ui.Painter, r ui.Rect, col ui.Color),
) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(26, 24).
		Radius(btnRadius).
		AlignItems(ui.Center).
		Justify(ui.Center).
		FocusRing(false).
		Label(label).
		Tooltip(tip).
		Disabled(disabled).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if onClick != nil {
			btn.OnClick(onClick)
		}
	}

	col := design.ColorMutedForeground()
	if disabled {
		col = design.ColorDisabled()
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
		ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
			draw(p, r, col)
		})
	})
}

func renderMiniBarPopoverTrigger(
	c *ui.Context,
	key, label, tip string,
	btnRadius float32,
	open, disabled bool,
	onClick func(),
	content func(),
) {
	btn := ui.ButtonBase(c.Key(key)).
		Height(26).
		Padding(0, 5, 0, 6).
		Gap(3).
		Radius(btnRadius).
		Row().
		AlignItems(ui.Center).
		Justify(ui.Center).
		FocusRing(false).
		Label(label).
		Tooltip(tip).
		Disabled(disabled).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if !disabled {
		btn.Cursor(ui.CursorPointer)
		if onClick != nil {
			btn.OnClick(onClick)
		}
	}
	chevCol := design.ColorMutedForeground()
	if disabled {
		chevCol = design.ColorDisabled()
	} else if open {
		btn.Background(design.ColorBrandAccentSoft())
		chevCol = design.ColorBrandAccent()
	} else if btn.Pressed() {
		btn.Background(design.ColorWashActive())
		chevCol = design.ColorForeground()
	} else if btn.Hovered() {
		btn.Background(design.ColorWashHover())
		chevCol = design.ColorForeground()
	}
	btn.Children(func() {
		content()
		design.Icon(c, "chevron-down", 10, chevCol)
	})
}

func renderMiniBarSectionLabel(c *ui.Context, text string) {
	ui.Text(c, text).
		SingleLine().
		Font(theme.UIFamily()).
		FontSize(10.5).
		FontWeight(500).
		TextColor(design.ColorMutedForeground())
}

func (cv *Canvas) renderMiniBarGroupButton(c *ui.Context, btnRadius float32) {
	isUngroup := cv.CanUngroupSelected() && (cv.AllSelectedSameGroup() || !cv.CanGroupSelected())
	groupIcon := resolveIconFallback("shapes", "board")
	if isUngroup {
		renderMiniBarActionIcon(
			c,
			"wb-sel-group",
			groupIcon,
			"Ungroup",
			"Ungroup (⌘⇧G)",
			btnRadius,
			false,
			true,
			false,
			cv.UngroupSelected,
		)
		return
	}
	renderMiniBarActionIcon(
		c,
		"wb-sel-group",
		groupIcon,
		"Group",
		"Group (⌘G)",
		btnRadius,
		false,
		false,
		!cv.CanGroupSelected(),
		cv.GroupSelected,
	)
}

// renderSelectionMiniBar renders a compact contextual floating mini-bar directly above the selected
// element(s) whenever !readOnly && len(cv.selected) > 0 && cv.drag == nil && cv.inlineEdit == nil.
// Style choices (stroke color/width/style, fill color, connector routing/arrowheads) open in crisp
// labeled popovers so the floating row stays calm (~5–8 controls) and never clips on narrow canvases.
func (cv *Canvas) renderSelectionMiniBar(c *ui.Context, pal BoardPalette, readOnly bool) {
	if readOnly || len(cv.selected) == 0 || cv.drag != nil || cv.cardDrag != nil || cv.inlineEdit != nil {
		cv.miniBarPopover = ""
		return
	}
	selectedElems := cv.selectedElements()
	if len(selectedElems) == 0 {
		cv.miniBarPopover = ""
		return
	}
	selWorld, ok := SelectionBounds(cv.scene.Elements, cv.selected)
	if !ok {
		return
	}

	selKey := strings.Join(cv.SelectedIDs(), ",")
	if selKey != cv.miniBarSelKey {
		cv.miniBarSelKey = selKey
		cv.miniBarPopover = ""
	}

	allSticky := true
	allImage := true
	allText := true
	allConnector := true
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
		if el.Type != ElementText {
			allText = false
		}
		if el.Type != ElementArrow && el.Type != ElementLine {
			allConnector = false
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
	if singleNoteCard || allSticky || allImage {
		cv.miniBarPopover = ""
	} else {
		switch cv.miniBarPopover {
		case "fill":
			if !hasFillable || len(pal.Fills) == 0 {
				cv.miniBarPopover = ""
			}
		case "connector":
			if !allConnector {
				cv.miniBarPopover = ""
			}
		}
	}

	showGroupBtn := len(selectedElems) >= 2 || cv.CanUngroupSelected()

	// Estimate compact bar width for horizontal edge clamping inside [12, canvasW - barW - 12].
	var estW float32
	switch {
	case singleNoteCard:
		estW = 156
	case allSticky:
		estW = 234
		if showGroupBtn {
			estW += 29
		}
	default:
		estW = 104 // Duplicate + Lock + Delete + paddings
		if showGroupBtn {
			estW += 29
		}
		hasStyleTrigger := false
		if !allImage {
			estW += 40 // Stroke / Text color swatch trigger
			hasStyleTrigger = true
		}
		if hasFillable && len(pal.Fills) > 0 {
			estW += 40 // Fill swatch trigger
			hasStyleTrigger = true
		}
		if allConnector {
			estW += 40 // Connector routing & arrowheads trigger
			hasStyleTrigger = true
		}
		if hasStyleTrigger {
			estW += 10 // Divider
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

	minTop := design.SurfaceHeaderBottom() + 8
	top := selTopY - 44
	if top < minTop {
		if cv.canvasH <= 0 || selBotY+44 <= cv.canvasH-72 {
			top = max(minTop, selBotY+10)
		} else {
			top = minTop
		}
	} else if cv.canvasH > 160 && top > cv.canvasH-106 {
		top = max(minTop, cv.canvasH-106)
	}

	barRadius := design.RadiusPill
	btnRadius := design.RadiusPill

	bar := ui.Row(c).Key("wb-selection-bar").
		Absolute().
		Left(left).
		Top(top).
		Height(34).
		Padding(0, 8).
		Gap(3).
		NoWrap().
		AlignItems(ui.Center).
		ZIndex(28).
		Transition(design.WithMotion(c, design.TransitionFloatingToolbar()))
	design.ApplyLiquidGlass(c, bar, design.GlassPopover, barRadius)
	blockCanvasScroll(bar)

	bar.Children(func() {
		if singleNoteCard {
			nc := selectedElems[0]
			isExpanded := nc.DisplayMode == NoteCardExpanded
			modeIcon := resolveIconFallback("maximize-2", "maximize")
			modeLabel := "Expand card"
			if isExpanded {
				modeIcon = resolveIconFallback("minimize-2", "minimize")
				modeLabel = "Collapse card"
			}
			renderMiniBarActionIcon(
				c,
				"wb-sel-nc-mode",
				modeIcon,
				modeLabel,
				modeLabel,
				btnRadius,
				false,
				false,
				nc.Locked,
				func() { cv.toggleNoteCardDisplayMode(nc.ID) },
			)

			// Both compact and expanded NoteCards expose an open-note icon directly in the card header.
			renderHairlineDivider(c, 16, 3)

			lockIcon := "lock"
			lockLabel := "Lock"
			if nc.Locked {
				lockIcon = resolveIconFallback("lock-open", "lock")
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
				nc.Locked,
				false,
				cv.ToggleLockSelected,
			)
			renderMiniBarActionIcon(
				c,
				"wb-sel-del",
				"unlink",
				"Remove from canvas",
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

			lockIcon := "lock"
			lockLabel := "Lock"
			if allLocked {
				lockIcon = resolveIconFallback("lock-open", "lock")
				lockLabel = "Unlock"
			}

			if showGroupBtn {
				cv.renderMiniBarGroupButton(c, btnRadius)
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
				cv.ToggleLockSelected,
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
			strokeLabel := "Stroke color"
			if allText {
				strokeLabel = "Text color"
			} else if hasStrokeWidth {
				strokeLabel = "Stroke color & width"
			}
			isOpen := cv.miniBarPopover == "stroke"
			renderMiniBarPopoverTrigger(
				c,
				"wb-sel-stroke-btn",
				strokeLabel,
				strokeLabel,
				btnRadius,
				isOpen,
				allLocked,
				func() {
					if cv.miniBarPopover == "stroke" {
						cv.miniBarPopover = ""
					} else {
						cv.miniBarPopover = "stroke"
					}
				},
				func() {
					if allText {
						ui.Box(c).
							Size(13, 13).
							Radius(design.RadiusPill).
							Background(curStrokeCol).
							Border(0.75, design.Alpha(design.ColorForeground(), 0.18))
					} else {
						ringW := float32(2.2)
						if first.StrokeWidth < 1.6 {
							ringW = 1.6
						} else if first.StrokeWidth >= 3 {
							ringW = 3.0
						}
						ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
							inset := ringW * 0.5
							ringRect := ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - ringW, H: r.H - ringW}
							p.Stroke(ringRect, curStrokeCol, ringRect.W*0.5, ringW)
						})
					}
				},
			)
		}

		if hasFillable && len(pal.Fills) > 0 {
			curFill := strings.ToLower(strings.TrimSpace(first.FillColor))
			curFillIsNone := curFill == "" || curFill == "transparent" || curFill == "none"
			curFillCol := ResolveFillColor(pal, first.FillColor)
			borderCol := design.Alpha(design.ColorForeground(), 0.24)
			bgNone := design.ColorBackground()
			slashCol := design.Alpha(design.ColorDestructive(), 0.85)
			if allLocked {
				slashCol = design.ColorDisabled()
			}
			isOpen := cv.miniBarPopover == "fill"
			renderMiniBarPopoverTrigger(
				c,
				"wb-sel-fill-btn",
				"Fill color",
				"Fill color",
				btnRadius,
				isOpen,
				allLocked,
				func() {
					if cv.miniBarPopover == "fill" {
						cv.miniBarPopover = ""
					} else {
						cv.miniBarPopover = "fill"
					}
				},
				func() {
					if curFillIsNone {
						ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
							p.Fill(r, bgNone, 3.5)
							p.Stroke(r, borderCol, 3.5, 0.9)
							var slash ui.Path
							slash.MoveTo(r.X+2.5, r.Y+r.H-2.5)
							slash.LineTo(r.X+r.W-2.5, r.Y+2.5)
							p.StrokePath(&slash, 1.35, slashCol)
						})
					} else {
						ui.Box(c).
							Size(14, 14).
							Radius(3.5).
							Background(curFillCol).
							Border(0.75, borderCol)
					}
				},
			)
		}

		if allConnector {
			curRouting := NormalizeConnectorRouting(string(first.Routing))
			hasStart := first.StartArrowhead == ArrowheadArrow
			hasEnd := first.EndArrowhead == ArrowheadArrow
			previewCol := design.ColorForeground()
			if allLocked {
				previewCol = design.ColorDisabled()
			}
			isOpen := cv.miniBarPopover == "connector"
			renderMiniBarPopoverTrigger(
				c,
				"wb-sel-conn-btn",
				"Connector style",
				"Connector routing & arrowheads",
				btnRadius,
				isOpen,
				allLocked,
				func() {
					if cv.miniBarPopover == "connector" {
						cv.miniBarPopover = ""
					} else {
						cv.miniBarPopover = "connector"
					}
				},
				func() {
					ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
						var path ui.Path
						switch curRouting {
						case RoutingCurved:
							path.MoveTo(r.X+2, r.Y+r.H-2.5)
							path.QuadTo(r.X+2, r.Y+2.5, r.X+r.W-2, r.Y+2.5)
						case RoutingOrthogonal:
							midX := r.X + r.W*0.5
							path.MoveTo(r.X+2, r.Y+r.H-2.5)
							path.LineTo(midX, r.Y+r.H-2.5)
							path.LineTo(midX, r.Y+2.5)
							path.LineTo(r.X+r.W-2, r.Y+2.5)
						default:
							path.MoveTo(r.X+2, r.Y+r.H-2.5)
							path.LineTo(r.X+r.W-2, r.Y+2.5)
						}
						if curRouting == RoutingOrthogonal {
							if hasEnd {
								path.MoveTo(r.X+r.W-5, r.Y+0.5)
								path.LineTo(r.X+r.W-2, r.Y+2.5)
								path.LineTo(r.X+r.W-5, r.Y+4.5)
							}
							if hasStart {
								path.MoveTo(r.X+5, r.Y+r.H-4.5)
								path.LineTo(r.X+2, r.Y+r.H-2.5)
								path.LineTo(r.X+5, r.Y+r.H-0.5)
							}
						} else {
							if hasEnd {
								path.MoveTo(r.X+r.W-5.5, r.Y+2.5)
								path.LineTo(r.X+r.W-2, r.Y+2.5)
								path.LineTo(r.X+r.W-2, r.Y+6)
							}
							if hasStart {
								path.MoveTo(r.X+2, r.Y+r.H-6)
								path.LineTo(r.X+2, r.Y+r.H-2.5)
								path.LineTo(r.X+5.5, r.Y+r.H-2.5)
							}
						}
						p.StrokePath(&path, 1.5, previewCol)
					})
				},
			)
		}

		if !allImage || hasFillable || allConnector {
			renderHairlineDivider(c, 16, 3)
		}

		lockIcon := "lock"
		lockLabel := "Lock"
		if allLocked {
			lockIcon = resolveIconFallback("lock-open", "lock")
			lockLabel = "Unlock"
		}

		if showGroupBtn {
			cv.renderMiniBarGroupButton(c, btnRadius)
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
			cv.ToggleLockSelected,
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

	// Render expanded style popover cleanly below/above the compact selection mini-bar.
	if cv.miniBarPopover == "" || singleNoteCard || allSticky || allImage {
		return
	}
	first := selectedElems[0]
	var popW, popEstH float32
	switch cv.miniBarPopover {
	case "stroke":
		popW = 196
		if hasStrokeWidth {
			popEstH = 104
		} else {
			popEstH = 58
		}
	case "fill":
		popW = 196
		popEstH = 58
	case "connector":
		popW = 224
		popEstH = 62
	default:
		return
	}
	popLeft := left
	if cv.canvasW > popW+24 {
		popLeft = max(12, min(cv.canvasW-popW-12, popLeft))
	} else {
		popLeft = 12
	}
	minPopTop := design.SurfaceHeaderBottom() + 8
	popTop := top + 40
	if cv.canvasH > 0 && popTop+popEstH > cv.canvasH-72 && top-popEstH-6 >= minPopTop {
		popTop = top - popEstH - 6
	}

	pop := design.NewPopover("wb-sel-popover-"+cv.miniBarPopover).
		Padded().
		Width(popW).
		Render(c, func(c *ui.Context) {
			switch cv.miniBarPopover {
			case "stroke":
				sectionTitle := "Stroke"
				prefix := "Stroke: "
				if allText {
					sectionTitle = "Text color"
					prefix = "Text color: "
				}
				curStrokeCol := ResolveStrokeColor(pal, first.StrokeColor)
				swatches := pal.StrokeSwatches
				if len(swatches) == 0 {
					swatches = pal.Strokes
				}
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						renderMiniBarSectionLabel(c, sectionTitle)
						ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
							for _, sw := range swatches {
								swatch := sw
								selected := strings.EqualFold(first.StrokeColor, swatch.Name) || swatch.Color == curStrokeCol
								title := prefix + swatch.Label
								renderMiniBarColorDot(
									c,
									"wb-sel-stroke-"+swatch.Name,
									title,
									swatch.Color,
									design.Alpha(design.ColorForeground(), 0.14),
									15,
									selected,
									allLocked,
									func() { cv.applyStrokeColor(swatch.Name) },
								)
							}
						})
					})
					if hasStrokeWidth {
						curSW := first.StrokeWidth
						widths := []struct {
							id     string
							label  string
							val    float64
							barH   float32
							active bool
						}{
							{"thin", "Thin stroke", 1, 1.5, curSW < 1.6},
							{"med", "Medium stroke", 2, 2.5, curSW >= 1.6 && curSW < 3},
							{"bold", "Bold stroke", 4, 4.0, curSW >= 3},
						}
						curDashed := first.StrokeStyle == StrokeDashed
						ui.Row(c).FillWidth().AlignItems(ui.Start).Justify(ui.SpaceBetween).Gap(8).Children(func() {
							ui.Column(c).Gap(4).Children(func() {
								renderMiniBarSectionLabel(c, "Width")
								ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
									for _, w := range widths {
										spec := w
										renderMiniBarStrokeWidthBtn(
											c,
											"wb-sel-sw-"+spec.id,
											spec.label,
											spec.label,
											spec.barH,
											btnRadius,
											spec.active,
											allLocked,
											func() { cv.applyStrokeWidth(spec.val) },
										)
									}
								})
							})
							ui.Column(c).Gap(4).Children(func() {
								renderMiniBarSectionLabel(c, "Style")
								ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
									renderMiniBarPainterBtn(
										c,
										"wb-sel-style-solid",
										"Solid",
										"Solid stroke",
										btnRadius,
										!curDashed,
										allLocked,
										func() { cv.applyStrokeStyle(StrokeSolid) },
										func(p *ui.Painter, r ui.Rect, col ui.Color) {
											cy := r.Y + r.H/2
											var path ui.Path
											path.MoveTo(r.X+1, cy)
											path.LineTo(r.X+r.W-1, cy)
											p.StrokePath(&path, 1.75, col)
										},
									)
									renderMiniBarPainterBtn(
										c,
										"wb-sel-style-dashed",
										"Dashed",
										"Dashed stroke",
										btnRadius,
										curDashed,
										allLocked,
										func() { cv.applyStrokeStyle(StrokeDashed) },
										func(p *ui.Painter, r ui.Rect, col ui.Color) {
											cy := r.Y + r.H/2
											var path ui.Path
											path.MoveTo(r.X+1, cy)
											path.LineTo(r.X+4, cy)
											path.MoveTo(r.X+5.5, cy)
											path.LineTo(r.X+8.5, cy)
											path.MoveTo(r.X+10, cy)
											path.LineTo(r.X+13, cy)
											p.StrokePath(&path, 1.75, col)
										},
									)
								})
							})
						})
					}
				})

			case "fill":
				curFill := strings.ToLower(strings.TrimSpace(first.FillColor))
				curFillIsNone := curFill == "" || curFill == "transparent" || curFill == "none"
				curFillCol := ResolveFillColor(pal, first.FillColor)
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					renderMiniBarSectionLabel(c, "Fill")
					ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
						for _, sw := range pal.Fills {
							swatch := sw
							isNone := strings.EqualFold(swatch.Name, "transparent")
							selected := false
							label := "Fill: " + swatch.Label
							tip := "Fill: " + swatch.Label
							if isNone {
								selected = curFillIsNone
								label = "Fill: No fill"
								tip = "No fill"
							} else if !curFillIsNone {
								selected = strings.EqualFold(curFill, swatch.Name) || (swatch.Color.A > 0 && swatch.Color == curFillCol)
							}
							renderMiniBarFillSwatch(
								c,
								"wb-sel-fill-"+swatch.Name,
								label,
								tip,
								swatch.Color,
								isNone,
								selected,
								allLocked,
								func() { cv.applyFillColor(swatch.Name) },
							)
						}
					})
				})

			case "connector":
				curRouting := NormalizeConnectorRouting(string(first.Routing))
				hasStart := first.StartArrowhead == ArrowheadArrow
				hasEnd := first.EndArrowhead == ArrowheadArrow
				ui.Row(c).FillWidth().AlignItems(ui.Start).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					ui.Column(c).Gap(4).Children(func() {
						renderMiniBarSectionLabel(c, "Routing")
						ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
							renderMiniBarPainterBtn(
								c,
								"wb-sel-route-straight",
								"Straight",
								"Straight connector",
								btnRadius,
								curRouting == RoutingStraight,
								allLocked,
								func() { cv.applyConnectorRouting(RoutingStraight) },
								func(p *ui.Painter, r ui.Rect, col ui.Color) {
									var path ui.Path
									path.MoveTo(r.X+2, r.Y+r.H-2)
									path.LineTo(r.X+r.W-2, r.Y+2)
									p.StrokePath(&path, 1.6, col)
								},
							)
							renderMiniBarPainterBtn(
								c,
								"wb-sel-route-curved",
								"Curved",
								"Curved connector",
								btnRadius,
								curRouting == RoutingCurved,
								allLocked,
								func() { cv.applyConnectorRouting(RoutingCurved) },
								func(p *ui.Painter, r ui.Rect, col ui.Color) {
									var path ui.Path
									path.MoveTo(r.X+2, r.Y+r.H-2)
									path.QuadTo(r.X+2, r.Y+2, r.X+r.W-2, r.Y+2)
									p.StrokePath(&path, 1.6, col)
								},
							)
							renderMiniBarPainterBtn(
								c,
								"wb-sel-route-orthogonal",
								"Orthogonal",
								"Orthogonal connector",
								btnRadius,
								curRouting == RoutingOrthogonal,
								allLocked,
								func() { cv.applyConnectorRouting(RoutingOrthogonal) },
								func(p *ui.Painter, r ui.Rect, col ui.Color) {
									midX := r.X + r.W*0.5
									var path ui.Path
									path.MoveTo(r.X+1.5, r.Y+r.H-2.5)
									path.LineTo(midX, r.Y+r.H-2.5)
									path.LineTo(midX, r.Y+2.5)
									path.LineTo(r.X+r.W-1.5, r.Y+2.5)
									p.StrokePath(&path, 1.6, col)
								},
							)
						})
					})
					ui.Column(c).Gap(4).Children(func() {
						renderMiniBarSectionLabel(c, "Arrowheads")
						ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
							renderMiniBarPainterBtn(
								c,
								"wb-sel-head-none",
								"No arrowheads",
								"No arrowheads",
								btnRadius,
								!hasStart && !hasEnd,
								allLocked,
								func() { cv.applyConnectorArrowheads(ArrowheadNone, ArrowheadNone) },
								func(p *ui.Painter, r ui.Rect, col ui.Color) {
									cy := r.Y + r.H/2
									var path ui.Path
									path.MoveTo(r.X+1.5, cy)
									path.LineTo(r.X+r.W-1.5, cy)
									p.StrokePath(&path, 1.6, col)
								},
							)
							renderMiniBarPainterBtn(
								c,
								"wb-sel-head-end",
								"End arrow",
								"End arrow",
								btnRadius,
								!hasStart && hasEnd,
								allLocked,
								func() { cv.applyConnectorArrowheads(ArrowheadNone, ArrowheadArrow) },
								func(p *ui.Painter, r ui.Rect, col ui.Color) {
									cy := r.Y + r.H/2
									var path ui.Path
									path.MoveTo(r.X+1.5, cy)
									path.LineTo(r.X+r.W-2, cy)
									path.MoveTo(r.X+r.W-5.2, cy-3.2)
									path.LineTo(r.X+r.W-1.8, cy)
									path.LineTo(r.X+r.W-5.2, cy+3.2)
									p.StrokePath(&path, 1.5, col)
								},
							)
							renderMiniBarPainterBtn(
								c,
								"wb-sel-head-both",
								"Both ends",
								"Both ends",
								btnRadius,
								hasStart && hasEnd,
								allLocked,
								func() { cv.applyConnectorArrowheads(ArrowheadArrow, ArrowheadArrow) },
								func(p *ui.Painter, r ui.Rect, col ui.Color) {
									cy := r.Y + r.H/2
									var path ui.Path
									path.MoveTo(r.X+2, cy)
									path.LineTo(r.X+r.W-2, cy)
									path.MoveTo(r.X+5.2, cy-3.2)
									path.LineTo(r.X+1.8, cy)
									path.LineTo(r.X+5.2, cy+3.2)
									path.MoveTo(r.X+r.W-5.2, cy-3.2)
									path.LineTo(r.X+r.W-1.8, cy)
									path.LineTo(r.X+r.W-5.2, cy+3.2)
									p.StrokePath(&path, 1.5, col)
								},
							)
						})
					})
				})
			}
		})
	blockCanvasScroll(pop.Absolute().Left(popLeft).Top(popTop).ZIndex(32))
}

type helpShortcutRow struct {
	label  string
	chords [][]string
}

func renderHelpCardGroup(c *ui.Context, id, caption string, rows []helpShortcutRow) {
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
									design.Kbd(c, k)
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

// renderHelpDialog renders the Mote keyboard shortcut help modal when '?' is pressed.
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
		{label: "Fit to canvas", chords: [][]string{{"⇧", "1"}}},
		{label: "Present frames", chords: [][]string{{"⌘", "⌥", "P"}}},
		{label: "Temporary pan", chords: [][]string{{"Space", "Drag"}}},
	}
	editRows := []helpShortcutRow{
		{label: "Undo / Redo", chords: [][]string{{"⌘", "Z"}, {"⌘", "⇧", "Z"}}},
		{label: "Duplicate", chords: [][]string{{"⌘", "D"}}},
		{label: "Copy / Paste / Select all", chords: [][]string{{"⌘", "C"}, {"⌘", "V"}, {"⌘", "A"}}},
		{label: "Group / Ungroup", chords: [][]string{{"⌘", "G"}, {"⌘", "⇧", "G"}}},
		{label: "Lock / Unlock selection", chords: [][]string{{"⌘", "⇧", "L"}}},
		{label: "Mindmap child / sibling", chords: [][]string{{"Tab"}, {"↵"}}},
		{label: "Auto-layout", chords: [][]string{{"⇧", "⌘", "A"}}},
		{label: "Delete selection", chords: [][]string{{"⌫"}}},
		{label: "Cancel / Dismiss", chords: [][]string{{"Esc"}}},
		{label: "Toggle shortcuts", chords: [][]string{{"?"}}},
	}

	dark := theme.Dark()
	ui.Overlay(c, func() {
		theme.WithDark(dark, func() {
			design.Scrim(c, "wb-help-scrim", closeHelp, func(c *ui.Context) {
				if c.Shortcut(ui.Shift, ui.KeySlash) {
					closeHelp()
					return
				}
				design.NewDialog("wb-help-dialog").
					Title("Canvas shortcuts").
					Description("Keyboard shortcuts for drawing tools, viewport navigation, and note cards.").
					Width(680).
					Closable(closeHelp).
					OnEscape(closeHelp).
					Render(c, func(c *ui.Context) {
						scroll := ui.Scroll(c).FillWidth().MaxHeight(420)
						design.ApplyScrollbar(scroll, design.SurfaceRadiusCard())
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
				disabled: readOnly || !cv.canPasteFromContext(c),
				action: func() {
					cv.pasteFromContext(c, &pt)
				},
			},
			{
				key:      "copy-mermaid",
				label:    "Copy as Mermaid",
				icon:     "code",
				disabled: !cv.hasMermaidContent(),
				action: func() {
					cv.CopyAsMermaid(c)
				},
			},
			{
				key:    "fit",
				label:  "Fit to canvas",
				hotkey: "⇧1",
				icon:   resolveIconFallback("scan", "maximize"),
				action: func() {
					cv.ZoomFit()
				},
			},
		}
	} else {
		targetID := cv.ctxMenu.elementID
		idx := cv.findElementIndex(targetID)
		isLocked := false
		isNoteCard := false
		if idx >= 0 {
			el := cv.scene.Elements[idx]
			isLocked = el.Locked
			if el.Type == ElementNoteCard {
				isNoteCard = true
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
				rows = append(rows, menuRow{divider: true})
			}
		}

		allSelectedNoteCards := isNoteCard
		if allSelectedNoteCards && len(cv.selected) > 1 {
			for _, selEl := range cv.selectedElements() {
				if selEl.Type != ElementNoteCard {
					allSelectedNoteCards = false
					break
				}
			}
		}

		lockLabel := "Lock"
		lockIcon := "lock"
		if isLocked {
			lockLabel = "Unlock"
			lockIcon = resolveIconFallback("lock-open", "lock")
		}

		destructiveRow := menuRow{
			key:      "delete",
			label:    "Delete",
			hotkey:   "⌫",
			icon:     "trash-2",
			danger:   true,
			disabled: readOnly || isLocked,
			action: func() {
				cv.deleteSelected()
			},
		}
		if isNoteCard && len(cv.selected) <= 1 {
			destructiveRow = menuRow{
				key:      "detach-notecard",
				label:    "Remove from canvas",
				hotkey:   "⌫",
				icon:     "unlink",
				danger:   true,
				disabled: readOnly || isLocked,
				action: func() {
					cv.detachNoteCard(targetID)
				},
			}
		} else if allSelectedNoteCards {
			destructiveRow = menuRow{
				key:      "detach-notecard",
				label:    "Remove from canvas",
				hotkey:   "⌫",
				icon:     "unlink",
				danger:   true,
				disabled: readOnly || isLocked,
				action: func() {
					cv.deleteSelected()
				},
			}
		}

		rows = append(rows,
			menuRow{
				key:    "copy",
				label:  "Copy",
				hotkey: "⌘C",
				icon:   "copy",
				action: func() {
					cv.copySelectedWithContext(c)
				},
			},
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
					cv.ToggleLockSelected()
				},
			},
		)
		if cv.CanUngroupSelected() && (cv.AllSelectedSameGroup() || !cv.CanGroupSelected()) {
			rows = append(rows, menuRow{
				key:      "ungroup",
				label:    "Ungroup",
				hotkey:   "⌘⇧G",
				icon:     resolveIconFallback("shapes", "board"),
				disabled: readOnly,
				action: func() {
					cv.UngroupSelected()
				},
			})
		} else if len(cv.selected) >= 2 {
			rows = append(rows, menuRow{
				key:      "group",
				label:    "Group",
				hotkey:   "⌘G",
				icon:     resolveIconFallback("shapes", "board"),
				disabled: readOnly || !cv.CanGroupSelected(),
				action: func() {
					cv.GroupSelected()
				},
			})
		}
		rows = append(rows,
			menuRow{divider: true},
			destructiveRow,
		)
	}

	// Clamp menu coordinates inside canvas container and below the floating header bar.
	menuW := max(design.MenuWSM, float32(216))
	menuH := float32(len(rows)*34 + 12)
	minTop := design.SurfaceHeaderBottom() + 8
	mx := max(design.MenuEdge, float32(cv.ctxMenu.screenPt.X))
	my := max(minTop, float32(cv.ctxMenu.screenPt.Y))
	if cv.canvasW > 0 && mx+menuW > cv.canvasW-design.MenuEdge {
		mx = max(design.MenuEdge, cv.canvasW-menuW-design.MenuEdge)
	}
	if cv.canvasH > 0 && my+menuH > cv.canvasH-design.MenuEdge {
		my = max(minTop, cv.canvasH-menuH-design.MenuEdge)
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

	enabled := make([]int, 0, len(rows))
	for i, r := range rows {
		if !r.divider && !r.disabled {
			enabled = append(enabled, i)
		}
	}
	if len(enabled) == 0 {
		cv.ctxMenu.activeIndex = -1
	} else if cv.ctxMenu.activeIndex >= len(enabled) {
		cv.ctxMenu.activeIndex = len(enabled) - 1
	}

	modalWrap := ui.Box(c).Key("wb-ctx-modal").
		Absolute().
		Left(0).Top(0).Right(0).Bottom(0).
		ZIndex(45).
		PassThrough().
		Modal()

	modalWrap.Children(func() {
		if c.Shortcut(0, ui.KeyEscape) {
			cv.closeContextMenu()
			return
		}
		if len(enabled) > 0 {
			if c.Shortcut(0, ui.KeyDown) {
				if cv.ctxMenu.activeIndex < 0 {
					cv.ctxMenu.activeIndex = 0
				} else {
					cv.ctxMenu.activeIndex = (cv.ctxMenu.activeIndex + 1) % len(enabled)
				}
			} else if c.Shortcut(0, ui.KeyUp) {
				if cv.ctxMenu.activeIndex < 0 {
					cv.ctxMenu.activeIndex = len(enabled) - 1
				} else {
					cv.ctxMenu.activeIndex = (cv.ctxMenu.activeIndex - 1 + len(enabled)) % len(enabled)
				}
			} else if c.Shortcut(0, ui.KeyEnter) && cv.ctxMenu.activeIndex >= 0 && cv.ctxMenu.activeIndex < len(enabled) {
				target := rows[enabled[cv.ctxMenu.activeIndex]]
				cv.closeContextMenu()
				if target.action != nil {
					target.action()
				}
				return
			}
		}

		activeRowIdx := -1
		if cv.ctxMenu.activeIndex >= 0 && cv.ctxMenu.activeIndex < len(enabled) {
			activeRowIdx = enabled[cv.ctxMenu.activeIndex]
		}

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
						Selected(idx == activeRowIdx).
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

		pop.Absolute().Left(mx).Top(my).Focusable().FocusRing(false).AutoFocus().
			HandleInput(func(ev ui.InputEvent) bool {
				return ev.Kind == ui.InputScroll || ev.Kind == ui.InputZoom
			})
	})
}

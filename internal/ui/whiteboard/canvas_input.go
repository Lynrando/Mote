package whiteboard

import (
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type dragMode int

const (
	dragNone dragMode = iota
	dragPan
	dragMove
	dragResize
	dragMarquee
	dragCreateShape
	dragCreatePen
	dragCreateConnector
	dragConnectorEndpoint
	dragErase
)

type activeDrag struct {
	mode                 dragMode
	createTool           Tool
	startedOnEmpty       bool
	startLocal           Point
	startWorld           Point
	curLocal             Point
	curWorld             Point
	startVP              Viewport
	snapshot             Scene
	hasSnapshot          bool
	moved                bool
	elementID            string
	handle               ResizeHandle
	origBounds           RectBounds
	origElems            map[string]Element
	moveIDs              map[string]bool
	movingFrame          bool
	penPoints            []PenPoint
	penStrokeWidth       float64
	penDraftChunks       []*ui.Path
	penDraftTail         *ui.Path
	penDraftTailPts      [][2]float32
	penDraftTailBuilt    bool
	penDraftTailStart    int
	penDraftCount        int
	penHasRealPressure   bool
	penPressureRealCount int
	penPressureMin       float64
	penPressureMax       float64
	startAnchor          *AnchorHit
	endAnchor            *AnchorHit
	connectorRouting     ConnectorRouting
	draggingEnd          bool // false=startPoint, true=endPoint for dragConnectorEndpoint
	erasedIDs            map[string]bool
}

// --- Canvas Pointer / Wheel / Pinch Input State Machine ---

func (cv *Canvas) handleCanvasInput(ev ui.InputEvent) bool {
	local := Point{X: float64(ev.X), Y: float64(ev.Y)}
	world := ScreenToWorld(local, cv.scene.Viewport)

	switch ev.Kind {
	case ui.InputScroll:
		cv.vpSnapPending = true
		if ev.Mods&(ui.Cmd|ui.Ctrl) != 0 {
			factor := math.Exp(-float64(ev.DY) * 0.008)
			if !ev.Precise {
				if ev.DY < 0 {
					factor = 1.12
				} else if ev.DY > 0 {
					factor = 1.0 / 1.12
				}
			}
			prevZoom := cv.scene.Viewport.Zoom
			cv.scene.Viewport = ZoomAroundPoint(cv.scene.Viewport, cv.scene.Viewport.Zoom*factor, local)
			cv.displayVP = cv.scene.Viewport
			if cv.scene.Viewport.Zoom != prevZoom {
				cv.recordZoomGesture()
			}
			return true
		}
		cv.scene.Viewport.X -= float64(ev.DX)
		cv.scene.Viewport.Y -= float64(ev.DY)
		cv.displayVP = cv.scene.Viewport
		return true

	case ui.InputZoom:
		cv.vpSnapPending = true
		scale := float64(ev.Scale)
		if scale > 0 && !math.IsNaN(scale) && !math.IsInf(scale, 0) {
			prevZoom := cv.scene.Viewport.Zoom
			cv.scene.Viewport = ZoomAroundPoint(cv.scene.Viewport, cv.scene.Viewport.Zoom*scale, local)
			cv.displayVP = cv.scene.Viewport
			if cv.scene.Viewport.Zoom != prevZoom {
				cv.recordZoomGesture()
			}
		}
		return true

	case ui.InputPointerMove:
		cv.hoverLocal = local
		cv.hoverWorld = world
		cv.hasHover = true
		if cv.drag != nil {
			cv.updateDrag(ev, local, world)
			return true
		}
		if cv.tool == ToolArrow || cv.tool == ToolLine {
			cv.hoverAnchor = cv.findNearestAnchor(world, nil, 24/ClampZoom(cv.scene.Viewport.Zoom))
		} else {
			cv.hoverAnchor = nil
		}
		return false

	case ui.InputPointerDown:
		cv.hoverLocal = local
		cv.hoverWorld = world
		cv.hasHover = true

		if cv.ctxMenu.open {
			cv.closeContextMenu()
		}
		cv.shapesMenuOpen = false
		cv.miniBarPopover = ""
		cv.noteCardMenuID = ""

		if cv.inlineEdit != nil {
			// Consume clicks on wb-surface outside the inline editor without eagerly
			// committing stale *value or starting a marquee drag; renderInlineTextEditor
			// commits on the next frame after ui.TextAreaBase syncs pending/IME text.
			cv.invalidate()
			return true
		}

		if ev.Button == 1 {
			if cv.pres.active {
				return true
			}
			tol := 8.0 / ClampZoom(cv.scene.Viewport.Zoom)
			if hit := cv.hitTestTopmost(world, tol); hit != nil {
				if !cv.selected[hit.ID] || (hit.GroupID != "" && !cv.allGroupMembersSelected(hit.GroupID)) {
					cv.selected = cv.expandGroupSelection(hit.ID)
				}
				cv.openContextMenu(local, hit.ID)
			} else {
				cv.openContextMenu(local, "")
			}
			return true
		}

		if ev.Button == 2 || cv.tool == ToolHand || cv.spaceHeld {
			cv.drag = &activeDrag{
				mode:       dragPan,
				startLocal: local,
				curLocal:   local,
				startVP:    cv.scene.Viewport,
			}
			return true
		}

		if ev.Button != 0 {
			return false
		}

		if cv.readOnly || cv.pres.active {
			cv.drag = &activeDrag{
				mode:       dragPan,
				startLocal: local,
				curLocal:   local,
				startVP:    cv.scene.Viewport,
			}
			return true
		}

		return cv.handlePrimaryPointerDown(ev, local, world)

	case ui.InputPointerUp:
		if cv.drag == nil {
			return false
		}
		if ev.Canceled {
			cv.cancelActiveDrag()
			return true
		}
		cv.finishDrag(local, world)
		return true
	}

	return false
}

func (cv *Canvas) handlePrimaryPointerDown(ev ui.InputEvent, local, world Point) bool {
	tol := 8.0 / ClampZoom(cv.scene.Viewport.Zoom)

	// --- Tool: Eraser ---
	if cv.tool == ToolEraser {
		erased := make(map[string]bool)
		cv.drag = &activeDrag{
			mode:       dragErase,
			startLocal: local,
			startWorld: world,
			curLocal:   local,
			curWorld:   world,
			erasedIDs:  erased,
		}
		cv.eraseAtWorldPoint(world, tol*1.5)
		return true
	}

	// --- Tool: Select ---
	if cv.tool == ToolSelect {
		// 1. Check connector endpoint handle drag when a single unlocked arrow/line is selected.
		if len(cv.selected) == 1 {
			byID := cv.cachedElementsPtrByID()
			for id := range cv.selected {
				if el := byID[id]; el != nil {
					if !el.Locked && (el.Type == ElementArrow || el.Type == ElementLine) {
						start, end := resolveConnectorEndpointsPtr(el, byID)
						endTol := 11.0 / ClampZoom(cv.scene.Viewport.Zoom)
						if Distance(world, end) <= endTol {
							cv.drag = &activeDrag{
								mode:        dragConnectorEndpoint,
								elementID:   el.ID,
								draggingEnd: true,
								startLocal:  local,
								startWorld:  world,
								curLocal:    local,
								curWorld:    world,
							}
							return true
						}
						if Distance(world, start) <= endTol {
							cv.drag = &activeDrag{
								mode:        dragConnectorEndpoint,
								elementID:   el.ID,
								draggingEnd: false,
								startLocal:  local,
								startWorld:  world,
								curLocal:    local,
								curWorld:    world,
							}
							return true
						}
					}
				}
			}
		}

		// 2. Check quick-connect ports & 8-way resize handles on single selected unlocked element.
		if len(cv.selected) == 1 {
			byID := cv.cachedElementsPtrByID()
			for id := range cv.selected {
				if el := byID[id]; el != nil {
					if port, ok := HitTestQuickConnectPort(world, *el, cv.scene.Viewport.Zoom); ok {
						cv.drag = &activeDrag{
							mode:             dragCreateConnector,
							createTool:       ToolArrow,
							connectorRouting: cv.defaultRouting,
							startLocal:       local,
							startWorld:       port.AnchorPt,
							curLocal:         local,
							curWorld:         world,
							startAnchor:      &AnchorHit{ElementID: el.ID, Anchor: port.Anchor, Point: port.AnchorPt},
						}
						return true
					}
					if !el.Locked && el.Type != ElementArrow && el.Type != ElementLine && el.Type != ElementPen {
						bounds := RectBounds{X: el.X, Y: el.Y, Width: el.Width, Height: el.Height}
						if h, ok := HitTestResizeHandle(world, bounds, cv.scene.Viewport.Zoom); ok {
							cv.drag = &activeDrag{
								mode:       dragResize,
								elementID:  el.ID,
								handle:     h,
								origBounds: bounds,
								moveIDs:    map[string]bool{el.ID: true},
								startLocal: local,
								startWorld: world,
								curLocal:   local,
								curWorld:   world,
							}
							return true
						}
					}
				}
			}
		}

		// 3. Check element hit test.
		if hit := cv.hitTestTopmost(world, tol); hit != nil {
			// Check compact NoteCard subtle open-note header icon first.
			if hit.Type == ElementNoteCard && hit.DisplayMode != NoteCardExpanded {
				openR := compactNoteCardOpenRect(*hit)
				if pointInBounds(world, openR) {
					cv.selected = map[string]bool{hit.ID: true}
					if cv.deps.OpenNote != nil {
						cv.deps.OpenNote(hit.NoteID)
					}
					return true
				}
			}

			// Double-click -> open native inline text editor (or toggle noteCard).
			if ev.Clicks >= 2 {
				cv.selected = map[string]bool{hit.ID: true}
				if hit.Locked {
					return true
				}
				if hit.Type == ElementNoteCard {
					cv.toggleNoteCardDisplayMode(hit.ID)
				} else {
					cv.startInlineEdit(hit.ID)
				}
				return true
			}

			// Single click selection (Shift toggles; grouped elements select/toggle together).
			if ev.Mods&ui.Shift != 0 {
				groupIDs := cv.groupMemberIDs(hit.ID)
				allSel := true
				for _, gid := range groupIDs {
					if !cv.selected[gid] {
						allSel = false
						break
					}
				}
				for _, gid := range groupIDs {
					if allSel {
						delete(cv.selected, gid)
					} else {
						cv.selected[gid] = true
					}
				}
			} else if !cv.selected[hit.ID] || (hit.GroupID != "" && !cv.allGroupMembersSelected(hit.GroupID)) {
				cv.selected = cv.expandGroupSelection(hit.ID)
			}

			// Begin drag-move for unlocked elements (including enclosed unlocked children whenever a frame is moved).
			// Undo snapshot and origElems are populated lazily on the first pointer-move mutation so bare clicks
			// perform zero scene or element cloning.
			byID := cv.cachedElementsPtrByID()
			moveIDs := make(map[string]bool, len(cv.selected))
			movingFrame := false
			for id := range cv.selected {
				el := byID[id]
				if el == nil || el.Locked {
					continue
				}
				moveIDs[id] = true
				if el.Type == ElementFrame {
					movingFrame = true
					for _, childID := range ElementsInsideFrame(*el, cv.scene.Elements) {
						if child := byID[childID]; child != nil && !child.Locked {
							moveIDs[childID] = true
						}
					}
				}
			}
			if len(moveIDs) == 0 {
				return true
			}

			cv.drag = &activeDrag{
				mode:        dragMove,
				startLocal:  local,
				startWorld:  world,
				curLocal:    local,
				curWorld:    world,
				moveIDs:     moveIDs,
				movingFrame: movingFrame,
			}
			return true
		}

		// 4. Double-click blank canvas -> insert & focus an inline Text element directly.
		if ev.Clicks >= 2 {
			cv.createTextAndStartEdit(world)
			return true
		}

		// 5. Blank canvas click -> start Marquee box selection (a zero-displacement click on an
		// empty editable canvas creates and focuses an inline Text element on pointer release).
		if ev.Mods&ui.Shift == 0 {
			cv.selected = make(map[string]bool)
		}
		cv.drag = &activeDrag{
			mode:           dragMarquee,
			startedOnEmpty: len(cv.scene.Elements) == 0 && !cv.readOnly && ev.Mods&ui.Shift == 0,
			startLocal:     local,
			startWorld:     world,
			curLocal:       local,
			curWorld:       world,
		}
		return true
	}

	// --- Tool: Pressure-sensitive Pen ---
	if cv.tool == ToolPen {
		pr := float64(ev.Pressure)
		hasP := ev.Pointer == ui.PointerPen || (pr > 0 && math.Abs(pr-0.5) > 0.02)
		if !hasP {
			pr = 0.5
		}
		cv.drag = &activeDrag{
			mode:           dragCreatePen,
			createTool:     cv.tool,
			startLocal:     local,
			startWorld:     world,
			curLocal:       local,
			curWorld:       world,
			penStrokeWidth: cv.defaultStrokeWidth,
			penPoints: []PenPoint{{
				X:           world.X,
				Y:           world.Y,
				Pressure:    clampFloat(pr, 0.05, 1),
				HasPressure: hasP,
			}},
		}
		return true
	}

	// --- Tool: Smart Arrow / Line ---
	if cv.tool == ToolArrow || cv.tool == ToolLine {
		snap := cv.findNearestAnchor(world, nil, 24/ClampZoom(cv.scene.Viewport.Zoom))
		startPt := world
		if snap != nil {
			startPt = snap.Point
		} else if cv.gridSnap {
			startPt = Point{X: SnapToGrid(world.X, true), Y: SnapToGrid(world.Y, true)}
		}
		cv.drag = &activeDrag{
			mode:             dragCreateConnector,
			createTool:       cv.tool,
			connectorRouting: cv.defaultRouting,
			startLocal:       local,
			startWorld:       startPt,
			curLocal:         local,
			curWorld:         startPt,
			startAnchor:      snap,
		}
		return true
	}

	// --- Tool: Text (single click creates and immediately starts inline editing!) ---
	if cv.tool == ToolText {
		preSnap := snapshotScene(cv.scene)
		el := Element{
			ID:          NewElementID("text"),
			Type:        ElementText,
			X:           SnapToGrid(world.X, cv.gridSnap),
			Y:           SnapToGrid(world.Y-14, cv.gridSnap),
			Width:       200,
			Height:      42,
			StrokeColor: cv.defaultStroke,
			FillColor:   "transparent",
			StrokeWidth: cv.defaultStrokeWidth,
			StrokeStyle: StrokeSolid,
			Opacity:     cv.defaultOpacity,
			Text:        "",
			geomVersion: nextElementGeomVersion(),
		}
		cv.scene.Elements = append(cv.scene.Elements, el)
		cv.bumpSceneVersion()
		cv.selected = map[string]bool{el.ID: true}
		cv.tool = ToolSelect
		cv.startInlineEditNew(el.ID, preSnap)
		return true
	}

	// --- Tool: Sticky / Rect / Ellipse / Diamond / Frame ---
	if cv.tool == ToolRect || cv.tool == ToolEllipse || cv.tool == ToolDiamond ||
		cv.tool == ToolSticky || cv.tool == ToolFrame {
		sx := SnapToGrid(world.X, cv.gridSnap)
		sy := SnapToGrid(world.Y, cv.gridSnap)
		cv.drag = &activeDrag{
			mode:       dragCreateShape,
			createTool: cv.tool,
			startLocal: local,
			startWorld: Point{X: sx, Y: sy},
			curLocal:   local,
			curWorld:   Point{X: sx, Y: sy},
		}
		return true
	}

	return false
}

func (cv *Canvas) ensureDragUndoSnapshot(d *activeDrag) {
	if d == nil || d.hasSnapshot {
		return
	}
	if d.snapshot.Elements != nil {
		d.hasSnapshot = true
		return
	}
	d.snapshot = snapshotScene(cv.scene)
	d.hasSnapshot = true
}

func (cv *Canvas) cachedSpatialGrid(byID map[string]*Element) *spatialGrid {
	cv.ensureSceneMeta()
	if cv.sceneHasConnectors && byID == nil {
		byID = cv.cachedElementsPtrByID()
	}
	return cv.spatial.ensureBuilt(cv.sceneVersion, cv.scene.Elements, byID)
}

func (cv *Canvas) visibleWorldBounds() RectBounds {
	if cv.canvasW <= 0 || cv.canvasH <= 0 {
		return RectBounds{}
	}
	vp := cv.scene.Viewport
	z := ClampZoom(vp.Zoom)
	margin := math.Max(64.0/z, 32.0)
	return RectBounds{
		X:      -vp.X/z - margin,
		Y:      -vp.Y/z - margin,
		Width:  float64(cv.canvasW)/z + margin*2,
		Height: float64(cv.canvasH)/z + margin*2,
	}
}

func (cv *Canvas) findNearestAnchor(world Point, exclude map[string]bool, threshold float64) *AnchorHit {
	return findNearestAnchorWithSpatial(world, cv.scene.Elements, cv.cachedSpatialGrid(nil), exclude, threshold)
}

func (cv *Canvas) hitTestTopmost(world Point, tol float64) *Element {
	cv.ensureSceneMeta()
	var byID map[string]*Element
	if cv.sceneHasConnectors {
		byID = cv.cachedElementsPtrByID()
	}
	cv.penCache.sceneVersion = cv.sceneVersion
	return hitTestTopmostWithSpatial(world, cv.scene.Elements, byID, &cv.penCache, cv.cachedSpatialGrid(byID), tol)
}

func (cv *Canvas) eraseAtWorldPoint(world Point, tol float64) {
	if cv.drag == nil || cv.drag.mode != dragErase {
		return
	}
	hit := cv.hitTestTopmost(world, tol)
	if hit == nil || hit.Locked {
		return
	}
	cv.ensureDragUndoSnapshot(cv.drag)
	targetID := hit.ID
	kept := make([]Element, 0, len(cv.scene.Elements)-1)
	for _, el := range cv.scene.Elements {
		if el.ID == targetID {
			continue
		}
		if el.StartBinding != nil && el.StartBinding.ElementID == targetID {
			el.StartBinding = nil
		}
		if el.EndBinding != nil && el.EndBinding.ElementID == targetID {
			el.EndBinding = nil
		}
		kept = append(kept, el)
	}
	cv.scene.Elements = kept
	cv.bumpSceneVersion()
	delete(cv.selected, targetID)
	cv.drag.erasedIDs[targetID] = true
	cv.drag.moved = true
}

func (cv *Canvas) updateDrag(ev ui.InputEvent, local, world Point) {
	d := cv.drag
	if d == nil {
		return
	}
	d.curLocal = local
	d.curWorld = world

	switch d.mode {
	case dragPan:
		cv.scene.Viewport.X = d.startVP.X + (local.X - d.startLocal.X)
		cv.scene.Viewport.Y = d.startVP.Y + (local.Y - d.startLocal.Y)
		cv.vpSnapPending = true
		cv.displayVP = cv.scene.Viewport

	case dragErase:
		tol := 12.0 / ClampZoom(cv.scene.Viewport.Zoom)
		cv.eraseAtWorldPoint(world, tol)

	case dragMove:
		byID := cv.cachedElementsPtrByID()
		if d.origElems == nil {
			d.origElems = make(map[string]Element, len(d.moveIDs))
			for id := range d.moveIDs {
				if el := byID[id]; el != nil {
					d.origElems[id] = *el
				}
			}
		}
		dx := world.X - d.startWorld.X
		dy := world.Y - d.startWorld.Y
		if math.Abs(dx) > 0.5 || math.Abs(dy) > 0.5 {
			d.moved = true
		}

		var movingBounds RectBounds
		hasMoving := false
		for id := range cv.selected {
			orig, ok := d.origElems[id]
			if !ok {
				continue
			}
			b := RectBounds{X: orig.X + dx, Y: orig.Y + dy, Width: orig.Width, Height: orig.Height}
			if !hasMoving {
				movingBounds = b
				hasMoving = true
			} else {
				x0 := math.Min(movingBounds.X, b.X)
				y0 := math.Min(movingBounds.Y, b.Y)
				x1 := math.Max(movingBounds.X+movingBounds.Width, b.X+b.Width)
				y1 := math.Max(movingBounds.Y+movingBounds.Height, b.Y+b.Height)
				movingBounds = RectBounds{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
			}
		}

		cv.guides = nil
		if hasMoving && ev.Mods&ui.Alt == 0 {
			adx, ady, guides := computeAlignmentGuidesWithSpatial(
				movingBounds, cv.scene.Elements, byID,
				cv.cachedSpatialGrid(byID), cv.visibleWorldBounds(),
				d.moveIDs, 6.0/ClampZoom(cv.scene.Viewport.Zoom),
			)
			cv.guides = guides
			hasXGuide, hasYGuide := false, false
			for _, g := range guides {
				if g.Vertical {
					hasXGuide = true
				} else {
					hasYGuide = true
				}
			}
			if hasXGuide {
				dx += adx
			} else if cv.gridSnap {
				dx += SnapToGrid(movingBounds.X, true) - movingBounds.X
			}
			if hasYGuide {
				dy += ady
			} else if cv.gridSnap {
				dy += SnapToGrid(movingBounds.Y, true) - movingBounds.Y
			}
		}

		changed := false
		for id, orig := range d.origElems {
			el := byID[id]
			if el == nil {
				continue
			}
			nextX := orig.X + dx
			nextY := orig.Y + dy
			if el.X != nextX || el.Y != nextY {
				changed = true
				break
			}
		}
		if !changed {
			return
		}
		cv.ensureDragUndoSnapshot(d)
		for id, orig := range d.origElems {
			el := byID[id]
			if el == nil {
				continue
			}
			el.X = orig.X + dx
			el.Y = orig.Y + dy
			if el.Type == ElementArrow || el.Type == ElementLine {
				if el.StartBinding == nil || d.moveIDs[el.StartBinding.ElementID] {
					el.StartPoint = Point{X: orig.StartPoint.X + dx, Y: orig.StartPoint.Y + dy}
				}
				if el.EndBinding == nil || d.moveIDs[el.EndBinding.ElementID] {
					el.EndPoint = Point{X: orig.EndPoint.X + dx, Y: orig.EndPoint.Y + dy}
				}
			}
			if el.Type != ElementPen {
				el.bumpGeomVersion()
			}
		}
		SyncBoundConnectorsWithIndex(cv.scene.Elements, byID, cv.cachedBoundConnectors(), d.moveIDs)
		cv.bumpSceneGeometryVersion()

	case dragResize:
		byID := cv.cachedElementsPtrByID()
		el := byID[d.elementID]
		if el == nil {
			return
		}
		dx := world.X - d.startWorld.X
		dy := world.Y - d.startWorld.Y
		if math.Abs(dx) > 0.5 || math.Abs(dy) > 0.5 {
			d.moved = true
		}
		minW, minH := 24.0, 24.0
		if el.Type == ElementNoteCard {
			if el.DisplayMode == NoteCardExpanded {
				minW, minH = NoteCardExpandedMinWidth, NoteCardExpandedMinHeight
			} else {
				minW, minH = 220, 120
			}
		}
		keepAspect := ev.Mods&ui.Shift != 0 || el.Type == ElementImage
		next := ApplyResize(d.origBounds, d.handle, dx, dy, keepAspect, minW, minH)
		if cv.gridSnap && !keepAspect {
			origRight := d.origBounds.X + d.origBounds.Width
			origBottom := d.origBounds.Y + d.origBounds.Height
			switch d.handle {
			case HandleNW, HandleW, HandleSW:
				snappedLeft := SnapToGrid(next.X, true)
				if origRight-snappedLeft < minW {
					snappedLeft = origRight - minW
				}
				next.X = snappedLeft
				next.Width = origRight - snappedLeft
			case HandleNE, HandleE, HandleSE:
				snappedRight := SnapToGrid(next.X+next.Width, true)
				if snappedRight-d.origBounds.X < minW {
					snappedRight = d.origBounds.X + minW
				}
				next.X = d.origBounds.X
				next.Width = snappedRight - d.origBounds.X
			}
			switch d.handle {
			case HandleNW, HandleN, HandleNE:
				snappedTop := SnapToGrid(next.Y, true)
				if origBottom-snappedTop < minH {
					snappedTop = origBottom - minH
				}
				next.Y = snappedTop
				next.Height = origBottom - snappedTop
			case HandleSW, HandleS, HandleSE:
				snappedBottom := SnapToGrid(next.Y+next.Height, true)
				if snappedBottom-d.origBounds.Y < minH {
					snappedBottom = d.origBounds.Y + minH
				}
				next.Y = d.origBounds.Y
				next.Height = snappedBottom - d.origBounds.Y
			}
		}
		if el.X == next.X && el.Y == next.Y && el.Width == next.Width && el.Height == next.Height {
			return
		}
		cv.ensureDragUndoSnapshot(d)
		el.X, el.Y, el.Width, el.Height = next.X, next.Y, next.Width, next.Height
		el.bumpGeomVersion()
		if d.moveIDs == nil {
			d.moveIDs = map[string]bool{el.ID: true}
		}
		SyncBoundConnectorsWithIndex(cv.scene.Elements, byID, cv.cachedBoundConnectors(), d.moveIDs)
		cv.bumpSceneGeometryVersion()

	case dragMarquee:
		if Distance(d.startLocal, local) > 3 {
			d.moved = true
		}
		marquee := RectBounds{
			X:      d.startWorld.X,
			Y:      d.startWorld.Y,
			Width:  world.X - d.startWorld.X,
			Height: world.Y - d.startWorld.Y,
		}
		cv.ensureSceneMeta()
		var byID map[string]*Element
		if cv.sceneHasConnectors {
			byID = cv.cachedElementsPtrByID()
		}
		ids := elementsInMarqueeWithSpatial(marquee, cv.scene.Elements, byID, cv.cachedSpatialGrid(byID))
		nextSel := make(map[string]bool, len(ids))
		for _, id := range ids {
			nextSel[id] = true
		}
		cv.selected = nextSel

	case dragCreatePen:
		last := d.penPoints[len(d.penPoints)-1]
		if math.Hypot(world.X-last.X, world.Y-last.Y) >= 1.2/ClampZoom(cv.scene.Viewport.Zoom) {
			pr := float64(ev.Pressure)
			hasP := ev.Pointer == ui.PointerPen || (pr > 0 && math.Abs(pr-0.5) > 0.02)
			if !hasP {
				pr = 0.5
			}
			d.penPoints = append(d.penPoints, PenPoint{
				X:           world.X,
				Y:           world.Y,
				Pressure:    clampFloat(pr, 0.05, 1),
				HasPressure: hasP,
			})
			d.moved = true
		}

	case dragCreateShape:
		if cv.gridSnap {
			d.curWorld = Point{X: SnapToGrid(world.X, true), Y: SnapToGrid(world.Y, true)}
		}
		if Distance(d.startWorld, d.curWorld) > 3 {
			d.moved = true
		}

	case dragCreateConnector:
		var exclude map[string]bool
		if d.startAnchor != nil && d.startAnchor.ElementID != "" {
			exclude = map[string]bool{d.startAnchor.ElementID: true}
		}
		snap := cv.findNearestAnchor(world, exclude, 24/ClampZoom(cv.scene.Viewport.Zoom))
		d.endAnchor = snap
		cv.hoverAnchor = snap
		if snap != nil {
			d.curWorld = snap.Point
		} else if cv.gridSnap {
			d.curWorld = Point{X: SnapToGrid(world.X, true), Y: SnapToGrid(world.Y, true)}
		}
		if Distance(d.startWorld, d.curWorld) > 4 {
			d.moved = true
		}

	case dragConnectorEndpoint:
		idx := cv.findElementIndex(d.elementID)
		if idx < 0 {
			return
		}
		el := &cv.scene.Elements[idx]
		snap := cv.findNearestAnchor(world, map[string]bool{el.ID: true}, 24/ClampZoom(cv.scene.Viewport.Zoom))
		cv.hoverAnchor = snap
		targetPt := world
		var binding *ArrowBinding
		if snap != nil {
			targetPt = snap.Point
			binding = &ArrowBinding{ElementID: snap.ElementID, Anchor: snap.Anchor}
		} else if cv.gridSnap {
			targetPt = Point{X: SnapToGrid(world.X, true), Y: SnapToGrid(world.Y, true)}
		}
		cv.ensureDragUndoSnapshot(d)
		if d.draggingEnd {
			el.EndPoint = targetPt
			el.EndBinding = binding
		} else {
			el.StartPoint = targetPt
			el.StartBinding = binding
		}
		b := ComputeConnectorBounds(el.StartPoint, el.EndPoint)
		el.X, el.Y, el.Width, el.Height = b.X, b.Y, b.Width, b.Height
		el.bumpGeomVersion()
		cv.bumpSceneVersion()
		d.moved = true
	}
}

func (cv *Canvas) finishDrag(local, world Point) {
	d := cv.drag
	cv.drag = nil
	cv.guides = nil
	cv.hoverAnchor = nil
	if d == nil {
		return
	}

	switch d.mode {
	case dragPan:
		return

	case dragMarquee:
		if d.startedOnEmpty && !d.moved && Distance(d.startLocal, local) <= 3 && !cv.readOnly && len(cv.scene.Elements) == 0 {
			cv.createTextAndStartEdit(d.startWorld)
		}
		return

	case dragMove, dragResize, dragConnectorEndpoint, dragErase:
		if d.moved && (d.hasSnapshot || d.snapshot.Elements != nil) {
			cv.history.PushOwned(d.snapshot)
			cv.markDirty()
			if d.mode == dragErase && len(d.erasedIDs) > 0 {
				msg := "Erased item"
				if len(d.erasedIDs) > 1 {
					msg = fmt.Sprintf("Erased %d items", len(d.erasedIDs))
				}
				cv.notifyToastUndo(msg, "Undo", func() {
					cv.Undo()
					cv.invalidate()
				})
			}
		}

	case dragCreatePen:
		if len(d.penPoints) == 0 {
			return
		}
		x, y, w, h, rel := NormalizePenPoints(d.penPoints)
		el := Element{
			ID:          NewElementID("pen"),
			Type:        ElementPen,
			X:           x,
			Y:           y,
			Width:       w,
			Height:      h,
			StrokeColor: cv.defaultStroke,
			FillColor:   "transparent",
			StrokeWidth: cv.defaultStrokeWidth,
			StrokeStyle: StrokeSolid,
			Opacity:     cv.defaultOpacity,
			Points:      rel,
			geomVersion: nextElementGeomVersion(),
		}
		if d.hasSnapshot || d.snapshot.Elements != nil {
			cv.history.PushOwned(d.snapshot)
		} else {
			cv.pushHistory()
		}
		cv.scene.Elements = append(cv.scene.Elements, el)
		cv.markDirty()

	case dragCreateShape:
		elType := ElementType(d.createTool)
		if !isSupportedElementType(elType) {
			return
		}
		x := math.Min(d.startWorld.X, d.curWorld.X)
		y := math.Min(d.startWorld.Y, d.curWorld.Y)
		w := math.Abs(d.curWorld.X - d.startWorld.X)
		h := math.Abs(d.curWorld.Y - d.startWorld.Y)
		if !d.moved || (w < 12 && h < 12) {
			w = defaultElementWidth(elType)
			h = defaultElementHeight(elType)
			x = SnapToGrid(d.startWorld.X-w/2, cv.gridSnap)
			y = SnapToGrid(d.startWorld.Y-h/2, cv.gridSnap)
		}
		el := cv.buildNewShapeElement(elType, x, y, w, h)
		if d.hasSnapshot || d.snapshot.Elements != nil {
			cv.history.PushOwned(d.snapshot)
		} else {
			cv.pushHistory()
		}
		cv.scene.Elements = append(cv.scene.Elements, el)
		cv.selected = map[string]bool{el.ID: true}
		cv.tool = ToolSelect
		cv.markDirty()

	case dragCreateConnector:
		startPt := d.startWorld
		endPt := d.curWorld
		if !d.moved && Distance(startPt, endPt) < 8 {
			endPt = Point{X: startPt.X + 160, Y: startPt.Y}
		}
		b := ComputeConnectorBounds(startPt, endPt)
		elType := ElementArrow
		endHead := ArrowheadArrow
		if d.createTool == ToolLine {
			elType = ElementLine
			endHead = ArrowheadNone
		}
		var startBind, endBind *ArrowBinding
		if d.startAnchor != nil {
			startBind = &ArrowBinding{ElementID: d.startAnchor.ElementID, Anchor: d.startAnchor.Anchor}
		}
		if d.endAnchor != nil && (d.startAnchor == nil || d.endAnchor.ElementID != d.startAnchor.ElementID || d.endAnchor.Anchor != d.startAnchor.Anchor) {
			endBind = &ArrowBinding{ElementID: d.endAnchor.ElementID, Anchor: d.endAnchor.Anchor}
		}
		el := Element{
			ID:             NewElementID(string(elType)),
			Type:           elType,
			X:              b.X,
			Y:              b.Y,
			Width:          b.Width,
			Height:         b.Height,
			StrokeColor:    cv.defaultStroke,
			FillColor:      "transparent",
			StrokeWidth:    cv.defaultStrokeWidth,
			StrokeStyle:    cv.defaultStrokeStyle,
			Opacity:        cv.defaultOpacity,
			StartPoint:     startPt,
			EndPoint:       endPt,
			StartBinding:   startBind,
			EndBinding:     endBind,
			Routing:        cv.defaultRouting,
			StartArrowhead: ArrowheadNone,
			EndArrowhead:   endHead,
			geomVersion:    nextElementGeomVersion(),
		}
		if d.hasSnapshot || d.snapshot.Elements != nil {
			cv.history.PushOwned(d.snapshot)
		} else {
			cv.pushHistory()
		}
		cv.scene.Elements = append(cv.scene.Elements, el)
		cv.selected = map[string]bool{el.ID: true}
		cv.tool = ToolSelect
		cv.markDirty()
	}
}

func (cv *Canvas) cancelActiveDrag() {
	if cv.drag == nil {
		return
	}
	if (cv.drag.mode == dragMove || cv.drag.mode == dragResize ||
		cv.drag.mode == dragConnectorEndpoint || cv.drag.mode == dragErase) &&
		(cv.drag.hasSnapshot || cv.drag.snapshot.Elements != nil) {
		cv.scene = cv.drag.snapshot
		cv.bumpSceneVersion()
	}
	cv.drag = nil
	cv.guides = nil
	cv.hoverAnchor = nil
}

func (cv *Canvas) buildNewShapeElement(t ElementType, x, y, w, h float64) Element {
	el := Element{
		ID:          NewElementID(string(t)),
		Type:        t,
		X:           x,
		Y:           y,
		Width:       math.Max(24, w),
		Height:      math.Max(24, h),
		StrokeColor: cv.defaultStroke,
		FillColor:   cv.defaultFill,
		StrokeWidth: cv.defaultStrokeWidth,
		StrokeStyle: cv.defaultStrokeStyle,
		Opacity:     cv.defaultOpacity,
		geomVersion: nextElementGeomVersion(),
	}
	switch t {
	case ElementRect:
		cr := cv.defaultCornerRadius
		el.CornerRadius = &cr
	case ElementSticky:
		el.Tone = cv.defaultTone
		el.StrokeWidth = 1
	case ElementFrame:
		el.Title = "Frame"
		el.StrokeWidth = 1.5
		el.StrokeStyle = StrokeDashed
		el.FillColor = "transparent"
	}
	return el
}

func (cv *Canvas) recordZoomGesture() {
	cv.lastZoomAt = cv.now()
}

func (cv *Canvas) isDraggingOrDrawing() bool {
	return cv.drag != nil
}

func (cv *Canvas) currentDropLocalPoint(el ui.Element) Point {
	if x, y, ok := el.PointerPosition(); ok {
		return Point{X: float64(x), Y: float64(y)}
	}
	if cv.hasHover {
		return cv.hoverLocal
	}
	cx := float64(cv.canvasW) / 2
	cy := float64(cv.canvasH) / 2
	if cx <= 0 {
		cx = 480
	}
	if cy <= 0 {
		cy = 300
	}
	return Point{X: cx, Y: cy}
}

func (cv *Canvas) currentCanvasCursor() ui.Cursor {
	if cv.drag != nil && cv.drag.mode == dragPan {
		return ui.CursorGrabbing
	}
	if cv.tool == ToolHand || cv.spaceHeld {
		return ui.CursorGrab
	}
	if cv.tool == ToolSelect && cv.hasHover && len(cv.selected) == 1 {
		for id := range cv.selected {
			if idx := cv.findElementIndex(id); idx >= 0 {
				el := cv.scene.Elements[idx]
				if _, ok := HitTestQuickConnectPort(cv.hoverWorld, el, cv.scene.Viewport.Zoom); ok {
					return ui.CursorCrosshair
				}
				if !el.Locked && el.Type != ElementArrow && el.Type != ElementLine && el.Type != ElementPen {
					b := RectBounds{X: el.X, Y: el.Y, Width: el.Width, Height: el.Height}
					if h, ok := HitTestResizeHandle(cv.hoverWorld, b, cv.scene.Viewport.Zoom); ok {
						return CursorForResizeHandle(h)
					}
				}
			}
		}
		return ui.CursorDefault
	}
	if cv.tool == ToolText {
		return ui.CursorText
	}
	if cv.tool != ToolSelect {
		return ui.CursorCrosshair
	}
	return ui.CursorDefault
}

// --- Image File Drop & Native File Dialog Upload ---

var openImageDialog = mygo.Dialog.Open

func (cv *Canvas) triggerImageInsert() {
	if cv.deps.UploadBlob == nil {
		return
	}
	uploadFn := cv.deps.UploadBlob
	invalidateFn := cv.deps.Invalidate
	dialogFn := openImageDialog
	cv.mu.Lock()
	targetWBID := cv.wbID
	cv.mu.Unlock()
	center := Point{X: 120, Y: 120}
	if cv.canvasW > 0 && cv.canvasH > 0 {
		center = ScreenToWorld(Point{X: float64(cv.canvasW) / 2, Y: float64(cv.canvasH) / 2}, cv.scene.Viewport)
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				cv.reportError("Failed to select image", fmt.Errorf("%v", r))
			}
		}()
		paths, err := dialogFn(mygo.OpenDialogOptions{
			Title:    "Insert image",
			Multiple: true,
			Filters: []mygo.FileFilter{{
				Name:       "Images",
				MIMETypes:  []string{"image/*"},
				Extensions: []string{"png", "jpg", "jpeg", "gif", "webp", "bmp", "svg"},
			}},
		})
		if err != nil {
			cv.reportError("Failed to select image", err)
			return
		}
		if len(paths) == 0 {
			return
		}
		cv.mu.Lock()
		stillActive := cv.wbID == targetWBID
		cv.mu.Unlock()
		if !stillActive {
			return
		}
		var created []pendingUpload
		for i, p := range paths {
			name := filepath.Base(p)
			data, readErr := os.ReadFile(p)
			if readErr != nil {
				cv.reportError("Failed to read image", fmt.Errorf("%s: %w", name, readErr))
				continue
			}
			if len(data) == 0 {
				cv.reportError("Failed to read image", fmt.Errorf("%s is empty", name))
				continue
			}
			mimeType := http.DetectContentType(data)
			if !strings.HasPrefix(mimeType, "image/") && !strings.EqualFold(filepath.Ext(p), ".svg") {
				cv.reportError("Unsupported image format", fmt.Errorf("%s is not a supported image", name))
				continue
			}
			if strings.EqualFold(filepath.Ext(p), ".svg") {
				mimeType = "image/svg+xml"
			}
			up, upErr := uploadFn(name, mimeType, data)
			if upErr != nil || up == nil || up.SHA256 == "" {
				if upErr == nil {
					upErr = fmt.Errorf("upload returned an empty image reference for %s", name)
				}
				cv.reportError("Failed to upload image", upErr)
				continue
			}
			w, h := imageElementDimensions(up.Width, up.Height)
			el := Element{
				ID:            NewElementID("img"),
				Type:          ElementImage,
				X:             center.X - w/2 + float64(i)*28,
				Y:             center.Y - h/2 + float64(i)*28,
				Width:         w,
				Height:        h,
				StrokeColor:   "ink",
				FillColor:     "transparent",
				StrokeWidth:   1,
				StrokeStyle:   StrokeSolid,
				Opacity:       1,
				SHA256:        up.SHA256,
				Alt:           name,
				NaturalWidth:  up.Width,
				NaturalHeight: up.Height,
				geomVersion:   nextElementGeomVersion(),
			}
			created = append(created, pendingUpload{wbID: targetWBID, el: el})
		}
		if len(created) > 0 {
			cv.mu.Lock()
			enqueued := cv.wbID == targetWBID
			if enqueued {
				cv.pendingUploads = append(cv.pendingUploads, created...)
			}
			cv.mu.Unlock()
			if enqueued && invalidateFn != nil {
				invalidateFn()
			}
		}
	}()
}

func (cv *Canvas) handleDroppedFiles(paths []string, localPt Point) {
	if cv.deps.UploadBlob == nil || len(paths) == 0 {
		return
	}
	worldPt := ScreenToWorld(localPt, cv.scene.Viewport)
	var added []Element
	for i, path := range paths {
		name := filepath.Base(path)
		data, err := os.ReadFile(path)
		if err != nil {
			cv.reportError("Failed to read dropped image", fmt.Errorf("%s: %w", name, err))
			continue
		}
		if len(data) == 0 {
			cv.reportError("Failed to read dropped image", fmt.Errorf("%s is empty", name))
			continue
		}
		mimeType := http.DetectContentType(data)
		if !strings.HasPrefix(mimeType, "image/") && !strings.EqualFold(filepath.Ext(path), ".svg") {
			cv.reportError("Unsupported image format", fmt.Errorf("%s is not a supported image", name))
			continue
		}
		if strings.EqualFold(filepath.Ext(path), ".svg") {
			mimeType = "image/svg+xml"
		}
		up, err := cv.deps.UploadBlob(name, mimeType, data)
		if err != nil || up == nil || up.SHA256 == "" {
			if err == nil {
				err = fmt.Errorf("upload returned an empty image reference for %s", name)
			}
			cv.reportError("Failed to upload image", err)
			continue
		}
		w, h := imageElementDimensions(up.Width, up.Height)
		el := Element{
			ID:            NewElementID("img"),
			Type:          ElementImage,
			X:             SnapToGrid(worldPt.X-w/2+float64(i)*24, cv.gridSnap),
			Y:             SnapToGrid(worldPt.Y-h/2+float64(i)*24, cv.gridSnap),
			Width:         w,
			Height:        h,
			StrokeColor:   "ink",
			FillColor:     "transparent",
			StrokeWidth:   1,
			StrokeStyle:   StrokeSolid,
			Opacity:       1,
			SHA256:        up.SHA256,
			Alt:           name,
			NaturalWidth:  up.Width,
			NaturalHeight: up.Height,
			geomVersion:   nextElementGeomVersion(),
		}
		added = append(added, el)
	}
	if len(added) > 0 {
		cv.pushHistory()
		newSel := make(map[string]bool, len(added))
		for _, el := range added {
			cv.scene.Elements = append(cv.scene.Elements, el)
			newSel[el.ID] = true
		}
		cv.selected = newSel
		cv.markDirty()
	}
}

func (cv *Canvas) drainPendingUploads() {
	cv.mu.Lock()
	if len(cv.pendingUploads) == 0 || cv.loadErr != "" {
		cv.mu.Unlock()
		return
	}
	curWBID := cv.wbID
	var pending []Element
	for _, item := range cv.pendingUploads {
		if item.wbID == curWBID {
			pending = append(pending, item.el)
		}
	}
	cv.pendingUploads = nil
	cv.mu.Unlock()

	if len(pending) == 0 {
		return
	}

	cv.pushHistory()
	newSel := make(map[string]bool, len(pending))
	for _, el := range pending {
		cv.scene.Elements = append(cv.scene.Elements, el)
		newSel[el.ID] = true
	}
	cv.selected = newSel
	cv.markDirty()
}

func imageElementDimensions(nw, nh *int) (float64, float64) {
	const maxSide = 420.0
	if nw == nil || nh == nil || *nw <= 0 || *nh <= 0 {
		return 320, 220
	}
	w, h := float64(*nw), float64(*nh)
	scale := math.Min(1, maxSide/math.Max(w, h))
	return math.Max(80, math.Round(w*scale)), math.Max(60, math.Round(h*scale))
}

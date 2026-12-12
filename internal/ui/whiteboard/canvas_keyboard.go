package whiteboard

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

const (
	maxPasteOffsetSteps       = 8
	whiteboardClipboardFormat = transfer.Format("application/x-mote-whiteboard-elements+json")
	clipboardJPEGFormat       = transfer.Format("image/jpeg")
)

type inlineEditState struct {
	elementID string
	origValue string
	value     string
	isNewText bool
	snapshot  Scene
	focused   bool
}

// --- Inline Text Editor (pure ui.TextAreaBase with full CJK IME) ---

func (cv *Canvas) startInlineEdit(elID string) {
	idx := cv.findElementIndex(elID)
	if idx < 0 {
		return
	}
	el := cv.scene.Elements[idx]
	if el.Locked {
		return
	}
	var initial string
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText:
		initial = el.Text
	case ElementFrame:
		initial = el.Title
	case ElementArrow, ElementLine:
		initial = el.Label
	default:
		return
	}
	cv.inlineEdit = &inlineEditState{
		elementID: elID,
		origValue: initial,
		value:     initial,
		isNewText: false,
		snapshot:  snapshotScene(cv.scene),
	}
}

func (cv *Canvas) startInlineEditNew(elID string, preCreateSnap Scene) {
	cv.inlineEdit = &inlineEditState{
		elementID: elID,
		origValue: "",
		value:     "",
		isNewText: true,
		snapshot:  preCreateSnap,
	}
}

func (cv *Canvas) removeElementByID(id string) bool {
	idx := cv.findElementIndex(id)
	if idx < 0 {
		return false
	}
	cv.scene.Elements = append(cv.scene.Elements[:idx], cv.scene.Elements[idx+1:]...)
	cv.bumpSceneVersion()
	delete(cv.selected, id)
	if cv.pres.active && len(cv.OrderedFrames()) == 0 {
		cv.ExitPresentation()
	}
	return true
}

func cloneSceneWithoutElement(scene Scene, excludeID string) Scene {
	cp := snapshotScene(scene)
	kept := cp.Elements[:0]
	for _, el := range cp.Elements {
		if el.ID != excludeID {
			kept = append(kept, el)
		}
	}
	cp.Elements = kept
	return cp
}

func (cv *Canvas) createTextAndStartEdit(world Point) {
	preSnap := snapshotScene(cv.scene)
	w := defaultElementWidth(ElementText)
	h := defaultElementHeight(ElementText)
	el := cv.buildNewShapeElement(ElementText, world.X, world.Y-h/2, w, h)
	cv.scene.Elements = append(cv.scene.Elements, el)
	cv.bumpSceneVersion()
	cv.selected = map[string]bool{el.ID: true}
	cv.startInlineEditNew(el.ID, preSnap)
}

func (cv *Canvas) cancelInlineEdit() {
	ed := cv.inlineEdit
	if ed == nil {
		return
	}
	cv.inlineEdit = nil
	if ed.isNewText {
		cv.removeElementByID(ed.elementID)
		return
	}
	idx := cv.findElementIndex(ed.elementID)
	if idx < 0 {
		return
	}
	el := &cv.scene.Elements[idx]
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText:
		el.Text = ed.origValue
	case ElementFrame:
		el.Title = ed.origValue
	case ElementArrow, ElementLine:
		el.Label = ed.origValue
	}
	cv.bumpSceneVersion()
}

func (cv *Canvas) commitInlineEdit() {
	ed := cv.inlineEdit
	if ed == nil {
		return
	}
	cv.inlineEdit = nil
	if ed.isNewText && strings.TrimSpace(ed.value) == "" {
		cv.removeElementByID(ed.elementID)
		return
	}
	idx := cv.findElementIndex(ed.elementID)
	if idx < 0 {
		return
	}
	var preSnap Scene
	if ed.isNewText {
		// Strip only the newly added element so any async uploads received while typing survive Undo.
		preSnap = cloneSceneWithoutElement(cv.scene, ed.elementID)
	} else {
		preSnap = ed.snapshot
	}
	el := &cv.scene.Elements[idx]
	changed := ed.isNewText
	switch el.Type {
	case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText:
		if el.Text != ed.value {
			el.Text = ed.value
			changed = true
		}
	case ElementFrame:
		v := strings.TrimSpace(ed.value)
		if v == "" {
			v = "Frame"
		}
		if el.Title != v {
			el.Title = v
			changed = true
		}
	case ElementArrow, ElementLine:
		if el.Label != ed.value {
			el.Label = ed.value
			changed = true
		}
	}
	if changed {
		cv.history.PushOwned(preSnap)
		cv.markDirty()
	}
}

func (cv *Canvas) renderInlineTextEditor(c *ui.Context, pal BoardPalette) {
	ed := cv.inlineEdit
	if ed == nil {
		return
	}
	idx := cv.findElementIndex(ed.elementID)
	if idx < 0 {
		cv.inlineEdit = nil
		return
	}
	el := cv.scene.Elements[idx]
	vp := cv.displayVP
	if vp.Zoom <= 0 {
		vp = cv.scene.Viewport
	}

	var box RectBounds
	var stickyBg ui.Color
	isSticky := false
	fgCol := design.ColorForeground()
	fontSize := float32(elementFontSize(el, 14) * vp.Zoom)
	fontSize = max(11, min(32, fontSize))

	switch el.Type {
	case ElementFrame:
		scr := WorldToScreen(Point{X: el.X, Y: el.Y - 28}, vp)
		box = RectBounds{X: scr.X, Y: scr.Y, Width: math.Max(160, 220*vp.Zoom), Height: 34}
	case ElementArrow, ElementLine:
		byID := cv.cachedElementsPtrByID()
		start, end := resolveConnectorEndpointsPtr(&el, byID)
		lw := math.Max(36, MeasureApproxTextWidth(strings.TrimSpace(el.Label), 11.5)+16)
		var lc Point
		if el.Routing == RoutingOrthogonal {
			pts := resolveConnectorOrthoPointsPtr(&el, byID)
			lc = OrthoConnectorLabelPosition(pts, lw, 24, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
		} else {
			lc = ConnectorLabelPosition(start, end, el.Routing, lw, 24, el.StartArrowhead == ArrowheadArrow, el.EndArrowhead == ArrowheadArrow)
		}
		mid := WorldToScreen(lc, vp)
		w := 160.0
		h := 34.0
		box = RectBounds{X: mid.X - w/2, Y: mid.Y - h/2, Width: w, Height: h}
	case ElementSticky:
		scr := WorldToScreen(Point{X: el.X + 8, Y: el.Y + 8}, vp)
		box = RectBounds{
			X:      scr.X,
			Y:      scr.Y,
			Width:  math.Max(120, (el.Width-16)*vp.Zoom),
			Height: math.Max(60, (el.Height-16)*vp.Zoom),
		}
		tc := pal.StickyTone(string(el.Tone))
		stickyBg = tc.Bg
		fgCol = tc.Text
		isSticky = true
	default:
		scr := WorldToScreen(Point{X: el.X + 6, Y: el.Y + 6}, vp)
		box = RectBounds{
			X:      scr.X,
			Y:      scr.Y,
			Width:  math.Max(120, (el.Width-12)*vp.Zoom),
			Height: math.Max(42, (el.Height-12)*vp.Zoom),
		}
	}

	if cv.canvasW > 0 {
		maxW := math.Max(80, float64(cv.canvasW)-16)
		box.Width = math.Min(box.Width, maxW)
		box.X = clampFloat(box.X, 8, math.Max(8, float64(cv.canvasW)-box.Width-8))
	}
	if cv.canvasH > 0 {
		minTop := float64(design.SurfaceHeaderBottom() + 8)
		if float64(cv.canvasH) < minTop+box.Height+16 {
			minTop = 8
		}
		maxH := math.Max(34, float64(cv.canvasH)-minTop-8)
		box.Height = math.Min(box.Height, maxH)
		box.Y = clampFloat(box.Y, minTop, math.Max(minTop, float64(cv.canvasH)-box.Height-8))
	}

	wrap := ui.Box(c).Key("wb-inline-edit-"+ed.elementID).
		Absolute().
		Left(float32(box.X)).
		Top(float32(box.Y)).
		Width(float32(box.Width)).
		Height(float32(box.Height)).
		Padding(4, 6).
		ZIndex(31)
	if isSticky {
		wrap.Background(stickyBg).Radius(8)
		design.ApplyShadows(wrap, design.ShadowPopover())
	} else {
		design.ApplyLiquidGlass(c, wrap, design.GlassPopover, 8)
	}
	wrap.Border(1.5, pal.Primary)

	var textFocusLeft bool
	wrap.Children(func() {
		ta := ui.TextAreaBase(c.Key("wb-inline-ta-"+ed.elementID), &ed.value).
			FillWidth().
			FillHeight().
			Font(theme.UIFamily()).
			FontSize(fontSize).
			TextColor(fgCol).
			Placeholder("Type something…").
			PlaceholderColor(design.ColorPlaceholder()).
			CaretColor(theme.Caret()).
			SelectionColor(theme.Selection()).
			FocusRing(false).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape {
					cv.cancelInlineEdit()
					return true
				}
				if k.Key == ui.KeyEnter && (k.Mods&ui.Cmd != 0 || el.Type == ElementFrame || el.Type == ElementArrow || el.Type == ElementLine) {
					ed.value = k.Text()
					cv.commitInlineEdit()
					return true
				}
				return false
			})
		design.ApplyScrollbar(ta, 0)
		if !ed.focused {
			ta.AutoFocus()
			ed.focused = true
		} else if ta.FocusLeft() {
			textFocusLeft = true
		}
		if cv.inlineEdit != nil && ta.Shortcut(0, ui.KeyEscape) {
			cv.cancelInlineEdit()
		}
	})
	if cv.inlineEdit != nil {
		pressedOutside := wrap.PressedOutside()
		if textFocusLeft || pressedOutside {
			cv.commitInlineEdit()
			cv.invalidate()
		}
	}
}

// --- Keyboard shortcuts (100% suppressed while editing text or in modal!) ---

func (cv *Canvas) handleWindowShortcuts(c *ui.Context, readOnly bool) {
	cv.pruneCardTitleEdit(readOnly || cv.pres.active)
	if cv.pres.active {
		if c.Shortcut(0, ui.KeyEscape) || c.Shortcut(ui.Cmd|ui.Alt, ui.KeyP) || c.Shortcut(ui.Ctrl|ui.Alt, ui.KeyP) {
			cv.ExitPresentation()
			return
		}
		switch {
		case c.Shortcut(0, ui.KeyRight), c.Shortcut(0, ui.KeyDown), c.Shortcut(0, ui.KeySpace):
			cv.NextFrame()
			return
		case c.Shortcut(0, ui.KeyLeft), c.Shortcut(0, ui.KeyUp):
			cv.PrevFrame()
			return
		}
		return
	}
	if cv.picker.open || cv.helpOpen || cv.ctxMenu.open {
		return
	}
	if cv.noteCardMenuID != "" || cv.shapesMenuOpen || cv.miniBarPopover != "" {
		if c.Shortcut(0, ui.KeyEscape) {
			if cv.noteCardMenuID != "" {
				cv.noteCardMenuID = ""
			} else if cv.shapesMenuOpen {
				cv.shapesMenuOpen = false
			} else {
				cv.miniBarPopover = ""
			}
		}
		return
	}
	if cv.drag != nil || cv.cardDrag != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			if cv.drag != nil {
				cv.cancelActiveDrag()
			} else if cv.cardDrag != nil {
				cv.cancelCardDrag()
			}
		}
		return
	}
	if cv.editingCardTitleElID != "" && !c.FocusTakesText() && c.Shortcut(0, ui.KeyEscape) {
		cv.cancelNoteCardTitleEdit()
		return
	}
	if cv.inlineEdit != nil && !c.FocusTakesText() && c.Shortcut(0, ui.KeyEscape) {
		cv.cancelInlineEdit()
		return
	}
	textEditing := cv.inlineEdit != nil || cv.editingCardTitleElID != "" || c.FocusTakesText()

	if !textEditing {
		if !readOnly && c.Shortcut(ui.Cmd, ui.KeyZ) {
			cv.Undo()
			return
		}
		if !readOnly && (c.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) || c.Shortcut(ui.Cmd, ui.KeyY)) {
			cv.Redo()
			return
		}
		if !readOnly && c.Shortcut(ui.Cmd, ui.KeyD) {
			cv.duplicateSelected()
			return
		}
		if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyP) || c.Shortcut(ui.Ctrl|ui.Alt, ui.KeyP) {
			cv.EnterPresentation()
			return
		}
		if !readOnly && (c.Shortcut(ui.Cmd|ui.Shift, ui.KeyG) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyG)) {
			cv.UngroupSelected()
			return
		}
		if !readOnly && (c.Shortcut(ui.Cmd, ui.KeyG) || c.Shortcut(ui.Ctrl, ui.KeyG)) {
			cv.GroupSelected()
			return
		}
		if !readOnly && (c.Shortcut(ui.Cmd|ui.Shift, ui.KeyL) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyL)) {
			cv.ToggleLockSelected()
			return
		}
		if !readOnly && (c.Shortcut(ui.Cmd|ui.Shift, ui.KeyA) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyA)) {
			cv.AutoLayoutSelectedOrAll()
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyA) {
			cv.selectAll()
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyC) {
			cv.copySelectedWithContext(c)
			return
		}
		if !readOnly && c.Shortcut(ui.Cmd, ui.KeyV) {
			cv.pasteFromContext(c, nil)
			return
		}
		if c.Shortcut(ui.Cmd, ui.Key0) {
			cv.ResetZoom()
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyEqual) {
			cv.ZoomIn()
			return
		}
		if c.Shortcut(ui.Cmd, ui.KeyMinus) {
			cv.ZoomOut()
			return
		}
		if c.Shortcut(ui.Shift, ui.Key1) {
			cv.ZoomFit()
			return
		}
		if c.Shortcut(ui.Shift, ui.KeySlash) {
			cv.helpOpen = true
			return
		}

		if !readOnly && len(cv.selected) > 0 && (c.Shortcut(0, ui.KeyBackspace) || c.Shortcut(0, ui.KeyDelete)) {
			cv.deleteSelected()
			return
		}

		if !readOnly && !cv.ctxMenu.open && cv.drag == nil && cv.cardDrag == nil && len(cv.selected) > 0 {
			switch {
			case c.Shortcut(0, ui.KeyUp):
				cv.nudgeSelected(0, -1)
				return
			case c.Shortcut(0, ui.KeyDown):
				cv.nudgeSelected(0, 1)
				return
			case c.Shortcut(0, ui.KeyLeft):
				cv.nudgeSelected(-1, 0)
				return
			case c.Shortcut(0, ui.KeyRight):
				cv.nudgeSelected(1, 0)
				return
			case c.Shortcut(ui.Shift, ui.KeyUp):
				cv.nudgeSelected(0, -GridSize)
				return
			case c.Shortcut(ui.Shift, ui.KeyDown):
				cv.nudgeSelected(0, GridSize)
				return
			case c.Shortcut(ui.Shift, ui.KeyLeft):
				cv.nudgeSelected(-GridSize, 0)
				return
			case c.Shortcut(ui.Shift, ui.KeyRight):
				cv.nudgeSelected(GridSize, 0)
				return
			}

			if len(cv.selected) == 1 && c.Shortcut(0, ui.KeyTab) {
				if cv.addMindmapChild() {
					return
				}
			}

			if len(cv.selected) == 1 && c.Shortcut(0, ui.KeyEnter) {
				if cv.addMindmapSibling() {
					return
				}
				for id := range cv.selected {
					idx := cv.findElementIndex(id)
					if idx < 0 || cv.scene.Elements[idx].Locked {
						break
					}
					el := cv.scene.Elements[idx]
					switch el.Type {
					case ElementRect, ElementEllipse, ElementDiamond, ElementSticky, ElementText, ElementArrow, ElementLine, ElementFrame:
						cv.startInlineEdit(id)
					case ElementNoteCard:
						cv.toggleNoteCardDisplayMode(id)
					}
				}
				return
			}
		}

		if cv.drag != nil || cv.cardDrag != nil || len(cv.selected) > 0 || cv.tool != ToolSelect {
			if c.Shortcut(0, ui.KeyEscape) {
				if cv.drag != nil {
					cv.cancelActiveDrag()
					return
				}
				if cv.cardDrag != nil {
					cv.cancelCardDrag()
					return
				}
				if len(cv.selected) > 0 {
					cv.selected = make(map[string]bool)
					return
				}
				cv.tool = ToolSelect
				return
			}
		}

		if !readOnly {
			switch {
			case c.Shortcut(0, ui.KeyV):
				cv.shapesMenuOpen = false
				cv.tool = ToolSelect
			case c.Shortcut(0, ui.KeyH):
				cv.shapesMenuOpen = false
				cv.tool = ToolHand
			case c.Shortcut(0, ui.KeyP):
				cv.shapesMenuOpen = false
				cv.tool = ToolPen
			case c.Shortcut(0, ui.KeyR):
				cv.shapesMenuOpen = false
				cv.tool = ToolRect
			case c.Shortcut(0, ui.KeyO):
				cv.shapesMenuOpen = false
				cv.tool = ToolEllipse
			case c.Shortcut(0, ui.KeyD):
				cv.shapesMenuOpen = false
				cv.tool = ToolDiamond
			case c.Shortcut(0, ui.KeyS):
				cv.shapesMenuOpen = false
				cv.tool = ToolSticky
			case c.Shortcut(0, ui.KeyA):
				cv.shapesMenuOpen = false
				cv.tool = ToolArrow
			case c.Shortcut(0, ui.KeyL):
				cv.shapesMenuOpen = false
				cv.tool = ToolLine
			case c.Shortcut(0, ui.KeyT):
				cv.shapesMenuOpen = false
				cv.tool = ToolText
			case c.Shortcut(0, ui.KeyF):
				cv.shapesMenuOpen = false
				cv.tool = ToolFrame
			case c.Shortcut(0, ui.KeyE):
				cv.shapesMenuOpen = false
				cv.tool = ToolEraser
			case c.Shortcut(0, ui.KeyI):
				cv.shapesMenuOpen = false
				cv.triggerImageInsert()
			case c.Shortcut(0, ui.KeyN):
				cv.shapesMenuOpen = false
				cv.OpenNotePicker()
			}
		}
	}
}

// --- Keyboard Nudge, Lock, Duplicate, Copy/Paste, and Selection Actions ---

func (cv *Canvas) nudgeSelected(dx, dy float64) {
	if len(cv.selected) == 0 || (dx == 0 && dy == 0) {
		return
	}
	moveIDs := make(map[string]bool, len(cv.selected))
	for id := range cv.selected {
		idx := cv.findElementIndex(id)
		if idx < 0 || cv.scene.Elements[idx].Locked {
			continue
		}
		moveIDs[id] = true
		if cv.scene.Elements[idx].Type == ElementFrame {
			for _, childID := range ElementsInsideFrame(cv.scene.Elements[idx], cv.scene.Elements) {
				if cIdx := cv.findElementIndex(childID); cIdx >= 0 && !cv.scene.Elements[cIdx].Locked {
					moveIDs[childID] = true
				}
			}
		}
	}
	if len(moveIDs) == 0 {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if !moveIDs[el.ID] {
			continue
		}
		el.X += dx
		el.Y += dy
		if el.Type == ElementArrow || el.Type == ElementLine {
			if el.StartBinding == nil || moveIDs[el.StartBinding.ElementID] {
				el.StartPoint.X += dx
				el.StartPoint.Y += dy
			}
			if el.EndBinding == nil || moveIDs[el.EndBinding.ElementID] {
				el.EndPoint.X += dx
				el.EndPoint.Y += dy
			}
			b := ComputeConnectorBounds(el.StartPoint, el.EndPoint)
			el.X, el.Y, el.Width, el.Height = b.X, b.Y, b.Width, b.Height
		}
	}
	SyncBoundConnectorsWithIndex(cv.scene.Elements, cv.cachedElementsPtrByID(), cv.cachedBoundConnectors(), moveIDs)
	cv.markDirty()
}

// ToggleLockSelected toggles the Locked state on all currently selected elements.
func (cv *Canvas) ToggleLockSelected() {
	cv.toggleLockSelected()
}

func (cv *Canvas) toggleLockSelected() {
	if len(cv.selected) == 0 {
		return
	}
	allLocked := true
	hasTarget := false
	for _, el := range cv.scene.Elements {
		if cv.selected[el.ID] {
			hasTarget = true
			if !el.Locked {
				allLocked = false
				break
			}
		}
	}
	if !hasTarget {
		return
	}
	nextLock := !allLocked
	// Dismiss any active inline edits on selected elements BEFORE iterating cv.scene.Elements,
	// since cancelInlineEdit removes newly created empty text elements and shortens the slice.
	if nextLock {
		if cv.editingCardTitleElID != "" && cv.selected[cv.editingCardTitleElID] {
			cv.clearNoteCardTitleEdit()
		}
		if cv.inlineEdit != nil && cv.selected[cv.inlineEdit.elementID] {
			cv.cancelInlineEdit()
		}
		willChange := false
		for _, el := range cv.scene.Elements {
			if cv.selected[el.ID] && el.Locked != nextLock {
				willChange = true
				break
			}
		}
		if !willChange {
			return
		}
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		if cv.selected[cv.scene.Elements[i].ID] {
			cv.scene.Elements[i].Locked = nextLock
		}
	}
	cv.markDirty()
}

func (cv *Canvas) duplicateSelected() {
	elems := cv.selectedElements()
	if len(elems) == 0 {
		return
	}
	cv.pushHistory()
	idMap := make(map[string]string, len(elems))
	clones := make([]Element, len(elems))
	for i, el := range elems {
		cp := CloneElement(el)
		cp.ID = NewElementID(string(el.Type))
		cp.Locked = false
		cp.bumpGeomVersion()
		idMap[el.ID] = cp.ID
		cp.X += 24
		cp.Y += 24
		if cp.Type == ElementArrow || cp.Type == ElementLine {
			cp.StartPoint.X += 24
			cp.StartPoint.Y += 24
			cp.EndPoint.X += 24
			cp.EndPoint.Y += 24
		}
		clones[i] = cp
	}
	newSel := make(map[string]bool, len(clones))
	for i := range clones {
		if clones[i].StartBinding != nil {
			if mapped, ok := idMap[clones[i].StartBinding.ElementID]; ok {
				clones[i].StartBinding.ElementID = mapped
			} else {
				clones[i].StartBinding = nil
			}
		}
		if clones[i].EndBinding != nil {
			if mapped, ok := idMap[clones[i].EndBinding.ElementID]; ok {
				clones[i].EndBinding.ElementID = mapped
			} else {
				clones[i].EndBinding = nil
			}
		}
		newSel[clones[i].ID] = true
	}
	remapClonedGroupIDs(clones)
	cv.scene.Elements = append(cv.scene.Elements, clones...)
	cv.selected = newSel
	cv.markDirty()
}

func summarizeElementsPlainText(elems []Element) string {
	parts := make([]string, 0, len(elems))
	for _, el := range elems {
		var s string
		switch el.Type {
		case ElementFrame, ElementNoteCard:
			s = strings.TrimSpace(el.Title)
		case ElementArrow, ElementLine:
			s = strings.TrimSpace(el.Label)
		case ElementImage:
			s = strings.TrimSpace(el.Alt)
		default:
			s = strings.TrimSpace(el.Text)
		}
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}

func (cv *Canvas) copySelected() {
	cv.copySelectedWithContext(nil)
}

func (cv *Canvas) copySelectedWithContext(c *ui.Context) {
	elems := cv.selectedElements()
	if len(elems) == 0 {
		return
	}
	cv.clipboard = make([]Element, len(elems))
	for i, el := range elems {
		cv.clipboard[i] = CloneElement(el)
	}
	cv.pasteStep = 0
	cv.lastCopiedRaw = nil
	cv.hasCopiedClipText = false
	cv.clipboardUsesTransfer = false
	if c != nil {
		svc := c.Services()
		summary := summarizeElementsPlainText(elems)
		if raw, err := json.Marshal(cv.clipboard); err == nil {
			svc.WriteClipboardData(transfer.New(transfer.NewItem(
				transfer.Bytes(whiteboardClipboardFormat, raw),
				transfer.Bytes(transfer.Text, []byte(summary)),
			)))
			cv.lastCopiedRaw = raw
			if check, checkErr := svc.ReadClipboardData(whiteboardClipboardFormat).Read(whiteboardClipboardFormat); checkErr == nil && len(check) > 0 {
				cv.clipboardUsesTransfer = true
			}
		} else {
			svc.WriteClipboard(summary)
		}
		cv.lastCopiedClipText = svc.ReadClipboard()
		cv.hasCopiedClipText = true
	}
	msg := "Copied to clipboard"
	if len(elems) > 1 {
		msg = fmt.Sprintf("Copied %d items", len(elems))
	}
	cv.notifyToastInfo(msg)
}

func (cv *Canvas) canPasteFromContext(c *ui.Context) bool {
	if len(cv.clipboard) > 0 {
		return true
	}
	if c == nil {
		return false
	}
	svc := c.Services()
	for _, f := range svc.ClipboardFormats() {
		if f == whiteboardClipboardFormat {
			return true
		}
		if cv.deps.UploadBlob != nil && (f == transfer.PNG || f == clipboardJPEGFormat) {
			return true
		}
	}
	return strings.TrimSpace(svc.ReadClipboard()) != ""
}

func (cv *Canvas) pasteFromContext(c *ui.Context, worldTarget *Point) {
	if c != nil {
		svc := c.Services()
		if wbBytes, err := svc.ReadClipboardData(whiteboardClipboardFormat).Read(whiteboardClipboardFormat); err == nil && len(wbBytes) > 0 {
			var decoded []Element
			if json.Unmarshal(wbBytes, &decoded) == nil && len(decoded) > 0 {
				if string(wbBytes) != string(cv.lastCopiedRaw) {
					cv.clipboard = decoded
					cv.lastCopiedRaw = append([]byte(nil), wbBytes...)
					cv.pasteStep = 0
				}
				cv.pasteAt(worldTarget)
				return
			}
		}
		if cv.deps.UploadBlob != nil {
			imgData := svc.ReadClipboardData(transfer.PNG, clipboardJPEGFormat)
			if pngBytes, err := imgData.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
				cv.pasteImageBytes(pngBytes, "image/png", worldTarget)
				return
			}
			if jpgBytes, err := imgData.Read(clipboardJPEGFormat); err == nil && len(jpgBytes) > 0 {
				cv.pasteImageBytes(jpgBytes, "image/jpeg", worldTarget)
				return
			}
		}
		curText := svc.ReadClipboard()
		trimmed := strings.TrimSpace(curText)
		if trimmed != "" {
			externalUpdated := len(cv.clipboard) == 0 ||
				cv.clipboardUsesTransfer ||
				!cv.hasCopiedClipText ||
				curText != cv.lastCopiedClipText
			if externalUpdated {
				cv.pastePlainText(trimmed, worldTarget)
				return
			}
		}
	}
	cv.pasteAt(worldTarget)
}

func (cv *Canvas) pasteImageBytes(data []byte, mimeType string, worldTarget *Point) {
	if cv.deps.UploadBlob == nil || len(data) == 0 {
		return
	}
	filename := "pasted-image.png"
	if mimeType == "image/jpeg" {
		filename = "pasted-image.jpg"
	}
	up, err := cv.deps.UploadBlob(filename, mimeType, data)
	if err != nil || up == nil || up.SHA256 == "" {
		if err == nil {
			err = fmt.Errorf("upload returned an empty image reference")
		}
		cv.reportError("Failed to upload image", err)
		return
	}
	w, h := imageElementDimensions(up.Width, up.Height)
	pos := Point{X: 120, Y: 120}
	if worldTarget != nil {
		pos = *worldTarget
	} else if cv.canvasW > 0 && cv.canvasH > 0 {
		pos = ScreenToWorld(Point{X: float64(cv.canvasW) / 2, Y: float64(cv.canvasH) / 2}, cv.scene.Viewport)
	}
	cv.pushHistory()
	el := Element{
		ID:            NewElementID("img"),
		Type:          ElementImage,
		X:             SnapToGrid(pos.X-w/2, cv.gridSnap),
		Y:             SnapToGrid(pos.Y-h/2, cv.gridSnap),
		Width:         w,
		Height:        h,
		StrokeColor:   "ink",
		FillColor:     "transparent",
		StrokeWidth:   1,
		StrokeStyle:   StrokeSolid,
		Opacity:       1,
		SHA256:        up.SHA256,
		Alt:           filename,
		NaturalWidth:  up.Width,
		NaturalHeight: up.Height,
		geomVersion:   nextElementGeomVersion(),
	}
	cv.scene.Elements = append(cv.scene.Elements, el)
	cv.selected = map[string]bool{el.ID: true}
	cv.markDirty()
}

func (cv *Canvas) pasteAt(worldTarget *Point) {
	if len(cv.clipboard) == 0 {
		return
	}
	cv.pushHistory()
	var offsetX, offsetY float64
	if worldTarget != nil {
		offsetX, offsetY = 24.0, 24.0
		if b, ok := SceneBounds(cv.clipboard); ok {
			offsetX = worldTarget.X - (b.X + b.Width/2)
			offsetY = worldTarget.Y - (b.Y + b.Height/2)
		}
	} else {
		cv.pasteStep++
		step := ((cv.pasteStep - 1) % maxPasteOffsetSteps) + 1
		offsetX = float64(step) * 24.0
		offsetY = float64(step) * 24.0
		if cv.canvasW > 0 && cv.canvasH > 0 {
			if b, ok := SceneBounds(cv.clipboard); ok {
				visMin := ScreenToWorld(Point{X: 0, Y: 0}, cv.scene.Viewport)
				visMax := ScreenToWorld(Point{X: float64(cv.canvasW), Y: float64(cv.canvasH)}, cv.scene.Viewport)
				offscreen := b.X+b.Width < visMin.X || b.X > visMax.X || b.Y+b.Height < visMin.Y || b.Y > visMax.Y
				if offscreen {
					centerX := (visMin.X + visMax.X) * 0.5
					centerY := (visMin.Y + visMax.Y) * 0.5
					cascade := float64(step-1) * 24.0
					offsetX = centerX - (b.X + b.Width/2) + cascade
					offsetY = centerY - (b.Y + b.Height/2) + cascade
				}
			}
		}
	}
	idMap := make(map[string]string, len(cv.clipboard))
	clones := make([]Element, len(cv.clipboard))
	for i, el := range cv.clipboard {
		cp := CloneElement(el)
		cp.ID = NewElementID(string(el.Type))
		cp.Locked = false
		cp.bumpGeomVersion()
		idMap[el.ID] = cp.ID
		cp.X += offsetX
		cp.Y += offsetY
		if cp.Type == ElementArrow || cp.Type == ElementLine {
			cp.StartPoint.X += offsetX
			cp.StartPoint.Y += offsetY
			cp.EndPoint.X += offsetX
			cp.EndPoint.Y += offsetY
		}
		clones[i] = cp
	}
	newSel := make(map[string]bool, len(clones))
	for i := range clones {
		if clones[i].StartBinding != nil {
			if mapped, ok := idMap[clones[i].StartBinding.ElementID]; ok {
				clones[i].StartBinding.ElementID = mapped
			} else {
				clones[i].StartBinding = nil
			}
		}
		if clones[i].EndBinding != nil {
			if mapped, ok := idMap[clones[i].EndBinding.ElementID]; ok {
				clones[i].EndBinding.ElementID = mapped
			} else {
				clones[i].EndBinding = nil
			}
		}
		newSel[clones[i].ID] = true
	}
	remapClonedGroupIDs(clones)
	cv.scene.Elements = append(cv.scene.Elements, clones...)
	cv.selected = newSel
	cv.markDirty()
}

func remapClonedGroupIDs(clones []Element) {
	if len(clones) == 0 {
		return
	}
	counts := make(map[string]int)
	for i := range clones {
		if clones[i].GroupID != "" {
			counts[clones[i].GroupID]++
		}
	}
	if len(counts) == 0 {
		return
	}
	mapped := make(map[string]string, len(counts))
	for gid, n := range counts {
		if n >= 2 {
			mapped[gid] = NewElementID("grp")
		} else {
			mapped[gid] = ""
		}
	}
	for i := range clones {
		if clones[i].GroupID != "" {
			clones[i].GroupID = mapped[clones[i].GroupID]
		}
	}
}

// GroupSelected assigns a shared GroupID to 2+ currently selected unlocked elements and pushes undo history.
func (cv *Canvas) GroupSelected() {
	if !cv.CanGroupSelected() {
		return
	}
	gid := NewElementID("grp")
	cv.pushHistory()
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked {
			el.GroupID = gid
		}
	}
	cv.markDirty()
}

// UngroupSelected clears GroupID on any selected unlocked elements that belong to a group and pushes undo history.
func (cv *Canvas) UngroupSelected() {
	if !cv.CanUngroupSelected() {
		return
	}
	affectedGroups := make(map[string]bool)
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.GroupID != "" {
			affectedGroups[el.GroupID] = true
		}
	}
	if len(affectedGroups) == 0 {
		return
	}
	cv.pushHistory()
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.GroupID != "" {
			el.GroupID = ""
		}
	}
	// Clean up any singleton group left behind if all other members were ungrouped.
	remaining := make(map[string]int, len(affectedGroups))
	for i := range cv.scene.Elements {
		gid := cv.scene.Elements[i].GroupID
		if gid != "" && affectedGroups[gid] {
			remaining[gid]++
		}
	}
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if el.GroupID != "" && affectedGroups[el.GroupID] && remaining[el.GroupID] < 2 && !el.Locked {
			el.GroupID = ""
		}
	}
	cv.markDirty()
}

// CanGroupSelected reports whether 2+ unlocked elements are selected and are not already one exclusive group.
func (cv *Canvas) CanGroupSelected() bool {
	if len(cv.selected) < 2 {
		return false
	}
	unlockedCount := 0
	sharedGroup := ""
	sameNonEmpty := true
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if !cv.selected[el.ID] || el.Locked {
			continue
		}
		unlockedCount++
		if el.GroupID == "" {
			sameNonEmpty = false
		} else if sharedGroup == "" {
			sharedGroup = el.GroupID
		} else if el.GroupID != sharedGroup {
			sameNonEmpty = false
		}
	}
	if unlockedCount < 2 {
		return false
	}
	if sameNonEmpty && sharedGroup != "" {
		totalInGroup := 0
		for i := range cv.scene.Elements {
			if cv.scene.Elements[i].GroupID == sharedGroup {
				totalInGroup++
			}
		}
		if totalInGroup == unlockedCount {
			return false
		}
	}
	return true
}

// CanUngroupSelected reports whether any selected unlocked element has a non-empty GroupID.
func (cv *Canvas) CanUngroupSelected() bool {
	if len(cv.selected) == 0 {
		return false
	}
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if cv.selected[el.ID] && !el.Locked && el.GroupID != "" {
			return true
		}
	}
	return false
}

// AllSelectedSameGroup reports whether 2+ selected elements all share the same non-empty GroupID.
func (cv *Canvas) AllSelectedSameGroup() bool {
	if len(cv.selected) < 2 {
		return false
	}
	shared := ""
	count := 0
	for i := range cv.scene.Elements {
		el := &cv.scene.Elements[i]
		if !cv.selected[el.ID] {
			continue
		}
		if el.GroupID == "" {
			return false
		}
		if shared == "" {
			shared = el.GroupID
		} else if el.GroupID != shared {
			return false
		}
		count++
	}
	return count >= 2 && shared != ""
}

func (cv *Canvas) groupMemberIDs(elID string) []string {
	byID := cv.cachedElementsPtrByID()
	el := byID[elID]
	if el == nil || el.GroupID == "" {
		return []string{elID}
	}
	gid := el.GroupID
	out := make([]string, 0, 4)
	for i := range cv.scene.Elements {
		if cv.scene.Elements[i].GroupID == gid {
			out = append(out, cv.scene.Elements[i].ID)
		}
	}
	if len(out) == 0 {
		return []string{elID}
	}
	return out
}

func (cv *Canvas) allGroupMembersSelected(groupID string) bool {
	if groupID == "" {
		return true
	}
	for i := range cv.scene.Elements {
		if cv.scene.Elements[i].GroupID == groupID && !cv.selected[cv.scene.Elements[i].ID] {
			return false
		}
	}
	return true
}

func (cv *Canvas) expandGroupSelection(elID string) map[string]bool {
	ids := cv.groupMemberIDs(elID)
	sel := make(map[string]bool, len(ids))
	for _, id := range ids {
		sel[id] = true
	}
	return sel
}

func estimatePastedTextDimensions(text string, fontSize float64) (float64, float64) {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(normalized, "\n")
	maxLineW := 0.0
	for _, line := range rawLines {
		if w := MeasureApproxTextWidth(line, fontSize); w > maxLineW {
			maxLineW = w
		}
	}
	width := clampFloat(math.Ceil(maxLineW)+24, 160, 560)
	wrapped := wrapTextLines(normalized, math.Max(60, width-8), fontSize)
	lineCount := len(wrapped)
	if lineCount < len(rawLines) {
		lineCount = len(rawLines)
	}
	if lineCount < 1 {
		lineCount = 1
	}
	height := clampFloat(math.Ceil(float64(lineCount)*fontSize*1.4)+16, 42, 640)
	return width, height
}

func (cv *Canvas) pastePlainText(text string, worldTarget *Point) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	w, h := estimatePastedTextDimensions(trimmed, 16)
	pos := Point{X: 120, Y: 120}
	if worldTarget != nil {
		pos = *worldTarget
	} else if cv.canvasW > 0 && cv.canvasH > 0 {
		center := ScreenToWorld(Point{X: float64(cv.canvasW) / 2, Y: float64(cv.canvasH) / 2}, cv.scene.Viewport)
		pos = Point{X: center.X - w/2, Y: center.Y - h/2}
	}
	cv.pushHistory()
	el := Element{
		ID:          NewElementID("text"),
		Type:        ElementText,
		X:           SnapToGrid(pos.X, cv.gridSnap),
		Y:           SnapToGrid(pos.Y, cv.gridSnap),
		Width:       w,
		Height:      h,
		StrokeColor: cv.defaultStroke,
		FillColor:   "transparent",
		StrokeWidth: cv.defaultStrokeWidth,
		StrokeStyle: StrokeSolid,
		Opacity:     cv.defaultOpacity,
		Text:        trimmed,
		geomVersion: nextElementGeomVersion(),
	}
	cv.scene.Elements = append(cv.scene.Elements, el)
	cv.selected = map[string]bool{el.ID: true}
	cv.markDirty()
}

func (cv *Canvas) deleteSelected() {
	if len(cv.selected) == 0 {
		return
	}
	toDelete := make(map[string]bool, len(cv.selected))
	for _, el := range cv.scene.Elements {
		if cv.selected[el.ID] && !el.Locked {
			toDelete[el.ID] = true
		}
	}
	if len(toDelete) == 0 {
		return
	}
	cv.pushHistory()
	kept := make([]Element, 0, len(cv.scene.Elements))
	for _, el := range cv.scene.Elements {
		if toDelete[el.ID] {
			continue
		}
		if el.StartBinding != nil && toDelete[el.StartBinding.ElementID] {
			el.StartBinding = nil
		}
		if el.EndBinding != nil && toDelete[el.EndBinding.ElementID] {
			el.EndBinding = nil
		}
		kept = append(kept, el)
	}
	cv.scene.Elements = kept
	for id := range toDelete {
		delete(cv.selected, id)
	}
	if toDelete[cv.editingCardTitleElID] {
		cv.clearNoteCardTitleEdit()
	}
	cv.markDirty()
	if cv.pres.active && len(cv.OrderedFrames()) == 0 {
		cv.ExitPresentation()
	}
	msg := "Deleted item"
	if len(toDelete) > 1 {
		msg = fmt.Sprintf("Deleted %d items", len(toDelete))
	}
	cv.notifyToastUndo(msg, "Undo", func() {
		cv.Undo()
		cv.invalidate()
	})
}

func (cv *Canvas) selectAll() {
	next := make(map[string]bool, len(cv.scene.Elements))
	for _, el := range cv.scene.Elements {
		next[el.ID] = true
	}
	cv.selected = next
}

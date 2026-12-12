package whiteboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

const (
	noteCardHeaderHeight     = 38.0
	noteCardRadius           = 12.0
	noteEditorSaveDebounceMs = 600
	maxFolderDropCards       = 12
	noteCardZoomSettleWindow = 160 * time.Millisecond
	noteCardZoomWidthStep    = 64.0
)

func quantizeExpandedCardWidth(w float32) float32 {
	return max(140, float32(math.Round(float64(w)/noteCardZoomWidthStep)*noteCardZoomWidthStep))
}

func (cv *Canvas) expandedNoteCardBodyWidth(elID string, outerW float32, zoomActive bool) (float32, bool) {
	if cv.expandedBodyHeld == nil {
		cv.expandedBodyHeld = make(map[string]float32, 4)
	}
	if !zoomActive {
		cv.expandedBodyHeld[elID] = outerW
		return outerW, false
	}
	held, ok := cv.expandedBodyHeld[elID]
	if !ok || held <= 0 {
		held = quantizeExpandedCardWidth(outerW)
		cv.expandedBodyHeld[elID] = held
	}
	return held, true
}

// expandedNoteCache caches lazily fetched ProseMirror JSON content for expanded note cards.
type expandedNoteCache struct {
	noteID      string
	title       string
	contentJSON json.RawMessage
	version     uint64
	loading     bool
	loaded      bool
	errMsg      string
	saveTimer   *time.Timer
	pendingJSON json.RawMessage
	dirty       bool
}

// compactNoteCardOpenRect returns the world-coordinate hit rect for the single subtle
// open-note icon in a compact noteCard header. Expand/Collapse, Duplicate, Lock, and Remove
// live in the floating Selection MiniBar to eliminate duplicated chrome.
func compactNoteCardOpenRect(el Element) RectBounds {
	const btnW, btnH, padRight, padTop = 22.0, 22.0, 10.0, 9.0
	return RectBounds{
		X:      el.X + el.Width - padRight - btnW,
		Y:      el.Y + padTop,
		Width:  btnW,
		Height: btnH,
	}
}

func pointInBounds(pt Point, b RectBounds) bool {
	return pt.X >= b.X && pt.X <= b.X+b.Width && pt.Y >= b.Y && pt.Y <= b.Y+b.Height
}

// drawCompactNoteCardGPU renders a Mote note card surface (design.ColorCard, Radius 12,
// design.ShadowFrame, crisp Lucide file-text header icon, and action pills) onto the GPU Painter.
func drawCompactNoteCardGPU(
	p *ui.Painter,
	el Element,
	pal BoardPalette,
	notesByID map[string]noteops.NoteSummary,
	selected bool,
) {
	title := strings.TrimSpace(el.Title)
	folderPath := strings.TrimSpace(el.FolderPath)
	excerpt := strings.TrimSpace(el.Excerpt)
	var tags []string
	if notesByID != nil {
		if live, ok := notesByID[el.NoteID]; ok {
			if strings.TrimSpace(live.Title) != "" {
				title = strings.TrimSpace(live.Title)
			}
			if strings.TrimSpace(live.FolderPath) != "" {
				folderPath = strings.TrimSpace(live.FolderPath)
			}
			if strings.TrimSpace(live.Excerpt) != "" {
				excerpt = strings.TrimSpace(live.Excerpt)
			}
			tags = live.Tags
		}
	}
	if title == "" {
		title = "Untitled"
	}

	op := clampFloat(el.Opacity, 0.05, 1)
	rect := ui.Rect{X: float32(el.X), Y: float32(el.Y), W: float32(el.Width), H: float32(el.Height)}
	rad := float32(noteCardRadius)

	// Mote ShadowFrame ladder (0.5pt ring + soft 1-2pt drop)
	theme.WithDark(pal.Dark, func() {
		for _, sh := range design.ShadowFrame() {
			p.Shadow(rect, rad, sh.X, sh.Y, sh.Blur, sh.Spread, ApplyOpacity(sh.Color, op))
		}
	})

	// Clean ColorCard surface + crisp border (or Primary ring when selected)
	p.Fill(rect, ApplyOpacity(pal.CardBg, op), rad)
	borderCol := pal.Border
	borderW := float32(1)
	if selected {
		borderCol = pal.Primary
		borderW = 1.5
	}
	p.Stroke(rect, ApplyOpacity(borderCol, op), rad, borderW)

	// Crisp Lucide file-text icon + title (measured via real Painter text shaper)
	iconCol := pal.TextMuted
	if selected {
		iconCol = pal.Primary
	}
	p.Icon(assets.MustIcon("file-text"), ui.Rect{X: rect.X + 12, Y: rect.Y + 12, W: 15, H: 15}, ApplyOpacity(iconCol, op))

	titleMaxW := float32(math.Max(40, el.Width-70))
	titleText, _ := fitTextToPainterWidth(p, title, titleMaxW, 13.5)
	p.Text(rect.X+33, rect.Y+12, titleText, 13.5, ApplyOpacity(pal.Text, op))

	// Calm header open-note affordance (Expand/Collapse & Remove live in Selection MiniBar)
	openR := compactNoteCardOpenRect(el)
	openIconAlpha := 0.55
	if selected {
		openIconAlpha = 0.9
	}
	p.Icon(
		assets.MustIcon("external-link"),
		ui.Rect{X: float32(openR.X) + 4.5, Y: float32(openR.Y) + 4.5, W: 13, H: 13},
		ApplyOpacity(pal.TextMuted, op*openIconAlpha),
	)

	// Hairline divider under header
	p.Line(rect.X+12, rect.Y+39, rect.X+rect.W-12, rect.Y+39, 0.75, ApplyOpacity(pal.Border, op))

	// Metadata micro-badges (folder path + up to 2 tags) sized via exact Painter.MeasureText
	const (
		badgeFontSize = float32(10.5)
		badgeHeight   = float32(18)
		badgePadX     = float32(6)
		badgeGap      = float32(6)
	)
	curY := rect.Y + 46
	curX := rect.X + 12
	maxRight := rect.X + rect.W - 12
	hasMeta := false

	cleanTags := make([]string, 0, 2)
	for i := 0; i < len(tags) && len(cleanTags) < 2; i++ {
		if t := strings.TrimSpace(tags[i]); t != "" {
			cleanTags = append(cleanTags, t)
		}
	}

	if folderPath != "" {
		availW := maxRight - curX
		maxBadgeW := availW
		if len(cleanTags) > 0 && availW > 130 {
			maxBadgeW = min(availW, max(96, availW*0.58))
		}
		maxTextW := maxBadgeW - badgePadX*2
		if maxTextW >= 16 {
			badgeLabel, textW := fitTextToPainterWidth(p, folderPath, maxTextW, badgeFontSize)
			bw := min(maxBadgeW, textW+badgePadX*2)
			if bw >= 20 {
				badgeRect := ui.Rect{X: curX, Y: curY, W: bw, H: badgeHeight}
				p.Fill(badgeRect, ApplyOpacity(pal.CardSubtle, op), 5)
				p.Clip(badgeRect, 5, func() {
					p.Text(curX+badgePadX, curY+2.5, badgeLabel, badgeFontSize, ApplyOpacity(pal.TextSubtle, op))
				})
				curX += bw + badgeGap
				hasMeta = true
			}
		}
	}
	for i, t := range cleanTags {
		remW := maxRight - curX
		if remW < 34 {
			break
		}
		chipRaw := "#" + t
		chipLabel, textW := fitTextToPainterWidth(p, chipRaw, remW-badgePadX*2, badgeFontSize)
		if i > 0 && chipLabel != chipRaw && remW < 56 {
			break
		}
		cw := min(remW, textW+badgePadX*2)
		if curX+cw > maxRight+0.5 {
			break
		}
		chipRect := ui.Rect{X: curX, Y: curY, W: cw, H: badgeHeight}
		tagBg, tagFg, _ := design.TagColors(t, "")
		p.Fill(chipRect, ApplyOpacity(tagBg, op), 5)
		p.Clip(chipRect, 5, func() {
			p.Text(curX+badgePadX, curY+2.5, chipLabel, badgeFontSize, ApplyOpacity(tagFg, op))
		})
		curX += cw + badgeGap
		hasMeta = true
	}
	if hasMeta {
		curY += 24
	}

	// Excerpt lines clipped to card interior
	if excerpt != "" {
		availH := float64(rect.Y + rect.H - curY - 12)
		availW := math.Max(40, el.Width-24)
		if availH >= 14 {
			lines := cachedWrapTextLines(excerpt, availW, 12)
			maxLines := max(1, int(math.Floor(availH/17.5)))
			truncated := len(lines) > maxLines
			count := len(lines)
			if truncated {
				count = maxLines
			}
			for i := 0; i < count; i++ {
				ln := lines[i]
				if truncated && i == count-1 {
					ln = appendSingleEllipsis(ln)
				}
				p.Text(rect.X+12, curY+float32(i)*17.5, ln, 12, ApplyOpacity(pal.TextMuted, op))
			}
		}
	} else {
		p.Text(rect.X+12, curY+2, "Empty note · Double-click to edit", 11.5, ApplyOpacity(pal.TextSubtle, op))
	}
}

// toggleNoteCardDisplayMode switches a noteCard between compact (280×160) and expanded (420×360+) modes.
func (cv *Canvas) toggleNoteCardDisplayMode(elID string) {
	idx := cv.findElementIndex(elID)
	if idx < 0 {
		return
	}
	el := cv.scene.Elements[idx]
	if el.Type != ElementNoteCard || el.Locked {
		return
	}
	cv.noteCardMenuID = ""
	cv.pushHistory()
	if el.DisplayMode == NoteCardExpanded {
		el.DisplayMode = NoteCardCompact
		el.Width = NoteCardCompactWidth
		el.Height = NoteCardCompactHeight
	} else {
		el.DisplayMode = NoteCardExpanded
		if el.Width < NoteCardExpandedMinWidth {
			el.Width = NoteCardExpandedDefaultWidth
		}
		if el.Height < NoteCardExpandedMinHeight {
			el.Height = NoteCardExpandedDefaultHeight
		}
		cv.ensureNoteJSONLoaded(el.NoteID)
	}
	el.bumpGeomVersion()
	cv.scene.Elements[idx] = el
	SyncBoundConnectorsWithIndex(cv.scene.Elements, cv.cachedElementsPtrByID(), cv.cachedBoundConnectors(), map[string]bool{el.ID: true})
	cv.markDirty()
}

// detachNoteCard removes a specific attached noteCard from the whiteboard with undo history
// and cleanly detaches any connector bindings pointing to it.
func (cv *Canvas) detachNoteCard(elID string) {
	idx := cv.findElementIndex(elID)
	if idx < 0 {
		return
	}
	el := cv.scene.Elements[idx]
	if el.Type != ElementNoteCard || el.Locked {
		return
	}
	cv.noteCardMenuID = ""
	cv.pushHistory()
	kept := make([]Element, 0, len(cv.scene.Elements)-1)
	for _, item := range cv.scene.Elements {
		if item.ID == elID {
			continue
		}
		if item.StartBinding != nil && item.StartBinding.ElementID == elID {
			item.StartBinding = nil
		}
		if item.EndBinding != nil && item.EndBinding.ElementID == elID {
			item.EndBinding = nil
		}
		kept = append(kept, item)
	}
	cv.scene.Elements = kept
	delete(cv.selected, elID)
	cv.markDirty()
	cv.notifyToastUndo("Removed note from canvas", "Undo", func() {
		cv.Undo()
		cv.invalidate()
	})
}

// ensureNoteJSONLoaded lazily invokes deps.FetchNoteJSON(noteID) on a background goroutine
// when a noteCard enters expanded mode.
func (cv *Canvas) ensureNoteJSONLoaded(noteID string) {
	id := strings.TrimSpace(noteID)
	if id == "" || cv.deps.FetchNoteJSON == nil {
		return
	}
	cv.mu.Lock()
	if cv.expandedNotes == nil {
		cv.expandedNotes = make(map[string]*expandedNoteCache)
	}
	entry, ok := cv.expandedNotes[id]
	if ok && (entry.loaded || entry.loading) {
		cv.mu.Unlock()
		return
	}
	if !ok {
		entry = &expandedNoteCache{noteID: id}
		cv.expandedNotes[id] = entry
	}
	entry.loading = true
	entry.errMsg = ""
	fetchFn := cv.deps.FetchNoteJSON
	invalidateFn := cv.deps.Invalidate
	cv.mu.Unlock()

	go func() {
		title, contentJSON, err := fetchFn(id)
		cv.mu.Lock()
		if cur, exists := cv.expandedNotes[id]; exists {
			cur.loading = false
			if err != nil {
				cur.errMsg = err.Error()
			} else {
				cur.loaded = true
				cur.title = title
				cur.contentJSON = append(json.RawMessage(nil), contentJSON...)
				cur.version++
			}
		}
		cv.mu.Unlock()
		if invalidateFn != nil {
			invalidateFn()
		}
	}()
}

// scheduleNoteJSONSave debounces embedded note editor edits by 600ms before calling deps.SaveNoteJSON.
func (cv *Canvas) scheduleNoteJSONSave(noteID string, change contracts.EditorChange) {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return
	}
	if strings.TrimSpace(change.Excerpt) != "" {
		excerptChanged := false
		for i := range cv.scene.Elements {
			if cv.scene.Elements[i].Type == ElementNoteCard && cv.scene.Elements[i].NoteID == id {
				cv.scene.Elements[i].Excerpt = change.Excerpt
				excerptChanged = true
			}
		}
		if excerptChanged {
			cv.bumpSceneVersion()
		}
	}

	if cv.deps.SaveNoteJSON == nil {
		return
	}
	rawCopy := append(json.RawMessage(nil), change.ContentJSON...)

	cv.mu.Lock()
	if cv.expandedNotes == nil {
		cv.expandedNotes = make(map[string]*expandedNoteCache)
	}
	entry, ok := cv.expandedNotes[id]
	if !ok {
		entry = &expandedNoteCache{noteID: id, loaded: true}
		cv.expandedNotes[id] = entry
	}
	entry.contentJSON = rawCopy
	entry.pendingJSON = rawCopy
	entry.dirty = true
	if entry.saveTimer != nil {
		entry.saveTimer.Stop()
	}
	saveFn := cv.deps.SaveNoteJSON
	entry.saveTimer = time.AfterFunc(noteEditorSaveDebounceMs*time.Millisecond, func() {
		cv.mu.Lock()
		e, exists := cv.expandedNotes[id]
		if !exists || !e.dirty {
			cv.mu.Unlock()
			return
		}
		payload := append(json.RawMessage(nil), e.pendingJSON...)
		e.saveTimer = nil
		cv.mu.Unlock()

		if err := saveFn(id, payload); err != nil {
			cv.reportError("Failed to save note", err)
			return
		}
		cv.mu.Lock()
		if cur, ok := cv.expandedNotes[id]; ok && bytes.Equal(cur.pendingJSON, payload) {
			cur.dirty = false
		}
		cv.mu.Unlock()
	})
	cv.mu.Unlock()
}

// hasDirtyExpandedNotes reports whether any expanded note card has unpersisted edits.
func (cv *Canvas) hasDirtyExpandedNotes() bool {
	cv.mu.Lock()
	defer cv.mu.Unlock()
	for _, entry := range cv.expandedNotes {
		if entry != nil && entry.dirty {
			return true
		}
	}
	return false
}

// flushExpandedNotes synchronously flushes any pending debounced edits from expanded note cards,
// aggregating and returning any persistence failures so FlushSave can report them without false success.
func (cv *Canvas) flushExpandedNotes() error {
	if cv.deps.SaveNoteJSON == nil {
		return nil
	}
	type job struct {
		id   string
		data json.RawMessage
	}
	var jobs []job
	cv.mu.Lock()
	for id, entry := range cv.expandedNotes {
		if entry.saveTimer != nil {
			entry.saveTimer.Stop()
			entry.saveTimer = nil
		}
		if entry.dirty && len(entry.pendingJSON) > 0 {
			jobs = append(jobs, job{id: id, data: append(json.RawMessage(nil), entry.pendingJSON...)})
		}
	}
	saveFn := cv.deps.SaveNoteJSON
	cv.mu.Unlock()

	var errs []error
	for _, j := range jobs {
		if err := saveFn(j.id, j.data); err != nil {
			errs = append(errs, err)
			continue
		}
		cv.mu.Lock()
		if cur, ok := cv.expandedNotes[j.id]; ok && bytes.Equal(cur.pendingJSON, j.data) {
			cur.dirty = false
		}
		cv.mu.Unlock()
	}
	return errors.Join(errs...)
}

// renderExpandedNoteCards renders interactive Mote native overlays for every expanded noteCard
// currently visible in the viewport using design.ColorCard, Radius(12), design.ShadowFrame,
// Lucide file-text header icon, design.GhostButton(Xs) actions, and design.Popover.Menu.
//
// Pointer behavior:
//   - When activeTool == ToolSelect && !spaceHeld: header drags the card (with live bound arrow sync),
//     and the body exclusively owns scrolling & rich-text editing (suppressing single-key canvas shortcuts).
//   - When activeTool != ToolSelect || spaceHeld (pen/arrow/shapes/hand/eraser): the card sets IgnoreInput(true)
//     so pointer gestures pass seamlessly through to the canvas surface underneath!
func (cv *Canvas) renderExpandedNoteCards(c *ui.Context, notesByID map[string]noteops.NoteSummary, readOnly bool) {
	now := cv.now()
	zoomActive := cv.noteZoomGestureActive(now)
	if !cv.sceneHasNoteCards {
		if cv.editingCardTitleElID != "" {
			cv.pruneCardTitleEdit(readOnly)
		}
		if !zoomActive && len(cv.expandedBodyHeld) > 0 {
			clear(cv.expandedBodyHeld)
		}
		return
	}
	vp := cv.displayVP
	if vp.Zoom <= 0 {
		vp = cv.scene.Viewport
	}
	passThroughToCanvas := cv.tool != ToolSelect || cv.spaceHeld || cv.isDraggingOrDrawing()
	if cv.cardDrag != nil {
		passThroughToCanvas = false
	}
	cv.pruneCardTitleEdit(readOnly)
	needsSettleRedraw := false
	visibleExpanded := 0

	for i := range cv.scene.Elements {
		el := cv.scene.Elements[i]
		if el.Type != ElementNoteCard || el.DisplayMode != NoteCardExpanded {
			continue
		}

		topLeft := WorldToScreen(Point{X: el.X, Y: el.Y}, vp)
		screenW := float32(el.Width * vp.Zoom)
		screenH := float32(el.Height * vp.Zoom)

		if cv.canvasW > 0 && cv.canvasH > 0 {
			if topLeft.X+float64(screenW) < -40 || topLeft.Y+float64(screenH) < -40 ||
				topLeft.X > float64(cv.canvasW)+40 || topLeft.Y > float64(cv.canvasH)+40 {
				continue
			}
		}
		visibleExpanded++

		cv.ensureNoteJSONLoaded(el.NoteID)

		elID := el.ID
		noteID := el.NoteID
		locked := el.Locked
		rawTitle := strings.TrimSpace(el.Title)
		folderPath := strings.TrimSpace(el.FolderPath)
		if notesByID != nil {
			if live, ok := notesByID[noteID]; ok {
				rawTitle = strings.TrimSpace(live.Title)
				if strings.TrimSpace(live.FolderPath) != "" {
					folderPath = strings.TrimSpace(live.FolderPath)
				}
			}
		}
		title := rawTitle
		if title == "" {
			title = "Untitled"
		}

		isSelected := cv.selected[elID]
		outerW := max(140, screenW)
		bodyW, holdBodyWidth := cv.expandedNoteCardBodyWidth(elID, outerW, zoomActive)
		if holdBodyWidth && math.Abs(float64(bodyW-outerW)) > 0.5 {
			needsSettleRedraw = true
		}

		card := ui.Column(c).Key("expanded-notecard-" + elID).
			Absolute().
			Left(float32(topLeft.X)).
			Top(float32(topLeft.Y)).
			Width(outerW).
			Height(max(110, screenH)).
			Background(design.ColorCard()).
			Radius(float32(noteCardRadius)).
			Clip().
			ZIndex(10)

		design.ApplyShadows(card, design.ShadowFrame())
		if isSelected {
			accent := design.ColorBrandAccent()
			card.Border(1, accent)
			ring := [1]design.ShadowSpec{design.ShadowRing(accent, 0.75)}
			design.ApplyShadows(card, ring[:])
		} else {
			card.Border(1, design.ColorBorder())
		}

		if passThroughToCanvas {
			card.IgnoreInput(true)
		}
		cardHovered := card.Hovered()
		cardRect := card.Bounds()

		card.Children(func() {
			design.InRaised(func() {
				// --- Draggable Mote Header Bar (title + subtle hover open-note icon;
				// Expand/Collapse, Duplicate, Lock, and Remove live in the unclipped Selection MiniBar) ---
				header := ui.Row(c).Key("nc-hdr-"+elID).
					FillWidth().
					Height(float32(noteCardHeaderHeight)).
					Padding(0, 8, 0, 12).
					Gap(6).
					AlignItems(ui.Center).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder())

				header.Children(func() {
					iconCol := design.ColorMutedForeground()
					if isSelected {
						iconCol = design.ColorBrandAccent()
					}
					iconDrag := ui.Row(c).Key("nc-drag-icon-" + elID).
						FillHeight().
						AlignItems(ui.Center).
						Shrink(0)
					if locked {
						iconDrag.Cursor(ui.CursorDefault)
					} else {
						iconDrag.Cursor(ui.CursorGrab)
					}
					if !passThroughToCanvas {
						var iconOffset Point
						if ir := iconDrag.Bounds(); ir.W > 0 && cardRect.W > 0 {
							iconOffset = Point{X: float64(ir.X - cardRect.X), Y: float64(ir.Y - cardRect.Y)}
						}
						iconDrag.HandleInput(func(ev ui.InputEvent) bool {
							return cv.handleExpandedCardHeaderInput(elID, ev, iconOffset, readOnly)
						})
					}
					iconDrag.Children(func() {
						design.Icon(c, "file-text", 15, iconCol)
					})

					if cv.editingCardTitleElID == elID && !readOnly && !locked && !passThroughToCanvas {
						wantFocus := cv.cardTitleFocus
						cv.cardTitleFocus = false
						inp := ui.TextInputBase(c.Key("nc-title-inp-"+elID), &cv.cardTitleDraft).
							Label("Note card title").
							Grow(1).
							MinWidth(40).
							Height(22).
							Padding(0, 4).
							Radius(4).
							Font(theme.UIFamily()).
							FontSize(13).
							FontWeight(600).
							TextColor(design.ColorForeground()).
							Placeholder("Untitled").
							PlaceholderColor(design.ColorPlaceholder()).
							CaretColor(theme.Caret()).
							SelectionColor(theme.Selection()).
							FocusRing(false).
							Transition(design.WithMotion(c, design.TransitionColors()))
						design.ApplyFieldSurface(inp, inp.Hovered(), inp.Focused(), false)
						inp.Bind(&cv.cardTitleHandle)
						if wantFocus {
							design.FocusSelectAll(c, &cv.cardTitleHandle, inp)
						}
						if inp.Shortcut(0, ui.KeyEscape) {
							cv.cancelNoteCardTitleEdit()
						} else if inp.Submitted() || (!wantFocus && inp.FocusLeft()) {
							cv.commitNoteCardTitleEdit(elID, noteID)
						}
					} else if !readOnly && !locked && !passThroughToCanvas && cv.deps.RenameNote != nil {
						titleBtn := ui.ButtonBase(c.Key("nc-title-btn-"+elID)).
							Label("Rename note: "+title).
							Tooltip("Click to rename note").
							Shrink(1).
							MinWidth(0).
							Height(22).
							Padding(0, 4).
							Radius(4).
							Border(0.75, ui.Color{}).
							Row().
							Justify(ui.Start).
							AlignItems(ui.Center).
							FocusRing(false).
							Cursor(ui.CursorText).
							Transition(design.WithMotion(c, design.TransitionColors())).
							OnClick(func() {
								cv.startNoteCardTitleEdit(elID, rawTitle)
							})
						if titleBtn.Hovered() {
							titleBtn.Background(design.ColorWashHover())
						}
						titleBtn.Children(func() {
							ui.Text(c, title).
								SingleLine().
								Shrink(1).
								MinWidth(0).
								Font(theme.UIFamily()).
								FontSize(13).
								FontWeight(600).
								TextColor(design.ColorForeground())
						})
					} else {
						ui.Text(c, title).
							SingleLine().
							Shrink(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(13).
							FontWeight(600).
							TextColor(design.ColorForeground())
					}

					dragZone := ui.Row(c).Key("nc-drag-" + elID).
						Grow(1).
						Shrink(0).
						MinWidth(12).
						FillHeight().
						Gap(6).
						Justify(ui.End).
						AlignItems(ui.Center)
					if locked {
						dragZone.Cursor(ui.CursorDefault)
					} else {
						dragZone.Cursor(ui.CursorGrab)
					}
					if !passThroughToCanvas {
						var dragOffset Point
						if dr := dragZone.Bounds(); dr.W > 0 && cardRect.W > 0 {
							dragOffset = Point{X: float64(dr.X - cardRect.X), Y: float64(dr.Y - cardRect.Y)}
						}
						dragZone.HandleInput(func(ev ui.InputEvent) bool {
							return cv.handleExpandedCardHeaderInput(elID, ev, dragOffset, readOnly)
						})
					}
					dragZone.Children(func() {
						if folderPath != "" && screenW >= 300 {
							design.OutlineBadge(truncateRunes(folderPath, 14)).MaxWidth(110).Render(c)
						}
					})

					// Reserve 24pt geometry up front for subtle hover-revealed open-note icon (0pt reflow).
					if cv.deps.OpenNote != nil && !passThroughToCanvas {
						openWrap := ui.Box(c).Key("nc-open-slot-"+elID).
							Size(24, 24).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Shrink(0)
						var openFocusedOrHovered bool
						openWrap.Children(func() {
							openBtn := design.GhostButton("nc-open-" + elID).
								Size(design.ButtonXs).
								Icon("external-link").
								Tooltip("Open note").
								OnClick(func() {
									cv.deps.OpenNote(noteID)
								}).
								Render(c).
								Label("Open note: " + title)
							openFocusedOrHovered = openBtn.Hovered() || openBtn.Focused()
						})
						openOp := float32(0)
						if cardHovered || isSelected || openFocusedOrHovered {
							openOp = 1
						}
						design.AnimateOpacity(c, openWrap, openOp)
					}
				})

				// --- Live Embedded Note Editor Body ---
				body := ui.Scroll(c).Key("nc-body-"+elID).
					Grow(1).
					Shrink(1).
					Padding(10, 12)
				if holdBodyWidth {
					body.Width(bodyW)
				} else {
					body.FillWidth()
				}
				design.ApplyScrollbar(body, 0)

				if passThroughToCanvas {
					body.IgnoreInput(true)
				}

				body.Children(func() {
					cv.mu.Lock()
					var entry *expandedNoteCache
					if cv.expandedNotes != nil {
						if e, ok := cv.expandedNotes[noteID]; ok {
							// e.contentJSON is replaced wholesale under cv.mu (never mutated in place),
							// and the embedded BlockEditor reads InitialJSON/ExternalJSON immutably.
							cp := *e
							entry = &cp
						}
					}
					cv.mu.Unlock()

					if entry == nil || entry.loading {
						ui.Text(c, "Loading note…").
							Font(theme.UIFamily()).
							FontSize(12.5).
							TextColor(design.ColorMutedForeground())
						return
					}
					if entry.errMsg != "" {
						ui.Column(c).Key("nc-load-error-"+elID).
							FillWidth().
							Padding(12, 8).
							Gap(8).
							AlignItems(ui.Start).
							Children(func() {
								ui.Text(c, "Failed to load note: "+entry.errMsg).
									Font(theme.UIFamily()).
									FontSize(12.5).
									TextColor(design.ColorDestructive())
								design.OutlineButton("nc-load-retry-" + elID).
									Size(design.ButtonXs).
									Label("Retry").
									OnClick(func() {
										cv.mu.Lock()
										if cur, ok := cv.expandedNotes[noteID]; ok && cur != nil {
											cur.loaded = false
											cur.loading = false
											cur.errMsg = ""
										}
										cv.mu.Unlock()
										cv.ensureNoteJSONLoaded(noteID)
										cv.invalidate()
									}).
									Render(c)
							})
						return
					}
					if cv.deps.RenderEmbeddedNoteEditor != nil {
						cv.deps.RenderEmbeddedNoteEditor(c, contracts.EmbeddedNoteEditorParams{
							NoteID:          noteID,
							InitialJSON:     entry.contentJSON,
							ExternalJSON:    entry.contentJSON,
							ExternalVersion: entry.version,
							ReadOnly:        readOnly || passThroughToCanvas || locked,
							OnChange: func(ch contracts.EditorChange) {
								cv.scheduleNoteJSONSave(noteID, ch)
							},
						})
					} else {
						fallback := strings.TrimSpace(el.Excerpt)
						if fallback == "" {
							fallback = "Note content ready (read-only preview)"
						}
						ui.Text(c, fallback).
							Font(theme.UIFamily()).
							FontSize(13).
							TextColor(design.ColorMutedForeground())
					}
				})
			})
		})
	}
	if needsSettleRedraw {
		rem := noteCardZoomSettleWindow - now.Sub(cv.lastZoomAt) + 2*time.Millisecond
		cv.scheduleZoomSettleRedraw(rem)
	} else if !zoomActive && visibleExpanded == 0 && len(cv.expandedBodyHeld) > 0 {
		clear(cv.expandedBodyHeld)
	}
}

type expandedCardDrag struct {
	elementID   string
	startScreen Point
	origPos     Point
	moveIDs     map[string]bool
	snapshot    Scene
	hasSnapshot bool
	moved       bool
}

func (cv *Canvas) ensureCardDragUndoSnapshot(d *expandedCardDrag) {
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

func (cv *Canvas) cancelCardDrag() {
	if cv.cardDrag == nil {
		return
	}
	if cv.cardDrag.hasSnapshot || cv.cardDrag.snapshot.Elements != nil {
		cv.scene = cv.cardDrag.snapshot
		cv.bumpSceneVersion()
	}
	cv.cardDrag = nil
}

func (cv *Canvas) clearNoteCardTitleEdit() {
	cv.editingCardTitleElID = ""
	cv.cardTitleDraft = ""
	cv.cardTitleOrig = ""
	cv.cardTitleFocus = false
}

func (cv *Canvas) pruneCardTitleEdit(readOnly bool) {
	if cv.editingCardTitleElID == "" {
		return
	}
	passThrough := (cv.tool != ToolSelect || cv.spaceHeld || cv.isDraggingOrDrawing()) && cv.cardDrag == nil
	idx := cv.findElementIndex(cv.editingCardTitleElID)
	if readOnly || passThrough || idx < 0 ||
		cv.scene.Elements[idx].Type != ElementNoteCard ||
		cv.scene.Elements[idx].DisplayMode != NoteCardExpanded ||
		cv.scene.Elements[idx].Locked {
		cv.clearNoteCardTitleEdit()
	}
}

func (cv *Canvas) startNoteCardTitleEdit(elID, rawTitle string) {
	trimmed := strings.TrimSpace(rawTitle)
	cv.editingCardTitleElID = elID
	cv.cardTitleOrig = trimmed
	cv.cardTitleDraft = trimmed
	cv.cardTitleFocus = true
	cv.selected = map[string]bool{elID: true}
	cv.invalidate()
}

func (cv *Canvas) cancelNoteCardTitleEdit() {
	cv.clearNoteCardTitleEdit()
	cv.invalidate()
}

func (cv *Canvas) commitNoteCardTitleEdit(elID, noteID string) {
	next := strings.TrimSpace(cv.cardTitleDraft)
	orig := strings.TrimSpace(cv.cardTitleOrig)
	cv.clearNoteCardTitleEdit()
	if next == "" || next == orig || noteID == "" || cv.deps.RenameNote == nil {
		return
	}
	if err := cv.deps.RenameNote(noteID, next); err != nil {
		cv.reportError("Failed to rename note", err)
		return
	}
	if idx := cv.findElementIndex(elID); idx >= 0 {
		cv.scene.Elements[idx].Title = next
		cv.markDirty()
	}
	cv.mu.Lock()
	if cv.expandedNotes != nil {
		if entry, ok := cv.expandedNotes[noteID]; ok && entry != nil {
			entry.title = next
		}
	}
	cv.mu.Unlock()
	if cv.deps.Invalidate != nil {
		cv.deps.Invalidate()
	}
}

func (cv *Canvas) handleExpandedCardHeaderInput(elID string, ev ui.InputEvent, zoneOffset Point, readOnly bool) bool {
	if cv.pres.active {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 1 {
			idx := cv.findElementIndex(elID)
			if idx >= 0 {
				el := cv.scene.Elements[idx]
				vp := cv.displayVP
				if vp.Zoom <= 0 {
					vp = cv.scene.Viewport
				}
				scr := WorldToScreen(Point{X: el.X, Y: el.Y}, vp)
				if !cv.selected[elID] || (el.GroupID != "" && !cv.allGroupMembersSelected(el.GroupID)) {
					cv.selected = cv.expandGroupSelection(elID)
				}
				cv.openContextMenu(Point{
					X: scr.X + zoneOffset.X + float64(ev.X),
					Y: scr.Y + zoneOffset.Y + float64(ev.Y),
				}, elID)
			}
			return true
		}
		if ev.Button != 0 {
			return false
		}
		cv.closeContextMenu()
		cv.noteCardMenuID = ""
		if ev.Clicks >= 2 {
			cv.selected = map[string]bool{elID: true}
			if !readOnly {
				cv.toggleNoteCardDisplayMode(elID)
			}
			return true
		}
		cv.selected = cv.expandGroupSelection(elID)
		if readOnly {
			return true
		}
		idx := cv.findElementIndex(elID)
		if idx < 0 || cv.scene.Elements[idx].Locked {
			return true
		}
		el := cv.scene.Elements[idx]
		scrOrigin := WorldToScreen(Point{X: el.X, Y: el.Y}, cv.scene.Viewport)
		cv.cardDrag = &expandedCardDrag{
			elementID:   elID,
			startScreen: Point{X: scrOrigin.X + float64(ev.X), Y: scrOrigin.Y + float64(ev.Y)},
			origPos:     Point{X: el.X, Y: el.Y},
			moveIDs:     map[string]bool{elID: true},
		}
		return true

	case ui.InputPointerMove:
		if cv.cardDrag == nil || cv.cardDrag.elementID != elID {
			return false
		}
		idx := cv.findElementIndex(elID)
		if idx < 0 {
			return true
		}
		el := &cv.scene.Elements[idx]
		curOrigin := WorldToScreen(Point{X: el.X, Y: el.Y}, cv.scene.Viewport)
		curScreen := Point{X: curOrigin.X + float64(ev.X), Y: curOrigin.Y + float64(ev.Y)}
		z := ClampZoom(cv.scene.Viewport.Zoom)
		dx := (curScreen.X - cv.cardDrag.startScreen.X) / z
		dy := (curScreen.Y - cv.cardDrag.startScreen.Y) / z
		if math.Abs(dx) > 1 || math.Abs(dy) > 1 {
			cv.cardDrag.moved = true
		}
		nextX := SnapToGrid(cv.cardDrag.origPos.X+dx, cv.gridSnap)
		nextY := SnapToGrid(cv.cardDrag.origPos.Y+dy, cv.gridSnap)
		if nextX != el.X || nextY != el.Y {
			cv.ensureCardDragUndoSnapshot(cv.cardDrag)
			el.X = nextX
			el.Y = nextY
			el.bumpGeomVersion()
			if cv.cardDrag.moveIDs == nil {
				cv.cardDrag.moveIDs = map[string]bool{elID: true}
			}
			SyncBoundConnectorsWithIndex(cv.scene.Elements, cv.cachedElementsPtrByID(), cv.cachedBoundConnectors(), cv.cardDrag.moveIDs)
			cv.bumpSceneGeometryVersion()
		}
		return true

	case ui.InputPointerUp:
		if cv.cardDrag == nil || cv.cardDrag.elementID != elID {
			return false
		}
		drag := cv.cardDrag
		cv.cardDrag = nil
		if ev.Canceled {
			if drag.hasSnapshot || drag.snapshot.Elements != nil {
				cv.scene = drag.snapshot
				cv.bumpSceneVersion()
			}
			return true
		}
		if drag.moved && (drag.hasSnapshot || drag.snapshot.Elements != nil) {
			cv.history.PushOwned(drag.snapshot)
			cv.markDirty()
		}
		return true
	}
	return false
}

// handleDropNote handles dropping a single sidebar note onto the whiteboard canvas.
func (cv *Canvas) handleDropNote(payload state.DragNotePayload, localPt Point) {
	noteID := strings.TrimSpace(payload.NoteID)
	if noteID == "" {
		return
	}
	worldPt := ScreenToWorld(localPt, cv.scene.Viewport)
	x := SnapToGrid(worldPt.X-NoteCardCompactWidth/2, cv.gridSnap)
	y := SnapToGrid(worldPt.Y-NoteCardCompactHeight/2, cv.gridSnap)

	cv.pushHistory()
	title := strings.TrimSpace(payload.Title)
	folderPath := strings.TrimSpace(payload.FolderPath)
	excerpt := strings.TrimSpace(payload.Excerpt)
	if notes := cv.cachedNotesIndex(); notes != nil {
		if live, ok := notes[noteID]; ok {
			if title == "" {
				title = strings.TrimSpace(live.Title)
			}
			if folderPath == "" {
				folderPath = strings.TrimSpace(live.FolderPath)
			}
			if excerpt == "" {
				excerpt = strings.TrimSpace(live.Excerpt)
			}
		}
	}
	if title == "" {
		title = "Untitled"
	}

	for i := range cv.scene.Elements {
		if cv.scene.Elements[i].Type == ElementNoteCard && cv.scene.Elements[i].NoteID == noteID {
			cv.scene.Elements[i].X = x
			cv.scene.Elements[i].Y = y
			cv.scene.Elements[i].Title = title
			cv.scene.Elements[i].FolderPath = folderPath
			cv.scene.Elements[i].Excerpt = excerpt
			cv.scene.Elements[i].bumpGeomVersion()
			SyncBoundConnectorsWithIndex(cv.scene.Elements, cv.cachedElementsPtrByID(), cv.cachedBoundConnectors(), map[string]bool{cv.scene.Elements[i].ID: true})
			cv.selected = map[string]bool{cv.scene.Elements[i].ID: true}
			cv.markDirty()
			return
		}
	}

	card := Element{
		ID:          NewElementID("note"),
		Type:        ElementNoteCard,
		X:           x,
		Y:           y,
		Width:       NoteCardCompactWidth,
		Height:      NoteCardCompactHeight,
		StrokeColor: "ink",
		FillColor:   "paper",
		StrokeWidth: 1,
		StrokeStyle: StrokeSolid,
		Opacity:     1,
		NoteID:      noteID,
		Title:       title,
		FolderPath:  folderPath,
		Excerpt:     excerpt,
		DisplayMode: NoteCardCompact,
		geomVersion: nextElementGeomVersion(),
	}
	cv.scene.Elements = append(cv.scene.Elements, card)
	cv.selected = map[string]bool{card.ID: true}
	cv.markDirty()
}

// handleDropFolder handles dropping an entire folder onto the whiteboard canvas:
// creates a named frame at the drop position and lays out up to 12 active notes in a 2-column grid.
func (cv *Canvas) handleDropFolder(payload state.DragFolderPayload, localPt Point) {
	folderID := strings.TrimSpace(payload.FolderID)
	if folderID == "" {
		return
	}
	var allNotes []noteops.NoteSummary
	if cv.deps.ListNotes != nil {
		allNotes = cv.deps.ListNotes()
	}
	var folderPath string
	if cv.deps.ListFolders != nil {
		for _, f := range cv.deps.ListFolders() {
			if f.ID == folderID {
				folderPath = strings.TrimSpace(f.Path)
				if strings.TrimSpace(payload.Name) == "" {
					payload.Name = f.Name
				}
				break
			}
		}
	}

	matched := make([]noteops.NoteSummary, 0, maxFolderDropCards)
	for _, n := range allNotes {
		if n.DeletedAt != nil {
			continue
		}
		inFolder := n.FolderID != nil && *n.FolderID == folderID
		if !inFolder && folderPath != "" && strings.HasPrefix(strings.TrimSpace(n.FolderPath), folderPath+"/") {
			inFolder = true
		}
		if inFolder {
			matched = append(matched, n)
			if len(matched) >= maxFolderDropCards {
				break
			}
		}
	}

	worldPt := ScreenToWorld(localPt, cv.scene.Viewport)
	const (
		cols   = 2
		padX   = 24.0
		padTop = 24.0
		padBot = 24.0
		gapX   = 20.0
		gapY   = 20.0
	)
	numCards := len(matched)
	usedCols := min(cols, max(1, numCards))
	rows := max(1, (numCards+cols-1)/cols)
	frameW := padX*2 + float64(usedCols)*NoteCardCompactWidth + float64(usedCols-1)*gapX
	frameH := padTop + padBot + float64(rows)*NoteCardCompactHeight + float64(rows-1)*gapY
	if numCards == 0 {
		frameW = 340
		frameH = 220
	}

	fx := SnapToGrid(worldPt.X-frameW/2, cv.gridSnap)
	fy := SnapToGrid(worldPt.Y-frameH/2, cv.gridSnap)

	title := strings.TrimSpace(payload.Name)
	if title == "" {
		title = "Folder frame"
	}

	cv.pushHistory()
	frame := Element{
		ID:          NewElementID("frame"),
		Type:        ElementFrame,
		X:           fx,
		Y:           fy,
		Width:       frameW,
		Height:      frameH,
		StrokeColor: "ink",
		FillColor:   "transparent",
		StrokeWidth: 1.5,
		StrokeStyle: StrokeDashed,
		Opacity:     1,
		Title:       title,
		geomVersion: nextElementGeomVersion(),
	}
	cv.scene.Elements = append(cv.scene.Elements, frame)
	newSelection := map[string]bool{frame.ID: true}

	for i, n := range matched {
		col := i % cols
		row := i / cols
		cx := fx + padX + float64(col)*(NoteCardCompactWidth+gapX)
		cy := fy + padTop + float64(row)*(NoteCardCompactHeight+gapY)
		nt := strings.TrimSpace(n.Title)
		if nt == "" {
			nt = "Untitled"
		}
		card := Element{
			ID:          NewElementID("note"),
			Type:        ElementNoteCard,
			X:           cx,
			Y:           cy,
			Width:       NoteCardCompactWidth,
			Height:      NoteCardCompactHeight,
			StrokeColor: "ink",
			FillColor:   "paper",
			StrokeWidth: 1,
			StrokeStyle: StrokeSolid,
			Opacity:     1,
			NoteID:      n.ID,
			Title:       nt,
			FolderPath:  n.FolderPath,
			Excerpt:     n.Excerpt,
			DisplayMode: NoteCardCompact,
			geomVersion: nextElementGeomVersion(),
		}
		cv.scene.Elements = append(cv.scene.Elements, card)
		newSelection[card.ID] = true
	}

	cv.selected = newSelection
	cv.markDirty()
}

// attachNotesBatch attaches one or more notes in a clean non-overlapping grid.
func (cv *Canvas) attachNotesBatch(notes []noteops.NoteSummary, preferred *Point) {
	if len(notes) == 0 {
		return
	}
	cv.pushHistory()
	newSel := make(map[string]bool, len(notes))

	const gap = 24.0
	anchor := preferred
	for i, n := range notes {
		var hint *Point
		if anchor != nil {
			col := i % 2
			row := i / 2
			pt := Point{
				X: anchor.X + float64(col)*(NoteCardCompactWidth+gap),
				Y: anchor.Y + float64(row)*(NoteCardCompactHeight+gap),
			}
			hint = &pt
		}
		pos := FindNonOverlappingPosition(cv.scene.Elements, NoteCardCompactWidth, NoteCardCompactHeight, hint)
		title := strings.TrimSpace(n.Title)
		if title == "" {
			title = "Untitled"
		}
		card := Element{
			ID:          NewElementID("note"),
			Type:        ElementNoteCard,
			X:           pos.X,
			Y:           pos.Y,
			Width:       NoteCardCompactWidth,
			Height:      NoteCardCompactHeight,
			StrokeColor: "ink",
			FillColor:   "paper",
			StrokeWidth: 1,
			StrokeStyle: StrokeSolid,
			Opacity:     1,
			NoteID:      n.ID,
			Title:       title,
			FolderPath:  n.FolderPath,
			Excerpt:     n.Excerpt,
			DisplayMode: NoteCardCompact,
			geomVersion: nextElementGeomVersion(),
		}
		cv.scene.Elements = append(cv.scene.Elements, card)
		newSel[card.ID] = true
	}
	cv.selected = newSel
	cv.markDirty()
}

// createAndAttachNote calls deps.CreateNoteForAttach and immediately places the new note card on canvas.
func (cv *Canvas) createAndAttachNote(rawTitle string, preferred *Point) bool {
	if cv.deps.CreateNoteForAttach == nil {
		return false
	}
	title := strings.TrimSpace(rawTitle)
	if title == "" {
		title = "New note"
	}
	summary, err := cv.deps.CreateNoteForAttach(title, nil)
	if err != nil || summary == nil {
		if err == nil {
			err = fmt.Errorf("note creation returned no note")
		}
		cv.reportError("Failed to create note", err)
		return false
	}
	cv.attachNotesBatch([]noteops.NoteSummary{*summary}, preferred)
	return true
}

type fitTextCacheKey struct {
	font        string
	text        string
	widthBucket int
	fontSize10  int
}

type fitTextCacheEntry struct {
	text     string
	width    float32
	lastUsed atomic.Uint64
}

var (
	fitTextCacheMu   sync.RWMutex
	fitTextCache     = make(map[fitTextCacheKey]*fitTextCacheEntry, 128)
	fitTextCacheTick atomic.Uint64
)

// fitTextToPainterWidth measures s using the GPU text shaper and truncates cleanly
// with a single ellipsis if its real shaped width exceeds maxW.
func fitTextToPainterWidth(p *ui.Painter, s string, maxW, fontSize float32) (string, float32) {
	if s == "" || maxW <= 0 {
		return "", 0
	}
	if p == nil {
		tr := truncateByWidth(s, float64(maxW), float64(fontSize))
		return tr, float32(MeasureApproxTextWidth(tr, float64(fontSize)))
	}
	widthBucket := int(math.Floor(float64(maxW) * 2))
	fontSize10 := int(math.Round(float64(fontSize) * 10))
	cacheable := len(s) <= maxCachedTextBytes && widthBucket > 0
	var key fitTextCacheKey
	targetW := maxW
	if cacheable {
		key = fitTextCacheKey{
			font:        p.Theme().Font,
			text:        s,
			widthBucket: widthBucket,
			fontSize10:  fontSize10,
		}
		fitTextCacheMu.RLock()
		if ent, ok := fitTextCache[key]; ok {
			ent.lastUsed.Store(fitTextCacheTick.Add(1))
			fitTextCacheMu.RUnlock()
			return ent.text, ent.width
		}
		fitTextCacheMu.RUnlock()
		targetW = float32(widthBucket) / 2.0
	}

	best, bestW := computeFitTextToPainterWidth(p, s, targetW, fontSize)
	if cacheable {
		tick := fitTextCacheTick.Add(1)
		ent := &fitTextCacheEntry{text: best, width: bestW}
		ent.lastUsed.Store(tick)
		fitTextCacheMu.Lock()
		if existing, ok := fitTextCache[key]; ok {
			existing.lastUsed.Store(tick)
			fitTextCacheMu.Unlock()
			return existing.text, existing.width
		}
		evictOldestHalf(fitTextCache, maxTextCacheEntries, func(e *fitTextCacheEntry) uint64 {
			return e.lastUsed.Load()
		})
		fitTextCache[key] = ent
		fitTextCacheMu.Unlock()
	}
	return best, bestW
}

func computeFitTextToPainterWidth(p *ui.Painter, s string, maxW, fontSize float32) (string, float32) {
	w, _ := p.MeasureText(0, ui.Span{Text: s, Size: fontSize})
	if w <= maxW {
		return s, w
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	best := "…"
	bestW, _ := p.MeasureText(0, ui.Span{Text: best, Size: fontSize})
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := strings.TrimRight(string(runes[:mid]), " \t.…") + "…"
		cw, _ := p.MeasureText(0, ui.Span{Text: cand, Size: fontSize})
		if cw <= maxW {
			best = cand
			bestW = cw
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return best, bestW
}

func truncateByWidth(s string, maxW, fontSize float64) string {
	var b strings.Builder
	var w float64
	runes := []rune(s)
	for i, r := range runes {
		rw := approxRuneWidth(r, fontSize)
		if w+rw > maxW-fontSize && i < len(runes)-1 {
			return strings.TrimRight(b.String(), " \t.…") + "…"
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String()
}

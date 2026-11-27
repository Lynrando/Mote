package whiteboard

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

const (
	noteCardHeaderHeight     = 36.0
	noteEditorSaveDebounceMs = 600
	maxFolderDropCards       = 12
)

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

// compactNoteCardActionRects returns world-coordinate hit rects for the two header quick actions
// on a compact noteCard: ("展开编辑" expand button and "↗ 全屏打开" open button).
func compactNoteCardActionRects(el Element) (expandRect, openRect RectBounds) {
	const btnW, btnH, gap, padRight, padTop = 24.0, 22.0, 4.0, 10.0, 10.0
	openRect = RectBounds{
		X:      el.X + el.Width - padRight - btnW,
		Y:      el.Y + padTop,
		Width:  btnW,
		Height: btnH,
	}
	expandRect = RectBounds{
		X:      openRect.X - gap - btnW,
		Y:      el.Y + padTop,
		Width:  btnW,
		Height: btnH,
	}
	return expandRect, openRect
}

func pointInBounds(pt Point, b RectBounds) bool {
	return pt.X >= b.X && pt.X <= b.X+b.Width && pt.Y >= b.Y && pt.Y <= b.Y+b.Height
}

// drawCompactNoteCardGPU renders a Quiet.md paper note card directly onto the GPU Painter.
func drawCompactNoteCardGPU(
	p *ui.Painter,
	el Element,
	pal theme.Palette,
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
		title = "无标题"
	}

	op := clampFloat(el.Opacity, 0.05, 1)
	rect := ui.Rect{X: float32(el.X), Y: float32(el.Y), W: float32(el.Width), H: float32(el.Height)}

	// Soft Quiet elevation shadow
	shadowColor := ui.RGBA(15, 23, 42, 0.07)
	if pal.Dark {
		shadowColor = ui.RGBA(0, 0, 0, 0.34)
	}
	p.Shadow(rect, 10, 0, 3, 10, 0, ApplyOpacity(shadowColor, op))

	// Paper surface + hairline border
	cardBg := ApplyOpacity(pal.BgPaper, op)
	borderCol := pal.BorderStrong
	borderW := float32(1)
	if selected {
		borderCol = pal.Primary
		borderW = 1.5
	}
	p.Fill(rect, cardBg, 10)
	p.Stroke(rect, ApplyOpacity(borderCol, op), 10, borderW)

	// Quiet accent strip on header left
	accentBar := ui.Rect{X: rect.X + 12, Y: rect.Y + 13, W: 3, H: 16}
	p.Fill(accentBar, ApplyOpacity(pal.Primary, op), 1.5)

	// Header title (measured via real Painter text shaper so CJK titles never collide with action pills)
	titleMaxW := float32(math.Max(40, el.Width-86))
	titleText, _ := fitTextToPainterWidth(p, title, titleMaxW, 13.5)
	p.Text(rect.X+22, rect.Y+12, titleText, 13.5, ApplyOpacity(pal.Text, op))

	// Compact action pills: Expand & Open
	expandR, openR := compactNoteCardActionRects(el)
	pillBg := ApplyOpacity(pal.BgSubtle, op)
	pillBorder := ApplyOpacity(pal.Border, op)
	for idx, ar := range [2]RectBounds{expandR, openR} {
		ur := ui.Rect{X: float32(ar.X), Y: float32(ar.Y), W: float32(ar.Width), H: float32(ar.Height)}
		p.Fill(ur, pillBg, 6)
		p.Stroke(ur, pillBorder, 6, 0.75)
		ic := lucide.Maximize2()
		if idx == 1 {
			ic = lucide.ExternalLink()
		}
		p.Icon(ic, ui.Rect{X: ur.X + 5, Y: ur.Y + 4, W: 14, H: 14}, ApplyOpacity(pal.TextSecondary, op))
	}

	// Hairline divider under header
	p.Line(rect.X+12, rect.Y+38, rect.X+rect.W-12, rect.Y+38, 0.75, ApplyOpacity(pal.BorderSubtle, op))

	// Metadata micro-badges (folder path + up to 2 tags) sized via exact Painter.MeasureText
	// so full-width CJK folder paths and #tags never overflow or collide.
	const (
		badgeFontSize = float32(10.5)
		badgeHeight   = float32(18)
		badgePadX     = float32(6)
		badgeGap      = float32(6)
	)
	curY := rect.Y + 45
	curX := rect.X + 12
	maxRight := rect.X + rect.W - 12
	hasMeta := false

	// Collect non-empty tags first so folder badge reserves room when tags exist.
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
			// Reserve comfortable space for at least one #tag pill beside the folder badge.
			maxBadgeW = min(availW, max(96, availW*0.58))
		}
		maxTextW := maxBadgeW - badgePadX*2
		if maxTextW >= 16 {
			badgeLabel, textW := fitTextToPainterWidth(p, folderPath, maxTextW, badgeFontSize)
			bw := min(maxBadgeW, textW+badgePadX*2)
			if bw >= 20 {
				badgeRect := ui.Rect{X: curX, Y: curY, W: bw, H: badgeHeight}
				p.Fill(badgeRect, ApplyOpacity(pal.BgSubtle, op), 4)
				p.Clip(badgeRect, 4, func() {
					p.Text(curX+badgePadX, curY+2.5, badgeLabel, badgeFontSize, ApplyOpacity(pal.TextTertiary, op))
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
		// Only render a second tag if it fits cleanly without excessive truncation.
		if i > 0 && chipLabel != chipRaw && remW < 56 {
			break
		}
		cw := min(remW, textW+badgePadX*2)
		if curX+cw > maxRight+0.5 {
			break
		}
		chipRect := ui.Rect{X: curX, Y: curY, W: cw, H: badgeHeight}
		p.Fill(chipRect, ApplyOpacity(pal.PrimarySoft, op), 4)
		p.Clip(chipRect, 4, func() {
			p.Text(curX+badgePadX, curY+2.5, chipLabel, badgeFontSize, ApplyOpacity(pal.Primary, op))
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
			lines := wrapTextLines(excerpt, availW, 12)
			maxLines := max(1, int(math.Floor(availH/17.5)))
			if len(lines) > maxLines {
				lines = lines[:maxLines]
				lines[maxLines-1] = appendSingleEllipsis(lines[maxLines-1])
			}
			for i, ln := range lines {
				p.Text(rect.X+12, curY+float32(i)*17.5, ln, 12, ApplyOpacity(pal.TextSecondary, op))
			}
		}
	} else {
		p.Text(rect.X+12, curY+2, "空白笔记 · 点击右上角展开编辑", 11.5, ApplyOpacity(pal.TextTertiary, op))
	}
}

// toggleNoteCardDisplayMode switches a noteCard between compact (280×160) and expanded (420×360+) modes.
func (cv *Canvas) toggleNoteCardDisplayMode(elID string) {
	idx := cv.findElementIndex(elID)
	if idx < 0 {
		return
	}
	el := cv.scene.Elements[idx]
	if el.Type != ElementNoteCard {
		return
	}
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
	cv.scene.Elements[idx] = el
	SyncBoundConnectors(cv.scene.Elements, map[string]bool{el.ID: true})
	cv.markDirty()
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
	// Immediately keep card excerpt synced in scene memory.
	if strings.TrimSpace(change.Excerpt) != "" {
		for i := range cv.scene.Elements {
			if cv.scene.Elements[i].Type == ElementNoteCard && cv.scene.Elements[i].NoteID == id {
				cv.scene.Elements[i].Excerpt = change.Excerpt
			}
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
		e.dirty = false
		e.saveTimer = nil
		cv.mu.Unlock()
		_ = saveFn(id, payload)
	})
	cv.mu.Unlock()
}

// flushExpandedNotes synchronously flushes any pending debounced edits from expanded note cards.
func (cv *Canvas) flushExpandedNotes() {
	if cv.deps.SaveNoteJSON == nil {
		return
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
			entry.dirty = false
		}
	}
	saveFn := cv.deps.SaveNoteJSON
	cv.mu.Unlock()

	for _, j := range jobs {
		_ = saveFn(j.id, j.data)
	}
}

// renderExpandedNoteCards renders interactive native overlays for every expanded noteCard
// currently visible in the viewport.
//
// Pointer behavior:
//   - When activeTool == ToolSelect && !spaceHeld: header drags the card (with live bound arrow sync),
//     and the body exclusively owns scrolling & rich-text editing (suppressing single-key canvas shortcuts).
//   - When activeTool != ToolSelect || spaceHeld (pen/arrow/shapes/hand): the card body sets IgnoreInput(true)
//     so pointer gestures pass seamlessly through to the canvas surface underneath!
func (cv *Canvas) renderExpandedNoteCards(c *ui.Context, pal theme.Palette, notesByID map[string]noteops.NoteSummary, readOnly bool) {
	vp := cv.scene.Viewport
	passThroughToCanvas := cv.tool != ToolSelect || cv.spaceHeld || cv.isDraggingOrDrawing()
	if cv.cardDrag != nil {
		// Keep header drag active even while dragging.
		passThroughToCanvas = false
	}

	for i := range cv.scene.Elements {
		el := cv.scene.Elements[i]
		if el.Type != ElementNoteCard || el.DisplayMode != NoteCardExpanded {
			continue
		}

		// Ensure note content is fetched on demand.
		cv.ensureNoteJSONLoaded(el.NoteID)

		topLeft := WorldToScreen(Point{X: el.X, Y: el.Y}, vp)
		screenW := float32(el.Width * vp.Zoom)
		screenH := float32(el.Height * vp.Zoom)

		// Skip cards completely outside viewport.
		if cv.canvasW > 0 && cv.canvasH > 0 {
			if topLeft.X+float64(screenW) < -40 || topLeft.Y+float64(screenH) < -40 ||
				topLeft.X > float64(cv.canvasW)+40 || topLeft.Y > float64(cv.canvasH)+40 {
				continue
			}
		}

		elID := el.ID
		noteID := el.NoteID
		title := strings.TrimSpace(el.Title)
		folderPath := strings.TrimSpace(el.FolderPath)
		if notesByID != nil {
			if live, ok := notesByID[noteID]; ok {
				if strings.TrimSpace(live.Title) != "" {
					title = strings.TrimSpace(live.Title)
				}
				if strings.TrimSpace(live.FolderPath) != "" {
					folderPath = strings.TrimSpace(live.FolderPath)
				}
			}
		}
		if title == "" {
			title = "无标题"
		}

		isSelected := cv.selected[elID]
		borderCol := pal.BorderStrong
		borderW := float32(1)
		if isSelected {
			borderCol = pal.Primary
			borderW = 1.5
		}

		card := ui.Column(c).Key("expanded-notecard-"+elID).
			Absolute().
			Left(float32(topLeft.X)).
			Top(float32(topLeft.Y)).
			Width(max(120, screenW)).
			Height(max(96, screenH)).
			Background(pal.BgPaper).
			Border(borderW, borderCol).
			Radius(10).
			Clip().
			ZIndex(10)

		if pal.Dark {
			card.Shadow(0, 4, 16, 0, ui.RGBA(0, 0, 0, 0.36))
		} else {
			card.Shadow(0, 4, 16, 0, ui.RGBA(15, 23, 42, 0.09))
		}

		if passThroughToCanvas {
			// Drawing / arrow / pen / pan mode: let pointers pass straight through to the GPU canvas!
			card.IgnoreInput(true)
		}

		card.Children(func() {
			// --- Draggable Header Bar (drag handle is sibling of action buttons so clicks never get swallowed) ---
			header := ui.Row(c).Key("nc-hdr-"+elID).
				FillWidth().
				Height(float32(noteCardHeaderHeight)).
				PaddingX(10).
				Gap(6).
				AlignItems(ui.Center).
				Background(pal.BgSubtle).
				BorderWidth(0, 0, 0.75, 0).
				BorderColor(pal.BorderSubtle)

			header.Children(func() {
				dragZone := ui.Row(c).Key("nc-drag-" + elID).
					Grow(1).
					Shrink(1).
					FillHeight().
					Gap(6).
					AlignItems(ui.Center).
					Cursor(ui.CursorGrab)

				if !passThroughToCanvas {
					dragZone.HandleInput(func(ev ui.InputEvent) bool {
						return cv.handleExpandedCardHeaderInput(elID, ev, readOnly)
					})
				}

				dragZone.Children(func() {
					// Accent indicator + title
					ui.Box(c).Size(3, 16).Radius(1.5).Background(pal.Primary)
					ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine().Grow(1).Shrink(1)
					if folderPath != "" && screenW >= 280 {
						display.Tag(c, truncateRunes(folderPath, 14), display.TagProps{
							Variant: display.TagFilled,
							Size:    lobetheme.Small,
						})
					}
				})

				if !passThroughToCanvas {
					ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
						if action.ActionIcon(c.Key("nc-collapse-"+elID), lucide.Minimize2(), action.ActionIconProps{
							Size:  lobetheme.Small,
							Title: "收起为摘要卡",
						}).Clicked() {
							cv.toggleNoteCardDisplayMode(elID)
						}
						if cv.deps.OpenNote != nil {
							if action.ActionIcon(c.Key("nc-open-"+elID), lucide.ExternalLink(), action.ActionIconProps{
								Size:  lobetheme.Small,
								Title: "全屏打开笔记",
							}).Clicked() {
								cv.deps.OpenNote(noteID)
							}
						}
					})
				}
			})

			// --- Live Embedded Note Editor Body ---
			body := ui.Scroll(c).Key("nc-body-"+elID).
				FillWidth().
				Grow(1).
				Shrink(1).
				Padding(10, 12)

			if passThroughToCanvas {
				body.IgnoreInput(true)
			}

			body.Children(func() {
				cv.mu.Lock()
				var entry *expandedNoteCache
				if cv.expandedNotes != nil {
					if e, ok := cv.expandedNotes[noteID]; ok {
						cp := *e
						cp.contentJSON = append(json.RawMessage(nil), e.contentJSON...)
						entry = &cp
					}
				}
				cv.mu.Unlock()

				if entry == nil || entry.loading {
					ui.Text(c, "正在加载笔记内容…").FontSize(12.5).TextColor(pal.TextTertiary)
					return
				}
				if entry.errMsg != "" {
					ui.Text(c, "加载失败："+entry.errMsg).FontSize(12.5).TextColor(pal.Danger)
					return
				}
				if cv.deps.RenderEmbeddedNoteEditor != nil {
					cv.deps.RenderEmbeddedNoteEditor(c, contracts.EmbeddedNoteEditorParams{
						NoteID:          noteID,
						InitialJSON:     entry.contentJSON,
						ExternalJSON:    entry.contentJSON,
						ExternalVersion: entry.version,
						ReadOnly:        readOnly || passThroughToCanvas,
						OnChange: func(ch contracts.EditorChange) {
							cv.scheduleNoteJSONSave(noteID, ch)
						},
					})
				} else {
					// Graceful fallback when no embedded editor renderer is injected (e.g., isolated unit test).
					fallback := strings.TrimSpace(el.Excerpt)
					if fallback == "" {
						fallback = "笔记正文已就绪（只读预览）"
					}
					ui.Text(c, fallback).FontSize(13).TextColor(pal.TextSecondary)
				}
			})
		})
	}
}

type expandedCardDrag struct {
	elementID   string
	startScreen Point
	origPos     Point
	snapshot    Scene
	moved       bool
}

func (cv *Canvas) handleExpandedCardHeaderInput(elID string, ev ui.InputEvent, readOnly bool) bool {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 1 {
			// Right-click on expanded card header opens element context menu.
			idx := cv.findElementIndex(elID)
			if idx >= 0 {
				el := cv.scene.Elements[idx]
				scr := WorldToScreen(Point{X: el.X, Y: el.Y}, cv.scene.Viewport)
				cv.selected = map[string]bool{elID: true}
				cv.openContextMenu(Point{X: scr.X + float64(ev.X), Y: scr.Y + float64(ev.Y)}, elID)
			}
			return true
		}
		if ev.Button != 0 {
			return false
		}
		cv.closeContextMenu()
		cv.selected = map[string]bool{elID: true}
		if readOnly {
			return true
		}
		idx := cv.findElementIndex(elID)
		if idx < 0 {
			return true
		}
		el := cv.scene.Elements[idx]
		scrOrigin := WorldToScreen(Point{X: el.X, Y: el.Y}, cv.scene.Viewport)
		cv.cardDrag = &expandedCardDrag{
			elementID:   elID,
			startScreen: Point{X: scrOrigin.X + float64(ev.X), Y: scrOrigin.Y + float64(ev.Y)},
			origPos:     Point{X: el.X, Y: el.Y},
			snapshot:    CloneScene(cv.scene),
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
		// ev.X, ev.Y are local to the header which moves with el, so accumulate from header screen position.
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
		el.X = nextX
		el.Y = nextY
		SyncBoundConnectors(cv.scene.Elements, map[string]bool{elID: true})
		return true

	case ui.InputPointerUp:
		if cv.cardDrag == nil || cv.cardDrag.elementID != elID {
			return false
		}
		drag := cv.cardDrag
		cv.cardDrag = nil
		if ev.Canceled {
			cv.scene = drag.snapshot
			return true
		}
		if drag.moved {
			cv.history.Push(drag.snapshot)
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
	if notes := buildNotesIndex(cv.deps); notes != nil {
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
		title = "无标题"
	}

	// If already attached, move & refresh metadata; otherwise create new 280×160 noteCard.
	for i := range cv.scene.Elements {
		if cv.scene.Elements[i].Type == ElementNoteCard && cv.scene.Elements[i].NoteID == noteID {
			cv.scene.Elements[i].X = x
			cv.scene.Elements[i].Y = y
			cv.scene.Elements[i].Title = title
			cv.scene.Elements[i].FolderPath = folderPath
			cv.scene.Elements[i].Excerpt = excerpt
			SyncBoundConnectors(cv.scene.Elements, map[string]bool{cv.scene.Elements[i].ID: true})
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
		title = "目录画框"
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
			nt = "无标题"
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
			title = "无标题"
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
		}
		cv.scene.Elements = append(cv.scene.Elements, card)
		newSel[card.ID] = true
	}
	cv.selected = newSel
	cv.markDirty()
}

// createAndAttachNote calls deps.CreateNoteForAttach and immediately places the new note card on canvas.
func (cv *Canvas) createAndAttachNote(rawTitle string, preferred *Point) {
	if cv.deps.CreateNoteForAttach == nil {
		return
	}
	title := strings.TrimSpace(rawTitle)
	if title == "" {
		title = "新建笔记"
	}
	summary, err := cv.deps.CreateNoteForAttach(title, nil)
	if err != nil || summary == nil {
		return
	}
	cv.attachNotesBatch([]noteops.NoteSummary{*summary}, preferred)
}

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

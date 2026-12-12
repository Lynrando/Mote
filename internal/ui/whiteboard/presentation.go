package whiteboard

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
)

type presentationState struct {
	active    bool
	frameIdx  int
	frameID   string
	savedVP   Viewport
	savedTool Tool
	savedSel  map[string]bool
	focusedW  float32
	focusedH  float32
	autoFitVP Viewport
}

var frameNumericPrefixRe = regexp.MustCompile(`^\s*#?(\d+)(?:[.):\-]\s+|\s+|[.):\-]$|$)`)

func parseFrameNumericPrefix(title string) (int, bool) {
	m := frameNumericPrefixRe.FindStringSubmatch(strings.TrimSpace(title))
	if len(m) < 2 {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return n, true
}

// OrderedFrames collects all ElementFrame elements sorted by spatial reading order
// (top-to-bottom horizontal row bands, then left-to-right within each band), honoring
// explicit numeric title prefixes (e.g. "1. Overview", "2. Design") when present.
func OrderedFrames(elements []Element) []Element {
	type frameEntry struct {
		el          Element
		origIdx     int
		cy          float64
		numPrefix   int
		hasNum      bool
		spatialRank int
	}

	var entries []frameEntry
	for i, el := range elements {
		if el.Type != ElementFrame {
			continue
		}
		num, hasNum := parseFrameNumericPrefix(el.Title)
		entries = append(entries, frameEntry{
			el:        el,
			origIdx:   i,
			cy:        el.Y + el.Height*0.5,
			numPrefix: num,
			hasNum:    hasNum,
		})
	}
	if len(entries) == 0 {
		return nil
	}

	// 1. Sort by center-Y to cluster into top-to-bottom horizontal row bands.
	sort.SliceStable(entries, func(i, j int) bool {
		if math.Abs(entries[i].cy-entries[j].cy) > 0.5 {
			return entries[i].cy < entries[j].cy
		}
		if math.Abs(entries[i].el.X-entries[j].el.X) > 0.5 {
			return entries[i].el.X < entries[j].el.X
		}
		return entries[i].origIdx < entries[j].origIdx
	})

	// 2. Group into row bands and sort left-to-right within each band.
	spatialRank := 0
	for start := 0; start < len(entries); {
		bandCY := entries[start].cy
		bandH := math.Max(40, entries[start].el.Height)
		end := start + 1
		for end < len(entries) {
			thresh := math.Max(48.0, bandH*0.45)
			if math.Abs(entries[end].cy-bandCY) > thresh {
				break
			}
			n := float64(end - start + 1)
			bandCY = (bandCY*(n-1) + entries[end].cy) / n
			bandH = (bandH*(n-1) + math.Max(40, entries[end].el.Height)) / n
			end++
		}
		band := entries[start:end]
		sort.SliceStable(band, func(i, j int) bool {
			if math.Abs(band[i].el.X-band[j].el.X) > 0.5 {
				return band[i].el.X < band[j].el.X
			}
			if math.Abs(band[i].el.Y-band[j].el.Y) > 0.5 {
				return band[i].el.Y < band[j].el.Y
			}
			return band[i].origIdx < band[j].origIdx
		})
		for k := range band {
			band[k].spatialRank = spatialRank
			spatialRank++
		}
		start = end
	}

	// 3. Apply explicit numeric title prefixes first (if present), breaking ties by spatialRank.
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].hasNum && entries[j].hasNum && entries[i].numPrefix != entries[j].numPrefix {
			return entries[i].numPrefix < entries[j].numPrefix
		}
		if entries[i].hasNum != entries[j].hasNum {
			return entries[i].hasNum
		}
		return entries[i].spatialRank < entries[j].spatialRank
	})

	out := make([]Element, len(entries))
	for i := range entries {
		out[i] = entries[i].el
	}
	return out
}

// ComputePresentationViewport computes a centered viewport fitting frame (and its title header)
// into viewW×viewH with clean breathing room.
func ComputePresentationViewport(frame Element, viewW, viewH float64) Viewport {
	if viewW <= 0 {
		viewW = 960
	}
	if viewH <= 0 {
		viewH = 600
	}
	const (
		padding  = 56.0
		headerH  = 28.0
		pillBotH = 36.0
	)
	box := RectBounds{
		X:      frame.X,
		Y:      frame.Y - headerH,
		Width:  math.Max(40, frame.Width),
		Height: math.Max(40, frame.Height+headerH),
	}
	availW := math.Max(80, viewW-padding*2)
	availH := math.Max(80, viewH-padding*2-pillBotH)
	scale := math.Min(availW/box.Width, availH/box.Height)
	zoom := ClampZoom(math.Min(2.0, scale))
	cx := box.X + box.Width*0.5
	cy := box.Y + box.Height*0.5
	return Viewport{
		X:    viewW*0.5 - cx*zoom,
		Y:    (viewH-pillBotH*0.5)*0.5 - cy*zoom,
		Zoom: zoom,
	}
}

// OrderedFrames returns the canvas's ElementFrame slides ordered for presentation.
func (cv *Canvas) OrderedFrames() []Element {
	return OrderedFrames(cv.scene.Elements)
}

// InPresentation reports whether Frame Presentation Mode is active.
func (cv *Canvas) InPresentation() bool {
	return cv.pres.active
}

// PresentationFrameIndex returns the active 0-based slide index in Frame Presentation Mode.
func (cv *Canvas) PresentationFrameIndex() int {
	return cv.pres.frameIdx
}

// PresentationFrameCount returns the number of ordered frames available on the canvas.
func (cv *Canvas) PresentationFrameCount() int {
	return len(cv.OrderedFrames())
}

// EnterPresentation enters Frame Presentation Mode, saving the pre-presentation Viewport,
// tool, and selection, and smoothly animating the Viewport to fit the active ElementFrame.
func (cv *Canvas) EnterPresentation() {
	frames := cv.OrderedFrames()
	if len(frames) == 0 {
		if cv.pres.active {
			cv.ExitPresentation()
		}
		return
	}
	cv.commitInlineEdit()
	cv.clearNoteCardTitleEdit()
	cv.cancelActiveDrag()
	cv.cancelCardDrag()
	cv.closeContextMenu()
	cv.shapesMenuOpen = false
	cv.miniBarPopover = ""
	cv.noteCardMenuID = ""
	cv.picker.open = false
	cv.helpOpen = false

	wasActive := cv.pres.active
	startIdx := 0
	if !wasActive {
		if len(cv.selected) == 1 {
			for selID := range cv.selected {
				for i, fr := range frames {
					if fr.ID == selID {
						startIdx = i
						break
					}
				}
			}
		}
		savedSel := make(map[string]bool, len(cv.selected))
		for k, v := range cv.selected {
			if v {
				savedSel[k] = true
			}
		}
		cv.pres = presentationState{
			active:    true,
			frameIdx:  startIdx,
			frameID:   frames[startIdx].ID,
			savedVP:   cv.scene.Viewport,
			savedTool: cv.tool,
			savedSel:  savedSel,
		}
	} else {
		startIdx = clampIntPres(cv.pres.frameIdx, 0, len(frames)-1)
		cv.pres.frameIdx = startIdx
		cv.pres.frameID = frames[startIdx].ID
	}

	cv.selected = make(map[string]bool)
	cv.tool = ToolHand
	cv.focusPresentationFrame(frames[startIdx])
	if !wasActive {
		cv.notifyPresentationChange(true)
	}
	cv.invalidate()
}

// ExitPresentation exits Frame Presentation Mode and restores the saved Viewport, tool, and selection.
func (cv *Canvas) ExitPresentation() {
	if !cv.pres.active {
		return
	}
	savedVP := cv.pres.savedVP
	savedTool := cv.pres.savedTool
	savedSel := cv.pres.savedSel
	if savedTool == "" {
		savedTool = ToolSelect
	}
	if savedSel == nil {
		savedSel = make(map[string]bool)
	}
	cv.pres = presentationState{}
	cv.cancelActiveDrag()
	cv.scene.Viewport = savedVP
	cv.vpSnapPending = false
	cv.tool = savedTool
	cv.selected = savedSel
	cv.pruneSelection()
	cv.notifyPresentationChange(false)
	cv.invalidate()
}

// NextFrame advances Frame Presentation Mode to the next ordered ElementFrame.
func (cv *Canvas) NextFrame() {
	if !cv.pres.active {
		return
	}
	frames := cv.OrderedFrames()
	if len(frames) == 0 {
		cv.ExitPresentation()
		return
	}
	cv.syncPresentationIndex(frames)
	if cv.pres.frameIdx+1 >= len(frames) {
		return
	}
	cv.pres.frameIdx++
	cv.pres.frameID = frames[cv.pres.frameIdx].ID
	cv.focusPresentationFrame(frames[cv.pres.frameIdx])
	cv.invalidate()
}

// PrevFrame moves Frame Presentation Mode back to the previous ordered ElementFrame.
func (cv *Canvas) PrevFrame() {
	if !cv.pres.active {
		return
	}
	frames := cv.OrderedFrames()
	if len(frames) == 0 {
		cv.ExitPresentation()
		return
	}
	cv.syncPresentationIndex(frames)
	if cv.pres.frameIdx <= 0 {
		return
	}
	cv.pres.frameIdx--
	cv.pres.frameID = frames[cv.pres.frameIdx].ID
	cv.focusPresentationFrame(frames[cv.pres.frameIdx])
	cv.invalidate()
}

func (cv *Canvas) syncPresentationIndex(frames []Element) {
	if len(frames) == 0 {
		cv.pres.frameIdx = 0
		cv.pres.frameID = ""
		return
	}
	if cv.pres.frameID != "" {
		for i, fr := range frames {
			if fr.ID == cv.pres.frameID {
				cv.pres.frameIdx = i
				return
			}
		}
	}
	cv.pres.frameIdx = clampIntPres(cv.pres.frameIdx, 0, len(frames)-1)
	cv.pres.frameID = frames[cv.pres.frameIdx].ID
}

func (cv *Canvas) focusPresentationFrame(frame Element) {
	vp := ComputePresentationViewport(frame, float64(cv.canvasW), float64(cv.canvasH))
	cv.scene.Viewport = vp
	cv.pres.focusedW = cv.canvasW
	cv.pres.focusedH = cv.canvasH
	cv.pres.autoFitVP = vp
	cv.vpSnapPending = false
}

// refreshPresentationViewportForResize re-centers the active presentation slide when the canvas
// surface dimensions change (e.g., when entering full-window presentation hides host sidebar/topbar/split
// chrome) unless the viewer has manually panned or zoomed away from the slide fit viewport.
func (cv *Canvas) refreshPresentationViewportForResize() {
	if !cv.pres.active || cv.canvasW <= 0 || cv.canvasH <= 0 {
		return
	}
	if cv.pres.focusedW == cv.canvasW && cv.pres.focusedH == cv.canvasH {
		return
	}
	userMoved := cv.scene.Viewport != cv.pres.autoFitVP
	cv.pres.focusedW = cv.canvasW
	cv.pres.focusedH = cv.canvasH
	if userMoved {
		return
	}
	frames := cv.OrderedFrames()
	if len(frames) == 0 {
		cv.ExitPresentation()
		return
	}
	cv.syncPresentationIndex(frames)
	vp := ComputePresentationViewport(frames[cv.pres.frameIdx], float64(cv.canvasW), float64(cv.canvasH))
	cv.pres.autoFitVP = vp
	if cv.scene.Viewport != vp {
		cv.scene.Viewport = vp
		cv.vpSnapPending = false
		cv.invalidate()
	}
}

func clampIntPres(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// renderTopRightBar renders the calm top-right floating canvas bar containing Auto-layout
// (when >= 2 layoutable nodes exist and !readOnly) and Present frames (play icon when >= 1 frame exists).
func (cv *Canvas) renderTopRightBar(c *ui.Context, readOnly bool) {
	if cv.pres.active {
		return
	}
	frames := cv.OrderedFrames()
	showAutoLayout := !readOnly && cv.layoutableNodeCount() >= 2
	showPresent := len(frames) > 0
	if !showAutoLayout && !showPresent {
		return
	}

	pillRadius := design.RadiusPill
	btnRadius := design.RadiusPill

	bar := ui.Row(c).Key("wb-top-right-bar").
		Absolute().
		Top(design.SurfaceHeaderBottom() + 12).
		Right(16).
		Height(32).
		Padding(0, 4).
		Gap(2).
		AlignItems(ui.Center).
		ZIndex(26)
	design.ApplyLiquidGlass(c, bar, design.GlassPill, pillRadius)
	blockCanvasScroll(bar)

	bar.Children(func() {
		renderTopBtn := func(key, icon, label, tip string, onClick func()) {
			b := ui.ButtonBase(c.Key(key)).
				Size(24, 24).
				Radius(btnRadius).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				FocusRing(false).
				Label(label).
				Tooltip(tip).
				Transition(design.WithMotion(c, design.TransitionColors())).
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
				design.Icon(c, icon, 13.5, col)
			})
		}

		if showAutoLayout {
			renderTopBtn(
				"wb-auto-layout",
				resolveIconFallback("list-tree", "shapes"),
				"Auto-layout",
				"Auto-layout (⇧⌘A)",
				cv.AutoLayoutSelectedOrAll,
			)
		}
		if showAutoLayout && showPresent {
			renderHairlineDivider(c, 16, 2)
		}
		if showPresent {
			renderTopBtn(
				"wb-present-btn",
				"play",
				"Present frames",
				"Present frames (⌘⌥P)",
				cv.EnterPresentation,
			)
		}
	})
}

// renderPresentationPill renders the calm floating glass navigation pill at bottom-center
// during Frame Presentation Mode ("FrameTitle · 1 / N", prev chevron-left, next chevron-right, close x).
func (cv *Canvas) renderPresentationPill(c *ui.Context) {
	if !cv.pres.active {
		return
	}
	frames := cv.OrderedFrames()
	if len(frames) == 0 {
		cv.ExitPresentation()
		return
	}
	cv.syncPresentationIndex(frames)
	cur := frames[cv.pres.frameIdx]
	title := strings.TrimSpace(cur.Title)
	if title == "" {
		title = "Frame"
	}
	slideCaption := fmt.Sprintf("%s · %d / %d", truncateRunes(title, 28), cv.pres.frameIdx+1, len(frames))

	pillRadius := design.RadiusPill
	btnRadius := design.RadiusPill

	wrap := ui.Row(c).Key("wb-presentation-wrap").
		Absolute().
		Bottom(18).
		Left(16).
		Right(16).
		Justify(ui.Center).
		PassThrough().
		ZIndex(35)

	wrap.Children(func() {
		pill := ui.Row(c).Key("wb-presentation-pill").
			Height(38).
			Padding(0, 6).
			Gap(4).
			AlignItems(ui.Center)
		design.ApplyLiquidGlass(c, pill, design.GlassPill, pillRadius)
		blockCanvasScroll(pill)

		pill.Children(func() {
			renderPresBtn := func(key, icon, label, tip string, disabled bool, onClick func()) {
				b := ui.ButtonBase(c.Key(key)).
					Size(28, 28).
					Radius(btnRadius).
					AlignItems(ui.Center).
					Justify(ui.Center).
					FocusRing(false).
					Label(label).
					Tooltip(tip).
					Disabled(disabled).
					Transition(design.WithMotion(c, design.TransitionColors()))
				if !disabled {
					b.Cursor(ui.CursorPointer).OnClick(onClick)
				}
				col := design.ColorMutedForeground()
				if disabled {
					col = design.ColorDisabled()
				} else if b.Pressed() {
					b.Background(design.ColorWashActive())
					col = design.ColorForeground()
				} else if b.Hovered() {
					b.Background(design.ColorWashHover())
					col = design.ColorForeground()
				}
				b.Children(func() {
					design.Icon(c, icon, 14, col)
				})
			}

			atFirst := cv.pres.frameIdx <= 0
			atLast := cv.pres.frameIdx >= len(frames)-1

			renderPresBtn("wb-pres-prev", "chevron-left", "Previous frame", "Previous frame (←)", atFirst, cv.PrevFrame)

			ui.Row(c).Padding(0, 6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, slideCaption).
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(12.5).
					FontWeight(500).
					FontFeatures("tnum").
					TextColor(design.ColorForeground())
			})

			renderPresBtn("wb-pres-next", "chevron-right", "Next frame", "Next frame (→)", atLast, cv.NextFrame)

			renderHairlineDivider(c, 18, 2)

			renderPresBtn("wb-pres-exit", "x", "Exit presentation", "Exit presentation (Esc)", false, cv.ExitPresentation)
		})
	})
}

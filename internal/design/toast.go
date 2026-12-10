package design

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// ToastTone selects the semantic glyph of a Toast notification.
type ToastTone uint8

const (
	ToastSuccess ToastTone = iota
	ToastError
	ToastInfo
)

// Sonner / Mote toast geometry and timing constants.
const (
	ToastWidth        float32       = 356
	ToastGap          float32       = 14
	ToastShown        int           = 3
	ToastPeek         float32       = 10
	ToastNarrow       float32       = 9
	ToastMaxLines     int           = 3
	ToastTop          float32       = 54
	ToastKept         int           = 10
	ToastLife         time.Duration = 4 * time.Second
	ToastLifeAction   time.Duration = 6 * time.Second
	ToastFade         time.Duration = 300 * time.Millisecond
	ToastExpandDur    time.Duration = 220 * time.Millisecond
	ToastEntryDur     time.Duration = 180 * time.Millisecond
	ToastUnhoverGrace time.Duration = 90 * time.Millisecond
	ToastEntryOffsetY float32       = -12
)

const (
	toastCloseOverhang float32 = 6
	toastFontSize      float32 = TextCompact
	toastIconSize      float32 = 16
	toastInnerGap      float32 = 6
	toastTextGap       float32 = 2
)

// Toast is a pure-value builder for a Sonner-style notification card.
type Toast struct {
	tone        ToastTone
	title       string
	description string
	actionLabel string
	actionFn    func()
	closeButton bool
}

// NewToast creates a Toast with the given tone and title.
func NewToast(tone ToastTone, title string) *Toast {
	return &Toast{tone: tone, title: title}
}

func (t *Toast) Description(s string) *Toast { t.description = s; return t }
func (t *Toast) Action(label string, fn func()) *Toast {
	t.actionLabel = label
	t.actionFn = fn
	return t
}
func (t *Toast) CloseButton() *Toast { t.closeButton = true; return t }

func (t *Toast) clone() Toast {
	if t == nil {
		return Toast{}
	}
	return *t
}

func (t Toast) same(other Toast) bool {
	return t.tone == other.tone &&
		t.title == other.title &&
		t.description == other.description &&
		t.actionLabel == other.actionLabel
}

func (t Toast) life() time.Duration {
	if t.actionLabel != "" {
		return ToastLifeAction
	}
	return ToastLife
}

func (t Toast) iconName() string {
	switch t.tone {
	case ToastError:
		return "octagon-x"
	case ToastInfo:
		return "info"
	default:
		return "circle-check"
	}
}

// Render builds a standalone Toast card (e.g. for gallery previews).
func (t *Toast) Render(c *ui.Context) ui.Element {
	if t == nil {
		return ui.Box(c)
	}
	return t.renderStandalone(c, 0, nil)
}

func toastGlassBaseColor(dark bool) ui.Color {
	_, fallback, _, _ := glassSpecFor(GlassPopover, dark)
	return fallback
}

func (t Toast) renderStandalone(c *ui.Context, id uint64, onClose func()) ui.Element {
	g := GeoOf()
	cardKey := fmt.Sprintf("toast:%d", id)

	el := ui.Row(c).
		Key(cardKey).
		Width(ToastWidth).
		Padding(g.ToastPy, g.ToastPx).
		Gap(toastInnerGap).
		AlignItems(ui.Center).
		Font(theme.UIFamily()).
		FontSize(toastFontSize).
		FixedLineHeight(TextSMLine).
		TextColor(ColorForeground()).
		Shrink(0)
	ApplyLiquidGlass(c, el, GlassPopover, SurfaceRadiusToast)

	el.Children(func() {
		InRaised(func() {
			t.renderContentChildren(c, id, onClose)
			if t.closeButton {
				renderToastCloseButton(c, id, onClose, 1)
			}
		})
	})

	return el
}

// renderBody builds the natural-height inner row of a stacked toast card.
// Laid out at full ToastWidth so text never re-wraps during stack expand/collapse
// and LayoutBounds().H always reflects the exact expanded height.
func (t Toast) renderBody(c *ui.Context, id uint64, onClose func()) ui.Element {
	g := GeoOf()
	return ui.Row(c).
		Key(fmt.Sprintf("toast-body:%d", id)).
		Width(ToastWidth).
		Padding(g.ToastPy, g.ToastPx).
		Gap(toastInnerGap).
		AlignItems(ui.Center).
		Font(theme.UIFamily()).
		FontSize(toastFontSize).
		FixedLineHeight(TextSMLine).
		TextColor(ColorForeground()).
		Shrink(0).
		Children(func() {
			InRaised(func() {
				t.renderContentChildren(c, id, onClose)
			})
		})
}

func (t Toast) iconColor() ui.Color {
	if t.tone == ToastError {
		return ColorDestructive()
	}
	return ColorForeground()
}

func (t Toast) renderContentChildren(c *ui.Context, id uint64, onClose func()) {
	Icon(c, t.iconName(), toastIconSize, t.iconColor())

	ui.Column(c).
		Grow(1).
		MinWidth(0).
		Gap(toastTextGap).
		Children(func() {
			ui.Text(c, t.title).
				MaxLines(ToastMaxLines).
				Font(theme.UIFamily()).
				FontSize(toastFontSize).
				FixedLineHeight(TextSMLine).
				TextColor(ColorForeground())
			if t.description != "" {
				ui.Text(c, t.description).
					MaxLines(ToastMaxLines).
					Font(theme.UIFamily()).
					FontSize(toastFontSize).
					FixedLineHeight(TextSMLine).
					TextColor(ColorMutedForeground())
			}
		})

	if t.actionLabel != "" {
		actionFn := t.actionFn
		PrimaryButton(fmt.Sprintf("toast-action:%d", id)).
			Size(ButtonXs).
			Label(t.actionLabel).
			OnClick(func() {
				if actionFn != nil {
					actionFn()
				}
				if onClose != nil {
					onClose()
				}
			}).
			Render(c)
	}
}

func renderToastCloseButton(c *ui.Context, id uint64, onClose func(), opacity float32) ui.Element {
	cb := ui.ButtonBase(c).
		Key(fmt.Sprintf("toast-close:%d", id)).
		Absolute().
		Top(-toastCloseOverhang).
		Left(-toastCloseOverhang).
		Size(20, 20).
		Radius(RadiusPill).
		Center().
		Border(1, ColorBorder()).
		Cursor(ui.CursorPointer).
		FocusRing(false).
		Label("Close").
		Opacity(opacity)
	dark := theme.Dark()
	baseBg := toastGlassBaseColor(dark)
	if cb.Hovered() {
		if dark {
			cb.Background(mixColor(baseBg, theme.Hex(N0), 0.14))
		} else {
			cb.Background(mixColor(baseBg, theme.Hex(0x122a56), 0.08))
		}
	} else {
		cb.Background(baseBg)
	}
	if onClose != nil {
		cb.OnClick(onClose)
	}
	cb.Children(func() {
		Icon(c, "x", 12, ColorForeground())
	})
	return cb
}

// estimateToastHeight estimates the natural expanded height of t on its first
// frame (before LayoutBounds().H is available) using Context.MeasureText.
func estimateToastHeight(c *ui.Context, t Toast) float32 {
	g := GeoOf()
	textW := ToastWidth - 2*g.ToastPx - toastIconSize - toastInnerGap
	if t.actionLabel != "" {
		aw, _ := c.MeasureText(0, ui.Span{
			Text: t.actionLabel,
			Font: theme.UIFamily(),
			Size: g.TextXS,
		})
		textW -= aw + 2*ButtonXs.padX() + toastInnerGap
	}
	if textW < 40 {
		textW = 40
	}

	_, singleH := c.MeasureText(0, ui.Span{
		Text: "Ag国",
		Font: theme.UIFamily(),
		Size: toastFontSize,
	})
	if singleH <= 0 {
		singleH = TextSMLine
	}

	countLines := func(s string) int {
		if s == "" {
			return 0
		}
		_, h := c.MeasureText(textW, ui.Span{
			Text: s,
			Font: theme.UIFamily(),
			Size: toastFontSize,
		})
		n := int(math.Ceil(float64(h/singleH) - 0.05))
		if n < 1 {
			n = 1
		}
		if n > ToastMaxLines {
			n = ToastMaxLines
		}
		return n
	}

	titleLines := countLines(t.title)
	if titleLines < 1 {
		titleLines = 1
	}
	textH := float32(titleLines) * TextSMLine
	if t.description != "" {
		descLines := countLines(t.description)
		if descLines < 1 {
			descLines = 1
		}
		textH += toastTextGap + float32(descLines)*TextSMLine
	}

	rowH := textH
	if toastIconSize > rowH {
		rowH = toastIconSize
	}
	if t.actionLabel != "" {
		if ah := ButtonXs.height(); ah > rowH {
			rowH = ah
		}
	}
	return 2*g.ToastPy + rowH
}

func cubicEaseOut(u float32) float32 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	inv := 1 - u
	return 1 - inv*inv*inv
}

func lerpF32(a, b, t float32) float32 {
	return a + (b-a)*t
}

func smoothRange(edge0, edge1, x float32) float32 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	u := (x - edge0) / (edge1 - edge0)
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	return u * u * (3 - 2*u)
}

// ---- Per-window Toaster stack manager ----

type toastClock struct {
	life    time.Duration
	ran     time.Duration
	since   time.Time // zero when paused or not yet anchored to frame clock
	running bool
	closing bool
}

func (ck *toastClock) anchor(now time.Time, paused bool) {
	if ck.running && ck.since.IsZero() {
		if paused && !ck.closing {
			ck.running = false
			return
		}
		ck.since = now
	}
}

func (ck *toastClock) elapsed(now time.Time) time.Duration {
	d := ck.ran
	if ck.running && !ck.since.IsZero() {
		if delta := now.Sub(ck.since); delta > 0 {
			d += delta
		}
	}
	return d
}

func (ck *toastClock) over(now time.Time) bool {
	return ck.elapsed(now) >= ck.life
}

func (ck *toastClock) opacity(now time.Time) float32 {
	rem := ck.life - ck.elapsed(now)
	if rem <= 0 {
		return 0
	}
	if rem >= ToastFade {
		return 1
	}
	return float32(rem) / float32(ToastFade)
}

func (ck *toastClock) fading(now time.Time) bool {
	return ck.running && !ck.since.IsZero() && ck.elapsed(now) >= ck.life-ToastFade
}

func (ck *toastClock) untilFade(now time.Time) (time.Duration, bool) {
	if !ck.running || ck.since.IsZero() {
		return 0, false
	}
	wait := ck.life - ToastFade - ck.elapsed(now)
	if wait < 0 {
		wait = 0
	}
	return wait, true
}

func (ck *toastClock) stop(now time.Time) {
	if ck.running {
		if !ck.since.IsZero() {
			if delta := now.Sub(ck.since); delta > 0 {
				ck.ran += delta
			}
		}
		ck.since = time.Time{}
		ck.running = false
	}
}

func (ck *toastClock) resume(now time.Time) {
	if !ck.running {
		ck.since = now
		ck.running = true
	}
}

func (ck *toastClock) close(now time.Time) {
	el := ck.elapsed(now)
	if el > ck.life {
		el = ck.life
	}
	fadeStart := ck.life - ToastFade
	if fadeStart > el {
		el = fadeStart
	}
	ck.ran = el
	ck.since = now
	ck.running = true
	ck.closing = true
}

type liveToast struct {
	id        uint64
	toast     Toast
	clock     toastClock
	enteredAt time.Time // anchored on first Render for smooth slide-in
	measuredH float32   // cached pure float32 LayoutBounds().H; never stores ui.Element
}

func (lt *liveToast) entryProgress(now time.Time, instant bool) (t float32, animating bool) {
	if instant || lt.enteredAt.IsZero() {
		return 1, false
	}
	el := now.Sub(lt.enteredAt)
	if el <= 0 {
		return 0, true
	}
	if el >= ToastEntryDur {
		return 1, false
	}
	return cubicEaseOut(float32(el) / float32(ToastEntryDur)), true
}

// Toaster is a thread-safe per-window toast stack manager.
// Up to 3 toasts show with smooth Sonner-style stacked peek / expand transitions;
// hovering smoothly expands the stack with 14pt gaps and pauses auto-dismiss clocks.
// Stores zero ui.Element handles across frames.
type Toaster struct {
	mu      sync.Mutex
	stack   []liveToast
	nextID  uint64
	lastNow time.Time

	// Hover + unhover grace tracking and last rendered hit-area bounds (pure value struct).
	rawHovered   bool
	pressed      bool
	unhoverSince time.Time
	hovered      bool
	areaBounds   ui.Rect

	// Smooth expand/collapse animation state in [0, 1] (0 = collapsed, 1 = expanded).
	expandVal    float32
	expandFrom   float32
	expandTarget float32
	expandStart  time.Time
	expandDur    time.Duration
}

// NewToaster creates an empty per-window Toaster stack manager.
func NewToaster() *Toaster {
	return &Toaster{}
}

// Show pushes t to the front of the stack. Duplicate active toasts (same tone,
// title, description, and action label) coalesce by moving to the front and
// restarting their timer instead of piling up.
func (tr *Toaster) Show(t *Toast) {
	if t == nil {
		return
	}
	tc := t.clone()
	tr.mu.Lock()
	defer tr.mu.Unlock()

	tr.nextID++
	id := tr.nextID
	var prevH float32

	// Coalesce duplicate active toasts.
	for i := range tr.stack {
		if !tr.stack[i].clock.closing && tr.stack[i].toast.same(tc) {
			id = tr.stack[i].id
			prevH = tr.stack[i].measuredH
			tr.stack = append(tr.stack[:i], tr.stack[i+1:]...)
			break
		}
	}

	ck := toastClock{
		life:    tc.life(),
		since:   tr.lastNow, // zero until first Render if Render hasn't run yet
		running: !tr.hovered,
	}
	if tr.hovered {
		ck.since = time.Time{}
	}

	tr.stack = append([]liveToast{{
		id:        id,
		toast:     tc,
		clock:     ck,
		measuredH: prevH,
	}}, tr.stack...)
	if len(tr.stack) > ToastKept {
		tr.stack = tr.stack[:ToastKept]
	}
}

// DismissFront begins fading out the front-most active toast; returns true if
// one was dismissed, or false if the stack has no active toast.
func (tr *Toaster) DismissFront() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	now := tr.lastNow
	for i := range tr.stack {
		if !tr.stack[i].clock.closing && (now.IsZero() || !tr.stack[i].clock.over(now)) {
			tr.stack[i].clock.close(now)
			return true
		}
	}
	return false
}

// DismissWhere begins fading out every toast matching pred.
func (tr *Toaster) DismissWhere(pred func(tone ToastTone, title string) bool) {
	if pred == nil {
		return
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	now := tr.lastNow
	for i := range tr.stack {
		if pred(tr.stack[i].toast.tone, tr.stack[i].toast.title) {
			tr.stack[i].clock.close(now)
		}
	}
}

// Count returns the number of live (non-expired) toasts currently held.
func (tr *Toaster) Count() int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.lastNow.IsZero() {
		return len(tr.stack)
	}
	n := 0
	for i := range tr.stack {
		if !tr.stack[i].clock.over(tr.lastNow) {
			n++
		}
	}
	return n
}

// ExpandProgress returns the current animated expand/collapse progress in [0, 1]
// (0 = collapsed Sonner peek stack, 1 = fully expanded vertical stack).
func (tr *Toaster) ExpandProgress() float32 {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.expandVal
}

// Interacting reports whether the pointer is currently hovering or pressing
// the visible toast stack hit-area (without the post-hover unhover grace).
func (tr *Toaster) Interacting() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return len(tr.stack) > 0 && (tr.rawHovered || tr.pressed)
}

// Bounds returns the last rendered window-space bounding box of the visible
// toast stack hit-area, or the zero Rect when no toast is shown.
func (tr *Toaster) Bounds() ui.Rect {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.stack) == 0 {
		return ui.Rect{}
	}
	return tr.areaBounds
}

func (tr *Toaster) closeByID(id uint64) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	now := tr.lastNow
	for i := range tr.stack {
		if tr.stack[i].id == id {
			tr.stack[i].clock.close(now)
			break
		}
	}
}

func (tr *Toaster) resetHoverAndExpandLocked() {
	tr.rawHovered = false
	tr.pressed = false
	tr.unhoverSince = time.Time{}
	tr.hovered = false
	tr.areaBounds = ui.Rect{}
	tr.expandVal = 0
	tr.expandFrom = 0
	tr.expandTarget = 0
	tr.expandStart = time.Time{}
	tr.expandDur = 0
}

func (tr *Toaster) evalExpandLocked(now time.Time, instant bool) (val float32, animating bool) {
	if instant || tr.expandDur <= 0 || tr.expandStart.IsZero() {
		tr.expandVal = tr.expandTarget
		tr.expandStart = time.Time{}
		tr.expandDur = 0
		return tr.expandVal, false
	}
	el := now.Sub(tr.expandStart)
	if el <= 0 {
		tr.expandVal = tr.expandFrom
		return tr.expandVal, tr.expandVal != tr.expandTarget
	}
	if el >= tr.expandDur {
		tr.expandVal = tr.expandTarget
		tr.expandStart = time.Time{}
		tr.expandDur = 0
		return tr.expandVal, false
	}
	u := float32(el) / float32(tr.expandDur)
	tr.expandVal = lerpF32(tr.expandFrom, tr.expandTarget, cubicEaseOut(u))
	return tr.expandVal, true
}

func (tr *Toaster) setExpandTargetLocked(now time.Time, target float32, instant bool) {
	cur, _ := tr.evalExpandLocked(now, instant)
	if instant {
		tr.expandVal = target
		tr.expandFrom = target
		tr.expandTarget = target
		tr.expandStart = time.Time{}
		tr.expandDur = 0
		return
	}
	if target == tr.expandTarget {
		return
	}
	dist := math.Abs(float64(target - cur))
	if dist < 0.001 {
		tr.expandVal = target
		tr.expandFrom = target
		tr.expandTarget = target
		tr.expandStart = time.Time{}
		tr.expandDur = 0
		return
	}
	// Scale duration gently by sqrt(remaining distance) so rapid mid-flight
	// reversals start from the exact current position without jumping or feeling sluggish.
	dur := time.Duration(float64(ToastExpandDur) * math.Sqrt(dist))
	if dur < 60*time.Millisecond {
		dur = 60 * time.Millisecond
	}
	tr.expandFrom = cur
	tr.expandTarget = target
	tr.expandStart = now
	tr.expandDur = dur
}

// Render paints the toast stack inside a ui.Overlay at the top center of the
// window. Outer regions use PassThrough so clicks outside toasts pass through.
func (tr *Toaster) Render(c *ui.Context) {
	now := c.Now()
	instant := c.Instant() || c.Preferences().ReduceMotion

	// Prune expired toasts and bail before creating an overlay when empty.
	tr.mu.Lock()
	tr.lastNow = now
	kept := tr.stack[:0]
	for i := range tr.stack {
		tr.stack[i].clock.anchor(now, tr.hovered)
		if tr.stack[i].enteredAt.IsZero() {
			tr.stack[i].enteredAt = now
		}
		if !tr.stack[i].clock.over(now) {
			kept = append(kept, tr.stack[i])
		}
	}
	tr.stack = kept
	if len(tr.stack) == 0 {
		tr.resetHoverAndExpandLocked()
		tr.mu.Unlock()
		return
	}
	tr.mu.Unlock()

	type shownToast struct {
		id          uint64
		toast       Toast
		exitOpacity float32
		entryT      float32
		measuredH   float32
		closing     bool
	}

	dark := theme.Dark()

	ui.Overlay(c, func() {
		ui.Column(c).
			Key("design-toaster-outer").
			Absolute().
			Top(SurfaceToastTop() - toastCloseOverhang).
			Left(0).
			Right(0).
			AlignItems(ui.Center).
			PassThrough().
			Children(func() {
				area := ui.Box(c).
					Key("design-toaster-area").
					Width(ToastWidth + 2*toastCloseOverhang).
					Shrink(0)
				pointerOver := area.Hovered()
				pointerPressed := area.Pressed()
				areaBounds := area.Bounds()

				var (
					shown             []shownToast
					expandT           float32
					expandAnimating   bool
					anyEntryAnimating bool
					fading            bool
					minFadeWait       time.Duration
					hasFadeWait       bool
					graceWait         time.Duration
					hasGraceWait      bool
				)

				tr.mu.Lock()
				tr.pressed = pointerPressed
				tr.areaBounds = areaBounds
				// Update hover state with brief unhover grace so crossing edges/gaps
				// never triggers collapse flicker.
				if pointerOver {
					tr.rawHovered = true
					tr.unhoverSince = time.Time{}
					if !tr.hovered {
						tr.hovered = true
						for i := range tr.stack {
							if !tr.stack[i].clock.closing {
								tr.stack[i].clock.stop(now)
							}
						}
					}
				} else {
					if tr.rawHovered {
						tr.rawHovered = false
						tr.unhoverSince = now
					}
					if tr.hovered {
						if tr.unhoverSince.IsZero() {
							tr.unhoverSince = now
						}
						sinceLeave := now.Sub(tr.unhoverSince)
						if sinceLeave >= ToastUnhoverGrace || instant {
							resumeAt := tr.unhoverSince
							if resumeAt.IsZero() || instant {
								resumeAt = now
							}
							tr.hovered = false
							tr.unhoverSince = time.Time{}
							for i := range tr.stack {
								if !tr.stack[i].clock.closing {
									tr.stack[i].clock.resume(resumeAt)
								}
							}
						} else {
							graceWait = ToastUnhoverGrace - sinceLeave
							hasGraceWait = true
						}
					}
				}

				n := len(tr.stack)
				if n > ToastShown {
					n = ToastShown
				}

				targetExpand := float32(0)
				if tr.hovered && n > 1 {
					targetExpand = 1
				}
				tr.setExpandTargetLocked(now, targetExpand, instant)
				expandT, expandAnimating = tr.evalExpandLocked(now, instant)

				for i := range tr.stack {
					if tr.stack[i].clock.fading(now) {
						fading = true
					} else if w, ok := tr.stack[i].clock.untilFade(now); ok {
						if !hasFadeWait || w < minFadeWait {
							minFadeWait = w
							hasFadeWait = true
						}
					}
				}

				shown = make([]shownToast, n)
				for i := 0; i < n; i++ {
					entryT, entryAnim := tr.stack[i].entryProgress(now, instant)
					if entryAnim {
						anyEntryAnimating = true
					}
					shown[i] = shownToast{
						id:          tr.stack[i].id,
						toast:       tr.stack[i].toast,
						exitOpacity: tr.stack[i].clock.opacity(now),
						entryT:      entryT,
						closing:     tr.stack[i].clock.closing,
						measuredH:   tr.stack[i].measuredH,
					}
				}
				tr.mu.Unlock()

				if len(shown) == 0 {
					return
				}

				// Compute exact expanded height per card (measured LayoutBounds().H once known,
				// MeasureText estimate on first frame) and interpolate collapsed <-> expanded layout.
				fullH := make([]float32, len(shown))
				for i, item := range shown {
					if item.measuredH > 0 {
						fullH[i] = item.measuredH
					} else {
						fullH[i] = estimateToastHeight(c, item.toast)
					}
				}

				frontH := fullH[0]
				cardY := make([]float32, len(shown))
				cardH := make([]float32, len(shown))
				insetX := make([]float32, len(shown))
				expandedY := float32(0)
				areaH := float32(0)
				for i := range shown {
					collapsedY := float32(i) * ToastPeek
					cardY[i] = lerpF32(collapsedY, expandedY, expandT)
					cardH[i] = lerpF32(frontH, fullH[i], expandT)
					insetX[i] = lerpF32(float32(i)*ToastNarrow, 0, expandT)
					if bottom := cardY[i] + cardH[i]; bottom > areaH {
						areaH = bottom
					}
					expandedY += fullH[i] + ToastGap
				}

				// Size the hover hit-container across the full animated bounding box
				// (including all 14pt gaps between cards and top/left close-button overhang)
				// so moving across cards never drops hover.
				area.Height(areaH + toastCloseOverhang)

				type heightUpdate struct {
					id uint64
					h  float32
				}
				var updates []heightUpdate
				heightDirty := false

				area.Children(func() {
					// Draw back-to-front so index 0 is always visually on top with stable keys.
					for i := len(shown) - 1; i >= 0; i-- {
						item := shown[i]
						id := item.id
						onClose := func() { tr.closeByID(id) }

						cardW := ToastWidth - 2*insetX[i]
						baseBg := toastGlassBaseColor(dark)
						cardBg := baseBg
						depthAlpha := float32(1)
						contentAlpha := float32(1)
						if i > 0 {
							depth := float32(i)
							depthAlpha = lerpF32(1-0.08*depth, 1, expandT)
							// Keep behind-card text hidden while collapsed so it never clashes
							// through the 10px peeking edge, fading in smoothly as cards separate.
							contentAlpha = smoothRange(0.15, 0.85, expandT)
							if dark {
								cardBg = mixColor(baseBg, theme.Hex(0x0f1626), 0.26*depth*(1-expandT))
							} else {
								cardBg = mixColor(baseBg, theme.Hex(0xe2ecf9), 0.35*depth*(1-expandT))
							}
						}

						finalAlpha := item.entryT * item.exitOpacity * depthAlpha
						offsetY := ToastEntryOffsetY * (1 - item.entryT)
						if !instant && item.exitOpacity < 1 {
							offsetY += -6 * (1 - item.exitOpacity)
						}

						cardShell := ui.Box(c).
							Key(fmt.Sprintf("toast:%d", id)).
							Absolute().
							Top(toastCloseOverhang + cardY[i]).
							Left(toastCloseOverhang + insetX[i]).
							Width(cardW).
							Height(cardH[i]).
							ZIndex(ToastShown - i).
							Opacity(finalAlpha)
						if i == 0 {
							ApplyLiquidGlass(c, cardShell, GlassPopover, SurfaceRadiusToast)
						} else {
							cardShell.NoShadow().Radius(SurfaceRadiusToast).Background(cardBg)
							ApplyGlassSpecularRim(cardShell, 0.65, false)
							ApplyShadows(cardShell, ShadowToast())
						}
						if offsetY != 0 {
							cardShell.Translate(0, offsetY)
						}
						if item.closing || (i > 0 && expandT < 0.5) {
							cardShell.IgnoreInput(true)
						}

						cardShell.Children(func() {
							ui.Box(c).
								Fill().
								Radius(SurfaceRadiusToast).
								Clip().
								Children(func() {
									body := item.toast.renderBody(c, id, onClose).
										Absolute().
										Top(0).
										Left(-insetX[i]).
										Opacity(contentAlpha)
									if lb := body.LayoutBounds(); lb.H > 0 {
										updates = append(updates, heightUpdate{id: id, h: lb.H})
										if math.Abs(float64(lb.H-fullH[i])) > 0.5 {
											heightDirty = true
										}
									}
								})

							if item.toast.closeButton {
								InRaised(func() {
									renderToastCloseButton(c, id, onClose, contentAlpha)
								})
							}
						})
					}
				})

				if len(updates) > 0 {
					tr.mu.Lock()
					for _, u := range updates {
						for i := range tr.stack {
							if tr.stack[i].id == u.id {
								tr.stack[i].measuredH = u.h
								break
							}
						}
					}
					tr.mu.Unlock()
				}

				// Schedule the next frame accurately: AnimationFrame while moving/fading,
				// After(minWait) while waiting for grace expiry or auto-dismiss fade start.
				if expandAnimating || anyEntryAnimating || fading || heightDirty {
					c.AnimationFrame()
				} else if hasGraceWait || hasFadeWait {
					var wait time.Duration
					switch {
					case hasGraceWait && hasFadeWait:
						wait = graceWait
						if minFadeWait < wait {
							wait = minFadeWait
						}
					case hasGraceWait:
						wait = graceWait
					default:
						wait = minFadeWait
					}
					if wait <= 0 {
						c.AnimationFrame()
					} else {
						c.After(wait)
					}
				}
			})
	})
}

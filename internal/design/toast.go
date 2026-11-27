package design

import (
	"fmt"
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

// Sonner / Quiet.md toast geometry and timing constants.
const (
	ToastWidth      float32       = 356
	ToastGap        float32       = 14
	ToastShown      int           = 3
	ToastPeek       float32       = 10
	ToastNarrow     float32       = 9
	ToastMaxLines   int           = 3
	ToastTop        float32       = 32
	ToastKept       int           = 10
	ToastLife       time.Duration = 4 * time.Second
	ToastLifeAction time.Duration = 6 * time.Second
	ToastFade       time.Duration = 300 * time.Millisecond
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
	return t.renderCard(c, 0, nil)
}

func (t Toast) renderCard(c *ui.Context, id uint64, onClose func()) ui.Element {
	g := GeoOf()
	cardKey := fmt.Sprintf("toast:%d", id)

	el := ui.Row(c).
		Key(cardKey).
		Width(ToastWidth).
		Padding(g.ToastPy, g.ToastPx).
		Gap(6).
		AlignItems(ui.Center).
		Radius(g.ToastR).
		Background(ColorPopover()).
		Font(theme.UIFamily()).
		FontSize(13).
		FixedLineHeight(TextSMLine).
		TextColor(ColorForeground()).
		Shrink(0)
	ApplyShadows(el, ShadowToast())

	el.Children(func() {
		InRaised(func() {
			Icon(c, t.iconName(), 16, ColorForeground())

			ui.Column(c).
				Grow(1).
				MinWidth(0).
				Gap(2).
				Children(func() {
					ui.Text(c, t.title).
						MaxLines(ToastMaxLines).
						Font(theme.UIFamily()).
						FontSize(13).
						FixedLineHeight(TextSMLine).
						TextColor(ColorForeground())
					if t.description != "" {
						ui.Text(c, t.description).
							MaxLines(ToastMaxLines).
							Font(theme.UIFamily()).
							FontSize(13).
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

			if t.closeButton {
				cb := ui.ButtonBase(c).
					Key(fmt.Sprintf("toast-close:%d", id)).
					Absolute().
					Top(-6).
					Left(-6).
					Size(20, 20).
					Radius(RadiusPill).
					Center().
					Border(1, ColorBorder()).
					Cursor(ui.CursorPointer).
					FocusRing(false).
					Label("Close")
				if cb.Hovered() {
					cb.Background(ColorMuted())
				} else {
					cb.Background(ColorPopover())
				}
				if onClose != nil {
					cb.OnClick(onClose)
				}
				cb.Children(func() {
					Icon(c, "x", 12, ColorForeground())
				})
			}
		})
	})

	return el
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
	return ck.running && !ck.since.IsZero() && ck.elapsed(now) > ck.life-ToastFade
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
	id    uint64
	toast Toast
	clock toastClock
}

// Toaster is a thread-safe per-window toast stack manager.
// Up to 3 toasts show (with stacked peeking cards behind the front toast);
// hovering expands the stack with 14pt gaps and pauses auto-dismiss clocks.
// Stores zero ui.Element handles across frames.
type Toaster struct {
	mu      sync.Mutex
	stack   []liveToast
	hovered bool
	nextID  uint64
	lastNow time.Time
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

	// Coalesce duplicate active toasts.
	for i := range tr.stack {
		if !tr.stack[i].clock.closing && tr.stack[i].toast.same(tc) {
			id = tr.stack[i].id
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

	tr.stack = append([]liveToast{{id: id, toast: tc, clock: ck}}, tr.stack...)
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

// Render paints the toast stack inside a ui.Overlay at the top center of the
// window. Outer regions use PassThrough so clicks outside toasts pass through.
func (tr *Toaster) Render(c *ui.Context) {
	now := c.Now()

	type shownToast struct {
		id      uint64
		toast   Toast
		opacity float32
	}

	tr.mu.Lock()
	tr.lastNow = now
	// Anchor newly queued toasts and prune expired entries.
	kept := tr.stack[:0]
	for i := range tr.stack {
		tr.stack[i].clock.anchor(now, tr.hovered)
		if !tr.stack[i].clock.over(now) {
			kept = append(kept, tr.stack[i])
		}
	}
	tr.stack = kept
	if len(tr.stack) == 0 {
		tr.hovered = false
		tr.mu.Unlock()
		return
	}

	var fading bool
	var minWait time.Duration
	hasWait := false
	for i := range tr.stack {
		if tr.stack[i].clock.fading(now) {
			fading = true
		} else if w, ok := tr.stack[i].clock.untilFade(now); ok {
			if !hasWait || w < minWait {
				minWait = w
				hasWait = true
			}
		}
	}

	n := len(tr.stack)
	if n > ToastShown {
		n = ToastShown
	}
	shown := make([]shownToast, n)
	for i := 0; i < n; i++ {
		shown[i] = shownToast{
			id:      tr.stack[i].id,
			toast:   tr.stack[i].toast,
			opacity: tr.stack[i].clock.opacity(now),
		}
	}
	prevHovered := tr.hovered
	tr.mu.Unlock()

	if fading {
		c.AnimationFrame()
	} else if hasWait {
		c.After(minWait)
	}

	g := GeoOf()
	ui.Overlay(c, func() {
		ui.Column(c).
			Key("design-toaster-outer").
			Absolute().
			Top(ToastTop).
			Left(0).
			Right(0).
			AlignItems(ui.Center).
			PassThrough().
			Children(func() {
				area := ui.Box(c).Key("design-toaster-area").Shrink(0)
				isHovered := area.Hovered()
				if isHovered != prevHovered {
					var resumeWait time.Duration
					hasResumeWait := false
					resumeFading := false
					tr.mu.Lock()
					tr.hovered = isHovered
					for i := range tr.stack {
						if tr.stack[i].clock.closing {
							continue
						}
						if isHovered {
							tr.stack[i].clock.stop(now)
						} else {
							tr.stack[i].clock.resume(now)
							if tr.stack[i].clock.fading(now) {
								resumeFading = true
							} else if w, ok := tr.stack[i].clock.untilFade(now); ok {
								if !hasResumeWait || w < resumeWait {
									resumeWait = w
									hasResumeWait = true
								}
							}
						}
					}
					tr.mu.Unlock()
					if resumeFading {
						c.AnimationFrame()
					} else if hasResumeWait {
						c.After(resumeWait)
					}
				}

				area.Children(func() {
					if isHovered {
						ui.Column(c).Gap(ToastGap).Children(func() {
							for _, item := range shown {
								id := item.id
								item.toast.renderCard(c, id, func() { tr.closeByID(id) }).Opacity(item.opacity)
							}
						})
					} else {
						front := shown[0]
						behind := shown[1:]
						ui.Box(c).Shrink(0).Children(func() {
							for i := len(behind) - 1; i >= 0; i-- {
								depth := float32(i + 1)
								dy := ToastPeek * depth
								dx := ToastNarrow * depth
								card := ui.Box(c).
									Key(fmt.Sprintf("toast-behind:%d", behind[i].id)).
									Absolute().
									Top(dy).
									Bottom(-dy).
									Left(dx).
									Right(dx).
									ZIndex(-(i + 1)).
									PassThrough().
									Radius(g.ToastR).
									Background(ColorPopover()).
									Opacity(behind[i].opacity)
								ApplyShadows(card, ShadowToast())
							}
							fid := front.id
							front.toast.renderCard(c, fid, func() { tr.closeByID(fid) }).ZIndex(1).Opacity(front.opacity)
						})
					}
				})
			})
	})
}

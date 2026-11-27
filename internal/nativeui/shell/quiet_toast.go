package shell

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

// QuietToastKind selects the semantic status dot and glyph shown in a Quiet.md capsule toast.
type QuietToastKind string

const (
	QuietToastSuccess QuietToastKind = "success"
	QuietToastError   QuietToastKind = "error"
	QuietToastInfo    QuietToastKind = "info"
	QuietToastWarning QuietToastKind = "warning"
)

const (
	// QuietToastDefaultDuration is the Quiet.md auto-dismiss timeout (2.6s).
	QuietToastDefaultDuration = 2600 * time.Millisecond
	// QuietToastEnterDuration is the subtle slide+fade entrance duration.
	QuietToastEnterDuration = 160 * time.Millisecond
	// QuietToastFadeDuration is the smooth fade-out window right before expiration.
	QuietToastFadeDuration = 260 * time.Millisecond
	// QuietToastTopOffset positions the centered capsule directly beneath the Quiet.md search bar.
	QuietToastTopOffset float32 = theme.ToastTopOffset
	// QuietToastMaxVisible bounds simultaneous stacked capsules to keep the workspace quiet.
	QuietToastMaxVisible = 3
)

// QuietToastItem describes a single Quiet.md floating top-center capsule notification.
type QuietToastItem struct {
	ID          string
	Kind        QuietToastKind
	Message     string
	Description string
	ActionLabel string
	OnAction    func()
	// Duration controls how long the toast stays visible:
	//   0  -> defaults to QuietToastDefaultDuration (2.6s)
	//  >0  -> auto-dismiss after Duration
	//  <0  -> sticky until dismissed explicitly or via Action
	Duration  time.Duration
	CreatedAt time.Time
	ExpiresAt time.Time
}

// QuietToastQueue is a thread-safe queue of Quiet.md floating capsule toasts.
// Any goroutine may call Push, Success, Error, Info, Warning, Dismiss, or Clear safely;
// RenderQuietToastHost drains and renders the live capsules on the UI thread.
type QuietToastQueue struct {
	mu          sync.Mutex
	items       []QuietToastItem
	nextSeq     uint64
	onChange    func()
	lastFrameAt time.Time
	hoveredIDs  map[string]bool
}

// NewQuietToastQueue constructs a thread-safe QuietToastQueue.
// An optional onChange callback (such as AppState.Invalidate) is invoked outside the lock
// whenever background or UI calls mutate the queue.
func NewQuietToastQueue(onChange ...func()) *QuietToastQueue {
	q := &QuietToastQueue{
		hoveredIDs: make(map[string]bool),
	}
	if len(onChange) > 0 && onChange[0] != nil {
		q.onChange = onChange[0]
	}
	return q
}

// SetOnChange registers or replaces the invalidation callback fired on queue mutations.
func (q *QuietToastQueue) SetOnChange(fn func()) {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.onChange = fn
	q.mu.Unlock()
}

// Push enqueues a QuietToastItem (or updates an existing toast with the same non-empty ID)
// and returns its assigned ID.
func (q *QuietToastQueue) Push(item QuietToastItem) string {
	if q == nil {
		return ""
	}
	item.Message = strings.TrimSpace(item.Message)
	item.Description = strings.TrimSpace(item.Description)
	if item.Message == "" && item.Description != "" {
		item.Message = item.Description
		item.Description = ""
	}
	if item.Message == "" {
		return ""
	}
	if item.Kind == "" {
		item.Kind = QuietToastInfo
	}
	if item.Duration == 0 {
		item.Duration = QuietToastDefaultDuration
	}
	if !item.CreatedAt.IsZero() && item.ExpiresAt.IsZero() && item.Duration > 0 {
		item.ExpiresAt = item.CreatedAt.Add(item.Duration)
	}

	q.mu.Lock()
	if item.ID == "" {
		q.nextSeq++
		item.ID = fmt.Sprintf("quiet-toast-%d", q.nextSeq)
	}
	replaced := false
	for i := range q.items {
		if q.items[i].ID == item.ID {
			q.items[i] = item
			replaced = true
			break
		}
	}
	if !replaced {
		q.items = append(q.items, item)
	}
	cb := q.onChange
	q.mu.Unlock()

	if cb != nil {
		cb()
	}
	return item.ID
}

// Success enqueues a green-checkmark Quiet.md success capsule (e.g. "删除成功").
func (q *QuietToastQueue) Success(message string) string {
	return q.Push(QuietToastItem{
		Kind:    QuietToastSuccess,
		Message: message,
	})
}

// Error enqueues a Quiet.md error capsule.
func (q *QuietToastQueue) Error(message string) string {
	return q.Push(QuietToastItem{
		Kind:    QuietToastError,
		Message: message,
	})
}

// Info enqueues a Quiet.md informational capsule.
func (q *QuietToastQueue) Info(message string) string {
	return q.Push(QuietToastItem{
		Kind:    QuietToastInfo,
		Message: message,
	})
}

// Warning enqueues a Quiet.md warning capsule.
func (q *QuietToastQueue) Warning(message string) string {
	return q.Push(QuietToastItem{
		Kind:    QuietToastWarning,
		Message: message,
	})
}

// SuccessWithUndo enqueues a success capsule accompanied by a quiet "撤销" action button.
func (q *QuietToastQueue) SuccessWithUndo(message string, onUndo func()) string {
	return q.Push(QuietToastItem{
		Kind:        QuietToastSuccess,
		Message:     message,
		ActionLabel: "撤销",
		OnAction:    onUndo,
	})
}

// PushFeedback converts a lobe-mygo feedback.ToastProps into a Quiet.md capsule toast.
func (q *QuietToastQueue) PushFeedback(p feedback.ToastProps) string {
	kind := QuietToastInfo
	switch p.Type {
	case feedback.ToastSuccess:
		kind = QuietToastSuccess
	case feedback.ToastError:
		kind = QuietToastError
	case feedback.ToastWarning:
		kind = QuietToastWarning
	}
	return q.Push(QuietToastItem{
		ID:          p.ID,
		Kind:        kind,
		Message:     p.Title,
		Description: p.Description,
		ActionLabel: p.Action,
		OnAction:    p.OnAction,
		Duration:    p.Timeout,
	})
}

// Dismiss immediately removes the toast with id and returns true if one was removed.
func (q *QuietToastQueue) Dismiss(id string) bool {
	if q == nil || id == "" {
		return false
	}
	q.mu.Lock()
	removed := false
	for i := range q.items {
		if q.items[i].ID == id {
			q.items = append(q.items[:i], q.items[i+1:]...)
			delete(q.hoveredIDs, id)
			removed = true
			break
		}
	}
	cb := q.onChange
	q.mu.Unlock()

	if removed && cb != nil {
		cb()
	}
	return removed
}

// Clear removes all active toasts from the queue.
func (q *QuietToastQueue) Clear() {
	if q == nil {
		return
	}
	q.mu.Lock()
	hadItems := len(q.items) > 0
	q.items = nil
	clear(q.hoveredIDs)
	cb := q.onChange
	q.mu.Unlock()

	if hadItems && cb != nil {
		cb()
	}
}

// Len returns the number of currently queued toasts.
func (q *QuietToastQueue) Len() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	n := len(q.items)
	q.mu.Unlock()
	return n
}

// Snapshot returns a copy of all currently queued toasts without mutating timestamps.
func (q *QuietToastQueue) Snapshot() []QuietToastItem {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	out := make([]QuietToastItem, len(q.items))
	copy(out, q.items)
	q.mu.Unlock()
	return out
}

// syncAt stamps newly-visible items with now, pauses expiration on hovered items,
// prunes expired items, and returns the slice of items currently visible (newest first).
func (q *QuietToastQueue) syncAt(now time.Time) []QuietToastItem {
	q.mu.Lock()
	defer q.mu.Unlock()

	var frameDelta time.Duration
	if !q.lastFrameAt.IsZero() && now.After(q.lastFrameAt) {
		frameDelta = now.Sub(q.lastFrameAt)
	}
	q.lastFrameAt = now

	kept := q.items[:0]
	for i := range q.items {
		it := q.items[i]
		if it.CreatedAt.IsZero() {
			it.CreatedAt = now
			if it.Duration > 0 {
				it.ExpiresAt = now.Add(it.Duration)
			}
		} else if q.hoveredIDs[it.ID] && !it.ExpiresAt.IsZero() && frameDelta > 0 {
			// Pause countdown while the pointer rests over the capsule (e.g. clicking "撤销").
			it.ExpiresAt = it.ExpiresAt.Add(frameDelta)
		}
		if !it.ExpiresAt.IsZero() && !now.Before(it.ExpiresAt) {
			delete(q.hoveredIDs, it.ID)
			continue
		}
		kept = append(kept, it)
	}
	q.items = kept

	if len(q.items) == 0 {
		return nil
	}
	start := 0
	if len(q.items) > QuietToastMaxVisible {
		start = len(q.items) - QuietToastMaxVisible
	}
	visible := make([]QuietToastItem, 0, len(q.items)-start)
	// Newest toast appears first (topmost centered directly at Top: 52).
	for i := len(q.items) - 1; i >= start; i-- {
		visible = append(visible, q.items[i])
	}
	return visible
}

func (q *QuietToastQueue) setHovered(hovered map[string]bool) {
	q.mu.Lock()
	clear(q.hoveredIDs)
	for id, h := range hovered {
		if h {
			q.hoveredIDs[id] = true
		}
	}
	q.mu.Unlock()
}

// QuietToastHost is an ergonomic alias for RenderQuietToastHost.
// An optional leftOffset shifts the horizontal centering band past a visible left sidebar.
func QuietToastHost(c *ui.Context, pal theme.Palette, q *QuietToastQueue, leftOffset ...float32) {
	RenderQuietToastHost(c, pal, q, leftOffset...)
}

// RenderQuietToastHost renders active Quiet.md floating capsule toasts centered at the top
// of the active content pane (Top: 52, directly beneath the search bar) via ui.Overlay.
// An optional leftOffset shifts the horizontal centering band past a visible left sidebar.
// Empty areas around the capsules pass pointer events through to the workspace beneath.
func RenderQuietToastHost(c *ui.Context, pal theme.Palette, q *QuietToastQueue, leftOffset ...float32) {
	if c == nil || q == nil {
		return
	}
	now := c.Now()
	visible := q.syncAt(now)
	if len(visible) == 0 {
		return
	}

	var offsetLeft float32
	if len(leftOffset) > 0 && leftOffset[0] > 0 {
		offsetLeft = leftOffset[0]
	}

	reduceMotion := c.Preferences().ReduceMotion
	hoveredNow := make(map[string]bool, len(visible))
	var (
		needAnimFrame bool
		nextWake      time.Duration
		dismissIDs    []string
		pendingAction func()
	)

	ui.Overlay(c, func() {
		ui.Column(c).
			Key("quiet-toast-host").
			Absolute().
			Top(QuietToastTopOffset).
			Left(offsetLeft).
			Right(0).
			AlignItems(ui.Center).
			Gap(theme.SpacingSM).
			PassThrough().
			Children(func() {
				for _, item := range visible {
					opacity, translateY, anim, wake := quietToastFrameMotion(item, now, reduceMotion)
					if anim {
						needAnimFrame = true
					}
					if wake > 0 && (nextWake == 0 || wake < nextWake) {
						nextWake = wake
					}

					hovered, clickedAction := renderQuietToastCapsule(c, pal, item, opacity, translateY)
					if hovered {
						hoveredNow[item.ID] = true
					}
					if clickedAction {
						dismissIDs = append(dismissIDs, item.ID)
						if item.OnAction != nil {
							fn := item.OnAction
							pendingAction = fn
						}
					}
				}
			})
	})

	q.setHovered(hoveredNow)

	for _, id := range dismissIDs {
		q.Dismiss(id)
	}
	if pendingAction != nil {
		pendingAction()
	}

	if needAnimFrame {
		c.AnimationFrame()
	} else if nextWake > 0 {
		c.After(nextWake)
	}
}

func quietToastFrameMotion(item QuietToastItem, now time.Time, reduceMotion bool) (opacity float32, translateY float32, needAnim bool, nextWake time.Duration) {
	opacity = 1
	translateY = 0

	if !reduceMotion && !item.CreatedAt.IsZero() {
		elapsed := now.Sub(item.CreatedAt)
		if elapsed >= 0 && elapsed < QuietToastEnterDuration {
			t := float32(elapsed) / float32(QuietToastEnterDuration)
			eased := 1 - (1-t)*(1-t)*(1-t)
			opacity = eased
			translateY = -6 * (1 - eased)
			needAnim = true
		}
	}

	if !item.ExpiresAt.IsZero() {
		remaining := item.ExpiresAt.Sub(now)
		if remaining <= 0 {
			return 0, 0, true, 0
		}
		if reduceMotion {
			nextWake = remaining
		} else if remaining < QuietToastFadeDuration {
			t := float32(remaining) / float32(QuietToastFadeDuration)
			if t < 0 {
				t = 0
			}
			if t > 1 {
				t = 1
			}
			fade := t * t * (3 - 2*t)
			if fade < opacity {
				opacity = fade
			}
			needAnim = true
		} else {
			waitUntilFade := remaining - QuietToastFadeDuration
			if waitUntilFade <= 0 {
				waitUntilFade = time.Millisecond
			}
			nextWake = waitUntilFade
		}
	}

	return opacity, translateY, needAnim, nextWake
}

func renderQuietToastCapsule(
	c *ui.Context,
	pal theme.Palette,
	item QuietToastItem,
	opacity float32,
	translateY float32,
) (hovered bool, actionClicked bool) {
	rim := ui.RGBA(255, 255, 255, 0.12)
	if !pal.Dark {
		rim = ui.RGBA(255, 255, 255, 0.14)
	}

	padRight := float32(14)
	if item.ActionLabel != "" {
		padRight = 10
	}

	capsule := ui.Row(c).
		Key("quiet-toast-capsule-" + item.ID).
		MinHeight(34).
		MaxWidth(460).
		Padding(7, padRight, 7, 12).
		Gap(8).
		AlignItems(ui.Center).
		Radius(theme.RadiusToast).
		Background(pal.ToastBg).
		Border(theme.BorderHairline, rim).
		Opacity(opacity)

	pal.ApplyFloatingShadow(capsule)
	if translateY != 0 {
		capsule.Translate(0, translateY)
	}

	hovered = capsule.Hovered()

	capsule.Children(func() {
		renderQuietToastBadge(c, pal, item.Kind)

		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, item.Message).
				FontSize(13).
				FontWeight(500).
				TextColor(pal.ToastText).
				SingleLine()

			if item.Description != "" {
				ui.Text(c, item.Description).
					FontSize(12).
					TextColor(pal.ToastText.Alpha(0.70)).
					SingleLine()
			}
		})

		if item.ActionLabel != "" {
			ui.Box(c).Size(theme.BorderHairline, 13).Background(ui.RGBA(255, 255, 255, 0.16)).Shrink(0)

			actBtn := ui.ButtonBase(c.Key("quiet-toast-act-" + item.ID)).
				Label(item.ActionLabel).
				Height(22).
				PaddingX(8).
				Radius(theme.RadiusToast).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Shrink(0)

			switch {
			case actBtn.Pressed():
				actBtn.Background(ui.RGBA(255, 255, 255, 0.18))
			case actBtn.Hovered():
				actBtn.Background(ui.RGBA(255, 255, 255, 0.11))
			default:
				actBtn.Background(ui.Transparent)
			}

			actBtn.Children(func() {
				ui.Text(c, item.ActionLabel).
					FontSize(12.5).
					FontWeight(500).
					TextColor(pal.ToastInfo).
					SingleLine()
			})

			if actBtn.Clicked() {
				actionClicked = true
			}
		}
	})

	return hovered, actionClicked
}

func renderQuietToastBadge(c *ui.Context, pal theme.Palette, kind QuietToastKind) {
	dotBg, glyph, glyphColor := quietToastBadgeStyle(pal, kind)
	ui.Row(c).
		Size(16, 16).
		Radius(8).
		Background(dotBg).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Icon(c, glyph).FontSize(10.5).TextColor(glyphColor)
		})
}

func quietToastBadgeStyle(pal theme.Palette, kind QuietToastKind) (dotBg ui.Color, glyph *ui.SVG, glyphColor ui.Color) {
	switch kind {
	case QuietToastSuccess:
		return pal.ToastSuccess, lucide.Check(), ui.Hex("#ffffff")
	case QuietToastError:
		return pal.ToastError, lucide.X(), ui.Hex("#ffffff")
	case QuietToastWarning:
		return pal.Warning, lucide.TriangleAlert(), ui.Hex("#1c1c1c")
	default:
		return pal.ToastInfo, lucide.Info(), ui.Hex("#ffffff")
	}
}

package design

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Canonical calm-motion timing tiers across Mote.
// Durations are intentionally restrained and zero-overshoot ("不要喧宾夺主")
// so interactions feel fluid and physical without ever slowing down reading or writing.
const (
	MotionMicro         = 100 * time.Millisecond
	MotionCardHover     = 120 * time.Millisecond
	MotionRouteFade     = 120 * time.Millisecond
	MotionOverlayIn     = 140 * time.Millisecond
	MotionOverlayOut    = 100 * time.Millisecond
	MotionDisclosure    = 200 * time.Millisecond
	MotionDisclosureOut = 170 * time.Millisecond
	MotionPanelIn       = 200 * time.Millisecond
	MotionPanelOut      = 150 * time.Millisecond
	MotionSmoothScroll  = 180 * time.Millisecond
)

var (
	// AnimMicro eases micro-control properties over 100ms with zero bounce.
	AnimMicro = ui.Animation{Duration: MotionMicro, Ease: ui.EaseOut}

	// AnimDisclosure eases inline disclosures and chevron rotations smoothly over 200ms.
	AnimDisclosure = ui.Animation{Duration: MotionDisclosure, Ease: ui.EaseOut}

	// AnimDisclosureOut eases closing disclosures smoothly over 170ms.
	AnimDisclosureOut = ui.Animation{Duration: MotionDisclosureOut, Ease: ui.EaseOut}

	// AnimIndicator glides active segmented pills and tab underlines with a critically damped spring.
	AnimIndicator = ui.Animation{Spring: ui.SpringOptions{Duration: 160 * time.Millisecond, Bounce: 0}}

	// AnimPanel drives structural panels (sidebar collapse, drawers, side-peek width, batch bars)
	// with a critically damped spring that preserves velocity if reversed mid-flight.
	AnimPanel = ui.Animation{Spring: ui.SpringOptions{Duration: MotionPanelIn, Bounce: 0}}

	// AnimSmoothScroll glides programmatic scroll-to-block / TOC / comment jumps.
	AnimSmoothScroll = ui.Animation{Duration: MotionSmoothScroll, Ease: ui.EaseOut}
)

type indicatorMatchKey struct {
	scope string
}

// WithMotion returns an instant transition (Duration: -1, ExitDuration: -1) when
// system ReduceMotion or frame Instant mode is active, settling all enter, exit,
// opacity, color, and geometry changes on the first frame.
func WithMotion(c *ui.Context, t ui.ElementTransition) ui.ElementTransition {
	if c != nil && (c.Preferences().ReduceMotion || c.Instant()) {
		return ui.ElementTransition{Duration: -1, ExitDuration: -1}
	}
	return t
}

// TransitionColors smoothly transitions background and border colors on interactive controls
// without animating layout position or size.
func TransitionColors() ui.ElementTransition {
	return ui.ElementTransition{
		Duration: MotionMicro,
		Ease:     ui.EaseOut,
		Colors:   true,
	}
}

// TransitionOpacity smoothly fades an element in and out (and transitions its colors)
// when mounted/unmounted inside a reserved layout slot for 0pt reflow.
func TransitionOpacity() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     MotionMicro,
		ExitDuration: MotionMicro,
		Ease:         ui.EaseOut,
		Colors:       true,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// AnimateOpacity smoothly interpolates el's opacity toward target over AnimMicro
// when motion is enabled, or snaps immediately under ReduceMotion / Instant.
// Use on keyed elements whose layout slot is permanently reserved (0pt reflow).
func AnimateOpacity(c *ui.Context, el ui.Element, target float32) ui.Element {
	if c != nil && !c.Preferences().ReduceMotion && !c.Instant() {
		target = el.AnimateTo("opacity", target, AnimMicro)
	}
	return el.Opacity(target)
}

// Disclosure renders a smoothly expanding/collapsing vertical container whose REAL
// layout height animates between 0 and its intrinsic content height before layout,
// so all siblings below, ancestor containers, and scrollbars glide in 100% lockstep
// with zero teleporting and zero exit-ghost text overlap.
//
// When closed at rest (open == false and animation settled), fn is not called and
// the host collapses to Height(0). Put vertical spacing inside fn (or wrap inside
// a Gap(0) container) so closed disclosures add 0pt to sibling spacing.
func Disclosure(c *ui.Context, key string, open bool, fn func()) ui.Element {
	host := ui.Column(c).Key(key).FillWidth().Shrink(0)
	lastH := ui.Local(host, "lastH", func() float32 { return 0 })
	target := float32(0)
	if open {
		target = 1
	}
	p := target
	if c != nil && !c.Preferences().ReduceMotion && !c.Instant() {
		anim := AnimDisclosure
		if !open {
			anim = AnimDisclosureOut
		}
		p = host.AnimateTo("disclosure", target, anim)
	}
	if !open && p <= 0.001 {
		host.Height(0)
		return host
	}
	var inner ui.Element
	host.Children(func() {
		inner = ui.Column(c).Key(key + ":inner").FillWidth().Shrink(0)
		inner.Children(fn)
	})
	innerH := inner.LayoutBounds().H
	if innerH <= 0 {
		innerH = inner.Bounds().H
	}
	if open && innerH > 0 {
		*lastH = innerH
	}
	h := innerH
	if !open && *lastH > h {
		h = *lastH
	}
	if p < 1 || !open {
		host.ClipY().Height(p * h)
		inner.Opacity(min(1, p*1.65))
		if !open {
			host.IgnoreInput(true)
		}
	}
	return host
}

// HorizontalDisclosure smoothly animates a docked horizontal side panel's real layout
// width between 0 and width using AnimPanel so adjacent flexible panes (e.g. editor canvas)
// resize in exact 1:1 lockstep with zero gap and zero ghost overlap.
func HorizontalDisclosure(c *ui.Context, key string, open bool, width float32, fn func()) ui.Element {
	host := ui.Box(c).Key(key).FillHeight().Shrink(0)
	target := float32(0)
	if open {
		target = 1
	}
	p := target
	if c != nil && !c.Preferences().ReduceMotion && !c.Instant() {
		p = host.AnimateTo("hdisclosure", target, AnimPanel)
	}
	if !open && p <= 0.001 {
		host.Width(0)
		return host
	}
	var inner ui.Element
	host.Children(func() {
		inner = ui.Box(c).Key(key + ":inner").Width(width).FillHeight().Shrink(0)
		inner.Children(fn)
	})
	if p < 1 {
		host.ClipX().Width(p * width)
		inner.Opacity(min(1, p*1.65))
		if !open {
			host.IgnoreInput(true)
		}
	} else {
		host.Width(width)
	}
	return host
}

// TransitionPanelCollapse expands and collapses docked side-panel disclosures in lockstep
// with AnimPanel (e.g. Side-Peek Details toggle) so adjacent panes never wobble.
func TransitionPanelCollapse() ui.ElementTransition {
	return ui.ElementTransition{
		Animation: &AnimPanel,
		Colors:    true,
		Enter:     &ui.Motion{Collapse: true, Opacity: 0},
		Exit:      &ui.Motion{Collapse: true, Opacity: 0},
	}
}

// TransitionCardHover smoothly transitions resting-to-hovered card border, fill, and elevation shadow.
func TransitionCardHover() ui.ElementTransition {
	return ui.ElementTransition{
		Duration: MotionCardHover,
		Ease:     ui.EaseOut,
		Colors:   true,
		Shadows:  true,
	}
}

// TransitionPopover animates anchored menus and popovers with subtle directional micro-offset,
// 0.97 -> 1.0 scale, and a crisp non-blocking out-of-flow exit ghost.
// Position and Size are intentionally omitted so live typing / anchor tracking stays 0ms locked.
func TransitionPopover() ui.ElementTransition {
	return TransitionPopoverDirectional(false)
}

// TransitionPopoverDirectional animates anchored popovers placed either below (above == false,
// sliding gently down from Y:-4) or above their anchor (above == true, sliding gently up from Y:+4).
func TransitionPopoverDirectional(above bool) ui.ElementTransition {
	enterY := float32(-4)
	exitY := float32(-3)
	if above {
		enterY = 4
		exitY = 3
	}
	return ui.ElementTransition{
		Duration:     MotionOverlayIn,
		ExitDuration: MotionOverlayOut,
		Ease:         ui.EaseOut,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{Y: enterY, Scale: 0.97, Opacity: 0},
		Exit:         &ui.Motion{Y: exitY, Scale: 0.98, Opacity: 0},
	}
}

// TransitionFloatingToolbar animates floating selection / canvas toolbars.
func TransitionFloatingToolbar() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     130 * time.Millisecond,
		ExitDuration: 95 * time.Millisecond,
		Ease:         ui.EaseOut,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{Y: 4, Scale: 0.97, Opacity: 0, Flip: true},
		Exit:         &ui.Motion{Y: 3, Scale: 0.98, Opacity: 0, Flip: true},
	}
}

// TransitionScrim fades modal backdrops in and out smoothly without blocking clicks once dismissed.
func TransitionScrim() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     MotionOverlayIn,
		ExitDuration: MotionOverlayOut,
		Ease:         ui.EaseOut,
		Colors:       true,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// TransitionDialogCard settles modal dialog cards from a subtle 0.97 scale and 6pt vertical offset.
func TransitionDialogCard() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     150 * time.Millisecond,
		ExitDuration: 110 * time.Millisecond,
		Ease:         ui.EaseOut,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{Y: 6, Scale: 0.97, Opacity: 0},
		Exit:         &ui.Motion{Y: 4, Scale: 0.98, Opacity: 0},
	}
}

// TransitionCollapse expands and collapses vertical or horizontal disclosures while keeping
// inner layout intact and clipped only during the transition.
func TransitionCollapse() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     MotionDisclosure,
		ExitDuration: MotionDisclosureOut,
		Ease:         ui.EaseOut,
		Colors:       true,
		Enter:        &ui.Motion{Collapse: true, Opacity: 0},
		Exit:         &ui.Motion{Collapse: true, Opacity: 0},
	}
}

// TransitionDrawerRight slides right-docked drawers (Comments, Version History, Side-Peek)
// horizontally from the trailing edge and smoothly animates width + X position in lockstep
// (e.g. Side-Peek Details toggle) so the trailing edge stays flush at Right(10).
func TransitionDrawerRight() ui.ElementTransition {
	return ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: MotionPanelOut,
		ExitEase:     ui.EaseOut,
		Position:     true,
		Width:        true,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{XPercent: 100, Opacity: 0},
		Exit:         &ui.Motion{XPercent: 100, Opacity: 0},
	}
}

// TransitionBatchBar slides floating multi-select action bars up from the bottom edge.
func TransitionBatchBar() ui.ElementTransition {
	return ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{Y: 14, Scale: 0.97, Opacity: 0},
		Exit:         &ui.Motion{Y: 12, Scale: 0.98, Opacity: 0},
	}
}

// TransitionRouteFade applies a soft, zero-blank-frame opacity + 3pt settle on coarse route
// and view-mode switches. Starting at Opacity 0.55 guarantees Frame 0 immediately paints crisp
// visible content (never flashing a blank canvas) while easing softly into 100%.
func TransitionRouteFade() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     MotionRouteFade,
		ExitDuration: -1,
		Ease:         ui.EaseOut,
		Colors:       true,
		Enter:        &ui.Motion{Opacity: 0.55, Y: 3},
	}
}

// TransitionOnboardingStep crossfades onboarding steps with a subtle directional horizontal cue.
func TransitionOnboardingStep(forward bool) ui.ElementTransition {
	dx := float32(14)
	if !forward {
		dx = -14
	}
	return ui.ElementTransition{
		Duration:     160 * time.Millisecond,
		ExitDuration: -1,
		Ease:         ui.EaseOut,
		Enter:        &ui.Motion{X: dx, Opacity: 0},
	}
}

// TransitionMatchedIndicator creates a matched-geometry sliding pill / tab bar underline transition
// scoped strictly to scope so separate tab groups never cross-match.
func TransitionMatchedIndicator(scope string) ui.ElementTransition {
	return ui.ElementTransition{
		Animation:    &AnimIndicator,
		ExitDuration: -1,
		Position:     true,
		Size:         true,
		Colors:       true,
		Shadows:      true,
		Match:        indicatorMatchKey{scope: scope},
	}
}

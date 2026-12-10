package design

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Canonical Apple Liquid Glass motion timing tiers across Mote.
// Tuned after macOS Tahoe / SwiftUI springs: lively, continuous, and velocity-preserving
// on interruption, while collapsing instantaneously under ReduceMotion / Instant.
const (
	MotionMicro         = 130 * time.Millisecond
	MotionCardHover     = 180 * time.Millisecond
	MotionRouteFade     = 90 * time.Millisecond
	MotionOverlayIn     = 220 * time.Millisecond
	MotionOverlayOut    = 130 * time.Millisecond
	MotionDisclosure    = 260 * time.Millisecond
	MotionDisclosureOut = 190 * time.Millisecond
	MotionPanelIn       = 300 * time.Millisecond
	MotionPanelOut      = 190 * time.Millisecond
	MotionSmoothScroll  = 220 * time.Millisecond
)

var (
	// AnimMicro eases micro-control properties briskly with fluid deceleration.
	AnimMicro = ui.Animation{Duration: MotionMicro, Ease: ui.EaseOut}

	// AnimDisclosure drives chevron rotations and optical accents with a soft organic spring.
	AnimDisclosure = ui.Animation{Spring: ui.SpringOptions{Duration: MotionDisclosure, Bounce: 0.06}}

	// AnimDisclosureLayout drives real vertical disclosure heights with a critically damped
	// spring (zero overshoot) so sibling layout settles cleanly without flickering ClipY.
	AnimDisclosureLayout = ui.Animation{Spring: ui.SpringOptions{Duration: MotionDisclosure, Bounce: 0}}

	// AnimDisclosureOut settles closing disclosures swiftly without distracting bounce.
	AnimDisclosureOut = ui.Animation{Duration: MotionDisclosureOut, Ease: ui.EaseOut}

	// AnimIndicator glides active segmented glass bubbles with fluid, rubbery macOS Tahoe bounce.
	AnimIndicator = ui.Animation{Spring: ui.SpringOptions{Duration: 290 * time.Millisecond, Bounce: 0.24}}

	// AnimCardLift lifts hovered Liquid Glass cards with tactile spring buoyancy.
	AnimCardLift = ui.Animation{Spring: ui.SpringOptions{Duration: 270 * time.Millisecond, Bounce: 0.18}}

	// AnimPopover drives floating glass menus, submenus, and toolbars with a critically damped
	// spring (Bounce: 0) so overlays settle crisply without overshooting glyph raster-scale buckets.
	AnimPopover = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0}}

	// AnimDialog settles elevated modal Liquid Glass sheets with a critically damped spring
	// (Bounce: 0) so modal transitions never overshoot glyph raster-scale buckets.
	AnimDialog = ui.Animation{Spring: ui.SpringOptions{Duration: 290 * time.Millisecond, Bounce: 0}}

	// AnimPanel drives floating hover sidebar cards, glass drawers, and Side-Peek motion with a
	// critically damped velocity-preserving spring (Bounce: 0) so scaled callers never overshoot
	// 1.00434x and re-rasterize glyphs mid-spring.
	AnimPanel = ui.Animation{Spring: ui.SpringOptions{Duration: MotionPanelIn, Bounce: 0}}

	// AnimLayout drives pre-layout split-pane widths, heights, and padding (docked sidebar,
	// topbar inset/slots, Side-Peek width, drawer margin padding, batch-mode insets) using a
	// critically damped spring (Bounce: 0) so boxes never overshoot negative or flicker clipping.
	AnimLayout = ui.Animation{Spring: ui.SpringOptions{Duration: MotionPanelIn, Bounce: 0}}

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
		anim := AnimDisclosureLayout
		if !open {
			anim = AnimDisclosureOut
		}
		p = max(0, min(1, host.AnimateTo("disclosure", target, anim)))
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
		p = max(0, min(1, host.AnimateTo("hdisclosure", target, AnimLayout)))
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
// with AnimLayout (e.g. Side-Peek Details toggle) so adjacent panes never wobble.
func TransitionPanelCollapse() ui.ElementTransition {
	return ui.ElementTransition{
		Animation: &AnimLayout,
		Colors:    true,
		Enter:     &ui.Motion{Collapse: true, Opacity: 0},
		Exit:      &ui.Motion{Collapse: true, Opacity: 0},
	}
}

// TransitionCardHover smoothly transitions resting-to-hovered card border, fill, and elevation shadow.
// Pair with AnimateTo(..., AnimCardLift) when applying Translate/Scale lift transforms.
func TransitionCardHover() ui.ElementTransition {
	return ui.ElementTransition{
		Animation: &AnimCardLift,
		Colors:    true,
		Shadows:   true,
	}
}

// TransitionPopover animates anchored menus and popovers with a pure vertical micro-translate,
// opacity fade, and crisp non-blocking out-of-flow exit ghost. Scale is omitted so clipped
// overlay containers (e.g. ui.Scroll) stay off mygo's CPU ClipMask + glyph re-raster paths.
// Position and Size are intentionally omitted so live typing / anchor tracking stays 0ms locked.
func TransitionPopover() ui.ElementTransition {
	return TransitionPopoverDirectional(false)
}

// TransitionPopoverDirectional animates anchored popovers placed either below (above == false,
// sliding gently down from Y:-6) or above their anchor (above == true, sliding gently up from Y:+6)
// using pure translation and opacity without scale transforms.
func TransitionPopoverDirectional(above bool) ui.ElementTransition {
	enterY := float32(-6)
	exitY := float32(-4)
	if above {
		enterY = 6
		exitY = 4
	}
	return ui.ElementTransition{
		Animation:    &AnimPopover,
		ExitDuration: MotionOverlayOut,
		ExitEase:     ui.EaseOut,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{Y: enterY, Opacity: 0},
		Exit:         &ui.Motion{Y: exitY, Opacity: 0},
	}
}

// TransitionFloatingToolbar animates floating selection / canvas Liquid Glass toolbars using pure
// vertical translation and opacity (no scale transform, avoiding CPU clip-mask stalls).
func TransitionFloatingToolbar() ui.ElementTransition {
	return ui.ElementTransition{
		Animation:    &AnimPopover,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{Y: 6, Opacity: 0, Flip: true},
		Exit:         &ui.Motion{Y: 4, Opacity: 0, Flip: true},
	}
}

// TransitionScrim fades modal dim backdrops in and out smoothly without blocking clicks once dismissed.
func TransitionScrim() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     180 * time.Millisecond,
		ExitDuration: MotionOverlayOut,
		Ease:         ui.EaseOut,
		Colors:       true,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// TransitionDialogCard elevates modal Liquid Glass sheets smoothly using pure vertical translation
// and opacity with critically damped spring physics (no scale transform).
func TransitionDialogCard() ui.ElementTransition {
	return ui.ElementTransition{
		Animation:    &AnimDialog,
		ExitDuration: 135 * time.Millisecond,
		ExitEase:     ui.EaseOut,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{Y: 10, Opacity: 0},
		Exit:         &ui.Motion{Y: 6, Opacity: 0},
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
// horizontally from the trailing edge (XPercent: 100). Both Position and Width are intentionally
// omitted so right-anchored split drawer width expansions (e.g. Side-Peek Details toggle) are
// driven solely by AnimLayout with the trailing edge staying locked flush (zero dual-spring drift).
func TransitionDrawerRight() ui.ElementTransition {
	return ui.ElementTransition{
		Animation:    &AnimPanel,
		ExitDuration: MotionPanelOut,
		ExitEase:     ui.EaseOut,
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

// TransitionRouteFade returns an instant no-op transition so coarse route and view-mode switches
// do not fade the full viewport through a transient offscreen compositing canvas on frame 1.
func TransitionRouteFade() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     -1,
		ExitDuration: -1,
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

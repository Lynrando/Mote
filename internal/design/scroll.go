package design

import (
	"runtime"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// Mote scrollbar geometry and tone constants.
const (
	ScrollThumb float32 = 6
	ScrollPad   float32 = 2
	ScrollBarW  float32 = 10
	ScrollMin   float32 = 24
	ScrollLane  float32 = ScrollPad + ScrollThumb // 8
	ScrollGap   float32 = 4

	ScrollToneRest  float32 = 0
	ScrollToneHover float32 = 0.5
	ScrollToneHeld  float32 = 1
)

// ScrollWindowR is the platform window corner inset in DIPs (18 on macOS, 8 on Windows, 0 elsewhere).
var ScrollWindowR = func() float32 {
	switch runtime.GOOS {
	case "darwin":
		return 18
	case "windows":
		return 8
	default:
		return 0
	}
}()

// ScrollEndsFor returns how far the scrollbar thumb keeps from the top and bottom
// edges inside a surface with corner radius r (r + ScrollPad when rounded, else ScrollPad).
func ScrollEndsFor(r float32) float32 {
	if r > 0 {
		return r + ScrollPad
	}
	return ScrollPad
}

// ScrollRoomFor returns the extra right padding needed beyond inset so interactive
// content stays ScrollGap clear of the scrollbar lane.
func ScrollRoomFor(inset float32) float32 {
	room := ScrollLane + ScrollGap - inset
	if room < 0 {
		return 0
	}
	return room
}

// ScrollThumbTone computes the translucent scrollbar thumb color for tone in [0, 1]
// (0 = rest, 0.5 = hover, 1 = held/drag) and opacity alpha in [0, 1].
// Both Light and Dark modes use translucent ColorForeground so scrollbars share identical
// perceived contrast across white paper, frosted sky-blue Glass sidebars, Minimal stone
// sidebars, cards, and drawers.
func ScrollThumbTone(tone, alpha float32) ui.Color {
	if tone < 0 {
		tone = 0
	} else if tone > 1 {
		tone = 1
	}
	if alpha < 0 {
		alpha = 0
	} else if alpha > 1 {
		alpha = 1
	}
	if theme.Dark() {
		return Alpha(ColorForeground(), (0.16+0.26*tone)*alpha)
	}
	return Alpha(ColorForeground(), (0.14+0.28*tone)*alpha)
}

// ScrollSolidTone returns an opaque thumb color composited over ColorBackground
// (for scrollbars drawn over media/pictures) scaled by alpha.
func ScrollSolidTone(tone, alpha float32) ui.Color {
	c := ScrollThumbTone(tone, 1).Over(ColorBackground())
	c.A = 255
	return Alpha(c, alpha)
}

// ScrollbarStyle builds MyGo's native ui.ScrollbarStyle matching Mote's
// trackless 7pt pill thumb inside a 10pt hit lane.
func ScrollbarStyle(cornerRadius float32) ui.ScrollbarStyle {
	_ = cornerRadius // end clearance is applied via ScrollbarInsets in ApplyScrollbar
	return ui.ScrollbarStyle{
		TrackWidth: ScrollBarW,
		ThumbWidth: ScrollThumb,
		Radius:     ScrollThumb / 2,
		Flush:      true,
		MinLength:  ScrollMin,
		Track:      ui.Color{},
		Thumb:      ScrollThumbTone(ScrollToneRest, 1),
		Hover:      ScrollThumbTone(ScrollToneHover, 1),
		Active:     ScrollThumbTone(ScrollToneHeld, 1),
	}
}

// ApplyScrollbar configures a MyGo scroll container (ui.Scroll, ui.List, ui.TextAreaBase, etc.)
// with Mote's trackless, corner-respecting scrollbar style and insets.
func ApplyScrollbar(el ui.Element, cornerRadius float32) ui.Element {
	ends := ScrollEndsFor(cornerRadius)
	return el.
		ScrollbarStyle(ScrollbarStyle(cornerRadius)).
		ScrollbarInsets(ends, ScrollPad, ends, ScrollPad)
}

// ApplyScrollbarCorners configures a scroll container with independent top-right
// and bottom-right corner radii (e.g. a pane meeting ScrollWindowR at the bottom).
func ApplyScrollbarCorners(el ui.Element, topR, bottomR float32) ui.Element {
	return el.
		ScrollbarStyle(ScrollbarStyle(topR)).
		ScrollbarInsets(ScrollEndsFor(topR), ScrollPad, ScrollEndsFor(bottomR), ScrollPad)
}

// ApplyThemeScrollbar installs Mote's unified scrollbar style on the active ui.Context theme
// so every scroll container (including nested text areas and horizontal scrollers) shares the
// same thumb width, radius, and translucent contrast by default.
func ApplyThemeScrollbar(c *ui.Context) {
	if c == nil {
		return
	}
	if t := c.Theme(); t != nil {
		t.ScrollbarStyle = ScrollbarStyle(0)
	}
}

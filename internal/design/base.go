package design

import (
	"math"
	"strings"
	"sync"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

var (
	raisedMu    sync.RWMutex
	raisedDepth int
)

// InRaised executes fn with raised-surface awareness active (Card, Popover,
// Dialog, Toolbar). In dark mode, Ghost Buttons and Toggles inside a raised
// surface automatically step up to ColorAccentHover / ColorAccent instead of
// disappearing into #262626. Re-entrant and panic-safe.
func InRaised(fn func()) {
	raisedMu.Lock()
	raisedDepth++
	raisedMu.Unlock()
	defer func() {
		raisedMu.Lock()
		if raisedDepth > 0 {
			raisedDepth--
		}
		raisedMu.Unlock()
	}()
	if fn != nil {
		fn()
	}
}

// IsRaised reports whether the current layout pass sits inside a raised surface.
func IsRaised() bool {
	raisedMu.RLock()
	defer raisedMu.RUnlock()
	return raisedDepth > 0
}

// Icon renders an embedded ISC Lucide icon (canonical or Quiet.md alias) at
// size×size DIPs tinted with col via stroke="currentColor".
func Icon(c *ui.Context, name string, size float32, col ui.Color) ui.Element {
	svg := assets.MustIcon(name)
	return ui.Icon(c, svg).Size(size, size).TextColor(col).Shrink(0)
}

// Tooltip renders Quiet.md's shadcn tooltip pill (dark-on-light / light-on-dark:
// foreground fill under background text, TipR=10, TipPx=12, TipPy=6, TextXS=12).
// Explicit '\n' lines are laid out vertically without wrapping.
func Tooltip(c *ui.Context, text string) ui.Element {
	g := GeoOf()
	lines := strings.Split(text, "\n")
	return ui.Column(c).
		Padding(g.TipPy, g.TipPx).
		Radius(g.TipR).
		Background(ColorForeground()).
		TextColor(ColorBackground()).
		FontSize(TextXS).
		FixedLineHeight(TextXSLine).
		Font(theme.UIFamily()).
		Shrink(0).
		Children(func() {
			for _, line := range lines {
				ui.Text(c, line).
					SingleLine().
					TextColor(ColorBackground()).
					FontSize(TextXS).
					FixedLineHeight(TextXSLine).
					Font(theme.UIFamily())
			}
		})
}

// mixColor linearly blends straight-alpha RGBA channels from a toward b by t in [0, 1].
func mixColor(a, b ui.Color, t float32) ui.Color {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	lerp := func(x, y uint8) uint8 {
		v := math.Round(float64(x) + (float64(y)-float64(x))*float64(t))
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	return ui.Color{
		R: lerp(a.R, b.R),
		G: lerp(a.G, b.G),
		B: lerp(a.B, b.B),
		A: lerp(a.A, b.A),
	}
}

package design

import (
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

const (
	// BadgeCloseSize is the circular hit-button diameter for closable badges (16×16).
	BadgeCloseSize float32 = 16
	// BadgeCloseIconSize is the centered Lucide "x" icon size inside the close pill.
	BadgeCloseIconSize float32 = 12
	// BadgeClosePadRight is the trailing capsule padding for closable badges so the
	// 16×16 close circle sits evenly inside the 24pt pill.
	BadgeClosePadRight float32 = 4
)

// Badge is a fluent builder for shadcn Badge / Mote option tags (h=24, pill, 12pt).
type Badge struct {
	id           string
	text         string
	bg           ui.Color
	fg           ui.Color
	secondary    bool
	outline      bool
	closable     bool
	hoverPreview bool
	maxWidth     float32
	onClick      func()
	onClose      func()
}

// raisedSubtlePillColors returns the lifted translucent fill and crisp hairline border used by
// secondary Badges and Kbd keycaps inside dark raised glass/opaque surfaces (popovers/dialogs/drawers).
func raisedSubtlePillColors() (bg, border ui.Color, borderW float32) {
	return theme.RGBF(255, 255, 255, 0.10), theme.RGBF(255, 255, 255, 0.14), 0.75
}

// NewBadge creates a secondary neutral badge (IsRaised-aware in dark mode).
func NewBadge(text string) *Badge {
	bg := ColorSecondary()
	if theme.Dark() && IsRaised() {
		bg, _, _ = raisedSubtlePillColors()
	}
	return &Badge{
		text:      text,
		bg:        bg,
		fg:        ColorSecondaryForeground(),
		secondary: true,
		maxWidth:  180,
	}
}

// PrimaryBadge creates a primary filled badge.
func PrimaryBadge(text string) *Badge {
	return ColoredBadge(text, ColorPrimary(), ColorPrimaryForeground())
}

// OutlineBadge creates a transparent bordered badge.
func OutlineBadge(text string) *Badge {
	b := ColoredBadge(text, ui.Transparent, ColorForeground())
	b.outline = true
	return b
}

// DestructiveBadge creates a soft-red destructive badge.
func DestructiveBadge(text string) *Badge {
	return ColoredBadge(text, ColorDestructiveSoft(), ColorDestructive())
}

// ChipBadge creates a badge in the idx-th option chip color (0..8; >=9 uses neutral).
func ChipBadge(text string, idx int) *Badge {
	bg, fg := ChipColors(idx)
	return ColoredBadge(text, bg, fg)
}

// ColoredBadge creates a badge with explicit fill and text colors.
func ColoredBadge(text string, bg, fg ui.Color) *Badge {
	return &Badge{
		text:     text,
		bg:       bg,
		fg:       fg,
		maxWidth: 180,
	}
}

func (b *Badge) ID(id string) *Badge         { b.id = id; return b }
func (b *Badge) Closable() *Badge            { b.closable = true; return b }
func (b *Badge) HoverPreview(on bool) *Badge { b.hoverPreview = on; return b }
func (b *Badge) MaxWidth(w float32) *Badge   { b.maxWidth = w; return b }
func (b *Badge) OnClick(fn func()) *Badge    { b.onClick = fn; return b }

// OnClose registers a dedicated callback for the trailing × button and marks
// the badge as closable. If OnClose is not set on a Closable badge, clicking ×
// falls back to OnClick.
func (b *Badge) OnClose(fn func()) *Badge {
	b.onClose = fn
	if fn != nil {
		b.closable = true
	}
	return b
}

// badgeCloseColors returns the circular hit-pill background and × icon tint
// for rest vs hovered state.
func badgeCloseColors(fg ui.Color, hovered bool) (bg, icon ui.Color) {
	if hovered {
		bgAlpha := float32(0.14)
		if theme.Dark() {
			bgAlpha = 0.18
		}
		return Alpha(fg, bgAlpha), fg
	}
	return ui.Transparent, Alpha(fg, 0.62)
}

// Render builds the Badge element.
func (b *Badge) Render(c *ui.Context) ui.Element {
	g := GeoOf()
	pl := g.BadgePx
	pr := g.BadgePx
	if b.closable {
		pr = BadgeClosePadRight
	}
	bg := b.bg
	borderW := float32(1)
	borderCol := ui.Transparent
	if b.outline {
		borderCol = ColorBorder()
	} else if b.secondary && theme.Dark() && IsRaised() {
		bg, borderCol, borderW = raisedSubtlePillColors()
	}

	kc := c
	if b.id != "" {
		kc = c.Key(b.id)
	}
	var el ui.Element
	if b.onClick != nil && !b.closable {
		el = ui.ButtonBase(kc).FocusRing(false).Cursor(ui.CursorPointer).OnClick(b.onClick)
	} else {
		el = ui.Row(kc)
		if b.onClick != nil {
			el.Cursor(ui.CursorPointer).OnClick(b.onClick)
		}
	}

	el.Height(g.BadgeH).
		Padding(0, pr, 0, pl).
		Radius(g.BadgeR).
		Background(bg).
		Border(borderW, borderCol).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Gap(4).
		Shrink(0).
		Clip().
		Font(theme.UIFamily()).
		FontSize(g.TextXS).
		FixedLineHeight(TextXSLine).
		TextColor(b.fg)

	if b.maxWidth > 0 {
		el.MaxWidth(b.maxWidth)
	}

	el.Children(func() {
		txt := ui.Text(c, b.text).
			Font(theme.UIFamily()).
			FontSize(g.TextXS).
			FixedLineHeight(TextXSLine).
			TextColor(b.fg)
		if b.maxWidth > 0 {
			txt.SingleLine().MinWidth(0)
		} else {
			txt.NoWrap()
		}

		if b.closable {
			closeFn := b.onClose
			if closeFn == nil {
				closeFn = b.onClick
			}
			closeKC := c
			if b.id != "" {
				closeKC = c.Key(b.id + ":close")
			}
			var closeBtn ui.Element
			if closeFn != nil {
				closeBtn = ui.ButtonBase(closeKC).
					FocusRing(false).
					Cursor(ui.CursorPointer).
					Label("Remove " + b.text).
					OnClick(closeFn)
			} else {
				closeBtn = ui.Row(closeKC).Cursor(ui.CursorPointer)
			}
			closeHovered := b.hoverPreview || closeBtn.Hovered()
			closeBg, closeIconCol := badgeCloseColors(b.fg, closeHovered)
			closeBtn.Size(BadgeCloseSize, BadgeCloseSize).
				Radius(RadiusPill).
				Center().
				Shrink(0).
				Background(closeBg).
				Transition(WithMotion(c, TransitionColors())).
				Children(func() {
					Icon(c, "x", BadgeCloseIconSize, closeIconCol)
				})
		}
	})

	return el
}

const kbdRadius float32 = 5

// kbdColors returns the keycap backing fill and hairline border for Light and Dark modes,
// keeping single-key glyphs visually anchored on pale Liquid Glass as well as dark raised panels.
func kbdColors() (bg, border ui.Color, borderW float32) {
	if theme.Dark() {
		if IsRaised() {
			return raisedSubtlePillColors()
		}
		return ColorMuted(), theme.RGBF(255, 255, 255, 0.12), 0.75
	}
	if IsRaised() {
		return theme.RGBF(15, 28, 56, 0.055), theme.RGBF(15, 28, 56, 0.18), 0.75
	}
	return theme.RGBF(15, 28, 56, 0.045), theme.RGBF(15, 28, 56, 0.14), 0.75
}

// Kbd renders a single key cap (20pt tall, min-w 20, px 4, radius 5pt rounded-square keycap,
// subtle tinted backing and 0.75pt hairline border in both Light and Dark modes).
func Kbd(c *ui.Context, key string) ui.Element {
	g := GeoOf()
	bg, border, borderW := kbdColors()
	return ui.Row(c).
		Height(20).
		MinWidth(20).
		Padding(0, 4).
		Radius(kbdRadius).
		Border(borderW, border).
		Background(bg).
		Center().
		Shrink(0).
		Children(func() {
			ui.Text(c, key).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(g.TextXS).
				FixedLineHeight(TextXSLine).
				TextColor(ColorMutedForeground())
		})
}

// KbdGroup renders a multi-stroke shortcut chord (e.g. [["⌘","K"], ["⌘","S"]])
// with a muted-foreground "→" arrow separating strokes.
func KbdGroup(c *ui.Context, strokes [][]string) ui.Element {
	g := GeoOf()
	return ui.Row(c).
		AlignItems(ui.Center).
		Gap(4).
		Shrink(0).
		Children(func() {
			for i, keys := range strokes {
				if i > 0 {
					ui.Text(c, "→").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(g.TextXS).
						TextColor(ColorMutedForeground())
				}
				for _, k := range keys {
					Kbd(c, k)
				}
			}
		})
}

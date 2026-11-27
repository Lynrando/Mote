package design

import (
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// Badge is a fluent builder for shadcn Badge / Quiet.md option tags (h=20, pill, 12pt).
type Badge struct {
	id       string
	text     string
	bg       ui.Color
	fg       ui.Color
	outline  bool
	closable bool
	maxWidth float32
	onClick  func()
}

// NewBadge creates a secondary neutral badge.
func NewBadge(text string) *Badge {
	return &Badge{
		text:     text,
		bg:       ColorSecondary(),
		fg:       ColorSecondaryForeground(),
		maxWidth: 180,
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

func (b *Badge) ID(id string) *Badge        { b.id = id; return b }
func (b *Badge) Closable() *Badge           { b.closable = true; return b }
func (b *Badge) MaxWidth(w float32) *Badge  { b.maxWidth = w; return b }
func (b *Badge) OnClick(fn func()) *Badge   { b.onClick = fn; return b }

// Render builds the Badge element.
func (b *Badge) Render(c *ui.Context) ui.Element {
	g := GeoOf()
	pr := g.BadgePx
	if b.closable {
		pr = 6
	}
	borderCol := ui.Transparent
	if b.outline {
		borderCol = ColorBorder()
	}

	var el ui.Element
	if b.onClick != nil {
		el = ui.ButtonBase(c).FocusRing(false).Cursor(ui.CursorPointer).OnClick(b.onClick)
		if b.id != "" {
			el.Key(b.id)
		}
	} else {
		el = ui.Row(c)
		if b.id != "" {
			el.Key(b.id)
		}
	}

	el.Height(g.BadgeH).
		MaxWidth(b.maxWidth).
		Padding(0, pr, 0, g.BadgePx).
		Radius(g.BadgeR).
		Background(b.bg).
		Border(1, borderCol).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Gap(4).
		Shrink(0).
		Clip().
		Font(theme.UIFamily()).
		FontSize(g.TextXS).
		TextColor(b.fg)

	el.Children(func() {
		ui.Text(c, b.text).
			SingleLine().
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(g.TextXS).
			TextColor(b.fg)
		if b.closable {
			Icon(c, "x", 12, b.fg)
		}
	})

	return el
}

// Kbd renders a single key cap (20pt tall, min-w 20, px 4, radius 8, muted bg, muted-foreground text).
func Kbd(c *ui.Context, key string) ui.Element {
	g := GeoOf()
	return ui.Row(c).
		Height(20).
		MinWidth(20).
		Padding(0, 4).
		Radius(g.MenuRowR).
		Background(ColorMuted()).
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

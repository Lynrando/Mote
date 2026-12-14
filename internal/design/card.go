package design

import (
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// Card renders a raised Liquid Glass page card (GlassCard, SurfaceRadiusCard = 22pt, with clean
// opaque cool-tinted fallback when UseLiquidGlass(c) is false) and executes fn inside InRaised so
// nested Ghost buttons, Toggles, Badges, and Kbd keycaps step up cleanly in contrast.
func Card(c *ui.Context, id string, fn func(c *ui.Context)) ui.Element {
	g := GeoOf()
	kc := c
	if id != "" {
		kc = c.Key(id)
	}
	el := ui.Column(kc)
	el.Font(theme.UIFamily()).
		FontSize(g.Text).
		TextColor(ColorForeground())
	ApplyLiquidGlass(c, el, GlassCard, SurfaceRadiusCard())

	if fn != nil {
		el.Children(func() {
			InRaised(func() {
				fn(c)
			})
		})
	}
	return el
}

// Item renders a card settings/list row (px=16, py=14, gap=14) with a title,
// optional muted description, and right-aligned actions slot.
func Item(c *ui.Context, title, description string, actionsFn func(c *ui.Context)) ui.Element {
	g := GeoOf()
	return ui.Row(c).
		FillWidth().
		Padding(g.ItemPy, g.ItemPx).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Gap(14).
		Children(func() {
			ui.Column(c).
				Grow(1).
				MinWidth(0).
				Gap(4).
				Children(func() {
					ui.Text(c, title).
						Font(theme.UIFamily()).
						FontSize(g.Text).
						FixedLineHeight(g.Text * 1.375).
						TextColor(ColorForeground())
					if description != "" {
						ui.Text(c, description).
							Font(theme.UIFamily()).
							FontSize(g.Text).
							FixedLineHeight(g.Text * 1.5).
							TextColor(ColorMutedForeground())
					}
				})
			if actionsFn != nil {
				ui.Row(c).
					Shrink(0).
					AlignItems(ui.Center).
					Gap(8).
					Children(func() {
						actionsFn(c)
					})
			}
		})
}

// Separator renders a 1px horizontal ColorBorder rule across its container.
func Separator(c *ui.Context) ui.Element {
	return ui.Box(c).
		Height(1).
		FillWidth().
		Shrink(0).
		Background(ColorBorder())
}

// VerticalSeparator renders a 1px vertical ColorBorder rule.
func VerticalSeparator(c *ui.Context) ui.Element {
	return ui.Box(c).
		Width(1).
		FillHeight().
		Shrink(0).
		Background(ColorBorder())
}

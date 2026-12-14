package design

import (
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

func scrimBackdropColor() ui.Color {
	if theme.Dark() {
		return theme.RGBF(2, 6, 18, 0.54)
	}
	return theme.RGBF(15, 23, 42, 0.24)
}

// Scrim renders a full-bleed modal dim backdrop (without a full-viewport live backdrop blur, so
// partial dirty regions like caret blinks stay localized instead of expanding to the entire window)
// and a centered modal dialog layer as two sibling overlay children so mygo/ui runs BOTH the
// backdrop opacity fade (TransitionScrim) and the dialog card vertical rise/fade animation
// (TransitionDialogCard) on Enter and Exit. Modal GlassSheet cards mounted inside remain blurred.
// Clicking outside the dialog passes through modalLayer to backdrop and fires onClickOutside.
func Scrim(c *ui.Context, id string, onClickOutside func(), contentFn func(c *ui.Context)) ui.Element {
	backdropKey := "scrim:backdrop"
	if id != "" {
		backdropKey = id + ":backdrop"
	}
	backdrop := ui.Box(c.Key(backdropKey)).
		Absolute().
		Top(0).
		Right(0).
		Bottom(0).
		Left(0).
		Background(scrimBackdropColor()).
		Transition(WithMotion(c, TransitionScrim()))
	if onClickOutside != nil {
		backdrop.OnClick(onClickOutside)
	}

	kc := c
	if id != "" {
		kc = c.Key(id)
	}
	modalLayer := ui.Box(kc)
	modalLayer.Absolute().
		Top(0).
		Right(0).
		Bottom(0).
		Left(0).
		Center().
		PassThrough().
		Modal().
		Transition(WithMotion(c, TransitionDialogCard()))

	modalLayer.Children(func() {
		if contentFn != nil {
			contentFn(c)
		}
	})

	return modalLayer
}

// Dialog is a fluent builder for shadcn Dialog and AlertDialog surfaces.
type Dialog struct {
	id          string
	alert       bool
	destructive bool
	title       string
	description string
	width       float32
	onClose     func()
	onEscape    func()
	onEnter     func()
	footerFn    func(c *ui.Context)
}

// NewDialog creates a standard Dialog builder (default width 448pt).
func NewDialog(id string) *Dialog {
	return &Dialog{id: id, width: 448}
}

// NewAlertDialog creates an AlertDialog builder (default width 512pt, 18pt title,
// no top-right close button even if Closable is called).
func NewAlertDialog(id string) *Dialog {
	return &Dialog{id: id, alert: true, width: 512}
}

func (d *Dialog) Title(s string) *Dialog                { d.title = s; return d }
func (d *Dialog) Description(s string) *Dialog          { d.description = s; return d }
func (d *Dialog) Width(w float32) *Dialog               { d.width = w; return d }
func (d *Dialog) Closable(onClose func()) *Dialog       { d.onClose = onClose; return d }
func (d *Dialog) OnEscape(fn func()) *Dialog            { d.onEscape = fn; return d }
func (d *Dialog) OnEnter(fn func()) *Dialog             { d.onEnter = fn; return d }
func (d *Dialog) Destructive(on bool) *Dialog           { d.destructive = on; return d }
func (d *Dialog) Footer(fn func(c *ui.Context)) *Dialog { d.footerFn = fn; return d }

// Render builds the Dialog glass sheet (GlassSheet, SurfaceRadiusSheet, DialogPad=24,
// DialogGap=24) and executes bodyFn and Footer inside InRaised. When Destructive(true)
// is set, bare KeyEnter is intentionally never bound as a window shortcut.
func (d *Dialog) Render(c *ui.Context, bodyFn func(c *ui.Context)) ui.Element {
	g := GeoOf()
	showClose := !d.alert && d.onClose != nil

	role := ui.RoleDialog
	if d.alert {
		role = ui.RoleAlertDialog
	}

	kc := c
	if d.id != "" {
		kc = c.Key(d.id)
	}
	el := ui.Column(kc)
	el.Role(role).
		Width(d.width).
		Padding(g.DialogPad).
		Gap(g.DialogGap).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		FixedLineHeight(TextSMLine).
		TextColor(ColorForeground()).
		// Consume clicks on the dialog card so they do not bubble to Scrim's onClickOutside.
		OnClick(func() {})

	ApplyLiquidGlass(c, el, GlassSheet, SurfaceRadiusSheet)

	if d.onEscape != nil {
		c.OnWindowShortcut(0, ui.KeyEscape, d.onEscape)
	}
	if d.onEnter != nil && !d.destructive {
		c.OnWindowShortcut(0, ui.KeyEnter, d.onEnter)
	}

	titleSize := g.Text
	titleLine := textSMLineFor(g)
	headerGap := float32(8)
	if d.alert {
		titleSize = 18
		titleLine = 28
		headerGap = 6
	}

	el.Children(func() {
		InRaised(func() {
			if d.title != "" || d.description != "" {
				hdr := ui.Column(c).Gap(headerGap)
				if showClose {
					hdr.Padding(0, 32, 0, 0)
				}
				hdr.Children(func() {
					if d.title != "" {
						ui.Text(c, d.title).
							Font(theme.UIFamily()).
							FontSize(titleSize).
							FixedLineHeight(titleLine).
							TextColor(ColorForeground())
					}
					if d.description != "" {
						ui.Text(c, d.description).
							Font(theme.UIFamily()).
							FontSize(g.Text).
							FixedLineHeight(TextSMLine).
							TextColor(ColorMutedForeground())
					}
				})
			}

			if bodyFn != nil {
				bodyFn(c)
			}

			if d.footerFn != nil {
				d.footerFn(c)
			}

			if showClose {
				GhostButton(d.id + ":close").
					Size(ButtonSm).
					Icon("x").
					Tooltip("Close (Esc)").
					OnClick(d.onClose).
					Render(c).
					Absolute().
					Top(16).
					Right(16).
					Label("Close")
			}
		})
	})

	return el
}

package design

import (
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// ButtonVariant selects one of shadcn/ui's six button visual treatments.
type ButtonVariant uint8

const (
	ButtonPrimary ButtonVariant = iota
	ButtonOutline
	ButtonSecondary
	ButtonGhost
	ButtonDestructive
	ButtonLink
)

// ButtonSize selects one of Mote's five button height/padding presets.
type ButtonSize uint8

const (
	ButtonDefault ButtonSize = iota
	ButtonSm
	ButtonTool
	ButtonXs
	ButtonLg
)

func (s ButtonSize) height() float32 {
	g := GeoOf()
	switch s {
	case ButtonLg:
		return 40
	case ButtonSm:
		return g.ButtonSmH
	case ButtonTool:
		return g.ToolH
	case ButtonXs:
		return 24
	default:
		return g.ButtonH
	}
}

func (s ButtonSize) iconSize(square bool) float32 {
	if s == ButtonXs && !square {
		return 12
	}
	return 16
}

func (s ButtonSize) padX() float32 {
	switch s {
	case ButtonDefault, ButtonSm, ButtonLg:
		return GeoOf().ButtonPx
	default:
		return 8
	}
}

func (s ButtonSize) padIcon() float32 {
	switch s {
	case ButtonDefault, ButtonLg:
		return 8
	default:
		return 6
	}
}

func (s ButtonSize) gap() float32 {
	switch s {
	case ButtonDefault, ButtonLg:
		return 6
	default:
		return 4
	}
}

// Button is a pure-value fluent builder for Mote's shadcn Button.
// It stores zero ui.Element handles across frames.
type Button struct {
	id           string
	variant      ButtonVariant
	size         ButtonSize
	label        string
	icon         string
	iconEnd      string
	selected     bool
	disabled     bool
	onWash       bool
	accent       bool
	still        bool
	keepFocus    bool
	width        float32
	minWidth     float32
	height       float32
	customPadX   bool
	padXVal      float32
	customGap    bool
	gapVal       float32
	customCursor bool
	cursorVal    ui.Cursor
	justifyStart bool
	hoverPreview bool
	tooltip      string
	onClick      func()
	childFn      func(c *ui.Context)

	// Group edge overrides (used by ButtonGroup).
	hasRadii        bool
	radii           [4]float32
	customRadius    bool
	customRadiusVal float32
	noLeftBorder    bool
}

// NewButton starts a Button with the given id and variant (ButtonDefault size).
func NewButton(id string, variant ButtonVariant) *Button {
	return &Button{id: id, variant: variant, size: ButtonDefault}
}

func PrimaryButton(id string) *Button     { return NewButton(id, ButtonPrimary) }
func AccentButton(id string) *Button      { return NewButton(id, ButtonPrimary).Accent() }
func OutlineButton(id string) *Button     { return NewButton(id, ButtonOutline) }
func SecondaryButton(id string) *Button   { return NewButton(id, ButtonSecondary) }
func GhostButton(id string) *Button       { return NewButton(id, ButtonGhost).Size(ButtonTool) }
func DestructiveButton(id string) *Button { return NewButton(id, ButtonDestructive) }
func LinkButton(id string) *Button        { return NewButton(id, ButtonLink) }

func (b *Button) Size(sz ButtonSize) *Button           { b.size = sz; return b }
func (b *Button) Variant(v ButtonVariant) *Button      { b.variant = v; return b }
func (b *Button) Label(s string) *Button               { b.label = s; return b }
func (b *Button) Icon(name string) *Button             { b.icon = name; return b }
func (b *Button) IconEnd(name string) *Button          { b.iconEnd = name; return b }
func (b *Button) Selected(on bool) *Button             { b.selected = on; return b }
func (b *Button) Disabled(on bool) *Button             { b.disabled = on; return b }
func (b *Button) OnWash() *Button                      { b.onWash = true; return b }
func (b *Button) Accent() *Button                      { b.accent = true; return b }
func (b *Button) Still() *Button                       { b.still = true; return b }
func (b *Button) KeepFocus() *Button                   { b.keepFocus = true; return b }
func (b *Button) Width(w float32) *Button              { b.width = w; return b }
func (b *Button) MinWidth(w float32) *Button           { b.minWidth = w; return b }
func (b *Button) Height(h float32) *Button             { b.height = h; return b }
func (b *Button) PaddingX(px float32) *Button          { b.customPadX = true; b.padXVal = px; return b }
func (b *Button) Gap(g float32) *Button                { b.customGap = true; b.gapVal = g; return b }
func (b *Button) Cursor(cur ui.Cursor) *Button         { b.customCursor = true; b.cursorVal = cur; return b }
func (b *Button) JustifyStart() *Button                { b.justifyStart = true; return b }
func (b *Button) HoverPreview(on bool) *Button         { b.hoverPreview = on; return b }
func (b *Button) Tooltip(s string) *Button             { b.tooltip = s; return b }
func (b *Button) Radius(r float32) *Button             { b.customRadius = true; b.customRadiusVal = r; return b }
func (b *Button) OnClick(fn func()) *Button            { b.onClick = fn; return b }
func (b *Button) Child(fn func(c *ui.Context)) *Button { b.childFn = fn; return b }

func (b *Button) applyGroupEdges(first, last bool) {
	r := b.cornerRadius()
	tl, tr, br, bl := r, r, r, r
	if !first {
		tl, bl = 0, 0
		b.noLeftBorder = true
	}
	if !last {
		tr, br = 0, 0
	}
	b.hasRadii = true
	b.radii = [4]float32{tl, tr, br, bl}
}

func (b *Button) cornerRadius() float32 {
	if b.customRadius {
		return b.customRadiusVal
	}
	if b.accent {
		return RadiusPill
	}
	r := GeoOf().ButtonR
	limit := float32(10)
	if b.size == ButtonXs {
		limit = 8
	}
	if r > limit {
		return limit
	}
	return r
}

// Render builds and styles the button element for the current frame.
func (b *Button) Render(c *ui.Context) ui.Element {
	g := GeoOf()
	dark := theme.Dark()
	sz := b.size
	h := sz.height()
	if b.height > 0 {
		h = b.height
	}
	square := b.label == "" && b.iconEnd == "" && b.childFn == nil

	var fg ui.Color
	switch b.variant {
	case ButtonPrimary:
		if b.accent {
			fg = ColorBrandAccentForeground()
		} else {
			fg = ColorPrimaryForeground()
		}
	case ButtonDestructive:
		fg = ColorDestructive()
	case ButtonLink:
		fg = ColorPrimary()
	default:
		fg = ColorForeground()
	}

	textSize := g.Text
	if sz == ButtonXs {
		textSize = g.TextXS
	}
	gap := sz.gap()
	if b.customGap {
		gap = b.gapVal
	}

	kc := c
	if b.id != "" {
		kc = c.Key(b.id)
	}
	el := ui.ButtonBase(kc)
	el.Height(h).
		Gap(gap).
		Shrink(0).
		FocusRing(false).
		Font(theme.UIFamily()).
		FontSize(textSize).
		TextColor(fg).
		Transition(WithMotion(c, TransitionColors()))

	if b.hasRadii {
		el.Radius(b.radii[0], b.radii[1], b.radii[2], b.radii[3])
	} else {
		el.Radius(b.cornerRadius())
	}

	if b.justifyStart {
		el.Justify(ui.Start)
	} else {
		el.Justify(ui.Center)
	}
	el.AlignItems(ui.Center)

	if b.width > 0 {
		el.Width(b.width)
	} else if square {
		el.Width(h)
	}
	if b.minWidth > 0 {
		el.MinWidth(b.minWidth)
	}

	if b.customPadX {
		el.Padding(0, b.padXVal)
	} else if !square {
		pl := sz.padX()
		if b.icon != "" {
			pl = sz.padIcon()
		}
		pr := sz.padX()
		if b.iconEnd != "" {
			pr = sz.padIcon()
		}
		el.Padding(0, pr, 0, pl)
	}

	if b.keepFocus {
		el.KeepFocus()
	}
	if b.tooltip != "" {
		el.Tooltip(b.tooltip)
	}
	if b.label != "" {
		el.Label(b.label)
	}
	if b.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	} else {
		if b.customCursor {
			el.Cursor(b.cursorVal)
		} else {
			el.Cursor(ui.CursorPointer)
		}
	}

	hovered := !b.disabled && (b.hoverPreview || el.Hovered())
	pressed := !b.disabled && el.Pressed()

	var ghostHover, ghostOn ui.Color
	if b.onWash {
		ghostHover, ghostOn = ColorWashHover(), ColorWashActive()
	} else {
		ghostHover, ghostOn = ghostFills(false)
	}

	switch b.variant {
	case ButtonPrimary:
		if b.accent {
			if hovered {
				el.Background(ColorBrandAccentHover())
			} else {
				el.Background(ColorBrandAccent())
			}
			ApplyButtonGlassSheen(el, true)
			ApplyShadows(el, ShadowGlassPill())
		} else if hovered {
			el.Background(ColorPrimaryHover())
			ApplyButtonGlassSheen(el, false)
		} else {
			el.Background(ColorPrimary())
			ApplyButtonGlassSheen(el, false)
		}
	case ButtonOutline:
		borderCol := ColorBorder()
		if dark {
			borderCol = ColorInput()
		}
		if b.noLeftBorder {
			el.BorderWidth(1, 1, 1, 0).BorderColor(borderCol)
		} else {
			el.Border(1, borderCol)
		}
		var bg ui.Color
		if hovered && !b.still {
			if dark {
				bg = ColorFieldHover()
			} else {
				bg = ColorMuted()
			}
		} else if b.selected {
			bg = ColorMuted()
		} else if dark {
			bg = ColorField()
		} else {
			bg = ColorBackground()
		}
		el.Background(bg)
		ApplyShadows(el, ShadowXs())
	case ButtonSecondary:
		if hovered {
			el.Background(ColorSecondaryHover())
		} else {
			el.Background(ColorSecondary())
		}
	case ButtonGhost:
		if b.selected {
			el.Background(ghostOn)
		} else if hovered {
			el.Background(ghostHover)
		}
	case ButtonDestructive:
		if hovered {
			el.Background(ColorDestructiveHover())
		} else {
			el.Background(ColorDestructiveSoft())
		}
	case ButtonLink:
		// Underline applied to text child when hovered.
	}

	// `active:translate-y-px`, skipped when disabled, selected (menu trigger), or still (drag handle).
	if pressed && !b.selected && !b.still {
		el.Translate(0, 1)
	}

	if !b.disabled && b.onClick != nil {
		el.OnClick(b.onClick)
	}

	iconSz := sz.iconSize(square)
	el.Children(func() {
		if b.childFn != nil {
			b.childFn(c)
		}
		if b.icon != "" {
			Icon(c, b.icon, iconSz, fg)
		}
		if b.label != "" {
			txt := ui.Text(c, b.label).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(textSize).
				TextColor(fg)
			if b.variant == ButtonLink && hovered {
				txt.Underline()
			}
		}
		if b.iconEnd != "" {
			Icon(c, b.iconEnd, iconSz, fg)
		}
	})

	return el
}

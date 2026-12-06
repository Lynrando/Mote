package design

import (
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

// FieldSize selects one of Mote's two single-line field heights.
type FieldSize uint8

const (
	FieldDefault FieldSize = iota // 36pt (forms & dialogs)
	FieldSm                       // 32pt (search boxes & panel rows)
)

func fieldSurfaceFill(hovered, focused, invalid, selectBox bool) ui.Color {
	dark := theme.Dark()
	if invalid {
		if dark {
			return Alpha(ColorDestructive(), 0.09)
		}
		return Alpha(ColorDestructive(), 0.04)
	}
	if focused {
		if dark {
			return Alpha(theme.Hex(N0), 0.085)
		}
		return theme.Hex(N0)
	}
	if hovered {
		if dark {
			return Alpha(theme.Hex(N0), 0.068)
		}
		if selectBox {
			return theme.RGBF(15, 25, 45, 0.045)
		}
		if theme.IsMinimalSurface() {
			return theme.RGBF(24, 24, 27, 0.036)
		}
		return theme.RGBF(15, 25, 45, 0.042)
	}
	if dark {
		return Alpha(theme.Hex(N0), 0.045)
	}
	if theme.IsMinimalSurface() {
		return theme.RGBF(24, 24, 27, 0.025)
	}
	return theme.RGBF(15, 25, 45, 0.028)
}

func applyFieldEdge(el ui.Element, hovered, focused, invalid bool) {
	dark := theme.Dark()
	if invalid {
		borderCol := Alpha(ColorDestructive(), 0.72)
		if dark {
			borderCol = Alpha(ColorDestructive(), 0.68)
		}
		el.Border(0.75, borderCol)
		return
	}
	if focused {
		var focusCol ui.Color
		if theme.IsMinimalSurface() {
			if dark {
				focusCol = Alpha(theme.Hex(N0), 0.42)
			} else {
				focusCol = Alpha(theme.Hex(0x18181b), 0.38)
			}
		} else {
			if dark {
				focusCol = Alpha(ColorBrandAccent(), 0.68)
			} else {
				focusCol = Alpha(ColorBrandAccent(), 0.62)
			}
		}
		el.Border(0.75, focusCol)
		return
	}
	if hovered {
		if dark {
			el.Border(0.75, Alpha(theme.Hex(N0), 0.16))
		} else {
			el.Border(0.75, Alpha(theme.Hex(0x0f172a), 0.16))
		}
		return
	}
	if dark {
		el.Border(0.75, Alpha(theme.Hex(N0), 0.09))
	} else {
		el.Border(0.75, Alpha(theme.Hex(0x0f172a), 0.09))
	}
}

// Field is a fluent builder for shadcn Input / SelectTrigger shells.
type Field struct {
	id           string
	size         FieldSize
	focused      bool
	open         bool
	selectBox    bool
	selectValue  string
	disabled     bool
	invalid      bool
	width        float32
	height       float32
	customRadius bool
	radius       float32
	leadingIcon  string
	onClick      func()
}

// NewField starts a single-line input box shell.
func NewField(id string) *Field {
	return &Field{id: id, size: FieldDefault}
}

// SelectField starts a select trigger box with a trailing 16pt chevron-down.
func SelectField(id string) *Field {
	return &Field{id: id, size: FieldDefault, selectBox: true}
}

// SelectValueField starts a small (32pt) select trigger displaying val.
func SelectValueField(id, val string) *Field {
	return &Field{id: id, size: FieldSm, selectBox: true, selectValue: val}
}

func (f *Field) Size(sz FieldSize) *Field    { f.size = sz; return f }
func (f *Field) Focused(on bool) *Field      { f.focused = on; return f }
func (f *Field) Open(on bool) *Field         { f.open = on; return f }
func (f *Field) Disabled(on bool) *Field     { f.disabled = on; return f }
func (f *Field) Invalid(on bool) *Field      { f.invalid = on; return f }
func (f *Field) Width(w float32) *Field      { f.width = w; return f }
func (f *Field) Height(h float32) *Field     { f.height = h; return f }
func (f *Field) Radius(r float32) *Field     { f.customRadius = true; f.radius = r; return f }
func (f *Field) LeadingIcon(n string) *Field { f.leadingIcon = n; return f }
func (f *Field) OnClick(fn func()) *Field    { f.onClick = fn; return f }

// Render builds the Field container and executes childFn inside it.
func (f *Field) Render(c *ui.Context, childFn func(c *ui.Context)) ui.Element {
	g := GeoOf()
	h := g.FieldH
	r := g.FieldR
	if f.size == FieldSm {
		h = g.FieldSmH
		r = g.FieldSmR
	}
	if f.height > 0 {
		h = f.height
	}
	if f.customRadius {
		r = f.radius
	}
	pr := g.FieldPx
	if f.selectBox {
		pr = 8
	}

	var el ui.Element
	if f.selectBox {
		el = ui.ButtonBase(c)
	} else {
		el = ui.Row(c)
	}
	if f.id != "" {
		el.Key(f.id)
	}
	el.Height(h).
		Padding(0, pr, 0, g.FieldPx).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Gap(6).
		Radius(r).
		Shrink(0).
		FocusRing(false).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		TextColor(ColorForeground()).
		Transition(WithMotion(c, TransitionColors()))

	if f.width > 0 {
		el.Width(f.width)
	} else {
		el.FillWidth()
	}

	if f.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	} else if f.selectBox {
		el.Cursor(ui.CursorPointer)
	}

	liveHovered := !f.disabled && el.Hovered()
	liveFocused := f.focused || (!f.selectBox && el.FocusWithin())
	el.Background(fieldSurfaceFill(liveHovered, liveFocused, f.invalid, f.selectBox))
	applyFieldEdge(el, liveHovered, liveFocused, f.invalid)

	if !f.disabled && f.onClick != nil {
		el.OnClick(f.onClick)
	}

	iconSz := float32(15)
	if f.size == FieldSm {
		iconSz = 13.5
	}
	el.Children(func() {
		if f.leadingIcon != "" {
			iconCol := ColorMutedForeground()
			if liveFocused {
				iconCol = Alpha(ColorForeground(), 0.72)
			}
			Icon(c, f.leadingIcon, iconSz, iconCol)
		}
		if childFn != nil {
			childFn(c)
		} else if f.selectValue != "" {
			ui.Text(c, f.selectValue).
				SingleLine().
				Grow(1).
				MinWidth(0).
				Font(theme.UIFamily()).
				FontSize(g.Text).
				TextColor(ColorForeground())
		}
		if f.selectBox {
			if childFn != nil && f.selectValue == "" {
				// Push chevron to the right edge when caller supplied non-growing content.
				ui.Spacer(c)
			}
			Icon(c, "chevron-down", 16, ColorMutedForeground())
		}
	})

	return el
}

// FieldOption configures TextField and TextAreaField convenience helpers.
type FieldOption func(*fieldOpts)

type fieldOpts struct {
	size        FieldSize
	focused     bool
	autoFocus   bool
	disabled    bool
	invalid     bool
	readOnly    bool
	password    bool
	width       float32
	height      float32
	minHeight   float32
	radius      float32
	leadingIcon string
	onChange    func(string)
	onSubmit    func(string)
}

func WithFieldSize(sz FieldSize) FieldOption  { return func(o *fieldOpts) { o.size = sz } }
func WithFieldFocused(on bool) FieldOption    { return func(o *fieldOpts) { o.focused = on } }
func WithAutoFocus(on bool) FieldOption       { return func(o *fieldOpts) { o.autoFocus = on } }
func WithFieldDisabled(on bool) FieldOption   { return func(o *fieldOpts) { o.disabled = on } }
func WithFieldInvalid(on bool) FieldOption    { return func(o *fieldOpts) { o.invalid = on } }
func WithFieldReadOnly(on bool) FieldOption   { return func(o *fieldOpts) { o.readOnly = on } }
func WithFieldPassword(on bool) FieldOption   { return func(o *fieldOpts) { o.password = on } }
func WithFieldWidth(w float32) FieldOption    { return func(o *fieldOpts) { o.width = w } }
func WithFieldHeight(h float32) FieldOption   { return func(o *fieldOpts) { o.height = h } }
func WithFieldMinHeight(h float32) FieldOption { return func(o *fieldOpts) { o.minHeight = h } }
func WithFieldRadius(r float32) FieldOption   { return func(o *fieldOpts) { o.radius = r } }
func WithLeadingIcon(name string) FieldOption { return func(o *fieldOpts) { o.leadingIcon = name } }
func WithOnChange(fn func(string)) FieldOption { return func(o *fieldOpts) { o.onChange = fn } }
func WithOnSubmit(fn func(string)) FieldOption { return func(o *fieldOpts) { o.onSubmit = fn } }

// TextField wraps ui.TextInputBase inside a Mote Field with live FocusWithin
// ring and Invalid destructive halo.
func TextField(c *ui.Context, id string, value *string, placeholder string, opts ...FieldOption) ui.Element {
	cfg := fieldOpts{size: FieldDefault}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	f := NewField(id).
		Size(cfg.size).
		Focused(cfg.focused).
		Disabled(cfg.disabled).
		Invalid(cfg.invalid).
		LeadingIcon(cfg.leadingIcon)
	if cfg.width > 0 {
		f.Width(cfg.width)
	}
	if cfg.height > 0 {
		f.Height(cfg.height)
	}
	if cfg.radius > 0 {
		f.Radius(cfg.radius)
	}
	return f.Render(c, func(c *ui.Context) {
		g := GeoOf()
		ic := c
		if id != "" {
			ic = c.Key(id + ":input")
		}
		in := ui.TextInputBase(ic, value).
			Grow(1).
			MinWidth(0).
			Font(theme.UIFamily()).
			FontSize(g.Text).
			TextColor(ColorForeground()).
			Placeholder(placeholder).
			PlaceholderColor(ColorPlaceholder()).
			CaretColor(theme.Caret()).
			SelectionColor(theme.Selection()).
			FocusRing(false)
		if placeholder != "" {
			in.Label(placeholder)
		}
		if cfg.disabled {
			in.Disabled(true).DimDisabled(false)
		}
		if cfg.readOnly {
			in.ReadOnly(true)
		}
		if cfg.password {
			in.Password()
		}
		if cfg.onChange != nil {
			in.OnChange(func() { cfg.onChange(*value) })
		}
		if cfg.onSubmit != nil {
			in.OnSubmit(func() { cfg.onSubmit(*value) })
		}
		if cfg.autoFocus {
			in.Focus()
		}
	})
}

// Textarea is a fluent builder for shadcn multi-line Textarea shells (min-h 64, px 10, py 8).
type Textarea struct {
	id        string
	focused   bool
	disabled  bool
	invalid   bool
	width     float32
	height    float32
	minHeight float32
}

// NewTextarea starts a multi-line Textarea container builder.
func NewTextarea(id string) *Textarea {
	return &Textarea{id: id, minHeight: 64}
}

func (t *Textarea) Focused(on bool) *Textarea    { t.focused = on; return t }
func (t *Textarea) Disabled(on bool) *Textarea   { t.disabled = on; return t }
func (t *Textarea) Invalid(on bool) *Textarea    { t.invalid = on; return t }
func (t *Textarea) Width(w float32) *Textarea    { t.width = w; return t }
func (t *Textarea) Height(h float32) *Textarea   { t.height = h; return t }
func (t *Textarea) MinHeight(h float32) *Textarea { t.minHeight = h; return t }

// Render builds the Textarea container and executes childFn inside it.
func (t *Textarea) Render(c *ui.Context, childFn func(c *ui.Context)) ui.Element {
	g := GeoOf()
	el := ui.Column(c)
	if t.id != "" {
		el.Key(t.id)
	}
	el.MinHeight(t.minHeight).
		Padding(8, g.AreaPad).
		Radius(g.AreaR).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		TextColor(ColorForeground()).
		Transition(WithMotion(c, TransitionColors()))

	if t.width > 0 {
		el.Width(t.width)
	} else {
		el.FillWidth()
	}
	if t.height > 0 {
		el.Height(t.height)
	}
	if t.disabled {
		el.Disabled(true).DimDisabled(false).Opacity(0.5)
	}

	liveHovered := !t.disabled && el.Hovered()
	liveFocused := t.focused || el.FocusWithin()
	el.Background(fieldSurfaceFill(liveHovered, liveFocused, t.invalid, false))
	applyFieldEdge(el, liveHovered, liveFocused, t.invalid)

	if childFn != nil {
		el.Children(func() { childFn(c) })
	}
	return el
}

// TextAreaField wraps ui.TextAreaBase inside a Mote Textarea shell with live
// FocusWithin ring, Invalid halo, and matching scrollbar style.
func TextAreaField(c *ui.Context, id string, value *string, placeholder string, opts ...FieldOption) ui.Element {
	cfg := fieldOpts{minHeight: 64}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	ta := NewTextarea(id).
		Focused(cfg.focused).
		Disabled(cfg.disabled).
		Invalid(cfg.invalid).
		MinHeight(cfg.minHeight)
	if cfg.width > 0 {
		ta.Width(cfg.width)
	}
	if cfg.height > 0 {
		ta.Height(cfg.height)
	}
	return ta.Render(c, func(c *ui.Context) {
		g := GeoOf()
		ic := c
		if id != "" {
			ic = c.Key(id + ":textarea")
		}
		in := ui.TextAreaBase(ic, value).
			FillWidth().
			Grow(1).
			MinHeight(max(cfg.minHeight-16, 40)).
			Font(theme.UIFamily()).
			FontSize(g.Text).
			FixedLineHeight(TextSMLine).
			TextColor(ColorForeground()).
			Placeholder(placeholder).
			PlaceholderColor(ColorPlaceholder()).
			CaretColor(theme.Caret()).
			SelectionColor(theme.Selection()).
			FocusRing(false)
		if placeholder != "" {
			in.Label(placeholder)
		}
		ApplyScrollbar(in, 0)
		if cfg.disabled {
			in.Disabled(true).DimDisabled(false)
		}
		if cfg.readOnly {
			in.ReadOnly(true)
		}
		if cfg.onChange != nil {
			in.OnChange(func() { cfg.onChange(*value) })
		}
	})
}

// Label renders a shadcn field label (14pt leading-none foreground).
func Label(c *ui.Context, text string) ui.Element {
	g := GeoOf()
	return ui.Text(c, text).
		SingleLine().
		Shrink(0).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		FixedLineHeight(g.Text).
		TextColor(ColorForeground())
}

// MutedLabel renders a shadcn FieldDescription (14pt leading-normal muted-foreground).
func MutedLabel(c *ui.Context, text string) ui.Element {
	g := GeoOf()
	return ui.Text(c, text).
		Font(theme.UIFamily()).
		FontSize(g.Text).
		FixedLineHeight(g.Text * 1.5).
		TextColor(ColorMutedForeground())
}

// DisabledLabel renders a label dimmed to 50% opacity.
func DisabledLabel(c *ui.Context, text string) ui.Element {
	return Label(c, text).Opacity(0.5)
}

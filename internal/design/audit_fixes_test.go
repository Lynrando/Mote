package design

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

func TestAuditA06GlassIdempotencyCardStateDrawerAndTokens(t *testing.T) {
	// Re-applying ApplyLiquidGlass must clear prior shadows so pixel output is byte-identical.
	for _, dark := range []bool{false, true} {
		theme.WithDark(dark, func() {
			render := func(passes int) []byte {
				tt := ui.NewTesterWith(func(c *ui.Context) {
					ui.Box(c).Fill().Center().Background(ColorSurfaceCompanionBackdrop()).Children(func() {
						box := ui.Box(c).Key("card").Size(120, 80)
						for i := 0; i < passes; i++ {
							ApplyLiquidGlass(c, box, GlassDrawer, SurfaceRadiusDrawer)
						}
					})
				}, 200, 160, ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				tt.Frame()
				return tt.Image().Pix
			}
			once := render(1)
			twice := render(2)
			if !bytes.Equal(once, twice) {
				t.Fatalf("dark=%v: applying ApplyLiquidGlass twice altered pixels (shadow stacking)", dark)
			}
		})
	}

	// ApplyGlassCardState preserves exact bounds (0pt border reflow) and paints a crisp outer accent ring when selected.
	for _, dark := range []bool{false, true} {
		theme.WithDark(dark, func() {
			var boundsRest, boundsHover, boundsSel ui.Rect
			renderState := func(selected, hovered bool, out *ui.Rect) *ui.Tester {
				tt := ui.NewTesterWith(func(c *ui.Context) {
					ui.Box(c).Fill().Center().Background(ColorSurfaceHomeCanvas()).Children(func() {
						card := ui.Box(c).Key("gcard").Size(120, 80)
						ApplyGlassCardState(c, card, SurfaceRadiusCard(), selected, hovered)
						*out = card.LayoutBounds()
					})
				}, 200, 160, ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				tt.Frame()
				tt.Frame()
				return tt
			}
			renderState(false, false, &boundsRest)
			renderState(false, true, &boundsHover)
			ttSel := renderState(true, false, &boundsSel)
			if boundsRest != boundsHover || boundsRest != boundsSel {
				t.Fatalf("dark=%v: card bounds shifted across states: rest=%+v hover=%+v sel=%+v",
					dark, boundsRest, boundsHover, boundsSel)
			}
			// Sample 1px outside the left midpoint of the selected card: must show blue accent ring (B > R + 40).
			img := ttSel.Image()
			px := img.RGBAAt(int(boundsSel.X)-1, int(boundsSel.Y+boundsSel.H/2))
			if int(px.B) <= int(px.R)+40 {
				t.Fatalf("dark=%v: expected crisp blue outer accent ring at (%d,%d), got %+v",
					dark, int(boundsSel.X)-1, int(boundsSel.Y+boundsSel.H/2), px)
			}
		})
	}

	// NewDrawer enters InRaised and renders a single GlassDrawer pass matching ApplyDrawerSurface.
	wasRaised := false
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Fill().Background(ColorSurfaceWindowBackdrop()).Children(func() {
			NewDrawer("hist-drawer").Width(280).Render(c, func(c *ui.Context) {
				wasRaised = IsRaised()
				ui.Text(c, "History")
			})
		})
	}, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	if !wasRaised {
		t.Fatal("NewDrawer body did not run inside InRaised")
	}

	// Companion backdrop and non-glass search pill hover fallback tokens.
	for _, dark := range []bool{false, true} {
		theme.WithDark(dark, func() {
			_, restFallback, _, _ := glassSpecFor(GlassPillInteractive, dark)
			hoverFallback := ColorSearchPillFallbackHover()
			if hoverFallback.A != 255 || hoverFallback == restFallback || hoverFallback.B <= hoverFallback.R {
				t.Fatalf("dark=%v: ColorSearchPillFallbackHover()=%+v must be opaque cool-blue distinct from %+v",
					dark, hoverFallback, restFallback)
			}
		})
	}
	theme.WithDark(false, func() {
		assertColor(t, "light companion backdrop", ColorSurfaceCompanionBackdrop(), theme.Hex(0xf5f9ff))
	})
	theme.WithDark(true, func() {
		assertColor(t, "dark companion backdrop", ColorSurfaceCompanionBackdrop(), theme.Hex(0x141a28))
	})
}

func TestAuditA07CardStandaloneToastAndWashContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		theme.WithDark(dark, func() {
			// Translucent raised washes keep >= 4.5:1 foreground contrast over GlassPopover fallback.
			popBase := toastGlassBaseColor(dark)
			if popBase.B <= popBase.R {
				t.Fatalf("dark=%v: toast glass base %+v should keep cool-blue tint (B > R)", dark, popBase)
			}
			for name, wash := range map[string]ui.Color{
				"hover":  ColorWashHover(),
				"active": ColorWashActive(),
			} {
				if wash.A == 255 {
					t.Fatalf("dark=%v: %s wash must be translucent", dark, name)
				}
				comp := wash.Over(popBase)
				if cr := theme.Contrast(ColorAccentForeground(), comp); cr < 4.5 {
					t.Fatalf("dark=%v: %s wash contrast %.2f < 4.5 over %+v", dark, name, cr, popBase)
				}
			}

			// Both Card and standalone Toast render distinct pixels in live glass and ReduceTransparency modes.
			for _, reduce := range []bool{false, true} {
				tt := ui.NewTesterWith(func(c *ui.Context) {
					ui.Column(c).Fill().Padding(24).Gap(16).Background(ColorSurfaceWindowBackdrop()).Children(func() {
						Card(c, "audit-card", func(c *ui.Context) {
							ui.Box(c).Size(160, 48)
						})
						NewToast(ToastSuccess, "Saved").CloseButton().Render(c)
					})
				}, 440, 220, ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: reduce},
				})
				tt.Frame()
				img := tt.Image()
				bg := img.RGBAAt(2, 2)
				if got := img.RGBAAt(40, 40); got == bg {
					t.Fatalf("dark=%v reduce=%v: Card center blended identically into background %+v", dark, reduce, bg)
				}
				if got := img.RGBAAt(200, 108); got == bg {
					t.Fatalf("dark=%v reduce=%v: standalone Toast surface missing (matched bg %+v)", dark, reduce, bg)
				}
			}
		})
	}
}

func TestAuditA10A11A13A29GlassCalibrationAndKbdLightBorder(t *testing.T) {
	// A-29: Dark GlassSidebarFloat tint alpha ~0.42 (calmed transparency bleed) and tighter GlassAccent glow.
	spec, _, _, _ := glassSpecFor(GlassSidebarFloat, true)
	if spec.Tint.A < 102 || spec.Tint.A > 114 {
		t.Fatalf("dark GlassSidebarFloat tint alpha = %d, want ~107 (0.42)", spec.Tint.A)
	}
	if spec.Clarity >= 0.46 {
		t.Fatalf("dark GlassSidebarFloat clarity = %.2f, expected calmer clarity < 0.46", spec.Clarity)
	}
	for name, sh := range map[string]ShadowSpec{
		"light": shadowTahoeAccentLight[1],
		"dark":  shadowTahoeAccentDark[1],
	} {
		if sh.Blur < 14 || sh.Blur > 16 {
			t.Fatalf("GlassAccent %s outer shadow blur = %.1f, want 14..16", name, sh.Blur)
		}
		if sh.Color.A < 60 || sh.Color.A > 72 {
			t.Fatalf("GlassAccent %s outer shadow alpha = %d, want 61..71 (0.24..0.28)", name, sh.Color.A)
		}
	}

	// A-11: Kbd uses 5pt corner radius and renders a distinct tinted bordered cap on Light raised glass.
	if kbdRadius != 5 {
		t.Fatalf("kbdRadius = %.1f, want 5", kbdRadius)
	}
	theme.WithDark(false, func() {
		tt := ui.NewTesterWith(func(c *ui.Context) {
			ui.Row(c).Fill().Padding(16).Background(theme.Hex(N0)).Children(func() {
				InRaised(func() {
					Kbd(c, "K")
				})
			})
		}, 120, 64, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()
		r, ok := tt.Find("K")
		if !ok {
			t.Fatal("expected Kbd text 'K'")
		}
		img := tt.Image()
		edge := img.RGBAAt(int(r.X)-2, int(r.Y+r.H/2))
		if edge == img.RGBAAt(2, 2) {
			t.Fatalf("light raised Kbd edge %+v blended invisibly into white backdrop", edge)
		}
	})

	// A-10 & A-13: ApplyGlassBubblePillFor renders distinct opaque fallback under ReduceTransparency.
	for _, dark := range []bool{false, true} {
		theme.WithDark(dark, func() {
			renderPill := func(reduce bool) []byte {
				tt := ui.NewTesterWith(func(c *ui.Context) {
					ui.Box(c).Fill().Center().Background(ColorSurfaceWindowBackdrop()).Children(func() {
						pill := ui.Box(c).Key("pill").Size(90, 28).Radius(RadiusPill)
						ApplyGlassBubblePillFor(c, pill)
					})
				}, 140, 72, ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: reduce},
				})
				tt.Frame()
				return tt.Image().Pix
			}
			if bytes.Equal(renderPill(false), renderPill(true)) {
				t.Fatalf("dark=%v: ApplyGlassBubblePillFor ignored ReduceTransparency fallback", dark)
			}
		})
	}
}

func TestAuditA24GeoScaleLineHeightsAndShortcutFormatting(t *testing.T) {
	defer theme.SetUIFontScale("")

	theme.SetUIFontScale("")
	if got := GeoOf(); got != G {
		t.Fatalf("default GeoOf() drifted from baseline G: got %+v, want %+v", got, G)
	}
	theme.SetUIFontScale("small")
	gSmall := GeoOf()
	if !(gSmall.Text < G.Text && gSmall.TextXS < G.TextXS && gSmall.ButtonH < G.ButtonH) {
		t.Fatalf("small GeoOf() did not scale down: %+v vs %+v", gSmall, G)
	}
	theme.SetUIFontScale("large")
	gLarge := GeoOf()
	if !(gLarge.Text > G.Text && gLarge.TextXS > G.TextXS && gLarge.ButtonH > G.ButtonH) {
		t.Fatalf("large GeoOf() did not scale up: %+v vs %+v", gLarge, G)
	}
	theme.SetUIFontScale("")

	// Label and non-alert Dialog title default to TextSMLine (20pt) instead of cramped 1:1 14pt.
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(16).Gap(8).Children(func() {
			Label(c, "中文标签 Label")
			NewDialog("lh-dlg").Title("中文标题 Title").Render(c, nil)
		})
	}, 560, 260, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	if r, ok := tt.Find("中文标签 Label"); !ok || r.H < TextSMLine-0.5 {
		t.Fatalf("Label line rect = (%+v, ok=%v), want H >= %.1f", r, ok, TextSMLine)
	}
	if r, ok := tt.Find("中文标题 Title"); !ok || r.H < TextSMLine-0.5 {
		t.Fatalf("Dialog title rect = (%+v, ok=%v), want H >= %.1f", r, ok, TextSMLine)
	}

	strCases := []struct {
		in    string
		linux string
		win   string
	}{
		{"⌘K", "Ctrl+K", "Ctrl+K"},
		{"⌘⇧N", "Ctrl+Shift+N", "Ctrl+Shift+N"},
		{"⌘ ⇧ H", "Ctrl+Shift+H", "Ctrl+Shift+H"},
		{"⌥Space", "Alt+Space", "Alt+Space"},
		{"⌃Tab", "Ctrl+Tab", "Ctrl+Tab"},
		{"⌘↵", "Ctrl+Enter", "Ctrl+Enter"},
		{"⌘⌫", "Ctrl+Backspace", "Ctrl+Backspace"},
		{"⎋", "Esc", "Esc"},
		{"⌘", "Ctrl", "Ctrl"},
		{"⌘⇧", "Ctrl+Shift", "Ctrl+Shift"},
		{"⌘+", "Ctrl++", "Ctrl++"},
		{"Esc", "Esc", "Esc"},
		{"", "", ""},
	}
	for _, tc := range strCases {
		if got := formatShortcutForOS(tc.in, "darwin"); got != tc.in {
			t.Errorf("darwin formatShortcutForOS(%q) = %q, want unchanged", tc.in, got)
		}
		if got := formatShortcutForOS(tc.in, "linux"); got != tc.linux {
			t.Errorf("linux formatShortcutForOS(%q) = %q, want %q", tc.in, got, tc.linux)
		}
		if got := formatShortcutForOS(tc.in, "windows"); got != tc.win {
			t.Errorf("windows formatShortcutForOS(%q) = %q, want %q", tc.in, got, tc.win)
		}
	}

	if got := formatShortcutTokensForOS("⌘⇧H", "darwin"); !reflect.DeepEqual(got, []string{"⌘", "⇧", "H"}) {
		t.Errorf("darwin tokens(⌘⇧H) = %v", got)
	}
	if got := formatShortcutTokensForOS("⌘⇧H", "linux"); !reflect.DeepEqual(got, []string{"Ctrl", "Shift", "H"}) {
		t.Errorf("linux tokens(⌘⇧H) = %v", got)
	}
	if got := formatShortcutTokensForOS("⌘+", "windows"); !reflect.DeepEqual(got, []string{"Ctrl", "+"}) {
		t.Errorf("windows tokens(⌘+) = %v", got)
	}
}

func TestAuditA32A33MotionRadiusAndDestructiveDialogGuard(t *testing.T) {
	if tr := TransitionDrawerRight(); tr.Width {
		t.Fatal("TransitionDrawerRight().Width must be false so AnimLayout solely drives width")
	}
	if tr := TransitionPopoverDirectional(false); tr.Enter.Scale != 0 || tr.Exit.Scale != 0 || tr.Enter.Y >= 0 {
		t.Fatalf("TransitionPopoverDirectional(false) = (enter=%+v exit=%+v), want pure downward translate with Scale=0", tr.Enter, tr.Exit)
	}
	if tr := TransitionPopoverDirectional(true); tr.Enter.Scale != 0 || tr.Exit.Scale != 0 || tr.Enter.Y <= 0 {
		t.Fatalf("TransitionPopoverDirectional(true) = (enter=%+v exit=%+v), want pure upward translate with Scale=0", tr.Enter, tr.Exit)
	}
	if SurfaceRadiusToast != 24 {
		t.Fatalf("SurfaceRadiusToast = %v, want 24", SurfaceRadiusToast)
	}

	// Destructive dialog refuses to bind bare KeyEnter while retaining KeyEscape.
	entered, escaped := 0, 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Overlay(c, func() {
			Scrim(c, "dest-scrim", nil, func(c *ui.Context) {
				NewAlertDialog("dest-dlg").
					Title("Delete permanently?").
					Destructive(true).
					OnEnter(func() { entered++ }).
					OnEscape(func() { escaped++ }).
					Render(c, nil)
			})
		})
	}, 600, 400, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if entered != 0 {
		t.Fatalf("destructive dialog fired OnEnter on bare KeyEnter (%d times)", entered)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if escaped != 1 {
		t.Fatalf("destructive dialog OnEscape count = %d, want 1", escaped)
	}

	// ApplyGlassIslandSurface in Dark non-shader mode stays idempotent without stacking light shadows.
	theme.WithDark(true, func() {
		render := func(calls int) []byte {
			tt := ui.NewTesterWith(func(c *ui.Context) {
				ui.Box(c).Fill().Center().Background(ColorSurfaceWindowBackdrop()).Children(func() {
					el := ui.Box(c).Key("island").Size(120, 80)
					for i := 0; i < calls; i++ {
						ApplyGlassIslandSurface(c, el, SurfaceRadiusIsland, ColorSurfaceCanvas(), false)
					}
				})
			}, 200, 160, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
			tt.Frame()
			return tt.Image().Pix
		}
		if !bytes.Equal(render(1), render(2)) {
			t.Fatal("ApplyGlassIslandSurface stacked shadows on repeat dark non-shader call")
		}
	})
}

func TestAuditA34PopoverMenuNavModalTraversalAndNestedEscape(t *testing.T) {
	items := []string{"One", "Two", "Three"}
	idx := 0
	selectedIdx := -1
	submenuIdx := -1
	parentClosed := 0
	outerOpen := true
	innerOpen := false
	bgHits := 0

	tt := ui.NewTesterWith(func(c *ui.Context) {
		c.OnWindowShortcut(0, ui.KeyDown, func() { bgHits++ })
		ui.Box(c).Fill()
		if outerOpen {
			ui.Overlay(c, func() {
				NewPopover("outer-menu").
					Menu().
					MenuNav(MenuNav{
						Count:     len(items),
						Index:     idx,
						OnIndex:   func(next int) { idx = next },
						OnSelect:  func(i int) { selectedIdx = i },
						OnClose:   func() { outerOpen = false },
						OnSubmenu: func(i int) { submenuIdx = i; innerOpen = true },
					}).
					Render(c, func(c *ui.Context) {
						for i, label := range items {
							NewMenuItem("m-" + label).Label(label).Selected(idx == i).Render(c)
						}
					})
			})
		}
		if innerOpen {
			ui.Overlay(c, func() {
				NewPopover("inner-menu").
					Menu().
					MenuNav(MenuNav{
						Count:        1,
						Index:        0,
						OnClose:      func() { innerOpen = false },
						OnParentMenu: func() { parentClosed++; innerOpen = false },
					}).
					Render(c, func(c *ui.Context) {
						NewMenuItem("sub-1").Label("Sub").Selected(true).Render(c)
					})
			})
		}
	}, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	tt.Frame()
	tt.Key(0, ui.KeyUp) // wrap 0 -> 2
	tt.Frame()
	if idx != 2 {
		t.Fatalf("after KeyUp wrap, idx = %d, want 2", idx)
	}
	if bgHits != 0 {
		t.Fatalf("background shortcut leaked through modal MenuNav (%d hits)", bgHits)
	}
	tt.Key(0, ui.KeyDown) // wrap 2 -> 0
	tt.Frame()
	if idx != 0 {
		t.Fatalf("after KeyDown wrap, idx = %d, want 0", idx)
	}
	tt.Key(0, ui.KeyDown) // 0 -> 1
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if selectedIdx != 1 {
		t.Fatalf("after KeyEnter, selectedIdx = %d, want 1", selectedIdx)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if submenuIdx != 1 || !innerOpen {
		t.Fatalf("after KeyRight, submenuIdx=%d innerOpen=%v, want 1/true", submenuIdx, innerOpen)
	}
	tt.Key(0, ui.KeyEscape) // dismisses only the topmost inner menu
	tt.Frame()
	if innerOpen || !outerOpen {
		t.Fatalf("nested KeyEscape closed wrong layers: innerOpen=%v outerOpen=%v", innerOpen, outerOpen)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if parentClosed != 1 || innerOpen || !outerOpen {
		t.Fatalf("KeyLeft failed: parentClosed=%d innerOpen=%v outerOpen=%v", parentClosed, innerOpen, outerOpen)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if outerOpen {
		t.Fatal("expected outer menu to close on KeyEscape")
	}

	// Verify keyboard traversal inside a constrained Fit() popover scrolls an off-screen selected item into view.
	scrollIdx := 0
	ttScroll := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Fill()
		ui.Overlay(c, func() {
			NewPopover("scroll-menu").
				Menu().
				Fit(96).
				Width(180).
				MenuNav(MenuNav{
					Count:   12,
					Index:   scrollIdx,
					OnIndex: func(next int) { scrollIdx = next },
				}).
				Render(c, func(c *ui.Context) {
					for i := 0; i < 12; i++ {
						label := string(rune('A' + i))
						NewMenuItem("sm-" + label).Label("Item " + label).Selected(scrollIdx == i).Render(c)
					}
				})
		})
	}, 300, 240, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttScroll.Frame()
	ttScroll.Key(0, ui.KeyUp) // wrap from 0 -> 11 (Item L at the bottom)
	ttScroll.Frame()
	ttScroll.Frame()
	if scrollIdx != 11 {
		t.Fatalf("scroll menu wrap idx = %d, want 11", scrollIdx)
	}
	rLast, ok := ttScroll.Find("Item L")
	if !ok || rLast.Y+rLast.H > 100 {
		t.Fatalf("expected Item L scrolled into 96pt viewport, got rect=(%+v, ok=%v)", rLast, ok)
	}
}

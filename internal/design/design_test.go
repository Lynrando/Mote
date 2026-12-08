package design

import (
	"image"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/egoist/mygo/ui"
)

func assertColor(t *testing.T, name string, got, want ui.Color) {
	t.Helper()
	if got.R != want.R || got.G != want.G || got.B != want.B || got.A != want.A {
		t.Errorf("%s = rgba(%d,%d,%d,%d), want rgba(%d,%d,%d,%d)",
			name, got.R, got.G, got.B, got.A, want.R, want.G, want.B, want.A)
	}
}

func assertNear(t *testing.T, name string, got, want, tol float32) {
	t.Helper()
	if float32(math.Abs(float64(got-want))) > tol {
		t.Errorf("%s = %v, want %v (tol %v)", name, got, want, tol)
	}
}

func hasNonUniformPixels(img *image.RGBA) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	if b.Empty() {
		return false
	}
	r0, g0, b0 := img.Pix[0], img.Pix[1], img.Pix[2]
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			off := img.PixOffset(x, y)
			if img.Pix[off] != r0 || img.Pix[off+1] != g0 || img.Pix[off+2] != b0 {
				return true
			}
		}
	}
	return false
}

// ---- 1. Tokens, Colors, Chips, Geo, InRaised ----

func TestTokensLightAndDark(t *testing.T) {
	// Neutral ramp spot-checks.
	if N0 != 0xffffff || N50 != 0xfafafa || N100 != 0xf5f5f5 || N200 != 0xe5e5e5 ||
		N300 != 0xd4d4d4 || N400 != 0xa1a1a1 || N500 != 0x737373 || N600 != 0x525252 ||
		N700 != 0x404040 || N800 != 0x262626 || N900 != 0x171717 || N950 != 0x0a0a0a {
		t.Fatal("neutral ramp constant mismatch")
	}

	// Multiplicative Alpha helper.
	halfWhite := Alpha(theme.Hex(N0), 0.5)
	quarterWhite := Alpha(halfWhite, 0.5)
	if quarterWhite.A < 63 || quarterWhite.A > 65 {
		t.Errorf("multiplicative Alpha(0.5, 0.5).A = %d, want ~64", quarterWhite.A)
	}
	if Alpha(theme.Hex(N0), -1).A != 0 || Alpha(theme.Hex(N0), 2).A != 255 {
		t.Error("Alpha did not clamp out-of-range inputs")
	}

	// Light mode semantic colors.
	theme.WithDark(false, func() {
		assertColor(t, "light foreground", ColorForeground(), theme.Hex(0x0a0a0a))
		assertColor(t, "light background", ColorBackground(), theme.BgBody())
		assertColor(t, "light popover", ColorPopover(), theme.Hex(0xffffff))
		assertColor(t, "light card", ColorCard(), theme.Hex(0xffffff))
		assertColor(t, "light primary", ColorPrimary(), theme.Hex(0x171717))
		assertColor(t, "light primary_fg", ColorPrimaryForeground(), theme.Hex(0xfafafa))
		assertColor(t, "light secondary", ColorSecondary(), theme.Hex(0xf5f5f5))
		assertColor(t, "light secondary_fg", ColorSecondaryForeground(), theme.Hex(0x171717))
		assertColor(t, "light muted", ColorMuted(), theme.Hex(0xf5f5f5))
		assertColor(t, "light muted_fg", ColorMutedForeground(), theme.Hex(0x737373))
		assertColor(t, "light placeholder", ColorPlaceholder(), ColorMutedForeground())
		assertColor(t, "light accent", ColorAccent(), theme.Hex(0xf5f5f5))
		assertColor(t, "light accent_hover", ColorAccentHover(), ColorAccent())
		assertColor(t, "light accent_fg", ColorAccentForeground(), theme.Hex(0x171717))
		assertColor(t, "light destructive", ColorDestructive(), theme.Hex(0xe7000b))
		assertColor(t, "light destructive_soft", ColorDestructiveSoft(), Alpha(theme.Hex(0xe7000b), 0.1))
		assertColor(t, "light destructive_hover", ColorDestructiveHover(), Alpha(theme.Hex(0xe7000b), 0.2))
		assertColor(t, "light border", ColorBorder(), theme.Hex(0xe5e5e5))
		assertColor(t, "light input", ColorInput(), theme.Hex(0xe5e5e5))
		assertColor(t, "light ring", ColorRing(), theme.Hex(0xa1a1a1))
		assertColor(t, "light field", ColorField(), theme.Hex(0xffffff))
		assertColor(t, "light field_hover", ColorFieldHover(), theme.Hex(0xffffff))
		assertColor(t, "light muted_half", ColorMutedHalf(), Alpha(theme.Hex(0xf5f5f5), 0.5))
		assertColor(t, "light primary_hover", ColorPrimaryHover(), Alpha(theme.Hex(0x171717), 0.8))
		assertColor(t, "light focus_ring", ColorFocusRing(), Alpha(theme.Hex(0xa1a1a1), 0.5))
		assertColor(t, "light switch_off", ColorSwitchOff(), theme.Hex(0xe5e5e5))
		assertColor(t, "light disabled", ColorDisabled(), Alpha(theme.Hex(0x737373), 0.5))
		assertColor(t, "light overlay", ColorOverlay(), theme.RGBF(0, 0, 0, 0.1))

		// SecondaryHover is 5% darker than Secondary (#f5f5f5 -> #e9e9e9).
		sh := ColorSecondaryHover()
		if sh.R >= ColorSecondary().R || sh.R != sh.G || sh.G != sh.B {
			t.Errorf("light secondary_hover unexpected: %+v", sh)
		}

		// Chip colors in light mode.
		bg, fg := ChipColors(0)
		assertColor(t, "light chip blue bg", bg, theme.Hex(0xbedbff))
		assertColor(t, "light chip blue fg", fg, theme.Hex(0x193cb8))
		nbg, nfg := ChipNeutral()
		assertColor(t, "light chip neutral bg", nbg, ColorSecondary())
		assertColor(t, "light chip neutral fg", nfg, theme.Hex(0x6b6b6b))
		// Out-of-range chip falls back to neutral.
		obg, ofg := ChipColors(9)
		assertColor(t, "oob chip bg", obg, nbg)
		assertColor(t, "oob chip fg", ofg, nfg)
	})

	// Dark mode semantic colors.
	theme.WithDark(true, func() {
		assertColor(t, "dark foreground", ColorForeground(), theme.Hex(0xfafafa))
		assertColor(t, "dark popover", ColorPopover(), theme.Hex(0x262626))
		assertColor(t, "dark card", ColorCard(), theme.Hex(0x262626))
		assertColor(t, "dark primary", ColorPrimary(), theme.Hex(0xe5e5e5))
		assertColor(t, "dark primary_fg", ColorPrimaryForeground(), theme.Hex(0x171717))
		assertColor(t, "dark secondary", ColorSecondary(), theme.Hex(0x262626))
		assertColor(t, "dark secondary_fg", ColorSecondaryForeground(), theme.Hex(0xfafafa))
		assertColor(t, "dark muted", ColorMuted(), theme.Hex(0x262626))
		assertColor(t, "dark muted_fg", ColorMutedForeground(), theme.Hex(0xa1a1a1))
		assertColor(t, "dark accent", ColorAccent(), theme.Hex(0x404040))
		assertColor(t, "dark accent_hover", ColorAccentHover(), Alpha(theme.Hex(0xffffff), 0.06))
		assertColor(t, "dark accent_fg", ColorAccentForeground(), theme.Hex(0xfafafa))
		assertColor(t, "dark destructive", ColorDestructive(), theme.Hex(0xff6467))
		assertColor(t, "dark destructive_soft", ColorDestructiveSoft(), Alpha(theme.Hex(0xff6467), 0.2))
		assertColor(t, "dark destructive_hover", ColorDestructiveHover(), Alpha(theme.Hex(0xff6467), 0.3))
		assertColor(t, "dark border", ColorBorder(), Alpha(theme.Hex(0xffffff), 0.10))
		assertColor(t, "dark input", ColorInput(), Alpha(theme.Hex(0xffffff), 0.15))
		assertColor(t, "dark ring", ColorRing(), theme.Hex(0x737373))
		// input/30 = 15% * 30% = ~4.5% white (A ~ 11).
		assertColor(t, "dark field", ColorField(), Alpha(ColorInput(), 0.30))
		if ColorField().A > 15 {
			t.Errorf("dark field alpha should be ~11 (input/30), got %d", ColorField().A)
		}
		assertColor(t, "dark field_hover", ColorFieldHover(), Alpha(ColorInput(), 0.50))
		assertColor(t, "dark switch_off", ColorSwitchOff(), Alpha(ColorInput(), 0.8))
		assertColor(t, "dark overlay", ColorOverlay(), theme.RGBF(0, 0, 0, 0.1))

		// SecondaryHover in dark mode is 5% lighter than #262626.
		sh := ColorSecondaryHover()
		if sh.R <= ColorSecondary().R || sh.R != sh.G || sh.G != sh.B {
			t.Errorf("dark secondary_hover unexpected: %+v", sh)
		}

		// Chip colors in dark mode.
		bg, fg := ChipColors(4) // Rose
		assertColor(t, "dark chip rose bg", bg, Alpha(theme.Hex(0x4d0218), 0.6))
		assertColor(t, "dark chip rose fg", fg, theme.Hex(0xff637e))
		nbg, nfg := ChipNeutral()
		assertColor(t, "dark chip neutral bg", nbg, ColorSecondary())
		assertColor(t, "dark chip neutral fg", nfg, ColorMutedForeground())
	})

	// Vega geometry anchored on R=12.
	g := GeoOf()
	if R != 12 || g.ButtonH != 36 || g.ButtonR != 10 || g.ButtonSmH != 32 || g.ToolH != 28 ||
		g.FieldH != 36 || g.FieldSmH != 32 || g.MenuR != 10 || g.MenuPad != 4 || g.MenuRowH != 32 ||
		g.MenuRowR != 8 || g.PopoverPad != 16 || g.DialogR != 16 || g.DialogPad != 24 ||
		g.CardR != 16 || g.ItemPx != 16 || g.ItemPy != 14 || g.ToastR != 20 || g.ToastPx != 16 ||
		g.ToastPy != 16 || g.TipR != 10 || g.SegH != 36 || g.SegR != 12 || g.Checkbox != 16 ||
		g.CheckboxR != 4 || g.SwitchW != 32 || g.SwitchH != 18.4 || g.Thumb != 16 ||
		g.BadgeH != 24 || g.BadgePx != 9 || g.BadgeR != RadiusPill ||
		g.SidebarGap != 1 || MenuWSM != 224 || MenuWMD != 256 || MenuWLG != 288 || RadiusPill != 999 {
		t.Fatalf("Vega geometry table mismatch: %+v", g)
	}
}

func TestInRaisedScopingAndPanicSafety(t *testing.T) {
	if IsRaised() {
		t.Fatal("IsRaised() should start false")
	}

	theme.WithDark(true, func() {
		hOut, onOut := ghostFills(false)
		assertColor(t, "dark unraised ghost hover", hOut, ColorMutedHalf())
		assertColor(t, "dark unraised ghost on", onOut, ColorMuted())

		InRaised(func() {
			if !IsRaised() {
				t.Fatal("IsRaised() should be true inside InRaised")
			}
			hIn, onIn := ghostFills(false)
			assertColor(t, "dark raised ghost hover", hIn, ColorAccentHover())
			assertColor(t, "dark raised ghost on", onIn, ColorAccent())

			InRaised(func() {
				if !IsRaised() {
					t.Fatal("nested IsRaised() should be true")
				}
			})
			if !IsRaised() {
				t.Fatal("outer IsRaised() should remain true after inner exits")
			}
		})
	})

	if IsRaised() {
		t.Fatal("IsRaised() should be false after exiting InRaised")
	}

	// Panic safety.
	func() {
		defer func() { _ = recover() }()
		InRaised(func() {
			panic("boom")
		})
	}()
	if IsRaised() {
		t.Fatal("IsRaised() leaked after panic inside InRaised")
	}
}

// ---- 2. Shadow Ladder ----

func TestShadowLadderLightAndDark(t *testing.T) {
	theme.WithDark(false, func() {
		ring := ShadowRing(ColorFocusRing(), 3)
		if ring.X != 0 || ring.Y != 0 || ring.Blur != 0 || ring.Spread != 3 {
			t.Errorf("unexpected ShadowRing: %+v", ring)
		}
		if len(ShadowPlane()) != 2 || ShadowPlane()[1].X != -1 {
			t.Errorf("light ShadowPlane mismatch: %+v", ShadowPlane())
		}
		if len(ShadowXs()) != 1 || len(ShadowRest()) != 1 {
			t.Errorf("light ShadowXs/ShadowRest should have 1 layer")
		}
		if len(ShadowSm()) != 2 {
			t.Errorf("light ShadowSm should have 2 layers, got %d", len(ShadowSm()))
		}
		if len(ShadowSheet()) != 1 || ShadowSheet()[0].Y != 8 || ShadowSheet()[0].Blur != 22 || ShadowSheet()[0].Spread != -2 {
			t.Errorf("light ShadowSheet mismatch: %+v", ShadowSheet())
		}
		if f := ShadowFrame(); len(f) != 3 || f[0].Spread != 0.5 || f[0].Color.R != 0 {
			t.Errorf("light ShadowFrame mismatch: %+v", f)
		}
		if ts := ShadowToast(); len(ts) != 3 || ts[0].Spread != 0.5 || ts[1].Y != 4 || ts[1].Blur != 12 {
			t.Errorf("light ShadowToast mismatch: %+v", ts)
		}
		if pop := ShadowPopover(); len(pop) != 3 || pop[0].Spread != 0.5 || pop[1].Y != 8 || pop[1].Blur != 24 {
			t.Errorf("light ShadowPopover mismatch: %+v", pop)
		}
		if dlg := ShadowDialog(); len(dlg) != 3 || dlg[0].Spread != 0.5 || dlg[1].Y != 24 || dlg[1].Blur != 48 {
			t.Errorf("light ShadowDialog mismatch: %+v", dlg)
		}
		if st := ShadowSticky(); len(st) != 2 || st[0].X != 1 || st[1].X != 1 {
			t.Errorf("light ShadowSticky mismatch: %+v", st)
		}
	})

	theme.WithDark(true, func() {
		if len(ShadowXs()) != 0 {
			t.Errorf("dark ShadowXs should be empty, got %d", len(ShadowXs()))
		}
		if len(ShadowSm()) != 0 {
			t.Errorf("dark ShadowSm should be empty, got %d", len(ShadowSm()))
		}
		// ShadowRest scales alpha 3x in dark mode (0.05 -> 0.15).
		if r := ShadowRest(); len(r) != 1 || r[0].Color.A != theme.RGBF(0, 0, 0, 0.15).A {
			t.Errorf("dark ShadowRest mismatch: %+v", r)
		}
		if f := ShadowFrame(); len(f) != 2 || f[0].Color.R != 255 || f[0].Spread != 0.5 {
			t.Errorf("dark ShadowFrame mismatch: %+v", f)
		}
		if ts := ShadowToast(); len(ts) != 3 || ts[0].Color.R != 255 {
			t.Errorf("dark ShadowToast mismatch: %+v", ts)
		}
		if pop := ShadowPopover(); len(pop) != 2 || pop[0].Color.R != 255 || pop[1].Y != 12 || pop[1].Blur != 32 {
			t.Errorf("dark ShadowPopover mismatch: %+v", pop)
		}
		if dlg := ShadowDialog(); len(dlg) != 2 || dlg[0].Color.R != 255 || dlg[1].Y != 24 || dlg[1].Blur != 48 {
			t.Errorf("dark ShadowDialog mismatch: %+v", dlg)
		}
	})
}

// ---- 3. Geometry Helpers (Menu, Toolbar, Scroll) ----

func TestMenuGeometryAndGracePolygon(t *testing.T) {
	vp := Size{W: 800, H: 600}

	// Fits below trigger.
	pos, above := Hang(ui.Rect{X: 100, Y: 100, W: 80, H: 36}, AlignStart, 200, vp)
	if above {
		t.Error("expected menu to open below trigger when plenty of room")
	}
	assertNear(t, "hang below x", pos.X, 100, 0.01)
	assertNear(t, "hang below y", pos.Y, 140, 0.01)

	// Near bottom: flips above trigger, AlignEnd aligns to right edge.
	pos, above = Hang(ui.Rect{X: 500, Y: 520, W: 100, H: 36}, AlignEnd, 200, vp)
	if !above {
		t.Error("expected menu to flip above trigger near viewport bottom")
	}
	assertNear(t, "hang above x", pos.X, 600, 0.01)
	assertNear(t, "hang above y", pos.Y, 516, 0.01)

	// Clamps x to MenuEdge when anchor is past edge.
	pos, _ = Hang(ui.Rect{X: -20, Y: 100, W: 40, H: 32}, AlignStart, 100, vp)
	assertNear(t, "clamped x", pos.X, MenuEdge, 0.01)

	// MenuRoom respects minimum height.
	assertNear(t, "room below", MenuRoom(ui.Point{X: 100, Y: 140}, false, 600), 600-140-MenuEdge, 0.01)
	assertNear(t, "room min clamp", MenuRoom(ui.Point{X: 100, Y: 590}, false, 600), MenuRowHMin, 0.01)

	// Ported Radix pointer grace polygon tests (right and left).
	subRight := ui.Rect{X: 404, Y: 96, W: 200, H: 200}
	polyRight := GraceArea(ui.Point{X: 400, Y: 116}, subRight, true)
	if !InPolygon(ui.Point{X: 402, Y: 116}, polyRight[:]) {
		t.Error("point heading into right submenu should be inside grace polygon")
	}
	if !InPolygon(ui.Point{X: 403, Y: 270}, polyRight[:]) {
		t.Error("diagonal toward right submenu bottom corner should be inside grace polygon")
	}
	if !InPolygon(ui.Point{X: 396, Y: 116}, polyRight[:]) {
		t.Error("bleed behind exit should be inside grace polygon")
	}
	if InPolygon(ui.Point{X: 390, Y: 116}, polyRight[:]) {
		t.Error("point back over row should be outside grace polygon")
	}
	if InPolygon(ui.Point{X: 402, Y: 60}, polyRight[:]) {
		t.Error("point above submenu should be outside grace polygon")
	}

	subLeft := ui.Rect{X: 396, Y: 46, W: 200, H: 124}
	polyLeft := GraceArea(ui.Point{X: 610, Y: 52}, subLeft, false)
	if !InPolygon(ui.Point{X: 598, Y: 50}, polyLeft[:]) {
		t.Error("point heading into left submenu should be inside grace polygon")
	}
	if !InPolygon(ui.Point{X: 613, Y: 52}, polyLeft[:]) {
		t.Error("bleed behind left exit should be inside grace polygon")
	}
	if InPolygon(ui.Point{X: 620, Y: 52}, polyLeft[:]) {
		t.Error("point back over row should be outside left grace polygon")
	}

	// ToolbarLayout exact math.
	offsets, total := ToolbarLayout([]float32{ToolbarWDropdown, ToolbarWSeparator, ToolbarWToggle, ToolbarWButton, ToolbarWSplit})
	wantOffsets := []float32{4, 56, 61, 101, 137}
	for i, want := range wantOffsets {
		assertNear(t, "toolbar offset", offsets[i], want, 0.01)
	}
	assertNear(t, "toolbar totalW", total, 137+64+4, 0.01)

	// Scroll helpers.
	assertNear(t, "ScrollEndsFor(0)", ScrollEndsFor(0), ScrollPad, 0.01)
	assertNear(t, "ScrollEndsFor(10)", ScrollEndsFor(10), 10+ScrollPad, 0.01)
	assertNear(t, "ScrollRoomFor(4)", ScrollRoomFor(4), 8, 0.01)
	assertNear(t, "ScrollRoomFor(16)", ScrollRoomFor(16), 0, 0.01)
	if runtime.GOOS == "darwin" && ScrollWindowR != 18 {
		t.Errorf("darwin ScrollWindowR = %v, want 18", ScrollWindowR)
	}
	theme.WithDark(false, func() {
		rest := ScrollThumbTone(0, 1)
		held := ScrollThumbTone(1, 1)
		if rest.A == 0 || rest.A == 255 {
			t.Errorf("light scroll rest alpha = %d, want translucent (0 < A < 255)", rest.A)
		}
		if held.A <= rest.A {
			t.Errorf("light scroll held alpha (%d) should exceed rest (%d)", held.A, rest.A)
		}
		solid := ScrollSolidTone(0.5, 1)
		if solid.A != 255 {
			t.Errorf("ScrollSolidTone alpha = %d, want 255", solid.A)
		}
		st := ScrollbarStyle(G.MenuR)
		if st.TrackWidth != ScrollBarW || st.ThumbWidth != ScrollThumb || st.MinLength != ScrollMin || st.Track != (ui.Color{}) {
			t.Errorf("unexpected ScrollbarStyle: %+v", st)
		}
	})
	theme.WithDark(true, func() {
		rest := ScrollThumbTone(0, 1)
		held := ScrollThumbTone(1, 1)
		if held.A <= rest.A {
			t.Errorf("dark scroll held alpha (%d) should exceed rest (%d)", held.A, rest.A)
		}
	})
}

// ---- 4. Comprehensive Headless Render Tests (Light + Dark) ----

func TestRenderAllComponentsLightAndDark(t *testing.T) {
	for _, dark := range []bool{false, true} {
		modeName := "Light"
		if dark {
			modeName = "Dark"
		}
		t.Run(modeName, func(t *testing.T) {
			theme.WithDark(dark, func() {
				textVal := "Hello Mote"
				areaVal := "Multi-line\ncontent"
				toaster := NewToaster()
				toaster.Show(NewToast(ToastInfo, "Background info").Description("Secondary detail"))
				toaster.Show(NewToast(ToastSuccess, "Saved").Action("Undo", func() {}).CloseButton())

				var raisedInsideCard, raisedInsidePopover, raisedInsideDialog, raisedInsideToolbar bool

				tt := ui.NewTester(func(c *ui.Context) {
					ui.Column(c).Fill().Background(ColorBackground()).Padding(12).Gap(12).Children(func() {
						// Base: Icon + Tooltip
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							Icon(c, "doc", 16, ColorForeground())
							Tooltip(c, "Line 1\nLine 2")
						})

						// Buttons: all 6 variants × 5 sizes + states
						variants := []ButtonVariant{ButtonPrimary, ButtonOutline, ButtonSecondary, ButtonGhost, ButtonDestructive, ButtonLink}
						sizes := []ButtonSize{ButtonLg, ButtonDefault, ButtonSm, ButtonTool, ButtonXs}
						ui.Row(c).Gap(4).Wrap().Children(func() {
							for vi, v := range variants {
								for si, sz := range sizes {
									NewButton(string(rune('a'+vi))+string(rune('0'+si)), v).
										Size(sz).
										Label("Btn").
										Icon("check").
										Render(c)
								}
							}
							PrimaryButton("b-icon-only").Size(ButtonXs).Icon("plus").Render(c)
							GhostButton("b-selected").Icon("search").Selected(true).OnWash().KeepFocus().Render(c)
							OutlineButton("b-still").Icon("chevron-down").IconEnd("chevron-down").Still().HoverPreview(true).JustifyStart().Width(100).Render(c)
							DestructiveButton("b-disabled").Label("Off").Disabled(true).Render(c)
						})

						// Fields, Textarea, Labels
						ui.Row(c).Gap(8).Children(func() {
							TextField(c, "tf-1", &textVal, "Placeholder", WithFieldWidth(140), WithLeadingIcon("search"))
							TextField(c, "tf-err", &textVal, "Err", WithFieldSize(FieldSm), WithFieldInvalid(true), WithFieldWidth(100))
							SelectValueField("sel-1", "Option A").Width(120).Render(c, nil)
							TextAreaField(c, "ta-1", &areaVal, "Notes", WithFieldWidth(140), WithFieldMinHeight(64))
							Label(c, "Title")
							MutedLabel(c, "Desc")
							DisabledLabel(c, "Disabled")
						})

						// Controls
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							Checkbox(c, false)
							Checkbox(c, true)
							Checkbox(c, false, WithPartial(true))
							Checkbox(c, true, WithCheckboxDisabled(true))
							Radio(c, false)
							Radio(c, true)
							Radio(c, true, WithRadioDisabled(true))
							Switch(c, "sw-off", false)
							Switch(c, "sw-on", true)
							Switch(c, "sw-dis", true, WithSwitchDisabled(true))
							SegmentedOf(c, "seg-txt", []string{"Day", "Week"}, 0, nil)
							NewSegmented("seg-ico").
								Add(NewSegment("g", "").Icon("view-grid").Selected(true)).
								Add(NewSegment("l", "").Icon("view-list")).
								Render(c)
							Swatch(c, "sw-c1", theme.Hex(0x3a85f7), 22, true, nil, nil)
							Swatch(c, "sw-c2", theme.Hex(0xe7000b), 22, false, nil, nil)
							Slider(c, "sl-1", 0.4, WithSliderWidth(100))
							Slider(c, "sl-mix", 0.5, WithSliderMixed(true), WithSliderWidth(80))
							Slider(c, "sl-dis", 0.7, WithSliderDisabled(true), WithSliderWidth(80))
						})

						// Badges & Kbd
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							NewBadge("Default").Render(c)
							PrimaryBadge("Primary").Render(c)
							OutlineBadge("Outline").Render(c)
							DestructiveBadge("Danger").Render(c)
							ChipBadge("Blue", 0).Closable().Render(c)
							ChipBadge("Neutral", 9).Render(c)
							Kbd(c, "⌘")
							KbdGroup(c, [][]string{{"⌘", "K"}, {"⌘", "S"}})
						})

						// Card + Item + Separator
						Card(c, "card-1", func(c *ui.Context) {
							raisedInsideCard = IsRaised()
							Item(c, "Appearance", "Choose light or dark mode", func(c *ui.Context) {
								GhostButton("card-ghost").Label("Edit").Render(c)
							})
							Separator(c)
							ui.Row(c).Height(20).Children(func() {
								VerticalSeparator(c)
							})
						})

						// Popover + MenuItem + MenuLabel + MenuSeparator
						NewPopover("pop-1").Menu().Width(MenuWSM).Fit(140).Render(c, func(c *ui.Context) {
							raisedInsidePopover = IsRaised()
							MenuLabel(c, "Actions")
							NewMenuItem("mi-1").Icon("pen-line").Label("Rename").Shortcut("⌘R").Checked(true).Render(c)
							NewMenuItem("mi-2").Inset().Label("Submenu").Description("Two lines").Submenu(true).Open(true).Render(c)
							NewMenuItem("mi-3").Label("Toggle").Switch(true).Render(c)
							MenuSeparator(c)
							NewMenuItem("mi-4").Icon("bin").Label("Delete").Destructive(true).Render(c)
							NewMenuItem("mi-5").Label("Disabled").Disabled(true).Render(c)
						})

						// Toolbar + Toggle + ButtonGroup + BlockHandle
						NewToolbar("tb-1").Render(c, func(c *ui.Context) {
							raisedInsideToolbar = IsRaised()
							NewToggle("tg-b").Icon("bold").Pressed(true).Render(c)
							NewToggle("tg-i").Size(ToggleDefault).Outline().Label("Italic").Render(c)
							ButtonGroupSeparator(c)
							NewButtonGroup("bg-1").
								Button(OutlineButton("bg-a").Size(ButtonSm).Label("A")).
								Button(OutlineButton("bg-b").Size(ButtonSm).Label("B")).
								Render(c)
							BlockHandle(c, "bh-block", "heading-1", theme.Hex(0x3a85f7), false, nil)
							BlockHandle(c, "bh-empty", "", ui.Color{}, true, nil)
						})

						// Standalone Toast + Scroll container
						NewToast(ToastError, "Failed to sync").Description("Retry later").CloseButton().Render(c)
						ApplyScrollbar(ui.Scroll(c).Key("sc-1").Height(40).FillWidth(), G.CardR).Children(func() {
							ui.Text(c, "Scrollable line 1\nScrollable line 2\nScrollable line 3")
						})

						// Scrim + Dialog + AlertDialog (rendered standalone to avoid blocking earlier content)
						NewDialog("dlg-1").Title("Settings").Description("Configure app").Closable(func() {}).
							Footer(func(c *ui.Context) {
								PrimaryButton("dlg-ok").Label("Save").Render(c)
							}).Render(c, func(c *ui.Context) {
							raisedInsideDialog = IsRaised()
							Label(c, "Body")
						})
						NewAlertDialog("adlg-1").Title("Delete?").Description("Cannot undo").Closable(func() {}).Render(c, nil)
					})

					// Per-window Toaster overlay
					toaster.Render(c)
				}, 1000, 900)

				if !raisedInsideCard || !raisedInsidePopover || !raisedInsideDialog || !raisedInsideToolbar {
					t.Errorf("InRaised flags: card=%v popover=%v dialog=%v toolbar=%v, want all true",
						raisedInsideCard, raisedInsidePopover, raisedInsideDialog, raisedInsideToolbar)
				}
				if IsRaised() {
					t.Error("IsRaised() should be false after frame completes")
				}
				if !hasNonUniformPixels(tt.Image()) {
					t.Error("rendered frame produced uniform/blank image")
				}
				if !tt.HasText("Saved") || !tt.HasText("Appearance") || !tt.HasText("Rename") {
					t.Errorf("expected key rendered texts; got %v", tt.Texts())
				}
			})
		})
	}
}

// ---- 5. Interactive Click, Input, Dialog, Switch, Slider, Toaster Tests ----

func TestInteractiveControls(t *testing.T) {
	theme.WithDark(false, func() {
		clicks := 0
		disabledClicks := 0
		checked := false
		radioPicked := 0
		switched := false
		segPicked := 0
		swatchPicked := 0
		sliderVal := float32(0.25)
		toggleOn := false
		handleClicks := 0
		menuClicks := 0
		disabledMenuClicks := 0
		inputText := ""

		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Padding(16).Gap(10).Children(func() {
				PrimaryButton("act-btn").Label("Fire").OnClick(func() { clicks++ }).Render(c)
				PrimaryButton("dis-btn").Label("Nope").Disabled(true).OnClick(func() { disabledClicks++ }).Render(c)
				TextField(c, "in-field", &inputText, "Type here", WithFieldWidth(200))
				Checkbox(c, checked, WithCheckboxID("cb-1"), WithCheckboxOnClick(func() { checked = !checked })).Label("Accept")
				Radio(c, radioPicked == 1, WithRadioID("rad-1"), WithRadioOnClick(func() { radioPicked = 1 })).Label("ChoiceOne")
				Switch(c, "sw-1", switched, WithSwitchOnChange(func(on bool) { switched = on })).Label("Power")
				SegmentedOf(c, "seg-1", []string{"Alpha", "Beta"}, segPicked, func(i int) { segPicked = i })
				Swatch(c, "swatch-1", theme.Hex(0x3a85f7), 24, swatchPicked == 1, func() { swatchPicked = 1 }, nil).Label("BlueSwatch")
				Slider(c, "slider-1", sliderVal, WithSliderWidth(200), WithSliderOnChange(func(v float32) { sliderVal = v })).Label("Opacity")
				NewToggle("tog-1").Label("Bold").Pressed(toggleOn).OnClick(func() { toggleOn = !toggleOn }).Render(c)
				BlockHandle(c, "bh-1", "doc", ui.Color{}, false, func() { handleClicks++ }).Label("BlockGrip")
				NewPopover("m-1").Menu().Width(180).Render(c, func(c *ui.Context) {
					NewMenuItem("m-ok").Label("Duplicate").OnClick(func() { menuClicks++ }).Render(c)
					NewMenuItem("m-off").Label("Locked").Disabled(true).OnClick(func() { disabledMenuClicks++ }).Render(c)
				})
			})
		}, 600, 700)

		if err := tt.Click("Fire"); err != nil {
			t.Fatalf("click Fire: %v", err)
		}
		if clicks != 1 {
			t.Errorf("clicks = %d, want 1", clicks)
		}

		// Disabled button must not fire.
		if r, ok := tt.Find("Nope"); ok {
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		}
		if disabledClicks != 0 {
			t.Errorf("disabled button fired %d times", disabledClicks)
		}

		// TextField typing updates bound value.
		if r, ok := tt.Find("Type here"); ok {
			tt.ClickAt(r.X+10, r.Y+r.H/2)
			tt.Type("Calm")
		}
		if inputText != "Calm" {
			t.Errorf("inputText = %q, want %q", inputText, "Calm")
		}

		// Checkbox, Radio, Switch (with animation advance).
		if err := tt.Click("Accept"); err != nil {
			t.Fatalf("click Accept: %v", err)
		}
		if !checked {
			t.Error("checkbox did not toggle on")
		}

		if err := tt.Click("ChoiceOne"); err != nil {
			t.Fatalf("click ChoiceOne: %v", err)
		}
		if radioPicked != 1 {
			t.Errorf("radioPicked = %d, want 1", radioPicked)
		}

		if err := tt.Click("Power"); err != nil {
			t.Fatalf("click Power: %v", err)
		}
		if !switched {
			t.Error("switch did not toggle on")
		}
		tt.Advance(80 * time.Millisecond)
		tt.Advance(100 * time.Millisecond)

		// Segmented.
		if err := tt.Click("Beta"); err != nil {
			t.Fatalf("click Beta: %v", err)
		}
		if segPicked != 1 {
			t.Errorf("segPicked = %d, want 1", segPicked)
		}

		// Swatch.
		if err := tt.Click("BlueSwatch"); err != nil {
			t.Fatalf("click BlueSwatch: %v", err)
		}
		if swatchPicked != 1 {
			t.Errorf("swatchPicked = %d, want 1", swatchPicked)
		}

		// Slider click near 75% width.
		if info, ok := tt.Access("Opacity"); ok {
			r := info.Bounds
			tt.ClickAt(r.X+r.W*0.75, r.Y+r.H/2)
		}
		if sliderVal < 0.6 || sliderVal > 0.9 {
			t.Errorf("sliderVal after 75%% click = %v, want ~0.75", sliderVal)
		}

		// Toggle & BlockHandle.
		if err := tt.Click("Bold"); err != nil {
			t.Fatalf("click Bold: %v", err)
		}
		if !toggleOn {
			t.Error("toggle did not flip on")
		}
		if err := tt.Click("BlockGrip"); err != nil {
			t.Fatalf("click BlockGrip: %v", err)
		}
		if handleClicks != 1 {
			t.Errorf("handleClicks = %d, want 1", handleClicks)
		}

		// MenuItem enabled vs disabled.
		if err := tt.Click("Duplicate"); err != nil {
			t.Fatalf("click Duplicate: %v", err)
		}
		if menuClicks != 1 {
			t.Errorf("menuClicks = %d, want 1", menuClicks)
		}
		if r, ok := tt.Find("Locked"); ok {
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		}
		if disabledMenuClicks != 0 {
			t.Errorf("disabled menu item fired %d times", disabledMenuClicks)
		}
	})
}

func TestDialogScrimAndClose(t *testing.T) {
	theme.WithDark(false, func() {
		outsideClicks := 0
		closeClicks := 0
		open := true

		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Fill().Children(func() {
				if open {
					Scrim(c, "scrim-1", func() { outsideClicks++ }, func(c *ui.Context) {
						NewDialog("dlg-test").
							Title("Confirm").
							Description("Details").
							Closable(func() {
								closeClicks++
								open = false
							}).
							Render(c, func(c *ui.Context) {
								Label(c, "InnerBody")
							})
					})
				}
			})
		}, 800, 600)

		// Click inside dialog card must NOT fire onClickOutside.
		if r, ok := tt.Find("InnerBody"); ok {
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		} else {
			t.Fatal("InnerBody not found")
		}
		if outsideClicks != 0 {
			t.Errorf("click inside dialog fired onClickOutside (%d)", outsideClicks)
		}

		// Click top-left corner of scrim (outside centered 448px dialog) MUST fire onClickOutside.
		tt.ClickAt(10, 10)
		if outsideClicks != 1 {
			t.Errorf("outsideClicks = %d, want 1", outsideClicks)
		}

		// Click close button × fires onClose and closes dialog.
		if err := tt.Click("Close"); err != nil {
			t.Fatalf("click Close: %v", err)
		}
		if closeClicks != 1 || open {
			t.Errorf("closeClicks=%d open=%v, want 1 and false", closeClicks, open)
		}
	})
}

func TestToasterStackDismissCoalesceAndPassThrough(t *testing.T) {
	theme.WithDark(false, func() {
		tr := NewToaster()
		actionRan := 0
		behindClicks := 0

		// Coalescing identical active toasts.
		tr.Show(NewToast(ToastInfo, "Synced"))
		tr.Show(NewToast(ToastInfo, "Synced"))
		if tr.Count() != 1 {
			t.Fatalf("duplicate toast did not coalesce: count=%d, want 1", tr.Count())
		}

		// Add second and third toasts (stack of 3).
		tr.Show(NewToast(ToastError, "Oops").CloseButton())
		tr.Show(NewToast(ToastSuccess, "Deleted").Action("Undo", func() { actionRan++ }).CloseButton())
		if tr.Count() != 3 {
			t.Fatalf("count=%d, want 3", tr.Count())
		}

		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Padding(16).Justify(ui.End).Children(func() {
				PrimaryButton("under-btn").Label("Underneath").OnClick(func() { behindClicks++ }).Render(c)
			})
			tr.Render(c)
		}, 800, 600)

		if !tt.HasText("Deleted") {
			t.Fatalf("front toast not rendered; texts=%v", tt.Texts())
		}

		// PassThrough: clicking a button outside the toast area succeeds.
		if err := tt.Click("Underneath"); err != nil {
			t.Fatalf("click Underneath behind toaster overlay: %v", err)
		}
		if behindClicks != 1 {
			t.Errorf("behindClicks = %d, want 1 (PassThrough failed)", behindClicks)
		}

		// Clicking Undo runs action and begins closing front toast.
		if err := tt.Click("Undo"); err != nil {
			t.Fatalf("click Undo: %v", err)
		}
		if actionRan != 1 {
			t.Errorf("actionRan = %d, want 1", actionRan)
		}
		tt.Advance(ToastFade + 50*time.Millisecond)
		if tr.Count() != 2 {
			t.Errorf("after Undo fade, count=%d, want 2", tr.Count())
		}

		// DismissFront dismisses next front toast ("Oops").
		if !tr.DismissFront() {
			t.Error("DismissFront returned false when toasts present")
		}
		tt.Frame()
		tt.Advance(ToastFade + 50*time.Millisecond)
		if tr.Count() != 1 {
			t.Errorf("after DismissFront fade, count=%d, want 1", tr.Count())
		}

		// DismissWhere dismisses remaining matching toast ("Synced").
		tr.DismissWhere(func(tone ToastTone, title string) bool {
			return tone == ToastInfo && title == "Synced"
		})
		tt.Frame()
		tt.Advance(ToastFade + 50*time.Millisecond)
		if tr.Count() != 0 {
			t.Errorf("after DismissWhere fade, count=%d, want 0", tr.Count())
		}
		if tr.DismissFront() {
			t.Error("DismissFront returned true on empty toaster")
		}

		// Hover-pause + auto-dismiss after ToastLife (4s).
		// Pointer is still over the toast area from clicking Undo above -> timer stays paused while hovered.
		tr.Show(NewToast(ToastInfo, "Transient"))
		tt.Frame()
		if tr.Count() != 1 {
			t.Fatalf("transient toast not added")
		}
		tt.Advance(5 * time.Second)
		if tr.Count() != 1 {
			t.Errorf("hovered toast should remain paused, got count=%d", tr.Count())
		}

		// Move pointer off the toast stack -> timer resumes and dismisses after 4s.
		tt.Move(10, 500)
		tt.Advance(2 * time.Second)
		if tr.Count() != 1 {
			t.Errorf("toast expired too early at 2s")
		}
		tt.Advance(2*time.Second + 100*time.Millisecond)
		if tr.Count() != 0 {
			t.Errorf("toast did not auto-dismiss after 4s: count=%d", tr.Count())
		}
	})
}

func TestSegmentedAutoWidthEqualWidthAndDarkRaisedTrack(t *testing.T) {
	// 1. Track background polarity: recessed ColorBackground() only when Dark + IsRaised().
	theme.WithDark(false, func() {
		assertColor(t, "light unraised track", segmentedTrackBg(), ColorMuted())
		InRaised(func() {
			assertColor(t, "light raised track", segmentedTrackBg(), ColorMuted())
		})
	})
	theme.WithDark(true, func() {
		assertColor(t, "dark unraised track", segmentedTrackBg(), ColorMuted())
		InRaised(func() {
			track := segmentedTrackBg()
			assertColor(t, "dark raised track", track, ColorBackground())
			if track == ColorCard() {
				t.Errorf("dark raised track (%v) must differ from ColorCard (%v)", track, ColorCard())
			}
		})
	})

	// 2. Auto-width Segmented preserves natural widths for uneven labels without truncating.
	theme.WithDark(false, func() {
		g := GeoOf()

		// Measure unconstrained natural width of "浅深对照" at the same font & size.
		ref := ui.NewTester(func(c *ui.Context) {
			ui.Row(c).Padding(16).Children(func() {
				ui.Text(c, "浅深对照").NoWrap().Font(theme.UIFamily()).FontSize(g.Text)
			})
		}, 400, 100)
		refRect, ok := ref.Find("浅深对照")
		if !ok {
			t.Fatal("reference label 浅深对照 not found")
		}

		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Padding(16).Gap(16).AlignItems(ui.Start).Children(func() {
				// Auto-width with uneven labels (mirrors gallery header look switcher).
				NewSegmented("auto-look").
					Add(NewSegment("auto-0", "浅色").Selected(true)).
					Add(NewSegment("auto-1", "深色")).
					Add(NewSegment("auto-2", "浅深对照")).
					Render(c)

				// Explicit fixed-width should divide space evenly across segments.
				NewSegmented("fixed-seg").Width(240).
					Add(NewSegment("fix-0", "低").Selected(true)).
					Add(NewSegment("fix-1", "中等")).
					Add(NewSegment("fix-2", "高")).
					Render(c)

				// FillWidth inside a constrained container should also divide space evenly.
				ui.Column(c).Width(200).Children(func() {
					NewSegmented("fill-seg").FillWidth().
						Add(NewSegment("fl-0", "列表").Selected(true)).
						Add(NewSegment("fl-1", "卡片")).
						Render(c)
				})
			})
		}, 600, 300)

		lightInfo, ok := tt.Access("浅色")
		if !ok {
			t.Fatal("auto-width segment 浅色 not found")
		}
		darkInfo, ok := tt.Access("深色")
		if !ok {
			t.Fatal("auto-width segment 深色 not found")
		}
		pairInfo, ok := tt.Access("浅深对照")
		if !ok {
			t.Fatal("auto-width segment 浅深对照 not found")
		}

		assertNear(t, "浅色 vs 深色 width", lightInfo.Bounds.W, darkInfo.Bounds.W, 1.5)
		if pairInfo.Bounds.W <= lightInfo.Bounds.W+10 {
			t.Errorf("auto-width 浅深对照 width (%.1f) should be substantially wider than 浅色 (%.1f)",
				pairInfo.Bounds.W, lightInfo.Bounds.W)
		}
		minUntruncatedW := refRect.W + 2*g.ButtonPx
		if pairInfo.Bounds.W < minUntruncatedW-0.5 {
			t.Errorf("auto-width 浅深对照 box width %.1f < natural text (%.1f) + 2*px (%.1f): label would truncate",
				pairInfo.Bounds.W, refRect.W, 2*g.ButtonPx)
		}

		// Fixed-width Segmented: 3 equal thirds inside 240 - 2*SegPad = 234px (78px each).
		fix0, ok0 := tt.Access("低")
		fix1, ok1 := tt.Access("中等")
		fix2, ok2 := tt.Access("高")
		if !ok0 || !ok1 || !ok2 {
			t.Fatalf("fixed segments missing: %v %v %v", ok0, ok1, ok2)
		}
		wantThird := (240 - 2*g.SegPad) / 3
		assertNear(t, "fixed seg 0 width", fix0.Bounds.W, wantThird, 1.0)
		assertNear(t, "fixed seg 1 width", fix1.Bounds.W, wantThird, 1.0)
		assertNear(t, "fixed seg 2 width", fix2.Bounds.W, wantThird, 1.0)

		// FillWidth Segmented: 2 equal halves inside 200 - 2*SegPad = 194px (97px each).
		fl0, ok0 := tt.Access("列表")
		fl1, ok1 := tt.Access("卡片")
		if !ok0 || !ok1 {
			t.Fatalf("fill segments missing: %v %v", ok0, ok1)
		}
		wantHalf := (200 - 2*g.SegPad) / 2
		assertNear(t, "fill seg 0 width", fl0.Bounds.W, wantHalf, 1.0)
		assertNear(t, "fill seg 1 width", fl1.Bounds.W, wantHalf, 1.0)
	})

	// 3. Visual pixel verification: Dark Card contains a recessed Segmented track distinct from ColorCard().
	theme.WithDark(true, func() {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Background(ColorBackground()).Padding(24).Children(func() {
				Card(c, "dark-card-seg", func(c *ui.Context) {
					ui.Row(c).Padding(20).Children(func() {
						NewSegmented("card-seg").Width(160).
							Add(NewSegment("cs-0", "紧凑").Selected(false)).
							Add(NewSegment("cs-1", "舒适").Selected(true)).
							Render(c)
					})
				}).Width(260)
			})
		}, 340, 160)

		img := tt.Image()
		unsel, ok := tt.Access("紧凑")
		if !ok {
			t.Fatal("unselected segment 紧凑 not found")
		}
		// Sample card interior just above the segmented control vs inside the unselected segment corner
		// (away from centered text glyphs) to verify the recessed track contrasts with ColorCard().
		cardX := int(unsel.Bounds.X + 4)
		cardY := int(unsel.Bounds.Y - 12)
		trackX := int(unsel.Bounds.X + 4)
		trackY := int(unsel.Bounds.Y + 4)

		co := img.PixOffset(cardX, cardY)
		to := img.PixOffset(trackX, trackY)
		cardR, cardG, cardB := img.Pix[co], img.Pix[co+1], img.Pix[co+2]
		trackR, trackG, trackB := img.Pix[to], img.Pix[to+1], img.Pix[to+2]

		wantCard := ColorCard()
		wantTrack := ColorBackground()
		if int(cardR) < int(wantCard.R)-2 || int(cardR) > int(wantCard.R)+2 {
			t.Errorf("card surface pixel rgb(%d,%d,%d) != ColorCard rgb(%d,%d,%d)",
				cardR, cardG, cardB, wantCard.R, wantCard.G, wantCard.B)
		}
		if int(trackR) < int(wantTrack.R)-2 || int(trackR) > int(wantTrack.R)+2 {
			t.Errorf("dark raised segmented track pixel rgb(%d,%d,%d) != recessed ColorBackground rgb(%d,%d,%d)",
				trackR, trackG, trackB, wantTrack.R, wantTrack.G, wantTrack.B)
		}
		if trackR >= cardR-4 {
			t.Errorf("dark raised segmented track (%d) should be visibly recessed below dark Card (%d)", trackR, cardR)
		}
	})
}

func diffPixelsInRect(a, b *image.RGBA, r ui.Rect) int {
	if a == nil || b == nil {
		return 0
	}
	ab := a.Bounds()
	x0 := int(math.Floor(float64(r.X)))
	y0 := int(math.Floor(float64(r.Y)))
	x1 := int(math.Ceil(float64(r.X + r.W)))
	y1 := int(math.Ceil(float64(r.Y + r.H)))
	if x0 < ab.Min.X {
		x0 = ab.Min.X
	}
	if y0 < ab.Min.Y {
		y0 = ab.Min.Y
	}
	if x1 > ab.Max.X {
		x1 = ab.Max.X
	}
	if y1 > ab.Max.Y {
		y1 = ab.Max.Y
	}
	changed := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			oa := a.PixOffset(x, y)
			ob := b.PixOffset(x, y)
			if a.Pix[oa] != b.Pix[ob] || a.Pix[oa+1] != b.Pix[ob+1] || a.Pix[oa+2] != b.Pix[ob+2] {
				changed++
			}
		}
	}
	return changed
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func TestBadgeHeightCloseButtonCenteringHoverAndClicks(t *testing.T) {
	for _, dark := range []bool{false, true} {
		modeName := "Light"
		if dark {
			modeName = "Dark"
		}
		t.Run(modeName, func(t *testing.T) {
			theme.WithDark(dark, func() {
				// 1. Token color verification for rest vs hover close pill.
				fg := ColorSecondaryForeground()
				restBg, restIcon := badgeCloseColors(fg, false)
				assertColor(t, "rest close bg", restBg, ui.Transparent)
				assertColor(t, "rest close icon", restIcon, Alpha(fg, 0.62))

				hovBg, hovIcon := badgeCloseColors(fg, true)
				wantAlpha := float32(0.14)
				if dark {
					wantAlpha = 0.18
				}
				assertColor(t, "hover close bg", hovBg, Alpha(fg, wantAlpha))
				assertColor(t, "hover close icon", hovIcon, fg)

				// 2. Headless layout, centering, hover visual diff, and click handling.
				fallbackClicks := 0
				bodyClicks := 0
				closeClicks := 0
				closeOnlyClicks := 0

				tt := ui.NewTester(func(c *ui.Context) {
					ui.Row(c).Fill().Background(ColorBackground()).Padding(24).Gap(12).AlignItems(ui.Start).Children(func() {
						NewBadge("Status 是 Reading").
							ID("badge-fallback").
							Closable().
							OnClick(func() { fallbackClicks++ }).
							Render(c).
							Label("Status 是 Reading")

						NewBadge("Pages > 300").
							ID("badge-both").
							OnClick(func() { bodyClicks++ }).
							OnClose(func() { closeClicks++ }).
							Render(c).
							Label("Pages > 300")

						NewBadge("Author 不为空").
							ID("badge-close-only").
							OnClose(func() { closeOnlyClicks++ }).
							Render(c)
					})
				}, 600, 120)

				badgeInfo, ok := tt.Access("Status 是 Reading")
				if !ok {
					t.Fatal("closable badge Status 是 Reading not found")
				}
				closeInfo, ok := tt.Access("Remove Status 是 Reading")
				if !ok {
					t.Fatal("close button Remove Status 是 Reading not found")
				}

				// Height = 24, circular close button = 16×16, vertically centered inside capsule.
				assertNear(t, "badge height", badgeInfo.Bounds.H, 24, 0.5)
				assertNear(t, "close button width", closeInfo.Bounds.W, BadgeCloseSize, 0.5)
				assertNear(t, "close button height", closeInfo.Bounds.H, BadgeCloseSize, 0.5)

				badgeMidY := badgeInfo.Bounds.Y + badgeInfo.Bounds.H/2
				closeMidY := closeInfo.Bounds.Y + closeInfo.Bounds.H/2
				assertNear(t, "close button vertical center", closeMidY, badgeMidY, 0.5)

				rightInset := (badgeInfo.Bounds.X + badgeInfo.Bounds.W) - (closeInfo.Bounds.X + closeInfo.Bounds.W)
				if rightInset < 3.0 || rightInset > 6.5 {
					t.Errorf("close button right inset = %.2f, want ~4..5 inside capsule", rightInset)
				}

				// Visual diff when hovering the 16×16 close button.
				restImg := cloneRGBA(tt.Image())
				cx := closeInfo.Bounds.X + closeInfo.Bounds.W/2
				cy := closeInfo.Bounds.Y + closeInfo.Bounds.H/2
				tt.Move(cx, cy)
				if got := tt.Cursor(); got != ui.CursorPointer {
					t.Errorf("close button cursor = %v, want CursorPointer", got)
				}
				hovImg := tt.Image()
				if diff := diffPixelsInRect(restImg, hovImg, closeInfo.Bounds); diff < 40 {
					t.Errorf("close button hover visual diff = %d changed pixels, want >= 40 (circular pill + brightened icon)", diff)
				}

				// Clicking × on fallback badge fires OnClick exactly once (no double fire).
				tt.ClickAt(cx, cy)
				if fallbackClicks != 1 {
					t.Errorf("fallbackClicks after clicking × = %d, want 1", fallbackClicks)
				}

				// Badge with both OnClick and OnClose: clicking × triggers OnClose only; clicking text triggers OnClick only.
				close2, ok := tt.Access("Remove Pages > 300")
				if !ok {
					t.Fatal("Remove Pages > 300 not found")
				}
				tt.ClickAt(close2.Bounds.X+close2.Bounds.W/2, close2.Bounds.Y+close2.Bounds.H/2)
				if closeClicks != 1 || bodyClicks != 0 {
					t.Errorf("after clicking × on dual-callback badge: closeClicks=%d bodyClicks=%d, want 1 and 0", closeClicks, bodyClicks)
				}
				text2, ok := tt.Find("Pages > 300")
				if !ok {
					t.Fatal("Pages > 300 text not found")
				}
				tt.ClickAt(text2.X+text2.W/2, text2.Y+text2.H/2)
				if bodyClicks != 1 || closeClicks != 1 {
					t.Errorf("after clicking body of dual-callback badge: bodyClicks=%d closeClicks=%d, want 1 and 1", bodyClicks, closeClicks)
				}

				// Badge with OnClose only: clicking × fires OnClose.
				close3, ok := tt.Access("Remove Author 不为空")
				if !ok {
					t.Fatal("Remove Author 不为空 not found")
				}
				tt.ClickAt(close3.Bounds.X+close3.Bounds.W/2, close3.Bounds.Y+close3.Bounds.H/2)
				if closeOnlyClicks != 1 {
					t.Errorf("closeOnlyClicks = %d, want 1", closeOnlyClicks)
				}
			})
		})
	}
}

func TestToasterSmoothExpandCollapseZeroOverlapAndNoGapFlicker(t *testing.T) {
	for _, dark := range []bool{true, false} {
		modeName := "Light"
		if dark {
			modeName = "Dark"
		}
		t.Run(modeName, func(t *testing.T) {
			theme.WithDark(dark, func() {
				tr := NewToaster()
				// Push 3 mixed-height toasts (bottom -> top):
				// index 2: single-line; index 1: two-line with description; index 0: single-line with action + close.
				tr.Show(NewToast(ToastSuccess, "已复制为 Markdown"))
				tr.Show(NewToast(ToastSuccess, "已复制「周报」到「工作」").Description("原文件夹保持原样"))
				tr.Show(NewToast(ToastSuccess, "已删除「周报」").Action("撤销", func() {}).CloseButton())

				tt := ui.NewTester(func(c *ui.Context) {
					ui.Box(c).Fill().Background(ColorBackground())
					tr.Render(c)
				}, 800, 600)

				// Entry animation runs over ToastEntryDur (180ms).
				tt.Advance(60 * time.Millisecond)
				if !tt.FramePending() {
					t.Error("expected entry slide-in animation frame pending at 60ms")
				}
				tt.Advance(ToastEntryDur)

				// Collapsed at rest.
				assertNear(t, "initial collapsed expandProgress", tr.ExpandProgress(), 0, 0.001)

				// Hover front toast -> smooth expand 0 -> intermediate -> 1.
				toastTop := SurfaceToastTop()
				tt.Move(400, toastTop+20)
				tt.Advance(60 * time.Millisecond)
				midExpand := tr.ExpandProgress()
				if midExpand <= 0.05 || midExpand >= 0.95 {
					t.Errorf("mid-expand progress at 60ms = %.3f, want strictly between 0.05 and 0.95", midExpand)
				}
				tt.Advance(ToastExpandDur + 40*time.Millisecond)
				assertNear(t, "expanded progress", tr.ExpandProgress(), 1, 0.001)

				// Inspect exact measured heights and verify zero overlap across mixed 1-line & 2-line cards.
				tr.mu.Lock()
				if len(tr.stack) != 3 {
					tr.mu.Unlock()
					t.Fatalf("stack len = %d, want 3", len(tr.stack))
				}
				h0 := tr.stack[0].measuredH
				h1 := tr.stack[1].measuredH
				h2 := tr.stack[2].measuredH
				tr.mu.Unlock()

				if h0 <= 40 || h1 <= h0+10 || h2 <= 40 {
					t.Fatalf("unexpected mixed toast heights: h0=%.1f h1=%.1f h2=%.1f (want h1 significantly taller than h0)", h0, h1, h2)
				}

				r0, ok0 := tt.Find("已删除「周报」")
				r1Title, ok1t := tt.Find("已复制「周报」到「工作」")
				r1Desc, ok1d := tt.Find("原文件夹保持原样")
				r2, ok2 := tt.Find("已复制为 Markdown")
				if !ok0 || !ok1t || !ok1d || !ok2 {
					t.Fatalf("expanded toast texts missing: ok0=%v ok1t=%v ok1d=%v ok2=%v", ok0, ok1t, ok1d, ok2)
				}

				// Verify cards are strictly ordered vertically with zero overlap and >= ToastGap separation.
				card0Bottom := toastTop + h0
				card1Top := card0Bottom + ToastGap
				card1Bottom := card1Top + h1
				card2Top := card1Bottom + ToastGap

				if r0.Y+r0.H > card0Bottom {
					t.Errorf("card 0 text overflows card 0 bottom: textBottom=%.1f card0Bottom=%.1f", r0.Y+r0.H, card0Bottom)
				}
				if r1Title.Y < card1Top || r1Desc.Y+r1Desc.H > card1Bottom {
					t.Errorf("card 1 text outside [%.1f, %.1f]: titleY=%.1f descBottom=%.1f", card1Top, card1Bottom, r1Title.Y, r1Desc.Y+r1Desc.H)
				}
				if r2.Y < card2Top {
					t.Errorf("card 2 text overlaps card 1: card2TextY=%.1f < card2Top=%.1f (card1Bottom=%.1f)", r2.Y, card2Top, card1Bottom)
				}
				if r1Title.Y-r0.Y < h0 {
					t.Errorf("card 1 title too close to card 0: dy=%.1f < h0=%.1f", r1Title.Y-r0.Y, h0)
				}
				if r2.Y-(r1Desc.Y+r1Desc.H) < ToastGap {
					t.Errorf("gap between card 1 description and card 2 title = %.1f, want >= ToastGap (%.1f)", r2.Y-(r1Desc.Y+r1Desc.H), ToastGap)
				}

				// Move pointer directly into the 14px gap between card 0 & card 1, and between card 1 & card 2.
				// Wait longer than ToastUnhoverGrace to prove hover NEVER drops across gaps.
				gap01Y := card0Bottom + ToastGap/2
				tt.Move(400, gap01Y)
				tt.Advance(ToastUnhoverGrace + 80*time.Millisecond)
				assertNear(t, "expandProgress while hovering gap 0-1", tr.ExpandProgress(), 1, 0.001)

				gap12Y := card1Bottom + ToastGap/2
				tt.Move(400, gap12Y)
				tt.Advance(ToastUnhoverGrace + 80*time.Millisecond)
				assertNear(t, "expandProgress while hovering gap 1-2", tr.ExpandProgress(), 1, 0.001)

				// Brief accidental exit shorter than ToastUnhoverGrace (90ms) does not collapse.
				tt.Move(10, 500)
				tt.Advance(40 * time.Millisecond)
				assertNear(t, "expandProgress inside unhover grace", tr.ExpandProgress(), 1, 0.001)
				tt.Move(400, toastTop+20)
				tt.Advance(120 * time.Millisecond)
				assertNear(t, "expandProgress after re-entering within grace", tr.ExpandProgress(), 1, 0.001)

				// Full unhover -> smooth collapse 1 -> intermediate -> mid-flight reversal without jump -> 1 -> 0.
				tt.Move(10, 500)
				tt.Advance(ToastUnhoverGrace + 60*time.Millisecond)
				tt.Frame()
				midCollapse := tr.ExpandProgress()
				if midCollapse <= 0.05 || midCollapse >= 0.95 {
					t.Errorf("mid-collapse progress = %.3f, want strictly between 0.05 and 0.95", midCollapse)
				}

				// Rapid re-hover mid-collapse must interpolate from current value with zero jump.
				tt.Move(400, toastTop+20)
				assertNear(t, "no jump on mid-collapse re-hover", tr.ExpandProgress(), midCollapse, 0.001)
				tt.Advance(ToastExpandDur + 40*time.Millisecond)
				assertNear(t, "re-expanded progress", tr.ExpandProgress(), 1, 0.001)

				// Final unhover completes smoothly back to 0.
				tt.Move(10, 500)
				tt.Advance(ToastUnhoverGrace + ToastExpandDur + 60*time.Millisecond)
				assertNear(t, "final collapsed progress", tr.ExpandProgress(), 0, 0.001)
			})
		})
	}
}

func TestToasterReduceMotionAndTopbarClearance(t *testing.T) {
	// Exported ToastTop remains compatible (>= 54pt HeaderH), while SurfaceToastTop
	// offsets both the toast card and its 6pt close-button overhang cleanly below
	// the surface's topbar (64pt in Glass = 10pt outer pad + 54pt HeaderH; 54pt in Minimal).
	if ToastTop != 54 {
		t.Fatalf("ToastTop = %.1f, want 54", ToastTop)
	}
	origSurface := theme.Surface()
	defer theme.SetSurface(origSurface)

	cases := []struct {
		name         string
		surface      theme.SurfacePreset
		headerBottom float32
		wantTop      float32
	}{
		{"Glass", theme.SurfaceGlass, 64, 74},
		{"Minimal", theme.SurfaceMinimal, 54, 64},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			theme.SetSurface(tc.surface)
			if got := SurfaceHeaderBottom(); got != tc.headerBottom {
				t.Fatalf("SurfaceHeaderBottom() = %.1f, want %.1f", got, tc.headerBottom)
			}
			toastTop := SurfaceToastTop()
			if toastTop != tc.wantTop {
				t.Fatalf("SurfaceToastTop() = %.1f, want %.1f", toastTop, tc.wantTop)
			}
			if toastTop-toastCloseOverhang <= tc.headerBottom {
				t.Fatalf("toast close overhang top %.1f overlaps topbar bottom %.1f",
					toastTop-toastCloseOverhang, tc.headerBottom)
			}

			theme.WithDark(true, func() {
				tr := NewToaster()
				tr.Show(NewToast(ToastInfo, "第一条通知"))
				tr.Show(NewToast(ToastSuccess, "已保存文档"))

				tt := ui.NewTesterWith(func(c *ui.Context) {
					ui.Box(c).Fill().Background(ColorBackground())
					tr.Render(c)
				}, 800, 600, ui.TesterOptions{
					Dark:        true,
					Preferences: ui.Preferences{ReduceMotion: true},
				})

				// First frame with ReduceMotion=true must render immediately at full opacity
				// with zero entry fade/slide lag (no pending animation frame for entry).
				rTitle, ok := tt.Find("已保存文档")
				if !ok {
					t.Fatalf("expected toast title on first frame with ReduceMotion, texts=%v", tt.Texts())
				}
				if rTitle.Y < toastTop {
					t.Fatalf("toast title Y = %.1f, want >= SurfaceToastTop (%.1f) to clear %.0fpt topbar",
						rTitle.Y, toastTop, tc.headerBottom)
				}

				img := tt.Image()
				bg := img.RGBAAt(4, 4)
				cardDiff := 0
				for y := int(toastTop) + 4; y < int(toastTop)+36; y++ {
					for x := 400 - int(ToastWidth)/2 + 8; x < 400+int(ToastWidth)/2-8; x += 4 {
						if img.RGBAAt(x, y) != bg {
							cardDiff++
						}
					}
				}
				if cardDiff < 50 {
					t.Fatalf("expected full-opacity toast pixels on first frame with ReduceMotion, got only %d differing samples", cardDiff)
				}

				// Hovering with ReduceMotion snaps expand progress immediately to 1.0 without slide delay.
				tt.Move(400, toastTop+20)
				assertNear(t, "instant reduce-motion expand", tr.ExpandProgress(), 1, 0.001)
			})
		})
	}
}

func TestIssue36SegmentedMatchedPillRendersLabelAboveSurface(t *testing.T) {
	surfaces := []struct {
		name string
		s    theme.SurfacePreset
	}{
		{"Glass", theme.SurfaceGlass},
		{"Minimal", theme.SurfaceMinimal},
	}

	for _, sf := range surfaces {
		for _, dark := range []bool{false, true} {
			mode := "Light"
			if dark {
				mode = "Dark"
			}
			t.Run(sf.name+"_"+mode, func(t *testing.T) {
				prevSurface := theme.Surface()
				theme.SetSurface(sf.s)
				defer theme.SetSurface(prevSurface)

				theme.WithDark(dark, func() {
					picked := 1
					tt := ui.NewTesterWith(func(c *ui.Context) {
						ui.Row(c).Fill().Center().Background(ColorBackground()).Children(func() {
							SegmentedOf(c, "mmd-mode", []string{"Split", "Preview", "Code"}, picked, func(idx int) {
								picked = idx
							})
						})
					}, 400, 120, ui.TesterOptions{
						Dark:        dark,
						Preferences: ui.Preferences{ReduceMotion: true},
					})
					tt.Frame()
					tt.Frame()

					assertActiveLabelVisible := func(label string) {
						t.Helper()
						acc, ok := tt.Access(label)
						if !ok {
							t.Fatalf("expected accessible segment %q, texts=%v", label, tt.Texts())
						}
						r := acc.Bounds
						if r.W < 20 || r.H < 14 {
							t.Fatalf("segment %q bounds too small: %+v", label, r)
						}
						img := tt.Image()
						// Sample the center interior band of the active segment pill.
						x0 := max(img.Bounds().Min.X, int(r.X+4))
						x1 := min(img.Bounds().Max.X, int(r.X+r.W-4))
						y0 := max(img.Bounds().Min.Y, int(r.Y+4))
						y1 := min(img.Bounds().Max.Y, int(r.Y+r.H-4))

						inkPixels := 0
						surfacePixels := 0
						for y := y0; y < y1; y++ {
							for x := x0; x < x1; x++ {
								px := img.RGBAAt(x, y)
								if !dark {
									// Light mode: active pill is crisp #ffffff surface with dark ink text.
									if px.R < 140 && px.G < 140 && px.B < 140 {
										inkPixels++
									}
									if px.R > 240 && px.G > 240 && px.B > 240 {
										surfacePixels++
									}
								} else {
									// Dark mode: active text is bright foreground ink over muted/glass pill surface.
									if px.R > 180 && px.G > 180 && px.B > 180 {
										inkPixels++
									}
									if px.R < 90 && px.G < 90 && px.B < 90 {
										surfacePixels++
									}
								}
							}
						}
						if inkPixels < 20 {
							t.Fatalf("active segment %q center region (%d..%d, %d..%d) has only %d visible ink pixels — matched pill is covering the label!",
								label, x0, x1, y0, y1, inkPixels)
						}
						if surfacePixels < 20 {
							t.Fatalf("active segment %q center region has only %d pill surface pixels (corner=%+v, mid=%+v) — expected visible active pill behind label",
								label, surfacePixels, img.RGBAAt(x0, y0), img.RGBAAt((x0+x1)/2, (y0+y1)/2))
						}
					}

					// 1. Initial active segment ("Preview") renders crisp text strictly ABOVE the sliding pill.
					assertActiveLabelVisible("Preview")

					// 2. Click "Code" to verify PassThrough() click-through + matched pill relocation both work.
					if err := tt.Click("Code"); err != nil {
						t.Fatalf("Click('Code') failed: %v", err)
					}
					tt.Frame()
					tt.Frame()
					if picked != 2 {
						t.Fatalf("expected picked=2 after clicking 'Code', got %d", picked)
					}
					assertActiveLabelVisible("Code")
				})
			})
		}
	}
}

func TestStage1FoundationsTokensBadgesCompactSegSwatchAndToastIcon(t *testing.T) {
	origSurface := theme.Surface()
	defer theme.SetSurface(origSurface)

	// 1. 4-step chrome font scale constants.
	if TextXXS != 11 || TextXS != 12 || TextCompact != 13 || TextSM != 14 {
		t.Fatalf("chrome font scale = (%v, %v, %v, %v), want (11, 12, 13, 14)", TextXXS, TextXS, TextCompact, TextSM)
	}
	if TextXXSLine != 14 || TextXSLine != 16 || TextCompactLine != 18 || TextSMLine != 20 {
		t.Fatalf("chrome line heights = (%v, %v, %v, %v), want (14, 16, 18, 20)", TextXXSLine, TextXSLine, TextCompactLine, TextSMLine)
	}

	// 2. SurfaceRadiusBlock across presets.
	theme.SetSurface(theme.SurfaceGlass)
	if got := SurfaceRadiusBlock(); got != 12 {
		t.Errorf("Glass SurfaceRadiusBlock() = %v, want 12", got)
	}
	theme.SetSurface(theme.SurfaceMinimal)
	if got := SurfaceRadiusBlock(); got != 10 {
		t.Errorf("Minimal SurfaceRadiusBlock() = %v, want 10", got)
	}

	// 3. Semantic status, comment amber, and recessed-on-raised tokens.
	theme.WithDark(false, func() {
		assertColor(t, "light success", ColorSuccess(), theme.Hex(0x16a34a))
		assertColor(t, "light success soft", ColorSuccessSoft(), Alpha(theme.Hex(0x16a34a), 0.12))
		assertColor(t, "light warning", ColorWarning(), theme.Hex(0xb45309))
		assertColor(t, "light warning icon", ColorWarningIcon(), theme.Hex(0xd97706))
		assertColor(t, "light warning soft", ColorWarningSoft(), Alpha(theme.Hex(0xf59e0b), 0.12))
		assertColor(t, "light comment stroke", ColorCommentAmberStroke(), theme.Hex(0xca8a04))
		rest, active := ColorCommentAmberFill(false), ColorCommentAmberFill(true)
		if rest.A == 0 || rest.A == 255 || active.A <= rest.A {
			t.Errorf("light comment amber fill alphas invalid: rest=%d active=%d", rest.A, active.A)
		}
		assertColor(t, "light recessed on raised", ColorSurfaceRecessedOnRaised(), ColorSurfaceSubtle())
		assertColor(t, "light error toast icon", NewToast(ToastError, "Err").iconColor(), ColorDestructive())
		assertColor(t, "light info toast icon", NewToast(ToastInfo, "Info").iconColor(), ColorForeground())
	})
	theme.WithDark(true, func() {
		assertColor(t, "dark success", ColorSuccess(), theme.Hex(0x4ade80))
		assertColor(t, "dark success soft", ColorSuccessSoft(), Alpha(theme.Hex(0x4ade80), 0.18))
		assertColor(t, "dark warning", ColorWarning(), theme.Hex(0xfcd34d))
		assertColor(t, "dark warning icon", ColorWarningIcon(), theme.Hex(0xfbbf24))
		assertColor(t, "dark warning soft", ColorWarningSoft(), Alpha(theme.Hex(0xfbbf24), 0.16))
		assertColor(t, "dark comment stroke", ColorCommentAmberStroke(), theme.Hex(0xeab308))
		rest, active := ColorCommentAmberFill(false), ColorCommentAmberFill(true)
		if rest.A == 0 || rest.A == 255 || active.A <= rest.A {
			t.Errorf("dark comment amber fill alphas invalid: rest=%d active=%d", rest.A, active.A)
		}
		rec := ColorSurfaceRecessedOnRaised()
		assertColor(t, "dark recessed on raised", rec, theme.RGBF(255, 255, 255, 0.065))
		comp := rec.Over(ColorPopover())
		if comp == ColorPopover() {
			t.Errorf("dark ColorSurfaceRecessedOnRaised collapsed into ColorPopover (%v)", ColorPopover())
		}
		assertColor(t, "dark error toast icon", NewToast(ToastError, "Err").iconColor(), ColorDestructive())
	})

	// 4. IsRaised()-aware Kbd and NewBadge in Dark mode stay visibly separated from #262626.
	theme.WithDark(true, func() {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Background(ColorBackground()).Padding(16).Children(func() {
				NewPopover("raised-check").Padded().Width(240).Render(c, func(c *ui.Context) {
					ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
						Kbd(c, "K")
						NewBadge("v12").ID("raised-badge").Render(c)
					})
				})
			})
		}, 320, 120)

		img := tt.Image()
		popBg := ColorPopover()
		checkVisible := func(label string) {
			t.Helper()
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("%q not found", label)
			}
			// Sample just inside the pill's left edge (away from centered text glyphs).
			sx := int(r.X) - 2
			sy := int(r.Y + r.H/2)
			if sx < 0 {
				sx = 0
			}
			px := img.RGBAAt(sx, sy)
			if px.R <= popBg.R+6 {
				t.Errorf("dark raised %q pill edge rgb(%d,%d,%d) collapsed into popover rgb(%d,%d,%d)",
					label, px.R, px.G, px.B, popBg.R, popBg.G, popBg.B)
			}
		}
		checkVisible("K")
		checkVisible("v12")
	})

	// 5. Compact Segmented (24pt track matching ButtonXs) + click handling.
	for _, sf := range []theme.SurfacePreset{theme.SurfaceGlass, theme.SurfaceMinimal} {
		theme.SetSurface(sf)
		picked := 0
		var trackBounds ui.Rect
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Row(c).Fill().Padding(12).AlignItems(ui.Center).Children(func() {
				el := SegmentedCompactOf(c, "mmd-compact", []string{"Split", "Preview", "Code"}, picked, func(idx int) {
					picked = idx
				})
				trackBounds = el.LayoutBounds()
			})
		}, 360, 80)
		tt.Frame()
		assertNear(t, string(sf)+" compact segmented height", trackBounds.H, SegSmH, 0.5)
		if err := tt.Click("Code"); err != nil {
			t.Fatalf("%s click compact segment Code: %v", sf, err)
		}
		if picked != 2 {
			t.Fatalf("%s compact segmented picked = %d, want 2", sf, picked)
		}
	}

	// 6. Swatch toggling causes 0pt layout reflow (both outer box and inner child).
	selected := false
	var outerBounds, childBounds ui.Rect
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Padding(16).Gap(8).Children(func() {
			el := Swatch(c, "sw-reflow", theme.Hex(0x007aff), 24, selected, func() {
				selected = !selected
			}, func(c *ui.Context) {
				dot := ui.Box(c).Size(8, 8).Background(theme.Hex(0xffffff))
				childBounds = dot.LayoutBounds()
			}).Label("ReflowSwatch")
			outerBounds = el.LayoutBounds()
		})
	}, 160, 80)
	tt.Frame()
	outer0, child0 := outerBounds, childBounds
	selected = true
	tt.Frame()
	tt.Frame()
	if outerBounds != outer0 {
		t.Errorf("Swatch outer bounds reflowed on select: %+v -> %+v", outer0, outerBounds)
	}
	if childBounds != child0 {
		t.Errorf("Swatch child bounds reflowed on select: %+v -> %+v", child0, childBounds)
	}

	// 7. TooltipBelow renders multi-line cleanly without panic.
	_ = ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Padding(24).Children(func() {
			btn := GhostButton("tip-anchor").Label("Hover").Render(c)
			TooltipBelow(c, btn, "Line A\nLine B")
		})
	}, 240, 120)
}

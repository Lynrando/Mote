package assets_test

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Lynrando/Mote/internal/assets"
	"github.com/egoist/mygo/ui"
)

func TestAllCanonicalIconsAndAliasesParse(t *testing.T) {
	names := assets.Names()
	if len(names) < 90 {
		t.Fatalf("expected at least 90 canonical icons, got %d", len(names))
	}

	for _, name := range names {
		if !assets.Has(name) {
			t.Errorf("Has(%q) = false, want true", name)
		}
		svg := assets.Icon(name)
		if svg == nil {
			t.Errorf("Icon(%q) returned nil", name)
			continue
		}
		w, h := svg.Size()
		if w != 24 || h != 24 {
			t.Errorf("Icon(%q).Size() = (%v, %v), want (24, 24)", name, w, h)
		}
		if unsup := svg.Unsupported(); len(unsup) > 0 {
			t.Errorf("Icon(%q) has unsupported SVG features: %v", name, unsup)
		}
		// Second lookup must hit cache and return identical pointer.
		if assets.Icon(name) != svg {
			t.Errorf("Icon(%q) was parsed twice instead of returning cached pointer", name)
		}
	}

	// Every registered alias must resolve to a valid canonical icon and share its cached *ui.SVG.
	aliasNames := assets.AliasNames()
	if len(aliasNames) == 0 {
		t.Fatal("AliasNames() is empty")
	}
	for _, alias := range aliasNames {
		target, ok := assets.Resolve(alias)
		if !ok {
			t.Errorf("Resolve(%q) failed", alias)
			continue
		}
		if !assets.Has(alias) {
			t.Errorf("Has(%q) = false", alias)
		}
		got := assets.Icon(alias)
		want := assets.Icon(target)
		if got == nil || got != want {
			t.Errorf("Icon(%q) = %p, want %p (canonical %q)", alias, got, want, target)
		}
	}

	// Verify key Mote aliases explicitly required by shell/design/gallery/editor/table/board.
	requiredAliases := []string{
		"bin", "doc", "todo-check", "pen-line", "view-grid", "view-list",
		"view-settings", "sort-down", "text-search", "ft-text", "ft-select",
		"ft-multi", "ft-number", "ft-date", "ft-check", "board", "doc-blue-lines",
		"sidebar", "batch", "whiteboard", "callout", "divider", "restore",
		"undo", "redo", "arrow-undo", "arrow-redo", "settings-gear",
		"disclosure", "tree-triangle", "search-clear", "circle-question",
		"page-width", "fit-page", "row-add", "column-add", "merge-cells", "split-cells",
	}
	for _, name := range requiredAliases {
		if assets.Icon(name) == nil {
			t.Errorf("required icon/alias %q returned nil", name)
		}
	}

	// Extension trimming and unknown fallbacks.
	if assets.Icon("bin.svg") != assets.Icon("bin") {
		t.Error("Icon('bin.svg') did not normalize to Icon('bin')")
	}
	if assets.Has("does-not-exist-icon") {
		t.Error("Has(unknown) should be false")
	}
	if assets.Has("sparkles") || assets.Icon("sparkles") != nil {
		t.Error("sparkles icon is banned across Mote and must not be embedded or aliased")
	}
	if assets.Icon("does-not-exist-icon") != nil {
		t.Error("Icon(unknown) should return nil")
	}
	fb := assets.MustIcon("does-not-exist-icon")
	if fb == nil {
		t.Fatal("MustIcon(unknown) returned nil")
	}
	if w, h := fb.Size(); w != 24 || h != 24 {
		t.Errorf("MustIcon(unknown) size = (%v, %v), want (24, 24)", w, h)
	}
}

func TestLicenseHygieneAndUniformSVGMarkup(t *testing.T) {
	lic, err := os.ReadFile("LICENSE-lucide")
	if err != nil {
		t.Fatalf("missing internal/assets/LICENSE-lucide: %v", err)
	}
	licStr := string(lic)
	if !strings.Contains(licStr, "ISC License") || !strings.Contains(licStr, "Lucide") {
		t.Error("LICENSE-lucide does not contain expected ISC License / Lucide text")
	}

	for _, name := range assets.Names() {
		raw, ok := assets.RawSVG(name)
		if !ok {
			t.Errorf("RawSVG(%q) failed", name)
			continue
		}
		s := string(raw)
		lower := strings.ToLower(s)
		for _, forbidden := range []string{"nucleo", "本项目绘制", "license-nucleo", "nucleoapp"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("icon %q contains forbidden attribution/comment %q", name, forbidden)
			}
		}
		for _, required := range []string{
			`viewBox="0 0 24 24"`,
			`fill="none"`,
			`stroke="currentColor"`,
			`stroke-width="1.75"`,
			`stroke-linecap="round"`,
			`stroke-linejoin="round"`,
		} {
			if !strings.Contains(s, required) {
				t.Errorf("icon %q missing uniform attribute %s", name, required)
			}
		}
	}
}

func TestConcurrentIconCache(t *testing.T) {
	names := assets.Names()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			for j := 0; j < len(names); j++ {
				name := names[(j+offset)%len(names)]
				if assets.Icon(name) == nil {
					t.Errorf("concurrent Icon(%q) returned nil", name)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestHeadlessRenderTinting(t *testing.T) {
	renderAndCheckTint := func(iconName string, tint ui.Color, dominant func(r, g, b uint8) bool) {
		t.Helper()
		svg := assets.Icon(iconName)
		if svg == nil {
			t.Fatalf("Icon(%q) returned nil", iconName)
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Size(64, 64).Background(ui.RGB(255, 255, 255)).Center().Children(func() {
				ui.Icon(c, svg).Size(32, 32).TextColor(tint)
			})
		}, 64, 64)
		img := tt.Image()
		if img == nil {
			t.Fatalf("tester.Image() returned nil for %q", iconName)
		}
		nonWhite := 0
		tinted := 0
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				off := img.PixOffset(x, y)
				r, g, bl := img.Pix[off], img.Pix[off+1], img.Pix[off+2]
				if r < 250 || g < 250 || bl < 250 {
					nonWhite++
					if dominant(r, g, bl) {
						tinted++
					}
				}
			}
		}
		if nonWhite == 0 {
			t.Errorf("icon %q rendered 0 non-white pixels in headless ui.NewTester", iconName)
		}
		if tinted == 0 {
			t.Errorf("icon %q rendered %d non-white pixels, but 0 matched requested tint %v", iconName, nonWhite, tint)
		}
	}

	// Blue accent tint (#3a85f7): painted strokes must be blue-dominant.
	renderAndCheckTint("pen-line", ui.RGB(0x3a, 0x85, 0xf7), func(r, g, b uint8) bool {
		return b > r+20 && b > g+10
	})
	// Red danger tint (#e7000b): painted strokes must be red-dominant.
	renderAndCheckTint("bin", ui.RGB(0xe7, 0x00, 0x0b), func(r, g, b uint8) bool {
		return r > g+20 && r > b+20
	})

	// Spot-check a representative set of icons across shell/editor/table/board.
	sample := []string{"doc", "sidebar", "view-grid", "ft-select", "board", "canvas", "collection", "details-panel", "search", "check", "heading-1", "table", "whiteboard"}
	for _, name := range sample {
		renderAndCheckTint(name, ui.RGB(0x19, 0x19, 0x19), func(r, g, b uint8) bool {
			return r < 220 && g < 220 && b < 220
		})
	}
	if got, _ := assets.Resolve("board"); got != "shapes" {
		t.Errorf("Resolve('board') = %q, want 'shapes'", got)
	}
	if got, _ := assets.Resolve("collection"); got != "layers" {
		t.Errorf("Resolve('collection') = %q, want 'layers'", got)
	}
}

package assets_test

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Lynrando/Mote/internal/assets"
)

func TestAllCanonicalIconsAndAliasesResolve(t *testing.T) {
	names := assets.Names()
	if len(names) < 90 {
		t.Fatalf("expected at least 90 canonical icons, got %d", len(names))
	}

	for _, name := range names {
		if !assets.Has(name) {
			t.Errorf("Has(%q) = false, want true", name)
		}
		raw, ok := assets.RawSVG(name)
		if !ok || len(raw) == 0 {
			t.Errorf("RawSVG(%q) returned empty", name)
		}
	}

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
		got, ok1 := assets.RawSVG(alias)
		want, ok2 := assets.RawSVG(target)
		if !ok1 || !ok2 || string(got) != string(want) {
			t.Errorf("RawSVG(%q) did not match canonical %q", alias, target)
		}
	}

	if assets.Has("sparkles") {
		t.Error("sparkles icon is banned across Mote and must not be embedded or aliased")
	}
	if _, ok := assets.RawSVG("does-not-exist-icon"); ok {
		t.Error("RawSVG(unknown) should return false")
	}
	fb := assets.MustRawSVG("does-not-exist-icon")
	if !strings.Contains(string(fb), `viewBox="0 0 24 24"`) {
		t.Errorf("MustRawSVG(unknown) missing viewBox: %s", string(fb))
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

func TestConcurrentRawSVGAccess(t *testing.T) {
	names := assets.Names()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			for j := 0; j < len(names); j++ {
				name := names[(j+offset)%len(names)]
				if raw, ok := assets.RawSVG(name); !ok || len(raw) == 0 {
					t.Errorf("concurrent RawSVG(%q) failed", name)
				}
			}
		}(i)
	}
	wg.Wait()
}

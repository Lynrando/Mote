package desktop

import (
	"strings"
	"testing"
)

func TestBuildSandboxedHTMLDocumentFragmentAndFullDoc(t *testing.T) {
	lightTok := CurrentHTMLThemeTokens(false)
	darkTok := CurrentHTMLThemeTokens(true)
	if lightTok.Fg == "" || lightTok.Fg == "#ffffff" {
		t.Fatalf("expected dark legible foreground in light theme, got %q", lightTok.Fg)
	}
	if darkTok.Fg == "" || darkTok.Fg == "#000000" {
		t.Fatalf("expected light legible foreground in dark theme, got %q", darkTok.Fg)
	}
	if lightTok.Fg == darkTok.Fg {
		t.Fatalf("expected distinct light/dark foreground tokens, both %q", lightTok.Fg)
	}

	frag := `<div class="card"><h2>KPI</h2><p>42</p></div>`
	doc := BuildSandboxedHTMLDocument(frag, 7, lightTok)

	for _, want := range []string{
		`Content-Security-Policy`,
		`connect-src 'none'`,
		`frame-src 'none'`,
		`id="__mote_theme"`,
		`color-scheme: light`,
		`window.__moteGen=7;`,
		`<div id="__mote_root">`,
		frag,
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("fragment doc missing %q:\n%s", want, doc)
		}
	}

	fullDoc := `<!DOCTYPE html><html><head><title>Report</title><style>.x{color:red}</style></head><body><main>Hello</main></body></html>`
	wrapped := BuildSandboxedHTMLDocument(fullDoc, 12, darkTok)
	for _, want := range []string{
		`color-scheme: dark`,
		`window.__moteGen=12;`,
		`<div id="__mote_root"><main>Hello</main></div>`,
		`<style>.x{color:red}</style>`,
	} {
		if !strings.Contains(wrapped, want) {
			t.Fatalf("full doc missing %q:\n%s", want, wrapped)
		}
	}
	// Mote's base theme style must appear BEFORE author's <style> so author rules win.
	if strings.Index(wrapped, `id="__mote_theme"`) > strings.Index(wrapped, `<style>.x{color:red}</style>`) {
		t.Fatalf("expected __mote_theme injected before author style:\n%s", wrapped)
	}
}

func TestParseHeightTitleAndSafeExternalURL(t *testing.T) {
	gen, h, ok := ParseHeightTitle("__mote_h:5:312.4")
	if !ok || gen != 5 || h != 313 {
		t.Fatalf("ParseHeightTitle = (%d, %v, %v), want (5, 313, true)", gen, h, ok)
	}
	// Clamp low and high extremes.
	_, hLow, ok := ParseHeightTitle("__mote_h:1:4")
	if !ok || hLow != htmlMinHeightDIP {
		t.Fatalf("expected min clamp %d, got %v (ok=%v)", htmlMinHeightDIP, hLow, ok)
	}
	_, hHigh, ok := ParseHeightTitle("__mote_h:1:99999")
	if !ok || hHigh != htmlMaxHeightDIP {
		t.Fatalf("expected max clamp %d, got %v (ok=%v)", htmlMaxHeightDIP, hHigh, ok)
	}
	if _, _, ok := ParseHeightTitle("Regular Page Title"); ok {
		t.Fatal("expected non-mote title rejected")
	}

	if !IsSafeExternalURL("https://example.com/docs") || !IsSafeExternalURL("http://example.com") {
		t.Fatal("expected http/https URLs allowed")
	}
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "data:text/html,hi", "about:blank", ""} {
		if IsSafeExternalURL(bad) {
			t.Fatalf("expected %q blocked", bad)
		}
	}
}

func TestHTMLBlockPoolZeroOverheadWhenUnused(t *testing.T) {
	pool := NewHTMLBlockPool(nil, nil)
	defer pool.Close()

	pool.BeginFrame()
	pool.EndFrame()

	st := pool.Stats()
	if st.LiveWebViews != 0 || st.TotalCreated != 0 || st.CachedSnapshots != 0 {
		t.Fatalf("expected zero allocations/webviews when unused, got %+v", st)
	}
}

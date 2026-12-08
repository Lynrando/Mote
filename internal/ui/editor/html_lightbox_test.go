package editor

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestHTMLBlockHoverExpandLightboxAndEscape(t *testing.T) {
	rawHTML := `<section><h3>Q3 Metrics Dashboard</h3><table><tr><th>Metric</th><th>Value</th></tr><tr><td>Latency</td><td>12ms</td></tr></table></section>`
	docBytes := tiptap.MarkdownToDocBytes("Intro line\n\n<!-- mote:html -->\n" + rawHTML + "\n<!-- /mote:html -->\n")

	var renderedSlots []string
	ed := New(contracts.BlockEditorDeps{
		RenderHTMLBlock: func(c *ui.Context, slotKey, html string, width float32, dark bool) bool {
			renderedSlots = append(renderedSlots, slotKey)
			ui.Box(c).Key("stub-html-" + slotKey).FillWidth().Height(120)
			return true
		},
	})

	ed.SetDocument("note-html-lb", docBytes)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:     "note-html-lb",
			PaperWidth: 740,
		})
	}, 1100, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Must never show HTML code/edit mode buttons.
	for _, forbidden := range []string{"Code", "Split", "Edit HTML"} {
		if tt.HasText(forbidden) {
			t.Fatalf("expected pure-preview HTML block without %q chrome; texts=%v", forbidden, tt.Texts())
		}
	}
	if ed.hasActiveOverlay() {
		t.Fatal("expected lightbox closed at rest")
	}

	// Hover/select the HTML block to reveal the progressive corner expand pill, then click "Expand preview".
	ed.selectBlock(ed.doc.Blocks[1].ID)
	tt.Frame()
	if err := tt.Click("Expand preview"); err != nil {
		t.Fatalf("Click Expand preview failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !ed.hasActiveOverlay() || ed.lightboxHTMLKey == "" {
		t.Fatalf("expected HTML lightbox open after clicking Expand preview")
	}
	if !tt.HasText("Q3 Metrics Dashboard") || !tt.HasText("Close preview") {
		t.Fatalf("expected HTML lightbox header title & Close preview button; texts=%v", tt.Texts())
	}

	foundLightboxSlot := false
	for _, s := range renderedSlots {
		if s == ed.lightboxHTMLKey {
			foundLightboxSlot = true
			break
		}
	}
	if !foundLightboxSlot {
		t.Fatalf("expected RenderHTMLBlock called with lightbox slotKey %q, got %v", ed.lightboxHTMLKey, renderedSlots)
	}

	// Pressing Esc closes the HTML lightbox cleanly.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if ed.hasActiveOverlay() || ed.lightboxHTMLKey != "" {
		t.Fatal("expected Esc to close HTML lightbox cleanly")
	}
}

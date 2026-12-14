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

func TestHTMLBlockExpandLightboxPreservesFormattedInlinePreview(t *testing.T) {
	rawHTML := `<section><h3>Q3 Metrics Dashboard</h3><p>FormattedWorkflowBodySentinel</p></section>`
	docBytes := tiptap.MarkdownToDocBytes("Intro line\n\n<!-- mote:html -->\n" + rawHTML + "\n<!-- /mote:html -->\n")

	var inlineSnapshotOnlyWhileOpen int
	var inlineLiveWhileOpen int
	var lightboxLiveWhileOpen int
	var inlineLiveAfterClose int
	var phase string

	var ed *BlockEditor
	ed = New(contracts.BlockEditorDeps{
		RenderHTMLBlockState: func(c *ui.Context, slotKey, html, stateJSON string, width float32, dark bool, onSetState func(string)) bool {
			snapOnly := contracts.IsHTMLBlockSnapshotOnly(c, slotKey)
			switch phase {
			case "open":
				if slotKey == ed.lightboxHTMLKey {
					if !snapOnly {
						lightboxLiveWhileOpen++
					}
				} else {
					if snapOnly {
						inlineSnapshotOnlyWhileOpen++
					} else {
						inlineLiveWhileOpen++
					}
				}
			case "closed":
				if !snapOnly {
					inlineLiveAfterClose++
				}
			}
			contracts.ReportHTMLBlockHeight(c, slotKey, 180)
			ui.Box(c).Key("stub-html-" + slotKey).FillWidth().Height(180)
			return true
		},
	})
	ed.SetDocument("note-html-lb-preserve", docBytes)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, contracts.BlockEditorProps{
			NoteID:     "note-html-lb-preserve",
			PaperWidth: 740,
		})
	}, 1100, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	ed.selectBlock(ed.doc.Blocks[1].ID)
	tt.Frame()
	if err := tt.Click("Expand preview"); err != nil {
		t.Fatalf("Click Expand preview failed: %v", err)
	}
	phase = "open"
	tt.Frame()
	tt.Frame()

	// The document's inline htmlBlock behind the lightbox MUST NOT degrade into
	// unformatted plain-text fallback ("FormattedWorkflowBodySentinel").
	if tt.HasText("FormattedWorkflowBodySentinel") {
		t.Fatalf("inline htmlBlock degraded to unformatted plain-text fallback while lightbox is open; texts=%v", tt.Texts())
	}
	if inlineSnapshotOnlyWhileOpen == 0 {
		t.Fatalf("expected inline htmlBlock to render in snapshot-only mode while lightbox is open")
	}
	if inlineLiveWhileOpen != 0 {
		t.Fatalf("expected inline htmlBlock to yield native WebView while lightbox is open, got %d live calls", inlineLiveWhileOpen)
	}
	if lightboxLiveWhileOpen == 0 {
		t.Fatalf("expected lightbox htmlBlock to render live (snapshotOnly=false) while open")
	}

	// Closing the lightbox must immediately restore live rendering for the inline block.
	tt.Key(0, ui.KeyEscape)
	phase = "closed"
	tt.Frame()
	tt.Frame()
	if inlineLiveAfterClose == 0 {
		t.Fatalf("expected inline htmlBlock to resume live rendering after closing lightbox")
	}
}

package editor

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestHTMLBlockStateEditorBridgeAndUndo(t *testing.T) {
	var cbMu sync.Mutex
	var capturedSetState func(string)
	var receivedState string
	var dirtyCount atomic.Int32

	ed := New(contracts.BlockEditorDeps{
		RenderHTMLBlockState: func(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
			cbMu.Lock()
			receivedState = stateJSON
			capturedSetState = onSetState
			cbMu.Unlock()
			ui.Box(c).Key("mock-html-" + slotKey).FillWidth().Height(120)
			return true
		},
	})

	initDoc := EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			NewHTMLBlockWithState("<div>Interactive</div>", `{"filter":"Q1"}`),
		},
	})
	ed.SetDocument("n_html_state", initDoc)
	props := contracts.BlockEditorProps{
		NoteID:     "n_html_state",
		PaperWidth: contracts.WidthStandard,
		OnDirty:    func() { dirtyCount.Add(1) },
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, props) })
	}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	cbMu.Lock()
	gotInitState := receivedState
	setStateFn := capturedSetState
	cbMu.Unlock()
	if gotInitState != `{"filter":"Q1"}` || setStateFn == nil {
		t.Fatalf("expected initial state forwarded to RenderHTMLBlockState, got state=%q fn=%v", gotInitState, setStateFn != nil)
	}

	// Simulate window.mote.setState IPC mutation from WebView.
	setStateFn(`{"filter":"Q4","checked":[2,4]}`)
	tt.Frame()

	if dirtyCount.Load() == 0 {
		t.Fatal("expected OnDirty invoked after HTML block setState")
	}
	if got := ed.doc.Blocks[0].AttrString("state"); got != `{"filter":"Q4","checked":[2,4]}` {
		t.Fatalf("updated block state = %q", got)
	}
	md := tiptap.DocToMarkdown(ed.GetDocumentJSON())
	if !strings.Contains(md, "<!-- mote:html state=") {
		t.Fatalf("expected state serialized in Markdown comment, got:\n%s", md)
	}

	// Undo restores previous state {"filter":"Q1"}.
	ed.Undo()
	tt.Frame()
	if got := ed.doc.Blocks[0].AttrString("state"); got != `{"filter":"Q1"}` {
		t.Fatalf("after Undo state = %q, want {\"filter\":\"Q1\"}", got)
	}

	// Concurrent WebView IPC onSetState + background GetDocumentJSON snapshots must never race under -race.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 64; i++ {
			setStateFn(fmt.Sprintf(`{"step":%d}`, i))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 64; i++ {
			raw := ed.GetDocumentJSON()
			if len(raw) == 0 {
				t.Errorf("unexpected empty GetDocumentJSON during concurrent setState")
				return
			}
			_ = ed.CanUndo()
		}
	}()
	for i := 0; i < 8; i++ {
		tt.Frame()
	}
	wg.Wait()
	tt.Frame()
	if got := ed.doc.Blocks[0].AttrString("state"); !strings.Contains(got, `"step":`) {
		t.Fatalf("expected final concurrent state persisted, got %q", got)
	}
}

func TestBlockTransclusionRenderOpenSplitCreateAndSlashCommand(t *testing.T) {
	// Verify /embed slash aliases ("embed", "transclude", "引用", "嵌入").
	for _, q := range []string{"embed", "/embed", "transclude", "嵌入"} {
		matches := FilterSlashCommands(q, nil)
		if len(matches) == 0 || matches[0].ID != "embed" {
			t.Fatalf("FilterSlashCommands(%q) did not rank 'embed' first: %+v", q, matches)
		}
	}
	foundCNQuoteAlias := false
	for _, it := range FilterSlashCommands("引用", nil) {
		if it.ID == "embed" {
			foundCNQuoteAlias = true
			break
		}
	}
	if !foundCNQuoteAlias {
		t.Fatal("FilterSlashCommands(\"引用\") did not include 'embed'")
	}

	var openedNoteID, openedLabel, openedHeading string
	var splitNoteID, splitLabel, splitHeading string
	var createdTitle string

	foundNotes := map[string]*contracts.TranscludedPreview{
		"Design Spec": {
			NoteID:  "note_design",
			Title:   "Design Spec",
			Heading: "Goals",
			Lines:   []string{"Zero hover reflow across every surface.", "Pure Go CGO_ENABLED=0 builds."},
			Found:   true,
		},
	}

	ed := New(contracts.BlockEditorDeps{
		FetchNotePreview: func(target, heading, blockID string) (*contracts.TranscludedPreview, bool) {
			if p, ok := foundNotes[target]; ok {
				return p, true
			}
			return nil, false
		},
		OnOpenNoteLink: func(targetID, label, heading string) {
			openedNoteID, openedLabel, openedHeading = targetID, label, heading
		},
		OnOpenNoteLinkSplit: func(targetID, label, heading string) {
			splitNoteID, splitLabel, splitHeading = targetID, label, heading
		},
		OnCreateAndLink: func(title string) (string, string, error) {
			createdTitle = title
			foundNotes[title] = &contracts.TranscludedPreview{
				NoteID: "note_created",
				Title:  title,
				Lines:  []string{"Newly created transcluded note"},
				Found:  true,
			}
			return "note_created", title, nil
		},
	})

	md := "![[Design Spec#Goals]]\n\n![[Missing RFC]]"
	docJSON := tiptap.MarkdownToDocBytes(md)
	ed.SetDocument("n_embed", docJSON)
	props := contracts.BlockEditorProps{NoteID: "n_embed", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, props) })
	}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	for _, wantText := range []string{
		"Design Spec",
		"#Goals",
		"Zero hover reflow across every surface.",
		"Missing RFC",
		"Referenced note not found — click to create",
	} {
		if !tt.HasText(wantText) {
			t.Fatalf("expected moteEmbed text %q; texts=%v", wantText, tt.Texts())
		}
	}

	// Plain click on found embed header calls OnOpenNoteLink.
	if err := tt.Click("Design Spec"); err != nil {
		t.Fatalf("click Design Spec header: %v", err)
	}
	if openedNoteID != "note_design" || openedLabel != "Design Spec" || openedHeading != "Goals" {
		t.Fatalf("OnOpenNoteLink = (%q, %q, %q), want (note_design, Design Spec, Goals)", openedNoteID, openedLabel, openedHeading)
	}

	// ⌘Click on found embed header calls OnOpenNoteLinkSplit.
	if err := tt.ClickWith(ui.Cmd, "Design Spec"); err != nil {
		t.Fatalf("⌘Click Design Spec header: %v", err)
	}
	tt.Frame()
	if splitNoteID != "note_design" || splitLabel != "Design Spec" || splitHeading != "Goals" {
		t.Fatalf("OnOpenNoteLinkSplit = (%q, %q, %q), want (note_design, Design Spec, Goals)", splitNoteID, splitLabel, splitHeading)
	}

	// Clicking "Referenced note not found — click to create" creates the missing note.
	if err := tt.Click("Referenced note not found — click to create"); err != nil {
		t.Fatalf("click missing embed create action: %v", err)
	}
	tt.Frame()
	if createdTitle != "Missing RFC" || !tt.HasText("Newly created transcluded note") {
		t.Fatalf("expected missing note created and preview updated; created=%q texts=%v", createdTitle, tt.Texts())
	}
}

func TestBlockTransclusionExistingNoteMissingSectionOpensExistingAndCleanMenuCopy(t *testing.T) {
	var openedID, openedLabel, openedHeading string
	var createCalls int

	ed := New(contracts.BlockEditorDeps{
		FetchNotePreview: func(target, heading, blockID string) (*contracts.TranscludedPreview, bool) {
			if target == "Design Spec" && heading == "Obsolete Section" {
				return &contracts.TranscludedPreview{
					NoteID:     "note_design",
					Title:      "Design Spec",
					Heading:    heading,
					Found:      false,
					NoteExists: true,
				}, false
			}
			return nil, false
		},
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{
				{ID: "note_design", Title: "Design Spec"},
			}
		},
		OnOpenNoteLink: func(targetID, label, heading string) {
			openedID, openedLabel, openedHeading = targetID, label, heading
		},
		OnCreateAndLink: func(title string) (string, string, error) {
			createCalls++
			return "dup_id", title, nil
		},
	})

	ed.SetDocument("n_sec_miss", tiptap.MarkdownToDocBytes("![[Design Spec#Obsolete Section]]"))
	props := contracts.BlockEditorProps{NoteID: "n_sec_miss", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, props) })
	}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	const wantMsg = "Section not found in Design Spec — click to open note"
	if !tt.HasText(wantMsg) {
		t.Fatalf("expected honest missing-section copy %q; texts=%v", wantMsg, tt.Texts())
	}
	if tt.HasText("Referenced note not found — click to create") {
		t.Fatalf("must not offer duplicate note creation when note already exists; texts=%v", tt.Texts())
	}
	if err := tt.Click(wantMsg); err != nil {
		t.Fatalf("click missing-section button: %v", err)
	}
	if createCalls != 0 {
		t.Fatalf("expected 0 OnCreateAndLink calls for existing note, got %d", createCalls)
	}
	if openedID != "note_design" || openedLabel != "Design Spec" || openedHeading != "" {
		t.Fatalf("OnOpenNoteLink = (%q, %q, %q), want (note_design, Design Spec, \"\")", openedID, openedLabel, openedHeading)
	}

	// Verify embed picker custom target uses clean human copy ("Embed <target>"), never raw "![[...]]".
	ed.embedPicker = embedPickerState{
		open:        true,
		blockID:     ed.doc.Blocks[0].ID,
		anchorRect:  ui.Rect{X: 60, Y: 80, W: 120, H: 28},
		query:       "Roadmap#Q4",
		selectedIdx: 0,
	}
	tt.Frame()
	if !tt.HasText("Embed Roadmap#Q4") || tt.HasText("Embed ![[Roadmap#Q4]]") {
		t.Fatalf("expected clean 'Embed Roadmap#Q4' menu copy without raw syntax; texts=%v", tt.Texts())
	}
}

func TestWikilinkHoverPreview260msAndCmdClickSplit(t *testing.T) {
	docWithLink := json.RawMessage(`{
		"type":"doc",
		"content":[{
			"type":"paragraph",
			"content":[{
				"type":"noteLink",
				"attrs":{"targetId":"n_arch","label":"System Architecture","heading":"Storage"}
			}]
		}]
	}`)

	var normalOpened, splitOpened string
	ed := New(contracts.BlockEditorDeps{
		GetNoteHoverPreview: func(targetID, label string) (*contracts.NoteHoverPreview, bool) {
			if targetID == "n_arch" || label == "System Architecture" {
				return &contracts.NoteHoverPreview{
					NoteID:       "n_arch",
					Title:        "System Architecture",
					FolderPath:   "Engineering/Core",
					Tags:         []string{"architecture", "sqlite"},
					Excerpt:      "Local-first SQLite storage with content-addressed blobs.",
					UpdatedLabel: "2m ago",
				}, true
			}
			return nil, false
		},
		OnOpenNoteLink: func(targetID, label, heading string) {
			normalOpened = targetID + "#" + heading
		},
		OnOpenNoteLinkSplit: func(targetID, label, heading string) {
			splitOpened = targetID + "#" + heading
		},
	})
	ed.SetDocument("n_src", docWithLink)
	props := contracts.BlockEditorProps{NoteID: "n_src", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, props) })
	}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	// Locate the rendered noteLink hit rectangle.
	blk := ed.doc.Blocks[0]
	st := ed.richStates[blk.ID]
	if st == nil {
		t.Fatal("expected richState initialized")
	}
	metrics := contracts.DefaultTypographyMetrics()
	font := ui.Font{Family: theme.UIFamily(), Size: metrics.BodySize, Weight: 400, LineHeight: metrics.LineHeight}
	tl, hits := ed.buildInlineNoteLinkLayout(st, font, 680)
	if tl == nil || len(hits) == 0 {
		t.Fatal("expected inline noteLink layout hit")
	}
	selRects := tl.SelectionRects(ui.TextInputRange{Start: hits[0].startU16, End: hits[0].endU16})
	if len(selRects) == 0 {
		t.Fatal("expected non-empty selection rects for noteLink")
	}
	linkX := ed.focusedAnchorBounds.X
	linkY := ed.focusedAnchorBounds.Y
	if linkX == 0 && linkY == 0 {
		// Read from recorded comment block anchor bounds.
		if r, ok := ed.commentBlockRects[blk.ID]; ok {
			linkX = r.X + EditorTopHandleGutterWidth
			linkY = r.Y + 4
		}
	}
	px := linkX + selRects[0].X + selRects[0].W*0.5
	py := linkY + selRects[0].Y + selRects[0].H*0.5

	// Move pointer over the wikilink: < 260ms must NOT show hover preview yet.
	tt.Move(px, py)
	tt.Frame()
	if ed.hoverNoteKey == "" {
		t.Fatalf("expected hoverNoteKey tracked at (%v, %v)", px, py)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if tt.HasText("Local-first SQLite storage with content-addressed blobs.") {
		t.Fatal("hover card must not appear before 260ms threshold")
	}

	// Advance past 260ms: Liquid Glass hover preview card renders metadata + excerpt.
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{
		"System Architecture",
		"Engineering/Core",
		"#architecture",
		"#sqlite",
		"2m ago",
		"Local-first SQLite storage with content-addressed blobs.",
	} {
		if !tt.HasText(want) {
			t.Fatalf("hover preview missing %q; texts=%v", want, tt.Texts())
		}
	}

	// ⌘Click on the wikilink invokes OnOpenNoteLinkSplit instead of OnOpenNoteLink.
	tt.ClickAtWith(ui.Cmd, px, py)
	tt.Frame()
	if splitOpened != "n_arch#Storage" || normalOpened != "" {
		t.Fatalf("expected ⌘Click to invoke OnOpenNoteLinkSplit(n_arch#Storage), got split=%q normal=%q", splitOpened, normalOpened)
	}
}

func TestPDFAudioAttachmentPreviewCardsAndCaching(t *testing.T) {
	pdfSHA := strings.Repeat("a", 64)
	wavSHA := strings.Repeat("b", 64)
	pdfData := []byte("%PDF-1.7\n1 0 obj << /Type /Pages /Count 9 >> endobj\n2 0 obj << /Title (System Spec) >> endobj\n")
	wavData := makeTestWAV16Mono(8000, 12.0)

	var blobMu sync.Mutex
	blobCalls := map[string]int{}
	releaseReads := make(chan struct{})
	var invalidateCalls atomic.Int32
	doneCh := make(chan struct{}, 4)
	var openedActions []string

	ed := New(contracts.BlockEditorDeps{
		GetBlobBytes: func(sha256 string, maxBytes int) []byte {
			<-releaseReads
			blobMu.Lock()
			blobCalls[sha256]++
			blobMu.Unlock()
			switch sha256 {
			case pdfSHA:
				return pdfData
			case wavSHA:
				return wavData
			default:
				return nil
			}
		},
		Invalidate: func() {
			invalidateCalls.Add(1)
			select {
			case doneCh <- struct{}{}:
			default:
			}
		},
	})
	ed.SetOnOpenAttachment(func(sha256, filename, mimeType string, action AttachmentAction) error {
		openedActions = append(openedActions, filename+":"+string(action))
		return nil
	})

	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewAttachmentBlock(pdfSHA, "spec.pdf", 1536*1024, "application/pdf"),
			NewAttachmentBlock(wavSHA, "interview.wav", int64(len(wavData)), "audio/wav"),
		},
	}
	ed.SetDocument("n_att_cards", EncodeDocument(doc))
	props := contracts.BlockEditorProps{NoteID: "n_att_cards", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, props) })
	}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// Frame 1 & Frame 2 MUST NOT block while GetBlobBytes is still gated on releaseReads!
	tt.Frame()
	tt.Frame()
	if !tt.HasText("spec.pdf") || !tt.HasText("interview.wav") {
		t.Fatalf("expected immediate non-blocking lightweight attachment cards; texts=%v", tt.Texts())
	}

	// Unblock background blob inspection and wait for async Invalidate completions.
	close(releaseReads)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		blobMu.Lock()
		done := blobCalls[pdfSHA] >= 1 && blobCalls[wavSHA] >= 1
		blobMu.Unlock()
		if done && invalidateCalls.Load() >= 2 {
			break
		}
		select {
		case <-doneCh:
		case <-time.After(5 * time.Millisecond):
		}
	}

	tt.Frame()
	tt.Frame()

	for _, want := range []string{
		"spec.pdf",
		"System Spec",
		"PDF · 9 pages · 1.5 MB",
		"interview.wav",
		"00:12",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected attachment preview text %q; texts=%v", want, tt.Texts())
		}
	}

	// Verify GetBlobBytes was deduplicated while inflight and cached across subsequent frames.
	blobMu.Lock()
	gotPDFCalls := blobCalls[pdfSHA]
	gotWAVCalls := blobCalls[wavSHA]
	blobMu.Unlock()
	if gotPDFCalls != 1 || gotWAVCalls != 1 {
		t.Fatalf("expected GetBlobBytes called once per sha256 across frames, got pdf=%d wav=%d", gotPDFCalls, gotWAVCalls)
	}

	// Without in-app PDF/Audio callbacks wired, clicking Open and Play audio fall back to AttachmentActionOpen.
	if err := tt.Click("Open"); err != nil {
		t.Fatalf("click PDF Open: %v", err)
	}
	if err := tt.Click("Play audio"); err != nil {
		t.Fatalf("click Play audio: %v", err)
	}
	if len(openedActions) != 2 || openedActions[0] != "spec.pdf:open" || openedActions[1] != "interview.wav:open" {
		t.Fatalf("openedActions = %v", openedActions)
	}
}

func TestInAppPDFLightboxModalAndInlineAudioDeck(t *testing.T) {
	pdfSHA := strings.Repeat("c", 64)
	wavSHA := strings.Repeat("d", 64)
	pdfData := []byte("%PDF-1.7\n1 0 obj << /Type /Pages /Count 5 >> endobj\n")
	wavData := makeTestWAV16Mono(8000, 20.0)

	var (
		pdfViewRenderedSHA string
		pdfClosedCount     int
		toggledAudioSHA    string
		seekedAudioSHA     string
		seekedRatio        float64 = -1
		audState                   = contracts.InlineAudioState{}
		externalActions    []string
		invCh              = make(chan struct{}, 4)
	)

	ed := New(contracts.BlockEditorDeps{
		GetBlobBytes: func(sha256 string, maxBytes int) []byte {
			switch sha256 {
			case pdfSHA:
				return pdfData
			case wavSHA:
				return wavData
			default:
				return nil
			}
		},
		RenderPDFView: func(c *ui.Context, sha256 string) bool {
			pdfViewRenderedSHA = sha256
			ui.Text(c, "LIVE_PDF_WEBVIEW:"+sha256[:8]).Font(theme.UIFamily()).FontSize(12).TextColor(theme.Text())
			return true
		},
		OnClosePDFView: func() {
			pdfClosedCount++
		},
		OnToggleAudio: func(sha256, filename string) bool {
			toggledAudioSHA = sha256
			audState.Playing = !audState.Playing
			if audState.Playing {
				audState.CurrentSec = 5
				audState.DurationSec = 20
				audState.Progress = 0.25
			}
			return true
		},
		OnSeekAudio: func(sha256 string, ratio float64) {
			seekedAudioSHA = sha256
			seekedRatio = ratio
			audState.CurrentSec = ratio * 20
			audState.Progress = float32(ratio)
		},
		GetAudioState: func(sha256 string) contracts.InlineAudioState {
			if sha256 == wavSHA {
				return audState
			}
			return contracts.InlineAudioState{}
		},
		Invalidate: func() {
			select {
			case invCh <- struct{}{}:
			default:
			}
		},
	})
	ed.SetOnOpenAttachment(func(sha256, filename, mimeType string, action AttachmentAction) error {
		externalActions = append(externalActions, filename+":"+string(action))
		return nil
	})

	doc := &DocumentAST{
		Blocks: []*BlockNode{
			NewAttachmentBlock(pdfSHA, "handbook.pdf", 512*1024, "application/pdf"),
			NewAttachmentBlock(wavSHA, "memo.wav", int64(len(wavData)), "audio/wav"),
		},
	}
	ed.SetDocument("n_inapp_media", EncodeDocument(doc))
	props := contracts.BlockEditorProps{NoteID: "n_inapp_media", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, props) })
	}, 960, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	// Wait briefly for async metadata inspection to populate 5 pages & 00:20.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("PDF · 5 pages · 512 KB") && tt.HasText("00:20") {
			break
		}
		select {
		case <-invCh:
		case <-time.After(5 * time.Millisecond):
		}
	}

	// 1. Clicking "Preview" opens the In-App PDF Lightbox Modal instead of external OS open.
	if err := tt.Click("Preview"); err != nil {
		t.Fatalf("click PDF Preview: %v", err)
	}
	tt.Frame()
	if pdfViewRenderedSHA != pdfSHA || !tt.HasText("handbook.pdf · 5 pages") || !tt.HasText("LIVE_PDF_WEBVIEW:"+pdfSHA[:8]) {
		t.Fatalf("expected in-app PDF lightbox with 'handbook.pdf · 5 pages', rendered=%q texts=%v", pdfViewRenderedSHA, tt.Texts())
	}
	if len(externalActions) != 0 {
		t.Fatalf("expected 0 external opens when opening in-app PDF preview, got %v", externalActions)
	}

	// "Open externally" stays 1 click away in the PDF Lightbox header.
	if err := tt.Click("Open externally"); err != nil {
		t.Fatalf("click 'Open externally' in PDF modal: %v", err)
	}
	if len(externalActions) != 1 || externalActions[0] != "handbook.pdf:open" {
		t.Fatalf("expected external open from PDF modal button, got %v", externalActions)
	}

	// Esc closes the PDF Lightbox Modal cleanly and destroys the WebView via OnClosePDFView.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ed.lightboxPDFSHA != "" || pdfClosedCount != 1 {
		t.Fatalf("expected Esc to close PDF lightbox and call OnClosePDFView once, sha=%q closed=%d", ed.lightboxPDFSHA, pdfClosedCount)
	}

	// 2. Clicking "Play audio" toggles inline audio playback, flips label to "Pause audio", and shows MM:SS / MM:SS.
	if err := tt.Click("Play audio"); err != nil {
		t.Fatalf("click Play audio: %v", err)
	}
	tt.Frame()
	if toggledAudioSHA != wavSHA || !tt.HasText("00:05 / 00:20") {
		t.Fatalf("expected inline audio playing at '00:05 / 00:20', toggled=%q texts=%v", toggledAudioSHA, tt.Texts())
	}
	if _, ok := tt.Access("Pause audio"); !ok {
		t.Fatalf("expected Play button switched to 'Pause audio'; accs=%+v", tt.AccessAll())
	}

	// Clicking the waveform seeks via OnSeekAudio.
	waveRect, ok := tt.Find("Seek audio")
	if !ok || waveRect.W <= 0 {
		t.Fatalf("expected waveform bounds for 'Seek audio', got %v (ok=%v)", waveRect, ok)
	}
	tt.ClickAt(waveRect.X+waveRect.W*0.75, waveRect.Y+waveRect.H*0.5)
	tt.Frame()
	if seekedAudioSHA != wavSHA || seekedRatio < 0.70 || seekedRatio > 0.80 || !tt.HasText("00:15 / 00:20") {
		t.Fatalf("expected seek ~0.75 ('00:15 / 00:20'), got sha=%q ratio=%v texts=%v", seekedAudioSHA, seekedRatio, tt.Texts())
	}
}

func TestMermaidConvertToCanvasMenuAndUndoRedo(t *testing.T) {
	var convertedSource string
	ed := New(contracts.BlockEditorDeps{
		OnConvertMermaidToWhiteboard: func(mermaidCode string) (wbID, title string, err error) {
			convertedSource = mermaidCode
			return "wb_from_mmd", "Flow Canvas", nil
		},
		RenderEmbeddedWhiteboard: func(c *ui.Context, wbID string, height float32) {
			ui.Text(c, "EMBEDDED_WB:"+wbID).Font(theme.UIFamily()).FontSize(12).TextColor(theme.Text())
		},
	})

	mmdCode := "flowchart TD\n  A[Idea] --> B[Canvas]"
	mmdBlk := NewCodeBlock("mermaid", mmdCode)
	ed.SetDocument("n_mmd_conv", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{mmdBlk}}))
	props := contracts.BlockEditorProps{NoteID: "n_mmd_conv", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, props) })
	}, 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	// Open the ⋮⋮ block action menu for the decoded Mermaid block.
	ed.blockMenuID = ed.doc.Blocks[0].ID
	ed.blockMenuAnchorRect = ui.Rect{X: 48, Y: 80, W: 20, H: 22}
	tt.Frame()

	if !tt.HasText("Convert to Canvas") {
		t.Fatalf("expected 'Convert to Canvas' in Mermaid ⋮⋮ menu; texts=%v", tt.Texts())
	}
	if err := tt.Click("Convert to Canvas"); err != nil {
		t.Fatalf("click 'Convert to Canvas': %v", err)
	}
	tt.Frame()

	if convertedSource != mmdCode {
		t.Fatalf("convertedSource = %q, want %q", convertedSource, mmdCode)
	}
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "moteWhiteboard" {
		t.Fatalf("expected moteWhiteboard block after conversion, got %+v", ed.doc.Blocks)
	}
	wbNode := ed.doc.Blocks[0]
	if wbNode.AttrString("id") != "wb_from_mmd" || wbNode.AttrString("whiteboardId") != "wb_from_mmd" || wbNode.AttrString("title") != "Flow Canvas" {
		t.Fatalf("unexpected moteWhiteboard attrs: %+v", wbNode.Attrs)
	}
	if !tt.HasText("EMBEDDED_WB:wb_from_mmd") {
		t.Fatalf("expected embedded whiteboard rendered, texts=%v", tt.Texts())
	}

	// Undo restores the original Mermaid codeBlock.
	ed.Undo()
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "codeBlock" || ed.doc.Blocks[0].CodeText() != mmdCode {
		t.Fatalf("expected Undo to restore Mermaid codeBlock, got %+v", ed.doc.Blocks[0])
	}

	// Redo re-applies the moteWhiteboard block.
	ed.Redo()
	tt.Frame()
	if len(ed.doc.Blocks) != 1 || ed.doc.Blocks[0].Type != "moteWhiteboard" || ed.doc.Blocks[0].AttrString("id") != "wb_from_mmd" {
		t.Fatalf("expected Redo to restore moteWhiteboard, got %+v", ed.doc.Blocks[0])
	}
}

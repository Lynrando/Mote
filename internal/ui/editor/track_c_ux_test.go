package editor

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/renderers"
)

func TestTrackCSlashMenuCompactGroupingAndCollectionPickerSingle(t *testing.T) {
	if slashMenuRowH > 38 {
		t.Fatalf("expected compact slashMenuRowH <= 38, got %.1f", slashMenuRowH)
	}
	byID := make(map[string]SlashCommandItem, len(baseSlashCommands))
	for _, it := range baseSlashCommands {
		byID[it.ID] = it
	}
	if byID["toggleBlock"].Group != "Lists & Quotes" {
		t.Fatalf("expected toggleBlock in Lists & Quotes, got %q", byID["toggleBlock"].Group)
	}
	if byID["codeBlock"].Group != "Diagrams & Media" {
		t.Fatalf("expected codeBlock in Diagrams & Media, got %q", byID["codeBlock"].Group)
	}
	if byID["tag"].Group != "Page" {
		t.Fatalf("expected tag in Page group, got %q", byID["tag"].Group)
	}
	if byID["columns3"].IconName != "columns-3" {
		t.Fatalf("expected columns3 icon 'columns-3', got %q", byID["columns3"].IconName)
	}
	if byID["blockMath"].Label != "Equation" || strings.Contains(strings.ToLower(byID["blockMath"].Description), "latex") {
		t.Fatalf("expected plain-language Equation item, got %+v", byID["blockMath"])
	}
	if byID["whiteboard"].Shortcut != "/canvas" {
		t.Fatalf("expected whiteboard shortcut '/canvas', got %q", byID["whiteboard"].Shortcut)
	}
	for _, id := range []string{"toggleBlock", "callout", "columns2", "columns3", "table", "mermaid", "image", "attachment", "tag"} {
		if !strings.HasPrefix(byID[id].Shortcut, "/") {
			t.Errorf("expected slash command alias %q to be prefixed with '/', got %q", id, byID[id].Shortcut)
		}
	}
	for _, id := range []string{"h1", "bulletList", "orderedList", "taskList", "blockquote", "horizontalRule", "codeBlock", "blockMath"} {
		if strings.HasPrefix(byID[id].Shortcut, "/") {
			t.Errorf("expected Markdown trigger %q without '/', got %q", id, byID[id].Shortcut)
		}
	}
	// Searching bare alias without '/' still matches rank 0.
	if got := FilterSlashCommands("toggle", nil); len(got) == 0 || got[0].ID != "toggleBlock" {
		t.Fatalf("expected 'toggle' to rank toggleBlock first, got %+v", got)
	}
	if got := FilterSlashCommands("canvas", nil); len(got) == 0 || got[0].ID != "whiteboard" {
		t.Fatalf("expected 'canvas' to rank whiteboard first, got %+v", got)
	}

	// Single collection + OnCreateCollection wired -> /collection opens picker instead of silently auto-embedding.
	ed := New(contracts.BlockEditorDeps{
		ListCollections: func() []contracts.CollectionSummary {
			return []contracts.CollectionSummary{{ID: "col_only", Name: "Tasks"}}
		},
		OnCreateCollection: func() (string, string, error) {
			return "col_new", "New Collection", nil
		},
	})
	ed.SetDocument("n_col_single", tiptap.EmptyDocBytes())
	props := contracts.BlockEditorProps{NoteID: "n_col_single", PaperWidth: contracts.WidthStandard}
	ed.slashMenu = slashMenuState{open: true, blockID: ed.doc.Blocks[0].ID}
	ed.executeSlashCommand(nil, byID["collection"], props)
	if !ed.collectionPicker.open {
		t.Fatal("expected /collection with 1 collection + OnCreateCollection to open picker")
	}
}

func TestTrackCBubbleToolbarNestingAnchoringAndHeaderClamp(t *testing.T) {
	// 1. Inside tableCell, Turn into omits columns2, columns3, callout, codeBlock.
	tbl := NewTableBlock(2, 2)
	cellP := tbl.Children[0].Children[0].Children[0]
	cellP.Inlines = []InlineNode{{Type: "text", Text: "Cell text"}}
	ed := New(contracts.BlockEditorDeps{})
	ed.SetDocument("n_tb_nest", EncodeDocument(&DocumentAST{Blocks: []*BlockNode{tbl}}))
	cellP = ed.doc.Blocks[0].Children[0].Children[0].Children[0]
	st := ed.getOrSyncRichState(cellP)
	st.doc.SetSelection(0, 4)
	ed.focusedBlockID = cellP.ID
	ed.toolbarDropdown = tbDropTurn
	ed.rootBounds = ui.Rect{X: 0, Y: 54, W: 1000, H: 646}
	ed.focusedAnchorBounds = ui.Rect{X: 200, Y: 62, W: 300, H: 22}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.renderSelectionToolbarOverlay(c, contracts.BlockEditorProps{NoteID: "n_tb_nest", PaperWidth: contracts.WidthStandard})
	}, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	for _, forbidden := range []string{"Two columns", "Three columns", "Callout", "Code block"} {
		if tt.HasText(forbidden) {
			t.Fatalf("expected %q filtered out of bubble Turn into inside tableCell; texts=%v", forbidden, tt.Texts())
		}
	}
	// Clamped below HeaderH (54 + 4 = 58) when mounted below a topbar!
	turnBtn, ok := tt.Access("Text")
	if !ok {
		t.Fatal("expected bubble Turn into trigger")
	}
	if turnBtn.Bounds.Y < design.SurfaceHeaderBottom() {
		t.Fatalf("expected bubble toolbar clamped below topbar (%.1f), got Y=%.1f", design.SurfaceHeaderBottom(), turnBtn.Bounds.Y)
	}

	// 2. Color popover anchors near Color button (right side of toolbar), NOT far-left Turn button!
	ed.toolbarDropdown = tbDropColor
	ed.focusedAnchorBounds = ui.Rect{X: 300, Y: 260, W: 300, H: 22}
	tt.Frame()
	tt.Frame()
	turnAcc, _ := tt.Access("Text")
	colorPopLbl, okPop := tt.Find("Text color")
	if !okPop {
		t.Fatal("expected tb-color-menu rendered")
	}
	if colorPopLbl.X <= turnAcc.Bounds.X+120 {
		t.Fatalf("expected color popover anchored toward Color button (not far-left Turn button): turnX=%.1f colorPopX=%.1f",
			turnAcc.Bounds.X, colorPopLbl.X)
	}
	if _, okSw := tt.Access("Text color: Blue"); !okSw {
		t.Fatal("expected accessible label on text color swatch ('Text color: Blue')")
	}
	if _, okBg := tt.Access("Background color: Light yellow"); !okBg {
		t.Fatal("expected accessible label on background color swatch ('Background color: Light yellow')")
	}

	// 3. Top-level Turn into includes Three columns.
	topDoc := &DocumentAST{Blocks: []*BlockNode{NewParagraphBlock("Hello world")}}
	edTop := New(contracts.BlockEditorDeps{})
	edTop.SetDocument("n_tb_top", EncodeDocument(topDoc))
	p := edTop.doc.Blocks[0]
	stTop := edTop.getOrSyncRichState(p)
	stTop.doc.SetSelection(0, 5)
	edTop.focusedBlockID = p.ID
	edTop.toolbarDropdown = tbDropTurn
	edTop.focusedAnchorBounds = ui.Rect{X: 200, Y: 200, W: 300, H: 22}
	ttTop := ui.NewTesterWith(func(c *ui.Context) {
		edTop.renderSelectionToolbarOverlay(c, contracts.BlockEditorProps{NoteID: "n_tb_top", PaperWidth: contracts.WidthStandard})
	}, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	ttTop.Frame()
	if !ttTop.HasText("Three columns") {
		t.Fatalf("expected 'Three columns' in top-level Turn into menu; texts=%v", ttTop.Texts())
	}
}

func TestTrackCLinkPopoverHintAndExistingNoteLinkPrepopulate(t *testing.T) {
	ed := New(contracts.BlockEditorDeps{
		ListLinkableNotes: func() []contracts.LinkableNote {
			return []contracts.LinkableNote{{ID: "n1", Title: "Design Spec"}}
		},
	})
	doc := &DocumentAST{
		Blocks: []*BlockNode{
			{
				ID:   nextBlockID(),
				Type: "paragraph",
				Inlines: []InlineNode{
					{Type: "text", Text: "Read "},
					{Type: "noteLink", Attrs: map[string]any{"targetId": "n1", "label": "Design Spec"}},
					{Type: "text", Text: " and docs"},
				},
			},
		},
	}
	ed.SetDocument("n_link_ux", EncodeDocument(doc))
	blk := ed.doc.Blocks[0]
	st := ed.getOrSyncRichState(blk)
	props := contracts.BlockEditorProps{NoteID: "n_link_ux", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	// Select plain text "docs" -> shows "Replaces selection with note title" hint.
	plain := st.doc.Text().String()
	docsStart := len([]rune(plain[:strings.Index(plain, "docs")]))
	ed.focusedBlockID = blk.ID
	st.doc.SetSelection(docsStart, docsStart+4)
	tt.Frame()
	if err := tt.Click("Link"); err != nil {
		t.Fatalf("click Link: %v", err)
	}
	tt.Frame()
	if tt.HasText("Replaces selection with note title") {
		t.Fatalf("did not expect replace-selection hint now that note link preserves anchor text; texts=%v", tt.Texts())
	}
	// Picking a note link preserves the user's selected anchor text ("docs").
	if err := tt.Click("Design Spec"); err != nil {
		t.Fatalf("click Design Spec note option: %v", err)
	}
	tt.Frame()
	if got := InlinesDisplayPlainText(blk.Inlines); !strings.Contains(got, "docs") {
		t.Fatalf("expected selected anchor text 'docs' preserved on noteLink, got %q", got)
	}

	// Editing an existing noteLink pre-populates target note title.
	ed.toolbarDropdown = tbDropNone
	st.doc.SetSelection(5, 16) // "Design Spec"
	tt.Frame()
	if err := tt.Click("Link"); err != nil {
		t.Fatalf("click Link on existing noteLink: %v", err)
	}
	tt.Frame()
	if ed.linkInputText != "Design Spec" {
		t.Fatalf("expected linkInputText pre-populated with 'Design Spec', got %q", ed.linkInputText)
	}
}

func TestTrackCFriendlyFileTypeAndUnlinkedCollectionAndImagePill(t *testing.T) {
	cases := []struct {
		mime, file, want string
	}{
		{"application/pdf", "spec.pdf", "PDF"},
		{"application/zip", "archive.zip", "ZIP"},
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "a.docx", "Word"},
		{"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "b.xlsx", "Excel"},
		{"application/vnd.openxmlformats-officedocument.presentationml.presentation", "c.pptx", "PowerPoint"},
		{"text/markdown", "README.md", "Markdown"},
		{"text/plain", "notes.txt", "Text"},
		{"image/png", "pic.png", "Image"},
		{"audio/mpeg", "song.mp3", "Audio"},
		{"video/mp4", "clip.mp4", "Video"},
		{"application/json", "data.json", "JSON"},
		{"application/octet-stream", "dump.csv", "CSV"},
		{"application/octet-stream", "blob", "File"},
	}
	for _, tc := range cases {
		if got := friendlyFileType(tc.mime, tc.file); got != tc.want {
			t.Errorf("friendlyFileType(%q, %q) = %q, want %q", tc.mime, tc.file, got, tc.want)
		}
	}

	// Unlinked collection offers "Link collection…" + "Remove" and links in place.
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 60, G: 120, B: 200, A: 255})
		}
	}
	bmp := ui.NewBitmap(img)
	wVal, hVal := 120, 80
	ed := New(contracts.BlockEditorDeps{
		Renderer: renderers.New(),
		GetBlobBitmap: func(sha string, maxDim int) *ui.Bitmap {
			if sha == "sha_ok" {
				return bmp
			}
			return nil
		},
		ListCollections: func() []contracts.CollectionSummary {
			return []contracts.CollectionSummary{{ID: "db_42", Name: "Roadmap"}}
		},
	})
	ed.SetDocument("n_rich_ux", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			NewCollectionBlock("", "Unlinked"),
			NewImageBlock("sha_ok", &wVal, &hVal, ""),
			NewCodeBlock("mermaid", "flowchart LR\n  A --> B"),
			NewAttachmentBlock("sha_pdf", "guide.pdf", 2048, "application/pdf"),
		},
	}))
	props := contracts.BlockEditorProps{NoteID: "n_rich_ux", PaperWidth: contracts.WidthStandard}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() { ed.Render(c, props) })
	}, 1000, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	// Attachment renders "PDF", never raw "application/pdf".
	if tt.HasText("application/pdf") || !tt.HasText("2.0 KB · PDF") {
		t.Fatalf("expected friendly attachment label '2.0 KB · PDF', texts=%v", tt.Texts())
	}

	// Unlinked collection has Link collection… + Remove.
	if err := tt.Click("Link collection…"); err != nil {
		t.Fatalf("click 'Link collection…': %v", err)
	}
	tt.Frame()
	if err := tt.Click("Roadmap"); err != nil {
		t.Fatalf("click 'Roadmap' in picker: %v", err)
	}
	tt.Frame()
	if got := ed.doc.Blocks[0].AttrString("databaseId"); got != "db_42" {
		t.Fatalf("expected unlinked collection linked to db_42, got %q", got)
	}

	// Selecting populated image reveals Expand / Replace / Delete controls.
	ed.selectBlock(ed.doc.Blocks[1].ID)
	tt.Frame()
	for _, want := range []string{"Expand image", "Replace image", "Delete image"} {
		if _, ok := tt.Access(want); !ok {
			t.Fatalf("expected image hover pill control %q; accs=%+v", want, tt.AccessAll())
		}
	}

	// Selecting Mermaid preview reveals consolidated Expand diagram button right inside corner pill.
	ed.selectBlock(ed.doc.Blocks[2].ID)
	tt.Frame()
	if _, ok := tt.Access("Expand diagram"); !ok {
		t.Fatalf("expected consolidated 'Expand diagram' button in Mermaid preview pill")
	}
}

func TestTrackCFindBarEmptyNoZeroAndHumanRegexAndTOCNoDupClose(t *testing.T) {
	var toastTitle string
	ed := New(contracts.BlockEditorDeps{})
	ed.SetOnToast(func(kind, title, detail string) {
		toastTitle = title
	})
	ed.SetDocument("n_find_toc", tiptap.MarkdownToDocBytes("# Section One\n\nalpha beta alpha"))
	props := contracts.BlockEditorProps{NoteID: "n_find_toc", PaperWidth: contracts.WidthStandard, ShowTOC: true}
	ed.OpenFindReplace(true)
	ed.tocOpen = true

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ed.Render(c, props)
	}, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()
	tt.Frame()

	if tt.HasText("0 / 0") {
		t.Fatalf("expected '0 / 0' hidden when Find query is empty; texts=%v", tt.Texts())
	}
	if _, hasDupClose := tt.Access("Close outline"); hasDupClose {
		t.Fatal("expected duplicate 'Close outline' button omitted from pinned TOC header")
	}

	// Non-empty query with 0 matches shows "No matches".
	ed.find.query = "zzzz"
	ed.recomputeFindMatches()
	tt.Frame()
	if !tt.HasText("No matches") {
		t.Fatalf("expected 'No matches' for non-empty zero-match query; texts=%v", tt.Texts())
	}

	// Invalid regex shows friendly "Invalid regex pattern" without raw Go prefix.
	ed.find.useRegex = true
	ed.find.query = "[unclosed"
	ed.recomputeFindMatches()
	tt.Frame()
	if tt.HasText("error parsing regexp:") {
		t.Fatalf("expected humanized regex error without raw Go prefix; texts=%v", tt.Texts())
	}
	if got := humanizeRegexError(ed.find.regexError); !strings.HasPrefix(got, "Invalid regex pattern") {
		t.Fatalf("unexpected humanized regex error: %q", got)
	}

	// ReplaceAll emits confirmation toast count.
	ed.find.useRegex = false
	ed.find.query = "alpha"
	ed.find.replaceWith = "gamma"
	ed.recomputeFindMatches()
	n := ed.ReplaceAllMatches(props)
	if n != 2 || toastTitle != "Replaced 2 matches" {
		t.Fatalf("expected n=2 toast='Replaced 2 matches', got n=%d toast=%q", n, toastTitle)
	}
}

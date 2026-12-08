package editor

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestCodeBlockRemembersLastSelectedLanguage(t *testing.T) {
	hostLang := ""
	ed := New(contracts.BlockEditorDeps{
		GetLastCodeLanguage: func() string { return hostLang },
		OnCodeLanguageUsed:  func(lang string) { hostLang = lang },
	})
	ed.SetDocument("note_code_mem", EncodeDocument(&DocumentAST{
		Blocks: []*BlockNode{
			NewCodeBlock("plaintext", "x := 1"),
			NewParagraphBlock("```"),
			NewParagraphBlock(""),
			NewParagraphBlock("convert via menu"),
			NewParagraphBlock("convert via toolbar"),
			NewParagraphBlock("```py"),
			NewParagraphBlock("```"),
			NewCodeBlock("rust", "fn main() {}"),
		},
	}))
	props := contracts.BlockEditorProps{NoteID: "note_code_mem", PaperWidth: contracts.WidthStandard}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			c.Root().Background(theme.BgBody())
			ed.Render(c, props)
		})
	}, 960, 1200, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	// 1. Pick "Go" from the code block language popover -> updates block & host pref.
	cb0 := ed.doc.Blocks[0]
	ed.codeLangMenuID = cb0.ID
	ed.codeLangAnchorRect = ui.Rect{X: 80, Y: 80, W: 90, H: 24}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Go"); err != nil {
		t.Fatalf("click Go language option: %v", err)
	}
	tt.Frame()
	if got := cb0.AttrString("language"); got != "go" {
		t.Fatalf("cb0 language = %q, want go", got)
	}
	if hostLang != "go" {
		t.Fatalf("hostLang = %q, want go", hostLang)
	}

	// 2. Bare ``` shortcut uses remembered "go".
	pFence := ed.doc.Blocks[1]
	scBare := DetectMarkdownBlockShortcut("```")
	if !scBare.Matched || scBare.LanguageExplicit {
		t.Fatalf("expected bare ``` shortcut with LanguageExplicit=false, got %+v", scBare)
	}
	ed.applyMarkdownShortcut(pFence, scBare, props)
	if ed.doc.Blocks[1].Type != "codeBlock" || ed.doc.Blocks[1].AttrString("language") != "go" {
		t.Fatalf("bare ``` created %s(%q), want codeBlock(go)", ed.doc.Blocks[1].Type, ed.doc.Blocks[1].AttrString("language"))
	}

	// 3. Slash command /code uses remembered "go".
	pSlash := ed.doc.Blocks[2]
	ed.slashMenu = slashMenuState{open: true, blockID: pSlash.ID, startRune: 0}
	ed.executeSlashCommand(nil, SlashCommandItem{ID: "codeBlock"}, props)
	if ed.doc.Blocks[2].Type != "codeBlock" || ed.doc.Blocks[2].AttrString("language") != "go" {
		t.Fatalf("/code created %s(%q), want codeBlock(go)", ed.doc.Blocks[2].Type, ed.doc.Blocks[2].AttrString("language"))
	}

	// 4. Block action menu Turn into -> Code block uses remembered "go".
	pMenu := ed.doc.Blocks[3]
	ed.blockMenuID = pMenu.ID
	ed.blockMenuSubTurn = true
	ed.blockMenuAnchorRect = ui.Rect{X: 60, Y: 40, W: 42, H: 24}
	tt.Frame()
	if err := tt.Click("Code block"); err != nil {
		t.Fatalf("click Turn into Code block: %v", err)
	}
	tt.Frame()
	if ed.doc.Blocks[3].Type != "codeBlock" || ed.doc.Blocks[3].AttrString("language") != "go" {
		t.Fatalf("block menu Turn into created %s(%q), want codeBlock(go)", ed.doc.Blocks[3].Type, ed.doc.Blocks[3].AttrString("language"))
	}

	// 5. Explicit ```py shortcut creates python AND remembers python.
	pPy := ed.doc.Blocks[5]
	scPy := DetectMarkdownBlockShortcut("```py")
	if !scPy.Matched || !scPy.LanguageExplicit || scPy.Language != "python" {
		t.Fatalf("expected explicit python shortcut, got %+v", scPy)
	}
	ed.applyMarkdownShortcut(pPy, scPy, props)
	if ed.doc.Blocks[5].AttrString("language") != "python" || hostLang != "python" {
		t.Fatalf("explicit ```py got lang=%q hostLang=%q, want python", ed.doc.Blocks[5].AttrString("language"), hostLang)
	}

	// 6. Picking Mermaid does NOT overwrite remembered coding language ("python").
	ed.codeLangMenuID = cb0.ID
	ed.codeLangAnchorRect = ui.Rect{X: 80, Y: 80, W: 90, H: 24}
	tt.Frame()
	if err := tt.Click("Mermaid"); err != nil {
		t.Fatalf("click Mermaid option: %v", err)
	}
	tt.Frame()
	if cb0.AttrString("language") != "mermaid" {
		t.Fatalf("cb0 language = %q, want mermaid", cb0.AttrString("language"))
	}
	if hostLang != "python" {
		t.Fatalf("selecting Mermaid overwrote hostLang to %q, want python", hostLang)
	}

	// Next bare ``` still uses "python"!
	ed.applyMarkdownShortcut(ed.doc.Blocks[6], scBare, props)
	if ed.doc.Blocks[6].AttrString("language") != "python" {
		t.Fatalf("bare ``` after mermaid got %q, want python", ed.doc.Blocks[6].AttrString("language"))
	}

	// 7. Selection bubble toolbar Turn into -> Code block uses remembered "python".
	pTB := ed.doc.Blocks[4]
	ed.focusedBlockID = pTB.ID
	ed.requestFocusBlockID = pTB.ID
	tt.Frame()
	stTB := ed.getOrSyncRichState(pTB)
	stTB.doc.SetSelection(0, 7)
	ed.toolbarDropdown = tbDropTurn
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Code block"); err != nil {
		t.Fatalf("click toolbar Turn into Code block: %v", err)
	}
	tt.Frame()
	if ed.doc.Blocks[4].Type != "codeBlock" || ed.doc.Blocks[4].AttrString("language") != "python" {
		t.Fatalf("toolbar Turn into created %s(%q), want codeBlock(python)", ed.doc.Blocks[4].Type, ed.doc.Blocks[4].AttrString("language"))
	}

	// 8. Re-clicking Turn into -> Code block on an existing Rust block preserves Rust.
	tt.Move(0, 0)
	cbRust := ed.doc.Blocks[7]
	ed.blockMenuID = cbRust.ID
	ed.blockMenuSubTurn = true
	ed.blockMenuAnchorRect = ui.Rect{X: 60, Y: 40, W: 42, H: 24}
	tt.Frame()
	if err := tt.Click("Code block"); err != nil {
		t.Fatalf("click Turn into Code block on rust block: %v", err)
	}
	tt.Frame()
	if ed.doc.Blocks[7].AttrString("language") != "rust" {
		t.Fatalf("re-selecting Code block reset rust to %q", ed.doc.Blocks[7].AttrString("language"))
	}

	// 9. Explicitly choosing Plaintext updates remembered language back to plaintext.
	ed.codeLangMenuID = ed.doc.Blocks[6].ID
	ed.codeLangAnchorRect = ui.Rect{X: 80, Y: 360, W: 90, H: 24}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Plaintext"); err != nil {
		t.Fatalf("click Plaintext option: %v", err)
	}
	tt.Frame()
	if hostLang != "plaintext" {
		t.Fatalf("hostLang = %q, want plaintext", hostLang)
	}
}

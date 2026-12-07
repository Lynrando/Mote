package shell

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestPerNotePageWidthAndLastCodeLanguagePersistence(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	ctx := context.Background()
	noteA, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Note Alpha", Content: "Alpha body"})
	if err != nil {
		t.Fatalf("create noteA: %v", err)
	}
	noteB, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Note Beta", Content: "Beta body"})
	if err != nil {
		t.Fatalf("create noteB: %v", err)
	}
	noteC, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Note Gamma", Content: "Gamma body"})
	if err != nil {
		t.Fatalf("create noteC: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	fx.app.OpenNote(noteA.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1360, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Switch Note A to Wide via docmenu -> ONLY Note A changes; Note B & global default stay Standard.
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("click More actions: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Page width"); err != nil {
		t.Fatalf("click Page width: %v", err)
	}
	tt.Frame()
	if !tt.HasText("This note") {
		t.Fatalf("expected 'This note' scope caption in page width submenu, texts=%v", tt.Texts())
	}
	if err := tt.Click("Wide"); err != nil {
		t.Fatalf("click Wide: %v", err)
	}
	tt.Frame()

	if got := fx.app.NotePageWidth(noteA.ID); got != state.PageWidthWide {
		t.Fatalf("noteA width = %q, want wide", got)
	}
	if got := fx.app.NotePageWidth(noteB.ID); got != state.PageWidthStandard {
		t.Fatalf("noteB width = %q, want standard (must not be affected by noteA)", got)
	}
	if got := fx.st.Prefs().PageWidth; got != state.PageWidthStandard {
		t.Fatalf("global default PageWidth = %q, want standard", got)
	}

	// 2. Switch Note B to Full -> Note A remains Wide, Note B is Full, global remains Standard.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	fx.app.OpenNote(noteB.ID)
	tt.Frame()
	if err := tt.Click("More actions"); err != nil {
		t.Fatalf("click More actions on noteB: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Page width"); err != nil {
		t.Fatalf("click Page width on noteB: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Full"); err != nil {
		t.Fatalf("click Full on noteB: %v", err)
	}
	tt.Frame()

	if fx.app.NotePageWidth(noteA.ID) != state.PageWidthWide || fx.app.NotePageWidth(noteB.ID) != state.PageWidthFull {
		t.Fatalf("unexpected widths: A=%q B=%q", fx.app.NotePageWidth(noteA.ID), fx.app.NotePageWidth(noteB.ID))
	}

	// 3. Global Settings default affects unconfigured Note C, NOT pinned Note A/B.
	fx.app.SetPageWidth(state.PageWidthWide)
	if fx.app.NotePageWidth(noteC.ID) != state.PageWidthWide {
		t.Fatalf("unconfigured noteC should inherit global default wide, got %q", fx.app.NotePageWidth(noteC.ID))
	}
	if fx.app.NotePageWidth(noteB.ID) != state.PageWidthFull {
		t.Fatalf("noteB explicit override full must survive global default change, got %q", fx.app.NotePageWidth(noteB.ID))
	}

	// 4. DuplicateNote copies the source note's explicit page width override.
	fx.app.DuplicateNote(noteB.ID)
	dupID := fx.app.activeNoteID
	if dupID == "" || dupID == noteB.ID {
		t.Fatalf("expected duplicated note active, got %q", dupID)
	}
	if got := fx.app.NotePageWidth(dupID); got != state.PageWidthFull {
		t.Fatalf("duplicated note width = %q, want full (copied from noteB)", got)
	}

	// 5. LastCodeLanguage persists through shared editor deps across instances and ignores mermaid.
	deps1 := fx.app.buildEditorDeps()
	deps2 := fx.app.buildEditorDeps()
	deps1.OnCodeLanguageUsed("ts")
	if got := deps2.GetLastCodeLanguage(); got != "typescript" {
		t.Fatalf("expected normalized typescript shared across editors, got %q", got)
	}
	deps1.OnCodeLanguageUsed("mermaid")
	if got := deps2.GetLastCodeLanguage(); got != "typescript" {
		t.Fatalf("mermaid must not overwrite LastCodeLanguage, got %q", got)
	}

	// 6. Both NotePageWidths and LastCodeLanguage persist to ui_prefs.json and deep-copy on Clone().
	cp := fx.st.Prefs().Clone()
	cp.NotePageWidths[noteA.ID] = state.PageWidthStandard
	if fx.st.Prefs().PageWidthForNote(noteA.ID) != state.PageWidthWide {
		t.Fatalf("UIPrefs.Clone() aliased NotePageWidths map")
	}
	tmpDir := t.TempDir()
	if err := state.SaveUIPrefs(tmpDir, fx.st.Prefs()); err != nil {
		t.Fatalf("SaveUIPrefs: %v", err)
	}
	reloaded := state.LoadUIPrefs(tmpDir)
	if reloaded.PageWidthForNote(noteA.ID) != state.PageWidthWide ||
		reloaded.PageWidthForNote(noteB.ID) != state.PageWidthFull ||
		reloaded.LastCodeLanguage != "typescript" {
		t.Fatalf("reloaded prefs mismatch: widths=%v lastCode=%q", reloaded.NotePageWidths, reloaded.LastCodeLanguage)
	}

	// 7. Permanent delete prunes the deleted note's saved width override.
	fx.app.purgeNotePermanent(dupID)
	if _, exists := fx.st.Prefs().NotePageWidths[dupID]; exists {
		t.Fatalf("expected NotePageWidths entry pruned after permanent delete of %s", dupID)
	}
}

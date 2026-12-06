package design

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTextFieldFullBoxClickCursorClearablePasswordAndSelectAll(t *testing.T) {
	query := "initial"
	storedCopy := "hello"
	pass := "secret123"
	passVisible := false
	toggleCount := 0
	var fieldRect, copyRect, pwRect ui.Rect
	renameVal := "Old Title"
	var renameHandle ui.Handle
	wantRenameFocus := false
	areaVal := ""
	wantAreaFocus := false

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
			el := TextField(c, "search-box", &query, "Search items…",
				WithFieldSize(FieldSm),
				WithFieldWidth(240),
				WithLeadingIcon("search"),
				WithClearable(true),
			)
			fieldRect = el.Bounds()

			copyDraft := storedCopy
			copyEl := TextField(c, "copy-search", &copyDraft, "Filter copy…",
				WithFieldSize(FieldSm),
				WithFieldWidth(240),
				WithClearable(true),
				WithOnChange(func(v string) { storedCopy = v }),
			)
			copyRect = copyEl.Bounds()

			pwEl := TextField(c, "pw-box", &pass, "Passphrase",
				WithFieldSize(FieldSm),
				WithFieldWidth(240),
				WithFieldPassword(true),
				WithPasswordVisible(&passVisible),
				WithOnPasswordToggle(func(on bool) { toggleCount++ }),
			)
			pwRect = pwEl.Bounds()

			TextField(c, "ren-box", &renameVal, "Rename",
				WithFieldWidth(240),
				WithFieldHandle(&renameHandle),
				WithAutoFocus(wantRenameFocus),
				WithSelectAll(true),
			)
			wantRenameFocus = false

			TextAreaField(c, "ta-box", &areaVal, "Body notes",
				WithFieldWidth(240),
				WithFieldMinHeight(72),
				WithFieldRadius(10),
				WithAutoFocus(wantAreaFocus),
			)
			wantAreaFocus = false

			SelectValueField("sel-open", "Choice A").Open(true).Width(160).Render(c, nil)
		})
	}, 400, 480)
	tt.Frame()

	// 1. Hovering the left padding inside TextField yields CursorText,
	// and clicking it forwards focus to the inner TextInputBase.
	if fieldRect.W < 239 {
		t.Fatalf("expected fieldRect width ~240, got %+v", fieldRect)
	}
	tt.Move(fieldRect.X+4, fieldRect.Y+fieldRect.H/2)
	tt.Frame()
	if tt.Cursor() != ui.CursorText {
		t.Errorf("cursor on Field padding = %v, want CursorText", tt.Cursor())
	}
	tt.ClickAt(fieldRect.X+4, fieldRect.Y+fieldRect.H/2)
	tt.Type("!")
	tt.Frame()
	if query != "initial!" {
		t.Errorf("click on Field left padding did not focus input: query = %q, want %q", query, "initial!")
	}

	// 2. Clicking the inline clear button (right inside fieldRect) clears the field,
	// keeps field width constant (0pt jitter), and preserves focus.
	widthBefore := fieldRect.W
	tt.ClickAt(fieldRect.X+fieldRect.W-16, fieldRect.Y+fieldRect.H/2)
	tt.Frame()
	if query != "" {
		t.Errorf("query after clear = %q, want empty", query)
	}
	if fieldRect.W != widthBefore {
		t.Errorf("field width changed on clear: before=%.1f after=%.1f", widthBefore, fieldRect.W)
	}
	tt.Type("fresh")
	tt.Frame()
	if query != "fresh" {
		t.Errorf("focus was not kept after clicking clear: query = %q, want %q", query, "fresh")
	}

	// 3. Local-copy draft pattern with WithOnChange clears cleanly on inline clear click.
	tt.ClickAt(copyRect.X+copyRect.W-16, copyRect.Y+copyRect.H/2)
	tt.Frame()
	if storedCopy != "" {
		t.Errorf("storedCopy after clear = %q, want empty", storedCopy)
	}

	// 4. Password visibility toggle flips *revealed and invokes callback without losing focus.
	tt.ClickAt(pwRect.X+160, pwRect.Y+pwRect.H/2)
	tt.Frame()
	if err := tt.Click("Show passphrase"); err != nil {
		t.Fatalf("click password toggle: %v", err)
	}
	tt.Frame()
	if !passVisible || toggleCount != 1 {
		t.Fatalf("password toggle failed: visible=%v count=%d", passVisible, toggleCount)
	}
	tt.Type("4")
	tt.Frame()
	if pass != "secret1234" {
		t.Errorf("password toggle dropped focus: pass = %q, want %q", pass, "secret1234")
	}

	// 5. WithAutoFocus + WithSelectAll selects all existing text so typing replaces it in 1 step.
	wantRenameFocus = true
	tt.Frame()
	tt.Type("New Title")
	tt.Frame()
	if renameVal != "New Title" {
		t.Errorf("SelectAll did not replace existing text: renameVal = %q, want %q", renameVal, "New Title")
	}

	// 6. TextAreaField honors WithAutoFocus.
	wantAreaFocus = true
	tt.Frame()
	tt.Type("hello area")
	tt.Frame()
	if areaVal != "hello area" {
		t.Errorf("TextAreaField WithAutoFocus failed: areaVal = %q, want %q", areaVal, "hello area")
	}
}

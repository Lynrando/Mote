package whiteboard

import (
	"bytes"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func TestIssue52SelectionMiniBarVisualControlsZoomPillAndShortcutsModal(t *testing.T) {
	var openedNote string
	cv := New(contracts.WhiteboardDeps{
		OpenNote: func(noteID string) { openedNote = noteID },
		ListNotes: func() []noteops.NoteSummary {
			return []noteops.NoteSummary{
				{ID: "note-1", Title: "Architecture Overview", FolderPath: "Specs", Excerpt: "High-level design notes"},
			}
		},
	})
	cv.LoadScene("wb-issue52-visual", makeRichSampleScene("note-1", "note-2"))
	cv.selected = map[string]bool{"rect_1": true}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-issue52-visual"})
		})
	}, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Stroke width and Fill MUST be visually represented — no legacy text pills ("Thin", "Medium", "Bold", "Fill").
	for _, forbidden := range []string{"Thin", "Medium", "Bold", "Fill"} {
		for _, txt := range tt.Texts() {
			if txt == forbidden {
				t.Fatalf("Selection MiniBar still rendered legacy text pill %q; texts=%v", forbidden, tt.Texts())
			}
		}
	}

	// Open compact Stroke popover and verify all 3 visual stroke width bars work via accessible labels.
	if err := tt.Click("Stroke color & width"); err != nil {
		t.Fatalf("open Stroke popover: %v", err)
	}
	tt.Frame()
	for _, tc := range []struct {
		label string
		want  float64
	}{
		{"Thin stroke", 1},
		{"Bold stroke", 4},
		{"Medium stroke", 2},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click visual stroke bar %q: %v", tc.label, err)
		}
		if el := cv.Scene().Elements[cv.findElementIndex("rect_1")]; el.StrokeWidth != tc.want {
			t.Fatalf("after clicking %q: StrokeWidth=%.1f, want %.1f", tc.label, el.StrokeWidth, tc.want)
		}
	}

	// Open compact Fill popover and verify Fill swatch picker (No fill + harmonious aligned tints).
	if err := tt.Click("Fill color"); err != nil {
		t.Fatalf("open Fill popover: %v", err)
	}
	tt.Frame()
	for _, tc := range []struct {
		label string
		want  string
	}{
		{"Fill: No fill", "transparent"},
		{"Fill: Pink", "tint-rose"},
		{"Fill: Paper", "paper"},
		{"Fill: Blue", "tint-blue"},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click fill swatch %q: %v", tc.label, err)
		}
		if el := cv.Scene().Elements[cv.findElementIndex("rect_1")]; el.FillColor != tc.want {
			t.Fatalf("after clicking %q: FillColor=%q, want %q", tc.label, el.FillColor, tc.want)
		}
	}

	// 2. NoteCard selection mini-bar uses unambiguous icon-first Expand/Collapse action labels (never "Compact" / "Expanded").
	cv.selected = map[string]bool{"note_compact_1": true}
	tt.Frame()
	for _, txt := range tt.Texts() {
		if txt == "Compact" || txt == "Expanded" {
			t.Fatalf("NoteCard selection mini-bar still rendered ambiguous state text %q; texts=%v", txt, tt.Texts())
		}
	}
	if _, ok := tt.Access("Expand card"); !ok {
		t.Fatalf("expected 'Expand card' icon action button for compact NoteCard; access=%+v", tt.AccessAll())
	}
	// Compact NoteCard exposes open-note on the card header icon and context menu (not duplicated in the selection mini-bar).
	if _, dup := tt.Access("Open note"); dup {
		t.Fatalf("expected compact NoteCard selection mini-bar to omit duplicate 'Open note' button")
	}
	cv.openContextMenu(Point{X: 800, Y: 400}, "note_compact_1")
	tt.Frame()
	if err := tt.Click("Open note"); err != nil {
		t.Fatalf("click 'Open note' in compact NoteCard context menu: %v", err)
	}
	tt.Frame()
	if openedNote != "note-1" {
		t.Fatalf("expected OpenNote('note-1'), got %q", openedNote)
	}
	if err := tt.Click("Expand card"); err != nil {
		t.Fatalf("click 'Expand card': %v", err)
	}
	tt.Frame()
	if el := cv.Scene().Elements[cv.findElementIndex("note_compact_1")]; el.DisplayMode != NoteCardExpanded {
		t.Fatalf("expected note_compact_1 expanded, got %s", el.DisplayMode)
	}
	if _, ok := tt.Access("Collapse card"); !ok {
		t.Fatalf("expected 'Collapse card' icon action button for expanded NoteCard; access=%+v", tt.AccessAll())
	}
	if err := tt.Click("Collapse card"); err != nil {
		t.Fatalf("click 'Collapse card': %v", err)
	}
	if el := cv.Scene().Elements[cv.findElementIndex("note_compact_1")]; el.DisplayMode != NoteCardCompact {
		t.Fatalf("expected note_compact_1 collapsed back to compact, got %s", el.DisplayMode)
	}

	// 3. Zoom pill includes Fit to canvas (⇧1) and Keyboard shortcuts (?) triggers.
	cv.scene.Viewport = Viewport{X: -400, Y: -300, Zoom: 2.0}
	tt.Frame()
	if err := tt.Click("Fit to canvas"); err != nil {
		t.Fatalf("click Fit to canvas in zoom pill: %v", err)
	}
	tt.Frame()
	if cv.ZoomPercent() == 200 {
		t.Fatalf("expected Fit to canvas to adjust viewport away from 200%%, got %d%%", cv.ZoomPercent())
	}

	if err := tt.Click("Keyboard shortcuts"); err != nil {
		t.Fatalf("click Keyboard shortcuts in zoom pill: %v", err)
	}
	tt.Frame()
	if !cv.HelpOpen() {
		t.Fatal("expected Keyboard shortcuts button in zoom pill to open Help dialog")
	}

	// 4. Shortcuts modal clearly shows ⌘C / ⌘V / ⌘A (never bare V or A colliding with Select/Connector).
	texts := tt.Texts()
	hasCmdC, hasCmdV, hasCmdA := false, false, false
	bareVCount, bareACount := 0, 0
	for i, txt := range texts {
		prevIsCmd := i > 0 && texts[i-1] == "⌘"
		switch txt {
		case "C":
			if prevIsCmd {
				hasCmdC = true
			}
		case "V":
			if prevIsCmd {
				hasCmdV = true
			} else {
				bareVCount++
			}
		case "A":
			if prevIsCmd {
				hasCmdA = true
			} else {
				bareACount++
			}
		case "⌘C", "⌘V", "⌘A":
			t.Fatalf("expected split keycaps instead of joined %q; texts=%v", txt, texts)
		}
	}
	if !hasCmdC || !hasCmdV || !hasCmdA {
		t.Fatalf("expected split ⌘ C / ⌘ V / ⌘ A keycap pairs in shortcuts modal; texts=%v", texts)
	}
	// Only 1 bare V (Select) and 1 bare A (Connector) should appear in Tools section.
	if bareVCount != 1 || bareACount != 1 {
		t.Fatalf("expected exactly 1 bare V (Select) and 1 bare A (Connector), got V=%d A=%d; texts=%v", bareVCount, bareACount, texts)
	}

	// Pressing '?' again inside modal toggles Help dialog closed.
	tt.Key(ui.Shift, ui.KeySlash)
	tt.Frame()
	if cv.HelpOpen() {
		t.Fatal("expected second '?' press to toggle Help dialog closed")
	}
}

func TestIssue52InlineTextEditEscapeRevertsAndNewTextCleanup(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-issue52-inline", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "rect_edit",
				Type:        ElementRect,
				X:           120,
				Y:           120,
				Width:       180,
				Height:      90,
				StrokeColor: "ink",
				FillColor:   "paper",
				StrokeWidth: 2,
				Opacity:     1,
				Text:        "Original Title",
			},
		},
	})

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-issue52-inline"})
		})
	}, 1024, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Edit existing rect text, type replacement, press Esc -> reverts to "Original Title", not dirty!
	cv.startInlineEdit("rect_edit")
	tt.Frame()
	tt.Frame()
	if cv.inlineEdit == nil {
		t.Fatal("expected inlineEdit active")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Discarded Draft")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.inlineEdit != nil {
		t.Fatal("expected Esc to exit inline editing")
	}
	if got := cv.Scene().Elements[0].Text; got != "Original Title" {
		t.Fatalf("expected Esc to revert inline edit to %q, got %q", "Original Title", got)
	}
	if cv.Dirty() || cv.CanUndo() {
		t.Fatalf("expected Esc-canceled edit to leave dirty=false and CanUndo=false; dirty=%v canUndo=%v", cv.Dirty(), cv.CanUndo())
	}

	// 2. Edit existing rect text, type replacement, press ⌘Enter -> commits!
	cv.startInlineEdit("rect_edit")
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Committed Title")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if cv.inlineEdit != nil {
		t.Fatal("expected ⌘Enter to finish inline editing")
	}
	if got := cv.Scene().Elements[0].Text; got != "Committed Title" {
		t.Fatalf("expected ⌘Enter to commit %q, got %q", "Committed Title", got)
	}
	if !cv.Dirty() || !cv.CanUndo() {
		t.Fatalf("expected committed edit to mark dirty=true and push undo history")
	}

	// 3. New text element created with ToolText -> Esc cleans up empty/abandoned node completely!
	cv.mu.Lock()
	cv.dirty = false
	cv.mu.Unlock()
	cv.history.Reset()

	baseCount := len(cv.Scene().Elements)
	cv.SetTool(ToolText)
	tt.Frame()
	tt.ClickAt(480, 320)
	tt.Frame()
	tt.Frame()
	if cv.inlineEdit == nil || !cv.inlineEdit.isNewText {
		t.Fatal("expected ToolText click to start inline edit on newly created text node")
	}
	tt.Type("Aborted Note")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.inlineEdit != nil {
		t.Fatal("expected Esc to exit new text inline edit")
	}
	if len(cv.Scene().Elements) != baseCount {
		t.Fatalf("expected Esc on new text node to clean it up; count=%d want %d", len(cv.Scene().Elements), baseCount)
	}
	if cv.Dirty() || cv.CanUndo() {
		t.Fatalf("expected Esc-aborted new text node not to dirty canvas or push history")
	}

	// 4. New text element committed with ⌘Enter persists cleanly.
	cv.SetTool(ToolText)
	tt.Frame()
	tt.ClickAt(480, 320)
	tt.Frame()
	tt.Frame()
	tt.Type("Saved Canvas Note")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if len(cv.Scene().Elements) != baseCount+1 {
		t.Fatalf("expected committed new text node to remain; count=%d want %d", len(cv.Scene().Elements), baseCount+1)
	}
	if got := cv.Scene().Elements[len(cv.Scene().Elements)-1].Text; got != "Saved Canvas Note" {
		t.Fatalf("expected committed new text 'Saved Canvas Note', got %q", got)
	}
}

func TestIssue52LayeredEscapeProgression(t *testing.T) {
	cv := New(contracts.WhiteboardDeps{})
	cv.LoadScene("wb-issue52-esc", makeRichSampleScene("n1", "n2"))

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-issue52-esc"})
		})
	}, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Stack: Shapes popover + NoteCard menu + Selection + Non-select tool.
	cv.selected = map[string]bool{"rect_1": true}
	cv.tool = ToolRect
	cv.shapesMenuOpen = true
	cv.noteCardMenuID = "note_compact_1"
	tt.Frame()

	if !cv.HasEscapeTarget() {
		t.Fatal("expected HasEscapeTarget() == true")
	}

	// 1st Esc: closes NoteCard menu
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.noteCardMenuID != "" {
		t.Fatalf("expected 1st Esc to clear noteCardMenuID, got %q", cv.noteCardMenuID)
	}
	if !cv.shapesMenuOpen || len(cv.selected) != 1 || cv.tool != ToolRect {
		t.Fatal("expected 1st Esc to leave Shapes popover, selection, and tool intact")
	}

	// 2nd Esc: closes Shapes popover
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.shapesMenuOpen {
		t.Fatal("expected 2nd Esc to close Shapes popover")
	}
	if len(cv.selected) != 1 || cv.tool != ToolRect {
		t.Fatal("expected 2nd Esc to leave selection and tool intact")
	}

	// 3rd Esc: clears selection
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(cv.selected) != 0 {
		t.Fatalf("expected 3rd Esc to clear selection, got %v", cv.SelectedIDs())
	}
	if cv.tool != ToolRect {
		t.Fatalf("expected 3rd Esc to keep ToolRect before returning to Select, got %s", cv.tool)
	}

	// 4th Esc: returns to Select tool
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.tool != ToolSelect {
		t.Fatalf("expected 4th Esc to return to ToolSelect, got %s", cv.tool)
	}
	if cv.HasEscapeTarget() {
		t.Fatal("expected HasEscapeTarget() == false once canvas is completely idle")
	}

	// Active drag cancel via Esc restores snapshot without losing selection.
	cv.selected = map[string]bool{"rect_1": true}
	origX := cv.scene.Elements[cv.findElementIndex("rect_1")].X
	tt.Frame()
	tt.Press(320, 160)
	tt.Move(460, 240)
	tt.Frame()
	if cv.drag == nil {
		t.Fatal("expected active drag while pointer held")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.drag != nil {
		t.Fatal("expected Esc to cancel active drag")
	}
	if gotX := cv.scene.Elements[cv.findElementIndex("rect_1")].X; gotX != origX {
		t.Fatalf("expected Esc drag cancel to restore X=%.1f, got %.1f", origX, gotX)
	}
}

func TestIssue52NotePickerAutoFocusKeyboardNavScrollAndSingleClick(t *testing.T) {
	notes := make([]noteops.NoteSummary, 0, 16)
	for i := 1; i <= 16; i++ {
		notes = append(notes, noteops.NoteSummary{
			ID:         fmt.Sprintf("n-%02d", i),
			Title:      fmt.Sprintf("Research Note %02d", i),
			FolderPath: "Research",
			Excerpt:    fmt.Sprintf("Summary for item %02d", i),
		})
	}

	cv := New(contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary { return notes },
	})
	cv.LoadScene("wb-issue52-picker", DefaultScene())

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-issue52-picker"})
		})
	}, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// 1. Open Note Picker -> search input is auto-focused immediately; no duplicate "Attach" button on every row!
	cv.OpenNotePicker()
	tt.Frame()
	tt.Frame()
	if !cv.PickerOpen() {
		t.Fatal("expected picker open")
	}
	attachCount := 0
	for _, txt := range tt.Texts() {
		if txt == "Attach" {
			attachCount++
		}
	}
	// Footer `↵ Attach` Kbd hint (1) + single primary footer "Attach" button (a11y label + text = 2) = 3 total,
	// confirming zero duplicate per-row "Attach" buttons across 16 rows.
	if attachCount > 3 {
		t.Fatalf("expected duplicate per-row 'Attach' buttons to be removed (got %d); texts=%v", attachCount, tt.Texts())
	}
	if acc, ok := tt.Access("Attach"); !ok || acc.Disabled {
		t.Fatalf("expected primary 'Attach' button enabled when a row is highlighted (matching ↵ Attach); ok=%v acc=%+v", ok, acc)
	}

	// Typing immediately filters without clicking the search input!
	tt.Type("Note 14")
	tt.Frame()
	tt.Frame()
	if cv.picker.query != "Note 14" {
		t.Fatalf("expected auto-focused search input to receive typed text 'Note 14', got %q", cv.picker.query)
	}
	if !tt.HasText("Research Note 14") || tt.HasText("Research Note 01") {
		t.Fatalf("expected filtered list to show only Research Note 14; texts=%v", tt.Texts())
	}

	// Press Enter -> attaches highlighted match immediately and closes picker!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.PickerOpen() {
		t.Fatal("expected Enter to attach highlighted note and close picker")
	}
	if len(cv.Scene().Elements) != 1 || cv.Scene().Elements[0].NoteID != "n-14" {
		t.Fatalf("expected Enter to attach n-14, got %+v", cv.Scene().Elements)
	}

	// 2. Re-open picker -> navigate down 11 items with ↓ (scrolls into view!), ↑ once, Enter attaches Research Note 11!
	cv.OpenNotePicker()
	tt.Frame()
	tt.Frame()
	for step := 1; step <= 11; step++ {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if cv.picker.activeIndex != step {
			t.Fatalf("after %d KeyDown presses, activeIndex=%d want %d", step, cv.picker.activeIndex, step)
		}
	}
	tt.Frame()
	if cv.picker.scroll.Y <= 0 {
		t.Fatalf("expected picker scroll container to scroll highlighted item into view (Y > 0), got Y=%v", cv.picker.scroll.Y)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if cv.picker.activeIndex != 10 {
		t.Fatalf("expected KeyUp to move activeIndex to 10, got %d", cv.picker.activeIndex)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.PickerOpen() {
		t.Fatal("expected Enter after ↑/↓ navigation to attach highlighted note and close picker")
	}
	if len(cv.Scene().Elements) != 2 || cv.Scene().Elements[1].NoteID != "n-11" {
		t.Fatalf("expected Enter to attach n-11, got %+v", cv.Scene().Elements)
	}

	// 3. Single-click a note row attaches immediately in ONE step!
	cv.OpenNotePicker()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Research Note 02"); err != nil {
		t.Fatalf("single-click Research Note 02: %v", err)
	}
	tt.Frame()
	if cv.PickerOpen() {
		t.Fatal("expected single-click on note row to attach and close immediately")
	}
	if len(cv.Scene().Elements) != 3 || cv.Scene().Elements[2].NoteID != "n-02" {
		t.Fatalf("expected single-click to attach n-02, got %+v", cv.Scene().Elements)
	}

	// 4. Dedicated leading checkboxes support clean multi-select batch attach.
	cv.OpenNotePicker()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Select Research Note 03"); err != nil {
		t.Fatalf("click leading checkbox for Note 03: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select Research Note 04"); err != nil {
		t.Fatalf("click leading checkbox for Note 04: %v", err)
	}
	tt.Frame()
	if !cv.PickerOpen() {
		t.Fatal("expected checking multi-select boxes to keep picker open")
	}
	if err := tt.Click("Attach 2"); err != nil {
		t.Fatalf("click 'Attach 2': %v", err)
	}
	tt.Frame()
	if cv.PickerOpen() {
		t.Fatal("expected batch confirm to close picker")
	}
	if len(cv.Scene().Elements) != 5 {
		t.Fatalf("expected batch attach of 2 notes (total 5), got %d", len(cv.Scene().Elements))
	}
}

func TestIssue52NoteCardDeduplicatedChromeZeroClippedMenu(t *testing.T) {
	var openedID string
	cv := New(contracts.WhiteboardDeps{
		OpenNote: func(noteID string) { openedID = noteID },
		ListNotes: func() []noteops.NoteSummary {
			return []noteops.NoteSummary{
				{ID: "note-exp", Title: "Expanded Design Spec", FolderPath: "Product", Excerpt: "Spec body"},
			}
		},
	})
	cv.LoadScene("wb-issue52-nc", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{
				ID:          "nc_exp_1",
				Type:        ElementNoteCard,
				X:           180,
				Y:           120,
				Width:       NoteCardExpandedDefaultWidth,
				Height:      NoteCardExpandedDefaultHeight,
				StrokeColor: "ink",
				FillColor:   "paper",
				StrokeWidth: 1,
				Opacity:     1,
				NoteID:      "note-exp",
				Title:       "Expanded Design Spec",
				FolderPath:  "Product",
				Excerpt:     "Spec body",
				DisplayMode: NoteCardExpanded,
			},
		},
	})
	cv.selected = map[string]bool{"nc_exp_1": true}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-issue52-nc"})
		})
	}, 1280, 820, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	// Expanded NoteCard header MUST NOT render duplicate Collapse or clipped "More options" (⋯) buttons!
	if _, ok := tt.Access("More options"); ok {
		t.Fatal("expanded NoteCard header still renders duplicate/clipped 'More options' button")
	}
	if _, ok := tt.Access("Collapse to compact card"); ok {
		t.Fatal("expanded NoteCard header still duplicates 'Collapse to compact card' alongside Selection MiniBar")
	}

	// Floating Selection MiniBar cleanly owns Collapse card, Duplicate, Lock, Remove from canvas.
	// Expanded NoteCard header owns Open note so it is never duplicated on selected+hovered cards.
	for _, want := range []string{"Collapse card", "Duplicate", "Lock", "Remove from canvas"} {
		if _, ok := tt.Access(want); !ok {
			t.Fatalf("expected Selection MiniBar to expose %q; access=%+v", want, tt.AccessAll())
		}
	}
	if _, dup := tt.Access("Open note"); dup {
		t.Fatalf("expected expanded NoteCard mini-bar to omit duplicate 'Open note' (already in card header)")
	}

	// Subtle hover open-note button in card header still works directly.
	if err := tt.Click("Open note: Expanded Design Spec"); err != nil {
		t.Fatalf("click card header open-note icon: %v", err)
	}
	if openedID != "note-exp" {
		t.Fatalf("expected OpenNote('note-exp'), got %q", openedID)
	}
}

func TestIssue52HonestPersistenceLoadSaveAndUploadErrors(t *testing.T) {
	var mu sync.Mutex
	var errEvents []string
	recordErr := func(title, detail string) {
		mu.Lock()
		errEvents = append(errEvents, title+": "+detail)
		mu.Unlock()
	}

	// 1. Load failure surfaces inline error state + Retry banner instead of silent empty canvas!
	var shouldFailLoad atomic.Bool
	shouldFailLoad.Store(true)
	var shouldFailSave atomic.Bool
	shouldFailSave.Store(true)
	var saveAttempts atomic.Int32

	validSceneRaw, _ := MarshalScene(Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "r1", Type: ElementRect, X: 80, Y: 80, Width: 140, Height: 80, StrokeColor: "ink", FillColor: "paper", StrokeWidth: 2, Opacity: 1, Text: "Recovered"},
		},
	})

	cv := New(contracts.WhiteboardDeps{
		LoadWhiteboard: func(wbID string) (*model.Whiteboard, error) {
			if shouldFailLoad.Load() {
				return nil, errors.New("disk I/O timeout")
			}
			return &model.Whiteboard{
				ID:        wbID,
				Title:     "Recovered Board",
				SceneJSON: validSceneRaw,
			}, nil
		},
		SaveWhiteboard: func(wbID string, payload contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			saveAttempts.Add(1)
			if shouldFailSave.Load() {
				return nil, errors.New("database locked")
			}
			return &model.Whiteboard{ID: wbID, SceneJSON: payload.SceneJSON}, nil
		},
		UploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			return nil, errors.New("storage quota exceeded")
		},
	})
	cv.SetOnError(recordErr)
	cv.autosaveDelay = 25 * time.Millisecond

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-honest-1"})
		})
	}, 1024, 720, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	if cv.LoadError() == "" {
		t.Fatal("expected LoadError() populated when LoadWhiteboard fails")
	}
	if !tt.HasText("Unable to load canvas") || !tt.HasText("disk I/O timeout") || !tt.HasText("Retry") {
		t.Fatalf("expected inline load error banner with Retry button; texts=%v", tt.Texts())
	}
	if _, ok := tt.Access("Shapes"); ok {
		t.Fatal("expected editing dock hidden while canvas is in load-error state")
	}

	// Embedded preview also surfaces load error honestly instead of "Empty canvas".
	ttEmb := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-honest-1", Embedded: true, Height: 240})
		})
	}, 640, 280, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	ttEmb.Frame()
	if !ttEmb.HasText("Unable to load canvas") || ttEmb.HasText("Empty canvas · Click to edit") {
		t.Fatalf("expected embedded preview to show load error instead of empty state; texts=%v", ttEmb.Texts())
	}

	// Retry once load recovers -> loads real scene!
	shouldFailLoad.Store(false)
	if err := tt.Click("Retry"); err != nil {
		t.Fatalf("click Retry button: %v", err)
	}
	tt.Frame()
	if cv.LoadError() != "" {
		t.Fatalf("expected LoadError cleared after successful retry, got %q", cv.LoadError())
	}
	if len(cv.Scene().Elements) != 1 || cv.Scene().Elements[0].Text != "Recovered" {
		t.Fatalf("expected recovered scene after retry, got %+v", cv.Scene().Elements)
	}

	// 2. Autosave failure MUST keep dirty=true and report error via OnError!
	cv.selected = map[string]bool{"r1": true}
	cv.applyFillColor("tint-blue")
	if !cv.Dirty() {
		t.Fatal("expected Dirty() == true after edit")
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for saveAttempts.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	if saveAttempts.Load() == 0 {
		t.Fatal("expected debounced autosave timer to fire")
	}
	if !cv.Dirty() {
		t.Fatal("autosave failure cleared dirty=false! Dirty() MUST remain true when SaveWhiteboard returns an error")
	}
	if !strings.Contains(cv.SaveError(), "database locked") {
		t.Fatalf("expected SaveError to record 'database locked', got %q", cv.SaveError())
	}

	// FlushSave failure also keeps dirty=true!
	if err := cv.FlushSave(); err == nil {
		t.Fatal("expected FlushSave to return error while SaveWhiteboard fails")
	}
	if !cv.Dirty() {
		t.Fatal("FlushSave failure cleared dirty=false!")
	}

	// Once SaveWhiteboard succeeds, FlushSave clears dirty=false and SaveError!
	shouldFailSave.Store(false)
	if err := cv.FlushSave(); err != nil {
		t.Fatalf("expected FlushSave to succeed after recovery, got %v", err)
	}
	if cv.Dirty() || cv.SaveError() != "" {
		t.Fatalf("expected clean state after successful save; dirty=%v saveErr=%q", cv.Dirty(), cv.SaveError())
	}

	// 3. Image drop upload failure emits OnError instead of silently dropping!
	tmpPNG := filepath.Join(t.TempDir(), "fail.png")
	if err := os.WriteFile(tmpPNG, makeTestPNGBytes(t, 16, 16, color.RGBA{R: 50, G: 100, B: 200, A: 255}), 0o600); err != nil {
		t.Fatalf("write temp png: %v", err)
	}
	beforeCount := len(cv.Scene().Elements)
	tt.DropFiles(300, 300, tmpPNG)
	tt.Frame()
	if len(cv.Scene().Elements) != beforeCount {
		t.Fatalf("expected failed image upload not to add broken element")
	}

	mu.Lock()
	gotErrs := strings.Join(errEvents, " | ")
	mu.Unlock()
	for _, want := range []string{"Failed to load canvas: disk I/O timeout", "Failed to save canvas: database locked", "Failed to upload image: storage quota exceeded"} {
		if !strings.Contains(gotErrs, want) {
			t.Fatalf("expected OnError callback to include %q; got: %s", want, gotErrs)
		}
	}
}

func TestIssue52RetinaVisualVerify(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MOTE_ISSUE52_VERIFY_DIR"))
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}
	}

	notes := []noteops.NoteSummary{
		{ID: "note-1", Title: "Architecture Overview", FolderPath: "Specs/Core", Excerpt: "Native Go + MyGo GPU pipeline with zero WebView overhead.", Tags: []string{"architecture", "gpu"}},
		{ID: "note-2", Title: "Whiteboard UX Audit", FolderPath: "Design/Q4", Excerpt: "Visual direct representation, calm chrome, and honest persistence.", Tags: []string{"ux", "canvas"}},
		{ID: "note-3", Title: "Keyboard Shortcut Matrix", FolderPath: "Specs/Core", Excerpt: "Consistent Esc, Enter, and Cmd+S ergonomics across windows."},
		{ID: "note-4", Title: "Release Checklist", FolderPath: "Engineering", Excerpt: "2x Retina Light and Dark verification pass."},
	}

	saveShot := func(t *testing.T, name string, tt *ui.Tester) {
		t.Helper()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil || buf.Len() < 1500 {
			t.Fatalf("encode %s failed: err=%v len=%d", name, err, buf.Len())
		}
		if outDir != "" {
			p := filepath.Join(outDir, name+".png")
			if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
				t.Fatalf("write %s: %v", p, err)
			}
		}
	}

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			cv := New(contracts.WhiteboardDeps{
				ListNotes: func() []noteops.NoteSummary { return notes },
				OpenNote:  func(string) {},
				CreateNoteForAttach: func(title string, folderID *string) (*noteops.NoteSummary, error) {
					return &noteops.NoteSummary{ID: "note-new", Title: title}, nil
				},
			})
			cv.LoadScene("wb-retina-"+mode, makeRichSampleScene("note-1", "note-2"))

			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(dark, func() {
					cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-retina-" + mode})
				})
			}, 1280, 820, ui.TesterOptions{
				Dark:        dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetScale(2.0)

			// (a) Selection MiniBar with visual stroke bars & fill swatches + Zoom pill with Fit & Shortcuts.
			cv.selected = map[string]bool{"rect_1": true}
			tt.Frame()
			tt.Frame()
			saveShot(t, "a_minibar_"+mode, tt)

			// (b) Selected Expanded NoteCard with deduplicated chrome + Selection MiniBar above it.
			cv.selected = map[string]bool{"note_expanded_1": true}
			tt.Frame()
			tt.Frame()
			saveShot(t, "b_notecard_"+mode, tt)

			// (c) Zoom pill + Shortcuts Help modal (⌘C / ⌘V / ⌘A).
			cv.selected = make(map[string]bool)
			cv.SetHelpOpen(true)
			tt.Frame()
			tt.Frame()
			saveShot(t, "c_shortcuts_zoom_"+mode, tt)
			cv.SetHelpOpen(false)

			// (d) Note Picker with keyboard highlight on row 1 (index 1).
			cv.OpenNotePicker()
			tt.Frame()
			tt.Key(0, ui.KeyDown)
			tt.Frame()
			tt.Frame()
			saveShot(t, "d_picker_"+mode, tt)
			cv.picker.open = false
		})
	}
}

func TestStage2BWhiteboardPaletteTokensSingleNoteCardDeleteAndFlushErr(t *testing.T) {
	// 1. PaletteFor uses design.ColorBrandAccent() and ColorBrandAccentForeground() across surfaces & schemes.
	prevSurface := theme.Surface()
	defer theme.SetSurface(prevSurface)
	for _, surf := range []theme.SurfacePreset{theme.SurfaceGlass} {
		theme.SetSurface(surf)
		for _, dark := range []bool{false, true} {
			pal := PaletteFor(dark)
			theme.WithDark(dark, func() {
				if pal.Primary != design.ColorBrandAccent() {
					t.Errorf("surface=%s dark=%v: pal.Primary=%+v want %+v", surf, dark, pal.Primary, design.ColorBrandAccent())
				}
				if pal.PrimaryFg != design.ColorBrandAccentForeground() {
					t.Errorf("surface=%s dark=%v: pal.PrimaryFg=%+v want %+v", surf, dark, pal.PrimaryFg, design.ColorBrandAccentForeground())
				}
				if pal.Primary == pal.PrimaryFg {
					t.Errorf("surface=%s dark=%v: Primary and PrimaryFg must contrast, both=%+v", surf, dark, pal.Primary)
				}
			})
		}
	}

	// 2. NoteCard right-click context menu shows ONLY "Remove from canvas" (no duplicate "Delete").
	cv := New(contracts.WhiteboardDeps{
		OpenNote: func(string) {},
	})
	cv.LoadScene("wb-ctx-dedup", Scene{
		Version:  1,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "nc_1", Type: ElementNoteCard, NoteID: "note-1", Title: "Design Note", X: 100, Y: 100, Width: 260, Height: 140, DisplayMode: NoteCardCompact, Opacity: 1},
		},
	})
	cv.selected = map[string]bool{"nc_1": true}
	cv.openContextMenu(Point{X: 160, Y: 140}, "nc_1")

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-ctx-dedup"})
		})
	}, 1024, 680, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()

	removeCount := 0
	for _, txt := range tt.Texts() {
		if txt == "Remove from canvas" {
			removeCount++
		}
		if txt == "Delete" {
			t.Fatalf("expected NoteCard context menu to omit duplicate 'Delete' row; texts=%v", tt.Texts())
		}
	}
	// Each design.MenuItem contributes 2 strings (a11y Label + ui.Text child), plus 1 from Selection MiniBar = 3.
	if removeCount != 3 {
		t.Fatalf("expected single 'Remove from canvas' in context menu (2) + mini-bar button (1) = 3, got %d; texts=%v", removeCount, tt.Texts())
	}

	// 3. Switching away from a dirty whiteboard whose FlushSave fails scopes SaveError away from the newly opened board and reports error once.
	var errTitles []string
	cvSwitch := New(contracts.WhiteboardDeps{
		LoadWhiteboard: func(id string) (*model.Whiteboard, error) {
			return &model.Whiteboard{ID: id, Title: id, SceneJSON: []byte(`{"version":1}`)}, nil
		},
		SaveWhiteboard: func(id string, _ contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			return nil, errors.New("disk full")
		},
	})
	cvSwitch.onError = func(title, _ string) {
		errTitles = append(errTitles, title)
	}
	cvSwitch.ensureWhiteboardLoaded("wb-a")
	cvSwitch.mu.Lock()
	cvSwitch.dirty = true
	cvSwitch.mu.Unlock()

	cvSwitch.ensureWhiteboardLoaded("wb-b")
	if cvSwitch.SaveError() != "" {
		t.Fatalf("expected failed FlushSave on wb-a not to leak SaveError onto wb-b, got %q", cvSwitch.SaveError())
	}
	if len(errTitles) != 1 {
		t.Fatalf("expected exactly 1 error report for failed FlushSave on switch, got %d (%v)", len(errTitles), errTitles)
	}
}

func TestTrackDWhiteboardSimplificationAndPolish(t *testing.T) {
	// 1. Empty canvas shows calm click-through guidance that disappears on first element.
	notes := []noteops.NoteSummary{
		{ID: "n1", Title: "Alpha Note"},
		{ID: "n2", Title: "Beta Note"},
	}
	cv := New(contracts.WhiteboardDeps{
		ListNotes: func() []noteops.NoteSummary { return notes },
	})
	cv.LoadScene("wb-track-d", DefaultScene())

	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			cv.Render(c, contracts.WhiteboardProps{WhiteboardID: "wb-track-d"})
		})
	}, 620, 700, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Double-click to add text · Pick a tool below · Drop notes or images") {
		t.Fatalf("expected calm empty-state hint on blank canvas; texts=%v", tt.Texts())
	}

	// 2. Narrow canvas (620pt): zoom pill and bottom dock MUST NOT overlap!
	helpAcc, okHelp := tt.Access("Keyboard shortcuts")
	selAcc, okSel := tt.Access("Select")
	if !okHelp || !okSel {
		t.Fatalf("missing zoom help (%v) or dock Select (%v) at 620pt width", okHelp, okSel)
	}
	zoomRight := helpAcc.Bounds.X + helpAcc.Bounds.W
	if selAcc.Bounds.X < zoomRight {
		t.Fatalf("narrow canvas overlap at 620pt: zoomRight=%.1f > dockSelectLeft=%.1f", zoomRight, selAcc.Bounds.X)
	}

	// 3. NoteCardPickerModal: enabled "Attach" button attaches highlighted row with 0 checkboxes ticked.
	cv.OpenNotePicker()
	tt.Frame()
	if tt.HasText("Click a note or press Enter to attach immediately") {
		t.Fatal("expected redundant NoteCardPickerModal helper paragraph removed")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	var clickedConfirm bool
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton && node.Name == "Attach" {
			if node.Disabled {
				t.Fatalf("expected primary 'Attach' button to be enabled, got disabled: %+v", node)
			}
			tt.ClickAt(node.Bounds.X+node.Bounds.W*0.5, node.Bounds.Y+node.Bounds.H*0.5)
			clickedConfirm = true
			break
		}
	}
	if !clickedConfirm {
		t.Fatalf("could not locate primary 'Attach' button in access tree: %+v", tt.AccessAll())
	}
	tt.Frame()
	if cv.PickerOpen() || len(cv.Scene().Elements) != 1 || cv.Scene().Elements[0].NoteID != "n2" {
		t.Fatalf("expected primary 'Attach' to attach highlighted n2; open=%v elems=%+v", cv.PickerOpen(), cv.Scene().Elements)
	}
	if tt.HasText("Double-click to add text · Pick a tool below · Drop notes or images") {
		t.Fatal("expected empty-state hint to disappear once an element exists")
	}

	// 4. Text element mini-bar says "Text color" (not "Stroke: ..."), and Slate stroke is reachable.
	cv.LoadScene("wb-track-d-text", Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{
			{ID: "txt1", Type: ElementText, X: 160, Y: 180, Width: 140, Height: 36, StrokeColor: "ink", Opacity: 1, Text: "Hello"},
		},
	})
	cv.selected = map[string]bool{"txt1": true}
	tt.Frame()
	if err := tt.Click("Text color"); err != nil {
		t.Fatalf("expected 'Text color' trigger for selected text element: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Text color: Slate"); err != nil {
		t.Fatalf("expected reachable 'Text color: Slate' swatch in popover: %v", err)
	}
	if got := cv.Scene().Elements[0].StrokeColor; got != "#64748b" {
		t.Fatalf("expected Slate stroke #64748b, got %q", got)
	}
	// Esc closes mini-bar popover before clearing selection!
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.miniBarPopover != "" || len(cv.selected) != 1 {
		t.Fatalf("expected Esc to close mini-bar popover while preserving selection; pop=%q sel=%v", cv.miniBarPopover, cv.SelectedIDs())
	}

	// 5. Help dialog omits duplicate "Got it" button and standardizes "Fit to canvas".
	cv.SetHelpOpen(true)
	tt.Frame()
	if tt.HasText("Got it") {
		t.Fatal("expected duplicate 'Got it' button removed from help dialog")
	}
	if tt.HasText("Fit to content") || !tt.HasText("Fit to canvas") {
		t.Fatalf("expected standardized 'Fit to canvas' wording in help dialog; texts=%v", tt.Texts())
	}
	cv.SetHelpOpen(false)
	tt.Frame()

	// 6. Modal context menu supports ↓ / ↑ / Enter / Esc keyboard navigation.
	cv.openContextMenu(Point{X: 200, Y: 200}, "txt1")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyDown) // Copy
	tt.Frame()
	tt.Key(0, ui.KeyDown) // Duplicate
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if cv.ContextMenuOpen() {
		t.Fatal("expected Enter on highlighted context menu item to close menu")
	}
	if len(cv.Scene().Elements) != 2 {
		t.Fatalf("expected Enter on second item (Duplicate) to duplicate element, got %d", len(cv.Scene().Elements))
	}
	cv.openContextMenu(Point{X: 200, Y: 200}, "txt1")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if cv.ContextMenuOpen() {
		t.Fatal("expected Esc inside modal context menu to close it")
	}
}

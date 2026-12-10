package shell

import (
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/editor"
)

func TestIssue50NonClosingDrawersHistoryUndoAndDeduplicatedButtons(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()

	fx.app.OpenNote(fx.richNoteID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Open Version History -> strictly 1 "Back to current" and 1 "Restore this version" button (zero duplicates)!
	fx.app.OpenHistory(fx.richNoteID)
	tt.Frame()
	tt.Frame()
	if !fx.app.HistoryOpen() {
		t.Fatal("expected Version History drawer to open")
	}
	backCnt, restoreCnt := 0, 0
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Name == "Back to current" {
			backCnt++
		}
		if acc.Role == ui.RoleButton && acc.Name == "Restore this version" {
			restoreCnt++
		}
	}
	if backCnt != 1 || restoreCnt != 1 {
		t.Fatalf("expected strictly 1 'Back to current' and 1 'Restore this version' button, got back=%d restore=%d", backCnt, restoreCnt)
	}

	// 2. Clicking inside the previewed document does NOT close Version History drawer!
	tt.ClickAt(480, 260)
	tt.Frame()
	tt.Frame()
	if !fx.app.HistoryOpen() {
		t.Fatal("expected Version History drawer to stay open when clicking inside preview document")
	}

	// 3. Restoring a version gives a genuine 1-click ToastUndo that reverts back to the pre-restore note!
	titleBeforeRestore := fx.app.noteTitle
	if err := tt.Click("Restore this version"); err != nil {
		t.Fatalf("click Restore this version failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.HistoryOpen() {
		t.Fatal("expected Version History drawer to close after Restore")
	}
	if fx.app.noteTitle == titleBeforeRestore {
		t.Fatalf("expected title to change after restoring older revision; still %q", fx.app.noteTitle)
	}
	if !tt.HasText("Restored version") || !tt.HasText("Undo") {
		t.Fatalf("expected ToastUndo ('Restored version' + 'Undo') after history restore; texts=%v", tt.Texts())
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo toast button failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if fx.app.noteTitle != titleBeforeRestore {
		t.Fatalf("expected 1-click Undo to revert restored version back to %q, got %q", titleBeforeRestore, fx.app.noteTitle)
	}
}

func TestIssue50CommentsDrawerNonClosingUndoMultiLineEscAndHoverStability(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Seed a thread with a root message + reply so we can test reply delete Undo, thread delete Undo,
	// hover stability, edit preservation, multi-line composers, and reply Esc!
	th, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: fx.richNoteID,
		Body:   "Root review comment",
		Author: "Alice",
		Scope:  "page",
	})
	if err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}
	th, err = fx.ops.ReplyCommentThread(ctx, th.ID, "Bob", "Second reply message")
	if err != nil {
		t.Fatalf("ReplyCommentThread: %v", err)
	}
	replyID := th.Messages[1].ID

	fx.app.OpenNote(fx.richNoteID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// 1. Open Comments Drawer -> clicking document text keeps drawer open!
	fx.app.OpenCommentsDrawer()
	tt.Frame()
	tt.Frame()
	if !fx.app.CommentsDrawerOpen() {
		t.Fatal("expected Comments Drawer open")
	}
	tt.ClickAt(480, 220)
	tt.Frame()
	tt.Frame()
	if !fx.app.CommentsDrawerOpen() {
		t.Fatal("expected Comments Drawer to remain open when clicking inside document")
	}

	// 2. Auto-grow multi-line composers in Comments Drawer (quick-add & reply input)!
	addBefore, okAdd := tt.Access("Add a page comment…")
	replyBefore, okRep := tt.Access("Reply…")
	if !okAdd || !okRep {
		t.Fatalf("expected quick-add and reply inputs in Comments Drawer; okAdd=%v okRep=%v", okAdd, okRep)
	}
	fx.app.drawerNewCommentDraft = "Line 1\nLine 2\nLine 3"
	*fx.app.drawerReplyDrafts[th.ID] = "Reply line 1\nReply line 2\nReply line 3"
	tt.Frame()
	addAfter, _ := tt.Access("Add a page comment…")
	replyAfter, _ := tt.Access("Reply…")
	if addAfter.Bounds.H <= addBefore.Bounds.H+20 {
		t.Fatalf("expected drawer quick-add composer to auto-grow for 3 lines (before=%.1f after=%.1f)", addBefore.Bounds.H, addAfter.Bounds.H)
	}
	if replyAfter.Bounds.H <= replyBefore.Bounds.H+20 {
		t.Fatalf("expected drawer reply composer to auto-grow for 3 lines (before=%.1f after=%.1f)", replyBefore.Bounds.H, replyAfter.Bounds.H)
	}
	fx.app.drawerNewCommentDraft = ""
	*fx.app.drawerReplyDrafts[th.ID] = ""
	tt.Frame()

	// 3. Hovering a comment message row causes 0pt vertical row jitter!
	replyBoundsBefore, okRepMsg := tt.Access("Second reply message")
	if !okRepMsg {
		// Find text bounds via drawer-reply-row below it
		repInputBefore, _ := tt.Access("Reply…")
		tt.Move(repInputBefore.Bounds.X+20, repInputBefore.Bounds.Y-48)
		tt.Frame()
		repInputAfter, _ := tt.Access("Reply…")
		if repInputAfter.Bounds.Y != repInputBefore.Bounds.Y {
			t.Fatalf("expected 0pt vertical jitter when hovering comment message row (beforeY=%.1f afterY=%.1f)", repInputBefore.Bounds.Y, repInputAfter.Bounds.Y)
		}
	} else {
		tt.Move(replyBoundsBefore.Bounds.X+10, replyBoundsBefore.Bounds.Y-12)
		tt.Frame()
		replyBoundsAfter, _ := tt.Access("Second reply message")
		if replyBoundsAfter.Bounds.Y != replyBoundsBefore.Bounds.Y {
			t.Fatalf("expected 0pt vertical jitter on hover (beforeY=%.1f afterY=%.1f)", replyBoundsBefore.Bounds.Y, replyBoundsAfter.Bounds.Y)
		}
	}

	// 4. Modified comment edit is preserved on accidental outside click (not discarded)!
	fx.app.drawerEditMsgID = replyID
	fx.app.drawerEditMsgDraft = "Second reply message (unsaved draft)"
	tt.Frame()
	tt.ClickAt(480, 220)
	tt.Frame()
	if fx.app.drawerEditMsgID != replyID || fx.app.drawerEditMsgDraft != "Second reply message (unsaved draft)" {
		t.Fatalf("expected accidental outside click NOT to discard modified comment edit; id=%q draft=%q",
			fx.app.drawerEditMsgID, fx.app.drawerEditMsgDraft)
	}
	fx.app.drawerEditMsgID = ""
	fx.app.drawerEditMsgDraft = ""
	tt.Frame()

	// 5. Delete reply -> ToastUndo restores the reply!
	if err := fx.app.deleteCommentItem(replyID); err != nil {
		t.Fatalf("deleteCommentItem(reply): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Reply deleted") || !tt.HasText("Undo") {
		t.Fatalf("expected ToastUndo ('Reply deleted' + 'Undo'); texts=%v", tt.Texts())
	}
	if len(fx.app.ActiveNoteComments()[0].Messages) != 1 {
		t.Fatalf("expected 1 message remaining after deleting reply, got %d", len(fx.app.ActiveNoteComments()[0].Messages))
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo for deleted reply failed: %v", err)
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if len(fx.app.ActiveNoteComments()[0].Messages) != 2 {
		t.Fatalf("expected Undo to restore deleted reply (2 messages), got %d", len(fx.app.ActiveNoteComments()[0].Messages))
	}

	// 6. Delete whole thread -> ToastUndo restores thread & replies!
	if err := fx.app.deleteCommentItem(th.ID); err != nil {
		t.Fatalf("deleteCommentItem(thread): %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Comment deleted") || !tt.HasText("Undo") {
		t.Fatalf("expected ToastUndo ('Comment deleted' + 'Undo'); texts=%v", tt.Texts())
	}
	if len(fx.app.ActiveNoteComments()) != 0 {
		t.Fatalf("expected 0 active threads after delete, got %d", len(fx.app.ActiveNoteComments()))
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("click Undo for deleted thread failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	restored := fx.app.ActiveNoteComments()
	if len(restored) != 1 || restored[0].ID != th.ID || len(restored[0].Messages) != 2 {
		t.Fatalf("expected Undo to restore thread %q with 2 messages, got %+v (texts=%v)", th.ID, restored, tt.Texts())
	}

	// 7. Layered Esc in Comments Drawer reply input: first exits/blurs the composer, second closes the drawer.
	if err := tt.Click("Reply…"); err != nil {
		t.Fatalf("click Reply… in Comments Drawer failed: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !fx.app.CommentsDrawerOpen() {
		t.Fatal("expected first Esc in Comments Drawer reply input to exit composer without closing drawer")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if fx.app.CommentsDrawerOpen() {
		t.Fatal("expected second Esc in Comments Drawer to close drawer")
	}
}

func TestIssue50NoteViewDirectManipulationCallbacksAndRetinaCapture(t *testing.T) {
	fx := newShellFixture(t)
	defer fx.cleanup()
	ctx := context.Background()

	// Create a rich test note showcasing empty /image picker card, broken image error state,
	// attachment card, and prose for Find & Replace / Comments / Version History screenshots.
	docJSON, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":    "heading",
				"attrs":   map[string]any{"level": 2},
				"content": []any{map[string]any{"type": "text", "text": "Direct Manipulation Overview"}},
			},
			map[string]any{
				"type":    "paragraph",
				"content": []any{map[string]any{"type": "text", "text": "Searchable keyword alpha appears here and again as alpha below."}},
			},
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": ""},
			},
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": "sha_missing_visual_check"},
			},
			map[string]any{
				"type":  "moteAttachment",
				"attrs": map[string]any{"sha256": "sha_demo_att", "filename": "architecture-spec.pdf", "sizeBytes": 248320, "mimeType": "application/pdf"},
			},
		},
	})
	raw := json.RawMessage(docJSON)
	note, err := fx.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Issue 50 Verification Note",
		ContentJSON: raw,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	// Trigger a second revision so Version History has snapshots to preview!
	v2Title := "Issue 50 Verification Note (Updated)"
	if _, err := fx.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &v2Title}); err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}
	if _, err := fx.ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: note.ID,
		Body:   "Verify multi-line comment composer and zero hover jitter.",
		Author: "Reviewer",
		Scope:  "page",
	}); err != nil {
		t.Fatalf("CreateCommentThread: %v", err)
	}
	_ = fx.st.Refresh(ctx)

	var pickedCalled bool
	var openedAttSHA string
	fx.app.SetPickImageFunc(func(onPicked func(uploaded *contracts.UploadedBlob, err error)) {
		pickedCalled = true
	})
	fx.app.SetOpenAttachmentFunc(func(sha, filename, mimeType string, action editor.AttachmentAction) error {
		openedAttSHA = sha
		return nil
	})

	fx.app.OpenNote(note.ID)
	tt := ui.NewTesterWith(fx.app.MainView, 1280, 840, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	// Verify /image card and attachment Open button are wired in NoteView!
	if err := tt.Click("Choose image…"); err != nil {
		t.Fatalf("click Choose image… in NoteView failed: %v", err)
	}
	tt.Frame()
	if !pickedCalled {
		t.Fatal("expected NoteView SetOnPickImageFile callback invoked")
	}
	// Attachment actions reveal progressively on hover/selection (0pt jitter, IgnoreInput at rest).
	if err := tt.Click("architecture-spec.pdf"); err != nil {
		t.Fatalf("select attachment in NoteView failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Open"); err != nil {
		t.Fatalf("click attachment Open in NoteView failed: %v", err)
	}
	tt.Frame()
	if openedAttSHA != "sha_demo_att" {
		t.Fatalf("expected NoteView SetOnOpenAttachment invoked for sha_demo_att, got %q", openedAttSHA)
	}

	// Optional 2x Retina visual verification capture (Light + Dark) when MOTE_ISSUE50_VERIFY_DIR is set.
	outDir := strings.TrimSpace(os.Getenv("MOTE_ISSUE50_VERIFY_DIR"))
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	savePNG := func(name string) {
		tt.SetScale(2.0)
		tt.Frame()
		tt.Frame()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	for _, mode := range []struct {
		suffix string
		dark   bool
	}{
		{"light", false},
		{"dark", true},
	} {
		tt.SetDark(mode.dark)
		if mode.dark {
			fx.app.SetThemeMode(contracts.ThemeDark)
		} else {
			fx.app.SetThemeMode(contracts.ThemeLight)
		}

		// 1. /image interactive card + Broken image error state + Attachment card
		fx.app.CloseCommentsDrawer()
		fx.app.closeHistory()
		time.Sleep(30 * time.Millisecond) // allow async missing-blob probe to settle for screenshot
		savePNG("image_attach_" + mode.suffix + ".png")

		// 2. Find & Replace cleanly below Topbar
		fx.app.noteEditor.OpenFindReplace(true)
		tt.Frame()
		tt.Type("alpha")
		savePNG("find_" + mode.suffix + ".png")
		tt.Key(0, ui.KeyEscape)
		tt.Frame()

		// 3. Comments Drawer docked beside document with multi-line input
		fx.app.OpenCommentsDrawer()
		fx.app.drawerNewCommentDraft = "Line 1: Please check the border alignment.\nLine 2: Shift+Enter grows cleanly.\nLine 3: Zero clipping!"
		savePNG("comments_" + mode.suffix + ".png")
		fx.app.drawerNewCommentDraft = ""
		fx.app.CloseCommentsDrawer()

		// 4. Version History deduplicated header + preview banner
		fx.app.OpenHistory(note.ID)
		savePNG("history_" + mode.suffix + ".png")
		fx.app.closeHistory()
	}
}

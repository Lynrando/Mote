package noteops_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func setupCommentServiceTest(t *testing.T) (*noteops.Service, *events.Broker) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	broker := events.NewBroker()
	return noteops.NewService(store, broker), broker
}

func TestCommentsLifecycleAndSmartQuoteAnchoring(t *testing.T) {
	ctx := context.Background()
	ops, broker := setupCommentServiceTest(t)
	evCh, unsub := broker.Subscribe()
	defer unsub()

	drainEvents := func() []model.ChangeEvent {
		var out []model.ChangeEvent
		for {
			select {
			case ev := <-evCh:
				out = append(out, ev)
			default:
				return out
			}
		}
	}

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Design Architecture",
		Content: "We prefer **deep modules** with simple interfaces in Mote.",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	_ = drainEvents()

	// 1. Page-level comment resolved by exact title
	pageTh, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: "Design Architecture",
		Body:   "Overall structure looks solid!",
		Author: "Alice",
	})
	if err != nil {
		t.Fatalf("CreateCommentThread (page): %v", err)
	}
	if pageTh.Scope != model.CommentScopePage || pageTh.Resolved || len(pageTh.Messages) != 1 {
		t.Fatalf("unexpected page thread: %+v", pageTh)
	}
	if pageTh.Messages[0].Author != "Alice" || pageTh.Messages[0].Body != "Overall structure looks solid!" {
		t.Fatalf("unexpected page message: %+v", pageTh.Messages[0])
	}

	// 2. Smart inline quote anchoring across formatted text ("prefer deep modules with")
	inlineTh, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: note.ID[:8],
		Body:   "Love this Ousterhout reference.",
		Quote:  "prefer deep modules with",
	})
	if err != nil {
		t.Fatalf("CreateCommentThread (inline quote): %v", err)
	}
	if inlineTh.Scope != model.CommentScopeInline || inlineTh.QuoteText != "prefer deep modules with" {
		t.Fatalf("unexpected inline thread: %+v", inlineTh)
	}
	evs := drainEvents()
	sawNoteUpsert := false
	sawCommentUpsert := false
	for _, ev := range evs {
		if ev.Entity == "note" && ev.ID == note.ID && ev.Action == "upsert" {
			sawNoteUpsert = true
		}
		if ev.Entity == "comment" && ev.ID == note.ID && ev.Action == "upsert" {
			sawCommentUpsert = true
		}
	}
	if !sawNoteUpsert || !sawCommentUpsert {
		t.Fatalf("expected SSE note upsert + comment upsert on quote anchoring, got %+v", evs)
	}

	// Verify content_json contains the comment mark coexisting with bold!
	updatedNote, err := ops.GetNote(ctx, note.ID)
	if err != nil {
		t.Fatalf("GetNote: %v", err)
	}
	rawJSON := string(updatedNote.ContentJSON)
	if !strings.Contains(rawJSON, `"type":"comment"`) || !strings.Contains(rawJSON, inlineTh.ID) {
		t.Fatalf("expected anchored comment mark with threadId %s in content_json: %s", inlineTh.ID, rawJSON)
	}
	var doc struct {
		Content []struct {
			Content []struct {
				Text  string `json:"text"`
				Marks []struct {
					Type  string         `json:"type"`
					Attrs map[string]any `json:"attrs"`
				} `json:"marks"`
			} `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(updatedNote.ContentJSON, &doc); err != nil {
		t.Fatalf("unmarshal content_json: %v", err)
	}
	if len(doc.Content) == 0 {
		t.Fatalf("expected paragraph in doc")
	}
	var markedConcat string
	sawBoldAndComment := false
	for _, node := range doc.Content[0].Content {
		hasComment := false
		hasBold := false
		for _, m := range node.Marks {
			if m.Type == "comment" && m.Attrs["threadId"] == inlineTh.ID {
				hasComment = true
			}
			if m.Type == "bold" {
				hasBold = true
			}
		}
		if hasComment {
			markedConcat += node.Text
		}
		if hasComment && hasBold && node.Text == "deep modules" {
			sawBoldAndComment = true
		}
	}
	if markedConcat != "prefer deep modules with" {
		t.Fatalf("marked text = %q, want %q", markedConcat, "prefer deep modules with")
	}
	if !sawBoldAndComment {
		t.Fatalf("expected 'deep modules' span to preserve both bold and comment marks: %s", rawJSON)
	}

	// 3. Workspace snapshot open comment counts
	ws, err := ops.GetWorkspace(ctx)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if ws.CommentCounts[note.ID] != 2 {
		t.Fatalf("CommentCounts[%s] = %d, want 2", note.ID, ws.CommentCounts[note.ID])
	}

	// 4. Reply & Edit message (using unique ShortID prefix)
	replied, err := ops.ReplyCommentThread(ctx, inlineTh.ShortID, "Bob", "Agreed, let's keep it concise.")
	if err != nil {
		t.Fatalf("ReplyCommentThread: %v", err)
	}
	if len(replied.Messages) != 2 || replied.Messages[1].Author != "Bob" {
		t.Fatalf("unexpected replied thread: %+v", replied)
	}

	replyMsgShort := replied.Messages[1].ShortID
	edited, err := ops.EditCommentMessage(ctx, replyMsgShort, "Agreed — documented in GLOSSARY.")
	if err != nil {
		t.Fatalf("EditCommentMessage: %v", err)
	}
	if edited.Messages[1].Body != "Agreed — documented in GLOSSARY." {
		t.Fatalf("expected edited message body, got %+v", edited.Messages[1])
	}

	// 5. Resolve & Reopen + status filtering
	resolvedTh, err := ops.ResolveCommentThread(ctx, inlineTh.ShortID, true, "Alice")
	if err != nil {
		t.Fatalf("ResolveCommentThread(true): %v", err)
	}
	if !resolvedTh.Resolved || resolvedTh.ResolvedAt == nil || resolvedTh.ResolvedBy != "Alice" {
		t.Fatalf("expected resolved thread, got %+v", resolvedTh)
	}

	openList, _ := ops.ListComments(ctx, note.ID, "open")
	resolvedList, _ := ops.ListComments(ctx, note.ID, "resolved")
	allList, _ := ops.ListComments(ctx, note.ID, "all")
	if len(openList) != 1 || len(resolvedList) != 1 || len(allList) != 2 {
		t.Fatalf("status lists mismatch: open=%d resolved=%d all=%d", len(openList), len(resolvedList), len(allList))
	}

	reopenedTh, err := ops.ResolveCommentThread(ctx, inlineTh.ShortID, false, "")
	if err != nil {
		t.Fatalf("ResolveCommentThread(false): %v", err)
	}
	if reopenedTh.Resolved || reopenedTh.ResolvedAt != nil {
		t.Fatalf("expected reopened thread, got %+v", reopenedTh)
	}

	// 6. Delete reply vs delete whole thread
	delReplyRes, err := ops.DeleteComment(ctx, replyMsgShort)
	if err != nil {
		t.Fatalf("DeleteComment(reply): %v", err)
	}
	if delReplyRes.ThreadDeleted || delReplyRes.Thread == nil || len(delReplyRes.Thread.Messages) != 1 {
		t.Fatalf("expected only reply deleted, got %+v", delReplyRes)
	}

	// Deleting the root/only message deletes the whole thread
	rootMsgID := delReplyRes.Thread.Messages[0].ID
	delRootRes, err := ops.DeleteComment(ctx, rootMsgID[:20])
	if err != nil {
		t.Fatalf("DeleteComment(root msg): %v", err)
	}
	if !delRootRes.ThreadDeleted {
		t.Fatalf("expected ThreadDeleted=true when deleting root message, got %+v", delRootRes)
	}

	remaining, err := ops.ListComments(ctx, note.ID, "all")
	if err != nil {
		t.Fatalf("ListComments after delete: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != pageTh.ID {
		t.Fatalf("expected only pageTh remaining, got %+v", remaining)
	}
}

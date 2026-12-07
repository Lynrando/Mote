package noteops_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestNotionInlineAndBlockCommentReconciliation(t *testing.T) {
	ctx := context.Background()
	ops, broker := setupCommentServiceTest(t)
	now := time.UnixMilli(1_700_000_000_000)
	ops.SetNowFunc(func() time.Time {
		now = now.Add(time.Second)
		return now
	})
	ops.SetRevisionInterval(0)
	evCh, unsub := broker.Subscribe()
	defer unsub()

	drain := func() []model.ChangeEvent {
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
		Title:   "Notion Comment Lifecycle",
		Content: "Alpha target phrase here.\n\nSecond paragraph also says target phrase.",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	// Create 1 page comment, 1 inline comment (with 2 replies, 1 manually deleted earlier), 1 manually deleted inline comment.
	pageTh, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: note.ID,
		Scope:  model.CommentScopePage,
		Body:   "Page-level feedback survives body edits.",
	})
	if err != nil {
		t.Fatalf("create page comment: %v", err)
	}
	inlineTh, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: note.ID,
		Scope:  model.CommentScopeInline,
		Quote:  "target phrase",
		Author: "Alice",
		Body:   "Clarify this phrase.",
	})
	if err != nil {
		t.Fatalf("create inline comment: %v", err)
	}
	withReply1, err := ops.ReplyCommentThread(ctx, inlineTh.ID, "Bob", "Keep this reply.")
	if err != nil {
		t.Fatalf("reply 1: %v", err)
	}
	withReply2, err := ops.ReplyCommentThread(ctx, inlineTh.ID, "Cara", "Manually deleted reply.")
	if err != nil {
		t.Fatalf("reply 2: %v", err)
	}
	deletedReplyID := withReply2.Messages[2].ID
	if _, err := ops.DeleteComment(ctx, deletedReplyID); err != nil {
		t.Fatalf("delete reply 2: %v", err)
	}
	_ = withReply1

	manualDelTh, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID: note.ID,
		Scope:  model.CommentScopeInline,
		Quote:  "Alpha",
		Author: "Dan",
		Body:   "Explicitly deleted thread must never resurrect.",
	})
	if err != nil {
		t.Fatalf("create manualDelTh: %v", err)
	}
	if _, err := ops.DeleteComment(ctx, manualDelTh.ID); err != nil {
		t.Fatalf("manually delete manualDelTh: %v", err)
	}

	loaded, err := ops.GetNote(ctx, note.ID)
	if err != nil {
		t.Fatalf("GetNote: %v", err)
	}
	anchoredJSON := append(json.RawMessage(nil), loaded.ContentJSON...)

	// 1. Editing text INSIDE the highlighted span keeps the comment active AND syncs quote_text.
	editedJSON := json.RawMessage(strings.Replace(string(anchoredJSON), `"target phrase"`, `"refined phrase"`, 1))
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{ContentJSON: &editedJSON}); err != nil {
		t.Fatalf("UpdateNote edit inside span: %v", err)
	}
	gotInline, err := ops.GetCommentThread(ctx, inlineTh.ID)
	if err != nil || gotInline.DeletedAt != nil || gotInline.QuoteText != "refined phrase" {
		t.Fatalf("expected live quote synced to 'refined phrase', got %+v err=%v", gotInline, err)
	}

	// 2. Deleting the ENTIRE highlighted span soft-deletes the inline comment (page comment stays!).
	_ = drain()
	clearedJSON := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Only remaining sentence."}]}]}`)
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{ContentJSON: &clearedJSON}); err != nil {
		t.Fatalf("UpdateNote delete span: %v", err)
	}
	activeThreads, err := ops.ListComments(ctx, note.ID, "all")
	if err != nil {
		t.Fatalf("ListComments after delete: %v", err)
	}
	if len(activeThreads) != 1 || activeThreads[0].ID != pageTh.ID {
		t.Fatalf("expected only page comment remaining after deleting quoted span, got %+v", activeThreads)
	}
	ws, err := ops.GetWorkspace(ctx)
	if err != nil || ws.CommentCounts[note.ID] != 1 {
		t.Fatalf("expected CommentCounts=1 (page comment only), got %d err=%v", ws.CommentCounts[note.ID], err)
	}
	sawCommentDel := false
	for _, ev := range drain() {
		if ev.Entity == "comment" && ev.ID == note.ID && ev.Action == "delete" {
			sawCommentDel = true
		}
	}
	if !sawCommentDel {
		t.Fatalf("expected SSE comment delete event when quoted span was deleted")
	}

	// 3. Undo (restoring anchoredJSON) revives inlineTh with Alice + Bob ONLY (Cara's earlier deleted reply stays deleted,
	//    and Dan's manually deleted thread NEVER resurrects!).
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{ContentJSON: &anchoredJSON}); err != nil {
		t.Fatalf("UpdateNote undo restore: %v", err)
	}
	revivedList, err := ops.ListComments(ctx, note.ID, "all")
	if err != nil {
		t.Fatalf("ListComments after undo: %v", err)
	}
	if len(revivedList) != 2 {
		t.Fatalf("expected [pageTh, inlineTh] (NOT manualDelTh), got %d: %+v", len(revivedList), revivedList)
	}
	revivedInline, err := ops.GetCommentThread(ctx, inlineTh.ID)
	if err != nil || revivedInline.DeletedAt != nil || revivedInline.ResolvedBy != "" {
		t.Fatalf("revived inline thread invalid: %+v err=%v", revivedInline, err)
	}
	if len(revivedInline.Messages) != 2 || revivedInline.Messages[0].Body != "Clarify this phrase." || revivedInline.Messages[1].Body != "Keep this reply." {
		t.Fatalf("expected 2 active messages (manually deleted reply must stay deleted), got %+v", revivedInline.Messages)
	}
	if revivedInline.QuoteText != "target phrase" {
		t.Fatalf("expected quote_text restored to 'target phrase', got %q", revivedInline.QuoteText)
	}
	if _, err := ops.GetCommentThread(ctx, manualDelTh.ID); err == nil {
		t.Fatalf("manually deleted thread %s must NOT be resurrected on Undo!", manualDelTh.ID)
	}

	// 4. `mote block rm` deleting block 0 deletes inlineTh even though block 1 ALSO contains "target phrase" (zero teleport!).
	// Persist stable attrs.id on block 0 (just as the editor's submitCommentComposer does for block comments).
	curNote, err := ops.GetNote(ctx, note.ID)
	if err != nil {
		t.Fatalf("GetNote before block comment: %v", err)
	}
	var docMap map[string]any
	if err := json.Unmarshal(curNote.ContentJSON, &docMap); err != nil {
		t.Fatalf("unmarshal curNote.ContentJSON: %v", err)
	}
	blocks, ok := docMap["content"].([]any)
	if !ok || len(blocks) < 2 {
		t.Fatalf("expected >=2 top-level blocks, got %v", docMap["content"])
	}
	p0, ok := blocks[0].(map[string]any)
	if !ok {
		t.Fatalf("expected paragraph 0 object, got %T", blocks[0])
	}
	p0["attrs"] = map[string]any{"id": "blk_p0"}
	withStableIDBytes, err := json.Marshal(docMap)
	if err != nil {
		t.Fatalf("marshal withStableID: %v", err)
	}
	withStableID := json.RawMessage(withStableIDBytes)
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{ContentJSON: &withStableID}); err != nil {
		t.Fatalf("UpdateNote persist blk_p0: %v", err)
	}
	blk0ID := "blk_p0"
	// Also attach a block-level comment on block 0.
	blockTh, err := ops.CreateCommentThread(ctx, noteops.CreateCommentInput{
		NoteID:  note.ID,
		Scope:   model.CommentScopeBlock,
		BlockID: blk0ID,
		Body:    "Block-level note on paragraph 0.",
	})
	if err != nil {
		t.Fatalf("create block comment: %v", err)
	}
	if _, err := ops.DeleteNoteBlock(ctx, note.ID, blk0ID); err != nil {
		t.Fatalf("DeleteNoteBlock: %v", err)
	}
	afterBlkRm, err := ops.ListComments(ctx, note.ID, "all")
	if err != nil {
		t.Fatalf("ListComments after block rm: %v", err)
	}
	if len(afterBlkRm) != 1 || afterBlkRm[0].ID != pageTh.ID {
		t.Fatalf("deleting block 0 must remove both its inline & block comments without teleporting to block 1; got %+v", afterBlkRm)
	}
	_ = blockTh

	// 5. Restoring an earlier Version History revision brings back both inlineTh and blockTh seamlessly!
	revs, err := ops.ListNoteRevisions(ctx, note.ID)
	if err != nil || len(revs) == 0 {
		t.Fatalf("ListNoteRevisions: len=%d err=%v", len(revs), err)
	}
	var revWithBlock0 string
	for _, r := range revs {
		det, gErr := ops.GetNoteRevision(ctx, note.ID, r.ID)
		if gErr == nil && strings.Contains(string(det.ContentJSON), inlineTh.ID) && strings.Contains(string(det.ContentJSON), blk0ID) {
			revWithBlock0 = r.ID
			break
		}
	}
	if revWithBlock0 == "" {
		t.Fatalf("expected revision containing block 0 and inlineTh mark")
	}
	if _, err := ops.RestoreNoteRevision(ctx, note.ID, revWithBlock0); err != nil {
		t.Fatalf("RestoreNoteRevision: %v", err)
	}
	afterRevRestore, err := ops.ListComments(ctx, note.ID, "all")
	if err != nil || len(afterRevRestore) != 3 {
		t.Fatalf("expected [page, inline, block] after revision restore, got %d (%+v) err=%v", len(afterRevRestore), afterRevRestore, err)
	}

	// 5b. Block-scoped `mote block update` keeps inline comment if quote remains inside blk_p0,
	//     and auto-deletes it if removed from blk_p0 WITHOUT teleporting to paragraph 1.
	blkKeep := "Updated block zero keeping target phrase."
	if _, err := ops.UpdateNoteBlock(ctx, note.ID, blk0ID, noteops.UpdateBlockInput{Content: &blkKeep}); err != nil {
		t.Fatalf("UpdateNoteBlock keep: %v", err)
	}
	if th, err := ops.GetCommentThread(ctx, inlineTh.ID); err != nil || th.DeletedAt != nil {
		t.Fatalf("expected inline comment preserved when quote stays in blk_p0, got %+v err=%v", th, err)
	}
	blkDrop := "Rewritten block zero without the old words."
	if _, err := ops.UpdateNoteBlock(ctx, note.ID, blk0ID, noteops.UpdateBlockInput{Content: &blkDrop}); err != nil {
		t.Fatalf("UpdateNoteBlock drop: %v", err)
	}
	if _, err := ops.GetCommentThread(ctx, inlineTh.ID); err == nil {
		t.Fatalf("expected inline comment auto-deleted when removed from blk_p0 (must not teleport to block 1)")
	}
	if _, err := ops.RestoreNoteRevision(ctx, note.ID, revWithBlock0); err != nil {
		t.Fatalf("RestoreNoteRevision before markdown update: %v", err)
	}

	// 6. Full Markdown `mote update` keeps inline comment if quoted text survives, deletes it if removed.
	mdKeep := "Updated lead with target phrase preserved.\n\nFooter."
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Content: &mdKeep}); err != nil {
		t.Fatalf("UpdateNote markdown keep: %v", err)
	}
	if th, err := ops.GetCommentThread(ctx, inlineTh.ID); err != nil || th.DeletedAt != nil {
		t.Fatalf("expected inline comment preserved when quote survives Markdown update, got %+v err=%v", th, err)
	}
	mdDrop := "Completely rewritten text without the old words."
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Content: &mdDrop}); err != nil {
		t.Fatalf("UpdateNote markdown drop: %v", err)
	}
	if _, err := ops.GetCommentThread(ctx, inlineTh.ID); err == nil {
		t.Fatalf("expected inline comment auto-deleted when quoted text is removed by Markdown update")
	}
}

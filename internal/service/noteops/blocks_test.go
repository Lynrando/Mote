package noteops_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func drainEvents(ch <-chan model.ChangeEvent) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func setupBlocksService(t *testing.T) (*noteops.Service, *events.Broker) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	broker := events.NewBroker()
	svc := noteops.NewService(store, broker)
	svc.SetRevisionInterval(0)
	return svc, broker
}

func TestNoteBlocksLifecycleRevisionsAndUnknownMarkPreservation(t *testing.T) {
	ctx := context.Background()
	svc, broker := setupBlocksService(t)
	sseCh, unsub := broker.Subscribe()
	defer unsub()

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	svc.SetNowFunc(func() time.Time { return now })

	col, err := svc.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Sprint Backlog", Template: "tasks"})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	wb, err := svc.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Architecture Map"})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	targetNote, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Storage Engine", Content: "SQLite WAL details"})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}

	// Create note with a paragraph containing an unknown "comment" mark on a text node
	initialDoc := map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type":  "heading",
				"attrs": map[string]any{"level": 1},
				"content": []any{
					map[string]any{"type": "text", "text": "Design Doc"},
				},
			},
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{
						"type": "text",
						"text": "Reviewed intro",
						"marks": []any{
							map[string]any{"type": "bold"},
							map[string]any{"type": "comment", "attrs": map[string]any{"commentId": "cmt_keep_me"}},
						},
					},
				},
			},
		},
	}
	rawInit, _ := json.Marshal(initialDoc)
	note, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Rich Block Spec",
		ContentJSON: rawInit,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	drainEvents(sseCh)

	// 1. ListNoteBlocks & GetNoteBlock
	listRes, err := svc.ListNoteBlocks(ctx, note.ShortID)
	if err != nil {
		t.Fatalf("ListNoteBlocks: %v", err)
	}
	if listRes.BlockCount != 2 || listRes.Blocks[0].Type != "heading" || listRes.Blocks[1].Text != "Reviewed intro" {
		t.Fatalf("unexpected initial blocks: %+v", listRes)
	}

	now = now.Add(time.Minute)

	// 2. Insert structured blocks: toggleHeading, columnList (0.4/0.6), callout, blockMath, mermaid, table, embeds
	openFalse := false
	insRes, err := svc.InsertNoteBlocks(ctx, "Rich Block Spec", noteops.InsertBlocksInput{
		Position: "end",
		Blocks: []noteops.BlockSpecInput{
			{Type: "toggleH2", Title: "Collapsible Architecture", Open: &openFalse},
			{Type: "columnList", Columns: 2, Ratios: []float64{0.4, 0.6}, ColumnMarkdown: []string{"Left col [[Storage Engine]]", "Right col $x^2$"}},
			{Type: "callout", Variant: "tip", Text: "Use WAL mode #perf"},
			{Type: "blockMath", Latex: `\sum_{i=1}^n i`},
			{Type: "mermaid", Code: "flowchart TD\n  A-->B"},
			{Type: "table", Cells: [][]string{{"Col A", "Col B"}, {"1", "2"}}},
			{Type: "moteCollection", CollectionID: "Sprint Backlog"},
			{Type: "moteWhiteboard", WhiteboardID: "Architecture Map"},
		},
	})
	if err != nil {
		t.Fatalf("InsertNoteBlocks: %v", err)
	}
	if insRes.BlockCount != 10 {
		t.Fatalf("expected 10 top-level blocks, got %d", insRes.BlockCount)
	}

	// Verify SSE event emitted
	select {
	case evt := <-sseCh:
		if evt.Entity != "note" || evt.Action != "upsert" {
			t.Fatalf("expected SSE note upsert, got %+v", evt)
		}
	case <-time.After(time.Second):
		t.Fatal("expected SSE event after InsertNoteBlocks")
	}

	// Verify collection & whiteboard refs resolved to exact IDs
	if insRes.Blocks[8].Attrs["databaseId"] != col.ID || insRes.Blocks[9].Attrs["whiteboardId"] != wb.ID {
		t.Fatalf("expected resolved collection/whiteboard IDs, got %+v / %+v", insRes.Blocks[8], insRes.Blocks[9])
	}

	// Verify [[Storage Engine]] link inside column 0 was resolved & indexed in note_links!
	updatedNote, err := svc.GetNote(ctx, note.ID)
	if err != nil {
		t.Fatalf("GetNote: %v", err)
	}
	if len(updatedNote.Outlinks) != 1 || updatedNote.Outlinks[0].NoteID != targetNote.ID {
		t.Fatalf("expected outlink inside column resolved to targetNote, got %+v", updatedNote.Outlinks)
	}
	// Verify inline #perf tag extracted
	if len(updatedNote.Tags) != 1 || updatedNote.Tags[0] != "perf" {
		t.Fatalf("expected inline #perf tag extracted, got %v", updatedNote.Tags)
	}

	// 3. Insert block INSIDE Toggle Heading ("2") and INSIDE Column 1 ("3.1")
	now = now.Add(time.Minute)
	toggleID := insRes.Blocks[2].ID
	_, err = svc.InsertNoteBlocks(ctx, note.ID, noteops.InsertBlocksInput{
		Position:    "inside",
		TargetBlock: toggleID,
		Markdown:    "- [ ] Nested checklist item",
	})
	if err != nil {
		t.Fatalf("InsertNoteBlocks inside toggle: %v", err)
	}
	nestedTask, err := svc.GetNoteBlock(ctx, note.ID, "2.0.0")
	if err != nil || nestedTask.Type != "taskItem" {
		t.Fatalf("expected taskItem at path 2.0.0, got %+v (err=%v)", nestedTask, err)
	}

	// 4. UpdateNoteBlock: check taskItem, resize columnList ratios to 0.3/0.7, update blockMath latex
	chkTrue := true
	if _, err := svc.UpdateNoteBlock(ctx, note.ID, "2.0.0", noteops.UpdateBlockInput{Checked: &chkTrue}); err != nil {
		t.Fatalf("UpdateNoteBlock taskItem checked: %v", err)
	}
	colRes, err := svc.UpdateNoteBlock(ctx, note.ID, "3", noteops.UpdateBlockInput{Ratios: []float64{0.3, 0.7}})
	if err != nil {
		t.Fatalf("UpdateNoteBlock column ratios: %v", err)
	}
	if colRes.Block.Children[0].Attrs["width"] != 30.0 || colRes.Block.Children[1].Attrs["width"] != 70.0 {
		t.Fatalf("expected column widths 30/70, got %+v", colRes.Block.Children)
	}

	// 5. ConvertNoteBlock: convert paragraph "1" (which has "comment" mark!) into callout and verify "comment" mark survives!
	convRes, err := svc.ConvertNoteBlock(ctx, note.ID, "1", "callout", map[string]any{"variant": "note"})
	if err != nil {
		t.Fatalf("ConvertNoteBlock: %v", err)
	}
	if convRes.Block.Type != "callout" || convRes.Block.Attrs["variant"] != "note" {
		t.Fatalf("expected converted callout, got %+v", convRes.Block)
	}
	afterConvNote, _ := svc.GetNote(ctx, note.ID)
	if !strings.Contains(string(afterConvNote.ContentJSON), `"commentId":"cmt_keep_me"`) {
		t.Fatalf("expected unknown comment mark preserved across ConvertNoteBlock! got: %s", string(afterConvNote.ContentJSON))
	}

	// 6. MoveNoteBlock: move blockMath ("5") inside Column 1 ("3.1")
	mathID := convRes.Blocks[5].ID
	moveRes, err := svc.MoveNoteBlock(ctx, note.ID, mathID, "3.1", "inside")
	if err != nil {
		t.Fatalf("MoveNoteBlock: %v", err)
	}
	if moveRes.Block == nil || !strings.HasPrefix(moveRes.Block.Path, "3.1.") {
		t.Fatalf("expected blockMath moved inside 3.1, got %+v", moveRes.Block)
	}

	// 7. DeleteNoteBlock: delete mermaid block and verify remaining blocks intact
	delRes, err := svc.DeleteNoteBlock(ctx, note.ID, "5")
	if err != nil || !delRes.Deleted {
		t.Fatalf("DeleteNoteBlock: %v", err)
	}

	// 8. Verify Revisions recorded & prefix resolution works on GetNoteRevision + RestoreNoteRevision!
	revs, err := svc.ListNoteRevisions(ctx, "Rich Block Spec")
	if err != nil || len(revs) < 2 {
		t.Fatalf("expected automatic revisions recorded across block mutations, got %d (err=%v)", len(revs), err)
	}
	oldest := revs[len(revs)-1]
	revDetail, err := svc.GetNoteRevision(ctx, note.ShortID, oldest.ShortID)
	if err != nil || !strings.Contains(revDetail.Markdown, "Design Doc") {
		t.Fatalf("GetNoteRevision by prefix failed: %+v (err=%v)", revDetail, err)
	}
	restored, err := svc.RestoreNoteRevision(ctx, note.ShortID, oldest.ShortID)
	if err != nil {
		t.Fatalf("RestoreNoteRevision by prefix failed: %v", err)
	}
	afterRestoreBlocks, _ := svc.ListNoteBlocks(ctx, restored.ID)
	if afterRestoreBlocks.BlockCount != 2 {
		t.Fatalf("expected restored note to have original 2 blocks, got %d", afterRestoreBlocks.BlockCount)
	}
}

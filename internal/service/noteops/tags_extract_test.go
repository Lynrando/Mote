package noteops_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestBodyHashtagsAreNotAutoExtractedAndZeroCountTagsFiltered(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()
	var store db.Store = st
	svc := noteops.NewService(store, nil)

	body := `# Architecture Brief

Normal prose with #work, #2026, #中文标签, PR #143, Issue #440.

<!-- mote:html -->
<style>body{background:#ffffff;color:#18202c}a{color:#2563eb}</style>
<svg viewBox="0 0 10 10"><path marker-end="url(#arr)"/><path marker-end="url(#arr-accent)"/><path marker-end="url(#arr2)"/></svg>
<p>#should-not-become-tag</p>
<!-- /mote:html -->
`
	// 1. CreateNote only attaches explicit Tags (never extracts #tokens from Content).
	note, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Architecture Brief",
		Content: body,
		Tags:    []string{"report", "2026"},
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if !slices.Equal(note.Tags, []string{"report", "2026"}) {
		t.Fatalf("expected only explicit tags [report 2026], got %v", note.Tags)
	}

	// 2. UpdateNote content replacement never extracts #tokens.
	updatedBody := "Revised note with #alpha #beta and #999."
	if _, err := svc.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Content: &updatedBody}); err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}

	// 3. AppendNote never extracts #tokens.
	if _, err := svc.AppendNote(ctx, note.ID, "Appended line with #gamma #delta"); err != nil {
		t.Fatalf("AppendNote: %v", err)
	}

	// 4. InsertNoteBlocks & UpdateNoteBlock never extract #tokens.
	ins, err := svc.InsertNoteBlocks(ctx, note.ID, noteops.InsertBlocksInput{
		Position: "end",
		Markdown: "Inserted paragraph with #epsilon",
		Blocks: []noteops.BlockSpecInput{
			{Type: "paragraph", Text: "Typed block with #zeta"},
			{Type: "html", HTML: `<div style="color:#2563eb">#html-skip</div>`},
			{Type: "code", Language: "css", Code: "body{color:#ffffff}"},
		},
	})
	if err != nil {
		t.Fatalf("InsertNoteBlocks: %v", err)
	}
	if len(ins.Inserted) == 0 {
		t.Fatalf("expected inserted blocks")
	}
	pUpdate := "Updated block with #eta #theta"
	if _, err := svc.UpdateNoteBlock(ctx, note.ID, ins.Inserted[0].ID, noteops.UpdateBlockInput{Content: &pUpdate}); err != nil {
		t.Fatalf("UpdateNoteBlock: %v", err)
	}

	reloaded, err := svc.GetNote(ctx, note.ID)
	if err != nil {
		t.Fatalf("GetNote: %v", err)
	}
	if !slices.Equal(reloaded.Tags, []string{"report", "2026"}) {
		t.Fatalf("expected body mutations not to auto-extract any tags, got %v", reloaded.Tags)
	}

	// 5. Removing all references hides 0-count tags while preserving color metadata on re-attach.
	origTags, err := svc.ListTags(ctx)
	if err != nil || len(origTags) != 2 {
		t.Fatalf("expected 2 tags, got %+v err=%v", origTags, err)
	}
	var reportColor string
	for _, tg := range origTags {
		if tg.Label == "report" {
			reportColor = tg.Color
		}
	}

	if _, err := svc.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{RemoveTags: []string{"report", "2026"}}); err != nil {
		t.Fatalf("UpdateNote RemoveTags: %v", err)
	}
	afterRmAll, err := svc.ListTags(ctx)
	if err != nil || len(afterRmAll) != 0 {
		t.Fatalf("expected 0-count tags omitted from ListTags, got %+v err=%v", afterRmAll, err)
	}
	afterRmVis, err := svc.ListTagsWithVisibility(ctx, noteops.VisibilityExcludeHidden)
	if err != nil || len(afterRmVis) != 0 {
		t.Fatalf("expected 0-count tags omitted from ListTagsWithVisibility, got %+v err=%v", afterRmVis, err)
	}

	if _, err := svc.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{AddTags: []string{"report"}}); err != nil {
		t.Fatalf("UpdateNote AddTags: %v", err)
	}
	readded, err := svc.ListTags(ctx)
	if err != nil || len(readded) != 1 || readded[0].Color != reportColor {
		t.Fatalf("expected re-attached tag to preserve color %q, got %+v err=%v", reportColor, readded, err)
	}
}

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

func TestDeleteRestoreAndRenameTag(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()
	var store db.Store = st
	svc := noteops.NewService(store, nil)

	n1, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Note One",
		Tags:  []string{"alpha", "beta"},
	})
	if err != nil {
		t.Fatalf("create n1: %v", err)
	}
	n2, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Note Two",
		Tags:  []string{"alpha", "gamma"},
	})
	if err != nil {
		t.Fatalf("create n2: %v", err)
	}

	// 1. DeleteTag removes "alpha" from SysPropTagsID and all notes carrying it.
	delRes, err := svc.DeleteTag(ctx, "alpha")
	if err != nil {
		t.Fatalf("DeleteTag(alpha): %v", err)
	}
	if delRes.Label != "alpha" || len(delRes.AffectedNoteIDs) != 2 {
		t.Fatalf("unexpected DeleteTagResult: %+v", delRes)
	}

	tags, err := svc.ListTags(ctx)
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	for _, ti := range tags {
		if ti.Label == "alpha" {
			t.Fatalf("expected alpha removed from ListTags, still present: %+v", tags)
		}
	}
	got1, _ := svc.GetNote(ctx, n1.ID)
	got2, _ := svc.GetNote(ctx, n2.ID)
	if slices.Contains(got1.Tags, "alpha") || slices.Contains(got2.Tags, "alpha") {
		t.Fatalf("expected alpha removed from notes: n1=%v n2=%v", got1.Tags, got2.Tags)
	}

	// 2. RestoreTag brings "alpha" back with its color and re-attaches it to both notes.
	if err := svc.RestoreTag(ctx, delRes.Label, delRes.Color, delRes.AffectedNoteIDs); err != nil {
		t.Fatalf("RestoreTag: %v", err)
	}
	got1, _ = svc.GetNote(ctx, n1.ID)
	got2, _ = svc.GetNote(ctx, n2.ID)
	if !slices.Contains(got1.Tags, "alpha") || !slices.Contains(got2.Tags, "alpha") {
		t.Fatalf("expected alpha restored to both notes: n1=%v n2=%v", got1.Tags, got2.Tags)
	}

	// 3. RenameTag renames "alpha" -> "omega" across both notes.
	renRes, err := svc.RenameTag(ctx, "alpha", "omega")
	if err != nil {
		t.Fatalf("RenameTag: %v", err)
	}
	if renRes.NewLabel != "omega" || len(renRes.AffectedNoteIDs) != 2 {
		t.Fatalf("unexpected RenameTagResult: %+v", renRes)
	}
	got1, _ = svc.GetNote(ctx, n1.ID)
	got2, _ = svc.GetNote(ctx, n2.ID)
	if slices.Contains(got1.Tags, "alpha") || !slices.Contains(got1.Tags, "omega") {
		t.Fatalf("expected n1 alpha->omega, got %v", got1.Tags)
	}
	if slices.Contains(got2.Tags, "alpha") || !slices.Contains(got2.Tags, "omega") {
		t.Fatalf("expected n2 alpha->omega, got %v", got2.Tags)
	}

	// 4. Case-only rename "omega" -> "Omega" updates label cleanly.
	if _, err := svc.RenameTag(ctx, "omega", "Omega"); err != nil {
		t.Fatalf("case-only RenameTag: %v", err)
	}
	got1, _ = svc.GetNote(ctx, n1.ID)
	if !slices.Contains(got1.Tags, "Omega") {
		t.Fatalf("expected Omega after case-only rename, got %v", got1.Tags)
	}
}

package noteops_test

import (
	"context"
	"testing"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestHiddenInheritanceTrashPrecedenceAndFiltering(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupNoteOps(t)

	// Build hierarchy: Private (root) -> Diary (child) -> notes, whiteboard, collection + record.
	privFolder, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Private"})
	if err != nil {
		t.Fatalf("CreateFolder Private: %v", err)
	}
	diaryFolder, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Diary", ParentID: &privFolder.ID})
	if err != nil {
		t.Fatalf("CreateFolder Diary: %v", err)
	}
	pubFolder, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Work"})
	if err != nil {
		t.Fatalf("CreateFolder Work: %v", err)
	}

	pubNote, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Public Roadmap",
		Content:  "Quarterly milestones #shared #work",
		FolderID: &pubFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote pubNote: %v", err)
	}
	childNote, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Secret Journal",
		Content:  "Quarterly reflections referencing [[Public Roadmap]] #shared #secret-only",
		FolderID: &diaryFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote childNote: %v", err)
	}
	indivNote, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Individually Hidden",
		Content:  "Quarterly personal note",
		FolderID: &diaryFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote indivNote: %v", err)
	}
	if _, err := svc.SetNoteHidden(ctx, indivNote.ID, true); err != nil {
		t.Fatalf("SetNoteHidden indivNote: %v", err)
	}

	childBoard, err := svc.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:    "Secret Board",
		FolderID: &diaryFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateWhiteboard: %v", err)
	}
	childCol, err := svc.CreateCollection(ctx, noteops.CreateCollectionInput{
		Name:     "Private Finances",
		FolderID: &diaryFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	colRec, err := svc.CreateCollectionRecord(ctx, childCol.ID, noteops.CreateCollectionRecordInput{
		Title: "Quarterly Tax",
	})
	if err != nil {
		t.Fatalf("CreateCollectionRecord: %v", err)
	}

	// Hide root folder "Private": only privFolder gets hidden_at; descendants inherit effective_hidden.
	privHidden, err := svc.SetFolderHidden(ctx, privFolder.ID, true)
	if err != nil {
		t.Fatalf("SetFolderHidden: %v", err)
	}
	if !privHidden.Hidden || !privHidden.EffectiveHidden || privHidden.HiddenAt == nil {
		t.Fatalf("expected privFolder hidden, got %+v", privHidden)
	}

	diaryInfo, err := svc.GetFolder(ctx, diaryFolder.ID)
	if err != nil {
		t.Fatalf("GetFolder diary: %v", err)
	}
	if diaryInfo.Hidden || diaryInfo.HiddenAt != nil || !diaryInfo.EffectiveHidden {
		t.Fatalf("expected diaryFolder inherited effective_hidden without own hidden_at, got %+v", diaryInfo)
	}

	childGot, err := svc.GetNote(ctx, childNote.ID)
	if err != nil {
		t.Fatalf("GetNote child: %v", err)
	}
	if childGot.Hidden || !childGot.EffectiveHidden {
		t.Fatalf("expected childNote effective_hidden=true hidden=false, got %+v", childGot.NoteSummary)
	}

	boardGot, err := svc.GetWhiteboard(ctx, childBoard.ID)
	if err != nil {
		t.Fatalf("GetWhiteboard: %v", err)
	}
	if boardGot.Hidden || !boardGot.EffectiveHidden {
		t.Fatalf("expected childBoard effective_hidden=true hidden=false, got %+v", boardGot)
	}

	colGot, err := svc.GetCollection(ctx, childCol.ID)
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if colGot.Hidden || !colGot.EffectiveHidden {
		t.Fatalf("expected childCol effective_hidden=true hidden=false, got %+v", colGot)
	}

	recGot, err := svc.GetNote(ctx, colRec.ID)
	if err != nil {
		t.Fatalf("GetNote colRec: %v", err)
	}
	if recGot.Hidden || !recGot.EffectiveHidden {
		t.Fatalf("expected colRec effective_hidden=true via collection/folder, got %+v", recGot.NoteSummary)
	}

	// Visibility filters across notes, search, folders, whiteboards, collections, tags, backlinks.
	visAll, err := svc.ListNotes(ctx, noteops.ListNotesInput{Visibility: noteops.VisibilityAll})
	if err != nil || visAll.Total != 4 {
		t.Fatalf("expected 4 notes for VisibilityAll, got %+v err=%v", visAll, err)
	}
	visExclude, err := svc.ListNotes(ctx, noteops.ListNotesInput{Visibility: noteops.VisibilityExcludeHidden})
	if err != nil || visExclude.Total != 1 || visExclude.Notes[0].ID != pubNote.ID {
		t.Fatalf("expected only pubNote for VisibilityExcludeHidden, got %+v err=%v", visExclude, err)
	}
	visOnly, err := svc.ListNotes(ctx, noteops.ListNotesInput{Visibility: noteops.VisibilityOnlyHidden})
	if err != nil || visOnly.Total != 3 {
		t.Fatalf("expected 3 hidden notes for VisibilityOnlyHidden, got %+v err=%v", visOnly, err)
	}

	searchExcl, err := svc.SearchDetailedWithVisibility(ctx, "Quarterly", 20, noteops.VisibilityExcludeHidden)
	if err != nil || len(searchExcl.Results) != 1 || searchExcl.Results[0].ID != pubNote.ID {
		t.Fatalf("expected only pubNote in exclude-hidden search, got %+v err=%v", searchExcl, err)
	}
	searchOnly, err := svc.SearchDetailedWithVisibility(ctx, "Quarterly", 20, noteops.VisibilityOnlyHidden)
	if err != nil || len(searchOnly.Results) != 3 {
		t.Fatalf("expected 3 hidden search hits, got %+v err=%v", searchOnly, err)
	}

	foldersExcl, err := svc.ListFoldersWithVisibility(ctx, false, noteops.VisibilityExcludeHidden)
	if err != nil || len(foldersExcl) != 1 || foldersExcl[0].ID != pubFolder.ID {
		t.Fatalf("expected only Work folder visible, got %+v err=%v", foldersExcl, err)
	}
	boardsExcl, err := svc.ListWhiteboardsWithVisibility(ctx, false, false, noteops.VisibilityExcludeHidden)
	if err != nil || len(boardsExcl) != 0 {
		t.Fatalf("expected 0 visible whiteboards, got %+v err=%v", boardsExcl, err)
	}
	colsExcl, err := svc.ListCollectionsWithVisibility(ctx, false, false, noteops.VisibilityExcludeHidden)
	if err != nil || len(colsExcl) != 0 {
		t.Fatalf("expected 0 visible collections, got %+v err=%v", colsExcl, err)
	}

	// Tags: #secret-only must disappear under VisibilityExcludeHidden; #shared count drops from 2 to 1.
	tagsExcl, err := svc.ListTagsWithVisibility(ctx, noteops.VisibilityExcludeHidden)
	if err != nil {
		t.Fatalf("ListTagsWithVisibility: %v", err)
	}
	for _, tg := range tagsExcl {
		if tg.Label == "secret-only" {
			t.Fatalf("hidden-only tag leaked into exclude-hidden tags: %+v", tagsExcl)
		}
		if tg.Label == "shared" && tg.Count != 1 {
			t.Fatalf("expected #shared visible count=1, got %d", tg.Count)
		}
	}

	// Backlinks on pubNote: VisibilityAll sees childNote, VisibilityExcludeHidden sees 0!
	blAll, err := svc.GetBacklinks(ctx, pubNote.ID)
	if err != nil || len(blAll.Backlinks) != 1 {
		t.Fatalf("expected 1 backlink in VisibilityAll, got %+v err=%v", blAll, err)
	}
	blExcl, err := svc.GetBacklinksWithVisibility(ctx, pubNote.ID, noteops.VisibilityExcludeHidden)
	if err != nil || len(blExcl.Backlinks) != 0 {
		t.Fatalf("expected 0 backlinks in VisibilityExcludeHidden, got %+v err=%v", blExcl, err)
	}
	wsSnap, err := svc.GetWorkspace(ctx)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if wsSnap.BacklinkCounts[pubNote.ID] != 1 || wsSnap.VisibleBacklinkCounts[pubNote.ID] != 0 {
		t.Fatalf("expected BacklinkCounts=1 VisibleBacklinkCounts=0, got all=%d vis=%d",
			wsSnap.BacklinkCounts[pubNote.ID], wsSnap.VisibleBacklinkCounts[pubNote.ID])
	}

	// Unhiding parent restores subtree EXCEPT individually-hidden indivNote.
	if _, err := svc.SetFolderHidden(ctx, privFolder.ID, false); err != nil {
		t.Fatalf("unhide privFolder: %v", err)
	}
	childAfter, _ := svc.GetNote(ctx, childNote.ID)
	indivAfter, _ := svc.GetNote(ctx, indivNote.ID)
	if childAfter.EffectiveHidden {
		t.Fatalf("expected childNote visible after unhiding parent, got %+v", childAfter.NoteSummary)
	}
	if !indivAfter.Hidden || !indivAfter.EffectiveHidden {
		t.Fatalf("expected indivNote to stay hidden after unhiding parent, got %+v", indivAfter.NoteSummary)
	}

	// Hiding collection alone hides its records.
	if _, err := svc.SetCollectionHidden(ctx, childCol.ID, true); err != nil {
		t.Fatalf("SetCollectionHidden: %v", err)
	}
	recHidden, _ := svc.GetNote(ctx, colRec.ID)
	if recHidden.Hidden || !recHidden.EffectiveHidden {
		t.Fatalf("expected collection record to inherit hidden from collection, got %+v", recHidden.NoteSummary)
	}

	// Trash > Hidden precedence, and Restore preserves hidden_at.
	if _, err := svc.DeleteNote(ctx, indivNote.ID, false); err != nil {
		t.Fatalf("DeleteNote indivNote: %v", err)
	}
	trashList, err := svc.ListNotes(ctx, noteops.ListNotesInput{Scope: "trash", Visibility: noteops.VisibilityExcludeHidden})
	if err != nil || trashList.Total != 1 || trashList.Notes[0].ID != indivNote.ID {
		t.Fatalf("expected trashed hidden note visible in Trash, got %+v err=%v", trashList, err)
	}
	restored, err := svc.RestoreNote(ctx, indivNote.ID)
	if err != nil {
		t.Fatalf("RestoreNote indivNote: %v", err)
	}
	if restored.DeletedAt != nil || !restored.Hidden || !restored.EffectiveHidden {
		t.Fatalf("expected restored note to preserve hidden_at, got %+v", restored.NoteSummary)
	}
}

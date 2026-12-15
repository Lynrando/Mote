package syncfolder

import (
	"testing"

	"github.com/Lynrando/Mote/internal/model"
)

func TestInboxGraduationBeatsConcurrentAutoExpiry(t *testing.T) {
	inboxID := model.SysFolderInboxID
	projID := "01900000-0000-7000-8000-00000000abcd"
	t1 := int64(1000)
	trashTs := int64(5000)

	// Case 1: Local graduated memo out of Inbox; Remote swept it to Stale/Trash with newer HLC
	localGraduated := model.Note{
		ID:         "note-1",
		FolderID:   &projID,
		InboxState: model.InboxStateNone,
	}
	remoteSweptTrash := model.Note{
		ID:                  "note-1",
		FolderID:            &inboxID,
		InboxState:          model.InboxStateStale,
		InboxEnteredAt:      &t1,
		InboxStageChangedAt: &trashTs,
		DeletedAt:           &trashTs,
	}
	merged := remoteSweptTrash
	changed := applyInboxGraduationPreference(localGraduated, remoteSweptTrash, &merged)
	if !changed {
		t.Fatalf("expected graduation preference to modify remote swept state")
	}
	if merged.FolderID == nil || *merged.FolderID != projID {
		t.Fatalf("expected graduated folder %s, got %v", projID, merged.FolderID)
	}
	if merged.DeletedAt != nil || merged.InboxState != "" || merged.InboxEnteredAt != nil {
		t.Fatalf("expected cleared deleted/inbox state, got del=%v state=%q entered=%v", merged.DeletedAt, merged.InboxState, merged.InboxEnteredAt)
	}

	// Case 2: Local swept it to Stale; Remote graduated it to Workspace Root (FolderID=nil)
	localStale := model.Note{
		ID:                  "note-2",
		FolderID:            &inboxID,
		InboxState:          model.InboxStateStale,
		InboxEnteredAt:      &t1,
		InboxStageChangedAt: &trashTs,
	}
	remoteGraduatedRoot := model.Note{
		ID:         "note-2",
		FolderID:   nil,
		InboxState: model.InboxStateNone,
	}
	merged2 := localStale
	changed2 := applyInboxGraduationPreference(localStale, remoteGraduatedRoot, &merged2)
	if !changed2 {
		t.Fatalf("expected remote graduation to override local stale state")
	}
	if merged2.FolderID != nil || merged2.InboxState != "" || merged2.InboxStageChangedAt != nil {
		t.Fatalf("expected graduated root note with cleared inbox metadata, got %+v", merged2)
	}
}

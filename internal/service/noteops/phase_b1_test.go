package noteops_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func drainBrokerEvents(ch <-chan model.ChangeEvent) []model.ChangeEvent {
	var out []model.ChangeEvent
	for {
		select {
		case ev := <-ch:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func TestBatchUpdateNoteTags(t *testing.T) {
	ctx := context.Background()
	svc, _, broker := setupNoteOps(t)

	n1, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "N1", Tags: []string{"alpha"}})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	n2, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "N2"})
	if err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}

	ch, unsub := broker.Subscribe()
	defer unsub()

	updated, err := svc.BatchUpdateNoteTags(ctx, []string{n1.ID, n2.ID, n1.ID, "nonexistent-note"}, []string{"#beta", "work"}, nil)
	if err != nil {
		t.Fatalf("BatchUpdateNoteTags add: %v", err)
	}
	if updated != 2 {
		t.Fatalf("updated = %d, want 2", updated)
	}
	evs := drainBrokerEvents(ch)
	if len(evs) != 1 || evs[0].Entity != "workspace" || evs[0].Action != "upsert" {
		t.Fatalf("events = %+v, want 1 workspace/upsert event", evs)
	}

	g1, err := svc.GetNote(ctx, n1.ID)
	if err != nil {
		t.Fatalf("GetNote n1: %v", err)
	}
	if !slices.Equal(g1.Tags, []string{"alpha", "beta", "work"}) {
		t.Fatalf("n1.Tags = %v, want [alpha beta work]", g1.Tags)
	}
	g2, err := svc.GetNote(ctx, n2.ID)
	if err != nil {
		t.Fatalf("GetNote n2: %v", err)
	}
	if !slices.Equal(g2.Tags, []string{"beta", "work"}) {
		t.Fatalf("n2.Tags = %v, want [beta work]", g2.Tags)
	}

	// Repeating the exact same add is a no-op with 0 events.
	updated, err = svc.BatchUpdateNoteTags(ctx, []string{n1.ID, n2.ID}, []string{"beta"}, nil)
	if err != nil || updated != 0 {
		t.Fatalf("repeat BatchUpdateNoteTags = (%d, %v), want (0, nil)", updated, err)
	}
	if evs := drainBrokerEvents(ch); len(evs) != 0 {
		t.Fatalf("expected 0 events on idempotent batch, got %+v", evs)
	}

	// Remove "alpha" (only affects n1).
	updated, err = svc.BatchUpdateNoteTags(ctx, []string{n1.ID, n2.ID}, nil, []string{"alpha"})
	if err != nil || updated != 1 {
		t.Fatalf("remove BatchUpdateNoteTags = (%d, %v), want (1, nil)", updated, err)
	}
	evs = drainBrokerEvents(ch)
	if len(evs) != 1 || evs[0].Entity != "workspace" || evs[0].Action != "upsert" {
		t.Fatalf("remove events = %+v, want 1 workspace/upsert event", evs)
	}
	g1, err = svc.GetNote(ctx, n1.ID)
	if err != nil {
		t.Fatalf("GetNote n1 after remove: %v", err)
	}
	if !slices.Equal(g1.Tags, []string{"beta", "work"}) {
		t.Fatalf("n1.Tags after remove = %v, want [beta work]", g1.Tags)
	}
}

func TestBatchSetNotePropertyValue(t *testing.T) {
	ctx := context.Background()
	svc, _, broker := setupNoteOps(t)

	col, err := svc.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Projects"})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	otherCol, err := svc.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Other"})
	if err != nil {
		t.Fatalf("CreateCollection other: %v", err)
	}
	prop, err := svc.CreateCollectionProperty(ctx, col.ID, noteops.CreateCollectionPropertyInput{
		Name: "Priority",
		Type: "text",
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty: %v", err)
	}
	otherProp, err := svc.CreateCollectionProperty(ctx, otherCol.ID, noteops.CreateCollectionPropertyInput{
		Name: "OtherProp",
		Type: "text",
	})
	if err != nil {
		t.Fatalf("CreateCollectionProperty other: %v", err)
	}
	r1, err := svc.CreateCollectionRecord(ctx, col.ID, noteops.CreateCollectionRecordInput{Title: "P1"})
	if err != nil {
		t.Fatalf("CreateCollectionRecord r1: %v", err)
	}
	r2, err := svc.CreateCollectionRecord(ctx, col.ID, noteops.CreateCollectionRecordInput{Title: "P2"})
	if err != nil {
		t.Fatalf("CreateCollectionRecord r2: %v", err)
	}
	inboxNote, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Inbox"})
	if err != nil {
		t.Fatalf("CreateNote inbox: %v", err)
	}

	ch, unsub := broker.Subscribe()
	defer unsub()

	saved, err := svc.BatchSetNotePropertyValue(ctx, col.ID, []string{r1.ID, r2.ID, r1.ID}, prop.ID, json.RawMessage(`"high"`))
	if err != nil {
		t.Fatalf("BatchSetNotePropertyValue: %v", err)
	}
	if len(saved) != 2 {
		t.Fatalf("len(saved) = %d, want 2", len(saved))
	}
	evs := drainBrokerEvents(ch)
	if len(evs) != 1 || evs[0].Entity != "property_value" || evs[0].ID != col.ID || evs[0].Action != "upsert" {
		t.Fatalf("events = %+v, want 1 property_value/%s/upsert event", evs, col.ID)
	}

	// Verify scoped ListCollectionRecords observes updated values by both ID and name.
	list, err := svc.ListCollectionRecords(ctx, col.ID, "", 50, 0)
	if err != nil || list.Total != 2 {
		t.Fatalf("ListCollectionRecords(id) = (%+v, %v), want total 2", list, err)
	}
	for _, rec := range list.Records {
		if rec.Properties["Priority"] != "high" {
			t.Fatalf("record %s Priority = %v, want high", rec.ID, rec.Properties["Priority"])
		}
		if rec.ShortID == "" {
			t.Fatalf("record %s has empty ShortID", rec.ID)
		}
	}
	listByName, err := svc.ListCollectionRecords(ctx, "Projects", "", 50, 0)
	if err != nil || listByName.Total != 2 {
		t.Fatalf("ListCollectionRecords(name) = (%+v, %v), want total 2", listByName, err)
	}

	// Reject property from another collection.
	if _, err := svc.BatchSetNotePropertyValue(ctx, col.ID, []string{r1.ID}, otherProp.ID, json.RawMessage(`"x"`)); !noteops.IsBadRequest(err) {
		t.Fatalf("cross-collection property err = %v, want BadRequestError", err)
	}
	// Reject note outside collection without mutating r1.
	if _, err := svc.BatchSetNotePropertyValue(ctx, col.ID, []string{r1.ID, inboxNote.ID}, prop.ID, json.RawMessage(`"low"`)); !noteops.IsBadRequest(err) {
		t.Fatalf("cross-collection note err = %v, want BadRequestError", err)
	}
	// Reject missing note.
	if _, err := svc.BatchSetNotePropertyValue(ctx, col.ID, []string{"no-such-note"}, prop.ID, json.RawMessage(`"low"`)); !errors.Is(err, noteops.ErrNotFound) {
		t.Fatalf("missing note err = %v, want ErrNotFound", err)
	}
	listAfterErr, err := svc.ListCollectionRecords(ctx, col.ID, "", 50, 0)
	if err != nil {
		t.Fatalf("ListCollectionRecords after rollback: %v", err)
	}
	for _, rec := range listAfterErr.Records {
		if rec.Properties["Priority"] != "high" {
			t.Fatalf("rollback failed: record %s Priority = %v, want high", rec.ID, rec.Properties["Priority"])
		}
	}
	if evs := drainBrokerEvents(ch); len(evs) != 0 {
		t.Fatalf("expected 0 events on rejected batches, got %+v", evs)
	}
}

func TestGetBacklinksWithVisibilityFastPathAndUpdateNoteLinks(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupNoteOps(t)

	hiddenFolder, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Private"})
	if err != nil {
		t.Fatalf("CreateFolder Private: %v", err)
	}
	if _, err := svc.SetFolderHidden(ctx, hiddenFolder.ID, true); err != nil {
		t.Fatalf("SetFolderHidden: %v", err)
	}
	pubFolder, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Public"})
	if err != nil {
		t.Fatalf("CreateFolder Public: %v", err)
	}

	target, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Hub",
		FolderID: &pubFolder.ID,
		Tags:     []string{"core"},
	})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}
	if target.FolderPath != "Public" || !slices.Equal(target.Tags, []string{"core"}) || target.ShortID == "" {
		t.Fatalf("unexpected CreateNote detail: folderPath=%q tags=%v shortID=%q", target.FolderPath, target.Tags, target.ShortID)
	}

	// Empty backlinks fast path.
	emptyRes, err := svc.GetBacklinksWithVisibility(ctx, target.ID, noteops.VisibilityExcludeHidden)
	if err != nil || len(emptyRes.Backlinks) != 0 || len(emptyRes.Outlinks) != 0 {
		t.Fatalf("empty GetBacklinksWithVisibility = (%+v, %v), want empty", emptyRes, err)
	}

	linkDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "noteLink", "attrs": map[string]any{"targetId": "", "rawTarget": "Hub", "label": "Hub"}},
				},
			},
		},
	})
	pubSrc, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Public Source",
		Folder:      "Public",
		ContentJSON: linkDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote pubSrc: %v", err)
	}
	if len(pubSrc.Outlinks) != 1 || pubSrc.Outlinks[0].NoteID != target.ID || !pubSrc.Outlinks[0].Exists {
		t.Fatalf("pubSrc.Outlinks = %+v, want resolved link to %s", pubSrc.Outlinks, target.ID)
	}

	hidSrc, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Hidden Source",
		FolderID: &hiddenFolder.ID,
	})
	if err != nil {
		t.Fatalf("CreateNote hidSrc: %v", err)
	}
	if !hidSrc.EffectiveHidden {
		t.Fatalf("expected hidSrc.EffectiveHidden = true")
	}
	rawLink := json.RawMessage(linkDoc)
	updatedHid, err := svc.UpdateNote(ctx, hidSrc.ID, noteops.UpdateNoteInput{ContentJSON: &rawLink})
	if err != nil {
		t.Fatalf("UpdateNote hidSrc: %v", err)
	}
	if !updatedHid.EffectiveHidden || len(updatedHid.Outlinks) != 1 || updatedHid.Outlinks[0].NoteID != target.ID {
		t.Fatalf("unexpected updatedHid: effHidden=%v outlinks=%+v", updatedHid.EffectiveHidden, updatedHid.Outlinks)
	}

	allBL, err := svc.GetBacklinksWithVisibility(ctx, target.ID, noteops.VisibilityAll)
	if err != nil || len(allBL.Backlinks) != 2 {
		t.Fatalf("VisibilityAll backlinks = (%+v, %v), want 2", allBL, err)
	}
	visBL, err := svc.GetBacklinksWithVisibility(ctx, target.ID, noteops.VisibilityExcludeHidden)
	if err != nil || len(visBL.Backlinks) != 1 || visBL.Backlinks[0].NoteID != pubSrc.ID || visBL.Backlinks[0].FolderPath != "Public" {
		t.Fatalf("VisibilityExcludeHidden backlinks = (%+v, %v), want only %s", visBL, err, pubSrc.ID)
	}
	hidBL, err := svc.GetBacklinksWithVisibility(ctx, target.ID, noteops.VisibilityOnlyHidden)
	if err != nil || len(hidBL.Backlinks) != 1 || hidBL.Backlinks[0].NoteID != hidSrc.ID || !hidBL.Backlinks[0].EffectiveHidden {
		t.Fatalf("VisibilityOnlyHidden backlinks = (%+v, %v), want only %s", hidBL, err, hidSrc.ID)
	}
	// Short prefix fallback still works (use 16-char prefix since UUIDv7 notes created in the same ms share 8 chars).
	prefixBL, err := svc.GetBacklinksWithVisibility(ctx, target.ID[:16], noteops.VisibilityExcludeHidden)
	if err != nil || len(prefixBL.Backlinks) != 1 || prefixBL.Backlinks[0].NoteID != pubSrc.ID {
		t.Fatalf("prefix GetBacklinksWithVisibility = (%+v, %v), want only %s", prefixBL, err, pubSrc.ID)
	}
}

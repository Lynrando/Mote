package noteops_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestGetNoteSkipMarkdownFastPathWithNoteLinks(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupNoteOps(t)

	target, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Target Spec", Content: "details"})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}
	deletedTarget, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Old Spec", Content: "legacy"})
	if err != nil {
		t.Fatalf("CreateNote deletedTarget: %v", err)
	}
	if _, err := svc.DeleteNote(ctx, deletedTarget.ID, false); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}

	rawDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "noteLink", "attrs": map[string]any{"targetId": target.ID, "label": "Target Spec", "heading": "Intro"}},
					map[string]any{"type": "text", "text": " "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{"targetId": deletedTarget.ID, "label": "Old"}},
					map[string]any{"type": "text", "text": " "},
					map[string]any{"type": "noteLink", "attrs": map[string]any{"targetId": "", "rawTarget": "Future RFC", "label": "Future RFC"}},
				},
			},
		},
	})
	src, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Source Note",
		ContentJSON: rawDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote src: %v", err)
	}
	// Create a backlink pointing to src.
	backDoc, _ := json.Marshal(map[string]any{
		"type": "doc",
		"content": []any{
			map[string]any{
				"type": "paragraph",
				"content": []any{
					map[string]any{"type": "noteLink", "attrs": map[string]any{"targetId": src.ID, "label": "Source Note"}},
				},
			},
		},
	})
	backer, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Backer",
		ContentJSON: backDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote backer: %v", err)
	}

	got, err := svc.GetNoteSkipMarkdown(ctx, src.ID)
	if err != nil {
		t.Fatalf("GetNoteSkipMarkdown: %v", err)
	}
	if len(got.Backlinks) != 1 || got.Backlinks[0].NoteID != backer.ID {
		t.Fatalf("Backlinks = %+v, want 1 backlink from %s", got.Backlinks, backer.ID)
	}
	if len(got.Outlinks) != 3 {
		t.Fatalf("len(Outlinks) = %d, want 3 (%+v)", len(got.Outlinks), got.Outlinks)
	}
	if got.Outlinks[0].NoteID != target.ID || !got.Outlinks[0].Exists || got.Outlinks[0].Heading != "Intro" {
		t.Fatalf("Outlinks[0] = %+v, want resolved target %s#Intro", got.Outlinks[0], target.ID)
	}
	if got.Outlinks[1].NoteID != deletedTarget.ID || got.Outlinks[1].Exists || got.Outlinks[1].Title != "Old Spec" {
		t.Fatalf("Outlinks[1] = %+v, want soft-deleted Old Spec (Exists=false)", got.Outlinks[1])
	}
	if got.Outlinks[2].NoteID != "" || got.Outlinks[2].Exists || got.Outlinks[2].Title != "Future RFC" {
		t.Fatalf("Outlinks[2] = %+v, want unresolved Future RFC", got.Outlinks[2])
	}
}

func TestGetWhiteboardLightweightVisibilityHydration(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupNoteOps(t)

	rootHidden, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Secret"})
	if err != nil {
		t.Fatalf("CreateFolder Secret: %v", err)
	}
	child, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Sub", ParentID: &rootHidden.ID})
	if err != nil {
		t.Fatalf("CreateFolder Sub: %v", err)
	}
	if _, err := svc.SetFolderHidden(ctx, rootHidden.ID, true); err != nil {
		t.Fatalf("SetFolderHidden: %v", err)
	}
	pubFolder, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Public"})
	if err != nil {
		t.Fatalf("CreateFolder Public: %v", err)
	}

	rootWB, err := svc.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Root"})
	if err != nil {
		t.Fatalf("CreateWhiteboard root: %v", err)
	}
	pubWB, err := svc.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Pub", FolderID: &pubFolder.ID})
	if err != nil {
		t.Fatalf("CreateWhiteboard pub: %v", err)
	}
	inheritedWB, err := svc.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Inh", FolderID: &child.ID})
	if err != nil {
		t.Fatalf("CreateWhiteboard inh: %v", err)
	}
	directHiddenWB, err := svc.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{Title: "Direct"})
	if err != nil {
		t.Fatalf("CreateWhiteboard direct: %v", err)
	}
	if _, err := svc.SetWhiteboardHidden(ctx, directHiddenWB.ID, true); err != nil {
		t.Fatalf("SetWhiteboardHidden: %v", err)
	}

	checks := []struct {
		name          string
		id            string
		wantHidden    bool
		wantEffective bool
	}{
		{"root", rootWB.ID, false, false},
		{"public-folder", pubWB.ID, false, false},
		{"inherited-hidden-folder", inheritedWB.ID, false, true},
		{"direct-hidden", directHiddenWB.ID, true, true},
	}
	for _, tc := range checks {
		got, err := svc.GetWhiteboard(ctx, tc.id)
		if err != nil {
			t.Fatalf("%s GetWhiteboard: %v", tc.name, err)
		}
		if got.Hidden != tc.wantHidden || got.EffectiveHidden != tc.wantEffective {
			t.Fatalf("%s: Hidden=%v EffectiveHidden=%v, want (%v, %v)",
				tc.name, got.Hidden, got.EffectiveHidden, tc.wantHidden, tc.wantEffective)
		}
	}
}

func TestHasVisibleHTMLBlocksExcludesHiddenAndDeleted(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := setupNoteOps(t)

	check := func(label string, want bool) {
		t.Helper()
		got, err := svc.HasVisibleHTMLBlocks(ctx)
		if err != nil {
			t.Fatalf("%s HasVisibleHTMLBlocks: %v", label, err)
		}
		if got != want {
			t.Fatalf("%s HasVisibleHTMLBlocks = %v, want %v", label, got, want)
		}
	}

	htmlDoc := []byte(`{"type":"doc","content":[{"type":"htmlBlock","attrs":{"html":"<div>diagram</div>"}}]}`)

	// 1) Plain markdown workspace -> false (zero prewarm overhead).
	if _, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Plain", Content: "hello world"}); err != nil {
		t.Fatal(err)
	}
	check("plain-only", false)

	// 2) Directly hidden htmlBlock note -> false.
	hiddenNote, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Hidden HTML", ContentJSON: htmlDoc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetNoteHidden(ctx, hiddenNote.ID, true); err != nil {
		t.Fatal(err)
	}
	check("direct-hidden", false)

	// 3) htmlBlock note inside a nested subfolder of a hidden folder -> false.
	rootHidden, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "SecretRoot"})
	if err != nil {
		t.Fatal(err)
	}
	subHidden, err := svc.CreateFolder(ctx, noteops.CreateFolderInput{Name: "SecretSub", ParentID: &rootHidden.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetFolderHidden(ctx, rootHidden.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Nested Hidden HTML", FolderID: &subHidden.ID, ContentJSON: htmlDoc}); err != nil {
		t.Fatal(err)
	}
	check("nested-hidden-folder", false)

	// 4) Soft-deleted htmlBlock note -> false.
	trashed, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Trashed HTML", ContentJSON: htmlDoc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeleteNote(ctx, trashed.ID, false); err != nil {
		t.Fatal(err)
	}
	check("trashed", false)

	// 5) Active foreground visible htmlBlock note -> true!
	if _, err := svc.CreateNote(ctx, noteops.CreateNoteInput{Title: "Visible HTML", ContentJSON: htmlDoc}); err != nil {
		t.Fatal(err)
	}
	check("visible-active", true)
}

package noteops_test

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func newDemoSeedTestService(t *testing.T) *noteops.Service {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return noteops.NewService(store, events.NewBroker())
}

func TestSeedDemoWorkspaceRichContentAndIdempotency(t *testing.T) {
	ctx := context.Background()
	ops := newDemoSeedTestService(t)

	// 1. Pre-create user data to ensure seeding and reset never clobber user notes/folders.
	userFolder, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{
		Name: "Personal",
		Icon: "📓",
	})
	if err != nil {
		t.Fatalf("CreateFolder(Personal): %v", err)
	}
	userNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "My Private Journal",
		Content: "User content that must never be modified or deleted.",
		Folder:  "Personal",
	})
	if err != nil {
		t.Fatalf("CreateNote(My Private Journal): %v", err)
	}

	// 2. First SeedDemoWorkspace call populates the entire showcase dataset.
	res1, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{})
	if err != nil {
		t.Fatalf("SeedDemoWorkspace #1: %v", err)
	}
	if res1.AlreadySeeded {
		t.Fatalf("expected AlreadySeeded=false on first seed, got %+v", res1)
	}
	if res1.NotesCreated != 4 {
		t.Fatalf("expected NotesCreated=4, got %d (%+v)", res1.NotesCreated, res1)
	}
	if res1.RecordsCreated != 6 {
		t.Fatalf("expected RecordsCreated=6, got %d (%+v)", res1.RecordsCreated, res1)
	}
	if res1.ViewsCreated != 4 {
		t.Fatalf("expected ViewsCreated=4, got %d (%+v)", res1.ViewsCreated, res1)
	}
	if res1.TemplatesCreated != 2 {
		t.Fatalf("expected TemplatesCreated=2, got %d (%+v)", res1.TemplatesCreated, res1)
	}
	if res1.CommentsCreated != 3 {
		t.Fatalf("expected CommentsCreated=3, got %d (%+v)", res1.CommentsCreated, res1)
	}
	if res1.ElementsCreated != 11 {
		t.Fatalf("expected ElementsCreated=11, got %d (%+v)", res1.ElementsCreated, res1)
	}

	// Verify Folders ("Personal", "Mote Showcase", "Mote Showcase/Engineering Specs")
	folders, err := ops.ListFolders(ctx, false)
	if err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	folderPaths := make(map[string]noteops.FolderInfo, len(folders))
	for _, f := range folders {
		folderPaths[f.Path] = f
	}
	if f, ok := folderPaths["Mote Showcase"]; !ok || f.Icon != "✨" {
		t.Fatalf("missing or invalid Mote Showcase folder: %+v", folderPaths)
	}
	if f, ok := folderPaths["Mote Showcase/Engineering Specs"]; !ok || f.Icon != "📐" {
		t.Fatalf("missing or invalid Engineering Specs subfolder: %+v", folderPaths)
	}
	if _, ok := folderPaths["Personal"]; !ok {
		t.Fatalf("expected user folder Personal to be preserved")
	}

	// Verify Primary Showcase Note ("Welcome to Mote"): blocks, math, mermaid, multi-columns, embedded collection, backlinks & outlinks
	welcome, err := ops.GetNote(ctx, noteops.DemoNoteWelcomeID)
	if err != nil {
		t.Fatalf("GetNote(Welcome to Mote): %v", err)
	}
	if !welcome.Pinned || welcome.Title != "Welcome to Mote" {
		t.Fatalf("expected Welcome to Mote pinned, got %+v", welcome.NoteSummary)
	}
	rawWelcome := string(welcome.ContentJSON)
	for _, token := range []string{
		`"callout"`,
		`"columnList"`,
		`"toggleHeading"`,
		`"mermaid"`,
		`"inlineMath"`,
		`"blockMath"`,
		`"table"`,
		`"moteCollection"`,
		`"comment"`,
		noteops.DemoCollectionRoadmapID,
		noteops.DemoCommentInlineID,
	} {
		if !strings.Contains(rawWelcome, token) {
			t.Fatalf("expected %s in Welcome to Mote content_json, got %s", token, rawWelcome)
		}
	}
	if len(welcome.Backlinks) < 5 {
		t.Fatalf("expected >=5 resolved incoming backlinks on Welcome to Mote, got %d (%+v)", len(welcome.Backlinks), welcome.Backlinks)
	}
	if len(welcome.Outlinks) < 3 {
		t.Fatalf("expected >=3 resolved outgoing links on Welcome to Mote, got %d (%+v)", len(welcome.Outlinks), welcome.Outlinks)
	}
	for _, ol := range welcome.Outlinks {
		if !ol.Exists || ol.NoteID == "" {
			t.Fatalf("expected every outlink on Welcome to Mote to resolve to an active targetId, got %+v", ol)
		}
	}

	// Verify Embedded Canvas Note ("Spatial Canvas & Design System")
	canvasNote, err := ops.GetNote(ctx, noteops.DemoNoteCanvasDesignID)
	if err != nil {
		t.Fatalf("GetNote(Spatial Canvas & Design System): %v", err)
	}
	if !bytes.Contains(canvasNote.ContentJSON, []byte(`"moteWhiteboard"`)) {
		t.Fatalf("expected moteWhiteboard block in Spatial Canvas & Design System: %s", string(canvasNote.ContentJSON))
	}

	// Verify Comments on "Welcome to Mote" (2 open + 1 resolved, inline thread has reply)
	openComments, err := ops.ListComments(ctx, noteops.DemoNoteWelcomeID, "open")
	if err != nil {
		t.Fatalf("ListComments(open): %v", err)
	}
	if len(openComments) != 2 {
		t.Fatalf("expected 2 open comment threads on Welcome to Mote, got %d", len(openComments))
	}
	foundInlineReply := false
	for _, th := range openComments {
		if th.ID == noteops.DemoCommentInlineID && th.Scope == model.CommentScopeInline && len(th.Messages) == 2 {
			foundInlineReply = true
		}
	}
	if !foundInlineReply {
		t.Fatalf("expected inline open comment thread with 2 messages (author + MCP reply), got %+v", openComments)
	}

	resolvedComments, err := ops.ListComments(ctx, noteops.DemoNoteWelcomeID, "resolved")
	if err != nil {
		t.Fatalf("ListComments(resolved): %v", err)
	}
	if len(resolvedComments) != 1 || !resolvedComments[0].Resolved {
		t.Fatalf("expected 1 resolved comment thread on Welcome to Mote, got %+v", resolvedComments)
	}

	// Verify "Product Roadmap" Collection: right_details, 9 properties, 4 custom views, 6 records, Active Sprint filter
	col, err := ops.GetCollection(ctx, noteops.DemoCollectionRoadmapID)
	if err != nil {
		t.Fatalf("GetCollection(Product Roadmap): %v", err)
	}
	if col.RecordLayout != model.RecordLayoutRightDetails {
		t.Fatalf("expected record_layout=right_details, got %q", col.RecordLayout)
	}
	if len(col.Properties) != 9 {
		t.Fatalf("expected 9 properties on Product Roadmap, got %d", len(col.Properties))
	}
	if len(col.Views) != 4 {
		t.Fatalf("expected 4 custom views on Product Roadmap, got %d (%+v)", len(col.Views), col.Views)
	}
	if len(col.Templates) != 2 {
		t.Fatalf("expected 2 Collection templates on Product Roadmap, got %d (%+v)", len(col.Templates), col.Templates)
	}
	if col.Templates[0].Name != "Feature Spec" || !col.Templates[0].IsDefault || col.Templates[1].Name != "Bug Report" || col.Templates[1].IsDefault {
		t.Fatalf("unexpected seeded Product Roadmap templates: %+v", col.Templates)
	}
	if col.RecordCount != 6 {
		t.Fatalf("expected 6 records in Product Roadmap, got %d", col.RecordCount)
	}

	activeSprintRecs, err := ops.ListCollectionRecords(ctx, noteops.DemoCollectionRoadmapID, "Active Sprint", 50, 0)
	if err != nil {
		t.Fatalf("ListCollectionRecords(Active Sprint): %v", err)
	}
	if activeSprintRecs.Total != 4 {
		t.Fatalf("expected 4 unshipped records in Active Sprint view, got %d", activeSprintRecs.Total)
	}

	// Verify "System Architecture" Standalone Canvas: pinned, 11 elements, NoteCard, curved connectors, SVG thumbnail
	wb, err := ops.GetWhiteboard(ctx, noteops.DemoWhiteboardArchID)
	if err != nil {
		t.Fatalf("GetWhiteboard(System Architecture): %v", err)
	}
	if !wb.Pinned || wb.ElementCount != 11 {
		t.Fatalf("expected pinned whiteboard with 11 elements, got pinned=%v count=%d", wb.Pinned, wb.ElementCount)
	}
	if !strings.HasPrefix(strings.TrimSpace(wb.ThumbnailSVG), "<svg") {
		t.Fatalf("expected valid ThumbnailSVG on System Architecture, got %q", wb.ThumbnailSVG)
	}
	if len(wb.AttachedNoteIDs) != 1 || wb.AttachedNoteIDs[0] != noteops.DemoNoteRenderingSpecID {
		t.Fatalf("expected attached NoteCard for Rendering & Math Spec, got %+v", wb.AttachedNoteIDs)
	}
	svgOut, err := ops.ExportWhiteboardSVG(ctx, noteops.DemoWhiteboardArchID)
	if err != nil || !strings.Contains(svgOut, "NoteOps") || !strings.Contains(svgOut, "CAS Blob Store") {
		t.Fatalf("ExportWhiteboardSVG failed: err=%v svg=%s", err, svgOut)
	}

	// 3. Second call is 100% idempotent (AlreadySeeded=true, 0 items created, zero duplicates).
	res2, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{})
	if err != nil {
		t.Fatalf("SeedDemoWorkspace #2: %v", err)
	}
	if !res2.AlreadySeeded || res2.NotesCreated != 0 || res2.RecordsCreated != 0 || res2.ViewsCreated != 0 || res2.TemplatesCreated != 0 || res2.CommentsCreated != 0 || res2.ElementsCreated != 0 {
		t.Fatalf("expected second SeedDemoWorkspace to be a no-op, got %+v", res2)
	}

	// 4. Soft-delete primary demo note and run Reset=true -> refreshes demo workspace while preserving user note & folder!
	if _, err := ops.DeleteNote(ctx, noteops.DemoNoteWelcomeID, false); err != nil {
		t.Fatalf("DeleteNote(Welcome to Mote): %v", err)
	}
	resReset, err := ops.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{Reset: true})
	if err != nil {
		t.Fatalf("SeedDemoWorkspace(Reset=true): %v", err)
	}
	if resReset.AlreadySeeded || resReset.NotesCreated != 4 || resReset.RecordsCreated != 6 {
		t.Fatalf("unexpected Reset=true result: %+v", resReset)
	}

	preservedNote, err := ops.GetNote(ctx, userNote.ID)
	if err != nil {
		t.Fatalf("expected user note %s to survive Reset=true: %v", userNote.ID, err)
	}
	if preservedNote.Title != "My Private Journal" || preservedNote.FolderID == nil || *preservedNote.FolderID != userFolder.ID {
		t.Fatalf("user note altered by Reset=true: %+v", preservedNote)
	}
}

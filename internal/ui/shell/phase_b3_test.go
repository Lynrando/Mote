package shell

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func TestWorkspaceIndexDomainVersionGating(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false)

	folder, err := env.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Projects"})
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	sub, err := env.ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: "Sub", ParentID: &folder.ID})
	if err != nil {
		t.Fatalf("CreateFolder sub: %v", err)
	}
	if _, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:    "Alpha",
		FolderID: &sub.ID,
		Tags:     []string{"work"},
		Pinned:   true,
	}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	col, err := env.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{
		Name:     "Tasks",
		FolderID: &folder.ID,
		Template: "tasks",
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	base := env.st.Snapshot()
	idx1 := env.app.workspaceIdx(base)
	_ = idx1.getFolderDescendants(folder.ID)
	_ = idx1.peekDocsForFolder(idx1.tree.ByID[folder.ID], 3)
	_ = idx1.getTagsSorted(base)
	_ = idx1.getDeletedDocs(base)
	_ = idx1.dbSystemProps(*col)
	idx1.ensureCollectionIndex(base)
	_ = idx1.getPropValueMap(base)

	// 1. Settings-only bump reuses every domain-derived map and keeps colReady=true.
	settingsSnap := base
	settingsSnap.Version = base.Version + 1
	settingsSnap.SettingsVer = settingsSnap.Version
	idx2 := env.app.workspaceIdx(settingsSnap)
	if reflect.ValueOf(idx2.folderByID).Pointer() != reflect.ValueOf(idx1.folderByID).Pointer() {
		t.Fatal("settings bump rebuilt folderByID")
	}
	if reflect.ValueOf(idx2.tree.ByID).Pointer() != reflect.ValueOf(idx1.tree.ByID).Pointer() {
		t.Fatal("settings bump rebuilt tree")
	}
	if reflect.ValueOf(idx2.docsByFolder).Pointer() != reflect.ValueOf(idx1.docsByFolder).Pointer() {
		t.Fatal("settings bump rebuilt docsByFolder")
	}
	if reflect.ValueOf(idx2.folderDescCache).Pointer() != reflect.ValueOf(idx1.folderDescCache).Pointer() {
		t.Fatal("settings bump cleared folderDescCache")
	}
	if reflect.ValueOf(idx2.folderPeekDocs).Pointer() != reflect.ValueOf(idx1.folderPeekDocs).Pointer() {
		t.Fatal("settings bump cleared folderPeekDocs")
	}
	if !idx2.deletedDocsReady || !idx2.tagsSortedReady || !idx2.colReady {
		t.Fatalf("settings bump cleared lazy ready flags: deleted=%v tags=%v col=%v",
			idx2.deletedDocsReady, idx2.tagsSortedReady, idx2.colReady)
	}
	if reflect.ValueOf(idx2.tagByLower).Pointer() != reflect.ValueOf(idx1.tagByLower).Pointer() {
		t.Fatal("settings bump rebuilt tagByLower")
	}
	if reflect.ValueOf(idx2.colRowCounts).Pointer() != reflect.ValueOf(idx1.colRowCounts).Pointer() {
		t.Fatal("settings bump rebuilt colRowCounts")
	}
	if reflect.ValueOf(idx2.sysPropsByDB).Pointer() != reflect.ValueOf(idx1.sysPropsByDB).Pointer() {
		t.Fatal("settings bump cleared sysPropsByDB")
	}
	if reflect.ValueOf(idx2.propsByDB).Pointer() != reflect.ValueOf(idx1.propsByDB).Pointer() {
		t.Fatal("settings bump rebuilt propsByDB")
	}

	// 2. Props-only bump invalidates colReady & cached dbCollectionIndex while reusing tree, tags, colRowCounts, and sysPropsByDB.
	propsSnap := settingsSnap
	propsSnap.Version = settingsSnap.Version + 1
	propsSnap.PropsVer = propsSnap.Version
	idx3 := env.app.workspaceIdx(propsSnap)
	if idx3.colReady {
		t.Fatal("props bump should invalidate colReady")
	}
	if idx3.dbIndexes[col.ID] != nil {
		t.Fatal("props bump should invalidate cached dbCollectionIndex")
	}
	if reflect.ValueOf(idx3.tree.ByID).Pointer() != reflect.ValueOf(idx1.tree.ByID).Pointer() {
		t.Fatal("props bump rebuilt tree")
	}
	if reflect.ValueOf(idx3.tagByLower).Pointer() != reflect.ValueOf(idx1.tagByLower).Pointer() {
		t.Fatal("props bump rebuilt tagByLower")
	}
	if reflect.ValueOf(idx3.colRowCounts).Pointer() != reflect.ValueOf(idx1.colRowCounts).Pointer() {
		t.Fatal("props bump rebuilt colRowCounts")
	}
	if reflect.ValueOf(idx3.sysPropsByDB).Pointer() != reflect.ValueOf(idx1.sysPropsByDB).Pointer() {
		t.Fatal("props bump cleared sysPropsByDB")
	}

	// 3. Notes-only bump refreshes docs/colRowCounts while reusing tags, folderByID, colsByFolder, and sysPropsByDB.
	notesSnap := propsSnap
	notesSnap.Version = propsSnap.Version + 1
	notesSnap.NotesVer = notesSnap.Version
	idx4 := env.app.workspaceIdx(notesSnap)
	if reflect.ValueOf(idx4.tree.ByID).Pointer() == reflect.ValueOf(idx1.tree.ByID).Pointer() {
		t.Fatal("notes bump should rebuild tree")
	}
	if reflect.ValueOf(idx4.colRowCounts).Pointer() == reflect.ValueOf(idx1.colRowCounts).Pointer() {
		t.Fatal("notes bump should rebuild colRowCounts")
	}
	if reflect.ValueOf(idx4.folderByID).Pointer() != reflect.ValueOf(idx1.folderByID).Pointer() {
		t.Fatal("notes bump unexpectedly rebuilt folderByID")
	}
	if reflect.ValueOf(idx4.tagByLower).Pointer() != reflect.ValueOf(idx1.tagByLower).Pointer() {
		t.Fatal("notes bump unexpectedly rebuilt tagByLower")
	}
	if !idx4.tagsSortedReady {
		t.Fatal("notes bump unexpectedly cleared tagsSortedReady")
	}
	if reflect.ValueOf(idx4.colsByFolder).Pointer() != reflect.ValueOf(idx1.colsByFolder).Pointer() {
		t.Fatal("notes bump unexpectedly rebuilt colsByFolder")
	}
	if reflect.ValueOf(idx4.sysPropsByDB).Pointer() != reflect.ValueOf(idx1.sysPropsByDB).Pointer() {
		t.Fatal("notes bump unexpectedly cleared sysPropsByDB")
	}

	// 4. Tags-only bump refreshes tags while reusing tree and colRowCounts.
	tagsSnap := notesSnap
	tagsSnap.Version = notesSnap.Version + 1
	tagsSnap.TagsVer = tagsSnap.Version
	idx5 := env.app.workspaceIdx(tagsSnap)
	if idx5.tagsSortedReady {
		t.Fatal("tags bump should clear tagsSortedReady")
	}
	if reflect.ValueOf(idx5.tagByLower).Pointer() == reflect.ValueOf(idx4.tagByLower).Pointer() {
		t.Fatal("tags bump should rebuild tagByLower")
	}
	if reflect.ValueOf(idx5.tree.ByID).Pointer() != reflect.ValueOf(idx4.tree.ByID).Pointer() {
		t.Fatal("tags bump unexpectedly rebuilt tree")
	}

	// 5. Version == 0 and IncludesHidden changes trigger full clean rebuilds.
	zeroSnap := tagsSnap
	zeroSnap.Version = 0
	idxZero := env.app.workspaceIdx(zeroSnap)
	if reflect.ValueOf(idxZero.folderByID).Pointer() == reflect.ValueOf(idx5.folderByID).Pointer() {
		t.Fatal("Version==0 should rebuild folderByID")
	}
	hiddenSnap := tagsSnap
	hiddenSnap.IncludesHidden = true
	idxHidden := buildWorkspaceIndexFrom(idx5, hiddenSnap)
	if reflect.ValueOf(idxHidden.folderByID).Pointer() == reflect.ValueOf(idx5.folderByID).Pointer() {
		t.Fatal("IncludesHidden toggle should rebuild folderByID")
	}
}

func TestBrokerChangeWorkerBacklinkRouteGate(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false)

	target, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Target Note"})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}
	linker, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Linker Note"})
	if err != nil {
		t.Fatalf("CreateNote linker: %v", err)
	}
	_ = env.st.Refresh(ctx)

	env.app.OpenNote(target.ID)
	linkDoc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"noteLink","attrs":{"targetId":"` + target.ID + `","label":"Target Note"}}]}]}`)
	if _, err := env.ops.UpdateNote(ctx, linker.ID, noteops.UpdateNoteInput{ContentJSON: &linkDoc}); err != nil {
		t.Fatalf("UpdateNote linker: %v", err)
	}

	// Away from RouteNote (e.g. Home), note events for another note must not reload active backlinks.
	env.app.OpenHome()
	env.app.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "note", Action: "upsert", ID: linker.ID})
	env.app.waitForChangeWorker()
	env.app.mu.Lock()
	awayCount := len(env.app.noteBacklinks)
	env.app.mu.Unlock()
	if awayCount != 0 {
		t.Fatalf("expected backlinks reload skipped off RouteNote, got %d backlinks", awayCount)
	}

	// On RouteNote, a note event for another note reloads noteBacklinks asynchronously.
	env.app.setRoute(RouteNote)
	env.app.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "note", Action: "upsert", ID: linker.ID})
	env.app.waitForChangeWorker()
	env.app.mu.Lock()
	onNoteCount := len(env.app.noteBacklinks)
	env.app.mu.Unlock()
	if onNoteCount != 1 {
		t.Fatalf("expected 1 backlink reloaded on RouteNote, got %d", onNoteCount)
	}
}

func TestPinnedNoteChangeWorkerCoalescedDeleteRestore(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false)

	note, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Initial", Content: "Body"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	_ = env.st.Refresh(ctx)

	sess := env.app.NewPinnedNoteSession(note.ID, PinnedNoteHooks{})
	defer sess.Close()

	// Trash and immediately restore before notifying delete+upsert; worker must see live restored note.
	if _, err := env.ops.DeleteNote(ctx, note.ID, false); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
	if _, err := env.ops.RestoreNote(ctx, note.ID); err != nil {
		t.Fatalf("RestoreNote: %v", err)
	}
	nextTitle := "Restored Title"
	if _, err := env.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &nextTitle}); err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}
	sess.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "note", Action: "delete", ID: note.ID})
	sess.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "note", Action: "upsert", ID: note.ID})
	sess.waitForChangeWorker()
	sess.applyPendingExternalReload()

	if sess.IsMissing() || sess.IsTrashed() {
		t.Fatalf("expected restored note to remain active, trashed=%v missing=%v", sess.IsTrashed(), sess.IsMissing())
	}
	if got := sess.Title(); got != nextTitle {
		t.Fatalf("Title() = %q, want %q", got, nextTitle)
	}
}

func TestScopedInvalidationsForMainAndQuickNote(t *testing.T) {
	env := newMinimalShellEnv(t, false)

	var (
		mu     sync.Mutex
		scopes []state.InvalidateScope
	)
	unsub := env.st.AddScopedInvalidateListener(func(scope state.InvalidateScope, _ string) {
		mu.Lock()
		scopes = append(scopes, scope)
		mu.Unlock()
	})
	defer unsub()

	env.app.buildEditorDeps().Invalidate()
	env.app.qnToastInfo("Captured")

	mu.Lock()
	got := append([]state.InvalidateScope(nil), scopes...)
	mu.Unlock()

	if len(got) != 2 || got[0] != state.InvalidateMain || got[1] != state.InvalidateQuickNote {
		t.Fatalf("scopes = %v, want [%v %v]", got, state.InvalidateMain, state.InvalidateQuickNote)
	}
}

func TestBatchGlobalTagsAndPropertyValueSingleTx(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, true)

	col, err := env.ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Items"})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	prop, err := env.ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &col.ID,
		Name:       "Owner",
		Type:       "text",
	})
	if err != nil {
		t.Fatalf("CreatePropertyDef: %v", err)
	}
	r1, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Row 1", DatabaseID: &col.ID})
	if err != nil {
		t.Fatalf("CreateNote r1: %v", err)
	}
	r2, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Row 2", DatabaseID: &col.ID})
	if err != nil {
		t.Fatalf("CreateNote r2: %v", err)
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	env.app.OpenNote(r1.ID)
	cs := env.app.colState()
	cs.selectedRows = map[string]bool{r1.ID: true, r2.ID: true}

	seqBefore := env.broker.Seq()
	env.app.applyBatchGlobalTags("add", "alpha, beta")
	if delta := env.broker.Seq() - seqBefore; delta != 1 {
		t.Fatalf("applyBatchGlobalTags(add) published %d broker events, want 1", delta)
	}
	for _, id := range []string{r1.ID, r2.ID} {
		sum, ok := env.st.FindNote(id)
		if !ok || len(sum.Tags) != 2 {
			t.Fatalf("note %s tags after add = %v (ok=%v), want 2 tags", id, sum.Tags, ok)
		}
	}
	env.app.mu.Lock()
	activeTags := append([]string(nil), env.app.activeNote.Tags...)
	env.app.mu.Unlock()
	if len(activeTags) != 2 {
		t.Fatalf("activeNote.Tags after batch add = %v, want 2 tags", activeTags)
	}

	env.app.applyBatchGlobalTags("remove", "alpha")
	for _, id := range []string{r1.ID, r2.ID} {
		sum, _ := env.st.FindNote(id)
		if len(sum.Tags) != 1 || sum.Tags[0] != "beta" {
			t.Fatalf("note %s tags after remove = %v, want [beta]", id, sum.Tags)
		}
	}

	env.app.applyBatchGlobalTags("clear", "")
	for _, id := range []string{r1.ID, r2.ID} {
		sum, _ := env.st.FindNote(id)
		if len(sum.Tags) != 0 {
			t.Fatalf("note %s tags after clear = %v, want empty", id, sum.Tags)
		}
	}

	seqBeforeProp := env.broker.Seq()
	env.app.applyBatchPropertyValue(*prop, "Alice", false)
	if delta := env.broker.Seq() - seqBeforeProp; delta != 1 {
		t.Fatalf("applyBatchPropertyValue published %d broker events, want 1", delta)
	}
	pvMap := env.app.cachedPropValueMap(env.st.Snapshot())
	for _, id := range []string{r1.ID, r2.ID} {
		if got := pvMap[id][prop.ID].ValueJSON; got != `"Alice"` {
			t.Fatalf("note %s prop ValueJSON = %q, want %q", id, got, `"Alice"`)
		}
	}
}

func TestActiveNoteCommentsVersionMonotonic(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, false)

	n1, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "N1"})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	n2, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "N2"})
	if err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}
	_ = env.st.Refresh(ctx)

	env.app.OpenNote(n1.ID)
	v1 := env.app.activeNoteCommentsVersion(n1.ID)
	v1Again := env.app.activeNoteCommentsVersion(n1.ID)
	if v1 == 0 || v1Again != v1 {
		t.Fatalf("expected stable non-zero version, got v1=%d v1Again=%d", v1, v1Again)
	}
	env.app.reloadNoteComments(n1.ID)
	v2 := env.app.activeNoteCommentsVersion(n1.ID)
	if v2 <= v1 {
		t.Fatalf("expected monotonic increment after reloadNoteComments, got v1=%d v2=%d", v1, v2)
	}
	v3 := env.app.activeNoteCommentsVersion(n2.ID)
	if v3 <= v2 {
		t.Fatalf("expected increment on note switch, got v2=%d v3=%d", v2, v3)
	}
}

func TestSyncStatusNonBlockingRefresh(t *testing.T) {
	env := newMinimalShellEnv(t, false)
	_ = env.app.SyncStatus()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := env.app.syncCtrl()
		syncCtrlMu.Lock()
		loaded := !st.cachedDiskAt.IsZero() && !st.refreshing
		syncCtrlMu.Unlock()
		if loaded {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for single-flight background SyncStatus probe")
}

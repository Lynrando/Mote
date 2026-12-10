package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type stubWhiteboardHandle struct {
	contracts.WhiteboardHandle
	flushSync  atomic.Int32
	flushAsync atomic.Int32
	onAsync    func()
}

func (s *stubWhiteboardHandle) FlushSave() error {
	s.flushSync.Add(1)
	return nil
}

func (s *stubWhiteboardHandle) FlushSaveAsync() {
	s.flushAsync.Add(1)
	if s.onAsync != nil {
		s.onAsync()
	}
}

type stubBlockEditorHandle struct {
	contracts.BlockEditorHandle
	flushes atomic.Int32
}

func (s *stubBlockEditorHandle) Flush() {
	s.flushes.Add(1)
}

func TestPhaseC3LazySecondaryEditors(t *testing.T) {
	st := state.New(state.Deps{})
	defer st.Close()
	app := NewApp(st)
	defer app.Close()

	if app.peekEditor != nil {
		t.Fatal("expected peekEditor to remain nil immediately after NewApp")
	}
	if app.historyPreviewEditor != nil {
		t.Fatal("expected historyPreviewEditor to remain nil immediately after NewApp")
	}
	if app.qnEditor != nil {
		t.Fatal("expected qnEditor to remain nil immediately after NewApp")
	}
	if app.wbHandle != nil {
		t.Fatal("expected wbHandle to remain nil immediately after NewApp")
	}

	peek := app.ensurePeekEditor()
	if peek == nil || app.ensurePeekEditor() != peek {
		t.Fatal("ensurePeekEditor must lazily allocate and reuse a single handle")
	}
	hist := app.ensureHistoryPreviewEditor()
	if hist == nil || app.ensureHistoryPreviewEditor() != hist {
		t.Fatal("ensureHistoryPreviewEditor must lazily allocate and reuse a single handle")
	}
	qn := app.ensureQuickNoteEditor()
	if qn == nil || app.ensureQuickNoteEditor() != qn {
		t.Fatal("ensureQuickNoteEditor must lazily allocate and reuse a single handle")
	}
	wb := app.ensureWhiteboardHandle()
	if wb == nil || app.ensureWhiteboardHandle() != wb {
		t.Fatal("ensureWhiteboardHandle must lazily allocate and reuse a single handle")
	}
}

func TestPhaseC3EmbeddedWBsAndNoteEditorsLRUEviction(t *testing.T) {
	st := state.New(state.Deps{})
	defer st.Close()
	app := NewApp(st)
	defer app.Close()

	wbStubs := make(map[string]*stubWhiteboardHandle, embeddedWBsCap+1)
	presentDuringAsyncFlush := false
	for i := 1; i <= embeddedWBsCap; i++ {
		id := fmt.Sprintf("wb-%d", i)
		stub := &stubWhiteboardHandle{}
		if id == "wb-2" {
			stub.onAsync = func() {
				app.mu.Lock()
				_, presentDuringAsyncFlush = app.embeddedWBs["wb-2"]
				app.mu.Unlock()
			}
		}
		wbStubs[id] = stub
		app.putEmbeddedWB(id, stub)
	}
	// Promote wb-1 to most-recently-used so wb-2 is the eviction target.
	if got := app.getOrCreateEmbeddedWB("wb-1"); got != wbStubs["wb-1"] {
		t.Fatal("expected getOrCreateEmbeddedWB hit for wb-1")
	}
	wb9 := &stubWhiteboardHandle{}
	wbStubs["wb-9"] = wb9
	app.putEmbeddedWB("wb-9", wb9)

	if len(app.embeddedWBs) != embeddedWBsCap {
		t.Fatalf("len(embeddedWBs) = %d, want %d", len(app.embeddedWBs), embeddedWBsCap)
	}
	if _, exists := app.embeddedWBs["wb-2"]; exists {
		t.Fatal("expected LRU entry wb-2 to be evicted")
	}
	if _, exists := app.embeddedWBs["wb-1"]; !exists {
		t.Fatal("expected recently touched entry wb-1 to remain cached")
	}
	if got := wbStubs["wb-2"].flushAsync.Load(); got != 1 {
		t.Fatalf("evicted wb-2 FlushSaveAsync count = %d, want 1", got)
	}
	if got := wbStubs["wb-2"].flushSync.Load(); got != 0 {
		t.Fatalf("evicted wb-2 FlushSave count = %d, want 0", got)
	}
	if !presentDuringAsyncFlush {
		t.Fatal("expected FlushSaveAsync to run before deleting evicted wb-2 from embeddedWBs")
	}

	edStubs := make(map[string]*stubBlockEditorHandle, wbNoteEditorsCap+1)
	for i := 1; i <= wbNoteEditorsCap; i++ {
		id := fmt.Sprintf("note-%d", i)
		stub := &stubBlockEditorHandle{}
		edStubs[id] = stub
		app.putWBNoteEditor(id, stub)
	}
	// Promote note-1 to MRU so note-2 is evicted.
	if got := app.getOrCreateWBNoteEditor("note-1"); got != edStubs["note-1"] {
		t.Fatal("expected getOrCreateWBNoteEditor hit for note-1")
	}
	n13 := &stubBlockEditorHandle{}
	edStubs["note-13"] = n13
	app.putWBNoteEditor("note-13", n13)

	if len(app.wbNoteEditors) != wbNoteEditorsCap {
		t.Fatalf("len(wbNoteEditors) = %d, want %d", len(app.wbNoteEditors), wbNoteEditorsCap)
	}
	if _, exists := app.wbNoteEditors["note-2"]; exists {
		t.Fatal("expected LRU entry note-2 to be evicted from wbNoteEditors")
	}
	if _, exists := app.wbNoteEditors["note-1"]; !exists {
		t.Fatal("expected recently touched note-1 to remain cached in wbNoteEditors")
	}
	if got := edStubs["note-2"].flushes.Load(); got != 1 {
		t.Fatalf("evicted note-2 Flush count = %d, want 1", got)
	}

	// closeWhiteboardModal uses FlushSaveAsync (not blocking FlushSave).
	modalStub := &stubWhiteboardHandle{}
	app.wbModalOpen = true
	app.wbModalID = "wb-9"
	app.wbModalTitle = "Canvas"
	app.wbModalHandle = modalStub
	app.closeWhiteboardModal()
	if modalStub.flushAsync.Load() != 1 || modalStub.flushSync.Load() != 0 {
		t.Fatalf("closeWhiteboardModal flush counts async=%d sync=%d, want async=1 sync=0",
			modalStub.flushAsync.Load(), modalStub.flushSync.Load())
	}
	if _, exists := app.embeddedWBs["wb-9"]; exists {
		t.Fatal("expected closeWhiteboardModal to drop embeddedWBs entry for closed modal")
	}

	app.clearNavAndEmbedCaches()
	if len(app.embeddedWBs) != 0 || len(app.embeddedWBOrder) != 0 {
		t.Fatalf("expected embeddedWBs and order cleared, got map=%d order=%d", len(app.embeddedWBs), len(app.embeddedWBOrder))
	}
	if len(app.wbNoteEditors) != 0 || len(app.wbNoteEditorOrder) != 0 {
		t.Fatalf("expected wbNoteEditors and order cleared, got map=%d order=%d", len(app.wbNoteEditors), len(app.wbNoteEditorOrder))
	}
}

func TestPhaseC3WhiteboardThumbCacheInvalidationPrefixes(t *testing.T) {
	st := state.New(state.Deps{})
	defer st.Close()
	app := NewApp(st)
	defer app.Close()

	app.mu.Lock()
	app.wbThumbCache["v:wb-1:1001:L"] = &ui.SVG{}
	app.wbThumbCache["v:wb-1:1001:D"] = &ui.SVG{}
	app.wbThumbCache["wb-1:L:deadbeef"] = &ui.SVG{}
	app.wbThumbCache["v:wb-10:1001:L"] = &ui.SVG{}
	app.wbThumbCache["wb-10:D:cafebabe"] = &ui.SVG{}
	app.wbThumbFailed["v:wb-1:1002:L"] = true
	app.wbThumbFailed["wb-1:D:1234"] = true
	app.wbThumbFailed["v:wb-10:1002:D"] = true
	app.wbThumbFailed["wb-other:L:5678"] = true
	app.mu.Unlock()

	app.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "whiteboard", ID: "wb-1", Action: "upsert"})

	app.mu.Lock()
	defer app.mu.Unlock()
	for _, removed := range []string{"v:wb-1:1001:L", "v:wb-1:1001:D", "wb-1:L:deadbeef"} {
		if _, exists := app.wbThumbCache[removed]; exists {
			t.Fatalf("expected wbThumbCache[%q] invalidated", removed)
		}
	}
	for _, removed := range []string{"v:wb-1:1002:L", "wb-1:D:1234"} {
		if app.wbThumbFailed[removed] {
			t.Fatalf("expected wbThumbFailed[%q] invalidated", removed)
		}
	}
	for _, kept := range []string{"v:wb-10:1001:L", "wb-10:D:cafebabe"} {
		if _, exists := app.wbThumbCache[kept]; !exists {
			t.Fatalf("expected unrelated wbThumbCache[%q] preserved", kept)
		}
	}
	for _, kept := range []string{"v:wb-10:1002:D", "wb-other:L:5678"} {
		if !app.wbThumbFailed[kept] {
			t.Fatalf("expected unrelated wbThumbFailed[%q] preserved", kept)
		}
	}
}

func TestPhaseC3CloseClearsAuxMapsAndSearchCache(t *testing.T) {
	st := state.New(state.Deps{})
	defer st.Close()
	app := NewApp(st)

	_ = app.commentsExtra()
	app.recordFailedSwitchSave(pendingSwitchSave{seq: 1, noteID: "n1", title: "Draft"})
	tplFlushPendingMu.Lock()
	tplFlushPendingMap[app] = true
	tplFlushPendingMu.Unlock()
	_ = app.noteHooks()
	app.searchOpen = true
	app.searchCacheValid = true
	app.searchCacheItems = []searchItem{{key: "doc-note-1", title: "Hello"}}
	app.hasFrameSnap = true
	app.frameSnap = state.WorkspaceSnapshot{Version: 42}

	app.closeCommandSearch()
	if app.searchOpen || app.searchCacheValid || app.searchCacheItems != nil {
		t.Fatalf("closeCommandSearch did not clear search cache (open=%v valid=%v items=%v)",
			app.searchOpen, app.searchCacheValid, app.searchCacheItems)
	}

	app.searchCacheValid = true
	app.searchCacheItems = []searchItem{{key: "doc-note-2", title: "World"}}
	app.Close()

	commentsExtraMu.Lock()
	_, hasComments := commentsExtraMap[app]
	commentsExtraMu.Unlock()
	if hasComments {
		t.Fatal("expected commentsExtraMap entry deleted in App.Close()")
	}

	failedSwitchSavesMu.Lock()
	_, hasFailed := failedSwitchSavesMap[app]
	failedSwitchSavesMu.Unlock()
	if hasFailed {
		t.Fatal("expected failedSwitchSavesMap entry deleted in App.Close()")
	}

	tplFlushPendingMu.Lock()
	_, hasTpl := tplFlushPendingMap[app]
	tplFlushPendingMu.Unlock()
	if hasTpl {
		t.Fatal("expected tplFlushPendingMap entry deleted in App.Close()")
	}

	noteViewHooksMu.Lock()
	_, hasHooks := noteViewHookMap[app]
	noteViewHooksMu.Unlock()
	if hasHooks {
		t.Fatal("expected noteViewHookMap entry deleted in App.Close()")
	}

	if app.searchCacheValid || app.searchCacheItems != nil || app.hasFrameSnap {
		t.Fatalf("expected search cache and frameSnap cleared in App.Close() (valid=%v items=%v hasFrame=%v)",
			app.searchCacheValid, app.searchCacheItems, app.hasFrameSnap)
	}
}

func TestPhaseC3NoteDetailCacheLRUAndBlobStatusBounds(t *testing.T) {
	var cache noteDetailLRU
	folderA := "folder-a"
	for i := 1; i <= noteDetailCacheCap; i++ {
		id := fmt.Sprintf("n-%d", i)
		cache.put(&noteops.NoteDetail{
			NoteSummary: noteops.NoteSummary{
				ID:        id,
				FolderID:  &folderA,
				Title:     "Title " + id,
				Tags:      []string{"t1"},
				UpdatedAt: int64(1000 + i),
			},
			ContentJSON: json.RawMessage(`{"type":"doc"}`),
			BlobHashes:  []string{"sha-1"},
			Properties: map[string]any{
				"multi": []string{"a", "b"},
			},
			Backlinks: []noteops.BacklinkItem{{NoteID: "src-1"}},
		}, false)
	}
	if cache.len() != noteDetailCacheCap {
		t.Fatalf("cache.len() = %d, want %d", cache.len(), noteDetailCacheCap)
	}

	// Reading n-1 promotes it to MRU and returns a defensive copy.
	got, ok := cache.get("n-1", 1001, false)
	if !ok || got == nil {
		t.Fatal("expected cache hit for n-1")
	}
	if _, okMD := cache.get("n-1", 1001, true); okMD {
		t.Fatal("expected cache miss when requireMarkdown=true for skip-markdown entry")
	}
	got.Tags[0] = "mutated"
	got.ContentJSON[0] = 'X'
	got.BlobHashes[0] = "mutated"
	got.Properties["multi"].([]string)[0] = "mutated"
	got.Backlinks[0].NoteID = "mutated"

	again, ok := cache.get("n-1", 1001, false)
	if !ok {
		t.Fatal("expected second cache hit for n-1")
	}
	if again.Tags[0] != "t1" || string(again.ContentJSON) != `{"type":"doc"}` ||
		again.BlobHashes[0] != "sha-1" || again.Properties["multi"].([]string)[0] != "a" ||
		again.Backlinks[0].NoteID != "src-1" {
		t.Fatalf("cached NoteDetail was mutated via caller copy: %+v", again)
	}

	// Inserting a 13th distinct note evicts n-2 (LRU) while keeping promoted n-1.
	cache.put(&noteops.NoteDetail{
		NoteSummary: noteops.NoteSummary{ID: "n-13", Title: "Title n-13", UpdatedAt: 1013},
	}, true)
	if cache.len() != noteDetailCacheCap {
		t.Fatalf("cache.len() after eviction = %d, want %d", cache.len(), noteDetailCacheCap)
	}
	if _, ok := cache.get("n-2", 1002, false); ok {
		t.Fatal("expected LRU entry n-2 evicted")
	}
	if _, ok := cache.get("n-1", 1001, false); !ok {
		t.Fatal("expected promoted entry n-1 preserved")
	}
	if _, ok := cache.getMatching(noteops.NoteSummary{ID: "n-13", Title: "Title n-13", UpdatedAt: 1013}, true); !ok {
		t.Fatal("expected getMatching hit for n-13 with matching summary")
	}
	if _, ok := cache.getMatching(noteops.NoteSummary{ID: "n-13", Title: "Changed", UpdatedAt: 1013}, false); ok {
		t.Fatal("expected getMatching miss when title differs")
	}
	if _, ok := cache.getMatching(noteops.NoteSummary{ID: "n-13", Title: "Title n-13", UpdatedAt: 9999}, false); ok {
		t.Fatal("expected getMatching miss when UpdatedAt differs")
	}
	cache.delete("n-13")
	if _, ok := cache.get("n-13", 1013, false); ok {
		t.Fatal("expected n-13 removed after delete")
	}

	// Verify blobChecked and blobFailed stay strictly bounded at noteBlobStatusCacheCap (1024)
	// and are cleared on workspace/sync broker events.
	st := state.New(state.Deps{})
	defer st.Close()
	app := NewApp(st)
	defer app.Close()
	hooks := app.noteHooks()
	noteViewHooksMu.Lock()
	for i := 0; i < noteBlobStatusCacheCap+176; i++ {
		sha := fmt.Sprintf("sha-%04d", i)
		markBoundedBlobSet(hooks.blobChecked, &hooks.blobCheckedOrder, sha, noteBlobStatusCacheCap)
		markBoundedBlobSet(hooks.blobFailed, &hooks.blobFailedOrder, sha, noteBlobStatusCacheCap)
	}
	checkedLen := len(hooks.blobChecked)
	failedLen := len(hooks.blobFailed)
	hasOldest := hooks.blobChecked["sha-0000"] || hooks.blobFailed["sha-0000"]
	hasNewest := hooks.blobChecked[fmt.Sprintf("sha-%04d", noteBlobStatusCacheCap+175)] &&
		hooks.blobFailed[fmt.Sprintf("sha-%04d", noteBlobStatusCacheCap+175)]
	noteViewHooksMu.Unlock()

	if checkedLen != noteBlobStatusCacheCap || failedLen != noteBlobStatusCacheCap {
		t.Fatalf("blob status cache lengths checked=%d failed=%d, want %d", checkedLen, failedLen, noteBlobStatusCacheCap)
	}
	if hasOldest || !hasNewest {
		t.Fatalf("expected oldest blob status evicted and newest retained (hasOldest=%v hasNewest=%v)", hasOldest, hasNewest)
	}

	app.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "workspace", Action: "sync"})
	noteViewHooksMu.Lock()
	afterChecked := len(hooks.blobChecked)
	afterFailed := len(hooks.blobFailed)
	noteViewHooksMu.Unlock()
	if afterChecked != 0 || afterFailed != 0 {
		t.Fatalf("expected workspace/sync to clear blob status caches, got checked=%d failed=%d", afterChecked, afterFailed)
	}
}

func TestPhaseC3SearchHeadingLRUAndTop40Parity(t *testing.T) {
	var lru searchHeadingLRU
	for i := 1; i <= searchHeadingCacheCap; i++ {
		lru.put(fmt.Sprintf("note-%d", i), 5000, []tiptap.HeadingItem{
			{Level: 2, Text: fmt.Sprintf("  Heading %d  ", i)},
		})
	}
	if lru.len() != searchHeadingCacheCap {
		t.Fatalf("searchHeadingLRU.len() = %d, want %d", lru.len(), searchHeadingCacheCap)
	}
	hs, ok := lru.get("note-1", 5000)
	if !ok || len(hs) != 1 || hs[0].Text != "Heading 1" {
		t.Fatalf("expected normalized heading hit for note-1, got ok=%v hs=%+v", ok, hs)
	}
	lru.put("note-129", 5000, []tiptap.HeadingItem{{Level: 1, Text: "New"}})
	if lru.len() != searchHeadingCacheCap {
		t.Fatalf("searchHeadingLRU.len() after eviction = %d, want %d", lru.len(), searchHeadingCacheCap)
	}
	if _, ok := lru.get("note-2", 5000); ok {
		t.Fatal("expected LRU entry note-2 evicted at cap 128")
	}
	if _, ok := lru.get("note-1", 5000); !ok {
		t.Fatal("expected promoted entry note-1 retained")
	}
	if _, ok := lru.get("note-1", 5001); ok {
		t.Fatal("expected miss for note-1 with newer updatedAt")
	}
	lru.invalidateNote("note-1")
	if _, ok := lru.get("note-1", 5000); ok {
		t.Fatal("expected note-1 removed after invalidateNote")
	}
	lru.clear()
	if lru.len() != 0 {
		t.Fatalf("expected empty searchHeadingLRU after clear, got %d", lru.len())
	}

	// Top-40 heap selector must match sort.SliceStable + [:40] identically across ties.
	const total = 500
	candidates := make([]scoredSearchDoc, total)
	sel := newTopKSelector(maxSearchDocItems, scoredSearchDocBetter)
	for i := 0; i < total; i++ {
		doc := scoredSearchDoc{
			id:        fmt.Sprintf("doc-%03d", i),
			score:     (i * 37) % 17 * 10,
			updatedAt: int64(10_000 + (i*13)%11),
			order:     i,
		}
		candidates[i] = doc
		sel.push(doc)
	}
	if !sel.overflow {
		t.Fatal("expected overflow=true for 500 candidates into cap 40")
	}
	got := sel.sorted()
	want := append([]scoredSearchDoc(nil), candidates...)
	sort.SliceStable(want, func(i, j int) bool {
		if want[i].score != want[j].score {
			return want[i].score > want[j].score
		}
		return want[i].updatedAt > want[j].updatedAt
	})
	want = want[:maxSearchDocItems]
	if !slices.Equal(got, want) {
		t.Fatalf("top-40 selection diverged from stable sort:\ngot  first3=%+v last3=%+v\nwant first3=%+v last3=%+v",
			got[:3], got[len(got)-3:], want[:3], want[len(want)-3:])
	}
}

func TestPhaseC3NoteDetailCacheIntegrationAndAsyncSearchDebounce(t *testing.T) {
	ctx := context.Background()
	env := newMinimalShellEnv(t, true)

	docJSON := json.RawMessage(`{"type":"doc","content":[{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"UniqueAsyncHeading7741"}]},{"type":"paragraph","content":[{"type":"text","text":"Body text for cache roundtrip"}]}]}`)
	n1, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Alpha Cached Note",
		ContentJSON: docJSON,
	})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	n2, err := env.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Beta Cached Note",
	})
	if err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}
	if err := env.st.Refresh(ctx); err != nil {
		t.Fatalf("st.Refresh: %v", err)
	}

	env.app.OpenNote(n1.ID)
	if env.app.noteDetailCache.len() != 1 {
		t.Fatalf("expected n1 populated in noteDetailCache, got len=%d", env.app.noteDetailCache.len())
	}
	// Zero-comment fast path populates activeNoteCommentsID cleanly with empty thread slice.
	env.app.mu.Lock()
	cmID := env.app.activeNoteCommentsID
	cmLen := len(env.app.activeNoteComments)
	env.app.mu.Unlock()
	if cmID != n1.ID || cmLen != 0 {
		t.Fatalf("expected zero-comment fast path for %s, got id=%q len=%d", n1.ID, cmID, cmLen)
	}

	// Switch to n2 and back to n1 -> both entries warm in LRU and n1 stays cached.
	env.app.OpenNote(n2.ID)
	env.app.OpenNote(n1.ID)
	if env.app.noteDetailCache.len() != 2 {
		t.Fatalf("expected 2 cached notes in noteDetailCache, got %d", env.app.noteDetailCache.len())
	}

	// Broker note change event invalidates cached entry for n1.
	env.app.onWorkspaceChangeEvent(model.ChangeEvent{Entity: "note", ID: n1.ID, Action: "upsert"})
	if _, ok := env.app.noteDetailCache.get(n1.ID, n1.UpdatedAt, false); ok {
		t.Fatal("expected noteDetailCache entry invalidated on note broker event")
	}

	// Async debounced search resolves heading match off the UI thread after searchAsyncDebounce.
	snap := env.st.Snapshot()
	key := searchAsyncKey{
		query:    "UniqueAsyncHeading7741",
		snapVer:  snap.Version,
		notesVer: snap.NotesVer,
		activeID: n1.ID,
	}
	env.app.scheduleAsyncSearch(key, snap, nil)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if res, _, ok, _ := env.app.lookupAsyncSearch(key); ok && res != nil {
			found := false
			for _, h := range res.headings {
				if h.text == "UniqueAsyncHeading7741" && h.noteID == n1.ID {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected async heading hit UniqueAsyncHeading7741, got %+v", res.headings)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for debounced async search worker")
}

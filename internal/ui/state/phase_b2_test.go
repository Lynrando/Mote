package state

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func setupPhaseB2Stack(t *testing.T) (string, *noteops.Service, *blob.Service, *events.Broker, *config.DesktopSettingsStore) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dataDir
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("cfg.Finalize: %v", err)
	}
	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ls, err := local.New(cfg.DataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(store, broker)
	settings := config.NewDesktopSettingsStore(cfg)
	return dataDir, ops, blobSvc, broker, settings
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestAssignDomainVersionsSelectivityAndMapReuse(t *testing.T) {
	db1, db2 := "db-1", "db-2"
	base := WorkspaceSnapshot{
		Version:     1,
		Notes:       []noteops.NoteSummary{{ID: "n1", DatabaseID: &db1, Title: "One", UpdatedAt: 10}},
		Folders:     []noteops.FolderInfo{{ID: "f1", Name: "Docs", UpdatedAt: 10}},
		Whiteboards: []model.WhiteboardSummary{{ID: "w1", Title: "Board", UpdatedAt: 10}},
		Databases:   []model.Database{{ID: db1, Name: "DB1", UpdatedAt: 10}, {ID: db2, Name: "DB2", UpdatedAt: 10}},
		Properties: []model.PropertyDefinition{
			{ID: "p1", DatabaseID: &db1, Name: "Status", Type: "select", UpdatedAt: 10},
			{ID: "p2", DatabaseID: &db2, Name: "Score", Type: "number", UpdatedAt: 10},
		},
		PropertyValues: []model.NotePropertyValue{
			{NoteID: "n1", PropertyID: "p1", ValueType: "text", ValueJSON: `"todo"`, UpdatedAt: 10},
		},
		Views: []model.View{
			{ID: "v1", DatabaseID: &db1, Name: "Table", ViewType: "table", UpdatedAt: 10},
			{ID: "v2", DatabaseID: &db2, Name: "Grid", ViewType: "table", UpdatedAt: 10},
		},
		Templates: []model.Template{
			{ID: "t1", DatabaseID: &db1, Name: "Task", UpdatedAt: 10},
		},
		Tags:            []noteops.TagInfo{{ID: "tag1", Label: "go", Count: 1}},
		DesktopSettings: config.DefaultDesktopSettings(),
		WorkspacePrefs:  map[string]model.WorkspacePref{"k": {Key: "k", ValueJSON: "1"}},
	}

	// Initial snapshot (prev.Version == 0) initializes every counter and per-DB map to next.Version.
	assignDomainVersions(&WorkspaceSnapshot{}, &base, false)
	if base.NotesVer != 1 || base.FoldersVer != 1 || base.WhiteboardsVer != 1 ||
		base.DatabasesVer != 1 || base.PropsVer != 1 || base.TagsVer != 1 || base.SettingsVer != 1 {
		t.Fatalf("expected all initial domain versions = 1, got %+v", base)
	}
	if base.PropsVerByDB[db1] != 1 || base.PropsVerByDB[db2] != 1 {
		t.Fatalf("unexpected initial PropsVerByDB: %v", base.PropsVerByDB)
	}
	if base.SchemaVerByDB[db1] != 1 || base.SchemaVerByDB[db2] != 1 {
		t.Fatalf("unexpected initial SchemaVerByDB: %v", base.SchemaVerByDB)
	}

	// Unchanged refresh reuses exact counters and map pointers.
	same := base
	same.Version = 2
	assignDomainVersions(&base, &same, false)
	if same.NotesVer != 1 || same.FoldersVer != 1 || same.WhiteboardsVer != 1 ||
		same.DatabasesVer != 1 || same.PropsVer != 1 || same.TagsVer != 1 || same.SettingsVer != 1 {
		t.Fatalf("unchanged snapshot bumped domain versions: %+v", same)
	}
	if reflect.ValueOf(same.PropsVerByDB).Pointer() != reflect.ValueOf(base.PropsVerByDB).Pointer() {
		t.Fatal("expected PropsVerByDB map pointer to be reused when unchanged")
	}
	if reflect.ValueOf(same.SchemaVerByDB).Pointer() != reflect.ValueOf(base.SchemaVerByDB).Pointer() {
		t.Fatal("expected SchemaVerByDB map pointer to be reused when unchanged")
	}

	// Mutating only a note in Notes bumps only NotesVer.
	noteChanged := base
	noteChanged.Version = 3
	noteChanged.Notes = []noteops.NoteSummary{{ID: "n1", DatabaseID: &db1, Title: "One Edited", UpdatedAt: 20}}
	assignDomainVersions(&base, &noteChanged, false)
	if noteChanged.NotesVer != 3 {
		t.Fatalf("NotesVer = %d, want 3", noteChanged.NotesVer)
	}
	if noteChanged.FoldersVer != 1 || noteChanged.WhiteboardsVer != 1 || noteChanged.DatabasesVer != 1 ||
		noteChanged.PropsVer != 1 || noteChanged.TagsVer != 1 || noteChanged.SettingsVer != 1 {
		t.Fatalf("note edit unexpectedly bumped unrelated domain versions: %+v", noteChanged)
	}

	// Mutating a PropertyValue for db1 clones PropsVerByDB and bumps only db1.
	propChanged := base
	propChanged.Version = 4
	propChanged.PropertyValues = []model.NotePropertyValue{
		{NoteID: "n1", PropertyID: "p1", ValueType: "text", ValueJSON: `"done"`, UpdatedAt: 30},
	}
	assignDomainVersions(&base, &propChanged, false)
	if propChanged.PropsVer != 4 || propChanged.PropsVerByDB[db1] != 4 || propChanged.PropsVerByDB[db2] != 1 {
		t.Fatalf("unexpected PropsVer / PropsVerByDB: ver=%d map=%v", propChanged.PropsVer, propChanged.PropsVerByDB)
	}
	if base.PropsVerByDB[db1] != 1 {
		t.Fatal("assignDomainVersions mutated prev.PropsVerByDB in place")
	}
	if propChanged.NotesVer != 1 || reflect.ValueOf(propChanged.SchemaVerByDB).Pointer() != reflect.ValueOf(base.SchemaVerByDB).Pointer() {
		t.Fatal("property value change unexpectedly touched NotesVer or SchemaVerByDB")
	}

	// Mutating a View scoped to db2 bumps only SchemaVerByDB[db2].
	schemaChanged := base
	schemaChanged.Version = 5
	schemaChanged.Views = []model.View{
		base.Views[0],
		{ID: "v2", DatabaseID: &db2, Name: "Board", ViewType: "kanban", UpdatedAt: 40},
	}
	assignDomainVersions(&base, &schemaChanged, false)
	if schemaChanged.SchemaVerByDB[db2] != 5 || schemaChanged.SchemaVerByDB[db1] != 1 {
		t.Fatalf("unexpected SchemaVerByDB: %v", schemaChanged.SchemaVerByDB)
	}
	if base.SchemaVerByDB[db2] != 1 {
		t.Fatal("assignDomainVersions mutated prev.SchemaVerByDB in place")
	}

	// IncludesHidden toggle forces every domain version to next.Version.
	hiddenFlip := base
	hiddenFlip.Version = 6
	hiddenFlip.IncludesHidden = true
	assignDomainVersions(&base, &hiddenFlip, false)
	if hiddenFlip.NotesVer != 6 || hiddenFlip.FoldersVer != 6 || hiddenFlip.WhiteboardsVer != 6 ||
		hiddenFlip.DatabasesVer != 6 || hiddenFlip.PropsVer != 6 || hiddenFlip.TagsVer != 6 ||
		hiddenFlip.SettingsVer != 6 || hiddenFlip.PropsVerByDB[db1] != 6 || hiddenFlip.SchemaVerByDB[db2] != 6 {
		t.Fatalf("IncludesHidden change did not bump all domain versions: %+v", hiddenFlip)
	}
}

func TestRefreshSingleFlightAndStaleSequenceDiscard(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupPhaseB2Stack(t)

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "v1"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	st := New(Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      discardLogger(),
	})
	defer st.Close()

	// 1. Concurrent Refresh calls sharing startSeq coalesce onto one GetWorkspace execution.
	entered := make(chan uint64, 4)
	release := make(chan struct{})
	var calls atomic.Int32
	st.mu.Lock()
	st.beforeGetWorkspace = func(seq uint64) {
		calls.Add(1)
		entered <- seq
		<-release
	}
	st.mu.Unlock()

	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = st.Refresh(ctx)
		}(i)
		if i == 0 {
			<-entered
		}
	}
	// Briefly let goroutines 1 and 2 park on flight.done before releasing leader.
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()

	for i, e := range errs {
		if e != nil {
			t.Fatalf("Refresh[%d] returned error: %v", i, e)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 3 concurrent Refresh calls at equal broker seq to execute 1 GetWorkspace, got %d", got)
	}

	// 2. Stale older flight completing after a newer sequence flight is discarded (no ABA overwrite).
	staleSeq := broker.Seq()
	staleEntered := make(chan struct{})
	staleRelease := make(chan struct{})
	st.mu.Lock()
	st.beforeGetWorkspace = func(seq uint64) {
		if seq == staleSeq {
			close(staleEntered)
			<-staleRelease
		}
	}
	st.mu.Unlock()

	staleDone := make(chan error, 1)
	go func() {
		staleDone <- st.Refresh(ctx)
	}()
	<-staleEntered

	newTitle := "v2-newer"
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &newTitle}); err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}
	if broker.Seq() <= staleSeq {
		t.Fatalf("expected broker seq to advance past %d, got %d", staleSeq, broker.Seq())
	}

	// Run newer Refresh to completion while stale flight is still paused.
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("newer Refresh: %v", err)
	}
	verAfterNew := st.SnapshotVersion()
	if got, ok := st.FindNote(note.ID); !ok || got.Title != newTitle {
		t.Fatalf("expected newer title %q, got %+v ok=%v", newTitle, got, ok)
	}
	if st.Snapshot().Loading {
		t.Fatal("expected Loading=false after newer superseding flight committed")
	}

	// Release the older paused Refresh; it must be discarded without reverting snapshot or bumping Version.
	close(staleRelease)
	if err := <-staleDone; err != nil {
		t.Fatalf("stale Refresh returned error: %v", err)
	}
	if gotVer := st.SnapshotVersion(); gotVer != verAfterNew {
		t.Fatalf("stale Refresh bumped SnapshotVersion from %d to %d", verAfterNew, gotVer)
	}
	if got, ok := st.FindNote(note.ID); !ok || got.Title != newTitle {
		t.Fatalf("stale Refresh overwrote note title with %q, want %q", got.Title, newTitle)
	}
}

func TestRefreshLoopSkipsWhenBrokerSeqAlreadySynced(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupPhaseB2Stack(t)

	note, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Initial"})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	st := New(Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      discardLogger(),
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("initial Refresh: %v", err)
	}
	st.Start(ctx)
	defer st.Close()

	var getCalls atomic.Int32
	st.mu.Lock()
	st.beforeGetWorkspace = func(uint64) { getCalls.Add(1) }
	st.mu.Unlock()

	updated := "Direct Synced"
	if _, err := ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &updated}); err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}
	// Immediate direct Refresh captures broker seq K produced by UpdateNote.
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("direct Refresh: %v", err)
	}
	verAfterDirect := st.SnapshotVersion()
	if got := getCalls.Load(); got != 1 {
		t.Fatalf("expected 1 GetWorkspace call from direct Refresh, got %d", got)
	}

	// Wait comfortably beyond refreshCoalesceWindow (40ms): broker wakeup for seq K must be skipped.
	time.Sleep(130 * time.Millisecond)
	if got := getCalls.Load(); got != 1 {
		t.Fatalf("expected refreshLoop to skip redundant reload for synced broker seq, total calls=%d", got)
	}
	if gotVer := st.SnapshotVersion(); gotVer != verAfterDirect {
		t.Fatalf("SnapshotVersion changed from %d to %d despite synced broker seq", verAfterDirect, gotVer)
	}

	// Explicit ForceRefreshAsync / RefreshAsync still forces a reload when broker seq hasn't moved.
	st.ForceRefreshAsync()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if getCalls.Load() >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if getCalls.Load() < 2 {
		t.Fatal("expected ForceRefreshAsync to run even when broker seq matched lastRefreshBrokerSeq")
	}
}

func TestPatchNoteSummaryRemoveAndPropertyValuesSeq(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupPhaseB2Stack(t)

	db1, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "Tasks"})
	if err != nil {
		t.Fatalf("CreateCollection db1: %v", err)
	}
	db2, err := ops.CreateCollection(ctx, noteops.CreateCollectionInput{Name: "NotesDB"})
	if err != nil {
		t.Fatalf("CreateCollection db2: %v", err)
	}
	n1, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "First", DatabaseID: &db1.ID})
	if err != nil {
		t.Fatalf("CreateNote n1: %v", err)
	}
	n2, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Second", DatabaseID: &db2.ID})
	if err != nil {
		t.Fatalf("CreateNote n2: %v", err)
	}

	st := New(Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      discardLogger(),
	})
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	st.Start(ctx)
	defer st.Close()

	var scopedMu sync.Mutex
	var scopedEvents []invalidateEntry
	var legacyCount atomic.Int32
	unsubScoped := st.AddScopedInvalidateListener(func(scope InvalidateScope, targetID string) {
		scopedMu.Lock()
		scopedEvents = append(scopedEvents, invalidateEntry{scope: scope, targetID: targetID})
		scopedMu.Unlock()
	})
	defer unsubScoped()
	unsubLegacy := st.AddInvalidateListener(func() { legacyCount.Add(1) })
	defer unsubLegacy()

	before := st.Snapshot()
	baseSeq := st.lastRefreshSeq()
	origOrder := make([]string, len(before.Notes))
	for i, n := range before.Notes {
		origOrder[i] = n.ID
	}

	target, ok := st.FindNote(n1.ID)
	if !ok {
		t.Fatal("missing n1 in snapshot")
	}
	origTitle := target.Title
	target.Title = "First Patched"

	// Publish one broker event (baseSeq + 1) and patch with contiguous brokerSeq.
	broker.Publish(model.ChangeEvent{Entity: "note", ID: n1.ID, Action: "update"})
	st.PatchNoteSummary(target, baseSeq+1)

	after := st.Snapshot()
	if after.Version != before.Version+1 || after.NotesVer != after.Version {
		t.Fatalf("expected Version and NotesVer bumped to %d, got ver=%d notesVer=%d", before.Version+1, after.Version, after.NotesVer)
	}
	if after.TagsVer != before.TagsVer {
		t.Fatalf("expected TagsVer unchanged (%d), got %d", before.TagsVer, after.TagsVer)
	}
	if after.FoldersVer != before.FoldersVer || after.WhiteboardsVer != before.WhiteboardsVer ||
		after.DatabasesVer != before.DatabasesVer || after.PropsVer != before.PropsVer ||
		after.SettingsVer != before.SettingsVer {
		t.Fatalf("PatchNoteSummary bumped unrelated domain versions: before=%+v after=%+v", before, after)
	}
	if reflect.ValueOf(after.PropsVerByDB).Pointer() != reflect.ValueOf(before.PropsVerByDB).Pointer() {
		t.Fatal("PatchNoteSummary should reuse PropsVerByDB pointer")
	}
	if reflect.ValueOf(after.SchemaVerByDB).Pointer() != reflect.ValueOf(before.SchemaVerByDB).Pointer() {
		t.Fatal("PatchNoteSummary should reuse SchemaVerByDB pointer")
	}
	// Copy-on-write isolation & slice order preserved.
	for i, n := range after.Notes {
		if n.ID != origOrder[i] {
			t.Fatalf("slice order changed at %d: got %s want %s", i, n.ID, origOrder[i])
		}
		if n.ID == n1.ID && before.Notes[i].Title != origTitle {
			t.Fatalf("previous snapshot Notes slice mutated in place to %q", before.Notes[i].Title)
		}
	}
	if got := st.lastRefreshSeq(); got != baseSeq+1 {
		t.Fatalf("contiguous brokerSeq did not advance lastRefreshBrokerSeq: got %d want %d", got, baseSeq+1)
	}
	if got := legacyCount.Load(); got != 1 {
		t.Fatalf("expected legacy listener invoked once for PatchNoteSummary, got %d", got)
	}
	scopedMu.Lock()
	wantEvents := []invalidateEntry{
		{scope: InvalidateMain, targetID: n1.ID},
		{scope: InvalidateQuickNote, targetID: n1.ID},
		{scope: InvalidateNote, targetID: n1.ID},
	}
	if !reflect.DeepEqual(scopedEvents, wantEvents) {
		t.Fatalf("scopedEvents = %+v, want %+v", scopedEvents, wantEvents)
	}
	scopedMu.Unlock()

	// Wait past coalesce window: refreshLoop must NOT run because watermark advanced to baseSeq+1.
	time.Sleep(100 * time.Millisecond)
	if gotVer := st.SnapshotVersion(); gotVer != after.Version {
		t.Fatalf("refreshLoop triggered redundant refresh after contiguous PatchNoteSummary: got ver=%d want %d", gotVer, after.Version)
	}

	// Non-contiguous brokerSeq (gap of +2) must NOT advance lastRefreshBrokerSeq; tag change bumps TagsVer.
	target.Tags = []string{"urgent"}
	st.PatchNoteSummary(target, baseSeq+3)
	afterTag := st.Snapshot()
	if afterTag.TagsVer != afterTag.Version {
		t.Fatalf("expected TagsVer bumped to %d when tags changed, got %d", afterTag.Version, afterTag.TagsVer)
	}
	if got := st.lastRefreshSeq(); got != baseSeq+1 {
		t.Fatalf("non-contiguous brokerSeq unexpectedly advanced lastRefreshBrokerSeq to %d (want %d)", got, baseSeq+1)
	}

	// PatchNotePropertyValuesSeq bumps PropsVer + affected DB only, preserving COW isolation and advancing contiguous seq.
	prevPropSnap := st.Snapshot()
	st.PatchNotePropertyValuesSeq([]model.NotePropertyValue{
		{NoteID: n1.ID, PropertyID: "custom-p", ValueType: "text", ValueJSON: `"ok"`, UpdatedAt: 99},
	}, baseSeq+2)
	afterPropSnap := st.Snapshot()
	if afterPropSnap.PropsVer != afterPropSnap.Version {
		t.Fatalf("PropsVer = %d, want %d", afterPropSnap.PropsVer, afterPropSnap.Version)
	}
	if afterPropSnap.PropsVerByDB[db1.ID] != afterPropSnap.Version {
		t.Fatalf("PropsVerByDB[db1] = %d, want %d", afterPropSnap.PropsVerByDB[db1.ID], afterPropSnap.Version)
	}
	if afterPropSnap.PropsVerByDB[db2.ID] != prevPropSnap.PropsVerByDB[db2.ID] {
		t.Fatalf("PropsVerByDB[db2] unexpectedly changed from %d to %d", prevPropSnap.PropsVerByDB[db2.ID], afterPropSnap.PropsVerByDB[db2.ID])
	}
	if prevPropSnap.PropsVerByDB[db1.ID] == afterPropSnap.PropsVerByDB[db1.ID] {
		t.Fatal("previous snapshot PropsVerByDB map was mutated in place")
	}
	if afterPropSnap.FoldersVer != prevPropSnap.FoldersVer ||
		afterPropSnap.WhiteboardsVer != prevPropSnap.WhiteboardsVer ||
		afterPropSnap.DatabasesVer != prevPropSnap.DatabasesVer {
		t.Fatal("PatchNotePropertyValuesSeq bumped unrelated domain versions")
	}
	if got := st.lastRefreshSeq(); got != baseSeq+2 {
		t.Fatalf("contiguous PatchNotePropertyValuesSeq lastRefreshSeq = %d, want %d", got, baseSeq+2)
	}

	// RemoveNoteLocal removes n1 (which has tags), updates noteIdx, keeps n2 and COW snapshot intact.
	beforeRemove := st.Snapshot()
	st.RemoveNoteLocal(n1.ID, baseSeq+3)
	afterRemove := st.Snapshot()
	if _, found := st.FindNote(n1.ID); found {
		t.Fatal("expected n1 removed from noteIdx")
	}
	if _, found := st.FindNote(n2.ID); !found {
		t.Fatal("expected n2 still resolvable via noteIdx")
	}
	if len(beforeRemove.Notes) != len(afterRemove.Notes)+1 {
		t.Fatalf("unexpected Notes lengths: before=%d after=%d", len(beforeRemove.Notes), len(afterRemove.Notes))
	}
	if afterRemove.NotesVer != afterRemove.Version || afterRemove.TagsVer != afterRemove.Version {
		t.Fatalf("expected NotesVer and TagsVer bumped on removing tagged note, got notes=%d tags=%d ver=%d",
			afterRemove.NotesVer, afterRemove.TagsVer, afterRemove.Version)
	}
	if afterRemove.FoldersVer != beforeRemove.FoldersVer || afterRemove.DatabasesVer != beforeRemove.DatabasesVer {
		t.Fatal("RemoveNoteLocal unexpectedly bumped unrelated domain versions")
	}
}

func TestInvalidateScopedCoalescedAndPrefsVersion(t *testing.T) {
	st := New(Deps{DataDir: t.TempDir(), Logger: discardLogger()})

	var mu sync.Mutex
	var got []invalidateEntry
	flushCh := make(chan struct{}, 8)
	var legacyCalls atomic.Int32

	unsubScoped := st.AddScopedInvalidateListener(func(scope InvalidateScope, targetID string) {
		mu.Lock()
		got = append(got, invalidateEntry{scope: scope, targetID: targetID})
		mu.Unlock()
	})
	defer unsubScoped()
	unsubLegacy := st.AddInvalidateListener(func() {
		legacyCalls.Add(1)
		select {
		case flushCh <- struct{}{}:
		default:
		}
	})
	defer unsubLegacy()

	// Synchronous scoped delivery + legacy parity.
	st.InvalidateScoped(InvalidateNote, "note-42")
	mu.Lock()
	if len(got) != 1 || got[0] != (invalidateEntry{scope: InvalidateNote, targetID: "note-42"}) {
		mu.Unlock()
		t.Fatalf("unexpected scoped event: %+v", got)
	}
	got = nil
	mu.Unlock()
	if legacyCalls.Load() != 1 {
		t.Fatalf("legacyCalls = %d, want 1", legacyCalls.Load())
	}

	// PrefsVersion increments only when prefs actually change and routes visual edits to InvalidateAppearance.
	v0 := st.PrefsVersion()
	curTheme := st.Prefs().ThemeMode
	if err := st.UpdatePrefs(func(p *UIPrefs) { p.ThemeMode = curTheme }); err != nil {
		t.Fatalf("noop UpdatePrefs: %v", err)
	}
	if st.PrefsVersion() != v0 {
		t.Fatalf("noop UpdatePrefs bumped PrefsVersion from %d to %d", v0, st.PrefsVersion())
	}
	if err := st.UpdatePrefs(func(p *UIPrefs) { p.ThemeMode = ThemeDark }); err != nil {
		t.Fatalf("theme UpdatePrefs: %v", err)
	}
	if st.PrefsVersion() != v0+1 {
		t.Fatalf("theme UpdatePrefs PrefsVersion = %d, want %d", st.PrefsVersion(), v0+1)
	}
	mu.Lock()
	if len(got) != 1 || got[0].scope != InvalidateAppearance {
		mu.Unlock()
		t.Fatalf("expected InvalidateAppearance on ThemeMode update, got %+v", got)
	}
	got = nil
	mu.Unlock()

	// Drain notification signals before testing coalesced burst.
	for len(flushCh) > 0 {
		<-flushCh
	}
	legacyBefore := legacyCalls.Load()

	// Burst of duplicate bitmap decodes with distinct SHAs + duplicate note targets -> merged single flush.
	for i := 0; i < 10; i++ {
		st.InvalidateCoalesced(InvalidateBitmap, fmt.Sprintf("sha-%d", i))
		st.InvalidateCoalesced(InvalidateNote, "n-a")
	}
	st.InvalidateCoalesced(InvalidateNote, "n-b")

	select {
	case <-flushCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for InvalidateCoalesced flush")
	}
	time.Sleep(35 * time.Millisecond)
	if delta := legacyCalls.Load() - legacyBefore; delta != 1 {
		t.Fatalf("expected burst coalesced into 1 legacy invalidation, got %d", delta)
	}
	mu.Lock()
	want := []invalidateEntry{
		{scope: InvalidateBitmap, targetID: ""},
		{scope: InvalidateNote, targetID: "n-a"},
		{scope: InvalidateNote, targetID: "n-b"},
	}
	if !reflect.DeepEqual(got, want) {
		mu.Unlock()
		t.Fatalf("coalesced entries = %+v, want %+v", got, want)
	}
	got = nil
	mu.Unlock()

	// Queueing right before Close() cancels the pending coalesce timer without post-close dispatch.
	legacyBeforeClose := legacyCalls.Load()
	st.InvalidateCoalesced(InvalidateBitmap, "sha-late")
	st.Close()
	time.Sleep(40 * time.Millisecond)
	if legacyCalls.Load() != legacyBeforeClose {
		t.Fatalf("expected Close() to suppress pending coalesced invalidation, got %d extra", legacyCalls.Load()-legacyBeforeClose)
	}
}

func TestWithHiddenIncludedMemoizesZeroAlloc(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupPhaseB2Stack(t)

	if _, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Visible"}); err != nil {
		t.Fatalf("CreateNote visible: %v", err)
	}
	hiddenNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{Title: "Secret"})
	if err != nil {
		t.Fatalf("CreateNote hidden: %v", err)
	}
	if _, err := ops.SetNoteHidden(ctx, hiddenNote.ID, true); err != nil {
		t.Fatalf("SetNoteHidden: %v", err)
	}

	st := New(Deps{
		DataDir:     dataDir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
		Logger:      discardLogger(),
	})
	defer st.Close()
	if err := st.Refresh(ctx); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	snap := st.Snapshot()
	if len(snap.Notes) != 1 || len(snap.HiddenNotes) != 1 {
		t.Fatalf("expected 1 visible and 1 hidden note, got visible=%d hidden=%d", len(snap.Notes), len(snap.HiddenNotes))
	}

	first := snap.WithHiddenIncluded()
	second := snap.WithHiddenIncluded()
	if !first.IncludesHidden || len(first.Notes) != 2 || len(second.Notes) != 2 {
		t.Fatalf("unexpected merged hidden snapshot: first=%d second=%d", len(first.Notes), len(second.Notes))
	}
	if &first.Notes[0] != &second.Notes[0] {
		t.Fatal("expected repeated WithHiddenIncluded() calls to reuse the exact merged Notes slice backing array")
	}
	allocs := testing.AllocsPerRun(100, func() {
		_ = snap.WithHiddenIncluded()
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocations on repeated WithHiddenIncluded() calls, got %v", allocs)
	}

	// Patching a visible note installs a fresh memoization slot so merged view reflects the edit.
	vis := snap.Notes[0]
	vis.Title = "Visible Updated"
	st.PatchNoteSummary(vis, 0)
	mergedAfterPatch := st.Snapshot().WithHiddenIncluded()
	if mergedAfterPatch.Notes[0].Title != "Visible Updated" || len(mergedAfterPatch.Notes) != 2 {
		t.Fatalf("stale WithHiddenIncluded cache after PatchNoteSummary: %+v", mergedAfterPatch.Notes)
	}
}

func TestExternalSSESuppressesSelfPrefPublish(t *testing.T) {
	ctx := context.Background()
	dataDir, ops, blobSvc, broker, settings := setupPhaseB2Stack(t)

	evCh := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-evCh:
				_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}))
	defer srv.Close()

	st := New(Deps{
		DataDir:        dataDir,
		NoteOps:        ops,
		BlobService:    blobSvc,
		Broker:         broker,
		Settings:       settings,
		ExternalSSEURL: srv.URL,
		Logger:         discardLogger(),
	})
	st.Start(ctx)
	defer st.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st.SnapshotVersion() >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	baseVer := st.SnapshotVersion()
	if baseVer == 0 {
		t.Fatal("timed out waiting for initial external SSE refresh")
	}

	seen := make(chan model.ChangeEvent, 2)
	unsub := st.SubscribeChanges(func(ev model.ChangeEvent) { seen <- ev })
	defer unsub()

	st.selfPrefPublishes.Store(1)
	evCh <- `{"entity":"workspace","id":"prefs","action":"upsert"}`
	select {
	case <-seen:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE workspace/prefs event")
	}
	time.Sleep(120 * time.Millisecond)
	if got := st.SnapshotVersion(); got != baseVer {
		t.Fatalf("expected self-published SSE workspace/prefs event not to refresh, ver=%d want %d", got, baseVer)
	}
}

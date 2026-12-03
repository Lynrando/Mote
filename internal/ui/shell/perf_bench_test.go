package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
	"github.com/Lynrando/Mote/internal/ui/state"
)

func seedLargePerfWorkspace(b *testing.B, noteCount, colRows int) (*App, *state.AppState, *noteops.Service, string, string, func()) {
	b.Helper()
	ctx := context.Background()
	dir := b.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = dir

	dbStore, err := sqlite.Open(ctx, filepath.Join(dir, "mote.db"))
	if err != nil {
		b.Fatalf("sqlite.Open: %v", err)
	}
	localStore, err := local.New(dir)
	if err != nil {
		b.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	ops := noteops.NewService(dbStore, broker)
	blobSvc := blob.NewService(dbStore, localStore, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	settings := config.NewDesktopSettingsStore(cfg)

	folderIDs := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		f, err := ops.CreateFolder(ctx, noteops.CreateFolderInput{Name: fmt.Sprintf("Project %02d", i)})
		if err != nil {
			b.Fatal(err)
		}
		folderIDs = append(folderIDs, f.ID)
	}

	tagsPool := []string{"architecture", "design", "perf", "roadmap", "q3", "canvas", "mcp", "cli", "research", "notes"}
	sampleMD := "# Architecture Notes\n\nThis note captures key engineering decisions for local-first GPU rendering and calm UX.\n\n- Sub-millisecond frame budget\n- Zero layout jitter\n- Instant search\n"
	sampleJSON := tiptap.MarkdownToDocBytes(sampleMD)

	var firstNoteID string
	for i := 0; i < noteCount; i++ {
		var fid *string
		if i%4 != 0 {
			id := folderIDs[i%len(folderIDs)]
			fid = &id
		}
		n, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:       fmt.Sprintf("Workspace Note %03d", i),
			FolderID:    fid,
			Tags:        []string{tagsPool[i%len(tagsPool)], tagsPool[(i+3)%len(tagsPool)]},
			ContentJSON: sampleJSON,
		})
		if err != nil {
			b.Fatal(err)
		}
		if i == 0 {
			firstNoteID = n.ID
		}
	}

	// Create a Collection with colRows records and 5 typed properties.
	col, err := ops.CreateDatabase(ctx, noteops.CreateDatabaseInput{Name: "Engineering Tracker"})
	if err != nil {
		b.Fatal(err)
	}
	pStatus, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &col.ID,
		Name:       "Status",
		Type:       "select",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"todo","label":"To Do","color":"slate"},{"id":"prog","label":"In Progress","color":"blue"},{"id":"done","label":"Done","color":"emerald"}]}`),
	})
	if err != nil {
		b.Fatal(err)
	}
	pScore, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{DatabaseID: &col.ID, Name: "Score", Type: "number"})
	if err != nil {
		b.Fatal(err)
	}
	pTags, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{
		DatabaseID: &col.ID,
		Name:       "Areas",
		Type:       "multi_select",
		ConfigJSON: json.RawMessage(`{"options":[{"id":"ui","label":"UI","color":"violet"},{"id":"db","label":"DB","color":"amber"},{"id":"gpu","label":"GPU","color":"teal"}]}`),
	})
	if err != nil {
		b.Fatal(err)
	}
	pDone, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{DatabaseID: &col.ID, Name: "Shipped", Type: "checkbox"})
	if err != nil {
		b.Fatal(err)
	}
	pOwner, err := ops.CreateProperty(ctx, noteops.CreatePropertyInput{DatabaseID: &col.ID, Name: "Owner", Type: "text"})
	if err != nil {
		b.Fatal(err)
	}

	statuses := []string{`"todo"`, `"prog"`, `"done"`}
	multiOpts := []string{`["ui","gpu"]`, `["db"]`, `["ui","db","gpu"]`}
	for i := 0; i < colRows; i++ {
		rec, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:      fmt.Sprintf("Task %04d: Optimize rendering path", i),
			DatabaseID: &col.ID,
		})
		if err != nil {
			b.Fatal(err)
		}
		stVal := statuses[i%len(statuses)]
		scVal := fmt.Sprintf("%d", 100+i)
		msVal := multiOpts[i%len(multiOpts)]
		cbVal := "false"
		if i%2 == 0 {
			cbVal = "true"
		}
		owVal := fmt.Sprintf(`"Engineer %02d"`, i%12)
		_, _ = ops.SetNotePropertyValue(ctx, rec.ID, pStatus.ID, noteops.SetPropertyValueInput{ValueType: "select", ValueJSON: &stVal})
		_, _ = ops.SetNotePropertyValue(ctx, rec.ID, pScore.ID, noteops.SetPropertyValueInput{ValueType: "number", ValueJSON: &scVal})
		_, _ = ops.SetNotePropertyValue(ctx, rec.ID, pTags.ID, noteops.SetPropertyValueInput{ValueType: "multi_select", ValueJSON: &msVal})
		_, _ = ops.SetNotePropertyValue(ctx, rec.ID, pDone.ID, noteops.SetPropertyValueInput{ValueType: "checkbox", ValueJSON: &cbVal})
		_, _ = ops.SetNotePropertyValue(ctx, rec.ID, pOwner.ID, noteops.SetPropertyValueInput{ValueType: "text", ValueJSON: &owVal})
	}

	st := state.New(state.Deps{
		DataDir:     dir,
		NoteOps:     ops,
		BlobService: blobSvc,
		Broker:      broker,
		Settings:    settings,
	})
	_ = st.UpdatePrefs(func(p *state.UIPrefs) {
		p.OnboardingCompleted = true
		p.DemoSeeded = true
	})
	if err := st.Refresh(ctx); err != nil {
		b.Fatal(err)
	}
	app := NewApp(st)
	cleanup := func() {
		app.Close()
		st.Close()
		_ = dbStore.Close()
	}
	return app, st, ops, firstNoteID, col.ID, cleanup
}

func BenchmarkShellHomeFrame300Notes(b *testing.B) {
	app, _, _, _, _, cleanup := seedLargePerfWorkspace(b, 300, 0)
	defer cleanup()
	app.SetThemeMode(contracts.ThemeDark)
	theme.SetDark(true)
	defer theme.SetDark(false)

	tt := ui.NewTesterWith(app.MainView, 1280, 860, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
}

func BenchmarkShellCollectionTableFrame500Rows(b *testing.B) {
	app, _, _, _, colID, cleanup := seedLargePerfWorkspace(b, 40, 500)
	defer cleanup()
	app.OpenCollection(colID)

	tt := ui.NewTesterWith(app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
}

func BenchmarkNoteOpsGetWorkspace300Notes(b *testing.B) {
	_, _, ops, _, _, cleanup := seedLargePerfWorkspace(b, 300, 0)
	defer cleanup()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ops.GetWorkspace(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNoteOpsUpdateNote300Notes(b *testing.B) {
	_, _, ops, firstNoteID, _, cleanup := seedLargePerfWorkspace(b, 300, 0)
	defer cleanup()
	ctx := context.Background()
	body := json.RawMessage(tiptap.MarkdownToDocBytes("# Updated Title\n\nTyping benchmark paragraph with fresh content."))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ops.UpdateNote(ctx, firstNoteID, noteops.UpdateNoteInput{ContentJSON: &body}); err != nil {
			b.Fatal(err)
		}
	}
}

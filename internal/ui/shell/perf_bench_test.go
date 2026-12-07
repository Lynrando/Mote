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

func BenchmarkShellNoteFrameWithWikilinksAndBoards(b *testing.B) {
	app, st, ops, firstNoteID, _, cleanup := seedLargePerfWorkspace(b, 200, 0)
	defer cleanup()
	ctx := context.Background()

	// Seed 10 whiteboards so ListWhiteboardSummaries scan cost mirrors a real vault.
	for i := 0; i < 10; i++ {
		_, err := ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
			Title: fmt.Sprintf("Board %02d", i),
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	// Build a note containing 10 visible [[wikilink]] nodes + 60 paragraphs.
	var blocks []map[string]any
	for i := 0; i < 10; i++ {
		blocks = append(blocks, map[string]any{
			"type": "paragraph",
			"content": []any{
				map[string]any{"type": "text", "text": fmt.Sprintf("See reference %d: ", i)},
				map[string]any{
					"type": "noteLink",
					"attrs": map[string]any{
						"targetId": firstNoteID,
						"label":    "Workspace Note 000",
					},
				},
				map[string]any{"type": "text", "text": " for architecture details."},
			},
		})
	}
	for i := 0; i < 60; i++ {
		blocks = append(blocks, map[string]any{
			"type":    "paragraph",
			"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("Long body paragraph %02d for active note frame benchmark.", i)}},
		})
	}
	raw, _ := json.Marshal(map[string]any{"type": "doc", "content": blocks})
	linkNote, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Hub Note With Wikilinks",
		ContentJSON: raw,
	})
	if err != nil {
		b.Fatal(err)
	}
	if err := st.Refresh(ctx); err != nil {
		b.Fatal(err)
	}
	app.SetThemeMode(contracts.ThemeDark)
	theme.SetDark(true)
	defer theme.SetDark(false)
	app.OpenNote(linkNote.ID)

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

func BenchmarkShellNoteSwitch300Notes(b *testing.B) {
	app, st, _, firstNoteID, _, cleanup := seedLargePerfWorkspace(b, 300, 0)
	defer cleanup()
	snap := st.Snapshot()
	secondNoteID := firstNoteID
	for _, n := range snap.Notes {
		if n.ID != firstNoteID {
			secondNoteID = n.ID
			break
		}
	}
	tt := ui.NewTesterWith(app.MainView, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	app.OpenNote(firstNoteID)
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			app.OpenNote(secondNoteID)
		} else {
			app.OpenNote(firstNoteID)
		}
		tt.Frame()
	}
}

func BenchmarkNoteOpsSearch500Notes(b *testing.B) {
	_, _, ops, _, _, cleanup := seedLargePerfWorkspace(b, 500, 0)
	defer cleanup()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ops.SearchDetailed(ctx, "rendering", 30); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNoteOpsSearchSelective500Notes(b *testing.B) {
	_, _, ops, _, _, cleanup := seedLargePerfWorkspace(b, 500, 0)
	defer cleanup()
	ctx := context.Background()
	_, err := ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Needle Note 架构索引",
		Content: "Unique token quantumfluxxyzzy for selective FTS5 benchmark.",
	})
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := ops.SearchDetailed(ctx, "quantumfluxxyzzy", 30)
		if err != nil || len(res.Results) != 1 {
			b.Fatalf("expected 1 hit, got %v err=%v", res, err)
		}
	}
}

func BenchmarkNoteOpsGetNote500Notes(b *testing.B) {
	_, _, ops, firstNoteID, _, cleanup := seedLargePerfWorkspace(b, 500, 0)
	defer cleanup()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ops.GetNoteSkipMarkdown(ctx, firstNoteID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNoteOpsListComments500Notes(b *testing.B) {
	_, _, ops, firstNoteID, _, cleanup := seedLargePerfWorkspace(b, 500, 0)
	defer cleanup()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ops.ListComments(ctx, firstNoteID, "all"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNoteOpsListNotes500Notes(b *testing.B) {
	_, _, ops, _, _, cleanup := seedLargePerfWorkspace(b, 500, 0)
	defer cleanup()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ops.ListNotes(ctx, noteops.ListNotesInput{Limit: 50}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppStateRefresh500Notes(b *testing.B) {
	_, st, _, _, _, cleanup := seedLargePerfWorkspace(b, 500, 0)
	defer cleanup()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.Refresh(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

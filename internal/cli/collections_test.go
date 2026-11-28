package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func setupCLICollectionEnv(t *testing.T) (dataDir string, ts *httptest.Server, broker *events.Broker, ops *noteops.Service, closeServer func()) {
	t.Helper()
	ctx := context.Background()
	dataDir = t.TempDir()
	cfg := &config.Config{
		Addr:         "127.0.0.1:5230",
		DataDir:      dataDir,
		MaxBlobMB:    10,
		ThumbCacheMB: 16,
	}
	_ = cfg.Finalize()

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}

	ls, err := local.New(cfg.DataDir)
	if err != nil {
		_ = store.Close()
		t.Fatalf("local.New: %v", err)
	}
	broker = events.NewBroker()
	blobSvc := blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops = noteops.NewService(store, broker)

	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		BlobService: blobSvc,
		NoteOps:     ops,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "0.2.0-test",
	})
	ts = httptest.NewServer(srv.Handler())

	closed := false
	closeFn := func() {
		if closed {
			return
		}
		closed = true
		ts.Close()
		_ = store.Close()
	}
	t.Cleanup(closeFn)
	return dataDir, ts, broker, ops, closeFn
}

func execCollectionCLI(t *testing.T, ts *httptest.Server, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	runner := &cli.Runner{
		In:         strings.NewReader(""),
		Out:        &out,
		ErrOut:     &errOut,
		StdinIsTTY: true,
	}
	if ts != nil {
		runner.HTTPClient = ts.Client()
	}
	if err := runner.Run(context.Background(), args); err != nil {
		t.Fatalf("mote %v failed: %v (stderr: %s)", args, err, errOut.String())
	}
	return out.String()
}

func TestCLICollectionsHTTPWithSSEAndDirectModeEndToEnd(t *testing.T) {
	dataDir, ts, broker, _, closeServer := setupCLICollectionEnv(t)
	sseCh, unsub := broker.Subscribe()
	defer unsub()

	expectSSEEntity := func(wantEntity, wantAction string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-sseCh:
				if ev.Entity == wantEntity && ev.Action == wantAction {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE entity=%s action=%s", wantEntity, wantAction)
			}
		}
	}

	// --- Phase 1: Live HTTP Server Mode (`--server`) + SSE Verification ---
	execCollectionCLI(t, ts, "--server", ts.URL, "folder", "create", "Engineering/Q2")

	createJSON := execCollectionCLI(t, ts, "--server", ts.URL,
		"collection", "create", "Sprint Backlog",
		"--folder", "Engineering/Q2",
		"--icon", "📋",
		"--layout", "right_details",
		"--json",
	)
	var col noteops.CollectionDetail
	if err := json.Unmarshal([]byte(createJSON), &col); err != nil || col.ID == "" {
		t.Fatalf("decode collection create JSON: %v raw=%s", err, createJSON)
	}
	expectSSEEntity("database", "upsert")
	expectSSEEntity("view", "upsert")

	// Create an embedded collection via `db` alias and verify `ls` vs `ls --include-embedded`.
	execCollectionCLI(t, ts, "--server", ts.URL, "db", "create", "Embedded Tasks", "--embedded")
	lsDefault := execCollectionCLI(t, ts, "--server", ts.URL, "collection", "ls")
	if !strings.Contains(lsDefault, "Sprint Backlog") || strings.Contains(lsDefault, "Embedded Tasks") {
		t.Fatalf("expected standalone only in default collection ls, got:\n%s", lsDefault)
	}
	lsAll := execCollectionCLI(t, ts, "--server", ts.URL, "db", "ls", "--include-embedded")
	if !strings.Contains(lsAll, "Sprint Backlog") || !strings.Contains(lsAll, "Embedded Tasks") {
		t.Fatalf("expected both standalone and embedded in db ls --include-embedded, got:\n%s", lsAll)
	}

	// Add all 12 property types via CLI (`collection prop add` & `db prop add`).
	allPropCmds := [][]string{
		{"collection", "prop", "add", "Sprint Backlog", "Notes", "--type", "text"},
		{"collection", "prop", "add", "Sprint Backlog", "Estimate", "--type", "number", "--visibility", "hide_when_empty"},
		{"collection", "prop", "add", "Sprint Backlog", "Priority", "--type", "select", "--options", "Low:slate,Medium:amber,High:rose"},
		{"collection", "prop", "add", "Sprint Backlog", "Domains", "--type", "multi_select", "--options", "CLI,MCP,Desktop"},
		{"collection", "prop", "add", "Sprint Backlog", "Status", "--type", "status"},
		{"collection", "prop", "add", "Sprint Backlog", "Due", "--type", "date"},
		{"collection", "prop", "add", "Sprint Backlog", "Done", "--type", "checkbox"},
		{"collection", "prop", "add", "Sprint Backlog", "PR Link", "--type", "url", "--visibility", "always_hide"},
		{"collection", "prop", "add", "Sprint Backlog", "Contact", "--type", "email"},
		{"collection", "prop", "add", "Sprint Backlog", "Phone", "--type", "phone"},
		{"db", "prop", "add", col.ShortID, "Created", "--type", "created_time"},
		{"db", "prop", "add", col.ShortID, "Edited", "--type", "last_edited_time"},
	}
	for _, cmd := range allPropCmds {
		execCollectionCLI(t, ts, append([]string{"--server", ts.URL}, cmd...)...)
	}
	expectSSEEntity("property", "upsert")

	// Update property visibility & add option
	updPropJSON := execCollectionCLI(t, ts, "--server", ts.URL,
		"collection", "prop", "update", "Sprint Backlog", "Priority",
		"--add-options", "Critical:purple",
		"--visibility", "always_show",
		"--json",
	)
	var priorityProp noteops.CollectionPropertyInfo
	if err := json.Unmarshal([]byte(updPropJSON), &priorityProp); err != nil || len(priorityProp.Options) != 4 {
		t.Fatalf("expected 4 Priority options after --add-options, err=%v raw=%s", err, updPropJSON)
	}

	// Add Views (`board`, `gallery`, `list`), duplicate, reorder!
	execCollectionCLI(t, ts, "--server", ts.URL,
		"collection", "view", "add", "Sprint Backlog", "Kanban",
		"--type", "board",
		"--group-by", "Status",
		"--filter", "Done:unchecked",
		"--sort", "Estimate:desc",
		"--visible-props", "Status,Priority,Estimate",
	)
	execCollectionCLI(t, ts, "--server", ts.URL,
		"collection", "view", "add", "Sprint Backlog", "Cards",
		"--type", "gallery",
	)
	execCollectionCLI(t, ts, "--server", ts.URL,
		"db", "view", "add", "Sprint Backlog", "Compact List",
		"--type", "list",
	)
	execCollectionCLI(t, ts, "--server", ts.URL,
		"collection", "view", "duplicate", "Sprint Backlog", "Kanban",
		"--name", "Kanban Copy",
	)
	reorderJSON := execCollectionCLI(t, ts, "--server", ts.URL,
		"collection", "view", "reorder", "Sprint Backlog", "Kanban,Compact List,Cards,Table,Kanban Copy",
		"--json",
	)
	if !strings.Contains(reorderJSON, `"name": "Kanban"`) {
		t.Fatalf("unexpected reorder output: %s", reorderJSON)
	}
	execCollectionCLI(t, ts, "--server", ts.URL, "collection", "view", "rm", "Sprint Backlog", "Kanban Copy")

	// Add Records via `row add` and mutate via `row set` / `row unset`
	r1JSON := execCollectionCLI(t, ts, "--server", ts.URL,
		"collection", "row", "add", "Sprint Backlog",
		"--title", "Implement REST API",
		"--content", "REST handlers under /api/v1/collections",
		"--set", "Status=In progress",
		"--set", "Priority=Critical",
		"--set", "Estimate=8",
		"--set", "Domains=CLI,MCP",
		"--set", "Due=2026-06-15",
		"--set", "Done=false",
		"--set", "PR Link=https://github.com/Lynrando/Mote/issues/29",
		"--set", "Contact=dev@mote.local",
		"--set", "Phone=+1-555-2026",
		"--json",
	)
	var row1 noteops.CollectionRecord
	if err := json.Unmarshal([]byte(r1JSON), &row1); err != nil || row1.ID == "" {
		t.Fatalf("decode row1 JSON: %v raw=%s", err, r1JSON)
	}
	expectSSEEntity("note", "upsert")
	expectSSEEntity("property_value", "upsert")

	r2JSON := execCollectionCLI(t, ts, "--server", ts.URL,
		"db", "row", "add", "Sprint Backlog",
		"--title", "Write Unit Tests",
		"--set", "Status=Not started",
		"--set", "Priority=High",
		"--set", "Estimate=13",
		"--set", "Done=false",
		"--json",
	)
	var row2 noteops.CollectionRecord
	_ = json.Unmarshal([]byte(r2JSON), &row2)

	execCollectionCLI(t, ts, "--server", ts.URL,
		"collection", "row", "add", "Sprint Backlog",
		"--title", "Already Done Task",
		"--set", "Status=Done",
		"--set", "Estimate=3",
		"--set", "Done=true",
	)

	// Shut down HTTP server completely -> test 100% offline `--direct` SQLite WAL mode on the SAME dataDir!
	closeServer()

	// --- Phase 2: Offline `--direct` Mode (`handlerRoundTripper`) ---
	// Evaluate Kanban view (`Done:unchecked` sorted by `Estimate:desc`) -> must return [Write Unit Tests (13), Implement REST API (8)]!
	kanbanRowsJSON := execCollectionCLI(t, nil, "--direct", "--data", dataDir,
		"collection", "row", "ls", "Sprint Backlog",
		"--view", "Kanban",
		"--json",
	)
	var kanbanRes noteops.CollectionRecordListResult
	if err := json.Unmarshal([]byte(kanbanRowsJSON), &kanbanRes); err != nil {
		t.Fatalf("decode kanban row ls: %v raw=%s", err, kanbanRowsJSON)
	}
	if kanbanRes.Total != 2 || kanbanRes.Records[0].Title != "Write Unit Tests" || kanbanRes.Records[1].Title != "Implement REST API" {
		t.Fatalf("expected [Write Unit Tests, Implement REST API] in Kanban view, got %+v", kanbanRes.Records)
	}

	// Mutate record values + layout + view clear-filters in `--direct` mode!
	execCollectionCLI(t, nil, "--direct", "--data", dataDir,
		"collection", "row", "set", "Sprint Backlog", row1.ShortID,
		"Status=Done", "Done=true", "Estimate=10",
	)
	unsetJSON := execCollectionCLI(t, nil, "--direct", "--data", dataDir,
		"collection", "row", "unset", "Sprint Backlog", row1.ShortID,
		"Phone", "Contact", "--json",
	)
	if strings.Contains(unsetJSON, `"Phone"`) || strings.Contains(unsetJSON, `"Contact"`) {
		t.Fatalf("expected Phone & Contact cleared after row unset, got: %s", unsetJSON)
	}

	updColJSON := execCollectionCLI(t, nil, "--direct", "--data", dataDir,
		"collection", "update", "Sprint Backlog",
		"--name", "Q2 Roadmap",
		"--layout", "top_inline",
		"--root",
		"--json",
	)
	var updCol noteops.CollectionDetail
	if err := json.Unmarshal([]byte(updColJSON), &updCol); err != nil || updCol.Name != "Q2 Roadmap" || updCol.RecordLayout != model.RecordLayoutTopInline || updCol.FolderID != nil {
		t.Fatalf("unexpected direct collection update result: err=%v col=%+v", err, updCol)
	}

	// Clear filters on Kanban view, verify all 3 rows now appear!
	execCollectionCLI(t, nil, "--direct", "--data", dataDir,
		"collection", "view", "update", "Q2 Roadmap", "Kanban",
		"--clear-filters",
	)
	afterClearJSON := execCollectionCLI(t, nil, "--direct", "--data", dataDir,
		"db", "row", "ls", "Q2 Roadmap", "--view", "Kanban", "--json",
	)
	var afterClear noteops.CollectionRecordListResult
	_ = json.Unmarshal([]byte(afterClearJSON), &afterClear)
	if afterClear.Total != 3 {
		t.Fatalf("expected 3 records after --clear-filters, got %d", afterClear.Total)
	}

	// Soft-delete & restore Collection in `--direct` mode, plus `collection show`.
	execCollectionCLI(t, nil, "--direct", "--data", dataDir, "collection", "rm", "Q2 Roadmap")
	execCollectionCLI(t, nil, "--direct", "--data", dataDir, "collection", "restore", "Q2 Roadmap")
	showOut := execCollectionCLI(t, nil, "--direct", "--data", dataDir, "collection", "show", "Q2 Roadmap")
	if !strings.Contains(showOut, "Q2 Roadmap") || !strings.Contains(showOut, "top_inline") || !strings.Contains(showOut, "Properties (12):") {
		t.Fatalf("unexpected collection show output:\n%s", showOut)
	}
}

package cli_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/server"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
	"github.com/Lynrando/Mote/internal/store/storage/local"
)

func setupCLIServer(t *testing.T) *httptest.Server {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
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
	t.Cleanup(func() { _ = store.Close() })

	ls, err := local.New(cfg.DataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	blobSvc := blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB)
	ops := noteops.NewService(store, broker)

	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		BlobService: blobSvc,
		NoteOps:     ops,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "0.2.0-test",
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func runCLI(t *testing.T, ts *httptest.Server, stdin string, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	runner := &cli.Runner{
		In:         strings.NewReader(stdin),
		Out:        &out,
		ErrOut:     &errOut,
		StdinIsTTY: stdin == "",
		HTTPClient: ts.Client(),
	}
	fullArgs := append([]string{"--server", ts.URL}, args...)
	if err := runner.Run(context.Background(), fullArgs); err != nil {
		t.Fatalf("cli %v failed: %v (stderr: %s)", args, err, errOut.String())
	}
	return out.String()
}

func TestCLIEndToEndWorkflow(t *testing.T) {
	ts := setupCLIServer(t)

	// folder create & ls
	runCLI(t, ts, "", "folder", "create", "Work/Go", "--icon", "🐹")
	folderList := runCLI(t, ts, "", "folder", "ls")
	if !strings.Contains(folderList, "Work/Go") {
		t.Fatalf("expected Work/Go in folder ls: %s", folderList)
	}

	// add with inline #tag + --json
	addJSON := runCLI(t, ts, "", "add", "--title", "CLI Test", "--folder", "Work/Go", "--json", "Hello local server #cli")
	var created noteops.NoteDetail
	if err := json.Unmarshal([]byte(addJSON), &created); err != nil || created.ID == "" {
		t.Fatalf("decode add JSON: %v raw=%s", err, addJSON)
	}

	// append via stdin pipe
	runCLI(t, ts, "- Added from pipe", "append", created.ShortID)

	// show
	shown := runCLI(t, ts, "", "show", created.ShortID)
	if !strings.Contains(shown, "Added from pipe") || !strings.Contains(shown, "#cli") {
		t.Fatalf("unexpected show output:\n%s", shown)
	}

	// pin, tag, search, ls, mv, rm, restore
	runCLI(t, ts, "", "pin", created.ShortID)
	runCLI(t, ts, "", "tag", created.ShortID, "--add", "go,v2")
	searchOut := runCLI(t, ts, "", "search", "pipe", "--tag", "go")
	if !strings.Contains(searchOut, "CLI Test") {
		t.Fatalf("expected note in search: %s", searchOut)
	}
	runCLI(t, ts, "", "mv", created.ShortID, "--db")
	dbList := runCLI(t, ts, "", "ls", "--db")
	if !strings.Contains(dbList, "CLI Test") {
		t.Fatalf("expected note in ls --db: %s", dbList)
	}
	runCLI(t, ts, "", "rm", created.ShortID)
	runCLI(t, ts, "", "restore", created.ShortID)
	runCLI(t, ts, "", "unpin", created.ShortID)

	// export --out <zip>
	outZip := filepath.Join(t.TempDir(), "backup.zip")
	expJSON := runCLI(t, ts, "", "export", "--out", outZip, "--json")
	var exp cli.ExportResult
	if err := json.Unmarshal([]byte(expJSON), &exp); err != nil || exp.NoteCount != 1 {
		t.Fatalf("unexpected export result: %+v err=%v", exp, err)
	}
	zr, err := zip.OpenReader(outZip)
	if err != nil {
		t.Fatalf("open exported zip: %v", err)
	}
	_ = zr.Close()

	// folder rm
	runCLI(t, ts, "", "folder", "rm", "Work/Go")
}

func TestCLITemplateCommands(t *testing.T) {
	ts := setupCLIServer(t)

	// 1. template ls (human + --json + --scope)
	tplList := runCLI(t, ts, "", "template", "ls")
	if !strings.Contains(tplList, "会议纪要") || !strings.Contains(tplList, "读书笔记") || !strings.Contains(tplList, "技术方案") {
		t.Fatalf("expected 3 built-in templates in template ls:\n%s", tplList)
	}

	// Regression: each built-in template ID printed by `template ls` must be unique
	// and directly usable with `mote add --template <id>` without 409 ambiguous_id.
	lines := strings.Split(strings.TrimSpace(tplList), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines from template ls, got %d:\n%s", len(lines), tplList)
	}
	seenIDs := make(map[string]bool, len(lines))
	printedIDs := make([]string, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			t.Fatalf("empty template ls line: %q", line)
		}
		id := fields[0]
		if seenIDs[id] {
			t.Fatalf("duplicate template ID %q printed by template ls:\n%s", id, tplList)
		}
		seenIDs[id] = true
		printedIDs = append(printedIDs, id)
	}
	for _, id := range printedIDs {
		outJSON := runCLI(t, ts, "", "add", "--template", id, "--json")
		var created noteops.NoteDetail
		if err := json.Unmarshal([]byte(outJSON), &created); err != nil || created.ID == "" {
			t.Fatalf("add --template %s failed: err=%v raw=%s", id, err, outJSON)
		}
	}

	tplJSON := runCLI(t, ts, "", "template", "ls", "--scope", "note", "--json")
	var tplResp struct {
		Templates []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"templates"`
	}
	if err := json.Unmarshal([]byte(tplJSON), &tplResp); err != nil || len(tplResp.Templates) != 3 {
		t.Fatalf("decode template ls --json: err=%v raw=%s", err, tplJSON)
	}

	// 2. add --template into folder
	runCLI(t, ts, "", "folder", "create", "Team")
	addTplOut := runCLI(t, ts, "", "add", "--template", "会议纪要", "--folder", "Team", "--tag", "weekly", "--json")
	var note1 noteops.NoteDetail
	if err := json.Unmarshal([]byte(addTplOut), &note1); err != nil || note1.ID == "" {
		t.Fatalf("decode add --template JSON: %v raw=%s", err, addTplOut)
	}
	if !strings.Contains(note1.Title, "会议纪要") || strings.Contains(note1.Title, "{{date}}") || note1.FolderPath != "Team" {
		t.Fatalf("unexpected template note1: %+v", note1)
	}

	// 3. add --template --db --title
	addDBOut := runCLI(t, ts, "", "add", "--template", "技术方案", "--db", "--title", "架构升级方案", "--json")
	var note2 noteops.NoteDetail
	if err := json.Unmarshal([]byte(addDBOut), &note2); err != nil || note2.ID == "" {
		t.Fatalf("decode add --template --db JSON: %v raw=%s", err, addDBOut)
	}
	if note2.Title != "架构升级方案" || note2.DatabaseID == nil || !strings.Contains(note2.Markdown, "```mermaid") {
		t.Fatalf("unexpected template db note2: %+v", note2)
	}
}

func TestCLIBacklinksAndWikilinks(t *testing.T) {
	ts := setupCLIServer(t)

	runCLI(t, ts, "", "folder", "create", "Work")
	targetJSON := runCLI(t, ts, "", "add", "--title", "架构文档", "--folder", "Work", "--json", "## 存储\n\n双池 SQLite。")
	var target noteops.NoteDetail
	if err := json.Unmarshal([]byte(targetJSON), &target); err != nil || target.ID == "" {
		t.Fatalf("decode target: %v raw=%s", err, targetJSON)
	}

	sourceJSON := runCLI(t, ts, "", "add", "--title", "迭代周报", "--json", "参考 [[Work/架构文档#存储]] 完成评审")
	var source noteops.NoteDetail
	if err := json.Unmarshal([]byte(sourceJSON), &source); err != nil || source.ID == "" {
		t.Fatalf("decode source: %v raw=%s", err, sourceJSON)
	}
	if len(source.Outlinks) != 1 || source.Outlinks[0].NoteID != target.ID || source.Outlinks[0].Heading != "存储" || !source.Outlinks[0].Exists {
		t.Fatalf("expected resolved outlink on CLI add, got %+v", source.Outlinks)
	}

	// mote backlinks <id-prefix> (human output)
	targetPrefix := target.ID[:18]
	sourcePrefix := source.ID[:18]
	blText := runCLI(t, ts, "", "backlinks", targetPrefix)
	if !strings.Contains(blText, "Backlinks (1):") || !strings.Contains(blText, "迭代周报") || !strings.Contains(blText, "#存储") {
		t.Fatalf("unexpected backlinks CLI output:\n%s", blText)
	}

	// mote backlinks <id-prefix> --json
	blJSON := runCLI(t, ts, "", "backlinks", targetPrefix, "--json")
	var blRes noteops.NoteBacklinksResult
	if err := json.Unmarshal([]byte(blJSON), &blRes); err != nil {
		t.Fatalf("decode backlinks JSON: %v raw=%s", err, blJSON)
	}
	if len(blRes.Backlinks) != 1 || blRes.Backlinks[0].NoteID != source.ID {
		t.Fatalf("unexpected backlinks JSON result: %+v", blRes)
	}

	// mote show <id> prints concise Backlinks (1): section at the end
	showText := runCLI(t, ts, "", "show", targetPrefix)
	if !strings.Contains(showText, "Backlinks (1):") || !strings.Contains(showText, "迭代周报") {
		t.Fatalf("expected Backlinks section in mote show output:\n%s", showText)
	}

	// Soft-deleting source hides backlink; restoring brings it back
	runCLI(t, ts, "", "rm", sourcePrefix)
	emptyText := runCLI(t, ts, "", "backlinks", targetPrefix)
	if !strings.Contains(emptyText, "(no backlinks)") {
		t.Fatalf("expected (no backlinks) after rm, got:\n%s", emptyText)
	}
	runCLI(t, ts, "", "restore", sourcePrefix)
	restoredText := runCLI(t, ts, "", "backlinks", targetPrefix)
	if !strings.Contains(restoredText, "Backlinks (1):") {
		t.Fatalf("expected backlink restored after restore, got:\n%s", restoredText)
	}
}

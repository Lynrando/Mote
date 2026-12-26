package cli_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

	// 1. Create a Collection with typed properties and verify `mote collection template` + `mote db template` full parity.
	runCLI(t, ts, "", "collection", "create", "Engineering Specs")
	runCLI(t, ts, "", "collection", "prop", "add", "Engineering Specs", "Status", "--type", "status")
	runCLI(t, ts, "", "collection", "prop", "add", "Engineering Specs", "Priority", "--type", "select", "--options", "P0:rose,P1:amber")
	runCLI(t, ts, "", "collection", "prop", "add", "Engineering Specs", "Area", "--type", "multi_select", "--options", "Editor:blue,CLI:green")

	// Create default Collection template via `mote collection template create`
	createOut := runCLI(t, ts, "", "collection", "template", "create", "Engineering Specs", "Feature Spec",
		"--icon", "📐",
		"--title-pattern", "Feature Spec — {{date}}",
		"--content", "## Goals\n\n- [ ] Complete design",
		"--prop", "Status=Not started",
		"--prop", "Priority=P1",
		"--prop", "Area=Editor,CLI",
		"--default",
		"--json",
	)
	var created noteops.TemplateDetail
	if err := json.Unmarshal([]byte(createOut), &created); err != nil || created.ID == "" || !created.IsDefault {
		t.Fatalf("decode created collection template: err=%v raw=%s", err, createOut)
	}

	// List & Get via `mote db template` alias
	lsOut := runCLI(t, ts, "", "db", "template", "ls", "Engineering Specs")
	if !strings.Contains(lsOut, "Feature Spec") || !strings.Contains(lsOut, "[default]") {
		t.Fatalf("unexpected db template ls output:\n%s", lsOut)
	}
	getOut := runCLI(t, ts, "", "collection", "template", "get", "Engineering Specs", "Feature Spec")
	if !strings.Contains(getOut, "Priority: P1") || !strings.Contains(getOut, "Complete design") {
		t.Fatalf("unexpected template get output:\n%s", getOut)
	}

	// Duplicate + Update + Set Default + Clear Default
	dupOut := runCLI(t, ts, "", "collection", "template", "duplicate", "Engineering Specs", "Feature Spec", "--json")
	var dupTpl noteops.TemplateDetail
	if err := json.Unmarshal([]byte(dupOut), &dupTpl); err != nil || dupTpl.IsDefault || dupTpl.Name != "Feature Spec (Copy)" {
		t.Fatalf("unexpected duplicate output: err=%v raw=%s", err, dupOut)
	}

	updOut := runCLI(t, ts, "", "collection", "template", "update", "Engineering Specs", dupTpl.ID,
		"--name", "Bug Report",
		"--title-pattern", "Bug — {{date}}",
		"--prop", "Priority=P0",
		"--unset", "Area",
		"--json",
	)
	var updTpl noteops.TemplateDetail
	if err := json.Unmarshal([]byte(updOut), &updTpl); err != nil || updTpl.Name != "Bug Report" || updTpl.ResolvedProperties["Priority"] != "P0" {
		t.Fatalf("unexpected update output: err=%v raw=%s", err, updOut)
	}

	// Instantiate default template (omitting <tpl-ref>) via `mote collection template new`
	instDefOut := runCLI(t, ts, "", "collection", "template", "new", "Engineering Specs", "--json")
	var rec1 noteops.NoteDetail
	if err := json.Unmarshal([]byte(instDefOut), &rec1); err != nil || rec1.ID == "" {
		t.Fatalf("decode default instantiate: err=%v raw=%s", err, instDefOut)
	}
	if !strings.HasPrefix(rec1.Title, "Feature Spec — ") || strings.Contains(rec1.Title, "{{date}}") || rec1.Properties["Priority"] != "P1" || !strings.Contains(rec1.Markdown, "Complete design") {
		t.Fatalf("unexpected default instantiated record: %+v", rec1)
	}

	// Switch default to "Bug Report" via `set-default` and instantiate explicitly with title/prop override
	runCLI(t, ts, "", "collection", "template", "set-default", "Engineering Specs", "Bug Report")
	instBugOut := runCLI(t, ts, "", "db", "template", "new", "Engineering Specs", "Bug Report", "--title", "Crash on paste", "--prop", "Status=In progress", "--json")
	var rec2 noteops.NoteDetail
	if err := json.Unmarshal([]byte(instBugOut), &rec2); err != nil || rec2.Title != "Crash on paste" || rec2.Properties["Priority"] != "P0" || rec2.Properties["Status"] != "In progress" {
		t.Fatalf("unexpected explicit instantiated record: err=%v rec=%+v", err, rec2)
	}

	// Clear default and delete template
	runCLI(t, ts, "", "collection", "template", "set-default", "Engineering Specs", "--clear")
	runCLI(t, ts, "", "collection", "template", "rm", "Engineering Specs", "Bug Report")

	afterLs := runCLI(t, ts, "", "collection", "template", "ls", "Engineering Specs")
	if strings.Contains(afterLs, "Bug Report") || strings.Contains(afterLs, "[default]") {
		t.Fatalf("expected Bug Report removed and default cleared, got:\n%s", afterLs)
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

func TestCLIImportMarkdownDirAndZip(t *testing.T) {
	ts := setupCLIServer(t)

	// 1. Create a target folder and import a single .md file into it.
	runCLI(t, ts, "", "folder", "create", "Imported")
	tmpDir := t.TempDir()
	singleMD := filepath.Join(tmpDir, "Standalone.md")
	if err := os.WriteFile(singleMD, []byte("---\ntitle: Single Note\ntags: [cli]\n---\nHello single import"), 0o644); err != nil {
		t.Fatalf("write singleMD: %v", err)
	}

	singleJSON := runCLI(t, ts, "", "import", singleMD, "--folder", "Imported", "--json")
	var singleRes noteops.ImportResult
	if err := json.Unmarshal([]byte(singleJSON), &singleRes); err != nil {
		t.Fatalf("decode single import JSON: %v raw=%s", err, singleJSON)
	}
	if singleRes.NotesCreated != 1 || len(singleRes.NoteIDs) != 1 {
		t.Fatalf("unexpected single import result: %+v", singleRes)
	}

	// 2. Import an Obsidian-style local directory with nested .md, local .png, hidden .obsidian/, and wikilinks.
	vaultDir := filepath.Join(tmpDir, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Team"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, ".obsidian"), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 50, G: 100, B: 200, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	_ = os.WriteFile(filepath.Join(vaultDir, "assets", "cover.png"), pngBuf.Bytes(), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, ".obsidian", "skip.md"), []byte("ignored"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "Team", "Plan.md"), []byte("![Cover](../assets/cover.png)\n\n参见 [[Spec]]"), 0o644)
	_ = os.WriteFile(filepath.Join(vaultDir, "Team", "Spec.md"), []byte("Spec details linking [[Single Note]]"), 0o644)

	dirJSON := runCLI(t, ts, "", "import", vaultDir, "--json")
	var dirRes noteops.ImportResult
	if err := json.Unmarshal([]byte(dirJSON), &dirRes); err != nil {
		t.Fatalf("decode dir import JSON: %v raw=%s", err, dirJSON)
	}
	if dirRes.FoldersCreated != 1 || dirRes.NotesCreated != 2 || dirRes.BlobsCreated != 1 || dirRes.LinksResolved != 2 {
		t.Fatalf("unexpected dir import result: %+v", dirRes)
	}

	// 3. Import a .zip file (human output)
	zipPath := filepath.Join(tmpDir, "archive.zip")
	var zBuf bytes.Buffer
	zw := zip.NewWriter(&zBuf)
	fw, _ := zw.Create("Notes/FromZip.md")
	_, _ = fw.Write([]byte("Zip note referencing [[Plan]]"))
	_ = zw.Close()
	if err := os.WriteFile(zipPath, zBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	zipText := runCLI(t, ts, "", "import", zipPath)
	if !strings.Contains(zipText, "Imported 1 notes") || !strings.Contains(zipText, "1 links resolved") {
		t.Fatalf("unexpected human import output: %q", zipText)
	}
}

func TestCLIBoardCommands(t *testing.T) {
	ts := setupCLIServer(t)

	// 1. Empty board ls
	emptyOut := runCLI(t, ts, "", "board", "ls")
	if !strings.Contains(emptyOut, "(no whiteboards)") {
		t.Fatalf("expected (no whiteboards), got %q", emptyOut)
	}

	// 2. Create folder & whiteboard via `mote board new`
	runCLI(t, ts, "", "folder", "create", "Design")
	newJSON := runCLI(t, ts, "", "board", "new", "System Architecture", "--folder", "Design", "--json")
	var created struct {
		ID       string  `json:"id"`
		Title    string  `json:"title"`
		FolderID *string `json:"folder_id"`
	}
	if err := json.Unmarshal([]byte(newJSON), &created); err != nil || created.ID == "" {
		t.Fatalf("decode board new JSON: err=%v raw=%s", err, newJSON)
	}
	if created.Title != "System Architecture" || created.FolderID == nil {
		t.Fatalf("unexpected created board: %+v", created)
	}

	// 3. `mote board ls` human + --json
	lsText := runCLI(t, ts, "", "board", "ls")
	if !strings.Contains(lsText, "System Architecture") || !strings.Contains(lsText, "(0 elements)") {
		t.Fatalf("unexpected board ls text:\n%s", lsText)
	}
	lsJSON := runCLI(t, ts, "", "board", "ls", "--json")
	var lsPayload struct {
		Whiteboards []map[string]any `json:"whiteboards"`
	}
	if err := json.Unmarshal([]byte(lsJSON), &lsPayload); err != nil || len(lsPayload.Whiteboards) != 1 {
		t.Fatalf("decode board ls --json: err=%v raw=%s", err, lsJSON)
	}
	if _, hasScene := lsPayload.Whiteboards[0]["scene_json"]; hasScene {
		t.Fatal("board ls --json summaries should omit scene_json")
	}

	// 4. `mote board show <prefix>` human + --json
	prefix := created.ID[:16]
	showText := runCLI(t, ts, "", "board", "show", prefix)
	if !strings.Contains(showText, created.ID) || !strings.Contains(showText, "System Architecture") {
		t.Fatalf("unexpected board show text:\n%s", showText)
	}
	showJSON := runCLI(t, ts, "", "board", "show", prefix, "--json")
	var shown map[string]any
	if err := json.Unmarshal([]byte(showJSON), &shown); err != nil {
		t.Fatalf("decode board show --json: %v", err)
	}
	if _, hasScene := shown["scene_json"]; !hasScene {
		t.Fatalf("expected scene_json in board show --json: %s", showJSON)
	}

	// 5. Soft delete, restore, then permanent delete
	rmOut := runCLI(t, ts, "", "board", "rm", prefix)
	if !strings.Contains(rmOut, "Deleted whiteboard") {
		t.Fatalf("unexpected board rm output: %q", rmOut)
	}
	if afterSoft := runCLI(t, ts, "", "board", "ls"); !strings.Contains(afterSoft, "(no whiteboards)") {
		t.Fatalf("expected board hidden after soft rm, got:\n%s", afterSoft)
	}
	restoreOut := runCLI(t, ts, "", "board", "restore", prefix)
	if !strings.Contains(restoreOut, "Restored whiteboard") {
		t.Fatalf("unexpected board restore output: %q", restoreOut)
	}
	permOut := runCLI(t, ts, "", "board", "rm", prefix, "--permanent")
	if !strings.Contains(permOut, "Permanently deleted whiteboard") {
		t.Fatalf("unexpected board rm --permanent output: %q", permOut)
	}
}

func runCLIRaw(t *testing.T, runner *cli.Runner, stdin string, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	r := *runner
	r.In = strings.NewReader(stdin)
	r.Out = &out
	r.ErrOut = &errOut
	r.StdinIsTTY = stdin == ""
	err := r.Run(context.Background(), args)
	return out.String(), err
}

func TestCLIDirectZeroServerFullWorkflow(t *testing.T) {
	// Zero HTTP server listening anywhere; all commands run directly against local SQLite WAL.
	dataDir := filepath.Join(t.TempDir(), "direct-mote")
	base := &cli.Runner{}

	mustRun := func(stdin string, args ...string) string {
		t.Helper()
		out, err := runCLIRaw(t, base, stdin, args...)
		if err != nil {
			t.Fatalf("direct cli %v failed: %v", args, err)
		}
		return out
	}

	// 1. folder create & rename (explicit --data triggers direct mode without network)
	mustRun("", "--data", dataDir, "folder", "create", "Projects/Drafts", "--icon", "📁")
	renOut := mustRun("", "folder", "rename", "Projects/Drafts", "Backend", "--data", dataDir)
	if !strings.Contains(renOut, "Projects/Backend") {
		t.Fatalf("expected renamed path Projects/Backend, got:\n%s", renOut)
	}

	// 2. add -> ls -> show
	targetJSON := mustRun("", "add", "--direct", "--data", dataDir, "--title", "Core Design", "--folder", "Projects/Backend", "--json", "## WAL\n\nLocal direct SQLite.")
	var target noteops.NoteDetail
	if err := json.Unmarshal([]byte(targetJSON), &target); err != nil || target.ID == "" {
		t.Fatalf("decode target add JSON: err=%v raw=%s", err, targetJSON)
	}

	addJSON := mustRun("", "add", "--data", dataDir, "--title", "Initial Title", "--folder", "Projects/Backend", "--json", "First body #v1")
	var note noteops.NoteDetail
	if err := json.Unmarshal([]byte(addJSON), &note); err != nil || note.ID == "" {
		t.Fatalf("decode add JSON: err=%v raw=%s", err, addJSON)
	}

	lsOut := mustRun("", "ls", "--data", dataDir, "--folder", "Projects/Backend")
	if !strings.Contains(lsOut, "Initial Title") || !strings.Contains(lsOut, "Core Design") {
		t.Fatalf("unexpected direct ls output:\n%s", lsOut)
	}

	showOut := mustRun("", "show", note.ShortID, "--data", dataDir)
	if !strings.Contains(showOut, "First body") {
		t.Fatalf("unexpected direct show output:\n%s", showOut)
	}

	// 3. update (positional + --title + [[wikilink]]), edit alias (--file), update stdin (-), --clear-title
	targetPrefix := target.ID[:18]
	notePrefix := note.ID[:18]

	updJSON := mustRun("", "update", notePrefix, "See [[Projects/Backend/Core Design#WAL]] #v2", "--title", "Revised Title", "--data", dataDir, "--json")
	var upd noteops.NoteDetail
	if err := json.Unmarshal([]byte(updJSON), &upd); err != nil {
		t.Fatalf("decode update JSON: %v", err)
	}
	if upd.Title != "Revised Title" || !strings.Contains(upd.PlainText, "Core Design") || len(upd.Outlinks) != 1 || upd.Outlinks[0].NoteID != target.ID {
		t.Fatalf("unexpected update result: %+v", upd)
	}

	mdFile := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(mdFile, []byte("## From File\n\nBody loaded via edit --file"), 0o644); err != nil {
		t.Fatal(err)
	}
	editJSON := mustRun("", "edit", notePrefix, "--file", mdFile, "--data", dataDir, "--json")
	var edited noteops.NoteDetail
	if err := json.Unmarshal([]byte(editJSON), &edited); err != nil || !strings.Contains(edited.Markdown, "Body loaded via edit --file") {
		t.Fatalf("unexpected edit --file result: err=%v raw=%s", err, editJSON)
	}

	stdinJSON := mustRun("Replaced from stdin dash", "update", notePrefix, "-", "--clear-title", "--data", dataDir, "--json")
	var cleared noteops.NoteDetail
	if err := json.Unmarshal([]byte(stdinJSON), &cleared); err != nil || cleared.Title != "" || !strings.Contains(cleared.PlainText, "Replaced from stdin dash") {
		t.Fatalf("unexpected update stdin/--clear-title result: err=%v raw=%s", err, stdinJSON)
	}

	// 4. append & search
	mustRun("", "append", notePrefix, "UniqueDirectKeyword #appended", "--data", dataDir)
	searchOut := mustRun("", "search", "UniqueDirectKeyword", "--data", dataDir)
	if !strings.Contains(searchOut, note.ShortID) {
		t.Fatalf("expected note in direct search output:\n%s", searchOut)
	}

	// 5. board new -> board attach (auto + explicit + mode expanded + idempotent) -> board show -> board detach
	boardJSON := mustRun("", "board", "new", "Offline Board", "--folder", "Projects/Backend", "--data", dataDir, "--json")
	var board struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(boardJSON), &board); err != nil || board.ID == "" {
		t.Fatalf("decode board new JSON: err=%v raw=%s", err, boardJSON)
	}
	boardPrefix := board.ID[:18]

	att1JSON := mustRun("", "board", "attach", boardPrefix, targetPrefix, "--x", "100", "--y", "120", "--mode", "expanded", "--data", dataDir, "--json")
	if !strings.Contains(att1JSON, `"attached_note_ids": [`) || !strings.Contains(att1JSON, target.ID) || !strings.Contains(att1JSON, `"displayMode": "expanded"`) {
		t.Fatalf("unexpected board attach 1 JSON:\n%s", att1JSON)
	}

	att2JSON := mustRun("", "board", "attach", boardPrefix, notePrefix, "--data", dataDir, "--json")
	if !strings.Contains(att2JSON, `"element_count": 2`) {
		t.Fatalf("expected 2 elements after attaching 2nd note, got:\n%s", att2JSON)
	}

	// Idempotent re-attach keeps element_count=2
	att2Again := mustRun("", "board", "attach", boardPrefix, notePrefix, "--data", dataDir, "--json")
	if !strings.Contains(att2Again, `"element_count": 2`) {
		t.Fatalf("expected idempotent re-attach to keep 2 elements, got:\n%s", att2Again)
	}

	boardShow := mustRun("", "board", "show", boardPrefix, "--data", dataDir)
	if !strings.Contains(boardShow, "Attached:  2 notes") {
		t.Fatalf("expected Attached count in board show:\n%s", boardShow)
	}

	detJSON := mustRun("", "board", "detach", boardPrefix, notePrefix, "--data", dataDir, "--json")
	if !strings.Contains(detJSON, `"element_count": 1`) || strings.Contains(detJSON, note.ID) {
		t.Fatalf("expected note detached from board, got:\n%s", detJSON)
	}

	// 6. export -> import into a brand-new offline --data directory
	backupZip := filepath.Join(t.TempDir(), "offline-backup.zip")
	expJSON := mustRun("", "export", "--out", backupZip, "--data", dataDir, "--json")
	var expRes cli.ExportResult
	if err := json.Unmarshal([]byte(expJSON), &expRes); err != nil || expRes.NoteCount != 2 || expRes.WhiteboardCount != 1 {
		t.Fatalf("unexpected direct export result: %+v err=%v", expRes, err)
	}

	importDir := filepath.Join(t.TempDir(), "imported-mote")
	impJSON := mustRun("", "import", backupZip, "--data", importDir, "--json")
	var impRes noteops.ImportResult
	if err := json.Unmarshal([]byte(impJSON), &impRes); err != nil || impRes.NotesCreated != 2 {
		t.Fatalf("unexpected direct import result: %+v err=%v", impRes, err)
	}
}

func TestCLIMCPDirectZeroServer(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "mcp-direct")
	runner := &cli.Runner{}

	// Step 1: initialize + tools/list + create_note + create_whiteboard over `mote mcp --direct --data <dir>`
	in1 := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_note","arguments":{"title":"Agent Note","content":"Zero-server MCP"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"create_whiteboard","arguments":{"title":"Agent Board"}}}`,
		"",
	}, "\n")
	out1, err := runCLIRaw(t, runner, in1, "mcp", "--direct", "--data", dataDir)
	if err != nil {
		t.Fatalf("mote mcp --direct phase1 failed: %v", err)
	}
	lines1 := strings.Split(strings.TrimSpace(out1), "\n")
	if len(lines1) != 4 {
		t.Fatalf("expected 4 JSON-RPC lines, got %d:\n%s", len(lines1), out1)
	}
	if !strings.Contains(lines1[1], `"manage_whiteboards"`) || !strings.Contains(lines1[1], `"attach_note"`) || !strings.Contains(lines1[1], `"get_context_pack"`) {
		t.Fatalf("expected streamlined MCP tools in tools/list: %s", lines1[1])
	}

	parseID := func(line string) string {
		var r struct {
			Result struct {
				StructuredContent struct {
					ID string `json:"id"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.Result.StructuredContent.ID == "" {
			t.Fatalf("missing ID in %s (err=%v)", line, err)
		}
		return r.Result.StructuredContent.ID
	}
	noteID := parseID(lines1[2])
	boardID := parseID(lines1[3])

	// Step 2: update_note + attach_note_to_whiteboard in a second `mote mcp --data <dir>` invocation
	req2a, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "update_note",
			"arguments": map[string]any{"id": noteID[:18], "title": "Agent Note Updated", "content": "Updated body"},
		},
	})
	req2b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      6,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "attach_note_to_whiteboard",
			"arguments": map[string]any{"whiteboard_id": boardID[:18], "note_id": noteID[:18]},
		},
	})
	out2, err := runCLIRaw(t, runner, string(req2a)+"\n"+string(req2b)+"\n", "mcp", "--data", dataDir)
	if err != nil {
		t.Fatalf("mote mcp --data phase2 failed: %v", err)
	}
	if !strings.Contains(out2, "Agent Note Updated") || !strings.Contains(out2, `"attached_note_ids":["`+noteID+`"]`) {
		t.Fatalf("unexpected phase2 output:\n%s", out2)
	}
}

func TestCLIAutoDualModeSwitchingAndExplicitServerError(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "auto-mode")
	t.Setenv("MOTE_DATA_DIR", dataDir)
	t.Setenv("MOTE_SERVER", "")

	// 1. Start a live local Mote server on an ephemeral port; ServeListener writes <dataDir>/server.json.
	cfg := config.Defaults()
	cfg.DataDir = dataDir
	_ = cfg.Finalize()
	store, err := sqlite.Open(context.Background(), cfg.DBPath())
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	ls, err := local.New(cfg.DataDir)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	broker := events.NewBroker()
	sseCh, unsub := broker.Subscribe()
	defer unsub()

	srv := server.New(server.Dependencies{
		Config:      cfg,
		Store:       store,
		Broker:      broker,
		BlobService: blob.NewService(store, ls, cfg.MaxBlobBytes(), cfg.ThumbCacheDir(), cfg.ThumbCacheMB),
		NoteOps:     noteops.NewService(store, broker),
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version:     "0.2.0-auto-test",
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srvCtx, cancelSrv := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() {
		srvDone <- srv.ServeListener(srvCtx, ln)
	}()

	// Wait until server.json discovery file is written and /healthz is serving.
	<-srv.ServerInfoReady()
	deadline := time.Now().Add(3 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		if info, err := config.ReadServerInfo(dataDir); err == nil && info != nil {
			if resp, hErr := http.Get(info.URL + "/healthz"); hErr == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					ready = true
					break
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !ready {
		cancelSrv()
		<-srvDone
		_ = store.Close()
		t.Fatal("local test server did not become ready on /healthz before deadline")
	}

	// 2. Default CLI call (no --server, no --direct, no --data flag) auto-discovers server.json -> HTTP + SSE!
	runner := &cli.Runner{}
	addOnlineOut, err := runCLIRaw(t, runner, "", "add", "--title", "Online Note", "Sent via HTTP")
	if err != nil {
		cancelSrv()
		<-srvDone
		_ = store.Close()
		t.Fatalf("auto-mode online add failed: %v", err)
	}
	if !strings.Contains(addOnlineOut, "Online Note") {
		t.Fatalf("unexpected online add output: %s", addOnlineOut)
	}
	select {
	case evt := <-sseCh:
		if evt.Entity != "note" || evt.Action != "upsert" {
			t.Fatalf("expected SSE note upsert when server online, got %+v", evt)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expected SSE event when local server is online, timed out")
	}

	// 3. Shut down the local server gracefully -> server.json is removed.
	cancelSrv()
	if err := <-srvDone; err != nil {
		t.Fatalf("ServeListener exit: %v", err)
	}
	_ = store.Close()

	// 4. Default CLI call after server shutdown automatically degrades to local SQLite WAL direct mode!
	if _, err := runCLIRaw(t, runner, "", "add", "--title", "Offline Note", "Written directly to SQLite"); err != nil {
		t.Fatalf("auto-mode offline direct add failed: %v", err)
	}
	lsOffline, err := runCLIRaw(t, runner, "", "ls")
	if err != nil {
		t.Fatalf("auto-mode offline ls failed: %v", err)
	}
	if !strings.Contains(lsOffline, "Online Note") || !strings.Contains(lsOffline, "Offline Note") {
		t.Fatalf("expected both online and offline notes in ls:\n%s", lsOffline)
	}

	// 5. Explicit unreachable --server MUST return error and NEVER silently fall back to local SQLite.
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := "http://" + deadLn.Addr().String()
	_ = deadLn.Close()

	if _, err := runCLIRaw(t, runner, "", "--server", deadAddr, "ls"); err == nil {
		t.Fatal("expected error when explicit --server is unreachable, got nil (must not silently fall back)")
	}

	// Same for explicit MOTE_SERVER env var without --direct
	t.Setenv("MOTE_SERVER", deadAddr)
	if _, err := runCLIRaw(t, runner, "", "ls"); err == nil {
		t.Fatal("expected error when explicit MOTE_SERVER is unreachable, got nil")
	}

	// Passing --direct overrides MOTE_SERVER and succeeds directly against local SQLite.
	lsDirect, err := runCLIRaw(t, runner, "", "--direct", "ls")
	if err != nil || !strings.Contains(lsDirect, "Offline Note") {
		t.Fatalf("expected --direct to override unreachable MOTE_SERVER: err=%v out=%s", err, lsDirect)
	}
}

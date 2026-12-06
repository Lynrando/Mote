package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/cli"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func runCLIForHiddenTest(t *testing.T, baseArgs []string, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	r := &cli.Runner{
		In:         bytes.NewReader(nil),
		Out:        &out,
		ErrOut:     &errOut,
		StdinIsTTY: true,
	}
	full := append(append([]string(nil), baseArgs...), args...)
	err := r.Run(context.Background(), full)
	return out.String(), errOut.String(), err
}

func TestCLIHiddenVisibilityCommandsHTTPAndDirect(t *testing.T) {
	for _, mode := range []string{"http", "direct"} {
		t.Run(mode, func(t *testing.T) {
			var baseArgs []string
			if mode == "http" {
				srv := setupCLIServer(t)
				baseArgs = []string{"--server", srv.URL}
			} else {
				baseArgs = []string{"--direct", "--data", t.TempDir()}
			}

			mustRun := func(args ...string) string {
				t.Helper()
				out, errOut, err := runCLIForHiddenTest(t, baseArgs, args...)
				if err != nil {
					t.Fatalf("mote %v failed: %v (stderr=%s)", args, err, errOut)
				}
				return out
			}

			// 1. Create visible and hidden folders.
			mustRun("folder", "create", "Public", "--json")
			rawSecretFolder := mustRun("folder", "create", "Vault", "--hidden", "--json")
			var vaultFolder noteops.FolderInfo
			if err := json.Unmarshal([]byte(rawSecretFolder), &vaultFolder); err != nil {
				t.Fatalf("unmarshal vault folder: %v", err)
			}
			if !vaultFolder.Hidden || !vaultFolder.EffectiveHidden || vaultFolder.HiddenAt == nil {
				t.Fatalf("expected hidden Vault folder, got %+v", vaultFolder)
			}

			// 2. Create visible note, note inside hidden folder (inherited), and directly-hidden note via `mote note create --hidden`.
			rawPubNote := mustRun("add", "--title", "Public Doc", "--folder", "Public", "common_token visible body", "--json")
			var pubNote noteops.NoteDetail
			if err := json.Unmarshal([]byte(rawPubNote), &pubNote); err != nil {
				t.Fatalf("unmarshal pubNote: %v", err)
			}

			rawInhNote := mustRun("add", "--title", "Vault Child", "--folder", "Vault", "common_token inherited body", "--json")
			var inhNote noteops.NoteDetail
			if err := json.Unmarshal([]byte(rawInhNote), &inhNote); err != nil {
				t.Fatalf("unmarshal inhNote: %v", err)
			}
			if inhNote.Hidden || !inhNote.EffectiveHidden {
				t.Fatalf("expected inherited hidden note (hidden=false, effective_hidden=true), got %+v", inhNote.NoteSummary)
			}

			rawDirectNote := mustRun("note", "create", "--title", "Secret Direct", "--hidden", "common_token direct secret", "--json")
			var directNote noteops.NoteDetail
			if err := json.Unmarshal([]byte(rawDirectNote), &directNote); err != nil {
				t.Fatalf("unmarshal directNote: %v", err)
			}
			if !directNote.Hidden || !directNote.EffectiveHidden {
				t.Fatalf("expected direct hidden note, got %+v", directNote.NoteSummary)
			}

			// 3. Default `mote ls` & `mote search` keep normal read access to ALL notes (including hidden) and mark [hidden] in human mode.
			allListJSON := mustRun("ls", "--json")
			var allRes noteops.NoteListResult
			if err := json.Unmarshal([]byte(allListJSON), &allRes); err != nil {
				t.Fatalf("unmarshal allRes: %v", err)
			}
			if allRes.Total != 3 {
				t.Fatalf("expected default `mote ls` to return all 3 notes, got %d", allRes.Total)
			}
			humanList := mustRun("ls")
			if !strings.Contains(humanList, "[hidden]") {
				t.Fatalf("expected human `mote ls` to include [hidden] marker, got:\n%s", humanList)
			}

			// --hidden returns only hidden (direct + inherited = 2); --exclude-hidden returns only visible (1).
			onlyHiddenJSON := mustRun("ls", "--hidden", "--json")
			var onlyRes noteops.NoteListResult
			_ = json.Unmarshal([]byte(onlyHiddenJSON), &onlyRes)
			if onlyRes.Total != 2 {
				t.Fatalf("expected `mote ls --hidden` to return 2 notes, got %d", onlyRes.Total)
			}
			exclHiddenJSON := mustRun("ls", "--exclude-hidden", "--json")
			var exclRes noteops.NoteListResult
			_ = json.Unmarshal([]byte(exclHiddenJSON), &exclRes)
			if exclRes.Total != 1 || exclRes.Notes[0].ID != pubNote.ID {
				t.Fatalf("expected `mote ls --exclude-hidden` to return only Public Doc, got %+v", exclRes.Notes)
			}

			// Passing both --hidden and --exclude-hidden must fail clearly.
			if _, _, err := runCLIForHiddenTest(t, baseArgs, "ls", "--hidden", "--exclude-hidden"); err == nil {
				t.Fatal("expected error when passing both --hidden and --exclude-hidden")
			}

			// Search respects default (all=3), --hidden (2), --exclude-hidden (1).
			var searchAll, searchOnly, searchExcl noteops.NoteListResult
			_ = json.Unmarshal([]byte(mustRun("search", "common_token", "--json")), &searchAll)
			_ = json.Unmarshal([]byte(mustRun("search", "common_token", "--hidden", "--json")), &searchOnly)
			_ = json.Unmarshal([]byte(mustRun("search", "common_token", "--exclude-hidden", "--json")), &searchExcl)
			if searchAll.Total != 3 || searchOnly.Total != 2 || searchExcl.Total != 1 {
				t.Fatalf("unexpected search visibility totals: all=%d only=%d exclude=%d", searchAll.Total, searchOnly.Total, searchExcl.Total)
			}

			// `mote show` reads hidden notes normally and displays Hidden status.
			showHuman := mustRun("show", inhNote.ID)
			if !strings.Contains(showHuman, "Hidden:    inherited") {
				t.Fatalf("expected `Hidden:    inherited` in show output, got:\n%s", showHuman)
			}

			// 4. Toggle visibility via `mote hide` / `mote unhide` & `mote note hide` / `mote note unhide` & `mote folder unhide/hide`.
			mustRun("hide", pubNote.ID, "--json")
			var afterHide noteops.NoteDetail
			_ = json.Unmarshal([]byte(mustRun("show", pubNote.ID, "--json")), &afterHide)
			if !afterHide.Hidden || !afterHide.EffectiveHidden {
				t.Fatalf("expected pubNote hidden after `mote hide`, got %+v", afterHide.NoteSummary)
			}
			mustRun("note", "unhide", pubNote.ID, "--json")
			var afterUnhide noteops.NoteDetail
			_ = json.Unmarshal([]byte(mustRun("show", pubNote.ID, "--json")), &afterUnhide)
			if afterUnhide.Hidden || afterUnhide.EffectiveHidden {
				t.Fatalf("expected pubNote visible after `mote note unhide`, got %+v", afterUnhide.NoteSummary)
			}

			// Folder hide/unhide + folder ls filtering.
			var foldersOnly struct {
				Folders []noteops.FolderInfo `json:"folders"`
			}
			_ = json.Unmarshal([]byte(mustRun("folder", "ls", "--hidden", "--json")), &foldersOnly)
			if len(foldersOnly.Folders) != 1 || foldersOnly.Folders[0].ID != vaultFolder.ID {
				t.Fatalf("expected only Vault in `folder ls --hidden`, got %+v", foldersOnly.Folders)
			}
			mustRun("folder", "unhide", "Vault", "--json")
			_ = json.Unmarshal([]byte(mustRun("show", inhNote.ID, "--json")), &afterUnhide)
			if afterUnhide.EffectiveHidden {
				t.Fatalf("expected Vault Child effective_hidden=false after `folder unhide Vault`, got %+v", afterUnhide.NoteSummary)
			}
			mustRun("folder", "hide", "Vault", "--json")

			// 5. Whiteboards: create --hidden, ls --hidden/--exclude-hidden, unhide/hide.
			var wbVis, wbHid model.Whiteboard
			_ = json.Unmarshal([]byte(mustRun("board", "new", "Public Board", "--json")), &wbVis)
			_ = json.Unmarshal([]byte(mustRun("board", "new", "Hidden Board", "--hidden", "--json")), &wbHid)
			if !wbHid.Hidden || !wbHid.EffectiveHidden {
				t.Fatalf("expected Hidden Board hidden=true, got %+v", wbHid)
			}
			var wbList struct {
				Whiteboards []model.WhiteboardSummary `json:"whiteboards"`
			}
			_ = json.Unmarshal([]byte(mustRun("board", "ls", "--hidden", "--json")), &wbList)
			if len(wbList.Whiteboards) != 1 || wbList.Whiteboards[0].ID != wbHid.ID {
				t.Fatalf("expected 1 board in `board ls --hidden`, got %+v", wbList.Whiteboards)
			}
			mustRun("board", "unhide", wbHid.ID, "--json")
			_ = json.Unmarshal([]byte(mustRun("board", "ls", "--exclude-hidden", "--json")), &wbList)
			if len(wbList.Whiteboards) != 2 {
				t.Fatalf("expected 2 visible boards after `board unhide`, got %d", len(wbList.Whiteboards))
			}
			mustRun("board", "hide", wbHid.ID, "--json")

			// 6. Collections: create --hidden, ls --hidden/--exclude-hidden, hide/unhide.
			var colVis, colHid noteops.CollectionDetail
			_ = json.Unmarshal([]byte(mustRun("collection", "create", "Public Tracker", "--json")), &colVis)
			_ = json.Unmarshal([]byte(mustRun("collection", "create", "Hidden Tracker", "--hidden", "--json")), &colHid)
			if !colHid.Hidden || !colHid.EffectiveHidden {
				t.Fatalf("expected Hidden Tracker hidden=true, got %+v", colHid)
			}
			var colList struct {
				Collections []noteops.CollectionDetail `json:"collections"`
			}
			_ = json.Unmarshal([]byte(mustRun("collection", "ls", "--hidden", "--json")), &colList)
			if len(colList.Collections) != 1 || colList.Collections[0].ID != colHid.ID {
				t.Fatalf("expected 1 collection in `collection ls --hidden`, got %+v", colList.Collections)
			}
			mustRun("collection", "unhide", "Hidden Tracker", "--json")
			_ = json.Unmarshal([]byte(mustRun("collection", "ls", "--exclude-hidden", "--json")), &colList)
			if len(colList.Collections) != 2 {
				t.Fatalf("expected 2 visible collections after `collection unhide`, got %d", len(colList.Collections))
			}
			mustRun("collection", "hide", "Hidden Tracker", "--json")
			_ = json.Unmarshal([]byte(mustRun("collection", "ls", "--hidden", "--json")), &colList)
			if len(colList.Collections) != 1 {
				t.Fatalf("expected 1 hidden collection after re-hide, got %d", len(colList.Collections))
			}
		})
	}
}

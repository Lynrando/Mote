package syncfolder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

func pmParaBlock(id, text string) map[string]any {
	blk := map[string]any{
		"type": "paragraph",
	}
	if id != "" {
		blk["attrs"] = map[string]any{"id": id}
	}
	if text != "" {
		blk["content"] = []any{
			map[string]any{
				"type": "text",
				"text": text,
			},
		}
	}
	return blk
}

func pmDocJSON(t *testing.T, blocks ...map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"type":    "doc",
		"content": blocks,
	})
	if err != nil {
		t.Fatalf("marshal pmDocJSON: %v", err)
	}
	return json.RawMessage(raw)
}

func TestBlockMergeWithStableIDsAndStructuralLCS(t *testing.T) {
	t.Run("ThreeWayWithStableIDsDisjointEditsInsertionsAndDeletions", func(t *testing.T) {
		base := pmDocJSON(t,
			pmParaBlock("blk_1", "Intro v1"),
			pmParaBlock("blk_2", "Keep middle"),
			pmParaBlock("blk_3", "Section C v1"),
			pmParaBlock("blk_4", "Obsolete footer"),
		)
		// Device A modifies blk_1 and inserts blk_a after blk_2.
		local := pmDocJSON(t,
			pmParaBlock("blk_1", "Intro edited by A"),
			pmParaBlock("blk_2", "Keep middle"),
			pmParaBlock("blk_a", "Inserted by A"),
			pmParaBlock("blk_3", "Section C v1"),
			pmParaBlock("blk_4", "Obsolete footer"),
		)
		// Device B modifies blk_3, deletes untouched blk_4, and appends blk_b.
		remote := pmDocJSON(t,
			pmParaBlock("blk_1", "Intro v1"),
			pmParaBlock("blk_2", "Keep middle"),
			pmParaBlock("blk_3", "Section C edited by B"),
			pmParaBlock("blk_b", "Appended by B"),
		)

		mergedAB, okAB := TryMergeNoteBlocks(base, local, remote)
		if !okAB {
			t.Fatal("expected TryMergeNoteBlocks(base, local, remote) to succeed")
		}
		mergedBA, okBA := TryMergeNoteBlocks(base, remote, local)
		if !okBA {
			t.Fatal("expected TryMergeNoteBlocks(base, remote, local) to succeed")
		}
		if !bytes.Equal(mergedAB, mergedBA) {
			t.Fatalf("expected commutative merge:\nAB=%s\nBA=%s", mergedAB, mergedBA)
		}

		plain, _, _, _ := tiptap.ExtractProjection(mergedAB)
		wantLines := []string{
			"Intro edited by A",
			"Keep middle",
			"Inserted by A",
			"Section C edited by B",
			"Appended by B",
		}
		if got := strings.Split(plain, "\n"); strings.Join(got, "|") != strings.Join(wantLines, "|") {
			t.Fatalf("unexpected merged lines: got %v, want %v", got, wantLines)
		}
	})

	t.Run("ThreeWaySameBlockIdenticalSucceedsDifferentOrDeleteConflicts", func(t *testing.T) {
		base := pmDocJSON(t,
			pmParaBlock("blk_1", "Original 1"),
			pmParaBlock("blk_2", "Original 2"),
		)

		// Both modify blk_1 to identical JSON -> clean merge.
		sameA := pmDocJSON(t, pmParaBlock("blk_1", "Agreed update"), pmParaBlock("blk_2", "Original 2"))
		sameB := pmDocJSON(t, pmParaBlock("blk_1", "Agreed update"), pmParaBlock("blk_2", "Original 2"))
		if merged, ok := TryMergeNoteBlocks(base, sameA, sameB); !ok {
			t.Fatal("expected identical same-block modifications to merge cleanly")
		} else {
			plain, _, _, _ := tiptap.ExtractProjection(merged)
			if !strings.Contains(plain, "Agreed update") {
				t.Fatalf("unexpected merged text: %q", plain)
			}
		}

		// Both modify blk_1 to different JSON -> conflict (ok=false).
		diffA := pmDocJSON(t, pmParaBlock("blk_1", "Edit from A"), pmParaBlock("blk_2", "Original 2"))
		diffB := pmDocJSON(t, pmParaBlock("blk_1", "Edit from B"), pmParaBlock("blk_2", "Original 2"))
		if _, ok := TryMergeNoteBlocks(base, diffA, diffB); ok {
			t.Fatal("expected conflicting edits to same block to return ok=false")
		}

		// One modifies blk_2 while the other deletes blk_2 -> conflict (ok=false).
		mod2 := pmDocJSON(t, pmParaBlock("blk_1", "Original 1"), pmParaBlock("blk_2", "Modified 2"))
		del2 := pmDocJSON(t, pmParaBlock("blk_1", "Original 1"))
		if _, ok := TryMergeNoteBlocks(base, mod2, del2); ok {
			t.Fatal("expected modify-vs-delete on same block to return ok=false")
		}
	})

	t.Run("ThreeWayStructuralLCSWithoutBlockIDs", func(t *testing.T) {
		base := pmDocJSON(t,
			pmParaBlock("", "Heading anchor"),
			pmParaBlock("", "First body paragraph"),
			pmParaBlock("", "Divider paragraph"),
			pmParaBlock("", "Second body paragraph"),
		)
		local := pmDocJSON(t,
			pmParaBlock("", "Heading anchor"),
			pmParaBlock("", "First body paragraph edited on A"),
			pmParaBlock("", "Divider paragraph"),
			pmParaBlock("", "Second body paragraph"),
		)
		remote := pmDocJSON(t,
			pmParaBlock("", "Heading anchor"),
			pmParaBlock("", "First body paragraph"),
			pmParaBlock("", "Divider paragraph"),
			pmParaBlock("", "Second body paragraph edited on B"),
		)

		merged, ok := TryMergeNoteBlocks(base, local, remote)
		if !ok {
			t.Fatal("expected structural LCS 3-way merge without IDs to succeed")
		}
		plain, _, _, _ := tiptap.ExtractProjection(merged)
		if !strings.Contains(plain, "First body paragraph edited on A") || !strings.Contains(plain, "Second body paragraph edited on B") {
			t.Fatalf("expected both disjoint structural edits in merged output, got %q", plain)
		}

		// Same block modified differently without IDs -> conflict (ok=false).
		remoteSameSlot := pmDocJSON(t,
			pmParaBlock("", "Heading anchor"),
			pmParaBlock("", "First body paragraph edited differently on B"),
			pmParaBlock("", "Divider paragraph"),
			pmParaBlock("", "Second body paragraph"),
		)
		if _, ok := TryMergeNoteBlocks(base, local, remoteSameSlot); ok {
			t.Fatal("expected conflicting modification to same un-ID'd block to return ok=false")
		}
	})

	t.Run("TwoWayWithoutBaseConcurrentAppendsAndDisjointInsertions", func(t *testing.T) {
		// Shared prefix + concurrent distinct non-empty suffixes -> prefix + ordered(A, B).
		docA := pmDocJSON(t,
			pmParaBlock("", "Shared header"),
			pmParaBlock("", "Shared intro"),
			pmParaBlock("", "Zeta suffix from A"),
		)
		docB := pmDocJSON(t,
			pmParaBlock("", "Shared header"),
			pmParaBlock("", "Shared intro"),
			pmParaBlock("", "Alpha suffix from B"),
		)

		mergedAB, okAB := TryMergeNoteBlocks(nil, docA, docB)
		mergedBA, okBA := TryMergeNoteBlocks(nil, docB, docA)
		if !okAB || !okBA {
			t.Fatalf("expected prefix+append merge without base to succeed (okAB=%v okBA=%v)", okAB, okBA)
		}
		if !bytes.Equal(mergedAB, mergedBA) {
			t.Fatalf("expected deterministic ordering without base:\nAB=%s\nBA=%s", mergedAB, mergedBA)
		}
		plain, _, _, _ := tiptap.ExtractProjection(mergedAB)
		want := "Shared header\nShared intro\nAlpha suffix from B\nZeta suffix from A"
		if plain != want {
			t.Fatalf("unexpected merged prefix+append plain text:\ngot:  %q\nwant: %q", plain, want)
		}

		// Non-overlapping insertions at distinct positions around shared blocks -> clean merge.
		prependA := pmDocJSON(t,
			pmParaBlock("", "Prepended banner"),
			pmParaBlock("", "Shared block 1"),
			pmParaBlock("", "Shared block 2"),
		)
		appendB := pmDocJSON(t,
			pmParaBlock("", "Shared block 1"),
			pmParaBlock("", "Shared block 2"),
			pmParaBlock("", "Appended footer"),
		)
		mergedDisjoint, okDisjoint := TryMergeNoteBlocks(nil, prependA, appendB)
		if !okDisjoint {
			t.Fatal("expected non-overlapping insertions without base to merge cleanly")
		}
		plainDisjoint, _, _, _ := tiptap.ExtractProjection(mergedDisjoint)
		if plainDisjoint != "Prepended banner\nShared block 1\nShared block 2\nAppended footer" {
			t.Fatalf("unexpected disjoint insertion merge text: %q", plainDisjoint)
		}

		// Empty shared prefix -> conflict (ok=false).
		unrelatedA := pmDocJSON(t, pmParaBlock("", "Completely different A"))
		unrelatedB := pmDocJSON(t, pmParaBlock("", "Completely different B"))
		if _, ok := TryMergeNoteBlocks(nil, unrelatedA, unrelatedB); ok {
			t.Fatal("expected completely divergent docs without base to return ok=false")
		}

		// Strict subset (ambiguous deletion vs insertion) -> conflict (ok=false).
		shortDoc := pmDocJSON(t, pmParaBlock("", "Shared header"))
		if _, ok := TryMergeNoteBlocks(nil, shortDoc, docB); ok {
			t.Fatal("expected strict subset without base to return ok=false")
		}

		// Same stable block ID modified differently at tail without base -> conflict (ok=false).
		tailEditA := pmDocJSON(t, pmParaBlock("b1", "Intro"), pmParaBlock("b2", "Tail A"))
		tailEditB := pmDocJSON(t, pmParaBlock("b1", "Intro"), pmParaBlock("b2", "Tail B"))
		if _, ok := TryMergeNoteBlocks(nil, tailEditA, tailEditB); ok {
			t.Fatal("expected same block ID modified differently without base to return ok=false")
		}
	})
}

func TestBlockMergeTwoDeviceSyncEndToEndTitleProjectionsAndLinks(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "block-merge-e2ee-pass-2026"
	syncDir := filepath.Join(t.TempDir(), "BlockMergeVault")

	devA := newE2EEDevice(t, "dev_a", syncDir, pass, fastKDF, 200)
	devB := newE2EEDevice(t, "dev_b", syncDir, pass, fastKDF, 200)

	targetNote, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Architecture ADR",
		Content: "Target note body.",
	})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}

	coverBlob, err := devB.blobSvc.Upload(ctx, "image/png", bytes.NewReader([]byte("\x89PNG\r\n\x1a\nMERGE_COVER_IMAGE_PAYLOAD_1234")), nil, nil)
	if err != nil {
		t.Fatalf("Upload cover blob: %v", err)
	}

	baseDoc := pmDocJSON(t,
		pmParaBlock("blk_p1", "Paragraph one original"),
		pmParaBlock("blk_p2", "Paragraph two anchor"),
		pmParaBlock("blk_p3", "Paragraph three original"),
	)
	note, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
		Title:       "Roadmap Draft",
		ContentJSON: baseDoc,
	})
	if err != nil {
		t.Fatalf("CreateNote roadmap: %v", err)
	}

	// Sync initial baseline across devA and devB.
	if _, err := devA.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devA initial sync: %v", err)
	}
	if _, err := devB.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devB initial sync: %v", err)
	}

	// Concurrent offline edits:
	// - Device A updates Title ("Roadmap Draft" -> "Roadmap Final"), edits blk_p1, and inserts a noteLink to targetNote.
	// - Device B leaves Title untouched, edits blk_p3, and appends a moteImage referencing coverBlob.SHA256.
	docA := pmDocJSON(t,
		pmParaBlock("blk_p1", "Paragraph one updated by Device A"),
		map[string]any{
			"type":  "paragraph",
			"attrs": map[string]any{"id": "blk_link_a"},
			"content": []any{
				map[string]any{"type": "text", "text": "See "},
				map[string]any{
					"type": "noteLink",
					"attrs": map[string]any{
						"targetId": targetNote.ID,
						"label":    targetNote.Title,
					},
				},
			},
		},
		pmParaBlock("blk_p2", "Paragraph two anchor"),
		pmParaBlock("blk_p3", "Paragraph three original"),
	)
	newTitle := "Roadmap Final"
	if _, err := devA.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{
		Title:       &newTitle,
		ContentJSON: &docA,
	}); err != nil {
		t.Fatalf("devA UpdateNote: %v", err)
	}

	time.Sleep(5 * time.Millisecond)
	docB := pmDocJSON(t,
		pmParaBlock("blk_p1", "Paragraph one original"),
		pmParaBlock("blk_p2", "Paragraph two anchor"),
		pmParaBlock("blk_p3", "Paragraph three updated by Device B"),
		map[string]any{
			"type": "moteImage",
			"attrs": map[string]any{
				"id":      "blk_img_b",
				"sha256":  coverBlob.SHA256,
				"alt":     "Cover diagram",
				"caption": "Architecture diagram",
			},
		},
	)
	if _, err := devB.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{
		ContentJSON: &docB,
	}); err != nil {
		t.Fatalf("devB UpdateNote: %v", err)
	}

	// Synchronize both devices until converged.
	repA1, err := devA.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devA SyncNow 1: %v", err)
	}
	repB1, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB SyncNow 1: %v", err)
	}
	repA2, err := devA.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devA SyncNow 2: %v", err)
	}
	repB2, err := devB.mgr.SyncNow(ctx)
	if err != nil {
		t.Fatalf("devB SyncNow 2: %v", err)
	}

	totalConflicts := repA1.ConflictsSaved + repB1.ConflictsSaved + repA2.ConflictsSaved + repB2.ConflictsSaved
	if totalConflicts != 0 {
		t.Fatalf("expected 0 ConflictsSaved on lossless 3-way block merge, got %d (A1=%+v B1=%+v A2=%+v B2=%+v)",
			totalConflicts, repA1, repB1, repA2, repB2)
	}

	// Verify zero sync_conflict revisions exist on either device.
	for label, st := range map[string]*db.SQLStore{"devA": devA.store, "devB": devB.store} {
		revs, err := st.ListNoteRevisions(ctx, note.ID, 50)
		if err != nil {
			t.Fatalf("%s ListNoteRevisions: %v", label, err)
		}
		for _, r := range revs {
			if r.Reason == "sync_conflict" {
				t.Fatalf("%s unexpectedly spawned sync_conflict revision: %+v", label, r)
			}
		}
	}

	// Verify converged Note Title, ContentJSON, PlainText, Excerpt, CoverBlobHash, and rebuilt note_links on both devices + fresh devC!
	devC := newE2EEDevice(t, "dev_c", syncDir, pass, fastKDF, 200)
	if _, err := devC.mgr.SyncNow(ctx); err != nil {
		t.Fatalf("devC SyncNow: %v", err)
	}

	for label, st := range map[string]*db.SQLStore{"devA": devA.store, "devB": devB.store, "devC": devC.store} {
		got, err := st.GetNote(ctx, note.ID)
		if err != nil || got == nil {
			t.Fatalf("%s GetNote: %v", label, err)
		}
		if got.Title != "Roadmap Final" {
			t.Fatalf("%s Title = %q, want %q", label, got.Title, "Roadmap Final")
		}
		if got.CoverBlobHash != coverBlob.SHA256 {
			t.Fatalf("%s CoverBlobHash = %q, want %q", label, got.CoverBlobHash, coverBlob.SHA256)
		}
		for _, snippet := range []string{
			"Paragraph one updated by Device A",
			"Paragraph two anchor",
			"Paragraph three updated by Device B",
			"Architecture diagram",
		} {
			if !strings.Contains(got.PlainText, snippet) {
				t.Fatalf("%s PlainText missing %q: %q", label, snippet, got.PlainText)
			}
		}
		if got.Excerpt == "" {
			t.Fatalf("%s Excerpt was not recomputed", label)
		}
		backlinks, err := st.ListBacklinks(ctx, targetNote.ID)
		if err != nil {
			t.Fatalf("%s ListBacklinks: %v", label, err)
		}
		foundLink := false
		for _, bl := range backlinks {
			if bl.SourceNoteID == note.ID {
				foundLink = true
				break
			}
		}
		if !foundLink {
			t.Fatalf("%s expected rebuilt note_links backlink from %s to %s, got %+v", label, note.ID, targetNote.ID, backlinks)
		}
	}

	// Verify conflicting concurrent title edits on both devices fall back safely to sync_conflict!
	titleA := "Conflicting Title A"
	if _, err := devA.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &titleA}); err != nil {
		t.Fatalf("devA conflicting title update: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	titleB := "Conflicting Title B"
	if _, err := devB.ops.UpdateNote(ctx, note.ID, noteops.UpdateNoteInput{Title: &titleB}); err != nil {
		t.Fatalf("devB conflicting title update: %v", err)
	}
	rA, _ := devA.mgr.SyncNow(ctx)
	rB, _ := devB.mgr.SyncNow(ctx)
	rA2, _ := devA.mgr.SyncNow(ctx)
	if rA.ConflictsSaved+rB.ConflictsSaved+rA2.ConflictsSaved == 0 {
		t.Fatal("expected concurrent conflicting title edits to trigger safe sync_conflict fallback")
	}
}

func countFilesWithExt(t *testing.T, dir, ext string) int {
	t.Helper()
	count := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ext) {
			count++
		}
		return nil
	})
	return count
}

func TestGCSnapshotsChunksBlobsDryRunAndZeroDataLoss(t *testing.T) {
	ctx := context.Background()
	fastKDF := &Argon2Params{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	pass := "gc-e2ee-test-passphrase-2026"

	t.Run("LockedCheckAndAutoSnapshotCompactionWhenZeroSnapshotsExist", func(t *testing.T) {
		syncDir := filepath.Join(t.TempDir(), "GCCompactVault")
		devA := newE2EEDevice(t, "dev_gc_a", syncDir, pass, fastKDF, 500) // high threshold -> 0 auto snapshots

		for i := 0; i < 3; i++ {
			if _, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
				Title:   fmt.Sprintf("Chunk Note %d", i+1),
				Content: fmt.Sprintf("Body for chunk note %d", i+1),
			}); err != nil {
				t.Fatalf("CreateNote %d: %v", i+1, err)
			}
			if _, err := devA.mgr.SyncNow(ctx); err != nil {
				t.Fatalf("SyncNow %d: %v", i+1, err)
			}
		}

		if snaps := countFilesWithExt(t, filepath.Join(syncDir, "snapshots"), SnapshotFileExt); snaps != 0 {
			t.Fatalf("expected 0 snapshots before GC, got %d", snaps)
		}
		initialChunks := countFilesWithExt(t, filepath.Join(syncDir, "ops"), ChunkFileExt)
		if initialChunks < 3 {
			t.Fatalf("expected >= 3 chunks before GC, got %d", initialChunks)
		}

		// Lock manager -> GC MUST fail with ErrSyncLocked.
		if err := devA.mgr.Lock(ctx); err != nil {
			t.Fatalf("Lock: %v", err)
		}
		if _, err := devA.mgr.GC(ctx, GCOptions{}); !errors.Is(err, ErrSyncLocked) {
			t.Fatalf("expected ErrSyncLocked when vault is locked, got %v", err)
		}
		if _, err := devA.mgr.Unlock(ctx, PassphraseCredential(pass)); err != nil {
			t.Fatalf("Unlock: %v", err)
		}

		// Dry-run when 0 snapshots exist must NOT create snapshots or delete chunks.
		dryRep, err := devA.mgr.GC(ctx, GCOptions{DryRun: true})
		if err != nil {
			t.Fatalf("GC(DryRun=true): %v", err)
		}
		if !dryRep.DryRun || dryRep.SnapshotCompacted || dryRep.DeletedChunks != 0 {
			t.Fatalf("unexpected dry-run report with 0 existing snapshots: %+v", dryRep)
		}
		if snaps := countFilesWithExt(t, filepath.Join(syncDir, "snapshots"), SnapshotFileExt); snaps != 0 {
			t.Fatalf("dry-run must not write snapshot files, found %d", snaps)
		}

		// Real GC compacts 1 up-to-date snapshot and prunes all 3 superseded chunks!
		realRep, err := devA.mgr.GC(ctx, GCOptions{DryRun: false})
		if err != nil {
			t.Fatalf("GC(DryRun=false): %v", err)
		}
		if !realRep.SnapshotCompacted || realRep.RetainedSnapshots != 1 || realRep.DeletedChunks != initialChunks || realRep.ReclaimedBytes <= 0 {
			t.Fatalf("unexpected real GC compaction report: %+v (initialChunks=%d)", realRep, initialChunks)
		}
		if snaps := countFilesWithExt(t, filepath.Join(syncDir, "snapshots"), SnapshotFileExt); snaps != 1 {
			t.Fatalf("expected 1 compacted snapshot on disk, got %d", snaps)
		}
		if remChunks := countFilesWithExt(t, filepath.Join(syncDir, "ops"), ChunkFileExt); remChunks != 0 {
			t.Fatalf("expected 0 remaining chunks after compaction GC, got %d", remChunks)
		}

		// Fresh Device B joining after GC must recover all 3 notes from the compacted snapshot!
		devB := newE2EEDevice(t, "dev_gc_b", syncDir, pass, fastKDF, 500)
		if _, err := devB.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devB SyncNow: %v", err)
		}
		notesB, err := devB.store.ListNotes(ctx)
		if err != nil {
			t.Fatalf("devB ListNotes: %v", err)
		}
		if len(notesB) != 3 {
			t.Fatalf("expected fresh device to recover all 3 notes after GC, got %d", len(notesB))
		}
	})

	t.Run("MultiSnapshotRetentionWatermarkSafetyAndAllBlobReferenceSources", func(t *testing.T) {
		syncDir := filepath.Join(t.TempDir(), "GCFullVault")
		devA := newE2EEDevice(t, "dev_full_a", syncDir, pass, fastKDF, 500)

		uploadPNG := func(tag string) string {
			payload := []byte("\x89PNG\r\n\x1a\nBLOB_PAYLOAD_" + tag + "_" + strings.Repeat("X", 256))
			up, err := devA.blobSvc.Upload(ctx, "image/png", bytes.NewReader(payload), nil, nil)
			if err != nil {
				t.Fatalf("upload %s: %v", tag, err)
			}
			return up.SHA256
		}

		shaLiveImg := uploadPNG("LIVE_IMAGE")
		shaLiveHTML := uploadPNG("LIVE_HTML_ASSET")
		shaTrashed := uploadPNG("TRASHED_NOTE_IMAGE")
		shaRevisionOnly := uploadPNG("REVISION_ONLY_IMAGE")
		shaWhiteboard := uploadPNG("WHITEBOARD_SCENE_ASSET")
		shaAnchorSnapOnly := uploadPNG("ANCHOR_SNAP2_IMAGE")
		shaOrphanDeletedSnap1 := uploadPNG("ORPHAN_DELETED_SNAP1_IMAGE")

		// 1. Create temporary note referencing shaOrphanDeletedSnap1 -> sync -> write Snapshot 1.
		orphanNote, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title: "Ephemeral Snap1 Note",
			ContentJSON: pmDocJSON(t, map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": shaOrphanDeletedSnap1},
			}),
		})
		if err != nil {
			t.Fatalf("CreateNote orphanNote: %v", err)
		}
		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow step 1: %v", err)
		}

		writeManualSnapshot := func() string {
			devA.mgr.syncMu.Lock()
			defer devA.mgr.syncMu.Unlock()
			manifest, kr, err := devA.mgr.ensureActiveKeyringLocked(ctx, devA.mgr.transport)
			if err != nil {
				t.Fatalf("ensureActiveKeyringLocked: %v", err)
			}
			time.Sleep(5 * time.Millisecond)
			name, frame, shaHex, snapHLC, wm, err := encodeEncryptedSnapshotFromStore(ctx, devA.store, manifest.VaultID, "dev_full_a", kr)
			if err != nil {
				t.Fatalf("encodeEncryptedSnapshotFromStore: %v", err)
			}
			if err := devA.mgr.transport.WriteSnapshot(ctx, name, frame); err != nil {
				t.Fatalf("WriteSnapshot: %v", err)
			}
			wmRaw, _ := encodeSnapshotWatermarks(wm)
			_ = devA.store.WithSyncReplayTx(ctx, func(tx db.Tx) error {
				syncTx := tx.(db.TxSyncOps)
				_ = syncTx.MarkSyncFileApplied(ctx, "_snapshots", name, shaHex, time.Now().UnixMilli())
				_ = syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotHLC, snapHLC)
				if wmRaw != "" {
					_ = syncTx.SetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks, wmRaw)
				}
				return nil
			})
			return name
		}

		snap1Name := writeManualSnapshot()

		// 2. Permanently delete orphanNote, create snap2Note (referencing shaAnchorSnapOnly),
		// liveNote (initially referencing shaRevisionOnly, then updated to shaLiveImg + shaLiveHTML so shaRevisionOnly lives ONLY in note_revisions!),
		// trashedNote (soft-deleted, referencing shaTrashed), and whiteboard (referencing shaWhiteboard).
		if _, err := devA.ops.DeleteNote(ctx, orphanNote.ID, true); err != nil {
			t.Fatalf("permanent DeleteNote orphanNote: %v", err)
		}

		snap2Note, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title: "Snap2 Retained Note",
			ContentJSON: pmDocJSON(t, map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": shaAnchorSnapOnly},
			}),
		})
		if err != nil {
			t.Fatalf("CreateNote snap2Note: %v", err)
		}

		liveNote, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title: "Live Rich Note",
			ContentJSON: pmDocJSON(t, map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": shaRevisionOnly},
			}),
		})
		if err != nil {
			t.Fatalf("CreateNote liveNote: %v", err)
		}
		// Update liveNote -> auto-snapshots shaRevisionOnly into note_revisions, while live ContentJSON references shaLiveImg and shaLiveHTML!
		updatedLiveDoc := pmDocJSON(t,
			map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": shaLiveImg},
			},
			map[string]any{
				"type": "htmlBlock",
				"attrs": map[string]any{
					"html": fmt.Sprintf(`<div><img src="assets/%s.png" /></div>`, shaLiveHTML),
				},
			},
		)
		if _, err := devA.ops.UpdateNote(ctx, liveNote.ID, noteops.UpdateNoteInput{
			ContentJSON: &updatedLiveDoc,
		}); err != nil {
			t.Fatalf("UpdateNote liveNote: %v", err)
		}

		trashedNote, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title: "Trashed Note With Blob",
			ContentJSON: pmDocJSON(t, map[string]any{
				"type":  "moteImage",
				"attrs": map[string]any{"sha256": shaTrashed},
			}),
		})
		if err != nil {
			t.Fatalf("CreateNote trashedNote: %v", err)
		}
		if _, err := devA.ops.DeleteNote(ctx, trashedNote.ID, false); err != nil {
			t.Fatalf("soft DeleteNote trashedNote: %v", err)
		}

		wbScene := json.RawMessage(fmt.Sprintf(`{"version":1,"viewport":{"x":0,"y":0,"zoom":1},"elements":[{"id":"el_1","type":"image","x":0,"y":0,"width":100,"height":100,"assetHash":%q}]}`, shaWhiteboard))
		if _, err := devA.ops.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
			Title:     "Asset Board",
			SceneJSON: wbScene,
		}); err != nil {
			t.Fatalf("CreateWhiteboard: %v", err)
		}

		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow step 2: %v", err)
		}
		snap2Name := writeManualSnapshot()

		// 3. Permanently delete snap2Note AFTER snap2 (so shaAnchorSnapOnly is ONLY referenced inside retained snap2!),
		// sync chunk 3, write Snapshot 3, then add postSnap3Note and sync chunk 4 (which is NEWER than snap3 and snap2!).
		if _, err := devA.ops.DeleteNote(ctx, snap2Note.ID, true); err != nil {
			t.Fatalf("permanent DeleteNote snap2Note: %v", err)
		}
		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow step 3: %v", err)
		}
		snap3Name := writeManualSnapshot()

		postNote, err := devA.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:   "Post Snapshot 3 Note",
			Content: "Created after snap3; chunk must NOT be pruned!",
		})
		if err != nil {
			t.Fatalf("CreateNote postNote: %v", err)
		}
		if _, err := devA.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("SyncNow step 4: %v", err)
		}

		// Also drop a standalone unreferenced .moteblob file directly under blobs/ff/ee/.
		extraOrphanBlobID := strings.Repeat("f", 64)
		extraOrphanPath := filepath.Join(syncDir, "blobs", "ff", "ee", extraOrphanBlobID+BlobFileExt)
		if err := os.MkdirAll(filepath.Dir(extraOrphanPath), 0o755); err != nil {
			t.Fatalf("MkdirAll extra orphan: %v", err)
		}
		if err := os.WriteFile(extraOrphanPath, bytes.Repeat([]byte("O"), 128), 0o644); err != nil {
			t.Fatalf("WriteFile extra orphan: %v", err)
		}

		// Also push a chunk from a second device devB that was NOT yet pulled into snap2/snap3 watermarks!
		devB := newE2EEDevice(t, "dev_full_b", syncDir, pass, fastKDF, 500)
		if _, err := devB.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devB initial SyncNow: %v", err)
		}
		unpulledBNote, err := devB.ops.CreateNote(ctx, noteops.CreateNoteInput{
			Title:   "Delayed Device B Note",
			Content: "Must survive GC watermark check!",
		})
		if err != nil {
			t.Fatalf("devB CreateNote: %v", err)
		}
		if _, err := devB.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devB push SyncNow: %v", err)
		}

		snapsBefore := countFilesWithExt(t, filepath.Join(syncDir, "snapshots"), SnapshotFileExt)
		chunksBefore := countFilesWithExt(t, filepath.Join(syncDir, "ops"), ChunkFileExt)
		blobsBefore := countFilesWithExt(t, filepath.Join(syncDir, "blobs"), BlobFileExt)
		if snapsBefore != 3 {
			t.Fatalf("expected 3 snapshots before GC, got %d", snapsBefore)
		}

		// 4. Dry-Run GC (KeepSnapshots=0 -> defaults to 2: retains snap2 + snap3, deletes snap1,
		// deletes dev_full_a chunks <= snap2 (chunks 1 & 2), retains dev_full_a chunks 3 & 4 and dev_full_b chunk 1,
		// deletes shaOrphanDeletedSnap1 + extraOrphanBlobID (2 orphan blobs), retains all 6 referenced blobs!).
		dryRep, err := devA.mgr.GC(ctx, GCOptions{DryRun: true, KeepSnapshots: 0})
		if err != nil {
			t.Fatalf("GC dry-run: %v", err)
		}
		if !dryRep.DryRun || dryRep.RetainedSnapshots != 2 || dryRep.DeletedSnapshots != 1 ||
			dryRep.DeletedChunks != 2 || dryRep.DeletedBlobs != 2 || dryRep.ReclaimedBytes <= 0 {
			t.Fatalf("unexpected dry-run GCReport: %+v", dryRep)
		}
		// Verify dry-run removed ZERO files on disk!
		if countFilesWithExt(t, filepath.Join(syncDir, "snapshots"), SnapshotFileExt) != snapsBefore ||
			countFilesWithExt(t, filepath.Join(syncDir, "ops"), ChunkFileExt) != chunksBefore ||
			countFilesWithExt(t, filepath.Join(syncDir, "blobs"), BlobFileExt) != blobsBefore {
			t.Fatal("DryRun=true modified files on disk!")
		}

		// 5. Real GC with KeepSnapshots=0 (defaults to 2) -> exact same counts and ReclaimedBytes as dry-run!
		realRep, err := devA.mgr.GC(ctx, GCOptions{DryRun: false, KeepSnapshots: 0})
		if err != nil {
			t.Fatalf("GC real run: %v", err)
		}
		if realRep.DryRun ||
			realRep.RetainedSnapshots != dryRep.RetainedSnapshots ||
			realRep.DeletedSnapshots != dryRep.DeletedSnapshots ||
			realRep.DeletedChunks != dryRep.DeletedChunks ||
			realRep.DeletedBlobs != dryRep.DeletedBlobs ||
			realRep.ReclaimedBytes != dryRep.ReclaimedBytes {
			t.Fatalf("real GCReport %+v did not match dry-run GCReport %+v", realRep, dryRep)
		}

		// Verify snap1 was removed while snap2 and snap3 remain.
		if _, err := os.Stat(filepath.Join(syncDir, "snapshots", snap1Name)); !os.IsNotExist(err) {
			t.Fatalf("expected old snapshot %s to be deleted", snap1Name)
		}
		for _, kept := range []string{snap2Name, snap3Name} {
			if _, err := os.Stat(filepath.Join(syncDir, "snapshots", kept)); err != nil {
				t.Fatalf("expected retained snapshot %s to remain on disk: %v", kept, err)
			}
		}

		// Verify all 6 referenced blobs still exist remotely while the 2 orphans are gone!
		devA.mgr.mu.RLock()
		kr := devA.mgr.keyring
		devA.mgr.mu.RUnlock()
		for label, sha := range map[string]string{
			"liveImg":        shaLiveImg,
			"liveHTML":       shaLiveHTML,
			"trashed":        shaTrashed,
			"revisionOnly":   shaRevisionOnly,
			"whiteboard":     shaWhiteboard,
			"anchorSnapOnly": shaAnchorSnapOnly,
		} {
			obfID, _ := kr.ObfuscateBlobID(sha)
			exists, err := devA.mgr.transport.StatBlob(ctx, obfID)
			if err != nil || !exists {
				t.Fatalf("expected referenced blob %s (%s) to survive GC (exists=%v err=%v)", label, sha[:12], exists, err)
			}
		}
		obfDeleted, _ := kr.ObfuscateBlobID(shaOrphanDeletedSnap1)
		if exists, _ := devA.mgr.transport.StatBlob(ctx, obfDeleted); exists {
			t.Fatalf("expected unreferenced blob %s from pruned snap1 to be deleted", shaOrphanDeletedSnap1[:12])
		}
		if _, err := os.Stat(extraOrphanPath); !os.IsNotExist(err) {
			t.Fatalf("expected standalone orphan .moteblob to be deleted")
		}

		// 6. Fresh Device C joining from scratch after GC must recover liveNote, trashedNote, postNote,
		// unpulledBNote, whiteboard, and live blobs with ZERO data loss!
		devC := newE2EEDevice(t, "dev_full_c", syncDir, pass, fastKDF, 500)
		if _, err := devC.mgr.SyncNow(ctx); err != nil {
			t.Fatalf("devC SyncNow after GC: %v", err)
		}
		for _, wantID := range []string{liveNote.ID, trashedNote.ID, postNote.ID, unpulledBNote.ID} {
			if got, err := devC.store.GetNote(ctx, wantID); err != nil || got == nil {
				t.Fatalf("devC missing note %s after GC (got=%v err=%v)", wantID, got, err)
			}
		}
		if gotDeleted, _ := devC.store.GetNote(ctx, orphanNote.ID); gotDeleted != nil {
			t.Fatalf("permanently deleted note resurrected on devC: %+v", gotDeleted)
		}
	})
}

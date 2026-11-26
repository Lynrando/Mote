package crdt_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/crdt"
	"github.com/Lynrando/Mote/internal/service/hub"
	syncsvc "github.com/Lynrando/Mote/internal/service/sync"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestEditWinsDualEventRevival(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "crdt_revive.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	h := hub.New()
	syncService := syncsvc.NewService(store, h, 30)
	crdtService := crdt.NewService(store, h, 30)

	// Create and soft-delete a note via sync/push.
	delAt := int64(1_764_201_600_100)
	delHLC := "1764201600100-0000-deva0000"
	noteRaw, _ := json.Marshal(model.Note{
		ID:         "note-revive",
		Title:      "Old Title",
		TitleHLC:   "1764201600050-0000-deva0000",
		UpdatedHLC: delHLC,
		DeletedAt:  &delAt,
		DeletedHLC: &delHLC,
	})
	pushRes, err := syncService.Push(ctx, "dev-a", []syncsvc.PushOp{
		{OpID: "op-del-note", EntityType: "note_meta", EntityID: "note-revive", HLC: delHLC, Payload: noteRaw},
	})
	if err != nil {
		t.Fatalf("push deleted note: %v", err)
	}
	sinceBefore := pushRes.LatestServerSeq

	// Another offline device appends a CRDT update to the soft-deleted note!
	updRes, err := crdtService.AppendUpdate(ctx, "note-revive", "dev-b", crdt.AppendUpdateRequest{
		OpID:      "op-crdt-revive-1",
		UpdateB64: b64([]byte("opaque-yjs-update-bytes")),
		Projection: &crdt.ProjectionInput{
			Title:     "Revived Title",
			PlainText: "Revived content",
			Excerpt:   "Revived content",
			HLC:       "1764201600200-0000-devb0000",
		},
	})
	if err != nil {
		t.Fatalf("AppendUpdate: %v", err)
	}
	if updRes.ServerSeq != updRes.CRDTSeq+1 {
		t.Fatalf("expected dual events (crdt_notice + note_meta), got crdt_seq=%d server_seq=%d", updRes.CRDTSeq, updRes.ServerSeq)
	}

	// Verify BOTH crdt_notice AND note_meta sync_events were recorded in the same transaction.
	pullRes, err := syncService.Pull(ctx, "dev-a", sinceBefore, 10)
	if err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if len(pullRes.Events) != 2 {
		t.Fatalf("expected 2 sync_events (crdt_notice + note_meta), got %d: %+v", len(pullRes.Events), pullRes.Events)
	}
	if pullRes.Events[0].Kind != "crdt_notice" || pullRes.Events[0].EntityType != "note_crdt" {
		t.Fatalf("event[0] expected crdt_notice/note_crdt, got %+v", pullRes.Events[0])
	}
	if pullRes.Events[1].Kind != "meta" || pullRes.Events[1].EntityType != "note_meta" {
		t.Fatalf("event[1] expected meta/note_meta, got %+v", pullRes.Events[1])
	}

	var revivedNote model.Note
	if err := json.Unmarshal(pullRes.Events[1].Payload, &revivedNote); err != nil {
		t.Fatalf("unmarshal revived note event: %v", err)
	}
	if revivedNote.DeletedAt != nil {
		t.Fatalf("expected revived note deleted_at=nil, got %v", *revivedNote.DeletedAt)
	}
	if revivedNote.RevivedHLC == nil || model.CompareHLC(*revivedNote.RevivedHLC, delHLC) <= 0 {
		t.Fatalf("expected revived_hlc > deleted_hlc (%s), got %v", delHLC, revivedNote.RevivedHLC)
	}
}

func TestSnapshotValidationShrinkGuardRetentionAnd72hDelayedPrune(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "crdt_snap.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	crdtSvc := crdt.NewService(store, nil, 30)
	now := time.UnixMilli(1_764_201_600_000)
	crdtSvc.SetNowFunc(func() time.Time { return now })

	// Append 5 updates (each 32KB so total >= 128KB triggers should_compact=true).
	chunk := bytes.Repeat([]byte("x"), 32*1024)
	var seqs []int64
	var lastCompact bool
	for i := 0; i < 5; i++ {
		res, err := crdtSvc.AppendUpdate(ctx, "note-snap", "dev-a", crdt.AppendUpdateRequest{
			OpID:      fmt.Sprintf("op-u-%d", i),
			UpdateB64: b64(chunk),
		})
		if err != nil {
			t.Fatalf("AppendUpdate #%d: %v", i, err)
		}
		seqs = append(seqs, res.CRDTSeq)
		lastCompact = res.ShouldCompact
	}
	if !lastCompact {
		t.Fatal("expected should_compact=true once updates reach >=128KB")
	}

	snap1Bytes := bytes.Repeat([]byte("S"), 1000)
	// Reject wrong SHA-256
	if _, err := crdtSvc.SaveSnapshot(ctx, "note-snap", "dev-a", crdt.SaveSnapshotRequest{
		CoversSeq:      seqs[1],
		PrevCoversSeq:  0,
		SnapshotB64:    b64(snap1Bytes),
		SnapshotSHA256: "0000000000000000000000000000000000000000000000000000000000000000",
	}); !crdt.IsBadRequest(err) {
		t.Fatalf("expected BadRequestError on sha256 mismatch, got %v", err)
	}

	// Reject covers_seq > max(crdt_seq)
	if _, err := crdtSvc.SaveSnapshot(ctx, "note-snap", "dev-a", crdt.SaveSnapshotRequest{
		CoversSeq:      seqs[4] + 10,
		PrevCoversSeq:  0,
		SnapshotB64:    b64(snap1Bytes),
		SnapshotSHA256: shaHex(snap1Bytes),
	}); !crdt.IsBadRequest(err) {
		t.Fatalf("expected BadRequestError on covers_seq > max, got %v", err)
	}

	// Valid snapshot #1 covering seqs[1]
	r1, err := crdtSvc.SaveSnapshot(ctx, "note-snap", "dev-a", crdt.SaveSnapshotRequest{
		CoversSeq:      seqs[1],
		PrevCoversSeq:  0,
		SnapshotB64:    b64(snap1Bytes),
		StateVectorB64: b64([]byte("sv1")),
		SnapshotSHA256: shaHex(snap1Bytes),
	})
	if err != nil || !r1.PruneEligible {
		t.Fatalf("SaveSnapshot #1: res=%+v err=%v", r1, err)
	}

	// Optimistic lock mismatch (prev_covers_seq=0 when current is seqs[1]) -> 409 SnapshotConflictError
	if _, err := crdtSvc.SaveSnapshot(ctx, "note-snap", "dev-b", crdt.SaveSnapshotRequest{
		CoversSeq:      seqs[2],
		PrevCoversSeq:  0,
		SnapshotB64:    b64(snap1Bytes),
		SnapshotSHA256: shaHex(snap1Bytes),
	}); err == nil {
		t.Fatal("expected SnapshotConflictError")
	} else if sc, ok := crdt.AsSnapshotConflict(err); !ok || sc.CurrentCoversSeq != seqs[1] {
		t.Fatalf("expected SnapshotConflictError(current=%d), got %v", seqs[1], err)
	}

	// Shrink >80% guard: 100 bytes vs 1000 bytes (90% shrink) without allow_shrink -> stored with prune_eligible=false!
	tinySnap := bytes.Repeat([]byte("t"), 100)
	r2, err := crdtSvc.SaveSnapshot(ctx, "note-snap", "dev-a", crdt.SaveSnapshotRequest{
		CoversSeq:      seqs[2],
		PrevCoversSeq:  seqs[1],
		SnapshotB64:    b64(tinySnap),
		SnapshotSHA256: shaHex(tinySnap),
		AllowShrink:    false,
	})
	if err != nil {
		t.Fatalf("SaveSnapshot #2 shrink: %v", err)
	}
	if r2.PruneEligible {
		t.Fatal("expected prune_eligible=false for >80% shrink without allow_shrink")
	}

	// GetState?after_seq=0 should return snapshot #2 (covers_seq=seqs[2]) + updates > seqs[2] (seqs[3], seqs[4]).
	st0, err := crdtSvc.GetState(ctx, "note-snap", 0)
	if err != nil {
		t.Fatalf("GetState(0): %v", err)
	}
	if st0.SnapshotB64 == "" || st0.CoversSeq != seqs[2] || len(st0.Updates) != 2 {
		t.Fatalf("unexpected GetState(0): covers=%d updates=%d hasSnap=%v", st0.CoversSeq, len(st0.Updates), st0.SnapshotB64 != "")
	}

	// GetState?after_seq=seqs[2] should omit snapshot and only return updates > seqs[2].
	st2, err := crdtSvc.GetState(ctx, "note-snap", seqs[2])
	if err != nil {
		t.Fatalf("GetState(seqs[2]): %v", err)
	}
	if st2.SnapshotB64 != "" || len(st2.Updates) != 2 {
		t.Fatalf("expected no snapshot and 2 updates when after_seq == covers_seq, got %+v", st2)
	}

	// Verify 72h delayed pruning: at +71h, NO updates are pruned.
	now = now.Add(71 * time.Hour)
	pruned71, err := crdtSvc.PruneOldUpdates(ctx)
	if err != nil || pruned71 != 0 {
		t.Fatalf("expected 0 updates pruned at 71h, got %d (err=%v)", pruned71, err)
	}

	// At +73h, ONLY updates <= seqs[1] (from prune_eligible=true snapshot #1) are pruned!
	// seqs[2] was covered only by prune_eligible=false snapshot #2, so seqs[2] MUST survive!
	now = now.Add(2 * time.Hour)
	pruned73, err := crdtSvc.PruneOldUpdates(ctx)
	if err != nil || pruned73 != 2 {
		t.Fatalf("expected 2 updates (<= seqs[1]) pruned at 73h, got %d (err=%v)", pruned73, err)
	}
	remaining, err := store.ListCRDTUpdatesAfter(ctx, "note-snap", 0)
	if err != nil || len(remaining) != 3 || remaining[0].CRDTSeq != seqs[2] {
		t.Fatalf("expected 3 remaining updates starting at seqs[2]=%d, got %+v (err=%v)", seqs[2], remaining, err)
	}
}

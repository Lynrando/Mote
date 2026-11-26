package crdt

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/hub"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	// CompactThresholdCount triggers should_compact=true when updates since snapshot reach 100.
	CompactThresholdCount = 100
	// CompactThresholdBytes triggers should_compact=true when update bytes since snapshot reach 128KB.
	CompactThresholdBytes = 128 * 1024
	// DefaultSnapshotKeepCount is the number of recent snapshots retained per note.
	DefaultSnapshotKeepCount = 3
	// DefaultPruneDelay is the 72-hour grace delay before deleting updates covered by a snapshot.
	DefaultPruneDelay = 72 * time.Hour
)

// BadRequestError indicates invalid CRDT request inputs (HTTP 400).
type BadRequestError struct {
	Message string
}

func (e *BadRequestError) Error() string { return e.Message }

// SnapshotConflictError indicates an optimistic lock mismatch on prev_covers_seq (HTTP 409).
type SnapshotConflictError struct {
	CurrentCoversSeq int64
}

func (e *SnapshotConflictError) Error() string {
	return fmt.Sprintf("snapshot conflict: current_covers_seq=%d", e.CurrentCoversSeq)
}

// Service provides Opaque CRDT update relay, projection persistence, Edit-Wins revival,
// verified snapshot storage, and 72-hour delayed update pruning.
type Service struct {
	store      db.Store
	hub        *hub.Hub
	graceDays  int
	pruneDelay time.Duration
	nowFn      func() time.Time
}

// NewService constructs a CRDT Service.
func NewService(store db.Store, h *hub.Hub, graceDays int) *Service {
	if graceDays < 0 {
		graceDays = 30
	}
	return &Service{
		store:      store,
		hub:        h,
		graceDays:  graceDays,
		pruneDelay: DefaultPruneDelay,
		nowFn:      time.Now,
	}
}

// SetNowFunc overrides the clock for deterministic tests.
func (s *Service) SetNowFunc(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// SetPruneDelay overrides the 72h update prune delay (for tests).
func (s *Service) SetPruneDelay(d time.Duration) {
	s.pruneDelay = d
}

func (s *Service) nowMs() int64 { return s.nowFn().UnixMilli() }

func (s *Service) graceMs() int64 {
	return int64(s.graceDays) * 24 * int64(time.Hour/time.Millisecond)
}

// ProjectionInput is the optional client-computed plain-text & attachment projection.
type ProjectionInput struct {
	Title         string   `json:"title"`
	PlainText     string   `json:"plain_text"`
	Excerpt       string   `json:"excerpt"`
	CoverBlobHash string   `json:"cover_blob_hash"`
	BlobHashes    []string `json:"blob_hashes"`
	HLC           string   `json:"hlc"`
}

// AppendUpdateRequest matches POST /api/v1/notes/{id}/crdt/updates.
type AppendUpdateRequest struct {
	OpID       string           `json:"op_id"`
	UpdateB64  string           `json:"update_b64"`
	Projection *ProjectionInput `json:"projection,omitempty"`
}

// AppendUpdateResponse matches POST /api/v1/notes/{id}/crdt/updates response.
type AppendUpdateResponse struct {
	ServerSeq            int64 `json:"server_seq"`
	CRDTSeq              int64 `json:"crdt_seq"`
	UpdatesSinceSnapshot int64 `json:"updates_since_snapshot"`
	ShouldCompact        bool  `json:"should_compact"`
}

// AppendUpdate stores an opaque CRDT update idempotently, updates optional projection and blob_refs,
// performs Edit-Wins dual-event revival if the target note was soft-deleted, and returns compaction hint.
func (s *Service) AppendUpdate(ctx context.Context, noteID, deviceID string, req AppendUpdateRequest) (*AppendUpdateResponse, error) {
	noteID = strings.TrimSpace(noteID)
	if noteID == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	req.OpID = strings.TrimSpace(req.OpID)
	if req.OpID == "" {
		return nil, &BadRequestError{Message: "op_id is required"}
	}
	updateBytes, err := base64.StdEncoding.DecodeString(req.UpdateB64)
	if err != nil || len(updateBytes) == 0 {
		return nil, &BadRequestError{Message: "update_b64 must be valid non-empty base64"}
	}

	nowMs := s.nowMs()
	var (
		resp      AppendUpdateResponse
		sseEvents []model.SSEEvent
	)

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		// 1. Idempotency check via note_crdt_updates.op_id (or applied_ops).
		if existing, err := tx.GetCRDTUpdateByOpID(ctx, req.OpID); err != nil {
			return err
		} else if existing != nil {
			count, shouldCompact, err := compactionStatus(ctx, tx, noteID)
			if err != nil {
				return err
			}
			resp = AppendUpdateResponse{
				ServerSeq:            existing.CRDTSeq,
				CRDTSeq:              existing.CRDTSeq,
				UpdatesSinceSnapshot: count,
				ShouldCompact:        shouldCompact,
			}
			return nil
		}
		if existingSeq, found, err := tx.GetAppliedOp(ctx, req.OpID); err != nil {
			return err
		} else if found {
			count, shouldCompact, err := compactionStatus(ctx, tx, noteID)
			if err != nil {
				return err
			}
			resp = AppendUpdateResponse{
				ServerSeq:            existingSeq,
				CRDTSeq:              existingSeq,
				UpdatesSinceSnapshot: count,
				ShouldCompact:        shouldCompact,
			}
			return nil
		}

		// 2. Allocate crdt_seq directly from monotonic sync_cursor (same transaction).
		crdtSeq, err := tx.NextServerSeq(ctx)
		if err != nil {
			return err
		}
		if err := tx.InsertCRDTUpdate(ctx, model.NoteCRDTUpdate{
			CRDTSeq:     crdtSeq,
			NoteID:      noteID,
			OpID:        req.OpID,
			DeviceID:    deviceID,
			UpdateBytes: updateBytes,
			CreatedAt:   nowMs,
		}); err != nil {
			return err
		}
		if err := tx.RecordAppliedOp(ctx, req.OpID, crdtSeq, nowMs); err != nil {
			return err
		}

		// 3. Emit crdt_notice event.
		noticePayload, _ := json.Marshal(map[string]any{
			"note_id":  noteID,
			"crdt_seq": crdtSeq,
		})
		projHLC := ""
		if req.Projection != nil {
			projHLC = req.Projection.HLC
		}
		crdtEvent := model.SyncEvent{
			ServerSeq:  crdtSeq,
			Kind:       "crdt_notice",
			EntityType: "note_crdt",
			EntityID:   noteID,
			HLC:        projHLC,
			DeviceID:   deviceID,
			Payload:    noticePayload,
			CreatedAt:  nowMs,
		}
		if err := tx.AppendSyncEvent(ctx, crdtEvent); err != nil {
			return err
		}
		sseEvents = append(sseEvents, model.SSEEvent{
			ServerSeq:      crdtSeq,
			Kind:           "crdt_notice",
			EntityType:     "note_crdt",
			EntityID:       noteID,
			OriginDeviceID: deviceID,
		})

		latestSeq := crdtSeq

		// 4. Update note projection / blob_refs & check Edit-Wins revival.
		note, err := tx.GetNote(ctx, noteID)
		if err != nil {
			return err
		}

		revived := false
		noteChanged := false

		if note != nil {
			// Edit-Wins revival: any new CRDT update on a soft-deleted note revives it!
			if note.DeletedAt != nil {
				delHLC := ""
				if note.DeletedHLC != nil {
					delHLC = *note.DeletedHLC
				}
				revHLC := model.MaxHLCPlusOne(nowMs, model.ServerNodePrefix, delHLC)
				note.DeletedAt = nil
				note.RevivedHLC = &revHLC
				if model.CompareHLC(revHLC, note.UpdatedHLC) > 0 {
					note.UpdatedHLC = revHLC
				}
				revived = true
				noteChanged = true
				if err := tx.RestoreNoteBlobRefs(ctx, noteID, nowMs); err != nil {
					return err
				}
			}

			if req.Projection != nil {
				pHLC := req.Projection.HLC
				if pHLC == "" {
					pHLC = model.NowHLC(nowMs, deviceID)
				}
				if note.ProjectionHLC == "" || model.CompareHLC(pHLC, note.ProjectionHLC) >= 0 {
					note.PlainText = req.Projection.PlainText
					note.Excerpt = req.Projection.Excerpt
					note.CoverBlobHash = strings.ToLower(strings.TrimSpace(req.Projection.CoverBlobHash))
					note.ProjectionHLC = pHLC
					if req.Projection.Title != "" && (note.TitleHLC == "" || model.CompareHLC(pHLC, note.TitleHLC) >= 0) {
						note.Title = req.Projection.Title
					}
					if model.CompareHLC(pHLC, note.UpdatedHLC) > 0 {
						note.UpdatedHLC = pHLC
					}
					noteChanged = true

					activeHashes := collectProjectionHashes(req.Projection)
					if err := tx.SyncNoteBlobRefs(ctx, noteID, activeHashes, nowMs, s.graceMs()); err != nil {
						return err
					}
				}
			}
		} else if req.Projection != nil {
			// CRDT update arrived before note_meta push: create a shell note with empty field HLCs
			// so subsequent note_meta LWW merges cleanly without losing placement/title/pinned.
			pHLC := req.Projection.HLC
			if pHLC == "" {
				pHLC = model.NowHLC(nowMs, deviceID)
			}
			shell := model.Note{
				ID:            noteID,
				Title:         req.Projection.Title,
				PlainText:     req.Projection.PlainText,
				Excerpt:       req.Projection.Excerpt,
				CoverBlobHash: strings.ToLower(strings.TrimSpace(req.Projection.CoverBlobHash)),
				CreatedAt:     nowMs,
				UpdatedHLC:    pHLC,
				ProjectionHLC: pHLC,
				ServerSeq:     crdtSeq,
			}
			note = &shell
			noteChanged = true
			activeHashes := collectProjectionHashes(req.Projection)
			if err := tx.SyncNoteBlobRefs(ctx, noteID, activeHashes, nowMs, s.graceMs()); err != nil {
				return err
			}
		}

		if revived && note != nil {
			// Dual-event requirement (#18 #2): append a note_meta sync_event in the SAME transaction
			// so other devices remove the note from Trash and see deleted_at=null + revived_hlc!
			metaSeq, err := tx.NextServerSeq(ctx)
			if err != nil {
				return err
			}
			note.ServerSeq = metaSeq
			if err := tx.UpsertNote(ctx, *note); err != nil {
				return err
			}
			noteJSON, _ := json.Marshal(note)
			metaEvent := model.SyncEvent{
				ServerSeq:  metaSeq,
				Kind:       "meta",
				EntityType: "note_meta",
				EntityID:   noteID,
				HLC:        note.UpdatedHLC,
				DeviceID:   deviceID,
				Payload:    noteJSON,
				CreatedAt:  nowMs,
			}
			if err := tx.AppendSyncEvent(ctx, metaEvent); err != nil {
				return err
			}
			sseEvents = append(sseEvents, model.SSEEvent{
				ServerSeq:      metaSeq,
				Kind:           "meta",
				EntityType:     "note_meta",
				EntityID:       noteID,
				OriginDeviceID: deviceID,
			})
			latestSeq = metaSeq
		} else if noteChanged && note != nil {
			if err := tx.UpsertNote(ctx, *note); err != nil {
				return err
			}
		}

		// 5. Evaluate compaction thresholds (>=100 updates or >=128KB).
		count, shouldCompact, err := compactionStatus(ctx, tx, noteID)
		if err != nil {
			return err
		}

		resp = AppendUpdateResponse{
			ServerSeq:            latestSeq,
			CRDTSeq:              crdtSeq,
			UpdatesSinceSnapshot: count,
			ShouldCompact:        shouldCompact,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if s.hub != nil && len(sseEvents) > 0 {
		s.hub.PublishBatch(sseEvents)
	}
	return &resp, nil
}

// CRDTUpdateDTO is the JSON representation of one update in GET /crdt/state.
type CRDTUpdateDTO struct {
	CRDTSeq   int64  `json:"crdt_seq"`
	OpID      string `json:"op_id"`
	UpdateB64 string `json:"update_b64"`
	CreatedAt int64  `json:"created_at"`
}

// StateResponse matches GET /api/v1/notes/{id}/crdt/state?after_seq=.
type StateResponse struct {
	SnapshotB64   string          `json:"snapshot_b64,omitempty"`
	CoversSeq     int64           `json:"covers_seq"`
	Updates       []CRDTUpdateDTO `json:"updates"`
	LatestCRDTSeq int64           `json:"latest_crdt_seq"`
}

// GetState returns the latest snapshot (if after_seq < covers_seq) plus all updates after max(after_seq, covers_seq).
func (s *Service) GetState(ctx context.Context, noteID string, afterSeq int64) (*StateResponse, error) {
	noteID = strings.TrimSpace(noteID)
	if noteID == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	if afterSeq < 0 {
		afterSeq = 0
	}

	snap, err := s.store.GetLatestSnapshot(ctx, noteID)
	if err != nil {
		return nil, err
	}

	resp := &StateResponse{
		Updates: []CRDTUpdateDTO{},
	}

	queryAfter := afterSeq
	if snap != nil {
		resp.CoversSeq = snap.CoversSeq
		if afterSeq < snap.CoversSeq {
			resp.SnapshotB64 = base64.StdEncoding.EncodeToString(snap.SnapshotBytes)
			queryAfter = snap.CoversSeq
		}
	}

	updates, err := s.store.ListCRDTUpdatesAfter(ctx, noteID, queryAfter)
	if err != nil {
		return nil, err
	}

	latest := resp.CoversSeq
	if afterSeq > latest && len(updates) == 0 {
		latest = afterSeq
	}
	for _, u := range updates {
		resp.Updates = append(resp.Updates, CRDTUpdateDTO{
			CRDTSeq:   u.CRDTSeq,
			OpID:      u.OpID,
			UpdateB64: base64.StdEncoding.EncodeToString(u.UpdateBytes),
			CreatedAt: u.CreatedAt,
		})
		if u.CRDTSeq > latest {
			latest = u.CRDTSeq
		}
	}
	resp.LatestCRDTSeq = latest
	return resp, nil
}

// SaveSnapshotRequest matches POST /api/v1/notes/{id}/crdt/snapshot.
type SaveSnapshotRequest struct {
	CoversSeq      int64  `json:"covers_seq"`
	PrevCoversSeq  int64  `json:"prev_covers_seq"`
	SnapshotB64    string `json:"snapshot_b64"`
	StateVectorB64 string `json:"state_vector_b64"`
	SnapshotSHA256 string `json:"snapshot_sha256"`
	AllowShrink    bool   `json:"allow_shrink"`
}

// SaveSnapshotResponse matches POST /api/v1/notes/{id}/crdt/snapshot response.
type SaveSnapshotResponse struct {
	OK            bool  `json:"ok"`
	CoversSeq     int64 `json:"covers_seq"`
	SizeBytes     int64 `json:"size_bytes"`
	PruneEligible bool  `json:"prune_eligible"`
}

// SaveSnapshot verifies non-empty bytes, SHA-256 digest, covers_seq <= max(crdt_seq),
// prev_covers_seq optimistic lock, and >80% shrink protection.
// Retains the latest 3 snapshots and NEVER immediately deletes updates (72h delayed GC).
func (s *Service) SaveSnapshot(ctx context.Context, noteID, deviceID string, req SaveSnapshotRequest) (*SaveSnapshotResponse, error) {
	noteID = strings.TrimSpace(noteID)
	if noteID == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	if req.CoversSeq <= 0 {
		return nil, &BadRequestError{Message: "covers_seq must be > 0"}
	}
	snapBytes, err := base64.StdEncoding.DecodeString(req.SnapshotB64)
	if err != nil || len(snapBytes) == 0 {
		return nil, &BadRequestError{Message: "snapshot_b64 must decode to non-empty bytes"}
	}
	var svBytes []byte
	if req.StateVectorB64 != "" {
		svBytes, err = base64.StdEncoding.DecodeString(req.StateVectorB64)
		if err != nil {
			return nil, &BadRequestError{Message: "state_vector_b64 is invalid base64"}
		}
	}
	if svBytes == nil {
		svBytes = []byte{}
	}

	sum := sha256.Sum256(snapBytes)
	actualSHA := hex.EncodeToString(sum[:])
	expectedSHA := strings.ToLower(strings.TrimSpace(req.SnapshotSHA256))
	if expectedSHA == "" || actualSHA != expectedSHA {
		return nil, &BadRequestError{Message: "snapshot_sha256 mismatch"}
	}

	nowMs := s.nowMs()
	var resp SaveSnapshotResponse

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		maxSeq, err := tx.GetMaxCRDTSeq(ctx, noteID)
		if err != nil {
			return err
		}
		if req.CoversSeq > maxSeq {
			return &BadRequestError{Message: fmt.Sprintf("covers_seq (%d) exceeds max crdt_seq (%d)", req.CoversSeq, maxSeq)}
		}

		prev, err := tx.GetLatestSnapshot(ctx, noteID)
		if err != nil {
			return err
		}
		currentCoversSeq := int64(0)
		if prev != nil {
			currentCoversSeq = prev.CoversSeq
		}

		// Optimistic concurrency control on prev_covers_seq.
		if req.PrevCoversSeq != currentCoversSeq || req.CoversSeq <= currentCoversSeq {
			return &SnapshotConflictError{CurrentCoversSeq: currentCoversSeq}
		}

		// >80% shrink guard: store snapshot, but withhold prune_eligible unless allow_shrink is set.
		pruneEligible := true
		newSize := int64(len(snapBytes))
		if prev != nil && prev.SizeBytes > 0 && newSize*100 < prev.SizeBytes*20 && !req.AllowShrink {
			pruneEligible = false
		}

		if err := tx.InsertNoteSnapshot(ctx, model.NoteSnapshot{
			NoteID:         noteID,
			CoversSeq:      req.CoversSeq,
			SnapshotBytes:  snapBytes,
			StateVector:    svBytes,
			SnapshotSHA256: actualSHA,
			SizeBytes:      newSize,
			PruneEligible:  pruneEligible,
			UpdatedAt:      nowMs,
			UpdatedBy:      deviceID,
		}); err != nil {
			return err
		}

		// Retain at most the 3 most recent snapshots per note.
		if err := tx.KeepRecentSnapshots(ctx, noteID, DefaultSnapshotKeepCount); err != nil {
			return err
		}

		resp = SaveSnapshotResponse{
			OK:            true,
			CoversSeq:     req.CoversSeq,
			SizeBytes:     newSize,
			PruneEligible: pruneEligible,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &resp, nil
}

// PruneOldUpdates physically deletes note_crdt_updates <= covers_seq ONLY for snapshots
// that are prune_eligible=true and at least pruneDelay (72h) old.
func (s *Service) PruneOldUpdates(ctx context.Context) (int64, error) {
	cutoffMs := s.nowMs() - int64(s.pruneDelay/time.Millisecond)
	var totalDeleted int64
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		snaps, err := tx.ListPrunableSnapshots(ctx, cutoffMs)
		if err != nil {
			return err
		}
		for _, snap := range snaps {
			n, err := tx.DeleteCRDTUpdatesUpTo(ctx, snap.NoteID, snap.CoversSeq)
			if err != nil {
				return err
			}
			totalDeleted += n
		}
		return nil
	})
	return totalDeleted, err
}

func compactionStatus(ctx context.Context, tx db.Tx, noteID string) (int64, bool, error) {
	snap, err := tx.GetLatestSnapshot(ctx, noteID)
	if err != nil {
		return 0, false, err
	}
	coversSeq := int64(0)
	if snap != nil {
		coversSeq = snap.CoversSeq
	}
	count, totalBytes, err := tx.CountCRDTUpdatesSince(ctx, noteID, coversSeq)
	if err != nil {
		return 0, false, err
	}
	should := count >= CompactThresholdCount || totalBytes >= CompactThresholdBytes
	return count, should, nil
}

func collectProjectionHashes(p *ProjectionInput) []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, len(p.BlobHashes)+1)
	out = append(out, p.BlobHashes...)
	if p.CoverBlobHash != "" {
		out = append(out, p.CoverBlobHash)
	}
	return out
}

// IsBadRequest reports whether err is a BadRequestError.
func IsBadRequest(err error) bool {
	var br *BadRequestError
	return errors.As(err, &br)
}

// AsSnapshotConflict extracts SnapshotConflictError if present.
func AsSnapshotConflict(err error) (*SnapshotConflictError, bool) {
	var sc *SnapshotConflictError
	if errors.As(err, &sc) {
		return sc, true
	}
	return nil, false
}

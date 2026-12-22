package syncfolder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	anchorDeletedResolvedByPrefix = "__mote_anchor_deleted__:"
	entityNoteBatchSize           = 64
	maxRevisionsPerNoteQuery      = 1 << 30
)

type txNoteRevisionSyncOps interface {
	UpsertNoteRevision(ctx context.Context, rev model.NoteRevision) error
	DeleteNoteRevisionRow(ctx context.Context, id string) error
}

type txWorkspacePrefSyncOps interface {
	UpsertWorkspacePref(ctx context.Context, pref model.WorkspacePref) error
	DeleteWorkspacePrefRow(ctx context.Context, key string) error
}

type txBlobDeleteSyncOps interface {
	DeleteBlobRow(ctx context.Context, sha256 string) error
}

// errDeferredDependency signals that a remote op references a parent entity (e.g. a comment_thread)
// whose creating chunk has not arrived yet. The caller skips marking the chunk applied and retries
// on the next sync pass instead of deadlocking sync.
var errDeferredDependency = errors.New("syncfolder: deferred parent dependency")

type applyOptions struct {
	fromSnapshot  bool
	snapshotHLC   string
	localDeviceID string
	pendingLocal  map[string]struct{}
	pulledKeys    map[string]struct{}
}

// coalesceOutbox collapses multiple sequential local outbox entries for the same (entity_type, entity_id)
// into a single OpRecord while preserving the earliest BaseHLC of the batch for accurate conflict detection.
func coalesceOutbox(deviceID string, entries []db.SyncOutboxEntry) []OpRecord {
	type entKey struct {
		typ db.SyncEntityType
		id  string
	}
	byKey := make(map[entKey]int, len(entries))
	out := make([]OpRecord, 0, len(entries))

	for _, e := range entries {
		k := entKey{typ: e.EntityType, id: e.EntityID}
		if idx, exists := byKey[k]; exists {
			prevBase := out[idx].BaseHLC
			if e.BaseHLC != "" && e.BaseHLC != out[idx].HLC {
				prevBase = e.BaseHLC
			}
			out[idx] = OpRecord{
				HLC:        e.HLC,
				DeviceID:   deviceID,
				EntityType: e.EntityType,
				EntityID:   e.EntityID,
				OpType:     e.OpType,
				BaseHLC:    prevBase,
				Payload:    e.PayloadJSON,
			}
			continue
		}
		byKey[k] = len(out)
		out = append(out, OpRecord{
			HLC:        e.HLC,
			DeviceID:   deviceID,
			EntityType: e.EntityType,
			EntityID:   e.EntityID,
			OpType:     e.OpType,
			BaseHLC:    e.BaseHLC,
			Payload:    e.PayloadJSON,
		})
	}
	return out
}

type applyStats struct {
	appliedOps         int
	appliedNoteUpserts int
	blobChanged        bool
	conflicts          int
	conflictNoteIDs    []string
	deletedBlobSHAs    []string
}

func applyOpRecordsTx(ctx context.Context, store *db.SQLStore, tx db.Tx, ops []OpRecord, opts applyOptions) (applyStats, error) {
	syncTx, ok := tx.(db.TxSyncOps)
	if !ok {
		return applyStats{}, fmt.Errorf("tx does not implement TxSyncOps")
	}

	var (
		stats          applyStats
		foldersTouched bool
	)
	nowMs := time.Now().UnixMilli()

	markPulled := func(entType db.SyncEntityType, entID string) {
		if opts.pulledKeys != nil {
			opts.pulledKeys[db.SyncEntityKey(entType, entID)] = struct{}{}
		}
	}

	for _, op := range ops {
		store.ObserveHLC(op.HLC, nowMs)

		tombHLC, err := syncTx.GetSyncTombstone(ctx, op.EntityType, op.EntityID)
		if err != nil {
			return stats, err
		}
		localHead, err := syncTx.GetSyncEntityHead(ctx, op.EntityType, op.EntityID)
		if err != nil {
			return stats, err
		}

		// Tombstone supremacy: ignore upserts older than or equal to a recorded permanent delete.
		if op.OpType == db.SyncOpUpsert && tombHLC != "" && db.CompareHLC(op.HLC, tombHLC) <= 0 {
			continue
		}

		if op.OpType == db.SyncOpTombstone {
			if localHead != "" && db.CompareHLC(op.HLC, localHead) < 0 {
				// Even if a remote tombstone carries an older HLC than a newer local edit, keep the newer edit,
				// but still record tombstone HLC for monotonicity.
				if err := syncTx.SetSyncTombstone(ctx, op.EntityType, op.EntityID, op.HLC); err != nil {
					return stats, err
				}
				continue
			}
			if err := applyTombstoneTx(ctx, tx, op.EntityType, op.EntityID); err != nil {
				return stats, err
			}
			if op.EntityType == db.SyncEntityBlob {
				stats.blobChanged = true
				if sha := strings.ToLower(strings.TrimSpace(op.EntityID)); sha != "" {
					stats.deletedBlobSHAs = append(stats.deletedBlobSHAs, sha)
				}
			}
			if err := syncTx.SetSyncTombstone(ctx, op.EntityType, op.EntityID, op.HLC); err != nil {
				return stats, err
			}
			if err := syncTx.SetSyncEntityHead(ctx, op.EntityType, op.EntityID, op.HLC); err != nil {
				return stats, err
			}
			markPulled(op.EntityType, op.EntityID)
			stats.appliedOps++
			continue
		}

		// Special case: property_def honors causal updates (including tag/option deletions)
		// and union-merges options only on true concurrent edits across offline devices.
		if op.EntityType == db.SyncEntityPropertyDef {
			applied, err := applyPropertyDefUpsertTx(ctx, tx, syncTx, op, localHead, opts)
			if err != nil {
				return stats, err
			}
			if applied {
				markPulled(op.EntityType, op.EntityID)
				stats.appliedOps++
			}
			continue
		}

		// Special case: note checks for true concurrent edits, fails closed on hidden_at,
		// attempts lossless ProseMirror block-level 3-way merge, and falls back to preserving
		// loser into a deterministically ID'd, synced sync_conflict note_revision.
		if op.EntityType == db.SyncEntityNote {
			applied, conflict, err := applyNoteUpsertTx(ctx, store, tx, syncTx, op, ops, localHead, nowMs, opts)
			if err != nil {
				return stats, err
			}
			if conflict {
				stats.conflicts++
				if id := strings.TrimSpace(op.EntityID); id != "" {
					seen := false
					for _, existing := range stats.conflictNoteIDs {
						if existing == id {
							seen = true
							break
						}
					}
					if !seen {
						stats.conflictNoteIDs = append(stats.conflictNoteIDs, id)
					}
				}
			}
			if applied {
				markPulled(op.EntityType, op.EntityID)
				stats.appliedOps++
				stats.appliedNoteUpserts++
			}
			continue
		}

		// Special case: folder fails closed on hidden_at for concurrent edits.
		if op.EntityType == db.SyncEntityFolder {
			applied, err := applyFolderUpsertTx(ctx, tx, syncTx, op, localHead, opts)
			if err != nil {
				return stats, err
			}
			if applied {
				markPulled(op.EntityType, op.EntityID)
				foldersTouched = true
				stats.appliedOps++
			}
			continue
		}

		// Special case: database fails closed on hidden_at for concurrent edits.
		if op.EntityType == db.SyncEntityDatabase {
			applied, err := applyDatabaseUpsertTx(ctx, tx, syncTx, op, localHead, opts)
			if err != nil {
				return stats, err
			}
			if applied {
				markPulled(op.EntityType, op.EntityID)
				stats.appliedOps++
			}
			continue
		}

		// Special case: whiteboard fails closed on hidden_at and preserves divergent
		// concurrent edits as a deterministically ID'd, synced "(Conflict)" backup board.
		if op.EntityType == db.SyncEntityWhiteboard {
			applied, conflict, err := applyWhiteboardUpsertTx(ctx, store, tx, syncTx, op, localHead, nowMs, opts)
			if err != nil {
				return stats, err
			}
			if conflict {
				stats.conflicts++
			}
			if applied {
				markPulled(op.EntityType, op.EntityID)
				stats.appliedOps++
			}
			continue
		}

		// Standard HLC LWW for remaining entity types.
		if localHead != "" && db.CompareHLC(op.HLC, localHead) <= 0 {
			continue
		}
		written, err := applyEntityUpsertTx(ctx, tx, syncTx, op)
		if err != nil {
			return stats, err
		}
		if !written {
			continue
		}
		if err := syncTx.SetSyncEntityHead(ctx, op.EntityType, op.EntityID, op.HLC); err != nil {
			return stats, err
		}
		markPulled(op.EntityType, op.EntityID)
		if op.EntityType == db.SyncEntityFolder {
			foldersTouched = true
		} else if op.EntityType == db.SyncEntityBlob {
			stats.blobChanged = true
		}
		stats.appliedOps++
	}

	if foldersTouched {
		if err := breakFolderCyclesTx(ctx, tx, syncTx, nowMs); err != nil {
			return stats, err
		}
	}
	return stats, nil
}

func deterministicConflictID(prefix, entityID, winnerHLC, loserHLC string) string {
	sum := sha256.Sum256([]byte(entityID + "|" + winnerHLC + "|" + loserHLC))
	return prefix + hex.EncodeToString(sum[:])[:24]
}

func isSameDeviceEarlierOp(opHLC, localHead string) bool {
	if opHLC == "" || localHead == "" {
		return false
	}
	_, _, opDev, ok1 := db.ParseHLC(opHLC)
	_, _, locDev, ok2 := db.ParseHLC(localHead)
	return ok1 && ok2 && opDev == locDev && db.CompareHLC(opHLC, localHead) < 0
}

func isConcurrentEntityOp(entType db.SyncEntityType, entID, localHead string, op OpRecord, hasExisting bool, opts applyOptions) bool {
	if !hasExisting {
		return false
	}
	if localHead != "" && op.HLC == localHead {
		return false
	}
	if isSameDeviceEarlierOp(op.HLC, localHead) {
		return false
	}
	if opts.fromSnapshot {
		_, hasPendingLocal := opts.pendingLocal[db.SyncEntityKey(entType, entID)]
		localEditedAfterSnap := localHead != "" &&
			opts.snapshotHLC != "" &&
			db.CompareHLC(localHead, opts.snapshotHLC) > 0 &&
			(opts.localDeviceID == "" || strings.HasSuffix(localHead, "-"+opts.localDeviceID))
		return localHead == "" || hasPendingLocal || localEditedAfterSnap
	}
	isCausalForward := localHead != "" && op.BaseHLC != "" && op.BaseHLC == localHead
	return localHead == "" || !isCausalForward
}

// MergeHiddenAtFailClosed merges two hidden_at timestamps conservatively (fail-closed:
// if either concurrent branch hid an item, the merged result remains hidden).
func MergeHiddenAtFailClosed(local, remote *int64) *int64 {
	return mergeHiddenAtFailClosed(local, remote)
}

// ApplyInboxGraduationPreference ensures explicit graduation out of Inbox wins over
// a concurrent automated Inbox lifecycle sweep.
func ApplyInboxGraduationPreference(local, remote model.Note, target *model.Note) bool {
	return applyInboxGraduationPreference(local, remote, target)
}

// RebuildNoteLinksTx recomputes outgoing note_links for n inside tx from its ContentJSON.
func RebuildNoteLinksTx(ctx context.Context, tx db.Tx, n model.Note, nowMs int64) error {
	return rebuildNoteLinksTx(ctx, tx, n, nowMs)
}

// MergePropertyConfigOptions union-merges select/multi_select/status/Tags option sets across two
// concurrent property definition configs without dropping options added on either side.
func MergePropertyConfigOptions(localJSON, remoteJSON string, remoteWins bool) (string, bool) {
	return mergePropertyConfigOptions(localJSON, remoteJSON, remoteWins)
}

func mergeHiddenAtFailClosed(local, remote *int64) *int64 {
	switch {
	case local == nil && remote == nil:
		return nil
	case local != nil && remote == nil:
		v := *local
		return &v
	case local == nil && remote != nil:
		v := *remote
		return &v
	default:
		v := *local
		if *remote < v {
			v = *remote
		}
		return &v
	}
}

func isNoteInInbox(n model.Note) bool {
	return n.DatabaseID == nil && n.FolderID != nil && *n.FolderID == model.SysFolderInboxID
}

// applyInboxGraduationPreference ensures that when concurrent offline ops race between
// a user graduating a memo out of Inbox (moving it to a permanent folder/collection/root)
// and another device's Inbox lifecycle sweep (marking stale or auto-trashing it while still in Inbox),
// explicit graduation out of Inbox ALWAYS wins and clears expiration metadata.
func applyInboxGraduationPreference(local, remote model.Note, target *model.Note) bool {
	localInInbox := isNoteInInbox(local)
	remoteInInbox := isNoteInInbox(remote)
	if localInInbox == remoteInInbox {
		return false
	}
	var graduated model.Note
	if !localInInbox && local.DeletedAt == nil {
		graduated = local
	} else if !remoteInInbox && remote.DeletedAt == nil {
		graduated = remote
	} else {
		return false
	}
	changed := !stringPtrEqual(target.FolderID, graduated.FolderID) ||
		!stringPtrEqual(target.DatabaseID, graduated.DatabaseID) ||
		target.DeletedAt != nil ||
		target.InboxState != "" ||
		target.InboxEnteredAt != nil ||
		target.InboxStageChangedAt != nil
	target.FolderID = cloneStringPtr(graduated.FolderID)
	target.DatabaseID = cloneStringPtr(graduated.DatabaseID)
	target.DeletedAt = nil
	target.InboxState = model.InboxStateNone
	target.InboxEnteredAt = nil
	target.InboxStageChangedAt = nil
	return changed
}

func stringPtrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func int64PtrEqual(a, b *int64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func jsonBytesEquivalent(a, b []byte) bool {
	ta := bytes.TrimSpace(a)
	tb := bytes.TrimSpace(b)
	if bytes.Equal(ta, tb) {
		return true
	}
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	var ca, cb bytes.Buffer
	if json.Compact(&ca, ta) == nil && json.Compact(&cb, tb) == nil {
		return bytes.Equal(ca.Bytes(), cb.Bytes())
	}
	return false
}

func applyNoteUpsertTx(ctx context.Context, store *db.SQLStore, tx db.Tx, syncTx db.TxSyncOps, op OpRecord, batchOps []OpRecord, localHead string, nowMs int64, opts applyOptions) (applied bool, conflict bool, err error) {
	var remote model.Note
	if err := json.Unmarshal(op.Payload, &remote); err != nil {
		return false, false, fmt.Errorf("unmarshal note op %s: %w", op.EntityID, err)
	}
	if remote.ID == "" {
		remote.ID = op.EntityID
	}

	existing, err := tx.GetNote(ctx, remote.ID)
	if err != nil {
		return false, false, err
	}
	if existing != nil && localHead != "" && op.HLC == localHead {
		return false, false, nil
	}

	// Detect true concurrent edit while avoiding false positives on compacted snapshot fast-forwards
	// and same-device historical ancestors.
	isConcurrentOp := isConcurrentEntityOp(db.SyncEntityNote, remote.ID, localHead, op, existing != nil, opts)
	isContentConflict := existing != nil && isConcurrentOp && !notesEquivalent(*existing, remote)

	remoteWins := localHead == "" || db.CompareHLC(op.HLC, localHead) > 0

	// Before falling back to creating a conflict copy revision, attempt a lossless
	// ProseMirror block-level 3-way merge across top-level doc.content blocks.
	if isContentConflict && existing.DeletedAt == nil && remote.DeletedAt == nil {
		baseRev := locateBaseNoteRevisionTx(ctx, store, tx, syncTx, remote.ID, localHead, op, batchOps, opts)
		hasBase := baseRev != nil
		var baseTitle string
		var baseJSON json.RawMessage
		if hasBase {
			baseTitle = baseRev.Title
			baseJSON = baseRev.ContentJSON
		}
		if mergedTitle, titleOK := tryMergeNoteTitle(hasBase, baseTitle, existing.Title, remote.Title); titleOK {
			if mergedContent, blocksOK := TryMergeNoteBlocks(baseJSON, existing.ContentJSON, remote.ContentJSON); blocksOK {
				merged := *existing
				if remoteWins {
					merged = remote
				}
				merged.Title = mergedTitle
				merged.ContentJSON = mergedContent
				merged.HiddenAt = mergeHiddenAtFailClosed(existing.HiddenAt, remote.HiddenAt)
				applyInboxGraduationPreference(*existing, remote, &merged)
				if existing.UpdatedAt > merged.UpdatedAt {
					merged.UpdatedAt = existing.UpdatedAt
				}
				if remote.UpdatedAt > merged.UpdatedAt {
					merged.UpdatedAt = remote.UpdatedAt
				}
				if merged.FolderID != nil && merged.DatabaseID != nil {
					merged.FolderID = nil
				}
				plain, excerpt, coverHash, _ := tiptap.ExtractProjection(merged.ContentJSON)
				merged.PlainText = plain
				merged.Excerpt = excerpt
				merged.CoverBlobHash = coverHash

				if err := tx.UpsertNote(ctx, merged); err != nil {
					return false, false, err
				}
				if err := rebuildNoteLinksTx(ctx, tx, merged, nowMs); err != nil {
					return false, false, err
				}

				needPropagate := !(remoteWins && notesEquivalent(merged, remote)) && !(!remoteWins && notesEquivalent(merged, *existing))
				headHLC := localHead
				if remoteWins || headHLC == "" {
					headHLC = op.HLC
				}
				if needPropagate && store != nil {
					causalBase := headHLC
					if op.HLC != "" {
						causalBase = op.HLC
					}
					if causalBase != "" {
						if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityNote, merged.ID, causalBase); err != nil {
							return false, false, err
						}
					}
					if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityNote, merged.ID, db.SyncOpUpsert, merged); err != nil {
						return false, false, err
					}
				} else if headHLC != "" {
					if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityNote, merged.ID, headHLC); err != nil {
						return false, false, err
					}
				}
				return true, false, nil
			}
		}
	}

	if isContentConflict {
		conflict = true
		winnerHLC, loserHLC := localHead, op.HLC
		loser := remote
		if remoteWins {
			winnerHLC, loserHLC = op.HLC, localHead
			loser = *existing
		}
		conflictID := deterministicConflictID("conflict_", remote.ID, winnerHLC, loserHLC)
		revTomb, err := syncTx.GetSyncTombstone(ctx, db.SyncEntityNoteRevision, conflictID)
		if err != nil {
			return false, true, err
		}
		prevRevHead, err := syncTx.GetSyncEntityHead(ctx, db.SyncEntityNoteRevision, conflictID)
		if err != nil {
			return false, true, err
		}
		if revTomb == "" && prevRevHead == "" {
			plain, _, _, _ := tiptap.ExtractProjection(loser.ContentJSON)
			if plain == "" {
				plain = loser.PlainText
			}
			rev := model.NoteRevision{
				ID:          conflictID,
				NoteID:      remote.ID,
				Title:       loser.Title,
				ContentJSON: loser.ContentJSON,
				PlainText:   plain,
				Reason:      "sync_conflict",
				CreatedAt:   nowMs,
			}
			if revTx, ok := tx.(txNoteRevisionSyncOps); ok {
				if err := revTx.UpsertNoteRevision(ctx, rev); err != nil {
					return false, true, err
				}
			} else if err := tx.InsertNoteRevision(ctx, rev); err != nil {
				return false, true, err
			}
			if store != nil {
				if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityNoteRevision, rev.ID, db.SyncOpUpsert, rev); err != nil {
					return false, true, err
				}
			}
		}
	}

	if existing != nil && isConcurrentOp {
		mergedHidden := mergeHiddenAtFailClosed(existing.HiddenAt, remote.HiddenAt)
		if !remoteWins {
			updated := *existing
			updated.HiddenAt = mergedHidden
			gradChanged := applyInboxGraduationPreference(*existing, remote, &updated)
			if !int64PtrEqual(existing.HiddenAt, mergedHidden) || gradChanged {
				if err := tx.UpsertNote(ctx, updated); err != nil {
					return false, conflict, err
				}
				return true, conflict, nil
			}
			return false, conflict, nil
		}
		remote.HiddenAt = mergedHidden
		applyInboxGraduationPreference(*existing, remote, &remote)
	} else if !remoteWins {
		return false, conflict, nil
	}

	// Recompute stripped derived projection fields from ContentJSON without overwriting
	// an explicitly cleared CoverBlobHash.
	if len(bytes.TrimSpace(remote.ContentJSON)) > 0 && (remote.PlainText == "" || remote.Excerpt == "") {
		plain, excerpt, _, _ := tiptap.ExtractProjection(remote.ContentJSON)
		if remote.PlainText == "" {
			remote.PlainText = plain
		}
		if remote.Excerpt == "" {
			remote.Excerpt = excerpt
		}
	}
	// Enforce mutual exclusivity invariant before SQLite CHECK constraint.
	if remote.FolderID != nil && remote.DatabaseID != nil {
		remote.FolderID = nil
	}
	if err := tx.UpsertNote(ctx, remote); err != nil {
		return false, conflict, err
	}
	if err := rebuildNoteLinksTx(ctx, tx, remote, nowMs); err != nil {
		return false, conflict, err
	}
	if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityNote, remote.ID, op.HLC); err != nil {
		return false, conflict, err
	}
	return true, conflict, nil
}

func applyFolderUpsertTx(ctx context.Context, tx db.Tx, syncTx db.TxSyncOps, op OpRecord, localHead string, opts applyOptions) (bool, error) {
	var remote model.Folder
	if err := json.Unmarshal(op.Payload, &remote); err != nil {
		return false, err
	}
	if remote.ID == "" {
		remote.ID = op.EntityID
	}
	if remote.ParentID != nil && *remote.ParentID == remote.ID {
		remote.ParentID = nil
	}

	existing, err := tx.GetFolder(ctx, remote.ID)
	if err != nil {
		return false, err
	}
	if existing != nil && localHead != "" && op.HLC == localHead {
		return false, nil
	}

	remoteWins := localHead == "" || db.CompareHLC(op.HLC, localHead) > 0
	isConcurrent := isConcurrentEntityOp(db.SyncEntityFolder, remote.ID, localHead, op, existing != nil, opts)

	if existing != nil && isConcurrent {
		mergedHidden := mergeHiddenAtFailClosed(existing.HiddenAt, remote.HiddenAt)
		if !remoteWins {
			if !int64PtrEqual(existing.HiddenAt, mergedHidden) {
				updated := *existing
				updated.HiddenAt = mergedHidden
				return true, tx.UpsertFolder(ctx, updated)
			}
			return false, nil
		}
		remote.HiddenAt = mergedHidden
	} else if !remoteWins {
		return false, nil
	}

	if err := tx.UpsertFolder(ctx, remote); err != nil {
		return false, err
	}
	if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityFolder, remote.ID, op.HLC); err != nil {
		return false, err
	}
	return true, nil
}

func applyDatabaseUpsertTx(ctx context.Context, tx db.Tx, syncTx db.TxSyncOps, op OpRecord, localHead string, opts applyOptions) (bool, error) {
	var remote model.Database
	if err := json.Unmarshal(op.Payload, &remote); err != nil {
		return false, err
	}
	if remote.ID == "" {
		remote.ID = op.EntityID
	}

	existing, err := tx.GetDatabase(ctx, remote.ID)
	if err != nil {
		return false, err
	}
	if existing != nil && localHead != "" && op.HLC == localHead {
		return false, nil
	}

	remoteWins := localHead == "" || db.CompareHLC(op.HLC, localHead) > 0
	isConcurrent := isConcurrentEntityOp(db.SyncEntityDatabase, remote.ID, localHead, op, existing != nil, opts)

	if existing != nil && isConcurrent {
		mergedHidden := mergeHiddenAtFailClosed(existing.HiddenAt, remote.HiddenAt)
		if !remoteWins {
			if !int64PtrEqual(existing.HiddenAt, mergedHidden) {
				updated := *existing
				updated.HiddenAt = mergedHidden
				return true, tx.UpsertDatabase(ctx, updated)
			}
			return false, nil
		}
		remote.HiddenAt = mergedHidden
	} else if !remoteWins {
		return false, nil
	}

	if err := tx.UpsertDatabase(ctx, remote); err != nil {
		return false, err
	}
	if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityDatabase, remote.ID, op.HLC); err != nil {
		return false, err
	}
	return true, nil
}

func applyWhiteboardUpsertTx(ctx context.Context, store *db.SQLStore, tx db.Tx, syncTx db.TxSyncOps, op OpRecord, localHead string, nowMs int64, opts applyOptions) (applied bool, conflict bool, err error) {
	var remote model.Whiteboard
	if err := json.Unmarshal(op.Payload, &remote); err != nil {
		return false, false, err
	}
	if remote.ID == "" {
		remote.ID = op.EntityID
	}

	existing, err := tx.GetWhiteboard(ctx, remote.ID)
	if err != nil {
		return false, false, err
	}
	if existing != nil && localHead != "" && op.HLC == localHead {
		return false, false, nil
	}

	remoteWins := localHead == "" || db.CompareHLC(op.HLC, localHead) > 0
	isConcurrent := isConcurrentEntityOp(db.SyncEntityWhiteboard, remote.ID, localHead, op, existing != nil, opts)

	var mergedHidden *int64
	if existing != nil && isConcurrent {
		mergedHidden = mergeHiddenAtFailClosed(existing.HiddenAt, remote.HiddenAt)
	} else {
		mergedHidden = remote.HiddenAt
	}

	if existing != nil && isConcurrent && !jsonBytesEquivalent(existing.SceneJSON, remote.SceneJSON) {
		conflict = true
		winnerHLC, loserHLC := localHead, op.HLC
		loser := remote
		if remoteWins {
			winnerHLC, loserHLC = op.HLC, localHead
			loser = *existing
		}
		conflictID := deterministicConflictID("wbconflict_", remote.ID, winnerHLC, loserHLC)
		wbTomb, err := syncTx.GetSyncTombstone(ctx, db.SyncEntityWhiteboard, conflictID)
		if err != nil {
			return false, true, err
		}
		prevWBHead, err := syncTx.GetSyncEntityHead(ctx, db.SyncEntityWhiteboard, conflictID)
		if err != nil {
			return false, true, err
		}
		if wbTomb == "" && prevWBHead == "" {
			loserTitle := strings.TrimSpace(loser.Title)
			if loserTitle == "" {
				loserTitle = "Untitled Whiteboard"
			}
			backup := model.Whiteboard{
				ID:           conflictID,
				FolderID:     cloneStringPtr(loser.FolderID),
				Title:        loserTitle + " (Conflict)",
				SceneJSON:    loser.SceneJSON,
				ThumbnailSVG: loser.ThumbnailSVG,
				Pinned:       false,
				IsEmbedded:   false,
				CreatedAt:    nowMs,
				UpdatedAt:    nowMs,
				HiddenAt:     cloneInt64Ptr(mergedHidden),
				DeletedAt:    nil,
			}
			if err := tx.UpsertWhiteboard(ctx, backup); err != nil {
				return false, true, err
			}
			if store != nil {
				if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityWhiteboard, backup.ID, db.SyncOpUpsert, backup); err != nil {
					return false, true, err
				}
			}
		}
	}

	if !remoteWins {
		if existing != nil && isConcurrent && !int64PtrEqual(existing.HiddenAt, mergedHidden) {
			updated := *existing
			updated.HiddenAt = cloneInt64Ptr(mergedHidden)
			if err := tx.UpsertWhiteboard(ctx, updated); err != nil {
				return false, conflict, err
			}
			return true, conflict, nil
		}
		return false, conflict, nil
	}

	remote.HiddenAt = cloneInt64Ptr(mergedHidden)
	if err := tx.UpsertWhiteboard(ctx, remote); err != nil {
		return false, conflict, err
	}
	if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityWhiteboard, remote.ID, op.HLC); err != nil {
		return false, conflict, err
	}
	return true, conflict, nil
}

func notesEquivalent(a, b model.Note) bool {
	if a.Title != b.Title {
		return false
	}
	return canonicalJSONBytesEqual(a.ContentJSON, b.ContentJSON)
}

func locateBaseNoteRevisionTx(ctx context.Context, store *db.SQLStore, tx db.Tx, syncTx db.TxSyncOps, noteID, localHead string, op OpRecord, batchOps []OpRecord, opts applyOptions) *model.NoteRevision {
	type revCandidate struct {
		rev model.NoteRevision
		hlc string
	}
	byID := make(map[string]revCandidate)
	addCand := func(r model.NoteRevision, hlc string) {
		if r.ID == "" || r.NoteID != noteID || r.Reason == "sync_conflict" || len(bytes.TrimSpace(r.ContentJSON)) == 0 {
			return
		}
		if hlc == "" && syncTx != nil {
			hlc, _ = syncTx.GetSyncEntityHead(ctx, db.SyncEntityNoteRevision, r.ID)
		}
		if prev, exists := byID[r.ID]; exists {
			if prev.hlc == "" && hlc != "" {
				prev.hlc = hlc
				byID[r.ID] = prev
			}
			return
		}
		byID[r.ID] = revCandidate{rev: r, hlc: hlc}
	}

	for _, bOp := range batchOps {
		if bOp.EntityType != db.SyncEntityNoteRevision || bOp.OpType != db.SyncOpUpsert {
			continue
		}
		var r model.NoteRevision
		if json.Unmarshal(bOp.Payload, &r) == nil {
			if r.ID == "" {
				r.ID = bOp.EntityID
			}
			addCand(r, bOp.HLC)
		}
	}
	if latest, err := tx.GetLatestNoteRevision(ctx, noteID); err == nil && latest != nil {
		addCand(*latest, "")
	}
	if store != nil {
		if revs, err := store.ListNoteRevisions(ctx, noteID, 40); err == nil {
			for _, r := range revs {
				addCand(r, "")
			}
		}
	}
	if len(byID) == 0 {
		return nil
	}

	cands := make([]revCandidate, 0, len(byID))
	for _, c := range byID {
		cands = append(cands, c)
	}

	anchorHLC := strings.TrimSpace(op.BaseHLC)
	if anchorHLC == "" && opts.fromSnapshot {
		anchorHLC = strings.TrimSpace(opts.snapshotHLC)
	}

	if anchorHLC != "" {
		// Tier 1: Earliest pre-edit (or manual) snapshot recorded immediately after anchorHLC
		// as one of the branches diverged from anchorHLC.
		var postAnchor []revCandidate
		_, _, localDev, hasLocalDev := db.ParseHLC(localHead)
		for _, c := range cands {
			if c.hlc == "" || db.CompareHLC(c.hlc, anchorHLC) <= 0 {
				continue
			}
			_, _, revDev, hasRevDev := db.ParseHLC(c.hlc)
			if hasRevDev && op.DeviceID != "" && revDev == op.DeviceID && op.HLC != "" && db.CompareHLC(c.hlc, op.HLC) > 0 {
				continue
			}
			if hasRevDev && hasLocalDev && revDev == localDev && localHead != "" && db.CompareHLC(c.hlc, localHead) > 0 {
				continue
			}
			postAnchor = append(postAnchor, c)
		}
		if len(postAnchor) > 0 {
			sort.Slice(postAnchor, func(i, j int) bool {
				if cmp := db.CompareHLC(postAnchor[i].hlc, postAnchor[j].hlc); cmp != 0 {
					return cmp < 0
				}
				if postAnchor[i].rev.CreatedAt != postAnchor[j].rev.CreatedAt {
					return postAnchor[i].rev.CreatedAt < postAnchor[j].rev.CreatedAt
				}
				return postAnchor[i].rev.ID < postAnchor[j].rev.ID
			})
			chosen := postAnchor[0].rev
			return &chosen
		}

		// Tier 2: Explicit non-"auto" snapshot at or before anchorHLC, or un-HLC'd revision
		// matching anchorHLC wall time (excluding pre-anchorHLC "auto" snapshots which hold
		// pre-anchorHLC content).
		baseWallMs, _, _, hasWall := db.ParseHLC(anchorHLC)
		var atOrBefore []revCandidate
		for _, c := range cands {
			if c.hlc == anchorHLC {
				chosen := c.rev
				return &chosen
			}
			if c.hlc != "" {
				if c.rev.Reason != "auto" && db.CompareHLC(c.hlc, anchorHLC) <= 0 {
					atOrBefore = append(atOrBefore, c)
				}
				continue
			}
			// Un-HLC'd local revision (e.g. recorded while disconnected or seeded in tests).
			if c.rev.Reason == "auto" && hasWall && c.rev.CreatedAt < baseWallMs {
				continue
			}
			atOrBefore = append(atOrBefore, c)
		}
		if len(atOrBefore) > 0 {
			sort.Slice(atOrBefore, func(i, j int) bool {
				if hasWall {
					di := absInt64(atOrBefore[i].rev.CreatedAt - baseWallMs)
					dj := absInt64(atOrBefore[j].rev.CreatedAt - baseWallMs)
					if di != dj {
						return di < dj
					}
				}
				if atOrBefore[i].rev.CreatedAt != atOrBefore[j].rev.CreatedAt {
					return atOrBefore[i].rev.CreatedAt > atOrBefore[j].rev.CreatedAt
				}
				return atOrBefore[i].rev.ID > atOrBefore[j].rev.ID
			})
			chosen := atOrBefore[0].rev
			return &chosen
		}
		return nil
	}

	// Fallback when BaseHLC is absent: only use an un-HLC'd or non-"auto" revision if unambiguous.
	var fallback []revCandidate
	for _, c := range cands {
		if c.hlc == "" || c.rev.Reason != "auto" {
			fallback = append(fallback, c)
		}
	}
	if len(fallback) > 0 {
		sort.Slice(fallback, func(i, j int) bool {
			if fallback[i].rev.CreatedAt != fallback[j].rev.CreatedAt {
				return fallback[i].rev.CreatedAt > fallback[j].rev.CreatedAt
			}
			return fallback[i].rev.ID > fallback[j].rev.ID
		})
		chosen := fallback[0].rev
		return &chosen
	}
	return nil
}

func absInt64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func rebuildNoteLinksTx(ctx context.Context, tx db.Tx, n model.Note, nowMs int64) error {
	if n.DeletedAt != nil {
		// Soft-delete clears only outgoing links (preserving incoming backlinks so restoring from Trash keeps them).
		return tx.ReplaceNoteLinks(ctx, n.ID, nil)
	}
	extracted := tiptap.ExtractNoteLinks(n.ContentJSON)
	links := make([]model.NoteLink, 0, len(extracted))
	for _, ex := range extracted {
		tid := strings.TrimSpace(ex.TargetID)
		if tid == "" || tid == n.ID {
			continue
		}
		links = append(links, model.NoteLink{
			SourceNoteID: n.ID,
			TargetNoteID: tid,
			Heading:      strings.TrimSpace(ex.Heading),
			Context:      ex.Context,
			CreatedAt:    nowMs,
		})
	}
	return tx.ReplaceNoteLinks(ctx, n.ID, links)
}

func applyPropertyDefUpsertTx(ctx context.Context, tx db.Tx, syncTx db.TxSyncOps, op OpRecord, localHead string, opts applyOptions) (bool, error) {
	var remote model.PropertyDefinition
	if err := json.Unmarshal(op.Payload, &remote); err != nil {
		return false, fmt.Errorf("unmarshal property_def op %s: %w", op.EntityID, err)
	}
	if remote.ID == "" {
		remote.ID = op.EntityID
	}

	existing, err := tx.GetPropertyDef(ctx, remote.ID)
	if err != nil {
		return false, err
	}
	if existing != nil && localHead != "" && op.HLC == localHead {
		return false, nil
	}
	remoteWins := localHead == "" || db.CompareHLC(op.HLC, localHead) > 0

	if existing == nil {
		if err := tx.UpsertPropertyDef(ctx, remote); err != nil {
			return false, err
		}
		if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityPropertyDef, remote.ID, op.HLC); err != nil {
			return false, err
		}
		return true, nil
	}

	key := db.SyncEntityKey(db.SyncEntityPropertyDef, remote.ID)
	_, hasPendingLocal := opts.pendingLocal[key]
	isCausalForward := remoteWins && (opts.fromSnapshot && !hasPendingLocal || (localHead != "" && op.BaseHLC != "" && op.BaseHLC == localHead))

	// Pure causal update: honor exact remote ConfigJSON (so deleted tags / select options propagate cleanly).
	if isCausalForward {
		if err := tx.UpsertPropertyDef(ctx, remote); err != nil {
			return false, err
		}
		if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityPropertyDef, remote.ID, op.HLC); err != nil {
			return false, err
		}
		return true, nil
	}

	// True concurrent offline edit: union-merge option sets so neither device's newly added tags/options are lost.
	mergedCfg, cfgChanged := mergePropertyConfigOptions(existing.ConfigJSON, remote.ConfigJSON, remoteWins)
	if !remoteWins && !cfgChanged {
		return false, nil
	}

	merged := *existing
	if remoteWins {
		merged = remote
	}
	merged.ConfigJSON = mergedCfg
	if err := tx.UpsertPropertyDef(ctx, merged); err != nil {
		return false, err
	}
	if remoteWins {
		if err := syncTx.SetSyncEntityHead(ctx, db.SyncEntityPropertyDef, remote.ID, op.HLC); err != nil {
			return false, err
		}
	}
	return true, nil
}

// mergePropertyConfigOptions merges select/multi_select/status/Tags option sets across two
// devices so concurrent additions (e.g. Device A adds #ai, Device B adds #finance) union cleanly
// without overwriting either side. Supports both map-shaped options (SysPropTagsID) and array-shaped
// options (Collection select/multi_select/status).
func mergePropertyConfigOptions(localJSON, remoteJSON string, remoteWins bool) (string, bool) {
	var localMap, remoteMap map[string]json.RawMessage
	_ = json.Unmarshal([]byte(strings.TrimSpace(localJSON)), &localMap)
	_ = json.Unmarshal([]byte(strings.TrimSpace(remoteJSON)), &remoteMap)
	if localMap == nil && remoteMap == nil {
		if remoteWins {
			return remoteJSON, remoteJSON != localJSON
		}
		return localJSON, false
	}

	winner := localMap
	if remoteWins && remoteMap != nil {
		winner = remoteMap
	}
	if winner == nil {
		winner = map[string]json.RawMessage{}
	}
	out := make(map[string]json.RawMessage, len(winner))
	for k, v := range winner {
		out[k] = v
	}

	localOptsRaw := localMap["options"]
	remoteOptsRaw := remoteMap["options"]
	if len(bytes.TrimSpace(localOptsRaw)) > 0 && len(bytes.TrimSpace(remoteOptsRaw)) > 0 {
		mergedOpts, ok := mergeOptionsPayload(localOptsRaw, remoteOptsRaw, remoteWins)
		if ok {
			out["options"] = mergedOpts
		}
	} else if len(bytes.TrimSpace(localOptsRaw)) > 0 {
		out["options"] = localOptsRaw
	} else if len(bytes.TrimSpace(remoteOptsRaw)) > 0 {
		out["options"] = remoteOptsRaw
	}

	encoded, err := json.Marshal(out)
	if err != nil {
		if remoteWins {
			return remoteJSON, remoteJSON != localJSON
		}
		return localJSON, false
	}
	res := string(encoded)
	return res, res != strings.TrimSpace(localJSON)
}

func mergeOptionsPayload(localRaw, remoteRaw json.RawMessage, remoteWins bool) (json.RawMessage, bool) {
	lt := bytes.TrimSpace(localRaw)
	rt := bytes.TrimSpace(remoteRaw)
	if len(lt) == 0 || len(rt) == 0 {
		return nil, false
	}

	// Case 1: Map-shaped options (e.g. SysPropTagsID: {"<id>": {...}}).
	if lt[0] == '{' && rt[0] == '{' {
		var lm, rm map[string]json.RawMessage
		if json.Unmarshal(lt, &lm) != nil || json.Unmarshal(rt, &rm) != nil {
			return nil, false
		}
		merged := make(map[string]json.RawMessage, len(lm)+len(rm))
		for k, v := range lm {
			merged[k] = v
		}
		for k, v := range rm {
			if _, exists := merged[k]; !exists || remoteWins {
				merged[k] = v
			}
		}
		enc, err := json.Marshal(merged)
		if err != nil {
			return nil, false
		}
		return enc, true
	}

	// Case 2: Array-shaped options (e.g. Collection select/multi_select/status: [{"id":...}, ...]).
	if lt[0] == '[' && rt[0] == '[' {
		var la, ra []map[string]any
		if json.Unmarshal(lt, &la) != nil || json.Unmarshal(rt, &ra) != nil {
			return nil, false
		}
		primary, secondary := la, ra
		if remoteWins {
			primary, secondary = ra, la
		}
		seen := make(map[string]struct{}, len(primary)+len(secondary))
		merged := make([]map[string]any, 0, len(primary)+len(secondary))
		optKey := func(o map[string]any) string {
			if id, ok := o["id"].(string); ok && strings.TrimSpace(id) != "" {
				return "id:" + strings.TrimSpace(id)
			}
			if lbl, ok := o["label"].(string); ok && strings.TrimSpace(lbl) != "" {
				return "lbl:" + strings.ToLower(strings.TrimSpace(lbl))
			}
			return ""
		}
		for _, o := range primary {
			k := optKey(o)
			if k != "" {
				if _, dup := seen[k]; dup {
					continue
				}
				seen[k] = struct{}{}
			}
			merged = append(merged, o)
		}
		for _, o := range secondary {
			k := optKey(o)
			if k != "" {
				if _, dup := seen[k]; dup {
					continue
				}
				seen[k] = struct{}{}
			}
			merged = append(merged, o)
		}
		enc, err := json.Marshal(merged)
		if err != nil {
			return nil, false
		}
		return enc, true
	}
	return nil, false
}

func applyEntityUpsertTx(ctx context.Context, tx db.Tx, syncTx db.TxSyncOps, op OpRecord) (bool, error) {
	switch op.EntityType {
	case db.SyncEntityFolder:
		var f model.Folder
		if err := json.Unmarshal(op.Payload, &f); err != nil {
			return false, err
		}
		if f.ID == "" {
			f.ID = op.EntityID
		}
		if f.ParentID != nil && *f.ParentID == f.ID {
			f.ParentID = nil
		}
		return true, tx.UpsertFolder(ctx, f)

	case db.SyncEntityDatabase:
		var d model.Database
		if err := json.Unmarshal(op.Payload, &d); err != nil {
			return false, err
		}
		if d.ID == "" {
			d.ID = op.EntityID
		}
		return true, tx.UpsertDatabase(ctx, d)

	case db.SyncEntityView:
		var v model.View
		if err := json.Unmarshal(op.Payload, &v); err != nil {
			return false, err
		}
		if v.ID == "" {
			v.ID = op.EntityID
		}
		return true, tx.UpsertView(ctx, v)

	case db.SyncEntityNotePropVal:
		var v model.NotePropertyValue
		if err := json.Unmarshal(op.Payload, &v); err != nil {
			return false, err
		}
		if v.NoteID == "" || v.PropertyID == "" {
			if nid, pid, ok := db.SplitNotePropValSyncID(op.EntityID); ok {
				v.NoteID = nid
				v.PropertyID = pid
			}
		}
		return true, tx.UpsertNotePropertyValue(ctx, v)

	case db.SyncEntityBlob:
		var b model.Blob
		if err := json.Unmarshal(op.Payload, &b); err != nil {
			return false, err
		}
		if b.SHA256 == "" {
			b.SHA256 = op.EntityID
		}
		return true, tx.UpsertBlob(ctx, b)

	case db.SyncEntityTemplate:
		var tpl model.Template
		if err := json.Unmarshal(op.Payload, &tpl); err != nil {
			return false, err
		}
		if tpl.ID == "" {
			tpl.ID = op.EntityID
		}
		return true, tx.UpsertTemplate(ctx, tpl)

	case db.SyncEntityWhiteboard:
		var wb model.Whiteboard
		if err := json.Unmarshal(op.Payload, &wb); err != nil {
			return false, err
		}
		if wb.ID == "" {
			wb.ID = op.EntityID
		}
		return true, tx.UpsertWhiteboard(ctx, wb)

	case db.SyncEntityCommentThread:
		var th model.CommentThread
		if err := json.Unmarshal(op.Payload, &th); err != nil {
			return false, err
		}
		if th.ID == "" {
			th.ID = op.EntityID
		}
		return true, tx.UpsertCommentThread(ctx, th)

	case db.SyncEntityCommentMessage:
		var msg model.CommentMessage
		if err := json.Unmarshal(op.Payload, &msg); err != nil {
			return false, err
		}
		if msg.ID == "" {
			msg.ID = op.EntityID
		}
		// Prevent SQLite FK deadlock on comment_messages.thread_id -> comment_threads(id):
		// 1) If parent thread was permanently deleted (tombstoned), drop the orphaned reply cleanly.
		if threadTomb, err := syncTx.GetSyncTombstone(ctx, db.SyncEntityCommentThread, msg.ThreadID); err != nil {
			return false, err
		} else if threadTomb != "" {
			_ = syncTx.SetSyncTombstone(ctx, db.SyncEntityCommentMessage, msg.ID, threadTomb)
			return false, nil
		}
		// 2) If parent thread has not arrived yet (partial/out-of-order cloud chunk), defer cleanly.
		parentThread, err := tx.GetCommentThread(ctx, msg.ThreadID)
		if err != nil {
			return false, err
		}
		if parentThread == nil {
			return false, errDeferredDependency
		}
		return true, tx.UpsertCommentMessage(ctx, msg)

	case db.SyncEntityNoteRevision:
		var rev model.NoteRevision
		if err := json.Unmarshal(op.Payload, &rev); err != nil {
			return false, err
		}
		if rev.ID == "" {
			rev.ID = op.EntityID
		}
		if strings.TrimSpace(rev.NoteID) == "" {
			return false, nil
		}
		parentNote, err := tx.GetNote(ctx, rev.NoteID)
		if err != nil {
			return false, err
		}
		if parentNote == nil {
			if noteTomb, err := syncTx.GetSyncTombstone(ctx, db.SyncEntityNote, rev.NoteID); err != nil {
				return false, err
			} else if noteTomb != "" {
				tomb := noteTomb
				if db.CompareHLC(op.HLC, tomb) > 0 {
					tomb = op.HLC
				}
				_ = syncTx.SetSyncTombstone(ctx, db.SyncEntityNoteRevision, rev.ID, tomb)
				return false, nil
			}
			return false, errDeferredDependency
		}
		if rev.PlainText == "" && len(bytes.TrimSpace(rev.ContentJSON)) > 0 {
			plain, _, _, _ := tiptap.ExtractProjection(rev.ContentJSON)
			rev.PlainText = plain
		}
		revTx, ok := tx.(txNoteRevisionSyncOps)
		if !ok {
			return false, fmt.Errorf("tx does not implement UpsertNoteRevision")
		}
		return true, revTx.UpsertNoteRevision(ctx, rev)

	case db.SyncEntityWorkspacePref:
		var pref model.WorkspacePref
		if err := json.Unmarshal(op.Payload, &pref); err != nil {
			return false, err
		}
		pref.Key = strings.TrimSpace(pref.Key)
		if pref.Key == "" {
			pref.Key = strings.TrimSpace(op.EntityID)
		}
		if pref.Key == "" {
			return false, nil
		}
		prefTx, ok := tx.(txWorkspacePrefSyncOps)
		if !ok {
			return false, fmt.Errorf("tx does not implement UpsertWorkspacePref")
		}
		return true, prefTx.UpsertWorkspacePref(ctx, pref)

	default:
		// Forward-compatibility: silently skip unknown entity types from future Mote versions.
		return false, nil
	}
}

func applyTombstoneTx(ctx context.Context, tx db.Tx, entityType db.SyncEntityType, entityID string) error {
	switch entityType {
	case db.SyncEntityFolder:
		return tx.DeleteFolderRow(ctx, entityID)
	case db.SyncEntityDatabase:
		return tx.DeleteDatabaseRow(ctx, entityID)
	case db.SyncEntityPropertyDef:
		return tx.DeletePropertyDefRow(ctx, entityID)
	case db.SyncEntityView:
		return tx.DeleteViewRow(ctx, entityID)
	case db.SyncEntityNote:
		return tx.DeleteNoteRow(ctx, entityID)
	case db.SyncEntityNoteRevision:
		if revTx, ok := tx.(txNoteRevisionSyncOps); ok {
			return revTx.DeleteNoteRevisionRow(ctx, entityID)
		}
		return fmt.Errorf("tx does not implement DeleteNoteRevisionRow")
	case db.SyncEntityNotePropVal:
		if nid, pid, ok := db.SplitNotePropValSyncID(entityID); ok {
			return tx.DeleteNotePropertyValueRow(ctx, nid, pid)
		}
		return nil
	case db.SyncEntityBlob:
		if blobTx, ok := tx.(txBlobDeleteSyncOps); ok {
			return blobTx.DeleteBlobRow(ctx, entityID)
		}
		return fmt.Errorf("tx does not implement DeleteBlobRow")
	case db.SyncEntityTemplate:
		return tx.DeleteTemplateRow(ctx, entityID)
	case db.SyncEntityWhiteboard:
		return tx.DeleteWhiteboardRow(ctx, entityID)
	case db.SyncEntityCommentThread:
		return tx.DeleteCommentThreadRow(ctx, entityID)
	case db.SyncEntityCommentMessage:
		return tx.DeleteCommentMessageRow(ctx, entityID)
	case db.SyncEntityWorkspacePref:
		if prefTx, ok := tx.(txWorkspacePrefSyncOps); ok {
			return prefTx.DeleteWorkspacePrefRow(ctx, entityID)
		}
		return fmt.Errorf("tx does not implement DeleteWorkspacePrefRow")
	default:
		return nil
	}
}

// breakFolderCyclesTx detects any parent_id cycles introduced by concurrent folder moves on two devices
// (e.g. A moved X under Y while B moved Y under X) and deterministically resets the lowest-HLC folder in
// each cycle back to root (parent_id = NULL).
func breakFolderCyclesTx(ctx context.Context, tx db.Tx, syncTx db.TxSyncOps, nowMs int64) error {
	folders, err := tx.ListFolders(ctx)
	if err != nil {
		return err
	}
	byID := make(map[string]model.Folder, len(folders))
	for _, f := range folders {
		byID[f.ID] = f
	}

	// Deterministic traversal order
	ids := make([]string, 0, len(folders))
	for _, f := range folders {
		ids = append(ids, f.ID)
	}
	sort.Strings(ids)

	for _, startID := range ids {
		visited := make(map[string]int)
		var chain []string
		cur := startID
		for cur != "" {
			if idx, seen := visited[cur]; seen {
				cycle := chain[idx:]
				// Pick deterministic victim: lowest head_hlc (tie-break lexicographically by ID).
				victim := cycle[0]
				victimHLC, _ := syncTx.GetSyncEntityHead(ctx, db.SyncEntityFolder, victim)
				for _, cid := range cycle[1:] {
					cHLC, _ := syncTx.GetSyncEntityHead(ctx, db.SyncEntityFolder, cid)
					cmp := db.CompareHLC(cHLC, victimHLC)
					if cmp < 0 || (cmp == 0 && cid < victim) {
						victim = cid
						victimHLC = cHLC
					}
				}
				vf := byID[victim]
				vf.ParentID = nil
				vf.UpdatedAt = nowMs
				if err := tx.UpsertFolder(ctx, vf); err != nil {
					return err
				}
				byID[victim] = vf
				break
			}
			f, exists := byID[cur]
			if !exists || f.ParentID == nil || *f.ParentID == "" {
				break
			}
			visited[cur] = len(chain)
			chain = append(chain, cur)
			cur = *f.ParentID
		}
	}
	return nil
}

// extractCommentMessages flattens messages already loaded onto threads by ListCommentThreads,
// clears each thread's embedded Messages slice (messages sync as independent entities), and
// returns them sorted in canonical (created_at ASC, id ASC) order without re-querying SQLite.
func extractCommentMessages(threads []model.CommentThread) []model.CommentMessage {
	total := 0
	for i := range threads {
		total += len(threads[i].Messages)
	}
	messages := make([]model.CommentMessage, 0, total)
	for i := range threads {
		if len(threads[i].Messages) > 0 {
			messages = append(messages, threads[i].Messages...)
			threads[i].Messages = nil
		}
	}
	sort.Slice(messages, func(i, j int) bool {
		if messages[i].CreatedAt != messages[j].CreatedAt {
			return messages[i].CreatedAt < messages[j].CreatedAt
		}
		return messages[i].ID < messages[j].ID
	})
	return messages
}

// extractInlineCommentMarks walks a ProseMirror/Tiptap JSON document and maps each
// inline comment mark threadId to its concatenated quoted span text. Returns ok=false
// when rawJSON cannot be parsed so callers never soft-delete threads on corrupt JSON.
func extractInlineCommentMarks(rawJSON []byte) (map[string]string, bool) {
	quotes := make(map[string]string)
	trimmed := bytes.TrimSpace(rawJSON)
	if len(trimmed) == 0 {
		return quotes, true
	}
	var root any
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil, false
	}
	var builders map[string]*strings.Builder
	var walk func(node any)
	walk = func(node any) {
		m, ok := node.(map[string]any)
		if !ok {
			return
		}
		if typ, _ := m["type"].(string); typ == "text" {
			if txt, _ := m["text"].(string); txt != "" {
				if rawMarks, okM := m["marks"].([]any); okM {
					for _, rm := range rawMarks {
						mm, okMM := rm.(map[string]any)
						if !okMM || mm["type"] != "comment" {
							continue
						}
						attrs, _ := mm["attrs"].(map[string]any)
						tid, _ := attrs["threadId"].(string)
						tid = strings.TrimSpace(tid)
						if tid == "" {
							continue
						}
						if builders == nil {
							builders = make(map[string]*strings.Builder)
						}
						sb, exists := builders[tid]
						if !exists {
							sb = &strings.Builder{}
							builders[tid] = sb
						}
						sb.WriteString(txt)
					}
				}
			}
		}
		if children, okC := m["content"].([]any); okC {
			for _, ch := range children {
				walk(ch)
			}
		}
	}
	walk(root)
	for tid, sb := range builders {
		quotes[tid] = sb.String()
	}
	return quotes, true
}

// reconcileConflictedNoteCommentsTx reconciles inline comment threads against the winning
// note ContentJSON after a genuine concurrent note conflict:
//   - An anchor-deleted thread (__mote_anchor_deleted__:) whose comment mark survived in the
//     winning note is revived alongside the messages soft-deleted at the same timestamp.
//   - An active inline thread whose comment mark was removed by the winning note is
//     soft-deleted with the __mote_anchor_deleted__: sentinel so it stays revivable on undo.
//
// Updated threads and messages are enqueued into sync_outbox via EnqueueSyncOutboxEntryInTx.
func reconcileConflictedNoteCommentsTx(ctx context.Context, store *db.SQLStore, tx db.Tx, noteID string, nowMs int64) (int, error) {
	note, err := tx.GetNote(ctx, noteID)
	if err != nil || note == nil || note.DeletedAt != nil {
		return 0, err
	}
	threads, err := tx.ListCommentThreadsByNote(ctx, noteID, true)
	if err != nil || len(threads) == 0 {
		return 0, err
	}
	needsCheck := false
	for _, th := range threads {
		if th.Scope != model.CommentScopeInline {
			continue
		}
		if th.DeletedAt == nil || strings.HasPrefix(th.ResolvedBy, anchorDeletedResolvedByPrefix) {
			needsCheck = true
			break
		}
	}
	if !needsCheck {
		return 0, nil
	}
	inlineQuotes, ok := extractInlineCommentMarks(note.ContentJSON)
	if !ok {
		return 0, nil
	}

	changed := 0
	for _, th := range threads {
		if th.Scope != model.CommentScopeInline {
			continue
		}
		msgs := th.Messages
		th.Messages = nil
		th.ShortID = ""
		th.Resolved = false

		if th.DeletedAt == nil {
			quote, hasMark := inlineQuotes[th.ID]
			if !hasMark {
				for _, m := range msgs {
					if m.DeletedAt != nil {
						continue
					}
					delAt := nowMs
					m.DeletedAt = &delAt
					m.UpdatedAt = nowMs
					if err := tx.UpsertCommentMessage(ctx, m); err != nil {
						return changed, err
					}
					if store != nil {
						if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityCommentMessage, m.ID, db.SyncOpUpsert, m); err != nil {
							return changed, err
						}
					}
				}
				if !strings.HasPrefix(th.ResolvedBy, anchorDeletedResolvedByPrefix) {
					th.ResolvedBy = anchorDeletedResolvedByPrefix + th.ResolvedBy
				}
				delAt := nowMs
				th.DeletedAt = &delAt
				th.UpdatedAt = nowMs
				if err := tx.UpsertCommentThread(ctx, th); err != nil {
					return changed, err
				}
				if store != nil {
					if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityCommentThread, th.ID, db.SyncOpUpsert, th); err != nil {
						return changed, err
					}
				}
				changed++
			} else if strings.TrimSpace(quote) != "" && th.QuoteText != quote {
				th.QuoteText = quote
				th.UpdatedAt = nowMs
				if err := tx.UpsertCommentThread(ctx, th); err != nil {
					return changed, err
				}
				if store != nil {
					if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityCommentThread, th.ID, db.SyncOpUpsert, th); err != nil {
						return changed, err
					}
				}
				changed++
			}
			continue
		}

		if !strings.HasPrefix(th.ResolvedBy, anchorDeletedResolvedByPrefix) {
			continue
		}
		quote, hasMark := inlineQuotes[th.ID]
		if !hasMark {
			continue
		}
		threadDelAt := *th.DeletedAt
		for _, m := range msgs {
			if m.DeletedAt != nil && *m.DeletedAt == threadDelAt {
				m.DeletedAt = nil
				m.UpdatedAt = nowMs
				if err := tx.UpsertCommentMessage(ctx, m); err != nil {
					return changed, err
				}
				if store != nil {
					if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityCommentMessage, m.ID, db.SyncOpUpsert, m); err != nil {
						return changed, err
					}
				}
			}
		}
		th.DeletedAt = nil
		th.ResolvedBy = strings.TrimPrefix(th.ResolvedBy, anchorDeletedResolvedByPrefix)
		if strings.TrimSpace(quote) != "" {
			th.QuoteText = quote
		}
		th.UpdatedAt = nowMs
		if err := tx.UpsertCommentThread(ctx, th); err != nil {
			return changed, err
		}
		if store != nil {
			if err := store.EnqueueSyncOutboxEntryInTx(ctx, tx, db.SyncEntityCommentThread, th.ID, db.SyncOpUpsert, th); err != nil {
				return changed, err
			}
		}
		changed++
	}
	return changed, nil
}

func parseSnapshotWatermarks(raw string) map[string]int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var parsed map[string]int64
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil || len(parsed) == 0 {
		return nil
	}
	out := make(map[string]int64, len(parsed))
	for dev, seq := range parsed {
		if dev != "" && seq > 0 {
			out[dev] = seq
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func encodeSnapshotWatermarks(wm map[string]int64) (string, error) {
	if len(wm) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(wm)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func mergeSnapshotWatermarks(base, incoming map[string]int64) map[string]int64 {
	if len(base) == 0 && len(incoming) == 0 {
		return nil
	}
	out := make(map[string]int64, len(base)+len(incoming))
	for dev, seq := range base {
		if dev != "" && seq > 0 {
			out[dev] = seq
		}
	}
	for dev, seq := range incoming {
		if dev != "" && seq > out[dev] {
			out[dev] = seq
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// computeSnapshotDeviceWatermarks computes per-device highest contiguous applied chunk seq
// starting from previously persisted snapshot watermarks so out-of-order gaps (e.g. chunks 1..5
// and 7 applied while chunk 6 is still delayed) never advance the watermark past 5.
func computeSnapshotDeviceWatermarks(ctx context.Context, store *db.SQLStore, deviceID string) (map[string]int64, error) {
	prevRaw, err := store.GetSyncMeta(ctx, db.SyncMetaLastSnapshotWatermarks)
	if err != nil {
		return nil, err
	}
	prevWM := parseSnapshotWatermarks(prevRaw)

	appliedMap, err := store.ListSyncAppliedFiles(ctx)
	if err != nil {
		return nil, err
	}

	var localOutboxSeq int64
	if rawSeq, sErr := store.GetSyncMeta(ctx, db.SyncMetaOutboxSeq); sErr == nil && rawSeq != "" {
		if v, pErr := strconv.ParseInt(strings.TrimSpace(rawSeq), 10, 64); pErr == nil && v > 0 {
			localOutboxSeq = v
		}
	}

	seqsByDev := make(map[string]map[int64]struct{})
	devSet := make(map[string]struct{}, len(prevWM)+1)
	for dev := range prevWM {
		devSet[dev] = struct{}{}
	}
	if deviceID != "" {
		devSet[deviceID] = struct{}{}
	}
	for _, f := range appliedMap {
		if f.DeviceID == "" || f.DeviceID == "_snapshots" || f.SHA256 == "subsumed-by-snapshot" {
			continue
		}
		seq, _, _, ok := parseChunkFileName(f.FileName)
		if !ok || seq == 0 || seq > math.MaxInt64 {
			continue
		}
		s := seqsByDev[f.DeviceID]
		if s == nil {
			s = make(map[int64]struct{})
			seqsByDev[f.DeviceID] = s
		}
		s[int64(seq)] = struct{}{}
		devSet[f.DeviceID] = struct{}{}
	}

	out := make(map[string]int64, len(devSet))
	for dev := range devSet {
		w := prevWM[dev]
		if w < 0 {
			w = 0
		}
		if seqs := seqsByDev[dev]; len(seqs) > 0 {
			for {
				if _, ok := seqs[w+1]; !ok {
					break
				}
				w++
			}
		}
		if dev == deviceID && localOutboxSeq > w {
			w = localOutboxSeq
		}
		if w > 0 {
			out[dev] = w
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// walkNotesBatched iterates all notes in ListNotesMetadata order (updated_at DESC, id DESC)
// while fetching full content_json rows in bounded batches to cap peak memory usage.
func walkNotesBatched(ctx context.Context, store *db.SQLStore, batchSize int, fn func(model.Note) error) ([]string, error) {
	if batchSize <= 0 {
		batchSize = entityNoteBatchSize
	}
	metas, err := store.ListNotesMetadata(ctx)
	if err != nil {
		return nil, err
	}
	noteIDs := make([]string, len(metas))
	for i, m := range metas {
		noteIDs[i] = m.ID
	}
	metas = nil

	for start := 0; start < len(noteIDs); start += batchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(start+batchSize, len(noteIDs))
		batchIDs := noteIDs[start:end]
		batch, err := store.ListNotesByIDs(ctx, batchIDs)
		if err != nil {
			return nil, err
		}
		byID := make(map[string]model.Note, len(batch))
		for _, n := range batch {
			byID[n.ID] = n
		}
		for _, id := range batchIDs {
			n, ok := byID[id]
			if !ok {
				continue
			}
			if err := fn(n); err != nil {
				return nil, err
			}
		}
	}
	return noteIDs, nil
}

// walkNoteRevisionsByNote reads note_revisions one note at a time in deterministic
// (note_id ASC, created_at ASC, id ASC) order instead of loading the entire table at once.
func walkNoteRevisionsByNote(ctx context.Context, store *db.SQLStore, noteIDs []string, fn func(model.NoteRevision) error) error {
	if len(noteIDs) == 0 {
		return nil
	}
	sortedIDs := append([]string(nil), noteIDs...)
	sort.Strings(sortedIDs)
	for i, noteID := range sortedIDs {
		if i > 0 && noteID == sortedIDs[i-1] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		revs, err := store.ListNoteRevisions(ctx, noteID, maxRevisionsPerNoteQuery)
		if err != nil {
			return err
		}
		slices.Reverse(revs)
		for _, rev := range revs {
			if err := fn(rev); err != nil {
				return err
			}
		}
	}
	return nil
}

// buildSnapshotDoc reads the full canonical state of local SQLite into a SnapshotDoc for compaction.
func buildSnapshotDoc(ctx context.Context, store *db.SQLStore, vaultID, deviceID string) (*SnapshotDoc, error) {
	folders, err := store.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	dbs, err := store.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	props, err := store.ListPropertyDefs(ctx)
	if err != nil {
		return nil, err
	}
	views, err := store.ListViews(ctx)
	if err != nil {
		return nil, err
	}
	var notes []model.Note
	noteIDs, err := walkNotesBatched(ctx, store, entityNoteBatchSize, func(n model.Note) error {
		if len(bytes.TrimSpace(n.ContentJSON)) > 0 {
			n.PlainText = ""
		}
		notes = append(notes, n)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var revs []model.NoteRevision
	if err := walkNoteRevisionsByNote(ctx, store, noteIDs, func(rev model.NoteRevision) error {
		if len(bytes.TrimSpace(rev.ContentJSON)) > 0 {
			rev.PlainText = ""
		}
		revs = append(revs, rev)
		return nil
	}); err != nil {
		return nil, err
	}
	npvs, err := store.ListNotePropertyValues(ctx)
	if err != nil {
		return nil, err
	}
	blobs, err := store.ListBlobs(ctx)
	if err != nil {
		return nil, err
	}
	templates, err := store.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}
	boards, err := store.ListWhiteboards(ctx, true, true)
	if err != nil {
		return nil, err
	}
	for i := range boards {
		boards[i].ElementCount = 0
		boards[i].AttachedNoteIDs = nil
		boards[i].Hidden = false
		boards[i].EffectiveHidden = false
	}
	threads, err := store.ListCommentThreads(ctx, true)
	if err != nil {
		return nil, err
	}
	messages := extractCommentMessages(threads)
	for i := range threads {
		threads[i].ShortID = ""
		threads[i].Resolved = false
	}
	prefs, err := store.ListWorkspacePrefs(ctx)
	if err != nil {
		return nil, err
	}
	heads, err := store.ListAllSyncEntityHeads(ctx)
	if err != nil {
		return nil, err
	}
	tombstones, err := store.ListAllSyncTombstones(ctx)
	if err != nil {
		return nil, err
	}
	watermarks, err := computeSnapshotDeviceWatermarks(ctx, store, deviceID)
	if err != nil {
		return nil, err
	}

	nowMs := time.Now().UnixMilli()
	snapHLC := store.NextHLC(nowMs)
	return &SnapshotDoc{
		SchemaVersion:    ManifestSchemaVersion,
		VaultID:          vaultID,
		SnapshotHLC:      snapHLC,
		CreatedBy:        deviceID,
		CreatedAt:        nowMs,
		DeviceWatermarks: watermarks,
		Folders:          folders,
		Databases:        dbs,
		PropertyDefs:     props,
		Views:            views,
		Notes:            notes,
		NoteRevisions:    revs,
		NotePropValues:   npvs,
		Blobs:            blobs,
		Templates:        templates,
		Whiteboards:      boards,
		CommentThreads:   threads,
		CommentMessages:  messages,
		WorkspacePrefs:   prefs,
		EntityHeads:      heads,
		Tombstones:       tombstones,
	}, nil
}

// snapshotToOpRecords converts a SnapshotDoc into deterministic OpRecords (tombstones + upserts
// keyed by each entity's original HeadHLC or SnapshotHLC) so replay uses the exact same merge engine.
func snapshotToOpRecords(snap *SnapshotDoc) ([]OpRecord, error) {
	if snap == nil {
		return nil, nil
	}
	headByKey := make(map[string]string, len(snap.EntityHeads))
	for _, h := range snap.EntityHeads {
		headByKey[db.SyncEntityKey(h.EntityType, h.EntityID)] = h.HeadHLC
	}
	hlcFor := func(entType db.SyncEntityType, entID string) string {
		if h := headByKey[db.SyncEntityKey(entType, entID)]; h != "" {
			return h
		}
		return snap.SnapshotHLC
	}

	var ops []OpRecord
	appendUpsert := func(entType db.SyncEntityType, entID string, payload any) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		ops = append(ops, OpRecord{
			HLC:        hlcFor(entType, entID),
			DeviceID:   snap.CreatedBy,
			EntityType: entType,
			EntityID:   entID,
			OpType:     db.SyncOpUpsert,
			Payload:    raw,
		})
		return nil
	}

	for _, t := range snap.Tombstones {
		ops = append(ops, OpRecord{
			HLC:        t.DeletedHLC,
			DeviceID:   snap.CreatedBy,
			EntityType: t.EntityType,
			EntityID:   t.EntityID,
			OpType:     db.SyncOpTombstone,
		})
	}
	for _, f := range snap.Folders {
		if err := appendUpsert(db.SyncEntityFolder, f.ID, f); err != nil {
			return nil, err
		}
	}
	for _, d := range snap.Databases {
		if err := appendUpsert(db.SyncEntityDatabase, d.ID, d); err != nil {
			return nil, err
		}
	}
	for _, p := range snap.PropertyDefs {
		if err := appendUpsert(db.SyncEntityPropertyDef, p.ID, p); err != nil {
			return nil, err
		}
	}
	for _, v := range snap.Views {
		if err := appendUpsert(db.SyncEntityView, v.ID, v); err != nil {
			return nil, err
		}
	}
	for _, n := range snap.Notes {
		if err := appendUpsert(db.SyncEntityNote, n.ID, n); err != nil {
			return nil, err
		}
	}
	for _, rev := range snap.NoteRevisions {
		if err := appendUpsert(db.SyncEntityNoteRevision, rev.ID, rev); err != nil {
			return nil, err
		}
	}
	for _, pv := range snap.NotePropValues {
		if err := appendUpsert(db.SyncEntityNotePropVal, db.NotePropValSyncID(pv.NoteID, pv.PropertyID), pv); err != nil {
			return nil, err
		}
	}
	for _, b := range snap.Blobs {
		if err := appendUpsert(db.SyncEntityBlob, b.SHA256, b); err != nil {
			return nil, err
		}
	}
	for _, tpl := range snap.Templates {
		if err := appendUpsert(db.SyncEntityTemplate, tpl.ID, tpl); err != nil {
			return nil, err
		}
	}
	for _, wb := range snap.Whiteboards {
		if err := appendUpsert(db.SyncEntityWhiteboard, wb.ID, wb); err != nil {
			return nil, err
		}
	}
	for _, th := range snap.CommentThreads {
		if err := appendUpsert(db.SyncEntityCommentThread, th.ID, th); err != nil {
			return nil, err
		}
	}
	for _, msg := range snap.CommentMessages {
		if err := appendUpsert(db.SyncEntityCommentMessage, msg.ID, msg); err != nil {
			return nil, err
		}
	}
	for _, p := range snap.WorkspacePrefs {
		if err := appendUpsert(db.SyncEntityWorkspacePref, p.Key, p); err != nil {
			return nil, err
		}
	}
	return ops, nil
}

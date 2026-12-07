package syncfolder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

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
	appliedOps      int
	conflicts       int
	conflictNoteIDs []string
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

		// Special case: note checks for true concurrent edits and preserves loser into note_revisions.
		if op.EntityType == db.SyncEntityNote {
			applied, conflict, err := applyNoteUpsertTx(ctx, tx, syncTx, op, localHead, nowMs, opts)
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

func applyNoteUpsertTx(ctx context.Context, tx db.Tx, syncTx db.TxSyncOps, op OpRecord, localHead string, nowMs int64, opts applyOptions) (applied bool, conflict bool, err error) {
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

	key := db.SyncEntityKey(db.SyncEntityNote, remote.ID)
	_, hasPendingLocal := opts.pendingLocal[key]

	// Detect true concurrent edit while avoiding false positives on compacted snapshot fast-forwards.
	var isConcurrent bool
	if existing != nil && !notesEquivalent(*existing, remote) {
		if opts.fromSnapshot {
			localEditedAfterSnap := localHead != "" &&
				opts.snapshotHLC != "" &&
				db.CompareHLC(localHead, opts.snapshotHLC) > 0 &&
				(opts.localDeviceID == "" || strings.HasSuffix(localHead, "-"+opts.localDeviceID))
			isConcurrent = localHead == "" || hasPendingLocal || localEditedAfterSnap
		} else {
			isCausalForward := localHead != "" && op.BaseHLC != "" && op.BaseHLC == localHead
			isConcurrent = localHead == "" || (op.HLC != localHead && !isCausalForward)
		}
	}

	remoteWins := localHead == "" || db.CompareHLC(op.HLC, localHead) > 0

	if isConcurrent {
		conflict = true
		loser := remote
		if remoteWins {
			loser = *existing
		}
		plain, _, _, _ := tiptap.ExtractProjection(loser.ContentJSON)
		if plain == "" {
			plain = loser.PlainText
		}
		rev := model.NoteRevision{
			ID:          model.NewUUIDv7(),
			NoteID:      remote.ID,
			Title:       loser.Title,
			ContentJSON: loser.ContentJSON,
			PlainText:   plain,
			Reason:      "sync_conflict",
			CreatedAt:   nowMs,
		}
		if err := tx.InsertNoteRevision(ctx, rev); err != nil {
			return false, true, err
		}
	}

	if !remoteWins {
		return false, conflict, nil
	}

	// Recompute derived projection fields cleanly from ContentJSON.
	if len(bytes.TrimSpace(remote.ContentJSON)) > 0 {
		plain, excerpt, cover, _ := tiptap.ExtractProjection(remote.ContentJSON)
		remote.PlainText = plain
		remote.Excerpt = excerpt
		if remote.CoverBlobHash == "" {
			remote.CoverBlobHash = cover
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

func notesEquivalent(a, b model.Note) bool {
	if a.Title != b.Title {
		return false
	}
	return bytes.Equal(bytes.TrimSpace(a.ContentJSON), bytes.TrimSpace(b.ContentJSON))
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
	case db.SyncEntityNotePropVal:
		if nid, pid, ok := db.SplitNotePropValSyncID(entityID); ok {
			return tx.DeleteNotePropertyValueRow(ctx, nid, pid)
		}
		return nil
	case db.SyncEntityTemplate:
		return tx.DeleteTemplateRow(ctx, entityID)
	case db.SyncEntityWhiteboard:
		return tx.DeleteWhiteboardRow(ctx, entityID)
	case db.SyncEntityCommentThread:
		return tx.DeleteCommentThreadRow(ctx, entityID)
	case db.SyncEntityCommentMessage:
		return tx.DeleteCommentMessageRow(ctx, entityID)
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
	notes, err := store.ListNotes(ctx)
	if err != nil {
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
	threads, err := store.ListCommentThreads(ctx, true)
	if err != nil {
		return nil, err
	}
	messages := extractCommentMessages(threads)
	heads, err := store.ListAllSyncEntityHeads(ctx)
	if err != nil {
		return nil, err
	}
	tombstones, err := store.ListAllSyncTombstones(ctx)
	if err != nil {
		return nil, err
	}

	nowMs := time.Now().UnixMilli()
	snapHLC := store.NextHLC(nowMs)
	return &SnapshotDoc{
		SchemaVersion:   ManifestSchemaVersion,
		VaultID:         vaultID,
		SnapshotHLC:     snapHLC,
		CreatedBy:       deviceID,
		CreatedAt:       nowMs,
		Folders:         folders,
		Databases:       dbs,
		PropertyDefs:    props,
		Views:           views,
		Notes:           notes,
		NotePropValues:  npvs,
		Blobs:           blobs,
		Templates:       templates,
		Whiteboards:     boards,
		CommentThreads:  threads,
		CommentMessages: messages,
		EntityHeads:     heads,
		Tombstones:      tombstones,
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
	return ops, nil
}

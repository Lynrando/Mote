package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/hub"
	"github.com/Lynrando/Mote/internal/store/db"
)

// BootstrapStages defines the strict ordered pagination sequence for /api/v1/sync/bootstrap.
var BootstrapStages = []string{
	"databases",
	"folders",
	"property_definitions",
	"views",
	"notes",
	"note_property_values",
}

// BadRequestError represents a client payload validation error (HTTP 400).
type BadRequestError struct {
	Message string
}

func (e *BadRequestError) Error() string { return e.Message }

// CursorExpiredError indicates the client's pull cursor predates min_available_seq (HTTP 410).
type CursorExpiredError struct {
	MinAvailableSeq int64
}

func (e *CursorExpiredError) Error() string {
	return fmt.Sprintf("cursor expired; min_available_seq=%d", e.MinAvailableSeq)
}

// Service coordinates structured local-first synchronization (bootstrap, push, pull, folder purge).
type Service struct {
	store     db.Store
	hub       *hub.Hub
	graceDays int
	nowFn     func() time.Time
}

// NewService constructs a Sync Service.
func NewService(store db.Store, h *hub.Hub, graceDays int) *Service {
	if graceDays < 0 {
		graceDays = 30
	}
	return &Service{
		store:     store,
		hub:       h,
		graceDays: graceDays,
		nowFn:     time.Now,
	}
}

// SetNowFunc overrides the clock for deterministic testing.
func (s *Service) SetNowFunc(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

func (s *Service) nowMs() int64 {
	return s.nowFn().UnixMilli()
}

func (s *Service) graceMs() int64 {
	return int64(s.graceDays) * 24 * int64(time.Hour/time.Millisecond)
}

// BootstrapResponse matches the /api/v1/sync/bootstrap wire contract.
type BootstrapResponse struct {
	BootstrapSeq int64  `json:"bootstrap_seq"`
	Stage        string `json:"stage"`
	Items        any    `json:"items"`
	NextAfterID  string `json:"next_after_id"`
	NextStage    string `json:"next_stage"`
	HasMore      bool   `json:"has_more"`
}

// Bootstrap reads latest entity states (including tombstones within graceDays) in strict stage order.
// Crucially, bootstrap_seq is snapshotted from sync_cursor BEFORE querying any table.
func (s *Service) Bootstrap(ctx context.Context, stage, afterID string, limit int) (*BootstrapResponse, error) {
	if stage == "" {
		stage = BootstrapStages[0]
	}
	stageIdx := -1
	for i, st := range BootstrapStages {
		if st == stage {
			stageIdx = i
			break
		}
	}
	if stageIdx < 0 {
		return nil, &BadRequestError{Message: fmt.Sprintf("invalid bootstrap stage %q", stage)}
	}
	if limit <= 0 {
		limit = 500
	}
	if limit > 1000 {
		limit = 1000
	}

	// Capture cursor watermark BEFORE reading table rows.
	bootstrapSeq, err := s.store.GetLatestSeq(ctx)
	if err != nil {
		return nil, fmt.Errorf("read bootstrap_seq: %w", err)
	}

	tombstoneCutoff := s.nowMs() - s.graceMs()
	fetchLimit := limit + 1

	var (
		items       any
		hasMorePage bool
		lastCursor  string
	)

	switch stage {
	case "databases":
		rows, err := s.store.ListDatabasesPage(ctx, afterID, tombstoneCutoff, fetchLimit)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			hasMorePage = true
			rows = rows[:limit]
		}
		if len(rows) > 0 {
			lastCursor = rows[len(rows)-1].ID
		}
		items = rows

	case "folders":
		rows, err := s.store.ListFoldersPage(ctx, afterID, tombstoneCutoff, fetchLimit)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			hasMorePage = true
			rows = rows[:limit]
		}
		if len(rows) > 0 {
			lastCursor = rows[len(rows)-1].ID
		}
		items = rows

	case "property_definitions":
		rows, err := s.store.ListPropertyDefsPage(ctx, afterID, tombstoneCutoff, fetchLimit)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			hasMorePage = true
			rows = rows[:limit]
		}
		if len(rows) > 0 {
			lastCursor = rows[len(rows)-1].ID
		}
		items = rows

	case "views":
		rows, err := s.store.ListViewsPage(ctx, afterID, tombstoneCutoff, fetchLimit)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			hasMorePage = true
			rows = rows[:limit]
		}
		if len(rows) > 0 {
			lastCursor = rows[len(rows)-1].ID
		}
		items = rows

	case "notes":
		rows, err := s.store.ListNotesPage(ctx, afterID, tombstoneCutoff, fetchLimit)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			hasMorePage = true
			rows = rows[:limit]
		}
		if len(rows) > 0 {
			lastCursor = rows[len(rows)-1].ID
		}
		items = rows

	case "note_property_values":
		afterNote, afterProp := parseCompositeCursor(afterID)
		rows, err := s.store.ListNotePropertyValuesPage(ctx, afterNote, afterProp, tombstoneCutoff, fetchLimit)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			hasMorePage = true
			rows = rows[:limit]
		}
		if len(rows) > 0 {
			last := rows[len(rows)-1]
			lastCursor = last.NoteID + "|" + last.PropertyID
		}
		items = rows
	}

	resp := &BootstrapResponse{
		BootstrapSeq: bootstrapSeq,
		Stage:        stage,
		Items:        items,
	}
	if hasMorePage {
		resp.HasMore = true
		resp.NextStage = stage
		resp.NextAfterID = lastCursor
	} else if stageIdx+1 < len(BootstrapStages) {
		resp.HasMore = true
		resp.NextStage = BootstrapStages[stageIdx+1]
		resp.NextAfterID = ""
	} else {
		resp.HasMore = false
		resp.NextStage = ""
		resp.NextAfterID = ""
	}
	return resp, nil
}

// PushOp is a single client mutation in POST /api/v1/sync/push.
type PushOp struct {
	OpID       string          `json:"op_id"`
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	HLC        string          `json:"hlc"`
	Payload    json.RawMessage `json:"payload"`
}

// AcceptedOp reports the assigned server_seq for an accepted (or already-applied) op_id.
type AcceptedOp struct {
	OpID      string `json:"op_id"`
	ServerSeq int64  `json:"server_seq"`
}

// PushResponse matches POST /api/v1/sync/push response wire format.
type PushResponse struct {
	Accepted        []AcceptedOp        `json:"accepted"`
	LatestServerSeq int64               `json:"latest_server_seq"`
	Warnings        []model.SyncWarning `json:"warnings,omitempty"`
}

type indexedOp struct {
	origIdx int
	op      PushOp
}

func entityTypePriority(et string) int {
	switch et {
	case "database", "folder":
		return 0
	case "property_def", "view":
		return 1
	case "note_meta":
		return 2
	case "property_val":
		return 3
	default:
		return 99
	}
}

// Push applies a batch of structured ops atomically in dependency order with idempotency,
// field-level LWW, container mutual exclusion, raw-LWW folder merging + cycle warning,
// and Add-Wins multi_select merging.
func (s *Service) Push(ctx context.Context, deviceID string, ops []PushOp) (*PushResponse, error) {
	if len(ops) == 0 {
		latest, err := s.store.GetLatestSeq(ctx)
		if err != nil {
			return nil, err
		}
		return &PushResponse{
			Accepted:        []AcceptedOp{},
			LatestServerSeq: latest,
		}, nil
	}

	// Pre-validate ops before opening transaction.
	ordered := make([]indexedOp, len(ops))
	for i, op := range ops {
		if strings.TrimSpace(op.OpID) == "" {
			return nil, &BadRequestError{Message: fmt.Sprintf("ops[%d].op_id is required", i)}
		}
		if entityTypePriority(op.EntityType) == 99 {
			return nil, &BadRequestError{Message: fmt.Sprintf("ops[%d].entity_type %q is invalid", i, op.EntityType)}
		}
		if strings.TrimSpace(op.EntityID) == "" {
			return nil, &BadRequestError{Message: fmt.Sprintf("ops[%d].entity_id is required", i)}
		}
		ordered[i] = indexedOp{origIdx: i, op: op}
	}

	// Enforce deterministic dependency order inside the transaction:
	// database/folder -> property_def/view -> note_meta -> property_val.
	sort.SliceStable(ordered, func(i, j int) bool {
		return entityTypePriority(ordered[i].op.EntityType) < entityTypePriority(ordered[j].op.EntityType)
	})

	nowMs := s.nowMs()
	accepted := make([]AcceptedOp, len(ops))
	var (
		warnings  []model.SyncWarning
		sseEvents []model.SSEEvent
		latestSeq int64
	)

	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		hasFolderOp := false
		for _, item := range ordered {
			if item.op.EntityType == "folder" {
				hasFolderOp = true
				break
			}
		}

		var preDetached map[string]bool
		if hasFolderOp {
			preFolders, err := tx.ListAllFolders(ctx)
			if err != nil {
				return err
			}
			preDetached = ResolveFolderTree(preFolders).DetachedCycles
		}

		for _, item := range ordered {
			op := item.op
			if existingSeq, found, err := tx.GetAppliedOp(ctx, op.OpID); err != nil {
				return err
			} else if found {
				accepted[item.origIdx] = AcceptedOp{OpID: op.OpID, ServerSeq: existingSeq}
				if existingSeq > latestSeq {
					latestSeq = existingSeq
				}
				continue
			}

			var (
				seq     int64
				ev      model.SyncEvent
				procErr error
			)
			switch op.EntityType {
			case "database":
				seq, ev, procErr = s.applyDatabaseOp(ctx, tx, deviceID, op, nowMs)
			case "folder":
				seq, ev, procErr = s.applyFolderOp(ctx, tx, deviceID, op, nowMs)
			case "property_def":
				seq, ev, procErr = s.applyPropertyDefOp(ctx, tx, deviceID, op, nowMs)
			case "view":
				seq, ev, procErr = s.applyViewOp(ctx, tx, deviceID, op, nowMs)
			case "note_meta":
				seq, ev, procErr = s.applyNoteMetaOp(ctx, tx, deviceID, op, nowMs)
			case "property_val":
				seq, ev, procErr = s.applyPropertyValOp(ctx, tx, deviceID, op, nowMs)
			default:
				procErr = &BadRequestError{Message: fmt.Sprintf("unsupported entity_type %q", op.EntityType)}
			}
			if procErr != nil {
				return procErr
			}

			if err := tx.RecordAppliedOp(ctx, op.OpID, seq, nowMs); err != nil {
				return err
			}
			if err := tx.AppendSyncEvent(ctx, ev); err != nil {
				return err
			}
			accepted[item.origIdx] = AcceptedOp{OpID: op.OpID, ServerSeq: seq}
			if seq > latestSeq {
				latestSeq = seq
			}
			sseEvents = append(sseEvents, model.SSEEvent{
				ServerSeq:      seq,
				Kind:           ev.Kind,
				EntityType:     ev.EntityType,
				EntityID:       ev.EntityID,
				OriginDeviceID: deviceID,
			})
		}

		// After persisting Raw LWW folder edges, run two-phase ResolveFolderTree in memory
		// and report newly detected cycles as non-fatal warnings without mutating DB edges.
		if hasFolderOp {
			postFolders, err := tx.ListAllFolders(ctx)
			if err != nil {
				return err
			}
			postTree := ResolveFolderTree(postFolders)
			for _, fid := range postTree.DetachedList {
				if !preDetached[fid] {
					warnings = append(warnings, model.SyncWarning{
						Code:     "folder_cycle_detached",
						FolderID: fid,
					})
				}
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if latestSeq == 0 {
		if seq, err := s.store.GetLatestSeq(ctx); err == nil {
			latestSeq = seq
		}
	}

	if s.hub != nil && len(sseEvents) > 0 {
		s.hub.PublishBatch(sseEvents)
	}

	return &PushResponse{
		Accepted:        accepted,
		LatestServerSeq: latestSeq,
		Warnings:        warnings,
	}, nil
}

// PullResponse matches GET /api/v1/sync/pull wire format.
type PullResponse struct {
	Events  []model.SyncEvent `json:"events"`
	NextSeq int64             `json:"next_seq"`
	HasMore bool              `json:"has_more"`
}

// Pull fetches incremental sync events strictly after since.
// Returns CursorExpiredError (410 Gone) when since > 0 && since < min_available_seq.
func (s *Service) Pull(ctx context.Context, deviceID string, since int64, limit int) (*PullResponse, error) {
	if since < 0 {
		since = 0
	}
	if limit <= 0 {
		limit = 500
	}
	if limit > 1000 {
		limit = 1000
	}

	meta, err := s.store.GetInstanceMeta(ctx)
	if err != nil {
		return nil, err
	}
	if since > 0 && since < meta.MinAvailableSeq {
		return nil, &CursorExpiredError{MinAvailableSeq: meta.MinAvailableSeq}
	}

	events, err := s.store.ListSyncEventsSince(ctx, since, limit+1)
	if err != nil {
		return nil, err
	}
	hasMore := false
	if len(events) > limit {
		hasMore = true
		events = events[:limit]
	}
	nextSeq := since
	if len(events) > 0 {
		nextSeq = events[len(events)-1].ServerSeq
	}

	if deviceID != "" {
		_ = s.store.TouchDevicePull(ctx, deviceID, nextSeq, s.nowMs())
	}

	return &PullResponse{
		Events:  events,
		NextSeq: nextSeq,
		HasMore: hasMore,
	}, nil
}

// PurgeExpiredFolders physically removes folders soft-deleted beyond graceDays.
// Before deletion, any surviving child folders or notes still pointing to an expired folder
// are deterministically reparented to the nearest alive ancestor (via ResolveFolderTree)
// and emitted as normal sync_events.
func (s *Service) PurgeExpiredFolders(ctx context.Context) (int, error) {
	nowMs := s.nowMs()
	cutoff := nowMs - s.graceMs()
	var (
		purgedCount int
		sseEvents   []model.SSEEvent
	)

	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		expired, err := tx.ListExpiredFolders(ctx, cutoff)
		if err != nil {
			return err
		}
		if len(expired) == 0 {
			return nil
		}

		allFolders, err := tx.ListAllFolders(ctx)
		if err != nil {
			return err
		}
		tree := ResolveFolderTree(allFolders)

		for _, exp := range expired {
			targetParent := tree.EffectiveParent[exp.ID]

			// Reparent surviving child folders pointing to exp.
			children, err := tx.ListActiveFoldersByParent(ctx, exp.ID)
			if err != nil {
				return err
			}
			for _, child := range children {
				newHLC := model.MaxHLCPlusOne(nowMs, model.ServerNodePrefix, child.ParentHLC, child.UpdatedHLC)
				child.ParentID = cloneStrPtr(targetParent)
				child.ParentHLC = newHLC
				child.UpdatedHLC = newHLC
				seq, err := tx.NextServerSeq(ctx)
				if err != nil {
					return err
				}
				child.ServerSeq = seq
				if err := tx.UpsertFolder(ctx, child); err != nil {
					return err
				}
				raw, _ := json.Marshal(child)
				ev := model.SyncEvent{
					ServerSeq:  seq,
					Kind:       "meta",
					EntityType: "folder",
					EntityID:   child.ID,
					HLC:        newHLC,
					DeviceID:   "server-gc",
					Payload:    raw,
					CreatedAt:  nowMs,
				}
				if err := tx.AppendSyncEvent(ctx, ev); err != nil {
					return err
				}
				sseEvents = append(sseEvents, model.SSEEvent{
					ServerSeq:      seq,
					Kind:           ev.Kind,
					EntityType:     ev.EntityType,
					EntityID:       ev.EntityID,
					OriginDeviceID: "server-gc",
				})
			}

			// Reparent surviving notes pointing to exp.
			notes, err := tx.ListActiveNotesByFolder(ctx, exp.ID)
			if err != nil {
				return err
			}
			for _, note := range notes {
				newHLC := model.MaxHLCPlusOne(nowMs, model.ServerNodePrefix, note.PlacementHLC, note.UpdatedHLC)
				note.FolderID = cloneStrPtr(targetParent)
				note.DatabaseID = nil
				note.PlacementHLC = newHLC
				note.UpdatedHLC = newHLC
				seq, err := tx.NextServerSeq(ctx)
				if err != nil {
					return err
				}
				note.ServerSeq = seq
				if err := tx.UpsertNote(ctx, note); err != nil {
					return err
				}
				raw, _ := json.Marshal(note)
				ev := model.SyncEvent{
					ServerSeq:  seq,
					Kind:       "meta",
					EntityType: "note_meta",
					EntityID:   note.ID,
					HLC:        newHLC,
					DeviceID:   "server-gc",
					Payload:    raw,
					CreatedAt:  nowMs,
				}
				if err := tx.AppendSyncEvent(ctx, ev); err != nil {
					return err
				}
				sseEvents = append(sseEvents, model.SSEEvent{
					ServerSeq:      seq,
					Kind:           ev.Kind,
					EntityType:     ev.EntityType,
					EntityID:       ev.EntityID,
					OriginDeviceID: "server-gc",
				})
			}

			if err := tx.DeleteFolderRow(ctx, exp.ID); err != nil {
				return err
			}
			purgedCount++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}

	if s.hub != nil && len(sseEvents) > 0 {
		s.hub.PublishBatch(sseEvents)
	}
	return purgedCount, nil
}

// --- Per-entity merge handlers ---

func (s *Service) applyDatabaseOp(ctx context.Context, tx db.Tx, deviceID string, op PushOp, nowMs int64) (int64, model.SyncEvent, error) {
	var in model.Database
	if err := json.Unmarshal(op.Payload, &in); err != nil {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "invalid database payload: " + err.Error()}
	}
	if in.ID == "" {
		in.ID = op.EntityID
	}
	if in.UpdatedHLC == "" {
		in.UpdatedHLC = op.HLC
	}
	if in.CreatedAt == 0 {
		in.CreatedAt = nowMs
	}
	if in.SortOrder == "" {
		in.SortOrder = "a0"
	}

	existing, err := tx.GetDatabase(ctx, in.ID)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged := in
	if existing != nil {
		merged = *existing
		if model.CompareHLC(in.UpdatedHLC, existing.UpdatedHLC) >= 0 {
			merged.Name = in.Name
			merged.Icon = in.Icon
			merged.Description = in.Description
			if in.SortOrder != "" {
				merged.SortOrder = in.SortOrder
			}
			merged.UpdatedHLC = in.UpdatedHLC
		}
		merged.DeletedAt, merged.DeletedHLC = mergeSimpleDelete(existing.DeletedAt, existing.DeletedHLC, in.DeletedAt, in.DeletedHLC, in.UpdatedHLC)
	}

	seq, err := tx.NextServerSeq(ctx)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged.ServerSeq = seq
	if err := tx.UpsertDatabase(ctx, merged); err != nil {
		return 0, model.SyncEvent{}, err
	}
	raw, _ := json.Marshal(merged)
	return seq, model.SyncEvent{
		ServerSeq:  seq,
		Kind:       "meta",
		EntityType: "database",
		EntityID:   merged.ID,
		HLC:        maxHLC(merged.UpdatedHLC, op.HLC),
		DeviceID:   deviceID,
		Payload:    raw,
		CreatedAt:  nowMs,
	}, nil
}

func (s *Service) applyFolderOp(ctx context.Context, tx db.Tx, deviceID string, op PushOp, nowMs int64) (int64, model.SyncEvent, error) {
	var in model.Folder
	if err := json.Unmarshal(op.Payload, &in); err != nil {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "invalid folder payload: " + err.Error()}
	}
	if in.ID == "" {
		in.ID = op.EntityID
	}
	in.ParentID = normalizeNullableID(in.ParentID)
	if in.ParentID != nil && *in.ParentID == in.ID {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "folder cannot be its own parent"}
	}
	if in.UpdatedHLC == "" {
		in.UpdatedHLC = op.HLC
	}
	if in.CreatedAt == 0 {
		in.CreatedAt = nowMs
	}
	if in.SortOrder == "" {
		in.SortOrder = "a0"
	}

	existing, err := tx.GetFolder(ctx, in.ID)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}

	merged := in
	if existing != nil {
		merged = *existing
		// Strict Raw LWW per field group:
		// name_hlc -> (name, icon)
		if in.NameHLC != "" && model.CompareHLC(in.NameHLC, existing.NameHLC) >= 0 {
			merged.Name = in.Name
			merged.Icon = in.Icon
			merged.NameHLC = in.NameHLC
		} else if existing.NameHLC == "" && in.NameHLC == "" && model.CompareHLC(in.UpdatedHLC, existing.UpdatedHLC) >= 0 {
			merged.Name = in.Name
			merged.Icon = in.Icon
		}
		// sort_hlc -> sort_order
		if in.SortHLC != "" && model.CompareHLC(in.SortHLC, existing.SortHLC) >= 0 {
			if in.SortOrder != "" {
				merged.SortOrder = in.SortOrder
			}
			merged.SortHLC = in.SortHLC
		} else if existing.SortHLC == "" && in.SortHLC == "" && in.SortOrder != "" && model.CompareHLC(in.UpdatedHLC, existing.UpdatedHLC) >= 0 {
			merged.SortOrder = in.SortOrder
		}
		// parent_hlc -> parent_id (strict Raw LWW, never fabricate HLC!)
		if in.ParentHLC != "" && model.CompareHLC(in.ParentHLC, existing.ParentHLC) >= 0 {
			merged.ParentID = cloneStrPtr(in.ParentID)
			merged.ParentHLC = in.ParentHLC
		}
		merged.UpdatedHLC = maxHLC(existing.UpdatedHLC, in.UpdatedHLC, op.HLC)

		// Soft-delete (Delete-Wins) + explicit Trash restore via revived_hlc ONLY.
		bestDelAt, bestDelHLC := pickMaxDelete(existing.DeletedAt, existing.DeletedHLC, in.DeletedAt, in.DeletedHLC)
		bestRevHLC := pickMaxPtrHLC(existing.RevivedHLC, in.RevivedHLC)

		merged.DeletedHLC = bestDelHLC
		merged.RevivedHLC = bestRevHLC
		if bestDelHLC != nil && (bestRevHLC == nil || model.CompareHLC(*bestRevHLC, *bestDelHLC) <= 0) {
			merged.DeletedAt = bestDelAt
		} else {
			merged.DeletedAt = nil
		}
	} else {
		// New folder row: evaluate delete vs revive consistently.
		if merged.DeletedHLC != nil && (merged.RevivedHLC == nil || model.CompareHLC(*merged.RevivedHLC, *merged.DeletedHLC) <= 0) {
			if merged.DeletedAt == nil {
				t := nowMs
				merged.DeletedAt = &t
			}
		} else if merged.RevivedHLC != nil && merged.DeletedHLC != nil && model.CompareHLC(*merged.RevivedHLC, *merged.DeletedHLC) > 0 {
			merged.DeletedAt = nil
		}
	}

	seq, err := tx.NextServerSeq(ctx)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged.ServerSeq = seq
	if err := tx.UpsertFolder(ctx, merged); err != nil {
		return 0, model.SyncEvent{}, err
	}
	raw, _ := json.Marshal(merged)
	return seq, model.SyncEvent{
		ServerSeq:  seq,
		Kind:       "meta",
		EntityType: "folder",
		EntityID:   merged.ID,
		HLC:        maxHLC(merged.UpdatedHLC, op.HLC),
		DeviceID:   deviceID,
		Payload:    raw,
		CreatedAt:  nowMs,
	}, nil
}

func (s *Service) applyPropertyDefOp(ctx context.Context, tx db.Tx, deviceID string, op PushOp, nowMs int64) (int64, model.SyncEvent, error) {
	var in model.PropertyDefinition
	if err := json.Unmarshal(op.Payload, &in); err != nil {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "invalid property_def payload: " + err.Error()}
	}
	if in.ID == "" {
		in.ID = op.EntityID
	}
	in.DatabaseID = normalizeNullableID(in.DatabaseID)
	if in.UpdatedHLC == "" {
		in.UpdatedHLC = op.HLC
	}
	if in.CreatedAt == 0 {
		in.CreatedAt = nowMs
	}
	if in.ConfigJSON == "" {
		in.ConfigJSON = "{}"
	}
	if in.SortOrder == "" {
		in.SortOrder = "a0"
	}
	if in.SchemaVersion == 0 {
		in.SchemaVersion = 1
	}

	existing, err := tx.GetPropertyDef(ctx, in.ID)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged := in
	if existing != nil {
		merged = *existing
		if model.CompareHLC(in.UpdatedHLC, existing.UpdatedHLC) >= 0 {
			merged.DatabaseID = cloneStrPtr(in.DatabaseID)
			merged.Name = in.Name
			merged.Type = in.Type
			if in.SortOrder != "" {
				merged.SortOrder = in.SortOrder
			}
			if in.SchemaVersion > merged.SchemaVersion {
				merged.SchemaVersion = in.SchemaVersion
			}
			merged.UpdatedHLC = in.UpdatedHLC
		}
		merged.ConfigJSON = mergePropertyConfigJSON(existing.ConfigJSON, in.ConfigJSON, model.CompareHLC(in.UpdatedHLC, existing.UpdatedHLC) >= 0)
		merged.DeletedAt, merged.DeletedHLC = mergeSimpleDelete(existing.DeletedAt, existing.DeletedHLC, in.DeletedAt, in.DeletedHLC, in.UpdatedHLC)
	}

	seq, err := tx.NextServerSeq(ctx)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged.ServerSeq = seq
	if err := tx.UpsertPropertyDef(ctx, merged); err != nil {
		return 0, model.SyncEvent{}, err
	}
	raw, _ := json.Marshal(merged)
	return seq, model.SyncEvent{
		ServerSeq:  seq,
		Kind:       "meta",
		EntityType: "property_def",
		EntityID:   merged.ID,
		HLC:        maxHLC(merged.UpdatedHLC, op.HLC),
		DeviceID:   deviceID,
		Payload:    raw,
		CreatedAt:  nowMs,
	}, nil
}

func (s *Service) applyViewOp(ctx context.Context, tx db.Tx, deviceID string, op PushOp, nowMs int64) (int64, model.SyncEvent, error) {
	var in model.View
	if err := json.Unmarshal(op.Payload, &in); err != nil {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "invalid view payload: " + err.Error()}
	}
	if in.ID == "" {
		in.ID = op.EntityID
	}
	in.DatabaseID = normalizeNullableID(in.DatabaseID)
	if in.UpdatedHLC == "" {
		in.UpdatedHLC = op.HLC
	}
	if in.CreatedAt == 0 {
		in.CreatedAt = nowMs
	}
	if in.FilterJSON == "" {
		in.FilterJSON = "{}"
	}
	if in.SortJSON == "" {
		in.SortJSON = "[]"
	}
	if in.VisiblePropsJSON == "" {
		in.VisiblePropsJSON = "[]"
	}
	if in.SortOrder == "" {
		in.SortOrder = "a0"
	}

	existing, err := tx.GetView(ctx, in.ID)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged := in
	if existing != nil {
		merged = *existing
		if model.CompareHLC(in.UpdatedHLC, existing.UpdatedHLC) >= 0 {
			merged.DatabaseID = cloneStrPtr(in.DatabaseID)
			merged.Name = in.Name
			merged.ViewType = in.ViewType
			merged.FilterJSON = in.FilterJSON
			merged.SortJSON = in.SortJSON
			merged.VisiblePropsJSON = in.VisiblePropsJSON
			if in.SortOrder != "" {
				merged.SortOrder = in.SortOrder
			}
			merged.UpdatedHLC = in.UpdatedHLC
		}
		merged.DeletedAt, merged.DeletedHLC = mergeSimpleDelete(existing.DeletedAt, existing.DeletedHLC, in.DeletedAt, in.DeletedHLC, in.UpdatedHLC)
	}

	seq, err := tx.NextServerSeq(ctx)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged.ServerSeq = seq
	if err := tx.UpsertView(ctx, merged); err != nil {
		return 0, model.SyncEvent{}, err
	}
	raw, _ := json.Marshal(merged)
	return seq, model.SyncEvent{
		ServerSeq:  seq,
		Kind:       "meta",
		EntityType: "view",
		EntityID:   merged.ID,
		HLC:        maxHLC(merged.UpdatedHLC, op.HLC),
		DeviceID:   deviceID,
		Payload:    raw,
		CreatedAt:  nowMs,
	}, nil
}

func (s *Service) applyNoteMetaOp(ctx context.Context, tx db.Tx, deviceID string, op PushOp, nowMs int64) (int64, model.SyncEvent, error) {
	var in model.Note
	if err := json.Unmarshal(op.Payload, &in); err != nil {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "invalid note_meta payload: " + err.Error()}
	}
	if in.ID == "" {
		in.ID = op.EntityID
	}
	in.FolderID = normalizeNullableID(in.FolderID)
	in.DatabaseID = normalizeNullableID(in.DatabaseID)

	// Container mutual exclusion guard: (folder_id != nil && database_id != nil) -> 400 Bad Request.
	if in.FolderID != nil && in.DatabaseID != nil {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "note cannot belong to both a folder and a database"}
	}
	if in.UpdatedHLC == "" {
		in.UpdatedHLC = op.HLC
	}
	if in.CreatedAt == 0 {
		in.CreatedAt = nowMs
	}

	existing, err := tx.GetNote(ctx, in.ID)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}

	wasDeleted := existing != nil && existing.DeletedAt != nil
	merged := in
	if existing != nil {
		merged = *existing

		// Atomic placement_hlc overwrites (folder_id, database_id) pair together.
		if in.PlacementHLC != "" && model.CompareHLC(in.PlacementHLC, existing.PlacementHLC) >= 0 {
			merged.FolderID = cloneStrPtr(in.FolderID)
			merged.DatabaseID = cloneStrPtr(in.DatabaseID)
			merged.PlacementHLC = in.PlacementHLC
		}

		// Field-level HLC for title.
		if in.TitleHLC != "" && model.CompareHLC(in.TitleHLC, existing.TitleHLC) >= 0 {
			merged.Title = in.Title
			merged.TitleHLC = in.TitleHLC
		}

		// Field-level HLC for pinned.
		if in.PinnedHLC != "" && model.CompareHLC(in.PinnedHLC, existing.PinnedHLC) >= 0 {
			merged.Pinned = in.Pinned
			merged.PinnedHLC = in.PinnedHLC
		}

		// Field-level HLC for plain-text projection + cover.
		if in.ProjectionHLC != "" && model.CompareHLC(in.ProjectionHLC, existing.ProjectionHLC) >= 0 {
			merged.PlainText = in.PlainText
			merged.Excerpt = in.Excerpt
			merged.CoverBlobHash = in.CoverBlobHash
			merged.ProjectionHLC = in.ProjectionHLC
			if merged.TitleHLC == "" && in.Title != "" {
				merged.Title = in.Title
			}
		}

		merged.UpdatedHLC = maxHLC(existing.UpdatedHLC, in.UpdatedHLC, op.HLC)

		// Soft-delete vs Edit-Wins revival for notes.
		bestDelAt, bestDelHLC := pickMaxDelete(existing.DeletedAt, existing.DeletedHLC, in.DeletedAt, in.DeletedHLC)
		bestRevHLC := pickMaxPtrHLC(existing.RevivedHLC, in.RevivedHLC)

		// If incoming represents a non-delete structural edit newer than bestDelHLC, revive (Edit-Wins).
		if bestDelHLC != nil && in.DeletedAt == nil && model.CompareHLC(in.UpdatedHLC, *bestDelHLC) > 0 {
			if bestRevHLC == nil || model.CompareHLC(in.UpdatedHLC, *bestRevHLC) > 0 {
				r := in.UpdatedHLC
				bestRevHLC = &r
			}
		}

		merged.DeletedHLC = bestDelHLC
		merged.RevivedHLC = bestRevHLC
		if bestDelHLC != nil && (bestRevHLC == nil || model.CompareHLC(*bestRevHLC, *bestDelHLC) <= 0) {
			merged.DeletedAt = bestDelAt
		} else {
			merged.DeletedAt = nil
		}
	} else {
		if merged.DeletedHLC != nil && (merged.RevivedHLC == nil || model.CompareHLC(*merged.RevivedHLC, *merged.DeletedHLC) <= 0) {
			if merged.DeletedAt == nil {
				t := nowMs
				merged.DeletedAt = &t
			}
		} else if merged.RevivedHLC != nil && merged.DeletedHLC != nil && model.CompareHLC(*merged.RevivedHLC, *merged.DeletedHLC) > 0 {
			merged.DeletedAt = nil
		}
	}

	seq, err := tx.NextServerSeq(ctx)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged.ServerSeq = seq
	if err := tx.UpsertNote(ctx, merged); err != nil {
		return 0, model.SyncEvent{}, err
	}

	// Keep blob_refs synchronized on delete/revive transitions.
	nowDeleted := merged.DeletedAt != nil
	if !wasDeleted && nowDeleted {
		if err := tx.SyncNoteBlobRefs(ctx, merged.ID, nil, nowMs, s.graceMs()); err != nil {
			return 0, model.SyncEvent{}, err
		}
	} else if wasDeleted && !nowDeleted {
		if err := tx.RestoreNoteBlobRefs(ctx, merged.ID, nowMs); err != nil {
			return 0, model.SyncEvent{}, err
		}
	}

	raw, _ := json.Marshal(merged)
	return seq, model.SyncEvent{
		ServerSeq:  seq,
		Kind:       "meta",
		EntityType: "note_meta",
		EntityID:   merged.ID,
		HLC:        maxHLC(merged.UpdatedHLC, op.HLC),
		DeviceID:   deviceID,
		Payload:    raw,
		CreatedAt:  nowMs,
	}, nil
}

func (s *Service) applyPropertyValOp(ctx context.Context, tx db.Tx, deviceID string, op PushOp, nowMs int64) (int64, model.SyncEvent, error) {
	var in model.NotePropertyValue
	if err := json.Unmarshal(op.Payload, &in); err != nil {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "invalid property_val payload: " + err.Error()}
	}
	if in.NoteID == "" || in.PropertyID == "" {
		if parts := strings.SplitN(op.EntityID, ":", 2); len(parts) == 2 {
			if in.NoteID == "" {
				in.NoteID = parts[0]
			}
			if in.PropertyID == "" {
				in.PropertyID = parts[1]
			}
		}
	}
	if in.NoteID == "" || in.PropertyID == "" {
		return 0, model.SyncEvent{}, &BadRequestError{Message: "property_val requires note_id and property_id"}
	}
	if in.UpdatedHLC == "" {
		in.UpdatedHLC = op.HLC
	}
	if in.ValueJSON == "" {
		in.ValueJSON = "null"
	}

	existing, err := tx.GetNotePropertyValue(ctx, in.NoteID, in.PropertyID)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}

	merged := in
	if existing != nil {
		if existing.ValueType == "multi_select" && in.ValueType == "multi_select" {
			mergedJSON, err := MergeMultiSelectJSON(existing.ValueJSON, in.ValueJSON)
			if err == nil {
				merged = *existing
				merged.ValueType = "multi_select"
				merged.ValueJSON = mergedJSON
				merged.UpdatedHLC = maxHLC(existing.UpdatedHLC, in.UpdatedHLC)
				merged.DeletedAt = nil
			} else if model.CompareHLC(in.UpdatedHLC, existing.UpdatedHLC) >= 0 {
				merged = in
			} else {
				merged = *existing
			}
		} else {
			// Scalar cell-level HLC LWW.
			if model.CompareHLC(in.UpdatedHLC, existing.UpdatedHLC) >= 0 {
				merged = in
			} else {
				merged = *existing
			}
		}
	}

	seq, err := tx.NextServerSeq(ctx)
	if err != nil {
		return 0, model.SyncEvent{}, err
	}
	merged.ServerSeq = seq
	if err := tx.UpsertNotePropertyValue(ctx, merged); err != nil {
		return 0, model.SyncEvent{}, err
	}

	raw, _ := json.Marshal(merged)
	return seq, model.SyncEvent{
		ServerSeq:  seq,
		Kind:       "meta",
		EntityType: "property_val",
		EntityID:   merged.NoteID + ":" + merged.PropertyID,
		HLC:        maxHLC(merged.UpdatedHLC, op.HLC),
		DeviceID:   deviceID,
		Payload:    raw,
		CreatedAt:  nowMs,
	}, nil
}

// MergeMultiSelectJSON merges two multi_select Add-Wins LWW-Element-Set JSON objects.
// Each option_id maps to {"present": bool, "hlc": string}.
// Higher HLC wins; ties break in favor of present=true (Add-Wins).
func MergeMultiSelectJSON(existingRaw, incomingRaw string) (string, error) {
	a := make(map[string]model.MultiSelectEntry)
	b := make(map[string]model.MultiSelectEntry)
	if existingRaw != "" && existingRaw != "null" {
		if err := json.Unmarshal([]byte(existingRaw), &a); err != nil {
			return "", err
		}
	}
	if incomingRaw != "" && incomingRaw != "null" {
		if err := json.Unmarshal([]byte(incomingRaw), &b); err != nil {
			return "", err
		}
	}

	out := make(map[string]model.MultiSelectEntry, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, bv := range b {
		av, ok := out[k]
		if !ok {
			out[k] = bv
			continue
		}
		cmp := model.CompareHLC(bv.HLC, av.HLC)
		if cmp > 0 {
			out[k] = bv
		} else if cmp == 0 && bv.Present && !av.Present {
			out[k] = bv
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// --- Helper utilities ---

func mergePropertyConfigJSON(existingRaw, incomingRaw string, incomingNewer bool) string {
	var a, b map[string]any
	if errA := json.Unmarshal([]byte(existingRaw), &a); errA != nil {
		if incomingNewer {
			return incomingRaw
		}
		return existingRaw
	}
	if errB := json.Unmarshal([]byte(incomingRaw), &b); errB != nil {
		return existingRaw
	}
	base := a
	other := b
	if incomingNewer {
		base = b
		other = a
	}
	out := make(map[string]any, len(base))
	for k, v := range base {
		out[k] = v
	}

	// Per-option_id LWW merge for "options" map.
	aOpts, aOk := a["options"].(map[string]any)
	bOpts, bOk := b["options"].(map[string]any)
	if aOk || bOk {
		mergedOpts := make(map[string]any)
		for k, v := range aOpts {
			mergedOpts[k] = v
		}
		for k, bv := range bOpts {
			av, exists := mergedOpts[k]
			if !exists {
				mergedOpts[k] = bv
				continue
			}
			aHLC := extractOptionHLC(av)
			bHLC := extractOptionHLC(bv)
			if model.CompareHLC(bHLC, aHLC) > 0 || (bHLC == aHLC && incomingNewer) {
				mergedOpts[k] = bv
			}
		}
		out["options"] = mergedOpts
	} else if _, has := other["options"]; has {
		if _, baseHas := out["options"]; !baseHas {
			out["options"] = other["options"]
		}
	}

	raw, err := json.Marshal(out)
	if err != nil {
		if incomingNewer {
			return incomingRaw
		}
		return existingRaw
	}
	return string(raw)
}

func extractOptionHLC(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	u, _ := m["updated_hlc"].(string)
	d, _ := m["deleted_hlc"].(string)
	return maxHLC(u, d)
}

func mergeSimpleDelete(exAt *int64, exHLC *string, inAt *int64, inHLC *string, inUpdatedHLC string) (*int64, *string) {
	bestAt, bestHLC := pickMaxDelete(exAt, exHLC, inAt, inHLC)
	if bestHLC == nil {
		return nil, nil
	}
	// If incoming explicitly restores (inAt == nil) with updated_hlc > bestHLC:
	if inAt == nil && model.CompareHLC(inUpdatedHLC, *bestHLC) > 0 {
		return nil, bestHLC
	}
	return bestAt, bestHLC
}

func pickMaxDelete(aAt *int64, aHLC *string, bAt *int64, bHLC *string) (*int64, *string) {
	aStr := strPtrVal(aHLC)
	bStr := strPtrVal(bHLC)
	if aStr == "" && bStr == "" {
		if bAt != nil {
			return bAt, nil
		}
		return aAt, nil
	}
	if model.CompareHLC(bStr, aStr) >= 0 && bStr != "" {
		at := bAt
		if at == nil {
			at = aAt
		}
		h := bStr
		return at, &h
	}
	h := aStr
	return aAt, &h
}

func pickMaxPtrHLC(a, b *string) *string {
	as := strPtrVal(a)
	bs := strPtrVal(b)
	if as == "" && bs == "" {
		return nil
	}
	if model.CompareHLC(bs, as) >= 0 && bs != "" {
		r := bs
		return &r
	}
	r := as
	return &r
}

func maxHLC(vals ...string) string {
	best := ""
	for _, v := range vals {
		if model.CompareHLC(v, best) > 0 {
			best = v
		}
	}
	return best
}

func strPtrVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func cloneStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func normalizeNullableID(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return nil
	}
	return &s
}

func parseCompositeCursor(cursor string) (string, string) {
	if cursor == "" {
		return "", ""
	}
	if parts := strings.SplitN(cursor, "|", 2); len(parts) == 2 {
		return parts[0], parts[1]
	}
	if parts := strings.SplitN(cursor, ":", 2); len(parts) == 2 {
		return parts[0], parts[1]
	}
	return cursor, ""
}

// IsBadRequest reports whether err is a BadRequestError.
func IsBadRequest(err error) bool {
	var br *BadRequestError
	return errors.As(err, &br)
}

// AsCursorExpired extracts CursorExpiredError if present.
func AsCursorExpired(err error) (*CursorExpiredError, bool) {
	var ce *CursorExpiredError
	if errors.As(err, &ce) {
		return ce, true
	}
	return nil, false
}

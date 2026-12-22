package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lynrando/Mote/internal/model"
)

// SyncEntityType identifies a table/entity kind captured in sync_outbox and OpLog chunks.
type SyncEntityType string

// SyncOpType identifies an OpLog mutation kind (upsert or tombstone).
type SyncOpType string

// SyncMetaKey identifies a key persisted inside SQLite sync_meta.
type SyncMetaKey string

// Canonical entity types, op types, and sync_meta keys.
const (
	SyncEntityFolder         SyncEntityType = "folder"
	SyncEntityDatabase       SyncEntityType = "database"
	SyncEntityPropertyDef    SyncEntityType = "property_def"
	SyncEntityNote           SyncEntityType = "note"
	SyncEntityNotePropVal    SyncEntityType = "note_prop_val"
	SyncEntityView           SyncEntityType = "view"
	SyncEntityTemplate       SyncEntityType = "template"
	SyncEntityWhiteboard     SyncEntityType = "whiteboard"
	SyncEntityCommentThread  SyncEntityType = "comment_thread"
	SyncEntityCommentMessage SyncEntityType = "comment_message"
	SyncEntityBlob           SyncEntityType = "blob"
	SyncEntityNoteRevision   SyncEntityType = "note_revision"
	SyncEntityWorkspacePref  SyncEntityType = "workspace_pref"

	SyncOpUpsert    SyncOpType = "upsert"
	SyncOpTombstone SyncOpType = "tombstone"

	SyncMetaLastHLC                SyncMetaKey = "last_hlc"
	SyncMetaVaultID                SyncMetaKey = "vault_id"
	SyncMetaBaselineSeeded         SyncMetaKey = "baseline_seeded"
	SyncMetaForceSeedAll           SyncMetaKey = "force_seed_all"
	SyncMetaOutboxSeq              SyncMetaKey = "outbox_seq"
	SyncMetaLastSnapshotHLC        SyncMetaKey = "last_snapshot_hlc"
	SyncMetaLastSnapshotWatermarks SyncMetaKey = "last_snapshot_watermarks"
	SyncMetaLastSyncDir            SyncMetaKey = "last_sync_dir"
	SyncMetaLastSyncedAt           SyncMetaKey = "last_synced_at"
	SyncMetaDisconnectedAt         SyncMetaKey = "disconnected_at"
)

// SyncEntityKey returns the canonical map key "<entity_type>/<entity_id>".
func SyncEntityKey(entityType SyncEntityType, entityID string) string {
	return string(entityType) + "/" + entityID
}

// SyncOutboxEntry is a single local mutation queued atomically inside SQLite sync_outbox.
type SyncOutboxEntry struct {
	Seq         int64           `json:"seq"`
	HLC         string          `json:"hlc"`
	EntityType  SyncEntityType  `json:"entity_type"`
	EntityID    string          `json:"entity_id"`
	OpType      SyncOpType      `json:"op_type"`
	BaseHLC     string          `json:"base_hlc,omitempty"`
	PayloadJSON json.RawMessage `json:"payload_json,omitempty"`
}

// SyncOutboxEnqueueItem describes a single entity mutation to enqueue in EnqueueSyncOutboxBatch.
type SyncOutboxEnqueueItem struct {
	EntityType SyncEntityType
	EntityID   string
	OpType     SyncOpType
	Payload    any
}

// SyncEntityHead tracks the latest applied HLC for an entity.
type SyncEntityHead struct {
	EntityType SyncEntityType `json:"entity_type"`
	EntityID   string         `json:"entity_id"`
	HeadHLC    string         `json:"head_hlc"`
}

// SyncTombstone tracks a permanent deletion so older upserts/snapshots cannot resurrect deleted rows.
type SyncTombstone struct {
	EntityType SyncEntityType `json:"entity_type"`
	EntityID   string         `json:"entity_id"`
	DeletedHLC string         `json:"deleted_hlc"`
}

// SyncAppliedFile records a remote OpLog chunk already applied to this local SQLite database.
type SyncAppliedFile struct {
	DeviceID  string `json:"device_id"`
	FileName  string `json:"file_name"`
	SHA256    string `json:"sha256"`
	AppliedAt int64  `json:"applied_at"`
}

// NotePropValSyncID formats the composite entity_id for note_property_values.
func NotePropValSyncID(noteID, propID string) string {
	return noteID + ":" + propID
}

// SplitNotePropValSyncID splits a composite note_prop_val entity_id back into (noteID, propID).
func SplitNotePropValSyncID(entityID string) (string, string, bool) {
	noteID, propID, ok := strings.Cut(entityID, ":")
	if !ok || noteID == "" || propID == "" {
		return "", "", false
	}
	return noteID, propID, true
}

// --- Hybrid Logical Clock (HLC) ---
//
// Format: "<13-digit-ms>-<4-hex-logical>-<device_id>"
// Example: "1796050000123-0000-dev_0195a3bc9f12"
// Fixed-width fields guarantee exact lexicographical total ordering in Go and SQLite.

type hlcClock struct {
	mu       sync.Mutex
	deviceID string
	wallMs   int64
	logical  uint16
}

func newHLCClock(deviceID string) *hlcClock {
	id := strings.TrimSpace(deviceID)
	if id == "" {
		id = "dev_local"
	}
	return &hlcClock{deviceID: id}
}

func formatHLC(wallMs int64, logical uint16, deviceID string) string {
	if wallMs < 0 {
		wallMs = 0
	}
	return fmt.Sprintf("%013d-%04x-%s", wallMs, logical, deviceID)
}

// ParseHLC parses an HLC string into (wallMs, logical, deviceID, ok).
func ParseHLC(raw string) (int64, uint16, string, bool) {
	s := strings.TrimSpace(raw)
	p1 := strings.IndexByte(s, '-')
	if p1 <= 0 {
		return 0, 0, "", false
	}
	rest := s[p1+1:]
	p2 := strings.IndexByte(rest, '-')
	if p2 <= 0 {
		return 0, 0, "", false
	}
	wall, err := strconv.ParseInt(s[:p1], 10, 64)
	if err != nil || wall < 0 {
		return 0, 0, "", false
	}
	logVal, err := strconv.ParseUint(rest[:p2], 16, 16)
	if err != nil {
		return 0, 0, "", false
	}
	dev := rest[p2+1:]
	if dev == "" {
		return 0, 0, "", false
	}
	return wall, uint16(logVal), dev, true
}

// CompareHLC compares two HLC strings in canonical total order (-1, 0, +1).
func CompareHLC(a, b string) int {
	if a == b {
		return 0
	}
	aw, al, ad, aok := ParseHLC(a)
	bw, bl, bd, bok := ParseHLC(b)
	if !aok || !bok {
		return strings.Compare(a, b)
	}
	if aw != bw {
		if aw < bw {
			return -1
		}
		return 1
	}
	if al != bl {
		if al < bl {
			return -1
		}
		return 1
	}
	return strings.Compare(ad, bd)
}

func (c *hlcClock) setDevice(deviceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id := strings.TrimSpace(deviceID); id != "" {
		c.deviceID = id
	}
}

func (c *hlcClock) device() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deviceID
}

func (c *hlcClock) next(nowMs int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if nowMs > c.wallMs {
		c.wallMs = nowMs
		c.logical = 0
	} else {
		if c.logical == 0xffff {
			c.wallMs++
			c.logical = 0
		} else {
			c.logical++
		}
	}
	return formatHLC(c.wallMs, c.logical, c.deviceID)
}

func (c *hlcClock) observe(remoteHLC string, nowMs int64) {
	rw, rl, _, ok := ParseHLC(remoteHLC)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	maxW := c.wallMs
	if rw > maxW {
		maxW = rw
	}
	if nowMs > maxW {
		maxW = nowMs
	}
	switch {
	case maxW == c.wallMs && maxW == rw:
		if rl > c.logical {
			c.logical = rl
		}
		if c.logical == 0xffff {
			c.wallMs++
			c.logical = 0
		} else {
			c.logical++
		}
	case maxW == c.wallMs:
		if c.logical == 0xffff {
			c.wallMs++
			c.logical = 0
		} else {
			c.logical++
		}
	case maxW == rw:
		c.wallMs = rw
		if rl == 0xffff {
			c.wallMs++
			c.logical = 0
		} else {
			c.logical = rl + 1
		}
	default:
		c.wallMs = maxW
		c.logical = 0
	}
}

// --- SQLStore sync methods ---

// EnableSyncCapture enables atomic transactional outbox capture on every local write transaction.
// It seeds the local HLC clock from sync_meta('last_hlc') when present so monotonicity holds across restarts.
func (s *SQLStore) EnableSyncCapture(ctx context.Context, deviceID string) error {
	s.syncMu.Lock()
	if s.hlc == nil {
		s.hlc = newHLCClock(deviceID)
	} else {
		s.hlc.setDevice(deviceID)
	}
	s.syncCapture = true
	s.syncMu.Unlock()

	if lastHLC, err := s.GetSyncMeta(ctx, SyncMetaLastHLC); err == nil && lastHLC != "" {
		s.ObserveHLC(lastHLC, time.Now().UnixMilli())
	}
	return nil
}

// DisableSyncCapture stops recording new mutations into sync_outbox (used when local-only).
func (s *SQLStore) DisableSyncCapture() {
	s.syncMu.Lock()
	s.syncCapture = false
	s.syncMu.Unlock()
}

// SyncCaptureEnabled reports whether local mutations are currently being captured into sync_outbox.
func (s *SQLStore) SyncCaptureEnabled() bool {
	s.syncMu.RLock()
	defer s.syncMu.RUnlock()
	return s.syncCapture
}

// DeviceID returns the device ID currently configured on this SQLStore's HLC clock.
func (s *SQLStore) DeviceID() string {
	s.syncMu.RLock()
	hlc := s.hlc
	s.syncMu.RUnlock()
	if hlc == nil {
		return ""
	}
	return hlc.device()
}

// SetOnLocalSyncWrite registers an optional hook called asynchronously/after commit whenever
// a local write transaction appends one or more entries to sync_outbox.
func (s *SQLStore) SetOnLocalSyncWrite(fn func()) {
	s.syncMu.Lock()
	s.onLocalSyncWrite = fn
	s.syncMu.Unlock()
}

// AddOnLocalSyncWrite appends a listener called after commit whenever a local write
// transaction appends one or more entries to sync_outbox. Multiple listeners coexist
// without clobbering each other or the primary SetOnLocalSyncWrite hook.
func (s *SQLStore) AddOnLocalSyncWrite(fn func()) {
	if fn == nil {
		return
	}
	s.syncMu.Lock()
	s.onLocalSyncListeners = append(s.onLocalSyncListeners, fn)
	s.syncMu.Unlock()
}

// NextHLC generates the next strictly monotonic HLC timestamp for this device.
func (s *SQLStore) NextHLC(nowMs int64) string {
	s.syncMu.Lock()
	if s.hlc == nil {
		s.hlc = newHLCClock("dev_local")
	}
	hlc := s.hlc
	s.syncMu.Unlock()
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	return hlc.next(nowMs)
}

// ObserveHLC advances the local HLC clock to stay strictly ahead of remoteHLC.
func (s *SQLStore) ObserveHLC(remoteHLC string, nowMs int64) {
	s.syncMu.Lock()
	if s.hlc == nil {
		s.hlc = newHLCClock("dev_local")
	}
	hlc := s.hlc
	s.syncMu.Unlock()
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	hlc.observe(remoteHLC, nowMs)
}

// WithSyncReplayTx executes fn inside a write transaction with outbox capture suppressed
// so replaying remote OpLog operations never echoes back into sync_outbox.
func (s *SQLStore) WithSyncReplayTx(ctx context.Context, fn func(tx Tx) error) error {
	return s.withTxOpts(ctx, true, fn)
}

func (s *SQLStore) withTxOpts(ctx context.Context, suppressOutbox bool, fn func(tx Tx) error) error {
	rawTx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	s.syncMu.RLock()
	capture := !suppressOutbox && s.syncCapture
	hook := s.onLocalSyncWrite
	var listeners []func()
	if len(s.onLocalSyncListeners) > 0 {
		listeners = make([]func(), len(s.onLocalSyncListeners))
		copy(listeners, s.onLocalSyncListeners)
	}
	s.syncMu.RUnlock()

	tx := &sqlTx{
		tx:             rawTx,
		store:          s,
		captureOutbox:  capture,
		suppressOutbox: suppressOutbox,
	}
	if err := fn(tx); err != nil {
		_ = rawTx.Rollback()
		return err
	}
	if err := rawTx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	if tx.enqueuedCount > 0 || tx.forcedOutboxEnqueued {
		if hook != nil {
			hook()
		}
		for _, listener := range listeners {
			if listener != nil {
				listener()
			}
		}
	}
	return nil
}

func (t *sqlTx) capturing() bool {
	return t != nil && t.captureOutbox && !t.suppressOutbox && t.store != nil
}

func (t *sqlTx) recordOutbox(ctx context.Context, entityType SyncEntityType, entityID string, opType SyncOpType, payload any) error {
	_, err := t.recordOutboxCore(ctx, entityType, entityID, opType, payload, true)
	return err
}

func (t *sqlTx) recordOutboxCore(ctx context.Context, entityType SyncEntityType, entityID string, opType SyncOpType, payload any, updateLastHLC bool) (string, error) {
	if !t.capturing() {
		return "", nil
	}
	var payloadRaw []byte
	if opType == SyncOpUpsert && payload != nil {
		// Strip derived fields that replay always recomputes so outbox & .moteop payloads stay compact.
		switch entityType {
		case SyncEntityNote:
			switch n := payload.(type) {
			case model.Note:
				if len(bytes.TrimSpace(n.ContentJSON)) > 0 {
					n.PlainText = ""
					payload = n
				}
			case *model.Note:
				if n != nil && len(bytes.TrimSpace(n.ContentJSON)) > 0 {
					cp := *n
					cp.PlainText = ""
					payload = cp
				}
			}
		case SyncEntityNoteRevision:
			switch r := payload.(type) {
			case model.NoteRevision:
				if len(bytes.TrimSpace(r.ContentJSON)) > 0 {
					r.PlainText = ""
					payload = r
				}
			case *model.NoteRevision:
				if r != nil && len(bytes.TrimSpace(r.ContentJSON)) > 0 {
					cp := *r
					cp.PlainText = ""
					payload = cp
				}
			}
		case SyncEntityCommentThread:
			switch th := payload.(type) {
			case model.CommentThread:
				th.Messages = nil
				th.ShortID = ""
				th.Resolved = false
				payload = th
			case *model.CommentThread:
				if th != nil {
					cp := *th
					cp.Messages = nil
					cp.ShortID = ""
					cp.Resolved = false
					payload = cp
				}
			}
		case SyncEntityWhiteboard:
			switch wb := payload.(type) {
			case model.Whiteboard:
				payload = stripWhiteboardForOutbox(wb)
			case *model.Whiteboard:
				if wb != nil {
					payload = stripWhiteboardForOutbox(*wb)
				}
			}
		}
		var err error
		payloadRaw, err = json.Marshal(payload)
		if err != nil {
			return "", fmt.Errorf("marshal sync outbox payload %s/%s: %w", entityType, entityID, err)
		}
	} else {
		payloadRaw = []byte("{}")
	}

	baseHLC, err := getSyncEntityHead(ctx, t.tx, entityType, entityID)
	if err != nil {
		return "", err
	}
	hlc := t.store.NextHLC(time.Now().UnixMilli())

	if _, err := t.tx.ExecContext(ctx, `
		INSERT INTO sync_outbox (hlc, entity_type, entity_id, op_type, base_hlc, payload_json)
		VALUES (?, ?, ?, ?, ?, ?)
	`, hlc, string(entityType), entityID, string(opType), baseHLC, string(payloadRaw)); err != nil {
		return "", fmt.Errorf("insert sync_outbox: %w", err)
	}
	if err := setSyncEntityHead(ctx, t.tx, entityType, entityID, hlc); err != nil {
		return "", err
	}
	if opType == SyncOpTombstone {
		if err := setSyncTombstone(ctx, t.tx, entityType, entityID, hlc); err != nil {
			return "", err
		}
	}
	if updateLastHLC {
		if err := setSyncMeta(ctx, t.tx, SyncMetaLastHLC, hlc); err != nil {
			return "", err
		}
	}
	t.enqueuedCount++
	return hlc, nil
}

// --- Sync state read/write helpers ---

func getSyncEntityHead(ctx context.Context, q queryable, entityType SyncEntityType, entityID string) (string, error) {
	var hlc string
	err := q.QueryRowContext(ctx, `
		SELECT head_hlc FROM sync_entity_state WHERE entity_type = ? AND entity_id = ?
	`, string(entityType), entityID).Scan(&hlc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return hlc, nil
}

func setSyncEntityHead(ctx context.Context, q queryable, entityType SyncEntityType, entityID, hlc string) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO sync_entity_state (entity_type, entity_id, head_hlc)
		VALUES (?, ?, ?)
		ON CONFLICT (entity_type, entity_id) DO UPDATE SET head_hlc = excluded.head_hlc
	`, string(entityType), entityID, hlc)
	return err
}

func setSyncTombstone(ctx context.Context, q queryable, entityType SyncEntityType, entityID, deletedHLC string) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO sync_tombstones (entity_type, entity_id, deleted_hlc)
		VALUES (?, ?, ?)
		ON CONFLICT (entity_type, entity_id) DO UPDATE SET
			deleted_hlc = CASE WHEN excluded.deleted_hlc > sync_tombstones.deleted_hlc THEN excluded.deleted_hlc ELSE sync_tombstones.deleted_hlc END
	`, string(entityType), entityID, deletedHLC)
	return err
}

func getSyncTombstone(ctx context.Context, q queryable, entityType SyncEntityType, entityID string) (string, error) {
	var hlc string
	err := q.QueryRowContext(ctx, `
		SELECT deleted_hlc FROM sync_tombstones WHERE entity_type = ? AND entity_id = ?
	`, string(entityType), entityID).Scan(&hlc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return hlc, nil
}

func setSyncMeta(ctx context.Context, q queryable, key SyncMetaKey, value string) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO sync_meta (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value
	`, string(key), value)
	return err
}

func getSyncMeta(ctx context.Context, q queryable, key SyncMetaKey) (string, error) {
	var val string
	err := q.QueryRowContext(ctx, `SELECT value FROM sync_meta WHERE key = ?`, string(key)).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return val, nil
}

// GetSyncMeta reads a sync_meta key from SQLite.
func (s *SQLStore) GetSyncMeta(ctx context.Context, key SyncMetaKey) (string, error) {
	return getSyncMeta(ctx, s.reader, key)
}

// SetSyncMeta writes a sync_meta key inside SQLite.
func (s *SQLStore) SetSyncMeta(ctx context.Context, key SyncMetaKey, value string) error {
	return s.WithSyncReplayTx(ctx, func(tx Tx) error {
		stx := tx.(*sqlTx)
		return setSyncMeta(ctx, stx.tx, key, value)
	})
}

// SetSyncMetaBatch writes multiple sync_meta key/value pairs inside a single write transaction.
// It returns immediately without opening a transaction when kv is empty.
func (s *SQLStore) SetSyncMetaBatch(ctx context.Context, kv map[SyncMetaKey]string) error {
	if len(kv) == 0 {
		return nil
	}
	return s.WithSyncReplayTx(ctx, func(tx Tx) error {
		stx := tx.(*sqlTx)
		for k, v := range kv {
			if err := setSyncMeta(ctx, stx.tx, k, v); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListSyncOutbox returns up to limit queued local outbox entries in strict seq order.
func (s *SQLStore) ListSyncOutbox(ctx context.Context, limit int) ([]SyncOutboxEntry, error) {
	if limit <= 0 {
		limit = 2000
	}
	rows, err := s.reader.QueryContext(ctx, `
		SELECT seq, hlc, entity_type, entity_id, op_type, base_hlc, payload_json
		FROM sync_outbox
		ORDER BY seq ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SyncOutboxEntry
	for rows.Next() {
		var (
			e          SyncOutboxEntry
			payloadStr string
		)
		if err := rows.Scan(&e.Seq, &e.HLC, &e.EntityType, &e.EntityID, &e.OpType, &e.BaseHLC, &payloadStr); err != nil {
			return nil, err
		}
		e.PayloadJSON = json.RawMessage(payloadStr)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListSyncOutboxKeys returns canonical entity keys ("<entity_type>/<entity_id>") currently queued
// in sync_outbox without reading payload_json blobs. When limit > 0, at most limit rows ordered by
// seq ASC are scanned; when limit <= 0, all distinct entity keys are returned via idx_sync_outbox_entity.
func (s *SQLStore) ListSyncOutboxKeys(ctx context.Context, limit int) (map[string]struct{}, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if limit > 0 {
		rows, err = s.reader.QueryContext(ctx, `
			SELECT entity_type, entity_id
			FROM sync_outbox
			ORDER BY seq ASC
			LIMIT ?
		`, limit)
	} else {
		rows, err = s.reader.QueryContext(ctx, `
			SELECT DISTINCT entity_type, entity_id
			FROM sync_outbox
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	keys := make(map[string]struct{})
	for rows.Next() {
		var (
			entType SyncEntityType
			entID   string
		)
		if err := rows.Scan(&entType, &entID); err != nil {
			return nil, err
		}
		keys[SyncEntityKey(entType, entID)] = struct{}{}
	}
	return keys, rows.Err()
}

// CountSyncOutbox returns the number of pending unflushed local mutations in sync_outbox.
func (s *SQLStore) CountSyncOutbox(ctx context.Context) (int, error) {
	var n int
	if err := s.reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM sync_outbox`).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// DeleteSyncOutboxUpTo deletes flushed outbox rows with seq <= maxSeq.
func (s *SQLStore) DeleteSyncOutboxUpTo(ctx context.Context, maxSeq int64) error {
	return s.WithSyncReplayTx(ctx, func(tx Tx) error {
		stx := tx.(*sqlTx)
		_, err := stx.tx.ExecContext(ctx, `DELETE FROM sync_outbox WHERE seq <= ?`, maxSeq)
		return err
	})
}

// EnqueueSyncOutboxEntry explicitly inserts an outbox entry (used for initial baseline seeding
// when attaching an existing local vault to a brand-new Sync Folder).
func (s *SQLStore) EnqueueSyncOutboxEntry(ctx context.Context, entityType SyncEntityType, entityID string, opType SyncOpType, payload any) error {
	return s.withTxOpts(ctx, false, func(tx Tx) error {
		stx := tx.(*sqlTx)
		stx.captureOutbox = true
		return stx.recordOutbox(ctx, entityType, entityID, opType, payload)
	})
}

// EnqueueSyncOutboxEntryInTx explicitly inserts an outbox entry inside an existing write transaction,
// including a WithSyncReplayTx where implicit outbox capture is suppressed. Capture flags are restored
// before returning, and onLocalSyncWrite fires post-commit when at least one entry is enqueued.
func (s *SQLStore) EnqueueSyncOutboxEntryInTx(ctx context.Context, tx Tx, entityType SyncEntityType, entityID string, opType SyncOpType, payload any) error {
	stx, ok := tx.(*sqlTx)
	if !ok || stx == nil || stx.tx == nil {
		return fmt.Errorf("enqueue sync outbox in tx: unsupported tx type %T", tx)
	}
	prevCapture := stx.captureOutbox
	prevSuppress := stx.suppressOutbox
	stx.captureOutbox = true
	stx.suppressOutbox = false
	defer func() {
		stx.captureOutbox = prevCapture
		stx.suppressOutbox = prevSuppress
	}()
	if err := stx.recordOutbox(ctx, entityType, entityID, opType, payload); err != nil {
		return err
	}
	stx.forcedOutboxEnqueued = true
	return nil
}

// EnqueueSyncOutboxBatch inserts all items into sync_outbox inside a single write transaction,
// preserving strict item ordering, updating sync_meta('last_hlc') once at the end, and returning
// immediately when items is empty.
func (s *SQLStore) EnqueueSyncOutboxBatch(ctx context.Context, items []SyncOutboxEnqueueItem) error {
	if len(items) == 0 {
		return nil
	}
	return s.withTxOpts(ctx, false, func(tx Tx) error {
		stx := tx.(*sqlTx)
		stx.captureOutbox = true
		var lastHLC string
		for _, item := range items {
			hlc, err := stx.recordOutboxCore(ctx, item.EntityType, item.EntityID, item.OpType, item.Payload, false)
			if err != nil {
				return err
			}
			if hlc != "" {
				lastHLC = hlc
			}
		}
		if lastHLC != "" {
			if err := setSyncMeta(ctx, stx.tx, SyncMetaLastHLC, lastHLC); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListAllSyncEntityHeads returns every tracked (entity_type, entity_id) -> head_hlc.
func (s *SQLStore) ListAllSyncEntityHeads(ctx context.Context) ([]SyncEntityHead, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT entity_type, entity_id, head_hlc
		FROM sync_entity_state
		ORDER BY entity_type ASC, entity_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SyncEntityHead
	for rows.Next() {
		var h SyncEntityHead
		if err := rows.Scan(&h.EntityType, &h.EntityID, &h.HeadHLC); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ListAllSyncTombstones returns all recorded hard-delete tombstones.
func (s *SQLStore) ListAllSyncTombstones(ctx context.Context) ([]SyncTombstone, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT entity_type, entity_id, deleted_hlc
		FROM sync_tombstones
		ORDER BY entity_type ASC, entity_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SyncTombstone
	for rows.Next() {
		var t SyncTombstone
		if err := rows.Scan(&t.EntityType, &t.EntityID, &t.DeletedHLC); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListSyncAppliedFiles returns all applied remote chunk files keyed by device_id + file_name.
func (s *SQLStore) ListSyncAppliedFiles(ctx context.Context) (map[string]SyncAppliedFile, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT device_id, file_name, sha256, applied_at
		FROM sync_applied_files
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]SyncAppliedFile)
	for rows.Next() {
		var f SyncAppliedFile
		if err := rows.Scan(&f.DeviceID, &f.FileName, &f.SHA256, &f.AppliedAt); err != nil {
			return nil, err
		}
		out[f.DeviceID+"/"+f.FileName] = f
	}
	return out, rows.Err()
}

// MarkSyncAppliedFilesBatch marks multiple remote chunk files as applied inside a single write
// transaction. It returns immediately without opening a transaction when files is empty.
func (s *SQLStore) MarkSyncAppliedFilesBatch(ctx context.Context, files []SyncAppliedFile) error {
	if len(files) == 0 {
		return nil
	}
	return s.WithSyncReplayTx(ctx, func(tx Tx) error {
		stx := tx.(*sqlTx)
		for _, f := range files {
			if err := stx.MarkSyncFileApplied(ctx, f.DeviceID, f.FileName, f.SHA256, f.AppliedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// TxSyncOps provides sync-bookkeeping helpers callable inside WithSyncReplayTx.
type TxSyncOps interface {
	GetSyncEntityHead(ctx context.Context, entityType SyncEntityType, entityID string) (string, error)
	SetSyncEntityHead(ctx context.Context, entityType SyncEntityType, entityID, hlc string) error
	GetSyncTombstone(ctx context.Context, entityType SyncEntityType, entityID string) (string, error)
	SetSyncTombstone(ctx context.Context, entityType SyncEntityType, entityID, deletedHLC string) error
	SetSyncMeta(ctx context.Context, key SyncMetaKey, value string) error
	MarkSyncFileApplied(ctx context.Context, deviceID, fileName, sha256 string, appliedAt int64) error
}

func (t *sqlTx) GetSyncEntityHead(ctx context.Context, entityType SyncEntityType, entityID string) (string, error) {
	return getSyncEntityHead(ctx, t.tx, entityType, entityID)
}

func (t *sqlTx) SetSyncEntityHead(ctx context.Context, entityType SyncEntityType, entityID, hlc string) error {
	return setSyncEntityHead(ctx, t.tx, entityType, entityID, hlc)
}

func (t *sqlTx) GetSyncTombstone(ctx context.Context, entityType SyncEntityType, entityID string) (string, error) {
	return getSyncTombstone(ctx, t.tx, entityType, entityID)
}

func (t *sqlTx) SetSyncTombstone(ctx context.Context, entityType SyncEntityType, entityID, deletedHLC string) error {
	return setSyncTombstone(ctx, t.tx, entityType, entityID, deletedHLC)
}

func (t *sqlTx) SetSyncMeta(ctx context.Context, key SyncMetaKey, value string) error {
	return setSyncMeta(ctx, t.tx, key, value)
}

func (t *sqlTx) MarkSyncFileApplied(ctx context.Context, deviceID, fileName, sha256 string, appliedAt int64) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO sync_applied_files (device_id, file_name, sha256, applied_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (device_id, file_name) DO UPDATE SET
			sha256     = excluded.sha256,
			applied_at = excluded.applied_at
	`, deviceID, fileName, sha256, appliedAt)
	return err
}

// ResetSyncBookkeeping clears applied remote chunk cursors and vault-scoped watermarks
// when binding to a different Sync Folder, while preserving sync_entity_state, sync_tombstones,
// and unflushed sync_outbox entries so local edits are never silently overwritten and deletes
// never resurrect.
func (s *SQLStore) ResetSyncBookkeeping(ctx context.Context) error {
	return s.WithSyncReplayTx(ctx, func(tx Tx) error {
		stx := tx.(*sqlTx)
		stmts := []string{
			`DELETE FROM sync_applied_files`,
			`DELETE FROM sync_meta WHERE key IN ('vault_id', 'baseline_seeded', 'outbox_seq', 'last_snapshot_hlc', 'last_snapshot_watermarks')`,
		}
		for _, q := range stmts {
			if _, err := stx.tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
}

// WipeNonBuiltinDataForSyncReplace deletes all non-builtin workspace rows and clears
// sync_outbox / sync_entity_state / sync_tombstones / sync_applied_files inside a single
// WithSyncReplayTx so zero tombstones are emitted and built-in system spaces remain intact.
func (s *SQLStore) WipeNonBuiltinDataForSyncReplace(ctx context.Context, builtinPrefix string) error {
	likePattern := builtinPrefix + "%"
	skillPrefDotPattern := "skill.meta." + builtinPrefix + "%"
	skillPrefLegacyPattern := "skill_meta." + builtinPrefix + "%"
	return s.WithSyncReplayTx(ctx, func(tx Tx) error {
		stx := tx.(*sqlTx)
		type stmt struct {
			q    string
			args []any
		}
		stmts := []stmt{
			{`DELETE FROM comment_messages WHERE id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM comment_threads WHERE id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM note_revisions WHERE note_id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM note_links WHERE source_note_id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM note_property_values WHERE note_id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM notes WHERE id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM views WHERE id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM property_definitions WHERE id NOT LIKE ?`, []any{likePattern}},
			{`UPDATE property_definitions SET config_json = '{"options":{}}' WHERE id = ?`, []any{model.SysPropTagsID}},
			{`DELETE FROM templates WHERE id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM whiteboards WHERE id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM databases WHERE id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM folders WHERE id NOT LIKE ?`, []any{likePattern}},
			{`DELETE FROM blobs`, nil},
			{`DELETE FROM workspace_prefs WHERE key NOT LIKE ? AND key NOT LIKE ? AND key NOT IN ('inbox.policy', 'inbox_policy')`, []any{skillPrefDotPattern, skillPrefLegacyPattern}},
			{`DELETE FROM sync_outbox`, nil},
			{`DELETE FROM sync_entity_state`, nil},
			{`DELETE FROM sync_tombstones`, nil},
			{`DELETE FROM sync_applied_files`, nil},
			{`DELETE FROM sync_meta WHERE key IN ('vault_id', 'baseline_seeded', 'force_seed_all', 'outbox_seq', 'last_snapshot_hlc', 'last_snapshot_watermarks', 'last_synced_at', 'disconnected_at')`, nil},
		}
		for _, st := range stmts {
			if _, err := stx.tx.ExecContext(ctx, st.q, st.args...); err != nil {
				return fmt.Errorf("wipe local data (%s): %w", st.q, err)
			}
		}
		return nil
	})
}

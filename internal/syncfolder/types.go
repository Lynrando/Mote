package syncfolder

import (
	"encoding/json"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	// ManifestSchemaVersion is the on-disk immutable OpLog sync format version.
	ManifestSchemaVersion = 1

	defaultDebounceDelay     = 1500 * time.Millisecond
	defaultPollInterval      = 8 * time.Second
	defaultSnapshotThreshold = 200
)

// SyncState describes the live operational state of the Sync Folder manager.
type SyncState string

const (
	StateDisabled SyncState = "disabled"
	StateIdle     SyncState = "idle"
	StateSyncing  SyncState = "syncing"
	StateError    SyncState = "error"
)

// Manifest lives at <sync_dir>/manifest.json and identifies the synced vault.
type Manifest struct {
	SchemaVersion int    `json:"schema_version"`
	VaultID       string `json:"vault_id"`
	CreatedAt     int64  `json:"created_at"`
	CreatedBy     string `json:"created_by,omitempty"`
}

// OpRecord is a single immutable operation inside a gzipped JSONL chunk file.
type OpRecord struct {
	HLC        string            `json:"hlc"`
	DeviceID   string            `json:"device_id"`
	EntityType db.SyncEntityType `json:"entity_type"`
	EntityID   string            `json:"entity_id"`
	OpType     db.SyncOpType     `json:"op_type"`
	BaseHLC    string            `json:"base_hlc,omitempty"`
	Payload    json.RawMessage   `json:"payload,omitempty"`
}

// SnapshotDoc is a full compacted state snapshot stored at <sync_dir>/snapshots/snap_<hlc>_<sha8>.json.gz.
type SnapshotDoc struct {
	SchemaVersion   int                         `json:"schema_version"`
	VaultID         string                      `json:"vault_id"`
	SnapshotHLC     string                      `json:"snapshot_hlc"`
	CreatedBy       string                      `json:"created_by"`
	CreatedAt       int64                       `json:"created_at"`
	Folders         []model.Folder              `json:"folders,omitempty"`
	Databases       []model.Database            `json:"databases,omitempty"`
	PropertyDefs    []model.PropertyDefinition  `json:"property_defs,omitempty"`
	Views           []model.View                `json:"views,omitempty"`
	Notes           []model.Note                `json:"notes,omitempty"`
	NotePropValues  []model.NotePropertyValue   `json:"note_prop_values,omitempty"`
	Blobs           []model.Blob                `json:"blobs,omitempty"`
	Templates       []model.Template            `json:"templates,omitempty"`
	Whiteboards     []model.Whiteboard          `json:"whiteboards,omitempty"`
	CommentThreads  []model.CommentThread       `json:"comment_threads,omitempty"`
	CommentMessages []model.CommentMessage      `json:"comment_messages,omitempty"`
	EntityHeads     []db.SyncEntityHead         `json:"entity_heads,omitempty"`
	Tombstones      []db.SyncTombstone          `json:"tombstones,omitempty"`
}

// SyncStatus is a thread-safe snapshot of current Sync Folder state for Desktop UI, HTTP API, and CLI.
type SyncStatus struct {
	Enabled         bool      `json:"enabled"`
	SyncDir         string    `json:"sync_dir,omitempty"`
	LocalDataDir    string    `json:"local_data_dir,omitempty"`
	DeviceID        string    `json:"device_id,omitempty"`
	VaultID         string    `json:"vault_id,omitempty"`
	State           SyncState `json:"state"`
	LastSyncedAt    int64     `json:"last_synced_at,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
	PendingOps      int       `json:"pending_ops"`
	LastPushedOps   int       `json:"last_pushed_ops"`
	LastPulledOps   int       `json:"last_pulled_ops"`
	LastConflicts   int       `json:"last_conflicts"`
}

// SyncReport summarizes a single Push + Pull + Blob synchronization pass.
type SyncReport struct {
	VaultID          string `json:"vault_id,omitempty"`
	DeviceID         string `json:"device_id,omitempty"`
	SyncDir          string `json:"sync_dir,omitempty"`
	BaselineSeeded   int    `json:"baseline_seeded"`
	PushedOps        int    `json:"pushed_ops"`
	PushedChunks     int    `json:"pushed_chunks"`
	PulledSnapshots  int    `json:"pulled_snapshots"`
	PulledChunks     int    `json:"pulled_chunks"`
	PulledOps        int      `json:"pulled_ops"`
	ConflictsSaved   int      `json:"conflicts_saved"`
	ConflictNoteIDs  []string `json:"conflict_note_ids,omitempty"`
	BlobsPushed      int      `json:"blobs_pushed"`
	BlobsPulled      int    `json:"blobs_pulled"`
	SnapshotWritten  bool   `json:"snapshot_written"`
	SkippedMalformed int    `json:"skipped_malformed"`
}

// Options configures a Sync Folder Manager.
type Options struct {
	Store             *db.SQLStore
	DataDir           string
	SyncDir           string
	DeviceID          string
	DebounceDelay     time.Duration
	PollInterval      time.Duration
	SnapshotThreshold int
	// OnRemoteApplied is called whenever remote ops or blobs changed local SQLite/assets
	// (e.g. to broadcast SSE events and refresh Desktop AppState).
	OnRemoteApplied func(report SyncReport)
	// OnStatusChange is called whenever Manager's SyncStatus transitions.
	OnStatusChange func(status SyncStatus)
}

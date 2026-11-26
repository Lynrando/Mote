package db

import (
	"context"
	"errors"

	"github.com/Lynrando/Mote/internal/model"
)

// Dialect identifies the SQL backend dialect.
type Dialect string

const (
	DialectSQLite   Dialect = "sqlite"
	DialectPostgres Dialect = "postgres"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("record not found")

// Store defines the persistence boundary shared identically by SQLite and PostgreSQL.
// Business merge logic lives strictly in internal/service/*, never inside Store.
type Store interface {
	Dialect() Dialect
	Close() error
	Ping(ctx context.Context) error

	WithTx(ctx context.Context, fn func(tx Tx) error) error

	// Metadata & devices
	EnsureInstanceMeta(ctx context.Context, nowMs int64) (model.InstanceMeta, error)
	GetInstanceMeta(ctx context.Context) (model.InstanceMeta, error)
	GetLatestSeq(ctx context.Context) (int64, error)
	UpsertDevice(ctx context.Context, dev model.Device) error
	TouchDevicePull(ctx context.Context, deviceID string, seq, nowMs int64) error

	// Bootstrap paginated reads (return up to limit rows)
	ListDatabasesPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.Database, error)
	ListFoldersPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.Folder, error)
	ListPropertyDefsPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.PropertyDefinition, error)
	ListViewsPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.View, error)
	ListNotesPage(ctx context.Context, afterID string, tombstoneCutoffMs int64, limit int) ([]model.Note, error)
	ListNotePropertyValuesPage(ctx context.Context, afterNoteID, afterPropID string, tombstoneCutoffMs int64, limit int) ([]model.NotePropertyValue, error)

	// Incremental pull
	ListSyncEventsSince(ctx context.Context, since int64, limit int) ([]model.SyncEvent, error)

	// CRDT reads
	GetLatestSnapshot(ctx context.Context, noteID string) (*model.NoteSnapshot, error)
	ListCRDTUpdatesAfter(ctx context.Context, noteID string, afterSeq int64) ([]model.NoteCRDTUpdate, error)

	// Blob reads & storage migration helpers
	GetBlob(ctx context.Context, sha256 string) (*model.Blob, error)
	GetBlobsByHashes(ctx context.Context, hashes []string) ([]model.Blob, error)
	ClearBlobsGCEligible(ctx context.Context, hashes []string) error
	ListBlobsByStorage(ctx context.Context, storageID, afterSHA string, limit int) ([]model.Blob, error)
	UpdateBlobStorageID(ctx context.Context, sha256, newStorageID string) error
}

// Tx represents a single write transaction (BEGIN IMMEDIATE on SQLite, standard Tx + row lock on PG).
type Tx interface {
	// Cursor & idempotency
	NextServerSeq(ctx context.Context) (int64, error)
	GetAppliedOp(ctx context.Context, opID string) (serverSeq int64, found bool, err error)
	RecordAppliedOp(ctx context.Context, opID string, serverSeq, createdAt int64) error
	AppendSyncEvent(ctx context.Context, ev model.SyncEvent) error

	// Structured entities
	GetDatabase(ctx context.Context, id string) (*model.Database, error)
	UpsertDatabase(ctx context.Context, d model.Database) error

	GetFolder(ctx context.Context, id string) (*model.Folder, error)
	UpsertFolder(ctx context.Context, f model.Folder) error
	ListAllFolders(ctx context.Context) ([]model.Folder, error)
	ListExpiredFolders(ctx context.Context, cutoffMs int64) ([]model.Folder, error)
	ListActiveFoldersByParent(ctx context.Context, parentID string) ([]model.Folder, error)
	DeleteFolderRow(ctx context.Context, id string) error

	GetPropertyDef(ctx context.Context, id string) (*model.PropertyDefinition, error)
	UpsertPropertyDef(ctx context.Context, p model.PropertyDefinition) error

	GetView(ctx context.Context, id string) (*model.View, error)
	UpsertView(ctx context.Context, v model.View) error

	GetNote(ctx context.Context, id string) (*model.Note, error)
	UpsertNote(ctx context.Context, n model.Note) error
	ListActiveNotesByFolder(ctx context.Context, folderID string) ([]model.Note, error)

	GetNotePropertyValue(ctx context.Context, noteID, propID string) (*model.NotePropertyValue, error)
	UpsertNotePropertyValue(ctx context.Context, v model.NotePropertyValue) error

	// CRDT
	GetCRDTUpdateByOpID(ctx context.Context, opID string) (*model.NoteCRDTUpdate, error)
	InsertCRDTUpdate(ctx context.Context, u model.NoteCRDTUpdate) error
	GetLatestSnapshot(ctx context.Context, noteID string) (*model.NoteSnapshot, error)
	GetMaxCRDTSeq(ctx context.Context, noteID string) (int64, error)
	CountCRDTUpdatesSince(ctx context.Context, noteID string, afterSeq int64) (count int64, totalBytes int64, err error)
	InsertNoteSnapshot(ctx context.Context, snap model.NoteSnapshot) error
	KeepRecentSnapshots(ctx context.Context, noteID string, keep int) error
	ListPrunableSnapshots(ctx context.Context, olderThanMs int64) ([]model.NoteSnapshot, error)
	DeleteCRDTUpdatesUpTo(ctx context.Context, noteID string, coversSeq int64) (int64, error)

	// Blobs & BlobRefs
	GetBlob(ctx context.Context, sha256 string) (*model.Blob, error)
	UpsertBlob(ctx context.Context, b model.Blob) error
	MarkBlobDeleting(ctx context.Context, sha256 string) error
	DeleteBlobRow(ctx context.Context, sha256 string) error
	SyncNoteBlobRefs(ctx context.Context, noteID string, activeHashes []string, nowMs, graceMs int64) error
	RestoreNoteBlobRefs(ctx context.Context, noteID string, nowMs int64) error
	ListExpiredPendingBlobs(ctx context.Context, cutoffMs int64) ([]model.Blob, error)
	ListGCEligibleReadyBlobs(ctx context.Context, nowMs, createdCutoffMs int64) ([]model.Blob, error)
	ListDeletingBlobs(ctx context.Context) ([]model.Blob, error)

	// Log pruning
	PruneOldSyncEvents(ctx context.Context, cutoffMs int64) (newMinSeq int64, deleted int64, err error)
	PruneOldAppliedOps(ctx context.Context, cutoffMs int64) (int64, error)
}

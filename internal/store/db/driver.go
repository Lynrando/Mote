package db

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Lynrando/Mote/internal/model"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("record not found")

// PreviewNoteMeta holds lightweight preview metadata without content_json for cache checks.
type PreviewNoteMeta struct {
	ID            string
	UpdatedAt     int64
	CoverBlobHash string
}

// NotePreviewMetaLister is an optional Store capability that batch-fetches active note
// preview metadata (excluding content_json) so warm preview caches avoid reading note bodies.
type NotePreviewMetaLister interface {
	ListNotePreviewMeta(ctx context.Context, ids []string) (map[string]PreviewNoteMeta, error)
}

// PreviewNoteRow holds the minimal columns needed to extract note card preview blocks.
type PreviewNoteRow struct {
	ID            string
	UpdatedAt     int64
	CoverBlobHash string
	ContentJSON   json.RawMessage
}

// NotePreviewRowLister is an optional Store capability that batch-fetches active note rows
// for preview extraction in a single query.
type NotePreviewRowLister interface {
	ListNotePreviewRows(ctx context.Context, ids []string) (map[string]PreviewNoteRow, error)
}

// Store defines the persistence boundary for the local Mote SQLite database.
type Store interface {
	Close() error
	Ping(ctx context.Context) error
	WithTx(ctx context.Context, fn func(tx Tx) error) error

	// Ensure built-in global Tags property and initial default templates exist.
	EnsureBuiltinTagsProperty(ctx context.Context, nowMs int64) error
	EnsureBuiltinTemplates(ctx context.Context, nowMs int64) error

	// Folders
	ListFolders(ctx context.Context) ([]model.Folder, error)
	GetFolder(ctx context.Context, id string) (*model.Folder, error)

	// Databases
	ListDatabases(ctx context.Context) ([]model.Database, error)
	GetDatabase(ctx context.Context, id string) (*model.Database, error)

	// Property Definitions
	ListPropertyDefs(ctx context.Context) ([]model.PropertyDefinition, error)
	GetPropertyDef(ctx context.Context, id string) (*model.PropertyDefinition, error)

	// Views
	ListViews(ctx context.Context) ([]model.View, error)
	GetView(ctx context.Context, id string) (*model.View, error)

	// Notes
	ListNotes(ctx context.Context) ([]model.Note, error)
	GetNote(ctx context.Context, id string) (*model.Note, error)

	// Note Property Values
	ListNotePropertyValues(ctx context.Context) ([]model.NotePropertyValue, error)
	ListNotePropertyValuesByNote(ctx context.Context, noteID string) ([]model.NotePropertyValue, error)

	// Blobs
	GetBlob(ctx context.Context, sha256 string) (*model.Blob, error)
	ListBlobs(ctx context.Context) ([]model.Blob, error)

	// Templates
	ListTemplates(ctx context.Context) ([]model.Template, error)
	GetTemplate(ctx context.Context, id string) (*model.Template, error)

	// Note Links (Bidirectional Links / Backlinks)
	ReplaceNoteLinks(ctx context.Context, sourceNoteID string, links []model.NoteLink) error
	ListBacklinks(ctx context.Context, targetNoteID string) ([]model.NoteLink, error)
	ListOutlinks(ctx context.Context, sourceNoteID string) ([]model.NoteLink, error)
	GetBacklinkCounts(ctx context.Context) (map[string]int, error)

	// Note Revisions (Local Version History)
	ListNoteRevisions(ctx context.Context, noteID string, limit int) ([]model.NoteRevision, error)
	GetNoteRevision(ctx context.Context, noteID, revID string) (*model.NoteRevision, error)
	GetLatestNoteRevision(ctx context.Context, noteID string) (*model.NoteRevision, error)

	// Whiteboards
	ListWhiteboards(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.Whiteboard, error)
	ListWhiteboardSummaries(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.WhiteboardSummary, error)
	GetWhiteboard(ctx context.Context, id string) (*model.Whiteboard, error)

	// Comments
	ListCommentThreadsByNote(ctx context.Context, noteID string, includeDeleted bool) ([]model.CommentThread, error)
	ListCommentThreads(ctx context.Context, includeDeleted bool) ([]model.CommentThread, error)
	GetCommentThread(ctx context.Context, id string) (*model.CommentThread, error)
	ListCommentMessages(ctx context.Context, includeDeleted bool) ([]model.CommentMessage, error)
	GetCommentMessage(ctx context.Context, id string) (*model.CommentMessage, error)
	ListAllOpenCommentCounts(ctx context.Context) (map[string]int, error)
}

// Tx represents a single immediate write transaction on SQLite.
type Tx interface {
	// Folders
	ListFolders(ctx context.Context) ([]model.Folder, error)
	GetFolder(ctx context.Context, id string) (*model.Folder, error)
	UpsertFolder(ctx context.Context, f model.Folder) error
	DeleteFolderRow(ctx context.Context, id string) error
	ReparentActiveChildFolders(ctx context.Context, oldParentID string, newParentID *string, nowMs int64) error
	ReparentActiveNotesInFolder(ctx context.Context, oldFolderID string, newFolderID *string, nowMs int64) error

	// Databases
	ListDatabases(ctx context.Context) ([]model.Database, error)
	GetDatabase(ctx context.Context, id string) (*model.Database, error)
	UpsertDatabase(ctx context.Context, d model.Database) error
	DeleteDatabaseRow(ctx context.Context, id string) error
	ReparentActiveDatabasesInFolder(ctx context.Context, oldFolderID string, newFolderID *string, nowMs int64) error

	// Property Definitions
	ListPropertyDefs(ctx context.Context) ([]model.PropertyDefinition, error)
	GetPropertyDef(ctx context.Context, id string) (*model.PropertyDefinition, error)
	UpsertPropertyDef(ctx context.Context, p model.PropertyDefinition) error
	DeletePropertyDefRow(ctx context.Context, id string) error
	DeleteNotePropertyValuesByProp(ctx context.Context, propID string) error

	// Views
	ListViews(ctx context.Context) ([]model.View, error)
	GetView(ctx context.Context, id string) (*model.View, error)
	UpsertView(ctx context.Context, v model.View) error
	DeleteViewRow(ctx context.Context, id string) error

	// Notes
	GetNote(ctx context.Context, id string) (*model.Note, error)
	UpsertNote(ctx context.Context, n model.Note) error
	DeleteNoteRow(ctx context.Context, id string) error
	DeleteNotePropertyValuesByNote(ctx context.Context, noteID string) error

	// Note Property Values
	GetNotePropertyValue(ctx context.Context, noteID, propID string) (*model.NotePropertyValue, error)
	UpsertNotePropertyValue(ctx context.Context, v model.NotePropertyValue) error
	DeleteNotePropertyValueRow(ctx context.Context, noteID, propID string) error

	// Blobs
	GetBlob(ctx context.Context, sha256 string) (*model.Blob, error)
	UpsertBlob(ctx context.Context, b model.Blob) error

	// Templates
	ListTemplates(ctx context.Context) ([]model.Template, error)
	GetTemplate(ctx context.Context, id string) (*model.Template, error)
	UpsertTemplate(ctx context.Context, tpl model.Template) error
	ClearDefaultTemplateForDatabase(ctx context.Context, databaseID, exceptTemplateID string, nowMs int64) error
	DeleteTemplateRow(ctx context.Context, id string) error
	DeleteTemplatesByDatabase(ctx context.Context, databaseID string) error

	// Note Links
	ReplaceNoteLinks(ctx context.Context, sourceNoteID string, links []model.NoteLink) error
	DeleteNoteLinksByNote(ctx context.Context, noteID string) error

	// Note Revisions
	GetLatestNoteRevision(ctx context.Context, noteID string) (*model.NoteRevision, error)
	InsertNoteRevision(ctx context.Context, rev model.NoteRevision) error
	PruneNoteRevisions(ctx context.Context, noteID string, keep int) error
	DeleteNoteRevisionsByNote(ctx context.Context, noteID string) error

	// Whiteboards
	ListWhiteboards(ctx context.Context, includeDeleted, includeEmbedded bool) ([]model.Whiteboard, error)
	GetWhiteboard(ctx context.Context, id string) (*model.Whiteboard, error)
	UpsertWhiteboard(ctx context.Context, wb model.Whiteboard) error
	DeleteWhiteboardRow(ctx context.Context, id string) error
	ReparentActiveWhiteboardsInFolder(ctx context.Context, oldFolderID string, newFolderID *string, nowMs int64) error
	ClearWhiteboardsFolder(ctx context.Context, oldFolderID string, nowMs int64) error

	// Comments
	ListCommentThreadsByNote(ctx context.Context, noteID string, includeDeleted bool) ([]model.CommentThread, error)
	ListCommentThreads(ctx context.Context, includeDeleted bool) ([]model.CommentThread, error)
	GetCommentThread(ctx context.Context, id string) (*model.CommentThread, error)
	UpsertCommentThread(ctx context.Context, th model.CommentThread) error
	DeleteCommentThreadRow(ctx context.Context, id string) error
	DeleteCommentThreadsByNote(ctx context.Context, noteID string) error
	ListCommentMessages(ctx context.Context, includeDeleted bool) ([]model.CommentMessage, error)
	GetCommentMessage(ctx context.Context, id string) (*model.CommentMessage, error)
	UpsertCommentMessage(ctx context.Context, msg model.CommentMessage) error
	DeleteCommentMessageRow(ctx context.Context, id string) error
}

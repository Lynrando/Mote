package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/tiptap"
)

const (
	defaultListLimit = 50
	maxListLimit     = 200
)

var (
	// ErrNotFound indicates the requested record does not exist.
	ErrNotFound = errors.New("not found")
	// ErrAmbiguousID indicates a short UUID prefix or folder name matched multiple records.
	ErrAmbiguousID = errors.New("ambiguous identifier")
	// ErrFolderCycle indicates a folder move would create a cycle in the hierarchy.
	ErrFolderCycle = errors.New("folder move would create a cycle")
)

// BadRequestError represents a caller validation error (HTTP 400).
type BadRequestError struct {
	Code    string
	Message string
}

func (e *BadRequestError) Error() string { return e.Message }

// IsBadRequest reports whether err is a BadRequestError.
func IsBadRequest(err error) bool {
	var br *BadRequestError
	return errors.As(err, &br)
}

// BadRequestCode returns the optional machine error code for a BadRequestError.
func BadRequestCode(err error) string {
	var br *BadRequestError
	if errors.As(err, &br) && br.Code != "" {
		return br.Code
	}
	return "invalid_request"
}

// Service implements all local domain operations for notes, folders, database,
// properties, views, search, tags, and export, publishing change events to SSE subscribers.
type Service struct {
	store             db.Store
	broker            *events.Broker
	blobSvc           *blob.Service
	dataDir           string
	nowFn             func() time.Time
	revisionInterval  time.Duration
	maxRevisions      int
	linkResolveMu     sync.Mutex
	skillSyncMu       sync.Mutex
	skillSyncFallback *model.SkillSyncConfig
}

// NewService constructs a noteops Service.
func NewService(store db.Store, broker *events.Broker) *Service {
	return &Service{
		store:            store,
		broker:           broker,
		nowFn:            time.Now,
		revisionInterval: defaultRevisionInterval,
		maxRevisions:     defaultMaxRevisions,
	}
}

// SetBlobService attaches an optional blob.Service used when exporting notes with embedded attachments.
func (s *Service) SetBlobService(bs *blob.Service) {
	if s != nil {
		s.blobSvc = bs
	}
}

// BlobService returns the optional blob.Service attached to this Service.
func (s *Service) BlobService() *blob.Service {
	if s == nil {
		return nil
	}
	return s.blobSvc
}

// SetDataDir sets the machine-local data directory used for non-synced per-machine files
// such as skills_sync_local.json.
func (s *Service) SetDataDir(dir string) {
	if s != nil {
		s.dataDir = strings.TrimSpace(dir)
	}
}

// DataDir returns the configured machine-local data directory (empty in pure in-memory/test mode).
func (s *Service) DataDir() string {
	if s == nil {
		return ""
	}
	return s.dataDir
}

// GetNoteByRefOrTitle loads full NoteDetail by UUID, unique short prefix, folder/title path, or note title.
func (s *Service) GetNoteByRefOrTitle(ctx context.Context, ref string) (*NoteDetail, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	ws, note, err := s.loadMetadataAndFullNoteOrTitle(ctx, ref)
	if err != nil {
		return nil, err
	}
	return s.buildNoteDetailWithLinks(ctx, ws, *note)
}

// Broker returns the optional event broker attached to this Service.
func (s *Service) Broker() *events.Broker {
	if s == nil {
		return nil
	}
	return s.broker
}

// SetNowFunc overrides the wall clock for deterministic tests.
func (s *Service) SetNowFunc(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// SetRevisionInterval overrides the minimum interval between automatic note revisions (default 5m).
func (s *Service) SetRevisionInterval(d time.Duration) {
	if d >= 0 {
		s.revisionInterval = d
	}
}

// SetMaxRevisions overrides the maximum number of retained snapshots per note (default 40).
func (s *Service) SetMaxRevisions(n int) {
	if n > 0 {
		s.maxRevisions = n
	}
}

func (s *Service) nowMs() int64 { return s.nowFn().UnixMilli() }

func (s *Service) publish(entity, id, action string) {
	if s.broker != nil {
		s.broker.Publish(model.ChangeEvent{
			Entity: entity,
			ID:     id,
			Action: action,
		})
	}
}

// --- DTOs ---

// TagInfo represents a global tag option under SYS_PROP_TAGS_ID.
type TagInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
	Count int    `json:"count"`
}

// FolderInfo represents a folder with resolved path, depth, and active note count.
type FolderInfo struct {
	ID              string  `json:"id"`
	ParentID        *string `json:"parent_id"`
	Name            string  `json:"name"`
	Icon            string  `json:"icon"`
	SortOrder       string  `json:"sort_order"`
	Path            string  `json:"path"`
	Depth           int     `json:"depth"`
	NoteCount       int     `json:"note_count"`
	CreatedAt       int64   `json:"created_at"`
	UpdatedAt       int64   `json:"updated_at"`
	HiddenAt        *int64  `json:"hidden_at"`
	Hidden          bool    `json:"hidden"`
	EffectiveHidden bool    `json:"effective_hidden"`
	DeletedAt       *int64  `json:"deleted_at"`
}

// NoteSummary is a compact note representation without content_json for fast workspace loading.
type NoteSummary struct {
	ID                  string   `json:"id"`
	ShortID             string   `json:"short_id"`
	FolderID            *string  `json:"folder_id"`
	FolderPath          string   `json:"folder_path,omitempty"`
	DatabaseID          *string  `json:"database_id"`
	DatabaseName        string   `json:"database_name,omitempty"`
	Title               string   `json:"title"`
	Excerpt             string   `json:"excerpt"`
	Snippet             string   `json:"snippet,omitempty"`
	MatchedHeading      string   `json:"matched_heading,omitempty"`
	CoverBlobHash       string   `json:"cover_blob_hash"`
	Pinned              bool     `json:"pinned"`
	InboxState          string   `json:"inbox_state,omitempty"`
	InboxEnteredAt      *int64   `json:"inbox_entered_at,omitempty"`
	InboxStageChangedAt *int64   `json:"inbox_stage_changed_at,omitempty"`
	Tags                []string `json:"tags"`
	CreatedAt           int64    `json:"created_at"`
	UpdatedAt           int64    `json:"updated_at"`
	HiddenAt            *int64   `json:"hidden_at"`
	Hidden              bool     `json:"hidden"`
	EffectiveHidden     bool     `json:"effective_hidden"`
	DeletedAt           *int64   `json:"deleted_at"`
}

// NoteDetail extends NoteSummary with full Tiptap ProseMirror content_json, plain_text, Markdown, properties, and bidirectional links.
type NoteDetail struct {
	NoteSummary
	ContentJSON     json.RawMessage `json:"content_json"`
	PlainText       string          `json:"plain_text"`
	Markdown        string          `json:"markdown"`
	BlobHashes      []string        `json:"blob_hashes,omitempty"`
	Properties      map[string]any  `json:"properties,omitempty"`
	Backlinks       []BacklinkItem  `json:"backlinks"`
	Outlinks        []OutlinkItem   `json:"outlinks"`
	CommentsChanged bool            `json:"-"`
}

// NoteListResult wraps paginated note summaries.
type NoteListResult struct {
	Notes   []NoteSummary `json:"notes"`
	Total   int           `json:"total"`
	Limit   int           `json:"limit"`
	Offset  int           `json:"offset"`
	HasMore bool          `json:"has_more"`
}

// SearchHit represents one ranked full-text search hit returned by GET /api/v1/search.
type SearchHit struct {
	ID              string   `json:"id"`
	ShortID         string   `json:"short_id"`
	Title           string   `json:"title"`
	Excerpt         string   `json:"excerpt"`
	Snippet         string   `json:"snippet"`
	MatchedHeading  string   `json:"matched_heading,omitempty"`
	FolderID        *string  `json:"folder_id"`
	FolderPath      string   `json:"folder_path,omitempty"`
	DatabaseID      *string  `json:"database_id"`
	Tags            []string `json:"tags"`
	UpdatedAt       int64    `json:"updated_at"`
	HiddenAt        *int64   `json:"hidden_at"`
	Hidden          bool     `json:"hidden"`
	EffectiveHidden bool     `json:"effective_hidden"`
}

// SearchResult wraps GET /api/v1/search response.
type SearchResult struct {
	Results []SearchHit `json:"results"`
}

// WorkspaceSnapshotResponse matches GET /api/v1/workspace.
type WorkspaceSnapshotResponse struct {
	Folders               []FolderInfo               `json:"folders"`
	Databases             []model.Database           `json:"databases"`
	PropertyDefinitions   []model.PropertyDefinition `json:"property_definitions"`
	Views                 []model.View               `json:"views"`
	Notes                 []NoteSummary              `json:"notes"`
	PropertyValues        []model.NotePropertyValue  `json:"property_values"`
	Tags                  []TagInfo                  `json:"tags"`
	Templates             []model.Template           `json:"templates"`
	BacklinkCounts        map[string]int             `json:"backlink_counts"`
	VisibleBacklinkCounts map[string]int             `json:"visible_backlink_counts,omitempty"`
	CommentCounts         map[string]int             `json:"comment_counts"`
	Whiteboards           []model.WhiteboardSummary  `json:"whiteboards"`
	// DeletedWhiteboards, NoteTemplates, and WorkspacePrefs are populated in-process for AppState.Refresh
	// to avoid redundant workspace/table reloads without changing the HTTP JSON schema.
	DeletedWhiteboards []model.WhiteboardSummary      `json:"-"`
	NoteTemplates      []model.Template               `json:"-"`
	WorkspacePrefs     map[string]model.WorkspacePref `json:"-"`
}

// --- Input structs ---

type ListNotesInput struct {
	Scope             string // all | inbox | folder | database | pinned | trash
	Folder            string // folder ID or path
	IncludeSubfolders *bool
	Tag               string           // tag label or option ID
	Visibility        VisibilityFilter // "" / all | exclude | only
	Limit             int
	Offset            int
}

type SearchNotesInput struct {
	Query             string
	Mode              string // "" / "fts" | "hybrid"
	Scope             string
	Folder            string
	IncludeSubfolders *bool
	Tag               string
	Visibility        VisibilityFilter // "" / all | exclude | only
	Limit             int
	Offset            int
}

type CreateNoteInput struct {
	ID          string          `json:"id,omitempty"`
	Title       string          `json:"title"`
	ContentJSON json.RawMessage `json:"content_json,omitempty"`
	Content     string          `json:"content,omitempty"`
	FolderID    *string         `json:"folder_id,omitempty"`
	Folder      string          `json:"folder,omitempty"`
	DatabaseID  *string         `json:"database_id,omitempty"`
	Database    bool            `json:"database,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	Pinned      model.FlexBool  `json:"pinned,omitempty"`
	Hidden      model.FlexBool  `json:"hidden,omitempty"`
	Properties  map[string]any  `json:"properties,omitempty"`
}

type UpdateNoteInput struct {
	Title         *string          `json:"title,omitempty"`
	ContentJSON   *json.RawMessage `json:"content_json,omitempty"`
	Content       *string          `json:"content,omitempty"`
	PlainText     *string          `json:"plain_text,omitempty"`
	Excerpt       *string          `json:"excerpt,omitempty"`
	CoverBlobHash *string          `json:"cover_blob_hash,omitempty"`
	Pinned        *model.FlexBool  `json:"pinned,omitempty"`
	Hidden        *model.FlexBool  `json:"hidden,omitempty"`
	FolderID      *string          `json:"folder_id,omitempty"`
	DatabaseID    *string          `json:"database_id,omitempty"`
	SetPlacement  bool             `json:"set_placement,omitempty"`
	HasFolderID   bool             `json:"-"`
	HasDatabaseID bool             `json:"-"`
	SkipMarkdown  bool             `json:"-"`
	// CLI / MCP compatibility fields
	ToInbox    bool           `json:"inbox,omitempty"`
	Folder     *string        `json:"folder,omitempty"`
	ToDatabase bool           `json:"database,omitempty"`
	Tags       *[]string      `json:"tags,omitempty"`
	AddTags    []string       `json:"add_tags,omitempty"`
	RemoveTags []string       `json:"remove_tags,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`
}

type CreateFolderInput struct {
	ID        string         `json:"id,omitempty"`
	Name      string         `json:"name"`
	ParentID  *string        `json:"parent_id,omitempty"`
	Parent    string         `json:"parent,omitempty"`
	Icon      string         `json:"icon,omitempty"`
	SortOrder string         `json:"sort_order,omitempty"`
	Hidden    model.FlexBool `json:"hidden,omitempty"`
}

type UpdateFolderInput struct {
	Name        *string         `json:"name,omitempty"`
	Icon        *string         `json:"icon,omitempty"`
	ParentID    *string         `json:"parent_id,omitempty"`
	Parent      *string         `json:"parent,omitempty"`
	MoveToRoot  bool            `json:"root,omitempty"`
	SetParent   bool            `json:"set_parent,omitempty"`
	HasParentID bool            `json:"-"`
	SortOrder   *string         `json:"sort_order,omitempty"`
	Hidden      *model.FlexBool `json:"hidden,omitempty"`
}

type EnableDatabaseInput struct {
	Name        string `json:"name,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
}

type CreateDatabaseInput struct {
	ID             string         `json:"id,omitempty"`
	FolderID       *string        `json:"folder_id,omitempty"`
	Name           string         `json:"name"`
	Icon           string         `json:"icon,omitempty"`
	Description    string         `json:"description,omitempty"`
	Template       string         `json:"template,omitempty"` // instant | blank | tasks | reading | tracker
	ContentEnabled *bool          `json:"content_enabled,omitempty"`
	Hidden         model.FlexBool `json:"hidden,omitempty"`
}

type UpdateDatabaseInput struct {
	Name            *string         `json:"name,omitempty"`
	Icon            *string         `json:"icon,omitempty"`
	Description     *string         `json:"description,omitempty"`
	FolderID        *string         `json:"folder_id,omitempty"`
	Folder          *string         `json:"folder,omitempty"`
	MoveToRoot      bool            `json:"move_to_root,omitempty"`
	HasFolderID     bool            `json:"-"`
	RecordLayout    *string         `json:"record_layout,omitempty"`
	IsEmbedded      *model.FlexBool `json:"is_embedded,omitempty"`
	ContentEnabled  *model.FlexBool `json:"content_enabled,omitempty"`
	SystemPropsJSON *string         `json:"system_props_json,omitempty"`
	SortOrder       *string         `json:"sort_order,omitempty"`
	Hidden          *model.FlexBool `json:"hidden,omitempty"`
}

type CreatePropertyInput struct {
	ID         string          `json:"id,omitempty"`
	DatabaseID *string         `json:"database_id,omitempty"`
	Name       string          `json:"name"`
	Type       string          `json:"type"`
	ConfigJSON json.RawMessage `json:"config_json,omitempty"`
	SortOrder  string          `json:"sort_order,omitempty"`
}

type UpdatePropertyInput struct {
	Name       *string          `json:"name,omitempty"`
	Type       *string          `json:"type,omitempty"`
	ConfigJSON *json.RawMessage `json:"config_json,omitempty"`
	SortOrder  *string          `json:"sort_order,omitempty"`
}

type SetPropertyValueInput struct {
	ValueType string          `json:"value_type,omitempty"`
	ValueJSON *string         `json:"value_json,omitempty"`
	Value     json.RawMessage `json:"value,omitempty"`
	HasValue  bool            `json:"-"`
}

type CreateViewInput struct {
	ID               string          `json:"id,omitempty"`
	DatabaseID       *string         `json:"database_id,omitempty"`
	Name             string          `json:"name"`
	ViewType         string          `json:"view_type"`
	FilterJSON       json.RawMessage `json:"filter_json,omitempty"`
	SortJSON         json.RawMessage `json:"sort_json,omitempty"`
	VisiblePropsJSON json.RawMessage `json:"visible_props_json,omitempty"`
	SortOrder        string          `json:"sort_order,omitempty"`
}

type UpdateViewInput struct {
	Name             *string          `json:"name,omitempty"`
	ViewType         *string          `json:"view_type,omitempty"`
	FilterJSON       *json.RawMessage `json:"filter_json,omitempty"`
	SortJSON         *json.RawMessage `json:"sort_json,omitempty"`
	VisiblePropsJSON *json.RawMessage `json:"visible_props_json,omitempty"`
	SortOrder        *string          `json:"sort_order,omitempty"`
}

// --- Internal workspace snapshot ---

type workspaceSnapshot struct {
	databases               []model.Database
	dbByID                  map[string]model.Database
	folders                 []model.Folder
	folderByID              map[string]model.Folder
	effectiveParentByFolder map[string]*string
	resolvedFolderByFolder  map[string]*string
	folderPaths             map[string]string
	folderDepths            map[string]int
	effectiveHiddenFolders  map[string]bool
	effectiveHiddenDBs      map[string]bool
	propDefs                []model.PropertyDefinition
	propDefByID             map[string]model.PropertyDefinition
	views                   []model.View
	notes                   []model.Note
	noteByID                map[string]model.Note
	noteIdxByID             map[string]int
	propVals                []model.NotePropertyValue
	valsByNote              map[string][]model.NotePropertyValue
	tagValJSONByNote        map[string]string
	tagIDsCache             map[string][]string
	tagOptions              map[string]PropertyOption
	tagLabelByID            map[string]string
	tagIDByNorm             map[string]string
	templates               []model.Template

	// Lazily populated active record count per collection database_id.
	recordCountByDB map[string]int

	// Lazily populated O(N) prefix-frequency maps for uniqueShortID.
	// Single-note operations (< 4 lookups) do a 0-alloc linear scan instead of building 3 maps.
	shortIDCalls  int
	shortIDInited bool
	prefix8          map[string]int
	prefix12         map[string]int
	prefix16         map[string]int
	recShortIDCalls  int
	recShortIDInited bool
	prefix18         map[string]int
	prefix23         map[string]int
	prefix28         map[string]int
	shortIDOverrides map[string]string
}

type notesMetadataLister interface {
	ListNotesMetadata(ctx context.Context) ([]model.Note, error)
}

type noteSearcher interface {
	SearchNoteIDs(ctx context.Context, terms []string, includeDeleted bool, limit int) ([]db.NoteSearchRow, error)
	GetNotesPlainText(ctx context.Context, noteIDs []string) (map[string]string, error)
}

type outlinksBatchLister interface {
	ListOutlinksForNotes(ctx context.Context, noteIDs []string) ([]model.NoteLink, error)
}

type unresolvedLinksStore interface {
	HasUnresolvedNoteLinks(ctx context.Context) (bool, error)
	ListNoteIDsWithUnresolvedLinks(ctx context.Context) ([]string, error)
}

type staleUnresolvedLinksClearer interface {
	ClearStaleUnresolvedLinksFlags(ctx context.Context, noteUpdatedAt map[string]int64) error
}

type revisionsMetadataLister interface {
	ListNoteRevisionsMetadata(ctx context.Context, noteID string, limit int) ([]model.NoteRevision, error)
}

type latestRevisionTimeGetter interface {
	GetLatestNoteRevisionCreatedAt(ctx context.Context, noteID string) (int64, bool, error)
}

type commentIDLister interface {
	ListAllCommentIDs(ctx context.Context) ([]string, []string, error)
}

type commentTxHeaderLister interface {
	ListCommentThreadHeadersByNote(ctx context.Context, noteID string, includeDeleted bool) ([]model.CommentThread, error)
	ListCommentMessagesByThread(ctx context.Context, threadID string, includeDeleted bool) ([]model.CommentMessage, error)
}

func (s *Service) loadWorkspace(ctx context.Context) (*workspaceSnapshot, error) {
	return s.loadWorkspaceWithMode(ctx, false)
}

func (s *Service) loadWorkspaceMetadata(ctx context.Context) (*workspaceSnapshot, error) {
	return s.loadWorkspaceWithMode(ctx, true)
}

// loadFullNotesByIDs selectively hydrates full model.Note rows (including ContentJSON and PlainText)
// for a bounded subset of note IDs after a metadata-only workspace scan.
func (s *Service) loadFullNotesByIDs(ctx context.Context, ids []string) (map[string]model.Note, error) {
	out := make(map[string]model.Note, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	seen := make(map[string]struct{}, len(ids))
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return out, nil
	}
	if batcher, ok := s.store.(notesBatchLister); ok {
		const chunkSize = 400
		for start := 0; start < len(unique); start += chunkSize {
			end := min(start+chunkSize, len(unique))
			rows, err := batcher.ListNotesByIDs(ctx, unique[start:end])
			if err != nil {
				return nil, err
			}
			for _, n := range rows {
				out[n.ID] = n
			}
		}
		return out, nil
	}
	for _, id := range unique {
		full, err := s.store.GetNote(ctx, id)
		if err != nil {
			return nil, err
		}
		if full != nil {
			out[full.ID] = *full
		}
	}
	return out, nil
}

type selectiveSearchStore interface {
	LoadWorkspaceSchemaRaw(ctx context.Context) ([]model.Database, []model.Folder, []model.PropertyDefinition, error)
	LoadNotesMetadataAndTagValsByIDs(ctx context.Context, ids []string) ([]model.Note, []model.NotePropertyValue, map[string]string, error)
	HasTagPropertyValueSubstring(ctx context.Context, term string) (bool, error)
}

type singleNoteContextLoader interface {
	LoadSingleNoteContext(ctx context.Context, noteID string) (*db.SingleNoteReadContext, error)
}

type htmlBlockPresenceStore interface {
	HasVisibleHTMLBlocks(ctx context.Context) (bool, error)
}

type readTxRunner interface {
	WithReadTx(ctx context.Context, fn func(ctx context.Context) error) error
}

type noteExistenceChecker interface {
	NoteExists(ctx context.Context, id string) (bool, error)
}

type notesBatchLister interface {
	ListNotesByIDs(ctx context.Context, ids []string) ([]model.Note, error)
}

type notesMetadataBatchLister interface {
	ListNotesMetadataByIDs(ctx context.Context, ids []string) ([]model.Note, error)
}

type backlinkSourcesLister interface {
	ListBacklinkSources(ctx context.Context, targetNoteID string) ([]db.BacklinkSourceRow, error)
}

type activePropValuesLister interface {
	ListActiveNotePropertyValues(ctx context.Context) ([]model.NotePropertyValue, error)
}

type activePropValuesByNoteLister interface {
	ListActiveNotePropertyValuesByNoteID(ctx context.Context, noteID string) ([]model.NotePropertyValue, error)
}

type noteShortIDResolver interface {
	UniqueNoteShortID(ctx context.Context, id string) (string, error)
}

type collectionRecordsScopedStore interface {
	ListPropertyDefsByDatabase(ctx context.Context, dbID string) ([]model.PropertyDefinition, error)
	ListViewsByDatabase(ctx context.Context, dbID string) ([]model.View, error)
	ListActiveNotesMetadataByDatabase(ctx context.Context, dbID string) ([]model.Note, error)
	ListActiveNotePropertyValuesByDatabase(ctx context.Context, dbID string) ([]model.NotePropertyValue, error)
	UniqueNoteShortIDWithLengths(ctx context.Context, id string, lengths []int) (string, error)
}

type noteUnresolvedFlagUpserter interface {
	UpsertNoteWithLinkFlag(ctx context.Context, n model.Note, hasUnresolvedLinks bool) error
}

type noteDBMembershipTxLister interface {
	ListNoteDatabaseIDs(ctx context.Context, ids []string) (map[string]*string, error)
}

type activePropValuesByNotesPropTxLister interface {
	ListActiveNotePropertyValuesByNotesAndProp(ctx context.Context, noteIDs []string, propID string) ([]model.NotePropertyValue, error)
}

func (s *Service) withReadTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if runner, ok := s.store.(readTxRunner); ok {
		return runner.WithReadTx(ctx, fn)
	}
	return fn(ctx)
}

func upsertNoteWithKnownLinkFlag(ctx context.Context, tx db.Tx, n model.Note, hasUnresolvedLinks bool) error {
	if upserter, ok := tx.(noteUnresolvedFlagUpserter); ok {
		return upserter.UpsertNoteWithLinkFlag(ctx, n, hasUnresolvedLinks)
	}
	return tx.UpsertNote(ctx, n)
}

// HasVisibleHTMLBlocks reports whether any active foreground note contains an htmlBlock.
// Used by the desktop shell to decide whether to idle-prewarm a single spare WebView.
func (s *Service) HasVisibleHTMLBlocks(ctx context.Context) (bool, error) {
	if s == nil || s.store == nil {
		return false, nil
	}
	if checker, ok := s.store.(htmlBlockPresenceStore); ok {
		return checker.HasVisibleHTMLBlocks(ctx)
	}
	return false, nil
}

func (s *Service) loadWorkspaceWithMode(ctx context.Context, metadataOnly bool) (*workspaceSnapshot, error) {
	dbs, err := s.store.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	folders, err := s.store.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	propDefs, err := s.store.ListPropertyDefs(ctx)
	if err != nil {
		return nil, err
	}
	views, err := s.store.ListViews(ctx)
	if err != nil {
		return nil, err
	}
	var notes []model.Note
	if metadataOnly {
		if lister, ok := s.store.(notesMetadataLister); ok {
			notes, err = lister.ListNotesMetadata(ctx)
		} else {
			notes, err = s.store.ListNotes(ctx)
		}
	} else {
		notes, err = s.store.ListNotes(ctx)
	}
	if err != nil {
		return nil, err
	}
	var propVals []model.NotePropertyValue
	if activeLister, ok := s.store.(activePropValuesLister); ok {
		propVals, err = activeLister.ListActiveNotePropertyValues(ctx)
	} else {
		propVals, err = s.store.ListNotePropertyValues(ctx)
	}
	if err != nil {
		return nil, err
	}
	templates, err := s.store.ListTemplates(ctx)
	if err != nil {
		return nil, err
	}

	return buildWorkspaceSnapshot(dbs, folders, propDefs, views, notes, propVals, templates), nil
}

func buildWorkspaceSnapshot(
	dbs []model.Database,
	folders []model.Folder,
	propDefs []model.PropertyDefinition,
	views []model.View,
	notes []model.Note,
	propVals []model.NotePropertyValue,
	templates []model.Template,
) *workspaceSnapshot {
	ws := &workspaceSnapshot{
		databases:               dbs,
		dbByID:                  make(map[string]model.Database, len(dbs)),
		folders:                 folders,
		folderByID:              make(map[string]model.Folder, len(folders)),
		effectiveParentByFolder: make(map[string]*string, len(folders)),
		resolvedFolderByFolder:  make(map[string]*string, len(folders)),
		folderPaths:             make(map[string]string, len(folders)),
		folderDepths:            make(map[string]int, len(folders)),
		propDefs:                propDefs,
		propDefByID:             make(map[string]model.PropertyDefinition, len(propDefs)),
		views:                   views,
		notes:                   notes,
		noteByID:                make(map[string]model.Note, len(notes)),
		noteIdxByID:             make(map[string]int, len(notes)),
		propVals:                propVals,
		valsByNote:              make(map[string][]model.NotePropertyValue),
		tagValJSONByNote:        make(map[string]string),
		tagOptions:              make(map[string]PropertyOption),
		tagLabelByID:            make(map[string]string),
		tagIDByNorm:             make(map[string]string),
		templates:               templates,
	}

	for _, d := range dbs {
		ws.dbByID[d.ID] = d
	}
	for i, n := range notes {
		ws.noteByID[n.ID] = n
		ws.noteIdxByID[n.ID] = i
	}
	for _, f := range folders {
		ws.folderByID[f.ID] = f
	}
	ws.precomputeFolderResolution()
	ws.computeFolderPaths()
	ws.computeEffectiveHidden()

	for _, p := range propDefs {
		ws.propDefByID[p.ID] = p
	}
	ws.reloadTagOptionsFromDef()

	for _, pv := range propVals {
		if pv.DeletedAt != nil {
			continue
		}
		ws.valsByNote[pv.NoteID] = append(ws.valsByNote[pv.NoteID], pv)
		if pv.PropertyID == model.SysPropTagsID {
			if _, exists := ws.tagValJSONByNote[pv.NoteID]; !exists {
				ws.tagValJSONByNote[pv.NoteID] = pv.ValueJSON
			}
		}
	}
	return ws
}

func (ws *workspaceSnapshot) reloadTagOptionsFromDef() {
	ws.tagOptions = make(map[string]PropertyOption)
	ws.tagLabelByID = make(map[string]string)
	ws.tagIDByNorm = make(map[string]string)
	if tagsDef, ok := ws.propDefByID[model.SysPropTagsID]; ok {
		cfg := parsePropertyConfig(tagsDef.ConfigJSON)
		for id, opt := range cfg.Options {
			if opt.ID == "" {
				opt.ID = id
			}
			ws.tagOptions[id] = opt
			ws.tagLabelByID[id] = opt.Label
			if norm := model.NormalizeTagLabel(opt.Label); norm != "" {
				ws.tagIDByNorm[norm] = id
			}
		}
	}
}

func (ws *workspaceSnapshot) precomputeFolderResolution() {
	visited := make(map[string]bool, 8)
	for _, f := range ws.folders {
		// Precompute resolvedFolderByFolder (self if active, else nearest active ancestor).
		if f.DeletedAt == nil {
			id := f.ID
			ws.resolvedFolderByFolder[f.ID] = &id
		} else if f.ParentID != nil && *f.ParentID != "" {
			clear(visited)
			visited[f.ID] = true
			cur := *f.ParentID
			for cur != "" {
				if visited[cur] {
					break
				}
				visited[cur] = true
				pf, exists := ws.folderByID[cur]
				if !exists {
					break
				}
				if pf.DeletedAt == nil {
					id := pf.ID
					ws.resolvedFolderByFolder[f.ID] = &id
					break
				}
				if pf.ParentID == nil {
					break
				}
				cur = *pf.ParentID
			}
		}

		// Precompute effectiveParentByFolder (nearest active ancestor strictly above f.ID).
		if f.ParentID == nil || *f.ParentID == "" {
			continue
		}
		clear(visited)
		visited[f.ID] = true
		cur := *f.ParentID
		for cur != "" {
			if visited[cur] {
				break
			}
			visited[cur] = true
			pf, exists := ws.folderByID[cur]
			if !exists {
				break
			}
			if pf.DeletedAt == nil {
				id := pf.ID
				ws.effectiveParentByFolder[f.ID] = &id
				break
			}
			if pf.ParentID == nil {
				break
			}
			cur = *pf.ParentID
		}
	}
}

func (ws *workspaceSnapshot) effectiveParent(folderID string) *string {
	return ws.effectiveParentByFolder[folderID]
}

func (ws *workspaceSnapshot) resolveNoteFolder(folderID *string) *string {
	if folderID == nil || *folderID == "" {
		return nil
	}
	return ws.resolvedFolderByFolder[*folderID]
}

func (ws *workspaceSnapshot) computeFolderPaths() {
	var resolve func(id string, guard int) (string, int)
	resolve = func(id string, guard int) (string, int) {
		if p, ok := ws.folderPaths[id]; ok {
			return p, ws.folderDepths[id]
		}
		f, ok := ws.folderByID[id]
		if !ok || guard > 64 {
			return f.Name, 0
		}
		effParent := ws.effectiveParent(id)
		if effParent == nil {
			ws.folderPaths[id] = f.Name
			ws.folderDepths[id] = 0
			return f.Name, 0
		}
		parentPath, parentDepth := resolve(*effParent, guard+1)
		full := f.Name
		if parentPath != "" {
			full = parentPath + "/" + f.Name
		}
		ws.folderPaths[id] = full
		ws.folderDepths[id] = parentDepth + 1
		return full, parentDepth + 1
	}
	for _, f := range ws.folders {
		resolve(f.ID, 0)
	}
}

func (ws *workspaceSnapshot) folderSubtreeSet(rootID string) map[string]bool {
	set := map[string]bool{rootID: true}
	changed := true
	for changed {
		changed = false
		for _, f := range ws.folders {
			if f.DeletedAt != nil || set[f.ID] {
				continue
			}
			effParent := ws.effectiveParent(f.ID)
			if effParent != nil && set[*effParent] {
				set[f.ID] = true
				changed = true
			}
		}
	}
	return set
}

func (ws *workspaceSnapshot) resolveFolderRef(ref string, allowDeleted bool) (*model.Folder, error) {
	trimmed := strings.Trim(strings.TrimSpace(ref), "/")
	if trimmed == "" {
		return nil, &BadRequestError{Message: "folder reference cannot be empty"}
	}
	// 1. Exact ID match
	if f, ok := ws.folderByID[trimmed]; ok && (allowDeleted || f.DeletedAt == nil) {
		return &f, nil
	}
	lower := strings.ToLower(trimmed)
	// 2. Case-insensitive full path match
	var pathMatches []model.Folder
	for _, f := range ws.folders {
		if !allowDeleted && f.DeletedAt != nil {
			continue
		}
		if strings.ToLower(ws.folderPaths[f.ID]) == lower {
			pathMatches = append(pathMatches, f)
		}
	}
	if len(pathMatches) == 1 {
		return &pathMatches[0], nil
	}
	if len(pathMatches) > 1 {
		return nil, fmt.Errorf("%w: folder path %q matched %d folders", ErrAmbiguousID, ref, len(pathMatches))
	}
	// 3. Unique ID prefix match (at least 4 chars, no slash)
	if len(trimmed) >= 4 && !strings.Contains(trimmed, "/") {
		var idMatches []model.Folder
		for _, f := range ws.folders {
			if !allowDeleted && f.DeletedAt != nil {
				continue
			}
			if strings.HasPrefix(strings.ToLower(f.ID), lower) {
				idMatches = append(idMatches, f)
			}
		}
		if len(idMatches) == 1 {
			return &idMatches[0], nil
		}
		if len(idMatches) > 1 {
			return nil, fmt.Errorf("%w: folder prefix %q matched %d folders", ErrAmbiguousID, ref, len(idMatches))
		}
	}
	// 4. Unique folder name match
	if !strings.Contains(trimmed, "/") {
		var nameMatches []model.Folder
		for _, f := range ws.folders {
			if !allowDeleted && f.DeletedAt != nil {
				continue
			}
			if strings.ToLower(strings.TrimSpace(f.Name)) == lower {
				nameMatches = append(nameMatches, f)
			}
		}
		if len(nameMatches) == 1 {
			return &nameMatches[0], nil
		}
		if len(nameMatches) > 1 {
			paths := make([]string, 0, len(nameMatches))
			for _, m := range nameMatches {
				paths = append(paths, ws.folderPaths[m.ID])
			}
			sort.Strings(paths)
			return nil, fmt.Errorf("%w: folder name %q is ambiguous (%s)", ErrAmbiguousID, ref, strings.Join(paths, ", "))
		}
	}
	return nil, fmt.Errorf("%w: folder %q", ErrNotFound, ref)
}

func (ws *workspaceSnapshot) resolveNoteRef(idOrPrefix string) (*model.Note, error) {
	trimmed := strings.TrimSpace(idOrPrefix)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	if n, ok := ws.noteByID[trimmed]; ok {
		cp := n
		return &cp, nil
	}
	lower := strings.ToLower(trimmed)
	var matches []model.Note
	for _, n := range ws.notes {
		if strings.HasPrefix(strings.ToLower(n.ID), lower) {
			matches = append(matches, n)
		}
	}
	if len(matches) == 1 {
		return &matches[0], nil
	}
	if len(matches) > 1 {
		ids := make([]string, 0, min(len(matches), 5))
		for i := 0; i < len(matches) && i < 5; i++ {
			ids = append(ids, ws.uniqueShortID(matches[i].ID))
		}
		return nil, fmt.Errorf("%w: note prefix %q matched %d notes (%s)", ErrAmbiguousID, idOrPrefix, len(matches), strings.Join(ids, ", "))
	}
	return nil, fmt.Errorf("%w: note %q", ErrNotFound, idOrPrefix)
}

func (ws *workspaceSnapshot) ensureShortIDIndex() {
	if ws.shortIDInited {
		return
	}
	ws.shortIDInited = true
	n := len(ws.notes)
	ws.prefix8 = make(map[string]int, n)
	ws.prefix12 = make(map[string]int, n)
	ws.prefix16 = make(map[string]int, n)
	for _, note := range ws.notes {
		id := note.ID
		if len(id) >= 8 {
			ws.prefix8[id[:8]]++
		}
		if len(id) >= 12 {
			ws.prefix12[id[:12]]++
		}
		if len(id) >= 16 {
			ws.prefix16[id[:16]]++
		}
	}
}

func (ws *workspaceSnapshot) uniqueShortIDSingle(id string) string {
	var c8, c12, c16 int
	has8 := len(id) > 8
	has12 := len(id) > 12
	has16 := len(id) > 16
	if !has8 {
		return id
	}
	p8 := id[:8]
	var p12, p16 string
	if has12 {
		p12 = id[:12]
	}
	if has16 {
		p16 = id[:16]
	}
	for _, note := range ws.notes {
		nid := note.ID
		if len(nid) < 8 || nid[:8] != p8 {
			continue
		}
		c8++
		if has12 && len(nid) >= 12 && nid[:12] == p12 {
			c12++
			if has16 && len(nid) >= 16 && nid[:16] == p16 {
				c16++
				if c16 > 1 {
					return id
				}
			}
		}
	}
	if c8 <= 1 {
		return p8
	}
	if has12 && c12 <= 1 {
		return p12
	}
	if has16 && c16 <= 1 {
		return p16
	}
	return id
}

func (ws *workspaceSnapshot) uniqueShortID(id string) string {
	if ws.shortIDOverrides != nil {
		if sid, ok := ws.shortIDOverrides[id]; ok {
			return sid
		}
	}
	if !ws.shortIDInited {
		ws.shortIDCalls++
		if ws.shortIDCalls < 4 {
			return ws.uniqueShortIDSingle(id)
		}
		ws.ensureShortIDIndex()
	}
	if len(id) > 8 && ws.prefix8[id[:8]] <= 1 {
		return id[:8]
	}
	if len(id) > 12 && ws.prefix12[id[:12]] <= 1 {
		return id[:12]
	}
	if len(id) > 16 && ws.prefix16[id[:16]] <= 1 {
		return id[:16]
	}
	return id
}

func (ws *workspaceSnapshot) ensureRecordShortIDIndex() {
	if ws.recShortIDInited {
		return
	}
	ws.ensureShortIDIndex()
	ws.recShortIDInited = true
	n := len(ws.notes)
	ws.prefix18 = make(map[string]int, n)
	ws.prefix23 = make(map[string]int, n)
	ws.prefix28 = make(map[string]int, n)
	for _, note := range ws.notes {
		id := note.ID
		if len(id) >= 18 {
			ws.prefix18[id[:18]]++
		}
		if len(id) >= 23 {
			ws.prefix23[id[:23]]++
		}
		if len(id) >= 28 {
			ws.prefix28[id[:28]]++
		}
	}
}

// uniqueRecordShortID preserves uuidShortIDCandidateLengths semantics (e.g. >=18 chars for UUIDv7
// so records created within the same minute never collide) in amortized O(1) time.
func (ws *workspaceSnapshot) uniqueRecordShortID(id string) string {
	lens := uuidShortIDCandidateLengths(id)
	if !ws.recShortIDInited {
		ws.recShortIDCalls++
		if ws.recShortIDCalls < 4 {
			for _, length := range lens {
				if length >= len(id) {
					return id
				}
				prefix := id[:length]
				count := 0
				for _, note := range ws.notes {
					if len(note.ID) >= length && note.ID[:length] == prefix {
						count++
						if count > 1 {
							break
						}
					}
				}
				if count <= 1 {
					return prefix
				}
			}
			return id
		}
		ws.ensureRecordShortIDIndex()
	}
	for _, length := range lens {
		if length >= len(id) {
			return id
		}
		prefix := id[:length]
		var count int
		switch length {
		case 8:
			count = ws.prefix8[prefix]
		case 12:
			count = ws.prefix12[prefix]
		case 18:
			count = ws.prefix18[prefix]
		case 23:
			count = ws.prefix23[prefix]
		case 28:
			count = ws.prefix28[prefix]
		default:
			for _, note := range ws.notes {
				if len(note.ID) >= length && note.ID[:length] == prefix {
					count++
					if count > 1 {
						break
					}
				}
			}
		}
		if count <= 1 {
			return prefix
		}
	}
	return id
}

func (ws *workspaceSnapshot) noteTagIDs(noteID string) []string {
	if ws.tagIDsCache != nil {
		if cached, ok := ws.tagIDsCache[noteID]; ok {
			return cached
		}
	}
	raw, ok := ws.tagValJSONByNote[noteID]
	if !ok {
		return nil
	}
	ids := extractActiveMultiSelectIDs(raw)
	if ws.tagIDsCache == nil {
		ws.tagIDsCache = make(map[string][]string, len(ws.tagValJSONByNote))
	}
	ws.tagIDsCache[noteID] = ids
	return ids
}

func (ws *workspaceSnapshot) setNotePropValsInMemory(noteID string, vals []model.NotePropertyValue) {
	active := make([]model.NotePropertyValue, 0, len(vals))
	tagRaw := ""
	hasTag := false
	for _, pv := range vals {
		if pv.DeletedAt != nil {
			continue
		}
		active = append(active, pv)
		if pv.PropertyID == model.SysPropTagsID && !hasTag {
			tagRaw = pv.ValueJSON
			hasTag = true
		}
	}
	if len(active) == 0 {
		delete(ws.valsByNote, noteID)
	} else {
		ws.valsByNote[noteID] = active
	}
	if hasTag {
		ws.tagValJSONByNote[noteID] = tagRaw
	} else {
		delete(ws.tagValJSONByNote, noteID)
	}
	if ws.tagIDsCache != nil {
		delete(ws.tagIDsCache, noteID)
	}
}

func (ws *workspaceSnapshot) upsertNoteInMemory(n model.Note) {
	if _, exists := ws.noteByID[n.ID]; exists {
		ws.noteByID[n.ID] = n
		if idx, ok := ws.noteIdxByID[n.ID]; ok && idx >= 0 && idx < len(ws.notes) {
			ws.notes[idx] = n
		}
	} else {
		if ws.noteIdxByID == nil {
			ws.noteIdxByID = make(map[string]int, len(ws.notes)+1)
		}
		ws.noteIdxByID[n.ID] = len(ws.notes)
		ws.notes = append(ws.notes, n)
		ws.noteByID[n.ID] = n
		if ws.shortIDInited {
			if len(n.ID) >= 8 {
				ws.prefix8[n.ID[:8]]++
			}
			if len(n.ID) >= 12 {
				ws.prefix12[n.ID[:12]]++
			}
			if len(n.ID) >= 16 {
				ws.prefix16[n.ID[:16]]++
			}
		}
		if ws.recShortIDInited {
			if len(n.ID) >= 18 {
				ws.prefix18[n.ID[:18]]++
			}
			if len(n.ID) >= 23 {
				ws.prefix23[n.ID[:23]]++
			}
			if len(n.ID) >= 28 {
				ws.prefix28[n.ID[:28]]++
			}
		}
	}
	ws.recordCountByDB = nil
}

func (ws *workspaceSnapshot) collectionRecordCount(dbID string) int {
	if ws.recordCountByDB == nil {
		ws.recordCountByDB = make(map[string]int, len(ws.databases))
		for _, n := range ws.notes {
			if n.DeletedAt == nil && n.DatabaseID != nil {
				ws.recordCountByDB[*n.DatabaseID]++
			}
		}
	}
	return ws.recordCountByDB[dbID]
}

// resolveNoteIDFast tries an exact single-row existence probe first, falling back to metadata snapshot resolution.
func (s *Service) resolveNoteIDFast(ctx context.Context, idOrPrefix string) (string, error) {
	trimmed := strings.TrimSpace(idOrPrefix)
	if trimmed == "" {
		return "", &BadRequestError{Message: "note id is required"}
	}
	if checker, ok := s.store.(noteExistenceChecker); ok {
		exists, err := checker.NoteExists(ctx, trimmed)
		if err != nil {
			return "", err
		}
		if exists {
			return trimmed, nil
		}
	} else if exact, err := s.store.GetNote(ctx, trimmed); err != nil {
		return "", err
	} else if exact != nil {
		return exact.ID, nil
	}
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return "", err
	}
	meta, err := ws.resolveNoteRef(trimmed)
	if err != nil {
		return "", err
	}
	return meta.ID, nil
}

// getFullNoteByRefOrTitle tries an exact single-row DB lookup first, falling back to metadata snapshot + GetNote.
func (s *Service) getFullNoteByRefOrTitle(ctx context.Context, ref string) (*model.Note, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "note reference is required"}
	}
	if exact, err := s.store.GetNote(ctx, trimmed); err != nil {
		return nil, err
	} else if exact != nil {
		return exact, nil
	}
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	meta, err := ws.resolveNoteRefOrTitle(trimmed)
	if err != nil {
		return nil, err
	}
	full, err := s.store.GetNote(ctx, meta.ID)
	if err != nil {
		return nil, err
	}
	if full == nil {
		return nil, fmt.Errorf("%w: note %q", ErrNotFound, ref)
	}
	return full, nil
}

// loadMetadataAndFullNoteOrTitle loads a metadata-only snapshot and fetches the single target note's full row.
func (s *Service) loadMetadataAndFullNoteOrTitle(ctx context.Context, ref string) (*workspaceSnapshot, *model.Note, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, nil, err
	}
	meta, err := ws.resolveNoteRefOrTitle(ref)
	if err != nil {
		return nil, nil, err
	}
	full, err := s.store.GetNote(ctx, meta.ID)
	if err != nil {
		return nil, nil, err
	}
	if full == nil {
		return nil, nil, fmt.Errorf("%w: note %q", ErrNotFound, ref)
	}
	return ws, full, nil
}

// loadMetadataAndFullNote loads a metadata-only snapshot and fetches the single target note's full row by UUID/prefix.
func (s *Service) loadMetadataAndFullNote(ctx context.Context, idOrPrefix string) (*workspaceSnapshot, *model.Note, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, nil, err
	}
	meta, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, nil, err
	}
	full, err := s.store.GetNote(ctx, meta.ID)
	if err != nil {
		return nil, nil, err
	}
	if full == nil {
		return nil, nil, fmt.Errorf("%w: note %q", ErrNotFound, idOrPrefix)
	}
	return ws, full, nil
}

func (ws *workspaceSnapshot) noteTagLabels(noteID string) []string {
	ids := ws.noteTagIDs(noteID)
	if len(ids) == 0 {
		return []string{}
	}
	labels := make([]string, 0, len(ids))
	for _, id := range ids {
		if lbl, ok := ws.tagLabelByID[id]; ok && lbl != "" {
			labels = append(labels, lbl)
		} else {
			labels = append(labels, id)
		}
	}
	return labels
}

func (ws *workspaceSnapshot) resolveTagOptionID(tag string) string {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
	if trimmed == "" {
		return ""
	}
	if _, ok := ws.tagOptions[trimmed]; ok {
		return trimmed
	}
	norm := model.NormalizeTagLabel(trimmed)
	if id, ok := ws.tagIDByNorm[norm]; ok {
		return id
	}
	if id, err := model.TagOptionID(norm); err == nil {
		return id
	}
	return ""
}

func (ws *workspaceSnapshot) buildNoteSummary(n model.Note) NoteSummary {
	var folderPath string
	effFolder := ws.resolveNoteFolder(n.FolderID)
	if n.DatabaseID == nil && effFolder != nil {
		folderPath = ws.folderPaths[*effFolder]
	}
	var dbName string
	if n.DatabaseID != nil {
		if d, ok := ws.dbByID[*n.DatabaseID]; ok {
			dbName = d.Name
		}
	}
	return NoteSummary{
		ID:                  n.ID,
		ShortID:             ws.uniqueShortID(n.ID),
		FolderID:            effFolder,
		FolderPath:          folderPath,
		DatabaseID:          n.DatabaseID,
		DatabaseName:        dbName,
		Title:               n.Title,
		Excerpt:             n.Excerpt,
		CoverBlobHash:       n.CoverBlobHash,
		Pinned:              bool(n.Pinned),
		InboxState:          n.InboxState,
		InboxEnteredAt:      n.InboxEnteredAt,
		InboxStageChangedAt: n.InboxStageChangedAt,
		Tags:                ws.noteTagLabels(n.ID),
		CreatedAt:           n.CreatedAt,
		UpdatedAt:           n.UpdatedAt,
		HiddenAt:            n.HiddenAt,
		Hidden:              n.HiddenAt != nil,
		EffectiveHidden:     ws.isNoteEffectiveHidden(n),
		DeletedAt:           n.DeletedAt,
	}
}

func (ws *workspaceSnapshot) buildNoteDetail(n model.Note) *NoteDetail {
	return ws.buildNoteDetailOpts(n, nil, false, false)
}

func (ws *workspaceSnapshot) buildNoteDetailOpts(n model.Note, precomputedBlobs []string, hasBlobs bool, skipMarkdown bool) *NoteDetail {
	content := n.ContentJSON
	if len(content) == 0 {
		content = tiptap.EmptyDocBytes()
	}
	plainText := n.PlainText
	blobHashes := precomputedBlobs
	if !hasBlobs {
		_, _, _, blobHashes = tiptap.ExtractProjection(content)
	}
	var md string
	if !skipMarkdown {
		md = tiptap.DocToMarkdown(content)
		if md == "" && plainText != "" {
			md = plainText
		}
	}
	return &NoteDetail{
		NoteSummary: ws.buildNoteSummary(n),
		ContentJSON: content,
		PlainText:   plainText,
		Markdown:    md,
		BlobHashes:  blobHashes,
		Properties:  ws.buildNoteProperties(n.ID),
		Backlinks:   []BacklinkItem{},
		Outlinks:    []OutlinkItem{},
	}
}

func (ws *workspaceSnapshot) buildNoteProperties(noteID string) map[string]any {
	vals := ws.valsByNote[noteID]
	if len(vals) == 0 {
		return nil
	}
	out := make(map[string]any)
	for _, pv := range vals {
		if pv.DeletedAt != nil || pv.PropertyID == model.SysPropTagsID {
			continue
		}
		def, hasDef := ws.propDefByID[pv.PropertyID]
		if hasDef && def.DeletedAt != nil {
			continue
		}
		key := pv.PropertyID
		if hasDef && strings.TrimSpace(def.Name) != "" {
			key = def.Name
		}
		if pv.ValueType == "multi_select" {
			ids := extractActiveMultiSelectIDs(pv.ValueJSON)
			if len(ids) == 0 {
				continue
			}
			opts := map[string]PropertyOption{}
			if hasDef {
				opts = parsePropertyConfig(def.ConfigJSON).Options
			}
			labels := make([]string, 0, len(ids))
			for _, id := range ids {
				if opt, ok := opts[id]; ok && opt.Label != "" {
					labels = append(labels, opt.Label)
				} else {
					labels = append(labels, id)
				}
			}
			out[key] = labels
			continue
		}
		val := unwrapScalarValue(pv.ValueJSON)
		if val == nil {
			continue
		}
		if hasDef && (def.Type == "select" || def.Type == "status") {
			if s, ok := val.(string); ok {
				opts := parsePropertyConfig(def.ConfigJSON).Options
				if opt, ok := opts[s]; ok && opt.Label != "" {
					val = opt.Label
				}
			}
		}
		out[key] = val
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (ws *workspaceSnapshot) buildFolderInfos(includeDeleted bool) []FolderInfo {
	return ws.buildFolderInfosWithVisibility(includeDeleted, VisibilityAll)
}

func (ws *workspaceSnapshot) buildFolderInfosWithVisibility(includeDeleted bool, vis VisibilityFilter) []FolderInfo {
	counts := make(map[string]int)
	for _, n := range ws.notes {
		if n.DeletedAt != nil || n.DatabaseID != nil {
			continue
		}
		if !vis.Matches(ws.isNoteEffectiveHidden(n)) {
			continue
		}
		if eff := ws.resolveNoteFolder(n.FolderID); eff != nil {
			counts[*eff]++
		}
	}
	out := make([]FolderInfo, 0, len(ws.folders))
	for _, f := range ws.folders {
		if !includeDeleted && f.DeletedAt != nil {
			continue
		}
		effHidden := ws.isFolderEffectiveHidden(f.ID)
		if f.DeletedAt == nil && !vis.Matches(effHidden) {
			continue
		}
		out = append(out, FolderInfo{
			ID:              f.ID,
			ParentID:        f.ParentID,
			Name:            f.Name,
			Icon:            f.Icon,
			SortOrder:       f.SortOrder,
			Path:            ws.folderPaths[f.ID],
			Depth:           ws.folderDepths[f.ID],
			NoteCount:       counts[f.ID],
			CreatedAt:       f.CreatedAt,
			UpdatedAt:       f.UpdatedAt,
			HiddenAt:        f.HiddenAt,
			Hidden:          f.HiddenAt != nil,
			EffectiveHidden: effHidden,
			DeletedAt:       f.DeletedAt,
		})
	}
	return out
}

func (ws *workspaceSnapshot) buildTags() []TagInfo {
	return ws.buildTagsWithVisibility(VisibilityAll)
}

func (ws *workspaceSnapshot) buildTagsWithVisibility(vis VisibilityFilter) []TagInfo {
	counts := make(map[string]int)
	for _, n := range ws.notes {
		if n.DeletedAt != nil {
			continue
		}
		effHidden := ws.isNoteEffectiveHidden(n)
		if !vis.Matches(effHidden) {
			continue
		}
		for _, id := range ws.noteTagIDs(n.ID) {
			counts[id]++
		}
	}
	tags := make([]TagInfo, 0, len(ws.tagOptions))
	seen := make(map[string]struct{}, len(ws.tagOptions))
	for id, opt := range ws.tagOptions {
		seen[id] = struct{}{}
		c := counts[id]
		// Omit unused 0-count tag options (including hidden-only tags when excluded);
		// option colors remain stored in SysPropTagsID config_json for Trash restore / Undo.
		if c == 0 {
			continue
		}
		tags = append(tags, TagInfo{
			ID:    id,
			Label: opt.Label,
			Color: opt.Color,
			Count: c,
		})
	}
	for id, c := range counts {
		if _, ok := seen[id]; ok {
			continue
		}
		if c == 0 {
			continue
		}
		tags = append(tags, TagInfo{
			ID:    id,
			Label: id,
			Color: "slate",
			Count: c,
		})
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].Count != tags[j].Count {
			return tags[i].Count > tags[j].Count
		}
		return strings.ToLower(tags[i].Label) < strings.ToLower(tags[j].Label)
	})
	return tags
}

func unwrapScalarValue(raw string) any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return raw
	}
	if m, ok := parsed.(map[string]any); ok {
		if _, hasT := m["t"]; hasT {
			if v, hasV := m["v"]; hasV {
				return v
			}
		}
	}
	return parsed
}

// --- Read Operations ---

// GetWorkspace returns the full local workspace snapshot (without heavy content_json) for fast UI startup.
func (s *Service) GetWorkspace(ctx context.Context) (*WorkspaceSnapshotResponse, error) {
	var (
		ws             *workspaceSnapshot
		backlinkCounts map[string]int
		hiddenOutlinks []model.NoteLink
		commentCounts  map[string]int
		allWhiteboards []model.WhiteboardSummary
		workspacePrefs map[string]model.WorkspacePref
	)
	if err := s.withReadTx(ctx, func(rctx context.Context) error {
		var err error
		ws, err = s.loadWorkspaceMetadata(rctx)
		if err != nil {
			return err
		}
		backlinkCounts, err = s.store.GetBacklinkCounts(rctx)
		if err != nil {
			return err
		}
		if len(backlinkCounts) > 0 {
			var hiddenIDs []string
			for _, n := range ws.notes {
				if n.DeletedAt == nil && ws.isNoteEffectiveHidden(n) {
					hiddenIDs = append(hiddenIDs, n.ID)
				}
			}
			if len(hiddenIDs) > 0 {
				if batcher, ok := s.store.(outlinksBatchLister); ok {
					if outlinks, err := batcher.ListOutlinksForNotes(rctx, hiddenIDs); err == nil {
						hiddenOutlinks = outlinks
					}
				} else {
					for _, hid := range hiddenIDs {
						if outlinks, err := s.store.ListOutlinks(rctx, hid); err == nil {
							hiddenOutlinks = append(hiddenOutlinks, outlinks...)
						}
					}
				}
			}
		}
		commentCounts, err = s.store.ListAllOpenCommentCounts(rctx)
		if err != nil {
			return err
		}
		allWhiteboards, err = s.store.ListWhiteboardSummaries(rctx, true, true)
		if err != nil {
			return err
		}
		if _, ok := s.store.(workspacePrefsLister); ok {
			workspacePrefs, err = s.ListWorkspacePrefs(rctx)
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	notes := make([]NoteSummary, 0, len(ws.notes))
	for _, n := range ws.notes {
		notes = append(notes, ws.buildNoteSummary(n))
	}

	dbs := ws.databases
	if dbs == nil {
		dbs = []model.Database{}
	}
	propDefs := ws.propDefs
	if propDefs == nil {
		propDefs = []model.PropertyDefinition{}
	}
	views := ws.views
	if views == nil {
		views = []model.View{}
	}
	propVals := make([]model.NotePropertyValue, 0, len(ws.propVals))
	for _, pv := range ws.propVals {
		if pv.DeletedAt == nil {
			propVals = append(propVals, pv)
		}
	}
	templates := make([]model.Template, 0, len(ws.templates))
	noteTemplates := make([]model.Template, 0, len(ws.templates))
	for _, tpl := range ws.templates {
		if tpl.DeletedAt != nil {
			continue
		}
		norm := normalizeTemplateOutput(tpl)
		if norm.DatabaseID != nil && strings.TrimSpace(*norm.DatabaseID) != "" {
			templates = append(templates, norm)
		} else if norm.Scope == "note" || norm.Scope == "any" {
			noteTemplates = append(noteTemplates, norm)
		}
	}

	if backlinkCounts == nil {
		backlinkCounts = map[string]int{}
	}
	visibleBacklinkCounts := make(map[string]int, len(backlinkCounts))
	for k, v := range backlinkCounts {
		visibleBacklinkCounts[k] = v
	}
	for _, ol := range hiddenOutlinks {
		if cur := visibleBacklinkCounts[ol.TargetNoteID]; cur > 1 {
			visibleBacklinkCounts[ol.TargetNoteID] = cur - 1
		} else {
			delete(visibleBacklinkCounts, ol.TargetNoteID)
		}
	}

	if commentCounts == nil {
		commentCounts = map[string]int{}
	}

	whiteboards := make([]model.WhiteboardSummary, 0, len(allWhiteboards))
	var deletedWhiteboards []model.WhiteboardSummary
	for i := range allWhiteboards {
		wb := allWhiteboards[i]
		if wb.DeletedAt == nil && wb.FolderID != nil {
			wb.FolderID = ws.resolveNoteFolder(wb.FolderID)
		}
		ws.hydrateWhiteboardSummaryVisibility(&wb)
		if wb.AttachedNoteIDs == nil {
			wb.AttachedNoteIDs = []string{}
		}
		if wb.DeletedAt != nil {
			deletedWhiteboards = append(deletedWhiteboards, wb)
		} else {
			whiteboards = append(whiteboards, wb)
		}
	}

	return &WorkspaceSnapshotResponse{
		Folders:               ws.buildFolderInfos(true),
		Databases:             dbs,
		PropertyDefinitions:   propDefs,
		Views:                 views,
		Notes:                 notes,
		PropertyValues:        propVals,
		Tags:                  ws.buildTags(),
		Templates:             templates,
		BacklinkCounts:        backlinkCounts,
		VisibleBacklinkCounts: visibleBacklinkCounts,
		CommentCounts:         commentCounts,
		Whiteboards:           whiteboards,
		DeletedWhiteboards:    deletedWhiteboards,
		NoteTemplates:         noteTemplates,
		WorkspacePrefs:        workspacePrefs,
	}, nil
}

// ListNotes lists notes filtered by scope (all|inbox|folder|database|pinned|trash), folder, and tag.
func (s *Service) ListNotes(ctx context.Context, in ListNotesInput) (*NoteListResult, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	if scope == "" {
		if strings.TrimSpace(in.Folder) != "" {
			scope = "folder"
		} else {
			scope = "all"
		}
	}

	var targetFolderSet map[string]bool
	if strings.TrimSpace(in.Folder) != "" {
		f, err := ws.resolveFolderRef(in.Folder, false)
		if err != nil {
			return nil, err
		}
		includeSub := true
		if in.IncludeSubfolders != nil {
			includeSub = *in.IncludeSubfolders
		}
		if includeSub {
			targetFolderSet = ws.folderSubtreeSet(f.ID)
		} else {
			targetFolderSet = map[string]bool{f.ID: true}
		}
		if scope == "all" {
			scope = "folder"
		}
	} else if scope == "folder" {
		return nil, &BadRequestError{Message: "folder_id or folder parameter is required when scope=folder"}
	}

	targetTagID := ""
	if strings.TrimSpace(in.Tag) != "" {
		targetTagID = ws.resolveTagOptionID(in.Tag)
	}

	var matched []model.Note
	alreadySorted := true
	for _, n := range ws.notes {
		if !matchesScope(ws, n, scope, targetFolderSet) {
			continue
		}
		if scope != "trash" && !in.Visibility.Matches(ws.isNoteEffectiveHidden(n)) {
			continue
		}
		if targetTagID != "" && !noteHasTag(ws, n.ID, targetTagID) {
			continue
		}
		if alreadySorted && len(matched) > 0 {
			prev := matched[len(matched)-1]
			if prev.UpdatedAt < n.UpdatedAt || (prev.UpdatedAt == n.UpdatedAt && prev.ID < n.ID) {
				alreadySorted = false
			}
		}
		matched = append(matched, n)
	}

	if !alreadySorted {
		sort.Slice(matched, func(i, j int) bool {
			if matched[i].UpdatedAt != matched[j].UpdatedAt {
				return matched[i].UpdatedAt > matched[j].UpdatedAt
			}
			return matched[i].ID > matched[j].ID
		})
	}

	limit, offset := clampPagination(in.Limit, in.Offset)
	total := len(matched)
	start := min(offset, total)
	end := min(offset+limit, total)

	summaries := make([]NoteSummary, 0, end-start)
	for _, n := range matched[start:end] {
		summaries = append(summaries, ws.buildNoteSummary(n))
	}

	return &NoteListResult{
		Notes:   summaries,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: end < total,
	}, nil
}

// SearchNotes performs ranked full-text or hybrid search returning NoteListResult (used by /api/v1/notes?q=, /api/v1/notes/search, CLI, MCP).
func (s *Service) SearchNotes(ctx context.Context, in SearchNotesInput) (*NoteListResult, error) {
	mode, err := ParseSearchMode(in.Mode)
	if err != nil {
		return nil, err
	}
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return s.ListNotes(ctx, ListNotesInput{
			Scope:             in.Scope,
			Folder:            in.Folder,
			IncludeSubfolders: in.IncludeSubfolders,
			Tag:               in.Tag,
			Visibility:        in.Visibility,
			Limit:             in.Limit,
			Offset:            in.Offset,
		})
	}
	var (
		ws     *workspaceSnapshot
		scored []scoredNote
	)
	if mode == SearchModeHybrid {
		ws, scored, err = s.hybridSearchScored(ctx, in)
	} else {
		ws, scored, err = s.searchScored(ctx, in)
	}
	if err != nil {
		return nil, err
	}
	limit, offset := clampPagination(in.Limit, in.Offset)
	total := len(scored)
	start := min(offset, total)
	end := min(offset+limit, total)

	snippetTerms := strings.Fields(strings.ToLower(query))
	if mode == SearchModeHybrid {
		if toks := db.TokenizeHybridQuery(query); len(toks) > 0 {
			snippetTerms = toks
		}
	}
	summaries := make([]NoteSummary, 0, end-start)
	for _, item := range scored[start:end] {
		sum := ws.buildNoteSummary(item.note)
		sum.Snippet = buildSearchSnippet(item.note.PlainText, sum.Excerpt, snippetTerms)
		sum.MatchedHeading = s.resolveMatchedHeading(ctx, item.note, snippetTerms)
		summaries = append(summaries, sum)
	}
	return &NoteListResult{
		Notes:   summaries,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: end < total,
	}, nil
}

// SearchDetailed executes GET /api/v1/search?q=&limit= returning ranked hits with highlighted context snippets.
func (s *Service) SearchDetailed(ctx context.Context, query string, limit int) (*SearchResult, error) {
	return s.SearchDetailedWithVisibility(ctx, query, limit, VisibilityAll)
}

// SearchDetailedWithVisibility executes ranked full-text search filtered by visibility.
func (s *Service) SearchDetailedWithVisibility(ctx context.Context, query string, limit int, vis VisibilityFilter) (*SearchResult, error) {
	query = strings.TrimSpace(query)
	if limit <= 0 {
		limit = 30
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if query == "" {
		return &SearchResult{Results: []SearchHit{}}, nil
	}
	ws, scored, err := s.searchScored(ctx, SearchNotesInput{
		Query:      query,
		Scope:      "all",
		Visibility: vis,
		Limit:      limit,
	})
	if err != nil {
		return nil, err
	}
	terms := strings.Fields(strings.ToLower(query))
	end := min(limit, len(scored))
	hits := make([]SearchHit, 0, end)
	for _, item := range scored[:end] {
		sum := ws.buildNoteSummary(item.note)
		hits = append(hits, SearchHit{
			ID:              sum.ID,
			ShortID:         sum.ShortID,
			Title:           sum.Title,
			Excerpt:         sum.Excerpt,
			Snippet:         buildSearchSnippet(item.note.PlainText, sum.Excerpt, terms),
			FolderID:        sum.FolderID,
			FolderPath:      sum.FolderPath,
			DatabaseID:      sum.DatabaseID,
			Tags:            sum.Tags,
			UpdatedAt:       sum.UpdatedAt,
			HiddenAt:        sum.HiddenAt,
			Hidden:          sum.Hidden,
			EffectiveHidden: sum.EffectiveHidden,
		})
	}
	return &SearchResult{Results: hits}, nil
}

type scoredNote struct {
	note  model.Note
	score int
}

func (s *Service) searchScored(ctx context.Context, in SearchNotesInput) (*workspaceSnapshot, []scoredNote, error) {
	searcher, hasFTS := s.store.(noteSearcher)
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	if scope == "" {
		if strings.TrimSpace(in.Folder) != "" {
			scope = "folder"
		} else {
			scope = "all"
		}
	}
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(in.Query)))

	// Fast path for selective FTS5/SQL queries: load only tiny schema tables (databases, folders,
	// property_definitions) first; if at least one term cannot match any tag label or folder path,
	// execute SearchNoteIDs first and load metadata strictly for the matched candidate IDs
	// (avoids scanning thousands of unrelated notes and property values on selective queries).
	var prefetchedFTSRows []db.NoteSearchRow
	var prefetchedTerms []string
	var hasPrefetchedFTS bool
	if hasFTS && len(terms) > 0 {
		if selStore, ok := s.store.(selectiveSearchStore); ok {
			dbs, folders, propDefs, sErr := selStore.LoadWorkspaceSchemaRaw(ctx)
			if sErr != nil {
				return nil, nil, sErr
			}
			schemaWS := buildWorkspaceSnapshot(dbs, folders, propDefs, nil, nil, nil, nil)
			var targetFolderSet map[string]bool
			if strings.TrimSpace(in.Folder) != "" {
				f, fErr := schemaWS.resolveFolderRef(in.Folder, false)
				if fErr != nil {
					return nil, nil, fErr
				}
				includeSub := true
				if in.IncludeSubfolders != nil {
					includeSub = *in.IncludeSubfolders
				}
				if includeSub {
					targetFolderSet = schemaWS.folderSubtreeSet(f.ID)
				} else {
					targetFolderSet = map[string]bool{f.ID: true}
				}
			}
			targetTagID := ""
			if strings.TrimSpace(in.Tag) != "" {
				targetTagID = schemaWS.resolveTagOptionID(in.Tag)
			}
			tagLabelLower := make(map[string]string, len(schemaWS.tagLabelByID))
			for id, lbl := range schemaWS.tagLabelByID {
				tagLabelLower[id] = strings.ToLower(lbl)
			}
			folderPathLower := make(map[string]string, len(schemaWS.folderPaths))
			for id, fp := range schemaWS.folderPaths {
				folderPathLower[id] = strings.ToLower(fp)
			}
			var mandatoryTerms []string
			for _, term := range terms {
				matchesMeta := false
				for _, lbl := range tagLabelLower {
					if strings.Contains(lbl, term) {
						matchesMeta = true
						break
					}
				}
				if !matchesMeta {
					for _, fp := range folderPathLower {
						if strings.Contains(fp, term) {
							matchesMeta = true
							break
						}
					}
				}
				if !matchesMeta {
					hasRawTag, tErr := selStore.HasTagPropertyValueSubstring(ctx, term)
					if tErr != nil {
						return nil, nil, tErr
					}
					if hasRawTag {
						matchesMeta = true
					}
				}
				if !matchesMeta {
					mandatoryTerms = append(mandatoryTerms, term)
				}
			}
			if len(mandatoryTerms) > 0 {
				rows, qErr := searcher.SearchNoteIDs(ctx, mandatoryTerms, true, 0)
				if qErr != nil {
					return nil, nil, qErr
				}
				if len(rows) == 0 {
					return schemaWS, nil, nil
				}
				if len(rows) <= 128 {
					ids := make([]string, len(rows))
					plainByID := make(map[string]string, len(rows))
					for i, r := range rows {
						ids[i] = r.ID
						plainByID[r.ID] = r.PlainText
					}
					candNotes, candVals, shortIDs, lErr := selStore.LoadNotesMetadataAndTagValsByIDs(ctx, ids)
					if lErr != nil {
						return nil, nil, lErr
					}
					miniWS := buildWorkspaceSnapshot(dbs, folders, propDefs, nil, candNotes, candVals, nil)
					miniWS.shortIDOverrides = shortIDs
					var scored []scoredNote
					for _, n := range candNotes {
						if !matchesScope(miniWS, n, scope, targetFolderSet) {
							continue
						}
						if scope != "trash" && !in.Visibility.Matches(miniWS.isNoteEffectiveHidden(n)) {
							continue
						}
						if targetTagID != "" && !noteHasTag(miniWS, n.ID, targetTagID) {
							continue
						}
						n.PlainText = plainByID[n.ID]
						titleLower := strings.ToLower(n.Title)
						bodyLower := strings.ToLower(n.PlainText)
						folderLower := ""
						if eff := miniWS.resolveNoteFolder(n.FolderID); eff != nil {
							folderLower = folderPathLower[*eff]
						}
						totalScore := 0
						matched := true
						for _, term := range terms {
							termScore := 0
							if strings.Contains(titleLower, term) {
								termScore += 10
							}
							for _, tid := range miniWS.noteTagIDs(n.ID) {
								lbl := tagLabelLower[tid]
								if lbl == "" {
									lbl = strings.ToLower(tid)
								}
								if strings.Contains(lbl, term) {
									termScore += 6
									break
								}
							}
							if folderLower != "" && strings.Contains(folderLower, term) {
								termScore += 4
							}
							if strings.Contains(bodyLower, term) {
								termScore += 3
							}
							if termScore == 0 {
								matched = false
								break
							}
							totalScore += termScore
						}
						if matched {
							scored = append(scored, scoredNote{note: n, score: totalScore})
						}
					}
					sort.Slice(scored, func(i, j int) bool {
						if scored[i].score != scored[j].score {
							return scored[i].score > scored[j].score
						}
						if scored[i].note.UpdatedAt != scored[j].note.UpdatedAt {
							return scored[i].note.UpdatedAt > scored[j].note.UpdatedAt
						}
						return scored[i].note.ID > scored[j].note.ID
					})
					return miniWS, scored, nil
				}
				prefetchedFTSRows = rows
				prefetchedTerms = mandatoryTerms
				hasPrefetchedFTS = true
			}
		}
	}

	var (
		ws  *workspaceSnapshot
		err error
	)
	if hasFTS {
		ws, err = s.loadWorkspaceMetadata(ctx)
	} else {
		ws, err = s.loadWorkspace(ctx)
	}
	if err != nil {
		return nil, nil, err
	}

	var targetFolderSet map[string]bool
	if strings.TrimSpace(in.Folder) != "" {
		f, err := ws.resolveFolderRef(in.Folder, false)
		if err != nil {
			return nil, nil, err
		}
		includeSub := true
		if in.IncludeSubfolders != nil {
			includeSub = *in.IncludeSubfolders
		}
		if includeSub {
			targetFolderSet = ws.folderSubtreeSet(f.ID)
		} else {
			targetFolderSet = map[string]bool{f.ID: true}
		}
	}

	targetTagID := ""
	if strings.TrimSpace(in.Tag) != "" {
		targetTagID = ws.resolveTagOptionID(in.Tag)
	}

	if len(terms) == 0 {
		return ws, nil, nil
	}

	tagLabelLower := make(map[string]string, len(ws.tagLabelByID))
	for id, lbl := range ws.tagLabelByID {
		tagLabelLower[id] = strings.ToLower(lbl)
	}
	folderPathLower := make(map[string]string, len(ws.folderPaths))
	for id, fp := range ws.folderPaths {
		folderPathLower[id] = strings.ToLower(fp)
	}
	noteMatchesTagTerm := func(noteID, term string) bool {
		for _, tid := range ws.noteTagIDs(noteID) {
			lbl := tagLabelLower[tid]
			if lbl == "" {
				lbl = strings.ToLower(tid)
			}
			if strings.Contains(lbl, term) {
				return true
			}
		}
		return false
	}
	noteFolderLower := func(n model.Note) string {
		if eff := ws.resolveNoteFolder(n.FolderID); eff != nil {
			return folderPathLower[*eff]
		}
		return ""
	}
	scoreCandidate := func(n model.Note) (int, bool) {
		titleLower := strings.ToLower(n.Title)
		bodyLower := strings.ToLower(n.PlainText)
		folderLower := noteFolderLower(n)
		totalScore := 0
		for _, term := range terms {
			termScore := 0
			if strings.Contains(titleLower, term) {
				termScore += 10
			}
			if noteMatchesTagTerm(n.ID, term) {
				termScore += 6
			}
			if folderLower != "" && strings.Contains(folderLower, term) {
				termScore += 4
			}
			if strings.Contains(bodyLower, term) {
				termScore += 3
			}
			if termScore == 0 {
				return 0, false
			}
			totalScore += termScore
		}
		return totalScore, true
	}

	var scored []scoredNote
	if !hasFTS {
		for _, n := range ws.notes {
			if !matchesScope(ws, n, scope, targetFolderSet) {
				continue
			}
			if scope != "trash" && !in.Visibility.Matches(ws.isNoteEffectiveHidden(n)) {
				continue
			}
			if targetTagID != "" && !noteHasTag(ws, n.ID, targetTagID) {
				continue
			}
			if totalScore, ok := scoreCandidate(n); ok {
				scored = append(scored, scoredNote{note: n, score: totalScore})
			}
		}
	} else {
		scoped := make([]model.Note, 0)
		scopedByID := make(map[string]model.Note)
		for _, n := range ws.notes {
			if !matchesScope(ws, n, scope, targetFolderSet) {
				continue
			}
			if scope != "trash" && !in.Visibility.Matches(ws.isNoteEffectiveHidden(n)) {
				continue
			}
			if targetTagID != "" && !noteHasTag(ws, n.ID, targetTagID) {
				continue
			}
			scoped = append(scoped, n)
			scopedByID[n.ID] = n
		}
		if len(scoped) == 0 {
			return ws, nil, nil
		}

		// Determine which terms cannot match via any tag label or folder path.
		// Those terms MUST match title or plain_text, so SQLite FTS5/SQL can filter them directly.
		var mandatoryTerms []string
		for _, term := range terms {
			matchesMeta := false
			for _, lbl := range tagLabelLower {
				if strings.Contains(lbl, term) {
					matchesMeta = true
					break
				}
			}
			if !matchesMeta {
				for _, fp := range folderPathLower {
					if strings.Contains(fp, term) {
						matchesMeta = true
						break
					}
				}
			}
			if !matchesMeta {
				// Also check raw uncatalogued / empty-label tag IDs on scoped notes.
				for _, n := range scoped {
					for _, tid := range ws.noteTagIDs(n.ID) {
						if lbl, known := tagLabelLower[tid]; (!known || lbl == "") && strings.Contains(strings.ToLower(tid), term) {
							matchesMeta = true
							break
						}
					}
					if matchesMeta {
						break
					}
				}
			}
			if !matchesMeta {
				mandatoryTerms = append(mandatoryTerms, term)
			}
		}

		// Pass includeDeleted=true so FTS5 skips INNER JOIN notes PK lookups;
		// scopedByID already enforces exact scope/trash/visibility filtering in O(1).
		if len(mandatoryTerms) > 0 {
			rows := prefetchedFTSRows
			if !hasPrefetchedFTS || !slices.Equal(prefetchedTerms, mandatoryTerms) {
				var qErr error
				rows, qErr = searcher.SearchNoteIDs(ctx, mandatoryTerms, true, 0)
				if qErr != nil {
					return nil, nil, qErr
				}
			}
			for _, r := range rows {
				n, ok := scopedByID[r.ID]
				if !ok {
					continue
				}
				n.PlainText = r.PlainText
				if totalScore, matched := scoreCandidate(n); matched {
					scored = append(scored, scoredNote{note: n, score: totalScore})
				}
			}
		} else {
			// Every query term matches at least one tag or folder path:
			// collect per-term text matches via FTS5/SQL, union with tag/folder matches per term,
			// intersect across terms, and fetch plain_text only for final tag/folder-only hits.
			textSets := make([]map[string]struct{}, len(terms))
			plainByID := make(map[string]string)
			for i, term := range terms {
				rows, err := searcher.SearchNoteIDs(ctx, []string{term}, true, 0)
				if err != nil {
					return nil, nil, err
				}
				set := make(map[string]struct{}, len(rows))
				for _, r := range rows {
					if _, inScope := scopedByID[r.ID]; !inScope {
						continue
					}
					set[r.ID] = struct{}{}
					plainByID[r.ID] = r.PlainText
				}
				textSets[i] = set
			}

			var candidates []model.Note
			var missingPT []string
			for _, n := range scoped {
				folderLower := noteFolderLower(n)
				allOK := true
				for i, term := range terms {
					if _, ok := textSets[i][n.ID]; ok {
						continue
					}
					if noteMatchesTagTerm(n.ID, term) {
						continue
					}
					if folderLower != "" && strings.Contains(folderLower, term) {
						continue
					}
					allOK = false
					break
				}
				if !allOK {
					continue
				}
				candidates = append(candidates, n)
				if _, hasPT := plainByID[n.ID]; !hasPT {
					missingPT = append(missingPT, n.ID)
				}
			}
			if len(missingPT) > 0 {
				extraPT, err := searcher.GetNotesPlainText(ctx, missingPT)
				if err != nil {
					return nil, nil, err
				}
				for id, pt := range extraPT {
					plainByID[id] = pt
				}
			}
			for _, n := range candidates {
				n.PlainText = plainByID[n.ID]
				if totalScore, matched := scoreCandidate(n); matched {
					scored = append(scored, scoredNote{note: n, score: totalScore})
				}
			}
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if scored[i].note.UpdatedAt != scored[j].note.UpdatedAt {
			return scored[i].note.UpdatedAt > scored[j].note.UpdatedAt
		}
		return scored[i].note.ID > scored[j].note.ID
	})
	return ws, scored, nil
}

func findEarliestTermBytePos(text string, lowerTerms []string) int {
	if text == "" || len(lowerTerms) == 0 {
		return -1
	}
	maxTermBytes := 0
	for _, t := range lowerTerms {
		if len(t) > maxTermBytes {
			maxTermBytes = len(t)
		}
	}
	if maxTermBytes == 0 {
		return -1
	}
	// Scan in bounded UTF-8-aligned chunks so matches near the start of large notes never lowercase the full body.
	const chunkTarget = 16 * 1024
	overlap := maxTermBytes*4 + 8
	var asciiBuf []byte

	for start := 0; start < len(text); {
		end := min(start+chunkTarget, len(text))
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end++
		}
		chunk := text[start:end]
		isASCII := true
		for i := 0; i < len(chunk); i++ {
			if chunk[i] >= utf8.RuneSelf {
				isASCII = false
				break
			}
		}

		bestInChunk := -1
		if isASCII {
			if cap(asciiBuf) < len(chunk) {
				asciiBuf = make([]byte, len(chunk))
			} else {
				asciiBuf = asciiBuf[:len(chunk)]
			}
			for i := 0; i < len(chunk); i++ {
				c := chunk[i]
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				asciiBuf[i] = c
			}
			lowerStr := string(asciiBuf)
			for _, term := range lowerTerms {
				if term == "" {
					continue
				}
				if idx := strings.Index(lowerStr, term); idx >= 0 {
					if bestInChunk == -1 || idx < bestInChunk {
						bestInChunk = idx
					}
				}
			}
			if bestInChunk >= 0 {
				return start + bestInChunk
			}
		} else {
			lowerChunk := strings.ToLower(chunk)
			lowerIdx := -1
			for _, term := range lowerTerms {
				if term == "" {
					continue
				}
				if idx := strings.Index(lowerChunk, term); idx >= 0 {
					if lowerIdx == -1 || idx < lowerIdx {
						lowerIdx = idx
					}
				}
			}
			if lowerIdx >= 0 {
				// Map lowerChunk byte offset back to raw chunk byte offset safely across multi-byte/case-expanding runes.
				rawPos, lowPos := 0, 0
				for rawPos < len(chunk) && lowPos < lowerIdx {
					r, sz := utf8.DecodeRuneInString(chunk[rawPos:])
					rawPos += sz
					if r < utf8.RuneSelf {
						lowPos++
					} else {
						lowPos += len(strings.ToLower(string(r)))
					}
				}
				return start + rawPos
			}
		}

		if end >= len(text) {
			break
		}
		nextStart := end - overlap
		if nextStart <= start {
			nextStart = end
		}
		for nextStart < end && !utf8.RuneStart(text[nextStart]) {
			nextStart++
		}
		start = nextStart
	}
	return -1
}

func hasNonSpaceBefore(s string, pos int) bool {
	for pos > 0 {
		r, sz := utf8.DecodeLastRuneInString(s[:pos])
		pos -= sz
		if !unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func hasNonSpaceAfter(s string, pos int) bool {
	for pos < len(s) {
		r, sz := utf8.DecodeRuneInString(s[pos:])
		pos += sz
		if !unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func buildSearchSnippet(plainText, excerpt string, terms []string) string {
	matchIdx := findEarliestTermBytePos(plainText, terms)
	if matchIdx < 0 {
		return excerpt
	}

	const (
		beforeRunesLimit = 40
		afterRunesLimit  = 100
	)

	// Walk backward from matchIdx collecting up to 40 whitespace-collapsed runes (trimming leading document whitespace).
	beforeRev := make([]rune, 0, beforeRunesLimit)
	pendingSpace := false
	hasMoreBefore := false
	pos := matchIdx
	for pos > 0 {
		r, sz := utf8.DecodeLastRuneInString(plainText[:pos])
		pos -= sz
		if unicode.IsSpace(r) {
			pendingSpace = true
			continue
		}
		if pendingSpace {
			beforeRev = append(beforeRev, ' ')
			pendingSpace = false
			if len(beforeRev) >= beforeRunesLimit {
				hasMoreBefore = true
				break
			}
		}
		beforeRev = append(beforeRev, r)
		if len(beforeRev) >= beforeRunesLimit {
			hasMoreBefore = hasNonSpaceBefore(plainText, pos)
			break
		}
	}

	// Walk forward from matchIdx collecting up to 100 whitespace-collapsed runes (trimming trailing document whitespace).
	after := make([]rune, 0, afterRunesLimit)
	pendingSpace = false
	hasMoreAfter := false
	pos = matchIdx
	for pos < len(plainText) {
		r, sz := utf8.DecodeRuneInString(plainText[pos:])
		pos += sz
		if unicode.IsSpace(r) {
			if len(after) > 0 {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			after = append(after, ' ')
			pendingSpace = false
			if len(after) >= afterRunesLimit {
				hasMoreAfter = true
				break
			}
		}
		after = append(after, r)
		if len(after) >= afterRunesLimit {
			hasMoreAfter = hasNonSpaceAfter(plainText, pos)
			break
		}
	}

	if len(beforeRev) == 0 && len(after) == 0 {
		return excerpt
	}

	var sb strings.Builder
	sb.Grow((len(beforeRev)+len(after))*3 + 6)
	if hasMoreBefore {
		sb.WriteString("…")
	}
	for i := len(beforeRev) - 1; i >= 0; i-- {
		sb.WriteRune(beforeRev[i])
	}
	for _, r := range after {
		sb.WriteRune(r)
	}
	if hasMoreAfter {
		sb.WriteString("…")
	}
	return sb.String()
}

// GetNote fetches one full NoteDetail by exact UUID or unique short prefix.
func (s *Service) GetNote(ctx context.Context, idOrPrefix string) (*NoteDetail, error) {
	return s.getNoteOpts(ctx, idOrPrefix, false)
}

// GetNoteSkipMarkdown loads a note without rendering GFM Markdown or extracting BlobHashes
// (used by desktop editor paths that consume ContentJSON directly).
func (s *Service) GetNoteSkipMarkdown(ctx context.Context, idOrPrefix string) (*NoteDetail, error) {
	return s.getNoteOpts(ctx, idOrPrefix, true)
}

func (s *Service) getNoteOpts(ctx context.Context, idOrPrefix string, skipMarkdown bool) (*NoteDetail, error) {
	trimmed := strings.TrimSpace(idOrPrefix)
	if trimmed != "" {
		if loader, ok := s.store.(singleNoteContextLoader); ok {
			snc, err := loader.LoadSingleNoteContext(ctx, trimmed)
			if err != nil {
				return nil, err
			}
			if snc != nil {
				hasNoteLink := bytes.Contains(snc.Note.ContentJSON, []byte(`"noteLink"`))
				notes := make([]model.Note, 0, 1+len(snc.LinkedNotes))
				notes = append(notes, snc.Note)
				notes = append(notes, snc.LinkedNotes...)
				canUseFastPath := true
				if hasNoteLink {
					extracted := tiptap.ExtractNoteLinks(snc.Note.ContentJSON)
					if len(extracted) > 0 {
						known := make(map[string]struct{}, len(notes))
						for _, ln := range notes {
							known[ln.ID] = struct{}{}
						}
						var missingIDs []string
						for _, link := range extracted {
							if link.TargetID == "" {
								continue
							}
							if _, exists := known[link.TargetID]; !exists {
								known[link.TargetID] = struct{}{}
								missingIDs = append(missingIDs, link.TargetID)
							}
						}
						if len(missingIDs) > 0 {
							if selStore, ok := s.store.(selectiveSearchStore); ok {
								extra, _, _, lErr := selStore.LoadNotesMetadataAndTagValsByIDs(ctx, missingIDs)
								if lErr != nil {
									return nil, lErr
								}
								notes = append(notes, extra...)
							} else {
								canUseFastPath = false
							}
						}
					}
				}
				if canUseFastPath {
					ws := buildWorkspaceSnapshot(snc.Databases, snc.Folders, snc.PropertyDefs, nil, notes, snc.PropVals, nil)
					detail := ws.buildNoteDetailOpts(snc.Note, nil, skipMarkdown, skipMarkdown)
					detail.ShortID = snc.ShortID
					if len(snc.Backlinks) > 0 || len(snc.Outlinks) > 0 || hasNoteLink {
						linksRes := buildNoteLinksResultWithKnownLinks(ws, snc.Note, VisibilityAll, snc.Backlinks, snc.Outlinks)
						detail.Backlinks = linksRes.Backlinks
						detail.Outlinks = linksRes.Outlinks
					}
					return detail, nil
				}
			}
		}
	}
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	noteMeta, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, err
	}
	fullNote, err := s.store.GetNote(ctx, noteMeta.ID)
	if err != nil {
		return nil, err
	}
	if fullNote == nil {
		return nil, fmt.Errorf("%w: note %q", ErrNotFound, idOrPrefix)
	}
	detail := ws.buildNoteDetailOpts(*fullNote, nil, skipMarkdown, skipMarkdown)
	linksRes, err := s.buildNoteLinksResult(ctx, ws, *fullNote)
	if err != nil {
		return nil, err
	}
	detail.Backlinks = linksRes.Backlinks
	detail.Outlinks = linksRes.Outlinks
	return detail, nil
}

// ListFolders returns active folders (or all folders when includeDeleted is true).
func (s *Service) ListFolders(ctx context.Context, includeDeleted bool) ([]FolderInfo, error) {
	return s.ListFoldersWithVisibility(ctx, includeDeleted, VisibilityAll)
}

// ListFoldersWithVisibility returns folders filtered by includeDeleted and visibility.
func (s *Service) ListFoldersWithVisibility(ctx context.Context, includeDeleted bool, vis VisibilityFilter) ([]FolderInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	return ws.buildFolderInfosWithVisibility(includeDeleted, vis), nil
}

// ListTags returns all active global tags with note counts.
func (s *Service) ListTags(ctx context.Context) ([]TagInfo, error) {
	return s.ListTagsWithVisibility(ctx, VisibilityAll)
}

// ListTagsWithVisibility returns active global tags with counts filtered by visibility.
func (s *Service) ListTagsWithVisibility(ctx context.Context, vis VisibilityFilter) ([]TagInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	return ws.buildTagsWithVisibility(vis), nil
}

// DeleteTagResult describes a deleted workspace tag and every note it was removed from,
// allowing callers (such as desktop ToastUndo) to restore the exact prior state in one click.
type DeleteTagResult struct {
	TagID           string   `json:"tagId"`
	Label           string   `json:"label"`
	Color           string   `json:"color"`
	AffectedNoteIDs []string `json:"affectedNoteIds"`
}

// RenameTagResult describes a renamed workspace tag and its affected notes.
type RenameTagResult struct {
	OldTagID        string   `json:"oldTagId"`
	OldLabel        string   `json:"oldLabel"`
	OldColor        string   `json:"oldColor"`
	NewTagID        string   `json:"newTagId"`
	NewLabel        string   `json:"newLabel"`
	AffectedNoteIDs []string `json:"affectedNoteIds"`
}

// DeleteTag removes a workspace tag option from the built-in Tags property and strips it
// from all notes that reference it in a single atomic transaction.
func (s *Service) DeleteTag(ctx context.Context, tag string) (*DeleteTagResult, error) {
	clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
	if clean == "" {
		return nil, &BadRequestError{Message: "tag cannot be empty"}
	}
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	optID := ws.resolveTagOptionID(clean)
	label := clean
	color := ""
	if opt, ok := ws.tagOptions[optID]; ok {
		if strings.TrimSpace(opt.Label) != "" {
			label = opt.Label
		}
		color = opt.Color
	}

	matchSet := map[string]struct{}{
		clean: {},
		optID: {},
		label: {},
	}
	var affected []string
	seenNote := make(map[string]struct{})
	for _, n := range ws.notes {
		if n.DeletedAt != nil {
			continue
		}
		for _, id := range ws.noteTagIDs(n.ID) {
			if _, hit := matchSet[id]; hit {
				if _, dup := seenNote[n.ID]; !dup {
					seenNote[n.ID] = struct{}{}
					affected = append(affected, n.ID)
				}
				break
			}
		}
	}

	nowMs := s.nowMs()
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		def, err := tx.GetPropertyDef(ctx, model.SysPropTagsID)
		if err != nil {
			return err
		}
		if def != nil {
			cfg := parsePropertyConfig(def.ConfigJSON)
			removedOpt := false
			if cfg.Options != nil {
				if _, exists := cfg.Options[optID]; exists {
					delete(cfg.Options, optID)
					removedOpt = true
				}
				for id, o := range cfg.Options {
					if strings.EqualFold(strings.TrimSpace(o.Label), clean) {
						delete(cfg.Options, id)
						removedOpt = true
					}
				}
			}
			if removedOpt {
				rawCfg, err := json.Marshal(cfg)
				if err != nil {
					return err
				}
				def.ConfigJSON = string(rawCfg)
				def.UpdatedAt = nowMs
				if err := tx.UpsertPropertyDef(ctx, *def); err != nil {
					return err
				}
			}
		}

		for _, nid := range affected {
			if err := mutateNoteTagsTx(ctx, tx, nid, nil, []string{optID, label, clean}, nowMs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.publish("property", model.SysPropTagsID, "update")
	for _, nid := range affected {
		s.publish("note", nid, "update")
	}
	return &DeleteTagResult{
		TagID:           optID,
		Label:           label,
		Color:           color,
		AffectedNoteIDs: affected,
	}, nil
}

// RestoreTag re-creates a deleted workspace tag option (preserving its color when provided)
// and re-attaches it to every note in noteIDs in a single atomic transaction.
func (s *Service) RestoreTag(ctx context.Context, label, color string, noteIDs []string) error {
	clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(label), "#"))
	if clean == "" {
		return &BadRequestError{Message: "tag label cannot be empty"}
	}
	nowMs := s.nowMs()
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		ids, err := ensureTagOptionsTx(ctx, tx, []string{clean}, nowMs)
		if err != nil {
			return err
		}
		if len(ids) > 0 && strings.TrimSpace(color) != "" {
			if def, err := tx.GetPropertyDef(ctx, model.SysPropTagsID); err == nil && def != nil {
				cfg := parsePropertyConfig(def.ConfigJSON)
				if opt, ok := cfg.Options[ids[0]]; ok && opt.Color != color {
					opt.Color = color
					cfg.Options[ids[0]] = opt
					if rawCfg, mErr := json.Marshal(cfg); mErr == nil {
						def.ConfigJSON = string(rawCfg)
						def.UpdatedAt = nowMs
						_ = tx.UpsertPropertyDef(ctx, *def)
					}
				}
			}
		}
		for _, nid := range noteIDs {
			if strings.TrimSpace(nid) == "" {
				continue
			}
			if err := mutateNoteTagsTx(ctx, tx, nid, []string{clean}, nil, nowMs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish("property", model.SysPropTagsID, "update")
	for _, nid := range noteIDs {
		if strings.TrimSpace(nid) != "" {
			s.publish("note", nid, "update")
		}
	}
	return nil
}

// RenameTag renames a workspace tag across the built-in Tags property and every note carrying it,
// merging cleanly when the target tag name already exists.
func (s *Service) RenameTag(ctx context.Context, oldTag, newTag string) (*RenameTagResult, error) {
	oldClean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(oldTag), "#"))
	newClean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(newTag), "#"))
	if oldClean == "" || newClean == "" {
		return nil, &BadRequestError{Message: "tag name cannot be empty"}
	}
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	oldOptID := ws.resolveTagOptionID(oldClean)
	oldLabel := oldClean
	oldColor := ""
	if opt, ok := ws.tagOptions[oldOptID]; ok {
		if strings.TrimSpace(opt.Label) != "" {
			oldLabel = opt.Label
		}
		oldColor = opt.Color
	}

	newOptID, err := model.TagOptionID(newClean)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}

	matchSet := map[string]struct{}{
		oldClean: {},
		oldOptID: {},
		oldLabel: {},
	}
	var affected []string
	seenNote := make(map[string]struct{})
	for _, n := range ws.notes {
		if n.DeletedAt != nil {
			continue
		}
		for _, id := range ws.noteTagIDs(n.ID) {
			if _, hit := matchSet[id]; hit {
				if _, dup := seenNote[n.ID]; !dup {
					seenNote[n.ID] = struct{}{}
					affected = append(affected, n.ID)
				}
				break
			}
		}
	}

	nowMs := s.nowMs()
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if oldOptID == newOptID {
			// Case-only label update (e.g. "design" -> "Design")
			def, err := tx.GetPropertyDef(ctx, model.SysPropTagsID)
			if err != nil {
				return err
			}
			if def != nil {
				cfg := parsePropertyConfig(def.ConfigJSON)
				if opt, ok := cfg.Options[oldOptID]; ok {
					opt.Label = newClean
					cfg.Options[oldOptID] = opt
					rawCfg, mErr := json.Marshal(cfg)
					if mErr != nil {
						return mErr
					}
					def.ConfigJSON = string(rawCfg)
					def.UpdatedAt = nowMs
					return tx.UpsertPropertyDef(ctx, *def)
				}
			}
			return nil
		}

		// Ensure new tag option exists (inheriting old color if newly created).
		if _, err := ensureTagOptionsTx(ctx, tx, []string{newClean}, nowMs); err != nil {
			return err
		}
		def, err := tx.GetPropertyDef(ctx, model.SysPropTagsID)
		if err != nil {
			return err
		}
		if def != nil {
			cfg := parsePropertyConfig(def.ConfigJSON)
			if cfg.Options != nil {
				if oldColor != "" {
					if opt, ok := cfg.Options[newOptID]; ok {
						// Preserve old color when target tag wasn't already defined in snapshot.
						if _, existed := ws.tagOptions[newOptID]; !existed {
							opt.Color = oldColor
							cfg.Options[newOptID] = opt
						}
					}
				}
				delete(cfg.Options, oldOptID)
				rawCfg, mErr := json.Marshal(cfg)
				if mErr != nil {
					return mErr
				}
				def.ConfigJSON = string(rawCfg)
				def.UpdatedAt = nowMs
				if err := tx.UpsertPropertyDef(ctx, *def); err != nil {
					return err
				}
			}
		}

		for _, nid := range affected {
			if err := mutateNoteTagsTx(ctx, tx, nid, []string{newClean}, []string{oldOptID, oldLabel, oldClean}, nowMs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.publish("property", model.SysPropTagsID, "update")
	for _, nid := range affected {
		s.publish("note", nid, "update")
	}
	return &RenameTagResult{
		OldTagID:        oldOptID,
		OldLabel:        oldLabel,
		OldColor:        oldColor,
		NewTagID:        newOptID,
		NewLabel:        newClean,
		AffectedNoteIDs: affected,
	}, nil
}

// --- Write Operations: Notes ---

func (s *Service) newLazyFolderResolver(ctx context.Context) (ensureFolders func() ([]model.Folder, error), resolveRef func(ref string) (*model.Folder, error), snapshot func() ([]model.Folder, bool)) {
	var (
		folders []model.Folder
		loaded  bool
		ws      *workspaceSnapshot
	)
	ensureFolders = func() ([]model.Folder, error) {
		if loaded {
			return folders, nil
		}
		list, err := s.store.ListFolders(ctx)
		if err != nil {
			return nil, err
		}
		folders = list
		loaded = true
		return folders, nil
	}
	resolveRef = func(ref string) (*model.Folder, error) {
		list, err := ensureFolders()
		if err != nil {
			return nil, err
		}
		if ws == nil {
			ws = buildWorkspaceSnapshot(nil, list, nil, nil, nil, nil, nil)
		}
		return ws.resolveFolderRef(ref, false)
	}
	snapshot = func() ([]model.Folder, bool) {
		return folders, loaded
	}
	return ensureFolders, resolveRef, snapshot
}

// CreateNote creates a new note with native Tiptap JSON content, explicit tag assignment,
// mutual-exclusion placement validation, and SSE broadcast.
func (s *Service) CreateNote(ctx context.Context, in CreateNoteInput) (*NoteDetail, error) {
	ensureFolders, resolveFolderRef, folderSnap := s.newLazyFolderResolver(ctx)
	var (
		folderID   *string
		databaseID *string
		err        error
	)

	if in.FolderID != nil && strings.TrimSpace(*in.FolderID) != "" {
		f, err := resolveFolderRef(*in.FolderID)
		if err != nil {
			return nil, err
		}
		id := f.ID
		folderID = &id
	} else if strings.TrimSpace(in.Folder) != "" {
		f, err := resolveFolderRef(in.Folder)
		if err != nil {
			return nil, err
		}
		id := f.ID
		folderID = &id
	}

	if in.DatabaseID != nil && strings.TrimSpace(*in.DatabaseID) != "" {
		id := strings.TrimSpace(*in.DatabaseID)
		databaseID = &id
	} else if in.Database {
		id := model.SysDefaultDatabaseID
		databaseID = &id
	}

	if folderID != nil && databaseID != nil {
		return nil, &BadRequestError{Message: "folder_id and database_id are mutually exclusive"}
	}

	var docJSON []byte
	if len(in.ContentJSON) > 0 && string(in.ContentJSON) != "null" {
		docJSON, err = tiptap.NormalizeDocJSON(in.ContentJSON)
		if err != nil {
			return nil, &BadRequestError{Message: err.Error()}
		}
	} else if in.Content != "" {
		docJSON = tiptap.MarkdownToDocBytes(in.Content)
	} else {
		docJSON = tiptap.EmptyDocBytes()
	}

	nowMs := s.nowMs()
	explicitID := strings.TrimSpace(in.ID)
	noteID := explicitID
	if noteID == "" {
		noteID = model.NewUUIDv7()
	}

	resolvedDoc, noteLinks, extracted, linkedNotes, _, hasUnresolved, err := s.resolveTargetedNoteLinks(ctx, noteID, folderID, databaseID, docJSON, ensureFolders, nowMs)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	docJSON = resolvedDoc

	plainText, excerpt, coverBlobHash, blobHashes := tiptap.ExtractProjection(docJSON)
	hasBlobs := true
	mergedTags := MergeTagLists(in.Tags)

	var hiddenAt *int64
	if bool(in.Hidden) {
		ts := nowMs
		hiddenAt = &ts
	}
	var (
		inboxState          string
		inboxEnteredAt      *int64
		inboxStageChangedAt *int64
	)
	if databaseID == nil && folderID != nil && *folderID == model.SysFolderInboxID {
		inboxState = model.InboxStateActive
		t1 := nowMs
		t2 := nowMs
		inboxEnteredAt = &t1
		inboxStageChangedAt = &t2
	}
	note := model.Note{
		ID:                  noteID,
		FolderID:            folderID,
		DatabaseID:          databaseID,
		Title:               strings.TrimSpace(in.Title),
		ContentJSON:         json.RawMessage(docJSON),
		PlainText:           plainText,
		Excerpt:             excerpt,
		CoverBlobHash:       coverBlobHash,
		Pinned:              in.Pinned,
		InboxState:          inboxState,
		InboxEnteredAt:      inboxEnteredAt,
		InboxStageChangedAt: inboxStageChangedAt,
		CreatedAt:           nowMs,
		UpdatedAt:           nowMs,
		HiddenAt:            hiddenAt,
		DeletedAt:           nil,
	}
	ensureDefaultDB := databaseID != nil && *databaseID == model.SysDefaultDatabaseID

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if ensureDefaultDB {
			if err := ensureDefaultDatabaseTx(ctx, tx, nowMs, EnableDatabaseInput{}); err != nil {
				return err
			}
		}
		if err := upsertNoteWithKnownLinkFlag(ctx, tx, note, hasUnresolved); err != nil {
			return err
		}
		if explicitID != "" || len(noteLinks) > 0 {
			if err := tx.ReplaceNoteLinks(ctx, noteID, noteLinks); err != nil {
				return err
			}
		}

		if len(mergedTags) > 0 {
			if err := setNoteTagsTx(ctx, tx, noteID, mergedTags, nowMs); err != nil {
				return err
			}
		}

		if len(in.Properties) > 0 {
			if err := applyPropertiesMapTx(ctx, tx, noteID, in.Properties, nowMs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	resolvedCount := 0
	if strings.TrimSpace(in.Title) != "" || strings.TrimSpace(plainText) != "" {
		resolvedCount, _ = s.ResolvePendingLinksForNote(ctx, noteID)
	}

	s.publish("note", noteID, "upsert")
	folders, foldersLoaded := folderSnap()
	loadProps := len(mergedTags) > 0 || len(in.Properties) > 0 || explicitID != ""
	loadBacklinks := resolvedCount > 0 || explicitID != ""
	return s.finalizeTargetedNoteDetail(ctx, note, noteLinks, extracted, linkedNotes, folders, foldersLoaded, blobHashes, hasBlobs, resolvedCount > 0, loadProps, loadBacklinks, false)
}

func (s *Service) createNoteWithWS(ctx context.Context, ws *workspaceSnapshot, in CreateNoteInput, resolvePending bool, skipMarkdown bool) (*NoteDetail, error) {
	var (
		folderID   *string
		databaseID *string
		err        error
	)

	if in.FolderID != nil && strings.TrimSpace(*in.FolderID) != "" {
		f, err := ws.resolveFolderRef(*in.FolderID, false)
		if err != nil {
			return nil, err
		}
		id := f.ID
		folderID = &id
	} else if strings.TrimSpace(in.Folder) != "" {
		f, err := ws.resolveFolderRef(in.Folder, false)
		if err != nil {
			return nil, err
		}
		id := f.ID
		folderID = &id
	}

	if in.DatabaseID != nil && strings.TrimSpace(*in.DatabaseID) != "" {
		id := strings.TrimSpace(*in.DatabaseID)
		databaseID = &id
	} else if in.Database {
		id := model.SysDefaultDatabaseID
		databaseID = &id
	}

	if folderID != nil && databaseID != nil {
		return nil, &BadRequestError{Message: "folder_id and database_id are mutually exclusive"}
	}

	var docJSON []byte
	if len(in.ContentJSON) > 0 && string(in.ContentJSON) != "null" {
		docJSON, err = tiptap.NormalizeDocJSON(in.ContentJSON)
		if err != nil {
			return nil, &BadRequestError{Message: err.Error()}
		}
	} else if in.Content != "" {
		docJSON = tiptap.MarkdownToDocBytes(in.Content)
	} else {
		docJSON = tiptap.EmptyDocBytes()
	}

	nowMs := s.nowMs()
	noteID := strings.TrimSpace(in.ID)
	if noteID == "" {
		noteID = model.NewUUIDv7()
	}

	resolvedDoc, noteLinks, _, _, hasUnresolved, err := ws.resolveAndBuildNoteLinksWithFlag(noteID, folderID, databaseID, docJSON, nowMs)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	docJSON = resolvedDoc

	plainText, excerpt, coverBlobHash, blobHashes := tiptap.ExtractProjection(docJSON)
	hasBlobs := true
	mergedTags := MergeTagLists(in.Tags)

	var hiddenAt *int64
	if bool(in.Hidden) {
		ts := nowMs
		hiddenAt = &ts
	}
	var (
		inboxState          string
		inboxEnteredAt      *int64
		inboxStageChangedAt *int64
	)
	if databaseID == nil && folderID != nil && *folderID == model.SysFolderInboxID {
		inboxState = model.InboxStateActive
		t1 := nowMs
		t2 := nowMs
		inboxEnteredAt = &t1
		inboxStageChangedAt = &t2
	}
	note := model.Note{
		ID:                  noteID,
		FolderID:            folderID,
		DatabaseID:          databaseID,
		Title:               strings.TrimSpace(in.Title),
		ContentJSON:         json.RawMessage(docJSON),
		PlainText:           plainText,
		Excerpt:             excerpt,
		CoverBlobHash:       coverBlobHash,
		Pinned:              in.Pinned,
		InboxState:          inboxState,
		InboxEnteredAt:      inboxEnteredAt,
		InboxStageChangedAt: inboxStageChangedAt,
		CreatedAt:           nowMs,
		UpdatedAt:           nowMs,
		HiddenAt:            hiddenAt,
		DeletedAt:           nil,
	}
	ensureDefaultDB := databaseID != nil && *databaseID == model.SysDefaultDatabaseID

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if ensureDefaultDB {
			if err := ensureDefaultDatabaseTx(ctx, tx, nowMs, EnableDatabaseInput{}); err != nil {
				return err
			}
		}
		if err := upsertNoteWithKnownLinkFlag(ctx, tx, note, hasUnresolved); err != nil {
			return err
		}
		if err := tx.ReplaceNoteLinks(ctx, noteID, noteLinks); err != nil {
			return err
		}

		if len(mergedTags) > 0 {
			if err := setNoteTagsTx(ctx, tx, noteID, mergedTags, nowMs); err != nil {
				return err
			}
		}

		if len(in.Properties) > 0 {
			if err := applyPropertiesMapTx(ctx, tx, noteID, in.Properties, nowMs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	resolvedCount := 0
	if resolvePending && (strings.TrimSpace(in.Title) != "" || strings.TrimSpace(plainText) != "") {
		resolvedCount, _ = s.ResolvePendingLinksForNote(ctx, noteID)
	}

	s.publish("note", noteID, "upsert")
	return s.finalizeNoteDetailInWS(ctx, ws, note, noteLinks, blobHashes, hasBlobs, resolvedCount > 0, len(mergedTags) > 0, len(mergedTags) > 0 || len(in.Properties) > 0, ensureDefaultDB, skipMarkdown)
}

// UpdateNote patches note fields (title, content_json, projections, pinned, placement, tags, properties).
func (s *Service) UpdateNote(ctx context.Context, idOrPrefix string, in UpdateNoteInput) (*NoteDetail, error) {
	trimmed := strings.TrimSpace(idOrPrefix)
	if trimmed == "" {
		return nil, &BadRequestError{Message: "note id is required"}
	}
	existing, err := s.store.GetNote(ctx, trimmed)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		ws, err := s.loadWorkspaceMetadata(ctx)
		if err != nil {
			return nil, err
		}
		return s.updateNoteWithWS(ctx, ws, idOrPrefix, in, true)
	}

	ensureFolders, resolveFolderRef, folderSnap := s.newLazyFolderResolver(ctx)
	updated := *existing
	nowMs := s.nowMs()
	var (
		blobHashes []string
		hasBlobs   bool
	)

	if in.Title != nil {
		updated.Title = strings.TrimSpace(*in.Title)
	}
	if in.Pinned != nil {
		updated.Pinned = *in.Pinned
	}
	if in.Hidden != nil {
		if bool(*in.Hidden) {
			if updated.HiddenAt == nil {
				ts := nowMs
				updated.HiddenAt = &ts
			}
		} else {
			updated.HiddenAt = nil
		}
	}
	if in.ContentJSON != nil {
		norm, err := tiptap.NormalizeDocJSON(*in.ContentJSON)
		if err != nil {
			return nil, &BadRequestError{Message: err.Error()}
		}
		updated.ContentJSON = json.RawMessage(norm)
		plainText, excerpt, coverHash, blobs := tiptap.ExtractProjection(norm)
		updated.PlainText = plainText
		updated.Excerpt = excerpt
		updated.CoverBlobHash = coverHash
		blobHashes = blobs
		hasBlobs = true
	} else if in.Content != nil {
		docJSON := tiptap.MarkdownToDocBytes(*in.Content)
		updated.ContentJSON = json.RawMessage(docJSON)
		plainText, excerpt, coverHash, blobs := tiptap.ExtractProjection(docJSON)
		updated.PlainText = plainText
		updated.Excerpt = excerpt
		updated.CoverBlobHash = coverHash
		blobHashes = blobs
		hasBlobs = true
	}
	if in.PlainText != nil {
		updated.PlainText = *in.PlainText
	}
	if in.Excerpt != nil {
		updated.Excerpt = *in.Excerpt
	}
	if in.CoverBlobHash != nil {
		updated.CoverBlobHash = strings.TrimSpace(*in.CoverBlobHash)
	}

	ensureDefaultDB := false
	placementRequested := in.SetPlacement || in.HasFolderID || in.HasDatabaseID || in.ToInbox || in.Folder != nil || in.ToDatabase
	if placementRequested {
		switch {
		case in.ToInbox:
			updated.FolderID = nil
			updated.DatabaseID = nil
		case in.ToDatabase:
			id := model.SysDefaultDatabaseID
			updated.FolderID = nil
			updated.DatabaseID = &id
			ensureDefaultDB = true
		case in.Folder != nil:
			if strings.TrimSpace(*in.Folder) == "" {
				updated.FolderID = nil
				updated.DatabaseID = nil
			} else {
				f, err := resolveFolderRef(*in.Folder)
				if err != nil {
					return nil, err
				}
				id := f.ID
				updated.FolderID = &id
				updated.DatabaseID = nil
			}
		default:
			newFolder := updated.FolderID
			newDB := updated.DatabaseID
			if in.SetPlacement {
				newFolder = nil
				newDB = nil
			}
			if in.HasFolderID {
				if in.FolderID == nil || strings.TrimSpace(*in.FolderID) == "" {
					newFolder = nil
				} else {
					f, err := resolveFolderRef(*in.FolderID)
					if err != nil {
						return nil, err
					}
					id := f.ID
					newFolder = &id
					if !in.HasDatabaseID {
						newDB = nil
					}
				}
			}
			if in.HasDatabaseID {
				if in.DatabaseID == nil || strings.TrimSpace(*in.DatabaseID) == "" {
					newDB = nil
				} else {
					id := strings.TrimSpace(*in.DatabaseID)
					newDB = &id
					if id == model.SysDefaultDatabaseID {
						ensureDefaultDB = true
					}
					if !in.HasFolderID {
						newFolder = nil
					}
				}
			}
			if newFolder != nil && newDB != nil {
				return nil, &BadRequestError{Message: "folder_id and database_id are mutually exclusive"}
			}
			updated.FolderID = newFolder
			updated.DatabaseID = newDB
		}
	}

	if nowMs <= existing.UpdatedAt {
		nowMs = existing.UpdatedAt + 1
	}
	updated.UpdatedAt = nowMs

	// Keep Inbox lifecycle metadata strictly synchronized with folder placement and edits.
	wasInInbox := existing.DatabaseID == nil && existing.FolderID != nil && *existing.FolderID == model.SysFolderInboxID
	isInInbox := updated.DatabaseID == nil && updated.FolderID != nil && *updated.FolderID == model.SysFolderInboxID
	switch {
	case !wasInInbox && isInInbox:
		updated.InboxState = model.InboxStateActive
		t1 := nowMs
		t2 := nowMs
		updated.InboxEnteredAt = &t1
		updated.InboxStageChangedAt = &t2
	case wasInInbox && !isInInbox:
		// Graduating out of Inbox permanently clears expiration timers.
		updated.InboxState = model.InboxStateNone
		updated.InboxEnteredAt = nil
		updated.InboxStageChangedAt = nil
	case wasInInbox && isInInbox:
		if updated.InboxState == "" {
			updated.InboxState = model.InboxStateActive
		}
		if updated.InboxEnteredAt == nil {
			t := updated.CreatedAt
			if t <= 0 {
				t = nowMs
			}
			updated.InboxEnteredAt = &t
		}
		editedBodyOrTitle := in.Title != nil || in.Content != nil || in.ContentJSON != nil
		if editedBodyOrTitle {
			if pol, polErr := s.GetInboxPolicy(ctx); polErr == nil && pol.ResetTimerOnEdit {
				updated.InboxState = model.InboxStateActive
				t := nowMs
				updated.InboxStageChangedAt = &t
			}
		}
		if updated.InboxStageChangedAt == nil {
			t := nowMs
			updated.InboxStageChangedAt = &t
		}
	}

	resolvedDoc, noteLinks, extracted, linkedNotes, docChanged, hasUnresolved, err := s.resolveTargetedNoteLinks(ctx, updated.ID, updated.FolderID, updated.DatabaseID, updated.ContentJSON, ensureFolders, nowMs)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	if docChanged {
		updated.ContentJSON = json.RawMessage(resolvedDoc)
		if in.ContentJSON != nil || in.Content != nil {
			plainText, excerpt, coverHash, blobs := tiptap.ExtractProjection(resolvedDoc)
			if in.PlainText == nil {
				updated.PlainText = plainText
			}
			if in.Excerpt == nil {
				updated.Excerpt = excerpt
			}
			if in.CoverBlobHash == nil {
				updated.CoverBlobHash = coverHash
			}
			blobHashes = blobs
			hasBlobs = true
		} else {
			hasBlobs = false
		}
	}

	contentChanged := in.ContentJSON != nil || in.Content != nil
	var commentRec commentReconcileResult
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if ensureDefaultDB {
			if err := ensureDefaultDatabaseTx(ctx, tx, nowMs, EnableDatabaseInput{}); err != nil {
				return err
			}
		}
		if err := s.maybeSnapshotRevisionTx(ctx, tx, *existing, updated, nowMs); err != nil {
			return err
		}
		reanchoredMarkdown := false
		if in.ContentJSON == nil && in.Content != nil {
			reanchored := reanchorInlineCommentsForMarkdownDoc(ctx, tx, updated.ID, existing.ContentJSON, updated.ContentJSON, "")
			updated.ContentJSON = json.RawMessage(reanchored)
			reanchoredMarkdown = true
		}
		if reanchoredMarkdown && bytes.Contains(updated.ContentJSON, []byte(`"noteLink"`)) {
			if err := tx.UpsertNote(ctx, updated); err != nil {
				return err
			}
		} else {
			flag := hasUnresolved
			if reanchoredMarkdown {
				flag = false
			}
			if err := upsertNoteWithKnownLinkFlag(ctx, tx, updated, flag); err != nil {
				return err
			}
		}
		if err := tx.ReplaceNoteLinks(ctx, updated.ID, noteLinks); err != nil {
			return err
		}
		if contentChanged {
			rec, recErr := reconcileDocumentCommentsTx(ctx, tx, updated.ID, existing.ContentJSON, updated.ContentJSON, nowMs)
			if recErr != nil {
				return recErr
			}
			commentRec = rec
		}

		if in.Tags != nil {
			if err := setNoteTagsTx(ctx, tx, updated.ID, *in.Tags, nowMs); err != nil {
				return err
			}
		} else if len(in.AddTags) > 0 || len(in.RemoveTags) > 0 {
			if err := mutateNoteTagsTx(ctx, tx, updated.ID, in.AddTags, in.RemoveTags, nowMs); err != nil {
				return err
			}
		}

		if len(in.Properties) > 0 {
			if err := applyPropertiesMapTx(ctx, tx, updated.ID, in.Properties, nowMs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	resolvedCount := 0
	if updated.DeletedAt == nil && (existing.DeletedAt != nil ||
		effectiveNoteTitle(*existing) != effectiveNoteTitle(updated) ||
		!ptrEqual(existing.FolderID, updated.FolderID) ||
		!ptrEqual(existing.DatabaseID, updated.DatabaseID)) {
		resolvedCount, _ = s.ResolvePendingLinksForNote(ctx, updated.ID)
	}

	s.publish("note", updated.ID, "upsert")
	if commentRec.changed() {
		s.publish("comment", updated.ID, commentRec.eventAction())
	}
	folders, foldersLoaded := folderSnap()
	detail, err := s.finalizeTargetedNoteDetail(ctx, updated, noteLinks, extracted, linkedNotes, folders, foldersLoaded, blobHashes, hasBlobs, resolvedCount > 0, true, true, in.SkipMarkdown)
	if err != nil {
		return nil, err
	}
	detail.CommentsChanged = commentRec.changed()
	if updated.DatabaseID == nil && updated.FolderID != nil {
		if cfg, cfgErr := s.GetSkillSyncConfig(ctx); cfgErr == nil && cfg.AutoSync {
			if !foldersLoaded && *updated.FolderID != model.SysFolderSkillsID {
				folders, _ = s.store.ListFolders(ctx)
			}
			if isSkillSubtreeFolder(folders, *updated.FolderID) {
				_, _ = s.AutoSyncSkillsIfEnabled(ctx)
			}
		}
	}
	return detail, nil
}

func isSkillSubtreeFolder(folders []model.Folder, folderID string) bool {
	if folderID == model.SysFolderSkillsID {
		return true
	}
	byID := make(map[string]*string, len(folders))
	for _, f := range folders {
		byID[f.ID] = f.ParentID
	}
	cur := folderID
	for i := 0; i < 32; i++ {
		if cur == model.SysFolderSkillsID {
			return true
		}
		p, ok := byID[cur]
		if !ok || p == nil || *p == "" {
			return false
		}
		cur = *p
	}
	return false
}

func (s *Service) finalizeTargetedNoteDetail(
	ctx context.Context,
	note model.Note,
	knownOutlinks []model.NoteLink,
	extracted []tiptap.ExtractedNoteLink,
	linkedNotes map[string]model.Note,
	folders []model.Folder,
	foldersLoaded bool,
	blobHashes []string,
	hasBlobs bool,
	linksResolved bool,
	loadProps bool,
	loadBacklinks bool,
	skipMarkdown bool,
) (*NoteDetail, error) {
	shortResolver, hasShort := s.store.(noteShortIDResolver)
	blLister, hasBL := s.store.(backlinkSourcesLister)
	metaBatcher, hasMetaBatch := s.store.(notesMetadataBatchLister)
	if !hasShort || !hasBL || !hasMetaBatch {
		ws, err := s.loadWorkspaceMetadata(ctx)
		if err != nil {
			return nil, err
		}
		return s.finalizeNoteDetailInWS(ctx, ws, note, knownOutlinks, blobHashes, hasBlobs, linksResolved, false, false, false, skipMarkdown)
	}

	var detail *NoteDetail
	err := s.withReadTx(ctx, func(rctx context.Context) error {
		if linksResolved {
			fresh, err := s.store.GetNote(rctx, note.ID)
			if err != nil {
				return err
			}
			if fresh == nil {
				return fmt.Errorf("%w: note %q", ErrNotFound, note.ID)
			}
			note = *fresh
			hasBlobs = false
			knownOutlinks, err = s.store.ListOutlinks(rctx, note.ID)
			if err != nil {
				return err
			}
			extracted = nil
			if bytes.Contains(note.ContentJSON, []byte(`"noteLink"`)) {
				extracted = tiptap.ExtractNoteLinks(note.ContentJSON)
			}
		}

		var (
			propVals []model.NotePropertyValue
			propDefs []model.PropertyDefinition
			err      error
		)
		if loadProps {
			if activeByNote, ok := s.store.(activePropValuesByNoteLister); ok {
				propVals, err = activeByNote.ListActiveNotePropertyValuesByNoteID(rctx, note.ID)
			} else {
				propVals, err = s.store.ListNotePropertyValuesByNote(rctx, note.ID)
			}
			if err != nil {
				return err
			}
			if len(propVals) > 0 {
				seenProps := make(map[string]struct{}, len(propVals))
				propDefs = make([]model.PropertyDefinition, 0, len(propVals))
				for _, pv := range propVals {
					if pv.DeletedAt != nil {
						continue
					}
					if _, dup := seenProps[pv.PropertyID]; dup {
						continue
					}
					seenProps[pv.PropertyID] = struct{}{}
					def, err := s.store.GetPropertyDef(rctx, pv.PropertyID)
					if err != nil {
						return err
					}
					if def != nil {
						propDefs = append(propDefs, *def)
					}
				}
			}
		}

		var rawBacklinks []model.NoteLink
		if loadBacklinks {
			blRows, err := blLister.ListBacklinkSources(rctx, note.ID)
			if err != nil {
				return err
			}
			if len(blRows) > 0 {
				rawBacklinks = make([]model.NoteLink, len(blRows))
				if linkedNotes == nil {
					linkedNotes = make(map[string]model.Note, len(blRows))
				}
				for i, row := range blRows {
					rawBacklinks[i] = row.Link
					linkedNotes[row.Source.ID] = row.Source
				}
			}
		}

		var missingIDs []string
		var seenMissing map[string]struct{}
		queueMissing := func(id string) {
			if id == "" || id == note.ID {
				return
			}
			if _, ok := linkedNotes[id]; ok {
				return
			}
			if seenMissing == nil {
				seenMissing = make(map[string]struct{})
			}
			if _, dup := seenMissing[id]; dup {
				return
			}
			seenMissing[id] = struct{}{}
			missingIDs = append(missingIDs, id)
		}
		for _, link := range extracted {
			queueMissing(strings.TrimSpace(link.TargetID))
		}
		for _, edge := range knownOutlinks {
			queueMissing(edge.TargetNoteID)
		}
		if len(missingIDs) > 0 {
			fetched, err := metaBatcher.ListNotesMetadataByIDs(rctx, missingIDs)
			if err != nil {
				return err
			}
			if linkedNotes == nil {
				linkedNotes = make(map[string]model.Note, len(fetched))
			}
			for _, fn := range fetched {
				linkedNotes[fn.ID] = fn
			}
		}

		var (
			dbs     []model.Database
			seenDBs map[string]struct{}
		)
		loadDB := func(ptr *string) error {
			if ptr == nil || *ptr == "" {
				return nil
			}
			id := *ptr
			if seenDBs == nil {
				seenDBs = make(map[string]struct{}, 2)
			}
			if _, dup := seenDBs[id]; dup {
				return nil
			}
			seenDBs[id] = struct{}{}
			d, err := s.store.GetDatabase(rctx, id)
			if err != nil {
				return err
			}
			if d != nil {
				dbs = append(dbs, *d)
			}
			return nil
		}
		if err := loadDB(note.DatabaseID); err != nil {
			return err
		}
		needFolders := note.FolderID != nil && *note.FolderID != ""
		for _, ln := range linkedNotes {
			if err := loadDB(ln.DatabaseID); err != nil {
				return err
			}
			if ln.FolderID != nil && *ln.FolderID != "" {
				needFolders = true
			}
		}
		if !needFolders {
			for _, d := range dbs {
				if d.FolderID != nil && *d.FolderID != "" {
					needFolders = true
					break
				}
			}
		}
		if needFolders && !foldersLoaded {
			folders, err = s.store.ListFolders(rctx)
			if err != nil {
				return err
			}
			foldersLoaded = true
		}

		notesForWS := make([]model.Note, 0, 1+len(linkedNotes))
		metaCopy := note
		metaCopy.ContentJSON = nil
		metaCopy.PlainText = ""
		notesForWS = append(notesForWS, metaCopy)
		for _, ln := range linkedNotes {
			if ln.ID != note.ID {
				notesForWS = append(notesForWS, ln)
			}
		}

		ws := buildWorkspaceSnapshot(dbs, folders, propDefs, nil, notesForWS, propVals, nil)
		shortID, err := shortResolver.UniqueNoteShortID(rctx, note.ID)
		if err != nil {
			return err
		}
		d := ws.buildNoteDetailOpts(note, blobHashes, hasBlobs, skipMarkdown)
		d.ShortID = shortID
		if len(rawBacklinks) > 0 || len(knownOutlinks) > 0 || len(extracted) > 0 {
			linksRes := buildNoteLinksResultWithKnownLinks(ws, note, VisibilityAll, rawBacklinks, knownOutlinks)
			d.Backlinks = linksRes.Backlinks
			d.Outlinks = linksRes.Outlinks
		}
		detail = d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return detail, nil
}

func (s *Service) updateNoteWithWS(ctx context.Context, ws *workspaceSnapshot, idOrPrefix string, in UpdateNoteInput, resolvePending bool) (*NoteDetail, error) {
	existingMeta, err := ws.resolveNoteRef(idOrPrefix)
	if err != nil {
		return nil, err
	}
	existing, err := s.store.GetNote(ctx, existingMeta.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, fmt.Errorf("%w: note %q", ErrNotFound, idOrPrefix)
	}

	updated := *existing
	nowMs := s.nowMs()
	var (
		blobHashes []string
		hasBlobs   bool
	)

	if in.Title != nil {
		updated.Title = strings.TrimSpace(*in.Title)
	}
	if in.Pinned != nil {
		updated.Pinned = *in.Pinned
	}
	if in.Hidden != nil {
		if bool(*in.Hidden) {
			if updated.HiddenAt == nil {
				ts := nowMs
				updated.HiddenAt = &ts
			}
		} else {
			updated.HiddenAt = nil
		}
	}
	if in.ContentJSON != nil {
		norm, err := tiptap.NormalizeDocJSON(*in.ContentJSON)
		if err != nil {
			return nil, &BadRequestError{Message: err.Error()}
		}
		updated.ContentJSON = json.RawMessage(norm)
		plainText, excerpt, coverHash, blobs := tiptap.ExtractProjection(norm)
		updated.PlainText = plainText
		updated.Excerpt = excerpt
		updated.CoverBlobHash = coverHash
		blobHashes = blobs
		hasBlobs = true
	} else if in.Content != nil {
		docJSON := tiptap.MarkdownToDocBytes(*in.Content)
		updated.ContentJSON = json.RawMessage(docJSON)
		plainText, excerpt, coverHash, blobs := tiptap.ExtractProjection(docJSON)
		updated.PlainText = plainText
		updated.Excerpt = excerpt
		updated.CoverBlobHash = coverHash
		blobHashes = blobs
		hasBlobs = true
	}
	if in.PlainText != nil {
		updated.PlainText = *in.PlainText
	}
	if in.Excerpt != nil {
		updated.Excerpt = *in.Excerpt
	}
	if in.CoverBlobHash != nil {
		updated.CoverBlobHash = strings.TrimSpace(*in.CoverBlobHash)
	}

	// Placement handling
	ensureDefaultDB := false
	placementRequested := in.SetPlacement || in.HasFolderID || in.HasDatabaseID || in.ToInbox || in.Folder != nil || in.ToDatabase
	if placementRequested {
		switch {
		case in.ToInbox:
			updated.FolderID = nil
			updated.DatabaseID = nil
		case in.ToDatabase:
			id := model.SysDefaultDatabaseID
			updated.FolderID = nil
			updated.DatabaseID = &id
			ensureDefaultDB = true
		case in.Folder != nil:
			if strings.TrimSpace(*in.Folder) == "" {
				updated.FolderID = nil
				updated.DatabaseID = nil
			} else {
				f, err := ws.resolveFolderRef(*in.Folder, false)
				if err != nil {
					return nil, err
				}
				id := f.ID
				updated.FolderID = &id
				updated.DatabaseID = nil
			}
		default:
			// Explicit folder_id / database_id update from Web UI
			newFolder := updated.FolderID
			newDB := updated.DatabaseID
			if in.SetPlacement {
				newFolder = nil
				newDB = nil
			}
			if in.HasFolderID {
				if in.FolderID == nil || strings.TrimSpace(*in.FolderID) == "" {
					newFolder = nil
				} else {
					f, err := ws.resolveFolderRef(*in.FolderID, false)
					if err != nil {
						return nil, err
					}
					id := f.ID
					newFolder = &id
					if !in.HasDatabaseID {
						newDB = nil
					}
				}
			}
			if in.HasDatabaseID {
				if in.DatabaseID == nil || strings.TrimSpace(*in.DatabaseID) == "" {
					newDB = nil
				} else {
					id := strings.TrimSpace(*in.DatabaseID)
					newDB = &id
					if id == model.SysDefaultDatabaseID {
						ensureDefaultDB = true
					}
					if !in.HasFolderID {
						newFolder = nil
					}
				}
			}
			if newFolder != nil && newDB != nil {
				return nil, &BadRequestError{Message: "folder_id and database_id are mutually exclusive"}
			}
			updated.FolderID = newFolder
			updated.DatabaseID = newDB
		}
	}

	if nowMs <= existing.UpdatedAt {
		nowMs = existing.UpdatedAt + 1
	}
	updated.UpdatedAt = nowMs

	// Keep Inbox lifecycle metadata strictly synchronized with folder placement and edits.
	wasInInbox := existing.DatabaseID == nil && existing.FolderID != nil && *existing.FolderID == model.SysFolderInboxID
	isInInbox := updated.DatabaseID == nil && updated.FolderID != nil && *updated.FolderID == model.SysFolderInboxID
	switch {
	case !wasInInbox && isInInbox:
		updated.InboxState = model.InboxStateActive
		t1 := nowMs
		t2 := nowMs
		updated.InboxEnteredAt = &t1
		updated.InboxStageChangedAt = &t2
	case wasInInbox && !isInInbox:
		// Graduating out of Inbox permanently clears expiration timers.
		updated.InboxState = model.InboxStateNone
		updated.InboxEnteredAt = nil
		updated.InboxStageChangedAt = nil
	case wasInInbox && isInInbox:
		if updated.InboxState == "" {
			updated.InboxState = model.InboxStateActive
		}
		if updated.InboxEnteredAt == nil {
			t := updated.CreatedAt
			if t <= 0 {
				t = nowMs
			}
			updated.InboxEnteredAt = &t
		}
		editedBodyOrTitle := in.Title != nil || in.Content != nil || in.ContentJSON != nil
		if editedBodyOrTitle {
			if pol, polErr := s.GetInboxPolicy(ctx); polErr == nil && pol.ResetTimerOnEdit {
				updated.InboxState = model.InboxStateActive
				t := nowMs
				updated.InboxStageChangedAt = &t
			}
		}
		if updated.InboxStageChangedAt == nil {
			t := nowMs
			updated.InboxStageChangedAt = &t
		}
	}

	resolvedDoc, noteLinks, _, docChanged, hasUnresolved, err := ws.resolveAndBuildNoteLinksWithFlag(updated.ID, updated.FolderID, updated.DatabaseID, updated.ContentJSON, nowMs)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	if docChanged {
		updated.ContentJSON = json.RawMessage(resolvedDoc)
		if in.ContentJSON != nil || in.Content != nil {
			plainText, excerpt, coverHash, blobs := tiptap.ExtractProjection(resolvedDoc)
			if in.PlainText == nil {
				updated.PlainText = plainText
			}
			if in.Excerpt == nil {
				updated.Excerpt = excerpt
			}
			if in.CoverBlobHash == nil {
				updated.CoverBlobHash = coverHash
			}
			blobHashes = blobs
			hasBlobs = true
		} else {
			hasBlobs = false
		}
	}

	contentChanged := in.ContentJSON != nil || in.Content != nil
	tagsMutated := in.Tags != nil || len(in.AddTags) > 0 || len(in.RemoveTags) > 0
	propsMutated := tagsMutated || len(in.Properties) > 0
	var commentRec commentReconcileResult
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if ensureDefaultDB {
			if err := ensureDefaultDatabaseTx(ctx, tx, nowMs, EnableDatabaseInput{}); err != nil {
				return err
			}
		}
		if err := s.maybeSnapshotRevisionTx(ctx, tx, *existing, updated, nowMs); err != nil {
			return err
		}
		reanchoredMarkdown := false
		if in.ContentJSON == nil && in.Content != nil {
			reanchored := reanchorInlineCommentsForMarkdownDoc(ctx, tx, updated.ID, existing.ContentJSON, updated.ContentJSON, "")
			updated.ContentJSON = json.RawMessage(reanchored)
			reanchoredMarkdown = true
		}
		if reanchoredMarkdown && bytes.Contains(updated.ContentJSON, []byte(`"noteLink"`)) {
			if err := tx.UpsertNote(ctx, updated); err != nil {
				return err
			}
		} else {
			flag := hasUnresolved
			if reanchoredMarkdown {
				flag = false
			}
			if err := upsertNoteWithKnownLinkFlag(ctx, tx, updated, flag); err != nil {
				return err
			}
		}
		if err := tx.ReplaceNoteLinks(ctx, updated.ID, noteLinks); err != nil {
			return err
		}
		if contentChanged {
			rec, recErr := reconcileDocumentCommentsTx(ctx, tx, updated.ID, existing.ContentJSON, updated.ContentJSON, nowMs)
			if recErr != nil {
				return recErr
			}
			commentRec = rec
		}

		if in.Tags != nil {
			if err := setNoteTagsTx(ctx, tx, updated.ID, *in.Tags, nowMs); err != nil {
				return err
			}
		} else if len(in.AddTags) > 0 || len(in.RemoveTags) > 0 {
			if err := mutateNoteTagsTx(ctx, tx, updated.ID, in.AddTags, in.RemoveTags, nowMs); err != nil {
				return err
			}
		}

		if len(in.Properties) > 0 {
			if err := applyPropertiesMapTx(ctx, tx, updated.ID, in.Properties, nowMs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	resolvedCount := 0
	if resolvePending && updated.DeletedAt == nil && (existing.DeletedAt != nil ||
		effectiveNoteTitle(*existing) != effectiveNoteTitle(updated) ||
		!ptrEqual(existing.FolderID, updated.FolderID) ||
		!ptrEqual(existing.DatabaseID, updated.DatabaseID)) {
		resolvedCount, _ = s.ResolvePendingLinksForNote(ctx, updated.ID)
	}

	s.publish("note", updated.ID, "upsert")
	if commentRec.changed() {
		s.publish("comment", updated.ID, commentRec.eventAction())
	}
	detail, err := s.finalizeNoteDetailInWS(ctx, ws, updated, noteLinks, blobHashes, hasBlobs, resolvedCount > 0, tagsMutated, propsMutated, ensureDefaultDB, in.SkipMarkdown)
	if err != nil {
		return nil, err
	}
	detail.CommentsChanged = commentRec.changed()
	if updated.DatabaseID == nil && updated.FolderID != nil {
		if cfg, cfgErr := s.GetSkillSyncConfig(ctx); cfgErr == nil && cfg.AutoSync {
			if isSkillSubtreeFolder(ws.folders, *updated.FolderID) {
				_, _ = s.AutoSyncSkillsIfEnabled(ctx)
			}
		}
	}
	return detail, nil
}

func (s *Service) finalizeNoteDetailInWS(
	ctx context.Context,
	ws *workspaceSnapshot,
	note model.Note,
	knownOutlinks []model.NoteLink,
	blobHashes []string,
	hasBlobs bool,
	linksResolved bool,
	tagsMutated bool,
	propsMutated bool,
	ensureDefaultDB bool,
	skipMarkdown bool,
) (*NoteDetail, error) {
	if linksResolved {
		fresh, err := s.store.GetNote(ctx, note.ID)
		if err != nil {
			return nil, err
		}
		if fresh == nil {
			return nil, fmt.Errorf("%w: note %q", ErrNotFound, note.ID)
		}
		note = *fresh
		hasBlobs = false
	}
	if ensureDefaultDB {
		if dbRec, err := s.store.GetDatabase(ctx, model.SysDefaultDatabaseID); err == nil && dbRec != nil {
			ws.dbByID[dbRec.ID] = *dbRec
			replaced := false
			for i := range ws.databases {
				if ws.databases[i].ID == dbRec.ID {
					ws.databases[i] = *dbRec
					replaced = true
					break
				}
			}
			if !replaced {
				ws.databases = append(ws.databases, *dbRec)
			}
			ws.computeEffectiveHidden()
		}
	}
	if tagsMutated {
		if def, err := s.store.GetPropertyDef(ctx, model.SysPropTagsID); err == nil && def != nil {
			ws.propDefByID[def.ID] = *def
			ws.reloadTagOptionsFromDef()
		}
	}
	if propsMutated {
		pvs, err := s.store.ListNotePropertyValuesByNote(ctx, note.ID)
		if err != nil {
			return nil, err
		}
		ws.setNotePropValsInMemory(note.ID, pvs)
	}
	metaCopy := note
	metaCopy.ContentJSON = nil
	metaCopy.PlainText = ""
	ws.upsertNoteInMemory(metaCopy)

	detail := ws.buildNoteDetailOpts(note, blobHashes, hasBlobs, skipMarkdown)
	var (
		linksRes *NoteBacklinksResult
		err      error
	)
	if !linksResolved {
		linksRes, err = s.buildNoteLinksResultWithKnownOutlinks(ctx, ws, note, VisibilityAll, knownOutlinks)
	} else {
		linksRes, err = s.buildNoteLinksResult(ctx, ws, note)
	}
	if err != nil {
		return nil, err
	}
	detail.Backlinks = linksRes.Backlinks
	detail.Outlinks = linksRes.Outlinks
	return detail, nil
}

// AppendNote losslessly appends Markdown/plain-text blocks to an existing note's Tiptap JSON,
// revives it if soft-deleted, and updates projections.
func (s *Service) AppendNote(ctx context.Context, idOrPrefix, content string) (*NoteDetail, error) {
	if strings.TrimSpace(content) == "" {
		return nil, &BadRequestError{Message: "append content cannot be empty"}
	}
	ws, existing, err := s.loadMetadataAndFullNote(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}

	newDoc, err := tiptap.AppendBlocks(existing.ContentJSON, content)
	if err != nil {
		return nil, err
	}
	nowMs := s.nowMs()
	resolvedDoc, noteLinks, _, err := ws.resolveAndBuildNoteLinks(existing.ID, existing.FolderID, existing.DatabaseID, newDoc, nowMs)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	newDoc = resolvedDoc

	plainText, excerpt, coverHash, blobHashes := tiptap.ExtractProjection(newDoc)

	updated := *existing
	updated.ContentJSON = json.RawMessage(newDoc)
	updated.PlainText = plainText
	updated.Excerpt = excerpt
	updated.CoverBlobHash = coverHash
	updated.DeletedAt = nil
	updated.UpdatedAt = nowMs

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if err := s.maybeSnapshotRevisionTx(ctx, tx, *existing, updated, nowMs); err != nil {
			return err
		}
		if err := tx.UpsertNote(ctx, updated); err != nil {
			return err
		}
		if err := tx.ReplaceNoteLinks(ctx, updated.ID, noteLinks); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	resolvedCount := 0
	if existing.DeletedAt != nil || effectiveNoteTitle(*existing) != effectiveNoteTitle(updated) {
		resolvedCount, _ = s.ResolvePendingLinksForNote(ctx, updated.ID)
	}

	s.publish("note", updated.ID, "upsert")
	return s.finalizeNoteDetailInWS(ctx, ws, updated, noteLinks, blobHashes, true, resolvedCount > 0, false, false, false, false)
}

// DeleteNote soft-deletes a note into Trash, or permanently deletes it when permanent is true.
func (s *Service) DeleteNote(ctx context.Context, idOrPrefix string, permanent bool) (*NoteDetail, error) {
	ws, existing, err := s.loadMetadataAndFullNote(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	if permanent {
		detail, err := s.buildNoteDetailWithLinks(ctx, ws, *existing)
		if err != nil {
			return nil, err
		}
		err = s.store.WithTx(ctx, func(tx db.Tx) error {
			if err := tx.DeleteNoteLinksByNote(ctx, existing.ID); err != nil {
				return err
			}
			if err := tx.DeleteNoteRevisionsByNote(ctx, existing.ID); err != nil {
				return err
			}
			if err := tx.DeleteNotePropertyValuesByNote(ctx, existing.ID); err != nil {
				return err
			}
			return tx.DeleteNoteRow(ctx, existing.ID)
		})
		if err != nil {
			return nil, err
		}
		s.publish("note", existing.ID, "delete")
		return detail, nil
	}

	updated := *existing
	updated.DeletedAt = &nowMs
	updated.UpdatedAt = nowMs
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertNote(ctx, updated)
	})
	if err != nil {
		return nil, err
	}

	s.publish("note", updated.ID, "delete")
	metaCopy := updated
	metaCopy.ContentJSON = nil
	metaCopy.PlainText = ""
	ws.upsertNoteInMemory(metaCopy)
	return s.buildNoteDetailWithLinks(ctx, ws, updated)
}

// RestoreNote restores a soft-deleted note from Trash. If its folder is missing/deleted, it falls back to root.
func (s *Service) RestoreNote(ctx context.Context, idOrPrefix string) (*NoteDetail, error) {
	ws, existing, err := s.loadMetadataAndFullNote(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	updated := *existing
	updated.DeletedAt = nil
	if updated.FolderID != nil {
		updated.FolderID = ws.resolveNoteFolder(updated.FolderID)
	}
	if updated.DatabaseID == nil && updated.FolderID != nil && *updated.FolderID == model.SysFolderInboxID {
		updated.InboxState = model.InboxStateActive
		t := nowMs
		updated.InboxStageChangedAt = &t
		if updated.InboxEnteredAt == nil {
			t2 := nowMs
			updated.InboxEnteredAt = &t2
		}
	}
	updated.UpdatedAt = nowMs

	resolvedDoc, noteLinks, _, docChanged, hasUnresolved, err := ws.resolveAndBuildNoteLinksWithFlag(updated.ID, updated.FolderID, updated.DatabaseID, updated.ContentJSON, nowMs)
	if err != nil {
		return nil, &BadRequestError{Message: err.Error()}
	}
	if docChanged {
		updated.ContentJSON = json.RawMessage(resolvedDoc)
	}

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if err := upsertNoteWithKnownLinkFlag(ctx, tx, updated, hasUnresolved); err != nil {
			return err
		}
		return tx.ReplaceNoteLinks(ctx, updated.ID, noteLinks)
	})
	if err != nil {
		return nil, err
	}

	resolvedCount := 0
	if effectiveNoteTitle(updated) != "" {
		resolvedCount, _ = s.ResolvePendingLinksForNote(ctx, updated.ID)
	}

	s.publish("note", updated.ID, "upsert")
	return s.finalizeNoteDetailInWS(ctx, ws, updated, noteLinks, nil, false, resolvedCount > 0, false, false, false, false)
}

// --- Write Operations: Folders ---

// CreateFolder creates one folder (or nested slash-separated path when ParentID is nil and Name contains '/').
func (s *Service) CreateFolder(ctx context.Context, in CreateFolderInput) (*FolderInfo, error) {
	rawName := strings.Trim(strings.TrimSpace(in.Name), "/")
	if rawName == "" {
		return nil, &BadRequestError{Message: "folder name is required"}
	}

	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}

	var parentID *string
	if in.ParentID != nil && strings.TrimSpace(*in.ParentID) != "" {
		pf, err := ws.resolveFolderRef(*in.ParentID, false)
		if err != nil {
			return nil, err
		}
		id := pf.ID
		parentID = &id
	} else if strings.TrimSpace(in.Parent) != "" {
		pf, err := ws.resolveFolderRef(in.Parent, false)
		if err != nil {
			return nil, err
		}
		id := pf.ID
		parentID = &id
	}

	segments := []string{rawName}
	if in.ParentID == nil && strings.Contains(rawName, "/") {
		parts := strings.Split(rawName, "/")
		segments = segments[:0]
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				segments = append(segments, s)
			}
		}
		if len(segments) == 0 {
			return nil, &BadRequestError{Message: "folder name is required"}
		}
	}

	nowMs := s.nowMs()
	var createdID string

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		allFolders, err := tx.ListFolders(ctx)
		if err != nil {
			return err
		}
		curParent := parentID
		for idx, seg := range segments {
			// If creating intermediate segments of a slash path, reuse existing matching child folder.
			if len(segments) > 1 && idx < len(segments)-1 {
				var found *model.Folder
				for i := range allFolders {
					f := &allFolders[i]
					if f.DeletedAt != nil {
						continue
					}
					if ptrEqual(f.ParentID, curParent) && strings.EqualFold(strings.TrimSpace(f.Name), seg) {
						found = f
						break
					}
				}
				if found != nil {
					id := found.ID
					curParent = &id
					continue
				}
			}

			var siblingOrders []string
			for _, f := range allFolders {
				if f.DeletedAt == nil && ptrEqual(f.ParentID, curParent) {
					siblingOrders = append(siblingOrders, f.SortOrder)
				}
			}
			sortOrder := strings.TrimSpace(in.SortOrder)
			if sortOrder == "" || idx < len(segments)-1 {
				sortOrder = nextSortOrder(siblingOrders)
			}
			icon := ""
			if idx == len(segments)-1 {
				icon = strings.TrimSpace(in.Icon)
			}

			folderID := model.NewUUIDv7()
			if idx == len(segments)-1 && strings.TrimSpace(in.ID) != "" {
				folderID = strings.TrimSpace(in.ID)
			}
			var hiddenAt *int64
			if idx == len(segments)-1 && bool(in.Hidden) {
				ts := nowMs
				hiddenAt = &ts
			}
			f := model.Folder{
				ID:        folderID,
				ParentID:  curParent,
				Name:      seg,
				Icon:      icon,
				SortOrder: sortOrder,
				CreatedAt: nowMs,
				UpdatedAt: nowMs,
				HiddenAt:  hiddenAt,
				DeletedAt: nil,
			}
			if err := tx.UpsertFolder(ctx, f); err != nil {
				return err
			}
			allFolders = append(allFolders, f)
			id := f.ID
			curParent = &id
			createdID = id
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.publish("folder", createdID, "upsert")
	return s.getFolderInfo(ctx, createdID)
}

// UpdateFolder updates folder name, icon, parent_id (with strict cycle prevention), and sort_order.
func (s *Service) UpdateFolder(ctx context.Context, idOrRef string, in UpdateFolderInput) (*FolderInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := ws.resolveFolderRef(idOrRef, false)
	if err != nil {
		return nil, err
	}

	updated := *existing
	nowMs := s.nowMs()

	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, &BadRequestError{Message: "folder name cannot be empty"}
		}
		updated.Name = name
	}
	if in.Icon != nil {
		updated.Icon = strings.TrimSpace(*in.Icon)
	}
	if in.SortOrder != nil && strings.TrimSpace(*in.SortOrder) != "" {
		updated.SortOrder = strings.TrimSpace(*in.SortOrder)
	}
	if in.Hidden != nil {
		if bool(*in.Hidden) {
			if updated.HiddenAt == nil {
				ts := nowMs
				updated.HiddenAt = &ts
			}
		} else {
			updated.HiddenAt = nil
		}
	}

	if in.MoveToRoot {
		updated.ParentID = nil
	} else if in.Parent != nil {
		if strings.TrimSpace(*in.Parent) == "" {
			updated.ParentID = nil
		} else {
			targetParent, err := ws.resolveFolderRef(*in.Parent, false)
			if err != nil {
				return nil, err
			}
			if targetParent.ID == updated.ID {
				return nil, &BadRequestError{Code: "folder_cycle", Message: ErrFolderCycle.Error()}
			}
			if wouldCreateFolderCycle(ws.folderByID, updated.ID, targetParent.ID) {
				return nil, &BadRequestError{Code: "folder_cycle", Message: ErrFolderCycle.Error()}
			}
			pid := targetParent.ID
			updated.ParentID = &pid
		}
	} else if in.SetParent || in.HasParentID {
		if in.ParentID == nil || strings.TrimSpace(*in.ParentID) == "" {
			updated.ParentID = nil
		} else {
			targetParent, err := ws.resolveFolderRef(*in.ParentID, false)
			if err != nil {
				return nil, err
			}
			if targetParent.ID == updated.ID {
				return nil, &BadRequestError{Code: "folder_cycle", Message: ErrFolderCycle.Error()}
			}
			if wouldCreateFolderCycle(ws.folderByID, updated.ID, targetParent.ID) {
				return nil, &BadRequestError{Code: "folder_cycle", Message: ErrFolderCycle.Error()}
			}
			pid := targetParent.ID
			updated.ParentID = &pid
		}
	}

	updated.UpdatedAt = nowMs
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertFolder(ctx, updated)
	})
	if err != nil {
		return nil, err
	}

	s.publish("folder", updated.ID, "upsert")
	return s.getFolderInfo(ctx, updated.ID)
}

func wouldCreateFolderCycle(folders map[string]model.Folder, folderID, candidateParentID string) bool {
	cur := candidateParentID
	visited := map[string]bool{}
	for cur != "" {
		if cur == folderID {
			return true
		}
		if visited[cur] {
			return true
		}
		visited[cur] = true
		f, ok := folders[cur]
		if !ok || f.ParentID == nil {
			return false
		}
		cur = *f.ParentID
	}
	return false
}

// DeleteFolder performs a non-cascading soft delete (or permanent delete):
// active child folders and active notes are safely reparented to the folder's parent (or root).
func (s *Service) DeleteFolder(ctx context.Context, ref string, permanent bool) (*FolderInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := ws.resolveFolderRef(ref, permanent)
	if err != nil {
		return nil, err
	}
	if model.IsSystemFolderID(existing.ID) {
		return nil, &BadRequestError{Code: "system_folder_protected", Message: fmt.Sprintf("built-in system folder %q cannot be deleted", existing.Name)}
	}

	fallbackParent := ws.effectiveParent(existing.ID)
	nowMs := s.nowMs()

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		if err := tx.ReparentActiveChildFolders(ctx, existing.ID, fallbackParent, nowMs); err != nil {
			return err
		}
		if err := tx.ReparentActiveNotesInFolder(ctx, existing.ID, fallbackParent, nowMs); err != nil {
			return err
		}
		if err := tx.ReparentActiveDatabasesInFolder(ctx, existing.ID, fallbackParent, nowMs); err != nil {
			return err
		}
		if permanent {
			if err := tx.ClearWhiteboardsFolder(ctx, existing.ID, nowMs); err != nil {
				return err
			}
			return tx.DeleteFolderRow(ctx, existing.ID)
		}
		if err := tx.ReparentActiveWhiteboardsInFolder(ctx, existing.ID, fallbackParent, nowMs); err != nil {
			return err
		}
		deleted := *existing
		deleted.DeletedAt = &nowMs
		deleted.UpdatedAt = nowMs
		return tx.UpsertFolder(ctx, deleted)
	})
	if err != nil {
		return nil, err
	}

	s.publish("folder", existing.ID, "delete")
	if permanent {
		return &FolderInfo{
			ID:        existing.ID,
			ParentID:  existing.ParentID,
			Name:      existing.Name,
			Icon:      existing.Icon,
			SortOrder: existing.SortOrder,
			Path:      ws.folderPaths[existing.ID],
			Depth:     ws.folderDepths[existing.ID],
			CreatedAt: existing.CreatedAt,
			UpdatedAt: nowMs,
			DeletedAt: &nowMs,
		}, nil
	}
	return s.getFolderInfo(ctx, existing.ID)
}

// RestoreFolder restores a soft-deleted folder (falling back to root if its parent was deleted).
func (s *Service) RestoreFolder(ctx context.Context, idOrRef string) (*FolderInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := ws.resolveFolderRefForRestore(idOrRef)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	restored := *existing
	restored.DeletedAt = nil
	restored.ParentID = ws.effectiveParent(existing.ID)
	restored.UpdatedAt = nowMs

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertFolder(ctx, restored)
	})
	if err != nil {
		return nil, err
	}

	s.publish("folder", restored.ID, "upsert")
	return s.getFolderInfo(ctx, restored.ID)
}

func (s *Service) getFolderInfo(ctx context.Context, id string) (*FolderInfo, error) {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	for _, info := range ws.buildFolderInfos(true) {
		if info.ID == id {
			cp := info
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("%w: folder %q", ErrNotFound, id)
}

// --- Write Operations: Multi-Collection (Databases) ---

type collectionStarterProp struct {
	Name    string
	Type    string
	Options []PropertyOption
}

func starterPropsForTemplate(tpl string) []collectionStarterProp {
	switch strings.ToLower(strings.TrimSpace(tpl)) {
	case "instant":
		return []collectionStarterProp{
			{
				Name: "Tags", Type: "select",
				Options: []PropertyOption{
					{ID: "opt_idea", Label: "Idea", Color: "purple"},
					{ID: "opt_active", Label: "Active", Color: "blue"},
				},
			},
		}
	case "tasks":
		return []collectionStarterProp{
			{
				Name: "Status", Type: "select",
				Options: []PropertyOption{
					{ID: "opt_todo", Label: "Todo", Color: "slate"},
					{ID: "opt_doing", Label: "In Progress", Color: "blue"},
					{ID: "opt_done", Label: "Done", Color: "green"},
				},
			},
			{
				Name: "Priority", Type: "select",
				Options: []PropertyOption{
					{ID: "opt_low", Label: "Low", Color: "slate"},
					{ID: "opt_med", Label: "Medium", Color: "amber"},
					{ID: "opt_high", Label: "High", Color: "rose"},
				},
			},
			{Name: "Due Date", Type: "date"},
			{Name: "Completed", Type: "checkbox"},
		}
	case "reading":
		return []collectionStarterProp{
			{
				Name: "Status", Type: "select",
				Options: []PropertyOption{
					{ID: "opt_want", Label: "To Read", Color: "slate"},
					{ID: "opt_reading", Label: "Reading", Color: "blue"},
					{ID: "opt_finished", Label: "Finished", Color: "green"},
				},
			},
			{
				Name: "Type", Type: "select",
				Options: []PropertyOption{
					{ID: "opt_book", Label: "Book", Color: "purple"},
					{ID: "opt_paper", Label: "Paper", Color: "blue"},
					{ID: "opt_article", Label: "Article", Color: "amber"},
				},
			},
			{Name: "Rating", Type: "number"},
			{Name: "URL", Type: "url"},
		}
	case "tracker":
		return []collectionStarterProp{
			{
				Name: "Category", Type: "select",
				Options: []PropertyOption{
					{ID: "opt_prod", Label: "Product", Color: "blue"},
					{ID: "opt_eng", Label: "Engineering", Color: "purple"},
					{ID: "opt_design", Label: "Design", Color: "amber"},
				},
			},
			{Name: "Owner", Type: "text"},
			{Name: "Amount", Type: "number"},
			{Name: "Date", Type: "date"},
		}
	default:
		return nil
	}
}

// CreateDatabase creates a new independent Collection with optional folder placement,
// system properties config, starter schema properties, and one initial Table view.
func (s *Service) CreateDatabase(ctx context.Context, in CreateDatabaseInput) (*model.Database, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "Untitled"
	}
	nowMs := s.nowMs()
	sp := model.DefaultCollectionSystemProps()
	if in.ContentEnabled != nil {
		sp.Content = *in.ContentEnabled
	}
	sysJSON := model.EncodeCollectionSystemProps(sp)

	var created model.Database
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		dbs, err := tx.ListDatabases(ctx)
		if err != nil {
			return err
		}
		var orders []string
		for _, d := range dbs {
			if d.DeletedAt == nil {
				orders = append(orders, d.SortOrder)
			}
		}
		id := strings.TrimSpace(in.ID)
		if id == "" {
			id = model.NewUUIDv7()
		}
		var hiddenAt *int64
		if bool(in.Hidden) {
			ts := nowMs
			hiddenAt = &ts
		}
		created = model.Database{
			ID:              id,
			FolderID:        trimStrPtr(in.FolderID),
			Name:            name,
			Icon:            strings.TrimSpace(in.Icon),
			Description:     strings.TrimSpace(in.Description),
			SystemPropsJSON: sysJSON,
			SortOrder:       nextSortOrder(orders),
			CreatedAt:       nowMs,
			UpdatedAt:       nowMs,
			HiddenAt:        hiddenAt,
			DeletedAt:       nil,
		}
		if err := tx.UpsertDatabase(ctx, created); err != nil {
			return err
		}

		// Seed starter properties for the chosen template (none for "blank").
		dbID := created.ID
		var propOrders []string
		for _, spDef := range starterPropsForTemplate(in.Template) {
			cfgJSON := "{}"
			if len(spDef.Options) > 0 {
				raw, _ := json.Marshal(map[string]any{"options": spDef.Options})
				cfgJSON = string(raw)
			}
			so := nextSortOrder(propOrders)
			propOrders = append(propOrders, so)
			if err := tx.UpsertPropertyDef(ctx, model.PropertyDefinition{
				ID:         model.NewUUIDv7(),
				DatabaseID: &dbID,
				Name:       spDef.Name,
				Type:       spDef.Type,
				ConfigJSON: cfgJSON,
				SortOrder:  so,
				CreatedAt:  nowMs,
				UpdatedAt:  nowMs,
				DeletedAt:  nil,
			}); err != nil {
				return err
			}
		}

		// Always start with 1 default Table view (additional Board/Gallery views are added on demand).
		return tx.UpsertView(ctx, model.View{
			ID:               model.NewUUIDv7(),
			DatabaseID:       &dbID,
			Name:             "Table",
			ViewType:         "table",
			FilterJSON:       "{}",
			SortJSON:         "[]",
			VisiblePropsJSON: "[]",
			SortOrder:        "a0",
			CreatedAt:        nowMs,
			UpdatedAt:        nowMs,
			DeletedAt:        nil,
		})
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", created.ID, "upsert")
	return &created, nil
}

// UpdateDatabaseByID updates metadata, folder assignment, or system properties on any Collection.
func (s *Service) UpdateDatabaseByID(ctx context.Context, id string, in UpdateDatabaseInput) (*model.Database, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, &BadRequestError{Message: "database id is required"}
	}
	nowMs := s.nowMs()
	var updated model.Database
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetDatabase(ctx, id)
		if err != nil {
			return err
		}
		if existing == nil || existing.DeletedAt != nil {
			return fmt.Errorf("%w: database %q", ErrNotFound, id)
		}
		updated = *existing
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" {
				n = "Untitled"
			}
			updated.Name = n
		}
		if in.Icon != nil {
			updated.Icon = strings.TrimSpace(*in.Icon)
		}
		if in.Description != nil {
			updated.Description = strings.TrimSpace(*in.Description)
		}
		if in.HasFolderID {
			updated.FolderID = trimStrPtr(in.FolderID)
		}
		if in.SystemPropsJSON != nil {
			updated.SystemPropsJSON = strings.TrimSpace(*in.SystemPropsJSON)
		}
		if in.SortOrder != nil && strings.TrimSpace(*in.SortOrder) != "" {
			updated.SortOrder = strings.TrimSpace(*in.SortOrder)
		}
		if in.Hidden != nil {
			if bool(*in.Hidden) {
				if updated.HiddenAt == nil {
					ts := nowMs
					updated.HiddenAt = &ts
				}
			} else {
				updated.HiddenAt = nil
			}
		}
		updated.UpdatedAt = nowMs
		return tx.UpsertDatabase(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", updated.ID, "upsert")
	return &updated, nil
}

// DeleteDatabaseByID soft-deletes (or permanently deletes, cascading child views,
// property definitions, records and their property values, and templates) a Collection by ID.
func (s *Service) DeleteDatabaseByID(ctx context.Context, id string, permanent bool) (*model.Database, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, &BadRequestError{Message: "database id is required"}
	}
	nowMs := s.nowMs()
	if permanent {
		ws, err := s.loadWorkspaceMetadata(ctx)
		if err != nil {
			return nil, err
		}
		var (
			updated        model.Database
			deletedViewIDs []string
			deletedPropIDs []string
			deletedNoteIDs []string
			deletedTplIDs  []string
		)
		err = s.store.WithTx(ctx, func(tx db.Tx) error {
			existing, err := tx.GetDatabase(ctx, id)
			if err != nil {
				return err
			}
			if existing == nil {
				return fmt.Errorf("%w: database %q", ErrNotFound, id)
			}
			updated = *existing
			views, err := tx.ListViews(ctx)
			if err != nil {
				return err
			}
			for _, v := range views {
				if v.DatabaseID != nil && *v.DatabaseID == id {
					if err := tx.DeleteViewRow(ctx, v.ID); err != nil {
						return err
					}
					deletedViewIDs = append(deletedViewIDs, v.ID)
				}
			}
			propDefs, err := tx.ListPropertyDefs(ctx)
			if err != nil {
				return err
			}
			for _, p := range propDefs {
				if p.ID != model.SysPropTagsID && p.DatabaseID != nil && *p.DatabaseID == id {
					if err := tx.DeleteNotePropertyValuesByProp(ctx, p.ID); err != nil {
						return err
					}
					if err := tx.DeletePropertyDefRow(ctx, p.ID); err != nil {
						return err
					}
					deletedPropIDs = append(deletedPropIDs, p.ID)
				}
			}
			for _, n := range ws.notes {
				if n.DatabaseID != nil && *n.DatabaseID == id {
					if err := tx.DeleteNotePropertyValuesByNote(ctx, n.ID); err != nil {
						return err
					}
					if err := tx.DeleteNoteRow(ctx, n.ID); err != nil {
						return err
					}
					deletedNoteIDs = append(deletedNoteIDs, n.ID)
				}
			}
			tpls, err := tx.ListTemplates(ctx)
			if err != nil {
				return err
			}
			for _, tpl := range tpls {
				if tpl.DatabaseID != nil && *tpl.DatabaseID == id {
					deletedTplIDs = append(deletedTplIDs, tpl.ID)
				}
			}
			if err := tx.DeleteTemplatesByDatabase(ctx, id); err != nil {
				return err
			}
			return tx.DeleteDatabaseRow(ctx, id)
		})
		if err != nil {
			return nil, err
		}
		for _, nid := range deletedNoteIDs {
			s.publish("note", nid, "delete")
		}
		for _, pid := range deletedPropIDs {
			s.publish("property", pid, "delete")
		}
		for _, vid := range deletedViewIDs {
			s.publish("view", vid, "delete")
		}
		for _, tid := range deletedTplIDs {
			s.publish("template", tid, "delete")
		}
		s.publish("database", id, "delete")
		return &updated, nil
	}

	var updated model.Database
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetDatabase(ctx, id)
		if err != nil {
			return err
		}
		if existing == nil {
			return fmt.Errorf("%w: database %q", ErrNotFound, id)
		}
		updated = *existing
		updated.DeletedAt = &nowMs
		updated.UpdatedAt = nowMs
		return tx.UpsertDatabase(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", id, "delete")
	return &updated, nil
}

// DuplicateNote creates a complete copy of a note (including DatabaseID/FolderID, ContentJSON,
// and all active custom property values).
func (s *Service) DuplicateNote(ctx context.Context, idOrPrefix string) (*NoteDetail, error) {
	ws, src, err := s.loadMetadataAndFullNote(ctx, idOrPrefix)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(src.Title)
	if title == "" {
		title = "Untitled"
	}
	title += " (Copy)"
	content := append(json.RawMessage(nil), src.ContentJSON...)
	created, err := s.CreateNote(ctx, CreateNoteInput{
		Title:       title,
		ContentJSON: content,
		FolderID:    src.FolderID,
		DatabaseID:  src.DatabaseID,
		Hidden:      model.FlexBool(src.HiddenAt != nil),
	})
	if err != nil {
		return nil, err
	}
	vals := ws.valsByNote[src.ID]
	for _, pv := range vals {
		if pv.DeletedAt != nil {
			continue
		}
		vj := pv.ValueJSON
		_, _ = s.SetNotePropertyValue(ctx, created.ID, pv.PropertyID, SetPropertyValueInput{
			ValueType: pv.ValueType,
			ValueJSON: &vj,
		})
	}
	return s.GetNote(ctx, created.ID)
}

// EnableDatabase idempotently enables or restores SYS_DEFAULT_DATABASE_ID.
func (s *Service) EnableDatabase(ctx context.Context, in EnableDatabaseInput) (*model.Database, error) {
	nowMs := s.nowMs()
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		return ensureDefaultDatabaseTx(ctx, tx, nowMs, in)
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", model.SysDefaultDatabaseID, "upsert")
	return s.store.GetDatabase(ctx, model.SysDefaultDatabaseID)
}

// UpdateDatabase updates metadata on SYS_DEFAULT_DATABASE_ID.
func (s *Service) UpdateDatabase(ctx context.Context, in UpdateDatabaseInput) (*model.Database, error) {
	nowMs := s.nowMs()
	var updated model.Database
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetDatabase(ctx, model.SysDefaultDatabaseID)
		if err != nil {
			return err
		}
		if existing == nil || existing.DeletedAt != nil {
			return fmt.Errorf("%w: default database is not enabled", ErrNotFound)
		}
		updated = *existing
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" {
				n = "Untitled"
			}
			updated.Name = n
		}
		if in.Icon != nil {
			updated.Icon = strings.TrimSpace(*in.Icon)
		}
		if in.Description != nil {
			updated.Description = strings.TrimSpace(*in.Description)
		}
		if in.SortOrder != nil && strings.TrimSpace(*in.SortOrder) != "" {
			updated.SortOrder = strings.TrimSpace(*in.SortOrder)
		}
		if in.Hidden != nil {
			if bool(*in.Hidden) {
				if updated.HiddenAt == nil {
					ts := nowMs
					updated.HiddenAt = &ts
				}
			} else {
				updated.HiddenAt = nil
			}
		}
		updated.UpdatedAt = nowMs
		return tx.UpsertDatabase(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", model.SysDefaultDatabaseID, "upsert")
	return &updated, nil
}

// DisableDatabase soft-hides SYS_DEFAULT_DATABASE_ID without deleting notes.
func (s *Service) DisableDatabase(ctx context.Context) (*model.Database, error) {
	nowMs := s.nowMs()
	var updated model.Database
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetDatabase(ctx, model.SysDefaultDatabaseID)
		if err != nil {
			return err
		}
		if existing == nil {
			return fmt.Errorf("%w: default database not found", ErrNotFound)
		}
		updated = *existing
		updated.DeletedAt = &nowMs
		updated.UpdatedAt = nowMs
		return tx.UpsertDatabase(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("database", model.SysDefaultDatabaseID, "delete")
	return &updated, nil
}

func ensureDefaultDatabaseTx(ctx context.Context, tx db.Tx, nowMs int64, in EnableDatabaseInput) error {
	existing, err := tx.GetDatabase(ctx, model.SysDefaultDatabaseID)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if existing != nil && existing.Name != "" {
			name = existing.Name
		} else {
			name = model.SysDefaultDatabaseName
		}
	}
	icon := strings.TrimSpace(in.Icon)
	if icon == "" && existing != nil {
		icon = existing.Icon
	}
	desc := strings.TrimSpace(in.Description)
	if desc == "" && existing != nil {
		desc = existing.Description
	}
	createdAt := nowMs
	sortOrder := "a0"
	if existing != nil {
		createdAt = existing.CreatedAt
		if existing.SortOrder != "" {
			sortOrder = existing.SortOrder
		}
	}
	if err := tx.UpsertDatabase(ctx, model.Database{
		ID:          model.SysDefaultDatabaseID,
		Name:        name,
		Icon:        icon,
		Description: desc,
		SortOrder:   sortOrder,
		CreatedAt:   createdAt,
		UpdatedAt:   nowMs,
		DeletedAt:   nil,
	}); err != nil {
		return err
	}

	// Ensure a default table view exists for the database if none are active.
	views, err := tx.ListViews(ctx)
	if err != nil {
		return err
	}
	hasDBView := false
	for _, v := range views {
		if v.DeletedAt == nil && v.DatabaseID != nil && *v.DatabaseID == model.SysDefaultDatabaseID {
			hasDBView = true
			break
		}
	}
	if !hasDBView {
		dbID := model.SysDefaultDatabaseID
		if err := tx.UpsertView(ctx, model.View{
			ID:               model.NewUUIDv7(),
			DatabaseID:       &dbID,
			Name:             "Table",
			ViewType:         "table",
			FilterJSON:       "{}",
			SortJSON:         "[]",
			VisiblePropsJSON: "[]",
			SortOrder:        "a0",
			CreatedAt:        nowMs,
			UpdatedAt:        nowMs,
			DeletedAt:        nil,
		}); err != nil {
			return err
		}
	}
	return nil
}

// --- Write Operations: Property Definitions & Values ---

var validPropertyTypes = map[string]bool{
	"text":         true,
	"number":       true,
	"select":       true,
	"multi_select": true,
	"status":       true,
	"date":         true,
	"checkbox":     true,
	"url":          true,
	"email":        true,
	"phone":        true,
	"created_time":     true,
	"updated_time":     true,
	"last_edited_time": true,
}

func normalizePropertyTypeKey(raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == "last_edited_time" {
		return model.PropTypeUpdatedTime
	}
	return t
}

func defaultStatusOptions() []PropertyOption {
	return []PropertyOption{
		{ID: "opt_not_started", Label: "Not started", Color: "slate", Group: model.StatusGroupTodo},
		{ID: "opt_in_progress", Label: "In progress", Color: "blue", Group: model.StatusGroupInProgress},
		{ID: "opt_done", Label: "Done", Color: "green", Group: model.StatusGroupComplete},
	}
}

func ensureDefaultStatusConfigJSON(cfgStr string) string {
	trimmed := strings.TrimSpace(cfgStr)
	if trimmed == "" || trimmed == "{}" {
		raw, err := json.Marshal(map[string]any{"options": defaultStatusOptions()})
		if err == nil {
			return string(raw)
		}
		return cfgStr
	}
	if len(parsePropertyConfig(trimmed).Options) > 0 {
		return cfgStr
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && obj != nil {
		obj["options"] = defaultStatusOptions()
		if raw, err := json.Marshal(obj); err == nil {
			return string(raw)
		}
	}
	return cfgStr
}

func (s *Service) CreateProperty(ctx context.Context, in CreatePropertyInput) (*model.PropertyDefinition, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, &BadRequestError{Message: "property name is required"}
	}
	propType := normalizePropertyTypeKey(in.Type)
	if !validPropertyTypes[propType] {
		return nil, &BadRequestError{Message: fmt.Sprintf("unsupported property type %q", in.Type)}
	}
	cfgStr, err := normalizeJSONStringField(in.ConfigJSON, "{}")
	if err != nil {
		return nil, &BadRequestError{Message: "invalid config_json: " + err.Error()}
	}
	if propType == "status" {
		cfgStr = ensureDefaultStatusConfigJSON(cfgStr)
	}

	nowMs := s.nowMs()
	var created model.PropertyDefinition
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		defs, err := tx.ListPropertyDefs(ctx)
		if err != nil {
			return err
		}
		var orders []string
		for _, d := range defs {
			if d.DeletedAt == nil && ptrEqual(d.DatabaseID, in.DatabaseID) {
				orders = append(orders, d.SortOrder)
			}
		}
		sortOrder := strings.TrimSpace(in.SortOrder)
		if sortOrder == "" {
			sortOrder = nextSortOrder(orders)
		}
		id := strings.TrimSpace(in.ID)
		if id == "" {
			id = model.NewUUIDv7()
		}
		created = model.PropertyDefinition{
			ID:         id,
			DatabaseID: trimStrPtr(in.DatabaseID),
			Name:       name,
			Type:       propType,
			ConfigJSON: cfgStr,
			SortOrder:  sortOrder,
			CreatedAt:  nowMs,
			UpdatedAt:  nowMs,
			DeletedAt:  nil,
		}
		return tx.UpsertPropertyDef(ctx, created)
	})
	if err != nil {
		return nil, err
	}
	s.publish("property", created.ID, "upsert")
	return &created, nil
}

func (s *Service) UpdateProperty(ctx context.Context, id string, in UpdatePropertyInput) (*model.PropertyDefinition, error) {
	nowMs := s.nowMs()
	var updated model.PropertyDefinition
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetPropertyDef(ctx, id)
		if err != nil {
			return err
		}
		if existing == nil || existing.DeletedAt != nil {
			return fmt.Errorf("%w: property %q", ErrNotFound, id)
		}
		updated = *existing
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" {
				return &BadRequestError{Message: "property name cannot be empty"}
			}
			updated.Name = n
		}
		if in.Type != nil {
			t := normalizePropertyTypeKey(*in.Type)
			if !validPropertyTypes[t] {
				return &BadRequestError{Message: fmt.Sprintf("unsupported property type %q", *in.Type)}
			}
			updated.Type = t
		}
		if in.ConfigJSON != nil {
			cfgStr, err := normalizeJSONStringField(*in.ConfigJSON, "{}")
			if err != nil {
				return &BadRequestError{Message: "invalid config_json: " + err.Error()}
			}
			updated.ConfigJSON = cfgStr
		}
		if in.SortOrder != nil && strings.TrimSpace(*in.SortOrder) != "" {
			updated.SortOrder = strings.TrimSpace(*in.SortOrder)
		}
		updated.UpdatedAt = nowMs
		return tx.UpsertPropertyDef(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("property", updated.ID, "upsert")
	return &updated, nil
}

func (s *Service) DeleteProperty(ctx context.Context, id string, permanent bool) error {
	if id == model.SysPropTagsID {
		return &BadRequestError{Message: "built-in Tags property cannot be deleted"}
	}
	nowMs := s.nowMs()
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetPropertyDef(ctx, id)
		if err != nil {
			return err
		}
		if existing == nil {
			return fmt.Errorf("%w: property %q", ErrNotFound, id)
		}
		if permanent {
			if err := tx.DeleteNotePropertyValuesByProp(ctx, id); err != nil {
				return err
			}
			return tx.DeletePropertyDefRow(ctx, id)
		}
		deleted := *existing
		deleted.DeletedAt = &nowMs
		deleted.UpdatedAt = nowMs
		return tx.UpsertPropertyDef(ctx, deleted)
	})
	if err != nil {
		return err
	}
	s.publish("property", id, "delete")
	return nil
}

// SetNotePropertyValue upserts one (note_id, property_id) value.
// Accepts either {value_type?, value_json: "<json-string>"} or {value_type?, value: <json>}.
func (s *Service) SetNotePropertyValue(ctx context.Context, noteIDOrPrefix, propID string, in SetPropertyValueInput) (*model.NotePropertyValue, error) {
	noteID, err := s.resolveNoteIDFast(ctx, noteIDOrPrefix)
	if err != nil {
		return nil, err
	}

	nowMs := s.nowMs()
	var saved model.NotePropertyValue
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		def, err := tx.GetPropertyDef(ctx, propID)
		if err != nil {
			return err
		}
		if def == nil || def.DeletedAt != nil {
			return fmt.Errorf("%w: property %q", ErrNotFound, propID)
		}
		valueType := strings.TrimSpace(in.ValueType)
		if valueType == "" {
			valueType = def.Type
		}
		if !validPropertyTypes[valueType] {
			return &BadRequestError{Message: fmt.Sprintf("unsupported value_type %q", valueType)}
		}

		var valueJSON string
		switch {
		case in.ValueJSON != nil:
			valueJSON = *in.ValueJSON
			if valueType == "multi_select" {
				// Canonicalize multi_select into a clean JSON string array.
				ids := extractActiveMultiSelectIDs(valueJSON)
				if ids == nil {
					ids = []string{}
				}
				raw, _ := json.Marshal(ids)
				valueJSON = string(raw)
			} else if trimmed := strings.TrimSpace(valueJSON); trimmed == "" {
				valueJSON = `""`
			} else if !json.Valid([]byte(trimmed)) {
				raw, _ := json.Marshal(trimmed)
				valueJSON = string(raw)
			}
		case in.HasValue:
			valueJSON = canonicalizePropertyRawValue(valueType, in.Value)
		default:
			return &BadRequestError{Message: "value_json or value is required"}
		}

		saved = model.NotePropertyValue{
			NoteID:     noteID,
			PropertyID: propID,
			ValueType:  valueType,
			ValueJSON:  valueJSON,
			UpdatedAt:  nowMs,
			DeletedAt:  nil,
		}
		return tx.UpsertNotePropertyValue(ctx, saved)
	})
	if err != nil {
		return nil, err
	}
	s.publish("property_value", noteID+":"+propID, "upsert")
	return &saved, nil
}

func (s *Service) DeleteNotePropertyValue(ctx context.Context, noteIDOrPrefix, propID string) (string, error) {
	noteID, err := s.resolveNoteIDFast(ctx, noteIDOrPrefix)
	if err != nil {
		return "", err
	}
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.DeleteNotePropertyValueRow(ctx, noteID, propID)
	})
	if err != nil {
		return "", err
	}
	s.publish("property_value", noteID+":"+propID, "delete")
	return noteID, nil
}

func canonicalizePropertyRawValue(valueType string, rawVal json.RawMessage) string {
	if valueType == "multi_select" {
		ids := extractActiveMultiSelectIDs(string(rawVal))
		if ids == nil {
			ids = []string{}
		}
		raw, _ := json.Marshal(ids)
		return string(raw)
	}
	trimmed := strings.TrimSpace(string(rawVal))
	if trimmed == "" {
		return "null"
	}
	if !json.Valid([]byte(trimmed)) {
		raw, _ := json.Marshal(trimmed)
		return string(raw)
	}
	return trimmed
}

func dedupeTrimmedIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func listNoteDBMembershipTx(ctx context.Context, tx db.Tx, ids []string) (map[string]*string, error) {
	if lister, ok := tx.(noteDBMembershipTxLister); ok {
		return lister.ListNoteDatabaseIDs(ctx, ids)
	}
	out := make(map[string]*string, len(ids))
	for _, id := range ids {
		n, err := tx.GetNote(ctx, id)
		if err != nil {
			return nil, err
		}
		if n != nil {
			out[n.ID] = n.DatabaseID
		}
	}
	return out, nil
}

// BatchUpdateNoteTags adds and/or removes global tags (SysPropTagsID) across noteIDs inside a single
// write transaction using targeted lookups, returning the count of notes whose active tag list changed
// and emitting a single workspace summary event on commit.
func (s *Service) BatchUpdateNoteTags(ctx context.Context, noteIDs []string, addTags, removeTags []string) (updated int, err error) {
	uniqueIDs := dedupeTrimmedIDs(noteIDs)
	if len(uniqueIDs) == 0 {
		return 0, nil
	}
	hasAdd := false
	for _, raw := range addTags {
		if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#")) != "" {
			hasAdd = true
			break
		}
	}
	rmSet := buildRemoveTagIDSet(removeTags)
	if !hasAdd && len(rmSet) == 0 {
		return 0, nil
	}

	nowMs := s.nowMs()
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		updated = 0
		membership, err := listNoteDBMembershipTx(ctx, tx, uniqueIDs)
		if err != nil {
			return err
		}
		targetIDs := make([]string, 0, len(membership))
		for _, id := range uniqueIDs {
			if _, exists := membership[id]; exists {
				targetIDs = append(targetIDs, id)
			}
		}
		if len(targetIDs) == 0 {
			return nil
		}

		var addIDs []string
		if hasAdd {
			addIDs, err = ensureTagOptionsTx(ctx, tx, addTags, nowMs)
			if err != nil {
				return err
			}
		}

		curByNote := make(map[string]model.NotePropertyValue, len(targetIDs))
		if batcher, ok := tx.(activePropValuesByNotesPropTxLister); ok {
			vals, err := batcher.ListActiveNotePropertyValuesByNotesAndProp(ctx, targetIDs, model.SysPropTagsID)
			if err != nil {
				return err
			}
			for _, pv := range vals {
				if pv.DeletedAt == nil {
					curByNote[pv.NoteID] = pv
				}
			}
		} else {
			for _, nid := range targetIDs {
				pv, err := tx.GetNotePropertyValue(ctx, nid, model.SysPropTagsID)
				if err != nil {
					return err
				}
				if pv != nil && pv.DeletedAt == nil {
					curByNote[nid] = *pv
				}
			}
		}

		for _, nid := range targetIDs {
			existing, hasActive := curByNote[nid]
			var curIDs []string
			if hasActive {
				curIDs = extractActiveMultiSelectIDs(existing.ValueJSON)
			}
			next := computeNextTagIDs(curIDs, addIDs, rmSet)
			if hasActive && slices.Equal(curIDs, next) {
				continue
			}
			if !hasActive && len(next) == 0 {
				continue
			}
			raw, _ := json.Marshal(next)
			if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
				NoteID:     nid,
				PropertyID: model.SysPropTagsID,
				ValueType:  "multi_select",
				ValueJSON:  string(raw),
				UpdatedAt:  nowMs,
				DeletedAt:  nil,
			}); err != nil {
				return err
			}
			updated++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if updated > 0 {
		s.publish("workspace", "", "upsert")
	}
	return updated, nil
}

// BatchSetNotePropertyValue validates the collection property definition and note ownership once for dbID,
// upserts propID to valueJSON across all noteIDs in a single write transaction, and emits one summary event.
func (s *Service) BatchSetNotePropertyValue(ctx context.Context, dbID string, noteIDs []string, propID string, valueJSON json.RawMessage) ([]model.NotePropertyValue, error) {
	dbID = strings.TrimSpace(dbID)
	if dbID == "" {
		return nil, &BadRequestError{Message: "database id is required"}
	}
	propID = strings.TrimSpace(propID)
	if propID == "" {
		return nil, &BadRequestError{Message: "property id is required"}
	}
	uniqueIDs := dedupeTrimmedIDs(noteIDs)
	if len(uniqueIDs) == 0 {
		return []model.NotePropertyValue{}, nil
	}

	nowMs := s.nowMs()
	var saved []model.NotePropertyValue
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		dbRec, err := tx.GetDatabase(ctx, dbID)
		if err != nil {
			return err
		}
		if dbRec == nil || dbRec.DeletedAt != nil {
			return fmt.Errorf("%w: collection %q", ErrNotFound, dbID)
		}
		def, err := tx.GetPropertyDef(ctx, propID)
		if err != nil {
			return err
		}
		if def == nil || def.DeletedAt != nil {
			return fmt.Errorf("%w: property %q", ErrNotFound, propID)
		}
		if def.ID != model.SysPropTagsID && (def.DatabaseID == nil || *def.DatabaseID != dbID) {
			return &BadRequestError{Message: fmt.Sprintf("property %q does not belong to collection %q", propID, dbID)}
		}
		if model.IsComputedTimestampPropType(def.Type) {
			return &BadRequestError{Message: fmt.Sprintf("property %q (%s) is a read-only system timestamp", def.Name, def.Type)}
		}
		if !validPropertyTypes[def.Type] {
			return &BadRequestError{Message: fmt.Sprintf("unsupported value_type %q", def.Type)}
		}

		canonical := canonicalizePropertyRawValue(def.Type, valueJSON)
		membership, err := listNoteDBMembershipTx(ctx, tx, uniqueIDs)
		if err != nil {
			return err
		}
		for _, nid := range uniqueIDs {
			ownerDB, exists := membership[nid]
			if !exists {
				return fmt.Errorf("%w: note %q", ErrNotFound, nid)
			}
			if ownerDB == nil || *ownerDB != dbID {
				return &BadRequestError{Message: fmt.Sprintf("note %q does not belong to collection %q", nid, dbID)}
			}
		}

		saved = make([]model.NotePropertyValue, 0, len(uniqueIDs))
		for _, nid := range uniqueIDs {
			pv := model.NotePropertyValue{
				NoteID:     nid,
				PropertyID: propID,
				ValueType:  def.Type,
				ValueJSON:  canonical,
				UpdatedAt:  nowMs,
				DeletedAt:  nil,
			}
			if err := tx.UpsertNotePropertyValue(ctx, pv); err != nil {
				return err
			}
			saved = append(saved, pv)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.publish("property_value", dbID, "upsert")
	return saved, nil
}

// --- Write Operations: Views ---

func (s *Service) CreateView(ctx context.Context, in CreateViewInput) (*model.View, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, &BadRequestError{Message: "view name is required"}
	}
	viewType := strings.TrimSpace(in.ViewType)
	if viewType == "" {
		viewType = "table"
	}
	filterStr, err := normalizeJSONStringField(in.FilterJSON, "{}")
	if err != nil {
		return nil, &BadRequestError{Message: "invalid filter_json: " + err.Error()}
	}
	sortStr, err := normalizeJSONStringField(in.SortJSON, "[]")
	if err != nil {
		return nil, &BadRequestError{Message: "invalid sort_json: " + err.Error()}
	}
	visStr, err := normalizeJSONStringField(in.VisiblePropsJSON, "[]")
	if err != nil {
		return nil, &BadRequestError{Message: "invalid visible_props_json: " + err.Error()}
	}

	nowMs := s.nowMs()
	var created model.View
	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		views, err := tx.ListViews(ctx)
		if err != nil {
			return err
		}
		var orders []string
		for _, v := range views {
			if v.DeletedAt == nil && ptrEqual(v.DatabaseID, in.DatabaseID) {
				orders = append(orders, v.SortOrder)
			}
		}
		sortOrder := strings.TrimSpace(in.SortOrder)
		if sortOrder == "" {
			sortOrder = nextSortOrder(orders)
		}
		id := strings.TrimSpace(in.ID)
		if id == "" {
			id = model.NewUUIDv7()
		}
		created = model.View{
			ID:               id,
			DatabaseID:       trimStrPtr(in.DatabaseID),
			Name:             name,
			ViewType:         viewType,
			FilterJSON:       filterStr,
			SortJSON:         sortStr,
			VisiblePropsJSON: visStr,
			SortOrder:        sortOrder,
			CreatedAt:        nowMs,
			UpdatedAt:        nowMs,
			DeletedAt:        nil,
		}
		return tx.UpsertView(ctx, created)
	})
	if err != nil {
		return nil, err
	}
	s.publish("view", created.ID, "upsert")
	return &created, nil
}

func (s *Service) UpdateView(ctx context.Context, id string, in UpdateViewInput) (*model.View, error) {
	nowMs := s.nowMs()
	var updated model.View
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetView(ctx, id)
		if err != nil {
			return err
		}
		if existing == nil || existing.DeletedAt != nil {
			return fmt.Errorf("%w: view %q", ErrNotFound, id)
		}
		updated = *existing
		if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
			updated.Name = strings.TrimSpace(*in.Name)
		}
		if in.ViewType != nil && strings.TrimSpace(*in.ViewType) != "" {
			updated.ViewType = strings.TrimSpace(*in.ViewType)
		}
		if in.FilterJSON != nil {
			s, err := normalizeJSONStringField(*in.FilterJSON, "{}")
			if err != nil {
				return &BadRequestError{Message: "invalid filter_json: " + err.Error()}
			}
			updated.FilterJSON = s
		}
		if in.SortJSON != nil {
			s, err := normalizeJSONStringField(*in.SortJSON, "[]")
			if err != nil {
				return &BadRequestError{Message: "invalid sort_json: " + err.Error()}
			}
			updated.SortJSON = s
		}
		if in.VisiblePropsJSON != nil {
			s, err := normalizeJSONStringField(*in.VisiblePropsJSON, "[]")
			if err != nil {
				return &BadRequestError{Message: "invalid visible_props_json: " + err.Error()}
			}
			updated.VisiblePropsJSON = s
		}
		if in.SortOrder != nil && strings.TrimSpace(*in.SortOrder) != "" {
			updated.SortOrder = strings.TrimSpace(*in.SortOrder)
		}
		updated.UpdatedAt = nowMs
		return tx.UpsertView(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("view", updated.ID, "upsert")
	return &updated, nil
}

// UpdateViewVisibleProps persists per-view property visibility JSON onto views.visible_props_json
// and publishes a database change event so active Collection views reload cleanly.
func (s *Service) UpdateViewVisibleProps(ctx context.Context, viewID string, visiblePropsJSON json.RawMessage) (*model.View, error) {
	updated, err := s.UpdateView(ctx, viewID, UpdateViewInput{
		VisiblePropsJSON: &visiblePropsJSON,
	})
	if err != nil {
		return nil, err
	}
	dbID := updated.ID
	if updated.DatabaseID != nil && strings.TrimSpace(*updated.DatabaseID) != "" {
		dbID = strings.TrimSpace(*updated.DatabaseID)
	}
	s.publish("database", dbID, "upsert")
	return updated, nil
}

func (s *Service) DeleteView(ctx context.Context, id string, permanent bool) error {
	nowMs := s.nowMs()
	err := s.store.WithTx(ctx, func(tx db.Tx) error {
		existing, err := tx.GetView(ctx, id)
		if err != nil {
			return err
		}
		if existing == nil {
			return fmt.Errorf("%w: view %q", ErrNotFound, id)
		}
		if permanent {
			return tx.DeleteViewRow(ctx, id)
		}
		deleted := *existing
		deleted.DeletedAt = &nowMs
		deleted.UpdatedAt = nowMs
		return tx.UpsertView(ctx, deleted)
	})
	if err != nil {
		return err
	}
	s.publish("view", id, "delete")
	return nil
}

// --- Tag & Property Transaction Helpers ---

func ensureTagOptionsTx(ctx context.Context, tx db.Tx, labels []string, nowMs int64) ([]string, error) {
	def, err := tx.GetPropertyDef(ctx, model.SysPropTagsID)
	if err != nil {
		return nil, err
	}
	if def == nil {
		def = &model.PropertyDefinition{
			ID:         model.SysPropTagsID,
			DatabaseID: nil,
			Name:       model.SysPropTagsName,
			Type:       "multi_select",
			ConfigJSON: `{"options":{}}`,
			SortOrder:  "a0",
			CreatedAt:  nowMs,
			UpdatedAt:  nowMs,
		}
	}
	cfg := parsePropertyConfig(def.ConfigJSON)
	if cfg.Options == nil {
		cfg.Options = make(map[string]PropertyOption)
	}

	existingOrders := make([]string, 0, len(cfg.Options))
	for _, opt := range cfg.Options {
		existingOrders = append(existingOrders, opt.Order)
	}

	changed := false
	resolvedIDs := make([]string, 0, len(labels))
	seen := make(map[string]struct{}, len(labels))

	for _, raw := range labels {
		trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
		if trimmed == "" {
			continue
		}
		// Allow passing an existing option ID directly.
		if _, exists := cfg.Options[trimmed]; exists {
			if _, dup := seen[trimmed]; !dup {
				seen[trimmed] = struct{}{}
				resolvedIDs = append(resolvedIDs, trimmed)
			}
			continue
		}
		optID, err := model.TagOptionID(trimmed)
		if err != nil {
			continue
		}
		if _, exists := cfg.Options[optID]; !exists {
			order := nextSortOrder(existingOrders)
			existingOrders = append(existingOrders, order)
			color := tagPalette[len(cfg.Options)%len(tagPalette)]
			cfg.Options[optID] = PropertyOption{
				ID:    optID,
				Label: trimmed,
				Color: color,
				Order: order,
			}
			changed = true
		}
		if _, dup := seen[optID]; !dup {
			seen[optID] = struct{}{}
			resolvedIDs = append(resolvedIDs, optID)
		}
	}

	if changed {
		rawCfg, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		def.ConfigJSON = string(rawCfg)
		def.UpdatedAt = nowMs
		def.DeletedAt = nil
		if err := tx.UpsertPropertyDef(ctx, *def); err != nil {
			return nil, err
		}
	}
	return resolvedIDs, nil
}

func setNoteTagsTx(ctx context.Context, tx db.Tx, noteID string, tags []string, nowMs int64) error {
	ids, err := ensureTagOptionsTx(ctx, tx, tags, nowMs)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(ids)
	return tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
		NoteID:     noteID,
		PropertyID: model.SysPropTagsID,
		ValueType:  "multi_select",
		ValueJSON:  string(raw),
		UpdatedAt:  nowMs,
		DeletedAt:  nil,
	})
}

func mutateNoteTagsTx(ctx context.Context, tx db.Tx, noteID string, addTags, removeTags []string, nowMs int64) error {
	var curIDs []string
	existing, err := tx.GetNotePropertyValue(ctx, noteID, model.SysPropTagsID)
	if err != nil {
		return err
	}
	if existing != nil && existing.DeletedAt == nil {
		curIDs = extractActiveMultiSelectIDs(existing.ValueJSON)
	}

	addIDs, err := ensureTagOptionsTx(ctx, tx, addTags, nowMs)
	if err != nil {
		return err
	}
	rmSet := buildRemoveTagIDSet(removeTags)
	next := computeNextTagIDs(curIDs, addIDs, rmSet)

	raw, _ := json.Marshal(next)
	return tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
		NoteID:     noteID,
		PropertyID: model.SysPropTagsID,
		ValueType:  "multi_select",
		ValueJSON:  string(raw),
		UpdatedAt:  nowMs,
		DeletedAt:  nil,
	})
}

func buildRemoveTagIDSet(removeTags []string) map[string]struct{} {
	rmSet := make(map[string]struct{}, len(removeTags))
	for _, raw := range removeTags {
		trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
		if trimmed == "" {
			continue
		}
		rmSet[trimmed] = struct{}{}
		if optID, err := model.TagOptionID(trimmed); err == nil {
			rmSet[optID] = struct{}{}
		}
	}
	return rmSet
}

func computeNextTagIDs(curIDs, addIDs []string, rmSet map[string]struct{}) []string {
	next := make([]string, 0, len(curIDs)+len(addIDs))
	seen := make(map[string]struct{}, len(curIDs)+len(addIDs))
	for _, id := range curIDs {
		if _, rm := rmSet[id]; rm {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		next = append(next, id)
	}
	for _, id := range addIDs {
		if _, rm := rmSet[id]; rm {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		next = append(next, id)
	}
	return next
}

func applyPropertiesMapTx(ctx context.Context, tx db.Tx, noteID string, props map[string]any, nowMs int64) error {
	for propID, rawVal := range props {
		def, err := tx.GetPropertyDef(ctx, propID)
		if err != nil {
			return err
		}
		if def == nil || def.DeletedAt != nil {
			continue
		}
		if model.IsComputedTimestampPropType(def.Type) {
			continue
		}
		if rawVal == nil {
			if err := tx.DeleteNotePropertyValueRow(ctx, noteID, propID); err != nil {
				return err
			}
			continue
		}
		var valJSON string
		if def.Type == "multi_select" {
			switch v := rawVal.(type) {
			case string:
				ids := extractActiveMultiSelectIDs(v)
				if ids == nil {
					ids = []string{}
				}
				b, _ := json.Marshal(ids)
				valJSON = string(b)
			default:
				b, err := json.Marshal(rawVal)
				if err != nil {
					return err
				}
				ids := extractActiveMultiSelectIDs(string(b))
				if ids == nil {
					ids = []string{}
				}
				enc, _ := json.Marshal(ids)
				valJSON = string(enc)
			}
		} else if s, ok := rawVal.(string); ok &&
			def.Type != "text" && def.Type != "url" && def.Type != "email" && def.Type != "phone" &&
			def.Type != "date" && def.Type != "select" && def.Type != "status" &&
			json.Valid([]byte(s)) {
			valJSON = s
		} else {
			b, err := json.Marshal(rawVal)
			if err != nil {
				return err
			}
			valJSON = string(b)
		}
		if err := tx.UpsertNotePropertyValue(ctx, model.NotePropertyValue{
			NoteID:     noteID,
			PropertyID: propID,
			ValueType:  def.Type,
			ValueJSON:  valJSON,
			UpdatedAt:  nowMs,
			DeletedAt:  nil,
		}); err != nil {
			return err
		}
	}
	return nil
}

// --- Scope & Helpers ---

func matchesScope(ws *workspaceSnapshot, n model.Note, scope string, folderSet map[string]bool) bool {
	if scope == "trash" {
		return n.DeletedAt != nil
	}
	if n.DeletedAt != nil {
		return false
	}
	switch scope {
	case "all", "":
		if len(folderSet) > 0 {
			if n.DatabaseID != nil {
				return false
			}
			eff := ws.resolveNoteFolder(n.FolderID)
			return eff != nil && folderSet[*eff]
		}
		return true
	case "inbox":
		return n.DatabaseID == nil && ws.resolveNoteFolder(n.FolderID) == nil
	case "folder":
		if n.DatabaseID != nil {
			return false
		}
		eff := ws.resolveNoteFolder(n.FolderID)
		return eff != nil && folderSet[*eff]
	case "database":
		return n.DatabaseID != nil
	case "pinned":
		return bool(n.Pinned)
	default:
		return true
	}
}

func noteHasTag(ws *workspaceSnapshot, noteID, tagID string) bool {
	for _, id := range ws.noteTagIDs(noteID) {
		if id == tagID {
			return true
		}
	}
	return false
}

func clampPagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func ptrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func trimStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return nil
	}
	return &s
}

func normalizeJSONStringField(raw json.RawMessage, fallback string) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return fallback, nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal([]byte(trimmed), &s); err != nil {
			return "", err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return fallback, nil
		}
		if !json.Valid([]byte(s)) {
			return "", fmt.Errorf("string is not valid JSON")
		}
		return s, nil
	}
	if !json.Valid([]byte(trimmed)) {
		return "", fmt.Errorf("value is not valid JSON")
	}
	return trimmed, nil
}

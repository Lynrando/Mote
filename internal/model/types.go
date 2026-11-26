package model

import (
	"encoding/json"
	"fmt"
)

// FlexBool unmarshals JSON booleans as well as numeric 0/1 values, and marshals as JSON boolean.
type FlexBool bool

func (b *FlexBool) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "true", "1":
		*b = true
		return nil
	case "false", "0", "null":
		*b = false
		return nil
	default:
		return fmt.Errorf("invalid boolean value: %s", string(data))
	}
}

func (b FlexBool) MarshalJSON() ([]byte, error) {
	if b {
		return []byte("true"), nil
	}
	return []byte("false"), nil
}

// InstanceMeta stores the unique server instance fingerprint and minimum retained sync cursor.
type InstanceMeta struct {
	InstanceID      string `json:"instance_id"`
	MinAvailableSeq int64  `json:"min_available_seq"`
	CreatedAt       int64  `json:"created_at"`
}

// Device represents a registered client device.
type Device struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Platform      string  `json:"platform"`
	TokenHash     *string `json:"-"`
	LastPulledSeq int64   `json:"last_pulled_seq"`
	LastSeenAt    int64   `json:"last_seen_at"`
	CreatedAt     int64   `json:"created_at"`
	RevokedAt     *int64  `json:"revoked_at,omitempty"`
}

// Database represents a flat database collection (0 or 1 active in MVP).
type Database struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Icon        string  `json:"icon"`
	Description string  `json:"description"`
	SortOrder   string  `json:"sort_order"`
	CreatedAt   int64   `json:"created_at"`
	UpdatedHLC  string  `json:"updated_hlc"`
	DeletedAt   *int64  `json:"deleted_at"`
	DeletedHLC  *string `json:"deleted_hlc"`
	ServerSeq   int64   `json:"server_seq,omitempty"`
}

// Folder represents a hierarchical folder for non-database notes.
type Folder struct {
	ID         string  `json:"id"`
	ParentID   *string `json:"parent_id"`
	Name       string  `json:"name"`
	Icon       string  `json:"icon"`
	SortOrder  string  `json:"sort_order"`
	CreatedAt  int64   `json:"created_at"`
	UpdatedHLC string  `json:"updated_hlc"`
	ParentHLC  string  `json:"parent_hlc"`
	NameHLC    string  `json:"name_hlc"`
	SortHLC    string  `json:"sort_hlc"`
	DeletedAt  *int64  `json:"deleted_at"`
	DeletedHLC *string `json:"deleted_hlc"`
	RevivedHLC *string `json:"revived_hlc"`
	ServerSeq  int64   `json:"server_seq,omitempty"`
}

// PropertyDefinition defines a global (DatabaseID == nil) or database-scoped property.
type PropertyDefinition struct {
	ID            string  `json:"id"`
	DatabaseID    *string `json:"database_id"`
	Name          string  `json:"name"`
	Type          string  `json:"type"`
	ConfigJSON    string  `json:"config_json"`
	SortOrder     string  `json:"sort_order"`
	SchemaVersion int     `json:"schema_version"`
	CreatedAt     int64   `json:"created_at"`
	UpdatedHLC    string  `json:"updated_hlc"`
	DeletedAt     *int64  `json:"deleted_at"`
	DeletedHLC    *string `json:"deleted_hlc"`
	ServerSeq     int64   `json:"server_seq,omitempty"`
}

// View represents a saved filter/sort view.
type View struct {
	ID               string  `json:"id"`
	DatabaseID       *string `json:"database_id"`
	Name             string  `json:"name"`
	ViewType         string  `json:"view_type"`
	FilterJSON       string  `json:"filter_json"`
	SortJSON         string  `json:"sort_json"`
	VisiblePropsJSON string  `json:"visible_props_json"`
	SortOrder        string  `json:"sort_order"`
	CreatedAt        int64   `json:"created_at"`
	UpdatedHLC       string  `json:"updated_hlc"`
	DeletedAt        *int64  `json:"deleted_at"`
	DeletedHLC       *string `json:"deleted_hlc"`
	ServerSeq        int64   `json:"server_seq,omitempty"`
}

// Note represents note metadata and plain-text search projection.
type Note struct {
	ID            string   `json:"id"`
	FolderID      *string  `json:"folder_id"`
	DatabaseID    *string  `json:"database_id"`
	PlacementHLC  string   `json:"placement_hlc"`
	Title         string   `json:"title"`
	PlainText     string   `json:"plain_text"`
	Excerpt       string   `json:"excerpt"`
	CoverBlobHash string   `json:"cover_blob_hash"`
	Pinned        FlexBool `json:"pinned"`
	CreatedAt     int64    `json:"created_at"`
	UpdatedHLC    string   `json:"updated_hlc"`
	TitleHLC      string   `json:"title_hlc"`
	PinnedHLC     string   `json:"pinned_hlc"`
	ProjectionHLC string   `json:"projection_hlc"`
	DeletedAt     *int64   `json:"deleted_at"`
	DeletedHLC    *string  `json:"deleted_hlc"`
	RevivedHLC    *string  `json:"revived_hlc"`
	ServerSeq     int64    `json:"server_seq,omitempty"`
}

// NotePropertyValue represents one (note_id, property_id) cell value.
type NotePropertyValue struct {
	NoteID     string `json:"note_id"`
	PropertyID string `json:"property_id"`
	ValueType  string `json:"value_type"`
	ValueJSON  string `json:"value_json"`
	UpdatedHLC string `json:"updated_hlc"`
	DeletedAt  *int64 `json:"deleted_at"`
	ServerSeq  int64  `json:"server_seq,omitempty"`
}

// NoteCRDTUpdate represents one opaque binary Yjs update row.
type NoteCRDTUpdate struct {
	CRDTSeq     int64  `json:"crdt_seq"`
	NoteID      string `json:"note_id"`
	OpID        string `json:"op_id"`
	DeviceID    string `json:"device_id"`
	UpdateBytes []byte `json:"-"`
	CreatedAt   int64  `json:"created_at"`
}

// NoteSnapshot represents one verified compacted CRDT snapshot.
type NoteSnapshot struct {
	NoteID         string `json:"note_id"`
	CoversSeq      int64  `json:"covers_seq"`
	SnapshotBytes  []byte `json:"-"`
	StateVector    []byte `json:"-"`
	SnapshotSHA256 string `json:"snapshot_sha256"`
	SizeBytes      int64  `json:"size_bytes"`
	PruneEligible  bool   `json:"prune_eligible"`
	UpdatedAt      int64  `json:"updated_at"`
	UpdatedBy      string `json:"updated_by"`
}

// Blob represents a content-addressed binary attachment record.
type Blob struct {
	SHA256       string `json:"sha256"`
	StorageID    string `json:"storage_id"`
	ObjectKey    string `json:"object_key"`
	SizeBytes    int64  `json:"size_bytes"`
	MimeType     string `json:"mime_type"`
	Width        *int   `json:"width"`
	Height       *int   `json:"height"`
	State        string `json:"state"` // pending | ready | deleting
	GCEligibleAt *int64 `json:"gc_eligible_at,omitempty"`
	CreatedAt    int64  `json:"created_at"`
}

// BlobRef links a note to a referenced blob SHA-256.
type BlobRef struct {
	NoteID     string `json:"note_id"`
	BlobSHA256 string `json:"blob_sha256"`
	UpdatedAt  int64  `json:"updated_at"`
	DeletedAt  *int64 `json:"deleted_at"`
}

// SyncEvent represents an entry in the monotonic server_seq changelog.
type SyncEvent struct {
	ServerSeq  int64           `json:"server_seq"`
	Kind       string          `json:"kind"`        // meta | crdt_notice
	EntityType string          `json:"entity_type"` // database | folder | property_def | view | note_meta | property_val | note_crdt
	EntityID   string          `json:"entity_id"`
	HLC        string          `json:"hlc"`
	DeviceID   string          `json:"device_id"`
	Payload    json.RawMessage `json:"payload"`
	CreatedAt  int64           `json:"created_at"`
}

// MultiSelectEntry is one option element in a multi_select Add-Wins LWW-Element-Set.
type MultiSelectEntry struct {
	Present bool   `json:"present"`
	HLC     string `json:"hlc"`
}

// SyncWarning communicates non-fatal advisories from /sync/push (e.g. folder cycle detached).
type SyncWarning struct {
	Code     string `json:"code"`
	FolderID string `json:"folder_id,omitempty"`
}

// SSEEvent is the lightweight real-time wake payload published on /api/v1/sync/stream.
type SSEEvent struct {
	ServerSeq      int64  `json:"server_seq"`
	Kind           string `json:"kind"`
	EntityType     string `json:"entity_type"`
	EntityID       string `json:"entity_id"`
	OriginDeviceID string `json:"origin_device_id"`
}

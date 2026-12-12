package syncfolder

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	// ManifestSchemaVersion is the on-disk E2EE OpLog sync format version.
	ManifestSchemaVersion = 2

	// EncryptionModeV1 identifies Mote's XChaCha20-Poly1305 + Argon2id/HKDF E2EE vault format.
	EncryptionModeV1 = "e2ee-xchacha20poly1305-v1"

	// Encrypted on-disk file extensions inside <sync_dir>.
	ChunkFileExt    = ".moteop"
	SnapshotFileExt = ".motesnap"
	BlobFileExt     = ".moteblob"

	// MinPassphraseLen is the minimum character count required for a sync passphrase.
	MinPassphraseLen = 8

	defaultDebounceDelay       = 1500 * time.Millisecond
	defaultPollInterval        = 8 * time.Second
	defaultSnapshotThreshold   = 200
	defaultStartupProbeTimeout = 1500 * time.Millisecond
)

var (
	// ErrSyncLocked indicates the sync folder is configured and encrypted, but this machine
	// does not currently hold the unwrapped vault key (VEK).
	ErrSyncLocked = errors.New("sync folder is locked: enter passphrase or recovery key to unlock")
	// ErrPassphraseRequired indicates initializing a brand-new encrypted sync folder requires a passphrase.
	ErrPassphraseRequired = errors.New("passphrase is required to initialize encrypted sync folder")
	// ErrPassphraseTooShort indicates the supplied passphrase is shorter than MinPassphraseLen characters.
	ErrPassphraseTooShort = fmt.Errorf("passphrase must be at least %d characters", MinPassphraseLen)
	// ErrInvalidCredentials indicates the supplied passphrase or recovery key failed to unwrap the vault key.
	ErrInvalidCredentials = errors.New("incorrect passphrase or recovery key")
)

// CredentialKind explicitly distinguishes how an UnlockCredential should unwrap manifest.json.
type CredentialKind string

const (
	CredentialAuto       CredentialKind = "auto"
	CredentialPassphrase CredentialKind = "passphrase"
	CredentialRecovery   CredentialKind = "recovery"
)

// UnlockCredential carries a user-supplied secret along with its explicit slot intent.
type UnlockCredential struct {
	Kind   CredentialKind `json:"kind,omitempty"`
	Secret string         `json:"secret,omitempty"`
}

// PassphraseCredential constructs an UnlockCredential that strictly targets the passphrase slot.
func PassphraseCredential(passphrase string) UnlockCredential {
	return UnlockCredential{Kind: CredentialPassphrase, Secret: passphrase}
}

// RecoveryCredential constructs an UnlockCredential that strictly targets the recovery-key slot.
func RecoveryCredential(recoveryKey string) UnlockCredential {
	return UnlockCredential{Kind: CredentialRecovery, Secret: recoveryKey}
}

// AutoCredential constructs an UnlockCredential for single-field UI inputs or env vars.
func AutoCredential(secret string) UnlockCredential {
	return UnlockCredential{Kind: CredentialAuto, Secret: secret}
}

// IsEmpty reports whether no secret material is present.
func (c UnlockCredential) IsEmpty() bool {
	return c.Secret == ""
}

// EffectiveKind normalizes an omitted Kind to CredentialAuto.
func (c UnlockCredential) EffectiveKind() CredentialKind {
	switch c.Kind {
	case CredentialPassphrase, CredentialRecovery, CredentialAuto:
		return c.Kind
	default:
		return CredentialAuto
	}
}

// VaultInspectionState describes the authoritative read-only status of a Sync Folder on disk.
type VaultInspectionState uint8

const (
	VaultEmpty VaultInspectionState = iota
	VaultUnlocked
	VaultLocked
	VaultInvalid
)

// VaultInspection is the single source of truth for manifest validity and local key commitment.
type VaultInspection struct {
	State    VaultInspectionState
	Manifest *Manifest
	Keyring  *vaultKeyring
	VaultID  string
	Err      error
}

// Argon2Params configures Argon2id key derivation for wrapping the master vault key.
type Argon2Params struct {
	Time      uint32
	MemoryKiB uint32
	Threads   uint8
}

// DefaultArgon2Params defines production Argon2id parameters (64 MiB, t=3, p=4).
var DefaultArgon2Params = Argon2Params{
	Time:      3,
	MemoryKiB: 64 * 1024,
	Threads:   4,
}

// SyncState describes the live operational state of the Sync Folder manager.
type SyncState string

const (
	StateDisabled SyncState = "disabled"
	StateLocked   SyncState = "locked"
	StateIdle     SyncState = "idle"
	StateSyncing  SyncState = "syncing"
	StateError    SyncState = "error"
)

// Manifest lives at <sync_dir>/manifest.json and holds only the vault identifier and
// key-wrapping metadata (zero note titles, folders, or host/device identifiers).
type Manifest struct {
	SchemaVersion int                 `json:"schema_version"`
	VaultID       string              `json:"vault_id"`
	CreatedAt     int64               `json:"created_at"`
	Encryption    *ManifestEncryption `json:"encryption"`
}

// ManifestEncryption stores the AEAD suite identifier, key commitment, and dual unlock slots.
type ManifestEncryption struct {
	Mode          string           `json:"mode"`
	KeyCommitment string           `json:"key_commitment"`
	Slots         ManifestKeySlots `json:"slots"`
}

// ManifestKeySlots wraps the same 256-bit VEK under both user passphrase and recovery key.
type ManifestKeySlots struct {
	Passphrase KeySlot `json:"passphrase"`
	Recovery   KeySlot `json:"recovery"`
}

// KeySlot stores one KDF + XChaCha20-Poly1305 wrapped copy of the 256-bit VEK.
type KeySlot struct {
	KDF        string `json:"kdf"`
	Salt       string `json:"salt"`
	Time       uint32 `json:"time,omitempty"`
	MemoryKiB  uint32 `json:"memory_kib,omitempty"`
	Threads    uint8  `json:"threads,omitempty"`
	Nonce      string `json:"nonce"`
	WrappedVEK string `json:"wrapped_vek"`
}

// OpRecord is a single immutable operation inside an encrypted .moteop chunk file.
type OpRecord struct {
	HLC        string            `json:"hlc"`
	DeviceID   string            `json:"device_id"`
	EntityType db.SyncEntityType `json:"entity_type"`
	EntityID   string            `json:"entity_id"`
	OpType     db.SyncOpType     `json:"op_type"`
	BaseHLC    string            `json:"base_hlc,omitempty"`
	Payload    json.RawMessage   `json:"payload,omitempty"`
}

// SnapshotDoc is a full compacted state snapshot stored at <sync_dir>/snapshots/snap_<hlc>_<sha8>.motesnap.
type SnapshotDoc struct {
	SchemaVersion    int                        `json:"schema_version"`
	VaultID          string                     `json:"vault_id"`
	SnapshotHLC      string                     `json:"snapshot_hlc"`
	CreatedBy        string                     `json:"created_by"`
	CreatedAt        int64                      `json:"created_at"`
	DeviceWatermarks map[string]int64           `json:"device_watermarks,omitempty"`
	Folders          []model.Folder             `json:"folders,omitempty"`
	Databases        []model.Database           `json:"databases,omitempty"`
	PropertyDefs     []model.PropertyDefinition `json:"property_defs,omitempty"`
	Views            []model.View               `json:"views,omitempty"`
	Notes            []model.Note               `json:"notes,omitempty"`
	NoteRevisions    []model.NoteRevision       `json:"note_revisions,omitempty"`
	NotePropValues   []model.NotePropertyValue  `json:"note_prop_values,omitempty"`
	Blobs            []model.Blob               `json:"blobs,omitempty"`
	Templates        []model.Template           `json:"templates,omitempty"`
	Whiteboards      []model.Whiteboard         `json:"whiteboards,omitempty"`
	CommentThreads   []model.CommentThread      `json:"comment_threads,omitempty"`
	CommentMessages  []model.CommentMessage     `json:"comment_messages,omitempty"`
	WorkspacePrefs   []model.WorkspacePref      `json:"workspace_prefs,omitempty"`
	EntityHeads      []db.SyncEntityHead        `json:"entity_heads,omitempty"`
	Tombstones       []db.SyncTombstone         `json:"tombstones,omitempty"`
}

// SyncStatus is a thread-safe snapshot of current Sync Folder state for Desktop UI, HTTP API, and CLI.
type SyncStatus struct {
	Enabled            bool      `json:"enabled"`
	Encrypted          bool      `json:"encrypted"`
	Locked             bool      `json:"locked"`
	SyncDir            string    `json:"sync_dir,omitempty"`
	LocalDataDir       string    `json:"local_data_dir,omitempty"`
	DeviceID           string    `json:"device_id,omitempty"`
	VaultID            string    `json:"vault_id,omitempty"`
	PendingRecoveryKey string    `json:"pending_recovery_key,omitempty"`
	State              SyncState `json:"state"`
	LastSyncedAt       int64     `json:"last_synced_at,omitempty"`
	LastError          string    `json:"last_error,omitempty"`
	PendingOps         int       `json:"pending_ops"`
	LastPushedOps      int       `json:"last_pushed_ops"`
	LastPulledOps      int       `json:"last_pulled_ops"`
	LastConflicts      int       `json:"last_conflicts"`
}

// SyncReport summarizes a single Push + Pull + Blob synchronization pass.
type SyncReport struct {
	VaultID          string   `json:"vault_id,omitempty"`
	DeviceID         string   `json:"device_id,omitempty"`
	SyncDir          string   `json:"sync_dir,omitempty"`
	RecoveryKey      string   `json:"recovery_key,omitempty"`
	BaselineSeeded   int      `json:"baseline_seeded"`
	PushedOps        int      `json:"pushed_ops"`
	PushedChunks     int      `json:"pushed_chunks"`
	PulledSnapshots  int      `json:"pulled_snapshots"`
	PulledChunks     int      `json:"pulled_chunks"`
	PulledOps        int      `json:"pulled_ops"`
	ConflictsSaved   int      `json:"conflicts_saved"`
	ConflictNoteIDs  []string `json:"conflict_note_ids,omitempty"`
	BlobsPushed      int      `json:"blobs_pushed"`
	BlobsPulled      int      `json:"blobs_pulled"`
	SnapshotWritten  bool     `json:"snapshot_written"`
	SkippedMalformed int      `json:"skipped_malformed"`
}

// GCOptions configures a Sync Folder garbage collection pass.
type GCOptions struct {
	DryRun        bool `json:"dry_run"`
	KeepSnapshots int  `json:"keep_snapshots"`
}

// GCReport summarizes a Sync Folder garbage collection (or dry-run) pass.
type GCReport struct {
	DryRun            bool  `json:"dry_run"`
	RetainedSnapshots int   `json:"retained_snapshots"`
	DeletedSnapshots  int   `json:"deleted_snapshots"`
	DeletedChunks     int   `json:"deleted_chunks"`
	DeletedBlobs      int   `json:"deleted_blobs"`
	ReclaimedBytes    int64 `json:"reclaimed_bytes"`
	SnapshotCompacted bool  `json:"snapshot_compacted"`
}

// Options configures a Sync Folder Manager.
type Options struct {
	Store             *db.SQLStore
	DataDir           string
	SyncDir           string
	DeviceID          string
	Passphrase        string
	Transport         Transport
	KDFParams         *Argon2Params
	DebounceDelay       time.Duration
	PollInterval        time.Duration
	InitialPollDelay    time.Duration
	DeferStartupProbe   bool
	StartupProbeTimeout time.Duration
	SnapshotThreshold   int
	// OnRemoteApplied is called whenever remote ops or blobs changed local SQLite/assets
	// (e.g. to broadcast SSE events and refresh Desktop AppState).
	OnRemoteApplied func(report SyncReport)
	// OnStatusChange is called whenever Manager's SyncStatus transitions.
	OnStatusChange func(status SyncStatus)
}

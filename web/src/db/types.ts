export type PropertyType =
  | 'text'
  | 'number'
  | 'select'
  | 'multi_select'
  | 'date'
  | 'checkbox'
  | 'url';

export type ViewType = 'stream' | 'list' | 'table' | 'board';

export type BlobSyncStatus = 'pending' | 'uploading' | 'synced' | 'remote_only';

export type SyncEntityType =
  | 'database'
  | 'folder'
  | 'property_def'
  | 'view'
  | 'note_meta'
  | 'property_val'
  | 'note_crdt';

export type SyncMetaKey =
  | 'device_id'
  | 'hlc_state'
  | 'server_url'
  | 'server_instance_id'
  | 'last_server_seq'
  | 'auth_token'
  | 'device_name';

export interface FolderRecord {
  id: string;
  parent_id: string | null;
  name: string;
  icon: string;
  sort_order: string;
  created_at: number;
  updated_hlc: string;
  parent_hlc: string;
  name_hlc: string;
  sort_hlc: string;
  deleted_at: number | null;
  deleted_hlc: string | null;
  revived_hlc: string | null;
}

export interface NoteRecord {
  id: string;
  folder_id: string | null;
  database_id: string | null;
  placement_hlc: string;
  title: string;
  plain_text: string;
  excerpt: string;
  cover_blob_hash: string;
  /** Stored as 0 | 1 in IndexedDB because IDB indexes do not accept boolean keys. */
  pinned: 0 | 1;
  created_at: number;
  updated_hlc: string;
  title_hlc: string;
  pinned_hlc: string;
  projection_hlc: string;
  deleted_at: number | null;
  deleted_hlc: string | null;
  revived_hlc: string | null;
  last_crdt_seq: number;
}

export interface NoteYjsStateRecord {
  note_id: string;
  snapshot_bytes: Uint8Array | null;
  covers_seq: number;
  pending_updates: Uint8Array[];
  local_dirty: 0 | 1;
}

export interface DatabaseRecord {
  id: string;
  name: string;
  icon: string;
  description: string;
  sort_order: string;
  created_at: number;
  updated_hlc: string;
  deleted_at: number | null;
  deleted_hlc: string | null;
}

export interface PropertyOption {
  id: string;
  label: string;
  color: string;
  order: string;
  updated_hlc: string;
  deleted_hlc?: string | null;
}

export interface PropertyConfig {
  display?: 'number' | 'rating';
  options?: Record<string, PropertyOption>;
}

export interface PropertyDefinitionRecord {
  id: string;
  database_id: string | null;
  name: string;
  type: PropertyType;
  config_json: string;
  sort_order: string;
  schema_version: number;
  created_at: number;
  updated_hlc: string;
  deleted_at: number | null;
  deleted_hlc: string | null;
}

export interface MultiSelectElement {
  present: boolean;
  hlc: string;
}

export type MultiSelectMap = Record<string, MultiSelectElement>;

export interface ScalarValueEnvelope {
  t: Exclude<PropertyType, 'multi_select'>;
  v: string | number | boolean | null;
}

export interface NotePropertyValueRecord {
  note_id: string;
  property_id: string;
  value_type: PropertyType;
  value_json: string;
  updated_hlc: string;
  deleted_at: number | null;
}

export interface ViewScope {
  kind: 'all' | 'inbox' | 'folder' | 'database' | 'pinned' | 'trash';
  id?: string;
  include_subfolders?: boolean;
}

export type FilterOperator =
  | 'eq'
  | 'neq'
  | 'contains'
  | 'not_contains'
  | 'gt'
  | 'gte'
  | 'lt'
  | 'lte'
  | 'is_empty'
  | 'is_not_empty'
  | 'has_any'
  | 'has_all';

export interface FilterCondition {
  /** Built-in field ('title' | 'pinned' | 'created_at' | 'updated_hlc') or a property_id. */
  field: string;
  op: FilterOperator;
  value?: unknown;
}

export interface ViewFilter {
  scope?: ViewScope;
  conditions?: FilterCondition[];
}

export interface ViewSort {
  /** Built-in field ('title' | 'created_at' | 'updated_hlc' | 'pinned') or a property_id. */
  field: string;
  direction: 'asc' | 'desc';
}

export interface ViewRecord {
  id: string;
  database_id: string | null;
  name: string;
  view_type: ViewType;
  filter_json: string;
  sort_json: string;
  visible_props_json: string;
  sort_order: string;
  created_at: number;
  updated_hlc: string;
  deleted_at: number | null;
  deleted_hlc: string | null;
}

export interface BlobRecord {
  sha256: string;
  mime_type: string;
  size_bytes: number;
  width: number | null;
  height: number | null;
  sync_status: BlobSyncStatus;
  storage_kind: 'opfs' | 'idb';
  blob_data?: Blob | Uint8Array | null;
  created_at: number;
}

export interface SyncOutboxRecord {
  local_seq?: number;
  op_id: string;
  kind: SyncEntityType;
  entity_id: string;
  hlc: string;
  payload: Record<string, unknown>;
  created_at: number;
  retry_count?: number;
  last_error?: string | null;
}

export interface SyncMetaRecord {
  key: SyncMetaKey;
  value: string;
}

export type NotePlacementTarget =
  | { folder_id: null; database_id: null }
  | { folder_id: string; database_id: null }
  | { folder_id: null; database_id: string };

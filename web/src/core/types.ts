import type { JSONContent } from '@tiptap/react';

export type PropertyType =
  | 'text'
  | 'number'
  | 'select'
  | 'multi_select'
  | 'date'
  | 'checkbox'
  | 'url';

export type ViewType = 'list' | 'table';

export interface PropertyOption {
  id: string;
  label: string;
  color: string;
  order: string;
  deleted_at?: number | null;
}

export interface PropertyConfig {
  display?: 'number' | 'rating';
  options?: Record<string, PropertyOption>;
}

export interface FolderRecord {
  id: string;
  parent_id: string | null;
  name: string;
  icon: string;
  sort_order: string;
  created_at: number;
  updated_at: number;
  deleted_at: number | null;
}

export interface DatabaseRecord {
  id: string;
  name: string;
  icon: string;
  description: string;
  sort_order: string;
  created_at: number;
  updated_at: number;
  deleted_at: number | null;
}

export interface PropertyDefinitionRecord {
  id: string;
  database_id: string | null;
  name: string;
  type: PropertyType;
  config_json: string;
  sort_order: string;
  created_at: number;
  updated_at: number;
  deleted_at: number | null;
}

export interface NotePropertyValueRecord {
  note_id: string;
  property_id: string;
  value_type: PropertyType;
  value_json: string;
  updated_at: number;
  deleted_at: number | null;
}

export interface NoteSummary {
  id: string;
  folder_id: string | null;
  database_id: string | null;
  title: string;
  excerpt: string;
  cover_blob_hash: string;
  pinned: boolean;
  tags: string[];
  created_at: number;
  updated_at: number;
  deleted_at: number | null;
}

export interface BacklinkItem {
  note_id: string;
  title: string;
  excerpt: string;
  folder_id: string | null;
  folder_path: string;
  heading: string;
  context: string;
  updated_at: number;
}

export interface OutlinkItem {
  note_id: string;
  title: string;
  folder_id: string | null;
  folder_path: string;
  heading: string;
  exists: boolean;
}

export interface NoteDetail extends NoteSummary {
  content_json: JSONContent | null;
  plain_text: string;
  properties?: NotePropertyValueRecord[];
  backlinks?: BacklinkItem[];
  outlinks?: OutlinkItem[];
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
  updated_at: number;
  deleted_at: number | null;
}

export type TemplateScope = 'note' | 'database' | 'any';

export interface TemplatePropertyDraft {
  value_type: PropertyType;
  value_json: string;
}

export interface TemplateRecord {
  id: string;
  name: string;
  icon: string;
  description: string;
  scope: TemplateScope;
  title_pattern: string;
  content_json: Record<string, unknown>;
  tags: string[];
  properties: Record<string, TemplatePropertyDraft>;
  sort_order: string;
  created_at: number;
  updated_at: number;
  deleted_at: number | null;
}

export interface TagSummary {
  id: string;
  label: string;
  color?: string;
  count: number;
}

export interface WhiteboardSummary {
  id: string;
  folder_id: string | null;
  title: string;
  thumbnail_svg: string;
  pinned: boolean;
  is_embedded: boolean;
  element_count: number;
  attached_note_ids?: string[];
  created_at: number;
  updated_at: number;
  deleted_at: number | null;
}

export interface WhiteboardRecord extends WhiteboardSummary {
  scene_json: Record<string, unknown>;
}

export interface WorkspaceSnapshot {
  folders: FolderRecord[];
  databases: DatabaseRecord[];
  property_definitions: PropertyDefinitionRecord[];
  views: ViewRecord[];
  notes: NoteSummary[];
  property_values: NotePropertyValueRecord[];
  tags: TagSummary[];
  templates?: TemplateRecord[];
  backlink_counts?: Record<string, number>;
  whiteboards?: WhiteboardSummary[];
}

export interface ServerMeta {
  app: string;
  mode: string;
  version: string;
  data_dir: string;
  mcp_endpoint: string;
}

export interface SearchResult {
  id: string;
  title: string;
  excerpt: string;
  snippet: string;
  folder_id: string | null;
  database_id: string | null;
  tags: string[];
  updated_at: number;
}

export interface NoteHeadingItem {
  text: string;
  level: number;
  kind: 'heading' | 'toggleHeading';
}

export interface NoteRevisionSummary {
  id: string;
  note_id: string;
  title: string;
  excerpt: string;
  plain_text: string;
  reason: 'auto' | 'before_restore' | string;
  created_at: number;
}

export interface NoteRevisionDetail extends NoteRevisionSummary {
  content_json: JSONContent | null;
}

export interface ImportMarkdownFile {
  path: string;
  content: string;
}

export interface ImportResult {
  folders_created: number;
  notes_created: number;
  blobs_created: number;
  links_resolved: number;
  note_ids: string[];
}

export interface DesktopSettings {
  quicknote_hotkey: string;
  hide_on_close: boolean;
  auto_localize_images: boolean;
}

export type DesktopSettingsPatch = Partial<DesktopSettings>;

export interface UploadedBlobResponse {
  sha256: string;
  url: string;
  mime_type: string;
  size_bytes: number;
  width?: number | null;
  height?: number | null;
}

export interface ServerChangeEvent {
  entity:
    | 'note'
    | 'folder'
    | 'database'
    | 'property'
    | 'property_value'
    | 'view'
    | 'template'
    | 'whiteboard'
    | 'desktop_settings'
    | string;
  id: string;
  action: 'upsert' | 'delete' | string;
}

export interface NotePlacementTarget {
  folder_id: string | null;
  database_id: string | null;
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
  field: string;
  op: FilterOperator;
  value?: unknown;
}

export interface ViewScope {
  kind: 'all' | 'root' | 'folder' | 'database' | 'pinned' | 'trash';
  id?: string | null;
  include_subfolders?: boolean;
}

export interface ViewFilter {
  scope?: ViewScope;
  conditions?: FilterCondition[];
}

export interface ViewSort {
  field: string;
  direction: 'asc' | 'desc';
}

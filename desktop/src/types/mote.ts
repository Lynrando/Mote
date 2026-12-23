import type { JSONContent } from '@tiptap/react';
import type { MoteDesktopBridge } from '../../electron/preload';

declare global {
  interface Window {
    moteDesktop?: MoteDesktopBridge;
    __moteBench?: {
      navigate: (route: AppRoute) => void;
      measureScroll: (selector?: string, steps?: number) => Promise<ScrollBenchResult>;
      measureCanvasPan: (steps?: number) => Promise<ScrollBenchResult>;
      measureNoteSwitches: (noteIds: string[]) => Promise<SwitchBenchResult>;
      measureTyping: (chars?: number) => Promise<TypingBenchResult>;
      measureSearch: (queries: string[]) => Promise<SearchBenchResult>;
      getState: () => { route: AppRoute; noteCount: number; collectionCount: number; whiteboardCount: number };
    };
  }
}

export interface ScrollBenchResult {
  frames: number;
  durationMs: number;
  avgFps: number;
  p50FrameMs: number;
  p95FrameMs: number;
  p99FrameMs: number;
  droppedFramesOver16ms: number;
  droppedFramesOver33ms: number;
}

export interface SwitchBenchResult {
  count: number;
  avgMs: number;
  p50Ms: number;
  p95Ms: number;
  warmAvgMs?: number;
  warmP50Ms?: number;
  warmP95Ms?: number;
}

export interface TypingBenchResult {
  chars: number;
  avgInputToPaintMs: number;
  p95InputToPaintMs: number;
}

export interface SearchBenchResult {
  queries: number;
  avgMs: number;
  p95Ms: number;
}

export const SYS_FOLDER_INBOX_ID = '00000000-0000-7000-8000-000000000010';
export const SYS_FOLDER_SKILLS_ID = '00000000-0000-7000-8000-000000000011';
export const SYS_COLLECTION_MEMORY_ID = '00000000-0000-7000-8000-000000000012';
export const SYS_MEMORY_PROP_STATUS_ID = '00000000-0000-7000-8000-000000000025';

export function isSystemFolderId(id?: string | null): boolean {
  return id === SYS_FOLDER_INBOX_ID || id === SYS_FOLDER_SKILLS_ID;
}

export type AppRoute =
  | { kind: 'home'; folderId?: string | null; tag?: string | null; filter?: 'all' | 'favorites' | 'tags' }
  | { kind: 'inbox' }
  | { kind: 'skills' }
  | { kind: 'note'; noteId: string; heading?: string; blockId?: string }
  | { kind: 'collection'; collectionId: string; recordId?: string; viewId?: string }
  | { kind: 'whiteboard'; whiteboardId: string }
  | { kind: 'graph'; focusId?: string }
  | { kind: 'hidden' }
  | { kind: 'settings'; tab?: 'appearance' | 'workspace' | 'sync' | 'shortcuts' | 'trash' | 'data' | 'about' };

export interface FolderInfo {
  id: string;
  parent_id: string | null;
  name: string;
  icon: string;
  sort_order: string;
  created_at: number;
  updated_at: number;
  hidden_at?: number | null;
  deleted_at?: number | null;
  effective_hidden?: boolean;
}

export interface Database {
  id: string;
  folder_id?: string | null;
  name: string;
  icon: string;
  description: string;
  system_props_json?: string;
  sort_order: string;
  created_at: number;
  updated_at: number;
  hidden_at?: number | null;
  deleted_at?: number | null;
}

export interface PropertyDefinition {
  id: string;
  database_id: string | null;
  name: string;
  type:
    | 'text'
    | 'number'
    | 'select'
    | 'multi_select'
    | 'status'
    | 'date'
    | 'checkbox'
    | 'url'
    | 'email'
    | 'phone'
    | 'created_time'
    | 'updated_time';
  config_json: string;
  sort_order: string;
  created_at: number;
  updated_at: number;
  deleted_at?: number | null;
}

export interface CollectionViewDef {
  id: string;
  database_id: string | null;
  name: string;
  view_type: 'table' | 'board' | 'gallery' | 'list' | 'calendar';
  filter_json: string;
  sort_json: string;
  visible_props_json: string;
  sort_order: string;
  created_at: number;
  updated_at: number;
  deleted_at?: number | null;
}

export interface NotePropertyValue {
  note_id: string;
  property_id: string;
  value_type: string;
  value_json: string;
  updated_at: number;
  deleted_at?: number | null;
}

export interface NoteSummary {
  id: string;
  short_id?: string;
  folder_id: string | null;
  database_id: string | null;
  title: string;
  excerpt: string;
  cover_blob_hash: string;
  pinned: boolean;
  inbox_state?: string;
  inbox_entered_at?: number | null;
  inbox_stage_changed_at?: number | null;
  tags: string[];
  created_at: number;
  updated_at: number;
  hidden_at?: number | null;
  deleted_at?: number | null;
  effective_hidden?: boolean;
  backlink_count?: number;
  open_comment_count?: number;
}

export interface NoteDetail extends NoteSummary {
  content_json: JSONContent | null;
  plain_text: string;
  properties?: Record<string, NotePropertyValue>;
}

export interface PreviewInlineSeg {
  text: string;
  is_math?: boolean;
  bold?: boolean;
  italic?: boolean;
  strike?: boolean;
  underline?: boolean;
  code?: boolean;
  link?: boolean;
  note_link?: boolean;
  text_color?: string;
  highlight_bg?: string;
}

export type PreviewBlockKind =
  | 'heading'
  | 'paragraph'
  | 'bullet'
  | 'ordered'
  | 'task'
  | 'quote'
  | 'callout'
  | 'code'
  | 'mermaid'
  | 'svg'
  | 'table'
  | 'image'
  | 'divider'
  | 'math'
  | 'whiteboard'
  | 'attachment'
  | 'collection'
  | 'embed'
  | 'html';

export interface PreviewBlock {
  kind: PreviewBlockKind;
  level?: number;
  text?: string;
  inlines?: PreviewInlineSeg[];
  variant?: string;
  checked?: boolean;
  blob_hash?: string;
  html?: string;
  html_state?: string;
  html_height?: number;
  table_rows?: number;
  table_cols?: number;
  table_cells?: string[][];
}

export interface NotePreview {
  updated_at: number;
  cover_blob_hash?: string;
  blocks: PreviewBlock[];
}

export interface Template {
  id: string;
  database_id?: string | null;
  is_default?: boolean;
  name: string;
  icon: string;
  description: string;
  scope: string;
  title_pattern: string;
  content_json: JSONContent | null;
  tags: string[];
  properties?: Record<string, { value_type: string; value_json: string }>;
  sort_order: string;
  created_at: number;
  updated_at: number;
  deleted_at?: number | null;
}

export interface WhiteboardSummary {
  id: string;
  folder_id?: string | null;
  title: string;
  thumbnail_svg?: string;
  element_count: number;
  attached_note_ids?: string[];
  pinned?: boolean;
  is_embedded?: boolean;
  created_at: number;
  updated_at: number;
  hidden_at?: number | null;
  deleted_at?: number | null;
}

export interface WhiteboardPoint {
  x: number;
  y: number;
}

export interface WhiteboardArrowBinding {
  elementId: string;
  anchor: 'top' | 'right' | 'bottom' | 'left' | 'center';
}

export interface WhiteboardElement {
  id: string;
  type: 'rect' | 'ellipse' | 'diamond' | 'sticky' | 'text' | 'frame' | 'pen' | 'arrow' | 'line' | 'image' | 'noteCard' | 'notecard';
  x: number;
  y: number;
  width: number;
  height: number;
  strokeColor: string;
  fillColor: string;
  strokeWidth: number;
  strokeStyle: 'solid' | 'dashed';
  opacity: number;
  fontSize?: number;
  locked?: boolean;
  groupId?: string;
  zIndex: number;
  cornerRadius?: number;
  text?: string;
  tone?: string;
  title?: string;
  points?: Array<[number, number] | [number, number, number]>;
  startPoint?: WhiteboardPoint;
  endPoint?: WhiteboardPoint;
  startBinding?: WhiteboardArrowBinding | null;
  endBinding?: WhiteboardArrowBinding | null;
  routing?: 'straight' | 'curved' | 'orthogonal';
  label?: string;
  startArrowhead?: string;
  endArrowhead?: string;
  sha256?: string;
  alt?: string;
  noteId?: string;
  folderPath?: string;
  excerpt?: string;
  displayMode?: 'compact' | 'expanded';
}

export interface WhiteboardScene {
  version: number;
  viewport: { x: number; y: number; zoom: number };
  elements: WhiteboardElement[];
}

export interface WhiteboardDetail extends WhiteboardSummary {
  scene_json: WhiteboardScene | string;
}

export interface TagInfo {
  id: string;
  label: string;
  color: string;
  count: number;
}

export interface WorkspaceSnapshot {
  notes: NoteSummary[];
  folders: FolderInfo[];
  databases: Database[];
  properties: PropertyDefinition[];
  views: CollectionViewDef[];
  property_values: NotePropertyValue[];
  templates: Template[];
  note_templates?: Template[];
  whiteboards: WhiteboardSummary[];
  deleted_whiteboards?: WhiteboardSummary[];
  tags: TagInfo[];
  backlink_counts?: Record<string, number>;
  comment_counts?: Record<string, number>;
}

export interface CommentMessage {
  id: string;
  thread_id: string;
  author: string;
  body: string;
  created_at: number;
  updated_at: number;
}

export interface CommentThread {
  id: string;
  note_id: string;
  scope: 'inline' | 'block' | 'page';
  block_id?: string;
  quote_text?: string;
  resolved?: boolean;
  resolved_at?: number | null;
  created_at: number;
  updated_at: number;
  messages: CommentMessage[];
}

export interface RevisionSummary {
  id: string;
  short_id?: string;
  note_id: string;
  title: string;
  excerpt?: string;
  plain_text?: string;
  content_json?: JSONContent | null;
  markdown?: string;
  reason?: string;
  created_at: number;
}

export interface BacklinkItem {
  note_id: string;
  title: string;
  excerpt?: string;
  folder_id?: string | null;
  folder_path?: string;
  heading?: string;
  context?: string;
  updated_at?: number;
  effective_hidden?: boolean;
}

export interface OutlinkItem {
  note_id: string;
  title: string;
  folder_id?: string | null;
  folder_path?: string;
  heading?: string;
  exists?: boolean;
  effective_hidden?: boolean;
}

export interface UnlinkedMention {
  source_note_id: string;
  source_title: string;
  matched_text: string;
  context: string;
  count: number;
  updated_at?: number;
}

export interface SearchHit {
  id: string;
  kind?: 'note' | 'collection' | 'whiteboard' | 'folder';
  title: string;
  excerpt?: string;
  snippet?: string;
  folder_id?: string | null;
  database_id?: string | null;
  tags?: string[];
  updated_at?: number;
  score?: number;
}

export interface SyncStatus {
  enabled: boolean;
  encrypted?: boolean;
  sync_dir: string;
  local_data_dir?: string;
  locked: boolean;
  vault_id?: string;
  state?: 'disabled' | 'idle' | 'syncing' | 'locked' | 'error' | string;
  has_recovery_key?: boolean;
  recovery_acknowledged?: boolean;
  pending_recovery_key?: string;
  recovery_key?: string;
  last_synced_at?: number;
  last_sync_at?: number;
  last_error?: string;
  pending_ops?: number;
  last_pushed_ops?: number;
  last_pulled_ops?: number;
  last_conflicts?: number;
  device_id?: string;
}

export interface SyncInspectResult {
  state: 'empty' | 'unlocked' | 'locked' | 'invalid';
  sync_dir?: string;
  vault_id?: string;
  error?: string;
}

export interface SyncActionResponse {
  status: SyncStatus;
  report?: unknown;
  recovery_key?: string;
}

export interface LocalDataSummary {
  has_local_user_data: boolean;
  user_note_count: number;
  user_folder_count: number;
  user_database_count: number;
  user_whiteboard_count: number;
  user_entity_count: number;
  has_demo_only: boolean;
}

export interface RelayStatus {
  enabled: boolean;
  endpoint?: string;
  endpoint_host?: string;
  device_id?: string;
  mode?: string;
  state: 'disabled' | 'idle' | 'syncing' | 'error' | string;
  cursor?: number;
  connected_at?: number;
  last_sync_at?: number;
  last_error?: string;
  pending_ops?: number;
  last_pushed_ops?: number;
  last_pulled_ops?: number;
  auth_revoked?: boolean;
}

export interface RelayPairPreview {
  endpoint: string;
  endpoint_host: string;
  valid: boolean;
  expires_in_seconds?: number;
  remote_label?: string;
  remote_note_count: number;
  remote_folder_count: number;
  remote_database_count: number;
  remote_whiteboard_count: number;
  remote_entity_count: number;
  local: LocalDataSummary;
  has_local_user_data: boolean;
  has_demo_only: boolean;
  folder_sync_active: boolean;
  recommended_mode: 'merge' | 'replace' | 'replace_clean';
}

export interface RelayReport {
  pushed_ops: number;
  pulled_ops: number;
  blobs_pushed: number;
  blobs_pulled: number;
  baseline_seeded?: number;
  conflicts_saved?: number;
  conflict_note_ids?: string[];
  cursor: number;
}

export interface RelayConnectResult {
  status: RelayStatus;
  report?: RelayReport;
  backup_path?: string;
}

export interface PendingRelayPair {
  endpoint: string;
  code: string;
}

export interface DesktopSettings {
  quicknote_hotkey: string;
  hide_on_close: boolean;
  auto_localize_images: boolean;
  auto_check_updates: boolean;
  show_hidden_in_sidebar: boolean;
  spellcheck?: boolean;
}

export interface UIPrefs {
  theme_mode: 'system' | 'light' | 'dark';
  surface_material?: string;
  paper_width?: number;
  sidebar_width: number;
  sidebar_collapsed: boolean;
  recent_note_ids: string[];
  language: string;
  startup_open: 'home' | 'last';
  backspace_to_title: boolean;
  quick_create_default: 'last' | 'note' | 'whiteboard';
  last_created_kind: 'note' | 'whiteboard';
  home_view_mode: 'grid' | 'list';
  home_sort_mode: 'manual' | 'updated' | 'created' | 'title';
  manual_order: string[];
  onboarding_completed: boolean;
  demo_seeded?: boolean;
  opaque_window: boolean;
  ui_font_scale: 'small' | 'default' | 'large';
  page_width: 'standard' | 'wide' | 'full';
  note_page_widths?: Record<string, 'standard' | 'wide' | 'full'>;
  last_code_language?: string;
  expanded_folder_ids?: string[];
  collection_details_open?: boolean;
  home_note_id?: string;
  /** Custom user-rebound in-app keyboard shortcuts (empty string = disabled; omitted = default). */
  shortcuts?: Record<string, string>;
}

export interface VaultsInfo {
  current: string;
  current_name: string;
  recent: Array<{ path: string; name: string; last_opened_at: number }>;
}

export interface GraphData {
  nodes: Array<{
    id: string;
    kind: 'note' | 'collection' | 'whiteboard';
    label: string;
    folder_id?: string;
    tags?: string[];
    degree: number;
  }>;
  edges: Array<{
    source: string;
    target: string;
    kind: 'wikilink' | 'whiteboard_note' | 'collection_record';
  }>;
}

export interface SidecarMetrics {
  pid: number;
  heap_alloc_mb: number;
  heap_inuse_mb: number;
  sys_mb: number;
  num_gc: number;
  num_goroutines: number;
  go_version: string;
}

export interface UpdateStatus {
  state: 'idle' | 'checking' | 'available' | 'up_to_date' | 'downloading' | 'ready' | 'error';
  current_version: string;
  latest_version?: string;
  update_available: boolean;
  release_notes?: string;
  release_url?: string;
  asset_name?: string;
  target_path?: string;
  flavor?: string;
  method?: string;
  downloaded_bytes?: number;
  total_bytes?: number;
  percent?: number;
  relaunch_needed?: boolean;
  installer_path?: string;
  error?: string;
  last_checked_at?: number;
}

export interface ChangeEvent {
  entity: string;
  id: string;
  action: string;
  seq?: number;
}


// --- Agent-Native Workspace Types (Inbox, Skills, Lint, Unified Memory) ---

export interface InboxPolicy {
  enabled: boolean;
  quick_note_default: boolean;
  stale_after_days: number;
  stale_target_state: string;
  auto_delete_after_days: number;
  delete_mode: 'trash' | 'permanent';
  reset_timer_on_edit: boolean;
  exempt_favorites: boolean;
}

export interface InboxItem extends NoteSummary {
  markdown?: string;
  age_days: number;
  days_until_stale?: number;
  days_until_trash?: number;
  exempt: boolean;
}

export interface ListInboxResult {
  items: InboxItem[];
  total: number;
  active_count: number;
  stale_count: number;
  policy: InboxPolicy;
}

export interface InboxSweepResult {
  dry_run: boolean;
  transitioned_ids: string[];
  trashed_ids: string[];
  skipped_exempt: number;
  policy: InboxPolicy;
}

export interface SkillTargetInfo {
  name: string;
  label: string;
  base_dir: string;
  detected?: boolean;
}

export interface SkillTargetStatus {
  target: string;
  label: string;
  dir: string;
  status: string;
}

export interface SkillSyncConfig {
  enabled_targets: string[];
  custom_dirs: string[];
  auto_sync: boolean;
}

export interface SkillSummary {
  id: string;
  primary_note_id: string;
  slug: string;
  name: string;
  description: string;
  enabled: boolean;
  is_multi_file: boolean;
  file_count: number;
  files: string[];
  builtin_id?: string;
  builtin_version?: string;
  update_available?: boolean;
  targets?: string[];
  sha256: string;
  updated_at: number;
  sync_status?: SkillTargetStatus[];
}

export interface SkillDetail extends SkillSummary {
  file_contents: Array<{ rel_path: string; note_id?: string; content: string }>;
}

export interface ListSkillsResult {
  skills: SkillSummary[];
  config: SkillSyncConfig;
  targets: SkillTargetInfo[];
  total: number;
  skills_folder_id: string;
}

export interface SyncSkillsResult {
  dry_run: boolean;
  results: Array<{ slug: string; target: string; dir: string; status: string; files?: string[]; error?: string }>;
  pruned?: Array<{ slug: string; target: string; dir: string; status: string; error?: string }>;
}

export interface LintFinding {
  id: string;
  category: string;
  severity: 'error' | 'warning' | 'suggestion';
  auto_fixable: boolean;
  note_id?: string;
  note_title?: string;
  target_id?: string;
  target_label?: string;
  message: string;
  deep_link?: string;
}

export interface LintReport {
  scope: string;
  scanned_notes: number;
  duration_ms: number;
  summary: {
    total: number;
    errors: number;
    warnings: number;
    suggestions: number;
    auto_fixable: number;
  };
  findings: LintFinding[];
}

export interface ApplyLintFixesResult {
  dry_run: boolean;
  applied: Array<{ id: string; category: string; status: string; detail: string }>;
  count: number;
}

export interface MemoryItem {
  id: string;
  short_id: string;
  title: string;
  content?: string;
  excerpt: string;
  kind: string;
  scope: string;
  project?: string;
  source_agent: string;
  status: string;
  confidence: string;
  pinned: boolean;
  last_verified?: string;
  external_ref?: string;
  tags: string[];
  score?: number;
  created_at: number;
  updated_at: number;
}

export interface ListMemoriesResult {
  items: MemoryItem[];
  total: number;
  collection_id: string;
}

export interface ImportExternalMemoriesResult {
  dry_run: boolean;
  scanned_files: number;
  imported: number;
  updated: number;
  skipped: number;
  sources: string[];
  errors?: string[];
}

export interface ExportMemoriesResult {
  dry_run: boolean;
  markdown: string;
  results: Array<{ target: string; path: string; status: string; count: number; error?: string }>;
}

export interface WorkspaceStatusSummary {
  notes: number;
  folders: number;
  collections: number;
  whiteboards: number;
  tags: number;
  inbox_active: number;
  inbox_stale: number;
  skills_count: number;
  memories_active: number;
  memories_needs_review: number;
  trash_total: number;
  open_comments_total: number;
}

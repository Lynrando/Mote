import type { JSONContent } from '@tiptap/react';
import type {
  BacklinkItem,
  DatabaseRecord,
  DesktopSettings,
  DesktopSettingsPatch,
  FolderRecord,
  ImportMarkdownFile,
  ImportResult,
  NoteDetail,
  NoteHeadingItem,
  NotePropertyValueRecord,
  NoteRevisionDetail,
  NoteRevisionSummary,
  NoteSummary,
  OutlinkItem,
  PropertyConfig,
  PropertyDefinitionRecord,
  PropertyType,
  SearchResult,
  ServerChangeEvent,
  ServerMeta,
  TagSummary,
  TemplatePropertyDraft,
  TemplateRecord,
  TemplateScope,
  UploadedBlobResponse,
  ViewFilter,
  ViewRecord,
  ViewSort,
  ViewType,
  WhiteboardRecord,
  WhiteboardSummary,
  WorkspaceSnapshot,
} from '../core/types';
import type { UploadedBlobInfo } from '../editor/types';

export interface NoteBacklinksResponse {
  backlinks: BacklinkItem[];
  outlinks: OutlinkItem[];
}

export interface ImportMarkdownInput {
  files: ImportMarkdownFile[];
  folder_id?: string | null;
}

export const DEFAULT_DESKTOP_SETTINGS: DesktopSettings = {
  quicknote_hotkey: 'Alt+Space',
  hide_on_close: true,
  auto_localize_images: true,
};

export interface CreateNoteInput {
  title?: string;
  content_json?: JSONContent | null;
  content?: string;
  folder_id?: string | null;
  database_id?: string | null;
  tags?: string[];
  pinned?: boolean;
  properties?: Record<string, unknown>;
}

export interface PatchNoteInput {
  title?: string;
  content_json?: JSONContent | null;
  plain_text?: string;
  excerpt?: string;
  cover_blob_hash?: string;
  pinned?: boolean;
  folder_id?: string | null;
  database_id?: string | null;
  set_placement?: boolean;
  tags?: string[];
  properties?: Record<string, unknown>;
}

export interface CreateFolderInput {
  name: string;
  parent_id?: string | null;
  icon?: string;
  sort_order?: string;
}

export interface PatchFolderInput {
  name?: string;
  icon?: string;
  parent_id?: string | null;
  set_parent?: boolean;
  sort_order?: string;
}

export interface CreatePropertyInput {
  database_id: string | null;
  name: string;
  type: PropertyType;
  config?: PropertyConfig;
  config_json?: string;
  sort_order?: string;
}

export interface PatchPropertyInput {
  name?: string;
  type?: PropertyType;
  config?: PropertyConfig;
  config_json?: string;
  sort_order?: string;
}

export interface CreateViewInput {
  database_id: string | null;
  name: string;
  view_type: ViewType;
  filter?: ViewFilter;
  sort?: ViewSort[];
  visible_props?: string[];
  sort_order?: string;
}

export interface PatchViewInput {
  name?: string;
  view_type?: ViewType;
  filter?: ViewFilter;
  sort?: ViewSort[];
  visible_props?: string[];
  sort_order?: string;
}

export interface CreateTemplateInput {
  name: string;
  icon?: string;
  description?: string;
  scope?: TemplateScope;
  title_pattern?: string;
  content_json?: JSONContent | Record<string, unknown> | null;
  content?: string;
  tags?: string[];
  properties?: Record<string, TemplatePropertyDraft>;
  sort_order?: string;
}

export interface SaveNoteAsTemplateInput {
  from_note_id: string;
  name?: string;
  icon?: string;
  description?: string;
  scope?: TemplateScope;
  title_pattern?: string;
}

export interface PatchTemplateInput {
  name?: string;
  icon?: string;
  description?: string;
  scope?: TemplateScope;
  title_pattern?: string;
  content_json?: JSONContent | Record<string, unknown> | null;
  content?: string;
  tags?: string[];
  properties?: Record<string, TemplatePropertyDraft>;
  sort_order?: string;
}

export interface InstantiateTemplateInput {
  target: 'note' | 'database';
  folder_id?: string | null;
  title?: string;
  extra_tags?: string[];
  extra_properties?: Record<string, TemplatePropertyDraft>;
}

export interface ListWhiteboardsOptions {
  includeDeleted?: boolean;
  includeEmbedded?: boolean;
}

export interface CreateWhiteboardInput {
  title?: string;
  folder_id?: string | null;
  scene_json?: Record<string, unknown>;
  thumbnail_svg?: string;
  pinned?: boolean;
  is_embedded?: boolean;
}

export interface PatchWhiteboardInput {
  title?: string;
  folder_id?: string | null;
  scene_json?: Record<string, unknown>;
  thumbnail_svg?: string;
  pinned?: boolean;
  is_embedded?: boolean;
}

export class ApiError extends Error {
  status: number;
  code?: string;

  constructor(status: number, message: string, code?: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

function normalizePinned(raw: unknown): boolean {
  return raw === true || raw === 1 || raw === '1';
}

function normalizeTags(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  for (const item of raw) {
    if (typeof item === 'string' && item.trim()) {
      out.push(item.trim());
    } else if (item && typeof item === 'object' && typeof (item as { label?: unknown }).label === 'string') {
      const lbl = (item as { label: string }).label.trim();
      if (lbl) out.push(lbl);
    }
  }
  return out;
}

function normalizeContentJson(raw: unknown): JSONContent | null {
  if (!raw) return null;
  if (typeof raw === 'string') {
    try {
      const parsed = JSON.parse(raw) as JSONContent;
      return parsed && typeof parsed === 'object' ? parsed : null;
    } catch {
      return null;
    }
  }
  if (typeof raw === 'object') {
    return raw as JSONContent;
  }
  return null;
}

function normalizeNoteSummary(raw: Record<string, unknown>): NoteSummary {
  return {
    id: String(raw.id ?? ''),
    folder_id: typeof raw.folder_id === 'string' && raw.folder_id ? raw.folder_id : null,
    database_id: typeof raw.database_id === 'string' && raw.database_id ? raw.database_id : null,
    title: typeof raw.title === 'string' ? raw.title : '',
    excerpt: typeof raw.excerpt === 'string' ? raw.excerpt : '',
    cover_blob_hash: typeof raw.cover_blob_hash === 'string' ? raw.cover_blob_hash : '',
    pinned: normalizePinned(raw.pinned),
    tags: normalizeTags(raw.tags),
    created_at: typeof raw.created_at === 'number' ? raw.created_at : Date.now(),
    updated_at: typeof raw.updated_at === 'number' ? raw.updated_at : Date.now(),
    deleted_at: typeof raw.deleted_at === 'number' ? raw.deleted_at : null,
  };
}

function normalizeBacklinkItem(raw: Record<string, unknown>): BacklinkItem {
  return {
    note_id: String(raw.note_id ?? ''),
    title: typeof raw.title === 'string' ? raw.title : '',
    excerpt: typeof raw.excerpt === 'string' ? raw.excerpt : '',
    folder_id: typeof raw.folder_id === 'string' && raw.folder_id ? raw.folder_id : null,
    folder_path: typeof raw.folder_path === 'string' ? raw.folder_path : '',
    heading: typeof raw.heading === 'string' ? raw.heading : '',
    context: typeof raw.context === 'string' ? raw.context : '',
    updated_at: typeof raw.updated_at === 'number' ? raw.updated_at : Date.now(),
  };
}

function normalizeOutlinkItem(raw: Record<string, unknown>): OutlinkItem {
  return {
    note_id: String(raw.note_id ?? ''),
    title: typeof raw.title === 'string' ? raw.title : '',
    folder_id: typeof raw.folder_id === 'string' && raw.folder_id ? raw.folder_id : null,
    folder_path: typeof raw.folder_path === 'string' ? raw.folder_path : '',
    heading: typeof raw.heading === 'string' ? raw.heading : '',
    exists: Boolean(raw.exists),
  };
}

function normalizeBacklinkCounts(raw: unknown): Record<string, number> {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
  const out: Record<string, number> = {};
  for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
    if (k && typeof v === 'number' && Number.isFinite(v) && v >= 0) {
      out[k] = v;
    }
  }
  return out;
}

function normalizeNoteDetail(raw: Record<string, unknown>): NoteDetail {
  const base = normalizeNoteSummary(raw);
  return {
    ...base,
    content_json: normalizeContentJson(raw.content_json),
    plain_text: typeof raw.plain_text === 'string' ? raw.plain_text : base.excerpt,
    properties: Array.isArray(raw.properties)
      ? (raw.properties as NotePropertyValueRecord[])
      : undefined,
    backlinks: Array.isArray(raw.backlinks)
      ? (raw.backlinks as Record<string, unknown>[]).map(normalizeBacklinkItem)
      : [],
    outlinks: Array.isArray(raw.outlinks)
      ? (raw.outlinks as Record<string, unknown>[]).map(normalizeOutlinkItem)
      : [],
  };
}

function normalizeFolder(raw: Record<string, unknown>): FolderRecord {
  return {
    id: String(raw.id ?? ''),
    parent_id: typeof raw.parent_id === 'string' && raw.parent_id ? raw.parent_id : null,
    name: typeof raw.name === 'string' ? raw.name : '未命名目录',
    icon: typeof raw.icon === 'string' ? raw.icon : '',
    sort_order: typeof raw.sort_order === 'string' ? raw.sort_order : '',
    created_at: typeof raw.created_at === 'number' ? raw.created_at : Date.now(),
    updated_at: typeof raw.updated_at === 'number' ? raw.updated_at : Date.now(),
    deleted_at: typeof raw.deleted_at === 'number' ? raw.deleted_at : null,
  };
}

function normalizePropertyDef(raw: Record<string, unknown>): PropertyDefinitionRecord {
  const cfg = raw.config_json;
  return {
    id: String(raw.id ?? ''),
    database_id: typeof raw.database_id === 'string' && raw.database_id ? raw.database_id : null,
    name: typeof raw.name === 'string' ? raw.name : '',
    type: (raw.type as PropertyType) || 'text',
    config_json: typeof cfg === 'string' ? cfg : cfg ? JSON.stringify(cfg) : '{}',
    sort_order: typeof raw.sort_order === 'string' ? raw.sort_order : '',
    created_at: typeof raw.created_at === 'number' ? raw.created_at : Date.now(),
    updated_at: typeof raw.updated_at === 'number' ? raw.updated_at : Date.now(),
    deleted_at: typeof raw.deleted_at === 'number' ? raw.deleted_at : null,
  };
}

function normalizePropertyValue(raw: Record<string, unknown>): NotePropertyValueRecord {
  const vj = raw.value_json;
  return {
    note_id: String(raw.note_id ?? ''),
    property_id: String(raw.property_id ?? ''),
    value_type: (raw.value_type as PropertyType) || 'text',
    value_json: typeof vj === 'string' ? vj : vj !== undefined ? JSON.stringify(vj) : 'null',
    updated_at: typeof raw.updated_at === 'number' ? raw.updated_at : Date.now(),
    deleted_at: typeof raw.deleted_at === 'number' ? raw.deleted_at : null,
  };
}

function normalizeView(raw: Record<string, unknown>): ViewRecord {
  const fj = raw.filter_json;
  const sj = raw.sort_json;
  const vj = raw.visible_props_json;
  return {
    id: String(raw.id ?? ''),
    database_id: typeof raw.database_id === 'string' && raw.database_id ? raw.database_id : null,
    name: typeof raw.name === 'string' ? raw.name : '视图',
    view_type: raw.view_type === 'list' ? 'list' : 'table',
    filter_json: typeof fj === 'string' ? fj : fj ? JSON.stringify(fj) : '{}',
    sort_json: typeof sj === 'string' ? sj : sj ? JSON.stringify(sj) : '[]',
    visible_props_json: typeof vj === 'string' ? vj : vj ? JSON.stringify(vj) : '[]',
    sort_order: typeof raw.sort_order === 'string' ? raw.sort_order : '',
    created_at: typeof raw.created_at === 'number' ? raw.created_at : Date.now(),
    updated_at: typeof raw.updated_at === 'number' ? raw.updated_at : Date.now(),
    deleted_at: typeof raw.deleted_at === 'number' ? raw.deleted_at : null,
  };
}

function normalizeTemplateScope(raw: unknown): TemplateScope {
  if (raw === 'note' || raw === 'database' || raw === 'any') return raw;
  return 'any';
}

function normalizeTemplateProperties(
  rawProps: unknown,
  fallbackJson?: unknown,
): Record<string, TemplatePropertyDraft> {
  let source: unknown = rawProps;
  if (!source && typeof fallbackJson === 'string' && fallbackJson.trim()) {
    try {
      source = JSON.parse(fallbackJson) as unknown;
    } catch {
      source = null;
    }
  } else if (typeof source === 'string' && source.trim()) {
    try {
      source = JSON.parse(source) as unknown;
    } catch {
      source = null;
    }
  }
  if (!source || typeof source !== 'object' || Array.isArray(source)) {
    return {};
  }
  const out: Record<string, TemplatePropertyDraft> = {};
  for (const [propId, val] of Object.entries(source as Record<string, unknown>)) {
    if (!propId || !val || typeof val !== 'object') continue;
    const entry = val as Record<string, unknown>;
    const valueType = (typeof entry.value_type === 'string' ? entry.value_type : 'text') as PropertyType;
    const rawValueJson = entry.value_json;
    const valueJson =
      typeof rawValueJson === 'string'
        ? rawValueJson
        : rawValueJson !== undefined
          ? JSON.stringify(rawValueJson)
          : 'null';
    out[propId] = { value_type: valueType, value_json: valueJson };
  }
  return out;
}

function normalizeTemplateTags(rawTags: unknown, fallbackJson?: unknown): string[] {
  if (Array.isArray(rawTags)) return normalizeTags(rawTags);
  if (typeof fallbackJson === 'string' && fallbackJson.trim()) {
    try {
      const parsed = JSON.parse(fallbackJson) as unknown;
      return normalizeTags(parsed);
    } catch {
      return [];
    }
  }
  return [];
}

function normalizeTemplate(raw: Record<string, unknown>): TemplateRecord {
  const parsedDoc = normalizeContentJson(raw.content_json);
  const contentJson: Record<string, unknown> =
    parsedDoc && typeof parsedDoc === 'object'
      ? (parsedDoc as Record<string, unknown>)
      : { type: 'doc', content: [{ type: 'paragraph' }] };

  return {
    id: String(raw.id ?? ''),
    name: typeof raw.name === 'string' ? raw.name : '未命名模板',
    icon: typeof raw.icon === 'string' ? raw.icon : '',
    description: typeof raw.description === 'string' ? raw.description : '',
    scope: normalizeTemplateScope(raw.scope),
    title_pattern: typeof raw.title_pattern === 'string' ? raw.title_pattern : '',
    content_json: contentJson,
    tags: normalizeTemplateTags(raw.tags, raw.tags_json),
    properties: normalizeTemplateProperties(raw.properties, raw.properties_json),
    sort_order: typeof raw.sort_order === 'string' ? raw.sort_order : '',
    created_at: typeof raw.created_at === 'number' ? raw.created_at : Date.now(),
    updated_at: typeof raw.updated_at === 'number' ? raw.updated_at : Date.now(),
    deleted_at: typeof raw.deleted_at === 'number' ? raw.deleted_at : null,
  };
}

function normalizeHeadingItem(raw: Record<string, unknown>): NoteHeadingItem {
  const rawLevel = typeof raw.level === 'number' ? raw.level : Number(raw.level);
  const level = Number.isFinite(rawLevel) && rawLevel >= 1 && rawLevel <= 4 ? Math.round(rawLevel) : 1;
  return {
    text: typeof raw.text === 'string' ? raw.text : '',
    level,
    kind: raw.kind === 'toggleHeading' ? 'toggleHeading' : 'heading',
  };
}

function normalizeRevisionSummary(raw: Record<string, unknown>): NoteRevisionSummary {
  const plainText = typeof raw.plain_text === 'string' ? raw.plain_text : '';
  return {
    id: String(raw.id ?? ''),
    note_id: String(raw.note_id ?? ''),
    title: typeof raw.title === 'string' ? raw.title : '',
    excerpt: typeof raw.excerpt === 'string' ? raw.excerpt : plainText.slice(0, 200),
    plain_text: plainText,
    reason: typeof raw.reason === 'string' && raw.reason ? raw.reason : 'auto',
    created_at: typeof raw.created_at === 'number' ? raw.created_at : Date.now(),
  };
}

function normalizeRevisionDetail(raw: Record<string, unknown>): NoteRevisionDetail {
  return {
    ...normalizeRevisionSummary(raw),
    content_json: normalizeContentJson(raw.content_json),
  };
}

function normalizeImportResult(raw: Record<string, unknown> | null | undefined): ImportResult {
  const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : 0);
  return {
    folders_created: num(raw?.folders_created),
    notes_created: num(raw?.notes_created),
    blobs_created: num(raw?.blobs_created),
    links_resolved: num(raw?.links_resolved),
    note_ids: Array.isArray(raw?.note_ids)
      ? raw.note_ids.filter((id): id is string => typeof id === 'string' && id.length > 0)
      : [],
  };
}

function normalizeDesktopSettings(raw: Record<string, unknown> | null | undefined): DesktopSettings {
  return {
    quicknote_hotkey:
      typeof raw?.quicknote_hotkey === 'string' && raw.quicknote_hotkey.trim()
        ? raw.quicknote_hotkey.trim()
        : DEFAULT_DESKTOP_SETTINGS.quicknote_hotkey,
    hide_on_close:
      typeof raw?.hide_on_close === 'boolean'
        ? raw.hide_on_close
        : DEFAULT_DESKTOP_SETTINGS.hide_on_close,
    auto_localize_images:
      typeof raw?.auto_localize_images === 'boolean'
        ? raw.auto_localize_images
        : DEFAULT_DESKTOP_SETTINGS.auto_localize_images,
  };
}

const DEFAULT_SCENE_JSON: Record<string, unknown> = {
  version: 1,
  viewport: { x: 0, y: 0, zoom: 1 },
  elements: [],
};

function normalizeSceneJson(raw: unknown): Record<string, unknown> {
  if (!raw) return { ...DEFAULT_SCENE_JSON, viewport: { x: 0, y: 0, zoom: 1 }, elements: [] };
  if (typeof raw === 'string') {
    try {
      const parsed = JSON.parse(raw) as unknown;
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        return parsed as Record<string, unknown>;
      }
    } catch {
      return { ...DEFAULT_SCENE_JSON, viewport: { x: 0, y: 0, zoom: 1 }, elements: [] };
    }
  }
  if (typeof raw === 'object' && !Array.isArray(raw)) {
    return raw as Record<string, unknown>;
  }
  return { ...DEFAULT_SCENE_JSON, viewport: { x: 0, y: 0, zoom: 1 }, elements: [] };
}

function normalizeAttachedNoteIds(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of raw) {
    if (typeof item === 'string') {
      const id = item.trim();
      if (id && !seen.has(id)) {
        seen.add(id);
        out.push(id);
      }
    }
  }
  return out;
}

function extractAttachedNoteIdsFromScene(sceneJson: Record<string, unknown>): string[] {
  const elements = sceneJson.elements;
  if (!Array.isArray(elements)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const rawEl of elements) {
    if (!rawEl || typeof rawEl !== 'object') continue;
    const el = rawEl as Record<string, unknown>;
    if (el.type === 'noteCard' && typeof el.noteId === 'string') {
      const id = el.noteId.trim();
      if (id && !seen.has(id)) {
        seen.add(id);
        out.push(id);
      }
    }
  }
  return out;
}

function normalizeWhiteboardSummary(raw: Record<string, unknown>): WhiteboardSummary {
  const rawCount = typeof raw.element_count === 'number' ? raw.element_count : Number(raw.element_count);
  return {
    id: String(raw.id ?? ''),
    folder_id: typeof raw.folder_id === 'string' && raw.folder_id ? raw.folder_id : null,
    title: typeof raw.title === 'string' ? raw.title : '',
    thumbnail_svg: typeof raw.thumbnail_svg === 'string' ? raw.thumbnail_svg : '',
    pinned: normalizePinned(raw.pinned),
    is_embedded: normalizePinned(raw.is_embedded),
    element_count: Number.isFinite(rawCount) && rawCount >= 0 ? Math.floor(rawCount) : 0,
    attached_note_ids: normalizeAttachedNoteIds(raw.attached_note_ids),
    created_at: typeof raw.created_at === 'number' ? raw.created_at : Date.now(),
    updated_at: typeof raw.updated_at === 'number' ? raw.updated_at : Date.now(),
    deleted_at: typeof raw.deleted_at === 'number' ? raw.deleted_at : null,
  };
}

function normalizeWhiteboardRecord(raw: Record<string, unknown>): WhiteboardRecord {
  const base = normalizeWhiteboardSummary(raw);
  const sceneJson = normalizeSceneJson(raw.scene_json);
  const inferredCount = Array.isArray(sceneJson.elements) ? sceneJson.elements.length : base.element_count;
  const attachedNoteIds = Array.isArray(raw.attached_note_ids)
    ? base.attached_note_ids ?? []
    : extractAttachedNoteIdsFromScene(sceneJson);
  return {
    ...base,
    element_count: typeof raw.element_count === 'number' ? base.element_count : inferredCount,
    attached_note_ids: attachedNoteIds,
    scene_json: sceneJson,
  };
}

export interface MoteApi {
  readonly baseUrl: string;
  getMeta(): Promise<ServerMeta>;
  getDesktopSettings(): Promise<DesktopSettings>;
  patchDesktopSettings(patch: DesktopSettingsPatch): Promise<DesktopSettings>;
  getWorkspace(): Promise<WorkspaceSnapshot>;
  getNote(id: string): Promise<NoteDetail>;
  getBacklinks(noteId: string): Promise<NoteBacklinksResponse>;
  getNoteHeadings(noteId: string): Promise<NoteHeadingItem[]>;
  listNoteRevisions(noteId: string): Promise<NoteRevisionSummary[]>;
  getNoteRevision(noteId: string, revId: string): Promise<NoteRevisionDetail>;
  restoreNoteRevision(noteId: string, revId: string): Promise<NoteDetail>;
  createNote(input?: CreateNoteInput): Promise<NoteDetail>;
  patchNote(id: string, input: PatchNoteInput): Promise<NoteDetail>;
  appendNote(id: string, content: string): Promise<NoteDetail>;
  deleteNote(id: string, permanent?: boolean): Promise<void>;
  restoreNote(id: string): Promise<NoteDetail | void>;
  createFolder(input: CreateFolderInput): Promise<FolderRecord>;
  patchFolder(id: string, input: PatchFolderInput): Promise<FolderRecord>;
  deleteFolder(id: string): Promise<void>;
  restoreFolder(id: string): Promise<FolderRecord | void>;
  enableDatabase(): Promise<DatabaseRecord>;
  patchDatabase(input: { name?: string; icon?: string; description?: string }): Promise<DatabaseRecord>;
  deleteDatabase(): Promise<void>;
  createProperty(input: CreatePropertyInput): Promise<PropertyDefinitionRecord>;
  patchProperty(id: string, input: PatchPropertyInput): Promise<PropertyDefinitionRecord>;
  deleteProperty(id: string): Promise<void>;
  setNoteProperty(
    noteId: string,
    propId: string,
    valueType: PropertyType,
    valueJson: string,
  ): Promise<NotePropertyValueRecord>;
  deleteNoteProperty(noteId: string, propId: string): Promise<void>;
  createView(input: CreateViewInput): Promise<ViewRecord>;
  patchView(id: string, input: PatchViewInput): Promise<ViewRecord>;
  deleteView(id: string): Promise<void>;
  listTemplates(scope?: TemplateScope): Promise<TemplateRecord[]>;
  getTemplate(id: string): Promise<TemplateRecord>;
  createTemplate(input: CreateTemplateInput): Promise<TemplateRecord>;
  saveNoteAsTemplate(input: SaveNoteAsTemplateInput): Promise<TemplateRecord>;
  updateTemplate(id: string, input: PatchTemplateInput): Promise<TemplateRecord>;
  deleteTemplate(id: string): Promise<void>;
  instantiateTemplate(id: string, input: InstantiateTemplateInput): Promise<NoteDetail>;
  listWhiteboards(opts?: ListWhiteboardsOptions): Promise<WhiteboardSummary[]>;
  getWhiteboard(id: string): Promise<WhiteboardRecord>;
  createWhiteboard(input?: CreateWhiteboardInput): Promise<WhiteboardRecord>;
  patchWhiteboard(id: string, input: PatchWhiteboardInput): Promise<WhiteboardRecord>;
  deleteWhiteboard(id: string, permanent?: boolean): Promise<WhiteboardRecord | void>;
  restoreWhiteboard(id: string): Promise<WhiteboardRecord>;
  searchNotes(q: string, limit?: number): Promise<SearchResult[]>;
  uploadBlob(file: File | Blob): Promise<UploadedBlobResponse>;
  fetchExternalImage(url: string): Promise<UploadedBlobInfo>;
  getBlobUrl(sha256: string, opts?: { thumb?: 'w400' | 'w800' }): string;
  importMarkdown(input: ImportMarkdownInput): Promise<ImportResult>;
  importZip(file: File | Blob, folderId?: string | null): Promise<ImportResult>;
  exportZipUrl(includeTrash?: boolean): string;
  exportNoteMarkdownUrl(id: string): string;
  subscribeEvents(onChange: (event: ServerChangeEvent) => void): () => void;
}

export class MoteApiClient implements MoteApi {
  readonly baseUrl: string;

  constructor(baseUrl: string = '') {
    this.baseUrl = baseUrl.replace(/\/+$/, '');
  }

  private url(path: string): string {
    return `${this.baseUrl}${path}`;
  }

  private async request<T>(path: string, init?: RequestInit): Promise<T> {
    const headers = new Headers(init?.headers);
    if (init?.body && !(init.body instanceof FormData) && !(init.body instanceof Blob) && !headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json');
    }

    const res = await fetch(this.url(path), {
      ...init,
      headers,
    });

    if (!res.ok) {
      let message = `请求失败 (${res.status})`;
      let code: string | undefined;
      try {
        const errBody = (await res.json()) as { error?: string; message?: string; code?: string };
        message = errBody.message || errBody.error || message;
        code = errBody.code || errBody.error;
      } catch {
        // Non-JSON error body
      }
      throw new ApiError(res.status, message, code);
    }

    if (res.status === 204) {
      return undefined as T;
    }

    const text = await res.text();
    if (!text) return undefined as T;
    return JSON.parse(text) as T;
  }

  async getMeta(): Promise<ServerMeta> {
    return this.request<ServerMeta>('/api/v1/meta');
  }

  async getDesktopSettings(): Promise<DesktopSettings> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/desktop/settings');
    return normalizeDesktopSettings(raw);
  }

  async patchDesktopSettings(patch: DesktopSettingsPatch): Promise<DesktopSettings> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/desktop/settings', {
      method: 'PATCH',
      body: JSON.stringify(patch),
    });
    return normalizeDesktopSettings(raw);
  }

  async getWorkspace(): Promise<WorkspaceSnapshot> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/workspace');
    return {
      folders: Array.isArray(raw.folders)
        ? (raw.folders as Record<string, unknown>[]).map(normalizeFolder)
        : [],
      databases: Array.isArray(raw.databases) ? (raw.databases as DatabaseRecord[]) : [],
      property_definitions: Array.isArray(raw.property_definitions)
        ? (raw.property_definitions as Record<string, unknown>[]).map(normalizePropertyDef)
        : [],
      views: Array.isArray(raw.views)
        ? (raw.views as Record<string, unknown>[]).map(normalizeView)
        : [],
      notes: Array.isArray(raw.notes)
        ? (raw.notes as Record<string, unknown>[]).map(normalizeNoteSummary)
        : [],
      property_values: Array.isArray(raw.property_values)
        ? (raw.property_values as Record<string, unknown>[]).map(normalizePropertyValue)
        : [],
      tags: Array.isArray(raw.tags) ? (raw.tags as TagSummary[]) : [],
      templates: Array.isArray(raw.templates)
        ? (raw.templates as Record<string, unknown>[]).map(normalizeTemplate)
        : [],
      backlink_counts: normalizeBacklinkCounts(raw.backlink_counts),
      whiteboards: Array.isArray(raw.whiteboards)
        ? (raw.whiteboards as Record<string, unknown>[]).map(normalizeWhiteboardSummary)
        : [],
    };
  }

  async getNote(id: string): Promise<NoteDetail> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/notes/${encodeURIComponent(id)}`,
    );
    return normalizeNoteDetail(raw);
  }

  async getBacklinks(noteId: string): Promise<NoteBacklinksResponse> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/notes/${encodeURIComponent(noteId)}/backlinks`,
    );
    return {
      backlinks: Array.isArray(raw?.backlinks)
        ? (raw.backlinks as Record<string, unknown>[]).map(normalizeBacklinkItem)
        : [],
      outlinks: Array.isArray(raw?.outlinks)
        ? (raw.outlinks as Record<string, unknown>[]).map(normalizeOutlinkItem)
        : [],
    };
  }

  async getNoteHeadings(noteId: string): Promise<NoteHeadingItem[]> {
    const raw = await this.request<{ headings?: Record<string, unknown>[] }>(
      `/api/v1/notes/${encodeURIComponent(noteId)}/headings`,
    );
    return Array.isArray(raw?.headings) ? raw.headings.map(normalizeHeadingItem) : [];
  }

  async listNoteRevisions(noteId: string): Promise<NoteRevisionSummary[]> {
    const raw = await this.request<{ revisions?: Record<string, unknown>[] }>(
      `/api/v1/notes/${encodeURIComponent(noteId)}/revisions`,
    );
    return Array.isArray(raw?.revisions) ? raw.revisions.map(normalizeRevisionSummary) : [];
  }

  async getNoteRevision(noteId: string, revId: string): Promise<NoteRevisionDetail> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/notes/${encodeURIComponent(noteId)}/revisions/${encodeURIComponent(revId)}`,
    );
    return normalizeRevisionDetail(raw);
  }

  async restoreNoteRevision(noteId: string, revId: string): Promise<NoteDetail> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/notes/${encodeURIComponent(noteId)}/revisions/${encodeURIComponent(revId)}/restore`,
      { method: 'POST' },
    );
    return normalizeNoteDetail(raw);
  }

  async createNote(input: CreateNoteInput = {}): Promise<NoteDetail> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/notes', {
      method: 'POST',
      body: JSON.stringify(input),
    });
    return normalizeNoteDetail(raw);
  }

  async patchNote(id: string, input: PatchNoteInput): Promise<NoteDetail> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/notes/${encodeURIComponent(id)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(input),
      },
    );
    return normalizeNoteDetail(raw);
  }

  async appendNote(id: string, content: string): Promise<NoteDetail> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/notes/${encodeURIComponent(id)}/append`,
      {
        method: 'POST',
        body: JSON.stringify({ content }),
      },
    );
    return normalizeNoteDetail(raw);
  }

  async deleteNote(id: string, permanent = false): Promise<void> {
    const q = permanent ? '?permanent=true' : '';
    await this.request<void>(`/api/v1/notes/${encodeURIComponent(id)}${q}`, {
      method: 'DELETE',
    });
  }

  async restoreNote(id: string): Promise<NoteDetail | void> {
    const raw = await this.request<Record<string, unknown> | undefined>(
      `/api/v1/notes/${encodeURIComponent(id)}/restore`,
      { method: 'POST' },
    );
    return raw ? normalizeNoteDetail(raw) : undefined;
  }

  async createFolder(input: CreateFolderInput): Promise<FolderRecord> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/folders', {
      method: 'POST',
      body: JSON.stringify(input),
    });
    return normalizeFolder(raw);
  }

  async patchFolder(id: string, input: PatchFolderInput): Promise<FolderRecord> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/folders/${encodeURIComponent(id)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(input),
      },
    );
    return normalizeFolder(raw);
  }

  async deleteFolder(id: string): Promise<void> {
    await this.request<void>(`/api/v1/folders/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  async restoreFolder(id: string): Promise<FolderRecord | void> {
    const raw = await this.request<Record<string, unknown> | undefined>(
      `/api/v1/folders/${encodeURIComponent(id)}/restore`,
      { method: 'POST' },
    );
    return raw ? normalizeFolder(raw) : undefined;
  }

  async enableDatabase(): Promise<DatabaseRecord> {
    return this.request<DatabaseRecord>('/api/v1/database/enable', {
      method: 'POST',
    });
  }

  async patchDatabase(input: {
    name?: string;
    icon?: string;
    description?: string;
  }): Promise<DatabaseRecord> {
    return this.request<DatabaseRecord>('/api/v1/database', {
      method: 'PATCH',
      body: JSON.stringify(input),
    });
  }

  async deleteDatabase(): Promise<void> {
    await this.request<void>('/api/v1/database', {
      method: 'DELETE',
    });
  }

  async createProperty(input: CreatePropertyInput): Promise<PropertyDefinitionRecord> {
    const payload = {
      database_id: input.database_id,
      name: input.name,
      type: input.type,
      config_json: input.config_json ?? (input.config ? JSON.stringify(input.config) : '{}'),
      sort_order: input.sort_order,
    };
    const raw = await this.request<Record<string, unknown>>('/api/v1/properties', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
    return normalizePropertyDef(raw);
  }

  async patchProperty(id: string, input: PatchPropertyInput): Promise<PropertyDefinitionRecord> {
    const payload: Record<string, unknown> = {};
    if (input.name !== undefined) payload.name = input.name;
    if (input.type !== undefined) payload.type = input.type;
    if (input.sort_order !== undefined) payload.sort_order = input.sort_order;
    if (input.config_json !== undefined) {
      payload.config_json = input.config_json;
    } else if (input.config !== undefined) {
      payload.config_json = JSON.stringify(input.config);
    }
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/properties/${encodeURIComponent(id)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(payload),
      },
    );
    return normalizePropertyDef(raw);
  }

  async deleteProperty(id: string): Promise<void> {
    await this.request<void>(`/api/v1/properties/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  async setNoteProperty(
    noteId: string,
    propId: string,
    valueType: PropertyType,
    valueJson: string,
  ): Promise<NotePropertyValueRecord> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/notes/${encodeURIComponent(noteId)}/properties/${encodeURIComponent(propId)}`,
      {
        method: 'PUT',
        body: JSON.stringify({ value_type: valueType, value_json: valueJson }),
      },
    );
    return normalizePropertyValue(raw);
  }

  async deleteNoteProperty(noteId: string, propId: string): Promise<void> {
    await this.request<void>(
      `/api/v1/notes/${encodeURIComponent(noteId)}/properties/${encodeURIComponent(propId)}`,
      {
        method: 'DELETE',
      },
    );
  }

  async createView(input: CreateViewInput): Promise<ViewRecord> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/views', {
      method: 'POST',
      body: JSON.stringify({
        database_id: input.database_id,
        name: input.name,
        view_type: input.view_type,
        filter_json: JSON.stringify(input.filter ?? {}),
        sort_json: JSON.stringify(input.sort ?? []),
        visible_props_json: JSON.stringify(input.visible_props ?? []),
        sort_order: input.sort_order,
      }),
    });
    return normalizeView(raw);
  }

  async patchView(id: string, input: PatchViewInput): Promise<ViewRecord> {
    const payload: Record<string, unknown> = {};
    if (input.name !== undefined) payload.name = input.name;
    if (input.view_type !== undefined) payload.view_type = input.view_type;
    if (input.filter !== undefined) payload.filter_json = JSON.stringify(input.filter);
    if (input.sort !== undefined) payload.sort_json = JSON.stringify(input.sort);
    if (input.visible_props !== undefined) {
      payload.visible_props_json = JSON.stringify(input.visible_props);
    }
    if (input.sort_order !== undefined) payload.sort_order = input.sort_order;
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/views/${encodeURIComponent(id)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(payload),
      },
    );
    return normalizeView(raw);
  }

  async deleteView(id: string): Promise<void> {
    await this.request<void>(`/api/v1/views/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  async listTemplates(scope?: TemplateScope): Promise<TemplateRecord[]> {
    const q = scope ? `?scope=${encodeURIComponent(scope)}` : '';
    const raw = await this.request<{ templates?: Record<string, unknown>[] } | Record<string, unknown>[]>(
      `/api/v1/templates${q}`,
    );
    const list = Array.isArray(raw)
      ? raw
      : Array.isArray(raw?.templates)
        ? raw.templates
        : [];
    return list.map(normalizeTemplate);
  }

  async getTemplate(id: string): Promise<TemplateRecord> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/templates/${encodeURIComponent(id)}`,
    );
    return normalizeTemplate(raw);
  }

  async createTemplate(input: CreateTemplateInput): Promise<TemplateRecord> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/templates', {
      method: 'POST',
      body: JSON.stringify(input),
    });
    return normalizeTemplate(raw);
  }

  async saveNoteAsTemplate(input: SaveNoteAsTemplateInput): Promise<TemplateRecord> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/templates', {
      method: 'POST',
      body: JSON.stringify(input),
    });
    return normalizeTemplate(raw);
  }

  async updateTemplate(id: string, input: PatchTemplateInput): Promise<TemplateRecord> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/templates/${encodeURIComponent(id)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(input),
      },
    );
    return normalizeTemplate(raw);
  }

  async deleteTemplate(id: string): Promise<void> {
    await this.request<void>(`/api/v1/templates/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  }

  async instantiateTemplate(id: string, input: InstantiateTemplateInput): Promise<NoteDetail> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/templates/${encodeURIComponent(id)}/instantiate`,
      {
        method: 'POST',
        body: JSON.stringify(input),
      },
    );
    return normalizeNoteDetail(raw);
  }

  async listWhiteboards(opts: ListWhiteboardsOptions = {}): Promise<WhiteboardSummary[]> {
    const params = new URLSearchParams();
    if (opts.includeDeleted) params.set('include_deleted', 'true');
    if (opts.includeEmbedded) params.set('include_embedded', 'true');
    const qs = params.toString();
    const raw = await this.request<
      { whiteboards?: Record<string, unknown>[] } | Record<string, unknown>[]
    >(`/api/v1/whiteboards${qs ? `?${qs}` : ''}`);
    const list = Array.isArray(raw)
      ? raw
      : Array.isArray(raw?.whiteboards)
        ? raw.whiteboards
        : [];
    return list.map(normalizeWhiteboardSummary);
  }

  async getWhiteboard(id: string): Promise<WhiteboardRecord> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/whiteboards/${encodeURIComponent(id)}`,
    );
    return normalizeWhiteboardRecord(raw);
  }

  async createWhiteboard(input: CreateWhiteboardInput = {}): Promise<WhiteboardRecord> {
    const raw = await this.request<Record<string, unknown>>('/api/v1/whiteboards', {
      method: 'POST',
      body: JSON.stringify(input),
    });
    return normalizeWhiteboardRecord(raw);
  }

  async patchWhiteboard(id: string, input: PatchWhiteboardInput): Promise<WhiteboardRecord> {
    const payload: Record<string, unknown> = {};
    if (input.title !== undefined) payload.title = input.title;
    if (input.folder_id !== undefined) payload.folder_id = input.folder_id;
    if (input.scene_json !== undefined) payload.scene_json = input.scene_json;
    if (input.thumbnail_svg !== undefined) payload.thumbnail_svg = input.thumbnail_svg;
    if (input.pinned !== undefined) payload.pinned = input.pinned;
    if (input.is_embedded !== undefined) payload.is_embedded = input.is_embedded;
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/whiteboards/${encodeURIComponent(id)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(payload),
      },
    );
    return normalizeWhiteboardRecord(raw);
  }

  async deleteWhiteboard(id: string, permanent = false): Promise<WhiteboardRecord | void> {
    const q = permanent ? '?permanent=true' : '';
    const raw = await this.request<Record<string, unknown> | undefined>(
      `/api/v1/whiteboards/${encodeURIComponent(id)}${q}`,
      { method: 'DELETE' },
    );
    return raw && typeof raw === 'object' && 'id' in raw
      ? normalizeWhiteboardRecord(raw)
      : undefined;
  }

  async restoreWhiteboard(id: string): Promise<WhiteboardRecord> {
    const raw = await this.request<Record<string, unknown>>(
      `/api/v1/whiteboards/${encodeURIComponent(id)}/restore`,
      { method: 'POST' },
    );
    return normalizeWhiteboardRecord(raw);
  }

  async searchNotes(q: string, limit = 30): Promise<SearchResult[]> {
    const params = new URLSearchParams({ q, limit: String(limit) });
    const raw = await this.request<{ results?: Record<string, unknown>[] }>(
      `/api/v1/search?${params.toString()}`,
    );
    const list = Array.isArray(raw?.results) ? raw.results : [];
    return list.map((item) => ({
      id: String(item.id ?? ''),
      title: typeof item.title === 'string' ? item.title : '',
      excerpt: typeof item.excerpt === 'string' ? item.excerpt : '',
      snippet: typeof item.snippet === 'string' ? item.snippet : '',
      folder_id: typeof item.folder_id === 'string' && item.folder_id ? item.folder_id : null,
      database_id: typeof item.database_id === 'string' && item.database_id ? item.database_id : null,
      tags: normalizeTags(item.tags),
      updated_at: typeof item.updated_at === 'number' ? item.updated_at : Date.now(),
    }));
  }

  async uploadBlob(file: File | Blob): Promise<UploadedBlobResponse> {
    const form = new FormData();
    const filename = file instanceof File ? file.name : 'upload.bin';
    form.append('file', file, filename);
    const res = await fetch(this.url('/api/v1/blobs'), {
      method: 'POST',
      body: form,
    });
    if (!res.ok) {
      throw new ApiError(res.status, `上传附件失败 (${res.status})`);
    }
    return (await res.json()) as UploadedBlobResponse;
  }

  async fetchExternalImage(url: string): Promise<UploadedBlobInfo> {
    const res = await this.request<UploadedBlobResponse>('/api/v1/blobs/fetch-url', {
      method: 'POST',
      body: JSON.stringify({ url }),
    });
    const rawUrl = typeof res.url === 'string' ? res.url : '';
    const objectUrl = rawUrl
      ? rawUrl.startsWith('/')
        ? this.url(rawUrl)
        : rawUrl
      : this.getBlobUrl(res.sha256);
    return {
      sha256: res.sha256,
      objectUrl,
      mimeType: res.mime_type || 'image/png',
      sizeBytes: res.size_bytes || 0,
      width: res.width ?? null,
      height: res.height ?? null,
    };
  }

  getBlobUrl(sha256: string, opts?: { thumb?: 'w400' | 'w800' }): string {
    const clean = sha256.trim().toLowerCase();
    const q = opts?.thumb ? `?thumb=${encodeURIComponent(opts.thumb)}` : '';
    return this.url(`/api/v1/blobs/${encodeURIComponent(clean)}${q}`);
  }

  async importMarkdown(input: ImportMarkdownInput): Promise<ImportResult> {
    const payload: Record<string, unknown> = { files: input.files };
    if (input.folder_id) {
      payload.folder_id = input.folder_id;
    }
    const raw = await this.request<Record<string, unknown>>('/api/v1/import/markdown', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
    return normalizeImportResult(raw);
  }

  async importZip(file: File | Blob, folderId?: string | null): Promise<ImportResult> {
    const form = new FormData();
    const filename = file instanceof File ? file.name : 'import.zip';
    form.append('file', file, filename);
    if (folderId) {
      form.append('folder_id', folderId);
    }
    const raw = await this.request<Record<string, unknown>>('/api/v1/import/zip', {
      method: 'POST',
      body: form,
    });
    return normalizeImportResult(raw);
  }

  exportZipUrl(includeTrash = false): string {
    return this.url(`/api/v1/export/zip${includeTrash ? '?include_trash=true' : ''}`);
  }

  exportNoteMarkdownUrl(id: string): string {
    return this.url(`/api/v1/notes/${encodeURIComponent(id)}/export/md`);
  }

  subscribeEvents(onChange: (event: ServerChangeEvent) => void): () => void {
    if (typeof window === 'undefined' || typeof EventSource === 'undefined') {
      return () => {};
    }
    let closed = false;
    let source: EventSource | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;

    const connect = () => {
      if (closed) return;
      try {
        source = new EventSource(this.url('/api/v1/events'));
        source.addEventListener('change', (ev) => {
          try {
            const parsed = JSON.parse((ev as MessageEvent).data) as ServerChangeEvent;
            onChange(parsed);
          } catch {
            onChange({ entity: 'workspace', id: '', action: 'upsert' });
          }
        });
        source.onerror = () => {
          if (closed) return;
          source?.close();
          source = null;
          if (!reconnectTimer) {
            reconnectTimer = setTimeout(() => {
              reconnectTimer = null;
              connect();
            }, 2500);
          }
        };
      } catch {
        // Ignore EventSource errors in headless/test environments
      }
    };

    connect();

    return () => {
      closed = true;
      if (reconnectTimer) clearTimeout(reconnectTimer);
      source?.close();
      source = null;
    };
  }
}

export const defaultApiClient = new MoteApiClient('');

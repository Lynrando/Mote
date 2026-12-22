import type { JSONContent } from '@tiptap/react';
import type {
  ApplyLintFixesResult,
  BacklinkItem,
  ChangeEvent,
  CollectionViewDef,
  CommentThread,
  Database,
  DesktopSettings,
  ExportMemoriesResult,
  FolderInfo,
  GraphData,
  ImportExternalMemoriesResult,
  InboxPolicy,
  InboxSweepResult,
  LintReport,
  ListInboxResult,
  ListMemoriesResult,
  ListSkillsResult,
  MemoryItem,
  NoteDetail,
  NotePreview,
  OutlinkItem,
  PropertyDefinition,
  RelayConnectResult,
  RelayPairPreview,
  RelayStatus,
  RevisionSummary,
  SearchHit,
  SidecarMetrics,
  SkillDetail,
  SkillSyncConfig,
  SyncActionResponse,
  SyncInspectResult,
  SyncSkillsResult,
  SyncStatus,
  TagInfo,
  Template,
  UIPrefs,
  UnlinkedMention,
  UpdateStatus,
  VaultsInfo,
  WhiteboardDetail,
  WorkspaceSnapshot,
  WorkspaceStatusSummary,
} from '../types/mote';

export const BLOB_URLS_UPDATED_EVENT = 'mote:blob-urls-updated';
export const CHANGE_EVENT_NAME = 'mote:change-event';

export class MoteApiError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export class MoteApiClient {
  private baseUrl: string;
  private token = '';

  constructor(baseUrl = 'http://127.0.0.1:5230', token = '') {
    this.baseUrl = baseUrl.replace(/\/+$/, '');
    this.token = token.trim();
  }

  setBaseUrl(url: string): void {
    this.baseUrl = url.replace(/\/+$/, '');
  }

  setToken(token: string): void {
    this.token = (token || '').trim();
  }

  getToken(): string {
    return this.token;
  }

  getBaseUrl(): string {
    return this.baseUrl;
  }

  private authHeaders(): Record<string, string> {
    return this.token ? { 'X-Mote-Token': this.token } : {};
  }

  blobUrl(sha256: string, thumb?: number): string {
    const params = new URLSearchParams();
    if (thumb && thumb > 0) params.set('thumb', thumb <= 400 ? 'w400' : 'w800');
    if (this.token) params.set('token', this.token);
    const qs = params.toString();
    return `${this.baseUrl}/api/v1/blobs/${encodeURIComponent(sha256)}${qs ? `?${qs}` : ''}`;
  }

  retryBlobUrl(sha256: string, attempt: number, thumb?: number): string {
    const base = this.blobUrl(sha256, thumb);
    if (!base || attempt <= 0) return base;
    const sep = base.includes('?') ? '&' : '?';
    return `${base}${sep}r=${encodeURIComponent(String(attempt))}`;
  }

  private async request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = { ...this.authHeaders() };
    let payload: BodyInit | undefined;
    if (body instanceof FormData || body instanceof Blob || body instanceof ArrayBuffer) {
      payload = body;
    } else if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      payload = JSON.stringify(body);
    }

    const res = await fetch(`${this.baseUrl}${path}`, {
      method,
      headers,
      body: payload,
    });
    if (!res.ok) {
      let code = 'http_error';
      let msg = `${res.status} ${res.statusText}`;
      try {
        const errObj = (await res.json()) as { error?: string; message?: string };
        if (errObj.error) code = errObj.error;
        if (errObj.message) msg = errObj.message;
      } catch {
        // ignore
      }
      throw new MoteApiError(res.status, code, msg);
    }
    if (res.status === 204) return undefined as T;
    const ct = res.headers.get('content-type') ?? '';
    if (ct.includes('application/json')) {
      return (await res.json()) as T;
    }
    return (await res.text()) as T;
  }

  // Workspace & Meta
  getMeta(): Promise<{ version: string; data_dir: string; sync_enabled: boolean; mcp_endpoint: string }> {
    return this.request('GET', '/api/v1/meta');
  }

  async getWorkspace(): Promise<WorkspaceSnapshot> {
    const raw = await this.request<
      WorkspaceSnapshot & { property_definitions?: WorkspaceSnapshot['properties'] }
    >('GET', '/api/v1/workspace');
    return {
      ...raw,
      notes: raw.notes ?? [],
      folders: raw.folders ?? [],
      databases: raw.databases ?? [],
      properties: raw.properties ?? raw.property_definitions ?? [],
      views: raw.views ?? [],
      property_values: raw.property_values ?? [],
      templates: raw.templates ?? [],
      whiteboards: raw.whiteboards ?? [],
      tags: raw.tags ?? [],
    };
  }

  getSidecarMetrics(): Promise<SidecarMetrics> {
    return this.request('GET', '/api/v1/sidecar/metrics');
  }

  // SSE subscription
  subscribeEvents(onEvent: (ev: ChangeEvent) => void, opts?: { onReconnect?: () => void }): () => void {
    const qs = this.token ? `?token=${encodeURIComponent(this.token)}` : '';
    const es = new EventSource(`${this.baseUrl}/api/v1/events${qs}`);
    let openedOnce = false;
    const handleMsg = (e: MessageEvent<string>) => {
      try {
        const parsed = JSON.parse(e.data) as ChangeEvent;
        onEvent(parsed);
      } catch {
        // ignore heartbeat/comment lines
      }
    };
    es.onopen = () => {
      if (openedOnce) {
        opts?.onReconnect?.();
      } else {
        openedOnce = true;
      }
    };
    es.onmessage = handleMsg;
    es.addEventListener('change', handleMsg as EventListener);
    return () => {
      es.close();
    };
  }

  // Notes
  getNote(id: string): Promise<NoteDetail> {
    return this.request('GET', `/api/v1/notes/${encodeURIComponent(id)}`);
  }

  getNotePreviews(ids: string[], limit = 9): Promise<{ previews: Record<string, NotePreview> }> {
    return this.request('POST', '/api/v1/notes/previews', { ids, limit });
  }

  createNote(input: {
    title?: string;
    folder_id?: string | null;
    database_id?: string | null;
    content_json?: JSONContent;
    content?: string;
    markdown?: string;
    tags?: string[];
    pinned?: boolean;
    hidden?: boolean;
  }): Promise<NoteDetail> {
    const body: Record<string, unknown> = { ...input };
    if (body.content === undefined && typeof body.markdown === 'string') {
      body.content = body.markdown;
    }
    delete body.markdown;
    return this.request('POST', '/api/v1/notes', body);
  }

  updateNote(
    id: string,
    patch: {
      title?: string;
      folder_id?: string | null;
      clear_folder?: boolean;
      database_id?: string | null;
      content_json?: JSONContent;
      content?: string;
      markdown?: string;
      plain_text?: string;
      excerpt?: string;
      cover_blob_hash?: string;
      pinned?: boolean;
      hidden?: boolean;
      tags?: string[];
      save_snapshot?: boolean;
      snapshot_label?: string;
    },
  ): Promise<NoteDetail> {
    const body: Record<string, unknown> = { ...patch };
    if (body.clear_folder) {
      body.folder_id = null;
    }
    delete body.clear_folder;
    if (body.content === undefined && typeof body.markdown === 'string') {
      body.content = body.markdown;
    }
    delete body.markdown;
    return this.request('PATCH', `/api/v1/notes/${encodeURIComponent(id)}`, body);
  }

  deleteNote(id: string, permanent = false): Promise<unknown> {
    return this.request('DELETE', `/api/v1/notes/${encodeURIComponent(id)}${permanent ? '?permanent=true' : ''}`);
  }

  restoreNote(id: string): Promise<NoteDetail> {
    return this.request('POST', `/api/v1/notes/${encodeURIComponent(id)}/restore`);
  }

  getBacklinks(id: string): Promise<{ backlinks: BacklinkItem[]; outlinks?: OutlinkItem[] }> {
    return this.request('GET', `/api/v1/notes/${encodeURIComponent(id)}/backlinks`);
  }

  getUnlinkedMentions(id: string): Promise<{ note_id?: string; title?: string; unlinked_mentions: UnlinkedMention[] }> {
    return this.request('GET', `/api/v1/notes/${encodeURIComponent(id)}/unlinked-mentions`);
  }

  linkMention(targetId: string, sourceNoteId: string): Promise<unknown> {
    return this.request('POST', `/api/v1/notes/${encodeURIComponent(targetId)}/link-mention`, {
      source_note_id: sourceNoteId,
    });
  }

  listRevisions(id: string): Promise<{ revisions: RevisionSummary[] }> {
    return this.request('GET', `/api/v1/notes/${encodeURIComponent(id)}/revisions`);
  }

  createRevision(id: string): Promise<RevisionSummary> {
    return this.request('POST', `/api/v1/notes/${encodeURIComponent(id)}/revisions`, {});
  }

  getRevision(noteId: string, revId: string): Promise<RevisionSummary> {
    return this.request('GET', `/api/v1/notes/${encodeURIComponent(noteId)}/revisions/${encodeURIComponent(revId)}`);
  }

  async restoreRevision(noteId: string, revId: string): Promise<{ note: NoteDetail; backupRevisionId?: string }> {
    const res = await fetch(
      `${this.baseUrl}/api/v1/notes/${encodeURIComponent(noteId)}/revisions/${encodeURIComponent(revId)}/restore`,
      { method: 'POST', headers: this.authHeaders() },
    );
    if (!res.ok) {
      let msg = `${res.status} ${res.statusText}`;
      try {
        const j = (await res.json()) as { message?: string };
        if (j.message) msg = j.message;
      } catch {
        // ignore
      }
      throw new MoteApiError(res.status, 'restore_failed', msg);
    }
    const backupRevisionId = res.headers.get('X-Mote-Backup-Revision-Id') || undefined;
    const note = (await res.json()) as NoteDetail;
    return { note, backupRevisionId };
  }

  exportNoteMarkdown(id: string): Promise<string> {
    return this.request('GET', `/api/v1/notes/${encodeURIComponent(id)}/export/md`);
  }

  exportNoteHtml(id: string, theme: 'light' | 'dark' = 'light'): Promise<string> {
    return this.request('GET', `/api/v1/notes/${encodeURIComponent(id)}/export?format=html&theme=${theme}`);
  }

  async exportNotePdf(id: string, theme: 'light' | 'dark' = 'light'): Promise<Uint8Array> {
    const res = await fetch(`${this.baseUrl}/api/v1/notes/${encodeURIComponent(id)}/export?format=pdf&theme=${theme}`, {
      headers: this.authHeaders(),
    });
    if (!res.ok) throw new MoteApiError(res.status, 'export_pdf_failed', `PDF export failed (${res.status})`);
    return new Uint8Array(await res.arrayBuffer());
  }

  // Comments
  listComments(noteId: string): Promise<{ threads: CommentThread[] }> {
    return this.request('GET', `/api/v1/notes/${encodeURIComponent(noteId)}/comments`);
  }

  createComment(
    noteId: string,
    input: { body: string; scope?: 'inline' | 'block' | 'page'; block_id?: string; quote?: string; author?: string },
  ): Promise<CommentThread> {
    return this.request('POST', `/api/v1/notes/${encodeURIComponent(noteId)}/comments`, {
      body: input.body,
      scope: input.scope || 'page',
      block_id: input.block_id,
      quote: input.quote,
      quote_text: input.quote,
      author: input.author,
    });
  }

  editCommentMessage(msgId: string, body: string): Promise<unknown> {
    return this.request('PATCH', `/api/v1/comments/messages/${encodeURIComponent(msgId)}`, { body });
  }

  replyComment(threadId: string, body: string, author = 'You'): Promise<CommentThread> {
    return this.request('POST', `/api/v1/comments/${encodeURIComponent(threadId)}/replies`, { body, author });
  }

  resolveComment(threadId: string, resolved: boolean): Promise<CommentThread> {
    return this.request('POST', `/api/v1/comments/${encodeURIComponent(threadId)}/resolve`, { resolved });
  }

  deleteComment(id: string): Promise<unknown> {
    return this.request('DELETE', `/api/v1/comments/${encodeURIComponent(id)}`);
  }

  // Folders
  createFolder(input: { name: string; parent_id?: string | null; icon?: string; hidden?: boolean }): Promise<FolderInfo> {
    return this.request('POST', '/api/v1/folders', input);
  }

  updateFolder(
    id: string,
    patch: { name?: string; parent_id?: string | null; clear_parent?: boolean; icon?: string; hidden?: boolean },
  ): Promise<FolderInfo> {
    const body: Record<string, unknown> = { ...patch };
    if (body.clear_parent) {
      body.parent_id = null;
    }
    delete body.clear_parent;
    return this.request('PATCH', `/api/v1/folders/${encodeURIComponent(id)}`, body);
  }

  deleteFolder(id: string, permanent = false): Promise<unknown> {
    return this.request('DELETE', `/api/v1/folders/${encodeURIComponent(id)}${permanent ? '?permanent=true' : ''}`);
  }

  restoreFolder(id: string): Promise<FolderInfo> {
    return this.request('POST', `/api/v1/folders/${encodeURIComponent(id)}/restore`);
  }

  // Collections
  createCollection(input: { name: string; folder_id?: string | null; icon?: string; description?: string; template?: string; hidden?: boolean }): Promise<Database> {
    return this.request('POST', '/api/v1/collections', input);
  }

  updateCollection(id: string, patch: { name?: string; description?: string; icon?: string; folder_id?: string | null; hidden?: boolean }): Promise<Database> {
    return this.request('PATCH', `/api/v1/collections/${encodeURIComponent(id)}`, patch);
  }

  deleteCollection(id: string, permanent = false): Promise<unknown> {
    return this.request('DELETE', `/api/v1/collections/${encodeURIComponent(id)}${permanent ? '?permanent=true' : ''}`);
  }

  restoreCollection(id: string): Promise<Database> {
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(id)}/restore`);
  }

  createCollectionProperty(
    colId: string,
    input: { name: string; type: PropertyDefinition['type']; config_json?: string },
  ): Promise<PropertyDefinition> {
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(colId)}/properties`, input);
  }

  updateCollectionProperty(
    colId: string,
    propId: string,
    patch: { name?: string; type?: string; config_json?: string | Record<string, unknown>; visibility?: string; sort_order?: string },
  ): Promise<PropertyDefinition> {
    const body: Record<string, unknown> = { ...patch };
    if (typeof patch.config_json === 'string') {
      try {
        body.config_json = JSON.parse(patch.config_json);
      } catch {
        // leave string
      }
    }
    return this.request('PATCH', `/api/v1/collections/${encodeURIComponent(colId)}/properties/${encodeURIComponent(propId)}`, body);
  }

  deleteCollectionProperty(colId: string, propId: string): Promise<unknown> {
    return this.request('DELETE', `/api/v1/collections/${encodeURIComponent(colId)}/properties/${encodeURIComponent(propId)}`);
  }

  createCollectionView(
    colId: string,
    input: {
      name: string;
      view_type: CollectionViewDef['view_type'];
      group_by?: string;
      filter_json?: string | Record<string, unknown>;
      sort_json?: string | unknown[];
      visible_props_json?: string | Record<string, unknown> | string[];
    },
  ): Promise<CollectionViewDef> {
    const body: Record<string, unknown> = { name: input.name, view_type: input.view_type };
    if (input.group_by) body.group_by = input.group_by;
    if (input.filter_json !== undefined) {
      body.filter_json = typeof input.filter_json === 'string' ? JSON.parse(input.filter_json) : input.filter_json;
    }
    if (input.sort_json !== undefined) {
      body.sort_json = typeof input.sort_json === 'string' ? JSON.parse(input.sort_json) : input.sort_json;
    }
    if (input.visible_props_json !== undefined) {
      body.visible_props_json =
        typeof input.visible_props_json === 'string' ? JSON.parse(input.visible_props_json) : input.visible_props_json;
    }
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(colId)}/views`, body);
  }

  updateCollectionView(
    colId: string,
    viewId: string,
    patch: {
      name?: string;
      view_type?: string;
      group_by?: string;
      filter_json?: string | Record<string, unknown>;
      sort_json?: string | unknown[];
      visible_props_json?: string | Record<string, unknown> | string[];
    },
  ): Promise<CollectionViewDef> {
    const body: Record<string, unknown> = {};
    if (patch.name !== undefined) body.name = patch.name;
    if (patch.view_type !== undefined) body.view_type = patch.view_type;
    if (patch.group_by !== undefined) body.group_by = patch.group_by;
    if (patch.filter_json !== undefined) {
      body.filter_json = typeof patch.filter_json === 'string' ? JSON.parse(patch.filter_json) : patch.filter_json;
    }
    if (patch.sort_json !== undefined) {
      body.sort_json = typeof patch.sort_json === 'string' ? JSON.parse(patch.sort_json) : patch.sort_json;
    }
    if (patch.visible_props_json !== undefined) {
      body.visible_props_json =
        typeof patch.visible_props_json === 'string' ? JSON.parse(patch.visible_props_json) : patch.visible_props_json;
    }
    return this.request('PATCH', `/api/v1/collections/${encodeURIComponent(colId)}/views/${encodeURIComponent(viewId)}`, body);
  }

  duplicateCollectionView(colId: string, viewId: string, name?: string): Promise<CollectionViewDef> {
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(colId)}/views/${encodeURIComponent(viewId)}/duplicate`, name ? { name } : {});
  }

  reorderCollectionViews(colId: string, viewIds: string[]): Promise<{ views: CollectionViewDef[] }> {
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(colId)}/views/reorder`, { view_ids: viewIds });
  }

  deleteCollectionView(colId: string, viewId: string): Promise<unknown> {
    return this.request('DELETE', `/api/v1/collections/${encodeURIComponent(colId)}/views/${encodeURIComponent(viewId)}`);
  }

  listCollectionRecords(colId: string, opts?: { view?: string; limit?: number }): Promise<{ records: unknown[]; total: number }> {
    const q = new URLSearchParams();
    if (opts?.view) q.set('view', opts.view);
    if (opts?.limit) q.set('limit', String(opts.limit));
    const qs = q.toString() ? `?${q.toString()}` : '';
    return this.request('GET', `/api/v1/collections/${encodeURIComponent(colId)}/records${qs}`);
  }

  createCollectionRecord(colId: string, input: { title?: string; properties?: Record<string, unknown>; tags?: string[]; content_json?: JSONContent }): Promise<NoteDetail> {
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(colId)}/records`, input);
  }

  setNotePropertyValue(noteId: string, propId: string, valueType: string, value: unknown): Promise<unknown> {
    return this.request('PUT', `/api/v1/notes/${encodeURIComponent(noteId)}/properties/${encodeURIComponent(propId)}`, {
      value_type: valueType,
      value_json: JSON.stringify(value),
    });
  }

  deleteNotePropertyValue(noteId: string, propId: string): Promise<unknown> {
    return this.request('DELETE', `/api/v1/notes/${encodeURIComponent(noteId)}/properties/${encodeURIComponent(propId)}`);
  }

  // Collection Templates (full CRUD + default + duplicate + instantiate with overrides)
  listCollectionTemplates(colId: string): Promise<{ templates: Template[] }> {
    return this.request('GET', `/api/v1/collections/${encodeURIComponent(colId)}/templates`);
  }

  getCollectionTemplate(colId: string, tplId: string): Promise<Template> {
    return this.request('GET', `/api/v1/collections/${encodeURIComponent(colId)}/templates/${encodeURIComponent(tplId)}`);
  }

  createCollectionTemplate(
    colId: string,
    input: {
      name: string;
      from_note_id?: string;
      icon?: string;
      description?: string;
      title_pattern?: string;
      content_json?: JSONContent | null;
      content?: string;
      tags?: string[];
      properties?: Record<string, unknown>;
      is_default?: boolean;
    },
  ): Promise<Template> {
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(colId)}/templates`, input);
  }

  updateCollectionTemplate(
    colId: string,
    tplId: string,
    patch: {
      name?: string;
      icon?: string;
      description?: string;
      title_pattern?: string;
      content_json?: JSONContent | null;
      content?: string;
      tags?: string[];
      properties?: Record<string, unknown>;
      unset_properties?: string[];
      is_default?: boolean;
    },
  ): Promise<Template> {
    return this.request('PATCH', `/api/v1/collections/${encodeURIComponent(colId)}/templates/${encodeURIComponent(tplId)}`, patch);
  }

  deleteCollectionTemplate(colId: string, tplId: string): Promise<unknown> {
    return this.request('DELETE', `/api/v1/collections/${encodeURIComponent(colId)}/templates/${encodeURIComponent(tplId)}`);
  }

  duplicateCollectionTemplate(colId: string, tplId: string): Promise<Template> {
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(colId)}/templates/${encodeURIComponent(tplId)}/duplicate`, {});
  }

  setDefaultCollectionTemplate(colId: string, tplId: string): Promise<Template> {
    return this.request('POST', `/api/v1/collections/${encodeURIComponent(colId)}/templates/${encodeURIComponent(tplId)}/default`, {});
  }

  clearDefaultCollectionTemplate(colId: string): Promise<unknown> {
    return this.request('DELETE', `/api/v1/collections/${encodeURIComponent(colId)}/templates/default`);
  }

  instantiateCollectionTemplate(
    colId: string,
    tplId?: string,
    overrides?: { title?: string; extra_tags?: string[]; properties?: Record<string, unknown> },
  ): Promise<NoteDetail> {
    if (tplId) {
      return this.request(
        'POST',
        `/api/v1/collections/${encodeURIComponent(colId)}/templates/${encodeURIComponent(tplId)}/instantiate`,
        overrides ?? {},
      );
    }
    return this.request(
      'POST',
      `/api/v1/collections/${encodeURIComponent(colId)}/templates/instantiate`,
      overrides ?? {},
    );
  }

  // Templates
  createTemplate(input: Partial<Template>): Promise<Template> {
    return this.request('POST', '/api/v1/templates', input);
  }

  instantiateTemplate(id: string, input?: { folder_id?: string | null; title?: string }): Promise<NoteDetail> {
    return this.request('POST', `/api/v1/templates/${encodeURIComponent(id)}/instantiate`, input ?? {});
  }

  deleteTemplate(id: string): Promise<unknown> {
    return this.request('DELETE', `/api/v1/templates/${encodeURIComponent(id)}`);
  }

  // Whiteboards
  getWhiteboard(id: string): Promise<WhiteboardDetail> {
    return this.request('GET', `/api/v1/whiteboards/${encodeURIComponent(id)}`);
  }

  createWhiteboard(input: { title: string; folder_id?: string | null; is_embedded?: boolean; hidden?: boolean }): Promise<WhiteboardDetail> {
    return this.request('POST', '/api/v1/whiteboards', input);
  }

  updateWhiteboard(
    id: string,
    patch: { title?: string; folder_id?: string | null; scene_json?: unknown; thumbnail_svg?: string; pinned?: boolean; hidden?: boolean },
  ): Promise<WhiteboardDetail> {
    return this.request('PATCH', `/api/v1/whiteboards/${encodeURIComponent(id)}`, patch);
  }

  deleteWhiteboard(id: string, permanent = false): Promise<unknown> {
    return this.request('DELETE', `/api/v1/whiteboards/${encodeURIComponent(id)}${permanent ? '?permanent=true' : ''}`);
  }

  restoreWhiteboard(id: string): Promise<WhiteboardDetail> {
    return this.request('POST', `/api/v1/whiteboards/${encodeURIComponent(id)}/restore`);
  }

  whiteboardFromMermaid(input: {
    title?: string;
    code: string;
    folder_id?: string | null;
    whiteboard_ref?: string;
    replace?: boolean;
    is_embedded?: boolean;
  }): Promise<WhiteboardDetail> {
    return this.request('POST', '/api/v1/whiteboards/from-mermaid', input);
  }

  whiteboardToMermaid(id: string): Promise<{ whiteboard_id: string; code: string; element_count: number }> {
    return this.request('GET', `/api/v1/whiteboards/${encodeURIComponent(id)}/mermaid`);
  }

  exportWhiteboardSvg(id: string, dark = false): Promise<string> {
    return this.request('GET', `/api/v1/whiteboards/${encodeURIComponent(id)}/svg${dark ? '?dark=1' : ''}`);
  }

  attachNoteToWhiteboard(
    wbId: string,
    input: { note_id: string; x?: number; y?: number; display_mode?: 'compact' | 'expanded' },
  ): Promise<WhiteboardDetail> {
    return this.request('POST', `/api/v1/whiteboards/${encodeURIComponent(wbId)}/attach-note`, input);
  }

  detachNoteFromWhiteboard(wbId: string, noteId: string): Promise<WhiteboardDetail> {
    return this.request(
      'DELETE',
      `/api/v1/whiteboards/${encodeURIComponent(wbId)}/attach-note/${encodeURIComponent(noteId)}`,
    );
  }

  // Search, Tags, Graph, Trash, Demo
  search(query: string, opts?: { mode?: 'fts' | 'hybrid'; limit?: number; include_hidden?: boolean }): Promise<{ notes: SearchHit[]; results?: SearchHit[] }> {
    const q = new URLSearchParams({ q: query });
    if (opts?.mode) q.set('mode', opts.mode);
    if (opts?.limit) q.set('limit', String(opts.limit));
    if (opts?.include_hidden) q.set('include_hidden', 'true');
    return this.request('GET', `/api/v1/search?${q.toString()}`);
  }

  listTags(): Promise<{ tags: TagInfo[] }> {
    return this.request('GET', '/api/v1/tags');
  }

  deleteTag(tag: string): Promise<unknown> {
    return this.request('DELETE', `/api/v1/tags/${encodeURIComponent(tag)}`);
  }

  getGraph(includeHidden = false): Promise<GraphData> {
    return this.request('GET', `/api/v1/graph${includeHidden ? '?include_hidden=true' : ''}`);
  }

  emptyTrash(includeHidden = false): Promise<unknown> {
    return this.request('DELETE', `/api/v1/trash${includeHidden ? '?include_hidden=1' : ''}`);
  }

  seedDemo(reset = false): Promise<unknown> {
    return this.request('POST', '/api/v1/demo/seed', { reset });
  }

  // Blobs
  async uploadBlob(file: File | Blob, filename?: string): Promise<{ sha256: string; mime_type: string; size_bytes: number; width?: number; height?: number }> {
    const fd = new FormData();
    fd.append('file', file, filename ?? (file instanceof File ? file.name : 'attachment'));
    return this.request('POST', '/api/v1/blobs', fd);
  }

  fetchBlobFromUrl(url: string): Promise<{ sha256: string; mime_type: string; size_bytes: number; width?: number; height?: number }> {
    return this.request('POST', '/api/v1/blobs/fetch-url', { url });
  }

  // Markdown parse/stringify for external .md files
  parseMarkdown(markdown: string): Promise<{ content_json: JSONContent; plain_text: string; excerpt: string }> {
    return this.request('POST', '/api/v1/markdown/parse', { markdown });
  }

  stringifyMarkdown(content_json: JSONContent): Promise<{ markdown: string }> {
    return this.request('POST', '/api/v1/markdown/stringify', { content_json });
  }

  // Sync
  getSyncStatus(): Promise<SyncStatus> {
    return this.request('GET', '/api/v1/sync/status');
  }

  inspectSyncFolder(syncDir: string): Promise<SyncInspectResult> {
    return this.request('POST', '/api/v1/sync/inspect', { sync_dir: syncDir });
  }

  putSyncConfig(input: {
    enabled: boolean;
    sync_dir: string;
    passphrase?: string;
    credential_kind?: 'auto' | 'passphrase' | 'recovery';
  }): Promise<SyncActionResponse> {
    return this.request('PUT', '/api/v1/sync/config', input);
  }

  syncNow(): Promise<SyncActionResponse> {
    return this.request('POST', '/api/v1/sync/now', {});
  }

  syncUnlock(credential: string, credentialKind: 'auto' | 'passphrase' | 'recovery' = 'auto'): Promise<SyncActionResponse> {
    return this.request('POST', '/api/v1/sync/unlock', {
      credential,
      credential_kind: credentialKind,
    });
  }

  syncLock(): Promise<SyncActionResponse> {
    return this.request('POST', '/api/v1/sync/lock', {});
  }

  ackSyncRecovery(): Promise<SyncActionResponse> {
    return this.request('POST', '/api/v1/sync/recovery/ack', {});
  }

  changeSyncPassphrase(newPassphrase: string, rotateRecovery = false): Promise<SyncActionResponse> {
    return this.request('POST', '/api/v1/sync/passphrase', {
      new_passphrase: newPassphrase,
      rotate_recovery: rotateRecovery,
    });
  }

  syncGC(dryRun = false): Promise<unknown> {
    return this.request('POST', '/api/v1/sync/gc', { dry_run: dryRun });
  }

  // Peer Relay Sync
  getRelayStatus(): Promise<RelayStatus> {
    return this.request('GET', '/api/v1/sync/relay/status');
  }

  prepareRelayPair(endpoint: string, code: string): Promise<RelayPairPreview> {
    return this.request('POST', '/api/v1/sync/relay/prepare', { endpoint, code });
  }

  connectRelay(input: {
    endpoint: string;
    code?: string;
    token?: string;
    mode?: 'merge' | 'replace' | 'replace_clean';
  }): Promise<RelayConnectResult> {
    return this.request('POST', '/api/v1/sync/relay/connect', input);
  }

  syncRelayNow(): Promise<RelayConnectResult> {
    return this.request('POST', '/api/v1/sync/relay/now', {});
  }

  disconnectRelay(): Promise<RelayConnectResult> {
    return this.request('DELETE', '/api/v1/sync/relay');
  }

  // Settings, UI Prefs, Vaults, Import/Export
  getDesktopSettings(): Promise<DesktopSettings> {
    return this.request('GET', '/api/v1/desktop/settings');
  }

  patchDesktopSettings(patch: Partial<DesktopSettings>): Promise<DesktopSettings> {
    return this.request('PATCH', '/api/v1/desktop/settings', patch);
  }

  getUIPrefs(): Promise<UIPrefs> {
    return this.request('GET', '/api/v1/ui-prefs');
  }

  patchUIPrefs(patch: Partial<UIPrefs>): Promise<UIPrefs> {
    return this.request('PATCH', '/api/v1/ui-prefs', patch);
  }

  getVaults(): Promise<VaultsInfo> {
    return this.request('GET', '/api/v1/vaults');
  }

  recordVault(path: string, active = true): Promise<unknown> {
    return this.request('POST', '/api/v1/vaults/record', { path, active });
  }

  removeRecentVault(path: string): Promise<{ recent: VaultsInfo['recent'] }> {
    return this.request('POST', '/api/v1/vaults/remove', { path });
  }

  async exportZipBlob(includeTrash = false): Promise<Uint8Array> {
    const res = await fetch(`${this.baseUrl}/api/v1/export/zip${includeTrash ? '?include_trash=true' : ''}`, {
      headers: this.authHeaders(),
    });
    if (!res.ok) throw new MoteApiError(res.status, 'export_failed', 'Failed to export backup archive');
    return new Uint8Array(await res.arrayBuffer());
  }

  async importZip(file: File): Promise<unknown> {
    const fd = new FormData();
    fd.append('file', file);
    return this.request('POST', '/api/v1/import/zip', fd);
  }

  importMarkdown(
    files: Array<{ path: string; content: string }>,
    folderId?: string | null,
  ): Promise<{ folders_created: number; notes_created: number; blobs_created: number; links_resolved: number; note_ids: string[] }> {
    return this.request('POST', '/api/v1/import/markdown', {
      files,
      folder_id: folderId || undefined,
    });
  }

  // Software Updater
  getUpdateStatus(): Promise<UpdateStatus> {
    return this.request('GET', '/api/v1/update/status');
  }

  checkForUpdates(opts?: { auto?: boolean }): Promise<UpdateStatus> {
    const qs = opts?.auto ? '?auto=1' : '';
    return this.request('POST', `/api/v1/update/check${qs}`, {});
  }

  downloadUpdate(): Promise<UpdateStatus> {
    return this.request('POST', '/api/v1/update/download', {});
  }

  applyUpdate(opts?: { managedByHost?: boolean }): Promise<UpdateStatus> {
    return this.request('POST', '/api/v1/update/apply', opts?.managedByHost ? { managed_by_host: true } : {});
  }

  // --- Inbox (Memos-style zero-friction capture & 2-stage lifecycle) ---
  listInbox(opts?: { state?: 'active' | 'stale' | 'all'; query?: string; tag?: string; limit?: number; offset?: number }): Promise<ListInboxResult> {
    const q = new URLSearchParams();
    if (opts?.state) q.set('state', opts.state);
    if (opts?.query) q.set('q', opts.query);
    if (opts?.tag) q.set('tag', opts.tag);
    if (opts?.limit) q.set('limit', String(opts.limit));
    if (opts?.offset) q.set('offset', String(opts.offset));
    const qs = q.toString() ? `?${q.toString()}` : '';
    return this.request('GET', `/api/v1/inbox${qs}`);
  }

  captureInbox(input: { title?: string; content?: string; content_json?: JSONContent; tags?: string[]; pinned?: boolean }): Promise<NoteDetail> {
    return this.request('POST', '/api/v1/inbox', input);
  }

  triageInboxItem(
    id: string,
    input: {
      action: 'move' | 'archive' | 'restore_active' | 'snooze' | 'trash' | 'promote_memory';
      folder?: string;
      collection?: string;
      title?: string;
      tags?: string[];
      snooze_days?: number;
      memory_kind?: string;
      memory_scope?: string;
      memory_project?: string;
    },
  ): Promise<NoteDetail> {
    return this.request('POST', `/api/v1/inbox/${encodeURIComponent(id)}/triage`, input);
  }

  snoozeInboxItem(id: string, days = 7): Promise<NoteDetail> {
    return this.request('POST', `/api/v1/inbox/${encodeURIComponent(id)}/snooze`, { days });
  }

  sweepInbox(dryRun = false): Promise<InboxSweepResult> {
    return this.request('POST', '/api/v1/inbox/sweep', { dry_run: dryRun });
  }

  getInboxPolicy(): Promise<InboxPolicy> {
    return this.request('GET', '/api/v1/inbox/policy');
  }

  updateInboxPolicy(policy: InboxPolicy): Promise<InboxPolicy> {
    return this.request('PATCH', '/api/v1/inbox/policy', policy);
  }

  // --- Managed Agent Skills Hub ---
  listSkills(): Promise<ListSkillsResult> {
    return this.request('GET', '/api/v1/skills');
  }

  getSkill(slug: string): Promise<SkillDetail> {
    return this.request('GET', `/api/v1/skills/${encodeURIComponent(slug)}`);
  }

  createSkill(input: { slug: string; description?: string; content: string; enabled?: boolean; targets?: string[] }): Promise<SkillDetail> {
    return this.request('POST', '/api/v1/skills', input);
  }

  updateSkill(
    slug: string,
    input: { description?: string; content?: string; enabled?: boolean; targets?: string[]; set_targets?: boolean },
  ): Promise<SkillDetail> {
    return this.request('PATCH', `/api/v1/skills/${encodeURIComponent(slug)}`, input);
  }

  deleteSkill(slug: string, permanent = false): Promise<{ deleted: boolean }> {
    return this.request('DELETE', `/api/v1/skills/${encodeURIComponent(slug)}${permanent ? '?permanent=true' : ''}`);
  }

  resetBuiltinSkill(slug: string): Promise<SkillDetail> {
    return this.request('POST', `/api/v1/skills/${encodeURIComponent(slug)}/reset`, {});
  }

  syncSkills(input?: {
    skill?: string;
    targets?: string[];
    custom_dir?: string;
    prune?: boolean;
    force?: boolean;
    dry_run?: boolean;
  }): Promise<SyncSkillsResult> {
    return this.request('POST', '/api/v1/skills/sync', input || {});
  }

  getSkillSyncConfig(): Promise<SkillSyncConfig> {
    return this.request('GET', '/api/v1/skills/config');
  }

  updateSkillSyncConfig(cfg: SkillSyncConfig): Promise<SkillSyncConfig> {
    return this.request('PATCH', '/api/v1/skills/config', cfg);
  }

  importSkillDir(dir: string, slug?: string): Promise<SkillDetail> {
    return this.request('POST', '/api/v1/skills/import', { dir, slug });
  }

  // --- Workspace Lint ---
  lintWorkspace(scope = 'all'): Promise<LintReport> {
    return this.request('POST', '/api/v1/lint', { scope });
  }

  applyLintFixes(input?: { scope?: string; ids?: string[]; dry_run?: boolean }): Promise<ApplyLintFixesResult> {
    return this.request('POST', '/api/v1/lint/fix', input || {});
  }

  // --- Unified Agent Memory ---
  listMemories(opts?: {
    kind?: string;
    scope?: string;
    project?: string;
    agent?: string;
    status?: string;
    pinned?: boolean;
    query?: string;
    limit?: number;
  }): Promise<ListMemoriesResult> {
    const q = new URLSearchParams();
    if (opts?.kind) q.set('kind', opts.kind);
    if (opts?.scope) q.set('scope', opts.scope);
    if (opts?.project) q.set('project', opts.project);
    if (opts?.agent) q.set('agent', opts.agent);
    if (opts?.status) q.set('status', opts.status);
    if (opts?.pinned) q.set('pinned', 'true');
    if (opts?.query) q.set('q', opts.query);
    if (opts?.limit) q.set('limit', String(opts.limit));
    const qs = q.toString() ? `?${q.toString()}` : '';
    return this.request('GET', `/api/v1/memory${qs}`);
  }

  recallMemories(input: { query?: string; project?: string; kind?: string; limit?: number }): Promise<ListMemoriesResult> {
    return this.request('POST', '/api/v1/memory/recall', input);
  }

  remember(input: {
    title: string;
    content?: string;
    kind?: string;
    scope?: string;
    project?: string;
    source_agent?: string;
    status?: string;
    confidence?: string;
    pinned?: boolean;
    tags?: string[];
  }): Promise<MemoryItem> {
    return this.request('POST', '/api/v1/memory', input);
  }

  verifyMemory(id: string): Promise<MemoryItem> {
    return this.request('POST', `/api/v1/memory/${encodeURIComponent(id)}/verify`, {});
  }

  importExternalMemories(input?: {
    from?: string[];
    custom_path?: string;
    mark_needs_review?: boolean;
    dry_run?: boolean;
  }): Promise<ImportExternalMemoriesResult> {
    return this.request('POST', '/api/v1/memory/import', input || {});
  }

  exportMemories(input?: {
    targets?: string[];
    file_path?: string;
    project?: string;
    pinned_only?: boolean;
    dry_run?: boolean;
  }): Promise<ExportMemoriesResult> {
    return this.request('POST', '/api/v1/memory/export', input || {});
  }

  getWorkspaceStatus(): Promise<WorkspaceStatusSummary> {
    return this.request('GET', '/api/v1/status');
  }
}

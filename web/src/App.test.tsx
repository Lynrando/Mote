import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';
import type {
  CreateFolderInput,
  CreateNoteInput,
  CreatePropertyInput,
  CreateViewInput,
  MoteApi,
  PatchFolderInput,
  PatchNoteInput,
  PatchPropertyInput,
  PatchViewInput,
} from './api/client';
import {
  SYS_DEFAULT_DATABASE_ID,
  SYS_DEFAULT_DATABASE_NAME,
  SYS_PROP_TAGS_ID,
  SYS_PROP_TAGS_NAME,
  normalizeTagLabel,
  type DatabaseRecord,
  type FolderRecord,
  type NoteDetail,
  type NotePropertyValueRecord,
  type PropertyDefinitionRecord,
  type PropertyOption,
  type PropertyType,
  type SearchResult,
  type ServerChangeEvent,
  type ServerMeta,
  type UploadedBlobResponse,
  type ViewRecord,
  type WorkspaceSnapshot,
} from './core';

/**
 * Clean in-memory mock implementing the exact local Go REST + SSE contract.
 */
class MockMoteApi implements MoteApi {
  readonly baseUrl = 'http://127.0.0.1:5230';
  private seq = 0;
  private listeners = new Set<(ev: ServerChangeEvent) => void>();

  folders: FolderRecord[] = [];
  databases: DatabaseRecord[] = [];
  propertyDefinitions: PropertyDefinitionRecord[] = [
    {
      id: SYS_PROP_TAGS_ID,
      database_id: null,
      name: SYS_PROP_TAGS_NAME,
      type: 'multi_select',
      config_json: JSON.stringify({ options: {} }),
      sort_order: 'a0',
      created_at: 1000,
      updated_at: 1000,
      deleted_at: null,
    },
  ];
  views: ViewRecord[] = [];
  notes = new Map<string, NoteDetail>();
  propertyValues = new Map<string, NotePropertyValueRecord>();

  private nextId(prefix: string): string {
    return `${prefix}-${++this.seq}`;
  }

  emitEvent(ev: ServerChangeEvent) {
    for (const fn of this.listeners) fn(ev);
  }

  private ensureTagOptions(labels: string[]): string[] {
    const tagsDef = this.propertyDefinitions.find((p) => p.id === SYS_PROP_TAGS_ID)!;
    const cfg = JSON.parse(tagsDef.config_json) as { options: Record<string, PropertyOption> };
    const options = cfg.options ?? {};
    const ids: string[] = [];
    for (const label of labels) {
      const norm = normalizeTagLabel(label);
      if (!norm) continue;
      let existing = Object.values(options).find((o) => normalizeTagLabel(o.label) === norm);
      if (!existing) {
        const id = `tag-${norm}`;
        existing = { id, label: label.trim(), color: 'slate', order: norm };
        options[id] = existing;
      }
      ids.push(existing.id);
    }
    tagsDef.config_json = JSON.stringify({ ...cfg, options });
    return ids;
  }

  async getMeta(): Promise<ServerMeta> {
    return {
      app: 'mote',
      mode: 'local',
      version: '0.2.0',
      data_dir: '/Users/test/.mote',
      mcp_endpoint: '/mcp',
    };
  }

  async getWorkspace(): Promise<WorkspaceSnapshot> {
    const summaries = Array.from(this.notes.values()).map(
      ({ content_json: _cj, plain_text: _pt, properties: _pr, ...summary }) => ({ ...summary }),
    );
    const tagCounts = new Map<string, number>();
    const tagsDef = this.propertyDefinitions.find((p) => p.id === SYS_PROP_TAGS_ID);
    const cfg = tagsDef
      ? (JSON.parse(tagsDef.config_json) as { options?: Record<string, PropertyOption> })
      : {};
    for (const n of summaries) {
      if (n.deleted_at !== null) continue;
      for (const lbl of n.tags) {
        const opt = Object.values(cfg.options ?? {}).find(
          (o) => normalizeTagLabel(o.label) === normalizeTagLabel(lbl),
        );
        if (opt) tagCounts.set(opt.id, (tagCounts.get(opt.id) ?? 0) + 1);
      }
    }
    const tags = Object.values(cfg.options ?? {})
      .map((o) => ({ id: o.id, label: o.label, color: o.color, count: tagCounts.get(o.id) ?? 0 }))
      .filter((t) => t.count > 0);

    return {
      folders: this.folders.map((f) => ({ ...f })),
      databases: this.databases.map((d) => ({ ...d })),
      property_definitions: this.propertyDefinitions.map((p) => ({ ...p })),
      views: this.views.map((v) => ({ ...v })),
      notes: summaries,
      property_values: Array.from(this.propertyValues.values()).map((pv) => ({ ...pv })),
      tags,
    };
  }

  async getNote(id: string): Promise<NoteDetail> {
    const n = this.notes.get(id);
    if (!n) throw new Error('Note not found');
    return structuredClone(n);
  }

  async createNote(input: CreateNoteInput = {}): Promise<NoteDetail> {
    const now = Date.now() + this.seq;
    const id = this.nextId('note');
    const plain = input.content ?? '';
    const contentJson =
      input.content_json ??
      (plain
        ? { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: plain }] }] }
        : { type: 'doc', content: [{ type: 'paragraph' }] });
    const tags = input.tags ?? [];
    const detail: NoteDetail = {
      id,
      folder_id: input.database_id ? null : input.folder_id ?? null,
      database_id: input.database_id ?? null,
      title: input.title ?? '',
      excerpt: plain.slice(0, 200),
      plain_text: plain,
      content_json: contentJson,
      cover_blob_hash: '',
      pinned: Boolean(input.pinned),
      tags,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.notes.set(id, detail);
    if (tags.length > 0) {
      const optIds = this.ensureTagOptions(tags);
      this.propertyValues.set(`${id}:${SYS_PROP_TAGS_ID}`, {
        note_id: id,
        property_id: SYS_PROP_TAGS_ID,
        value_type: 'multi_select',
        value_json: JSON.stringify(optIds),
        updated_at: now,
        deleted_at: null,
      });
    }
    return structuredClone(detail);
  }

  async patchNote(id: string, input: PatchNoteInput): Promise<NoteDetail> {
    const existing = this.notes.get(id);
    if (!existing) throw new Error('Note not found');
    const now = Date.now() + ++this.seq;
    const next: NoteDetail = { ...existing, updated_at: now };
    if (input.title !== undefined) next.title = input.title;
    if (input.content_json !== undefined) next.content_json = input.content_json;
    if (input.plain_text !== undefined) next.plain_text = input.plain_text;
    if (input.excerpt !== undefined) next.excerpt = input.excerpt;
    if (input.cover_blob_hash !== undefined) next.cover_blob_hash = input.cover_blob_hash;
    if (input.pinned !== undefined) next.pinned = input.pinned;
    if (input.set_placement) {
      next.folder_id = input.database_id ? null : input.folder_id ?? null;
      next.database_id = input.database_id ?? null;
    }
    if (input.tags !== undefined) {
      next.tags = input.tags;
      const optIds = this.ensureTagOptions(input.tags);
      this.propertyValues.set(`${id}:${SYS_PROP_TAGS_ID}`, {
        note_id: id,
        property_id: SYS_PROP_TAGS_ID,
        value_type: 'multi_select',
        value_json: JSON.stringify(optIds),
        updated_at: now,
        deleted_at: null,
      });
    }
    this.notes.set(id, next);
    return structuredClone(next);
  }

  async appendNote(id: string, content: string): Promise<NoteDetail> {
    const existing = this.notes.get(id);
    if (!existing) throw new Error('Note not found');
    const nextPlain = existing.plain_text ? `${existing.plain_text}\n${content}` : content;
    return this.patchNote(id, { plain_text: nextPlain, excerpt: nextPlain.slice(0, 200) });
  }

  async deleteNote(id: string, permanent = false): Promise<void> {
    if (permanent) {
      this.notes.delete(id);
      return;
    }
    const existing = this.notes.get(id);
    if (existing) {
      existing.deleted_at = Date.now();
    }
  }

  async restoreNote(id: string): Promise<NoteDetail | void> {
    const existing = this.notes.get(id);
    if (existing) {
      existing.deleted_at = null;
      return structuredClone(existing);
    }
  }

  async createFolder(input: CreateFolderInput): Promise<FolderRecord> {
    const now = Date.now() + this.seq;
    const folder: FolderRecord = {
      id: this.nextId('folder'),
      parent_id: input.parent_id ?? null,
      name: input.name,
      icon: input.icon ?? '',
      sort_order: input.sort_order ?? `a${this.seq}`,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.folders.push(folder);
    return { ...folder };
  }

  async patchFolder(id: string, input: PatchFolderInput): Promise<FolderRecord> {
    const f = this.folders.find((x) => x.id === id);
    if (!f) throw new Error('Folder not found');
    if (input.name !== undefined) f.name = input.name;
    if (input.icon !== undefined) f.icon = input.icon;
    if (input.set_parent) f.parent_id = input.parent_id ?? null;
    if (input.sort_order !== undefined) f.sort_order = input.sort_order;
    f.updated_at = Date.now();
    return { ...f };
  }

  async deleteFolder(id: string): Promise<void> {
    const f = this.folders.find((x) => x.id === id);
    if (f) f.deleted_at = Date.now();
  }

  async restoreFolder(id: string): Promise<FolderRecord | void> {
    const f = this.folders.find((x) => x.id === id);
    if (f) {
      f.deleted_at = null;
      return { ...f };
    }
  }

  async enableDatabase(): Promise<DatabaseRecord> {
    let db = this.databases.find((d) => d.id === SYS_DEFAULT_DATABASE_ID);
    if (db) {
      db.deleted_at = null;
      db.updated_at = Date.now();
      return { ...db };
    }
    const now = Date.now();
    db = {
      id: SYS_DEFAULT_DATABASE_ID,
      name: SYS_DEFAULT_DATABASE_NAME,
      icon: '',
      description: '',
      sort_order: 'a0',
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.databases.push(db);
    return { ...db };
  }

  async patchDatabase(input: { name?: string; icon?: string; description?: string }): Promise<DatabaseRecord> {
    const db = this.databases.find((d) => d.id === SYS_DEFAULT_DATABASE_ID);
    if (!db) throw new Error('Database not enabled');
    if (input.name !== undefined) db.name = input.name;
    if (input.icon !== undefined) db.icon = input.icon;
    if (input.description !== undefined) db.description = input.description;
    db.updated_at = Date.now();
    return { ...db };
  }

  async deleteDatabase(): Promise<void> {
    const db = this.databases.find((d) => d.id === SYS_DEFAULT_DATABASE_ID);
    if (db) db.deleted_at = Date.now();
  }

  async createProperty(input: CreatePropertyInput): Promise<PropertyDefinitionRecord> {
    const now = Date.now();
    const def: PropertyDefinitionRecord = {
      id: this.nextId('prop'),
      database_id: input.database_id,
      name: input.name,
      type: input.type,
      config_json: input.config_json ?? JSON.stringify(input.config ?? {}),
      sort_order: input.sort_order ?? `a${this.seq}`,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.propertyDefinitions.push(def);
    return { ...def };
  }

  async patchProperty(id: string, input: PatchPropertyInput): Promise<PropertyDefinitionRecord> {
    const p = this.propertyDefinitions.find((x) => x.id === id);
    if (!p) throw new Error('Property not found');
    if (input.name !== undefined) p.name = input.name;
    if (input.config_json !== undefined) p.config_json = input.config_json;
    else if (input.config !== undefined) p.config_json = JSON.stringify(input.config);
    p.updated_at = Date.now();
    return { ...p };
  }

  async deleteProperty(id: string): Promise<void> {
    const p = this.propertyDefinitions.find((x) => x.id === id);
    if (p) p.deleted_at = Date.now();
  }

  async setNoteProperty(
    noteId: string,
    propId: string,
    valueType: PropertyType,
    valueJson: string,
  ): Promise<NotePropertyValueRecord> {
    const rec: NotePropertyValueRecord = {
      note_id: noteId,
      property_id: propId,
      value_type: valueType,
      value_json: valueJson,
      updated_at: Date.now(),
      deleted_at: null,
    };
    this.propertyValues.set(`${noteId}:${propId}`, rec);
    return { ...rec };
  }

  async deleteNoteProperty(noteId: string, propId: string): Promise<void> {
    this.propertyValues.delete(`${noteId}:${propId}`);
  }

  async createView(input: CreateViewInput): Promise<ViewRecord> {
    const now = Date.now();
    const v: ViewRecord = {
      id: this.nextId('view'),
      database_id: input.database_id,
      name: input.name,
      view_type: input.view_type,
      filter_json: JSON.stringify(input.filter ?? {}),
      sort_json: JSON.stringify(input.sort ?? []),
      visible_props_json: JSON.stringify(input.visible_props ?? []),
      sort_order: input.sort_order ?? `a${this.seq}`,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.views.push(v);
    return { ...v };
  }

  async patchView(id: string, input: PatchViewInput): Promise<ViewRecord> {
    const v = this.views.find((x) => x.id === id);
    if (!v) throw new Error('View not found');
    if (input.name !== undefined) v.name = input.name;
    if (input.view_type !== undefined) v.view_type = input.view_type;
    if (input.filter !== undefined) v.filter_json = JSON.stringify(input.filter);
    if (input.sort !== undefined) v.sort_json = JSON.stringify(input.sort);
    v.updated_at = Date.now();
    return { ...v };
  }

  async deleteView(id: string): Promise<void> {
    const v = this.views.find((x) => x.id === id);
    if (v) v.deleted_at = Date.now();
  }

  async searchNotes(q: string): Promise<SearchResult[]> {
    const lower = q.trim().toLowerCase();
    return Array.from(this.notes.values())
      .filter(
        (n) =>
          n.deleted_at === null &&
          (n.title.toLowerCase().includes(lower) || n.plain_text.toLowerCase().includes(lower)),
      )
      .map((n) => ({
        id: n.id,
        title: n.title,
        excerpt: n.excerpt,
        snippet: n.plain_text.slice(0, 120),
        folder_id: n.folder_id,
        database_id: n.database_id,
        tags: n.tags,
        updated_at: n.updated_at,
      }));
  }

  async uploadBlob(): Promise<UploadedBlobResponse> {
    const sha256 = 'a'.repeat(64);
    return {
      sha256,
      url: `/api/v1/blobs/${sha256}`,
      mime_type: 'image/png',
      size_bytes: 128,
    };
  }

  getBlobUrl(sha256: string, opts?: { thumb?: 'w400' | 'w800' }): string {
    return `${this.baseUrl}/api/v1/blobs/${sha256}${opts?.thumb ? `?thumb=${opts.thumb}` : ''}`;
  }

  exportZipUrl(includeTrash = false): string {
    return `${this.baseUrl}/api/v1/export/zip${includeTrash ? '?include_trash=true' : ''}`;
  }

  exportNoteMarkdownUrl(id: string): string {
    return `${this.baseUrl}/api/v1/notes/${id}/export/md`;
  }

  subscribeEvents(onChange: (event: ServerChangeEvent) => void): () => void {
    this.listeners.add(onChange);
    return () => this.listeners.delete(onChange);
  }
}

function pasteTextIntoEditor(container: HTMLElement, text: string): void {
  const pm = container.querySelector<HTMLElement>('.mote-prosemirror[contenteditable="true"]');
  if (!pm) throw new Error('ProseMirror element not found');
  const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent;
  Object.defineProperty(pasteEvent, 'clipboardData', {
    value: {
      getData: (type: string) => (type === 'text/plain' ? text : ''),
      types: ['text/plain'],
      files: [],
      items: [],
    },
  });
  pm.dispatchEvent(pasteEvent);
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.localStorage.clear();
});

describe('Mote Quiet.md Desktop App', () => {
  it('removes independent Inbox page and renders Home with FolderStackCards, 5:6 PaperCards, and stealth filter', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '设计灵感' });
    await api.createNote({
      title: '文件夹内文档',
      content: '在文件夹内的正文预览',
      folder_id: folder.id,
    });
    const rootNote = await api.createNote({
      title: '静谧美学白纸',
      content: '这是首页的 5:6 缩略白纸卡片内容',
      tags: ['静谧'],
    });

    render(<App api={api} />);

    // Home view renders cleanly; NO independent Inbox ("随手记") entry, NO SyncIndicator, NO Database
    await screen.findByTestId('documents-home-view');
    expect(screen.queryByTestId('nav-inbox')).toBeNull();
    expect(screen.queryByText('随手记')).toBeNull();
    expect(screen.queryByTestId('sync-indicator-btn')).toBeNull();
    expect(screen.queryByTestId('sidebar-database-section')).toBeNull();

    // Renders "一叠纸" folder stack card AND 5:6 paper document card
    const folderCard = await screen.findByTestId(`folder-stack-card-${folder.id}`);
    const paperCard = await screen.findByTestId(`note-paper-card-${rootNote.id}`);
    expect(folderCard.textContent).toContain('设计灵感');
    expect(paperCard.querySelector('.aspect-\\[5\\/6\\]')).not.toBeNull();
    expect(paperCard.textContent).toContain('静谧美学白纸');

    // Stealth filter bar is completely hidden when 0 conditions
    expect(screen.queryByTestId('active-filter-bar')).toBeNull();

    // Toggle [⊞ 卡片 | ≡ 列表] seamlessly
    fireEvent.click(screen.getByTestId('view-mode-list'));
    await screen.findByTestId('documents-list-view');
    expect(screen.getByTestId('note-list').textContent).toContain('静谧美学白纸');
  });

  it('shows unified folder + document tree in sidebar where clicking a note opens white paper in 1 click', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '产品规划' });
    const nestedNote = await api.createNote({
      title: 'Q4 路线图',
      content: '路线图正文内容',
      folder_id: folder.id,
    });

    render(<App api={api} />);

    // Expand folder in sidebar tree -> nested note appears directly inside tree
    const toggleBtn = await screen.findByTestId(`folder-toggle-${folder.id}`);
    fireEvent.click(toggleBtn);

    const sidebarNoteBtn = await screen.findByTestId(`sidebar-note-${nestedNote.id}`);
    expect(sidebarNoteBtn.textContent).toContain('Q4 路线图');

    // 1-click opens white paper NoteCanvas directly (no 3-hop indirection)
    fireEvent.click(sidebarNoteBtn);
    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('Q4 路线图');
    await waitFor(() => {
      expect(screen.getByTestId('note-canvas').textContent).toContain('路线图正文内容');
    });
  });

  it('supports zero-pressure blank writing (+ / Cmd+N) with auto-derived display title and debounced save', async () => {
    const api = new MockMoteApi();
    const { container } = render(<App api={api} />);

    await screen.findByTestId('documents-home-view');

    // Click '+' in sidebar -> immediately opens blank white paper without modal
    fireEvent.click(screen.getByTestId('sidebar-new-note-btn'));
    const canvas = await screen.findByTestId('note-canvas');

    await waitFor(() => {
      expect(canvas.querySelector('.mote-prosemirror[contenteditable="true"]')).not.toBeNull();
    });

    // Type body directly WITHOUT setting an explicit title
    act(() => {
      pasteTextIntoEditor(container, '灵感首行自动成为展示标题');
    });

    // After debounced PATCH, sidebar automatically derives display title from first line
    await waitFor(
      () => {
        const sidebar = screen.getByTestId('sidebar');
        expect(sidebar.textContent).toContain('灵感首行自动成为展示标题');
      },
      { timeout: 2500 },
    );
  });

  it('supports /?quicknote=1 minimal floating window mode without sidebar', async () => {
    const api = new MockMoteApi();
    render(<App api={api} initialSearch="?quicknote=1&desktop=1" />);

    await screen.findByTestId('quicknote-window');
    // Sidebar is completely absent
    expect(screen.queryByTestId('sidebar')).toBeNull();

    // Minimal topbar with only 新建 / 完成
    const topbar = await screen.findByTestId('quicknote-topbar');
    expect(within(topbar).getByTestId('quicknote-new-btn')).toBeTruthy();
    expect(within(topbar).getByTestId('quicknote-done-btn')).toBeTruthy();

    // Blank note was auto-created immediately and never shows MobileQuickBar on narrow desktop
    await waitFor(() => {
      expect(api.notes.size).toBe(1);
    });
    expect(screen.queryByRole('toolbar', { name: '移动端快捷编辑栏' })).toBeNull();

    // Clicking 新建 creates another fresh quick note
    fireEvent.click(screen.getByTestId('quicknote-new-btn'));
    await waitFor(() => {
      expect(api.notes.size).toBe(2);
    });
  });

  it('derives first line as title and shows subsequent lines (not 空白纸页) on untitled multi-line paper cards', async () => {
    const api = new MockMoteApi();
    const untitled = await api.createNote({
      title: '',
      content: '这是一行无标题的随手记录\n第二行补充说明，无需填写标题也能优雅展示',
    });

    render(<App api={api} />);

    const card = await screen.findByTestId(`note-paper-card-${untitled.id}`);
    expect(card.textContent).toContain('这是一行无标题的随手记录');
    expect(card.textContent).toContain('第二行补充说明');
    expect(card.textContent).not.toContain('空白纸页');

    const sidebarNote = await screen.findByTestId(`sidebar-note-${untitled.id}`);
    expect(sidebarNote.textContent).toBe('这是一行无标题的随手记录');
  });

  it('enters true Focus Mode via Cmd+. (hiding sidebar and topbar) and exits via Esc', async () => {
    const api = new MockMoteApi();
    const note = await api.createNote({ title: '沉浸写作', content: '心无旁骛' });

    render(<App api={api} />);

    fireEvent.click(await screen.findByTestId(`note-paper-card-${note.id}`));
    await screen.findByTestId('note-canvas-topbar');
    expect(screen.getByTestId('sidebar')).toBeTruthy();

    // Press Cmd+. -> enters Focus Mode
    fireEvent.keyDown(window, { key: '.', metaKey: true });

    await waitFor(() => {
      expect(screen.queryByTestId('sidebar')).toBeNull();
      expect(screen.queryByTestId('note-canvas-topbar')).toBeNull();
      expect(screen.getByTestId('note-canvas').getAttribute('data-focus-mode')).toBe('true');
      expect(screen.getByTestId('exit-focus-pill')).toBeTruthy();
    });

    // Press Esc -> exits Focus Mode and restores Sidebar + Topbar
    fireEvent.keyDown(window, { key: 'Escape' });

    await waitFor(() => {
      expect(screen.getByTestId('sidebar')).toBeTruthy();
      expect(screen.getByTestId('note-canvas-topbar')).toBeTruthy();
      expect(screen.getByTestId('note-canvas').getAttribute('data-focus-mode')).toBe('false');
    });
  });

  it('keeps Settings slim (zero sync tab) and toggles invisible single Database on demand', async () => {
    const api = new MockMoteApi();
    render(<App api={api} />);

    await screen.findByTestId('documents-home-view');
    expect(screen.queryByTestId('sidebar-database-section')).toBeNull();

    // Open Settings -> ZERO Sync tab, 3 clean tabs (外观与排版 / 数据表 / 本地数据与导出)
    fireEvent.click(screen.getByTestId('nav-settings'));
    const modal = await screen.findByTestId('settings-modal');
    expect(within(modal).queryByText('多端同步')).toBeNull();
    expect(within(modal).getByText('外观与排版')).toBeTruthy();
    expect(within(modal).getByText('数据表')).toBeTruthy();
    expect(within(modal).getByText('本地数据与导出')).toBeTruthy();

    // Switch typography to Craft and verify documentElement dataset updates
    fireEvent.click(within(modal).getByTestId('typography-craft'));
    expect(document.documentElement.dataset.typography).toBe('craft');

    // Switch to 数据表 tab and enable the single optional Database
    fireEvent.click(within(modal).getByText('数据表'));
    fireEvent.click(await within(modal).findByTestId('settings-enable-db-btn'));

    // Single Database appears in sidebar
    await screen.findByTestId('sidebar-database-section');
    expect(api.databases).toHaveLength(1);
    expect(api.databases[0]?.id).toBe(SYS_DEFAULT_DATABASE_ID);

    // Hide database again -> disappears from sidebar
    fireEvent.click(await within(modal).findByTestId('settings-hide-db-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('sidebar-database-section')).toBeNull();
    });
  });

  it('refreshes live on SSE /api/v1/events from CLI/MCP and searches via Cmd+K', async () => {
    const api = new MockMoteApi();
    render(<App api={api} />);

    await screen.findByTestId('documents-home-view');

    // External CLI / MCP creates a note and server broadcasts SSE event
    const cliNote = await api.createNote({
      title: '来自 CLI 的架构备忘',
      content: '本地服务端与原生桌面端解耦',
    });
    act(() => {
      api.emitEvent({ entity: 'note', id: cliNote.id, action: 'upsert' });
    });

    // Main window refreshes automatically within milliseconds
    await screen.findByTestId(`note-paper-card-${cliNote.id}`);

    // Cmd+K search finds the note and opens it in NoteCanvas
    fireEvent.keyDown(window, { key: 'k', metaKey: true });
    const searchInput = await screen.findByTestId('search-modal-input');
    fireEvent.change(searchInput, { target: { value: '架构备忘' } });

    const hit = await screen.findByTestId(`search-hit-${cliNote.id}`);
    fireEvent.click(hit);

    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('来自 CLI 的架构备忘');
  });

  it('safely deletes a folder without deleting notes and restores it explicitly from Trash', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '阅读书架' });
    const note = await api.createNote({
      title: '数据密集型应用系统设计',
      content: '核心章节摘要',
      folder_id: folder.id,
    });

    render(<App api={api} />);

    // Open folder menu in sidebar and confirm safe delete
    const menuBtn = await screen.findByLabelText('阅读书架 目录操作');
    fireEvent.click(menuBtn);
    fireEvent.click(await screen.findByText('删除目录'));

    const confirmDialog = await screen.findByRole('dialog', { name: '确认删除目录' });
    expect(confirmDialog.textContent).toContain('仅删除目录本身');
    fireEvent.click(screen.getByTestId('confirm-delete-folder-btn'));

    // Internal note falls back safely to Home (not deleted)
    await screen.findByTestId(`note-paper-card-${note.id}`);
    expect(api.notes.get(note.id)?.deleted_at).toBeNull();

    // Navigate to Trash and restore the folder
    fireEvent.click(screen.getByTestId('nav-trash'));
    const restoreBtn = await screen.findByText('还原目录');
    fireEvent.click(restoreBtn);

    await waitFor(() => {
      const restored = api.folders.find((f) => f.id === folder.id);
      expect(restored?.deleted_at).toBeNull();
    });
  });

  it('filters Home notes across folders when stealth filter bar is opened', async () => {
    const api = new MockMoteApi();
    await api.createNote({ title: '高优先级项目', content: '推进中', tags: ['核心'], pinned: true });
    await api.createNote({ title: '日常随想', content: '轻松记录' });

    render(<App api={api} />);

    await screen.findByTestId('documents-home-view');
    expect(screen.queryByTestId('active-filter-bar')).toBeNull();

    // Open stealth filter and add default condition (#标签 = 核心)
    fireEvent.click(screen.getByTestId('filter-toggle-btn'));
    await screen.findByTestId('active-filter-bar');
    fireEvent.click(screen.getByTestId('add-filter-condition-btn'));

    await waitFor(() => {
      const grid = screen.getByTestId('documents-card-grid');
      expect(grid.textContent).toContain('高优先级项目');
      expect(grid.textContent).not.toContain('日常随想');
    });
  });
});

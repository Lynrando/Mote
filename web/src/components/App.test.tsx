import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import * as Y from 'yjs';
import { App } from '../App';
import { bytesToBase64, SYS_DEFAULT_DATABASE_ID, SYS_PROP_TAGS_ID } from '../core';
import { createMoteDB, MoteRepository, type MoteDB } from '../db';

beforeAll(() => {
  // jsdom lacks Range/Text geometry APIs required by ProseMirror scrollIntoView on focus
  const zeroRect: DOMRect = {
    x: 0,
    y: 0,
    top: 0,
    left: 0,
    bottom: 0,
    right: 0,
    width: 0,
    height: 0,
    toJSON: () => ({}),
  };
  const emptyRectList = {
    length: 0,
    item: () => null,
    [Symbol.iterator]: function* () {},
  } as unknown as DOMRectList;

  if (typeof Range !== 'undefined') {
    if (!Range.prototype.getClientRects) {
      Range.prototype.getClientRects = () => emptyRectList;
    }
    if (!Range.prototype.getBoundingClientRect) {
      Range.prototype.getBoundingClientRect = () => zeroRect;
    }
  }
  if (typeof Element !== 'undefined' && !Element.prototype.getClientRects) {
    Element.prototype.getClientRects = () => emptyRectList;
  }
  if (typeof Text !== 'undefined' && !(Text.prototype as unknown as { getClientRects?: () => DOMRectList }).getClientRects) {
    (Text.prototype as unknown as { getClientRects: () => DOMRectList }).getClientRects = () =>
      emptyRectList;
  }
});

const createdDbs: MoteDB[] = [];

function freshDb(): MoteDB {
  const db = createMoteDB(`mote_ui_test_${Date.now()}_${Math.random().toString(36).slice(2)}`);
  createdDbs.push(db);
  return db;
}

function encodeYjsParagraphUpdate(text: string): string {
  const doc = new Y.Doc();
  try {
    const frag = doc.getXmlFragment('content');
    const p = new Y.XmlElement('paragraph');
    const t = new Y.XmlText();
    t.insert(0, text);
    p.insert(0, [t]);
    frag.insert(0, [p]);
    return bytesToBase64(Y.encodeStateAsUpdate(doc));
  } finally {
    doc.destroy();
  }
}

/**
 * Inserts plain text into a mounted Tiptap/ProseMirror contenteditable element in jsdom
 * via a standard paste event (processed synchronously by ProseMirror).
 */
function insertTextIntoTiptap(container: HTMLElement, text: string): void {
  const pm = container.querySelector<HTMLElement>('.mote-prosemirror[contenteditable="true"]');
  if (!pm) {
    throw new Error('ProseMirror contenteditable element not found');
  }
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

async function waitNextFrame(): Promise<void> {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 30));
  });
}

afterEach(async () => {
  cleanup();
  vi.restoreAllMocks();
  window.localStorage.clear();
  while (createdDbs.length > 0) {
    const db = createdDbs.pop()!;
    db.close();
    await db.delete();
  }
});

describe('Mote App UI (M4)', () => {
  it('defaults to Inbox stream with 0-Database exposure in sidebar', async () => {
    const db = freshDb();
    render(<App db={db} />);

    // Default view is Inbox with Tiptap ProseMirror quick-capture composer ready
    const composer = await screen.findByTestId('inbox-quick-capture');
    expect(composer).toBeTruthy();
    const pm = composer.querySelector('.mote-prosemirror[contenteditable="true"]');
    expect(pm).not.toBeNull();
    expect(composer.querySelector('[data-placeholder="想到就记…（⌘Enter 立即保存）"]')).not.toBeNull();

    // Strict 0-Database default exposure: database section MUST NOT be rendered
    expect(screen.queryByTestId('sidebar-database-section')).toBeNull();
    expect(screen.queryByTestId('nav-database-root')).toBeNull();
  });

  it('captures a quick Inbox note with inline #tag and persists to Dexie', async () => {
    const db = freshDb();
    render(<App db={db} />);

    const composer = await screen.findByTestId('inbox-quick-capture');
    await waitFor(() => {
      expect(composer.querySelector('.mote-prosemirror[contenteditable="true"]')).not.toBeNull();
    });

    act(() => {
      insertTextIntoTiptap(composer, '今天下午复盘本地优先架构 #灵感');
    });

    const saveBtn = screen.getByTestId('inbox-save-btn');
    await waitFor(() => {
      expect((saveBtn as HTMLButtonElement).disabled).toBe(false);
    });
    fireEvent.click(saveBtn);

    // Card appears in Inbox stream and inline #tag is persisted in Dexie
    const repo = new MoteRepository(db);
    await waitFor(async () => {
      const stream = screen.getByTestId('inbox-stream');
      expect(stream.textContent).toContain('今天下午复盘本地优先架构');
      const notes = await db.notes.toArray();
      expect(notes).toHaveLength(1);
      const tags = await repo.getNoteTags(notes[0]!.id);
      expect(tags.map((t) => t.label)).toContain('灵感');
    });

    const notes = await db.notes.toArray();
    expect(notes[0]!.folder_id).toBeNull();
    expect(notes[0]!.database_id).toBeNull();
    expect(notes[0]!.plain_text).toContain('今天下午复盘本地优先架构');
  });

  it('creates multi-level folders, moves an Inbox note into subfolder, and toggles include_subfolders', async () => {
    const db = freshDb();
    const repo = new MoteRepository(db);
    await repo.init();
    const note = await repo.createNote({
      title: '设计评审纪要',
      plain_text: '讨论多级目录交互',
      excerpt: '讨论多级目录交互',
    });

    render(<App db={db} />);

    // Verify note starts in Inbox and allow initial mount rAF to settle
    await screen.findByTestId(`inbox-card-${note.id}`);
    await waitNextFrame();

    // Create root folder "工作"
    fireEvent.click(screen.getByTestId('new-root-folder-btn'));
    const rootInput = await screen.findByLabelText('新目录名称');
    fireEvent.change(rootInput, { target: { value: '工作' } });
    fireEvent.keyDown(rootInput, { key: 'Enter' });

    await waitFor(async () => {
      const folders = await db.folders.toArray();
      expect(folders.some((f) => f.name === '工作' && f.parent_id === null)).toBe(true);
    });

    // Create child folder "产品" under "工作"
    const addSubBtn = await screen.findByLabelText('在 工作 下新建子目录');
    fireEvent.click(addSubBtn);
    const subInput = await screen.findByLabelText('新目录名称');
    fireEvent.change(subInput, { target: { value: '产品' } });
    fireEvent.keyDown(subInput, { key: 'Enter' });

    await waitFor(async () => {
      const folders = await db.folders.toArray();
      const parent = folders.find((f) => f.name === '工作');
      const child = folders.find((f) => f.name === '产品');
      expect(parent).toBeTruthy();
      expect(child?.parent_id).toBe(parent?.id);
    });

    // Navigate back to Inbox and move the note into subfolder "产品" via PlacementPicker
    fireEvent.click(screen.getByTestId('nav-inbox'));
    const moveBtn = await screen.findByTestId(`move-note-btn-${note.id}`);
    fireEvent.click(moveBtn);

    const dialog = await screen.findByRole('dialog', { name: '移动笔记位置' });
    fireEvent.click(within(dialog).getByText('产品'));

    await waitFor(async () => {
      const updated = await db.notes.get(note.id);
      const childFolder = (await db.folders.toArray()).find((f) => f.name === '产品');
      expect(updated?.folder_id).toBe(childFolder?.id);
      expect(updated?.database_id).toBeNull();
    });

    // Navigate to parent folder "工作": direct view has 0 notes, "含子目录" shows the moved note
    const sidebar = screen.getByLabelText('主导航侧栏');
    fireEvent.click(within(sidebar).getByText('工作'));

    await waitFor(() => {
      expect(screen.getByText('这里还没有笔记')).toBeTruthy();
    });

    fireEvent.click(screen.getByText('含子目录'));
    await waitFor(() => {
      expect(screen.getByText('设计评审纪要')).toBeTruthy();
    });
  });

  it('enables the single optional Database on demand and strictly disallows creating a 2nd database', async () => {
    const db = freshDb();
    render(<App db={db} />);

    // Initially hidden
    await screen.findByTestId('inbox-quick-capture');
    expect(screen.queryByTestId('sidebar-database-section')).toBeNull();

    // Open sidebar '+' menu and enable default Database
    fireEvent.click(screen.getByTestId('sidebar-plus-btn'));
    const enableBtn = await screen.findByTestId('enable-database-menu-btn');
    fireEvent.click(enableBtn);

    // Sidebar now renders single Database section
    await screen.findByTestId('sidebar-database-section');

    // Persisted in Dexie under deterministic SYS_DEFAULT_DATABASE_ID
    const dbs = await db.databases.toArray();
    expect(dbs).toHaveLength(1);
    expect(dbs[0]!.id).toBe(SYS_DEFAULT_DATABASE_ID);

    // Opening '+' menu again must NOT offer enabling/creating another database
    fireEvent.click(screen.getByTestId('sidebar-plus-btn'));
    expect(screen.queryByTestId('enable-database-menu-btn')).toBeNull();
    expect(screen.queryByText(/新建.*数据表/)).toBeNull();

    // Verify we can add a property and create a database note
    const newDbNoteBtn = await screen.findByTestId('db-new-note-btn');
    fireEvent.click(newDbNoteBtn);

    await waitFor(async () => {
      const notes = await db.notes.toArray();
      expect(notes).toHaveLength(1);
      expect(notes[0]!.database_id).toBe(SYS_DEFAULT_DATABASE_ID);
      expect(notes[0]!.folder_id).toBeNull();
    });
  });

  it('hides filter bar when empty and filters notes by global tag and pinned property', async () => {
    const db = freshDb();
    const repo = new MoteRepository(db);
    await repo.init();

    const n1 = await repo.createNote({ title: '周报总结', pinned: true });
    await repo.addNoteTag(n1.id, '重要');
    await repo.createNote({ title: '随手备忘', pinned: false });

    render(<App db={db} />);

    // Switch to All Notes
    fireEvent.click(await screen.findByTestId('nav-all'));

    await waitFor(() => {
      const list = screen.getByTestId('note-list');
      expect(list.textContent).toContain('周报总结');
      expect(list.textContent).toContain('随手备忘');
    });

    // Filter bar is completely hidden when 0 conditions
    expect(screen.queryByTestId('active-filter-bar')).toBeNull();

    // Open filter bar and add condition (defaults to #标签 with first tag "重要")
    fireEvent.click(screen.getByTestId('filter-toggle-btn'));
    await screen.findByTestId('active-filter-bar');
    fireEvent.click(screen.getByTestId('add-filter-condition-btn'));

    // Only the tagged note "周报总结" matches
    await waitFor(() => {
      const list = screen.getByTestId('note-list');
      expect(list.textContent).toContain('周报总结');
      expect(list.textContent).not.toContain('随手备忘');
    });

    // Verify Dexie tag property definition exists under SYS_PROP_TAGS_ID
    const tagsProp = await db.property_definitions.get(SYS_PROP_TAGS_ID);
    expect(tagsProp?.database_id).toBeNull();
  });

  it('opens Cmd+K search modal, finds Chinese-segmented notes, and navigates on click', async () => {
    const db = freshDb();
    const repo = new MoteRepository(db);
    await repo.init();

    const target = await repo.createNote({
      title: '分布式架构设计笔记',
      plain_text: '探讨混合逻辑时钟与 CRDT 离线同步机制',
      excerpt: '探讨混合逻辑时钟与 CRDT 离线同步机制',
    });
    await repo.createNote({
      title: '周末采购清单',
      plain_text: '牛奶、咖啡豆、燕麦片',
      excerpt: '牛奶、咖啡豆、燕麦片',
    });

    render(<App db={db} />);

    await screen.findByTestId('inbox-card-' + target.id);

    // Trigger Cmd+K
    fireEvent.keyDown(window, { key: 'k', metaKey: true });

    const searchInput = await screen.findByTestId('search-modal-input');
    fireEvent.change(searchInput, { target: { value: '架构设计' } });

    // Matching hit appears, non-matching note does not
    const hitBtn = await screen.findByTestId(`search-hit-${target.id}`);
    expect(hitBtn.textContent).toContain('分布式架构设计笔记');
    expect(screen.getByTestId('search-results').textContent).not.toContain('周末采购清单');

    // Click hit opens the note in NoteCanvas
    fireEvent.click(hitBtn);
    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('分布式架构设计笔记');
  });

  it('safely deletes a folder without deleting internal notes and restores it explicitly from Trash', async () => {
    const db = freshDb();
    const repo = new MoteRepository(db);
    await repo.init();

    const folder = await repo.createFolder({ name: '阅读笔记' });
    const note = await repo.createNote({
      title: '设计数据密集型应用',
      folder_id: folder.id,
      plain_text: 'DDIA 核心笔记',
      excerpt: 'DDIA 核心笔记',
    });

    render(<App db={db} />);

    // Open folder menu and trigger safe delete
    const menuBtn = await screen.findByLabelText('阅读笔记 目录操作');
    fireEvent.click(menuBtn);
    fireEvent.click(await screen.findByText('删除目录'));

    // Safe delete confirmation warns that notes are preserved
    const confirmDialog = await screen.findByRole('dialog', { name: '确认删除目录' });
    expect(confirmDialog.textContent).toContain('仅删除目录本身');
    fireEvent.click(screen.getByTestId('confirm-delete-folder-btn'));

    // Note safely falls back to Inbox (not deleted!)
    await screen.findByTestId(`inbox-card-${note.id}`);
    expect((await db.notes.get(note.id))?.deleted_at).toBeNull();

    // Open Trash and explicitly restore folder
    fireEvent.click(screen.getByTestId('nav-trash'));
    const restoreBtn = await screen.findByText('还原目录');
    fireEvent.click(restoreBtn);

    await waitFor(async () => {
      const restored = await db.folders.get(folder.id);
      expect(restored?.deleted_at).toBeNull();
      expect(restored?.revived_hlc).toBeTruthy();
    });
  });

  it('lazily pulls remote CRDT body via useNoteSession when opening a synced note while connected', async () => {
    const db = freshDb();
    const repo = new MoteRepository(db);
    await repo.init();

    // Simulate Device B: connected to server, note metadata already pulled, but local note_yjs_states is empty
    const remoteNote = await repo.createNote({
      title: '来自设备A的笔记',
      plain_text: '摘要预览',
      excerpt: '摘要预览',
    });
    await db.sync_outbox.clear();
    await repo.setSyncMeta('server_url', 'http://127.0.0.1:15230');
    await repo.setSyncMeta('server_instance_id', 'inst-remote-1');
    await repo.setSyncMeta('last_server_seq', '5');

    const remoteBodyB64 = encodeYjsParagraphUpdate('跨端同步来的完整正文内容');
    const crdtStateUrls: string[] = [];

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes('/api/v1/meta')) {
        return new Response(
          JSON.stringify({
            instance_id: 'inst-remote-1',
            protocol_version: 1,
            auth_mode: 'none',
            auth_required: false,
            latest_server_seq: 5,
            min_available_seq: 0,
            max_blob_bytes: 50 * 1024 * 1024,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/sync/pull')) {
        return new Response(
          JSON.stringify({ events: [], next_seq: 5, has_more: false }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes(`/api/v1/notes/${remoteNote.id}/crdt/state`)) {
        crdtStateUrls.push(url);
        return new Response(
          JSON.stringify({
            covers_seq: 0,
            updates: [
              {
                crdt_seq: 1,
                op_id: 'op-remote-1',
                update_b64: remoteBodyB64,
                created_at: Date.now(),
              },
            ],
            latest_crdt_seq: 1,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/sync/stream')) {
        // Keep SSE stream gracefully inert in test
        return new Response('', { status: 200 });
      }
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
    });

    const { container } = render(<App db={db} />);

    // Open the synced note card from Inbox
    const card = await screen.findByTestId(`inbox-card-${remoteNote.id}`);
    fireEvent.click(card);

    // NoteCanvas mounts useNoteSession -> pulls /crdt/state -> renders remote body in Tiptap
    await waitFor(() => {
      expect(crdtStateUrls.length).toBeGreaterThanOrEqual(1);
      expect(container.textContent).toContain('跨端同步来的完整正文内容');
    });

    // Also verify topbar SyncIndicator opens downward (placement="bottom") inside NoteCanvas
    const topbar = screen.getByTestId('note-canvas-topbar');
    fireEvent.click(within(topbar).getByTestId('sync-indicator-btn'));
    const popover = await screen.findByTestId('sync-indicator-popover');
    expect(popover.getAttribute('data-placement')).toBe('bottom');
    expect(popover.className).toContain('top-full');
    fireEvent.click(within(topbar).getByTestId('sync-indicator-btn'));

    // Also verify sidebar footer SyncIndicator aligns left so popover stays inside viewport
    const sidebar = screen.getByLabelText('主导航侧栏');
    fireEvent.click(within(sidebar).getByTestId('sync-indicator-btn'));
    const sidebarPopover = await screen.findByTestId('sync-indicator-popover');
    expect(sidebarPopover.getAttribute('data-align')).toBe('left');
    expect(sidebarPopover.className).toContain('left-0');

    fetchSpy.mockRestore();
  });

  it('keeps SettingsModal on Sync tab when serverUrl updates after connecting', async () => {
    const db = freshDb();
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes('/api/v1/meta')) {
        return new Response(
          JSON.stringify({
            instance_id: 'inst-settings-1',
            protocol_version: 1,
            auth_mode: 'none',
            auth_required: false,
            latest_server_seq: 0,
            min_available_seq: 0,
            max_blob_bytes: 50 * 1024 * 1024,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/devices/register')) {
        return new Response(JSON.stringify({ ok: true, server_time_ms: Date.now() }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.includes('/api/v1/sync/bootstrap')) {
        return new Response(
          JSON.stringify({
            bootstrap_seq: 0,
            stage: 'databases',
            items: [],
            next_after_id: '',
            next_stage: '',
            has_more: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/sync/pull')) {
        return new Response(
          JSON.stringify({ events: [], next_seq: 0, has_more: false }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/sync/push')) {
        return new Response(
          JSON.stringify({ accepted: [], latest_server_seq: 0 }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('', { status: 200 });
    });

    render(<App db={db} />);

    fireEvent.click(await screen.findByTestId('nav-settings'));
    const modal = await screen.findByTestId('settings-modal');

    // Switch to 多端同步 tab
    fireEvent.click(within(modal).getByText('多端同步'));
    expect(within(modal).getByText('自建同步服务器')).toBeTruthy();

    const urlInput = within(modal).getByPlaceholderText(
      'https://notes.example.com 或 http://localhost:5230',
    );
    fireEvent.change(urlInput, { target: { value: 'http://127.0.0.1:15230' } });
    fireEvent.click(within(modal).getByText('连接并同步'));

    // After connecting updates serverUrl, modal MUST stay on 多端同步 tab (not jump to 外观与功能)
    await waitFor(() => {
      expect(within(modal).getByText('已配置')).toBeTruthy();
      expect(within(modal).getByText('自建同步服务器')).toBeTruthy();
    });
    expect(within(modal).queryByText('主题外观')).toBeNull();
  });
});

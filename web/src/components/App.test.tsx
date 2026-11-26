import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { App } from '../App';
import { SYS_DEFAULT_DATABASE_ID, SYS_PROP_TAGS_ID } from '../core';
import { createMoteDB, MoteRepository, type MoteDB } from '../db';

const createdDbs: MoteDB[] = [];

function freshDb(): MoteDB {
  const db = createMoteDB(`mote_ui_test_${Date.now()}_${Math.random().toString(36).slice(2)}`);
  createdDbs.push(db);
  return db;
}

afterEach(async () => {
  cleanup();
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

    // Default view is Inbox with quick-capture composer ready
    const composer = await screen.findByTestId('inbox-quick-capture');
    expect(composer).toBeTruthy();
    expect(screen.getByPlaceholderText('想到就记…（⌘Enter 立即保存）')).toBeTruthy();

    // Strict 0-Database default exposure: database section MUST NOT be rendered
    expect(screen.queryByTestId('sidebar-database-section')).toBeNull();
    expect(screen.queryByTestId('nav-database-root')).toBeNull();
  });

  it('captures a quick Inbox note with inline #tag and persists to Dexie', async () => {
    const db = freshDb();
    render(<App db={db} />);

    const textarea = await screen.findByPlaceholderText('想到就记…（⌘Enter 立即保存）');
    fireEvent.change(textarea, {
      target: { value: '今天下午复盘本地优先架构 #灵感' },
    });

    const saveBtn = screen.getByTestId('inbox-save-btn');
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

    // Verify note starts in Inbox
    await screen.findByTestId(`inbox-card-${note.id}`);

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
});

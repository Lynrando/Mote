import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import {
  applyMarkdownEnterContinuation,
  deriveCollectionRecordTitle,
  describeInboxLifecycle,
  groupInboxItemsByTimeline,
  sortInboxItemsForHydration,
} from './inboxUtils';
import { InboxMarkdown } from './InboxMarkdown';
import { extractInlineHashtagsFromDoc, isRichDocEmpty, markdownToFallbackDoc } from './InboxRichEditor';
import { InboxTriageModal } from './InboxTriageModal';
import InboxView from '../InboxView';
import { buildUnifiedShortcutGroups } from '../../utils/shortcuts';
import { SYS_COLLECTION_MEMORY_ID, SYS_FOLDER_INBOX_ID, type InboxItem, type InboxPolicy } from '../../types/mote';

const mockNavigate = vi.fn();
const mockRefreshWorkspace = vi.fn().mockResolvedValue(undefined);
const mockPushToast = vi.fn();
const mockApi = {
  getBaseUrl: () => 'http://localhost:15230',
  blobUrl: (sha: string) => `/api/v1/blobs/${sha}`,
  listInbox: vi.fn(),
  captureInbox: vi.fn(),
  triageInboxItem: vi.fn(),
  snoozeInboxItem: vi.fn(),
  sweepInbox: vi.fn(),
  updateInboxPolicy: vi.fn(),
  updateNote: vi.fn(),
  deleteNote: vi.fn(),
  restoreNote: vi.fn(),
  uploadBlob: vi.fn(),
};

const defaultPolicy: InboxPolicy = {
  enabled: true, stale_after_days: 7, stale_target_state: 'stale', auto_delete_after_days: 30,
  delete_mode: 'trash', exempt_favorites: true, reset_timer_on_edit: true, quick_note_default: true,
};

const mockWorkspaceData = {
  notes: [{ id: 'n-existing', title: 'Architecture Spec', folder_id: null, database_id: null, excerpt: '', cover_blob_hash: '', pinned: false, tags: [], created_at: 1, updated_at: 1 }],
  folders: [
    { id: SYS_FOLDER_INBOX_ID, parent_id: null, name: 'Inbox', icon: '', sort_order: '0', created_at: 1, updated_at: 1 },
    { id: 'f-proj', parent_id: null, name: 'Projects', icon: '', sort_order: '1', created_at: 1, updated_at: 1 },
  ],
  databases: [
    { id: SYS_COLLECTION_MEMORY_ID, folder_id: null, name: 'Agent Memory', icon: '', description: '', sort_order: '0', created_at: 1, updated_at: 1 },
    { id: 'db-reading', folder_id: null, name: 'Reading List', icon: '', description: '', sort_order: '1', created_at: 1, updated_at: 1 },
  ],
  whiteboards: [], properties: [], property_values: [],
  tags: [{ id: 'tag-ideas', label: 'ideas', color: '', count: 2 }],
};

const mockWorkspaceCtx = {
  api: mockApi, workspace: mockWorkspaceData, prefs: { last_code_language: 'typescript' }, desktopSettings: { quicknote_hotkey: 'Alt+Space' }, sseTick: 0,
  commandPaletteOpen: false, shortcutsOpen: false, lintModalOpen: false,
  navigate: mockNavigate, refreshWorkspace: mockRefreshWorkspace, pushToast: mockPushToast, prefetchNote: vi.fn(), getNoteCached: vi.fn(),
};

vi.mock('../../state/useWorkspace', () => ({
  useWorkspace: () => mockWorkspaceCtx,
  useOptionalWorkspace: () => mockWorkspaceCtx,
}));

const makeItem = (o: Partial<InboxItem>): InboxItem => {
  const now = Date.now();
  return {
    id: o.id ?? 'memo-1', title: o.title ?? '', folder_id: SYS_FOLDER_INBOX_ID, database_id: null,
    excerpt: o.excerpt ?? '', markdown: o.markdown ?? '', cover_blob_hash: '', pinned: o.pinned ?? false,
    tags: o.tags ?? [], inbox_state: o.inbox_state ?? 'active', created_at: o.created_at ?? now,
    updated_at: o.updated_at ?? now, age_days: o.age_days ?? 0, days_until_stale: o.days_until_stale,
    days_until_trash: o.days_until_trash, exempt: o.exempt ?? Boolean(o.pinned),
  };
};

describe('inboxUtils', () => {
  it('groups pinned items into Starred and regular items into Today / Yesterday / This Week buckets', () => {
    const now = new Date(2026, 11, 17, 15, 0, 0).getTime();
    const groups = groupInboxItemsByTimeline(sortInboxItemsForHydration([
      makeItem({ id: 'a', created_at: new Date(2026, 11, 13, 9).getTime() }),
      makeItem({ id: 'b', created_at: new Date(2026, 11, 17, 10).getTime() }),
      makeItem({ id: 'c', created_at: new Date(2026, 11, 16, 14).getTime(), pinned: true }),
      makeItem({ id: 'd', created_at: new Date(2026, 11, 16, 14).getTime() }),
    ]), now);
    expect(groups.map((g) => g.label)).toEqual(['Starred', 'Today', 'Yesterday', 'This Week']);
    expect(groups.map((g) => g.items.map((i) => i.id))).toEqual([['c'], ['b'], ['d'], ['a']]);
  });

  it('hides expiration countdown on fresh active memos and surfaces gentle/stale badges only when relevant', () => {
    expect(describeInboxLifecycle(makeItem({ days_until_stale: 7 }))).toBeNull();
    expect(describeInboxLifecycle(makeItem({ days_until_stale: 3 }))).toBeNull();
    expect(describeInboxLifecycle(makeItem({ days_until_stale: 2 }))).toEqual({ label: 'Stale in 2d', tone: 'soon' });
    expect(describeInboxLifecycle(makeItem({ inbox_state: 'stale', days_until_trash: 12 }))).toEqual({ label: 'Trash in 12d', tone: 'stale' });
    expect(describeInboxLifecycle(makeItem({ pinned: true, exempt: true, days_until_stale: 1 }))).toBeNull();
  });

  it('derives clean titles for titleless memos graduating into Collections', () => {
    expect(deriveCollectionRecordTitle({ title: 'Explicit', markdown: 'Ignored' })).toBe('Explicit');
    expect(deriveCollectionRecordTitle({ title: '', markdown: '![photo](mote-blob://abcdef0123456789)\n- [ ] **Read DDIA** chapter 7 [[Notes]]' })).toBe('Read DDIA chapter 7 Notes');
    expect(deriveCollectionRecordTitle({ title: '', markdown: '' })).toBe('Memo');
  });

  it('continues markdown checklists and bullets on Enter, and exits empty list items cleanly', () => {
    expect(applyMarkdownEnterContinuation('- [ ] Buy milk', 14, 14)).toEqual({ nextValue: '- [ ] Buy milk\n- [ ] ', nextCursor: 21 });
    expect(applyMarkdownEnterContinuation('- [ ] ', 6, 6)).toEqual({ nextValue: '', nextCursor: 0 });
    expect(applyMarkdownEnterContinuation('1. First item', 13, 13)).toEqual({ nextValue: '1. First item\n2. ', nextCursor: 17 });
  });
});

describe('InboxMarkdown', () => {
  afterEach(cleanup);

  it('renders headings, code blocks, interactive checklists, wiki links, tags, multi-image grid, and collapsible folding', () => {
    const onToggleTodo = vi.fn();
    const onTagClick = vi.fn();
    const onWikiLinkClick = vi.fn();
    const onImageClick = vi.fn();
    const longMd = [
      '## Sprint Notes', 'Check **bold** and `inline` with [[Architecture Spec]] #ops',
      '- [ ] Check off directly in Inbox', '```ts', 'const ok = true;', '```',
      '![one](mote-blob://1111111111111111)', '![two](mote-blob://2222222222222222)',
      'Line 9 filler', 'Line 10 filler', 'Line 11 filler',
    ].join('\n');

    render(<InboxMarkdown markdown={longMd} blobUrl={(s) => `/blobs/${s}`} onToggleTodo={onToggleTodo} onTagClick={onTagClick} onWikiLinkClick={onWikiLinkClick} onImageClick={onImageClick} />);
    expect(screen.getByText('Sprint Notes')).toBeTruthy();
    expect(screen.getByText('bold')).toBeTruthy();
    expect(screen.getByText('inline')).toBeTruthy();

    fireEvent.click(screen.getByRole('checkbox', { name: 'Check off directly in Inbox' }));
    expect(onToggleTodo).toHaveBeenCalledWith(2, true);

    fireEvent.click(screen.getByRole('button', { name: 'Architecture Spec' }));
    expect(onWikiLinkClick).toHaveBeenCalledWith('Architecture Spec');
    fireEvent.click(screen.getByRole('button', { name: '#ops' }));
    expect(onTagClick).toHaveBeenCalledWith('ops');

    expect(screen.getByTestId('inbox-image-grid')).toBeTruthy();
    fireEvent.click(screen.getAllByRole('img')[1].closest('button')!);
    expect(onImageClick).toHaveBeenCalledWith([{ src: '/blobs/1111111111111111', alt: 'one' }, { src: '/blobs/2222222222222222', alt: 'two' }], 1);

    const body = screen.getByTestId('inbox-markdown-body');
    expect(body.getAttribute('data-collapsed')).toBe('true');
    const toggle = screen.getByTestId('inbox-expand-toggle');
    fireEvent.click(toggle);
    expect(body.getAttribute('data-collapsed')).toBeNull();
    expect(toggle.textContent).toContain('Show less');
  });

  it('renders GFM Markdown tables with unified header and body cells', () => {
    const md = [
      '| 环境 | 状态 |',
      '| --- | --- |',
      '| **UAT** | 已上线，可联调 |',
      '| **Production** | 待随主干发版后启用 |',
    ].join('\n');
    const { container } = render(
      <InboxMarkdown markdown={md} blobUrl={(s) => `/blobs/${s}`} onToggleTodo={vi.fn()} collapsible={false} />,
    );
    const ths = Array.from(container.querySelectorAll('th')).map((el) => el.textContent?.trim());
    const tds = Array.from(container.querySelectorAll('td')).map((el) => el.textContent?.trim());
    expect(ths).toEqual(['环境', '状态']);
    expect(tds).toEqual(['UAT', '已上线，可联调', 'Production', '待随主干发版后启用']);
  });

  it('renders document-consistent rich blocks: assets/<sha> images, attachments, callouts, toggles, underline, and cleans mark comments', () => {
    const sha = 'a1b2c3d4e5f60718293a4b5c6d7e8f90';
    const richMd = [
      `![diagram](assets/${sha})`,
      `[design-spec.pdf](assets/${sha})`,
      '> [!NOTE] <!-- hue:blue -->',
      '> Important <u>underlined</u> note <!-- mote:mark {"type":"textStyle"} -->highlighted<!-- /mote:mark -->',
      '<details><summary>More details <!-- toggle:abc --></summary>',
      'Hidden inner line',
      '</details>',
    ].join('\n');
    const { container } = render(
      <InboxMarkdown markdown={richMd} blobUrl={(s) => `/api/v1/blobs/${s}`} onToggleTodo={vi.fn()} collapsible={false} />,
    );
    const img = container.querySelector('img');
    expect(img?.getAttribute('src')).toBe(`/api/v1/blobs/${sha}`);
    const attach = screen.getByTestId('inbox-attachment');
    expect(attach.textContent).toContain('design-spec.pdf');
    expect(attach.getAttribute('href')).toBe(`/api/v1/blobs/${sha}`);
    const callout = screen.getByTestId('inbox-callout');
    expect(callout.textContent).toContain('Important');
    expect(callout.textContent).toContain('underlined');
    expect(callout.textContent).not.toContain('mote:mark');
    expect(callout.textContent).not.toContain('hue:blue');
    expect(container.querySelector('u')?.textContent).toBe('underlined');

    // Collapsible toggle opens on click
    expect(screen.queryByText('Hidden inner line')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'More details' }));
    expect(screen.getByText('Hidden inner line')).toBeTruthy();
  });
});

describe('InboxRichEditor helpers', () => {
  it('detects empty vs rich structured docs, extracts inline hashtags, and builds fallback docs', () => {
    expect(isRichDocEmpty({ type: 'doc', content: [{ type: 'paragraph' }] })).toBe(true);
    expect(isRichDocEmpty({ type: 'doc', content: [{ type: 'moteImage', attrs: { sha256: 'abc' } }] })).toBe(false);
    expect(
      extractInlineHashtagsFromDoc({
        type: 'doc',
        content: [
          { type: 'paragraph', content: [{ type: 'text', text: 'Plan launch #design #ops' }] },
          { type: 'codeBlock', content: [{ type: 'text', text: '#not-a-tag' }] },
        ],
      }),
    ).toEqual(['design', 'ops']);
    const fallback = markdownToFallbackDoc('# Heading\n- [x] Done');
    expect(fallback.content?.[0]?.type).toBe('heading');
    expect(fallback.content?.[1]?.type).toBe('taskList');
  });
});

describe('InboxTriageModal', () => {
  afterEach(cleanup);

  it('lists Workspace Root, Folders, Collections, and Agent Memory and commits via Enter', async () => {
    const onSelect = vi.fn().mockResolvedValue(undefined);
    render(<InboxTriageModal title="File Memo" onSelect={onSelect} onClose={vi.fn()} />);

    for (const label of ['Workspace Root', 'Projects', 'Reading List', 'Agent Memory']) {
      expect(screen.getByRole('button', { name: label })).toBeTruthy();
    }
    fireEvent.change(screen.getByTestId('inbox-triage-search'), { target: { value: 'Reading' } });
    fireEvent.keyDown(window, { key: 'Enter' });
    await waitFor(() => expect(onSelect).toHaveBeenCalledWith({ kind: 'collection', collectionId: 'db-reading', label: 'Reading List' }));
  });
});

describe('InboxView workflow & overlays', () => {
  let livePolicy: InboxPolicy;

  beforeEach(() => {
    vi.clearAllMocks();
    livePolicy = { ...defaultPolicy };
    mockApi.listInbox.mockImplementation(async () => ({
      items: [
        makeItem({ id: 'memo-fresh', title: '', markdown: '- [ ] Read Designing Data-Intensive Applications', days_until_stale: 7 }),
        makeItem({ id: 'memo-soon', title: 'Follow up with design', markdown: 'Review typography spacing', days_until_stale: 1 }),
      ],
      total: 2, active_count: 2, stale_count: 0, policy: livePolicy,
    }));
    mockApi.triageInboxItem.mockResolvedValue({});
    mockApi.snoozeInboxItem.mockResolvedValue({});
    mockApi.updateInboxPolicy.mockImplementation(async (p: InboxPolicy) => { livePolicy = p; return p; });
    mockApi.updateNote.mockResolvedValue({});
    mockApi.captureInbox.mockResolvedValue({});
    mockApi.deleteNote.mockResolvedValue({});
    mockApi.restoreNote.mockResolvedValue({});
  });

  afterEach(cleanup);

  it('hides Title input by default without ugly "Title (optional)" copy and toggles a clean Title header on demand', async () => {
    const { container } = render(<InboxView />);
    await waitFor(() => expect(screen.getAllByTestId('inbox-card')).toHaveLength(2));

    expect(container.innerHTML).not.toContain('Title (optional)');
    expect(screen.queryByTestId('inbox-title-input')).toBeNull();
    expect(screen.getByTestId('inbox-slash-trigger')).toBeTruthy();

    fireEvent.click(screen.getByTestId('inbox-title-toggle'));
    const titleInput = screen.getByTestId('inbox-title-input') as HTMLInputElement;
    expect(titleInput.placeholder).toBe('Title');

    fireEvent.change(titleInput, { target: { value: 'Quick architecture note' } });
    fireEvent.click(screen.getByTestId('inbox-capture-btn'));
    await waitFor(() =>
      expect(mockApi.captureInbox).toHaveBeenCalledWith(
        expect.objectContaining({ title: 'Quick architecture note', content: 'Quick architecture note' }),
      ),
    );
  });

  it('graduates a titleless memo into a Collection with auto-derived title and supports 1-click ToastUndo back to Inbox', async () => {
    render(<InboxView />);
    await waitFor(() => expect(screen.getAllByTestId('inbox-card')).toHaveLength(2));

    const badges = screen.getAllByTestId('inbox-lifecycle-badge');
    expect(badges).toHaveLength(1);
    expect(badges[0].textContent).toContain('Stale in 1d');

    fireEvent.click(screen.getAllByRole('button', { name: 'Move' })[0]);
    fireEvent.click(screen.getByRole('button', { name: 'Reading List' }));
    await waitFor(() => expect(mockApi.triageInboxItem).toHaveBeenCalledWith('memo-fresh', {
      action: 'move', collection: 'db-reading', title: 'Read Designing Data-Intensive Applications',
    }));

    const undoToast = mockPushToast.mock.calls.find((c) => c[0]?.kind === 'undo')?.[0];
    expect(undoToast?.message).toBe('Added to Reading List');
    await act(async () => { await undoToast.onUndo(); });
    expect(mockApi.updateNote).toHaveBeenCalledWith('memo-fresh', { folder_id: SYS_FOLDER_INBOX_ID, title: '' });
  });

  it('supports keyboard triage, inline edit, policy popover, and card overflow menu without regressions', async () => {
    render(<InboxView />);
    await waitFor(() => expect(screen.getAllByTestId('inbox-card')).toHaveLength(2));

    fireEvent.keyDown(window, { key: 'j' });
    expect(screen.getAllByTestId('inbox-card')[0].getAttribute('data-focused')).toBe('true');
    fireEvent.keyDown(window, { key: 'x' });
    expect(screen.getByTestId('inbox-batch-bar').textContent).toContain('1');
    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByTestId('inbox-batch-bar')).toBeNull());

    fireEvent.keyDown(window, { key: 'a' });
    await waitFor(() => expect(mockApi.triageInboxItem).toHaveBeenCalledWith('memo-fresh', { action: 'archive' }));

    // Inline edit
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit memo' })[1]);
    fireEvent.change(screen.getByTestId('inbox-inline-title'), { target: { value: 'Updated Title' } });
    fireEvent.click(screen.getByTestId('inbox-inline-save'));
    await waitFor(() => expect(mockApi.updateNote).toHaveBeenCalledWith('memo-soon', { title: 'Updated Title', markdown: 'Review typography spacing' }));

    // Policy popover
    fireEvent.click(screen.getByTestId('inbox-policy-trigger'));
    const pop = screen.getByTestId('inbox-policy-popover');
    fireEvent.click(pop.querySelectorAll('button')[2]); // 14d preset
    await waitFor(() => expect(mockApi.updateInboxPolicy).toHaveBeenCalledWith(expect.objectContaining({ stale_after_days: 14 })));

    // Card overflow menu -> Snooze
    fireEvent.click(screen.getAllByRole('button', { name: 'More actions' })[0]);
    fireEvent.click(screen.getByTestId('inbox-card-menu').querySelectorAll('button')[2]);
    await waitFor(() => expect(mockApi.snoozeInboxItem).toHaveBeenCalledWith('memo-fresh', 14));

    const inboxGroup = buildUnifiedShortcutGroups().find((g) => g.title === 'Inbox');
    expect(inboxGroup?.rows.some((r) => r.label.includes('Folder or Collection'))).toBe(true);
  });
});

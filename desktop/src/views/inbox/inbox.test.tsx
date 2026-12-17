import React from 'react';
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
import { InboxTriageModal } from './InboxTriageModal';
import InboxView from '../InboxView';
import { buildUnifiedShortcutGroups } from '../../utils/shortcuts';
import { SYS_COLLECTION_MEMORY_ID, SYS_FOLDER_INBOX_ID, type InboxItem, type InboxPolicy } from '../../types/mote';

const mockNavigate = vi.fn();
const mockRefreshWorkspace = vi.fn().mockResolvedValue(undefined);
const mockPushToast = vi.fn();
const mockPrefetchNote = vi.fn();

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
  enabled: true,
  stale_after_days: 7,
  stale_target_state: 'stale',
  auto_delete_after_days: 30,
  delete_mode: 'trash',
  exempt_favorites: true,
  reset_timer_on_edit: true,
  quick_note_default: true,
};

let mockWorkspaceData = {
  notes: [
    {
      id: 'n-existing',
      title: 'Architecture Spec',
      folder_id: null,
      database_id: null,
      excerpt: '',
      cover_blob_hash: '',
      pinned: false,
      tags: [],
      created_at: 1,
      updated_at: 1,
    },
  ],
  folders: [
    { id: SYS_FOLDER_INBOX_ID, parent_id: null, name: 'Inbox', icon: '', sort_order: '0', created_at: 1, updated_at: 1 },
    { id: 'f-proj', parent_id: null, name: 'Projects', icon: '', sort_order: '1', created_at: 1, updated_at: 1 },
  ],
  databases: [
    { id: SYS_COLLECTION_MEMORY_ID, folder_id: null, name: 'Agent Memory', icon: '', description: '', sort_order: '0', created_at: 1, updated_at: 1 },
    { id: 'db-reading', folder_id: null, name: 'Reading List', icon: '', description: '', sort_order: '1', created_at: 1, updated_at: 1 },
  ],
  whiteboards: [],
  properties: [],
  property_values: [],
  tags: [{ id: 'tag-ideas', label: 'ideas', color: '', count: 2 }],
};

vi.mock('../../state/useWorkspace', () => ({
  useWorkspace: () => ({
    api: mockApi,
    workspace: mockWorkspaceData,
    desktopSettings: { quicknote_hotkey: 'Alt+Space' },
    sseTick: 0,
    commandPaletteOpen: false,
    shortcutsOpen: false,
    lintModalOpen: false,
    navigate: mockNavigate,
    refreshWorkspace: mockRefreshWorkspace,
    pushToast: mockPushToast,
    prefetchNote: mockPrefetchNote,
  }),
}));

function makeItem(overrides: Partial<InboxItem>): InboxItem {
  const now = Date.now();
  return {
    id: overrides.id ?? 'memo-1',
    title: overrides.title ?? '',
    folder_id: SYS_FOLDER_INBOX_ID,
    database_id: null,
    excerpt: overrides.excerpt ?? '',
    markdown: overrides.markdown ?? '',
    cover_blob_hash: '',
    pinned: overrides.pinned ?? false,
    tags: overrides.tags ?? [],
    inbox_state: overrides.inbox_state ?? 'active',
    created_at: overrides.created_at ?? now,
    updated_at: overrides.updated_at ?? now,
    age_days: overrides.age_days ?? 0,
    days_until_stale: overrides.days_until_stale,
    days_until_trash: overrides.days_until_trash,
    exempt: overrides.exempt ?? Boolean(overrides.pinned),
  };
}

describe('inboxUtils', () => {
  it('groups pinned items into Starred and regular items into Today / Yesterday / This Week buckets', () => {
    const now = new Date(2026, 11, 17, 15, 0, 0).getTime();
    const todayTs = new Date(2026, 11, 17, 10, 0, 0).getTime();
    const yesterdayTs = new Date(2026, 11, 16, 14, 0, 0).getTime();
    const weekAgoTs = new Date(2026, 11, 13, 9, 0, 0).getTime();

    const items = sortInboxItemsForHydration([
      makeItem({ id: 'a', created_at: weekAgoTs }),
      makeItem({ id: 'b', created_at: todayTs }),
      makeItem({ id: 'c', created_at: yesterdayTs, pinned: true }),
      makeItem({ id: 'd', created_at: yesterdayTs }),
    ]);

    const groups = groupInboxItemsByTimeline(items, now);
    expect(groups.map((g) => g.label)).toEqual(['Starred', 'Today', 'Yesterday', 'This Week']);
    expect(groups[0].items.map((i) => i.id)).toEqual(['c']);
    expect(groups[1].items.map((i) => i.id)).toEqual(['b']);
    expect(groups[2].items.map((i) => i.id)).toEqual(['d']);
    expect(groups[3].items.map((i) => i.id)).toEqual(['a']);
  });

  it('hides expiration countdown on fresh active memos and surfaces gentle/stale badges only when relevant', () => {
    expect(describeInboxLifecycle(makeItem({ days_until_stale: 7 }))).toBeNull();
    expect(describeInboxLifecycle(makeItem({ days_until_stale: 3 }))).toBeNull();
    expect(describeInboxLifecycle(makeItem({ days_until_stale: 2 }))).toEqual({
      label: 'Stale in 2d',
      tone: 'soon',
    });
    expect(describeInboxLifecycle(makeItem({ inbox_state: 'stale', days_until_trash: 12 }))).toEqual({
      label: 'Trash in 12d',
      tone: 'stale',
    });
    expect(describeInboxLifecycle(makeItem({ pinned: true, exempt: true, days_until_stale: 1 }))).toBeNull();
  });

  it('derives clean titles for titleless memos graduating into Collections', () => {
    expect(deriveCollectionRecordTitle({ title: 'Explicit', markdown: 'Ignored' })).toBe('Explicit');
    expect(
      deriveCollectionRecordTitle({
        title: '',
        markdown: '![photo](mote-blob://abcdef0123456789)\n- [ ] **Read DDIA** chapter 7 [[Notes]]',
      }),
    ).toBe('Read DDIA chapter 7 Notes');
    expect(deriveCollectionRecordTitle({ title: '', markdown: '' })).toBe('Memo');
  });

  it('continues markdown checklists and bullets on Enter, and exits empty list items cleanly', () => {
    const nextTask = applyMarkdownEnterContinuation('- [ ] Buy milk', 14, 14);
    expect(nextTask).toEqual({ nextValue: '- [ ] Buy milk\n- [ ] ', nextCursor: 21 });

    const exitTask = applyMarkdownEnterContinuation('- [ ] ', 6, 6);
    expect(exitTask).toEqual({ nextValue: '', nextCursor: 0 });

    const nextOrdered = applyMarkdownEnterContinuation('1. First item', 13, 13);
    expect(nextOrdered).toEqual({ nextValue: '1. First item\n2. ', nextCursor: 17 });
  });
});

describe('InboxMarkdown', () => {
  afterEach(() => cleanup());

  it('renders headings, code blocks, interactive checklists, wiki links, tags, multi-image grid, and collapsible folding', () => {
    const onToggleTodo = vi.fn();
    const onTagClick = vi.fn();
    const onWikiLinkClick = vi.fn();
    const onImageClick = vi.fn();

    const longMd = [
      '## Sprint Notes',
      'Check **bold** and `inline` with [[Architecture Spec]] #ops',
      '- [ ] Check off directly in Inbox',
      '```ts',
      'const ok = true;',
      '```',
      '![one](mote-blob://1111111111111111)',
      '![two](mote-blob://2222222222222222)',
      'Line 9 filler',
      'Line 10 filler',
      'Line 11 filler',
    ].join('\n');

    render(
      <InboxMarkdown
        markdown={longMd}
        blobUrl={(sha) => `/blobs/${sha}`}
        onToggleTodo={onToggleTodo}
        onTagClick={onTagClick}
        onWikiLinkClick={onWikiLinkClick}
        onImageClick={onImageClick}
      />,
    );

    expect(screen.getByText('Sprint Notes')).toBeTruthy();
    expect(screen.getByText('bold')).toBeTruthy();
    expect(screen.getByText('inline')).toBeTruthy();

    // Interactive checkbox preserves exact lineIndex=2 and E2E aria-label contract
    const cb = screen.getByRole('checkbox', { name: 'Check off directly in Inbox' });
    fireEvent.click(cb);
    expect(onToggleTodo).toHaveBeenCalledWith(2, true);

    // Wiki link & inline tag
    fireEvent.click(screen.getByRole('button', { name: 'Architecture Spec' }));
    expect(onWikiLinkClick).toHaveBeenCalledWith('Architecture Spec');

    fireEvent.click(screen.getByRole('button', { name: '#ops' }));
    expect(onTagClick).toHaveBeenCalledWith('ops');

    // Multi-image grid & lightbox callback
    expect(screen.getByTestId('inbox-image-grid')).toBeTruthy();
    const imgBtns = screen.getAllByRole('img');
    expect(imgBtns).toHaveLength(2);
    fireEvent.click(imgBtns[1].closest('button')!);
    expect(onImageClick).toHaveBeenCalledWith(
      [
        { src: '/blobs/1111111111111111', alt: 'one' },
        { src: '/blobs/2222222222222222', alt: 'two' },
      ],
      1,
    );

    // Collapsible long memo
    const body = screen.getByTestId('inbox-markdown-body');
    expect(body.getAttribute('data-collapsed')).toBe('true');
    const toggle = screen.getByTestId('inbox-expand-toggle');
    fireEvent.click(toggle);
    expect(body.getAttribute('data-collapsed')).toBeNull();
    expect(toggle.textContent).toContain('Show less');
  });
});

describe('InboxTriageModal', () => {
  afterEach(() => cleanup());

  it('lists Workspace Root, Folders, Collections, and Agent Memory and commits via click or keyboard', async () => {
    const onSelect = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(<InboxTriageModal title="File Memo" onSelect={onSelect} onClose={onClose} />);

    // Workspace Root preserves exact accessible name for E2E-11
    expect(screen.getByRole('button', { name: 'Workspace Root' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Projects' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Reading List' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Agent Memory' })).toBeTruthy();

    // Filter to Collection and commit with Enter
    const search = screen.getByTestId('inbox-triage-search');
    fireEvent.change(search, { target: { value: 'Reading' } });
    fireEvent.keyDown(window, { key: 'Enter' });

    await waitFor(() => {
      expect(onSelect).toHaveBeenCalledWith({
        kind: 'collection',
        collectionId: 'db-reading',
        label: 'Reading List',
      });
    });
  });
});

describe('InboxView redesigned workflow', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockApi.listInbox.mockResolvedValue({
      items: [
        makeItem({
          id: 'memo-fresh',
          title: '',
          markdown: '- [ ] Read Designing Data-Intensive Applications',
          days_until_stale: 7,
        }),
        makeItem({
          id: 'memo-soon',
          title: 'Follow up with design',
          markdown: 'Review typography spacing',
          days_until_stale: 1,
        }),
      ],
      total: 2,
      active_count: 2,
      stale_count: 0,
      policy: defaultPolicy,
    });
    mockApi.triageInboxItem.mockResolvedValue({});
    mockApi.updateNote.mockResolvedValue({});
    mockApi.deleteNote.mockResolvedValue({});
    mockApi.restoreNote.mockResolvedValue({});
  });

  afterEach(() => cleanup());

  it('graduates a titleless memo into a Collection with auto-derived title and supports 1-click ToastUndo back to Inbox', async () => {
    render(<InboxView />);

    await waitFor(() => {
      expect(screen.getAllByTestId('inbox-card')).toHaveLength(2);
    });

    // Fresh memo (7d left) must NOT show anxious lifecycle pill, while 1d-left memo shows gentle reminder
    const badges = screen.getAllByTestId('inbox-lifecycle-badge');
    expect(badges).toHaveLength(1);
    expect(badges[0].textContent).toContain('Stale in 1d');

    // Click Move on first card -> choose Reading List collection
    const moveBtns = screen.getAllByRole('button', { name: 'Move' });
    fireEvent.click(moveBtns[0]);
    fireEvent.click(screen.getByRole('button', { name: 'Reading List' }));

    await waitFor(() => {
      expect(mockApi.triageInboxItem).toHaveBeenCalledWith('memo-fresh', {
        action: 'move',
        collection: 'db-reading',
        title: 'Read Designing Data-Intensive Applications',
      });
    });

    // Verify Undo toast restores the record back to Inbox with original empty title
    expect(mockPushToast).toHaveBeenCalledWith(
      expect.objectContaining({
        kind: 'undo',
        message: 'Added to Reading List',
      }),
    );
    const toastArg = mockPushToast.mock.calls.find((c) => c[0]?.kind === 'undo')?.[0];
    await act(async () => {
      await toastArg.onUndo();
    });
    expect(mockApi.updateNote).toHaveBeenCalledWith('memo-fresh', {
      folder_id: SYS_FOLDER_INBOX_ID,
      title: '',
    });
  });

  it('supports desktop keyboard triage (J/K focus, X batch select, A archive) and documents shortcuts', async () => {
    render(<InboxView />);

    await waitFor(() => {
      expect(screen.getAllByTestId('inbox-card')).toHaveLength(2);
    });

    // J focuses first card, X enters batch mode and opens floating batch bar
    fireEvent.keyDown(window, { key: 'j' });
    expect(screen.getAllByTestId('inbox-card')[0].getAttribute('data-focused')).toBe('true');

    fireEvent.keyDown(window, { key: 'x' });
    const batchBar = screen.getByTestId('inbox-batch-bar');
    expect(batchBar.textContent).toContain('1');

    // Esc exits batch mode
    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByTestId('inbox-batch-bar')).toBeNull();
    });

    // A archives focused memo to Stale
    fireEvent.keyDown(window, { key: 'a' });
    await waitFor(() => {
      expect(mockApi.triageInboxItem).toHaveBeenCalledWith('memo-fresh', { action: 'archive' });
    });

    // ShortcutsModal group includes Inbox
    const groups = buildUnifiedShortcutGroups();
    const inboxGroup = groups.find((g) => g.title === 'Inbox');
    expect(inboxGroup).toBeTruthy();
    expect(inboxGroup?.rows.some((r) => r.label.includes('Folder or Collection'))).toBe(true);
  });
});

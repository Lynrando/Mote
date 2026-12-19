import React, { useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  ArrowDownWideNarrow,
  ArrowUpNarrowWide,
  Blocks,
  Check,
  CheckSquare,
  ChevronDown,
  ChevronRight,
  Copy,
  EyeOff,
  FilePlus,
  FileText,
  Folder,
  FolderInput,
  FolderOpen,
  FolderPlus,
  Hash,
  Home,
  Layers,
  LayoutGrid,
  List,
  MoreHorizontal,
  Pencil,
  Pin,
  Plus,
  Search,
  Shapes,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { prefetchWhiteboard } from '../state/viewWarmCaches';
import { preloadRouteChunk } from '../components/routePreload';
import { formatRelativeTime, tagColorClass } from '../utils/format';
import {
  buildFolderChain,
  computeSkillSubtreeIds,
  deleteWorkspaceEntity,
  moveWorkspaceEntityToFolder,
  renameWorkspaceEntity,
  restoreWorkspaceEntity,
  setWorkspaceEntityHidden,
  type WorkspaceEntityKind,
} from '../utils/workspaceSelectors';
import { MoveToFolderModal } from '../components/MoveToFolderModal';
import { QuickCreateMenu } from '../components/QuickCreateMenu';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { Checkbox } from '../components/Checkbox';
import { SegmentedGlassPill } from '../components/SegmentedGlassPill';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { useNotePreviews, type PreviewTarget } from '../components/MiniNotePreview';
import { SYS_COLLECTION_MEMORY_ID, SYS_FOLDER_INBOX_ID, SYS_FOLDER_SKILLS_ID } from '../types/mote';
import type { Database, NotePropertyValue, NoteSummary, PropertyDefinition, WhiteboardSummary } from '../types/mote';

const EMPTY_COL_RECORDS: NoteSummary[] = [];
const EMPTY_COL_PROPS: PropertyDefinition[] = [];
const INITIAL_HOME_BATCH = 36;
const HOME_BATCH_STEP = 36;
import { computeFolderStatsById, EMPTY_FOLDER_STATS } from './home/homeFolderStats';
import {
  HomeCanvasCard,
  HomeCollectionCard,
  HomeFolderCard,
  HomeNoteCard,
  InlineCardRenameInput,
  type HomeCardMenuTarget,
  type HomeItemKind,
} from './home/HomeCards';

type BatchItemKey = `note:${string}` | `board:${string}` | `col:${string}` | `folder:${string}`;
type SortField = 'updated' | 'created' | 'title';
type SortDir = 'desc' | 'asc';

type UnifiedGalleryItem =
  | { kind: 'col'; id: string; title: string; updatedAt: number; createdAt: number; data: Database }
  | { kind: 'board'; id: string; title: string; updatedAt: number; createdAt: number; data: WhiteboardSummary }
  | { kind: 'note'; id: string; title: string; updatedAt: number; createdAt: number; data: NoteSummary };

interface CardMenuState extends HomeCardMenuTarget {
  x: number;
  y: number;
}

function toEntityKind(kind: HomeItemKind): WorkspaceEntityKind {
  if (kind === 'col') return 'collection';
  if (kind === 'board') return 'whiteboard';
  return kind;
}

export default function HomeView({
  folderId = null,
  tag = null,
  filter = 'all',
  useGlobalTopbar = false,
}: {
  folderId?: string | null;
  tag?: string | null;
  filter?: 'all' | 'favorites' | 'tags';
  useGlobalTopbar?: boolean;
}) {
  const {
    api,
    workspace,
    prefs,
    isDark,
    updatePrefs,
    navigate,
    refreshWorkspace,
    pushToast,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
    prefetchNote,
  } = useWorkspace();

  const [creatingFolder, setCreatingFolder] = useState(false);
  const [folderDraft, setFolderDraft] = useState('');
  const [selectedKeys, setSelectedKeys] = useState<Set<BatchItemKey>>(new Set());
  const [batchMode, setBatchMode] = useState(false);
  const [sortOpen, setSortOpen] = useState(false);
  const [createMenuOpen, setCreateMenuOpen] = useState(false);
  const [sortDir, setSortDir] = useState<SortDir>('desc');
  const [tagFilterQuery, setTagFilterQuery] = useState('');
  const [renamingTag, setRenamingTag] = useState<{ from: string; draft: string } | null>(null);
  const [renamingItem, setRenamingItem] = useState<{ kind: HomeItemKind; id: string; draft: string } | null>(null);
  const [cardMenu, setCardMenu] = useState<CardMenuState | null>(null);
  const [moveModal, setMoveModal] = useState<{ items: Array<{ kind: HomeItemKind; id: string }>; title: string } | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const sortRef = useRef<HTMLDivElement | null>(null);
  const createRef = useRef<HTMLDivElement | null>(null);
  const hoverPrefetchTimerRef = useRef<number | null>(null);

  const cancelHoverPrefetch = () => {
    if (hoverPrefetchTimerRef.current !== null) {
      window.clearTimeout(hoverPrefetchTimerRef.current);
      hoverPrefetchTimerRef.current = null;
    }
  };

  const scheduleHoverPrefetch = (fn: () => void) => {
    cancelHoverPrefetch();
    hoverPrefetchTimerRef.current = window.setTimeout(() => {
      hoverPrefetchTimerRef.current = null;
      fn();
    }, 45);
  };

  useEffect(() => cancelHoverPrefetch, []);

  const viewMode = prefs.home_view_mode || 'grid';
  const rawSort = prefs.home_sort_mode || 'updated';
  const sortField: SortField = rawSort === 'created' || rawSort === 'title' ? rawSort : 'updated';

  useEffect(() => {
    const onNewFolderDraft = () => setCreatingFolder(true);
    window.addEventListener('mote:new-folder-draft', onNewFolderDraft);
    return () => window.removeEventListener('mote:new-folder-draft', onNewFolderDraft);
  }, []);

  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (cardMenu && menuRef.current && !menuRef.current.contains(e.target as Node)) setCardMenu(null);
      if (sortOpen && sortRef.current && !sortRef.current.contains(e.target as Node)) setSortOpen(false);
      if (createMenuOpen && createRef.current && !createRef.current.contains(e.target as Node)) setCreateMenuOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (createMenuOpen) setCreateMenuOpen(false);
        else if (cardMenu) setCardMenu(null);
        else if (sortOpen) setSortOpen(false);
        else if (renamingTag) setRenamingTag(null);
        else if (renamingItem) setRenamingItem(null);
        else if (batchMode) {
          setBatchMode(false);
          setSelectedKeys(new Set());
        }
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [batchMode, cardMenu, createMenuOpen, renamingItem, renamingTag, sortOpen]);

  const currentFolder = useMemo(
    () => (folderId ? workspace?.folders.find((f) => f.id === folderId && !f.deleted_at) ?? null : null),
    [folderId, workspace?.folders],
  );

  const homeNote = useMemo(
    () =>
      !folderId && !tag && filter === 'all' && prefs.home_note_id
        ? workspace?.notes.find((n) => !n.deleted_at && !n.effective_hidden && n.id === prefs.home_note_id) ?? null
        : null,
    [filter, folderId, prefs.home_note_id, tag, workspace?.notes],
  );

  const skillSubtreeIds = useMemo(() => computeSkillSubtreeIds(workspace?.folders), [workspace?.folders]);

  const inSkillSubtreeFolder = useMemo(
    () => Boolean(folderId && folderId !== SYS_FOLDER_SKILLS_ID && skillSubtreeIds.has(folderId)),
    [folderId, skillSubtreeIds],
  );

  const subfolders = useMemo(() => {
    if (filter !== 'all' || tag) return [];
    const list = (workspace?.folders || []).filter(
      (f) =>
        !f.deleted_at &&
        !f.effective_hidden &&
        f.id !== SYS_FOLDER_INBOX_ID &&
        (inSkillSubtreeFolder || !skillSubtreeIds.has(f.id)) &&
        (f.parent_id ?? null) === (folderId ?? null),
    );
    const dir = sortDir === 'asc' ? 1 : -1;
    return [...list].sort((a, b) => {
      if (sortField === 'title') {
        const cmp = a.name.localeCompare(b.name);
        return sortDir === 'asc' ? cmp : -cmp;
      }
      if (sortField === 'created') return ((a.created_at || 0) - (b.created_at || 0)) * dir;
      return ((a.updated_at || a.created_at || 0) - (b.updated_at || b.created_at || 0)) * dir;
    });
  }, [filter, folderId, inSkillSubtreeFolder, skillSubtreeIds, sortDir, sortField, tag, workspace?.folders]);

  const collections = useMemo(() => {
    if (filter !== 'all' || tag) return [];
    return (workspace?.databases || []).filter(
      (d) =>
        !d.deleted_at &&
        !d.hidden_at &&
        d.id !== SYS_COLLECTION_MEMORY_ID &&
        (d.folder_id ?? null) === (folderId ?? null),
    );
  }, [filter, folderId, tag, workspace?.databases]);

  const whiteboards = useMemo(() => {
    if (tag) return [];
    return (workspace?.whiteboards || []).filter((w) => {
      if (w.deleted_at || w.is_embedded || w.hidden_at) return false;
      if (filter === 'favorites') return Boolean(w.pinned);
      if (filter === 'tags') return false;
      return (w.folder_id ?? null) === (folderId ?? null);
    });
  }, [filter, folderId, tag, workspace?.whiteboards]);

  const notes = useMemo(() => {
    return (workspace?.notes || []).filter((n) => {
      if (n.deleted_at || n.effective_hidden || n.database_id) return false;
      if (n.folder_id && skillSubtreeIds.has(n.folder_id) && !inSkillSubtreeFolder) return false;
      if (!tag && filter === 'all' && !folderId && n.folder_id === SYS_FOLDER_INBOX_ID) return false;
      if (tag) return n.tags?.includes(tag);
      if (filter === 'favorites') return Boolean(n.pinned);
      if (filter === 'tags') return false;
      return (n.folder_id ?? null) === (folderId ?? null);
    });
  }, [filter, folderId, inSkillSubtreeFolder, skillSubtreeIds, tag, workspace?.notes]);

  // Interleave Collections + Canvases + Notes sorted together by active sort field & direction (1:1 main)
  const interleavedItems = useMemo<UnifiedGalleryItem[]>(() => {
    const items: UnifiedGalleryItem[] = [
      ...collections.map((c) => ({
        kind: 'col' as const,
        id: c.id,
        title: c.name,
        updatedAt: c.updated_at || c.created_at || 0,
        createdAt: c.created_at || 0,
        data: c,
      })),
      ...whiteboards.map((w) => ({
        kind: 'board' as const,
        id: w.id,
        title: w.title || 'Untitled Canvas',
        updatedAt: w.updated_at || w.created_at || 0,
        createdAt: w.created_at || 0,
        data: w,
      })),
      ...notes.map((n) => ({
        kind: 'note' as const,
        id: n.id,
        title: n.title || 'Untitled',
        updatedAt: n.updated_at || n.created_at || 0,
        createdAt: n.created_at || 0,
        data: n,
      })),
    ];
    const dir = sortDir === 'asc' ? 1 : -1;
    items.sort((a, b) => {
      if (sortField === 'title') {
        const cmp = a.title.localeCompare(b.title);
        return sortDir === 'asc' ? cmp : -cmp;
      }
      if (sortField === 'created') return (a.createdAt - b.createdAt) * dir;
      return (a.updatedAt - b.updatedAt) * dir;
    });
    return items;
  }, [collections, notes, sortDir, sortField, whiteboards]);

  const [visibleCount, setVisibleCount] = useState(INITIAL_HOME_BATCH);
  const loadMoreSentinelRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    setVisibleCount(INITIAL_HOME_BATCH);
  }, [filter, folderId, tag, viewMode]);

  useEffect(() => {
    const consumePendingNewFolder = () => {
      try {
        if (sessionStorage.getItem('mote:pending-new-folder') === '1') {
          sessionStorage.removeItem('mote:pending-new-folder');
          setCreatingFolder(true);
          setFolderDraft('');
        }
      } catch {
        // ignore storage errors
      }
    };
    consumePendingNewFolder();
    const onStartNewFolder = () => {
      try {
        sessionStorage.removeItem('mote:pending-new-folder');
      } catch {
        // ignore
      }
      setCreatingFolder(true);
      setFolderDraft('');
    };
    window.addEventListener('mote:start-new-folder', onStartNewFolder);
    return () => window.removeEventListener('mote:start-new-folder', onStartNewFolder);
  }, []);

  const visibleItems = useMemo(
    () => interleavedItems.slice(0, visibleCount),
    [interleavedItems, visibleCount],
  );
  const hasMoreItems = visibleCount < interleavedItems.length;

  useEffect(() => {
    if (!hasMoreItems || typeof IntersectionObserver === 'undefined') return;
    const el = loadMoreSentinelRef.current;
    if (!el) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisibleCount((prev) => Math.min(interleavedItems.length, prev + HOME_BATCH_STEP));
        }
      },
      { rootMargin: '360px 0px' },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [hasMoreItems, interleavedItems.length]);

  const recordsByColId = useMemo(() => {
    const map = new Map<string, NoteSummary[]>();
    for (const n of workspace?.notes || []) {
      if (n.deleted_at || !n.database_id) continue;
      let arr = map.get(n.database_id);
      if (!arr) {
        arr = [];
        map.set(n.database_id, arr);
      }
      arr.push(n);
    }
    return map;
  }, [workspace?.notes]);

  const propsByColId = useMemo(() => {
    const map = new Map<string, PropertyDefinition[]>();
    for (const p of workspace?.properties || []) {
      if (p.deleted_at || !p.database_id) continue;
      let arr = map.get(p.database_id);
      if (!arr) {
        arr = [];
        map.set(p.database_id, arr);
      }
      arr.push(p);
    }
    return map;
  }, [workspace?.properties]);

  const propValByNote = useMemo(() => {
    const map = new Map<string, Record<string, NotePropertyValue>>();
    for (const pv of workspace?.property_values || []) {
      if (pv.deleted_at) continue;
      let recMap = map.get(pv.note_id);
      if (!recMap) {
        recMap = {};
        map.set(pv.note_id, recMap);
      }
      recMap[pv.property_id] = pv;
    }
    return map;
  }, [workspace?.property_values]);

  const folderStatsById = useMemo(
    () => computeFolderStatsById(subfolders, workspace),
    [subfolders, workspace],
  );
  const folderItemStats = (fid: string) => folderStatsById.get(fid) || EMPTY_FOLDER_STATS;

  const folderNameById = useMemo(() => {
    const m = new Map<string, string>();
    for (const f of workspace?.folders || []) {
      if (!f.deleted_at) m.set(f.id, f.name);
    }
    return m;
  }, [workspace?.folders]);

  // Batch-load structured miniature preview blocks for currently visible grid Note Cards & Folder Front-Sheets
  const previewTargets = useMemo<PreviewTarget[]>(() => {
    if (viewMode !== 'grid') return [];
    const list: PreviewTarget[] = [];
    for (const it of visibleItems) {
      if (it.kind === 'note') {
        list.push({ id: it.data.id, updated_at: it.data.updated_at || it.data.created_at || 0 });
      }
    }
    for (const f of subfolders) {
      const st = folderStatsById.get(f.id);
      if (st?.previewNoteId) {
        list.push({ id: st.previewNoteId, updated_at: st.previewNoteUpdatedAt });
      }
    }
    return list;
  }, [folderStatsById, subfolders, viewMode, visibleItems]);

  const notePreviews = useNotePreviews(api, previewTargets, 9);

  const commitFolder = async () => {
    const name = folderDraft.trim();
    setCreatingFolder(false);
    setFolderDraft('');
    if (!name) return;
    try {
      await api.createFolder({ name, parent_id: folderId ?? null });
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Create folder failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const commitRenameItem = async () => {
    if (!renamingItem) return;
    const { kind, id, draft } = renamingItem;
    setRenamingItem(null);
    const trimmed = draft.trim();
    if (!trimmed) return;
    try {
      await renameWorkspaceEntity(api, toEntityKind(kind), id, trimmed);
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Rename failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const toggleSelectKey = (key: BatchItemKey) => {
    setSelectedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const parseBatchKeys = () =>
    Array.from(selectedKeys).map((k) => {
      const [kind, id] = k.split(':') as [HomeItemKind, string];
      return { kind, id };
    });

  const selectAllVisible = () => {
    const keys: BatchItemKey[] = [
      ...subfolders.map((f) => `folder:${f.id}` as BatchItemKey),
      ...interleavedItems.map((it) => `${it.kind}:${it.id}` as BatchItemKey),
    ];
    setSelectedKeys(new Set(keys));
  };

  const handleBatchDelete = async () => {
    const items = parseBatchKeys();
    if (items.length === 0) return;
    const succeeded: typeof items = [];
    let failed = 0;
    for (const it of items) {
      try {
        await deleteWorkspaceEntity(api, toEntityKind(it.kind), it.id);
        succeeded.push(it);
      } catch {
        failed++;
      }
    }
    setSelectedKeys(new Set());
    setBatchMode(false);
    await refreshWorkspace();
    if (succeeded.length === 0) {
      pushToast({ kind: 'error', message: `Failed to move ${failed} item${failed === 1 ? '' : 's'} to Trash` });
      return;
    }
    pushToast({
      kind: 'undo',
      message:
        failed > 0
          ? `Moved ${succeeded.length} item${succeeded.length === 1 ? '' : 's'} to Trash (${failed} failed)`
          : `Moved ${succeeded.length} item${succeeded.length === 1 ? '' : 's'} to Trash`,
      onUndo: async () => {
        let undoFailed = 0;
        for (const it of succeeded) {
          try {
            await restoreWorkspaceEntity(api, toEntityKind(it.kind), it.id);
          } catch {
            undoFailed++;
          }
        }
        await refreshWorkspace();
        if (undoFailed > 0) {
          pushToast({ kind: 'error', message: `Could not restore ${undoFailed} item${undoFailed === 1 ? '' : 's'}` });
        }
      },
    });
  };

  const handleBatchFavorite = async () => {
    const items = parseBatchKeys().filter((i) => i.kind === 'note' || i.kind === 'board');
    if (items.length === 0) return;
    let ok = 0;
    let failed = 0;
    for (const it of items) {
      try {
        if (it.kind === 'note') await api.updateNote(it.id, { pinned: true });
        else await api.updateWhiteboard(it.id, { pinned: true });
        ok++;
      } catch {
        failed++;
      }
    }
    await refreshWorkspace();
    if (ok === 0) {
      pushToast({ kind: 'error', message: `Failed to favorite ${failed} item${failed === 1 ? '' : 's'}` });
    } else if (failed > 0) {
      pushToast({ kind: 'info', message: `Added ${ok} item${ok === 1 ? '' : 's'} to Favorites (${failed} failed)` });
    } else {
      pushToast({ kind: 'success', message: `Added ${ok} item${ok === 1 ? '' : 's'} to Favorites` });
    }
  };

  const handleBatchHide = async () => {
    const items = parseBatchKeys();
    if (items.length === 0) return;
    const succeeded: typeof items = [];
    let failed = 0;
    for (const it of items) {
      try {
        await setWorkspaceEntityHidden(api, toEntityKind(it.kind), it.id, true);
        succeeded.push(it);
      } catch {
        failed++;
      }
    }
    setSelectedKeys(new Set());
    setBatchMode(false);
    await refreshWorkspace();
    if (succeeded.length === 0) {
      pushToast({ kind: 'error', message: `Failed to hide ${failed} item${failed === 1 ? '' : 's'}` });
      return;
    }
    pushToast({
      kind: 'undo',
      message:
        failed > 0
          ? `Moved ${succeeded.length} item${succeeded.length === 1 ? '' : 's'} to Hidden (${failed} failed)`
          : `Moved ${succeeded.length} item${succeeded.length === 1 ? '' : 's'} to Hidden`,
      onUndo: async () => {
        let undoFailed = 0;
        for (const it of succeeded) {
          try {
            await setWorkspaceEntityHidden(api, toEntityKind(it.kind), it.id, false);
          } catch {
            undoFailed++;
          }
        }
        await refreshWorkspace();
        if (undoFailed > 0) {
          pushToast({ kind: 'error', message: `Could not unhide ${undoFailed} item${undoFailed === 1 ? '' : 's'}` });
        }
      },
    });
  };

  const handleMoveItems = async (items: Array<{ kind: HomeItemKind; id: string }>, targetFolderId: string | null) => {
    let ok = 0;
    let failed = 0;
    for (const it of items) {
      if (it.kind === 'folder' && it.id === targetFolderId) continue;
      try {
        await moveWorkspaceEntityToFolder(api, toEntityKind(it.kind), it.id, targetFolderId);
        ok++;
      } catch {
        failed++;
      }
    }
    setSelectedKeys(new Set());
    setBatchMode(false);
    await refreshWorkspace();
    if (ok === 0 && failed > 0) {
      pushToast({ kind: 'error', message: `Failed to move ${failed} item${failed === 1 ? '' : 's'}` });
    } else if (failed > 0) {
      pushToast({ kind: 'info', message: `Moved ${ok} item${ok === 1 ? '' : 's'} (${failed} failed)` });
    } else if (ok > 0) {
      pushToast({ kind: 'success', message: `Moved ${ok} item${ok === 1 ? '' : 's'}` });
    }
  };

  const openCardMenuAt = (e: React.MouseEvent, item: HomeCardMenuTarget) => {
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    setCardMenu({
      ...item,
      x: Math.max(12, Math.min(rect.right - 224, window.innerWidth - 236)),
      y: Math.min(rect.bottom + 6, window.innerHeight - 240),
    });
  };

  const folderChain = useMemo(
    () => (currentFolder ? buildFolderChain(currentFolder.id, workspace?.folders) : []),
    [currentFolder, workspace?.folders],
  );

  const totalBrowseItems = subfolders.length + interleavedItems.length;
  const sortLabel = sortField === 'created' ? 'Date created' : sortField === 'title' ? 'Title' : 'Last edited';
  const isTagsIndex = filter === 'tags' && !tag;

  const chooseSortField = (field: SortField) => {
    if (field === sortField) {
      setSortDir((d) => (d === 'desc' ? 'asc' : 'desc'));
    } else {
      void updatePrefs({ home_sort_mode: field });
      setSortDir(field === 'title' ? 'asc' : 'desc');
    }
    setSortOpen(false);
  };

  // Exact 1:1 main/home_view.go: 3 separate floating glass capsules [Sort] [Select] [Grid|List]
  const browseRightControls = !isTagsIndex ? (
    <div className="flex items-center gap-[8px]">
      {/* 1. Sort Glass Pill (hidden in List view — table headers sort directly!) */}
      {viewMode === 'grid' && (
        <div ref={sortRef} className="relative">
          <button
            type="button"
            onClick={() => setSortOpen((v) => !v)}
            className="mote-glass-pill inline-flex h-[34px] items-center gap-[6px] rounded-full pr-[13px] pl-[11px] text-[12px] font-medium text-[var(--mote-fg)] transition-colors hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
          >
            {sortDir === 'asc' ? (
              <ArrowUpNarrowWide className="h-[13px] w-[13px] text-[var(--mote-fg)]" />
            ) : (
              <ArrowDownWideNarrow className="h-[13px] w-[13px] text-[var(--mote-fg)]" />
            )}
            <span>{sortLabel}</span>
          </button>
          <AnimatedOverlay
            open={sortOpen}
            variant="pop-in"
            className="mote-glass-popover absolute right-0 top-full z-50 mt-2 w-[224px] rounded-[18px] p-[4px] text-[13px]"
          >
            {(
              [
                ['updated', 'Last edited'],
                ['created', 'Date created'],
                ['title', 'Title'],
              ] as const
            ).map(([field, label]) => (
              <button
                key={field}
                type="button"
                onClick={() => chooseSortField(field)}
                className="flex h-[32px] w-full items-center justify-between rounded-[10px] px-2.5 text-left text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <span>{label}</span>
                {sortField === field && <Check className="mote-icon-pop h-3.5 w-3.5 text-[var(--mote-accent)]" />}
              </button>
            ))}
            <div className="my-1 border-t border-[var(--mote-border)]" />
            <button
              type="button"
              onClick={() => {
                setSortDir(sortField === 'title' ? 'asc' : 'desc');
                setSortOpen(false);
              }}
              className="flex h-[30px] w-full items-center justify-between rounded-[10px] px-2.5 text-left text-[12.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <span>{sortField === 'title' ? 'A → Z' : 'Newest first'}</span>
              {(sortField === 'title' ? sortDir === 'asc' : sortDir === 'desc') && (
                <Check className="mote-icon-pop h-3 w-3 text-[var(--mote-accent)]" />
              )}
            </button>
            <button
              type="button"
              onClick={() => {
                setSortDir(sortField === 'title' ? 'desc' : 'asc');
                setSortOpen(false);
              }}
              className="flex h-[30px] w-full items-center justify-between rounded-[10px] px-2.5 text-left text-[12.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <span>{sortField === 'title' ? 'Z → A' : 'Oldest first'}</span>
              {(sortField === 'title' ? sortDir === 'desc' : sortDir === 'asc') && (
                <Check className="mote-icon-pop h-3 w-3 text-[var(--mote-accent)]" />
              )}
            </button>
          </AnimatedOverlay>
        </div>
      )}

      {/* 2. Icon-Only 34×34 Circular Select Pill */}
      <button
        type="button"
        disabled={totalBrowseItems === 0 && !batchMode}
        title={batchMode ? 'Exit select mode' : 'Select items'}
        aria-label="Select items"
        onClick={() => {
          setBatchMode((v) => !v);
          setSelectedKeys(new Set());
        }}
        className={`mote-glass-pill inline-flex h-[34px] w-[34px] items-center justify-center rounded-full transition-colors disabled:opacity-40 cursor-pointer ${
          batchMode ? 'bg-[var(--mote-wash-active)] text-[var(--mote-fg)]' : 'text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15'
        }`}
      >
        <CheckSquare className="h-[15px] w-[15px]" />
      </button>

      {/* 3. Segmented Grid | List Glass Pill with spring-gliding bubble */}
      <SegmentedGlassPill
        ariaLabel="View layout"
        value={viewMode === 'list' ? 'list' : 'grid'}
        onChange={(next) => void updatePrefs({ home_view_mode: next })}
        defaultButtonClass="w-[28px]"
        activeTextClass="text-[var(--mote-fg)]"
        inactiveTextClass="text-[var(--mote-muted)] hover:text-[var(--mote-fg)] dark:text-slate-200/78"
        options={[
          { id: 'grid', title: 'Grid view', ariaLabel: 'Grid view', label: <LayoutGrid className="h-[14px] w-[14px]" /> },
          { id: 'list', title: 'List view', ariaLabel: 'List view', label: <List className="h-[14px] w-[14px]" /> },
        ]}
      />

      {/* 4. First-class "+ New" Liquid Glass Capsule (Note / Canvas / Folder / Collection) */}
      <div ref={createRef} className="relative">
        <button
          type="button"
          data-testid="home-new-btn"
          title={currentFolder ? `Create in ${currentFolder.name}` : 'Create new item'}
          aria-label={currentFolder ? `Create in ${currentFolder.name}` : 'Create new item'}
          aria-expanded={createMenuOpen}
          onClick={() => setCreateMenuOpen((v) => !v)}
          className="mote-glass-accent mote-pressable inline-flex h-[34px] items-center gap-1 rounded-full pr-2.5 pl-3 text-[12px] font-medium hover:opacity-92 cursor-pointer"
        >
          <Plus className="h-[14px] w-[14px]" />
          <span>New</span>
          <ChevronDown className={`h-3 w-3 opacity-80 transition-transform ${createMenuOpen ? 'rotate-180' : ''}`} />
        </button>
        {createMenuOpen && (
          <QuickCreateMenu
            folderId={folderId}
            folderName={currentFolder?.name ?? null}
            onClose={() => setCreateMenuOpen(false)}
          />
        )}
      </div>
    </div>
  ) : null;

  const allTags = useMemo(() => {
    const raw = workspace?.tags || [];
    const q = tagFilterQuery.trim().toLowerCase();
    return q ? raw.filter((t) => t.label.toLowerCase().includes(q)) : raw;
  }, [tagFilterQuery, workspace?.tags]);

  const blobUrl = (sha: string, width?: number) => api.blobUrl(sha, width);

  return (
    <div
      data-mote-scroll="primary"
      className={`h-full overflow-y-auto px-[32px] ${batchMode ? 'pb-[92px]' : 'pb-[48px]'} ${
        useGlobalTopbar ? 'pt-[76px]' : 'pt-4'
      }`}
    >
      {/* Floating Liquid Glass Left Topbar Capsule (1:1 main/topbar.go renderBrowseTopBar) */}
      <TopbarLeft enabled={useGlobalTopbar}>
        {!currentFolder && !tag && !isTagsIndex ? (
          <SegmentedGlassPill
            ariaLabel="Browse filter"
            value={filter === 'favorites' ? 'favorites' : 'all'}
            onChange={(next) => navigate({ kind: 'home', filter: next })}
            defaultButtonClass="px-[15px] text-[12px]"
            options={[
              { id: 'all', label: 'All' },
              { id: 'favorites', label: 'Favorites' },
            ]}
          />
        ) : (
          <div className="flex min-w-0 items-center gap-2">
            <div className={`mote-glass-pill inline-flex h-[34px] min-w-0 items-center gap-1 rounded-full text-[12.5px] text-[var(--mote-muted)] ${currentFolder ? 'px-[10px]' : 'px-[14px]'}`}>
              <button
                type="button"
                onClick={() => navigate({ kind: 'home' })}
                className="shrink-0 rounded-full px-1.5 py-0.5 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                Workspace
              </button>
              {folderChain.map((f, idx) => (
                <React.Fragment key={f.id}>
                  <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
                  <button
                    type="button"
                    onClick={() => {
                      if (f.id === SYS_FOLDER_SKILLS_ID) navigate({ kind: 'skills' });
                      else if (f.id === SYS_FOLDER_INBOX_ID) navigate({ kind: 'inbox' });
                      else navigate({ kind: 'home', folderId: f.id });
                    }}
                    className={`inline-flex max-w-[180px] items-center gap-1 truncate rounded-full px-1.5 py-0.5 cursor-pointer ${
                      idx === folderChain.length - 1
                        ? 'font-semibold text-[var(--mote-fg)]'
                        : 'hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
                    }`}
                  >
                    {f.id === SYS_FOLDER_SKILLS_ID && (
                      <Blocks className="h-[13px] w-[13px] shrink-0 text-[var(--mote-accent)]" />
                    )}
                    <span className="truncate">{f.name}</span>
                  </button>
                </React.Fragment>
              ))}
              {isTagsIndex && (
                <>
                  <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
                  <Hash className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
                  <span className="font-semibold text-[var(--mote-fg)]">Tags</span>
                </>
              )}
              {tag && (
                <>
                  <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'home', filter: 'tags' })}
                    className="shrink-0 rounded-full px-1.5 py-0.5 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    Tags
                  </button>
                  <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
                  <span className="inline-flex items-center gap-1 truncate font-semibold text-[var(--mote-fg)]">
                    <Hash className="h-[12px] w-[12px] shrink-0 text-[var(--mote-accent)]" />
                    <span className="truncate">{tag}</span>
                  </span>
                </>
              )}
            </div>

            {/* Adjacent Tag Rename/Delete Glass Pill (1:1 main tb-tag-actions-pill) */}
            {tag && (
              <div className="mote-glass-pill inline-flex h-[34px] shrink-0 items-center gap-0.5 rounded-full px-1">
                <button
                  type="button"
                  title="Rename tag"
                  onClick={() => setRenamingTag({ from: tag, draft: tag })}
                  className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <Pencil className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  title={`Delete tag #${tag}`}
                  onClick={async () => {
                    await api.deleteTag(tag);
                    await refreshWorkspace();
                    navigate({ kind: 'home', filter: 'tags' });
                    pushToast({ kind: 'success', message: `Deleted tag #${tag}` });
                  }}
                  className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-danger)] hover:bg-red-500/12 cursor-pointer"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            )}

            {/* Item count outside breadcrumb pill (exact 1:1 main user screenshot!) */}
            {currentFolder && (
              <span className="shrink-0 text-[12px] text-[var(--mote-muted)]">
                {totalBrowseItems} {totalBrowseItems === 1 ? 'item' : 'items'}
              </span>
            )}
          </div>
        )}
      </TopbarLeft>

      <TopbarRight enabled={useGlobalTopbar}>{browseRightControls}</TopbarRight>

      {/* Dedicated Tags Index Page (1:1 mygo-0.1.1/home_view.go: max-w-1040, pill tag chips, count pill, Trash2) */}
      {isTagsIndex ? (
        <div className="mx-auto max-w-[1040px] pt-[4px]">
          <div className="mb-6 flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2">
              <Hash className="h-[18px] w-[18px] text-[var(--mote-muted)]" />
              <h1 className="text-[20px] font-semibold tracking-tight text-[var(--mote-fg)]">Tags</h1>
              <span className="text-[12px] tabular-nums text-[var(--mote-muted)]">
                {(workspace?.tags || []).length} {(workspace?.tags || []).length === 1 ? 'tag' : 'tags'}
              </span>
            </div>
            {(workspace?.tags || []).length > 0 && (
              <div className="mote-field-pill flex h-[32px] w-[224px] items-center gap-2 px-3 text-[12.5px]">
                <Search className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
                <input
                  value={tagFilterQuery}
                  onChange={(e) => setTagFilterQuery(e.target.value)}
                  placeholder="Filter tags…"
                  className="min-w-0 flex-1 bg-transparent outline-none"
                />
                {tagFilterQuery && (
                  <button type="button" onClick={() => setTagFilterQuery('')} className="text-[var(--mote-muted)] cursor-pointer">
                    <X className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
            )}
          </div>

          {allTags.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-20 text-center">
              <Hash className="h-7 w-7 text-[var(--mote-muted)]" />
              <p className="mt-3 text-[15px] font-semibold text-[var(--mote-fg)]">
                {tagFilterQuery ? 'No matching tags' : 'No tags yet'}
              </p>
              <p className="mt-1 text-[13.5px] text-[var(--mote-muted)]">
                {tagFilterQuery
                  ? 'Try a different keyword or clear the filter.'
                  : 'Add #tags inside any note to connect ideas across folders.'}
              </p>
              <div className="mt-4">
                {tagFilterQuery ? (
                  <button
                    type="button"
                    onClick={() => setTagFilterQuery('')}
                    className="inline-flex h-[32px] items-center rounded-[10px] border border-[var(--mote-border-strong)] bg-white/75 px-3.5 text-[13px] font-medium text-[var(--mote-fg)] hover:bg-white dark:bg-white/10 cursor-pointer"
                  >
                    Clear filter
                  </button>
                ) : (
                  <button
                    type="button"
                    onClick={() => void createAndOpenNote()}
                    className="inline-flex h-[32px] items-center gap-1.5 rounded-[10px] bg-[#171717] px-3.5 text-[13px] font-medium text-[#fafafa] hover:opacity-90 dark:bg-[#e5e5e5] dark:text-[#171717] cursor-pointer"
                  >
                    New Note
                  </button>
                )}
              </div>
            </div>
          ) : (
            <div className="flex flex-wrap gap-2">
              {allTags.map((t) => (
                <div
                  key={t.id}
                  className="mote-card mote-pressable group inline-flex h-[36px] items-center gap-1.5 rounded-full pr-[8px] pl-[12px] text-[13.5px] hover:-translate-y-[1px]"
                >
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'home', tag: t.label })}
                    className="inline-flex items-center gap-1.5 font-medium text-[var(--mote-fg)] cursor-pointer"
                  >
                    <Hash className={`h-[13.5px] w-[13.5px] shrink-0 rounded-full ${tagColorClass(t.label).split(' ').find((c) => c.startsWith('text-')) || 'text-[var(--mote-accent)]'}`} />
                    <span>{t.label}</span>
                    <span className="rounded-full bg-[var(--mote-surface-subtle)] px-[6px] py-[1px] text-[11px] tabular-nums text-[var(--mote-muted)]">
                      {t.count}
                    </span>
                  </button>
                  <button
                    type="button"
                    title={`Delete tag #${t.label}`}
                    onClick={async () => {
                      await api.deleteTag(t.label);
                      await refreshWorkspace();
                      pushToast({ kind: 'success', message: `Deleted tag #${t.label}` });
                    }}
                    className="inline-flex h-[20px] w-[20px] items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-red-500/12 hover:text-[var(--mote-danger)] cursor-pointer"
                  >
                    <Trash2 className="h-[11px] w-[11px]" />
                  </button>
                </div>
              ))}
            </div>
          )}
        </div>
      ) : (
        <div className="mx-auto max-w-[1120px] [container-type:inline-size]">
          {/* Fallback compact header only inside Split View */}
          {!useGlobalTopbar && (
            <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                {currentFolder && (
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'home', folderId: currentFolder.parent_id ?? null })}
                    className="rounded-full border border-[var(--mote-border)] px-2.5 py-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    ← Back
                  </button>
                )}
                <h1 className="text-xl font-bold tracking-tight">
                  {tag ? `#${tag}` : filter === 'favorites' ? 'Favorites' : currentFolder ? currentFolder.name : 'Workspace'}
                </h1>
              </div>
              {browseRightControls}
            </div>
          )}

          {/* Inline Tag Rename Prompt (single unified focused surface) */}
          {renamingTag && (() => {
            const commitTagRename = async () => {
              const nextTag = renamingTag.draft.trim();
              const fromTag = renamingTag.from;
              if (!nextTag) return;
              setRenamingTag(null);
              if (nextTag !== fromTag) {
                const affected = (workspace?.notes || []).filter(
                  (n) => !n.deleted_at && (n.tags || []).includes(fromTag),
                );
                await Promise.all(
                  affected.map((n) => {
                    const nextTags = Array.from(
                      new Set((n.tags || []).map((t) => (t === fromTag ? nextTag : t))),
                    );
                    return api.updateNote(n.id, { tags: nextTags });
                  }),
                );
                await refreshWorkspace();
                navigate({ kind: 'home', tag: nextTag });
              }
            };
            return (
              <div className="mote-card mote-focus-card mote-pop-in mb-4 flex items-center gap-2 rounded-[16px] px-3.5 py-2 text-[13px]">
                <Hash className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" />
                <input
                  autoFocus
                  value={renamingTag.draft}
                  onChange={(e) => setRenamingTag({ ...renamingTag, draft: e.target.value })}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && renamingTag.draft.trim()) {
                      e.preventDefault();
                      void commitTagRename();
                    } else if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      setRenamingTag(null);
                    }
                  }}
                  placeholder="Tag name…"
                  className="min-w-0 flex-1 bg-transparent text-[13.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/60"
                />
                <div className="flex shrink-0 items-center gap-1">
                  <button
                    type="button"
                    title="Cancel rename (Esc)"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => setRenamingTag(null)}
                    className="inline-flex h-[24px] items-center rounded-full px-2.5 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    Cancel
                  </button>
                  <button
                    type="button"
                    title="Rename tag (↵)"
                    disabled={!renamingTag.draft.trim()}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => void commitTagRename()}
                    className="inline-flex h-[24px] items-center rounded-full bg-[var(--mote-accent)] px-2.5 text-[11.5px] font-medium text-white hover:opacity-92 disabled:opacity-40 cursor-pointer"
                  >
                    Rename
                  </button>
                </div>
              </div>
            );
          })()}

          {/* Pinned Home Note Card */}
          {homeNote && (
            <div
              onClick={() => navigate({ kind: 'note', noteId: homeNote.id })}
              className="mote-card mote-card-interactive mb-6 flex cursor-pointer items-center justify-between gap-3 rounded-[18px] px-4 py-3"
            >
              <div className="flex min-w-0 items-center gap-3">
                <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[10px] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
                  <Home className="h-4 w-4" />
                </div>
                <div className="min-w-0">
                  <div className="text-[11px] font-medium text-[var(--mote-accent)]">Home page</div>
                  <div className="truncate text-[14px] font-semibold text-[var(--mote-fg)]">{homeNote.title || 'Untitled'}</div>
                </div>
              </div>
              <span className="shrink-0 text-[12px] font-medium text-[var(--mote-accent)]">Open note</span>
            </div>
          )}

          {/* Inline zero-persistence folder draft (single unified focused surface) */}
          {creatingFolder && (
            <div className="mote-card mote-focus-card mote-pop-in mb-4 flex items-center gap-2 rounded-[16px] px-3.5 py-2">
              <Folder className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" />
              <input
                autoFocus
                value={folderDraft}
                onChange={(e) => setFolderDraft(e.target.value)}
                onBlur={() => void commitFolder()}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    void commitFolder();
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    e.stopPropagation();
                    setCreatingFolder(false);
                    setFolderDraft('');
                  }
                }}
                placeholder="Folder name…"
                className="min-w-0 flex-1 bg-transparent text-[13.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/60"
              />
              <div className="flex shrink-0 items-center gap-1">
                <button
                  type="button"
                  title="Cancel (Esc)"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => {
                    setCreatingFolder(false);
                    setFolderDraft('');
                  }}
                  className="inline-flex h-[24px] items-center rounded-full px-2.5 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  title="Create folder (↵)"
                  disabled={!folderDraft.trim()}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => void commitFolder()}
                  className="inline-flex h-[24px] items-center rounded-full bg-[var(--mote-accent)] px-2.5 text-[11.5px] font-medium text-white hover:opacity-92 disabled:opacity-40 cursor-pointer"
                >
                  Create
                </button>
              </div>
            </div>
          )}

          {/* Frameless Empty States directly over Tahoe Aurora (1:1 main/home_view.go) */}
          {totalBrowseItems === 0 ? (
            <div className="flex flex-col items-center justify-center px-6 py-20 text-center">
              {filter === 'favorites' ? (
                <>
                  <Star className="h-8 w-8 text-[var(--mote-muted)]/60" />
                  <p className="mt-3 text-[16px] font-semibold text-[var(--mote-fg)]">No favorites yet</p>
                  <p className="mt-1.5 max-w-md text-[14px] text-[var(--mote-muted)]">
                    Add notes or canvases to Favorites to keep important work handy here.
                  </p>
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'home' })}
                    className="mt-4 inline-flex h-[32px] items-center rounded-[10px] border border-[var(--mote-border-strong)] bg-white/55 px-3.5 text-[13px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:bg-white/10 dark:hover:bg-white/15 cursor-pointer"
                  >
                    View all
                  </button>
                </>
              ) : tag ? (
                <>
                  <Hash className="h-8 w-8 text-[var(--mote-muted)]/60" />
                  <p className="mt-3 text-[16px] font-semibold text-[var(--mote-fg)]">No notes tagged #{tag}</p>
                  <p className="mt-1.5 text-[14px] text-[var(--mote-muted)]">
                    Create a note or add #{tag} inside any document to see it here.
                  </p>
                  <div className="mt-4 flex items-center gap-2.5">
                    <button
                      type="button"
                      onClick={() => void createAndOpenNote({ folderId })}
                      className="inline-flex h-[32px] items-center gap-1.5 rounded-[10px] bg-[#171717] px-3.5 text-[13px] font-medium text-white hover:opacity-90 dark:bg-[#e5e5e5] dark:text-[#0a0a0a] cursor-pointer"
                    >
                      New Note
                    </button>
                    <button
                      type="button"
                      onClick={() => navigate({ kind: 'home' })}
                      className="inline-flex h-[32px] items-center rounded-[10px] border border-[var(--mote-border-strong)] bg-white/55 px-3.5 text-[13px] font-medium text-[var(--mote-fg)] dark:bg-white/10 cursor-pointer"
                    >
                      Back to Workspace
                    </button>
                  </div>
                </>
              ) : (
                <>
                  {currentFolder ? (
                    <FolderOpen className="h-8 w-8 text-[var(--mote-muted)]/60" />
                  ) : (
                    <FileText className="h-8 w-8 text-[var(--mote-muted)]/60" />
                  )}
                  <p className="mt-3 text-[16px] font-semibold text-[var(--mote-fg)]">
                    {currentFolder ? 'Folder is empty' : 'No documents yet'}
                  </p>
                  <p className="mt-1.5 max-w-md text-[14px] text-[var(--mote-muted)]">
                    {currentFolder
                      ? 'Create a note, canvas, subfolder, or collection here, or drag existing items in.'
                      : 'Create a note, canvas, folder, or collection to structure your workspace.'}
                  </p>
                  <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
                    <button
                      type="button"
                      onClick={() => void createAndOpenNote({ folderId })}
                      className="mote-glass-pill mote-pressable inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[12.5px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
                    >
                      <FilePlus className="h-3.5 w-3.5 text-blue-500 dark:text-blue-400" />
                      <span>Note</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => void createAndOpenWhiteboard({ folderId })}
                      className="mote-glass-pill mote-pressable inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[12.5px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
                    >
                      <Shapes className="h-3.5 w-3.5 text-violet-500 dark:text-violet-400" />
                      <span>Canvas</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => setCreatingFolder(true)}
                      className="mote-glass-pill mote-pressable inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[12.5px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
                    >
                      <FolderPlus className="h-3.5 w-3.5 text-amber-500 dark:text-amber-400" />
                      <span>Folder</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => void createAndOpenCollection({ folderId })}
                      className="mote-glass-pill mote-pressable inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[12.5px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
                    >
                      <Layers className="h-3.5 w-3.5 text-emerald-500 dark:text-emerald-400" />
                      <span>Collection</span>
                    </button>
                  </div>
                </>
              )}
            </div>
          ) : viewMode === 'list' ? (
            /* Frameless Transparent List View directly on Aurora (1:1 backup/mygo-0.1.1/home_view.go: Name | Updated | Created | Actions) */
            <div key={`list:${folderId || ''}:${tag || ''}:${filter}`} className="mote-view-in">
              <div className="flex h-[34px] items-center gap-3 border-b-[0.5px] border-[var(--mote-border)] px-[12px] text-[12px] text-[var(--mote-muted)]">
                <div className="flex min-w-0 flex-[3] items-center gap-2.5">
                  {batchMode && (
                    <Checkbox
                      aria-label="Select all visible items"
                      checked={totalBrowseItems > 0 && selectedKeys.size === totalBrowseItems}
                      indeterminate={selectedKeys.size > 0 && selectedKeys.size < totalBrowseItems}
                      onChange={(e) => {
                        if (e.target.checked) selectAllVisible();
                        else setSelectedKeys(new Set());
                      }}
                    />
                  )}
                  <button
                    type="button"
                    onClick={() => chooseSortField('title')}
                    className={`min-w-0 flex-1 text-left hover:text-[var(--mote-fg)] cursor-pointer ${
                      sortField === 'title' ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium'
                    }`}
                  >
                    Name {sortField === 'title' ? (sortDir === 'asc' ? '↑' : '↓') : ''}
                  </button>
                </div>
                <button
                  type="button"
                  onClick={() => chooseSortField('updated')}
                  className={`w-[156px] shrink-0 text-left hover:text-[var(--mote-fg)] cursor-pointer ${
                    sortField === 'updated' ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium'
                  }`}
                >
                  Updated {sortField === 'updated' ? (sortDir === 'asc' ? '↑' : '↓') : ''}
                </button>
                <button
                  type="button"
                  onClick={() => chooseSortField('created')}
                  className={`hidden w-[156px] shrink-0 text-left hover:text-[var(--mote-fg)] sm:block cursor-pointer ${
                    sortField === 'created' ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium'
                  }`}
                >
                  Created {sortField === 'created' ? (sortDir === 'asc' ? '↑' : '↓') : ''}
                </button>
                <div className="w-[60px] shrink-0" />
              </div>

              <div>
                {subfolders.map((f) => {
                  const stats = folderItemStats(f.id);
                  const bKey: BatchItemKey = `folder:${f.id}`;
                  const checked = selectedKeys.has(bKey);
                  return (
                    <div
                      key={f.id}
                      onClick={() => (batchMode ? toggleSelectKey(bKey) : navigate({ kind: 'home', folderId: f.id }))}
                      className={`group flex h-[40px] cursor-pointer items-center gap-3 rounded-[8px] border-t-[0.5px] border-[var(--mote-border)] px-[12px] transition-colors ${
                        checked ? 'bg-[var(--mote-accent-soft)]/55' : 'hover:bg-[var(--mote-wash-hover)]'
                      }`}
                    >
                      <div className="flex min-w-0 flex-[3] items-center gap-2.5">
                        {batchMode && <Checkbox checked={checked} onChange={() => toggleSelectKey(bKey)} onClick={(e) => e.stopPropagation()} />}
                        <Folder className="h-[18px] w-[18px] shrink-0 text-[var(--mote-fg)] opacity-80" />
                        {renamingItem?.kind === 'folder' && renamingItem.id === f.id ? (
                          <InlineCardRenameInput
                            value={renamingItem.draft}
                            onChange={(draft) => setRenamingItem({ ...renamingItem, draft })}
                            onCommit={() => void commitRenameItem()}
                            onCancel={() => setRenamingItem(null)}
                            className="mote-inline-input min-w-0 flex-1 rounded-[6px] px-1.5 -mx-1.5 text-[14px] font-medium leading-[20px] text-[var(--mote-fg)]"
                          />
                        ) : (
                          <span className="truncate text-[14px] font-medium text-[var(--mote-fg)]">{f.name}</span>
                        )}
                        <span className="shrink-0 text-[12px] text-[var(--mote-muted)]">
                          {stats.total} {stats.total === 1 ? 'item' : 'items'}
                        </span>
                      </div>
                      <span className="w-[156px] shrink-0 text-[12.5px] text-[var(--mote-muted)]">
                        {formatRelativeTime(f.updated_at || f.created_at)}
                      </span>
                      <span className="hidden w-[156px] shrink-0 text-[12.5px] text-[var(--mote-muted)] sm:block">
                        {formatRelativeTime(f.created_at)}
                      </span>
                      <div className="flex w-[60px] shrink-0 items-center justify-end gap-1">
                        <button
                          type="button"
                          onClick={(e) => openCardMenuAt(e, { kind: 'folder', id: f.id, label: f.name })}
                          className="inline-flex h-[28px] w-[28px] items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer"
                        >
                          <MoreHorizontal className="h-4 w-4" />
                        </button>
                      </div>
                    </div>
                  );
                })}

                {visibleItems.map((it) => {
                  const bKey: BatchItemKey = `${it.kind}:${it.id}`;
                  const checked = selectedKeys.has(bKey);
                  const pinned = it.kind === 'note' ? Boolean(it.data.pinned) : it.kind === 'board' ? Boolean(it.data.pinned) : false;
                  const colRecCount = it.kind === 'col' ? (recordsByColId.get(it.id) || EMPTY_COL_RECORDS).length : 0;
                  return (
                    <div
                      key={bKey}
                      onMouseEnter={() => {
                        if (it.kind === 'note') {
                          preloadRouteChunk('note');
                          scheduleHoverPrefetch(() => void prefetchNote(it.id));
                        } else if (it.kind === 'board') {
                          preloadRouteChunk('whiteboard');
                          scheduleHoverPrefetch(() => void prefetchWhiteboard(api, it.id));
                        } else {
                          preloadRouteChunk('collection');
                        }
                      }}
                      onMouseLeave={cancelHoverPrefetch}
                      onClick={(e) => {
                        if (batchMode) return toggleSelectKey(bKey);
                        if (it.kind === 'col') navigate({ kind: 'collection', collectionId: it.id }, { split: e.metaKey || e.ctrlKey });
                        else if (it.kind === 'board') navigate({ kind: 'whiteboard', whiteboardId: it.id }, { split: e.metaKey || e.ctrlKey });
                        else navigate({ kind: 'note', noteId: it.id }, { split: e.metaKey || e.ctrlKey });
                      }}
                      className={`group flex h-[40px] cursor-pointer items-center gap-3 rounded-[8px] border-t-[0.5px] border-[var(--mote-border)] px-[12px] transition-colors ${
                        checked ? 'bg-[var(--mote-accent-soft)]/55' : 'hover:bg-[var(--mote-wash-hover)]'
                      }`}
                    >
                      <div className="flex min-w-0 flex-[3] items-center gap-2.5">
                        {batchMode && <Checkbox checked={checked} onChange={() => toggleSelectKey(bKey)} onClick={(e) => e.stopPropagation()} />}
                        {it.kind === 'col' ? (
                          <Layers className="h-[18px] w-[18px] shrink-0 text-[var(--mote-accent)]" />
                        ) : it.kind === 'board' ? (
                          <Shapes className="h-[18px] w-[18px] shrink-0 text-[var(--mote-muted)]" />
                        ) : (
                          <FileText className="h-[18px] w-[18px] shrink-0 text-[var(--mote-muted)]" />
                        )}
                        {renamingItem?.kind === it.kind && renamingItem.id === it.id ? (
                          <InlineCardRenameInput
                            value={renamingItem.draft}
                            onChange={(draft) => setRenamingItem({ ...renamingItem, draft })}
                            onCommit={() => void commitRenameItem()}
                            onCancel={() => setRenamingItem(null)}
                            className="mote-inline-input min-w-0 flex-1 rounded-[6px] px-1.5 -mx-1.5 text-[14px] font-medium leading-[20px] text-[var(--mote-fg)]"
                          />
                        ) : (
                          <span className="truncate text-[14px] font-medium text-[var(--mote-fg)]">{it.title}</span>
                        )}
                        {it.kind === 'col' && (
                          <span className="shrink-0 text-[12px] text-[var(--mote-muted)]">
                            {colRecCount} {colRecCount === 1 ? 'record' : 'records'}
                          </span>
                        )}
                        {it.kind === 'note' &&
                          (it.data.tags || []).slice(0, 2).map((t) => (
                            <button
                              key={t}
                              type="button"
                              onClick={(e) => {
                                e.stopPropagation();
                                navigate({ kind: 'home', tag: t });
                              }}
                              className={`shrink-0 rounded-full px-2 py-0.5 text-[10.5px] font-medium cursor-pointer ${tagColorClass(t)} border-0`}
                            >
                              #{t}
                            </button>
                          ))}
                      </div>
                      <span className="w-[156px] shrink-0 text-[12.5px] text-[var(--mote-muted)]">
                        {formatRelativeTime(it.updatedAt)}
                      </span>
                      <span className="hidden w-[156px] shrink-0 text-[12.5px] text-[var(--mote-muted)] sm:block">
                        {formatRelativeTime(it.createdAt)}
                      </span>
                      <div className="flex w-[60px] shrink-0 items-center justify-end gap-1">
                        {(it.kind === 'note' || it.kind === 'board') && (
                          <button
                            type="button"
                            title={pinned ? 'Unfavorite' : 'Favorite'}
                            onClick={async (e) => {
                              e.stopPropagation();
                              if (it.kind === 'note') await api.updateNote(it.id, { pinned: !pinned });
                              else await api.updateWhiteboard(it.id, { pinned: !pinned });
                              await refreshWorkspace();
                            }}
                            className={`inline-flex h-[24px] w-[24px] items-center justify-center rounded-full transition-opacity cursor-pointer ${
                              pinned
                                ? 'text-amber-500 opacity-100'
                                : 'text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-amber-500'
                            }`}
                          >
                            <Star
                              key={pinned ? 'starred' : 'unstarred'}
                              className={`h-3.5 w-3.5 ${pinned ? 'mote-icon-pop' : ''}`}
                              fill={pinned ? 'currentColor' : 'none'}
                            />
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={(e) => openCardMenuAt(e, { kind: it.kind, id: it.id, label: it.title, pinned })}
                          className="inline-flex h-[28px] w-[28px] items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer"
                        >
                          <MoreHorizontal className="h-4 w-4" />
                        </button>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          ) : (
            /* Exact 1:1 Craft 5:6 Gallery Grid with Container-Width Responsive Breakpoints (>=820:4, >=580:3, >=360:2, <360:1) */
            <div
              key={`grid:${folderId || ''}:${tag || ''}:${filter}`}
              className="mote-view-in grid grid-cols-1 gap-[20px] @[360px]:grid-cols-2 @[580px]:grid-cols-3 @[820px]:grid-cols-4"
            >
              {/* 1. 6-Tone Deterministic Pastel Liquid Glass Folder Pockets (1:1 backup/mygo-0.1.1 folder_card.go) */}
              {subfolders.map((f) => {
                const bKey: BatchItemKey = `folder:${f.id}`;
                const st = folderItemStats(f.id);
                return (
                  <HomeFolderCard
                    key={f.id}
                    folder={f}
                    stats={st}
                    isDark={isDark}
                    batchMode={batchMode}
                    checked={selectedKeys.has(bKey)}
                    renamingDraft={renamingItem?.kind === 'folder' && renamingItem.id === f.id ? renamingItem.draft : null}
                    frontNotePreview={st.previewNoteId ? notePreviews[st.previewNoteId] : undefined}
                    blobUrl={blobUrl}
                    onClick={() => (batchMode ? toggleSelectKey(bKey) : navigate({ kind: 'home', folderId: f.id }))}
                    onToggleSelect={() => toggleSelectKey(bKey)}
                    onRenameChange={(draft) => setRenamingItem((prev) => (prev ? { ...prev, draft } : null))}
                    onRenameCommit={() => void commitRenameItem()}
                    onRenameCancel={() => setRenamingItem(null)}
                    onOpenMenu={openCardMenuAt}
                  />
                );
              })}

              {/* 2. Interleaved Collections, Canvases & Notes (all 5:6 aspect ratio) */}
              {visibleItems.map((it) => {
                const bKey: BatchItemKey = `${it.kind}:${it.id}`;
                const checked = selectedKeys.has(bKey);
                const renamingDraft = renamingItem?.kind === it.kind && renamingItem.id === it.id ? renamingItem.draft : null;

                if (it.kind === 'col') {
                  const c = it.data;
                  return (
                    <HomeCollectionCard
                      key={bKey}
                      collection={c}
                      records={recordsByColId.get(c.id) || EMPTY_COL_RECORDS}
                      properties={propsByColId.get(c.id) || EMPTY_COL_PROPS}
                      propValByNote={propValByNote}
                      isDark={isDark}
                      batchMode={batchMode}
                      checked={checked}
                      renamingDraft={renamingDraft}
                      onClick={(e) =>
                        batchMode
                          ? toggleSelectKey(bKey)
                          : navigate({ kind: 'collection', collectionId: c.id }, { split: e.metaKey || e.ctrlKey })
                      }
                      onToggleSelect={() => toggleSelectKey(bKey)}
                      onRenameChange={(draft) => setRenamingItem((prev) => (prev ? { ...prev, draft } : null))}
                      onRenameCommit={() => void commitRenameItem()}
                      onRenameCancel={() => setRenamingItem(null)}
                      onOpenMenu={openCardMenuAt}
                    />
                  );
                }

                if (it.kind === 'board') {
                  const w = it.data;
                  return (
                    <HomeCanvasCard
                      key={bKey}
                      whiteboard={w}
                      isDark={isDark}
                      batchMode={batchMode}
                      checked={checked}
                      renamingDraft={renamingDraft}
                      onHover={() => {
                        preloadRouteChunk('whiteboard');
                        scheduleHoverPrefetch(() => void prefetchWhiteboard(api, w.id));
                      }}
                      onHoverEnd={cancelHoverPrefetch}
                      onClick={(e) =>
                        batchMode
                          ? toggleSelectKey(bKey)
                          : navigate({ kind: 'whiteboard', whiteboardId: w.id }, { split: e.metaKey || e.ctrlKey })
                      }
                      onToggleSelect={() => toggleSelectKey(bKey)}
                      onRenameChange={(draft) => setRenamingItem((prev) => (prev ? { ...prev, draft } : null))}
                      onRenameCommit={() => void commitRenameItem()}
                      onRenameCancel={() => setRenamingItem(null)}
                      onOpenMenu={openCardMenuAt}
                    />
                  );
                }

                const n = it.data;
                return (
                  <HomeNoteCard
                    key={bKey}
                    note={n}
                    preview={notePreviews[n.id]}
                    activeTag={tag}
                    folderName={n.folder_id ? folderNameById.get(n.folder_id) || '' : ''}
                    isDark={isDark}
                    batchMode={batchMode}
                    checked={checked}
                    renamingDraft={renamingDraft}
                    blobUrl={blobUrl}
                    onHover={() => {
                      preloadRouteChunk('note');
                      scheduleHoverPrefetch(() => void prefetchNote(n.id));
                    }}
                    onHoverEnd={cancelHoverPrefetch}
                    onClick={(e) => {
                      if (batchMode) toggleSelectKey(bKey);
                      else navigate({ kind: 'note', noteId: n.id }, { split: e.metaKey || e.ctrlKey });
                    }}
                    onToggleSelect={() => toggleSelectKey(bKey)}
                    onRenameChange={(draft) => setRenamingItem((prev) => (prev ? { ...prev, draft } : null))}
                    onRenameCommit={() => void commitRenameItem()}
                    onRenameCancel={() => setRenamingItem(null)}
                    onOpenMenu={openCardMenuAt}
                    onSelectTag={(t) => navigate({ kind: 'home', tag: t })}
                  />
                );
              })}
            </div>
          )}
          {hasMoreItems && <div ref={loadMoreSentinelRef} aria-hidden className="h-1 w-full" />}
        </div>
      )}

      {/* Floating Bottom-Center Batch Select Glass Bar with smooth enter & exit */}
      {createPortal(
        <AnimatedOverlay
          open={batchMode}
          variant="pop-up"
          className="mote-glass-popover fixed bottom-[20px] left-1/2 z-[60] flex -translate-x-1/2 items-center gap-2 rounded-full px-3.5 py-1.5 text-[12.5px]"
        >
          <span className="font-semibold tabular-nums text-[var(--mote-fg)]">{selectedKeys.size} selected</span>
          <div className="h-3.5 w-px bg-[var(--mote-border)]" />
          <button
            type="button"
            disabled={selectedKeys.size === 0}
            onClick={() => void handleBatchFavorite()}
            className="inline-flex h-[28px] items-center gap-1 rounded-full px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-35 cursor-pointer"
          >
            <Star className="h-3.5 w-3.5" /> Add to Favorites
          </button>
          <button
            type="button"
            disabled={selectedKeys.size === 0}
            onClick={() => setMoveModal({ items: parseBatchKeys(), title: `Move ${selectedKeys.size} item(s)` })}
            className="inline-flex h-[28px] items-center gap-1 rounded-full px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-35 cursor-pointer"
          >
            <FolderInput className="h-3.5 w-3.5" /> Move
          </button>
          <button
            type="button"
            disabled={selectedKeys.size === 0}
            onClick={() => void handleBatchHide()}
            className="inline-flex h-[28px] items-center gap-1 rounded-full px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-35 cursor-pointer"
          >
            <EyeOff className="h-3.5 w-3.5" /> Hide
          </button>
          <button
            type="button"
            disabled={selectedKeys.size === 0}
            onClick={() => void handleBatchDelete()}
            className="inline-flex h-[28px] items-center gap-1 rounded-full px-2.5 font-medium text-[var(--mote-danger)] hover:bg-red-500/12 disabled:opacity-35 cursor-pointer"
          >
            <Trash2 className="h-3.5 w-3.5" /> Move to Trash
          </button>
          <div className="h-3.5 w-px bg-[var(--mote-border)]" />
          <button
            type="button"
            onClick={selectAllVisible}
            className="inline-flex h-[28px] items-center rounded-full px-2 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            Select all
          </button>
          <button
            type="button"
            onClick={() => {
              setSelectedKeys(new Set());
              setBatchMode(false);
            }}
            className="inline-flex h-[28px] items-center rounded-full border border-[var(--mote-border-strong)] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
          >
            Cancel
          </button>
        </AnimatedOverlay>,
        document.body,
      )}

      {/* Anchored Card ⋯ Overflow Popover (w=224px, r=18px, with inline Rename — 1:1 main) */}
      {cardMenu &&
        createPortal(
          <div
            ref={menuRef}
            style={{ left: cardMenu.x, top: cardMenu.y }}
            className="mote-glass-popover mote-pop-in fixed z-[65] w-[224px] rounded-[18px] p-1.5 text-[12.5px]"
          >
            <button
              type="button"
              onClick={() => {
                setRenamingItem({ kind: cardMenu.kind, id: cardMenu.id, draft: cardMenu.label });
                setCardMenu(null);
              }}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Pencil className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Rename
            </button>
            {(cardMenu.kind === 'note' || cardMenu.kind === 'board') && (
              <button
                type="button"
                onClick={async () => {
                  const { kind, id, pinned } = cardMenu;
                  setCardMenu(null);
                  if (kind === 'note') await api.updateNote(id, { pinned: !pinned });
                  else await api.updateWhiteboard(id, { pinned: !pinned });
                  await refreshWorkspace();
                }}
                className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <Star className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                {cardMenu.pinned ? 'Remove from Favorites' : 'Add to Favorites'}
              </button>
            )}
            {cardMenu.kind === 'note' && (
              <>
                <button
                  type="button"
                  onClick={async () => {
                    const id = cardMenu.id;
                    setCardMenu(null);
                    const full = await api.getNote(id);
                    const dup = await api.createNote({
                      title: `${full.title || 'Untitled'} (Copy)`,
                      folder_id: full.folder_id ?? null,
                      content_json: full.content_json ?? undefined,
                      tags: full.tags || [],
                    });
                    await refreshWorkspace();
                    navigate({ kind: 'note', noteId: dup.id });
                  }}
                  className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Duplicate
                </button>
                <button
                  type="button"
                  onClick={() => {
                    const id = cardMenu.id;
                    setCardMenu(null);
                    void window.moteDesktop?.pinNote(id);
                  }}
                  className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <Pin className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Float in Window
                </button>
                <button
                  type="button"
                  onClick={() => {
                    const id = cardMenu.id;
                    setCardMenu(null);
                    const isHome = prefs.home_note_id === id;
                    void updatePrefs({ home_note_id: isHome ? '' : id });
                    pushToast({ kind: 'success', message: isHome ? 'Removed as Home Note' : 'Set as Home Note' });
                  }}
                  className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <Home className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  {prefs.home_note_id === cardMenu.id ? 'Remove from Home' : 'Set as Home Note'}
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => {
                setMoveModal({ items: [{ kind: cardMenu.kind, id: cardMenu.id }], title: `Move "${cardMenu.label}"` });
                setCardMenu(null);
              }}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to…
            </button>
            <button
              type="button"
              onClick={async () => {
                const { kind, id, label } = cardMenu;
                setCardMenu(null);
                await setWorkspaceEntityHidden(api, toEntityKind(kind), id, true);
                await refreshWorkspace();
                pushToast({
                  kind: 'undo',
                  message: `Moved "${label}" to Hidden`,
                  onUndo: async () => {
                    await setWorkspaceEntityHidden(api, toEntityKind(kind), id, false);
                    await refreshWorkspace();
                  },
                });
              }}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <EyeOff className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Hide
            </button>
            <div className="my-1 border-t border-[var(--mote-border)]" />
            <button
              type="button"
              onClick={async () => {
                const { kind, id, label } = cardMenu;
                setCardMenu(null);
                await deleteWorkspaceEntity(api, toEntityKind(kind), id);
                await refreshWorkspace();
                pushToast({
                  kind: 'undo',
                  message: `Moved "${label}" to Trash`,
                  onUndo: async () => {
                    await restoreWorkspaceEntity(api, toEntityKind(kind), id);
                    await refreshWorkspace();
                  },
                });
              }}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-danger)] hover:bg-red-500/10 cursor-pointer"
            >
              <Trash2 className="h-3.5 w-3.5" /> Move to Trash
            </button>
          </div>,
          document.body,
        )}

      {moveModal && (
        <MoveToFolderModal
          title={moveModal.title}
          excludeFolderId={moveModal.items.length === 1 && moveModal.items[0].kind === 'folder' ? moveModal.items[0].id : undefined}
          onSelectFolder={(fid) => handleMoveItems(moveModal.items, fid)}
          onClose={() => setMoveModal(null)}
        />
      )}
    </div>
  );
}

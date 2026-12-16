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
import { folderToneForID, formatHumanDate, formatRelativeTime, tagColorClass, unwrapPropValue } from '../utils/format';
import { adaptSvgForDarkMode } from './whiteboard/canvasEngine';
import { MoveToFolderModal } from '../components/MoveToFolderModal';
import { QuickCreateMenu } from '../components/QuickCreateMenu';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { Checkbox } from '../components/Checkbox';
import { SegmentedGlassPill } from '../components/SegmentedGlassPill';
import { MiniNotePreview, useNotePreviews, type PreviewTarget } from '../components/MiniNotePreview';
import { parsePropertyConfig, resolveOption, resolveOptionDotClass } from './collections/collectionQuery';
import { SYS_COLLECTION_MEMORY_ID, SYS_FOLDER_INBOX_ID, SYS_FOLDER_SKILLS_ID } from '../types/mote';
import type { Database, NotePropertyValue, NoteSummary, WhiteboardSummary } from '../types/mote';

type BatchItemKey = `note:${string}` | `board:${string}` | `col:${string}` | `folder:${string}`;
type SortField = 'updated' | 'created' | 'title';
type SortDir = 'desc' | 'asc';

type UnifiedGalleryItem =
  | { kind: 'col'; id: string; title: string; updatedAt: number; createdAt: number; data: Database }
  | { kind: 'board'; id: string; title: string; updatedAt: number; createdAt: number; data: WhiteboardSummary }
  | { kind: 'note'; id: string; title: string; updatedAt: number; createdAt: number; data: NoteSummary };

interface CardMenuState {
  kind: 'note' | 'board' | 'col' | 'folder';
  id: string;
  label: string;
  pinned?: boolean;
  x: number;
  y: number;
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
  const [renamingItem, setRenamingItem] = useState<{ kind: 'note' | 'board' | 'col' | 'folder'; id: string; draft: string } | null>(null);
  const [cardMenu, setCardMenu] = useState<CardMenuState | null>(null);
  const [moveModal, setMoveModal] = useState<{ items: Array<{ kind: 'note' | 'board' | 'col' | 'folder'; id: string }>; title: string } | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const sortRef = useRef<HTMLDivElement | null>(null);
  const createRef = useRef<HTMLDivElement | null>(null);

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

  const skillSubtreeIds = useMemo(() => {
    const set = new Set<string>([SYS_FOLDER_SKILLS_ID]);
    let grew = true;
    const rawFolders = workspace?.folders || [];
    while (grew) {
      grew = false;
      for (const f of rawFolders) {
        if (f.parent_id && set.has(f.parent_id) && !set.has(f.id)) {
          set.add(f.id);
          grew = true;
        }
      }
    }
    return set;
  }, [workspace?.folders]);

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

  const folderStatsById = useMemo(() => {
    type FolderPreviewStats = {
      total: number;
      countLabel: string;
      hasFolders: boolean;
      hasCols: boolean;
      hasBoards: boolean;
      sheetCount: number;
      previewKind: 'note' | 'col' | 'board' | 'subfolders' | 'empty';
      previewTitle: string;
      previewExcerpt: string;
      previewNoteId: string | null;
      previewNoteUpdatedAt: number;
      previewColRows: string[];
      previewBoardSvg: string;
      previewSubfolders: Array<{ name: string; count: number }>;
    };
    const out = new Map<string, FolderPreviewStats>();
    const allNotes = (workspace?.notes || []).filter((n) => !n.deleted_at && !n.effective_hidden && !n.database_id);
    const allColNotes = (workspace?.notes || []).filter((n) => !n.deleted_at && Boolean(n.database_id));
    const allBoards = (workspace?.whiteboards || []).filter((w) => !w.deleted_at && !w.is_embedded && !w.hidden_at);
    const allCols = (workspace?.databases || []).filter((d) => !d.deleted_at && !d.hidden_at);
    const allFolders = (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden);

    const collectSubtreeIds = (rootId: string): Set<string> => {
      const set = new Set<string>([rootId]);
      let grew = true;
      while (grew) {
        grew = false;
        for (const cf of allFolders) {
          if (cf.parent_id && set.has(cf.parent_id) && !set.has(cf.id)) {
            set.add(cf.id);
            grew = true;
          }
        }
      }
      return set;
    };

    const countDocsRecursive = (rootId: string): number => {
      const ids = collectSubtreeIds(rootId);
      let c = 0;
      for (const n of allNotes) if (n.folder_id && ids.has(n.folder_id)) c++;
      for (const b of allBoards) if (b.folder_id && ids.has(b.folder_id)) c++;
      for (const d of allCols) if (d.folder_id && ids.has(d.folder_id)) c++;
      return c;
    };

    for (const f of subfolders) {
      const fid = f.id;
      const subtreeIds = collectSubtreeIds(fid);
      const subNotes = allNotes.filter((n) => n.folder_id && subtreeIds.has(n.folder_id));
      const subBoards = allBoards.filter((w) => w.folder_id && subtreeIds.has(w.folder_id));
      const subCols = allCols.filter((d) => d.folder_id && subtreeIds.has(d.folder_id));
      const directFolders = allFolders.filter((cf) => cf.parent_id === fid);

      const docTotal = subNotes.length + subBoards.length + subCols.length;
      const total = docTotal > 0 ? docTotal : directFolders.length;
      const countLabel =
        docTotal > 0
          ? `${docTotal} ${docTotal === 1 ? 'item' : 'items'}`
          : directFolders.length > 0
            ? `${directFolders.length} ${directFolders.length === 1 ? 'folder' : 'folders'}`
            : '0 items';

      const directNotes = allNotes.filter((n) => n.folder_id === fid);
      const directBoards = allBoards.filter((w) => w.folder_id === fid);
      const directCols = allCols.filter((d) => d.folder_id === fid);

      // Pick newest candidate across direct children first, falling back to recursive descendants (1:1 folder_card.go)
      type Cand =
        | { kind: 'note'; ts: number; note: NoteSummary }
        | { kind: 'col'; ts: number; col: Database }
        | { kind: 'board'; ts: number; board: WhiteboardSummary };
      const buildCands = (ns: NoteSummary[], cs: Database[], bs: WhiteboardSummary[]): Cand[] => [
        ...ns.map((note) => ({ kind: 'note' as const, ts: note.updated_at || note.created_at || 0, note })),
        ...cs.map((col) => ({ kind: 'col' as const, ts: col.updated_at || col.created_at || 0, col })),
        ...bs.map((board) => ({ kind: 'board' as const, ts: board.updated_at || board.created_at || 0, board })),
      ];
      const directCands = buildCands(directNotes, directCols, directBoards);
      const pool = directCands.length > 0 ? directCands : buildCands(subNotes, subCols, subBoards);
      pool.sort((a, b) => b.ts - a.ts);
      const best = pool[0];

      if (best?.kind === 'note') {
        out.set(fid, {
          total,
          countLabel,
          hasFolders: directFolders.length > 0,
          hasCols: subCols.length > 0,
          hasBoards: subBoards.length > 0,
          sheetCount: Math.min(3, Math.max(1, total)),
          previewKind: 'note',
          previewTitle: best.note.title || 'Untitled',
          previewExcerpt: best.note.excerpt || '',
          previewNoteId: best.note.id,
          previewNoteUpdatedAt: best.note.updated_at || best.note.created_at || 0,
          previewColRows: [],
          previewBoardSvg: '',
          previewSubfolders: [],
        });
      } else if (best?.kind === 'col') {
        const rows = allColNotes
          .filter((n) => n.database_id === best.col.id)
          .slice(0, 3)
          .map((n) => n.title || 'Untitled');
        out.set(fid, {
          total,
          countLabel,
          hasFolders: directFolders.length > 0,
          hasCols: subCols.length > 0,
          hasBoards: subBoards.length > 0,
          sheetCount: Math.min(3, Math.max(1, total)),
          previewKind: 'col',
          previewTitle: best.col.name,
          previewExcerpt: '',
          previewNoteId: null,
          previewNoteUpdatedAt: 0,
          previewColRows: rows,
          previewBoardSvg: '',
          previewSubfolders: [],
        });
      } else if (best?.kind === 'board') {
        out.set(fid, {
          total,
          countLabel,
          hasFolders: directFolders.length > 0,
          hasCols: subCols.length > 0,
          hasBoards: subBoards.length > 0,
          sheetCount: Math.min(3, Math.max(1, total)),
          previewKind: 'board',
          previewTitle: best.board.title || 'Untitled Canvas',
          previewExcerpt: '',
          previewNoteId: null,
          previewNoteUpdatedAt: 0,
          previewColRows: [],
          previewBoardSvg: best.board.thumbnail_svg || '',
          previewSubfolders: [],
        });
      } else if (directFolders.length > 0) {
        out.set(fid, {
          total,
          countLabel,
          hasFolders: true,
          hasCols: false,
          hasBoards: false,
          sheetCount: Math.min(3, directFolders.length),
          previewKind: 'subfolders',
          previewTitle: directFolders[0].name,
          previewExcerpt: '',
          previewNoteId: null,
          previewNoteUpdatedAt: 0,
          previewColRows: [],
          previewBoardSvg: '',
          previewSubfolders: directFolders.slice(0, 3).map((sf) => ({
            name: sf.name,
            count: countDocsRecursive(sf.id),
          })),
        });
      } else {
        out.set(fid, {
          total: 0,
          countLabel: '0 items',
          hasFolders: false,
          hasCols: false,
          hasBoards: false,
          sheetCount: 0,
          previewKind: 'empty',
          previewTitle: '',
          previewExcerpt: '',
          previewNoteId: null,
          previewNoteUpdatedAt: 0,
          previewColRows: [],
          previewBoardSvg: '',
          previewSubfolders: [],
        });
      }
    }
    return out;
  }, [subfolders, workspace?.databases, workspace?.folders, workspace?.notes, workspace?.whiteboards]);

  const folderItemStats = (fid: string) =>
    folderStatsById.get(fid) || {
      total: 0,
      countLabel: '0 items',
      hasFolders: false,
      hasCols: false,
      hasBoards: false,
      sheetCount: 0,
      previewKind: 'empty' as const,
      previewTitle: '',
      previewExcerpt: '',
      previewNoteId: null,
      previewNoteUpdatedAt: 0,
      previewColRows: [] as string[],
      previewBoardSvg: '',
      previewSubfolders: [] as Array<{ name: string; count: number }>,
    };

  const folderNameById = useMemo(() => {
    const m = new Map<string, string>();
    for (const f of workspace?.folders || []) {
      if (!f.deleted_at) m.set(f.id, f.name);
    }
    return m;
  }, [workspace?.folders]);

  // Batch-load structured miniature preview blocks for visible grid Note Cards & Folder Front-Sheets
  const previewTargets = useMemo<PreviewTarget[]>(() => {
    if (viewMode !== 'grid') return [];
    const list: PreviewTarget[] = [];
    for (const n of notes) {
      list.push({ id: n.id, updated_at: n.updated_at || n.created_at || 0 });
    }
    for (const f of subfolders) {
      const st = folderStatsById.get(f.id);
      if (st?.previewNoteId) {
        list.push({ id: st.previewNoteId, updated_at: st.previewNoteUpdatedAt });
      }
    }
    return list;
  }, [folderStatsById, notes, subfolders, viewMode]);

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
      if (kind === 'folder') await api.updateFolder(id, { name: trimmed });
      else if (kind === 'note') await api.updateNote(id, { title: trimmed });
      else if (kind === 'col') await api.updateCollection(id, { name: trimmed });
      else await api.updateWhiteboard(id, { title: trimmed });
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
      const [kind, id] = k.split(':') as ['note' | 'board' | 'col' | 'folder', string];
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
        if (it.kind === 'note') await api.deleteNote(it.id);
        else if (it.kind === 'board') await api.deleteWhiteboard(it.id);
        else if (it.kind === 'col') await api.deleteCollection(it.id);
        else await api.deleteFolder(it.id);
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
            if (it.kind === 'note') await api.restoreNote(it.id);
            else if (it.kind === 'board') await api.restoreWhiteboard(it.id);
            else if (it.kind === 'col') await api.restoreCollection(it.id);
            else await api.restoreFolder(it.id);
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
        if (it.kind === 'note') await api.updateNote(it.id, { hidden: true });
        else if (it.kind === 'board') await api.updateWhiteboard(it.id, { hidden: true });
        else if (it.kind === 'col') await api.updateCollection(it.id, { hidden: true });
        else await api.updateFolder(it.id, { hidden: true });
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
            if (it.kind === 'note') await api.updateNote(it.id, { hidden: false });
            else if (it.kind === 'board') await api.updateWhiteboard(it.id, { hidden: false });
            else if (it.kind === 'col') await api.updateCollection(it.id, { hidden: false });
            else await api.updateFolder(it.id, { hidden: false });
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

  const handleMoveItems = async (items: Array<{ kind: 'note' | 'board' | 'col' | 'folder'; id: string }>, targetFolderId: string | null) => {
    let ok = 0;
    let failed = 0;
    for (const it of items) {
      if (it.kind === 'folder' && it.id === targetFolderId) continue;
      try {
        if (it.kind === 'note') await api.updateNote(it.id, targetFolderId ? { folder_id: targetFolderId } : { clear_folder: true });
        else if (it.kind === 'board') await api.updateWhiteboard(it.id, { folder_id: targetFolderId });
        else if (it.kind === 'col') await api.updateCollection(it.id, { folder_id: targetFolderId });
        else await api.updateFolder(it.id, targetFolderId ? { parent_id: targetFolderId } : { clear_parent: true });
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

  const openCardMenuAt = (e: React.MouseEvent, item: Omit<CardMenuState, 'x' | 'y'>) => {
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    setCardMenu({
      ...item,
      x: Math.max(12, Math.min(rect.right - 224, window.innerWidth - 236)),
      y: Math.min(rect.bottom + 6, window.innerHeight - 240),
    });
  };

  const folderChain = useMemo(() => {
    if (!currentFolder || !workspace) return [];
    const chain: typeof workspace.folders = [];
    let cur: (typeof workspace.folders)[number] | undefined = currentFolder;
    const seen = new Set<string>();
    while (cur && !seen.has(cur.id)) {
      seen.add(cur.id);
      chain.unshift(cur);
      cur = cur.parent_id ? workspace.folders.find((f) => f.id === cur!.parent_id && !f.deleted_at) : undefined;
    }
    return chain;
  }, [currentFolder, workspace]);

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
          {sortOpen && (
            <div className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-2 w-[224px] rounded-[18px] p-[4px] text-[13px]">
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
                  {sortField === field && <Check className="h-3.5 w-3.5 text-[var(--mote-accent)]" />}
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
                  <Check className="h-3 w-3 text-[var(--mote-accent)]" />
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
                  <Check className="h-3 w-3 text-[var(--mote-accent)]" />
                )}
              </button>
            </div>
          )}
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
          <ChevronDown className={`h-3 w-3 opacity-80 transition-transform duration-150 ${createMenuOpen ? 'rotate-180' : ''}`} />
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

  const cardCheckbox = (key: BatchItemKey, checked: boolean, posClass: string) =>
    batchMode ? (
      <span
        onClick={(e) => {
          e.stopPropagation();
          toggleSelectKey(key);
        }}
        className={`absolute z-30 inline-flex h-[16px] w-[16px] items-center justify-center rounded-[5px] border transition-colors ${posClass} ${
          checked
            ? 'border-[var(--mote-accent)] bg-[var(--mote-accent)] text-white'
            : 'border-[var(--mote-border-strong)] bg-white/85 dark:bg-slate-900/75'
        }`}
      >
        {checked && <Check className="h-3 w-3 stroke-[2.5]" />}
      </span>
    ) : null;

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
              <div className="mote-card mb-4 flex items-center gap-2 rounded-[16px] !border-[var(--mote-accent)]/65 px-3.5 py-2 text-[13px] ring-2 ring-[var(--mote-accent)]/15">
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
            <div className="mote-card mb-4 flex items-center gap-2 rounded-[16px] !border-[var(--mote-accent)]/65 px-3.5 py-2 ring-2 ring-[var(--mote-accent)]/15">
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
            <div>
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
                          <input
                            autoFocus
                            value={renamingItem.draft}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => setRenamingItem({ ...renamingItem, draft: e.target.value })}
                            onBlur={() => void commitRenameItem()}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter') {
                                e.preventDefault();
                                void commitRenameItem();
                              } else if (e.key === 'Escape') {
                                e.preventDefault();
                                e.stopPropagation();
                                setRenamingItem(null);
                              }
                            }}
                            className="min-w-0 flex-1 rounded-[6px] bg-[var(--mote-accent-soft)]/65 px-1.5 -mx-1.5 text-[14px] font-medium leading-[20px] text-[var(--mote-fg)] outline-none ring-1 ring-[var(--mote-accent)]/50"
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

                {interleavedItems.map((it) => {
                  const bKey: BatchItemKey = `${it.kind}:${it.id}`;
                  const checked = selectedKeys.has(bKey);
                  const pinned = it.kind === 'note' ? Boolean(it.data.pinned) : it.kind === 'board' ? Boolean(it.data.pinned) : false;
                  const colRecCount =
                    it.kind === 'col'
                      ? (workspace?.notes || []).filter((n) => !n.deleted_at && n.database_id === it.id).length
                      : 0;
                  return (
                    <div
                      key={bKey}
                      onMouseEnter={() => it.kind === 'note' && void prefetchNote(it.id)}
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
                          <input
                            autoFocus
                            value={renamingItem.draft}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => setRenamingItem({ ...renamingItem, draft: e.target.value })}
                            onBlur={() => void commitRenameItem()}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter') {
                                e.preventDefault();
                                void commitRenameItem();
                              } else if (e.key === 'Escape') {
                                e.preventDefault();
                                e.stopPropagation();
                                setRenamingItem(null);
                              }
                            }}
                            className="min-w-0 flex-1 rounded-[6px] bg-[var(--mote-accent-soft)]/65 px-1.5 -mx-1.5 text-[14px] font-medium leading-[20px] text-[var(--mote-fg)] outline-none ring-1 ring-[var(--mote-accent)]/50"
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
                            <Star className="h-3.5 w-3.5" fill={pinned ? 'currentColor' : 'none'} />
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
            <div className="grid grid-cols-1 gap-[20px] @[360px]:grid-cols-2 @[580px]:grid-cols-3 @[820px]:grid-cols-4">
              {/* 1. 6-Tone Deterministic Pastel Liquid Glass Folder Pockets (1:1 backup/mygo-0.1.1 folder_card.go) */}
              {subfolders.map((f) => {
                const stats = folderItemStats(f.id);
                const tone = folderToneForID(f.id, isDark);
                const bKey: BatchItemKey = `folder:${f.id}`;
                const checked = selectedKeys.has(bKey);
                return (
                  <div
                    key={f.id}
                    onClick={() => (batchMode ? toggleSelectKey(bKey) : navigate({ kind: 'home', folderId: f.id }))}
                    className={`group relative flex aspect-[5/6] cursor-pointer flex-col justify-end rounded-[20px] transition-transform duration-[260ms] ease-[var(--mote-ease-spring)] ${
                      checked ? '' : 'hover:-translate-y-[3px] active:-translate-y-[1px] active:scale-[0.988] active:duration-[90ms]'
                    }`}
                  >
                    {cardCheckbox(bKey, checked, 'top-[28px] left-[12px]')}

                    {/* Refined 6-Tone Ear-Tab Back-Plate (r=20, soft calibrated glass stroke) */}
                    <svg
                      aria-hidden
                      viewBox="0 0 250 300"
                      className="pointer-events-none absolute inset-0 h-full w-full"
                    >
                      <defs>
                        <linearGradient id={`folder-bg-${f.id}`} x1="0" y1="0" x2="0" y2="1">
                          <stop offset="0%" stopColor={tone.backTop} />
                          <stop offset="100%" stopColor={tone.backBottom} />
                        </linearGradient>
                      </defs>
                      <path
                        d="M 20 1 H 80 C 95 1 99 17 114 17 H 230 C 240.5 17 249 25.5 249 36 V 280 C 249 290.5 240.5 299 230 299 H 20 C 9.5 299 1 290.5 1 280 V 20 C 1 9.5 9.5 1 20 1 Z"
                        fill={`url(#folder-bg-${f.id})`}
                        stroke={checked ? 'var(--mote-accent)' : tone.backStroke}
                        strokeWidth={checked ? '1.5' : '0.75'}
                      />
                    </svg>

                    {/* Dynamic 0..3 Peeking Paper Sheets (taller 72% height + soft bottom optical fade — never hard-chopped) */}
                    {stats.sheetCount > 0 ? (
                      <div className="pointer-events-none absolute inset-0 z-10 overflow-visible">
                        {stats.sheetCount >= 3 && (
                          <div
                            className="absolute left-[10%] top-[10.5%] h-[70%] w-[80%] -translate-x-[3%] -rotate-[2.6deg] overflow-hidden rounded-[12px] border-[0.75px] border-black/[0.06] bg-white/[0.84] p-[11px] transition-transform duration-[360ms] ease-[var(--mote-ease-spring)] group-hover:-translate-x-[5.4%] group-hover:-translate-y-[4.5%] group-hover:-rotate-[4.6deg] dark:border-white/[0.08] dark:bg-[#1c263b]/[0.76]"
                          >
                            <div className="h-[4px] w-[52%] rounded-full bg-black/[0.09] dark:bg-white/[0.14]" />
                            <div className="mt-[6px] space-y-[5px]">
                              <div className="h-[3px] w-[84%] rounded-full bg-black/[0.05] dark:bg-white/[0.09]" />
                              <div className="h-[3px] w-[72%] rounded-full bg-black/[0.05] dark:bg-white/[0.09]" />
                            </div>
                          </div>
                        )}
                        {stats.sheetCount >= 2 && (
                          <div
                            className="absolute left-[10%] top-[12.5%] h-[70%] w-[80%] translate-x-[2.6%] rotate-[2.1deg] overflow-hidden rounded-[12px] border-[0.75px] border-black/[0.06] bg-white/[0.88] p-[11px] shadow-[0_3px_10px_rgba(0,0,0,0.06)] transition-transform duration-[320ms] ease-[var(--mote-ease-spring)] group-hover:translate-x-[5%] group-hover:-translate-y-[5%] group-hover:rotate-[3.9deg] dark:border-white/[0.09] dark:bg-[#1d273d]/[0.84] dark:shadow-[0_4px_12px_rgba(0,0,0,0.34)]"
                          >
                            <div className="h-[4px] w-[58%] rounded-full bg-black/[0.09] dark:bg-white/[0.14]" />
                            <div className="mt-[6px] space-y-[5px]">
                              <div className="h-[3px] w-[88%] rounded-full bg-black/[0.05] dark:bg-white/[0.09]" />
                              <div className="h-[3px] w-[74%] rounded-full bg-black/[0.05] dark:bg-white/[0.09]" />
                            </div>
                          </div>
                        )}

                        {/* Front Paper Sheet: 4 Live Recursive Preview Modes with soft bottom fade into frosted pocket */}
                        <div className="absolute left-[10%] top-[14.8%] h-[72%] w-[80%] overflow-hidden rounded-[12px] border-[0.75px] border-black/[0.07] bg-white/[0.95] px-[12px] py-[11px] shadow-[0_4px_12px_rgba(15,23,42,0.07)] transition-transform duration-[280ms] ease-[var(--mote-ease-spring)] group-hover:-translate-y-[6%] dark:border-white/[0.10] dark:bg-[#192236]/[0.93] dark:shadow-[0_6px_16px_rgba(0,0,0,0.38)]">
                          <div className="mote-paper-fade h-full overflow-hidden">
                            {stats.previewKind === 'note' && (
                              <>
                                <div className="truncate text-[11.5px] font-semibold leading-[15px] text-[var(--mote-fg)]">
                                  {stats.previewTitle}
                                </div>
                                {stats.previewNoteId && (notePreviews[stats.previewNoteId]?.blocks.length || 0) > 0 ? (
                                  <div className="mt-[4px] overflow-hidden">
                                    <MiniNotePreview
                                      blocks={notePreviews[stats.previewNoteId].blocks}
                                      maxBlocks={6}
                                      compact
                                      isDark={isDark}
                                      blobUrl={(sha) => api.blobUrl(sha, 240)}
                                    />
                                  </div>
                                ) : stats.previewExcerpt ? (
                                  <p className="mt-[4px] line-clamp-5 text-[8.5px] leading-[12.5px] text-[var(--mote-muted)]">
                                    {stats.previewExcerpt}
                                  </p>
                                ) : (
                                  <div className="mt-2 space-y-1.5 opacity-50">
                                    <div className="h-1.5 w-4/5 rounded-full bg-[var(--mote-muted)]/35" />
                                    <div className="h-1.5 w-3/5 rounded-full bg-[var(--mote-muted)]/25" />
                                  </div>
                                )}
                              </>
                            )}

                            {stats.previewKind === 'col' && (
                              <div className="flex flex-col gap-[4px]">
                                <div className="flex items-center gap-[4px]">
                                  <Layers className="h-[11px] w-[11px] shrink-0 text-[var(--mote-accent)]" />
                                  <span className="truncate text-[11px] font-semibold leading-[14px] text-[var(--mote-fg)]">
                                    {stats.previewTitle}
                                  </span>
                                </div>
                                <div className="overflow-hidden rounded-[6px] border-[0.5px] border-[var(--mote-border)]">
                                  <div className="bg-[var(--mote-surface-subtle)] px-[6px] py-[2.5px] text-[7.5px] text-[var(--mote-placeholder)]">
                                    Name
                                  </div>
                                  {stats.previewColRows.length > 0 ? (
                                    stats.previewColRows.map((rowTitle, ri) => (
                                      <div
                                        key={ri}
                                        className="truncate border-t-[0.5px] border-[var(--mote-border)] px-[6px] py-[3px] text-[8px] font-medium text-[var(--mote-fg)]"
                                      >
                                        {rowTitle}
                                      </div>
                                    ))
                                  ) : (
                                    <div className="border-t-[0.5px] border-[var(--mote-border)] px-[6px] py-[3px] text-[8px] text-[var(--mote-placeholder)]">
                                      Empty
                                    </div>
                                  )}
                                </div>
                              </div>
                            )}

                            {stats.previewKind === 'board' && (
                              <div className="flex flex-col gap-[5px]">
                                <div className="flex items-center gap-[4px]">
                                  <Shapes className="h-[11px] w-[11px] shrink-0 text-[var(--mote-muted)]" />
                                  <span className="truncate text-[11px] font-semibold leading-[14px] text-[var(--mote-fg)]">
                                    {stats.previewTitle}
                                  </span>
                                </div>
                                <div className="flex h-[92px] w-full items-center justify-center overflow-hidden rounded-[8px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] p-[5px]">
                                  {stats.previewBoardSvg ? (
                                    <div
                                      className="h-full w-full [&>svg]:h-full [&>svg]:w-full"
                                      dangerouslySetInnerHTML={{ __html: adaptSvgForDarkMode(stats.previewBoardSvg, isDark) }}
                                    />
                                  ) : (
                                    <Shapes className="h-4 w-4 text-[var(--mote-muted)]/60" />
                                  )}
                                </div>
                              </div>
                            )}

                            {stats.previewKind === 'subfolders' && (
                              <div className="space-y-[6px]">
                                {stats.previewSubfolders.map((sf, sfi) => (
                                  <div key={sfi} className="flex items-center gap-[5px]">
                                    <Folder className="h-[10.5px] w-[10.5px] shrink-0" style={{ color: tone.accent }} />
                                    <span className="min-w-0 flex-1 truncate text-[9.5px] font-medium text-[var(--mote-fg)]">
                                      {sf.name}
                                    </span>
                                    <span className="shrink-0 text-[8px] tabular-nums text-[var(--mote-muted)]">
                                      {sf.count}
                                    </span>
                                  </div>
                                ))}
                              </div>
                            )}
                          </div>
                        </div>
                      </div>
                    ) : (
                      <div className="pointer-events-none absolute inset-0 z-10">
                        <div className="absolute left-[13%] top-[20%] flex h-[44%] w-[74%] items-center justify-center rounded-[12px] border border-dashed border-black/[0.08] dark:border-white/[0.10]">
                          <span className="text-[10px] font-medium text-[var(--mote-muted)]/65">Empty</span>
                        </div>
                      </div>
                    )}

                    {/* Lower 32% Refined Frosted Acrylic Pocket (low silhouette, soft hairline specular, zero glaring white rim) */}
                    <div
                      className="absolute right-0 bottom-0 left-0 z-20 flex h-[32%] origin-bottom flex-col justify-end overflow-hidden rounded-[20px] pt-2.5 pr-[12px] pb-[13px] pl-[15px] transition-transform duration-[260ms] ease-[var(--mote-ease-spring)] group-hover:translate-y-[1.5px]"
                      style={{
                        background: `linear-gradient(180deg, ${tone.pocketRawTop} 0%, ${tone.pocketRawMid} 52%, ${tone.pocketRawBottom} 100%)`,
                        WebkitBackdropFilter: 'blur(16px) saturate(165%)',
                        backdropFilter: 'blur(16px) saturate(165%)',
                        border: checked ? '1.6px solid var(--mote-accent)' : `0.75px solid ${tone.rim}`,
                        boxShadow: isDark
                          ? 'inset 0 1px 0 rgba(255,255,255,0.16), 0 10px 24px -6px rgba(0,0,0,0.42)'
                          : 'inset 0 1.25px 0 rgba(255,255,255,0.92), 0 8px 20px -6px rgba(15,23,42,0.09)',
                      }}
                    >
                      {/* Whisper-soft diagonal optical sheen */}
                      <div
                        aria-hidden
                        className="pointer-events-none absolute inset-0"
                        style={{
                          background: isDark
                            ? 'linear-gradient(135deg, rgba(255,255,255,0.07) 0%, transparent 48%, rgba(255,255,255,0.03) 100%)'
                            : 'linear-gradient(135deg, rgba(255,255,255,0.34) 0%, rgba(255,255,255,0.06) 46%, rgba(255,255,255,0.18) 100%)',
                        }}
                      />

                      <div className="relative flex items-end justify-between gap-2">
                        <div className="min-w-0">
                          {renamingItem?.kind === 'folder' && renamingItem.id === f.id ? (
                            <input
                              autoFocus
                              value={renamingItem.draft}
                              onClick={(e) => e.stopPropagation()}
                              onChange={(e) => setRenamingItem({ ...renamingItem, draft: e.target.value })}
                              onBlur={() => void commitRenameItem()}
                              onKeyDown={(e) => {
                                if (e.key === 'Enter') {
                                  e.preventDefault();
                                  void commitRenameItem();
                                } else if (e.key === 'Escape') {
                                  e.preventDefault();
                                  e.stopPropagation();
                                  setRenamingItem(null);
                                }
                              }}
                              className="w-full rounded-[6px] bg-[var(--mote-accent-soft)]/65 px-1.5 -mx-1.5 text-[14.5px] font-semibold leading-[19px] text-[var(--mote-fg)] outline-none ring-1 ring-[var(--mote-accent)]/50"
                            />
                          ) : (
                            <div className="truncate text-[14.5px] font-semibold leading-[19px] text-[var(--mote-fg)]">
                              {f.name}
                            </div>
                          )}
                          <div className="mt-0.5 flex items-center gap-[6px] text-[11.5px] leading-[15px] text-[var(--mote-muted)]">
                            <span>{stats.countLabel}</span>
                            {(stats.hasFolders || stats.hasCols || stats.hasBoards) && (
                              <span className="inline-flex items-center gap-[3.5px] opacity-72">
                                {stats.hasFolders && <Folder className="h-[10px] w-[10px]" />}
                                {stats.hasCols && <Layers className="h-[10px] w-[10px]" />}
                                {stats.hasBoards && <Shapes className="h-[10px] w-[10px]" />}
                              </span>
                            )}
                          </div>
                        </div>

                        {!batchMode && (
                          <button
                            type="button"
                            onClick={(e) => openCardMenuAt(e, { kind: 'folder', id: f.id, label: f.name })}
                            className="inline-flex h-[24px] w-[24px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-black/8 hover:text-[var(--mote-fg)] dark:hover:bg-white/12 cursor-pointer"
                          >
                            <MoreHorizontal className="h-[15px] w-[15px]" />
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                );
              })}

              {/* 2. Interleaved Collections, Canvases & Notes (all 5:6 aspect ratio) */}
              {interleavedItems.map((it) => {
                if (it.kind === 'col') {
                  const c = it.data;
                  const colRecords = (workspace?.notes || []).filter((n) => !n.deleted_at && n.database_id === c.id);
                  const colProps = (workspace?.properties || []).filter((p) => !p.deleted_at && p.database_id === c.id);
                  const badgeProp = colProps.find((p) => p.type === 'select' || p.type === 'status') ?? null;
                  const dateProp = colProps.find((p) => p.type === 'date') ?? null;
                  const badgeOpts = badgeProp ? parsePropertyConfig(badgeProp.config_json).options : [];
                  const bKey: BatchItemKey = `col:${c.id}`;
                  const checked = selectedKeys.has(bKey);

                  return (
                    <div
                      key={bKey}
                      onClick={(e) =>
                        batchMode
                          ? toggleSelectKey(bKey)
                          : navigate({ kind: 'collection', collectionId: c.id }, { split: e.metaKey || e.ctrlKey })
                      }
                      className="group relative aspect-[5/6] cursor-pointer pt-[7px]"
                    >
                      {/* Signature Peeking Offset Lavender-Glass Ledger Back-Sheet (1:1 home_cards.go: 0.75px border, -1px hover) */}
                      <div
                        aria-hidden
                        className="pointer-events-none absolute top-[1px] right-[12px] left-[12px] h-[36px] rounded-[19px] border-[0.75px] transition-transform duration-[260ms] ease-[var(--mote-ease-spring)] group-hover:-translate-y-[1px]"
                        style={{
                          background: isDark ? 'rgba(114, 92, 184, 0.24)' : 'rgba(164, 146, 228, 0.24)',
                          borderColor: isDark ? 'rgba(196, 181, 253, 0.16)' : 'rgba(124, 104, 198, 0.16)',
                        }}
                      />

                      <div
                        className={`mote-card relative flex h-full flex-col overflow-hidden rounded-[22px] ${
                          checked
                            ? 'shadow-[0_0_0_1.6px_var(--mote-accent),0_0_0_3.5px_var(--mote-accent-soft)]'
                            : 'mote-card-interactive'
                        }`}
                      >
                        {cardCheckbox(bKey, checked, 'top-[12px] left-[12px]')}

                        {/* Full-Bleed Subtle Top Header Band (0.5px bottom border, 1:1 home_cards.go) */}
                        <div className="relative flex items-center justify-between gap-2 border-b-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] py-[10px] pr-[12px] pl-[14px]">
                          <div className={`flex min-w-0 items-center gap-[8px] ${batchMode ? 'pl-[22px]' : ''}`}>
                            <span className="inline-flex h-[20px] w-[20px] shrink-0 items-center justify-center rounded-[6px] bg-[var(--mote-accent-soft)] text-[#007aff] dark:text-[#93c5fd]">
                              <Layers className="h-[12.5px] w-[12.5px]" />
                            </span>
                            {renamingItem?.kind === 'col' && renamingItem.id === c.id ? (
                              <input
                                autoFocus
                                value={renamingItem.draft}
                                onClick={(e) => e.stopPropagation()}
                                onChange={(e) => setRenamingItem({ ...renamingItem, draft: e.target.value })}
                                onBlur={() => void commitRenameItem()}
                                onKeyDown={(e) => {
                                  if (e.key === 'Enter') {
                                    e.preventDefault();
                                    void commitRenameItem();
                                  } else if (e.key === 'Escape') {
                                    e.preventDefault();
                                    e.stopPropagation();
                                    setRenamingItem(null);
                                  }
                                }}
                                className="min-w-0 flex-1 rounded-[6px] bg-[var(--mote-accent-soft)]/65 px-1.5 -mx-1.5 text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)] outline-none ring-1 ring-[var(--mote-accent)]/50"
                              />
                            ) : (
                              <span className="truncate text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]">
                                {c.name}
                              </span>
                            )}
                          </div>
                          <span
                            className={`inline-flex h-[20px] w-[24px] shrink-0 items-center justify-end text-[11px] tabular-nums text-[var(--mote-muted)] transition-opacity ${
                              batchMode ? '' : 'group-hover:opacity-0'
                            }`}
                          >
                            {colRecords.length}
                          </span>
                          {!batchMode && (
                            <button
                              type="button"
                              onClick={(e) => openCardMenuAt(e, { kind: 'col', id: c.id, label: c.name })}
                              className="absolute top-[8px] right-[8px] inline-flex h-[24px] w-[24px] items-center justify-center rounded-full border-[0.75px] border-[rgba(15,23,42,0.10)] bg-white/88 text-[var(--mote-muted)] opacity-0 shadow-[0_1px_3px_rgba(15,23,42,0.08)] transition-opacity group-hover:opacity-100 hover:text-[var(--mote-fg)] dark:border-[rgba(226,232,240,0.14)] dark:bg-[#1e2a42]/86 dark:shadow-[0_1px_3px_rgba(0,0,0,0.28)] cursor-pointer"
                            >
                              <MoreHorizontal className="h-[15px] w-[15px]" />
                            </button>
                          )}
                        </div>

                        {/* 3-Column Miniature Table Preview (1:1 home_cards.go: 8px normal-case header, 3.5px row pad, 8.5px titles) */}
                        <div className="flex min-h-0 flex-1 flex-col gap-[3px] px-[12px] py-[8px]">
                          <div className="flex items-center gap-[4px] border-b-[0.5px] border-[var(--mote-border)] pb-[4px] text-[8px] font-normal text-[var(--mote-placeholder)]">
                            <span className="min-w-0 flex-1 truncate">Name</span>
                            {badgeProp && <span className="w-[46px] shrink-0 truncate">{badgeProp.name}</span>}
                            <span className="shrink-0 truncate text-right">{dateProp ? dateProp.name : 'Updated'}</span>
                          </div>
                          {colRecords.length === 0 ? (
                            <div className="py-[10px] text-[9px] leading-[13px] text-[var(--mote-placeholder)]">
                              No records yet
                            </div>
                          ) : (
                            <div className="flex flex-col">
                              {colRecords.slice(0, 5).map((rec) => {
                                const recProps = propValByNote.get(rec.id);
                                const rawBadge = badgeProp ? unwrapPropValue(recProps?.[badgeProp.id]?.value_json) : null;
                                const opt = badgeProp ? resolveOption(badgeOpts, rawBadge) : null;
                                const dotCls = opt ? resolveOptionDotClass(opt.color, opt.label) : 'bg-[var(--mote-muted)]/40';
                                const rawDate = dateProp ? unwrapPropValue(recProps?.[dateProp.id]?.value_json) : null;
                                const dateLabel = rawDate
                                  ? formatHumanDate(String(rawDate)).label
                                  : formatRelativeTime(rec.updated_at);
                                return (
                                  <div key={rec.id} className="flex items-center gap-[4px] border-b-[0.5px] border-[var(--mote-border)]/75 py-[3.5px] last:border-b-0">
                                    <span className="min-w-0 flex-1 truncate text-[8.5px] font-medium text-[var(--mote-fg)]">
                                      {rec.title || 'Untitled'}
                                    </span>
                                    {badgeProp && (
                                      <span className="inline-flex w-[46px] shrink-0 items-center gap-[3px] truncate text-[8px] text-[var(--mote-muted)]">
                                        {opt && <span className={`h-[5px] w-[5px] shrink-0 rounded-full ${dotCls}`} />}
                                        <span className="truncate">{opt?.label || '—'}</span>
                                      </span>
                                    )}
                                    <span className="shrink-0 truncate text-right text-[8px] tabular-nums text-[var(--mote-placeholder)]">
                                      {dateLabel}
                                    </span>
                                  </div>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      </div>
                    </div>
                  );
                }

                if (it.kind === 'board') {
                  const w = it.data;
                  const bKey: BatchItemKey = `board:${w.id}`;
                  const checked = selectedKeys.has(bKey);
                  const adapted = w.thumbnail_svg ? adaptSvgForDarkMode(w.thumbnail_svg, isDark) : '';
                  return (
                    <div
                      key={bKey}
                      onClick={(e) =>
                        batchMode
                          ? toggleSelectKey(bKey)
                          : navigate({ kind: 'whiteboard', whiteboardId: w.id }, { split: e.metaKey || e.ctrlKey })
                      }
                      className={`mote-card group relative flex aspect-[5/6] cursor-pointer flex-col gap-[6px] overflow-hidden rounded-[22px] pt-[13px] pr-[13px] pb-[8px] pl-[13px] ${
                        checked
                          ? 'shadow-[0_0_0_1.6px_var(--mote-accent),0_0_0_3.5px_var(--mote-accent-soft)]'
                          : 'mote-card-interactive'
                      }`}
                    >
                      {cardCheckbox(bKey, checked, 'top-[16px] left-[14px]')}

                      {!batchMode && (
                        <button
                          type="button"
                          onClick={(e) => openCardMenuAt(e, { kind: 'board', id: w.id, label: w.title, pinned: Boolean(w.pinned) })}
                          className="absolute top-[8px] right-[8px] z-20 inline-flex h-[24px] w-[24px] items-center justify-center rounded-full border-[0.75px] border-[rgba(15,23,42,0.10)] bg-white/88 text-[var(--mote-muted)] opacity-0 shadow-[0_1px_3px_rgba(15,23,42,0.08)] transition-opacity group-hover:opacity-100 hover:text-[var(--mote-fg)] dark:border-[rgba(226,232,240,0.14)] dark:bg-[#1e2a42]/86 dark:shadow-[0_1px_3px_rgba(0,0,0,0.28)] cursor-pointer"
                        >
                          <MoreHorizontal className="h-[15px] w-[15px]" />
                        </button>
                      )}

                      {/* 1. Top Header Row: Title (left), Shapes icon cross-fades cleanly with hover ⋯ button (0pt reflow) */}
                      <div className={`flex items-center justify-between gap-1.5 ${batchMode ? 'pl-[24px]' : ''}`}>
                        {renamingItem?.kind === 'board' && renamingItem.id === w.id ? (
                          <input
                            autoFocus
                            value={renamingItem.draft}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => setRenamingItem({ ...renamingItem, draft: e.target.value })}
                            onBlur={() => void commitRenameItem()}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter') {
                                e.preventDefault();
                                void commitRenameItem();
                              } else if (e.key === 'Escape') {
                                e.preventDefault();
                                e.stopPropagation();
                                setRenamingItem(null);
                              }
                            }}
                            className="min-w-0 flex-1 rounded-[6px] bg-[var(--mote-accent-soft)]/65 px-1.5 -mx-1.5 text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)] outline-none ring-1 ring-[var(--mote-accent)]/50"
                          />
                        ) : (
                          <span className="min-w-0 flex-1 truncate text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]">
                            {w.title}
                          </span>
                        )}
                        <Shapes
                          className={`h-[13px] w-[13px] shrink-0 text-[var(--mote-muted)] transition-opacity ${
                            batchMode ? '' : 'group-hover:opacity-0'
                          }`}
                        />
                      </div>

                      {/* 2. Inset Studio Artboard Frame (p=3px, 4px crop marks, transparent empty placeholder) */}
                      <div className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden rounded-[16px] bg-[var(--mote-surface-subtle)] p-[3px]">
                        <span aria-hidden className="pointer-events-none absolute top-[4px] left-[4px] h-[5px] w-[5px] border-t border-l border-[var(--mote-muted)]/45" />
                        <span aria-hidden className="pointer-events-none absolute top-[4px] right-[4px] h-[5px] w-[5px] border-t border-r border-[var(--mote-muted)]/45" />
                        <span aria-hidden className="pointer-events-none absolute bottom-[4px] left-[4px] h-[5px] w-[5px] border-b border-l border-[var(--mote-muted)]/45" />
                        <span aria-hidden className="pointer-events-none absolute right-[4px] bottom-[4px] h-[5px] w-[5px] border-r border-b border-[var(--mote-muted)]/45" />

                        {adapted ? (
                          <div className="h-full w-full [&>svg]:h-full [&>svg]:w-full" dangerouslySetInnerHTML={{ __html: adapted }} />
                        ) : (
                          <div className="flex flex-col items-center gap-1.5">
                            <div className="flex h-[46px] w-[68px] items-center justify-center rounded-[8px] border-[0.75px] border-[var(--mote-border)]">
                              <Shapes className="h-[18px] w-[18px] text-[var(--mote-muted)]" />
                            </div>
                            <span className="text-[9.5px] text-[var(--mote-muted)]">Empty canvas</span>
                          </div>
                        )}
                      </div>

                      {/* 3. 18px Bottom Footer Strip */}
                      <div className="flex h-[18px] items-center justify-between gap-2">
                        <span className="truncate text-[10px] text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100">
                          Edited {formatRelativeTime(w.updated_at)}
                        </span>
                        {w.pinned && (
                          <span className="inline-flex h-[18px] w-[20px] shrink-0 items-center justify-center rounded-full bg-[var(--mote-amber-soft)] text-[#f59e0b] dark:text-[#fbbf24]">
                            <Star className="h-[11px] w-[11px]" fill="currentColor" />
                          </span>
                        )}
                      </div>
                    </div>
                  );
                }

                // 3. Borderless Craft Miniature Note Card (1:1 home_cards.go)
                const n = it.data;
                const bKey: BatchItemKey = `note:${n.id}`;
                const checked = selectedKeys.has(bKey);
                const visibleTags = (n.tags || []).slice(0, 2);
                const extraTags = Math.max(0, (n.tags || []).length - 2);
                const noteFolderName = n.folder_id ? folderNameById.get(n.folder_id) || '' : '';
                return (
                  <div
                    key={bKey}
                    onMouseEnter={() => void prefetchNote(n.id)}
                    onClick={(e) => {
                      if (batchMode) toggleSelectKey(bKey);
                      else navigate({ kind: 'note', noteId: n.id }, { split: e.metaKey || e.ctrlKey });
                    }}
                    style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 280px' }}
                    className={`mote-card group relative flex aspect-[5/6] cursor-pointer flex-col justify-between gap-[5px] overflow-hidden rounded-[22px] pt-[14px] pr-[15px] pb-[8px] pl-[15px] ${
                      checked
                        ? 'shadow-[0_0_0_1.6px_var(--mote-accent),0_0_0_3.5px_var(--mote-accent-soft)]'
                        : 'mote-card-interactive'
                    }`}
                  >
                    {cardCheckbox(bKey, checked, 'top-[16px] left-[14px]')}

                    {!batchMode && (
                      <button
                        type="button"
                        onClick={(e) =>
                          openCardMenuAt(e, { kind: 'note', id: n.id, label: n.title || 'Untitled', pinned: n.pinned })
                        }
                        className="absolute top-[8px] right-[8px] z-20 inline-flex h-[24px] w-[24px] items-center justify-center rounded-full border-[0.75px] border-[rgba(15,23,42,0.10)] bg-white/88 text-[var(--mote-muted)] opacity-0 shadow-[0_1px_3px_rgba(15,23,42,0.08)] transition-opacity group-hover:opacity-100 hover:text-[var(--mote-fg)] dark:border-[rgba(226,232,240,0.14)] dark:bg-[#1e2a42]/86 dark:shadow-[0_1px_3px_rgba(0,0,0,0.28)] cursor-pointer"
                      >
                        <MoreHorizontal className="h-[15px] w-[15px]" />
                      </button>
                    )}

                    <div className="flex min-h-0 flex-1 flex-col gap-[5px] overflow-hidden">
                      <div className={`${batchMode ? 'pl-[24px]' : 'pr-[22px]'}`}>
                        {renamingItem?.kind === 'note' && renamingItem.id === n.id ? (
                          <input
                            autoFocus
                            value={renamingItem.draft}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => setRenamingItem({ ...renamingItem, draft: e.target.value })}
                            onBlur={() => void commitRenameItem()}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter') {
                                e.preventDefault();
                                void commitRenameItem();
                              } else if (e.key === 'Escape') {
                                e.preventDefault();
                                e.stopPropagation();
                                setRenamingItem(null);
                              }
                            }}
                            className="w-full rounded-[6px] bg-[var(--mote-accent-soft)]/65 px-1.5 -mx-1.5 text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)] outline-none ring-1 ring-[var(--mote-accent)]/50"
                          />
                        ) : (
                          <h3 className="line-clamp-2 text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]">
                            {n.title || 'Untitled'}
                          </h3>
                        )}
                      </div>

                      {(() => {
                        const preview = notePreviews[n.id];
                        const previewBlocks = preview?.blocks || [];
                        const coverHash = n.cover_blob_hash || preview?.cover_blob_hash || '';
                        const coverAlreadyInBlocks =
                          Boolean(coverHash) && previewBlocks.some((b) => b.kind === 'image' && b.blob_hash === coverHash);
                        const showCover = Boolean(coverHash && !coverAlreadyInBlocks);
                        return (
                          <>
                            {showCover && (
                              <img
                                src={api.blobUrl(coverHash, 320)}
                                alt=""
                                loading="lazy"
                                className="h-[54px] w-full shrink-0 rounded-[6px] border-[0.5px] border-[var(--mote-border)] object-cover"
                              />
                            )}
                            <div data-mote-card-preview className="mote-card-fade min-h-0 flex-1 overflow-hidden">
                              {previewBlocks.length > 0 ? (
                                <MiniNotePreview
                                  blocks={previewBlocks}
                                  maxBlocks={9}
                                  compact={false}
                                  isDark={isDark}
                                  blobUrl={(sha) => api.blobUrl(sha, 320)}
                                />
                              ) : n.excerpt ? (
                                <p className="m-0 text-[9px] leading-[13.5px] text-[var(--mote-muted)]">
                                  {n.excerpt}
                                </p>
                              ) : (
                                <p className="m-0 text-[9px] leading-[13px] text-[var(--mote-placeholder)]">Empty note</p>
                              )}
                            </div>
                          </>
                        );
                      })()}
                    </div>

                    {/* Borderless 18px Footer: Folder path on Tag view, OR #tag pills / hover "Edited …" + star pill */}
                    <div className="flex h-[18px] shrink-0 items-center justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-[4px] overflow-hidden">
                        {tag && noteFolderName ? (
                          <span className="inline-flex min-w-0 items-center gap-1 text-[10px] text-[var(--mote-muted)]">
                            <Folder className="h-[10.5px] w-[10.5px] shrink-0" />
                            <span className="truncate">{noteFolderName}</span>
                          </span>
                        ) : visibleTags.length > 0 ? (
                          <>
                            {visibleTags.map((t) => (
                              <button
                                key={t}
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  navigate({ kind: 'home', tag: t });
                                }}
                                className={`inline-flex h-[17px] shrink-0 items-center rounded-full border-0 px-[6px] text-[10px] font-medium whitespace-nowrap cursor-pointer ${tagColorClass(t)}`}
                              >
                                #{t}
                              </button>
                            ))}
                            {extraTags > 0 && (
                              <span className="text-[10px] text-[var(--mote-muted)]">+{extraTags}</span>
                            )}
                          </>
                        ) : (
                          <span className="truncate text-[10px] text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100">
                            Edited {formatRelativeTime(n.updated_at)}
                          </span>
                        )}
                      </div>
                      {n.pinned && (
                        <span className="inline-flex h-[18px] w-[20px] shrink-0 items-center justify-center rounded-full bg-[var(--mote-amber-soft)] text-[#f59e0b] dark:text-[#fbbf24]">
                          <Star className="h-[11px] w-[11px]" fill="currentColor" />
                        </span>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}

      {/* Floating Bottom-Center Batch Select Glass Bar (1:1 main/home_actions.go) */}
      {batchMode &&
        createPortal(
          <div className="mote-glass-popover mote-pop-up fixed bottom-[20px] left-1/2 z-[60] flex -translate-x-1/2 items-center gap-2 rounded-full px-3.5 py-1.5 text-[12.5px]">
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
          </div>,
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
                if (kind === 'note') await api.updateNote(id, { hidden: true });
                else if (kind === 'board') await api.updateWhiteboard(id, { hidden: true });
                else if (kind === 'col') await api.updateCollection(id, { hidden: true });
                else await api.updateFolder(id, { hidden: true });
                await refreshWorkspace();
                pushToast({ kind: 'info', message: `Moved "${label}" to Hidden` });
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
                if (kind === 'note') await api.deleteNote(id);
                else if (kind === 'board') await api.deleteWhiteboard(id);
                else if (kind === 'col') await api.deleteCollection(id);
                else await api.deleteFolder(id);
                await refreshWorkspace();
                pushToast({
                  kind: 'undo',
                  message: `Moved "${label}" to Trash`,
                  onUndo: async () => {
                    if (kind === 'note') await api.restoreNote(id);
                    else if (kind === 'board') await api.restoreWhiteboard(id);
                    else if (kind === 'col') await api.restoreCollection(id);
                    else await api.restoreFolder(id);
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

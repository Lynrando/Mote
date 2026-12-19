import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft, ChevronDown, ChevronRight, Eye, EyeOff, FilePlus, FileText, Folder,
  FolderInput, FolderPlus, Layers, MoreHorizontal, Pencil, Plus, RotateCcw, Search, Shapes, Trash2, X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { prefetchWhiteboard } from '../state/viewWarmCaches';
import { preloadRouteChunk } from '../components/routePreload';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { SegmentedGlassPill } from '../components/SegmentedGlassPill';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { formatRelativeTime } from '../utils/format';
import {
  buildFolderChain, deleteWorkspaceEntity, moveWorkspaceEntityToFolder, renameWorkspaceEntity,
  restoreWorkspaceEntity, setWorkspaceEntityHidden, type WorkspaceEntityKind,
} from '../utils/workspaceSelectors';

type FilterKind = 'all' | 'folders' | 'notes' | 'canvases' | 'collections' | 'trash';

interface EntityMeta {
  icon: React.ComponentType<{ className?: string }>;
  badgeClass: string;
  kindLabel: string;
  actionsAriaLabel: string;
  menuPrefix: string;
}

const ENTITY_META: Record<WorkspaceEntityKind, EntityMeta> = {
  folder: { icon: Folder, badgeClass: 'bg-blue-500/12 text-blue-600 dark:text-blue-400', kindLabel: 'Folder', actionsAriaLabel: 'Folder actions', menuPrefix: 'f' },
  note: { icon: FileText, badgeClass: 'bg-slate-500/12 text-slate-600 dark:text-slate-300', kindLabel: 'Note', actionsAriaLabel: 'Note actions', menuPrefix: 'n' },
  whiteboard: { icon: Shapes, badgeClass: 'bg-amber-500/12 text-amber-600 dark:text-amber-400', kindLabel: 'Canvas', actionsAriaLabel: 'Canvas actions', menuPrefix: 'w' },
  collection: { icon: Layers, badgeClass: 'bg-purple-500/12 text-purple-600 dark:text-purple-400', kindLabel: 'Collection', actionsAriaLabel: 'Collection actions', menuPrefix: 'c' },
};

interface HiddenRowItem {
  kind: WorkspaceEntityKind;
  id: string;
  title: string;
  subtitle: string;
  truncateSubtitle?: boolean;
  updatedAt: number;
  unhideMessage: string;
  onOpen: () => void;
  onHover?: () => void;
}

interface HiddenTrashItem {
  kind: WorkspaceEntityKind;
  id: string;
  title: string;
}

function HiddenTrashRow({ item, onRestore }: { item: HiddenTrashItem; onRestore: (item: HiddenTrashItem) => void }) {
  const meta = ENTITY_META[item.kind];
  const Icon = meta.icon;
  return (
    <div className="flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5">
      <div className="flex min-w-0 items-center gap-3">
        <div className={`flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] ${meta.badgeClass}`}>
          <Icon className="h-4 w-4" />
        </div>
        <div className="min-w-0">
          <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{item.title}</div>
          <div className="text-[11.5px] text-[var(--mote-muted)]">{meta.kindLabel}</div>
        </div>
      </div>
      <button
        type="button"
        onClick={() => onRestore(item)}
        className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium cursor-pointer"
      >
        <RotateCcw className="h-3 w-3" /> Restore
      </button>
    </div>
  );
}

function HiddenActiveRow({
  item,
  menuOpen,
  renamingDraft,
  moveDestinations,
  moveOpen,
  onToggleMenu,
  onToggleMove,
  onStartRename,
  onRenameChange,
  onRenameCommit,
  onRenameCancel,
  onMoveTo,
  onUnhide,
  onDelete,
}: {
  item: HiddenRowItem;
  menuOpen: boolean;
  renamingDraft: string | null;
  moveDestinations: Array<{ id: string | null; name: string }>;
  moveOpen: boolean;
  onToggleMenu: () => void;
  onToggleMove: () => void;
  onStartRename: () => void;
  onRenameChange: (draft: string) => void;
  onRenameCommit: () => void;
  onRenameCancel: () => void;
  onMoveTo: (folderId: string | null) => void;
  onUnhide: () => void;
  onDelete: () => void;
}) {
  const meta = ENTITY_META[item.kind];
  const Icon = meta.icon;
  return (
    <div
      onMouseEnter={item.onHover}
      className="group relative flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5 transition-colors hover:bg-black/[0.02] dark:hover:bg-white/[0.03]"
    >
      <div className="flex min-w-0 flex-1 items-center gap-3">
        <div className={`flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] ${meta.badgeClass}`}>
          <Icon className="h-4 w-4" />
        </div>
        {renamingDraft !== null ? (
          <input
            autoFocus
            value={renamingDraft}
            onClick={(e) => e.stopPropagation()}
            onChange={(e) => onRenameChange(e.target.value)}
            onBlur={onRenameCommit}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                onRenameCommit();
              } else if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                onRenameCancel();
              }
            }}
            className="mote-inline-input min-w-0 flex-1 rounded-[7px] px-2 py-0.5 text-[13.5px] font-medium text-[var(--mote-fg)]"
          />
        ) : (
          <button type="button" onClick={item.onOpen} className="min-w-0 flex-1 text-left cursor-pointer">
            <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{item.title}</div>
            <div className={`${item.truncateSubtitle ? 'truncate ' : ''}text-[11.5px] text-[var(--mote-muted)]`}>{item.subtitle}</div>
          </button>
        )}
      </div>
      <div className="flex shrink-0 items-center gap-2">
        <span className="hidden text-[11.5px] text-[var(--mote-muted)] sm:inline">{formatRelativeTime(item.updatedAt)}</span>
        <button
          type="button"
          onClick={onUnhide}
          className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
        >
          <Eye className="h-3.5 w-3.5" /> Unhide
        </button>
        <div className="relative">
          <button
            type="button"
            aria-label={meta.actionsAriaLabel}
            onMouseDown={(e) => e.stopPropagation()}
            onClick={onToggleMenu}
            className="inline-flex h-7 w-7 items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100 focus-visible:opacity-100 hover:bg-black/[0.06] hover:text-[var(--mote-fg)] dark:hover:bg-white/[0.08] cursor-pointer"
          >
            <MoreHorizontal className="h-4 w-4" />
          </button>
          {menuOpen && (
            <div onMouseDown={(e) => e.stopPropagation()} className="mote-glass-popover mote-pop-in absolute top-full right-0 z-30 mt-1 w-48 rounded-[14px] p-1 text-xs">
              <button
                type="button"
                onClick={onStartRename}
                className="flex w-full items-center gap-2 rounded-[9px] px-2.5 py-1.5 text-left text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <Pencil className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Rename
              </button>
              <button
                type="button"
                onClick={onToggleMove}
                className="flex w-full items-center justify-between rounded-[9px] px-2.5 py-1.5 text-left text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <span className="inline-flex items-center gap-2">
                  <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to…
                </span>
                <span className="text-[10px] text-[var(--mote-muted)]">{moveOpen ? '▾' : '▸'}</span>
              </button>
              {moveOpen && (
                <div className="my-0.5 ml-3 max-h-32 space-y-0.5 overflow-y-auto border-l border-[var(--mote-border)] pl-1.5">
                  {moveDestinations.map((dest) => (
                    <button
                      key={dest.id ?? '__root'}
                      type="button"
                      onClick={() => onMoveTo(dest.id)}
                      className="block w-full truncate rounded-[7px] px-2 py-1 text-left text-[11px] text-[var(--mote-fg)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                    >
                      {dest.name}
                    </button>
                  ))}
                </div>
              )}
              <div className="my-1 border-t border-[var(--mote-border)]" />
              <button
                type="button"
                onClick={onDelete}
                className="flex w-full items-center gap-2 rounded-[9px] px-2.5 py-1.5 text-left text-red-600 hover:bg-red-500/10 dark:text-red-400 cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" /> Move to Trash
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

export default function HiddenSpaceView({ useGlobalTopbar = false }: { useGlobalTopbar?: boolean }) {
  const { api, workspace, canGoBack, goBack, navigate, refreshWorkspace, pushToast, prefetchNote } = useWorkspace();
  const [currentFolderId, setCurrentFolderId] = useState<string | null>(null);
  const [filterKind, setFilterKind] = useState<FilterKind>('all');
  const [search, setSearch] = useState('');
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [folderDraft, setFolderDraft] = useState('');
  const [confirmPurgeTrash, setConfirmPurgeTrash] = useState(false);
  const [newMenuOpen, setNewMenuOpen] = useState(false);
  const [openRowMenuId, setOpenRowMenuId] = useState<string | null>(null);
  const [moveMenuRowId, setMoveMenuRowId] = useState<string | null>(null);
  const [renamingRow, setRenamingRow] = useState<{ kind: WorkspaceEntityKind; id: string; draft: string } | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const newMenuRef = useRef<HTMLDivElement | null>(null);

  // Cmd+F focuses scoped Hidden Search
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        searchRef.current?.focus();
      } else if (e.key === 'Escape') {
        setNewMenuOpen(false);
        setOpenRowMenuId(null);
        setMoveMenuRowId(null);
        setRenamingRow(null);
        setConfirmPurgeTrash(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  useEffect(() => {
    if (!newMenuOpen && !openRowMenuId) return;
    const onDown = (e: MouseEvent) => {
      if (newMenuOpen && newMenuRef.current && !newMenuRef.current.contains(e.target as Node)) setNewMenuOpen(false);
      if (openRowMenuId) {
        setOpenRowMenuId(null);
        setMoveMenuRowId(null);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [newMenuOpen, openRowMenuId]);

  const folderChain = useMemo(() => buildFolderChain(currentFolderId, workspace?.folders), [currentFolderId, workspace?.folders]);
  const currentFolder = folderChain.length > 0 ? folderChain[folderChain.length - 1] : null;
  const q = search.trim().toLowerCase();

  const hiddenFolders = useMemo(() => (workspace?.folders || []).filter((f) => {
    if (f.deleted_at || !f.effective_hidden) return false;
    if (q) return f.name.toLowerCase().includes(q);
    if (currentFolderId) return f.parent_id === currentFolderId;
    return !(f.parent_id && workspace?.folders.some((p) => p.id === f.parent_id && p.effective_hidden));
  }), [currentFolderId, q, workspace?.folders]);

  const hiddenNotes = useMemo(() => (workspace?.notes || []).filter((n) => {
    if (n.deleted_at || !n.effective_hidden || n.database_id) return false;
    if (q) return (n.title || '').toLowerCase().includes(q) || (n.excerpt || '').toLowerCase().includes(q);
    if (currentFolderId) return n.folder_id === currentFolderId;
    return !(n.folder_id && workspace?.folders.some((f) => f.id === n.folder_id && f.effective_hidden));
  }), [currentFolderId, q, workspace?.folders, workspace?.notes]);

  const hiddenCols = useMemo(() => (workspace?.databases || []).filter(
    (d) => !d.deleted_at && d.hidden_at && (!q || d.name.toLowerCase().includes(q)) && (!currentFolderId || d.folder_id === currentFolderId),
  ), [currentFolderId, q, workspace?.databases]);

  const hiddenBoards = useMemo(() => (workspace?.whiteboards || []).filter(
    (w) => !w.deleted_at && !w.is_embedded && w.hidden_at && (!q || w.title.toLowerCase().includes(q)) && (!currentFolderId || w.folder_id === currentFolderId),
  ), [currentFolderId, q, workspace?.whiteboards]);

  const hiddenTrashItems = useMemo<HiddenTrashItem[]>(() => {
    const items: HiddenTrashItem[] = [];
    for (const n of workspace?.notes || []) if (n.deleted_at && n.effective_hidden) items.push({ kind: 'note', id: n.id, title: n.title || 'Untitled' });
    for (const f of workspace?.folders || []) if (f.deleted_at && f.effective_hidden) items.push({ kind: 'folder', id: f.id, title: f.name });
    for (const c of workspace?.databases || []) if (c.deleted_at && c.hidden_at) items.push({ kind: 'collection', id: c.id, title: c.name });
    const seen = new Set<string>();
    for (const w of [...(workspace?.deleted_whiteboards || []), ...(workspace?.whiteboards || [])]) {
      if (!w.deleted_at || !w.hidden_at || seen.has(w.id)) continue;
      seen.add(w.id);
      items.push({ kind: 'whiteboard', id: w.id, title: w.title });
    }
    return items;
  }, [workspace?.databases, workspace?.deleted_whiteboards, workspace?.folders, workspace?.notes, workspace?.whiteboards]);

  const hiddenTrashTotal = hiddenTrashItems.length;
  const totalVisibleAllKinds = hiddenFolders.length + hiddenNotes.length + hiddenBoards.length + hiddenCols.length;
  const populatedKindsCount = [hiddenFolders, hiddenNotes, hiddenBoards, hiddenCols].filter((l) => l.length > 0).length;

  const createHiddenEntity = async (kind: 'note' | 'whiteboard' | 'collection') => {
    setNewMenuOpen(false);
    try {
      if (kind === 'note') {
        const created = await api.createNote({ title: '', folder_id: currentFolderId, hidden: true });
        await refreshWorkspace();
        navigate({ kind: 'note', noteId: created.id });
      } else if (kind === 'whiteboard') {
        const created = await api.createWhiteboard({ title: 'Private Canvas', folder_id: currentFolderId, hidden: true });
        await refreshWorkspace();
        navigate({ kind: 'whiteboard', whiteboardId: created.id });
      } else {
        const created = await api.createCollection({ name: 'Private Collection', folder_id: currentFolderId, hidden: true });
        await refreshWorkspace();
        navigate({ kind: 'collection', collectionId: created.id });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    }
  };

  const commitHiddenFolder = async () => {
    const name = folderDraft.trim();
    setCreatingFolder(false);
    setFolderDraft('');
    if (!name) return;
    try {
      await api.createFolder({ name, parent_id: currentFolderId, hidden: true });
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    }
  };

  const handleRestoreTrashItem = async (item: HiddenTrashItem) => {
    try {
      await restoreWorkspaceEntity(api, item.kind, item.id);
      await refreshWorkspace();
      pushToast({ kind: 'success', message: `Restored "${item.title}"` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Restore failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handlePurgeTrash = async () => {
    let failed = 0;
    let deleted = 0;
    for (const item of hiddenTrashItems) {
      try { await deleteWorkspaceEntity(api, item.kind, item.id, true); deleted++; } catch { failed++; }
    }
    setConfirmPurgeTrash(false);
    await refreshWorkspace();
    if (deleted === 0 && failed > 0) {
      pushToast({ kind: 'error', message: `Failed to empty Hidden Trash (${failed} item${failed === 1 ? '' : 's'} failed)` });
    } else if (failed > 0) {
      pushToast({ kind: 'info', message: `Deleted ${deleted} item${deleted === 1 ? '' : 's'} (${failed} failed)` });
    } else {
      pushToast({ kind: 'success', message: 'Hidden Trash emptied' });
    }
  };

  const handleUnhideRow = async (item: HiddenRowItem) => {
    try {
      await setWorkspaceEntityHidden(api, item.kind, item.id, false);
      await refreshWorkspace();
      pushToast({
        kind: 'undo',
        message: item.unhideMessage,
        onUndo: async () => {
          await setWorkspaceEntityHidden(api, item.kind, item.id, true);
          await refreshWorkspace();
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Unhide failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const allActiveHiddenFolders = useMemo(
    () => (workspace?.folders || []).filter((f) => !f.deleted_at && f.effective_hidden),
    [workspace?.folders],
  );

  const commitRenameRow = async () => {
    if (!renamingRow) return;
    const { kind, id, draft } = renamingRow;
    setRenamingRow(null);
    const trimmed = draft.trim();
    if (!trimmed) return;
    try {
      await renameWorkspaceEntity(api, kind, id, trimmed);
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Rename failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleMoveRow = async (item: HiddenRowItem, targetFolderId: string | null) => {
    setOpenRowMenuId(null);
    setMoveMenuRowId(null);
    if (item.kind === 'folder' && item.id === targetFolderId) return;
    try {
      await moveWorkspaceEntityToFolder(api, item.kind, item.id, targetFolderId);
      await refreshWorkspace();
      pushToast({ kind: 'success', message: 'Moved item' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Move failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleDeleteRow = async (item: HiddenRowItem) => {
    setOpenRowMenuId(null);
    try {
      await deleteWorkspaceEntity(api, item.kind, item.id);
      await refreshWorkspace();
      pushToast({
        kind: 'undo',
        message: `Moved "${item.title}" to Hidden Trash`,
        onUndo: async () => {
          await restoreWorkspaceEntity(api, item.kind, item.id);
          await refreshWorkspace();
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const activeRows = useMemo<HiddenRowItem[]>(() => {
    const rows: HiddenRowItem[] = [];
    if (filterKind === 'all' || filterKind === 'folders') {
      for (const f of hiddenFolders) {
        rows.push({ kind: 'folder', id: f.id, title: f.name, subtitle: 'Folder', updatedAt: f.updated_at, unhideMessage: `Unhid folder "${f.name}"`, onOpen: () => setCurrentFolderId(f.id) });
      }
    }
    if (filterKind === 'all' || filterKind === 'notes') {
      for (const n of hiddenNotes) {
        const title = n.title || 'Untitled';
        rows.push({
          kind: 'note',
          id: n.id,
          title,
          subtitle: n.excerpt ? n.excerpt : 'Note',
          truncateSubtitle: true,
          updatedAt: n.updated_at,
          unhideMessage: `Unhid "${title}"`,
          onOpen: () => navigate({ kind: 'note', noteId: n.id }),
          onHover: () => {
            preloadRouteChunk('note');
            void prefetchNote(n.id);
          },
        });
      }
    }
    if (filterKind === 'all' || filterKind === 'canvases') {
      for (const w of hiddenBoards) {
        rows.push({
          kind: 'whiteboard',
          id: w.id,
          title: w.title,
          subtitle: 'Canvas',
          updatedAt: w.updated_at,
          unhideMessage: `Unhid "${w.title}"`,
          onOpen: () => navigate({ kind: 'whiteboard', whiteboardId: w.id }),
          onHover: () => {
            preloadRouteChunk('whiteboard');
            void prefetchWhiteboard(api, w.id);
          },
        });
      }
    }
    if (filterKind === 'all' || filterKind === 'collections') {
      for (const c of hiddenCols) {
        rows.push({
          kind: 'collection',
          id: c.id,
          title: c.name,
          subtitle: 'Collection',
          updatedAt: c.updated_at,
          unhideMessage: `Unhid "${c.name}"`,
          onOpen: () => navigate({ kind: 'collection', collectionId: c.id }),
          onHover: () => preloadRouteChunk('collection'),
        });
      }
    }
    return rows;
  }, [api, filterKind, hiddenBoards, hiddenCols, hiddenFolders, hiddenNotes, navigate, prefetchNote]);

  const createActions = [
    { label: 'Note', icon: FilePlus, menuBadgeClass: 'bg-blue-500/12 text-blue-600 dark:bg-blue-400/16 dark:text-blue-300', emptyIconClass: 'text-blue-500 dark:text-blue-400', onClick: () => void createHiddenEntity('note') },
    { label: 'Canvas', icon: Shapes, menuBadgeClass: 'bg-violet-500/12 text-violet-600 dark:bg-violet-400/16 dark:text-violet-300', emptyIconClass: 'text-violet-500 dark:text-violet-400', onClick: () => void createHiddenEntity('whiteboard') },
    { label: 'Folder', icon: FolderPlus, menuBadgeClass: 'bg-amber-500/14 text-amber-600 dark:bg-amber-400/16 dark:text-amber-300', emptyIconClass: 'text-amber-500 dark:text-amber-400', onClick: () => { setNewMenuOpen(false); setCreatingFolder(true); } },
    { label: 'Collection', icon: Layers, menuBadgeClass: 'bg-emerald-500/12 text-emerald-600 dark:bg-emerald-400/16 dark:text-emerald-300', emptyIconClass: 'text-emerald-500 dark:text-emerald-400', onClick: () => void createHiddenEntity('collection') },
  ];

  return (
    <div data-mote-scroll="primary" className={`h-full overflow-y-auto px-6 pb-16 md:px-10 ${useGlobalTopbar ? 'pt-[80px]' : 'pt-5'}`}>
      {/* 1:1 main Topbar Left: `← Back › [eye-off 13px] Hidden [› folder chain]` */}
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full pr-3.5 pl-2.5 text-[12.5px] text-[var(--mote-muted)]">
          <button
            type="button"
            onClick={() => {
              if (currentFolderId) setCurrentFolderId(currentFolder?.parent_id ?? null);
              else if (canGoBack) goBack();
              else navigate({ kind: 'home' });
            }}
            className="inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ArrowLeft className="h-[13.5px] w-[13.5px]" />
            <span>Back</span>
          </button>
          <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
          <button
            type="button"
            onClick={() => { setCurrentFolderId(null); if (filterKind === 'trash') setFilterKind('all'); }}
            className={`inline-flex items-center gap-1.5 cursor-pointer ${!currentFolder ? 'font-semibold text-[var(--mote-fg)]' : 'hover:text-[var(--mote-fg)]'}`}
          >
            <EyeOff className="h-[13px] w-[13px] shrink-0" />
            <span>Hidden</span>
          </button>
          {folderChain.map((f, idx) => (
            <React.Fragment key={f.id}>
              <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
              <button
                type="button"
                onClick={() => setCurrentFolderId(f.id)}
                className={`max-w-[140px] truncate cursor-pointer ${idx === folderChain.length - 1 ? 'font-semibold text-[var(--mote-fg)]' : 'hover:text-[var(--mote-fg)]'}`}
              >
                {f.name}
              </button>
            </React.Fragment>
          ))}
        </div>
      </TopbarLeft>

      {/* 1:1 main Topbar Right: single glass pill with `Trash (N)` (when >0) + `+ New` dropdown */}
      <TopbarRight enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag relative inline-flex h-[34px] items-center gap-1 rounded-full px-1.5 text-[12.5px]">
          {hiddenTrashTotal > 0 && (
            <>
              <button
                type="button"
                onClick={() => setFilterKind(filterKind === 'trash' ? 'all' : 'trash')}
                className={`mote-nav-row inline-flex h-[26px] items-center gap-1.5 rounded-full px-2.5 cursor-pointer ${
                  filterKind === 'trash' ? 'mote-nav-row-active font-medium text-[var(--mote-fg)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                }`}
              >
                <Trash2 className="h-[13px] w-[13px]" />
                <span>Trash ({hiddenTrashTotal})</span>
              </button>
              <span className="h-[14px] w-[0.5px] bg-[var(--mote-border-strong)]" />
            </>
          )}

          <div ref={newMenuRef} className="relative">
            <button
              type="button"
              onClick={() => setNewMenuOpen((v) => !v)}
              className="inline-flex h-[26px] items-center gap-1 rounded-full px-2.5 font-medium text-[var(--mote-fg)] hover:bg-black/[0.06] dark:hover:bg-white/[0.08] cursor-pointer"
            >
              <Plus className="h-[13.5px] w-[13.5px]" />
              <span>New</span>
              <ChevronDown className={`h-3 w-3 opacity-60 transition-transform ${newMenuOpen ? 'rotate-180' : ''}`} />
            </button>
            <AnimatedOverlay open={newMenuOpen} variant="pop-in" role="menu" className="mote-glass-popover absolute top-full right-0 z-40 mt-2 w-[244px] rounded-[18px] p-2 text-[12.5px]">
              {currentFolder && (
                <div className="mb-1.5 flex items-center gap-1.5 px-1.5 pt-0.5 text-[11px] font-medium text-[var(--mote-muted)]">
                  <Folder className="h-3 w-3 shrink-0 opacity-75" />
                  <span className="truncate">In {currentFolder.name}</span>
                </div>
              )}
              <div className="grid grid-cols-2 gap-1.5">
                {createActions.map((act) => {
                  const Icon = act.icon;
                  return (
                    <button
                      key={act.label}
                      type="button"
                      role="menuitem"
                      onClick={act.onClick}
                      className="mote-pressable flex flex-col items-start gap-1.5 rounded-[12px] border border-transparent bg-black/[0.025] px-2.5 py-2 text-left transition-colors hover:border-[var(--mote-border-strong)] hover:bg-[var(--mote-wash-hover)] dark:bg-white/[0.035] cursor-pointer"
                    >
                      <span className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-[8px] ${act.menuBadgeClass}`}>
                        <Icon className="h-[15px] w-[15px]" />
                      </span>
                      <span className="font-medium text-[var(--mote-fg)]">{act.label}</span>
                    </button>
                  );
                })}
              </div>
            </AnimatedOverlay>
          </div>
        </div>
      </TopbarRight>

      <div className="mx-auto max-w-[840px]">
        {/* Header Row: bare 20px EyeOff + "Hidden" (22px bold) + count pill Left | 248px search pill Right */}
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <EyeOff className="h-5 w-5 shrink-0 text-[var(--mote-muted)]" />
            <h1 className="text-[22px] font-bold tracking-[-0.02em] text-[var(--mote-fg)]">
              {filterKind === 'trash' ? 'Hidden Trash' : currentFolder ? currentFolder.name : 'Hidden'}
            </h1>
            <span className="rounded-full bg-zinc-500/12 px-2 py-0.5 text-[11.5px] font-medium tabular-nums text-[var(--mote-muted)]">
              {filterKind === 'trash' ? hiddenTrashTotal : totalVisibleAllKinds}
            </span>
          </div>

          <div className="mote-glass-pill mote-glass-input flex h-[34px] w-[248px] items-center gap-2 rounded-full px-3">
            <Search className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-muted)]" />
            <input
              ref={searchRef}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search hidden items…"
              className="min-w-0 flex-1 bg-transparent text-[12.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/75"
            />
            {search && (
              <button type="button" aria-label="Clear search" onClick={() => setSearch('')} className="mote-fade-in text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
        </div>

        {/* Spring-Gliding Glass Filter Pills (shown when >= 2 kinds exist or when viewing Trash) */}
        {(populatedKindsCount >= 2 || filterKind === 'trash') && (
          <div className="mb-4 flex flex-wrap items-center gap-1.5">
            <SegmentedGlassPill
              ariaLabel="Filter hidden items"
              value={filterKind === 'trash' ? 'all' : filterKind}
              onChange={(next) => setFilterKind(next)}
              heightClass="h-[32px]"
              defaultButtonClass="px-3 text-[12px]"
              activeTextClass="font-medium text-[var(--mote-fg)]"
              inactiveTextClass="text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
              options={[
                { id: 'all', label: 'All' },
                { id: 'folders', label: 'Folders' },
                { id: 'notes', label: 'Notes' },
                { id: 'canvases', label: 'Canvases' },
                { id: 'collections', label: 'Collections' },
              ]}
            />
          </div>
        )}

        {creatingFolder && (
          <div className="mote-card mote-focus-card mote-pop-in mb-4 flex items-center gap-2.5 rounded-[18px] px-4 py-2.5 text-sm">
            <div className="flex h-[30px] w-[30px] shrink-0 items-center justify-center rounded-[8px] bg-blue-500/12 text-blue-600 dark:text-blue-400">
              <Folder className="h-4 w-4" />
            </div>
            <input
              autoFocus
              value={folderDraft}
              onChange={(e) => setFolderDraft(e.target.value)}
              onBlur={() => void commitHiddenFolder()}
              onKeyDown={(e) => {
                if (e.key === 'Enter') { e.preventDefault(); void commitHiddenFolder(); }
                else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setCreatingFolder(false); setFolderDraft(''); }
              }}
              placeholder="New hidden folder name…"
              className="min-w-0 flex-1 bg-transparent text-[13.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/60"
            />
            <div className="flex shrink-0 items-center gap-1">
              <button type="button" title="Cancel (Esc)" onMouseDown={(e) => e.preventDefault()} onClick={() => { setCreatingFolder(false); setFolderDraft(''); }} className="inline-flex h-[24px] items-center rounded-full px-2.5 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                Cancel
              </button>
              <button type="button" title="Create folder (↵)" disabled={!folderDraft.trim()} onMouseDown={(e) => e.preventDefault()} onClick={() => void commitHiddenFolder()} className="inline-flex h-[24px] items-center rounded-full bg-[var(--mote-accent)] px-2.5 text-[11.5px] font-medium text-white hover:opacity-92 disabled:opacity-40 cursor-pointer">
                Create
              </button>
            </div>
          </div>
        )}

        {/* Hidden Trash View */}
        {filterKind === 'trash' ? (
          <div key="hidden-trash" className="mote-view-in space-y-3 text-xs">
            {hiddenTrashTotal > 0 && (
              <div className="flex items-center justify-between">
                <span className="text-[var(--mote-muted)]">{hiddenTrashTotal} deleted private item(s)</span>
                {!confirmPurgeTrash ? (
                  <button type="button" onClick={() => setConfirmPurgeTrash(true)} className="rounded-full bg-red-500/12 px-3.5 py-1.5 font-medium text-red-600 dark:text-red-400 cursor-pointer">
                    Empty Hidden Trash
                  </button>
                ) : (
                  <div className="flex items-center gap-2">
                    <span className="text-red-500">Permanently delete all?</span>
                    <button type="button" autoFocus onClick={() => setConfirmPurgeTrash(false)} className="mote-glass-pill rounded-full px-3 py-1 cursor-pointer">
                      Cancel
                    </button>
                    <button type="button" onClick={() => void handlePurgeTrash()} className="rounded-full bg-red-600 px-3 py-1 font-medium text-white cursor-pointer">
                      Delete Forever
                    </button>
                  </div>
                )}
              </div>
            )}
            {hiddenTrashTotal === 0 ? (
              <div className="mote-card flex flex-col items-center gap-3 rounded-[22px] py-16 text-center text-sm text-[var(--mote-muted)]">
                <span>Hidden Trash is empty.</span>
                <button type="button" onClick={() => setFilterKind('all')} className="mote-glass-pill rounded-full px-3.5 py-1.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer">
                  Back to Hidden
                </button>
              </div>
            ) : (
              <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
                {hiddenTrashItems.map((item) => (
                  <HiddenTrashRow key={`${item.kind}:${item.id}`} item={item} onRestore={(it) => void handleRestoreTrashItem(it)} />
                ))}
              </div>
            )}
          </div>
        ) : activeRows.length === 0 ? (
          /* 1:1 main Empty State: 52×52 circular icon badge + "No hidden items" + direct CTAs */
          <div className="flex flex-col items-center justify-center py-20 text-center">
            <div className="mb-3.5 flex h-[52px] w-[52px] items-center justify-center rounded-full bg-zinc-500/10 text-[var(--mote-muted)]">
              <EyeOff className="h-6 w-6 opacity-75" />
            </div>
            <h2 className="text-[15px] font-semibold text-[var(--mote-fg)]">
              {q ? `No hidden items matching “${search}”` : 'No hidden items'}
            </h2>
            <p className="mt-1 max-w-sm text-[12.5px] text-[var(--mote-muted)]">
              Private notes, folders, collections, and canvases stay out of Home, default search, and Graph.
            </p>
            {!q && (
              <div className="mt-5 flex flex-wrap items-center justify-center gap-2">
                {createActions.map((act) => {
                  const Icon = act.icon;
                  return (
                    <button
                      key={act.label}
                      type="button"
                      onClick={act.onClick}
                      className="mote-glass-pill mote-pressable inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[12.5px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
                    >
                      <Icon className={`h-3.5 w-3.5 ${act.emptyIconClass}`} />
                      <span>{act.label}</span>
                    </button>
                  );
                })}
              </div>
            )}
          </div>
        ) : (
          /* GlassCard (rounded-[22px]) with min-h-[56px] rows & 34×34 semantic icon badges */
          <div key={`hidden:${filterKind}:${currentFolderId || ''}`} className="mote-card mote-view-in divide-y divide-[var(--mote-border)] rounded-[22px]">
            {activeRows.map((item) => {
              const menuKey = `${ENTITY_META[item.kind].menuPrefix}:${item.id}`;
              const moveDests = [
                { id: null, name: 'Hidden Root' },
                ...allActiveHiddenFolders
                  .filter((f) => !(item.kind === 'folder' && f.id === item.id))
                  .map((f) => ({ id: f.id, name: f.name })),
              ];
              return (
                <HiddenActiveRow
                  key={`${item.kind}:${item.id}`}
                  item={item}
                  menuOpen={openRowMenuId === menuKey}
                  renamingDraft={renamingRow?.kind === item.kind && renamingRow.id === item.id ? renamingRow.draft : null}
                  moveDestinations={moveDests}
                  moveOpen={moveMenuRowId === menuKey}
                  onToggleMenu={() => {
                    setMoveMenuRowId(null);
                    setOpenRowMenuId(openRowMenuId === menuKey ? null : menuKey);
                  }}
                  onToggleMove={() => setMoveMenuRowId(moveMenuRowId === menuKey ? null : menuKey)}
                  onStartRename={() => {
                    setOpenRowMenuId(null);
                    setMoveMenuRowId(null);
                    setRenamingRow({ kind: item.kind, id: item.id, draft: item.title });
                  }}
                  onRenameChange={(draft) => setRenamingRow((prev) => (prev ? { ...prev, draft } : null))}
                  onRenameCommit={() => void commitRenameRow()}
                  onRenameCancel={() => setRenamingRow(null)}
                  onMoveTo={(fid) => void handleMoveRow(item, fid)}
                  onUnhide={() => void handleUnhideRow(item)}
                  onDelete={() => void handleDeleteRow(item)}
                />
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  CheckSquare,
  ChevronDown,
  ChevronRight,
  Copy,
  EyeOff,
  FileText,
  Files,
  Folder,
  FolderInput,
  FolderPlus,
  Hash,
  Home,
  Layers,
  LayoutGrid,
  Link2,
  List,
  MoreHorizontal,
  Pin,
  Plus,
  Shapes,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import { DndContext, closestCenter, type DragEndEvent } from '@dnd-kit/core';
import { SortableContext, arrayMove, rectSortingStrategy, verticalListSortingStrategy } from '@dnd-kit/sortable';
import { useWorkspace } from '../state/useWorkspace';
import { formatRelativeTime, tagColorClass, unwrapPropValue } from '../utils/format';
import { adaptSvgForDarkMode } from './whiteboard/canvasEngine';
import { MoveToFolderModal } from '../components/MoveToFolderModal';
import { SortableSurface, useMoteDndSensors } from '../components/DndPrimitives';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { SEMANTIC_COLORS, parsePropertyConfig, resolveOption } from './collections/collectionQuery';

type BatchItemKey = `note:${string}` | `board:${string}` | `col:${string}` | `folder:${string}`;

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
    createAndOpenWhiteboard,
    prefetchNote,
  } = useWorkspace();

  const [creatingFolder, setCreatingFolder] = useState(false);
  const [folderDraft, setFolderDraft] = useState('');
  const [selectedKeys, setSelectedKeys] = useState<Set<BatchItemKey>>(new Set());
  const [batchMode, setBatchMode] = useState(false);
  const [templateMenuOpen, setTemplateMenuOpen] = useState(false);
  const [cardMenu, setCardMenu] = useState<{ kind: 'note' | 'board' | 'col' | 'folder'; id: string; label: string; pinned?: boolean } | null>(null);
  const [moveModal, setMoveModal] = useState<{ items: Array<{ kind: 'note' | 'board' | 'col' | 'folder'; id: string }>; title: string } | null>(null);
  const dndSensors = useMoteDndSensors();
  const menuRef = useRef<HTMLDivElement | null>(null);

  const viewMode = prefs.home_view_mode || 'grid';
  const sortMode = prefs.home_sort_mode || 'updated';

  useEffect(() => {
    const onNewFolderDraft = () => setCreatingFolder(true);
    window.addEventListener('mote:new-folder-draft', onNewFolderDraft);
    return () => window.removeEventListener('mote:new-folder-draft', onNewFolderDraft);
  }, []);

  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (cardMenu && menuRef.current && !menuRef.current.contains(e.target as Node)) setCardMenu(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (cardMenu) setCardMenu(null);
        else if (templateMenuOpen) setTemplateMenuOpen(false);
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
  }, [batchMode, cardMenu, templateMenuOpen]);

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

  const noteTemplates = useMemo(
    () => (workspace?.templates || []).filter((t) => !t.deleted_at && !t.database_id),
    [workspace?.templates],
  );

  const subfolders = useMemo(() => {
    if (filter !== 'all' || tag) return [];
    return (workspace?.folders || []).filter(
      (f) => !f.deleted_at && !f.effective_hidden && (f.parent_id ?? null) === (folderId ?? null),
    );
  }, [filter, folderId, tag, workspace?.folders]);

  const collections = useMemo(() => {
    if (filter !== 'all' || tag) return [];
    return (workspace?.databases || []).filter(
      (d) => !d.deleted_at && !d.hidden_at && (d.folder_id ?? null) === (folderId ?? null),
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
    const list = (workspace?.notes || []).filter((n) => {
      if (n.deleted_at || n.effective_hidden || n.database_id) return false;
      if (tag) return n.tags?.includes(tag);
      if (filter === 'favorites') return Boolean(n.pinned);
      if (filter === 'tags') return n.tags?.length > 0;
      return (n.folder_id ?? null) === (folderId ?? null);
    });
    const manualIdx = new Map((prefs.manual_order || []).map((id, i) => [id, i]));
    return [...list].sort((a, b) => {
      if (sortMode === 'manual') {
        const ia = manualIdx.get(a.id) ?? 999999;
        const ib = manualIdx.get(b.id) ?? 999999;
        if (ia !== ib) return ia - ib;
      }
      if (sortMode === 'title') return (a.title || '').localeCompare(b.title || '');
      if (sortMode === 'created') return b.created_at - a.created_at;
      return b.updated_at - a.updated_at;
    });
  }, [filter, folderId, prefs.manual_order, sortMode, tag, workspace?.notes]);

  // Accurate folder item count (notes + canvases + collections + child folders)
  const folderItemCount = (fid: string): number => {
    const nCount = (workspace?.notes || []).filter((n) => !n.deleted_at && !n.effective_hidden && !n.database_id && n.folder_id === fid).length;
    const wCount = (workspace?.whiteboards || []).filter((w) => !w.deleted_at && !w.is_embedded && !w.hidden_at && w.folder_id === fid).length;
    const cCount = (workspace?.databases || []).filter((d) => !d.deleted_at && !d.hidden_at && d.folder_id === fid).length;
    const fCount = (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden && f.parent_id === fid).length;
    return nCount + wCount + cCount + fCount;
  };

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
      ...collections.map((c) => `col:${c.id}` as BatchItemKey),
      ...whiteboards.map((w) => `board:${w.id}` as BatchItemKey),
      ...notes.map((n) => `note:${n.id}` as BatchItemKey),
    ];
    setSelectedKeys(new Set(keys));
  };

  const handleBatchDelete = async () => {
    const items = parseBatchKeys();
    if (items.length === 0) return;
    for (const it of items) {
      if (it.kind === 'note') await api.deleteNote(it.id).catch(() => {});
      else if (it.kind === 'board') await api.deleteWhiteboard(it.id).catch(() => {});
      else if (it.kind === 'col') await api.deleteCollection(it.id).catch(() => {});
      else await api.deleteFolder(it.id).catch(() => {});
    }
    setSelectedKeys(new Set());
    setBatchMode(false);
    await refreshWorkspace();
    pushToast({
      kind: 'undo',
      message: `Moved ${items.length} item(s) to Trash`,
      onUndo: async () => {
        for (const it of items) {
          if (it.kind === 'note') await api.restoreNote(it.id).catch(() => {});
          else if (it.kind === 'board') await api.restoreWhiteboard(it.id).catch(() => {});
          else if (it.kind === 'col') await api.restoreCollection(it.id).catch(() => {});
          else await api.restoreFolder(it.id).catch(() => {});
        }
        await refreshWorkspace();
      },
    });
  };

  const handleBatchFavorite = async () => {
    const items = parseBatchKeys().filter((i) => i.kind === 'note' || i.kind === 'board');
    for (const it of items) {
      if (it.kind === 'note') await api.updateNote(it.id, { pinned: true }).catch(() => {});
      else await api.updateWhiteboard(it.id, { pinned: true }).catch(() => {});
    }
    await refreshWorkspace();
    pushToast({ kind: 'success', message: `Added ${items.length} item(s) to Favorites` });
  };

  const handleBatchHide = async () => {
    const items = parseBatchKeys();
    for (const it of items) {
      if (it.kind === 'note') await api.updateNote(it.id, { hidden: true }).catch(() => {});
      else if (it.kind === 'board') await api.updateWhiteboard(it.id, { hidden: true }).catch(() => {});
      else if (it.kind === 'col') await api.updateCollection(it.id, { hidden: true }).catch(() => {});
      else await api.updateFolder(it.id, { hidden: true }).catch(() => {});
    }
    setSelectedKeys(new Set());
    setBatchMode(false);
    await refreshWorkspace();
    pushToast({ kind: 'info', message: `Moved ${items.length} item(s) to Hidden Space` });
  };

  const handleMoveItems = async (items: Array<{ kind: 'note' | 'board' | 'col' | 'folder'; id: string }>, targetFolderId: string | null) => {
    for (const it of items) {
      if (it.kind === 'note') await api.updateNote(it.id, targetFolderId ? { folder_id: targetFolderId } : { clear_folder: true }).catch(() => {});
      else if (it.kind === 'board') await api.updateWhiteboard(it.id, { folder_id: targetFolderId }).catch(() => {});
      else if (it.kind === 'col') await api.updateCollection(it.id, { folder_id: targetFolderId }).catch(() => {});
      else if (it.id !== targetFolderId) await api.updateFolder(it.id, targetFolderId ? { parent_id: targetFolderId } : { clear_parent: true }).catch(() => {});
    }
    setSelectedKeys(new Set());
    setBatchMode(false);
    await refreshWorkspace();
    pushToast({ kind: 'success', message: `Moved ${items.length} item(s)` });
  };

  const handleManualDragEnd = (ev: DragEndEvent) => {
    const { active, over } = ev;
    if (!over || active.id === over.id) return;
    const ids = notes.map((n) => n.id);
    const oldIndex = ids.indexOf(String(active.id));
    const newIndex = ids.indexOf(String(over.id));
    if (oldIndex < 0 || newIndex < 0) return;
    const next = arrayMove(ids, oldIndex, newIndex);
    void updatePrefs({ home_sort_mode: 'manual', manual_order: next });
  };

  const headingTitle = tag
    ? `#${tag}`
    : filter === 'favorites'
      ? 'Favorites'
      : filter === 'tags'
        ? 'Tags'
        : currentFolder
          ? currentFolder.name
          : 'Workspace';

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

  const totalBrowseItems = subfolders.length + collections.length + whiteboards.length + notes.length;

  const browseRightControls = (
    <div className="mote-glass-pill inline-flex h-[34px] items-center gap-1 rounded-full px-1.5 text-xs">
      <select
        value={sortMode}
        onChange={(e) => void updatePrefs({ home_sort_mode: e.target.value as 'updated' | 'created' | 'title' | 'manual' })}
        className="h-[26px] rounded-full bg-transparent px-2 text-xs text-[var(--mote-fg)] outline-none hover:bg-[var(--mote-wash-hover)] cursor-pointer"
      >
        <option value="updated">Updated</option>
        <option value="created">Created</option>
        <option value="title">Title</option>
        <option value="manual">Manual</option>
      </select>

      <div className="h-3.5 w-px bg-[var(--mote-border)]" />

      <div className="inline-flex h-[26px] items-center gap-0.5 rounded-full p-0.5">
        <button
          type="button"
          title="Grid view"
          onClick={() => void updatePrefs({ home_view_mode: 'grid' })}
          className={`inline-flex h-[22px] w-[24px] items-center justify-center rounded-full cursor-pointer ${
            viewMode === 'grid' ? 'mote-glass-bubble text-[var(--mote-fg)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
          }`}
        >
          <LayoutGrid className="h-3.5 w-3.5" />
        </button>
        <button
          type="button"
          title="List view"
          onClick={() => void updatePrefs({ home_view_mode: 'list' })}
          className={`inline-flex h-[22px] w-[24px] items-center justify-center rounded-full cursor-pointer ${
            viewMode === 'list' ? 'mote-glass-bubble text-[var(--mote-fg)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
          }`}
        >
          <List className="h-3.5 w-3.5" />
        </button>
      </div>

      <div className="h-3.5 w-px bg-[var(--mote-border)]" />

      <button
        type="button"
        onClick={() => {
          setBatchMode((v) => !v);
          setSelectedKeys(new Set());
        }}
        className={`inline-flex h-[26px] items-center gap-1 rounded-full px-2.5 text-xs cursor-pointer ${
          batchMode
            ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
            : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
        }`}
      >
        <CheckSquare className="h-3.5 w-3.5" />
        <span>Select</span>
      </button>

      {noteTemplates.length > 0 && (
        <div className="relative">
          <button
            type="button"
            aria-label="New note from template"
            onClick={() => setTemplateMenuOpen((v) => !v)}
            className="inline-flex h-[26px] items-center gap-1 rounded-full px-2 text-xs text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <Files className="h-3.5 w-3.5" />
            <ChevronDown className="h-3 w-3 opacity-70" />
          </button>
          {templateMenuOpen && (
            <div className="mote-glass mote-pop-in absolute right-0 top-full z-40 mt-2 w-56 rounded-[18px] p-1.5 text-xs">
              <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
                Note Templates
              </div>
              {noteTemplates.map((tpl) => (
                <button
                  key={tpl.id}
                  type="button"
                  onClick={async () => {
                    setTemplateMenuOpen(false);
                    const created = await api.instantiateTemplate(tpl.id, { folder_id: folderId });
                    await refreshWorkspace();
                    navigate({ kind: 'note', noteId: created.id });
                  }}
                  className="flex w-full items-center gap-2 rounded-xl px-2.5 py-1.5 text-left hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  <Files className="h-3.5 w-3.5 text-[var(--mote-accent)]" />
                  <span className="truncate">{tpl.name}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );

  return (
    <div
      data-mote-scroll="primary"
      className={`h-full overflow-y-auto px-8 pb-24 ${useGlobalTopbar ? 'pt-[74px]' : 'pt-4'}`}
    >
      {/* Floating Liquid Glass Left Topbar Capsule (1:1 main/topbar.go renderBrowseTopBar) */}
      <TopbarLeft enabled={useGlobalTopbar}>
        {!currentFolder && !tag && filter !== 'tags' ? (
          <div className="mote-glass-pill inline-flex h-[34px] items-center gap-0.5 rounded-full p-[3px] text-xs">
            <button
              type="button"
              onClick={() => navigate({ kind: 'home', filter: 'all' })}
              className={`h-full rounded-full px-3.5 transition-all cursor-pointer ${
                filter === 'all'
                  ? 'mote-glass-bubble font-semibold text-[var(--mote-fg)]'
                  : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
              }`}
            >
              All
            </button>
            <button
              type="button"
              onClick={() => navigate({ kind: 'home', filter: 'favorites' })}
              className={`h-full rounded-full px-3.5 transition-all cursor-pointer ${
                filter === 'favorites'
                  ? 'mote-glass-bubble font-semibold text-[var(--mote-fg)]'
                  : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
              }`}
            >
              Favorites
            </button>
          </div>
        ) : (
          <div className="flex min-w-0 items-center gap-2">
            <div className="mote-glass-pill inline-flex h-[34px] min-w-0 items-center gap-1 rounded-full px-3.5 text-xs text-[var(--mote-muted)]">
              <button
                type="button"
                onClick={() => navigate({ kind: 'home' })}
                className="shrink-0 rounded-full px-1 py-0.5 hover:text-[var(--mote-fg)] cursor-pointer"
              >
                Workspace
              </button>
              {folderChain.map((f, idx) => (
                <React.Fragment key={f.id}>
                  <ChevronRight className="h-3 w-3 shrink-0 opacity-45" />
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'home', folderId: f.id })}
                    className={`truncate rounded-full px-1 py-0.5 cursor-pointer ${
                      idx === folderChain.length - 1
                        ? 'font-semibold text-[var(--mote-fg)]'
                        : 'hover:text-[var(--mote-fg)]'
                    }`}
                  >
                    {f.name}
                  </button>
                </React.Fragment>
              ))}
              {!currentFolder && (tag || filter === 'tags') && (
                <>
                  <ChevronRight className="h-3 w-3 shrink-0 opacity-45" />
                  <span className="truncate font-semibold text-[var(--mote-fg)]">{headingTitle}</span>
                </>
              )}
            </div>
            {currentFolder && (
              <span className="shrink-0 text-xs text-[var(--mote-muted)]">
                {totalBrowseItems} {totalBrowseItems === 1 ? 'item' : 'items'}
              </span>
            )}
          </div>
        )}
      </TopbarLeft>

      {/* Floating Liquid Glass Right Topbar Capsule (Sort · Grid/List · Select) */}
      <TopbarRight enabled={useGlobalTopbar}>{browseRightControls}</TopbarRight>

      <div className="mx-auto max-w-[1120px]">
        {/* Compact fallback header only when inside Split View (not using global floating pills) */}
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
              <h1 className="text-xl font-bold tracking-tight">{headingTitle}</h1>
            </div>
            {browseRightControls}
          </div>
        )}

        {/* Custom Home Note Pin Card */}
        {homeNote && (
          <div
            onClick={() => navigate({ kind: 'note', noteId: homeNote.id })}
            className="mote-card mb-6 flex cursor-pointer items-center justify-between gap-3 rounded-2xl border-[var(--mote-accent)]/35 px-4 py-3 hover:border-[var(--mote-accent)]"
          >
            <div className="flex min-w-0 items-center gap-3">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
                <Home className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-accent)]">Home Note</div>
                <div className="truncate text-sm font-semibold">{homeNote.title || 'Untitled'}</div>
              </div>
            </div>
            <span className="shrink-0 text-xs text-[var(--mote-accent)]">Open →</span>
          </div>
        )}

        {/* Full Multi-Entity Batch Action Bar */}
        {batchMode && (
          <div className="mote-glass mb-4 flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-2 text-xs">
            <div className="flex items-center gap-3">
              <span className="font-semibold">{selectedKeys.size} selected</span>
              <button type="button" onClick={selectAllVisible} className="text-[var(--mote-accent)] hover:underline cursor-pointer">
                Select all
              </button>
            </div>
            <div className="flex items-center gap-1.5">
              <button
                type="button"
                disabled={selectedKeys.size === 0}
                onClick={() => void handleBatchFavorite()}
                className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 disabled:opacity-35 cursor-pointer"
              >
                <Star className="h-3.5 w-3.5" /> Favorite
              </button>
              <button
                type="button"
                disabled={selectedKeys.size === 0}
                onClick={() => setMoveModal({ items: parseBatchKeys(), title: `Move ${selectedKeys.size} item(s)` })}
                className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 disabled:opacity-35 cursor-pointer"
              >
                <FolderInput className="h-3.5 w-3.5" /> Move…
              </button>
              <button
                type="button"
                disabled={selectedKeys.size === 0}
                onClick={() => void handleBatchHide()}
                className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 disabled:opacity-35 cursor-pointer"
              >
                <EyeOff className="h-3.5 w-3.5" /> Hide
              </button>
              <button
                type="button"
                disabled={selectedKeys.size === 0}
                onClick={() => void handleBatchDelete()}
                className="inline-flex items-center gap-1 rounded-lg bg-red-500/15 px-2.5 py-1 font-medium text-red-600 dark:text-red-400 disabled:opacity-35 cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" /> Move to Trash
              </button>
              <button
                type="button"
                onClick={() => {
                  setSelectedKeys(new Set());
                  setBatchMode(false);
                }}
                className="rounded-lg p-1 text-[var(--mote-muted)] cursor-pointer"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        )}

        {/* Tags overview bar when in tags filter */}
        {filter === 'tags' && (
          <div className="mb-6 flex flex-wrap gap-2">
            {(workspace?.tags || []).map((t) => (
              <div
                key={t.id}
                className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium ${tagColorClass(t.label)}`}
              >
                <button
                  type="button"
                  onClick={() => navigate({ kind: 'home', tag: t.label })}
                  className="inline-flex items-center gap-1 cursor-pointer"
                >
                  <Hash className="h-3 w-3" />
                  <span>{t.label}</span>
                  <span className="opacity-65">({t.count})</span>
                </button>
                <button
                  type="button"
                  title={`Delete tag #${t.label}`}
                  onClick={async () => {
                    await api.deleteTag(t.label);
                    await refreshWorkspace();
                    pushToast({ kind: 'success', message: `Removed tag #${t.label}` });
                  }}
                  className="ml-0.5 opacity-60 hover:opacity-100 cursor-pointer"
                >
                  <X className="h-3 w-3" />
                </button>
              </div>
            ))}
          </div>
        )}

        {/* Inline zero-persistence folder draft */}
        {creatingFolder && (
          <div className="mote-card mb-4 flex items-center gap-2 rounded-xl px-3.5 py-2.5">
            <Folder className="h-4 w-4 text-[var(--mote-accent)]" />
            <input
              autoFocus
              value={folderDraft}
              onChange={(e) => setFolderDraft(e.target.value)}
              onBlur={() => void commitFolder()}
              onKeyDown={(e) => {
                if (e.key === 'Enter') void commitFolder();
                else if (e.key === 'Escape') {
                  setCreatingFolder(false);
                  setFolderDraft('');
                }
              }}
              placeholder="Folder name…"
              className="flex-1 bg-transparent text-sm outline-none"
            />
          </div>
        )}

        {/* Unified 5:6 Liquid Glass Craft Gallery Grid (Folders, Collections, Canvases & Notes share 5:6 footprint) */}
        {totalBrowseItems === 0 ? (
          <div className="mote-card flex flex-col items-center justify-center rounded-[22px] py-16 text-center">
            {filter === 'favorites' ? (
              <>
                <Star className="h-8 w-8 text-amber-500/45" />
                <p className="mt-3 text-sm font-medium">No favorites yet</p>
                <p className="mt-1 text-xs text-[var(--mote-muted)]">Star any note or canvas to keep it pinned here.</p>
                <button
                  type="button"
                  onClick={() => navigate({ kind: 'home' })}
                  className="mt-4 inline-flex items-center gap-1.5 rounded-full border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-4 py-1.5 text-xs font-medium hover:border-[var(--mote-accent)] cursor-pointer"
                >
                  Browse Workspace
                </button>
              </>
            ) : filter === 'tags' || tag ? (
              <>
                <Hash className="h-8 w-8 text-[var(--mote-muted)]/40" />
                <p className="mt-3 text-sm font-medium">{tag ? `No notes tagged #${tag}` : 'No tagged notes yet'}</p>
                <p className="mt-1 text-xs text-[var(--mote-muted)]">Add tags inside any note to group related ideas.</p>
                <button
                  type="button"
                  onClick={() => void createAndOpenNote({ folderId })}
                  className="mote-glass-accent mt-4 inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-medium cursor-pointer"
                >
                  <Plus className="h-3.5 w-3.5" /> New Note
                </button>
              </>
            ) : (
              <>
                <FileText className="h-8 w-8 text-[var(--mote-muted)]/40" />
                <p className="mt-3 text-sm font-medium">
                  {currentFolder ? `"${currentFolder.name}" is empty` : 'No notes here yet'}
                </p>
                <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
                  <button
                    type="button"
                    onClick={() => void createAndOpenNote({ folderId })}
                    className="mote-glass-accent inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-medium cursor-pointer"
                  >
                    <Plus className="h-3.5 w-3.5" /> New Note
                  </button>
                  {currentFolder ? (
                    <button
                      type="button"
                      onClick={() => setCreatingFolder(true)}
                      className="inline-flex items-center gap-1.5 rounded-full border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-4 py-1.5 text-xs font-medium hover:border-[var(--mote-accent)] cursor-pointer"
                    >
                      <FolderPlus className="h-3.5 w-3.5" /> New Subfolder
                    </button>
                  ) : (
                    <button
                      type="button"
                      onClick={() => void createAndOpenWhiteboard({ folderId })}
                      className="inline-flex items-center gap-1.5 rounded-full border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-4 py-1.5 text-xs font-medium hover:border-[var(--mote-accent)] cursor-pointer"
                    >
                      <Shapes className="h-3.5 w-3.5 text-emerald-500" /> New Canvas
                    </button>
                  )}
                </div>
              </>
            )}
          </div>
        ) : viewMode === 'list' ? (
          <div className="mote-card overflow-hidden rounded-[22px]">
            {/* Clickable List Column Headers */}
            <div className="flex items-center justify-between border-b border-[var(--mote-border)] bg-[var(--mote-wash-subtle)] px-4 py-2 text-[11px] font-semibold text-[var(--mote-muted)]">
              <button
                type="button"
                onClick={() => void updatePrefs({ home_sort_mode: 'title' })}
                className={`cursor-pointer hover:text-[var(--mote-fg)] ${sortMode === 'title' ? 'text-[var(--mote-accent)]' : ''}`}
              >
                Title
              </button>
              <div className="flex items-center gap-4">
                <button
                  type="button"
                  onClick={() => void updatePrefs({ home_sort_mode: 'created' })}
                  className={`cursor-pointer hover:text-[var(--mote-fg)] ${sortMode === 'created' ? 'text-[var(--mote-accent)]' : ''}`}
                >
                  Created
                </button>
                <button
                  type="button"
                  onClick={() => void updatePrefs({ home_sort_mode: 'updated' })}
                  className={`w-16 text-right cursor-pointer hover:text-[var(--mote-fg)] ${sortMode === 'updated' ? 'text-[var(--mote-accent)]' : ''}`}
                >
                  Updated
                </button>
              </div>
            </div>
            <div className="divide-y divide-[var(--mote-border)]">
              {subfolders.map((f) => {
                const count = folderItemCount(f.id);
                const bKey: BatchItemKey = `folder:${f.id}`;
                const checked = selectedKeys.has(bKey);
                return (
                  <div
                    key={f.id}
                    onClick={() => (batchMode ? toggleSelectKey(bKey) : navigate({ kind: 'home', folderId: f.id }))}
                    className={`group flex cursor-pointer items-center justify-between gap-4 px-4 py-2.5 ${
                      checked ? 'bg-[var(--mote-accent-soft)]/55' : 'hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      {batchMode && <input type="checkbox" checked={checked} onChange={() => toggleSelectKey(bKey)} onClick={(e) => e.stopPropagation()} />}
                      <Folder className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" />
                      <span className="truncate text-sm font-medium">{f.name}</span>
                    </div>
                    <div className="flex shrink-0 items-center gap-2 text-xs text-[var(--mote-muted)]">
                      <span>{count} items</span>
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setCardMenu({ kind: 'folder', id: f.id, label: f.name });
                        }}
                        className="rounded p-1 opacity-0 group-hover:opacity-100 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                    </div>
                  </div>
                );
              })}
              {collections.map((c) => {
                const rowCount = (workspace?.notes || []).filter((n) => !n.deleted_at && n.database_id === c.id).length;
                const bKey: BatchItemKey = `col:${c.id}`;
                const checked = selectedKeys.has(bKey);
                return (
                  <div
                    key={c.id}
                    onClick={(e) => (batchMode ? toggleSelectKey(bKey) : navigate({ kind: 'collection', collectionId: c.id }, { split: e.metaKey || e.ctrlKey }))}
                    className={`group flex cursor-pointer items-center justify-between gap-4 px-4 py-2.5 ${
                      checked ? 'bg-[var(--mote-accent-soft)]/55' : 'hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      {batchMode && <input type="checkbox" checked={checked} onChange={() => toggleSelectKey(bKey)} onClick={(e) => e.stopPropagation()} />}
                      <Layers className="h-4 w-4 shrink-0 text-indigo-500" />
                      <span className="truncate text-sm font-medium">{c.name}</span>
                    </div>
                    <div className="flex shrink-0 items-center gap-2 text-xs text-[var(--mote-muted)]">
                      <span>{rowCount} records</span>
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setCardMenu({ kind: 'col', id: c.id, label: c.name });
                        }}
                        className="rounded p-1 opacity-0 group-hover:opacity-100 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                    </div>
                  </div>
                );
              })}
              {whiteboards.map((w) => {
                const bKey: BatchItemKey = `board:${w.id}`;
                const checked = selectedKeys.has(bKey);
                return (
                  <div
                    key={w.id}
                    onClick={(e) => (batchMode ? toggleSelectKey(bKey) : navigate({ kind: 'whiteboard', whiteboardId: w.id }, { split: e.metaKey || e.ctrlKey }))}
                    className={`group flex cursor-pointer items-center justify-between gap-4 px-4 py-2.5 ${
                      checked ? 'bg-[var(--mote-accent-soft)]/55' : 'hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      {batchMode && <input type="checkbox" checked={checked} onChange={() => toggleSelectKey(bKey)} onClick={(e) => e.stopPropagation()} />}
                      <Shapes className="h-4 w-4 shrink-0 text-emerald-500" />
                      <span className="truncate text-sm font-medium">{w.title}</span>
                      {w.pinned && <Star className="h-3.5 w-3.5 shrink-0 text-amber-500" fill="currentColor" />}
                    </div>
                    <div className="flex shrink-0 items-center gap-2 text-xs text-[var(--mote-muted)]">
                      <span>{w.element_count} elements</span>
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setCardMenu({ kind: 'board', id: w.id, label: w.title, pinned: Boolean(w.pinned) });
                        }}
                        className="rounded p-1 opacity-0 group-hover:opacity-100 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                    </div>
                  </div>
                );
              })}
              <DndContext sensors={dndSensors} collisionDetection={closestCenter} onDragEnd={handleManualDragEnd}>
              <SortableContext items={notes.map((n) => n.id)} strategy={verticalListSortingStrategy}>
              {notes.map((n) => {
                const bKey: BatchItemKey = `note:${n.id}`;
                const checked = selectedKeys.has(bKey);
                return (
                  <SortableSurface
                    key={n.id}
                    id={n.id}
                    onMouseEnter={() => void prefetchNote(n.id)}
                    onClick={(e) => {
                      if (batchMode) toggleSelectKey(bKey);
                      else navigate({ kind: 'note', noteId: n.id }, { split: e.metaKey || e.ctrlKey });
                    }}
                    style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 52px' }}
                    className={`group flex cursor-pointer items-center justify-between gap-4 px-4 py-2.5 ${
                      checked ? 'bg-[var(--mote-accent-soft)]/55' : 'hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      {batchMode && <input type="checkbox" checked={checked} onChange={() => toggleSelectKey(bKey)} onClick={(e) => e.stopPropagation()} />}
                      <FileText className="h-4 w-4 shrink-0 text-[var(--mote-muted)]" />
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate text-sm font-medium">{n.title || 'Untitled'}</span>
                          {n.pinned && <Star className="h-3.5 w-3.5 shrink-0 text-amber-500" fill="currentColor" />}
                        </div>
                        {n.excerpt && <div className="truncate text-xs text-[var(--mote-muted)]">{n.excerpt}</div>}
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      {n.tags?.slice(0, 2).map((t) => (
                        <span key={t} className={`rounded-full border px-2 py-0.5 text-[11px] ${tagColorClass(t)}`}>
                          #{t}
                        </span>
                      ))}
                      <span className="w-16 text-right text-xs text-[var(--mote-muted)]">{formatRelativeTime(n.updated_at)}</span>
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setCardMenu({ kind: 'note', id: n.id, label: n.title || 'Untitled', pinned: n.pinned });
                        }}
                        className="rounded p-1 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                    </div>
                  </SortableSurface>
                );
              })}
              </SortableContext>
              </DndContext>
            </div>
          </div>
        ) : (
          /* Exact 1:1 Craft Unified 5:6 Portrait Gallery Grid (max 4 cols, 20px gap) */
          <DndContext sensors={dndSensors} collisionDetection={closestCenter} onDragEnd={handleManualDragEnd}>
          <SortableContext items={notes.map((n) => n.id)} strategy={rectSortingStrategy}>
          <div className="grid grid-cols-2 gap-5 sm:grid-cols-3 lg:grid-cols-4">
            {/* 1. 3-Sheet Frosted Glass Folder Pockets (5:6 aspect ratio) */}
            {subfolders.map((f) => {
              const count = folderItemCount(f.id);
              const peekDocs = (workspace?.notes || [])
                .filter((n) => !n.deleted_at && !n.effective_hidden && !n.database_id && n.folder_id === f.id)
                .slice(0, 3);
              const bKey: BatchItemKey = `folder:${f.id}`;
              const checked = selectedKeys.has(bKey);
              return (
                <div
                  key={f.id}
                  onClick={() => (batchMode ? toggleSelectKey(bKey) : navigate({ kind: 'home', folderId: f.id }))}
                  className={`group relative flex aspect-[5/6] cursor-pointer flex-col justify-end rounded-[22px] transition-transform duration-200 hover:-translate-y-0.5 ${
                    checked ? 'ring-2 ring-[var(--mote-accent)]' : ''
                  }`}
                >
                  {/* Seamless Folder Back-Plate + Signature Top-Left Ear Tab (zero double seam) */}
                  <svg
                    aria-hidden
                    viewBox="0 0 250 300"
                    preserveAspectRatio="none"
                    className="pointer-events-none absolute inset-0 h-full w-full drop-shadow-[0_10px_24px_rgba(14,32,68,0.12)]"
                  >
                    <defs>
                      <linearGradient id={`folder-bg-${f.id}`} x1="0" y1="0" x2="0" y2="1">
                        <stop offset="0%" stopColor={isDark ? 'rgba(64,126,228,0.44)' : 'rgba(166,204,252,0.82)'} />
                        <stop offset="100%" stopColor={isDark ? 'rgba(24,40,74,0.68)' : 'rgba(198,224,254,0.62)'} />
                      </linearGradient>
                    </defs>
                    <path
                      d="M 18 1 H 88 C 98 1 103 18 114 18 H 228 C 240 18 249 27 249 39 V 277 C 249 289 240 299 228 299 H 22 C 10 299 1 289 1 277 V 18 C 1 8 8 1 18 1 Z"
                      fill={`url(#folder-bg-${f.id})`}
                      stroke={isDark ? 'rgba(255,255,255,0.16)' : 'rgba(255,255,255,0.78)'}
                      strokeWidth="1.25"
                    />
                  </svg>

                  {/* 3 Staggered Peeking Paper Sheets tucked cleanly inside the lower frosted glass pocket */}
                  <div className="pointer-events-none absolute inset-x-4 top-[13%] bottom-[44%] z-10 overflow-visible">
                    <div className="absolute inset-x-3 top-0 bottom-0 origin-bottom -rotate-3 rounded-[12px] border border-black/8 bg-white/88 shadow-sm transition-transform duration-300 ease-out group-hover:-translate-y-2.5 group-hover:-rotate-5 dark:border-white/12 dark:bg-[#232d45]" />
                    <div className="absolute inset-x-1.5 top-2 bottom-0 origin-bottom rotate-2 rounded-[12px] border border-black/8 bg-white/94 shadow-sm transition-transform duration-250 ease-out group-hover:-translate-y-2 group-hover:rotate-4 dark:border-white/14 dark:bg-[#28344f]" />
                    <div className="absolute inset-x-0 top-4 bottom-0 rounded-[12px] border border-black/8 bg-white p-2.5 shadow-md transition-transform duration-200 ease-out group-hover:-translate-y-1.5 dark:border-white/16 dark:bg-[#1e273d]">
                      <div className="truncate text-[10px] font-semibold text-[var(--mote-fg)]">
                        {peekDocs[0]?.title || f.name}
                      </div>
                      <div className="mt-1.5 space-y-1 opacity-55">
                        <div className="h-1.5 w-4/5 rounded-full bg-[var(--mote-muted)]/35" />
                        <div className="h-1.5 w-3/5 rounded-full bg-[var(--mote-muted)]/25" />
                        <div className="h-1.5 w-2/3 rounded-full bg-[var(--mote-muted)]/20" />
                      </div>
                    </div>
                  </div>

                  {/* Frosted Liquid Glass Front Pocket (lower 54%, tucked in front of sheets) */}
                  <div
                    className="relative z-20 flex h-[54%] flex-col justify-between rounded-[22px] border border-white/82 p-4 backdrop-blur-xl dark:border-white/14"
                    style={{
                      background: isDark
                        ? 'linear-gradient(180deg, rgba(28,38,60,0.92) 0%, rgba(19,27,44,0.96) 100%)'
                        : 'linear-gradient(180deg, rgba(255,255,255,0.93) 0%, rgba(246,250,255,0.95) 100%)',
                      boxShadow: isDark
                        ? 'inset 0 1px 0 rgba(255,255,255,0.14), 0 -4px 12px rgba(0,0,0,0.22)'
                        : 'inset 0 1px 0 rgba(255,255,255,0.96), 0 -4px 14px rgba(14,32,68,0.06)',
                    }}
                  >
                    <div className="flex items-start justify-between gap-2">
                      <span className="inline-flex h-7 w-7 items-center justify-center rounded-xl bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
                        <Folder className="h-3.5 w-3.5" />
                      </span>
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setCardMenu({ kind: 'folder', id: f.id, label: f.name });
                        }}
                        className="rounded-full p-1 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                    </div>
                    <div>
                      <div className="truncate text-[14px] font-semibold leading-snug">{f.name}</div>
                      <div className="mt-0.5 text-[11px] text-[var(--mote-muted)]">
                        {count} {count === 1 ? 'item' : 'items'}
                      </div>
                    </div>
                  </div>
                </div>
              );
            })}

            {/* 2. 5:6 Portrait Collection Liquid Glass Cards */}
            {collections.map((c) => {
              const colRecords = (workspace?.notes || [])
                .filter((n) => !n.deleted_at && n.database_id === c.id)
                .sort((a, b) => b.updated_at - a.updated_at);
              const rowCount = colRecords.length;
              const colProps = (workspace?.properties || []).filter((p) => !p.deleted_at && p.database_id === c.id);
              const statusProp = colProps.find((p) => p.type === 'status') ?? colProps.find((p) => p.type === 'select');
              const statusOpts = statusProp ? parsePropertyConfig(statusProp.config_json).options : [];
              const previewRows = colRecords.slice(0, 6);
              const bKey: BatchItemKey = `col:${c.id}`;
              const checked = selectedKeys.has(bKey);
              return (
                <div
                  key={c.id}
                  onClick={(e) =>
                    batchMode
                      ? toggleSelectKey(bKey)
                      : navigate({ kind: 'collection', collectionId: c.id }, { split: e.metaKey || e.ctrlKey })
                  }
                  className={`mote-card mote-card-interactive group relative flex aspect-[5/6] cursor-pointer flex-col justify-between overflow-hidden rounded-[22px] p-4 ${
                    checked ? 'ring-2 ring-[var(--mote-accent)]' : ''
                  }`}
                >
                  <div className="min-h-0 flex-1 overflow-hidden">
                    <div className="flex items-start justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-xl bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
                          <Layers className="h-3.5 w-3.5" />
                        </span>
                        <div className="min-w-0 truncate text-[13.5px] font-semibold leading-[18px]">{c.name}</div>
                      </div>
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setCardMenu({ kind: 'col', id: c.id, label: c.name });
                        }}
                        className="rounded-full p-0.5 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                      >
                        <MoreHorizontal className="h-3.5 w-3.5" />
                      </button>
                    </div>

                    {/* Miniature Portrait Record Rows */}
                    <div className="mt-3 space-y-1.5">
                      {previewRows.length > 0 ? (
                        previewRows.map((rec) => {
                          let dotCls = 'bg-blue-500';
                          if (statusProp) {
                            const pv = (workspace?.property_values || []).find(
                              (v) => !v.deleted_at && v.note_id === rec.id && v.property_id === statusProp.id,
                            );
                            const rawVal = unwrapPropValue(pv?.value_json);
                            const opt = resolveOption(statusOpts, rawVal);
                            const sem = SEMANTIC_COLORS.find((sc) => sc.id === opt?.color);
                            if (sem) dotCls = sem.dot;
                          }
                          return (
                            <div
                              key={rec.id}
                              className="flex items-center gap-2 rounded-lg bg-[var(--mote-wash-subtle)] px-2 py-1 text-[10.5px]"
                            >
                              <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dotCls}`} />
                              <span className="min-w-0 flex-1 truncate text-[var(--mote-fg)]/85">{rec.title || 'Untitled'}</span>
                            </div>
                          );
                        })
                      ) : (
                        <div className="flex flex-wrap gap-1 pt-2">
                          {colProps.slice(0, 4).map((p) => (
                            <span key={p.id} className="rounded-md bg-[var(--mote-wash-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--mote-muted)]">
                              {p.name}
                            </span>
                          ))}
                        </div>
                      )}
                    </div>
                  </div>

                  <div className="mt-2 flex items-center justify-between border-t border-[var(--mote-border)] pt-2 text-[11px] text-[var(--mote-muted)]">
                    <span>Collection</span>
                    <span>
                      {rowCount} {rowCount === 1 ? 'record' : 'records'}
                    </span>
                  </div>
                </div>
              );
            })}

            {/* 3. 5:6 Portrait Canvas Liquid Glass Cards */}
            {whiteboards.map((w) => {
              const bKey: BatchItemKey = `board:${w.id}`;
              const checked = selectedKeys.has(bKey);
              const adapted = w.thumbnail_svg ? adaptSvgForDarkMode(w.thumbnail_svg, isDark) : '';
              return (
                <div
                  key={w.id}
                  onClick={(e) =>
                    batchMode
                      ? toggleSelectKey(bKey)
                      : navigate({ kind: 'whiteboard', whiteboardId: w.id }, { split: e.metaKey || e.ctrlKey })
                  }
                  className={`mote-card mote-card-interactive group relative flex aspect-[5/6] cursor-pointer flex-col overflow-hidden rounded-[22px] ${
                    checked ? 'ring-2 ring-[var(--mote-accent)]' : ''
                  }`}
                >
                  <div className="flex min-h-0 flex-1 items-center justify-center border-b border-[var(--mote-border)] bg-[var(--mote-canvas-solid)]/80 p-3">
                    {adapted ? (
                      <div className="h-full w-full [&>svg]:h-full [&>svg]:w-full" dangerouslySetInnerHTML={{ __html: adapted }} />
                    ) : (
                      <Shapes className="h-9 w-9 text-[var(--mote-muted)]/35" />
                    )}
                  </div>
                  <div className="flex items-center justify-between px-3.5 py-3">
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate text-[13.5px] font-semibold">{w.title}</span>
                        {w.pinned && <Star className="h-3 w-3 shrink-0 text-amber-500" fill="currentColor" />}
                      </div>
                      <div className="text-[11px] text-[var(--mote-muted)]">{w.element_count} elements</div>
                    </div>
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        setCardMenu({ kind: 'board', id: w.id, label: w.title, pinned: Boolean(w.pinned) });
                      }}
                      className="rounded-full p-1 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                    >
                      <MoreHorizontal className="h-4 w-4" />
                    </button>
                  </div>
                </div>
              );
            })}

            {/* 4. 5:6 Craft Miniature Content Preview Note Cards */}
            {notes.map((n) => {
              const bKey: BatchItemKey = `note:${n.id}`;
              const checked = selectedKeys.has(bKey);
              return (
                <SortableSurface
                  key={n.id}
                  id={n.id}
                  onMouseEnter={() => void prefetchNote(n.id)}
                  onClick={(e) => {
                    if (batchMode) toggleSelectKey(bKey);
                    else navigate({ kind: 'note', noteId: n.id }, { split: e.metaKey || e.ctrlKey });
                  }}
                  style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 280px' }}
                  className={`mote-card mote-card-interactive group relative flex aspect-[5/6] cursor-pointer flex-col justify-between overflow-hidden rounded-[22px] ${
                    checked ? 'ring-2 ring-[var(--mote-accent)]' : ''
                  }`}
                >
                  <div className="flex min-h-0 flex-1 flex-col overflow-hidden p-4 pb-2">
                    <div className="flex items-start justify-between gap-2">
                      <h3 className="line-clamp-2 text-[13.5px] font-semibold leading-[18px]">{n.title || 'Untitled'}</h3>
                      <div className="flex shrink-0 items-center gap-0.5">
                        {n.pinned && <Star className="h-3.5 w-3.5 text-amber-500" fill="currentColor" />}
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            setCardMenu({ kind: 'note', id: n.id, label: n.title || 'Untitled', pinned: n.pinned });
                          }}
                          className="rounded-full p-0.5 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                        >
                          <MoreHorizontal className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>

                    {n.cover_blob_hash && (
                      <div className="mt-2 h-16 w-full shrink-0 overflow-hidden rounded-xl border border-[var(--mote-border)]">
                        <img src={api.blobUrl(n.cover_blob_hash, 400)} alt="" loading="lazy" className="h-full w-full object-cover" />
                      </div>
                    )}

                    {/* Miniature Craft Page Preview Body with Soft Bottom Fade */}
                    <div
                      className="mt-2 min-h-0 flex-1 overflow-hidden text-[10.5px] leading-[15.5px] text-[var(--mote-muted)]"
                      style={{ maskImage: 'linear-gradient(to bottom, #000 72%, transparent 100%)', WebkitMaskImage: 'linear-gradient(to bottom, #000 72%, transparent 100%)' }}
                    >
                      {n.excerpt ? (
                        <p className="whitespace-pre-line">{n.excerpt}</p>
                      ) : (
                        <span className="opacity-50">Empty note</span>
                      )}
                    </div>
                  </div>

                  {/* Dedicated Footer Strip (zero overlap with content fade) */}
                  <div className="flex items-center justify-between gap-2 border-t border-[var(--mote-border)]/70 px-4 py-2.5">
                    <div className="flex items-center gap-1 overflow-hidden">
                      {n.tags?.slice(0, 2).map((t) => (
                        <span key={t} className={`truncate rounded-full border px-1.5 py-0.5 text-[10px] ${tagColorClass(t)}`}>
                          #{t}
                        </span>
                      ))}
                    </div>
                    <span className="shrink-0 text-[10.5px] text-[var(--mote-muted)]">{formatRelativeTime(n.updated_at)}</span>
                  </div>
                </SortableSurface>
              );
            })}
          </div>
          </SortableContext>
          </DndContext>
        )}
      </div>

      {/* Card ⋯ Overflow Action Menu */}
      {cardMenu && (
        <div ref={menuRef} className="mote-glass fixed top-1/3 right-12 z-50 w-48 rounded-xl p-1 text-xs shadow-2xl">
          <div className="truncate border-b border-[var(--mote-border)] px-2.5 py-1 text-[10px] font-semibold text-[var(--mote-muted)]">
            {cardMenu.label}
          </div>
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
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Star className="h-3.5 w-3.5 text-amber-500" /> {cardMenu.pinned ? 'Remove Favorite' : 'Add to Favorites'}
            </button>
          )}
          {cardMenu.kind === 'note' && (
            <button
              type="button"
              onClick={() => {
                const id = cardMenu.id;
                setCardMenu(null);
                void window.moteDesktop?.pinNote(id);
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Pin className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Pin to Desktop
            </button>
          )}
          <button
            type="button"
            onClick={() => {
              const { kind, id, label } = cardMenu;
              setCardMenu(null);
              setMoveModal({ items: [{ kind, id }], title: `Move "${label}"` });
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to Folder…
          </button>
          {cardMenu.kind === 'note' && (
            <button
              type="button"
              onClick={async () => {
                const { id, label } = cardMenu;
                setCardMenu(null);
                const full = await api.getNote(id);
                await api.createNote({
                  title: `${label} (Copy)`,
                  folder_id: full.folder_id,
                  content_json: full.content_json || undefined,
                  tags: full.tags,
                });
                await refreshWorkspace();
                pushToast({ kind: 'success', message: 'Duplicated note' });
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Duplicate
            </button>
          )}
          {cardMenu.kind !== 'folder' && (
            <button
              type="button"
              onClick={() => {
                const scheme = cardMenu.kind === 'note' ? 'note' : cardMenu.kind === 'col' ? 'collection' : 'board';
                void navigator.clipboard.writeText(`mote://${scheme}/${cardMenu.id}`);
                pushToast({ kind: 'success', message: 'Link copied' });
                setCardMenu(null);
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Link2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Copy Deep Link
            </button>
          )}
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
              pushToast({ kind: 'info', message: `Moved "${label}" to Hidden Space` });
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <EyeOff className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to Hidden Space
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
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
          >
            <Trash2 className="h-3.5 w-3.5" /> Move to Trash
          </button>
        </div>
      )}

      {/* Move to Folder Modal */}
      {moveModal && (
        <MoveToFolderModal
          title={moveModal.title}
          onSelectFolder={(fid) => handleMoveItems(moveModal.items, fid)}
          onClose={() => setMoveModal(null)}
        />
      )}
    </div>
  );
}

import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronRight,
  ChevronsDownUp,
  EyeOff,
  FileText,
  Folder,
  FolderInput,
  FolderPlus,
  Globe,
  Hash,
  Home,
  Layers,
  MoreHorizontal,
  PanelLeftClose,
  Pencil,
  Plus,
  Search,
  Settings,
  Shapes,
  Star,
  Trash2,
} from 'lucide-react';
import { DndContext, DragOverlay, type DragEndEvent } from '@dnd-kit/core';
import { useWorkspace } from '../state/useWorkspace';
import { MoveToFolderModal } from './MoveToFolderModal';
import { DraggableSurface, DroppableZone, useMoteDndSensors } from './DndPrimitives';
import { IS_MAC, modKey } from '../utils/format';

export function Sidebar({
  floating,
  onMouseLeave,
}: {
  floating: boolean;
  onMouseLeave?: () => void;
}) {
  const {
    api,
    workspace,
    prefs,
    desktopSettings,
    route,
    vaults,
    dataDir,
    updatePrefs,
    navigate,
    refreshWorkspace,
    pushToast,
    setCommandPaletteOpen,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
    switchVault,
    prefetchNote,
  } = useWorkspace();

  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(prefs.expanded_folder_ids || []));
  const [vaultMenuOpen, setVaultMenuOpen] = useState(false);
  const [draggingItem, setDraggingItem] = useState<{ kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; label: string } | null>(null);
  const dndSensors = useMoteDndSensors();
  const [rowMenu, setRowMenu] = useState<{ kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; label: string } | null>(null);
  const [renaming, setRenaming] = useState<{ kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; draft: string } | null>(null);
  const [moveTarget, setMoveTarget] = useState<{ kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; label: string; currentFolderId?: string | null } | null>(null);
  const [liveWidth, setLiveWidth] = useState<number | null>(null);
  const sidebarWidth = liveWidth ?? prefs.sidebar_width ?? 232;
  const menuRef = useRef<HTMLDivElement | null>(null);
  const treeRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (rowMenu && menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setRowMenu(null);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (vaultMenuOpen) setVaultMenuOpen(false);
        if (rowMenu) setRowMenu(null);
        if (renaming) setRenaming(null);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [renaming, rowMenu, vaultMenuOpen]);

  const folders = useMemo(
    () => (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden),
    [workspace?.folders],
  );
  const notes = useMemo(
    () => (workspace?.notes || []).filter((n) => !n.deleted_at && !n.effective_hidden && !n.database_id),
    [workspace?.notes],
  );
  const collections = useMemo(
    () => (workspace?.databases || []).filter((d) => !d.deleted_at && !d.hidden_at),
    [workspace?.databases],
  );
  const boards = useMemo(
    () => (workspace?.whiteboards || []).filter((w) => !w.deleted_at && !w.is_embedded && !w.hidden_at),
    [workspace?.whiteboards],
  );
  const favoriteItems = useMemo(() => {
    const favNotes = notes.filter((n) => n.pinned).map((n) => ({ kind: 'note' as const, id: n.id, label: n.title || 'Untitled' }));
    const favBoards = boards.filter((b) => b.pinned).map((b) => ({ kind: 'whiteboard' as const, id: b.id, label: b.title || 'Untitled Canvas' }));
    return [...favNotes, ...favBoards].slice(0, 10);
  }, [boards, notes]);

  // Resolve recent items cleanly across notes & canvases so empty RECENT headers never render
  const recentItems = useMemo(() => {
    const out: Array<{ kind: 'note' | 'whiteboard'; id: string; label: string }> = [];
    for (const rid of (prefs.recent_note_ids || []).slice(0, 8)) {
      const n = notes.find((x) => x.id === rid);
      if (n) {
        out.push({ kind: 'note', id: n.id, label: n.title || 'Untitled' });
        continue;
      }
      const b = boards.find((x) => x.id === rid);
      if (b) {
        out.push({ kind: 'whiteboard', id: b.id, label: b.title || 'Untitled Canvas' });
      }
    }
    return out.slice(0, 6);
  }, [boards, notes, prefs.recent_note_ids]);

  const handleTreeKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (renaming) return;
    const target = e.target as HTMLElement | null;
    if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA')) return;
    const container = treeRef.current;
    if (!container) return;
    const items = Array.from(container.querySelectorAll<HTMLElement>('[data-sidebar-item="true"]'));
    if (items.length === 0) return;
    const curEl = target?.closest<HTMLElement>('[data-sidebar-item="true"]');
    const idx = curEl ? items.indexOf(curEl) : -1;

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      const next = items[(idx + 1) % items.length];
      next?.focus();
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      const prev = items[(idx - 1 + items.length) % items.length];
      prev?.focus();
    } else if (e.key === 'ArrowRight' && curEl) {
      const fid = curEl.dataset.folderId;
      if (fid && curEl.dataset.folderHasKids === 'true') {
        e.preventDefault();
        if (curEl.dataset.folderOpen !== 'true') {
          toggleExpand(fid);
        } else if (idx >= 0 && idx + 1 < items.length) {
          items[idx + 1].focus();
        }
      }
    } else if (e.key === 'ArrowLeft' && curEl) {
      const fid = curEl.dataset.folderId;
      if (fid && curEl.dataset.folderOpen === 'true') {
        e.preventDefault();
        toggleExpand(fid);
      } else {
        const parentId = curEl.dataset.parentFolderId;
        if (parentId) {
          e.preventDefault();
          const parentEl = container.querySelector<HTMLElement>(`[data-sidebar-item="true"][data-folder-id="${CSS.escape(parentId)}"]`);
          parentEl?.focus();
        }
      }
    } else if (e.key === 'Enter' && curEl && curEl.tagName !== 'BUTTON') {
      e.preventDefault();
      curEl.click();
    }
  };

  const toggleExpand = (id: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      void updatePrefs({ expanded_folder_ids: Array.from(next) });
      return next;
    });
  };

  const collapseAllFolders = () => {
    setExpanded(new Set());
    void updatePrefs({ expanded_folder_ids: [] });
  };

  const commitRename = async () => {
    if (!renaming) return;
    const { kind, id, draft } = renaming;
    setRenaming(null);
    const trimmed = draft.trim();
    if (!trimmed) return;
    try {
      if (kind === 'folder') await api.updateFolder(id, { name: trimmed });
      else if (kind === 'note') await api.updateNote(id, { title: trimmed });
      else if (kind === 'collection') await api.updateCollection(id, { name: trimmed });
      else await api.updateWhiteboard(id, { title: trimmed });
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Rename failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const moveEntityToFolder = async (kind: 'folder' | 'note' | 'collection' | 'whiteboard', id: string, targetFolderId: string | null) => {
    try {
      if (kind === 'folder') {
        if (id === targetFolderId) return;
        await api.updateFolder(id, targetFolderId ? { parent_id: targetFolderId } : { clear_parent: true });
      } else if (kind === 'note') {
        await api.updateNote(id, targetFolderId ? { folder_id: targetFolderId } : { clear_folder: true });
      } else if (kind === 'collection') {
        await api.updateCollection(id, { folder_id: targetFolderId });
      } else {
        await api.updateWhiteboard(id, { folder_id: targetFolderId });
      }
      await refreshWorkspace();
      pushToast({ kind: 'success', message: 'Moved item' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Move failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleSidebarDragEnd = (ev: DragEndEvent) => {
    setDraggingItem(null);
    if (!ev.over) return;
    const activeData = ev.active.data.current as { kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string } | undefined;
    const overId = String(ev.over.id);
    if (!activeData || !overId.startsWith('drop-folder:')) return;
    const targetRaw = overId.slice('drop-folder:'.length);
    const targetFolderId = targetRaw === '__root' ? null : targetRaw;
    void moveEntityToFolder(activeData.kind, activeData.id, targetFolderId);
  };

  const deleteEntity = async (kind: 'folder' | 'note' | 'collection' | 'whiteboard', id: string, label: string) => {
    try {
      if (kind === 'folder') await api.deleteFolder(id);
      else if (kind === 'note') await api.deleteNote(id);
      else if (kind === 'collection') await api.deleteCollection(id);
      else await api.deleteWhiteboard(id);
      await refreshWorkspace();
      pushToast({
        kind: 'undo',
        message: `Moved "${label}" to Trash`,
        onUndo: async () => {
          if (kind === 'folder') await api.restoreFolder(id);
          else if (kind === 'note') await api.restoreNote(id);
          else if (kind === 'collection') await api.restoreCollection(id);
          else await api.restoreWhiteboard(id);
          await refreshWorkspace();
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const startResize = (e: React.MouseEvent) => {
    e.preventDefault();
    const startX = e.clientX;
    const startW = sidebarWidth;
    let finalW = startW;
    const onMove = (ev: MouseEvent) => {
      finalW = Math.max(180, Math.min(360, Math.round(startW + (ev.clientX - startX))));
      setLiveWidth(finalW);
    };
    const onUp = () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      setLiveWidth(null);
      void updatePrefs({ sidebar_width: finalW });
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  const renderFolderTree = (parentId: string | null, depth: number) => {
    const subFolders = folders.filter((f) => (f.parent_id ?? null) === parentId);
    const childNotes = parentId ? notes.filter((n) => n.folder_id === parentId) : [];
    const childCols = parentId ? collections.filter((c) => c.folder_id === parentId) : [];
    const childBoards = parentId ? boards.filter((b) => b.folder_id === parentId) : [];

    return (
      <>
        {subFolders.map((f) => {
          const hasKids =
            folders.some((k) => k.parent_id === f.id) ||
            notes.some((n) => n.folder_id === f.id) ||
            collections.some((c) => c.folder_id === f.id) ||
            boards.some((b) => b.folder_id === f.id);
          const isOpen = expanded.has(f.id);
          const active = route.kind === 'home' && route.folderId === f.id;

          return (
            <div key={f.id}>
              <DroppableZone
                id={`drop-folder:${f.id}`}
                overClassName="rounded-lg bg-[var(--mote-accent-soft)] ring-1 ring-[var(--mote-accent)]"
              >
              <DraggableSurface
                id={`drag-folder:${f.id}`}
                data={{ kind: 'folder', id: f.id, label: f.name }}
                data-sidebar-item="true"
                data-folder-id={f.id}
                data-folder-open={isOpen ? 'true' : 'false'}
                data-folder-has-kids={hasKids ? 'true' : 'false'}
                data-parent-folder-id={parentId || undefined}
                style={{ paddingLeft: `${depth * 12 + 6}px` }}
                onClick={() => navigate({ kind: 'home', folderId: f.id })}
                className={`group relative flex cursor-pointer items-center gap-1 rounded-lg py-1 pr-1.5 text-xs ${
                  active
                    ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                    : 'hover:bg-zinc-500/8'
                }`}
              >
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    toggleExpand(f.id);
                  }}
                  className={`rounded p-0.5 text-[var(--mote-muted)] ${hasKids ? 'visible' : 'invisible'}`}
                >
                  <ChevronRight className={`h-3 w-3 transition-transform ${isOpen ? 'rotate-90' : ''}`} />
                </button>
                <Folder className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />

                {renaming?.kind === 'folder' && renaming.id === f.id ? (
                  <input
                    autoFocus
                    value={renaming.draft}
                    onClick={(e) => e.stopPropagation()}
                    onChange={(e) => setRenaming({ ...renaming, draft: e.target.value })}
                    onBlur={() => void commitRename()}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') void commitRename();
                      else if (e.key === 'Escape') setRenaming(null);
                    }}
                    className="min-w-0 flex-1 rounded border border-[var(--mote-accent)] bg-transparent px-1 text-xs outline-none"
                  />
                ) : (
                  <span className="min-w-0 flex-1 truncate">{f.name}</span>
                )}

                <div className="flex shrink-0 items-center opacity-0 transition-opacity group-hover:opacity-100">
                  <button
                    type="button"
                    title="New note in folder"
                    onClick={(e) => {
                      e.stopPropagation();
                      void createAndOpenNote({ folderId: f.id });
                    }}
                    className="rounded p-0.5 text-[var(--mote-muted)] hover:text-[var(--mote-accent)] cursor-pointer"
                  >
                    <Plus className="h-3 w-3" />
                  </button>
                  <button
                    type="button"
                    title="Folder options"
                    onClick={(e) => {
                      e.stopPropagation();
                      setRowMenu({ kind: 'folder', id: f.id, label: f.name });
                    }}
                    className="rounded p-0.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <MoreHorizontal className="h-3 w-3" />
                  </button>
                </div>
              </DraggableSurface>
              </DroppableZone>

              {isOpen && renderFolderTree(f.id, depth + 1)}
            </div>
          );
        })}

        {/* Child Collections inside expanded folder */}
        {childCols.map((c) => (
          <DraggableSurface
            key={c.id}
            id={`drag-tree-col:${c.id}`}
            data={{ kind: 'collection', id: c.id, label: c.name }}
            data-sidebar-item="true"
            data-parent-folder-id={parentId || undefined}
            style={{ paddingLeft: `${depth * 12 + 22}px` }}
            onClick={(e) => navigate({ kind: 'collection', collectionId: c.id }, { split: e.metaKey || e.ctrlKey })}
            className={`group flex cursor-pointer items-center gap-1.5 rounded-lg py-1 pr-1.5 text-xs ${
              route.kind === 'collection' && route.collectionId === c.id
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <Layers className="h-3 w-3 shrink-0 text-indigo-500" />
            <span className="min-w-0 flex-1 truncate">{c.name}</span>
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                setRowMenu({ kind: 'collection', id: c.id, label: c.name });
              }}
              className="rounded p-0.5 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <MoreHorizontal className="h-3 w-3" />
            </button>
          </DraggableSurface>
        ))}

        {/* Child Canvases inside expanded folder */}
        {childBoards.map((b) => (
          <DraggableSurface
            key={b.id}
            id={`drag-tree-wb:${b.id}`}
            data={{ kind: 'whiteboard', id: b.id, label: b.title }}
            data-sidebar-item="true"
            data-parent-folder-id={parentId || undefined}
            style={{ paddingLeft: `${depth * 12 + 22}px` }}
            onClick={(e) => navigate({ kind: 'whiteboard', whiteboardId: b.id }, { split: e.metaKey || e.ctrlKey })}
            className={`group flex cursor-pointer items-center gap-1.5 rounded-lg py-1 pr-1.5 text-xs ${
              route.kind === 'whiteboard' && route.whiteboardId === b.id
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <Shapes className="h-3 w-3 shrink-0 text-emerald-500" />
            <span className="min-w-0 flex-1 truncate">{b.title}</span>
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                setRowMenu({ kind: 'whiteboard', id: b.id, label: b.title });
              }}
              className="rounded p-0.5 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <MoreHorizontal className="h-3 w-3" />
            </button>
          </DraggableSurface>
        ))}

        {/* Child Notes inside expanded folder */}
        {childNotes.map((n) => (
          <DraggableSurface
            key={n.id}
            id={`drag-tree-note:${n.id}`}
            data={{ kind: 'note', id: n.id, label: n.title || 'Untitled' }}
            data-sidebar-item="true"
            data-parent-folder-id={parentId || undefined}
            onMouseEnter={() => void prefetchNote(n.id)}
            style={{ paddingLeft: `${depth * 12 + 22}px` }}
            onClick={(e) => navigate({ kind: 'note', noteId: n.id }, { split: e.metaKey || e.ctrlKey })}
            className={`group flex cursor-pointer items-center gap-1.5 rounded-lg py-1 pr-1.5 text-xs ${
              route.kind === 'note' && route.noteId === n.id
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <FileText className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
            {renaming?.kind === 'note' && renaming.id === n.id ? (
              <input
                autoFocus
                value={renaming.draft}
                onClick={(e) => e.stopPropagation()}
                onChange={(e) => setRenaming({ ...renaming, draft: e.target.value })}
                onBlur={() => void commitRename()}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void commitRename();
                  else if (e.key === 'Escape') setRenaming(null);
                }}
                className="min-w-0 flex-1 rounded border border-[var(--mote-accent)] bg-transparent px-1 text-xs outline-none"
              />
            ) : (
              <span className="min-w-0 flex-1 truncate">{n.title || 'Untitled'}</span>
            )}
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                setRowMenu({ kind: 'note', id: n.id, label: n.title || 'Untitled' });
              }}
              className="rounded p-0.5 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <MoreHorizontal className="h-3 w-3" />
            </button>
          </DraggableSurface>
        ))}
      </>
    );
  };

  return (
    <aside
      onMouseLeave={onMouseLeave}
      style={{ width: sidebarWidth }}
      className={`mote-glass-sidebar mote-no-print relative flex flex-col overflow-hidden rounded-[24px] select-none ${
        floating ? 'mote-glass-sidebar-floating fixed top-[62px] left-[10px] bottom-[10px] z-40' : 'h-full shrink-0'
      }`}
    >
      {/* Top 46px Header Row (traffic-light safe on macOS docked island) */}
      {!floating && (
        <div
          className={`mote-drag-region flex h-[44px] shrink-0 items-center justify-end px-3 ${
            IS_MAC ? 'pl-[72px]' : 'pl-3'
          }`}
        >
          <button
            type="button"
            title={`Collapse sidebar (${modKey('CmdOrCtrl+\\')})`}
            onClick={() => void updatePrefs({ sidebar_collapsed: !prefs.sidebar_collapsed })}
            className="mote-no-drag inline-flex h-7 w-7 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <PanelLeftClose className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      {/* Search Trigger Capsule (recessed translucent glass inside sidebar island) */}
      <div className={`px-3 pb-2 ${floating ? 'pt-3' : 'pt-0.5'}`}>
        <button
          type="button"
          onClick={() => setCommandPaletteOpen(true)}
          className="flex w-full items-center justify-between rounded-full border border-[var(--mote-border)] bg-[var(--mote-wash-subtle)] px-3 py-1.5 text-xs text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <span className="inline-flex items-center gap-2">
            <Search className="h-3.5 w-3.5" />
            Search…
          </span>
          <kbd className="font-mono text-[10px] opacity-75">{modKey('CmdOrCtrl+K')}</kbd>
        </button>
      </div>

      {/* Primary Nav & Tree (@dnd-kit drag-to-folder) */}
      <DndContext
        sensors={dndSensors}
        onDragStart={(ev) => {
          const d = ev.active.data.current as { kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; label: string } | undefined;
          if (d) setDraggingItem(d);
        }}
        onDragCancel={() => setDraggingItem(null)}
        onDragEnd={handleSidebarDragEnd}
      >
      <div ref={treeRef} onKeyDown={handleTreeKeyDown} className="flex-1 space-y-4 overflow-y-auto px-2 py-1">
        <div className="space-y-0.5 text-xs">
          <DroppableZone
            id="drop-folder:__root"
            overClassName="rounded-lg bg-[var(--mote-accent-soft)] ring-1 ring-[var(--mote-accent)]"
          >
          <button
            type="button"
            data-sidebar-item="true"
            onClick={() => navigate({ kind: 'home' })}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
              route.kind === 'home' && !route.folderId && !route.tag && (!route.filter || route.filter === 'all')
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <Home className="h-3.5 w-3.5" /> Workspace
          </button>
          </DroppableZone>
          <button
            type="button"
            data-sidebar-item="true"
            onClick={() => navigate({ kind: 'home', filter: 'favorites' })}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
              route.kind === 'home' && route.filter === 'favorites'
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <Star className="h-3.5 w-3.5" /> Favorites
          </button>
          <button
            type="button"
            data-sidebar-item="true"
            onClick={() => navigate({ kind: 'home', filter: 'tags' })}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
              route.kind === 'home' && route.filter === 'tags'
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <Hash className="h-3.5 w-3.5" /> Tags
          </button>
          <button
            type="button"
            data-sidebar-item="true"
            onClick={() => navigate({ kind: 'graph' })}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
              route.kind === 'graph' ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'hover:bg-zinc-500/8'
            }`}
          >
            <Globe className="h-3.5 w-3.5" /> Knowledge Graph
          </button>
          {desktopSettings.show_hidden_in_sidebar && (
            <button
              type="button"
              data-sidebar-item="true"
              onClick={() => navigate({ kind: 'hidden' })}
              className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
                route.kind === 'hidden' ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'hover:bg-zinc-500/8'
              }`}
            >
              <EyeOff className="h-3.5 w-3.5" /> Hidden Space
            </button>
          )}
        </div>

        {/* Favorites Quick Access */}
        {favoriteItems.length > 0 && (
          <div>
            <div className="mb-1 px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Favorites
            </div>
            {favoriteItems.map((it) => (
              <button
                key={`${it.kind}-${it.id}`}
                type="button"
                data-sidebar-item="true"
                onMouseEnter={() => it.kind === 'note' && void prefetchNote(it.id)}
                onClick={(e) =>
                  it.kind === 'note'
                    ? navigate({ kind: 'note', noteId: it.id }, { split: e.metaKey || e.ctrlKey })
                    : navigate({ kind: 'whiteboard', whiteboardId: it.id }, { split: e.metaKey || e.ctrlKey })
                }
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1 text-left text-xs hover:bg-zinc-500/8 cursor-pointer"
              >
                <Star className="h-3 w-3 shrink-0 text-amber-500" fill="currentColor" />
                <span className="truncate">{it.label}</span>
              </button>
            ))}
          </div>
        )}

        {/* Folders Tree (clean hierarchy with keyboard ↑/↓/←/→ navigation) */}
        <div>
          <div className="mb-1 flex items-center justify-between px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            <span>Folders</span>
            <div className="flex items-center gap-1">
              {expanded.size > 0 && (
                <button type="button" title="Collapse all folders" onClick={collapseAllFolders} className="hover:text-[var(--mote-fg)] cursor-pointer">
                  <ChevronsDownUp className="h-3 w-3" />
                </button>
              )}
              <button
                type="button"
                title="New folder"
                onClick={async () => {
                  const created = await api.createFolder({ name: 'New Folder' });
                  await refreshWorkspace();
                  setRenaming({ kind: 'folder', id: created.id, draft: created.name });
                }}
                className="hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <FolderPlus className="h-3 w-3" />
              </button>
            </div>
          </div>

          {renderFolderTree(null, 0)}
        </div>

        {/* Collections */}
        <div>
          <div className="mb-1 flex items-center justify-between px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            <span>Collections</span>
            <button type="button" title="New collection" onClick={() => void createAndOpenCollection()} className="hover:text-[var(--mote-fg)] cursor-pointer">
              <Plus className="h-3 w-3" />
            </button>
          </div>
          {collections.map((c) => (
            <DraggableSurface
              key={c.id}
              id={`drag-col:${c.id}`}
              data={{ kind: 'collection', id: c.id, label: c.name }}
              data-sidebar-item="true"
              onClick={(e) => navigate({ kind: 'collection', collectionId: c.id }, { split: e.metaKey || e.ctrlKey })}
              className={`group flex cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs ${
                route.kind === 'collection' && route.collectionId === c.id
                  ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                  : 'hover:bg-zinc-500/8'
              }`}
            >
              <Layers className="h-3.5 w-3.5 shrink-0 text-indigo-500" />
              <span className="min-w-0 flex-1 truncate">{c.name}</span>
              <button
                type="button"
                onClick={(e) => {
                  e.stopPropagation();
                  setRowMenu({ kind: 'collection', id: c.id, label: c.name });
                }}
                className="rounded p-0.5 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <MoreHorizontal className="h-3 w-3" />
              </button>
            </DraggableSurface>
          ))}
        </div>

        {/* Canvases */}
        <div>
          <div className="mb-1 flex items-center justify-between px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            <span>Canvases</span>
            <button type="button" title="New canvas" onClick={() => void createAndOpenWhiteboard()} className="hover:text-[var(--mote-fg)] cursor-pointer">
              <Plus className="h-3 w-3" />
            </button>
          </div>
          {boards.map((b) => (
            <DraggableSurface
              key={b.id}
              id={`drag-wb:${b.id}`}
              data={{ kind: 'whiteboard', id: b.id, label: b.title }}
              data-sidebar-item="true"
              onClick={(e) => navigate({ kind: 'whiteboard', whiteboardId: b.id }, { split: e.metaKey || e.ctrlKey })}
              className={`group flex cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs ${
                route.kind === 'whiteboard' && route.whiteboardId === b.id
                  ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                  : 'hover:bg-zinc-500/8'
              }`}
            >
              <Shapes className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
              <span className="min-w-0 flex-1 truncate">{b.title}</span>
              <button
                type="button"
                onClick={(e) => {
                  e.stopPropagation();
                  setRowMenu({ kind: 'whiteboard', id: b.id, label: b.title });
                }}
                className="rounded p-0.5 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <MoreHorizontal className="h-3 w-3" />
              </button>
            </DraggableSurface>
          ))}
        </div>

        {/* Recent (only rendered when at least one active note/canvas resolves) */}
        {recentItems.length > 0 && (
          <div>
            <div className="mb-1 px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Recent
            </div>
            {recentItems.map((it) => {
              const isActive =
                (it.kind === 'note' && route.kind === 'note' && route.noteId === it.id) ||
                (it.kind === 'whiteboard' && route.kind === 'whiteboard' && route.whiteboardId === it.id);
              return (
                <button
                  key={`${it.kind}-${it.id}`}
                  type="button"
                  data-sidebar-item="true"
                  onMouseEnter={() => it.kind === 'note' && void prefetchNote(it.id)}
                  onClick={(e) =>
                    it.kind === 'note'
                      ? navigate({ kind: 'note', noteId: it.id }, { split: e.metaKey || e.ctrlKey })
                      : navigate({ kind: 'whiteboard', whiteboardId: it.id }, { split: e.metaKey || e.ctrlKey })
                  }
                  className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                    isActive ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'hover:bg-zinc-500/8'
                  }`}
                >
                  {it.kind === 'whiteboard' ? (
                    <Shapes className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
                  ) : (
                    <FileText className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
                  )}
                  <span className="truncate">{it.label}</span>
                </button>
              );
            })}
          </div>
        )}
      </div>
      <DragOverlay>
        {draggingItem ? (
          <div className="rounded-lg border border-[var(--mote-accent)] bg-[var(--mote-surface-solid)] px-2.5 py-1 text-xs font-medium shadow-xl">
            {draggingItem.label}
          </div>
        ) : null}
      </DragOverlay>
      </DndContext>

      {/* Bottom-Pinned 46px Single Settings + Vault Footer Row (1:1 main/sidebar.go) */}
      <div className="relative flex h-[46px] shrink-0 items-center justify-between gap-1 border-t border-[var(--mote-border)] px-2.5 text-xs">
        <button
          type="button"
          title={`Settings (${modKey('CmdOrCtrl+,')})`}
          onClick={() => navigate({ kind: 'settings' })}
          className={`flex min-w-0 flex-1 items-center gap-2 rounded-xl px-2 py-1.5 text-left cursor-pointer ${
            route.kind === 'settings'
              ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
              : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
          }`}
        >
          <Settings className="h-3.5 w-3.5 shrink-0" />
          <span className="truncate">Settings</span>
        </button>

        <button
          type="button"
          title="Switch Vault"
          onClick={() => setVaultMenuOpen((v) => !v)}
          className="max-w-[96px] shrink-0 truncate rounded-full border border-[var(--mote-border)] bg-[var(--mote-wash-subtle)] px-2.5 py-0.5 text-[11px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          {vaults?.current_name || 'Vault'}
        </button>

        {vaultMenuOpen && (
          <div className="mote-glass mote-pop-in absolute right-2 bottom-full z-50 mb-2 w-60 rounded-[18px] p-1.5 text-xs">
            <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Switch Vault
            </div>
            {(vaults?.recent || []).map((v) => (
              <button
                key={v.path}
                type="button"
                onClick={() => {
                  setVaultMenuOpen(false);
                  void switchVault(v.path);
                }}
                className="block w-full truncate rounded-xl px-2.5 py-1.5 text-left hover:bg-[var(--mote-accent-soft)] cursor-pointer"
              >
                {v.name} {v.path === dataDir ? '✓' : ''}
              </button>
            ))}
            <button
              type="button"
              onClick={async () => {
                setVaultMenuOpen(false);
                const chosen = await window.moteDesktop?.pickFolder('Open or Create Vault');
                if (chosen) await switchVault(chosen);
              }}
              className="mt-1 block w-full rounded-xl border-t border-[var(--mote-border)] px-2.5 py-1.5 text-left text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              + Open Folder…
            </button>
          </div>
        )}
      </div>

      {/* Sidebar Row Overflow Action Popover */}
      {rowMenu && (
        <div
          ref={menuRef}
          className="mote-glass fixed left-14 top-1/3 z-50 w-44 rounded-xl p-1 text-xs shadow-2xl"
        >
          <div className="truncate border-b border-[var(--mote-border)] px-2.5 py-1 text-[10px] font-semibold text-[var(--mote-muted)]">
            {rowMenu.label}
          </div>
          <button
            type="button"
            onClick={() => {
              setRenaming({ kind: rowMenu.kind, id: rowMenu.id, draft: rowMenu.label });
              setRowMenu(null);
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Pencil className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Rename
          </button>
          <button
            type="button"
            onClick={() => {
              setMoveTarget({ kind: rowMenu.kind, id: rowMenu.id, label: rowMenu.label });
              setRowMenu(null);
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to Folder…
          </button>
          <button
            type="button"
            onClick={async () => {
              const { kind, id, label } = rowMenu;
              setRowMenu(null);
              if (kind === 'folder') await api.updateFolder(id, { hidden: true });
              else if (kind === 'note') await api.updateNote(id, { hidden: true });
              else if (kind === 'collection') await api.updateCollection(id, { hidden: true });
              else await api.updateWhiteboard(id, { hidden: true });
              await refreshWorkspace();
              pushToast({ kind: 'info', message: `Moved "${label}" to Hidden Space` });
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <EyeOff className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Hide
          </button>
          <div className="my-1 border-t border-[var(--mote-border)]" />
          <button
            type="button"
            onClick={() => {
              const { kind, id, label } = rowMenu;
              setRowMenu(null);
              void deleteEntity(kind, id, label);
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
          >
            <Trash2 className="h-3.5 w-3.5" /> Move to Trash
          </button>
        </div>
      )}

      {/* Move to Folder Modal */}
      {moveTarget && (
        <MoveToFolderModal
          title={`Move "${moveTarget.label}"`}
          excludeFolderId={moveTarget.kind === 'folder' ? moveTarget.id : undefined}
          onSelectFolder={(fid) => moveEntityToFolder(moveTarget.kind, moveTarget.id, fid)}
          onClose={() => setMoveTarget(null)}
        />
      )}

      {/* Draggable Right-Edge Sidebar Resizer (docked mode only) */}
      {!floating && (
        <div
          onMouseDown={startResize}
          title="Drag to resize sidebar"
          className="absolute top-0 right-0 bottom-0 w-1.5 cursor-col-resize hover:bg-[var(--mote-accent)]/50 transition-colors"
        />
      )}
    </aside>
  );
}

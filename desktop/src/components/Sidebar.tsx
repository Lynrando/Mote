import React, { useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  Blocks,
  Brain,
  Check,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  EyeOff,
  FileText,
  Folder,
  FolderInput,
  FolderOpen,
  FolderPlus,
  Hash,
  Home,
  Inbox,
  Layers,
  ListFilter,
  MoreHorizontal,
  PanelLeft,
  Pencil,
  Plus,
  Search,
  Settings,
  Shapes,
  Share2,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import { DndContext, DragOverlay, type DragEndEvent } from '@dnd-kit/core';
import { useWorkspace } from '../state/useWorkspace';
import {
  prefetchGraph,
  prefetchInbox,
  prefetchSkills,
  prefetchWhiteboard,
} from '../state/viewWarmCaches';
import { preloadRouteChunk } from './routePreload';
import { MoveToFolderModal } from './MoveToFolderModal';
import { Collapsible } from './Collapsible';
import { AnimatedOverlay } from './AnimatedOverlay';
import { DraggableSurface, DroppableZone, useMoteDndSensors } from './DndPrimitives';
import { QuickCreateMenu } from './QuickCreateMenu';
import { IS_MAC } from '../utils/format';
import { compactHomePath, formatShortcutDisplay } from '../utils/shortcuts';
import {
  computeSkillSubtreeIds,
  deleteWorkspaceEntity,
  moveWorkspaceEntityToFolder,
  renameWorkspaceEntity,
  restoreWorkspaceEntity,
  setWorkspaceEntityHidden,
} from '../utils/workspaceSelectors';
import {
  SYS_COLLECTION_MEMORY_ID,
  SYS_FOLDER_INBOX_ID,
  SYS_FOLDER_SKILLS_ID,
  SYS_MEMORY_PROP_STATUS_ID,
} from '../types/mote';

type SidebarFilter = 'all' | 'notes' | 'collections' | 'canvases' | 'folders';

interface RowMenuState {
  kind: 'folder' | 'note' | 'collection' | 'whiteboard';
  id: string;
  label: string;
  x: number;
  y: number;
}

export function Sidebar({
  floating,
  open = true,
  onMouseEnter,
  onMouseLeave,
  onInteractionChange,
  onCollapse,
}: {
  floating: boolean;
  open?: boolean;
  onMouseEnter?: () => void;
  onMouseLeave?: () => void;
  onInteractionChange?: (busy: boolean) => void;
  onCollapse?: () => void;
}) {
  const {
    api,
    workspace,
    prefs,
    desktopSettings,
    route,
    vaults,
    relayStatus,
    dataDir,
    updatePrefs,
    navigate,
    refreshWorkspace,
    pushToast,
    setCommandPaletteOpen,
    switchVault,
    prefetchNote,
  } = useWorkspace();

  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(prefs.expanded_folder_ids || []));
  const expandedKey = (prefs.expanded_folder_ids || []).join(',');
  useEffect(() => {
    const incoming = prefs.expanded_folder_ids;
    if (!Array.isArray(incoming)) return;
    setExpanded((prev) => {
      if (prev.size === incoming.length && incoming.every((id) => prev.has(id))) {
        return prev;
      }
      return new Set(incoming);
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [expandedKey]);
  const [vaultModalOpen, setVaultModalOpen] = useState(false);
  const [vaultQuery, setVaultQuery] = useState('');
  const [treeFilter, setTreeFilter] = useState<SidebarFilter>('all');
  const [filterOpen, setFilterOpen] = useState(false);
  const [createMenu, setCreateMenu] = useState<{
    folderId: string | null;
    folderName: string | null;
    anchorRect: DOMRect;
  } | null>(null);
  const [draggingItem, setDraggingItem] = useState<{ kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; label: string } | null>(null);
  const dndSensors = useMoteDndSensors();
  const [rowMenu, setRowMenu] = useState<RowMenuState | null>(null);
  const [renaming, setRenaming] = useState<{ kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; draft: string } | null>(null);
  const [moveTarget, setMoveTarget] = useState<{ kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; label: string } | null>(null);
  const sidebarWidth = prefs.sidebar_width ?? 220;
  const asideRef = useRef<HTMLElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const treeRef = useRef<HTMLDivElement | null>(null);
  const filterRef = useRef<HTMLDivElement | null>(null);
  const wsSwitcherBtnRef = useRef<HTMLButtonElement | null>(null);
  const wsPopoverRef = useRef<HTMLDivElement | null>(null);
  const [wsPopoverPos, setWsPopoverPos] = useState<{ left: number; bottom: number; width: number } | null>(null);
  const [removedVaultPaths, setRemovedVaultPaths] = useState<Set<string>>(new Set());

  useEffect(() => {
    const busy = Boolean(rowMenu || filterOpen || createMenu || renaming || draggingItem || vaultModalOpen || moveTarget);
    onInteractionChange?.(busy);
    return () => {
      if (busy) onInteractionChange?.(false);
    };
  }, [createMenu, draggingItem, filterOpen, moveTarget, onInteractionChange, renaming, rowMenu, vaultModalOpen]);

  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (rowMenu && menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setRowMenu(null);
      }
      if (filterOpen && filterRef.current && !filterRef.current.contains(e.target as Node)) {
        setFilterOpen(false);
      }
      if (
        vaultModalOpen &&
        wsPopoverRef.current &&
        !wsPopoverRef.current.contains(e.target as Node) &&
        !(wsSwitcherBtnRef.current && wsSwitcherBtnRef.current.contains(e.target as Node))
      ) {
        setVaultModalOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (vaultModalOpen) {
          e.preventDefault();
          e.stopPropagation();
          setVaultModalOpen(false);
          return;
        }
        if (rowMenu) setRowMenu(null);
        if (renaming) setRenaming(null);
        if (createMenu) setCreateMenu(null);
        if (filterOpen) setFilterOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [createMenu, filterOpen, renaming, rowMenu, vaultModalOpen]);

  const skillSubtreeIds = useMemo(() => computeSkillSubtreeIds(workspace?.folders), [workspace?.folders]);

  const folders = useMemo(
    () =>
      (workspace?.folders || []).filter(
        (f) => !f.deleted_at && !f.effective_hidden && f.id !== SYS_FOLDER_INBOX_ID && !skillSubtreeIds.has(f.id),
      ),
    [skillSubtreeIds, workspace?.folders],
  );
  const notes = useMemo(
    () =>
      (workspace?.notes || []).filter(
        (n) =>
          !n.deleted_at &&
          !n.effective_hidden &&
          !n.database_id &&
          n.folder_id !== SYS_FOLDER_INBOX_ID &&
          (!n.folder_id || !skillSubtreeIds.has(n.folder_id)),
      ),
    [skillSubtreeIds, workspace?.notes],
  );
  const collections = useMemo(
    () =>
      (workspace?.databases || []).filter(
        (d) => !d.deleted_at && !d.hidden_at && d.id !== SYS_COLLECTION_MEMORY_ID,
      ),
    [workspace?.databases],
  );
  const boards = useMemo(
    () => (workspace?.whiteboards || []).filter((w) => !w.deleted_at && !w.is_embedded && !w.hidden_at),
    [workspace?.whiteboards],
  );

  const inboxCounts = useMemo(() => {
    let active = 0;
    let stale = 0;
    for (const n of workspace?.notes || []) {
      if (n.deleted_at || n.effective_hidden || n.database_id || n.folder_id !== SYS_FOLDER_INBOX_ID) continue;
      if (n.inbox_state === 'stale') stale++;
      else active++;
    }
    return { active, stale, total: active + stale };
  }, [workspace?.notes]);

  const skillsCount = useMemo(() => {
    const directFolders = (workspace?.folders || []).filter(
      (f) => !f.deleted_at && f.parent_id === SYS_FOLDER_SKILLS_ID,
    ).length;
    const directNotes = (workspace?.notes || []).filter(
      (n) => !n.deleted_at && !n.database_id && n.folder_id === SYS_FOLDER_SKILLS_ID,
    ).length;
    return directFolders + directNotes;
  }, [workspace?.folders, workspace?.notes]);

  const memoryStats = useMemo(() => {
    const activeMemIds = new Set(
      (workspace?.notes || [])
        .filter((n) => !n.deleted_at && n.database_id === SYS_COLLECTION_MEMORY_ID)
        .map((n) => n.id),
    );
    let needsReview = 0;
    for (const pv of workspace?.property_values || []) {
      if (pv.deleted_at || pv.property_id !== SYS_MEMORY_PROP_STATUS_ID || !activeMemIds.has(pv.note_id)) continue;
      const raw = (pv.value_json || '').trim();
      if (raw === '"needs_review"' || raw === 'needs_review') {
        needsReview++;
      }
    }
    return { total: activeMemIds.size, needsReview };
  }, [workspace?.notes, workspace?.property_values]);

  const activeTagsCount = useMemo(() => {
    const set = new Set<string>();
    for (const n of notes) {
      for (const t of n.tags || []) set.add(t.toLowerCase());
    }
    return set.size;
  }, [notes]);

  const trashCount = useMemo(() => {
    const n = (workspace?.notes || []).filter((x) => x.deleted_at && !x.effective_hidden).length;
    const f = (workspace?.folders || []).filter((x) => x.deleted_at && !x.effective_hidden).length;
    const d = (workspace?.databases || []).filter((x) => x.deleted_at && !x.hidden_at).length;
    const wSeen = new Set<string>();
    const w = [...(workspace?.deleted_whiteboards || []), ...(workspace?.whiteboards || [])].filter((x) => {
      if (!x.deleted_at || x.hidden_at || wSeen.has(x.id)) return false;
      wSeen.add(x.id);
      return true;
    }).length;
    return n + f + d + w;
  }, [workspace]);

  const homeNote = useMemo(
    () => (prefs.home_note_id ? notes.find((n) => n.id === prefs.home_note_id) ?? null : null),
    [notes, prefs.home_note_id],
  );

  const favoriteItems = useMemo(() => {
    const favNotes = notes.filter((n) => n.pinned).map((n) => ({ kind: 'note' as const, id: n.id, label: n.title || 'Untitled' }));
    const favBoards = boards.filter((b) => b.pinned).map((b) => ({ kind: 'whiteboard' as const, id: b.id, label: b.title || 'Untitled Canvas' }));
    return [...favNotes, ...favBoards].slice(0, 12);
  }, [boards, notes]);

  const folderItemCount = (fid: string) =>
    folders.filter((k) => k.parent_id === fid).length +
    notes.filter((n) => n.folder_id === fid).length +
    collections.filter((c) => c.folder_id === fid).length +
    boards.filter((b) => b.folder_id === fid).length;

  const collectionRecordCount = (cid: string) =>
    (workspace?.notes || []).filter((n) => !n.deleted_at && n.database_id === cid).length;

  const openAnchoredMenu = (e: React.MouseEvent, kind: RowMenuState['kind'], id: string, label: string) => {
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    setRowMenu({
      kind,
      id,
      label,
      x: Math.min(rect.right + 6, window.innerWidth - 200),
      y: Math.min(rect.top, window.innerHeight - 210),
    });
  };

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
      items[(idx + 1) % items.length]?.focus();
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      items[(idx - 1 + items.length) % items.length]?.focus();
    } else if (e.key === 'ArrowRight' && curEl) {
      const fid = curEl.dataset.folderId;
      if (fid && curEl.dataset.folderHasKids === 'true') {
        e.preventDefault();
        if (curEl.dataset.folderOpen !== 'true') toggleExpand(fid);
        else if (idx >= 0 && idx + 1 < items.length) items[idx + 1].focus();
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
          container.querySelector<HTMLElement>(`[data-sidebar-item="true"][data-folder-id="${CSS.escape(parentId)}"]`)?.focus();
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
      await renameWorkspaceEntity(api, kind, id, trimmed);
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Rename failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const moveEntityToFolder = async (kind: 'folder' | 'note' | 'collection' | 'whiteboard', id: string, targetFolderId: string | null) => {
    try {
      if (kind === 'folder' && id === targetFolderId) return;
      await moveWorkspaceEntityToFolder(api, kind, id, targetFolderId);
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
    void moveEntityToFolder(activeData.kind, activeData.id, targetRaw === '__root' ? null : targetRaw);
  };

  const deleteEntity = async (kind: 'folder' | 'note' | 'collection' | 'whiteboard', id: string, label: string) => {
    try {
      await deleteWorkspaceEntity(api, kind, id);
      await refreshWorkspace();
      pushToast({
        kind: 'undo',
        message: `Moved "${label}" to Trash`,
        onUndo: async () => {
          await restoreWorkspaceEntity(api, kind, id);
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
    const startW = asideRef.current?.offsetWidth ?? sidebarWidth;
    const maxW = Math.min(800, Math.max(220, window.innerWidth - 540));
    let finalW = startW;
    let rafId: number | null = null;
    document.body.classList.add('mote-resizing-col');

    const onMove = (ev: MouseEvent) => {
      finalW = Math.max(180, Math.min(maxW, Math.round(startW + (ev.clientX - startX))));
      if (rafId !== null) return;
      rafId = requestAnimationFrame(() => {
        rafId = null;
        if (asideRef.current) {
          asideRef.current.style.width = `${finalW}px`;
        }
      });
    };
    const onUp = () => {
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
        rafId = null;
      }
      document.body.classList.remove('mote-resizing-col');
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      if (asideRef.current) {
        asideRef.current.style.width = `${finalW}px`;
      }
      void updatePrefs({ sidebar_width: finalW });
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  const rowCls = (active: boolean) =>
    `mote-nav-row group relative flex h-[32px] w-full min-w-0 cursor-pointer items-center gap-[8px] rounded-[8px] pl-[10px] pr-[6px] text-[13px] leading-[20px] text-[var(--mote-fg)] ${
      active ? 'mote-nav-row-active font-medium' : ''
    }`;

  // Reveal native full-title tooltip ONLY when a sidebar label is actually truncated.
  const setTitleIfTruncated = (e: React.MouseEvent<HTMLElement>, fullLabel: string) => {
    const el = e.currentTarget;
    el.title = el.scrollWidth > el.clientWidth + 1 ? fullLabel : '';
  };

  // Unified Workspace Tree (1:1 main/sidebar.go — Folders + Collections + Canvases + Notes in one calm tree)
  const renderWorkspaceTree = (parentId: string | null, depth: number) => {
    const showFolders = treeFilter === 'all' || treeFilter === 'folders';
    const showCols = treeFilter === 'all' || treeFilter === 'collections';
    const showBoards = treeFilter === 'all' || treeFilter === 'canvases';
    const showNotes = treeFilter === 'all' || treeFilter === 'notes';

    const subFolders = showFolders ? folders.filter((f) => (f.parent_id ?? null) === parentId) : [];
    const childCols = showCols ? collections.filter((c) => (c.folder_id ?? null) === parentId) : [];
    const childBoards = showBoards ? boards.filter((b) => (b.folder_id ?? null) === parentId) : [];
    const childNotes = showNotes ? notes.filter((n) => (n.folder_id ?? null) === parentId) : [];
    const baseIndent = depth * 14;

    return (
      <>
        {subFolders.map((f) => {
          const count = folderItemCount(f.id);
          const hasKids = count > 0;
          const isOpen = expanded.has(f.id);
          const active = route.kind === 'home' && route.folderId === f.id;
          const folderActionsOpen =
            createMenu?.folderId === f.id || (rowMenu?.kind === 'folder' && rowMenu.id === f.id);

          return (
            <div key={f.id} className="min-w-0">
              <DroppableZone
                id={`drop-folder:${f.id}`}
                className="min-w-0"
                overClassName="rounded-[9px] bg-[var(--mote-accent-soft)] ring-1 ring-[var(--mote-accent)]"
              >
                <DraggableSurface
                  id={`drag-folder:${f.id}`}
                  data={{ kind: 'folder', id: f.id, label: f.name }}
                  data-sidebar-item="true"
                  data-folder-id={f.id}
                  data-folder-open={isOpen ? 'true' : 'false'}
                  data-folder-has-kids={hasKids ? 'true' : 'false'}
                  data-parent-folder-id={parentId || undefined}
                  style={{ paddingLeft: `${baseIndent + 6}px` }}
                  onClick={() => navigate({ kind: 'home', folderId: f.id })}
                  className={`mote-nav-row group relative flex h-[34px] w-full min-w-0 cursor-pointer items-center gap-[5px] rounded-[9px] ${
                    count > 0 ? 'pr-[6px]' : 'pr-[10px]'
                  } text-[13px] leading-[20px] text-[var(--mote-fg)] ${
                    active ? 'mote-nav-row-active font-medium' : ''
                  }`}
                >
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      toggleExpand(f.id);
                    }}
                    className="inline-flex h-[18px] w-[18px] shrink-0 items-center justify-center rounded text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <ChevronRight className={`h-3 w-3 transition-transform ${isOpen ? 'rotate-90' : ''}`} />
                  </button>
                  {isOpen ? (
                    <FolderOpen className="h-[14.5px] w-[14.5px] shrink-0 text-[var(--mote-fg)] opacity-80 dark:text-[var(--mote-muted)]" />
                  ) : (
                    <Folder className="h-[14.5px] w-[14.5px] shrink-0 text-[var(--mote-fg)] opacity-80 dark:text-[var(--mote-muted)]" />
                  )}

                  {renaming?.kind === 'folder' && renaming.id === f.id ? (
                    <input
                      autoFocus
                      value={renaming.draft}
                      onClick={(e) => e.stopPropagation()}
                      onChange={(e) => setRenaming({ ...renaming, draft: e.target.value })}
                      onBlur={() => void commitRename()}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          void commitRename();
                        } else if (e.key === 'Escape') {
                          e.preventDefault();
                          e.stopPropagation();
                          setRenaming(null);
                        }
                      }}
                      className="mote-inline-input -mx-1.5 min-w-0 flex-1 rounded-[6px] px-1.5 text-[13px] leading-[20px] text-[var(--mote-fg)]"
                    />
                  ) : (
                    <span
                      onMouseEnter={(e) => setTitleIfTruncated(e, f.name)}
                      className={`min-w-0 flex-1 truncate ${
                        count > 0
                          ? `mote-sidebar-feather ${folderActionsOpen ? 'mote-sidebar-feather-active' : ''}`
                          : `mote-sidebar-feather-wide ${folderActionsOpen ? 'mote-sidebar-feather-wide-active' : ''}`
                      }`}
                    >
                      {f.name}
                    </span>
                  )}

                  {/* Count badge (when > 0) crossfades to hover + / ⋯ at 0pt reflow; empty folders float actions to give titles max room */}
                  {count > 0 ? (
                    <div className="relative flex h-[24px] w-[24px] shrink-0 items-center justify-center">
                      <span
                        className={`text-[11px] tabular-nums text-[var(--mote-muted)] transition-opacity ${
                          folderActionsOpen ? 'opacity-0' : 'group-hover:opacity-0'
                        }`}
                      >
                        {count}
                      </span>
                      <div
                        className={`absolute right-0 flex items-center gap-0.5 transition-opacity ${
                          folderActionsOpen ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                        }`}
                      >
                        <button
                          type="button"
                          data-testid={`sidebar-folder-add-${f.id}`}
                          title={`New in ${f.name}`}
                          aria-label={`New in ${f.name}`}
                          onMouseDown={(e) => e.stopPropagation()}
                          onClick={(e) => {
                            e.stopPropagation();
                            const rect = e.currentTarget.getBoundingClientRect();
                            setRowMenu(null);
                            setFilterOpen(false);
                            setCreateMenu((prev) =>
                              prev && prev.folderId === f.id ? null : { folderId: f.id, folderName: f.name, anchorRect: rect },
                            );
                          }}
                          className={`inline-flex h-[22px] w-[22px] items-center justify-center rounded-md cursor-pointer ${
                            createMenu?.folderId === f.id
                              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                              : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)]'
                          }`}
                        >
                          <Plus className="h-3 w-3" />
                        </button>
                        <button
                          type="button"
                          title="More actions"
                          onClick={(e) => openAnchoredMenu(e, 'folder', f.id, f.name)}
                          className="inline-flex h-[22px] w-[22px] items-center justify-center rounded-md text-[var(--mote-muted)] hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer"
                        >
                          <MoreHorizontal className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                  ) : (
                    <div
                      className={`absolute top-1/2 right-[6px] flex -translate-y-1/2 items-center gap-0.5 transition-opacity ${
                        folderActionsOpen ? 'opacity-100' : 'pointer-events-none opacity-0 group-hover:pointer-events-auto group-hover:opacity-100'
                      }`}
                    >
                      <button
                        type="button"
                        data-testid={`sidebar-folder-add-${f.id}`}
                        title={`New in ${f.name}`}
                        aria-label={`New in ${f.name}`}
                        onMouseDown={(e) => e.stopPropagation()}
                        onClick={(e) => {
                          e.stopPropagation();
                          const rect = e.currentTarget.getBoundingClientRect();
                          setRowMenu(null);
                          setFilterOpen(false);
                          setCreateMenu((prev) =>
                            prev && prev.folderId === f.id ? null : { folderId: f.id, folderName: f.name, anchorRect: rect },
                          );
                        }}
                        className={`inline-flex h-[22px] w-[22px] items-center justify-center rounded-md cursor-pointer ${
                          createMenu?.folderId === f.id
                            ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                            : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)]'
                        }`}
                      >
                        <Plus className="h-3 w-3" />
                      </button>
                      <button
                        type="button"
                        title="More actions"
                        onClick={(e) => openAnchoredMenu(e, 'folder', f.id, f.name)}
                        className="inline-flex h-[22px] w-[22px] items-center justify-center rounded-md text-[var(--mote-muted)] hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer"
                      >
                        <MoreHorizontal className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  )}
                </DraggableSurface>
              </DroppableZone>
              <Collapsible open={isOpen}>{() => renderWorkspaceTree(f.id, depth + 1)}</Collapsible>
            </div>
          );
        })}

        {childCols.map((c) => {
          const active = route.kind === 'collection' && route.collectionId === c.id;
          const recCount = collectionRecordCount(c.id);
          const colMenuOpen = rowMenu?.kind === 'collection' && rowMenu.id === c.id;
          return (
            <DraggableSurface
              key={c.id}
              id={`drag-tree-col:${c.id}`}
              data={{ kind: 'collection', id: c.id, label: c.name }}
              data-sidebar-item="true"
              data-parent-folder-id={parentId || undefined}
              onMouseEnter={() => preloadRouteChunk('collection')}
              onFocus={() => preloadRouteChunk('collection')}
              style={{ paddingLeft: `${baseIndent + (depth > 0 ? 24 : 10)}px` }}
              onClick={(e) => navigate({ kind: 'collection', collectionId: c.id }, { split: e.metaKey || e.ctrlKey })}
              className={`mote-nav-row group relative flex h-[32px] w-full min-w-0 cursor-pointer items-center gap-[8px] rounded-[9px] ${
                recCount > 0 ? 'pr-[6px]' : 'pr-[10px]'
              } text-[13px] leading-[20px] text-[var(--mote-fg)] ${
                active ? 'mote-nav-row-active font-medium' : ''
              }`}
            >
              <Layers
                className={`h-[14.5px] w-[14.5px] shrink-0 ${
                  active ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-fg)] opacity-75 dark:text-[var(--mote-muted)]'
                }`}
              />
              {renaming?.kind === 'collection' && renaming.id === c.id ? (
                <input
                  autoFocus
                  value={renaming.draft}
                  onClick={(e) => e.stopPropagation()}
                  onChange={(e) => setRenaming({ ...renaming, draft: e.target.value })}
                  onBlur={() => void commitRename()}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void commitRename();
                    } else if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      setRenaming(null);
                    }
                  }}
                  className="mote-inline-input -mx-1.5 min-w-0 flex-1 rounded-[6px] px-1.5 text-[13px] leading-[20px] text-[var(--mote-fg)]"
                />
              ) : (
                <span
                  onMouseEnter={(e) => setTitleIfTruncated(e, c.name)}
                  className={`min-w-0 flex-1 truncate ${
                    recCount > 0 ? '' : `mote-sidebar-feather-sm ${colMenuOpen ? 'mote-sidebar-feather-sm-active' : ''}`
                  }`}
                >
                  {c.name}
                </span>
              )}
              {recCount > 0 ? (
                <div className="relative flex h-[24px] w-[24px] shrink-0 items-center justify-center">
                  <span
                    className={`text-[11px] tabular-nums text-[var(--mote-muted)] transition-opacity ${
                      colMenuOpen ? 'opacity-0' : 'group-hover:opacity-0'
                    }`}
                  >
                    {recCount}
                  </span>
                  <button
                    type="button"
                    title="More actions"
                    onClick={(e) => openAnchoredMenu(e, 'collection', c.id, c.name)}
                    className={`absolute inset-0 inline-flex items-center justify-center rounded-md text-[var(--mote-muted)] transition-opacity hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer ${
                      colMenuOpen ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                    }`}
                  >
                    <MoreHorizontal className="h-3.5 w-3.5" />
                  </button>
                </div>
              ) : (
                <button
                  type="button"
                  title="More actions"
                  onClick={(e) => openAnchoredMenu(e, 'collection', c.id, c.name)}
                  className={`absolute top-1/2 right-[6px] inline-flex h-[22px] w-[22px] -translate-y-1/2 items-center justify-center rounded-md text-[var(--mote-muted)] transition-opacity hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer ${
                    colMenuOpen ? 'opacity-100' : 'pointer-events-none opacity-0 group-hover:pointer-events-auto group-hover:opacity-100'
                  }`}
                >
                  <MoreHorizontal className="h-3.5 w-3.5" />
                </button>
              )}
            </DraggableSurface>
          );
        })}

        {childBoards.map((b) => {
          const active = route.kind === 'whiteboard' && route.whiteboardId === b.id;
          const boardMenuOpen = rowMenu?.kind === 'whiteboard' && rowMenu.id === b.id;
          return (
            <DraggableSurface
              key={b.id}
              id={`drag-tree-wb:${b.id}`}
              data={{ kind: 'whiteboard', id: b.id, label: b.title }}
              data-sidebar-item="true"
              data-parent-folder-id={parentId || undefined}
              onMouseEnter={() => {
                preloadRouteChunk('whiteboard');
                void prefetchWhiteboard(api, b.id);
              }}
              onFocus={() => {
                preloadRouteChunk('whiteboard');
                void prefetchWhiteboard(api, b.id);
              }}
              style={{ paddingLeft: `${baseIndent + (depth > 0 ? 24 : 10)}px` }}
              onClick={(e) => navigate({ kind: 'whiteboard', whiteboardId: b.id }, { split: e.metaKey || e.ctrlKey })}
              className={`mote-nav-row group relative flex h-[32px] w-full min-w-0 cursor-pointer items-center gap-[8px] rounded-[9px] ${
                b.pinned ? 'pr-[6px]' : 'pr-[10px]'
              } text-[13px] leading-[20px] text-[var(--mote-fg)] ${
                active ? 'mote-nav-row-active font-medium' : ''
              }`}
            >
              <Shapes className="h-[14.5px] w-[14.5px] shrink-0 text-[var(--mote-fg)] opacity-75 dark:text-[var(--mote-muted)]" />
              {renaming?.kind === 'whiteboard' && renaming.id === b.id ? (
                <input
                  autoFocus
                  value={renaming.draft}
                  onClick={(e) => e.stopPropagation()}
                  onChange={(e) => setRenaming({ ...renaming, draft: e.target.value })}
                  onBlur={() => void commitRename()}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void commitRename();
                    } else if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      setRenaming(null);
                    }
                  }}
                  className="mote-inline-input -mx-1.5 min-w-0 flex-1 rounded-[6px] px-1.5 text-[13px] leading-[20px] text-[var(--mote-fg)]"
                />
              ) : (
                <span
                  onMouseEnter={(e) => setTitleIfTruncated(e, b.title)}
                  className={`min-w-0 flex-1 truncate ${
                    b.pinned ? '' : `mote-sidebar-feather-sm ${boardMenuOpen ? 'mote-sidebar-feather-sm-active' : ''}`
                  }`}
                >
                  {b.title}
                </span>
              )}
              {b.pinned ? (
                <div className="relative flex h-[24px] w-[24px] shrink-0 items-center justify-center">
                  <Star
                    className={`h-[11px] w-[11px] text-amber-500 transition-opacity ${
                      boardMenuOpen ? 'opacity-0' : 'group-hover:opacity-0'
                    }`}
                    fill="currentColor"
                  />
                  <button
                    type="button"
                    title="More actions"
                    onClick={(e) => openAnchoredMenu(e, 'whiteboard', b.id, b.title)}
                    className={`absolute inset-0 inline-flex items-center justify-center rounded-md text-[var(--mote-muted)] transition-opacity hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer ${
                      boardMenuOpen ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                    }`}
                  >
                    <MoreHorizontal className="h-3.5 w-3.5" />
                  </button>
                </div>
              ) : (
                <button
                  type="button"
                  title="More actions"
                  onClick={(e) => openAnchoredMenu(e, 'whiteboard', b.id, b.title)}
                  className={`absolute top-1/2 right-[6px] inline-flex h-[22px] w-[22px] -translate-y-1/2 items-center justify-center rounded-md text-[var(--mote-muted)] transition-opacity hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer ${
                    boardMenuOpen ? 'opacity-100' : 'pointer-events-none opacity-0 group-hover:pointer-events-auto group-hover:opacity-100'
                  }`}
                >
                  <MoreHorizontal className="h-3.5 w-3.5" />
                </button>
              )}
            </DraggableSurface>
          );
        })}

        {childNotes.map((n) => {
          const active = route.kind === 'note' && route.noteId === n.id;
          const noteLabel = n.title || 'Untitled';
          const noteMenuOpen = rowMenu?.kind === 'note' && rowMenu.id === n.id;
          return (
            <DraggableSurface
              key={n.id}
              id={`drag-tree-note:${n.id}`}
              data={{ kind: 'note', id: n.id, label: noteLabel }}
              data-sidebar-item="true"
              data-parent-folder-id={parentId || undefined}
              onMouseEnter={() => {
                preloadRouteChunk('note');
                void prefetchNote(n.id);
              }}
              onFocus={() => {
                preloadRouteChunk('note');
                void prefetchNote(n.id);
              }}
              style={{ paddingLeft: `${baseIndent + (depth > 0 ? 24 : 10)}px` }}
              onClick={(e) => navigate({ kind: 'note', noteId: n.id }, { split: e.metaKey || e.ctrlKey })}
              className={`mote-nav-row group relative flex h-[32px] w-full min-w-0 cursor-pointer items-center gap-[8px] rounded-[9px] ${
                n.pinned ? 'pr-[6px]' : 'pr-[10px]'
              } text-[13px] leading-[20px] text-[var(--mote-fg)] ${
                active ? 'mote-nav-row-active font-medium' : ''
              }`}
            >
              <FileText className="h-[14.5px] w-[14.5px] shrink-0 text-[var(--mote-fg)] opacity-75 dark:text-[var(--mote-muted)]" />
              {renaming?.kind === 'note' && renaming.id === n.id ? (
                <input
                  autoFocus
                  value={renaming.draft}
                  onClick={(e) => e.stopPropagation()}
                  onChange={(e) => setRenaming({ ...renaming, draft: e.target.value })}
                  onBlur={() => void commitRename()}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void commitRename();
                    } else if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      setRenaming(null);
                    }
                  }}
                  className="mote-inline-input -mx-1.5 min-w-0 flex-1 rounded-[6px] px-1.5 text-[13px] leading-[20px] text-[var(--mote-fg)]"
                />
              ) : (
                <span
                  onMouseEnter={(e) => setTitleIfTruncated(e, noteLabel)}
                  className={`min-w-0 flex-1 truncate ${
                    n.pinned ? '' : `mote-sidebar-feather-sm ${noteMenuOpen ? 'mote-sidebar-feather-sm-active' : ''}`
                  }`}
                >
                  {noteLabel}
                </span>
              )}
              {n.pinned ? (
                <div className="relative flex h-[24px] w-[24px] shrink-0 items-center justify-center">
                  <Star
                    className={`h-[11px] w-[11px] text-amber-500 transition-opacity ${
                      noteMenuOpen ? 'opacity-0' : 'group-hover:opacity-0'
                    }`}
                    fill="currentColor"
                  />
                  <button
                    type="button"
                    title="More actions"
                    onClick={(e) => openAnchoredMenu(e, 'note', n.id, noteLabel)}
                    className={`absolute inset-0 inline-flex items-center justify-center rounded-md text-[var(--mote-muted)] transition-opacity hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer ${
                      noteMenuOpen ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                    }`}
                  >
                    <MoreHorizontal className="h-3.5 w-3.5" />
                  </button>
                </div>
              ) : (
                <button
                  type="button"
                  title="More actions"
                  onClick={(e) => openAnchoredMenu(e, 'note', n.id, noteLabel)}
                  className={`absolute top-1/2 right-[6px] inline-flex h-[22px] w-[22px] -translate-y-1/2 items-center justify-center rounded-md text-[var(--mote-muted)] transition-opacity hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer ${
                    noteMenuOpen ? 'opacity-100' : 'pointer-events-none opacity-0 group-hover:pointer-events-auto group-hover:opacity-100'
                  }`}
                >
                  <MoreHorizontal className="h-3.5 w-3.5" />
                </button>
              )}
            </DraggableSurface>
          );
        })}
      </>
    );
  };

  const isWorkspaceRootActive =
    route.kind === 'home' && !route.folderId && !route.tag && (!route.filter || route.filter === 'all');
  const isElectronHost = Boolean(typeof window !== 'undefined' && window.moteDesktop?.isElectron);
  const isRelayConnected = isElectronHost && Boolean(relayStatus?.enabled);
  const relayLabel = relayStatus?.endpoint_host || relayStatus?.endpoint || 'Synced';
  const relayDotClass =
    relayStatus?.last_error || relayStatus?.state === 'error'
      ? 'bg-[var(--mote-danger)]'
      : relayStatus?.state === 'syncing'
        ? 'bg-[var(--mote-accent)] animate-pulse'
        : 'bg-[var(--mote-green)]';

  useEffect(() => {
    if (isRelayConnected && vaultModalOpen) {
      setVaultModalOpen(false);
    }
  }, [isRelayConnected, vaultModalOpen]);

  const isDefaultVault = !vaults?.current_name || vaults.current_name === 'vault' || vaults.current_name === '.mote';
  const activeWorkspaceName = isDefaultVault ? 'Default' : vaults!.current_name;
  const allWorkspaces = useMemo(() => {
    const seen = new Set<string>();
    const list: Array<{ path: string; name: string; isCurrent: boolean }> = [];
    const currentPath = dataDir || vaults?.current || '';
    if (currentPath) {
      seen.add(currentPath);
      const rawName = vaults?.current_name || currentPath.split(/[/\\]/).filter(Boolean).pop() || 'Default';
      const isDef = rawName === '.mote' || rawName === 'vault';
      list.push({ path: currentPath, name: isDef ? 'Default Workspace' : rawName, isCurrent: true });
    }
    for (const v of vaults?.recent || []) {
      if (!v.path || seen.has(v.path) || removedVaultPaths.has(v.path)) continue;
      seen.add(v.path);
      const isDef = v.name === '.mote' || v.name === 'vault';
      list.push({ path: v.path, name: isDef ? 'Default Workspace' : v.name, isCurrent: v.path === currentPath });
    }
    return list;
  }, [dataDir, removedVaultPaths, vaults]);

  const filteredVaults = allWorkspaces.filter(
    (v) =>
      !vaultQuery.trim() ||
      v.name.toLowerCase().includes(vaultQuery.trim().toLowerCase()) ||
      v.path.toLowerCase().includes(vaultQuery.trim().toLowerCase()),
  );

  const openWorkspaceSwitcher = () => {
    if (vaultModalOpen) {
      setVaultModalOpen(false);
      return;
    }
    const rect = wsSwitcherBtnRef.current?.getBoundingClientRect();
    const asideRect = asideRef.current?.getBoundingClientRect();
    if (rect) {
      setWsPopoverPos({
        left: Math.max(12, (asideRect?.left ?? rect.left) + 8),
        bottom: Math.max(16, window.innerHeight - rect.top + 8),
        width: Math.max(264, (asideRect?.width ?? 264) - 16),
      });
    }
    setVaultQuery('');
    setVaultModalOpen(true);
  };

  const panelBody = (
    <aside
      ref={asideRef}
      onMouseEnter={onMouseEnter}
      onMouseLeave={onMouseLeave}
      data-open={floating ? (open ? 'true' : 'false') : undefined}
      style={{ width: sidebarWidth }}
      className={`mote-glass-sidebar mote-no-print flex flex-col overflow-hidden rounded-[14px] select-none ${
        floating
          ? 'mote-glass-sidebar-floating mote-sidebar-lens fixed top-[67px] left-[10px] bottom-[10px] z-40'
          : 'relative h-full shrink-0'
      }`}
    >
      {/* Top 54px Header Row (traffic-light safe on macOS docked island, 1:1 mygo-0.1.1 HeaderH = 54pt) */}
      {!floating && (
        <div
          className={`mote-drag-region flex h-[54px] shrink-0 items-center justify-end pr-[12px] ${
            IS_MAC ? 'pl-[82px]' : 'pl-[12px]'
          }`}
        >
          <button
            type="button"
            title={`Collapse sidebar${formatShortcutDisplay('toggle_sidebar', prefs.shortcuts) ? ` (${formatShortcutDisplay('toggle_sidebar', prefs.shortcuts)})` : ''}`}
            onClick={() => {
              onCollapse?.();
              void updatePrefs({ sidebar_collapsed: !prefs.sidebar_collapsed });
            }}
            className="mote-no-drag inline-flex h-[28px] w-[28px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <PanelLeft className="h-[15.5px] w-[15.5px]" />
          </button>
        </div>
      )}

      {/* Pinned Top Nav Chrome: Search Trigger + Primary Nav (concentric 6px inset inside 14px island -> 8px rows) */}
      <div className={`shrink-0 px-[6px] pb-[6px] ${floating ? 'pt-[10px]' : 'pt-0'}`}>
        <button
          type="button"
          onClick={() => setCommandPaletteOpen(true)}
          className="mb-[6px] flex h-[33px] w-full items-center justify-between rounded-full border-[0.75px] border-white/80 bg-white/44 px-[11px] text-[12.5px] text-[var(--mote-muted)] transition-colors hover:bg-white/80 hover:text-[var(--mote-fg)] dark:border-white/14 dark:bg-white/10 dark:hover:bg-white/[0.22] cursor-pointer"
        >
          <span className="inline-flex items-center gap-[7px]">
            <Search className="h-[13.5px] w-[13.5px]" />
            <span>Search…</span>
          </span>
          <span className="text-[10.5px] font-medium opacity-70">{formatShortcutDisplay('command_palette', prefs.shortcuts)}</span>
        </button>

        {/* Primary Navigation pinned above scroll tree (Home if pinned, Inbox, Tags, Graph) */}
        <div className="space-y-[2px]">
          {homeNote && (
            <button
              type="button"
              data-sidebar-item="true"
              onMouseEnter={() => {
                preloadRouteChunk('note');
                void prefetchNote(homeNote.id);
              }}
              onFocus={() => {
                preloadRouteChunk('note');
                void prefetchNote(homeNote.id);
              }}
              onClick={() => navigate({ kind: 'note', noteId: homeNote.id })}
              className={rowCls(route.kind === 'note' && route.noteId === homeNote.id)}
            >
              <Home className="h-[14.5px] w-[14.5px] shrink-0 opacity-80" />
              <span className="min-w-0 flex-1 truncate text-left">Home</span>
            </button>
          )}
          <button
            type="button"
            data-sidebar-item="true"
            data-testid="sidebar-inbox"
            onMouseEnter={() => {
              preloadRouteChunk('inbox');
              void prefetchInbox(api);
            }}
            onFocus={() => {
              preloadRouteChunk('inbox');
              void prefetchInbox(api);
            }}
            onClick={() => navigate({ kind: 'inbox' })}
            className={rowCls(route.kind === 'inbox')}
          >
            <Inbox className="h-[14.5px] w-[14.5px] shrink-0 opacity-80" />
            <span className="min-w-0 flex-1 truncate text-left">Inbox</span>
            <span className="flex shrink-0 items-center justify-end gap-1.5">
              {inboxCounts.stale > 0 && (
                <span
                  title={`${inboxCounts.stale} stale memo(s)`}
                  className="h-[6px] w-[6px] rounded-full bg-amber-500"
                />
              )}
              {inboxCounts.total > 0 && (
                <span className="inline-flex w-[24px] items-center justify-center text-[11px] tabular-nums text-[var(--mote-muted)]">
                  {inboxCounts.total}
                </span>
              )}
            </span>
          </button>
          <button
            type="button"
            data-sidebar-item="true"
            onClick={() => navigate({ kind: 'home', filter: 'tags' })}
            className={rowCls(route.kind === 'home' && route.filter === 'tags')}
          >
            <Hash className="h-[14.5px] w-[14.5px] shrink-0 opacity-80" />
            <span className="min-w-0 flex-1 truncate text-left">Tags</span>
            {activeTagsCount > 0 && (
              <span className="inline-flex w-[24px] shrink-0 items-center justify-center text-[11px] tabular-nums text-[var(--mote-muted)]">
                {activeTagsCount}
              </span>
            )}
          </button>
          <button
            type="button"
            data-sidebar-item="true"
            onMouseEnter={() => {
              preloadRouteChunk('graph');
              void prefetchGraph(api);
            }}
            onFocus={() => {
              preloadRouteChunk('graph');
              void prefetchGraph(api);
            }}
            onClick={() => navigate({ kind: 'graph' })}
            className={rowCls(route.kind === 'graph')}
          >
            <Share2 className="h-[14.5px] w-[14.5px] shrink-0 opacity-80" />
            <span className="min-w-0 flex-1 truncate text-left">Graph</span>
          </button>
        </div>
      </div>

      {/* Scrollable Favorites + Unified Workspace Tree */}
      <DndContext
        sensors={dndSensors}
        onDragStart={(ev) => {
          const d = ev.active.data.current as { kind: 'folder' | 'note' | 'collection' | 'whiteboard'; id: string; label: string } | undefined;
          if (d) setDraggingItem(d);
        }}
        onDragCancel={() => setDraggingItem(null)}
        onDragEnd={handleSidebarDragEnd}
      >
        <div ref={treeRef} data-mote-scroll="sidebar" onKeyDown={handleTreeKeyDown} className="flex-1 space-y-3 overflow-y-auto overflow-x-hidden px-[6px] py-1">

          {/* Section 1: Favorites (title-case clickable 26px header, 0pt when empty) */}
          {favoriteItems.length > 0 && (
            <div className="space-y-[2px]">
              <button
                type="button"
                onClick={() => navigate({ kind: 'home', filter: 'favorites' })}
                className={`mote-nav-row flex h-[26px] w-full items-center rounded-[8px] px-[8px] text-left text-[11.5px] font-medium cursor-pointer ${
                  route.kind === 'home' && route.filter === 'favorites'
                    ? 'mote-nav-row-active text-[var(--mote-fg)]'
                    : 'text-[#333739] dark:text-[#fafafa]/80'
                }`}
              >
                Favorites
              </button>
              {favoriteItems.map((it) => {
                const active =
                  (it.kind === 'note' && route.kind === 'note' && route.noteId === it.id) ||
                  (it.kind === 'whiteboard' && route.kind === 'whiteboard' && route.whiteboardId === it.id);
                return (
                  <div
                    key={`fav-${it.kind}-${it.id}`}
                    data-sidebar-item="true"
                    tabIndex={0}
                    onMouseEnter={() => {
                      if (it.kind === 'note') {
                        preloadRouteChunk('note');
                        void prefetchNote(it.id);
                      } else {
                        preloadRouteChunk('whiteboard');
                        void prefetchWhiteboard(api, it.id);
                      }
                    }}
                    onFocus={() => {
                      if (it.kind === 'note') {
                        preloadRouteChunk('note');
                        void prefetchNote(it.id);
                      } else {
                        preloadRouteChunk('whiteboard');
                        void prefetchWhiteboard(api, it.id);
                      }
                    }}
                    onClick={(e) =>
                      it.kind === 'note'
                        ? navigate({ kind: 'note', noteId: it.id }, { split: e.metaKey || e.ctrlKey })
                        : navigate({ kind: 'whiteboard', whiteboardId: it.id }, { split: e.metaKey || e.ctrlKey })
                    }
                    className={`mote-nav-row group flex h-[32px] w-full min-w-0 cursor-pointer items-center gap-[8px] rounded-[9px] px-[8px] text-[12.5px] text-[var(--mote-fg)] ${
                      active ? 'mote-nav-row-active font-medium' : ''
                    }`}
                  >
                    {it.kind === 'whiteboard' ? (
                      <Shapes className="h-[14px] w-[14px] shrink-0 opacity-75" />
                    ) : (
                      <FileText className="h-[14px] w-[14px] shrink-0 opacity-75" />
                    )}
                    <span
                      onMouseEnter={(e) => setTitleIfTruncated(e, it.label)}
                      className="min-w-0 flex-1 truncate"
                    >
                      {it.label}
                    </span>
                    <button
                      type="button"
                      title="Remove from Favorites"
                      onClick={async (e) => {
                        e.stopPropagation();
                        if (it.kind === 'note') await api.updateNote(it.id, { pinned: false });
                        else await api.updateWhiteboard(it.id, { pinned: false });
                        await refreshWorkspace();
                      }}
                      className="inline-flex h-[20px] w-[20px] shrink-0 items-center justify-center rounded-md text-amber-500 hover:bg-[var(--mote-wash-active)] cursor-pointer"
                    >
                      <Star className="h-[11px] w-[11px]" fill="currentColor" />
                    </button>
                  </div>
                );
              })}
            </div>
          )}

          {/* Section 2: Unified Workspace Tree (title-case clickable 28px header + Filter & + New) */}
          <div className="space-y-[2px]">
            <DroppableZone
              id="drop-folder:__root"
              overClassName="rounded-[9px] bg-[var(--mote-accent-soft)] ring-1 ring-[var(--mote-accent)]"
            >
              <div
                className={`mote-nav-row flex h-[28px] items-center justify-between rounded-[9px] pr-[4px] pl-[8px] ${
                  isWorkspaceRootActive ? 'mote-nav-row-active' : ''
                }`}
              >
                <button
                  type="button"
                  data-sidebar-item="true"
                  onClick={() => navigate({ kind: 'home' })}
                  className="min-w-0 flex-1 truncate text-left text-[11.5px] font-medium text-[#333739] dark:text-[#fafafa]/85 cursor-pointer"
                >
                  Workspace
                </button>
                <div className="flex shrink-0 items-center gap-0.5">
                  {expanded.size > 0 && (
                    <button
                      type="button"
                      title="Collapse all folders"
                      onClick={collapseAllFolders}
                      className="inline-flex h-[22px] w-[22px] items-center justify-center rounded-md text-[var(--mote-muted)] hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)] cursor-pointer"
                    >
                      <ChevronsDownUp className="h-3 w-3" />
                    </button>
                  )}

                  {/* Type Filter Popover */}
                  <div ref={filterRef} className="relative">
                    <button
                      type="button"
                      title="Filter workspace tree"
                      onClick={() => setFilterOpen((v) => !v)}
                      className={`inline-flex h-[22px] w-[22px] items-center justify-center rounded-md cursor-pointer ${
                        treeFilter !== 'all'
                          ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                          : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)]'
                      }`}
                    >
                      <ListFilter className="h-3 w-3" />
                    </button>
                    <AnimatedOverlay
                      open={filterOpen}
                      variant="pop-in"
                      className="mote-glass absolute right-0 top-full z-50 mt-1 w-36 rounded-[14px] p-1 text-[12px]"
                    >
                      {(
                        [
                          ['all', 'All items'],
                          ['folders', 'Folders'],
                          ['notes', 'Notes'],
                          ['collections', 'Collections'],
                          ['canvases', 'Canvases'],
                        ] as const
                      ).map(([id, lbl]) => (
                        <button
                          key={id}
                          type="button"
                          onClick={() => {
                            setTreeFilter(id);
                            setFilterOpen(false);
                          }}
                          className={`block w-full rounded-[8px] px-2 py-1 text-left cursor-pointer ${
                            treeFilter === id
                              ? 'bg-[var(--mote-wash-active)] font-medium text-[var(--mote-fg)]'
                              : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
                          }`}
                        >
                          {lbl}
                        </button>
                      ))}
                    </AnimatedOverlay>
                  </div>

                  {/* Quick Create "+" Popover (Portaled 2×2 four-citizen grid) */}
                  <button
                    type="button"
                    data-testid="sidebar-workspace-add"
                    title="New in Workspace"
                    aria-label="New in Workspace"
                    onMouseDown={(e) => e.stopPropagation()}
                    onClick={(e) => {
                      const rect = e.currentTarget.getBoundingClientRect();
                      setRowMenu(null);
                      setFilterOpen(false);
                      setCreateMenu((prev) =>
                        prev && prev.folderId === null ? null : { folderId: null, folderName: null, anchorRect: rect },
                      );
                    }}
                    className={`inline-flex h-[22px] w-[22px] items-center justify-center rounded-md cursor-pointer ${
                      createMenu && createMenu.folderId === null
                        ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                        : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-active)] hover:text-[var(--mote-fg)]'
                    }`}
                  >
                    <Plus className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            </DroppableZone>

            {treeFilter !== 'all' && (
              <div className="flex items-center justify-between px-2 py-0.5 text-[11px] text-[var(--mote-accent)]">
                <span className="capitalize">Showing: {treeFilter}</span>
                <button type="button" onClick={() => setTreeFilter('all')} className="hover:underline cursor-pointer">
                  Clear
                </button>
              </div>
            )}

            {/* Pinned Agent-Native System Spaces: Skills & Memory (zero duplication with user tree) */}
            {treeFilter === 'all' && (
              <div className="mb-1 space-y-[2px] border-b border-[var(--mote-border)]/70 pb-1.5">
                <button
                  type="button"
                  data-sidebar-item="true"
                  data-testid="sidebar-skills"
                  onMouseEnter={() => {
                    preloadRouteChunk('skills');
                    void prefetchSkills(api);
                  }}
                  onFocus={() => {
                    preloadRouteChunk('skills');
                    void prefetchSkills(api);
                  }}
                  onClick={() => navigate({ kind: 'skills' })}
                  className={rowCls(route.kind === 'skills')}
                >
                  <Blocks className="h-[14.5px] w-[14.5px] shrink-0 opacity-80" />
                  <span className="min-w-0 flex-1 truncate text-left">Skills</span>
                  {skillsCount > 0 && (
                    <span className="inline-flex w-[24px] shrink-0 items-center justify-center text-[11px] tabular-nums text-[var(--mote-muted)]">
                      {skillsCount}
                    </span>
                  )}
                </button>
                <button
                  type="button"
                  data-sidebar-item="true"
                  data-testid="sidebar-memory"
                  onMouseEnter={() => preloadRouteChunk('collection')}
                  onFocus={() => preloadRouteChunk('collection')}
                  onClick={() => navigate({ kind: 'collection', collectionId: SYS_COLLECTION_MEMORY_ID })}
                  className={rowCls(
                    route.kind === 'collection' && route.collectionId === SYS_COLLECTION_MEMORY_ID,
                  )}
                >
                  <Brain className="h-[14.5px] w-[14.5px] shrink-0 opacity-80" />
                  <span className="min-w-0 flex-1 truncate text-left">Memory</span>
                  <span className="flex shrink-0 items-center justify-end gap-1.5">
                    {memoryStats.needsReview > 0 && (
                      <span
                        title={`${memoryStats.needsReview} memory item(s) need review`}
                        className="h-[6px] w-[6px] rounded-full bg-amber-500"
                      />
                    )}
                    {memoryStats.total > 0 && (
                      <span className="inline-flex w-[24px] shrink-0 items-center justify-center text-[11px] tabular-nums text-[var(--mote-muted)]">
                        {memoryStats.total}
                      </span>
                    )}
                  </span>
                </button>
              </div>
            )}

            {renderWorkspaceTree(null, 0)}
          </div>
        </div>

        <DragOverlay>
          {draggingItem ? (
            <div className="mote-glass mote-drag-lift rounded-[10px] px-2.5 py-1 text-xs font-medium">
              {draggingItem.label}
            </div>
          ) : null}
        </DragOverlay>
      </DndContext>

      {/* Bottom Utility Rail: single hairline divider above Hidden (when shown) or Footer (1:1 mygo-0.1.1) */}
      <div className="shrink-0 border-t border-[var(--mote-border)]">
        {desktopSettings.show_hidden_in_sidebar && (
          <div className="px-[6px] pt-[6px]">
            <button
              type="button"
              data-sidebar-item="true"
              onMouseEnter={() => preloadRouteChunk('hidden')}
              onFocus={() => preloadRouteChunk('hidden')}
              onClick={() => navigate({ kind: 'hidden' })}
              className={rowCls(route.kind === 'hidden')}
            >
              <EyeOff className="h-[14.5px] w-[14.5px] shrink-0 opacity-75" />
              <span className="min-w-0 flex-1 truncate text-left">Hidden</span>
            </button>
          </div>
        )}

        {/* Bottom 44px Footer: concentric 6px inset on left/right/bottom -> 8px buttons (14 - 6 = 8) */}
        <div className="flex h-[44px] items-center gap-[4px] border-t border-[var(--mote-border)]/60 px-[6px] text-[13px]">
          {isRelayConnected ? (
            <button
              type="button"
              data-testid="sidebar-relay-status"
              title={`Synced via ${relayLabel} — open Sync & Data settings`}
              onClick={() => navigate({ kind: 'settings', tab: 'sync' })}
              className={`mote-nav-row flex h-[32px] min-w-0 flex-1 items-center gap-[8px] rounded-[8px] px-[7px] text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--mote-accent)]/50 cursor-pointer ${
                route.kind === 'settings' && route.tab === 'sync'
                  ? 'mote-nav-row-active font-medium text-[var(--mote-fg)]'
                  : 'text-[var(--mote-fg)]/85 hover:text-[var(--mote-fg)]'
              }`}
            >
              <span className={`h-[7px] w-[7px] shrink-0 rounded-full ${relayDotClass}`} />
              <span className="min-w-0 flex-1 truncate text-[12.5px] font-medium">{relayLabel}</span>
            </button>
          ) : (
            <button
              ref={wsSwitcherBtnRef}
              type="button"
              data-testid="sidebar-workspace-switcher"
              title={`Workspace: ${activeWorkspaceName} — click to switch or create`}
              onClick={openWorkspaceSwitcher}
              className={`mote-nav-row flex h-[32px] min-w-0 flex-1 items-center gap-[8px] rounded-[8px] px-[7px] text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--mote-accent)]/50 cursor-pointer ${
                vaultModalOpen
                  ? 'mote-nav-row-active font-medium text-[var(--mote-fg)]'
                  : 'text-[var(--mote-fg)]/85 hover:text-[var(--mote-fg)]'
              }`}
            >
              <span className="inline-flex h-[20px] w-[20px] shrink-0 items-center justify-center rounded-full bg-[var(--mote-accent-soft)] text-[11px] font-semibold text-[var(--mote-accent)]">
                {(activeWorkspaceName[0] || 'M').toUpperCase()}
              </span>
              <span className="min-w-0 flex-1 truncate text-[12.5px] font-medium">{activeWorkspaceName}</span>
              <ChevronsUpDown className="h-[13px] w-[13px] shrink-0 text-[var(--mote-muted)]" />
            </button>
          )}

          <button
            type="button"
            title={`Settings${formatShortcutDisplay('open_settings', prefs.shortcuts) ? ` (${formatShortcutDisplay('open_settings', prefs.shortcuts)})` : ''}`}
            aria-label="Settings"
            onMouseEnter={() => preloadRouteChunk('settings')}
            onFocus={() => preloadRouteChunk('settings')}
            onClick={() => navigate({ kind: 'settings' })}
            className={`mote-nav-row inline-flex h-[32px] w-[30px] shrink-0 items-center justify-center rounded-[8px] cursor-pointer ${
              route.kind === 'settings' && route.tab !== 'trash'
                ? 'mote-nav-row-active text-[var(--mote-fg)]'
                : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Settings className="h-[14.5px] w-[14.5px] shrink-0" />
          </button>

          <button
            type="button"
            title={trashCount > 0 ? `Trash (${trashCount})` : 'Trash'}
            aria-label={trashCount > 0 ? `Trash (${trashCount})` : 'Trash'}
            onMouseEnter={() => preloadRouteChunk('settings')}
            onFocus={() => preloadRouteChunk('settings')}
            onClick={() => navigate({ kind: 'settings', tab: 'trash' })}
            className={`mote-nav-row inline-flex h-[32px] shrink-0 items-center justify-center gap-1 rounded-[8px] cursor-pointer ${
              trashCount > 0 ? 'px-2' : 'w-[30px]'
            } ${
              route.kind === 'settings' && route.tab === 'trash'
                ? 'mote-nav-row-active font-medium text-[var(--mote-fg)]'
                : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Trash2 className="h-[14.5px] w-[14.5px] shrink-0" />
            {trashCount > 0 && (
              <span className="text-[11px] font-medium tabular-nums">{trashCount > 99 ? '99+' : trashCount}</span>
            )}
          </button>
        </div>
      </div>

      {/* Portaled 2×2 Quick Create Popover for Workspace & Folder hover "+" */}
      {createMenu && (
        <QuickCreateMenu
          folderId={createMenu.folderId}
          folderName={createMenu.folderName}
          anchorRect={createMenu.anchorRect}
          align="left"
          onClose={() => setCreateMenu(null)}
          onFolderCreated={(created) => {
            if (created.parent_id) {
              setExpanded((prev) => {
                const next = new Set(prev);
                next.add(created.parent_id!);
                void updatePrefs({ expanded_folder_ids: Array.from(next) });
                return next;
              });
            }
            setRenaming({ kind: 'folder', id: created.id, draft: created.name });
          }}
        />
      )}

      {/* Anchored Row Overflow Menu (Portal to body so never clipped by sidebar bounds) */}
      {rowMenu &&
        createPortal(
          <div
            ref={menuRef}
            style={{ left: rowMenu.x, top: rowMenu.y }}
            className="mote-glass mote-pop-in fixed z-[65] w-[196px] rounded-[16px] p-1.5 text-[12.5px]"
          >
            <div className="truncate border-b border-[var(--mote-border)] px-2.5 py-1 text-[11px] font-medium text-[var(--mote-muted)]">
              {rowMenu.label}
            </div>
            <button
              type="button"
              onClick={() => {
                setRenaming({ kind: rowMenu.kind, id: rowMenu.id, draft: rowMenu.label });
                setRowMenu(null);
              }}
              className="mt-1 flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Pencil className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Rename
            </button>
            <button
              type="button"
              onClick={() => {
                setMoveTarget({ kind: rowMenu.kind, id: rowMenu.id, label: rowMenu.label });
                setRowMenu(null);
              }}
              className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to…
            </button>
            <button
              type="button"
              onClick={async () => {
                const { kind, id, label } = rowMenu;
                setRowMenu(null);
                try {
                  await setWorkspaceEntityHidden(api, kind, id, true);
                  await refreshWorkspace();
                  pushToast({
                    kind: 'undo',
                    message: `Moved "${label}" to Hidden`,
                    onUndo: async () => {
                      await setWorkspaceEntityHidden(api, kind, id, false);
                      await refreshWorkspace();
                    },
                  });
                } catch (err) {
                  pushToast({ kind: 'error', message: `Hide failed: ${err instanceof Error ? err.message : String(err)}` });
                }
              }}
              className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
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
              className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 text-[var(--mote-danger)] hover:bg-red-500/10 cursor-pointer"
            >
              <Trash2 className="h-3.5 w-3.5" /> Move to Trash
            </button>
          </div>,
          document.body,
        )}

      {/* Anchored Liquid Glass Workspace Switcher Popover (replaces legacy empty modal) */}
      {!isRelayConnected &&
        vaultModalOpen &&
        wsPopoverPos &&
        createPortal(
          <div
            ref={wsPopoverRef}
            data-testid="workspace-switcher-popover"
            style={{
              left: Math.min(wsPopoverPos.left, window.innerWidth - 300),
              bottom: wsPopoverPos.bottom,
              width: Math.min(308, Math.max(264, wsPopoverPos.width)),
            }}
            className="mote-glass-popover mote-pop-up fixed z-[75] rounded-[18px] p-2 text-[12.5px]"
          >
            <div className="flex items-center justify-between px-2.5 pt-1 pb-1.5">
              <span className="text-[11px] font-semibold tracking-wide text-[var(--mote-muted)] uppercase">
                Workspaces
              </span>
              <span className="text-[10.5px] text-[var(--mote-muted)]">{allWorkspaces.length} local</span>
            </div>

            {allWorkspaces.length >= 5 && (
              <div className="mote-field-pill mx-1 mb-2 flex h-[30px] items-center gap-1.5 px-3 text-[12px]">
                <Search className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
                <input
                  autoFocus
                  value={vaultQuery}
                  onChange={(e) => setVaultQuery(e.target.value)}
                  placeholder="Filter workspaces…"
                  className="h-full min-w-0 flex-1 bg-transparent p-0 leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
                />
                {vaultQuery && (
                  <button
                    type="button"
                    title="Clear filter"
                    onClick={() => setVaultQuery('')}
                    className="text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                )}
              </div>
            )}

            <div className="max-h-[240px] space-y-0.5 overflow-y-auto px-0.5">
              {filteredVaults.length === 0 ? (
                <div className="px-2.5 py-4 text-center text-[11.5px] text-[var(--mote-muted)]">
                  No workspaces matching “{vaultQuery.trim()}”
                </div>
              ) : (
                filteredVaults.map((v) => (
                  <div
                    key={v.path}
                    className={`group flex items-center gap-2 rounded-[10px] px-2 py-1.5 transition-colors ${
                      v.isCurrent ? 'bg-[var(--mote-wash-active)]/70' : 'hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <button
                      type="button"
                      onClick={() => {
                        setVaultModalOpen(false);
                        if (!v.isCurrent) void switchVault(v.path);
                      }}
                      className="flex min-w-0 flex-1 items-center gap-2.5 text-left cursor-pointer"
                    >
                      <span
                        className={`inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[12px] font-semibold ${
                          v.isCurrent
                            ? 'bg-[var(--mote-accent)] text-white'
                            : 'bg-[var(--mote-surface-subtle)] text-[var(--mote-muted)]'
                        }`}
                      >
                        {(v.name[0] || 'M').toUpperCase()}
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate text-[12.5px] font-medium text-[var(--mote-fg)]">{v.name}</span>
                        </div>
                        <div className="truncate font-mono text-[10.5px] text-[var(--mote-muted)]">
                          {compactHomePath(v.path)}
                        </div>
                      </div>
                    </button>

                    {v.isCurrent ? (
                      <div className="flex shrink-0 items-center gap-1">
                        <button
                          type="button"
                          title="Reveal workspace folder in Finder"
                          aria-label="Reveal workspace folder in Finder"
                          onClick={(e) => {
                            e.stopPropagation();
                            void window.moteDesktop?.showItemInFolder(v.path);
                          }}
                          className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] opacity-0 transition-opacity hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] group-hover:opacity-100 focus-visible:opacity-100 cursor-pointer"
                        >
                          <FolderOpen className="h-3.5 w-3.5" />
                        </button>
                        <Check className="h-3.5 w-3.5 text-[var(--mote-accent)]" />
                      </div>
                    ) : (
                      <button
                        type="button"
                        title="Remove from recent workspaces"
                        aria-label={`Remove ${v.name} from recent workspaces`}
                        onClick={async (e) => {
                          e.stopPropagation();
                          try {
                            await api.removeRecentVault(v.path);
                            setRemovedVaultPaths((prev) => new Set(prev).add(v.path));
                          } catch (err) {
                            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                          }
                        }}
                        className="inline-flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded-[6px] text-[var(--mote-muted)] opacity-0 transition-opacity hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] group-hover:opacity-100 focus-visible:opacity-100 cursor-pointer"
                      >
                        <X className="h-3 w-3" />
                      </button>
                    )}
                  </div>
                ))
              )}
            </div>

            <div className="mt-1.5 border-t border-[var(--mote-border)] pt-1.5">
              <button
                type="button"
                onClick={async () => {
                  setVaultModalOpen(false);
                  const chosen = await window.moteDesktop?.pickFolder('Open or Create Workspace Folder', dataDir);
                  if (chosen) await switchVault(chosen);
                }}
                className="flex h-[32px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[12.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <FolderPlus className="h-3.5 w-3.5 text-[var(--mote-accent)]" />
                <span>Open or Create Workspace…</span>
              </button>
            </div>
          </div>,
          document.body,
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
    </aside>
  );

  if (floating) return panelBody;

  return (
    <div className="relative flex h-full shrink-0">
      {panelBody}
      {/* Straddling Right-Edge Sidebar Resizer outside overflow-hidden glass edge (1:1 mygo-0.1.1 sidebar.go:1194) */}
      <div
        onMouseDown={startResize}
        title="Drag to resize sidebar"
        className="group absolute top-0 -right-[7px] bottom-0 z-[25] flex w-[14px] cursor-col-resize items-center justify-center py-[24px]"
      >
        <div className="h-full w-[2px] rounded-full bg-transparent transition-colors group-hover:bg-[var(--mote-accent)]/60" />
      </div>
    </div>
  );
}

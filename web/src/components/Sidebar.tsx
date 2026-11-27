import {
  ChevronDown,
  ChevronRight,
  Folder,
  FolderPlus,
  Hash,
  List,
  MoreHorizontal,
  PanelLeftClose,
  Pencil,
  Pin,
  Plus,
  Search,
  Settings,
  Sparkles,
  Table2,
  Trash2,
  X,
} from 'lucide-react';
import { useEffect, useRef, useState, type DragEvent } from 'react';
import { SYS_DEFAULT_DATABASE_ID, orderAtEnd, orderBetween } from '../core';
import type { FolderRecord, ViewType } from '../db';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { SyncIndicator } from './SyncIndicator';
import { DRAG_MIME_FOLDER, DRAG_MIME_NOTE, navTargetEquals, type NavTarget } from './types';
import { getOptionDotClass } from './ui/utils';

interface SidebarProps {
  workspace: WorkspaceData;
  navTarget: NavTarget;
  activeNoteId: string | null;
  onNavigate: (target: NavTarget) => void;
  onCollapse: () => void;
  onOpenSearch: () => void;
  onOpenSettings: (initialTab?: 'sync' | 'appearance' | 'export') => void;
  onQuickCreateNote: () => void;
  mobileOpen: boolean;
  onCloseMobile: () => void;
}

type FolderDropPosition = 'before' | 'inside' | 'after' | null;

export function Sidebar({
  workspace,
  navTarget,
  activeNoteId,
  onNavigate,
  onCollapse,
  onOpenSearch,
  onOpenSettings,
  onQuickCreateNote,
  mobileOpen,
  onCloseMobile,
}: SidebarProps) {
  const { services, pushToast } = useMote();
  const { repo } = services;

  const [expandedFolders, setExpandedFolders] = useState<Set<string>>(() => new Set());
  const [tagsExpanded, setTagsExpanded] = useState(true);
  const [dbExpanded, setDbExpanded] = useState(true);

  // Creating folder inline (null = not creating, '__root__' = root, or parentFolderId)
  const [creatingParentId, setCreatingParentId] = useState<string | null>(null);
  const [newFolderName, setNewFolderName] = useState('');

  // Renaming folder inline
  const [renamingFolderId, setRenamingFolderId] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState('');

  // Folder action menu
  const [menuFolderId, setMenuFolderId] = useState<string | null>(null);

  // Safe delete confirmation modal
  const [deletingFolder, setDeletingFolder] = useState<FolderRecord | null>(null);

  // Top '+' quick action popover
  const [plusMenuOpen, setPlusMenuOpen] = useState(false);
  const plusMenuRef = useRef<HTMLDivElement>(null);

  // Database inline rename & create view
  const [renamingDb, setRenamingDb] = useState(false);
  const [dbNameDraft, setDbNameDraft] = useState('');
  const [creatingView, setCreatingView] = useState(false);
  const [newViewName, setNewViewName] = useState('');
  const [newViewType, setNewViewType] = useState<ViewType>('table');

  // Drag & Drop highlight states
  const [dropInbox, setDropInbox] = useState(false);
  const [dropRootFolders, setDropRootFolders] = useState(false);
  const [dropDatabase, setDropDatabase] = useState(false);
  const [folderDropState, setFolderDropState] = useState<{
    folderId: string;
    pos: FolderDropPosition;
  } | null>(null);

  useEffect(() => {
    if (!plusMenuOpen && !menuFolderId) return;
    const onDown = (e: MouseEvent) => {
      if (plusMenuRef.current && !plusMenuRef.current.contains(e.target as Node)) {
        setPlusMenuOpen(false);
      }
      if (menuFolderId) {
        const target = e.target as HTMLElement;
        if (!target.closest('[data-folder-menu]')) {
          setMenuFolderId(null);
        }
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [plusMenuOpen, menuFolderId]);

  const toggleExpand = (folderId: string) => {
    setExpandedFolders((prev) => {
      const next = new Set(prev);
      if (next.has(folderId)) next.delete(folderId);
      else next.add(folderId);
      return next;
    });
  };

  const startCreateFolder = (parentId: string | null) => {
    if (parentId) {
      setExpandedFolders((prev) => new Set(prev).add(parentId));
    }
    setCreatingParentId(parentId ?? '__root__');
    setNewFolderName('');
  };

  const commitCreateFolder = async () => {
    const trimmed = newFolderName.trim();
    const parentId = creatingParentId === '__root__' ? null : creatingParentId;
    setCreatingParentId(null);
    setNewFolderName('');
    if (!trimmed) return;
    const created = await repo.createFolder({ name: trimmed, parent_id: parentId });
    onNavigate({ kind: 'folder', folderId: created.id });
    onCloseMobile();
  };

  const commitRenameFolder = async () => {
    const fid = renamingFolderId;
    const trimmed = renameValue.trim();
    setRenamingFolderId(null);
    if (!fid || !trimmed) return;
    await repo.renameFolder(fid, trimmed);
  };

  const handleConfirmDeleteFolder = async () => {
    if (!deletingFolder) return;
    const fid = deletingFolder.id;
    const fname = deletingFolder.name;
    setDeletingFolder(null);
    await repo.softDeleteFolder(fid);
    if (navTarget.kind === 'folder' && navTarget.folderId === fid) {
      const parentId = workspace.folderTree.effectiveParentMap.get(fid) ?? null;
      onNavigate(parentId ? { kind: 'folder', folderId: parentId } : { kind: 'inbox' });
    }
    pushToast({
      tone: 'info',
      title: `已删除目录「${fname}」`,
      description: '内部笔记与子目录已安全回退，可在回收站随时还原该目录。',
      actionLabel: '撤销',
      onAction: () => {
        void repo.restoreFolder(fid);
      },
    });
  };

  const handleEnableDatabase = async () => {
    setPlusMenuOpen(false);
    await repo.enableDefaultDatabase();
    setDbExpanded(true);
    onNavigate({ kind: 'database' });
    onCloseMobile();
    pushToast({
      tone: 'success',
      title: '已启用单数据表',
      description: '可在侧栏下方使用结构化列表/表格视图与自定义属性。',
    });
  };

  const handleCreateDbView = async () => {
    const trimmed = newViewName.trim();
    setCreatingView(false);
    setNewViewName('');
    if (!trimmed) return;
    const created = await repo.createView({
      database_id: SYS_DEFAULT_DATABASE_ID,
      name: trimmed,
      view_type: newViewType,
      filter: { scope: { kind: 'database', id: SYS_DEFAULT_DATABASE_ID }, conditions: [] },
      sort: [{ field: 'updated_hlc', direction: 'desc' }],
    });
    onNavigate({ kind: 'database', viewId: created.id });
    onCloseMobile();
  };

  // Drag & Drop handlers
  const handleDropOnInbox = async (e: DragEvent) => {
    e.preventDefault();
    setDropInbox(false);
    const noteId = e.dataTransfer.getData(DRAG_MIME_NOTE);
    if (noteId) {
      await repo.moveNotePlacement(noteId, { folder_id: null, database_id: null });
      pushToast({ tone: 'info', title: '已移回随手记' });
    }
  };

  const handleDropOnDatabase = async (e: DragEvent) => {
    e.preventDefault();
    setDropDatabase(false);
    const noteId = e.dataTransfer.getData(DRAG_MIME_NOTE);
    if (noteId && workspace.defaultDatabase) {
      await repo.moveNotePlacement(noteId, {
        folder_id: null,
        database_id: SYS_DEFAULT_DATABASE_ID,
      });
      pushToast({ tone: 'info', title: `已移入「${workspace.defaultDatabase.name}」` });
    }
  };

  const handleDropOnRootFolders = async (e: DragEvent) => {
    e.preventDefault();
    setDropRootFolders(false);
    const draggedFolderId = e.dataTransfer.getData(DRAG_MIME_FOLDER);
    if (draggedFolderId) {
      const rootIds = workspace.folderTree.childrenMap.get(null) ?? [];
      const rootOrders = rootIds
        .map((id) => workspace.folderById.get(id)?.sort_order)
        .filter((s): s is string => Boolean(s));
      await repo.moveFolder(draggedFolderId, null, orderAtEnd(rootOrders));
    }
  };

  const handleDropOnFolder = async (
    e: DragEvent,
    targetFolder: FolderRecord,
    position: FolderDropPosition,
  ) => {
    e.preventDefault();
    e.stopPropagation();
    setFolderDropState(null);

    const noteId = e.dataTransfer.getData(DRAG_MIME_NOTE);
    if (noteId) {
      await repo.moveNotePlacement(noteId, { folder_id: targetFolder.id, database_id: null });
      pushToast({ tone: 'info', title: `已移入目录「${targetFolder.name}」` });
      return;
    }

    const draggedFolderId = e.dataTransfer.getData(DRAG_MIME_FOLDER);
    if (!draggedFolderId || draggedFolderId === targetFolder.id) return;

    // Prevent dropping a folder into its own descendant
    const descendants = workspace.folderTree.descendantIds(draggedFolderId);
    if (descendants.has(targetFolder.id)) return;

    if (position === 'inside' || !position) {
      const childIds = workspace.folderTree.childrenMap.get(targetFolder.id) ?? [];
      const childOrders = childIds
        .map((id) => workspace.folderById.get(id)?.sort_order)
        .filter((s): s is string => Boolean(s));
      await repo.moveFolder(draggedFolderId, targetFolder.id, orderAtEnd(childOrders));
      setExpandedFolders((prev) => new Set(prev).add(targetFolder.id));
    } else {
      const targetParentId = workspace.folderTree.effectiveParentMap.get(targetFolder.id) ?? null;
      const siblingIds = (workspace.folderTree.childrenMap.get(targetParentId) ?? []).filter(
        (id) => id !== draggedFolderId,
      );
      const targetIdx = siblingIds.indexOf(targetFolder.id);
      const beforeId = position === 'before' ? siblingIds[targetIdx - 1] : targetFolder.id;
      const afterId = position === 'before' ? targetFolder.id : siblingIds[targetIdx + 1];
      const beforeOrder = beforeId ? workspace.folderById.get(beforeId)?.sort_order : null;
      const afterOrder = afterId ? workspace.folderById.get(afterId)?.sort_order : null;
      const nextOrder = orderBetween(beforeOrder, afterOrder);
      await repo.moveFolder(draggedFolderId, targetParentId, nextOrder);
    }
  };

  const renderFolderTree = (parentId: string | null, depth: number) => {
    const childIds = workspace.folderTree.childrenMap.get(parentId) ?? [];
    const showCreatorHere =
      (parentId === null && creatingParentId === '__root__') ||
      (parentId !== null && creatingParentId === parentId);

    return (
      <div>
        {childIds.map((fid) => {
          const folder = workspace.folderById.get(fid);
          if (!folder || folder.deleted_at !== null) return null;
          const subIds = workspace.folderTree.childrenMap.get(fid) ?? [];
          const hasChildren = subIds.length > 0 || creatingParentId === fid;
          const isExpanded = expandedFolders.has(fid);
          const isActive =
            !activeNoteId && navTargetEquals(navTarget, { kind: 'folder', folderId: fid });
          const count = workspace.counts.folderSubtree.get(fid) ?? 0;
          const isDropTarget = folderDropState?.folderId === fid;
          const dropPos = isDropTarget ? folderDropState.pos : null;

          return (
            <div key={fid}>
              <div
                draggable
                onDragStart={(e) => {
                  e.dataTransfer.setData(DRAG_MIME_FOLDER, fid);
                  e.dataTransfer.effectAllowed = 'move';
                }}
                onDragOver={(e) => {
                  const types = Array.from(e.dataTransfer.types);
                  const isNote = types.includes(DRAG_MIME_NOTE);
                  const isFolder = types.includes(DRAG_MIME_FOLDER);
                  if (!isNote && !isFolder) return;
                  e.preventDefault();
                  e.stopPropagation();
                  if (isNote) {
                    setFolderDropState({ folderId: fid, pos: 'inside' });
                    return;
                  }
                  const rect = e.currentTarget.getBoundingClientRect();
                  const ratio = (e.clientY - rect.top) / Math.max(1, rect.height);
                  const pos: FolderDropPosition =
                    ratio < 0.25 ? 'before' : ratio > 0.75 ? 'after' : 'inside';
                  setFolderDropState({ folderId: fid, pos });
                }}
                onDragLeave={() => {
                  if (folderDropState?.folderId === fid) setFolderDropState(null);
                }}
                onDrop={(e) => void handleDropOnFolder(e, folder, dropPos)}
                style={{ paddingLeft: `${8 + depth * 14}px` }}
                className={`group relative flex h-8 items-center gap-1 rounded-lg pr-1.5 text-[13px] transition-colors ${
                  dropPos === 'inside'
                    ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)]'
                    : isActive
                      ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                      : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                {dropPos === 'before' && (
                  <div className="pointer-events-none absolute inset-x-2 top-0 h-0.5 rounded-full bg-[var(--accent)]" />
                )}
                {dropPos === 'after' && (
                  <div className="pointer-events-none absolute inset-x-2 bottom-0 h-0.5 rounded-full bg-[var(--accent)]" />
                )}

                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    toggleExpand(fid);
                  }}
                  aria-label={isExpanded ? '折叠子目录' : '展开子目录'}
                  className={`flex h-5 w-5 shrink-0 items-center justify-center rounded text-[var(--text-muted)] hover:bg-[var(--bg-active)] ${
                    hasChildren ? 'opacity-80' : 'opacity-0 group-hover:opacity-40'
                  }`}
                >
                  {isExpanded ? (
                    <ChevronDown className="h-3.5 w-3.5" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5" />
                  )}
                </button>

                {renamingFolderId === fid ? (
                  <input
                    autoFocus
                    type="text"
                    value={renameValue}
                    onChange={(e) => setRenameValue(e.target.value)}
                    onBlur={() => void commitRenameFolder()}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        void commitRenameFolder();
                      } else if (e.key === 'Escape') {
                        setRenamingFolderId(null);
                      }
                    }}
                    className="min-w-0 flex-1 rounded bg-[var(--bg-paper)] px-1.5 py-0.5 text-xs text-[var(--text-primary)] outline-none ring-1 ring-[var(--accent)]"
                  />
                ) : (
                  <button
                    type="button"
                    onClick={() => {
                      onNavigate({ kind: 'folder', folderId: fid });
                      onCloseMobile();
                    }}
                    className="flex min-w-0 flex-1 items-center gap-1.5 py-1 text-left"
                  >
                    <Folder className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
                    <span className="truncate">{folder.name}</span>
                  </button>
                )}

                {count > 0 && renamingFolderId !== fid && (
                  <span className="tabular-nums text-[11px] text-[var(--text-muted)] group-hover:hidden">
                    {count}
                  </span>
                )}

                <div className="hidden items-center gap-0.5 group-hover:flex">
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      startCreateFolder(fid);
                    }}
                    title="新建子目录"
                    aria-label={`在 ${folder.name} 下新建子目录`}
                    className="rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-active)] hover:text-[var(--text-primary)]"
                  >
                    <Plus className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      setMenuFolderId((cur) => (cur === fid ? null : fid));
                    }}
                    title="目录操作"
                    aria-label={`${folder.name} 目录操作`}
                    data-folder-menu
                    className="rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-active)] hover:text-[var(--text-primary)]"
                  >
                    <MoreHorizontal className="h-3.5 w-3.5" />
                  </button>
                </div>

                {menuFolderId === fid && (
                  <div
                    data-folder-menu
                    className="absolute right-1 top-full z-50 mt-1 w-36 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-1 shadow-lg"
                  >
                    <button
                      type="button"
                      onClick={() => {
                        setMenuFolderId(null);
                        startCreateFolder(fid);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <FolderPlus className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                      新建子目录
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setMenuFolderId(null);
                        setRenamingFolderId(fid);
                        setRenameValue(folder.name);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <Pencil className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                      重命名
                    </button>
                    {workspace.folderTree.effectiveParentMap.get(fid) !== null && (
                      <button
                        type="button"
                        onClick={async () => {
                          setMenuFolderId(null);
                          await repo.moveFolder(fid, null);
                        }}
                        className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                      >
                        <Folder className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                        移至顶层
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => {
                        setMenuFolderId(null);
                        setDeletingFolder(folder);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-xs text-rose-600 hover:bg-rose-500/10 dark:text-rose-400"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      删除目录
                    </button>
                  </div>
                )}
              </div>

              {isExpanded && renderFolderTree(fid, depth + 1)}
            </div>
          );
        })}

        {showCreatorHere && (
          <div
            style={{ paddingLeft: `${26 + depth * 14}px` }}
            className="flex h-8 items-center gap-1.5 pr-2"
          >
            <Folder className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
            <input
              autoFocus
              type="text"
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              onBlur={() => void commitCreateFolder()}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void commitCreateFolder();
                } else if (e.key === 'Escape') {
                  setCreatingParentId(null);
                  setNewFolderName('');
                }
              }}
              placeholder="输入目录名回车…"
              aria-label="新目录名称"
              className="min-w-0 flex-1 rounded-md bg-[var(--bg-paper)] px-2 py-1 text-xs text-[var(--text-primary)] outline-none ring-1 ring-[var(--accent)]"
            />
          </div>
        )}
      </div>
    );
  };

  const sidebarBody = (
    <aside
      aria-label="主导航侧栏"
      className="flex h-full w-60 shrink-0 select-none flex-col bg-[var(--bg-sidebar)] text-[var(--text-primary)]"
    >
      {/* Top brand bar */}
      <div className="flex h-12 shrink-0 items-center justify-between px-3">
        <button
          type="button"
          onClick={() => {
            onNavigate({ kind: 'inbox' });
            onCloseMobile();
          }}
          className="flex items-center gap-2 rounded-lg px-1.5 py-1 text-[15px] font-semibold tracking-tight text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          <span className="inline-flex h-5 w-5 items-center justify-center rounded-md bg-[var(--text-primary)] text-[11px] font-bold text-[var(--bg-paper)]">
            M
          </span>
          <span>Mote</span>
        </button>

        <div className="flex items-center gap-0.5">
          {/* Quick '+' menu */}
          <div ref={plusMenuRef} className="relative">
            <button
              type="button"
              onClick={() => setPlusMenuOpen((v) => !v)}
              title="新建…"
              aria-label="新建菜单"
              data-testid="sidebar-plus-btn"
              className="flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Plus className="h-4 w-4" />
            </button>
            {plusMenuOpen && (
              <div className="absolute right-0 top-full z-50 mt-1 w-44 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-1 shadow-lg">
                <button
                  type="button"
                  onClick={() => {
                    setPlusMenuOpen(false);
                    onQuickCreateNote();
                    onCloseMobile();
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  <Sparkles className="h-3.5 w-3.5 text-amber-500" />
                  新建随手记
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setPlusMenuOpen(false);
                    startCreateFolder(null);
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  <FolderPlus className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                  新建根目录
                </button>
                {!workspace.defaultDatabase && (
                  <>
                    <div className="my-1 border-t border-[var(--border-faint)]" />
                    <button
                      type="button"
                      onClick={() => void handleEnableDatabase()}
                      data-testid="enable-database-menu-btn"
                      className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <Table2 className="h-3.5 w-3.5 text-[var(--accent)]" />
                      启用数据表
                    </button>
                  </>
                )}
              </div>
            )}
          </div>

          <button
            type="button"
            onClick={() => {
              onCloseMobile();
              onOpenSearch();
            }}
            title="搜索 (⌘K)"
            aria-label="打开搜索 (⌘K)"
            data-testid="sidebar-search-btn"
            className="flex h-7 items-center gap-1 rounded-md px-1.5 text-[11px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <Search className="h-3.5 w-3.5" />
            <span className="hidden font-mono text-[10px] sm:inline">⌘K</span>
          </button>

          <button
            type="button"
            onClick={() => {
              if (mobileOpen) onCloseMobile();
              else onCollapse();
            }}
            title="收起侧栏 (⌘\)"
            aria-label="收起侧栏"
            className="flex h-7 w-7 items-center justify-center rounded-md text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            {mobileOpen ? <X className="h-4 w-4" /> : <PanelLeftClose className="h-4 w-4" />}
          </button>
        </div>
      </div>

      {/* Scrollable navigation area */}
      <nav className="flex-1 space-y-4 overflow-y-auto px-2 py-1 mote-scroll">
        {/* Primary entries */}
        <div className="space-y-0.5">
          <button
            type="button"
            onClick={() => {
              onNavigate({ kind: 'inbox' });
              onCloseMobile();
            }}
            onDragOver={(e) => {
              if (e.dataTransfer.types.includes(DRAG_MIME_NOTE)) {
                e.preventDefault();
                setDropInbox(true);
              }
            }}
            onDragLeave={() => setDropInbox(false)}
            onDrop={(e) => void handleDropOnInbox(e)}
            data-testid="nav-inbox"
            className={`flex h-8 w-full items-center justify-between rounded-lg px-2.5 text-[13px] transition-colors ${
              dropInbox
                ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)]'
                : !activeNoteId && navTarget.kind === 'inbox'
                  ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            }`}
          >
            <span className="flex items-center gap-2">
              <Sparkles className="h-4 w-4 text-amber-500" />
              <span>随手记</span>
            </span>
            {workspace.counts.inbox > 0 && (
              <span
                data-testid="inbox-count-badge"
                className="rounded-full bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] tabular-nums text-[var(--text-muted)]"
              >
                {workspace.counts.inbox}
              </span>
            )}
          </button>

          <button
            type="button"
            onClick={() => {
              onNavigate({ kind: 'all' });
              onCloseMobile();
            }}
            data-testid="nav-all"
            className={`flex h-8 w-full items-center justify-between rounded-lg px-2.5 text-[13px] transition-colors ${
              !activeNoteId && navTarget.kind === 'all'
                ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            }`}
          >
            <span className="flex items-center gap-2">
              <List className="h-4 w-4 text-[var(--text-muted)]" />
              <span>全部笔记</span>
            </span>
            {workspace.counts.all > 0 && (
              <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                {workspace.counts.all}
              </span>
            )}
          </button>

          <button
            type="button"
            onClick={() => {
              onNavigate({ kind: 'pinned' });
              onCloseMobile();
            }}
            data-testid="nav-pinned"
            className={`flex h-8 w-full items-center justify-between rounded-lg px-2.5 text-[13px] transition-colors ${
              !activeNoteId && navTarget.kind === 'pinned'
                ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            }`}
          >
            <span className="flex items-center gap-2">
              <Pin className="h-4 w-4 text-[var(--text-muted)]" />
              <span>置顶</span>
            </span>
            {workspace.counts.pinned > 0 && (
              <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                {workspace.counts.pinned}
              </span>
            )}
          </button>
        </div>

        {/* Multi-level Folder Tree Section */}
        <div>
          <div
            onDragOver={(e) => {
              if (e.dataTransfer.types.includes(DRAG_MIME_FOLDER)) {
                e.preventDefault();
                setDropRootFolders(true);
              }
            }}
            onDragLeave={() => setDropRootFolders(false)}
            onDrop={(e) => void handleDropOnRootFolders(e)}
            className={`mb-1 flex items-center justify-between rounded-md px-2.5 py-1 ${
              dropRootFolders ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)]' : ''
            }`}
          >
            <span className="text-[11px] font-medium tracking-wide text-[var(--text-muted)]">
              目录
            </span>
            <button
              type="button"
              onClick={() => startCreateFolder(null)}
              title="新建根目录"
              aria-label="新建根目录"
              data-testid="new-root-folder-btn"
              className="rounded p-0.5 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Plus className="h-3.5 w-3.5" />
            </button>
          </div>

          {workspace.liveFolders.length === 0 && creatingParentId !== '__root__' ? (
            <button
              type="button"
              onClick={() => startCreateFolder(null)}
              className="w-full rounded-lg px-2.5 py-1.5 text-left text-xs text-[var(--text-muted)]/80 transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-secondary)]"
            >
              + 创建第一个目录
            </button>
          ) : (
            renderFolderTree(null, 0)
          )}
        </div>

        {/* Tags Section (collapsible) */}
        <div>
          <button
            type="button"
            onClick={() => setTagsExpanded((v) => !v)}
            className="mb-1 flex w-full items-center justify-between rounded-md px-2.5 py-1 text-[11px] font-medium tracking-wide text-[var(--text-muted)] hover:text-[var(--text-secondary)]"
          >
            <span>标签</span>
            {tagsExpanded ? (
              <ChevronDown className="h-3 w-3" />
            ) : (
              <ChevronRight className="h-3 w-3" />
            )}
          </button>

          {tagsExpanded && (
            <div className="space-y-0.5">
              {workspace.tagOptions.length === 0 ? (
                <div className="px-2.5 py-1 text-xs text-[var(--text-muted)]/70">
                  输入 #标签 自动归集
                </div>
              ) : (
                workspace.tagOptions.map((opt) => {
                  const isActive =
                    !activeNoteId &&
                    navTargetEquals(navTarget, { kind: 'tag', tagOptionId: opt.id });
                  const cnt = workspace.counts.tags.get(opt.id) ?? 0;
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      onClick={() => {
                        onNavigate({ kind: 'tag', tagOptionId: opt.id });
                        onCloseMobile();
                      }}
                      className={`flex h-7 w-full items-center justify-between rounded-lg px-2.5 text-[13px] transition-colors ${
                        isActive
                          ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                          : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                      }`}
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        <span
                          className={`h-2 w-2 shrink-0 rounded-full ${getOptionDotClass(opt.color)}`}
                        />
                        <Hash className="h-3 w-3 shrink-0 text-[var(--text-muted)]/70 -mr-1.5" />
                        <span className="truncate">{opt.label}</span>
                      </span>
                      {cnt > 0 && (
                        <span className="tabular-nums text-[11px] text-[var(--text-muted)]">
                          {cnt}
                        </span>
                      )}
                    </button>
                  );
                })
              )}
            </div>
          )}
        </div>

        {/* Invisible Single Database Section — ONLY rendered after user enables it! */}
        {workspace.defaultDatabase && (
          <div data-testid="sidebar-database-section">
            <div
              onDragOver={(e) => {
                if (e.dataTransfer.types.includes(DRAG_MIME_NOTE)) {
                  e.preventDefault();
                  setDropDatabase(true);
                }
              }}
              onDragLeave={() => setDropDatabase(false)}
              onDrop={(e) => void handleDropOnDatabase(e)}
              className={`group flex items-center justify-between rounded-lg px-2 py-1 transition-colors ${
                dropDatabase ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)]' : ''
              }`}
            >
              <button
                type="button"
                onClick={() => setDbExpanded((v) => !v)}
                className="flex min-w-0 flex-1 items-center gap-1 text-left text-[11px] font-medium tracking-wide text-[var(--text-muted)] hover:text-[var(--text-secondary)]"
              >
                {dbExpanded ? (
                  <ChevronDown className="h-3 w-3 shrink-0" />
                ) : (
                  <ChevronRight className="h-3 w-3 shrink-0" />
                )}
                {renamingDb ? (
                  <input
                    autoFocus
                    type="text"
                    value={dbNameDraft}
                    onClick={(e) => e.stopPropagation()}
                    onChange={(e) => setDbNameDraft(e.target.value)}
                    onBlur={async () => {
                      const trimmed = dbNameDraft.trim();
                      setRenamingDb(false);
                      if (trimmed) {
                        await repo.updateDatabase(SYS_DEFAULT_DATABASE_ID, { name: trimmed });
                      }
                    }}
                    onKeyDown={async (e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        const trimmed = dbNameDraft.trim();
                        setRenamingDb(false);
                        if (trimmed) {
                          await repo.updateDatabase(SYS_DEFAULT_DATABASE_ID, { name: trimmed });
                        }
                      } else if (e.key === 'Escape') {
                        setRenamingDb(false);
                      }
                    }}
                    className="w-28 rounded bg-[var(--bg-paper)] px-1 text-xs text-[var(--text-primary)] outline-none ring-1 ring-[var(--accent)]"
                  />
                ) : (
                  <span className="truncate">{workspace.defaultDatabase.name}</span>
                )}
              </button>

              <div className="hidden items-center gap-0.5 group-hover:flex">
                <button
                  type="button"
                  title="重命名数据表"
                  onClick={() => {
                    setDbNameDraft(workspace.defaultDatabase?.name ?? '数据表');
                    setRenamingDb(true);
                  }}
                  className="rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  <Pencil className="h-3 w-3" />
                </button>
                <button
                  type="button"
                  title="新建过滤视图"
                  onClick={() => {
                    setDbExpanded(true);
                    setCreatingView(true);
                  }}
                  className="rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>

            {dbExpanded && (
              <div className="mt-0.5 space-y-0.5">
                <button
                  type="button"
                  data-testid="nav-database-root"
                  onClick={() => {
                    onNavigate({ kind: 'database' });
                    onCloseMobile();
                  }}
                  className={`flex h-8 w-full items-center justify-between rounded-lg px-2.5 text-[13px] transition-colors ${
                    !activeNoteId && navTarget.kind === 'database' && !navTarget.viewId
                      ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                      : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                  }`}
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <Table2 className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
                    <span className="truncate">{workspace.defaultDatabase.name}</span>
                  </span>
                  {workspace.counts.database > 0 && (
                    <span className="tabular-nums text-[11px] text-[var(--text-muted)]">
                      {workspace.counts.database}
                    </span>
                  )}
                </button>

                {workspace.databaseViews.map((v) => {
                  const isActive =
                    !activeNoteId &&
                    navTarget.kind === 'database' &&
                    navTarget.viewId === v.id;
                  return (
                    <button
                      key={v.id}
                      type="button"
                      onClick={() => {
                        onNavigate({ kind: 'database', viewId: v.id });
                        onCloseMobile();
                      }}
                      className={`flex h-7 w-full items-center gap-2 rounded-lg pl-7 pr-2.5 text-xs transition-colors ${
                        isActive
                          ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                          : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                      }`}
                    >
                      {v.view_type === 'table' ? (
                        <Table2 className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
                      ) : (
                        <List className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
                      )}
                      <span className="truncate">{v.name}</span>
                    </button>
                  );
                })}

                {creatingView && (
                  <div className="space-y-1.5 rounded-lg bg-[var(--bg-paper)] p-2 shadow-sm ring-1 ring-[var(--border-subtle)]">
                    <input
                      autoFocus
                      type="text"
                      value={newViewName}
                      onChange={(e) => setNewViewName(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          void handleCreateDbView();
                        } else if (e.key === 'Escape') {
                          setCreatingView(false);
                        }
                      }}
                      placeholder="视图名称…"
                      className="w-full rounded bg-[var(--bg-subtle)] px-2 py-1 text-xs outline-none"
                    />
                    <div className="flex items-center justify-between gap-1">
                      <div className="flex gap-1">
                        <button
                          type="button"
                          onClick={() => setNewViewType('list')}
                          className={`rounded px-1.5 py-0.5 text-[11px] ${
                            newViewType === 'list'
                              ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
                              : 'text-[var(--text-muted)]'
                          }`}
                        >
                          列表
                        </button>
                        <button
                          type="button"
                          onClick={() => setNewViewType('table')}
                          className={`rounded px-1.5 py-0.5 text-[11px] ${
                            newViewType === 'table'
                              ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
                              : 'text-[var(--text-muted)]'
                          }`}
                        >
                          表格
                        </button>
                      </div>
                      <button
                        type="button"
                        onClick={() => void handleCreateDbView()}
                        className="rounded bg-[var(--accent)] px-2 py-0.5 text-[11px] text-white"
                      >
                        创建
                      </button>
                    </div>
                  </div>
                )}
              </div>
            )}
          </div>
        )}
      </nav>

      {/* Footer: Trash, Settings, 6px Sync Dot */}
      <div className="shrink-0 border-t border-[var(--border-faint)] px-2 py-2">
        <div className="flex items-center justify-between gap-1">
          <div className="flex items-center gap-0.5">
            <button
              type="button"
              onClick={() => {
                onNavigate({ kind: 'trash' });
                onCloseMobile();
              }}
              data-testid="nav-trash"
              className={`inline-flex h-8 items-center gap-1.5 rounded-lg px-2 text-xs transition-colors ${
                !activeNoteId && navTarget.kind === 'trash'
                  ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              }`}
            >
              <Trash2 className="h-3.5 w-3.5" />
              <span>回收站</span>
              {workspace.counts.trash > 0 && (
                <span className="tabular-nums text-[10px]">{workspace.counts.trash}</span>
              )}
            </button>

            <button
              type="button"
              onClick={() => {
                onCloseMobile();
                onOpenSettings('appearance');
              }}
              data-testid="nav-settings"
              className="inline-flex h-8 items-center gap-1.5 rounded-lg px-2 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Settings className="h-3.5 w-3.5" />
              <span>设置</span>
            </button>
          </div>

          <SyncIndicator
            pendingOutboxCount={workspace.pendingOutboxCount}
            pendingBlobCount={workspace.pendingBlobCount}
            onOpenSyncSettings={() => {
              onCloseMobile();
              onOpenSettings('sync');
            }}
            align="left"
            popoverClassName="max-md:-left-44"
            compact
          />
        </div>
      </div>
    </aside>
  );

  return (
    <>
      {/* Desktop persistent sidebar */}
      <div className="hidden h-full md:block">{sidebarBody}</div>

      {/* Mobile slide-over drawer */}
      {mobileOpen && (
        <div
          className="fixed inset-0 z-50 flex bg-black/30 backdrop-blur-[1px] md:hidden"
          onClick={onCloseMobile}
        >
          <div className="h-full shadow-2xl" onClick={(e) => e.stopPropagation()}>
            {sidebarBody}
          </div>
        </div>
      )}

      {/* Safe Delete Folder Confirmation Modal */}
      {deletingFolder && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 p-4 backdrop-blur-[1px]"
          onClick={() => setDeletingFolder(null)}
        >
          <div
            className="w-full max-w-sm rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-5 shadow-xl"
            onClick={(e) => e.stopPropagation()}
            role="dialog"
            aria-label="确认删除目录"
          >
            <h3 className="text-sm font-semibold text-[var(--text-primary)]">
              删除目录「{deletingFolder.name}」？
            </h3>
            <p className="mt-2 text-xs leading-relaxed text-[var(--text-secondary)]">
              仅删除目录本身，内部笔记与子目录将安全回退至上级目录（顶层目录则退回随手记），绝不级联丢失任何数据。你也可以随时在回收站中显式还原该目录。
            </p>
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setDeletingFolder(null)}
                className="rounded-lg px-3 py-1.5 text-xs font-medium text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
              >
                取消
              </button>
              <button
                type="button"
                onClick={() => void handleConfirmDeleteFolder()}
                data-testid="confirm-delete-folder-btn"
                className="rounded-lg bg-rose-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-rose-700"
              >
                确认删除目录
              </button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}

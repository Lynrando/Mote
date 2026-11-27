import {
  ChevronDown,
  ChevronRight,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  Hash,
  Home,
  Keyboard,
  LayoutTemplate,
  List,
  MoreHorizontal,
  PanelLeftClose,
  PenTool,
  Pencil,
  Pin,
  Plus,
  Search,
  Settings,
  Table2,
  Trash2,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type DragEvent, type MouseEvent as ReactMouseEvent } from 'react';
import {
  SYS_DEFAULT_DATABASE_ID,
  orderAtEnd,
  orderBetween,
  type FolderRecord,
  type NoteSummary,
  type ViewType,
  type WhiteboardSummary,
} from '../core';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { DRAG_MIME_FOLDER, DRAG_MIME_NOTE, navTargetEquals, type NavTarget } from './types';
import { getNoteDisplayTitle } from './ui/utils';

interface SidebarProps {
  workspace: WorkspaceData;
  navTarget: NavTarget;
  activeNoteId: string | null;
  activeWhiteboardId?: string | null;
  width: number;
  onResizeWidth: (width: number) => void;
  onNavigate: (target: NavTarget) => void;
  onOpenNote: (noteId: string) => void;
  onOpenWhiteboard?: (whiteboardId: string) => void;
  onCollapse: () => void;
  onOpenSearch: () => void;
  onOpenSettings: (initialTab?: 'appearance' | 'database' | 'local') => void;
  onOpenShortcuts?: () => void;
  onCreateBlankNote: (opts?: { folderId?: string | null; databaseId?: string | null }) => void;
  onCreateWhiteboard?: (opts?: { folderId?: string | null; title?: string }) => void;
}

type FolderDropPosition = 'before' | 'inside' | 'after' | null;

const FOLDER_CTX_MENU_WIDTH = 192;
const FOLDER_CTX_MENU_HEIGHT = 188;
const VIEWPORT_PADDING = 8;

function clampContextMenuPosition(clientX: number, clientY: number): { x: number; y: number } {
  const vw = typeof window !== 'undefined' ? window.innerWidth : 1280;
  const vh = typeof window !== 'undefined' ? window.innerHeight : 800;
  const maxX = Math.max(VIEWPORT_PADDING, vw - FOLDER_CTX_MENU_WIDTH - VIEWPORT_PADDING);
  const maxY = Math.max(VIEWPORT_PADDING, vh - FOLDER_CTX_MENU_HEIGHT - VIEWPORT_PADDING);
  return {
    x: Math.max(VIEWPORT_PADDING, Math.min(clientX, maxX)),
    y: Math.max(VIEWPORT_PADDING, Math.min(clientY, maxY)),
  };
}

function isEditableFocusTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  return target.isContentEditable;
}

export function Sidebar({
  workspace,
  navTarget,
  activeNoteId,
  activeWhiteboardId = null,
  width,
  onResizeWidth,
  onNavigate,
  onOpenNote,
  onOpenWhiteboard,
  onCollapse,
  onOpenSearch,
  onOpenSettings,
  onOpenShortcuts,
  onCreateBlankNote,
  onCreateWhiteboard,
}: SidebarProps) {
  const { api, isDesktop, refreshWorkspace, pushToast } = useMote();

  const [expandedFolders, setExpandedFolders] = useState<Set<string>>(() => new Set());
  const [pinnedExpanded, setPinnedExpanded] = useState(true);
  const [tagsExpanded, setTagsExpanded] = useState(false);
  const [dbExpanded, setDbExpanded] = useState(true);

  // Inline folder creation
  const [creatingParentId, setCreatingParentId] = useState<string | null>(null);
  const [newFolderName, setNewFolderName] = useState('');

  // Inline folder rename
  const [renamingFolderId, setRenamingFolderId] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const renameCancelledRef = useRef(false);

  // Action menus & right-click folder context menu
  const [menuFolderId, setMenuFolderId] = useState<string | null>(null);
  const [menuNoteId, setMenuNoteId] = useState<string | null>(null);
  const [folderContextMenu, setFolderContextMenu] = useState<{
    folder: FolderRecord;
    x: number;
    y: number;
  } | null>(null);
  const [deletingFolder, setDeletingFolder] = useState<FolderRecord | null>(null);

  // Database view creation
  const [creatingView, setCreatingView] = useState(false);
  const [newViewName, setNewViewName] = useState('');
  const [newViewType, setNewViewType] = useState<ViewType>('table');

  // Drag & Drop highlight states
  const [dropHome, setDropHome] = useState(false);
  const [dropDatabase, setDropDatabase] = useState(false);
  const [folderDropState, setFolderDropState] = useState<{
    folderId: string;
    pos: FolderDropPosition;
  } | null>(null);

  // Sidebar width resize
  const resizingRef = useRef(false);

  const startRenameFolder = useCallback((folder: FolderRecord) => {
    renameCancelledRef.current = false;
    setMenuFolderId(null);
    setMenuNoteId(null);
    setFolderContextMenu(null);
    setRenamingFolderId(folder.id);
    setRenameValue(folder.name);
  }, []);

  useEffect(() => {
    if (!menuFolderId && !menuNoteId && !folderContextMenu) return;
    const onDown = (e: MouseEvent) => {
      const target = e.target as HTMLElement;
      if (!target.closest('[data-sidebar-menu]')) {
        setMenuFolderId(null);
        setMenuNoteId(null);
        setFolderContextMenu(null);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setMenuFolderId(null);
        setMenuNoteId(null);
        setFolderContextMenu(null);
      }
    };
    const onDismiss = () => {
      setFolderContextMenu(null);
    };
    document.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('resize', onDismiss);
    window.addEventListener('scroll', onDismiss, true);
    return () => {
      document.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('resize', onDismiss);
      window.removeEventListener('scroll', onDismiss, true);
    };
  }, [menuFolderId, menuNoteId, folderContextMenu]);

  // Global F2 shortcut to rename the currently selected folder in the sidebar
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'F2' || e.isComposing || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) {
        return;
      }
      if (renamingFolderId !== null) return;
      if (isEditableFocusTarget(e.target)) return;
      if (!activeNoteId && navTarget.kind === 'folder') {
        const folder = workspace.folderById.get(navTarget.folderId);
        if (folder && folder.deleted_at === null) {
          e.preventDefault();
          startRenameFolder(folder);
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [activeNoteId, navTarget, renamingFolderId, workspace.folderById, startRenameFolder]);

  const startResize = (e: React.MouseEvent) => {
    e.preventDefault();
    resizingRef.current = true;
    const startX = e.clientX;
    const startW = width;
    const onMove = (ev: MouseEvent) => {
      if (!resizingRef.current) return;
      onResizeWidth(startW + (ev.clientX - startX));
    };
    const onUp = () => {
      resizingRef.current = false;
      document.removeEventListener('mousemove', onMove);
      document.removeEventListener('mouseup', onUp);
    };
    document.addEventListener('mousemove', onMove);
    document.addEventListener('mouseup', onUp);
  };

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
    try {
      const siblingIds = workspace.folderTree.childrenMap.get(parentId) ?? [];
      const siblingOrders = siblingIds
        .map((id) => workspace.folderById.get(id)?.sort_order)
        .filter((s): s is string => Boolean(s));
      const created = await api.createFolder({
        name: trimmed,
        parent_id: parentId,
        sort_order: orderAtEnd(siblingOrders),
      });
      await refreshWorkspace();
      onNavigate({ kind: 'folder', folderId: created.id });
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '创建目录失败',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  const commitRenameFolder = async () => {
    if (renameCancelledRef.current) {
      renameCancelledRef.current = false;
      setRenamingFolderId(null);
      return;
    }
    const fid = renamingFolderId;
    const trimmed = renameValue.trim();
    setRenamingFolderId(null);
    if (!fid || !trimmed) return;
    const currentFolder = workspace.folderById.get(fid);
    if (currentFolder && currentFolder.name === trimmed) return;
    try {
      await api.patchFolder(fid, { name: trimmed });
      await refreshWorkspace();
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '重命名目录失败',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  const handleFolderContextMenu = (e: ReactMouseEvent, folder: FolderRecord) => {
    e.preventDefault();
    e.stopPropagation();
    setMenuFolderId(null);
    setMenuNoteId(null);
    const pos = clampContextMenuPosition(e.clientX, e.clientY);
    setFolderContextMenu({ folder, x: pos.x, y: pos.y });
  };

  const handleConfirmDeleteFolder = async () => {
    if (!deletingFolder) return;
    const fid = deletingFolder.id;
    const fname = deletingFolder.name;
    setDeletingFolder(null);
    try {
      await api.deleteFolder(fid);
      await refreshWorkspace();
      if (navTarget.kind === 'folder' && navTarget.folderId === fid) {
        const parentId = workspace.folderTree.effectiveParentMap.get(fid) ?? null;
        onNavigate(parentId ? { kind: 'folder', folderId: parentId } : { kind: 'home' });
      }
      pushToast({
        tone: 'info',
        title: `已删除目录「${fname}」`,
        description: '目录内的文档已安全保留，可在回收站随时还原该目录。',
        actionLabel: '撤销',
        onAction: () => {
          void api.restoreFolder(fid).then(() => refreshWorkspace());
        },
      });
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '删除目录失败',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  const handleCreateDbView = async () => {
    const trimmed = newViewName.trim();
    setCreatingView(false);
    setNewViewName('');
    if (!trimmed) return;
    try {
      const created = await api.createView({
        database_id: SYS_DEFAULT_DATABASE_ID,
        name: trimmed,
        view_type: newViewType,
        filter: { scope: { kind: 'database', id: SYS_DEFAULT_DATABASE_ID }, conditions: [] },
        sort: [{ field: 'updated_at', direction: 'desc' }],
      });
      await refreshWorkspace();
      onNavigate({ kind: 'database', viewId: created.id });
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '创建视图失败',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  // Drag & drop handlers
  const handleDropOnHome = async (e: DragEvent) => {
    e.preventDefault();
    setDropHome(false);
    const noteId = e.dataTransfer.getData(DRAG_MIME_NOTE);
    if (noteId) {
      await api.patchNote(noteId, {
        folder_id: null,
        database_id: null,
        set_placement: true,
      });
      await refreshWorkspace();
      pushToast({ tone: 'info', title: '已移至我的文档根目录' });
      return;
    }
    const draggedFolderId = e.dataTransfer.getData(DRAG_MIME_FOLDER);
    if (draggedFolderId) {
      const rootIds = workspace.folderTree.childrenMap.get(null) ?? [];
      const rootOrders = rootIds
        .map((id) => workspace.folderById.get(id)?.sort_order)
        .filter((s): s is string => Boolean(s));
      await api.patchFolder(draggedFolderId, {
        parent_id: null,
        set_parent: true,
        sort_order: orderAtEnd(rootOrders),
      });
      await refreshWorkspace();
    }
  };

  const handleDropOnDatabase = async (e: DragEvent) => {
    e.preventDefault();
    setDropDatabase(false);
    const noteId = e.dataTransfer.getData(DRAG_MIME_NOTE);
    if (noteId && workspace.defaultDatabase) {
      await api.patchNote(noteId, {
        folder_id: null,
        database_id: SYS_DEFAULT_DATABASE_ID,
        set_placement: true,
      });
      await refreshWorkspace();
      pushToast({ tone: 'info', title: `已移入「${workspace.defaultDatabase.name}」` });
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
      await api.patchNote(noteId, {
        folder_id: targetFolder.id,
        database_id: null,
        set_placement: true,
      });
      await refreshWorkspace();
      pushToast({ tone: 'info', title: `已移入「${targetFolder.name}」` });
      return;
    }

    const draggedFolderId = e.dataTransfer.getData(DRAG_MIME_FOLDER);
    if (!draggedFolderId || draggedFolderId === targetFolder.id) return;

    const descendants = workspace.folderTree.descendantIds(draggedFolderId);
    if (descendants.has(targetFolder.id)) return;

    try {
      if (position === 'inside' || !position) {
        const childIds = workspace.folderTree.childrenMap.get(targetFolder.id) ?? [];
        const childOrders = childIds
          .map((id) => workspace.folderById.get(id)?.sort_order)
          .filter((s): s is string => Boolean(s));
        await api.patchFolder(draggedFolderId, {
          parent_id: targetFolder.id,
          set_parent: true,
          sort_order: orderAtEnd(childOrders),
        });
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
        await api.patchFolder(draggedFolderId, {
          parent_id: targetParentId,
          set_parent: true,
          sort_order: orderBetween(beforeOrder, afterOrder),
        });
      }
      await refreshWorkspace();
    } catch (err) {
      pushToast({
        tone: 'warning',
        title: '无法移动目录',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  const renderNoteTreeRow = (note: NoteSummary, depth: number, keyPrefix = 'tree') => {
    const isActive = activeNoteId === note.id;
    const title = getNoteDisplayTitle(note);

    return (
      <div
        key={`${keyPrefix}-${note.id}`}
        draggable
        onDragStart={(e) => {
          e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
          e.dataTransfer.effectAllowed = 'copyMove';
        }}
        style={{ paddingLeft: `${8 + depth * 14}px` }}
        className={`group relative flex h-[30px] items-center gap-1.5 rounded-[9px] pr-1.5 text-[13px] transition-colors ${
          isActive
            ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
            : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
        }`}
      >
        <button
          type="button"
          onClick={() => onOpenNote(note.id)}
          data-testid={`sidebar-note-${note.id}`}
          className="flex min-w-0 flex-1 items-center gap-2 py-1 text-left"
        >
          <FileText
            className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-55"
            strokeWidth={1.65}
          />
          <span className="truncate">{title}</span>
        </button>

        <button
          type="button"
          data-sidebar-menu
          onClick={(e) => {
            e.stopPropagation();
            setMenuFolderId(null);
            setMenuNoteId((cur) => (cur === note.id ? null : note.id));
          }}
          aria-label={`${title} 操作`}
          className="hidden h-5 w-5 shrink-0 items-center justify-center rounded-[6px] text-[var(--text-muted)] hover:bg-[var(--bg-active)] hover:text-[var(--text-primary)] group-hover:flex"
        >
          <MoreHorizontal className="h-3.5 w-3.5" />
        </button>

        {menuNoteId === note.id && (
          <div
            data-sidebar-menu
            className="mote-popover absolute right-1 top-full z-50 mt-1 w-36 rounded-[10px] p-1"
          >
            <button
              type="button"
              onClick={async () => {
                setMenuNoteId(null);
                await api.patchNote(note.id, { pinned: !note.pinned });
                await refreshWorkspace();
              }}
              className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <Pin className="h-3.5 w-3.5 opacity-70" />
              {note.pinned ? '取消置顶' : '置顶文档'}
            </button>
            <button
              type="button"
              onClick={async () => {
                setMenuNoteId(null);
                await api.deleteNote(note.id);
                await refreshWorkspace();
                pushToast({
                  tone: 'info',
                  title: '已移至回收站',
                  actionLabel: '撤销',
                  onAction: () => void api.restoreNote(note.id).then(() => refreshWorkspace()),
                });
              }}
              className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-xs text-[var(--danger)] hover:bg-[var(--danger-soft)]"
            >
              <Trash2 className="h-3.5 w-3.5" />
              移至回收站
            </button>
          </div>
        )}
      </div>
    );
  };

  const renderWhiteboardTreeRow = (wb: WhiteboardSummary, depth: number) => {
    const isActive = activeWhiteboardId === wb.id;
    const title = wb.title.trim() || '未命名白板';

    return (
      <div
        key={`tree-wb-${wb.id}`}
        style={{ paddingLeft: `${8 + depth * 14}px` }}
        className={`group relative flex h-[30px] items-center gap-1.5 rounded-[9px] pr-1.5 text-[13px] transition-colors ${
          isActive
            ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
            : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
        }`}
      >
        <button
          type="button"
          onClick={() => onOpenWhiteboard?.(wb.id)}
          data-testid={`sidebar-whiteboard-${wb.id}`}
          className="flex min-w-0 flex-1 items-center gap-2 py-1 text-left"
        >
          <PenTool
            className="h-3.5 w-3.5 shrink-0 text-[var(--icon-primary)] opacity-55"
            strokeWidth={1.65}
          />
          <span className="truncate">{title}</span>
        </button>
      </div>
    );
  };

  /**
   * Unified Folder + Document Tree (quiet.md pattern):
   * Folders expand in place to reveal subfolders, direct notes, and folder-assigned whiteboards.
   */
  const renderUnifiedTree = (parentId: string | null, depth: number) => {
    const childFolderIds = workspace.folderTree.childrenMap.get(parentId) ?? [];
    const directNotes = workspace.notesByFolderId.get(parentId) ?? [];
    const directWhiteboards =
      parentId !== null ? (workspace.whiteboardsByFolderId.get(parentId) ?? []) : [];
    const showCreatorHere =
      (parentId === null && creatingParentId === '__root__') ||
      (parentId !== null && creatingParentId === parentId);

    return (
      <div className="space-y-[1px]">
        {childFolderIds.map((fid) => {
          const folder = workspace.folderById.get(fid);
          if (!folder || folder.deleted_at !== null) return null;
          const subFolderIds = workspace.folderTree.childrenMap.get(fid) ?? [];
          const folderNotes = workspace.notesByFolderId.get(fid) ?? [];
          const folderWhiteboards = workspace.whiteboardsByFolderId.get(fid) ?? [];
          const hasChildren =
            subFolderIds.length > 0 ||
            folderNotes.length > 0 ||
            folderWhiteboards.length > 0 ||
            creatingParentId === fid;
          const isExpanded = expandedFolders.has(fid);
          const isActive =
            !activeNoteId &&
            !activeWhiteboardId &&
            navTargetEquals(navTarget, { kind: 'folder', folderId: fid });
          const count = workspace.counts.folderSubtree.get(fid) ?? 0;
          const isDropTarget = folderDropState?.folderId === fid;
          const dropPos = isDropTarget ? folderDropState.pos : null;

          return (
            <div key={fid}>
              <div
                draggable
                onContextMenu={(e) => handleFolderContextMenu(e, folder)}
                onDragStart={(e) => {
                  e.dataTransfer.setData(DRAG_MIME_FOLDER, fid);
                  e.dataTransfer.effectAllowed = 'copyMove';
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
                style={{ paddingLeft: `${4 + depth * 14}px` }}
                className={`group relative flex h-[30px] items-center gap-0.5 rounded-[9px] pr-1.5 text-[13px] transition-colors ${
                  dropPos === 'inside'
                    ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)]'
                    : isActive
                      ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                      : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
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
                  aria-label={isExpanded ? `折叠 ${folder.name}` : `展开 ${folder.name}`}
                  data-testid={`folder-toggle-${fid}`}
                  className={`flex h-5 w-5 shrink-0 items-center justify-center rounded-[6px] text-[var(--text-muted)] hover:bg-[var(--bg-active)] hover:text-[var(--text-primary)] ${
                    hasChildren ? 'opacity-80' : 'opacity-0 group-hover:opacity-45'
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
                    aria-label="重命名目录"
                    data-testid="sidebar-folder-rename-input"
                    onFocus={(e) => e.currentTarget.select()}
                    onChange={(e) => setRenameValue(e.target.value)}
                    onBlur={() => void commitRenameFolder()}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                        e.preventDefault();
                        void commitRenameFolder();
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        renameCancelledRef.current = true;
                        setRenamingFolderId(null);
                      }
                    }}
                    className="min-w-0 flex-1 rounded-[6px] bg-[var(--bg-paper)] px-1.5 py-0.5 text-xs text-[var(--text-primary)] outline-none ring-1 ring-[var(--accent)]"
                  />
                ) : (
                  <button
                    type="button"
                    onClick={() => onNavigate({ kind: 'folder', folderId: fid })}
                    onKeyDown={(e) => {
                      if (e.key === 'F2' && !e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey) {
                        e.preventDefault();
                        e.stopPropagation();
                        startRenameFolder(folder);
                      }
                    }}
                    data-testid={`sidebar-folder-${fid}`}
                    className="flex min-w-0 flex-1 items-center gap-1.5 py-1 text-left"
                  >
                    {isExpanded ? (
                      <FolderOpen
                        className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-70"
                        strokeWidth={1.65}
                      />
                    ) : (
                      <Folder
                        className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-70"
                        strokeWidth={1.65}
                      />
                    )}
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
                      setExpandedFolders((prev) => new Set(prev).add(fid));
                      onCreateBlankNote({ folderId: fid });
                    }}
                    title="在此目录新建文档"
                    aria-label={`在 ${folder.name} 下新建文档`}
                    className="flex h-5 w-5 items-center justify-center rounded-[6px] text-[var(--text-muted)] hover:bg-[var(--bg-active)] hover:text-[var(--text-primary)]"
                  >
                    <Plus className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    data-sidebar-menu
                    onClick={(e) => {
                      e.stopPropagation();
                      setMenuNoteId(null);
                      setMenuFolderId((cur) => (cur === fid ? null : fid));
                    }}
                    title="目录操作"
                    aria-label={`${folder.name} 目录操作`}
                    className="flex h-5 w-5 items-center justify-center rounded-[6px] text-[var(--text-muted)] hover:bg-[var(--bg-active)] hover:text-[var(--text-primary)]"
                  >
                    <MoreHorizontal className="h-3.5 w-3.5" />
                  </button>
                </div>

                {menuFolderId === fid && (
                  <div
                    data-sidebar-menu
                    className="mote-popover absolute right-1 top-full z-50 mt-1 w-40 rounded-[10px] p-1"
                  >
                    <button
                      type="button"
                      onClick={() => {
                        setMenuFolderId(null);
                        setExpandedFolders((prev) => new Set(prev).add(fid));
                        onCreateBlankNote({ folderId: fid });
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <FileText className="h-3.5 w-3.5 opacity-65" />
                      新建文档
                    </button>
                    {onCreateWhiteboard && (
                      <button
                        type="button"
                        onClick={() => {
                          setMenuFolderId(null);
                          setExpandedFolders((prev) => new Set(prev).add(fid));
                          onCreateWhiteboard({ folderId: fid });
                        }}
                        className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                      >
                        <PenTool className="h-3.5 w-3.5 opacity-65" />
                        新建白板
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => {
                        setMenuFolderId(null);
                        startCreateFolder(fid);
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <FolderPlus className="h-3.5 w-3.5 opacity-65" />
                      新建子目录
                    </button>
                    <button
                      type="button"
                      onClick={() => startRenameFolder(folder)}
                      className="flex w-full items-center justify-between gap-2 rounded-[8px] px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <span className="flex items-center gap-2">
                        <Pencil className="h-3.5 w-3.5 opacity-65" />
                        重命名
                      </span>
                      <span className="font-mono text-[10px] text-[var(--text-muted)]">F2</span>
                    </button>
                    {workspace.folderTree.effectiveParentMap.get(fid) !== null && (
                      <button
                        type="button"
                        onClick={async () => {
                          setMenuFolderId(null);
                          await api.patchFolder(fid, { parent_id: null, set_parent: true });
                          await refreshWorkspace();
                        }}
                        className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                      >
                        <Folder className="h-3.5 w-3.5 opacity-65" />
                        移至顶层
                      </button>
                    )}
                    <div className="my-1 border-t border-[var(--border-faint)]" />
                    <button
                      type="button"
                      onClick={() => {
                        setMenuFolderId(null);
                        setDeletingFolder(folder);
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-xs text-[var(--danger)] hover:bg-[var(--danger-soft)]"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      删除目录
                    </button>
                  </div>
                )}
              </div>

              {isExpanded && renderUnifiedTree(fid, depth + 1)}
            </div>
          );
        })}

        {showCreatorHere && (
          <div
            style={{ paddingLeft: `${24 + depth * 14}px` }}
            className="flex h-[30px] items-center gap-1.5 pr-1.5"
          >
            <Folder className="h-4 w-4 shrink-0 text-[var(--accent)]" strokeWidth={1.7} />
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
              placeholder="目录名称回车…"
              aria-label="新目录名称"
              className="min-w-0 flex-1 rounded-[8px] bg-[var(--bg-paper)] px-2 py-0.5 text-xs text-[var(--text-primary)] outline-none ring-1 ring-[var(--accent)]"
            />
          </div>
        )}

        {/* Direct notes inside this folder (or root-level notes when parentId === null) */}
        {directNotes.map((note) =>
          renderNoteTreeRow(note, parentId === null ? depth : depth + 0.5, 'tree'),
        )}

        {/* Standalone whiteboards assigned to this folder */}
        {directWhiteboards.map((wb) =>
          renderWhiteboardTreeRow(wb, depth + 0.5),
        )}
      </div>
    );
  };

  return (
    <>
      <aside
        aria-label="主导航侧栏"
        data-testid="sidebar"
        style={{ width: `${width}px` }}
        className="relative flex h-full shrink-0 select-none flex-col bg-[var(--bg-sidebar)] text-[var(--text-primary)]"
      >
        {/* Top bar — NO big brand header; reserves macOS traffic lights when ?desktop=1 */}
        <div
          className={`flex shrink-0 items-center justify-end gap-0.5 px-[14px] ${
            isDesktop ? 'mote-drag-region h-11 pt-2' : 'h-11'
          }`}
        >
          <button
            type="button"
            onClick={() => onCreateBlankNote()}
            title="新建空白文档 (⌘N)"
            aria-label="新建空白文档"
            data-testid="sidebar-new-note-btn"
            className="mote-no-drag flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--icon-primary)] opacity-70 transition-colors hover:bg-[var(--bg-hover)] hover:opacity-100"
          >
            <Plus className="h-[17px] w-[17px]" strokeWidth={1.8} />
          </button>

          <button
            type="button"
            onClick={onOpenSearch}
            title="搜索 (⌘K)"
            aria-label="打开搜索 (⌘K)"
            data-testid="sidebar-search-btn"
            className="mote-no-drag flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--icon-primary)] opacity-70 transition-colors hover:bg-[var(--bg-hover)] hover:opacity-100"
          >
            <Search className="h-[15px] w-[15px]" strokeWidth={1.8} />
          </button>

          <button
            type="button"
            onClick={onCollapse}
            title="收起侧栏 (⌘\)"
            aria-label="收起侧栏"
            className="mote-no-drag flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--icon-primary)] opacity-70 transition-colors hover:bg-[var(--bg-hover)] hover:opacity-100"
          >
            <PanelLeftClose className="h-[16px] w-[16px]" strokeWidth={1.7} />
          </button>
        </div>

        {/* Scrollable unified navigation area */}
        <nav className="flex-1 space-y-4 overflow-y-auto px-[14px] pb-3 pt-1 mote-scroll">
          {/* Pinned shortcuts (ONLY shown when pinned notes exist) */}
          {workspace.pinnedNotes.length > 0 && (
            <div>
              <div className="mb-1 flex items-center justify-between px-1.5">
                <button
                  type="button"
                  onClick={() => onNavigate({ kind: 'pinned' })}
                  data-testid="nav-pinned"
                  className={`flex items-center gap-1.5 text-[11px] font-medium tracking-wide transition-colors ${
                    !activeNoteId && !activeWhiteboardId && navTarget.kind === 'pinned'
                      ? 'text-[var(--text-primary)]'
                      : 'text-[var(--text-muted)] hover:text-[var(--text-secondary)]'
                  }`}
                >
                  <Pin className="h-3 w-3" />
                  <span>置顶</span>
                </button>
                <button
                  type="button"
                  onClick={() => setPinnedExpanded((v) => !v)}
                  aria-label={pinnedExpanded ? '折叠置顶' : '展开置顶'}
                  className="rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)]"
                >
                  {pinnedExpanded ? (
                    <ChevronDown className="h-3 w-3" />
                  ) : (
                    <ChevronRight className="h-3 w-3" />
                  )}
                </button>
              </div>
              {pinnedExpanded && (
                <div className="space-y-[1px]">
                  {workspace.pinnedNotes.map((n) => renderNoteTreeRow(n, 0, 'pin'))}
                </div>
              )}
            </div>
          )}

          {/* Primary entries: 我的文档 + 白板 */}
          <div className="space-y-[1px]">
            <button
              type="button"
              onClick={() => onNavigate({ kind: 'home' })}
              onDragOver={(e) => {
                if (
                  e.dataTransfer.types.includes(DRAG_MIME_NOTE) ||
                  e.dataTransfer.types.includes(DRAG_MIME_FOLDER)
                ) {
                  e.preventDefault();
                  setDropHome(true);
                }
              }}
              onDragLeave={() => setDropHome(false)}
              onDrop={(e) => void handleDropOnHome(e)}
              data-testid="nav-home"
              className={`flex h-[30px] w-full items-center justify-between rounded-[9px] px-2 text-[13px] transition-colors ${
                dropHome
                  ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)]'
                  : !activeNoteId && !activeWhiteboardId && navTarget.kind === 'home'
                    ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                    : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              }`}
            >
              <span className="flex items-center gap-2">
                <Home
                  className="h-4 w-4 text-[var(--icon-primary)] opacity-75"
                  strokeWidth={1.7}
                />
                <span>我的文档</span>
              </span>
              {workspace.counts.home > 0 && (
                <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                  {workspace.counts.home}
                </span>
              )}
            </button>

            <button
              type="button"
              onClick={() => onNavigate({ kind: 'whiteboards' })}
              data-testid="nav-whiteboards"
              className={`flex h-[30px] w-full items-center justify-between rounded-[9px] px-2 text-[13px] transition-colors ${
                !activeNoteId && !activeWhiteboardId && navTarget.kind === 'whiteboards'
                  ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              }`}
            >
              <span className="flex items-center gap-2">
                <PenTool
                  className="h-4 w-4 text-[var(--icon-primary)] opacity-70"
                  strokeWidth={1.65}
                />
                <span>白板</span>
              </span>
              {workspace.counts.whiteboards > 0 && (
                <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                  {workspace.counts.whiteboards}
                </span>
              )}
            </button>
          </div>

          {/* Unified Folders + Documents Tree */}
          <div>
            <div className="mb-1 flex items-center justify-between px-2">
              <span className="text-[11px] font-medium tracking-wide text-[var(--text-muted)]">
                目录与文档
              </span>
              <button
                type="button"
                onClick={() => startCreateFolder(null)}
                title="新建目录"
                aria-label="新建根目录"
                data-testid="new-root-folder-btn"
                className="flex h-5 w-5 items-center justify-center rounded-[6px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                <FolderPlus className="h-3.5 w-3.5" />
              </button>
            </div>

            {workspace.liveFolders.length === 0 &&
            workspace.rootNotes.length === 0 &&
            creatingParentId !== '__root__' ? (
              <div className="px-2 py-2 text-xs text-[var(--text-muted)]">
                点击右上角 + 开始写作
              </div>
            ) : (
              renderUnifiedTree(null, 0)
            )}
          </div>

          {/* Collapsible #Tags (only shown when tags exist) */}
          {workspace.tagsSummary.length > 0 && (
            <div>
              <button
                type="button"
                onClick={() => setTagsExpanded((v) => !v)}
                className="mb-1 flex w-full items-center justify-between rounded-[6px] px-2 py-0.5 text-[11px] font-medium tracking-wide text-[var(--text-muted)] hover:text-[var(--text-secondary)]"
              >
                <span>标签</span>
                {tagsExpanded ? (
                  <ChevronDown className="h-3 w-3" />
                ) : (
                  <ChevronRight className="h-3 w-3" />
                )}
              </button>
              {tagsExpanded && (
                <div className="space-y-[1px]">
                  {workspace.tagsSummary.map((tag) => {
                    const isActive =
                      !activeNoteId &&
                      !activeWhiteboardId &&
                      navTargetEquals(navTarget, { kind: 'tag', tagOptionId: tag.id });
                    return (
                      <button
                        key={tag.id}
                        type="button"
                        onClick={() => onNavigate({ kind: 'tag', tagOptionId: tag.id })}
                        className={`flex h-[30px] w-full items-center justify-between rounded-[9px] px-2 text-[13px] transition-colors ${
                          isActive
                            ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                            : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                        }`}
                      >
                        <span className="flex min-w-0 items-center gap-2">
                          <Hash
                            className="h-3.5 w-3.5 shrink-0 text-[var(--icon-primary)] opacity-55"
                            strokeWidth={1.75}
                          />
                          <span className="truncate">{tag.label}</span>
                        </span>
                        <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                          {tag.count}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* Invisible Single Optional Database — NEVER rendered unless enabled */}
          {workspace.defaultDatabase && (
            <div data-testid="sidebar-database-section">
              <div className="mb-1 flex items-center justify-between px-2">
                <button
                  type="button"
                  onClick={() => setDbExpanded((v) => !v)}
                  className="flex items-center gap-1 text-[11px] font-medium tracking-wide text-[var(--text-muted)] hover:text-[var(--text-secondary)]"
                >
                  <span>数据表</span>
                  {dbExpanded ? (
                    <ChevronDown className="h-3 w-3" />
                  ) : (
                    <ChevronRight className="h-3 w-3" />
                  )}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setDbExpanded(true);
                    setCreatingView(true);
                    setNewViewName('');
                  }}
                  title="新建过滤视图"
                  aria-label="新建数据表视图"
                  className="flex h-5 w-5 items-center justify-center rounded-[6px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>
              </div>

              {dbExpanded && (
                <div className="space-y-[1px]">
                  <button
                    type="button"
                    data-testid="nav-database-root"
                    onClick={() => onNavigate({ kind: 'database' })}
                    onDragOver={(e) => {
                      if (e.dataTransfer.types.includes(DRAG_MIME_NOTE)) {
                        e.preventDefault();
                        setDropDatabase(true);
                      }
                    }}
                    onDragLeave={() => setDropDatabase(false)}
                    onDrop={(e) => void handleDropOnDatabase(e)}
                    className={`flex h-[30px] w-full items-center justify-between rounded-[9px] px-2 text-[13px] transition-colors ${
                      dropDatabase
                        ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)]'
                        : !activeNoteId &&
                            !activeWhiteboardId &&
                            navTarget.kind === 'database' &&
                            !navTarget.viewId
                          ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                          : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                    }`}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      <Table2
                        className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-70"
                        strokeWidth={1.65}
                      />
                      <span className="truncate">{workspace.defaultDatabase.name}</span>
                    </span>
                    {workspace.counts.database > 0 && (
                      <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                        {workspace.counts.database}
                      </span>
                    )}
                  </button>

                  {workspace.databaseViews.map((v) => {
                    const active =
                      !activeNoteId &&
                      !activeWhiteboardId &&
                      navTargetEquals(navTarget, { kind: 'database', viewId: v.id });
                    return (
                      <button
                        key={v.id}
                        type="button"
                        onClick={() => onNavigate({ kind: 'database', viewId: v.id })}
                        style={{ paddingLeft: '22px' }}
                        className={`flex h-[30px] w-full items-center gap-2 rounded-[9px] pr-2 text-[13px] transition-colors ${
                          active
                            ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                            : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                        }`}
                      >
                        {v.view_type === 'table' ? (
                          <Table2 className="h-3.5 w-3.5 opacity-60" />
                        ) : (
                          <List className="h-3.5 w-3.5 opacity-60" />
                        )}
                        <span className="truncate">{v.name}</span>
                      </button>
                    );
                  })}

                  {creatingView && (
                    <div className="mt-1 space-y-1.5 rounded-[10px] bg-[var(--bg-paper)] p-2 mote-frame">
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
                        className="w-full rounded-[8px] bg-[var(--bg-subtle)] px-2 py-1 text-xs outline-none focus:ring-1 focus:ring-[var(--accent)]"
                      />
                      <div className="flex items-center justify-between text-[11px]">
                        <div className="inline-flex gap-1">
                          <button
                            type="button"
                            onClick={() => setNewViewType('table')}
                            className={`rounded-[6px] px-2 py-0.5 ${
                              newViewType === 'table'
                                ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                                : 'text-[var(--text-muted)]'
                            }`}
                          >
                            表格
                          </button>
                          <button
                            type="button"
                            onClick={() => setNewViewType('list')}
                            className={`rounded-[6px] px-2 py-0.5 ${
                              newViewType === 'list'
                                ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                                : 'text-[var(--text-muted)]'
                            }`}
                          >
                            列表
                          </button>
                        </div>
                        <button
                          type="button"
                          onClick={() => void handleCreateDbView()}
                          className="rounded-[6px] bg-[var(--accent)] px-2 py-0.5 font-medium text-white"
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

        {/* Bottom utility entries — exact same 30px quiet row geometry, ZERO sync indicator */}
        <div className="shrink-0 space-y-[1px] px-[14px] pb-3 pt-1">
          <button
            type="button"
            onClick={() => onNavigate({ kind: 'templates' })}
            data-testid="nav-templates"
            className={`flex h-[30px] w-full items-center justify-between rounded-[9px] px-2 text-[13px] transition-colors ${
              !activeNoteId && !activeWhiteboardId && navTarget.kind === 'templates'
                ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            }`}
          >
            <span className="flex items-center gap-2">
              <LayoutTemplate
                className="h-4 w-4 text-[var(--icon-primary)] opacity-65"
                strokeWidth={1.65}
              />
              <span>模板</span>
            </span>
            {workspace.counts.templates > 0 && (
              <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                {workspace.counts.templates}
              </span>
            )}
          </button>

          <button
            type="button"
            onClick={() => onNavigate({ kind: 'trash' })}
            data-testid="nav-trash"
            className={`flex h-[30px] w-full items-center justify-between rounded-[9px] px-2 text-[13px] transition-colors ${
              !activeNoteId && !activeWhiteboardId && navTarget.kind === 'trash'
                ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                : 'text-[var(--text-sidebar)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            }`}
          >
            <span className="flex items-center gap-2">
              <Trash2
                className="h-4 w-4 text-[var(--icon-primary)] opacity-65"
                strokeWidth={1.65}
              />
              <span>回收站</span>
            </span>
            {workspace.counts.trash > 0 && (
              <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                {workspace.counts.trash}
              </span>
            )}
          </button>

          <div className="flex items-center gap-0.5">
            <button
              type="button"
              onClick={() => onOpenSettings('appearance')}
              data-testid="nav-settings"
              className="flex h-[30px] flex-1 items-center gap-2 rounded-[9px] px-2 text-[13px] text-[var(--text-sidebar)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Settings
                className="h-4 w-4 text-[var(--icon-primary)] opacity-65"
                strokeWidth={1.65}
              />
              <span>设置</span>
            </button>
            {onOpenShortcuts && (
              <button
                type="button"
                onClick={onOpenShortcuts}
                title="快捷键速查 (⌘/)"
                aria-label="快捷键速查"
                data-testid="nav-shortcuts"
                className="flex h-[30px] w-[30px] shrink-0 items-center justify-center rounded-[9px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                <Keyboard className="h-4 w-4 opacity-70" strokeWidth={1.65} />
              </button>
            )}
          </div>
        </div>

        {/* Invisible right-edge resize handle (220px–420px) */}
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label="调节侧栏宽度"
          onMouseDown={startResize}
          className="absolute inset-y-0 right-0 w-1.5 cursor-col-resize bg-transparent transition-colors hover:bg-black/[0.06] dark:hover:bg-white/[0.08]"
        />
      </aside>

      {/* Right-click Quiet Folder Context Menu (viewport-clamped) */}
      {folderContextMenu && (
        <div
          role="menu"
          aria-label={`${folderContextMenu.folder.name} 快捷操作`}
          data-sidebar-menu
          data-testid="sidebar-folder-context-menu"
          style={{ left: `${folderContextMenu.x}px`, top: `${folderContextMenu.y}px` }}
          className="mote-popover fixed z-50 w-48 rounded-[10px] p-1 text-xs"
        >
          <button
            type="button"
            role="menuitem"
            data-testid="folder-ctx-new-note"
            onClick={() => {
              const fid = folderContextMenu.folder.id;
              setFolderContextMenu(null);
              setExpandedFolders((prev) => new Set(prev).add(fid));
              onCreateBlankNote({ folderId: fid });
            }}
            className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
          >
            <FileText className="h-3.5 w-3.5 opacity-65" />
            在此目录新建笔记
          </button>
          <button
            type="button"
            role="menuitem"
            data-testid="folder-ctx-new-subfolder"
            onClick={() => {
              const fid = folderContextMenu.folder.id;
              setFolderContextMenu(null);
              startCreateFolder(fid);
            }}
            className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
          >
            <FolderPlus className="h-3.5 w-3.5 opacity-65" />
            新建子目录
          </button>
          <button
            type="button"
            role="menuitem"
            data-testid="folder-ctx-rename"
            onClick={() => startRenameFolder(folderContextMenu.folder)}
            className="flex w-full items-center justify-between gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
          >
            <span className="flex items-center gap-2">
              <Pencil className="h-3.5 w-3.5 opacity-65" />
              重命名
            </span>
            <span className="font-mono text-[10px] text-[var(--text-muted)]">F2</span>
          </button>
          {workspace.folderTree.effectiveParentMap.get(folderContextMenu.folder.id) !== null && (
            <button
              type="button"
              role="menuitem"
              onClick={async () => {
                const fid = folderContextMenu.folder.id;
                setFolderContextMenu(null);
                await api.patchFolder(fid, { parent_id: null, set_parent: true });
                await refreshWorkspace();
              }}
              className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <Folder className="h-3.5 w-3.5 opacity-65" />
              移至顶层
            </button>
          )}
          <div className="my-1 border-t border-[var(--border-faint)]" />
          <button
            type="button"
            role="menuitem"
            data-testid="folder-ctx-delete"
            onClick={() => {
              const target = folderContextMenu.folder;
              setFolderContextMenu(null);
              setDeletingFolder(target);
            }}
            className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--danger)] hover:bg-[var(--danger-soft)]"
          >
            <Trash2 className="h-3.5 w-3.5" />
            删除目录
          </button>
        </div>
      )}

      {/* Safe Folder Delete Confirmation Modal */}
      {deletingFolder && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[1px]"
          onClick={() => setDeletingFolder(null)}
        >
          <div
            role="dialog"
            aria-label="确认删除目录"
            className="mote-popover w-full max-w-sm rounded-[16px] p-5"
            onClick={(e) => e.stopPropagation()}
          >
            <h3 className="text-sm font-semibold text-[var(--text-primary)]">
              删除目录「{deletingFolder.name}」？
            </h3>
            <p className="mt-2 text-xs leading-relaxed text-[var(--text-secondary)]">
              此操作<strong>仅删除目录本身</strong>，不会删除其中的任何文档或子目录。原目录内的文档与子目录将安全回退到上级目录或我的文档根目录，且可在回收站随时还原该目录。
            </p>
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setDeletingFolder(null)}
                className="rounded-[10px] px-3 py-1.5 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
              >
                取消
              </button>
              <button
                type="button"
                data-testid="confirm-delete-folder-btn"
                onClick={() => void handleConfirmDeleteFolder()}
                className="rounded-[10px] bg-[var(--danger)] px-3 py-1.5 text-xs font-medium text-white hover:opacity-90"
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

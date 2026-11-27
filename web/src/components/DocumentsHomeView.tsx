import {
  ChevronDown,
  ChevronRight,
  FileText,
  Folder,
  FolderInput,
  FolderPlus,
  Hash,
  LayoutGrid,
  LayoutTemplate,
  List,
  PanelLeftOpen,
  Pin,
  Plus,
  Trash2,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type DragEvent } from 'react';
import {
  SYS_PROP_TAGS_ID,
  filterAndSortNotes,
  orderAtEnd,
  type FilterCondition,
  type FolderRecord,
  type NoteSummary,
  type ViewScope,
  type ViewSort,
} from '../core';
import { useMote } from '../hooks/moteContext';
import type { HomeViewMode } from '../hooks/usePreferences';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import {
  ActiveFilterBar,
  FilterToggleButton,
  SortControl,
  buildFilterFieldOptions,
} from './FilterSortBar';
import { PlacementPicker } from './PlacementPicker';
import { DRAG_MIME_NOTE, type InstantiateTemplateOptions, type NavTarget } from './types';
import { NavHistoryButtons, type NavHistoryButtonsProps } from './ui/NavHistoryButtons';
import { formatRelativeTime, getNoteDisplayTitle, getOptionBadgeClass } from './ui/utils';

interface DocumentsHomeViewProps {
  navTarget: Extract<NavTarget, { kind: 'home' | 'pinned' | 'folder' | 'tag' }>;
  workspace: WorkspaceData;
  viewMode: HomeViewMode;
  onChangeViewMode: (mode: HomeViewMode) => void;
  sidebarCollapsed: boolean;
  historyControls?: NavHistoryButtonsProps;
  onExpandSidebar: () => void;
  onNavigate: (target: NavTarget) => void;
  onOpenNote: (noteId: string) => void;
  onCreateBlankNote: (opts?: {
    folderId?: string | null;
    pinned?: boolean;
    tagLabel?: string;
  }) => void;
  onInstantiateTemplate: (templateId: string, opts: InstantiateTemplateOptions) => void;
}

/**
 * Quiet.md "一叠纸" Folder Stack Card:
 * Classic top folder tab ear + translucent frosted glass front pocket
 * revealing 3 slightly tilted miniature white paper sheets that fan open on hover/drop.
 */
function FolderStackCard({
  folder,
  previewNotes,
  noteCount,
  onOpen,
  onDropNote,
}: {
  folder: FolderRecord;
  previewNotes: NoteSummary[];
  noteCount: number;
  onOpen: () => void;
  onDropNote: (noteId: string) => void;
}) {
  const [dragOver, setDragOver] = useState(false);

  const sheets = [
    previewNotes[0] ?? null,
    previewNotes[1] ?? null,
    previewNotes[2] ?? null,
  ];

  return (
    <div
      role="button"
      tabIndex={0}
      data-testid={`folder-stack-card-${folder.id}`}
      onClick={onOpen}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onOpen();
        }
      }}
      onDragOver={(e: DragEvent) => {
        if (e.dataTransfer.types.includes(DRAG_MIME_NOTE)) {
          e.preventDefault();
          setDragOver(true);
        }
      }}
      onDragLeave={() => setDragOver(false)}
      onDrop={(e: DragEvent) => {
        e.preventDefault();
        setDragOver(false);
        const noteId = e.dataTransfer.getData(DRAG_MIME_NOTE);
        if (noteId) onDropNote(noteId);
      }}
      className={`mote-folder-stack group flex cursor-pointer flex-col outline-none ${
        dragOver ? 'is-drop-target' : ''
      }`}
    >
      {/* Stack visual — aligned to 5:6 paper ratio with +6% top tab ear */}
      <div className="relative aspect-[5/6] w-full pt-[6%]">
        {/* Back folder shell with top-left classic folder ear */}
        <div
          className={`relative h-full w-full rounded-[14px] rounded-tl-none transition-all duration-200 ${
            dragOver
              ? 'bg-[var(--accent-soft)] ring-2 ring-[var(--accent)]'
              : 'bg-[#e3e5e8] dark:bg-[#2a2a2e]'
          }`}
          style={{
            boxShadow: '0 0 0 0.5px rgba(0,0,0,0.09), 0 6px 18px -4px rgba(0,0,0,0.04)',
          }}
        >
          {/* Classic folder tab ear */}
          <div
            className={`absolute -top-[12px] left-0 h-[13px] w-[42%] rounded-t-[8px] ${
              dragOver ? 'bg-[var(--accent-soft)]' : 'bg-[#e3e5e8] dark:bg-[#2a2a2e]'
            }`}
            style={{
              boxShadow: '0 -0.5px 0 0 rgba(0,0,0,0.08), -0.5px 0 0 0 rgba(0,0,0,0.08), 0.5px 0 0 0 rgba(0,0,0,0.08)',
            }}
          />

          {/* 3 tilted miniature white document sheets peeking above frosted pocket */}
          <div className="pointer-events-none absolute inset-x-1.5 bottom-[14%] top-[7%] overflow-visible">
            {/* Sheet 1 (left fan tilt — visibly peeking at rest) */}
            <div
              className="mote-folder-sheet mote-folder-sheet-1 absolute left-1/2 top-[10%] h-[76%] w-[64%] rounded-[8px] bg-[#fafafa] p-2 dark:bg-[#252528]"
              style={{ boxShadow: '0 0 0 0.5px rgba(0,0,0,0.12), 0 2px 6px rgba(0,0,0,0.06)' }}
            >
              <div className="truncate text-[7px] font-medium text-[var(--text-primary)]/75">
                {sheets[0] ? getNoteDisplayTitle(sheets[0]) : ''}
              </div>
              <div className="mt-1 space-y-1">
                <div className="h-[2.5px] w-4/5 rounded-full bg-black/[0.08] dark:bg-white/[0.12]" />
                <div className="h-[2.5px] w-3/5 rounded-full bg-black/[0.06] dark:bg-white/[0.09]" />
              </div>
            </div>

            {/* Sheet 3 (right fan tilt — visibly peeking at rest) */}
            <div
              className="mote-folder-sheet mote-folder-sheet-3 absolute left-1/2 top-[11%] h-[76%] w-[64%] rounded-[8px] bg-[#fafafa] p-2 dark:bg-[#252528]"
              style={{ boxShadow: '0 0 0 0.5px rgba(0,0,0,0.12), 0 2px 6px rgba(0,0,0,0.06)' }}
            >
              <div className="truncate text-[7px] font-medium text-[var(--text-primary)]/75">
                {sheets[2] ? getNoteDisplayTitle(sheets[2]) : ''}
              </div>
              <div className="mt-1 space-y-1">
                <div className="h-[2.5px] w-3/4 rounded-full bg-black/[0.08] dark:bg-white/[0.12]" />
                <div className="h-[2.5px] w-1/2 rounded-full bg-black/[0.06] dark:bg-white/[0.09]" />
              </div>
            </div>

            {/* Sheet 2 (center hero sheet) */}
            <div
              className="mote-folder-sheet mote-folder-sheet-2 absolute left-1/2 top-[5%] h-[80%] w-[68%] rounded-[9px] bg-[var(--bg-paper)] p-2.5"
              style={{ boxShadow: '0 0 0 0.5px rgba(0,0,0,0.12), 0 4px 10px -2px rgba(0,0,0,0.08)' }}
            >
              {sheets[1] || sheets[0] ? (
                <>
                  <div className="line-clamp-2 text-[8px] font-medium leading-[1.35] text-[var(--text-primary)]/85">
                    {getNoteDisplayTitle((sheets[1] ?? sheets[0])!)}
                  </div>
                  <div className="mt-1 line-clamp-3 text-[6.5px] leading-[1.45] text-[var(--text-secondary)]/75">
                    {(sheets[1] ?? sheets[0])!.excerpt || '空白文档'}
                  </div>
                </>
              ) : (
                <div className="space-y-1.5 pt-1">
                  <div className="h-[3px] w-2/3 rounded-full bg-black/[0.07] dark:bg-white/[0.10]" />
                  <div className="h-[2.5px] w-full rounded-full bg-black/[0.05] dark:bg-white/[0.07]" />
                  <div className="h-[2.5px] w-4/5 rounded-full bg-black/[0.05] dark:bg-white/[0.07]" />
                </div>
              )}
            </div>
          </div>

          {/* Translucent frosted glass front pocket */}
          <div className="mote-folder-front absolute inset-x-0 bottom-0 flex h-[56%] flex-col justify-end rounded-[14px] p-3.5">
            <div className="flex items-center justify-between gap-1.5">
              <span className="truncate text-[13px] font-medium text-[var(--text-primary)]">
                {folder.name}
              </span>
              <span className="shrink-0 text-[11px] tabular-nums text-[var(--text-secondary)]">
                {noteCount}
              </span>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

/**
 * Quiet.md 5:6 Miniature White Paper Document Card
 */
function NotePaperCard({
  note,
  tags,
  coverUrl,
  onOpen,
  onTogglePin,
  onMove,
  onDelete,
}: {
  note: NoteSummary;
  tags: Array<{ id: string; label: string; color?: string }>;
  coverUrl: string | null;
  onOpen: () => void;
  onTogglePin: () => void;
  onMove: () => void;
  onDelete: () => void;
}) {
  const title = getNoteDisplayTitle(note);
  const bodyPreview = note.title.trim() ? note.excerpt : note.excerpt.replace(/^[^\n]*\n?/, '');

  return (
    <div
      role="button"
      tabIndex={0}
      draggable
      data-testid={`note-paper-card-${note.id}`}
      onDragStart={(e) => {
        e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
        e.dataTransfer.effectAllowed = 'copyMove';
      }}
      onClick={onOpen}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onOpen();
        }
      }}
      className="group flex cursor-pointer flex-col outline-none"
    >
      {/* Strict 5:6 white paper sheet */}
      <div className="mote-paper-card relative flex aspect-[5/6] w-full flex-col overflow-hidden rounded-[14px] p-3.5">
        {/* Subtle hover quick actions */}
        <div
          className="absolute right-2 top-2 z-10 flex items-center gap-0.5 rounded-[8px] bg-[var(--bg-paper)]/90 p-0.5 opacity-0 backdrop-blur-sm transition-opacity group-hover:opacity-100"
          style={{ boxShadow: 'var(--shadow-frame)' }}
          onClick={(e) => e.stopPropagation()}
        >
          <button
            type="button"
            onClick={onTogglePin}
            title={note.pinned ? '取消置顶' : '置顶'}
            aria-label={note.pinned ? '取消置顶' : '置顶'}
            className={`rounded-[6px] p-1 hover:bg-[var(--bg-hover)] ${
              note.pinned ? 'text-[var(--accent)]' : 'text-[var(--text-secondary)]'
            }`}
          >
            <Pin className="h-3 w-3" />
          </button>
          <button
            type="button"
            onClick={onMove}
            title="移动位置"
            aria-label="移动位置"
            data-testid={`move-note-btn-${note.id}`}
            className="rounded-[6px] p-1 text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <FolderInput className="h-3 w-3" />
          </button>
          <button
            type="button"
            onClick={onDelete}
            title="移至回收站"
            aria-label="移至回收站"
            className="rounded-[6px] p-1 text-[var(--text-secondary)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
          >
            <Trash2 className="h-3 w-3" />
          </button>
        </div>

        {/* Cover thumbnail if note contains an image */}
        {coverUrl && (
          <div className="mb-2.5 h-[40%] w-full shrink-0 overflow-hidden rounded-[8px] bg-[var(--bg-subtle)]">
            <img
              src={coverUrl}
              alt=""
              loading="lazy"
              className="h-full w-full object-cover"
            />
          </div>
        )}

        {/* Miniature document sheet typography preview */}
        <div className="min-h-0 flex-1 overflow-hidden">
          <div className="line-clamp-2 text-[12.5px] font-medium leading-[1.4] text-[var(--text-primary)]">
            {title}
          </div>
          {bodyPreview.trim() ? (
            <p className="mt-1.5 line-clamp-6 whitespace-pre-wrap text-[10.5px] leading-[1.6] text-[var(--text-secondary)]/85">
              {bodyPreview}
            </p>
          ) : !note.title.trim() && !note.excerpt.trim() ? (
            <p className="mt-2 text-[10.5px] text-[var(--text-muted)]/60">空白纸页</p>
          ) : null}
        </div>

        {/* Miniature paper footer */}
        <div className="mt-2 flex items-center justify-between gap-1 pt-1.5 text-[10px] text-[var(--text-muted)]">
          <div className="flex min-w-0 items-center gap-1 overflow-hidden">
            {note.pinned && <Pin className="h-2.5 w-2.5 shrink-0 text-[var(--accent)]" />}
            {tags.slice(0, 2).map((t) => (
              <span
                key={t.id}
                className="truncate rounded-full bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[9.5px] text-[var(--text-secondary)]"
              >
                #{t.label}
              </span>
            ))}
          </div>
          <span className="shrink-0 tabular-nums">{formatRelativeTime(note.updated_at)}</span>
        </div>
      </div>
    </div>
  );
}

export function DocumentsHomeView({
  navTarget,
  workspace,
  viewMode,
  onChangeViewMode,
  sidebarCollapsed,
  historyControls,
  onExpandSidebar,
  onNavigate,
  onOpenNote,
  onCreateBlankNote,
  onInstantiateTemplate,
}: DocumentsHomeViewProps) {
  const { api, isDesktop, refreshWorkspace, pushToast } = useMote();

  const [includeSubfolders, setIncludeSubfolders] = useState(false);
  const [filterOpen, setFilterOpen] = useState(false);
  const [conditions, setConditions] = useState<FilterCondition[]>([]);
  const [sorts, setSorts] = useState<ViewSort[]>([{ field: 'updated_at', direction: 'desc' }]);
  const [movingNote, setMovingNote] = useState<NoteSummary | null>(null);
  const [templateMenuOpen, setTemplateMenuOpen] = useState(false);
  const templateMenuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!templateMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (templateMenuRef.current && !templateMenuRef.current.contains(e.target as Node)) {
        setTemplateMenuOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setTemplateMenuOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [templateMenuOpen]);

  // Quick inline folder creation from Home/Folder header
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');

  const currentFolder =
    navTarget.kind === 'folder' ? workspace.folderById.get(navTarget.folderId) : undefined;

  const folderAncestors = useMemo(() => {
    if (navTarget.kind !== 'folder') return [];
    return workspace.folderTree
      .ancestorIds(navTarget.folderId)
      .map((id) => workspace.folderById.get(id))
      .filter((f): f is FolderRecord => Boolean(f));
  }, [navTarget, workspace.folderTree, workspace.folderById]);

  const currentTag =
    navTarget.kind === 'tag' ? workspace.tagOptionById.get(navTarget.tagOptionId) : undefined;

  const childFolders = useMemo<FolderRecord[]>(() => {
    if (conditions.length > 0) return [];
    if (navTarget.kind === 'home') {
      return (workspace.folderTree.childrenMap.get(null) ?? [])
        .map((id) => workspace.folderById.get(id))
        .filter((f): f is FolderRecord => Boolean(f && f.deleted_at === null));
    }
    if (navTarget.kind === 'folder') {
      return (workspace.folderTree.childrenMap.get(navTarget.folderId) ?? [])
        .map((id) => workspace.folderById.get(id))
        .filter((f): f is FolderRecord => Boolean(f && f.deleted_at === null));
    }
    return [];
  }, [navTarget, conditions.length, workspace.folderTree, workspace.folderById]);

  const filterFields = useMemo(
    () => buildFilterFieldOptions(workspace.tagsDef, workspace.globalPropertyDefs),
    [workspace.tagsDef, workspace.globalPropertyDefs],
  );

  const notes = useMemo(() => {
    let scope: ViewScope;
    const baseConditions: FilterCondition[] = [];

    if (navTarget.kind === 'folder') {
      scope = {
        kind: 'folder',
        id: navTarget.folderId,
        include_subfolders: includeSubfolders,
      };
    } else if (navTarget.kind === 'pinned') {
      scope = { kind: 'pinned' };
    } else if (navTarget.kind === 'tag') {
      scope = { kind: 'all' };
      baseConditions.push({
        field: SYS_PROP_TAGS_ID,
        op: 'has_any',
        value: [navTarget.tagOptionId],
      });
    } else {
      // On Home: show root notes alongside folder stacks when unfiltered; search across all notes when filtering
      scope = conditions.length > 0 ? { kind: 'all' } : { kind: 'root' };
    }

    return filterAndSortNotes(
      {
        notes: workspace.notes,
        propertyDefinitions: workspace.propertyDefinitions,
        propertyValues: workspace.propertyValues,
        folderTree: workspace.folderTree,
      },
      { scope, conditions: [...baseConditions, ...conditions] },
      sorts,
    );
  }, [
    navTarget,
    includeSubfolders,
    conditions,
    sorts,
    workspace.notes,
    workspace.propertyDefinitions,
    workspace.propertyValues,
    workspace.folderTree,
  ]);

  const getFolderPreviewNotes = (folderId: string): NoteSummary[] => {
    const subtree = workspace.folderTree.subtreeIds(folderId);
    return workspace.liveNotes
      .filter((n) => {
        if (n.database_id !== null) return false;
        const eff = workspace.folderTree.resolveNoteFolder(n);
        return eff !== null && subtree.has(eff);
      })
      .slice(0, 3);
  };

  const handleCreateNoteHere = () => {
    if (navTarget.kind === 'folder') {
      onCreateBlankNote({ folderId: navTarget.folderId });
    } else if (navTarget.kind === 'pinned') {
      onCreateBlankNote({ pinned: true });
    } else if (navTarget.kind === 'tag' && currentTag) {
      onCreateBlankNote({ tagLabel: currentTag.label });
    } else {
      onCreateBlankNote({ folderId: null });
    }
  };

  const handleCreateFromTemplateHere = (templateId: string) => {
    onInstantiateTemplate(templateId, {
      target: 'note',
      folderId: navTarget.kind === 'folder' ? navTarget.folderId : null,
      extraTags: navTarget.kind === 'tag' && currentTag ? [currentTag.label] : undefined,
    });
  };

  const handleCreateFolderHere = async () => {
    const trimmed = newFolderName.trim();
    setCreatingFolder(false);
    setNewFolderName('');
    if (!trimmed) return;
    const parentId = navTarget.kind === 'folder' ? navTarget.folderId : null;
    const siblingIds = workspace.folderTree.childrenMap.get(parentId) ?? [];
    const siblingOrders = siblingIds
      .map((id) => workspace.folderById.get(id)?.sort_order)
      .filter((s): s is string => Boolean(s));
    await api.createFolder({
      name: trimmed,
      parent_id: parentId,
      sort_order: orderAtEnd(siblingOrders),
    });
    await refreshWorkspace();
  };

  const handleMoveNoteToFolder = async (noteId: string, folder: FolderRecord) => {
    await api.patchNote(noteId, {
      folder_id: folder.id,
      database_id: null,
      set_placement: true,
    });
    await refreshWorkspace();
    pushToast({ tone: 'info', title: `已移入「${folder.name}」` });
  };

  const hasSubfolders =
    navTarget.kind === 'folder' &&
    (workspace.folderTree.childrenMap.get(navTarget.folderId)?.length ?? 0) > 0;

  const isEmpty = childFolders.length === 0 && notes.length === 0;

  return (
    <div className="flex h-full flex-col" data-testid="documents-home-view">
      {/* Frameless quiet header — ZERO full-width border-b */}
      <header
        className={`flex shrink-0 items-center justify-between gap-3 px-6 ${
          isDesktop ? 'mote-drag-region h-14 pt-2' : 'h-14'
        }`}
      >
        <div className="mote-no-drag flex min-w-0 items-center gap-2">
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              title="展开侧栏 (⌘\)"
              aria-label="展开侧栏"
              className="flex h-8 w-8 items-center justify-center rounded-[10px] text-[var(--icon-primary)] opacity-70 hover:bg-[var(--bg-hover)] hover:opacity-100"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          {historyControls && <NavHistoryButtons {...historyControls} />}

          {navTarget.kind === 'folder' ? (
            <div className="flex min-w-0 items-center gap-1 text-[15px]">
              <button
                type="button"
                onClick={() => onNavigate({ kind: 'home' })}
                className="text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)]"
              >
                我的文档
              </button>
              <ChevronRight className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
              {folderAncestors.map((anc) => (
                <span key={anc.id} className="inline-flex items-center gap-1">
                  <button
                    type="button"
                    onClick={() => onNavigate({ kind: 'folder', folderId: anc.id })}
                    className="max-w-[110px] truncate text-[var(--text-muted)] hover:text-[var(--text-primary)]"
                  >
                    {anc.name}
                  </button>
                  <ChevronRight className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)]" />
                </span>
              ))}
              <h1 className="truncate font-medium text-[var(--text-primary)]">
                {currentFolder?.name ?? '目录'}
              </h1>
            </div>
          ) : navTarget.kind === 'pinned' ? (
            <h1 className="text-[15px] font-medium text-[var(--text-primary)]">置顶文档</h1>
          ) : navTarget.kind === 'tag' ? (
            <div className="flex items-center gap-1.5">
              <Hash className="h-4 w-4 text-[var(--text-muted)]" />
              <h1 className="text-[15px] font-medium text-[var(--text-primary)]">
                {currentTag?.label ?? '标签'}
              </h1>
            </div>
          ) : (
            <h1 className="text-[15px] font-medium text-[var(--text-primary)]">我的文档</h1>
          )}

          {navTarget.kind === 'folder' && hasSubfolders && (
            <div
              className="ml-2 inline-flex rounded-[12px] bg-[var(--bg-subtle)] p-0.5 text-[11px]"
              role="group"
              aria-label="目录范围切换"
            >
              <button
                type="button"
                onClick={() => setIncludeSubfolders(false)}
                className={`rounded-[10px] px-2.5 py-0.5 transition-colors ${
                  !includeSubfolders
                    ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                    : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                }`}
              >
                仅当前层
              </button>
              <button
                type="button"
                onClick={() => setIncludeSubfolders(true)}
                className={`rounded-[10px] px-2.5 py-0.5 transition-colors ${
                  includeSubfolders
                    ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                    : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                }`}
              >
                含子目录
              </button>
            </div>
          )}
        </div>

        {/* Right controls: [⊞ 卡片 | ≡ 列表], stealth [筛选], Sort, + 目录, + 新建 */}
        <div className="mote-no-drag flex shrink-0 items-center gap-1.5">
          <div
            className="inline-flex rounded-[12px] bg-[var(--bg-subtle)] p-0.5 text-xs"
            role="group"
            aria-label="视图模式"
          >
            <button
              type="button"
              data-testid="view-mode-card"
              onClick={() => onChangeViewMode('card')}
              className={`inline-flex items-center gap-1 rounded-[10px] px-2.5 py-1 transition-colors ${
                viewMode === 'card'
                  ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                  : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
              }`}
            >
              <LayoutGrid className="h-3.5 w-3.5" />
              <span>卡片</span>
            </button>
            <button
              type="button"
              data-testid="view-mode-list"
              onClick={() => onChangeViewMode('list')}
              className={`inline-flex items-center gap-1 rounded-[10px] px-2.5 py-1 transition-colors ${
                viewMode === 'list'
                  ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                  : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
              }`}
            >
              <List className="h-3.5 w-3.5" />
              <span>列表</span>
            </button>
          </div>

          <FilterToggleButton
            activeCount={conditions.length}
            open={filterOpen}
            onToggle={() => setFilterOpen((v) => !v)}
          />

          <SortControl
            sorts={sorts}
            onChange={setSorts}
            extraProps={workspace.globalPropertyDefs}
          />

          {(navTarget.kind === 'home' || navTarget.kind === 'folder') && (
            <button
              type="button"
              onClick={() => {
                setCreatingFolder(true);
                setNewFolderName('');
              }}
              title="新建文件夹"
              aria-label="新建文件夹"
              className="inline-flex h-8 w-8 items-center justify-center rounded-[10px] text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <FolderPlus className="h-4 w-4" />
            </button>
          )}

          <div ref={templateMenuRef} className="relative inline-flex items-center">
            <button
              type="button"
              onClick={handleCreateNoteHere}
              data-testid="new-note-btn"
              className="inline-flex h-8 items-center gap-1 rounded-l-[10px] bg-[var(--text-primary)] pl-3 pr-2.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88"
            >
              <Plus className="h-3.5 w-3.5" />
              <span>写新文档</span>
            </button>
            <button
              type="button"
              onClick={() => setTemplateMenuOpen((v) => !v)}
              title="从模板新建文档"
              aria-label="从模板新建文档"
              aria-haspopup="menu"
              aria-expanded={templateMenuOpen}
              data-testid="new-note-template-menu-btn"
              className="inline-flex h-8 w-6 items-center justify-center rounded-r-[10px] border-l border-[var(--bg-paper)]/20 bg-[var(--text-primary)] text-[var(--bg-paper)] transition-opacity hover:opacity-88"
            >
              <ChevronDown className="h-3.5 w-3.5 opacity-85" />
            </button>

            {templateMenuOpen && (
              <div
                role="menu"
                data-testid="home-template-dropdown"
                className="mote-popover absolute right-0 top-full z-50 mt-1.5 w-56 rounded-[12px] p-1 text-xs"
              >
                <button
                  type="button"
                  role="menuitem"
                  data-testid="home-menu-blank-note"
                  onClick={() => {
                    setTemplateMenuOpen(false);
                    handleCreateNoteHere();
                  }}
                  className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-left text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  <FileText className="h-3.5 w-3.5 shrink-0 opacity-65" />
                  <span className="truncate font-medium">空白文档</span>
                </button>

                <div className="my-1 border-t border-[var(--border-faint)]" />

                {workspace.noteTemplates.length > 0 ? (
                  <div className="max-h-60 space-y-0.5 overflow-y-auto mote-scroll">
                    <div className="px-2.5 py-1 text-[10px] font-medium tracking-wide text-[var(--text-muted)]">
                      从模板新建
                    </div>
                    {workspace.noteTemplates.map((tpl) => (
                      <button
                        key={tpl.id}
                        type="button"
                        role="menuitem"
                        data-testid={`home-template-item-${tpl.id}`}
                        onClick={() => {
                          setTemplateMenuOpen(false);
                          handleCreateFromTemplateHere(tpl.id);
                        }}
                        className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-left text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                      >
                        <span className="flex h-4 w-4 shrink-0 items-center justify-center text-sm leading-none">
                          {tpl.icon || <LayoutTemplate className="h-3.5 w-3.5 opacity-60" />}
                        </span>
                        <span className="min-w-0 flex-1">
                          <span className="block truncate font-medium">{tpl.name}</span>
                          {tpl.description && (
                            <span className="block truncate text-[10px] text-[var(--text-muted)]">
                              {tpl.description}
                            </span>
                          )}
                        </span>
                      </button>
                    ))}
                  </div>
                ) : (
                  <div className="px-2.5 py-2 text-[11px] text-[var(--text-muted)]">暂无可用模板</div>
                )}

                <div className="my-1 border-t border-[var(--border-faint)]" />

                <button
                  type="button"
                  role="menuitem"
                  data-testid="home-manage-templates-btn"
                  onClick={() => {
                    setTemplateMenuOpen(false);
                    onNavigate({ kind: 'templates' });
                  }}
                  className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-left text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  <LayoutTemplate className="h-3.5 w-3.5 shrink-0 opacity-65" />
                  <span>管理模板…</span>
                </button>
              </div>
            )}
          </div>
        </div>
      </header>

      {/* Inline quick folder input bar */}
      {creatingFolder && (
        <div className="flex items-center gap-2 px-6 pb-2">
          <div className="inline-flex items-center gap-2 rounded-[10px] bg-[var(--bg-subtle)] px-3 py-1.5">
            <Folder className="h-4 w-4 text-[var(--text-secondary)]" />
            <input
              autoFocus
              type="text"
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              onBlur={() => void handleCreateFolderHere()}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void handleCreateFolderHere();
                } else if (e.key === 'Escape') {
                  setCreatingFolder(false);
                }
              }}
              placeholder="输入文件夹名称回车…"
              className="w-48 bg-transparent text-xs text-[var(--text-primary)] outline-none placeholder:text-[var(--text-muted)]"
            />
          </div>
        </div>
      )}

      {/* Stealth Filter Bar — completely hidden when 0 conditions and closed */}
      <ActiveFilterBar
        open={filterOpen}
        conditions={conditions}
        fields={filterFields}
        onChange={setConditions}
        onCloseMobileSheet={() => setFilterOpen(false)}
      />

      {/* Main content area */}
      <div className="flex-1 overflow-y-auto px-6 pb-16 pt-4 mote-scroll">
        {isEmpty ? (
          <div className="flex h-[56vh] flex-col items-center justify-center text-center">
            <p className="text-sm text-[var(--text-muted)]">
              {conditions.length > 0 ? '没有符合筛选条件的文档' : '一张安静的白纸，随时开始写'}
            </p>
            <button
              type="button"
              onClick={handleCreateNoteHere}
              className="mt-4 inline-flex items-center gap-1.5 rounded-[10px] bg-[var(--bg-subtle)] px-4 py-2 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--bg-hover)]"
            >
              <Plus className="h-3.5 w-3.5" />
              开始空白写作
            </button>
          </div>
        ) : viewMode === 'card' ? (
          /* Quiet.md Card Grid: "一叠纸" FolderStackCards + 5:6 NotePaperCards */
          <div
            data-testid="documents-card-grid"
            className={`mx-auto grid max-w-[1160px] grid-cols-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 ${
              childFolders.length > 0 ? 'gap-6' : 'gap-4'
            }`}
          >
            {childFolders.map((folder) => (
              <FolderStackCard
                key={folder.id}
                folder={folder}
                previewNotes={getFolderPreviewNotes(folder.id)}
                noteCount={workspace.counts.folderSubtree.get(folder.id) ?? 0}
                onOpen={() => onNavigate({ kind: 'folder', folderId: folder.id })}
                onDropNote={(noteId) => void handleMoveNoteToFolder(noteId, folder)}
              />
            ))}

            {notes.map((note) => {
              const tags = workspace.noteTagsMap.get(note.id) ?? [];
              const coverUrl = note.cover_blob_hash
                ? api.getBlobUrl(note.cover_blob_hash, { thumb: 'w400' })
                : null;

              return (
                <NotePaperCard
                  key={note.id}
                  note={note}
                  tags={tags}
                  coverUrl={coverUrl}
                  onOpen={() => onOpenNote(note.id)}
                  onTogglePin={() => {
                    void api.patchNote(note.id, { pinned: !note.pinned }).then(() => refreshWorkspace());
                  }}
                  onMove={() => setMovingNote(note)}
                  onDelete={() => {
                    void api.deleteNote(note.id).then(async () => {
                      await refreshWorkspace();
                      pushToast({
                        tone: 'info',
                        title: '已移至回收站',
                        actionLabel: '撤销',
                        onAction: () => void api.restoreNote(note.id).then(() => refreshWorkspace()),
                      });
                    });
                  }}
                />
              );
            })}
          </div>
        ) : (
          /* Minimal Quiet List View */
          <div className="mx-auto w-full max-w-[820px]" data-testid="documents-list-view">
            {childFolders.length > 0 && (
              <ul className="mb-3 space-y-0.5">
                {childFolders.map((folder) => (
                  <li
                    key={folder.id}
                    onClick={() => onNavigate({ kind: 'folder', folderId: folder.id })}
                    className="flex cursor-pointer items-center justify-between rounded-[10px] px-3 py-2.5 transition-colors hover:bg-[var(--bg-hover)]"
                  >
                    <span className="flex items-center gap-2.5 text-sm font-medium text-[var(--text-primary)]">
                      <Folder
                        className="h-4 w-4 text-[var(--icon-primary)] opacity-70"
                        strokeWidth={1.7}
                      />
                      <span>{folder.name}</span>
                    </span>
                    <span className="text-xs tabular-nums text-[var(--text-muted)]">
                      {workspace.counts.folderSubtree.get(folder.id) ?? 0} 篇
                    </span>
                  </li>
                ))}
              </ul>
            )}

            <ul className="space-y-0.5" data-testid="note-list">
              {notes.map((note) => {
                const tags = workspace.noteTagsMap.get(note.id) ?? [];
                const displayTitle = getNoteDisplayTitle(note);
                const showSubtitle = Boolean(note.title.trim() && note.excerpt.trim());
                const effFolderId = workspace.folderTree.resolveNoteFolder(note);
                const effFolder = effFolderId ? workspace.folderById.get(effFolderId) : undefined;

                return (
                  <li
                    key={note.id}
                    draggable
                    onDragStart={(e) => {
                      e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
                      e.dataTransfer.effectAllowed = 'copyMove';
                    }}
                    onClick={() => onOpenNote(note.id)}
                    className="group flex cursor-pointer items-center justify-between gap-3 rounded-[10px] px-3 py-2.5 transition-colors hover:bg-[var(--bg-hover)]"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5">
                        {note.pinned && (
                          <Pin className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
                        )}
                        <span className="truncate text-sm font-medium text-[var(--text-primary)]">
                          {displayTitle}
                        </span>
                      </div>
                      {showSubtitle && (
                        <p className="mt-0.5 truncate text-xs text-[var(--text-secondary)]">
                          {note.excerpt}
                        </p>
                      )}
                    </div>

                    <div className="flex shrink-0 items-center gap-2">
                      {navTarget.kind === 'folder' &&
                        includeSubfolders &&
                        effFolder &&
                        effFolder.id !== navTarget.folderId && (
                          <span className="rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-secondary)]">
                            {effFolder.name}
                          </span>
                        )}

                      {tags.slice(0, 2).map((t) => (
                        <span
                          key={t.id}
                          className={`hidden rounded-full px-2 py-0.5 text-[11px] sm:inline-flex ${getOptionBadgeClass(t.color)}`}
                        >
                          #{t.label}
                        </span>
                      ))}

                      <span className="w-16 text-right text-[11px] tabular-nums text-[var(--text-muted)] group-hover:hidden">
                        {formatRelativeTime(note.updated_at)}
                      </span>

                      <div
                        className="hidden items-center gap-0.5 group-hover:flex"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <button
                          type="button"
                          onClick={() =>
                            void api
                              .patchNote(note.id, { pinned: !note.pinned })
                              .then(() => refreshWorkspace())
                          }
                          title={note.pinned ? '取消置顶' : '置顶'}
                          className={`rounded-[6px] p-1 hover:bg-[var(--bg-active)] ${
                            note.pinned ? 'text-[var(--accent)]' : 'text-[var(--text-secondary)]'
                          }`}
                        >
                          <Pin className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => setMovingNote(note)}
                          title="移动位置"
                          className="rounded-[6px] p-1 text-[var(--text-secondary)] hover:bg-[var(--bg-active)] hover:text-[var(--text-primary)]"
                        >
                          <FolderInput className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() =>
                            void api.deleteNote(note.id).then(async () => {
                              await refreshWorkspace();
                              pushToast({
                                tone: 'info',
                                title: '已移至回收站',
                                actionLabel: '撤销',
                                onAction: () =>
                                  void api.restoreNote(note.id).then(() => refreshWorkspace()),
                              });
                            })
                          }
                          title="移至回收站"
                          className="rounded-[6px] p-1 text-[var(--text-secondary)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                  </li>
                );
              })}
            </ul>
          </div>
        )}
      </div>

      {movingNote && (
        <PlacementPicker
          note={movingNote}
          workspace={workspace}
          onMove={async (target) => {
            await api.patchNote(movingNote.id, {
              folder_id: target.folder_id,
              database_id: target.database_id,
              set_placement: true,
            });
            await refreshWorkspace();
            pushToast({ tone: 'info', title: '已移动文档位置' });
          }}
          onCreateFolderAndMove={async (name) => {
            const folder = await api.createFolder({ name });
            await api.patchNote(movingNote.id, {
              folder_id: folder.id,
              database_id: null,
              set_placement: true,
            });
            await refreshWorkspace();
            pushToast({ tone: 'success', title: `已移入新目录「${folder.name}」` });
          }}
          onClose={() => setMovingNote(null)}
        />
      )}
    </div>
  );
}

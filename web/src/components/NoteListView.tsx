import {
  ChevronRight,
  Folder,
  FolderInput,
  Hash,
  List,
  Menu,
  PanelLeftOpen,
  Pin,
  Plus,
  Table2,
  Trash2,
} from 'lucide-react';
import { useMemo, useState } from 'react';
import { SYS_PROP_TAGS_ID } from '../core';
import {
  coercePropertyValue,
  filterAndSortNotes,
  parsePropertyConfig,
  type FilterCondition,
  type NoteRecord,
  type ViewScope,
  type ViewSort,
} from '../db';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import {
  ActiveFilterBar,
  FilterToggleButton,
  SortControl,
  buildFilterFieldOptions,
} from './FilterSortBar';
import { PlacementPicker } from './PlacementPicker';
import { DRAG_MIME_NOTE, type NavTarget } from './types';
import { extractHlcTimestamp, formatRelativeTime, getOptionBadgeClass } from './ui/utils';

interface NoteListViewProps {
  navTarget: Extract<NavTarget, { kind: 'all' | 'pinned' | 'folder' | 'tag' }>;
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  onExpandSidebar: () => void;
  onOpenMobileMenu: () => void;
  onNavigate: (target: NavTarget) => void;
  onOpenNote: (noteId: string) => void;
}

export function NoteListView({
  navTarget,
  workspace,
  sidebarCollapsed,
  onExpandSidebar,
  onOpenMobileMenu,
  onNavigate,
  onOpenNote,
}: NoteListViewProps) {
  const { services, pushToast } = useMote();
  const { repo } = services;

  const [includeSubfolders, setIncludeSubfolders] = useState(false);
  const [filterOpen, setFilterOpen] = useState(false);
  const [conditions, setConditions] = useState<FilterCondition[]>([]);
  const [sorts, setSorts] = useState<ViewSort[]>([{ field: 'updated_hlc', direction: 'desc' }]);
  const [movingNote, setMovingNote] = useState<NoteRecord | null>(null);

  const currentFolder =
    navTarget.kind === 'folder' ? workspace.folderById.get(navTarget.folderId) : undefined;
  const folderAncestors = useMemo(() => {
    if (navTarget.kind !== 'folder') return [];
    return workspace.folderTree
      .ancestorIds(navTarget.folderId)
      .map((id) => workspace.folderById.get(id))
      .filter((f): f is NonNullable<typeof f> => Boolean(f));
  }, [navTarget, workspace.folderTree, workspace.folderById]);

  const currentTag =
    navTarget.kind === 'tag' ? workspace.tagOptionById.get(navTarget.tagOptionId) : undefined;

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
      scope = { kind: 'all' };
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

  const handleCreateNote = async () => {
    if (navTarget.kind === 'folder') {
      const created = await repo.createNote({ folder_id: navTarget.folderId });
      onOpenNote(created.id);
      return;
    }
    if (navTarget.kind === 'pinned') {
      const created = await repo.createNote({ pinned: true });
      onOpenNote(created.id);
      return;
    }
    if (navTarget.kind === 'tag' && currentTag) {
      const created = await repo.createNote();
      await repo.setMultiSelectOption(created.id, SYS_PROP_TAGS_ID, currentTag.id, true);
      onOpenNote(created.id);
      return;
    }
    const created = await repo.createNote();
    onOpenNote(created.id);
  };

  const renderGlobalPropPills = (noteId: string) => {
    const valMap = workspace.notePropValuesMap.get(noteId);
    if (!valMap) return null;
    const pills: Array<{ id: string; text: string; colorClass?: string }> = [];

    for (const def of workspace.globalPropertyDefs) {
      const val = valMap.get(def.id);
      if (!val || val.deleted_at !== null) continue;
      const coerced = coercePropertyValue(val, def.type);
      if (coerced.value === null || coerced.value === '' || coerced.value === false) continue;
      if (Array.isArray(coerced.value) && coerced.value.length === 0) continue;

      const cfg = parsePropertyConfig(def.config_json);
      if (def.type === 'select' && typeof coerced.value === 'string') {
        const opt = cfg.options?.[coerced.value];
        pills.push({
          id: def.id,
          text: opt?.label ?? coerced.value,
          colorClass: getOptionBadgeClass(opt?.color),
        });
      } else if (def.type === 'number' && cfg.display === 'rating') {
        pills.push({ id: def.id, text: `${'★'.repeat(Number(coerced.value))}` });
      } else if (def.type === 'checkbox') {
        pills.push({ id: def.id, text: `✓ ${def.name}` });
      } else {
        pills.push({ id: def.id, text: `${def.name}: ${String(coerced.value)}` });
      }
      if (pills.length >= 2) break;
    }

    return pills.map((p) => (
      <span
        key={p.id}
        className={`hidden rounded-full px-2 py-0.5 text-[11px] sm:inline-flex ${
          p.colorClass ?? 'bg-[var(--bg-subtle)] text-[var(--text-secondary)]'
        }`}
      >
        {p.text}
      </span>
    ));
  };

  return (
    <div className="flex h-full flex-col">
      {/* Single-row 48px topbar */}
      <header className="flex h-12 shrink-0 items-center justify-between gap-2 border-b border-[var(--border-faint)] px-4 md:px-8">
        <div className="flex min-w-0 items-center gap-2">
          <button
            type="button"
            onClick={onOpenMobileMenu}
            aria-label="打开菜单"
            className="rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] md:hidden"
          >
            <Menu className="h-4 w-4" />
          </button>
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              title="展开侧栏 (⌘\)"
              aria-label="展开侧栏"
              className="hidden rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] md:inline-flex"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}

          {navTarget.kind === 'folder' ? (
            <div className="flex min-w-0 items-center gap-1 text-sm">
              {folderAncestors.map((anc) => (
                <span key={anc.id} className="hidden items-center gap-1 sm:inline-flex">
                  <button
                    type="button"
                    onClick={() => onNavigate({ kind: 'folder', folderId: anc.id })}
                    className="max-w-[100px] truncate text-[var(--text-muted)] hover:text-[var(--text-primary)]"
                  >
                    {anc.name}
                  </button>
                  <ChevronRight className="h-3.5 w-3.5 text-[var(--text-muted)]" />
                </span>
              ))}
              <Folder className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
              <h1 className="truncate font-semibold text-[var(--text-primary)]">
                {currentFolder?.name ?? '目录'}
              </h1>
            </div>
          ) : navTarget.kind === 'pinned' ? (
            <div className="flex items-center gap-2">
              <Pin className="h-4 w-4 text-amber-500" />
              <h1 className="text-sm font-semibold text-[var(--text-primary)]">置顶</h1>
            </div>
          ) : navTarget.kind === 'tag' ? (
            <div className="flex items-center gap-1.5">
              <Hash className="h-4 w-4 text-[var(--text-muted)]" />
              <h1 className="text-sm font-semibold text-[var(--text-primary)]">
                {currentTag?.label ?? '标签'}
              </h1>
            </div>
          ) : (
            <div className="flex items-center gap-2">
              <List className="h-4 w-4 text-[var(--text-muted)]" />
              <h1 className="text-sm font-semibold text-[var(--text-primary)]">全部笔记</h1>
            </div>
          )}

          {/* Folder scope switch: [仅当前层 | 含子目录] */}
          {navTarget.kind === 'folder' && (
            <div
              className="ml-2 inline-flex rounded-lg bg-[var(--bg-subtle)] p-0.5 text-[11px]"
              role="group"
              aria-label="目录范围切换"
            >
              <button
                type="button"
                onClick={() => setIncludeSubfolders(false)}
                className={`rounded-md px-2 py-0.5 transition-colors ${
                  !includeSubfolders
                    ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] shadow-2xs'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                }`}
              >
                仅当前层
              </button>
              <button
                type="button"
                onClick={() => setIncludeSubfolders(true)}
                className={`rounded-md px-2 py-0.5 transition-colors ${
                  includeSubfolders
                    ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] shadow-2xs'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                }`}
              >
                含子目录
              </button>
            </div>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1">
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
          <button
            type="button"
            onClick={() => void handleCreateNote()}
            data-testid="list-new-note-btn"
            className="ml-1 inline-flex h-8 items-center gap-1 rounded-lg bg-[var(--text-primary)] px-2.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            <span>新建</span>
          </button>
        </div>
      </header>

      <ActiveFilterBar
        open={filterOpen}
        conditions={conditions}
        fields={filterFields}
        onChange={setConditions}
        onCloseMobileSheet={() => setFilterOpen(false)}
      />

      {/* Quiet borderless List */}
      <div className="flex-1 overflow-y-auto px-4 pb-24 pt-2 mote-scroll md:px-8 md:pb-12">
        <div className="mx-auto w-full max-w-[820px]">
          {notes.length === 0 ? (
            <div className="py-16 text-center">
              <p className="text-sm text-[var(--text-muted)]">
                {conditions.length > 0 ? '没有符合筛选条件的笔记' : '这里还没有笔记'}
              </p>
              <button
                type="button"
                onClick={() => void handleCreateNote()}
                className="mt-3 inline-flex items-center gap-1.5 rounded-lg bg-[var(--bg-subtle)] px-3 py-1.5 text-xs font-medium text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
              >
                <Plus className="h-3.5 w-3.5" />
                新建一篇笔记
              </button>
            </div>
          ) : (
            <ul className="divide-y divide-[var(--border-faint)]" data-testid="note-list">
              {notes.map((note) => {
                const tags = workspace.noteTagsMap.get(note.id) ?? [];
                const effFolderId = workspace.folderTree.resolveNoteFolder(note);
                const effFolder = effFolderId ? workspace.folderById.get(effFolderId) : undefined;
                const updatedMs = extractHlcTimestamp(note.updated_hlc, note.created_at);
                const displayTitle = note.title.trim() || note.excerpt.trim().slice(0, 60) || '无标题笔记';
                const showSubtitle = Boolean(note.title.trim() && note.excerpt.trim());

                return (
                  <li
                    key={note.id}
                    draggable
                    onDragStart={(e) => {
                      e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
                      e.dataTransfer.effectAllowed = 'move';
                    }}
                    onClick={() => onOpenNote(note.id)}
                    className="group flex cursor-pointer items-center justify-between gap-3 rounded-lg px-2.5 py-3 transition-colors hover:bg-[var(--bg-sidebar)]/60"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5">
                        {note.pinned === 1 && (
                          <Pin className="h-3.5 w-3.5 shrink-0 text-amber-500" />
                        )}
                        <span className="truncate text-sm font-medium text-[var(--text-primary)]">
                          {displayTitle}
                        </span>
                      </div>
                      {showSubtitle && (
                        <p className="mt-0.5 truncate text-xs text-[var(--text-muted)]">
                          {note.excerpt}
                        </p>
                      )}
                    </div>

                    <div className="flex shrink-0 items-center gap-1.5">
                      {navTarget.kind !== 'folder' && effFolder && (
                        <span className="hidden items-center gap-1 rounded-md bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] md:inline-flex">
                          <Folder className="h-3 w-3" />
                          {effFolder.name}
                        </span>
                      )}
                      {navTarget.kind === 'folder' &&
                        includeSubfolders &&
                        effFolder &&
                        effFolder.id !== navTarget.folderId && (
                          <span className="hidden items-center gap-1 rounded-md bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] sm:inline-flex">
                            <Folder className="h-3 w-3" />
                            {effFolder.name}
                          </span>
                        )}
                      {note.database_id && workspace.defaultDatabase && (
                        <span className="hidden items-center gap-1 rounded-md bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] md:inline-flex">
                          <Table2 className="h-3 w-3" />
                          {workspace.defaultDatabase.name}
                        </span>
                      )}

                      {renderGlobalPropPills(note.id)}

                      {tags.slice(0, 2).map((t) => (
                        <span
                          key={t.id}
                          className={`hidden rounded-full px-2 py-0.5 text-[11px] font-medium sm:inline-flex ${getOptionBadgeClass(t.color)}`}
                        >
                          #{t.label}
                        </span>
                      ))}

                      <span className="w-14 text-right text-[11px] tabular-nums text-[var(--text-muted)] group-hover:hidden">
                        {formatRelativeTime(updatedMs)}
                      </span>

                      <div
                        className="hidden items-center gap-0.5 group-hover:flex"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <button
                          type="button"
                          onClick={() => void repo.toggleNotePinned(note.id)}
                          title={note.pinned === 1 ? '取消置顶' : '置顶'}
                          className={`rounded p-1 hover:bg-[var(--bg-hover)] ${
                            note.pinned === 1 ? 'text-amber-500' : 'text-[var(--text-muted)]'
                          }`}
                        >
                          <Pin className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => setMovingNote(note)}
                          title="移动位置"
                          className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                        >
                          <FolderInput className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={async () => {
                            await repo.softDeleteNote(note.id);
                            pushToast({
                              tone: 'info',
                              title: '已移至回收站',
                              actionLabel: '撤销',
                              onAction: () => void repo.restoreNote(note.id),
                            });
                          }}
                          title="移至回收站"
                          className="rounded p-1 text-[var(--text-muted)] hover:bg-rose-500/10 hover:text-rose-500"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </div>

      {movingNote && (
        <PlacementPicker
          note={movingNote}
          workspace={workspace}
          onMove={async (target) => {
            await repo.moveNotePlacement(movingNote.id, target);
            pushToast({ tone: 'info', title: '已移动笔记位置' });
          }}
          onCreateFolderAndMove={async (name) => {
            const folder = await repo.createFolder({ name });
            await repo.moveNotePlacement(movingNote.id, {
              folder_id: folder.id,
              database_id: null,
            });
            pushToast({ tone: 'success', title: `已移入新目录「${folder.name}」` });
          }}
          onClose={() => setMovingNote(null)}
        />
      )}
    </div>
  );
}

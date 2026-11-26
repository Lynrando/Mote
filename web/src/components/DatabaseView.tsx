import {
  ArrowUpRight,
  List,
  Menu,
  PanelLeftOpen,
  Plus,
  Save,
  SlidersHorizontal,
  Table2,
  Trash2,
} from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { SYS_DEFAULT_DATABASE_ID, SYS_PROP_TAGS_ID } from '../core';
import {
  filterAndSortNotes,
  type FilterCondition,
  type PropertyType,
  type ViewFilter,
  type ViewSort,
  type ViewType,
} from '../db';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import {
  ActiveFilterBar,
  FilterToggleButton,
  SortControl,
  buildFilterFieldOptions,
} from './FilterSortBar';
import { PropertySchemaModal } from './PropertySchemaModal';
import { PropertyValueCell } from './PropertyValueCell';
import { DRAG_MIME_NOTE, type NavTarget } from './types';
import { extractHlcTimestamp, formatRelativeTime, safeJsonParse } from './ui/utils';

interface DatabaseViewProps {
  activeViewId?: string;
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  onExpandSidebar: () => void;
  onOpenMobileMenu: () => void;
  onNavigate: (target: NavTarget) => void;
  onOpenNote: (noteId: string) => void;
  embedded?: boolean;
}

export function DatabaseView({
  activeViewId,
  workspace,
  sidebarCollapsed,
  onExpandSidebar,
  onOpenMobileMenu,
  onNavigate,
  onOpenNote,
  embedded = false,
}: DatabaseViewProps) {
  const { services, pushToast } = useMote();
  const { repo } = services;

  const activeSavedView = useMemo(
    () => workspace.databaseViews.find((v) => v.id === activeViewId),
    [workspace.databaseViews, activeViewId],
  );

  const [viewMode, setViewMode] = useState<'list' | 'table'>('table');
  const [filterOpen, setFilterOpen] = useState(false);
  const [conditions, setConditions] = useState<FilterCondition[]>([]);
  const [sorts, setSorts] = useState<ViewSort[]>([{ field: 'updated_hlc', direction: 'desc' }]);
  const [schemaModalOpen, setSchemaModalOpen] = useState(false);
  const [savingViewName, setSavingViewName] = useState<string | null>(null);

  // Hydrate filter/sort/type when switching Saved Views
  useEffect(() => {
    if (activeSavedView) {
      const parsedFilter = safeJsonParse<ViewFilter>(activeSavedView.filter_json, {});
      const parsedSort = safeJsonParse<ViewSort[]>(activeSavedView.sort_json, []);
      setViewMode(activeSavedView.view_type === 'list' ? 'list' : 'table');
      setConditions(parsedFilter.conditions ?? []);
      setSorts(parsedSort.length > 0 ? parsedSort : [{ field: 'updated_hlc', direction: 'desc' }]);
    } else {
      setConditions([]);
      setSorts([{ field: 'updated_hlc', direction: 'desc' }]);
    }
  }, [activeSavedView?.id]);

  const dbProps = workspace.databasePropertyDefs;
  const allRelevantProps = useMemo(
    () => [...dbProps, ...workspace.globalPropertyDefs],
    [dbProps, workspace.globalPropertyDefs],
  );

  const filterFields = useMemo(
    () => buildFilterFieldOptions(workspace.tagsDef, allRelevantProps),
    [workspace.tagsDef, allRelevantProps],
  );

  const notes = useMemo(
    () =>
      filterAndSortNotes(
        {
          notes: workspace.notes,
          propertyDefinitions: workspace.propertyDefinitions,
          propertyValues: workspace.propertyValues,
          folderTree: workspace.folderTree,
        },
        {
          scope: { kind: 'database', id: SYS_DEFAULT_DATABASE_ID },
          conditions,
        },
        sorts,
      ),
    [
      workspace.notes,
      workspace.propertyDefinitions,
      workspace.propertyValues,
      workspace.folderTree,
      conditions,
      sorts,
    ],
  );

  const propById = useMemo(
    () => new Map(workspace.propertyDefinitions.map((p) => [p.id, p])),
    [workspace.propertyDefinitions],
  );

  /**
   * Creates a new note in the single Database and automatically prefills any active equality
   * filter conditions (`eq`, `has_any`, `has_all`) so the newly created row immediately satisfies the view!
   */
  const handleCreateDatabaseNote = async () => {
    let pinned = false;
    for (const c of conditions) {
      if (c.field === 'pinned' && c.op === 'eq' && c.value === true) {
        pinned = true;
      }
    }

    const created = await repo.createNote({
      database_id: SYS_DEFAULT_DATABASE_ID,
      title: '',
      pinned,
    });

    for (const c of conditions) {
      if (c.field === 'pinned' || c.field === 'title') continue;
      const def = propById.get(c.field);
      if (!def) continue;

      if (c.op === 'eq' && c.value !== undefined && c.value !== '' && c.value !== null) {
        if (def.type === 'multi_select') {
          await repo.setMultiSelectOption(created.id, def.id, String(c.value), true);
        } else {
          await repo.setScalarPropertyValue(
            created.id,
            def.id,
            def.type as Exclude<PropertyType, 'multi_select'>,
            c.value as string | number | boolean,
          );
        }
      } else if ((c.op === 'has_any' || c.op === 'has_all') && def.type === 'multi_select') {
        const ids = Array.isArray(c.value)
          ? c.value.map(String)
          : c.value != null
            ? [String(c.value)]
            : [];
        for (const optId of ids) {
          if (optId) {
            await repo.setMultiSelectOption(created.id, def.id, optId, true);
          }
        }
      }
    }

    onOpenNote(created.id);
  };

  const handlePersistCurrentView = async () => {
    const filter: ViewFilter = {
      scope: { kind: 'database', id: SYS_DEFAULT_DATABASE_ID },
      conditions,
    };
    const vt: ViewType = viewMode;
    if (activeSavedView) {
      await repo.updateView(activeSavedView.id, {
        view_type: vt,
        filter,
        sort: sorts,
      });
      pushToast({ tone: 'success', title: `已更新视图「${activeSavedView.name}」` });
    } else {
      setSavingViewName('新视图');
    }
  };

  const handleSaveAsNewView = async () => {
    const name = (savingViewName ?? '').trim();
    setSavingViewName(null);
    if (!name) return;
    const created = await repo.createView({
      database_id: SYS_DEFAULT_DATABASE_ID,
      name,
      view_type: viewMode,
      filter: { scope: { kind: 'database', id: SYS_DEFAULT_DATABASE_ID }, conditions },
      sort: sorts,
    });
    onNavigate({ kind: 'database', viewId: created.id });
    pushToast({ tone: 'success', title: `已保存视图「${created.name}」` });
  };

  const dbName = workspace.defaultDatabase?.name ?? '数据表';

  return (
    <div className="flex h-full flex-col">
      {/* Single-row 48px topbar */}
      <header className="flex h-12 shrink-0 items-center justify-between gap-2 border-b border-[var(--border-faint)] px-4 md:px-8">
        <div className="flex min-w-0 items-center gap-2">
          {!embedded && (
            <button
              type="button"
              onClick={onOpenMobileMenu}
              aria-label="打开菜单"
              className="rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] md:hidden"
            >
              <Menu className="h-4 w-4" />
            </button>
          )}
          {!embedded && sidebarCollapsed && (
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
          <Table2 className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
          <h1 className="truncate text-sm font-semibold text-[var(--text-primary)]">{dbName}</h1>

          {/* [≡ 列表 | ▦ 表格] toggle */}
          <div
            className="ml-2 inline-flex rounded-lg bg-[var(--bg-subtle)] p-0.5 text-[11px]"
            role="group"
            aria-label="切换视图布局"
          >
            <button
              type="button"
              onClick={() => setViewMode('list')}
              className={`inline-flex items-center gap-1 rounded-md px-2 py-0.5 transition-colors ${
                viewMode === 'list'
                  ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] shadow-2xs'
                  : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
              }`}
            >
              <List className="h-3 w-3" />
              列表
            </button>
            <button
              type="button"
              onClick={() => setViewMode('table')}
              className={`inline-flex items-center gap-1 rounded-md px-2 py-0.5 transition-colors ${
                viewMode === 'table'
                  ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] shadow-2xs'
                  : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
              }`}
            >
              <Table2 className="h-3 w-3" />
              表格
            </button>
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          <FilterToggleButton
            activeCount={conditions.length}
            open={filterOpen}
            onToggle={() => setFilterOpen((v) => !v)}
          />
          <SortControl sorts={sorts} onChange={setSorts} extraProps={allRelevantProps} />
          <button
            type="button"
            onClick={() => setSchemaModalOpen(true)}
            data-testid="db-manage-props-btn"
            className="inline-flex h-8 items-center gap-1 rounded-lg px-2.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <SlidersHorizontal className="h-3.5 w-3.5" />
            <span className="hidden sm:inline">+ 属性</span>
          </button>
          <button
            type="button"
            onClick={() => void handleCreateDatabaseNote()}
            data-testid="db-new-note-btn"
            className="ml-1 inline-flex h-8 items-center gap-1 rounded-lg bg-[var(--text-primary)] px-2.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" />
            <span>新建</span>
          </button>
        </div>
      </header>

      {/* Saved Views Tab Strip */}
      <div className="flex shrink-0 items-center justify-between gap-2 border-b border-[var(--border-faint)] px-4 py-1.5 text-xs md:px-8">
        <div className="flex items-center gap-1 overflow-x-auto mote-scroll">
          <button
            type="button"
            onClick={() => onNavigate({ kind: 'database' })}
            className={`shrink-0 rounded-md px-2.5 py-1 transition-colors ${
              !activeSavedView
                ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            }`}
          >
            全部条目
          </button>
          {workspace.databaseViews.map((v) => {
            const active = activeSavedView?.id === v.id;
            return (
              <div key={v.id} className="group inline-flex shrink-0 items-center">
                <button
                  type="button"
                  onClick={() => onNavigate({ kind: 'database', viewId: v.id })}
                  className={`inline-flex items-center gap-1 rounded-md px-2.5 py-1 transition-colors ${
                    active
                      ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                      : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                  }`}
                >
                  {v.view_type === 'table' ? (
                    <Table2 className="h-3 w-3" />
                  ) : (
                    <List className="h-3 w-3" />
                  )}
                  <span>{v.name}</span>
                </button>
                {active && (
                  <button
                    type="button"
                    title="删除此视图"
                    onClick={async () => {
                      await repo.softDeleteView(v.id);
                      onNavigate({ kind: 'database' });
                    }}
                    className="ml-0.5 rounded p-0.5 text-[var(--text-muted)] hover:bg-rose-500/10 hover:text-rose-500"
                  >
                    <Trash2 className="h-3 w-3" />
                  </button>
                )}
              </div>
            );
          })}

          {savingViewName !== null ? (
            <div className="inline-flex items-center gap-1">
              <input
                autoFocus
                type="text"
                value={savingViewName}
                onChange={(e) => setSavingViewName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    void handleSaveAsNewView();
                  } else if (e.key === 'Escape') {
                    setSavingViewName(null);
                  }
                }}
                className="w-28 rounded-md border border-[var(--accent)] bg-[var(--bg-paper)] px-2 py-0.5 text-xs outline-none"
              />
              <button
                type="button"
                onClick={() => void handleSaveAsNewView()}
                className="rounded-md bg-[var(--accent)] px-2 py-0.5 text-[11px] text-white"
              >
                保存
              </button>
            </div>
          ) : (
            <button
              type="button"
              onClick={() => void handlePersistCurrentView()}
              className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              title={activeSavedView ? '保存当前筛选排序到该视图' : '另存为过滤视图'}
            >
              <Save className="h-3 w-3" />
              <span>{activeSavedView ? '保存更改' : '存为视图'}</span>
            </button>
          )}
        </div>

        <span className="shrink-0 text-[11px] tabular-nums text-[var(--text-muted)]">
          {notes.length} 条
        </span>
      </div>

      <ActiveFilterBar
        open={filterOpen}
        conditions={conditions}
        fields={filterFields}
        onChange={setConditions}
        onCloseMobileSheet={() => setFilterOpen(false)}
      />

      {/* Main Content */}
      <div className="flex-1 overflow-auto px-4 pb-24 pt-3 mote-scroll md:px-8 md:pb-12">
        {notes.length === 0 ? (
          <div className="py-16 text-center">
            <p className="text-sm text-[var(--text-muted)]">
              {conditions.length > 0 ? '没有符合筛选条件的记录' : `「${dbName}」还是空的`}
            </p>
            <div className="mt-3 flex items-center justify-center gap-2">
              <button
                type="button"
                onClick={() => void handleCreateDatabaseNote()}
                className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--bg-subtle)] px-3 py-1.5 text-xs font-medium text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
              >
                <Plus className="h-3.5 w-3.5" />
                新建条目
              </button>
              {dbProps.length === 0 && (
                <button
                  type="button"
                  onClick={() => setSchemaModalOpen(true)}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border-subtle)] px-3 py-1.5 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
                >
                  <SlidersHorizontal className="h-3.5 w-3.5" />
                  添加自定义属性列
                </button>
              )}
            </div>
          </div>
        ) : viewMode === 'list' ? (
          /* Serene List View */
          <div className="mx-auto max-w-[860px]">
            <ul className="divide-y divide-[var(--border-faint)]">
              {notes.map((note) => {
                const valMap = workspace.notePropValuesMap.get(note.id);
                const updatedMs = extractHlcTimestamp(note.updated_hlc, note.created_at);
                return (
                  <li
                    key={note.id}
                    draggable
                    onDragStart={(e) => {
                      e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
                      e.dataTransfer.effectAllowed = 'move';
                    }}
                    onClick={() => onOpenNote(note.id)}
                    className="group flex cursor-pointer flex-wrap items-center justify-between gap-2 rounded-lg px-2.5 py-3 transition-colors hover:bg-[var(--bg-sidebar)]/60"
                  >
                    <span className="min-w-[160px] flex-1 truncate text-sm font-medium text-[var(--text-primary)]">
                      {note.title.trim() || note.excerpt.trim().slice(0, 50) || '无标题条目'}
                    </span>
                    <div
                      className="flex flex-wrap items-center gap-1.5"
                      onClick={(e) => e.stopPropagation()}
                    >
                      {dbProps.map((prop) => (
                        <PropertyValueCell
                          key={prop.id}
                          noteId={note.id}
                          propDef={prop}
                          valueRecord={valMap?.get(prop.id)}
                          mode="capsule"
                        />
                      ))}
                      <span className="ml-1 text-[11px] tabular-nums text-[var(--text-muted)]">
                        {formatRelativeTime(updatedMs)}
                      </span>
                    </div>
                  </li>
                );
              })}
            </ul>
          </div>
        ) : (
          /* Table View (Desktop/Tablet) + Automatic Narrow-Screen Structured Card Degradation (<640px) */
          <>
            {/* Desktop/Tablet Hairline Table — NO vertical gridlines */}
            <div className="hidden overflow-x-auto sm:block" data-testid="database-table-view">
              <table className="w-full min-w-[600px] border-collapse text-left text-sm">
                <thead>
                  <tr className="border-b border-[var(--border-subtle)] text-xs font-medium text-[var(--text-muted)]">
                    <th className="min-w-[220px] py-2.5 pr-4 font-medium">标题</th>
                    {dbProps.map((prop) => (
                      <th key={prop.id} className="min-w-[120px] px-2 py-2.5 font-medium">
                        {prop.name}
                      </th>
                    ))}
                    {workspace.tagsDef && (
                      <th className="min-w-[130px] px-2 py-2.5 font-medium">标签</th>
                    )}
                    <th className="w-24 py-2.5 pl-2 text-right font-medium">更新</th>
                    <th className="w-10 py-2.5 pl-2 text-right font-medium">
                      <button
                        type="button"
                        onClick={() => setSchemaModalOpen(true)}
                        title="添加属性列"
                        className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                      >
                        <Plus className="h-3.5 w-3.5" />
                      </button>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border-faint)]">
                  {notes.map((note) => {
                    const valMap = workspace.notePropValuesMap.get(note.id);
                    const updatedMs = extractHlcTimestamp(note.updated_hlc, note.created_at);
                    return (
                      <tr
                        key={note.id}
                        draggable
                        onDragStart={(e) => {
                          e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
                          e.dataTransfer.effectAllowed = 'move';
                        }}
                        className="group transition-colors hover:bg-[var(--bg-sidebar)]/50"
                      >
                        <td
                          onClick={() => onOpenNote(note.id)}
                          className="cursor-pointer py-2.5 pr-4"
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="truncate font-medium text-[var(--text-primary)]">
                              {note.title.trim() ||
                                note.excerpt.trim().slice(0, 48) ||
                                '无标题条目'}
                            </span>
                            <span className="hidden shrink-0 items-center gap-0.5 rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] group-hover:inline-flex">
                              打开
                              <ArrowUpRight className="h-3 w-3" />
                            </span>
                          </div>
                        </td>

                        {dbProps.map((prop) => (
                          <td key={prop.id} className="px-2 py-2 align-middle">
                            <PropertyValueCell
                              noteId={note.id}
                              propDef={prop}
                              valueRecord={valMap?.get(prop.id)}
                              mode="table"
                            />
                          </td>
                        ))}

                        {workspace.tagsDef && (
                          <td className="px-2 py-2 align-middle">
                            <PropertyValueCell
                              noteId={note.id}
                              propDef={workspace.tagsDef}
                              valueRecord={valMap?.get(SYS_PROP_TAGS_ID)}
                              mode="table"
                            />
                          </td>
                        )}

                        <td className="py-2.5 pl-2 text-right text-xs tabular-nums text-[var(--text-muted)]">
                          {formatRelativeTime(updatedMs)}
                        </td>

                        <td className="py-2.5 pl-2 text-right">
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
                            className="rounded p-1 text-[var(--text-muted)] opacity-0 transition-opacity hover:bg-rose-500/10 hover:text-rose-500 group-hover:opacity-100"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>

            {/* Mobile (<640px) automatic structured card degradation */}
            <div className="space-y-2.5 sm:hidden" data-testid="database-mobile-cards">
              {notes.map((note) => {
                const valMap = workspace.notePropValuesMap.get(note.id);
                const updatedMs = extractHlcTimestamp(note.updated_hlc, note.created_at);
                return (
                  <div
                    key={note.id}
                    onClick={() => onOpenNote(note.id)}
                    className="rounded-xl border border-[var(--border-faint)] bg-[var(--bg-paper)] p-3.5"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-sm font-medium text-[var(--text-primary)]">
                        {note.title.trim() || note.excerpt.trim().slice(0, 48) || '无标题条目'}
                      </span>
                      <span className="shrink-0 text-[11px] text-[var(--text-muted)]">
                        {formatRelativeTime(updatedMs)}
                      </span>
                    </div>

                    {dbProps.length > 0 && (
                      <div
                        className="mt-2.5 space-y-1.5 border-t border-[var(--border-faint)] pt-2"
                        onClick={(e) => e.stopPropagation()}
                      >
                        {dbProps.map((prop) => (
                          <div key={prop.id} className="flex items-center justify-between gap-2 text-xs">
                            <span className="text-[var(--text-muted)]">{prop.name}</span>
                            <PropertyValueCell
                              noteId={note.id}
                              propDef={prop}
                              valueRecord={valMap?.get(prop.id)}
                              mode="row"
                            />
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </>
        )}
      </div>

      {schemaModalOpen && (
        <PropertySchemaModal
          databaseId={SYS_DEFAULT_DATABASE_ID}
          title={`管理「${dbName}」属性`}
          properties={dbProps}
          onClose={() => setSchemaModalOpen(false)}
        />
      )}
    </div>
  );
}

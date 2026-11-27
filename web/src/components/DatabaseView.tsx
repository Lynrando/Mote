import {
  ArrowUpRight,
  ChevronDown,
  FileText,
  LayoutTemplate,
  List,
  PanelLeftOpen,
  Plus,
  Save,
  SlidersHorizontal,
  Table2,
  Trash2,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  SYS_DEFAULT_DATABASE_ID,
  SYS_PROP_TAGS_ID,
  encodeScalarValue,
  filterAndSortNotes,
  type FilterCondition,
  type PropertyType,
  type TemplatePropertyDraft,
  type ViewFilter,
  type ViewSort,
  type ViewType,
} from '../core';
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
import { DRAG_MIME_NOTE, type InstantiateTemplateOptions, type NavTarget } from './types';
import { NavHistoryButtons, type NavHistoryButtonsProps } from './ui/NavHistoryButtons';
import { formatRelativeTime, getNoteDisplayTitle, safeJsonParse } from './ui/utils';

interface DatabaseViewProps {
  activeViewId?: string;
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  historyControls?: NavHistoryButtonsProps;
  onExpandSidebar: () => void;
  onNavigate: (target: NavTarget) => void;
  onOpenNote: (noteId: string) => void;
  onInstantiateTemplate: (templateId: string, opts: InstantiateTemplateOptions) => void;
}

export function DatabaseView({
  activeViewId,
  workspace,
  sidebarCollapsed,
  historyControls,
  onExpandSidebar,
  onNavigate,
  onOpenNote,
  onInstantiateTemplate,
}: DatabaseViewProps) {
  const { api, isDesktop, refreshWorkspace, pushToast } = useMote();

  const activeSavedView = useMemo(
    () => workspace.databaseViews.find((v) => v.id === activeViewId),
    [workspace.databaseViews, activeViewId],
  );

  const [viewMode, setViewMode] = useState<'list' | 'table'>('table');
  const [filterOpen, setFilterOpen] = useState(false);
  const [conditions, setConditions] = useState<FilterCondition[]>([]);
  const [sorts, setSorts] = useState<ViewSort[]>([{ field: 'updated_at', direction: 'desc' }]);
  const [schemaModalOpen, setSchemaModalOpen] = useState(false);
  const [savingViewName, setSavingViewName] = useState<string | null>(null);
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

  useEffect(() => {
    if (activeSavedView) {
      const parsedFilter = safeJsonParse<ViewFilter>(activeSavedView.filter_json, {});
      const parsedSort = safeJsonParse<ViewSort[]>(activeSavedView.sort_json, []);
      setViewMode(activeSavedView.view_type === 'list' ? 'list' : 'table');
      setConditions(parsedFilter.conditions ?? []);
      setSorts(parsedSort.length > 0 ? parsedSort : [{ field: 'updated_at', direction: 'desc' }]);
    } else {
      setConditions([]);
      setSorts([{ field: 'updated_at', direction: 'desc' }]);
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

  const handleCreateDatabaseNote = async () => {
    let pinned = false;
    for (const c of conditions) {
      if (c.field === 'pinned' && c.op === 'eq' && c.value === true) {
        pinned = true;
      }
    }

    const created = await api.createNote({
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
          await api.setNoteProperty(created.id, def.id, 'multi_select', JSON.stringify([String(c.value)]));
        } else {
          await api.setNoteProperty(
            created.id,
            def.id,
            def.type,
            encodeScalarValue(
              def.type as Exclude<PropertyType, 'multi_select'>,
              c.value as string | number | boolean,
            ),
          );
        }
      } else if ((c.op === 'has_any' || c.op === 'has_all') && def.type === 'multi_select') {
        const ids = Array.isArray(c.value)
          ? c.value.map(String).filter(Boolean)
          : c.value != null
            ? [String(c.value)]
            : [];
        if (ids.length > 0) {
          await api.setNoteProperty(created.id, def.id, 'multi_select', JSON.stringify(ids));
        }
      }
    }

    await refreshWorkspace();
    onOpenNote(created.id);
  };

  const handleInstantiateDatabaseTemplate = (templateId: string) => {
    const extraProperties: Record<string, TemplatePropertyDraft> = {};
    const extraTags: string[] = [];

    for (const c of conditions) {
      if (c.field === 'pinned' || c.field === 'title') continue;
      const def = propById.get(c.field);
      if (!def) continue;

      if (c.op === 'eq' && c.value !== undefined && c.value !== '' && c.value !== null) {
        if (def.id === SYS_PROP_TAGS_ID) {
          const opt = workspace.tagOptionById.get(String(c.value));
          if (opt) {
            extraTags.push(opt.label);
          } else {
            extraProperties[def.id] = {
              value_type: 'multi_select',
              value_json: JSON.stringify([String(c.value)]),
            };
          }
        } else if (def.type === 'multi_select') {
          extraProperties[def.id] = {
            value_type: 'multi_select',
            value_json: JSON.stringify([String(c.value)]),
          };
        } else {
          const scalarVal =
            def.type === 'number' && typeof c.value === 'string' && c.value.trim() !== ''
              ? Number(c.value)
              : (c.value as string | number | boolean);
          extraProperties[def.id] = {
            value_type: def.type,
            value_json: encodeScalarValue(
              def.type as Exclude<PropertyType, 'multi_select'>,
              scalarVal,
            ),
          };
        }
      } else if ((c.op === 'has_any' || c.op === 'has_all') && def.type === 'multi_select') {
        const ids = Array.isArray(c.value)
          ? c.value.map(String).filter(Boolean)
          : c.value != null
            ? [String(c.value)]
            : [];
        if (ids.length > 0) {
          if (def.id === SYS_PROP_TAGS_ID) {
            const labels = ids
              .map((id) => workspace.tagOptionById.get(id)?.label)
              .filter((lbl): lbl is string => Boolean(lbl));
            if (labels.length > 0) {
              extraTags.push(...labels);
            } else {
              extraProperties[def.id] = {
                value_type: 'multi_select',
                value_json: JSON.stringify(ids),
              };
            }
          } else {
            extraProperties[def.id] = {
              value_type: 'multi_select',
              value_json: JSON.stringify(ids),
            };
          }
        }
      }
    }

    onInstantiateTemplate(templateId, {
      target: 'database',
      extraTags: extraTags.length > 0 ? extraTags : undefined,
      extraProperties: Object.keys(extraProperties).length > 0 ? extraProperties : undefined,
    });
  };

  const handlePersistCurrentView = async () => {
    const filter: ViewFilter = {
      scope: { kind: 'database', id: SYS_DEFAULT_DATABASE_ID },
      conditions,
    };
    const vt: ViewType = viewMode;
    if (activeSavedView) {
      await api.patchView(activeSavedView.id, {
        view_type: vt,
        filter,
        sort: sorts,
      });
      await refreshWorkspace();
      pushToast({ tone: 'success', title: `已更新视图「${activeSavedView.name}」` });
    } else {
      setSavingViewName('新视图');
    }
  };

  const handleSaveAsNewView = async () => {
    const name = (savingViewName ?? '').trim();
    setSavingViewName(null);
    if (!name) return;
    const created = await api.createView({
      database_id: SYS_DEFAULT_DATABASE_ID,
      name,
      view_type: viewMode,
      filter: { scope: { kind: 'database', id: SYS_DEFAULT_DATABASE_ID }, conditions },
      sort: sorts,
    });
    await refreshWorkspace();
    onNavigate({ kind: 'database', viewId: created.id });
    pushToast({ tone: 'success', title: `已保存视图「${created.name}」` });
  };

  const dbName = workspace.defaultDatabase?.name ?? '数据表';

  return (
    <div className="flex h-full flex-col" data-testid="database-view">
      {/* Frameless header — ZERO border-b */}
      <header
        className={`flex shrink-0 items-center justify-between gap-2 px-6 ${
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
          <Table2 className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-70" />
          <h1 className="truncate text-[15px] font-medium text-[var(--text-primary)]">{dbName}</h1>

          <div
            className="ml-2 inline-flex rounded-[12px] bg-[var(--bg-subtle)] p-0.5 text-xs"
            role="group"
            aria-label="切换视图布局"
          >
            <button
              type="button"
              onClick={() => setViewMode('list')}
              className={`inline-flex items-center gap-1 rounded-[10px] px-2.5 py-1 transition-colors ${
                viewMode === 'list'
                  ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                  : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
              }`}
            >
              <List className="h-3.5 w-3.5" />
              列表
            </button>
            <button
              type="button"
              onClick={() => setViewMode('table')}
              className={`inline-flex items-center gap-1 rounded-[10px] px-2.5 py-1 transition-colors ${
                viewMode === 'table'
                  ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                  : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
              }`}
            >
              <Table2 className="h-3.5 w-3.5" />
              表格
            </button>
          </div>
        </div>

        <div className="mote-no-drag flex shrink-0 items-center gap-1.5">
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
            className="inline-flex h-8 items-center gap-1 rounded-[10px] px-2.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <SlidersHorizontal className="h-3.5 w-3.5" />
            <span className="hidden sm:inline">+ 属性</span>
          </button>
          <div ref={templateMenuRef} className="relative inline-flex items-center">
            <button
              type="button"
              onClick={() => void handleCreateDatabaseNote()}
              data-testid="db-new-note-btn"
              className="inline-flex h-8 items-center gap-1 rounded-l-[10px] bg-[var(--text-primary)] pl-3 pr-2.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88"
            >
              <Plus className="h-3.5 w-3.5" />
              <span>新建</span>
            </button>
            <button
              type="button"
              onClick={() => setTemplateMenuOpen((v) => !v)}
              title="从模板新建数据表笔记"
              aria-label="从模板新建数据表笔记"
              aria-haspopup="menu"
              aria-expanded={templateMenuOpen}
              data-testid="db-template-menu-btn"
              className="inline-flex h-8 w-6 items-center justify-center rounded-r-[10px] border-l border-[var(--bg-paper)]/20 bg-[var(--text-primary)] text-[var(--bg-paper)] transition-opacity hover:opacity-88"
            >
              <ChevronDown className="h-3.5 w-3.5 opacity-85" />
            </button>

            {templateMenuOpen && (
              <div
                role="menu"
                data-testid="db-template-dropdown"
                className="mote-popover absolute right-0 top-full z-50 mt-1.5 w-56 rounded-[12px] p-1 text-xs"
              >
                <button
                  type="button"
                  role="menuitem"
                  data-testid="db-menu-blank-row"
                  onClick={() => {
                    setTemplateMenuOpen(false);
                    void handleCreateDatabaseNote();
                  }}
                  className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-left text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  <FileText className="h-3.5 w-3.5 shrink-0 opacity-65" />
                  <span className="truncate font-medium">空白数据表笔记</span>
                </button>

                <div className="my-1 border-t border-[var(--border-faint)]" />

                {workspace.databaseTemplates.length > 0 ? (
                  <div className="max-h-60 space-y-0.5 overflow-y-auto mote-scroll">
                    <div className="px-2.5 py-1 text-[10px] font-medium tracking-wide text-[var(--text-muted)]">
                      从模板新建
                    </div>
                    {workspace.databaseTemplates.map((tpl) => (
                      <button
                        key={tpl.id}
                        type="button"
                        role="menuitem"
                        data-testid={`db-template-item-${tpl.id}`}
                        onClick={() => {
                          setTemplateMenuOpen(false);
                          handleInstantiateDatabaseTemplate(tpl.id);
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
                  <div className="px-2.5 py-2 text-[11px] text-[var(--text-muted)]">暂无适用数据表的模板</div>
                )}

                <div className="my-1 border-t border-[var(--border-faint)]" />

                <button
                  type="button"
                  role="menuitem"
                  data-testid="db-manage-templates-btn"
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

      {/* Saved Views Tab Strip */}
      <div className="flex shrink-0 items-center justify-between gap-2 px-6 pb-2 text-xs">
        <div className="flex items-center gap-1 overflow-x-auto mote-scroll">
          <button
            type="button"
            onClick={() => onNavigate({ kind: 'database' })}
            className={`shrink-0 rounded-[8px] px-2.5 py-1 transition-colors ${
              !activeSavedView
                ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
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
                  className={`inline-flex items-center gap-1 rounded-[8px] px-2.5 py-1 transition-colors ${
                    active
                      ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                      : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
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
                      await api.deleteView(v.id);
                      await refreshWorkspace();
                      onNavigate({ kind: 'database' });
                    }}
                    className="ml-0.5 rounded-[6px] p-0.5 text-[var(--text-muted)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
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
                className="w-28 rounded-[8px] bg-[var(--bg-subtle)] px-2 py-0.5 text-xs outline-none ring-1 ring-[var(--accent)]"
              />
              <button
                type="button"
                onClick={() => void handleSaveAsNewView()}
                className="rounded-[8px] bg-[var(--accent)] px-2 py-0.5 text-[11px] text-white"
              >
                保存
              </button>
            </div>
          ) : (
            <button
              type="button"
              onClick={() => void handlePersistCurrentView()}
              className="inline-flex shrink-0 items-center gap-1 rounded-[8px] px-2 py-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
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
      <div className="flex-1 overflow-auto px-6 pb-16 pt-3 mote-scroll">
        {notes.length === 0 ? (
          <div className="py-16 text-center">
            <p className="text-sm text-[var(--text-muted)]">
              {conditions.length > 0 ? '没有符合筛选条件的记录' : `「${dbName}」还是空的`}
            </p>
            <div className="mt-3 flex items-center justify-center gap-2">
              <button
                type="button"
                onClick={() => void handleCreateDatabaseNote()}
                className="inline-flex items-center gap-1.5 rounded-[10px] bg-[var(--bg-subtle)] px-3.5 py-1.5 text-xs font-medium text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
              >
                <Plus className="h-3.5 w-3.5" />
                新建条目
              </button>
              {dbProps.length === 0 && (
                <button
                  type="button"
                  onClick={() => setSchemaModalOpen(true)}
                  className="inline-flex items-center gap-1.5 rounded-[10px] px-3 py-1.5 text-xs text-[var(--text-secondary)] mote-frame hover:bg-[var(--bg-hover)]"
                >
                  <SlidersHorizontal className="h-3.5 w-3.5" />
                  添加自定义属性列
                </button>
              )}
            </div>
          </div>
        ) : viewMode === 'list' ? (
          <div className="mx-auto max-w-[860px]">
            <ul className="space-y-0.5">
              {notes.map((note) => {
                const valMap = workspace.notePropValuesMap.get(note.id);
                return (
                  <li
                    key={note.id}
                    draggable
                    onDragStart={(e) => {
                      e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
                      e.dataTransfer.effectAllowed = 'copyMove';
                    }}
                    onClick={() => onOpenNote(note.id)}
                    className="group flex cursor-pointer flex-wrap items-center justify-between gap-2 rounded-[10px] px-3 py-2.5 transition-colors hover:bg-[var(--bg-hover)]"
                  >
                    <span className="min-w-[160px] flex-1 truncate text-sm font-medium text-[var(--text-primary)]">
                      {getNoteDisplayTitle(note)}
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
                        {formatRelativeTime(note.updated_at)}
                      </span>
                    </div>
                  </li>
                );
              })}
            </ul>
          </div>
        ) : (
          <div className="overflow-x-auto" data-testid="database-table-view">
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
                      className="rounded-[6px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                    >
                      <Plus className="h-3.5 w-3.5" />
                    </button>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border-faint)]">
                {notes.map((note) => {
                  const valMap = workspace.notePropValuesMap.get(note.id);
                  return (
                    <tr
                      key={note.id}
                      draggable
                      onDragStart={(e) => {
                        e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
                        e.dataTransfer.effectAllowed = 'copyMove';
                      }}
                      className="group transition-colors hover:bg-[var(--bg-hover)]"
                    >
                      <td
                        onClick={() => onOpenNote(note.id)}
                        className="cursor-pointer py-2.5 pr-4"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate font-medium text-[var(--text-primary)]">
                            {getNoteDisplayTitle(note)}
                          </span>
                          <span className="hidden shrink-0 items-center gap-0.5 rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] group-hover:inline-flex">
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
                        {formatRelativeTime(note.updated_at)}
                      </td>

                      <td className="py-2.5 pl-2 text-right">
                        <button
                          type="button"
                          onClick={async () => {
                            await api.deleteNote(note.id);
                            await refreshWorkspace();
                            pushToast({
                              tone: 'info',
                              title: '已移至回收站',
                              actionLabel: '撤销',
                              onAction: () =>
                                void api.restoreNote(note.id).then(() => refreshWorkspace()),
                            });
                          }}
                          title="移至回收站"
                          className="rounded-[6px] p-1 text-[var(--text-muted)] opacity-0 transition-opacity hover:bg-[var(--danger-soft)] hover:text-[var(--danger)] group-hover:opacity-100"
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

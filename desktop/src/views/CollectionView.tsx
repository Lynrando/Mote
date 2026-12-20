import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowDownUp,
  Brain,
  Calendar as CalendarIcon,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Columns2,
  Columns3,
  Download,
  ExternalLink,
  EyeOff,
  FileText,
  FolderInput,
  Hash,
  Layers,
  LayoutGrid,
  Link2,
  List,
  ListFilter,
  MoreHorizontal,
  Plus,
  RefreshCw,
  Search,
  SlidersHorizontal,
  Table2,
  Trash2,
  X,
} from 'lucide-react';
import { DndContext, DragOverlay, closestCorners, type DragEndEvent } from '@dnd-kit/core';
import { useWorkspace } from '../state/useWorkspace';
import { warmCollectionTemplatesCache } from '../state/viewWarmCaches';
import { useVirtualRows } from '../hooks/useVirtualRows';
import { useGlidingIndicator } from '../hooks/useGlidingIndicator';
import { DraggableSurface, DroppableZone, useMoteDndSensors } from '../components/DndPrimitives';
import { SYS_COLLECTION_MEMORY_ID, SYS_MEMORY_PROP_STATUS_ID } from '../types/mote';
import type { CollectionViewDef, NoteSummary, PropertyDefinition, Template } from '../types/mote';
import { formatRelativeTime, tagColorClass, unwrapPropValue } from '../utils/format';
import { buildFolderChain } from '../utils/workspaceSelectors';
import {
  PROPERTY_TYPES,
  SEMANTIC_COLORS,
  SYS_PROP_CREATED,
  SYS_PROP_EDITED,
  SYS_PROP_TAGS,
  SYS_PROP_TITLE,
  applyViewFilters,
  applyViewSorts,
  buildPropertyConfigObject,
  defaultConfigForType,
  deriveInitialPropsFromFilters,
  formatCellBadges,
  formatFilterOperatorLabel,
  formatFilterValueLabel,
  normalizeSystemPropId,
  parsePropertyConfig,
  parseViewFilterConfig,
  parseViewSortRules,
  parseVisiblePropsConfig,
  resolveOption,
  resolveOptionColorClass,
  resolveOptionDotClass,
  type SelectOption,
  type ViewFilterConfig,
  type ViewSortRule,
  type VisiblePropsConfig,
} from './collections/collectionQuery';
import { PropertyCellEditor, RecordTagsCell } from './collections/CollectionCells';
import {
  AddViewPopover,
  BatchActionBar,
  EditPropertyModal,
  FilterPopover,
  PropertiesPopover,
  SortPopover,
  ViewOptionsPopover,
} from './collections/CollectionPopovers';
import { CollectionTemplateEditorDrawer, SplitNewRecordButton } from './collections/CollectionTemplates';
import { PropertyTypeIcon, RecordSidePeekDrawer } from './collections/RecordPropertiesPanel';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { Checkbox } from '../components/Checkbox';
import { QuickCreateMenu } from '../components/QuickCreateMenu';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';

const TABLE_ROW_HEIGHT = 40;
const LIST_ROW_HEIGHT = 38;

function viewIcon(type: CollectionViewDef['view_type']) {
  switch (type) {
    case 'board':
      return Columns3;
    case 'gallery':
      return LayoutGrid;
    case 'list':
      return List;
    case 'calendar':
      return CalendarIcon;
    default:
      return Table2;
  }
}

export default function CollectionView({
  collectionId,
  initialRecordId,
  embedded = false,
  useGlobalTopbar = false,
}: {
  collectionId: string;
  initialRecordId?: string;
  embedded?: boolean;
  useGlobalTopbar?: boolean;
}) {
  const { api, workspace, prefs, refreshWorkspace, pushToast, navigate, toggleSplit, splitRoute, setCommandPaletteOpen, prefetchNote } = useWorkspace();
  const [quickCreateOpen, setQuickCreateOpen] = useState(false);
  const quickCreateRef = useRef<HTMLDivElement | null>(null);
  const dndSensors = useMoteDndSensors();
  const [draggingBoardRecId, setDraggingBoardRecId] = useState<string | null>(null);
  const tableHScrollRef = useRef<HTMLDivElement | null>(null);
  const [hScrollShadow, setHScrollShadow] = useState<{ left: boolean; right: boolean }>({ left: false, right: false });

  const syncTableHScroll = useCallback(() => {
    const el = tableHScrollRef.current;
    if (!el) return;
    const left = el.scrollLeft > 2;
    const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 2;
    setHScrollShadow((prev) => (prev.left === left && prev.right === right ? prev : { left, right }));
  }, []);

  useEffect(() => {
    syncTableHScroll();
    window.addEventListener('resize', syncTableHScroll);
    return () => window.removeEventListener('resize', syncTableHScroll);
  }, [syncTableHScroll]);

  const collection = workspace?.databases.find((d) => d.id === collectionId && !d.deleted_at) ?? null;
  const props = useMemo(
    () => (workspace?.properties || []).filter((p) => !p.deleted_at && p.database_id === collectionId),
    [collectionId, workspace?.properties],
  );
  const views = useMemo(
    () =>
      (workspace?.views || [])
        .filter((v) => !v.deleted_at && v.database_id === collectionId)
        .sort((a, b) => (a.sort_order || '').localeCompare(b.sort_order || '') || a.created_at - b.created_at),
    [collectionId, workspace?.views],
  );
  const rawRecords = useMemo(
    () => (workspace?.notes || []).filter((n) => !n.deleted_at && n.database_id === collectionId),
    [collectionId, workspace?.notes],
  );
  const activeFolders = useMemo(
    () => (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden),
    [workspace?.folders],
  );

  // Collection Templates (Frame-0 warm cache + skip redundant listCollectionTemplates when unchanged)
  const apiBase = api.getBaseUrl();
  const tplCacheKey = `${apiBase}::${collectionId}`;
  const wsTemplates = useMemo(
    () => (workspace?.templates || []).filter((t) => !t.deleted_at && t.database_id === collectionId),
    [collectionId, workspace?.templates],
  );
  const wsTemplatesSig = useMemo(
    () => wsTemplates.map((t) => `${t.id}:${t.updated_at}:${t.is_default ? 1 : 0}`).join('|'),
    [wsTemplates],
  );

  const [templates, setTemplates] = useState<Template[]>(
    () => warmCollectionTemplatesCache.get(tplCacheKey)?.templates ?? wsTemplates,
  );
  const reloadTemplates = useCallback(async () => {
    try {
      const res = await api.listCollectionTemplates(collectionId);
      const next = res.templates || [];
      warmCollectionTemplatesCache.set(tplCacheKey, { sig: wsTemplatesSig, templates: next });
      setTemplates(next);
    } catch {
      setTemplates(wsTemplates);
    }
  }, [api, collectionId, tplCacheKey, wsTemplates, wsTemplatesSig]);

  useEffect(() => {
    const cached = warmCollectionTemplatesCache.get(tplCacheKey);
    if (cached && cached.sig === wsTemplatesSig) {
      setTemplates(cached.templates);
      return;
    }
    void reloadTemplates();
  }, [reloadTemplates, tplCacheKey, wsTemplatesSig]);

  const propValueMap = useMemo(() => {
    const m = new Map<string, Map<string, unknown>>();
    for (const pv of workspace?.property_values || []) {
      if (pv.deleted_at) continue;
      let inner = m.get(pv.note_id);
      if (!inner) {
        inner = new Map();
        m.set(pv.note_id, inner);
      }
      inner.set(pv.property_id, unwrapPropValue(pv.value_json));
    }
    return m;
  }, [workspace?.property_values]);

  // Active Saved View selection
  const [activeViewId, setActiveViewId] = useState<string>(() => views[0]?.id || '');
  useEffect(() => {
    if (views.length > 0 && !views.some((v) => v.id === activeViewId)) {
      setActiveViewId(views[0].id);
    }
  }, [activeViewId, views]);

  const activeView = views.find((v) => v.id === activeViewId) ?? views[0] ?? null;
  const activeViewType: CollectionViewDef['view_type'] = activeView?.view_type || 'table';

  // Gliding active-tab indicator for Saved Views strip (unscaled layout coords + 0pt reflow)
  const {
    containerRef: viewTabBarRef,
    registerItem: registerViewTabBtn,
    indicator: viewTabIndicator,
  } = useGlidingIndicator<string>(activeView?.id, [views], collectionId);

  const filterConfig = useMemo(() => parseViewFilterConfig(activeView), [activeView]);
  const sortRules = useMemo(() => parseViewSortRules(activeView), [activeView]);
  const visConfig = useMemo(() => parseVisiblePropsConfig(activeView, props), [activeView, props]);

  // Ordered visible properties in current view
  const orderedVisibleProps = useMemo(() => {
    const hiddenSet = new Set(visConfig.hidden);
    const byId = new Map(props.map((p) => [p.id, p]));
    const list: PropertyDefinition[] = [];
    for (const id of visConfig.order) {
      if (!hiddenSet.has(id) && byId.has(id)) list.push(byId.get(id)!);
    }
    for (const p of props) {
      if (!hiddenSet.has(p.id) && !list.some((x) => x.id === p.id)) list.push(p);
    }
    return list;
  }, [props, visConfig]);

  // Local UI state
  const [search, setSearch] = useState('');
  const [sidePeekNoteId, setSidePeekNoteId] = useState<string | null>(initialRecordId ?? null);
  const lastSidePeekNoteIdRef = useRef<string | null>(sidePeekNoteId);
  if (sidePeekNoteId) lastSidePeekNoteIdRef.current = sidePeekNoteId;
  const sidePeekPresence = useAnimatedPresence(Boolean(sidePeekNoteId), 200);
  const renderedSidePeekNoteId = sidePeekNoteId ?? lastSidePeekNoteIdRef.current;
  const [editingTitle, setEditingTitle] = useState(false);
  const [colNameDraft, setColNameDraft] = useState(collection?.name || '');
  const [colMenuOpen, setColMenuOpen] = useState(false);
  const [colMoveOpen, setColMoveOpen] = useState(false);
  const [addViewAnchor, setAddViewAnchor] = useState<DOMRect | null>(null);
  const [viewOptsState, setViewOptsState] = useState<{ id: string; rect: DOMRect } | null>(null);
  const [filterOpen, setFilterOpen] = useState(false);
  const [sortOpen, setSortOpen] = useState(false);
  const [propsPopOpen, setPropsPopOpen] = useState(false);
  const [addingProp, setAddingProp] = useState(false);
  const [newPropName, setNewPropName] = useState('');
  const [newPropType, setNewPropType] = useState<PropertyDefinition['type']>('select');
  const [editingProp, setEditingProp] = useState<PropertyDefinition | null>(null);
  const [headerMenuPropId, setHeaderMenuPropId] = useState<string | null>(null);
  const [editingRowTitleId, setEditingRowTitleId] = useState<string | null>(null);
  const [editingRowTitleDraft, setEditingRowTitleDraft] = useState('');
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const lastCheckedIdxRef = useRef<number | null>(null);
  const [templateEditor, setTemplateEditor] = useState<{ open: boolean; tpl: Template | null }>({ open: false, tpl: null });
  const [addingGroupName, setAddingGroupName] = useState('');
  const [addingGroupOpen, setAddingGroupOpen] = useState(false);
  const [boardColMenuId, setBoardColMenuId] = useState<string | null>(null);
  const [renamingGroupOpt, setRenamingGroupOpt] = useState<{ id: string; label: string } | null>(null);
  const [calMonthOffset, setCalMonthOffset] = useState(0);
  const [memBusy, setMemBusy] = useState<null | 'verify' | 'import' | 'export'>(null);
  const colMenuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    setColNameDraft(collection?.name || '');
  }, [collection?.name]);

  // Dismiss collection overflow menu & clear selection on Esc
  useEffect(() => {
    const onDown = (e: MouseEvent) => {
      if (colMenuOpen && colMenuRef.current && !colMenuRef.current.contains(e.target as Node)) {
        setColMenuOpen(false);
        setColMoveOpen(false);
      }
      if (headerMenuPropId) setHeaderMenuPropId(null);
      if (boardColMenuId) setBoardColMenuId(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (colMenuOpen) {
          setColMenuOpen(false);
          setColMoveOpen(false);
        } else if (selectedIds.size > 0 && !sidePeekNoteId) {
          setSelectedIds(new Set());
        }
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [boardColMenuId, colMenuOpen, headerMenuPropId, selectedIds.size, sidePeekNoteId]);

  const getCell = useCallback(
    (noteId: string, propId: string): unknown => propValueMap.get(noteId)?.get(propId) ?? null,
    [propValueMap],
  );

  // Filtered & sorted records
  const records = useMemo(() => {
    const filtered = applyViewFilters(rawRecords, filterConfig, props, getCell, search);
    return applyViewSorts(filtered, sortRules, props, getCell);
  }, [filterConfig, getCell, props, rawRecords, search, sortRules]);

  const tableVirtual = useVirtualRows(records.length, TABLE_ROW_HEIGHT, 4);
  const listVirtual = useVirtualRows(records.length, LIST_ROW_HEIGHT, 4);

  // Dynamic column widths (persisted in visible_props_json.columnWidths, 1:1 backup/mygo-0.1.1 defaults)
  const [draftColWidths, setDraftColWidths] = useState<Record<string, number>>({});
  const defaultPropWidth = (p: PropertyDefinition) => {
    if (p.type === 'multi_select') return 164;
    if (p.type === 'checkbox') return 108;
    if (p.type === 'created_time' || p.type === 'updated_time') return 132;
    return 144;
  };
  const getColWidth = (key: string, fallback: number) => draftColWidths[key] ?? visConfig.columnWidths[key] ?? fallback;

  const tableGridCols = useMemo(() => {
    const titleW = getColWidth(SYS_PROP_TITLE, 276);
    const propCols = orderedVisibleProps.map((p) => `${getColWidth(p.id, defaultPropWidth(p))}px`).join(' ');
    const tagsW = getColWidth(SYS_PROP_TAGS, 164);
    return `32px ${titleW}px ${propCols}${propCols ? ' ' : ''}${tagsW}px minmax(44px, 1fr)`;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draftColWidths, orderedVisibleProps, visConfig.columnWidths]);

  const tableMinWidth = useMemo(() => {
    let w = 32 + getColWidth(SYS_PROP_TITLE, 276) + getColWidth(SYS_PROP_TAGS, 164) + 44;
    for (const p of orderedVisibleProps) w += getColWidth(p.id, defaultPropWidth(p));
    return w;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draftColWidths, orderedVisibleProps, visConfig.columnWidths]);

  // Ancestor folder chain for breadcrumb trail
  const parentFolderChain = useMemo(
    () => buildFolderChain(collection?.folder_id, workspace?.folders),
    [collection?.folder_id, workspace?.folders],
  );

  // View persistence helpers
  const persistViewPatch = async (
    patch: {
      name?: string;
      view_type?: CollectionViewDef['view_type'];
      filter_json?: ViewFilterConfig;
      sort_json?: ViewSortRule[];
      visible_props_json?: VisiblePropsConfig;
    },
    targetViewId = activeView?.id,
  ) => {
    if (!targetViewId) return;
    try {
      await api.updateCollectionView(collectionId, targetViewId, {
        name: patch.name,
        view_type: patch.view_type,
        filter_json: patch.filter_json as unknown as Record<string, unknown> | undefined,
        sort_json: patch.sort_json as unknown[] | undefined,
        visible_props_json: patch.visible_props_json as unknown as Record<string, unknown> | undefined,
      });
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Update view failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const startColumnResize = (e: React.MouseEvent, colKey: string, initialWidth: number) => {
    e.preventDefault();
    e.stopPropagation();
    const startX = e.clientX;
    let finalWidth = initialWidth;
    let rafId: number | null = null;
    document.body.classList.add('mote-resizing-col');

    const onMove = (ev: MouseEvent) => {
      finalWidth = Math.max(88, Math.min(520, Math.round(initialWidth + (ev.clientX - startX))));
      if (rafId !== null) return;
      rafId = requestAnimationFrame(() => {
        rafId = null;
        setDraftColWidths((prev) => (prev[colKey] === finalWidth ? prev : { ...prev, [colKey]: finalWidth }));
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
      const nextWidths = { ...visConfig.columnWidths, [colKey]: finalWidth };
      setDraftColWidths((prev) => {
        const copy = { ...prev };
        delete copy[colKey];
        return copy;
      });
      void persistViewPatch({ visible_props_json: { ...visConfig, columnWidths: nextWidths } });
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  if (!collection) {
    return (
      <div className="flex h-full items-center justify-center p-6 text-sm text-[var(--mote-muted)]">
        Collection not found.
      </div>
    );
  }

  // Record & property mutations
  const handleCellUpdate = async (noteId: string, prop: PropertyDefinition, val: unknown) => {
    try {
      if (val === null || val === '') {
        await api.deleteNotePropertyValue(noteId, prop.id);
      } else {
        await api.setNotePropertyValue(noteId, prop.id, prop.type, val);
      }
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Update cell failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleCreateOptionInline = async (prop: PropertyDefinition, label: string): Promise<SelectOption | null> => {
    try {
      const cfg = parsePropertyConfig(prop.config_json);
      const created: SelectOption = {
        id: `opt_${Date.now().toString(36)}_${label.toLowerCase().replace(/\W+/g, '_').slice(0, 14)}`,
        label,
        color: SEMANTIC_COLORS[cfg.options.length % SEMANTIC_COLORS.length].id,
        group: prop.type === 'status' ? 'in_progress' : undefined,
      };
      const nextCfg = buildPropertyConfigObject(cfg.raw, { options: [...cfg.options, created] });
      await api.updateCollectionProperty(collectionId, prop.id, { config_json: nextCfg });
      await refreshWorkspace();
      return created;
    } catch (err) {
      pushToast({ kind: 'error', message: `Create option failed: ${err instanceof Error ? err.message : String(err)}` });
      return null;
    }
  };

  const handleCreateRecord = async (extraProps?: Record<string, unknown>, tpl?: Template | null) => {
    try {
      const inherited = deriveInitialPropsFromFilters(filterConfig, props);
      const mergedProps = { ...inherited, ...(extraProps || {}) };
      const defaultTpl = tpl !== undefined ? tpl : templates.find((t) => t.is_default) ?? null;

      let created;
      if (defaultTpl) {
        created = await api.instantiateCollectionTemplate(collectionId, defaultTpl.id, {
          properties: Object.keys(mergedProps).length ? mergedProps : undefined,
        });
      } else {
        created = await api.createCollectionRecord(collectionId, {
          title: 'Untitled',
          properties: Object.keys(mergedProps).length ? mergedProps : undefined,
        });
      }
      await refreshWorkspace();
      setSidePeekNoteId(created.id);
    } catch (err) {
      pushToast({ kind: 'error', message: `Create record failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleDeleteRecords = async (recs: NoteSummary[]) => {
    if (recs.length === 0) return;
    try {
      await Promise.all(recs.map((r) => api.deleteNote(r.id)));
      setSelectedIds(new Set());
      if (sidePeekNoteId && recs.some((r) => r.id === sidePeekNoteId)) setSidePeekNoteId(null);
      await refreshWorkspace();
      pushToast({
        kind: 'undo',
        message: recs.length === 1 ? `Moved "${recs[0].title || 'Untitled'}" to Trash` : `Moved ${recs.length} records to Trash`,
        onUndo: async () => {
          await Promise.all(recs.map((r) => api.restoreNote(r.id)));
          await refreshWorkspace();
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleBatchDuplicate = async () => {
    const targets = records.filter((r) => selectedIds.has(r.id));
    if (targets.length === 0) return;
    try {
      for (const r of targets) {
        const propsObj: Record<string, unknown> = {};
        for (const p of props) {
          if (p.type === 'created_time' || p.type === 'updated_time') continue;
          const v = getCell(r.id, p.id);
          if (v !== null && v !== '') propsObj[p.name] = v;
        }
        await api.createCollectionRecord(collectionId, {
          title: `${r.title || 'Untitled'} (Copy)`,
          properties: propsObj,
          tags: r.tags,
        });
      }
      setSelectedIds(new Set());
      await refreshWorkspace();
      pushToast({ kind: 'success', message: `Duplicated ${targets.length} record${targets.length === 1 ? '' : 's'}` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Duplicate failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleAddProperty = async (customName?: string, customType?: PropertyDefinition['type']) => {
    const name = (customName ?? newPropName).trim();
    const type = customType ?? newPropType;
    if (!name) return null;
    try {
      const cfg = defaultConfigForType(type);
      const created = await api.createCollectionProperty(collectionId, {
        name,
        type,
        config_json: JSON.stringify(cfg),
      });
      setNewPropName('');
      setAddingProp(false);
      await refreshWorkspace();
      return created;
    } catch (err) {
      pushToast({ kind: 'error', message: `Add property failed: ${err instanceof Error ? err.message : String(err)}` });
      return null;
    }
  };

  const handleSaveCollectionName = async () => {
    setEditingTitle(false);
    const trimmed = colNameDraft.trim();
    if (!trimmed || trimmed === collection.name) {
      setColNameDraft(collection.name);
      return;
    }
    try {
      await api.updateCollection(collectionId, { name: trimmed });
      await refreshWorkspace();
    } catch (err) {
      setColNameDraft(collection.name);
      pushToast({ kind: 'error', message: `Rename failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const toggleRowCheck = (idx: number, recId: string, shiftKey: boolean) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (shiftKey && lastCheckedIdxRef.current !== null) {
        const start = Math.min(lastCheckedIdxRef.current, idx);
        const end = Math.max(lastCheckedIdxRef.current, idx);
        for (let i = start; i <= end; i++) {
          if (records[i]) next.add(records[i].id);
        }
      } else if (next.has(recId)) {
        next.delete(recId);
      } else {
        next.add(recId);
      }
      lastCheckedIdxRef.current = idx;
      return next;
    });
  };

  // Board grouping property (persisted in filter_json.groupBy)
  const groupableProps = props.filter((p) => p.type === 'status' || p.type === 'select');
  const groupProp =
    (filterConfig.groupBy ? groupableProps.find((p) => p.id === filterConfig.groupBy) : null) ??
    groupableProps[0] ??
    null;

  // Calendar date property (persisted in filter_json.dateProp)
  const dateProps = props.filter((p) => p.type === 'date');
  const dateProp =
    (filterConfig.dateProp ? dateProps.find((p) => p.id === filterConfig.dateProp) : null) ??
    dateProps[0] ??
    null;

  // Calendar month grid (including adjacent-month leading/trailing days)
  const calBase = new Date();
  calBase.setDate(1);
  calBase.setMonth(calBase.getMonth() + calMonthOffset);
  const calYear = calBase.getFullYear();
  const calMonth = calBase.getMonth();
  const firstDow = new Date(calYear, calMonth, 1).getDay();
  const daysInMonth = new Date(calYear, calMonth + 1, 0).getDate();
  const totalSlots = Math.ceil((firstDow + daysInMonth) / 7) * 7;
  const pad = (n: number) => String(n).padStart(2, '0');
  const todayObj = new Date();
  const todayIso = `${todayObj.getFullYear()}-${pad(todayObj.getMonth() + 1)}-${pad(todayObj.getDate())}`;

  const calGridDays = Array.from({ length: totalSlots }, (_, idx) => {
    const d = new Date(calYear, calMonth, idx - firstDow + 1);
    const iso = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
    return {
      day: d.getDate(),
      iso,
      inCurrentMonth: d.getMonth() === calMonth,
      isToday: iso === todayIso,
    };
  });

  const fieldLabel = (fieldId: string) => {
    const norm = normalizeSystemPropId(fieldId);
    if (norm === SYS_PROP_TITLE) return 'Title';
    if (norm === SYS_PROP_TAGS) return '#Tags';
    if (norm === SYS_PROP_CREATED) return 'Created';
    if (norm === SYS_PROP_EDITED) return 'Last edited';
    return props.find((p) => p.id === norm)?.name || fieldId;
  };

  const isSystemMemory = collectionId === SYS_COLLECTION_MEMORY_ID;

  const needsReviewMemoryIds = useMemo(() => {
    if (!isSystemMemory) return [] as string[];
    return rawRecords
      .filter((r) => String(getCell(r.id, SYS_MEMORY_PROP_STATUS_ID) || '') === 'needs_review')
      .map((r) => r.id);
  }, [getCell, isSystemMemory, rawRecords]);

  const handleVerifyAllMemories = async () => {
    if (!needsReviewMemoryIds.length || memBusy) return;
    setMemBusy('verify');
    try {
      await Promise.all(needsReviewMemoryIds.map((id) => api.verifyMemory(id)));
      await refreshWorkspace();
      pushToast({
        kind: 'success',
        message: `Verified ${needsReviewMemoryIds.length} ${needsReviewMemoryIds.length === 1 ? 'memory' : 'memories'}`,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Verify failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setMemBusy(null);
    }
  };

  const handleImportAgentMemories = async () => {
    if (memBusy) return;
    setMemBusy('import');
    try {
      const res = await api.importExternalMemories({});
      await refreshWorkspace();
      const summary = [
        res.imported > 0 ? `${res.imported} imported` : null,
        res.updated > 0 ? `${res.updated} updated` : null,
        res.skipped > 0 ? `${res.skipped} unchanged` : null,
      ]
        .filter(Boolean)
        .join(', ');
      pushToast({ kind: 'success', message: summary ? `Agent memories: ${summary}` : 'No external agent memories found' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Import failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setMemBusy(null);
    }
  };

  const handleSyncAgentMemories = async () => {
    if (memBusy) return;
    setMemBusy('export');
    try {
      const res = await api.exportMemories({});
      const updated = (res.results || []).filter((r) => r.status === 'updated').length;
      const upToDate = (res.results || []).filter((r) => r.status === 'up_to_date').length;
      pushToast({
        kind: 'success',
        message: updated > 0 ? `Synced memories to ${updated} agent target(s)` : upToDate > 0 ? 'All agent memory files are up to date' : 'Memory sync complete',
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Sync failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setMemBusy(null);
    }
  };

  const renderCollectionMenuItems = () => (
    <>
      {!isSystemMemory && (
        <>
          <button
            type="button"
            onClick={() => setColMoveOpen((v) => !v)}
            className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <span className="inline-flex items-center gap-2">
              <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to Folder…
            </span>
            <span className="text-[10px]">{colMoveOpen ? '▾' : '▸'}</span>
          </button>
          {colMoveOpen && (
            <div className="my-0.5 ml-4 max-h-32 space-y-0.5 overflow-y-auto border-l border-[var(--mote-border)] pl-2">
              <button
                type="button"
                onClick={async () => {
                  try {
                    await api.updateCollection(collectionId, { folder_id: null });
                    await refreshWorkspace();
                    setColMenuOpen(false);
                  } catch (err) {
                    pushToast({ kind: 'error', message: `Move failed: ${err instanceof Error ? err.message : String(err)}` });
                  }
                }}
                className="block w-full truncate rounded px-2 py-1 text-left text-[11px] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
              >
                Workspace Root
              </button>
              {activeFolders.map((f) => (
                <button
                  key={f.id}
                  type="button"
                  onClick={async () => {
                    try {
                      await api.updateCollection(collectionId, { folder_id: f.id });
                      await refreshWorkspace();
                      setColMenuOpen(false);
                    } catch (err) {
                      pushToast({ kind: 'error', message: `Move failed: ${err instanceof Error ? err.message : String(err)}` });
                    }
                  }}
                  className="block w-full truncate rounded px-2 py-1 text-left text-[11px] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  {f.name}
                </button>
              ))}
            </div>
          )}
        </>
      )}
      <button
        type="button"
        onClick={() => {
          setColMenuOpen(false);
          void navigator.clipboard
            .writeText(`mote://collection/${collectionId}`)
            .then(() => pushToast({ kind: 'success', message: 'Link copied' }))
            .catch(() => pushToast({ kind: 'error', message: 'Could not copy link to clipboard' }));
        }}
        className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
      >
        <Link2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Copy Deep Link
      </button>
      {!isSystemMemory && (
        <>
          <button
            type="button"
            onClick={async () => {
              const nextHidden = !collection.hidden_at;
              setColMenuOpen(false);
              try {
                await api.updateCollection(collectionId, { hidden: nextHidden });
                await refreshWorkspace();
                if (nextHidden) navigate({ kind: 'home' });
                pushToast({
                  kind: 'undo',
                  message: nextHidden ? 'Moved Collection to Hidden Space' : 'Restored Collection from Hidden Space',
                  onUndo: async () => {
                    await api.updateCollection(collectionId, { hidden: !nextHidden });
                    await refreshWorkspace();
                  },
                });
              } catch (err) {
                pushToast({ kind: 'error', message: `Update failed: ${err instanceof Error ? err.message : String(err)}` });
              }
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <EyeOff className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            {collection.hidden_at ? 'Unhide Collection' : 'Move to Hidden Space'}
          </button>
          <div className="my-1 border-t border-[var(--mote-border)]" />
          <button
            type="button"
            onClick={async () => {
              setColMenuOpen(false);
              try {
                await api.deleteCollection(collectionId);
                await refreshWorkspace();
                navigate({ kind: 'home' });
                pushToast({
                  kind: 'undo',
                  message: `Moved "${collection.name}" to Trash`,
                  onUndo: async () => {
                    await api.restoreCollection(collectionId);
                    await refreshWorkspace();
                    navigate({ kind: 'collection', collectionId });
                  },
                });
              } catch (err) {
                pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
              }
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
          >
            <Trash2 className="h-3.5 w-3.5" /> Move to Trash
          </button>
        </>
      )}
    </>
  );

  return (
    <div className={`relative flex min-h-0 flex-1 overflow-hidden ${embedded ? 'rounded-[22px] border border-[var(--mote-border)] bg-[var(--mote-card)]' : 'h-full'}`}>
      <div className={`flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden ${embedded ? 'p-3' : useGlobalTopbar ? 'px-[36px] pt-[78px]' : 'px-8 pt-5'}`}>
        {/* Clean Borderless 28px Bold Collection Title (1:1 main — no icon square, no description clutter) */}
        <div className={`flex shrink-0 items-center justify-between gap-3 ${embedded ? 'mb-2' : 'mb-3'}`}>
          <div className="flex min-w-0 items-center gap-2">
            {embedded && <Layers className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" />}
            <div className="min-w-0">
              {editingTitle && !embedded && !isSystemMemory ? (
                <input
                  autoFocus
                  value={colNameDraft}
                  onChange={(e) => setColNameDraft(e.target.value)}
                  onBlur={() => void handleSaveCollectionName()}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void handleSaveCollectionName();
                    } else if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      setColNameDraft(collection.name);
                      setEditingTitle(false);
                    }
                  }}
                  className="mote-inline-input -mx-2 rounded-[10px] px-2 text-[28px] font-bold leading-tight tracking-tight text-[var(--mote-fg)]"
                />
              ) : (
                <h1
                  onClick={() => !embedded && !isSystemMemory && setEditingTitle(true)}
                  title={embedded || isSystemMemory ? collection.name : 'Click to rename Collection'}
                  className={`truncate font-bold tracking-tight text-[var(--mote-fg)] ${
                    embedded ? 'text-sm' : isSystemMemory ? 'text-[28px] leading-tight' : 'cursor-text text-[28px] leading-tight hover:opacity-85'
                  }`}
                >
                  {collection.name}
                </h1>
              )}
            </div>
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            {isSystemMemory && !embedded && (
              <>
                {needsReviewMemoryIds.length > 0 && (
                  <button
                    type="button"
                    data-testid="memory-verify-all-btn"
                    disabled={memBusy !== null}
                    onClick={() => void handleVerifyAllMemories()}
                    title="Mark all needs-review memories as verified Active"
                    className="mote-glass-accent inline-flex h-[30px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium hover:opacity-92 disabled:opacity-45 cursor-pointer"
                  >
                    <Check className="h-3.5 w-3.5" />
                    <span>{memBusy === 'verify' ? 'Verifying…' : `Verify (${needsReviewMemoryIds.length})`}</span>
                  </button>
                )}
                <button
                  type="button"
                  data-testid="memory-import-btn"
                  disabled={memBusy !== null}
                  onClick={() => void handleImportAgentMemories()}
                  title="Import memories from Claude, Cursor, Codex & Antigravity"
                  className="mote-glass-pill inline-flex h-[30px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-white/80 disabled:opacity-45 dark:hover:bg-white/15 cursor-pointer"
                >
                  <Download className="h-3.5 w-3.5" />
                  <span>{memBusy === 'import' ? 'Importing…' : 'Import'}</span>
                </button>
                <button
                  type="button"
                  data-testid="memory-sync-btn"
                  disabled={memBusy !== null}
                  onClick={() => void handleSyncAgentMemories()}
                  title="Sync active memories to external agent instruction files"
                  className="mote-glass-pill inline-flex h-[30px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-white/80 disabled:opacity-45 dark:hover:bg-white/15 cursor-pointer"
                >
                  <RefreshCw className={`h-3.5 w-3.5 ${memBusy === 'export' ? 'animate-spin text-[var(--mote-accent)]' : ''}`} />
                  <span>{memBusy === 'export' ? 'Syncing…' : 'Sync to Agents'}</span>
                </button>
              </>
            )}
            {embedded && (
              <button
                type="button"
                onClick={() => navigate({ kind: 'collection', collectionId })}
                className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
              >
                Open full <ExternalLink className="h-3 w-3" />
              </button>
            )}
            {!embedded && !useGlobalTopbar && (
              <div ref={colMenuRef} className="relative">
                <button
                  type="button"
                  aria-label="Collection actions"
                  onClick={() => setColMenuOpen((v) => !v)}
                  className="rounded-lg p-1.5 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <MoreHorizontal className="h-4 w-4" />
                </button>
                {colMenuOpen && (
                  <div className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-1 w-52 rounded-[16px] p-1.5 text-xs">
                    {renderCollectionMenuItems()}
                  </div>
                )}
              </div>
            )}
          </div>
        </div>

        {/* Unified Floating Liquid Glass Capsule Context for Primary Non-Split Collection (1:1 backup/mygo-0.1.1) */}
        <TopbarLeft enabled={useGlobalTopbar && !embedded}>
          <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] max-w-full min-w-0 items-center gap-1 rounded-full px-[12px] text-[12.5px] text-[var(--mote-muted)]">
            <button
              type="button"
              onClick={() => navigate({ kind: 'home' })}
              className="shrink-0 rounded-full px-1 py-0.5 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              Workspace
            </button>
            {parentFolderChain.map((f) => (
              <React.Fragment key={f.id}>
                <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
                <button
                  type="button"
                  onClick={() => navigate({ kind: 'home', folderId: f.id })}
                  className="max-w-[140px] truncate rounded-full px-1 py-0.5 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  {f.name}
                </button>
              </React.Fragment>
            ))}
            <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
            {isSystemMemory ? (
              <Brain className="ml-0.5 h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-accent)]" />
            ) : (
              <Layers className="ml-0.5 h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-accent)]" />
            )}
            <span className="truncate font-semibold text-[var(--mote-fg)]">{collection.name}</span>
          </div>
        </TopbarLeft>
        <TopbarRight enabled={useGlobalTopbar && !embedded}>
          <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-[4px] rounded-full px-[4px] text-[var(--mote-fg)]">
            {prefs.sidebar_collapsed && (
              <>
                <div ref={quickCreateRef} className="relative">
                  <button
                    type="button"
                    title="Create"
                    onClick={() => setQuickCreateOpen((v) => !v)}
                    className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                  >
                    <Plus className="h-[15px] w-[15px]" />
                  </button>
                  {quickCreateOpen && <QuickCreateMenu onClose={() => setQuickCreateOpen(false)} />}
                </div>
                <button
                  type="button"
                  title="Search"
                  onClick={() => setCommandPaletteOpen(true)}
                  className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <Search className="h-[14.5px] w-[14.5px]" />
                </button>
              </>
            )}
            <button
              type="button"
              title="Toggle Split View"
              onClick={toggleSplit}
              className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
                splitRoute ? 'text-[var(--mote-accent)]' : ''
              }`}
            >
              <Columns2 className="h-[15px] w-[15px]" />
            </button>
            <div ref={colMenuRef} className="relative">
              <button
                type="button"
                aria-label="Collection actions"
                onClick={() => setColMenuOpen((v) => !v)}
                className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <MoreHorizontal className="h-4 w-4" />
              </button>
            {colMenuOpen && (
              <div className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-1.5 w-52 rounded-[16px] p-1.5 text-xs">
                {renderCollectionMenuItems()}
              </div>
            )}
            </div>
          </div>
        </TopbarRight>

        {/* Saved Views Tab Strip + Action Toolbar (flush against table header — 1:1 backup/mygo-0.1.1) */}
        <div className="mb-0 flex shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-[var(--mote-border)] pb-[6px]">
          {/* Saved Views Tabs with gliding active pill & 0pt reserved chevron */}
          <div ref={viewTabBarRef} className="relative -my-[4px] flex min-w-0 items-center gap-1 overflow-x-auto px-[2px] py-[4px]">
            {viewTabIndicator && (
              <span
                aria-hidden="true"
                style={{
                  width: `${viewTabIndicator.width}px`,
                  transform: `translate3d(${viewTabIndicator.left}px, 0, 0)`,
                  transition: viewTabIndicator.animate
                    ? 'transform var(--mote-dur-normal) var(--mote-ease-spring), width var(--mote-dur-normal) var(--mote-ease-spring)'
                    : 'none',
                }}
                className="mote-nav-row mote-nav-row-active pointer-events-none absolute top-[4px] left-0 z-0 h-[28px] rounded-[14px]"
              />
            )}
            {views.map((v, vIdx) => {
              const Icon = viewIcon(v.view_type);
              const isActive = activeView?.id === v.id;
              const isOptsOpen = viewOptsState?.id === v.id;
              return (
                <div key={v.id} className="relative z-10 shrink-0">
                  <button
                    ref={registerViewTabBtn(v.id)}
                    type="button"
                    data-active-view-tab={isActive ? 'true' : undefined}
                    onMouseDown={(e) => e.stopPropagation()}
                    onClick={(e) => {
                      if (isActive) {
                        const rect = e.currentTarget.getBoundingClientRect();
                        setViewOptsState((cur) => (cur?.id === v.id ? null : { id: v.id, rect }));
                      } else {
                        setActiveViewId(v.id);
                        setViewOptsState(null);
                      }
                    }}
                    className={`group/tab inline-flex h-[28px] items-center gap-1.5 rounded-[14px] pr-[7px] pl-[10px] text-[12px] font-medium whitespace-nowrap cursor-pointer ${
                      isActive
                        ? `${!viewTabIndicator ? 'mote-nav-row mote-nav-row-active' : ''} text-[var(--mote-fg)]`
                        : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
                    }`}
                  >
                    <Icon className="h-3.5 w-3.5 shrink-0" />
                    <span>{v.name}</span>
                    <ChevronDown
                      className={`h-[11px] w-[11px] shrink-0 transition-[opacity,rotate] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-spring)] ${
                        isActive
                          ? `${isOptsOpen ? 'rotate-180 opacity-90' : 'opacity-45 group-hover/tab:opacity-85'}`
                          : 'opacity-0'
                      }`}
                    />
                  </button>

                  {viewOptsState?.id === v.id && (
                    <ViewOptionsPopover
                      anchorRect={viewOptsState.rect}
                      view={v}
                      viewIndex={vIdx}
                      viewCount={views.length}
                      groupableProps={groupableProps}
                      filterConfig={filterConfig}
                      onRename={(name) => void persistViewPatch({ name }, v.id)}
                      onChangeLayout={(vt) => void persistViewPatch({ view_type: vt }, v.id)}
                      onChangeGroupBy={(propId) => void persistViewPatch({ filter_json: { ...filterConfig, groupBy: propId } }, v.id)}
                      onToggleHideEmpty={() =>
                        void persistViewPatch({ filter_json: { ...filterConfig, hideEmptyGroups: !filterConfig.hideEmptyGroups } }, v.id)
                      }
                      onDuplicate={async () => {
                        try {
                          const dup = await api.duplicateCollectionView(collectionId, v.id);
                          await refreshWorkspace();
                          setActiveViewId(dup.id);
                        } catch (err) {
                          pushToast({ kind: 'error', message: `Duplicate view failed: ${err instanceof Error ? err.message : String(err)}` });
                        }
                      }}
                      onMove={async (delta) => {
                        const target = vIdx + delta;
                        if (target < 0 || target >= views.length) return;
                        const ids = views.map((x) => x.id);
                        const [m] = ids.splice(vIdx, 1);
                        ids.splice(target, 0, m);
                        await api.reorderCollectionViews(collectionId, ids);
                        await refreshWorkspace();
                      }}
                      onDelete={async () => {
                        const snap = { ...v };
                        try {
                          await api.deleteCollectionView(collectionId, v.id);
                          await refreshWorkspace();
                          pushToast({
                            kind: 'undo',
                            message: `Deleted view "${snap.name}"`,
                            onUndo: async () => {
                              const recreated = await api.createCollectionView(collectionId, {
                                name: snap.name,
                                view_type: snap.view_type,
                                filter_json: snap.filter_json || '{}',
                                sort_json: snap.sort_json || '[]',
                                visible_props_json: snap.visible_props_json || '{}',
                              });
                              await refreshWorkspace();
                              setActiveViewId(recreated.id);
                            },
                          });
                        } catch (err) {
                          pushToast({ kind: 'error', message: `Delete view failed: ${err instanceof Error ? err.message : String(err)}` });
                        }
                      }}
                      onClose={() => setViewOptsState(null)}
                    />
                  )}
                </div>
              );
            })}

            {/* Icon-only 28×28 + Add View button */}
            <div className="relative shrink-0">
              <button
                type="button"
                title="Add saved view"
                aria-label="Add saved view"
                onMouseDown={(e) => e.stopPropagation()}
                onClick={(e) => {
                  const rect = e.currentTarget.getBoundingClientRect();
                  setAddViewAnchor((cur) => (cur ? null : rect));
                }}
                className="inline-flex h-[28px] w-[28px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Plus className="h-3.5 w-3.5" />
              </button>
              {addViewAnchor && (
                <AddViewPopover
                  anchorRect={addViewAnchor}
                  onCreate={async (name, type) => {
                    try {
                      const created = await api.createCollectionView(collectionId, { name, view_type: type });
                      await refreshWorkspace();
                      setActiveViewId(created.id);
                    } catch (err) {
                      pushToast({ kind: 'error', message: `Create view failed: ${err instanceof Error ? err.message : String(err)}` });
                    }
                  }}
                  onClose={() => setAddViewAnchor(null)}
                />
              )}
            </div>
          </div>

          {/* Right Toolbar Controls: Uniform 28px height across Search Pill, Filter/Sort/Properties, and +New ▾ */}
          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
            {/* Quick Search Frosted Liquid Glass Pill (156×28px) */}
            <div className="mote-glass-pill mote-glass-input flex h-[28px] w-[156px] items-center gap-1.5 rounded-full px-2.5">
              <Search className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
              <input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search…"
                className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/75"
              />
              {search && (
                <button type="button" onClick={() => setSearch('')} className="text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
                  <X className="h-3 w-3" />
                </button>
              )}
            </div>

            {/* Borderless Ghost Filter */}
            <div className="relative">
              <button
                type="button"
                onClick={() => {
                  setFilterOpen((v) => !v);
                  setSortOpen(false);
                  setPropsPopOpen(false);
                }}
                className={`inline-flex h-[28px] items-center gap-1 rounded-[8px] px-2 text-[12px] font-medium transition-colors cursor-pointer ${
                  filterConfig.rules.length > 0
                    ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                    : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
                }`}
              >
                <ListFilter className="h-[12.5px] w-[12.5px]" />
                <span>Filter{filterConfig.rules.length > 0 ? ` (${filterConfig.rules.length})` : ''}</span>
              </button>
              {filterOpen && (
                <FilterPopover
                  props={props}
                  config={filterConfig}
                  onChange={(next) => void persistViewPatch({ filter_json: next })}
                  onClose={() => setFilterOpen(false)}
                />
              )}
            </div>

            {/* Borderless Ghost Sort */}
            <div className="relative">
              <button
                type="button"
                onClick={() => {
                  setSortOpen((v) => !v);
                  setFilterOpen(false);
                  setPropsPopOpen(false);
                }}
                className={`inline-flex h-[28px] items-center gap-1 rounded-[8px] px-2 text-[12px] font-medium transition-colors cursor-pointer ${
                  sortRules.length > 0
                    ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                    : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
                }`}
              >
                <ArrowDownUp className="h-[12.5px] w-[12.5px]" />
                <span>Sort{sortRules.length > 0 ? ` (${sortRules.length})` : ''}</span>
              </button>
              {sortOpen && (
                <SortPopover
                  props={props}
                  sorts={sortRules}
                  onChange={(next) => void persistViewPatch({ sort_json: next })}
                  onClose={() => setSortOpen(false)}
                />
              )}
            </div>

            {/* Borderless Ghost Properties */}
            <div className="relative">
              <button
                type="button"
                onClick={() => {
                  setPropsPopOpen((v) => !v);
                  setFilterOpen(false);
                  setSortOpen(false);
                }}
                className="inline-flex h-[28px] items-center gap-1 rounded-[8px] px-2 text-[12px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <SlidersHorizontal className="h-[12.5px] w-[12.5px]" />
                {!embedded && <span>Properties</span>}
              </button>
              {propsPopOpen && (
                <PropertiesPopover
                  props={props}
                  config={visConfig}
                  onChange={(next) => void persistViewPatch({ visible_props_json: next })}
                  onEditProperty={(p) => setEditingProp(p)}
                  onAddProperty={() => setAddingProp(true)}
                  onClose={() => setPropsPopOpen(false)}
                />
              )}
            </div>

            {/* Split "+ New ▾" Button with Templates Dropdown */}
            <SplitNewRecordButton
              templates={templates}
              onNewDefault={() => void handleCreateRecord()}
              onInstantiateTemplate={(tpl) => void handleCreateRecord(undefined, tpl)}
              onCreateTemplate={() => setTemplateEditor({ open: true, tpl: null })}
              onEditTemplate={(tpl) => setTemplateEditor({ open: true, tpl })}
              onSetDefault={async (tpl) => {
                await api.setDefaultCollectionTemplate(collectionId, tpl.id);
                await reloadTemplates();
                pushToast({ kind: 'success', message: `Set "${tpl.name}" as default template` });
              }}
              onClearDefault={async () => {
                await api.clearDefaultCollectionTemplate(collectionId);
                await reloadTemplates();
                pushToast({ kind: 'success', message: 'Cleared default template' });
              }}
              onDuplicateTemplate={async (tpl) => {
                await api.duplicateCollectionTemplate(collectionId, tpl.id);
                await reloadTemplates();
                pushToast({ kind: 'success', message: `Duplicated "${tpl.name}"` });
              }}
              onDeleteTemplate={async (tpl) => {
                await api.deleteCollectionTemplate(collectionId, tpl.id);
                await reloadTemplates();
                pushToast({
                  kind: 'undo',
                  message: `Deleted template "${tpl.name}"`,
                  onUndo: async () => {
                    await api.createCollectionTemplate(collectionId, {
                      name: tpl.name,
                      title_pattern: tpl.title_pattern,
                      content_json: tpl.content_json,
                      tags: tpl.tags,
                      is_default: tpl.is_default,
                    });
                    await reloadTemplates();
                  },
                });
              }}
            />
          </div>
        </div>

        {/* Removable Filter & Sort Summary Chips (human-readable operators & option labels) */}
        {(filterConfig.rules.length > 0 || sortRules.length > 0) && (
          <div className="mb-2.5 flex shrink-0 flex-wrap items-center gap-1.5 text-[11px]">
            {filterConfig.rules.map((r) => {
              const propDef = props.find((p) => p.id === r.prop);
              const opLabel = formatFilterOperatorLabel(r.op, propDef);
              const valLabel = formatFilterValueLabel(r.value, propDef);
              return (
                <span
                  key={r.id}
                  className="inline-flex items-center gap-1 rounded-full border border-[var(--mote-accent)]/25 bg-[var(--mote-accent-soft)] px-2.5 py-0.5 text-[var(--mote-accent)]"
                >
                  <span className="font-medium">{fieldLabel(r.prop)}</span>
                  <span className="opacity-75">{opLabel}</span>
                  {valLabel && <span className="font-semibold">“{valLabel}”</span>}
                  <button
                    type="button"
                    aria-label={`Remove ${fieldLabel(r.prop)} filter`}
                    onClick={() =>
                      void persistViewPatch({
                        filter_json: { ...filterConfig, rules: filterConfig.rules.filter((x) => x.id !== r.id) },
                      })
                    }
                    className="ml-0.5 opacity-70 hover:opacity-100 cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </span>
              );
            })}
            {sortRules.map((s, idx) => (
              <span
                key={`${s.prop}-${idx}`}
                className="inline-flex items-center gap-1 rounded-full border border-[var(--mote-border-strong)] bg-[var(--mote-card)] px-2.5 py-0.5 text-[var(--mote-muted)]"
              >
                <ArrowDownUp className="h-3 w-3" />
                <span>
                  {fieldLabel(s.prop)} {s.dir === 'desc' ? '↓' : '↑'}
                </span>
                <button
                  type="button"
                  aria-label={`Remove ${fieldLabel(s.prop)} sort`}
                  onClick={() => void persistViewPatch({ sort_json: sortRules.filter((_, i) => i !== idx) })}
                  className="ml-0.5 opacity-70 hover:opacity-100 cursor-pointer"
                >
                  <X className="h-3 w-3" />
                </button>
              </span>
            ))}
          </div>
        )}

        {/* Inline Add Property Bar */}
        {addingProp && (
          <div className="mote-card mb-3 flex shrink-0 flex-wrap items-center gap-2 rounded-[16px] p-2.5 text-xs">
            <input
              autoFocus
              value={newPropName}
              onChange={(e) => setNewPropName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void handleAddProperty();
                } else if (e.key === 'Escape') {
                  setAddingProp(false);
                }
              }}
              placeholder="Property name…"
              className="mote-field-pill h-[30px] px-3 text-[12px]"
            />
            <select
              value={newPropType}
              onChange={(e) => setNewPropType(e.target.value as PropertyDefinition['type'])}
              className="mote-field-pill h-[30px] px-3 text-[12px]"
            >
              {PROPERTY_TYPES.map((pt) => (
                <option key={pt.type} value={pt.type}>{pt.label}</option>
              ))}
            </select>
            <button type="button" onClick={() => void handleAddProperty()} className="mote-glass-accent inline-flex h-[30px] items-center rounded-full px-3.5 text-[12px] font-medium cursor-pointer">
              Add
            </button>
            <button type="button" onClick={() => setAddingProp(false)} className="inline-flex h-[30px] items-center rounded-full px-2.5 text-[12px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
              Cancel
            </button>
          </div>
        )}

        {/* Filtered-to-Empty Banner */}
        {rawRecords.length > 0 && records.length === 0 && (
          <div className="mb-3 flex shrink-0 items-center justify-between rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-4 py-3 text-xs">
            <span className="text-[var(--mote-muted)]">No records match the current filter.</span>
            <button
              type="button"
              onClick={() => {
                setSearch('');
                if (filterConfig.rules.length > 0) {
                  void persistViewPatch({ filter_json: { ...filterConfig, rules: [] } });
                }
              }}
              className="rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 font-medium text-[var(--mote-accent)] cursor-pointer"
            >
              Clear filter
            </button>
          </div>
        )}

        {/* ================================================================ */}
        {/* TABLE VIEW (Virtualized, Column Resize, Multi-Select, Inline Edit) */}
        {/* ================================================================ */}
        {/* Flush Edge-to-Edge Table View — checkbox gutter recessed -32px so Name aligns 1:1 with Title & Tabs! */}
        {activeViewType === 'table' && (
          <div key={`table:${activeView?.id ?? ''}`} className={`mote-view-in relative flex min-h-0 flex-1 flex-col overflow-hidden ${embedded ? 'max-h-[420px] rounded-[14px] border border-[var(--mote-border)]' : 'mb-5 -ml-[32px] w-[calc(100%+32px)]'}`}>
            {/* Subtle Right-Edge Horizontal Overflow Fade Shadow */}
            {hScrollShadow.right && (
              <div
                aria-hidden
                className="pointer-events-none absolute top-0 right-0 bottom-0 z-20 w-7 bg-gradient-to-l from-[var(--mote-canvas-veil)] to-transparent"
              />
            )}
            <div
              ref={(el) => {
                tableHScrollRef.current = el;
                if (el) requestAnimationFrame(syncTableHScroll);
              }}
              onScroll={syncTableHScroll}
              className="flex min-h-0 flex-1 flex-col overflow-x-auto"
            >
              <div className="flex min-h-0 flex-1 flex-col" style={{ minWidth: tableMinWidth }}>
                {/* Pinned Header Row (36px, Name + Property-Type Icons + Sort Arrows — 1:1 backup/mygo-0.1.1) */}
                <div
                  style={{ gridTemplateColumns: tableGridCols }}
                  className="group/hdr grid h-[36px] shrink-0 items-center border-b-[0.5px] border-[var(--mote-border)] text-left text-[12px]"
                >
                  <div className="sticky left-0 z-10 flex h-full items-center justify-center">
                    <Checkbox
                      aria-label="Select all records"
                      checked={records.length > 0 && selectedIds.size === records.length}
                      indeterminate={selectedIds.size > 0 && selectedIds.size < records.length}
                      onChange={(e) => {
                        if (e.target.checked) setSelectedIds(new Set(records.map((r) => r.id)));
                        else setSelectedIds(new Set());
                      }}
                      className={selectedIds.size > 0 ? 'opacity-100' : 'opacity-0 group-hover/hdr:opacity-100'}
                    />
                  </div>

                  {/* Sticky Name Column Header + Sort Arrow + Resize Handle */}
                  <div
                    className={`sticky left-[32px] z-10 flex h-full items-center ${
                      hScrollShadow.left ? 'border-r-[0.5px] border-[var(--mote-border-strong)] bg-[var(--mote-canvas-solid)]' : ''
                    }`}
                  >
                    {(() => {
                      const titleSort = sortRules.find((s) => s.prop === SYS_PROP_TITLE);
                      return (
                        <button
                          type="button"
                          onClick={() => {
                            const next: ViewSortRule[] =
                              titleSort?.dir === 'asc'
                                ? [{ prop: SYS_PROP_TITLE, dir: 'desc' }]
                                : [{ prop: SYS_PROP_TITLE, dir: 'asc' }];
                            void persistViewPatch({ sort_json: next });
                          }}
                          className="flex flex-1 cursor-pointer items-center gap-1.5 truncate py-2 pr-[8px] pl-0 text-left font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
                        >
                          <span className="truncate">Name</span>
                          {titleSort && (
                            <span className="shrink-0 text-[11px] font-semibold text-[var(--mote-accent)]">
                              {titleSort.dir === 'asc' ? '↑' : '↓'}
                            </span>
                          )}
                        </button>
                      );
                    })()}
                    <div
                      onMouseDown={(e) => startColumnResize(e, SYS_PROP_TITLE, getColWidth(SYS_PROP_TITLE, 276))}
                      className="absolute top-1 right-0 bottom-1 w-1.5 cursor-col-resize hover:bg-[var(--mote-accent)]/60"
                    />
                  </div>

                  {/* Dynamic Property Column Headers with 12.5px property-type icons & accent sort arrows */}
                  {orderedVisibleProps.map((p) => {
                    const activeSort = sortRules.find((s) => s.prop === p.id);
                    return (
                    <div key={p.id} className="relative flex h-full items-center">
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setHeaderMenuPropId((cur) => (cur === p.id ? null : p.id));
                        }}
                        className="flex flex-1 cursor-pointer items-center gap-1.5 truncate px-[10px] py-2 text-left font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
                      >
                        <PropertyTypeIcon type={p.type} className="h-[12.5px] w-[12.5px] shrink-0 opacity-75" />
                        <span className="truncate">{p.name}</span>
                        {activeSort && (
                          <span className="shrink-0 text-[11px] font-semibold text-[var(--mote-accent)]">
                            {activeSort.dir === 'asc' ? '↑' : '↓'}
                          </span>
                        )}
                      </button>
                      <div
                        onMouseDown={(e) => startColumnResize(e, p.id, getColWidth(p.id, defaultPropWidth(p)))}
                        className="absolute top-1 right-0 bottom-1 w-1.5 cursor-col-resize hover:bg-[var(--mote-accent)]/60"
                      />
                      {headerMenuPropId === p.id && (
                        <div
                          onMouseDown={(e) => e.stopPropagation()}
                          className="mote-glass-popover mote-pop-in absolute left-0 top-full z-50 mt-0.5 w-44 rounded-[16px] p-1.5 text-xs"
                        >
                          <button
                            type="button"
                            onClick={() => {
                              setHeaderMenuPropId(null);
                              void persistViewPatch({ sort_json: [{ prop: p.id, dir: 'asc' }] });
                            }}
                            className="block w-full rounded-[9px] px-2.5 py-1.5 text-left hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                          >
                            Sort ascending
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setHeaderMenuPropId(null);
                              void persistViewPatch({ sort_json: [{ prop: p.id, dir: 'desc' }] });
                            }}
                            className="block w-full rounded-[9px] px-2.5 py-1.5 text-left hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                          >
                            Sort descending
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setHeaderMenuPropId(null);
                              setEditingProp(p);
                            }}
                            className="block w-full rounded-[9px] px-2.5 py-1.5 text-left hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                          >
                            Edit property…
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setHeaderMenuPropId(null);
                              void persistViewPatch({
                                visible_props_json: { ...visConfig, hidden: [...visConfig.hidden, p.id] },
                              });
                            }}
                            className="block w-full rounded-[9px] px-2.5 py-1.5 text-left text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                          >
                            Hide in view
                          </button>
                        </div>
                      )}
                    </div>
                  );
                  })}

                  {/* Global Tags Header with # icon + sort + resize */}
                  <div className="relative flex h-full items-center">
                    {(() => {
                      const tagsSort = sortRules.find((s) => s.prop === SYS_PROP_TAGS);
                      return (
                        <button
                          type="button"
                          onClick={() => {
                            const next: ViewSortRule[] =
                              tagsSort?.dir === 'asc'
                                ? [{ prop: SYS_PROP_TAGS, dir: 'desc' }]
                                : [{ prop: SYS_PROP_TAGS, dir: 'asc' }];
                            void persistViewPatch({ sort_json: next });
                          }}
                          className="flex flex-1 cursor-pointer items-center gap-1.5 truncate px-[10px] py-2 text-left font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
                        >
                          <Hash className="h-[12.5px] w-[12.5px] shrink-0 opacity-75" />
                          <span className="truncate">Tags</span>
                          {tagsSort && (
                            <span className="shrink-0 text-[11px] font-semibold text-[var(--mote-accent)]">
                              {tagsSort.dir === 'asc' ? '↑' : '↓'}
                            </span>
                          )}
                        </button>
                      );
                    })()}
                    <div
                      onMouseDown={(e) => startColumnResize(e, SYS_PROP_TAGS, getColWidth(SYS_PROP_TAGS, 164))}
                      className="absolute top-1 right-0 bottom-1 w-1.5 cursor-col-resize hover:bg-[var(--mote-accent)]/60"
                    />
                  </div>

                  {/* + Add Property Quick Column */}
                  <div className="flex items-center justify-start px-2 py-2">
                    <button
                      type="button"
                      title="Add property"
                      onClick={() => setAddingProp(true)}
                      className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                    >
                      <Plus className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>

                {/* Virtualized Table Body */}
                <div
                  ref={tableVirtual.containerRef}
                  onScroll={tableVirtual.onScroll}
                  data-mote-scroll={embedded ? undefined : 'primary'}
                  style={{ contain: 'strict' }}
                  className="min-h-0 flex-1 overflow-y-auto overscroll-contain"
                >
                  {records.length === 0 ? (
                    <div className="flex flex-col items-center justify-center gap-2 py-12 text-xs text-[var(--mote-muted)]">
                      <span>{rawRecords.length === 0 ? 'No records yet' : 'No matching records'}</span>
                      <div className="flex items-center gap-2">
                        {rawRecords.length > 0 && (search.trim() || filterConfig.rules.length > 0) && (
                          <button
                            type="button"
                            onClick={() => {
                              setSearch('');
                              if (filterConfig.rules.length > 0) {
                                void persistViewPatch({ filter_json: { ...filterConfig, rules: [] } });
                              }
                            }}
                            className="mote-glass-pill rounded-full px-3 py-1.5 font-medium text-[var(--mote-fg)] cursor-pointer"
                          >
                            Clear filters
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => void handleCreateRecord()}
                          className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-3 py-1.5 font-medium text-[var(--mote-accent)] cursor-pointer"
                        >
                          <Plus className="h-3.5 w-3.5" /> New record
                        </button>
                      </div>
                    </div>
                  ) : (
                    <div style={{ height: tableVirtual.virtual.totalHeight, position: 'relative' }}>
                      <div
                        style={{
                          position: 'absolute',
                          top: 0,
                          left: 0,
                          right: 0,
                          transform: `translateY(${tableVirtual.virtual.offsetY}px)`,
                        }}
                      >
                        {records.slice(tableVirtual.virtual.startIndex, tableVirtual.virtual.endIndex).map((rec, relIdx) => {
                          const absIdx = tableVirtual.virtual.startIndex + relIdx;
                          const isChecked = selectedIds.has(rec.id);
                          const isActivePeek = sidePeekNoteId === rec.id;
                          const isEditingRow = editingRowTitleId === rec.id;
                          return (
                            <div
                              key={rec.id}
                              style={{ gridTemplateColumns: tableGridCols, height: TABLE_ROW_HEIGHT }}
                              onMouseEnter={() => void prefetchNote(rec.id)}
                              className={`group relative grid items-center overflow-hidden border-b-[0.5px] border-[var(--mote-border)] text-[13px] transition-colors ${
                                isActivePeek
                                  ? 'bg-[#007aff]/[0.07] shadow-[inset_2px_0_0_var(--mote-accent)] dark:bg-[#409cff]/[0.13]'
                                  : isChecked
                                    ? 'bg-[#007aff]/[0.05] dark:bg-[#409cff]/[0.10]'
                                    : 'hover:bg-[var(--mote-wash-hover)]'
                              }`}
                            >
                              <div className="sticky left-0 z-10 flex h-full items-center justify-center">
                                <Checkbox
                                  checked={isChecked}
                                  onClick={(e) => e.stopPropagation()}
                                  onChange={(e) => toggleRowCheck(absIdx, rec.id, (e.nativeEvent as MouseEvent).shiftKey)}
                                  className={isChecked || selectedIds.size > 0 ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'}
                                />
                              </div>

                              {/* Sticky Name cell: flush with Title & Tabs vertical axis + hover Open pill */}
                              <div
                                className={`sticky left-[32px] z-10 flex h-full min-w-0 items-center justify-between gap-1.5 pr-[8px] pl-0 text-[13.5px] font-medium ${
                                  hScrollShadow.left
                                    ? `border-r-[0.5px] border-[var(--mote-border-strong)] ${
                                        isActivePeek || isChecked ? 'bg-[var(--mote-canvas-solid)]/90 backdrop-blur-sm' : 'bg-[var(--mote-canvas-solid)]'
                                      }`
                                    : ''
                                }`}
                              >
                                {isEditingRow ? (
                                  <input
                                    autoFocus
                                    value={editingRowTitleDraft}
                                    onChange={(e) => setEditingRowTitleDraft(e.target.value)}
                                    onBlur={async () => {
                                      setEditingRowTitleId(null);
                                      if (editingRowTitleDraft !== rec.title) {
                                        await api.updateNote(rec.id, { title: editingRowTitleDraft });
                                        await refreshWorkspace();
                                      }
                                    }}
                                    onKeyDown={(e) => {
                                      if (e.key === 'Enter') {
                                        e.preventDefault();
                                        e.currentTarget.blur();
                                      } else if (e.key === 'Escape') {
                                        e.preventDefault();
                                        e.stopPropagation();
                                        setEditingRowTitleId(null);
                                      }
                                    }}
                                    className="mote-inline-input w-full rounded-[6px] px-1.5 py-[2px] text-[13.5px] font-medium text-[var(--mote-fg)]"
                                  />
                                ) : (
                                  <>
                                    <button
                                      type="button"
                                      onDoubleClick={() => {
                                        setEditingRowTitleId(rec.id);
                                        setEditingRowTitleDraft(rec.title || '');
                                      }}
                                      onClick={(e) => {
                                        if (e.metaKey || e.ctrlKey) {
                                          navigate({ kind: 'note', noteId: rec.id });
                                        } else {
                                          setSidePeekNoteId(rec.id);
                                        }
                                      }}
                                      className="min-w-0 flex-1 truncate text-left text-[var(--mote-fg)] hover:text-[var(--mote-accent)] cursor-pointer"
                                    >
                                      {rec.title || 'Untitled'}
                                    </button>
                                    <button
                                      type="button"
                                      title="Open in Side-Peek (⌘Click for full page)"
                                      onClick={(e) => {
                                        if (e.metaKey || e.ctrlKey) navigate({ kind: 'note', noteId: rec.id });
                                        else setSidePeekNoteId(rec.id);
                                      }}
                                      className="shrink-0 rounded-[6px] border-[0.5px] border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] px-1.5 py-[1px] text-[10.5px] font-medium text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:border-[var(--mote-accent)] hover:text-[var(--mote-accent)] cursor-pointer"
                                    >
                                      Open
                                    </button>
                                  </>
                                )}
                              </div>

                              {/* Dynamic Property Cells (single-line, zero wrapping/overflow) */}
                              {orderedVisibleProps.map((p) => (
                                <div key={p.id} className="flex h-full min-w-0 items-center overflow-hidden px-[6px]">
                                  <PropertyCellEditor
                                    record={rec}
                                    prop={p}
                                    value={getCell(rec.id, p.id)}
                                    singleLine
                                    emptyLabel="—"
                                    onChange={(next) => void handleCellUpdate(rec.id, p, next)}
                                    onCreateOption={handleCreateOptionInline}
                                  />
                                </div>
                              ))}

                              {/* Global #Tags Cell (single-line borderless pills) */}
                              <div className="flex h-full min-w-0 items-center overflow-hidden px-[6px]">
                                <RecordTagsCell
                                  tags={rec.tags || []}
                                  singleLine
                                  emptyLabel="—"
                                  onChangeTags={async (nextTags) => {
                                    await api.updateNote(rec.id, { tags: nextTags });
                                    await refreshWorkspace();
                                  }}
                                />
                              </div>

                              {/* Delete Row */}
                              <div className="flex h-full items-center justify-end px-2">
                                <button
                                  type="button"
                                  title="Move to Trash"
                                  onClick={() => void handleDeleteRecords([rec])}
                                  className="rounded-full p-1 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:bg-red-500/10 hover:text-[var(--mote-danger)] cursor-pointer"
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </button>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  )}
                  {/* Inline 1-Click Ghost Row aligned flush with Name column */}
                  {records.length > 0 && (
                    <button
                      type="button"
                      onClick={() => void handleCreateRecord()}
                      className="flex h-[36px] w-full items-center gap-1.5 pr-4 pl-[32px] text-left text-[12px] text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                    >
                      <Plus className="h-3.5 w-3.5" />
                      <span>New record</span>
                    </button>
                  )}
                </div>
              </div>
            </div>
          </div>
        )}

        {/* ================================================================ */}
        {/* BOARD VIEW (Group By, +Add Group, Column ⋯ Menu, @dnd-kit DnD)   */}
        {/* ================================================================ */}
        {activeViewType === 'board' && (
          <div key={`board:${activeView?.id ?? ''}`} data-mote-scroll={embedded ? undefined : 'primary'} className="mote-view-in min-h-0 flex-1 overflow-y-auto pb-16">
            <DndContext
              sensors={dndSensors}
              collisionDetection={closestCorners}
              onDragStart={(ev) => setDraggingBoardRecId(String(ev.active.id))}
              onDragCancel={() => setDraggingBoardRecId(null)}
              onDragEnd={(ev: DragEndEvent) => {
                setDraggingBoardRecId(null);
                if (!ev.over || !groupProp) return;
                const recId = String(ev.active.id);
                const rawOver = String(ev.over.id);
                if (!rawOver.startsWith('board-col:')) return;
                const bucketVal = rawOver.slice('board-col:'.length);
                const nextVal = bucketVal === '__ungrouped' ? null : bucketVal;
                void handleCellUpdate(recId, groupProp, nextVal);
              }}
            >
            <div className="flex gap-3.5 overflow-x-auto pb-4">
              {(() => {
                const cfg = groupProp ? parsePropertyConfig(groupProp.config_json) : null;
                const opts = cfg?.options || [];
                const buckets: Array<{ id: string | null; label: string; color?: string }> = groupProp
                  ? [...opts.map((o) => ({ id: o.id, label: o.label, color: o.color })), { id: null, label: 'Ungrouped' }]
                  : [{ id: null, label: 'All' }];

                return (
                  <>
                    {buckets.map((bucket) => {
                      const items = records.filter((r) => {
                        if (!groupProp) return true;
                        const resolved = resolveOption(opts, getCell(r.id, groupProp.id));
                        return bucket.id === null ? !resolved : resolved?.id === bucket.id;
                      });
                      if (filterConfig.hideEmptyGroups && items.length === 0) return null;

                      const dotCls = resolveOptionDotClass(bucket.color, bucket.label);
                      const pillCls = bucket.id
                        ? resolveOptionColorClass(bucket.color, bucket.label)
                        : 'bg-[var(--mote-surface-subtle)] text-[var(--mote-muted)]';
                      const colDropId = `board-col:${bucket.id ?? '__ungrouped'}`;

                      return (
                        <DroppableZone
                          key={bucket.id ?? '__ungrouped'}
                          id={colDropId}
                          className="mt-3 flex w-[256px] shrink-0 flex-col rounded-[22px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] p-[10px] transition-shadow"
                        >
                          <div className="relative mb-2 flex items-center justify-between gap-2 px-1 text-xs">
                            <div className="flex min-w-0 items-center gap-2">
                              {renamingGroupOpt?.id === bucket.id ? (
                                <input
                                  autoFocus
                                  value={renamingGroupOpt.label}
                                  onChange={(e) => setRenamingGroupOpt({ id: bucket.id!, label: e.target.value })}
                                  onBlur={async () => {
                                    const nextLbl = renamingGroupOpt.label.trim();
                                    setRenamingGroupOpt(null);
                                    if (!groupProp || !cfg || !nextLbl || nextLbl === bucket.label) return;
                                    const nextOpts = opts.map((o) => (o.id === bucket.id ? { ...o, label: nextLbl } : o));
                                    await api.updateCollectionProperty(collectionId, groupProp.id, {
                                      config_json: buildPropertyConfigObject(cfg.raw, { options: nextOpts }),
                                    });
                                    await refreshWorkspace();
                                  }}
                                  onKeyDown={(e) => {
                                    if (e.key === 'Enter') {
                                      e.preventDefault();
                                      e.currentTarget.blur();
                                    } else if (e.key === 'Escape') {
                                      e.preventDefault();
                                      e.stopPropagation();
                                      setRenamingGroupOpt(null);
                                    }
                                  }}
                                  className="mote-inline-input w-36 rounded-full px-2 py-[2px] text-[11.5px] font-medium text-[var(--mote-fg)]"
                                />
                              ) : (
                                <span className={`inline-flex max-w-[175px] items-center gap-[5px] truncate rounded-full px-[8px] py-[2px] text-[11.5px] font-medium ${pillCls}`}>
                                  {bucket.id && <span className={`h-[5.5px] w-[5.5px] shrink-0 rounded-full ${dotCls}`} />}
                                  <span className="truncate">{bucket.label}</span>
                                </span>
                              )}
                              <span className="text-[11.5px] font-medium tabular-nums text-[var(--mote-muted)]">
                                {items.length}
                              </span>
                            </div>

                            {bucket.id && groupProp && cfg && (
                              <button
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setBoardColMenuId((cur) => (cur === bucket.id ? null : bucket.id));
                                }}
                                className="inline-flex h-[22px] w-[22px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                              >
                                <MoreHorizontal className="h-3.5 w-3.5" />
                              </button>
                            )}

                            {boardColMenuId && boardColMenuId === bucket.id && groupProp && cfg && (
                              <div
                                onMouseDown={(e) => e.stopPropagation()}
                                className="mote-glass-popover mote-pop-in absolute right-0 top-full z-40 mt-1 w-44 rounded-[16px] p-1.5 text-xs font-normal"
                              >
                                <button
                                  type="button"
                                  onClick={() => {
                                    setBoardColMenuId(null);
                                    setRenamingGroupOpt({ id: bucket.id!, label: bucket.label });
                                  }}
                                  className="block w-full rounded-[9px] px-2 py-1.5 text-left hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                                >
                                  Rename group
                                </button>
                                <div className="my-1.5 flex flex-wrap items-center gap-1.5 px-2">
                                  {SEMANTIC_COLORS.map((c) => (
                                    <button
                                      key={c.id}
                                      type="button"
                                      title={c.label}
                                      onClick={async () => {
                                        setBoardColMenuId(null);
                                        const nextOpts = opts.map((o) => (o.id === bucket.id ? { ...o, color: c.id } : o));
                                        await api.updateCollectionProperty(collectionId, groupProp.id, {
                                          config_json: buildPropertyConfigObject(cfg.raw, { options: nextOpts }),
                                        });
                                        await refreshWorkspace();
                                      }}
                                      className={`h-3.5 w-3.5 rounded-full ${c.dot} cursor-pointer ${
                                        bucket.color === c.id ? 'ring-1 ring-[var(--mote-fg)] ring-offset-1' : ''
                                      }`}
                                    />
                                  ))}
                                </div>
                                <button
                                  type="button"
                                  onClick={async () => {
                                    setBoardColMenuId(null);
                                    const nextOpts = opts.filter((o) => o.id !== bucket.id);
                                    await api.updateCollectionProperty(collectionId, groupProp.id, {
                                      config_json: buildPropertyConfigObject(cfg.raw, { options: nextOpts }),
                                    });
                                    await refreshWorkspace();
                                  }}
                                  className="block w-full rounded-[9px] px-2 py-1.5 text-left text-[var(--mote-danger)] hover:bg-red-500/10 cursor-pointer"
                                >
                                  Delete group
                                </button>
                              </div>
                            )}
                          </div>

                          <div className="space-y-2">
                            {items.map((rec) => {
                              const isPeek = sidePeekNoteId === rec.id;
                              return (
                                <DraggableSurface
                                  key={rec.id}
                                  id={rec.id}
                                  onMouseEnter={() => void prefetchNote(rec.id)}
                                  onClick={(e) => {
                                    if (e.metaKey || e.ctrlKey) navigate({ kind: 'note', noteId: rec.id });
                                    else setSidePeekNoteId(rec.id);
                                  }}
                                  className={`mote-card mote-card-interactive cursor-pointer rounded-[16px] p-3 text-xs ${
                                    isPeek ? 'ring-[1.5px] ring-[var(--mote-accent)]' : ''
                                  }`}
                                >
                                  <div className="text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]">
                                    {rec.title || 'Untitled'}
                                  </div>
                                  {rec.excerpt && <p className="mt-1 line-clamp-2 text-[11px] leading-[15px] text-[var(--mote-muted)]">{rec.excerpt}</p>}
                                  <div className="mt-2 flex flex-wrap gap-1">
                                    {orderedVisibleProps
                                      .filter((p) => p.id !== groupProp?.id)
                                      .slice(0, 3)
                                      .flatMap((p) =>
                                        formatCellBadges(p, getCell(rec.id, p.id)).map((b, i) => (
                                          <span key={`${p.id}-${i}`} className={`inline-flex items-center gap-1 rounded-full px-2 py-[1.5px] text-[10.5px] font-medium ${b.colorClass}`}>
                                            {b.label}
                                          </span>
                                        )),
                                      )}
                                    {(rec.tags || []).slice(0, 2).map((t) => (
                                      <span key={t} className={`inline-flex items-center rounded-full border-0 px-2 py-[1.5px] text-[10.5px] font-medium ${tagColorClass(t)}`}>
                                        #{t}
                                      </span>
                                    ))}
                                  </div>
                                </DraggableSurface>
                              );
                            })}
                            <button
                              type="button"
                              onClick={() =>
                                void handleCreateRecord(groupProp && bucket.id ? { [groupProp.name]: bucket.id } : undefined)
                              }
                              className="flex w-full items-center gap-1.5 rounded-[10px] px-2 py-1.5 text-[12px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                            >
                              <Plus className="h-3.5 w-3.5" /> Add card
                            </button>
                          </div>
                        </DroppableZone>
                      );
                    })}

                    {/* + Add Group inline column creator */}
                    {groupProp && (
                      <div className="mt-3 w-[236px] shrink-0">
                        {addingGroupOpen ? (
                          <div className="mote-card mote-focus-card mote-pop-in rounded-[16px] px-3.5 py-2.5 text-xs">
                            <input
                              autoFocus
                              value={addingGroupName}
                              onChange={(e) => setAddingGroupName(e.target.value)}
                              onKeyDown={async (e) => {
                                if (e.key === 'Enter' && addingGroupName.trim()) {
                                  e.preventDefault();
                                  await handleCreateOptionInline(groupProp, addingGroupName.trim());
                                  setAddingGroupName('');
                                  setAddingGroupOpen(false);
                                } else if (e.key === 'Escape') {
                                  e.preventDefault();
                                  e.stopPropagation();
                                  setAddingGroupName('');
                                  setAddingGroupOpen(false);
                                }
                              }}
                              placeholder="Group name…"
                              className="w-full bg-transparent py-0.5 text-[13px] font-medium text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/60"
                            />
                            <div className="mt-2 flex items-center justify-end gap-1 border-t border-[var(--mote-border)]/70 pt-2">
                              <button
                                type="button"
                                title="Cancel (Esc)"
                                onClick={() => {
                                  setAddingGroupName('');
                                  setAddingGroupOpen(false);
                                }}
                                className="inline-flex h-[24px] items-center rounded-full px-2.5 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                              >
                                Cancel
                              </button>
                              <button
                                type="button"
                                title="Add group (↵)"
                                disabled={!addingGroupName.trim()}
                                onClick={async () => {
                                  if (!addingGroupName.trim()) return;
                                  await handleCreateOptionInline(groupProp, addingGroupName.trim());
                                  setAddingGroupName('');
                                  setAddingGroupOpen(false);
                                }}
                                className="mote-glass-accent inline-flex h-[24px] items-center rounded-full px-3 text-[11.5px] font-medium disabled:opacity-40 cursor-pointer"
                              >
                                Add
                              </button>
                            </div>
                          </div>
                        ) : (
                          <button
                            type="button"
                            onClick={() => setAddingGroupOpen(true)}
                            className="flex w-full items-center justify-center gap-1.5 rounded-[18px] border border-dashed border-[var(--mote-border-strong)] py-2.5 text-[12px] text-[var(--mote-muted)] hover:border-[var(--mote-accent)] hover:text-[var(--mote-accent)] cursor-pointer"
                          >
                            <Plus className="h-3.5 w-3.5" /> Add group
                          </button>
                        )}
                      </div>
                    )}
                  </>
                );
              })()}
            </div>
            <DragOverlay>
              {draggingBoardRecId ? (() => {
                const dragged = records.find((r) => r.id === draggingBoardRecId);
                if (!dragged) return null;
                return (
                  <div className="mote-glass-popover mote-drag-lift w-64 rounded-[18px] p-3 text-xs">
                    <div className="font-semibold">{dragged.title || 'Untitled'}</div>
                    {dragged.excerpt && (
                      <p className="mt-1 line-clamp-2 text-[11px] text-[var(--mote-muted)]">{dragged.excerpt}</p>
                    )}
                  </div>
                );
              })() : null}
            </DragOverlay>
            </DndContext>
          </div>
        )}

        {/* ================================================================ */}
        {/* GALLERY VIEW (+New Card, Inset Cover, Excerpt, Chromatic Pills)  */}
        {/* ================================================================ */}
        {activeViewType === 'gallery' && (
          <div key={`gallery:${activeView?.id ?? ''}`} data-mote-scroll={embedded ? undefined : 'primary'} className="mote-view-in min-h-0 flex-1 overflow-y-auto pt-3 pb-16">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
              {records.map((rec) => {
                const isPeek = sidePeekNoteId === rec.id;
                return (
                  <div
                    key={rec.id}
                    onMouseEnter={() => void prefetchNote(rec.id)}
                    onClick={(e) => {
                      if (e.metaKey || e.ctrlKey) navigate({ kind: 'note', noteId: rec.id });
                      else setSidePeekNoteId(rec.id);
                    }}
                    className={`mote-card mote-card-interactive flex cursor-pointer flex-col justify-between overflow-hidden rounded-[22px] px-[16px] py-[14px] ${
                      isPeek ? 'ring-[1.5px] ring-[var(--mote-accent)]' : ''
                    }`}
                  >
                    <div>
                      {/* Inset Cover image ONLY when record explicitly has a cover */}
                      {rec.cover_blob_hash && (
                        <div className="mb-2.5 h-[112px] overflow-hidden rounded-[14px] border-[0.5px] border-[var(--mote-border)]">
                          <img src={api.blobUrl(rec.cover_blob_hash, 400)} alt="" loading="lazy" className="h-full w-full object-cover" />
                        </div>
                      )}
                      <div className="truncate text-[14px] font-semibold text-[var(--mote-fg)]">{rec.title || 'Untitled'}</div>
                      {!rec.cover_blob_hash && rec.excerpt && (
                        <p className="mt-1 line-clamp-2 text-[11.5px] leading-relaxed text-[var(--mote-muted)]">{rec.excerpt}</p>
                      )}
                      <div className="mt-2 flex flex-wrap gap-1">
                        {orderedVisibleProps.slice(0, 3).flatMap((p) =>
                          formatCellBadges(p, getCell(rec.id, p.id)).map((b, i) => (
                            <span key={`${p.id}-${i}`} className={`rounded-full px-2 py-[2px] text-[10.5px] font-medium ${b.colorClass}`}>
                              {b.label}
                            </span>
                          )),
                        )}
                      </div>
                    </div>
                    <div className="mt-2.5 flex items-center justify-between gap-2 text-[10.5px] text-[var(--mote-muted)]">
                      <div className="flex min-w-0 items-center gap-1 overflow-hidden">
                        {(rec.tags || []).slice(0, 2).map((t) => (
                          <span key={t} className={`inline-flex shrink-0 items-center rounded-full border-0 px-[6px] py-[1px] text-[10px] font-medium ${tagColorClass(t)}`}>
                            #{t}
                          </span>
                        ))}
                      </div>
                      <span className="shrink-0 tabular-nums">{formatRelativeTime(rec.updated_at)}</span>
                    </div>
                  </div>
                );
              })}

              {/* + New Card */}
              <button
                type="button"
                onClick={() => void handleCreateRecord()}
                className="flex min-h-[88px] flex-col items-center justify-center gap-1.5 rounded-[22px] border border-dashed border-[var(--mote-border-strong)] text-xs text-[var(--mote-muted)] hover:border-[var(--mote-accent)] hover:text-[var(--mote-accent)] cursor-pointer"
              >
                <Plus className="h-4 w-4" />
                <span>New</span>
              </button>
            </div>
          </div>
        )}

        {/* ================================================================ */}
        {/* LIST VIEW (Flush Frameless — 1:1 backup/mygo-0.1.1)              */}
        {/* ================================================================ */}
        {activeViewType === 'list' && (
          <div key={`list:${activeView?.id ?? ''}`} className={`mote-view-in flex min-h-0 flex-1 flex-col overflow-hidden pt-2 ${embedded ? 'max-h-[420px] rounded-[14px] border border-[var(--mote-border)]' : 'mb-5'}`}>
            <div
              ref={listVirtual.containerRef}
              onScroll={listVirtual.onScroll}
              data-mote-scroll={embedded ? undefined : 'primary'}
              style={{ contain: 'strict' }}
              className="min-h-0 flex-1 overflow-y-auto overscroll-contain"
            >
              <div style={{ height: listVirtual.virtual.totalHeight, position: 'relative' }}>
                <div
                  style={{
                    position: 'absolute',
                    top: 0,
                    left: 0,
                    right: 0,
                    transform: `translateY(${listVirtual.virtual.offsetY}px)`,
                  }}
                >
                  {records.slice(listVirtual.virtual.startIndex, listVirtual.virtual.endIndex).map((rec, relIdx) => {
                    const absIdx = listVirtual.virtual.startIndex + relIdx;
                    const isChecked = selectedIds.has(rec.id);
                    const isPeek = sidePeekNoteId === rec.id;
                    return (
                      <div
                        key={rec.id}
                        style={{ height: LIST_ROW_HEIGHT }}
                        onMouseEnter={() => void prefetchNote(rec.id)}
                        onClick={(e) => {
                          if (e.metaKey || e.ctrlKey) navigate({ kind: 'note', noteId: rec.id });
                          else setSidePeekNoteId(rec.id);
                        }}
                        className={`group flex cursor-pointer items-center justify-between gap-3 rounded-[14px] px-[10px] text-[13.5px] transition-colors ${
                          isPeek
                            ? 'bg-[#007aff]/[0.08] dark:bg-[#409cff]/[0.14]'
                            : isChecked
                              ? 'bg-[#007aff]/[0.05] dark:bg-[#409cff]/[0.10]'
                              : 'hover:bg-[var(--mote-wash-hover)]'
                        }`}
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <div className="relative flex h-[18px] w-[18px] shrink-0 items-center justify-center">
                            <FileText
                              className={`h-[14.5px] w-[14.5px] text-[var(--mote-muted)] transition-opacity ${
                                isChecked || selectedIds.size > 0 ? 'opacity-0' : 'opacity-80 group-hover:opacity-0'
                              }`}
                            />
                            <div
                              className={`absolute inset-0 flex items-center justify-center transition-opacity ${
                                isChecked || selectedIds.size > 0 ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                              }`}
                            >
                              <Checkbox
                                checked={isChecked}
                                onClick={(e) => e.stopPropagation()}
                                onChange={(e) => toggleRowCheck(absIdx, rec.id, (e.nativeEvent as MouseEvent).shiftKey)}
                              />
                            </div>
                          </div>
                          <span className="truncate font-medium text-[var(--mote-fg)]">{rec.title || 'Untitled'}</span>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5 text-xs text-[var(--mote-muted)]">
                          {orderedVisibleProps.slice(0, 3).flatMap((p) =>
                            formatCellBadges(p, getCell(rec.id, p.id)).map((b, i) => (
                              <span key={`${p.id}-${i}`} className={`rounded-full px-2 py-[2px] text-[11px] font-medium ${b.colorClass}`}>
                                {b.label}
                              </span>
                            )),
                          )}
                          {(rec.tags || []).slice(0, 2).map((t) => (
                            <span key={t} className={`hidden sm:inline-flex items-center rounded-full border-0 px-[7px] py-[2px] text-[11px] font-medium ${tagColorClass(t)}`}>
                              #{t}
                            </span>
                          ))}
                          <span className="hidden pl-1 text-[11px] tabular-nums md:inline">{formatRelativeTime(rec.updated_at)}</span>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
              {records.length > 0 && (
                <button
                  type="button"
                  onClick={() => void handleCreateRecord()}
                  className="mt-1 flex h-[36px] w-full items-center gap-1.5 rounded-[14px] px-[10px] text-left text-[12px] text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <Plus className="h-3.5 w-3.5" />
                  <span>New record</span>
                </button>
              )}
            </div>
          </div>
        )}

        {/* ================================================================ */}
        {/* CALENDAR VIEW (Header above unified 22px 0.5px-hairline grid)    */}
        {/* ================================================================ */}
        {activeViewType === 'calendar' && (
          <div key={activeView?.id ?? 'calendar'} data-mote-scroll={embedded ? undefined : 'primary'} className="mote-view-in -mx-2 min-h-0 flex-1 overflow-y-auto px-2 pt-3 pb-16">
            {!dateProp ? (
              <div className="mote-card flex flex-col items-center justify-center gap-3 rounded-[22px] py-16 text-center text-xs">
                <CalendarIcon className="h-8 w-8 text-[var(--mote-muted)]/60" />
                <div className="text-sm font-semibold">Add a Date property to use Calendar view</div>
                <button
                  type="button"
                  onClick={async () => {
                    const created = await handleAddProperty('Due Date', 'date');
                    if (created) {
                      void persistViewPatch({ filter_json: { ...filterConfig, dateProp: created.id } });
                    }
                  }}
                  className="mote-glass-accent inline-flex h-[32px] items-center gap-1 rounded-full px-4 text-xs font-medium cursor-pointer"
                >
                  <Plus className="h-3.5 w-3.5" /> Create Date property
                </button>
              </div>
            ) : (
              <div>
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2.5">
                    <span className="text-[15px] font-semibold text-[var(--mote-fg)]">
                      {calBase.toLocaleDateString('en-US', { month: 'long', year: 'numeric' })}
                    </span>
                    {dateProps.length > 1 && (
                      <select
                        value={dateProp.id}
                        onChange={(e) => void persistViewPatch({ filter_json: { ...filterConfig, dateProp: e.target.value } })}
                        className="mote-field-pill h-[26px] px-2.5 text-[12px]"
                      >
                        {dateProps.map((dp) => (
                          <option key={dp.id} value={dp.id}>By {dp.name}</option>
                        ))}
                      </select>
                    )}
                  </div>
                  <div className="inline-flex h-[28px] items-center rounded-full border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] p-[2px] text-[12px]">
                    <button
                      type="button"
                      aria-label="Previous month"
                      onClick={() => setCalMonthOffset((m) => m - 1)}
                      className="inline-flex h-full w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                    >
                      <ChevronLeft className="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      onClick={() => setCalMonthOffset(0)}
                      className="h-full rounded-full px-2.5 font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                    >
                      Today
                    </button>
                    <button
                      type="button"
                      aria-label="Next month"
                      onClick={() => setCalMonthOffset((m) => m + 1)}
                      className="inline-flex h-full w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                    >
                      <ChevronRight className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>

                <div className="mote-card overflow-hidden rounded-[22px]">
                  <div className="grid grid-cols-7 border-b-[0.5px] border-[var(--mote-border)] text-center text-[11px] font-semibold text-[var(--mote-muted)]">
                    {['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'].map((d) => (
                      <div key={d} className="py-2">{d}</div>
                    ))}
                  </div>
                  <div className="grid grid-cols-7">
                    {calGridDays.map((cell, cIdx) => {
                      const dayItems = records.filter((r) => String(getCell(r.id, dateProp.id) ?? '').slice(0, 10) === cell.iso);
                      return (
                        <div
                          key={cell.iso}
                          className={`group/day min-h-[92px] border-r-[0.5px] border-b-[0.5px] border-[var(--mote-border)] p-1.5 text-xs ${
                            (cIdx + 1) % 7 === 0 ? 'border-r-0' : ''
                          } ${cIdx >= calGridDays.length - 7 ? 'border-b-0' : ''} ${
                            cell.inCurrentMonth ? '' : 'bg-[var(--mote-surface-subtle)]/55 opacity-55'
                          }`}
                        >
                          <div className="mb-1 flex items-center justify-between">
                            <span
                              className={`inline-flex h-[20px] w-[20px] items-center justify-center rounded-full text-[11px] tabular-nums ${
                                cell.isToday ? 'bg-[var(--mote-accent)] font-semibold text-white' : 'text-[var(--mote-muted)]'
                              }`}
                            >
                              {cell.day}
                            </span>
                            <button
                              type="button"
                              title={`Add record on ${cell.iso}`}
                              onClick={() => void handleCreateRecord({ [dateProp.name]: cell.iso })}
                              className="rounded-full p-0.5 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover/day:opacity-100 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                            >
                              <Plus className="h-3 w-3" />
                            </button>
                          </div>
                          <div className="space-y-1">
                            {dayItems.map((rec) => (
                              <button
                                key={rec.id}
                                type="button"
                                onMouseEnter={() => void prefetchNote(rec.id)}
                                onClick={(e) => {
                                  if (e.metaKey || e.ctrlKey) navigate({ kind: 'note', noteId: rec.id });
                                  else setSidePeekNoteId(rec.id);
                                }}
                                className="block w-full truncate rounded-[7px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-1.5 py-[2px] text-left text-[11px] font-medium text-[var(--mote-fg)] hover:border-[var(--mote-accent)]/55 hover:text-[var(--mote-accent)] cursor-pointer"
                              >
                                {rec.title || 'Untitled'}
                              </button>
                            ))}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Floating Glass Batch Action Bar */}
      <BatchActionBar
        selectedCount={selectedIds.size}
        props={props}
        onBatchSetProp={async (prop, val) => {
          const ids = Array.from(selectedIds);
          let ok = 0;
          let failed = 0;
          await Promise.all(
            ids.map(async (id) => {
              try {
                await api.setNotePropertyValue(id, prop.id, prop.type, val);
                ok++;
              } catch {
                failed++;
              }
            }),
          );
          await refreshWorkspace();
          if (ok === 0 && failed > 0) {
            pushToast({ kind: 'error', message: `Failed to update "${prop.name}"` });
          } else if (failed > 0) {
            pushToast({ kind: 'info', message: `Updated "${prop.name}" on ${ok} record${ok === 1 ? '' : 's'} (${failed} failed)` });
          } else {
            pushToast({ kind: 'success', message: `Updated "${prop.name}" on ${ok} record${ok === 1 ? '' : 's'}` });
          }
        }}
        onDuplicate={handleBatchDuplicate}
        onDelete={() => handleDeleteRecords(records.filter((r) => selectedIds.has(r.id)))}
        onClear={() => setSelectedIds(new Set())}
      />

      {/* Edit Property Modal */}
      {editingProp && (
        <EditPropertyModal
          prop={editingProp}
          onSave={async ({ name, type, configObj, visibility }) => {
            await api.updateCollectionProperty(collectionId, editingProp.id, {
              name,
              type,
              visibility,
              config_json: configObj,
            });
            await refreshWorkspace();
            pushToast({ kind: 'success', message: `Updated property "${name}"` });
          }}
          onDelete={async () => {
            const snap = { ...editingProp };
            await api.deleteCollectionProperty(collectionId, editingProp.id);
            await refreshWorkspace();
            pushToast({
              kind: 'undo',
              message: `Deleted property "${snap.name}"`,
              onUndo: async () => {
                await api.createCollectionProperty(collectionId, {
                  name: snap.name,
                  type: snap.type,
                  config_json: snap.config_json,
                });
                await refreshWorkspace();
              },
            });
          }}
          onClose={() => setEditingProp(null)}
        />
      )}

      {/* Template Editor Side-Peek Drawer */}
      {templateEditor.open && (
        <CollectionTemplateEditorDrawer
          collectionId={collectionId}
          template={templateEditor.tpl}
          props={props}
          onCreateOption={handleCreateOptionInline}
          onSaved={async () => {
            await reloadTemplates();
            await refreshWorkspace();
          }}
          onClose={() => setTemplateEditor({ open: false, tpl: null })}
        />
      )}

      {/* Floating Side-Peek Drawer (zero horizontal squeeze, smooth slide-in & slide-out!) */}
      {sidePeekPresence.mounted && renderedSidePeekNoteId && (
        <RecordSidePeekDrawer
          collection={collection}
          records={records}
          recordId={renderedSidePeekNoteId}
          props={props}
          closing={sidePeekPresence.closing}
          onSelectRecord={(id) => setSidePeekNoteId(id)}
          onOpenFullPage={(id) => {
            setSidePeekNoteId(null);
            navigate({ kind: 'note', noteId: id });
          }}
          onSaveAsTemplate={async (rec) => {
            try {
              const created = await api.createCollectionTemplate(collectionId, {
                name: `${rec.title || 'Untitled'} Template`,
                from_note_id: rec.id,
              });
              await reloadTemplates();
              pushToast({ kind: 'success', message: `Saved template "${created.name}"` });
            } catch (err) {
              pushToast({ kind: 'error', message: `Save template failed: ${err instanceof Error ? err.message : String(err)}` });
            }
          }}
          onDeleteRecord={(rec) => void handleDeleteRecords([rec])}
          onAddProperty={() => {
            setSidePeekNoteId(null);
            setAddingProp(true);
          }}
          onClose={() => setSidePeekNoteId(null)}
        />
      )}
    </div>
  );
}

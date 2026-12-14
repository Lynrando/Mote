import React, { lazy, Suspense, useMemo, useState } from 'react';
import {
  ArrowDownUp,
  Calendar as CalendarIcon,
  Columns3,
  Layers,
  LayoutGrid,
  List,
  Plus,
  Search,
  Table2,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { useVirtualRows } from '../hooks/useVirtualRows';
import type { CollectionViewDef, NoteSummary, PropertyDefinition } from '../types/mote';
import { formatRelativeTime, unwrapPropValue } from '../utils/format';

const TABLE_ROW_HEIGHT = 40;
const LIST_ROW_HEIGHT = 44;

const NoteEditor = lazy(() => import('../editor/NoteEditor'));

interface SelectOption {
  id: string;
  label: string;
  color?: string;
}

function parseOptions(configJson: string): SelectOption[] {
  try {
    const parsed = JSON.parse(configJson || '{}') as { options?: SelectOption[] };
    return Array.isArray(parsed.options) ? parsed.options : [];
  } catch {
    return [];
  }
}

export default function CollectionView({
  collectionId,
  initialRecordId,
}: {
  collectionId: string;
  initialRecordId?: string;
}) {
  const { api, workspace, refreshWorkspace, pushToast, navigate, prefetchNote } = useWorkspace();

  const collection = workspace?.databases.find((d) => d.id === collectionId && !d.deleted_at) ?? null;
  const props = useMemo(
    () => (workspace?.properties || []).filter((p) => !p.deleted_at && p.database_id === collectionId),
    [collectionId, workspace?.properties],
  );
  const views = useMemo(
    () => (workspace?.views || []).filter((v) => !v.deleted_at && v.database_id === collectionId),
    [collectionId, workspace?.views],
  );
  const rawRecords = useMemo(
    () => (workspace?.notes || []).filter((n) => !n.deleted_at && n.database_id === collectionId),
    [collectionId, workspace?.notes],
  );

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

  const [activeViewType, setActiveViewType] = useState<CollectionViewDef['view_type']>(views[0]?.view_type || 'table');
  const [search, setSearch] = useState('');
  const [sortKey, setSortKey] = useState<{ field: string; dir: 'asc' | 'desc' } | null>(null);
  const [sidePeekNoteId, setSidePeekNoteId] = useState<string | null>(initialRecordId ?? null);
  const [addingProp, setAddingProp] = useState(false);
  const [newPropName, setNewPropName] = useState('');
  const [newPropType, setNewPropType] = useState<PropertyDefinition['type']>('select');
  const [calMonthOffset, setCalMonthOffset] = useState(0);

  const getCell = (noteId: string, propId: string): unknown => propValueMap.get(noteId)?.get(propId) ?? null;

  const records = useMemo(() => {
    const q = search.trim().toLowerCase();
    let list = rawRecords.filter((r) => {
      if (!q) return true;
      if ((r.title || '').toLowerCase().includes(q)) return true;
      for (const p of props) {
        const v = getCell(r.id, p.id);
        if (v != null && String(v).toLowerCase().includes(q)) return true;
      }
      return false;
    });
    if (sortKey) {
      list = [...list].sort((a, b) => {
        const va = sortKey.field === 'title' ? a.title || '' : String(getCell(a.id, sortKey.field) ?? '');
        const vb = sortKey.field === 'title' ? b.title || '' : String(getCell(b.id, sortKey.field) ?? '');
        const cmp = va.localeCompare(vb, undefined, { numeric: true });
        return sortKey.dir === 'asc' ? cmp : -cmp;
      });
    }
    return list;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rawRecords, search, sortKey, props, propValueMap]);

  const tableVirtual = useVirtualRows(records.length, TABLE_ROW_HEIGHT, 8);
  const listVirtual = useVirtualRows(records.length, LIST_ROW_HEIGHT, 8);

  const tableGridCols = useMemo(
    () => `minmax(220px, 2fr) ${props.map(() => 'minmax(140px, 1fr)').join(' ')} 44px`,
    [props],
  );
  const tableMinWidth = 220 + props.length * 140 + 44;

  if (!collection) {
    return (
      <div className="flex h-full items-center justify-center text-sm text-[var(--mote-muted)]">
        Collection not found.
      </div>
    );
  }

  const handleAddRecord = async (initialProps?: Record<string, unknown>) => {
    try {
      const created = await api.createCollectionRecord(collectionId, {
        title: 'Untitled',
        properties: initialProps,
      });
      await refreshWorkspace();
      setSidePeekNoteId(created.id);
    } catch (err) {
      pushToast({ kind: 'error', message: `Create record failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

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

  const handleAddProperty = async () => {
    const name = newPropName.trim();
    if (!name) return;
    try {
      const configJson =
        newPropType === 'select' || newPropType === 'multi_select' || newPropType === 'status'
          ? JSON.stringify({
              options: [
                { id: 'todo', label: 'To Do', color: 'slate' },
                { id: 'in_progress', label: 'In Progress', color: 'blue' },
                { id: 'done', label: 'Done', color: 'emerald' },
              ],
            })
          : '{}';
      await api.createCollectionProperty(collectionId, { name, type: newPropType, config_json: configJson });
      setNewPropName('');
      setAddingProp(false);
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Add property failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const groupProp = props.find((p) => p.type === 'status' || p.type === 'select') ?? null;
  const dateProp = props.find((p) => p.type === 'date') ?? null;

  const renderCellEditor = (rec: NoteSummary, p: PropertyDefinition) => {
    const val = getCell(rec.id, p.id);
    if (p.type === 'checkbox') {
      return (
        <input
          type="checkbox"
          checked={Boolean(val)}
          onChange={(e) => void handleCellUpdate(rec.id, p, e.target.checked)}
          className="h-4 w-4 accent-[var(--mote-accent)] cursor-pointer"
        />
      );
    }
    if (p.type === 'select' || p.type === 'status') {
      const opts = parseOptions(p.config_json);
      return (
        <select
          value={String(val ?? '')}
          onChange={(e) => void handleCellUpdate(rec.id, p, e.target.value || null)}
          className="w-full rounded-md bg-transparent py-0.5 text-xs outline-none cursor-pointer"
        >
          <option value="">—</option>
          {opts.map((o) => (
            <option key={o.id} value={o.label}>
              {o.label}
            </option>
          ))}
        </select>
      );
    }
    if (p.type === 'date') {
      return (
        <input
          type="date"
          value={String(val ?? '').slice(0, 10)}
          onChange={(e) => void handleCellUpdate(rec.id, p, e.target.value || null)}
          className="w-full bg-transparent text-xs outline-none"
        />
      );
    }
    if (p.type === 'created_time' || p.type === 'updated_time') {
      return <span className="text-xs text-[var(--mote-muted)]">{formatRelativeTime(p.type === 'created_time' ? rec.created_at : rec.updated_at)}</span>;
    }
    return (
      <input
        defaultValue={val != null ? String(val) : ''}
        onBlur={(e) => {
          const next = p.type === 'number' && e.target.value !== '' ? Number(e.target.value) : e.target.value;
          if (String(next) !== String(val ?? '')) void handleCellUpdate(rec.id, p, next);
        }}
        className="w-full bg-transparent text-xs outline-none focus:rounded focus:bg-[var(--mote-accent-soft)] focus:px-1"
      />
    );
  };

  // Calendar math
  const calBase = new Date();
  calBase.setDate(1);
  calBase.setMonth(calBase.getMonth() + calMonthOffset);
  const calYear = calBase.getFullYear();
  const calMonth = calBase.getMonth();
  const firstDow = new Date(calYear, calMonth, 1).getDay();
  const daysInMonth = new Date(calYear, calMonth + 1, 0).getDate();
  const calCells = Array.from({ length: firstDow + daysInMonth }, (_, i) => (i < firstDow ? null : i - firstDow + 1));

  return (
    <div className="relative flex h-full min-h-0 flex-1 overflow-hidden">
      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden px-6 pt-5 md:px-8">
        {/* Header */}
        <div className="mb-4 flex shrink-0 flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-indigo-500/14 text-indigo-500">
              <Layers className="h-5 w-5" />
            </div>
            <div>
              <h1 className="text-xl font-bold tracking-tight">{collection.name}</h1>
              {collection.description && <p className="text-xs text-[var(--mote-muted)]">{collection.description}</p>}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {/* View Switcher */}
            <div className="flex items-center rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] p-0.5 text-xs">
              {(
                [
                  ['table', 'Table', Table2],
                  ['board', 'Board', Columns3],
                  ['gallery', 'Gallery', LayoutGrid],
                  ['list', 'List', List],
                  ['calendar', 'Calendar', CalendarIcon],
                ] as const
              ).map(([vt, label, Icon]) => (
                <button
                  key={vt}
                  type="button"
                  onClick={() => setActiveViewType(vt)}
                  className={`inline-flex items-center gap-1 rounded-lg px-2.5 py-1 cursor-pointer ${
                    activeViewType === vt ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                  }`}
                >
                  <Icon className="h-3.5 w-3.5" />
                  {label}
                </button>
              ))}
            </div>

            <div className="flex items-center gap-1.5 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5">
              <Search className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
              <input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Filter records…"
                className="w-36 bg-transparent text-xs outline-none"
              />
            </div>

            <button
              type="button"
              onClick={() => setAddingProp(true)}
              className="inline-flex items-center gap-1 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5 text-xs cursor-pointer"
            >
              <Plus className="h-3.5 w-3.5" />
              Property
            </button>

            <button
              type="button"
              onClick={() => void handleAddRecord()}
              className="inline-flex items-center gap-1 rounded-xl bg-[var(--mote-accent)] px-3 py-1.5 text-xs font-medium text-white cursor-pointer"
            >
              <Plus className="h-3.5 w-3.5" />
              New
            </button>
          </div>
        </div>

        {/* Removable Sort Chip */}
        {sortKey && (
          <div className="mb-3 flex shrink-0 items-center gap-2">
            <span className="inline-flex items-center gap-1.5 rounded-full bg-[var(--mote-accent-soft)] px-2.5 py-0.5 text-xs text-[var(--mote-accent)]">
              <ArrowDownUp className="h-3 w-3" />
              Sorted by {sortKey.field === 'title' ? 'Title' : props.find((p) => p.id === sortKey.field)?.name} ({sortKey.dir})
              <button type="button" onClick={() => setSortKey(null)} className="cursor-pointer">
                <X className="h-3 w-3" />
              </button>
            </span>
          </div>
        )}

        {/* Inline Add Property Bar */}
        {addingProp && (
          <div className="mote-card mb-4 flex shrink-0 flex-wrap items-center gap-2 rounded-xl p-3 text-xs">
            <input
              autoFocus
              value={newPropName}
              onChange={(e) => setNewPropName(e.target.value)}
              placeholder="Property name…"
              className="rounded-lg border border-[var(--mote-border)] bg-transparent px-2.5 py-1 outline-none focus:border-[var(--mote-accent)]"
            />
            <select
              value={newPropType}
              onChange={(e) => setNewPropType(e.target.value as PropertyDefinition['type'])}
              className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2 py-1"
            >
              {['text', 'number', 'select', 'multi_select', 'status', 'date', 'checkbox', 'url', 'email', 'phone'].map((t) => (
                <option key={t} value={t}>
                  {t}
                </option>
              ))}
            </select>
            <button type="button" onClick={() => void handleAddProperty()} className="rounded-lg bg-[var(--mote-accent)] px-3 py-1 text-white cursor-pointer">
              Add
            </button>
            <button type="button" onClick={() => setAddingProp(false)} className="rounded-lg px-2 py-1 text-[var(--mote-muted)] cursor-pointer">
              Cancel
            </button>
          </div>
        )}

        {/* TABLE VIEW (Virtualized: O(viewport) DOM nodes, pinned header without sticky IOSurface bloat) */}
        {activeViewType === 'table' && (
          <div className="mote-card mb-5 flex min-h-0 flex-1 flex-col overflow-hidden rounded-2xl">
            <div className="flex min-h-0 flex-1 flex-col overflow-x-auto">
              <div className="flex min-h-0 flex-1 flex-col" style={{ minWidth: tableMinWidth }}>
                {/* Pinned Header Row */}
                <div
                  style={{ gridTemplateColumns: tableGridCols }}
                  className="grid shrink-0 items-center border-b border-[var(--mote-border)] bg-[var(--mote-surface-solid)] text-left text-xs"
                >
                  <button
                    type="button"
                    onClick={() =>
                      setSortKey((prev) =>
                        prev?.field === 'title' ? { field: 'title', dir: prev.dir === 'asc' ? 'desc' : 'asc' } : { field: 'title', dir: 'asc' },
                      )
                    }
                    className="cursor-pointer truncate px-4 py-2.5 text-left font-semibold text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
                  >
                    Title
                  </button>
                  {props.map((p) => (
                    <button
                      key={p.id}
                      type="button"
                      onClick={() =>
                        setSortKey((prev) =>
                          prev?.field === p.id ? { field: p.id, dir: prev.dir === 'asc' ? 'desc' : 'asc' } : { field: p.id, dir: 'asc' },
                        )
                      }
                      className="cursor-pointer truncate px-3 py-2.5 text-left font-semibold text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
                    >
                      {p.name}
                    </button>
                  ))}
                  <div className="px-2 py-2.5" />
                </div>

                {/* Virtualized Scrollable Body */}
                <div
                  ref={tableVirtual.containerRef}
                  onScroll={tableVirtual.onScroll}
                  data-mote-scroll="primary"
                  className="min-h-0 flex-1 overflow-y-auto"
                >
                  <div style={{ height: tableVirtual.virtual.totalHeight, position: 'relative' }}>
                    <div
                      style={{
                        transform: `translate3d(0, ${tableVirtual.virtual.offsetY}px, 0)`,
                        willChange: 'transform',
                      }}
                    >
                      {records.slice(tableVirtual.virtual.startIndex, tableVirtual.virtual.endIndex).map((rec) => (
                        <div
                          key={rec.id}
                          style={{ gridTemplateColumns: tableGridCols, height: TABLE_ROW_HEIGHT }}
                          onMouseEnter={() => void prefetchNote(rec.id)}
                          className="group grid items-center border-b border-[var(--mote-border)] text-xs hover:bg-[var(--mote-accent-soft)]/35"
                        >
                          <div className="truncate px-4 font-medium">
                            <button
                              type="button"
                              onClick={() => setSidePeekNoteId(rec.id)}
                              className="w-full truncate text-left hover:text-[var(--mote-accent)] cursor-pointer"
                            >
                              {rec.title || 'Untitled'}
                            </button>
                          </div>
                          {props.map((p) => (
                            <div key={p.id} className="min-w-0 px-3">
                              {renderCellEditor(rec, p)}
                            </div>
                          ))}
                          <div className="px-2 text-right">
                            <button
                              type="button"
                              onClick={async () => {
                                await api.deleteNote(rec.id);
                                await refreshWorkspace();
                                pushToast({
                                  kind: 'undo',
                                  message: `Deleted "${rec.title || 'Untitled'}"`,
                                  onUndo: async () => {
                                    await api.restoreNote(rec.id);
                                    await refreshWorkspace();
                                  },
                                });
                              }}
                              className="rounded p-1 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-red-500 cursor-pointer"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </button>
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}

        {/* BOARD VIEW */}
        {activeViewType === 'board' && (
          <div data-mote-scroll="primary" className="min-h-0 flex-1 overflow-y-auto pb-16">
            <div className="flex gap-3.5 overflow-x-auto pb-4">
              {(() => {
                const cols = groupProp ? parseOptions(groupProp.config_json).map((o) => o.label) : ['All'];
                const buckets = [...cols, ...(groupProp ? ['Ungrouped'] : [])];
                return buckets.map((colLabel) => {
                  const items = records.filter((r) => {
                    if (!groupProp) return true;
                    const val = String(getCell(r.id, groupProp.id) ?? '');
                    return colLabel === 'Ungrouped' ? !val || !cols.includes(val) : val === colLabel;
                  });
                  return (
                    <div
                      key={colLabel}
                      onDragOver={(e) => e.preventDefault()}
                      onDrop={(e) => {
                        e.preventDefault();
                        const noteId = e.dataTransfer.getData('text/mote-record');
                        if (noteId && groupProp) {
                          void handleCellUpdate(noteId, groupProp, colLabel === 'Ungrouped' ? null : colLabel);
                        }
                      }}
                      className="mote-card flex w-72 shrink-0 flex-col rounded-2xl p-3"
                    >
                      <div className="mb-2.5 flex items-center justify-between text-xs font-semibold">
                        <span>{colLabel}</span>
                        <span className="rounded-full bg-zinc-500/12 px-2 py-0.5 text-[11px] text-[var(--mote-muted)]">
                          {items.length}
                        </span>
                      </div>
                      <div className="space-y-2">
                        {items.map((rec) => (
                          <div
                            key={rec.id}
                            draggable
                            onDragStart={(e) => e.dataTransfer.setData('text/mote-record', rec.id)}
                            onMouseEnter={() => void prefetchNote(rec.id)}
                            onClick={() => setSidePeekNoteId(rec.id)}
                            style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 68px' }}
                            className="cursor-pointer rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-3 text-xs hover:border-[var(--mote-accent)]"
                          >
                            <div className="font-semibold">{rec.title || 'Untitled'}</div>
                            {rec.excerpt && <p className="mt-1 line-clamp-2 text-[11px] text-[var(--mote-muted)]">{rec.excerpt}</p>}
                          </div>
                        ))}
                        <button
                          type="button"
                          onClick={() =>
                            void handleAddRecord(
                              groupProp && colLabel !== 'Ungrouped' ? { [groupProp.name]: colLabel } : undefined,
                            )
                          }
                          className="flex w-full items-center gap-1 rounded-lg px-2 py-1.5 text-xs text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-accent)] cursor-pointer"
                        >
                          <Plus className="h-3.5 w-3.5" /> Add card
                        </button>
                      </div>
                    </div>
                  );
                });
              })()}
            </div>
          </div>
        )}

        {/* GALLERY VIEW */}
        {activeViewType === 'gallery' && (
          <div data-mote-scroll="primary" className="min-h-0 flex-1 overflow-y-auto pb-16">
            <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
              {records.map((rec) => (
                <div
                  key={rec.id}
                  onMouseEnter={() => void prefetchNote(rec.id)}
                  onClick={() => setSidePeekNoteId(rec.id)}
                  style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 180px' }}
                  className="mote-card cursor-pointer overflow-hidden rounded-2xl transition-transform hover:-translate-y-0.5 hover:border-[var(--mote-accent)]"
                >
                  <div className="h-28 bg-gradient-to-br from-blue-500/12 to-indigo-500/12">
                    {rec.cover_blob_hash && (
                      <img src={api.blobUrl(rec.cover_blob_hash, 400)} alt="" loading="lazy" className="h-full w-full object-cover" />
                    )}
                  </div>
                  <div className="p-3.5">
                    <div className="truncate text-sm font-semibold">{rec.title || 'Untitled'}</div>
                    <div className="mt-1.5 flex flex-wrap gap-1">
                      {props.slice(0, 3).map((p) => {
                        const v = getCell(rec.id, p.id);
                        if (v == null || v === '') return null;
                        return (
                          <span key={p.id} className="rounded-md bg-zinc-500/12 px-1.5 py-0.5 text-[10px]">
                            {String(v)}
                          </span>
                        );
                      })}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {/* LIST VIEW (Virtualized) */}
        {activeViewType === 'list' && (
          <div className="mote-card mb-5 flex min-h-0 flex-1 flex-col overflow-hidden rounded-2xl">
            <div
              ref={listVirtual.containerRef}
              onScroll={listVirtual.onScroll}
              data-mote-scroll="primary"
              className="min-h-0 flex-1 overflow-y-auto"
            >
              <div style={{ height: listVirtual.virtual.totalHeight, position: 'relative' }}>
                <div
                  style={{
                    transform: `translate3d(0, ${listVirtual.virtual.offsetY}px, 0)`,
                    willChange: 'transform',
                  }}
                >
                  {records.slice(listVirtual.virtual.startIndex, listVirtual.virtual.endIndex).map((rec) => (
                    <div
                      key={rec.id}
                      style={{ height: LIST_ROW_HEIGHT }}
                      onMouseEnter={() => void prefetchNote(rec.id)}
                      onClick={() => setSidePeekNoteId(rec.id)}
                      className="flex cursor-pointer items-center justify-between border-b border-[var(--mote-border)] px-4 text-sm hover:bg-[var(--mote-accent-soft)]/40"
                    >
                      <span className="truncate font-medium">{rec.title || 'Untitled'}</span>
                      <div className="flex shrink-0 items-center gap-2 text-xs text-[var(--mote-muted)]">
                        {props.slice(0, 3).map((p) => {
                          const v = getCell(rec.id, p.id);
                          return v ? (
                            <span key={p.id} className="rounded bg-zinc-500/10 px-2 py-0.5">
                              {String(v)}
                            </span>
                          ) : null;
                        })}
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          </div>
        )}

        {/* CALENDAR VIEW */}
        {activeViewType === 'calendar' && (
          <div data-mote-scroll="primary" className="min-h-0 flex-1 overflow-y-auto pb-16">
            <div className="mote-card rounded-2xl p-4">
              <div className="mb-3 flex items-center justify-between">
                <div className="text-sm font-semibold">
                  {calBase.toLocaleDateString('en-US', { month: 'long', year: 'numeric' })}
                </div>
                <div className="flex items-center gap-1 text-xs">
                  <button type="button" onClick={() => setCalMonthOffset((m) => m - 1)} className="rounded-lg border border-[var(--mote-border)] px-2 py-1 cursor-pointer">
                    ←
                  </button>
                  <button type="button" onClick={() => setCalMonthOffset(0)} className="rounded-lg border border-[var(--mote-border)] px-2 py-1 cursor-pointer">
                    Today
                  </button>
                  <button type="button" onClick={() => setCalMonthOffset((m) => m + 1)} className="rounded-lg border border-[var(--mote-border)] px-2 py-1 cursor-pointer">
                    →
                  </button>
                </div>
              </div>
              <div className="grid grid-cols-7 gap-1 text-center text-[11px] font-semibold text-[var(--mote-muted)]">
                {['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'].map((d) => (
                  <div key={d} className="py-1">
                    {d}
                  </div>
                ))}
              </div>
              <div className="grid grid-cols-7 gap-1">
                {calCells.map((day, idx) => {
                  const iso = day ? `${calYear}-${String(calMonth + 1).padStart(2, '0')}-${String(day).padStart(2, '0')}` : '';
                  const dayRecs = day
                    ? records.filter((r) => {
                        const dv = dateProp ? String(getCell(r.id, dateProp.id) ?? '') : new Date(r.created_at).toISOString();
                        return dv.startsWith(iso);
                      })
                    : [];
                  return (
                    <div key={idx} className="min-h-24 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-1.5 text-left">
                      {day && <div className="text-[11px] font-medium text-[var(--mote-muted)]">{day}</div>}
                      <div className="mt-1 space-y-1">
                        {dayRecs.map((r) => (
                          <button
                            key={r.id}
                            type="button"
                            onMouseEnter={() => void prefetchNote(r.id)}
                            onClick={() => setSidePeekNoteId(r.id)}
                            className="block w-full truncate rounded bg-[var(--mote-accent-soft)] px-1.5 py-0.5 text-left text-[11px] text-[var(--mote-accent)] cursor-pointer"
                          >
                            {r.title || 'Untitled'}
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

      {/* Resizable In-Place Side-Peek Drawer */}
      {sidePeekNoteId && (
        <aside className="mote-chrome flex h-full w-[480px] max-w-[55vw] shrink-0 flex-col border-l border-[var(--mote-border)] shadow-2xl">
          <div className="flex items-center justify-between border-b border-[var(--mote-border)] px-3.5 py-2 text-xs">
            <button
              type="button"
              onClick={() => navigate({ kind: 'note', noteId: sidePeekNoteId })}
              className="font-medium text-[var(--mote-accent)] hover:underline cursor-pointer"
            >
              Open full page →
            </button>
            <button
              type="button"
              onClick={() => setSidePeekNoteId(null)}
              className="rounded-md p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
          <div className="min-h-0 flex-1 overflow-hidden">
            <Suspense fallback={<div className="p-6 text-xs text-[var(--mote-muted)]">Loading…</div>}>
              <NoteEditor noteId={sidePeekNoteId} compact />
            </Suspense>
          </div>
        </aside>
      )}
    </div>
  );
}

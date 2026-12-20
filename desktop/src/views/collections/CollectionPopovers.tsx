import React, { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  ArrowDown,
  ArrowDownUp,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  Calendar as CalendarIcon,
  Columns3,
  Copy,
  Eye,
  EyeOff,
  Filter,
  LayoutGrid,
  List,
  Plus,
  Table2,
  Trash2,
  X,
} from 'lucide-react';
import type { CollectionViewDef, PropertyDefinition } from '../../types/mote';
import { Checkbox } from '../../components/Checkbox';
import {
  PROPERTY_TYPES,
  SEMANTIC_COLORS,
  SYS_PROP_CREATED,
  SYS_PROP_EDITED,
  SYS_PROP_TAGS,
  SYS_PROP_TITLE,
  buildPropertyConfigObject,
  getOperatorsForField,
  parsePropertyConfig,
  type PropertyVisibility,
  type SelectOption,
  type ViewFilterConfig,
  type ViewFilterRule,
  type ViewSortRule,
  type VisiblePropsConfig,
} from './collectionQuery';

function useDismiss(open: boolean, onClose: () => void, ref: React.RefObject<HTMLDivElement | null>) {
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) onClose();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [onClose, open, ref]);
}

const VIEW_LAYOUTS: Array<{
  type: CollectionViewDef['view_type'];
  label: string;
  desc: string;
  Icon: typeof Table2;
}> = [
  { type: 'table', label: 'Table', desc: 'Spreadsheet grid', Icon: Table2 },
  { type: 'board', label: 'Board', desc: 'Kanban columns', Icon: Columns3 },
  { type: 'gallery', label: 'Gallery', desc: 'Visual cards', Icon: LayoutGrid },
  { type: 'list', label: 'List', desc: 'Compact rows', Icon: List },
  { type: 'calendar', label: 'Calendar', desc: 'Monthly dates', Icon: CalendarIcon },
];

/* -------------------------------------------------------------------------- */
/* Add View Popover (2-column visual miniature layout cards)                  */
/* -------------------------------------------------------------------------- */
export function AddViewPopover({
  anchorRect,
  onCreate,
  onClose,
}: {
  anchorRect?: DOMRect | null;
  onCreate: (name: string, type: CollectionViewDef['view_type']) => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement | null>(null);
  const [name, setName] = useState('');
  const [layout, setLayout] = useState<CollectionViewDef['view_type']>('table');
  useDismiss(true, onClose, ref);

  const submit = () => {
    const label = name.trim() || VIEW_LAYOUTS.find((l) => l.type === layout)?.label || 'View';
    onCreate(label, layout);
    onClose();
  };

  const w = 288;
  const body = (
    <div
      ref={ref}
      data-mote-child-overlay="true"
      onMouseDown={(e) => e.stopPropagation()}
      style={
        anchorRect
          ? {
              left: Math.max(12, Math.min(anchorRect.left, window.innerWidth - w - 12)),
              top: Math.min(anchorRect.bottom + 8, window.innerHeight - 280),
              width: w,
            }
          : { width: w }
      }
      className={`mote-glass-popover mote-pop-in z-[75] rounded-[18px] p-3 text-xs ${
        anchorRect ? 'fixed' : 'absolute left-0 top-full mt-1.5'
      }`}
    >
      <div className="mb-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
        New Saved View
      </div>
      <input
        autoFocus
        value={name}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            submit();
          }
        }}
        placeholder="View name (optional)…"
        className="mote-field-pill mb-2.5 h-[32px] w-full px-3.5 text-xs"
      />
      <div className="grid grid-cols-2 gap-1.5">
        {VIEW_LAYOUTS.map(({ type, label, desc, Icon }) => (
          <button
            key={type}
            type="button"
            onClick={() => setLayout(type)}
            className={`flex items-start gap-2 rounded-[10px] p-2 text-left transition-[border-color,background-color,color,box-shadow] cursor-pointer ${
              layout === type
                ? 'border border-[var(--mote-accent)]/48 bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] shadow-[inset_0_1px_0_rgba(255,255,255,0.42),0_2px_8px_-2px_rgba(0,122,255,0.18)]'
                : 'mote-glass-well hover:border-[var(--mote-border-strong)]'
            }`}
          >
            <Icon className="mt-0.5 h-4 w-4 shrink-0" />
            <span className="min-w-0">
              <span className="block font-semibold leading-tight">{label}</span>
              <span className="block truncate text-[10px] opacity-75">{desc}</span>
            </span>
          </button>
        ))}
      </div>
      <div className="mt-3 flex justify-end gap-1.5">
        <button
          type="button"
          onClick={onClose}
          className="mote-glass-btn inline-flex h-[28px] items-center rounded-full px-3.5 text-[12px] font-medium cursor-pointer"
        >
          Cancel
        </button>
        <button
          type="button"
          onClick={submit}
          className="mote-glass-accent inline-flex h-[28px] items-center rounded-full px-3.5 text-[12px] font-medium cursor-pointer"
        >
          Create View
        </button>
      </div>
    </div>
  );
  return anchorRect && typeof document !== 'undefined' ? createPortal(body, document.body) : body;
}

/* -------------------------------------------------------------------------- */
/* View Options Popover (Rename, Switch Layout, Group By, Duplicate, Reorder) */
/* -------------------------------------------------------------------------- */
export function ViewOptionsPopover({
  anchorRect,
  view,
  viewIndex,
  viewCount,
  groupableProps,
  filterConfig,
  onRename,
  onChangeLayout,
  onChangeGroupBy,
  onToggleHideEmpty,
  onDuplicate,
  onMove,
  onDelete,
  onClose,
}: {
  anchorRect?: DOMRect | null;
  view: CollectionViewDef;
  viewIndex: number;
  viewCount: number;
  groupableProps: PropertyDefinition[];
  filterConfig: ViewFilterConfig;
  onRename: (name: string) => void;
  onChangeLayout: (type: CollectionViewDef['view_type']) => void;
  onChangeGroupBy: (propId: string) => void;
  onToggleHideEmpty: () => void;
  onDuplicate: () => void;
  onMove: (delta: -1 | 1) => void;
  onDelete: () => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement | null>(null);
  const [name, setName] = useState(view.name);
  useDismiss(true, onClose, ref);

  const commitName = () => {
    const trimmed = name.trim();
    if (trimmed && trimmed !== view.name) onRename(trimmed);
  };

  const w = 256;
  const body = (
    <div
      ref={ref}
      data-mote-child-overlay="true"
      onMouseDown={(e) => e.stopPropagation()}
      style={
        anchorRect
          ? {
              left: Math.max(12, Math.min(anchorRect.left, window.innerWidth - w - 12)),
              top: Math.min(anchorRect.bottom + 8, window.innerHeight - 320),
              width: w,
            }
          : { width: w }
      }
      className={`mote-glass-popover mote-pop-in z-[75] rounded-[18px] p-2.5 text-xs ${
        anchorRect ? 'fixed' : 'absolute left-0 top-full mt-1.5'
      }`}
    >
      <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
        View Name
      </div>
      <input
        value={name}
        onChange={(e) => setName(e.target.value)}
        onBlur={commitName}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            commitName();
            onClose();
          }
        }}
        className="mote-field-pill mb-2.5 h-[32px] w-full px-3.5 text-xs"
      />

      <div className="mb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
        Layout
      </div>
      <div className="mb-2.5 grid grid-cols-5 gap-1">
        {VIEW_LAYOUTS.map(({ type, label, Icon }) => (
          <button
            key={type}
            type="button"
            title={label}
            onClick={() => onChangeLayout(type)}
            className={`flex flex-col items-center gap-0.5 rounded-[10px] border py-1.5 transition-colors cursor-pointer ${
              view.view_type === type
                ? 'border-[var(--mote-accent)]/40 bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                : 'border-transparent bg-black/[0.025] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] dark:bg-white/[0.035]'
            }`}
          >
            <Icon className="h-3.5 w-3.5" />
          </button>
        ))}
      </div>

      {view.view_type === 'board' && (
        <div className="mb-2.5 space-y-1.5 border-t border-[var(--mote-border)] pt-2">
          <label className="block text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            Group by
          </label>
          <select
            value={filterConfig.groupBy || groupableProps[0]?.id || ''}
            onChange={(e) => onChangeGroupBy(e.target.value)}
            className="mote-field-pill h-[30px] w-full px-3 text-xs"
          >
            {groupableProps.map((p) => (
              <option key={p.id} value={p.id}>{p.name}</option>
            ))}
          </select>
          <label className="flex items-center justify-between pt-1 cursor-pointer">
            <span>Hide empty groups</span>
            <Checkbox
              checked={Boolean(filterConfig.hideEmptyGroups)}
              onChange={onToggleHideEmpty}
            />
          </label>
        </div>
      )}

      <div className="space-y-0.5 border-t border-[var(--mote-border)] pt-1.5">
        <button
          type="button"
          onClick={() => {
            onDuplicate();
            onClose();
          }}
          className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Duplicate view
        </button>
        <div className="flex gap-1">
          <button
            type="button"
            disabled={viewIndex <= 0}
            onClick={() => onMove(-1)}
            className="flex flex-1 items-center justify-center gap-1 rounded-lg px-2 py-1.5 hover:bg-[var(--mote-accent-soft)] disabled:opacity-35 cursor-pointer"
          >
            <ArrowLeft className="h-3.5 w-3.5" /> Left
          </button>
          <button
            type="button"
            disabled={viewIndex >= viewCount - 1}
            onClick={() => onMove(1)}
            className="flex flex-1 items-center justify-center gap-1 rounded-lg px-2 py-1.5 hover:bg-[var(--mote-accent-soft)] disabled:opacity-35 cursor-pointer"
          >
            Right <ArrowRight className="h-3.5 w-3.5" />
          </button>
        </div>
        {viewCount > 1 && (
          <button
            type="button"
            onClick={() => {
              onDelete();
              onClose();
            }}
            className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
          >
            <Trash2 className="h-3.5 w-3.5" /> Delete view
          </button>
        )}
      </div>
    </div>
  );
  return anchorRect && typeof document !== 'undefined' ? createPortal(body, document.body) : body;
}

/* -------------------------------------------------------------------------- */
/* Multi-Rule Filter Popover (AND / OR across all 12 types + System fields)   */
/* -------------------------------------------------------------------------- */
export function FilterPopover({
  props,
  config,
  onChange,
  onClose,
}: {
  props: PropertyDefinition[];
  config: ViewFilterConfig;
  onChange: (next: ViewFilterConfig) => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement | null>(null);
  useDismiss(true, onClose, ref);

  const fieldOptions: Array<{ id: string; label: string }> = [
    { id: SYS_PROP_TITLE, label: 'Title' },
    { id: SYS_PROP_TAGS, label: '#Tags' },
    ...props.map((p) => ({ id: p.id, label: p.name })),
    { id: SYS_PROP_CREATED, label: 'Created' },
    { id: SYS_PROP_EDITED, label: 'Last edited' },
  ];

  const addRule = () => {
    const defaultField = props[0]?.id || SYS_PROP_TITLE;
    const ops = getOperatorsForField(defaultField, props);
    const rule: ViewFilterRule = {
      id: `r_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
      prop: defaultField,
      op: ops[0]?.op || 'contains',
      value: '',
    };
    onChange({ ...config, rules: [...config.rules, rule] });
  };

  const updateRule = (id: string, patch: Partial<ViewFilterRule>) => {
    onChange({
      ...config,
      rules: config.rules.map((r) => {
        if (r.id !== id) return r;
        const next = { ...r, ...patch };
        if (patch.prop && patch.prop !== r.prop) {
          const ops = getOperatorsForField(patch.prop, props);
          next.op = ops[0]?.op || 'contains';
          next.value = '';
        }
        return next;
      }),
    });
  };

  return (
    <div ref={ref} data-mote-child-overlay="true" className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-1.5 w-[440px] max-w-[92vw] rounded-[18px] p-3 text-xs">
      <div className="mb-2 flex items-center justify-between">
        <div className="flex items-center gap-2 font-semibold">
          <Filter className="h-3.5 w-3.5 text-[var(--mote-accent)]" />
          <span>Filters</span>
          {config.rules.length > 1 && (
            <div className="inline-flex rounded-md border border-[var(--mote-border)] p-0.5 text-[10px]">
              {(['and', 'or'] as const).map((m) => (
                <button
                  key={m}
                  type="button"
                  onClick={() => onChange({ ...config, match: m })}
                  className={`rounded px-1.5 py-0.5 uppercase cursor-pointer ${
                    config.match === m ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'
                  }`}
                >
                  {m}
                </button>
              ))}
            </div>
          )}
        </div>
        {config.rules.length > 0 && (
          <button
            type="button"
            onClick={() => onChange({ ...config, rules: [] })}
            className="text-[11px] text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
          >
            Clear all
          </button>
        )}
      </div>

      <div className="space-y-1.5">
        {config.rules.map((rule) => {
          const ops = getOperatorsForField(rule.prop, props);
          const normalizedOp =
            rule.op === 'eq' && ops.some((o) => o.op === 'is')
              ? 'is'
              : rule.op === 'neq' && ops.some((o) => o.op === 'is_not')
                ? 'is_not'
                : rule.op;
          const curOp = ops.find((o) => o.op === normalizedOp) || ops[0];
          const propDef = props.find((p) => p.id === rule.prop);
          const isSelectProp = propDef && (propDef.type === 'select' || propDef.type === 'status' || propDef.type === 'multi_select');
          const isDateField =
            rule.prop === SYS_PROP_CREATED ||
            rule.prop === SYS_PROP_EDITED ||
            propDef?.type === 'date' ||
            propDef?.type === 'created_time' ||
            propDef?.type === 'updated_time';
          const opts = isSelectProp ? parsePropertyConfig(propDef.config_json).options : [];
          const selectVal = isSelectProp
            ? (opts.find((o) => o.id === rule.value || o.label.toLowerCase() === rule.value.toLowerCase())?.id ?? rule.value)
            : rule.value;

          return (
            <div key={rule.id} className="flex items-center gap-1.5">
              <select
                value={rule.prop}
                onChange={(e) => updateRule(rule.id, { prop: e.target.value })}
                className="mote-field-pill h-[30px] w-28 px-3 text-xs"
              >
                {fieldOptions.map((f) => (
                  <option key={f.id} value={f.id}>{f.label}</option>
                ))}
              </select>

              <select
                value={curOp?.op || normalizedOp}
                onChange={(e) => updateRule(rule.id, { op: e.target.value })}
                className="mote-field-pill h-[30px] w-28 px-3 text-xs"
              >
                {ops.map((o) => (
                  <option key={o.op} value={o.op}>{o.label}</option>
                ))}
              </select>

              {curOp?.needsValue && (
                isSelectProp ? (
                  <select
                    value={selectVal}
                    onChange={(e) => updateRule(rule.id, { value: e.target.value })}
                    className="mote-field-pill h-[30px] min-w-0 flex-1 px-3 text-xs"
                  >
                    <option value="">Any…</option>
                    {opts.map((o) => (
                      <option key={o.id} value={o.id}>{o.label}</option>
                    ))}
                  </select>
                ) : isDateField ? (
                  <input
                    type="date"
                    value={rule.value.slice(0, 10)}
                    onChange={(e) => updateRule(rule.id, { value: e.target.value })}
                    className="mote-field-pill h-[30px] min-w-0 flex-1 px-3 text-xs"
                  />
                ) : (
                  <input
                    value={rule.value}
                    onChange={(e) => updateRule(rule.id, { value: e.target.value })}
                    placeholder="Value…"
                    className="mote-field-pill h-[30px] min-w-0 flex-1 px-3 text-xs"
                  />
                )
              )}

              <button
                type="button"
                onClick={() => onChange({ ...config, rules: config.rules.filter((x) => x.id !== rule.id) })}
                className="rounded p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          );
        })}
      </div>

      <button
        type="button"
        onClick={addRule}
        className="mt-2.5 inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
      >
        <Plus className="h-3.5 w-3.5" /> Add filter rule
      </button>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Multi-Rule Sort Popover                                                    */
/* -------------------------------------------------------------------------- */
export function SortPopover({
  props,
  sorts,
  onChange,
  onClose,
}: {
  props: PropertyDefinition[];
  sorts: ViewSortRule[];
  onChange: (next: ViewSortRule[]) => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement | null>(null);
  useDismiss(true, onClose, ref);

  const fields: Array<{ id: string; label: string }> = [
    { id: SYS_PROP_TITLE, label: 'Title' },
    ...props.map((p) => ({ id: p.id, label: p.name })),
    { id: SYS_PROP_CREATED, label: 'Created' },
    { id: SYS_PROP_EDITED, label: 'Last edited' },
  ];

  const addSort = () => {
    const unused = fields.find((f) => !sorts.some((s) => s.prop === f.id)) || fields[0];
    onChange([...sorts, { prop: unused.id, dir: 'asc' }]);
  };

  return (
    <div ref={ref} data-mote-child-overlay="true" className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-1.5 w-76 rounded-[18px] p-3 text-xs">
      <div className="mb-2 flex items-center justify-between">
        <span className="inline-flex items-center gap-1.5 font-semibold">
          <ArrowDownUp className="h-3.5 w-3.5 text-[var(--mote-accent)]" /> Sort
        </span>
        {sorts.length > 0 && (
          <button
            type="button"
            onClick={() => onChange([])}
            className="text-[11px] text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
          >
            Clear all
          </button>
        )}
      </div>

      <div className="space-y-1.5">
        {sorts.map((rule, idx) => (
          <div key={`${rule.prop}-${idx}`} className="flex items-center gap-1.5">
            <select
              value={rule.prop}
              onChange={(e) =>
                onChange(sorts.map((s, i) => (i === idx ? { ...s, prop: e.target.value } : s)))
              }
              className="mote-field-pill h-[30px] min-w-0 flex-1 px-3 text-xs"
            >
              {fields.map((f) => (
                <option key={f.id} value={f.id}>{f.label}</option>
              ))}
            </select>
            <select
              value={rule.dir}
              onChange={(e) =>
                onChange(sorts.map((s, i) => (i === idx ? { ...s, dir: e.target.value as 'asc' | 'desc' } : s)))
              }
              className="mote-field-pill h-[30px] w-24 px-3 text-xs"
            >
              <option value="asc">Asc</option>
              <option value="desc">Desc</option>
            </select>
            <button
              type="button"
              onClick={() => onChange(sorts.filter((_, i) => i !== idx))}
              className="rounded p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        ))}
      </div>

      <button
        type="button"
        onClick={addSort}
        className="mt-2.5 inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
      >
        <Plus className="h-3.5 w-3.5" /> Add sort
      </button>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Properties Visibility & Reorder Popover                                    */
/* -------------------------------------------------------------------------- */
export function PropertiesPopover({
  props,
  config,
  onChange,
  onEditProperty,
  onAddProperty,
  onClose,
}: {
  props: PropertyDefinition[];
  config: VisiblePropsConfig;
  onChange: (next: VisiblePropsConfig) => void;
  onEditProperty: (prop: PropertyDefinition) => void;
  onAddProperty: () => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement | null>(null);
  useDismiss(true, onClose, ref);

  const orderedProps = config.order
    .map((id) => props.find((p) => p.id === id))
    .filter((p): p is PropertyDefinition => Boolean(p));
  for (const p of props) {
    if (!orderedProps.some((x) => x.id === p.id)) orderedProps.push(p);
  }

  const toggleVis = (id: string) => {
    const isHidden = config.hidden.includes(id);
    const hidden = isHidden ? config.hidden.filter((x) => x !== id) : [...config.hidden, id];
    onChange({ ...config, hidden });
  };

  const move = (idx: number, delta: -1 | 1) => {
    const target = idx + delta;
    if (target < 0 || target >= orderedProps.length) return;
    const ids = orderedProps.map((p) => p.id);
    const [m] = ids.splice(idx, 1);
    ids.splice(target, 0, m);
    onChange({ ...config, order: ids });
  };

  return (
    <div ref={ref} data-mote-child-overlay="true" className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-1.5 w-64 rounded-[18px] p-2.5 text-xs">
      <div className="mb-2 flex items-center justify-between">
        <span className="font-semibold">Properties in view</span>
        <button
          type="button"
          onClick={() => {
            onClose();
            onAddProperty();
          }}
          className="inline-flex items-center gap-0.5 text-[11px] text-[var(--mote-accent)] hover:underline cursor-pointer"
        >
          <Plus className="h-3 w-3" /> New
        </button>
      </div>

      <div className="max-h-64 space-y-0.5 overflow-y-auto">
        {orderedProps.map((p, idx) => {
          const isHidden = config.hidden.includes(p.id);
          return (
            <div key={p.id} className="flex items-center justify-between gap-1 rounded-lg px-1.5 py-1 hover:bg-zinc-500/8">
              <button
                type="button"
                onClick={() => {
                  onClose();
                  onEditProperty(p);
                }}
                className={`min-w-0 flex-1 truncate text-left cursor-pointer ${isHidden ? 'text-[var(--mote-muted)] line-through' : ''}`}
              >
                {p.name}
              </button>
              <div className="flex shrink-0 items-center gap-0.5">
                <button
                  type="button"
                  disabled={idx === 0}
                  onClick={() => move(idx, -1)}
                  className="rounded p-0.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] disabled:opacity-30 cursor-pointer"
                >
                  <ArrowUp className="h-3 w-3" />
                </button>
                <button
                  type="button"
                  disabled={idx === orderedProps.length - 1}
                  onClick={() => move(idx, 1)}
                  className="rounded p-0.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] disabled:opacity-30 cursor-pointer"
                >
                  <ArrowDown className="h-3 w-3" />
                </button>
                <button
                  type="button"
                  title={isHidden ? 'Show in view' : 'Hide in view'}
                  onClick={() => toggleVis(p.id)}
                  className="rounded p-0.5 text-[var(--mote-muted)] hover:text-[var(--mote-accent)] cursor-pointer"
                >
                  {isHidden ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                </button>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Edit Property Modal / Popover (Rename, 12 types, Visibility, Option CRUD)  */
/* -------------------------------------------------------------------------- */
export function EditPropertyModal({
  prop,
  onSave,
  onDelete,
  onClose,
}: {
  prop: PropertyDefinition;
  onSave: (patch: { name: string; type: PropertyDefinition['type']; configObj: Record<string, unknown>; visibility: PropertyVisibility }) => Promise<void>;
  onDelete: () => Promise<void>;
  onClose: () => void;
}) {
  const parsed = parsePropertyConfig(prop.config_json);
  const [name, setName] = useState(prop.name);
  const [type, setType] = useState<PropertyDefinition['type']>(prop.type);
  const [visibility, setVisibility] = useState<PropertyVisibility>(parsed.visibility);
  const [options, setOptions] = useState<SelectOption[]>(parsed.options);
  const [newOptLabel, setNewOptLabel] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose]);

  const hasOptions = type === 'select' || type === 'multi_select' || type === 'status';

  const addOption = () => {
    const lbl = newOptLabel.trim();
    if (!lbl) return;
    const id = `opt_${Date.now().toString(36)}_${lbl.toLowerCase().replace(/\W+/g, '_').slice(0, 14)}`;
    const color = SEMANTIC_COLORS[options.length % SEMANTIC_COLORS.length].id;
    setOptions((prev) => [
      ...prev,
      { id, label: lbl, color, group: type === 'status' ? 'in_progress' : undefined },
    ]);
    setNewOptLabel('');
  };

  const handleSave = async () => {
    if (!name.trim() || saving) return;
    setSaving(true);
    try {
      const configObj = buildPropertyConfigObject(parsed.raw, {
        visibility,
        options: hasOptions ? options : undefined,
      });
      await onSave({ name: name.trim(), type, configObj, visibility });
      onClose();
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="mote-scrim mote-fade-in fixed inset-0 z-[80] flex items-center justify-center p-4" onClick={onClose}>
      <div
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-sheet mote-sheet-in max-h-[84vh] w-full max-w-md overflow-y-auto rounded-[24px] p-5 text-xs"
      >
        <div className="mb-4 flex items-center justify-between">
          <span className="text-sm font-semibold">Edit Property</span>
          <button type="button" onClick={onClose} className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
            <X className="h-4 w-4" />
          </button>
        </div>

        <label className="mb-1 block text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
          Name
        </label>
        <input
          value={name}
          onChange={(e) => setName(e.target.value)}
          className="mote-field-pill mb-3 h-[34px] w-full px-3.5 text-xs"
        />

        <label className="mb-1 block text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
          Property Type
        </label>
        <div className="mb-3 grid grid-cols-3 gap-1">
          {PROPERTY_TYPES.map((pt) => (
            <button
              key={pt.type}
              type="button"
              onClick={() => setType(pt.type)}
              className={`rounded-[9px] border px-2 py-1.5 text-left text-[11px] transition-colors cursor-pointer ${
                type === pt.type
                  ? 'border-[var(--mote-accent)]/40 bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                  : 'border-transparent bg-black/[0.025] hover:bg-[var(--mote-wash-hover)] dark:bg-white/[0.035]'
              }`}
            >
              {pt.label}
            </button>
          ))}
        </div>

        <label className="mb-1 block text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
          Record Page Visibility
        </label>
        <div className="mb-3 grid grid-cols-3 gap-1">
          {(
            [
              ['always_show', 'Always show'],
              ['hide_when_empty', 'Hide when empty'],
              ['always_hide', 'Always hide'],
            ] as const
          ).map(([v, label]) => (
            <button
              key={v}
              type="button"
              onClick={() => setVisibility(v)}
              className={`rounded-[9px] border px-2 py-1.5 text-center text-[11px] transition-colors cursor-pointer ${
                visibility === v
                  ? 'border-[var(--mote-accent)]/40 bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                  : 'border-transparent bg-black/[0.025] hover:bg-[var(--mote-wash-hover)] dark:bg-white/[0.035]'
              }`}
            >
              {label}
            </button>
          ))}
        </div>

        {hasOptions && (
          <div className="mb-4">
            <label className="mb-1.5 block text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Options ({options.length})
            </label>
            <div className="space-y-1.5">
              {options.map((opt, idx) => (
                <div key={opt.id} className="mote-field-pill flex h-[32px] items-center gap-1.5 px-3">
                  {/* Color dot cycle */}
                  <div className="flex items-center gap-0.5">
                    {SEMANTIC_COLORS.map((c) => (
                      <button
                        key={c.id}
                        type="button"
                        title={c.label}
                        onClick={() =>
                          setOptions((prev) => prev.map((o, i) => (i === idx ? { ...o, color: c.id } : o)))
                        }
                        className={`h-3 w-3 rounded-full ${c.dot} cursor-pointer ${
                          opt.color === c.id ? 'ring-1 ring-[var(--mote-fg)] ring-offset-1' : 'opacity-40 hover:opacity-100'
                        }`}
                      />
                    ))}
                  </div>
                  <input
                    value={opt.label}
                    onChange={(e) =>
                      setOptions((prev) => prev.map((o, i) => (i === idx ? { ...o, label: e.target.value } : o)))
                    }
                    className="min-w-0 flex-1 bg-transparent text-xs outline-none"
                  />
                  {type === 'status' && (
                    <select
                      value={opt.group || 'in_progress'}
                      onChange={(e) =>
                        setOptions((prev) => prev.map((o, i) => (i === idx ? { ...o, group: e.target.value } : o)))
                      }
                      className="mote-field-pill h-[22px] px-2 text-[10px]"
                    >
                      <option value="to_do">To-do</option>
                      <option value="in_progress">In progress</option>
                      <option value="complete">Complete</option>
                    </select>
                  )}
                  <button
                    type="button"
                    onClick={() => setOptions((prev) => prev.filter((_, i) => i !== idx))}
                    className="rounded p-0.5 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </div>
              ))}
              <div className="flex items-center gap-1.5">
                <input
                  value={newOptLabel}
                  onChange={(e) => setNewOptLabel(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      addOption();
                    }
                  }}
                  placeholder="New option label…"
                  className="mote-field-pill h-[30px] min-w-0 flex-1 px-3 text-xs"
                />
                <button
                  type="button"
                  onClick={addOption}
                  className="mote-glass-btn h-[30px] rounded-full px-3 text-xs font-medium text-[var(--mote-accent)] cursor-pointer"
                >
                  + Add
                </button>
              </div>
            </div>
          </div>
        )}

        <div className="flex items-center justify-between border-t border-[var(--mote-border)] pt-3">
          <button
            type="button"
            onClick={() => void onDelete().then(onClose)}
            className="inline-flex items-center gap-1 rounded-full px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
          >
            <Trash2 className="h-3.5 w-3.5" /> Delete property
          </button>
          <div className="flex items-center gap-2">
            <button type="button" onClick={onClose} className="mote-glass-btn h-[30px] rounded-full px-3.5 text-xs font-medium cursor-pointer">
              Cancel
            </button>
            <button
              type="button"
              disabled={!name.trim() || saving}
              onClick={() => void handleSave()}
              className="mote-glass-accent h-[30px] rounded-full px-4 text-xs font-medium disabled:opacity-45 cursor-pointer"
            >
              {saving ? 'Saving…' : 'Save'}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Floating Glass Batch Action Bar (multi-row Edit, Duplicate, Trash + Undo)  */
/* -------------------------------------------------------------------------- */
export function BatchActionBar({
  selectedCount,
  props,
  onBatchSetProp,
  onDuplicate,
  onDelete,
  onClear,
}: {
  selectedCount: number;
  props: PropertyDefinition[];
  onBatchSetProp: (prop: PropertyDefinition, val: unknown) => Promise<void>;
  onDuplicate: () => Promise<void>;
  onDelete: () => Promise<void>;
  onClear: () => void;
}) {
  const [editOpen, setEditOpen] = useState(false);
  const [chosenPropId, setChosenPropId] = useState(props[0]?.id || '');
  const [chosenVal, setChosenVal] = useState('');

  if (selectedCount <= 0) return null;
  const chosenProp = props.find((p) => p.id === chosenPropId) || props[0];
  const opts = chosenProp && (chosenProp.type === 'select' || chosenProp.type === 'status')
    ? parsePropertyConfig(chosenProp.config_json).options
    : [];

  return (
    <div className="mote-glass-popover mote-pop-up fixed bottom-[20px] left-1/2 z-50 flex -translate-x-1/2 items-center gap-2 rounded-full px-4 py-1.5 text-[12.5px]">
      <span className="font-semibold tabular-nums text-[var(--mote-accent)]">{selectedCount} selected</span>
      <div className="h-3.5 w-px bg-[var(--mote-border)]" />

      {props.length > 0 && (
        <div className="relative">
          <button
            type="button"
            onClick={() => setEditOpen((v) => !v)}
            className="rounded-full px-2.5 py-1 font-medium hover:bg-[var(--mote-wash-hover)] cursor-pointer"
          >
            Edit property
          </button>
          {editOpen && chosenProp && (
            <div className="mote-glass-popover mote-pop-up absolute bottom-full left-0 mb-2 w-64 space-y-2 rounded-[18px] p-3">
              <select
                value={chosenProp.id}
                onChange={(e) => {
                  setChosenPropId(e.target.value);
                  setChosenVal('');
                }}
                className="mote-field-pill h-[30px] w-full px-3 text-xs"
              >
                {props
                  .filter((p) => p.type !== 'created_time' && p.type !== 'updated_time')
                  .map((p) => (
                    <option key={p.id} value={p.id}>{p.name}</option>
                  ))}
              </select>
              {chosenProp.type === 'checkbox' ? (
                <div className="flex gap-1.5">
                  <button
                    type="button"
                    onClick={() => void onBatchSetProp(chosenProp, true).then(() => setEditOpen(false))}
                    className="flex-1 rounded-lg bg-[var(--mote-accent-soft)] py-1 font-medium text-[var(--mote-accent)] cursor-pointer"
                  >
                    Checked
                  </button>
                  <button
                    type="button"
                    onClick={() => void onBatchSetProp(chosenProp, false).then(() => setEditOpen(false))}
                    className="flex-1 rounded-lg border border-[var(--mote-border)] py-1 cursor-pointer"
                  >
                    Unchecked
                  </button>
                </div>
              ) : opts.length > 0 ? (
                <div className="space-y-1">
                  {opts.map((o) => (
                    <button
                      key={o.id}
                      type="button"
                      onClick={() => void onBatchSetProp(chosenProp, o.id).then(() => setEditOpen(false))}
                      className="block w-full rounded-lg px-2 py-1 text-left hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                    >
                      {o.label}
                    </button>
                  ))}
                </div>
              ) : (
                <div className="flex gap-1.5">
                  <input
                    value={chosenVal}
                    onChange={(e) => setChosenVal(e.target.value)}
                    placeholder="Value…"
                    className="mote-field-pill h-[30px] min-w-0 flex-1 px-3 text-xs"
                  />
                  <button
                    type="button"
                    onClick={() => {
                      const val = chosenProp.type === 'number' ? Number(chosenVal) : chosenVal;
                      void onBatchSetProp(chosenProp, val).then(() => setEditOpen(false));
                    }}
                    className="mote-glass-accent h-[30px] rounded-full px-3 text-xs font-medium cursor-pointer"
                  >
                    Apply
                  </button>
                </div>
              )}
            </div>
          )}
        </div>
      )}

      <button
        type="button"
        onClick={() => void onDuplicate()}
        className="inline-flex items-center gap-1 rounded-lg px-2.5 py-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
      >
        <Copy className="h-3.5 w-3.5" /> Duplicate
      </button>
      <button
        type="button"
        onClick={() => void onDelete()}
        className="inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-red-500 hover:bg-red-500/12 cursor-pointer"
      >
        <Trash2 className="h-3.5 w-3.5" /> Move to Trash
      </button>
      <button
        type="button"
        onClick={onClear}
        title="Clear selection (Esc)"
        className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        <X className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

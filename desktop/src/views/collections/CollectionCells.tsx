import React, { useEffect, useMemo, useState } from 'react';
import { DayPicker } from 'react-day-picker';
import { Calendar as CalendarIcon, Check, Copy, ExternalLink, Hash, Plus, Search, X } from 'lucide-react';
import type { NoteSummary, PropertyDefinition } from '../../types/mote';
import { formatHumanDate, formatRelativeTime, tagColorClass } from '../../utils/format';
import {
  SEMANTIC_COLORS,
  parsePropertyConfig,
  resolveOption,
  resolveOptionColorClass,
  type SelectOption,
} from './collectionQuery';
import { useWorkspace } from '../../state/useWorkspace';
import { Checkbox } from '../../components/Checkbox';
import { FloatingPopover } from '../../components/FloatingPopover';

function toIsoDate(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function parseIsoDate(value: string): Date | undefined {
  if (!value || !/^\d{4}-\d{2}-\d{2}/.test(value)) return undefined;
  const [y, m, d] = value.slice(0, 10).split('-').map(Number);
  return new Date(y, m - 1, d);
}

/* -------------------------------------------------------------------------- */
/* Visual Calendar Date Picker Popover (react-day-picker + @floating-ui)      */
/* -------------------------------------------------------------------------- */
export function DatePickerCell({
  value,
  allowDynamicToday = false,
  onChange,
}: {
  value: string;
  allowDynamicToday?: boolean;
  onChange: (next: string | null) => void;
}) {
  const [open, setOpen] = useState(false);
  const selectedDate = useMemo(() => parseIsoDate(value), [value]);
  const [month, setMonth] = useState<Date>(() => selectedDate ?? new Date());

  useEffect(() => {
    if (open) {
      setMonth(selectedDate ?? new Date());
    }
  }, [open, selectedDate]);

  const todayIso = toIsoDate(new Date());
  const formatted = useMemo(() => formatHumanDate(value), [value]);
  const toneCls =
    formatted.tone === 'today'
      ? 'rounded-md bg-[var(--mote-accent-soft)] px-1.5 py-0.5 font-medium text-[var(--mote-accent)]'
      : formatted.tone === 'soon'
        ? 'text-amber-600 dark:text-amber-400 font-medium'
        : 'text-[var(--mote-fg)]';

  return (
    <FloatingPopover
      open={open}
      onOpenChange={setOpen}
      placement="bottom-start"
      className="w-[264px] rounded-xl border border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] p-3 text-xs shadow-2xl"
      trigger={({ ref, getReferenceProps }) => (
        <button
          ref={ref}
          type="button"
          title={value ? value.slice(0, 10) : 'Pick date'}
          {...getReferenceProps({
            onClick: (e) => {
              e.stopPropagation();
              setOpen((v) => !v);
            },
          })}
          className="flex w-full items-center gap-1.5 truncate rounded-md px-1 py-0.5 text-left text-[12.5px] hover:bg-zinc-500/10 cursor-pointer"
        >
          {formatted.label ? (
            <span className={`inline-flex items-center gap-1 ${toneCls}`}>
              <CalendarIcon className="h-3 w-3 shrink-0 opacity-65" />
              <span className="truncate">{formatted.label}</span>
            </span>
          ) : (
            <span className="text-[var(--mote-muted)]/45">—</span>
          )}
        </button>
      )}
    >
      <DayPicker
        mode="single"
        month={month}
        onMonthChange={setMonth}
        selected={selectedDate}
        onSelect={(d) => {
          if (d) {
            onChange(toIsoDate(d));
            setOpen(false);
          }
        }}
        showOutsideDays
        classNames={{
          root: 'relative select-none',
          months: 'flex flex-col',
          month: 'space-y-2',
          month_caption: 'flex h-7 items-center justify-center font-semibold text-xs',
          caption_label: 'text-xs font-semibold',
          nav: 'absolute inset-x-0 top-0 flex h-7 items-center justify-between pointer-events-none',
          button_previous:
            'pointer-events-auto inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--mote-muted)] hover:bg-zinc-500/12 hover:text-[var(--mote-fg)] cursor-pointer',
          button_next:
            'pointer-events-auto inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--mote-muted)] hover:bg-zinc-500/12 hover:text-[var(--mote-fg)] cursor-pointer',
          chevron: 'h-3.5 w-3.5 fill-current',
          month_grid: 'w-full border-collapse',
          weekdays: 'grid grid-cols-7 text-center',
          weekday: 'py-0.5 text-[10px] font-semibold text-[var(--mote-muted)]',
          weeks: 'space-y-0.5',
          week: 'grid grid-cols-7 text-center',
          day: 'p-0',
          day_button:
            'mx-auto flex h-7 w-7 items-center justify-center rounded-lg text-[11px] hover:bg-zinc-500/12 cursor-pointer',
          selected: '[&>button]:bg-[var(--mote-accent)] [&>button]:font-semibold [&>button]:text-white [&>button]:hover:bg-[var(--mote-accent)]',
          today: '[&>button]:border [&>button]:border-[var(--mote-accent)] [&>button]:font-semibold [&>button]:text-[var(--mote-accent)]',
          outside: 'opacity-35',
          disabled: 'opacity-25 pointer-events-none',
        }}
      />
      <div className="mt-2.5 flex items-center justify-between border-t border-[var(--mote-border)] pt-2 text-[11px]">
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            onClick={() => {
              onChange(todayIso);
              setOpen(false);
            }}
            className="rounded px-2 py-0.5 text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            Today
          </button>
          {allowDynamicToday && (
            <button
              type="button"
              onClick={() => {
                onChange('@Today');
                setOpen(false);
              }}
              className="rounded bg-[var(--mote-accent-soft)] px-2 py-0.5 font-medium text-[var(--mote-accent)] cursor-pointer"
            >
              @Today
            </button>
          )}
        </div>
        {value && (
          <button
            type="button"
            onClick={() => {
              onChange(null);
              setOpen(false);
            }}
            className="rounded px-2 py-0.5 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
          >
            Clear
          </button>
        )}
      </div>
    </FloatingPopover>
  );
}

/* -------------------------------------------------------------------------- */
/* Searchable Select / Status / Multi-Select Popover (@floating-ui)           */
/* -------------------------------------------------------------------------- */
export function OptionPickerCell({
  prop,
  value,
  onChange,
  onCreateOption,
}: {
  prop: PropertyDefinition;
  value: unknown;
  onChange: (next: unknown) => void;
  onCreateOption?: (prop: PropertyDefinition, label: string) => Promise<SelectOption | null>;
}) {
  const isMulti = prop.type === 'multi_select';
  const { options } = useMemo(() => parsePropertyConfig(prop.config_json), [prop.config_json]);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [sel, setSel] = useState(0);

  const selectedIds = useMemo(() => {
    if (isMulti) {
      const arr = Array.isArray(value) ? value : value ? [value] : [];
      return arr.map((x) => resolveOption(options, x)?.id ?? String(x)).filter(Boolean);
    }
    const m = resolveOption(options, value);
    return m ? [m.id] : value ? [String(value)] : [];
  }, [isMulti, options, value]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return options;
    return options.filter((o) => o.label.toLowerCase().includes(q));
  }, [options, query]);

  const canCreate = Boolean(
    onCreateOption &&
      query.trim().length > 0 &&
      !options.some((o) => o.label.toLowerCase() === query.trim().toLowerCase()),
  );

  useEffect(() => {
    setSel(0);
  }, [query, filtered.length]);

  const toggleOption = (optId: string) => {
    if (isMulti) {
      const exists = selectedIds.includes(optId);
      const next = exists ? selectedIds.filter((id) => id !== optId) : [...selectedIds, optId];
      onChange(next.length ? next : null);
    } else {
      onChange(selectedIds[0] === optId ? null : optId);
      setOpen(false);
    }
  };

  const handleCreate = async () => {
    if (!onCreateOption || !query.trim()) return;
    const created = await onCreateOption(prop, query.trim());
    if (created) {
      setQuery('');
      if (isMulti) {
        onChange([...selectedIds, created.id]);
      } else {
        onChange(created.id);
        setOpen(false);
      }
    }
  };

  return (
    <FloatingPopover
      open={open}
      onOpenChange={setOpen}
      placement="bottom-start"
      className="w-56 rounded-xl border border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] p-1.5 text-xs shadow-2xl"
      trigger={({ ref, getReferenceProps }) => (
        <button
          ref={ref}
          type="button"
          {...getReferenceProps({
            onClick: (e) => {
              e.stopPropagation();
              setQuery('');
              setOpen((v) => !v);
            },
          })}
          className="flex min-h-[24px] w-full flex-wrap items-center gap-1 rounded-md px-1 py-0.5 text-left text-[12.5px] hover:bg-zinc-500/8 cursor-pointer"
        >
          {selectedIds.length === 0 ? (
            <span className="text-[var(--mote-muted)]/45">—</span>
          ) : (
            selectedIds.map((id) => {
              const opt = resolveOption(options, id);
              const label = opt?.label ?? id;
              const cls = resolveOptionColorClass(opt?.color, label);
              return (
                <span key={id} className={`inline-flex max-w-full items-center gap-1.5 truncate rounded-full px-2 py-[2px] text-[11.5px] font-medium ${cls}`}>
                  <span
                    className={`h-[6px] w-[6px] shrink-0 rounded-full ${
                      SEMANTIC_COLORS.find((c) => c.id === opt?.color)?.dot || 'bg-current opacity-70'
                    }`}
                  />
                  <span className="truncate">{label}</span>
                </span>
              );
            })
          )}
        </button>
      )}
    >
      <div className="mb-1.5 flex items-center gap-1.5 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2 py-1">
        <Search className="h-3 w-3 text-[var(--mote-muted)]" />
        <input
          autoFocus
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            const total = filtered.length + (canCreate ? 1 : 0);
            if (e.key === 'ArrowDown' && total > 0) {
              e.preventDefault();
              setSel((i) => (i + 1) % total);
            } else if (e.key === 'ArrowUp' && total > 0) {
              e.preventDefault();
              setSel((i) => (i - 1 + total) % total);
            } else if (e.key === 'Enter') {
              e.preventDefault();
              if (sel < filtered.length && filtered[sel]) {
                toggleOption(filtered[sel].id);
              } else if (canCreate) {
                void handleCreate();
              }
            }
          }}
          placeholder="Search or create option…"
          className="w-full bg-transparent text-xs outline-none"
        />
      </div>

      <div className="max-h-48 space-y-0.5 overflow-y-auto">
        {filtered.map((opt, idx) => {
          const active = selectedIds.includes(opt.id);
          const cls = resolveOptionColorClass(opt.color, opt.label);
          return (
            <button
              key={opt.id}
              type="button"
              onMouseEnter={() => setSel(idx)}
              onClick={() => toggleOption(opt.id)}
              className={`flex w-full items-center justify-between rounded-lg px-2 py-1.5 cursor-pointer ${
                idx === sel ? 'bg-[var(--mote-accent-soft)]/70' : 'hover:bg-zinc-500/8'
              }`}
            >
              <span className={`inline-flex items-center gap-1.5 rounded-full px-2 py-[2px] text-[11.5px] font-medium ${cls}`}>
                <span
                  className={`h-[6px] w-[6px] shrink-0 rounded-full ${
                    SEMANTIC_COLORS.find((c) => c.id === opt.color)?.dot || 'bg-current opacity-70'
                  }`}
                />
                {opt.label}
              </span>
              {active && <Check className="h-3.5 w-3.5 text-[var(--mote-accent)]" />}
            </button>
          );
        })}
        {canCreate && (
          <button
            type="button"
            onMouseEnter={() => setSel(filtered.length)}
            onClick={() => void handleCreate()}
            className={`flex w-full items-center gap-1.5 rounded-lg px-2 py-1.5 text-[var(--mote-accent)] cursor-pointer ${
              sel === filtered.length ? 'bg-[var(--mote-accent-soft)]' : 'hover:bg-[var(--mote-accent-soft)]'
            }`}
          >
            <Plus className="h-3.5 w-3.5" />
            <span className="truncate">Create “{query.trim()}”</span>
          </button>
        )}
        {filtered.length === 0 && !canCreate && (
          <div className="py-3 text-center text-[11px] text-[var(--mote-muted)]">No options</div>
        )}
      </div>

      {!isMulti && selectedIds.length > 0 && (
        <button
          type="button"
          onClick={() => {
            onChange(null);
            setOpen(false);
          }}
          className="mt-1 w-full rounded-lg border-t border-[var(--mote-border)] pt-1.5 pb-1 text-center text-[11px] text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
        >
          Clear value
        </button>
      )}
    </FloatingPopover>
  );
}

/* -------------------------------------------------------------------------- */
/* Global #Tags Cell Popover (@floating-ui)                                   */
/* -------------------------------------------------------------------------- */
export function RecordTagsCell({
  tags,
  onChangeTags,
}: {
  tags: string[];
  onChangeTags: (next: string[]) => void;
}) {
  const { workspace } = useWorkspace();
  const [open, setOpen] = useState(false);
  const [input, setInput] = useState('');

  const suggestions = useMemo(() => {
    const q = input.trim().replace(/^#/, '').toLowerCase();
    return (workspace?.tags || [])
      .filter((t) => !tags.includes(t.label) && (!q || t.label.toLowerCase().includes(q)))
      .slice(0, 6);
  }, [input, tags, workspace?.tags]);

  const addTag = (raw: string) => {
    const clean = raw.trim().replace(/^#/, '');
    if (!clean || tags.includes(clean)) return;
    onChangeTags([...tags, clean]);
    setInput('');
  };

  return (
    <FloatingPopover
      open={open}
      onOpenChange={setOpen}
      placement="bottom-start"
      className="w-56 rounded-xl border border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] p-2 text-xs shadow-2xl"
      trigger={({ ref, getReferenceProps }) => (
        <button
          ref={ref}
          type="button"
          {...getReferenceProps({
            onClick: (e) => {
              e.stopPropagation();
              setOpen((v) => !v);
            },
          })}
          className="flex min-h-[24px] w-full flex-wrap items-center gap-1 rounded px-1 py-0.5 text-left hover:bg-zinc-500/8 cursor-pointer"
        >
          {tags.length === 0 ? (
            <span className="text-xs text-[var(--mote-muted)]/45">—</span>
          ) : (
            tags.slice(0, 3).map((t) => (
              <span key={t} className={`inline-flex items-center gap-0.5 rounded-full border px-1.5 py-0.2 text-[10px] font-medium ${tagColorClass(t)}`}>
                #{t}
              </span>
            ))
          )}
        </button>
      )}
    >
      <div className="mb-1.5 flex flex-wrap gap-1">
        {tags.map((t) => (
          <span key={t} className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] ${tagColorClass(t)}`}>
            <Hash className="h-2.5 w-2.5" />
            {t}
            <button
              type="button"
              onClick={() => onChangeTags(tags.filter((x) => x !== t))}
              className="opacity-70 hover:opacity-100 cursor-pointer"
            >
              <X className="h-2.5 w-2.5" />
            </button>
          </span>
        ))}
      </div>
      <input
        autoFocus
        value={input}
        onChange={(e) => setInput(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            addTag(input);
          } else if (e.key === 'Backspace' && !input && tags.length > 0) {
            onChangeTags(tags.slice(0, -1));
          }
        }}
        placeholder="Add tag…"
        className="w-full rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2 py-1 text-xs outline-none focus:border-[var(--mote-accent)]"
      />
      {suggestions.length > 0 && (
        <div className="mt-1.5 max-h-32 space-y-0.5 overflow-y-auto">
          {suggestions.map((s) => (
            <button
              key={s.id}
              type="button"
              onClick={() => addTag(s.label)}
              className="flex w-full items-center justify-between rounded-md px-2 py-1 text-left hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <span className="truncate">#{s.label}</span>
              <span className="text-[10px] text-[var(--mote-muted)]">{s.count}</span>
            </button>
          ))}
        </div>
      )}
    </FloatingPopover>
  );
}

/* -------------------------------------------------------------------------- */
/* Universal Property Cell Editor (all 12 types)                              */
/* -------------------------------------------------------------------------- */
export function PropertyCellEditor({
  record,
  prop,
  value,
  allowDynamicToday = false,
  onChange,
  onCreateOption,
}: {
  record?: Pick<NoteSummary, 'id' | 'created_at' | 'updated_at'>;
  prop: PropertyDefinition;
  value: unknown;
  allowDynamicToday?: boolean;
  onChange: (next: unknown) => void;
  onCreateOption?: (prop: PropertyDefinition, label: string) => Promise<SelectOption | null>;
}) {
  const { pushToast } = useWorkspace();

  if (prop.type === 'checkbox') {
    return (
      <div className="flex items-center px-1">
        <Checkbox
          aria-label={prop.name}
          checked={Boolean(value)}
          onChange={(e) => onChange(e.target.checked)}
          onClick={(e) => e.stopPropagation()}
        />
      </div>
    );
  }

  if (prop.type === 'select' || prop.type === 'status' || prop.type === 'multi_select') {
    return (
      <OptionPickerCell
        prop={prop}
        value={value}
        onChange={onChange}
        onCreateOption={onCreateOption}
      />
    );
  }

  if (prop.type === 'date') {
    return (
      <DatePickerCell
        value={String(value ?? '')}
        allowDynamicToday={allowDynamicToday}
        onChange={onChange}
      />
    );
  }

  if (prop.type === 'created_time' || prop.type === 'updated_time') {
    const ts = record ? (prop.type === 'created_time' ? record.created_at : record.updated_at) : 0;
    return <span className="px-1 text-[12.5px] text-[var(--mote-muted)]">{ts ? formatRelativeTime(ts) : 'Auto'}</span>;
  }

  const serialized = value != null ? String(value) : '';
  const isUrl = prop.type === 'url';
  const isCopyable = prop.type === 'email' || prop.type === 'phone';

  return (
    <div className="group/cell relative flex w-full items-center gap-1">
      <input
        key={`${record?.id ?? 'tpl'}:${prop.id}:${serialized}`}
        defaultValue={serialized}
        onClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            (e.currentTarget as HTMLInputElement).value = serialized;
            e.currentTarget.blur();
          } else if (e.key === 'Enter') {
            e.currentTarget.blur();
          }
        }}
        onBlur={(e) => {
          const raw = e.target.value;
          if (raw === serialized) return;
          if (prop.type === 'number') {
            if (raw.trim() === '') {
              onChange(null);
              return;
            }
            const parsed = Number(raw);
            if (!Number.isFinite(parsed)) {
              e.target.value = serialized;
              pushToast({ kind: 'error', message: `"${prop.name}" must be a valid number` });
              return;
            }
            onChange(parsed);
            return;
          }
          onChange(raw.trim() || null);
        }}
        placeholder="—"
        className={`w-full min-w-0 rounded-md bg-transparent px-1 py-0.5 text-[12.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/40 focus:bg-[var(--mote-accent-soft)] ${
          isUrl && serialized ? 'text-[var(--mote-accent)] underline decoration-dotted' : ''
        }`}
      />
      {isUrl && serialized && (
        <a
          href={/^https?:\/\//i.test(serialized) ? serialized : `https://${serialized}`}
          target="_blank"
          rel="noreferrer"
          onClick={(e) => e.stopPropagation()}
          title="Open link"
          className="shrink-0 rounded p-0.5 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover/cell:opacity-100 hover:text-[var(--mote-accent)]"
        >
          <ExternalLink className="h-3 w-3" />
        </a>
      )}
      {isCopyable && serialized && (
        <button
          type="button"
          title={`Copy ${prop.type}`}
          onClick={(e) => {
            e.stopPropagation();
            void navigator.clipboard.writeText(serialized);
            pushToast({ kind: 'success', message: `${prop.name} copied` });
          }}
          className="shrink-0 rounded p-0.5 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover/cell:opacity-100 hover:text-[var(--mote-accent)] cursor-pointer"
        >
          <Copy className="h-3 w-3" />
        </button>
      )}
    </div>
  );
}

import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Calendar as CalendarIcon, Check, ChevronLeft, ChevronRight, Copy, ExternalLink, Hash, Plus, Search, X } from 'lucide-react';
import type { NoteSummary, PropertyDefinition } from '../../types/mote';
import { formatRelativeTime, tagColorClass } from '../../utils/format';
import {
  OPTION_COLOR_CLASSES,
  SEMANTIC_COLORS,
  parsePropertyConfig,
  resolveOption,
  type SelectOption,
} from './collectionQuery';
import { useWorkspace } from '../../state/useWorkspace';

function clampPopupRect(anchor: DOMRect, width: number, height: number): { top: number; left: number } {
  const spaceBelow = window.innerHeight - anchor.bottom - 12;
  const top = spaceBelow >= height ? anchor.bottom + 4 : Math.max(52, anchor.top - height - 4);
  const left = Math.max(12, Math.min(anchor.left, window.innerWidth - width - 12));
  return { top, left };
}

/* -------------------------------------------------------------------------- */
/* Visual Calendar Date Picker Popover (zero raw <input type="date">)         */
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
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: 80, left: 80 });
  const btnRef = useRef<HTMLButtonElement | null>(null);
  const popRef = useRef<HTMLDivElement | null>(null);

  const parsedDate = useMemo(() => {
    if (value && /^\d{4}-\d{2}-\d{2}/.test(value)) {
      const [y, m, d] = value.slice(0, 10).split('-').map(Number);
      return new Date(y, m - 1, d);
    }
    return new Date();
  }, [value]);

  const [viewYear, setViewYear] = useState(parsedDate.getFullYear());
  const [viewMonth, setViewMonth] = useState(parsedDate.getMonth());

  useEffect(() => {
    if (open) {
      setViewYear(parsedDate.getFullYear());
      setViewMonth(parsedDate.getMonth());
    }
  }, [open, parsedDate]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (
        popRef.current &&
        !popRef.current.contains(e.target as Node) &&
        btnRef.current &&
        !btnRef.current.contains(e.target as Node)
      ) {
        setOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [open]);

  const firstDow = new Date(viewYear, viewMonth, 1).getDay();
  const daysInMonth = new Date(viewYear, viewMonth + 1, 0).getDate();
  const pad = (n: number) => String(n).padStart(2, '0');
  const today = new Date();
  const todayIso = `${today.getFullYear()}-${pad(today.getMonth() + 1)}-${pad(today.getDate())}`;

  const shiftMonth = (delta: number) => {
    const d = new Date(viewYear, viewMonth + delta, 1);
    setViewYear(d.getFullYear());
    setViewMonth(d.getMonth());
  };

  const displayLabel =
    value === '@Today' || value === '{{date}}'
      ? '@Today'
      : value
        ? value.slice(0, 10)
        : '';

  return (
    <>
      <button
        ref={btnRef}
        type="button"
        onClick={(e) => {
          e.stopPropagation();
          const rect = e.currentTarget.getBoundingClientRect();
          setPos(clampPopupRect(rect, 248, 290));
          setOpen((v) => !v);
        }}
        className="flex w-full items-center gap-1.5 truncate rounded px-1 py-0.5 text-left text-xs hover:bg-zinc-500/10 cursor-pointer"
      >
        {displayLabel ? (
          <span
            className={`inline-flex items-center gap-1 ${
              displayLabel === '@Today'
                ? 'rounded bg-[var(--mote-accent-soft)] px-1.5 py-0.5 font-medium text-[var(--mote-accent)]'
                : ''
            }`}
          >
            <CalendarIcon className="h-3 w-3 opacity-60" />
            {displayLabel}
          </span>
        ) : (
          <span className="text-[var(--mote-muted)]/45">—</span>
        )}
      </button>

      {open && (
        <div
          ref={popRef}
          data-mote-child-overlay="true"
          style={{ top: pos.top, left: pos.left }}
          onClick={(e) => e.stopPropagation()}
          className="mote-glass fixed z-[70] w-62 rounded-xl p-3 text-xs shadow-2xl"
        >
          <div className="mb-2 flex items-center justify-between">
            <button
              type="button"
              onClick={() => shiftMonth(-1)}
              className="rounded p-1 hover:bg-zinc-500/10 cursor-pointer"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
            </button>
            <span className="font-semibold">
              {new Date(viewYear, viewMonth, 1).toLocaleDateString('en-US', { month: 'long', year: 'numeric' })}
            </span>
            <button
              type="button"
              onClick={() => shiftMonth(1)}
              className="rounded p-1 hover:bg-zinc-500/10 cursor-pointer"
            >
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
          <div className="mb-1 grid grid-cols-7 text-center text-[10px] font-semibold text-[var(--mote-muted)]">
            {['Su', 'Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa'].map((d) => (
              <div key={d} className="py-0.5">{d}</div>
            ))}
          </div>
          <div className="grid grid-cols-7 gap-0.5 text-center">
            {Array.from({ length: firstDow + daysInMonth }, (_, i) => {
              if (i < firstDow) return <div key={`empty-${i}`} />;
              const day = i - firstDow + 1;
              const iso = `${viewYear}-${pad(viewMonth + 1)}-${pad(day)}`;
              const isSelected = value.slice(0, 10) === iso;
              const isToday = iso === todayIso;
              return (
                <button
                  key={iso}
                  type="button"
                  onClick={() => {
                    onChange(iso);
                    setOpen(false);
                  }}
                  className={`flex h-7 w-7 items-center justify-center rounded-lg text-[11px] cursor-pointer ${
                    isSelected
                      ? 'bg-[var(--mote-accent)] font-semibold text-white'
                      : isToday
                        ? 'border border-[var(--mote-accent)] font-semibold text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)]'
                        : 'hover:bg-zinc-500/12'
                  }`}
                >
                  {day}
                </button>
              );
            })}
          </div>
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
        </div>
      )}
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Searchable Select / Status / Multi-Select Popover (+ Inline Create Option) */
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
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: 80, left: 80 });
  const btnRef = useRef<HTMLButtonElement | null>(null);
  const popRef = useRef<HTMLDivElement | null>(null);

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

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (
        popRef.current &&
        !popRef.current.contains(e.target as Node) &&
        btnRef.current &&
        !btnRef.current.contains(e.target as Node)
      ) {
        setOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [open]);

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
    <>
      <button
        ref={btnRef}
        type="button"
        onClick={(e) => {
          e.stopPropagation();
          const rect = e.currentTarget.getBoundingClientRect();
          setPos(clampPopupRect(rect, 224, 240));
          setQuery('');
          setOpen((v) => !v);
        }}
        className="flex min-h-[24px] w-full flex-wrap items-center gap-1 rounded px-1 py-0.5 text-left text-xs hover:bg-zinc-500/8 cursor-pointer"
      >
        {selectedIds.length === 0 ? (
          <span className="text-[var(--mote-muted)]/45">—</span>
        ) : (
          selectedIds.map((id) => {
            const opt = resolveOption(options, id);
            const cls = OPTION_COLOR_CLASSES[opt?.color || 'slate'] ?? OPTION_COLOR_CLASSES.slate;
            return (
              <span key={id} className={`inline-flex max-w-full items-center gap-1 truncate rounded-md px-1.5 py-0.5 text-[11px] font-medium ${cls}`}>
                {prop.type === 'status' && (
                  <span
                    className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                      SEMANTIC_COLORS.find((c) => c.id === opt?.color)?.dot || 'bg-slate-400'
                    }`}
                  />
                )}
                <span className="truncate">{opt?.label ?? id}</span>
              </span>
            );
          })
        )}
      </button>

      {open && (
        <div
          ref={popRef}
          data-mote-child-overlay="true"
          style={{ top: pos.top, left: pos.left }}
          onClick={(e) => e.stopPropagation()}
          className="mote-glass fixed z-[70] w-56 rounded-xl p-1.5 text-xs shadow-2xl"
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
              const cls = OPTION_COLOR_CLASSES[opt.color || 'slate'] ?? OPTION_COLOR_CLASSES.slate;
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
                  <span className={`inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-[11px] font-medium ${cls}`}>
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
        </div>
      )}
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Global #Tags Cell Popover                                                  */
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
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: 80, left: 80 });
  const btnRef = useRef<HTMLButtonElement | null>(null);
  const popRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (
        popRef.current &&
        !popRef.current.contains(e.target as Node) &&
        btnRef.current &&
        !btnRef.current.contains(e.target as Node)
      ) {
        setOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [open]);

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
    <>
      <button
        ref={btnRef}
        type="button"
        onClick={(e) => {
          e.stopPropagation();
          const rect = e.currentTarget.getBoundingClientRect();
          setPos(clampPopupRect(rect, 224, 210));
          setOpen((v) => !v);
        }}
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

      {open && (
        <div
          ref={popRef}
          data-mote-child-overlay="true"
          style={{ top: pos.top, left: pos.left }}
          onClick={(e) => e.stopPropagation()}
          className="mote-glass fixed z-[70] w-56 rounded-xl p-2 text-xs shadow-2xl"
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
        </div>
      )}
    </>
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
      <input
        type="checkbox"
        checked={Boolean(value)}
        onChange={(e) => onChange(e.target.checked)}
        onClick={(e) => e.stopPropagation()}
        className="h-4 w-4 accent-[var(--mote-accent)] cursor-pointer"
      />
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
    return <span className="text-xs text-[var(--mote-muted)]">{ts ? formatRelativeTime(ts) : 'Auto'}</span>;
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
        className={`w-full min-w-0 bg-transparent text-xs outline-none placeholder:text-[var(--mote-muted)]/40 focus:rounded focus:bg-[var(--mote-accent-soft)] focus:px-1 ${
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

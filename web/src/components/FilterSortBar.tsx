import { ArrowUpDown, Filter, Plus, X } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import {
  SYS_PROP_TAGS_ID,
  getActivePropertyOptions,
  parsePropertyConfig,
  type FilterCondition,
  type FilterOperator,
  type PropertyDefinitionRecord,
  type PropertyOption,
  type PropertyType,
  type ViewSort,
} from '../core';
import {
  FILTER_OP_LABELS,
  defaultOperatorForType,
  operatorsForPropertyType,
} from './ui/utils';

export interface FilterFieldOption {
  field: string;
  label: string;
  type: PropertyType | 'pinned' | 'title';
  options?: PropertyOption[];
  isRating?: boolean;
}

export function buildFilterFieldOptions(
  tagsDef: PropertyDefinitionRecord | undefined,
  extraProps: readonly PropertyDefinitionRecord[],
): FilterFieldOption[] {
  const fields: FilterFieldOption[] = [];

  if (tagsDef) {
    fields.push({
      field: SYS_PROP_TAGS_ID,
      label: '# 标签',
      type: 'multi_select',
      options: getActivePropertyOptions(tagsDef.config_json),
    });
  }

  fields.push({ field: 'pinned', label: '置顶状态', type: 'pinned' });

  for (const prop of extraProps) {
    if (prop.id === SYS_PROP_TAGS_ID) continue;
    const cfg = parsePropertyConfig(prop.config_json);
    fields.push({
      field: prop.id,
      label: prop.name,
      type: prop.type,
      options: getActivePropertyOptions(prop.config_json),
      isRating: prop.type === 'number' && cfg.display === 'rating',
    });
  }

  return fields;
}

interface SortControlProps {
  sorts: ViewSort[];
  onChange: (next: ViewSort[]) => void;
  extraProps: readonly PropertyDefinitionRecord[];
}

export function SortControl({ sorts, onChange, extraProps }: SortControlProps) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);

  const current = sorts[0] ?? { field: 'updated_at', direction: 'desc' };

  const sortFields: Array<{ field: string; label: string }> = [
    { field: 'updated_at', label: '最近更新' },
    { field: 'created_at', label: '创建时间' },
    { field: 'title', label: '标题' },
    { field: 'pinned', label: '置顶优先' },
    ...extraProps
      .filter((p) => p.id !== SYS_PROP_TAGS_ID)
      .map((p) => ({ field: p.id, label: p.name })),
  ];

  const activeLabel = sortFields.find((s) => s.field === current.field)?.label ?? '排序';

  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="inline-flex h-8 items-center gap-1.5 rounded-[10px] px-2.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
      >
        <ArrowUpDown className="h-3.5 w-3.5" />
        <span className="hidden sm:inline">{activeLabel}</span>
      </button>

      {open && (
        <div className="mote-popover absolute right-0 top-full z-40 mt-1.5 w-48 rounded-[10px] p-1">
          <div className="px-2.5 py-1 text-[11px] font-medium text-[var(--text-muted)]">
            排序方式
          </div>
          {sortFields.map((sf) => {
            const active = current.field === sf.field;
            return (
              <button
                key={sf.field}
                type="button"
                onClick={() => {
                  onChange([
                    {
                      field: sf.field,
                      direction: active && current.direction === 'desc' ? 'asc' : 'desc',
                    },
                  ]);
                  setOpen(false);
                }}
                className={`flex w-full items-center justify-between rounded-[8px] px-2.5 py-1.5 text-left text-xs transition-colors ${
                  active
                    ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)]'
                    : 'text-[var(--text-primary)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                <span className="truncate">{sf.label}</span>
                {active && <span>{current.direction === 'desc' ? '降序 ↓' : '升序 ↑'}</span>}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

interface FilterToggleButtonProps {
  activeCount: number;
  open: boolean;
  onToggle: () => void;
}

export function FilterToggleButton({ activeCount, open, onToggle }: FilterToggleButtonProps) {
  const highlighted = open || activeCount > 0;
  return (
    <button
      type="button"
      onClick={onToggle}
      data-testid="filter-toggle-btn"
      className={`inline-flex h-8 items-center gap-1.5 rounded-[10px] px-2.5 text-xs transition-colors ${
        highlighted
          ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)]'
          : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
      }`}
    >
      <Filter className="h-3.5 w-3.5" />
      <span>筛选</span>
      {activeCount > 0 && (
        <span className="inline-flex h-4 min-w-[16px] items-center justify-center rounded-full bg-[var(--accent)] px-1 text-[10px] font-semibold text-white">
          {activeCount}
        </span>
      )}
    </button>
  );
}

interface ActiveFilterBarProps {
  open: boolean;
  conditions: FilterCondition[];
  fields: FilterFieldOption[];
  onChange: (next: FilterCondition[]) => void;
  onCloseMobileSheet: () => void;
}

export function ActiveFilterBar({
  open,
  conditions,
  fields,
  onChange,
}: ActiveFilterBarProps) {
  // Strictly hidden when 0 conditions and drawer is closed
  if (!open && conditions.length === 0) {
    return null;
  }

  const addCondition = () => {
    const first = fields[0];
    if (!first) return;
    const op = defaultOperatorForType(first.type);
    let defaultVal: unknown = '';
    if (first.type === 'pinned' || first.type === 'checkbox') defaultVal = true;
    else if (first.type === 'multi_select')
      defaultVal = first.options?.[0] ? [first.options[0].id] : [];
    else if (first.type === 'select') defaultVal = first.options?.[0]?.id ?? '';
    onChange([...conditions, { field: first.field, op, value: defaultVal }]);
  };

  const updateCondition = (index: number, patch: Partial<FilterCondition>) => {
    onChange(conditions.map((c, idx) => (idx === index ? { ...c, ...patch } : c)));
  };

  const removeCondition = (index: number) => {
    onChange(conditions.filter((_, idx) => idx !== index));
  };

  return (
    <div
      data-testid="active-filter-bar"
      className="mx-6 mb-2 flex flex-wrap items-center gap-2 rounded-[12px] bg-[var(--bg-subtle)] px-3 py-2"
    >
      {conditions.map((cond, idx) => {
        const fieldOpt = fields.find((f) => f.field === cond.field) ?? fields[0];
        if (!fieldOpt) return null;
        const ops = operatorsForPropertyType(fieldOpt.type);
        const hideValue = cond.op === 'is_empty' || cond.op === 'is_not_empty';

        return (
          <div
            key={idx}
            data-testid={`filter-condition-${idx}`}
            className="inline-flex flex-wrap items-center gap-1 rounded-[8px] bg-[var(--bg-paper)] px-2 py-1 text-xs mote-frame"
          >
            {idx > 0 && (
              <span className="mr-0.5 text-[10px] font-medium text-[var(--text-muted)]">AND</span>
            )}
            <select
              aria-label="筛选字段"
              value={cond.field}
              onChange={(e) => {
                const nextField = fields.find((f) => f.field === e.target.value);
                if (!nextField) return;
                const nextOp = defaultOperatorForType(nextField.type);
                let nextVal: unknown = '';
                if (nextField.type === 'pinned' || nextField.type === 'checkbox') nextVal = true;
                else if (nextField.type === 'multi_select')
                  nextVal = nextField.options?.[0] ? [nextField.options[0].id] : [];
                else if (nextField.type === 'select') nextVal = nextField.options?.[0]?.id ?? '';
                updateCondition(idx, { field: nextField.field, op: nextOp, value: nextVal });
              }}
              className="rounded bg-transparent font-medium text-[var(--text-primary)] outline-none"
            >
              {fields.map((f) => (
                <option key={f.field} value={f.field}>
                  {f.label}
                </option>
              ))}
            </select>

            <select
              aria-label="筛选操作符"
              value={cond.op}
              onChange={(e) => updateCondition(idx, { op: e.target.value as FilterOperator })}
              className="rounded bg-transparent text-[var(--text-muted)] outline-none"
            >
              {ops.map((op) => (
                <option key={op} value={op}>
                  {FILTER_OP_LABELS[op]}
                </option>
              ))}
            </select>

            {!hideValue && (
              <>
                {fieldOpt.type === 'pinned' || fieldOpt.type === 'checkbox' ? (
                  <select
                    aria-label="筛选布尔值"
                    value={cond.value ? 'true' : 'false'}
                    onChange={(e) => updateCondition(idx, { value: e.target.value === 'true' })}
                    className="rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[var(--text-primary)] outline-none"
                  >
                    <option value="true">是</option>
                    <option value="false">否</option>
                  </select>
                ) : fieldOpt.type === 'select' ? (
                  <select
                    aria-label="筛选单选值"
                    value={typeof cond.value === 'string' ? cond.value : ''}
                    onChange={(e) => updateCondition(idx, { value: e.target.value })}
                    className="rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[var(--text-primary)] outline-none"
                  >
                    <option value="">选择…</option>
                    {(fieldOpt.options ?? []).map((opt) => (
                      <option key={opt.id} value={opt.id}>
                        {opt.label}
                      </option>
                    ))}
                  </select>
                ) : fieldOpt.type === 'multi_select' ? (
                  <select
                    aria-label="筛选多选值"
                    value={
                      Array.isArray(cond.value)
                        ? String(cond.value[0] ?? '')
                        : typeof cond.value === 'string'
                          ? cond.value
                          : ''
                    }
                    onChange={(e) =>
                      updateCondition(idx, { value: e.target.value ? [e.target.value] : [] })
                    }
                    className="rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[var(--text-primary)] outline-none"
                  >
                    <option value="">选择选项…</option>
                    {(fieldOpt.options ?? []).map((opt) => (
                      <option key={opt.id} value={opt.id}>
                        {opt.label}
                      </option>
                    ))}
                  </select>
                ) : fieldOpt.type === 'date' ? (
                  <input
                    type="date"
                    aria-label="筛选日期"
                    value={typeof cond.value === 'string' ? cond.value : ''}
                    onChange={(e) => updateCondition(idx, { value: e.target.value })}
                    className="rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[var(--text-primary)] outline-none"
                  />
                ) : fieldOpt.type === 'number' ? (
                  <input
                    type="number"
                    aria-label="筛选数值"
                    value={
                      cond.value === undefined || cond.value === null ? '' : String(cond.value)
                    }
                    onChange={(e) =>
                      updateCondition(idx, {
                        value: e.target.value === '' ? '' : Number(e.target.value),
                      })
                    }
                    placeholder={fieldOpt.isRating ? '1-5' : '数值'}
                    className="w-16 rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[var(--text-primary)] outline-none"
                  />
                ) : (
                  <input
                    type="text"
                    aria-label="筛选文本"
                    value={typeof cond.value === 'string' ? cond.value : ''}
                    onChange={(e) => updateCondition(idx, { value: e.target.value })}
                    placeholder="关键词…"
                    className="w-24 rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[var(--text-primary)] outline-none"
                  />
                )}
              </>
            )}

            <button
              type="button"
              onClick={() => removeCondition(idx)}
              aria-label="移除筛选条件"
              className="ml-0.5 rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <X className="h-3 w-3" />
            </button>
          </div>
        );
      })}

      <button
        type="button"
        onClick={addCondition}
        data-testid="add-filter-condition-btn"
        className="inline-flex items-center gap-1 rounded-[8px] border border-dashed border-[var(--border-subtle)] px-2.5 py-1 text-xs text-[var(--text-secondary)] transition-colors hover:border-[var(--accent)] hover:text-[var(--accent)]"
      >
        <Plus className="h-3.5 w-3.5" />
        添加条件
      </button>

      {conditions.length > 0 && (
        <button
          type="button"
          onClick={() => onChange([])}
          className="text-xs text-[var(--text-muted)] hover:text-[var(--text-primary)]"
        >
          清除全部
        </button>
      )}
    </div>
  );
}

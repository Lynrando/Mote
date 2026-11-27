import { Check, ExternalLink, Plus, Star, X } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import {
  SYS_PROP_TAGS_ID,
  coercePropertyValue,
  encodeScalarValue,
  getActivePropertyOptions,
  orderAtEnd,
  parsePropertyConfig,
  randomId,
  type NotePropertyValueRecord,
  type PropertyDefinitionRecord,
  type PropertyOption,
  type PropertyType,
} from '../core';
import { useMote } from '../hooks/moteContext';
import { OPTION_COLORS, getOptionBadgeClass } from './ui/utils';

interface PropertyValueCellProps {
  noteId: string;
  propDef: PropertyDefinitionRecord;
  valueRecord?: NotePropertyValueRecord;
  mode?: 'table' | 'row' | 'capsule';
  readOnly?: boolean;
}

export function PropertyValueCell({
  noteId,
  propDef,
  valueRecord,
  mode = 'table',
  readOnly = false,
}: PropertyValueCellProps) {
  const { api, refreshWorkspace } = useMote();

  const config = parsePropertyConfig(propDef.config_json);
  const coerced = coercePropertyValue(valueRecord, propDef.type);
  const optionsMap = config.options ?? {};
  const activeOptions: PropertyOption[] = getActivePropertyOptions(propDef.config_json);

  const [editing, setEditing] = useState(false);
  const [draftText, setDraftText] = useState('');
  const [newOptLabel, setNewOptLabel] = useState('');
  const popoverRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!editing) return;
    const onDown = (e: MouseEvent) => {
      if (popoverRef.current && !popoverRef.current.contains(e.target as Node)) {
        setEditing(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [editing]);

  const setScalar = async (
    type: Exclude<PropertyType, 'multi_select'>,
    val: string | number | boolean | null,
  ) => {
    if (val === null) {
      await api.deleteNoteProperty(noteId, propDef.id);
    } else {
      await api.setNoteProperty(noteId, propDef.id, type, encodeScalarValue(type, val));
    }
    await refreshWorkspace();
  };

  const setMultiIds = async (ids: string[]) => {
    await api.setNoteProperty(noteId, propDef.id, 'multi_select', JSON.stringify(ids));
    await refreshWorkspace();
  };

  const handleCreateOption = async (label: string): Promise<PropertyOption | null> => {
    const trimmed = label.trim();
    if (!trimmed) return null;
    const existing = activeOptions.find((o) => o.label.toLowerCase() === trimmed.toLowerCase());
    if (existing) return existing;

    const id = randomId();
    const color = OPTION_COLORS[activeOptions.length % OPTION_COLORS.length]!;
    const newOpt: PropertyOption = {
      id,
      label: trimmed,
      color,
      order: orderAtEnd(activeOptions.map((o) => o.order)),
    };
    await api.patchProperty(propDef.id, {
      config: {
        ...config,
        options: {
          ...optionsMap,
          [id]: newOpt,
        },
      },
    });
    await refreshWorkspace();
    return newOpt;
  };

  // CHECKBOX
  if (propDef.type === 'checkbox') {
    const checked = Boolean(coerced.value);
    return (
      <button
        type="button"
        disabled={readOnly}
        onClick={(e) => {
          e.stopPropagation();
          void setScalar('checkbox', !checked);
        }}
        className={`inline-flex items-center gap-1.5 rounded-[8px] transition-colors ${
          mode === 'capsule'
            ? 'bg-[var(--bg-subtle)] px-2 py-0.5 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
            : 'p-1 hover:bg-[var(--bg-hover)]'
        }`}
        aria-label={`${propDef.name}: ${checked ? '已勾选' : '未勾选'}`}
      >
        <span
          className={`flex h-4 w-4 items-center justify-center rounded border transition-colors ${
            checked
              ? 'border-[var(--accent)] bg-[var(--accent)] text-white'
              : 'border-[var(--border-subtle)] bg-transparent'
          }`}
        >
          {checked && <Check className="h-3 w-3" strokeWidth={3} />}
        </span>
        {mode === 'capsule' && <span>{propDef.name}</span>}
      </button>
    );
  }

  // RATING
  if (propDef.type === 'number' && config.display === 'rating') {
    const currentRating =
      typeof coerced.value === 'number' ? Math.max(0, Math.min(5, Math.round(coerced.value))) : 0;
    return (
      <div
        className={`inline-flex items-center gap-0.5 ${
          mode === 'capsule' ? 'rounded-[8px] bg-[var(--bg-subtle)] px-2 py-0.5' : ''
        }`}
        onClick={(e) => e.stopPropagation()}
        aria-label={`${propDef.name}: ${currentRating} 星`}
      >
        {mode === 'capsule' && (
          <span className="mr-1 text-[11px] text-[var(--text-muted)]">{propDef.name}</span>
        )}
        {[1, 2, 3, 4, 5].map((star) => (
          <button
            key={star}
            type="button"
            disabled={readOnly}
            onClick={() => {
              const next = currentRating === star ? null : star;
              void setScalar('number', next);
            }}
            className="p-0.5 transition-transform hover:scale-110 disabled:pointer-events-none"
            aria-label={`${star} 星`}
          >
            <Star
              className={`h-3.5 w-3.5 ${
                star <= currentRating
                  ? 'fill-[var(--text-primary)] text-[var(--text-primary)]'
                  : 'text-[var(--text-muted)]/40 hover:text-[var(--text-secondary)]'
              }`}
            />
          </button>
        ))}
      </div>
    );
  }

  // SELECT
  if (propDef.type === 'select') {
    const selectedId = typeof coerced.value === 'string' ? coerced.value : null;
    const selectedOpt = selectedId ? optionsMap[selectedId] : undefined;

    return (
      <div ref={popoverRef} className="relative inline-block" onClick={(e) => e.stopPropagation()}>
        <button
          type="button"
          disabled={readOnly}
          onClick={() => setEditing((v) => !v)}
          className={`inline-flex min-h-[24px] items-center gap-1 rounded-[8px] px-1.5 py-0.5 text-xs transition-colors hover:bg-[var(--bg-hover)] ${
            mode === 'capsule' ? 'bg-[var(--bg-subtle)] px-2' : ''
          }`}
        >
          {mode === 'capsule' && (
            <span className="text-[11px] text-[var(--text-muted)]">{propDef.name}:</span>
          )}
          {selectedOpt ? (
            <span
              className={`rounded-full px-2 py-0.5 text-xs font-medium ${getOptionBadgeClass(selectedOpt.color)}`}
            >
              {selectedOpt.label}
            </span>
          ) : selectedId ? (
            <span className="rounded-full bg-[var(--bg-subtle)] px-2 py-0.5 text-xs text-[var(--text-secondary)]">
              {selectedId}
            </span>
          ) : (
            <span className="text-[var(--text-muted)]/60">
              {mode === 'table' ? '—' : '未设置'}
            </span>
          )}
        </button>

        {editing && !readOnly && (
          <div className="mote-popover absolute left-0 top-full z-40 mt-1 w-48 rounded-[10px] p-1.5">
            <div className="max-h-44 space-y-0.5 overflow-y-auto mote-scroll">
              {activeOptions.map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  onClick={() => {
                    void setScalar('select', opt.id);
                    setEditing(false);
                  }}
                  className="flex w-full items-center justify-between rounded-[8px] px-2 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)]"
                >
                  <span
                    className={`rounded-full px-2 py-0.5 font-medium ${getOptionBadgeClass(opt.color)}`}
                  >
                    {opt.label}
                  </span>
                  {selectedId === opt.id && <Check className="h-3.5 w-3.5 text-[var(--accent)]" />}
                </button>
              ))}
              {selectedId && (
                <button
                  type="button"
                  onClick={() => {
                    void setScalar('select', null);
                    setEditing(false);
                  }}
                  className="flex w-full items-center gap-1 rounded-[8px] px-2 py-1.5 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)]"
                >
                  <X className="h-3 w-3" /> 清除
                </button>
              )}
            </div>
            <div className="mt-1.5 flex items-center gap-1 border-t border-[var(--border-faint)] pt-1.5">
              <input
                type="text"
                value={newOptLabel}
                onChange={(e) => setNewOptLabel(e.target.value)}
                onKeyDown={async (e) => {
                  if (e.key === 'Enter' && newOptLabel.trim()) {
                    e.preventDefault();
                    const created = await handleCreateOption(newOptLabel);
                    if (created) await setScalar('select', created.id);
                    setNewOptLabel('');
                    setEditing(false);
                  }
                }}
                placeholder="新选项…"
                className="min-w-0 flex-1 rounded-[8px] bg-[var(--bg-subtle)] px-2 py-1 text-xs outline-none"
              />
              <button
                type="button"
                onClick={async () => {
                  const created = await handleCreateOption(newOptLabel);
                  if (created) await setScalar('select', created.id);
                  setNewOptLabel('');
                  setEditing(false);
                }}
                className="rounded-[6px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                <Plus className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        )}
      </div>
    );
  }

  // MULTI_SELECT
  if (propDef.type === 'multi_select') {
    const selectedIds = Array.isArray(coerced.value) ? coerced.value : [];
    const selectedSet = new Set(selectedIds);
    const isTags = propDef.id === SYS_PROP_TAGS_ID;

    return (
      <div ref={popoverRef} className="relative inline-block" onClick={(e) => e.stopPropagation()}>
        <button
          type="button"
          disabled={readOnly}
          onClick={() => setEditing((v) => !v)}
          className="inline-flex flex-wrap items-center gap-1 rounded-[8px] px-1 py-0.5 text-left text-xs transition-colors hover:bg-[var(--bg-hover)]"
        >
          {selectedIds.length > 0 ? (
            selectedIds.map((id) => {
              const opt = optionsMap[id];
              return (
                <span
                  key={id}
                  className={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${getOptionBadgeClass(opt?.color)}`}
                >
                  {isTags ? '#' : ''}
                  {opt?.label ?? id}
                </span>
              );
            })
          ) : (
            <span className="text-[var(--text-muted)]/60">
              {mode === 'table' ? '—' : isTags ? '+ #标签' : '未设置'}
            </span>
          )}
        </button>

        {editing && !readOnly && (
          <div className="mote-popover absolute left-0 top-full z-40 mt-1 w-52 rounded-[10px] p-1.5">
            <div className="max-h-44 space-y-0.5 overflow-y-auto mote-scroll">
              {activeOptions.map((opt) => {
                const active = selectedSet.has(opt.id);
                return (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => {
                      const next = active
                        ? selectedIds.filter((i) => i !== opt.id)
                        : [...selectedIds, opt.id];
                      void setMultiIds(next);
                    }}
                    className="flex w-full items-center justify-between rounded-[8px] px-2 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)]"
                  >
                    <span
                      className={`rounded-full px-2 py-0.5 font-medium ${getOptionBadgeClass(opt.color)}`}
                    >
                      {isTags ? '#' : ''}
                      {opt.label}
                    </span>
                    {active && <Check className="h-3.5 w-3.5 text-[var(--accent)]" />}
                  </button>
                );
              })}
            </div>
            <div className="mt-1.5 flex items-center gap-1 border-t border-[var(--border-faint)] pt-1.5">
              <input
                type="text"
                value={newOptLabel}
                onChange={(e) => setNewOptLabel(e.target.value)}
                onKeyDown={async (e) => {
                  if (e.key === 'Enter' && newOptLabel.trim()) {
                    e.preventDefault();
                    const created = await handleCreateOption(newOptLabel);
                    if (created && !selectedSet.has(created.id)) {
                      await setMultiIds([...selectedIds, created.id]);
                    }
                    setNewOptLabel('');
                  }
                }}
                placeholder={isTags ? '输入新标签回车…' : '新选项回车…'}
                className="min-w-0 flex-1 rounded-[8px] bg-[var(--bg-subtle)] px-2 py-1 text-xs outline-none"
              />
              <button
                type="button"
                onClick={async () => {
                  const created = await handleCreateOption(newOptLabel);
                  if (created && !selectedSet.has(created.id)) {
                    await setMultiIds([...selectedIds, created.id]);
                  }
                  setNewOptLabel('');
                }}
                className="rounded-[6px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                <Plus className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        )}
      </div>
    );
  }

  // DATE
  if (propDef.type === 'date') {
    const valStr = typeof coerced.value === 'string' ? coerced.value : '';
    return (
      <div
        className={`inline-flex items-center gap-1 ${
          mode === 'capsule' ? 'rounded-[8px] bg-[var(--bg-subtle)] px-2 py-0.5' : ''
        }`}
        onClick={(e) => e.stopPropagation()}
      >
        {mode === 'capsule' && (
          <span className="text-[11px] text-[var(--text-muted)]">{propDef.name}:</span>
        )}
        <input
          type="date"
          disabled={readOnly}
          value={valStr}
          onChange={(e) => {
            const v = e.target.value.trim();
            void setScalar('date', v || null);
          }}
          className="rounded bg-transparent px-1 py-0.5 text-xs text-[var(--text-primary)] outline-none hover:bg-[var(--bg-hover)] focus:bg-[var(--bg-subtle)]"
        />
      </div>
    );
  }

  // TEXT, NUMBER (plain), URL
  const displayValue =
    coerced.value !== null && coerced.value !== undefined && coerced.value !== ''
      ? String(coerced.value)
      : '';

  const commitScalar = async () => {
    setEditing(false);
    const trimmed = draftText.trim();
    if (!trimmed) {
      await setScalar(propDef.type as 'text' | 'number' | 'url', null);
      return;
    }
    if (propDef.type === 'number') {
      const parsed = Number(trimmed);
      if (Number.isFinite(parsed)) {
        await setScalar('number', parsed);
      }
      return;
    }
    await setScalar(propDef.type as 'text' | 'url', trimmed);
  };

  if (editing && !readOnly) {
    return (
      <div className="inline-flex items-center" onClick={(e) => e.stopPropagation()}>
        <input
          autoFocus
          type={propDef.type === 'number' ? 'number' : propDef.type === 'url' ? 'url' : 'text'}
          value={draftText}
          onChange={(e) => setDraftText(e.target.value)}
          onBlur={() => void commitScalar()}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              void commitScalar();
            } else if (e.key === 'Escape') {
              setEditing(false);
            }
          }}
          className="w-36 rounded-[8px] border border-[var(--accent)] bg-[var(--bg-paper)] px-2 py-0.5 text-xs text-[var(--text-primary)] outline-none"
        />
      </div>
    );
  }

  return (
    <div
      className="inline-flex max-w-[220px] items-center gap-1"
      onClick={(e) => {
        e.stopPropagation();
        if (readOnly) return;
        setDraftText(displayValue);
        setEditing(true);
      }}
    >
      <button
        type="button"
        disabled={readOnly}
        className={`inline-flex max-w-full items-center gap-1 truncate rounded-[8px] px-1.5 py-0.5 text-left text-xs transition-colors hover:bg-[var(--bg-hover)] ${
          mode === 'capsule' ? 'bg-[var(--bg-subtle)] px-2' : ''
        }`}
      >
        {mode === 'capsule' && (
          <span className="shrink-0 text-[11px] text-[var(--text-muted)]">{propDef.name}:</span>
        )}
        {displayValue ? (
          <span
            className={`truncate ${
              propDef.type === 'url'
                ? 'text-[var(--link-color)] underline decoration-[var(--link-color)]/40'
                : 'text-[var(--text-primary)]'
            }`}
          >
            {displayValue}
          </span>
        ) : (
          <span className="text-[var(--text-muted)]/60">
            {mode === 'table' ? '—' : '点击填写'}
          </span>
        )}
      </button>
      {propDef.type === 'url' && displayValue && (
        <a
          href={/^https?:\/\//i.test(displayValue) ? displayValue : `https://${displayValue}`}
          target="_blank"
          rel="noopener noreferrer"
          onClick={(e) => e.stopPropagation()}
          className="shrink-0 rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--link-color)]"
          title="打开链接"
        >
          <ExternalLink className="h-3 w-3" />
        </a>
      )}
    </div>
  );
}

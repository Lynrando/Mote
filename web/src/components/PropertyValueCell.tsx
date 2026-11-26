import { Check, ExternalLink, Plus, Star, X } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { SYS_PROP_TAGS_ID, generateUUIDv7, orderAtEnd } from '../core';
import {
  coercePropertyValue,
  parsePropertyConfig,
  type NotePropertyValueRecord,
  type PropertyDefinitionRecord,
  type PropertyOption,
} from '../db';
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
  const { services } = useMote();
  const { repo } = services;

  const config = parsePropertyConfig(propDef.config_json);
  const coerced = coercePropertyValue(valueRecord, propDef.type);
  const optionsMap = config.options ?? {};
  const activeOptions: PropertyOption[] = Object.values(optionsMap)
    .filter((o) => !o.deleted_hlc)
    .sort((a, b) => (a.order < b.order ? -1 : a.order > b.order ? 1 : 0));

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

  const handleCreateOption = async (label: string): Promise<PropertyOption | null> => {
    const trimmed = label.trim();
    if (!trimmed) return null;
    if (propDef.id === SYS_PROP_TAGS_ID) {
      return repo.ensureTagOption(trimmed);
    }
    const existing = activeOptions.find((o) => o.label.toLowerCase() === trimmed.toLowerCase());
    if (existing) return existing;

    const hlc = await repo.tickHlc();
    const id = generateUUIDv7();
    const color = OPTION_COLORS[activeOptions.length % OPTION_COLORS.length]!;
    const newOpt: PropertyOption = {
      id,
      label: trimmed,
      color,
      order: orderAtEnd(activeOptions.map((o) => o.order)),
      updated_hlc: hlc,
      deleted_hlc: null,
    };
    await repo.updatePropertyDefinition(propDef.id, {
      config: {
        ...config,
        options: {
          ...optionsMap,
          [id]: newOpt,
        },
      },
    });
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
          void repo.setScalarPropertyValue(noteId, propDef.id, 'checkbox', !checked);
        }}
        className={`inline-flex items-center gap-1.5 rounded-md transition-colors ${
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

  // RATING (number with display === 'rating')
  if (propDef.type === 'number' && config.display === 'rating') {
    const currentRating = typeof coerced.value === 'number' ? Math.max(0, Math.min(5, Math.round(coerced.value))) : 0;
    return (
      <div
        className={`inline-flex items-center gap-0.5 ${
          mode === 'capsule' ? 'rounded-md bg-[var(--bg-subtle)] px-2 py-0.5' : ''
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
              void repo.setScalarPropertyValue(noteId, propDef.id, 'number', next);
            }}
            className="p-0.5 transition-transform hover:scale-110 disabled:pointer-events-none"
            aria-label={`${star} 星`}
          >
            <Star
              className={`h-3.5 w-3.5 ${
                star <= currentRating
                  ? 'fill-amber-400 text-amber-400'
                  : 'text-[var(--text-muted)]/40 hover:text-amber-400/70'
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
          className={`inline-flex min-h-[24px] items-center gap-1 rounded-md px-1.5 py-0.5 text-xs transition-colors hover:bg-[var(--bg-hover)] ${
            mode === 'capsule' ? 'bg-[var(--bg-subtle)] px-2' : ''
          }`}
        >
          {mode === 'capsule' && (
            <span className="text-[11px] text-[var(--text-muted)]">{propDef.name}:</span>
          )}
          {selectedOpt ? (
            <span className={`rounded-full px-2 py-0.5 text-xs font-medium ${getOptionBadgeClass(selectedOpt.color)}`}>
              {selectedOpt.label}
            </span>
          ) : selectedId ? (
            <span className="rounded-full bg-[var(--bg-subtle)] px-2 py-0.5 text-xs text-[var(--text-secondary)]">
              {selectedId}
            </span>
          ) : (
            <span className="text-[var(--text-muted)]/60">{mode === 'table' ? '—' : '未设置'}</span>
          )}
        </button>

        {editing && !readOnly && (
          <div className="absolute left-0 top-full z-40 mt-1 w-48 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-2 shadow-lg">
            <div className="max-h-44 space-y-0.5 overflow-y-auto mote-scroll">
              {activeOptions.map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  onClick={() => {
                    void repo.setScalarPropertyValue(noteId, propDef.id, 'select', opt.id);
                    setEditing(false);
                  }}
                  className="flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)]"
                >
                  <span className={`rounded-full px-2 py-0.5 font-medium ${getOptionBadgeClass(opt.color)}`}>
                    {opt.label}
                  </span>
                  {selectedId === opt.id && <Check className="h-3.5 w-3.5 text-[var(--accent)]" />}
                </button>
              ))}
              {selectedId && (
                <button
                  type="button"
                  onClick={() => {
                    void repo.setScalarPropertyValue(noteId, propDef.id, 'select', null);
                    setEditing(false);
                  }}
                  className="flex w-full items-center gap-1 rounded-md px-2 py-1.5 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)]"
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
                    if (created) {
                      await repo.setScalarPropertyValue(noteId, propDef.id, 'select', created.id);
                    }
                    setNewOptLabel('');
                    setEditing(false);
                  }
                }}
                placeholder="新选项…"
                className="min-w-0 flex-1 rounded bg-[var(--bg-subtle)] px-2 py-1 text-xs outline-none"
              />
              <button
                type="button"
                onClick={async () => {
                  const created = await handleCreateOption(newOptLabel);
                  if (created) {
                    await repo.setScalarPropertyValue(noteId, propDef.id, 'select', created.id);
                  }
                  setNewOptLabel('');
                  setEditing(false);
                }}
                className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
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
          className="inline-flex flex-wrap items-center gap-1 rounded-md px-1 py-0.5 text-left text-xs transition-colors hover:bg-[var(--bg-hover)]"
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
          <div className="absolute left-0 top-full z-40 mt-1 w-52 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-2 shadow-lg">
            <div className="max-h-44 space-y-0.5 overflow-y-auto mote-scroll">
              {activeOptions.map((opt) => {
                const active = selectedSet.has(opt.id);
                return (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => {
                      void repo.setMultiSelectOption(noteId, propDef.id, opt.id, !active);
                    }}
                    className="flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)]"
                  >
                    <span className={`rounded-full px-2 py-0.5 font-medium ${getOptionBadgeClass(opt.color)}`}>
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
                    if (created) {
                      await repo.setMultiSelectOption(noteId, propDef.id, created.id, true);
                    }
                    setNewOptLabel('');
                  }
                }}
                placeholder={isTags ? '输入新标签回车…' : '新选项回车…'}
                className="min-w-0 flex-1 rounded bg-[var(--bg-subtle)] px-2 py-1 text-xs outline-none"
              />
              <button
                type="button"
                onClick={async () => {
                  const created = await handleCreateOption(newOptLabel);
                  if (created) {
                    await repo.setMultiSelectOption(noteId, propDef.id, created.id, true);
                  }
                  setNewOptLabel('');
                }}
                className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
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
          mode === 'capsule' ? 'rounded-md bg-[var(--bg-subtle)] px-2 py-0.5' : ''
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
            void repo.setScalarPropertyValue(noteId, propDef.id, 'date', v || null);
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
      await repo.setScalarPropertyValue(noteId, propDef.id, propDef.type as 'text' | 'number' | 'url', null);
      return;
    }
    if (propDef.type === 'number') {
      const parsed = Number(trimmed);
      if (Number.isFinite(parsed)) {
        await repo.setScalarPropertyValue(noteId, propDef.id, 'number', parsed);
      }
      return;
    }
    await repo.setScalarPropertyValue(noteId, propDef.id, propDef.type as 'text' | 'url', trimmed);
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
          className="w-36 rounded-md border border-[var(--accent)] bg-[var(--bg-paper)] px-2 py-0.5 text-xs text-[var(--text-primary)] outline-none"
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
        className={`inline-flex max-w-full items-center gap-1 truncate rounded-md px-1.5 py-0.5 text-left text-xs transition-colors hover:bg-[var(--bg-hover)] ${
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
                ? 'text-[var(--accent)] underline decoration-[var(--accent)]/40'
                : 'text-[var(--text-primary)]'
            }`}
          >
            {displayValue}
          </span>
        ) : coerced.invalidRaw ? (
          <span className="truncate text-amber-600 dark:text-amber-400" title="原始值与当前类型不匹配">
            {coerced.invalidRaw}
          </span>
        ) : (
          <span className="text-[var(--text-muted)]/60">{mode === 'table' ? '—' : '点击填写'}</span>
        )}
      </button>
      {propDef.type === 'url' && displayValue && (
        <a
          href={/^https?:\/\//i.test(displayValue) ? displayValue : `https://${displayValue}`}
          target="_blank"
          rel="noopener noreferrer"
          onClick={(e) => e.stopPropagation()}
          className="shrink-0 rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--accent)]"
          title="打开链接"
        >
          <ExternalLink className="h-3 w-3" />
        </a>
      )}
    </div>
  );
}

import { Plus, Star, Trash2, X } from 'lucide-react';
import { useState } from 'react';
import { generateUUIDv7, orderAtEnd } from '../core';
import {
  parsePropertyConfig,
  type PropertyConfig,
  type PropertyDefinitionRecord,
  type PropertyOption,
  type PropertyType,
} from '../db';
import { useMote } from '../hooks/moteContext';
import { OPTION_COLORS, PROPERTY_TYPE_LABELS, getOptionBadgeClass } from './ui/utils';

type CreatePropertyKind = PropertyType | 'rating';

interface PropertySchemaModalProps {
  databaseId: string | null;
  title: string;
  properties: PropertyDefinitionRecord[];
  onClose: () => void;
  onCreated?: (def: PropertyDefinitionRecord) => void;
}

const CREATE_TYPE_OPTIONS: Array<{ value: CreatePropertyKind; label: string }> = [
  { value: 'text', label: '文本' },
  { value: 'select', label: '单选' },
  { value: 'multi_select', label: '多选' },
  { value: 'number', label: '数字' },
  { value: 'rating', label: '评分 (1–5 星)' },
  { value: 'date', label: '日期' },
  { value: 'checkbox', label: '复选框' },
  { value: 'url', label: '链接' },
];

export function PropertySchemaModal({
  databaseId,
  title,
  properties,
  onClose,
  onCreated,
}: PropertySchemaModalProps) {
  const { services } = useMote();
  const { repo } = services;

  const [newName, setNewName] = useState('');
  const [newKind, setNewKind] = useState<CreatePropertyKind>('select');
  const [initialOptionsText, setInitialOptionsText] = useState('');
  const [addingOptionFor, setAddingOptionFor] = useState<string | null>(null);
  const [optionInput, setOptionInput] = useState('');

  const handleCreate = async () => {
    const trimmed = newName.trim();
    if (!trimmed) return;

    const realType: PropertyType = newKind === 'rating' ? 'number' : newKind;
    const config: PropertyConfig = {};

    if (newKind === 'rating') {
      config.display = 'rating';
    } else if (realType === 'select' || realType === 'multi_select') {
      const labels = initialOptionsText
        .split(/[,，\n]/)
        .map((s) => s.trim())
        .filter(Boolean);
      const options: Record<string, PropertyOption> = {};
      const orders: string[] = [];
      const hlc = await repo.tickHlc();
      labels.forEach((lbl, idx) => {
        const id = generateUUIDv7();
        const ord = orderAtEnd(orders);
        orders.push(ord);
        options[id] = {
          id,
          label: lbl,
          color: OPTION_COLORS[idx % OPTION_COLORS.length]!,
          order: ord,
          updated_hlc: hlc,
          deleted_hlc: null,
        };
      });
      config.options = options;
    }

    const created = await repo.createPropertyDefinition({
      database_id: databaseId,
      name: trimmed,
      type: realType,
      config,
    });
    setNewName('');
    setInitialOptionsText('');
    onCreated?.(created);
  };

  const handleAddOption = async (prop: PropertyDefinitionRecord) => {
    const trimmed = optionInput.trim();
    if (!trimmed) return;
    const cfg = parsePropertyConfig(prop.config_json);
    const options = { ...(cfg.options ?? {}) };
    const existingOrders = Object.values(options).map((o) => o.order);
    const id = generateUUIDv7();
    const hlc = await repo.tickHlc();
    options[id] = {
      id,
      label: trimmed,
      color: OPTION_COLORS[Object.keys(options).length % OPTION_COLORS.length]!,
      order: orderAtEnd(existingOrders),
      updated_hlc: hlc,
      deleted_hlc: null,
    };
    await repo.updatePropertyDefinition(prop.id, {
      config: { ...cfg, options },
    });
    setOptionInput('');
    setAddingOptionFor(null);
  };

  const handleDeleteOption = async (prop: PropertyDefinitionRecord, optId: string) => {
    const cfg = parsePropertyConfig(prop.config_json);
    const options = { ...(cfg.options ?? {}) };
    const target = options[optId];
    if (!target) return;
    const hlc = await repo.tickHlc();
    options[optId] = { ...target, deleted_hlc: hlc, updated_hlc: hlc };
    await repo.updatePropertyDefinition(prop.id, {
      config: { ...cfg, options },
    });
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-end justify-center bg-black/25 backdrop-blur-[1px] sm:items-center"
      onClick={onClose}
    >
      <div
        className="flex max-h-[85dvh] w-full max-w-md flex-col rounded-t-2xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-5 shadow-xl sm:rounded-2xl"
        onClick={(e) => e.stopPropagation()}
        role="dialog"
        aria-label={title}
      >
        <div className="mb-4 flex items-center justify-between">
          <h3 className="text-sm font-semibold text-[var(--text-primary)]">{title}</h3>
          <button
            type="button"
            onClick={onClose}
            className="rounded-md p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Create new property */}
        <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/50 p-3">
          <div className="flex flex-wrap gap-2">
            <input
              type="text"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void handleCreate();
                }
              }}
              placeholder="属性名称（如 状态、评分、截止日期）"
              className="min-w-[140px] flex-1 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
            />
            <select
              value={newKind}
              onChange={(e) => setNewKind(e.target.value as CreatePropertyKind)}
              aria-label="属性类型"
              className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-paper)] px-2 py-1.5 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
            >
              {CREATE_TYPE_OPTIONS.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </select>
          </div>

          {(newKind === 'select' || newKind === 'multi_select') && (
            <input
              type="text"
              value={initialOptionsText}
              onChange={(e) => setInitialOptionsText(e.target.value)}
              placeholder="初始选项（逗号分隔，可选，如：待办, 进行中, 已完成）"
              className="mt-2 w-full rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
            />
          )}

          <div className="mt-2.5 flex justify-end">
            <button
              type="button"
              disabled={!newName.trim()}
              onClick={() => void handleCreate()}
              className="inline-flex items-center gap-1 rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-medium text-white transition-opacity hover:opacity-90 disabled:opacity-40"
            >
              <Plus className="h-3.5 w-3.5" />
              添加属性
            </button>
          </div>
        </div>

        {/* Existing properties list */}
        <div className="mt-4 flex-1 space-y-2 overflow-y-auto mote-scroll">
          {properties.length === 0 ? (
            <p className="py-6 text-center text-xs text-[var(--text-muted)]">
              尚未添加自定义属性
            </p>
          ) : (
            properties.map((prop) => {
              const cfg = parsePropertyConfig(prop.config_json);
              const isRating = prop.type === 'number' && cfg.display === 'rating';
              const activeOpts = Object.values(cfg.options ?? {}).filter((o) => !o.deleted_hlc);
              return (
                <div
                  key={prop.id}
                  className="rounded-xl border border-[var(--border-faint)] bg-[var(--bg-paper)] p-3"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className="truncate text-sm font-medium text-[var(--text-primary)]">
                        {prop.name}
                      </span>
                      <span className="inline-flex items-center gap-1 rounded-md bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)]">
                        {isRating ? (
                          <>
                            <Star className="h-3 w-3 text-amber-400" />
                            评分
                          </>
                        ) : (
                          PROPERTY_TYPE_LABELS[prop.type]
                        )}
                      </span>
                    </div>
                    <button
                      type="button"
                      onClick={() => void repo.softDeletePropertyDefinition(prop.id)}
                      className="rounded p-1 text-[var(--text-muted)] hover:bg-rose-500/10 hover:text-rose-500"
                      title="删除属性"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>

                  {(prop.type === 'select' || prop.type === 'multi_select') && (
                    <div className="mt-2 flex flex-wrap items-center gap-1.5">
                      {activeOpts.map((opt) => (
                        <span
                          key={opt.id}
                          className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium ${getOptionBadgeClass(opt.color)}`}
                        >
                          {opt.label}
                          <button
                            type="button"
                            onClick={() => void handleDeleteOption(prop, opt.id)}
                            className="opacity-60 hover:opacity-100"
                          >
                            <X className="h-2.5 w-2.5" />
                          </button>
                        </span>
                      ))}
                      {addingOptionFor === prop.id ? (
                        <input
                          autoFocus
                          type="text"
                          value={optionInput}
                          onChange={(e) => setOptionInput(e.target.value)}
                          onBlur={() => {
                            if (optionInput.trim()) void handleAddOption(prop);
                            else setAddingOptionFor(null);
                          }}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter') {
                              e.preventDefault();
                              void handleAddOption(prop);
                            } else if (e.key === 'Escape') {
                              setAddingOptionFor(null);
                              setOptionInput('');
                            }
                          }}
                          placeholder="选项名…"
                          className="w-24 rounded-full border border-[var(--accent)] bg-transparent px-2 py-0.5 text-[11px] outline-none"
                        />
                      ) : (
                        <button
                          type="button"
                          onClick={() => {
                            setAddingOptionFor(prop.id);
                            setOptionInput('');
                          }}
                          className="inline-flex items-center gap-0.5 rounded-full border border-dashed border-[var(--border-subtle)] px-2 py-0.5 text-[11px] text-[var(--text-muted)] hover:border-[var(--text-muted)] hover:text-[var(--text-primary)]"
                        >
                          <Plus className="h-3 w-3" /> 选项
                        </button>
                      )}
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}

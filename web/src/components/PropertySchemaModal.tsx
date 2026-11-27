import { Plus, Star, Trash2, X } from 'lucide-react';
import { useState } from 'react';
import {
  getActivePropertyOptions,
  orderAtEnd,
  parsePropertyConfig,
  randomId,
  type PropertyConfig,
  type PropertyDefinitionRecord,
  type PropertyOption,
  type PropertyType,
} from '../core';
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
  const { api, refreshWorkspace } = useMote();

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
      labels.forEach((lbl, idx) => {
        const id = randomId();
        const ord = orderAtEnd(orders);
        orders.push(ord);
        options[id] = {
          id,
          label: lbl,
          color: OPTION_COLORS[idx % OPTION_COLORS.length]!,
          order: ord,
        };
      });
      config.options = options;
    }

    const created = await api.createProperty({
      database_id: databaseId,
      name: trimmed,
      type: realType,
      config,
    });
    await refreshWorkspace();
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
    const id = randomId();
    options[id] = {
      id,
      label: trimmed,
      color: OPTION_COLORS[Object.keys(options).length % OPTION_COLORS.length]!,
      order: orderAtEnd(existingOrders),
    };
    await api.patchProperty(prop.id, {
      config: { ...cfg, options },
    });
    await refreshWorkspace();
    setOptionInput('');
    setAddingOptionFor(null);
  };

  const handleDeleteOption = async (prop: PropertyDefinitionRecord, optId: string) => {
    const cfg = parsePropertyConfig(prop.config_json);
    const options = { ...(cfg.options ?? {}) };
    delete options[optId];
    await api.patchProperty(prop.id, {
      config: { ...cfg, options },
    });
    await refreshWorkspace();
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[1px]"
      onClick={onClose}
    >
      <div
        className="mote-popover flex max-h-[85dvh] w-full max-w-md flex-col rounded-[16px] p-5"
        onClick={(e) => e.stopPropagation()}
        role="dialog"
        aria-label={title}
      >
        <div className="mb-4 flex items-center justify-between">
          <h3 className="text-sm font-medium text-[var(--text-primary)]">{title}</h3>
          <button
            type="button"
            onClick={onClose}
            className="rounded-[8px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="rounded-[12px] bg-[var(--bg-subtle)] p-3">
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
              className="min-w-[140px] flex-1 rounded-[10px] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none mote-frame focus:ring-1 focus:ring-[var(--accent)]"
            />
            <select
              value={newKind}
              onChange={(e) => setNewKind(e.target.value as CreatePropertyKind)}
              aria-label="属性类型"
              className="rounded-[10px] bg-[var(--bg-paper)] px-2 py-1.5 text-xs text-[var(--text-primary)] outline-none mote-frame focus:ring-1 focus:ring-[var(--accent)]"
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
              placeholder="初始选项（逗号分隔，如：待办, 进行中, 已完成）"
              className="mt-2 w-full rounded-[10px] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none mote-frame focus:ring-1 focus:ring-[var(--accent)]"
            />
          )}

          <div className="mt-2.5 flex justify-end">
            <button
              type="button"
              disabled={!newName.trim()}
              onClick={() => void handleCreate()}
              className="inline-flex items-center gap-1 rounded-[10px] bg-[var(--text-primary)] px-3 py-1.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88 disabled:opacity-40"
            >
              <Plus className="h-3.5 w-3.5" />
              添加属性
            </button>
          </div>
        </div>

        <div className="mt-4 flex-1 space-y-2 overflow-y-auto mote-scroll">
          {properties.length === 0 ? (
            <p className="py-6 text-center text-xs text-[var(--text-muted)]">
              尚未添加自定义属性
            </p>
          ) : (
            properties.map((prop) => {
              const cfg = parsePropertyConfig(prop.config_json);
              const isRating = prop.type === 'number' && cfg.display === 'rating';
              const activeOpts = getActivePropertyOptions(prop.config_json);
              return (
                <div key={prop.id} className="rounded-[12px] bg-[var(--bg-paper)] p-3 mote-frame">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className="truncate text-sm font-medium text-[var(--text-primary)]">
                        {prop.name}
                      </span>
                      <span className="inline-flex items-center gap-1 rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)]">
                        {isRating ? (
                          <>
                            <Star className="h-3 w-3 opacity-70" />
                            评分
                          </>
                        ) : (
                          PROPERTY_TYPE_LABELS[prop.type]
                        )}
                      </span>
                    </div>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.deleteProperty(prop.id);
                        await refreshWorkspace();
                      }}
                      className="rounded-[6px] p-1 text-[var(--text-muted)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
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

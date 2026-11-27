import { LayoutTemplate, X } from 'lucide-react';
import { useEffect, useState, type FormEvent } from 'react';
import type { TemplateRecord, TemplateScope } from '../core';
import { useMote } from '../hooks/moteContext';
import { TEMPLATE_EMOJI_PRESETS, TEMPLATE_SCOPE_LABELS } from './ui/utils';

interface SaveAsTemplateModalProps {
  noteId: string;
  defaultName: string;
  defaultScope?: TemplateScope;
  tagCount: number;
  propertyCount: number;
  onBeforeSave: () => Promise<void>;
  onSaved: (template: TemplateRecord) => void;
  onClose: () => void;
}

const SCOPE_OPTIONS: readonly TemplateScope[] = ['any', 'note', 'database'];

export function SaveAsTemplateModal({
  noteId,
  defaultName,
  defaultScope = 'any',
  tagCount,
  propertyCount,
  onBeforeSave,
  onSaved,
  onClose,
}: SaveAsTemplateModalProps) {
  const { api, refreshWorkspace, pushToast } = useMote();

  const [name, setName] = useState(defaultName);
  const [icon, setIcon] = useState('📝');
  const [description, setDescription] = useState('');
  const [scope, setScope] = useState<TemplateScope>(defaultScope);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose]);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const trimmedName = name.trim();
    if (!trimmedName || saving) return;

    setSaving(true);
    try {
      await onBeforeSave();
      const created = await api.saveNoteAsTemplate({
        from_note_id: noteId,
        name: trimmedName,
        icon: icon.trim(),
        description: description.trim(),
        scope,
      });
      await refreshWorkspace();
      onSaved(created);
      onClose();
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '保存为模板失败',
        description: err instanceof Error ? err.message : undefined,
      });
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[1px]"
      onClick={onClose}
      data-testid="save-as-template-backdrop"
    >
      <div
        role="dialog"
        aria-label="存为模板"
        data-testid="save-as-template-modal"
        className="mote-popover w-full max-w-md rounded-[16px] p-5"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <LayoutTemplate
              className="h-4 w-4 text-[var(--icon-primary)] opacity-70"
              strokeWidth={1.7}
            />
            <h2 className="text-sm font-medium text-[var(--text-primary)]">存为模板</h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭弹窗"
            className="rounded-[8px] p-1 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="mt-4 space-y-4">
          {/* Icon + Name */}
          <div className="space-y-1.5">
            <label
              htmlFor="save-template-name"
              className="block text-[11px] font-medium text-[var(--text-muted)]"
            >
              模板名称与图标
            </label>
            <div className="flex items-center gap-2">
              <input
                type="text"
                value={icon}
                onChange={(e) => setIcon(e.target.value)}
                aria-label="模板图标"
                data-testid="save-template-icon-input"
                maxLength={8}
                placeholder="📝"
                className="h-9 w-11 shrink-0 rounded-[10px] bg-[var(--bg-subtle)] text-center text-base outline-none focus:ring-1 focus:ring-[var(--accent)]"
              />
              <input
                id="save-template-name"
                autoFocus
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="例如：周会纪要"
                data-testid="save-template-name-input"
                className="h-9 min-w-0 flex-1 rounded-[10px] bg-[var(--bg-subtle)] px-3 text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none focus:ring-1 focus:ring-[var(--accent)]"
              />
            </div>
            <div className="flex flex-wrap items-center gap-1 pt-0.5">
              {TEMPLATE_EMOJI_PRESETS.slice(0, 10).map((emoji) => (
                <button
                  key={emoji}
                  type="button"
                  onClick={() => setIcon(emoji)}
                  className={`flex h-6 w-6 items-center justify-center rounded-[6px] text-xs transition-colors ${
                    icon === emoji
                      ? 'bg-[var(--bg-active)] ring-1 ring-[var(--border-subtle)]'
                      : 'hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  {emoji}
                </button>
              ))}
            </div>
          </div>

          {/* Description */}
          <div className="space-y-1.5">
            <label
              htmlFor="save-template-desc"
              className="block text-[11px] font-medium text-[var(--text-muted)]"
            >
              模板简介
            </label>
            <input
              id="save-template-desc"
              type="text"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="简短描述此模板的适用场景（可选）"
              data-testid="save-template-desc-input"
              className="h-9 w-full rounded-[10px] bg-[var(--bg-subtle)] px-3 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none focus:ring-1 focus:ring-[var(--accent)]"
            />
          </div>

          {/* Scope */}
          <div className="space-y-1.5">
            <span className="block text-[11px] font-medium text-[var(--text-muted)]">适用范围</span>
            <div
              role="radiogroup"
              aria-label="模板适用范围"
              className="grid grid-cols-3 gap-1 rounded-[12px] bg-[var(--bg-subtle)] p-1 text-xs"
            >
              {SCOPE_OPTIONS.map((opt) => (
                <button
                  key={opt}
                  type="button"
                  role="radio"
                  aria-checked={scope === opt}
                  data-testid={`save-template-scope-${opt}`}
                  onClick={() => setScope(opt)}
                  className={`rounded-[9px] px-2 py-1.5 text-center transition-colors ${
                    scope === opt
                      ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                      : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                  }`}
                >
                  {TEMPLATE_SCOPE_LABELS[opt]}
                </button>
              ))}
            </div>
          </div>

          {/* Quiet capture summary */}
          <p className="text-[11px] leading-relaxed text-[var(--text-muted)]">
            将自动保存当前文档的正文内容
            {tagCount > 0 ? `、${tagCount} 个标签` : ''}
            {propertyCount > 0 ? `与 ${propertyCount} 项属性` : ''}
            ，原文档不会受到影响。
          </p>

          <div className="flex items-center justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              className="rounded-[10px] px-3 py-1.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={!name.trim() || saving}
              data-testid="save-template-submit-btn"
              className="rounded-[10px] bg-[var(--text-primary)] px-4 py-1.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88 disabled:opacity-45"
            >
              {saving ? '保存中…' : '存为模板'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

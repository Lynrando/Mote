import type { JSONContent } from '@tiptap/react';
import {
  ArrowLeft,
  Check,
  FileText,
  Hash,
  LayoutTemplate,
  PanelLeftOpen,
  Pencil,
  Plus,
  Save,
  SlidersHorizontal,
  Star,
  Table2,
  Trash2,
  X,
} from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { PatchTemplateInput } from '../api/client';
import {
  coercePropertyValue,
  encodeScalarValue,
  getActivePropertyOptions,
  orderAtEnd,
  parsePropertyConfig,
  type PropertyDefinitionRecord,
  type PropertyType,
  type TemplatePropertyDraft,
  type TemplateRecord,
  type TemplateScope,
} from '../core';
import { NoteEditor, type EditorContentChange } from '../editor';
import { useMote } from '../hooks/moteContext';
import { useBlobHelpers } from '../hooks/useNoteSession';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { PropertySchemaModal } from './PropertySchemaModal';
import type { InstantiateTemplateOptions, NavTarget } from './types';
import { NavHistoryButtons, type NavHistoryButtonsProps } from './ui/NavHistoryButtons';
import {
  TEMPLATE_EMOJI_PRESETS,
  TEMPLATE_SCOPE_LABELS,
  TEMPLATE_SCOPE_SHORT_LABELS,
  TEMPLATE_VARIABLES,
  getOptionBadgeClass,
  renderTemplatePatternPreview,
} from './ui/utils';

const EMPTY_DOC: Record<string, unknown> = {
  type: 'doc',
  content: [{ type: 'paragraph' }],
};

const SAVE_DEBOUNCE_MS = 450;

interface TemplatesViewProps {
  activeTemplateId?: string;
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  historyControls?: NavHistoryButtonsProps;
  onExpandSidebar: () => void;
  onNavigate: (target: NavTarget) => void;
  onInstantiateTemplate: (templateId: string, opts: InstantiateTemplateOptions) => void;
}

function getScopeBadgeClass(scope: TemplateScope): string {
  switch (scope) {
    case 'note':
      return getOptionBadgeClass('blue');
    case 'database':
      return getOptionBadgeClass('emerald');
    default:
      return getOptionBadgeClass('slate');
  }
}

function renderPatternChips(pattern: string) {
  if (!pattern) return null;
  const parts = pattern.split(/(\{\{(?:date|time|datetime|weekday)\}\})/g);
  return parts.map((part, idx) =>
    /^\{\{(?:date|time|datetime|weekday)\}\}$/.test(part) ? (
      <span
        key={idx}
        className="mx-0.5 inline-flex rounded-[5px] bg-[var(--accent-soft)] px-1 py-0.5 font-mono text-[10px] text-[var(--accent)]"
      >
        {part}
      </span>
    ) : (
      <span key={idx}>{part}</span>
    ),
  );
}

function createDefaultDraftForProp(def: PropertyDefinitionRecord): TemplatePropertyDraft {
  switch (def.type) {
    case 'checkbox':
      return { value_type: 'checkbox', value_json: encodeScalarValue('checkbox', false) };
    case 'number':
      return { value_type: 'number', value_json: encodeScalarValue('number', 0) };
    case 'select': {
      const first = getActivePropertyOptions(def.config_json)[0];
      return {
        value_type: 'select',
        value_json: encodeScalarValue('select', first ? first.id : ''),
      };
    }
    case 'multi_select':
      return { value_type: 'multi_select', value_json: JSON.stringify([]) };
    case 'date':
      return { value_type: 'date', value_json: encodeScalarValue('date', '') };
    case 'url':
      return { value_type: 'url', value_json: encodeScalarValue('url', '') };
    case 'text':
    default:
      return { value_type: 'text', value_json: encodeScalarValue('text', '') };
  }
}

function TemplatePropertyDraftRow({
  propDef,
  draft,
  onChange,
  onRemove,
}: {
  propDef: PropertyDefinitionRecord;
  draft: TemplatePropertyDraft;
  onChange: (next: TemplatePropertyDraft) => void;
  onRemove: () => void;
}) {
  const config = parsePropertyConfig(propDef.config_json);
  const activeOptions = getActivePropertyOptions(propDef.config_json);
  const coerced = coercePropertyValue(
    {
      note_id: '',
      property_id: propDef.id,
      value_type: draft.value_type,
      value_json: draft.value_json,
      updated_at: 0,
      deleted_at: null,
    },
    propDef.type,
  );

  const renderControl = () => {
    if (propDef.type === 'checkbox') {
      const checked = Boolean(coerced.value);
      return (
        <button
          type="button"
          onClick={() =>
            onChange({
              value_type: 'checkbox',
              value_json: encodeScalarValue('checkbox', !checked),
            })
          }
          className="inline-flex items-center gap-1.5 rounded-[8px] px-1.5 py-0.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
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
          <span>{checked ? '已勾选' : '未勾选'}</span>
        </button>
      );
    }

    if (propDef.type === 'number' && config.display === 'rating') {
      const rating =
        typeof coerced.value === 'number' ? Math.max(0, Math.min(5, Math.round(coerced.value))) : 0;
      return (
        <div className="inline-flex items-center gap-0.5">
          {[1, 2, 3, 4, 5].map((star) => (
            <button
              key={star}
              type="button"
              onClick={() =>
                onChange({
                  value_type: 'number',
                  value_json: encodeScalarValue('number', rating === star ? 0 : star),
                })
              }
              aria-label={`${propDef.name} ${star} 星`}
              className="p-0.5"
            >
              <Star
                className={`h-3.5 w-3.5 ${
                  star <= rating
                    ? 'fill-[var(--text-primary)] text-[var(--text-primary)]'
                    : 'text-[var(--text-muted)]/40'
                }`}
              />
            </button>
          ))}
        </div>
      );
    }

    if (propDef.type === 'select') {
      const selectedId = typeof coerced.value === 'string' ? coerced.value : '';
      return (
        <select
          value={selectedId}
          aria-label={`默认属性 ${propDef.name}`}
          onChange={(e) =>
            onChange({
              value_type: 'select',
              value_json: encodeScalarValue('select', e.target.value),
            })
          }
          className="h-7 rounded-[8px] bg-[var(--bg-paper)] px-2 text-xs text-[var(--text-primary)] mote-frame outline-none"
        >
          <option value="">未选择</option>
          {activeOptions.map((opt) => (
            <option key={opt.id} value={opt.id}>
              {opt.label}
            </option>
          ))}
        </select>
      );
    }

    if (propDef.type === 'multi_select') {
      const selectedIds = Array.isArray(coerced.value) ? coerced.value : [];
      const selectedSet = new Set(selectedIds);
      return (
        <div className="flex flex-wrap items-center gap-1">
          {activeOptions.length === 0 ? (
            <span className="text-[11px] text-[var(--text-muted)]">暂无可选项</span>
          ) : (
            activeOptions.map((opt) => {
              const active = selectedSet.has(opt.id);
              return (
                <button
                  key={opt.id}
                  type="button"
                  onClick={() => {
                    const next = active
                      ? selectedIds.filter((i) => i !== opt.id)
                      : [...selectedIds, opt.id];
                    onChange({
                      value_type: 'multi_select',
                      value_json: JSON.stringify(next),
                    });
                  }}
                  className={`rounded-full px-2 py-0.5 text-[11px] transition-opacity ${getOptionBadgeClass(opt.color)} ${
                    active ? 'ring-1 ring-[var(--accent)]' : 'opacity-50 hover:opacity-85'
                  }`}
                >
                  {opt.label}
                </button>
              );
            })
          )}
        </div>
      );
    }

    if (propDef.type === 'date') {
      const valStr = typeof coerced.value === 'string' ? coerced.value : '';
      return (
        <input
          type="date"
          value={valStr}
          aria-label={`默认属性 ${propDef.name}`}
          onChange={(e) =>
            onChange({
              value_type: 'date',
              value_json: encodeScalarValue('date', e.target.value.trim()),
            })
          }
          className="h-7 rounded-[8px] bg-[var(--bg-paper)] px-2 text-xs text-[var(--text-primary)] mote-frame outline-none"
        />
      );
    }

    const strVal =
      coerced.value !== null && coerced.value !== undefined ? String(coerced.value) : '';
    return (
      <input
        type={propDef.type === 'number' ? 'number' : propDef.type === 'url' ? 'url' : 'text'}
        value={strVal}
        aria-label={`默认属性 ${propDef.name}`}
        placeholder={`输入默认${propDef.name}…`}
        onChange={(e) => {
          const raw = e.target.value;
          if (propDef.type === 'number') {
            const parsed = raw.trim() === '' ? null : Number(raw);
            onChange({
              value_type: 'number',
              value_json: encodeScalarValue('number', parsed !== null && Number.isFinite(parsed) ? parsed : null),
            });
          } else {
            onChange({
              value_type: propDef.type as Exclude<PropertyType, 'multi_select'>,
              value_json: encodeScalarValue(propDef.type as Exclude<PropertyType, 'multi_select'>, raw),
            });
          }
        }}
        className="h-7 w-48 max-w-full rounded-[8px] bg-[var(--bg-paper)] px-2 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] mote-frame outline-none focus:ring-1 focus:ring-[var(--accent)]"
      />
    );
  };

  return (
    <div className="flex items-center justify-between gap-2 py-0.5">
      <div className="flex min-w-0 flex-1 items-center gap-2.5">
        <span className="w-24 shrink-0 truncate text-[11px] text-[var(--text-secondary)]">
          {propDef.name}
        </span>
        <div className="min-w-0 flex-1">{renderControl()}</div>
      </div>
      <button
        type="button"
        onClick={onRemove}
        title={`移除默认属性 ${propDef.name}`}
        aria-label={`移除默认属性 ${propDef.name}`}
        className="rounded-[6px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
      >
        <X className="h-3 w-3" />
      </button>
    </div>
  );
}

function TemplateEditorPane({
  templateId,
  workspace,
  sidebarCollapsed,
  historyControls,
  onExpandSidebar,
  onBack,
  onInstantiateTemplate,
}: {
  templateId: string;
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  historyControls?: NavHistoryButtonsProps;
  onExpandSidebar: () => void;
  onBack: () => void;
  onInstantiateTemplate: (templateId: string, opts: InstantiateTemplateOptions) => void;
}) {
  const { api, isDesktop, refreshWorkspace, lastEvent, eventVersion, pushToast } = useMote();
  const { onUploadBlob, resolveBlobUrl } = useBlobHelpers();

  const workspaceTemplate = workspace.templateById.get(templateId) ?? null;
  const [loadedTemplate, setLoadedTemplate] = useState<TemplateRecord | null>(workspaceTemplate);
  const [loading, setLoading] = useState<boolean>(!workspaceTemplate);
  const [externalVersion, setExternalVersion] = useState(0);

  const [name, setName] = useState(workspaceTemplate?.name ?? '');
  const [icon, setIcon] = useState(workspaceTemplate?.icon ?? '📝');
  const [description, setDescription] = useState(workspaceTemplate?.description ?? '');
  const [scope, setScope] = useState<TemplateScope>(workspaceTemplate?.scope ?? 'any');
  const [titlePattern, setTitlePattern] = useState(workspaceTemplate?.title_pattern ?? '');
  const [tags, setTags] = useState<string[]>(workspaceTemplate?.tags ?? []);
  const [properties, setProperties] = useState<Record<string, TemplatePropertyDraft>>(
    workspaceTemplate?.properties ?? {},
  );
  const [contentJson, setContentJson] = useState<Record<string, unknown>>(
    workspaceTemplate?.content_json ?? EMPTY_DOC,
  );

  const [saveState, setSaveState] = useState<'idle' | 'dirty' | 'saving' | 'saved'>('idle');
  const [emojiMenuOpen, setEmojiMenuOpen] = useState(false);
  const [tagInputOpen, setTagInputOpen] = useState(false);
  const [tagDraft, setTagDraft] = useState('');
  const [addPropOpen, setAddPropOpen] = useState(false);
  const [schemaModalOpen, setSchemaModalOpen] = useState(false);

  const emojiMenuRef = useRef<HTMLDivElement>(null);
  const addPropRef = useRef<HTMLDivElement>(null);
  const titlePatternInputRef = useRef<HTMLInputElement>(null);

  const pendingPatchRef = useRef<PatchTemplateInput | null>(null);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const activeTemplateIdRef = useRef(templateId);
  activeTemplateIdRef.current = templateId;
  const localWriteAtRef = useRef(0);
  const hasLocalEditsRef = useRef(false);

  // Sync full draft from record
  const hydrateFromRecord = useCallback((rec: TemplateRecord, bumpExternal = false) => {
    setLoadedTemplate(rec);
    setName(rec.name);
    setIcon(rec.icon);
    setDescription(rec.description);
    setScope(rec.scope);
    setTitlePattern(rec.title_pattern);
    setTags(rec.tags);
    setProperties(rec.properties);
    setContentJson(rec.content_json ?? EMPTY_DOC);
    if (bumpExternal) {
      setExternalVersion((v) => v + 1);
    }
  }, []);

  // Fetch freshest template from server when switching templateId
  useEffect(() => {
    let cancelled = false;
    hasLocalEditsRef.current = false;
    pendingPatchRef.current = null;
    if (saveTimerRef.current !== null) {
      clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }

    const fromWs = workspace.templateById.get(templateId);
    if (fromWs) {
      hydrateFromRecord(fromWs, false);
      setLoading(false);
    } else {
      setLoading(true);
    }

    void api
      .getTemplate(templateId)
      .then((fresh) => {
        if (cancelled || hasLocalEditsRef.current) return;
        hydrateFromRecord(fresh, Boolean(fromWs));
        setLoading(false);
      })
      .catch(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [templateId, api]);

  // Refresh if an external SSE event updates this template
  useEffect(() => {
    if (!lastEvent || lastEvent.entity !== 'template' || lastEvent.id !== templateId) return;
    if (Date.now() - localWriteAtRef.current < 1800) return;

    let cancelled = false;
    void api
      .getTemplate(templateId)
      .then((fresh) => {
        if (cancelled) return;
        hydrateFromRecord(fresh, true);
      })
      .catch(() => {
        // Template may have been deleted externally
      });
    return () => {
      cancelled = true;
    };
  }, [lastEvent, eventVersion, templateId, api, hydrateFromRecord]);

  // Close popovers on outside click
  useEffect(() => {
    if (!emojiMenuOpen && !addPropOpen) return;
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (emojiMenuOpen && emojiMenuRef.current && !emojiMenuRef.current.contains(target)) {
        setEmojiMenuOpen(false);
      }
      if (addPropOpen && addPropRef.current && !addPropRef.current.contains(target)) {
        setAddPropOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [emojiMenuOpen, addPropOpen]);

  const flushSave = useCallback(
    async (opts?: { forceFull?: boolean; notify?: boolean }) => {
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
        saveTimerRef.current = null;
      }
      const pending = pendingPatchRef.current;
      const patch: PatchTemplateInput | null = opts?.forceFull
        ? {
            name: name.trim() || '未命名模板',
            icon: icon.trim(),
            description: description.trim(),
            scope,
            title_pattern: titlePattern,
            tags,
            properties,
            content_json: contentJson,
            ...(pending ?? {}),
          }
        : pending;

      if (!patch) {
        if (opts?.notify) {
          pushToast({ tone: 'success', title: '模板已是最新状态' });
        }
        return;
      }
      pendingPatchRef.current = null;

      const targetId = activeTemplateIdRef.current;
      localWriteAtRef.current = Date.now();
      setSaveState('saving');
      try {
        const updated = await api.updateTemplate(targetId, patch);
        if (activeTemplateIdRef.current === targetId) {
          setLoadedTemplate(updated);
          setSaveState('saved');
        }
        await refreshWorkspace();
        if (opts?.notify) {
          pushToast({ tone: 'success', title: `已保存模板「${updated.name}」` });
        }
      } catch (err) {
        pendingPatchRef.current = { ...patch, ...(pendingPatchRef.current ?? {}) };
        setSaveState('dirty');
        if (opts?.notify) {
          pushToast({
            tone: 'error',
            title: '保存模板失败',
            description: err instanceof Error ? err.message : undefined,
          });
        }
      }
    },
    [
      api,
      refreshWorkspace,
      pushToast,
      name,
      icon,
      description,
      scope,
      titlePattern,
      tags,
      properties,
      contentJson,
    ],
  );

  const scheduleSave = useCallback(
    (patch: PatchTemplateInput) => {
      hasLocalEditsRef.current = true;
      pendingPatchRef.current = { ...(pendingPatchRef.current ?? {}), ...patch };
      setSaveState('dirty');
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
      }
      saveTimerRef.current = setTimeout(() => {
        void flushSave();
      }, SAVE_DEBOUNCE_MS);
    },
    [flushSave],
  );

  useEffect(() => {
    return () => {
      if (pendingPatchRef.current) {
        void flushSave();
      }
    };
  }, [templateId, flushSave]);

  const handleInsertVariable = (token: string) => {
    const input = titlePatternInputRef.current;
    let next = titlePattern;
    if (input && typeof input.selectionStart === 'number' && typeof input.selectionEnd === 'number') {
      const start = input.selectionStart;
      const end = input.selectionEnd;
      next = `${titlePattern.slice(0, start)}${token}${titlePattern.slice(end)}`;
      requestAnimationFrame(() => {
        input.focus();
        const pos = start + token.length;
        input.setSelectionRange(pos, pos);
      });
    } else {
      next = titlePattern ? `${titlePattern} ${token}` : token;
    }
    setTitlePattern(next);
    scheduleSave({ title_pattern: next });
  };

  const handleAddTag = (raw: string) => {
    const cleaned = raw.replace(/^#/, '').trim();
    setTagDraft('');
    if (!cleaned) return;
    if (tags.some((t) => t.toLowerCase() === cleaned.toLowerCase())) return;
    const next = [...tags, cleaned];
    setTags(next);
    scheduleSave({ tags: next });
  };

  const handleRemoveTag = (label: string) => {
    const next = tags.filter((t) => t.toLowerCase() !== label.toLowerCase());
    setTags(next);
    scheduleSave({ tags: next });
  };

  const handleContentChange = useCallback(
    (change: EditorContentChange) => {
      const doc = change.content_json as Record<string, unknown>;
      setContentJson(doc);
      scheduleSave({ content_json: doc });
    },
    [scheduleSave],
  );

  const propDefById = useMemo(
    () => new Map(workspace.propertyDefinitions.map((p) => [p.id, p])),
    [workspace.propertyDefinitions],
  );

  const attachedPropIds = Object.keys(properties);
  const availablePropsToAdd = useMemo(() => {
    const attached = new Set(attachedPropIds);
    return [...workspace.globalPropertyDefs, ...workspace.databasePropertyDefs].filter(
      (p) => !attached.has(p.id),
    );
  }, [attachedPropIds, workspace.globalPropertyDefs, workspace.databasePropertyDefs]);

  const titlePreview = useMemo(() => renderTemplatePatternPreview(titlePattern), [titlePattern]);

  if (!loadedTemplate && !loading) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-sm text-[var(--text-muted)]">
        <p>该模板不存在或已被删除</p>
        <button
          type="button"
          onClick={onBack}
          className="rounded-[10px] bg-[var(--bg-subtle)] px-3.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          返回模板库
        </button>
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col" data-testid="template-editor-view">
      {/* Frameless quiet header — ZERO border-b */}
      <header
        className={`flex shrink-0 items-center justify-between gap-2 px-5 ${
          isDesktop ? 'mote-drag-region h-12 pt-2' : 'h-12'
        }`}
      >
        <div className="mote-no-drag flex min-w-0 items-center gap-1.5 text-xs text-[var(--text-muted)]">
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              title="展开侧栏 (⌘\)"
              aria-label="展开侧栏"
              className="flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--icon-primary)] opacity-70 hover:bg-[var(--bg-hover)] hover:opacity-100"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          {historyControls && <NavHistoryButtons {...historyControls} />}
          <button
            type="button"
            data-testid="template-editor-back-btn"
            onClick={async () => {
              await flushSave();
              onBack();
            }}
            className="inline-flex items-center gap-1 rounded-[8px] px-2 py-1 text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            <span>模板</span>
          </button>
          <span className="text-[11px] text-[var(--text-muted)]" data-testid="template-save-status">
            {saveState === 'saving'
              ? '保存中…'
              : saveState === 'saved'
                ? '已保存'
                : saveState === 'dirty'
                  ? '待保存…'
                  : ''}
          </span>
        </div>

        <div className="mote-no-drag flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            data-testid="template-save-btn"
            onClick={() => void flushSave({ forceFull: true, notify: true })}
            className="inline-flex h-7 items-center gap-1 rounded-[8px] px-2.5 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <Save className="h-3.5 w-3.5" />
            <span>保存</span>
          </button>

          {(scope === 'note' || scope === 'any') && (
            <button
              type="button"
              data-testid="template-editor-use-note-btn"
              onClick={async () => {
                await flushSave();
                onInstantiateTemplate(templateId, { target: 'note', folderId: null });
              }}
              className="inline-flex h-7 items-center gap-1 rounded-[8px] bg-[var(--text-primary)] px-2.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88"
            >
              <FileText className="h-3.5 w-3.5" />
              <span>立即新建笔记</span>
            </button>
          )}

          {(scope === 'database' || scope === 'any') && (
            <button
              type="button"
              data-testid="template-editor-use-db-btn"
              onClick={async () => {
                await flushSave();
                onInstantiateTemplate(templateId, { target: 'database' });
              }}
              className="inline-flex h-7 items-center gap-1 rounded-[8px] bg-[var(--bg-subtle)] px-2.5 text-xs font-medium text-[var(--text-primary)] mote-frame transition-colors hover:bg-[var(--bg-hover)]"
            >
              <Table2 className="h-3.5 w-3.5 opacity-70" />
              <span>新建数据表笔记</span>
            </button>
          )}
        </div>
      </header>

      {/* Centered Paper Canvas */}
      <div className="flex-1 overflow-y-auto px-6 pb-32 pt-6 mote-scroll md:px-12">
        <div className="mx-auto w-full max-w-[820px]">
          {/* Icon + Name + Description */}
          <div className="flex items-start gap-3">
            <div ref={emojiMenuRef} className="relative pt-1">
              <button
                type="button"
                onClick={() => setEmojiMenuOpen((v) => !v)}
                aria-label="选择模板图标"
                data-testid="template-icon-btn"
                className="flex h-11 w-11 items-center justify-center rounded-[12px] bg-[var(--bg-subtle)] text-2xl transition-colors hover:bg-[var(--bg-hover)]"
              >
                {icon || (
                  <LayoutTemplate className="h-5 w-5 text-[var(--icon-primary)] opacity-60" />
                )}
              </button>

              {emojiMenuOpen && (
                <div className="mote-popover absolute left-0 top-full z-40 mt-1.5 w-56 rounded-[12px] p-2.5">
                  <div className="grid grid-cols-8 gap-1">
                    {TEMPLATE_EMOJI_PRESETS.map((em) => (
                      <button
                        key={em}
                        type="button"
                        onClick={() => {
                          setIcon(em);
                          scheduleSave({ icon: em });
                          setEmojiMenuOpen(false);
                        }}
                        className="flex h-6 w-6 items-center justify-center rounded-[6px] text-sm hover:bg-[var(--bg-hover)]"
                      >
                        {em}
                      </button>
                    ))}
                  </div>
                  <div className="mt-2 flex items-center gap-1.5 border-t border-[var(--border-faint)] pt-2">
                    <input
                      type="text"
                      value={icon}
                      onChange={(e) => {
                        setIcon(e.target.value);
                        scheduleSave({ icon: e.target.value });
                      }}
                      placeholder="自定义 Emoji"
                      maxLength={8}
                      className="min-w-0 flex-1 rounded-[8px] bg-[var(--bg-subtle)] px-2 py-1 text-xs outline-none"
                    />
                    {icon && (
                      <button
                        type="button"
                        onClick={() => {
                          setIcon('');
                          scheduleSave({ icon: '' });
                        }}
                        className="rounded-[6px] px-1.5 py-1 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)]"
                      >
                        清除
                      </button>
                    )}
                  </div>
                </div>
              )}
            </div>

            <div className="min-w-0 flex-1">
              <input
                type="text"
                value={name}
                onChange={(e) => {
                  setName(e.target.value);
                  scheduleSave({ name: e.target.value });
                }}
                onBlur={() => void flushSave()}
                placeholder="模板名称"
                aria-label="模板名称"
                data-testid="template-name-input"
                style={{ fontWeight: 'var(--doc-title-weight, 500)' }}
                className="w-full bg-transparent text-[30px] leading-[1.4] tracking-[-0.02em] text-[var(--text-primary)] placeholder:text-[var(--text-faint)] outline-none"
              />
              <input
                type="text"
                value={description}
                onChange={(e) => {
                  setDescription(e.target.value);
                  scheduleSave({ description: e.target.value });
                }}
                onBlur={() => void flushSave()}
                placeholder="添加一句模板简介（可选）…"
                aria-label="模板简介"
                data-testid="template-description-input"
                className="mt-1 w-full bg-transparent text-xs text-[var(--text-secondary)] placeholder:text-[var(--text-muted)]/70 outline-none"
              />
            </div>
          </div>

          {/* Quiet Template Config Strip */}
          <div className="mt-5 space-y-3 rounded-[14px] bg-[var(--bg-subtle)]/70 p-4 text-xs">
            {/* Scope */}
            <div className="flex flex-wrap items-center gap-3">
              <span className="w-20 shrink-0 text-[11px] font-medium text-[var(--text-muted)]">
                适用范围
              </span>
              <div
                role="radiogroup"
                aria-label="适用范围"
                className="inline-flex rounded-[10px] bg-[var(--bg-paper)] p-0.5 mote-frame"
              >
                {(['any', 'note', 'database'] as const).map((sc) => (
                  <button
                    key={sc}
                    type="button"
                    role="radio"
                    aria-checked={scope === sc}
                    data-testid={`template-scope-${sc}`}
                    onClick={() => {
                      setScope(sc);
                      scheduleSave({ scope: sc });
                    }}
                    className={`rounded-[8px] px-2.5 py-1 text-xs transition-colors ${
                      scope === sc
                        ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                        : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                    }`}
                  >
                    {TEMPLATE_SCOPE_LABELS[sc]}
                  </button>
                ))}
              </div>
            </div>

            {/* Title Pattern + Variable Chips */}
            <div className="flex flex-col gap-1.5 sm:flex-row sm:items-start sm:gap-3">
              <label
                htmlFor="template-title-pattern"
                className="w-20 shrink-0 pt-1.5 text-[11px] font-medium text-[var(--text-muted)]"
              >
                标题格式
              </label>
              <div className="min-w-0 flex-1 space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <input
                    id="template-title-pattern"
                    ref={titlePatternInputRef}
                    type="text"
                    value={titlePattern}
                    onChange={(e) => {
                      setTitlePattern(e.target.value);
                      scheduleSave({ title_pattern: e.target.value });
                    }}
                    onBlur={() => void flushSave()}
                    placeholder="如 {{date}} 会议纪要（留空则创建空白标题）"
                    data-testid="template-title-pattern-input"
                    className="h-8 min-w-[220px] flex-1 rounded-[9px] bg-[var(--bg-paper)] px-2.5 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] mote-frame outline-none focus:ring-1 focus:ring-[var(--accent)]"
                  />
                  <div className="flex flex-wrap items-center gap-1">
                    {TEMPLATE_VARIABLES.map((v) => (
                      <button
                        key={v.token}
                        type="button"
                        data-testid={`insert-var-${v.token.replace(/[{}]/g, '')}`}
                        onClick={() => handleInsertVariable(v.token)}
                        title={`插入 ${v.label} 变量（如 ${v.example}）`}
                        className="rounded-[7px] bg-[var(--bg-paper)] px-2 py-1 font-mono text-[10.5px] text-[var(--text-secondary)] mote-frame transition-colors hover:bg-[var(--accent-soft)] hover:text-[var(--accent)]"
                      >
                        +{v.token}
                      </button>
                    ))}
                  </div>
                </div>
                {titlePreview && (
                  <div
                    data-testid="template-title-preview"
                    className="text-[11px] text-[var(--text-muted)]"
                  >
                    实例化标题预览：
                    <span className="font-medium text-[var(--text-primary)]">{titlePreview}</span>
                  </div>
                )}
              </div>
            </div>

            {/* Default Tags */}
            <div className="flex flex-wrap items-center gap-3">
              <span className="w-20 shrink-0 text-[11px] font-medium text-[var(--text-muted)]">
                默认标签
              </span>
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                {tags.map((tag) => (
                  <span
                    key={tag}
                    className="inline-flex items-center gap-1 rounded-full bg-[var(--bg-paper)] px-2 py-0.5 text-xs text-[var(--text-primary)] mote-frame"
                  >
                    #{tag}
                    <button
                      type="button"
                      onClick={() => handleRemoveTag(tag)}
                      aria-label={`移除默认标签 ${tag}`}
                      className="text-[var(--text-muted)] hover:text-[var(--text-primary)]"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </span>
                ))}

                {tagInputOpen ? (
                  <input
                    autoFocus
                    type="text"
                    value={tagDraft}
                    onChange={(e) => setTagDraft(e.target.value)}
                    onBlur={() => {
                      if (tagDraft.trim()) handleAddTag(tagDraft);
                      setTagInputOpen(false);
                    }}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ',') {
                        e.preventDefault();
                        handleAddTag(tagDraft);
                      } else if (e.key === 'Escape') {
                        setTagInputOpen(false);
                        setTagDraft('');
                      }
                    }}
                    placeholder="输入 #标签 回车…"
                    data-testid="template-tag-input"
                    className="w-28 rounded-full border border-[var(--accent)] bg-[var(--bg-paper)] px-2.5 py-0.5 text-xs outline-none"
                  />
                ) : (
                  <button
                    type="button"
                    onClick={() => setTagInputOpen(true)}
                    data-testid="template-add-tag-btn"
                    className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                  >
                    <Hash className="h-3 w-3" />
                    添加标签
                  </button>
                )}
              </div>
            </div>

            {/* Default Custom Properties */}
            <div className="flex flex-col gap-1.5 sm:flex-row sm:items-start sm:gap-3">
              <span className="w-20 shrink-0 pt-1 text-[11px] font-medium text-[var(--text-muted)]">
                默认属性
              </span>
              <div className="min-w-0 flex-1 space-y-1.5">
                {attachedPropIds.map((propId) => {
                  const def = propDefById.get(propId);
                  const draft = properties[propId];
                  if (!draft) return null;
                  if (!def) {
                    return (
                      <div key={propId} className="flex items-center justify-between text-[11px] text-[var(--text-muted)]">
                        <span>已移除的属性 ({propId})</span>
                        <button
                          type="button"
                          onClick={() => {
                            const next = { ...properties };
                            delete next[propId];
                            setProperties(next);
                            scheduleSave({ properties: next });
                          }}
                          className="rounded p-1 hover:bg-[var(--bg-hover)]"
                        >
                          <X className="h-3 w-3" />
                        </button>
                      </div>
                    );
                  }
                  return (
                    <TemplatePropertyDraftRow
                      key={propId}
                      propDef={def}
                      draft={draft}
                      onChange={(nextDraft) => {
                        const next = { ...properties, [propId]: nextDraft };
                        setProperties(next);
                        scheduleSave({ properties: next });
                      }}
                      onRemove={() => {
                        const next = { ...properties };
                        delete next[propId];
                        setProperties(next);
                        scheduleSave({ properties: next });
                      }}
                    />
                  );
                })}

                <div ref={addPropRef} className="relative inline-flex items-center gap-2">
                  {availablePropsToAdd.length > 0 && (
                    <button
                      type="button"
                      onClick={() => setAddPropOpen((v) => !v)}
                      data-testid="template-add-prop-btn"
                      className="inline-flex items-center gap-1 rounded-[8px] px-2 py-1 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                    >
                      <Plus className="h-3 w-3" />
                      添加默认属性
                    </button>
                  )}

                  <button
                    type="button"
                    onClick={() => setSchemaModalOpen(true)}
                    className="inline-flex items-center gap-1 rounded-[8px] px-2 py-1 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                  >
                    <SlidersHorizontal className="h-3 w-3" />
                    管理属性定义
                  </button>

                  {addPropOpen && (
                    <div className="mote-popover absolute left-0 top-full z-40 mt-1 w-48 rounded-[10px] p-1">
                      {availablePropsToAdd.map((p) => (
                        <button
                          key={p.id}
                          type="button"
                          onClick={() => {
                            const next = {
                              ...properties,
                              [p.id]: createDefaultDraftForProp(p),
                            };
                            setProperties(next);
                            scheduleSave({ properties: next });
                            setAddPropOpen(false);
                          }}
                          className="flex w-full items-center justify-between rounded-[8px] px-2.5 py-1.5 text-left text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                        >
                          <span className="truncate">{p.name}</span>
                          <span className="text-[10px] text-[var(--text-muted)]">
                            {p.database_id ? '数据表' : '全局'}
                          </span>
                        </button>
                      ))}
                    </div>
                  )}
                </div>
              </div>
            </div>
          </div>

          {/* Rich Template Body — Reuses exact same NoteEditor */}
          <div className="mote-editor-shell mt-6 min-h-[45vh] border-t border-[var(--border-faint)] pt-5">
            {!loading && loadedTemplate ? (
              <NoteEditor
                key={templateId}
                noteId={`template:${templateId}`}
                initialContent={contentJson as JSONContent}
                externalContent={contentJson as JSONContent}
                externalVersion={externalVersion}
                onContentChange={handleContentChange}
                onUploadBlob={onUploadBlob}
                resolveBlobUrl={resolveBlobUrl}
                disableMobileBar={isDesktop}
                placeholder="编写模板正文… 支持 / 斜杠命令与 {{date}}、{{weekday}} 变量"
              />
            ) : (
              <div className="py-8 text-sm text-[var(--text-muted)]">正在加载模板…</div>
            )}
          </div>
        </div>
      </div>

      {schemaModalOpen && (
        <PropertySchemaModal
          databaseId={null}
          title="管理全局属性"
          properties={workspace.globalPropertyDefs}
          onCreated={(def) => {
            const next = {
              ...properties,
              [def.id]: createDefaultDraftForProp(def),
            };
            setProperties(next);
            scheduleSave({ properties: next });
          }}
          onClose={() => setSchemaModalOpen(false)}
        />
      )}
    </div>
  );
}

export function TemplatesView({
  activeTemplateId,
  workspace,
  sidebarCollapsed,
  historyControls,
  onExpandSidebar,
  onNavigate,
  onInstantiateTemplate,
}: TemplatesViewProps) {
  const { api, isDesktop, refreshWorkspace, pushToast } = useMote();

  const [scopeFilter, setScopeFilter] = useState<'all' | 'note' | 'database'>('all');
  const [deletingTemplate, setDeletingTemplate] = useState<TemplateRecord | null>(null);
  const [creating, setCreating] = useState(false);

  const filteredTemplates = useMemo(() => {
    if (scopeFilter === 'note') return workspace.noteTemplates;
    if (scopeFilter === 'database') return workspace.databaseTemplates;
    return workspace.templates;
  }, [scopeFilter, workspace.templates, workspace.noteTemplates, workspace.databaseTemplates]);

  const handleCreateTemplate = async () => {
    if (creating) return;
    setCreating(true);
    try {
      const created = await api.createTemplate({
        name: '未命名模板',
        icon: '📝',
        description: '',
        scope: scopeFilter === 'all' ? 'any' : scopeFilter,
        title_pattern: '',
        content_json: EMPTY_DOC,
        tags: [],
        properties: {},
        sort_order: orderAtEnd(workspace.templates.map((t) => t.sort_order).filter(Boolean)),
      });
      await refreshWorkspace();
      onNavigate({ kind: 'templates', templateId: created.id });
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '新建模板失败',
        description: err instanceof Error ? err.message : undefined,
      });
    } finally {
      setCreating(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deletingTemplate) return;
    const target = deletingTemplate;
    setDeletingTemplate(null);
    try {
      await api.deleteTemplate(target.id);
      await refreshWorkspace();
      pushToast({ tone: 'info', title: `已删除模板「${target.name}」` });
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '删除模板失败',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  if (activeTemplateId) {
    return (
      <TemplateEditorPane
        templateId={activeTemplateId}
        workspace={workspace}
        sidebarCollapsed={sidebarCollapsed}
        historyControls={historyControls}
        onExpandSidebar={onExpandSidebar}
        onBack={() => onNavigate({ kind: 'templates' })}
        onInstantiateTemplate={onInstantiateTemplate}
      />
    );
  }

  return (
    <div className="flex h-full flex-col" data-testid="templates-view">
      {/* Frameless quiet header — ZERO border-b */}
      <header
        className={`flex shrink-0 items-center justify-between gap-3 px-6 ${
          isDesktop ? 'mote-drag-region h-14 pt-2' : 'h-14'
        }`}
      >
        <div className="mote-no-drag flex min-w-0 items-center gap-2">
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              title="展开侧栏 (⌘\)"
              aria-label="展开侧栏"
              className="flex h-8 w-8 items-center justify-center rounded-[10px] text-[var(--icon-primary)] opacity-70 hover:bg-[var(--bg-hover)] hover:opacity-100"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          {historyControls && <NavHistoryButtons {...historyControls} />}
          <LayoutTemplate
            className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-65"
            strokeWidth={1.65}
          />
          <h1 className="text-[15px] font-medium text-[var(--text-primary)]">模板</h1>

          <div
            role="group"
            aria-label="模板适用范围筛选"
            className="ml-2 inline-flex rounded-[12px] bg-[var(--bg-subtle)] p-0.5 text-xs"
          >
            {(
              [
                { id: 'all', label: '全部' },
                { id: 'note', label: '普通笔记' },
                { id: 'database', label: '数据表' },
              ] as const
            ).map((tab) => (
              <button
                key={tab.id}
                type="button"
                onClick={() => setScopeFilter(tab.id)}
                className={`rounded-[10px] px-2.5 py-1 transition-colors ${
                  scopeFilter === tab.id
                    ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                    : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                }`}
              >
                {tab.label}
              </button>
            ))}
          </div>
        </div>

        <div className="mote-no-drag flex shrink-0 items-center gap-2">
          <button
            type="button"
            disabled={creating}
            data-testid="new-template-btn"
            onClick={() => void handleCreateTemplate()}
            className="inline-flex h-8 items-center gap-1 rounded-[10px] bg-[var(--text-primary)] px-3 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88 disabled:opacity-50"
          >
            <Plus className="h-3.5 w-3.5" />
            <span>新建模板</span>
          </button>
        </div>
      </header>

      {/* Template Grid */}
      <div className="flex-1 overflow-y-auto px-6 pb-16 pt-4 mote-scroll">
        {filteredTemplates.length === 0 ? (
          <div className="flex h-[52vh] flex-col items-center justify-center text-center">
            <p className="text-sm text-[var(--text-muted)]">还没有模板，把常用结构沉淀下来吧</p>
            <button
              type="button"
              onClick={() => void handleCreateTemplate()}
              className="mt-4 inline-flex items-center gap-1.5 rounded-[10px] bg-[var(--bg-subtle)] px-4 py-2 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--bg-hover)]"
            >
              <Plus className="h-3.5 w-3.5" />
              新建第一个模板
            </button>
          </div>
        ) : (
          <div
            data-testid="templates-card-grid"
            className="mx-auto grid max-w-[1040px] grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3"
          >
            {filteredTemplates.map((tpl) => {
              const propCount = Object.keys(tpl.properties ?? {}).length;
              const canCreateNote = tpl.scope === 'note' || tpl.scope === 'any';
              const canCreateDb = tpl.scope === 'database' || tpl.scope === 'any';

              return (
                <article
                  key={tpl.id}
                  data-testid={`template-card-${tpl.id}`}
                  className="mote-paper-card group flex flex-col justify-between rounded-[14px] p-4"
                >
                  <div>
                    {/* Card Header */}
                    <div className="flex items-start justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-2.5">
                        <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] bg-[var(--bg-subtle)] text-lg leading-none">
                          {tpl.icon || (
                            <LayoutTemplate
                              className="h-4 w-4 text-[var(--icon-primary)] opacity-65"
                              strokeWidth={1.65}
                            />
                          )}
                        </div>
                        <div className="min-w-0">
                          <h2 className="truncate text-sm font-medium text-[var(--text-primary)]">
                            {tpl.name}
                          </h2>
                          <span
                            className={`mt-0.5 inline-flex items-center rounded-full px-1.5 py-0.5 text-[10px] font-medium ${getScopeBadgeClass(tpl.scope)}`}
                          >
                            {TEMPLATE_SCOPE_SHORT_LABELS[tpl.scope]}
                          </span>
                        </div>
                      </div>

                      <div className="flex shrink-0 items-center gap-0.5">
                        <button
                          type="button"
                          onClick={() => onNavigate({ kind: 'templates', templateId: tpl.id })}
                          title="编辑模板"
                          aria-label={`编辑模板 ${tpl.name}`}
                          data-testid={`template-card-edit-${tpl.id}`}
                          className="inline-flex h-7 items-center gap-1 rounded-[7px] px-2 text-[11px] text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                        >
                          <Pencil className="h-3 w-3" />
                          <span>编辑</span>
                        </button>
                        <button
                          type="button"
                          onClick={() => setDeletingTemplate(tpl)}
                          title="删除模板"
                          aria-label={`删除模板 ${tpl.name}`}
                          data-testid={`template-card-delete-${tpl.id}`}
                          className="flex h-7 w-7 items-center justify-center rounded-[7px] text-[var(--text-muted)] transition-colors hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>

                    {/* Description */}
                    <p className="mt-3 line-clamp-2 min-h-[2.25rem] text-xs leading-relaxed text-[var(--text-secondary)]">
                      {tpl.description || '点击下方按钮直接按此模板新建文档'}
                    </p>

                    {/* Title pattern & default metadata hints */}
                    <div className="mt-2.5 space-y-1.5">
                      {tpl.title_pattern && (
                        <div className="truncate rounded-[8px] bg-[var(--bg-subtle)]/80 px-2.5 py-1 text-[11px] text-[var(--text-secondary)]">
                          <span className="mr-1 text-[var(--text-muted)]">标题</span>
                          {renderPatternChips(tpl.title_pattern)}
                        </div>
                      )}

                      {(tpl.tags.length > 0 || propCount > 0) && (
                        <div className="flex flex-wrap items-center gap-1 pt-0.5">
                          {tpl.tags.slice(0, 3).map((tag) => (
                            <span
                              key={tag}
                              className="rounded-full bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]"
                            >
                              #{tag}
                            </span>
                          ))}
                          {tpl.tags.length > 3 && (
                            <span className="text-[10px] text-[var(--text-muted)]">
                              +{tpl.tags.length - 3}
                            </span>
                          )}
                          {propCount > 0 && (
                            <span className="rounded-full bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                              {propCount} 项默认属性
                            </span>
                          )}
                        </div>
                      )}
                    </div>
                  </div>

                  {/* Card Footer Instantiate Actions */}
                  <div className="mt-4 flex flex-wrap items-center gap-1.5 border-t border-[var(--border-faint)] pt-3">
                    {canCreateNote && (
                      <button
                        type="button"
                        data-testid={`template-card-new-note-${tpl.id}`}
                        onClick={() =>
                          onInstantiateTemplate(tpl.id, { target: 'note', folderId: null })
                        }
                        className="inline-flex flex-1 items-center justify-center gap-1 rounded-[9px] bg-[var(--bg-subtle)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--text-primary)] hover:text-[var(--bg-paper)]"
                      >
                        <FileText className="h-3.5 w-3.5" />
                        <span>新建笔记</span>
                      </button>
                    )}

                    {canCreateDb && (
                      <button
                        type="button"
                        data-testid={`template-card-new-db-${tpl.id}`}
                        onClick={() => onInstantiateTemplate(tpl.id, { target: 'database' })}
                        className="inline-flex flex-1 items-center justify-center gap-1 rounded-[9px] bg-[var(--bg-subtle)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                      >
                        <Table2 className="h-3.5 w-3.5" />
                        <span>新建数据表笔记</span>
                      </button>
                    )}
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </div>

      {/* Delete Template Confirm Dialog */}
      {deletingTemplate && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[1px]"
          onClick={() => setDeletingTemplate(null)}
        >
          <div
            role="dialog"
            aria-label="确认删除模板"
            className="mote-popover w-full max-w-sm rounded-[16px] p-5"
            onClick={(e) => e.stopPropagation()}
          >
            <h3 className="text-sm font-semibold text-[var(--text-primary)]">
              删除模板「{deletingTemplate.name}」？
            </h3>
            <p className="mt-2 text-xs leading-relaxed text-[var(--text-secondary)]">
              仅移除此模板本身，之前使用该模板创建的文档均不受影响。
            </p>
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setDeletingTemplate(null)}
                className="rounded-[10px] px-3 py-1.5 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
              >
                取消
              </button>
              <button
                type="button"
                data-testid="confirm-delete-template-btn"
                onClick={() => void handleConfirmDelete()}
                className="rounded-[10px] bg-[var(--danger)] px-3 py-1.5 text-xs font-medium text-white hover:opacity-90"
              >
                确认删除
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

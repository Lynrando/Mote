import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronDown, Copy, Edit3, Files, MoreHorizontal, Plus, Star, Trash2 } from 'lucide-react';
import type { PropertyDefinition, Template } from '../../types/mote';
import { resolveTemplateTitle, unwrapPropValue } from '../../utils/format';
import { PropertyCellEditor, RecordTagsCell } from './CollectionCells';
import type { SelectOption } from './collectionQuery';
import { useWorkspace } from '../../state/useWorkspace';
import { Checkbox } from '../../components/Checkbox';
import { FloatingPopover } from '../../components/FloatingPopover';

/* -------------------------------------------------------------------------- */
/* Split "+ New ▾" Button with Templates Dropdown                             */
/* -------------------------------------------------------------------------- */
export function SplitNewRecordButton({
  templates,
  onNewDefault,
  onInstantiateTemplate,
  onCreateTemplate,
  onEditTemplate,
  onSetDefault,
  onClearDefault,
  onDuplicateTemplate,
  onDeleteTemplate,
}: {
  templates: Template[];
  onNewDefault: () => void;
  onInstantiateTemplate: (tpl: Template) => void;
  onCreateTemplate: () => void;
  onEditTemplate: (tpl: Template) => void;
  onSetDefault: (tpl: Template) => void;
  onClearDefault: () => void;
  onDuplicateTemplate: (tpl: Template) => void;
  onDeleteTemplate: (tpl: Template) => void;
}) {
  const [open, setOpen] = useState(false);
  const [menuId, setMenuId] = useState<string | null>(null);
  const defaultTpl = templates.find((t) => t.is_default);

  const handleOpenChange = (next: boolean) => {
    setOpen(next);
    if (!next) setMenuId(null);
  };

  return (
    <FloatingPopover
      open={open}
      onOpenChange={handleOpenChange}
      placement="bottom-end"
      className="mote-glass-popover mote-pop-in w-68 rounded-[16px] p-1.5 text-xs"
      trigger={({ ref, getReferenceProps }) => (
        <div ref={ref} {...getReferenceProps()} className="mote-glass-accent inline-flex h-[28px] items-stretch overflow-hidden rounded-full">
          <button
            type="button"
            title={defaultTpl ? `New from default template "${defaultTpl.name}"` : 'New record'}
            onClick={onNewDefault}
            className="inline-flex items-center gap-1 pr-2.5 pl-3 text-[12.5px] font-medium text-white hover:brightness-105 cursor-pointer"
          >
            <Plus className="h-[13px] w-[13px]" />
            New
          </button>
          <button
            type="button"
            aria-label="Collection templates"
            onClick={() => handleOpenChange(!open)}
            className="inline-flex w-[24px] items-center justify-center border-l border-white/25 text-white hover:brightness-105 cursor-pointer"
          >
            <ChevronDown className="h-[13px] w-[13px]" />
          </button>
        </div>
      )}
    >
          <div className="mb-1 flex items-center justify-between px-2 py-1">
            <span className="inline-flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              <Files className="h-3 w-3" /> Templates
            </span>
            <button
              type="button"
              onClick={() => {
                setOpen(false);
                onCreateTemplate();
              }}
              className="inline-flex items-center gap-0.5 text-[11px] font-medium text-[var(--mote-accent)] hover:underline cursor-pointer"
            >
              <Plus className="h-3 w-3" /> New template
            </button>
          </div>

          <button
            type="button"
            onClick={() => {
              setOpen(false);
              onNewDefault();
            }}
            className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <span className="font-medium">{defaultTpl ? `New (${defaultTpl.name})` : 'Blank record'}</span>
            {defaultTpl && (
              <span className="rounded bg-[var(--mote-accent-soft)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--mote-accent)]">
                Default
              </span>
            )}
          </button>

          {templates.length > 0 && <div className="my-1 border-t border-[var(--mote-border)]" />}

          <div className="max-h-56 space-y-0.5 overflow-y-auto">
            {templates.map((tpl) => (
              <div key={tpl.id} className="group/tpl relative flex items-center gap-1 rounded-lg hover:bg-[var(--mote-accent-soft)]/70">
                <button
                  type="button"
                  onClick={() => {
                    setOpen(false);
                    onInstantiateTemplate(tpl);
                  }}
                  className="flex min-w-0 flex-1 items-center gap-2 px-2.5 py-1.5 text-left cursor-pointer"
                >
                  <Files className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
                  <span className="truncate font-medium">{tpl.name || 'Untitled Template'}</span>
                  {tpl.is_default && (
                    <span className="shrink-0 rounded-full bg-amber-500/15 px-1.5 py-[1px] text-[9.5px] font-semibold text-amber-600 dark:text-amber-300">
                      Default
                    </span>
                  )}
                </button>
                <button
                  type="button"
                  aria-label="Template options"
                  onClick={(e) => {
                    e.stopPropagation();
                    setMenuId((cur) => (cur === tpl.id ? null : tpl.id));
                  }}
                  className="mr-1 rounded p-1 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover/tpl:opacity-100 hover:bg-black/5 hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <MoreHorizontal className="h-3.5 w-3.5" />
                </button>

                {menuId === tpl.id && (
                  <div className="mote-glass-popover mote-pop-in absolute right-1 top-full z-50 mt-0.5 w-44 rounded-[14px] p-1 text-xs">
                    <button
                      type="button"
                      onClick={() => {
                        setOpen(false);
                        setMenuId(null);
                        onEditTemplate(tpl);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                    >
                      <Edit3 className="h-3 w-3" /> Edit template
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setMenuId(null);
                        if (tpl.is_default) onClearDefault();
                        else onSetDefault(tpl);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                    >
                      <Star className="h-3 w-3" />
                      {tpl.is_default ? 'Clear default' : 'Set as default'}
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setMenuId(null);
                        onDuplicateTemplate(tpl);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                    >
                      <Copy className="h-3 w-3" /> Duplicate
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setMenuId(null);
                        onDeleteTemplate(tpl);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
                    >
                      <Trash2 className="h-3 w-3" /> Delete
                    </button>
                  </div>
                )}
              </div>
            ))}
          </div>
    </FloatingPopover>
  );
}

/* -------------------------------------------------------------------------- */
/* Template Editor Side-Peek Drawer (Mention Chips + Live Resolved Preview)   */
/* -------------------------------------------------------------------------- */
const MENTION_CHIPS = ['@Today', '@Now', '@Time', '@Weekday', '@Tomorrow'];

export function CollectionTemplateEditorDrawer({
  collectionId,
  template,
  props,
  onCreateOption,
  onSaved,
  onClose,
}: {
  collectionId: string;
  template: Template | null; // null = creating new template
  props: PropertyDefinition[];
  onCreateOption: (prop: PropertyDefinition, label: string) => Promise<SelectOption | null>;
  onSaved: () => Promise<void>;
  onClose: () => void;
}) {
  const { api, pushToast } = useWorkspace();
  const [name, setName] = useState(template?.name || 'New Template');
  const [titlePattern, setTitlePattern] = useState(template?.title_pattern || 'Weekly Sync — @Today');
  const [tags, setTags] = useState<string[]>(template?.tags || []);
  const [isDefault, setIsDefault] = useState(Boolean(template?.is_default));
  const [bodyMd, setBodyMd] = useState('');
  const [propVals, setPropVals] = useState<Record<string, unknown>>(() => {
    const map: Record<string, unknown> = {};
    if (template?.properties) {
      for (const [propId, draft] of Object.entries(template.properties)) {
        map[propId] = unwrapPropValue(draft.value_json);
      }
    }
    return map;
  });
  const [saving, setSaving] = useState(false);

  // Load markdown representation of existing template body
  useEffect(() => {
    if (!template?.content_json) return;
    let active = true;
    void api
      .stringifyMarkdown(template.content_json)
      .then((res) => {
        if (active) setBodyMd(res.markdown || '');
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [api, template]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (document.querySelector('[data-mote-child-overlay="true"]')) return;
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  const handleSave = async () => {
    if (!name.trim() || saving) return;
    setSaving(true);
    try {
      const propertiesPayload: Record<string, unknown> = {};
      for (const p of props) {
        const val = propVals[p.id];
        if (val !== undefined && val !== null && val !== '') {
          propertiesPayload[p.name] = val;
        }
      }
      if (template) {
        await api.updateCollectionTemplate(collectionId, template.id, {
          name: name.trim(),
          title_pattern: titlePattern,
          tags,
          content: bodyMd,
          properties: propertiesPayload,
          is_default: isDefault,
        });
        pushToast({ kind: 'success', message: `Saved template "${name.trim()}"` });
      } else {
        await api.createCollectionTemplate(collectionId, {
          name: name.trim(),
          title_pattern: titlePattern,
          tags,
          content: bodyMd,
          properties: propertiesPayload,
          is_default: isDefault,
        });
        pushToast({ kind: 'success', message: `Created template "${name.trim()}"` });
      }
      await onSaved();
      onClose();
    } catch (err) {
      pushToast({ kind: 'error', message: `Save template failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setSaving(false);
    }
  };

  return createPortal(
    <div className="fixed inset-0 z-[65] flex justify-end pt-[74px] pr-[10px] pb-[10px]" onClick={onClose}>
      <aside
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-drawer mote-slide-in-right flex h-full w-[min(560px,90vw)] flex-col overflow-hidden rounded-[14px]"
      >
        <div className="flex h-[46px] shrink-0 items-center justify-between border-b-[0.5px] border-[var(--mote-border)] px-5">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <Files className="h-4 w-4 text-[var(--mote-accent)]" />
            <span>{template ? 'Edit Template' : 'New Collection Template'}</span>
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              title="Cancel (Esc)"
              onClick={onClose}
              className="inline-flex h-[26px] items-center rounded-full px-2.5 text-xs font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="button"
              title="Save template"
              disabled={!name.trim() || saving}
              onClick={() => void handleSave()}
              className="mote-glass-accent inline-flex h-[28px] items-center gap-1 rounded-full px-3.5 text-xs font-medium disabled:opacity-45 cursor-pointer"
            >
              <Check className="h-3.5 w-3.5" />
              {saving ? 'Saving…' : 'Save Template'}
            </button>
          </div>
        </div>

        <div className="flex-1 space-y-4 overflow-y-auto p-5 text-xs">
          <div>
            <label className="mb-1 block pl-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Template Name
            </label>
            <input
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="e.g., Sprint Task, Meeting Notes…"
              className="mote-field-pill h-[36px] w-full px-3.5 text-[13.5px] font-semibold"
            />
          </div>

          <div>
            <label className="mb-1 block pl-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Record Title Pattern
            </label>
            <input
              value={titlePattern}
              onChange={(e) => setTitlePattern(e.target.value)}
              placeholder="e.g., Standup — @Today"
              className="mote-field-pill h-[34px] w-full px-3.5 text-[12.5px]"
            />
            <div className="mt-1.5 flex flex-wrap items-center gap-1">
              {MENTION_CHIPS.map((chip) => (
                <button
                  key={chip}
                  type="button"
                  onClick={() => setTitlePattern((prev) => `${prev}${prev && !prev.endsWith(' ') ? ' ' : ''}${chip}`)}
                  className="rounded-full bg-[var(--mote-accent-soft)] px-2 py-0.5 text-[11px] font-medium text-[var(--mote-accent)] hover:opacity-85 cursor-pointer"
                >
                  {chip}
                </button>
              ))}
            </div>
            {titlePattern.trim() && (
              <div className="mote-glass-well mt-2 rounded-[12px] px-3 py-1.5 text-[11px]">
                <span className="text-[var(--mote-muted)]">Preview: </span>
                <span className="font-medium text-[var(--mote-fg)]">{resolveTemplateTitle(titlePattern)}</span>
              </div>
            )}
          </div>

          <label className="flex items-center gap-2 cursor-pointer">
            <Checkbox
              checked={isDefault}
              onChange={(e) => setIsDefault(e.target.checked)}
            />
            <span>Set as default template for this Collection</span>
          </label>

          {/* Default Properties */}
          <div className="mote-glass-well rounded-[12px] p-3.5">
            <div className="mb-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Default Properties
            </div>
            <div className="space-y-2">
              <div className="grid grid-cols-[120px_1fr] items-center gap-2">
                <span className="truncate text-[var(--mote-muted)]">#Tags</span>
                <RecordTagsCell tags={tags} onChangeTags={setTags} />
              </div>
              {props
                .filter((p) => p.type !== 'created_time' && p.type !== 'updated_time')
                .map((p) => (
                  <div key={p.id} className="grid grid-cols-[120px_1fr] items-center gap-2">
                    <span className="truncate text-[var(--mote-muted)]">{p.name}</span>
                    <PropertyCellEditor
                      prop={p}
                      value={propVals[p.id] ?? null}
                      allowDynamicToday
                      onChange={(next) => setPropVals((prev) => ({ ...prev, [p.id]: next }))}
                      onCreateOption={onCreateOption}
                    />
                  </div>
                ))}
            </div>
          </div>

          {/* Template Body */}
          <div>
            <label className="mb-1 block text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Default Content
            </label>
            <div className="mote-code-well">
              <div className="flex h-[26px] items-center justify-between border-b border-[var(--mote-border)]/70 bg-black/[0.018] px-3 dark:bg-white/[0.025]">
                <span className="font-mono text-[10px] font-semibold tracking-wider text-[var(--mote-muted)] uppercase">
                  Markdown
                </span>
                <span className="font-mono text-[10px] text-[var(--mote-placeholder)]">⌘↵ to save</span>
              </div>
              <textarea
                rows={9}
                value={bodyMd}
                onChange={(e) => setBodyMd(e.target.value)}
                onKeyDown={(e) => {
                  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && name.trim()) {
                    e.preventDefault();
                    void handleSave();
                  }
                }}
                placeholder={'## Agenda\n- \n\n## Action Items\n- [ ] '}
                className="w-full resize-none bg-transparent px-3.5 py-3 font-mono text-[12.5px] leading-[1.6] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
              />
            </div>
          </div>
        </div>
      </aside>
    </div>,
    document.body,
  );
}

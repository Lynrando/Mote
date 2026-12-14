import React, { lazy, Suspense, useEffect, useMemo, useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  ChevronUp,
  ExternalLink,
  Files,
  Layers,
  PanelRight,
  PanelTop,
  Plus,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';
import type { Database, NoteSummary, PropertyDefinition } from '../../types/mote';
import { unwrapPropValue } from '../../utils/format';
import { PropertyCellEditor, RecordTagsCell } from './CollectionCells';
import {
  buildPropertyConfigObject,
  parsePropertyConfig,
  SEMANTIC_COLORS,
  type SelectOption,
} from './collectionQuery';

const NoteEditor = lazy(() => import('../../editor/NoteEditor'));

/* -------------------------------------------------------------------------- */
/* Shared Record Properties Section (used in BOTH Side-Peek & Full NoteEditor)*/
/* -------------------------------------------------------------------------- */
export function RecordPropertiesSection({
  collection,
  record,
  props,
  layout = 'top',
  onOpenCollection,
  onAddProperty,
}: {
  collection: Database;
  record: NoteSummary;
  props: PropertyDefinition[];
  layout?: 'top' | 'right';
  onOpenCollection?: () => void;
  onAddProperty?: () => void;
}) {
  const { api, workspace, refreshWorkspace, pushToast } = useWorkspace();
  const [showHidden, setShowHidden] = useState(false);

  const cellValues = useMemo(() => {
    const map = new Map<string, unknown>();
    for (const pv of workspace?.property_values || []) {
      if (!pv.deleted_at && pv.note_id === record.id) {
        map.set(pv.property_id, unwrapPropValue(pv.value_json));
      }
    }
    return map;
  }, [record.id, workspace?.property_values]);

  const handleUpdatePropValue = async (prop: PropertyDefinition, val: unknown) => {
    try {
      if (val === null || val === '') {
        await api.deleteNotePropertyValue(record.id, prop.id);
      } else {
        await api.setNotePropertyValue(record.id, prop.id, prop.type, val);
      }
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Update property failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleCreateOption = async (prop: PropertyDefinition, label: string): Promise<SelectOption | null> => {
    try {
      const cfg = parsePropertyConfig(prop.config_json);
      const created: SelectOption = {
        id: `opt_${Date.now().toString(36)}_${label.toLowerCase().replace(/\W+/g, '_').slice(0, 14)}`,
        label,
        color: SEMANTIC_COLORS[cfg.options.length % SEMANTIC_COLORS.length].id,
        group: prop.type === 'status' ? 'in_progress' : undefined,
      };
      const nextCfg = buildPropertyConfigObject(cfg.raw, { options: [...cfg.options, created] });
      await api.updateCollectionProperty(collection.id, prop.id, { config_json: nextCfg });
      await refreshWorkspace();
      return created;
    } catch (err) {
      pushToast({ kind: 'error', message: `Create option failed: ${err instanceof Error ? err.message : String(err)}` });
      return null;
    }
  };

  const handleChangeTags = async (nextTags: string[]) => {
    try {
      await api.updateNote(record.id, { tags: nextTags });
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Update tags failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const { visibleProps, hiddenCount } = useMemo(() => {
    const shown: PropertyDefinition[] = [];
    let hidden = 0;
    for (const p of props) {
      const { visibility } = parsePropertyConfig(p.config_json);
      const val = cellValues.get(p.id);
      const isEmpty = val == null || val === '' || (Array.isArray(val) && val.length === 0);
      const shouldHide =
        visibility === 'always_hide' || (visibility === 'hide_when_empty' && isEmpty);
      if (shouldHide && !showHidden) {
        hidden++;
      } else {
        shown.push(p);
      }
    }
    return { visibleProps: shown, hiddenCount: hidden };
  }, [cellValues, props, showHidden]);

  if (layout === 'right') {
    return (
      <div className="flex h-full w-64 shrink-0 flex-col border-l border-[var(--mote-border)] bg-[var(--mote-sidebar)]/55 p-3.5 text-xs">
        <div className="mb-3 flex items-center justify-between">
          <span className="text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            Properties
          </span>
          {onAddProperty && (
            <button
              type="button"
              onClick={onAddProperty}
              className="inline-flex items-center gap-0.5 text-[11px] text-[var(--mote-accent)] hover:underline cursor-pointer"
            >
              <Plus className="h-3 w-3" /> Add
            </button>
          )}
        </div>
        <div className="flex-1 space-y-2.5 overflow-y-auto">
          <div>
            <div className="mb-0.5 text-[10px] font-medium text-[var(--mote-muted)]">#Tags</div>
            <RecordTagsCell tags={record.tags || []} onChangeTags={(next) => void handleChangeTags(next)} />
          </div>
          {visibleProps.map((p) => (
            <div key={p.id}>
              <div className="mb-0.5 truncate text-[10px] font-medium text-[var(--mote-muted)]">{p.name}</div>
              <PropertyCellEditor
                record={record}
                prop={p}
                value={cellValues.get(p.id) ?? null}
                onChange={(next) => void handleUpdatePropValue(p, next)}
                onCreateOption={handleCreateOption}
              />
            </div>
          ))}
          {(hiddenCount > 0 || showHidden) && (
            <button
              type="button"
              onClick={() => setShowHidden((v) => !v)}
              className="inline-flex items-center gap-1 pt-1 text-[11px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <ChevronRight className={`h-3 w-3 transition-transform ${showHidden ? 'rotate-90' : ''}`} />
              {showHidden ? 'Hide empty / hidden properties' : `Show ${hiddenCount} hidden ${hiddenCount === 1 ? 'property' : 'properties'}`}
            </button>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="mb-5 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)]/65 p-3 text-xs">
      {onOpenCollection && (
        <div className="mb-2 flex items-center justify-between border-b border-[var(--mote-border)] pb-2">
          <button
            type="button"
            onClick={onOpenCollection}
            className="inline-flex items-center gap-1.5 text-[11px] font-medium text-[var(--mote-accent)] hover:underline cursor-pointer"
          >
            <Layers className="h-3.5 w-3.5" />
            <span>{collection.name}</span>
          </button>
          {onAddProperty && (
            <button
              type="button"
              onClick={onAddProperty}
              className="inline-flex items-center gap-0.5 text-[11px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <Plus className="h-3 w-3" /> Property
            </button>
          )}
        </div>
      )}

      <div className="space-y-1.5">
        {visibleProps.map((p) => (
          <div key={p.id} className="grid grid-cols-[120px_1fr] items-center gap-2">
            <span className="truncate text-[11px] text-[var(--mote-muted)]">{p.name}</span>
            <div className="min-w-0">
              <PropertyCellEditor
                record={record}
                prop={p}
                value={cellValues.get(p.id) ?? null}
                onChange={(next) => void handleUpdatePropValue(p, next)}
                onCreateOption={handleCreateOption}
              />
            </div>
          </div>
        ))}
      </div>

      {(hiddenCount > 0 || showHidden) && (
        <button
          type="button"
          onClick={() => setShowHidden((v) => !v)}
          className="mt-2 inline-flex items-center gap-1 text-[11px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <ChevronRight className={`h-3 w-3 transition-transform ${showHidden ? 'rotate-90' : ''}`} />
          {showHidden
            ? 'Hide empty / hidden properties'
            : `Show ${hiddenCount} hidden ${hiddenCount === 1 ? 'property' : 'properties'}`}
        </button>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Floating Side-Peek Drawer (zero horizontal table squeeze, Esc guarded)     */
/* -------------------------------------------------------------------------- */
export function RecordSidePeekDrawer({
  collection,
  records,
  recordId,
  props,
  onSelectRecord,
  onOpenFullPage,
  onSaveAsTemplate,
  onDeleteRecord,
  onAddProperty,
  onClose,
}: {
  collection: Database;
  records: NoteSummary[];
  recordId: string;
  props: PropertyDefinition[];
  onSelectRecord: (id: string) => void;
  onOpenFullPage: (id: string) => void;
  onSaveAsTemplate: (rec: NoteSummary) => void;
  onDeleteRecord: (rec: NoteSummary) => void;
  onAddProperty?: () => void;
  onClose: () => void;
}) {
  const { prefs, updatePrefs } = useWorkspace();
  const [detailsLayout, setDetailsLayout] = useState<'right' | 'top'>(() =>
    prefs.collection_details_open === false ? 'top' : 'right',
  );

  const idx = records.findIndex((r) => r.id === recordId);
  const record = idx >= 0 ? records[idx] : records[0] ?? null;

  // Esc guarded against child overlays (UX Principle 4!)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (document.querySelector('[data-mote-child-overlay="true"]')) return;
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  if (!record) return null;

  const setLayout = (next: 'right' | 'top') => {
    setDetailsLayout(next);
    void updatePrefs({ collection_details_open: next === 'right' });
  };

  return (
    <div className="mote-fade-in fixed inset-0 z-[55] flex justify-end bg-black/25 backdrop-blur-[1px]" onClick={onClose}>
      <aside
        onClick={(e) => e.stopPropagation()}
        className="mote-slide-in-right flex h-full w-[min(860px,88vw)] flex-col border-l border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] shadow-2xl"
      >
        {/* Topbar: Collection breadcrumb, Prev/Next stepper, Layout toggle, Actions */}
        <div className="flex items-center justify-between gap-2 border-b border-[var(--mote-border)] px-4 py-2.5 text-xs">
          <div className="flex min-w-0 items-center gap-2">
            <div className="flex items-center rounded-lg border border-[var(--mote-border)]">
              <button
                type="button"
                title="Previous record"
                disabled={idx <= 0}
                onClick={() => idx > 0 && onSelectRecord(records[idx - 1].id)}
                className="rounded-l-lg p-1 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] disabled:opacity-30 cursor-pointer"
              >
                <ChevronUp className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                title="Next record"
                disabled={idx < 0 || idx >= records.length - 1}
                onClick={() => idx >= 0 && idx < records.length - 1 && onSelectRecord(records[idx + 1].id)}
                className="rounded-r-lg border-l border-[var(--mote-border)] p-1 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] disabled:opacity-30 cursor-pointer"
              >
                <ChevronDown className="h-3.5 w-3.5" />
              </button>
            </div>
            <span className="inline-flex items-center gap-1.5 truncate text-[var(--mote-muted)]">
              <Layers className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />
              <span className="truncate font-medium">{collection.name}</span>
              <span className="opacity-50">·</span>
              <span className="tabular-nums">{idx + 1} / {records.length}</span>
            </span>
          </div>

          <div className="flex shrink-0 items-center gap-1">
            {/* Visual layout switcher: Top inline vs Right details panel */}
            <div className="mr-1 inline-flex items-center rounded-lg border border-[var(--mote-border)] p-0.5">
              <button
                type="button"
                title="Inline properties at top"
                onClick={() => setLayout('top')}
                className={`rounded p-1 cursor-pointer ${
                  detailsLayout === 'top' ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'
                }`}
              >
                <PanelTop className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                title="Right details panel"
                onClick={() => setLayout('right')}
                className={`rounded p-1 cursor-pointer ${
                  detailsLayout === 'right' ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'
                }`}
              >
                <PanelRight className="h-3.5 w-3.5" />
              </button>
            </div>

            <button
              type="button"
              title="Save record as Collection template"
              onClick={() => onSaveAsTemplate(record)}
              className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <Files className="h-3.5 w-3.5" />
              Save as template
            </button>
            <button
              type="button"
              onClick={() => onOpenFullPage(record.id)}
              className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              Full page
            </button>
            <button
              type="button"
              title="Move record to Trash"
              onClick={() => onDeleteRecord(record)}
              className="rounded-lg p-1 text-[var(--mote-muted)] hover:bg-red-500/10 hover:text-red-500 cursor-pointer"
            >
              <Trash2 className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              aria-label="Close side peek"
              onClick={onClose}
              className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        {/* Body: Editor + Properties (Right or Top) */}
        <div className="flex min-h-0 flex-1 overflow-hidden">
          <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
            {detailsLayout === 'top' && (
              <div className="shrink-0 px-6 pt-4">
                <RecordPropertiesSection
                  collection={collection}
                  record={record}
                  props={props}
                  layout="top"
                  onAddProperty={onAddProperty}
                />
              </div>
            )}
            <div className="min-h-0 flex-1 overflow-hidden">
              <Suspense fallback={<div className="p-6 text-xs text-[var(--mote-muted)]">Loading record…</div>}>
                <NoteEditor noteId={record.id} compact scrollTarget="side-peek" />
              </Suspense>
            </div>
          </div>

          {detailsLayout === 'right' && (
            <RecordPropertiesSection
              collection={collection}
              record={record}
              props={props}
              layout="right"
              onAddProperty={onAddProperty}
            />
          )}
        </div>
      </aside>
    </div>
  );
}

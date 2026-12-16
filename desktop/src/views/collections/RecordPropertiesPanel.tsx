import React, { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlignLeft,
  Calendar,
  CheckSquare,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  CircleDot,
  Files,
  Hash,
  Layers,
  LayoutGrid,
  Link2,
  ListChecks,
  Maximize2,
  PanelRight,
  Plus,
  Tag,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';
import type { Database, NoteSummary, PropertyDefinition } from '../../types/mote';
import { formatRelativeTime, unwrapPropValue } from '../../utils/format';
import { PropertyCellEditor } from './CollectionCells';
import {
  buildPropertyConfigObject,
  parsePropertyConfig,
  SEMANTIC_COLORS,
  type SelectOption,
} from './collectionQuery';

const NoteEditor = lazy(() => import('../../editor/NoteEditor'));

export function PropertyTypeIcon({ type, className = 'h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]' }: { type: PropertyDefinition['type']; className?: string }) {
  switch (type) {
    case 'number':
      return <Hash className={className} />;
    case 'date':
      return <Calendar className={className} />;
    case 'checkbox':
      return <CheckSquare className={className} />;
    case 'status':
      return <CircleDot className={className} />;
    case 'select':
      return <Tag className={className} />;
    case 'multi_select':
      return <ListChecks className={className} />;
    case 'url':
      return <Link2 className={className} />;
    default:
      return <AlignLeft className={className} />;
  }
}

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
      <div className="flex h-full w-[232px] shrink-0 flex-col overflow-x-hidden overflow-y-auto border-l-[0.5px] border-[var(--mote-border)] px-[18px] pt-[24px] pb-[20px] text-[12px]">
        <div className="space-y-[12px]">
          {visibleProps.map((p) => (
            <div key={p.id} className="min-w-0">
              <div className="mb-[3px] flex items-center gap-[5px] text-[11px] font-medium text-[var(--mote-muted)]">
                <PropertyTypeIcon type={p.type} className="h-[11.5px] w-[11.5px] shrink-0 text-[var(--mote-muted)]/75" />
                <span className="truncate">{p.name}</span>
              </div>
              <div className="-mx-[4px] flex min-h-[26px] min-w-0 items-center">
                <PropertyCellEditor
                  record={record}
                  prop={p}
                  value={cellValues.get(p.id) ?? null}
                  emptyLabel="Empty"
                  onChange={(next) => void handleUpdatePropValue(p, next)}
                  onCreateOption={handleCreateOption}
                />
              </div>
            </div>
          ))}
          {(hiddenCount > 0 || showHidden) && (
            <button
              type="button"
              onClick={() => setShowHidden((v) => !v)}
              className="-mx-[4px] inline-flex items-center gap-1 rounded-[7px] px-[4px] py-1 text-[11.5px] text-[var(--mote-muted)]/85 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <ChevronRight className={`h-3 w-3 transition-transform ${showHidden ? 'rotate-90' : ''}`} />
              {showHidden ? 'Hide empty properties' : `Show ${hiddenCount} hidden ${hiddenCount === 1 ? 'property' : 'properties'}`}
            </button>
          )}
          {onAddProperty && (
            <button
              type="button"
              onClick={onAddProperty}
              className="-mx-[4px] flex w-[calc(100%+8px)] items-center gap-1.5 rounded-[7px] px-[4px] py-1 text-[11.5px] text-[var(--mote-muted)]/70 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <Plus className="h-3 w-3" />
              <span>Add a property</span>
            </button>
          )}
        </div>

        {/* Relative timestamps flowing naturally below properties on the same unified surface */}
        <div className="mt-4 space-y-1.5 border-t-[0.5px] border-[var(--mote-border)] pt-3 text-[11px] text-[var(--mote-muted)]/85">
          <div className="flex items-center justify-between gap-2">
            <span>Last edited</span>
            <span className="tabular-nums">{formatRelativeTime(record.updated_at)}</span>
          </div>
          <div className="flex items-center justify-between gap-2">
            <span>Created</span>
            <span className="tabular-nums">{formatRelativeTime(record.created_at)}</span>
          </div>
        </div>
      </div>
    );
  }

  // Borderless Top-Inline Properties (1:1 backup/mygo-0.1.1 — 132px label column + property-type icons + 0.5px bottom divider)
  return (
    <div className="mb-4 border-b-[0.5px] border-[var(--mote-border)] pb-3 text-xs">
      {onOpenCollection && (
        <div className="mb-2 flex items-center justify-between">
          <button
            type="button"
            onClick={onOpenCollection}
            className="inline-flex items-center gap-1.5 text-[11.5px] font-medium text-[var(--mote-accent)] hover:underline cursor-pointer"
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

      <div className="space-y-1">
        {visibleProps.map((p) => (
          <div key={p.id} className="grid grid-cols-[132px_1fr] items-center gap-2 py-0.5">
            <span className="inline-flex items-center gap-1.5 truncate text-[11.5px] text-[var(--mote-muted)]">
              <PropertyTypeIcon type={p.type} />
              <span className="truncate">{p.name}</span>
            </span>
            <div className="min-w-0">
              <PropertyCellEditor
                record={record}
                prop={p}
                value={cellValues.get(p.id) ?? null}
                emptyLabel="Empty"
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
          className="mt-1.5 inline-flex items-center gap-1 text-[11px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <ChevronRight className={`h-3 w-3 transition-transform ${showHidden ? 'rotate-90' : ''}`} />
          {showHidden
            ? 'Hide empty properties'
            : `Show ${hiddenCount} hidden ${hiddenCount === 1 ? 'property' : 'properties'}`}
        </button>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Floating 24px Liquid Glass Side-Peek Drawer (1:1 main/collection_sidepeek) */
/* -------------------------------------------------------------------------- */
export function RecordSidePeekDrawer({
  collection,
  records,
  recordId,
  props,
  closing = false,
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
  closing?: boolean;
  onSelectRecord: (id: string) => void;
  onOpenFullPage: (id: string) => void;
  onSaveAsTemplate: (rec: NoteSummary) => void;
  onDeleteRecord: (rec: NoteSummary) => void;
  onAddProperty?: () => void;
  onClose: () => void;
}) {
  const { prefs, updatePrefs } = useWorkspace();
  const [recordLayout, setRecordLayout] = useState<'right' | 'top'>(() =>
    prefs.collection_details_open === false ? 'top' : 'right',
  );
  const [detailsOpen, setDetailsOpen] = useState(true);
  const [layoutPopOpen, setLayoutPopOpen] = useState(false);
  const layoutPopRef = useRef<HTMLDivElement | null>(null);

  const idx = records.findIndex((r) => r.id === recordId);
  const record = idx >= 0 ? records[idx] : records[0] ?? null;

  // Esc guarded against child overlays (UX Principle 4!) and unbound while closing (UX Principle 7)
  useEffect(() => {
    if (closing) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (layoutPopOpen) {
          e.preventDefault();
          setLayoutPopOpen(false);
          return;
        }
        if (document.querySelector('[data-mote-child-overlay="true"]')) return;
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [closing, layoutPopOpen, onClose]);

  useEffect(() => {
    if (!layoutPopOpen) return;
    const onDown = (e: MouseEvent) => {
      if (layoutPopRef.current && !layoutPopRef.current.contains(e.target as Node)) {
        setLayoutPopOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [layoutPopOpen]);

  if (!record) return null;

  const setLayout = (next: 'right' | 'top') => {
    setRecordLayout(next);
    if (next === 'right') setDetailsOpen(true);
    setLayoutPopOpen(false);
    void updatePrefs({ collection_details_open: next === 'right' });
  };

  const showRightDetails = recordLayout === 'right' && detailsOpen;
  const drawerWidthCls = showRightDetails ? 'w-[min(684px,88vw)]' : 'w-[min(520px,88vw)]';

  return (
    /* Transparent click-outside backdrop — NO darkened or blurred viewport scrim (1:1 main!) */
    <div
      inert={closing || undefined}
      className={`fixed inset-0 z-[55] flex justify-end pt-[74px] pr-[14px] pb-[14px] ${closing ? 'pointer-events-none' : ''}`}
      onClick={onClose}
    >
      <aside
        onClick={(e) => e.stopPropagation()}
        className={`mote-glass-drawer flex h-full flex-col overflow-hidden rounded-[24px] transition-[width] duration-[var(--mote-dur-sheet)] ease-[var(--mote-ease-spring)] ${
          closing ? 'mote-slide-out-right' : 'mote-slide-in-right'
        } ${drawerWidthCls}`}
      >
        {/* Exact 42px Header matching MyGo 0.1.1 (Collection pill + ^ v | Details | Layout | template | fullscreen | red trash | ×) */}
        <div className="flex h-[42px] shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-[var(--mote-border)] px-[14px] text-xs">
          {/* Left: Collection pill FIRST -> borderless ^ / v buttons (hidden when single record) */}
          <div className="flex min-w-0 items-center gap-[4px]">
            <button
              type="button"
              onClick={onClose}
              className="inline-flex h-[24px] max-w-[190px] items-center gap-1.5 rounded-full px-[6px] text-[12px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <Layers className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-accent)]" />
              <span className="truncate">{collection.name}</span>
            </button>

            {records.length > 1 && (
              <>
                <button
                  type="button"
                  title="Previous record"
                  disabled={idx <= 0}
                  onClick={() => idx > 0 && onSelectRecord(records[idx - 1].id)}
                  className="inline-flex h-[22px] w-[22px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] disabled:opacity-30 cursor-pointer"
                >
                  <ChevronUp className="h-[13.5px] w-[13.5px]" />
                </button>
                <button
                  type="button"
                  title="Next record"
                  disabled={idx < 0 || idx >= records.length - 1}
                  onClick={() => idx >= 0 && idx < records.length - 1 && onSelectRecord(records[idx + 1].id)}
                  className="inline-flex h-[22px] w-[22px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] disabled:opacity-30 cursor-pointer"
                >
                  <ChevronDown className="h-[13.5px] w-[13.5px]" />
                </button>
              </>
            )}
          </div>

          {/* Right: [Details] [Layout (with thumbnail popover)] [icon: Save as template] [icon: Full page] [red Trash] [Close ×] */}
          <div className="flex shrink-0 items-center gap-[4px]">
            {recordLayout === 'right' && (
              <button
                type="button"
                onClick={() => setDetailsOpen((v) => !v)}
                className={`inline-flex h-[25px] items-center gap-1 rounded-full px-2 text-[11.5px] font-medium transition-colors cursor-pointer ${
                  detailsOpen
                    ? 'bg-[var(--mote-wash-active)]/70 text-[var(--mote-fg)]'
                    : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
                }`}
              >
                <PanelRight className="h-[13px] w-[13px]" />
                <span>Details</span>
              </button>
            )}

            <div ref={layoutPopRef} className="relative">
              <button
                type="button"
                onClick={() => setLayoutPopOpen((v) => !v)}
                className={`inline-flex h-[26px] items-center gap-1 rounded-full px-2 text-[11.5px] font-medium transition-colors cursor-pointer ${
                  layoutPopOpen
                    ? 'bg-[var(--mote-wash-active)] text-[var(--mote-fg)]'
                    : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
                }`}
              >
                <LayoutGrid className="h-[13px] w-[13px]" />
                <span>Layout</span>
              </button>

              {layoutPopOpen && (
                <div
                  data-mote-child-overlay="true"
                  className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-1.5 w-[264px] rounded-[18px] p-3"
                >
                  <div className="text-[12px] font-semibold text-[var(--mote-fg)]">Record layout</div>
                  <div className="mt-0.5 text-[11px] text-[var(--mote-muted)]">
                    Applies to all records in this collection
                  </div>
                  <div className="mt-2.5 grid grid-cols-2 gap-2">
                    <button
                      type="button"
                      onClick={() => setLayout('right')}
                      className={`flex flex-col items-center gap-1.5 rounded-[12px] border p-2 text-[11.5px] font-medium cursor-pointer ${
                        recordLayout === 'right'
                          ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                          : 'border-[var(--mote-border)] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)]'
                      }`}
                    >
                      <div className="flex h-[42px] w-full overflow-hidden rounded-[7px] border border-current/25 bg-[var(--mote-canvas-solid)]/80">
                        <div className="flex flex-1 flex-col gap-1 p-1.5">
                          <span className="h-1.5 w-3/4 rounded-full bg-current/45" />
                          <span className="h-1 w-full rounded-full bg-current/20" />
                          <span className="h-1 w-4/5 rounded-full bg-current/20" />
                        </div>
                        <div className="flex w-[36%] flex-col gap-1 border-l border-current/20 bg-current/8 p-1.5">
                          <span className="h-1 w-full rounded-full bg-current/35" />
                          <span className="h-1 w-4/5 rounded-full bg-current/25" />
                        </div>
                      </div>
                      <span>Right panel</span>
                    </button>

                    <button
                      type="button"
                      onClick={() => setLayout('top')}
                      className={`flex flex-col items-center gap-1.5 rounded-[12px] border p-2 text-[11.5px] font-medium cursor-pointer ${
                        recordLayout === 'top'
                          ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                          : 'border-[var(--mote-border)] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)]'
                      }`}
                    >
                      <div className="flex h-[42px] w-full flex-col overflow-hidden rounded-[7px] border border-current/25 bg-[var(--mote-canvas-solid)]/80 p-1.5 gap-1">
                        <span className="h-1.5 w-1/2 rounded-full bg-current/45" />
                        <div className="flex gap-1 border-b border-current/15 pb-1">
                          <span className="h-1 w-1/3 rounded-full bg-current/25" />
                          <span className="h-1 w-1/3 rounded-full bg-current/25" />
                        </div>
                        <span className="h-1 w-full rounded-full bg-current/20" />
                      </div>
                      <span>Top inline</span>
                    </button>
                  </div>
                </div>
              )}
            </div>

            <button
              type="button"
              title="Save as template"
              aria-label="Save as template"
              onClick={() => onSaveAsTemplate(record)}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <Files className="h-[13.5px] w-[13.5px]" />
            </button>

            <button
              type="button"
              title="Open in full page"
              aria-label="Open in full page"
              onClick={() => onOpenFullPage(record.id)}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <Maximize2 className="h-[13.5px] w-[13.5px]" />
            </button>

            <button
              type="button"
              title="Move record to Trash"
              aria-label="Move record to Trash"
              onClick={() => onDeleteRecord(record)}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] transition-colors hover:bg-red-500/12 hover:text-[var(--mote-danger)] cursor-pointer"
            >
              <Trash2 className="h-[13.5px] w-[13.5px]" />
            </button>

            <button
              type="button"
              aria-label="Close side peek"
              onClick={onClose}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-[14px] w-[14px]" />
            </button>
          </div>
        </div>

        {/* Body: Editor + Properties (Right Details or Top Inline) */}
        <div className="flex min-h-0 flex-1 overflow-hidden">
          <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
            {recordLayout === 'top' && (
              <div className="shrink-0 pt-[20px] pr-[30px] pl-[42px]">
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

          {showRightDetails && (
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

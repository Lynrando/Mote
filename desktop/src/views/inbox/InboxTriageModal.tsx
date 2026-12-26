import React, { useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Brain, Folder, FolderInput, Home, Layers, Search, X } from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';
import { SegmentedGlassPill } from '../../components/SegmentedGlassPill';
import { SYS_COLLECTION_MEMORY_ID, SYS_FOLDER_INBOX_ID, SYS_FOLDER_SKILLS_ID, type FolderInfo } from '../../types/mote';

export type InboxTriageDestination =
  | { kind: 'root'; label: 'Workspace Root' }
  | { kind: 'folder'; folderId: string; label: string }
  | { kind: 'collection'; collectionId: string; label: string }
  | { kind: 'memory'; label: 'Agent Memory' };

type ScopeTab = 'all' | 'folders' | 'collections';
interface OptionRow { key: string; section: 'Folders' | 'Collections'; dest: InboxTriageDestination; search: string }

const DEST_ICON = { root: Home, folder: Folder, collection: Layers, memory: Brain } as const;
const DEST_BADGE: Partial<Record<InboxTriageDestination['kind'], string>> = { collection: 'Record', memory: 'Memory' };

function buildFolderPaths(folders: FolderInfo[]) {
  const active = folders.filter((f) => !f.deleted_at && !f.effective_hidden);
  const byId = new Map(active.map((f) => [f.id, f]));
  const out: Array<{ id: string; label: string }> = [];
  for (const f of active) {
    if (f.id === SYS_FOLDER_INBOX_ID) continue;
    const parts: string[] = [], seen = new Set<string>();
    let cur: FolderInfo | undefined = f, skip = false;
    while (cur && !seen.has(cur.id)) {
      if (cur.id === SYS_FOLDER_SKILLS_ID) { skip = true; break; }
      seen.add(cur.id); parts.unshift(cur.name);
      cur = cur.parent_id ? byId.get(cur.parent_id) : undefined;
    }
    if (!skip) out.push({ id: f.id, label: parts.join(' / ') });
  }
  return out;
}

export function InboxTriageModal({ title, onSelect, onClose }: { title: string; onSelect: (dest: InboxTriageDestination) => Promise<void>; onClose: () => void }) {
  const { workspace } = useWorkspace();
  const [scope, setScope] = useState<ScopeTab>('all');
  const [query, setQuery] = useState('');
  const [sel, setSel] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const listRef = useRef<HTMLDivElement | null>(null);

  const options = useMemo<OptionRow[]>(() => {
    const q = query.trim().toLowerCase(), rows: OptionRow[] = [];
    if (scope !== 'collections') {
      rows.push({ key: 'root', section: 'Folders', dest: { kind: 'root', label: 'Workspace Root' }, search: 'workspace root' });
      for (const f of buildFolderPaths(workspace?.folders || [])) rows.push({ key: `folder:${f.id}`, section: 'Folders', dest: { kind: 'folder', folderId: f.id, label: f.label }, search: f.label.toLowerCase() });
    }
    if (scope !== 'folders') {
      for (const col of (workspace?.databases || []).filter((d) => !d.deleted_at && !d.hidden_at && d.id !== SYS_COLLECTION_MEMORY_ID)) {
        const label = col.name || 'Untitled Collection';
        rows.push({ key: `collection:${col.id}`, section: 'Collections', dest: { kind: 'collection', collectionId: col.id, label }, search: `${label.toLowerCase()} collection` });
      }
      rows.push({ key: 'memory', section: 'Collections', dest: { kind: 'memory', label: 'Agent Memory' }, search: 'agent memory promote' });
    }
    return q ? rows.filter((r) => r.search.includes(q)) : rows;
  }, [query, scope, workspace?.databases, workspace?.folders]);

  useEffect(() => setSel(0), [query, scope]);
  useEffect(() => { listRef.current?.querySelector<HTMLElement>(`[data-triage-idx="${sel}"]`)?.scrollIntoView?.({ block: 'nearest' }); }, [sel]);

  const commit = async (dest: InboxTriageDestination) => {
    if (submitting) return;
    setSubmitting(true);
    try { await onSelect(dest); onClose(); } catch { setSubmitting(false); }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onClose(); }
      else if (e.key === 'Tab') { e.preventDefault(); e.stopPropagation(); setScope((s) => (s === 'all' ? 'folders' : s === 'folders' ? 'collections' : 'all')); }
      else if (e.key === 'ArrowDown' && options.length) { e.preventDefault(); setSel((i) => (i + 1) % options.length); }
      else if (e.key === 'ArrowUp' && options.length) { e.preventDefault(); setSel((i) => (i - 1 + options.length) % options.length); }
      else if (e.key === 'Enter' && options[sel]) { e.preventDefault(); e.stopPropagation(); void commit(options[sel].dest); }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose, options, sel]);

  return createPortal(
    <div data-testid="inbox-triage-modal" className="mote-scrim mote-fade-in fixed inset-0 z-[80] flex items-center justify-center p-4" onClick={onClose}>
      <div role="dialog" aria-modal="true" aria-label={title} onClick={(e) => e.stopPropagation()} className="mote-glass-sheet mote-sheet-in w-full max-w-[400px] max-sm:max-w-[calc(100vw-24px)] rounded-[24px] p-5 text-xs">
        <div className="mb-3 flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2 text-[14px] font-semibold text-[var(--mote-fg)]">
            <FolderInput className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" /><span className="truncate">{title}</span>
          </div>
          <button type="button" aria-label="Close" onClick={onClose} className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"><X className="h-4 w-4" /></button>
        </div>

        <div className="mb-2.5">
          <SegmentedGlassPill ariaLabel="Destination scope" value={scope} onChange={setScope} surfaceClassName="mote-segment-track" className="w-full" heightClass="h-[28px]" defaultButtonClass="flex-1 text-[11.5px]" options={[{ id: 'all', testId: 'triage-scope-all', label: 'All' }, { id: 'folders', testId: 'triage-scope-folders', label: 'Folders' }, { id: 'collections', testId: 'triage-scope-collections', label: 'Collections' }]} />
        </div>

        <div className="mote-field-pill mb-2.5 flex h-[34px] items-center gap-2 px-3">
          <Search className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
          <input autoFocus data-testid="inbox-triage-search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Filter folders & collections…" className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12.5px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]" />
          {query && (
            <button type="button" aria-label="Clear filter" onClick={() => setQuery('')} className="inline-flex h-[18px] w-[18px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
              <X className="h-3 w-3" />
            </button>
          )}
        </div>

        <div ref={listRef} className="max-h-[264px] space-y-0.5 overflow-y-auto pr-0.5">
          {options.length === 0 ? (
            <div className="py-6 text-center text-[12px] text-[var(--mote-muted)]">No destinations matching “{query.trim()}”</div>
          ) : (
            options.map((opt, idx) => {
              const Icon = DEST_ICON[opt.dest.kind], badge = DEST_BADGE[opt.dest.kind];
              const showHeader = scope === 'all' && (idx === 0 || options[idx - 1].section !== opt.section);
              return (
                <React.Fragment key={opt.key}>
                  {showHeader && <div className={`px-2.5 text-[10.5px] font-semibold uppercase tracking-wider text-[var(--mote-muted)] ${idx === 0 ? 'pb-1 pt-0.5' : 'pb-1 pt-2.5'}`}>{opt.section}</div>}
                  <button type="button" data-triage-idx={idx} data-testid={`triage-opt-${opt.key}`} data-active={idx === sel ? 'true' : undefined} aria-label={opt.dest.label} disabled={submitting} onMouseEnter={() => setSel(idx)} onClick={() => void commit(opt.dest)} className={`mote-glass-menu-item flex w-full items-center justify-between gap-2 px-2.5 py-2 text-left text-[12.5px] cursor-pointer disabled:opacity-50 ${idx === sel ? 'font-medium text-[var(--mote-accent)]' : 'text-[var(--mote-fg)]'}`}>
                    <span className="inline-flex min-w-0 items-center gap-2"><Icon className="h-3.5 w-3.5 shrink-0 opacity-85" /><span className="truncate">{opt.dest.label}</span></span>
                    {badge && <span className="shrink-0 rounded-full bg-[var(--mote-wash-hover)] px-1.5 py-[1px] text-[10px] font-normal text-[var(--mote-muted)]">{badge}</span>}
                  </button>
                </React.Fragment>
              );
            })
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}

import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Brain, Folder, FolderInput, Home, Layers, Search, X } from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';
import { SegmentedGlassPill } from '../../components/SegmentedGlassPill';
import {
  SYS_COLLECTION_MEMORY_ID,
  SYS_FOLDER_INBOX_ID,
  SYS_FOLDER_SKILLS_ID,
} from '../../types/mote';

export type InboxTriageDestination =
  | { kind: 'root'; label: 'Workspace Root' }
  | { kind: 'folder'; folderId: string; label: string }
  | { kind: 'collection'; collectionId: string; label: string }
  | { kind: 'memory'; label: 'Agent Memory' };

type ScopeTab = 'all' | 'folders' | 'collections';

interface DestinationOption {
  key: string;
  section: 'Folders' | 'Collections';
  dest: InboxTriageDestination;
  searchText: string;
}

export function InboxTriageModal({
  title,
  onSelect,
  onClose,
}: {
  title: string;
  onSelect: (dest: InboxTriageDestination) => Promise<void>;
  onClose: () => void;
}) {
  const { workspace } = useWorkspace();
  const [scope, setScope] = useState<ScopeTab>('all');
  const [query, setQuery] = useState('');
  const [sel, setSel] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const listRef = useRef<HTMLDivElement | null>(null);

  const options = useMemo<DestinationOption[]>(() => {
    const q = query.trim().toLowerCase();
    const out: DestinationOption[] = [];

    if (scope === 'all' || scope === 'folders') {
      const allFolders = (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden);
      const parentMap = new Map(allFolders.map((f) => [f.id, f.parent_id]));
      const inSkillsSubtree = (id: string) => {
        let cur: string | null | undefined = id;
        let guard = 0;
        while (cur && guard++ < 32) {
          if (cur === SYS_FOLDER_SKILLS_ID) return true;
          cur = parentMap.get(cur) ?? null;
        }
        return false;
      };
      const folders = allFolders.filter(
        (f) => f.id !== SYS_FOLDER_INBOX_ID && !inSkillsSubtree(f.id),
      );
      const byId = new Map(folders.map((f) => [f.id, f]));
      const fullPath = (id: string) => {
        const parts: string[] = [];
        let cur = byId.get(id);
        const seen = new Set<string>();
        while (cur && !seen.has(cur.id)) {
          seen.add(cur.id);
          parts.unshift(cur.name);
          cur = cur.parent_id ? byId.get(cur.parent_id) : undefined;
        }
        return parts.join(' / ');
      };

      out.push({
        key: 'root',
        section: 'Folders',
        dest: { kind: 'root', label: 'Workspace Root' },
        searchText: 'workspace root',
      });
      for (const f of folders) {
        const label = fullPath(f.id);
        out.push({
          key: `folder:${f.id}`,
          section: 'Folders',
          dest: { kind: 'folder', folderId: f.id, label },
          searchText: label.toLowerCase(),
        });
      }
    }

    if (scope === 'all' || scope === 'collections') {
      const collections = (workspace?.databases || []).filter(
        (d) => !d.deleted_at && !d.hidden_at && d.id !== SYS_COLLECTION_MEMORY_ID,
      );
      for (const col of collections) {
        const label = col.name || 'Untitled Collection';
        out.push({
          key: `collection:${col.id}`,
          section: 'Collections',
          dest: { kind: 'collection', collectionId: col.id, label },
          searchText: `${label.toLowerCase()} collection`,
        });
      }
      out.push({
        key: 'memory',
        section: 'Collections',
        dest: { kind: 'memory', label: 'Agent Memory' },
        searchText: 'agent memory promote',
      });
    }

    return q ? out.filter((o) => o.searchText.includes(q)) : out;
  }, [query, scope, workspace?.databases, workspace?.folders]);

  useEffect(() => {
    setSel(0);
  }, [query, scope]);

  useEffect(() => {
    const activeEl = listRef.current?.querySelector<HTMLElement>(`[data-triage-idx="${sel}"]`);
    activeEl?.scrollIntoView?.({ block: 'nearest' });
  }, [sel]);

  const commit = async (dest: InboxTriageDestination) => {
    if (submitting) return;
    setSubmitting(true);
    try {
      await onSelect(dest);
      onClose();
    } catch {
      setSubmitting(false);
    }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      } else if (e.key === 'Tab') {
        e.preventDefault();
        e.stopPropagation();
        setScope((cur) => (cur === 'all' ? 'folders' : cur === 'folders' ? 'collections' : 'all'));
      } else if (e.key === 'ArrowDown' && options.length > 0) {
        e.preventDefault();
        setSel((i) => (i + 1) % options.length);
      } else if (e.key === 'ArrowUp' && options.length > 0) {
        e.preventDefault();
        setSel((i) => (i - 1 + options.length) % options.length);
      } else if (e.key === 'Enter' && options[sel]) {
        e.preventDefault();
        e.stopPropagation();
        void commit(options[sel].dest);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose, options, sel]);

  return (
    <div
      data-testid="inbox-triage-modal"
      className="mote-scrim mote-fade-in fixed inset-0 z-[80] flex items-center justify-center p-4"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-sheet mote-sheet-in w-full max-w-[400px] max-sm:max-w-[calc(100vw-24px)] rounded-[26px] p-5 text-xs"
      >
        <div className="mb-3 flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2 text-[14px] font-semibold text-[var(--mote-fg)]">
            <FolderInput className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" />
            <span className="truncate">{title}</span>
          </div>
          <button
            type="button"
            aria-label="Close"
            onClick={onClose}
            className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="mb-2.5">
          <SegmentedGlassPill
            ariaLabel="Destination scope"
            value={scope}
            onChange={(next) => setScope(next)}
            surfaceClassName="mote-segment-track"
            className="w-full"
            heightClass="h-[28px]"
            defaultButtonClass="flex-1 text-[11.5px]"
            options={[
              { id: 'all', testId: 'triage-scope-all', label: 'All' },
              { id: 'folders', testId: 'triage-scope-folders', label: 'Folders' },
              { id: 'collections', testId: 'triage-scope-collections', label: 'Collections' },
            ]}
          />
        </div>

        <div className="mote-field mb-2.5 flex items-center gap-2 rounded-[12px] px-2.5 py-1.5">
          <Search className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
          <input
            autoFocus
            data-testid="inbox-triage-search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Filter folders & collections…"
            className="w-full bg-transparent text-[12.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/70"
          />
        </div>

        <div ref={listRef} className="max-h-[264px] space-y-0.5 overflow-y-auto pr-0.5">
          {options.length === 0 ? (
            <div className="py-6 text-center text-[12px] text-[var(--mote-muted)]">
              No destinations matching “{query.trim()}”
            </div>
          ) : (
            options.map((opt, idx) => {
              const showHeader =
                scope === 'all' && (idx === 0 || options[idx - 1].section !== opt.section);
              const isSelected = idx === sel;
              const Icon =
                opt.dest.kind === 'root'
                  ? Home
                  : opt.dest.kind === 'folder'
                    ? Folder
                    : opt.dest.kind === 'collection'
                      ? Layers
                      : Brain;

              return (
                <React.Fragment key={opt.key}>
                  {showHeader && (
                    <div
                      className={`px-2.5 text-[10.5px] font-semibold uppercase tracking-wider text-[var(--mote-muted)] ${
                        idx === 0 ? 'pb-1 pt-0.5' : 'pb-1 pt-2.5'
                      }`}
                    >
                      {opt.section}
                    </div>
                  )}
                  <button
                    type="button"
                    data-triage-idx={idx}
                    data-testid={`triage-opt-${opt.key}`}
                    aria-label={opt.dest.label}
                    disabled={submitting}
                    onMouseEnter={() => setSel(idx)}
                    onClick={() => void commit(opt.dest)}
                    className={`flex w-full items-center justify-between gap-2 rounded-[10px] px-2.5 py-2 text-left text-[12.5px] transition-colors cursor-pointer disabled:opacity-50 ${
                      isSelected
                        ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <span className="inline-flex min-w-0 items-center gap-2">
                      <Icon className="h-3.5 w-3.5 shrink-0 opacity-85" />
                      <span className="truncate">{opt.dest.label}</span>
                    </span>
                    {opt.dest.kind === 'collection' && (
                      <span className="shrink-0 rounded-full bg-[var(--mote-wash-hover)] px-1.5 py-[1px] text-[10px] font-normal text-[var(--mote-muted)]">
                        Record
                      </span>
                    )}
                    {opt.dest.kind === 'memory' && (
                      <span className="shrink-0 rounded-full bg-[var(--mote-wash-hover)] px-1.5 py-[1px] text-[10px] font-normal text-[var(--mote-muted)]">
                        Memory
                      </span>
                    )}
                  </button>
                </React.Fragment>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}

import React, { useEffect, useMemo, useState } from 'react';
import { Check, FilePlus2, FileText, Search, X } from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';

export function NoteCardPickerModal({
  attachedNoteIds,
  onAttachNotes,
  onCreateAndAttach,
  onClose,
}: {
  attachedNoteIds: Set<string>;
  onAttachNotes: (noteIds: string[]) => Promise<void>;
  onCreateAndAttach: (title: string) => Promise<void>;
  onClose: () => void;
}) {
  const { workspace } = useWorkspace();
  const [query, setQuery] = useState('');
  const [sel, setSel] = useState(0);
  const [picked, setPicked] = useState<Set<string>>(() => new Set());
  const [busy, setBusy] = useState(false);

  const candidates = useMemo(() => {
    const q = query.trim().toLowerCase();
    return (workspace?.notes || [])
      .filter(
        (n) =>
          !n.deleted_at &&
          !n.effective_hidden &&
          (!q || (n.title || '').toLowerCase().includes(q) || (n.excerpt || '').toLowerCase().includes(q)),
      )
      .slice(0, 40);
  }, [query, workspace?.notes]);

  const canCreate = Boolean(
    query.trim() && !candidates.some((n) => (n.title || '').toLowerCase() === query.trim().toLowerCase()),
  );

  useEffect(() => {
    setSel(0);
  }, [query]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const total = candidates.length + (canCreate ? 1 : 0);
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      } else if (e.key === 'ArrowDown' && total > 0) {
        e.preventDefault();
        setSel((i) => (i + 1) % total);
      } else if (e.key === 'ArrowUp' && total > 0) {
        e.preventDefault();
        setSel((i) => (i - 1 + total) % total);
      } else if (e.key === 'Enter' && !busy) {
        e.preventDefault();
        if (picked.size > 0) {
          setBusy(true);
          void onAttachNotes(Array.from(picked)).finally(() => {
            setBusy(false);
            onClose();
          });
        } else if (sel < candidates.length && candidates[sel]) {
          setBusy(true);
          void onAttachNotes([candidates[sel].id]).finally(() => {
            setBusy(false);
            onClose();
          });
        } else if (canCreate) {
          setBusy(true);
          void onCreateAndAttach(query.trim()).finally(() => {
            setBusy(false);
            onClose();
          });
        }
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [busy, canCreate, candidates, onAttachNotes, onClose, onCreateAndAttach, picked, query, sel]);

  const togglePick = (id: string) => {
    setPicked((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  return (
    <div className="fixed inset-0 z-[80] flex items-center justify-center bg-black/45 p-4" onClick={onClose}>
      <div
        onClick={(e) => e.stopPropagation()}
        className="mote-glass flex max-h-[75vh] w-full max-w-md flex-col rounded-2xl p-4 text-xs shadow-2xl"
      >
        <div className="mb-3 flex items-center justify-between">
          <span className="text-sm font-semibold">Attach Note to Canvas</span>
          <button type="button" onClick={onClose} className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="mb-3 flex items-center gap-2 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2">
          <Search className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search notes or type a new note title…"
            className="w-full bg-transparent text-xs outline-none"
          />
        </div>

        <div className="min-h-0 flex-1 space-y-1 overflow-y-auto">
          {candidates.map((n, idx) => {
            const isAttached = attachedNoteIds.has(n.id);
            const isPicked = picked.has(n.id);
            return (
              <div
                key={n.id}
                onMouseEnter={() => setSel(idx)}
                onClick={() => togglePick(n.id)}
                className={`flex cursor-pointer items-center justify-between gap-2 rounded-xl px-2.5 py-2 ${
                  idx === sel ? 'bg-[var(--mote-accent-soft)]' : 'hover:bg-zinc-500/8'
                }`}
              >
                <div className="flex min-w-0 items-center gap-2">
                  <span
                    className={`flex h-4 w-4 shrink-0 items-center justify-center rounded border ${
                      isPicked
                        ? 'border-[var(--mote-accent)] bg-[var(--mote-accent)] text-white'
                        : 'border-[var(--mote-border-strong)]'
                    }`}
                  >
                    {isPicked && <Check className="h-3 w-3" />}
                  </span>
                  <FileText className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
                  <div className="min-w-0">
                    <div className="truncate font-medium">{n.title || 'Untitled'}</div>
                    {n.excerpt && <div className="truncate text-[10px] text-[var(--mote-muted)]">{n.excerpt}</div>}
                  </div>
                </div>
                {isAttached && (
                  <span className="shrink-0 rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-300">
                    Attached
                  </span>
                )}
              </div>
            );
          })}

          {canCreate && (
            <button
              type="button"
              disabled={busy}
              onMouseEnter={() => setSel(candidates.length)}
              onClick={() => {
                setBusy(true);
                void onCreateAndAttach(query.trim()).finally(() => {
                  setBusy(false);
                  onClose();
                });
              }}
              className={`mt-1 flex w-full items-center gap-2 rounded-xl border-t border-[var(--mote-border)] px-3 py-2 text-left text-[var(--mote-accent)] cursor-pointer ${
                sel === candidates.length ? 'bg-[var(--mote-accent-soft)] font-medium' : 'hover:bg-[var(--mote-accent-soft)]'
              }`}
            >
              <FilePlus2 className="h-4 w-4 shrink-0" />
              <span className="truncate">Create &amp; attach “{query.trim()}”</span>
            </button>
          )}
        </div>

        <div className="mt-3 flex items-center justify-between border-t border-[var(--mote-border)] pt-3">
          <span className="text-[11px] text-[var(--mote-muted)]">
            {picked.size > 0 ? `${picked.size} selected` : 'Click to select · Enter to attach'}
          </span>
          <div className="flex items-center gap-2">
            <button type="button" onClick={onClose} className="rounded-lg px-2.5 py-1 text-[var(--mote-muted)] cursor-pointer">
              Cancel
            </button>
            <button
              type="button"
              disabled={busy || (picked.size === 0 && !candidates[sel])}
              onClick={() => {
                const ids = picked.size > 0 ? Array.from(picked) : candidates[sel] ? [candidates[sel].id] : [];
                if (ids.length === 0) return;
                setBusy(true);
                void onAttachNotes(ids).finally(() => {
                  setBusy(false);
                  onClose();
                });
              }}
              className="rounded-lg bg-[var(--mote-accent)] px-3 py-1.5 font-medium text-white disabled:opacity-45 cursor-pointer"
            >
              Attach{picked.size > 1 ? ` (${picked.size})` : ''}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

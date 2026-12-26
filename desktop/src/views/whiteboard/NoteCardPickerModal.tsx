import { useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import { FilePlus2, FileText, Search, X } from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';
import { Checkbox } from '../../components/Checkbox';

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

  return createPortal(
    <div className="mote-scrim mote-fade-in fixed inset-0 z-[80] flex items-center justify-center p-4" onClick={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Attach Note to Canvas"
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-sheet mote-sheet-in flex max-h-[75vh] w-full max-w-md flex-col rounded-[24px] p-5 text-xs"
      >
        <div className="mb-3 flex items-center justify-between">
          <span className="text-[14px] font-semibold text-[var(--mote-fg)]">Attach Note to Canvas</span>
          <button
            type="button"
            aria-label="Close modal"
            onClick={onClose}
            className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="mote-field-pill mb-3 flex h-[34px] items-center gap-2 px-3">
          <Search className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search notes or type a new note title…"
            className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12.5px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
          />
          {query && (
            <button
              type="button"
              aria-label="Clear search"
              onClick={() => setQuery('')}
              className="inline-flex h-[18px] w-[18px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-3 w-3" />
            </button>
          )}
        </div>

        <div className="min-h-0 flex-1 space-y-1 overflow-y-auto">
          {candidates.length === 0 && !canCreate && (
            <div className="py-8 text-center text-[12px] text-[var(--mote-muted)]">
              No notes yet — type a title above to create and attach one.
            </div>
          )}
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
                  <Checkbox
                    checked={isPicked}
                    onClick={(e) => e.stopPropagation()}
                    onChange={() => togglePick(n.id)}
                    aria-label={n.title || 'Untitled'}
                  />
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
            <button
              type="button"
              onClick={onClose}
              className="inline-flex h-[30px] items-center rounded-full px-3 text-[12px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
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
              className="mote-glass-accent inline-flex h-[30px] items-center rounded-full px-3.5 text-[12px] font-medium disabled:opacity-45 cursor-pointer"
            >
              Attach{picked.size > 1 ? ` (${picked.size})` : ''}
            </button>
          </div>
        </div>
      </div>
    </div>,
    document.body,
  );
}

import React, { useEffect, useMemo, useState } from 'react';
import { History, RotateCcw, Save, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { RevisionSummary } from '../types/mote';
import { computeLineDiff, formatRelativeTime } from '../utils/format';

export function HistoryDrawer({
  noteId,
  currentPlainText,
  onSaveSnapshot,
  onRestored,
  onClose,
}: {
  noteId: string;
  currentPlainText: string;
  onSaveSnapshot: () => Promise<void>;
  onRestored: () => Promise<void>;
  onClose: () => void;
}) {
  const { api, pushToast } = useWorkspace();
  const [revisions, setRevisions] = useState<RevisionSummary[]>([]);
  const [selected, setSelected] = useState<RevisionSummary | null>(null);
  const [showDiff, setShowDiff] = useState(true);

  const loadList = async () => {
    try {
      const res = await api.listRevisions(noteId);
      setRevisions(res.revisions || []);
    } catch {
      // ignore
    }
  };

  useEffect(() => {
    void loadList();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [noteId]);

  const selectRev = async (rev: RevisionSummary) => {
    try {
      const full = await api.getRevision(noteId, rev.id);
      setSelected(full);
    } catch {
      setSelected(rev);
    }
  };

  const handleRestore = async (rev: RevisionSummary) => {
    try {
      await api.restoreRevision(noteId, rev.id);
      await onRestored();
      pushToast({ kind: 'success', message: 'Restored revision' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Restore failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const diffLines = useMemo(() => {
    if (!selected) return [];
    return computeLineDiff(selected.plain_text || '', currentPlainText || '');
  }, [selected, currentPlainText]);

  return (
    <aside className="mote-chrome flex h-full w-84 shrink-0 flex-col border-l border-[var(--mote-border)]">
      <div className="flex items-center justify-between border-b border-[var(--mote-border)] px-3.5 py-2.5">
        <div className="flex items-center gap-2 text-sm font-semibold">
          <History className="h-4 w-4 text-[var(--mote-accent)]" />
          <span>Version History</span>
        </div>
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={async () => {
              await onSaveSnapshot();
              await loadList();
              pushToast({ kind: 'success', message: 'Snapshot saved' });
            }}
            className="inline-flex items-center gap-1 rounded-md bg-[var(--mote-accent-soft)] px-2 py-1 text-xs font-medium text-[var(--mote-accent)] hover:opacity-85 cursor-pointer"
          >
            <Save className="h-3 w-3" />
            Snapshot
          </button>
          <button
            type="button"
            aria-label="Close history"
            onClick={onClose}
            className="rounded-md p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      <div className="flex-1 overflow-y-auto p-3 space-y-2">
        {revisions.length === 0 ? (
          <div className="py-10 text-center text-xs text-[var(--mote-muted)]">No snapshots recorded yet.</div>
        ) : (
          revisions.map((rev) => (
            <div
              key={rev.id}
              onClick={() => void selectRev(rev)}
              className={`cursor-pointer rounded-xl border p-2.5 text-xs transition-colors ${
                selected?.id === rev.id
                  ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)]'
                  : 'border-[var(--mote-border)] bg-[var(--mote-card)] hover:border-[var(--mote-border-strong)]'
              }`}
            >
              <div className="flex items-center justify-between">
                <span className="font-medium truncate">{rev.label || rev.title || 'Snapshot'}</span>
                <span className="text-[11px] text-[var(--mote-muted)]">{formatRelativeTime(rev.created_at)}</span>
              </div>
              {selected?.id === rev.id && (
                <div className="mt-2 space-y-2 border-t border-[var(--mote-border)] pt-2">
                  <div className="flex items-center justify-between">
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        setShowDiff((v) => !v);
                      }}
                      className="text-[11px] text-[var(--mote-accent)] hover:underline cursor-pointer"
                    >
                      {showDiff ? 'Show plain snapshot' : 'Show diff vs current'}
                    </button>
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleRestore(rev);
                      }}
                      className="inline-flex items-center gap-1 rounded-md bg-[var(--mote-accent)] px-2 py-0.5 text-[11px] font-medium text-white cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" />
                      Restore
                    </button>
                  </div>
                  <div className="max-h-48 overflow-y-auto rounded-lg bg-[var(--mote-surface-solid)] p-2 font-mono text-[11px] leading-relaxed">
                    {showDiff ? (
                      diffLines.slice(0, 80).map((d, i) => (
                        <div
                          key={i}
                          className={
                            d.kind === 'add'
                              ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                              : d.kind === 'del'
                                ? 'bg-red-500/15 text-red-700 dark:text-red-300'
                                : 'text-[var(--mote-muted)]'
                          }
                        >
                          {d.kind === 'add' ? '+ ' : d.kind === 'del' ? '- ' : '  '}
                          {d.text}
                        </div>
                      ))
                    ) : (
                      <pre className="whitespace-pre-wrap">{selected.plain_text || '(empty)'}</pre>
                    )}
                  </div>
                </div>
              )}
            </div>
          ))
        )}
      </div>
    </aside>
  );
}

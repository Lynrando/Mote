import React, { useEffect, useMemo, useState } from 'react';
import { History, RotateCcw, Save, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { RevisionSummary } from '../types/mote';
import { computeLineDiff, formatRelativeTime } from '../utils/format';

export function HistoryDrawer({
  noteId,
  currentPlainText,
  previewingRevisionId,
  onPreviewRevision,
  onSaveSnapshot,
  onRestored,
  onClose,
}: {
  noteId: string;
  currentPlainText: string;
  previewingRevisionId?: string | null;
  onPreviewRevision?: (rev: RevisionSummary | null) => void;
  onSaveSnapshot: () => Promise<void>;
  onRestored: () => Promise<void>;
  onClose: () => void;
}) {
  const { api, pushToast } = useWorkspace();
  const [revisions, setRevisions] = useState<RevisionSummary[]>([]);
  const [selected, setSelected] = useState<RevisionSummary | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [showDiff, setShowDiff] = useState(true);

  const loadList = async () => {
    try {
      const res = await api.listRevisions(noteId);
      setRevisions(res.revisions || []);
      setLoadError(null);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : 'Failed to load version history');
    }
  };

  useEffect(() => {
    setSelected(null);
    onPreviewRevision?.(null);
    void loadList();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [noteId]);

  useEffect(() => {
    if (previewingRevisionId === null) {
      setSelected(null);
    }
  }, [previewingRevisionId]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        if (selected) {
          setSelected(null);
          onPreviewRevision?.(null);
        } else {
          onClose();
        }
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose, onPreviewRevision, selected]);

  const selectRev = async (rev: RevisionSummary) => {
    try {
      const full = await api.getRevision(noteId, rev.id);
      setSelected(full);
      onPreviewRevision?.(full);
    } catch (err) {
      pushToast({ kind: 'error', message: `Failed to load snapshot: ${err instanceof Error ? err.message : String(err)}` });
      setSelected(rev);
      onPreviewRevision?.(rev);
    }
  };

  const handleRestore = async (rev: RevisionSummary) => {
    try {
      const { backupRevisionId } = await api.restoreRevision(noteId, rev.id);
      setSelected(null);
      onPreviewRevision?.(null);
      await onRestored();
      await loadList();
      pushToast({
        kind: backupRevisionId ? 'undo' : 'success',
        message: 'Restored revision',
        onUndo: backupRevisionId
          ? async () => {
              await api.restoreRevision(noteId, backupRevisionId);
              await onRestored();
              await loadList();
            }
          : undefined,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Restore failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const reasonLabel = (reason?: string) => {
    if (reason === 'manual') return 'Manual snapshot';
    if (reason === 'before_restore') return 'Before restore';
    if (reason === 'sync_conflict') return 'Sync conflict';
    return 'Auto snapshot';
  };

  const diffLines = useMemo(() => {
    if (!selected) return [];
    return computeLineDiff(selected.plain_text || '', currentPlainText || '');
  }, [selected, currentPlainText]);

  return (
    <aside className="mote-glass-drawer mote-slide-in-right fixed top-[62px] right-[14px] bottom-[14px] z-30 flex w-84 flex-col overflow-hidden rounded-[24px]">
      <div className="flex items-center justify-between border-b border-[var(--mote-border)] px-3.5 py-2.5">
        <div className="flex items-center gap-2 text-sm font-semibold">
          <History className="h-4 w-4 text-[var(--mote-accent)]" />
          <span>Version History</span>
        </div>
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={async () => {
              try {
                await onSaveSnapshot();
                await api.createRevision(noteId);
                await loadList();
                pushToast({ kind: 'success', message: 'Snapshot saved' });
              } catch (err) {
                pushToast({ kind: 'error', message: `Snapshot failed: ${err instanceof Error ? err.message : String(err)}` });
              }
            }}
            className="inline-flex items-center gap-1 rounded-md bg-[var(--mote-accent-soft)] px-2 py-1 text-xs font-medium text-[var(--mote-accent)] hover:opacity-85 cursor-pointer"
          >
            <Save className="h-3 w-3" />
            Snapshot
          </button>
          <button
            type="button"
            aria-label="Close history"
            onClick={() => {
              onPreviewRevision?.(null);
              onClose();
            }}
            className="rounded-md p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      <div className="flex-1 space-y-2 overflow-y-auto p-3">
        {loadError && (
          <div className="flex items-center justify-between rounded-lg border border-red-500/35 bg-red-500/10 px-2.5 py-2 text-xs text-red-600 dark:text-red-400">
            <span className="truncate">{loadError}</span>
            <button type="button" onClick={() => void loadList()} className="ml-2 underline cursor-pointer">
              Retry
            </button>
          </div>
        )}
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
              <div className="flex items-center justify-between gap-2">
                <span className="truncate font-medium">{rev.title || 'Untitled'}</span>
                <span className="shrink-0 text-[11px] text-[var(--mote-muted)]">{formatRelativeTime(rev.created_at)}</span>
              </div>
              <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-[var(--mote-muted)]">
                <span className="rounded bg-zinc-500/12 px-1.5 py-0.5">{reasonLabel(rev.reason)}</span>
                {rev.excerpt && <span className="truncate">{rev.excerpt}</span>}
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

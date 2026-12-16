import React, { useEffect, useMemo, useState } from 'react';
import { Bookmark, History, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { RevisionSummary } from '../types/mote';

function dayBucketLabel(ms: number): string {
  const d = new Date(ms > 1e12 ? ms : ms * 1000);
  const now = new Date();
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const targetStart = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const diffDays = Math.round((todayStart - targetStart) / 86_400_000);
  if (diffDays === 0) return 'Today';
  if (diffDays === 1) return 'Yesterday';
  return d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
}

function formatClock(ms: number): string {
  const d = new Date(ms > 1e12 ? ms : ms * 1000);
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

function wordCount(text?: string): number {
  const t = (text || '').trim();
  if (!t) return 0;
  return t.split(/\s+/).filter(Boolean).length;
}

export function HistoryDrawer({
  noteId,
  currentPlainText,
  previewingRevisionId,
  closing = false,
  onPreviewRevision,
  onSaveSnapshot,
  onClose,
}: {
  noteId: string;
  currentPlainText: string;
  previewingRevisionId?: string | null;
  closing?: boolean;
  onPreviewRevision?: (rev: RevisionSummary | null) => void;
  onSaveSnapshot: () => Promise<void>;
  onRestored?: () => Promise<void>;
  onClose: () => void;
}) {
  const { api, pushToast } = useWorkspace();
  const [revisions, setRevisions] = useState<RevisionSummary[]>([]);
  const [selected, setSelected] = useState<RevisionSummary | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);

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
    if (previewingRevisionId === null) setSelected(null);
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

  const notableBadge = (reason?: string) => {
    if (reason === 'manual') return { label: 'Manual', cls: 'bg-[var(--mote-wash-subtle)] text-[var(--mote-muted)]' };
    if (reason === 'before_restore') return { label: 'Before restore', cls: 'bg-[var(--mote-wash-subtle)] text-[var(--mote-muted)]' };
    if (reason === 'sync_conflict') return { label: 'Sync conflict', cls: 'bg-[var(--mote-amber-soft)] text-[var(--mote-amber)]' };
    return null;
  };

  const curWords = useMemo(() => wordCount(currentPlainText), [currentPlainText]);

  const grouped = useMemo(() => {
    const groups: Array<{ day: string; items: RevisionSummary[] }> = [];
    const byDay = new Map<string, RevisionSummary[]>();
    for (const r of revisions) {
      const day = dayBucketLabel(r.created_at);
      let arr = byDay.get(day);
      if (!arr) {
        arr = [];
        byDay.set(day, arr);
        groups.push({ day, items: arr });
      }
      arr.push(r);
    }
    return groups;
  }, [revisions]);

  return (
    <aside
      inert={closing || undefined}
      className={`mote-glass-drawer fixed top-[74px] right-[18px] bottom-[18px] z-30 flex w-[320px] flex-col overflow-hidden rounded-[24px] ${
        closing ? 'mote-slide-out-right' : 'mote-slide-in-right'
      }`}
    >
      <div className="flex items-center justify-between border-b border-[var(--mote-border)] py-[10px] pr-[12px] pl-[14px]">
        <div className="flex items-center gap-2 text-[15px] font-semibold text-[var(--mote-fg)]">
          <History className="h-[15px] w-[15px]" />
          <span>Version history</span>
          {revisions.length > 0 && (
            <span className="rounded-full bg-[var(--mote-wash-subtle)] px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-[var(--mote-muted)]">
              {revisions.length}
            </span>
          )}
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
            className="inline-flex h-[26px] items-center gap-1 rounded-full px-2 text-[12px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <Bookmark className="h-3 w-3" />
            Save
          </button>
          <button
            type="button"
            aria-label="Close history"
            onClick={() => {
              onPreviewRevision?.(null);
              onClose();
            }}
            className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* Day-grouped frameless timeline rows (preview renders cleanly on main editor canvas — 1:1 main) */}
      <div className="flex-1 space-y-4 overflow-y-auto p-[12px]">
        {loadError && (
          <div className="flex items-center justify-between rounded-[9px] border border-red-500/35 bg-red-500/10 px-2.5 py-2 text-xs text-red-600 dark:text-red-400">
            <span className="truncate">{loadError}</span>
            <button type="button" onClick={() => void loadList()} className="ml-2 underline cursor-pointer">
              Retry
            </button>
          </div>
        )}
        {revisions.length === 0 ? (
          <div className="flex flex-col items-center gap-2.5 py-10 text-center text-[12px] text-[var(--mote-muted)]">
            <span>No snapshots recorded yet.</span>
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
              className="mote-glass-pill inline-flex items-center gap-1 rounded-full px-3 py-1 text-[11.5px] font-medium text-[var(--mote-fg)] cursor-pointer"
            >
              <Bookmark className="h-3 w-3" /> Save snapshot
            </button>
          </div>
        ) : (
          grouped.map((g) => (
            <div key={g.day} className="space-y-0.5">
              <div className="px-[10px] pb-1 text-[12px] font-medium text-[var(--mote-muted)]">{g.day}</div>
              {g.items.map((rev) => {
                const badge = notableBadge(rev.reason);
                const revWords = wordCount(rev.plain_text || rev.excerpt);
                const delta = revWords - curWords;
                const isSel = selected?.id === rev.id;
                return (
                  <button
                    key={rev.id}
                    type="button"
                    onClick={() => void selectRev(rev)}
                    className={`block w-full cursor-pointer rounded-[8px] px-[10px] py-[8px] text-left transition-colors ${
                      isSel ? 'bg-[var(--mote-wash-active)]' : 'hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-1.5">
                        <span className="text-[13.5px] font-medium tabular-nums text-[var(--mote-fg)]">
                          {formatClock(rev.created_at)}
                        </span>
                        {delta !== 0 && (
                          <span
                            className={`text-[11px] tabular-nums ${
                              delta > 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-500 dark:text-red-400'
                            }`}
                          >
                            · {delta > 0 ? `+${delta}` : `−${Math.abs(delta)}`} words
                          </span>
                        )}
                      </div>
                      {badge && (
                        <span className={`rounded-full px-1.5 py-0.5 text-[10px] font-medium ${badge.cls}`}>
                          {badge.label}
                        </span>
                      )}
                    </div>
                    <div className="mt-0.5 truncate text-[12px] font-medium text-[var(--mote-fg)]/85">
                      {rev.title || 'Untitled'}
                    </div>
                    {rev.excerpt && (
                      <div className="mt-0.5 truncate text-[11.5px] text-[var(--mote-muted)]">{rev.excerpt}</div>
                    )}
                  </button>
                );
              })}
            </div>
          ))
        )}
      </div>
    </aside>
  );
}

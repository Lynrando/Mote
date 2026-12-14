import React, { useEffect, useState } from 'react';
import { CheckCircle2, MessageSquare, RotateCcw, Send, Trash2, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { CommentThread } from '../types/mote';
import { formatRelativeTime } from '../utils/format';

export function CommentsDrawer({
  noteId,
  draftAnchor,
  onClearDraftAnchor,
  onClose,
}: {
  noteId: string;
  draftAnchor: { anchorType: 'inline' | 'block' | 'page'; quote?: string; blockId?: string } | null;
  onClearDraftAnchor: () => void;
  onClose: () => void;
}) {
  const { api, sseTick, pushToast } = useWorkspace();
  const [threads, setThreads] = useState<CommentThread[]>([]);
  const [showResolved, setShowResolved] = useState(false);
  const [newBody, setNewBody] = useState('');
  const [replyDrafts, setReplyDrafts] = useState<Record<string, string>>({});

  useEffect(() => {
    let active = true;
    void api
      .listComments(noteId)
      .then((res) => {
        if (active) setThreads(res.threads || []);
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [api, noteId, sseTick]);

  const submitNew = async () => {
    const body = newBody.trim();
    if (!body) return;
    try {
      const created = await api.createComment(noteId, {
        body,
        anchor_type: draftAnchor?.anchorType ?? 'page',
        quote: draftAnchor?.quote,
        block_id: draftAnchor?.blockId,
        author: 'You',
      });
      setThreads((prev) => [created, ...prev]);
      setNewBody('');
      onClearDraftAnchor();
    } catch (err) {
      pushToast({ kind: 'error', message: `Failed to add comment: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const submitReply = async (threadId: string) => {
    const body = (replyDrafts[threadId] || '').trim();
    if (!body) return;
    try {
      const updated = await api.replyComment(threadId, body, 'You');
      setThreads((prev) => prev.map((t) => (t.id === threadId ? updated : t)));
      setReplyDrafts((prev) => ({ ...prev, [threadId]: '' }));
    } catch (err) {
      pushToast({ kind: 'error', message: `Reply failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const toggleResolve = async (t: CommentThread) => {
    try {
      const updated = await api.resolveComment(t.id, !t.resolved_at);
      setThreads((prev) => prev.map((x) => (x.id === t.id ? updated : x)));
    } catch (err) {
      pushToast({ kind: 'error', message: `Update failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const deleteThread = async (t: CommentThread) => {
    try {
      await api.deleteComment(t.id);
      setThreads((prev) => prev.filter((x) => x.id !== t.id));
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const visible = threads.filter((t) => (showResolved ? true : !t.resolved_at));

  return (
    <aside className="mote-chrome flex h-full w-80 shrink-0 flex-col border-l border-[var(--mote-border)]">
      <div className="flex items-center justify-between border-b border-[var(--mote-border)] px-3.5 py-2.5">
        <div className="flex items-center gap-2 text-sm font-semibold">
          <MessageSquare className="h-4 w-4 text-[var(--mote-amber)]" />
          <span>Comments</span>
          <span className="rounded-full bg-[var(--mote-amber-soft)] px-1.5 py-0.5 text-[11px] text-[var(--mote-amber)]">
            {threads.filter((t) => !t.resolved_at).length}
          </span>
        </div>
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={() => setShowResolved((v) => !v)}
            className="rounded-md px-2 py-0.5 text-[11px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            {showResolved ? 'Open only' : 'Show resolved'}
          </button>
          <button
            type="button"
            aria-label="Close comments"
            onClick={onClose}
            className="rounded-md p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* New comment composer */}
      <div className="border-b border-[var(--mote-border)] p-3">
        {draftAnchor?.quote && (
          <div className="mb-2 flex items-start justify-between gap-2 rounded-lg border-l-2 border-[var(--mote-amber)] bg-[var(--mote-amber-soft)] px-2.5 py-1.5 text-xs">
            <span className="line-clamp-2 italic">“{draftAnchor.quote}”</span>
            <button type="button" onClick={onClearDraftAnchor} className="text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
              <X className="h-3 w-3" />
            </button>
          </div>
        )}
        {draftAnchor?.blockId && !draftAnchor.quote && (
          <div className="mb-2 flex items-center justify-between rounded-lg bg-[var(--mote-amber-soft)] px-2.5 py-1 text-xs text-[var(--mote-amber)]">
            <span>Block comment ({draftAnchor.blockId})</span>
            <button type="button" onClick={onClearDraftAnchor} className="cursor-pointer">
              <X className="h-3 w-3" />
            </button>
          </div>
        )}
        <textarea
          rows={2}
          value={newBody}
          onChange={(e) => setNewBody(e.target.value)}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
              e.preventDefault();
              void submitNew();
            }
          }}
          placeholder="Add a comment… (⌘↵ to post)"
          className="w-full resize-none rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-2 text-xs outline-none focus:border-[var(--mote-accent)]"
        />
        <div className="mt-1.5 flex justify-end">
          <button
            type="button"
            disabled={!newBody.trim()}
            onClick={() => void submitNew()}
            className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent)] px-2.5 py-1 text-xs font-medium text-white disabled:opacity-40 cursor-pointer"
          >
            <Send className="h-3 w-3" />
            Comment
          </button>
        </div>
      </div>

      {/* Threads */}
      <div className="flex-1 space-y-2.5 overflow-y-auto p-3">
        {visible.length === 0 ? (
          <div className="py-10 text-center text-xs text-[var(--mote-muted)]">
            No {showResolved ? '' : 'open '}comments yet.
          </div>
        ) : (
          visible.map((t) => (
            <div
              key={t.id}
              className={`rounded-xl border p-2.5 text-xs ${
                t.resolved_at
                  ? 'border-[var(--mote-border)] opacity-65'
                  : 'border-[var(--mote-border-strong)] bg-[var(--mote-card)]'
              }`}
            >
              {t.quote && (
                <div className="mb-1.5 truncate border-l-2 border-[var(--mote-amber)] pl-2 text-[11px] italic text-[var(--mote-muted)]">
                  “{t.quote}”
                </div>
              )}
              <div className="space-y-2">
                {t.messages.map((m) => (
                  <div key={m.id}>
                    <div className="flex items-center justify-between text-[11px] text-[var(--mote-muted)]">
                      <span className="font-semibold text-[var(--mote-fg)]">{m.author || 'You'}</span>
                      <span>{formatRelativeTime(m.created_at)}</span>
                    </div>
                    <p className="mt-0.5 whitespace-pre-wrap text-xs leading-relaxed">{m.body}</p>
                  </div>
                ))}
              </div>
              <div className="mt-2 flex items-center gap-1.5">
                <input
                  value={replyDrafts[t.id] || ''}
                  onChange={(e) => setReplyDrafts((prev) => ({ ...prev, [t.id]: e.target.value }))}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.shiftKey) {
                      e.preventDefault();
                      void submitReply(t.id);
                    }
                  }}
                  placeholder="Reply…"
                  className="min-w-0 flex-1 rounded-md border border-[var(--mote-border)] bg-transparent px-2 py-1 text-xs outline-none focus:border-[var(--mote-accent)]"
                />
                <button
                  type="button"
                  title={t.resolved_at ? 'Reopen thread' : 'Resolve thread'}
                  onClick={() => void toggleResolve(t)}
                  className="rounded p-1 text-[var(--mote-muted)] hover:text-emerald-500 cursor-pointer"
                >
                  {t.resolved_at ? <RotateCcw className="h-3.5 w-3.5" /> : <CheckCircle2 className="h-3.5 w-3.5" />}
                </button>
                <button
                  type="button"
                  title="Delete thread"
                  onClick={() => void deleteThread(t)}
                  className="rounded p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          ))
        )}
      </div>
    </aside>
  );
}

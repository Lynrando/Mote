import React, { useEffect, useRef, useState } from 'react';
import { ArrowUp, CheckCircle2, MessageSquare, RotateCcw, Trash2, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { CommentThread } from '../types/mote';
import { formatRelativeTime } from '../utils/format';

export interface DraftCommentAnchor {
  anchorType: 'inline' | 'block' | 'page';
  quote?: string;
  blockId?: string;
  range?: { from: number; to: number };
}

export function CommentsDrawer({
  noteId,
  draftAnchor,
  activeThreadId,
  onClearDraftAnchor,
  onThreadCreated,
  onJumpToThread,
  onClose,
}: {
  noteId: string;
  draftAnchor: DraftCommentAnchor | null;
  activeThreadId?: string | null;
  onClearDraftAnchor: () => void;
  onThreadCreated?: (thread: CommentThread, anchor: DraftCommentAnchor | null) => void;
  onJumpToThread?: (thread: CommentThread) => void;
  onClose: () => void;
}) {
  const { api, sseTick, pushToast } = useWorkspace();
  const [threads, setThreads] = useState<CommentThread[]>([]);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [showResolved, setShowResolved] = useState(false);
  const [newBody, setNewBody] = useState('');
  const [replyDrafts, setReplyDrafts] = useState<Record<string, string>>({});
  const [editingMsg, setEditingMsg] = useState<{ id: string; body: string } | null>(null);
  const threadRefs = useRef<Record<string, HTMLDivElement | null>>({});

  const reload = async () => {
    try {
      const res = await api.listComments(noteId);
      setThreads(res.threads || []);
      setLoadError(null);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : 'Failed to load comments');
    }
  };

  useEffect(() => {
    let active = true;
    void api
      .listComments(noteId)
      .then((res) => {
        if (active) {
          setThreads(res.threads || []);
          setLoadError(null);
        }
      })
      .catch((err) => {
        if (active) setLoadError(err instanceof Error ? err.message : 'Failed to load comments');
      });
    return () => {
      active = false;
    };
  }, [api, noteId, sseTick]);

  // Scroll clicked inline comment thread into view
  useEffect(() => {
    if (!activeThreadId) return;
    const match = threads.find((t) => t.id === activeThreadId);
    if (match?.resolved_at && !showResolved) {
      setShowResolved(true);
    }
    setTimeout(() => {
      threadRefs.current[activeThreadId]?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }, 30);
  }, [activeThreadId, showResolved, threads]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (editingMsg) {
          e.preventDefault();
          setEditingMsg(null);
        } else {
          e.preventDefault();
          onClose();
        }
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [editingMsg, onClose]);

  const submitNew = async () => {
    const body = newBody.trim();
    if (!body) return;
    const anchorSnapshot = draftAnchor;
    try {
      const created = await api.createComment(noteId, {
        body,
        scope: anchorSnapshot?.anchorType ?? 'page',
        quote: anchorSnapshot?.quote,
        block_id: anchorSnapshot?.blockId,
        author: 'You',
      });
      setThreads((prev) => [created, ...prev]);
      setNewBody('');
      onThreadCreated?.(created, anchorSnapshot);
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

  const saveEditMessage = async () => {
    if (!editingMsg || !editingMsg.body.trim()) return;
    try {
      await api.editCommentMessage(editingMsg.id, editingMsg.body.trim());
      setEditingMsg(null);
      await reload();
    } catch (err) {
      pushToast({ kind: 'error', message: `Edit failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const toggleResolve = async (t: CommentThread) => {
    const nextResolved = !t.resolved_at;
    try {
      const updated = await api.resolveComment(t.id, nextResolved);
      setThreads((prev) => prev.map((x) => (x.id === t.id ? updated : x)));
      pushToast({
        kind: 'undo',
        message: nextResolved ? 'Thread resolved' : 'Thread reopened',
        onUndo: async () => {
          const rev = await api.resolveComment(t.id, !nextResolved);
          setThreads((prev) => prev.map((x) => (x.id === t.id ? rev : x)));
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Update failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const deleteThread = async (t: CommentThread) => {
    try {
      await api.deleteComment(t.id);
      setThreads((prev) => prev.filter((x) => x.id !== t.id));
      pushToast({ kind: 'info', message: 'Comment deleted' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const visible = threads.filter((t) => (showResolved ? true : !t.resolved_at));
  const openCount = threads.filter((t) => !t.resolved_at).length;

  return (
    <aside className="mote-glass-drawer mote-slide-in-right fixed top-[74px] right-[18px] bottom-[18px] z-30 flex w-[320px] flex-col overflow-hidden rounded-[24px]">
      <div className="flex items-center justify-between border-b border-[var(--mote-border)] py-[10px] pr-[12px] pl-[14px]">
        <div className="flex items-center gap-2 text-[15px] font-semibold text-[var(--mote-fg)]">
          <MessageSquare className="h-[15px] w-[15px]" />
          <span>Comments</span>
          {openCount > 0 && (
            <span className="rounded-full bg-[var(--mote-wash-subtle)] px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-[var(--mote-muted)]">
              {openCount}
            </span>
          )}
        </div>
        <button
          type="button"
          aria-label="Close comments"
          onClick={onClose}
          className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <X className="h-4 w-4" />
        </button>
      </div>

      {/* Compact single-row composer with circular 24x24 blue ↑ send button (1:1 main/comments_drawer.go) */}
      <div className="border-b border-[var(--mote-border)] px-[12px] py-[10px]">
        {draftAnchor?.quote && (
          <div className="mb-2 flex items-start justify-between gap-2 rounded-[8px] border-l-2 border-[var(--mote-comment-stroke)] bg-[var(--mote-comment-fill)] px-2.5 py-1.5 text-[11.5px]">
            <span className="line-clamp-2 text-[var(--mote-fg)]">“{draftAnchor.quote}”</span>
            <button type="button" onClick={onClearDraftAnchor} className="text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
              <X className="h-3 w-3" />
            </button>
          </div>
        )}
        {draftAnchor?.blockId && !draftAnchor.quote && (
          <div className="mb-2 flex items-center justify-between rounded-[8px] bg-[var(--mote-comment-fill)] px-2.5 py-1 text-[11.5px] text-[var(--mote-fg)]">
            <span>Block comment</span>
            <button type="button" onClick={onClearDraftAnchor} className="cursor-pointer">
              <X className="h-3 w-3" />
            </button>
          </div>
        )}
        <div className="flex items-end gap-1.5 rounded-[12px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] py-1.5 pr-1.5 pl-2.5 focus-within:border-[var(--mote-accent)]">
          <textarea
            rows={1}
            value={newBody}
            onChange={(e) => setNewBody(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                e.preventDefault();
                void submitNew();
              }
            }}
            placeholder={draftAnchor ? 'Add a comment on selection…' : 'Add a page comment…'}
            className="min-h-[24px] max-h-24 flex-1 resize-none bg-transparent py-0.5 text-[12.5px] leading-[18px] outline-none"
          />
          <button
            type="button"
            aria-label="Send comment"
            disabled={!newBody.trim()}
            onClick={() => void submitNew()}
            className="inline-flex h-[24px] w-[24px] shrink-0 items-center justify-center rounded-full bg-[var(--mote-accent)] text-white disabled:opacity-35 cursor-pointer"
          >
            <ArrowUp className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {/* Threads */}
      <div className="flex-1 space-y-2 overflow-y-auto p-[12px]">
        {loadError && (
          <div className="flex items-center justify-between rounded-[9px] border border-red-500/35 bg-red-500/10 px-2.5 py-2 text-xs text-red-600 dark:text-red-400">
            <span className="truncate">{loadError}</span>
            <button type="button" onClick={() => void reload()} className="ml-2 underline cursor-pointer">
              Retry
            </button>
          </div>
        )}
        {visible.length === 0 ? (
          <div className="py-10 text-center text-[12px] text-[var(--mote-muted)]">
            No comments yet.
          </div>
        ) : (
          visible.map((t) => {
            const isHighlighted = activeThreadId === t.id;
            return (
              <div
                key={t.id}
                ref={(el) => {
                  threadRefs.current[t.id] = el;
                }}
                onClick={() => onJumpToThread?.(t)}
                className={`cursor-pointer rounded-[9px] border p-[10px] text-[12.5px] transition-colors ${
                  isHighlighted
                    ? 'border-[var(--mote-comment-stroke)] bg-[var(--mote-comment-fill)]'
                    : t.resolved_at
                      ? 'border-[var(--mote-border)] opacity-60'
                      : 'border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] hover:border-[var(--mote-comment-stroke)]'
                }`}
              >
                <div className="mb-1.5 flex items-center justify-between gap-2">
                  <span className="rounded-full bg-[var(--mote-wash-subtle)] px-1.5 py-0.5 text-[10px] font-medium capitalize text-[var(--mote-muted)]">
                    {t.scope || 'page'}
                  </span>
                </div>
                {t.quote_text && (
                  <div className="mb-1.5 truncate border-l-2 border-[var(--mote-comment-stroke)] pl-2 text-[11.5px] text-[var(--mote-muted)]">
                    “{t.quote_text}”
                  </div>
                )}
                <div className="space-y-2">
                  {t.messages.map((m) => (
                    <div key={m.id} className="group/msg">
                      <div className="flex items-center justify-between text-[11px] text-[var(--mote-muted)]">
                        <span className="font-semibold text-[var(--mote-fg)]">{m.author || 'You'}</span>
                        <div className="flex items-center gap-1.5">
                          <button
                            type="button"
                            onClick={() => setEditingMsg({ id: m.id, body: m.body })}
                            className="opacity-0 transition-opacity group-hover/msg:opacity-100 hover:text-[var(--mote-accent)] cursor-pointer"
                          >
                            Edit
                          </button>
                          <span>{formatRelativeTime(m.created_at)}</span>
                        </div>
                      </div>
                      {editingMsg?.id === m.id ? (
                        <div className="mt-1 space-y-1">
                          <textarea
                            autoFocus
                            rows={2}
                            value={editingMsg.body}
                            onChange={(e) => setEditingMsg({ id: m.id, body: e.target.value })}
                            onKeyDown={(e) => {
                              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                                e.preventDefault();
                                void saveEditMessage();
                              }
                            }}
                            className="w-full resize-none rounded border border-[var(--mote-accent)] bg-[var(--mote-surface-solid)] p-1.5 text-xs outline-none"
                          />
                          <div className="flex justify-end gap-1.5">
                            <button type="button" onClick={() => setEditingMsg(null)} className="px-2 py-0.5 text-[11px] text-[var(--mote-muted)] cursor-pointer">
                              Cancel
                            </button>
                            <button type="button" onClick={() => void saveEditMessage()} className="rounded bg-[var(--mote-accent)] px-2 py-0.5 text-[11px] text-white cursor-pointer">
                              Save
                            </button>
                          </div>
                        </div>
                      ) : (
                        <p className="mt-0.5 whitespace-pre-wrap text-xs leading-relaxed">{m.body}</p>
                      )}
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
            );
          })
        )}
      </div>
    </aside>
  );
}

import { useEffect, useRef, useState } from 'react';
import { ArrowUp, CheckCircle2, MessageSquare, RotateCcw, Trash2, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { CommentThread } from '../types/mote';
import { formatRelativeTime, modKey } from '../utils/format';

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
  closing = false,
  onClearDraftAnchor,
  onThreadCreated,
  onJumpToThread,
  onClose,
}: {
  noteId: string;
  draftAnchor: DraftCommentAnchor | null;
  activeThreadId?: string | null;
  closing?: boolean;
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
  const resolvedCount = threads.length - openCount;

  return (
    <aside
      inert={closing || undefined}
      className={`mote-glass-drawer fixed top-[74px] right-[10px] bottom-[10px] z-30 flex w-[320px] flex-col overflow-hidden rounded-[14px] ${
        closing ? 'mote-slide-out-right' : 'mote-slide-in-right'
      }`}
    >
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
        <div className="flex items-center gap-1">
          {resolvedCount > 0 && (
            <button
              type="button"
              onClick={() => setShowResolved((v) => !v)}
              className={`rounded-full px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer ${
                showResolved
                  ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                  : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
              }`}
            >
              {showResolved ? 'Hide resolved' : `Resolved (${resolvedCount})`}
            </button>
          )}
          <button
            type="button"
            aria-label="Close comments"
            onClick={onClose}
            className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* Compact single-row composer with circular 24x24 blue ↑ send button (1:1 main/comments_drawer.go) */}
      <div className="border-b border-[var(--mote-border)] px-[12px] py-[10px]">
        {draftAnchor?.quote && (
          <div className="mb-2 flex items-start justify-between gap-2 rounded-[8px] border border-[var(--mote-comment-stroke)]/40 bg-[var(--mote-comment-fill)] px-2.5 py-1.5 text-[11.5px]">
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
        <div className="mote-field flex items-end gap-1.5 rounded-[13px] py-1.5 pr-1.5 pl-2.5">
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
            title={`Send comment (${modKey('CmdOrCtrl+↵')})`}
            disabled={!newBody.trim()}
            onClick={() => void submitNew()}
            className="mote-glass-accent inline-flex h-[24px] w-[24px] shrink-0 items-center justify-center rounded-full disabled:opacity-35 cursor-pointer"
          >
            <ArrowUp className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {/* Threads */}
      <div className="flex-1 space-y-2 overflow-y-auto p-[8px]">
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
            const isEditingThread = t.messages.some((m) => editingMsg?.id === m.id);
            return (
              <div
                key={t.id}
                ref={(el) => {
                  threadRefs.current[t.id] = el;
                }}
                onClick={() => {
                  if (!isEditingThread) onJumpToThread?.(t);
                }}
                className={`rounded-[8px] p-[10px] text-[12.5px] transition-[border-color,background-color,box-shadow] ${
                  isEditingThread
                    ? 'mote-glass-well cursor-default !border-[var(--mote-accent)]/40 ring-2 ring-[var(--mote-accent)]/12'
                    : isHighlighted
                      ? 'cursor-pointer border border-[var(--mote-comment-stroke)] bg-[var(--mote-comment-fill)]'
                      : t.resolved_at
                        ? 'mote-glass-well cursor-pointer opacity-60'
                        : 'mote-glass-well cursor-pointer hover:border-[var(--mote-comment-stroke)]'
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
                  {t.messages.map((m) => {
                    const isEditingThis = editingMsg?.id === m.id;
                    return (
                      <div key={m.id} className="group/msg">
                        <div className="flex h-[22px] items-center justify-between gap-2 text-[11px] text-[var(--mote-muted)]">
                          <span className="truncate font-semibold text-[var(--mote-fg)]">{m.author || 'You'}</span>
                          {isEditingThis ? (
                            <div className="flex shrink-0 items-center gap-1" onClick={(e) => e.stopPropagation()}>
                              <button
                                type="button"
                                title="Cancel editing (Esc)"
                                onClick={() => setEditingMsg(null)}
                                className="inline-flex h-[22px] items-center rounded-full px-2 text-[11px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                              >
                                Cancel
                              </button>
                              <button
                                type="button"
                                data-testid="comment-edit-save"
                                title={`Save changes (${modKey('CmdOrCtrl+↵')})`}
                                disabled={!editingMsg.body.trim()}
                                onClick={() => void saveEditMessage()}
                                className="mote-glass-accent inline-flex h-[22px] items-center gap-1 rounded-full px-2.5 text-[11px] font-medium disabled:opacity-40 cursor-pointer"
                              >
                                <span>Save</span>
                                <span className="text-[9.5px] opacity-80">{modKey('CmdOrCtrl+↵')}</span>
                              </button>
                            </div>
                          ) : (
                            <div className="flex shrink-0 items-center gap-1.5">
                              {!isEditingThread && (
                                <button
                                  type="button"
                                  title="Edit comment"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setEditingMsg({ id: m.id, body: m.body });
                                  }}
                                  className="opacity-0 transition-opacity group-hover/msg:opacity-100 focus:opacity-100 hover:text-[var(--mote-accent)] cursor-pointer"
                                >
                                  Edit
                                </button>
                              )}
                              <span>{formatRelativeTime(m.created_at)}</span>
                            </div>
                          )}
                        </div>
                        {isEditingThis ? (
                          <textarea
                            autoFocus
                            rows={3}
                            data-testid="comment-edit-input"
                            value={editingMsg.body}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => setEditingMsg({ id: m.id, body: e.target.value })}
                            onKeyDown={(e) => {
                              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                                e.preventDefault();
                                void saveEditMessage();
                              } else if (e.key === 'Escape') {
                                e.preventDefault();
                                e.stopPropagation();
                                setEditingMsg(null);
                              }
                            }}
                            placeholder="Edit comment…"
                            className="mote-field mt-1.5 w-full resize-none px-2.5 py-1.5 text-xs leading-relaxed text-[var(--mote-fg)] placeholder:text-[var(--mote-muted)]/60"
                          />
                        ) : (
                          <p className="mt-0.5 whitespace-pre-wrap text-xs leading-relaxed">{m.body}</p>
                        )}
                      </div>
                    );
                  })}
                </div>
                {!isEditingThread && (
                  <div className="mt-2 flex items-center gap-1" onClick={(e) => e.stopPropagation()}>
                    <div className="mote-field-pill flex h-[28px] min-w-0 flex-1 items-center gap-1 pr-1 pl-2.5">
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
                        className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
                      />
                      {(replyDrafts[t.id] || '').trim() && (
                        <button
                          type="button"
                          aria-label="Send reply"
                          onClick={() => void submitReply(t.id)}
                          className="mote-glass-accent inline-flex h-[20px] w-[20px] shrink-0 items-center justify-center rounded-full cursor-pointer"
                        >
                          <ArrowUp className="h-3 w-3" />
                        </button>
                      )}
                    </div>
                    <button
                      type="button"
                      title={t.resolved_at ? 'Reopen thread' : 'Resolve thread'}
                      onClick={(e) => {
                        e.stopPropagation();
                        void toggleResolve(t);
                      }}
                      className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-emerald-500 cursor-pointer"
                    >
                      {t.resolved_at ? <RotateCcw className="h-3.5 w-3.5" /> : <CheckCircle2 className="h-3.5 w-3.5" />}
                    </button>
                    <button
                      type="button"
                      title="Delete thread"
                      onClick={(e) => {
                        e.stopPropagation();
                        void deleteThread(t);
                      }}
                      className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-red-500/10 hover:text-red-500 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>
    </aside>
  );
}

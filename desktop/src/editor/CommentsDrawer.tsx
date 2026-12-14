import React, { useEffect, useRef, useState } from 'react';
import { CheckCircle2, Crosshair, MessageSquare, RotateCcw, Send, Trash2, X } from 'lucide-react';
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
    <aside className="mote-glass-drawer mote-slide-in-right fixed top-[62px] right-[14px] bottom-[14px] z-30 flex w-80 flex-col overflow-hidden rounded-[24px]">
      <div className="flex items-center justify-between border-b border-[var(--mote-border)] px-3.5 py-2.5">
        <div className="flex items-center gap-2 text-sm font-semibold">
          <MessageSquare className="h-4 w-4 text-[var(--mote-amber)]" />
          <span>Comments</span>
          <span className="rounded-full bg-[var(--mote-amber-soft)] px-1.5 py-0.5 text-[11px] text-[var(--mote-amber)]">
            {openCount}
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
          placeholder={draftAnchor ? 'Add a comment on selection… (⌘↵)' : 'Add a page comment… (⌘↵)'}
          className="w-full resize-none rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-2 text-xs outline-none focus:border-[var(--mote-accent)]"
        />
        <div className="mt-1.5 flex items-center justify-between">
          <span className="text-[10px] uppercase tracking-wider text-[var(--mote-muted)]">
            {draftAnchor?.anchorType === 'inline'
              ? 'Inline'
              : draftAnchor?.anchorType === 'block'
                ? 'Block'
                : 'Page comment'}
          </span>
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
        {loadError && (
          <div className="flex items-center justify-between rounded-lg border border-red-500/35 bg-red-500/10 px-2.5 py-2 text-xs text-red-600 dark:text-red-400">
            <span className="truncate">{loadError}</span>
            <button type="button" onClick={() => void reload()} className="ml-2 underline cursor-pointer">
              Retry
            </button>
          </div>
        )}
        {visible.length === 0 ? (
          <div className="py-10 text-center text-xs text-[var(--mote-muted)]">
            No {showResolved ? '' : 'open '}comments yet.
          </div>
        ) : (
          visible.map((t) => {
            const isHighlighted = activeThreadId === t.id;
            const canJump = Boolean(onJumpToThread && (t.scope === 'inline' || t.scope === 'block' || t.quote_text));
            return (
              <div
                key={t.id}
                ref={(el) => {
                  threadRefs.current[t.id] = el;
                }}
                className={`rounded-xl border p-2.5 text-xs transition-colors ${
                  isHighlighted
                    ? 'border-[var(--mote-amber)] bg-[var(--mote-amber-soft)]/50 ring-1 ring-[var(--mote-amber)]'
                    : t.resolved_at
                      ? 'border-[var(--mote-border)] opacity-65'
                      : 'border-[var(--mote-border-strong)] bg-[var(--mote-card)]'
                }`}
              >
                <div className="mb-1 flex items-center justify-between gap-2">
                  <span className="rounded bg-zinc-500/10 px-1.5 py-0.5 text-[10px] font-medium capitalize text-[var(--mote-muted)]">
                    {t.scope || 'page'}
                  </span>
                  {canJump && (
                    <button
                      type="button"
                      onClick={() => onJumpToThread?.(t)}
                      title="Jump to anchored text in document"
                      className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                    >
                      <Crosshair className="h-3 w-3" />
                      Jump
                    </button>
                  )}
                </div>
                {t.quote_text && (
                  <button
                    type="button"
                    onClick={() => onJumpToThread?.(t)}
                    className="mb-1.5 block w-full truncate border-l-2 border-[var(--mote-amber)] pl-2 text-left text-[11px] italic text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    “{t.quote_text}”
                  </button>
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

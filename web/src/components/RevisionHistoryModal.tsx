import { Clock, Eye, GitCompare, History, RotateCcw, X } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  computeLineDiff,
  summarizeLineDiff,
  type NoteDetail,
  type NoteRevisionDetail,
  type NoteRevisionSummary,
} from '../core';
import { useMote } from '../hooks/moteContext';
import { formatFullDateTime, formatRelativeTime, getOptionBadgeClass } from './ui/utils';

export interface RevisionHistoryModalProps {
  open: boolean;
  noteId: string;
  currentTitle: string;
  currentPlainText: string;
  onRestored: (restored: NoteDetail) => void;
  onClose: () => void;
}

type ViewMode = 'diff' | 'preview';

function getReasonBadge(reason: string): { label: string; badgeClass: string } {
  if (reason === 'before_restore') {
    return { label: '恢复前备份', badgeClass: getOptionBadgeClass('amber') };
  }
  if (reason === 'auto') {
    return { label: '自动快照', badgeClass: getOptionBadgeClass('slate') };
  }
  return { label: reason || '快照', badgeClass: getOptionBadgeClass('slate') };
}

export function RevisionHistoryModal({
  open,
  noteId,
  currentTitle,
  currentPlainText,
  onRestored,
  onClose,
}: RevisionHistoryModalProps) {
  const { api, markLocalNoteWrite, refreshWorkspace, pushToast } = useMote();

  const [revisions, setRevisions] = useState<NoteRevisionSummary[]>([]);
  const [loadingList, setLoadingList] = useState(false);
  const [listError, setListError] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [detailCache, setDetailCache] = useState<Record<string, NoteRevisionDetail>>({});
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [viewMode, setViewMode] = useState<ViewMode>('diff');
  const [restoring, setRestoring] = useState(false);

  const detailCacheRef = useRef(detailCache);
  detailCacheRef.current = detailCache;

  // Load revision timeline on open
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setLoadingList(true);
    setListError(null);
    setDetailCache({});
    setViewMode('diff');

    void api
      .listNoteRevisions(noteId)
      .then((list) => {
        if (cancelled) return;
        setRevisions(list);
        setSelectedId(list[0]?.id ?? null);
        setLoadingList(false);
      })
      .catch((err) => {
        if (cancelled) return;
        setRevisions([]);
        setSelectedId(null);
        setListError(err instanceof Error ? err.message : '加载版本历史失败');
        setLoadingList(false);
      });

    return () => {
      cancelled = true;
    };
  }, [open, noteId, api]);

  // Fetch selected revision detail (cached per modal session)
  useEffect(() => {
    if (!open || !selectedId) return;
    if (detailCacheRef.current[selectedId]) {
      setLoadingDetail(false);
      return;
    }

    let cancelled = false;
    setLoadingDetail(true);
    void api
      .getNoteRevision(noteId, selectedId)
      .then((revDetail) => {
        if (cancelled) return;
        setDetailCache((prev) => ({ ...prev, [selectedId]: revDetail }));
        setLoadingDetail(false);
      })
      .catch(() => {
        if (cancelled) return;
        setLoadingDetail(false);
      });

    return () => {
      cancelled = true;
    };
  }, [open, noteId, selectedId, api]);

  // Escape closes modal
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !restoring) {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, restoring, onClose]);

  const selectedSummary = useMemo(
    () => revisions.find((r) => r.id === selectedId) ?? null,
    [revisions, selectedId],
  );
  const selectedDetail = selectedId ? detailCache[selectedId] ?? null : null;

  const snapshotTitle = selectedDetail?.title ?? selectedSummary?.title ?? '';
  const snapshotText = selectedDetail?.plain_text ?? selectedSummary?.plain_text ?? '';

  const diffLines = useMemo(
    () => computeLineDiff(snapshotText, currentPlainText),
    [snapshotText, currentPlainText],
  );
  const diffSummary = useMemo(() => summarizeLineDiff(diffLines), [diffLines]);
  const titleChanged = snapshotTitle !== currentTitle;
  const hasAnyDiff = titleChanged || diffSummary.added > 0 || diffSummary.removed > 0;

  if (!open) return null;

  const handleRestore = async () => {
    if (!selectedSummary || restoring) return;
    setRestoring(true);
    try {
      markLocalNoteWrite(noteId);
      const restored = await api.restoreNoteRevision(noteId, selectedSummary.id);
      onRestored(restored);
      await refreshWorkspace();
      pushToast({
        tone: 'success',
        title: '已恢复历史版本',
        description: `已恢复至 ${formatFullDateTime(selectedSummary.created_at)}，恢复前内容已自动备份。`,
      });
      onClose();
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '恢复版本失败',
        description: err instanceof Error ? err.message : undefined,
      });
    } finally {
      setRestoring(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[1px]"
      onClick={() => !restoring && onClose()}
      data-testid="revision-history-backdrop"
    >
      <div
        role="dialog"
        aria-label="版本历史"
        data-testid="revision-history-modal"
        className="mote-popover flex h-[78dvh] max-h-[680px] w-full max-w-4xl flex-col overflow-hidden rounded-[16px]"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="flex shrink-0 items-center justify-between gap-3 border-b border-[var(--border-faint)] px-5 py-3.5">
          <div className="flex min-w-0 items-center gap-2">
            <History className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-70" />
            <h2 className="text-sm font-medium text-[var(--text-primary)]">版本历史</h2>
            {currentTitle.trim() && (
              <span className="truncate text-xs text-[var(--text-muted)]">
                · {currentTitle.trim()}
              </span>
            )}
          </div>
          <button
            type="button"
            disabled={restoring}
            onClick={onClose}
            aria-label="关闭版本历史"
            className="rounded-[8px] p-1 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-40"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Body */}
        {loadingList ? (
          <div className="flex flex-1 items-center justify-center text-xs text-[var(--text-muted)]">
            正在读取本地历史快照…
          </div>
        ) : listError ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-xs text-[var(--danger)]">
            <span>{listError}</span>
          </div>
        ) : revisions.length === 0 ? (
          <div
            data-testid="revision-empty-state"
            className="flex flex-1 flex-col items-center justify-center gap-2 px-8 text-center"
          >
            <Clock className="h-6 w-6 text-[var(--text-muted)] opacity-45" strokeWidth={1.6} />
            <p className="text-sm font-medium text-[var(--text-primary)]">暂无历史版本</p>
            <p className="max-w-sm text-xs leading-relaxed text-[var(--text-muted)]">
              编辑文档时，Mote 会每 5 分钟在本地静默保存一次快照，无需手动备份。
            </p>
          </div>
        ) : (
          <div className="flex min-h-0 flex-1 flex-col sm:flex-row">
            {/* Left timeline */}
            <aside
              aria-label="历史快照时间轴"
              className="flex max-h-48 shrink-0 flex-col border-b border-[var(--border-faint)] bg-[var(--bg-subtle)]/45 sm:max-h-none sm:w-72 sm:border-b-0 sm:border-r"
            >
              <div className="flex items-center justify-between px-4 py-2.5 text-[11px] text-[var(--text-muted)]">
                <span>共 {revisions.length} 个快照</span>
                <span>按时间倒序</span>
              </div>
              <div className="flex-1 space-y-1 overflow-y-auto px-2 pb-3 mote-scroll">
                {revisions.map((rev) => {
                  const active = rev.id === selectedId;
                  const reasonInfo = getReasonBadge(rev.reason);
                  const preview = (rev.excerpt || rev.plain_text || '').trim();
                  return (
                    <button
                      key={rev.id}
                      type="button"
                      data-testid={`revision-item-${rev.id}`}
                      onClick={() => setSelectedId(rev.id)}
                      className={`flex w-full flex-col gap-1 rounded-[10px] px-3 py-2.5 text-left transition-colors ${
                        active
                          ? 'bg-[var(--bg-paper)] mote-frame'
                          : 'hover:bg-[var(--bg-hover)]'
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-xs font-medium tabular-nums text-[var(--text-primary)]">
                          {formatFullDateTime(rev.created_at)}
                        </span>
                        <span
                          className={`shrink-0 rounded-full px-1.5 py-0.5 text-[10px] leading-none ${reasonInfo.badgeClass}`}
                        >
                          {reasonInfo.label}
                        </span>
                      </div>
                      <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
                        <span className="truncate">{rev.title || '无标题'}</span>
                        <span className="shrink-0">{formatRelativeTime(rev.created_at)}</span>
                      </div>
                      <p className="line-clamp-2 text-[11px] leading-relaxed text-[var(--text-secondary)]">
                        {preview || '空白内容'}
                      </p>
                    </button>
                  );
                })}
              </div>
            </aside>

            {/* Right diff / preview panel */}
            <section className="flex min-h-0 min-w-0 flex-1 flex-col bg-[var(--bg-paper)]">
              {/* Sub-header toolbar */}
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--border-faint)] px-5 py-2.5">
                <div className="flex items-center gap-2.5">
                  <div
                    role="tablist"
                    aria-label="查看模式"
                    className="inline-flex rounded-[10px] bg-[var(--bg-subtle)] p-0.5 text-xs"
                  >
                    <button
                      type="button"
                      role="tab"
                      aria-selected={viewMode === 'diff'}
                      data-testid="revision-mode-diff"
                      onClick={() => setViewMode('diff')}
                      className={`inline-flex items-center gap-1 rounded-[8px] px-2.5 py-1 transition-colors ${
                        viewMode === 'diff'
                          ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                          : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                      }`}
                    >
                      <GitCompare className="h-3.5 w-3.5 opacity-70" />
                      对比当前
                    </button>
                    <button
                      type="button"
                      role="tab"
                      aria-selected={viewMode === 'preview'}
                      data-testid="revision-mode-preview"
                      onClick={() => setViewMode('preview')}
                      className={`inline-flex items-center gap-1 rounded-[8px] px-2.5 py-1 transition-colors ${
                        viewMode === 'preview'
                          ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                          : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                      }`}
                    >
                      <Eye className="h-3.5 w-3.5 opacity-70" />
                      完整快照预览
                    </button>
                  </div>

                  {viewMode === 'diff' && (
                    <div className="flex items-center gap-1.5 text-[11px]">
                      {hasAnyDiff ? (
                        <>
                          <span className="text-[var(--text-muted)]">快照 → 当前</span>
                          {diffSummary.removed > 0 && (
                            <span
                              className="rounded px-1.5 py-0.5 font-mono"
                              style={{
                                backgroundColor: 'var(--diff-del-bg)',
                                color: 'var(--diff-del-text)',
                              }}
                            >
                              -{diffSummary.removed}
                            </span>
                          )}
                          {diffSummary.added > 0 && (
                            <span
                              className="rounded px-1.5 py-0.5 font-mono"
                              style={{
                                backgroundColor: 'var(--diff-add-bg)',
                                color: 'var(--diff-add-text)',
                              }}
                            >
                              +{diffSummary.added}
                            </span>
                          )}
                        </>
                      ) : (
                        <span className="text-[var(--text-muted)]">与当前版本一致</span>
                      )}
                    </div>
                  )}
                </div>

                <button
                  type="button"
                  disabled={!selectedSummary || restoring}
                  onClick={() => void handleRestore()}
                  data-testid="revision-restore-btn"
                  className="inline-flex items-center gap-1.5 rounded-[10px] bg-[var(--text-primary)] px-3 py-1.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88 disabled:opacity-45"
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  {restoring ? '正在恢复…' : '恢复此版本'}
                </button>
              </div>

              {/* Content area */}
              <div className="flex-1 overflow-y-auto px-5 py-4 mote-scroll">
                {loadingDetail && !selectedDetail ? (
                  <div className="py-12 text-center text-xs text-[var(--text-muted)]">
                    正在加载快照内容…
                  </div>
                ) : viewMode === 'diff' ? (
                  <div className="space-y-3" data-testid="revision-diff-view">
                    {titleChanged && (
                      <div className="overflow-hidden rounded-[10px] mote-frame">
                        <div className="border-b border-[var(--border-faint)] bg-[var(--bg-subtle)] px-3 py-1 text-[11px] font-medium text-[var(--text-muted)]">
                          标题变更
                        </div>
                        <div className="font-mono text-xs leading-relaxed">
                          <div
                            className="flex gap-2 px-3 py-1"
                            style={{
                              backgroundColor: 'var(--diff-del-bg)',
                              color: 'var(--diff-del-text)',
                            }}
                          >
                            <span className="w-3 shrink-0 select-none font-semibold">-</span>
                            <span className="break-words">{snapshotTitle || '（无标题）'}</span>
                          </div>
                          <div
                            className="flex gap-2 px-3 py-1"
                            style={{
                              backgroundColor: 'var(--diff-add-bg)',
                              color: 'var(--diff-add-text)',
                            }}
                          >
                            <span className="w-3 shrink-0 select-none font-semibold">+</span>
                            <span className="break-words">{currentTitle || '（无标题）'}</span>
                          </div>
                        </div>
                      </div>
                    )}

                    {diffLines.length === 0 ? (
                      <div className="py-12 text-center text-xs text-[var(--text-muted)]">
                        快照与当前正文均为空白
                      </div>
                    ) : (
                      <div className="overflow-hidden rounded-[10px] mote-frame font-mono text-xs leading-[1.65]">
                        {diffLines.map((line, idx) => {
                          const isAdded = line.kind === 'added';
                          const isRemoved = line.kind === 'removed';
                          return (
                            <div
                              key={`${line.kind}-${line.oldLine ?? 'n'}-${line.newLine ?? 'n'}-${idx}`}
                              data-diff-kind={line.kind}
                              style={
                                isAdded
                                  ? {
                                      backgroundColor: 'var(--diff-add-bg)',
                                      color: 'var(--diff-add-text)',
                                    }
                                  : isRemoved
                                    ? {
                                        backgroundColor: 'var(--diff-del-bg)',
                                        color: 'var(--diff-del-text)',
                                      }
                                    : undefined
                              }
                              className={`flex items-start gap-2 px-3 py-0.5 ${
                                !isAdded && !isRemoved ? 'text-[var(--text-secondary)]' : ''
                              }`}
                            >
                              <span className="w-7 shrink-0 select-none text-right text-[10px] tabular-nums opacity-45">
                                {line.oldLine ?? ''}
                              </span>
                              <span className="w-7 shrink-0 select-none text-right text-[10px] tabular-nums opacity-45">
                                {line.newLine ?? ''}
                              </span>
                              <span className="w-3 shrink-0 select-none font-semibold">
                                {isAdded ? '+' : isRemoved ? '-' : ' '}
                              </span>
                              <span className="min-w-0 flex-1 whitespace-pre-wrap break-words">
                                {line.text || '\u00a0'}
                              </span>
                            </div>
                          );
                        })}
                      </div>
                    )}
                  </div>
                ) : (
                  <div className="mx-auto max-w-[660px] py-2" data-testid="revision-preview-view">
                    <div className="mb-4 flex items-center gap-2 text-[11px] text-[var(--text-muted)]">
                      {selectedSummary && (
                        <>
                          <span>快照时间：{formatFullDateTime(selectedSummary.created_at)}</span>
                          <span>·</span>
                          <span>{getReasonBadge(selectedSummary.reason).label}</span>
                        </>
                      )}
                    </div>
                    <h3 className="mb-4 text-2xl font-medium tracking-[-0.015em] text-[var(--text-primary)]">
                      {snapshotTitle || '无标题'}
                    </h3>
                    {snapshotText.trim() ? (
                      <div className="whitespace-pre-wrap text-[14px] leading-[1.75] text-[var(--text-primary)]">
                        {snapshotText}
                      </div>
                    ) : (
                      <div className="py-8 text-xs text-[var(--text-muted)]">该快照正文为空白</div>
                    )}
                  </div>
                )}
              </div>
            </section>
          </div>
        )}
      </div>
    </div>
  );
}

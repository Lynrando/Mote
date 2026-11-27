import {
  Folder,
  PanelLeftOpen,
  PenTool,
  Pencil,
  Plus,
  Search,
  Star,
  Trash2,
} from 'lucide-react';
import { useMemo, useRef, useState } from 'react';
import type { WhiteboardSummary } from '../core';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { svgToDataUrl } from '../whiteboard';
import { NavHistoryButtons, type NavHistoryButtonsProps } from './ui/NavHistoryButtons';
import { formatRelativeTime } from './ui/utils';

export interface WhiteboardsViewProps {
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  historyControls?: NavHistoryButtonsProps;
  onExpandSidebar: () => void;
  onOpenWhiteboard: (whiteboardId: string) => void;
  onCreateWhiteboard: (opts?: { folderId?: string | null; title?: string }) => void;
}

export function WhiteboardsView({
  workspace,
  sidebarCollapsed,
  historyControls,
  onExpandSidebar,
  onOpenWhiteboard,
  onCreateWhiteboard,
}: WhiteboardsViewProps) {
  const { api, isDesktop, refreshWorkspace, pushToast } = useMote();
  const [query, setQuery] = useState('');
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState('');
  const renameCancelledRef = useRef(false);

  const filteredWhiteboards = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return workspace.standaloneWhiteboards;
    return workspace.standaloneWhiteboards.filter((wb) => {
      const title = (wb.title || '未命名白板').toLowerCase();
      const folderName = wb.folder_id
        ? (workspace.folderPathById.get(wb.folder_id) ?? '').toLowerCase()
        : '';
      return title.includes(q) || folderName.includes(q);
    });
  }, [workspace.standaloneWhiteboards, workspace.folderPathById, query]);

  const startRename = (wb: WhiteboardSummary) => {
    renameCancelledRef.current = false;
    setRenamingId(wb.id);
    setRenameDraft(wb.title || '');
  };

  const commitRename = async () => {
    if (renameCancelledRef.current) {
      renameCancelledRef.current = false;
      setRenamingId(null);
      return;
    }
    const targetId = renamingId;
    const nextTitle = renameDraft.trim();
    setRenamingId(null);
    if (!targetId) return;
    try {
      await api.patchWhiteboard(targetId, { title: nextTitle || '未命名白板' });
      await refreshWorkspace();
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '重命名白板失败',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  const handleTogglePin = async (wb: WhiteboardSummary) => {
    try {
      await api.patchWhiteboard(wb.id, { pinned: !wb.pinned });
      await refreshWorkspace();
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '更新置顶状态失败',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  const handleDelete = async (wb: WhiteboardSummary) => {
    try {
      await api.deleteWhiteboard(wb.id);
      await refreshWorkspace();
      pushToast({
        tone: 'info',
        title: `白板「${wb.title || '未命名白板'}」已移至回收站`,
        actionLabel: '撤销',
        onAction: () => {
          void api.restoreWhiteboard(wb.id).then(() => refreshWorkspace());
        },
      });
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '删除白板失败',
        description: err instanceof Error ? err.message : undefined,
      });
    }
  };

  return (
    <div className="flex h-full flex-col" data-testid="whiteboards-view">
      {/* Frameless Quiet Header */}
      <header
        className={`flex shrink-0 items-center justify-between gap-3 px-6 ${
          isDesktop ? 'mote-drag-region h-14 pt-2' : 'h-14'
        }`}
      >
        <div className="mote-no-drag flex min-w-0 items-center gap-2">
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              title="展开侧栏 (⌘\)"
              aria-label="展开侧栏"
              className="flex h-8 w-8 items-center justify-center rounded-[10px] text-[var(--icon-primary)] opacity-70 hover:bg-[var(--bg-hover)] hover:opacity-100"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          {historyControls && <NavHistoryButtons {...historyControls} />}
          <PenTool className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-70" strokeWidth={1.7} />
          <h1 className="truncate text-[15px] font-medium text-[var(--text-primary)]">白板</h1>
          {workspace.standaloneWhiteboards.length > 0 && (
            <span className="rounded-full bg-[var(--bg-subtle)] px-2 py-0.5 text-[11px] tabular-nums text-[var(--text-muted)]">
              {workspace.standaloneWhiteboards.length}
            </span>
          )}
        </div>

        <div className="mote-no-drag flex items-center gap-2">
          {workspace.standaloneWhiteboards.length > 3 && (
            <div className="relative hidden sm:block">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--text-muted)]" />
              <input
                type="text"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="筛选白板…"
                aria-label="筛选白板"
                className="h-8 w-44 rounded-[10px] bg-[var(--bg-subtle)] pl-8 pr-2.5 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none focus:ring-1 focus:ring-[var(--accent)]"
              />
            </div>
          )}

          <button
            type="button"
            data-testid="new-whiteboard-btn"
            onClick={() => onCreateWhiteboard()}
            className="inline-flex h-8 items-center gap-1.5 rounded-[10px] bg-[var(--text-primary)] px-3 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-90"
          >
            <Plus className="h-3.5 w-3.5" strokeWidth={2} />
            <span>新建白板</span>
          </button>
        </div>
      </header>

      {/* Gallery Body */}
      <div className="flex-1 overflow-y-auto px-6 pb-16 pt-3 mote-scroll">
        <div className="mx-auto w-full max-w-[1160px]">
          {workspace.standaloneWhiteboards.length === 0 ? (
            <div className="mx-auto mt-16 flex max-w-md flex-col items-center rounded-[18px] bg-[var(--bg-subtle)]/65 px-8 py-12 text-center mote-frame">
              <div className="flex h-12 w-12 items-center justify-center rounded-[14px] bg-[var(--bg-paper)] text-[var(--icon-primary)] opacity-75 mote-frame">
                <PenTool className="h-5 w-5" strokeWidth={1.65} />
              </div>
              <h2 className="mt-4 text-sm font-medium text-[var(--text-primary)]">
                开启你的第一块无限白板
              </h2>
              <p className="mt-1.5 text-xs leading-relaxed text-[var(--text-secondary)]">
                自由绘制草图、梳理架构流程、摆放便签，或直接把 Mote 笔记拖入画布建立视觉空间联系。
              </p>
              <button
                type="button"
                data-testid="empty-new-whiteboard-btn"
                onClick={() => onCreateWhiteboard()}
                className="mt-5 inline-flex items-center gap-1.5 rounded-[10px] bg-[var(--text-primary)] px-4 py-2 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-90"
              >
                <Plus className="h-3.5 w-3.5" />
                新建白板
              </button>
            </div>
          ) : filteredWhiteboards.length === 0 ? (
            <div className="py-20 text-center text-xs text-[var(--text-muted)]">
              未找到匹配「{query.trim()}」的白板
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
              {filteredWhiteboards.map((wb) => {
                const displayTitle = wb.title.trim() || '未命名白板';
                const thumbUrl = wb.thumbnail_svg ? svgToDataUrl(wb.thumbnail_svg) : '';
                const folderPath = wb.folder_id
                  ? workspace.folderPathById.get(wb.folder_id) ?? ''
                  : '';
                const isRenaming = renamingId === wb.id;

                return (
                  <div
                    key={wb.id}
                    data-testid={`whiteboard-card-${wb.id}`}
                    className="mote-paper-card group relative flex flex-col overflow-hidden rounded-[14px]"
                  >
                    {/* Preview Surface */}
                    <button
                      type="button"
                      onClick={() => onOpenWhiteboard(wb.id)}
                      aria-label={`打开白板 ${displayTitle}`}
                      className="relative flex aspect-[16/10] w-full items-center justify-center overflow-hidden border-b border-[var(--border-faint)] bg-[#f7f7f8] p-3 text-left dark:bg-[#18181a]"
                      style={{
                        backgroundImage:
                          'radial-gradient(circle, rgba(120,124,132,0.18) 1px, transparent 1px)',
                        backgroundSize: '18px 18px',
                      }}
                    >
                      {thumbUrl ? (
                        <img
                          src={thumbUrl}
                          alt={`${displayTitle} 缩略图`}
                          draggable={false}
                          className="h-full w-full object-contain transition-transform duration-200 group-hover:scale-[1.02] dark:invert-[0.88] dark:hue-rotate-180 dark:brightness-95 dark:contrast-[1.04]"
                        />
                      ) : (
                        <div className="flex flex-col items-center gap-1.5 text-[var(--text-muted)]/60">
                          <PenTool className="h-5 w-5" strokeWidth={1.5} />
                          <span className="text-[11px]">空白画布</span>
                        </div>
                      )}
                    </button>

                    {/* Hover Quick Actions */}
                    <div className="absolute right-2.5 top-2.5 flex items-center gap-1 rounded-[9px] bg-[var(--bg-elevated)]/90 p-0.5 opacity-0 backdrop-blur-sm transition-opacity group-hover:opacity-100 focus-within:opacity-100 mote-frame">
                      <button
                        type="button"
                        title={wb.pinned ? '取消置顶' : '置顶白板'}
                        aria-label={wb.pinned ? '取消置顶' : '置顶白板'}
                        data-testid={`wb-card-pin-${wb.id}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          void handleTogglePin(wb);
                        }}
                        className={`flex h-6 w-6 items-center justify-center rounded-[7px] transition-colors hover:bg-[var(--bg-hover)] ${
                          wb.pinned ? 'text-[var(--accent)]' : 'text-[var(--text-muted)]'
                        }`}
                      >
                        <Star className={`h-3.5 w-3.5 ${wb.pinned ? 'fill-current' : ''}`} />
                      </button>
                      <button
                        type="button"
                        title="重命名"
                        aria-label="重命名白板"
                        data-testid={`wb-card-rename-${wb.id}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          startRename(wb);
                        }}
                        className="flex h-6 w-6 items-center justify-center rounded-[7px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        title="移至回收站"
                        aria-label="删除白板"
                        data-testid={`wb-card-delete-${wb.id}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          void handleDelete(wb);
                        }}
                        className="flex h-6 w-6 items-center justify-center rounded-[7px] text-[var(--text-muted)] transition-colors hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>

                    {/* Pinned Indicator Badge when not hovered */}
                    {wb.pinned && (
                      <div className="pointer-events-none absolute left-2.5 top-2.5 flex h-5 w-5 items-center justify-center rounded-full bg-[var(--bg-elevated)]/85 text-[var(--accent)] backdrop-blur-xs mote-frame">
                        <Star className="h-3 w-3 fill-current" />
                      </div>
                    )}

                    {/* Card Footer */}
                    <div className="flex flex-1 flex-col justify-between gap-1.5 px-3.5 py-2.5">
                      {isRenaming ? (
                        <input
                          autoFocus
                          type="text"
                          value={renameDraft}
                          aria-label="重命名白板输入"
                          data-testid={`wb-card-rename-input-${wb.id}`}
                          onFocus={(e) => e.currentTarget.select()}
                          onChange={(e) => setRenameDraft(e.target.value)}
                          onBlur={() => void commitRename()}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                              e.preventDefault();
                              void commitRename();
                            } else if (e.key === 'Escape') {
                              e.preventDefault();
                              renameCancelledRef.current = true;
                              setRenamingId(null);
                            }
                          }}
                          className="w-full rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-xs font-medium text-[var(--text-primary)] outline-none ring-1 ring-[var(--accent)]"
                        />
                      ) : (
                        <button
                          type="button"
                          onClick={() => onOpenWhiteboard(wb.id)}
                          className="truncate text-left text-[13.5px] font-medium text-[var(--text-primary)] hover:text-[var(--accent)]"
                        >
                          {displayTitle}
                        </button>
                      )}

                      <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
                        <div className="flex min-w-0 items-center gap-1.5">
                          <span className="shrink-0 tabular-nums">{wb.element_count} 个元素</span>
                          {folderPath && (
                            <span className="inline-flex min-w-0 items-center gap-0.5 truncate rounded-[5px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px]">
                              <Folder className="h-2.5 w-2.5 shrink-0" />
                              <span className="truncate">{folderPath}</span>
                            </span>
                          )}
                        </div>
                        <span className="shrink-0">{formatRelativeTime(wb.updated_at)}</span>
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

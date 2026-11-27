import { FileText, Folder, PanelLeftOpen, PenTool, RotateCcw, Trash2 } from 'lucide-react';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { NavHistoryButtons, type NavHistoryButtonsProps } from './ui/NavHistoryButtons';
import { formatRelativeTime, getNoteDisplayTitle } from './ui/utils';

interface TrashViewProps {
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  historyControls?: NavHistoryButtonsProps;
  onExpandSidebar: () => void;
  onOpenNote: (noteId: string) => void;
  onOpenWhiteboard?: (whiteboardId: string) => void;
}

export function TrashView({
  workspace,
  sidebarCollapsed,
  historyControls,
  onExpandSidebar,
  onOpenNote,
  onOpenWhiteboard,
}: TrashViewProps) {
  const { api, isDesktop, refreshWorkspace, pushToast } = useMote();

  const isEmpty =
    workspace.deletedFolders.length === 0 &&
    workspace.deletedNotes.length === 0 &&
    workspace.deletedWhiteboards.length === 0;

  return (
    <div className="flex h-full flex-col" data-testid="trash-view">
      {/* Frameless header — ZERO border-b */}
      <header
        className={`flex shrink-0 items-center justify-between px-6 ${
          isDesktop ? 'mote-drag-region h-14 pt-2' : 'h-14'
        }`}
      >
        <div className="mote-no-drag flex items-center gap-2">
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
          <Trash2 className="h-4 w-4 text-[var(--icon-primary)] opacity-65" />
          <h1 className="text-[15px] font-medium text-[var(--text-primary)]">回收站</h1>
        </div>
        <span className="mote-no-drag text-xs text-[var(--text-muted)]">可随时还原或彻底清除</span>
      </header>

      <div className="flex-1 overflow-y-auto px-6 pb-16 pt-4 mote-scroll">
        <div className="mx-auto w-full max-w-[780px] space-y-6">
          {isEmpty ? (
            <div className="py-20 text-center text-sm text-[var(--text-muted)]">回收站是空的</div>
          ) : (
            <>
              {workspace.deletedFolders.length > 0 && (
                <section>
                  <div className="mb-2 flex items-center justify-between">
                    <h2 className="text-xs font-medium text-[var(--text-muted)]">
                      已删除的目录（{workspace.deletedFolders.length}）
                    </h2>
                    <span className="text-[11px] text-[var(--text-muted)]">
                      还原后，原目录内未移动的文档将自动重新归位
                    </span>
                  </div>
                  <ul className="divide-y divide-[var(--border-faint)] rounded-[14px] bg-[var(--bg-subtle)]/60 mote-frame">
                    {workspace.deletedFolders.map((folder) => (
                      <li
                        key={folder.id}
                        className="flex items-center justify-between gap-3 px-4 py-3"
                      >
                        <div className="flex min-w-0 items-center gap-2.5">
                          <Folder className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
                          <div className="min-w-0">
                            <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                              {folder.name}
                            </div>
                            {folder.deleted_at && (
                              <div className="text-[11px] text-[var(--text-muted)]">
                                删除于 {formatRelativeTime(folder.deleted_at)}
                              </div>
                            )}
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={async () => {
                            await api.restoreFolder(folder.id);
                            await refreshWorkspace();
                            pushToast({
                              tone: 'success',
                              title: `已还原目录「${folder.name}」`,
                            });
                          }}
                          className="inline-flex shrink-0 items-center gap-1 rounded-[8px] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] mote-frame transition-colors hover:bg-[var(--text-primary)] hover:text-[var(--bg-paper)]"
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          还原目录
                        </button>
                      </li>
                    ))}
                  </ul>
                </section>
              )}

              {workspace.deletedNotes.length > 0 && (
                <section>
                  <h2 className="mb-2 text-xs font-medium text-[var(--text-muted)]">
                    已删除的文档（{workspace.deletedNotes.length}）
                  </h2>
                  <ul className="divide-y divide-[var(--border-faint)] rounded-[14px] bg-[var(--bg-subtle)]/60 mote-frame">
                    {workspace.deletedNotes.map((note) => (
                      <li
                        key={note.id}
                        className="flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-[var(--bg-hover)]"
                      >
                        <button
                          type="button"
                          onClick={() => onOpenNote(note.id)}
                          className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
                        >
                          <FileText className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
                          <div className="min-w-0">
                            <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                              {getNoteDisplayTitle(note)}
                            </div>
                            <div className="text-[11px] text-[var(--text-muted)]">
                              {note.deleted_at ? `删除于 ${formatRelativeTime(note.deleted_at)}` : ''}
                            </div>
                          </div>
                        </button>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            onClick={async () => {
                              await api.restoreNote(note.id);
                              await refreshWorkspace();
                              pushToast({ tone: 'success', title: '已还原文档' });
                            }}
                            className="inline-flex items-center gap-1 rounded-[8px] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] mote-frame transition-colors hover:bg-[var(--text-primary)] hover:text-[var(--bg-paper)]"
                          >
                            <RotateCcw className="h-3.5 w-3.5" />
                            还原
                          </button>
                          <button
                            type="button"
                            onClick={async () => {
                              await api.deleteNote(note.id, true);
                              await refreshWorkspace();
                              pushToast({ tone: 'info', title: '已彻底删除文档' });
                            }}
                            title="彻底删除"
                            className="rounded-[8px] px-2 py-1.5 text-xs text-[var(--text-muted)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
                          >
                            清除
                          </button>
                        </div>
                      </li>
                    ))}
                  </ul>
                </section>
              )}

              {workspace.deletedWhiteboards.length > 0 && (
                <section data-testid="trash-whiteboards-section">
                  <h2 className="mb-2 text-xs font-medium text-[var(--text-muted)]">
                    已删除的白板（{workspace.deletedWhiteboards.length}）
                  </h2>
                  <ul className="divide-y divide-[var(--border-faint)] rounded-[14px] bg-[var(--bg-subtle)]/60 mote-frame">
                    {workspace.deletedWhiteboards.map((wb) => (
                      <li
                        key={wb.id}
                        data-testid={`trash-whiteboard-${wb.id}`}
                        className="flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-[var(--bg-hover)]"
                      >
                        <button
                          type="button"
                          onClick={() => onOpenWhiteboard?.(wb.id)}
                          className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
                        >
                          <PenTool className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
                          <div className="min-w-0">
                            <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                              {wb.title || '未命名白板'}
                            </div>
                            <div className="text-[11px] text-[var(--text-muted)]">
                              {wb.deleted_at ? `删除于 ${formatRelativeTime(wb.deleted_at)}` : ''}
                              {wb.element_count > 0 ? ` · ${wb.element_count} 个元素` : ''}
                            </div>
                          </div>
                        </button>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            data-testid={`trash-wb-restore-${wb.id}`}
                            onClick={async () => {
                              await api.restoreWhiteboard(wb.id);
                              await refreshWorkspace();
                              pushToast({ tone: 'success', title: '已还原白板' });
                            }}
                            className="inline-flex items-center gap-1 rounded-[8px] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] mote-frame transition-colors hover:bg-[var(--text-primary)] hover:text-[var(--bg-paper)]"
                          >
                            <RotateCcw className="h-3.5 w-3.5" />
                            还原
                          </button>
                          <button
                            type="button"
                            data-testid={`trash-wb-purge-${wb.id}`}
                            onClick={async () => {
                              await api.deleteWhiteboard(wb.id, true);
                              await refreshWorkspace();
                              pushToast({ tone: 'info', title: '已彻底删除白板' });
                            }}
                            title="彻底删除"
                            className="rounded-[8px] px-2 py-1.5 text-xs text-[var(--text-muted)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
                          >
                            清除
                          </button>
                        </div>
                      </li>
                    ))}
                  </ul>
                </section>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
}

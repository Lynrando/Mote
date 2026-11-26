import { FileText, Folder, Menu, PanelLeftOpen, RotateCcw, Trash2 } from 'lucide-react';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { formatRelativeTime } from './ui/utils';

interface TrashViewProps {
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  onExpandSidebar: () => void;
  onOpenMobileMenu: () => void;
  onOpenNote: (noteId: string) => void;
}

export function TrashView({
  workspace,
  sidebarCollapsed,
  onExpandSidebar,
  onOpenMobileMenu,
  onOpenNote,
}: TrashViewProps) {
  const { services, pushToast } = useMote();
  const { repo } = services;

  const isEmpty = workspace.deletedFolders.length === 0 && workspace.deletedNotes.length === 0;

  return (
    <div className="flex h-full flex-col">
      <header className="flex h-12 shrink-0 items-center justify-between border-b border-[var(--border-faint)] px-4 md:px-8">
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={onOpenMobileMenu}
            aria-label="打开菜单"
            className="rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] md:hidden"
          >
            <Menu className="h-4 w-4" />
          </button>
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              title="展开侧栏 (⌘\)"
              aria-label="展开侧栏"
              className="hidden rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] md:inline-flex"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          <Trash2 className="h-4 w-4 text-[var(--text-muted)]" />
          <h1 className="text-sm font-semibold text-[var(--text-primary)]">回收站</h1>
        </div>
        <span className="text-xs text-[var(--text-muted)]">30 天内可随时还原</span>
      </header>

      <div className="flex-1 overflow-y-auto px-4 pb-24 pt-6 mote-scroll md:px-8 md:pb-12">
        <div className="mx-auto w-full max-w-[760px] space-y-6">
          {isEmpty ? (
            <div className="py-16 text-center text-sm text-[var(--text-muted)]">
              回收站是空的
            </div>
          ) : (
            <>
              {/* Deleted Folders — explicit restore */}
              {workspace.deletedFolders.length > 0 && (
                <section>
                  <div className="mb-2 flex items-center justify-between">
                    <h2 className="text-xs font-medium text-[var(--text-muted)]">
                      已删除的目录（{workspace.deletedFolders.length}）
                    </h2>
                    <span className="text-[11px] text-[var(--text-muted)]">
                      还原后，原目录内未移动的笔记与子目录将自动重新归位
                    </span>
                  </div>
                  <ul className="divide-y divide-[var(--border-faint)] rounded-xl border border-[var(--border-faint)]">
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
                            await repo.restoreFolder(folder.id);
                            pushToast({
                              tone: 'success',
                              title: `已还原目录「${folder.name}」`,
                            });
                          }}
                          className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-[var(--bg-subtle)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--accent)] hover:text-white"
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          还原目录
                        </button>
                      </li>
                    ))}
                  </ul>
                </section>
              )}

              {/* Deleted Notes */}
              {workspace.deletedNotes.length > 0 && (
                <section>
                  <h2 className="mb-2 text-xs font-medium text-[var(--text-muted)]">
                    已删除的笔记（{workspace.deletedNotes.length}）
                  </h2>
                  <ul className="divide-y divide-[var(--border-faint)] rounded-xl border border-[var(--border-faint)]">
                    {workspace.deletedNotes.map((note) => (
                      <li
                        key={note.id}
                        className="flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-[var(--bg-sidebar)]/40"
                      >
                        <button
                          type="button"
                          onClick={() => onOpenNote(note.id)}
                          className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
                        >
                          <FileText className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
                          <div className="min-w-0">
                            <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                              {note.title.trim() || note.excerpt.trim().slice(0, 50) || '无标题笔记'}
                            </div>
                            <div className="text-[11px] text-[var(--text-muted)]">
                              {note.deleted_at ? `删除于 ${formatRelativeTime(note.deleted_at)}` : ''}
                            </div>
                          </div>
                        </button>
                        <button
                          type="button"
                          onClick={async () => {
                            await repo.restoreNote(note.id);
                            pushToast({ tone: 'success', title: '已还原笔记' });
                          }}
                          className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-[var(--bg-subtle)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--accent)] hover:text-white"
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          还原笔记
                        </button>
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

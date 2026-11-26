import {
  ChevronRight,
  Folder,
  FolderPlus,
  Hash,
  List,
  Pin,
  Plus,
  Search,
  Settings,
  Sparkles,
  Table2,
  Trash2,
} from 'lucide-react';
import { useState, type ReactElement } from 'react';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { DatabaseView } from './DatabaseView';
import type { NavTarget } from './types';
import { getOptionDotClass } from './ui/utils';

export type MobileTab = 'inbox' | 'folders';

interface MobileBottomBarProps {
  activeTab: MobileTab;
  onSelectInbox: () => void;
  onSelectFolders: () => void;
  onOpenSearch: () => void;
  onFloatingPlus: () => void;
}

export function MobileBottomBar({
  activeTab,
  onSelectInbox,
  onSelectFolders,
  onOpenSearch,
  onFloatingPlus,
}: MobileBottomBarProps) {
  return (
    <>
      {/* Floating '+' button on bottom right */}
      <button
        type="button"
        onClick={onFloatingPlus}
        aria-label="快速新建"
        data-testid="mobile-fab-btn"
        className="fixed bottom-20 right-4 z-30 flex h-12 w-12 items-center justify-center rounded-full bg-[var(--text-primary)] text-[var(--bg-paper)] shadow-lg transition-transform active:scale-95 md:hidden"
      >
        <Plus className="h-5 w-5" />
      </button>

      {/* Fixed 3-entry bottom bar: [✦ 随手记] [📁 目录] [🔍 搜索] */}
      <nav
        aria-label="移动端底栏"
        data-testid="mobile-bottom-bar"
        className="fixed inset-x-0 bottom-0 z-30 flex items-center justify-around border-t border-[var(--border-subtle)] bg-[var(--bg-paper)]/95 px-2 pt-1.5 backdrop-blur pb-safe md:hidden"
      >
        <button
          type="button"
          onClick={onSelectInbox}
          className={`flex flex-1 flex-col items-center gap-0.5 py-1 text-[11px] ${
            activeTab === 'inbox'
              ? 'font-semibold text-[var(--text-primary)]'
              : 'text-[var(--text-muted)]'
          }`}
        >
          <Sparkles className={`h-5 w-5 ${activeTab === 'inbox' ? 'text-amber-500' : ''}`} />
          <span>随手记</span>
        </button>

        <button
          type="button"
          onClick={onSelectFolders}
          className={`flex flex-1 flex-col items-center gap-0.5 py-1 text-[11px] ${
            activeTab === 'folders'
              ? 'font-semibold text-[var(--text-primary)]'
              : 'text-[var(--text-muted)]'
          }`}
        >
          <Folder className="h-5 w-5" />
          <span>目录</span>
        </button>

        <button
          type="button"
          onClick={onOpenSearch}
          className="flex flex-1 flex-col items-center gap-0.5 py-1 text-[11px] text-[var(--text-muted)]"
        >
          <Search className="h-5 w-5" />
          <span>搜索</span>
        </button>
      </nav>
    </>
  );
}

interface MobileFoldersHubProps {
  workspace: WorkspaceData;
  onNavigate: (target: NavTarget) => void;
  onOpenNote: (noteId: string) => void;
  onOpenSettings: () => void;
}

export function MobileFoldersHub({
  workspace,
  onNavigate,
  onOpenNote,
  onOpenSettings,
}: MobileFoldersHubProps) {
  const { services } = useMote();
  const [segment, setSegment] = useState<'folders' | 'database'>('folders');
  const [newFolderName, setNewFolderName] = useState('');
  const [creating, setCreating] = useState(false);

  const showDbSegment = Boolean(workspace.defaultDatabase);
  const activeSegment = showDbSegment ? segment : 'folders';

  const renderTree = (parentId: string | null, depth: number): ReactElement[] => {
    const ids = workspace.folderTree.childrenMap.get(parentId) ?? [];
    const out: ReactElement[] = [];
    for (const fid of ids) {
      const folder = workspace.folderById.get(fid);
      if (!folder || folder.deleted_at !== null) continue;
      const cnt = workspace.counts.folderSubtree.get(fid) ?? 0;
      out.push(
        <button
          key={fid}
          type="button"
          onClick={() => onNavigate({ kind: 'folder', folderId: fid })}
          style={{ paddingLeft: `${12 + depth * 16}px` }}
          className="flex w-full items-center justify-between rounded-xl py-2.5 pr-3 text-left text-sm text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          <span className="flex min-w-0 items-center gap-2.5">
            <Folder className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
            <span className="truncate">{folder.name}</span>
          </span>
          <span className="flex items-center gap-1 text-xs text-[var(--text-muted)]">
            {cnt > 0 && <span className="tabular-nums">{cnt}</span>}
            <ChevronRight className="h-4 w-4 opacity-50" />
          </span>
        </button>,
      );
      out.push(...renderTree(fid, depth + 1));
    }
    return out;
  };

  return (
    <div className="flex h-full flex-col">
      <header className="flex h-12 shrink-0 items-center justify-between border-b border-[var(--border-faint)] px-4">
        {showDbSegment ? (
          <div
            className="inline-flex rounded-full bg-[var(--bg-subtle)] p-0.5 text-xs"
            role="tablist"
            aria-label="目录与数据表切换"
          >
            <button
              type="button"
              role="tab"
              aria-selected={activeSegment === 'folders'}
              onClick={() => setSegment('folders')}
              className={`rounded-full px-3 py-1 transition-colors ${
                activeSegment === 'folders'
                  ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] shadow-2xs'
                  : 'text-[var(--text-muted)]'
              }`}
            >
              目录
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeSegment === 'database'}
              onClick={() => setSegment('database')}
              className={`rounded-full px-3 py-1 transition-colors ${
                activeSegment === 'database'
                  ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] shadow-2xs'
                  : 'text-[var(--text-muted)]'
              }`}
            >
              {workspace.defaultDatabase?.name ?? '数据表'}
            </button>
          </div>
        ) : (
          <h1 className="text-sm font-semibold text-[var(--text-primary)]">目录与归档</h1>
        )}

        <button
          type="button"
          onClick={onOpenSettings}
          aria-label="打开设置"
          className="rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)]"
        >
          <Settings className="h-4 w-4" />
        </button>
      </header>

      {activeSegment === 'database' && workspace.defaultDatabase ? (
        <div className="flex-1 overflow-hidden">
          <DatabaseView
            workspace={workspace}
            sidebarCollapsed={false}
            onExpandSidebar={() => {}}
            onOpenMobileMenu={() => {}}
            onNavigate={onNavigate}
            onOpenNote={onOpenNote}
            embedded
          />
        </div>
      ) : (
        <div className="flex-1 space-y-5 overflow-y-auto px-4 pb-24 pt-4 mote-scroll">
          {/* Quick Shortcuts */}
          <div className="grid grid-cols-3 gap-2">
            <button
              type="button"
              onClick={() => onNavigate({ kind: 'all' })}
              className="flex flex-col items-start gap-1 rounded-xl bg-[var(--bg-sidebar)] p-3 text-left"
            >
              <List className="h-4 w-4 text-[var(--text-muted)]" />
              <span className="text-xs font-medium text-[var(--text-primary)]">全部笔记</span>
              <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                {workspace.counts.all}
              </span>
            </button>
            <button
              type="button"
              onClick={() => onNavigate({ kind: 'pinned' })}
              className="flex flex-col items-start gap-1 rounded-xl bg-[var(--bg-sidebar)] p-3 text-left"
            >
              <Pin className="h-4 w-4 text-amber-500" />
              <span className="text-xs font-medium text-[var(--text-primary)]">置顶</span>
              <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                {workspace.counts.pinned}
              </span>
            </button>
            <button
              type="button"
              onClick={() => onNavigate({ kind: 'trash' })}
              className="flex flex-col items-start gap-1 rounded-xl bg-[var(--bg-sidebar)] p-3 text-left"
            >
              <Trash2 className="h-4 w-4 text-[var(--text-muted)]" />
              <span className="text-xs font-medium text-[var(--text-primary)]">回收站</span>
              <span className="text-[11px] tabular-nums text-[var(--text-muted)]">
                {workspace.counts.trash}
              </span>
            </button>
          </div>

          {/* Folders */}
          <section>
            <div className="mb-2 flex items-center justify-between">
              <h2 className="text-xs font-medium text-[var(--text-muted)]">多级目录</h2>
              <button
                type="button"
                onClick={() => setCreating((v) => !v)}
                className="inline-flex items-center gap-1 text-xs text-[var(--accent)]"
              >
                <FolderPlus className="h-3.5 w-3.5" />
                新建目录
              </button>
            </div>

            {creating && (
              <div className="mb-2 flex gap-2">
                <input
                  autoFocus
                  type="text"
                  value={newFolderName}
                  onChange={(e) => setNewFolderName(e.target.value)}
                  onKeyDown={async (e) => {
                    if (e.key === 'Enter' && newFolderName.trim()) {
                      e.preventDefault();
                      const created = await services.repo.createFolder({
                        name: newFolderName.trim(),
                      });
                      setNewFolderName('');
                      setCreating(false);
                      onNavigate({ kind: 'folder', folderId: created.id });
                    }
                  }}
                  placeholder="目录名称…"
                  className="flex-1 rounded-lg border border-[var(--accent)] bg-[var(--bg-paper)] px-3 py-1.5 text-sm outline-none"
                />
                <button
                  type="button"
                  onClick={async () => {
                    if (!newFolderName.trim()) return;
                    const created = await services.repo.createFolder({
                      name: newFolderName.trim(),
                    });
                    setNewFolderName('');
                    setCreating(false);
                    onNavigate({ kind: 'folder', folderId: created.id });
                  }}
                  className="rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-medium text-white"
                >
                  创建
                </button>
              </div>
            )}

            {workspace.liveFolders.length === 0 ? (
              <p className="rounded-xl bg-[var(--bg-sidebar)]/60 py-6 text-center text-xs text-[var(--text-muted)]">
                暂无目录，随手记即可自由记录
              </p>
            ) : (
              <div className="space-y-0.5">{renderTree(null, 0)}</div>
            )}
          </section>

          {/* Tags */}
          {workspace.tagOptions.length > 0 && (
            <section>
              <h2 className="mb-2 text-xs font-medium text-[var(--text-muted)]">标签</h2>
              <div className="flex flex-wrap gap-2">
                {workspace.tagOptions.map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => onNavigate({ kind: 'tag', tagOptionId: opt.id })}
                    className="inline-flex items-center gap-1.5 rounded-full bg-[var(--bg-sidebar)] px-3 py-1.5 text-xs text-[var(--text-primary)]"
                  >
                    <span className={`h-2 w-2 rounded-full ${getOptionDotClass(opt.color)}`} />
                    <Hash className="h-3 w-3 text-[var(--text-muted)] -mr-1" />
                    <span>{opt.label}</span>
                  </button>
                ))}
              </div>
            </section>
          )}

          {workspace.defaultDatabase && (
            <button
              type="button"
              onClick={() => setSegment('database')}
              className="flex w-full items-center justify-between rounded-xl border border-[var(--border-subtle)] px-3.5 py-3 text-sm text-[var(--text-primary)]"
            >
              <span className="flex items-center gap-2">
                <Table2 className="h-4 w-4 text-[var(--accent)]" />
                <span>{workspace.defaultDatabase.name}</span>
              </span>
              <ChevronRight className="h-4 w-4 text-[var(--text-muted)]" />
            </button>
          )}
        </div>
      )}
    </div>
  );
}

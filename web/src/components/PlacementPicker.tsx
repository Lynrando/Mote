import { Check, Folder, FolderPlus, Home, Table2, X } from 'lucide-react';
import { useState, type ReactElement } from 'react';
import { SYS_DEFAULT_DATABASE_ID, type NotePlacementTarget, type NoteSummary } from '../core';
import type { WorkspaceData } from '../hooks/useWorkspaceData';

interface PlacementPickerProps {
  note: NoteSummary;
  workspace: WorkspaceData;
  onMove: (target: NotePlacementTarget) => Promise<void> | void;
  onCreateFolderAndMove?: (folderName: string) => Promise<void> | void;
  onClose: () => void;
}

export function PlacementPicker({
  note,
  workspace,
  onMove,
  onCreateFolderAndMove,
  onClose,
}: PlacementPickerProps) {
  const [newFolderName, setNewFolderName] = useState('');
  const [creating, setCreating] = useState(false);

  const effectiveFolderId = workspace.folderTree.resolveNoteFolder(note);
  const isRoot = note.database_id === null && effectiveFolderId === null;
  const isDatabase = note.database_id === SYS_DEFAULT_DATABASE_ID;

  const renderFolderRows = (parentId: string | null, depth: number): ReactElement[] => {
    const childIds = workspace.folderTree.childrenMap.get(parentId) ?? [];
    const items: ReactElement[] = [];
    for (const fid of childIds) {
      const folder = workspace.folderById.get(fid);
      if (!folder || folder.deleted_at !== null) continue;
      const selected = note.database_id === null && effectiveFolderId === fid;
      items.push(
        <button
          key={fid}
          type="button"
          onClick={async () => {
            await onMove({ folder_id: fid, database_id: null });
            onClose();
          }}
          style={{ paddingLeft: `${12 + depth * 14}px` }}
          className={`flex w-full items-center justify-between rounded-[8px] py-2 pr-3 text-left text-xs transition-colors ${
            selected
              ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)]'
              : 'text-[var(--text-primary)] hover:bg-[var(--bg-hover)]'
          }`}
        >
          <span className="flex min-w-0 items-center gap-2">
            <Folder className="h-3.5 w-3.5 shrink-0 opacity-65" />
            <span className="truncate">{folder.name}</span>
          </span>
          {selected && <Check className="h-3.5 w-3.5 shrink-0" />}
        </button>,
      );
      items.push(...renderFolderRows(fid, depth + 1));
    }
    return items;
  };

  const handleQuickCreate = async () => {
    const trimmed = newFolderName.trim();
    if (!trimmed || !onCreateFolderAndMove) return;
    setCreating(true);
    try {
      await onCreateFolderAndMove(trimmed);
      onClose();
    } finally {
      setCreating(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[1px]"
      onClick={onClose}
    >
      <div
        className="mote-popover w-full max-w-sm rounded-[16px] p-4"
        onClick={(e) => e.stopPropagation()}
        role="dialog"
        aria-label="移动笔记位置"
      >
        <div className="mb-3 flex items-center justify-between">
          <h3 className="text-sm font-medium text-[var(--text-primary)]">移动到…</h3>
          <button
            type="button"
            onClick={onClose}
            className="rounded-[8px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="max-h-72 space-y-0.5 overflow-y-auto mote-scroll">
          <button
            type="button"
            onClick={async () => {
              await onMove({ folder_id: null, database_id: null });
              onClose();
            }}
            className={`flex w-full items-center justify-between rounded-[8px] px-3 py-2 text-left text-xs transition-colors ${
              isRoot
                ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)]'
                : 'text-[var(--text-primary)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            <span className="flex items-center gap-2">
              <Home className="h-3.5 w-3.5 opacity-65" />
              <span>我的文档（根目录）</span>
            </span>
            {isRoot && <Check className="h-3.5 w-3.5" />}
          </button>

          {workspace.liveFolders.length > 0 && (
            <div className="pt-2">
              <div className="px-3 pb-1 text-[11px] font-medium text-[var(--text-muted)]">目录</div>
              {renderFolderRows(null, 0)}
            </div>
          )}

          {workspace.defaultDatabase && (
            <div className="pt-2">
              <div className="px-3 pb-1 text-[11px] font-medium text-[var(--text-muted)]">
                数据表
              </div>
              <button
                type="button"
                onClick={async () => {
                  await onMove({ folder_id: null, database_id: SYS_DEFAULT_DATABASE_ID });
                  onClose();
                }}
                className={`flex w-full items-center justify-between rounded-[8px] px-3 py-2 text-left text-xs transition-colors ${
                  isDatabase
                    ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)]'
                    : 'text-[var(--text-primary)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                <span className="flex items-center gap-2">
                  <Table2 className="h-3.5 w-3.5 opacity-65" />
                  <span>{workspace.defaultDatabase.name}</span>
                </span>
                {isDatabase && <Check className="h-3.5 w-3.5" />}
              </button>
            </div>
          )}
        </div>

        {onCreateFolderAndMove && (
          <div className="mt-3 flex items-center gap-1.5 border-t border-[var(--border-faint)] pt-3">
            <FolderPlus className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
            <input
              type="text"
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void handleQuickCreate();
                }
              }}
              placeholder="新建目录并移入…"
              className="min-w-0 flex-1 rounded-[8px] bg-[var(--bg-subtle)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none focus:ring-1 focus:ring-[var(--accent)]"
            />
            <button
              type="button"
              disabled={!newFolderName.trim() || creating}
              onClick={() => void handleQuickCreate()}
              className="rounded-[8px] bg-[var(--bg-active)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--text-primary)] hover:text-[var(--bg-paper)] disabled:opacity-40"
            >
              创建
            </button>
          </div>
        )}
      </div>
    </div>
  );
}

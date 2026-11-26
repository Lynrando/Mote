import { CornerDownLeft, FileText, Folder, Plus, Search, Sparkles, Table2, X } from 'lucide-react';
import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { SYS_DEFAULT_DATABASE_ID } from '../core';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import type { HighlightRange, SearchHit } from '../search';
import { extractHlcTimestamp, formatRelativeTime } from './ui/utils';

interface CommandSearchModalProps {
  open: boolean;
  workspace: WorkspaceData;
  onClose: () => void;
  onSelectNote: (noteId: string) => void;
}

function renderHighlighted(text: string, ranges: readonly HighlightRange[]): ReactNode {
  if (!text || ranges.length === 0) return text;
  const parts: ReactNode[] = [];
  let cursor = 0;
  ranges.forEach((r, idx) => {
    const start = Math.max(cursor, Math.min(text.length, r.start));
    const end = Math.max(start, Math.min(text.length, r.end));
    if (start > cursor) {
      parts.push(text.slice(cursor, start));
    }
    if (end > start) {
      parts.push(
        <mark key={idx} className="mote-highlight">
          {text.slice(start, end)}
        </mark>,
      );
    }
    cursor = end;
  });
  if (cursor < text.length) {
    parts.push(text.slice(cursor));
  }
  return parts;
}

export function CommandSearchModal({
  open,
  workspace,
  onClose,
  onSelectNote,
}: CommandSearchModalProps) {
  const { services } = useMote();
  const { searchEngine, repo } = services;

  const [query, setQuery] = useState('');
  const [selectedIndex, setSelectedIndex] = useState(0);

  useEffect(() => {
    if (open) {
      setQuery('');
      setSelectedIndex(0);
    }
  }, [open]);

  const noteById = useMemo(
    () => new Map(workspace.liveNotes.map((n) => [n.id, n])),
    [workspace.liveNotes],
  );

  const recentNotes = useMemo(() => {
    return [...workspace.liveNotes]
      .sort((a, b) => (a.updated_hlc < b.updated_hlc ? 1 : a.updated_hlc > b.updated_hlc ? -1 : 0))
      .slice(0, 8);
  }, [workspace.liveNotes]);

  const hits: SearchHit[] = useMemo(() => {
    if (!open || !query.trim()) return [];
    return searchEngine.search(query, { limit: 25 });
  }, [open, query, searchEngine, workspace.liveNotes]);

  const hasQuery = query.trim().length > 0;
  // Total selectable items: either recentNotes (empty query) or hits + 1 ("create quick note from query")
  const totalItems = hasQuery ? hits.length + 1 : recentNotes.length;

  useEffect(() => {
    setSelectedIndex(0);
  }, [query]);

  if (!open) return null;

  const handleCreateFromQuery = async () => {
    const trimmed = query.trim();
    if (!trimmed) return;
    const created = await repo.createNote({ title: trimmed });
    onClose();
    onSelectNote(created.id);
  };

  const handleActivateIndex = (idx: number) => {
    if (!hasQuery) {
      const target = recentNotes[idx];
      if (target) {
        onClose();
        onSelectNote(target.id);
      }
      return;
    }
    if (idx < hits.length) {
      const hit = hits[idx];
      if (hit) {
        onClose();
        onSelectNote(hit.noteId);
      }
    } else {
      void handleCreateFromQuery();
    }
  };

  const renderLocationBadge = (noteId: string) => {
    const note = noteById.get(noteId);
    if (!note) return null;
    if (note.database_id === SYS_DEFAULT_DATABASE_ID) {
      return (
        <span className="inline-flex items-center gap-1 rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
          <Table2 className="h-2.5 w-2.5" />
          {workspace.defaultDatabase?.name ?? '数据表'}
        </span>
      );
    }
    const fid = workspace.folderTree.resolveNoteFolder(note);
    if (fid) {
      const fname = workspace.folderById.get(fid)?.name ?? '目录';
      return (
        <span className="inline-flex items-center gap-1 rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
          <Folder className="h-2.5 w-2.5" />
          {fname}
        </span>
      );
    }
    return (
      <span className="inline-flex items-center gap-1 rounded bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
        <Sparkles className="h-2.5 w-2.5 text-amber-500" />
        随手记
      </span>
    );
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/30 px-4 pt-[12vh] backdrop-blur-[1px]"
      onClick={onClose}
      data-testid="search-modal-backdrop"
    >
      <div
        role="dialog"
        aria-label="全局搜索"
        data-testid="command-search-modal"
        className="flex max-h-[70vh] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Search Input */}
        <div className="flex items-center gap-2.5 border-b border-[var(--border-faint)] px-4 py-3">
          <Search className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
          <input
            autoFocus
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                onClose();
              } else if (e.key === 'ArrowDown') {
                e.preventDefault();
                if (totalItems > 0) setSelectedIndex((i) => (i + 1) % totalItems);
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                if (totalItems > 0) setSelectedIndex((i) => (i - 1 + totalItems) % totalItems);
              } else if (e.key === 'Enter') {
                e.preventDefault();
                handleActivateIndex(selectedIndex);
              }
            }}
            placeholder="搜索笔记标题与正文（支持中文分词）…"
            aria-label="搜索笔记"
            data-testid="search-modal-input"
            className="min-w-0 flex-1 bg-transparent text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none"
          />
          {query && (
            <button
              type="button"
              onClick={() => setQuery('')}
              className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
          <kbd className="hidden rounded border border-[var(--border-subtle)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--text-muted)] sm:inline">
            ESC
          </kbd>
        </div>

        {/* Results */}
        <div className="flex-1 overflow-y-auto p-2 mote-scroll" data-testid="search-results">
          {!hasQuery ? (
            recentNotes.length === 0 ? (
              <div className="py-10 text-center text-xs text-[var(--text-muted)]">
                暂无笔记，输入关键词开始搜索或新建随手记
              </div>
            ) : (
              <div>
                <div className="px-2.5 pb-1.5 pt-1 text-[11px] font-medium text-[var(--text-muted)]">
                  最近编辑
                </div>
                {recentNotes.map((note, idx) => {
                  const active = idx === selectedIndex;
                  const updatedMs = extractHlcTimestamp(note.updated_hlc, note.created_at);
                  return (
                    <button
                      key={note.id}
                      type="button"
                      onMouseEnter={() => setSelectedIndex(idx)}
                      onClick={() => handleActivateIndex(idx)}
                      className={`flex w-full items-center justify-between gap-3 rounded-xl px-3 py-2.5 text-left transition-colors ${
                        active ? 'bg-[var(--bg-active)]' : 'hover:bg-[var(--bg-hover)]'
                      }`}
                    >
                      <div className="flex min-w-0 items-center gap-2.5">
                        <FileText className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
                        <div className="min-w-0">
                          <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                            {note.title.trim() || note.excerpt.trim().slice(0, 50) || '无标题笔记'}
                          </div>
                          {note.title && note.excerpt && (
                            <div className="truncate text-xs text-[var(--text-muted)]">
                              {note.excerpt}
                            </div>
                          )}
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-2">
                        {renderLocationBadge(note.id)}
                        <span className="text-[11px] text-[var(--text-muted)]">
                          {formatRelativeTime(updatedMs)}
                        </span>
                      </div>
                    </button>
                  );
                })}
              </div>
            )
          ) : (
            <div className="space-y-1">
              {hits.map((hit, idx) => {
                const active = idx === selectedIndex;
                return (
                  <button
                    key={hit.noteId}
                    type="button"
                    data-testid={`search-hit-${hit.noteId}`}
                    onMouseEnter={() => setSelectedIndex(idx)}
                    onClick={() => handleActivateIndex(idx)}
                    className={`flex w-full flex-col gap-1 rounded-xl px-3 py-2.5 text-left transition-colors ${
                      active ? 'bg-[var(--bg-active)]' : 'hover:bg-[var(--bg-hover)]'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-sm font-medium text-[var(--text-primary)]">
                        {hit.title
                          ? renderHighlighted(hit.title, hit.titleHighlights)
                          : '无标题随手记'}
                      </span>
                      {renderLocationBadge(hit.noteId)}
                    </div>
                    {hit.snippet && (
                      <p className="line-clamp-2 text-xs leading-relaxed text-[var(--text-secondary)]">
                        {renderHighlighted(hit.snippet, hit.snippetHighlights)}
                      </p>
                    )}
                  </button>
                );
              })}

              {hits.length === 0 && (
                <div className="px-3 py-4 text-center text-xs text-[var(--text-muted)]">
                  未找到包含「{query.trim()}」的笔记
                </div>
              )}

              {/* One-click create quick note from query */}
              <button
                type="button"
                data-testid="search-create-note-btn"
                onMouseEnter={() => setSelectedIndex(hits.length)}
                onClick={() => void handleCreateFromQuery()}
                className={`mt-1 flex w-full items-center justify-between rounded-xl border border-dashed border-[var(--border-subtle)] px-3 py-2.5 text-left text-xs transition-colors ${
                  selectedIndex === hits.length
                    ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)]'
                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                <span className="flex items-center gap-2">
                  <Plus className="h-3.5 w-3.5" />
                  <span>以「{query.trim()}」新建随手记</span>
                </span>
                <CornerDownLeft className="h-3.5 w-3.5 opacity-60" />
              </button>
            </div>
          )}
        </div>

        {/* Footer keyboard hints */}
        <div className="hidden items-center justify-between border-t border-[var(--border-faint)] px-4 py-2 text-[11px] text-[var(--text-muted)] sm:flex">
          <div className="flex items-center gap-3">
            <span>↑↓ 选择</span>
            <span>↵ 打开</span>
            <span>ESC 关闭</span>
          </div>
          <span>本地两级中文分词检索</span>
        </div>
      </div>
    </div>
  );
}

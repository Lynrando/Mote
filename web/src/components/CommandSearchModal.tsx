import {
  Clock,
  CornerDownLeft,
  FileText,
  Folder,
  Home,
  LayoutTemplate,
  PenTool,
  Plus,
  Search,
  Table2,
  X,
} from 'lucide-react';
import { useEffect, useMemo, useState, type ReactNode } from 'react';
import {
  MAX_RECENT_NOTES,
  SYS_DEFAULT_DATABASE_ID,
  type NoteSummary,
  type SearchResult,
  type TemplateRecord,
  type WhiteboardSummary,
} from '../core';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import type { InstantiateTemplateOptions } from './types';
import { formatRelativeTime, getNoteDisplayTitle } from './ui/utils';

interface CommandSearchModalProps {
  open: boolean;
  workspace: WorkspaceData;
  recentNoteIds?: string[];
  onClose: () => void;
  onSelectNote: (noteId: string) => void;
  onSelectWhiteboard?: (whiteboardId: string) => void;
  onCreateWithTitle: (title: string) => void;
  onInstantiateTemplate: (templateId: string, opts: InstantiateTemplateOptions) => void;
}

type SearchCommandItem =
  | { kind: 'note'; note: SearchResult }
  | { kind: 'whiteboard'; whiteboard: WhiteboardSummary }
  | { kind: 'template-note'; template: TemplateRecord }
  | { kind: 'template-database'; template: TemplateRecord }
  | { kind: 'create-blank'; title: string };

function highlightMatches(text: string, query: string): ReactNode {
  const q = query.trim();
  if (!text || !q) return text;
  const escaped = q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const parts = text.split(new RegExp(`(${escaped})`, 'gi'));
  return parts.map((part, idx) =>
    part.toLowerCase() === q.toLowerCase() ? (
      <mark key={idx} className="mote-highlight">
        {part}
      </mark>
    ) : (
      part
    ),
  );
}

export function CommandSearchModal({
  open,
  workspace,
  recentNoteIds = [],
  onClose,
  onSelectNote,
  onSelectWhiteboard,
  onCreateWithTitle,
  onInstantiateTemplate,
}: CommandSearchModalProps) {
  const { api } = useMote();

  const [query, setQuery] = useState('');
  const [selectedIndex, setSelectedIndex] = useState(0);
  const [remoteHits, setRemoteHits] = useState<SearchResult[]>([]);

  useEffect(() => {
    if (open) {
      setQuery('');
      setSelectedIndex(0);
      setRemoteHits([]);
    }
  }, [open]);

  // Debounced server-side search (/api/v1/search)
  useEffect(() => {
    if (!open) return;
    const trimmed = query.trim();
    if (!trimmed) {
      setRemoteHits([]);
      return;
    }

    let cancelled = false;
    const timer = setTimeout(() => {
      void api
        .searchNotes(trimmed, 25)
        .then((res) => {
          if (!cancelled) setRemoteHits(res);
        })
        .catch(() => {
          if (!cancelled) setRemoteHits([]);
        });
    }, 100);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [open, query, api]);

  const noteById = useMemo(
    () => new Map(workspace.liveNotes.map((n) => [n.id, n])),
    [workspace.liveNotes],
  );

  // Active recently-opened notes from localStorage (automatically drops deleted notes)
  const recentOpenedNotes = useMemo<NoteSummary[]>(() => {
    const out: NoteSummary[] = [];
    const seen = new Set<string>();
    for (const id of recentNoteIds) {
      if (seen.has(id)) continue;
      const note = noteById.get(id);
      if (note && note.deleted_at === null) {
        seen.add(id);
        out.push(note);
        if (out.length >= MAX_RECENT_NOTES) break;
      }
    }
    return out;
  }, [recentNoteIds, noteById]);

  const recentEditedNotes = useMemo<NoteSummary[]>(() => {
    const openedSet = new Set(recentOpenedNotes.map((n) => n.id));
    return workspace.liveNotes.filter((n) => !openedSet.has(n.id)).slice(0, MAX_RECENT_NOTES);
  }, [workspace.liveNotes, recentOpenedNotes]);

  const emptyStateNotes = useMemo<NoteSummary[]>(
    () => [...recentOpenedNotes, ...recentEditedNotes],
    [recentOpenedNotes, recentEditedNotes],
  );

  // Merge instant local filtering + server full-text search results (deduped by id)
  const hits: SearchResult[] = useMemo(() => {
    const trimmed = query.trim();
    if (!open || !trimmed) return [];
    const lower = trimmed.toLowerCase();

    const byId = new Map<string, SearchResult>();
    for (const r of remoteHits) {
      byId.set(r.id, r);
    }
    for (const n of workspace.liveNotes) {
      if (byId.has(n.id)) continue;
      const titleMatch = n.title.toLowerCase().includes(lower);
      const excerptMatch = n.excerpt.toLowerCase().includes(lower);
      const tagMatch = (workspace.noteTagsMap.get(n.id) ?? []).some((t) =>
        t.label.toLowerCase().includes(lower),
      );
      if (titleMatch || excerptMatch || tagMatch) {
        byId.set(n.id, {
          id: n.id,
          title: n.title,
          excerpt: n.excerpt,
          snippet: n.excerpt,
          folder_id: n.folder_id,
          database_id: n.database_id,
          tags: n.tags,
          updated_at: n.updated_at,
        });
      }
    }
    return Array.from(byId.values()).slice(0, 25);
  }, [open, query, remoteHits, workspace.liveNotes, workspace.noteTagsMap]);

  const matchingTemplates = useMemo<TemplateRecord[]>(() => {
    const trimmed = query.trim();
    if (!open || !trimmed) return [];
    const lower = trimmed.toLowerCase();
    const isGeneric =
      lower === '模板' || lower === 'template' || lower === 'templates' || lower === 'tpl';
    return workspace.templates
      .filter((t) => {
        if (isGeneric) return true;
        return (
          t.name.toLowerCase().includes(lower) ||
          t.description.toLowerCase().includes(lower) ||
          t.title_pattern.toLowerCase().includes(lower) ||
          t.tags.some((tag) => tag.toLowerCase().includes(lower))
        );
      })
      .slice(0, 6);
  }, [open, query, workspace.templates]);

  const templateActions = useMemo<
    Array<Extract<SearchCommandItem, { kind: 'template-note' | 'template-database' }>>
  >(() => {
    const items: Array<Extract<SearchCommandItem, { kind: 'template-note' | 'template-database' }>> =
      [];
    for (const tpl of matchingTemplates) {
      if (tpl.scope === 'note' || tpl.scope === 'any') {
        items.push({ kind: 'template-note', template: tpl });
      }
      if (tpl.scope === 'database' || tpl.scope === 'any') {
        items.push({ kind: 'template-database', template: tpl });
      }
    }
    return items;
  }, [matchingTemplates]);

  const matchingWhiteboards = useMemo<WhiteboardSummary[]>(() => {
    const trimmed = query.trim();
    if (!open || !trimmed || !onSelectWhiteboard) return [];
    const lower = trimmed.toLowerCase();
    const isGeneric =
      lower === '白板' || lower === '画板' || lower === 'whiteboard' || lower === 'board' || lower === 'wb';
    return workspace.standaloneWhiteboards
      .filter((wb) => {
        if (isGeneric) return true;
        const title = (wb.title || '未命名白板').toLowerCase();
        const folderPath = wb.folder_id
          ? (workspace.folderPathById.get(wb.folder_id) ?? '').toLowerCase()
          : '';
        return title.includes(lower) || folderPath.includes(lower);
      })
      .slice(0, 8);
  }, [open, query, onSelectWhiteboard, workspace.standaloneWhiteboards, workspace.folderPathById]);

  const hasQuery = query.trim().length > 0;
  const commandItems = useMemo<SearchCommandItem[]>(() => {
    if (!hasQuery) return [];
    return [
      ...hits.map((note) => ({ kind: 'note' as const, note })),
      ...matchingWhiteboards.map((whiteboard) => ({ kind: 'whiteboard' as const, whiteboard })),
      ...templateActions,
      { kind: 'create-blank' as const, title: query.trim() },
    ];
  }, [hasQuery, hits, matchingWhiteboards, templateActions, query]);

  const totalItems = hasQuery ? commandItems.length : emptyStateNotes.length;

  useEffect(() => {
    setSelectedIndex(0);
  }, [query]);

  useEffect(() => {
    if (totalItems > 0 && selectedIndex >= totalItems) {
      setSelectedIndex(totalItems - 1);
    }
  }, [totalItems, selectedIndex]);

  if (!open) return null;

  const handleActivateIndex = (idx: number) => {
    if (!hasQuery) {
      const target = emptyStateNotes[idx];
      if (target) {
        onClose();
        onSelectNote(target.id);
      }
      return;
    }
    const item = commandItems[idx];
    if (!item) return;
    onClose();
    switch (item.kind) {
      case 'note':
        onSelectNote(item.note.id);
        break;
      case 'whiteboard':
        onSelectWhiteboard?.(item.whiteboard.id);
        break;
      case 'template-note':
        onInstantiateTemplate(item.template.id, { target: 'note' });
        break;
      case 'template-database':
        onInstantiateTemplate(item.template.id, { target: 'database' });
        break;
      case 'create-blank':
        if (item.title) onCreateWithTitle(item.title);
        break;
    }
  };

  const renderLocationBadge = (noteId: string) => {
    const note = noteById.get(noteId);
    if (!note) return null;
    if (note.database_id === SYS_DEFAULT_DATABASE_ID) {
      return (
        <span className="inline-flex items-center gap-1 rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
          <Table2 className="h-2.5 w-2.5" />
          {workspace.defaultDatabase?.name ?? '数据表'}
        </span>
      );
    }
    const fid = workspace.folderTree.resolveNoteFolder(note);
    if (fid) {
      const fname = workspace.folderById.get(fid)?.name ?? '目录';
      return (
        <span className="inline-flex items-center gap-1 rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
          <Folder className="h-2.5 w-2.5" />
          {fname}
        </span>
      );
    }
    return (
      <span className="inline-flex items-center gap-1 rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
        <Home className="h-2.5 w-2.5" />
        我的文档
      </span>
    );
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/25 px-4 pt-[12vh] backdrop-blur-[1px]"
      onClick={onClose}
      data-testid="search-modal-backdrop"
    >
      <div
        role="dialog"
        aria-label="全局搜索"
        data-testid="command-search-modal"
        className="mote-popover flex max-h-[68vh] w-full max-w-xl flex-col overflow-hidden rounded-[16px]"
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
            placeholder="搜索文档、白板、模板或 #标签…"
            aria-label="搜索笔记"
            data-testid="search-modal-input"
            className="min-w-0 flex-1 bg-transparent text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none"
          />
          {query && (
            <button
              type="button"
              onClick={() => setQuery('')}
              className="rounded-[6px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
          <kbd className="hidden rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--text-muted)] sm:inline">
            ESC
          </kbd>
        </div>

        {/* Results */}
        <div className="flex-1 overflow-y-auto p-2 mote-scroll" data-testid="search-results">
          {!hasQuery ? (
            emptyStateNotes.length === 0 ? (
              <div className="py-10 text-center text-xs text-[var(--text-muted)]">
                暂无文档，输入关键词搜索或直接新建
              </div>
            ) : (
              <div className="space-y-2">
                {recentOpenedNotes.length > 0 && (
                  <div data-testid="search-recent-opened-group">
                    <div className="flex items-center gap-1.5 px-2.5 pb-1.5 pt-1 text-[11px] font-medium text-[var(--text-muted)]">
                      <Clock className="h-3 w-3 opacity-70" />
                      <span>最近打开</span>
                    </div>
                    {recentOpenedNotes.map((note, idx) => {
                      const active = idx === selectedIndex;
                      return (
                        <button
                          key={note.id}
                          type="button"
                          data-testid={`search-recent-opened-${note.id}`}
                          onMouseEnter={() => setSelectedIndex(idx)}
                          onClick={() => handleActivateIndex(idx)}
                          className={`flex w-full items-center justify-between gap-3 rounded-[10px] px-3 py-2.5 text-left transition-colors ${
                            active ? 'bg-[var(--bg-active)]' : 'hover:bg-[var(--bg-hover)]'
                          }`}
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <FileText className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-55" />
                            <div className="min-w-0">
                              <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                                {getNoteDisplayTitle(note)}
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
                              {formatRelativeTime(note.updated_at)}
                            </span>
                            {active && <CornerDownLeft className="h-3.5 w-3.5 opacity-55" />}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                )}

                {recentEditedNotes.length > 0 && (
                  <div data-testid="search-recent-edited-group">
                    <div className="px-2.5 pb-1.5 pt-1 text-[11px] font-medium text-[var(--text-muted)]">
                      最近编辑
                    </div>
                    {recentEditedNotes.map((note, rIdx) => {
                      const flatIdx = recentOpenedNotes.length + rIdx;
                      const active = flatIdx === selectedIndex;
                      return (
                        <button
                          key={note.id}
                          type="button"
                          data-testid={`search-recent-edited-${note.id}`}
                          onMouseEnter={() => setSelectedIndex(flatIdx)}
                          onClick={() => handleActivateIndex(flatIdx)}
                          className={`flex w-full items-center justify-between gap-3 rounded-[10px] px-3 py-2.5 text-left transition-colors ${
                            active ? 'bg-[var(--bg-active)]' : 'hover:bg-[var(--bg-hover)]'
                          }`}
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <FileText className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-55" />
                            <div className="min-w-0">
                              <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                                {getNoteDisplayTitle(note)}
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
                              {formatRelativeTime(note.updated_at)}
                            </span>
                            {active && <CornerDownLeft className="h-3.5 w-3.5 opacity-55" />}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            )
          ) : (
            <div className="space-y-1">
              {hits.length > 0 && (matchingWhiteboards.length > 0 || templateActions.length > 0) && (
                <div className="px-2.5 pb-0.5 pt-1 text-[11px] font-medium text-[var(--text-muted)]">
                  文档
                </div>
              )}

              {hits.map((hit, idx) => {
                const active = idx === selectedIndex;
                const displayTitle = getNoteDisplayTitle(hit);
                return (
                  <button
                    key={hit.id}
                    type="button"
                    data-testid={`search-hit-${hit.id}`}
                    onMouseEnter={() => setSelectedIndex(idx)}
                    onClick={() => handleActivateIndex(idx)}
                    className={`flex w-full flex-col gap-1 rounded-[10px] px-3 py-2.5 text-left transition-colors ${
                      active ? 'bg-[var(--bg-active)]' : 'hover:bg-[var(--bg-hover)]'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-sm font-medium text-[var(--text-primary)]">
                        {highlightMatches(displayTitle, query)}
                      </span>
                      {renderLocationBadge(hit.id)}
                    </div>
                    {(hit.snippet || hit.excerpt) && (
                      <p className="line-clamp-2 text-xs leading-relaxed text-[var(--text-secondary)]">
                        {highlightMatches(hit.snippet || hit.excerpt, query)}
                      </p>
                    )}
                  </button>
                );
              })}

              {matchingWhiteboards.length > 0 && (
                <div className="pt-1" data-testid="search-whiteboard-results">
                  <div className="px-2.5 pb-1 pt-1 text-[11px] font-medium text-[var(--text-muted)]">
                    白板
                  </div>
                  <div className="space-y-0.5">
                    {matchingWhiteboards.map((wb, wIdx) => {
                      const flatIdx = hits.length + wIdx;
                      const active = flatIdx === selectedIndex;
                      const displayTitle = wb.title.trim() || '未命名白板';
                      return (
                        <button
                          key={wb.id}
                          type="button"
                          data-testid={`search-wb-hit-${wb.id}`}
                          onMouseEnter={() => setSelectedIndex(flatIdx)}
                          onClick={() => handleActivateIndex(flatIdx)}
                          className={`flex w-full items-center justify-between gap-3 rounded-[10px] px-3 py-2 text-left transition-colors ${
                            active ? 'bg-[var(--bg-active)]' : 'hover:bg-[var(--bg-hover)]'
                          }`}
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <PenTool className="h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-60" />
                            <div className="min-w-0">
                              <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                                {highlightMatches(displayTitle, query)}
                              </div>
                              <div className="text-[11px] text-[var(--text-muted)]">
                                {wb.element_count} 个元素 · {formatRelativeTime(wb.updated_at)}
                              </div>
                            </div>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5">
                            <span className="inline-flex items-center gap-1 rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                              白板
                            </span>
                            {active && <CornerDownLeft className="h-3.5 w-3.5 opacity-60" />}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {templateActions.length > 0 && (
                <div className="pt-1" data-testid="search-template-results">
                  <div className="px-2.5 pb-1 pt-1 text-[11px] font-medium text-[var(--text-muted)]">
                    使用模板新建
                  </div>
                  <div className="space-y-0.5">
                    {templateActions.map((item, tIdx) => {
                      const flatIdx = hits.length + matchingWhiteboards.length + tIdx;
                      const active = flatIdx === selectedIndex;
                      const isDb = item.kind === 'template-database';
                      const tpl = item.template;
                      return (
                        <button
                          key={`${item.kind}-${tpl.id}`}
                          type="button"
                          data-testid={
                            isDb
                              ? `search-template-db-${tpl.id}`
                              : `search-template-note-${tpl.id}`
                          }
                          onMouseEnter={() => setSelectedIndex(flatIdx)}
                          onClick={() => handleActivateIndex(flatIdx)}
                          className={`flex w-full items-center justify-between gap-3 rounded-[10px] px-3 py-2 text-left transition-colors ${
                            active ? 'bg-[var(--bg-active)]' : 'hover:bg-[var(--bg-hover)]'
                          }`}
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <span className="flex h-5 w-5 shrink-0 items-center justify-center text-sm leading-none">
                              {tpl.icon || (
                                <LayoutTemplate className="h-4 w-4 text-[var(--icon-primary)] opacity-60" />
                              )}
                            </span>
                            <div className="min-w-0">
                              <div className="truncate text-sm font-medium text-[var(--text-primary)]">
                                使用模板「
                                {highlightMatches(tpl.name, query)}
                                {isDb ? '」新建数据表笔记' : '」新建笔记'}
                              </div>
                              {tpl.description && (
                                <div className="truncate text-xs text-[var(--text-muted)]">
                                  {highlightMatches(tpl.description, query)}
                                </div>
                              )}
                            </div>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5">
                            <span className="inline-flex items-center gap-1 rounded-[6px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                              {isDb ? (
                                <>
                                  <Table2 className="h-2.5 w-2.5" />
                                  数据表
                                </>
                              ) : (
                                <>
                                  <FileText className="h-2.5 w-2.5" />
                                  普通笔记
                                </>
                              )}
                            </span>
                            {active && <CornerDownLeft className="h-3.5 w-3.5 opacity-60" />}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {hits.length === 0 &&
                matchingWhiteboards.length === 0 &&
                templateActions.length === 0 && (
                <div className="px-3 py-4 text-center text-xs text-[var(--text-muted)]">
                  未找到包含「{query.trim()}」的文档、白板或模板
                </div>
              )}

              <button
                type="button"
                data-testid="search-create-note-btn"
                onMouseEnter={() => setSelectedIndex(commandItems.length - 1)}
                onClick={() => handleActivateIndex(commandItems.length - 1)}
                className={`mt-1 flex w-full items-center justify-between rounded-[10px] border border-dashed border-[var(--border-subtle)] px-3 py-2.5 text-left text-xs transition-colors ${
                  selectedIndex === commandItems.length - 1
                    ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)]'
                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                <span className="flex items-center gap-2">
                  <Plus className="h-3.5 w-3.5" />
                  <span>以「{query.trim()}」新建空白文档</span>
                </span>
                <CornerDownLeft className="h-3.5 w-3.5 opacity-60" />
              </button>
            </div>
          )}
        </div>

        {/* Footer hints */}
        <div className="hidden items-center justify-between border-t border-[var(--border-faint)] px-4 py-2 text-[11px] text-[var(--text-muted)] sm:flex">
          <div className="flex items-center gap-3">
            <span>↑↓ 选择</span>
            <span>↵ 打开</span>
            <span>ESC 关闭</span>
          </div>
          <span>本地实时全文检索</span>
        </div>
      </div>
    </div>
  );
}

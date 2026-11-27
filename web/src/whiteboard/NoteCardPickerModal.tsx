import {
  Check,
  CornerDownLeft,
  Crosshair,
  FilePlus2,
  FileText,
  Folder,
  Layers,
  Search,
  X,
} from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { formatRelativeTime } from '../components/ui/utils';
import type { WhiteboardNoteItem } from './types';

export interface NoteCardPickerModalProps {
  open: boolean;
  notes: WhiteboardNoteItem[];
  attachedNoteIds?: ReadonlySet<string> | readonly string[];
  onSelect: (note: WhiteboardNoteItem) => void;
  onSelectMultiple?: (notes: WhiteboardNoteItem[]) => void;
  onFocusAttachedNote?: (noteId: string) => void;
  onCreateNote?: (title: string) => Promise<WhiteboardNoteItem | null> | WhiteboardNoteItem | null;
  onClose: () => void;
}

export function NoteCardPickerModal({
  open,
  notes,
  attachedNoteIds,
  onSelect,
  onSelectMultiple,
  onFocusAttachedNote,
  onCreateNote,
  onClose,
}: NoteCardPickerModalProps) {
  const [query, setQuery] = useState('');
  const [selectedIndex, setSelectedIndex] = useState(0);
  const [checkedIds, setCheckedIds] = useState<Set<string>>(() => new Set());
  const [creating, setCreating] = useState(false);

  const attachedSet = useMemo(() => {
    if (!attachedNoteIds) return new Set<string>();
    return attachedNoteIds instanceof Set ? attachedNoteIds : new Set(attachedNoteIds);
  }, [attachedNoteIds]);

  const notesById = useMemo(() => {
    const m = new Map<string, WhiteboardNoteItem>();
    for (const n of notes) m.set(n.id, n);
    return m;
  }, [notes]);

  useEffect(() => {
    if (open) {
      setQuery('');
      setSelectedIndex(0);
      setCheckedIds(new Set());
      setCreating(false);
    }
  }, [open]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return notes.slice(0, 32);
    return notes
      .filter(
        (n) =>
          n.title.toLowerCase().includes(q) ||
          n.folderPath.toLowerCase().includes(q) ||
          n.excerpt.toLowerCase().includes(q) ||
          (n.tags ?? []).some((t) => t.toLowerCase().includes(q)),
      )
      .slice(0, 32);
  }, [notes, query]);

  useEffect(() => {
    setSelectedIndex(0);
  }, [query]);

  useEffect(() => {
    if (filtered.length > 0 && selectedIndex >= filtered.length) {
      setSelectedIndex(filtered.length - 1);
    }
  }, [filtered.length, selectedIndex]);

  const toggleChecked = (noteId: string) => {
    setCheckedIds((prev) => {
      const next = new Set(prev);
      if (next.has(noteId)) next.delete(noteId);
      else next.add(noteId);
      return next;
    });
  };

  const handleBatchAttach = () => {
    if (checkedIds.size === 0) return;
    const picked: WhiteboardNoteItem[] = [];
    for (const id of checkedIds) {
      const note = notesById.get(id);
      if (note) picked.push(note);
    }
    if (picked.length === 0) return;
    if (onSelectMultiple) {
      onSelectMultiple(picked);
    } else if (picked[0]) {
      onSelect(picked[0]);
    }
    setCheckedIds(new Set());
  };

  const handleCreateAndAttach = async () => {
    if (!onCreateNote || creating) return;
    setCreating(true);
    try {
      await onCreateNote(query.trim());
    } finally {
      setCreating(false);
    }
  };

  if (!open) return null;

  const trimmedQuery = query.trim();

  return (
    <div
      data-wb-overlay="notecard-picker"
      className="fixed inset-0 z-[70] flex items-start justify-center bg-black/25 px-4 pt-[12vh] backdrop-blur-[1px]"
      onPointerDown={(e) => e.stopPropagation()}
      onClick={onClose}
      data-testid="whiteboard-notecard-picker-backdrop"
    >
      <div
        role="dialog"
        aria-label="附加 Mote 笔记到白板"
        data-testid="whiteboard-notecard-picker"
        className="mote-popover flex max-h-[68vh] w-full max-w-lg flex-col overflow-hidden rounded-[16px]"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Search header */}
        <div className="flex items-center gap-2.5 border-b border-[var(--border-faint)] px-3.5 py-2.5">
          <Search className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
          <input
            autoFocus
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              e.stopPropagation();
              if (e.key === 'Escape') {
                e.preventDefault();
                onClose();
              } else if (e.key === 'ArrowDown') {
                e.preventDefault();
                if (filtered.length > 0) setSelectedIndex((i) => (i + 1) % filtered.length);
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                if (filtered.length > 0) {
                  setSelectedIndex((i) => (i - 1 + filtered.length) % filtered.length);
                }
              } else if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault();
                if (checkedIds.size > 0 && onSelectMultiple) {
                  handleBatchAttach();
                  return;
                }
                const target = filtered[selectedIndex];
                if (target) {
                  onSelect(target);
                } else if (onCreateNote) {
                  void handleCreateAndAttach();
                }
              }
            }}
            placeholder="搜索标题、目录或摘要，单击快速附加或勾选批量附加…"
            aria-label="搜索笔记"
            data-testid="whiteboard-notecard-search-input"
            className="min-w-0 flex-1 bg-transparent text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none"
          />
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭选择器"
            className="rounded-[6px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>

        {/* Scrollable note list */}
        <div className="flex-1 overflow-y-auto p-1.5 mote-scroll">
          {filtered.length === 0 ? (
            <div className="py-10 text-center text-xs text-[var(--text-muted)]">
              {notes.length === 0
                ? '工作区暂无可附加的笔记'
                : `未找到与「${trimmedQuery}」匹配的笔记`}
            </div>
          ) : (
            <div className="space-y-0.5">
              {filtered.map((note, idx) => {
                const active = idx === selectedIndex;
                const isAttached = attachedSet.has(note.id);
                const isChecked = checkedIds.has(note.id);
                return (
                  <div
                    key={note.id}
                    onMouseEnter={() => setSelectedIndex(idx)}
                    className={`group flex w-full items-center gap-1.5 rounded-[10px] pr-2 transition-colors ${
                      isChecked
                        ? 'bg-[var(--accent-soft)]/70'
                        : active
                          ? 'bg-[var(--bg-active)]'
                          : 'hover:bg-[var(--bg-hover)]'
                    }`}
                  >
                    {/* Main clickable area: 1-step instant attach */}
                    <button
                      type="button"
                      data-testid={`whiteboard-notecard-option-${note.id}`}
                      onClick={() => onSelect(note)}
                      className="flex min-w-0 flex-1 items-start justify-between gap-2.5 py-2 pl-3 pr-1 text-left"
                    >
                      <div className="flex min-w-0 items-start gap-2.5">
                        <FileText className="mt-0.5 h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-60" />
                        <div className="min-w-0">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate text-xs font-medium text-[var(--text-primary)]">
                              {note.title || '无标题'}
                            </span>
                            {isAttached && (
                              <span
                                data-testid={`wb-picker-attached-badge-${note.id}`}
                                className="shrink-0 rounded-full bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] font-normal text-[var(--text-muted)]"
                              >
                                已附加
                              </span>
                            )}
                          </div>
                          {note.excerpt && (
                            <div className="mt-0.5 line-clamp-1 text-[11px] text-[var(--text-muted)]">
                              {note.excerpt}
                            </div>
                          )}
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5 pt-0.5">
                        {note.folderPath && (
                          <span className="inline-flex max-w-[96px] items-center gap-1 truncate rounded-[5px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                            <Folder className="h-2.5 w-2.5 shrink-0" />
                            <span className="truncate">{note.folderPath}</span>
                          </span>
                        )}
                        <span className="text-[10px] tabular-nums text-[var(--text-muted)]">
                          {formatRelativeTime(note.updatedAt)}
                        </span>
                        {active && checkedIds.size === 0 && (
                          <CornerDownLeft className="h-3 w-3 opacity-55" />
                        )}
                      </div>
                    </button>

                    {/* Optional locate existing card action */}
                    {isAttached && onFocusAttachedNote && (
                      <button
                        type="button"
                        data-testid={`wb-picker-locate-${note.id}`}
                        title="定位画布上的已有卡片"
                        aria-label={`定位 ${note.title || '无标题'}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          onFocusAttachedNote(note.id);
                        }}
                        className="flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px] text-[var(--text-muted)] opacity-70 transition-colors hover:bg-[var(--bg-paper)] hover:text-[var(--accent)] hover:opacity-100"
                      >
                        <Crosshair className="h-3 w-3" />
                      </button>
                    )}

                    {/* Right-side multi-select checkbox */}
                    {onSelectMultiple && (
                      <button
                        type="button"
                        role="checkbox"
                        aria-checked={isChecked}
                        aria-label={`多选 ${note.title || '无标题'}`}
                        data-testid={`whiteboard-notecard-check-${note.id}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          toggleChecked(note.id);
                        }}
                        className={`flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-[5px] border transition-colors ${
                          isChecked
                            ? 'border-[var(--accent)] bg-[var(--accent)] text-white'
                            : 'border-[var(--border-subtle)] bg-[var(--bg-paper)] text-transparent hover:border-[var(--accent)]'
                        }`}
                      >
                        <Check className="h-3 w-3" strokeWidth={2.5} />
                      </button>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </div>

        {/* Quiet Footer: Create & Attach + Batch Attach bar */}
        {(onCreateNote || checkedIds.size > 0) && (
          <div className="flex shrink-0 items-center justify-between gap-2 border-t border-[var(--border-faint)] bg-[var(--bg-subtle)]/45 px-3 py-2">
            {onCreateNote ? (
              <button
                type="button"
                disabled={creating}
                data-testid="whiteboard-notecard-create-attach"
                onClick={() => void handleCreateAndAttach()}
                className="inline-flex min-w-0 items-center gap-1.5 rounded-[8px] px-2.5 py-1.5 text-xs font-medium text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-50"
              >
                <FilePlus2 className="h-3.5 w-3.5 shrink-0 text-[var(--accent)]" />
                <span className="truncate">
                  {creating
                    ? '正在新建笔记…'
                    : trimmedQuery
                      ? `+ 新建「${trimmedQuery}」并附加到白板`
                      : '+ 新建笔记并附加到白板'}
                </span>
              </button>
            ) : (
              <span />
            )}

            {checkedIds.size > 0 && onSelectMultiple && (
              <div className="flex shrink-0 items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => setCheckedIds(new Set())}
                  className="rounded-[7px] px-2 py-1 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  清空
                </button>
                <button
                  type="button"
                  data-testid="whiteboard-notecard-batch-attach"
                  onClick={handleBatchAttach}
                  className="inline-flex items-center gap-1.5 rounded-[8px] bg-[var(--text-primary)] px-3 py-1.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-90"
                >
                  <Layers className="h-3.5 w-3.5" />
                  <span>批量附加 {checkedIds.size} 篇笔记</span>
                </button>
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

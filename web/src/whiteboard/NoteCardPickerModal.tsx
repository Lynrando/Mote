import { CornerDownLeft, FileText, Folder, Search, X } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { formatRelativeTime } from '../components/ui/utils';
import type { WhiteboardNoteItem } from './types';

export interface NoteCardPickerModalProps {
  open: boolean;
  notes: WhiteboardNoteItem[];
  onSelect: (note: WhiteboardNoteItem) => void;
  onClose: () => void;
}

export function NoteCardPickerModal({
  open,
  notes,
  onSelect,
  onClose,
}: NoteCardPickerModalProps) {
  const [query, setQuery] = useState('');
  const [selectedIndex, setSelectedIndex] = useState(0);

  useEffect(() => {
    if (open) {
      setQuery('');
      setSelectedIndex(0);
    }
  }, [open]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return notes.slice(0, 24);
    return notes
      .filter(
        (n) =>
          n.title.toLowerCase().includes(q) ||
          n.folderPath.toLowerCase().includes(q) ||
          n.excerpt.toLowerCase().includes(q),
      )
      .slice(0, 24);
  }, [notes, query]);

  useEffect(() => {
    setSelectedIndex(0);
  }, [query]);

  useEffect(() => {
    if (filtered.length > 0 && selectedIndex >= filtered.length) {
      setSelectedIndex(filtered.length - 1);
    }
  }, [filtered.length, selectedIndex]);

  if (!open) return null;

  return (
    <div
      className="fixed inset-0 z-[70] flex items-start justify-center bg-black/25 px-4 pt-[14vh] backdrop-blur-[1px]"
      onPointerDown={(e) => e.stopPropagation()}
      onClick={onClose}
      data-testid="whiteboard-notecard-picker-backdrop"
    >
      <div
        role="dialog"
        aria-label="插入 Mote 笔记卡片"
        data-testid="whiteboard-notecard-picker"
        className="mote-popover flex max-h-[62vh] w-full max-w-md flex-col overflow-hidden rounded-[16px]"
        onClick={(e) => e.stopPropagation()}
      >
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
                const target = filtered[selectedIndex];
                if (target) onSelect(target);
              }
            }}
            placeholder="搜索并插入 Mote 笔记卡片…"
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

        <div className="flex-1 overflow-y-auto p-1.5 mote-scroll">
          {filtered.length === 0 ? (
            <div className="py-10 text-center text-xs text-[var(--text-muted)]">
              {notes.length === 0 ? '工作区暂无可插入的笔记' : `未找到与「${query.trim()}」匹配的笔记`}
            </div>
          ) : (
            <div className="space-y-0.5">
              {filtered.map((note, idx) => {
                const active = idx === selectedIndex;
                return (
                  <button
                    key={note.id}
                    type="button"
                    data-testid={`whiteboard-notecard-option-${note.id}`}
                    onMouseEnter={() => setSelectedIndex(idx)}
                    onClick={() => onSelect(note)}
                    className={`flex w-full items-start justify-between gap-2.5 rounded-[10px] px-3 py-2 text-left transition-colors ${
                      active ? 'bg-[var(--bg-active)]' : 'hover:bg-[var(--bg-hover)]'
                    }`}
                  >
                    <div className="flex min-w-0 items-start gap-2.5">
                      <FileText className="mt-0.5 h-4 w-4 shrink-0 text-[var(--icon-primary)] opacity-60" />
                      <div className="min-w-0">
                        <div className="truncate text-xs font-medium text-[var(--text-primary)]">
                          {note.title || '无标题'}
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
                        <span className="inline-flex max-w-[100px] items-center gap-1 truncate rounded-[5px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                          <Folder className="h-2.5 w-2.5 shrink-0" />
                          <span className="truncate">{note.folderPath}</span>
                        </span>
                      )}
                      <span className="text-[10px] text-[var(--text-muted)]">
                        {formatRelativeTime(note.updatedAt)}
                      </span>
                      {active && <CornerDownLeft className="h-3 w-3 opacity-55" />}
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

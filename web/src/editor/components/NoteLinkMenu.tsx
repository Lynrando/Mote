import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react';
import { FileText, Folder, Plus } from 'lucide-react';
import type { LinkableNoteItem, NoteHeadingItem, NoteLinkTrigger } from '../types';

export type NoteLinkMenuEntry =
  | {
      kind: 'note';
      note: LinkableNoteItem;
      isSameFolder: boolean;
      heading: string;
    }
  | {
      kind: 'heading';
      note: LinkableNoteItem;
      heading: NoteHeadingItem;
    }
  | {
      kind: 'create';
      title: string;
      heading: string;
    };

export interface NoteLinkMenuHandle {
  onKeyDown: (event: KeyboardEvent) => boolean;
}

export interface NoteLinkMenuProps {
  items: NoteLinkMenuEntry[];
  query: string;
  trigger: NoteLinkTrigger;
  command: (entry: NoteLinkMenuEntry) => void;
  /** Resolved target note when in `[[note#` heading autocomplete mode. */
  headingTargetNote?: LinkableNoteItem | null;
  /** True while asynchronously fetching headings for `headingTargetNote`. */
  headingsLoading?: boolean;
}

export const NoteLinkMenu = forwardRef<NoteLinkMenuHandle, NoteLinkMenuProps>(
  function NoteLinkMenu(
    { items, query, trigger, command, headingTargetNote = null, headingsLoading = false },
    ref,
  ) {
    const [selectedIndex, setSelectedIndex] = useState(0);
    const listRef = useRef<HTMLDivElement>(null);
    const navModeRef = useRef<'keyboard' | 'mouse'>('keyboard');

    useEffect(() => {
      setSelectedIndex(0);
      navModeRef.current = 'keyboard';
    }, [items]);

    useEffect(() => {
      const activeEl = listRef.current?.querySelector<HTMLElement>('[data-active="true"]');
      if (activeEl && typeof activeEl.scrollIntoView === 'function') {
        activeEl.scrollIntoView({ block: 'nearest' });
      }
    }, [selectedIndex]);

    const selectEntry = (index: number) => {
      const target = items[index];
      if (target) {
        command(target);
      }
    };

    useImperativeHandle(ref, () => ({
      onKeyDown: (event: KeyboardEvent) => {
        if (event.isComposing || event.keyCode === 229) return false;
        if (items.length === 0) return false;

        if (event.key === 'ArrowUp' || (event.key === 'Tab' && event.shiftKey)) {
          event.preventDefault();
          navModeRef.current = 'keyboard';
          setSelectedIndex((prev) => (prev + items.length - 1) % items.length);
          return true;
        }
        if (event.key === 'ArrowDown' || (event.key === 'Tab' && !event.shiftKey)) {
          event.preventDefault();
          navModeRef.current = 'keyboard';
          setSelectedIndex((prev) => (prev + 1) % items.length);
          return true;
        }
        if (event.key === 'Enter') {
          event.preventDefault();
          selectEntry(selectedIndex);
          return true;
        }
        return false;
      },
    }));

    const noteItemsCount = items.filter((entry) => entry.kind === 'note').length;
    const isHeadingMode = headingTargetNote !== null;
    const headingFilterQuery = (() => {
      const hashIdx = query.indexOf('#');
      return hashIdx !== -1 ? query.slice(hashIdx + 1).trim() : '';
    })();

    return (
      <div
        className={`mote-notelink-menu ${isHeadingMode ? 'is-heading-mode' : ''}`}
        role="listbox"
        aria-label={
          isHeadingMode
            ? '跳转到标题菜单'
            : trigger === 'mention'
              ? '提及笔记菜单'
              : '双链笔记菜单'
        }
        data-trigger={trigger}
        data-mode={isHeadingMode ? 'heading' : 'note'}
        ref={listRef}
        onMouseMove={() => {
          navModeRef.current = 'mouse';
        }}
      >
        <div className="mote-notelink-menu-header">
          <span className="mote-notelink-menu-title">
            {isHeadingMode
              ? '跳转到标题'
              : trigger === 'mention'
                ? '提及笔记'
                : '链接到笔记'}
          </span>
          {isHeadingMode && headingTargetNote ? (
            <span className="mote-notelink-menu-target-note" title={headingTargetNote.title}>
              <span className="mote-notelink-menu-target-name">
                {headingTargetNote.title.trim() || '无标题笔记'}
              </span>
              <span className="mote-notelink-menu-trigger-badge" aria-hidden="true">
                #
              </span>
            </span>
          ) : (
            <span className="mote-notelink-menu-trigger-badge" aria-hidden="true">
              {trigger === 'mention' ? '@' : '[['}
            </span>
          )}
        </div>

        {isHeadingMode && headingsLoading ? (
          <div className="mote-notelink-menu-empty" data-notelink-loading="true">
            正在读取标题…
          </div>
        ) : items.length === 0 ? (
          <div className="mote-notelink-menu-empty">
            {isHeadingMode
              ? headingFilterQuery
                ? `未找到与 “${headingFilterQuery}” 匹配的标题`
                : '该笔记暂无标题'
              : query.trim()
                ? `未找到与 “${query.trim()}” 匹配的笔记`
                : '暂无可链接的笔记'}
          </div>
        ) : (
          <div className="mote-notelink-menu-list">
            {items.map((entry, idx) => {
              const isActive = idx === selectedIndex;

              if (entry.kind === 'heading') {
                const level = Math.max(1, Math.min(4, entry.heading.level || 1));
                const isToggle = entry.heading.kind === 'toggleHeading';
                const badgeText = isToggle ? `▸ H${level}` : `H${level}`;
                return (
                  <button
                    key={`heading:${entry.note.id}:${idx}:${entry.heading.text}`}
                    type="button"
                    role="option"
                    aria-selected={isActive}
                    data-active={isActive ? 'true' : 'false'}
                    data-notelink-heading={entry.heading.text}
                    data-heading-level={String(level)}
                    data-heading-kind={entry.heading.kind}
                    className={`mote-notelink-item mote-notelink-item--heading ${
                      isActive ? 'is-active' : ''
                    }`}
                    onMouseEnter={() => {
                      if (navModeRef.current === 'mouse') {
                        setSelectedIndex(idx);
                      }
                    }}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => selectEntry(idx)}
                  >
                    <span
                      className={`mote-notelink-heading-badge mote-notelink-heading-badge--h${level} ${
                        isToggle ? 'is-toggle' : ''
                      }`}
                      aria-hidden="true"
                    >
                      {badgeText}
                    </span>
                    <span className="mote-notelink-item-body">
                      <span className="mote-notelink-heading-text">{entry.heading.text}</span>
                    </span>
                  </button>
                );
              }

              if (entry.kind === 'create') {
                return (
                  <div
                    key={`create:${entry.title}:${entry.heading}`}
                    className={noteItemsCount > 0 ? 'mote-notelink-create-divider' : ''}
                  >
                    <button
                      type="button"
                      role="option"
                      aria-selected={isActive}
                      data-active={isActive ? 'true' : 'false'}
                      data-notelink-create="true"
                      className={`mote-notelink-item mote-notelink-item--create ${
                        isActive ? 'is-active' : ''
                      }`}
                      onMouseEnter={() => {
                        if (navModeRef.current === 'mouse') {
                          setSelectedIndex(idx);
                        }
                      }}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => selectEntry(idx)}
                    >
                      <span className="mote-notelink-item-icon is-create" aria-hidden="true">
                        <Plus size={14} strokeWidth={2} />
                      </span>
                      <span className="mote-notelink-item-body">
                        <span className="mote-notelink-item-name">
                          + 创建并链接 &quot;{entry.title}&quot;
                          {entry.heading && (
                            <span className="mote-notelink-item-heading">#{entry.heading}</span>
                          )}
                        </span>
                      </span>
                    </button>
                  </div>
                );
              }

              const { note, isSameFolder, heading } = entry;
              const displayTitle = note.title.trim() || '无标题笔记';
              const firstLineExcerpt = note.excerpt
                .split(/\r?\n/)
                .map((l) => l.trim())
                .find((l) => l.length > 0 && l !== displayTitle);

              return (
                <button
                  key={note.id}
                  type="button"
                  role="option"
                  aria-selected={isActive}
                  data-active={isActive ? 'true' : 'false'}
                  data-notelink-id={note.id}
                  data-same-folder={isSameFolder ? 'true' : 'false'}
                  className={`mote-notelink-item ${isActive ? 'is-active' : ''}`}
                  onMouseEnter={() => {
                    if (navModeRef.current === 'mouse') {
                      setSelectedIndex(idx);
                    }
                  }}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => selectEntry(idx)}
                >
                  <span className="mote-notelink-item-icon" aria-hidden="true">
                    <FileText size={14} strokeWidth={1.7} />
                  </span>
                  <span className="mote-notelink-item-body">
                    <span className="mote-notelink-item-top">
                      <span className="mote-notelink-item-name">
                        {displayTitle}
                        {heading && (
                          <span className="mote-notelink-item-heading">#{heading}</span>
                        )}
                      </span>
                      {isSameFolder && (
                        <span className="mote-notelink-same-folder">同目录</span>
                      )}
                    </span>
                    {(note.folderPath || firstLineExcerpt) && (
                      <span className="mote-notelink-item-meta">
                        {note.folderPath && (
                          <span className="mote-notelink-item-folder" title={note.folderPath}>
                            <Folder
                              size={10.5}
                              strokeWidth={1.7}
                              className="mote-notelink-item-folder-icon"
                              aria-hidden="true"
                            />
                            <span className="mote-notelink-item-folder-text">
                              {note.folderPath}
                            </span>
                          </span>
                        )}
                        {firstLineExcerpt && (
                          <span className="mote-notelink-item-excerpt">{firstLineExcerpt}</span>
                        )}
                      </span>
                    )}
                  </span>
                </button>
              );
            })}
          </div>
        )}

        <div className="mote-notelink-menu-footer" aria-hidden="true">
          <span>↑↓ / Tab 切换</span>
          <span>↵ 插入</span>
          <span>Esc 关闭</span>
        </div>
      </div>
    );
  },
);

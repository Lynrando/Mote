import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react';
import type { Editor, Range } from '@tiptap/react';
import type { LucideIcon } from 'lucide-react';

export type SlashMenuGroup =
  | '基础块'
  | '折叠标题'
  | '布局'
  | '公式与图表'
  | '媒体与高级'
  | '操作'
  | '模板片段';

export interface SlashMenuItem {
  id: string;
  title: string;
  description: string;
  group: SlashMenuGroup;
  primaryPinyin: string[];
  pinyin: string[];
  keywords: string[];
  shortcut?: string;
  /** Optional micro typographic or emoji glyph inside the 36x36 preview tile (e.g. "H1", "▸H2", "∑"). */
  previewText?: string;
  /** Optional tone modifier for the micro preview tile. */
  previewTone?: 'default' | 'heading' | 'toggle' | 'layout' | 'math' | 'diagram' | 'template';
  icon: LucideIcon;
  action: (ctx: { editor: Editor; range: Range; query: string }) => void;
}

export interface SlashMenuListHandle {
  onKeyDown: (event: KeyboardEvent) => boolean;
}

interface SlashMenuListProps {
  items: SlashMenuItem[];
  command: (item: SlashMenuItem) => void;
  query: string;
}

export const SlashMenuList = forwardRef<SlashMenuListHandle, SlashMenuListProps>(
  function SlashMenuList({ items, command, query }, ref) {
    const [selectedIndex, setSelectedIndex] = useState(0);
    const listRef = useRef<HTMLDivElement>(null);
    // Prevent mouse hover flicker when navigating with keyboard arrows/Tab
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

    const selectItem = (index: number) => {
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
          selectItem(selectedIndex);
          return true;
        }
        return false;
      },
    }));

    return (
      <div
        className="mote-slash-menu"
        role="listbox"
        aria-label="插入块菜单"
        ref={listRef}
        onMouseMove={() => {
          navModeRef.current = 'mouse';
        }}
      >
        {items.length === 0 ? (
          <div className="mote-slash-empty">
            未找到与 “{query}” 匹配的块，按 Esc 退出
          </div>
        ) : (
          items.map((item, idx) => {
            const Icon = item.icon;
            const isActive = idx === selectedIndex;
            const prevGroup = idx > 0 ? items[idx - 1]?.group : null;
            const showGroup = item.group !== prevGroup;

            return (
              <div key={item.id} className={showGroup && idx > 0 ? 'mote-slash-group-start' : ''}>
                {showGroup && <div className="mote-slash-group-label">{item.group}</div>}
                <button
                  type="button"
                  role="option"
                  aria-selected={isActive}
                  data-active={isActive ? 'true' : 'false'}
                  data-slash-id={item.id}
                  data-slash-group={item.group}
                  className={`mote-slash-item ${isActive ? 'is-active' : ''}`}
                  onMouseEnter={() => {
                    if (navModeRef.current === 'mouse') {
                      setSelectedIndex(idx);
                    }
                  }}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => selectItem(idx)}
                >
                  <span
                    className={`mote-slash-item-icon mote-slash-item-icon--${item.previewTone ?? 'default'}`}
                    aria-hidden="true"
                  >
                    {item.previewText ? (
                      <span className="mote-slash-item-glyph">{item.previewText}</span>
                    ) : (
                      <Icon size={17} strokeWidth={1.8} />
                    )}
                  </span>
                  <span className="mote-slash-item-body">
                    <span className="mote-slash-item-title">{item.title}</span>
                    <span className="mote-slash-item-desc">{item.description}</span>
                  </span>
                  {item.shortcut && <span className="mote-slash-item-hint">{item.shortcut}</span>}
                </button>
              </div>
            );
          })
        )}

        <div className="mote-slash-footer" aria-hidden="true">
          <span>↑↓ / Tab 切换</span>
          <span>↵ 插入</span>
          <span>Esc 关闭</span>
        </div>
      </div>
    );
  },
);

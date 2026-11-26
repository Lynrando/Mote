import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react';
import type { Editor, Range } from '@tiptap/react';
import type { LucideIcon } from 'lucide-react';

export interface SlashMenuItem {
  id: string;
  title: string;
  description: string;
  group: '基础块' | '媒体与高级' | '笔记归类';
  primaryPinyin: string[];
  pinyin: string[];
  keywords: string[];
  shortcut?: string;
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
  function SlashMenuList({ items, command }, ref) {
    const [selectedIndex, setSelectedIndex] = useState(0);
    const listRef = useRef<HTMLDivElement>(null);

    useEffect(() => {
      setSelectedIndex(0);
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

        if (event.key === 'ArrowUp') {
          event.preventDefault();
          setSelectedIndex((prev) => (prev + items.length - 1) % items.length);
          return true;
        }
        if (event.key === 'ArrowDown') {
          event.preventDefault();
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
      <div className="mote-slash-menu" role="listbox" aria-label="插入块菜单" ref={listRef}>
        {items.length === 0 ? (
          <div className="mote-slash-empty">未找到匹配块，按 Esc 退出</div>
        ) : (
          items.map((item, idx) => {
            const Icon = item.icon;
            const isActive = idx === selectedIndex;
            const prevGroup = idx > 0 ? items[idx - 1]?.group : null;
            const showGroup = item.group !== prevGroup;

            return (
              <div key={item.id}>
                {showGroup && <div className="mote-slash-group-label">{item.group}</div>}
                <button
                  type="button"
                  role="option"
                  aria-selected={isActive}
                  data-active={isActive ? 'true' : 'false'}
                  data-slash-id={item.id}
                  className={`mote-slash-item ${isActive ? 'is-active' : ''}`}
                  onMouseEnter={() => setSelectedIndex(idx)}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => selectItem(idx)}
                >
                  <span className="mote-slash-item-icon">
                    <Icon size={16} strokeWidth={1.85} />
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
      </div>
    );
  },
);

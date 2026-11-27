import { useCallback, useEffect, useRef, useState, type RefObject } from 'react';
import type { Editor } from '@tiptap/react';
import {
  extractDocHeadings,
  resolveHeadingDomElement,
  scrollToHeadingAtPos,
  type DocHeadingEntry,
} from '../headingAnchor';

export interface FloatingTocProps {
  editor: Editor;
  rootRef?: RefObject<HTMLDivElement | null>;
}

const HOVER_CLOSE_DELAY_MS = 140;

function computeHeadingSignature(items: readonly DocHeadingEntry[]): string {
  return items
    .map((h) => `${h.pos}:${h.level}:${h.kind}:${h.open ? '1' : '0'}:${h.text}`)
    .join('\n');
}

function findScrollContainer(el: HTMLElement | null): HTMLElement | Window {
  if (typeof window === 'undefined') return globalThis as unknown as Window;
  let curr = el?.parentElement ?? null;
  while (curr && curr !== document.body && curr !== document.documentElement) {
    const style = window.getComputedStyle(curr);
    const overflowY = style.overflowY;
    if (overflowY === 'auto' || overflowY === 'scroll' || overflowY === 'overlay') {
      return curr;
    }
    curr = curr.parentElement;
  }
  return window;
}

export function FloatingToc({ editor, rootRef }: FloatingTocProps) {
  const [headings, setHeadings] = useState<DocHeadingEntry[]>(() =>
    editor.isDestroyed ? [] : extractDocHeadings(editor.state.doc),
  );
  const [activeIndex, setActiveIndex] = useState(0);
  const [expanded, setExpanded] = useState(false);

  const sigRef = useRef<string>(computeHeadingSignature(headings));
  const closeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const headingsRef = useRef<DocHeadingEntry[]>(headings);
  headingsRef.current = headings;

  const syncHeadings = useCallback(() => {
    if (editor.isDestroyed) return;
    const next = extractDocHeadings(editor.state.doc);
    const nextSig = computeHeadingSignature(next);
    if (nextSig !== sigRef.current) {
      sigRef.current = nextSig;
      setHeadings(next);
      setActiveIndex((prev) => (next.length === 0 ? 0 : Math.min(prev, next.length - 1)));
    }
  }, [editor]);

  const syncActiveHeading = useCallback(() => {
    if (editor.isDestroyed) return;
    const list = headingsRef.current;
    if (list.length < 2) return;

    const scrollTarget = findScrollContainer(rootRef?.current ?? null);
    const thresholdTop =
      scrollTarget instanceof HTMLElement
        ? scrollTarget.getBoundingClientRect().top + 140
        : 140;

    let bestIdx = 0;
    let measuredAny = false;

    for (let i = 0; i < list.length; i += 1) {
      const entry = list[i]!;
      const domEl = resolveHeadingDomElement(
        editor,
        entry.pos,
        entry.kind === 'toggleHeading',
        entry.text,
      );
      if (!domEl) continue;
      const rect = domEl.getBoundingClientRect();
      if (rect.height === 0 && rect.top === 0) continue;
      measuredAny = true;
      if (rect.top <= thresholdTop) {
        bestIdx = i;
      } else {
        break;
      }
    }

    if (!measuredAny) {
      // Fallback for jsdom / unmeasured layout: derive active heading from current selection pos
      const selFrom = editor.state.selection.from;
      for (let i = 0; i < list.length; i += 1) {
        if (list[i]!.pos <= selFrom) {
          bestIdx = i;
        } else {
          break;
        }
      }
    }

    setActiveIndex(bestIdx);
  }, [editor, rootRef]);

  useEffect(() => {
    syncHeadings();
    syncActiveHeading();

    const onTransaction = () => {
      syncHeadings();
    };
    const onSelectionUpdate = () => {
      syncActiveHeading();
    };

    editor.on('transaction', onTransaction);
    editor.on('selectionUpdate', onSelectionUpdate);

    return () => {
      editor.off('transaction', onTransaction);
      editor.off('selectionUpdate', onSelectionUpdate);
    };
  }, [editor, syncHeadings, syncActiveHeading]);

  useEffect(() => {
    if (headings.length < 2) return;
    const scrollTarget = findScrollContainer(rootRef?.current ?? null);
    let rafId = 0;

    const onScroll = () => {
      if (rafId) return;
      rafId = requestAnimationFrame(() => {
        rafId = 0;
        syncActiveHeading();
      });
    };

    scrollTarget.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      scrollTarget.removeEventListener('scroll', onScroll);
      if (rafId) cancelAnimationFrame(rafId);
    };
  }, [headings.length, rootRef, syncActiveHeading]);

  useEffect(() => {
    return () => {
      if (closeTimerRef.current !== null) {
        clearTimeout(closeTimerRef.current);
      }
    };
  }, []);

  const clearCloseTimer = () => {
    if (closeTimerRef.current !== null) {
      clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  };

  const handleMouseEnter = () => {
    clearCloseTimer();
    setExpanded(true);
  };

  const handleMouseLeave = () => {
    clearCloseTimer();
    closeTimerRef.current = setTimeout(() => {
      closeTimerRef.current = null;
      setExpanded(false);
    }, HOVER_CLOSE_DELAY_MS);
  };

  const handleSelectHeading = (entry: DocHeadingEntry, idx: number) => {
    setActiveIndex(idx);
    scrollToHeadingAtPos(editor, entry.pos, entry.kind === 'toggleHeading', entry.text);
  };

  if (headings.length < 2) {
    return null;
  }

  return (
    <nav
      className={`mote-floating-toc ${expanded ? 'is-expanded' : ''}`}
      aria-label="文档大纲"
      data-testid="floating-toc"
      onMouseEnter={handleMouseEnter}
      onMouseLeave={handleMouseLeave}
    >
      <div
        className="mote-floating-toc-ticks"
        role="presentation"
        data-testid="floating-toc-ticks"
      >
        {headings.map((item, idx) => {
          const isActive = idx === activeIndex;
          return (
            <button
              key={`tick:${item.pos}:${idx}`}
              type="button"
              tabIndex={-1}
              className={`mote-floating-toc-tick mote-floating-toc-tick--h${item.level} ${
                isActive ? 'is-active' : ''
              } ${!item.open ? 'is-collapsed' : ''}`}
              data-level={String(item.level)}
              data-active={isActive ? 'true' : 'false'}
              data-collapsed={!item.open ? 'true' : 'false'}
              aria-label={`跳转到：${item.text}`}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => handleSelectHeading(item, idx)}
            />
          );
        })}
      </div>

      {expanded && (
        <div
          className="mote-floating-toc-card"
          role="region"
          aria-label="大纲目录"
          data-testid="floating-toc-card"
        >
          <div className="mote-floating-toc-header">
            <span className="mote-floating-toc-title">大纲</span>
            <span className="mote-floating-toc-count">{headings.length}</span>
          </div>
          <div className="mote-floating-toc-list">
            {headings.map((item, idx) => {
              const isActive = idx === activeIndex;
              const isToggle = item.kind === 'toggleHeading';
              const isCollapsed = isToggle && !item.open;
              return (
                <button
                  key={`item:${item.pos}:${idx}`}
                  type="button"
                  className={`mote-floating-toc-item mote-floating-toc-item--h${item.level} ${
                    isActive ? 'is-active' : ''
                  } ${isCollapsed ? 'is-collapsed' : ''}`}
                  style={{ paddingLeft: `${8 + (item.level - 1) * 11}px` }}
                  data-toc-pos={String(item.pos)}
                  data-level={String(item.level)}
                  data-kind={item.kind}
                  data-collapsed={isCollapsed ? 'true' : 'false'}
                  data-active={isActive ? 'true' : 'false'}
                  title={isCollapsed ? `${item.text}（已折叠）` : item.text}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => handleSelectHeading(item, idx)}
                >
                  {isToggle && (
                    <span
                      className={`mote-floating-toc-toggle-mark ${
                        isCollapsed ? 'is-collapsed' : 'is-open'
                      }`}
                      aria-hidden="true"
                    >
                      {isCollapsed ? '▸' : '▾'}
                    </span>
                  )}
                  <span className="mote-floating-toc-item-text">{item.text}</span>
                </button>
              );
            })}
          </div>
        </div>
      )}
    </nav>
  );
}

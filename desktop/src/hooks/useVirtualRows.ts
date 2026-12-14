import { useCallback, useEffect, useRef, useState } from 'react';

export interface VirtualWindow {
  startIndex: number;
  endIndex: number;
  totalHeight: number;
  offsetY: number;
}

/**
 * Zero-dependency rAF-throttled row virtualizer.
 * Keeps DOM node count O(viewport) instead of O(totalRows) to prevent Chromium
 * GPU IOSurface bloat and keep scrolling locked at 60/120Hz for 1,000+ rows.
 */
export function useVirtualRows(itemCount: number, rowHeight: number, overscan = 8) {
  const containerElRef = useRef<HTMLDivElement | null>(null);
  const roRef = useRef<ResizeObserver | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportH, setViewportH] = useState(640);
  const rafRef = useRef<number | null>(null);

  const containerRef = useCallback((el: HTMLDivElement | null) => {
    if (roRef.current) {
      roRef.current.disconnect();
      roRef.current = null;
    }
    containerElRef.current = el;
    if (!el) return;
    const measure = () => setViewportH(Math.max(240, el.clientHeight));
    measure();
    setScrollTop(el.scrollTop);
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    roRef.current = ro;
  }, []);

  const onScroll = useCallback(() => {
    if (rafRef.current !== null) return;
    rafRef.current = requestAnimationFrame(() => {
      rafRef.current = null;
      if (containerElRef.current) {
        setScrollTop(containerElRef.current.scrollTop);
      }
    });
  }, []);

  useEffect(() => {
    return () => {
      if (roRef.current) roRef.current.disconnect();
      if (rafRef.current !== null) cancelAnimationFrame(rafRef.current);
    };
  }, []);

  const totalHeight = itemCount * rowHeight;
  const visibleCount = Math.ceil(viewportH / rowHeight);
  const maxScrollTop = Math.max(0, totalHeight - viewportH);
  const clampedScrollTop = Math.min(scrollTop, maxScrollTop);
  const startIndex = Math.max(0, Math.floor(clampedScrollTop / rowHeight) - overscan);
  const endIndex = Math.min(itemCount, startIndex + visibleCount + overscan * 2);
  const offsetY = startIndex * rowHeight;

  return {
    containerRef,
    onScroll,
    virtual: { startIndex, endIndex, totalHeight, offsetY } satisfies VirtualWindow,
  };
}

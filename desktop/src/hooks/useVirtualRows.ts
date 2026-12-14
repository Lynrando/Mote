import { useCallback, useRef } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';

export interface VirtualWindow {
  startIndex: number;
  endIndex: number;
  totalHeight: number;
  offsetY: number;
}

/**
 * Row virtualizer backed by `@tanstack/react-virtual`.
 * Keeps DOM node count O(viewport) instead of O(totalRows) to prevent Chromium
 * GPU IOSurface bloat and keep scrolling locked at 60/120Hz for 1,000+ rows.
 */
export function useVirtualRows(itemCount: number, rowHeight: number, overscan = 8) {
  const scrollElRef = useRef<HTMLDivElement | null>(null);

  const virtualizer = useVirtualizer({
    count: itemCount,
    getScrollElement: () => scrollElRef.current,
    estimateSize: () => rowHeight,
    overscan,
  });

  const containerRef = useCallback(
    (el: HTMLDivElement | null) => {
      scrollElRef.current = el;
      if (el) virtualizer.measure();
    },
    [virtualizer],
  );

  // TanStack Virtual attaches its own passive scroll listener on scrollElRef;
  // keep `onScroll` as a no-op for caller compatibility.
  const onScroll = useCallback(() => {}, []);

  const items = virtualizer.getVirtualItems();
  const startIndex = items.length > 0 ? items[0].index : 0;
  const endIndex = items.length > 0 ? items[items.length - 1].index + 1 : Math.min(itemCount, 30);
  const offsetY = items.length > 0 ? items[0].start : 0;
  const totalHeight = virtualizer.getTotalSize();

  return {
    containerRef,
    onScroll,
    virtualizer,
    virtual: { startIndex, endIndex, totalHeight, offsetY } satisfies VirtualWindow,
  };
}

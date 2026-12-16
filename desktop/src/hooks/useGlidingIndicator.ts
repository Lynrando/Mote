import { useLayoutEffect, useRef, useState, type DependencyList } from 'react';

export interface GlidingIndicatorRect {
  left: number;
  width: number;
  animate: boolean;
}

/**
 * Computes an element's unscaled layout `left` relative to an ancestor's
 * padding box by walking the `offsetParent` chain.
 *
 * Unlike `getBoundingClientRect()`, `offsetLeft` / `offsetWidth` are immune to
 * CSS `scale` (such as `:active { scale: 0.962 }`) and parent `scrollLeft`, so
 * clicking a tab or tool never locks the indicator onto a mid-press shrunk rect.
 */
function measureRelativeLayout(el: HTMLElement, ancestor: HTMLElement): { left: number; width: number } | null {
  const width = el.offsetWidth;
  if (width <= 0) return null;

  let left = 0;
  let cur: HTMLElement | null = el;
  while (cur && cur !== ancestor) {
    left += cur.offsetLeft;
    const parent = cur.offsetParent as HTMLElement | null;
    if (!parent) break;
    if (parent !== ancestor) {
      left += parent.clientLeft;
    }
    cur = parent;
  }

  // Fallback if ancestor is not in the offsetParent chain (e.g., ancestor lacks `position: relative`).
  if (cur !== ancestor) {
    const ancRect = ancestor.getBoundingClientRect();
    const elRect = el.getBoundingClientRect();
    return {
      left: elRect.left - ancRect.left - ancestor.clientLeft + ancestor.scrollLeft,
      width,
    };
  }

  return { left, width };
}

/**
 * Measures the active item inside a horizontal tab bar, segmented capsule, or
 * tool dock and returns `{ left, width, animate }` for a GPU-composited gliding
 * indicator. Snaps with `animate: false` on mount/resize/resetKey change, and
 * glides smoothly on subsequent selection changes.
 */
export function useGlidingIndicator<K extends string>(
  activeKey: K | null | undefined,
  deps: DependencyList,
  resetKey?: string | number | null,
) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const itemRefs = useRef<Map<K, HTMLButtonElement>>(new Map());
  const measuredRef = useRef(false);
  const lastResetKeyRef = useRef(resetKey);
  const [indicator, setIndicator] = useState<GlidingIndicatorRect | null>(null);

  const registerItem = (key: K) => (el: HTMLButtonElement | null) => {
    if (el) itemRefs.current.set(key, el);
    else itemRefs.current.delete(key);
  };

  useLayoutEffect(() => {
    if (lastResetKeyRef.current !== resetKey) {
      lastResetKeyRef.current = resetKey;
      measuredRef.current = false;
    }

    const measure = (allowAnimate: boolean) => {
      const container = containerRef.current;
      const btn = activeKey ? itemRefs.current.get(activeKey) : null;
      if (!container || !btn) {
        setIndicator(null);
        return;
      }
      const next = measureRelativeLayout(btn, container);
      if (!next) return;
      const animate = allowAnimate && measuredRef.current;
      measuredRef.current = true;
      setIndicator((prev) =>
        prev && prev.left === next.left && prev.width === next.width && prev.animate === animate
          ? prev
          : { left: next.left, width: next.width, animate },
      );
    };

    measure(true);

    const container = containerRef.current;
    if (!container || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => measure(false));
    ro.observe(container);
    const btn = activeKey ? itemRefs.current.get(activeKey) : null;
    if (btn) ro.observe(btn);
    return () => ro.disconnect();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeKey, resetKey, ...deps]);

  return { containerRef, registerItem, indicator };
}

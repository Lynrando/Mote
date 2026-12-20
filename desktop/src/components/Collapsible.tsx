import React, { useEffect, useRef, useState } from 'react';

/**
 * Zero-DOM-bloat GPU-friendly CSS Grid collapsible container (`0fr <-> 1fr`).
 * Renders immediately without flash when initially `open`, smoothly expands
 * from `0fr -> 1fr` on open, switches inner overflow to `visible` once settled
 * (preventing clipped focus halos), and unmounts collapsed children after exit.
 * Supports lazy `() => ReactNode` children to avoid building collapsed subtrees.
 */
export function Collapsible({
  open,
  durationMs = 290,
  className = '',
  children,
}: {
  open: boolean;
  durationMs?: number;
  className?: string;
  children: React.ReactNode | (() => React.ReactNode);
}) {
  const [mounted, setMounted] = useState(open);
  const [expanded, setExpanded] = useState(open);
  const [settled, setSettled] = useState(open);
  const mountedRef = useRef(open);
  mountedRef.current = mounted;

  useEffect(() => {
    if (open) {
      if (mountedRef.current) {
        setExpanded(true);
        const settleTimer = window.setTimeout(() => setSettled(true), durationMs + 16);
        return () => window.clearTimeout(settleTimer);
      }

      setMounted(true);
      setSettled(false);
      let raf2 = 0;
      let settleTimer = 0;
      const raf1 = requestAnimationFrame(() => {
        raf2 = requestAnimationFrame(() => {
          setExpanded(true);
          settleTimer = window.setTimeout(() => setSettled(true), durationMs + 16);
        });
      });
      return () => {
        cancelAnimationFrame(raf1);
        if (raf2) cancelAnimationFrame(raf2);
        if (settleTimer) window.clearTimeout(settleTimer);
      };
    }

    setSettled(false);
    setExpanded(false);
    if (!mountedRef.current) return;
    const timer = window.setTimeout(() => setMounted(false), durationMs + 20);
    return () => window.clearTimeout(timer);
  }, [open, durationMs]);

  if (!mounted) return null;

  return (
    <div
      className={`mote-collapse ${expanded ? '' : 'pointer-events-none'} ${className}`}
      style={{ '--mote-collapse-dur': `${durationMs}ms` } as React.CSSProperties}
      data-open={expanded ? 'true' : 'false'}
      data-settled={settled ? 'true' : 'false'}
      onTransitionEnd={(e) => {
        if (e.target === e.currentTarget && e.propertyName === 'grid-template-rows' && open) {
          setSettled(true);
        }
      }}
      inert={!open || undefined}
    >
      <div className="mote-collapse-inner">{typeof children === 'function' ? children() : children}</div>
    </div>
  );
}

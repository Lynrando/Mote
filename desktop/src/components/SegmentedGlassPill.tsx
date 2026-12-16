import React, { useLayoutEffect, useRef, useState } from 'react';

export interface SegmentedGlassOption<T extends string> {
  id: T;
  label?: React.ReactNode;
  title?: string;
  ariaLabel?: string;
  testId?: string;
  buttonClassName?: string;
}

/**
 * macOS 26 Tahoe Liquid Glass segmented capsule with a single GPU-composited
 * sliding `.mote-glass-bubble` indicator. Snaps with 0ms on initial mount
 * (zero mount flicker) and glides along `--mote-ease-spring` on every change.
 */
export function SegmentedGlassPill<T extends string>({
  options,
  value,
  onChange,
  ariaLabel,
  className = '',
  surfaceClassName = 'mote-glass-pill',
  heightClass = 'h-[34px]',
  defaultButtonClass = 'px-[14px] text-[12px]',
  activeTextClass = 'font-semibold text-[var(--mote-fg)]',
  inactiveTextClass = 'font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)] dark:text-slate-200/78',
}: {
  options: ReadonlyArray<SegmentedGlassOption<T>>;
  value: T;
  onChange: (next: T) => void;
  ariaLabel?: string;
  className?: string;
  surfaceClassName?: string;
  heightClass?: string;
  defaultButtonClass?: string;
  activeTextClass?: string;
  inactiveTextClass?: string;
}) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const btnRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const hasMeasuredRef = useRef(false);
  const [indicator, setIndicator] = useState<{ left: number; width: number; animate: boolean } | null>(null);

  useLayoutEffect(() => {
    const measure = (allowAnimate: boolean) => {
      const container = containerRef.current;
      const activeBtn = btnRefs.current.get(value);
      if (!container || !activeBtn) return;
      const left = activeBtn.offsetLeft;
      const width = activeBtn.offsetWidth;
      if (width <= 0) return;
      const animate = allowAnimate && hasMeasuredRef.current;
      hasMeasuredRef.current = true;
      setIndicator((prev) => {
        if (prev && prev.left === left && prev.width === width && prev.animate === animate) return prev;
        return { left, width, animate };
      });
    };

    measure(true);

    const container = containerRef.current;
    if (!container || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => measure(false));
    ro.observe(container);
    const activeBtn = btnRefs.current.get(value);
    if (activeBtn) ro.observe(activeBtn);
    return () => ro.disconnect();
  }, [value, options]);

  return (
    <div
      ref={containerRef}
      role="group"
      aria-label={ariaLabel}
      className={`${surfaceClassName} relative inline-flex ${heightClass} items-center gap-[2px] rounded-full p-[2.1px] ${className}`}
    >
      {indicator && (
        <span
          aria-hidden="true"
          style={{
            width: `${indicator.width}px`,
            transform: `translate3d(${indicator.left - 2.1}px, 0, 0)`,
            transition: indicator.animate
              ? 'transform var(--mote-dur-normal) var(--mote-ease-spring), width var(--mote-dur-normal) var(--mote-ease-spring)'
              : 'none',
          }}
          className="mote-glass-bubble pointer-events-none absolute top-[2.1px] bottom-[2.1px] left-[2.1px] z-0 rounded-full"
        />
      )}
      {options.map((opt) => {
        const active = opt.id === value;
        return (
          <button
            key={opt.id}
            ref={(el) => {
              if (el) btnRefs.current.set(opt.id, el);
              else btnRefs.current.delete(opt.id);
            }}
            type="button"
            aria-pressed={active}
            aria-label={opt.ariaLabel}
            data-testid={opt.testId}
            title={opt.title}
            onClick={() => onChange(opt.id)}
            className={`relative z-10 inline-flex h-full items-center justify-center rounded-full transition-[color,transform] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-snappy)] active:scale-[0.96] cursor-pointer ${
              opt.buttonClassName ?? defaultButtonClass
            } ${active ? activeTextClass : inactiveTextClass} ${!indicator && active ? 'mote-glass-bubble' : ''}`}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}

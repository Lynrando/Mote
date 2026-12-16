import React, { useEffect, useRef, useState } from 'react';
import { CheckCircle2, Info, OctagonX, RotateCcw, X } from 'lucide-react';

export interface ToastItem {
  id: string;
  kind: 'info' | 'success' | 'error' | 'undo';
  message: string;
  onUndo?: () => void | Promise<void>;
}

interface RenderedToast {
  item: ToastItem;
  exiting: boolean;
}

/** Top-center 356px Sonner-style Liquid Glass toast stack with smooth enter & exit glide. */
export function ToastHost({
  toasts,
  onDismiss,
}: {
  toasts: ToastItem[];
  onDismiss: (id: string) => void;
}) {
  const [rendered, setRendered] = useState<RenderedToast[]>([]);
  const timersRef = useRef<Map<string, number>>(new Map());

  // Pure state reconciliation (StrictMode-safe; no side effects inside state updater)
  useEffect(() => {
    const incoming = toasts.slice(-3);
    const incomingById = new Map(incoming.map((t) => [t.id, t]));

    setRendered((prev) => {
      const next: RenderedToast[] = [];
      const seen = new Set<string>();
      for (const entry of prev) {
        const fresh = incomingById.get(entry.item.id);
        if (fresh) {
          next.push({ item: fresh, exiting: false });
          seen.add(entry.item.id);
        } else {
          next.push({ item: entry.item, exiting: true });
          seen.add(entry.item.id);
        }
      }
      for (const t of incoming) {
        if (!seen.has(t.id)) {
          next.push({ item: t, exiting: false });
        }
      }
      return next;
    });
  }, [toasts]);

  // Synchronize exit unmount timers cleanly outside state updaters
  useEffect(() => {
    const exitingIds = new Set<string>();
    for (const entry of rendered) {
      if (entry.exiting) {
        exitingIds.add(entry.item.id);
        if (!timersRef.current.has(entry.item.id)) {
          const id = entry.item.id;
          const tid = window.setTimeout(() => {
            timersRef.current.delete(id);
            setRendered((cur) => cur.filter((x) => !(x.item.id === id && x.exiting)));
          }, 180);
          timersRef.current.set(id, tid);
        }
      }
    }
    // Cancel any timer whose toast re-entered or already unmounted
    for (const [id, tid] of Array.from(timersRef.current.entries())) {
      if (!exitingIds.has(id)) {
        window.clearTimeout(tid);
        timersRef.current.delete(id);
      }
    }
  }, [rendered]);

  useEffect(() => {
    const timers = timersRef.current;
    return () => {
      for (const tid of timers.values()) window.clearTimeout(tid);
      timers.clear();
    };
  }, []);

  if (rendered.length === 0) return null;
  return (
    <div className="mote-no-print pointer-events-none fixed top-[74px] left-1/2 z-[80] flex -translate-x-1/2 flex-col items-center gap-2">
      {rendered.map(({ item: t, exiting }) => (
        <div
          key={t.id}
          role="status"
          inert={exiting || undefined}
          className={`mote-glass-popover flex w-[min(356px,92vw)] items-center gap-2.5 rounded-[22px] px-[16px] py-[12px] text-[13px] leading-[19px] ${
            exiting ? 'mote-toast-out pointer-events-none' : 'mote-toast-in pointer-events-auto'
          }`}
        >
          {t.kind === 'error' ? (
            <OctagonX className="h-4 w-4 shrink-0 text-[var(--mote-danger)]" />
          ) : t.kind === 'info' ? (
            <Info className="h-4 w-4 shrink-0 text-[var(--mote-fg)]" />
          ) : (
            <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--mote-fg)]" />
          )}
          <span className="min-w-0 flex-1 break-words text-[var(--mote-fg)]">{t.message}</span>
          {t.onUndo && (
            <button
              type="button"
              onClick={() => {
                void t.onUndo?.();
                onDismiss(t.id);
              }}
              className="mote-pressable inline-flex h-[24px] shrink-0 items-center gap-1 rounded-full bg-[var(--mote-wash-hover)] px-2.5 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)] cursor-pointer"
            >
              <RotateCcw className="h-3 w-3" />
              Undo
            </button>
          )}
          <button
            type="button"
            aria-label="Dismiss notification"
            onClick={() => onDismiss(t.id)}
            className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      ))}
    </div>
  );
}

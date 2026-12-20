import { useEffect, useRef, useState } from 'react';
import { CheckCircle2, Info, OctagonX, RotateCcw, X } from 'lucide-react';

export interface ToastItem {
  id: string;
  kind: 'info' | 'success' | 'error' | 'undo';
  message: string;
  onUndo?: () => void | Promise<void>;
}

/** Snappy auto-dismiss durations; hovering any toast pauses its countdown. */
export function getToastDurationMs(toast: Pick<ToastItem, 'kind' | 'onUndo'>): number {
  if (toast.kind === 'undo' || toast.onUndo) return 3000;
  if (toast.kind === 'error') return 3400;
  return 1700;
}

const HOVER_RESUME_MIN_MS = 900;

interface RenderedToast {
  item: ToastItem;
  exiting: boolean;
}

interface AutoDismissEntry {
  remainingMs: number;
  startedAt: number | null;
  timerId: number | null;
}

/** Bottom-right 356px Sonner-style Liquid Glass toast stack (never covers top titles, tabs, or search pills). */
export function ToastHost({
  toasts,
  onDismiss,
}: {
  toasts: ToastItem[];
  onDismiss: (id: string) => void;
}) {
  const [rendered, setRendered] = useState<RenderedToast[]>([]);
  const timersRef = useRef<Map<string, number>>(new Map());
  const autoDismissRef = useRef<Map<string, AutoDismissEntry>>(new Map());
  const hoveredIdsRef = useRef<Set<string>>(new Set());
  const onDismissRef = useRef(onDismiss);
  onDismissRef.current = onDismiss;

  const scheduleEntry = (id: string, entry: AutoDismissEntry) => {
    if (entry.timerId !== null) window.clearTimeout(entry.timerId);
    entry.startedAt = Date.now();
    entry.timerId = window.setTimeout(() => {
      autoDismissRef.current.delete(id);
      onDismissRef.current(id);
    }, Math.max(0, entry.remainingMs));
  };

  const pauseAll = () => {
    const now = Date.now();
    for (const entry of autoDismissRef.current.values()) {
      if (entry.timerId !== null) {
        window.clearTimeout(entry.timerId);
        entry.timerId = null;
      }
      if (entry.startedAt !== null) {
        entry.remainingMs = Math.max(HOVER_RESUME_MIN_MS, entry.remainingMs - (now - entry.startedAt));
        entry.startedAt = null;
      }
    }
  };

  const resumeAll = () => {
    for (const [id, entry] of autoDismissRef.current.entries()) {
      if (entry.timerId === null) {
        scheduleEntry(id, entry);
      }
    }
  };

  const handleToastMouseEnter = (id: string) => {
    const wasEmpty = hoveredIdsRef.current.size === 0;
    hoveredIdsRef.current.add(id);
    if (wasEmpty) pauseAll();
  };

  const handleToastMouseLeave = (id: string) => {
    hoveredIdsRef.current.delete(id);
    if (hoveredIdsRef.current.size === 0) resumeAll();
  };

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

    // Manage hover-aware auto-dismiss timers for live toasts
    const activeIds = new Set(incoming.map((t) => t.id));
    for (const hid of Array.from(hoveredIdsRef.current)) {
      if (!activeIds.has(hid)) hoveredIdsRef.current.delete(hid);
    }
    for (const [id, entry] of Array.from(autoDismissRef.current.entries())) {
      if (!activeIds.has(id)) {
        if (entry.timerId !== null) window.clearTimeout(entry.timerId);
        autoDismissRef.current.delete(id);
      }
    }
    const isPaused = hoveredIdsRef.current.size > 0;
    for (const t of incoming) {
      if (!autoDismissRef.current.has(t.id)) {
        const entry: AutoDismissEntry = {
          remainingMs: getToastDurationMs(t),
          startedAt: null,
          timerId: null,
        };
        autoDismissRef.current.set(t.id, entry);
        if (!isPaused) {
          scheduleEntry(t.id, entry);
        }
      }
    }
    if (!isPaused) {
      resumeAll();
    }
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
    const autoTimers = autoDismissRef.current;
    return () => {
      for (const tid of timers.values()) window.clearTimeout(tid);
      timers.clear();
      for (const entry of autoTimers.values()) {
        if (entry.timerId !== null) window.clearTimeout(entry.timerId);
      }
      autoTimers.clear();
    };
  }, []);

  if (rendered.length === 0) return null;
  return (
    <div className="mote-no-print pointer-events-none fixed right-[20px] bottom-[20px] z-[80] flex flex-col items-end gap-2">
      {rendered.map(({ item: t, exiting }) => (
        <div
          key={t.id}
          role="status"
          inert={exiting || undefined}
          onMouseEnter={exiting ? undefined : () => handleToastMouseEnter(t.id)}
          onMouseLeave={exiting ? undefined : () => handleToastMouseLeave(t.id)}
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

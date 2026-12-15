import React from 'react';
import { CheckCircle2, Info, OctagonX, RotateCcw, X } from 'lucide-react';

export interface ToastItem {
  id: string;
  kind: 'info' | 'success' | 'error' | 'undo';
  message: string;
  onUndo?: () => void | Promise<void>;
}

/** Top-center 356px Sonner-style Liquid Glass toast stack (1:1 backup/mygo-0.1.1:internal/design/toast.go). */
export function ToastHost({
  toasts,
  onDismiss,
}: {
  toasts: ToastItem[];
  onDismiss: (id: string) => void;
}) {
  if (toasts.length === 0) return null;
  const visible = toasts.slice(-3);
  return (
    <div className="mote-no-print pointer-events-none fixed top-[74px] left-1/2 z-[80] flex -translate-x-1/2 flex-col items-center gap-2">
      {visible.map((t) => (
        <div
          key={t.id}
          role="status"
          className="mote-glass-popover mote-pop-in pointer-events-auto flex w-[min(356px,92vw)] items-center gap-2.5 rounded-[22px] px-[16px] py-[12px] text-[13px] leading-[19px]"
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
              className="inline-flex h-[24px] shrink-0 items-center gap-1 rounded-[8px] border border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)]/80 px-2.5 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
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

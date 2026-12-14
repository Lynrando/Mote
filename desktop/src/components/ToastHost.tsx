import React from 'react';
import { Check, CircleAlert, RotateCcw, X } from 'lucide-react';

export interface ToastItem {
  id: string;
  kind: 'info' | 'success' | 'error' | 'undo';
  message: string;
  onUndo?: () => void | Promise<void>;
}

export function ToastHost({
  toasts,
  onDismiss,
}: {
  toasts: ToastItem[];
  onDismiss: (id: string) => void;
}) {
  if (toasts.length === 0) return null;
  return (
    <div className="mote-no-print fixed bottom-5 left-1/2 z-[80] flex -translate-x-1/2 flex-col items-center gap-2 pointer-events-none">
      {toasts.map((t) => (
        <div
          key={t.id}
          role="status"
          className="mote-glass pointer-events-auto flex items-center gap-2.5 rounded-full px-4 py-2 text-sm shadow-lg"
        >
          {t.kind === 'error' ? (
            <CircleAlert className="h-4 w-4 shrink-0 text-red-500" />
          ) : (
            <Check className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" />
          )}
          <span className="max-w-[360px] truncate">{t.message}</span>
          {t.onUndo && (
            <button
              type="button"
              onClick={() => {
                void t.onUndo?.();
                onDismiss(t.id);
              }}
              className="ml-1 inline-flex items-center gap-1 rounded-full bg-[var(--mote-accent-soft)] px-2.5 py-0.5 text-xs font-medium text-[var(--mote-accent)] hover:opacity-85 cursor-pointer"
            >
              <RotateCcw className="h-3 w-3" />
              Undo
            </button>
          )}
          <button
            type="button"
            aria-label="Dismiss notification"
            onClick={() => onDismiss(t.id)}
            className="ml-0.5 rounded-full p-0.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      ))}
    </div>
  );
}

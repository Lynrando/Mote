import { AlertTriangle, CheckCircle2, Info, X } from 'lucide-react';
import type { ToastItem } from '../hooks/moteContext';

interface ToastHostProps {
  toasts: ToastItem[];
  onDismiss: (id: string) => void;
}

export function ToastHost({ toasts, onDismiss }: ToastHostProps) {
  if (toasts.length === 0) return null;

  return (
    <div
      aria-live="polite"
      className="pointer-events-none fixed bottom-20 right-4 z-50 flex max-w-xs flex-col gap-2 md:bottom-5 md:right-5"
    >
      {toasts.map((t) => (
        <div
          key={t.id}
          role="status"
          className="pointer-events-auto flex items-start gap-2.5 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] px-3.5 py-2.5 text-xs shadow-lg"
        >
          {t.tone === 'success' ? (
            <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-500" />
          ) : t.tone === 'warning' || t.tone === 'error' ? (
            <AlertTriangle
              className={`mt-0.5 h-4 w-4 shrink-0 ${
                t.tone === 'error' ? 'text-rose-500' : 'text-amber-500'
              }`}
            />
          ) : (
            <Info className="mt-0.5 h-4 w-4 shrink-0 text-[var(--accent)]" />
          )}

          <div className="min-w-0 flex-1">
            <div className="font-medium text-[var(--text-primary)]">{t.title}</div>
            {t.description && (
              <div className="mt-0.5 leading-relaxed text-[var(--text-secondary)]">
                {t.description}
              </div>
            )}
            {t.actionLabel && t.onAction && (
              <button
                type="button"
                onClick={() => {
                  t.onAction?.();
                  onDismiss(t.id);
                }}
                className="mt-1 font-medium text-[var(--accent)] hover:underline"
              >
                {t.actionLabel}
              </button>
            )}
          </div>

          <button
            type="button"
            onClick={() => onDismiss(t.id)}
            aria-label="关闭通知"
            className="rounded p-0.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      ))}
    </div>
  );
}

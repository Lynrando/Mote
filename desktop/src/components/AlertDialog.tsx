import { useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';

/**
 * Centered GlassSheet destructive / confirmation AlertDialog (1:1 backup/mygo-0.1.1:internal/design/dialog.go).
 * Auto-focuses Cancel so bare Enter never accidentally triggers a destructive action; Esc cancels cleanly.
 */
export function AlertDialog({
  open,
  title,
  description,
  cancelLabel = 'Cancel',
  confirmLabel,
  destructive = true,
  busy = false,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  title: string;
  description: string;
  cancelLabel?: string;
  confirmLabel: string;
  destructive?: boolean;
  busy?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const cancelRef = useRef<HTMLButtonElement | null>(null);
  const { mounted, closing } = useAnimatedPresence(open, 170);

  useEffect(() => {
    if (!open) return;
    cancelRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onCancel();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [open, onCancel]);

  if (!mounted) return null;

  return createPortal(
    <div
      data-mote-child-overlay={!closing ? 'true' : undefined}
      inert={closing || undefined}
      className={`mote-scrim fixed inset-0 z-[85] flex items-center justify-center p-4 ${
        closing ? 'mote-scrim-out' : 'mote-fade-in'
      }`}
      onClick={onCancel}
    >
      <div
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="mote-alert-title"
        aria-describedby="mote-alert-desc"
        onClick={(e) => e.stopPropagation()}
        className={`mote-glass-sheet w-full max-w-[420px] rounded-[24px] p-[22px] ${
          closing ? 'mote-sheet-out' : 'mote-sheet-in'
        }`}
      >
        <h2 id="mote-alert-title" className="text-[15.5px] font-semibold leading-[22px] text-[var(--mote-fg)]">
          {title}
        </h2>
        <p id="mote-alert-desc" className="mt-1.5 text-[13px] leading-[19px] text-[var(--mote-muted)]">
          {description}
        </p>
        <div className="mt-5 flex items-center justify-end gap-2">
          <button
            ref={cancelRef}
            type="button"
            disabled={busy}
            onClick={onCancel}
            className="mote-glass-btn inline-flex h-[32px] items-center justify-center rounded-full px-4 text-[13px] font-medium disabled:opacity-50 cursor-pointer"
          >
            {cancelLabel}
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={onConfirm}
            className={`inline-flex h-[32px] items-center justify-center rounded-full px-4 text-[13px] font-medium disabled:opacity-50 cursor-pointer ${
              destructive ? 'mote-glass-danger' : 'mote-glass-accent'
            }`}
          >
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}

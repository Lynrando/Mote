import React, { useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';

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

  if (!open) return null;

  return createPortal(
    <div
      data-mote-child-overlay="true"
      className="mote-scrim mote-fade-in fixed inset-0 z-[85] flex items-center justify-center p-4"
      onClick={onCancel}
    >
      <div
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="mote-alert-title"
        aria-describedby="mote-alert-desc"
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-sheet mote-pop-in w-full max-w-[420px] rounded-[24px] p-[22px]"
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
            className="inline-flex h-[32px] items-center justify-center rounded-[10px] border border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)]/80 px-3.5 text-[13px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-50 cursor-pointer"
          >
            {cancelLabel}
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={onConfirm}
            className={`inline-flex h-[32px] items-center justify-center rounded-[10px] px-3.5 text-[13px] font-medium disabled:opacity-50 cursor-pointer ${
              destructive
                ? 'bg-red-600 text-white hover:bg-red-700 dark:bg-red-500 dark:hover:bg-red-600'
                : 'bg-[#171717] text-[#fafafa] hover:opacity-90 dark:bg-[#e5e5e5] dark:text-[#171717]'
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

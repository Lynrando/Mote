import React, { lazy, Suspense, useCallback, useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { useWorkspace } from '../../state/useWorkspace';

const LazyWhiteboardView = lazy(() => import('../WhiteboardView'));

/**
 * In-place 1320×840 Canvas Modal Editor opened directly over a Note when clicking
 * an embedded Canvas block (never ejects the user from their Note!).
 * Portaled to document.body so it floats cleanly above Sidebar & Topbar, and always
 * flushes pending edits before closing & refreshing thumbnails.
 */
export function WhiteboardModal({
  whiteboardId,
  onClose,
}: {
  whiteboardId: string;
  onClose: () => void;
}) {
  const { refreshWorkspace } = useWorkspace();
  const flushRef = useRef<(() => Promise<void>) | null>(null);
  const closingRef = useRef(false);

  const handleClose = useCallback(() => {
    if (closingRef.current) return;
    closingRef.current = true;
    const finish = async () => {
      try {
        await flushRef.current?.();
      } finally {
        await refreshWorkspace().catch(() => {});
        onClose();
      }
    };
    void finish();
  }, [onClose, refreshWorkspace]);

  // Fallback Esc while LazyWhiteboardView is still loading; once mounted,
  // WhiteboardView owns the layered Esc stack (popover -> editing -> selection -> tool -> close modal).
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented && !flushRef.current) {
        e.preventDefault();
        handleClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [handleClose]);

  const modal = (
    <div
      className="mote-scrim mote-fade-in fixed inset-0 z-[75] flex items-center justify-center p-4"
      onClick={handleClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Canvas Editor"
        onClick={(e) => e.stopPropagation()}
        className="mote-sheet-in relative h-[min(840px,90vh)] w-[min(1320px,94vw)] overflow-hidden rounded-[26px] border border-[var(--mote-border-strong)] bg-[var(--mote-bg)] shadow-2xl"
      >
        <Suspense
          fallback={
            <div className="flex h-full items-center justify-center text-xs text-[var(--mote-muted)]">
              Loading Canvas Editor…
            </div>
          }
        >
          <LazyWhiteboardView whiteboardId={whiteboardId} inModal onCloseModal={handleClose} flushRef={flushRef} />
        </Suspense>
      </div>
    </div>
  );

  return typeof document !== 'undefined' ? createPortal(modal, document.body) : modal;
}

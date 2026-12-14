import React, { lazy, Suspense, useEffect } from 'react';
import { useWorkspace } from '../../state/useWorkspace';

const LazyWhiteboardView = lazy(() => import('../WhiteboardView'));

/**
 * In-place 1320×840 Canvas Modal Editor opened directly over a Note when clicking
 * an embedded Canvas block (never ejects the user from their Note!).
 */
export function WhiteboardModal({
  whiteboardId,
  onClose,
}: {
  whiteboardId: string;
  onClose: () => void;
}) {
  const { refreshWorkspace } = useWorkspace();

  const handleClose = () => {
    void refreshWorkspace();
    onClose();
  };

  // Layered Esc: only closes modal when no inner canvas tool/selection/input consumed Esc first
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        e.preventDefault();
        handleClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  return (
    <div
      className="fixed inset-0 z-[75] flex items-center justify-center bg-black/55 p-4"
      onClick={handleClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="relative h-[min(840px,90vh)] w-[min(1320px,94vw)] overflow-hidden rounded-2xl border border-[var(--mote-border-strong)] bg-[var(--mote-bg)] shadow-2xl"
      >
        <Suspense
          fallback={
            <div className="flex h-full items-center justify-center text-xs text-[var(--mote-muted)]">
              Loading Canvas Editor…
            </div>
          }
        >
          <LazyWhiteboardView whiteboardId={whiteboardId} inModal onCloseModal={handleClose} />
        </Suspense>
      </div>
    </div>
  );
}

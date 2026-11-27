import { ChevronLeft, ChevronRight } from 'lucide-react';

export interface NavHistoryButtonsProps {
  canGoBack: boolean;
  canGoForward: boolean;
  onGoBack: () => void;
  onGoForward: () => void;
}

/**
 * Quiet.md ultra-faint back/forward micro buttons (`‹` `›`) placed at the left of main topbars.
 * Discreet when disabled so they never compete with the writing paper.
 */
export function NavHistoryButtons({
  canGoBack,
  canGoForward,
  onGoBack,
  onGoForward,
}: NavHistoryButtonsProps) {
  return (
    <div
      className="inline-flex shrink-0 items-center gap-0.5"
      role="group"
      aria-label="导航历史"
      data-testid="nav-history-buttons"
    >
      <button
        type="button"
        disabled={!canGoBack}
        onClick={onGoBack}
        title="后退 (⌘[)"
        aria-label="后退"
        data-testid="nav-history-back"
        className={`flex h-7 w-7 items-center justify-center rounded-[8px] transition-colors ${
          canGoBack
            ? 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            : 'cursor-default text-[var(--text-muted)] opacity-30'
        }`}
      >
        <ChevronLeft className="h-4 w-4" strokeWidth={1.75} />
      </button>
      <button
        type="button"
        disabled={!canGoForward}
        onClick={onGoForward}
        title="前进 (⌘])"
        aria-label="前进"
        data-testid="nav-history-forward"
        className={`flex h-7 w-7 items-center justify-center rounded-[8px] transition-colors ${
          canGoForward
            ? 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            : 'cursor-default text-[var(--text-muted)] opacity-30'
        }`}
      >
        <ChevronRight className="h-4 w-4" strokeWidth={1.75} />
      </button>
    </div>
  );
}

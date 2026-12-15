import React from 'react';

/**
 * Individual macOS-style raised Kbd keycaps matching `backup/mygo-0.1.1:internal/design/badge.go`.
 * Uses UI sans font (NOT monospace) so ⌘ ⇧ ⌥ ⌃ symbols and letters sit aligned on one baseline.
 */
export function KbdCap({ children }: { children: React.ReactNode }) {
  return (
    <kbd className="inline-flex h-[20px] min-w-[20px] items-center justify-center rounded-[5px] border-[0.75px] border-[rgba(15,28,56,0.18)] bg-[rgba(15,28,56,0.055)] px-[5px] font-sans text-[12px] font-normal leading-[16px] text-[var(--mote-muted)] dark:border-white/[0.14] dark:bg-white/[0.08]">
      {children}
    </kbd>
  );
}

/** Renders one or more shortcut chords (e.g. [⌘][[] / [⌘][]]) with 3px intra-chord & 6px inter-chord spacing. */
export function ShortcutKeyGroups({
  chords,
  emptyLabel,
}: {
  chords: string[][];
  emptyLabel?: string;
}) {
  if (!chords || chords.length === 0) {
    return emptyLabel ? <span className="text-[12px] text-[var(--mote-placeholder)]">{emptyLabel}</span> : null;
  }
  return (
    <span className="inline-flex shrink-0 items-center gap-[6px]">
      {chords.map((chord, ci) => (
        <React.Fragment key={ci}>
          {ci > 0 && <span className="text-[11.5px] text-[var(--mote-placeholder)]">/</span>}
          <span className="inline-flex items-center gap-[3px]">
            {chord.map((tok, ti) => (
              <KbdCap key={ti}>{tok}</KbdCap>
            ))}
          </span>
        </React.Fragment>
      ))}
    </span>
  );
}

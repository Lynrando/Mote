import React, { useEffect, useMemo } from 'react';
import { X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { buildUnifiedShortcutGroups, matchesShortcutEvent, resolveShortcut } from '../utils/shortcuts';
import { ShortcutKeyGroups } from '../components/ShortcutKeycaps';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';

export function ShortcutsModal() {
  const { shortcutsOpen, setShortcutsOpen, desktopSettings, prefs } = useWorkspace();
  const { mounted, closing } = useAnimatedPresence(shortcutsOpen, 170);
  const groups = useMemo(
    () => buildUnifiedShortcutGroups(desktopSettings.quicknote_hotkey, prefs.shortcuts),
    [desktopSettings.quicknote_hotkey, prefs.shortcuts],
  );

  useEffect(() => {
    if (!shortcutsOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' || matchesShortcutEvent(e, resolveShortcut('open_shortcuts', prefs.shortcuts))) {
        e.preventDefault();
        e.stopPropagation();
        setShortcutsOpen(false);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [prefs.shortcuts, shortcutsOpen, setShortcutsOpen]);

  if (!mounted) return null;

  return (
    <div
      inert={closing || undefined}
      className={`mote-scrim fixed inset-0 z-[70] flex items-center justify-center p-4 ${
        closing ? 'mote-scrim-out' : 'mote-fade-in'
      }`}
      onClick={() => setShortcutsOpen(false)}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Shortcuts"
        className={`mote-glass-sheet relative flex w-full max-w-[520px] flex-col gap-[20px] rounded-[26px] p-[24px] ${
          closing ? 'mote-sheet-out' : 'mote-sheet-in'
        }`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between">
          <h2 className="text-[14px] font-semibold leading-[20px] text-[var(--mote-fg)]">Shortcuts</h2>
          <button
            type="button"
            title="Close (Esc)"
            aria-label="Close shortcuts"
            onClick={() => setShortcutsOpen(false)}
            className="absolute top-[16px] right-[16px] inline-flex h-[32px] w-[32px] items-center justify-center rounded-[10px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="max-h-[460px] space-y-[16px] overflow-y-auto pr-0.5">
          {groups.map((grp) => (
            <div key={grp.title} className="space-y-[8px]">
              <div className="text-[13px] font-medium text-[var(--mote-fg)]">{grp.title}</div>
              <div className="space-y-[2px] rounded-[12px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[12px] py-[6px]">
                {grp.rows.map((row) => (
                  <div key={row.label} className="flex h-[30px] items-center justify-between gap-4">
                    <span className="truncate text-[13.5px] text-[var(--mote-fg)]">{row.label}</span>
                    <ShortcutKeyGroups chords={row.chords} emptyLabel="Not set" />
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

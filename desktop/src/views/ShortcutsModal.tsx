import React, { useEffect } from 'react';
import { Keyboard, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { modKey } from '../utils/format';

const SHORTCUT_ROWS: Array<[string, string]> = [
  ['CmdOrCtrl+K', 'Command Palette & Hybrid Search'],
  ['Alt+Space', 'Global Quick Note'],
  ['CmdOrCtrl+\\', 'Pin or collapse floating sidebar'],
  ['CmdOrCtrl+Alt+\\', 'Toggle Side-by-Side Split View'],
  ['CmdOrCtrl+N', 'New Note'],
  ['CmdOrCtrl+F', 'Find in Page'],
  ['CmdOrCtrl+Alt+F', 'Find & Replace'],
  ['CmdOrCtrl+Shift+M', 'Add Inline or Block Comment'],
  ['CmdOrCtrl+Shift+H', 'Toggle Hidden Space'],
  ['CmdOrCtrl+S', 'Save immediately'],
  ['CmdOrCtrl+,', 'Open Settings'],
  ['CmdOrCtrl+/', 'Keyboard Shortcuts'],
];

export function ShortcutsModal() {
  const { shortcutsOpen, setShortcutsOpen, desktopSettings } = useWorkspace();
  const rows: Array<[string, string]> = SHORTCUT_ROWS.map(([combo, desc]) =>
    desc === 'Global Quick Note' ? [desktopSettings.quicknote_hotkey || 'Disabled', desc] : [combo, desc],
  );

  useEffect(() => {
    if (!shortcutsOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setShortcutsOpen(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [shortcutsOpen, setShortcutsOpen]);

  if (!shortcutsOpen) return null;

  return (
    <div
      className="fixed inset-0 z-[70] flex items-center justify-center bg-black/35 p-4 backdrop-blur-[2px]"
      onClick={() => setShortcutsOpen(false)}
    >
      <div className="mote-glass w-full max-w-md rounded-2xl p-5 shadow-2xl" onClick={(e) => e.stopPropagation()}>
        <div className="mb-4 flex items-center justify-between">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <Keyboard className="h-4 w-4 text-[var(--mote-accent)]" />
            <span>Keyboard Shortcuts</span>
          </div>
          <button type="button" onClick={() => setShortcutsOpen(false)} className="rounded-lg p-1 text-[var(--mote-muted)] cursor-pointer">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="divide-y divide-[var(--mote-border)] text-xs">
          {rows.map(([combo, desc]) => (
            <div key={combo} className="flex items-center justify-between py-2">
              <span>{desc}</span>
              <kbd className="rounded-md border border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] px-2 py-0.5 font-mono text-[11px]">
                {modKey(combo)}
              </kbd>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

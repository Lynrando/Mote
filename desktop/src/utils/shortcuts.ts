import { IS_MAC } from './format';

export interface ShortcutRow {
  label: string;
  /** Each inner string[] is one chord of individual keycap tokens; outer array separates alternatives with '/'. */
  chords: string[][];
  rebindable?: boolean;
}

export interface ShortcutGroup {
  title: string;
  rows: ShortcutRow[];
}

export const DEFAULT_QUICKNOTE_HOTKEY = 'Alt+Space';

const IN_APP_CONFLICTS = new Set([
  'CmdOrCtrl+K',
  'CmdOrCtrl+N',
  'CmdOrCtrl+\\',
  'CmdOrCtrl+Alt+\\',
  'CmdOrCtrl+.',
  'CmdOrCtrl+S',
  'CmdOrCtrl+[',
  'CmdOrCtrl+]',
  'CmdOrCtrl+,',
  'CmdOrCtrl+/',
  'CmdOrCtrl+F',
  'CmdOrCtrl+Alt+F',
  'CmdOrCtrl+Z',
  'CmdOrCtrl+Shift+Z',
  'CmdOrCtrl+Shift+H',
  'CmdOrCtrl+Shift+M',
]);

/** Convert an Electron/Mote accelerator string into ordered OS-appropriate individual keycap tokens. */
export function formatAcceleratorTokens(accelerator?: string | null): string[] {
  const raw = (accelerator || '').trim();
  if (!raw) return [];
  const parts = raw
    .split('+')
    .map((p) => p.trim())
    .filter(Boolean);
  const tokens: string[] = [];
  for (const p of parts) {
    const lower = p.toLowerCase();
    if (lower === 'cmdorctrl' || lower === 'commandorcontrol' || lower === 'meta' || lower === 'cmd' || lower === 'command' || lower === 'super') {
      tokens.push(IS_MAC ? '⌘' : 'Ctrl');
    } else if (lower === 'ctrl' || lower === 'control') {
      tokens.push(IS_MAC ? '⌃' : 'Ctrl');
    } else if (lower === 'alt' || lower === 'option') {
      tokens.push(IS_MAC ? '⌥' : 'Alt');
    } else if (lower === 'shift') {
      tokens.push(IS_MAC ? '⇧' : 'Shift');
    } else if (lower === 'space' || p === ' ') {
      tokens.push('Space');
    } else if (p.length === 1) {
      tokens.push(p.toUpperCase());
    } else {
      tokens.push(p);
    }
  }
  return tokens;
}

export function formatAcceleratorDisplay(accelerator?: string | null): string {
  const tokens = formatAcceleratorTokens(accelerator);
  if (tokens.length === 0) return '';
  return IS_MAC ? tokens.join('') : tokens.join('+');
}

/** Normalize a live KeyboardEvent into a canonical accelerator string + validate against in-app conflicts. */
export function parseRecordedShortcut(e: KeyboardEvent): {
  action: 'cancel' | 'clear' | 'ignore' | 'error' | 'commit';
  accelerator?: string;
  error?: string;
} {
  if (e.key === 'Escape' && !e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey) {
    return { action: 'cancel' };
  }
  if ((e.key === 'Backspace' || e.key === 'Delete') && !e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey) {
    return { action: 'clear' };
  }
  if (e.key === 'Tab') {
    return { action: 'cancel' };
  }
  if (['Meta', 'Control', 'Alt', 'Shift', 'CapsLock', 'Dead', 'Process'].includes(e.key)) {
    return { action: 'ignore' };
  }
  const hasPrimaryMod = e.metaKey || e.ctrlKey || e.altKey;
  if (!hasPrimaryMod) {
    return {
      action: 'error',
      error: IS_MAC
        ? 'Include at least one modifier key (⌥, ⌘, or ⌃)'
        : 'Include at least one modifier key (Ctrl, Alt, or Super)',
    };
  }

  const mods: string[] = [];
  if (IS_MAC) {
    if (e.ctrlKey) mods.push('Ctrl');
    if (e.altKey) mods.push('Alt');
    if (e.shiftKey) mods.push('Shift');
    if (e.metaKey) mods.push('CmdOrCtrl');
  } else {
    if (e.ctrlKey || e.metaKey) mods.push('CmdOrCtrl');
    if (e.altKey) mods.push('Alt');
    if (e.shiftKey) mods.push('Shift');
  }

  let key = e.key;
  if (e.code === 'Space' || key === ' ') key = 'Space';
  else if (e.code.startsWith('Key') && e.code.length === 4) key = e.code.slice(3).toUpperCase();
  else if (e.code.startsWith('Digit') && e.code.length === 6) key = e.code.slice(5);
  else if (key.length === 1) key = key.toUpperCase();

  const acc = [...mods, key].join('+');
  if (IN_APP_CONFLICTS.has(acc)) {
    return {
      action: 'error',
      error: `Shortcut ${formatAcceleratorDisplay(acc)} conflicts with an in-app shortcut`,
    };
  }
  return { action: 'commit', accelerator: acc };
}

/** Single shared source of truth for both Settings → Shortcuts and ⌘/ Shortcuts Modal (1:1 backup/mygo-0.1.1). */
export function buildUnifiedShortcutGroups(quickNoteHotkey?: string): ShortcutGroup[] {
  const mod = IS_MAC ? '⌘' : 'Ctrl';
  const alt = IS_MAC ? '⌥' : 'Alt';
  const shift = IS_MAC ? '⇧' : 'Shift';
  const qnTokens = formatAcceleratorTokens(quickNoteHotkey);

  return [
    {
      title: 'Global & Navigation',
      rows: [
        { label: 'Global Quick Note', chords: qnTokens.length > 0 ? [qnTokens] : [], rebindable: true },
        { label: 'Open Hidden Space', chords: [[mod, shift, 'H']] },
        { label: 'Command Palette', chords: [[mod, 'K']] },
        { label: 'New Note', chords: [[mod, 'N']] },
        { label: 'Toggle Sidebar', chords: [[mod, '\\']] },
        { label: 'Toggle Split View', chords: [[mod, alt, '\\']] },
        { label: 'Focus Mode', chords: [[mod, '.']] },
        { label: 'Save Now', chords: [[mod, 'S']] },
        { label: 'Navigate Back / Forward', chords: [[mod, '['], [mod, ']']] },
        { label: 'Settings', chords: [[mod, ',']] },
        { label: 'Shortcuts', chords: [[mod, '/']] },
      ],
    },
    {
      title: 'Editing',
      rows: [
        { label: 'Find in Page', chords: [[mod, 'F']] },
        { label: 'Find & Replace', chords: [[mod, alt, 'F']] },
        { label: 'Undo / Redo', chords: [[mod, 'Z'], [mod, shift, 'Z']] },
        { label: 'Add Comment', chords: [[mod, shift, 'M']] },
        { label: 'Slash Commands', chords: [['/']] },
        { label: 'Note Link', chords: [['[[']] },
      ],
    },
    {
      title: 'Canvas',
      rows: [
        { label: 'Select / Pan Tool', chords: [['V'], ['H']] },
        { label: 'Rectangle / Diamond / Ellipse', chords: [['R'], ['D'], ['O']] },
        { label: 'Connector / Line', chords: [['A'], ['L']] },
        { label: 'Draw / Text / Sticky Note', chords: [['P'], ['T'], ['S']] },
        { label: 'Attach Note', chords: [['N']] },
        { label: 'Temporary Pan', chords: [['Space', 'Drag']] },
        { label: 'Fit to Canvas', chords: [[shift, '1']] },
        { label: 'All Canvas Shortcuts', chords: [['?']] },
      ],
    },
  ];
}

/** Friendly human-readable E2EE sync error messages (1:1 backup/mygo-0.1.1:sync_auth_ui.go). */
export function friendlySyncError(raw?: string): string {
  const s = (raw || '').trim();
  if (!s) return '';
  const lower = s.toLowerCase();
  if (lower.includes('invalid_credentials') || lower.includes('invalid passphrase') || lower.includes('wrong passphrase') || lower.includes('decrypt')) {
    return 'Incorrect passphrase or recovery key. Please try again.';
  }
  if (lower.includes('passphrase_too_short') || lower.includes('at least 8')) {
    return 'Passphrase must be at least 8 characters.';
  }
  if (lower.includes('sync_locked') || lower.includes('locked')) {
    return 'Sync folder is locked. Enter your passphrase or recovery key to unlock.';
  }
  if (lower.includes('manifest.json is missing')) {
    return 'Sync folder is still waiting for cloud files (manifest.json not synced yet).';
  }
  return s;
}

export function compactHomePath(fullPath?: string): string {
  const p = (fullPath || '').trim();
  if (!p) return '';
  return p.replace(/^\/Users\/[^/]+/, '~').replace(/^\/home\/[^/]+/, '~');
}

import { IS_MAC } from './format';

export type ShortcutActionId =
  | 'quick_note'
  | 'hidden_space'
  | 'command_palette'
  | 'new_note'
  | 'toggle_sidebar'
  | 'toggle_split'
  | 'focus_mode'
  | 'save_now'
  | 'nav_back'
  | 'nav_forward'
  | 'open_settings'
  | 'open_shortcuts'
  | 'find_in_page'
  | 'find_replace'
  | 'add_comment';

export interface ShortcutRow {
  id?: ShortcutActionId;
  label: string;
  /** Each inner string[] is one chord of individual keycap tokens; outer array separates alternatives with '/'. */
  chords: string[][];
  rebindable?: boolean;
  accelerator?: string;
  defaultAccelerator?: string;
  isCustom?: boolean;
}

export interface ShortcutGroup {
  title: string;
  rows: ShortcutRow[];
}

export const DEFAULT_QUICKNOTE_HOTKEY = 'Alt+Space';

export const DEFAULT_SHORTCUTS: Record<ShortcutActionId, string> = {
  quick_note: DEFAULT_QUICKNOTE_HOTKEY,
  hidden_space: 'CmdOrCtrl+Shift+H',
  command_palette: 'CmdOrCtrl+K',
  new_note: 'CmdOrCtrl+N',
  toggle_sidebar: 'CmdOrCtrl+\\',
  toggle_split: 'CmdOrCtrl+Alt+\\',
  focus_mode: 'CmdOrCtrl+.',
  save_now: 'CmdOrCtrl+S',
  nav_back: 'CmdOrCtrl+[',
  nav_forward: 'CmdOrCtrl+]',
  open_settings: 'CmdOrCtrl+,',
  open_shortcuts: 'CmdOrCtrl+/',
  find_in_page: 'CmdOrCtrl+F',
  find_replace: 'CmdOrCtrl+Alt+F',
  add_comment: 'CmdOrCtrl+Shift+M',
};

export const SHORTCUT_LABELS: Record<ShortcutActionId, string> = {
  quick_note: 'Global Quick Note',
  hidden_space: 'Open Hidden Space',
  command_palette: 'Command Palette',
  new_note: 'New Note',
  toggle_sidebar: 'Toggle Sidebar',
  toggle_split: 'Toggle Split View',
  focus_mode: 'Focus Mode',
  save_now: 'Save Now',
  nav_back: 'Navigate Back',
  nav_forward: 'Navigate Forward',
  open_settings: 'Settings',
  open_shortcuts: 'Shortcuts',
  find_in_page: 'Find in Page',
  find_replace: 'Find & Replace',
  add_comment: 'Add Comment',
};

const CODE_TO_KEY: Record<string, string> = {
  Space: 'Space',
  Backslash: '\\',
  BracketLeft: '[',
  BracketRight: ']',
  Period: '.',
  Comma: ',',
  Slash: '/',
  Minus: '-',
  Equal: '=',
  Semicolon: ';',
  Quote: "'",
  Backquote: '`',
  Enter: 'Enter',
};

function normalizeKeyFromEvent(e: KeyboardEvent): string {
  if (CODE_TO_KEY[e.code]) return CODE_TO_KEY[e.code];
  if (e.code.startsWith('Key') && e.code.length === 4) return e.code.slice(3).toUpperCase();
  if (e.code.startsWith('Digit') && e.code.length === 6) return e.code.slice(5);
  if (e.key === ' ') return 'Space';
  return e.key.length === 1 ? e.key.toUpperCase() : e.key;
}

/** Canonicalize an accelerator string so equivalent modifier orders compare equal. */
export function canonicalizeAccelerator(accelerator?: string | null): string {
  const raw = (accelerator || '').trim();
  if (!raw) return '';
  const parts = raw
    .split('+')
    .map((p) => p.trim())
    .filter(Boolean);
  let hasCtrl = false;
  let hasAlt = false;
  let hasShift = false;
  let hasCmdOrCtrl = false;
  let key = '';
  for (const p of parts) {
    const lower = p.toLowerCase();
    if (lower === 'cmdorctrl' || lower === 'commandorcontrol' || lower === 'meta' || lower === 'cmd' || lower === 'command' || lower === 'super') {
      hasCmdOrCtrl = true;
    } else if (lower === 'ctrl' || lower === 'control') {
      if (IS_MAC) hasCtrl = true;
      else hasCmdOrCtrl = true;
    } else if (lower === 'alt' || lower === 'option') {
      hasAlt = true;
    } else if (lower === 'shift') {
      hasShift = true;
    } else if (lower === 'space' || p === ' ') {
      key = 'Space';
    } else {
      key = p.length === 1 ? p.toUpperCase() : p;
    }
  }
  if (!key) return '';
  const out: string[] = [];
  if (hasCtrl) out.push('Ctrl');
  if (hasAlt) out.push('Alt');
  if (hasShift) out.push('Shift');
  if (hasCmdOrCtrl) out.push('CmdOrCtrl');
  out.push(key);
  return out.join('+');
}

/** Resolve the effective accelerator string for an action (empty string = explicitly disabled). */
export function resolveShortcut(
  id: ShortcutActionId,
  customShortcuts?: Record<string, string> | null,
  quickNoteHotkey?: string,
): string {
  if (id === 'quick_note') {
    return typeof quickNoteHotkey === 'string' ? quickNoteHotkey.trim() : DEFAULT_QUICKNOTE_HOTKEY;
  }
  if (customShortcuts && Object.prototype.hasOwnProperty.call(customShortcuts, id)) {
    return (customShortcuts[id] || '').trim();
  }
  return DEFAULT_SHORTCUTS[id];
}

/** Format an action's effective shortcut for display in tooltips / badges (e.g. "⌘K" or ""). */
export function formatShortcutDisplay(
  id: ShortcutActionId,
  customShortcuts?: Record<string, string> | null,
  quickNoteHotkey?: string,
): string {
  return formatAcceleratorDisplay(resolveShortcut(id, customShortcuts, quickNoteHotkey));
}

/** Build a map of all currently active canonical shortcut bindings (actionId -> canonical accelerator). */
export function collectActiveShortcuts(
  customShortcuts?: Record<string, string> | null,
  quickNoteHotkey?: string,
): Record<ShortcutActionId, string> {
  const out = {} as Record<ShortcutActionId, string>;
  (Object.keys(DEFAULT_SHORTCUTS) as ShortcutActionId[]).forEach((id) => {
    out[id] = canonicalizeAccelerator(resolveShortcut(id, customShortcuts, quickNoteHotkey));
  });
  return out;
}

/** Test whether a live KeyboardEvent matches an accelerator string (handles Option/Shift punctuation cleanly). */
export function matchesShortcutEvent(e: KeyboardEvent, accelerator?: string | null): boolean {
  const canon = canonicalizeAccelerator(accelerator);
  if (!canon) return false;
  const parts = canon.split('+');
  const expectedKey = parts[parts.length - 1];
  const mods = new Set(parts.slice(0, -1));

  const expectCmdOrCtrl = mods.has('CmdOrCtrl');
  const expectCtrl = mods.has('Ctrl');
  const expectAlt = mods.has('Alt');
  const expectShift = mods.has('Shift');

  if (IS_MAC) {
    if (e.metaKey !== expectCmdOrCtrl) return false;
    if (e.ctrlKey !== expectCtrl) return false;
  } else {
    if ((e.ctrlKey || e.metaKey) !== expectCmdOrCtrl) return false;
  }
  if (e.altKey !== expectAlt) return false;
  if (e.shiftKey !== expectShift) return false;

  const actualKey = normalizeKeyFromEvent(e);
  return actualKey.toUpperCase() === expectedKey.toUpperCase();
}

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

/** Normalize a live KeyboardEvent into a canonical accelerator string + validate against active conflicts. */
export function parseRecordedShortcut(
  e: KeyboardEvent,
  opts?: {
    editingId?: ShortcutActionId;
    activeBindings?: Partial<Record<ShortcutActionId, string>>;
  },
): {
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

  const key = normalizeKeyFromEvent(e);
  const acc = [...mods, key].join('+');
  const canon = canonicalizeAccelerator(acc);

  const bindings = opts?.activeBindings ?? collectActiveShortcuts();
  const editingId = opts?.editingId ?? 'quick_note';
  for (const [id, existing] of Object.entries(bindings) as Array<[ShortcutActionId, string]>) {
    if (id === editingId) continue;
    if (existing && canonicalizeAccelerator(existing) === canon) {
      return {
        action: 'error',
        error: `${formatAcceleratorDisplay(acc)} is already assigned to ${SHORTCUT_LABELS[id]}`,
      };
    }
  }
  return { action: 'commit', accelerator: acc };
}

/** Single shared source of truth for both Settings → Shortcuts and Shortcuts Modal. */
export function buildUnifiedShortcutGroups(
  quickNoteHotkey?: string,
  customShortcuts?: Record<string, string> | null,
): ShortcutGroup[] {
  const mod = IS_MAC ? '⌘' : 'Ctrl';
  const shift = IS_MAC ? '⇧' : 'Shift';

  const makeRow = (id: ShortcutActionId): ShortcutRow => {
    const acc = resolveShortcut(id, customShortcuts, quickNoteHotkey);
    const def = DEFAULT_SHORTCUTS[id];
    const tokens = formatAcceleratorTokens(acc);
    return {
      id,
      label: SHORTCUT_LABELS[id],
      chords: tokens.length > 0 ? [tokens] : [],
      rebindable: true,
      accelerator: acc,
      defaultAccelerator: def,
      isCustom: canonicalizeAccelerator(acc) !== canonicalizeAccelerator(def),
    };
  };

  return [
    {
      title: 'Global & Navigation',
      rows: [
        makeRow('quick_note'),
        makeRow('command_palette'),
        makeRow('new_note'),
        makeRow('toggle_sidebar'),
        makeRow('toggle_split'),
        makeRow('hidden_space'),
        makeRow('focus_mode'),
        makeRow('save_now'),
        makeRow('nav_back'),
        makeRow('nav_forward'),
        makeRow('open_settings'),
        makeRow('open_shortcuts'),
      ],
    },
    {
      title: 'Editing',
      rows: [
        makeRow('find_in_page'),
        makeRow('find_replace'),
        makeRow('add_comment'),
        { label: 'Undo / Redo', chords: [[mod, 'Z'], [mod, shift, 'Z']] },
        { label: 'Slash Commands', chords: [['/']] },
        { label: 'Note Link', chords: [['[[']] },
      ],
    },
    {
      title: 'Inbox',
      rows: [
        { label: 'Next / Previous Memo', chords: [['J'], ['K']] },
        { label: 'Quick Capture', chords: [['C']] },
        { label: 'File to Folder or Collection', chords: [['M']] },
        { label: 'Edit Inline / Open Note', chords: [['E'], ['Enter']] },
        { label: 'Archive / Star / Snooze', chords: [['A'], ['S'], ['F']] },
        { label: 'Select / Batch Triage', chords: [['X']] },
        { label: 'Move to Trash', chords: [['⌫']] },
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

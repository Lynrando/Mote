export const RECENT_NOTE_IDS_STORAGE_KEY = 'mote.recentNoteIds';
export const MAX_RECENT_NOTES = 8;

export function loadRecentNoteIds(storage: Pick<Storage, 'getItem'> | null = typeof window !== 'undefined' ? window.localStorage : null): string[] {
  if (!storage) return [];
  try {
    const raw = storage.getItem(RECENT_NOTE_IDS_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed)) return [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const item of parsed) {
      if (typeof item === 'string' && item.trim() && !seen.has(item)) {
        seen.add(item);
        out.push(item);
        if (out.length >= MAX_RECENT_NOTES) break;
      }
    }
    return out;
  } catch {
    return [];
  }
}

export function pushRecentNoteId(prev: readonly string[], noteId: string, maxItems = MAX_RECENT_NOTES): string[] {
  const clean = noteId.trim();
  if (!clean) return [...prev];
  return [clean, ...prev.filter((id) => id !== clean)].slice(0, maxItems);
}

export function saveRecentNoteIds(
  ids: readonly string[],
  storage: Pick<Storage, 'setItem'> | null = typeof window !== 'undefined' ? window.localStorage : null,
): void {
  if (!storage) return;
  try {
    storage.setItem(RECENT_NOTE_IDS_STORAGE_KEY, JSON.stringify(ids.slice(0, MAX_RECENT_NOTES)));
  } catch {
    // Ignore storage quota or privacy-mode errors
  }
}

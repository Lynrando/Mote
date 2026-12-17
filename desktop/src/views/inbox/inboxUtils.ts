import type { InboxItem } from '../../types/mote';

export interface TimelineGroup {
  key: string;
  label: string;
  subtitle?: string;
  kind: 'starred' | 'day';
  items: InboxItem[];
}

export interface LifecycleBadge {
  label: string;
  tone: 'stale' | 'soon';
}

/** Match backend ListInbox ordering (Pinned first, then CreatedAt DESC, then ID DESC) for 0px SWR hydration jump. */
export function sortInboxItemsForHydration(items: InboxItem[]): InboxItem[] {
  return [...items].sort((a, b) => {
    const ap = Boolean(a.pinned);
    const bp = Boolean(b.pinned);
    if (ap !== bp) return ap ? -1 : 1;
    const at = a.created_at || a.updated_at || 0;
    const bt = b.created_at || b.updated_at || 0;
    if (at !== bt) return bt - at;
    return b.id.localeCompare(a.id);
  });
}

function startOfLocalDay(ms: number): number {
  const d = new Date(ms);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

function calendarBucketForTimestamp(
  ms: number,
  nowMs: number,
): { key: string; label: string; subtitle?: string } {
  const now = new Date(nowMs);
  const target = new Date(ms);
  const todayStart = startOfLocalDay(nowMs);
  const targetStart = startOfLocalDay(ms);
  const diffDays = Math.round((targetStart - todayStart) / 86_400_000);

  const monthShort = target.toLocaleDateString('en-US', { month: 'short' });
  const dayNum = target.getDate();

  if (diffDays === 0) {
    return { key: 'day:today', label: 'Today', subtitle: `${monthShort} ${dayNum}` };
  }
  if (diffDays === -1) {
    return { key: 'day:yesterday', label: 'Yesterday', subtitle: `${monthShort} ${dayNum}` };
  }
  if (diffDays < -1 && diffDays >= -6) {
    return { key: 'day:this-week', label: 'This Week' };
  }
  if (target.getFullYear() === now.getFullYear()) {
    if (target.getMonth() === now.getMonth()) {
      return { key: `month:${target.getFullYear()}-${target.getMonth()}`, label: 'Earlier This Month' };
    }
    const monthLong = target.toLocaleDateString('en-US', { month: 'long' });
    return { key: `month:${target.getFullYear()}-${target.getMonth()}`, label: monthLong };
  }
  return {
    key: `year:${target.getFullYear()}-${target.getMonth()}`,
    label: `${monthShort} ${target.getFullYear()}`,
  };
}

/**
 * Group Inbox memos along a calm day timeline.
 * When both pinned (starred) and unpinned memos exist, pinned items sit in a top Starred section
 * matching backend Pinned-first ordering so there is zero reordering surprise.
 */
export function groupInboxItemsByTimeline(items: InboxItem[], nowMs = Date.now()): TimelineGroup[] {
  if (items.length === 0) return [];

  const pinned: InboxItem[] = [];
  const regular: InboxItem[] = [];
  for (const item of items) {
    if (item.pinned) pinned.push(item);
    else regular.push(item);
  }

  const groups: TimelineGroup[] = [];

  if (pinned.length > 0 && regular.length > 0) {
    groups.push({
      key: 'starred',
      label: 'Starred',
      kind: 'starred',
      items: pinned,
    });
  } else if (pinned.length > 0 && regular.length === 0) {
    groups.push({
      key: 'starred',
      label: 'Starred',
      kind: 'starred',
      items: pinned,
    });
    return groups;
  }

  const bucketMap = new Map<string, TimelineGroup>();
  for (const item of regular) {
    const ts = item.created_at || item.updated_at || nowMs;
    const bucket = calendarBucketForTimestamp(ts, nowMs);
    let grp = bucketMap.get(bucket.key);
    if (!grp) {
      grp = {
        key: bucket.key,
        label: bucket.label,
        subtitle: bucket.subtitle,
        kind: 'day',
        items: [],
      };
      bucketMap.set(bucket.key, grp);
      groups.push(grp);
    }
    grp.items.push(item);
  }

  return groups;
}

/**
 * Calm lifecycle indicator:
 * - Starred / exempt items return null (represented directly via the filled amber Star icon).
 * - Fresh Active memos with > 2d remaining return null to avoid countdown anxiety.
 * - Active memos within 2d of stale show a gentle muted reminder.
 * - Stale memos show a warm badge with days until Trash.
 */
export function describeInboxLifecycle(item: InboxItem): LifecycleBadge | null {
  if (item.exempt || item.pinned) return null;

  if (item.inbox_state === 'stale') {
    if (typeof item.days_until_trash === 'number') {
      return {
        label: item.days_until_trash <= 0 ? 'Trash due' : `Trash in ${item.days_until_trash}d`,
        tone: 'stale',
      };
    }
    return { label: 'Stale', tone: 'stale' };
  }

  if (typeof item.days_until_stale === 'number' && item.days_until_stale <= 2) {
    return {
      label: item.days_until_stale <= 0 ? 'Stale soon' : `Stale in ${item.days_until_stale}d`,
      tone: 'soon',
    };
  }

  return null;
}

/** Concise, calm card timestamp matched to its timeline bucket. */
export function formatInboxCardTime(ms?: number | null, nowMs = Date.now()): string {
  if (!ms) return '';
  const diffSec = Math.floor((nowMs - ms) / 1000);
  if (diffSec >= 0 && diffSec < 45) return 'Just now';

  const target = new Date(ms);
  const now = new Date(nowMs);
  const todayStart = startOfLocalDay(nowMs);
  const targetStart = startOfLocalDay(ms);
  const diffDays = Math.round((targetStart - todayStart) / 86_400_000);

  const hh = String(target.getHours()).padStart(2, '0');
  const mm = String(target.getMinutes()).padStart(2, '0');

  if (diffDays === 0) return `${hh}:${mm}`;
  if (diffDays === -1) return `Yesterday ${hh}:${mm}`;

  const monthShort = target.toLocaleDateString('en-US', { month: 'short' });
  const dayNum = target.getDate();
  if (target.getFullYear() === now.getFullYear()) {
    return `${monthShort} ${dayNum}, ${hh}:${mm}`;
  }
  return `${monthShort} ${dayNum}, ${target.getFullYear()}`;
}

/** Derive a clean, concise title when graduating a titleless memo into a Collection record. */
export function deriveCollectionRecordTitle(
  item: Partial<Pick<InboxItem, 'title' | 'markdown' | 'excerpt'>>,
  maxLen = 64,
): string {
  const explicit = (item.title || '').trim();
  if (explicit) return explicit;

  const raw = (item.markdown || item.excerpt || '').replace(/\r\n/g, '\n');
  for (const rawLine of raw.split('\n')) {
    const trimmed = rawLine.trim();
    if (!trimmed) continue;
    // Skip standalone markdown image lines and fenced code delimiters
    if (/^!\[[^\]]*\]\([^)]+\)$/.test(trimmed) || /^```/.test(trimmed)) continue;

    let clean = trimmed
      .replace(/^#{1,6}\s+/, '')
      .replace(/^[-*+]\s+\[[ xX]\]\s+/, '')
      .replace(/^[-*+]\s+/, '')
      .replace(/^\d+\.\s+/, '')
      .replace(/^>\s?/, '')
      .replace(/\[\[([^\]|]+)\|([^\]]+)\]\]/g, '$2')
      .replace(/\[\[([^\]]+)\]\]/g, '$1')
      .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
      .replace(/[*_~`]+/g, '')
      .replace(/\s+/g, ' ')
      .trim();

    if (!clean) continue;
    const chars = Array.from(clean);
    if (chars.length > maxLen) {
      clean = `${chars.slice(0, maxLen).join('').trimEnd()}…`;
    }
    return clean;
  }

  return 'Memo';
}

/**
 * Handle bare Enter inside composer or inline editor to auto-continue markdown lists
 * (`- [ ] `, `- `, `* `, `1. `), or exit the list cleanly when pressing Enter on an empty list line.
 */
export function applyMarkdownEnterContinuation(
  value: string,
  selectionStart: number,
  selectionEnd: number,
): { nextValue: string; nextCursor: number } | null {
  if (selectionStart !== selectionEnd) return null;
  const lineStart = value.lastIndexOf('\n', selectionStart - 1) + 1;
  const beforeCursor = value.slice(lineStart, selectionStart);
  const afterCursor = value.slice(selectionStart);

  const taskMatch = beforeCursor.match(/^(\s*)([-*])\s+\[[ xX]\]\s+(.*)$/);
  if (taskMatch) {
    const [, indent, bullet, body] = taskMatch;
    if (body.trim() === '' && (afterCursor.length === 0 || afterCursor.startsWith('\n'))) {
      const nextValue = value.slice(0, lineStart) + afterCursor;
      return { nextValue, nextCursor: lineStart };
    }
    const insertion = `\n${indent}${bullet} [ ] `;
    const nextValue = value.slice(0, selectionStart) + insertion + afterCursor;
    return { nextValue, nextCursor: selectionStart + insertion.length };
  }

  const orderedMatch = beforeCursor.match(/^(\s*)(\d+)\.\s+(.*)$/);
  if (orderedMatch) {
    const [, indent, numStr, body] = orderedMatch;
    if (body.trim() === '' && (afterCursor.length === 0 || afterCursor.startsWith('\n'))) {
      const nextValue = value.slice(0, lineStart) + afterCursor;
      return { nextValue, nextCursor: lineStart };
    }
    const nextNum = Number(numStr) + 1;
    const insertion = `\n${indent}${nextNum}. `;
    const nextValue = value.slice(0, selectionStart) + insertion + afterCursor;
    return { nextValue, nextCursor: selectionStart + insertion.length };
  }

  const bulletMatch = beforeCursor.match(/^(\s*)([-*])\s+(.*)$/);
  if (bulletMatch) {
    const [, indent, bullet, body] = bulletMatch;
    if (body.trim() === '' && (afterCursor.length === 0 || afterCursor.startsWith('\n'))) {
      const nextValue = value.slice(0, lineStart) + afterCursor;
      return { nextValue, nextCursor: lineStart };
    }
    const insertion = `\n${indent}${bullet} `;
    const nextValue = value.slice(0, selectionStart) + insertion + afterCursor;
    return { nextValue, nextCursor: selectionStart + insertion.length };
  }

  return null;
}

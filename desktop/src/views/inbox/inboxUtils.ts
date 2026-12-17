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

const DAY_MS = 86_400_000;
const LIST_ENTER_RE = /^(\s*)(?:([-*])\s+\[[ xX]\]|(\d+)\.|([-*]))\s+(.*)$/;

function diffLocalDays(ms: number, nowMs: number): number {
  const a = new Date(ms), b = new Date(nowMs);
  return Math.round((new Date(a.getFullYear(), a.getMonth(), a.getDate()).getTime() - new Date(b.getFullYear(), b.getMonth(), b.getDate()).getTime()) / DAY_MS);
}

/** Match backend ListInbox ordering (Pinned first, CreatedAt DESC, ID DESC) for 0px SWR hydration jump. */
export function sortInboxItemsForHydration(items: InboxItem[]): InboxItem[] {
  return [...items].sort((a, b) =>
    Boolean(a.pinned) !== Boolean(b.pinned)
      ? (a.pinned ? -1 : 1)
      : (b.created_at || b.updated_at || 0) - (a.created_at || a.updated_at || 0) || b.id.localeCompare(a.id),
  );
}

function calendarBucket(ms: number, nowMs: number): { key: string; label: string; subtitle?: string } {
  const target = new Date(ms), now = new Date(nowMs);
  const diff = diffLocalDays(ms, nowMs);
  const mShort = target.toLocaleDateString('en-US', { month: 'short' });
  if (diff === 0) return { key: 'day:today', label: 'Today', subtitle: `${mShort} ${target.getDate()}` };
  if (diff === -1) return { key: 'day:yesterday', label: 'Yesterday', subtitle: `${mShort} ${target.getDate()}` };
  if (diff >= -6 && diff < -1) return { key: 'day:this-week', label: 'This Week' };
  const ym = `${target.getFullYear()}-${target.getMonth()}`;
  if (target.getFullYear() === now.getFullYear()) {
    return { key: `month:${ym}`, label: target.getMonth() === now.getMonth() ? 'Earlier This Month' : target.toLocaleDateString('en-US', { month: 'long' }) };
  }
  return { key: `year:${ym}`, label: `${mShort} ${target.getFullYear()}` };
}

/** Group memos into optional Starred top section + calm local calendar buckets. */
export function groupInboxItemsByTimeline(items: InboxItem[], nowMs = Date.now()): TimelineGroup[] {
  if (!items.length) return [];
  const pinned = items.filter((it) => it.pinned);
  const regular = items.filter((it) => !it.pinned);
  const groups: TimelineGroup[] = pinned.length ? [{ key: 'starred', label: 'Starred', kind: 'starred', items: pinned }] : [];
  const byKey = new Map<string, TimelineGroup>();
  for (const item of regular) {
    const bucket = calendarBucket(item.created_at || item.updated_at || nowMs, nowMs);
    let grp = byKey.get(bucket.key);
    if (!grp) { grp = { ...bucket, kind: 'day', items: [] }; byKey.set(bucket.key, grp); groups.push(grp); }
    grp.items.push(item);
  }
  return groups;
}

/** Show lifecycle badges only when Stale or within 2d of Stale (null for fresh Active or Starred items). */
export function describeInboxLifecycle(item: InboxItem): LifecycleBadge | null {
  if (item.exempt || item.pinned) return null;
  if (item.inbox_state === 'stale') {
    const d = item.days_until_trash;
    return { label: typeof d === 'number' ? (d <= 0 ? 'Trash due' : `Trash in ${d}d`) : 'Stale', tone: 'stale' };
  }
  if (typeof item.days_until_stale === 'number' && item.days_until_stale <= 2) {
    return { label: item.days_until_stale <= 0 ? 'Stale soon' : `Stale in ${item.days_until_stale}d`, tone: 'soon' };
  }
  return null;
}

/** Concise card timestamp matched to its timeline bucket. */
export function formatInboxCardTime(ms?: number | null, nowMs = Date.now()): string {
  if (!ms) return '';
  const diffSec = Math.floor((nowMs - ms) / 1000);
  if (diffSec >= 0 && diffSec < 45) return 'Just now';
  const target = new Date(ms), diff = diffLocalDays(ms, nowMs);
  const hhmm = `${String(target.getHours()).padStart(2, '0')}:${String(target.getMinutes()).padStart(2, '0')}`;
  if (diff === 0) return hhmm;
  if (diff === -1) return `Yesterday ${hhmm}`;
  const md = `${target.toLocaleDateString('en-US', { month: 'short' })} ${target.getDate()}`;
  return target.getFullYear() === new Date(nowMs).getFullYear() ? `${md}, ${hhmm}` : `${md}, ${target.getFullYear()}`;
}

/** Derive a clean concise title when graduating a titleless memo into a Collection record. */
export function deriveCollectionRecordTitle(item: Partial<Pick<InboxItem, 'title' | 'markdown' | 'excerpt'>>, maxLen = 64): string {
  const explicit = (item.title || '').trim();
  if (explicit) return explicit;
  for (const rawLine of (item.markdown || item.excerpt || '').replace(/\r\n/g, '\n').split('\n')) {
    const t = rawLine.trim();
    if (!t || /^!\[[^\]]*\]\([^)]+\)$/.test(t) || t.startsWith('```')) continue;
    const clean = t
      .replace(/^(?:#{1,6}\s+|[-*+]\s+\[[ xX]\]\s+|[-*+]\s+|\d+\.\s+|>\s?)/, '')
      .replace(/\[\[([^\]|]+)\|([^\]]+)\]\]/g, '$2').replace(/\[\[([^\]]+)\]\]/g, '$1')
      .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1').replace(/[*_~`]+/g, '').replace(/\s+/g, ' ').trim();
    if (!clean) continue;
    const chars = Array.from(clean);
    return chars.length > maxLen ? `${chars.slice(0, maxLen).join('').trimEnd()}…` : clean;
  }
  return 'Memo';
}

/** Auto-continue `- [ ] `, `- `, `* `, or `1. ` on bare Enter; exit empty list lines cleanly. */
export function applyMarkdownEnterContinuation(value: string, start: number, end: number): { nextValue: string; nextCursor: number } | null {
  if (start !== end) return null;
  const lineStart = value.lastIndexOf('\n', start - 1) + 1;
  const m = value.slice(lineStart, start).match(LIST_ENTER_RE);
  if (!m) return null;
  const [, indent, taskB, ordN, plainB, body] = m;
  const after = value.slice(start);
  if (body.trim() === '' && (!after || after.startsWith('\n'))) return { nextValue: value.slice(0, lineStart) + after, nextCursor: lineStart };
  const ins = `\n${indent}${taskB ? `${taskB} [ ] ` : ordN ? `${Number(ordN) + 1}. ` : `${plainB} `}`;
  return { nextValue: value.slice(0, start) + ins + after, nextCursor: start + ins.length };
}

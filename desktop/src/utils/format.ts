export const IS_MAC =
  typeof navigator !== 'undefined' &&
  (/mac/i.test(navigator.platform || '') || /mac os/i.test(navigator.userAgent || ''));

export function modKey(key: string): string {
  if (IS_MAC) {
    return key
      .replace(/CmdOrCtrl\+/gi, '⌘')
      .replace(/Ctrl\+/gi, '⌘')
      .replace(/Alt\+/gi, '⌥')
      .replace(/Shift\+/gi, '⇧');
  }
  return key.replace(/CmdOrCtrl\+/gi, 'Ctrl+');
}

export function formatRelativeTime(ms?: number | null): string {
  if (!ms) return '';
  const diff = Date.now() - ms;
  const sec = Math.floor(diff / 1000);
  if (sec < 45) return 'Just now';
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m ago`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h ago`;
  const day = Math.floor(hr / 24);
  if (day < 7) return `${day}d ago`;
  return new Date(ms).toLocaleDateString();
}

export function formatHumanDate(raw: string): { label: string; tone: 'neutral' | 'today' | 'soon' | 'overdue' } {
  const s = (raw || '').trim();
  if (!s) return { label: '', tone: 'neutral' };
  if (s === '@Today' || s === '{{date}}') return { label: '@Today', tone: 'today' };
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(s);
  if (!m) return { label: s, tone: 'neutral' };
  const y = Number(m[1]);
  const mo = Number(m[2]) - 1;
  const d = Number(m[3]);
  const target = new Date(y, mo, d);
  if (Number.isNaN(target.getTime())) return { label: s.slice(0, 10), tone: 'neutral' };

  const now = new Date();
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const diffDays = Math.round((target.getTime() - todayStart) / 86_400_000);

  if (diffDays === 0) return { label: 'Today', tone: 'today' };
  if (diffDays === 1) return { label: 'Tomorrow', tone: 'soon' };
  if (diffDays === -1) return { label: 'Yesterday', tone: 'overdue' };

  const monthShort = target.toLocaleDateString('en-US', { month: 'short' });
  const label = y === now.getFullYear() ? `${monthShort} ${d}` : `${monthShort} ${d}, ${y}`;
  if (diffDays < 0) return { label, tone: 'overdue' };
  if (diffDays <= 3) return { label, tone: 'soon' };
  return { label, tone: 'neutral' };
}

export function resolveTemplateTitle(pattern: string): string {
  const now = new Date();
  const pad = (n: number) => String(n).padStart(2, '0');
  const today = `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
  const time = `${pad(now.getHours())}:${pad(now.getMinutes())}`;
  const weekday = now.toLocaleDateString('en-US', { weekday: 'long' });
  const tomorrowDate = new Date(now);
  tomorrowDate.setDate(now.getDate() + 1);
  const tomorrow = `${tomorrowDate.getFullYear()}-${pad(tomorrowDate.getMonth() + 1)}-${pad(tomorrowDate.getDate())}`;
  return pattern
    .replace(/@Today/gi, today)
    .replace(/@Now/gi, `${today} ${time}`)
    .replace(/@Time/gi, time)
    .replace(/@Weekday/gi, weekday)
    .replace(/@Tomorrow/gi, tomorrow);
}

const TAG_PALETTES = [
  'bg-blue-500/12 text-blue-600 dark:text-blue-300 border-blue-500/20',
  'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300 border-emerald-500/20',
  'bg-amber-500/14 text-amber-700 dark:text-amber-300 border-amber-500/25',
  'bg-rose-500/12 text-rose-700 dark:text-rose-300 border-rose-500/20',
  'bg-violet-500/12 text-violet-700 dark:text-violet-300 border-violet-500/20',
  'bg-cyan-500/12 text-cyan-700 dark:text-cyan-300 border-cyan-500/20',
  'bg-orange-500/12 text-orange-700 dark:text-orange-300 border-orange-500/20',
];

export function tagColorClass(tag: string): string {
  let h = 0;
  for (let i = 0; i < tag.length; i++) {
    h = (h * 31 + tag.charCodeAt(i)) >>> 0;
  }
  return TAG_PALETTES[h % TAG_PALETTES.length];
}

export interface DiffLine {
  kind: 'same' | 'add' | 'del';
  text: string;
}

export function computeLineDiff(beforeText: string, afterText: string): DiffLine[] {
  const a = beforeText.split('\n');
  const b = afterText.split('\n');
  const m = a.length;
  const n = b.length;
  // Guard huge docs with simple fallback
  if (m * n > 250_000) {
    return [
      ...a.slice(0, 80).map((text) => ({ kind: 'del' as const, text })),
      ...b.slice(0, 80).map((text) => ({ kind: 'add' as const, text })),
    ];
  }
  const dp: number[][] = Array.from({ length: m + 1 }, () => new Array<number>(n + 1).fill(0));
  for (let i = m - 1; i >= 0; i--) {
    for (let j = n - 1; j >= 0; j--) {
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1]);
    }
  }
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < m && j < n) {
    if (a[i] === b[j]) {
      out.push({ kind: 'same', text: a[i] });
      i++;
      j++;
    } else if (dp[i + 1][j] >= dp[i][j + 1]) {
      out.push({ kind: 'del', text: a[i] });
      i++;
    } else {
      out.push({ kind: 'add', text: b[j] });
      j++;
    }
  }
  while (i < m) out.push({ kind: 'del', text: a[i++] });
  while (j < n) out.push({ kind: 'add', text: b[j++] });
  return out;
}

export function unwrapPropValue(raw: string | undefined): unknown {
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (parsed && typeof parsed === 'object' && 't' in parsed && 'v' in parsed) {
      return (parsed as { v: unknown }).v;
    }
    return parsed;
  } catch {
    return raw;
  }
}

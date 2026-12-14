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

// 8-hue calibrated semantic tag palette (1:1 main/internal/design/tokens.go)
const TAG_PALETTES = [
  'bg-[#007aff]/11 text-[#0062cc] dark:bg-[#409cff]/18 dark:text-[#7dc1ff] border-[#007aff]/20 dark:border-[#409cff]/25', // blue
  'bg-[#10b981]/12 text-[#047857] dark:bg-[#34d399]/18 dark:text-[#6ee7b7] border-[#10b981]/22 dark:border-[#34d399]/25', // emerald
  'bg-[#f59e0b]/13 text-[#b45309] dark:bg-[#fbbf24]/18 dark:text-[#fcd34d] border-[#f59e0b]/24 dark:border-[#fbbf24]/25', // amber
  'bg-[#8b5cf6]/12 text-[#6d28d9] dark:bg-[#a78bfa]/18 dark:text-[#c4b5fd] border-[#8b5cf6]/22 dark:border-[#a78bfa]/25', // purple
  'bg-[#f43f5e]/11 text-[#be123c] dark:bg-[#fb7185]/18 dark:text-[#fda4af] border-[#f43f5e]/22 dark:border-[#fb7185]/25', // rose
  'bg-[#14b8a6]/12 text-[#0f766e] dark:bg-[#2dd4bf]/18 dark:text-[#5eead4] border-[#14b8a6]/22 dark:border-[#2dd4bf]/25', // teal
  'bg-[#f97316]/12 text-[#c2410c] dark:bg-[#fb923c]/18 dark:text-[#fdba74] border-[#f97316]/22 dark:border-[#fb923c]/25', // orange
  'bg-[#6366f1]/12 text-[#4338ca] dark:bg-[#818cf8]/18 dark:text-[#a5b4fc] border-[#6366f1]/22 dark:border-[#818cf8]/25', // indigo
];

function fnv1a32(str: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h;
}

export function tagColorClass(tag: string): string {
  return TAG_PALETTES[fnv1a32(tag.toLowerCase()) % TAG_PALETTES.length];
}

export interface FolderGlassTone {
  backTop: string;
  backBottom: string;
  backStroke: string;
  pocketTop: string;
  pocketMid: string;
  pocketBottom: string;
  rim: string;
}

// 6-tone deterministic pastel Liquid Glass folder palette (1:1 main/internal/ui/shell/folder_card.go)
const FOLDER_TONES_LIGHT: FolderGlassTone[] = [
  // 0: Cerulean Sky
  { backTop: 'rgba(138,192,254,0.82)', backBottom: 'rgba(176,214,255,0.68)', backStroke: 'rgba(255,255,255,0.82)', pocketTop: 'rgba(226,241,255,0.80)', pocketMid: 'rgba(234,245,255,0.86)', pocketBottom: 'rgba(242,249,255,0.93)', rim: 'rgba(255,255,255,0.92)' },
  // 1: Mint Sea
  { backTop: 'rgba(130,224,206,0.78)', backBottom: 'rgba(176,238,226,0.64)', backStroke: 'rgba(255,255,255,0.82)', pocketTop: 'rgba(220,249,242,0.80)', pocketMid: 'rgba(230,252,246,0.86)', pocketBottom: 'rgba(240,254,250,0.93)', rim: 'rgba(255,255,255,0.92)' },
  // 2: Iris Lavender
  { backTop: 'rgba(178,162,254,0.78)', backBottom: 'rgba(206,196,255,0.64)', backStroke: 'rgba(255,255,255,0.82)', pocketTop: 'rgba(236,232,255,0.80)', pocketMid: 'rgba(242,239,255,0.86)', pocketBottom: 'rgba(248,246,255,0.93)', rim: 'rgba(255,255,255,0.92)' },
  // 3: Sunlit Peach-Amber
  { backTop: 'rgba(252,196,136,0.78)', backBottom: 'rgba(254,218,176,0.64)', backStroke: 'rgba(255,255,255,0.82)', pocketTop: 'rgba(255,242,226,0.80)', pocketMid: 'rgba(255,246,234,0.86)', pocketBottom: 'rgba(255,250,242,0.93)', rim: 'rgba(255,255,255,0.92)' },
  // 4: Blossom Rose
  { backTop: 'rgba(250,168,196,0.78)', backBottom: 'rgba(254,200,218,0.64)', backStroke: 'rgba(255,255,255,0.82)', pocketTop: 'rgba(255,234,242,0.80)', pocketMid: 'rgba(255,241,246,0.86)', pocketBottom: 'rgba(255,248,250,0.93)', rim: 'rgba(255,255,255,0.92)' },
  // 5: Glacier Aqua
  { backTop: 'rgba(132,212,246,0.80)', backBottom: 'rgba(176,228,250,0.66)', backStroke: 'rgba(255,255,255,0.82)', pocketTop: 'rgba(222,245,255,0.80)', pocketMid: 'rgba(232,249,255,0.86)', pocketBottom: 'rgba(242,252,255,0.93)', rim: 'rgba(255,255,255,0.92)' },
];

const FOLDER_TONES_DARK: FolderGlassTone[] = [
  // 0: Cerulean Sky
  { backTop: 'rgba(56,122,224,0.48)', backBottom: 'rgba(24,44,86,0.66)', backStroke: 'rgba(168,210,255,0.22)', pocketTop: 'rgba(26,44,78,0.78)', pocketMid: 'rgba(22,36,64,0.85)', pocketBottom: 'rgba(18,30,54,0.92)', rim: 'rgba(180,216,255,0.24)' },
  // 1: Mint Sea
  { backTop: 'rgba(34,158,136,0.46)', backBottom: 'rgba(18,54,54,0.66)', backStroke: 'rgba(150,242,222,0.20)', pocketTop: 'rgba(20,52,52,0.78)', pocketMid: 'rgba(16,42,44,0.85)', pocketBottom: 'rgba(14,34,38,0.92)', rim: 'rgba(150,242,222,0.22)' },
  // 2: Iris Lavender
  { backTop: 'rgba(118,92,228,0.46)', backBottom: 'rgba(42,32,82,0.66)', backStroke: 'rgba(198,186,255,0.22)', pocketTop: 'rgba(38,32,74,0.78)', pocketMid: 'rgba(30,26,60,0.85)', pocketBottom: 'rgba(24,22,50,0.92)', rim: 'rgba(198,186,255,0.24)' },
  // 3: Sunlit Peach-Amber
  { backTop: 'rgba(204,132,58,0.44)', backBottom: 'rgba(72,46,24,0.66)', backStroke: 'rgba(254,214,162,0.20)', pocketTop: 'rgba(62,42,26,0.78)', pocketMid: 'rgba(48,34,22,0.85)', pocketBottom: 'rgba(38,28,20,0.92)', rim: 'rgba(254,214,162,0.22)' },
  // 4: Blossom Rose
  { backTop: 'rgba(204,84,128,0.44)', backBottom: 'rgba(74,28,48,0.66)', backStroke: 'rgba(254,186,208,0.20)', pocketTop: 'rgba(64,28,46,0.78)', pocketMid: 'rgba(50,24,38,0.85)', pocketBottom: 'rgba(40,20,32,0.92)', rim: 'rgba(254,186,208,0.22)' },
  // 5: Glacier Aqua
  { backTop: 'rgba(44,148,196,0.46)', backBottom: 'rgba(20,52,72,0.66)', backStroke: 'rgba(162,226,252,0.22)', pocketTop: 'rgba(22,48,68,0.78)', pocketMid: 'rgba(18,38,56,0.85)', pocketBottom: 'rgba(15,32,48,0.92)', rim: 'rgba(162,226,252,0.22)' },
];

export function folderToneForID(id: string, isDark: boolean): FolderGlassTone {
  const idx = fnv1a32(id) % 6;
  return (isDark ? FOLDER_TONES_DARK : FOLDER_TONES_LIGHT)[idx];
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

export const IS_MAC =
  typeof navigator !== 'undefined' &&
  (/mac/i.test(navigator.platform || '') || /mac os/i.test(navigator.userAgent || ''));

export function modKey(key: string): string {
  if (IS_MAC) {
    return key
      .replace(/CommandOrControl\+/gi, '⌘')
      .replace(/CmdOrCtrl\+/gi, '⌘')
      .replace(/Ctrl\+/gi, '⌘')
      .replace(/Alt\+/gi, '⌥')
      .replace(/Shift\+/gi, '⇧');
  }
  return key.replace(/CommandOrControl\+/gi, 'Ctrl+').replace(/CmdOrCtrl\+/gi, 'Ctrl+');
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

function fnv1a64(str: string): bigint {
  let h = 0xcbf29ce484222325n;
  const prime = 0x100000001b3n;
  const mask = 0xffffffffffffffffn;
  const bytes = new TextEncoder().encode(str);
  for (let i = 0; i < bytes.length; i++) {
    h ^= BigInt(bytes[i]);
    h = (h * prime) & mask;
  }
  return h === 0n ? 0x9e3779b97f4a7c15n : h;
}

export interface FolderGlassTone {
  backTop: string;
  backBottom: string;
  backStroke: string;
  pocketTop: string;
  pocketMid: string;
  pocketBottom: string;
  pocketRawTop: string;
  pocketRawMid: string;
  pocketRawBottom: string;
  rim: string;
  accent: string;
}

// 6-tone deterministic pastel Liquid Glass folder palette (1:1 backup/mygo-0.1.1:internal/ui/shell/folder_card.go)
const FOLDER_TONES_LIGHT: FolderGlassTone[] = [
  // 0: Cerulean Sky
  {
    backTop: 'rgba(140,190,248,0.58)',
    backBottom: 'rgba(186,217,252,0.44)',
    backStroke: 'rgba(255,255,255,0.88)',
    pocketTop: 'rgba(239,246,253,0.72)',
    pocketMid: 'rgba(219,234,253,0.82)',
    pocketBottom: 'rgba(188,217,250,0.92)',
    pocketRawTop: 'rgba(228,241,255,0.44)',
    pocketRawMid: 'rgba(180,214,252,0.62)',
    pocketRawBottom: 'rgba(142,191,248,0.78)',
    rim: 'rgba(255,255,255,0.84)',
    accent: '#2563eb',
  },
  // 1: Mint Sea
  {
    backTop: 'rgba(136,222,192,0.58)',
    backBottom: 'rgba(184,240,220,0.44)',
    backStroke: 'rgba(255,255,255,0.86)',
    pocketTop: 'rgba(237,248,250,0.72)',
    pocketMid: 'rgba(215,242,237,0.82)',
    pocketBottom: 'rgba(184,234,221,0.92)',
    pocketRawTop: 'rgba(216,251,240,0.44)',
    pocketRawMid: 'rgba(168,235,212,0.62)',
    pocketRawBottom: 'rgba(134,223,194,0.78)',
    rim: 'rgba(255,255,255,0.84)',
    accent: '#059669',
  },
  // 2: Iris Lavender
  {
    backTop: 'rgba(178,166,248,0.58)',
    backBottom: 'rgba(208,200,252,0.44)',
    backStroke: 'rgba(255,255,255,0.86)',
    pocketTop: 'rgba(242,244,253,0.72)',
    pocketMid: 'rgba(228,227,253,0.82)',
    pocketBottom: 'rgba(209,203,251,0.92)',
    pocketRawTop: 'rgba(237,234,255,0.44)',
    pocketRawMid: 'rgba(204,194,252,0.62)',
    pocketRawBottom: 'rgba(180,166,250,0.78)',
    rim: 'rgba(255,255,255,0.84)',
    accent: '#7c3aed',
  },
  // 3: Sunlit Peach-Amber
  {
    backTop: 'rgba(242,194,136,0.58)',
    backBottom: 'rgba(248,218,180,0.44)',
    backStroke: 'rgba(255,255,255,0.86)',
    pocketTop: 'rgba(246,246,247,0.72)',
    pocketMid: 'rgba(246,236,224,0.82)',
    pocketBottom: 'rgba(242,219,192,0.92)',
    pocketRawTop: 'rgba(255,243,226,0.44)',
    pocketRawMid: 'rgba(250,217,176,0.62)',
    pocketRawBottom: 'rgba(242,196,140,0.78)',
    rim: 'rgba(255,255,255,0.84)',
    accent: '#d97706',
  },
  // 4: Blossom Rose
  {
    backTop: 'rgba(240,168,191,0.58)',
    backBottom: 'rgba(247,200,215,0.44)',
    backStroke: 'rgba(255,255,255,0.86)',
    pocketTop: 'rgba(246,244,250,0.72)',
    pocketMid: 'rgba(245,228,238,0.82)',
    pocketBottom: 'rgba(241,204,220,0.92)',
    pocketRawTop: 'rgba(255,234,241,0.44)',
    pocketRawMid: 'rgba(249,198,214,0.62)',
    pocketRawBottom: 'rgba(240,168,192,0.78)',
    rim: 'rgba(255,255,255,0.84)',
    accent: '#e11d48',
  },
  // 5: Glacier Aqua
  {
    backTop: 'rgba(130,210,232,0.58)',
    backBottom: 'rgba(180,231,244,0.44)',
    backStroke: 'rgba(255,255,255,0.86)',
    pocketTop: 'rgba(238,247,253,0.72)',
    pocketMid: 'rgba(215,239,249,0.82)',
    pocketBottom: 'rgba(182,225,241,0.92)',
    pocketRawTop: 'rgba(224,248,255,0.44)',
    pocketRawMid: 'rgba(168,226,242,0.62)',
    pocketRawBottom: 'rgba(130,207,230,0.78)',
    rim: 'rgba(255,255,255,0.84)',
    accent: '#0284c7',
  },
];

const FOLDER_TONES_DARK: FolderGlassTone[] = [
  // 0: Sapphire Ice
  {
    backTop: 'rgba(31,62,120,0.72)',
    backBottom: 'rgba(20,41,82,0.56)',
    backStroke: 'rgba(191,219,254,0.40)',
    pocketTop: 'rgba(41,67,104,0.70)',
    pocketMid: 'rgba(28,50,90,0.80)',
    pocketBottom: 'rgba(22,41,77,0.90)',
    pocketRawTop: 'rgba(96,165,250,0.34)',
    pocketRawMid: 'rgba(38,76,145,0.56)',
    pocketRawBottom: 'rgba(22,47,94,0.78)',
    rim: 'rgba(232,242,255,0.30)',
    accent: '#93c5fd',
  },
  // 1: Emerald Sea
  {
    backTop: 'rgba(25,77,64,0.72)',
    backBottom: 'rgba(16,51,43,0.56)',
    backStroke: 'rgba(153,246,228,0.36)',
    pocketTop: 'rgba(27,75,81,0.70)',
    pocketMid: 'rgba(24,60,65,0.80)',
    pocketBottom: 'rgba(19,48,51,0.90)',
    pocketRawTop: 'rgba(44,212,170,0.32)',
    pocketRawMid: 'rgba(27,102,84,0.56)',
    pocketRawBottom: 'rgba(16,60,50,0.78)',
    rim: 'rgba(232,242,255,0.30)',
    accent: '#6ee7b7',
  },
  // 2: Amethyst Prism
  {
    backTop: 'rgba(59,47,112,0.72)',
    backBottom: 'rgba(36,28,74,0.56)',
    backStroke: 'rgba(221,214,254,0.38)',
    pocketTop: 'rgba(55,56,101,0.70)',
    pocketMid: 'rgba(44,44,89,0.80)',
    pocketBottom: 'rgba(34,33,73,0.90)',
    pocketRawTop: 'rgba(159,133,255,0.32)',
    pocketRawMid: 'rgba(76,61,143,0.56)',
    pocketRawBottom: 'rgba(42,33,87,0.78)',
    rim: 'rgba(232,242,255,0.30)',
    accent: '#c4b5fd',
  },
  // 3: Amber Copper
  {
    backTop: 'rgba(107,58,30,0.74)',
    backBottom: 'rgba(69,35,18,0.58)',
    backStroke: 'rgba(254,215,170,0.34)',
    pocketTop: 'rgba(76,62,61,0.70)',
    pocketMid: 'rgba(65,47,45,0.80)',
    pocketBottom: 'rgba(53,36,33,0.90)',
    pocketRawTop: 'rgba(245,158,86,0.32)',
    pocketRawMid: 'rgba(124,67,34,0.56)',
    pocketRawBottom: 'rgba(74,38,20,0.78)',
    rim: 'rgba(232,242,255,0.30)',
    accent: '#f5a962',
  },
  // 4: Rose Quartz
  {
    backTop: 'rgba(97,42,63,0.72)',
    backBottom: 'rgba(62,26,40,0.56)',
    backStroke: 'rgba(251,207,232,0.36)',
    pocketTop: 'rgba(75,52,84,0.70)',
    pocketMid: 'rgba(60,40,62,0.80)',
    pocketBottom: 'rgba(49,30,48,0.90)',
    pocketRawTop: 'rgba(244,114,182,0.32)',
    pocketRawMid: 'rgba(117,51,76,0.56)',
    pocketRawBottom: 'rgba(68,29,44,0.78)',
    rim: 'rgba(232,242,255,0.30)',
    accent: '#f472b6',
  },
  // 5: Glacier Cyan
  {
    backTop: 'rgba(24,71,87,0.72)',
    backBottom: 'rgba(15,47,59,0.56)',
    backStroke: 'rgba(165,243,252,0.38)',
    pocketTop: 'rgba(31,71,102,0.70)',
    pocketMid: 'rgba(24,55,77,0.80)',
    pocketBottom: 'rgba(19,45,62,0.90)',
    pocketRawTop: 'rgba(56,189,248,0.32)',
    pocketRawMid: 'rgba(28,89,112,0.56)',
    pocketRawBottom: 'rgba(16,54,69,0.78)',
    rim: 'rgba(232,242,255,0.30)',
    accent: '#67e8f9',
  },
];

export function folderToneForID(id: string, isDark: boolean): FolderGlassTone {
  const idx = Number(fnv1a64(id) % 6n);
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

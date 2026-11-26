import { parseHlc } from '../../core/hlc';
import type { FilterOperator, PropertyType } from '../../db/types';

export const OPTION_COLORS = [
  'slate',
  'blue',
  'emerald',
  'amber',
  'rose',
  'violet',
  'teal',
  'orange',
] as const;

export type OptionColor = (typeof OPTION_COLORS)[number];

const COLOR_BADGE_MAP: Record<string, string> = {
  slate:
    'bg-stone-200/70 text-stone-700 dark:bg-stone-700/60 dark:text-stone-200',
  blue: 'bg-blue-100/80 text-blue-700 dark:bg-blue-900/45 dark:text-blue-300',
  emerald:
    'bg-emerald-100/80 text-emerald-700 dark:bg-emerald-900/45 dark:text-emerald-300',
  amber:
    'bg-amber-100/80 text-amber-800 dark:bg-amber-900/45 dark:text-amber-300',
  rose: 'bg-rose-100/80 text-rose-700 dark:bg-rose-900/45 dark:text-rose-300',
  violet:
    'bg-violet-100/80 text-violet-700 dark:bg-violet-900/45 dark:text-violet-300',
  teal: 'bg-teal-100/80 text-teal-700 dark:bg-teal-900/45 dark:text-teal-300',
  orange:
    'bg-orange-100/80 text-orange-700 dark:bg-orange-900/45 dark:text-orange-300',
};

const COLOR_DOT_MAP: Record<string, string> = {
  slate: 'bg-stone-400',
  blue: 'bg-blue-400',
  emerald: 'bg-emerald-400',
  amber: 'bg-amber-400',
  rose: 'bg-rose-400',
  violet: 'bg-violet-400',
  teal: 'bg-teal-400',
  orange: 'bg-orange-400',
};

export function getOptionBadgeClass(color?: string): string {
  return COLOR_BADGE_MAP[color ?? 'slate'] ?? COLOR_BADGE_MAP.slate!;
}

export function getOptionDotClass(color?: string): string {
  return COLOR_DOT_MAP[color ?? 'slate'] ?? COLOR_DOT_MAP.slate!;
}

export function extractHlcTimestamp(hlc: string | null | undefined, fallbackMs: number): number {
  if (!hlc) return fallbackMs;
  const parsed = parseHlc(hlc);
  return parsed && parsed.ms > 0 ? parsed.ms : fallbackMs;
}

export function formatRelativeTime(timestampMs: number, nowMs: number = Date.now()): string {
  const diff = nowMs - timestampMs;
  if (diff < 45_000) return '刚刚';
  const mins = Math.floor(diff / 60_000);
  if (mins < 60) return `${mins} 分钟前`;
  const hours = Math.floor(diff / 3_600_000);
  if (hours < 24) return `${hours} 小时前`;
  const days = Math.floor(diff / 86_400_000);
  if (days === 1) return '昨天';
  if (days < 7) return `${days} 天前`;

  const d = new Date(timestampMs);
  const now = new Date(nowMs);
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  if (d.getFullYear() === now.getFullYear()) {
    return `${m}-${day}`;
  }
  return `${d.getFullYear()}-${m}-${day}`;
}

export function formatFullDateTime(timestampMs: number): string {
  const d = new Date(timestampMs);
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  return `${y}-${m}-${day} ${hh}:${mm}`;
}

export const PROPERTY_TYPE_LABELS: Record<PropertyType, string> = {
  text: '文本',
  number: '数字',
  select: '单选',
  multi_select: '多选',
  date: '日期',
  checkbox: '复选框',
  url: '链接',
};

export const FILTER_OP_LABELS: Record<FilterOperator, string> = {
  eq: '等于',
  neq: '不等于',
  contains: '包含',
  not_contains: '不包含',
  gt: '大于',
  gte: '大于等于',
  lt: '小于',
  lte: '小于等于',
  is_empty: '为空',
  is_not_empty: '非空',
  has_any: '包含任一',
  has_all: '同时包含',
};

export function operatorsForPropertyType(type: PropertyType | 'pinned' | 'title'): FilterOperator[] {
  switch (type) {
    case 'pinned':
    case 'checkbox':
      return ['eq'];
    case 'select':
      return ['eq', 'neq', 'is_empty', 'is_not_empty'];
    case 'multi_select':
      return ['has_any', 'has_all', 'is_empty', 'is_not_empty'];
    case 'number':
    case 'date':
      return ['eq', 'gt', 'gte', 'lt', 'lte', 'is_empty', 'is_not_empty'];
    case 'title':
    case 'text':
    case 'url':
    default:
      return ['contains', 'not_contains', 'eq', 'is_empty', 'is_not_empty'];
  }
}

export function defaultOperatorForType(type: PropertyType | 'pinned' | 'title'): FilterOperator {
  switch (type) {
    case 'multi_select':
      return 'has_any';
    case 'text':
    case 'url':
    case 'title':
      return 'contains';
    default:
      return 'eq';
  }
}

/**
 * Extracts inline #tags from plain text while ignoring Markdown headings (`# Heading`) and hex colors (`#fff`).
 */
export function extractInlineHashtags(text: string): string[] {
  if (!text) return [];
  const found: string[] = [];
  const seen = new Set<string>();
  const re = /(?:^|[\s\u3000])#([^\s#.,!?;:()[\]{}<>"'`/\\]{1,32})/g;
  let match: RegExpExecArray | null;
  while ((match = re.exec(text)) !== null) {
    const raw = match[1]?.trim();
    if (!raw) continue;
    // Skip pure hex color codes like #fff, #f7f6f3
    if (/^[0-9a-f]{3}([0-9a-f]{3})?([0-9a-f]{2})?$/i.test(raw)) continue;
    const key = raw.toLowerCase();
    if (!seen.has(key)) {
      seen.add(key);
      found.push(raw);
    }
  }
  return found;
}

/**
 * Returns true if the URL points to localhost or a private / LAN / Tailscale IP range.
 */
export function isLocalOrPrivateHost(urlString: string): boolean {
  try {
    const parsed = new URL(urlString);
    const host = parsed.hostname.toLowerCase().replace(/^\[|\]$/g, '');
    if (
      host === 'localhost' ||
      host === '127.0.0.1' ||
      host === '::1' ||
      host === '0.0.0.0' ||
      host.endsWith('.local') ||
      host.endsWith('.localhost') ||
      host.endsWith('.ts.net')
    ) {
      return true;
    }
    // IPv4 private blocks: 10/8, 172.16/12, 192.168/16, 100.64/10 (Tailscale/CGNAT)
    const parts = host.split('.').map((p) => Number(p));
    if (parts.length === 4 && parts.every((n) => Number.isInteger(n) && n >= 0 && n <= 255)) {
      const [a, b] = parts as [number, number, number, number];
      if (a === 10) return true;
      if (a === 192 && b === 168) return true;
      if (a === 172 && b >= 16 && b <= 31) return true;
      if (a === 100 && b >= 64 && b <= 127) return true;
      if (a === 127) return true;
    }
    return false;
  } catch {
    return true;
  }
}

export function downloadBlobFile(filename: string, data: Blob | Uint8Array | string, mimeType: string): void {
  let blob: Blob;
  if (data instanceof Blob) {
    blob = data;
  } else if (typeof data === 'string') {
    blob = new Blob([data], { type: mimeType });
  } else {
    const copy = new Uint8Array(data.byteLength);
    copy.set(data);
    blob = new Blob([copy], { type: mimeType });
  }

  if (typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') return;
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.style.display = 'none';
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function safeJsonParse<T>(json: string, fallback: T): T {
  if (!json) return fallback;
  try {
    return JSON.parse(json) as T;
  } catch {
    return fallback;
  }
}

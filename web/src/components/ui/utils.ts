import type { FilterOperator, PropertyType, TemplateScope } from '../../core/types';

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

/**
 * Quiet.md low-saturation neutral & pastel badge palette.
 */
const COLOR_BADGE_MAP: Record<string, string> = {
  slate: 'bg-black/[0.05] text-[#525459] dark:bg-white/[0.08] dark:text-[#c7c8cc]',
  blue: 'bg-[#edf3ff] text-[#2856b8] dark:bg-[#336df4]/20 dark:text-[#96b8fc]',
  emerald: 'bg-[#ebf7f0] text-[#1f6e43] dark:bg-[#22c55e]/18 dark:text-[#86d8a8]',
  amber: 'bg-[#faf3e6] text-[#8a5a14] dark:bg-[#eab308]/18 dark:text-[#e9c878]',
  rose: 'bg-[#fcedef] text-[#a33344] dark:bg-[#f43f5e]/18 dark:text-[#f2a0ac]',
  violet: 'bg-[#f2effc] text-[#573ca6] dark:bg-[#8b5cf6]/20 dark:text-[#bfb0f5]',
  teal: 'bg-[#eaf6f5] text-[#1b6b66] dark:bg-[#14b8a6]/18 dark:text-[#82d3cc]',
  orange: 'bg-[#fbf1ea] text-[#9b4c18] dark:bg-[#f97316]/18 dark:text-[#f0b184]',
};

export function getOptionBadgeClass(color?: string): string {
  return COLOR_BADGE_MAP[color ?? 'slate'] ?? COLOR_BADGE_MAP.slate!;
}

/**
 * Zero-pressure display title derivation:
 * 1) Explicit title if non-empty
 * 2) First non-empty line of plain_text / excerpt
 * 3) Fallback '无标题'
 */
export function getNoteDisplayTitle(note: {
  title?: string | null;
  excerpt?: string | null;
  plain_text?: string | null;
}): string {
  const explicit = (note.title ?? '').trim();
  if (explicit) return explicit;
  const source = (note.plain_text || note.excerpt || '').trim();
  if (source) {
    const firstLine =
      source
        .split(/\r?\n/)
        .map((line) => line.trim())
        .find((line) => line.length > 0) ?? '';
    if (firstLine) {
      return firstLine.length > 60 ? `${firstLine.slice(0, 60)}…` : firstLine;
    }
  }
  return '无标题';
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

export function operatorsForPropertyType(
  type: PropertyType | 'pinned' | 'title',
): FilterOperator[] {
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

export function extractInlineHashtags(text: string): string[] {
  if (!text) return [];
  const found: string[] = [];
  const seen = new Set<string>();
  const re = /(?:^|[\s\u3000])#([^\s#.,!?;:()[\]{}<>"'`/\\]{1,32})/g;
  let match: RegExpExecArray | null;
  while ((match = re.exec(text)) !== null) {
    const raw = match[1]?.trim();
    if (!raw) continue;
    if (/^[0-9a-f]{3}([0-9a-f]{3})?([0-9a-f]{2})?$/i.test(raw)) continue;
    const key = raw.toLowerCase();
    if (!seen.has(key)) {
      seen.add(key);
      found.push(raw);
    }
  }
  return found;
}

export function downloadBlobFile(
  filename: string,
  data: Blob | Uint8Array | string,
  mimeType: string,
): void {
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

export const TEMPLATE_SCOPE_LABELS: Record<TemplateScope, string> = {
  any: '通用',
  note: '仅普通笔记',
  database: '仅数据表笔记',
};

export const TEMPLATE_SCOPE_SHORT_LABELS: Record<TemplateScope, string> = {
  any: '通用',
  note: '普通笔记',
  database: '数据表',
};

export const TEMPLATE_EMOJI_PRESETS = [
  '📝',
  '📚',
  '📐',
  '📋',
  '💡',
  '✅',
  '🗓️',
  '🎯',
  '🧪',
  '📊',
  '🧭',
  '🔖',
  '⚡',
  '🌿',
  '✍️',
  '🗂️',
] as const;

export const TEMPLATE_VARIABLES = [
  { token: '{{date}}', label: '日期', example: '2026-11-27' },
  { token: '{{weekday}}', label: '星期', example: '周五' },
  { token: '{{time}}', label: '时间', example: '09:30' },
  { token: '{{datetime}}', label: '日期时间', example: '2026-11-27 09:30' },
] as const;

const CN_WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'] as const;

export function renderTemplatePatternPreview(pattern: string, now: Date = new Date()): string {
  if (!pattern) return '';
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  const hh = String(now.getHours()).padStart(2, '0');
  const mm = String(now.getMinutes()).padStart(2, '0');
  const dateStr = `${y}-${m}-${d}`;
  const timeStr = `${hh}:${mm}`;
  const datetimeStr = `${dateStr} ${timeStr}`;
  const weekdayStr = CN_WEEKDAYS[now.getDay()] ?? '周一';

  return pattern
    .replace(/\{\{date\}\}/g, dateStr)
    .replace(/\{\{time\}\}/g, timeStr)
    .replace(/\{\{datetime\}\}/g, datetimeStr)
    .replace(/\{\{weekday\}\}/g, weekdayStr);
}

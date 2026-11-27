const FULL_CN_WEEKDAYS = [
  '星期日',
  '星期一',
  '星期二',
  '星期三',
  '星期四',
  '星期五',
  '星期六',
] as const;

export interface TemplateVarValues {
  date: string;
  time: string;
  datetime: string;
  weekday: string;
}

export function getTemplateVarValues(now: Date = new Date()): TemplateVarValues {
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  const hh = String(now.getHours()).padStart(2, '0');
  const mm = String(now.getMinutes()).padStart(2, '0');
  const date = `${y}-${m}-${d}`;
  const time = `${hh}:${mm}`;
  const datetime = `${date} ${time}`;
  const weekday = FULL_CN_WEEKDAYS[now.getDay()] ?? '星期日';
  return { date, time, datetime, weekday };
}

export function expandTemplateVariablesInText(text: string, now: Date = new Date()): string {
  if (!text || !text.includes('{{')) return text;
  const vars = getTemplateVarValues(now);
  return text
    .replace(/\{\{date\}\}/g, vars.date)
    .replace(/\{\{time\}\}/g, vars.time)
    .replace(/\{\{datetime\}\}/g, vars.datetime)
    .replace(/\{\{weekday\}\}/g, vars.weekday);
}

const EXPANDABLE_ATTR_KEYS = new Set(['caption', 'label', 'heading', 'title', 'latex']);

function cloneAndExpandNode(value: unknown, vars: TemplateVarValues, parentKey?: string): unknown {
  if (typeof value === 'string') {
    if (
      (parentKey === 'text' || (parentKey !== undefined && EXPANDABLE_ATTR_KEYS.has(parentKey))) &&
      value.includes('{{')
    ) {
      return value
        .replace(/\{\{date\}\}/g, vars.date)
        .replace(/\{\{time\}\}/g, vars.time)
        .replace(/\{\{datetime\}\}/g, vars.datetime)
        .replace(/\{\{weekday\}\}/g, vars.weekday);
    }
    return value;
  }

  if (Array.isArray(value)) {
    return value.map((item) => cloneAndExpandNode(item, vars));
  }

  if (value !== null && typeof value === 'object') {
    const out: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
      if (k === 'attrs' && v !== null && typeof v === 'object' && !Array.isArray(v)) {
        const clonedAttrs: Record<string, unknown> = {};
        for (const [ak, av] of Object.entries(v as Record<string, unknown>)) {
          clonedAttrs[ak] = cloneAndExpandNode(av, vars, ak);
        }
        out[k] = clonedAttrs;
      } else {
        out[k] = cloneAndExpandNode(v, vars, k);
      }
    }
    return out;
  }

  return value;
}

/**
 * Pure deep-clone expansion of Tiptap ProseMirror JSON template content.
 * Expands {{date}}, {{time}}, {{datetime}}, and {{weekday}} (星期日..星期六)
 * without ever mutating the original template object.
 */
export function expandTemplateContentJson<T extends Record<string, unknown>>(
  contentJson: T,
  now: Date = new Date(),
): T {
  const vars = getTemplateVarValues(now);
  return cloneAndExpandNode(contentJson, vars) as T;
}

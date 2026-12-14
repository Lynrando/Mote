import type { CollectionViewDef, NoteSummary, PropertyDefinition } from '../../types/mote';

export const SYS_PROP_TITLE = '__title__';
export const SYS_PROP_TAGS = '__tags__';
export const SYS_PROP_CREATED = '__created__';
export const SYS_PROP_EDITED = '__edited__';

export type PropertyVisibility = 'always_show' | 'hide_when_empty' | 'always_hide';

export interface SelectOption {
  id: string;
  label: string;
  color?: string;
  group?: 'to_do' | 'in_progress' | 'complete' | string;
}

export interface PropertyConfig {
  options: SelectOption[];
  visibility: PropertyVisibility;
  raw: Record<string, unknown>;
}

export interface ViewFilterRule {
  id: string;
  prop: string;
  op: string;
  value: string;
}

export interface ViewFilterConfig {
  groupBy?: string;
  match: 'and' | 'or';
  rules: ViewFilterRule[];
  dateProp?: string;
  hideEmptyGroups?: boolean;
}

export interface ViewSortRule {
  prop: string;
  dir: 'asc' | 'desc';
}

export interface VisiblePropsConfig {
  hidden: string[];
  order: string[];
  columnWidths: Record<string, number>;
}

export const SEMANTIC_COLORS: Array<{ id: string; label: string; dot: string; badge: string }> = [
  { id: 'blue', label: 'Blue', dot: 'bg-blue-500', badge: 'bg-blue-500/14 text-blue-700 dark:text-blue-300' },
  { id: 'green', label: 'Green', dot: 'bg-emerald-500', badge: 'bg-emerald-500/14 text-emerald-700 dark:text-emerald-300' },
  { id: 'amber', label: 'Amber', dot: 'bg-amber-500', badge: 'bg-amber-500/15 text-amber-700 dark:text-amber-300' },
  { id: 'purple', label: 'Purple', dot: 'bg-purple-500', badge: 'bg-purple-500/14 text-purple-700 dark:text-purple-300' },
  { id: 'rose', label: 'Rose', dot: 'bg-rose-500', badge: 'bg-rose-500/14 text-rose-700 dark:text-rose-300' },
  { id: 'slate', label: 'Slate', dot: 'bg-slate-400', badge: 'bg-zinc-500/14 text-[var(--mote-fg)]' },
];

export const OPTION_COLOR_CLASSES: Record<string, string> = {
  ...Object.fromEntries(SEMANTIC_COLORS.map((c) => [c.id, c.badge])),
  red: 'bg-rose-500/15 text-rose-700 dark:text-rose-300',
  pink: 'bg-rose-500/14 text-rose-700 dark:text-rose-300',
  orange: 'bg-orange-500/15 text-orange-700 dark:text-orange-300',
  yellow: 'bg-amber-500/15 text-amber-700 dark:text-amber-300',
  emerald: 'bg-emerald-500/14 text-emerald-700 dark:text-emerald-300',
  teal: 'bg-teal-500/14 text-teal-700 dark:text-teal-300',
  cyan: 'bg-cyan-500/14 text-cyan-700 dark:text-cyan-300',
  sky: 'bg-sky-500/14 text-sky-700 dark:text-sky-300',
  indigo: 'bg-indigo-500/14 text-indigo-700 dark:text-indigo-300',
  violet: 'bg-purple-500/14 text-purple-700 dark:text-purple-300',
  gray: 'bg-zinc-500/14 text-[var(--mote-fg)]',
  grey: 'bg-zinc-500/14 text-[var(--mote-fg)]',
};

/**
 * Resolves a semantic badge class from an option's configured color, with a smart fallback
 * for common priority labels (P0/Urgent/Critical -> rose, P1/High -> amber, P2/Medium -> blue)
 * when options were saved with generic default/slate color.
 */
export function resolveOptionColorClass(color?: string, label?: string): string {
  const norm = (color || '').trim().toLowerCase();
  if (norm && norm !== 'slate' && norm !== 'gray' && norm !== 'grey' && norm !== 'default') {
    const hit = OPTION_COLOR_CLASSES[norm];
    if (hit) return hit;
  }
  const l = (label || '').trim().toLowerCase();
  if (l === 'p0' || l === 'urgent' || l === 'critical' || l === 'blocker') {
    return OPTION_COLOR_CLASSES.rose;
  }
  if (l === 'p1' || l === 'high') {
    return OPTION_COLOR_CLASSES.amber;
  }
  if (l === 'p2' || l === 'medium') {
    return OPTION_COLOR_CLASSES.blue;
  }
  return OPTION_COLOR_CLASSES[norm] ?? OPTION_COLOR_CLASSES.slate;
}

export const PROPERTY_TYPES: Array<{ type: PropertyDefinition['type']; label: string }> = [
  { type: 'text', label: 'Text' },
  { type: 'number', label: 'Number' },
  { type: 'select', label: 'Select' },
  { type: 'multi_select', label: 'Multi-select' },
  { type: 'status', label: 'Status' },
  { type: 'date', label: 'Date' },
  { type: 'checkbox', label: 'Checkbox' },
  { type: 'url', label: 'URL' },
  { type: 'email', label: 'Email' },
  { type: 'phone', label: 'Phone' },
  { type: 'created_time', label: 'Created time' },
  { type: 'updated_time', label: 'Last edited' },
];

export function parsePropertyConfig(configJson?: string): PropertyConfig {
  try {
    const raw = (JSON.parse(configJson || '{}') || {}) as Record<string, unknown>;
    let options: SelectOption[] = [];
    if (Array.isArray(raw.options)) {
      options = raw.options.map((o: unknown, idx: number) => {
        if (typeof o === 'string') return { id: `opt_${idx}_${o.toLowerCase().replace(/\W+/g, '_')}`, label: o, color: 'slate' };
        const obj = (o || {}) as Record<string, unknown>;
        const label = String(obj.label || obj.name || obj.id || '');
        const id = String(obj.id || `opt_${idx}_${label.toLowerCase().replace(/\W+/g, '_')}`);
        return {
          id,
          label,
          color: String(obj.color || 'slate'),
          group: obj.group ? String(obj.group) : undefined,
        };
      });
    } else if (raw.options && typeof raw.options === 'object') {
      options = Object.entries(raw.options as Record<string, Record<string, unknown>>).map(([k, v]) => ({
        id: String(v.id || k),
        label: String(v.label || v.name || k),
        color: String(v.color || 'slate'),
        group: v.group ? String(v.group) : undefined,
      }));
    }
    const visRaw = String(raw.visibility || 'always_show');
    const visibility: PropertyVisibility =
      visRaw === 'hide_when_empty' || visRaw === 'always_hide' ? visRaw : 'always_show';
    return { options, visibility, raw };
  } catch {
    return { options: [], visibility: 'always_show', raw: {} };
  }
}

export function buildPropertyConfigObject(
  prevRaw: Record<string, unknown>,
  patch: { options?: SelectOption[]; visibility?: PropertyVisibility },
): Record<string, unknown> {
  const next: Record<string, unknown> = { ...prevRaw };
  if (patch.options !== undefined) next.options = patch.options;
  if (patch.visibility !== undefined) next.visibility = patch.visibility;
  return next;
}

export function resolveOption(opts: SelectOption[], raw: unknown): SelectOption | null {
  const s = String(raw ?? '').trim();
  if (!s) return null;
  return opts.find((o) => o.id === s) ?? opts.find((o) => o.label.toLowerCase() === s.toLowerCase()) ?? null;
}

export function defaultConfigForType(type: PropertyDefinition['type']): Record<string, unknown> {
  if (type === 'status') {
    return {
      visibility: 'always_show',
      options: [
        { id: 'opt_not_started', label: 'Not started', color: 'slate', group: 'to_do' },
        { id: 'opt_in_progress', label: 'In progress', color: 'blue', group: 'in_progress' },
        { id: 'opt_done', label: 'Done', color: 'green', group: 'complete' },
      ],
    };
  }
  if (type === 'select' || type === 'multi_select') {
    return {
      visibility: 'always_show',
      options: [
        { id: 'opt_low', label: 'Low', color: 'slate' },
        { id: 'opt_medium', label: 'Medium', color: 'amber' },
        { id: 'opt_high', label: 'High', color: 'rose' },
      ],
    };
  }
  return { visibility: 'always_show' };
}

export function parseViewFilterConfig(view: CollectionViewDef | null): ViewFilterConfig {
  if (!view?.filter_json) return { match: 'and', rules: [] };
  try {
    const raw = JSON.parse(view.filter_json) as Record<string, unknown>;
    const rulesRaw = Array.isArray(raw.rules) ? raw.rules : [];
    const rules: ViewFilterRule[] = rulesRaw.map((r: unknown, i: number) => {
      const obj = (r || {}) as Record<string, unknown>;
      return {
        id: String(obj.id || `rule_${i}`),
        prop: String(obj.prop || obj.property || obj.prop_id || SYS_PROP_TITLE),
        op: String(obj.op || obj.operator || 'contains'),
        value: obj.value != null ? String(obj.value) : '',
      };
    });
    return {
      groupBy: raw.groupBy ? String(raw.groupBy) : undefined,
      match: raw.match === 'or' ? 'or' : 'and',
      rules,
      dateProp: raw.dateProp ? String(raw.dateProp) : undefined,
      hideEmptyGroups: Boolean(raw.hideEmptyGroups),
    };
  } catch {
    return { match: 'and', rules: [] };
  }
}

export function parseViewSortRules(view: CollectionViewDef | null): ViewSortRule[] {
  if (!view?.sort_json) return [];
  try {
    const raw = JSON.parse(view.sort_json);
    if (!Array.isArray(raw)) return [];
    return raw
      .map((r: unknown) => {
        const obj = (r || {}) as Record<string, unknown>;
        const prop = String(obj.prop || obj.property || obj.prop_id || '');
        const dir: 'asc' | 'desc' = String(obj.dir || obj.direction || 'asc').toLowerCase() === 'desc' ? 'desc' : 'asc';
        return { prop, dir };
      })
      .filter((r) => Boolean(r.prop));
  } catch {
    return [];
  }
}

export function parseVisiblePropsConfig(view: CollectionViewDef | null, allProps: PropertyDefinition[]): VisiblePropsConfig {
  const allIds = allProps.map((p) => p.id);
  if (!view?.visible_props_json) {
    return { hidden: [], order: allIds, columnWidths: {} };
  }
  try {
    const raw = JSON.parse(view.visible_props_json);
    if (Array.isArray(raw)) {
      const shown = new Set(raw.map(String));
      const hidden = allIds.filter((id) => !shown.has(id));
      const ordered = [...raw.map(String).filter((id) => allIds.includes(id)), ...allIds.filter((id) => !shown.has(id))];
      return { hidden, order: ordered, columnWidths: {} };
    }
    if (raw && typeof raw === 'object') {
      const obj = raw as { hidden?: string[]; shown?: string[]; order?: string[]; columnWidths?: Record<string, number> };
      let hidden: string[] = [];
      if (Array.isArray(obj.hidden)) {
        hidden = obj.hidden.map(String);
      } else if (Array.isArray(obj.shown)) {
        const shownSet = new Set(obj.shown.map(String));
        hidden = allIds.filter((id) => !shownSet.has(id));
      }
      const orderRaw = Array.isArray(obj.order) ? obj.order.map(String) : Array.isArray(obj.shown) ? obj.shown.map(String) : [];
      const order = [...orderRaw.filter((id) => allIds.includes(id)), ...allIds.filter((id) => !orderRaw.includes(id))];
      return {
        hidden,
        order,
        columnWidths: obj.columnWidths && typeof obj.columnWidths === 'object' ? obj.columnWidths : {},
      };
    }
  } catch {
    // fallback
  }
  return { hidden: [], order: allIds, columnWidths: {} };
}

export interface OperatorDef {
  op: string;
  label: string;
  needsValue: boolean;
}

export function getOperatorsForField(fieldId: string, props: PropertyDefinition[]): OperatorDef[] {
  if (fieldId === SYS_PROP_TAGS) {
    return [
      { op: 'contains', label: 'contains', needsValue: true },
      { op: 'not_contains', label: 'does not contain', needsValue: true },
      { op: 'is_empty', label: 'is empty', needsValue: false },
      { op: 'is_not_empty', label: 'is not empty', needsValue: false },
    ];
  }
  if (fieldId === SYS_PROP_CREATED || fieldId === SYS_PROP_EDITED) {
    return [
      { op: 'after', label: 'is after', needsValue: true },
      { op: 'before', label: 'is before', needsValue: true },
      { op: 'is', label: 'is on', needsValue: true },
    ];
  }
  const prop = props.find((p) => p.id === fieldId);
  const type = prop?.type ?? 'text';
  if (type === 'checkbox') {
    return [
      { op: 'checked', label: 'is checked', needsValue: false },
      { op: 'unchecked', label: 'is unchecked', needsValue: false },
    ];
  }
  if (type === 'number') {
    return [
      { op: 'eq', label: '=', needsValue: true },
      { op: 'neq', label: '≠', needsValue: true },
      { op: 'gt', label: '>', needsValue: true },
      { op: 'gte', label: '≥', needsValue: true },
      { op: 'lt', label: '<', needsValue: true },
      { op: 'lte', label: '≤', needsValue: true },
      { op: 'is_empty', label: 'is empty', needsValue: false },
      { op: 'is_not_empty', label: 'is not empty', needsValue: false },
    ];
  }
  if (type === 'select' || type === 'status') {
    return [
      { op: 'is', label: 'is', needsValue: true },
      { op: 'is_not', label: 'is not', needsValue: true },
      { op: 'is_empty', label: 'is empty', needsValue: false },
      { op: 'is_not_empty', label: 'is not empty', needsValue: false },
    ];
  }
  if (type === 'multi_select') {
    return [
      { op: 'contains', label: 'contains', needsValue: true },
      { op: 'not_contains', label: 'does not contain', needsValue: true },
      { op: 'is_empty', label: 'is empty', needsValue: false },
      { op: 'is_not_empty', label: 'is not empty', needsValue: false },
    ];
  }
  if (type === 'date' || type === 'created_time' || type === 'updated_time') {
    return [
      { op: 'is', label: 'is', needsValue: true },
      { op: 'before', label: 'is before', needsValue: true },
      { op: 'after', label: 'is after', needsValue: true },
      { op: 'is_empty', label: 'is empty', needsValue: false },
      { op: 'is_not_empty', label: 'is not empty', needsValue: false },
    ];
  }
  return [
    { op: 'contains', label: 'contains', needsValue: true },
    { op: 'not_contains', label: 'does not contain', needsValue: true },
    { op: 'is', label: 'is', needsValue: true },
    { op: 'is_not', label: 'is not', needsValue: true },
    { op: 'starts_with', label: 'starts with', needsValue: true },
    { op: 'is_empty', label: 'is empty', needsValue: false },
    { op: 'is_not_empty', label: 'is not empty', needsValue: false },
  ];
}

function toIsoDate(ts: number): string {
  if (!ts) return '';
  const d = new Date(ts > 1e12 ? ts : ts * 1000);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function evaluateSingleRule(
  rec: NoteSummary,
  rule: ViewFilterRule,
  props: PropertyDefinition[],
  getCell: (noteId: string, propId: string) => unknown,
): boolean {
  const { prop: fieldId, op, value } = rule;
  const want = (value || '').trim();
  const wantLower = want.toLowerCase();

  if (fieldId === SYS_PROP_TAGS) {
    const tags = (rec.tags || []).map((t) => t.toLowerCase());
    if (op === 'is_empty') return tags.length === 0;
    if (op === 'is_not_empty') return tags.length > 0;
    if (!wantLower) return true;
    if (op === 'contains') return tags.some((t) => t === wantLower || t.includes(wantLower));
    if (op === 'not_contains') return !tags.some((t) => t === wantLower || t.includes(wantLower));
    return true;
  }

  if (fieldId === SYS_PROP_TITLE) {
    const s = (rec.title || '').trim();
    const sLower = s.toLowerCase();
    if (op === 'is_empty') return s.length === 0;
    if (op === 'is_not_empty') return s.length > 0;
    if (!wantLower) return true;
    if (op === 'contains') return sLower.includes(wantLower);
    if (op === 'not_contains') return !sLower.includes(wantLower);
    if (op === 'is') return sLower === wantLower;
    if (op === 'is_not') return sLower !== wantLower;
    if (op === 'starts_with') return sLower.startsWith(wantLower);
    return true;
  }

  if (fieldId === SYS_PROP_CREATED || fieldId === SYS_PROP_EDITED) {
    const iso = toIsoDate(fieldId === SYS_PROP_CREATED ? rec.created_at : rec.updated_at);
    if (!want) return true;
    if (op === 'is') return iso === want.slice(0, 10);
    if (op === 'before') return iso < want.slice(0, 10);
    if (op === 'after') return iso > want.slice(0, 10);
    return true;
  }

  const propDef = props.find((p) => p.id === fieldId);
  if (!propDef) return true;
  const raw =
    propDef.type === 'created_time'
      ? toIsoDate(rec.created_at)
      : propDef.type === 'updated_time'
        ? toIsoDate(rec.updated_at)
        : getCell(rec.id, propDef.id);

  const isEmpty =
    raw == null ||
    raw === '' ||
    (Array.isArray(raw) && raw.length === 0);

  if (op === 'is_empty') return isEmpty;
  if (op === 'is_not_empty') return !isEmpty;

  if (propDef.type === 'checkbox') {
    if (op === 'checked') return Boolean(raw);
    if (op === 'unchecked') return !raw;
    return true;
  }

  if (!want) return true;

  if (propDef.type === 'number') {
    const num = Number(raw);
    const target = Number(want);
    if (!Number.isFinite(num) || !Number.isFinite(target)) return false;
    if (op === 'eq' || op === 'is') return num === target;
    if (op === 'neq' || op === 'is_not') return num !== target;
    if (op === 'gt') return num > target;
    if (op === 'gte') return num >= target;
    if (op === 'lt') return num < target;
    if (op === 'lte') return num <= target;
    return true;
  }

  if (propDef.type === 'select' || propDef.type === 'status') {
    const opts = parsePropertyConfig(propDef.config_json).options;
    const matched = resolveOption(opts, raw);
    const targetOpt = resolveOption(opts, want);
    const same =
      (matched && targetOpt && matched.id === targetOpt.id) ||
      String(raw ?? '').toLowerCase() === wantLower ||
      (matched?.label.toLowerCase() === wantLower);
    if (op === 'is') return same;
    if (op === 'is_not') return !same;
    return true;
  }

  if (propDef.type === 'multi_select') {
    const opts = parsePropertyConfig(propDef.config_json).options;
    const arr = (Array.isArray(raw) ? raw : raw ? [raw] : []).map((x) => {
      const m = resolveOption(opts, x);
      return { id: m?.id ?? String(x), label: (m?.label ?? String(x)).toLowerCase() };
    });
    const targetOpt = resolveOption(opts, want);
    const has = arr.some(
      (item) => (targetOpt && item.id === targetOpt.id) || item.id.toLowerCase() === wantLower || item.label === wantLower,
    );
    if (op === 'contains' || op === 'is') return has;
    if (op === 'not_contains' || op === 'is_not') return !has;
    return true;
  }

  if (propDef.type === 'date' || propDef.type === 'created_time' || propDef.type === 'updated_time') {
    const iso = String(raw ?? '').slice(0, 10);
    if (!iso) return false;
    const wIso = want.slice(0, 10);
    if (op === 'is') return iso === wIso;
    if (op === 'before') return iso < wIso;
    if (op === 'after') return iso > wIso;
    return true;
  }

  const s = String(raw ?? '').toLowerCase();
  if (op === 'contains') return s.includes(wantLower);
  if (op === 'not_contains') return !s.includes(wantLower);
  if (op === 'is' || op === 'eq') return s === wantLower;
  if (op === 'is_not' || op === 'neq') return s !== wantLower;
  if (op === 'starts_with') return s.startsWith(wantLower);
  return true;
}

export function applyViewFilters(
  records: NoteSummary[],
  config: ViewFilterConfig,
  props: PropertyDefinition[],
  getCell: (noteId: string, propId: string) => unknown,
  searchQuery: string,
): NoteSummary[] {
  const q = searchQuery.trim().toLowerCase();
  return records.filter((rec) => {
    if (q) {
      let hit = (rec.title || '').toLowerCase().includes(q) || (rec.tags || []).some((t) => t.toLowerCase().includes(q));
      if (!hit) {
        for (const p of props) {
          const v = getCell(rec.id, p.id);
          if (v == null) continue;
          if (p.type === 'select' || p.type === 'status') {
            const opt = resolveOption(parsePropertyConfig(p.config_json).options, v);
            if ((opt?.label || String(v)).toLowerCase().includes(q)) {
              hit = true;
              break;
            }
          } else if (String(v).toLowerCase().includes(q)) {
            hit = true;
            break;
          }
        }
      }
      if (!hit) return false;
    }

    if (config.rules.length === 0) return true;
    if (config.match === 'or') {
      return config.rules.some((rule) => evaluateSingleRule(rec, rule, props, getCell));
    }
    return config.rules.every((rule) => evaluateSingleRule(rec, rule, props, getCell));
  });
}

export function applyViewSorts(
  records: NoteSummary[],
  sorts: ViewSortRule[],
  props: PropertyDefinition[],
  getCell: (noteId: string, propId: string) => unknown,
): NoteSummary[] {
  if (sorts.length === 0) return records;
  const propsById = new Map(props.map((p) => [p.id, p]));
  return [...records].sort((a, b) => {
    for (const s of sorts) {
      let cmp = 0;
      if (s.prop === SYS_PROP_TITLE || s.prop === 'title') {
        cmp = (a.title || '').localeCompare(b.title || '', undefined, { numeric: true });
      } else if (s.prop === SYS_PROP_CREATED) {
        cmp = (a.created_at || 0) - (b.created_at || 0);
      } else if (s.prop === SYS_PROP_EDITED) {
        cmp = (a.updated_at || 0) - (b.updated_at || 0);
      } else if (s.prop === SYS_PROP_TAGS) {
        cmp = (a.tags || []).join(',').localeCompare((b.tags || []).join(','));
      } else {
        const p = propsById.get(s.prop);
        if (!p) continue;
        if (p.type === 'created_time') {
          cmp = (a.created_at || 0) - (b.created_at || 0);
        } else if (p.type === 'updated_time') {
          cmp = (a.updated_at || 0) - (b.updated_at || 0);
        } else {
          const va = getCell(a.id, p.id);
          const vb = getCell(b.id, p.id);
          if (p.type === 'number') {
            const na = va == null || va === '' ? Number.POSITIVE_INFINITY : Number(va);
            const nb = vb == null || vb === '' ? Number.POSITIVE_INFINITY : Number(vb);
            cmp = na - nb;
          } else if (p.type === 'checkbox') {
            cmp = (va ? 1 : 0) - (vb ? 1 : 0);
          } else if (p.type === 'select' || p.type === 'status') {
            const opts = parsePropertyConfig(p.config_json).options;
            const oa = resolveOption(opts, va);
            const ob = resolveOption(opts, vb);
            const ia = oa ? opts.findIndex((o) => o.id === oa.id) : 9999;
            const ib = ob ? opts.findIndex((o) => o.id === ob.id) : 9999;
            cmp = ia - ib;
          } else {
            cmp = String(va ?? '').localeCompare(String(vb ?? ''), undefined, { numeric: true });
          }
        }
      }
      if (cmp !== 0) return s.dir === 'asc' ? cmp : -cmp;
    }
    return 0;
  });
}

export function deriveInitialPropsFromFilters(
  config: ViewFilterConfig,
  props: PropertyDefinition[],
): Record<string, unknown> {
  if (config.match !== 'and') return {};
  const out: Record<string, unknown> = {};
  for (const r of config.rules) {
    const p = props.find((x) => x.id === r.prop);
    if (!p) continue;
    if (p.type === 'checkbox') {
      if (r.op === 'checked') out[p.name] = true;
      else if (r.op === 'unchecked') out[p.name] = false;
    } else if ((p.type === 'select' || p.type === 'status') && r.op === 'is' && r.value) {
      out[p.name] = r.value;
    } else if (p.type === 'multi_select' && r.op === 'contains' && r.value) {
      out[p.name] = [r.value];
    } else if (p.type === 'number' && (r.op === 'eq' || r.op === 'is') && r.value) {
      const n = Number(r.value);
      if (Number.isFinite(n)) out[p.name] = n;
    } else if (p.type === 'date' && r.op === 'is' && r.value) {
      out[p.name] = r.value;
    } else if ((p.type === 'text' || p.type === 'url' || p.type === 'email' || p.type === 'phone') && r.op === 'is' && r.value) {
      out[p.name] = r.value;
    }
  }
  return out;
}

export function formatCellBadges(p: PropertyDefinition, val: unknown): Array<{ label: string; colorClass: string }> {
  if (val == null || val === '') return [];
  if (p.type === 'select' || p.type === 'status') {
    const opts = parsePropertyConfig(p.config_json).options;
    const opt = resolveOption(opts, val);
    const label = opt?.label ?? String(val);
    return [
      {
        label,
        colorClass: resolveOptionColorClass(opt?.color, label),
      },
    ];
  }
  if (p.type === 'multi_select') {
    const opts = parsePropertyConfig(p.config_json).options;
    const arr = Array.isArray(val) ? val : [val];
    return arr
      .filter((x) => x != null && String(x).trim() !== '')
      .map((x) => {
        const opt = resolveOption(opts, x);
        const label = opt?.label ?? String(x);
        return {
          label,
          colorClass: resolveOptionColorClass(opt?.color, label),
        };
      });
  }
  if (p.type === 'checkbox') {
    return val ? [{ label: p.name, colorClass: OPTION_COLOR_CLASSES.green }] : [];
  }
  return [{ label: String(val), colorClass: OPTION_COLOR_CLASSES.slate }];
}

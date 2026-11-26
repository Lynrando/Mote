import type { FolderTreeIndex } from '../core/folderTree';
import { compareHlc } from '../core/hlc';
import { parseMultiSelectMap } from './merge';
import type {
  FilterCondition,
  NotePropertyValueRecord,
  NoteRecord,
  PropertyDefinitionRecord,
  PropertyType,
  ScalarValueEnvelope,
  ViewFilter,
  ViewSort,
} from './types';

export interface CoercedPropertyValue {
  value: string | number | boolean | string[] | null;
  coerced: boolean;
  invalidRaw?: string;
}

export function encodeScalarValue(
  type: Exclude<PropertyType, 'multi_select'>,
  value: string | number | boolean | null,
): string {
  const env: ScalarValueEnvelope = { t: type, v: value };
  return JSON.stringify(env);
}

function unwrapRawScalar(valueJson: string): unknown {
  if (!valueJson) return null;
  try {
    const parsed = JSON.parse(valueJson) as unknown;
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed) && 'v' in parsed && 't' in parsed) {
      return (parsed as { v: unknown }).v;
    }
    return parsed;
  } catch {
    return valueJson;
  }
}

export function extractActiveMultiSelectIds(valueJson: string): string[] {
  const map = parseMultiSelectMap(valueJson);
  return Object.entries(map)
    .filter(([, elem]) => elem.present)
    .sort((a, b) => {
      const h = compareHlc(a[1].hlc, b[1].hlc);
      if (h !== 0) return h;
      return a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0;
    })
    .map(([id]) => id);
}

/**
 * Tolerant Read Coercion (Schema Evolution):
 * Never throws or discards data when a property's schema type was changed concurrently on another device.
 */
export function coercePropertyValue(
  record: NotePropertyValueRecord | undefined,
  targetType: PropertyType,
): CoercedPropertyValue {
  if (!record || record.deleted_at !== null) {
    return {
      value: targetType === 'multi_select' ? [] : null,
      coerced: false,
    };
  }

  const sameType = record.value_type === targetType;

  if (record.value_type === 'multi_select') {
    const activeIds = extractActiveMultiSelectIds(record.value_json);
    if (targetType === 'multi_select') {
      return { value: activeIds, coerced: false };
    }
    if (targetType === 'select') {
      return { value: activeIds[0] ?? null, coerced: true };
    }
    if (targetType === 'text' || targetType === 'url' || targetType === 'date') {
      return { value: activeIds.join(', '), coerced: true };
    }
    if (targetType === 'checkbox') {
      return { value: activeIds.length > 0, coerced: true };
    }
    return {
      value: null,
      coerced: true,
      invalidRaw: activeIds.join(', '),
    };
  }

  const raw = unwrapRawScalar(record.value_json);
  if (raw === null || raw === undefined) {
    return {
      value: targetType === 'multi_select' ? [] : null,
      coerced: !sameType,
    };
  }

  switch (targetType) {
    case 'multi_select': {
      if (Array.isArray(raw)) {
        return { value: raw.map(String), coerced: true };
      }
      const s = String(raw).trim();
      return { value: s ? [s] : [], coerced: true };
    }
    case 'number': {
      if (typeof raw === 'number' && Number.isFinite(raw)) {
        return { value: raw, coerced: !sameType };
      }
      if (typeof raw === 'boolean') {
        return { value: raw ? 1 : 0, coerced: true };
      }
      const str = String(raw).trim();
      if (str === '') return { value: null, coerced: !sameType };
      const parsed = Number(str);
      if (Number.isFinite(parsed)) {
        return { value: parsed, coerced: true };
      }
      return { value: null, coerced: true, invalidRaw: str };
    }
    case 'checkbox': {
      if (typeof raw === 'boolean') {
        return { value: raw, coerced: !sameType };
      }
      if (typeof raw === 'number') {
        return { value: raw !== 0, coerced: true };
      }
      const lower = String(raw).trim().toLowerCase();
      if (lower === 'true' || lower === '1' || lower === 'yes') {
        return { value: true, coerced: true };
      }
      if (lower === 'false' || lower === '0' || lower === 'no' || lower === '') {
        return { value: false, coerced: true };
      }
      return { value: Boolean(raw), coerced: true };
    }
    case 'select':
    case 'text':
    case 'url':
    case 'date': {
      return { value: String(raw), coerced: !sameType };
    }
  }
}

export interface FilterSortContext {
  notes: readonly NoteRecord[];
  propertyDefinitions: readonly PropertyDefinitionRecord[];
  propertyValues: readonly NotePropertyValueRecord[];
  folderTree: FolderTreeIndex;
}

function isEmptyVal(val: unknown): boolean {
  if (val === null || val === undefined) return true;
  if (typeof val === 'string') return val.trim() === '';
  if (Array.isArray(val)) return val.length === 0;
  return false;
}

function getNoteFieldValue(
  note: NoteRecord,
  field: string,
  defById: Map<string, PropertyDefinitionRecord>,
  valMap: Map<string, Map<string, NotePropertyValueRecord>>,
): unknown {
  switch (field) {
    case 'title':
      return note.title;
    case 'pinned':
      return note.pinned === 1;
    case 'created_at':
      return note.created_at;
    case 'updated_hlc':
      return note.updated_hlc;
    default: {
      const def = defById.get(field);
      const valRec = valMap.get(note.id)?.get(field);
      if (!valRec) {
        return def?.type === 'multi_select' ? [] : null;
      }
      const targetType = def?.type ?? valRec.value_type;
      return coercePropertyValue(valRec, targetType).value;
    }
  }
}

function matchesCondition(actual: unknown, cond: FilterCondition): boolean {
  const expected = cond.value;

  switch (cond.op) {
    case 'is_empty':
      return isEmptyVal(actual);
    case 'is_not_empty':
      return !isEmptyVal(actual);
    case 'eq': {
      if (Array.isArray(actual)) {
        return expected !== undefined && actual.includes(String(expected));
      }
      if (typeof actual === 'number' && typeof expected === 'string' && expected.trim() !== '') {
        return actual === Number(expected);
      }
      return actual === expected;
    }
    case 'neq': {
      if (Array.isArray(actual)) {
        return expected === undefined || !actual.includes(String(expected));
      }
      return actual !== expected;
    }
    case 'contains': {
      if (Array.isArray(actual)) {
        return expected !== undefined && actual.includes(String(expected));
      }
      if (actual === null || actual === undefined) return false;
      return String(actual).toLowerCase().includes(String(expected ?? '').toLowerCase());
    }
    case 'not_contains': {
      if (Array.isArray(actual)) {
        return expected === undefined || !actual.includes(String(expected));
      }
      if (actual === null || actual === undefined) return true;
      return !String(actual).toLowerCase().includes(String(expected ?? '').toLowerCase());
    }
    case 'has_any': {
      const actualArr = Array.isArray(actual) ? actual.map(String) : actual != null ? [String(actual)] : [];
      const expectedArr = Array.isArray(expected) ? expected.map(String) : expected != null ? [String(expected)] : [];
      if (expectedArr.length === 0) return true;
      const set = new Set(actualArr);
      return expectedArr.some((id) => set.has(id));
    }
    case 'has_all': {
      const actualArr = Array.isArray(actual) ? actual.map(String) : actual != null ? [String(actual)] : [];
      const expectedArr = Array.isArray(expected) ? expected.map(String) : expected != null ? [String(expected)] : [];
      const set = new Set(actualArr);
      return expectedArr.every((id) => set.has(id));
    }
    case 'gt':
    case 'gte':
    case 'lt':
    case 'lte': {
      if (actual === null || actual === undefined || expected === null || expected === undefined) {
        return false;
      }
      let cmp: number;
      if (typeof actual === 'number' && typeof expected === 'number') {
        cmp = actual - expected;
      } else {
        const sa = String(actual);
        const sb = String(expected);
        cmp = sa < sb ? -1 : sa > sb ? 1 : 0;
      }
      if (cond.op === 'gt') return cmp > 0;
      if (cond.op === 'gte') return cmp >= 0;
      if (cond.op === 'lt') return cmp < 0;
      return cmp <= 0;
    }
  }
}

function compareSortValues(a: unknown, b: unknown): number {
  const aEmpty = isEmptyVal(a);
  const bEmpty = isEmptyVal(b);
  if (aEmpty && bEmpty) return 0;
  if (aEmpty) return 1; // Empty values sort last
  if (bEmpty) return -1;

  if (typeof a === 'number' && typeof b === 'number') {
    return a - b;
  }
  if (typeof a === 'boolean' && typeof b === 'boolean') {
    return (a ? 1 : 0) - (b ? 1 : 0);
  }
  const sa = Array.isArray(a) ? a.join(',') : String(a);
  const sb = Array.isArray(b) ? b.join(',') : String(b);
  return sa.localeCompare(sb, 'zh-CN');
}

/**
 * Evaluates a view's scope, single-layer AND filter conditions, and sort clauses locally in memory.
 */
export function filterAndSortNotes(
  ctx: FilterSortContext,
  filter: ViewFilter = {},
  sorts: readonly ViewSort[] = [],
): NoteRecord[] {
  const defById = new Map<string, PropertyDefinitionRecord>();
  for (const def of ctx.propertyDefinitions) {
    defById.set(def.id, def);
  }

  const valMap = new Map<string, Map<string, NotePropertyValueRecord>>();
  for (const v of ctx.propertyValues) {
    if (v.deleted_at !== null) continue;
    let perNote = valMap.get(v.note_id);
    if (!perNote) {
      perNote = new Map();
      valMap.set(v.note_id, perNote);
    }
    perNote.set(v.property_id, v);
  }

  const scope = filter.scope ?? { kind: 'all' };
  const folderSubtree =
    scope.kind === 'folder' && scope.id && scope.include_subfolders
      ? ctx.folderTree.subtreeIds(scope.id)
      : null;

  const matched: NoteRecord[] = [];
  for (const note of ctx.notes) {
    // Scope filtering
    if (scope.kind === 'trash') {
      if (note.deleted_at === null) continue;
    } else {
      if (note.deleted_at !== null) continue;
      if (scope.kind === 'pinned' && note.pinned !== 1) continue;
      if (scope.kind === 'database') {
        if (!scope.id || note.database_id !== scope.id) continue;
      } else if (scope.kind === 'inbox') {
        if (note.database_id !== null) continue;
        if (ctx.folderTree.resolveNoteFolder(note) !== null) continue;
      } else if (scope.kind === 'folder') {
        if (note.database_id !== null) continue;
        const effFolder = ctx.folderTree.resolveNoteFolder(note);
        if (!scope.id || effFolder === null) continue;
        if (folderSubtree) {
          if (!folderSubtree.has(effFolder)) continue;
        } else if (effFolder !== scope.id) {
          continue;
        }
      }
    }

    // Single-layer AND conditions
    let ok = true;
    for (const cond of filter.conditions ?? []) {
      const actual = getNoteFieldValue(note, cond.field, defById, valMap);
      if (!matchesCondition(actual, cond)) {
        ok = false;
        break;
      }
    }
    if (ok) {
      matched.push(note);
    }
  }

  const effectiveSorts: readonly ViewSort[] =
    sorts.length > 0 ? sorts : [{ field: 'updated_hlc', direction: 'desc' }];

  matched.sort((a, b) => {
    for (const s of effectiveSorts) {
      let cmp: number;
      if (s.field === 'updated_hlc') {
        cmp = compareHlc(a.updated_hlc, b.updated_hlc);
      } else {
        const va = getNoteFieldValue(a, s.field, defById, valMap);
        const vb = getNoteFieldValue(b, s.field, defById, valMap);
        cmp = compareSortValues(va, vb);
      }
      if (cmp !== 0) {
        return s.direction === 'desc' ? -cmp : cmp;
      }
    }
    const hlcFallback = compareHlc(b.updated_hlc, a.updated_hlc);
    if (hlcFallback !== 0) return hlcFallback;
    return b.id < a.id ? -1 : b.id > a.id ? 1 : 0;
  });

  return matched;
}

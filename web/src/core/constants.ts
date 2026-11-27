/**
 * Reserved deterministic UUID for the built-in global Tags property.
 */
export const SYS_PROP_TAGS_ID = '00000000-0000-7000-8000-000000000001';

/**
 * Reserved deterministic UUID for the single optional Database.
 */
export const SYS_DEFAULT_DATABASE_ID = '00000000-0000-7000-8000-000000000002';

export const SYS_PROP_TAGS_NAME = 'Tags';
export const SYS_DEFAULT_DATABASE_NAME = '数据表';

export function normalizeTagLabel(label: string): string {
  return label.trim().toLowerCase();
}

export function randomId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `id-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

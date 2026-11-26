import { uuidv5 } from './ids';

/**
 * Reserved deterministic UUID for the built-in global Tags property.
 * Guarantees two offline devices never create duplicate Tags columns on first merge.
 */
export const SYS_PROP_TAGS_ID = '00000000-0000-7000-8000-000000000001';

/**
 * Reserved deterministic UUID for the single optional Database in MVP.
 * Guarantees two offline devices enabling Database independently merge cleanly into one table.
 */
export const SYS_DEFAULT_DATABASE_ID = '00000000-0000-7000-8000-000000000002';

export const SYS_PROP_TAGS_NAME = 'Tags';
export const SYS_DEFAULT_DATABASE_NAME = '数据表';
export const PROTOCOL_VERSION = 1;
export const TOMBSTONE_GRACE_DAYS = 30;
export const DEFAULT_MAX_BLOB_BYTES = 50 * 1024 * 1024;

/**
 * Normalizes a global tag label for deterministic option ID generation.
 * Matches backend contract: trim surrounding whitespace and lowercase.
 */
export function normalizeTagLabel(label: string): string {
  return label.trim().toLowerCase();
}

/**
 * Computes deterministic UUIDv5(SYS_PROP_TAGS_ID, normalizeTagLabel(label))
 * so identical tags created offline on separate devices automatically converge.
 */
export function tagOptionId(label: string): string {
  const normalized = normalizeTagLabel(label);
  if (!normalized) {
    throw new Error('Tag label cannot be empty');
  }
  return uuidv5(SYS_PROP_TAGS_ID, normalized);
}

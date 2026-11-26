import { generateKeyBetween, generateNKeysBetween } from 'fractional-indexing';

/**
 * Lexicographic ASCII comparison for fractional-indexing keys (with ID tie-breaker).
 * Do NOT use localeCompare because fractional-indexing depends on ASCII code-point order.
 */
export function compareOrderStrings(a: string, b: string): number {
  if (a === b) return 0;
  return a < b ? -1 : 1;
}

export function compareBySortOrder<T extends { sort_order: string; id: string }>(a: T, b: T): number {
  const ord = compareOrderStrings(a.sort_order, b.sort_order);
  if (ord !== 0) return ord;
  return compareOrderStrings(a.id, b.id);
}

/**
 * Generates a fractional-indexing key strictly between `before` and `after`.
 * Handles duplicate-order collision fallback cleanly if two offline siblings share the same key.
 */
export function orderBetween(before: string | null | undefined, after: string | null | undefined): string {
  const a = before ?? null;
  const b = after ?? null;
  if (a !== null && b !== null && a >= b) {
    // Graceful fallback when offline siblings have identical sort_order keys
    return generateKeyBetween(a, null);
  }
  return generateKeyBetween(a, b);
}

export function orderAtEnd(existingOrders: readonly string[]): string {
  if (existingOrders.length === 0) {
    return generateKeyBetween(null, null);
  }
  let maxKey = existingOrders[0]!;
  for (let i = 1; i < existingOrders.length; i++) {
    const k = existingOrders[i]!;
    if (k > maxKey) maxKey = k;
  }
  return generateKeyBetween(maxKey, null);
}

export function orderAtStart(existingOrders: readonly string[]): string {
  if (existingOrders.length === 0) {
    return generateKeyBetween(null, null);
  }
  let minKey = existingOrders[0]!;
  for (let i = 1; i < existingOrders.length; i++) {
    const k = existingOrders[i]!;
    if (k < minKey) minKey = k;
  }
  return generateKeyBetween(null, minKey);
}

export function generateOrders(count: number, before?: string | null, after?: string | null): string[] {
  return generateNKeysBetween(before ?? null, after ?? null, count);
}

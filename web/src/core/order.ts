const DIGITS = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz';
const BASE = DIGITS.length;

/**
 * ASCII lexicographic comparison for sort_order strings (with ID tie-breaker).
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

function charIndex(str: string, idx: number, fallback: number): number {
  if (idx >= str.length) return fallback;
  const pos = DIGITS.indexOf(str[idx]!);
  return pos >= 0 ? pos : fallback;
}

/**
 * Pure zero-dependency lexicographic midpoint key generator strictly between `before` and `after`.
 */
export function orderBetween(
  before: string | null | undefined,
  after: string | null | undefined,
): string {
  const a = before ?? '';
  const b = after ?? '';

  if (!a && !b) return 'a0';
  if (a && !b) {
    // Append midpoint after `a`
    const last = a[a.length - 1]!;
    const idx = DIGITS.indexOf(last);
    if (idx >= 0 && idx < BASE - 2) {
      return a.slice(0, -1) + DIGITS[idx + 1]!;
    }
    return `${a}V`;
  }
  if (!a && b) {
    // Prefix smaller than `b`
    let i = 0;
    while (i < b.length && b[i] === DIGITS[0]) {
      i += 1;
    }
    if (i < b.length) {
      const bi = charIndex(b, i, BASE - 1);
      if (bi > 1) {
        return b.slice(0, i) + DIGITS[Math.floor(bi / 2)]!;
      }
      return `${b.slice(0, i)}0V`;
    }
    return `${b.slice(0, -1)}0V`;
  }

  if (a >= b) {
    return `${a}V`;
  }

  let prefix = '';
  const maxLen = Math.max(a.length, b.length) + 1;
  for (let i = 0; i < maxLen; i += 1) {
    const ai = charIndex(a, i, 0);
    const bi = charIndex(b, i, BASE - 1);
    if (ai === bi) {
      prefix += DIGITS[ai]!;
      continue;
    }
    if (bi - ai > 1) {
      return prefix + DIGITS[Math.floor((ai + bi) / 2)]!;
    }
    prefix += DIGITS[ai]!;
    // Find first position after i where a has room below BASE - 1
    let j = i + 1;
    while (j < a.length && charIndex(a, j, 0) === BASE - 1) {
      prefix += DIGITS[BASE - 1]!;
      j += 1;
    }
    const nextAi = charIndex(a, j, 0);
    return prefix + DIGITS[Math.floor((nextAi + BASE) / 2)]!;
  }

  return `${a}V`;
}

export function orderAtEnd(existingOrders: readonly string[]): string {
  if (existingOrders.length === 0) return 'a0';
  let maxKey = existingOrders[0]!;
  for (let i = 1; i < existingOrders.length; i += 1) {
    const k = existingOrders[i]!;
    if (k > maxKey) maxKey = k;
  }
  return orderBetween(maxKey, null);
}

export function orderAtStart(existingOrders: readonly string[]): string {
  if (existingOrders.length === 0) return 'a0';
  let minKey = existingOrders[0]!;
  for (let i = 1; i < existingOrders.length; i += 1) {
    const k = existingOrders[i]!;
    if (k < minKey) minKey = k;
  }
  return orderBetween(null, minKey);
}

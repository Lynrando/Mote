import { describe, expect, it } from 'vitest';
import {
  HybridLogicalClock,
  ResolveFolderTree,
  SYS_DEFAULT_DATABASE_ID,
  SYS_PROP_TAGS_ID,
  compareHlc,
  formatHlc,
  generateUUIDv7,
  isValidHlc,
  maxHlcPlusOne,
  normalizeTagLabel,
  orderAtEnd,
  orderAtStart,
  orderBetween,
  parseHlc,
  sha256Hex,
  sha256HexSync,
  tagOptionId,
  uuidv5,
  type FolderNodeInput,
} from './index';

describe('core/ids & constants', () => {
  it('generates valid, monotonically ordered UUIDv7 strings', () => {
    const fixedNow = 1764201600000;
    const ids = Array.from({ length: 20 }, () => generateUUIDv7(fixedNow));
    const uuidV7Regex = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
    for (let i = 0; i < ids.length; i++) {
      expect(ids[i]).toMatch(uuidV7Regex);
      if (i > 0) {
        expect(ids[i]! > ids[i - 1]!).toBe(true);
      }
    }
  });

  it('implements RFC 4122 / 9562 UUIDv5 accurately (standard test vectors)', () => {
    const DNS_NAMESPACE = '6ba7b810-9dad-11d1-80b4-00c04fd430c8';
    expect(uuidv5(DNS_NAMESPACE, 'python.org')).toBe('886313e1-3b8a-5372-9b90-0c9aee199e5d');
    expect(uuidv5(DNS_NAMESPACE, 'www.example.com')).toBe('2ed6657d-e927-568b-95e1-2665a8aea6a2');
  });

  it('deduplicates global tag option IDs deterministically via UUIDv5(SYS_PROP_TAGS_ID, normalize(label))', () => {
    expect(SYS_PROP_TAGS_ID).toBe('00000000-0000-7000-8000-000000000001');
    expect(SYS_DEFAULT_DATABASE_ID).toBe('00000000-0000-7000-8000-000000000002');
    expect(normalizeTagLabel('  Work  ')).toBe('work');
    expect(normalizeTagLabel('  工作 ')).toBe('工作');

    const a = tagOptionId('  Work ');
    const b = tagOptionId('work');
    const c = tagOptionId('WORK');
    expect(a).toBe(b);
    expect(b).toBe(c);
    expect(a).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);

    expect(tagOptionId('工作')).toBe(tagOptionId('  工作  '));
    expect(tagOptionId('工作')).not.toBe(tagOptionId('生活'));
  });

  it('computes identical SHA-256 hex via WebCrypto and pure-TS fallback', async () => {
    const data = new TextEncoder().encode('abc');
    const expected = 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad';
    expect(sha256HexSync(data)).toBe(expected);
    expect(await sha256Hex(data)).toBe(expected);
  });
});

describe('core/hlc', () => {
  it('formats HLC strictly as <13-digit ms>-<4-hex counter>-<8-hex device prefix>', () => {
    let now = 1764201600000;
    const clock = new HybridLogicalClock('019a3f2c-dead-7bee-8000-112233445566', null, () => now);

    const h1 = clock.tick();
    const h2 = clock.tick();
    expect(h1).toBe('1764201600000-0000-019a3f2c');
    expect(h2).toBe('1764201600000-0001-019a3f2c');
    expect(isValidHlc(h1)).toBe(true);
    expect(compareHlc(h1, h2)).toBeLessThan(0);

    now += 5;
    const h3 = clock.tick();
    expect(h3).toBe('1764201600005-0000-019a3f2c');
    expect(compareHlc(h2, h3)).toBeLessThan(0);
  });

  it('advances clock past skewed remote HLC on receive() and handles 0xffff overflow', () => {
    const localNow = 1764201600000;
    const clock = new HybridLogicalClock('019a3f2c-0000-7000-8000-000000000001', null, () => localNow);
    clock.tick();

    const futureRemote = formatHlc(1764201609999, 0x000a, 'ffffffff');
    const afterReceive = clock.receive(futureRemote);
    expect(compareHlc(afterReceive, futureRemote)).toBeGreaterThan(0);
    expect(parseHlc(afterReceive)).toEqual({
      ms: 1764201609999,
      counter: 0x000b,
      node: '019a3f2c',
    });

    // Overflow counter 0xffff -> ms+1, counter 0
    const overflowRemote = formatHlc(1764201610000, 0xffff, 'ffffffff');
    const afterOverflow = clock.receive(overflowRemote);
    expect(afterOverflow).toBe('1764201610001-0000-019a3f2c');
    expect(compareHlc(afterOverflow, overflowRemote)).toBeGreaterThan(0);
  });

  it('computes maxHlcPlusOne strictly greater than both operands', () => {
    const a = '1764201600000-0005-ffffffff';
    const b = '1764201600000-0003-019a3f2c';
    const next = maxHlcPlusOne(a, b, '00000001');
    expect(next).toBe('1764201600000-0006-00000001');
    expect(compareHlc(next, a)).toBeGreaterThan(0);
    expect(compareHlc(next, b)).toBeGreaterThan(0);

    const overflow = maxHlcPlusOne('1764201600000-ffff-ffffffff', '', '019a3f2c');
    expect(overflow).toBe('1764201600001-0000-019a3f2c');
  });
});

describe('core/order', () => {
  it('generates sorted fractional-indexing keys across start, middle, end, and collisions', () => {
    const k1 = orderAtEnd([]);
    const k2 = orderAtEnd([k1]);
    const kMid = orderBetween(k1, k2);
    const k0 = orderAtStart([k1, k2]);
    expect(k0 < k1 && k1 < kMid && kMid < k2).toBe(true);

    // Duplicate collision fallback does not throw
    const dup = orderBetween('a0', 'a0');
    expect(dup > 'a0').toBe(true);
  });
});

describe('core/folderTree (two-stage ResolveFolderTree)', () => {
  const mkFolder = (
    id: string,
    parent_id: string | null,
    parent_hlc: string,
    opts?: { sort_order?: string; deleted_at?: number | null },
  ): FolderNodeInput => ({
    id,
    parent_id,
    parent_hlc,
    sort_order: opts?.sort_order ?? 'a0',
    deleted_at: opts?.deleted_at ?? null,
  });

  it('builds normal nested hierarchy, descendants, ancestors, and note resolution', () => {
    const folders: FolderNodeInput[] = [
      mkFolder('root-b', null, '1000000000001-0000-00000001', { sort_order: 'a1' }),
      mkFolder('root-a', null, '1000000000001-0000-00000001', { sort_order: 'a0' }),
      mkFolder('child-1', 'root-a', '1000000000002-0000-00000001', { sort_order: 'a0' }),
      mkFolder('grand-1', 'child-1', '1000000000003-0000-00000001', { sort_order: 'a0' }),
    ];

    const tree = ResolveFolderTree(folders);
    expect(tree.detachedCycles).toEqual([]);
    expect(tree.childrenMap.get(null)).toEqual(['root-a', 'root-b']);
    expect(tree.childrenMap.get('root-a')).toEqual(['child-1']);
    expect(tree.descendantIds('root-a')).toEqual(new Set(['child-1', 'grand-1']));
    expect(tree.subtreeIds('root-a')).toEqual(new Set(['root-a', 'child-1', 'grand-1']));
    expect(tree.ancestorIds('grand-1')).toEqual(['root-a', 'child-1']);
    expect(tree.resolveNoteFolder({ folder_id: 'grand-1', database_id: null })).toBe('grand-1');
    expect(tree.resolveNoteFolder({ folder_id: null, database_id: null })).toBeNull();
    expect(tree.resolveNoteFolder({ folder_id: null, database_id: SYS_DEFAULT_DATABASE_ID })).toBeNull();
  });

  it('detaches oldest move edge arg min(parent_hlc, id) deterministically regardless of input order and self-heals', () => {
    const fA = mkFolder('A', 'B', '1764201600010-0000-00000001');
    const fB = mkFolder('B', 'C', '1764201600020-0000-00000001');
    const fC = mkFolder('C', 'A', '1764201600030-0000-00000001');

    // Test multiple permutations for strict arrival-order invariance
    const permutations = [
      [fA, fB, fC],
      [fB, fC, fA],
      [fC, fA, fB],
      [fC, fB, fA],
    ];
    for (const perm of permutations) {
      const tree = ResolveFolderTree(perm);
      expect(tree.detachedCycles).toEqual(['A']);
      expect(tree.effectiveParentMap.get('A')).toBeNull();
      expect(tree.effectiveParentMap.get('C')).toBe('A');
      expect(tree.effectiveParentMap.get('B')).toBe('C');
    }

    // Natural self-healing when late edge C -> D(40) arrives (#27 proof)
    const fD = mkFolder('D', null, '1764201600005-0000-00000001');
    const fC_healed = mkFolder('C', 'D', '1764201600040-0000-00000001');
    const healedTree = ResolveFolderTree([fA, fB, fC_healed, fD]);
    expect(healedTree.detachedCycles).toEqual([]);
    expect(healedTree.effectiveParentMap.get('D')).toBeNull();
    expect(healedTree.effectiveParentMap.get('C')).toBe('D');
    expect(healedTree.effectiveParentMap.get('B')).toBe('C');
    expect(healedTree.effectiveParentMap.get('A')).toBe('B');
  });

  it('handles multiple disjoint cycles and tie-breaks equal parent_hlc by lexicographic id', () => {
    const sameHlc = '1764201600050-0000-00000001';
    const folders: FolderNodeInput[] = [
      // Cycle 1: equal HLC, id 'f1' < 'f2' => detach 'f1'
      mkFolder('f2', 'f1', sameHlc),
      mkFolder('f1', 'f2', sameHlc),
      // Cycle 2: self-loop on 'self'
      mkFolder('self', 'self', '1764201600099-0000-00000001'),
      // Cycle 3: x -> y -> x, y older => detach 'y'
      mkFolder('x', 'y', '1764201600080-0000-00000001'),
      mkFolder('y', 'x', '1764201600070-0000-00000001'),
    ];

    const tree = ResolveFolderTree(folders);
    expect(tree.detachedCycles).toEqual(['f1', 'self', 'y']);
    expect(tree.effectiveParentMap.get('f1')).toBeNull();
    expect(tree.effectiveParentMap.get('f2')).toBe('f1');
    expect(tree.effectiveParentMap.get('self')).toBeNull();
    expect(tree.effectiveParentMap.get('y')).toBeNull();
    expect(tree.effectiveParentMap.get('x')).toBe('y');
  });

  it('Stage 1 breaks cycles among SOFT-DELETED folders before Stage 2 resolves nearest live ancestor (no infinite loop)', () => {
    const folders: FolderNodeInput[] = [
      // Soft-deleted 2-cycle D1 <-> D2
      mkFolder('D1', 'D2', '1764201600010-0000-00000001', { deleted_at: 1764201699000 }),
      mkFolder('D2', 'D1', '1764201600020-0000-00000001', { deleted_at: 1764201699000 }),
      // Live child folder pointing into the deleted cycle
      mkFolder('LiveChild', 'D1', '1764201600030-0000-00000001', { deleted_at: null }),
    ];

    const tree = ResolveFolderTree(folders);
    expect(tree.detachedCycles).toEqual(['D1']);
    expect(tree.effectiveParentMap.has('D1')).toBe(false);
    expect(tree.effectiveParentMap.has('D2')).toBe(false);
    expect(tree.effectiveParentMap.get('LiveChild')).toBeNull();
    expect(tree.resolveNoteFolder({ folder_id: 'D1', database_id: null })).toBeNull();
    expect(tree.resolveNoteFolder({ folder_id: 'D2', database_id: null })).toBeNull();
  });

  it('resolves nearest live ancestor when middle folder is soft-deleted and falls back to Inbox when top-level is deleted', () => {
    const folders: FolderNodeInput[] = [
      mkFolder('root', null, '1764201600001-0000-00000001', { deleted_at: null }),
      mkFolder('mid-deleted', 'root', '1764201600002-0000-00000001', { deleted_at: 1764201700000 }),
      mkFolder('leaf-live', 'mid-deleted', '1764201600003-0000-00000001', { deleted_at: null }),
      mkFolder('top-deleted', null, '1764201600004-0000-00000001', { deleted_at: 1764201700000 }),
      mkFolder('orphan-live', 'top-deleted', '1764201600005-0000-00000001', { deleted_at: null }),
    ];

    const tree = ResolveFolderTree(folders);
    expect(tree.effectiveParentMap.get('leaf-live')).toBe('root');
    expect(tree.resolveNoteFolder({ folder_id: 'mid-deleted', database_id: null })).toBe('root');
    expect(tree.effectiveParentMap.get('orphan-live')).toBeNull();
    expect(tree.resolveNoteFolder({ folder_id: 'top-deleted', database_id: null })).toBeNull();
  });
});

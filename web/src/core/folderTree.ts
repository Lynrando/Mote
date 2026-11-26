import { compareHlc } from './hlc';
import { compareBySortOrder } from './order';

export interface FolderNodeInput {
  id: string;
  parent_id: string | null;
  parent_hlc: string;
  sort_order: string;
  deleted_at: number | null;
}

export interface NotePlacementInput {
  folder_id: string | null;
  database_id?: string | null;
}

export interface FolderTreeIndex {
  /** Acyclic parent over ALL non-purged folders (Stage 1 output). */
  acyclicParentMap: ReadonlyMap<string, string | null>;
  /** Effective live parent for each LIVE folder (Stage 2 output; null = root). */
  effectiveParentMap: ReadonlyMap<string, string | null>;
  /** Ordered live child folder IDs per effective parent (key null = root folders). */
  childrenMap: ReadonlyMap<string | null, readonly string[]>;
  /** Folder IDs whose outgoing edge was logically detached to break a cycle (Stage 1). */
  detachedCycles: readonly string[];
  /** Returns all strict descendant live folder IDs of `folderId`. */
  descendantIds(folderId: string): Set<string>;
  /** Returns `folderId` plus all its live descendant folder IDs. */
  subtreeIds(folderId: string): Set<string>;
  /** Returns ordered ancestor live folder IDs from root down to parent of `folderId`. */
  ancestorIds(folderId: string): string[];
  /** Resolves the effective live folder ID for a note (null = Inbox or database note). */
  resolveNoteFolder(note: NotePlacementInput): string | null;
}

function compareCycleVictim(a: FolderNodeInput, b: FolderNodeInput): number {
  const h = compareHlc(a.parent_hlc, b.parent_hlc);
  if (h !== 0) return h;
  if (a.id === b.id) return 0;
  return a.id < b.id ? -1 : 1;
}

/**
 * Deterministic two-stage pure function `ResolveFolderTree(allNonPurgedFolders)`.
 * Must produce bit-identical results with Go backend `ResolveFolderTree`.
 *
 * Stage 1 (Full-graph cycle breaking):
 *   Constructs the functional graph over ALL non-purged folders (both live and soft-deleted).
 *   Because every node has out-degree <= 1, cycles are strictly vertex-disjoint.
 *   For every cycle C, logically detaches the oldest move edge: arg min_{v in C}(v.parent_hlc, v.id)
 *   by setting acyclicParent(v*) = null.
 *   Including soft-deleted folders in Stage 1 prevents infinite loops when deleted folders form a cycle
 *   and a live folder or note still points into that cycle.
 *
 * Stage 2 (Nearest live ancestor resolution):
 *   On the Stage 1 acyclic forest, resolves for each live folder and note the nearest ancestor
 *   with `deleted_at == null` (or `null` for root / Inbox if none exists).
 */
export function ResolveFolderTree(allNonPurgedFolders: readonly FolderNodeInput[]): FolderTreeIndex {
  const byId = new Map<string, FolderNodeInput>();
  for (const folder of allNonPurgedFolders) {
    byId.set(folder.id, folder);
  }

  // Stage 1: Functional graph cycle detection & deterministic detachment
  const acyclicParent = new Map<string, string | null>();
  const detachedSet = new Set<string>();

  for (const folder of allNonPurgedFolders) {
    if (folder.parent_id === null) {
      acyclicParent.set(folder.id, null);
    } else if (folder.parent_id === folder.id) {
      // Self-loop is a 1-node cycle
      acyclicParent.set(folder.id, null);
      detachedSet.add(folder.id);
    } else if (!byId.has(folder.parent_id)) {
      // Dangling/not-yet-arrived parent falls back to root
      acyclicParent.set(folder.id, null);
    } else {
      acyclicParent.set(folder.id, folder.parent_id);
    }
  }

  // 0 = unvisited, 1 = on current path, 2 = fully resolved
  const visitState = new Map<string, 0 | 1 | 2>();

  for (const folder of allNonPurgedFolders) {
    if (visitState.get(folder.id) === 2) continue;

    const path: string[] = [];
    const pathIndex = new Map<string, number>();
    let curr: string | null = folder.id;

    while (curr !== null && byId.has(curr)) {
      const state = visitState.get(curr) ?? 0;
      if (state === 2) {
        break;
      }
      if (state === 1) {
        // Cycle detected from pathIndex.get(curr) to end of path
        const startIdx = pathIndex.get(curr)!;
        let victim = byId.get(path[startIdx]!)!;
        for (let i = startIdx + 1; i < path.length; i++) {
          const candidate = byId.get(path[i]!)!;
          if (compareCycleVictim(candidate, victim) < 0) {
            victim = candidate;
          }
        }
        acyclicParent.set(victim.id, null);
        detachedSet.add(victim.id);
        break;
      }

      visitState.set(curr, 1);
      pathIndex.set(curr, path.length);
      path.push(curr);
      curr = acyclicParent.get(curr) ?? null;
    }

    for (const id of path) {
      visitState.set(id, 2);
    }
  }

  // Stage 2: Nearest live ancestor resolution on the acyclic forest
  const nearestLiveCache = new Map<string, string | null>();

  function nearestLiveAncestor(startId: string | null): string | null {
    if (startId === null) return null;
    const cached = nearestLiveCache.get(startId);
    if (cached !== undefined) return cached;

    const chain: string[] = [];
    let curr: string | null = startId;
    let resolved: string | null = null;

    while (curr !== null) {
      const memo = nearestLiveCache.get(curr);
      if (memo !== undefined) {
        resolved = memo;
        break;
      }
      const node = byId.get(curr);
      if (!node) {
        resolved = null;
        break;
      }
      if (node.deleted_at === null) {
        resolved = node.id;
        break;
      }
      chain.push(curr);
      curr = acyclicParent.get(curr) ?? null;
    }

    for (const id of chain) {
      nearestLiveCache.set(id, resolved);
    }
    if (resolved !== null && !nearestLiveCache.has(resolved)) {
      nearestLiveCache.set(resolved, resolved);
    }
    return resolved;
  }

  const effectiveParentMap = new Map<string, string | null>();
  const rawChildren = new Map<string | null, FolderNodeInput[]>();
  rawChildren.set(null, []);

  for (const folder of allNonPurgedFolders) {
    if (folder.deleted_at !== null) continue;
    const parentInForest = acyclicParent.get(folder.id) ?? null;
    const effParent = nearestLiveAncestor(parentInForest);
    effectiveParentMap.set(folder.id, effParent);

    let siblings = rawChildren.get(effParent);
    if (!siblings) {
      siblings = [];
      rawChildren.set(effParent, siblings);
    }
    siblings.push(folder);
  }

  const childrenMap = new Map<string | null, readonly string[]>();
  for (const [parentId, siblings] of rawChildren.entries()) {
    siblings.sort(compareBySortOrder);
    childrenMap.set(
      parentId,
      siblings.map((f) => f.id),
    );
  }

  const detachedCycles = Array.from(detachedSet).sort();

  function descendantIds(folderId: string): Set<string> {
    const result = new Set<string>();
    const stack: string[] = [...(childrenMap.get(folderId) ?? [])];
    while (stack.length > 0) {
      const id = stack.pop()!;
      if (result.has(id)) continue;
      result.add(id);
      const kids = childrenMap.get(id);
      if (kids) {
        for (const kid of kids) {
          stack.push(kid);
        }
      }
    }
    return result;
  }

  function subtreeIds(folderId: string): Set<string> {
    const result = descendantIds(folderId);
    if (effectiveParentMap.has(folderId)) {
      result.add(folderId);
    }
    return result;
  }

  function ancestorIds(folderId: string): string[] {
    const ancestors: string[] = [];
    let curr = effectiveParentMap.get(folderId) ?? null;
    while (curr !== null) {
      ancestors.push(curr);
      curr = effectiveParentMap.get(curr) ?? null;
    }
    ancestors.reverse();
    return ancestors;
  }

  function resolveNoteFolder(note: NotePlacementInput): string | null {
    if (note.database_id != null || note.folder_id == null) {
      return null;
    }
    return nearestLiveAncestor(note.folder_id);
  }

  return {
    acyclicParentMap: acyclicParent,
    effectiveParentMap,
    childrenMap,
    detachedCycles,
    descendantIds,
    subtreeIds,
    ancestorIds,
    resolveNoteFolder,
  };
}

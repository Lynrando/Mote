import { compareBySortOrder } from './order';

export interface FolderNodeInput {
  id: string;
  parent_id: string | null;
  sort_order: string;
  updated_at?: number;
  deleted_at: number | null;
}

export interface NotePlacementInput {
  folder_id: string | null;
  database_id?: string | null;
}

export interface FolderTreeIndex {
  acyclicParentMap: ReadonlyMap<string, string | null>;
  effectiveParentMap: ReadonlyMap<string, string | null>;
  childrenMap: ReadonlyMap<string | null, readonly string[]>;
  detachedCycles: readonly string[];
  descendantIds(folderId: string): Set<string>;
  subtreeIds(folderId: string): Set<string>;
  ancestorIds(folderId: string): string[];
  resolveNoteFolder(note: NotePlacementInput): string | null;
}

function compareCycleVictim(a: FolderNodeInput, b: FolderNodeInput): number {
  const ta = a.updated_at ?? 0;
  const tb = b.updated_at ?? 0;
  if (ta !== tb) return ta - tb;
  if (a.id === b.id) return 0;
  return a.id < b.id ? -1 : 1;
}

/**
 * Two-stage folder tree resolver:
 * 1) Breaks any accidental cycles deterministically across all folders.
 * 2) Resolves nearest live ancestor when a folder is soft-deleted (non-cascading safety).
 */
export function ResolveFolderTree(allFolders: readonly FolderNodeInput[]): FolderTreeIndex {
  const byId = new Map<string, FolderNodeInput>();
  for (const folder of allFolders) {
    byId.set(folder.id, folder);
  }

  const acyclicParent = new Map<string, string | null>();
  const detachedSet = new Set<string>();

  for (const folder of allFolders) {
    if (folder.parent_id === null) {
      acyclicParent.set(folder.id, null);
    } else if (folder.parent_id === folder.id) {
      acyclicParent.set(folder.id, null);
      detachedSet.add(folder.id);
    } else if (!byId.has(folder.parent_id)) {
      acyclicParent.set(folder.id, null);
    } else {
      acyclicParent.set(folder.id, folder.parent_id);
    }
  }

  const visitState = new Map<string, 0 | 1 | 2>();

  for (const folder of allFolders) {
    if (visitState.get(folder.id) === 2) continue;

    const path: string[] = [];
    const pathIndex = new Map<string, number>();
    let curr: string | null = folder.id;

    while (curr !== null && byId.has(curr)) {
      const state = visitState.get(curr) ?? 0;
      if (state === 2) break;
      if (state === 1) {
        const startIdx = pathIndex.get(curr)!;
        let victim = byId.get(path[startIdx]!)!;
        for (let i = startIdx + 1; i < path.length; i += 1) {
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

  for (const folder of allFolders) {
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
        for (const kid of kids) stack.push(kid);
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

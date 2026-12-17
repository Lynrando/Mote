import type { MoteApiClient } from '../api/client';
import { SYS_FOLDER_SKILLS_ID, type FolderInfo } from '../types/mote';

export type WorkspaceEntityKind = 'note' | 'folder' | 'collection' | 'whiteboard';

/** Collect a folder root plus all transitive descendant folder IDs. */
export function collectSubtreeFolderIds(
  rootId: string,
  folders: readonly FolderInfo[] | undefined | null,
): Set<string> {
  const set = new Set<string>([rootId]);
  if (!folders || folders.length === 0) return set;
  let grew = true;
  while (grew) {
    grew = false;
    for (const f of folders) {
      if (f.parent_id && set.has(f.parent_id) && !set.has(f.id)) {
        set.add(f.id);
        grew = true;
      }
    }
  }
  return set;
}

/** Collect the Skills system folder plus all nested folders underneath it. */
export function computeSkillSubtreeIds(
  folders: readonly FolderInfo[] | undefined | null,
): Set<string> {
  return collectSubtreeFolderIds(SYS_FOLDER_SKILLS_ID, folders);
}

/** Build the ordered ancestor breadcrumb chain (root -> target) for an active folder ID. */
export function buildFolderChain(
  folderId: string | null | undefined,
  folders: readonly FolderInfo[] | undefined | null,
): FolderInfo[] {
  if (!folderId || !folders || folders.length === 0) return [];
  const chain: FolderInfo[] = [];
  let cur: string | null = folderId;
  const seen = new Set<string>();
  while (cur && !seen.has(cur)) {
    seen.add(cur);
    const found = folders.find((f) => f.id === cur && !f.deleted_at);
    if (!found) break;
    chain.unshift(found);
    cur = found.parent_id ?? null;
  }
  return chain;
}

export function renameWorkspaceEntity(
  api: MoteApiClient,
  kind: WorkspaceEntityKind,
  id: string,
  title: string,
): Promise<unknown> {
  if (kind === 'folder') return api.updateFolder(id, { name: title });
  if (kind === 'collection') return api.updateCollection(id, { name: title });
  if (kind === 'whiteboard') return api.updateWhiteboard(id, { title });
  return api.updateNote(id, { title });
}

export function deleteWorkspaceEntity(
  api: MoteApiClient,
  kind: WorkspaceEntityKind,
  id: string,
  permanent = false,
): Promise<unknown> {
  if (kind === 'folder') return api.deleteFolder(id, permanent);
  if (kind === 'collection') return api.deleteCollection(id, permanent);
  if (kind === 'whiteboard') return api.deleteWhiteboard(id, permanent);
  return api.deleteNote(id, permanent);
}

export function restoreWorkspaceEntity(
  api: MoteApiClient,
  kind: WorkspaceEntityKind,
  id: string,
): Promise<unknown> {
  if (kind === 'folder') return api.restoreFolder(id);
  if (kind === 'collection') return api.restoreCollection(id);
  if (kind === 'whiteboard') return api.restoreWhiteboard(id);
  return api.restoreNote(id);
}

export function moveWorkspaceEntityToFolder(
  api: MoteApiClient,
  kind: WorkspaceEntityKind,
  id: string,
  targetFolderId: string | null,
): Promise<unknown> {
  if (kind === 'folder') {
    return api.updateFolder(id, targetFolderId ? { parent_id: targetFolderId } : { clear_parent: true });
  }
  if (kind === 'collection') return api.updateCollection(id, { folder_id: targetFolderId });
  if (kind === 'whiteboard') return api.updateWhiteboard(id, { folder_id: targetFolderId });
  return api.updateNote(id, targetFolderId ? { folder_id: targetFolderId } : { clear_folder: true });
}

export function setWorkspaceEntityHidden(
  api: MoteApiClient,
  kind: WorkspaceEntityKind,
  id: string,
  hidden: boolean,
): Promise<unknown> {
  if (kind === 'folder') return api.updateFolder(id, { hidden });
  if (kind === 'collection') return api.updateCollection(id, { hidden });
  if (kind === 'whiteboard') return api.updateWhiteboard(id, { hidden });
  return api.updateNote(id, { hidden });
}

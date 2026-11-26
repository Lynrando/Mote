export type NavTarget =
  | { kind: 'inbox' }
  | { kind: 'all' }
  | { kind: 'pinned' }
  | { kind: 'folder'; folderId: string }
  | { kind: 'tag'; tagOptionId: string }
  | { kind: 'database'; viewId?: string }
  | { kind: 'trash' };

export const DRAG_MIME_NOTE = 'application/x-mote-note-id';
export const DRAG_MIME_FOLDER = 'application/x-mote-folder-id';

export function navTargetEquals(a: NavTarget, b: NavTarget): boolean {
  if (a.kind !== b.kind) return false;
  if (a.kind === 'folder' && b.kind === 'folder') return a.folderId === b.folderId;
  if (a.kind === 'tag' && b.kind === 'tag') return a.tagOptionId === b.tagOptionId;
  if (a.kind === 'database' && b.kind === 'database') return (a.viewId ?? '') === (b.viewId ?? '');
  return true;
}

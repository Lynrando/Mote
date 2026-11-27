import { useCallback, useEffect, useMemo, useRef } from 'react';
import { SYS_DEFAULT_DATABASE_ID, type NoteDetail } from '../core';
import type { EditorContentChange } from '../editor';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import type { WhiteboardFolderInfo, WhiteboardNoteItem } from '../whiteboard';
import { getNoteDisplayTitle } from './ui/utils';

const NOTE_CARD_SAVE_DEBOUNCE_MS = 600;

export interface UseWhiteboardNoteBridgeOptions {
  workspace: WorkspaceData;
  defaultFolderId?: string | null;
}

export interface WhiteboardNoteBridge {
  noteItems: WhiteboardNoteItem[];
  notesById: Map<string, WhiteboardNoteItem>;
  folders: WhiteboardFolderInfo[];
  folderNotesMap: Map<string, WhiteboardNoteItem[]>;
  fetchNoteDetail: (noteId: string) => Promise<NoteDetail | null>;
  onUpdateNoteContent: (noteId: string, change: EditorContentChange) => void;
  onCreateNoteForAttach: (rawTitle?: string) => Promise<WhiteboardNoteItem | null>;
  flushNoteSaves: () => Promise<void>;
}

/**
 * Connects WhiteboardCanvas with Mote's live notes & folders:
 * - Builds live note items (including tags & folderPath) and folder -> active notes map
 * - Loads full NoteDetail on demand for expanded live cards
 * - Debounces PATCH /api/v1/notes/{id} (600ms) with clean flush on unmount / unload
 * - Creates real Mote notes ready for immediate canvas attachment
 */
export function useWhiteboardNoteBridge({
  workspace,
  defaultFolderId = null,
}: UseWhiteboardNoteBridgeOptions): WhiteboardNoteBridge {
  const { api, refreshWorkspace, markLocalNoteWrite, pushToast } = useMote();

  const defaultFolderIdRef = useRef<string | null>(defaultFolderId);
  defaultFolderIdRef.current = defaultFolderId;
  const folderPathByIdRef = useRef(workspace.folderPathById);
  folderPathByIdRef.current = workspace.folderPathById;

  const noteItems = useMemo<WhiteboardNoteItem[]>(() => {
    return workspace.liveNotes.map((n) => {
      const effFolder = workspace.folderTree.resolveNoteFolder(n);
      const folderPath =
        n.database_id === SYS_DEFAULT_DATABASE_ID
          ? (workspace.defaultDatabase?.name ?? '数据表')
          : effFolder
            ? (workspace.folderPathById.get(effFolder) ?? '')
            : '';
      const resolvedTags = workspace.noteTagsMap.get(n.id);
      const tags =
        resolvedTags && resolvedTags.length > 0
          ? resolvedTags.map((t) => t.label)
          : (n.tags ?? []);
      return {
        id: n.id,
        title: getNoteDisplayTitle(n),
        excerpt: n.excerpt,
        folderPath,
        folderId: effFolder,
        tags,
        updatedAt: n.updated_at,
      };
    });
  }, [
    workspace.liveNotes,
    workspace.folderTree,
    workspace.folderPathById,
    workspace.defaultDatabase,
    workspace.noteTagsMap,
  ]);

  const notesById = useMemo(() => {
    const m = new Map<string, WhiteboardNoteItem>();
    for (const item of noteItems) m.set(item.id, item);
    return m;
  }, [noteItems]);

  const folders = useMemo<WhiteboardFolderInfo[]>(() => {
    return workspace.liveFolders.map((f) => ({
      id: f.id,
      name: f.name,
      path: workspace.folderPathById.get(f.id) ?? f.name,
    }));
  }, [workspace.liveFolders, workspace.folderPathById]);

  const folderNotesMap = useMemo(() => {
    const map = new Map<string, WhiteboardNoteItem[]>();
    for (const f of workspace.liveFolders) {
      const seen = new Set<string>();
      const collected: WhiteboardNoteItem[] = [];

      const pushFolderNotes = (fid: string) => {
        const direct = workspace.notesByFolderId.get(fid) ?? [];
        for (const n of direct) {
          if (seen.has(n.id)) continue;
          const item = notesById.get(n.id);
          if (item) {
            seen.add(n.id);
            collected.push(item);
          }
        }
      };

      // Direct notes first, then active notes in descendant subfolders
      pushFolderNotes(f.id);
      for (const descId of workspace.folderTree.descendantIds(f.id)) {
        pushFolderNotes(descId);
      }

      map.set(f.id, collected);
    }
    return map;
  }, [workspace.liveFolders, workspace.notesByFolderId, workspace.folderTree, notesById]);

  // Per-note debounced PATCH queue (600ms)
  const pendingChangesRef = useRef<Map<string, EditorContentChange>>(new Map());
  const timersRef = useRef<Map<string, ReturnType<typeof setTimeout>>>(new Map());

  const flushSingleNote = useCallback(
    async (noteId: string) => {
      const timer = timersRef.current.get(noteId);
      if (timer !== undefined) {
        clearTimeout(timer);
        timersRef.current.delete(noteId);
      }
      const change = pendingChangesRef.current.get(noteId);
      if (!change) return;
      pendingChangesRef.current.delete(noteId);

      markLocalNoteWrite(noteId);
      try {
        await api.patchNote(noteId, {
          content_json: change.content_json,
          plain_text: change.plain_text,
          excerpt: change.excerpt,
          cover_blob_hash: change.cover_blob_hash,
        });
        void refreshWorkspace();
      } catch {
        // Restore pending change if no newer edit arrived so next flush retries
        if (!pendingChangesRef.current.has(noteId)) {
          pendingChangesRef.current.set(noteId, change);
        }
      }
    },
    [api, markLocalNoteWrite, refreshWorkspace],
  );

  const flushNoteSaves = useCallback(async () => {
    const ids = Array.from(pendingChangesRef.current.keys());
    if (ids.length === 0) return;
    await Promise.all(ids.map((id) => flushSingleNote(id)));
  }, [flushSingleNote]);

  const flushNoteSavesRef = useRef(flushNoteSaves);
  flushNoteSavesRef.current = flushNoteSaves;

  useEffect(() => {
    const onBeforeUnload = () => {
      void flushNoteSavesRef.current();
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      window.removeEventListener('beforeunload', onBeforeUnload);
      void flushNoteSavesRef.current();
    };
  }, []);

  const fetchNoteDetail = useCallback(
    async (noteId: string): Promise<NoteDetail | null> => {
      try {
        return await api.getNote(noteId);
      } catch {
        return null;
      }
    },
    [api],
  );

  const onUpdateNoteContent = useCallback(
    (noteId: string, change: EditorContentChange) => {
      pendingChangesRef.current.set(noteId, change);
      const prevTimer = timersRef.current.get(noteId);
      if (prevTimer !== undefined) {
        clearTimeout(prevTimer);
      }
      const timer = setTimeout(() => {
        void flushSingleNote(noteId);
      }, NOTE_CARD_SAVE_DEBOUNCE_MS);
      timersRef.current.set(noteId, timer);
    },
    [flushSingleNote],
  );

  const onCreateNoteForAttach = useCallback(
    async (rawTitle?: string): Promise<WhiteboardNoteItem | null> => {
      try {
        const cleanTitle = (rawTitle ?? '').trim();
        const targetFolderId = defaultFolderIdRef.current ?? null;
        const created = await api.createNote({
          title: cleanTitle,
          folder_id: targetFolderId,
        });
        void refreshWorkspace();
        const folderPath = targetFolderId
          ? (folderPathByIdRef.current.get(targetFolderId) ?? '')
          : '';
        return {
          id: created.id,
          title: getNoteDisplayTitle(created),
          excerpt: created.excerpt,
          folderPath,
          folderId: created.folder_id,
          tags: created.tags ?? [],
          updatedAt: created.updated_at,
        };
      } catch (err) {
        pushToast({
          tone: 'error',
          title: '新建笔记失败',
          description: err instanceof Error ? err.message : undefined,
        });
        return null;
      }
    },
    [api, refreshWorkspace, pushToast],
  );

  return {
    noteItems,
    notesById,
    folders,
    folderNotesMap,
    fetchNoteDetail,
    onUpdateNoteContent,
    onCreateNoteForAttach,
    flushNoteSaves,
  };
}

import { useLiveQuery } from 'dexie-react-hooks';
import { useEffect, useMemo, useRef } from 'react';
import {
  ResolveFolderTree,
  SYS_DEFAULT_DATABASE_ID,
  SYS_PROP_TAGS_ID,
  compareBySortOrder,
  type FolderTreeIndex,
} from '../core';
import {
  extractActiveMultiSelectIds,
  parsePropertyConfig,
  type DatabaseRecord,
  type FolderRecord,
  type NotePropertyValueRecord,
  type NoteRecord,
  type PropertyDefinitionRecord,
  type PropertyOption,
  type ViewRecord,
} from '../db';
import type { MoteServices } from './moteContext';

export interface WorkspaceData {
  ready: boolean;
  notes: NoteRecord[];
  liveNotes: NoteRecord[];
  deletedNotes: NoteRecord[];
  folders: FolderRecord[];
  liveFolders: FolderRecord[];
  deletedFolders: FolderRecord[];
  folderById: Map<string, FolderRecord>;
  folderTree: FolderTreeIndex;
  defaultDatabase: DatabaseRecord | undefined;
  propertyDefinitions: PropertyDefinitionRecord[];
  tagsDef: PropertyDefinitionRecord | undefined;
  tagOptions: PropertyOption[];
  tagOptionById: Map<string, PropertyOption>;
  globalPropertyDefs: PropertyDefinitionRecord[];
  databasePropertyDefs: PropertyDefinitionRecord[];
  propertyValues: NotePropertyValueRecord[];
  notePropValuesMap: Map<string, Map<string, NotePropertyValueRecord>>;
  noteTagsMap: Map<string, PropertyOption[]>;
  views: ViewRecord[];
  databaseViews: ViewRecord[];
  pendingOutboxCount: number;
  pendingBlobCount: number;
  counts: {
    inbox: number;
    all: number;
    pinned: number;
    trash: number;
    database: number;
    folderDirect: Map<string, number>;
    folderSubtree: Map<string, number>;
    tags: Map<string, number>;
  };
}

export function useWorkspaceData(
  services: MoteServices,
  onCycleDetected?: (folderIds: readonly string[], folderById: Map<string, FolderRecord>) => void,
): WorkspaceData {
  const { db, searchEngine } = services;

  const raw = useLiveQuery(
    async () => {
      const [
        notes,
        folders,
        databases,
        propertyDefinitions,
        propertyValues,
        views,
        pendingOutboxCount,
        pendingBlobCount,
      ] = await Promise.all([
        db.notes.toArray(),
        db.folders.toArray(),
        db.databases.toArray(),
        db.property_definitions.toArray(),
        db.note_property_values.toArray(),
        db.views.toArray(),
        db.sync_outbox.count(),
        db.blobs.where('sync_status').equals('pending').count(),
      ]);
      return {
        notes,
        folders,
        databases,
        propertyDefinitions,
        propertyValues,
        views,
        pendingOutboxCount,
        pendingBlobCount,
      };
    },
    [db],
  );

  const data = useMemo<WorkspaceData>(() => {
    const notes = raw?.notes ?? [];
    const folders = raw?.folders ?? [];
    const databases = raw?.databases ?? [];
    const allPropDefs = (raw?.propertyDefinitions ?? [])
      .filter((p) => p.deleted_at === null)
      .sort(compareBySortOrder);
    const propertyValues = raw?.propertyValues ?? [];
    const views = (raw?.views ?? [])
      .filter((v) => v.deleted_at === null)
      .sort(compareBySortOrder);

    const folderTree = ResolveFolderTree(folders);
    const folderById = new Map<string, FolderRecord>();
    const liveFolders: FolderRecord[] = [];
    const deletedFolders: FolderRecord[] = [];
    for (const f of folders) {
      folderById.set(f.id, f);
      if (f.deleted_at === null) {
        liveFolders.push(f);
      } else {
        deletedFolders.push(f);
      }
    }
    liveFolders.sort(compareBySortOrder);
    deletedFolders.sort((a, b) => (b.deleted_at ?? 0) - (a.deleted_at ?? 0));

    const defaultDatabase = databases.find(
      (d) => d.id === SYS_DEFAULT_DATABASE_ID && d.deleted_at === null,
    );

    const tagsDef = allPropDefs.find((p) => p.id === SYS_PROP_TAGS_ID);
    const rawTagOptions = tagsDef ? parsePropertyConfig(tagsDef.config_json).options ?? {} : {};
    const tagOptions = Object.values(rawTagOptions)
      .filter((o) => !o.deleted_hlc)
      .sort((a, b) => (a.order < b.order ? -1 : a.order > b.order ? 1 : a.id < b.id ? -1 : 1));
    const tagOptionById = new Map<string, PropertyOption>(tagOptions.map((o) => [o.id, o]));

    const globalPropertyDefs = allPropDefs.filter(
      (p) => p.database_id === null && p.id !== SYS_PROP_TAGS_ID,
    );
    const databasePropertyDefs = allPropDefs.filter(
      (p) => p.database_id === SYS_DEFAULT_DATABASE_ID,
    );

    const notePropValuesMap = new Map<string, Map<string, NotePropertyValueRecord>>();
    for (const pv of propertyValues) {
      if (pv.deleted_at !== null) continue;
      let map = notePropValuesMap.get(pv.note_id);
      if (!map) {
        map = new Map();
        notePropValuesMap.set(pv.note_id, map);
      }
      map.set(pv.property_id, pv);
    }

    const liveNotes: NoteRecord[] = [];
    const deletedNotes: NoteRecord[] = [];
    const noteTagsMap = new Map<string, PropertyOption[]>();
    const folderDirect = new Map<string, number>();
    const folderSubtree = new Map<string, number>();
    const tagCounts = new Map<string, number>();

    let inboxCount = 0;
    let pinnedCount = 0;
    let databaseCount = 0;

    for (const note of notes) {
      if (note.deleted_at !== null) {
        deletedNotes.push(note);
        continue;
      }
      liveNotes.push(note);

      if (note.pinned === 1) pinnedCount += 1;

      if (note.database_id !== null) {
        if (note.database_id === SYS_DEFAULT_DATABASE_ID) {
          databaseCount += 1;
        }
      } else {
        const effFolder = folderTree.resolveNoteFolder(note);
        if (effFolder === null) {
          inboxCount += 1;
        } else {
          folderDirect.set(effFolder, (folderDirect.get(effFolder) ?? 0) + 1);
          folderSubtree.set(effFolder, (folderSubtree.get(effFolder) ?? 0) + 1);
          for (const ancId of folderTree.ancestorIds(effFolder)) {
            folderSubtree.set(ancId, (folderSubtree.get(ancId) ?? 0) + 1);
          }
        }
      }

      const tagVal = notePropValuesMap.get(note.id)?.get(SYS_PROP_TAGS_ID);
      if (tagVal) {
        const activeIds = extractActiveMultiSelectIds(tagVal.value_json);
        const resolvedTags: PropertyOption[] = [];
        for (const optId of activeIds) {
          const opt = tagOptionById.get(optId);
          if (opt) {
            resolvedTags.push(opt);
            tagCounts.set(opt.id, (tagCounts.get(opt.id) ?? 0) + 1);
          }
        }
        if (resolvedTags.length > 0) {
          noteTagsMap.set(note.id, resolvedTags);
        }
      }
    }

    deletedNotes.sort((a, b) => (b.deleted_at ?? 0) - (a.deleted_at ?? 0));

    const databaseViews = views.filter((v) => v.database_id === SYS_DEFAULT_DATABASE_ID);

    return {
      ready: raw !== undefined,
      notes,
      liveNotes,
      deletedNotes,
      folders,
      liveFolders,
      deletedFolders,
      folderById,
      folderTree,
      defaultDatabase,
      propertyDefinitions: allPropDefs,
      tagsDef,
      tagOptions,
      tagOptionById,
      globalPropertyDefs,
      databasePropertyDefs,
      propertyValues,
      notePropValuesMap,
      noteTagsMap,
      views,
      databaseViews,
      pendingOutboxCount: raw?.pendingOutboxCount ?? 0,
      pendingBlobCount: raw?.pendingBlobCount ?? 0,
      counts: {
        inbox: inboxCount,
        all: liveNotes.length,
        pinned: pinnedCount,
        trash: deletedNotes.length + deletedFolders.length,
        database: databaseCount,
        folderDirect,
        folderSubtree,
        tags: tagCounts,
      },
    };
  }, [raw]);

  // Keep two-tier local search index synchronized whenever live notes change
  const lastSearchSigRef = useRef<string>('');
  useEffect(() => {
    if (!data.ready) return;
    const sig = data.liveNotes
      .map((n) => `${n.id}:${n.title_hlc}:${n.projection_hlc}:${n.deleted_at ?? ''}`)
      .join('|');
    if (sig === lastSearchSigRef.current) return;
    lastSearchSigRef.current = sig;
    void searchEngine.indexNotes(data.liveNotes);
  }, [data.ready, data.liveNotes, searchEngine]);

  // Surface non-blocking cycle-break notice once per newly observed detached cycle set
  const lastCycleSigRef = useRef<string>('');
  useEffect(() => {
    if (!data.ready) return;
    const cycles = data.folderTree.detachedCycles;
    const sig = cycles.join(',');
    if (cycles.length > 0 && sig !== lastCycleSigRef.current) {
      lastCycleSigRef.current = sig;
      onCycleDetected?.(cycles, data.folderById);
    } else if (cycles.length === 0) {
      lastCycleSigRef.current = '';
    }
  }, [data.ready, data.folderTree.detachedCycles, data.folderById, onCycleDetected]);

  return data;
}

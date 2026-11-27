import { useMemo } from 'react';
import {
  ResolveFolderTree,
  SYS_DEFAULT_DATABASE_ID,
  SYS_PROP_TAGS_ID,
  compareBySortOrder,
  extractActiveMultiSelectIds,
  getActivePropertyOptions,
  normalizeTagLabel,
  type DatabaseRecord,
  type FolderRecord,
  type FolderTreeIndex,
  type NotePropertyValueRecord,
  type NoteSummary,
  type PropertyDefinitionRecord,
  type PropertyOption,
  type TagSummary,
  type TemplateRecord,
  type ViewRecord,
  type WhiteboardSummary,
  type WorkspaceSnapshot,
} from '../core';

export interface WorkspaceData {
  ready: boolean;
  notes: NoteSummary[];
  liveNotes: NoteSummary[];
  rootNotes: NoteSummary[];
  pinnedNotes: NoteSummary[];
  deletedNotes: NoteSummary[];
  notesByFolderId: Map<string | null, NoteSummary[]>;
  folders: FolderRecord[];
  liveFolders: FolderRecord[];
  deletedFolders: FolderRecord[];
  folderById: Map<string, FolderRecord>;
  folderPathById: Map<string, string>;
  folderTree: FolderTreeIndex;
  backlinkCounts: Map<string, number>;
  defaultDatabase: DatabaseRecord | undefined;
  propertyDefinitions: PropertyDefinitionRecord[];
  tagsDef: PropertyDefinitionRecord | undefined;
  tagOptions: PropertyOption[];
  tagOptionById: Map<string, PropertyOption>;
  tagOptionByLabel: Map<string, PropertyOption>;
  tagsSummary: TagSummary[];
  globalPropertyDefs: PropertyDefinitionRecord[];
  databasePropertyDefs: PropertyDefinitionRecord[];
  propertyValues: NotePropertyValueRecord[];
  notePropValuesMap: Map<string, Map<string, NotePropertyValueRecord>>;
  noteTagsMap: Map<string, PropertyOption[]>;
  views: ViewRecord[];
  databaseViews: ViewRecord[];
  templates: TemplateRecord[];
  noteTemplates: TemplateRecord[];
  databaseTemplates: TemplateRecord[];
  templateById: Map<string, TemplateRecord>;
  whiteboards: WhiteboardSummary[];
  liveWhiteboards: WhiteboardSummary[];
  standaloneWhiteboards: WhiteboardSummary[];
  deletedWhiteboards: WhiteboardSummary[];
  whiteboardById: Map<string, WhiteboardSummary>;
  whiteboardsByFolderId: Map<string | null, WhiteboardSummary[]>;
  counts: {
    home: number;
    root: number;
    pinned: number;
    trash: number;
    database: number;
    templates: number;
    whiteboards: number;
    folderDirect: Map<string, number>;
    folderSubtree: Map<string, number>;
    tags: Map<string, number>;
  };
}

export function buildWorkspaceData(snapshot: WorkspaceSnapshot | null): WorkspaceData {
  const notes = snapshot?.notes ?? [];
  const folders = snapshot?.folders ?? [];
  const databases = snapshot?.databases ?? [];
  const allPropDefs = (snapshot?.property_definitions ?? [])
    .filter((p) => p.deleted_at === null)
    .sort(compareBySortOrder);
  const propertyValues = snapshot?.property_values ?? [];
  const views = (snapshot?.views ?? [])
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

  const folderPathById = new Map<string, string>();
  for (const f of liveFolders) {
    const segments: string[] = [];
    for (const ancId of folderTree.ancestorIds(f.id)) {
      const anc = folderById.get(ancId);
      if (anc) segments.push(anc.name);
    }
    segments.push(f.name);
    folderPathById.set(f.id, segments.join('/'));
  }

  const backlinkCounts = new Map<string, number>();
  if (snapshot?.backlink_counts) {
    for (const [noteId, count] of Object.entries(snapshot.backlink_counts)) {
      if (typeof count === 'number' && Number.isFinite(count) && count > 0) {
        backlinkCounts.set(noteId, count);
      }
    }
  }

  const defaultDatabase = databases.find(
    (d) => d.id === SYS_DEFAULT_DATABASE_ID && d.deleted_at === null,
  );

  const tagsDef = allPropDefs.find((p) => p.id === SYS_PROP_TAGS_ID);
  const tagOptions = tagsDef ? getActivePropertyOptions(tagsDef.config_json) : [];
  const tagOptionById = new Map<string, PropertyOption>(tagOptions.map((o) => [o.id, o]));
  const tagOptionByLabel = new Map<string, PropertyOption>();
  for (const opt of tagOptions) {
    tagOptionByLabel.set(normalizeTagLabel(opt.label), opt);
  }
  // Ensure any server-reported tags are also represented in tagOptionById / tagOptions
  const mergedTagOptions = [...tagOptions];
  for (const t of snapshot?.tags ?? []) {
    if (!tagOptionById.has(t.id)) {
      const synthetic: PropertyOption = {
        id: t.id,
        label: t.label,
        color: t.color || 'slate',
        order: t.label,
      };
      tagOptionById.set(t.id, synthetic);
      tagOptionByLabel.set(normalizeTagLabel(t.label), synthetic);
      mergedTagOptions.push(synthetic);
    }
  }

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

  const liveNotes: NoteSummary[] = [];
  const rootNotes: NoteSummary[] = [];
  const pinnedNotes: NoteSummary[] = [];
  const deletedNotes: NoteSummary[] = [];
  const notesByFolderId = new Map<string | null, NoteSummary[]>();
  notesByFolderId.set(null, []);

  const noteTagsMap = new Map<string, PropertyOption[]>();
  const folderDirect = new Map<string, number>();
  const folderSubtree = new Map<string, number>();
  const tagCounts = new Map<string, number>();

  let databaseCount = 0;

  for (const note of notes) {
    if (note.deleted_at !== null) {
      deletedNotes.push(note);
      continue;
    }
    liveNotes.push(note);

    if (note.pinned) {
      pinnedNotes.push(note);
    }

    if (note.database_id !== null) {
      if (note.database_id === SYS_DEFAULT_DATABASE_ID) {
        databaseCount += 1;
      }
    } else {
      const effFolder = folderTree.resolveNoteFolder(note);
      if (effFolder === null) {
        rootNotes.push(note);
        notesByFolderId.get(null)!.push(note);
      } else {
        let arr = notesByFolderId.get(effFolder);
        if (!arr) {
          arr = [];
          notesByFolderId.set(effFolder, arr);
        }
        arr.push(note);
        folderDirect.set(effFolder, (folderDirect.get(effFolder) ?? 0) + 1);
        folderSubtree.set(effFolder, (folderSubtree.get(effFolder) ?? 0) + 1);
        for (const ancId of folderTree.ancestorIds(effFolder)) {
          folderSubtree.set(ancId, (folderSubtree.get(ancId) ?? 0) + 1);
        }
      }
    }

    // Resolve tags from both note_property_values (SYS_PROP_TAGS_ID) and NoteSummary.tags
    const resolvedTags: PropertyOption[] = [];
    const seenTagIds = new Set<string>();
    const tagVal = notePropValuesMap.get(note.id)?.get(SYS_PROP_TAGS_ID);
    if (tagVal) {
      const activeIds = extractActiveMultiSelectIds(tagVal.value_json);
      for (const optId of activeIds) {
        const opt = tagOptionById.get(optId) ?? tagOptionByLabel.get(normalizeTagLabel(optId));
        if (opt && !seenTagIds.has(opt.id)) {
          seenTagIds.add(opt.id);
          resolvedTags.push(opt);
          tagCounts.set(opt.id, (tagCounts.get(opt.id) ?? 0) + 1);
        }
      }
    }
    for (const lbl of note.tags ?? []) {
      const key = normalizeTagLabel(lbl);
      let opt = tagOptionByLabel.get(key) ?? tagOptionById.get(lbl);
      if (!opt) {
        opt = { id: `tag:${key}`, label: lbl, color: 'slate', order: lbl };
        tagOptionById.set(opt.id, opt);
        tagOptionByLabel.set(key, opt);
        mergedTagOptions.push(opt);
      }
      if (!seenTagIds.has(opt.id)) {
        seenTagIds.add(opt.id);
        resolvedTags.push(opt);
        tagCounts.set(opt.id, (tagCounts.get(opt.id) ?? 0) + 1);
      }
    }
    if (resolvedTags.length > 0) {
      noteTagsMap.set(note.id, resolvedTags);
    }
  }

  const byUpdatedDesc = (a: NoteSummary, b: NoteSummary) =>
    b.updated_at !== a.updated_at ? b.updated_at - a.updated_at : a.id < b.id ? -1 : 1;

  liveNotes.sort(byUpdatedDesc);
  rootNotes.sort(byUpdatedDesc);
  pinnedNotes.sort(byUpdatedDesc);
  deletedNotes.sort((a, b) => (b.deleted_at ?? 0) - (a.deleted_at ?? 0));
  for (const list of notesByFolderId.values()) {
    list.sort(byUpdatedDesc);
  }

  const tagsSummary: TagSummary[] = mergedTagOptions
    .map((opt) => ({
      id: opt.id,
      label: opt.label,
      color: opt.color,
      count: tagCounts.get(opt.id) ?? 0,
    }))
    .filter((t) => t.count > 0);

  const databaseViews = views.filter((v) => v.database_id === SYS_DEFAULT_DATABASE_ID);

  const templates = (snapshot?.templates ?? [])
    .filter((t) => t.deleted_at === null)
    .sort(compareBySortOrder);
  const noteTemplates = templates.filter((t) => t.scope === 'note' || t.scope === 'any');
  const databaseTemplates = templates.filter((t) => t.scope === 'database' || t.scope === 'any');
  const templateById = new Map<string, TemplateRecord>(templates.map((t) => [t.id, t]));

  const whiteboards = (snapshot?.whiteboards ?? []).map((wb) => ({
    ...wb,
    attached_note_ids: Array.isArray(wb.attached_note_ids) ? wb.attached_note_ids : [],
  }));
  const liveWhiteboards: WhiteboardSummary[] = [];
  const standaloneWhiteboards: WhiteboardSummary[] = [];
  const deletedWhiteboards: WhiteboardSummary[] = [];
  const whiteboardById = new Map<string, WhiteboardSummary>();
  const whiteboardsByFolderId = new Map<string | null, WhiteboardSummary[]>();
  whiteboardsByFolderId.set(null, []);

  for (const wb of whiteboards) {
    whiteboardById.set(wb.id, wb);
    if (wb.deleted_at !== null) {
      if (!wb.is_embedded) {
        deletedWhiteboards.push(wb);
      }
      continue;
    }
    liveWhiteboards.push(wb);
    if (!wb.is_embedded) {
      standaloneWhiteboards.push(wb);
      const effFolder = folderTree.resolveNoteFolder({
        folder_id: wb.folder_id,
        database_id: null,
      });
      let arr = whiteboardsByFolderId.get(effFolder);
      if (!arr) {
        arr = [];
        whiteboardsByFolderId.set(effFolder, arr);
      }
      arr.push(wb);
    }
  }

  const byWhiteboardOrder = (a: WhiteboardSummary, b: WhiteboardSummary) => {
    if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
    if (b.updated_at !== a.updated_at) return b.updated_at - a.updated_at;
    return a.id < b.id ? -1 : 1;
  };
  liveWhiteboards.sort(byWhiteboardOrder);
  standaloneWhiteboards.sort(byWhiteboardOrder);
  deletedWhiteboards.sort((a, b) => (b.deleted_at ?? 0) - (a.deleted_at ?? 0));
  for (const list of whiteboardsByFolderId.values()) {
    list.sort(byWhiteboardOrder);
  }

  return {
    ready: snapshot !== null,
    notes,
    liveNotes,
    rootNotes,
    pinnedNotes,
    deletedNotes,
    notesByFolderId,
    folders,
    liveFolders,
    deletedFolders,
    folderById,
    folderPathById,
    folderTree,
    backlinkCounts,
    defaultDatabase,
    propertyDefinitions: allPropDefs,
    tagsDef,
    tagOptions: mergedTagOptions,
    tagOptionById,
    tagOptionByLabel,
    tagsSummary,
    globalPropertyDefs,
    databasePropertyDefs,
    propertyValues,
    notePropValuesMap,
    noteTagsMap,
    views,
    databaseViews,
    templates,
    noteTemplates,
    databaseTemplates,
    templateById,
    whiteboards,
    liveWhiteboards,
    standaloneWhiteboards,
    deletedWhiteboards,
    whiteboardById,
    whiteboardsByFolderId,
    counts: {
      home: liveNotes.filter((n) => n.database_id === null).length,
      root: rootNotes.length,
      pinned: pinnedNotes.length,
      trash: deletedNotes.length + deletedFolders.length + deletedWhiteboards.length,
      database: databaseCount,
      templates: templates.length,
      whiteboards: standaloneWhiteboards.length,
      folderDirect,
      folderSubtree,
      tags: tagCounts,
    },
  };
}

export function useWorkspaceData(snapshot: WorkspaceSnapshot | null): WorkspaceData {
  return useMemo(() => buildWorkspaceData(snapshot), [snapshot]);
}

import { compareHlc, maxHlc } from '../core/hlc';
import type {
  DatabaseRecord,
  FolderRecord,
  MultiSelectMap,
  NotePropertyValueRecord,
  NoteRecord,
  PropertyConfig,
  PropertyDefinitionRecord,
  PropertyOption,
  ViewRecord,
} from './types';

export function assertValidPlacement(folderId: string | null, databaseId: string | null): void {
  if (folderId !== null && databaseId !== null) {
    throw new Error(
      `Invalid note placement: folder_id (${folderId}) and database_id (${databaseId}) cannot both be non-null`,
    );
  }
}

export function parsePropertyConfig(configJson: string): PropertyConfig {
  if (!configJson) return {};
  try {
    const parsed = JSON.parse(configJson) as unknown;
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as PropertyConfig;
    }
  } catch {
    // Tolerant fallback
  }
  return {};
}

export function mergePropertyConfigs(existingJson: string, incomingJson: string): string {
  const ex = parsePropertyConfig(existingJson);
  const inc = parsePropertyConfig(incomingJson);

  const merged: PropertyConfig = {
    ...ex,
    ...inc,
  };

  if (ex.options || inc.options) {
    const options: Record<string, PropertyOption> = { ...(ex.options ?? {}) };
    for (const [optId, incOpt] of Object.entries(inc.options ?? {})) {
      const exOpt = options[optId];
      if (!exOpt) {
        options[optId] = incOpt;
        continue;
      }
      const incWins = compareHlc(incOpt.updated_hlc, exOpt.updated_hlc) >= 0;
      const effDeleted = maxHlc(exOpt.deleted_hlc, incOpt.deleted_hlc) || null;
      const effUpdated = maxHlc(exOpt.updated_hlc, incOpt.updated_hlc);
      options[optId] = {
        ...(incWins ? incOpt : exOpt),
        id: optId,
        updated_hlc: effUpdated,
        deleted_hlc:
          effDeleted && compareHlc(effDeleted, effUpdated) >= 0 ? effDeleted : null,
      };
    }
    merged.options = options;
  }

  return JSON.stringify(merged);
}

/**
 * Add-Wins LWW-Element-Set merge for multi_select (including global Tags).
 * For each option_id, higher HLC wins; ties break in favor of `present: true` (Add-Wins).
 */
export function mergeMultiSelectMaps(
  existing: MultiSelectMap,
  incoming: MultiSelectMap,
): MultiSelectMap {
  const result: MultiSelectMap = { ...existing };
  for (const [optId, incElem] of Object.entries(incoming)) {
    const exElem = result[optId];
    if (!exElem) {
      result[optId] = { present: Boolean(incElem.present), hlc: incElem.hlc };
      continue;
    }
    const cmp = compareHlc(incElem.hlc, exElem.hlc);
    if (cmp > 0) {
      result[optId] = { present: Boolean(incElem.present), hlc: incElem.hlc };
    } else if (cmp === 0) {
      result[optId] = {
        present: Boolean(exElem.present || incElem.present),
        hlc: exElem.hlc,
      };
    }
  }
  return result;
}

export function parseMultiSelectMap(valueJson: string): MultiSelectMap {
  if (!valueJson) return {};
  try {
    const parsed = JSON.parse(valueJson) as unknown;
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      const out: MultiSelectMap = {};
      for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
        if (v && typeof v === 'object' && 'present' in v && 'hlc' in v) {
          const elem = v as { present: unknown; hlc: unknown };
          out[k] = {
            present: Boolean(elem.present),
            hlc: typeof elem.hlc === 'string' ? elem.hlc : '',
          };
        }
      }
      return out;
    }
  } catch {
    // Tolerant fallback
  }
  return {};
}

/**
 * Raw LWW field-level merge for folders (never mutates parent_id/parent_hlc to break cycles;
 * cycle resolution happens purely in ResolveFolderTree).
 *
 * Deletion semantics (per #27):
 * - Delete-Wins against offline rename/reorder/move.
 * - Revival ONLY happens via explicit restore (`revived_hlc > deleted_hlc`).
 */
export function mergeFolderRecord(
  existing: FolderRecord | undefined,
  incoming: FolderRecord,
): FolderRecord {
  if (!existing) {
    return { ...incoming };
  }

  const nameWins = compareHlc(incoming.name_hlc, existing.name_hlc) >= 0;
  const sortWins = compareHlc(incoming.sort_hlc, existing.sort_hlc) >= 0;
  const parentWins = compareHlc(incoming.parent_hlc, existing.parent_hlc) >= 0;

  const effDeletedHlc = maxHlc(existing.deleted_hlc, incoming.deleted_hlc) || null;
  const effRevivedHlc = maxHlc(existing.revived_hlc, incoming.revived_hlc) || null;

  let deletedAt: number | null = null;
  if (effDeletedHlc && (!effRevivedHlc || compareHlc(effDeletedHlc, effRevivedHlc) >= 0)) {
    const incHasDelHlc = incoming.deleted_hlc === effDeletedHlc && incoming.deleted_at !== null;
    deletedAt = incHasDelHlc ? incoming.deleted_at : (existing.deleted_at ?? incoming.deleted_at ?? Date.now());
  }

  return {
    id: existing.id,
    parent_id: parentWins ? incoming.parent_id : existing.parent_id,
    parent_hlc: parentWins ? incoming.parent_hlc : existing.parent_hlc,
    name: nameWins ? incoming.name : existing.name,
    icon: nameWins ? incoming.icon : existing.icon,
    name_hlc: nameWins ? incoming.name_hlc : existing.name_hlc,
    sort_order: sortWins ? incoming.sort_order : existing.sort_order,
    sort_hlc: sortWins ? incoming.sort_hlc : existing.sort_hlc,
    created_at: Math.min(existing.created_at, incoming.created_at),
    updated_hlc: maxHlc(existing.updated_hlc, incoming.updated_hlc),
    deleted_at: deletedAt,
    deleted_hlc: effDeletedHlc,
    revived_hlc: effRevivedHlc,
  };
}

/**
 * Field-level LWW merge for note metadata with atomic placement_hlc and Edit-Wins revival.
 */
export function mergeNoteRecord(
  existing: NoteRecord | undefined,
  incoming: NoteRecord,
): { record: NoteRecord; revived: boolean } {
  assertValidPlacement(incoming.folder_id, incoming.database_id);

  if (!existing) {
    return { record: { ...incoming }, revived: false };
  }

  const placementWins = compareHlc(incoming.placement_hlc, existing.placement_hlc) >= 0;
  const titleWins = compareHlc(incoming.title_hlc, existing.title_hlc) >= 0;
  const pinnedWins = compareHlc(incoming.pinned_hlc, existing.pinned_hlc) >= 0;
  const projectionWins = compareHlc(incoming.projection_hlc, existing.projection_hlc) >= 0;

  const folderId = placementWins ? incoming.folder_id : existing.folder_id;
  const databaseId = placementWins ? incoming.database_id : existing.database_id;
  assertValidPlacement(folderId, databaseId);

  const placementHlc = placementWins ? incoming.placement_hlc : existing.placement_hlc;
  const titleHlc = titleWins ? incoming.title_hlc : existing.title_hlc;
  const pinnedHlc = pinnedWins ? incoming.pinned_hlc : existing.pinned_hlc;
  const projectionHlc = projectionWins ? incoming.projection_hlc : existing.projection_hlc;

  const effDeletedHlc = maxHlc(existing.deleted_hlc, incoming.deleted_hlc) || null;
  let effRevivedHlc = maxHlc(existing.revived_hlc, incoming.revived_hlc) || null;

  const maxEditHlc = maxHlc(
    maxHlc(titleHlc, pinnedHlc),
    maxHlc(placementHlc, projectionHlc),
  );

  const wasDeleted = existing.deleted_at !== null || incoming.deleted_at !== null;
  let deletedAt: number | null = null;
  let revived = false;

  if (effDeletedHlc) {
    const explicitlyRevived = effRevivedHlc !== null && compareHlc(effRevivedHlc, effDeletedHlc) > 0;
    const editWinsRevival = compareHlc(maxEditHlc, effDeletedHlc) > 0;
    if (explicitlyRevived || editWinsRevival) {
      deletedAt = null;
      effRevivedHlc = maxHlc(effRevivedHlc, maxEditHlc) || effRevivedHlc;
      revived = wasDeleted;
    } else {
      const incOwnsDel = incoming.deleted_hlc === effDeletedHlc && incoming.deleted_at !== null;
      deletedAt = incOwnsDel ? incoming.deleted_at : (existing.deleted_at ?? incoming.deleted_at ?? Date.now());
    }
  }

  return {
    record: {
      id: existing.id,
      folder_id: folderId,
      database_id: databaseId,
      placement_hlc: placementHlc,
      title: titleWins ? incoming.title : existing.title,
      title_hlc: titleHlc,
      pinned: pinnedWins ? incoming.pinned : existing.pinned,
      pinned_hlc: pinnedHlc,
      plain_text: projectionWins ? incoming.plain_text : existing.plain_text,
      excerpt: projectionWins ? incoming.excerpt : existing.excerpt,
      cover_blob_hash: projectionWins ? incoming.cover_blob_hash : existing.cover_blob_hash,
      projection_hlc: projectionHlc,
      created_at: Math.min(existing.created_at, incoming.created_at),
      updated_hlc: maxHlc(maxHlc(existing.updated_hlc, incoming.updated_hlc), effRevivedHlc),
      deleted_at: deletedAt,
      deleted_hlc: effDeletedHlc,
      revived_hlc: effRevivedHlc,
      last_crdt_seq: Math.max(existing.last_crdt_seq, incoming.last_crdt_seq),
    },
    revived,
  };
}

export function mergeDatabaseRecord(
  existing: DatabaseRecord | undefined,
  incoming: DatabaseRecord,
): DatabaseRecord {
  if (!existing) return { ...incoming };

  const incWins = compareHlc(incoming.updated_hlc, existing.updated_hlc) >= 0;
  const effDeletedHlc = maxHlc(existing.deleted_hlc, incoming.deleted_hlc) || null;
  const effUpdatedHlc = maxHlc(existing.updated_hlc, incoming.updated_hlc);

  let deletedAt: number | null = null;
  if (effDeletedHlc && compareHlc(effDeletedHlc, effUpdatedHlc) >= 0) {
    const incOwns = incoming.deleted_hlc === effDeletedHlc && incoming.deleted_at !== null;
    deletedAt = incOwns ? incoming.deleted_at : (existing.deleted_at ?? incoming.deleted_at ?? Date.now());
  }

  return {
    ...(incWins ? incoming : existing),
    id: existing.id,
    created_at: Math.min(existing.created_at, incoming.created_at),
    updated_hlc: effUpdatedHlc,
    deleted_at: deletedAt,
    deleted_hlc: effDeletedHlc,
  };
}

export function mergePropertyDefinitionRecord(
  existing: PropertyDefinitionRecord | undefined,
  incoming: PropertyDefinitionRecord,
): PropertyDefinitionRecord {
  if (!existing) return { ...incoming };

  const incWins = compareHlc(incoming.updated_hlc, existing.updated_hlc) >= 0;
  const effDeletedHlc = maxHlc(existing.deleted_hlc, incoming.deleted_hlc) || null;
  const effUpdatedHlc = maxHlc(existing.updated_hlc, incoming.updated_hlc);

  let deletedAt: number | null = null;
  if (effDeletedHlc && compareHlc(effDeletedHlc, effUpdatedHlc) >= 0) {
    const incOwns = incoming.deleted_hlc === effDeletedHlc && incoming.deleted_at !== null;
    deletedAt = incOwns ? incoming.deleted_at : (existing.deleted_at ?? incoming.deleted_at ?? Date.now());
  }

  const mergedConfigJson = mergePropertyConfigs(existing.config_json, incoming.config_json);

  return {
    ...(incWins ? incoming : existing),
    id: existing.id,
    config_json: mergedConfigJson,
    schema_version: Math.max(existing.schema_version, incoming.schema_version),
    created_at: Math.min(existing.created_at, incoming.created_at),
    updated_hlc: effUpdatedHlc,
    deleted_at: deletedAt,
    deleted_hlc: effDeletedHlc,
  };
}

export function mergePropertyValueRecord(
  existing: NotePropertyValueRecord | undefined,
  incoming: NotePropertyValueRecord,
): NotePropertyValueRecord {
  if (!existing) return { ...incoming };

  if (existing.value_type === 'multi_select' && incoming.value_type === 'multi_select') {
    const mergedMap = mergeMultiSelectMaps(
      parseMultiSelectMap(existing.value_json),
      parseMultiSelectMap(incoming.value_json),
    );
    const hasActive = Object.values(mergedMap).some((e) => e.present);
    const effUpdated = maxHlc(existing.updated_hlc, incoming.updated_hlc);
    return {
      note_id: existing.note_id,
      property_id: existing.property_id,
      value_type: 'multi_select',
      value_json: JSON.stringify(mergedMap),
      updated_hlc: effUpdated,
      deleted_at: hasActive ? null : (incoming.deleted_at ?? existing.deleted_at),
    };
  }

  if (compareHlc(incoming.updated_hlc, existing.updated_hlc) >= 0) {
    return { ...incoming };
  }
  return { ...existing };
}

export function mergeViewRecord(
  existing: ViewRecord | undefined,
  incoming: ViewRecord,
): ViewRecord {
  if (!existing) return { ...incoming };

  const incWins = compareHlc(incoming.updated_hlc, existing.updated_hlc) >= 0;
  const effDeletedHlc = maxHlc(existing.deleted_hlc, incoming.deleted_hlc) || null;
  const effUpdatedHlc = maxHlc(existing.updated_hlc, incoming.updated_hlc);

  let deletedAt: number | null = null;
  if (effDeletedHlc && compareHlc(effDeletedHlc, effUpdatedHlc) >= 0) {
    const incOwns = incoming.deleted_hlc === effDeletedHlc && incoming.deleted_at !== null;
    deletedAt = incOwns ? incoming.deleted_at : (existing.deleted_at ?? incoming.deleted_at ?? Date.now());
  }

  return {
    ...(incWins ? incoming : existing),
    id: existing.id,
    created_at: Math.min(existing.created_at, incoming.created_at),
    updated_hlc: effUpdatedHlc,
    deleted_at: deletedAt,
    deleted_hlc: effDeletedHlc,
  };
}

import {
  SYS_DEFAULT_DATABASE_ID,
  SYS_DEFAULT_DATABASE_NAME,
  SYS_PROP_TAGS_ID,
  SYS_PROP_TAGS_NAME,
  normalizeTagLabel,
  tagOptionId,
} from '../core/constants';
import { ResolveFolderTree, type FolderTreeIndex } from '../core/folderTree';
import { HybridLogicalClock, compareHlc, maxHlc, maxHlcPlusOne } from '../core/hlc';
import { generateUUIDv7 } from '../core/ids';
import { compareBySortOrder, orderAtEnd } from '../core/order';
import type { MoteDB } from './database';
import {
  assertValidPlacement,
  mergeDatabaseRecord,
  mergeFolderRecord,
  mergeMultiSelectMaps,
  mergeNoteRecord,
  mergePropertyDefinitionRecord,
  mergePropertyValueRecord,
  mergeViewRecord,
  parseMultiSelectMap,
  parsePropertyConfig,
} from './merge';
import { encodeScalarValue, extractActiveMultiSelectIds, filterAndSortNotes } from './properties';
import type {
  DatabaseRecord,
  FolderRecord,
  MultiSelectMap,
  NotePlacementTarget,
  NotePropertyValueRecord,
  NoteRecord,
  PropertyConfig,
  PropertyDefinitionRecord,
  PropertyOption,
  PropertyType,
  SyncEntityType,
  SyncMetaKey,
  ViewFilter,
  ViewRecord,
  ViewSort,
  ViewType,
} from './types';

const TAG_PALETTE = [
  'slate',
  'blue',
  'emerald',
  'amber',
  'rose',
  'violet',
  'teal',
  'orange',
] as const;

const BASELINE_SYS_HLC = '0000000000000-0000-00000000';

export function noteRecordToWirePayload(note: NoteRecord): Record<string, unknown> {
  return {
    id: note.id,
    folder_id: note.folder_id,
    database_id: note.database_id,
    placement_hlc: note.placement_hlc,
    title: note.title,
    title_hlc: note.title_hlc,
    plain_text: note.plain_text,
    excerpt: note.excerpt,
    cover_blob_hash: note.cover_blob_hash,
    projection_hlc: note.projection_hlc,
    pinned: note.pinned === 1,
    pinned_hlc: note.pinned_hlc,
    created_at: note.created_at,
    updated_hlc: note.updated_hlc,
    deleted_at: note.deleted_at,
    deleted_hlc: note.deleted_hlc,
    revived_hlc: note.revived_hlc,
  };
}

export function wirePayloadToNoteRecord(payload: Record<string, unknown>): NoteRecord {
  const folderId = typeof payload.folder_id === 'string' && payload.folder_id.length > 0 ? payload.folder_id : null;
  const databaseId =
    typeof payload.database_id === 'string' && payload.database_id.length > 0 ? payload.database_id : null;
  assertValidPlacement(folderId, databaseId);

  const pinnedRaw = payload.pinned;
  const pinned: 0 | 1 = pinnedRaw === true || pinnedRaw === 1 ? 1 : 0;

  return {
    id: String(payload.id),
    folder_id: folderId,
    database_id: databaseId,
    placement_hlc: String(payload.placement_hlc ?? ''),
    title: String(payload.title ?? ''),
    title_hlc: String(payload.title_hlc ?? ''),
    plain_text: String(payload.plain_text ?? ''),
    excerpt: String(payload.excerpt ?? ''),
    cover_blob_hash: String(payload.cover_blob_hash ?? ''),
    projection_hlc: String(payload.projection_hlc ?? ''),
    pinned,
    pinned_hlc: String(payload.pinned_hlc ?? ''),
    created_at: Number(payload.created_at ?? Date.now()),
    updated_hlc: String(payload.updated_hlc ?? ''),
    deleted_at: payload.deleted_at === null || payload.deleted_at === undefined ? null : Number(payload.deleted_at),
    deleted_hlc:
      payload.deleted_hlc === null || payload.deleted_hlc === undefined || payload.deleted_hlc === ''
        ? null
        : String(payload.deleted_hlc),
    revived_hlc:
      payload.revived_hlc === null || payload.revived_hlc === undefined || payload.revived_hlc === ''
        ? null
        : String(payload.revived_hlc),
    last_crdt_seq: Number(payload.last_crdt_seq ?? 0),
  };
}

export class MoteRepository {
  readonly db: MoteDB;
  private hlc: HybridLogicalClock | null = null;
  private deviceId: string | null = null;
  private initPromise: Promise<void> | null = null;
  private readonly nowFn: () => number;
  private readonly onOutboxEnqueuedListeners = new Set<() => void>();

  constructor(db: MoteDB, nowFn: () => number = () => Date.now()) {
    this.db = db;
    this.nowFn = nowFn;
  }

  onOutboxEnqueued(listener: () => void): () => void {
    this.onOutboxEnqueuedListeners.add(listener);
    return () => this.onOutboxEnqueuedListeners.delete(listener);
  }

  private emitOutboxEnqueued(): void {
    for (const fn of this.onOutboxEnqueuedListeners) {
      fn();
    }
  }

  async init(): Promise<void> {
    if (!this.initPromise) {
      this.initPromise = this.doInit();
    }
    return this.initPromise;
  }

  private async doInit(): Promise<void> {
    await this.db.transaction('rw', [this.db.sync_meta, this.db.property_definitions], async () => {
      let devRec = await this.db.sync_meta.get('device_id');
      if (!devRec) {
        devRec = { key: 'device_id', value: generateUUIDv7(this.nowFn()) };
        await this.db.sync_meta.put(devRec);
      }
      this.deviceId = devRec.value;

      const hlcRec = await this.db.sync_meta.get('hlc_state');
      this.hlc = new HybridLogicalClock(this.deviceId, hlcRec?.value ?? null, this.nowFn);
      if (!hlcRec) {
        await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc.serialize() });
      }

      const tagsProp = await this.db.property_definitions.get(SYS_PROP_TAGS_ID);
      if (!tagsProp) {
        await this.db.property_definitions.put({
          id: SYS_PROP_TAGS_ID,
          database_id: null,
          name: SYS_PROP_TAGS_NAME,
          type: 'multi_select',
          config_json: JSON.stringify({ options: {} } satisfies PropertyConfig),
          sort_order: 'a0',
          schema_version: 1,
          created_at: this.nowFn(),
          updated_hlc: BASELINE_SYS_HLC,
          deleted_at: null,
          deleted_hlc: null,
        });
      }
    });
  }

  async getDeviceId(): Promise<string> {
    await this.init();
    return this.deviceId!;
  }

  private tickInTx(): string {
    if (!this.hlc) {
      throw new Error('MoteRepository not initialized');
    }
    return this.hlc.tick();
  }

  async tickHlc(): Promise<string> {
    await this.init();
    const next = this.hlc!.tick();
    await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    return next;
  }

  async receiveHlc(remoteHlc: string): Promise<string> {
    await this.init();
    const next = this.hlc!.receive(remoteHlc);
    await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    return next;
  }

  async getSyncMeta(key: SyncMetaKey): Promise<string | null> {
    await this.init();
    const rec = await this.db.sync_meta.get(key);
    return rec?.value ?? null;
  }

  async setSyncMeta(key: SyncMetaKey, value: string): Promise<void> {
    await this.init();
    await this.db.sync_meta.put({ key, value });
  }

  async deleteSyncMeta(key: SyncMetaKey): Promise<void> {
    await this.init();
    await this.db.sync_meta.delete(key);
  }

  private async persistHlcAndOutbox(
    kind: SyncEntityType,
    entityId: string,
    hlc: string,
    payload: Record<string, unknown>,
  ): Promise<void> {
    await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    await this.db.sync_outbox.add({
      op_id: generateUUIDv7(this.nowFn()),
      kind,
      entity_id: entityId,
      hlc,
      payload,
      created_at: this.nowFn(),
      retry_count: 0,
      last_error: null,
    });
  }

  // ==================== NOTES ====================

  async createNote(opts?: {
    id?: string;
    folder_id?: string | null;
    database_id?: string | null;
    title?: string;
    plain_text?: string;
    excerpt?: string;
    cover_blob_hash?: string;
    pinned?: boolean;
  }): Promise<NoteRecord> {
    await this.init();
    const folderId = opts?.folder_id ?? null;
    const databaseId = opts?.database_id ?? null;
    assertValidPlacement(folderId, databaseId);

    let created!: NoteRecord;
    await this.db.transaction('rw', [this.db.notes, this.db.sync_outbox, this.db.sync_meta], async () => {
      const now = this.nowFn();
      const hlc = this.tickInTx();
      const id = opts?.id ?? generateUUIDv7(now);

      created = {
        id,
        folder_id: folderId,
        database_id: databaseId,
        placement_hlc: hlc,
        title: opts?.title ?? '',
        title_hlc: hlc,
        plain_text: opts?.plain_text ?? '',
        excerpt: opts?.excerpt ?? '',
        cover_blob_hash: opts?.cover_blob_hash ?? '',
        projection_hlc: opts?.plain_text || opts?.excerpt || opts?.cover_blob_hash ? hlc : '',
        pinned: opts?.pinned ? 1 : 0,
        pinned_hlc: hlc,
        created_at: now,
        updated_hlc: hlc,
        deleted_at: null,
        deleted_hlc: null,
        revived_hlc: null,
        last_crdt_seq: 0,
      };

      await this.db.notes.put(created);
      await this.persistHlcAndOutbox('note_meta', created.id, hlc, noteRecordToWirePayload(created));
    });

    this.emitOutboxEnqueued();
    return created;
  }

  async getNote(noteId: string): Promise<NoteRecord | undefined> {
    await this.init();
    return this.db.notes.get(noteId);
  }

  async listNotes(includeDeleted: boolean = false): Promise<NoteRecord[]> {
    await this.init();
    const all = await this.db.notes.toArray();
    return includeDeleted ? all : all.filter((n) => n.deleted_at === null);
  }

  async updateNoteTitle(noteId: string, title: string): Promise<NoteRecord> {
    await this.init();
    let updated!: NoteRecord;

    await this.db.transaction('rw', [this.db.notes, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.notes.get(noteId);
      if (!existing) throw new Error(`Note not found: ${noteId}`);

      const hlc = this.tickInTx();
      const wasDeleted = existing.deleted_at !== null;
      const nextRevived =
        wasDeleted && existing.deleted_hlc
          ? maxHlcPlusOne(hlc, existing.deleted_hlc, this.deviceId!, this.nowFn())
          : existing.revived_hlc;
      const effectiveHlc = nextRevived && compareHlc(nextRevived, hlc) > 0 ? nextRevived : hlc;

      updated = {
        ...existing,
        title,
        title_hlc: effectiveHlc,
        updated_hlc: maxHlc(existing.updated_hlc, effectiveHlc),
        deleted_at: wasDeleted ? null : existing.deleted_at,
        revived_hlc: nextRevived,
      };

      await this.db.notes.put(updated);
      await this.persistHlcAndOutbox('note_meta', updated.id, effectiveHlc, noteRecordToWirePayload(updated));
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async toggleNotePinned(noteId: string, pinned?: boolean): Promise<NoteRecord> {
    await this.init();
    let updated!: NoteRecord;

    await this.db.transaction('rw', [this.db.notes, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.notes.get(noteId);
      if (!existing) throw new Error(`Note not found: ${noteId}`);

      const hlc = this.tickInTx();
      const nextPinned: 0 | 1 =
        pinned === undefined ? (existing.pinned === 1 ? 0 : 1) : pinned ? 1 : 0;

      updated = {
        ...existing,
        pinned: nextPinned,
        pinned_hlc: hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.notes.put(updated);
      await this.persistHlcAndOutbox('note_meta', updated.id, hlc, noteRecordToWirePayload(updated));
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  /**
   * Atomically moves a note between Inbox (null, null), a Folder (folderId, null),
   * or a Database (null, databaseId) using a single shared `placement_hlc`.
   */
  async moveNotePlacement(noteId: string, target: NotePlacementTarget): Promise<NoteRecord> {
    await this.init();
    assertValidPlacement(target.folder_id, target.database_id);
    let updated!: NoteRecord;

    await this.db.transaction('rw', [this.db.notes, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.notes.get(noteId);
      if (!existing) throw new Error(`Note not found: ${noteId}`);

      const hlc = this.tickInTx();
      updated = {
        ...existing,
        folder_id: target.folder_id,
        database_id: target.database_id,
        placement_hlc: hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.notes.put(updated);
      await this.persistHlcAndOutbox('note_meta', updated.id, hlc, noteRecordToWirePayload(updated));
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async updateNoteProjection(
    noteId: string,
    projection: {
      title?: string;
      plain_text: string;
      excerpt: string;
      cover_blob_hash?: string;
      hlc?: string;
    },
    enqueueMetaOp: boolean = false,
  ): Promise<NoteRecord | undefined> {
    await this.init();
    let updated: NoteRecord | undefined;

    await this.db.transaction('rw', [this.db.notes, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.notes.get(noteId);
      if (!existing) return;

      const hlc = projection.hlc ?? this.tickInTx();
      if (compareHlc(hlc, existing.projection_hlc) < 0) {
        updated = existing;
        return;
      }

      const wasDeleted = existing.deleted_at !== null;
      const revivedHlc =
        wasDeleted && existing.deleted_hlc
          ? maxHlcPlusOne(hlc, existing.deleted_hlc, this.deviceId!, this.nowFn())
          : existing.revived_hlc;

      updated = {
        ...existing,
        title: projection.title !== undefined && existing.title === '' ? projection.title : existing.title,
        title_hlc:
          projection.title !== undefined && existing.title === ''
            ? maxHlc(existing.title_hlc, hlc)
            : existing.title_hlc,
        plain_text: projection.plain_text,
        excerpt: projection.excerpt,
        cover_blob_hash: projection.cover_blob_hash ?? existing.cover_blob_hash,
        projection_hlc: hlc,
        updated_hlc: maxHlc(maxHlc(existing.updated_hlc, hlc), revivedHlc),
        deleted_at: wasDeleted ? null : existing.deleted_at,
        revived_hlc: revivedHlc,
      };

      await this.db.notes.put(updated);
      if (enqueueMetaOp) {
        await this.persistHlcAndOutbox('note_meta', updated.id, hlc, noteRecordToWirePayload(updated));
      } else {
        await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
      }
    });

    if (enqueueMetaOp && updated) {
      this.emitOutboxEnqueued();
    }
    return updated;
  }

  async softDeleteNote(noteId: string): Promise<NoteRecord> {
    await this.init();
    let updated!: NoteRecord;

    await this.db.transaction('rw', [this.db.notes, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.notes.get(noteId);
      if (!existing) throw new Error(`Note not found: ${noteId}`);

      const now = this.nowFn();
      const hlc = this.tickInTx();
      updated = {
        ...existing,
        deleted_at: now,
        deleted_hlc: hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.notes.put(updated);
      await this.persistHlcAndOutbox('note_meta', updated.id, hlc, noteRecordToWirePayload(updated));
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async restoreNote(noteId: string): Promise<NoteRecord> {
    await this.init();
    let updated!: NoteRecord;

    await this.db.transaction('rw', [this.db.notes, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.notes.get(noteId);
      if (!existing) throw new Error(`Note not found: ${noteId}`);

      const nowHlc = this.tickInTx();
      const revivedHlc = maxHlcPlusOne(nowHlc, existing.deleted_hlc, this.deviceId!, this.nowFn());
      this.hlc!.receive(revivedHlc);

      updated = {
        ...existing,
        deleted_at: null,
        revived_hlc: revivedHlc,
        updated_hlc: maxHlc(existing.updated_hlc, revivedHlc),
      };

      await this.db.notes.put(updated);
      await this.persistHlcAndOutbox('note_meta', updated.id, revivedHlc, noteRecordToWirePayload(updated));
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  // ==================== FOLDERS ====================

  async createFolder(opts: {
    id?: string;
    name: string;
    parent_id?: string | null;
    icon?: string;
    sort_order?: string;
  }): Promise<FolderRecord> {
    await this.init();
    const now = this.nowFn();
    const id = opts.id ?? generateUUIDv7(now);
    const parentId = opts.parent_id ?? null;
    if (parentId === id) {
      throw new Error('Folder cannot be its own parent');
    }

    let created!: FolderRecord;
    await this.db.transaction('rw', [this.db.folders, this.db.sync_outbox, this.db.sync_meta], async () => {
      const hlc = this.tickInTx();
      let sortOrder = opts.sort_order;
      if (!sortOrder) {
        const siblings = (await this.db.folders.toArray()).filter(
          (f) => f.deleted_at === null && f.parent_id === parentId,
        );
        sortOrder = orderAtEnd(siblings.map((s) => s.sort_order));
      }

      created = {
        id,
        parent_id: parentId,
        name: opts.name,
        icon: opts.icon ?? '',
        sort_order: sortOrder,
        created_at: now,
        updated_hlc: hlc,
        parent_hlc: hlc,
        name_hlc: hlc,
        sort_hlc: hlc,
        deleted_at: null,
        deleted_hlc: null,
        revived_hlc: null,
      };

      await this.db.folders.put(created);
      await this.persistHlcAndOutbox('folder', created.id, hlc, { ...created });
    });

    this.emitOutboxEnqueued();
    return created;
  }

  async renameFolder(folderId: string, name: string, icon?: string): Promise<FolderRecord> {
    await this.init();
    let updated!: FolderRecord;

    await this.db.transaction('rw', [this.db.folders, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.folders.get(folderId);
      if (!existing) throw new Error(`Folder not found: ${folderId}`);

      const hlc = this.tickInTx();
      updated = {
        ...existing,
        name,
        icon: icon !== undefined ? icon : existing.icon,
        name_hlc: hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.folders.put(updated);
      await this.persistHlcAndOutbox('folder', updated.id, hlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async reorderFolder(folderId: string, sortOrder: string): Promise<FolderRecord> {
    await this.init();
    let updated!: FolderRecord;

    await this.db.transaction('rw', [this.db.folders, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.folders.get(folderId);
      if (!existing) throw new Error(`Folder not found: ${folderId}`);

      const hlc = this.tickInTx();
      updated = {
        ...existing,
        sort_order: sortOrder,
        sort_hlc: hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.folders.put(updated);
      await this.persistHlcAndOutbox('folder', updated.id, hlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async moveFolder(
    folderId: string,
    newParentId: string | null,
    sortOrder?: string,
  ): Promise<FolderRecord> {
    await this.init();
    if (newParentId === folderId) {
      throw new Error('Folder cannot be moved into itself');
    }
    let updated!: FolderRecord;

    await this.db.transaction('rw', [this.db.folders, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.folders.get(folderId);
      if (!existing) throw new Error(`Folder not found: ${folderId}`);

      const hlc = this.tickInTx();
      updated = {
        ...existing,
        parent_id: newParentId,
        parent_hlc: hlc,
        sort_order: sortOrder ?? existing.sort_order,
        sort_hlc: sortOrder !== undefined ? hlc : existing.sort_hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.folders.put(updated);
      await this.persistHlcAndOutbox('folder', updated.id, hlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async softDeleteFolder(folderId: string): Promise<FolderRecord> {
    await this.init();
    let updated!: FolderRecord;

    await this.db.transaction('rw', [this.db.folders, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.folders.get(folderId);
      if (!existing) throw new Error(`Folder not found: ${folderId}`);

      const now = this.nowFn();
      const hlc = this.tickInTx();
      updated = {
        ...existing,
        deleted_at: now,
        deleted_hlc: hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.folders.put(updated);
      await this.persistHlcAndOutbox('folder', updated.id, hlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  /**
   * Explicitly restores a soft-deleted folder from Trash by writing `revived_hlc > deleted_hlc`.
   * Notes and child folders still pointing to this folder immediately re-attach via ResolveFolderTree.
   */
  async restoreFolder(folderId: string): Promise<FolderRecord> {
    await this.init();
    let updated!: FolderRecord;

    await this.db.transaction('rw', [this.db.folders, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.folders.get(folderId);
      if (!existing) throw new Error(`Folder not found: ${folderId}`);

      const nowHlc = this.tickInTx();
      const revivedHlc = maxHlcPlusOne(nowHlc, existing.deleted_hlc, this.deviceId!, this.nowFn());
      this.hlc!.receive(revivedHlc);

      updated = {
        ...existing,
        deleted_at: null,
        revived_hlc: revivedHlc,
        updated_hlc: maxHlc(existing.updated_hlc, revivedHlc),
      };

      await this.db.folders.put(updated);
      await this.persistHlcAndOutbox('folder', updated.id, revivedHlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async listFolders(includeDeleted: boolean = false): Promise<FolderRecord[]> {
    await this.init();
    const all = await this.db.folders.toArray();
    const filtered = includeDeleted ? all : all.filter((f) => f.deleted_at === null);
    return filtered.sort(compareBySortOrder);
  }

  async getFolderTreeIndex(): Promise<FolderTreeIndex> {
    await this.init();
    const allNonPurged = await this.db.folders.toArray();
    return ResolveFolderTree(allNonPurged);
  }

  // ==================== SINGLE OPTIONAL DATABASE ====================

  /**
   * Enables the single MVP Database using the deterministic reserved constant SYS_DEFAULT_DATABASE_ID.
   * Safe across offline islands: two devices calling enableDefaultDatabase() independently converge to 1 table.
   */
  async enableDefaultDatabase(opts?: {
    name?: string;
    icon?: string;
    description?: string;
  }): Promise<DatabaseRecord> {
    await this.init();
    let record!: DatabaseRecord;
    let enqueued = false;

    await this.db.transaction('rw', [this.db.databases, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.databases.get(SYS_DEFAULT_DATABASE_ID);
      if (existing && existing.deleted_at === null) {
        record = existing;
        return;
      }

      const now = this.nowFn();
      let hlc = this.tickInTx();
      if (existing?.deleted_hlc && compareHlc(hlc, existing.deleted_hlc) <= 0) {
        hlc = maxHlcPlusOne(hlc, existing.deleted_hlc, this.deviceId!, now);
        this.hlc!.receive(hlc);
      }

      record = {
        id: SYS_DEFAULT_DATABASE_ID,
        name: opts?.name ?? existing?.name ?? SYS_DEFAULT_DATABASE_NAME,
        icon: opts?.icon ?? existing?.icon ?? '⊞',
        description: opts?.description ?? existing?.description ?? '',
        sort_order: existing?.sort_order ?? 'a0',
        created_at: existing?.created_at ?? now,
        updated_hlc: hlc,
        deleted_at: null,
        deleted_hlc: existing?.deleted_hlc ?? null,
      };

      await this.db.databases.put(record);
      await this.persistHlcAndOutbox('database', record.id, hlc, { ...record });
      enqueued = true;
    });

    if (enqueued) {
      this.emitOutboxEnqueued();
    }
    return record;
  }

  async getDefaultDatabase(): Promise<DatabaseRecord | undefined> {
    await this.init();
    const rec = await this.db.databases.get(SYS_DEFAULT_DATABASE_ID);
    return rec && rec.deleted_at === null ? rec : undefined;
  }

  async updateDatabase(
    databaseId: string,
    patch: { name?: string; icon?: string; description?: string; sort_order?: string },
  ): Promise<DatabaseRecord> {
    await this.init();
    let updated!: DatabaseRecord;

    await this.db.transaction('rw', [this.db.databases, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.databases.get(databaseId);
      if (!existing) throw new Error(`Database not found: ${databaseId}`);

      const hlc = this.tickInTx();
      updated = {
        ...existing,
        name: patch.name ?? existing.name,
        icon: patch.icon ?? existing.icon,
        description: patch.description ?? existing.description,
        sort_order: patch.sort_order ?? existing.sort_order,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.databases.put(updated);
      await this.persistHlcAndOutbox('database', updated.id, hlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async softDeleteDatabase(databaseId: string): Promise<DatabaseRecord> {
    await this.init();
    let updated!: DatabaseRecord;

    await this.db.transaction('rw', [this.db.databases, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.databases.get(databaseId);
      if (!existing) throw new Error(`Database not found: ${databaseId}`);

      const now = this.nowFn();
      const hlc = this.tickInTx();
      updated = {
        ...existing,
        deleted_at: now,
        deleted_hlc: hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.databases.put(updated);
      await this.persistHlcAndOutbox('database', updated.id, hlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  // ==================== PROPERTIES & TAGS ====================

  async createPropertyDefinition(opts: {
    id?: string;
    database_id?: string | null;
    name: string;
    type: PropertyType;
    config?: PropertyConfig;
    sort_order?: string;
  }): Promise<PropertyDefinitionRecord> {
    await this.init();
    const now = this.nowFn();
    const databaseId = opts.database_id ?? null;
    let created!: PropertyDefinitionRecord;

    await this.db.transaction(
      'rw',
      [this.db.property_definitions, this.db.sync_outbox, this.db.sync_meta],
      async () => {
        const hlc = this.tickInTx();
        let sortOrder = opts.sort_order;
        if (!sortOrder) {
          const siblings = (await this.db.property_definitions.toArray()).filter(
            (p) => p.deleted_at === null && p.database_id === databaseId,
          );
          sortOrder = orderAtEnd(siblings.map((s) => s.sort_order));
        }

        created = {
          id: opts.id ?? generateUUIDv7(now),
          database_id: databaseId,
          name: opts.name,
          type: opts.type,
          config_json: JSON.stringify(opts.config ?? {}),
          sort_order: sortOrder,
          schema_version: 1,
          created_at: now,
          updated_hlc: hlc,
          deleted_at: null,
          deleted_hlc: null,
        };

        await this.db.property_definitions.put(created);
        await this.persistHlcAndOutbox('property_def', created.id, hlc, { ...created });
      },
    );

    this.emitOutboxEnqueued();
    return created;
  }

  async updatePropertyDefinition(
    propertyId: string,
    patch: {
      name?: string;
      type?: PropertyType;
      config?: PropertyConfig;
      sort_order?: string;
    },
  ): Promise<PropertyDefinitionRecord> {
    await this.init();
    let updated!: PropertyDefinitionRecord;

    await this.db.transaction(
      'rw',
      [this.db.property_definitions, this.db.sync_outbox, this.db.sync_meta],
      async () => {
        const existing = await this.db.property_definitions.get(propertyId);
        if (!existing) throw new Error(`Property definition not found: ${propertyId}`);

        const hlc = this.tickInTx();
        const typeChanged = patch.type !== undefined && patch.type !== existing.type;

        updated = {
          ...existing,
          name: patch.name ?? existing.name,
          type: patch.type ?? existing.type,
          config_json: patch.config !== undefined ? JSON.stringify(patch.config) : existing.config_json,
          sort_order: patch.sort_order ?? existing.sort_order,
          schema_version: typeChanged ? existing.schema_version + 1 : existing.schema_version,
          updated_hlc: maxHlc(existing.updated_hlc, hlc),
        };

        await this.db.property_definitions.put(updated);
        await this.persistHlcAndOutbox('property_def', updated.id, hlc, { ...updated });
      },
    );

    this.emitOutboxEnqueued();
    return updated;
  }

  async softDeletePropertyDefinition(propertyId: string): Promise<PropertyDefinitionRecord> {
    await this.init();
    if (propertyId === SYS_PROP_TAGS_ID) {
      throw new Error('Cannot delete built-in global Tags property');
    }
    let updated!: PropertyDefinitionRecord;

    await this.db.transaction(
      'rw',
      [this.db.property_definitions, this.db.sync_outbox, this.db.sync_meta],
      async () => {
        const existing = await this.db.property_definitions.get(propertyId);
        if (!existing) throw new Error(`Property definition not found: ${propertyId}`);

        const now = this.nowFn();
        const hlc = this.tickInTx();
        updated = {
          ...existing,
          deleted_at: now,
          deleted_hlc: hlc,
          updated_hlc: maxHlc(existing.updated_hlc, hlc),
        };

        await this.db.property_definitions.put(updated);
        await this.persistHlcAndOutbox('property_def', updated.id, hlc, { ...updated });
      },
    );

    this.emitOutboxEnqueued();
    return updated;
  }

  async listPropertyDefinitions(databaseId?: string | null): Promise<PropertyDefinitionRecord[]> {
    await this.init();
    const all = (await this.db.property_definitions.toArray()).filter((p) => p.deleted_at === null);
    const filtered =
      databaseId === undefined ? all : all.filter((p) => p.database_id === databaseId);
    return filtered.sort(compareBySortOrder);
  }

  /**
   * Ensures a global tag option exists under SYS_PROP_TAGS_ID using deterministic UUIDv5 option ID.
   */
  async ensureTagOption(label: string, color?: string): Promise<PropertyOption> {
    await this.init();
    const trimmed = label.trim();
    const normalized = normalizeTagLabel(trimmed);
    if (!normalized) {
      throw new Error('Tag label cannot be empty');
    }
    const optId = tagOptionId(normalized);
    let resultOption!: PropertyOption;
    let enqueued = false;

    await this.db.transaction(
      'rw',
      [this.db.property_definitions, this.db.sync_outbox, this.db.sync_meta],
      async () => {
        const tagsDef = await this.db.property_definitions.get(SYS_PROP_TAGS_ID);
        if (!tagsDef) throw new Error('Built-in Tags property missing');

        const cfg = parsePropertyConfig(tagsDef.config_json);
        const options = { ...(cfg.options ?? {}) };
        const existing = options[optId];

        if (existing && !existing.deleted_hlc) {
          resultOption = existing;
          return;
        }

        const hlc = this.tickInTx();
        const existingOrders = Object.values(options).map((o) => o.order);
        const paletteColor =
          color ?? existing?.color ?? TAG_PALETTE[Object.keys(options).length % TAG_PALETTE.length]!;

        resultOption = {
          id: optId,
          label: trimmed,
          color: paletteColor,
          order: existing?.order ?? orderAtEnd(existingOrders),
          updated_hlc: hlc,
          deleted_hlc: null,
        };

        options[optId] = resultOption;
        const nextDef: PropertyDefinitionRecord = {
          ...tagsDef,
          config_json: JSON.stringify({ ...cfg, options }),
          updated_hlc: maxHlc(tagsDef.updated_hlc, hlc),
        };

        await this.db.property_definitions.put(nextDef);
        await this.persistHlcAndOutbox('property_def', nextDef.id, hlc, { ...nextDef });
        enqueued = true;
      },
    );

    if (enqueued) {
      this.emitOutboxEnqueued();
    }
    return resultOption;
  }

  async setScalarPropertyValue(
    noteId: string,
    propertyId: string,
    valueType: Exclude<PropertyType, 'multi_select'>,
    value: string | number | boolean | null,
  ): Promise<NotePropertyValueRecord> {
    await this.init();
    let updated!: NotePropertyValueRecord;

    await this.db.transaction(
      'rw',
      [this.db.note_property_values, this.db.sync_outbox, this.db.sync_meta],
      async () => {
        const hlc = this.tickInTx();
        updated = {
          note_id: noteId,
          property_id: propertyId,
          value_type: valueType,
          value_json: encodeScalarValue(valueType, value),
          updated_hlc: hlc,
          deleted_at: value === null ? this.nowFn() : null,
        };

        await this.db.note_property_values.put(updated);
        await this.persistHlcAndOutbox('property_val', `${noteId}:${propertyId}`, hlc, { ...updated });
      },
    );

    this.emitOutboxEnqueued();
    return updated;
  }

  async setMultiSelectOption(
    noteId: string,
    propertyId: string,
    optionId: string,
    present: boolean,
  ): Promise<NotePropertyValueRecord> {
    await this.init();
    let updated!: NotePropertyValueRecord;

    await this.db.transaction(
      'rw',
      [this.db.note_property_values, this.db.sync_outbox, this.db.sync_meta],
      async () => {
        const existing = await this.db.note_property_values.get([noteId, propertyId]);
        const hlc = this.tickInTx();
        const prevMap = existing ? parseMultiSelectMap(existing.value_json) : {};
        const delta: MultiSelectMap = {
          [optionId]: { present, hlc },
        };
        const merged = mergeMultiSelectMaps(prevMap, delta);
        const hasAny = Object.values(merged).some((e) => e.present);

        updated = {
          note_id: noteId,
          property_id: propertyId,
          value_type: 'multi_select',
          value_json: JSON.stringify(merged),
          updated_hlc: maxHlc(existing?.updated_hlc, hlc),
          deleted_at: hasAny ? null : this.nowFn(),
        };

        await this.db.note_property_values.put(updated);
        await this.persistHlcAndOutbox('property_val', `${noteId}:${propertyId}`, hlc, { ...updated });
      },
    );

    this.emitOutboxEnqueued();
    return updated;
  }

  async addNoteTag(noteId: string, label: string, color?: string): Promise<PropertyOption> {
    const option = await this.ensureTagOption(label, color);
    await this.setMultiSelectOption(noteId, SYS_PROP_TAGS_ID, option.id, true);
    return option;
  }

  async removeNoteTag(noteId: string, labelOrOptionId: string): Promise<void> {
    await this.init();
    const tagsDef = await this.db.property_definitions.get(SYS_PROP_TAGS_ID);
    const options = parsePropertyConfig(tagsDef?.config_json ?? '{}').options ?? {};
    const optId = options[labelOrOptionId] ? labelOrOptionId : tagOptionId(labelOrOptionId);
    await this.setMultiSelectOption(noteId, SYS_PROP_TAGS_ID, optId, false);
  }

  async getNoteTags(noteId: string): Promise<PropertyOption[]> {
    await this.init();
    const [tagsDef, val] = await Promise.all([
      this.db.property_definitions.get(SYS_PROP_TAGS_ID),
      this.db.note_property_values.get([noteId, SYS_PROP_TAGS_ID]),
    ]);
    if (!tagsDef || !val) return [];
    const options = parsePropertyConfig(tagsDef.config_json).options ?? {};
    const activeIds = extractActiveMultiSelectIds(val.value_json);
    const out: PropertyOption[] = [];
    for (const id of activeIds) {
      const opt = options[id];
      if (opt && !opt.deleted_hlc) {
        out.push(opt);
      }
    }
    return out;
  }

  async listPropertyValuesForNote(noteId: string): Promise<NotePropertyValueRecord[]> {
    await this.init();
    return this.db.note_property_values.where('note_id').equals(noteId).toArray();
  }

  // ==================== VIEWS & QUERIES ====================

  async createView(opts: {
    id?: string;
    database_id?: string | null;
    name: string;
    view_type: ViewType;
    filter?: ViewFilter;
    sort?: ViewSort[];
    visible_props?: string[];
    sort_order?: string;
  }): Promise<ViewRecord> {
    await this.init();
    const now = this.nowFn();
    const databaseId = opts.database_id ?? null;
    let created!: ViewRecord;

    await this.db.transaction('rw', [this.db.views, this.db.sync_outbox, this.db.sync_meta], async () => {
      const hlc = this.tickInTx();
      let sortOrder = opts.sort_order;
      if (!sortOrder) {
        const siblings = (await this.db.views.toArray()).filter(
          (v) => v.deleted_at === null && v.database_id === databaseId,
        );
        sortOrder = orderAtEnd(siblings.map((s) => s.sort_order));
      }

      created = {
        id: opts.id ?? generateUUIDv7(now),
        database_id: databaseId,
        name: opts.name,
        view_type: opts.view_type,
        filter_json: JSON.stringify(opts.filter ?? {}),
        sort_json: JSON.stringify(opts.sort ?? []),
        visible_props_json: JSON.stringify(opts.visible_props ?? []),
        sort_order: sortOrder,
        created_at: now,
        updated_hlc: hlc,
        deleted_at: null,
        deleted_hlc: null,
      };

      await this.db.views.put(created);
      await this.persistHlcAndOutbox('view', created.id, hlc, { ...created });
    });

    this.emitOutboxEnqueued();
    return created;
  }

  async updateView(
    viewId: string,
    patch: {
      name?: string;
      view_type?: ViewType;
      filter?: ViewFilter;
      sort?: ViewSort[];
      visible_props?: string[];
      sort_order?: string;
    },
  ): Promise<ViewRecord> {
    await this.init();
    let updated!: ViewRecord;

    await this.db.transaction('rw', [this.db.views, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.views.get(viewId);
      if (!existing) throw new Error(`View not found: ${viewId}`);

      const hlc = this.tickInTx();
      updated = {
        ...existing,
        name: patch.name ?? existing.name,
        view_type: patch.view_type ?? existing.view_type,
        filter_json: patch.filter !== undefined ? JSON.stringify(patch.filter) : existing.filter_json,
        sort_json: patch.sort !== undefined ? JSON.stringify(patch.sort) : existing.sort_json,
        visible_props_json:
          patch.visible_props !== undefined
            ? JSON.stringify(patch.visible_props)
            : existing.visible_props_json,
        sort_order: patch.sort_order ?? existing.sort_order,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.views.put(updated);
      await this.persistHlcAndOutbox('view', updated.id, hlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async softDeleteView(viewId: string): Promise<ViewRecord> {
    await this.init();
    let updated!: ViewRecord;

    await this.db.transaction('rw', [this.db.views, this.db.sync_outbox, this.db.sync_meta], async () => {
      const existing = await this.db.views.get(viewId);
      if (!existing) throw new Error(`View not found: ${viewId}`);

      const now = this.nowFn();
      const hlc = this.tickInTx();
      updated = {
        ...existing,
        deleted_at: now,
        deleted_hlc: hlc,
        updated_hlc: maxHlc(existing.updated_hlc, hlc),
      };

      await this.db.views.put(updated);
      await this.persistHlcAndOutbox('view', updated.id, hlc, { ...updated });
    });

    this.emitOutboxEnqueued();
    return updated;
  }

  async listViews(databaseId?: string | null): Promise<ViewRecord[]> {
    await this.init();
    const all = (await this.db.views.toArray()).filter((v) => v.deleted_at === null);
    const filtered =
      databaseId === undefined ? all : all.filter((v) => v.database_id === databaseId);
    return filtered.sort(compareBySortOrder);
  }

  async queryNotes(filter: ViewFilter = {}, sort: readonly ViewSort[] = []): Promise<NoteRecord[]> {
    await this.init();
    const [notes, folders, propertyDefinitions, propertyValues] = await Promise.all([
      this.db.notes.toArray(),
      this.db.folders.toArray(),
      this.db.property_definitions.toArray(),
      this.db.note_property_values.toArray(),
    ]);
    const folderTree = ResolveFolderTree(folders);
    return filterAndSortNotes({ notes, propertyDefinitions, propertyValues, folderTree }, filter, sort);
  }

  // ==================== REMOTE MERGE APPLY HELPERS ====================

  async applyRemoteDatabase(incoming: DatabaseRecord): Promise<DatabaseRecord> {
    await this.init();
    if (incoming.updated_hlc) this.hlc!.receive(incoming.updated_hlc);
    let merged!: DatabaseRecord;
    await this.db.transaction('rw', [this.db.databases, this.db.sync_meta], async () => {
      const existing = await this.db.databases.get(incoming.id);
      merged = mergeDatabaseRecord(existing, incoming);
      await this.db.databases.put(merged);
      await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    });
    return merged;
  }

  async applyRemoteFolder(incoming: FolderRecord): Promise<FolderRecord> {
    await this.init();
    if (incoming.updated_hlc) this.hlc!.receive(incoming.updated_hlc);
    let merged!: FolderRecord;
    await this.db.transaction('rw', [this.db.folders, this.db.sync_meta], async () => {
      const existing = await this.db.folders.get(incoming.id);
      merged = mergeFolderRecord(existing, incoming);
      await this.db.folders.put(merged);
      await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    });
    return merged;
  }

  async applyRemotePropertyDef(incoming: PropertyDefinitionRecord): Promise<PropertyDefinitionRecord> {
    await this.init();
    if (incoming.updated_hlc) this.hlc!.receive(incoming.updated_hlc);
    let merged!: PropertyDefinitionRecord;
    await this.db.transaction('rw', [this.db.property_definitions, this.db.sync_meta], async () => {
      const existing = await this.db.property_definitions.get(incoming.id);
      merged = mergePropertyDefinitionRecord(existing, incoming);
      await this.db.property_definitions.put(merged);
      await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    });
    return merged;
  }

  async applyRemoteView(incoming: ViewRecord): Promise<ViewRecord> {
    await this.init();
    if (incoming.updated_hlc) this.hlc!.receive(incoming.updated_hlc);
    let merged!: ViewRecord;
    await this.db.transaction('rw', [this.db.views, this.db.sync_meta], async () => {
      const existing = await this.db.views.get(incoming.id);
      merged = mergeViewRecord(existing, incoming);
      await this.db.views.put(merged);
      await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    });
    return merged;
  }

  async applyRemoteNoteMeta(incoming: NoteRecord): Promise<{ record: NoteRecord; revived: boolean }> {
    await this.init();
    if (incoming.updated_hlc) this.hlc!.receive(incoming.updated_hlc);
    let result!: { record: NoteRecord; revived: boolean };
    await this.db.transaction('rw', [this.db.notes, this.db.sync_meta], async () => {
      const existing = await this.db.notes.get(incoming.id);
      result = mergeNoteRecord(existing, incoming);
      await this.db.notes.put(result.record);
      await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    });
    return result;
  }

  async applyRemotePropertyValue(incoming: NotePropertyValueRecord): Promise<NotePropertyValueRecord> {
    await this.init();
    if (incoming.updated_hlc) this.hlc!.receive(incoming.updated_hlc);
    let merged!: NotePropertyValueRecord;
    await this.db.transaction('rw', [this.db.note_property_values, this.db.sync_meta], async () => {
      const existing = await this.db.note_property_values.get([
        incoming.note_id,
        incoming.property_id,
      ]);
      merged = mergePropertyValueRecord(existing, incoming);
      await this.db.note_property_values.put(merged);
      await this.db.sync_meta.put({ key: 'hlc_state', value: this.hlc!.serialize() });
    });
    return merged;
  }
}

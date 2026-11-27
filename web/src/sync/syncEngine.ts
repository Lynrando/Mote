import { SYS_PROP_TAGS_ID } from '../core/constants';
import { bytesToBase64, generateUUIDv7 } from '../core/ids';
import { parsePropertyConfig } from '../db/merge';
import {
  noteRecordToWirePayload,
  wirePayloadToNoteRecord,
  type MoteRepository,
} from '../db/repository';
import type {
  DatabaseRecord,
  FolderRecord,
  NotePropertyValueRecord,
  PropertyDefinitionRecord,
  SyncEntityType,
  SyncOutboxRecord,
  ViewRecord,
} from '../db/types';
import type { BlobStore } from './blobStore';
import {
  AuthRequiredError,
  CursorExpiredError,
  SyncApiClient,
  type BootstrapStage,
  type CrdtUpdatesRequest,
  type PullEvent,
  type PushOpPayload,
  type PushWarning,
  type SseWakeupFrame,
} from './protocol';
import { extractProjectionFromYDoc, type YjsManager } from './yjsManager';

export type SyncConnectionState =
  | 'idle'
  | 'syncing'
  | 'offline'
  | 'error'
  | 'instance_conflict'
  | 'auth_required';

export interface InstanceConflictInfo {
  localInstanceId: string;
  remoteInstanceId: string;
  serverUrl: string;
}

export type InstanceConflictResolution = 'merge' | 'replace_with_remote' | 'cancel';

export interface SyncStatusSnapshot {
  state: SyncConnectionState;
  pendingOutboxCount: number;
  pendingBlobCount: number;
  lastSyncedAt: number | null;
  lastServerSeq: number;
  sseConnected: boolean;
  lastError: string | null;
  warnings: PushWarning[];
  instanceConflict: InstanceConflictInfo | null;
  authMode: string | null;
}

export interface SyncEngineOptions {
  repo: MoteRepository;
  yjsManager: YjsManager;
  blobStore: BlobStore;
  apiClient: SyncApiClient;
  platform?: string;
  deviceName?: string;
  bootstrapPageLimit?: number;
  pullPageLimit?: number;
  pushBatchSize?: number;
  initialBackoffMs?: number;
  maxBackoffMs?: number;
  onInstanceConflict?: (info: InstanceConflictInfo) => void;
  onWarnings?: (warnings: PushWarning[]) => void;
  onNoteRevived?: (noteId: string) => void;
  onAuthRequired?: () => void;
}

const PUSH_KIND_PRIORITY: Record<SyncEntityType, number> = {
  database: 1,
  folder: 2,
  property_def: 3,
  view: 4,
  note_meta: 5,
  property_val: 6,
  note_crdt: 7,
};

function compareOutboxOrder(a: SyncOutboxRecord, b: SyncOutboxRecord): number {
  const pa = PUSH_KIND_PRIORITY[a.kind] ?? 99;
  const pb = PUSH_KIND_PRIORITY[b.kind] ?? 99;
  if (pa !== pb) return pa - pb;
  return (a.local_seq ?? 0) - (b.local_seq ?? 0);
}

function asDatabaseRecord(raw: Record<string, unknown>): DatabaseRecord {
  return {
    id: String(raw.id),
    name: String(raw.name ?? ''),
    icon: String(raw.icon ?? ''),
    description: String(raw.description ?? ''),
    sort_order: String(raw.sort_order ?? 'a0'),
    created_at: Number(raw.created_at ?? Date.now()),
    updated_hlc: String(raw.updated_hlc ?? ''),
    deleted_at: raw.deleted_at == null ? null : Number(raw.deleted_at),
    deleted_hlc: raw.deleted_hlc == null || raw.deleted_hlc === '' ? null : String(raw.deleted_hlc),
  };
}

function asFolderRecord(raw: Record<string, unknown>): FolderRecord {
  return {
    id: String(raw.id),
    parent_id: typeof raw.parent_id === 'string' && raw.parent_id.length > 0 ? raw.parent_id : null,
    name: String(raw.name ?? ''),
    icon: String(raw.icon ?? ''),
    sort_order: String(raw.sort_order ?? 'a0'),
    created_at: Number(raw.created_at ?? Date.now()),
    updated_hlc: String(raw.updated_hlc ?? ''),
    parent_hlc: String(raw.parent_hlc ?? ''),
    name_hlc: String(raw.name_hlc ?? ''),
    sort_hlc: String(raw.sort_hlc ?? ''),
    deleted_at: raw.deleted_at == null ? null : Number(raw.deleted_at),
    deleted_hlc: raw.deleted_hlc == null || raw.deleted_hlc === '' ? null : String(raw.deleted_hlc),
    revived_hlc: raw.revived_hlc == null || raw.revived_hlc === '' ? null : String(raw.revived_hlc),
  };
}

function asPropertyDefRecord(raw: Record<string, unknown>): PropertyDefinitionRecord {
  return {
    id: String(raw.id),
    database_id:
      typeof raw.database_id === 'string' && raw.database_id.length > 0 ? raw.database_id : null,
    name: String(raw.name ?? ''),
    type: String(raw.type ?? 'text') as PropertyDefinitionRecord['type'],
    config_json: typeof raw.config_json === 'string' ? raw.config_json : JSON.stringify(raw.config_json ?? {}),
    sort_order: String(raw.sort_order ?? 'a0'),
    schema_version: Number(raw.schema_version ?? 1),
    created_at: Number(raw.created_at ?? Date.now()),
    updated_hlc: String(raw.updated_hlc ?? ''),
    deleted_at: raw.deleted_at == null ? null : Number(raw.deleted_at),
    deleted_hlc: raw.deleted_hlc == null || raw.deleted_hlc === '' ? null : String(raw.deleted_hlc),
  };
}

function asViewRecord(raw: Record<string, unknown>): ViewRecord {
  return {
    id: String(raw.id),
    database_id:
      typeof raw.database_id === 'string' && raw.database_id.length > 0 ? raw.database_id : null,
    name: String(raw.name ?? ''),
    view_type: String(raw.view_type ?? 'list') as ViewRecord['view_type'],
    filter_json: typeof raw.filter_json === 'string' ? raw.filter_json : JSON.stringify(raw.filter_json ?? {}),
    sort_json: typeof raw.sort_json === 'string' ? raw.sort_json : JSON.stringify(raw.sort_json ?? []),
    visible_props_json:
      typeof raw.visible_props_json === 'string'
        ? raw.visible_props_json
        : JSON.stringify(raw.visible_props_json ?? []),
    sort_order: String(raw.sort_order ?? 'a0'),
    created_at: Number(raw.created_at ?? Date.now()),
    updated_hlc: String(raw.updated_hlc ?? ''),
    deleted_at: raw.deleted_at == null ? null : Number(raw.deleted_at),
    deleted_hlc: raw.deleted_hlc == null || raw.deleted_hlc === '' ? null : String(raw.deleted_hlc),
  };
}

function asPropertyValRecord(raw: Record<string, unknown>): NotePropertyValueRecord {
  return {
    note_id: String(raw.note_id),
    property_id: String(raw.property_id),
    value_type: String(raw.value_type ?? 'text') as NotePropertyValueRecord['value_type'],
    value_json: typeof raw.value_json === 'string' ? raw.value_json : JSON.stringify(raw.value_json ?? null),
    updated_hlc: String(raw.updated_hlc ?? ''),
    deleted_at: raw.deleted_at == null ? null : Number(raw.deleted_at),
  };
}

export class SyncEngine {
  readonly repo: MoteRepository;
  readonly yjsManager: YjsManager;
  readonly blobStore: BlobStore;
  readonly apiClient: SyncApiClient;

  private readonly platform: string;
  private readonly deviceName: string;
  private readonly bootstrapPageLimit: number;
  private readonly pullPageLimit: number;
  private readonly pushBatchSize: number;
  private readonly initialBackoffMs: number;
  private readonly maxBackoffMs: number;

  private readonly onInstanceConflict?: (info: InstanceConflictInfo) => void;
  private readonly onWarnings?: (warnings: PushWarning[]) => void;
  private readonly onNoteRevived?: (noteId: string) => void;
  private readonly onAuthRequired?: () => void;

  private readonly statusListeners = new Set<(status: SyncStatusSnapshot) => void>();
  private status: SyncStatusSnapshot = {
    state: 'idle',
    pendingOutboxCount: 0,
    pendingBlobCount: 0,
    lastSyncedAt: null,
    lastServerSeq: 0,
    sseConnected: false,
    lastError: null,
    warnings: [],
    instanceConflict: null,
    authMode: null,
  };

  private running = false;
  private syncInFlight: Promise<void> | null = null;
  private sseAbort: AbortController | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private pushDebounceTimer: ReturnType<typeof setTimeout> | null = null;
  private currentBackoffMs: number;
  private unsubOutbox: (() => void) | null = null;
  private unsubCrdt: (() => void) | null = null;
  private unsubBlob: (() => void) | null = null;
  private onlineHandler: (() => void) | null = null;
  private visibilityHandler: (() => void) | null = null;

  constructor(options: SyncEngineOptions) {
    this.repo = options.repo;
    this.yjsManager = options.yjsManager;
    this.blobStore = options.blobStore;
    this.apiClient = options.apiClient;
    this.platform = options.platform ?? 'web';
    this.deviceName = options.deviceName ?? 'Mote Browser';
    this.bootstrapPageLimit = options.bootstrapPageLimit ?? 500;
    this.pullPageLimit = options.pullPageLimit ?? 500;
    this.pushBatchSize = options.pushBatchSize ?? 200;
    this.initialBackoffMs = options.initialBackoffMs ?? 1000;
    this.maxBackoffMs = options.maxBackoffMs ?? 30_000;
    this.currentBackoffMs = this.initialBackoffMs;
    this.onInstanceConflict = options.onInstanceConflict;
    this.onWarnings = options.onWarnings;
    this.onNoteRevived = options.onNoteRevived;
    this.onAuthRequired = options.onAuthRequired;
  }

  getStatus(): SyncStatusSnapshot {
    return { ...this.status };
  }

  onStatusChange(listener: (status: SyncStatusSnapshot) => void): () => void {
    this.statusListeners.add(listener);
    listener(this.getStatus());
    return () => this.statusListeners.delete(listener);
  }

  private patchStatus(patch: Partial<SyncStatusSnapshot>): void {
    this.status = { ...this.status, ...patch };
    const snap = this.getStatus();
    for (const fn of this.statusListeners) {
      fn(snap);
    }
  }

  private async refreshCounters(): Promise<void> {
    const [pendingOutboxCount, pendingBlobCount, lastSeqStr] = await Promise.all([
      this.repo.db.sync_outbox.count(),
      this.blobStore.countPendingBlobs(),
      this.repo.getSyncMeta('last_server_seq'),
    ]);
    this.patchStatus({
      pendingOutboxCount,
      pendingBlobCount,
      lastServerSeq: Number(lastSeqStr ?? '0'),
    });
  }

  start(): void {
    if (this.running) return;
    this.running = true;

    this.unsubOutbox = this.repo.onOutboxEnqueued(() => {
      void this.refreshCounters();
      this.scheduleDebouncedSync();
    });
    this.unsubCrdt = this.yjsManager.onCrdtQueued(() => {
      void this.refreshCounters();
      this.scheduleDebouncedSync();
    });
    this.unsubBlob = this.blobStore.onBlobQueued(() => {
      void this.refreshCounters();
      this.scheduleDebouncedSync();
    });

    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      this.onlineHandler = () => {
        this.currentBackoffMs = this.initialBackoffMs;
        void this.syncOnce().then(() => {
          if (this.running && !this.status.sseConnected) {
            this.connectSse();
          }
        });
      };
      window.addEventListener('online', this.onlineHandler);
    }

    if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
      this.visibilityHandler = () => {
        if (document.visibilityState === 'visible') {
          void this.syncOnce();
        }
      };
      document.addEventListener('visibilitychange', this.visibilityHandler);
    }

    void this.syncOnce().then(() => {
      if (this.running && this.status.state !== 'instance_conflict' && this.status.state !== 'auth_required') {
        this.connectSse();
      }
    });
  }

  stop(): void {
    this.running = false;
    if (this.sseAbort) {
      this.sseAbort.abort();
      this.sseAbort = null;
    }
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.pushDebounceTimer !== null) {
      clearTimeout(this.pushDebounceTimer);
      this.pushDebounceTimer = null;
    }
    this.unsubOutbox?.();
    this.unsubOutbox = null;
    this.unsubCrdt?.();
    this.unsubCrdt = null;
    this.unsubBlob?.();
    this.unsubBlob = null;

    if (this.onlineHandler && typeof window !== 'undefined') {
      window.removeEventListener('online', this.onlineHandler);
      this.onlineHandler = null;
    }
    if (this.visibilityHandler && typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', this.visibilityHandler);
      this.visibilityHandler = null;
    }
    this.patchStatus({ sseConnected: false });
  }

  private scheduleDebouncedSync(): void {
    if (!this.running) return;
    if (this.status.state === 'instance_conflict' || this.status.state === 'auth_required') return;
    if (this.pushDebounceTimer !== null) return;
    this.pushDebounceTimer = setTimeout(() => {
      this.pushDebounceTimer = null;
      void this.syncOnce();
    }, 150);
  }

  /**
   * Executes one full synchronization cycle (serialized via `syncInFlight`).
   * Handles instance fingerprint verification, first-time two-island merge,
   * dependency-ordered push, incremental pull, 410 Gone recovery, and CAS blob uploads.
   */
  async syncOnce(signal?: AbortSignal): Promise<void> {
    if (this.syncInFlight) {
      return this.syncInFlight;
    }
    this.syncInFlight = this.doSyncOnce(signal).finally(() => {
      this.syncInFlight = null;
    });
    return this.syncInFlight;
  }

  private async doSyncOnce(signal?: AbortSignal): Promise<void> {
    await this.repo.init();
    await this.refreshCounters();

    if (typeof navigator !== 'undefined' && navigator.onLine === false) {
      this.patchStatus({ state: 'offline' });
      return;
    }

    this.patchStatus({ state: 'syncing', lastError: null });

    try {
      const meta = await this.apiClient.getMeta(signal);
      this.patchStatus({ authMode: meta.auth_mode });

      if (meta.auth_required) {
        const token = await this.repo.getSyncMeta('auth_token');
        if (!token) {
          this.patchStatus({ state: 'auth_required', lastError: 'Authentication required' });
          this.onAuthRequired?.();
          return;
        }
      }

      const localInstanceId = await this.repo.getSyncMeta('server_instance_id');
      if (localInstanceId && localInstanceId !== meta.instance_id) {
        const conflict: InstanceConflictInfo = {
          localInstanceId,
          remoteInstanceId: meta.instance_id,
          serverUrl: this.apiClient.getBaseUrl(),
        };
        this.patchStatus({
          state: 'instance_conflict',
          instanceConflict: conflict,
          sseConnected: false,
        });
        this.sseAbort?.abort();
        this.onInstanceConflict?.(conflict);
        return;
      }

      if (!localInstanceId) {
        // Pure-local first bind to server: perform lossless Two-Island Merge (Pull -> Push -> Blobs -> Bind)
        await this.performTwoIslandFirstBind(meta.instance_id, signal);
      } else {
        // Normal incremental cycle: Push local outbox -> Pull remote changes -> Sync pending blobs
        await this.pushOutbox(signal);
        await this.pullIncremental(signal);
        await this.blobStore.syncPendingBlobs(this.apiClient, signal);
      }

      this.currentBackoffMs = this.initialBackoffMs;
      await this.refreshCounters();
      this.patchStatus({
        state: 'idle',
        lastSyncedAt: Date.now(),
        lastError: null,
        instanceConflict: null,
      });
    } catch (err) {
      if (err instanceof AuthRequiredError) {
        this.patchStatus({ state: 'auth_required', lastError: err.message });
        this.onAuthRequired?.();
        return;
      }
      const message = err instanceof Error ? err.message : String(err);
      const isOffline =
        (typeof navigator !== 'undefined' && navigator.onLine === false) ||
        message.toLowerCase().includes('failed to fetch') ||
        message.toLowerCase().includes('network');
      this.patchStatus({
        state: isOffline ? 'offline' : 'error',
        lastError: message,
      });
    }
  }

  /**
   * Resolves a server instance fingerprint conflict after the user chooses an action in UI.
   */
  async resolveInstanceConflict(
    resolution: InstanceConflictResolution,
    signal?: AbortSignal,
  ): Promise<void> {
    const conflict = this.status.instanceConflict;
    if (!conflict) return;

    if (resolution === 'cancel') {
      this.patchStatus({ state: 'idle' });
      return;
    }

    if (resolution === 'replace_with_remote') {
      const db = this.repo.db;
      await db.transaction(
        'rw',
        [
          db.databases,
          db.folders,
          db.property_definitions,
          db.views,
          db.notes,
          db.note_property_values,
          db.note_yjs_states,
          db.sync_outbox,
          db.sync_meta,
        ],
        async () => {
          await Promise.all([
            db.databases.clear(),
            db.folders.clear(),
            db.property_definitions.clear(),
            db.views.clear(),
            db.notes.clear(),
            db.note_property_values.clear(),
            db.note_yjs_states.clear(),
            db.sync_outbox.clear(),
          ]);
          await db.sync_meta.delete('server_instance_id');
          await db.sync_meta.put({ key: 'last_server_seq', value: '0' });
        },
      );
      // Re-seed built-in Tags property
      await this.repo.init();
      await this.performTwoIslandFirstBind(conflict.remoteInstanceId, signal);
    } else if (resolution === 'merge') {
      await this.repo.deleteSyncMeta('server_instance_id');
      await this.repo.setSyncMeta('last_server_seq', '0');
      await this.performTwoIslandFirstBind(conflict.remoteInstanceId, signal);
    }

    await this.refreshCounters();
    this.patchStatus({
      state: 'idle',
      instanceConflict: null,
      lastSyncedAt: Date.now(),
      lastError: null,
    });
    if (this.running) {
      this.connectSse();
    }
  }

  private async performTwoIslandFirstBind(
    remoteInstanceId: string,
    signal?: AbortSignal,
  ): Promise<void> {
    const deviceId = await this.repo.getDeviceId();
    await this.apiClient.registerDevice(
      {
        device_id: deviceId,
        name: this.deviceName,
        platform: this.platform,
      },
      signal,
    );

    // Snapshot existing local island records BEFORE bootstrap so we know what existed locally
    const db = this.repo.db;
    const [
      localDbs,
      localFolders,
      localPropDefs,
      localViews,
      localNotes,
      localPropVals,
    ] = await Promise.all([
      db.databases.toArray(),
      db.folders.toArray(),
      db.property_definitions.toArray(),
      db.views.toArray(),
      db.notes.toArray(),
      db.note_property_values.toArray(),
    ]);

    // Step 1: Pull remote state first via bootstrap + catch-up pull (lossless merge into local Dexie)
    const { remoteNoteIds } = await this.runBootstrap(signal);

    // If any local note also existed remotely, pull its remote CRDT so Y.applyUpdate merges the union
    for (const localNote of localNotes) {
      if (remoteNoteIds.has(localNote.id)) {
        await this.yjsManager.pullNoteCrdt(localNote.id, this.apiClient, signal);
      }
    }

    // Step 2: Enqueue all local island entities (merged state) + full Yjs state for local notes
    await this.enqueueLocalIslandSnapshot({
      localDatabaseIds: localDbs.map((d) => d.id),
      localFolderIds: localFolders.map((f) => f.id),
      localPropDefIds: localPropDefs
        .filter((p) => {
          if (p.id !== SYS_PROP_TAGS_ID) return true;
          const opts = parsePropertyConfig(p.config_json).options ?? {};
          return Object.keys(opts).length > 0;
        })
        .map((p) => p.id),
      localViewIds: localViews.map((v) => v.id),
      localNoteIds: localNotes.map((n) => n.id),
      localPropValKeys: localPropVals.map((v) => [v.note_id, v.property_id] as [string, string]),
    });

    // Push merged local outbox & CRDT states to remote
    await this.pushOutbox(signal);

    // Step 3: Upload missing pending blobs
    await this.blobStore.syncPendingBlobs(this.apiClient, signal);

    // Step 4: Bind server instance ID
    await this.repo.setSyncMeta('server_instance_id', remoteInstanceId);
  }

  private async enqueueLocalIslandSnapshot(ids: {
    localDatabaseIds: string[];
    localFolderIds: string[];
    localPropDefIds: string[];
    localViewIds: string[];
    localNoteIds: string[];
    localPropValKeys: Array<[string, string]>;
  }): Promise<void> {
    const db = this.repo.db;
    const existingOutbox = await db.sync_outbox.toArray();
    const queuedKeys = new Set(existingOutbox.map((o) => `${o.kind}:${o.entity_id}`));
    const now = Date.now();
    const toAdd: SyncOutboxRecord[] = [];

    for (const id of ids.localDatabaseIds) {
      if (queuedKeys.has(`database:${id}`)) continue;
      const rec = await db.databases.get(id);
      if (rec) {
        toAdd.push({
          op_id: generateUUIDv7(now),
          kind: 'database',
          entity_id: rec.id,
          hlc: rec.updated_hlc,
          payload: { ...rec },
          created_at: now,
        });
      }
    }

    for (const id of ids.localFolderIds) {
      if (queuedKeys.has(`folder:${id}`)) continue;
      const rec = await db.folders.get(id);
      if (rec) {
        toAdd.push({
          op_id: generateUUIDv7(now),
          kind: 'folder',
          entity_id: rec.id,
          hlc: rec.updated_hlc,
          payload: { ...rec },
          created_at: now,
        });
      }
    }

    for (const id of ids.localPropDefIds) {
      if (queuedKeys.has(`property_def:${id}`)) continue;
      const rec = await db.property_definitions.get(id);
      if (rec) {
        toAdd.push({
          op_id: generateUUIDv7(now),
          kind: 'property_def',
          entity_id: rec.id,
          hlc: rec.updated_hlc,
          payload: { ...rec },
          created_at: now,
        });
      }
    }

    for (const id of ids.localViewIds) {
      if (queuedKeys.has(`view:${id}`)) continue;
      const rec = await db.views.get(id);
      if (rec) {
        toAdd.push({
          op_id: generateUUIDv7(now),
          kind: 'view',
          entity_id: rec.id,
          hlc: rec.updated_hlc,
          payload: { ...rec },
          created_at: now,
        });
      }
    }

    for (const id of ids.localNoteIds) {
      const rec = await db.notes.get(id);
      if (rec && !queuedKeys.has(`note_meta:${id}`)) {
        toAdd.push({
          op_id: generateUUIDv7(now),
          kind: 'note_meta',
          entity_id: rec.id,
          hlc: rec.updated_hlc,
          payload: noteRecordToWirePayload(rec),
          created_at: now,
        });
      }

      if (!queuedKeys.has(`note_crdt:${id}`)) {
        const fullYjs = await this.yjsManager.encodeFullNoteState(id);
        if (fullYjs && fullYjs.byteLength > 0 && rec) {
          const opId = generateUUIDv7(now);
          const hlc = await this.repo.tickHlc();
          const openSession = this.yjsManager.getOpenSession(id);
          const extracted = openSession ? extractProjectionFromYDoc(openSession.ydoc) : null;
          toAdd.push({
            op_id: opId,
            kind: 'note_crdt',
            entity_id: id,
            hlc,
            payload: {
              op_id: opId,
              update_b64: bytesToBase64(fullYjs),
              projection: {
                title: rec.title,
                plain_text: extracted?.plainText ?? rec.plain_text,
                excerpt: extracted?.excerpt ?? rec.excerpt,
                cover_blob_hash: extracted?.coverBlobHash ?? rec.cover_blob_hash,
                blob_hashes: extracted?.blobHashes ?? [],
                hlc,
              },
            },
            created_at: now,
          });
        }
      }
    }

    for (const [noteId, propId] of ids.localPropValKeys) {
      const entityId = `${noteId}:${propId}`;
      if (queuedKeys.has(`property_val:${entityId}`)) continue;
      const rec = await db.note_property_values.get([noteId, propId]);
      if (rec) {
        toAdd.push({
          op_id: generateUUIDv7(now),
          kind: 'property_val',
          entity_id: entityId,
          hlc: rec.updated_hlc,
          payload: { ...rec },
          created_at: now,
        });
      }
    }

    if (toAdd.length > 0) {
      await db.sync_outbox.bulkAdd(toAdd);
    }
  }

  /**
   * Paginates GET /api/v1/sync/bootstrap across stages:
   * databases -> folders -> property_definitions -> views -> notes -> note_property_values,
   * then catches up via GET /api/v1/sync/pull?since=bootstrap_seq.
   */
  async runBootstrap(signal?: AbortSignal): Promise<{ bootstrapSeq: number; remoteNoteIds: Set<string> }> {
    let stage: BootstrapStage | undefined = 'databases';
    let afterId = '';
    let bootstrapSeq = 0;
    let firstPage = true;
    const remoteNoteIds = new Set<string>();

    while (stage) {
      const res = await this.apiClient.bootstrap(
        { stage, after_id: afterId, limit: this.bootstrapPageLimit },
        signal,
      );

      if (firstPage) {
        bootstrapSeq = res.bootstrap_seq;
        firstPage = false;
      }

      for (const item of res.items) {
        if (res.stage === 'notes' && typeof item.id === 'string') {
          remoteNoteIds.add(item.id);
        }
        await this.applyBootstrapItem(res.stage, item);
      }

      if (!res.has_more || !res.next_stage) {
        break;
      }
      stage = res.next_stage;
      afterId = res.next_after_id;
    }

    await this.repo.setSyncMeta('last_server_seq', String(bootstrapSeq));
    this.patchStatus({ lastServerSeq: bootstrapSeq });

    // Catch up any mutations committed while bootstrap pagination was in flight
    await this.pullIncremental(signal, false);
    return { bootstrapSeq, remoteNoteIds };
  }

  private async applyBootstrapItem(
    stage: BootstrapStage,
    item: Record<string, unknown>,
  ): Promise<void> {
    switch (stage) {
      case 'databases':
        await this.repo.applyRemoteDatabase(asDatabaseRecord(item));
        break;
      case 'folders':
        await this.repo.applyRemoteFolder(asFolderRecord(item));
        break;
      case 'property_definitions':
        await this.repo.applyRemotePropertyDef(asPropertyDefRecord(item));
        break;
      case 'views':
        await this.repo.applyRemoteView(asViewRecord(item));
        break;
      case 'notes': {
        const res = await this.repo.applyRemoteNoteMeta(wirePayloadToNoteRecord(item));
        if (res.revived) this.onNoteRevived?.(res.record.id);
        break;
      }
      case 'note_property_values':
        await this.repo.applyRemotePropertyValue(asPropertyValRecord(item));
        break;
    }
  }

  /**
   * Flushes `sync_outbox` in strict dependency order:
   * databases -> folders -> property_defs -> views -> notes -> property_vals -> note_crdt.
   */
  async pushOutbox(signal?: AbortSignal): Promise<PushWarning[]> {
    await this.yjsManager.flushAll();
    const allOps = await this.repo.db.sync_outbox.toArray();
    if (allOps.length === 0) return [];

    allOps.sort(compareOutboxOrder);

    const metaOps = allOps.filter((op) => op.kind !== 'note_crdt');
    const crdtOps = allOps.filter((op) => op.kind === 'note_crdt');
    const collectedWarnings: PushWarning[] = [];

    for (let i = 0; i < metaOps.length; i += this.pushBatchSize) {
      const batch = metaOps.slice(i, i + this.pushBatchSize);
      const wireOps: PushOpPayload[] = batch.map((op) => ({
        op_id: op.op_id,
        entity_type: op.kind,
        entity_id: op.entity_id,
        hlc: op.hlc,
        payload: op.payload,
      }));

      const res = await this.apiClient.push(wireOps, signal);
      const acceptedIds = new Set(res.accepted.map((a) => a.op_id));
      const seqsToDelete = batch
        .filter((op) => acceptedIds.has(op.op_id) && op.local_seq !== undefined)
        .map((op) => op.local_seq!);

      if (seqsToDelete.length > 0) {
        await this.repo.db.sync_outbox.bulkDelete(seqsToDelete);
      }

      if (res.warnings && res.warnings.length > 0) {
        collectedWarnings.push(...res.warnings);
      }
    }

    if (collectedWarnings.length > 0) {
      this.patchStatus({ warnings: collectedWarnings });
      this.onWarnings?.(collectedWarnings);
    }

    for (const op of crdtOps) {
      const req = op.payload as unknown as CrdtUpdatesRequest;
      const res = await this.apiClient.postCrdtUpdate(op.entity_id, req, signal);

      if (op.local_seq !== undefined) {
        await this.repo.db.sync_outbox.delete(op.local_seq);
      }

      const note = await this.repo.db.notes.get(op.entity_id);
      if (note && res.crdt_seq > note.last_crdt_seq) {
        await this.repo.db.notes.update(op.entity_id, { last_crdt_seq: res.crdt_seq });
      }

      const remainingForNote = await this.repo.db.sync_outbox
        .where('entity_id')
        .equals(op.entity_id)
        .filter((o) => o.kind === 'note_crdt')
        .count();

      if (remainingForNote === 0) {
        const yjsState = await this.repo.db.note_yjs_states.get(op.entity_id);
        if (yjsState) {
          await this.repo.db.note_yjs_states.update(op.entity_id, { local_dirty: 0 });
        }
      }

      if (res.should_compact) {
        await this.yjsManager.compactNote(op.entity_id, res.crdt_seq, this.apiClient, { signal });
      }
    }

    return collectedWarnings;
  }

  /**
   * Pulls incremental events since `last_server_seq`.
   * Automatically recovers from `410 Gone` via non-destructive `runBootstrap()`.
   */
  async pullIncremental(
    signal?: AbortSignal,
    allowBootstrapRecovery: boolean = true,
  ): Promise<number> {
    let since = Number((await this.repo.getSyncMeta('last_server_seq')) ?? '0');
    let appliedCount = 0;

    try {
      while (true) {
        const res = await this.apiClient.pull(since, this.pullPageLimit, signal);
        for (const ev of res.events) {
          await this.applyPullEvent(ev, signal);
          appliedCount += 1;
        }

        if (res.next_seq > since) {
          since = res.next_seq;
          await this.repo.setSyncMeta('last_server_seq', String(since));
          this.patchStatus({ lastServerSeq: since });
        }

        if (!res.has_more) {
          break;
        }
      }
    } catch (err) {
      if (err instanceof CursorExpiredError && allowBootstrapRecovery) {
        await this.runBootstrap(signal);
        await this.pushOutbox(signal);
        return appliedCount;
      }
      throw err;
    }

    return appliedCount;
  }

  private async applyPullEvent(ev: PullEvent, signal?: AbortSignal): Promise<void> {
    if (ev.kind === 'crdt_notice') {
      const noteId = String(ev.payload.note_id ?? ev.entity_id);
      if (this.yjsManager.isNoteOpen(noteId)) {
        await this.yjsManager.pullNoteCrdt(noteId, this.apiClient, signal);
      }
      return;
    }

    switch (ev.entity_type) {
      case 'database':
        await this.repo.applyRemoteDatabase(asDatabaseRecord(ev.payload));
        break;
      case 'folder':
        await this.repo.applyRemoteFolder(asFolderRecord(ev.payload));
        break;
      case 'property_def':
        await this.repo.applyRemotePropertyDef(asPropertyDefRecord(ev.payload));
        break;
      case 'view':
        await this.repo.applyRemoteView(asViewRecord(ev.payload));
        break;
      case 'note_meta': {
        const res = await this.repo.applyRemoteNoteMeta(wirePayloadToNoteRecord(ev.payload));
        if (res.revived) this.onNoteRevived?.(res.record.id);
        break;
      }
      case 'property_val':
        await this.repo.applyRemotePropertyValue(asPropertyValRecord(ev.payload));
        break;
      case 'note_crdt': {
        const noteId = String(ev.payload.note_id ?? ev.entity_id);
        if (this.yjsManager.isNoteOpen(noteId)) {
          await this.yjsManager.pullNoteCrdt(noteId, this.apiClient, signal);
        }
        break;
      }
    }
  }

  private connectSse(): void {
    if (!this.running) return;
    if (this.sseAbort) {
      this.sseAbort.abort();
    }
    const controller = new AbortController();
    this.sseAbort = controller;

    void (async () => {
      try {
        const [deviceId, lastSeqStr] = await Promise.all([
          this.repo.getDeviceId(),
          this.repo.getSyncMeta('last_server_seq'),
        ]);
        const since = Number(lastSeqStr ?? '0');

        await this.apiClient.openEventStream({
          since,
          signal: controller.signal,
          onConnected: () => {
            this.currentBackoffMs = this.initialBackoffMs;
            this.patchStatus({ sseConnected: true });
          },
          onEvent: (frame: SseWakeupFrame) => {
            if (frame.origin_device_id && frame.origin_device_id === deviceId) {
              return;
            }
            void this.handleSseFrame(frame);
          },
        });
      } catch (err) {
        if (controller.signal.aborted) return;
        if (err instanceof AuthRequiredError) {
          this.patchStatus({ sseConnected: false, state: 'auth_required', lastError: err.message });
          this.onAuthRequired?.();
          return;
        }
      } finally {
        if (this.sseAbort === controller) {
          this.sseAbort = null;
        }
        this.patchStatus({ sseConnected: false });
        if (this.running && !controller.signal.aborted) {
          this.scheduleSseReconnect();
        }
      }
    })();
  }

  private async handleSseFrame(frame: SseWakeupFrame): Promise<void> {
    if (
      (frame.kind === 'crdt' || frame.kind === 'crdt_notice' || frame.entity_type === 'note_crdt') &&
      this.yjsManager.isNoteOpen(frame.entity_id)
    ) {
      try {
        await this.yjsManager.pullNoteCrdt(frame.entity_id, this.apiClient);
      } catch {
        // Will retry on next incremental pull
      }
    }
    await this.syncOnce();
  }

  private scheduleSseReconnect(): void {
    if (!this.running || this.reconnectTimer !== null) return;
    const delay = this.currentBackoffMs;
    this.currentBackoffMs = Math.min(this.maxBackoffMs, this.currentBackoffMs * 2);
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      if (!this.running) return;
      void this.syncOnce().then(() => {
        if (this.running && this.status.state !== 'instance_conflict' && this.status.state !== 'auth_required') {
          this.connectSse();
        }
      });
    }, delay);
  }
}

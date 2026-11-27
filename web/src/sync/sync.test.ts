import { afterEach, describe, expect, it, vi } from 'vitest';
import * as Y from 'yjs';
import { SYS_DEFAULT_DATABASE_ID, SYS_PROP_TAGS_ID, tagOptionId } from '../core/constants';
import { bytesToBase64, sha256Hex } from '../core/ids';
import { MoteRepository, createMoteDB, type MoteDB } from '../db';
import {
  BlobStore,
  SyncApiClient,
  SyncEngine,
  YjsManager,
  type BootstrapResponse,
  type InstanceConflictInfo,
  type PullEvent,
  type PushOpPayload,
  type PushWarning,
  type SseWakeupFrame,
} from './index';

let dbCounter = 0;
const openDbs: MoteDB[] = [];

function createHarness(fetchImpl: typeof fetch, opts?: { onInstanceConflict?: (c: InstanceConflictInfo) => void; onWarnings?: (w: PushWarning[]) => void; onNoteRevived?: (id: string) => void }) {
  const db = createMoteDB(`mote_sync_test_${Date.now()}_${++dbCounter}`);
  openDbs.push(db);
  const repo = new MoteRepository(db);
  const yjsManager = new YjsManager(repo, { debounceMs: 15 });
  const blobStore = new BlobStore(db);
  const apiClient = new SyncApiClient({
    baseUrl: 'http://127.0.0.1:5230',
    getDeviceId: () => repo.getDeviceId(),
    getAuthToken: () => repo.getSyncMeta('auth_token'),
    fetchImpl,
  });
  const engine = new SyncEngine({
    repo,
    yjsManager,
    blobStore,
    apiClient,
    onInstanceConflict: opts?.onInstanceConflict,
    onWarnings: opts?.onWarnings,
    onNoteRevived: opts?.onNoteRevived,
  });
  return { db, repo, yjsManager, blobStore, apiClient, engine };
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

afterEach(async () => {
  while (openDbs.length > 0) {
    const db = openDbs.pop()!;
    db.close();
    await db.delete();
  }
});

describe('sync/SyncEngine, YjsManager, SSE & BlobStore', () => {
  it('executes full two-island first bind (bootstrap stage order -> dependency push -> blob dedup -> bind instance_id)', async () => {
    const callLog: string[] = [];
    const pushedBatches: PushOpPayload[][] = [];
    const uploadedBlobs: string[] = [];
    const crdtUploadedNoteIds: string[] = [];
    let observedDeviceHeader: string | null = null;
    let observedAuthHeader: string | null = null;

    const remoteNoteId = '019a3f2c-0000-7000-8000-000000000100';
    const remoteFolderId = '019a3f2c-0000-7000-8000-000000000200';
    const remoteTagId = tagOptionId('远端标签');

    const mockFetch: typeof fetch = async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString());
      const headers = new Headers(init?.headers);
      observedDeviceHeader = headers.get('X-Mote-Device-Id');
      observedAuthHeader = headers.get('Authorization');
      callLog.push(`${init?.method ?? 'GET'} ${url.pathname}${url.search}`);

      if (url.pathname === '/api/v1/meta') {
        return jsonResponse({
          instance_id: 'inst-server-001',
          protocol_version: 1,
          auth_mode: 'none',
          auth_required: false,
          latest_server_seq: 10,
          min_available_seq: 1,
          max_blob_bytes: 50 * 1024 * 1024,
        });
      }

      if (url.pathname === '/api/v1/devices/register') {
        return jsonResponse({ ok: true, server_time_ms: Date.now() });
      }

      if (url.pathname === '/api/v1/sync/bootstrap') {
        const stage = (url.searchParams.get('stage') ?? 'databases') as BootstrapResponse['stage'];
        const pages: Record<BootstrapResponse['stage'], BootstrapResponse> = {
          databases: {
            bootstrap_seq: 10,
            stage: 'databases',
            items: [
              {
                id: SYS_DEFAULT_DATABASE_ID,
                name: '远端数据表',
                icon: '⊞',
                description: '',
                sort_order: 'a0',
                created_at: 1764201600000,
                updated_hlc: '1764201600001-0000-99999999',
                deleted_at: null,
                deleted_hlc: null,
              },
            ],
            next_stage: 'folders',
            next_after_id: '',
            has_more: true,
          },
          folders: {
            bootstrap_seq: 10,
            stage: 'folders',
            items: [
              {
                id: remoteFolderId,
                parent_id: null,
                name: '远端目录',
                icon: '',
                sort_order: 'a0',
                created_at: 1764201600000,
                updated_hlc: '1764201600002-0000-99999999',
                parent_hlc: '1764201600002-0000-99999999',
                name_hlc: '1764201600002-0000-99999999',
                sort_hlc: '1764201600002-0000-99999999',
                deleted_at: null,
                deleted_hlc: null,
                revived_hlc: null,
              },
            ],
            next_stage: 'property_definitions',
            next_after_id: '',
            has_more: true,
          },
          property_definitions: {
            bootstrap_seq: 10,
            stage: 'property_definitions',
            items: [
              {
                id: SYS_PROP_TAGS_ID,
                database_id: null,
                name: 'Tags',
                type: 'multi_select',
                config_json: JSON.stringify({
                  options: {
                    [remoteTagId]: {
                      id: remoteTagId,
                      label: '远端标签',
                      color: 'blue',
                      order: 'a0',
                      updated_hlc: '1764201600003-0000-99999999',
                    },
                  },
                }),
                sort_order: 'a0',
                schema_version: 1,
                created_at: 1764201600000,
                updated_hlc: '1764201600003-0000-99999999',
                deleted_at: null,
                deleted_hlc: null,
              },
            ],
            next_stage: 'views',
            next_after_id: '',
            has_more: true,
          },
          views: {
            bootstrap_seq: 10,
            stage: 'views',
            items: [],
            next_stage: 'notes',
            next_after_id: '',
            has_more: true,
          },
          notes: {
            bootstrap_seq: 10,
            stage: 'notes',
            items: [
              {
                id: remoteNoteId,
                folder_id: remoteFolderId,
                database_id: null,
                placement_hlc: '1764201600004-0000-99999999',
                title: '远端笔记',
                title_hlc: '1764201600004-0000-99999999',
                plain_text: '来自远端服务器',
                excerpt: '来自远端服务器',
                cover_blob_hash: '',
                projection_hlc: '1764201600004-0000-99999999',
                pinned: true,
                pinned_hlc: '1764201600004-0000-99999999',
                created_at: 1764201600000,
                updated_hlc: '1764201600004-0000-99999999',
                deleted_at: null,
                deleted_hlc: null,
                revived_hlc: null,
              },
            ],
            next_stage: 'note_property_values',
            next_after_id: '',
            has_more: true,
          },
          note_property_values: {
            bootstrap_seq: 10,
            stage: 'note_property_values',
            items: [],
            next_stage: '',
            next_after_id: '',
            has_more: false,
          },
        };
        return jsonResponse(pages[stage]);
      }

      if (url.pathname === '/api/v1/sync/pull') {
        return jsonResponse({ events: [], next_seq: 10, has_more: false });
      }

      if (url.pathname === '/api/v1/sync/push') {
        const body = JSON.parse(String(init?.body)) as { ops: PushOpPayload[] };
        pushedBatches.push(body.ops);
        return jsonResponse({
          accepted: body.ops.map((op, idx) => ({ op_id: op.op_id, server_seq: 11 + idx })),
          latest_server_seq: 10 + body.ops.length,
        });
      }

      if (url.pathname.endsWith('/crdt/updates')) {
        const noteId = url.pathname.split('/')[4]!;
        crdtUploadedNoteIds.push(noteId);
        return jsonResponse({
          server_seq: 30,
          crdt_seq: 30,
          updates_since_snapshot: 1,
          should_compact: false,
        });
      }

      if (url.pathname === '/api/v1/blobs/exists') {
        const body = JSON.parse(String(init?.body)) as { hashes: string[] };
        return jsonResponse({ existing: [], missing: body.hashes });
      }

      if (url.pathname.startsWith('/api/v1/blobs/') && init?.method === 'PUT') {
        const sha = url.pathname.split('/').pop()!;
        uploadedBlobs.push(sha);
        return jsonResponse({
          sha256: sha,
          size_bytes: 5,
          mime_type: 'image/png',
          storage_id: 'local',
        });
      }

      return jsonResponse({ error: 'not_found' }, 404);
    };

    const { db, repo, yjsManager, blobStore, engine } = createHarness(mockFetch);
    await repo.setSyncMeta('auth_token', 'mote_tok_test');

    // Create pure-local island data before ever connecting to server
    await repo.enableDefaultDatabase({ name: '本地数据表' });
    const localFolder = await repo.createFolder({ name: '本地目录' });
    const localNote = await repo.createNote({ title: '本地离线笔记', folder_id: localFolder.id });
    await repo.addNoteTag(localNote.id, '本地标签');
    const session = await yjsManager.openNote(localNote.id);
    const para = new Y.XmlElement('paragraph');
    para.insert(0, [new Y.XmlText('离线正文内容')]);
    session.ydoc.getXmlFragment('content').insert(0, [para]);
    await session.flush();
    await session.release();

    const savedBlob = await blobStore.saveLocalBlob(new Uint8Array([1, 2, 3, 4, 5]), {
      mimeType: 'image/png',
    });

    await engine.syncOnce();

    // Verify headers
    expect(observedDeviceHeader).toBe(await repo.getDeviceId());
    expect(observedAuthHeader).toBe('Bearer mote_tok_test');

    // Verify instance_id bound & both islands merged cleanly
    expect(await repo.getSyncMeta('server_instance_id')).toBe('inst-server-001');
    const allNotes = await repo.listNotes();
    expect(allNotes.map((n) => n.title).sort()).toEqual(['本地离线笔记', '远端笔记']);
    const remoteNoteLocal = await repo.getNote(remoteNoteId);
    expect(remoteNoteLocal?.pinned).toBe(1);

    // Verify bootstrap queried all 6 stages in strict order
    const bootstrapStages = callLog
      .filter((c) => c.includes('/api/v1/sync/bootstrap'))
      .map((c) => new URL(`http://x${c.split(' ')[1]}`).searchParams.get('stage'));
    expect(bootstrapStages).toEqual([
      'databases',
      'folders',
      'property_definitions',
      'views',
      'notes',
      'note_property_values',
    ]);

    // Verify dependency-ordered push: containers/defs before notes/property_vals
    const pushedTypes = pushedBatches.flat().map((op) => op.entity_type);
    const lastContainerIdx = Math.max(
      pushedTypes.lastIndexOf('database'),
      pushedTypes.lastIndexOf('folder'),
    );
    const firstNoteIdx = pushedTypes.indexOf('note_meta');
    const firstValIdx = pushedTypes.indexOf('property_val');
    expect(lastContainerIdx).toBeLessThan(firstNoteIdx);
    expect(firstNoteIdx).toBeLessThan(firstValIdx);

    // Verify CRDT and CAS blob uploaded and outbox drained
    expect(crdtUploadedNoteIds).toContain(localNote.id);
    expect(uploadedBlobs).toEqual([savedBlob.record.sha256]);
    expect(await db.sync_outbox.count()).toBe(0);
    expect((await db.blobs.get(savedBlob.record.sha256))?.sync_status).toBe('synced');
  });

  it('recovers automatically from 410 Gone (cursor_expired) via bootstrap without losing local offline edits', async () => {
    let bootstrapCalled = false;
    let pullCalls = 0;

    const mockFetch: typeof fetch = async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString());
      if (url.pathname === '/api/v1/meta') {
        return jsonResponse({
          instance_id: 'inst-410',
          protocol_version: 1,
          auth_mode: 'none',
          auth_required: false,
          latest_server_seq: 500,
          min_available_seq: 200,
          max_blob_bytes: 50 * 1024 * 1024,
        });
      }
      if (url.pathname === '/api/v1/sync/push') {
        const body = JSON.parse(String(init?.body)) as { ops: PushOpPayload[] };
        return jsonResponse({
          accepted: body.ops.map((op, i) => ({ op_id: op.op_id, server_seq: 501 + i })),
          latest_server_seq: 501,
        });
      }
      if (url.pathname === '/api/v1/sync/pull') {
        pullCalls += 1;
        const since = Number(url.searchParams.get('since') ?? '0');
        if (since < 200) {
          return jsonResponse({ error: 'cursor_expired', min_available_seq: 200 }, 410);
        }
        return jsonResponse({ events: [], next_seq: 500, has_more: false });
      }
      if (url.pathname === '/api/v1/sync/bootstrap') {
        bootstrapCalled = true;
        return jsonResponse({
          bootstrap_seq: 500,
          stage: 'notes',
          items: [
            {
              id: '019a3f2c-0000-7000-8000-000000000999',
              folder_id: null,
              database_id: null,
              placement_hlc: '1764201600001-0000-99999999',
              title: 'Bootstrap 恢复笔记',
              title_hlc: '1764201600001-0000-99999999',
              plain_text: '',
              excerpt: '',
              cover_blob_hash: '',
              projection_hlc: '',
              pinned: false,
              pinned_hlc: '1764201600001-0000-99999999',
              created_at: 1764201600000,
              updated_hlc: '1764201600001-0000-99999999',
              deleted_at: null,
              deleted_hlc: null,
              revived_hlc: null,
            },
          ],
          next_stage: '',
          next_after_id: '',
          has_more: false,
        });
      }
      return jsonResponse({});
    };

    const { repo, engine } = createHarness(mockFetch);
    await repo.setSyncMeta('server_instance_id', 'inst-410');
    await repo.setSyncMeta('last_server_seq', '50'); // Expired (< 200)
    const offlineNote = await repo.createNote({ title: '本地离线未丢笔记' });

    await engine.syncOnce();

    expect(bootstrapCalled).toBe(true);
    expect(pullCalls).toBeGreaterThanOrEqual(2);
    expect(await repo.getSyncMeta('last_server_seq')).toBe('500');
    expect(await repo.getNote(offlineNote.id)).toBeDefined();
    expect(await repo.getNote('019a3f2c-0000-7000-8000-000000000999')).toBeDefined();
  });

  it('triggers Edit-Wins revival on remote note_meta event and surfaces folder_cycle_detached warnings', async () => {
    const revivedIds: string[] = [];
    const warningsReceived: PushWarning[] = [];

    let noteIdToRevive = '';
    let reviveHlc = '';

    const mockFetch: typeof fetch = async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString());
      if (url.pathname === '/api/v1/meta') {
        return jsonResponse({
          instance_id: 'inst-ew',
          protocol_version: 1,
          auth_mode: 'none',
          auth_required: false,
          latest_server_seq: 20,
          min_available_seq: 1,
          max_blob_bytes: 50 * 1024 * 1024,
        });
      }
      if (url.pathname === '/api/v1/sync/push') {
        const body = JSON.parse(String(init?.body)) as { ops: PushOpPayload[] };
        return jsonResponse({
          accepted: body.ops.map((op, i) => ({ op_id: op.op_id, server_seq: 21 + i })),
          latest_server_seq: 21,
          warnings: [{ code: 'folder_cycle_detached', folder_id: 'f-cycle-1' }],
        });
      }
      if (url.pathname === '/api/v1/sync/pull') {
        const ev: PullEvent = {
          server_seq: 22,
          kind: 'meta',
          entity_type: 'note_meta',
          entity_id: noteIdToRevive,
          hlc: reviveHlc,
          device_id: 'bbbbbbbb-0000-7000-8000-000000000000',
          created_at: Date.now(),
          payload: {
            id: noteIdToRevive,
            folder_id: null,
            database_id: null,
            placement_hlc: '1764201600000-0000-aaaaaaaa',
            title: '复活后的标题',
            title_hlc: reviveHlc,
            plain_text: '他端编辑复活',
            excerpt: '他端编辑复活',
            cover_blob_hash: '',
            projection_hlc: reviveHlc,
            pinned: false,
            pinned_hlc: '1764201600000-0000-aaaaaaaa',
            created_at: 1764201600000,
            updated_hlc: reviveHlc,
            deleted_at: null,
            deleted_hlc: null,
            revived_hlc: reviveHlc,
          },
        };
        return jsonResponse({ events: [ev], next_seq: 22, has_more: false });
      }
      return jsonResponse({});
    };

    const { repo, engine } = createHarness(mockFetch, {
      onWarnings: (w) => warningsReceived.push(...w),
      onNoteRevived: (id) => revivedIds.push(id),
    });
    await repo.setSyncMeta('server_instance_id', 'inst-ew');
    await repo.setSyncMeta('last_server_seq', '20');

    const note = await repo.createNote({ title: '将被删除' });
    noteIdToRevive = note.id;
    const deleted = await repo.softDeleteNote(note.id);
    expect(deleted.deleted_at).not.toBeNull();
    reviveHlc = `${Date.now() + 60_000}-0001-bbbbbbbb`;

    await engine.syncOnce();

    const after = await repo.getNote(note.id);
    expect(after?.deleted_at).toBeNull();
    expect(after?.title).toBe('复活后的标题');
    expect(revivedIds).toEqual([note.id]);
    expect(warningsReceived).toEqual([{ code: 'folder_cycle_detached', folder_id: 'f-cycle-1' }]);
  });

  it('blocks sync on server_instance_id conflict and supports replace_with_remote resolution', async () => {
    const conflicts: InstanceConflictInfo[] = [];
    const mockFetch: typeof fetch = async (input) => {
      const url = new URL(typeof input === 'string' ? input : input.toString());
      if (url.pathname === '/api/v1/meta') {
        return jsonResponse({
          instance_id: 'inst-NEW',
          protocol_version: 1,
          auth_mode: 'none',
          auth_required: false,
          latest_server_seq: 1,
          min_available_seq: 1,
          max_blob_bytes: 50 * 1024 * 1024,
        });
      }
      if (url.pathname === '/api/v1/devices/register') {
        return jsonResponse({ ok: true, server_time_ms: Date.now() });
      }
      if (url.pathname === '/api/v1/sync/bootstrap') {
        return jsonResponse({
          bootstrap_seq: 1,
          stage: 'notes',
          items: [],
          next_stage: '',
          next_after_id: '',
          has_more: false,
        });
      }
      if (url.pathname === '/api/v1/sync/pull') {
        return jsonResponse({ events: [], next_seq: 1, has_more: false });
      }
      return jsonResponse({ accepted: [], latest_server_seq: 1 });
    };

    const { repo, engine } = createHarness(mockFetch, {
      onInstanceConflict: (c) => conflicts.push(c),
    });
    await repo.setSyncMeta('server_instance_id', 'inst-OLD');
    await repo.createNote({ title: '旧实例笔记' });

    await engine.syncOnce();
    expect(engine.getStatus().state).toBe('instance_conflict');
    expect(conflicts).toHaveLength(1);
    expect(conflicts[0]?.localInstanceId).toBe('inst-OLD');
    expect(conflicts[0]?.remoteInstanceId).toBe('inst-NEW');

    // Resolve by replacing with remote
    await engine.resolveInstanceConflict('replace_with_remote');
    expect(engine.getStatus().state).toBe('idle');
    expect(await repo.getSyncMeta('server_instance_id')).toBe('inst-NEW');
    expect(await repo.listNotes()).toHaveLength(0);
  });

  it('buffers remote Yjs updates during IME composition and verifies snapshots before compaction', async () => {
    let snapshotPostBody: Record<string, unknown> | null = null;
    const mockFetch: typeof fetch = async (input, init) => {
      const url = new URL(typeof input === 'string' ? input : input.toString());
      if (url.pathname.endsWith('/crdt/snapshot')) {
        snapshotPostBody = JSON.parse(String(init?.body)) as Record<string, unknown>;
        return jsonResponse({ ok: true, covers_seq: 100, size_bytes: 64, prune_eligible: true });
      }
      return jsonResponse({});
    };

    const { repo, yjsManager, apiClient } = createHarness(mockFetch);
    const note = await repo.createNote({ title: 'IME 与快照测试' });
    const session = await yjsManager.openNote(note.id);

    // Pause remote updates to simulate Chinese IME compositionstart
    session.remoteUpdateQueue.pause();
    expect(session.remoteUpdateQueue.isPaused()).toBe(true);

    // Create a remote update from peer Y.Doc
    const peerDoc = new Y.Doc();
    const p = new Y.XmlElement('paragraph');
    p.insert(0, [new Y.XmlText('远端输入内容')]);
    peerDoc.getXmlFragment('content').insert(0, [p]);
    const remoteUpdate = Y.encodeStateAsUpdate(peerDoc);
    peerDoc.destroy();

    const appliedSpy = vi.fn();
    session.remoteUpdateQueue.onApplied(appliedSpy);

    session.remoteUpdateQueue.enqueue(remoteUpdate);
    // Must NOT apply while composing!
    expect(session.remoteUpdateQueue.pendingCount()).toBe(1);
    expect(session.ydoc.getXmlFragment('content').length).toBe(0);
    expect(appliedSpy).not.toHaveBeenCalled();

    // Resume on compositionend -> buffered update merges immediately
    session.remoteUpdateQueue.resume();
    expect(session.remoteUpdateQueue.pendingCount()).toBe(0);
    expect(session.ydoc.getXmlFragment('content').length).toBe(1);
    expect(appliedSpy).toHaveBeenCalledTimes(1);

    // Compact snapshot and verify client-computed snapshot_sha256 matches bytes
    const compacted = await yjsManager.compactNote(note.id, 100, apiClient);
    expect(compacted).toBe(true);
    expect(snapshotPostBody).not.toBeNull();
    const expectedSnapshotBytes = Y.encodeStateAsUpdate(session.ydoc);
    expect(snapshotPostBody!.snapshot_sha256).toBe(await sha256Hex(expectedSnapshotBytes));
    expect(snapshotPostBody!.snapshot_b64).toBe(bytesToBase64(expectedSnapshotBytes));
    expect(snapshotPostBody!.covers_seq).toBe(100);

    await session.release();
  });

  it('parses streaming SSE frames over fetch() using eventsource-parser', async () => {
    const ssePayload = [
      ': keepalive\n\n',
      'id: 42\n',
      'data: {"server_seq":42,"kind":"meta","entity_type":"note_meta","entity_id":"n1","origin_device_id":"peer-1"}\n\n',
    ];

    const mockFetch: typeof fetch = async () => {
      const encoder = new TextEncoder();
      const stream = new ReadableStream<Uint8Array>({
        start(controller) {
          for (const chunk of ssePayload) {
            controller.enqueue(encoder.encode(chunk));
          }
          controller.close();
        },
      });
      return new Response(stream, {
        status: 200,
        headers: { 'Content-Type': 'text/event-stream' },
      });
    };

    const { apiClient } = createHarness(mockFetch);
    const frames: SseWakeupFrame[] = [];
    let keepalives = 0;

    await apiClient.openEventStream({
      since: 40,
      signal: new AbortController().signal,
      onEvent: (f) => frames.push(f),
      onKeepalive: () => {
        keepalives += 1;
      },
    });

    expect(keepalives).toBe(1);
    expect(frames).toEqual([
      {
        server_seq: 42,
        kind: 'meta',
        entity_type: 'note_meta',
        entity_id: 'n1',
        origin_device_id: 'peer-1',
      },
    ]);
  });

  it('auto-pushes pure CRDT body edits via YjsManager.onCrdtQueued without manual syncNow()', async () => {
    const pushedCrdtNoteIds: string[] = [];
    const mockFetch: typeof fetch = async (input) => {
      const url = new URL(typeof input === 'string' ? input : input.toString());
      if (url.pathname === '/api/v1/meta') {
        return jsonResponse({
          instance_id: 'inst-auto-crdt',
          protocol_version: 1,
          auth_mode: 'none',
          auth_required: false,
          latest_server_seq: 1,
          min_available_seq: 1,
          max_blob_bytes: 50 * 1024 * 1024,
        });
      }
      if (url.pathname === '/api/v1/sync/push') {
        return jsonResponse({ accepted: [], latest_server_seq: 1 });
      }
      if (url.pathname === '/api/v1/sync/pull') {
        return jsonResponse({ events: [], next_seq: 1, has_more: false });
      }
      if (url.pathname.endsWith('/crdt/updates')) {
        const noteId = url.pathname.split('/')[4]!;
        pushedCrdtNoteIds.push(noteId);
        return jsonResponse({
          server_seq: 2,
          crdt_seq: 2,
          updates_since_snapshot: 1,
          should_compact: false,
        });
      }
      if (url.pathname === '/api/v1/sync/stream') {
        // Keep SSE stream open cleanly until aborted by engine.stop()
        return new Response(
          new ReadableStream<Uint8Array>({
            start() {},
          }),
          { status: 200, headers: { 'Content-Type': 'text/event-stream' } },
        );
      }
      return jsonResponse({});
    };

    const { db, repo, yjsManager, engine } = createHarness(mockFetch);
    await repo.setSyncMeta('server_instance_id', 'inst-auto-crdt');
    await repo.setSyncMeta('last_server_seq', '1');

    // Pre-populate a synced note directly so no metadata outbox op exists.
    const noteId = '019a3f2c-0000-7000-8000-000000000777';
    await db.notes.put({
      id: noteId,
      folder_id: null,
      database_id: null,
      placement_hlc: '1764201600000-0000-11111111',
      title: '纯正文自动同步测试',
      title_hlc: '1764201600000-0000-11111111',
      plain_text: '',
      excerpt: '',
      cover_blob_hash: '',
      projection_hlc: '',
      pinned: 0,
      pinned_hlc: '1764201600000-0000-11111111',
      created_at: 1764201600000,
      updated_hlc: '1764201600000-0000-11111111',
      deleted_at: null,
      deleted_hlc: null,
      revived_hlc: null,
      last_crdt_seq: 0,
    });

    engine.start();
    try {
      // Wait for initial startup syncOnce() to finish cleanly before editing.
      await new Promise((r) => setTimeout(r, 40));

      const session = await yjsManager.openNote(noteId);
      try {
        // Pure body-only CRDT edit (no metadata change, no manual syncOnce/syncNow).
        const p = new Y.XmlElement('paragraph');
        p.insert(0, [new Y.XmlText('纯正文自动推送段落')]);
        session.ydoc.getXmlFragment('content').insert(0, [p]);

        // Wait for yjsManager debounce (15ms) + SyncEngine pushDebounce (150ms) + async fetch.
        const deadline = Date.now() + 1500;
        while (pushedCrdtNoteIds.length === 0 && Date.now() < deadline) {
          await new Promise((r) => setTimeout(r, 25));
        }

        expect(pushedCrdtNoteIds).toEqual([noteId]);
        expect(await db.sync_outbox.count()).toBe(0);
      } finally {
        await session.release();
      }
    } finally {
      engine.stop();
    }
  });
});

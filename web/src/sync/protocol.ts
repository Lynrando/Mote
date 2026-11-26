import { createParser, type EventSourceMessage } from 'eventsource-parser';
import type { SyncEntityType } from '../db/types';

export type BootstrapStage =
  | 'databases'
  | 'folders'
  | 'property_definitions'
  | 'views'
  | 'notes'
  | 'note_property_values';

export const BOOTSTRAP_STAGES: readonly BootstrapStage[] = [
  'databases',
  'folders',
  'property_definitions',
  'views',
  'notes',
  'note_property_values',
];

export interface ServerMetaResponse {
  instance_id: string;
  protocol_version: number;
  auth_mode: string;
  auth_required: boolean;
  latest_server_seq: number;
  min_available_seq: number;
  max_blob_bytes: number;
}

export interface DeviceRegisterRequest {
  device_id: string;
  name: string;
  platform: string;
}

export interface DeviceRegisterResponse {
  ok: boolean;
  server_time_ms: number;
}

export interface BootstrapResponse {
  bootstrap_seq: number;
  stage: BootstrapStage;
  items: Record<string, unknown>[];
  next_after_id: string;
  next_stage: BootstrapStage | '';
  has_more: boolean;
}

export interface PushOpPayload {
  op_id: string;
  entity_type: SyncEntityType;
  entity_id: string;
  hlc: string;
  payload: Record<string, unknown>;
}

export interface PushWarning {
  code: string;
  folder_id?: string;
  [key: string]: unknown;
}

export interface PushResponse {
  accepted: Array<{ op_id: string; server_seq: number }>;
  latest_server_seq: number;
  warnings?: PushWarning[];
}

export interface PullEvent {
  server_seq: number;
  kind: 'meta' | 'crdt_notice';
  entity_type: SyncEntityType;
  entity_id: string;
  hlc: string;
  device_id: string;
  payload: Record<string, unknown>;
  created_at: number;
}

export interface PullResponse {
  events: PullEvent[];
  next_seq: number;
  has_more: boolean;
}

export interface CrdtProjectionPayload {
  title: string;
  plain_text: string;
  excerpt: string;
  cover_blob_hash: string;
  blob_hashes: string[];
  hlc: string;
}

export interface CrdtUpdatesRequest {
  op_id: string;
  update_b64: string;
  projection?: CrdtProjectionPayload;
}

export interface CrdtUpdatesResponse {
  server_seq: number;
  crdt_seq: number;
  updates_since_snapshot: number;
  should_compact: boolean;
}

export interface CrdtStateUpdateItem {
  crdt_seq: number;
  op_id: string;
  update_b64: string;
  created_at: number;
}

export interface CrdtStateResponse {
  snapshot_b64?: string;
  covers_seq: number;
  updates: CrdtStateUpdateItem[];
  latest_crdt_seq: number;
}

export interface CrdtSnapshotRequest {
  covers_seq: number;
  prev_covers_seq: number;
  snapshot_b64: string;
  state_vector_b64: string;
  snapshot_sha256: string;
  allow_shrink?: boolean;
}

export interface CrdtSnapshotResponse {
  ok: boolean;
  covers_seq: number;
  size_bytes: number;
  prune_eligible: boolean;
}

export interface BlobExistsResponse {
  existing: string[];
  missing: string[];
}

export interface BlobUploadResponse {
  sha256: string;
  size_bytes: number;
  mime_type: string;
  width?: number | null;
  height?: number | null;
  storage_id?: string;
}

export interface SseWakeupFrame {
  server_seq: number;
  kind: string;
  entity_type: string;
  entity_id: string;
  origin_device_id: string;
}

export class ApiError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly body?: unknown;

  constructor(message: string, status: number, code?: string, body?: unknown) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.body = body;
  }
}

export class CursorExpiredError extends ApiError {
  readonly minAvailableSeq: number;

  constructor(minAvailableSeq: number, body?: unknown) {
    super(`Sync cursor expired (min_available_seq=${minAvailableSeq})`, 410, 'cursor_expired', body);
    this.name = 'CursorExpiredError';
    this.minAvailableSeq = minAvailableSeq;
  }
}

export class SnapshotConflictError extends ApiError {
  readonly currentCoversSeq: number;

  constructor(currentCoversSeq: number, body?: unknown) {
    super(`CRDT snapshot conflict (current_covers_seq=${currentCoversSeq})`, 409, 'snapshot_conflict', body);
    this.name = 'SnapshotConflictError';
    this.currentCoversSeq = currentCoversSeq;
  }
}

export class AuthRequiredError extends ApiError {
  constructor(body?: unknown) {
    super('Authentication required', 401, 'auth_required', body);
    this.name = 'AuthRequiredError';
  }
}

export interface SyncApiClientOptions {
  /** Base URL without trailing slash (e.g. '' for same-origin or 'https://notes.example.com'). */
  baseUrl: string;
  getDeviceId: () => Promise<string> | string;
  getAuthToken?: () => Promise<string | null> | string | null;
  fetchImpl?: typeof fetch;
}

export class SyncApiClient {
  private baseUrl: string;
  private readonly getDeviceId: () => Promise<string> | string;
  private readonly getAuthToken?: () => Promise<string | null> | string | null;
  private readonly fetchImpl: typeof fetch;

  constructor(options: SyncApiClientOptions) {
    this.baseUrl = options.baseUrl.replace(/\/+$/, '');
    this.getDeviceId = options.getDeviceId;
    this.getAuthToken = options.getAuthToken;
    this.fetchImpl = options.fetchImpl ?? ((input, init) => globalThis.fetch(input, init));
  }

  setBaseUrl(url: string): void {
    this.baseUrl = url.replace(/\/+$/, '');
  }

  getBaseUrl(): string {
    return this.baseUrl;
  }

  private buildUrl(path: string): string {
    return `${this.baseUrl}${path}`;
  }

  private async buildHeaders(extra?: Record<string, string>): Promise<Record<string, string>> {
    const deviceId = await this.getDeviceId();
    const headers: Record<string, string> = {
      'X-Mote-Device-Id': deviceId,
      ...extra,
    };
    if (this.getAuthToken) {
      const token = await this.getAuthToken();
      if (token) {
        headers['Authorization'] = `Bearer ${token}`;
      }
    }
    return headers;
  }

  private async requestJson<T>(
    method: string,
    path: string,
    body?: unknown,
    signal?: AbortSignal,
  ): Promise<T> {
    const headers = await this.buildHeaders(
      body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    );
    const res = await this.fetchImpl(this.buildUrl(path), {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal,
    });

    const text = await res.text();
    let parsed: unknown = undefined;
    if (text) {
      try {
        parsed = JSON.parse(text) as unknown;
      } catch {
        parsed = text;
      }
    }

    if (!res.ok) {
      const obj = parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>) : null;
      if (res.status === 401) {
        throw new AuthRequiredError(parsed);
      }
      if (res.status === 410) {
        throw new CursorExpiredError(Number(obj?.min_available_seq ?? 0), parsed);
      }
      if (res.status === 409 && obj?.error === 'snapshot_conflict') {
        throw new SnapshotConflictError(Number(obj.current_covers_seq ?? 0), parsed);
      }
      const code = typeof obj?.error === 'string' ? obj.error : undefined;
      throw new ApiError(
        `HTTP ${res.status} ${method} ${path}${code ? `: ${code}` : ''}`,
        res.status,
        code,
        parsed,
      );
    }

    return parsed as T;
  }

  getMeta(signal?: AbortSignal): Promise<ServerMetaResponse> {
    return this.requestJson<ServerMetaResponse>('GET', '/api/v1/meta', undefined, signal);
  }

  registerDevice(req: DeviceRegisterRequest, signal?: AbortSignal): Promise<DeviceRegisterResponse> {
    return this.requestJson<DeviceRegisterResponse>('POST', '/api/v1/devices/register', req, signal);
  }

  bootstrap(
    params?: { stage?: BootstrapStage; after_id?: string; limit?: number },
    signal?: AbortSignal,
  ): Promise<BootstrapResponse> {
    const qs = new URLSearchParams();
    if (params?.stage) qs.set('stage', params.stage);
    if (params?.after_id) qs.set('after_id', params.after_id);
    if (params?.limit) qs.set('limit', String(params.limit));
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return this.requestJson<BootstrapResponse>('GET', `/api/v1/sync/bootstrap${suffix}`, undefined, signal);
  }

  push(ops: PushOpPayload[], signal?: AbortSignal): Promise<PushResponse> {
    return this.requestJson<PushResponse>('POST', '/api/v1/sync/push', { ops }, signal);
  }

  pull(since: number, limit: number = 500, signal?: AbortSignal): Promise<PullResponse> {
    const qs = new URLSearchParams({ since: String(since), limit: String(limit) });
    return this.requestJson<PullResponse>('GET', `/api/v1/sync/pull?${qs.toString()}`, undefined, signal);
  }

  postCrdtUpdate(
    noteId: string,
    req: CrdtUpdatesRequest,
    signal?: AbortSignal,
  ): Promise<CrdtUpdatesResponse> {
    return this.requestJson<CrdtUpdatesResponse>(
      'POST',
      `/api/v1/notes/${encodeURIComponent(noteId)}/crdt/updates`,
      req,
      signal,
    );
  }

  getCrdtState(
    noteId: string,
    afterSeq: number,
    signal?: AbortSignal,
  ): Promise<CrdtStateResponse> {
    const qs = new URLSearchParams({ after_seq: String(afterSeq) });
    return this.requestJson<CrdtStateResponse>(
      'GET',
      `/api/v1/notes/${encodeURIComponent(noteId)}/crdt/state?${qs.toString()}`,
      undefined,
      signal,
    );
  }

  postCrdtSnapshot(
    noteId: string,
    req: CrdtSnapshotRequest,
    signal?: AbortSignal,
  ): Promise<CrdtSnapshotResponse> {
    return this.requestJson<CrdtSnapshotResponse>(
      'POST',
      `/api/v1/notes/${encodeURIComponent(noteId)}/crdt/snapshot`,
      req,
      signal,
    );
  }

  blobsExists(hashes: string[], signal?: AbortSignal): Promise<BlobExistsResponse> {
    return this.requestJson<BlobExistsResponse>('POST', '/api/v1/blobs/exists', { hashes }, signal);
  }

  async uploadBlob(
    sha256: string,
    data: Blob | Uint8Array,
    opts: { mimeType: string; width?: number | null; height?: number | null },
    signal?: AbortSignal,
  ): Promise<BlobUploadResponse> {
    const qs = new URLSearchParams();
    if (opts.width != null) qs.set('width', String(opts.width));
    if (opts.height != null) qs.set('height', String(opts.height));
    const suffix = qs.toString() ? `?${qs.toString()}` : '';

    const headers = await this.buildHeaders({
      'Content-Type': opts.mimeType || 'application/octet-stream',
    });

    let body: BodyInit;
    if (data instanceof Uint8Array || ArrayBuffer.isView(data)) {
      const view = data as ArrayBufferView;
      const copy = new Uint8Array(view.byteLength);
      copy.set(new Uint8Array(view.buffer, view.byteOffset, view.byteLength));
      body = new Blob([copy], { type: opts.mimeType || 'application/octet-stream' });
    } else {
      body = data;
    }

    const res = await this.fetchImpl(
      this.buildUrl(`/api/v1/blobs/${encodeURIComponent(sha256)}${suffix}`),
      {
        method: 'PUT',
        headers,
        body,
        signal,
      },
    );

    const text = await res.text();
    let parsed: unknown = undefined;
    if (text) {
      try {
        parsed = JSON.parse(text) as unknown;
      } catch {
        parsed = text;
      }
    }

    if (!res.ok) {
      if (res.status === 401) throw new AuthRequiredError(parsed);
      throw new ApiError(`HTTP ${res.status} PUT /api/v1/blobs/${sha256}`, res.status, undefined, parsed);
    }

    return parsed as BlobUploadResponse;
  }

  async downloadBlob(
    sha256: string,
    opts?: { thumb?: 'w400' | 'w800'; signal?: AbortSignal },
  ): Promise<{ blob: Blob; mimeType: string }> {
    const qs = new URLSearchParams();
    if (opts?.thumb) qs.set('thumb', opts.thumb);
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    const headers = await this.buildHeaders();

    const res = await this.fetchImpl(
      this.buildUrl(`/api/v1/blobs/${encodeURIComponent(sha256)}${suffix}`),
      {
        method: 'GET',
        headers,
        signal: opts?.signal,
      },
    );

    if (!res.ok) {
      if (res.status === 401) throw new AuthRequiredError();
      throw new ApiError(`HTTP ${res.status} GET /api/v1/blobs/${sha256}`, res.status);
    }

    const mimeType = res.headers.get('Content-Type') ?? 'application/octet-stream';
    const blob = await res.blob();
    return { blob, mimeType };
  }

  /**
   * Connects to GET /api/v1/sync/stream using `fetch()` streaming + `eventsource-parser`.
   * Avoids native `EventSource` so custom headers (`X-Mote-Device-Id`, `Authorization`) work everywhere.
   */
  async openEventStream(opts: {
    since: number;
    signal: AbortSignal;
    onEvent: (frame: SseWakeupFrame) => void;
    onKeepalive?: () => void;
    onConnected?: () => void;
  }): Promise<void> {
    const headers = await this.buildHeaders({
      Accept: 'text/event-stream',
      'Cache-Control': 'no-cache',
      ...(opts.since > 0 ? { 'Last-Event-ID': String(opts.since) } : {}),
    });

    const qs = new URLSearchParams({ since: String(opts.since) });
    const res = await this.fetchImpl(this.buildUrl(`/api/v1/sync/stream?${qs.toString()}`), {
      method: 'GET',
      headers,
      signal: opts.signal,
    });

    if (!res.ok) {
      if (res.status === 401) throw new AuthRequiredError();
      throw new ApiError(`SSE stream failed with HTTP ${res.status}`, res.status);
    }

    if (!res.body) {
      throw new ApiError('SSE response has no readable body', 500);
    }

    opts.onConnected?.();

    const parser = createParser({
      onEvent: (msg: EventSourceMessage) => {
        if (!msg.data) return;
        try {
          const frame = JSON.parse(msg.data) as SseWakeupFrame;
          opts.onEvent(frame);
        } catch {
          // Ignore malformed event payloads
        }
      },
      onComment: () => {
        opts.onKeepalive?.();
      },
    });

    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    try {
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        if (value) {
          parser.feed(decoder.decode(value, { stream: true }));
        }
      }
      const tail = decoder.decode();
      if (tail) parser.feed(tail);
    } finally {
      parser.reset();
      reader.releaseLock();
    }
  }
}

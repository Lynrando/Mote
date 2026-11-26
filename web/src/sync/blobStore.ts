import { sha256Hex } from '../core/ids';
import type { MoteDB } from '../db/database';
import type { BlobRecord } from '../db/types';
import type { SyncApiClient } from './protocol';

export interface SaveBlobResult {
  record: BlobRecord;
  objectUrl: string;
}

export interface BlobSyncReport {
  uploaded: string[];
  deduplicated: string[];
  failed: string[];
}

async function toUint8Array(input: Blob | Uint8Array): Promise<Uint8Array> {
  if (input instanceof Uint8Array) {
    return input;
  }
  if (ArrayBuffer.isView(input)) {
    const view = input as ArrayBufferView;
    return new Uint8Array(view.buffer.slice(view.byteOffset, view.byteOffset + view.byteLength));
  }
  const ab = await input.arrayBuffer();
  return new Uint8Array(ab);
}

function toBlob(data: Blob | Uint8Array, mimeType: string): Blob {
  if (data instanceof Uint8Array || ArrayBuffer.isView(data)) {
    const view = data as ArrayBufferView;
    const copy = new Uint8Array(view.byteLength);
    copy.set(new Uint8Array(view.buffer, view.byteOffset, view.byteLength));
    return new Blob([copy], { type: mimeType });
  }
  return data;
}

function safeCreateObjectUrl(blob: Blob): string {
  if (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
    return URL.createObjectURL(blob);
  }
  return '';
}

function safeRevokeObjectUrl(url: string): void {
  if (url && typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
    URL.revokeObjectURL(url);
  }
}

export class BlobStore {
  private readonly db: MoteDB;
  private readonly fullUrls = new Map<string, string>();
  private readonly thumbUrls = new Map<string, string>();
  private readonly onBlobQueuedListeners = new Set<() => void>();

  constructor(db: MoteDB) {
    this.db = db;
  }

  onBlobQueued(listener: () => void): () => void {
    this.onBlobQueuedListeners.add(listener);
    return () => this.onBlobQueuedListeners.delete(listener);
  }

  /**
   * Computes SHA-256 locally, persists the blob in IndexedDB for offline availability,
   * and returns an immediate ObjectURL for 0ms editor preview.
   */
  async saveLocalBlob(
    input: Blob | Uint8Array,
    opts?: { mimeType?: string; width?: number | null; height?: number | null },
  ): Promise<SaveBlobResult> {
    const bytes = await toUint8Array(input);
    const sha256 = await sha256Hex(bytes);
    const mimeType =
      opts?.mimeType ?? (input instanceof Blob && input.type ? input.type : 'application/octet-stream');

    const existing = await this.db.blobs.get(sha256);
    if (existing && existing.blob_data) {
      let url = this.fullUrls.get(sha256);
      if (!url) {
        url = safeCreateObjectUrl(toBlob(existing.blob_data, existing.mime_type));
        if (url) this.fullUrls.set(sha256, url);
      }
      return { record: existing, objectUrl: url };
    }

    const blob = toBlob(bytes, mimeType);
    const record: BlobRecord = {
      sha256,
      mime_type: mimeType,
      size_bytes: bytes.byteLength,
      width: opts?.width ?? existing?.width ?? null,
      height: opts?.height ?? existing?.height ?? null,
      sync_status: existing?.sync_status === 'synced' ? 'synced' : 'pending',
      storage_kind: 'idb',
      blob_data: bytes,
      created_at: existing?.created_at ?? Date.now(),
    };

    await this.db.blobs.put(record);

    const objectUrl = safeCreateObjectUrl(blob);
    if (objectUrl) {
      const prev = this.fullUrls.get(sha256);
      if (prev) safeRevokeObjectUrl(prev);
      this.fullUrls.set(sha256, objectUrl);
    }

    if (record.sync_status === 'pending') {
      for (const fn of this.onBlobQueuedListeners) fn();
    }

    return { record, objectUrl };
  }

  /**
   * Reads raw bytes of a locally cached blob (used by Markdown Zip exporter).
   */
  async getLocalBlobBytes(sha256: string): Promise<{ bytes: Uint8Array; mimeType: string } | null> {
    const rec = await this.db.blobs.get(sha256);
    if (!rec || !rec.blob_data) return null;
    const bytes = await toUint8Array(rec.blob_data);
    return { bytes, mimeType: rec.mime_type };
  }

  /**
   * Resolves a displayable ObjectURL for a CAS blob hash:
   * 1. In-memory ObjectURL cache -> 0ms
   * 2. Local IndexedDB `blobs` cache -> offline instant
   * 3. Remote fetch (`GET /api/v1/blobs/{sha256}[?thumb=w400|w800]`) + local cache
   */
  async resolveBlobUrl(
    sha256: string,
    opts?: { thumb?: 'w400' | 'w800'; apiClient?: SyncApiClient; signal?: AbortSignal },
  ): Promise<string | null> {
    const thumbKey = opts?.thumb ? `${sha256}:${opts.thumb}` : null;
    if (thumbKey) {
      const cachedThumb = this.thumbUrls.get(thumbKey);
      if (cachedThumb) return cachedThumb;
    }

    const cachedFull = this.fullUrls.get(sha256);
    if (cachedFull) return cachedFull;

    const localRec = await this.db.blobs.get(sha256);
    if (localRec?.blob_data) {
      const url = safeCreateObjectUrl(toBlob(localRec.blob_data, localRec.mime_type));
      if (url) this.fullUrls.set(sha256, url);
      return url || null;
    }

    if (!opts?.apiClient) {
      return null;
    }

    const { blob, mimeType } = await opts.apiClient.downloadBlob(sha256, {
      thumb: opts.thumb,
      signal: opts.signal,
    });

    if (thumbKey) {
      const url = safeCreateObjectUrl(blob);
      if (url) this.thumbUrls.set(thumbKey, url);
      return url || null;
    }

    const bytes = await toUint8Array(blob);
    await this.db.blobs.put({
      sha256,
      mime_type: mimeType,
      size_bytes: bytes.byteLength,
      width: localRec?.width ?? null,
      height: localRec?.height ?? null,
      sync_status: 'synced',
      storage_kind: 'idb',
      blob_data: bytes,
      created_at: localRec?.created_at ?? Date.now(),
    });

    const url = safeCreateObjectUrl(blob);
    if (url) this.fullUrls.set(sha256, url);
    return url || null;
  }

  /**
   * Batch deduplicates pending blobs via POST /api/v1/blobs/exists,
   * then uploads only missing blobs via PUT /api/v1/blobs/{sha256}.
   */
  async syncPendingBlobs(
    apiClient: SyncApiClient,
    signal?: AbortSignal,
  ): Promise<BlobSyncReport> {
    const report: BlobSyncReport = { uploaded: [], deduplicated: [], failed: [] };
    const pending = await this.db.blobs.where('sync_status').equals('pending').toArray();
    const withData = pending.filter((b) => b.blob_data != null);
    if (withData.length === 0) return report;

    const hashes = withData.map((b) => b.sha256);
    const existsRes = await apiClient.blobsExists(hashes, signal);
    const existingSet = new Set(existsRes.existing);

    for (const sha of existingSet) {
      await this.db.blobs.update(sha, { sync_status: 'synced' });
      report.deduplicated.push(sha);
    }

    const byHash = new Map(withData.map((b) => [b.sha256, b]));
    for (const sha of existsRes.missing) {
      const rec = byHash.get(sha);
      if (!rec || !rec.blob_data) continue;

      await this.db.blobs.update(sha, { sync_status: 'uploading' });
      try {
        await apiClient.uploadBlob(
          sha,
          rec.blob_data,
          { mimeType: rec.mime_type, width: rec.width, height: rec.height },
          signal,
        );
        await this.db.blobs.update(sha, { sync_status: 'synced' });
        report.uploaded.push(sha);
      } catch {
        await this.db.blobs.update(sha, { sync_status: 'pending' });
        report.failed.push(sha);
      }
    }

    return report;
  }

  async countPendingBlobs(): Promise<number> {
    return this.db.blobs.where('sync_status').equals('pending').count();
  }

  revokeAllUrls(): void {
    for (const url of this.fullUrls.values()) safeRevokeObjectUrl(url);
    for (const url of this.thumbUrls.values()) safeRevokeObjectUrl(url);
    this.fullUrls.clear();
    this.thumbUrls.clear();
  }
}

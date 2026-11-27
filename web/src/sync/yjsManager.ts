import * as Y from 'yjs';
import { base64ToBytes, bytesToBase64, generateUUIDv7, sha256Hex } from '../core/ids';
import type { MoteRepository } from '../db/repository';
import type { CrdtProjectionPayload, SyncApiClient } from './protocol';
import { SnapshotConflictError } from './protocol';

export interface RemoteUpdateQueue {
  /** Pauses applying remote updates (call on IME `compositionstart`). */
  pause(): void;
  /** Resumes and immediately flushes buffered remote updates (call on IME `compositionend`). */
  resume(): void;
  /** Returns whether remote updates are currently paused (e.g. IME composing). */
  isPaused(): boolean;
  /** Enqueues a remote binary Yjs update; applies immediately if not paused. */
  enqueue(update: Uint8Array): void;
  /** Flushes all buffered remote updates into the Y.Doc in a single merged transaction. */
  flush(): void;
  /** Number of buffered updates waiting for resume/flush. */
  pendingCount(): number;
  /** Registers a listener fired whenever remote updates are applied to the Y.Doc. */
  onApplied(listener: (mergedUpdate: Uint8Array) => void): () => void;
}

export interface NoteDocSession {
  readonly noteId: string;
  readonly ydoc: Y.Doc;
  readonly remoteUpdateQueue: RemoteUpdateQueue;
  /** Supplies the latest editor projection metadata to attach to the next CRDT push. */
  updateProjection(projection: Omit<CrdtProjectionPayload, 'hlc' | 'title'> & { title?: string }): void;
  /** Immediately flushes any debounced local edits to Dexie & sync_outbox. */
  flush(): Promise<void>;
  /** Releases this consumer reference; destroys the Y.Doc when refCount reaches 0. */
  release(): Promise<void>;
}

export interface ExtractedYjsProjection {
  plainText: string;
  excerpt: string;
  blobHashes: string[];
  coverBlobHash: string;
}

function collectXmlText(
  node: Y.XmlFragment | Y.XmlElement | Y.XmlText,
  lines: string[],
  blobHashes: string[],
): void {
  if (node instanceof Y.XmlText) {
    const text = String(node.toString());
    if (text) lines.push(text);
    return;
  }
  if (node instanceof Y.XmlElement || node instanceof Y.XmlFragment) {
    if (node instanceof Y.XmlElement) {
      const sha =
        node.getAttribute('data-sha256') ??
        node.getAttribute('sha256') ??
        node.getAttribute('blobHash');
      if (typeof sha === 'string' && /^[0-9a-f]{64}$/i.test(sha)) {
        blobHashes.push(sha.toLowerCase());
      }
    }

    const childParts: string[] = [];
    for (const child of node.toArray()) {
      if (typeof child === 'string') {
        childParts.push(child);
      } else if (child instanceof Y.XmlText) {
        childParts.push(String(child.toString()));
      } else if (child instanceof Y.XmlElement || child instanceof Y.XmlFragment) {
        if (childParts.length > 0) {
          lines.push(childParts.join(''));
          childParts.length = 0;
        }
        collectXmlText(child, lines, blobHashes);
      }
    }
    if (childParts.length > 0) {
      lines.push(childParts.join(''));
    }
  }
}

/**
 * Extracts plain_text, excerpt, blob_hashes, and cover_blob_hash from a note's Y.Doc
 * so local search and Stream/List cards stay 100% accurate after remote CRDT merges.
 */
export function extractProjectionFromYDoc(ydoc: Y.Doc): ExtractedYjsProjection {
  const fragment = ydoc.getXmlFragment('content');
  const lines: string[] = [];
  const blobHashes: string[] = [];
  collectXmlText(fragment, lines, blobHashes);

  const plainText = lines
    .map((l) => l.trimEnd())
    .filter((l) => l.length > 0)
    .join('\n')
    .trim();

  const excerpt = plainText.replace(/\s+/g, ' ').slice(0, 200);
  const uniqueHashes = Array.from(new Set(blobHashes));
  return {
    plainText,
    excerpt,
    blobHashes: uniqueHashes,
    coverBlobHash: uniqueHashes[0] ?? '',
  };
}

/**
 * Verifies a Yjs full-state snapshot by decoding it into a fresh blank Y.Doc
 * and asserting its resulting state vector matches `expectedStateVector`.
 */
export function verifyYjsSnapshot(
  snapshotBytes: Uint8Array,
  expectedStateVector: Uint8Array,
): boolean {
  if (snapshotBytes.byteLength === 0) return false;
  const verifyDoc = new Y.Doc();
  try {
    Y.applyUpdate(verifyDoc, snapshotBytes);
    const decodedSv = Y.encodeStateVector(verifyDoc);
    if (decodedSv.byteLength !== expectedStateVector.byteLength) {
      return false;
    }
    for (let i = 0; i < decodedSv.byteLength; i++) {
      if (decodedSv[i] !== expectedStateVector[i]) {
        return false;
      }
    }
    return true;
  } catch {
    return false;
  } finally {
    verifyDoc.destroy();
  }
}

function createRemoteUpdateQueue(
  ydoc: Y.Doc,
  onAfterApply: (merged: Uint8Array) => void,
): RemoteUpdateQueue {
  let paused = false;
  let buffer: Uint8Array[] = [];
  const listeners = new Set<(merged: Uint8Array) => void>();

  const applyBytes = (bytes: Uint8Array): void => {
    if (bytes.byteLength === 0) return;
    Y.applyUpdate(ydoc, bytes, 'remote');
    onAfterApply(bytes);
    for (const fn of listeners) {
      fn(bytes);
    }
  };

  return {
    pause(): void {
      paused = true;
    },
    resume(): void {
      paused = false;
      this.flush();
    },
    isPaused(): boolean {
      return paused;
    },
    enqueue(update: Uint8Array): void {
      if (update.byteLength === 0) return;
      if (paused) {
        buffer.push(update);
      } else {
        applyBytes(update);
      }
    },
    flush(): void {
      if (buffer.length === 0) return;
      const toApply = buffer.length === 1 ? buffer[0]! : Y.mergeUpdates(buffer);
      buffer = [];
      applyBytes(toApply);
    },
    pendingCount(): number {
      return buffer.length;
    },
    onApplied(listener: (mergedUpdate: Uint8Array) => void): () => void {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
}

interface ManagedNoteEntry {
  noteId: string;
  ydoc: Y.Doc;
  remoteQueue: RemoteUpdateQueue;
  refCount: number;
  localBuffer: Uint8Array[];
  debounceTimer: ReturnType<typeof setTimeout> | null;
  pendingProjection: (Omit<CrdtProjectionPayload, 'hlc' | 'title'> & { title?: string }) | null;
  updateHandler: (update: Uint8Array, origin: unknown) => void;
  flushPromise: Promise<void>;
}

export interface YjsManagerOptions {
  /** Local edit debounce window in ms (spec: 300-500ms, default 400ms). */
  debounceMs?: number;
  onLocalCrdtQueued?: (noteId: string) => void;
  onRemoteNoteProjectionUpdated?: (noteId: string, projection: ExtractedYjsProjection) => void;
}

export class YjsManager {
  private readonly repo: MoteRepository;
  private readonly debounceMs: number;
  private readonly onLocalCrdtQueued?: (noteId: string) => void;
  private readonly onRemoteNoteProjectionUpdated?: (
    noteId: string,
    projection: ExtractedYjsProjection,
  ) => void;
  private readonly crdtQueuedListeners = new Set<(noteId: string) => void>();
  private readonly entries = new Map<string, ManagedNoteEntry>();

  constructor(repo: MoteRepository, options: YjsManagerOptions = {}) {
    this.repo = repo;
    this.debounceMs = options.debounceMs ?? 400;
    this.onLocalCrdtQueued = options.onLocalCrdtQueued;
    this.onRemoteNoteProjectionUpdated = options.onRemoteNoteProjectionUpdated;
  }

  onCrdtQueued(listener: (noteId: string) => void): () => void {
    this.crdtQueuedListeners.add(listener);
    return () => this.crdtQueuedListeners.delete(listener);
  }

  isNoteOpen(noteId: string): boolean {
    return this.entries.has(noteId);
  }

  getOpenNoteIds(): string[] {
    return Array.from(this.entries.keys());
  }

  getOpenSession(noteId: string): { ydoc: Y.Doc; remoteUpdateQueue: RemoteUpdateQueue } | undefined {
    const entry = this.entries.get(noteId);
    if (!entry) return undefined;
    return { ydoc: entry.ydoc, remoteUpdateQueue: entry.remoteQueue };
  }

  /**
   * Lazily hydrates a note's Y.Doc from Dexie `note_yjs_states` (cold start never touches Yjs states).
   */
  async openNote(noteId: string): Promise<NoteDocSession> {
    await this.repo.init();

    let entry = this.entries.get(noteId);
    if (!entry) {
      const ydoc = new Y.Doc();
      const stored = await this.repo.db.note_yjs_states.get(noteId);
      if (stored) {
        if (stored.snapshot_bytes && stored.snapshot_bytes.byteLength > 0) {
          Y.applyUpdate(ydoc, stored.snapshot_bytes, 'hydrate');
        }
        for (const u of stored.pending_updates) {
          if (u && u.byteLength > 0) {
            Y.applyUpdate(ydoc, u, 'hydrate');
          }
        }
      }

      const remoteQueue = createRemoteUpdateQueue(ydoc, () => {
        const extracted = extractProjectionFromYDoc(ydoc);
        void this.recomputeLocalProjection(noteId, extracted);
      });

      const createdEntry: ManagedNoteEntry = {
        noteId,
        ydoc,
        remoteQueue,
        refCount: 0,
        localBuffer: [],
        debounceTimer: null,
        pendingProjection: null,
        flushPromise: Promise.resolve(),
        updateHandler: (update: Uint8Array, origin: unknown) => {
          if (origin === 'remote' || origin === 'hydrate') return;
          createdEntry.localBuffer.push(update);
          if (createdEntry.debounceTimer !== null) {
            clearTimeout(createdEntry.debounceTimer);
          }
          createdEntry.debounceTimer = setTimeout(() => {
            createdEntry.debounceTimer = null;
            void this.flushEntry(createdEntry);
          }, this.debounceMs);
        },
      };

      ydoc.on('update', createdEntry.updateHandler);
      this.entries.set(noteId, createdEntry);
      entry = createdEntry;
    }

    entry.refCount += 1;
    let released = false;
    const activeEntry = entry;

    return {
      noteId,
      ydoc: activeEntry.ydoc,
      remoteUpdateQueue: activeEntry.remoteQueue,
      updateProjection: (projection) => {
        activeEntry.pendingProjection = projection;
      },
      flush: () => this.flushEntry(activeEntry),
      release: async () => {
        if (released) return;
        released = true;
        await this.flushEntry(activeEntry);
        activeEntry.refCount -= 1;
        if (activeEntry.refCount <= 0) {
          if (activeEntry.debounceTimer !== null) {
            clearTimeout(activeEntry.debounceTimer);
            activeEntry.debounceTimer = null;
          }
          activeEntry.remoteQueue.flush();
          activeEntry.ydoc.off('update', activeEntry.updateHandler);
          activeEntry.ydoc.destroy();
          this.entries.delete(noteId);
        }
      },
    };
  }

  private async recomputeLocalProjection(
    noteId: string,
    extracted: ExtractedYjsProjection,
  ): Promise<void> {
    const hlc = await this.repo.tickHlc();
    await this.repo.updateNoteProjection(
      noteId,
      {
        plain_text: extracted.plainText,
        excerpt: extracted.excerpt,
        cover_blob_hash: extracted.coverBlobHash,
        hlc,
      },
      false,
    );
    this.onRemoteNoteProjectionUpdated?.(noteId, extracted);
  }

  private flushEntry(entry: ManagedNoteEntry): Promise<void> {
    if (entry.debounceTimer !== null) {
      clearTimeout(entry.debounceTimer);
      entry.debounceTimer = null;
    }

    entry.flushPromise = entry.flushPromise.then(async () => {
      if (entry.localBuffer.length === 0) return;

      const batch = entry.localBuffer;
      entry.localBuffer = [];
      const merged = batch.length === 1 ? batch[0]! : Y.mergeUpdates(batch);
      const customProj = entry.pendingProjection;
      entry.pendingProjection = null;

      const fallback = extractProjectionFromYDoc(entry.ydoc);
      const hlc = await this.repo.tickHlc();
      const note = await this.repo.db.notes.get(entry.noteId);

      const projection: CrdtProjectionPayload = {
        title: customProj?.title ?? note?.title ?? '',
        plain_text: customProj?.plain_text ?? fallback.plainText,
        excerpt: customProj?.excerpt ?? fallback.excerpt,
        cover_blob_hash: customProj?.cover_blob_hash ?? fallback.coverBlobHash,
        blob_hashes: customProj?.blob_hashes ?? fallback.blobHashes,
        hlc,
      };

      const opId = generateUUIDv7();
      const db = this.repo.db;

      await db.transaction('rw', [db.note_yjs_states, db.notes, db.sync_outbox, db.sync_meta], async () => {
        const existingState = await db.note_yjs_states.get(entry.noteId);
        const pendingUpdates = existingState ? [...existingState.pending_updates, merged] : [merged];
        await db.note_yjs_states.put({
          note_id: entry.noteId,
          snapshot_bytes: existingState?.snapshot_bytes ?? null,
          covers_seq: existingState?.covers_seq ?? 0,
          pending_updates: pendingUpdates,
          local_dirty: 1,
        });

        await db.sync_outbox.add({
          op_id: opId,
          kind: 'note_crdt',
          entity_id: entry.noteId,
          hlc,
          payload: {
            op_id: opId,
            update_b64: bytesToBase64(merged),
            projection,
          },
          created_at: Date.now(),
          retry_count: 0,
          last_error: null,
        });
      });

      await this.repo.updateNoteProjection(
        entry.noteId,
        {
          title: projection.title,
          plain_text: projection.plain_text,
          excerpt: projection.excerpt,
          cover_blob_hash: projection.cover_blob_hash,
          hlc,
        },
        false,
      );

      this.onLocalCrdtQueued?.(entry.noteId);
      for (const fn of this.crdtQueuedListeners) {
        fn(entry.noteId);
      }
    });

    return entry.flushPromise;
  }

  async flushNote(noteId: string): Promise<void> {
    const entry = this.entries.get(noteId);
    if (entry) {
      await this.flushEntry(entry);
    }
  }

  async flushAll(): Promise<void> {
    await Promise.all(Array.from(this.entries.values()).map((e) => this.flushEntry(e)));
  }

  /**
   * Pulls latest CRDT snapshot/updates for a note from server, persists locally,
   * and feeds updates into the live Y.Doc via RemoteUpdateQueue (IME-safe!).
   */
  async pullNoteCrdt(noteId: string, apiClient: SyncApiClient, signal?: AbortSignal): Promise<boolean> {
    await this.repo.init();
    const note = await this.repo.db.notes.get(noteId);
    const state = await this.repo.db.note_yjs_states.get(noteId);
    const afterSeq = Math.max(note?.last_crdt_seq ?? 0, state?.covers_seq ?? 0);

    const res = await apiClient.getCrdtState(noteId, afterSeq, signal);
    const snapshotBytes = res.snapshot_b64 ? base64ToBytes(res.snapshot_b64) : null;
    const updateChunks = res.updates.map((u) => base64ToBytes(u.update_b64));

    if (!snapshotBytes && updateChunks.length === 0) {
      if (res.latest_crdt_seq > afterSeq && note) {
        await this.repo.db.notes.update(noteId, { last_crdt_seq: res.latest_crdt_seq });
      }
      return false;
    }

    const db = this.repo.db;
    await db.transaction('rw', [db.note_yjs_states, db.notes], async () => {
      const curState = await db.note_yjs_states.get(noteId);
      const nextSnapshot = snapshotBytes ?? curState?.snapshot_bytes ?? null;
      const nextCoversSeq = snapshotBytes ? res.covers_seq : (curState?.covers_seq ?? 0);

      // Merge newly received remote updates into local snapshot store when doc isn't dirty
      const combinedUpdates: Uint8Array[] = [];
      if (curState?.snapshot_bytes && !snapshotBytes) {
        // Keep existing snapshot
      }
      if (curState?.pending_updates) {
        combinedUpdates.push(...curState.pending_updates);
      }
      combinedUpdates.push(...updateChunks);

      // Fold remote updates into a clean merged snapshot_bytes if there are many chunks
      let persistedSnapshot = nextSnapshot;
      let persistedPending = combinedUpdates;
      if (combinedUpdates.length > 0) {
        const tmp = new Y.Doc();
        try {
          if (persistedSnapshot && persistedSnapshot.byteLength > 0) {
            Y.applyUpdate(tmp, persistedSnapshot);
          }
          for (const chunk of combinedUpdates) {
            if (chunk.byteLength > 0) Y.applyUpdate(tmp, chunk);
          }
          persistedSnapshot = Y.encodeStateAsUpdate(tmp);
          persistedPending = [];
        } finally {
          tmp.destroy();
        }
      }

      await db.note_yjs_states.put({
        note_id: noteId,
        snapshot_bytes: persistedSnapshot,
        covers_seq: Math.max(nextCoversSeq, res.latest_crdt_seq),
        pending_updates: persistedPending,
        local_dirty: curState?.local_dirty ?? 0,
      });

      const curNote = await db.notes.get(noteId);
      if (curNote && res.latest_crdt_seq > curNote.last_crdt_seq) {
        await db.notes.update(noteId, { last_crdt_seq: res.latest_crdt_seq });
      }
    });

    const openEntry = this.entries.get(noteId);
    if (openEntry) {
      const incomingParts: Uint8Array[] = [];
      if (snapshotBytes && snapshotBytes.byteLength > 0) incomingParts.push(snapshotBytes);
      for (const chunk of updateChunks) {
        if (chunk.byteLength > 0) incomingParts.push(chunk);
      }
      if (incomingParts.length > 0) {
        const mergedIncoming =
          incomingParts.length === 1 ? incomingParts[0]! : Y.mergeUpdates(incomingParts);
        openEntry.remoteQueue.enqueue(mergedIncoming);
      }
    } else {
      // Note not currently open: recompute accurate plain_text from persisted merged state
      const persisted = await db.note_yjs_states.get(noteId);
      if (persisted?.snapshot_bytes && persisted.snapshot_bytes.byteLength > 0) {
        const tmp = new Y.Doc();
        try {
          Y.applyUpdate(tmp, persisted.snapshot_bytes);
          const extracted = extractProjectionFromYDoc(tmp);
          await this.recomputeLocalProjection(noteId, extracted);
        } finally {
          tmp.destroy();
        }
      }
    }

    return true;
  }

  /**
   * Produces a full-state snapshot from the note's Y.Doc, self-verifies it by decoding into
   * a fresh blank `new Y.Doc()`, computes `snapshot_sha256`, and uploads to POST /crdt/snapshot.
   */
  async compactNote(
    noteId: string,
    coversSeq: number,
    apiClient: SyncApiClient,
    opts?: { allowShrink?: boolean; signal?: AbortSignal },
  ): Promise<boolean> {
    await this.repo.init();
    const state = await this.repo.db.note_yjs_states.get(noteId);
    const prevCoversSeq = state?.covers_seq ?? 0;

    let tempDoc: Y.Doc | null = null;
    let sourceDoc: Y.Doc;

    const openEntry = this.entries.get(noteId);
    if (openEntry) {
      openEntry.remoteQueue.flush();
      sourceDoc = openEntry.ydoc;
    } else {
      tempDoc = new Y.Doc();
      if (state?.snapshot_bytes && state.snapshot_bytes.byteLength > 0) {
        Y.applyUpdate(tempDoc, state.snapshot_bytes);
      }
      for (const u of state?.pending_updates ?? []) {
        if (u.byteLength > 0) Y.applyUpdate(tempDoc, u);
      }
      sourceDoc = tempDoc;
    }

    try {
      const snapshotBytes = Y.encodeStateAsUpdate(sourceDoc);
      const stateVectorBytes = Y.encodeStateVector(sourceDoc);

      // Mandatory client-side self-verification before uploading opaque snapshot (#18 #5)
      if (!verifyYjsSnapshot(snapshotBytes, stateVectorBytes)) {
        return false;
      }

      const snapshotSha256 = await sha256Hex(snapshotBytes);

      try {
        const res = await apiClient.postCrdtSnapshot(
          noteId,
          {
            covers_seq: coversSeq,
            prev_covers_seq: prevCoversSeq,
            snapshot_b64: bytesToBase64(snapshotBytes),
            state_vector_b64: bytesToBase64(stateVectorBytes),
            snapshot_sha256: snapshotSha256,
            allow_shrink: opts?.allowShrink,
          },
          opts?.signal,
        );

        await this.repo.db.note_yjs_states.put({
          note_id: noteId,
          snapshot_bytes: snapshotBytes,
          covers_seq: res.covers_seq,
          pending_updates: [],
          local_dirty: 0,
        });
        return true;
      } catch (err) {
        if (err instanceof SnapshotConflictError) {
          if (state && err.currentCoversSeq > state.covers_seq) {
            await this.repo.db.note_yjs_states.update(noteId, {
              covers_seq: err.currentCoversSeq,
            });
          }
          return false;
        }
        throw err;
      }
    } finally {
      tempDoc?.destroy();
    }
  }

  /**
   * Encodes full Y.Doc state for a note (used during two-island first merge).
   */
  async encodeFullNoteState(noteId: string): Promise<Uint8Array | null> {
    const openEntry = this.entries.get(noteId);
    if (openEntry) {
      await this.flushEntry(openEntry);
      return Y.encodeStateAsUpdate(openEntry.ydoc);
    }

    const stored = await this.repo.db.note_yjs_states.get(noteId);
    if (!stored) return null;
    if (!stored.snapshot_bytes && stored.pending_updates.length === 0) return null;

    const tmp = new Y.Doc();
    try {
      if (stored.snapshot_bytes && stored.snapshot_bytes.byteLength > 0) {
        Y.applyUpdate(tmp, stored.snapshot_bytes);
      }
      for (const u of stored.pending_updates) {
        if (u.byteLength > 0) Y.applyUpdate(tmp, u);
      }
      return Y.encodeStateAsUpdate(tmp);
    } finally {
      tmp.destroy();
    }
  }
}

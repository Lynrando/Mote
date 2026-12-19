import type { MoteApiClient } from '../api/client';
import type {
  BacklinkItem,
  GraphData,
  InboxItem,
  InboxPolicy,
  NotePreview,
  SkillSummary,
  SkillSyncConfig,
  SkillTargetInfo,
  Template,
  UnlinkedMention,
  WhiteboardDetail,
} from '../types/mote';

/* -------------------------------------------------------------------------- */
/* Note Preview Bounded LRU + localStorage Persistence                        */
/* -------------------------------------------------------------------------- */

const MAX_PREVIEW_CACHE = 120;
const PERSIST_STORAGE_KEY = 'mote:note-previews:v1';
const PERSIST_MAX_ENTRIES = 80;
const PERSIST_MAX_BYTES = 96 * 1024;
const PERSIST_DEBOUNCE_MS = 250;

export const notePreviewCacheMap = new Map<string, NotePreview>();
export const notePreviewInFlightKeys = new Set<string>();
export const notePreviewListeners = new Set<() => void>();
let persistedPreviewsHydrated = false;
let previewPersistTimer: ReturnType<typeof setTimeout> | null = null;

export function ensureNotePreviewsHydrated(): void {
  if (persistedPreviewsHydrated) return;
  persistedPreviewsHydrated = true;
  if (typeof window === 'undefined' || !window.localStorage) return;
  try {
    const raw = window.localStorage.getItem(PERSIST_STORAGE_KEY);
    if (!raw) return;
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed)) return;
    for (const entry of parsed) {
      if (!Array.isArray(entry) || entry.length !== 2) continue;
      const [key, val] = entry as [unknown, unknown];
      if (typeof key !== 'string' || !val || typeof val !== 'object') continue;
      if (notePreviewCacheMap.has(key)) continue;
      const p = val as NotePreview;
      notePreviewCacheMap.set(key, {
        updated_at: typeof p.updated_at === 'number' ? p.updated_at : 0,
        cover_blob_hash: typeof p.cover_blob_hash === 'string' ? p.cover_blob_hash : '',
        blocks: Array.isArray(p.blocks) ? p.blocks : [],
      });
    }
  } catch {
    // Ignore corrupt or unavailable localStorage
  }
}

function flushPersistNotePreviews(): void {
  previewPersistTimer = null;
  if (typeof window === 'undefined' || !window.localStorage) return;
  try {
    const entries = Array.from(notePreviewCacheMap.entries()).slice(-PERSIST_MAX_ENTRIES);
    const out: Array<[string, NotePreview]> = [];
    let bytes = 2; // "[]"
    for (let i = entries.length - 1; i >= 0; i--) {
      const item = entries[i];
      const serialized = JSON.stringify(item);
      if (bytes + serialized.length + 1 > PERSIST_MAX_BYTES) break;
      out.push(item);
      bytes += serialized.length + 1;
    }
    out.reverse();
    window.localStorage.setItem(PERSIST_STORAGE_KEY, JSON.stringify(out));
  } catch {
    // QuotaExceededError or private browsing — fail silently
  }
}

function schedulePersistNotePreviews(): void {
  if (typeof window === 'undefined' || !window.localStorage) return;
  if (previewPersistTimer) clearTimeout(previewPersistTimer);
  previewPersistTimer = setTimeout(flushPersistNotePreviews, PERSIST_DEBOUNCE_MS);
}

export function getNotePreviewCached(key: string): NotePreview | undefined {
  ensureNotePreviewsHydrated();
  const hit = notePreviewCacheMap.get(key);
  if (!hit) return undefined;
  notePreviewCacheMap.delete(key);
  notePreviewCacheMap.set(key, hit);
  return hit;
}

export function setNotePreviewCached(key: string, preview: NotePreview): void {
  ensureNotePreviewsHydrated();
  if (notePreviewCacheMap.has(key)) {
    notePreviewCacheMap.delete(key);
  } else if (notePreviewCacheMap.size >= MAX_PREVIEW_CACHE) {
    const oldest = notePreviewCacheMap.keys().next().value;
    if (oldest !== undefined) notePreviewCacheMap.delete(oldest);
  }
  notePreviewCacheMap.set(key, preview);
  schedulePersistNotePreviews();
}

export function notifyNotePreviewListeners(): void {
  for (const fn of notePreviewListeners) fn();
}

export function clearNotePreviewCache(clearPersisted = false): void {
  notePreviewCacheMap.clear();
  notePreviewInFlightKeys.clear();
  if (previewPersistTimer) {
    clearTimeout(previewPersistTimer);
    previewPersistTimer = null;
  }
  if (clearPersisted) {
    persistedPreviewsHydrated = false;
    try {
      if (typeof window !== 'undefined' && window.localStorage) {
        window.localStorage.removeItem(PERSIST_STORAGE_KEY);
      }
    } catch {
      // ignore
    }
  }
  notifyNotePreviewListeners();
}

/* -------------------------------------------------------------------------- */
/* Inbox Warm Cache & Prefetcher                                              */
/* -------------------------------------------------------------------------- */

export interface InboxStreamCacheEntry {
  items: InboxItem[];
  activeCount: number;
  staleCount: number;
  policy: InboxPolicy | null;
}

export const warmInboxCache = new Map<string, InboxStreamCacheEntry>();
const inflightInbox = new Map<string, Promise<InboxStreamCacheEntry | null>>();

export function clearWarmInboxCache(): void {
  warmInboxCache.clear();
  inflightInbox.clear();
}

export function prefetchInbox(api: MoteApiClient): Promise<InboxStreamCacheEntry | null> {
  const apiBase = api.getBaseUrl();
  const key = `${apiBase}::active::`;
  const existing = warmInboxCache.get(key);
  if (existing) return Promise.resolve(existing);
  const pending = inflightInbox.get(key);
  if (pending) return pending;
  const p = api
    .listInbox({ state: 'active', limit: 200 })
    .then((res) => {
      const next: InboxStreamCacheEntry = {
        items: res.items || [],
        activeCount: res.active_count || 0,
        staleCount: res.stale_count || 0,
        policy: res.policy ?? null,
      };
      warmInboxCache.set(key, next);
      return next;
    })
    .catch(() => null)
    .finally(() => {
      inflightInbox.delete(key);
    });
  inflightInbox.set(key, p);
  return p;
}

/* -------------------------------------------------------------------------- */
/* Skills Warm Cache & Prefetcher                                             */
/* -------------------------------------------------------------------------- */

export interface SkillsWarmCacheEntry {
  skills: SkillSummary[];
  targets: SkillTargetInfo[];
  config?: SkillSyncConfig;
}

export const warmSkillsCache = new Map<string, SkillsWarmCacheEntry>();
const inflightSkills = new Map<string, Promise<SkillsWarmCacheEntry | null>>();

export function clearWarmSkillsCache(): void {
  warmSkillsCache.clear();
  inflightSkills.clear();
}

export function prefetchSkills(api: MoteApiClient): Promise<SkillsWarmCacheEntry | null> {
  const key = api.getBaseUrl();
  const existing = warmSkillsCache.get(key);
  if (existing) return Promise.resolve(existing);
  const pending = inflightSkills.get(key);
  if (pending) return pending;
  const p = api
    .listSkills()
    .then((res) => {
      const next: SkillsWarmCacheEntry = {
        skills: res.skills || [],
        targets: res.targets || [],
        config: res.config,
      };
      warmSkillsCache.set(key, next);
      return next;
    })
    .catch(() => null)
    .finally(() => {
      inflightSkills.delete(key);
    });
  inflightSkills.set(key, p);
  return p;
}

/* -------------------------------------------------------------------------- */
/* Collection Templates Warm Cache                                            */
/* -------------------------------------------------------------------------- */

export interface CollectionTemplatesWarmEntry {
  sig: string;
  templates: Template[];
}

export const warmCollectionTemplatesCache = new Map<string, CollectionTemplatesWarmEntry>();

export function clearWarmCollectionTemplatesCache(): void {
  warmCollectionTemplatesCache.clear();
}

/* -------------------------------------------------------------------------- */
/* Whiteboard Bounded LRU Warm Cache (max 24) & Prefetcher                    */
/* -------------------------------------------------------------------------- */

const MAX_WHITEBOARD_CACHE = 8;
export const warmWhiteboardCache = new Map<string, WhiteboardDetail>();
const inflightWhiteboard = new Map<string, Promise<WhiteboardDetail | null>>();

export function getWarmWhiteboard(apiBase: string, id: string): WhiteboardDetail | undefined {
  const key = `${apiBase}::${id}`;
  const hit = warmWhiteboardCache.get(key);
  if (!hit) return undefined;
  warmWhiteboardCache.delete(key);
  warmWhiteboardCache.set(key, hit);
  return hit;
}

export function setWarmWhiteboard(apiBase: string, detail: WhiteboardDetail): void {
  const key = `${apiBase}::${detail.id}`;
  if (warmWhiteboardCache.has(key)) {
    warmWhiteboardCache.delete(key);
  } else if (warmWhiteboardCache.size >= MAX_WHITEBOARD_CACHE) {
    const oldest = warmWhiteboardCache.keys().next().value;
    if (oldest !== undefined) warmWhiteboardCache.delete(oldest);
  }
  warmWhiteboardCache.set(key, detail);
}

export function clearWarmWhiteboardCache(): void {
  warmWhiteboardCache.clear();
  inflightWhiteboard.clear();
}

export function prefetchWhiteboard(api: MoteApiClient, id: string): Promise<WhiteboardDetail | null> {
  if (!id) return Promise.resolve(null);
  const apiBase = api.getBaseUrl();
  const hit = getWarmWhiteboard(apiBase, id);
  if (hit) return Promise.resolve(hit);
  const key = `${apiBase}::${id}`;
  const pending = inflightWhiteboard.get(key);
  if (pending) return pending;
  const p = api
    .getWhiteboard(id)
    .then((wb) => {
      setWarmWhiteboard(apiBase, wb);
      return wb;
    })
    .catch(() => null)
    .finally(() => {
      inflightWhiteboard.delete(key);
    });
  inflightWhiteboard.set(key, p);
  return p;
}

/* -------------------------------------------------------------------------- */
/* Note Backlinks / Unlinked Mentions Bounded Warm Cache (max 64)             */
/* -------------------------------------------------------------------------- */

const MAX_NOTE_REFS_CACHE = 24;

export interface NoteRefsWarmEntry {
  backlinks: BacklinkItem[];
  unlinked: UnlinkedMention[];
}

export const warmNoteRefsCache = new Map<string, NoteRefsWarmEntry>();

export function getWarmNoteRefs(key: string): NoteRefsWarmEntry | undefined {
  const hit = warmNoteRefsCache.get(key);
  if (!hit) return undefined;
  warmNoteRefsCache.delete(key);
  warmNoteRefsCache.set(key, hit);
  return hit;
}

export function setWarmNoteRefs(key: string, entry: NoteRefsWarmEntry): void {
  if (warmNoteRefsCache.has(key)) {
    warmNoteRefsCache.delete(key);
  } else if (warmNoteRefsCache.size >= MAX_NOTE_REFS_CACHE) {
    const oldest = warmNoteRefsCache.keys().next().value;
    if (oldest !== undefined) warmNoteRefsCache.delete(oldest);
  }
  warmNoteRefsCache.set(key, entry);
}

export function clearWarmNoteRefsCache(): void {
  warmNoteRefsCache.clear();
}

/* -------------------------------------------------------------------------- */
/* Graph Warm Cache & Prefetcher                                              */
/* -------------------------------------------------------------------------- */

export interface GraphWarmCache {
  apiBase: string;
  data: GraphData;
  fingerprint: string;
  positions: Map<string, { x: number; y: number }>;
  dim: { w: number; h: number };
  viewport?: { x: number; y: number; zoom: number };
  stale?: boolean;
}

let warmGraphCacheState: GraphWarmCache | null = null;
const inflightGraph = new Map<string, Promise<GraphData | null>>();

export function graphDataFingerprint(g: GraphData): string {
  const nIds = g.nodes.map((n) => `${n.id}:${n.label}:${n.degree}`).join('|');
  const eIds = g.edges.map((e) => `${e.source}>${e.target}`).join('|');
  return `${nIds}#${eIds}`;
}

export function getWarmGraphCache(): GraphWarmCache | null {
  return warmGraphCacheState;
}

export function setWarmGraphCache(next: GraphWarmCache | null): void {
  warmGraphCacheState = next;
}

export function markWarmGraphStale(): void {
  if (warmGraphCacheState) {
    warmGraphCacheState.stale = true;
  }
}

export function clearWarmGraphCache(): void {
  warmGraphCacheState = null;
  inflightGraph.clear();
}

export function prefetchGraph(api: MoteApiClient): Promise<GraphData | null> {
  const apiBase = api.getBaseUrl();
  if (warmGraphCacheState && warmGraphCacheState.apiBase === apiBase && !warmGraphCacheState.stale) {
    return Promise.resolve(warmGraphCacheState.data);
  }
  const pending = inflightGraph.get(apiBase);
  if (pending) return pending;
  const p = api
    .getGraph()
    .then((res) => {
      const fp = graphDataFingerprint(res);
      if (warmGraphCacheState && warmGraphCacheState.apiBase === apiBase) {
        warmGraphCacheState.data = res;
        warmGraphCacheState.fingerprint = fp;
        warmGraphCacheState.stale = false;
      } else {
        warmGraphCacheState = {
          apiBase,
          data: res,
          fingerprint: fp,
          positions: new Map(),
          dim: { w: 0, h: 0 },
          stale: false,
        };
      }
      return res;
    })
    .catch(() => null)
    .finally(() => {
      inflightGraph.delete(apiBase);
    });
  inflightGraph.set(apiBase, p);
  return p;
}

/** Clears all per-view warm caches (Inbox, Skills, Collection Templates, Whiteboard, Note Refs, Graph). */
export function clearAllWarmViewCaches(): void {
  clearWarmInboxCache();
  clearWarmSkillsCache();
  clearWarmCollectionTemplatesCache();
  clearWarmWhiteboardCache();
  clearWarmNoteRefsCache();
  clearWarmGraphCache();
}

/**
 * Reclaims transient warm caches when the window is hidden or backgrounded so
 * Renderer PartitionAlloc / V8 heap settles cleanly without losing localStorage previews.
 */
export function trimWarmCachesForBackground(keepPreviewCount = 36): void {
  clearAllWarmViewCaches();
  const limit = Math.max(0, keepPreviewCount);
  while (notePreviewCacheMap.size > limit) {
    const oldest = notePreviewCacheMap.keys().next().value;
    if (oldest === undefined) break;
    notePreviewCacheMap.delete(oldest);
  }
}

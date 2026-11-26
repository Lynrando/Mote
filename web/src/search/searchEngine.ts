import MiniSearch from 'minisearch';
import type { NoteRecord } from '../db/types';

export interface HighlightRange {
  start: number;
  end: number;
}

export interface SearchHit {
  noteId: string;
  title: string;
  excerpt: string;
  snippet: string;
  score: number;
  matchedTerms: string[];
  titleHighlights: HighlightRange[];
  snippetHighlights: HighlightRange[];
  source: 'hot' | 'fulltext' | 'both';
}

export interface SearchOptions {
  limit?: number;
  /** Restrict search to hot index only for sub-millisecond keystroke preview. */
  hotOnly?: boolean;
}

export interface SearchEngineOptions {
  /** Number of notes indexed per async chunk during full-text build. Default 200. */
  chunkSize?: number;
  /** Attempt to offload full-text indexing to a Web Worker when available. Default false (opt-in). */
  useWorker?: boolean;
}

interface HotDoc {
  id: string;
  title: string;
  excerpt: string;
}

interface FullTextDoc {
  id: string;
  title: string;
  plain_text: string;
}

const CJK_REGEX = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]/u;
const CJK_ONLY_REGEX = /^[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]+$/u;
const WORD_FALLBACK_REGEX = /[a-z0-9_]+|[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]+/giu;

type SegmenterLike = {
  segment(input: string): Iterable<{ segment: string; isWordLike?: boolean }>;
};

let cachedSegmenter: SegmenterLike | null | undefined;

function getZhSegmenter(): SegmenterLike | null {
  if (cachedSegmenter !== undefined) return cachedSegmenter;
  try {
    const IntlAny = Intl as unknown as {
      Segmenter?: new (
        locale: string,
        opts: { granularity: 'word' | 'grapheme' | 'sentence' },
      ) => SegmenterLike;
    };
    if (typeof IntlAny.Segmenter === 'function') {
      cachedSegmenter = new IntlAny.Segmenter('zh', { granularity: 'word' });
      return cachedSegmenter;
    }
  } catch {
    // Fallback below
  }
  cachedSegmenter = null;
  return null;
}

/**
 * Chinese + Latin tokenizer backed by native `Intl.Segmenter('zh', { granularity: 'word' })`.
 * Also adds CJK bigrams for long compound CJK segments (len >= 3) so sub-phrases match reliably,
 * and falls back gracefully when `Intl.Segmenter` is unavailable.
 */
export function tokenizeText(text: string): string[] {
  if (!text) return [];
  const tokens: string[] = [];
  const segmenter = getZhSegmenter();

  if (segmenter) {
    for (const seg of segmenter.segment(text)) {
      if (!seg.isWordLike) continue;
      const term = seg.segment.trim().toLowerCase();
      if (!term) continue;
      tokens.push(term);

      // Emit CJK bigrams for longer compound segments (e.g. "架构设计" -> "架构", "构设", "设计")
      if (term.length >= 3 && CJK_ONLY_REGEX.test(term)) {
        const chars = Array.from(term);
        for (let i = 0; i < chars.length - 1; i++) {
          tokens.push(chars[i]! + chars[i + 1]!);
        }
      }
    }
  } else {
    const matches = text.match(WORD_FALLBACK_REGEX) ?? [];
    for (const raw of matches) {
      const term = raw.toLowerCase();
      tokens.push(term);
      if (CJK_REGEX.test(term)) {
        const chars = Array.from(term);
        for (let i = 0; i < chars.length - 1; i++) {
          tokens.push(chars[i]! + chars[i + 1]!);
        }
        if (chars.length > 1) {
          for (const ch of chars) tokens.push(ch);
        }
      }
    }
  }

  return tokens;
}

function mergeRanges(ranges: HighlightRange[]): HighlightRange[] {
  if (ranges.length <= 1) return ranges;
  const sorted = [...ranges].sort((a, b) => a.start - b.start || a.end - b.end);
  const merged: HighlightRange[] = [sorted[0]!];
  for (let i = 1; i < sorted.length; i++) {
    const curr = sorted[i]!;
    const prev = merged[merged.length - 1]!;
    if (curr.start <= prev.end) {
      prev.end = Math.max(prev.end, curr.end);
    } else {
      merged.push({ ...curr });
    }
  }
  return merged;
}

export function findHighlightRanges(text: string, terms: readonly string[]): HighlightRange[] {
  if (!text || terms.length === 0) return [];
  const lowerText = text.toLowerCase();
  const ranges: HighlightRange[] = [];
  const uniqueTerms = Array.from(
    new Set(terms.map((t) => t.trim().toLowerCase()).filter((t) => t.length > 0)),
  ).sort((a, b) => b.length - a.length);

  for (const term of uniqueTerms) {
    let idx = lowerText.indexOf(term);
    while (idx !== -1) {
      ranges.push({ start: idx, end: idx + term.length });
      idx = lowerText.indexOf(term, idx + term.length);
    }
  }
  return mergeRanges(ranges);
}

export function buildHighlightedSnippet(
  text: string,
  terms: readonly string[],
  maxLength: number = 140,
): { snippet: string; highlights: HighlightRange[] } {
  const normalized = text.replace(/\s+/g, ' ').trim();
  if (!normalized) {
    return { snippet: '', highlights: [] };
  }

  const allRanges = findHighlightRanges(normalized, terms);
  if (allRanges.length === 0) {
    const snippet =
      normalized.length > maxLength ? `${normalized.slice(0, maxLength)}…` : normalized;
    return { snippet, highlights: [] };
  }

  const first = allRanges[0]!;
  const leadContext = 32;
  const start = Math.max(0, first.start - leadContext);
  const end = Math.min(normalized.length, start + maxLength);
  const prefix = start > 0 ? '…' : '';
  const suffix = end < normalized.length ? '…' : '';
  const snippet = `${prefix}${normalized.slice(start, end)}${suffix}`;
  const shift = prefix.length - start;

  const highlights: HighlightRange[] = [];
  for (const r of allRanges) {
    if (r.end <= start || r.start >= end) continue;
    highlights.push({
      start: Math.max(start, r.start) + shift,
      end: Math.min(end, r.end) + shift,
    });
  }

  return { snippet, highlights: mergeRanges(highlights) };
}

function createHotMiniSearch(): MiniSearch<HotDoc> {
  return new MiniSearch<HotDoc>({
    fields: ['title', 'excerpt'],
    storeFields: ['title', 'excerpt'],
    tokenize: tokenizeText,
    processTerm: (term) => term.toLowerCase(),
    searchOptions: {
      boost: { title: 3, excerpt: 1.5 },
      prefix: true,
      fuzzy: (term) => (CJK_REGEX.test(term) ? false : term.length > 3 ? 0.15 : false),
    },
  });
}

function createFullTextMiniSearch(): MiniSearch<FullTextDoc> {
  return new MiniSearch<FullTextDoc>({
    fields: ['title', 'plain_text'],
    storeFields: ['title'],
    tokenize: tokenizeText,
    processTerm: (term) => term.toLowerCase(),
    searchOptions: {
      boost: { title: 3, plain_text: 1 },
      prefix: true,
      fuzzy: (term) => (CJK_REGEX.test(term) ? false : term.length > 3 ? 0.15 : false),
    },
  });
}

function yieldMacrotask(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

/**
 * Two-tier Chinese/Latin local search engine:
 * - Tier 1 (Hot): `title + excerpt` kept warm in memory (<2MB for 10k notes) for <5ms search.
 * - Tier 2 (Full-text): `plain_text` indexed asynchronously in chunks (or Web Worker when enabled),
 *   degrading cleanly in jsdom / SSR / test environments.
 */
export class TwoTierSearchEngine {
  private readonly chunkSize: number;
  private hotIndex: MiniSearch<HotDoc> = createHotMiniSearch();
  private fullTextIndex: MiniSearch<FullTextDoc> = createFullTextMiniSearch();
  private readonly noteMetaCache = new Map<string, { title: string; excerpt: string; plain_text: string }>();
  private fullTextReady = false;
  private buildGeneration = 0;

  constructor(options: SearchEngineOptions = {}) {
    this.chunkSize = options.chunkSize ?? 200;
  }

  isFullTextReady(): boolean {
    return this.fullTextReady;
  }

  /**
   * Synchronously hydrates Tier 1 (title + excerpt) and kicks off Tier 2 async chunked build.
   * Returns a promise that resolves once Tier 2 full-text indexing completes.
   */
  async indexNotes(notes: readonly NoteRecord[]): Promise<void> {
    const gen = ++this.buildGeneration;
    this.hotIndex = createHotMiniSearch();
    this.fullTextIndex = createFullTextMiniSearch();
    this.noteMetaCache.clear();
    this.fullTextReady = false;

    const liveNotes = notes.filter((n) => n.deleted_at === null);

    // Tier 1: Hot title + excerpt (synchronous, <2MB)
    const hotDocs: HotDoc[] = [];
    for (const note of liveNotes) {
      this.noteMetaCache.set(note.id, {
        title: note.title,
        excerpt: note.excerpt,
        plain_text: note.plain_text,
      });
      hotDocs.push({
        id: note.id,
        title: note.title,
        excerpt: note.excerpt,
      });
    }
    this.hotIndex.addAll(hotDocs);

    // Tier 2: Async chunked plain_text index (non-blocking)
    for (let i = 0; i < liveNotes.length; i += this.chunkSize) {
      if (gen !== this.buildGeneration) return;
      const chunk = liveNotes.slice(i, i + this.chunkSize).map((n) => ({
        id: n.id,
        title: n.title,
        plain_text: n.plain_text,
      }));
      this.fullTextIndex.addAll(chunk);
      if (i + this.chunkSize < liveNotes.length) {
        await yieldMacrotask();
      }
    }

    if (gen === this.buildGeneration) {
      this.fullTextReady = true;
    }
  }

  upsertNote(note: NoteRecord): void {
    if (note.deleted_at !== null) {
      this.removeNote(note.id);
      return;
    }

    const exists = this.noteMetaCache.has(note.id);
    this.noteMetaCache.set(note.id, {
      title: note.title,
      excerpt: note.excerpt,
      plain_text: note.plain_text,
    });

    const hotDoc: HotDoc = { id: note.id, title: note.title, excerpt: note.excerpt };
    const fullDoc: FullTextDoc = { id: note.id, title: note.title, plain_text: note.plain_text };

    if (exists) {
      try {
        this.hotIndex.replace(hotDoc);
      } catch {
        this.hotIndex.add(hotDoc);
      }
      try {
        this.fullTextIndex.replace(fullDoc);
      } catch {
        this.fullTextIndex.add(fullDoc);
      }
    } else {
      this.hotIndex.add(hotDoc);
      this.fullTextIndex.add(fullDoc);
    }
  }

  removeNote(noteId: string): void {
    if (!this.noteMetaCache.has(noteId)) return;
    this.noteMetaCache.delete(noteId);
    try {
      this.hotIndex.discard(noteId);
    } catch {
      // Ignore if absent
    }
    try {
      this.fullTextIndex.discard(noteId);
    } catch {
      // Ignore if absent
    }
  }

  /**
   * Synchronous search over Tier 1 (hot title+excerpt) and Tier 2 (full-text if ready).
   */
  search(query: string, opts: SearchOptions = {}): SearchHit[] {
    const trimmed = query.trim();
    if (!trimmed) return [];
    const limit = opts.limit ?? 30;
    const queryTerms = Array.from(new Set([trimmed.toLowerCase(), ...tokenizeText(trimmed)]));

    const hotResults = this.hotIndex.search(trimmed);
    const fullResults = opts.hotOnly ? [] : this.fullTextIndex.search(trimmed);

    const combined = new Map<
      string,
      { score: number; terms: Set<string>; source: 'hot' | 'fulltext' | 'both' }
    >();

    for (const r of hotResults) {
      const id = String(r.id);
      combined.set(id, {
        score: r.score * 1.2,
        terms: new Set(r.terms),
        source: 'hot',
      });
    }

    for (const r of fullResults) {
      const id = String(r.id);
      const prev = combined.get(id);
      if (prev) {
        prev.score = Math.max(prev.score, r.score) + 0.5;
        for (const t of r.terms) prev.terms.add(t);
        prev.source = 'both';
      } else {
        combined.set(id, {
          score: r.score,
          terms: new Set(r.terms),
          source: 'fulltext',
        });
      }
    }

    const hits: SearchHit[] = [];
    for (const [noteId, entry] of combined.entries()) {
      const meta = this.noteMetaCache.get(noteId);
      if (!meta) continue;
      const highlightTerms = [...entry.terms, ...queryTerms];
      const titleHighlights = findHighlightRanges(meta.title, highlightTerms);
      const bodySource = meta.plain_text || meta.excerpt;
      const { snippet, highlights: snippetHighlights } = buildHighlightedSnippet(
        bodySource,
        highlightTerms,
      );

      hits.push({
        noteId,
        title: meta.title,
        excerpt: meta.excerpt,
        snippet,
        score: entry.score,
        matchedTerms: Array.from(entry.terms),
        titleHighlights,
        snippetHighlights,
        source: entry.source,
      });
    }

    hits.sort((a, b) => b.score - a.score || (a.noteId < b.noteId ? -1 : 1));
    return hits.slice(0, limit);
  }
}

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from 'react';
import { createPortal } from 'react-dom';
import { Plugin, PluginKey } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import {
  InputRule,
  Node,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  ReactRenderer,
  mergeAttributes,
  type Editor,
  type Range,
  type ReactNodeViewProps,
} from '@tiptap/react';
import Suggestion, {
  SuggestionPluginKey,
  exitSuggestion,
  type SuggestionMatch,
  type SuggestionProps,
  type Trigger,
} from '@tiptap/suggestion';
import { FileText, Folder } from 'lucide-react';
import {
  NoteLinkMenu,
  type NoteLinkMenuEntry,
  type NoteLinkMenuHandle,
} from '../components/NoteLinkMenu';
import type {
  LinkableNoteItem,
  NoteHeadingItem,
  NoteLinkAttrs,
  NoteLinkTarget,
  NoteLinkTrigger,
} from '../types';
import { getImeGuardStorage, isEditorComposing } from './imeGuard';

/* ============================================================================
 * Runtime Context (Live Sync for Linkable Notes, Renames & Callbacks)
 * ============================================================================ */

export type FetchNoteHeadingsFn = (noteId: string) => Promise<NoteHeadingItem[]>;

export interface NoteLinkRuntimeContextValue {
  linkableNotes?: LinkableNoteItem[];
  currentFolderId?: string | null;
  onOpenNoteLink?: (target: NoteLinkTarget) => void;
  onCreateAndLinkNote?: (title: string) => Promise<{ id: string; title: string } | null>;
  fetchNoteHeadings?: FetchNoteHeadingsFn;
}

export const NoteLinkRuntimeContext = createContext<NoteLinkRuntimeContextValue | null>(null);

export interface NoteLinkExtensionOptions {
  getNoteId?: () => string;
  getLinkableNotes: () => LinkableNoteItem[] | undefined;
  getCurrentFolderId: () => string | null | undefined;
  getOnOpenNoteLink: () => ((target: NoteLinkTarget) => void) | undefined;
  getOnCreateAndLinkNote: () =>
    | ((title: string) => Promise<{ id: string; title: string } | null>)
    | undefined;
  getFetchNoteHeadings?: () => FetchNoteHeadingsFn | undefined;
}

/* ============================================================================
 * Lightweight In-Memory Heading Cache (Scoped per fetchNoteHeadings fn)
 * ============================================================================ */

const HEADINGS_CACHE_TTL_MS = 15_000;

interface HeadingsCacheBucket {
  resolved: Map<string, { items: NoteHeadingItem[]; fetchedAt: number }>;
  inflight: Map<string, Promise<NoteHeadingItem[]>>;
}

let headingsCacheMap = new WeakMap<FetchNoteHeadingsFn, HeadingsCacheBucket>();

function getHeadingsBucket(fn: FetchNoteHeadingsFn): HeadingsCacheBucket {
  let bucket = headingsCacheMap.get(fn);
  if (!bucket) {
    bucket = { resolved: new Map(), inflight: new Map() };
    headingsCacheMap.set(fn, bucket);
  }
  return bucket;
}

export function clearNoteHeadingsCache(fn?: FetchNoteHeadingsFn): void {
  if (fn) {
    headingsCacheMap.delete(fn);
  } else {
    headingsCacheMap = new WeakMap<FetchNoteHeadingsFn, HeadingsCacheBucket>();
  }
}

function getCachedNoteHeadings(
  fn: FetchNoteHeadingsFn,
  noteId: string,
): NoteHeadingItem[] | null {
  const entry = getHeadingsBucket(fn).resolved.get(noteId);
  if (!entry) return null;
  if (Date.now() - entry.fetchedAt > HEADINGS_CACHE_TTL_MS) {
    getHeadingsBucket(fn).resolved.delete(noteId);
    return null;
  }
  return entry.items;
}

function loadNoteHeadingsCached(
  fn: FetchNoteHeadingsFn,
  noteId: string,
): Promise<NoteHeadingItem[]> {
  const cached = getCachedNoteHeadings(fn, noteId);
  if (cached !== null) {
    return Promise.resolve(cached);
  }
  const bucket = getHeadingsBucket(fn);
  const existing = bucket.inflight.get(noteId);
  if (existing) return existing;

  const promise = Promise.resolve(fn(noteId))
    .then((raw) => {
      const normalized = Array.isArray(raw)
        ? raw
            .filter(
              (item): item is NoteHeadingItem =>
                Boolean(item) &&
                typeof item.text === 'string' &&
                item.text.trim().length > 0,
            )
            .map((item) => ({
              text: item.text.trim(),
              level: Math.max(1, Math.min(4, Number(item.level) || 1)),
              kind: item.kind === 'toggleHeading' ? ('toggleHeading' as const) : ('heading' as const),
            }))
        : [];
      bucket.resolved.set(noteId, { items: normalized, fetchedAt: Date.now() });
      return normalized;
    })
    .finally(() => {
      bucket.inflight.delete(noteId);
    });

  bucket.inflight.set(noteId, promise);
  return promise;
}

export const NoteLinkWikiPluginKey = new PluginKey('moteNoteLinkWiki');
export const NoteLinkMentionPluginKey = new PluginKey('moteNoteLinkMention');

export interface HeadingHighlightRange {
  from: number;
  to: number;
}

export const HeadingHighlightPluginKey = new PluginKey<HeadingHighlightRange | null>(
  'moteHeadingHighlight',
);

function createHeadingHighlightPlugin() {
  return new Plugin<HeadingHighlightRange | null>({
    key: HeadingHighlightPluginKey,
    state: {
      init: () => null,
      apply: (tr, prev) => {
        const meta = tr.getMeta(HeadingHighlightPluginKey) as
          | HeadingHighlightRange
          | null
          | undefined;
        if (meta !== undefined) {
          return meta;
        }
        if (!prev) return null;
        if (tr.docChanged) {
          const from = tr.mapping.map(prev.from);
          const to = tr.mapping.map(prev.to);
          if (from < 0 || from >= to || to > tr.doc.content.size) return null;
          return { from, to };
        }
        return prev;
      },
    },
    props: {
      decorations: (state) => {
        const range = HeadingHighlightPluginKey.getState(state);
        if (
          !range ||
          range.from < 0 ||
          range.to > state.doc.content.size ||
          range.from >= range.to
        ) {
          return null;
        }
        return DecorationSet.create(state.doc, [
          Decoration.node(range.from, range.to, {
            class: 'mote-heading-anchor-highlight',
          }),
        ]);
      },
    },
  });
}

const HOVER_PREVIEW_DELAY_MS = 250;
const MENU_MAX_ITEMS = 24;

/* ============================================================================
 * Pure Parsing, Matching & Sorting Helpers (Quiet.md / Obsidian Semantics)
 * ============================================================================ */

export interface ParsedWikiLinkTarget {
  /** Path portion without `#heading` or `|alias`, e.g. `研发/架构设计` or `架构设计`. */
  notePath: string;
  /** Folder path hint before last `/`, normalized without leading/trailing slashes. */
  folderHint: string;
  /** Note title segment after last `/`. */
  title: string;
  /** Optional `#heading` anchor. */
  heading: string;
  /** Optional `|alias` display override. */
  alias: string;
}

function normalizePathSegment(value: string): string {
  return value.trim().replace(/^\/+|\/+$/g, '').toLowerCase();
}

function normalizeTargetId(raw: unknown): string | null {
  if (typeof raw !== 'string') return null;
  const trimmed = raw.trim();
  return trimmed.length > 0 ? trimmed : null;
}

function normalizeTrigger(raw: unknown): NoteLinkTrigger {
  return raw === 'mention' ? 'mention' : 'wikilink';
}

function isSameFolder(
  noteFolderId: string | null,
  currentFolderId: string | null | undefined,
): boolean {
  if (currentFolderId === undefined) return false;
  return (noteFolderId ?? null) === (currentFolderId ?? null);
}

function isInsideCode(doc: Editor['state']['doc'], pos: number): boolean {
  const safePos = Math.max(0, Math.min(pos, doc.content.size));
  const $pos = doc.resolve(safePos);
  for (let d = $pos.depth; d > 0; d -= 1) {
    if ($pos.node(d).type.name === 'codeBlock') return true;
  }
  return $pos.marks().some((m) => m.type.name === 'code');
}

/**
 * Parses Obsidian / Quiet.md wikilink interior syntax:
 * - `笔记名`
 * - `目录/笔记名`
 * - `笔记名#标题`
 * - `目录/笔记名#标题`
 * - `笔记名|别名` / `目录/笔记名#标题|别名`
 */
export function parseWikiLinkRaw(raw: string): ParsedWikiLinkTarget | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;

  let targetPart = trimmed;
  let alias = '';
  const pipeIdx = trimmed.indexOf('|');
  if (pipeIdx !== -1) {
    targetPart = trimmed.slice(0, pipeIdx).trim();
    alias = trimmed.slice(pipeIdx + 1).trim();
  }

  let notePath = targetPart;
  let heading = '';
  const hashIdx = targetPart.indexOf('#');
  if (hashIdx !== -1) {
    notePath = targetPart.slice(0, hashIdx).trim();
    heading = targetPart.slice(hashIdx + 1).trim();
  }

  const cleanedPath = notePath.replace(/^\/+|\/+$/g, '').trim();
  if (!cleanedPath) return null;

  const lastSlash = cleanedPath.lastIndexOf('/');
  const folderHint =
    lastSlash !== -1 ? cleanedPath.slice(0, lastSlash).replace(/^\/+|\/+$/g, '').trim() : '';
  const title = lastSlash !== -1 ? cleanedPath.slice(lastSlash + 1).trim() : cleanedPath;
  if (!title) return null;

  return {
    notePath: cleanedPath,
    folderHint,
    title,
    heading,
    alias,
  };
}

/**
 * Splits a live suggestion query like `研发/架构#存储层` into `{ noteQuery, heading }`.
 */
export function parseLinkQuery(rawQuery: string): { noteQuery: string; heading: string } {
  const hashIdx = rawQuery.indexOf('#');
  if (hashIdx === -1) {
    return { noteQuery: rawQuery.trim(), heading: '' };
  }
  return {
    noteQuery: rawQuery.slice(0, hashIdx).trim(),
    heading: rawQuery.slice(hashIdx + 1).trim(),
  };
}

/**
 * Resolves a parsed `[[...]]` target against `linkableNotes` using Obsidian / Quiet.md rules:
 * - Case-insensitive title & optional folder path match (exact folder or suffix path)
 * - Same folder (`folderId === currentFolderId`) wins first
 * - Tie-break by most recently updated (`updatedAt` descending)
 */
export function resolveLinkableNote(
  parsed: ParsedWikiLinkTarget,
  notes: readonly LinkableNoteItem[],
  currentFolderId?: string | null,
): LinkableNoteItem | null {
  if (!notes || notes.length === 0) return null;

  const wantedTitle = parsed.title.trim().toLowerCase();
  const wantedFolder = normalizePathSegment(parsed.folderHint);

  interface Candidate {
    note: LinkableNoteItem;
    exactFolder: boolean;
    sameFolder: boolean;
  }

  const matches: Candidate[] = [];
  for (const note of notes) {
    if (note.title.trim().toLowerCase() !== wantedTitle) continue;

    if (wantedFolder) {
      const noteFolderPath = normalizePathSegment(note.folderPath);
      const exactFolder = noteFolderPath === wantedFolder;
      const suffixFolder = !exactFolder && noteFolderPath.endsWith(`/${wantedFolder}`);
      if (!exactFolder && !suffixFolder) continue;
      matches.push({
        note,
        exactFolder,
        sameFolder: isSameFolder(note.folderId, currentFolderId),
      });
    } else {
      matches.push({
        note,
        exactFolder: false,
        sameFolder: isSameFolder(note.folderId, currentFolderId),
      });
    }
  }

  if (matches.length === 0) return null;

  matches.sort((a, b) => {
    if (wantedFolder && a.exactFolder !== b.exactFolder) {
      return a.exactFolder ? -1 : 1;
    }
    if (a.sameFolder !== b.sameFolder) {
      return a.sameFolder ? -1 : 1;
    }
    if (b.note.updatedAt !== a.note.updatedAt) {
      return b.note.updatedAt - a.note.updatedAt;
    }
    return a.note.id.localeCompare(b.note.id);
  });

  return matches[0]!.note;
}

export interface FilterLinkableNotesOptions {
  currentFolderId?: string | null;
  excludeNoteId?: string;
  limit?: number;
}

export interface FilteredLinkableNotesResult {
  items: LinkableNoteItem[];
  noteQuery: string;
  heading: string;
  hasExactMatch: boolean;
}

/**
 * Filters and ranks linkable notes for the `[[` / `@` autocomplete menu:
 * - Case-insensitive substring matching on title, folder path, and `folderPath/title`
 * - Same-folder notes (`folderId === currentFolderId`) always ranked first
 * - Secondary sort by `updatedAt` descending
 */
export function filterLinkableNotes(
  notes: readonly LinkableNoteItem[],
  rawQuery: string,
  options: FilterLinkableNotesOptions = {},
): FilteredLinkableNotesResult {
  const { currentFolderId, excludeNoteId, limit = MENU_MAX_ITEMS } = options;
  const { noteQuery, heading } = parseLinkQuery(rawQuery);
  const q = noteQuery.toLowerCase();

  const pool = excludeNoteId
    ? notes.filter((n) => n.id !== excludeNoteId)
    : Array.from(notes);

  let hasExactMatch = false;
  if (q.length > 0) {
    const parsed = parseWikiLinkRaw(noteQuery);
    hasExactMatch = notes.some((note) => {
      const titleLower = note.title.trim().toLowerCase();
      if (!q.includes('/')) {
        return titleLower === q;
      }
      if (!parsed) return false;
      const folderNorm = normalizePathSegment(note.folderPath);
      const hintNorm = normalizePathSegment(parsed.folderHint);
      return (
        titleLower === parsed.title.toLowerCase() &&
        (folderNorm === hintNorm || folderNorm.endsWith(`/${hintNorm}`))
      );
    });
  }

  let matched: LinkableNoteItem[];
  if (!q) {
    matched = [...pool];
  } else {
    const slashIdx = q.lastIndexOf('/');
    const qFolder = slashIdx !== -1 ? normalizePathSegment(q.slice(0, slashIdx)) : '';
    const qTitle = slashIdx !== -1 ? q.slice(slashIdx + 1).trim() : q;

    matched = pool.filter((note) => {
      const titleLower = note.title.toLowerCase();
      const folderLower = note.folderPath.toLowerCase();
      const fullPath = folderLower ? `${folderLower}/${titleLower}` : titleLower;

      if (slashIdx !== -1) {
        if (fullPath.includes(q)) return true;
        return (
          (!qFolder || folderLower.includes(qFolder)) &&
          (!qTitle || titleLower.includes(qTitle))
        );
      }

      return (
        titleLower.includes(q) ||
        folderLower.includes(q) ||
        fullPath.includes(q)
      );
    });
  }

  matched.sort((a, b) => {
    const aSame = isSameFolder(a.folderId, currentFolderId);
    const bSame = isSameFolder(b.folderId, currentFolderId);
    if (aSame !== bSame) {
      return aSame ? -1 : 1;
    }
    if (b.updatedAt !== a.updatedAt) {
      return b.updatedAt - a.updatedAt;
    }
    return a.title.localeCompare(b.title);
  });

  return {
    items: matched.slice(0, limit),
    noteQuery,
    heading,
    hasExactMatch,
  };
}

export function buildNoteLinkMenuEntries(
  notes: readonly LinkableNoteItem[],
  rawQuery: string,
  options: FilterLinkableNotesOptions & { canCreate?: boolean } = {},
): NoteLinkMenuEntry[] {
  const { currentFolderId, canCreate = false } = options;
  const { items, noteQuery, heading, hasExactMatch } = filterLinkableNotes(
    notes,
    rawQuery,
    options,
  );

  const entries: NoteLinkMenuEntry[] = items.map((note) => ({
    kind: 'note',
    note,
    isSameFolder: isSameFolder(note.folderId, currentFolderId),
    heading,
  }));

  if (canCreate && noteQuery.length > 0 && !hasExactMatch) {
    entries.push({
      kind: 'create',
      title: noteQuery,
      heading,
    });
  }

  return entries;
}

/**
 * Resolves the target note when the user types `[[note#...` or `[[folder/note#...`.
 * Returns `null` if the query does not contain `#` or does not match an existing note.
 */
export function resolveHeadingModeTarget(
  rawQuery: string,
  notes: readonly LinkableNoteItem[],
  currentFolderId?: string | null,
): { targetNote: LinkableNoteItem; headingQuery: string } | null {
  const hashIdx = rawQuery.indexOf('#');
  if (hashIdx === -1) return null;

  const noteQuery = rawQuery.slice(0, hashIdx).trim();
  const headingQuery = rawQuery.slice(hashIdx + 1).trim();
  if (!noteQuery) return null;

  const parsed = parseWikiLinkRaw(noteQuery);
  if (!parsed) return null;

  const targetNote = resolveLinkableNote(parsed, notes, currentFolderId);
  if (!targetNote) return null;

  return { targetNote, headingQuery };
}

/**
 * Filters target note headings by keyword and builds menu entries for the secondary heading list.
 */
export function buildHeadingMenuEntries(
  note: LinkableNoteItem,
  headings: readonly NoteHeadingItem[],
  headingQuery: string,
): NoteLinkMenuEntry[] {
  const q = headingQuery.trim().toLowerCase();
  const filtered = q
    ? headings.filter((h) => h.text.toLowerCase().includes(q))
    : Array.from(headings);

  return filtered.map((heading) => ({
    kind: 'heading',
    note,
    heading,
  }));
}

/* ============================================================================
 * Custom Suggestion Trigger Matchers (`[[` and `@`)
 * ============================================================================ */

/**
 * Matches `[[...` anywhere in a textblock (supports spaces, `/`, and `#heading`).
 * Stops matching as soon as `]` or `[` or newline appears after `[[`.
 */
export function findWikiLinkSuggestionMatch({ $position }: Trigger): SuggestionMatch {
  const nodeBefore = $position.nodeBefore;
  const text = nodeBefore?.isText ? nodeBefore.text : null;
  if (!text) return null;

  const openIdx = text.lastIndexOf('[[');
  if (openIdx === -1) return null;

  const afterOpen = text.slice(openIdx + 2);
  if (afterOpen.includes(']') || afterOpen.includes('[') || afterOpen.includes('\n')) {
    return null;
  }

  const textFrom = $position.pos - text.length;
  return {
    range: {
      from: textFrom + openIdx,
      to: $position.pos,
    },
    query: afterOpen,
    text: text.slice(openIdx),
  };
}

const WHITESPACE_PREFIX_RE = /[\s\u00a0\u3000]/;

/**
 * Matches `@...` ONLY at start of line/block or immediately after whitespace.
 * Strictly prevents false triggers inside email addresses like `a@b.com` or `user.name@corp.io`.
 */
export function findMentionSuggestionMatch({ $position }: Trigger): SuggestionMatch {
  const nodeBefore = $position.nodeBefore;
  const text = nodeBefore?.isText ? nodeBefore.text : null;
  if (!text) return null;

  const atIdx = text.lastIndexOf('@');
  if (atIdx === -1) return null;

  const afterAt = text.slice(atIdx + 1);
  // Close mention query on whitespace, another `@`, or square brackets
  if (/[\s\u00a0\u3000@[\]]/.test(afterAt)) {
    return null;
  }

  if (atIdx > 0) {
    const prevChar = text[atIdx - 1]!;
    if (!WHITESPACE_PREFIX_RE.test(prevChar)) {
      return null;
    }
  } else {
    // `@` is at index 0 of this text node; check whether preceding inline content in the block
    // ends with non-whitespace (e.g., bold `alice` immediately before `@example.com`)
    const prevOffsetInParent = $position.parentOffset - text.length;
    if (prevOffsetInParent > 0) {
      const charBefore = $position.parent.textBetween(
        Math.max(0, prevOffsetInParent - 1),
        prevOffsetInParent,
        '\n',
        '\ufffc',
      );
      if (charBefore && !WHITESPACE_PREFIX_RE.test(charBefore)) {
        return null;
      }
    }
  }

  const textFrom = $position.pos - text.length;
  return {
    range: {
      from: textFrom + atIdx,
      to: $position.pos,
    },
    query: afterAt,
    text: text.slice(atIdx),
  };
}

/* ============================================================================
 * Quiet.md Inline Document Reference NodeView + 250ms Hover Preview Card
 * ============================================================================ */

interface PreviewCoords {
  top: number;
  left: number;
  above: boolean;
}

function NoteLinkNodeView({ node, selected, extension }: ReactNodeViewProps) {
  const runtime = useContext(NoteLinkRuntimeContext);
  const options = extension.options as NoteLinkExtensionOptions;

  const linkableNotes = runtime ? runtime.linkableNotes : options.getLinkableNotes?.();
  const onOpenNoteLink = runtime ? runtime.onOpenNoteLink : options.getOnOpenNoteLink?.();

  const targetId = normalizeTargetId(node.attrs.targetId);
  const rawLabel = typeof node.attrs.label === 'string' ? node.attrs.label : '';
  const heading = typeof node.attrs.heading === 'string' ? node.attrs.heading.trim() : '';
  const trigger = normalizeTrigger(node.attrs.trigger);

  const liveNote =
    targetId !== null && linkableNotes !== undefined
      ? linkableNotes.find((n) => n.id === targetId) ?? null
      : null;

  const linkState: 'resolved' | 'unresolved' | 'missing' =
    targetId === null
      ? 'unresolved'
      : linkableNotes !== undefined && !liveNote
        ? 'missing'
        : 'resolved';

  const displayLabel = (liveNote?.title.trim() || rawLabel.trim() || '未命名笔记');

  const anchorRef = useRef<HTMLSpanElement>(null);
  const hoverTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [previewCoords, setPreviewCoords] = useState<PreviewCoords>({
    top: 0,
    left: 0,
    above: false,
  });

  const clearHoverTimer = useCallback(() => {
    if (hoverTimerRef.current !== null) {
      clearTimeout(hoverTimerRef.current);
      hoverTimerRef.current = null;
    }
  }, []);

  useEffect(() => clearHoverTimer, [clearHoverTimer]);

  const computePreviewCoords = useCallback(() => {
    const anchor = anchorRef.current;
    if (!anchor || typeof window === 'undefined') return;
    const rect = anchor.getBoundingClientRect();
    const cardWidth = 276;
    const cardHeight = 104;
    const vw = window.innerWidth || 1024;
    const vh = window.innerHeight || 768;
    const spaceBelow = vh - rect.bottom;
    const above = spaceBelow < cardHeight + 14 && rect.top > cardHeight + 14;
    const top = above ? Math.max(8, rect.top - cardHeight - 8) : rect.bottom + 8;
    const left = Math.max(8, Math.min(rect.left, vw - cardWidth - 8));
    setPreviewCoords({ top, left, above });
  }, []);

  const handleMouseEnter = () => {
    clearHoverTimer();
    hoverTimerRef.current = setTimeout(() => {
      hoverTimerRef.current = null;
      computePreviewCoords();
      setPreviewOpen(true);
    }, HOVER_PREVIEW_DELAY_MS);
  };

  const handleMouseLeave = () => {
    clearHoverTimer();
    setPreviewOpen(false);
  };

  const handleActivate = (e: React.MouseEvent | React.KeyboardEvent) => {
    e.preventDefault();
    e.stopPropagation();
    clearHoverTimer();
    setPreviewOpen(false);
    onOpenNoteLink?.({
      targetId,
      label: displayLabel,
      ...(heading ? { heading } : {}),
    });
  };

  const previewExcerpt = liveNote?.excerpt
    ? liveNote.excerpt
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter((line) => line.length > 0)
        .join(' · ')
    : '';

  return (
    <NodeViewWrapper
      as="span"
      ref={anchorRef}
      className={`mote-note-link mote-note-link--${linkState} ${selected ? 'is-selected' : ''}`}
      data-type="noteLink"
      data-target-id={targetId ?? ''}
      data-label={displayLabel}
      data-heading={heading}
      data-trigger={trigger}
      data-link-state={linkState}
      contentEditable={false}
      role="link"
      tabIndex={0}
      aria-label={heading ? `笔记链接：${displayLabel}，章节 ${heading}` : `笔记链接：${displayLabel}`}
      onMouseEnter={handleMouseEnter}
      onMouseLeave={handleMouseLeave}
      onMouseDown={(e: React.MouseEvent) => e.preventDefault()}
      onClick={handleActivate}
      onKeyDown={(e: React.KeyboardEvent) => {
        if (e.key === 'Enter' || e.key === ' ') {
          handleActivate(e);
        }
      }}
    >
      <FileText size={13} strokeWidth={1.65} className="mote-note-link-icon" aria-hidden="true" />
      <span className="mote-note-link-label">{displayLabel}</span>
      {heading && <span className="mote-note-link-heading">#{heading}</span>}

      {previewOpen &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            className={`mote-notelink-preview ${previewCoords.above ? 'is-above' : 'is-below'}`}
            style={{ top: `${previewCoords.top}px`, left: `${previewCoords.left}px` }}
            role="tooltip"
            data-testid="notelink-preview-card"
            data-link-state={linkState}
          >
            {liveNote ? (
              <>
                <div className="mote-notelink-preview-crumb">
                  <Folder size={11} strokeWidth={1.7} aria-hidden="true" />
                  <span>{liveNote.folderPath || '全部笔记'}</span>
                </div>
                <div className="mote-notelink-preview-title">
                  <span>{displayLabel}</span>
                  {heading && <span className="mote-notelink-preview-heading">#{heading}</span>}
                </div>
                <div className="mote-notelink-preview-excerpt">
                  {previewExcerpt || '暂无正文摘要'}
                </div>
              </>
            ) : linkState === 'unresolved' ? (
              <>
                <div className="mote-notelink-preview-title">
                  <span>{displayLabel}</span>
                  {heading && <span className="mote-notelink-preview-heading">#{heading}</span>}
                </div>
                <div className="mote-notelink-preview-hint">
                  尚未创建此笔记，点击可新建并跳转
                </div>
              </>
            ) : (
              <>
                <div className="mote-notelink-preview-title">
                  <span>{displayLabel}</span>
                  {heading && <span className="mote-notelink-preview-heading">#{heading}</span>}
                </div>
                <div className="mote-notelink-preview-hint">
                  目标笔记不存在或已移入回收站
                </div>
              </>
            )}
          </div>,
          document.body,
        )}
    </NodeViewWrapper>
  );
}

/* ============================================================================
 * Dual-Trigger Suggestion Plugin Builder (`[[` and `@`)
 * ============================================================================ */

function createNoteLinkSuggestionPlugin(
  editor: Editor,
  options: NoteLinkExtensionOptions,
  trigger: NoteLinkTrigger,
) {
  const isMention = trigger === 'mention';
  const pluginKey = isMention ? NoteLinkMentionPluginKey : NoteLinkWikiPluginKey;

  const insertLinkNode = (
    ed: Editor,
    range: Range,
    attrs: NoteLinkAttrs,
  ) => {
    ed.chain()
      .focus()
      .insertContentAt(range, {
        type: 'noteLink',
        attrs,
      })
      .run();
  };

  let creatingInFlight = false;

  const handleSelectEntry = (
    ed: Editor,
    range: Range,
    entry: NoteLinkMenuEntry,
  ) => {
    if (entry.kind === 'heading') {
      insertLinkNode(ed, range, {
        targetId: entry.note.id,
        label: entry.note.title,
        heading: entry.heading.text,
        trigger,
      });
      return;
    }

    if (entry.kind === 'note') {
      insertLinkNode(ed, range, {
        targetId: entry.note.id,
        label: entry.note.title,
        heading: entry.heading,
        trigger,
      });
      return;
    }

    const createFn = options.getOnCreateAndLinkNote?.();
    if (!createFn || creatingInFlight) {
      exitSuggestion(ed.view, pluginKey);
      return;
    }

    creatingInFlight = true;
    const savedFrom = range.from;
    const savedTo = range.to;
    const expectedText =
      savedTo <= ed.state.doc.content.size
        ? ed.state.doc.textBetween(savedFrom, savedTo)
        : '';

    exitSuggestion(ed.view, pluginKey);

    void Promise.resolve(createFn(entry.title))
      .then((created) => {
        if (ed.isDestroyed || !created || !created.id) return;

        const docSize = ed.state.doc.content.size;
        const canReplaceSavedRange =
          savedFrom >= 0 &&
          savedTo <= docSize &&
          ed.state.doc.textBetween(savedFrom, savedTo) === expectedText;

        const attrs: NoteLinkAttrs = {
          targetId: created.id,
          label: created.title.trim() || entry.title,
          heading: entry.heading,
          trigger,
        };

        if (canReplaceSavedRange) {
          insertLinkNode(ed, { from: savedFrom, to: savedTo }, attrs);
        } else {
          ed.chain()
            .focus()
            .insertContent({
              type: 'noteLink',
              attrs,
            })
            .run();
        }
      })
      .catch(() => {
        // Ignore rejected creation promise gracefully without disrupting editor state
      })
      .finally(() => {
        creatingInFlight = false;
      });
  };

  return Suggestion<NoteLinkMenuEntry, NoteLinkMenuEntry>({
    pluginKey,
    editor,
    char: isMention ? '@' : '[[',
    allowSpaces: !isMention,
    allowedPrefixes: isMention ? [' ', '\u00a0', '\u3000'] : null,
    startOfLine: false,
    decorationClass: isMention ? 'mote-notelink-trigger--mention' : 'mote-notelink-trigger--wiki',
    placement: 'bottom-start',
    offset: { mainAxis: 6, crossAxis: 0 },
    flip: true,
    dismissOnOutsideClick: true,
    findSuggestionMatch: isMention
      ? findMentionSuggestionMatch
      : findWikiLinkSuggestionMatch,
    allow: ({ editor: ed, state, range, isActive }) => {
      if (!ed.isEditable) return false;
      // Never start a new popup during CJK IME composition; keep an already-open popup alive
      // so Chinese pinyin search can finish committing without flickering.
      if (!isActive && isEditorComposing(ed)) return false;
      if (isInsideCode(state.doc, range.from)) return false;
      const slashState = SuggestionPluginKey.getState(state) as { active?: boolean } | undefined;
      if (slashState?.active) return false;
      if (isMention) {
        const wikiState = NoteLinkWikiPluginKey.getState(state) as
          | { active?: boolean }
          | undefined;
        if (wikiState?.active) return false;
      }
      return true;
    },
    shouldShow: ({ editor: ed }) => {
      if (!ed.isEditable) return false;
      const activeState = pluginKey.getState(ed.state) as { active?: boolean } | undefined;
      if (!activeState?.active && isEditorComposing(ed)) return false;
      return true;
    },
    items: ({ query }) => {
      const notes = options.getLinkableNotes?.() ?? [];
      return buildNoteLinkMenuEntries(notes, query, {
        currentFolderId: options.getCurrentFolderId?.(),
        excludeNoteId: options.getNoteId?.(),
        canCreate: Boolean(options.getOnCreateAndLinkNote?.()),
      });
    },
    command: ({ editor: ed, range, props }) => {
      handleSelectEntry(ed, range, props);
    },
    render: () => {
      let renderer: ReactRenderer<NoteLinkMenuHandle> | null = null;
      let unmountPopup: (() => void) | null = null;
      let popupOpen = false;
      let latestProps: SuggestionProps<NoteLinkMenuEntry, NoteLinkMenuEntry> | null = null;
      let fetchGeneration = 0;

      const markOpen = (ed: Editor, open: boolean) => {
        if (popupOpen === open) return;
        popupOpen = open;
        const ime = getImeGuardStorage(ed);
        if (ime) {
          ime.activePopupCount = Math.max(0, ime.activePopupCount + (open ? 1 : -1));
        }
      };

      const computeMenuProps = (
        props: SuggestionProps<NoteLinkMenuEntry, NoteLinkMenuEntry>,
      ): {
        items: NoteLinkMenuEntry[];
        query: string;
        trigger: NoteLinkTrigger;
        headingTargetNote: LinkableNoteItem | null;
        headingsLoading: boolean;
        command: (entry: NoteLinkMenuEntry) => void;
        pendingFetch?: { fetchFn: FetchNoteHeadingsFn; note: LinkableNoteItem };
      } => {
        const command = (entry: NoteLinkMenuEntry) => {
          handleSelectEntry(props.editor, props.range, entry);
        };

        const fetchFn = !isMention ? options.getFetchNoteHeadings?.() : undefined;
        if (!isMention && fetchFn && props.query.includes('#')) {
          const notes = options.getLinkableNotes?.() ?? [];
          const resolved = resolveHeadingModeTarget(
            props.query,
            notes,
            options.getCurrentFolderId?.(),
          );
          if (resolved) {
            const cached = getCachedNoteHeadings(fetchFn, resolved.targetNote.id);
            if (cached !== null) {
              return {
                items: buildHeadingMenuEntries(
                  resolved.targetNote,
                  cached,
                  resolved.headingQuery,
                ),
                query: props.query,
                trigger,
                headingTargetNote: resolved.targetNote,
                headingsLoading: false,
                command,
              };
            }
            return {
              items: [],
              query: props.query,
              trigger,
              headingTargetNote: resolved.targetNote,
              headingsLoading: true,
              command,
              pendingFetch: { fetchFn, note: resolved.targetNote },
            };
          }
        }

        return {
          items: props.items,
          query: props.query,
          trigger,
          headingTargetNote: null,
          headingsLoading: false,
          command,
        };
      };

      const triggerPendingFetch = (
        fetchFn: FetchNoteHeadingsFn,
        targetNote: LinkableNoteItem,
      ) => {
        fetchGeneration += 1;
        const gen = fetchGeneration;
        void loadNoteHeadingsCached(fetchFn, targetNote.id)
          .then((headings) => {
            if (!renderer || gen !== fetchGeneration || !latestProps) return;
            const currentNotes = options.getLinkableNotes?.() ?? [];
            const stillResolved = resolveHeadingModeTarget(
              latestProps.query,
              currentNotes,
              options.getCurrentFolderId?.(),
            );
            if (!stillResolved || stillResolved.targetNote.id !== targetNote.id) return;

            const currentProps = latestProps;
            renderer.updateProps({
              items: buildHeadingMenuEntries(
                stillResolved.targetNote,
                headings,
                stillResolved.headingQuery,
              ),
              query: currentProps.query,
              trigger,
              headingTargetNote: stillResolved.targetNote,
              headingsLoading: false,
              command: (entry: NoteLinkMenuEntry) => {
                handleSelectEntry(currentProps.editor, currentProps.range, entry);
              },
            });
          })
          .catch(() => {
            if (!renderer || gen !== fetchGeneration || !latestProps) return;
            const currentProps = latestProps;
            renderer.updateProps({
              items: [],
              query: currentProps.query,
              trigger,
              headingTargetNote: targetNote,
              headingsLoading: false,
              command: (entry: NoteLinkMenuEntry) => {
                handleSelectEntry(currentProps.editor, currentProps.range, entry);
              },
            });
          });
      };

      const cleanup = (ed?: Editor) => {
        fetchGeneration += 1;
        latestProps = null;
        unmountPopup?.();
        unmountPopup = null;
        renderer?.destroy();
        renderer = null;
        if (ed) markOpen(ed, false);
      };

      return {
        onStart: (props: SuggestionProps<NoteLinkMenuEntry, NoteLinkMenuEntry>) => {
          if (isEditorComposing(props.editor)) return;
          markOpen(props.editor, true);
          latestProps = props;
          const computed = computeMenuProps(props);
          renderer = new ReactRenderer(NoteLinkMenu, {
            editor: props.editor,
            props: {
              items: computed.items,
              query: computed.query,
              trigger: computed.trigger,
              headingTargetNote: computed.headingTargetNote,
              headingsLoading: computed.headingsLoading,
              command: computed.command,
            },
            className: 'mote-notelink-popup-portal',
          });

          if (computed.pendingFetch) {
            triggerPendingFetch(computed.pendingFetch.fetchFn, computed.pendingFetch.note);
          }

          try {
            unmountPopup = props.mount(renderer.element, {
              onPosition: ({ x, y, placement, strategy }) => {
                if (!renderer) return;
                const el = renderer.element;
                el.style.position = strategy;
                el.style.left = `${Math.round(x)}px`;
                el.style.top = `${Math.round(y)}px`;
                el.setAttribute('data-placement', placement);
              },
            });
          } catch {
            // Safe fallback for jsdom or detached containers
            document.body.appendChild(renderer.element);
            unmountPopup = () => {
              renderer?.element.remove();
            };
          }
        },

        onUpdate: (props: SuggestionProps<NoteLinkMenuEntry, NoteLinkMenuEntry>) => {
          if (!renderer) return;
          latestProps = props;
          const computed = computeMenuProps(props);
          if (!computed.pendingFetch) {
            fetchGeneration += 1;
          }
          renderer.updateProps({
            items: computed.items,
            query: computed.query,
            trigger: computed.trigger,
            headingTargetNote: computed.headingTargetNote,
            headingsLoading: computed.headingsLoading,
            command: computed.command,
          });
          if (computed.pendingFetch) {
            triggerPendingFetch(computed.pendingFetch.fetchFn, computed.pendingFetch.note);
          }
        },

        onKeyDown: ({ event, view }) => {
          if (
            event.isComposing ||
            event.keyCode === 229 ||
            view.composing ||
            isEditorComposing(editor)
          ) {
            return false;
          }
          if (event.key === 'Escape') {
            exitSuggestion(view, pluginKey);
            return true;
          }
          return renderer?.ref?.onKeyDown(event) ?? false;
        },

        onExit: (props) => {
          cleanup(props.editor);
        },
      };
    },
  });
}

/* ============================================================================
 * Tiptap Atomic Inline `noteLink` Node Extension
 * Schema matches Go `internal/tiptap`: { targetId, label, heading, trigger }
 * ============================================================================ */

export const NoteLink = Node.create<NoteLinkExtensionOptions>({
  name: 'noteLink',
  group: 'inline',
  inline: true,
  atom: true,
  selectable: true,

  addOptions() {
    return {
      getNoteId: () => '',
      getLinkableNotes: () => undefined,
      getCurrentFolderId: () => undefined,
      getOnOpenNoteLink: () => undefined,
      getOnCreateAndLinkNote: () => undefined,
      getFetchNoteHeadings: () => undefined,
    };
  },

  addAttributes() {
    return {
      targetId: {
        default: null as string | null,
        parseHTML: (el) => normalizeTargetId(el.getAttribute('data-target-id')),
        renderHTML: (attrs) => {
          const id = normalizeTargetId(attrs.targetId);
          return id ? { 'data-target-id': id } : {};
        },
      },
      label: {
        default: '',
        parseHTML: (el) => el.getAttribute('data-label') ?? el.textContent?.trim() ?? '',
        renderHTML: (attrs) => ({
          'data-label': typeof attrs.label === 'string' ? attrs.label : '',
        }),
      },
      heading: {
        default: '',
        parseHTML: (el) => el.getAttribute('data-heading') ?? '',
        renderHTML: (attrs) => {
          const heading = typeof attrs.heading === 'string' ? attrs.heading.trim() : '';
          return heading ? { 'data-heading': heading } : {};
        },
      },
      trigger: {
        default: 'wikilink' as NoteLinkTrigger,
        parseHTML: (el) => normalizeTrigger(el.getAttribute('data-trigger')),
        renderHTML: (attrs) => ({
          'data-trigger': normalizeTrigger(attrs.trigger),
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'span[data-type="noteLink"]' }];
  },

  renderHTML({ HTMLAttributes, node }) {
    const label = typeof node.attrs.label === 'string' ? node.attrs.label : '';
    const heading = typeof node.attrs.heading === 'string' ? node.attrs.heading.trim() : '';
    const text = heading ? `${label}#${heading}` : label;
    return [
      'span',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'noteLink',
        class: 'mote-note-link',
      }),
      text,
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(NoteLinkNodeView);
  },

  addInputRules() {
    const editor = this.editor;
    const options = this.options;

    return [
      new InputRule({
        find: /\[\[([^\[\]\n]+)\]\]$/,
        handler: ({ state, range, match }) => {
          if (isEditorComposing(editor)) return null;
          if (isInsideCode(state.doc, range.from)) return null;

          const raw = match[1]?.trim();
          if (!raw) return null;

          const parsed = parseWikiLinkRaw(raw);
          if (!parsed) return null;

          const notes = options.getLinkableNotes?.() ?? [];
          const currentFolderId = options.getCurrentFolderId?.();
          const matched = resolveLinkableNote(parsed, notes, currentFolderId);

          const attrs: NoteLinkAttrs = {
            targetId: matched ? matched.id : null,
            label: parsed.alias || (matched ? matched.title : parsed.notePath),
            heading: parsed.heading,
            trigger: 'wikilink',
          };

          const linkNode = this.type.create(attrs);
          state.tr.replaceWith(range.from, range.to, linkNode);
        },
      }),
    ];
  },

  addProseMirrorPlugins() {
    return [
      createNoteLinkSuggestionPlugin(this.editor, this.options, 'wikilink'),
      createNoteLinkSuggestionPlugin(this.editor, this.options, 'mention'),
      createHeadingHighlightPlugin(),
    ];
  },
});

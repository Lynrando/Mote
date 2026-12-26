import type { Editor, Extensions, JSONContent } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import Underline from '@tiptap/extension-underline';
import Link from '@tiptap/extension-link';
import Highlight from '@tiptap/extension-highlight';
import { TextStyle } from '@tiptap/extension-text-style';
import Color from '@tiptap/extension-color';
import Placeholder from '@tiptap/extension-placeholder';
import TaskList from '@tiptap/extension-task-list';
import TaskItem from '@tiptap/extension-task-item';
import { Table, TableCell, TableHeader, TableRow } from '@tiptap/extension-table';
import type { MoteApiClient } from '../api/client';
import { isStandaloneSvgMarkup } from '../utils/svg';
import { MoteCodeBlockExtension } from './extensions/codeBlock';
import { FindReplaceExtension } from './extensions/findReplace';
import { HtmlBlockExtension } from './extensions/htmlBlock';
import { BlockMathExtension, InlineMathExtension } from './extensions/math';
import {
  CalloutExtension,
  ColumnExtension,
  ColumnListExtension,
  CommentMarkExtension,
  MoteAttachmentExtension,
  MoteCollectionExtension,
  MoteEmbedExtension,
  MoteImageExtension,
  MoteWhiteboardExtension,
  NoteLinkExtension,
  ToggleBlockContent,
  ToggleBlockExtension,
  ToggleBlockSummary,
  ToggleHeadingContent,
  ToggleHeadingExtension,
  ToggleHeadingSummary,
} from './extensions/richNodes';

export const EMPTY_RICH_DOC: JSONContent = { type: 'doc', content: [{ type: 'paragraph' }] };

export const IMAGE_URL_RE = /^https?:\/\/\S+\.(?:png|jpe?g|gif|webp|avif|svg)(?:\?\S*)?$/i;
export const SINGLE_URL_RE = /^https?:\/\/[^\s<>"]+$/i;

const MoteTableExtension = Table.extend({
  addKeyboardShortcuts() {
    return {
      Tab: () => {
        if (!this.editor.isActive('table')) return false;
        if (this.editor.commands.goToNextCell()) return true;
        return this.editor.chain().addRowAfter().goToNextCell().run();
      },
      'Shift-Tab': () => {
        if (!this.editor.isActive('table')) return false;
        return this.editor.commands.goToPreviousCell();
      },
    };
  },
});

export function looksLikeMarkdown(text: string): boolean {
  if (!text || text.length < 3) return false;
  return (
    /^#{1,4}\s+\S/m.test(text) ||
    /^[-*+]\s+\[[ xX]\]\s/m.test(text) ||
    /^```/m.test(text) ||
    /^\|.+\|\s*$/m.test(text) ||
    /\$\$[\s\S]+?\$\$/.test(text) ||
    /\[\[[^\]\n]+\]\]/.test(text) ||
    /^>\s+\S/m.test(text) ||
    isStandaloneSvgMarkup(text.trim()) ||
    /^<svg\b[\s\S]*<\/svg>\s*$/im.test(text) ||
    (/\n/.test(text) && (/^[-*+]\s+\S/m.test(text) || /^\d+\.\s+\S/m.test(text) || /\*\*[^*\n]+\*\*/.test(text)))
  );
}

export interface MoteEditorExtensionOptions {
  placeholder?: string;
  includeDocumentEmbeds?: boolean;
  includeComments?: boolean;
  includeFindReplace?: boolean;
}

/**
 * Canonical TipTap extension suite shared by NoteEditor, InboxRichEditor, and ExternalMDView.
 */
export function buildMoteEditorExtensions(options: MoteEditorExtensionOptions = {}): Extensions {
  const {
    placeholder,
    includeDocumentEmbeds = false,
    includeComments = false,
    includeFindReplace = false,
  } = options;

  const list: Extensions = [
    StarterKit.configure({
      codeBlock: false,
      link: false,
      underline: false,
      heading: { levels: [1, 2, 3, 4] },
    }),
    Underline,
    TextStyle,
    Color,
    Highlight.configure({ multicolor: true }),
    Link.configure({ openOnClick: false, autolink: true }),
    ...(placeholder ? [Placeholder.configure({ placeholder })] : []),
    TaskList,
    TaskItem.configure({ nested: true }),
    MoteTableExtension.configure({ resizable: true }),
    TableRow,
    TableHeader,
    TableCell,
    ...(includeFindReplace ? [FindReplaceExtension] : []),
    MoteCodeBlockExtension,
    HtmlBlockExtension,
    InlineMathExtension,
    BlockMathExtension,
    CalloutExtension,
    ...(includeComments ? [CommentMarkExtension] : []),
    ToggleHeadingSummary,
    ToggleHeadingContent,
    ToggleHeadingExtension,
    ToggleBlockSummary,
    ToggleBlockContent,
    ToggleBlockExtension,
    ColumnExtension,
    ColumnListExtension,
    NoteLinkExtension,
    MoteImageExtension,
    MoteAttachmentExtension,
    MoteEmbedExtension,
    ...(includeDocumentEmbeds ? [MoteCollectionExtension, MoteWhiteboardExtension] : []),
  ];
  return list;
}

export function safeEditorCoordsAtPos(
  editor: Editor,
  pos: number,
  fallbackEl?: HTMLElement | null,
): { top: number; bottom: number; left: number; right: number } {
  try {
    return editor.view.coordsAtPos(pos);
  } catch {
    const rect = fallbackEl?.getBoundingClientRect();
    return {
      top: rect ? rect.top + 28 : 120,
      bottom: rect ? rect.top + 48 : 140,
      left: rect ? rect.left + 16 : 64,
      right: rect ? rect.left + 120 : 180,
    };
  }
}

export async function uploadAndInsertEditorFiles({
  editor,
  api,
  files,
  fallbackImageName = 'pasted-image.png',
  onError,
}: {
  editor: Editor | null | undefined;
  api: MoteApiClient;
  files: File[];
  fallbackImageName?: string;
  onError?: (err: unknown) => void;
}): Promise<void> {
  if (!editor || editor.isDestroyed || files.length === 0) return;
  for (const f of files) {
    try {
      const name = f.name || (f.type.startsWith('image/') ? fallbackImageName : 'attachment');
      const up = await api.uploadBlob(f, name);
      if (editor.isDestroyed) return;
      if (f.type.startsWith('image/')) {
        editor
          .chain()
          .focus()
          .insertContent({
            type: 'moteImage',
            attrs: { sha256: up.sha256, mimeType: up.mime_type, width: up.width ?? null, height: up.height ?? null },
          })
          .run();
      } else {
        editor
          .chain()
          .focus()
          .insertContent({
            type: 'moteAttachment',
            attrs: { sha256: up.sha256, filename: f.name, mimeType: up.mime_type, sizeBytes: up.size_bytes },
          })
          .run();
      }
    } catch (err) {
      onError?.(err);
    }
  }
}

export function handleRichEditorPaste({
  editor,
  event,
  api,
  autoLocalizeImages,
  fallbackImageName = 'pasted-image.png',
  onUploadError,
}: {
  editor: Editor | null | undefined;
  event: ClipboardEvent;
  api: MoteApiClient;
  autoLocalizeImages: boolean;
  fallbackImageName?: string;
  onUploadError?: (err: unknown) => void;
}): boolean {
  const files = Array.from(event.clipboardData?.files || []);
  const imgs = files.filter((f) => f.type.startsWith('image/'));
  if (imgs.length > 0) {
    event.preventDefault();
    void uploadAndInsertEditorFiles({ editor, api, files: imgs, fallbackImageName, onError: onUploadError });
    return true;
  }

  const plain = event.clipboardData?.getData('text/plain') || '';
  const html = event.clipboardData?.getData('text/html') || '';
  const trimmed = plain.trim();

  // Notion-style paste URL over selected text -> converts selection directly into a hyperlink
  if (
    trimmed &&
    SINGLE_URL_RE.test(trimmed) &&
    editor &&
    !editor.isDestroyed &&
    !editor.isActive('codeBlock') &&
    !editor.state.selection.empty &&
    !('node' in editor.state.selection)
  ) {
    event.preventDefault();
    editor.chain().focus().setLink({ href: trimmed }).run();
    return true;
  }

  if (!html && autoLocalizeImages && IMAGE_URL_RE.test(trimmed) && typeof api.fetchBlobFromUrl === 'function') {
    event.preventDefault();
    void api
      .fetchBlobFromUrl(trimmed)
      .then((up) => {
        if (!editor || editor.isDestroyed) return;
        editor
          .chain()
          .focus()
          .insertContent({
            type: 'moteImage',
            attrs: { sha256: up.sha256, mimeType: up.mime_type, width: up.width ?? null, height: up.height ?? null },
          })
          .run();
      })
      .catch(() => {
        if (editor && !editor.isDestroyed) {
          editor.chain().focus().insertContent(trimmed).run();
        }
      });
    return true;
  }

  if (
    trimmed &&
    editor &&
    !editor.isDestroyed &&
    !editor.isActive('codeBlock') &&
    isStandaloneSvgMarkup(trimmed)
  ) {
    event.preventDefault();
    editor
      .chain()
      .focus()
      .insertContent({
        type: 'codeBlock',
        attrs: { language: 'svg' },
        content: [{ type: 'text', text: trimmed }],
      })
      .run();
    return true;
  }

  if (
    plain &&
    !html &&
    editor &&
    !editor.isDestroyed &&
    !editor.isActive('codeBlock') &&
    looksLikeMarkdown(plain) &&
    typeof api.parseMarkdown === 'function'
  ) {
    event.preventDefault();
    void api
      .parseMarkdown(plain)
      .then((parsed) => {
        if (!editor || editor.isDestroyed) return;
        const nodes = parsed.content_json?.content;
        if (Array.isArray(nodes) && nodes.length > 0) {
          editor.chain().focus().insertContent(nodes).run();
        } else {
          editor.chain().focus().insertContent(plain).run();
        }
      })
      .catch(() => {
        if (editor && !editor.isDestroyed) {
          editor.chain().focus().insertContent(plain).run();
        }
      });
    return true;
  }

  return false;
}

export type EditorInlineTrigger =
  | { kind: 'slash'; query: string; from: number; to: number; pos: { top: number; left: number } }
  | { kind: 'wikilink'; query: string; from: number; embed: boolean; pos: { top: number; left: number } }
  | { kind: 'date'; query: string; from: number; pos: { top: number; left: number } };

export function detectEditorInlineTrigger(
  editor: Editor,
  opts: {
    allowFullWidthSlash?: boolean;
    allowWikilink?: boolean;
    allowDateMention?: boolean;
    fallbackEl?: HTMLElement | null;
  } = {},
): EditorInlineTrigger | null {
  const { allowFullWidthSlash = true, allowWikilink = true, allowDateMention = true, fallbackEl = null } = opts;
  const { selection } = editor.state;
  if (!selection.empty) return null;
  const { from, $from } = selection;
  if ($from.parent.type.name === 'codeBlock') return null;

  const textBefore = $from.parent.textBetween(0, $from.parentOffset, undefined, '\ufffc');

  const slashRe = allowFullWidthSlash ? /(?:^|\s)[/／]([^\s/／]*)$/ : /(?:^|\s)\/([^\s/]*)$/;
  const slashMatch = slashRe.exec(textBefore);
  if (slashMatch) {
    const coords = safeEditorCoordsAtPos(editor, from, fallbackEl);
    return {
      kind: 'slash',
      query: slashMatch[1] || '',
      from: from - (slashMatch[1].length + 1),
      to: from,
      pos: { top: coords.bottom + 6, left: coords.left },
    };
  }

  if (allowWikilink) {
    const wikiMatch = /(!?)\[\[([^\]]*)$/.exec(textBefore);
    if (wikiMatch) {
      const coords = safeEditorCoordsAtPos(editor, from, fallbackEl);
      const isEmbed = wikiMatch[1] === '!';
      return {
        kind: 'wikilink',
        query: wikiMatch[2] || '',
        from: from - (wikiMatch[2].length + (isEmbed ? 3 : 2)),
        embed: isEmbed,
        pos: { top: coords.bottom + 6, left: coords.left },
      };
    }
  }

  if (allowDateMention) {
    const dateMatch = /(?:^|\s)@([a-zA-Z]*)$/.exec(textBefore);
    if (dateMatch) {
      const coords = safeEditorCoordsAtPos(editor, from, fallbackEl);
      return {
        kind: 'date',
        query: dateMatch[1] || '',
        from: from - (dateMatch[1].length + 1),
        pos: { top: coords.bottom + 6, left: coords.left },
      };
    }
  }

  return null;
}

export function computeSelectionBubblePosition(
  editor: Editor,
  containerEl?: HTMLElement | null,
  padLeft = 12,
): { top: number; left: number } | null {
  const sel = editor.state.selection;
  const { from, to, empty } = sel;
  const isNodeSel = 'node' in sel;
  const selectedText = !empty && !isNodeSel ? editor.state.doc.textBetween(from, to, '').trim() : '';
  if (empty || isNodeSel || !selectedText) return null;

  try {
    const start = editor.view.coordsAtPos(from);
    const end = editor.view.coordsAtPos(to);
    const bounds = containerEl?.getBoundingClientRect();
    const minLeft = bounds ? bounds.left + padLeft : 16;
    const maxLeft = Math.max(minLeft, (bounds ? bounds.right : window.innerWidth) - 420);
    return {
      top: Math.max(54, Math.min(start.top, end.top) - 46),
      left: Math.max(minLeft, Math.min(maxLeft, (start.left + end.left) / 2 - 190)),
    };
  } catch {
    return null;
  }
}

/* -------------------------------------------------------------------------- */
/* Rich Link Utilities (Normalize, Open, Preview Label, Active Range)         */
/* -------------------------------------------------------------------------- */

const UNSAFE_SCHEME_RE = /^(?:javascript|data|vbscript|file):/i;
const EXPLICIT_SCHEME_RE = /^(?:https?:\/\/|mote:\/\/|mailto:|tel:)/i;

export function normalizeEditorLinkHref(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed || UNSAFE_SCHEME_RE.test(trimmed)) return '';
  if (EXPLICIT_SCHEME_RE.test(trimmed)) return trimmed;
  return `https://${trimmed}`;
}

export function openEditorLinkHref(
  rawHref: string,
  opts?: { openDeepLink?: (url: string) => void },
): boolean {
  const href = normalizeEditorLinkHref(rawHref);
  if (!href) return false;
  if (/^mote:\/\//i.test(href) && opts?.openDeepLink) {
    opts.openDeepLink(href);
    return true;
  }
  if (typeof window !== 'undefined' && typeof window.moteDesktop?.openExternalUrl === 'function') {
    void window.moteDesktop.openExternalUrl(href);
    return true;
  }
  if (typeof window !== 'undefined' && typeof window.open === 'function') {
    window.open(href, '_blank', 'noopener,noreferrer');
    return true;
  }
  return false;
}

export interface LinkPreviewParts {
  host: string;
  path: string;
  isDeepLink: boolean;
  isMail: boolean;
  full: string;
}

export function formatLinkPreviewLabel(rawHref: string): LinkPreviewParts {
  const full = rawHref.trim();
  if (/^mote:\/\//i.test(full)) {
    const rest = full.replace(/^mote:\/\//i, '');
    return { host: 'mote://', path: rest, isDeepLink: true, isMail: false, full };
  }
  if (/^mailto:/i.test(full)) {
    return { host: full.replace(/^mailto:/i, ''), path: '', isDeepLink: false, isMail: true, full };
  }
  try {
    const parsed = new URL(EXPLICIT_SCHEME_RE.test(full) ? full : `https://${full}`);
    const host = parsed.hostname.replace(/^www\./i, '');
    const rawPath = `${parsed.pathname === '/' ? '' : parsed.pathname}${parsed.search}${parsed.hash}`;
    const path = rawPath.length > 42 ? `${rawPath.slice(0, 41)}…` : rawPath;
    return { host: host || full, path, isDeepLink: false, isMail: false, full };
  } catch {
    const concise = full.length > 48 ? `${full.slice(0, 47)}…` : full;
    return { host: concise, path: '', isDeepLink: false, isMail: false, full };
  }
}

export interface ActiveLinkRange {
  from: number;
  to: number;
  href: string;
  text: string;
}

/**
 * Resolves the contiguous ProseMirror range, href, and display text of the link mark
 * containing `pos` (for hover) or the current collapsed caret (when `pos` is omitted).
 */
export function resolveActiveLinkRange(editor: Editor, pos?: number): ActiveLinkRange | null {
  if (!editor || editor.isDestroyed) return null;
  const { doc, schema, selection } = editor.state;
  const linkMarkType = schema.marks.link;
  if (!linkMarkType) return null;

  const isHoverLookup = typeof pos === 'number';
  if (!isHoverLookup && !selection.empty) return null;

  const targetPos = Math.max(0, Math.min(doc.content.size, isHoverLookup ? pos : selection.from));
  const $pos = doc.resolve(targetPos);
  const parent = $pos.parent;
  if (!parent.isTextblock) return null;

  const parentStart = $pos.start();
  const runs: Array<{ from: number; to: number; href: string }> = [];
  let offset = 0;

  for (let i = 0; i < parent.childCount; i++) {
    const child = parent.child(i);
    const childFrom = parentStart + offset;
    const childTo = childFrom + child.nodeSize;
    offset += child.nodeSize;

    const mark = child.isText ? child.marks.find((m) => m.type === linkMarkType) : undefined;
    const href = mark ? String(mark.attrs.href || '') : '';
    if (mark && href) {
      const prev = runs[runs.length - 1];
      if (prev && prev.href === href && prev.to === childFrom) {
        prev.to = childTo;
      } else {
        runs.push({ from: childFrom, to: childTo, href });
      }
    }
  }

  if (runs.length === 0) return null;

  let match = runs.find((r) =>
    isHoverLookup ? r.from <= targetPos && targetPos < r.to : r.from < targetPos && targetPos < r.to,
  );

  if (!match) {
    if (isHoverLookup) {
      match = runs.find((r) => r.from <= targetPos && targetPos <= r.to);
    } else if (editor.isActive('link')) {
      const activeHref = String(editor.getAttributes('link').href || '');
      match =
        runs.find((r) => r.from <= targetPos && targetPos <= r.to && (!activeHref || r.href === activeHref)) ||
        runs.find((r) => r.from <= targetPos && targetPos <= r.to);
    }
  }

  if (!match) return null;
  return {
    from: match.from,
    to: match.to,
    href: match.href,
    text: doc.textBetween(match.from, match.to, ''),
  };
}

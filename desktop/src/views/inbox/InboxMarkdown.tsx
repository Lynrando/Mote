import React, { useMemo, useState } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Code2,
  Copy,
  FileText,
  Info,
  Lightbulb,
  Paperclip,
} from 'lucide-react';
import { Checkbox } from '../../components/Checkbox';
import { openEditorLinkHref } from '../../editor/editorCore';
import { tagColorClass } from '../../utils/format';
import { useRenderedLatex } from '../../utils/katex';

export interface InboxImageAsset { src: string; alt: string }

export interface InboxMarkdownProps {
  markdown: string;
  blobUrl: (sha256: string) => string;
  onToggleTodo: (lineIndex: number, nextChecked: boolean) => void;
  onTagClick?: (tag: string) => void;
  onWikiLinkClick?: (target: string) => void;
  onImageClick?: (images: InboxImageAsset[], index: number) => void;
  collapsible?: boolean;
}

type CalloutKind = 'info' | 'note' | 'tip' | 'warning' | 'danger';

type BlockNode =
  | { kind: 'heading'; level: number; text: string; key: string }
  | { kind: 'code'; lang: string; code: string; key: string }
  | { kind: 'math'; latex: string; key: string }
  | { kind: 'callout'; variant: CalloutKind; emoji: string; lines: string[]; key: string }
  | { kind: 'toggle'; summary: string; body: string; defaultOpen: boolean; key: string }
  | { kind: 'columns'; columns: string[]; key: string }
  | { kind: 'html'; html: string; key: string }
  | { kind: 'quote'; lines: string[]; key: string }
  | { kind: 'hr'; key: string }
  | { kind: 'todo'; lineIndex: number; checked: boolean; text: string; key: string }
  | { kind: 'ul'; text: string; key: string }
  | { kind: 'ol'; num: string; text: string; key: string }
  | { kind: 'table'; headers: string[]; rows: string[][]; key: string }
  | { kind: 'attachment'; label: string; src: string; key: string }
  | { kind: 'images'; images: InboxImageAsset[]; offset: number; key: string }
  | { kind: 'paragraph'; lines: string[]; key: string };

const IMG_LINE_RE = /^!\[([^\]]*)\]\((?:mote-blob:\/\/([a-fA-F0-9]+)|(?:\/?assets\/)([a-fA-F0-9]{16,64})(?:\.[a-zA-Z0-9]+)?|(https?:\/\/[^\s)]+))\)$/;
const ATTACH_LINE_RE = /^\[((?:\\.|[^\]])+)\]\((?:mote-blob:\/\/([a-fA-F0-9]+)|(?:\/?assets\/)([a-fA-F0-9]{16,64})(?:\.[a-zA-Z0-9]+)?)\)$/;
const HR_RE = /^(?:---+|\*\*\*+|___+)$/;
const CALLOUT_HEADER_RE = /^>\s*\[!([A-Za-z]+)\](.*)$/;
const HUE_COMMENT_RE = /<!--\s*hue:[^\s>]+\s*-->/g;
const TOGGLE_META_RE = /<!--\s*toggle:[^>]*-->/g;
const MOTE_MARK_COMMENT_RE = /<!--\s*\/?mote:(?:mark|link)[^>]*-->/g;
const TABLE_SEP_RE = /^\s*\|?\s*:?-{1,}:?(?:\s*\|\s*:?-{1,}:?)+\s*\|?\s*$/;
const TABLE_SINGLE_SEP_RE = /^\s*\|\s*:?-{1,}:?\s*\|\s*$/;

function splitTableRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith('|')) s = s.slice(1);
  if (s.endsWith('|') && !s.endsWith('\\|')) s = s.slice(0, -1);
  const cells: string[] = [];
  let cur = '';
  let inCode = false;
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (ch === '\\' && i + 1 < s.length && s[i + 1] === '|') {
      cur += '|';
      i++;
      continue;
    }
    if (ch === '`') inCode = !inCode;
    if (ch === '|' && !inCode) {
      cells.push(cur.trim());
      cur = '';
    } else {
      cur += ch;
    }
  }
  cells.push(cur.trim());
  return cells;
}

const isTableStart = (lines: string[], idx: number): boolean => {
  if (idx + 1 >= lines.length) return false;
  const head = lines[idx].trim();
  const sep = lines[idx + 1].trim();
  if (!head.includes('|')) return false;
  return TABLE_SEP_RE.test(sep) || TABLE_SINGLE_SEP_RE.test(sep);
};

function normalizeCalloutVariant(rawTag: string): CalloutKind {
  const t = rawTag.trim().toLowerCase();
  if (t === 'tip' || t === 'success') return 'tip';
  if (t === 'warning' || t === 'caution' || t === 'important') return 'warning';
  if (t === 'danger' || t === 'error' || t === 'bug') return 'danger';
  if (t === 'note') return 'note';
  return 'info';
}

const CALLOUT_STYLES: Record<CalloutKind, { box: string; icon: React.ComponentType<{ className?: string }>; label: string }> = {
  info: { box: 'border-sky-500/25 bg-sky-500/[0.07] text-sky-700 dark:text-sky-300', icon: Info, label: 'Info' },
  note: { box: 'border-[var(--mote-accent)]/25 bg-[var(--mote-accent-soft)]/45 text-[var(--mote-accent)]', icon: FileText, label: 'Note' },
  tip: { box: 'border-emerald-500/25 bg-emerald-500/[0.07] text-emerald-700 dark:text-emerald-300', icon: Lightbulb, label: 'Tip' },
  warning: { box: 'border-amber-500/30 bg-amber-500/[0.08] text-amber-700 dark:text-amber-300', icon: AlertTriangle, label: 'Warning' },
  danger: { box: 'border-rose-500/30 bg-rose-500/[0.08] text-rose-700 dark:text-rose-300', icon: AlertCircle, label: 'Danger' },
};

const HEADING_CLS = ['', 'text-[15px] font-semibold leading-snug text-[var(--mote-fg)]', 'text-[14px] font-semibold leading-snug text-[var(--mote-fg)]', 'text-[13.5px] font-semibold leading-snug text-[var(--mote-fg)]/95'];
const INLINE_RE = /(`[^`\n]+`|\$(?!\s)[^$\n]+?(?<!\s)\$|<u>[^<\n]+<\/u>|\[\[[^\]\n]+\]\]|\[[^\]\n]+\]\(https?:\/\/[^\s)]+\)|https?:\/\/[^\s<>()]+|\*\*[^*\n]+\*\*|~~[^~\n]+~~|==[^=\n]+==|\*[^*\n]+\*|(?:^|[\s(])#[A-Za-z0-9_\u4e00-\u9fa5/-]+)/g;
const LINK_CLS = 'text-[var(--mote-accent)] underline decoration-[var(--mote-accent)]/40 underline-offset-2 hover:decoration-[var(--mote-accent)]';
const COLLAPSE_MASK: React.CSSProperties = { WebkitMaskImage: 'linear-gradient(to bottom, black 70%, transparent 100%)', maskImage: 'linear-gradient(to bottom, black 70%, transparent 100%)' };

const resolveImg = (line: string, blobUrl: (s: string) => string): InboxImageAsset | null => {
  const m = line.trim().match(IMG_LINE_RE);
  if (!m) return null;
  const sha = m[2] || m[3];
  return { src: sha ? blobUrl(sha) : m[4], alt: m[1] || 'attachment' };
};

const resolveAttachment = (line: string, blobUrl: (s: string) => string): { label: string; src: string } | null => {
  const m = line.trim().match(ATTACH_LINE_RE);
  if (!m) return null;
  const sha = m[2] || m[3];
  return { label: m[1].replace(/\\([[\]])/g, '$1'), src: blobUrl(sha) };
};

const isBoundary = (line: string, blobUrl: (s: string) => string) => {
  const t = line.trim();
  return (
    !t ||
    t.startsWith('```') ||
    t.startsWith('$$') ||
    t.startsWith(':::') ||
    t.startsWith('<details') ||
    t.startsWith('<!-- mote:html') ||
    Boolean(resolveImg(t, blobUrl)) ||
    Boolean(resolveAttachment(t, blobUrl)) ||
    HR_RE.test(t) ||
    /^#{1,4}\s+/.test(t) ||
    /^\s*(?:>\s?|[-*]\s+\[[ xX]\]\s+|[-*]\s+|\d+\.\s+)/.test(line)
  );
};

const stripAria = (s: string) =>
  s
    .replace(MOTE_MARK_COMMENT_RE, '')
    .replace(/<\/?u>/g, '')
    .replace(/\[\[([^\]|]+)\|([^\]]+)\]\]/g, '$2')
    .replace(/\[\[([^\]]+)\]\]/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/\*\*([^*]+)\*\*|~~([^~]+)~~|==([^=]+)==|`([^`]+)`/g, '$1$2$3$4')
    .trim();

function parseBlocks(raw: string, blobUrl: (s: string) => string) {
  const lines = raw.replace(/\r\n/g, '\n').split('\n');
  const blocks: BlockNode[] = [];
  const allImages: InboxImageAsset[] = [];

  for (let i = 0; i < lines.length; ) {
    const line = lines[i], t = line.trim();
    if (!t) { i++; continue; }

    // 1. Rendered HTML block: <!-- mote:html ... --> ... <!-- /mote:html -->
    if (t.startsWith('<!-- mote:html')) {
      const start = i++;
      const htmlLines: string[] = [];
      while (i < lines.length && !lines[i].trim().startsWith('<!-- /mote:html')) {
        htmlLines.push(lines[i++]);
      }
      if (i < lines.length) i++;
      blocks.push({ kind: 'html', html: htmlLines.join('\n').trim(), key: `html-${start}` });
      continue;
    }

    // 2. Container directives: ::: columns / ::: toggle
    if (t.startsWith(':::')) {
      const dirMatch = t.match(/^(:{3,})\s*([a-zA-Z]+)(.*)$/);
      if (dirMatch) {
        const fenceLen = dirMatch[1].length;
        const dirName = dirMatch[2].toLowerCase();
        const dirRest = dirMatch[3].trim();
        const closeRe = new RegExp(`^:{${fenceLen},}\\s*$`);
        if (dirName === 'toggle') {
          const start = i++;
          const bodyLines: string[] = [];
          while (i < lines.length && !closeRe.test(lines[i].trim())) {
            bodyLines.push(lines[i++]);
          }
          if (i < lines.length) i++;
          blocks.push({
            kind: 'toggle',
            summary: dirRest.replace(TOGGLE_META_RE, '').trim() || 'Toggle',
            body: bodyLines.join('\n').trim(),
            defaultOpen: false,
            key: `tog-${start}`,
          });
          continue;
        }
        if (dirName === 'columns') {
          const start = i++;
          const columns: string[] = [];
          let currentCol: string[] | null = null;
          let depth = 0;
          while (i < lines.length) {
            const cur = lines[i].trim();
            if (/^:{3,}\s*column\b/i.test(cur)) {
              if (currentCol !== null) columns.push(currentCol.join('\n').trim());
              currentCol = [];
              depth = 1;
              i++;
              continue;
            }
            if (depth > 0 && /^:{3,}\s*$/.test(cur)) {
              if (currentCol !== null) {
                columns.push(currentCol.join('\n').trim());
                currentCol = null;
              }
              depth = 0;
              i++;
              continue;
            }
            if (depth === 0 && closeRe.test(cur)) {
              i++;
              break;
            }
            if (currentCol !== null) currentCol.push(lines[i]);
            i++;
          }
          if (currentCol !== null) columns.push(currentCol.join('\n').trim());
          if (columns.length > 0) {
            blocks.push({ kind: 'columns', columns, key: `cols-${start}` });
            continue;
          }
        }
      }
    }

    // 3. HTML <details><summary>...</summary>...</details> toggleHeading / toggleBlock
    if (t.startsWith('<details')) {
      const start = i;
      const defaultOpen = /\bopen\b/i.test(t);
      const detailLines: string[] = [lines[i++]];
      while (i < lines.length && !detailLines[detailLines.length - 1].includes('</details>')) {
        detailLines.push(lines[i++]);
      }
      const joined = detailLines.join('\n');
      const sumMatch = joined.match(/<summary[^>]*>([\s\S]*?)<\/summary>/i);
      const summaryRaw = (sumMatch?.[1] || 'Toggle').replace(TOGGLE_META_RE, '').replace(/<[^>]+>/g, '').trim();
      const bodyRaw = joined
        .replace(/^<details[^>]*>/i, '')
        .replace(/<summary[^>]*>[\s\S]*?<\/summary>/i, '')
        .replace(/<\/details>\s*$/i, '')
        .replace(TOGGLE_META_RE, '')
        .trim();
      blocks.push({ kind: 'toggle', summary: summaryRaw || 'Toggle', body: bodyRaw, defaultOpen, key: `det-${start}` });
      continue;
    }

    // 4. Fenced code block
    const fence = t.match(/^```([A-Za-z0-9_+-]*)\s*$/);
    if (fence) {
      const start = i++, codeLines: string[] = [];
      while (i < lines.length && !lines[i].trim().startsWith('```')) codeLines.push(lines[i++]);
      if (i < lines.length) i++;
      blocks.push({ kind: 'code', lang: fence[1] || '', code: codeLines.join('\n'), key: `c-${start}` });
      continue;
    }

    // 5. Block Math: $$...$$
    if (t.startsWith('$$')) {
      const start = i;
      const singleLine = t.match(/^\$\$(.+?)\$\$$/);
      if (singleLine) {
        blocks.push({ kind: 'math', latex: singleLine[1].trim(), key: `m-${start}` });
        i++;
        continue;
      }
      i++;
      const mathLines: string[] = [];
      while (i < lines.length && lines[i].trim() !== '$$') mathLines.push(lines[i++]);
      if (i < lines.length) i++;
      blocks.push({ kind: 'math', latex: mathLines.join('\n').trim(), key: `m-${start}` });
      continue;
    }

    // 6. Standalone images (mote-blob://, assets/<sha>, https://)
    const firstImg = resolveImg(t, blobUrl);
    if (firstImg) {
      const start = i++, offset = allImages.length, imgs = [firstImg];
      allImages.push(firstImg);
      while (i < lines.length) {
        const cur = lines[i].trim();
        if (!cur) { if (i + 1 < lines.length && resolveImg(lines[i + 1], blobUrl)) { i++; continue; } break; }
        const nextImg = resolveImg(cur, blobUrl);
        if (!nextImg) break;
        imgs.push(nextImg); allImages.push(nextImg); i++;
      }
      blocks.push({ kind: 'images', images: imgs, offset, key: `img-${start}` });
      continue;
    }

    // 7. Standalone file attachment ([filename](assets/<sha>) or mote-blob://)
    const attach = resolveAttachment(t, blobUrl);
    if (attach) {
      blocks.push({ kind: 'attachment', label: attach.label, src: attach.src, key: `att-${i++}` });
      continue;
    }

    if (HR_RE.test(t)) { blocks.push({ kind: 'hr', key: `hr-${i++}` }); continue; }
    const h = t.match(/^(#{1,4})\s+(.+)$/);
    if (h) { blocks.push({ kind: 'heading', level: h[1].length, text: h[2], key: `h-${i++}` }); continue; }

    // 8. Callout (> [!NOTE] ...) vs plain blockquote
    const callout = line.trim().match(CALLOUT_HEADER_RE);
    if (callout) {
      const start = i++;
      const variant = normalizeCalloutVariant(callout[1]);
      const emoji = callout[2].replace(HUE_COMMENT_RE, '').trim();
      const cLines: string[] = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        cLines.push(lines[i++].replace(/^\s*>\s?/, ''));
      }
      blocks.push({ kind: 'callout', variant, emoji, lines: cLines, key: `cal-${start}` });
      continue;
    }

    if (/^\s*>\s?/.test(line)) {
      const start = i, qLines: string[] = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) qLines.push(lines[i++].replace(/^\s*>\s?/, ''));
      blocks.push({ kind: 'quote', lines: qLines, key: `q-${start}` });
      continue;
    }

    const todo = line.match(/^\s*[-*]\s+\[([ xX])\]\s+(.*)$/);
    if (todo) { blocks.push({ kind: 'todo', lineIndex: i, checked: todo[1].toLowerCase() === 'x', text: todo[2], key: `t-${i++}` }); continue; }
    const ul = line.match(/^\s*[-*]\s+(.+)$/);
    if (ul) { blocks.push({ kind: 'ul', text: ul[1], key: `u-${i++}` }); continue; }
    const ol = line.match(/^\s*(\d+)\.\s+(.+)$/);
    if (ol) { blocks.push({ kind: 'ol', num: ol[1], text: ol[2], key: `o-${i++}` }); continue; }

    if (isTableStart(lines, i)) {
      const start = i;
      const headers = splitTableRow(lines[i]);
      i += 2; // skip header + separator
      const rows: string[][] = [];
      while (i < lines.length && lines[i].trim() && lines[i].includes('|') && !isBoundary(lines[i], blobUrl)) {
        const rawCells = splitTableRow(lines[i]);
        const padded = Array.from({ length: headers.length }, (_, ci) => rawCells[ci] ?? '');
        rows.push(padded);
        i++;
      }
      blocks.push({ kind: 'table', headers, rows, key: `tbl-${start}` });
      continue;
    }

    const start = i, pLines = [lines[i++]];
    while (i < lines.length && !isBoundary(lines[i], blobUrl) && !isTableStart(lines, i)) pLines.push(lines[i++]);
    blocks.push({ kind: 'paragraph', lines: pLines, key: `p-${start}` });
  }
  return { blocks, allImages };
}

function InlineMathSpan({ latex }: { latex: string }) {
  const { html } = useRenderedLatex(latex, false);
  if (html) {
    return <span className="mx-0.5 inline-block align-baseline" dangerouslySetInnerHTML={{ __html: html }} />;
  }
  return <code className="rounded-[5px] bg-[var(--mote-wash-subtle)] px-1 py-[1px] font-mono text-[12px]">{latex}</code>;
}

function BlockMathCard({ latex }: { latex: string }) {
  const { html, err } = useRenderedLatex(latex, true);
  return (
    <div onClick={(e) => e.stopPropagation()} className="my-1.5 overflow-x-auto rounded-[11px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-3 py-2 text-center">
      {html ? (
        <div dangerouslySetInnerHTML={{ __html: html }} />
      ) : (
        <code className="font-mono text-[12px] text-[var(--mote-muted)]">{err ? `${latex} (${err})` : latex}</code>
      )}
    </div>
  );
}

function ToggleCard({
  summary,
  body,
  defaultOpen,
  blobUrl,
  onTagClick,
  onWikiLinkClick,
  onImageClick,
}: {
  summary: string;
  body: string;
  defaultOpen: boolean;
  blobUrl: (sha256: string) => string;
  onTagClick?: (tag: string) => void;
  onWikiLinkClick?: (target: string) => void;
  onImageClick?: (images: InboxImageAsset[], index: number) => void;
}) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <div onClick={(e) => e.stopPropagation()} className="my-1 rounded-[10px] border border-[var(--mote-border)]/80 bg-[var(--mote-surface-subtle)]/60 px-2.5 py-1.5">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-1.5 text-left text-[13px] font-medium text-[var(--mote-fg)] cursor-pointer"
      >
        <ChevronRight className={`h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)] transition-transform ${open ? 'rotate-90' : ''}`} />
        <span className="min-w-0 flex-1 break-words">{renderInline(summary, onTagClick, onWikiLinkClick)}</span>
      </button>
      {open && body && (
        <div className="mt-1.5 border-t border-[var(--mote-border)]/60 pt-1.5 pl-5">
          <InboxMarkdown
            markdown={body}
            blobUrl={blobUrl}
            onToggleTodo={() => {}}
            onTagClick={onTagClick}
            onWikiLinkClick={onWikiLinkClick}
            onImageClick={onImageClick}
            collapsible={false}
          />
        </div>
      )}
    </div>
  );
}

function renderInline(rawText: string, onTagClick?: (t: string) => void, onWikiLinkClick?: (t: string) => void): React.ReactNode {
  const text = rawText.replace(MOTE_MARK_COMMENT_RE, '');
  const nodes: React.ReactNode[] = [];
  let last = 0, k = 0;
  INLINE_RE.lastIndex = 0;
  for (let m: RegExpExecArray | null; (m = INLINE_RE.exec(text)) !== null; ) {
    const tok = m[0];
    if (m.index > last) nodes.push(text.slice(last, m.index));
    if (tok.startsWith('`')) nodes.push(<code key={k++} className="rounded-[5px] border border-[var(--mote-code-border)] bg-[var(--mote-code-bg)] px-1 py-[1px] font-mono text-[12px] text-[var(--mote-fg)]">{tok.slice(1, -1)}</code>);
    else if (tok.startsWith('$') && tok.endsWith('$')) nodes.push(<InlineMathSpan key={k++} latex={tok.slice(1, -1)} />);
    else if (tok.startsWith('<u>') && tok.endsWith('</u>')) nodes.push(<u key={k++} className="underline decoration-current underline-offset-2">{tok.slice(3, -4)}</u>);
    else if (tok.startsWith('[[')) {
      const [rawTarget, rawAlias] = tok.slice(2, -2).split('|');
      nodes.push(<button key={k++} type="button" onClick={(e) => { e.stopPropagation(); onWikiLinkClick?.((rawTarget || '').trim()); }} className="mx-0.5 inline-flex items-center gap-0.5 rounded-[6px] bg-[var(--mote-accent-soft)] px-1.5 py-[0.5px] text-[12.5px] font-medium text-[var(--mote-accent)] hover:underline cursor-pointer"><FileText className="h-3 w-3 shrink-0 opacity-75" /><span>{(rawAlias || rawTarget || '').trim()}</span></button>);
    } else if (tok.startsWith('[')) {
      const idx = tok.indexOf('](');
      const href = tok.slice(idx + 2, -1);
      nodes.push(
        <a
          key={k++}
          href={href}
          title={href}
          target="_blank"
          rel="noopener noreferrer"
          onClick={(e) => {
            e.preventDefault();
            e.stopPropagation();
            openEditorLinkHref(href);
          }}
          className={LINK_CLS}
        >
          {tok.slice(1, idx)}
        </a>,
      );
    } else if (tok.startsWith('http://') || tok.startsWith('https://')) {
      const href = tok.replace(/[.,;:!?]+$/, '');
      nodes.push(
        <React.Fragment key={k++}>
          <a
            href={href}
            title={href}
            target="_blank"
            rel="noopener noreferrer"
            onClick={(e) => {
              e.preventDefault();
              e.stopPropagation();
              openEditorLinkHref(href);
            }}
            className={`break-all ${LINK_CLS}`}
          >
            {href}
          </a>
          {tok.slice(href.length)}
        </React.Fragment>,
      );
    } else if (tok.startsWith('**')) nodes.push(<strong key={k++} className="font-semibold text-[var(--mote-fg)]">{tok.slice(2, -2)}</strong>);
    else if (tok.startsWith('~~')) nodes.push(<del key={k++} className="opacity-60">{tok.slice(2, -2)}</del>);
    else if (tok.startsWith('==')) nodes.push(<mark key={k++} className="rounded-[4px] bg-[var(--mote-comment-fill)] px-1 text-[var(--mote-fg)]">{tok.slice(2, -2)}</mark>);
    else if (tok.startsWith('*')) nodes.push(<em key={k++} className="italic">{tok.slice(1, -1)}</em>);
    else {
      const hi = tok.indexOf('#'), tag = tok.slice(hi + 1);
      if (hi > 0) nodes.push(tok.slice(0, hi));
      nodes.push(<button key={k++} type="button" onClick={(e) => { e.stopPropagation(); onTagClick?.(tag); }} className={`inline-flex items-center rounded-full px-1.5 py-[0.5px] text-[11.5px] font-medium transition-opacity hover:opacity-85 cursor-pointer ${tagColorClass(tag)}`}>#{tag}</button>);
    }
    last = m.index + tok.length;
  }
  if (last < text.length) nodes.push(text.slice(last));
  return nodes;
}

function CodeBlock({ lang, code }: { lang: string; code: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div onClick={(e) => e.stopPropagation()} className="group/code relative my-1.5 overflow-hidden rounded-[11px] border border-[var(--mote-code-border)] bg-[var(--mote-code-bg)]">
      <div className="flex items-center justify-between border-b border-[var(--mote-code-border)]/70 px-2.5 py-1 text-[10.5px] text-[var(--mote-muted)]">
        <span className="font-mono uppercase tracking-wider">{lang || 'code'}</span>
        <button type="button" aria-label="Copy code" onClick={(e) => { e.stopPropagation(); void navigator.clipboard?.writeText(code).then(() => { setCopied(true); window.setTimeout(() => setCopied(false), 1500); }); }} className="inline-flex items-center gap-1 rounded-[6px] px-1.5 py-0.5 text-[10.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
          {copied ? <Check className="h-3 w-3 text-emerald-500" /> : <Copy className="h-3 w-3" />}<span>{copied ? 'Copied' : 'Copy'}</span>
        </button>
      </div>
      <pre className="overflow-x-auto px-3 py-2 font-mono text-[12px] leading-[1.55] text-[var(--mote-fg)]"><code>{code}</code></pre>
    </div>
  );
}

export function InboxMarkdown({ markdown, blobUrl, onToggleTodo, onTagClick, onWikiLinkClick, onImageClick, collapsible = true }: InboxMarkdownProps) {
  const [expanded, setExpanded] = useState(false);
  const trimmed = markdown.trim();
  const { blocks, allImages } = useMemo(() => parseBlocks(trimmed, blobUrl), [blobUrl, trimmed]);
  const isLong = collapsible && (trimmed.split('\n').length > 10 || trimmed.length > 440 || blocks.length > 8);
  const collapsed = isLong && !expanded;
  if (!trimmed) return null;
  const inline = (s: string) => renderInline(s, onTagClick, onWikiLinkClick);

  return (
    <div className="space-y-1">
      <div data-testid="inbox-markdown-body" data-collapsed={collapsed ? 'true' : undefined} style={collapsed ? COLLAPSE_MASK : undefined} className={`space-y-1.5 text-[13.5px] leading-[1.62] text-[var(--mote-fg)]/88 ${collapsed ? 'max-h-[210px] overflow-hidden' : ''}`}>
        {blocks.map((b) => {
          if (b.kind === 'heading') return <div key={b.key} className={HEADING_CLS[Math.min(3, b.level)]}>{inline(b.text)}</div>;
          if (b.kind === 'code') return <CodeBlock key={b.key} lang={b.lang} code={b.code} />;
          if (b.kind === 'math') return <BlockMathCard key={b.key} latex={b.latex} />;
          if (b.kind === 'html') {
            return (
              <div key={b.key} className="my-1 inline-flex items-center gap-1.5 rounded-[10px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-2.5 py-1 text-[12px] text-[var(--mote-muted)]">
                <Code2 className="h-3.5 w-3.5 shrink-0" />
                <span>HTML Block · open note to interact</span>
              </div>
            );
          }
          if (b.kind === 'callout') {
            const spec = CALLOUT_STYLES[b.variant];
            const Icon = spec.icon;
            return (
              <div key={b.key} data-testid="inbox-callout" className={`my-1.5 flex items-start gap-2.5 rounded-[12px] border px-3 py-2 text-[13px] ${spec.box}`}>
                <span className="mt-0.5 shrink-0">{b.emoji ? <span>{b.emoji}</span> : <Icon className="h-4 w-4" />}</span>
                <div className="min-w-0 flex-1 space-y-0.5 text-[var(--mote-fg)]/90">
                  {b.lines.length > 0 ? (
                    b.lines.map((ln, idx) => <p key={idx} className="break-words">{inline(ln)}</p>)
                  ) : (
                    <span className="font-medium">{spec.label}</span>
                  )}
                </div>
              </div>
            );
          }
          if (b.kind === 'toggle') {
            return (
              <ToggleCard
                key={b.key}
                summary={b.summary}
                body={b.body}
                defaultOpen={b.defaultOpen}
                blobUrl={blobUrl}
                onTagClick={onTagClick}
                onWikiLinkClick={onWikiLinkClick}
                onImageClick={onImageClick}
              />
            );
          }
          if (b.kind === 'columns') {
            return (
              <div key={b.key} className={`my-1.5 grid gap-2.5 ${b.columns.length >= 3 ? 'grid-cols-1 sm:grid-cols-3' : 'grid-cols-1 sm:grid-cols-2'}`}>
                {b.columns.map((colMd, ci) => (
                  <div key={ci} className="rounded-[10px] border border-[var(--mote-border)]/70 bg-[var(--mote-surface-subtle)]/40 p-2.5">
                    <InboxMarkdown
                      markdown={colMd}
                      blobUrl={blobUrl}
                      onToggleTodo={() => {}}
                      onTagClick={onTagClick}
                      onWikiLinkClick={onWikiLinkClick}
                      onImageClick={onImageClick}
                      collapsible={false}
                    />
                  </div>
                ))}
              </div>
            );
          }
          if (b.kind === 'attachment') {
            return (
              <div key={b.key} onClick={(e) => e.stopPropagation()} className="pt-0.5">
                <a
                  href={b.src}
                  target="_blank"
                  rel="noopener noreferrer"
                  data-testid="inbox-attachment"
                  className="inline-flex max-w-full items-center gap-1.5 rounded-[10px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-2.5 py-1 text-[12px] font-medium text-[var(--mote-fg)] hover:border-[var(--mote-border-strong)] hover:bg-[var(--mote-wash-hover)]"
                >
                  <Paperclip className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
                  <span className="truncate">{b.label}</span>
                </a>
              </div>
            );
          }
          if (b.kind === 'hr') return <hr key={b.key} className="my-2 border-0 border-t border-[var(--mote-border)]" />;
          if (b.kind === 'quote') return <blockquote key={b.key} className="my-1 border-l-2 border-[var(--mote-accent)]/45 pl-3 text-[13px] text-[var(--mote-muted)]">{b.lines.map((ln, idx) => <p key={idx} className="break-words">{inline(ln)}</p>)}</blockquote>;
          if (b.kind === 'todo') return <div key={b.key} onClick={(e) => e.stopPropagation()} className="flex items-start gap-2 py-0.5"><Checkbox checked={b.checked} onChange={(e) => onToggleTodo(b.lineIndex, e.target.checked)} aria-label={stripAria(b.text) || b.text} className="mt-[3px]" /><span className={`min-w-0 break-words ${b.checked ? 'line-through opacity-55' : ''}`}>{inline(b.text)}</span></div>;
          if (b.kind === 'ul') return <div key={b.key} className="flex items-start gap-2 pl-1"><span className="mt-[9px] h-[4.5px] w-[4.5px] shrink-0 rounded-full bg-[var(--mote-muted)]/70" /><span className="min-w-0 break-words">{inline(b.text)}</span></div>;
          if (b.kind === 'ol') return <div key={b.key} className="flex items-start gap-2 pl-0.5"><span className="shrink-0 tabular-nums text-[12px] font-medium text-[var(--mote-muted)]">{b.num}.</span><span className="min-w-0 break-words">{inline(b.text)}</span></div>;
          if (b.kind === 'table') {
            return (
              <div key={b.key} className="my-1.5 overflow-x-auto">
                <table className="w-full border-separate border-spacing-0 rounded-[12px] border border-[var(--mote-border-strong)] bg-white/34 dark:bg-white/[0.02] text-[13px] leading-[1.48]">
                  <thead>
                    <tr>
                      {b.headers.map((h, hi) => (
                        <th
                          key={hi}
                          className={`border-r border-b border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-3 py-[6px] text-left text-[12.5px] font-semibold text-[var(--mote-fg)] last:border-r-0 first:rounded-tl-[11px] last:rounded-tr-[11px] ${b.rows.length === 0 ? 'border-b-0 first:rounded-bl-[11px] last:rounded-br-[11px]' : ''}`}
                        >
                          {inline(h)}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  {b.rows.length > 0 && (
                    <tbody>
                      {b.rows.map((row, ri) => {
                        const isLast = ri === b.rows.length - 1;
                        return (
                          <tr key={ri}>
                            {row.map((cell, ci) => (
                              <td
                                key={ci}
                                className={`border-r border-b border-[var(--mote-border)] px-3 py-[6px] align-middle text-[var(--mote-fg)]/90 last:border-r-0 ${isLast ? 'border-b-0 first:rounded-bl-[11px] last:rounded-br-[11px]' : ''}`}
                              >
                                {inline(cell)}
                              </td>
                            ))}
                          </tr>
                        );
                      })}
                    </tbody>
                  )}
                </table>
              </div>
            );
          }
          if (b.kind === 'images') {
            if (b.images.length === 1) {
              return <div key={b.key} className="pt-1"><button type="button" onClick={(e) => { e.stopPropagation(); onImageClick?.(allImages, b.offset); }} className="block overflow-hidden rounded-[12px] border border-[var(--mote-border)] transition-transform hover:scale-[1.005] cursor-zoom-in"><img src={b.images[0].src} alt={b.images[0].alt} loading="lazy" className="max-h-[220px] w-auto max-w-full object-cover" /></button></div>;
            }
            const visible = b.images.slice(0, 6), extra = b.images.length - visible.length;
            return (
              <div key={b.key} data-testid="inbox-image-grid" className={`grid gap-1.5 pt-1 ${visible.length === 2 ? 'grid-cols-2' : 'grid-cols-3 max-sm:grid-cols-2'}`}>
                {visible.map((img, idx) => (
                  <button key={`${b.key}-${idx}`} type="button" onClick={(e) => { e.stopPropagation(); onImageClick?.(allImages, b.offset + idx); }} className={`relative overflow-hidden rounded-[10px] border border-[var(--mote-border)] cursor-zoom-in ${visible.length === 2 ? 'aspect-[16/10]' : 'aspect-square'}`}>
                    <img src={img.src} alt={img.alt} loading="lazy" className="h-full w-full object-cover transition-transform duration-200 hover:scale-[1.03]" />
                    {extra > 0 && idx === visible.length - 1 && <div className="absolute inset-0 flex items-center justify-center bg-black/48 text-[14px] font-semibold text-white">+{extra}</div>}
                  </button>
                ))}
              </div>
            );
          }
          return <p key={b.key} className="whitespace-pre-wrap break-words">{b.lines.map((ln, idx) => <React.Fragment key={idx}>{idx > 0 && <br />}{inline(ln)}</React.Fragment>)}</p>;
        })}
      </div>
      {isLong && (
        <button type="button" data-testid="inbox-expand-toggle" onClick={(e) => { e.stopPropagation(); setExpanded((v) => !v); }} className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11.5px] font-medium text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer">
          {expanded ? <><ChevronUp className="h-3 w-3" /><span>Show less</span></> : <><ChevronDown className="h-3 w-3" /><span>Show more</span></>}
        </button>
      )}
    </div>
  );
}

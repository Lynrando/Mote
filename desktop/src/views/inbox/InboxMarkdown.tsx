import React, { useMemo, useState } from 'react';
import { Check, ChevronDown, ChevronUp, Copy, FileText } from 'lucide-react';
import { Checkbox } from '../../components/Checkbox';
import { tagColorClass } from '../../utils/format';

export interface InboxImageAsset {
  src: string;
  alt: string;
}

export interface InboxMarkdownProps {
  markdown: string;
  blobUrl: (sha256: string) => string;
  onToggleTodo: (lineIndex: number, nextChecked: boolean) => void;
  onTagClick?: (tag: string) => void;
  onWikiLinkClick?: (target: string) => void;
  onImageClick?: (images: InboxImageAsset[], index: number) => void;
  collapsible?: boolean;
}

type BlockNode =
  | { kind: 'heading'; level: number; text: string; key: string }
  | { kind: 'code'; lang: string; code: string; key: string }
  | { kind: 'quote'; lines: string[]; key: string }
  | { kind: 'hr'; key: string }
  | { kind: 'todo'; lineIndex: number; checked: boolean; text: string; key: string }
  | { kind: 'ul'; text: string; key: string }
  | { kind: 'ol'; num: string; text: string; key: string }
  | { kind: 'images'; images: InboxImageAsset[]; key: string }
  | { kind: 'paragraph'; lines: string[]; key: string };

const STANDALONE_IMG_RE = /^!\[([^\]]*)\]\((mote-blob:\/\/([a-f0-9]+)|https?:\/\/[^\s)]+)\)$/;

function resolveImageLine(line: string, blobUrl: (sha: string) => string): InboxImageAsset | null {
  const m = line.trim().match(STANDALONE_IMG_RE);
  if (!m) return null;
  const alt = m[1] || 'attachment';
  const rawUrl = m[2];
  const blobSha = m[3];
  const src = blobSha ? blobUrl(blobSha) : rawUrl;
  return { src, alt };
}

function stripInlineSyntaxForAria(text: string): string {
  return text
    .replace(/\[\[([^\]|]+)\|([^\]]+)\]\]/g, '$2')
    .replace(/\[\[([^\]]+)\]\]/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/~~([^~]+)~~/g, '$1')
    .replace(/==([^=]+)==/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .trim();
}

function parseMarkdownBlocks(raw: string, blobUrl: (sha: string) => string): { blocks: BlockNode[]; allImages: InboxImageAsset[] } {
  const lines = raw.replace(/\r\n/g, '\n').split('\n');
  const blocks: BlockNode[] = [];
  const allImages: InboxImageAsset[] = [];

  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();

    if (!trimmed) {
      i++;
      continue;
    }

    // Fenced code block
    const fenceMatch = trimmed.match(/^```([A-Za-z0-9_+-]*)\s*$/);
    if (fenceMatch) {
      const startIdx = i;
      const lang = fenceMatch[1] || '';
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith('```')) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++; // consume closing ```
      blocks.push({ kind: 'code', lang, code: codeLines.join('\n'), key: `code-${startIdx}` });
      continue;
    }

    // Consecutive standalone image lines (allow single blank lines between adjacent images)
    const firstImg = resolveImageLine(trimmed, blobUrl);
    if (firstImg) {
      const startIdx = i;
      const imgs: InboxImageAsset[] = [firstImg];
      allImages.push(firstImg);
      i++;
      while (i < lines.length) {
        const cur = lines[i].trim();
        if (!cur) {
          // Peek ahead for another consecutive image
          if (i + 1 < lines.length && resolveImageLine(lines[i + 1].trim(), blobUrl)) {
            i++;
            continue;
          }
          break;
        }
        const nextImg = resolveImageLine(cur, blobUrl);
        if (!nextImg) break;
        imgs.push(nextImg);
        allImages.push(nextImg);
        i++;
      }
      blocks.push({ kind: 'images', images: imgs, key: `imgs-${startIdx}` });
      continue;
    }

    // Horizontal rule
    if (/^(?:---+|\*\*\*+|___+)$/.test(trimmed)) {
      blocks.push({ kind: 'hr', key: `hr-${i}` });
      i++;
      continue;
    }

    // Headings (# to ####)
    const headingMatch = trimmed.match(/^(#{1,4})\s+(.+)$/);
    if (headingMatch) {
      blocks.push({
        kind: 'heading',
        level: headingMatch[1].length,
        text: headingMatch[2],
        key: `h-${i}`,
      });
      i++;
      continue;
    }

    // Blockquote
    if (/^\s*>\s?/.test(line)) {
      const startIdx = i;
      const qLines: string[] = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        qLines.push(lines[i].replace(/^\s*>\s?/, ''));
        i++;
      }
      blocks.push({ kind: 'quote', lines: qLines, key: `q-${startIdx}` });
      continue;
    }

    // Interactive task list item (preserves exact 0-based lineIndex!)
    const todoMatch = line.match(/^\s*[-*]\s+\[([ xX])\]\s+(.*)$/);
    if (todoMatch) {
      blocks.push({
        kind: 'todo',
        lineIndex: i,
        checked: todoMatch[1].toLowerCase() === 'x',
        text: todoMatch[2],
        key: `todo-${i}`,
      });
      i++;
      continue;
    }

    // Unordered list item
    const ulMatch = line.match(/^\s*[-*]\s+(.+)$/);
    if (ulMatch) {
      blocks.push({ kind: 'ul', text: ulMatch[1], key: `ul-${i}` });
      i++;
      continue;
    }

    // Ordered list item
    const olMatch = line.match(/^\s*(\d+)\.\s+(.+)$/);
    if (olMatch) {
      blocks.push({ kind: 'ol', num: olMatch[1], text: olMatch[2], key: `ol-${i}` });
      i++;
      continue;
    }

    // Standard paragraph (coalesce adjacent plain lines)
    const startIdx = i;
    const pLines: string[] = [line];
    i++;
    while (i < lines.length) {
      const peek = lines[i];
      const pt = peek.trim();
      if (
        !pt ||
        pt.startsWith('```') ||
        Boolean(resolveImageLine(pt, blobUrl)) ||
        /^(?:---+|\*\*\*+|___+)$/.test(pt) ||
        /^#{1,4}\s+/.test(pt) ||
        /^\s*>\s?/.test(peek) ||
        /^\s*[-*]\s+\[[ xX]\]\s+/.test(peek) ||
        /^\s*[-*]\s+/.test(peek) ||
        /^\s*\d+\.\s+/.test(peek)
      ) {
        break;
      }
      pLines.push(peek);
      i++;
    }
    blocks.push({ kind: 'paragraph', lines: pLines, key: `p-${startIdx}` });
  }

  return { blocks, allImages };
}

const INLINE_TOKEN_RE =
  /(`[^`\n]+`|\[\[[^\]\n]+\]\]|\[[^\]\n]+\]\(https?:\/\/[^\s)]+\)|https?:\/\/[^\s<>()]+|\*\*[^*\n]+\*\*|~~[^~\n]+~~|==[^=\n]+==|\*[^*\n]+\*|(?:^|[\s(])#[A-Za-z0-9_\u4e00-\u9fa5/-]+)/g;

function renderInline(
  text: string,
  opts: { onTagClick?: (tag: string) => void; onWikiLinkClick?: (target: string) => void },
): React.ReactNode {
  const nodes: React.ReactNode[] = [];
  let lastIndex = 0;
  let k = 0;

  INLINE_TOKEN_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = INLINE_TOKEN_RE.exec(text)) !== null) {
    const token = match[0];
    const start = match.index;
    if (start > lastIndex) {
      nodes.push(text.slice(lastIndex, start));
    }

    if (token.startsWith('`') && token.endsWith('`')) {
      nodes.push(
        <code
          key={k++}
          className="rounded-[5px] border border-[var(--mote-code-border)] bg-[var(--mote-code-bg)] px-1 py-[1px] font-mono text-[12px] text-[var(--mote-fg)]"
        >
          {token.slice(1, -1)}
        </code>,
      );
    } else if (token.startsWith('[[') && token.endsWith(']]')) {
      const inner = token.slice(2, -2);
      const [rawTarget, rawAlias] = inner.split('|');
      const target = (rawTarget || '').trim();
      const label = (rawAlias || rawTarget || '').trim();
      nodes.push(
        <button
          key={k++}
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            opts.onWikiLinkClick?.(target);
          }}
          className="mx-0.5 inline-flex items-center gap-0.5 rounded-[6px] bg-[var(--mote-accent-soft)] px-1.5 py-[0.5px] text-[12.5px] font-medium text-[var(--mote-accent)] hover:underline cursor-pointer"
        >
          <FileText className="h-3 w-3 shrink-0 opacity-75" />
          <span>{label}</span>
        </button>,
      );
    } else if (token.startsWith('[') && token.includes('](') && token.endsWith(')')) {
      const splitIdx = token.indexOf('](');
      const label = token.slice(1, splitIdx);
      const href = token.slice(splitIdx + 2, -1);
      nodes.push(
        <a
          key={k++}
          href={href}
          target="_blank"
          rel="noopener noreferrer"
          onClick={(e) => e.stopPropagation()}
          className="text-[var(--mote-accent)] underline decoration-[var(--mote-accent)]/40 underline-offset-2 hover:decoration-[var(--mote-accent)]"
        >
          {label}
        </a>,
      );
    } else if (token.startsWith('http://') || token.startsWith('https://')) {
      const cleanHref = token.replace(/[.,;:!?]+$/, '');
      const trailing = token.slice(cleanHref.length);
      nodes.push(
        <React.Fragment key={k++}>
          <a
            href={cleanHref}
            target="_blank"
            rel="noopener noreferrer"
            onClick={(e) => e.stopPropagation()}
            className="break-all text-[var(--mote-accent)] underline decoration-[var(--mote-accent)]/40 underline-offset-2 hover:decoration-[var(--mote-accent)]"
          >
            {cleanHref}
          </a>
          {trailing}
        </React.Fragment>,
      );
    } else if (token.startsWith('**') && token.endsWith('**')) {
      nodes.push(
        <strong key={k++} className="font-semibold text-[var(--mote-fg)]">
          {token.slice(2, -2)}
        </strong>,
      );
    } else if (token.startsWith('~~') && token.endsWith('~~')) {
      nodes.push(
        <del key={k++} className="opacity-60">
          {token.slice(2, -2)}
        </del>,
      );
    } else if (token.startsWith('==') && token.endsWith('==')) {
      nodes.push(
        <mark key={k++} className="rounded-[4px] bg-[var(--mote-comment-fill)] px-1 text-[var(--mote-fg)]">
          {token.slice(2, -2)}
        </mark>,
      );
    } else if (token.startsWith('*') && token.endsWith('*')) {
      nodes.push(
        <em key={k++} className="italic">
          {token.slice(1, -1)}
        </em>,
      );
    } else {
      const hashIdx = token.indexOf('#');
      const lead = token.slice(0, hashIdx);
      const tag = token.slice(hashIdx + 1);
      if (lead) nodes.push(lead);
      nodes.push(
        <button
          key={k++}
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            opts.onTagClick?.(tag);
          }}
          className={`inline-flex items-center rounded-full px-1.5 py-[0.5px] text-[11.5px] font-medium transition-opacity hover:opacity-85 cursor-pointer ${tagColorClass(tag)}`}
        >
          #{tag}
        </button>,
      );
    }

    lastIndex = start + token.length;
  }

  if (lastIndex < text.length) {
    nodes.push(text.slice(lastIndex));
  }
  return nodes;
}

function CodeBlock({ lang, code }: { lang: string; code: string }) {
  const [copied, setCopied] = useState(false);

  const handleCopy = (e: React.MouseEvent) => {
    e.stopPropagation();
    void navigator.clipboard?.writeText(code).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    });
  };

  return (
    <div
      onClick={(e) => e.stopPropagation()}
      className="group/code relative my-1.5 overflow-hidden rounded-[11px] border border-[var(--mote-code-border)] bg-[var(--mote-code-bg)]"
    >
      <div className="flex items-center justify-between border-b border-[var(--mote-code-border)]/70 px-2.5 py-1 text-[10.5px] text-[var(--mote-muted)]">
        <span className="font-mono uppercase tracking-wider">{lang || 'code'}</span>
        <button
          type="button"
          aria-label="Copy code"
          onClick={handleCopy}
          className="inline-flex items-center gap-1 rounded-[6px] px-1.5 py-0.5 text-[10.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          {copied ? <Check className="h-3 w-3 text-emerald-500" /> : <Copy className="h-3 w-3" />}
          <span>{copied ? 'Copied' : 'Copy'}</span>
        </button>
      </div>
      <pre className="overflow-x-auto px-3 py-2 font-mono text-[12px] leading-[1.55] text-[var(--mote-fg)]">
        <code>{code}</code>
      </pre>
    </div>
  );
}

export function InboxMarkdown({
  markdown,
  blobUrl,
  onToggleTodo,
  onTagClick,
  onWikiLinkClick,
  onImageClick,
  collapsible = true,
}: InboxMarkdownProps) {
  const [expanded, setExpanded] = useState(false);

  const trimmed = markdown.trim();
  const { blocks, allImages } = useMemo(() => parseMarkdownBlocks(trimmed, blobUrl), [blobUrl, trimmed]);

  const isLong = useMemo(() => {
    if (!collapsible) return false;
    const lineCount = trimmed.split('\n').length;
    return lineCount > 10 || trimmed.length > 440 || blocks.length > 8;
  }, [blocks.length, collapsible, trimmed]);

  if (!trimmed) return null;

  let runningImageIndex = 0;

  return (
    <div className="space-y-1">
      <div
        data-testid="inbox-markdown-body"
        data-collapsed={isLong && !expanded ? 'true' : undefined}
        style={
          isLong && !expanded
            ? {
                WebkitMaskImage: 'linear-gradient(to bottom, black 70%, transparent 100%)',
                maskImage: 'linear-gradient(to bottom, black 70%, transparent 100%)',
              }
            : undefined
        }
        className={`space-y-1.5 text-[13.5px] leading-[1.62] text-[var(--mote-fg)]/88 ${
          isLong && !expanded ? 'max-h-[210px] overflow-hidden' : ''
        }`}
      >
        {blocks.map((block) => {
          switch (block.kind) {
            case 'heading': {
              const cls =
                block.level === 1
                  ? 'text-[15px] font-semibold leading-snug text-[var(--mote-fg)]'
                  : block.level === 2
                    ? 'text-[14px] font-semibold leading-snug text-[var(--mote-fg)]'
                    : 'text-[13.5px] font-semibold leading-snug text-[var(--mote-fg)]/95';
              return (
                <div key={block.key} className={cls}>
                  {renderInline(block.text, { onTagClick, onWikiLinkClick })}
                </div>
              );
            }
            case 'code':
              return <CodeBlock key={block.key} lang={block.lang} code={block.code} />;
            case 'quote':
              return (
                <blockquote
                  key={block.key}
                  className="my-1 border-l-2 border-[var(--mote-accent)]/45 pl-3 text-[13px] text-[var(--mote-muted)]"
                >
                  {block.lines.map((ln, idx) => (
                    <p key={idx} className="break-words">
                      {renderInline(ln, { onTagClick, onWikiLinkClick })}
                    </p>
                  ))}
                </blockquote>
              );
            case 'hr':
              return <hr key={block.key} className="my-2 border-0 border-t border-[var(--mote-border)]" />;
            case 'todo': {
              const ariaLabel = stripInlineSyntaxForAria(block.text) || block.text;
              return (
                <div
                  key={block.key}
                  onClick={(e) => e.stopPropagation()}
                  className="flex items-start gap-2 py-0.5"
                >
                  <Checkbox
                    checked={block.checked}
                    onChange={(e) => onToggleTodo(block.lineIndex, e.target.checked)}
                    aria-label={ariaLabel}
                    className="mt-[3px]"
                  />
                  <span className={`min-w-0 break-words ${block.checked ? 'line-through opacity-55' : ''}`}>
                    {renderInline(block.text, { onTagClick, onWikiLinkClick })}
                  </span>
                </div>
              );
            }
            case 'ul':
              return (
                <div key={block.key} className="flex items-start gap-2 pl-1">
                  <span className="mt-[9px] h-[4.5px] w-[4.5px] shrink-0 rounded-full bg-[var(--mote-muted)]/70" />
                  <span className="min-w-0 break-words">
                    {renderInline(block.text, { onTagClick, onWikiLinkClick })}
                  </span>
                </div>
              );
            case 'ol':
              return (
                <div key={block.key} className="flex items-start gap-2 pl-0.5">
                  <span className="shrink-0 tabular-nums text-[12px] font-medium text-[var(--mote-muted)]">
                    {block.num}.
                  </span>
                  <span className="min-w-0 break-words">
                    {renderInline(block.text, { onTagClick, onWikiLinkClick })}
                  </span>
                </div>
              );
            case 'images': {
              const baseOffset = runningImageIndex;
              runningImageIndex += block.images.length;
              if (block.images.length === 1) {
                const img = block.images[0];
                return (
                  <div key={block.key} className="pt-1">
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        onImageClick?.(allImages, baseOffset);
                      }}
                      className="block overflow-hidden rounded-[12px] border border-[var(--mote-border)] transition-transform hover:scale-[1.005] cursor-zoom-in"
                    >
                      <img
                        src={img.src}
                        alt={img.alt}
                        loading="lazy"
                        className="max-h-[220px] w-auto max-w-full object-cover"
                      />
                    </button>
                  </div>
                );
              }
              const visible = block.images.slice(0, 6);
              const extraCount = block.images.length - visible.length;
              const gridCols =
                visible.length === 2 ? 'grid-cols-2' : 'grid-cols-3 max-sm:grid-cols-2';
              return (
                <div
                  key={block.key}
                  data-testid="inbox-image-grid"
                  className={`grid gap-1.5 pt-1 ${gridCols}`}
                >
                  {visible.map((img, idx) => {
                    const isOverflowTile = extraCount > 0 && idx === visible.length - 1;
                    return (
                      <button
                        key={`${block.key}-${idx}`}
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          onImageClick?.(allImages, baseOffset + idx);
                        }}
                        className={`relative overflow-hidden rounded-[10px] border border-[var(--mote-border)] cursor-zoom-in ${
                          visible.length === 2 ? 'aspect-[16/10]' : 'aspect-square'
                        }`}
                      >
                        <img
                          src={img.src}
                          alt={img.alt}
                          loading="lazy"
                          className="h-full w-full object-cover transition-transform duration-200 hover:scale-[1.03]"
                        />
                        {isOverflowTile && (
                          <div className="absolute inset-0 flex items-center justify-center bg-black/48 text-[14px] font-semibold text-white">
                            +{extraCount}
                          </div>
                        )}
                      </button>
                    );
                  })}
                </div>
              );
            }
            case 'paragraph':
              return (
                <p key={block.key} className="whitespace-pre-wrap break-words">
                  {block.lines.map((ln, idx) => (
                    <React.Fragment key={idx}>
                      {idx > 0 && <br />}
                      {renderInline(ln, { onTagClick, onWikiLinkClick })}
                    </React.Fragment>
                  ))}
                </p>
              );
          }
        })}
      </div>

      {isLong && (
        <button
          type="button"
          data-testid="inbox-expand-toggle"
          onClick={(e) => {
            e.stopPropagation();
            setExpanded((v) => !v);
          }}
          className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11.5px] font-medium text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          {expanded ? (
            <>
              <ChevronUp className="h-3 w-3" />
              <span>Show less</span>
            </>
          ) : (
            <>
              <ChevronDown className="h-3 w-3" />
              <span>Show more</span>
            </>
          )}
        </button>
      )}
    </div>
  );
}

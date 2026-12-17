import React, { useMemo, useState } from 'react';
import { Check, ChevronDown, ChevronUp, Copy, FileText } from 'lucide-react';
import { Checkbox } from '../../components/Checkbox';
import { tagColorClass } from '../../utils/format';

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

type BlockNode =
  | { kind: 'heading'; level: number; text: string; key: string }
  | { kind: 'code'; lang: string; code: string; key: string }
  | { kind: 'quote'; lines: string[]; key: string }
  | { kind: 'hr'; key: string }
  | { kind: 'todo'; lineIndex: number; checked: boolean; text: string; key: string }
  | { kind: 'ul'; text: string; key: string }
  | { kind: 'ol'; num: string; text: string; key: string }
  | { kind: 'images'; images: InboxImageAsset[]; offset: number; key: string }
  | { kind: 'paragraph'; lines: string[]; key: string };

const IMG_LINE_RE = /^!\[([^\]]*)\]\((mote-blob:\/\/([a-f0-9]+)|https?:\/\/[^\s)]+)\)$/;
const HR_RE = /^(?:---+|\*\*\*+|___+)$/;
const HEADING_CLS = ['', 'text-[15px] font-semibold leading-snug text-[var(--mote-fg)]', 'text-[14px] font-semibold leading-snug text-[var(--mote-fg)]', 'text-[13.5px] font-semibold leading-snug text-[var(--mote-fg)]/95'];
const INLINE_RE = /(`[^`\n]+`|\[\[[^\]\n]+\]\]|\[[^\]\n]+\]\(https?:\/\/[^\s)]+\)|https?:\/\/[^\s<>()]+|\*\*[^*\n]+\*\*|~~[^~\n]+~~|==[^=\n]+==|\*[^*\n]+\*|(?:^|[\s(])#[A-Za-z0-9_\u4e00-\u9fa5/-]+)/g;
const LINK_CLS = 'text-[var(--mote-accent)] underline decoration-[var(--mote-accent)]/40 underline-offset-2 hover:decoration-[var(--mote-accent)]';
const COLLAPSE_MASK: React.CSSProperties = { WebkitMaskImage: 'linear-gradient(to bottom, black 70%, transparent 100%)', maskImage: 'linear-gradient(to bottom, black 70%, transparent 100%)' };

const resolveImg = (line: string, blobUrl: (s: string) => string): InboxImageAsset | null => {
  const m = line.trim().match(IMG_LINE_RE);
  return m ? { src: m[3] ? blobUrl(m[3]) : m[2], alt: m[1] || 'attachment' } : null;
};

const isBoundary = (line: string, blobUrl: (s: string) => string) => {
  const t = line.trim();
  return !t || t.startsWith('```') || Boolean(resolveImg(t, blobUrl)) || HR_RE.test(t) || /^#{1,4}\s+/.test(t) || /^\s*(?:>\s?|[-*]\s+\[[ xX]\]\s+|[-*]\s+|\d+\.\s+)/.test(line);
};

const stripAria = (s: string) =>
  s.replace(/\[\[([^\]|]+)\|([^\]]+)\]\]/g, '$2').replace(/\[\[([^\]]+)\]\]/g, '$1').replace(/\[([^\]]+)\]\([^)]+\)/g, '$1').replace(/\*\*([^*]+)\*\*|~~([^~]+)~~|==([^=]+)==|`([^`]+)`/g, '$1$2$3$4').trim();

function parseBlocks(raw: string, blobUrl: (s: string) => string) {
  const lines = raw.replace(/\r\n/g, '\n').split('\n');
  const blocks: BlockNode[] = [];
  const allImages: InboxImageAsset[] = [];

  for (let i = 0; i < lines.length; ) {
    const line = lines[i], t = line.trim();
    if (!t) { i++; continue; }

    const fence = t.match(/^```([A-Za-z0-9_+-]*)\s*$/);
    if (fence) {
      const start = i++, codeLines: string[] = [];
      while (i < lines.length && !lines[i].trim().startsWith('```')) codeLines.push(lines[i++]);
      if (i < lines.length) i++;
      blocks.push({ kind: 'code', lang: fence[1] || '', code: codeLines.join('\n'), key: `c-${start}` });
      continue;
    }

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

    if (HR_RE.test(t)) { blocks.push({ kind: 'hr', key: `hr-${i++}` }); continue; }
    const h = t.match(/^(#{1,4})\s+(.+)$/);
    if (h) { blocks.push({ kind: 'heading', level: h[1].length, text: h[2], key: `h-${i++}` }); continue; }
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

    const start = i, pLines = [lines[i++]];
    while (i < lines.length && !isBoundary(lines[i], blobUrl)) pLines.push(lines[i++]);
    blocks.push({ kind: 'paragraph', lines: pLines, key: `p-${start}` });
  }
  return { blocks, allImages };
}

function renderInline(text: string, onTagClick?: (t: string) => void, onWikiLinkClick?: (t: string) => void): React.ReactNode {
  const nodes: React.ReactNode[] = [];
  let last = 0, k = 0;
  INLINE_RE.lastIndex = 0;
  for (let m: RegExpExecArray | null; (m = INLINE_RE.exec(text)) !== null; ) {
    const tok = m[0];
    if (m.index > last) nodes.push(text.slice(last, m.index));
    if (tok.startsWith('`')) nodes.push(<code key={k++} className="rounded-[5px] border border-[var(--mote-code-border)] bg-[var(--mote-code-bg)] px-1 py-[1px] font-mono text-[12px] text-[var(--mote-fg)]">{tok.slice(1, -1)}</code>);
    else if (tok.startsWith('[[')) {
      const [rawTarget, rawAlias] = tok.slice(2, -2).split('|');
      nodes.push(<button key={k++} type="button" onClick={(e) => { e.stopPropagation(); onWikiLinkClick?.((rawTarget || '').trim()); }} className="mx-0.5 inline-flex items-center gap-0.5 rounded-[6px] bg-[var(--mote-accent-soft)] px-1.5 py-[0.5px] text-[12.5px] font-medium text-[var(--mote-accent)] hover:underline cursor-pointer"><FileText className="h-3 w-3 shrink-0 opacity-75" /><span>{(rawAlias || rawTarget || '').trim()}</span></button>);
    } else if (tok.startsWith('[')) {
      const idx = tok.indexOf('](');
      nodes.push(<a key={k++} href={tok.slice(idx + 2, -1)} target="_blank" rel="noopener noreferrer" onClick={(e) => e.stopPropagation()} className={LINK_CLS}>{tok.slice(1, idx)}</a>);
    } else if (tok.startsWith('http://') || tok.startsWith('https://')) {
      const href = tok.replace(/[.,;:!?]+$/, '');
      nodes.push(<React.Fragment key={k++}><a href={href} target="_blank" rel="noopener noreferrer" onClick={(e) => e.stopPropagation()} className={`break-all ${LINK_CLS}`}>{href}</a>{tok.slice(href.length)}</React.Fragment>);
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
          if (b.kind === 'hr') return <hr key={b.key} className="my-2 border-0 border-t border-[var(--mote-border)]" />;
          if (b.kind === 'quote') return <blockquote key={b.key} className="my-1 border-l-2 border-[var(--mote-accent)]/45 pl-3 text-[13px] text-[var(--mote-muted)]">{b.lines.map((ln, idx) => <p key={idx} className="break-words">{inline(ln)}</p>)}</blockquote>;
          if (b.kind === 'todo') return <div key={b.key} onClick={(e) => e.stopPropagation()} className="flex items-start gap-2 py-0.5"><Checkbox checked={b.checked} onChange={(e) => onToggleTodo(b.lineIndex, e.target.checked)} aria-label={stripAria(b.text) || b.text} className="mt-[3px]" /><span className={`min-w-0 break-words ${b.checked ? 'line-through opacity-55' : ''}`}>{inline(b.text)}</span></div>;
          if (b.kind === 'ul') return <div key={b.key} className="flex items-start gap-2 pl-1"><span className="mt-[9px] h-[4.5px] w-[4.5px] shrink-0 rounded-full bg-[var(--mote-muted)]/70" /><span className="min-w-0 break-words">{inline(b.text)}</span></div>;
          if (b.kind === 'ol') return <div key={b.key} className="flex items-start gap-2 pl-0.5"><span className="shrink-0 tabular-nums text-[12px] font-medium text-[var(--mote-muted)]">{b.num}.</span><span className="min-w-0 break-words">{inline(b.text)}</span></div>;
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

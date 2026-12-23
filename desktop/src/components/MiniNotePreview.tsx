import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Check, Code2, FileText, GitBranch, Image as ImageIcon, Layers, Paperclip, Shapes } from 'lucide-react';
import { BLOB_URLS_UPDATED_EVENT, type MoteApiClient } from '../api/client';
import { useRenderedLatex } from '../utils/katex';
import type { NotePreview, PreviewBlock, PreviewInlineSeg } from '../types/mote';
import {
  clearNotePreviewCache,
  ensureNotePreviewsHydrated,
  getNotePreviewCached,
  notePreviewCacheMap,
  notePreviewInFlightKeys,
  notePreviewListeners,
  notifyNotePreviewListeners,
  setNotePreviewCached,
} from '../state/viewWarmCaches';

export { clearNotePreviewCache };

export interface PreviewTarget {
  id: string;
  updated_at: number;
}

const BATCH_CHUNK_SIZE = 100;

/**
 * Batched LRU hook for structured note previews rendered inside Home cards
 * and Folder peeking front-sheets. Never bloats `/api/v1/workspace` and
 * automatically refreshes whenever a note's `updated_at` advances.
 */
export function useNotePreviews(
  api: MoteApiClient,
  targets: PreviewTarget[],
  limit = 9,
): Record<string, NotePreview> {
  const [rev, setRev] = useState(0);
  const baseUrl = api.getBaseUrl();

  useEffect(() => {
    const cb = () => setRev((r) => r + 1);
    notePreviewListeners.add(cb);
    return () => {
      notePreviewListeners.delete(cb);
    };
  }, []);

  const targetSig = useMemo(() => {
    if (targets.length === 0) return '';
    return `${baseUrl}|${targets.map((t) => `${t.id}:${t.updated_at}`).join('|')}`;
  }, [baseUrl, targets]);

  useEffect(() => {
    if (targets.length === 0) return;
    ensureNotePreviewsHydrated();
    const missing: PreviewTarget[] = [];
    const seen = new Set<string>();
    for (const t of targets) {
      if (!t.id || seen.has(t.id)) continue;
      seen.add(t.id);
      const key = `${baseUrl}#${t.id}`;
      const cached = notePreviewCacheMap.get(key);
      if (cached && cached.updated_at >= t.updated_at) continue;
      const flightKey = `${key}:${t.updated_at}`;
      if (notePreviewInFlightKeys.has(flightKey)) continue;
      missing.push(t);
    }
    if (missing.length === 0) return;

    let cancelled = false;
    const chunks: PreviewTarget[][] = [];
    for (let i = 0; i < missing.length; i += BATCH_CHUNK_SIZE) {
      chunks.push(missing.slice(i, i + BATCH_CHUNK_SIZE));
    }

    for (const chunk of chunks) {
      const flightKeys = chunk.map((t) => `${baseUrl}#${t.id}:${t.updated_at}`);
      for (const fk of flightKeys) notePreviewInFlightKeys.add(fk);

      void api
        .getNotePreviews(
          chunk.map((t) => t.id),
          limit,
        )
        .then((res) => {
          const map = res?.previews || {};
          let changed = false;
          for (const t of chunk) {
            const key = `${baseUrl}#${t.id}`;
            const p = map[t.id];
            if (p) {
              setNotePreviewCached(key, {
                updated_at: Math.max(p.updated_at || 0, t.updated_at),
                cover_blob_hash: p.cover_blob_hash || '',
                blocks: Array.isArray(p.blocks) ? p.blocks : [],
              });
              changed = true;
            } else if (!notePreviewCacheMap.has(key)) {
              // Cache empty result for missing/empty notes to avoid retry loops.
              setNotePreviewCached(key, { updated_at: t.updated_at, blocks: [] });
              changed = true;
            }
          }
          if (changed && !cancelled) notifyNotePreviewListeners();
        })
        .catch(() => {
          // Graceful fallback to plain excerpt if sidecar is restarting.
        })
        .finally(() => {
          for (const fk of flightKeys) notePreviewInFlightKeys.delete(fk);
        });
    }

    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, targetSig, limit]);

  return useMemo(() => {
    void rev;
    const out: Record<string, NotePreview> = {};
    for (const t of targets) {
      if (!t.id) continue;
      const hit = getNotePreviewCached(`${baseUrl}#${t.id}`);
      if (hit) out[t.id] = hit;
    }
    return out;
  }, [baseUrl, targets, rev]);
}

/* -------------------------------------------------------------------------- */
/* Color helpers matching Mote editor & original MyGo preview palette         */
/* -------------------------------------------------------------------------- */

const NAMED_TEXT_COLORS: Record<string, string> = {
  red: '#dc2626',
  rose: '#e11d48',
  orange: '#ea580c',
  amber: '#d97706',
  yellow: '#ca8a04',
  green: '#16a34a',
  emerald: '#059669',
  teal: '#0d9488',
  cyan: '#0891b2',
  blue: '#2563eb',
  indigo: '#4f46e5',
  purple: '#9333ea',
  violet: '#7c3aed',
  pink: '#db2777',
  gray: '#6b7280',
  slate: '#64748b',
};

const NAMED_HIGHLIGHT_BG: Record<string, string> = {
  yellow: 'rgba(250, 204, 21, 0.28)',
  amber: 'rgba(245, 158, 11, 0.24)',
  green: 'rgba(34, 197, 94, 0.22)',
  emerald: 'rgba(16, 185, 129, 0.22)',
  blue: 'rgba(59, 130, 246, 0.20)',
  purple: 'rgba(168, 85, 247, 0.20)',
  pink: 'rgba(236, 72, 153, 0.20)',
  rose: 'rgba(244, 63, 94, 0.20)',
  red: 'rgba(239, 68, 68, 0.20)',
  orange: 'rgba(249, 115, 22, 0.22)',
  gray: 'rgba(148, 163, 184, 0.24)',
  slate: 'rgba(148, 163, 184, 0.24)',
};

function resolveInlineTextColor(raw?: string): string | undefined {
  if (!raw) return undefined;
  const trimmed = raw.trim().toLowerCase();
  if (!trimmed) return undefined;
  if (trimmed.startsWith('#') || trimmed.startsWith('rgb')) return raw.trim();
  const stripped = trimmed.replace(/^(light|dark)-/, '');
  return NAMED_TEXT_COLORS[stripped];
}

function resolveInlineHighlightBg(raw?: string): string | undefined {
  if (!raw) return undefined;
  const trimmed = raw.trim().toLowerCase();
  if (!trimmed) return undefined;
  if (trimmed.startsWith('rgba(') || trimmed.startsWith('hsla(')) return raw.trim();
  if (trimmed.startsWith('#')) return `${raw.trim()}38`;
  const stripped = trimmed.replace(/^(light|dark)-/, '');
  return NAMED_HIGHLIGHT_BG[stripped] || 'rgba(250, 204, 21, 0.26)';
}

interface CalloutTone {
  card: string;
  bar: string;
}

function calloutToneForVariant(variant?: string): CalloutTone {
  switch ((variant || '').toLowerCase().trim()) {
    case 'tip':
    case 'success':
    case 'green':
    case 'emerald':
      return {
        card: 'border-emerald-500/25 bg-emerald-500/[0.08] dark:bg-emerald-500/[0.12]',
        bar: 'bg-emerald-500',
      };
    case 'warn':
    case 'warning':
    case 'amber':
    case 'yellow':
      return {
        card: 'border-amber-500/25 bg-amber-500/[0.09] dark:bg-amber-500/[0.13]',
        bar: 'bg-amber-500',
      };
    case 'danger':
    case 'error':
    case 'rose':
    case 'red':
      return {
        card: 'border-rose-500/25 bg-rose-500/[0.08] dark:bg-rose-500/[0.12]',
        bar: 'bg-rose-500',
      };
    case 'purple':
    case 'violet':
      return {
        card: 'border-purple-500/25 bg-purple-500/[0.08] dark:bg-purple-500/[0.12]',
        bar: 'bg-purple-500',
      };
    case 'note':
    case 'slate':
    case 'gray':
      return {
        card: 'border-[var(--mote-border)] bg-[var(--mote-surface-subtle)]',
        bar: 'bg-[var(--mote-muted)]',
      };
    case 'info':
    case 'blue':
    default:
      return {
        card: 'border-blue-500/25 bg-blue-500/[0.08] dark:bg-blue-500/[0.12]',
        bar: 'bg-blue-500',
      };
  }
}

/* -------------------------------------------------------------------------- */
/* Miniature Inline Math & Display Math (lazy KaTeX with instant fallback)    */
/* -------------------------------------------------------------------------- */

function MiniInlineMath({ latex }: { latex: string }) {
  const { html, err } = useRenderedLatex(latex, false);
  if (html && !err) {
    return (
      <span
        className="mx-[1px] inline-block align-baseline text-[var(--mote-fg)]/90 [&_.katex]:text-[1.02em] [&_.katex]:leading-none"
        dangerouslySetInnerHTML={{ __html: html }}
      />
    );
  }
  return (
    <span className="mx-[1px] rounded-[2px] bg-[var(--mote-surface-subtle)] px-[2px] font-serif italic text-[var(--mote-fg)]/85">
      {latex}
    </span>
  );
}

function MiniMathBlock({ latex, compact }: { latex: string; compact: boolean }) {
  const { html, err } = useRenderedLatex(latex, true);
  return (
    <div
      className={`w-full shrink-0 overflow-hidden rounded-[4px] bg-[var(--mote-surface-subtle)] text-center text-[var(--mote-fg)]/90 ${
        compact ? 'px-[5px] py-[2.5px] text-[8px]' : 'px-[8px] py-[4px] text-[9.5px]'
      }`}
    >
      {html && !err ? (
        <div
          className="overflow-hidden [&_.katex-display]:my-0 [&_.katex]:text-[0.95em] [&_.katex]:leading-tight"
          dangerouslySetInnerHTML={{ __html: html }}
        />
      ) : (
        <div className="truncate font-serif italic">{latex}</div>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Miniature Rich Inline Text Renderer                                        */
/* -------------------------------------------------------------------------- */

function MiniInlineRuns({
  text,
  inlines,
  compact,
  strikethroughAll = false,
}: {
  text?: string;
  inlines?: PreviewInlineSeg[];
  compact: boolean;
  strikethroughAll?: boolean;
}) {
  if (!inlines || inlines.length === 0) {
    return <>{text || ''}</>;
  }

  return (
    <>
      {inlines.map((seg, idx) => {
        if (seg.is_math) {
          return <MiniInlineMath key={idx} latex={seg.text} />;
        }
        if (!seg.text) return null;

        const classes: string[] = [];
        if (seg.bold) {
          classes.push('font-semibold');
          if (!seg.text_color && !seg.link && !seg.note_link && !seg.code) {
            classes.push('text-[var(--mote-fg)]/90');
          }
        }
        if (seg.italic) classes.push('italic');
        if (seg.strike || strikethroughAll) classes.push('line-through');
        if (seg.underline && !seg.link) classes.push('underline');

        if (seg.code) {
          classes.push(
            'rounded-[2.5px] bg-black/[0.055] px-[2.5px] py-[0.5px] font-mono text-[var(--mote-fg)]/85 dark:bg-white/[0.09]',
            compact ? 'text-[7.5px]' : 'text-[8.5px]',
          );
        }
        if (seg.link) {
          classes.push('text-[var(--mote-accent)] underline decoration-[var(--mote-accent)]/50');
        }
        if (seg.note_link) {
          classes.push(
            'rounded-[2.5px] bg-[var(--mote-accent)]/10 px-[2.5px] py-[0.5px] font-medium text-[var(--mote-accent)]',
          );
        }

        const style: React.CSSProperties = {};
        const col = resolveInlineTextColor(seg.text_color);
        if (col) style.color = col;
        const bg = resolveInlineHighlightBg(seg.highlight_bg);
        if (bg) {
          style.backgroundColor = bg;
          classes.push('rounded-[2px] px-[1.5px]');
        }

        if (classes.length === 0 && !col && !bg) {
          return <React.Fragment key={idx}>{seg.text}</React.Fragment>;
        }
        return (
          <span key={idx} className={classes.join(' ')} style={style}>
            {seg.text}
          </span>
        );
      })}
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Miniature Gridded Table Renderer                                           */
/* -------------------------------------------------------------------------- */

function MiniTable({
  cells,
  rowsCount,
  colsCount,
  compact,
}: {
  cells?: string[][];
  rowsCount?: number;
  colsCount?: number;
  compact: boolean;
}) {
  const maxRows = compact ? 2 : 3;
  const rows = Math.min(maxRows, Math.max(rowsCount || cells?.length || 2, 2));
  const cols = Math.min(3, Math.max(colsCount || cells?.[0]?.length || 2, 2));
  const displayRows: string[][] = [];
  for (let r = 0; r < rows; r++) {
    const row: string[] = [];
    for (let c = 0; c < cols; c++) {
      row.push((cells?.[r]?.[c] || '').trim());
    }
    displayRows.push(row);
  }

  return (
    <div className="w-full shrink-0 overflow-hidden rounded-[4px] border border-[var(--mote-border)] bg-[var(--mote-card)]/40">
      <table className="w-full table-fixed border-collapse">
        <tbody>
          {displayRows.map((row, ri) => (
            <tr
              key={ri}
              className={
                ri === 0
                  ? 'bg-[var(--mote-surface-subtle)] font-medium text-[var(--mote-fg)]/90'
                  : 'border-t border-[var(--mote-border)] text-[var(--mote-muted)]'
              }
            >
              {row.map((val, ci) => (
                <td
                  key={ci}
                  className={`truncate ${ci > 0 ? 'border-l border-[var(--mote-border)]' : ''} ${
                    compact ? 'px-[3px] py-[1px] text-[6.8px] leading-[9.5px]' : 'px-[4px] py-[1.5px] text-[7.5px] leading-[10.5px]'
                  }`}
                >
                  {val || '\u00A0'}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Miniature Live Sandboxed HTML Block Visual Preview                         */
/* -------------------------------------------------------------------------- */

const MINI_HTML_VIRTUAL_WIDTH = 480;
const MINI_HTML_MAX_STATE_BYTES = 16 * 1024;
const MINI_HTML_STATIC_CSP =
  "default-src 'none'; script-src 'none'; style-src 'unsafe-inline' https: data:; img-src mote-asset: http://127.0.0.1:* http://localhost:* https: data: blob:; font-src https: data:; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none';";
const MINI_HTML_SCRIPT_CSP =
  "default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' https: data: blob:; style-src 'unsafe-inline' https: data:; img-src mote-asset: http://127.0.0.1:* http://localhost:* https: data: blob:; font-src https: data:; worker-src blob:; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none';";

function previewThemeVarsCss(dark: boolean): string {
  return dark
    ? `--mote-bg:#14171f;--mote-page-bg:#14171f;--mote-surface:#1c202a;--mote-card:#202531;--mote-fg:#f1f5f9;--mote-text:#f1f5f9;--mote-muted:#94a3b8;--mote-border:rgba(255,255,255,0.1);--mote-accent:#3b9cff;--mote-link:#3b9cff;--mote-accent-soft:rgba(59,156,255,0.16);--mote-font-sans:-apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC",sans-serif;--mote-font-mono:"SF Mono",Menlo,Monaco,Consolas,monospace;color-scheme:dark;`
    : `--mote-bg:#ffffff;--mote-page-bg:#ffffff;--mote-surface:#f8fafc;--mote-card:#ffffff;--mote-fg:#0f172a;--mote-text:#0f172a;--mote-muted:#64748b;--mote-border:rgba(15,23,42,0.1);--mote-accent:#007aff;--mote-link:#007aff;--mote-accent-soft:rgba(0,122,255,0.12);--mote-font-sans:-apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC",sans-serif;--mote-font-mono:"SF Mono",Menlo,Monaco,Consolas,monospace;color-scheme:light;`;
}

function estimateSvgVirtualHeight(rawHTML: string, virtualWidth: number): number | null {
  const m = /<svg\b[^>]*\bviewBox=["']\s*[-+]?[\d.]+\s+[-+]?[\d.]+\s+([\d.]+)\s+([\d.]+)\s*["']/i.exec(rawHTML);
  if (!m) return null;
  const vbW = Number(m[1]);
  const vbH = Number(m[2]);
  if (!Number.isFinite(vbW) || !Number.isFinite(vbH) || vbW <= 0 || vbH <= 0) return null;
  return Math.max(80, Math.min(480, Math.round((virtualWidth * vbH) / vbW)));
}

function buildMiniHtmlSrcDoc(
  rawHTML: string,
  stateJson: string | undefined,
  dark: boolean,
  needsScripts: boolean,
  nonce: string,
  blobUrl: (sha256: string) => string,
): string {
  const vars = previewThemeVarsCss(dark);
  const csp = needsScripts ? MINI_HTML_SCRIPT_CSP : MINI_HTML_STATIC_CSP;

  const safeState = (() => {
    try {
      const s = stateJson?.trim() || '{}';
      if (s.length <= MINI_HTML_MAX_STATE_BYTES && JSON.parse(s) !== undefined) {
        return s.replace(/</g, '\\u003c').replace(/>/g, '\\u003e').replace(/&/g, '\\u0026');
      }
    } catch {
      // fall back
    }
    return '{}';
  })();

  const scriptShim = needsScripts
    ? `<script>(function(){
var NONCE=${JSON.stringify(nonce)};
var _state=${safeState};
var _dark=${dark ? 'true' : 'false'};
window.mote={
  getState:function(){return JSON.parse(JSON.stringify(_state));},
  setState:function(){return window.mote.getState();},
  navigate:function(){},
  queryCollection:function(){return Promise.resolve({records:[],rows:[],properties:[],views:[]});},
  onDataChange:function(){return function(){};},
  onThemeChange:function(){return function(){};},
  getTheme:function(){return _dark?'dark':'light';}
};
function report(){
  var b=document.body;
  var h=b?Math.max(b.scrollHeight,Math.ceil(b.getBoundingClientRect().height)):48;
  parent.postMessage({__moteMiniHtmlResize:true,nonce:NONCE,height:Math.min(Math.max(Math.ceil(h),48),1200)},'*');
}
document.addEventListener('DOMContentLoaded',report);
window.addEventListener('load',function(){report();setTimeout(report,150);});
})();</script>`
    : '';

  const injectedHead = `<meta charset="utf-8"/>
<meta http-equiv="Content-Security-Policy" content="${csp}"/>
<style id="__mote_mini_theme">
:root{${vars}}
html,body{margin:0;padding:0;height:auto!important;min-height:0!important;background:transparent;color:var(--mote-fg);font-family:var(--mote-font-sans);overflow:hidden!important;pointer-events:none!important;user-select:none!important;-webkit-user-select:none!important;}
*{box-sizing:border-box;}
img,svg,canvas{max-width:100%;}
a{color:var(--mote-link);}
</style>${scriptShim}`;

  const rewritten = rawHTML.replace(
    /(["'(])(?:(?:\.?\/)?assets\/|mote-asset:\/\/|(?:https?:\/\/[^"')\s/]+)?\/api\/v1\/blobs\/)([a-fA-F0-9]{64})(?:\.[a-zA-Z0-9]+)?(?=["')?#])/g,
    (_m, prefix: string, sha: string) => `${prefix}${blobUrl(sha)}`,
  );
  const trimmed = rewritten.trim();
  const themeName = dark ? 'dark' : 'light';

  if (/^<!doctype\s+html/i.test(trimmed) || /^<html[\s>]/i.test(trimmed)) {
    let out = rewritten.replace(/<html([^>]*)>/i, (_full, attrs: string) => {
      let nextAttrs = attrs;
      if (!/\bdata-theme=/i.test(nextAttrs)) {
        nextAttrs += ` data-theme="${themeName}"`;
      }
      if (dark) {
        if (/\bclass=["']([^"']*)["']/i.test(nextAttrs)) {
          nextAttrs = nextAttrs.replace(/\bclass=["']([^"']*)["']/i, (_cm, cls: string) =>
            /\bdark\b/.test(cls) ? `class="${cls}"` : `class="${cls} dark"`,
          );
        } else {
          nextAttrs += ' class="dark"';
        }
      }
      return `<html${nextAttrs}>`;
    });
    if (/<head[\s>]/i.test(out)) {
      return out.replace(/<head([^>]*)>/i, `<head$1>${injectedHead}`);
    }
    if (/<html([^>]*)>/i.test(out)) {
      return out.replace(/<html([^>]*)>/i, `<html$1><head>${injectedHead}</head>`);
    }
    return out;
  }

  return `<!doctype html><html class="${dark ? 'dark' : ''}" data-theme="${themeName}"><head>${injectedHead}</head><body>${rewritten}</body></html>`;
}

const MiniHtmlBlock = React.memo(function MiniHtmlBlock({
  html,
  htmlState,
  htmlHeight,
  label,
  compact,
  isSoleBlock,
  isHero,
  isDark,
  blobUrl,
}: {
  html: string;
  htmlState?: string;
  htmlHeight?: number;
  label: string;
  compact: boolean;
  isSoleBlock: boolean;
  isHero: boolean;
  isDark: boolean;
  blobUrl: (sha256: string) => string;
}) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const nonceRef = useRef(`mmh-${Math.random().toString(36).slice(2, 10)}`);
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === 'undefined');
  const [containerSize, setContainerSize] = useState<{ w: number; h: number }>({
    w: compact ? 148 : 196,
    h: compact ? 52 : 184,
  });
  const [measuredVirtualH, setMeasuredVirtualH] = useState<number | null>(null);

  const needsScripts = useMemo(() => /<script[\s>]/i.test(html), [html]);

  useEffect(() => {
    setMeasuredVirtualH(null);
  }, [html, htmlState]);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const updateSize = () => {
      const w = el.clientWidth;
      const h = el.clientHeight;
      if (w > 24) {
        setContainerSize((prev) =>
          prev.w === w && (h <= 24 || prev.h === h) ? prev : { w, h: h > 24 ? h : prev.h },
        );
      }
    };
    updateSize();

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(updateSize);
      ro.observe(el);
    }

    let io: IntersectionObserver | null = null;
    if (!visible && typeof IntersectionObserver !== 'undefined') {
      io = new IntersectionObserver(
        (entries) => {
          if (entries.some((e) => e.isIntersecting)) {
            setVisible(true);
            io?.disconnect();
          }
        },
        { rootMargin: '180px' },
      );
      io.observe(el);
    }

    return () => {
      ro?.disconnect();
      io?.disconnect();
    };
  }, [visible]);

  useEffect(() => {
    if (!needsScripts || !visible) return;
    const onMessage = (ev: MessageEvent) => {
      const d = ev.data as Record<string, unknown> | null;
      if (!d || d.__moteMiniHtmlResize !== true || d.nonce !== nonceRef.current) return;
      if (typeof d.height === 'number' && Number.isFinite(d.height) && d.height >= 40) {
        setMeasuredVirtualH(d.height);
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [needsScripts, visible]);

  const srcDoc = useMemo(() => {
    if (!visible) return '';
    return buildMiniHtmlSrcDoc(html, htmlState, isDark, needsScripts, nonceRef.current, blobUrl);
  }, [blobUrl, html, htmlState, isDark, needsScripts, visible]);

  const scale = Math.max(0.22, Math.min(0.65, containerSize.w / MINI_HTML_VIRTUAL_WIDTH));
  const estimatedVirtualH = useMemo(() => {
    if (measuredVirtualH !== null) return measuredVirtualH;
    const svgH = estimateSvgVirtualHeight(html, MINI_HTML_VIRTUAL_WIDTH);
    if (svgH !== null) {
      return Math.max(svgH, htmlHeight || 0);
    }
    return htmlHeight && htmlHeight > 0 ? htmlHeight : 180;
  }, [html, htmlHeight, measuredVirtualH]);

  const headroom = measuredVirtualH !== null ? 1.02 : 1.24;
  const minSlotH = compact ? 44 : isHero ? 88 : 50;
  const maxSlotH = compact ? 66 : isHero ? 176 : 116;
  const scaledNaturalH = Math.ceil(estimatedVirtualH * headroom * scale) + 8;
  const slotHeight = isSoleBlock ? containerSize.h : Math.max(minSlotH, Math.min(maxSlotH, scaledNaturalH));
  const isOverflowing = isSoleBlock
    ? measuredVirtualH !== null && measuredVirtualH * scale > containerSize.h + 6
    : scaledNaturalH > maxSlotH + 8;
  const iframeVirtualH = Math.max(Math.ceil(slotHeight / scale) + 24, estimatedVirtualH);

  return (
    <div
      ref={containerRef}
      data-mote-html-preview="true"
      aria-label={label}
      style={isSoleBlock ? undefined : { height: `${slotHeight}px` }}
      className={`pointer-events-none relative w-full select-none overflow-hidden rounded-[7px] ${
        isSoleBlock ? 'h-full min-h-[120px] flex-1' : 'shrink-0'
      }`}
    >
      {visible ? (
        <iframe
          title={label}
          tabIndex={-1}
          aria-hidden="true"
          sandbox={needsScripts ? 'allow-scripts' : ''}
          srcDoc={srcDoc}
          style={{
            width: `${MINI_HTML_VIRTUAL_WIDTH}px`,
            height: `${iframeVirtualH}px`,
            transform: `scale(${scale})`,
            transformOrigin: 'top left',
          }}
          className="pointer-events-none block border-0 bg-transparent"
        />
      ) : (
        <div className="h-full w-full rounded-[7px] bg-[var(--mote-surface-subtle)]/70" />
      )}
      {isOverflowing && (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-x-0 bottom-0 h-[14px]"
          style={{
            background: 'linear-gradient(to bottom, transparent, var(--mote-card))',
          }}
        />
      )}
    </div>
  );
});

/* -------------------------------------------------------------------------- */
/* Main Miniature Structured Note Preview Component                           */
/* -------------------------------------------------------------------------- */

export interface MiniNotePreviewProps {
  blocks: PreviewBlock[];
  maxBlocks?: number;
  compact?: boolean;
  isDark?: boolean;
  blobUrl: (sha256: string) => string;
}

function MiniPreviewImage({
  blobHash,
  blobUrl,
  compact,
}: {
  blobHash?: string;
  blobUrl: (sha256: string) => string;
  compact: boolean;
}) {
  const src = blobHash ? blobUrl(blobHash) : '';
  const [failedSrc, setFailedSrc] = useState('');
  const showImage = Boolean(src) && failedSrc !== src;
  if (!showImage) {
    const fallbackH = compact ? 'h-[28px]' : 'h-[44px]';
    return (
      <div
        className={`flex w-full shrink-0 items-center justify-center overflow-hidden rounded-[6px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] ${fallbackH}`}
      >
        <ImageIcon className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
      </div>
    );
  }
  const imgCls = compact
    ? 'block max-h-[56px] w-auto max-w-full rounded-[4px] border border-[var(--mote-border)] object-contain'
    : 'block max-h-[120px] w-auto max-w-full rounded-[6px] border border-[var(--mote-border)] object-contain';
  return (
    <div className="flex w-full shrink-0 justify-center">
      <img
        key={src}
        src={src}
        alt=""
        loading="lazy"
        onError={() => setFailedSrc(src)}
        className={imgCls}
      />
    </div>
  );
}

export const MiniNotePreview = React.memo(function MiniNotePreview({
  blocks,
  maxBlocks = 9,
  compact = false,
  isDark,
  blobUrl,
}: MiniNotePreviewProps) {
  const [blobUrlVersion, setBlobUrlVersion] = useState(0);
  const visible = blocks.slice(0, maxBlocks);
  const hasMediaBlocks = visible.some((b) => b.kind === 'image' || b.kind === 'html');

  useEffect(() => {
    if (!hasMediaBlocks || typeof window === 'undefined') return;
    const onUpdated = () => setBlobUrlVersion((v) => v + 1);
    window.addEventListener(BLOB_URLS_UPDATED_EVENT, onUpdated);
    return () => window.removeEventListener(BLOB_URLS_UPDATED_EVENT, onUpdated);
  }, [hasMediaBlocks]);

  void blobUrlVersion;
  const resolvedDark =
    typeof isDark === 'boolean'
      ? isDark
      : typeof document !== 'undefined' && document.documentElement.classList.contains('dark');
  const maxLiveHtml = compact ? 1 : 2;
  let liveHtmlRendered = 0;
  if (visible.length === 0) return null;

  const isSoleHtmlCard =
    !compact && visible.length === 1 && visible[0]?.kind === 'html' && Boolean(visible[0]?.html?.trim());

  return (
    <div className={`flex min-w-0 flex-col ${isSoleHtmlCard ? 'h-full' : ''} ${compact ? 'gap-[3px]' : 'gap-[4px]'}`}>
      {visible.map((b, i) => {
        switch (b.kind) {
          case 'heading': {
            const isSmallHeading = (b.level || 1) >= 3;
            const sizeCls = compact
              ? isSmallHeading
                ? 'text-[9px] leading-[12px]'
                : 'text-[9.5px] leading-[12.5px]'
              : isSmallHeading
                ? 'text-[10px] leading-[13.5px]'
                : 'text-[10.5px] leading-[14px]';
            return (
              <div
                key={i}
                className={`min-w-0 shrink-0 truncate font-semibold text-[var(--mote-fg)]/92 ${sizeCls}`}
              >
                <MiniInlineRuns text={b.text} inlines={b.inlines} compact={compact} />
              </div>
            );
          }

          case 'paragraph': {
            const sizeCls = compact
              ? 'text-[8.5px] leading-[12px] line-clamp-2'
              : 'text-[9.5px] leading-[14px] line-clamp-2';
            return (
              <p key={i} className={`m-0 min-w-0 shrink-0 break-words text-[var(--mote-muted)] ${sizeCls}`}>
                <MiniInlineRuns text={b.text} inlines={b.inlines} compact={compact} />
              </p>
            );
          }

          case 'bullet': {
            const sizeCls = compact ? 'text-[8px] leading-[11.2px]' : 'text-[9px] leading-[12.6px]';
            return (
              <div key={i} className="flex min-w-0 shrink-0 items-center gap-[5px]">
                <span className="h-[3px] w-[3px] shrink-0 rounded-full bg-[var(--mote-placeholder)]" />
                <div className={`min-w-0 flex-1 truncate text-[var(--mote-muted)] ${sizeCls}`}>
                  <MiniInlineRuns text={b.text} inlines={b.inlines} compact={compact} />
                </div>
              </div>
            );
          }

          case 'ordered': {
            const sizeCls = compact ? 'text-[8px] leading-[11.2px]' : 'text-[9px] leading-[12.6px]';
            return (
              <div key={i} className="flex min-w-0 shrink-0 items-center gap-[4px]">
                <span className={`shrink-0 tabular-nums text-[var(--mote-placeholder)] ${sizeCls}`}>
                  {b.variant || '1.'}
                </span>
                <div className={`min-w-0 flex-1 truncate text-[var(--mote-muted)] ${sizeCls}`}>
                  <MiniInlineRuns text={b.text} inlines={b.inlines} compact={compact} />
                </div>
              </div>
            );
          }

          case 'task': {
            const sizeCls = compact ? 'text-[8px] leading-[11.2px]' : 'text-[9px] leading-[12.6px]';
            return (
              <div key={i} className="flex min-w-0 shrink-0 items-center gap-[5px]">
                <span
                  className={`inline-flex h-[9px] w-[9px] shrink-0 items-center justify-center rounded-full ${
                    b.checked
                      ? 'bg-[var(--mote-accent)] text-white'
                      : 'border border-[var(--mote-border-strong)] bg-transparent'
                  }`}
                >
                  {b.checked && <Check className="h-[6px] w-[6px]" strokeWidth={3} />}
                </span>
                <div
                  className={`min-w-0 flex-1 truncate ${sizeCls} ${
                    b.checked ? 'text-[var(--mote-placeholder)] line-through' : 'text-[var(--mote-muted)]'
                  }`}
                >
                  <MiniInlineRuns text={b.text} inlines={b.inlines} compact={compact} strikethroughAll={!!b.checked} />
                </div>
              </div>
            );
          }

          case 'quote': {
            const sizeCls = compact ? 'text-[8px] leading-[11.2px]' : 'text-[9px] leading-[12.6px]';
            return (
              <div key={i} className="flex min-w-0 shrink-0 items-stretch gap-[5.5px] py-[0.5px]">
                <span className="w-[2px] shrink-0 rounded-full bg-[var(--mote-muted)]/45" />
                <div className={`min-w-0 flex-1 truncate text-[var(--mote-muted)] ${sizeCls}`}>
                  <MiniInlineRuns text={b.text} inlines={b.inlines} compact={compact} />
                </div>
              </div>
            );
          }

          case 'callout': {
            const tone = calloutToneForVariant(b.variant);
            const sizeCls = compact ? 'text-[8px] leading-[11px]' : 'text-[9px] leading-[12.2px]';
            return (
              <div
                key={i}
                className={`flex min-w-0 shrink-0 items-center gap-[5px] rounded-[5px] border px-[6px] py-[3.5px] ${tone.card}`}
              >
                <span className={`h-[10px] w-[2.5px] shrink-0 rounded-full ${tone.bar}`} />
                <div className={`min-w-0 flex-1 truncate text-[var(--mote-fg)]/90 ${sizeCls}`}>
                  <MiniInlineRuns text={b.text} inlines={b.inlines} compact={compact} />
                </div>
              </div>
            );
          }

          case 'code': {
            return (
              <div
                key={i}
                className="relative min-w-0 shrink-0 overflow-hidden rounded-[5px] border border-[var(--mote-border)] bg-black/[0.038] px-[6px] py-[4px] dark:bg-white/[0.06]"
              >
                <div
                  className={`font-mono text-[8px] leading-[11px] text-[var(--mote-fg)]/80 whitespace-pre-wrap break-all ${
                    compact ? 'line-clamp-2' : 'line-clamp-3'
                  }`}
                >
                  {b.text}
                </div>
              </div>
            );
          }

          case 'mermaid': {
            return (
              <div
                key={i}
                className="min-w-0 shrink-0 overflow-hidden rounded-[5px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[6px] py-[4px]"
              >
                <div className="mb-[2px] flex items-center gap-[3.5px] text-[7.5px] font-medium text-[var(--mote-muted)]">
                  <GitBranch className="h-[8.5px] w-[8.5px] shrink-0 text-[var(--mote-accent)]" />
                  <span>Mermaid</span>
                </div>
                <div className="line-clamp-2 font-mono text-[7.5px] leading-[10.5px] text-[var(--mote-fg)]/75 whitespace-pre-wrap break-all">
                  {b.text}
                </div>
              </div>
            );
          }

          case 'svg': {
            return (
              <div
                key={i}
                className="min-w-0 shrink-0 overflow-hidden rounded-[5px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[6px] py-[4px]"
              >
                <div className="mb-[2px] flex items-center gap-[3.5px] text-[7.5px] font-medium text-[var(--mote-muted)]">
                  <Shapes className="h-[8.5px] w-[8.5px] shrink-0 text-[var(--mote-accent)]" />
                  <span>SVG</span>
                </div>
                <div className="line-clamp-2 text-[7.5px] leading-[10.5px] text-[var(--mote-fg)]/75">
                  {b.text || 'SVG Diagram'}
                </div>
              </div>
            );
          }

          case 'table': {
            return (
              <MiniTable
                key={i}
                cells={b.table_cells}
                rowsCount={b.table_rows}
                colsCount={b.table_cols}
                compact={compact}
              />
            );
          }

          case 'image': {
            return <MiniPreviewImage key={i} blobHash={b.blob_hash} blobUrl={blobUrl} compact={compact} />;
          }

          case 'math': {
            return <MiniMathBlock key={i} latex={b.text || ''} compact={compact} />;
          }

          case 'whiteboard': {
            return (
              <div
                key={i}
                className="flex min-w-0 shrink-0 items-center gap-[4px] rounded-[5px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[6px] py-[3.5px]"
              >
                <Shapes className="h-[9.5px] w-[9.5px] shrink-0 text-[var(--mote-muted)]" />
                <span className="min-w-0 flex-1 truncate text-[8.5px] leading-[11.5px] text-[var(--mote-muted)]">
                  {b.text || 'Whiteboard'}
                </span>
              </div>
            );
          }

          case 'attachment': {
            return (
              <div
                key={i}
                className="flex min-w-0 shrink-0 items-center gap-[4px] rounded-[4px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[6px] py-[3px]"
              >
                <Paperclip className="h-[9px] w-[9px] shrink-0 text-[var(--mote-muted)]" />
                <span className="min-w-0 flex-1 truncate text-[8.5px] leading-[11.5px] text-[var(--mote-muted)]">
                  {b.text || 'Attachment'}
                </span>
              </div>
            );
          }

          case 'collection': {
            return (
              <div
                key={i}
                className="flex min-w-0 shrink-0 items-center gap-[4px] rounded-[5px] border border-[var(--mote-accent)]/25 bg-[var(--mote-accent)]/[0.08] px-[6px] py-[3.5px]"
              >
                <Layers className="h-[9px] w-[9px] shrink-0 text-[var(--mote-accent)]" />
                <span className="min-w-0 flex-1 truncate text-[8.5px] font-medium leading-[11.5px] text-[var(--mote-fg)]">
                  {b.text || 'Collection'}
                </span>
              </div>
            );
          }

          case 'embed': {
            return (
              <div
                key={i}
                className="flex min-w-0 shrink-0 items-center gap-[4px] rounded-[5px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[6px] py-[3px]"
              >
                <FileText className="h-[9px] w-[9px] shrink-0 text-[var(--mote-accent)]" />
                <span className="min-w-0 flex-1 truncate text-[8.5px] leading-[11.5px] text-[var(--mote-muted)]">
                  {b.text || 'Embedded note'}
                </span>
              </div>
            );
          }

          case 'html': {
            if (b.html && b.html.trim() && liveHtmlRendered < maxLiveHtml) {
              liveHtmlRendered += 1;
              return (
                <MiniHtmlBlock
                  key={i}
                  html={b.html}
                  htmlState={b.html_state}
                  htmlHeight={b.html_height}
                  label={b.text || 'HTML block preview'}
                  compact={compact}
                  isSoleBlock={isSoleHtmlCard}
                  isHero={!compact && visible.length <= 2}
                  isDark={resolvedDark}
                  blobUrl={blobUrl}
                />
              );
            }
            return (
              <div
                key={i}
                className="flex min-w-0 shrink-0 flex-col gap-[2.5px] overflow-hidden rounded-[5px] border border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[6px] py-[4px]"
              >
                <div className="flex min-w-0 items-center gap-[4px]">
                  <Code2 className="h-[9px] w-[9px] shrink-0 text-[var(--mote-accent)]" />
                  <span
                    className={`min-w-0 flex-1 truncate font-medium text-[var(--mote-fg)] ${
                      compact ? 'text-[7.8px] leading-[10.5px]' : 'text-[8.5px] leading-[11.5px]'
                    }`}
                  >
                    {b.text || 'HTML block'}
                  </span>
                </div>
                {!compact && b.table_cells && b.table_cells.length > 0 ? (
                  <MiniTable
                    cells={b.table_cells}
                    rowsCount={Math.min(b.table_cells.length, 2)}
                    colsCount={b.table_cols}
                    compact
                  />
                ) : b.variant ? (
                  <div
                    className={`truncate text-[var(--mote-muted)] ${
                      compact ? 'text-[7.2px] leading-[10px]' : 'text-[7.8px] leading-[10.5px]'
                    }`}
                  >
                    {b.variant}
                  </div>
                ) : null}
              </div>
            );
          }

          case 'divider': {
            return <div key={i} className="my-[1.5px] h-[1px] w-full shrink-0 bg-[var(--mote-border)]" />;
          }

          default:
            return null;
        }
      })}
    </div>
  );
});

import { useCallback, useEffect, useId, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent } from 'react';
import { createPortal } from 'react-dom';
import CodeBlockLowlight from '@tiptap/extension-code-block-lowlight';
import { NodeViewContent, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';
import type { Node as ProseMirrorNode } from '@tiptap/pm/model';
import { Plugin, PluginKey } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import {
  Check,
  ChevronDown,
  Code,
  Columns2,
  Contrast,
  Copy,
  Download,
  Eye,
  GitBranch,
  Hash,
  Maximize2,
  RotateCcw,
  Search,
  Shapes,
  WrapText,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { useDocumentDark } from '../../hooks/useDocumentDark';
import { useOptionalWorkspace } from '../../state/useWorkspace';
import { adaptSvgForDarkMode, sanitizeAndScopeSvg } from '../../utils/svg';

interface HastNode {
  value?: string;
  properties?: { className?: string[] };
  children?: HastNode[];
}

interface LowlightRuntime {
  highlight: (language: string, value: string) => { children?: HastNode[]; value?: HastNode[] };
  highlightAuto: (value: string) => { children?: HastNode[]; value?: HastNode[] };
  listLanguages: () => string[];
  registered?: (language: string) => boolean;
}

const LOWLIGHT_READY_META = 'moteLowlightReady';
const SKIP_HIGHLIGHT_LANGS = new Set(['plaintext', 'plain', 'txt', 'text', 'mermaid']);

// Dynamically load lowlight + its 37 common grammars ONLY when a document actually contains
// a codeBlock node, keeping ~250 KB of syntax grammars out of editor-core.js and V8 heap.
let loadedLowlight: LowlightRuntime | null = null;
let lowlightLoadPromise: Promise<LowlightRuntime | null> | null = null;

function ensureLowlightGrammars(onReady?: () => void): LowlightRuntime | null {
  if (loadedLowlight) return loadedLowlight;
  if (!lowlightLoadPromise) {
    lowlightLoadPromise = import('lowlight')
      .then(({ common, createLowlight }) => {
        const inst = createLowlight();
        inst.register(common);
        loadedLowlight = inst as unknown as LowlightRuntime;
        return loadedLowlight;
      })
      .catch(() => null);
  }
  if (onReady) {
    void lowlightLoadPromise.then((inst) => {
      if (inst) onReady();
    });
  }
  return null;
}

const stubLowlight: LowlightRuntime = {
  highlight: () => ({ children: [] }),
  highlightAuto: () => ({ children: [] }),
  listLanguages: () => [],
};

function parseHighlightNodes(nodes: HastNode[], className: string[] = []): Array<{ text: string; classes: string[] }> {
  const out: Array<{ text: string; classes: string[] }> = [];
  for (const node of nodes) {
    const classes = node.properties?.className ? [...className, ...node.properties.className] : className;
    if (node.children) {
      out.push(...parseHighlightNodes(node.children, classes));
    } else if (typeof node.value === 'string' && node.value.length > 0) {
      out.push({ text: node.value, classes });
    }
  }
  return out;
}

function docHasCodeBlock(doc: ProseMirrorNode, nodeName: string): boolean {
  let found = false;
  doc.descendants((node) => {
    if (found) return false;
    if (node.type.name === nodeName) {
      found = true;
      return false;
    }
    return true;
  });
  return found;
}

function collectCodeBlocks(doc: ProseMirrorNode, nodeName: string): Array<{ node: ProseMirrorNode; pos: number }> {
  const blocks: Array<{ node: ProseMirrorNode; pos: number }> = [];
  doc.descendants((node, pos) => {
    if (node.type.name === nodeName) {
      blocks.push({ node, pos });
      return false;
    }
    return true;
  });
  return blocks;
}

function buildLowlightDecorations(
  doc: ProseMirrorNode,
  nodeName: string,
  runtime: LowlightRuntime,
  defaultLanguage: string,
): DecorationSet {
  const blocks = collectCodeBlocks(doc, nodeName);
  if (blocks.length === 0) return DecorationSet.empty;

  const decorations: Decoration[] = [];
  const languages = runtime.listLanguages();

  for (const block of blocks) {
    const text = block.node.textContent;
    if (!text) continue;
    const rawLang = String(block.node.attrs.language || defaultLanguage || '').trim().toLowerCase();
    if (SKIP_HIGHLIGHT_LANGS.has(rawLang)) continue;
    const highlightLang = rawLang === 'svg' || rawLang === 'svg+xml' ? 'xml' : rawLang;

    let result: { children?: HastNode[]; value?: HastNode[] } | null = null;
    try {
      if (highlightLang && (languages.includes(highlightLang) || runtime.registered?.(highlightLang))) {
        result = runtime.highlight(highlightLang, text);
      } else if (!highlightLang) {
        result = runtime.highlightAuto(text);
      }
    } catch {
      result = null;
    }
    if (!result) continue;

    const nodes = result.value || result.children || [];
    let from = block.pos + 1;
    for (const seg of parseHighlightNodes(nodes)) {
      const to = from + seg.text.length;
      if (seg.classes.length > 0) {
        decorations.push(Decoration.inline(from, to, { class: seg.classes.join(' ') }));
      }
      from = to;
    }
  }
  return DecorationSet.create(doc, decorations);
}

function createLazyLowlightPlugin(nodeName: string, defaultLanguage: string): Plugin<DecorationSet> {
  const pluginKey = new PluginKey<DecorationSet>('mote-lazy-lowlight');
  return new Plugin<DecorationSet>({
    key: pluginKey,
    view(editorView) {
      const triggerIfNeeded = (doc: ProseMirrorNode) => {
        if (loadedLowlight || !docHasCodeBlock(doc, nodeName)) return;
        ensureLowlightGrammars(() => {
          if (!editorView.isDestroyed) {
            editorView.dispatch(
              editorView.state.tr.setMeta(LOWLIGHT_READY_META, true).setMeta('addToHistory', false),
            );
          }
        });
      };
      triggerIfNeeded(editorView.state.doc);
      return {
        update(view, prevState) {
          if (!loadedLowlight && view.state.doc !== prevState.doc) {
            triggerIfNeeded(view.state.doc);
          }
        },
      };
    },
    state: {
      init: (_, { doc }) =>
        loadedLowlight ? buildLowlightDecorations(doc, nodeName, loadedLowlight, defaultLanguage) : DecorationSet.empty,
      apply: (transaction, decorationSet, oldState, newState) => {
        if (transaction.getMeta(LOWLIGHT_READY_META) && loadedLowlight) {
          return buildLowlightDecorations(transaction.doc, nodeName, loadedLowlight, defaultLanguage);
        }
        if (!transaction.docChanged) return decorationSet;
        if (!loadedLowlight) return DecorationSet.empty;

        const oldNodeName = oldState.selection.$head.parent.type.name;
        const newNodeName = newState.selection.$head.parent.type.name;
        const oldBlocks = collectCodeBlocks(oldState.doc, nodeName);
        const newBlocks = collectCodeBlocks(newState.doc, nodeName);
        if (
          oldNodeName === nodeName ||
          newNodeName === nodeName ||
          newBlocks.length !== oldBlocks.length ||
          transaction.steps.some((step) => {
            const s = step as unknown as { from?: number; to?: number };
            return (
              s.from !== undefined &&
              s.to !== undefined &&
              oldBlocks.some((b) => b.pos >= s.from! && b.pos + b.node.nodeSize <= s.to!)
            );
          })
        ) {
          return buildLowlightDecorations(transaction.doc, nodeName, loadedLowlight, defaultLanguage);
        }
        return decorationSet.map(transaction.mapping, transaction.doc);
      },
    },
    props: {
      decorations(state) {
        return pluginKey.getState(state);
      },
    },
  });
}

interface LanguageOption {
  id: string;
  label: string;
  aliases: string[];
}

const LANGUAGE_OPTIONS: LanguageOption[] = [
  { id: 'plaintext', label: 'Plain Text', aliases: ['txt', 'text', 'plain'] },
  { id: 'typescript', label: 'TypeScript', aliases: ['ts', 'tsx'] },
  { id: 'javascript', label: 'JavaScript', aliases: ['js', 'jsx', 'mjs'] },
  { id: 'go', label: 'Go', aliases: ['golang'] },
  { id: 'python', label: 'Python', aliases: ['py', 'python3'] },
  { id: 'rust', label: 'Rust', aliases: ['rs'] },
  { id: 'bash', label: 'Bash / Shell', aliases: ['sh', 'zsh', 'shell'] },
  { id: 'json', label: 'JSON', aliases: ['jsonc'] },
  { id: 'yaml', label: 'YAML', aliases: ['yml'] },
  { id: 'sql', label: 'SQL', aliases: ['sqlite', 'postgres', 'mysql'] },
  { id: 'markdown', label: 'Markdown', aliases: ['md'] },
  { id: 'html', label: 'HTML / XML', aliases: ['xml', 'htm'] },
  { id: 'css', label: 'CSS', aliases: ['scss', 'less'] },
  { id: 'c', label: 'C', aliases: ['h'] },
  { id: 'cpp', label: 'C++', aliases: ['cc', 'cxx', 'hpp'] },
  { id: 'java', label: 'Java', aliases: [] },
  { id: 'kotlin', label: 'Kotlin', aliases: ['kt'] },
  { id: 'swift', label: 'Swift', aliases: [] },
  { id: 'ruby', label: 'Ruby', aliases: ['rb'] },
  { id: 'php', label: 'PHP', aliases: [] },
  { id: 'csharp', label: 'C#', aliases: ['cs', 'dotnet'] },
  { id: 'diff', label: 'Diff', aliases: ['patch'] },
  { id: 'ini', label: 'TOML / INI', aliases: ['toml', 'conf'] },
  { id: 'mermaid', label: 'Mermaid Diagram', aliases: ['mmd', 'diagram', 'flowchart'] },
  { id: 'svg', label: 'SVG Diagram', aliases: ['svg+xml'] },
];

function resolveLanguageId(raw: string): string {
  const lower = raw.trim().toLowerCase();
  if (!lower) return 'plaintext';
  const hit = LANGUAGE_OPTIONS.find((l) => l.id === lower || l.aliases.includes(lower));
  return hit ? hit.id : lower;
}

let mermaidInitDone = false;
let mermaidPromise: Promise<typeof import('mermaid')> | null = null;
let mermaidRenderQueue: Promise<unknown> = Promise.resolve();

function renderMermaidSerialized(id: string, code: string, dark: boolean): Promise<{ svg: string }> {
  if (!mermaidPromise) {
    mermaidPromise = import('mermaid');
  }
  const job = mermaidRenderQueue.then(async () => {
    const m = await mermaidPromise!;
    const api = m.default ?? m;
    api.initialize({
      startOnLoad: false,
      theme: dark ? 'dark' : 'default',
      securityLevel: 'strict',
    });
    mermaidInitDone = true;
    return api.render(id, code);
  });
  mermaidRenderQueue = job.catch(() => {});
  return job;
}

function detectConvertibleMermaid(code: string): { convertible: boolean; title: string } {
  const lines = code
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith('%%'));
  let i = 0;
  if (lines[0] === '---') {
    i = 1;
    while (i < lines.length && lines[i] !== '---') i++;
    i++;
  }
  const header = (lines[i] || '').toLowerCase();
  const titleLine = lines.find((l) => /^title\s+/i.test(l));
  const explicitTitle = titleLine ? titleLine.replace(/^title\s+/i, '').trim() : '';

  if (/^(flowchart|graph)\b/.test(header)) return { convertible: true, title: explicitTitle || 'Flowchart' };
  if (/^sequencediagram\b/.test(header)) return { convertible: true, title: explicitTitle || 'Sequence Diagram' };
  if (/^statediagram(-v2)?\b/.test(header)) return { convertible: true, title: explicitTitle || 'State Diagram' };
  if (/^classdiagram\b/.test(header)) return { convertible: true, title: explicitTitle || 'Class Diagram' };
  if (/^erdiagram\b/.test(header)) return { convertible: true, title: explicitTitle || 'ER Diagram' };
  if (/^mindmap\b/.test(header)) return { convertible: true, title: explicitTitle || 'Mindmap' };
  return { convertible: false, title: explicitTitle || 'Mermaid Diagram' };
}

type MermaidMode = 'split' | 'preview' | 'code';

const MERMAID_MIN_ZOOM = 0.25;
const MERMAID_MAX_FIT_ZOOM = 2.5;
const MERMAID_MAX_ZOOM = 6;
const MERMAID_ZOOM_STEP = 1.25;
const MERMAID_STAGE_PADDING = 48;
const MERMAID_PAN_OVERSCROLL = 64;

export interface MermaidSvgMetrics {
  width: number;
  height: number;
}

function parseNumericAttr(attrs: string, name: string): number {
  const re = new RegExp(`(?:^|\\s)${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)')`, 'i');
  const m = attrs.match(re);
  if (!m) return 0;
  const raw = (m[1] ?? m[2] ?? '').trim();
  if (!raw || raw.endsWith('%')) return 0;
  const numMatch = raw.match(/^([0-9]+(?:\.[0-9]+)?)(?:px)?$/i);
  if (!numMatch) return 0;
  const v = Number.parseFloat(numMatch[1]);
  return Number.isFinite(v) && v > 0 ? v : 0;
}

export function parseMermaidSvgMetrics(svgHtml: string): MermaidSvgMetrics {
  const openTag = svgHtml.match(/<svg\b([^>]*)>/i);
  if (!openTag) {
    return { width: 800, height: 450 };
  }
  const attrs = openTag[1] || '';

  const vbMatch = attrs.match(/(?:^|\s)viewBox\s*=\s*(?:"([^"]*)"|'([^']*)')/i);
  if (vbMatch) {
    const parts = (vbMatch[1] ?? vbMatch[2] ?? '')
      .trim()
      .split(/[\s,]+/)
      .map((p) => Number.parseFloat(p));
    if (parts.length === 4 && Number.isFinite(parts[2]) && Number.isFinite(parts[3]) && parts[2] > 0 && parts[3] > 0) {
      return { width: parts[2], height: parts[3] };
    }
  }

  const widthAttr = parseNumericAttr(attrs, 'width');
  const heightAttr = parseNumericAttr(attrs, 'height');
  if (widthAttr > 0 && heightAttr > 0) {
    return { width: widthAttr, height: heightAttr };
  }

  const styleMatch = attrs.match(/(?:^|\s)style\s*=\s*(?:"([^"]*)"|'([^']*)')/i);
  if (styleMatch) {
    const styleVal = styleMatch[1] ?? styleMatch[2] ?? '';
    const maxWMatch = styleVal.match(/(?:^|;)\s*max-width\s*:\s*([0-9]+(?:\.[0-9]+)?)px\b/i);
    if (maxWMatch) {
      const maxW = Number.parseFloat(maxWMatch[1]);
      if (Number.isFinite(maxW) && maxW > 0) {
        return {
          width: maxW,
          height: heightAttr > 0 ? heightAttr : Math.round(maxW * 0.5),
        };
      }
    }
  }

  return { width: 800, height: 450 };
}

export function prepareMermaidLightboxSvg(svgHtml: string, metrics: MermaidSvgMetrics): string {
  return svgHtml.replace(/<svg\b([^>]*)>/i, (_full, rawAttrs: string) => {
    let attrs = rawAttrs;

    // Remove inline max-width from style so zooming beyond 100% is never capped
    attrs = attrs.replace(/(\sstyle\s*=\s*)(?:"([^"]*)"|'([^']*)')/i, (_m, prefix: string, dq?: string, sq?: string) => {
      const quote = dq !== undefined ? '"' : "'";
      const rawStyle = dq !== undefined ? dq : sq ?? '';
      const cleaned = rawStyle
        .replace(/(?:^|;)\s*max-width\s*:\s*[^;"]*/gi, '')
        .replace(/^\s*;+\s*|\s*;+\s*$/g, '')
        .replace(/;\s*;+/g, '; ')
        .trim();
      if (!cleaned) {
        return '';
      }
      return `${prefix}${quote}${cleaned}${quote}`;
    });

    const replaceOrAppendAttr = (input: string, name: string, value: string): string => {
      const attrRe = new RegExp(`(^|\\s)${name}\\s*=\\s*(?:"[^"]*"|'[^']*'|[^\\s>]+)`, 'i');
      if (attrRe.test(input)) {
        return input.replace(attrRe, `$1${name}="${value}"`);
      }
      return `${input} ${name}="${value}"`;
    };

    attrs = replaceOrAppendAttr(attrs, 'width', '100%');
    attrs = replaceOrAppendAttr(attrs, 'height', '100%');

    if (!/(?:^|\s)viewBox\s*=/i.test(attrs)) {
      attrs = `${attrs} viewBox="0 0 ${metrics.width} ${metrics.height}"`;
    }

    return `<svg${attrs}>`;
  });
}

export function computeMermaidFitZoom(
  metrics: MermaidSvgMetrics,
  stageWidth: number,
  stageHeight: number,
): number {
  const availW = Math.max(240, stageWidth - MERMAID_STAGE_PADDING);
  const availH = Math.max(180, stageHeight - MERMAID_STAGE_PADDING);
  const raw = Math.min(availW / Math.max(1, metrics.width), availH / Math.max(1, metrics.height));
  return Math.min(MERMAID_MAX_FIT_ZOOM, Math.max(MERMAID_MIN_ZOOM, raw));
}

function clampMermaidZoom(zoom: number): number {
  return Math.min(MERMAID_MAX_ZOOM, Math.max(MERMAID_MIN_ZOOM, zoom));
}

function clampMermaidPan(
  pan: { x: number; y: number },
  metrics: MermaidSvgMetrics,
  zoom: number,
  stage: { width: number; height: number },
): { x: number; y: number } {
  const scaledW = metrics.width * zoom;
  const scaledH = metrics.height * zoom;
  const maxPanX = scaledW > stage.width ? (scaledW - stage.width) / 2 + MERMAID_PAN_OVERSCROLL : 0;
  const maxPanY = scaledH > stage.height ? (scaledH - stage.height) / 2 + MERMAID_PAN_OVERSCROLL : 0;
  return {
    x: Math.max(-maxPanX, Math.min(maxPanX, pan.x)),
    y: Math.max(-maxPanY, Math.min(maxPanY, pan.y)),
  };
}

function fallbackStageSize(): { width: number; height: number } {
  if (typeof window === 'undefined') {
    return { width: 1200, height: 700 };
  }
  return {
    width: Math.max(320, Math.min(1520, window.innerWidth - 56)),
    height: Math.max(240, window.innerHeight - 100),
  };
}

export function MermaidLightbox({
  svgHtml,
  title,
  renderedTheme,
  onClose,
  onDownloadSvg,
}: {
  svgHtml: string;
  title: string;
  renderedTheme: 'light' | 'dark';
  onClose: () => void;
  onDownloadSvg?: () => void;
}) {
  const scrimRef = useRef<HTMLDivElement | null>(null);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const hasUserZoomedRef = useRef(false);
  const dragStateRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    originX: number;
    originY: number;
  } | null>(null);

  const metrics = useMemo(() => parseMermaidSvgMetrics(svgHtml), [svgHtml]);
  const lightboxSvg = useMemo(() => prepareMermaidLightboxSvg(svgHtml, metrics), [svgHtml, metrics]);

  const [stageSize, setStageSize] = useState<{ width: number; height: number }>(() => fallbackStageSize());
  const fitZoom = useMemo(
    () => computeMermaidFitZoom(metrics, stageSize.width, stageSize.height),
    [metrics, stageSize.width, stageSize.height],
  );
  const [zoom, setZoom] = useState<number>(() => computeMermaidFitZoom(metrics, fallbackStageSize().width, fallbackStageSize().height));
  const [pan, setPan] = useState<{ x: number; y: number }>({ x: 0, y: 0 });
  const [dragging, setDragging] = useState(false);

  const zoomRef = useRef(zoom);
  const panRef = useRef(pan);
  const fitZoomRef = useRef(fitZoom);
  const stageSizeRef = useRef(stageSize);
  const metricsRef = useRef(metrics);
  zoomRef.current = zoom;
  panRef.current = pan;
  fitZoomRef.current = fitZoom;
  stageSizeRef.current = stageSize;
  metricsRef.current = metrics;

  const applyZoom = useCallback((nextZoomRaw: number, anchor?: { dx: number; dy: number }, markUser = true) => {
    const curZoom = zoomRef.current;
    const curPan = panRef.current;
    const nextZoom = clampMermaidZoom(nextZoomRaw);
    const ratio = curZoom > 0 ? nextZoom / curZoom : 1;
    let nextPan = curPan;
    if (anchor) {
      nextPan = {
        x: anchor.dx - (anchor.dx - curPan.x) * ratio,
        y: anchor.dy - (anchor.dy - curPan.y) * ratio,
      };
    } else {
      nextPan = { x: curPan.x * ratio, y: curPan.y * ratio };
    }
    const clampedPan = clampMermaidPan(nextPan, metricsRef.current, nextZoom, stageSizeRef.current);
    if (markUser) hasUserZoomedRef.current = true;
    zoomRef.current = nextZoom;
    panRef.current = clampedPan;
    setZoom(nextZoom);
    setPan(clampedPan);
  }, []);

  const resetToFit = useCallback(() => {
    hasUserZoomedRef.current = false;
    const target = fitZoomRef.current;
    zoomRef.current = target;
    panRef.current = { x: 0, y: 0 };
    setZoom(target);
    setPan({ x: 0, y: 0 });
  }, []);

  const handleReadoutClick = useCallback(() => {
    const curFit = fitZoomRef.current;
    if (Math.abs(zoomRef.current - curFit) < 0.02 && Math.abs(curFit - 1) >= 0.02) {
      hasUserZoomedRef.current = true;
      const clampedPan = clampMermaidPan({ x: 0, y: 0 }, metricsRef.current, 1, stageSizeRef.current);
      zoomRef.current = 1;
      panRef.current = clampedPan;
      setZoom(1);
      setPan(clampedPan);
      return;
    }
    resetToFit();
  }, [resetToFit]);

  // Lock body scroll while lightbox is mounted
  useEffect(() => {
    if (typeof document === 'undefined') return;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.body.style.overflow = prevOverflow;
    };
  }, []);

  // Measure stage dimensions and snap initial zoom to fit
  useEffect(() => {
    const el = stageRef.current;
    if (!el) return;
    const updateSize = (w: number, h: number) => {
      const next = w > 0 && h > 0 ? { width: w, height: h } : fallbackStageSize();
      stageSizeRef.current = next;
      setStageSize(next);
      const nextFit = computeMermaidFitZoom(metricsRef.current, next.width, next.height);
      fitZoomRef.current = nextFit;
      if (!hasUserZoomedRef.current) {
        zoomRef.current = nextFit;
        panRef.current = { x: 0, y: 0 };
        setZoom(nextFit);
        setPan({ x: 0, y: 0 });
      } else {
        const clamped = clampMermaidPan(panRef.current, metricsRef.current, zoomRef.current, next);
        panRef.current = clamped;
        setPan(clamped);
      }
    };

    const rect = el.getBoundingClientRect();
    updateSize(rect.width, rect.height);

    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      const entry = entries[0];
      if (!entry) return;
      updateSize(entry.contentRect.width, entry.contentRect.height);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Re-fit if svg metrics change before user manually zooms
  useEffect(() => {
    const nextFit = computeMermaidFitZoom(metrics, stageSizeRef.current.width, stageSizeRef.current.height);
    fitZoomRef.current = nextFit;
    if (!hasUserZoomedRef.current) {
      zoomRef.current = nextFit;
      panRef.current = { x: 0, y: 0 };
      setZoom(nextFit);
      setPan({ x: 0, y: 0 });
    }
  }, [metrics]);

  // Prevent scroll bleed on scrim and support pinch-zoom / pan on stage
  useEffect(() => {
    const scrim = scrimRef.current;
    const stage = stageRef.current;
    const onScrimWheel = (e: WheelEvent) => {
      e.preventDefault();
    };
    const onStageWheel = (e: WheelEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (e.ctrlKey || e.metaKey) {
        const rect = stage?.getBoundingClientRect();
        const dx = rect && rect.width > 0 ? e.clientX - (rect.left + rect.width / 2) : 0;
        const dy = rect && rect.height > 0 ? e.clientY - (rect.top + rect.height / 2) : 0;
        const factor = Math.exp(-e.deltaY * 0.004);
        applyZoom(zoomRef.current * factor, { dx, dy }, true);
      } else {
        const nextPan = clampMermaidPan(
          { x: panRef.current.x - e.deltaX, y: panRef.current.y - e.deltaY },
          metricsRef.current,
          zoomRef.current,
          stageSizeRef.current,
        );
        if (nextPan.x !== panRef.current.x || nextPan.y !== panRef.current.y) {
          panRef.current = nextPan;
          setPan(nextPan);
        }
      }
    };

    scrim?.addEventListener('wheel', onScrimWheel, { passive: false });
    stage?.addEventListener('wheel', onStageWheel, { passive: false });
    return () => {
      scrim?.removeEventListener('wheel', onScrimWheel);
      stage?.removeEventListener('wheel', onStageWheel);
    };
  }, [applyZoom]);

  // Capture keyboard shortcuts while open
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      } else if (e.key === '+' || e.key === '=') {
        e.preventDefault();
        e.stopPropagation();
        applyZoom(zoomRef.current * MERMAID_ZOOM_STEP);
      } else if (e.key === '-' || e.key === '_') {
        e.preventDefault();
        e.stopPropagation();
        applyZoom(zoomRef.current / MERMAID_ZOOM_STEP);
      } else if (e.key === '0') {
        e.preventDefault();
        e.stopPropagation();
        resetToFit();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [applyZoom, onClose, resetToFit]);

  const handlePointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    dragStateRef.current = {
      pointerId: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      originX: panRef.current.x,
      originY: panRef.current.y,
    };
    setDragging(true);
    e.currentTarget.setPointerCapture?.(e.pointerId);
  };

  const handlePointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragStateRef.current;
    if (!drag || drag.pointerId !== e.pointerId) return;
    const nextPan = clampMermaidPan(
      {
        x: drag.originX + (e.clientX - drag.startX),
        y: drag.originY + (e.clientY - drag.startY),
      },
      metricsRef.current,
      zoomRef.current,
      stageSizeRef.current,
    );
    if (nextPan.x !== panRef.current.x || nextPan.y !== panRef.current.y) {
      panRef.current = nextPan;
      setPan(nextPan);
    }
  };

  const endPointerDrag = (e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragStateRef.current;
    if (!drag || drag.pointerId !== e.pointerId) return;
    dragStateRef.current = null;
    setDragging(false);
    e.currentTarget.releasePointerCapture?.(e.pointerId);
  };

  const handleDoubleClick = (e: ReactMouseEvent<HTMLDivElement>) => {
    const curFit = fitZoomRef.current;
    if (Math.abs(zoomRef.current - curFit) < 0.05) {
      const rect = stageRef.current?.getBoundingClientRect();
      const dx = rect && rect.width > 0 ? e.clientX - (rect.left + rect.width / 2) : 0;
      const dy = rect && rect.height > 0 ? e.clientY - (rect.top + rect.height / 2) : 0;
      const targetZoom = Math.min(MERMAID_MAX_ZOOM, Math.max(curFit * 1.8, 1.5));
      applyZoom(targetZoom, { dx, dy }, true);
    } else {
      resetToFit();
    }
  };

  if (typeof document === 'undefined') {
    return null;
  }

  return createPortal(
    <div
      ref={scrimRef}
      role="dialog"
      aria-modal="true"
      aria-label={title}
      data-mote-mermaid-lightbox="true"
      className="mote-scrim mote-fade-in fixed inset-0 z-[85] flex items-center justify-center overscroll-none p-4 sm:p-7"
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-sheet mote-sheet-in relative flex h-[calc(100vh-56px)] w-[calc(100vw-56px)] max-w-[1520px] flex-col overflow-hidden rounded-[24px]"
      >
        <div className="flex h-[44px] shrink-0 items-center justify-between gap-2 border-b border-[var(--mote-border)] px-[14px]">
          <div className="flex min-w-0 items-center gap-2">
            <GitBranch className="h-[15px] w-[15px] shrink-0 text-[var(--mote-muted)]" />
            <span className="truncate text-[14px] font-semibold text-[var(--mote-fg)]">{title}</span>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <button
              type="button"
              aria-label="Zoom out"
              title="Zoom out (-)"
              onClick={() => applyZoom(zoomRef.current / MERMAID_ZOOM_STEP)}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <ZoomOut className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              aria-label="Reset zoom"
              title="Reset zoom (0)"
              onClick={handleReadoutClick}
              className="inline-flex h-[24px] min-w-[50px] items-center justify-center rounded-full px-2 text-[12px] font-medium tabular-nums text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              {Math.round(zoom * 100)}%
            </button>
            <button
              type="button"
              aria-label="Zoom in"
              title="Zoom in (+)"
              onClick={() => applyZoom(zoomRef.current * MERMAID_ZOOM_STEP)}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <ZoomIn className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              aria-label="Fit diagram to view"
              title="Fit to view (0)"
              onClick={resetToFit}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <RotateCcw className="h-3.5 w-3.5" />
            </button>
            {onDownloadSvg && (
              <button
                type="button"
                aria-label="Download SVG"
                title="Download SVG"
                onClick={onDownloadSvg}
                className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Download className="h-3.5 w-3.5" />
              </button>
            )}
            <span className="mx-1 h-4 w-px bg-[var(--mote-border)]" aria-hidden="true" />
            <button
              type="button"
              title="Close (Esc)"
              aria-label="Close diagram preview"
              onClick={onClose}
              className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>
        <div
          ref={stageRef}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={endPointerDrag}
          onPointerCancel={endPointerDrag}
          onDoubleClick={handleDoubleClick}
          className={`relative flex min-h-0 flex-1 items-center justify-center overflow-hidden select-none bg-[var(--mote-surface-solid)] ${
            dragging ? 'cursor-grabbing' : 'cursor-grab'
          }`}
        >
          <div
            data-mote-mermaid-theme={renderedTheme}
            data-mote-mermaid-stage-content="true"
            style={{
              width: `${Math.round(metrics.width * zoom)}px`,
              height: `${Math.round(metrics.height * zoom)}px`,
              transform: `translate3d(${pan.x}px, ${pan.y}px, 0)`,
            }}
            className="shrink-0 will-change-transform [&>svg]:block [&>svg]:h-full [&>svg]:w-full [&>svg]:max-w-none"
            dangerouslySetInnerHTML={{ __html: lightboxSvg }}
          />
        </div>
      </div>
    </div>,
    document.body,
  );
}

function CodeBlockNodeView({ node, updateAttributes, editor, getPos }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const docDark = useDocumentDark();
  const isDark = ws ? ws.isDark : docDark;
  const language = resolveLanguageId(String(node.attrs.language || 'plaintext'));
  const isMermaid = language === 'mermaid';
  const isSvg = language === 'svg';
  const isVisualDiagram = isMermaid || isSvg;
  const showLineNumbers = Boolean(node.attrs.lineNumbers);
  const [softWrap, setSoftWrap] = useState(true);
  const [copied, setCopied] = useState(false);
  const [converting, setConverting] = useState(false);
  const [svgAdaptDark, setSvgAdaptDark] = useState(true);
  const [mermaidMode, setMermaidMode] = useState<MermaidMode>(() =>
    node.attrs.initialMode === 'split' ? 'split' : 'preview',
  );
  const [zoomOpen, setZoomOpen] = useState(false);
  const [langPickerOpen, setLangPickerOpen] = useState(false);
  const [langQuery, setLangQuery] = useState('');
  const [svgHtml, setSvgHtml] = useState('');
  const [renderedTheme, setRenderedTheme] = useState<'light' | 'dark'>(isDark ? 'dark' : 'light');
  const [mmErr, setMmErr] = useState<string | null>(null);
  const lastRenderedCodeRef = useRef<string | null>(null);
  const pickerRef = useRef<HTMLDivElement | null>(null);
  const diagramId = useId().replace(/:/g, '');
  const codeText = node.textContent;
  const lineCount = useMemo(() => Math.max(1, codeText.split('\n').length), [codeText]);

  // Clear one-shot initialMode attr after mount so persisted JSON stays canonical
  useEffect(() => {
    if (node.attrs.initialMode) {
      updateAttributes({ initialMode: null });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Render Mermaid diagram in preview or split mode (0ms on theme flip, 150ms debounced while typing)
  useEffect(() => {
    if (!isMermaid || mermaidMode === 'code' || !codeText.trim()) {
      if (!codeText.trim()) {
        setSvgHtml('');
        setMmErr(null);
        lastRenderedCodeRef.current = null;
      }
      return;
    }
    let cancelled = false;
    const isThemeOnlyUpdate = lastRenderedCodeRef.current === codeText;
    const delayMs = isThemeOnlyUpdate ? 0 : mermaidInitDone ? 150 : 30;
    const targetTheme: 'light' | 'dark' = isDark ? 'dark' : 'light';
    const runRender = () => {
      void renderMermaidSerialized(`mm_${diagramId}_${Date.now()}`, codeText, isDark)
        .then((res) => {
          if (!cancelled) {
            lastRenderedCodeRef.current = codeText;
            setSvgHtml(res.svg);
            setRenderedTheme(targetTheme);
            setMmErr(null);
          }
        })
        .catch((err) => {
          if (!cancelled) {
            setMmErr(err instanceof Error ? err.message : String(err));
          }
        });
    };
    if (delayMs === 0) {
      runRender();
      return () => {
        cancelled = true;
      };
    }
    const timer = setTimeout(runRender, delayMs);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [isMermaid, mermaidMode, codeText, isDark, diagramId]);

  // Dismiss language picker on outside click / Esc (MermaidLightbox owns its own Esc handler)
  useEffect(() => {
    if (!langPickerOpen) return;
    const onDown = (e: MouseEvent) => {
      if (pickerRef.current && !pickerRef.current.contains(e.target as Node)) {
        setLangPickerOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setLangPickerOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [langPickerOpen]);

  const filteredLangs = useMemo(() => {
    const q = langQuery.trim().toLowerCase();
    if (!q) return LANGUAGE_OPTIONS;
    return LANGUAGE_OPTIONS.filter(
      (l) =>
        l.id.includes(q) ||
        l.label.toLowerCase().includes(q) ||
        l.aliases.some((a) => a.includes(q)),
    );
  }, [langQuery]);

  const selectLanguage = (next: string) => {
    updateAttributes({ language: next });
    setLangPickerOpen(false);
    setLangQuery('');
    if (next === 'mermaid' || next === 'svg') {
      setMermaidMode('split');
    } else if (next !== 'plaintext' && ws) {
      void ws.updatePrefs({ last_code_language: next });
    }
  };

  const handleCopy = () => {
    void navigator.clipboard.writeText(codeText);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  const mermaidMeta = useMemo(() => (isMermaid ? detectConvertibleMermaid(codeText) : null), [codeText, isMermaid]);
  const svgSanitized = useMemo(
    () => (isSvg && codeText.trim() ? sanitizeAndScopeSvg(codeText, `sv_${diagramId}_`) : null),
    [isSvg, codeText, diagramId],
  );
  const displaySvgHtml = useMemo(() => {
    if (isMermaid) return svgHtml;
    if (isSvg && svgSanitized?.svg) {
      return adaptSvgForDarkMode(svgSanitized.svg, isDark && svgAdaptDark);
    }
    return '';
  }, [isMermaid, isSvg, svgHtml, svgSanitized, isDark, svgAdaptDark]);
  const diagramError = isMermaid ? mmErr : isSvg ? svgSanitized?.error ?? null : null;
  const diagramTitle = isMermaid ? mermaidMeta?.title || 'Mermaid Diagram' : svgSanitized?.title || 'SVG Diagram';
  const svgMetrics = useMemo(() => (displaySvgHtml ? parseMermaidSvgMetrics(displaySvgHtml) : null), [displaySvgHtml]);

  const handleDownloadSvg = useCallback(() => {
    if (!displaySvgHtml || typeof URL === 'undefined' || typeof Blob === 'undefined') return;
    const blob = new Blob([displaySvgHtml], { type: 'image/svg+xml;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const safeName =
      diagramTitle
        .toLowerCase()
        .replace(/[^a-z0-9\u4e00-\u9fa5_-]+/g, '-')
        .replace(/^-+|-+$/g, '') || 'diagram';
    const a = document.createElement('a');
    a.href = url;
    a.download = `${safeName}.svg`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  }, [displaySvgHtml, diagramTitle]);

  // Convert Mermaid in-place to an embedded Canvas node (undoable via Cmd+Z!)
  const handleConvertToCanvas = async () => {
    if (!ws || converting || !codeText.trim()) return;
    if (mermaidMeta && !mermaidMeta.convertible) {
      ws.pushToast({ kind: 'info', message: 'This Mermaid diagram type stays as live Mermaid (Flowchart, Sequence, State, Class, ER, and Mindmap support Canvas conversion).' });
      return;
    }
    setConverting(true);
    try {
      const created = await ws.api.whiteboardFromMermaid({
        title: mermaidMeta?.title || 'Mermaid Diagram',
        code: codeText,
        is_embedded: true,
      });
      await ws.refreshWorkspace();
      const pos = typeof getPos === 'function' ? getPos() : null;
      if (typeof pos === 'number' && editor) {
        editor
          .chain()
          .focus()
          .deleteRange({ from: pos, to: pos + node.nodeSize })
          .insertContentAt(pos, {
            type: 'moteWhiteboard',
            attrs: { whiteboardId: created.id, title: created.title },
          })
          .run();
      }
      ws.pushToast({ kind: 'success', message: 'Converted diagram to editable embedded Canvas' });
    } catch (err) {
      ws.pushToast({ kind: 'error', message: `Convert failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setConverting(false);
    }
  };

  const currentLangLabel = LANGUAGE_OPTIONS.find((l) => l.id === language)?.label ?? language;

  const isBorderlessDiagram = isVisualDiagram && mermaidMode === 'preview';

  return (
    <NodeViewWrapper
      className={`group relative my-2.5 rounded-[12px] transition-colors ${
        isBorderlessDiagram
          ? 'border border-transparent bg-transparent hover:border-[var(--mote-border)]'
          : 'border border-[var(--mote-code-border)] bg-[var(--mote-code-bg)]'
      }`}
    >
      {/* Hover/focus-only floating Liquid Glass corner pill (1:1 backup/mygo-0.1.1 — ZERO permanent header bar or resting watermark!) */}
      <div
        contentEditable={false}
        className={`mote-glass-popover mote-no-print absolute top-2 right-2 z-20 flex items-center gap-0.5 rounded-[18px] p-[3px] text-[11px] text-[var(--mote-muted)] transition-opacity ${
          langPickerOpen ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 group-focus-within:opacity-100'
        }`}
      >
        {/* Searchable language selector */}
        <div ref={pickerRef} className="relative">
          <button
            type="button"
            title="Choose code language"
            onClick={() => {
              setLangQuery('');
              setLangPickerOpen((v) => !v);
            }}
            className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <span>{currentLangLabel}</span>
            <ChevronDown className={`h-3 w-3 opacity-70 transition-transform ${langPickerOpen ? 'rotate-180' : ''}`} />
          </button>

          {langPickerOpen && (
            <div className="mote-glass-popover mote-pop-in absolute right-0 top-full z-40 mt-1 w-52 rounded-[18px] p-2">
              <div className="mote-field-pill mb-1.5 flex h-[28px] items-center gap-1.5 px-2.5">
                <Search className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
                <input
                  autoFocus
                  value={langQuery}
                  onChange={(e) => setLangQuery(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && filteredLangs[0]) {
                      e.preventDefault();
                      selectLanguage(filteredLangs[0].id);
                    }
                  }}
                  placeholder="Language or alias (ts, py…)"
                  className="h-full w-full bg-transparent p-0 text-[11.5px] leading-none text-[var(--mote-fg)] outline-none"
                />
              </div>
              <div className="max-h-52 overflow-y-auto">
                {filteredLangs.map((l) => (
                  <button
                    key={l.id}
                    type="button"
                    onClick={() => selectLanguage(l.id)}
                    className={`flex w-full items-center justify-between rounded-lg px-2 py-1 text-left text-xs cursor-pointer ${
                      l.id === language
                        ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'text-[var(--mote-fg)] hover:bg-zinc-500/10'
                    }`}
                  >
                    <span>{l.label}</span>
                    {l.aliases[0] && (
                      <span className="font-mono text-[10px] text-[var(--mote-muted)]">{l.aliases[0]}</span>
                    )}
                  </button>
                ))}
                {filteredLangs.length === 0 && (
                  <div className="px-2 py-2 text-center text-[11px] text-[var(--mote-muted)]">No matching language</div>
                )}
              </div>
            </div>
          )}
        </div>

        <div className="flex items-center gap-0.5">
          {isVisualDiagram ? (
            <>
              {/* Tri-mode segmented pill integrated seamlessly inside the glass toolbar */}
              <div className="mr-0.5 inline-flex items-center rounded-full bg-[var(--mote-wash-subtle)] p-[2px] text-[11px]">
                {(
                  [
                    ['split', 'Split', Columns2],
                    ['preview', 'Preview', Eye],
                    ['code', 'Code', Code],
                  ] as const
                ).map(([m, label, Icon]) => (
                  <button
                    key={m}
                    type="button"
                    title={`${label} view`}
                    onClick={() => setMermaidMode(m)}
                    className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 transition-colors cursor-pointer ${
                      mermaidMode === m
                        ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                    }`}
                  >
                    <Icon className="h-3 w-3" />
                    {label}
                  </button>
                ))}
              </div>
              {isSvg && isDark && displaySvgHtml && (
                <button
                  type="button"
                  onClick={() => setSvgAdaptDark((v) => !v)}
                  aria-label="Toggle dark-mode SVG color adaptation"
                  title={
                    svgAdaptDark
                      ? 'Showing dark-adapted colors (click for original)'
                      : 'Showing original SVG colors (click to adapt for dark mode)'
                  }
                  className={`rounded p-1 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer ${
                    svgAdaptDark ? 'text-[var(--mote-accent)]' : ''
                  }`}
                >
                  <Contrast className="h-3.5 w-3.5" />
                </button>
              )}
              {displaySvgHtml && (
                <button
                  type="button"
                  onClick={() => setZoomOpen(true)}
                  title="Zoom diagram"
                  className="rounded p-1 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <Maximize2 className="h-3.5 w-3.5" />
                </button>
              )}
              {isMermaid && ws && mermaidMeta?.convertible && (
                <button
                  type="button"
                  disabled={converting}
                  onClick={() => void handleConvertToCanvas()}
                  title="Convert diagram in-place to editable Canvas"
                  className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] disabled:opacity-50 cursor-pointer"
                >
                  <Shapes className="h-3.5 w-3.5" />
                  {converting ? 'Converting…' : 'Canvas'}
                </button>
              )}
            </>
          ) : (
            <>
              <button
                type="button"
                onClick={() => updateAttributes({ lineNumbers: !showLineNumbers })}
                title="Toggle line numbers"
                className={`rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${
                  showLineNumbers ? 'text-[var(--mote-accent)]' : ''
                }`}
              >
                <Hash className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onClick={() => setSoftWrap((v) => !v)}
                title="Toggle soft wrap"
                className={`rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${
                  softWrap ? 'text-[var(--mote-accent)]' : ''
                }`}
              >
                <WrapText className="h-3.5 w-3.5" />
              </button>
            </>
          )}
          <button
            type="button"
            onClick={handleCopy}
            title="Copy code"
            className="inline-flex items-center gap-1 rounded p-1 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            {copied ? (
              <Check key="copied" className="mote-icon-pop h-3.5 w-3.5 text-emerald-500" />
            ) : (
              <Copy key="copy" className="h-3.5 w-3.5" />
            )}
          </button>
        </div>
      </div>

      {/* Body: Mermaid/SVG tri-mode OR standard code block (zero resting watermark — 1:1 backup/mygo-0.1.1) */}
      {isVisualDiagram ? (
        <div className={mermaidMode === 'split' ? 'grid grid-cols-1 divide-y divide-[var(--mote-border)] md:grid-cols-2 md:divide-x md:divide-y-0' : ''}>
          <pre
            className={`m-0 overflow-x-auto px-[14px] py-[12px] font-mono text-[13px] leading-[1.55] whitespace-pre-wrap break-words ${
              mermaidMode === 'preview' ? 'hidden' : 'block'
            }`}
          >
            <NodeViewContent />
          </pre>

          {mermaidMode !== 'code' && (
            <div contentEditable={false} className="flex min-h-[120px] w-full items-center justify-center overflow-x-auto p-4 text-center">
              {diagramError ? (
                <div className="w-full rounded-lg border border-red-500/30 bg-red-500/8 p-2.5 text-left font-mono text-xs text-red-500">
                  {diagramError}
                </div>
              ) : displaySvgHtml ? (
                <div
                  data-mote-mermaid-theme={isMermaid ? renderedTheme : isDark && svgAdaptDark ? 'dark' : 'light'}
                  data-mote-diagram-kind={isSvg ? 'svg' : 'mermaid'}
                  onClick={() => setZoomOpen(true)}
                  title="Click to zoom diagram"
                  style={svgMetrics ? { maxWidth: `${Math.ceil(svgMetrics.width)}px` } : undefined}
                  className="w-full cursor-zoom-in [&>svg]:mx-auto [&>svg]:block [&>svg]:h-auto [&>svg]:w-full"
                  dangerouslySetInnerHTML={{ __html: displaySvgHtml }}
                />
              ) : (
                <div className="text-xs text-[var(--mote-muted)]">
                  {isSvg
                    ? codeText.trim()
                      ? 'Unable to render SVG diagram'
                      : 'Enter SVG markup to preview'
                    : codeText.trim()
                      ? 'Rendering Mermaid diagram…'
                      : 'Enter Mermaid syntax to preview'}
                </div>
              )}
            </div>
          )}
        </div>
      ) : (
        <div className="flex overflow-x-auto">
          {showLineNumbers && (
            <div
              contentEditable={false}
              aria-hidden="true"
              className="select-none border-r border-[var(--mote-border)] bg-zinc-500/4 py-[12px] pr-2.5 pl-3 text-right font-mono text-[12px] leading-[1.55] text-[var(--mote-muted)]/60"
            >
              {Array.from({ length: lineCount }, (_, i) => (
                <div key={i}>{i + 1}</div>
              ))}
            </div>
          )}
          <pre
            className={`m-0 flex-1 overflow-x-auto px-[14px] py-[12px] font-mono text-[13px] leading-[1.55] ${
              softWrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre'
            }`}
          >
            <NodeViewContent />
          </pre>
        </div>
      )}

      {/* Portaled Zoom/Pan Lightbox for Mermaid & SVG */}
      {zoomOpen && displaySvgHtml && (
        <MermaidLightbox
          svgHtml={displaySvgHtml}
          title={diagramTitle}
          renderedTheme={isMermaid ? renderedTheme : isDark && svgAdaptDark ? 'dark' : 'light'}
          onClose={() => setZoomOpen(false)}
          onDownloadSvg={handleDownloadSvg}
        />
      )}
    </NodeViewWrapper>
  );
}

export const MoteCodeBlockExtension = CodeBlockLowlight.extend({
  addAttributes() {
    return {
      ...this.parent?.(),
      lineNumbers: { default: false },
      initialMode: { default: null },
    };
  },
  addProseMirrorPlugins() {
    const inherited = (this.parent?.() ?? []).filter(
      (p) => !String((p as unknown as { key?: string }).key || '').startsWith('lowlight'),
    );
    return [...inherited, createLazyLowlightPlugin(this.name, this.options.defaultLanguage || 'plaintext')];
  },
  addNodeView() {
    return ReactNodeViewRenderer(CodeBlockNodeView);
  },
}).configure({
  lowlight: stubLowlight,
  defaultLanguage: 'plaintext',
});

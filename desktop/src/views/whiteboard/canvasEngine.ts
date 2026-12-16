import { getStroke } from 'perfect-freehand';
import type { WhiteboardArrowBinding, WhiteboardElement, WhiteboardPoint, WhiteboardScene } from '../../types/mote';

export type CanvasTool =
  | 'select'
  | 'pan'
  | 'rect'
  | 'ellipse'
  | 'diamond'
  | 'arrow'
  | 'line'
  | 'pen'
  | 'eraser'
  | 'sticky'
  | 'text'
  | 'frame'
  | 'image'
  | 'noteCard';

export const EMPTY_SCENE: WhiteboardScene = {
  version: 1,
  viewport: { x: 0, y: 0, zoom: 1 },
  elements: [],
};

export const STROKE_PALETTE: Array<{ id: string; label: string; light: string; dark: string }> = [
  { id: 'ink', label: 'Ink', light: '#0a0a0a', dark: '#e5e7eb' },
  { id: 'tint-gray', label: 'Gray', light: '#64748b', dark: '#94a3b8' },
  { id: 'tint-blue', label: 'Blue', light: '#336df4', dark: '#60a5fa' },
  { id: 'tint-green', label: 'Green', light: '#10b981', dark: '#34d399' },
  { id: 'tint-amber', label: 'Amber', light: '#d97706', dark: '#fbbf24' },
  { id: 'tint-rose', label: 'Rose', light: '#e11d48', dark: '#fb7185' },
  { id: 'tint-violet', label: 'Violet', light: '#7c3aed', dark: '#a78bfa' },
];

// Opaque rich shape fills (1:1 main/whiteboard/palette.go — never lets dot grid bleed through!)
export const FILL_PALETTE: Array<{ id: string; label: string; light: string; dark: string; swatch: string }> = [
  { id: 'transparent', label: 'None', light: 'transparent', dark: 'transparent', swatch: 'transparent' },
  { id: 'paper', label: 'Paper', light: '#ffffff', dark: '#23262e', swatch: '#ffffff' },
  { id: 'tint-gray', label: 'Gray', light: '#f2f3f5', dark: '#2c2d31', swatch: '#d4d8df' },
  { id: 'tint-blue', label: 'Blue', light: '#edf3ff', dark: '#1e2c44', swatch: '#bfdbfe' },
  { id: 'tint-green', label: 'Green', light: '#eaf7f0', dark: '#1c3328', swatch: '#bbf7d0' },
  { id: 'tint-amber', label: 'Amber', light: '#fcf4e3', dark: '#382f1e', swatch: '#fde68a' },
  { id: 'tint-rose', label: 'Rose', light: '#fcecef', dark: '#3a2229', swatch: '#fecdd3' },
  { id: 'tint-violet', label: 'Violet', light: '#f3effd', dark: '#2c233f', swatch: '#ddd6fe' },
];

// Calm pastel paper (Light) + Opaque rich dark paper (Dark) — exact 1:1 main/whiteboard/palette.go
export const STICKY_TONES: Array<{
  id: string;
  label: string;
  light: string;
  dark: string;
  lightBorder: string;
  darkBorder: string;
  lightText: string;
  darkText: string;
  dot: string;
}> = [
  { id: 'sun', label: 'Sun', light: '#fdf4cf', dark: '#3c341d', lightBorder: '#e8d896', darkBorder: '#5d502b', lightText: '#3f3415', darkText: '#f5e7b5', dot: '#e8c547' },
  { id: 'mint', label: 'Mint', light: '#dff5e8', dark: '#1e362a', lightBorder: '#b2dfc6', darkBorder: '#315744', lightText: '#193b29', darkText: '#c5edd6', dot: '#4ade80' },
  { id: 'sky', label: 'Sky', light: '#e1effd', dark: '#1d2f45', lightBorder: '#b5d4f5', darkBorder: '#314f73', lightText: '#1a3454', darkText: '#c7e0fc', dot: '#60a5fa' },
  { id: 'rose', label: 'Rose', light: '#fce6ea', dark: '#3e222a', lightBorder: '#efc0c9', darkBorder: '#633743', lightText: '#4c1d28', darkText: '#f7cad3', dot: '#fb7185' },
  { id: 'sand', label: 'Sand', light: '#f3efe6', dark: '#312e29', lightBorder: '#dcd5c6', darkBorder: '#4e4941', lightText: '#332f28', darkText: '#e6dfd3', dot: '#c2b9a7' },
];

export function resolveStickyStroke(tone: string | undefined, isDark: boolean): string {
  const t = (tone || 'sun').trim().toLowerCase();
  const hit = STICKY_TONES.find((x) => x.id === t) ?? STICKY_TONES[0];
  return isDark ? hit.darkBorder : hit.lightBorder;
}

const STROKE_ALIAS_TO_ID: Record<string, string> = {
  gray: 'tint-gray',
  grey: 'tint-gray',
  slate: 'tint-gray',
  '#64748b': 'tint-gray',
  blue: 'tint-blue',
  '#336df4': 'tint-blue',
  green: 'tint-green',
  emerald: 'tint-green',
  '#10b981': 'tint-green',
  amber: 'tint-amber',
  orange: 'tint-amber',
  yellow: 'tint-amber',
  '#d97706': 'tint-amber',
  rose: 'tint-rose',
  red: 'tint-rose',
  pink: 'tint-rose',
  '#e11d48': 'tint-rose',
  violet: 'tint-violet',
  purple: 'tint-violet',
  '#7c3aed': 'tint-violet',
};

export function resolveCanvasStroke(raw: string | undefined, isDark: boolean): string {
  const s = (raw || '').trim();
  const low = s.toLowerCase();
  if (!low || low === 'ink' || low === 'default' || low === '#1f2329' || low === '#191919' || low === '#000000' || low === '#0a0a0a') {
    return isDark ? '#e5e7eb' : '#0a0a0a';
  }
  if (low === 'paper') return isDark ? '#23262e' : '#ffffff';
  const canonicalId = STROKE_ALIAS_TO_ID[low] ?? low;
  const hit = STROKE_PALETTE.find((p) => p.id === canonicalId);
  if (hit) return isDark ? hit.dark : hit.light;
  return s;
}

export function resolveCanvasFill(
  raw: string | undefined,
  tone: string | undefined,
  isSticky: boolean,
  isDark: boolean,
): string {
  if (isSticky) {
    const t = (tone || 'sun').trim().toLowerCase();
    const hit = STICKY_TONES.find((x) => x.id === t) ?? STICKY_TONES[0];
    return isDark ? hit.dark : hit.light;
  }
  const s = (raw || '').trim();
  const low = s.toLowerCase();
  if (!low || low === 'transparent' || low === 'none') return 'transparent';
  if (low === 'white' || low === '#ffffff' || low === '#fff') return isDark ? '#23262e' : '#ffffff';
  if (low === 'ink') return isDark ? '#e5e7eb' : '#0a0a0a';
  const canonicalId = STROKE_ALIAS_TO_ID[low] ?? low;
  const hit = FILL_PALETTE.find((p) => p.id === canonicalId);
  if (hit) return isDark ? hit.dark : hit.light;
  return s;
}

export function resolveElementTextColor(el: WhiteboardElement, isDark: boolean): string {
  if (el.type === 'sticky') {
    const t = (el.tone || 'sun').trim().toLowerCase();
    const hit = STICKY_TONES.find((x) => x.id === t) ?? STICKY_TONES[0];
    return isDark ? hit.darkText : hit.lightText;
  }
  return isDark ? '#f1f5f9' : '#0a0a0a';
}

export function parseScene(raw: WhiteboardScene | string | undefined): WhiteboardScene {
  if (!raw) return EMPTY_SCENE;
  if (typeof raw === 'string') {
    try {
      const p = JSON.parse(raw) as WhiteboardScene;
      return {
        version: p.version || 1,
        viewport: p.viewport || { x: 0, y: 0, zoom: 1 },
        elements: Array.isArray(p.elements) ? p.elements : [],
      };
    } catch {
      return EMPTY_SCENE;
    }
  }
  return {
    version: raw.version || 1,
    viewport: raw.viewport || { x: 0, y: 0, zoom: 1 },
    elements: Array.isArray(raw.elements) ? raw.elements : [],
  };
}

// WeakMap cache so perfect-freehand outlines are computed once per immutable element object
const penPathCache = new WeakMap<WhiteboardElement, string>();

function strokeToSvgPath(points: number[][]): string {
  if (!points.length) return '';
  const d: string[] = [`M ${points[0][0].toFixed(1)} ${points[0][1].toFixed(1)}`];
  for (let i = 1; i < points.length; i++) {
    const [x0, y0] = points[i - 1];
    const [x1, y1] = points[i];
    d.push(`Q ${x0.toFixed(1)} ${y0.toFixed(1)} ${((x0 + x1) / 2).toFixed(1)} ${((y0 + y1) / 2).toFixed(1)}`);
  }
  d.push('Z');
  return d.join(' ');
}

export function getCachedPenPath(el: WhiteboardElement): string {
  const cached = penPathCache.get(el);
  if (cached !== undefined) return cached;
  if (!el.points?.length) return '';
  const outline = getStroke(el.points, { size: (el.strokeWidth || 2) * 2.5, thinning: 0.5, smoothing: 0.5 });
  const d = strokeToSvgPath(outline);
  penPathCache.set(el, d);
  return d;
}

/* -------------------------------------------------------------------------- */
/* Magnetic Anchor Points & Bound Connector Geometry                          */
/* -------------------------------------------------------------------------- */
export type AnchorSide = 'top' | 'right' | 'bottom' | 'left' | 'center';

export function isConnectable(el: WhiteboardElement): boolean {
  return (
    el.type !== 'arrow' &&
    el.type !== 'line' &&
    el.type !== 'pen' &&
    el.type !== 'frame'
  );
}

export function getElementAnchorPoint(el: WhiteboardElement, anchor: AnchorSide): WhiteboardPoint {
  const w = Math.max(el.width || 0, 20);
  const h = Math.max(el.height || 0, 20);
  switch (anchor) {
    case 'top':
      return { x: el.x + w / 2, y: el.y };
    case 'right':
      return { x: el.x + w, y: el.y + h / 2 };
    case 'bottom':
      return { x: el.x + w / 2, y: el.y + h };
    case 'left':
      return { x: el.x, y: el.y + h / 2 };
    default:
      return { x: el.x + w / 2, y: el.y + h / 2 };
  }
}

export function findNearestAnchor(
  pt: WhiteboardPoint,
  elements: WhiteboardElement[],
  excludeId?: string,
  maxDist = 28,
): { elementId: string; anchor: AnchorSide; point: WhiteboardPoint } | null {
  const sides: AnchorSide[] = ['top', 'right', 'bottom', 'left'];
  let best: { elementId: string; anchor: AnchorSide; point: WhiteboardPoint; dist: number } | null = null;

  for (const el of elements) {
    if (el.id === excludeId || !isConnectable(el)) continue;
    for (const side of sides) {
      const p = getElementAnchorPoint(el, side);
      const dist = Math.hypot(pt.x - p.x, pt.y - p.y);
      if (dist <= maxDist && (!best || dist < best.dist)) {
        best = { elementId: el.id, anchor: side, point: p, dist };
      }
    }
  }
  return best ? { elementId: best.elementId, anchor: best.anchor, point: best.point } : null;
}

export function syncBoundConnectors(elements: WhiteboardElement[]): WhiteboardElement[] {
  const byId = new Map(elements.map((e) => [e.id, e]));
  let changed = false;
  const next = elements.map((el) => {
    if (el.type !== 'arrow' && el.type !== 'line') return el;
    let sp = el.startPoint;
    let ep = el.endPoint;
    let localChanged = false;
    if (el.startBinding?.elementId) {
      const src = byId.get(el.startBinding.elementId);
      if (src) {
        const np = getElementAnchorPoint(src, el.startBinding.anchor || 'right');
        if (!sp || Math.abs(sp.x - np.x) > 0.1 || Math.abs(sp.y - np.y) > 0.1) {
          sp = np;
          localChanged = true;
        }
      }
    }
    if (el.endBinding?.elementId) {
      const dst = byId.get(el.endBinding.elementId);
      if (dst) {
        const np = getElementAnchorPoint(dst, el.endBinding.anchor || 'left');
        if (!ep || Math.abs(ep.x - np.x) > 0.1 || Math.abs(ep.y - np.y) > 0.1) {
          ep = np;
          localChanged = true;
        }
      }
    }
    if (!localChanged) return el;
    changed = true;
    const s = sp || { x: el.x, y: el.y };
    const t = ep || { x: el.x + el.width, y: el.y + el.height };
    return {
      ...el,
      x: Math.min(s.x, t.x),
      y: Math.min(s.y, t.y),
      width: Math.abs(t.x - s.x),
      height: Math.abs(t.y - s.y),
      startPoint: s,
      endPoint: t,
    };
  });
  return changed ? next : elements;
}

function normalizeVec(dx: number, dy: number): WhiteboardPoint {
  const len = Math.hypot(dx, dy);
  if (len < 1e-6) return { x: 1, y: 0 };
  return { x: dx / len, y: dy / len };
}

export function buildArrowheadPath(tip: WhiteboardPoint, dir: WhiteboardPoint, strokeWidth = 2): string {
  const len = Math.max(9, strokeWidth * 3.8);
  const spread = Math.max(4.5, strokeWidth * 1.9);
  const bx = tip.x - dir.x * len;
  const by = tip.y - dir.y * len;
  const px = -dir.y * spread;
  const py = dir.x * spread;
  return `M ${(bx + px).toFixed(1)} ${(by + py).toFixed(1)} L ${tip.x.toFixed(1)} ${tip.y.toFixed(1)} L ${(bx - px).toFixed(1)} ${(by - py).toFixed(1)}`;
}

export function buildConnectorPath(
  start: WhiteboardPoint,
  end: WhiteboardPoint,
  routing: WhiteboardElement['routing'] = 'curved',
  startAnchor?: AnchorSide,
  endAnchor?: AnchorSide,
): { d: string; mid: WhiteboardPoint; startDir: WhiteboardPoint; endDir: WhiteboardPoint } {
  // Self-loop connector (e.g., Sequence diagram self-call or state self-transition)
  const rawDist = Math.hypot(end.x - start.x, end.y - start.y);
  if (routing === 'curved' && rawDist < 42 && Math.abs(end.x - start.x) < 20) {
    const loopW = 54;
    const c1 = { x: start.x + loopW, y: start.y - 6 };
    const c2 = { x: end.x + loopW, y: end.y + 6 };
    const mid = {
      x: 0.125 * start.x + 0.375 * c1.x + 0.375 * c2.x + 0.125 * end.x,
      y: 0.125 * start.y + 0.375 * c1.y + 0.375 * c2.y + 0.125 * end.y,
    };
    return {
      d: `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} C ${c1.x.toFixed(1)} ${c1.y.toFixed(1)}, ${c2.x.toFixed(1)} ${c2.y.toFixed(1)}, ${end.x.toFixed(1)} ${end.y.toFixed(1)}`,
      mid,
      startDir: normalizeVec(start.x - c1.x, start.y - c1.y),
      endDir: normalizeVec(end.x - c2.x, end.y - c2.y),
    };
  }

  if (routing === 'straight') {
    const endDir = normalizeVec(end.x - start.x, end.y - start.y);
    return {
      d: `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} L ${end.x.toFixed(1)} ${end.y.toFixed(1)}`,
      mid: { x: (start.x + end.x) / 2, y: (start.y + end.y) / 2 },
      startDir: { x: -endDir.x, y: -endDir.y },
      endDir,
    };
  }

  if (routing === 'orthogonal') {
    const verticalFirst =
      startAnchor === 'top' ||
      startAnchor === 'bottom' ||
      (!startAnchor && Math.abs(end.y - start.y) > Math.abs(end.x - start.x));
    const pts: WhiteboardPoint[] = verticalFirst
      ? (() => {
          const midY = (start.y + end.y) / 2;
          return [start, { x: start.x, y: midY }, { x: end.x, y: midY }, end];
        })()
      : (() => {
          const midX = (start.x + end.x) / 2;
          return [start, { x: midX, y: start.y }, { x: midX, y: end.y }, end];
        })();

    // Rounded orthogonal corners matching Go SVG renderer
    let d = `M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)}`;
    for (let i = 1; i < pts.length - 1; i++) {
      const prev = pts[i - 1];
      const cur = pts[i];
      const next = pts[i + 1];
      const d1 = Math.hypot(cur.x - prev.x, cur.y - prev.y);
      const d2 = Math.hypot(next.x - cur.x, next.y - cur.y);
      const r = Math.min(8, Math.min(d1, d2) * 0.45);
      if (r < 1 || d1 < 1e-3 || d2 < 1e-3) {
        d += ` L ${cur.x.toFixed(1)} ${cur.y.toFixed(1)}`;
      } else {
        const ix = cur.x - ((cur.x - prev.x) / d1) * r;
        const iy = cur.y - ((cur.y - prev.y) / d1) * r;
        const ox = cur.x + ((next.x - cur.x) / d2) * r;
        const oy = cur.y + ((next.y - cur.y) / d2) * r;
        d += ` L ${ix.toFixed(1)} ${iy.toFixed(1)} Q ${cur.x.toFixed(1)} ${cur.y.toFixed(1)} ${ox.toFixed(1)} ${oy.toFixed(1)}`;
      }
    }
    const last = pts[pts.length - 1];
    d += ` L ${last.x.toFixed(1)} ${last.y.toFixed(1)}`;
    const mid = verticalFirst
      ? { x: (start.x + end.x) / 2, y: (start.y + end.y) / 2 }
      : { x: (start.x + end.x) / 2, y: (start.y + end.y) / 2 };
    const startDir = normalizeVec(pts[0].x - pts[1].x, pts[0].y - pts[1].y);
    const endDir = normalizeVec(pts[pts.length - 1].x - pts[pts.length - 2].x, pts[pts.length - 1].y - pts[pts.length - 2].y);
    return { d, mid, startDir, endDir };
  }

  // Smooth cubic bezier guided by anchor tangent when bound
  const dist = Math.max(40, Math.min(180, rawDist * 0.45));
  const offsetFor = (pt: WhiteboardPoint, side: AnchorSide | undefined, fallbackDx: number, fallbackDy: number) => {
    if (side === 'top') return { x: pt.x, y: pt.y - dist };
    if (side === 'bottom') return { x: pt.x, y: pt.y + dist };
    if (side === 'left') return { x: pt.x - dist, y: pt.y };
    if (side === 'right') return { x: pt.x + dist, y: pt.y };
    return { x: pt.x + fallbackDx, y: pt.y + fallbackDy };
  };
  const dx = (end.x - start.x) * 0.45;
  const dy = (end.y - start.y) * 0.15;
  const c1 = offsetFor(start, startAnchor, dx, dy);
  const c2 = offsetFor(end, endAnchor, -dx, -dy);
  const mid = {
    x: 0.125 * start.x + 0.375 * c1.x + 0.375 * c2.x + 0.125 * end.x,
    y: 0.125 * start.y + 0.375 * c1.y + 0.375 * c2.y + 0.125 * end.y,
  };
  return {
    d: `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} C ${c1.x.toFixed(1)} ${c1.y.toFixed(1)}, ${c2.x.toFixed(1)} ${c2.y.toFixed(1)}, ${end.x.toFixed(1)} ${end.y.toFixed(1)}`,
    mid,
    startDir: normalizeVec(start.x - c1.x, start.y - c1.y),
    endDir: normalizeVec(end.x - c2.x, end.y - c2.y),
  };
}

/* -------------------------------------------------------------------------- */
/* Bounds, Hit-Testing, Marquee & Multi-line SVG Text Wrapping                */
/* -------------------------------------------------------------------------- */
export interface RectBox {
  x: number;
  y: number;
  width: number;
  height: number;
}

export function getElementBounds(el: WhiteboardElement): RectBox {
  if (el.type === 'arrow' || el.type === 'line') {
    const s = el.startPoint || { x: el.x, y: el.y };
    const t = el.endPoint || { x: el.x + el.width, y: el.y + el.height };
    const minX = Math.min(s.x, t.x);
    const minY = Math.min(s.y, t.y);
    return { x: minX, y: minY, width: Math.max(8, Math.abs(t.x - s.x)), height: Math.max(8, Math.abs(t.y - s.y)) };
  }
  if (el.type === 'pen' && el.points && el.points.length > 0) {
    let minX = Infinity;
    let minY = Infinity;
    let maxX = -Infinity;
    let maxY = -Infinity;
    for (const p of el.points) {
      const px = el.x + p[0];
      const py = el.y + p[1];
      if (px < minX) minX = px;
      if (py < minY) minY = py;
      if (px > maxX) maxX = px;
      if (py > maxY) maxY = py;
    }
    return { x: minX, y: minY, width: Math.max(12, maxX - minX), height: Math.max(12, maxY - minY) };
  }
  return {
    x: el.x,
    y: el.y,
    width: Math.max(el.width || (el.type === 'noteCard' || el.type === 'notecard' ? 240 : 120), 20),
    height: Math.max(el.height || (el.type === 'noteCard' || el.type === 'notecard' ? 120 : 40), 20),
  };
}

export function rectsIntersect(a: RectBox, b: RectBox): boolean {
  return a.x <= b.x + b.width && a.x + a.width >= b.x && a.y <= b.y + b.height && a.y + a.height >= b.y;
}

export function hitTestElement(pt: WhiteboardPoint, el: WhiteboardElement, pad = 6): boolean {
  if (el.type === 'arrow' || el.type === 'line') {
    const s = el.startPoint || { x: el.x, y: el.y };
    const t = el.endPoint || { x: el.x + el.width, y: el.y + el.height };
    const dx = t.x - s.x;
    const dy = t.y - s.y;
    const lenSq = dx * dx + dy * dy;
    const u = lenSq === 0 ? 0 : Math.max(0, Math.min(1, ((pt.x - s.x) * dx + (pt.y - s.y) * dy) / lenSq));
    const projX = s.x + u * dx;
    const projY = s.y + u * dy;
    return Math.hypot(pt.x - projX, pt.y - projY) <= Math.max(10, pad);
  }
  const b = getElementBounds(el);
  return pt.x >= b.x - pad && pt.x <= b.x + b.width + pad && pt.y >= b.y - pad && pt.y <= b.y + b.height + pad;
}

export function approxCharWidth(ch: string, fontSize = 14): number {
  const code = ch.codePointAt(0) ?? 65;
  // CJK / Hangul / Fullwidth symbols occupy ~1.05em
  if (code >= 0x2e80) return fontSize * 1.05;
  if (' il1.,/:;|!()[]'.includes(ch)) return fontSize * 0.38;
  if ('mwMW@#%&'.includes(ch)) return fontSize * 0.78;
  return fontSize * 0.58;
}

export function measureApproxTextWidth(text: string, fontSize = 14): number {
  let w = 0;
  for (const ch of text) w += approxCharWidth(ch, fontSize);
  return w;
}

export function wrapSvgText(text: string, maxWidth: number, fontSize = 14): string[] {
  if (!text) return [];
  const budget = Math.max(fontSize * 3, maxWidth - 20);
  const lines: string[] = [];

  for (const para of text.split('\n')) {
    if (!para) {
      lines.push('');
      continue;
    }
    let cur = '';
    let curW = 0;
    const pushLongToken = (token: string) => {
      for (const ch of token) {
        const cw = approxCharWidth(ch, fontSize);
        if (cur && curW + cw > budget) {
          lines.push(cur.trimEnd());
          cur = ch === ' ' ? '' : ch;
          curW = ch === ' ' ? 0 : cw;
        } else {
          cur += ch;
          curW += cw;
        }
      }
    };

    for (const token of para.split(/(\s+)/)) {
      if (!token) continue;
      const tw = measureApproxTextWidth(token, fontSize);
      if (curW + tw <= budget) {
        cur += token;
        curW += tw;
      } else if (tw > budget) {
        // Long CJK phrase or unbroken identifier: wrap cleanly at glyph boundary
        pushLongToken(token);
      } else {
        if (cur.trim()) lines.push(cur.trimEnd());
        cur = token.trimStart();
        curW = measureApproxTextWidth(cur, fontSize);
      }
    }
    if (cur) lines.push(cur.trimEnd());
  }
  return lines;
}

/* -------------------------------------------------------------------------- */
/* Multi-Selection Union Bounds, Alignment & Distribution                     */
/* -------------------------------------------------------------------------- */
export type AlignMode = 'left' | 'centerX' | 'right' | 'top' | 'centerY' | 'bottom';

export function getSelectionBounds(elements: WhiteboardElement[], selectedIds: Set<string>): RectBox | null {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  let count = 0;
  for (const el of elements) {
    if (!selectedIds.has(el.id)) continue;
    const b = getElementBounds(el);
    if (b.x < minX) minX = b.x;
    if (b.y < minY) minY = b.y;
    if (b.x + b.width > maxX) maxX = b.x + b.width;
    if (b.y + b.height > maxY) maxY = b.y + b.height;
    count++;
  }
  if (count === 0) return null;
  return { x: minX, y: minY, width: Math.max(1, maxX - minX), height: Math.max(1, maxY - minY) };
}

export function alignElements(
  elements: WhiteboardElement[],
  selectedIds: Set<string>,
  mode: AlignMode,
): WhiteboardElement[] {
  const targets = elements.filter((e) => selectedIds.has(e.id) && !e.locked && e.type !== 'arrow' && e.type !== 'line');
  if (targets.length < 2) return elements;
  const boxes = targets.map((el) => ({ el, b: getElementBounds(el) }));
  const minX = Math.min(...boxes.map((x) => x.b.x));
  const maxX = Math.max(...boxes.map((x) => x.b.x + x.b.width));
  const midX = (minX + maxX) / 2;
  const minY = Math.min(...boxes.map((x) => x.b.y));
  const maxY = Math.max(...boxes.map((x) => x.b.y + x.b.height));
  const midY = (minY + maxY) / 2;

  const deltaById = new Map<string, { dx: number; dy: number }>();
  for (const { el, b } of boxes) {
    let dx = 0;
    let dy = 0;
    if (mode === 'left') dx = minX - b.x;
    else if (mode === 'right') dx = maxX - (b.x + b.width);
    else if (mode === 'centerX') dx = midX - (b.x + b.width / 2);
    else if (mode === 'top') dy = minY - b.y;
    else if (mode === 'bottom') dy = maxY - (b.y + b.height);
    else if (mode === 'centerY') dy = midY - (b.y + b.height / 2);
    deltaById.set(el.id, { dx: Math.round(dx), dy: Math.round(dy) });
  }

  const moved = elements.map((el) => {
    const d = deltaById.get(el.id);
    if (!d || (d.dx === 0 && d.dy === 0)) return el;
    return { ...el, x: el.x + d.dx, y: el.y + d.dy };
  });
  return syncBoundConnectors(moved);
}

export function distributeElements(
  elements: WhiteboardElement[],
  selectedIds: Set<string>,
  axis: 'horizontal' | 'vertical',
): WhiteboardElement[] {
  const targets = elements.filter((e) => selectedIds.has(e.id) && !e.locked && e.type !== 'arrow' && e.type !== 'line');
  if (targets.length < 3) return elements;
  const boxes = targets.map((el) => ({ el, b: getElementBounds(el) }));
  boxes.sort((a, c) => (axis === 'horizontal' ? a.b.x - c.b.x : a.b.y - c.b.y));

  const first = boxes[0].b;
  const last = boxes[boxes.length - 1].b;
  const totalSpan = axis === 'horizontal' ? last.x + last.width - first.x : last.y + last.height - first.y;
  const totalSize = boxes.reduce((acc, x) => acc + (axis === 'horizontal' ? x.b.width : x.b.height), 0);
  const gap = (totalSpan - totalSize) / (boxes.length - 1);

  const deltaById = new Map<string, { dx: number; dy: number }>();
  let cursor = axis === 'horizontal' ? first.x : first.y;
  for (const { el, b } of boxes) {
    if (axis === 'horizontal') {
      deltaById.set(el.id, { dx: Math.round(cursor - b.x), dy: 0 });
      cursor += b.width + gap;
    } else {
      deltaById.set(el.id, { dx: 0, dy: Math.round(cursor - b.y) });
      cursor += b.height + gap;
    }
  }

  const moved = elements.map((el) => {
    const d = deltaById.get(el.id);
    if (!d || (d.dx === 0 && d.dy === 0)) return el;
    return { ...el, x: el.x + d.dx, y: el.y + d.dy };
  });
  return syncBoundConnectors(moved);
}

export function isLikelyMermaidSource(raw: string): boolean {
  const cleaned = raw.trim().replace(/^```mermaid\s*\n?/i, '').replace(/```\s*$/, '').trim();
  const lines = cleaned
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith('%%'));
  let i = 0;
  if (lines[0] === '---') {
    i = 1;
    while (i < lines.length && lines[i] !== '---') i++;
    i++;
  }
  const head = (lines[i] || '').toLowerCase();
  return /^(flowchart|graph|sequencediagram|statediagram(-v2)?|classdiagram|erdiagram|mindmap)\b/.test(head);
}

/* -------------------------------------------------------------------------- */
/* Sugiyama DAG Layered Auto-Layout (⇧⌘A)                                     */
/* -------------------------------------------------------------------------- */
export function autoLayoutElements(
  elements: WhiteboardElement[],
  targetIds?: Set<string>,
): WhiteboardElement[] {
  const candidates = elements.filter(
    (el) => isConnectable(el) && !el.locked && (!targetIds || targetIds.size === 0 || targetIds.has(el.id)),
  );
  if (candidates.length < 2) return elements;

  const idSet = new Set(candidates.map((c) => c.id));
  const adj = new Map<string, string[]>();
  const inDeg = new Map<string, number>();
  for (const c of candidates) {
    adj.set(c.id, []);
    inDeg.set(c.id, 0);
  }

  for (const el of elements) {
    if (el.type !== 'arrow' && el.type !== 'line') continue;
    const fromId = el.startBinding?.elementId;
    const toId = el.endBinding?.elementId;
    if (fromId && toId && idSet.has(fromId) && idSet.has(toId) && fromId !== toId) {
      adj.get(fromId)!.push(toId);
      inDeg.set(toId, (inDeg.get(toId) || 0) + 1);
    }
  }

  // Assign layers via Kahn's BFS (gracefully breaking cycles)
  const layerMap = new Map<string, number>();
  const queue: string[] = [];
  for (const [id, deg] of inDeg.entries()) {
    if (deg === 0) {
      layerMap.set(id, 0);
      queue.push(id);
    }
  }
  if (queue.length === 0) {
    layerMap.set(candidates[0].id, 0);
    queue.push(candidates[0].id);
  }

  const visited = new Set<string>();
  while (queue.length > 0) {
    const u = queue.shift()!;
    if (visited.has(u)) continue;
    visited.add(u);
    const l = layerMap.get(u) ?? 0;
    for (const v of adj.get(u) || []) {
      const prev = layerMap.get(v) ?? -1;
      if (l + 1 > prev) layerMap.set(v, l + 1);
      if (!visited.has(v)) queue.push(v);
    }
  }
  // Place disconnected nodes in a clean grid row at bottom
  let maxLayer = 0;
  for (const l of layerMap.values()) if (l > maxLayer) maxLayer = l;
  for (const c of candidates) {
    if (!layerMap.has(c.id)) layerMap.set(c.id, 0);
  }

  const layers = new Map<number, WhiteboardElement[]>();
  for (const c of candidates) {
    const l = layerMap.get(c.id) ?? 0;
    const arr = layers.get(l) || [];
    arr.push(c);
    layers.set(l, arr);
  }

  // Keep origin near existing top-left so canvas doesn't jump away
  const originX = Math.min(...candidates.map((c) => c.x));
  const originY = Math.min(...candidates.map((c) => c.y));
  const gapX = 96;
  const gapY = 44;

  const newPos = new Map<string, { x: number; y: number }>();
  let curX = originX;
  const sortedLayerKeys = Array.from(layers.keys()).sort((a, b) => a - b);

  for (const lk of sortedLayerKeys) {
    const col = layers.get(lk)!;
    // Sort column by existing Y to minimize crossings
    col.sort((a, b) => a.y - b.y);
    let colMaxW = 140;
    let curY = originY;
    for (const el of col) {
      const b = getElementBounds(el);
      newPos.set(el.id, { x: Math.round(curX), y: Math.round(curY) });
      curY += b.height + gapY;
      if (b.width > colMaxW) colMaxW = b.width;
    }
    curX += colMaxW + gapX;
  }

  const moved = elements.map((el) => {
    const pos = newPos.get(el.id);
    if (!pos) return el;
    return { ...el, x: pos.x, y: pos.y };
  });

  // Update arrows between laid-out nodes to right->left anchors cleanly
  const byId = new Map(moved.map((e) => [e.id, e]));
  const reanchored = moved.map((el) => {
    if ((el.type === 'arrow' || el.type === 'line') && el.startBinding?.elementId && el.endBinding?.elementId) {
      const src = byId.get(el.startBinding.elementId);
      const dst = byId.get(el.endBinding.elementId);
      if (src && dst && idSet.has(src.id) && idSet.has(dst.id)) {
        const startBinding: WhiteboardArrowBinding = { elementId: src.id, anchor: dst.x >= src.x ? 'right' : 'left' };
        const endBinding: WhiteboardArrowBinding = { elementId: dst.id, anchor: dst.x >= src.x ? 'left' : 'right' };
        return { ...el, startBinding, endBinding };
      }
    }
    return el;
  });

  return syncBoundConnectors(reanchored);
}

/* -------------------------------------------------------------------------- */
/* Dark-mode SVG Thumbnail Adaptation (1:1 mygo-0.1.1 homeWhiteboardDark)     */
/* -------------------------------------------------------------------------- */
const DARK_SVG_HEX: Record<string, string> = {
  // Ink & dark text -> crisp light ink (includes Go default #1f2329!)
  '#000': '#f1f5f9',
  '#000000': '#f1f5f9',
  '#0a0a0a': '#f1f5f9',
  '#171717': '#f1f5f9',
  '#191919': '#f1f5f9',
  '#1f2329': '#f1f5f9',
  '#1f2225': '#e2e8f0',
  '#1e293b': '#e2e8f0',
  '#111827': '#f1f5f9',
  '#0f172a': '#e2e8f0',
  '#3f3415': '#f5e7b5',
  '#193b29': '#c5edd6',
  '#1a3454': '#c7e0fc',
  '#4c1d28': '#f7cad3',
  '#332f28': '#e6dfd3',
  '#52525b': '#9ca3af',
  '#6b7280': '#a1a1aa',
  '#737373': '#a1a1aa',
  '#787f8a': '#94a3b8',
  '#64748b': '#94a3b8',
  // Neutral borders & light paper fills
  '#cbd5e1': '#3b4760',
  '#d4d4d8': '#3f485e',
  '#dcdcdc': '#3f485e',
  '#e2e8f0': '#334155',
  '#e4e4e7': '#2d374c',
  '#e5e5e5': '#334155',
  '#f3f4f6': '#242d40',
  '#e8d896': '#5d502b',
  '#b2dfc6': '#315744',
  '#b5d4f5': '#314f73',
  '#efc0c9': '#633743',
  '#dcd5c6': '#4e4941',
  // Canvas FILL_PALETTE + STICKY_TONES + Tailwind pastel fills -> calm dark surfaces
  '#edf3ff': '#1e2c44',
  '#eaf7f0': '#1c3328',
  '#fcf4e3': '#382f1e',
  '#fcecef': '#3a2229',
  '#f3effd': '#2c233f',
  '#f2f3f5': '#283042',
  '#fdf4cf': '#3c341d',
  '#dff5e8': '#1e362a',
  '#e1effd': '#1d2f45',
  '#fce6ea': '#3e222a',
  '#f3efe6': '#312e29',
  '#dbeafe': '#1e3a5f',
  '#eff6ff': '#1a2f4d',
  '#dcfce7': '#163d2d',
  '#ecfdf5': '#143528',
  '#fef3c7': '#473618',
  '#fef9c3': '#453816',
  '#fce7f3': '#4a1d35',
  '#ffe4e6': '#4c1d28',
  '#f3e8ff': '#332254',
  '#ede9fe': '#2d214a',
  '#f4f4f5': '#242d40',
  // Accent strokes lifted for dark contrast
  '#336df4': '#60a5fa',
  '#3b82f6': '#60a5fa',
  '#2563eb': '#60a5fa',
  '#10b981': '#34d399',
  '#16a34a': '#4ade80',
  '#d97706': '#fbbf24',
  '#e11d48': '#fb7185',
  '#dc2626': '#f87171',
  '#7c3aed': '#a78bfa',
};

const DARK_SVG_FILL_PAPER: Record<string, string> = {
  '#ffffff': '#1e273b',
  '#fff': '#1e273b',
  '#fafafa': '#1e273b',
  '#f8fafc': '#1e273b',
  '#f8f8f7': '#19191b',
  '#f1f5f9': '#242e42',
};

export function adaptSvgForDarkMode(svg: string, isDark: boolean): string {
  if (!isDark || !svg) return svg;
  // Single-pass replacement prevents cascading double-mapping (e.g. #1f2329 -> #f1f5f9 -> #242e42).
  return svg
    .replace(
      /(fill|stroke)="(#[0-9a-f]{3,6})"/gi,
      (m, attr: string, hex: string) => {
        const low = hex.toLowerCase();
        if (attr.toLowerCase() === 'fill' && DARK_SVG_FILL_PAPER[low]) {
          return `${attr}="${DARK_SVG_FILL_PAPER[low]}"`;
        }
        const mapped = DARK_SVG_HEX[low];
        return mapped ? `${attr}="${mapped}"` : m;
      },
    )
    .replace(/fill="rgba\(\s*255\s*,\s*255\s*,\s*255\s*,\s*[\d.]+\s*\)"/gi, 'fill="rgba(38,44,58,0.42)"')
    .replace(/fill="rgba\(\s*15\s*,\s*23\s*,\s*42\s*,\s*0\.0[68]\s*\)"/gi, 'fill="rgba(0,0,0,0.32)"');
}

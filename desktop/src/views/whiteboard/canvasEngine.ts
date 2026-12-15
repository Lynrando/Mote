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

export function resolveCanvasStroke(raw: string | undefined, isDark: boolean): string {
  const s = (raw || '').trim();
  if (!s || s === 'ink') return isDark ? '#e5e7eb' : '#0a0a0a';
  if (s === 'paper') return isDark ? '#23262e' : '#ffffff';
  const hit = STROKE_PALETTE.find((p) => p.id === s);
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
  if (!s || s === 'transparent' || s === 'none') return 'transparent';
  if (s === 'ink') return isDark ? '#e5e7eb' : '#0a0a0a';
  const hit = FILL_PALETTE.find((p) => p.id === s);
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

export function buildConnectorPath(
  start: WhiteboardPoint,
  end: WhiteboardPoint,
  routing: WhiteboardElement['routing'] = 'curved',
  startAnchor?: AnchorSide,
  endAnchor?: AnchorSide,
): { d: string; mid: WhiteboardPoint } {
  if (routing === 'straight') {
    return {
      d: `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} L ${end.x.toFixed(1)} ${end.y.toFixed(1)}`,
      mid: { x: (start.x + end.x) / 2, y: (start.y + end.y) / 2 },
    };
  }
  if (routing === 'orthogonal') {
    const midX = (start.x + end.x) / 2;
    return {
      d: `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} L ${midX.toFixed(1)} ${start.y.toFixed(1)} L ${midX.toFixed(1)} ${end.y.toFixed(1)} L ${end.x.toFixed(1)} ${end.y.toFixed(1)}`,
      mid: { x: midX, y: (start.y + end.y) / 2 },
    };
  }
  // Smooth cubic bezier guided by anchor tangent when bound
  const dist = Math.max(40, Math.min(180, Math.hypot(end.x - start.x, end.y - start.y) * 0.45));
  const offsetFor = (pt: WhiteboardPoint, side: AnchorSide | undefined, fallbackDx: number) => {
    if (side === 'top') return { x: pt.x, y: pt.y - dist };
    if (side === 'bottom') return { x: pt.x, y: pt.y + dist };
    if (side === 'left') return { x: pt.x - dist, y: pt.y };
    if (side === 'right') return { x: pt.x + dist, y: pt.y };
    return { x: pt.x + fallbackDx, y: pt.y };
  };
  const dx = (end.x - start.x) * 0.45;
  const c1 = offsetFor(start, startAnchor, dx);
  const c2 = offsetFor(end, endAnchor, -dx);
  const mid = {
    x: 0.125 * start.x + 0.375 * c1.x + 0.375 * c2.x + 0.125 * end.x,
    y: 0.125 * start.y + 0.375 * c1.y + 0.375 * c2.y + 0.125 * end.y,
  };
  return {
    d: `M ${start.x.toFixed(1)} ${start.y.toFixed(1)} C ${c1.x.toFixed(1)} ${c1.y.toFixed(1)}, ${c2.x.toFixed(1)} ${c2.y.toFixed(1)}, ${end.x.toFixed(1)} ${end.y.toFixed(1)}`,
    mid,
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

export function wrapSvgText(text: string, maxWidth: number, fontSize = 14): string[] {
  if (!text) return [];
  const approxCharW = fontSize * 0.58;
  const maxChars = Math.max(6, Math.floor((maxWidth - 20) / approxCharW));
  const lines: string[] = [];
  for (const para of text.split('\n')) {
    if (!para) {
      lines.push('');
      continue;
    }
    let cur = '';
    for (const token of para.split(/(\s+)/)) {
      if ((cur + token).length <= maxChars) {
        cur += token;
      } else {
        if (cur.trim()) lines.push(cur.trimEnd());
        if (token.length > maxChars) {
          // Break long CJK / unspaced strings cleanly
          for (let i = 0; i < token.length; i += maxChars) {
            const chunk = token.slice(i, i + maxChars);
            if (i + maxChars < token.length) lines.push(chunk);
            else cur = chunk;
          }
        } else {
          cur = token.trimStart();
        }
      }
    }
    if (cur) lines.push(cur.trimEnd());
  }
  return lines;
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
  // Ink & dark text -> soft light ink
  '#0a0a0a': '#e5e7eb',
  '#171717': '#e5e7eb',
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
  '#737373': '#a1a1aa',
  '#64748b': '#94a3b8',
  // Neutral borders & light paper fills
  '#cbd5e1': '#3b4760',
  '#d4d4d8': '#3f485e',
  '#e2e8f0': '#334155',
  '#e4e4e7': '#2d374c',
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
  '#f1f5f9': '#242e42',
};

export function adaptSvgForDarkMode(svg: string, isDark: boolean): string {
  if (!isDark || !svg) return svg;
  // Single-pass replacement prevents cascading double-mapping (e.g. #1f2225 -> #e2e8f0 -> #334155).
  return svg
    .replace(/fill="(#[0-9a-f]{3,6})"/gi, (m, hex: string) => {
      const low = hex.toLowerCase();
      if (DARK_SVG_FILL_PAPER[low]) return `fill="${DARK_SVG_FILL_PAPER[low]}"`;
      if (DARK_SVG_HEX[low]) return `fill="${DARK_SVG_HEX[low]}"`;
      return m;
    })
    .replace(/(?<!fill=")(#[0-9a-f]{6})\b/gi, (m, hex: string) => DARK_SVG_HEX[hex.toLowerCase()] ?? m);
}

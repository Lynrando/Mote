import { getStroke } from 'perfect-freehand';
import {
  GRID_SIZE,
  MAX_ZOOM,
  MIN_ZOOM,
  type AnchorPosition,
  type ConnectorElement,
  type FrameElement,
  type PenPoint,
  type Point,
  type RectBounds,
  type ViewportState,
  type WhiteboardElement,
} from './types';

export type ResizeHandle = 'nw' | 'n' | 'ne' | 'e' | 'se' | 's' | 'sw' | 'w';

export interface AnchorHit {
  elementId: string;
  anchor: AnchorPosition;
  point: Point;
  distance: number;
}

export interface AlignmentGuide {
  orientation: 'vertical' | 'horizontal';
  position: number;
  start: number;
  end: number;
}

export function clampZoom(zoom: number): number {
  if (!Number.isFinite(zoom)) return 1;
  return Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, zoom));
}

export function snapToGrid(value: number, enabled: boolean, grid = GRID_SIZE): number {
  if (!enabled) return value;
  return Math.round(value / grid) * grid;
}

export function screenToCanvas(
  screenPt: Point,
  viewport: ViewportState,
  containerRect: { left: number; top: number },
): Point {
  return {
    x: (screenPt.x - containerRect.left - viewport.x) / viewport.zoom,
    y: (screenPt.y - containerRect.top - viewport.y) / viewport.zoom,
  };
}

export function canvasToScreen(
  canvasPt: Point,
  viewport: ViewportState,
  containerRect: { left: number; top: number },
): Point {
  return {
    x: canvasPt.x * viewport.zoom + viewport.x + containerRect.left,
    y: canvasPt.y * viewport.zoom + viewport.y + containerRect.top,
  };
}

export function zoomAroundPoint(
  viewport: ViewportState,
  nextZoomRaw: number,
  screenPt: Point,
  containerRect: { left: number; top: number },
): ViewportState {
  const nextZoom = clampZoom(nextZoomRaw);
  const localX = screenPt.x - containerRect.left;
  const localY = screenPt.y - containerRect.top;
  const canvasX = (localX - viewport.x) / viewport.zoom;
  const canvasY = (localY - viewport.y) / viewport.zoom;
  return {
    x: localX - canvasX * nextZoom,
    y: localY - canvasY * nextZoom,
    zoom: nextZoom,
  };
}

export function isBindableElement(el: WhiteboardElement): boolean {
  return (
    el.type === 'rect' ||
    el.type === 'ellipse' ||
    el.type === 'diamond' ||
    el.type === 'sticky' ||
    el.type === 'frame' ||
    el.type === 'image' ||
    el.type === 'noteCard'
  );
}

export function getElementAnchorPoint(el: WhiteboardElement, anchor: AnchorPosition): Point {
  const cx = el.x + el.width / 2;
  const cy = el.y + el.height / 2;
  switch (anchor) {
    case 'top':
      return { x: cx, y: el.y };
    case 'right':
      return { x: el.x + el.width, y: cy };
    case 'bottom':
      return { x: cx, y: el.y + el.height };
    case 'left':
      return { x: el.x, y: cy };
    case 'center':
    default:
      return { x: cx, y: cy };
  }
}

export function getElementAnchors(
  el: WhiteboardElement,
): Array<{ anchor: AnchorPosition; point: Point }> {
  const anchors: AnchorPosition[] = ['top', 'right', 'bottom', 'left', 'center'];
  return anchors.map((anchor) => ({ anchor, point: getElementAnchorPoint(el, anchor) }));
}

export function distanceBetween(a: Point, b: Point): number {
  return Math.hypot(a.x - b.x, a.y - b.y);
}

export function findNearestAnchor(
  point: Point,
  elements: WhiteboardElement[],
  opts?: { excludeIds?: Set<string>; threshold?: number },
): AnchorHit | null {
  const threshold = opts?.threshold ?? 22;
  const excludeIds = opts?.excludeIds;
  let best: AnchorHit | null = null;

  for (let i = elements.length - 1; i >= 0; i -= 1) {
    const el = elements[i]!;
    if (!isBindableElement(el)) continue;
    if (excludeIds?.has(el.id)) continue;

    // Quick reject with expanded bounds
    if (
      point.x < el.x - threshold ||
      point.x > el.x + el.width + threshold ||
      point.y < el.y - threshold ||
      point.y > el.y + el.height + threshold
    ) {
      continue;
    }

    for (const candidate of getElementAnchors(el)) {
      const dist = distanceBetween(point, candidate.point);
      if (dist <= threshold && (!best || dist < best.distance)) {
        best = {
          elementId: el.id,
          anchor: candidate.anchor,
          point: candidate.point,
          distance: dist,
        };
      }
    }
  }

  return best;
}

export function computeConnectorBounds(start: Point, end: Point): RectBounds {
  const minX = Math.min(start.x, end.x);
  const minY = Math.min(start.y, end.y);
  const maxX = Math.max(start.x, end.x);
  const maxY = Math.max(start.y, end.y);
  return {
    x: minX,
    y: minY,
    width: Math.max(1, maxX - minX),
    height: Math.max(1, maxY - minY),
  };
}

export function resolveConnectorEndpoints(
  connector: ConnectorElement,
  elementsById: Map<string, WhiteboardElement>,
): { start: Point; end: Point } {
  let start = connector.startPoint;
  let end = connector.endPoint;

  if (connector.startBinding) {
    const target = elementsById.get(connector.startBinding.elementId);
    if (target) {
      start = getElementAnchorPoint(target, connector.startBinding.anchor);
    }
  }
  if (connector.endBinding) {
    const target = elementsById.get(connector.endBinding.elementId);
    if (target) {
      end = getElementAnchorPoint(target, connector.endBinding.anchor);
    }
  }
  return { start, end };
}

/**
 * Keeps all bound connector endpoints & bounding boxes synchronized whenever referenced
 * nodes move or resize. Also clears dangling bindings if a referenced element was deleted.
 */
export function syncBoundConnectors(elements: WhiteboardElement[]): WhiteboardElement[] {
  const byId = new Map<string, WhiteboardElement>();
  for (const el of elements) byId.set(el.id, el);

  let changed = false;
  const next = elements.map((el) => {
    if (el.type !== 'arrow' && el.type !== 'line') return el;

    let startBinding = el.startBinding;
    let endBinding = el.endBinding;
    let startPoint = el.startPoint;
    let endPoint = el.endPoint;
    let dirty = false;

    if (startBinding) {
      const target = byId.get(startBinding.elementId);
      if (!target) {
        startBinding = null;
        dirty = true;
      } else {
        const pt = getElementAnchorPoint(target, startBinding.anchor);
        if (pt.x !== startPoint.x || pt.y !== startPoint.y) {
          startPoint = pt;
          dirty = true;
        }
      }
    }

    if (endBinding) {
      const target = byId.get(endBinding.elementId);
      if (!target) {
        endBinding = null;
        dirty = true;
      } else {
        const pt = getElementAnchorPoint(target, endBinding.anchor);
        if (pt.x !== endPoint.x || pt.y !== endPoint.y) {
          endPoint = pt;
          dirty = true;
        }
      }
    }

    if (!dirty) return el;
    changed = true;
    const bounds = computeConnectorBounds(startPoint, endPoint);
    return {
      ...el,
      ...bounds,
      startPoint,
      endPoint,
      startBinding,
      endBinding,
    };
  });

  return changed ? next : elements;
}

export interface ConnectorPathGeometry {
  d: string;
  start: Point;
  end: Point;
  midpoint: Point;
  startAngle: number;
  endAngle: number;
}

function anchorNormal(anchor: AnchorPosition | undefined): Point {
  switch (anchor) {
    case 'top':
      return { x: 0, y: -1 };
    case 'right':
      return { x: 1, y: 0 };
    case 'bottom':
      return { x: 0, y: 1 };
    case 'left':
      return { x: -1, y: 0 };
    default:
      return { x: 0, y: 0 };
  }
}

export function getConnectorPath(
  connector: ConnectorElement,
  elementsById: Map<string, WhiteboardElement>,
): ConnectorPathGeometry {
  const { start, end } = resolveConnectorEndpoints(connector, elementsById);
  const dx = end.x - start.x;
  const dy = end.y - start.y;
  const dist = Math.hypot(dx, dy);

  if (connector.routing === 'curved' && dist > 4) {
    const offset = Math.min(140, Math.max(36, dist * 0.35));
    const n1 = anchorNormal(connector.startBinding?.anchor);
    const n2 = anchorNormal(connector.endBinding?.anchor);

    let c1: Point;
    let c2: Point;
    if (n1.x !== 0 || n1.y !== 0 || n2.x !== 0 || n2.y !== 0) {
      c1 =
        n1.x !== 0 || n1.y !== 0
          ? { x: start.x + n1.x * offset, y: start.y + n1.y * offset }
          : { x: start.x + dx * 0.35, y: start.y };
      c2 =
        n2.x !== 0 || n2.y !== 0
          ? { x: end.x + n2.x * offset, y: end.y + n2.y * offset }
          : { x: end.x - dx * 0.35, y: end.y };
    } else {
      // Smooth S-curve biased toward primary axis
      if (Math.abs(dx) >= Math.abs(dy)) {
        c1 = { x: start.x + dx * 0.45, y: start.y };
        c2 = { x: end.x - dx * 0.45, y: end.y };
      } else {
        c1 = { x: start.x, y: start.y + dy * 0.45 };
        c2 = { x: end.x, y: end.y - dy * 0.45 };
      }
    }

    // Cubic bezier midpoint at t = 0.5
    const midpoint: Point = {
      x: 0.125 * start.x + 0.375 * c1.x + 0.375 * c2.x + 0.125 * end.x,
      y: 0.125 * start.y + 0.375 * c1.y + 0.375 * c2.y + 0.125 * end.y,
    };
    const endAngle = Math.atan2(end.y - c2.y, end.x - c2.x);
    const startAngle = Math.atan2(start.y - c1.y, start.x - c1.x);

    return {
      d: `M ${start.x.toFixed(2)} ${start.y.toFixed(2)} C ${c1.x.toFixed(2)} ${c1.y.toFixed(2)}, ${c2.x.toFixed(2)} ${c2.y.toFixed(2)}, ${end.x.toFixed(2)} ${end.y.toFixed(2)}`,
      start,
      end,
      midpoint,
      startAngle,
      endAngle,
    };
  }

  const endAngle = Math.atan2(dy, dx);
  const startAngle = Math.atan2(-dy, -dx);
  return {
    d: `M ${start.x.toFixed(2)} ${start.y.toFixed(2)} L ${end.x.toFixed(2)} ${end.y.toFixed(2)}`,
    start,
    end,
    midpoint: { x: (start.x + end.x) / 2, y: (start.y + end.y) / 2 },
    startAngle,
    endAngle,
  };
}

export function getArrowheadPoints(tip: Point, angle: number, size = 11): string {
  const spread = Math.PI / 6.5;
  const p1x = tip.x - size * Math.cos(angle - spread);
  const p1y = tip.y - size * Math.sin(angle - spread);
  const p2x = tip.x - size * Math.cos(angle + spread);
  const p2y = tip.y - size * Math.sin(angle + spread);
  return `${p1x.toFixed(2)},${p1y.toFixed(2)} ${tip.x.toFixed(2)},${tip.y.toFixed(2)} ${p2x.toFixed(2)},${p2y.toFixed(2)}`;
}

export function getElementBounds(
  el: WhiteboardElement,
  elementsById?: Map<string, WhiteboardElement>,
): RectBounds {
  if (el.type === 'arrow' || el.type === 'line') {
    const { start, end } = elementsById
      ? resolveConnectorEndpoints(el, elementsById)
      : { start: el.startPoint, end: el.endPoint };
    return computeConnectorBounds(start, end);
  }
  return { x: el.x, y: el.y, width: el.width, height: el.height };
}

export function getSelectionBounds(
  elements: WhiteboardElement[],
  elementsById?: Map<string, WhiteboardElement>,
): RectBounds | null {
  if (elements.length === 0) return null;
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const el of elements) {
    const b = getElementBounds(el, elementsById);
    if (b.x < minX) minX = b.x;
    if (b.y < minY) minY = b.y;
    if (b.x + b.width > maxX) maxX = b.x + b.width;
    if (b.y + b.height > maxY) maxY = b.y + b.height;
  }
  if (!Number.isFinite(minX)) return null;
  return {
    x: minX,
    y: minY,
    width: Math.max(1, maxX - minX),
    height: Math.max(1, maxY - minY),
  };
}

export function getSceneBounds(elements: WhiteboardElement[]): RectBounds | null {
  const byId = new Map<string, WhiteboardElement>();
  for (const el of elements) byId.set(el.id, el);
  return getSelectionBounds(elements, byId);
}

export function fitViewportToScene(
  elements: WhiteboardElement[],
  containerWidth: number,
  containerHeight: number,
  padding = 72,
): ViewportState {
  const bounds = getSceneBounds(elements);
  if (!bounds || containerWidth <= 0 || containerHeight <= 0) {
    return { x: 0, y: 0, zoom: 1 };
  }
  const availW = Math.max(100, containerWidth - padding * 2);
  const availH = Math.max(100, containerHeight - padding * 2);
  const rawZoom = Math.min(availW / Math.max(bounds.width, 40), availH / Math.max(bounds.height, 40), 1.25);
  const zoom = clampZoom(rawZoom);
  const cx = bounds.x + bounds.width / 2;
  const cy = bounds.y + bounds.height / 2;
  return {
    x: containerWidth / 2 - cx * zoom,
    y: containerHeight / 2 - cy * zoom,
    zoom,
  };
}

/**
 * Returns IDs of elements whose centers lie inside the given frame (excluding frames themselves).
 */
export function getElementsInsideFrame(
  frame: FrameElement,
  elements: WhiteboardElement[],
): string[] {
  const inside: string[] = [];
  for (const el of elements) {
    if (el.id === frame.id || el.type === 'frame') continue;
    const cx = el.x + el.width / 2;
    const cy = el.y + el.height / 2;
    if (
      cx >= frame.x &&
      cx <= frame.x + frame.width &&
      cy >= frame.y &&
      cy <= frame.y + frame.height
    ) {
      inside.push(el.id);
    }
  }
  return inside;
}

/**
 * Translates a selection of elements by (dx, dy), automatically dragging along elements
 * nested inside any moved frame and syncing every bound connector in real time.
 */
export function translateElements(
  elements: WhiteboardElement[],
  selectedIds: Set<string>,
  dx: number,
  dy: number,
): WhiteboardElement[] {
  if (selectedIds.size === 0 || (dx === 0 && dy === 0)) return elements;

  const movingIds = new Set<string>(selectedIds);
  for (const el of elements) {
    if (el.type === 'frame' && selectedIds.has(el.id)) {
      for (const childId of getElementsInsideFrame(el, elements)) {
        movingIds.add(childId);
      }
    }
  }

  const moved = elements.map((el) => {
    if (!movingIds.has(el.id)) return el;
    if (el.type === 'arrow' || el.type === 'line') {
      const startMoved =
        el.startBinding && movingIds.has(el.startBinding.elementId)
          ? el.startPoint
          : { x: el.startPoint.x + dx, y: el.startPoint.y + dy };
      const endMoved =
        el.endBinding && movingIds.has(el.endBinding.elementId)
          ? el.endPoint
          : { x: el.endPoint.x + dx, y: el.endPoint.y + dy };
      const nextStartBinding =
        el.startBinding && movingIds.has(el.startBinding.elementId) ? el.startBinding : null;
      const nextEndBinding =
        el.endBinding && movingIds.has(el.endBinding.elementId) ? el.endBinding : null;
      const bounds = computeConnectorBounds(startMoved, endMoved);
      return {
        ...el,
        ...bounds,
        startPoint: startMoved,
        endPoint: endMoved,
        startBinding: nextStartBinding,
        endBinding: nextEndBinding,
      };
    }
    return {
      ...el,
      x: el.x + dx,
      y: el.y + dy,
    };
  });

  return syncBoundConnectors(moved);
}

export function computeAlignmentGuides(
  movingBounds: RectBounds,
  otherElements: WhiteboardElement[],
  threshold = 6,
): { snapDx: number; snapDy: number; guides: AlignmentGuide[] } {
  const mLeft = movingBounds.x;
  const mCenterX = movingBounds.x + movingBounds.width / 2;
  const mRight = movingBounds.x + movingBounds.width;
  const mTop = movingBounds.y;
  const mCenterY = movingBounds.y + movingBounds.height / 2;
  const mBottom = movingBounds.y + movingBounds.height;

  let bestDx: number | null = null;
  let bestDxAbs = threshold + 1;
  let vGuidePos = 0;
  let vStart = 0;
  let vEnd = 0;

  let bestDy: number | null = null;
  let bestDyAbs = threshold + 1;
  let hGuidePos = 0;
  let hStart = 0;
  let hEnd = 0;

  for (const other of otherElements) {
    if (other.type === 'arrow' || other.type === 'line' || other.type === 'pen') continue;
    const oLeft = other.x;
    const oCenterX = other.x + other.width / 2;
    const oRight = other.x + other.width;
    const oTop = other.y;
    const oCenterY = other.y + other.height / 2;
    const oBottom = other.y + other.height;

    const xTargets = [oLeft, oCenterX, oRight];
    const mXs = [mLeft, mCenterX, mRight];
    for (const mx of mXs) {
      for (const tx of xTargets) {
        const diff = tx - mx;
        const abs = Math.abs(diff);
        if (abs <= threshold && abs < bestDxAbs) {
          bestDxAbs = abs;
          bestDx = diff;
          vGuidePos = tx;
          vStart = Math.min(mTop, oTop) - 16;
          vEnd = Math.max(mBottom, oBottom) + 16;
        }
      }
    }

    const yTargets = [oTop, oCenterY, oBottom];
    const mYs = [mTop, mCenterY, mBottom];
    for (const my of mYs) {
      for (const ty of yTargets) {
        const diff = ty - my;
        const abs = Math.abs(diff);
        if (abs <= threshold && abs < bestDyAbs) {
          bestDyAbs = abs;
          bestDy = diff;
          hGuidePos = ty;
          hStart = Math.min(mLeft, oLeft) - 16;
          hEnd = Math.max(mRight, oRight) + 16;
        }
      }
    }
  }

  const guides: AlignmentGuide[] = [];
  if (bestDx !== null) {
    guides.push({
      orientation: 'vertical',
      position: vGuidePos,
      start: vStart,
      end: vEnd,
    });
  }
  if (bestDy !== null) {
    guides.push({
      orientation: 'horizontal',
      position: hGuidePos,
      start: hStart,
      end: hEnd,
    });
  }

  return {
    snapDx: bestDx ?? 0,
    snapDy: bestDy ?? 0,
    guides,
  };
}

function pointToSegmentDistance(p: Point, a: Point, b: Point): number {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const lenSq = dx * dx + dy * dy;
  if (lenSq === 0) return Math.hypot(p.x - a.x, p.y - a.y);
  let t = ((p.x - a.x) * dx + (p.y - a.y) * dy) / lenSq;
  t = Math.max(0, Math.min(1, t));
  const projX = a.x + t * dx;
  const projY = a.y + t * dy;
  return Math.hypot(p.x - projX, p.y - projY);
}

export function hitTestElement(
  point: Point,
  el: WhiteboardElement,
  elementsById: Map<string, WhiteboardElement>,
  tolerance = 8,
): boolean {
  if (el.type === 'arrow' || el.type === 'line') {
    const geom = getConnectorPath(el, elementsById);
    // Test midpoint label area too
    if (el.label && el.label.trim()) {
      if (
        Math.abs(point.x - geom.midpoint.x) <= Math.max(36, el.label.length * 6) &&
        Math.abs(point.y - geom.midpoint.y) <= 16
      ) {
        return true;
      }
    }
    // Check straight or curved approximate segments
    if (el.routing === 'curved') {
      const d1 = pointToSegmentDistance(point, geom.start, geom.midpoint);
      const d2 = pointToSegmentDistance(point, geom.midpoint, geom.end);
      return Math.min(d1, d2) <= Math.max(tolerance, el.strokeWidth + 6);
    }
    return pointToSegmentDistance(point, geom.start, geom.end) <= Math.max(tolerance, el.strokeWidth + 6);
  }

  if (el.type === 'ellipse') {
    const rx = el.width / 2 + tolerance;
    const ry = el.height / 2 + tolerance;
    const cx = el.x + el.width / 2;
    const cy = el.y + el.height / 2;
    const norm = ((point.x - cx) / rx) ** 2 + ((point.y - cy) / ry) ** 2;
    return norm <= 1;
  }

  if (el.type === 'diamond') {
    const rx = el.width / 2 + tolerance;
    const ry = el.height / 2 + tolerance;
    const cx = el.x + el.width / 2;
    const cy = el.y + el.height / 2;
    return Math.abs(point.x - cx) / rx + Math.abs(point.y - cy) / ry <= 1;
  }

  if (el.type === 'pen') {
    if (
      point.x < el.x - tolerance ||
      point.x > el.x + el.width + tolerance ||
      point.y < el.y - tolerance ||
      point.y > el.y + el.height + tolerance
    ) {
      return false;
    }
    if (el.points.length === 0) return false;
    if (el.points.length === 1) {
      const p0 = el.points[0]!;
      return Math.hypot(point.x - (el.x + p0[0]), point.y - (el.y + p0[1])) <= tolerance + el.strokeWidth;
    }
    for (let i = 1; i < el.points.length; i += 1) {
      const a = el.points[i - 1]!;
      const b = el.points[i]!;
      const dist = pointToSegmentDistance(
        point,
        { x: el.x + a[0], y: el.y + a[1] },
        { x: el.x + b[0], y: el.y + b[1] },
      );
      if (dist <= tolerance + el.strokeWidth) return true;
    }
    return false;
  }

  if (el.type === 'frame') {
    // Frame header tab above top-left corner or border perimeter
    const inHeader =
      point.x >= el.x &&
      point.x <= el.x + Math.min(el.width, 200) &&
      point.y >= el.y - 28 &&
      point.y <= el.y + 8;
    if (inHeader) return true;
    const inOuter =
      point.x >= el.x - tolerance &&
      point.x <= el.x + el.width + tolerance &&
      point.y >= el.y - tolerance &&
      point.y <= el.y + el.height + tolerance;
    if (!inOuter) return false;
    const inInner =
      point.x > el.x + tolerance &&
      point.x < el.x + el.width - tolerance &&
      point.y > el.y + tolerance &&
      point.y < el.y + el.height - tolerance;
    return !inInner;
  }

  return (
    point.x >= el.x - tolerance &&
    point.x <= el.x + el.width + tolerance &&
    point.y >= el.y - tolerance &&
    point.y <= el.y + el.height + tolerance
  );
}

/**
 * Top-most hit test: checks non-frame elements first (top-down in z-order), then frames.
 */
export function hitTestElements(
  point: Point,
  elements: WhiteboardElement[],
  tolerance = 8,
): WhiteboardElement | null {
  const byId = new Map<string, WhiteboardElement>();
  for (const el of elements) byId.set(el.id, el);

  // First pass: check non-frames from top to bottom
  for (let i = elements.length - 1; i >= 0; i -= 1) {
    const el = elements[i]!;
    if (el.type === 'frame') continue;
    if (hitTestElement(point, el, byId, tolerance)) return el;
  }

  // Second pass: check frames (header or border)
  for (let i = elements.length - 1; i >= 0; i -= 1) {
    const el = elements[i]!;
    if (el.type !== 'frame') continue;
    if (hitTestElement(point, el, byId, tolerance)) return el;
  }

  return null;
}

export function rectsIntersect(a: RectBounds, b: RectBounds): boolean {
  return (
    a.x <= b.x + b.width &&
    a.x + a.width >= b.x &&
    a.y <= b.y + b.height &&
    a.y + a.height >= b.y
  );
}

export function getElementsInMarquee(
  marquee: RectBounds,
  elements: WhiteboardElement[],
): WhiteboardElement[] {
  const byId = new Map<string, WhiteboardElement>();
  for (const el of elements) byId.set(el.id, el);
  return elements.filter((el) => rectsIntersect(marquee, getElementBounds(el, byId)));
}

export function resizeElement(
  el: WhiteboardElement,
  handle: ResizeHandle,
  delta: Point,
  opts?: { keepAspect?: boolean; snap?: boolean },
): WhiteboardElement {
  if (el.type === 'arrow' || el.type === 'line') return el;

  const minW =
    el.type === 'noteCard'
      ? el.displayMode === 'expanded'
        ? 280
        : 200
      : el.type === 'frame'
        ? 160
        : 32;
  const minH =
    el.type === 'noteCard'
      ? el.displayMode === 'expanded'
        ? 180
        : 110
      : el.type === 'frame'
        ? 120
        : 28;
  const origAspect = el.width / Math.max(1, el.height);

  let x = el.x;
  let y = el.y;
  let width = el.width;
  let height = el.height;

  const dx = delta.x;
  const dy = delta.y;

  if (handle.includes('e')) {
    width = Math.max(minW, el.width + dx);
  }
  if (handle.includes('w')) {
    const nextW = Math.max(minW, el.width - dx);
    x = el.x + (el.width - nextW);
    width = nextW;
  }
  if (handle.includes('s')) {
    height = Math.max(minH, el.height + dy);
  }
  if (handle.includes('n')) {
    const nextH = Math.max(minH, el.height - dy);
    y = el.y + (el.height - nextH);
    height = nextH;
  }

  if (opts?.keepAspect && handle.length === 2) {
    const scaleX = width / Math.max(1, el.width);
    const scaleY = height / Math.max(1, el.height);
    if (Math.abs(scaleX - 1) >= Math.abs(scaleY - 1)) {
      const nextH = Math.max(minH, width / origAspect);
      if (handle.includes('n')) {
        y = el.y + (el.height - nextH);
      }
      height = nextH;
    } else {
      const nextW = Math.max(minW, height * origAspect);
      if (handle.includes('w')) {
        x = el.x + (el.width - nextW);
      }
      width = nextW;
    }
  }

  if (opts?.snap) {
    if (handle.includes('w')) {
      const snappedX = snapToGrid(x, true);
      width = Math.max(minW, width + (x - snappedX));
      x = snappedX;
    } else if (handle.includes('e')) {
      width = Math.max(minW, snapToGrid(x + width, true) - x);
    }
    if (handle.includes('n')) {
      const snappedY = snapToGrid(y, true);
      height = Math.max(minH, height + (y - snappedY));
      y = snappedY;
    } else if (handle.includes('s')) {
      height = Math.max(minH, snapToGrid(y + height, true) - y);
    }
  }

  if (el.type === 'pen') {
    const sx = width / Math.max(1, el.width);
    const sy = height / Math.max(1, el.height);
    const scaledPoints: PenPoint[] = el.points.map(([px, py, pr]) =>
      pr !== undefined ? [px * sx, py * sy, pr] : [px * sx, py * sy],
    );
    return {
      ...el,
      x,
      y,
      width,
      height,
      points: scaledPoints,
    };
  }

  return {
    ...el,
    x,
    y,
    width,
    height,
  };
}

export function normalizePenPoints(absPoints: PenPoint[]): {
  x: number;
  y: number;
  width: number;
  height: number;
  points: PenPoint[];
} {
  if (absPoints.length === 0) {
    return { x: 0, y: 0, width: 1, height: 1, points: [] };
  }
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const [px, py] of absPoints) {
    if (px < minX) minX = px;
    if (py < minY) minY = py;
    if (px > maxX) maxX = px;
    if (py > maxY) maxY = py;
  }
  const points: PenPoint[] = absPoints.map(([px, py, pr]) =>
    pr !== undefined ? [px - minX, py - minY, pr] : [px - minX, py - minY],
  );
  return {
    x: minX,
    y: minY,
    width: Math.max(4, maxX - minX),
    height: Math.max(4, maxY - minY),
    points,
  };
}

function getSvgPathFromStrokeOutline(stroke: number[][]): string {
  if (stroke.length === 0) return '';
  if (stroke.length === 1) {
    const [x, y] = stroke[0]!;
    return `M ${x!.toFixed(2)} ${y!.toFixed(2)} Z`;
  }
  const d: string[] = [];
  const first = stroke[0]!;
  const second = stroke[1]!;
  d.push(`M ${first[0]!.toFixed(2)} ${first[1]!.toFixed(2)}`);
  d.push(
    `Q ${first[0]!.toFixed(2)} ${first[1]!.toFixed(2)} ${((first[0]! + second[0]!) / 2).toFixed(2)} ${((first[1]! + second[1]!) / 2).toFixed(2)}`,
  );

  for (let i = 1; i < stroke.length; i += 1) {
    const curr = stroke[i]!;
    const next = stroke[(i + 1) % stroke.length]!;
    const mx = (curr[0]! + next[0]!) / 2;
    const my = (curr[1]! + next[1]!) / 2;
    d.push(`Q ${curr[0]!.toFixed(2)} ${curr[1]!.toFixed(2)} ${mx.toFixed(2)} ${my.toFixed(2)}`);
  }
  d.push('Z');
  return d.join(' ');
}

/**
 * Generates a smooth, pressure-sensitive closed ink SVG path using MIT `perfect-freehand`.
 */
export function getPenSvgPath(points: PenPoint[], strokeWidth: number): string {
  if (points.length === 0) return '';
  const hasRealPressure = points.some((p) => p[2] !== undefined && p[2] > 0 && p[2] !== 0.5);
  const inputPoints = points.map(([x, y, pressure]) =>
    pressure !== undefined ? { x, y, pressure } : { x, y },
  );
  const outline = getStroke(inputPoints, {
    size: Math.max(2.5, strokeWidth * 2.5),
    thinning: 0.55,
    smoothing: 0.5,
    streamline: 0.45,
    easing: (t) => t,
    start: { taper: 0, cap: true },
    end: { taper: 0, cap: true },
    simulatePressure: !hasRealPressure,
  });
  return getSvgPathFromStrokeOutline(outline);
}

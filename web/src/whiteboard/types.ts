export const WHITEBOARD_SCENE_VERSION = 1 as const;
export const MIN_ZOOM = 0.15;
export const MAX_ZOOM = 4.0;
export const GRID_SIZE = 16;

export type WhiteboardTheme = 'light' | 'dark';

export interface Point {
  x: number;
  y: number;
}

export interface RectBounds {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface ViewportState {
  x: number;
  y: number;
  zoom: number;
}

export type WhiteboardTool =
  | 'select'
  | 'hand'
  | 'pen'
  | 'rect'
  | 'ellipse'
  | 'diamond'
  | 'sticky'
  | 'arrow'
  | 'line'
  | 'text'
  | 'frame'
  | 'image'
  | 'noteCard';

export type WhiteboardElementType =
  | 'rect'
  | 'ellipse'
  | 'diamond'
  | 'frame'
  | 'sticky'
  | 'text'
  | 'pen'
  | 'arrow'
  | 'line'
  | 'image'
  | 'noteCard';

export type AnchorPosition = 'top' | 'right' | 'bottom' | 'left' | 'center';

export interface ArrowBinding {
  elementId: string;
  anchor: AnchorPosition;
}

export type StickyTone = 'sun' | 'mint' | 'sky' | 'rose' | 'sand';
export type StrokeStyle = 'solid' | 'dashed';
export type ConnectorRouting = 'straight' | 'curved';
export type ArrowheadType = 'arrow' | 'none';

export interface WhiteboardElementBase {
  id: string;
  type: WhiteboardElementType;
  x: number;
  y: number;
  width: number;
  height: number;
  strokeColor: string;
  fillColor: string;
  strokeWidth: number;
  strokeStyle: StrokeStyle;
  opacity: number;
  fontSize?: number;
}

export interface RectElement extends WhiteboardElementBase {
  type: 'rect';
  cornerRadius?: number;
  text?: string;
}

export interface EllipseElement extends WhiteboardElementBase {
  type: 'ellipse';
  text?: string;
}

export interface DiamondElement extends WhiteboardElementBase {
  type: 'diamond';
  text?: string;
}

export interface FrameElement extends WhiteboardElementBase {
  type: 'frame';
  title: string;
}

export interface StickyElement extends WhiteboardElementBase {
  type: 'sticky';
  tone: StickyTone;
  text: string;
}

export interface TextElement extends WhiteboardElementBase {
  type: 'text';
  text: string;
}

export type PenPoint = [number, number, number?];

export interface PenElement extends WhiteboardElementBase {
  type: 'pen';
  /** Stroke points stored relative to (x, y). */
  points: PenPoint[];
}

export interface ConnectorElement extends WhiteboardElementBase {
  type: 'arrow' | 'line';
  startPoint: Point;
  endPoint: Point;
  startBinding: ArrowBinding | null;
  endBinding: ArrowBinding | null;
  routing: ConnectorRouting;
  label?: string;
  startArrowhead: ArrowheadType;
  endArrowhead: ArrowheadType;
}

export interface ImageElement extends WhiteboardElementBase {
  type: 'image';
  sha256: string;
  alt?: string;
  naturalWidth?: number;
  naturalHeight?: number;
}

export type NoteCardDisplayMode = 'compact' | 'expanded';

export const NOTE_CARD_COMPACT_WIDTH = 280;
export const NOTE_CARD_COMPACT_HEIGHT = 160;
export const NOTE_CARD_EXPANDED_MIN_WIDTH = 400;
export const NOTE_CARD_EXPANDED_MIN_HEIGHT = 320;
export const NOTE_CARD_EXPANDED_DEFAULT_WIDTH = 420;
export const NOTE_CARD_EXPANDED_DEFAULT_HEIGHT = 360;

export interface NoteCardElement extends WhiteboardElementBase {
  type: 'noteCard';
  noteId: string;
  title: string;
  folderPath?: string;
  excerpt?: string;
  displayMode?: NoteCardDisplayMode;
}

export type WhiteboardElement =
  | RectElement
  | EllipseElement
  | DiamondElement
  | FrameElement
  | StickyElement
  | TextElement
  | PenElement
  | ConnectorElement
  | ImageElement
  | NoteCardElement;

export interface WhiteboardScene {
  version: 1;
  viewport: ViewportState;
  elements: WhiteboardElement[];
}

export interface WhiteboardNoteItem {
  id: string;
  title: string;
  excerpt: string;
  folderPath: string;
  folderId?: string | null;
  tags?: string[];
  updatedAt: number;
}

export interface WhiteboardFolderInfo {
  id: string;
  name: string;
  path?: string;
}

export interface StickyToneStyle {
  id: StickyTone;
  label: string;
  lightBg: string;
  lightBorder: string;
  lightText: string;
  darkBg: string;
  darkBorder: string;
  darkText: string;
}

export const STICKY_TONES: Record<StickyTone, StickyToneStyle> = {
  sun: {
    id: 'sun',
    label: '暖阳',
    lightBg: '#fdf4cf',
    lightBorder: '#e8d896',
    lightText: '#3f3415',
    darkBg: '#3c341d',
    darkBorder: '#5d502b',
    darkText: '#f5e7b5',
  },
  mint: {
    id: 'mint',
    label: '薄荷',
    lightBg: '#dff5e8',
    lightBorder: '#b2dfc6',
    lightText: '#193b29',
    darkBg: '#1e362a',
    darkBorder: '#315744',
    darkText: '#c5edd6',
  },
  sky: {
    id: 'sky',
    label: '天青',
    lightBg: '#e1effd',
    lightBorder: '#b5d4f5',
    lightText: '#1a3454',
    darkBg: '#1d2f45',
    darkBorder: '#314f73',
    darkText: '#c7e0fc',
  },
  rose: {
    id: 'rose',
    label: '柔雾',
    lightBg: '#fce6ea',
    lightBorder: '#efc0c9',
    lightText: '#4c1d28',
    darkBg: '#3e222a',
    darkBorder: '#633743',
    darkText: '#f7cad3',
  },
  sand: {
    id: 'sand',
    label: '米纸',
    lightBg: '#f3efe6',
    lightBorder: '#dcd5c6',
    lightText: '#332f28',
    darkBg: '#312e29',
    darkBorder: '#4e4941',
    darkText: '#e6dfd3',
  },
};

export const STICKY_TONE_LIST: readonly StickyTone[] = ['sun', 'mint', 'sky', 'rose', 'sand'];

export interface ColorSwatch {
  value: string;
  label: string;
  swatchLight: string;
  swatchDark: string;
}

export const STROKE_SWATCHES: readonly ColorSwatch[] = [
  { value: 'ink', label: '墨黑', swatchLight: '#1f2329', swatchDark: '#ececed' },
  { value: '#64748b', label: '石板灰', swatchLight: '#64748b', swatchDark: '#94a3b8' },
  { value: '#336df4', label: '靛蓝', swatchLight: '#336df4', swatchDark: '#6096fb' },
  { value: '#10b981', label: '松绿', swatchLight: '#10b981', swatchDark: '#34d399' },
  { value: '#d97706', label: '琥珀', swatchLight: '#d97706', swatchDark: '#fbbf24' },
  { value: '#e11d48', label: '朱红', swatchLight: '#e11d48', swatchDark: '#fb7185' },
  { value: '#7c3aed', label: '雅紫', swatchLight: '#7c3aed', swatchDark: '#a78bfa' },
];

export const FILL_SWATCHES: readonly ColorSwatch[] = [
  { value: 'transparent', label: '透明', swatchLight: 'transparent', swatchDark: 'transparent' },
  { value: 'paper', label: '纸白', swatchLight: '#ffffff', swatchDark: '#242426' },
  { value: 'tint-gray', label: '浅灰', swatchLight: '#f2f3f5', swatchDark: '#2a2b2f' },
  { value: 'tint-blue', label: '淡蓝', swatchLight: '#edf3ff', swatchDark: '#1e2c44' },
  { value: 'tint-green', label: '淡绿', swatchLight: '#eaf7f0', swatchDark: '#1c3328' },
  { value: 'tint-amber', label: '暖米', swatchLight: '#fcf4e3', swatchDark: '#382f1e' },
  { value: 'tint-rose', label: '柔粉', swatchLight: '#fcecef', swatchDark: '#3a2229' },
  { value: 'tint-violet', label: '浅紫', swatchLight: '#f3effd', swatchDark: '#2c233f' },
];

const TINT_FILL_MAP: Record<string, { light: string; dark: string }> = {
  paper: { light: '#ffffff', dark: '#242426' },
  'tint-gray': { light: '#f2f3f5', dark: '#2a2b2f' },
  'tint-blue': { light: '#edf3ff', dark: '#1e2c44' },
  'tint-green': { light: '#eaf7f0', dark: '#1c3328' },
  'tint-amber': { light: '#fcf4e3', dark: '#382f1e' },
  'tint-rose': { light: '#fcecef', dark: '#3a2229' },
  'tint-violet': { light: '#f3effd', dark: '#2c233f' },
};

export function resolveStrokeColor(color: string, theme: WhiteboardTheme): string {
  const c = (color || 'ink').trim();
  if (c === 'ink' || c === '#1f2329' || c === '#191919' || c === '#000000') {
    return theme === 'dark' ? '#ececed' : '#1f2329';
  }
  if (c === '#64748b' && theme === 'dark') return '#94a3b8';
  if (c === '#336df4' && theme === 'dark') return '#6096fb';
  if (c === '#10b981' && theme === 'dark') return '#34d399';
  if (c === '#d97706' && theme === 'dark') return '#fbbf24';
  if (c === '#e11d48' && theme === 'dark') return '#fb7185';
  if (c === '#7c3aed' && theme === 'dark') return '#a78bfa';
  return c;
}

export function resolveFillColor(color: string, theme: WhiteboardTheme): string {
  const c = (color || 'transparent').trim();
  if (!c || c === 'transparent' || c === 'none') return 'transparent';
  if (c === '#ffffff' || c === '#fff') {
    return theme === 'dark' ? '#242426' : '#ffffff';
  }
  const mapped = TINT_FILL_MAP[c];
  if (mapped) {
    return theme === 'dark' ? mapped.dark : mapped.light;
  }
  return c;
}

export function getStickyStyle(tone: StickyTone, theme: WhiteboardTheme): {
  bg: string;
  border: string;
  text: string;
} {
  const entry = STICKY_TONES[tone] ?? STICKY_TONES.sun;
  return theme === 'dark'
    ? { bg: entry.darkBg, border: entry.darkBorder, text: entry.darkText }
    : { bg: entry.lightBg, border: entry.lightBorder, text: entry.lightText };
}

const NOTE_CARD_BORDER_TONES: Record<
  string,
  { lightBorder: string; darkBorder: string; lightAccent: string; darkAccent: string }
> = {
  '#64748b': {
    lightBorder: 'rgba(100, 116, 139, 0.36)',
    darkBorder: 'rgba(148, 163, 184, 0.36)',
    lightAccent: '#64748b',
    darkAccent: '#94a3b8',
  },
  '#336df4': {
    lightBorder: 'rgba(51, 109, 244, 0.36)',
    darkBorder: 'rgba(96, 150, 251, 0.42)',
    lightAccent: '#336df4',
    darkAccent: '#6096fb',
  },
  '#10b981': {
    lightBorder: 'rgba(16, 185, 129, 0.38)',
    darkBorder: 'rgba(52, 211, 153, 0.40)',
    lightAccent: '#10b981',
    darkAccent: '#34d399',
  },
  '#d97706': {
    lightBorder: 'rgba(217, 119, 6, 0.38)',
    darkBorder: 'rgba(251, 191, 36, 0.40)',
    lightAccent: '#d97706',
    darkAccent: '#fbbf24',
  },
  '#e11d48': {
    lightBorder: 'rgba(225, 29, 72, 0.36)',
    darkBorder: 'rgba(251, 113, 133, 0.40)',
    lightAccent: '#e11d48',
    darkAccent: '#fb7185',
  },
  '#7c3aed': {
    lightBorder: 'rgba(124, 58, 237, 0.36)',
    darkBorder: 'rgba(167, 139, 250, 0.40)',
    lightAccent: '#7c3aed',
    darkAccent: '#a78bfa',
  },
};

export function resolveNoteCardAccent(
  strokeColor: string,
  theme: WhiteboardTheme,
): { border: string; accent: string; isCustom: boolean } {
  const c = (strokeColor || 'ink').trim();
  if (!c || c === 'ink' || c === '#1f2329' || c === '#191919' || c === '#000000') {
    return {
      border: theme === 'dark' ? 'rgba(255,255,255,0.13)' : 'rgba(0,0,0,0.11)',
      accent: theme === 'dark' ? '#5b8ff9' : '#336df4',
      isCustom: false,
    };
  }
  const preset = NOTE_CARD_BORDER_TONES[c];
  if (preset) {
    return {
      border: theme === 'dark' ? preset.darkBorder : preset.lightBorder,
      accent: theme === 'dark' ? preset.darkAccent : preset.lightAccent,
      isCustom: true,
    };
  }
  const resolved = resolveStrokeColor(c, theme);
  return {
    border: resolved,
    accent: resolved,
    isCustom: true,
  };
}

let idCounter = 0;
export function generateElementId(prefix = 'el'): string {
  idCounter += 1;
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}_${crypto.randomUUID().slice(0, 12)}`;
  }
  return `${prefix}_${Date.now().toString(36)}_${idCounter.toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
}

export function createEmptyScene(): WhiteboardScene {
  return {
    version: WHITEBOARD_SCENE_VERSION,
    viewport: { x: 0, y: 0, zoom: 1 },
    elements: [],
  };
}

function asFiniteNumber(value: unknown, fallback: number): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback;
}

function normalizeBinding(raw: unknown): ArrowBinding | null {
  if (!raw || typeof raw !== 'object') return null;
  const rec = raw as Record<string, unknown>;
  const elementId = typeof rec.elementId === 'string' ? rec.elementId.trim() : '';
  const anchor = rec.anchor;
  if (
    !elementId ||
    (anchor !== 'top' &&
      anchor !== 'right' &&
      anchor !== 'bottom' &&
      anchor !== 'left' &&
      anchor !== 'center')
  ) {
    return null;
  }
  return { elementId, anchor };
}

function normalizePoint(raw: unknown, fallback: Point): Point {
  if (!raw || typeof raw !== 'object') return { ...fallback };
  const rec = raw as Record<string, unknown>;
  return {
    x: asFiniteNumber(rec.x, fallback.x),
    y: asFiniteNumber(rec.y, fallback.y),
  };
}

const VALID_TYPES = new Set<WhiteboardElementType>([
  'rect',
  'ellipse',
  'diamond',
  'frame',
  'sticky',
  'text',
  'pen',
  'arrow',
  'line',
  'image',
  'noteCard',
]);

function normalizeElement(raw: unknown): WhiteboardElement | null {
  if (!raw || typeof raw !== 'object') return null;
  const rec = raw as Record<string, unknown>;
  const type = rec.type as WhiteboardElementType;
  if (!VALID_TYPES.has(type)) return null;

  const id = typeof rec.id === 'string' && rec.id.trim() ? rec.id : generateElementId(type);
  const x = asFiniteNumber(rec.x, 0);
  const y = asFiniteNumber(rec.y, 0);
  const width = Math.max(1, asFiniteNumber(rec.width, 160));
  const height = Math.max(1, asFiniteNumber(rec.height, 96));
  const strokeColor = typeof rec.strokeColor === 'string' ? rec.strokeColor : 'ink';
  const fillColor = typeof rec.fillColor === 'string' ? rec.fillColor : 'paper';
  const strokeWidth = Math.max(0.5, Math.min(24, asFiniteNumber(rec.strokeWidth, 2)));
  const strokeStyle: StrokeStyle = rec.strokeStyle === 'dashed' ? 'dashed' : 'solid';
  const opacity = Math.max(0.1, Math.min(1, asFiniteNumber(rec.opacity, 1)));
  const fontSize =
    typeof rec.fontSize === 'number' && Number.isFinite(rec.fontSize)
      ? Math.max(10, Math.min(72, rec.fontSize))
      : undefined;

  const base: WhiteboardElementBase = {
    id,
    type,
    x,
    y,
    width,
    height,
    strokeColor,
    fillColor,
    strokeWidth,
    strokeStyle,
    opacity,
    ...(fontSize !== undefined ? { fontSize } : {}),
  };

  switch (type) {
    case 'rect':
      return {
        ...base,
        type: 'rect',
        cornerRadius: asFiniteNumber(rec.cornerRadius, 12),
        text: typeof rec.text === 'string' ? rec.text : '',
      };
    case 'ellipse':
      return {
        ...base,
        type: 'ellipse',
        text: typeof rec.text === 'string' ? rec.text : '',
      };
    case 'diamond':
      return {
        ...base,
        type: 'diamond',
        text: typeof rec.text === 'string' ? rec.text : '',
      };
    case 'frame':
      return {
        ...base,
        type: 'frame',
        title: typeof rec.title === 'string' ? rec.title : '画框',
      };
    case 'sticky': {
      const rawTone = rec.tone as StickyTone;
      const tone: StickyTone = rawTone && rawTone in STICKY_TONES ? rawTone : 'sun';
      return {
        ...base,
        type: 'sticky',
        tone,
        text: typeof rec.text === 'string' ? rec.text : '',
      };
    }
    case 'text':
      return {
        ...base,
        type: 'text',
        text: typeof rec.text === 'string' ? rec.text : '',
      };
    case 'pen': {
      const rawPoints = Array.isArray(rec.points) ? rec.points : [];
      const points: PenPoint[] = [];
      for (const p of rawPoints) {
        if (Array.isArray(p) && p.length >= 2) {
          const px = asFiniteNumber(p[0], 0);
          const py = asFiniteNumber(p[1], 0);
          if (p.length >= 3 && typeof p[2] === 'number' && Number.isFinite(p[2])) {
            points.push([px, py, p[2]]);
          } else {
            points.push([px, py]);
          }
        }
      }
      return {
        ...base,
        type: 'pen',
        points,
      };
    }
    case 'arrow':
    case 'line': {
      const startPoint = normalizePoint(rec.startPoint, { x, y });
      const endPoint = normalizePoint(rec.endPoint, { x: x + width, y: y + height });
      const routing: ConnectorRouting = rec.routing === 'curved' ? 'curved' : 'straight';
      const startArrowhead: ArrowheadType = rec.startArrowhead === 'arrow' ? 'arrow' : 'none';
      const endArrowhead: ArrowheadType =
        rec.endArrowhead === 'none'
          ? 'none'
          : rec.endArrowhead === 'arrow'
            ? 'arrow'
            : type === 'arrow'
              ? 'arrow'
              : 'none';
      return {
        ...base,
        type,
        startPoint,
        endPoint,
        startBinding: normalizeBinding(rec.startBinding),
        endBinding: normalizeBinding(rec.endBinding),
        routing,
        label: typeof rec.label === 'string' ? rec.label : '',
        startArrowhead,
        endArrowhead,
      };
    }
    case 'image':
      return {
        ...base,
        type: 'image',
        sha256: typeof rec.sha256 === 'string' ? rec.sha256.trim().toLowerCase() : '',
        alt: typeof rec.alt === 'string' ? rec.alt : '',
        naturalWidth:
          typeof rec.naturalWidth === 'number' && rec.naturalWidth > 0
            ? rec.naturalWidth
            : undefined,
        naturalHeight:
          typeof rec.naturalHeight === 'number' && rec.naturalHeight > 0
            ? rec.naturalHeight
            : undefined,
      };
    case 'noteCard':
      return {
        ...base,
        type: 'noteCard',
        noteId: typeof rec.noteId === 'string' ? rec.noteId : '',
        title: typeof rec.title === 'string' ? rec.title : '无标题',
        folderPath: typeof rec.folderPath === 'string' ? rec.folderPath : '',
        excerpt: typeof rec.excerpt === 'string' ? rec.excerpt : '',
        displayMode: rec.displayMode === 'expanded' ? 'expanded' : 'compact',
      };
  }
}

export function normalizeScene(raw: unknown): WhiteboardScene {
  let obj: unknown = raw;
  if (typeof raw === 'string') {
    try {
      obj = JSON.parse(raw);
    } catch {
      return createEmptyScene();
    }
  }
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
    return createEmptyScene();
  }
  const rec = obj as Record<string, unknown>;
  const vpRaw = (rec.viewport && typeof rec.viewport === 'object'
    ? rec.viewport
    : {}) as Record<string, unknown>;
  const zoom = Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, asFiniteNumber(vpRaw.zoom, 1)));
  const viewport: ViewportState = {
    x: asFiniteNumber(vpRaw.x, 0),
    y: asFiniteNumber(vpRaw.y, 0),
    zoom,
  };
  const elements: WhiteboardElement[] = [];
  if (Array.isArray(rec.elements)) {
    for (const item of rec.elements) {
      const normalized = normalizeElement(item);
      if (normalized) elements.push(normalized);
    }
  }
  return {
    version: WHITEBOARD_SCENE_VERSION,
    viewport,
    elements,
  };
}

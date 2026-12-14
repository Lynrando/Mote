import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { getStroke } from 'perfect-freehand';
import {
  ArrowUpRight,
  Circle,
  Code,
  Diamond,
  Download,
  Frame,
  Hand,
  MousePointer2,
  PenTool,
  Play,
  Redo2,
  Square,
  StickyNote,
  Trash2,
  Type,
  Undo2,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { WhiteboardElement, WhiteboardScene } from '../types/mote';

type Tool = 'select' | 'pan' | 'rect' | 'ellipse' | 'diamond' | 'sticky' | 'text' | 'frame' | 'pen' | 'arrow';

const EMPTY_SCENE: WhiteboardScene = {
  version: 1,
  viewport: { x: 0, y: 0, zoom: 1 },
  elements: [],
};

// Resolve canonical Mote semantic color tokens & sticky paper tones for both Light and Dark themes
function resolveCanvasStroke(raw: string | undefined, isDark: boolean): string {
  const s = (raw || '').trim();
  if (!s || s === 'ink') return isDark ? '#e2e8f0' : '#1e293b';
  if (s === 'paper') return isDark ? '#1e222b' : '#ffffff';
  const map: Record<string, [string, string]> = {
    'tint-gray': ['#64748b', '#94a3b8'],
    'tint-blue': ['#2563eb', '#60a5fa'],
    'tint-green': ['#16a34a', '#4ade80'],
    'tint-amber': ['#d97706', '#fbbf24'],
    'tint-rose': ['#e11d48', '#fb7185'],
    'tint-violet': ['#7c3aed', '#a78bfa'],
  };
  if (map[s]) return isDark ? map[s][1] : map[s][0];
  return s;
}

function resolveCanvasFill(raw: string | undefined, tone: string | undefined, isSticky: boolean, isDark: boolean): string {
  if (isSticky) {
    const t = (tone || '').trim().toLowerCase();
    const tones: Record<string, [string, string]> = {
      sun: ['#fef08a', '#713f12'],
      mint: ['#bbf7d0', '#14532d'],
      sky: ['#bae6fd', '#0c4a6e'],
      rose: ['#fecdd3', '#881337'],
      sand: ['#fde68a', '#57534e'],
    };
    if (tones[t]) return isDark ? tones[t][1] : tones[t][0];
  }
  const s = (raw || '').trim();
  if (!s || s === 'transparent' || s === 'none') return isSticky ? (isDark ? '#713f12' : '#fef08a') : 'transparent';
  if (s === 'paper') return isDark ? '#1e222b' : '#ffffff';
  if (s === 'ink') return isDark ? '#e2e8f0' : '#1e293b';
  const tints: Record<string, [string, string]> = {
    'tint-gray': ['rgba(100,116,139,0.14)', 'rgba(148,163,184,0.18)'],
    'tint-blue': ['rgba(37,99,235,0.12)', 'rgba(96,165,250,0.18)'],
    'tint-green': ['rgba(22,163,74,0.12)', 'rgba(74,222,128,0.18)'],
    'tint-amber': ['rgba(217,119,6,0.14)', 'rgba(251,191,36,0.18)'],
    'tint-rose': ['rgba(225,29,72,0.12)', 'rgba(251,113,133,0.18)'],
    'tint-violet': ['rgba(124,58,237,0.12)', 'rgba(167,139,250,0.18)'],
  };
  if (tints[s]) return isDark ? tints[s][1] : tints[s][0];
  return s;
}

// WeakMap cache so perfect-freehand outlines are computed once per immutable element object
const penPathCache = new WeakMap<WhiteboardElement, string>();

function getCachedPenPath(el: WhiteboardElement): string {
  const cached = penPathCache.get(el);
  if (cached !== undefined) return cached;
  if (!el.points?.length) return '';
  const outline = getStroke(el.points, { size: (el.strokeWidth || 2) * 2.5, thinning: 0.5, smoothing: 0.5 });
  const d = strokeToSvgPath(outline);
  penPathCache.set(el, d);
  return d;
}

function parseScene(raw: WhiteboardScene | string | undefined): WhiteboardScene {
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

export default function WhiteboardView({ whiteboardId }: { whiteboardId: string }) {
  const { api, isDark, pushToast, navigate } = useWorkspace();
  const [title, setTitle] = useState('Untitled Canvas');
  const [scene, setScene] = useState<WhiteboardScene>(EMPTY_SCENE);
  const [tool, setTool] = useState<Tool>('select');
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [undoStack, setUndoStack] = useState<WhiteboardScene[]>([]);
  const [redoStack, setRedoStack] = useState<WhiteboardScene[]>([]);
  const [presentIdx, setPresentIdx] = useState<number | null>(null);
  const [canvasSize, setCanvasSize] = useState({ w: 1280, h: 800 });

  const svgRef = useRef<SVGSVGElement | null>(null);
  const viewportGRef = useRef<SVGGElement | null>(null);
  const gridPatternRef = useRef<SVGPatternElement | null>(null);
  const zoomLabelRef = useRef<HTMLSpanElement | null>(null);
  const viewportRef = useRef(scene.viewport);
  const panRafRef = useRef<number | null>(null);
  const wheelCommitTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const dragRef = useRef<{
    mode: 'pan' | 'move' | 'draw' | 'pen' | 'arrow';
    startX: number;
    startY: number;
    origX: number;
    origY: number;
    targetId?: string;
  } | null>(null);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Sync imperative viewport ref whenever React scene state changes (load, undo/redo, button zoom, frame jump)
  useEffect(() => {
    viewportRef.current = scene.viewport;
  }, [scene.viewport]);

  // Measure SVG viewport size for accurate culling
  useEffect(() => {
    const el = svgRef.current;
    if (!el) return;
    const measure = () => {
      const r = el.getBoundingClientRect();
      if (r.width > 0 && r.height > 0) setCanvasSize({ w: r.width, h: r.height });
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Direct rAF DOM update for 120fps pan/zoom with ZERO React re-renders during gesture
  const scheduleViewportDomSync = useCallback(() => {
    if (panRafRef.current !== null) return;
    panRafRef.current = requestAnimationFrame(() => {
      panRafRef.current = null;
      const vp = viewportRef.current;
      if (viewportGRef.current) {
        viewportGRef.current.setAttribute('transform', `translate(${vp.x}, ${vp.y}) scale(${vp.zoom})`);
      }
      if (gridPatternRef.current) {
        const step = 24 * vp.zoom;
        gridPatternRef.current.setAttribute('width', String(step));
        gridPatternRef.current.setAttribute('height', String(step));
        gridPatternRef.current.setAttribute('x', String(vp.x % step));
        gridPatternRef.current.setAttribute('y', String(vp.y % step));
      }
      if (zoomLabelRef.current) {
        zoomLabelRef.current.textContent = `${Math.round(vp.zoom * 100)}%`;
      }
    });
  }, []);

  const commitViewportToReact = useCallback(() => {
    const vp = { ...viewportRef.current };
    setScene((prev) => {
      if (prev.viewport.x === vp.x && prev.viewport.y === vp.y && prev.viewport.zoom === vp.zoom) return prev;
      return { ...prev, viewport: vp };
    });
  }, []);

  useEffect(() => {
    return () => {
      if (panRafRef.current !== null) cancelAnimationFrame(panRafRef.current);
      if (wheelCommitTimerRef.current) clearTimeout(wheelCommitTimerRef.current);
    };
  }, []);

  // Non-passive native wheel listener for smooth trackpad pan & cursor-centered pinch/zoom
  useEffect(() => {
    const el = svgRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const cur = viewportRef.current;
      if (e.ctrlKey || e.metaKey) {
        const factor = Math.exp(-e.deltaY * 0.004);
        const nextZoom = Math.max(0.2, Math.min(4, cur.zoom * factor));
        const rect = el.getBoundingClientRect();
        const sx = e.clientX - rect.left;
        const sy = e.clientY - rect.top;
        const ratio = nextZoom / cur.zoom;
        viewportRef.current = {
          zoom: nextZoom,
          x: sx - (sx - cur.x) * ratio,
          y: sy - (sy - cur.y) * ratio,
        };
      } else {
        viewportRef.current = {
          ...cur,
          x: cur.x - e.deltaX,
          y: cur.y - e.deltaY,
        };
      }
      scheduleViewportDomSync();
      if (wheelCommitTimerRef.current) clearTimeout(wheelCommitTimerRef.current);
      wheelCommitTimerRef.current = setTimeout(commitViewportToReact, 120);
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  }, [commitViewportToReact, scheduleViewportDomSync]);

  const sceneRef = useRef(scene);
  sceneRef.current = scene;
  const titleRef = useRef(title);
  titleRef.current = title;
  const dirtyRef = useRef(false);
  const preDragSceneRef = useRef<WhiteboardScene | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);

  const flushSaveNow = useCallback(async () => {
    if (saveTimerRef.current) {
      clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
    if (!dirtyRef.current) return;
    dirtyRef.current = false;
    try {
      await api.updateWhiteboard(whiteboardId, {
        title: titleRef.current,
        scene_json: sceneRef.current,
      });
    } catch (err) {
      dirtyRef.current = true;
      pushToast({ kind: 'error', message: `Couldn't save canvas: ${err instanceof Error ? err.message : String(err)}` });
    }
  }, [api, pushToast, whiteboardId]);

  useEffect(() => {
    let active = true;
    void api
      .getWhiteboard(whiteboardId)
      .then((wb) => {
        if (!active) return;
        setTitle(wb.title || 'Untitled Canvas');
        setScene(parseScene(wb.scene_json));
        setLoadError(null);
        dirtyRef.current = false;
      })
      .catch((err) => {
        if (active) setLoadError(err instanceof Error ? err.message : 'Failed to load canvas');
      });
    return () => {
      active = false;
      if (dirtyRef.current) {
        void flushSaveNow();
      } else if (saveTimerRef.current) {
        clearTimeout(saveTimerRef.current);
      }
    };
  }, [api, flushSaveNow, whiteboardId]);

  const scheduleSave = useCallback(
    (nextScene: WhiteboardScene, nextTitle?: string) => {
      sceneRef.current = nextScene;
      if (nextTitle !== undefined) titleRef.current = nextTitle;
      dirtyRef.current = true;
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      saveTimerRef.current = setTimeout(() => {
        saveTimerRef.current = null;
        void flushSaveNow();
      }, 400);
    },
    [flushSaveNow],
  );

  const commitScene = useCallback(
    (updater: (prev: WhiteboardScene) => WhiteboardScene) => {
      setScene((prev) => {
        const next = updater(prev);
        setUndoStack((u) => [...u.slice(-39), prev]);
        setRedoStack([]);
        scheduleSave(next);
        return next;
      });
    },
    [scheduleSave],
  );

  const undo = useCallback(() => {
    setUndoStack((u) => {
      if (u.length === 0) return u;
      const last = u[u.length - 1];
      setRedoStack((r) => [...r, sceneRef.current]);
      setScene(last);
      scheduleSave(last);
      return u.slice(0, -1);
    });
  }, [scheduleSave]);

  const redo = useCallback(() => {
    setRedoStack((r) => {
      if (r.length === 0) return r;
      const next = r[r.length - 1];
      setUndoStack((u) => [...u, sceneRef.current]);
      setScene(next);
      scheduleSave(next);
      return r.slice(0, -1);
    });
  }, [scheduleSave]);

  // Canvas keyboard shortcuts (Delete, Cmd+Z/Shift+Z, Cmd+S, Esc, tool shortcuts, Presentation arrows)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      const inInput = target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable);
      const mod = e.metaKey || e.ctrlKey;

      if (e.key === 'Escape') {
        if (editingId) {
          e.preventDefault();
          setEditingId(null);
          return;
        }
        if (presentIdx !== null) {
          e.preventDefault();
          setPresentIdx(null);
          return;
        }
        if (selectedId) {
          e.preventDefault();
          setSelectedId(null);
          return;
        }
        if (tool !== 'select') {
          e.preventDefault();
          setTool('select');
        }
        return;
      }

      if (mod && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void flushSaveNow();
        return;
      }

      if (inInput) return;

      if (presentIdx !== null) {
        const frameList = sceneRef.current.elements.filter((x) => x.type === 'frame');
        if (frameList.length > 0 && (e.key === 'ArrowRight' || e.key === ' ')) {
          e.preventDefault();
          jumpToFrame((presentIdx + 1) % frameList.length);
          return;
        }
        if (frameList.length > 0 && e.key === 'ArrowLeft') {
          e.preventDefault();
          jumpToFrame((presentIdx - 1 + frameList.length) % frameList.length);
          return;
        }
      }

      if (mod && e.key.toLowerCase() === 'z') {
        e.preventDefault();
        if (e.shiftKey) redo();
        else undo();
        return;
      }
      if ((e.key === 'Delete' || e.key === 'Backspace') && selectedId) {
        e.preventDefault();
        const delId = selectedId;
        const prev = sceneRef.current;
        commitScene((p) => ({ ...p, elements: p.elements.filter((el) => el.id !== delId) }));
        setSelectedId(null);
        pushToast({
          kind: 'undo',
          message: 'Deleted element',
          onUndo: () => {
            setScene(prev);
            scheduleSave(prev);
          },
        });
        return;
      }
      if (!mod && !e.altKey) {
        const toolKeys: Record<string, Tool> = {
          v: 'select',
          h: 'pan',
          r: 'rect',
          o: 'ellipse',
          d: 'diamond',
          a: 'arrow',
          p: 'pen',
          s: 'sticky',
          t: 'text',
          f: 'frame',
        };
        const mapped = toolKeys[e.key.toLowerCase()];
        if (mapped) {
          e.preventDefault();
          setTool(mapped);
        }
      }
    };
    const onWinCmd = (ev: Event) => {
      if ((ev as CustomEvent<string>).detail === 'save') void flushSaveNow();
    };
    window.addEventListener('keydown', onKey);
    window.addEventListener('mote:window-command', onWinCmd);
    return () => {
      window.removeEventListener('keydown', onKey);
      window.removeEventListener('mote:window-command', onWinCmd);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [commitScene, editingId, flushSaveNow, presentIdx, pushToast, redo, scheduleSave, selectedId, tool, undo]);

  const clientToWorld = (clientX: number, clientY: number) => {
    const rect = svgRef.current?.getBoundingClientRect();
    const sx = clientX - (rect?.left ?? 0);
    const sy = clientY - (rect?.top ?? 0);
    const vp = viewportRef.current;
    return {
      x: (sx - vp.x) / vp.zoom,
      y: (sy - vp.y) / vp.zoom,
    };
  };

  const handlePointerDown = (e: React.PointerEvent<SVGSVGElement>) => {
    if (e.button === 1 || tool === 'pan') {
      const vp = viewportRef.current;
      dragRef.current = {
        mode: 'pan',
        startX: e.clientX,
        startY: e.clientY,
        origX: vp.x,
        origY: vp.y,
      };
      return;
    }
    const pt = clientToWorld(e.clientX, e.clientY);
    if (tool === 'select') {
      setSelectedId(null);
      setEditingId(null);
      return;
    }
    const id = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
    const stroke = 'ink';
    const fill = tool === 'sticky' ? '' : tool === 'frame' ? 'transparent' : 'tint-blue';

    const base: WhiteboardElement = {
      id,
      type: tool,
      x: pt.x,
      y: pt.y,
      width: tool === 'sticky' ? 180 : tool === 'text' ? 160 : 4,
      height: tool === 'sticky' ? 120 : tool === 'text' ? 36 : 4,
      strokeColor: stroke,
      fillColor: fill,
      tone: tool === 'sticky' ? 'sun' : undefined,
      strokeWidth: 2,
      strokeStyle: 'solid',
      opacity: 1,
      zIndex: scene.elements.length,
      text: '',
      title: tool === 'frame' ? `Slide ${scene.elements.filter((el) => el.type === 'frame').length + 1}` : undefined,
      points: tool === 'pen' ? [[0, 0, 0.5]] : undefined,
      startPoint: tool === 'arrow' ? { x: pt.x, y: pt.y } : undefined,
      endPoint: tool === 'arrow' ? { x: pt.x + 1, y: pt.y + 1 } : undefined,
      routing: tool === 'arrow' ? 'curved' : undefined,
      endArrowhead: tool === 'arrow' ? 'arrow' : undefined,
    };

    commitScene((prev) => ({ ...prev, elements: [...prev.elements, base] }));
    setSelectedId(id);

    if (tool === 'text' || tool === 'sticky') {
      setEditingId(id);
      setTool('select');
      return;
    }

    dragRef.current = {
      mode: tool === 'pen' ? 'pen' : tool === 'arrow' ? 'arrow' : 'draw',
      startX: pt.x,
      startY: pt.y,
      origX: pt.x,
      origY: pt.y,
      targetId: id,
    };
  };

  const handlePointerMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const drag = dragRef.current;
    if (!drag) return;
    if (drag.mode === 'pan') {
      const dx = e.clientX - drag.startX;
      const dy = e.clientY - drag.startY;
      viewportRef.current = { ...viewportRef.current, x: drag.origX + dx, y: drag.origY + dy };
      scheduleViewportDomSync();
      return;
    }
    const pt = clientToWorld(e.clientX, e.clientY);
    if (drag.mode === 'move' && drag.targetId) {
      const dx = pt.x - drag.startX;
      const dy = pt.y - drag.startY;
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) => {
          if (el.id !== drag.targetId) return el;
          if (el.type === 'arrow' || el.type === 'line') {
            const origEl = preDragSceneRef.current?.elements.find((o) => o.id === el.id) ?? el;
            const s = origEl.startPoint || { x: origEl.x, y: origEl.y };
            const t = origEl.endPoint || { x: origEl.x + origEl.width, y: origEl.y + origEl.height };
            return {
              ...el,
              x: drag.origX + dx,
              y: drag.origY + dy,
              startPoint: { x: s.x + dx, y: s.y + dy },
              endPoint: { x: t.x + dx, y: t.y + dy },
            };
          }
          return { ...el, x: drag.origX + dx, y: drag.origY + dy };
        }),
      }));
    } else if (drag.mode === 'draw' && drag.targetId) {
      const x = Math.min(drag.startX, pt.x);
      const y = Math.min(drag.startY, pt.y);
      const width = Math.max(12, Math.abs(pt.x - drag.startX));
      const height = Math.max(12, Math.abs(pt.y - drag.startY));
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) => (el.id === drag.targetId ? { ...el, x, y, width, height } : el)),
      }));
    } else if (drag.mode === 'pen' && drag.targetId) {
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) =>
          el.id === drag.targetId
            ? { ...el, points: [...(el.points || []), [pt.x - el.x, pt.y - el.y, e.pressure || 0.5]] }
            : el,
        ),
      }));
    } else if (drag.mode === 'arrow' && drag.targetId) {
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) =>
          el.id === drag.targetId ? { ...el, endPoint: { x: pt.x, y: pt.y } } : el,
        ),
      }));
    }
  };

  const handlePointerUp = () => {
    if (!dragRef.current) return;
    const mode = dragRef.current.mode;
    dragRef.current = null;
    if (mode === 'pan') {
      commitViewportToReact();
      return;
    }
    if (mode === 'move' && preDragSceneRef.current) {
      const snap = preDragSceneRef.current;
      preDragSceneRef.current = null;
      setUndoStack((u) => [...u.slice(-39), snap]);
      setRedoStack([]);
    }
    scheduleSave(sceneRef.current);
    if (tool !== 'pen') setTool('select');
  };

  const frames = useMemo(() => scene.elements.filter((e) => e.type === 'frame'), [scene.elements]);

  // Viewport culling + paint Frames strictly behind all other elements
  const visibleElements = useMemo(() => {
    const vp = scene.viewport;
    const zoom = Math.max(0.2, vp.zoom);
    const pad = 360 / zoom;
    const minX = -vp.x / zoom - pad;
    const minY = -vp.y / zoom - pad;
    const maxX = (canvasSize.w - vp.x) / zoom + pad;
    const maxY = (canvasSize.h - vp.y) / zoom + pad;
    const kept = scene.elements.filter((el) => {
      if (el.id === selectedId || el.id === editingId || el.type === 'frame') return true;
      if (el.type === 'arrow' || el.type === 'line') {
        const s = el.startPoint || { x: el.x, y: el.y };
        const t = el.endPoint || { x: el.x + el.width, y: el.y + el.height };
        const x0 = Math.min(s.x, t.x);
        const y0 = Math.min(s.y, t.y);
        const x1 = Math.max(s.x, t.x);
        const y1 = Math.max(s.y, t.y);
        return x1 >= minX && x0 <= maxX && y1 >= minY && y0 <= maxY;
      }
      const w = Math.max(el.width || 260, 40);
      const h = Math.max(el.height || 140, 40);
      return el.x + w >= minX && el.x <= maxX && el.y + h >= minY && el.y <= maxY;
    });
    const bgFrames = kept.filter((e) => e.type === 'frame');
    const fgOthers = kept.filter((e) => e.type !== 'frame');
    return [...bgFrames, ...fgOthers];
  }, [canvasSize.h, canvasSize.w, editingId, scene.elements, scene.viewport, selectedId]);

  const jumpToFrame = (idx: number) => {
    const f = frames[idx];
    if (!f || !svgRef.current) return;
    const rect = svgRef.current.getBoundingClientRect();
    const zoom = Math.min(rect.width / (f.width + 80), rect.height / (f.height + 80), 2);
    setScene((prev) => ({
      ...prev,
      viewport: {
        zoom,
        x: rect.width / 2 - (f.x + f.width / 2) * zoom,
        y: rect.height / 2 - (f.y + f.height / 2) * zoom,
      },
    }));
    setPresentIdx(idx);
  };

  const handleExportSVG = async () => {
    try {
      await flushSaveNow();
      const svg = await api.exportWhiteboardSvg(whiteboardId);
      if (window.moteDesktop) {
        const saved = await window.moteDesktop.saveFile({
          title: 'Export Canvas SVG',
          defaultPath: `${title.replace(/[/\\:*?"<>|]/g, '_')}.svg`,
          content: svg,
          filters: [{ name: 'SVG Image', extensions: ['svg'] }],
        });
        if (saved) pushToast({ kind: 'success', message: 'Exported SVG' });
      } else {
        await navigator.clipboard.writeText(svg);
        pushToast({ kind: 'success', message: 'Copied SVG to clipboard' });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Export failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleCopyMermaid = async () => {
    try {
      await flushSaveNow();
      const res = await api.whiteboardToMermaid(whiteboardId);
      await navigator.clipboard.writeText(res.code);
      pushToast({ kind: 'success', message: 'Copied Mermaid diagram to clipboard' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Export Mermaid failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const tools: Array<[Tool, string, React.ComponentType<{ className?: string }>]> = [
    ['select', 'Select', MousePointer2],
    ['pan', 'Pan', Hand],
    ['rect', 'Rectangle', Square],
    ['ellipse', 'Ellipse', Circle],
    ['diamond', 'Diamond', Diamond],
    ['arrow', 'Connector', ArrowUpRight],
    ['pen', 'Freehand', PenTool],
    ['sticky', 'Sticky Note', StickyNote],
    ['text', 'Text', Type],
    ['frame', 'Frame / Slide', Frame],
  ];

  return (
    <div className="relative flex h-full w-full flex-col overflow-hidden select-none">
      {loadError && (
        <div className="absolute top-16 left-1/2 z-30 flex -translate-x-1/2 items-center gap-3 rounded-xl border border-red-500/35 bg-red-500/12 px-4 py-2 text-xs text-red-600 dark:text-red-400">
          <span>Failed to load canvas: {loadError}</span>
          <button
            type="button"
            onClick={() => {
              setLoadError(null);
              void api
                .getWhiteboard(whiteboardId)
                .then((wb) => {
                  setTitle(wb.title || 'Untitled Canvas');
                  setScene(parseScene(wb.scene_json));
                })
                .catch((err) => setLoadError(err instanceof Error ? err.message : 'Failed to load canvas'));
            }}
            className="underline cursor-pointer"
          >
            Retry
          </button>
        </div>
      )}
      {/* Top Floating Toolbar (mote-chrome avoids full-viewport SVG backdrop-filter GPU readback) */}
      <div className="mote-chrome absolute top-3 left-1/2 z-20 flex -translate-x-1/2 items-center gap-1 rounded-2xl border px-2 py-1.5 shadow-lg">
        <input
          value={title}
          onChange={(e) => {
            setTitle(e.target.value);
            scheduleSave(scene, e.target.value);
          }}
          className="w-36 bg-transparent px-2 text-xs font-semibold outline-none"
        />
        <div className="h-4 w-px bg-[var(--mote-border)]" />
        {tools.map(([id, label, Icon]) => (
          <button
            key={id}
            type="button"
            title={label}
            onClick={() => setTool(id)}
            className={`rounded-xl p-1.5 cursor-pointer ${
              tool === id ? 'bg-[var(--mote-accent)] text-white' : 'text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Icon className="h-4 w-4" />
          </button>
        ))}
        <div className="h-4 w-px bg-[var(--mote-border)]" />
        <button type="button" title="Undo" onClick={undo} disabled={undoStack.length === 0} className="rounded-xl p-1.5 text-[var(--mote-muted)] disabled:opacity-35 cursor-pointer">
          <Undo2 className="h-4 w-4" />
        </button>
        <button type="button" title="Redo" onClick={redo} disabled={redoStack.length === 0} className="rounded-xl p-1.5 text-[var(--mote-muted)] disabled:opacity-35 cursor-pointer">
          <Redo2 className="h-4 w-4" />
        </button>
        {selectedId && (
          <button
            type="button"
            title="Delete selected"
            onClick={() => {
              commitScene((p) => ({ ...p, elements: p.elements.filter((el) => el.id !== selectedId) }));
              setSelectedId(null);
            }}
            className="rounded-xl p-1.5 text-red-500 hover:bg-red-500/12 cursor-pointer"
          >
            <Trash2 className="h-4 w-4" />
          </button>
        )}
        <div className="h-4 w-px bg-[var(--mote-border)]" />
        {frames.length > 0 && (
          <div className="flex items-center gap-0.5">
            <button
              type="button"
              title="Present Frames (←/→ to navigate, Esc to exit)"
              onClick={() => jumpToFrame(presentIdx === null ? 0 : (presentIdx + 1) % frames.length)}
              className="inline-flex items-center gap-1 rounded-xl px-2 py-1 text-xs text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Play className="h-3.5 w-3.5" />
              {presentIdx !== null ? `${presentIdx + 1}/${frames.length}` : 'Present'}
            </button>
            {presentIdx !== null && (
              <button
                type="button"
                title="Exit presentation (Esc)"
                onClick={() => setPresentIdx(null)}
                className="rounded-lg px-1.5 py-0.5 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                ×
              </button>
            )}
          </div>
        )}
        <button type="button" title="Copy Mermaid" onClick={() => void handleCopyMermaid()} className="rounded-xl p-1.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
          <Code className="h-4 w-4" />
        </button>
        <button type="button" title="Export SVG" onClick={() => void handleExportSVG()} className="rounded-xl p-1.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
          <Download className="h-4 w-4" />
        </button>
      </div>

      {/* Zoom pill */}
      <div className="mote-chrome absolute bottom-4 right-4 z-20 flex items-center gap-1 rounded-xl border px-2 py-1 text-xs shadow-md">
        <button
          type="button"
          onClick={() => setScene((p) => ({ ...p, viewport: { ...p.viewport, zoom: Math.max(0.2, p.viewport.zoom * 0.85) } }))}
          className="rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          <ZoomOut className="h-3.5 w-3.5" />
        </button>
        <span ref={zoomLabelRef} className="w-11 text-center font-mono">
          {Math.round(scene.viewport.zoom * 100)}%
        </span>
        <button
          type="button"
          onClick={() => setScene((p) => ({ ...p, viewport: { ...p.viewport, zoom: Math.min(4, p.viewport.zoom * 1.15) } }))}
          className="rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          <ZoomIn className="h-3.5 w-3.5" />
        </button>
      </div>

      {/* Infinite Vector SVG Canvas */}
      <svg
        ref={svgRef}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={handlePointerUp}
        style={{ contain: 'strict' }}
        className={`h-full w-full ${tool === 'pan' ? 'cursor-grab' : tool === 'select' ? 'cursor-default' : 'cursor-crosshair'}`}
      >
        <defs>
          <pattern
            ref={gridPatternRef}
            id="mote-canvas-grid"
            width={24 * scene.viewport.zoom}
            height={24 * scene.viewport.zoom}
            patternUnits="userSpaceOnUse"
            x={scene.viewport.x % (24 * scene.viewport.zoom)}
            y={scene.viewport.y % (24 * scene.viewport.zoom)}
          >
            <circle cx={1.5} cy={1.5} r={1} fill={isDark ? 'rgba(255,255,255,0.11)' : 'rgba(15,23,42,0.11)'} />
          </pattern>
          <marker id="mote-arrowhead" markerWidth="10" markerHeight="7" refX="8" refY="3.5" orient="auto">
            <polygon points="0 0, 10 3.5, 0 7" fill={isDark ? '#e2e8f0' : '#1e293b'} />
          </marker>
        </defs>

        <rect width="100%" height="100%" fill="url(#mote-canvas-grid)" />

        <g ref={viewportGRef} transform={`translate(${scene.viewport.x}, ${scene.viewport.y}) scale(${scene.viewport.zoom})`}>
          {visibleElements.map((el) => {
            const isSel = selectedId === el.id;
            const elOpacity = typeof el.opacity === 'number' ? el.opacity : 1;
            const resolvedStroke = resolveCanvasStroke(el.strokeColor, isDark);
            const onElDown = (ev: React.PointerEvent) => {
              if (tool !== 'select' || el.locked) return;
              ev.stopPropagation();
              setSelectedId(el.id);
              const pt = clientToWorld(ev.clientX, ev.clientY);
              preDragSceneRef.current = sceneRef.current;
              dragRef.current = {
                mode: 'move',
                startX: pt.x,
                startY: pt.y,
                origX: el.x,
                origY: el.y,
                targetId: el.id,
              };
            };

            if (el.type === 'arrow' || el.type === 'line') {
              const s = el.startPoint || { x: el.x, y: el.y };
              const t = el.endPoint || { x: el.x + el.width, y: el.y + el.height };
              const mx = (s.x + t.x) / 2;
              const my = (s.y + t.y) / 2;
              const d =
                el.routing === 'orthogonal'
                  ? `M ${s.x} ${s.y} L ${mx} ${s.y} L ${mx} ${t.y} L ${t.x} ${t.y}`
                  : el.routing === 'curved'
                    ? `M ${s.x} ${s.y} Q ${mx} ${s.y} ${t.x} ${t.y}`
                    : `M ${s.x} ${s.y} L ${t.x} ${t.y}`;
              const hasEndArrow = el.endArrowhead !== 'none' && (el.endArrowhead === 'arrow' || el.type === 'arrow');
              const hasStartArrow = el.startArrowhead === 'arrow';
              return (
                <g key={el.id} opacity={elOpacity} onPointerDown={onElDown}>
                  <path
                    d={d}
                    fill="none"
                    stroke={isSel ? '#007aff' : resolvedStroke}
                    strokeWidth={el.strokeWidth || 2}
                    strokeDasharray={el.strokeStyle === 'dashed' ? '6 4' : undefined}
                    markerStart={hasStartArrow ? 'url(#mote-arrowhead)' : undefined}
                    markerEnd={hasEndArrow ? 'url(#mote-arrowhead)' : undefined}
                  />
                  {el.label && (
                    <text x={mx} y={my - 6} textAnchor="middle" fontSize={12} fill={isDark ? '#f1f5f9' : '#0f172a'}>
                      {el.label}
                    </text>
                  )}
                </g>
              );
            }

            if (el.type === 'pen' && el.points?.length) {
              return (
                <g key={el.id} opacity={elOpacity} transform={`translate(${el.x}, ${el.y})`} onPointerDown={onElDown}>
                  <path d={getCachedPenPath(el)} fill={resolvedStroke} />
                </g>
              );
            }

            if (el.type === 'image') {
              const imgUrl = el.sha256 ? api.blobUrl(el.sha256) : '';
              return (
                <g key={el.id} opacity={elOpacity} transform={`translate(${el.x}, ${el.y})`} onPointerDown={onElDown}>
                  {imgUrl ? (
                    <image
                      href={imgUrl}
                      width={el.width || 240}
                      height={el.height || 180}
                      preserveAspectRatio="xMidYMid meet"
                    />
                  ) : (
                    <rect
                      width={el.width || 240}
                      height={el.height || 180}
                      rx={10}
                      fill={isDark ? '#1e222b' : '#f1f5f9'}
                      stroke={isSel ? '#007aff' : resolvedStroke}
                      strokeDasharray="6 4"
                    />
                  )}
                  {isSel && (
                    <rect
                      width={el.width || 240}
                      height={el.height || 180}
                      rx={8}
                      fill="none"
                      stroke="#007aff"
                      strokeWidth={2}
                    />
                  )}
                </g>
              );
            }

            if (el.type === 'noteCard' || el.type === 'notecard') {
              return (
                <g
                  key={el.id}
                  opacity={elOpacity}
                  transform={`translate(${el.x}, ${el.y})`}
                  onPointerDown={onElDown}
                  onDoubleClick={() => el.noteId && navigate({ kind: 'note', noteId: el.noteId })}
                >
                  <rect
                    width={el.width || 260}
                    height={el.height || 140}
                    rx={14}
                    fill={isDark ? '#1e222b' : '#ffffff'}
                    stroke={isSel ? '#007aff' : isDark ? 'rgba(255,255,255,0.14)' : 'rgba(15,23,42,0.14)'}
                    strokeWidth={isSel ? 2 : 1.2}
                  />
                  <text x={14} y={26} fontSize={13} fontWeight={600} fill={isDark ? '#f1f5f9' : '#0f172a'}>
                    {(el.title || 'NoteCard').slice(0, 34)}
                  </text>
                  {el.folderPath && (
                    <text x={14} y={44} fontSize={10} fill={isDark ? '#64748b' : '#94a3b8'}>
                      {el.folderPath.slice(0, 42)}
                    </text>
                  )}
                  <text x={14} y={el.folderPath ? 64 : 50} fontSize={11} fill={isDark ? '#94a3b8' : '#64748b'}>
                    {(el.excerpt || 'Double-click to open note').slice(0, 44)}
                  </text>
                </g>
              );
            }

            const stroke = isSel ? '#007aff' : resolvedStroke;
            const fill = resolveCanvasFill(el.fillColor, el.tone, el.type === 'sticky', isDark);
            const dash = el.type === 'frame' || el.strokeStyle === 'dashed' ? '6 4' : undefined;
            const radius = el.cornerRadius ?? (el.type === 'frame' ? 14 : 10);
            const textColor = el.type === 'sticky' ? (isDark ? '#fef9c3' : '#1e293b') : isDark ? '#f1f5f9' : '#0f172a';
            return (
              <g
                key={el.id}
                opacity={elOpacity}
                transform={`translate(${el.x}, ${el.y})`}
                onPointerDown={onElDown}
                onDoubleClick={(ev) => {
                  ev.stopPropagation();
                  if (!el.locked) setEditingId(el.id);
                }}
              >
                {el.type === 'ellipse' ? (
                  <ellipse
                    cx={el.width / 2}
                    cy={el.height / 2}
                    rx={el.width / 2}
                    ry={el.height / 2}
                    fill={fill}
                    stroke={stroke}
                    strokeWidth={el.strokeWidth || 2}
                    strokeDasharray={dash}
                  />
                ) : el.type === 'diamond' ? (
                  <polygon
                    points={`${el.width / 2},0 ${el.width},${el.height / 2} ${el.width / 2},${el.height} 0,${el.height / 2}`}
                    fill={fill}
                    stroke={stroke}
                    strokeWidth={el.strokeWidth || 2}
                    strokeDasharray={dash}
                  />
                ) : (
                  <rect
                    width={el.width}
                    height={el.height}
                    rx={radius}
                    fill={el.type === 'text' ? 'transparent' : fill}
                    stroke={el.type === 'text' && !isSel ? 'transparent' : stroke}
                    strokeWidth={el.type === 'frame' ? 1.5 : el.strokeWidth || 2}
                    strokeDasharray={dash}
                  />
                )}
                {el.type === 'frame' && (
                  <text x={10} y={-8} fontSize={12} fontWeight={600} fill={isDark ? '#94a3b8' : '#475569'}>
                    {el.title || 'Frame'}
                  </text>
                )}
                {editingId === el.id ? (
                  <foreignObject x={6} y={6} width={Math.max(80, el.width - 12)} height={Math.max(30, el.height - 12)}>
                    <textarea
                      autoFocus
                      defaultValue={el.type === 'frame' ? el.title || '' : el.text || ''}
                      placeholder="Type something…"
                      onKeyDown={(ev) => {
                        if (ev.key === 'Escape') {
                          ev.preventDefault();
                          ev.stopPropagation();
                          setEditingId(null);
                        }
                      }}
                      onBlur={(ev) => {
                        const val = ev.target.value;
                        commitScene((prev) => ({
                          ...prev,
                          elements: prev.elements.map((x) =>
                            x.id === el.id ? (x.type === 'frame' ? { ...x, title: val || 'Frame' } : { ...x, text: val }) : x,
                          ),
                        }));
                        setEditingId(null);
                      }}
                      className="h-full w-full resize-none bg-transparent text-center text-xs outline-none"
                      style={{ color: textColor }}
                    />
                  </foreignObject>
                ) : (
                  el.text && (
                    <text
                      x={el.width / 2}
                      y={el.height / 2}
                      textAnchor="middle"
                      dominantBaseline="central"
                      fontSize={el.fontSize || 13}
                      fill={textColor}
                    >
                      {el.text}
                    </text>
                  )
                )}
              </g>
            );
          })}
        </g>
      </svg>
    </div>
  );
}

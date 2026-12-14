import React, { useCallback, useEffect, useRef, useState } from 'react';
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

  const svgRef = useRef<SVGSVGElement | null>(null);
  const dragRef = useRef<{
    mode: 'pan' | 'move' | 'draw' | 'pen' | 'arrow';
    startX: number;
    startY: number;
    origX: number;
    origY: number;
    targetId?: string;
  } | null>(null);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    let active = true;
    void api.getWhiteboard(whiteboardId).then((wb) => {
      if (!active) return;
      setTitle(wb.title || 'Untitled Canvas');
      setScene(parseScene(wb.scene_json));
    }).catch(() => {});
    return () => {
      active = false;
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
    };
  }, [api, whiteboardId]);

  const scheduleSave = useCallback(
    (nextScene: WhiteboardScene, nextTitle?: string) => {
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      saveTimerRef.current = setTimeout(() => {
        void api.updateWhiteboard(whiteboardId, {
          title: nextTitle,
          scene_json: nextScene,
        }).catch(() => {});
      }, 400);
    },
    [api, whiteboardId],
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

  const undo = () => {
    setUndoStack((u) => {
      if (u.length === 0) return u;
      const last = u[u.length - 1];
      setRedoStack((r) => [...r, scene]);
      setScene(last);
      scheduleSave(last);
      return u.slice(0, -1);
    });
  };

  const redo = () => {
    setRedoStack((r) => {
      if (r.length === 0) return r;
      const next = r[r.length - 1];
      setUndoStack((u) => [...u, scene]);
      setScene(next);
      scheduleSave(next);
      return r.slice(0, -1);
    });
  };

  const clientToWorld = (clientX: number, clientY: number) => {
    const rect = svgRef.current?.getBoundingClientRect();
    const sx = clientX - (rect?.left ?? 0);
    const sy = clientY - (rect?.top ?? 0);
    return {
      x: (sx - scene.viewport.x) / scene.viewport.zoom,
      y: (sy - scene.viewport.y) / scene.viewport.zoom,
    };
  };

  const handlePointerDown = (e: React.PointerEvent<SVGSVGElement>) => {
    if (e.button === 1 || tool === 'pan') {
      dragRef.current = {
        mode: 'pan',
        startX: e.clientX,
        startY: e.clientY,
        origX: scene.viewport.x,
        origY: scene.viewport.y,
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
    const stroke = isDark ? '#e2e8f0' : '#1e293b';
    const fill =
      tool === 'sticky'
        ? '#fef08a'
        : tool === 'frame'
          ? 'transparent'
          : isDark
            ? 'rgba(59,156,255,0.12)'
            : 'rgba(0,122,255,0.08)';

    const base: WhiteboardElement = {
      id,
      type: tool,
      x: pt.x,
      y: pt.y,
      width: tool === 'sticky' ? 180 : tool === 'text' ? 160 : 4,
      height: tool === 'sticky' ? 120 : tool === 'text' ? 36 : 4,
      strokeColor: stroke,
      fillColor: fill,
      strokeWidth: 2,
      strokeStyle: 'solid',
      opacity: 1,
      zIndex: scene.elements.length,
      text: tool === 'text' ? 'Type text' : tool === 'sticky' ? 'Sticky note' : '',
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
      setScene((prev) => ({ ...prev, viewport: { ...prev.viewport, x: drag.origX + dx, y: drag.origY + dy } }));
      return;
    }
    const pt = clientToWorld(e.clientX, e.clientY);
    if (drag.mode === 'move' && drag.targetId) {
      const dx = pt.x - drag.startX;
      const dy = pt.y - drag.startY;
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) =>
          el.id === drag.targetId ? { ...el, x: drag.origX + dx, y: drag.origY + dy } : el,
        ),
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
    const wasDraw = dragRef.current.mode !== 'pan';
    dragRef.current = null;
    if (wasDraw) {
      scheduleSave(scene);
      if (tool !== 'pen') setTool('select');
    }
  };

  const handleWheel = (e: React.WheelEvent<SVGSVGElement>) => {
    e.preventDefault();
    if (e.ctrlKey || e.metaKey) {
      const factor = e.deltaY < 0 ? 1.08 : 0.92;
      setScene((prev) => ({
        ...prev,
        viewport: { ...prev.viewport, zoom: Math.max(0.2, Math.min(4, prev.viewport.zoom * factor)) },
      }));
    } else {
      setScene((prev) => ({
        ...prev,
        viewport: { ...prev.viewport, x: prev.viewport.x - e.deltaX, y: prev.viewport.y - e.deltaY },
      }));
    }
  };

  const frames = scene.elements.filter((e) => e.type === 'frame');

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
      const svg = await api.exportWhiteboardSvg(whiteboardId);
      if (window.moteDesktop) {
        const saved = await window.moteDesktop.saveFile({
          title: 'Export Canvas SVG',
          defaultPath: `${title.replace(/[/\\:*?"<>|]/g, '_')}.svg`,
          content: svg,
          filters: [{ name: 'SVG Image', extensions: ['svg'] }],
        });
        if (saved) pushToast({ kind: 'success', message: 'Exported SVG' });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Export failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleCopyMermaid = async () => {
    try {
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
      {/* Top Floating Toolbar */}
      <div className="mote-glass absolute top-3 left-1/2 z-20 flex -translate-x-1/2 items-center gap-1 rounded-2xl px-2 py-1.5 shadow-lg">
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
          <button
            type="button"
            title="Present Frames"
            onClick={() => jumpToFrame(presentIdx === null ? 0 : (presentIdx + 1) % frames.length)}
            className="inline-flex items-center gap-1 rounded-xl px-2 py-1 text-xs text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Play className="h-3.5 w-3.5" />
            {presentIdx !== null ? `${presentIdx + 1}/${frames.length}` : 'Present'}
          </button>
        )}
        <button type="button" title="Copy Mermaid" onClick={() => void handleCopyMermaid()} className="rounded-xl p-1.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
          <Code className="h-4 w-4" />
        </button>
        <button type="button" title="Export SVG" onClick={() => void handleExportSVG()} className="rounded-xl p-1.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
          <Download className="h-4 w-4" />
        </button>
      </div>

      {/* Zoom pill */}
      <div className="mote-glass absolute bottom-4 right-4 z-20 flex items-center gap-1 rounded-xl px-2 py-1 text-xs">
        <button
          type="button"
          onClick={() => setScene((p) => ({ ...p, viewport: { ...p.viewport, zoom: Math.max(0.2, p.viewport.zoom * 0.85) } }))}
          className="rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          <ZoomOut className="h-3.5 w-3.5" />
        </button>
        <span className="w-11 text-center font-mono">{Math.round(scene.viewport.zoom * 100)}%</span>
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
        onWheel={handleWheel}
        className={`h-full w-full ${tool === 'pan' ? 'cursor-grab' : tool === 'select' ? 'cursor-default' : 'cursor-crosshair'}`}
      >
        <defs>
          <pattern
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

        <g transform={`translate(${scene.viewport.x}, ${scene.viewport.y}) scale(${scene.viewport.zoom})`}>
          {scene.elements.map((el) => {
            const isSel = selectedId === el.id;
            const onElDown = (ev: React.PointerEvent) => {
              if (tool !== 'select') return;
              ev.stopPropagation();
              setSelectedId(el.id);
              const pt = clientToWorld(ev.clientX, ev.clientY);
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
              return (
                <g key={el.id} onPointerDown={onElDown}>
                  <path
                    d={d}
                    fill="none"
                    stroke={el.strokeColor || (isDark ? '#e2e8f0' : '#1e293b')}
                    strokeWidth={el.strokeWidth || 2}
                    strokeDasharray={el.strokeStyle === 'dashed' ? '6 4' : undefined}
                    markerEnd={el.type === 'arrow' ? 'url(#mote-arrowhead)' : undefined}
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
              const outline = getStroke(el.points, { size: (el.strokeWidth || 2) * 2.5, thinning: 0.5, smoothing: 0.5 });
              return (
                <g key={el.id} transform={`translate(${el.x}, ${el.y})`} onPointerDown={onElDown}>
                  <path d={strokeToSvgPath(outline)} fill={el.strokeColor || (isDark ? '#f1f5f9' : '#0f172a')} />
                </g>
              );
            }

            if (el.type === 'notecard') {
              return (
                <g key={el.id} transform={`translate(${el.x}, ${el.y})`} onPointerDown={onElDown} onDoubleClick={() => el.noteId && navigate({ kind: 'note', noteId: el.noteId })}>
                  <rect
                    width={el.width || 260}
                    height={el.height || 140}
                    rx={14}
                    fill={isDark ? '#1e222b' : '#ffffff'}
                    stroke={isSel ? '#007aff' : isDark ? 'rgba(255,255,255,0.14)' : 'rgba(15,23,42,0.14)'}
                    strokeWidth={isSel ? 2 : 1.2}
                  />
                  <text x={14} y={26} fontSize={13} fontWeight={600} fill={isDark ? '#f1f5f9' : '#0f172a'}>
                    {el.title || 'NoteCard'}
                  </text>
                  <text x={14} y={48} fontSize={11} fill={isDark ? '#94a3b8' : '#64748b'}>
                    {(el.excerpt || 'Double-click to open note').slice(0, 42)}
                  </text>
                </g>
              );
            }

            const stroke = isSel ? '#007aff' : el.strokeColor || (isDark ? '#cbd5e1' : '#334155');
            const fill = el.fillColor || 'transparent';
            return (
              <g
                key={el.id}
                transform={`translate(${el.x}, ${el.y})`}
                onPointerDown={onElDown}
                onDoubleClick={(ev) => {
                  ev.stopPropagation();
                  setEditingId(el.id);
                }}
              >
                {el.type === 'ellipse' ? (
                  <ellipse cx={el.width / 2} cy={el.height / 2} rx={el.width / 2} ry={el.height / 2} fill={fill} stroke={stroke} strokeWidth={el.strokeWidth || 2} />
                ) : el.type === 'diamond' ? (
                  <polygon
                    points={`${el.width / 2},0 ${el.width},${el.height / 2} ${el.width / 2},${el.height} 0,${el.height / 2}`}
                    fill={fill}
                    stroke={stroke}
                    strokeWidth={el.strokeWidth || 2}
                  />
                ) : (
                  <rect
                    width={el.width}
                    height={el.height}
                    rx={el.type === 'sticky' ? 10 : el.type === 'frame' ? 14 : 10}
                    fill={el.type === 'text' ? 'transparent' : fill}
                    stroke={el.type === 'text' && !isSel ? 'transparent' : stroke}
                    strokeWidth={el.type === 'frame' ? 1.5 : el.strokeWidth || 2}
                    strokeDasharray={el.type === 'frame' ? '6 4' : undefined}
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
                      defaultValue={el.text || ''}
                      onBlur={(ev) => {
                        const val = ev.target.value;
                        commitScene((prev) => ({
                          ...prev,
                          elements: prev.elements.map((x) => (x.id === el.id ? { ...x, text: val } : x)),
                        }));
                        setEditingId(null);
                      }}
                      className="h-full w-full resize-none bg-transparent text-center text-xs outline-none"
                      style={{ color: el.type === 'sticky' ? '#1e293b' : isDark ? '#f1f5f9' : '#0f172a' }}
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
                      fill={el.type === 'sticky' ? '#1e293b' : isDark ? '#f1f5f9' : '#0f172a'}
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

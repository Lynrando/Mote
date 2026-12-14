import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  forceCenter,
  forceCollide,
  forceLink,
  forceManyBody,
  forceSimulation,
  type Simulation,
  type SimulationLinkDatum,
  type SimulationNodeDatum,
} from 'd3-force';
import { Globe, RotateCcw, ZoomIn, ZoomOut } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft } from '../components/TopbarSlot';
import type { GraphData } from '../types/mote';

interface SimNode extends SimulationNodeDatum {
  id: string;
  kind: 'note' | 'collection' | 'whiteboard';
  label: string;
  folder_id?: string;
  tags?: string[];
  degree: number;
  x: number;
  y: number;
  vx: number;
  vy: number;
}

interface SimLink extends SimulationLinkDatum<SimNode> {
  source: string | SimNode;
  target: string | SimNode;
}

type ColorBy = 'type' | 'folder' | 'tag';

const COLOR_SWATCHES = ['#007aff', '#6366f1', '#10b981', '#f59e0b', '#ec4899', '#8b5cf6', '#06b6d4', '#ef4444'];

function hashColor(key: string): string {
  let h = 0;
  for (let i = 0; i < key.length; i++) h = (h * 31 + key.charCodeAt(i)) >>> 0;
  return COLOR_SWATCHES[h % COLOR_SWATCHES.length];
}

export default function GraphView({ focusId, useGlobalTopbar = false }: { focusId?: string; useGlobalTopbar?: boolean }) {
  const { api, workspace, isDark, navigate } = useWorkspace();
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const [data, setData] = useState<GraphData | null>(null);
  const [filter, setFilter] = useState('');
  const [scope, setScope] = useState<'global' | 'local'>(focusId ? 'local' : 'global');
  const [localCenterId, setLocalCenterId] = useState<string>(focusId || '');
  const [localHops, setLocalHops] = useState<1 | 2 | 3>(2);
  const [colorBy, setColorBy] = useState<ColorBy>('type');
  const [zoomPct, setZoomPct] = useState(100);
  const [canvasDim, setCanvasDim] = useState({ w: 1000, h: 700 });

  const nodesRef = useRef<SimNode[]>([]);
  const edgesRef = useRef<GraphData['edges']>([]);
  const simRef = useRef<Simulation<SimNode, SimLink> | null>(null);
  const vpRef = useRef({ x: 0, y: 0, zoom: 1 });
  const hoveredIdRef = useRef<string | null>(null);
  const draggingNodeRef = useRef<SimNode | null>(null);
  const panningRef = useRef<{ startX: number; startY: number; origX: number; origY: number; moved: boolean } | null>(null);
  const renderRef = useRef<() => void>(() => {});

  useEffect(() => {
    if (focusId) {
      setLocalCenterId(focusId);
      setScope('local');
    }
  }, [focusId]);

  useEffect(() => {
    void api.getGraph().then(setData).catch(() => {});
  }, [api]);

  // ResizeObserver so canvas stays 2× crisp on window / split resize
  useEffect(() => {
    const el = canvasRef.current;
    if (!el) return;
    const measure = () => {
      if (el.clientWidth > 0 && el.clientHeight > 0) {
        setCanvasDim({ w: el.clientWidth, h: el.clientHeight });
      }
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Compute filtered / N-hop local subgraph
  const subgraph = useMemo(() => {
    if (!data) return { nodes: [] as GraphData['nodes'], edges: [] as GraphData['edges'] };
    let nodes = data.nodes;
    let edges = data.edges;

    if (scope === 'local') {
      const center = localCenterId || nodes[0]?.id || '';
      if (center) {
        const adj = new Map<string, Set<string>>();
        for (const e of edges) {
          if (!adj.has(e.source)) adj.set(e.source, new Set());
          if (!adj.has(e.target)) adj.set(e.target, new Set());
          adj.get(e.source)!.add(e.target);
          adj.get(e.target)!.add(e.source);
        }
        const keep = new Set<string>([center]);
        let frontier = [center];
        for (let hop = 0; hop < localHops; hop++) {
          const next: string[] = [];
          for (const u of frontier) {
            for (const v of adj.get(u) || []) {
              if (!keep.has(v)) {
                keep.add(v);
                next.push(v);
              }
            }
          }
          frontier = next;
        }
        nodes = nodes.filter((n) => keep.has(n.id));
        edges = edges.filter((e) => keep.has(e.source) && keep.has(e.target));
      }
    }

    const q = filter.trim().toLowerCase();
    if (q) {
      nodes = nodes.filter((n) => n.label.toLowerCase().includes(q));
      const set = new Set(nodes.map((n) => n.id));
      edges = edges.filter((e) => set.has(e.source) && set.has(e.target));
    }

    return { nodes, edges };
  }, [data, filter, localCenterId, localHops, scope]);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const dpr = window.devicePixelRatio || 1;
    canvas.width = canvasDim.w * dpr;
    canvas.height = canvasDim.h * dpr;

    const w = canvasDim.w;
    const h = canvasDim.h;
    const prevPos = new Map(nodesRef.current.map((n) => [n.id, { x: n.x, y: n.y }]));
    const nodes: SimNode[] = subgraph.nodes.map((n, i) => {
      const prev = prevPos.get(n.id);
      if (prev) return { ...n, x: prev.x, y: prev.y, vx: 0, vy: 0 };
      const ang = (i / Math.max(1, subgraph.nodes.length)) * Math.PI * 2;
      const rad = Math.min(w, h) * 0.28 * (0.4 + ((i * 37) % 60) / 100);
      return { ...n, x: w / 2 + Math.cos(ang) * rad, y: h / 2 + Math.sin(ang) * rad, vx: 0, vy: 0 };
    });
    const byId = new Map(nodes.map((n) => [n.id, n]));
    nodesRef.current = nodes;
    edgesRef.current = subgraph.edges;

    const adjMap = new Map<string, Set<string>>();
    for (const e of subgraph.edges) {
      if (!adjMap.has(e.source)) adjMap.set(e.source, new Set());
      if (!adjMap.has(e.target)) adjMap.set(e.target, new Set());
      adjMap.get(e.source)!.add(e.target);
      adjMap.get(e.target)!.add(e.source);
    }

    const nodeColor = (n: SimNode) => {
      if (colorBy === 'folder') return n.folder_id ? hashColor(n.folder_id) : '#94a3b8';
      if (colorBy === 'tag') return n.tags && n.tags[0] ? hashColor(n.tags[0]) : '#94a3b8';
      return n.kind === 'collection' ? '#6366f1' : n.kind === 'whiteboard' ? '#10b981' : '#007aff';
    };

    const draw = () => {
      const vp = vpRef.current;
      const hoveredId = hoveredIdRef.current;
      const hoveredNeighbors = hoveredId ? adjMap.get(hoveredId) : null;

      ctx.save();
      ctx.scale(dpr, dpr);
      ctx.clearRect(0, 0, w, h);
      ctx.translate(vp.x, vp.y);
      ctx.scale(vp.zoom, vp.zoom);

      // Draw edges
      for (const e of subgraph.edges) {
        const a = byId.get(e.source);
        const b = byId.get(e.target);
        if (!a || !b) continue;
        const isLit = hoveredId ? e.source === hoveredId || e.target === hoveredId : false;
        ctx.beginPath();
        ctx.moveTo(a.x, a.y);
        ctx.lineTo(b.x, b.y);
        ctx.strokeStyle = isLit
          ? '#007aff'
          : hoveredId
            ? isDark ? 'rgba(148,163,184,0.06)' : 'rgba(71,85,105,0.06)'
            : isDark ? 'rgba(148,163,184,0.22)' : 'rgba(71,85,105,0.22)';
        ctx.lineWidth = isLit ? 1.8 / vp.zoom : 1 / vp.zoom;
        ctx.stroke();
      }

      // Draw nodes (rounded-square for Canvas, circle for Notes, diamond for Collections)
      ctx.font = `${11 / Math.max(0.65, Math.min(1.2, vp.zoom))}px -apple-system, sans-serif`;
      for (const n of nodes) {
        const r = Math.min(14, 5.5 + n.degree * 1.1);
        const isHov = hoveredId === n.id;
        const isNeighbor = hoveredNeighbors ? hoveredNeighbors.has(n.id) : false;
        const dimmed = Boolean(hoveredId && !isHov && !isNeighbor);
        ctx.globalAlpha = dimmed ? 0.18 : 1;
        ctx.fillStyle = nodeColor(n);

        ctx.beginPath();
        if (n.kind === 'whiteboard') {
          const s = r * 1.85;
          ctx.roundRect(n.x - s / 2, n.y - s / 2, s, s, 4);
        } else if (n.kind === 'collection') {
          ctx.moveTo(n.x, n.y - r * 1.25);
          ctx.lineTo(n.x + r * 1.25, n.y);
          ctx.lineTo(n.x, n.y + r * 1.25);
          ctx.lineTo(n.x - r * 1.25, n.y);
          ctx.closePath();
        } else {
          ctx.arc(n.x, n.y, r, 0, Math.PI * 2);
        }
        ctx.fill();

        if (isHov || (scope === 'local' && n.id === localCenterId)) {
          ctx.strokeStyle = isDark ? '#ffffff' : '#0f172a';
          ctx.lineWidth = 2 / vp.zoom;
          ctx.stroke();
        }

        ctx.fillStyle = isDark ? '#e2e8f0' : '#1e293b';
        ctx.textAlign = 'center';
        ctx.fillText(n.label.slice(0, 26), n.x, n.y + r + 14);
      }
      ctx.textAlign = 'start';

      ctx.globalAlpha = 1;
      ctx.restore();
    };

    renderRef.current = draw;

    const links: SimLink[] = subgraph.edges.map((e) => ({ source: e.source, target: e.target }));
    const sim = forceSimulation<SimNode>(nodes)
      .force(
        'link',
        forceLink<SimNode, SimLink>(links)
          .id((d) => d.id)
          .distance(140)
          .strength(0.45),
      )
      .force('charge', forceManyBody<SimNode>().strength(-360).distanceMax(520))
      .force('center', forceCenter(w / 2, h / 2).strength(0.08))
      .force(
        'collide',
        forceCollide<SimNode>((n) => Math.min(14, 5.5 + n.degree * 1.1) + 28).iterations(2),
      )
      .alphaDecay(0.032)
      .on('tick', draw);

    simRef.current = sim;
    draw();

    return () => {
      sim.stop();
      if (simRef.current === sim) simRef.current = null;
    };
  }, [canvasDim.h, canvasDim.w, colorBy, isDark, localCenterId, scope, subgraph]);

  // Cursor-centered wheel zoom
  useEffect(() => {
    const el = canvasRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const rect = el.getBoundingClientRect();
      const sx = e.clientX - rect.left;
      const sy = e.clientY - rect.top;
      const cur = vpRef.current;
      const factor = Math.exp(-e.deltaY * 0.0025);
      const nextZoom = Math.max(0.25, Math.min(3.5, cur.zoom * factor));
      const ratio = nextZoom / cur.zoom;
      vpRef.current = {
        zoom: nextZoom,
        x: sx - (sx - cur.x) * ratio,
        y: sy - (sy - cur.y) * ratio,
      };
      setZoomPct(Math.round(nextZoom * 100));
      renderRef.current();
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  }, []);

  const toWorld = (clientX: number, clientY: number) => {
    const rect = canvasRef.current?.getBoundingClientRect();
    const sx = clientX - (rect?.left ?? 0);
    const sy = clientY - (rect?.top ?? 0);
    const vp = vpRef.current;
    return { x: (sx - vp.x) / vp.zoom, y: (sy - vp.y) / vp.zoom };
  };

  const hitNode = (wx: number, wy: number) =>
    nodesRef.current.find((n) => Math.hypot(n.x - wx, n.y - wy) < Math.max(15, 7 + n.degree) / Math.min(1, vpRef.current.zoom));

  const handlePointerDown = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const wpt = toWorld(e.clientX, e.clientY);
    const hit = hitNode(wpt.x, wpt.y);
    if (hit) {
      draggingNodeRef.current = hit;
      hit.fx = hit.x;
      hit.fy = hit.y;
      panningRef.current = { startX: e.clientX, startY: e.clientY, origX: hit.x, origY: hit.y, moved: false };
    } else {
      panningRef.current = {
        startX: e.clientX,
        startY: e.clientY,
        origX: vpRef.current.x,
        origY: vpRef.current.y,
        moved: false,
      };
    }
  };

  const handlePointerMove = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const wpt = toWorld(e.clientX, e.clientY);
    if (draggingNodeRef.current && panningRef.current) {
      if (Math.hypot(e.clientX - panningRef.current.startX, e.clientY - panningRef.current.startY) > 4) {
        if (!panningRef.current.moved) {
          simRef.current?.alphaTarget(0.25).restart();
        }
        panningRef.current.moved = true;
      }
      draggingNodeRef.current.fx = wpt.x;
      draggingNodeRef.current.fy = wpt.y;
      draggingNodeRef.current.x = wpt.x;
      draggingNodeRef.current.y = wpt.y;
      renderRef.current();
      return;
    }
    if (panningRef.current) {
      const dx = e.clientX - panningRef.current.startX;
      const dy = e.clientY - panningRef.current.startY;
      if (Math.hypot(dx, dy) > 4) panningRef.current.moved = true;
      vpRef.current = { ...vpRef.current, x: panningRef.current.origX + dx, y: panningRef.current.origY + dy };
      renderRef.current();
      return;
    }
    const hov = hitNode(wpt.x, wpt.y);
    const nextId = hov?.id ?? null;
    if (nextId !== hoveredIdRef.current) {
      hoveredIdRef.current = nextId;
      renderRef.current();
    }
  };

  const handlePointerUp = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const dragged = draggingNodeRef.current;
    const pan = panningRef.current;
    if (dragged) {
      dragged.fx = null;
      dragged.fy = null;
      if (pan?.moved) {
        simRef.current?.alphaTarget(0);
      }
    }
    draggingNodeRef.current = null;
    panningRef.current = null;
    if (dragged && pan && !pan.moved) {
      const split = e.metaKey || e.ctrlKey;
      if (dragged.kind === 'note') navigate({ kind: 'note', noteId: dragged.id }, { split });
      else if (dragged.kind === 'collection') navigate({ kind: 'collection', collectionId: dragged.id }, { split });
      else if (dragged.kind === 'whiteboard') navigate({ kind: 'whiteboard', whiteboardId: dragged.id }, { split });
    }
  };

  const resetView = () => {
    vpRef.current = { x: 0, y: 0, zoom: 1 };
    setZoomPct(100);
    renderRef.current();
  };

  const stepZoom = (factor: number) => {
    const cur = vpRef.current;
    const nextZoom = Math.max(0.25, Math.min(3.5, cur.zoom * factor));
    const ratio = nextZoom / cur.zoom;
    const cx = canvasDim.w / 2;
    const cy = canvasDim.h / 2;
    vpRef.current = { zoom: nextZoom, x: cx - (cx - cur.x) * ratio, y: cy - (cy - cur.y) * ratio };
    setZoomPct(Math.round(nextZoom * 100));
    renderRef.current();
  };

  const activeNotes = (workspace?.notes || []).filter((n) => !n.deleted_at && !n.effective_hidden);

  return (
    <div className="relative h-full w-full overflow-hidden">
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[13px] text-[var(--mote-muted)]">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="hover:text-[var(--mote-fg)] cursor-pointer"
          >
            Workspace
          </button>
          <span className="opacity-45">›</span>
          <Globe className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />
          <span className="font-semibold text-[var(--mote-fg)]">Knowledge Graph</span>
          <span className="text-[11px] tabular-nums opacity-65">· {subgraph.nodes.length}</span>
        </div>
      </TopbarLeft>

      {/* Top Controls Bar */}
      <div className={`mote-glass-pill absolute left-4 z-10 flex flex-wrap items-center gap-2 rounded-full px-3.5 py-1.5 text-xs ${useGlobalTopbar ? 'top-[62px]' : 'top-4'}`}>
        <Globe className="h-4 w-4 text-[var(--mote-accent)]" />
        <span className="font-semibold">Knowledge Graph</span>
        <span className="text-[var(--mote-muted)]">
          {subgraph.nodes.length} nodes · {subgraph.edges.length} links
        </span>
        <div className="h-4 w-px bg-[var(--mote-border)]" />

        {/* Global vs Local N-hop toggle */}
        <div className="inline-flex rounded-lg border border-[var(--mote-border)] p-0.5 text-[11px]">
          <button
            type="button"
            onClick={() => setScope('global')}
            className={`rounded px-2 py-0.5 cursor-pointer ${scope === 'global' ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'}`}
          >
            Global
          </button>
          <button
            type="button"
            onClick={() => setScope('local')}
            className={`rounded px-2 py-0.5 cursor-pointer ${scope === 'local' ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'}`}
          >
            Local
          </button>
        </div>

        {scope === 'local' && (
          <>
            <select
              value={localCenterId || activeNotes[0]?.id || ''}
              onChange={(e) => setLocalCenterId(e.target.value)}
              className="max-w-[140px] rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2 py-0.5 text-xs"
            >
              {activeNotes.map((n) => (
                <option key={n.id} value={n.id}>{n.title || 'Untitled'}</option>
              ))}
            </select>
            <select
              value={localHops}
              onChange={(e) => setLocalHops(Number(e.target.value) as 1 | 2 | 3)}
              className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-1.5 py-0.5 text-xs"
            >
              <option value={1}>1 hop</option>
              <option value={2}>2 hops</option>
              <option value={3}>3 hops</option>
            </select>
          </>
        )}

        {/* Color-by selector */}
        <select
          value={colorBy}
          onChange={(e) => setColorBy(e.target.value as ColorBy)}
          className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2 py-0.5 text-xs"
        >
          <option value="type">Color: Type</option>
          <option value="folder">Color: Folder</option>
          <option value="tag">Color: Tag</option>
        </select>

        <input
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          placeholder="Filter nodes…"
          className="w-32 rounded-lg border border-[var(--mote-border)] bg-transparent px-2 py-0.5 outline-none focus:border-[var(--mote-accent)]"
        />
      </div>

      {/* Legend Pill (bottom-left) */}
      <div className="mote-glass-pill absolute bottom-4 left-4 z-10 flex items-center gap-3 rounded-full px-3.5 py-1.5 text-[11px] text-[var(--mote-muted)]">
        <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-full bg-[#007aff]" /> Note</span>
        <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rotate-45 bg-[#6366f1]" /> Collection</span>
        <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-[2px] bg-[#10b981]" /> Canvas</span>
        <span className="hidden opacity-75 sm:inline">· ⌘Click opens Split View</span>
      </div>

      {/* Zoom Controls (bottom-right) */}
      <div className="mote-glass-pill absolute bottom-4 right-4 z-10 flex items-center gap-1 rounded-full px-2 py-1 text-xs">
        <button type="button" title="Zoom out" onClick={() => stepZoom(0.85)} className="rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
          <ZoomOut className="h-3.5 w-3.5" />
        </button>
        <button type="button" title="Reset view" onClick={resetView} className="w-11 text-center font-mono text-[11px] cursor-pointer">
          {zoomPct}%
        </button>
        <button type="button" title="Zoom in" onClick={() => stepZoom(1.18)} className="rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
          <ZoomIn className="h-3.5 w-3.5" />
        </button>
        <button type="button" title="Reset view" onClick={resetView} className="rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
          <RotateCcw className="h-3.5 w-3.5" />
        </button>
      </div>

      {data && data.nodes.length === 0 ? (
        <div className="flex h-full flex-col items-center justify-center gap-2 text-xs text-[var(--mote-muted)]">
          <Globe className="h-10 w-10 opacity-40" />
          <p className="text-sm font-medium text-[var(--mote-fg)]">Your Knowledge Graph is empty</p>
          <p>Link notes with [[wikilinks]] or attach notes to Canvases to see connections appear here.</p>
        </div>
      ) : (
        <canvas
          ref={canvasRef}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={handlePointerUp}
          onPointerLeave={() => {
            draggingNodeRef.current = null;
            panningRef.current = null;
          }}
          className="h-full w-full cursor-grab active:cursor-grabbing"
        />
      )}
    </div>
  );
}

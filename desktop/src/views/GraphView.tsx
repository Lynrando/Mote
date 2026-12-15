import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  forceCenter,
  forceCollide,
  forceLink,
  forceManyBody,
  forceSimulation,
  forceX,
  forceY,
  type Simulation,
  type SimulationLinkDatum,
  type SimulationNodeDatum,
} from 'd3-force';
import { ChevronRight, Columns2, Plus, RotateCcw, Search, Share2, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { QuickCreateMenu } from '../components/QuickCreateMenu';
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

const COLOR_SWATCHES = ['#007aff', '#10b981', '#8b5cf6', '#f59e0b', '#ec4899', '#06b6d4', '#6366f1', '#ef4444'];

function hashColor(key: string): string {
  let h = 0;
  for (let i = 0; i < key.length; i++) h = (h * 31 + key.charCodeAt(i)) >>> 0;
  return COLOR_SWATCHES[h % COLOR_SWATCHES.length];
}

export default function GraphView({ focusId, useGlobalTopbar = false }: { focusId?: string; useGlobalTopbar?: boolean }) {
  const { api, workspace, prefs, isDark, splitRoute, navigate, toggleSplit, setCommandPaletteOpen } = useWorkspace();
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const [data, setData] = useState<GraphData | null>(null);
  const [filter, setFilter] = useState('');
  const [scope, setScope] = useState<'global' | 'local'>(focusId ? 'local' : 'global');
  const [localCenterId, setLocalCenterId] = useState<string>(focusId || '');
  const [localHops, setLocalHops] = useState<1 | 2 | 3>(2);
  const [colorBy, setColorBy] = useState<ColorBy>('type');
  const [zoomPct, setZoomPct] = useState(100);
  const [canvasDim, setCanvasDim] = useState({ w: 1000, h: 700 });
  const [createMenuOpen, setCreateMenuOpen] = useState(false);
  const createMenuRef = useRef<HTMLDivElement | null>(null);

  const nodesRef = useRef<SimNode[]>([]);
  const edgesRef = useRef<GraphData['edges']>([]);
  const simRef = useRef<Simulation<SimNode, SimLink> | null>(null);
  const vpRef = useRef({ x: 0, y: 0, zoom: 1 });
  const hoveredIdRef = useRef<string | null>(null);
  const draggingNodeRef = useRef<SimNode | null>(null);
  const panningRef = useRef<{ startX: number; startY: number; origX: number; origY: number; moved: boolean } | null>(null);
  const renderRef = useRef<() => void>(() => {});

  useEffect(() => {
    if (!createMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (createMenuRef.current && !createMenuRef.current.contains(e.target as Node)) {
        setCreateMenuOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [createMenuOpen]);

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
      return n.kind === 'collection' ? '#10b981' : n.kind === 'whiteboard' ? '#8b5cf6' : '#007aff';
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
            ? isDark ? 'rgba(148,163,184,0.07)' : 'rgba(71,85,105,0.07)'
            : isDark ? 'rgba(148,163,184,0.22)' : 'rgba(71,85,105,0.20)';
        ctx.lineWidth = isLit ? 1.8 / vp.zoom : 1 / vp.zoom;
        ctx.stroke();
      }

      // Draw nodes (circle for Notes & Records, rounded-square for Canvases) with 1.35px rim stroke + hover halo
      ctx.font = `${11 / Math.max(0.65, Math.min(1.2, vp.zoom))}px -apple-system, BlinkMacSystemFont, sans-serif`;
      const rimStroke = isDark ? 'rgba(15,18,28,0.88)' : 'rgba(255,255,255,0.94)';
      for (const n of nodes) {
        const r = Math.min(14, 5.5 + n.degree * 1.1);
        const isHov = hoveredId === n.id;
        const isLocalFocus = scope === 'local' && n.id === localCenterId;
        const isNeighbor = hoveredNeighbors ? hoveredNeighbors.has(n.id) : false;
        const dimmed = Boolean(hoveredId && !isHov && !isNeighbor);
        const fill = nodeColor(n);

        // Soft hover / focus halo (rad + 4.5px)
        if ((isHov || isLocalFocus) && !dimmed) {
          ctx.save();
          ctx.globalAlpha = isDark ? 0.24 : 0.18;
          ctx.fillStyle = fill;
          ctx.beginPath();
          if (n.kind === 'whiteboard') {
            const hs = (r + 4.5) * 1.85;
            ctx.roundRect(n.x - hs / 2, n.y - hs / 2, hs, hs, 6);
          } else {
            ctx.arc(n.x, n.y, r + 4.5, 0, Math.PI * 2);
          }
          ctx.fill();
          ctx.restore();
        }

        ctx.globalAlpha = dimmed ? 0.18 : 1;
        ctx.fillStyle = fill;

        ctx.beginPath();
        if (n.kind === 'whiteboard') {
          const s = r * 1.85;
          ctx.roundRect(n.x - s / 2, n.y - s / 2, s, s, 4);
        } else {
          ctx.arc(n.x, n.y, r, 0, Math.PI * 2);
        }
        ctx.fill();

        // Crisp 1.35px rim stroke on every node
        ctx.strokeStyle = isHov || isLocalFocus ? (isDark ? '#ffffff' : '#0f172a') : rimStroke;
        ctx.lineWidth = (isHov || isLocalFocus ? 1.8 : 1.35) / Math.max(0.5, vp.zoom);
        ctx.stroke();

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
      .force('charge', forceManyBody<SimNode>().strength(-320).distanceMax(460))
      .force('center', forceCenter(w / 2, h / 2 + 24).strength(0.08))
      .force('x', forceX<SimNode>(w / 2).strength(0.055))
      .force('y', forceY<SimNode>(h / 2 + 24).strength(0.065))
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

  const activeNotes = (workspace?.notes || []).filter((n) => !n.deleted_at && !n.effective_hidden);

  return (
    <div className="relative h-full w-full overflow-hidden">
      {/* 1:1 mygo-0.1.1 Graph Topbar Left: Workspace › Share2 accent icon + "Graph" */}
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full px-[12px] text-[12.5px]">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="rounded-full px-1.5 py-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            Workspace
          </button>
          <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
          <Share2 className="h-[13px] w-[13px] shrink-0 text-[var(--mote-accent)]" />
          <span className="font-semibold text-[var(--mote-fg)]">Graph</span>
        </div>
      </TopbarLeft>

      {/* 1:1 mygo-0.1.1 Graph Topbar Right: single glass pill with Split View (+ collapsed +/Search) */}
      <TopbarRight enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-[4px] rounded-full px-[4px]">
          {prefs.sidebar_collapsed && (
            <>
              <div ref={createMenuRef} className="relative">
                <button
                  type="button"
                  title="Create"
                  onClick={() => setCreateMenuOpen((v) => !v)}
                  className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <Plus className="h-[14.5px] w-[14.5px]" />
                </button>
                {createMenuOpen && <QuickCreateMenu onClose={() => setCreateMenuOpen(false)} />}
              </div>
              <button
                type="button"
                title="Search"
                onClick={() => setCommandPaletteOpen(true)}
                className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Search className="h-[13.5px] w-[13.5px]" />
              </button>
            </>
          )}
          <button
            type="button"
            title="Toggle Split View"
            onClick={() => toggleSplit()}
            className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-full cursor-pointer ${
              splitRoute
                ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Columns2 className="h-[14px] w-[14px]" />
          </button>
        </div>
      </TopbarRight>

      {/* Top-center floating glass pill (38px height, 1:1 main) */}
      <div
        className={`mote-glass-pill absolute left-1/2 z-20 flex h-[38px] max-w-[calc(100vw-32px)] -translate-x-1/2 items-center gap-1.5 overflow-x-auto rounded-full px-[10px] text-[12px] whitespace-nowrap ${
          useGlobalTopbar ? 'top-[68px]' : 'top-3.5'
        }`}
      >
        {/* Global | Local neutral pills */}
        <div className="inline-flex items-center gap-0.5">
          <button
            type="button"
            onClick={() => setScope('global')}
            className={`h-[26px] rounded-full px-2.5 text-[12px] transition-colors cursor-pointer ${
              scope === 'global'
                ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]'
                : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            Global
          </button>
          <button
            type="button"
            onClick={() => setScope('local')}
            className={`h-[26px] rounded-full px-2.5 text-[12px] transition-colors cursor-pointer ${
              scope === 'local'
                ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]'
                : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            Local
          </button>
        </div>

        {scope === 'local' && (
          <>
            <select
              aria-label="Center node"
              value={localCenterId || activeNotes[0]?.id || ''}
              onChange={(e) => setLocalCenterId(e.target.value)}
              className="h-[26px] max-w-[132px] rounded-full border border-[var(--mote-border)] bg-black/[0.03] px-2.5 text-[11.5px] outline-none dark:bg-white/[0.06]"
            >
              {activeNotes.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.title || 'Untitled'}
                </option>
              ))}
            </select>
            <div className="inline-flex items-center gap-0.5">
              {([1, 2, 3] as const).map((h) => (
                <button
                  key={h}
                  type="button"
                  onClick={() => setLocalHops(h)}
                  className={`h-[24px] rounded-full px-2 text-[11px] tabular-nums cursor-pointer ${
                    localHops === h
                      ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]'
                      : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                  }`}
                >
                  {h}h
                </button>
              ))}
            </div>
          </>
        )}

        <span className="h-[16px] w-[0.5px] shrink-0 bg-[var(--mote-border-strong)]" />

        {/* 176×26px Search pill */}
        <div className="flex h-[26px] w-[176px] shrink-0 items-center gap-1.5 rounded-full border border-[var(--mote-border)] bg-black/[0.035] px-2.5 dark:bg-white/[0.06]">
          <Search className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
          <input
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder="Filter nodes…"
            className="min-w-0 flex-1 bg-transparent text-[11.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/75"
          />
          {filter && (
            <button
              type="button"
              aria-label="Clear filter"
              onClick={() => setFilter('')}
              className="text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-3 w-3" />
            </button>
          )}
        </div>

        <span className="h-[16px] w-[0.5px] shrink-0 bg-[var(--mote-border-strong)]" />

        {/* Color-by pill buttons: Type | Folder | Tag */}
        <div className="inline-flex items-center gap-0.5">
          {(
            [
              ['type', 'Type'],
              ['folder', 'Folder'],
              ['tag', 'Tag'],
            ] as const
          ).map(([mode, label]) => (
            <button
              key={mode}
              type="button"
              onClick={() => setColorBy(mode)}
              className={`h-[26px] rounded-full px-2.5 text-[12px] transition-colors cursor-pointer ${
                colorBy === mode
                  ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]'
                  : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
              }`}
            >
              {label}
            </button>
          ))}
        </div>

        <span className="h-[16px] w-[0.5px] shrink-0 bg-[var(--mote-border-strong)]" />

        {/* Reset view ghost button */}
        <button
          type="button"
          onClick={resetView}
          className="inline-flex h-[26px] items-center gap-1 rounded-full px-2.5 text-[12px] text-[var(--mote-muted)] hover:bg-black/[0.05] hover:text-[var(--mote-fg)] dark:hover:bg-white/[0.07] cursor-pointer"
        >
          <RotateCcw className="h-[12.5px] w-[12.5px]" />
          <span>Reset view</span>
        </button>
      </div>

      {/* Single bottom-left Legend + Stats pill (28px, 1:1 main — no separate bottom-right zoom pill) */}
      <div className="mote-glass-pill absolute bottom-[14px] left-[16px] z-20 flex h-[28px] items-center gap-2.5 rounded-full px-3 text-[11px] text-[var(--mote-muted)]">
        <span className="inline-flex items-center gap-1.5">
          <span className="h-[7px] w-[7px] rounded-full bg-[#007aff]" />
          <span>Notes</span>
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-[7px] w-[7px] rounded-full bg-[#10b981]" />
          <span>Records</span>
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-[7px] w-[7px] rounded-[2px] bg-[#8b5cf6]" />
          <span>Canvases</span>
        </span>
        <span className="h-[12px] w-[0.5px] bg-[var(--mote-border-strong)]" />
        <span className="tabular-nums">
          {subgraph.nodes.length} nodes · {subgraph.edges.length} links · {zoomPct}%
        </span>
      </div>

      {data && data.nodes.length === 0 ? (
        <div className="flex h-full flex-col items-center justify-center gap-2.5 text-xs text-[var(--mote-muted)]">
          <Share2 className="h-7 w-7 opacity-40" />
          <p className="text-[14px] font-medium text-[var(--mote-fg)]">No notes or canvases yet</p>
          <p className="text-[12px]">Link notes with [[wikilinks]] or attach notes to Canvases to see connections appear here.</p>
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

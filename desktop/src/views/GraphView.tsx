import React, { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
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
import { AlertCircle, ChevronRight, Columns2, FilePlus, Plus, RotateCcw, Search, Share2, X } from 'lucide-react';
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

// Module-level warm cache so revisiting Graph paints settled nodes on Frame 0 with zero blank flash.
interface GraphWarmCache {
  apiBase: string;
  data: GraphData;
  fingerprint: string;
  positions: Map<string, { x: number; y: number }>;
  dim: { w: number; h: number };
}

let warmGraphCache: GraphWarmCache | null = null;

function graphFingerprint(g: GraphData): string {
  const nIds = g.nodes.map((n) => `${n.id}:${n.label}:${n.degree}`).join('|');
  const eIds = g.edges.map((e) => `${e.source}>${e.target}`).join('|');
  return `${nIds}#${eIds}`;
}

export default function GraphView({ focusId, useGlobalTopbar = false }: { focusId?: string; useGlobalTopbar?: boolean }) {
  const { api, prefs, isDark, splitRoute, sseTick, navigate, toggleSplit, setCommandPaletteOpen, createAndOpenNote } = useWorkspace();
  const apiBase = api.getBaseUrl();
  const initialCache = warmGraphCache && warmGraphCache.apiBase === apiBase ? warmGraphCache : null;

  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const [data, setData] = useState<GraphData | null>(() => initialCache?.data ?? null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [hoveringNode, setHoveringNode] = useState(false);
  const [filter, setFilter] = useState('');
  const [zoomPct, setZoomPct] = useState(100);
  const [panned, setPanned] = useState(false);
  const [canvasDim, setCanvasDim] = useState<{ w: number; h: number }>(() => initialCache?.dim ?? { w: 0, h: 0 });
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

  const reloadGraph = () => {
    setLoadError(null);
    void api
      .getGraph()
      .then((res) => {
        const fp = graphFingerprint(res);
        setData((prev) => {
          if (prev && graphFingerprint(prev) === fp) return prev;
          return res;
        });
        if (warmGraphCache && warmGraphCache.apiBase === apiBase) {
          warmGraphCache.data = res;
          warmGraphCache.fingerprint = fp;
        } else {
          warmGraphCache = {
            apiBase,
            data: res,
            fingerprint: fp,
            positions: new Map(),
            dim: { w: 0, h: 0 },
          };
        }
        setLoadError(null);
      })
      .catch((err) => {
        if (!data) {
          setLoadError(err instanceof Error ? err.message : 'Failed to load knowledge graph');
        }
      });
  };

  useEffect(() => {
    reloadGraph();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, sseTick]);

  // Measure canvas synchronously before first paint so there is zero size-jump flash
  useLayoutEffect(() => {
    const el = canvasRef.current;
    if (!el) return;
    const measure = () => {
      const cw = el.clientWidth;
      const ch = el.clientHeight;
      if (cw > 0 && ch > 0) {
        setCanvasDim((prev) => (prev.w === cw && prev.h === ch ? prev : { w: cw, h: ch }));
      }
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [data === null, loadError]);

  const subgraph = useMemo(() => {
    if (!data) return { nodes: [] as GraphData['nodes'], edges: [] as GraphData['edges'] };
    let nodes = data.nodes;
    let edges = data.edges;

    const q = filter.trim().toLowerCase();
    if (q) {
      nodes = nodes.filter((n) => n.label.toLowerCase().includes(q));
      const set = new Set(nodes.map((n) => n.id));
      edges = edges.filter((e) => set.has(e.source) && set.has(e.target));
    }

    return { nodes, edges };
  }, [data, filter]);

  useLayoutEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || canvasDim.w <= 0 || canvasDim.h <= 0) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const dpr = window.devicePixelRatio || 1;
    const w = canvasDim.w;
    const h = canvasDim.h;
    if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(h * dpr);
    }

    const prevPos = new Map(nodesRef.current.map((n) => [n.id, { x: n.x, y: n.y }]));
    const cachedPos = warmGraphCache && warmGraphCache.apiBase === apiBase ? warmGraphCache.positions : null;
    const cachedDimMatches =
      warmGraphCache &&
      warmGraphCache.apiBase === apiBase &&
      Math.abs(warmGraphCache.dim.w - w) < 24 &&
      Math.abs(warmGraphCache.dim.h - h) < 24;

    let allRestoredFromCache = subgraph.nodes.length > 0;
    const nodes: SimNode[] = subgraph.nodes.map((n, i) => {
      const prev = prevPos.get(n.id) ?? (cachedDimMatches ? cachedPos?.get(n.id) : undefined);
      if (prev) return { ...n, x: prev.x, y: prev.y, vx: 0, vy: 0 };
      allRestoredFromCache = false;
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

    const nodeColor = (n: SimNode) =>
      n.kind === 'collection' ? '#10b981' : n.kind === 'whiteboard' ? '#8b5cf6' : '#007aff';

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

      // Draw nodes with 1.35px rim stroke + hover/focus halo
      const labelFontPx = 11 / Math.max(0.65, Math.min(1.2, vp.zoom));
      ctx.font = `${labelFontPx}px -apple-system, BlinkMacSystemFont, sans-serif`;
      const rimStroke = isDark ? 'rgba(15,18,28,0.88)' : 'rgba(255,255,255,0.94)';
      type LabelCandidate = {
        node: SimNode;
        r: number;
        text: string;
        priority: number;
        dimmed: boolean;
        forceShow: boolean;
      };
      const labelQueue: LabelCandidate[] = [];

      for (const n of nodes) {
        const r = Math.min(14, 5.5 + n.degree * 1.1);
        const isHov = hoveredId === n.id;
        const isFocused = Boolean(focusId && n.id === focusId);
        const isNeighbor = hoveredNeighbors ? hoveredNeighbors.has(n.id) : false;
        const dimmed = Boolean(hoveredId && !isHov && !isNeighbor);
        const fill = nodeColor(n);

        if ((isHov || isFocused) && !dimmed) {
          ctx.save();
          ctx.globalAlpha = isDark ? 0.26 : 0.20;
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

        ctx.strokeStyle = isHov || isFocused ? (isDark ? '#ffffff' : '#0f172a') : rimStroke;
        ctx.lineWidth = (isHov || isFocused ? 1.8 : 1.35) / Math.max(0.5, vp.zoom);
        ctx.stroke();

        const displayLabel = n.label.length > 24 ? `${n.label.slice(0, 23)}…` : n.label;
        labelQueue.push({
          node: n,
          r,
          text: displayLabel,
          priority: (isHov ? 1000 : isFocused ? 800 : isNeighbor ? 400 : 0) + n.degree * 10,
          dimmed,
          forceShow: isHov || isFocused || isNeighbor,
        });
      }

      // Draw labels with 2D collision avoidance (highest priority first)
      labelQueue.sort((a, b) => b.priority - a.priority);
      const placedBoxes: Array<{ x1: number; y1: number; x2: number; y2: number }> = [];
      const padX = 5 / Math.max(0.5, vp.zoom);
      const padY = 2.5 / Math.max(0.5, vp.zoom);
      const labelH = labelFontPx * 1.25;
      const overlaps = (box: { x1: number; y1: number; x2: number; y2: number }) =>
        placedBoxes.some((p) => box.x1 < p.x2 && box.x2 > p.x1 && box.y1 < p.y2 && box.y2 > p.y1);

      ctx.fillStyle = isDark ? '#e2e8f0' : '#1e293b';
      ctx.textAlign = 'center';
      for (const item of labelQueue) {
        const tw = ctx.measureText(item.text).width;
        const belowY = item.node.y + item.r + labelFontPx + 3;
        const aboveY = item.node.y - item.r - 5;
        const boxBelow = {
          x1: item.node.x - tw / 2 - padX,
          y1: belowY - labelH - padY,
          x2: item.node.x + tw / 2 + padX,
          y2: belowY + padY,
        };
        const boxAbove = {
          x1: item.node.x - tw / 2 - padX,
          y1: aboveY - labelH - padY,
          x2: item.node.x + tw / 2 + padX,
          y2: aboveY + padY,
        };

        let drawY: number | null = null;
        let chosenBox = boxBelow;
        if (!overlaps(boxBelow)) {
          drawY = belowY;
          chosenBox = boxBelow;
        } else if (!overlaps(boxAbove)) {
          drawY = aboveY;
          chosenBox = boxAbove;
        } else if (item.forceShow) {
          drawY = belowY;
          chosenBox = boxBelow;
        }
        if (drawY !== null) {
          placedBoxes.push(chosenBox);
          ctx.globalAlpha = item.dimmed ? 0.18 : 1;
          ctx.fillText(item.text, item.node.x, drawY);
        }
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
          .distance(155)
          .strength(0.42),
      )
      .force('charge', forceManyBody<SimNode>().strength(-390).distanceMax(520))
      .force('center', forceCenter(w / 2, h / 2 + 24).strength(0.06))
      .force('x', forceX<SimNode>(w / 2).strength(0.04))
      .force('y', forceY<SimNode>(h / 2 + 24).strength(0.045))
      .force(
        'collide',
        forceCollide<SimNode>((n) => Math.min(14, 5.5 + n.degree * 1.1) + 52).iterations(4),
      )
      .alphaDecay(0.032)
      .on('tick', draw);

    // Pre-settle synchronously before first paint so entering Graph never flashes or explodes from an unsettled ring.
    if (allRestoredFromCache) {
      sim.stop();
    } else if (nodes.length > 0) {
      sim.stop();
      sim.tick(120);
      sim.alpha(0.06).restart();
    }

    simRef.current = sim;
    draw();

    const savePositions = () => {
      if (!data) return;
      const posMap = new Map<string, { x: number; y: number }>();
      for (const n of nodes) posMap.set(n.id, { x: n.x, y: n.y });
      if (!filter.trim()) {
        warmGraphCache = {
          apiBase,
          data,
          fingerprint: graphFingerprint(data),
          positions: posMap,
          dim: { w, h },
        };
      }
    };
    savePositions();

    return () => {
      savePositions();
      sim.stop();
      if (simRef.current === sim) simRef.current = null;
    };
  }, [apiBase, canvasDim.h, canvasDim.w, data, filter, focusId, isDark, subgraph]);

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
      setPanned(Math.abs(vpRef.current.x) > 2 || Math.abs(vpRef.current.y) > 2);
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
      setPanned(Math.abs(vpRef.current.x) > 2 || Math.abs(vpRef.current.y) > 2);
      renderRef.current();
      return;
    }
    const hov = hitNode(wpt.x, wpt.y);
    const nextId = hov?.id ?? null;
    if (nextId !== hoveredIdRef.current) {
      hoveredIdRef.current = nextId;
      setHoveringNode(Boolean(nextId));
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
    setPanned(false);
    renderRef.current();
  };

  const isCameraMoved = zoomPct !== 100 || panned;

  return (
    <div className="relative h-full w-full overflow-hidden">
      {/* Graph Topbar Left: Workspace › Graph */}
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full px-[12px] text-[12.5px]">
          <button
            type="button"
            title="Back to Workspace Home"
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

      {/* Graph Topbar Right: single glass pill with Split View (+ collapsed +/Search) */}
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

      {/* Single calm floating glass search pill with smooth focus bloom */}
      <div
        className={`mote-glass-pill mote-glass-input absolute left-1/2 z-20 flex h-[36px] w-[min(280px,calc(100vw-32px))] -translate-x-1/2 items-center gap-2 rounded-full px-3.5 text-[12.5px] ${
          useGlobalTopbar ? 'top-[68px]' : 'top-3.5'
        }`}
      >
        <Search className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-muted)]" />
        <input
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          placeholder="Search graph…"
          aria-label="Search graph nodes"
          className="min-w-0 flex-1 bg-transparent text-[12.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/75"
        />
        {filter && (
          <button
            type="button"
            title="Clear search"
            aria-label="Clear search"
            onClick={() => setFilter('')}
            className="mote-fade-in inline-flex h-[18px] w-[18px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-3 w-3" />
          </button>
        )}
      </div>

      {/* Bottom-left Legend + Stats pill (+ inline reset only when zoomed/panned) */}
      <div className="mote-glass-pill absolute bottom-[14px] left-[16px] z-20 flex h-[28px] items-center gap-2.5 rounded-full px-3 text-[11px] text-[var(--mote-muted)]">
        <span className="inline-flex items-center gap-1.5">
          <span className="h-[7px] w-[7px] rounded-full bg-[#007aff]" />
          <span>Notes</span>
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-[7px] w-[7px] rounded-full bg-[#10b981]" />
          <span>Collections</span>
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-[7px] w-[7px] rounded-[2px] bg-[#8b5cf6]" />
          <span>Canvases</span>
        </span>
        <span className="h-[12px] w-[0.5px] bg-[var(--mote-border-strong)]" />
        <span className="tabular-nums">
          {subgraph.nodes.length} nodes · {subgraph.edges.length} links · {zoomPct}%
        </span>
        {isCameraMoved && (
          <button
            type="button"
            title="Reset zoom and position"
            aria-label="Reset view"
            onClick={resetView}
            className="inline-flex h-[18px] w-[18px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <RotateCcw className="h-3 w-3" />
          </button>
        )}
      </div>

      {loadError ? (
        <div className="flex h-full flex-col items-center justify-center gap-2.5 text-xs text-[var(--mote-muted)]">
          <AlertCircle className="h-7 w-7 text-[var(--mote-danger)]" />
          <p className="text-[14px] font-medium text-[var(--mote-fg)]">Could not load graph</p>
          <p className="max-w-sm text-center text-[12px]">{loadError}</p>
          <button
            type="button"
            onClick={reloadGraph}
            className="mote-glass-pill mt-1 inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
          >
            <RotateCcw className="h-3.5 w-3.5" /> Retry
          </button>
        </div>
      ) : data && data.nodes.length === 0 ? (
        <div className="flex h-full flex-col items-center justify-center gap-2.5 text-xs text-[var(--mote-muted)]">
          <Share2 className="h-7 w-7 opacity-40" />
          <p className="text-[14px] font-medium text-[var(--mote-fg)]">No notes or canvases yet</p>
          <p className="max-w-sm text-center text-[12px]">Link notes to each other or attach notes to Canvases to see connections appear here.</p>
          <button
            type="button"
            onClick={() => void createAndOpenNote()}
            className="mote-glass-accent mt-1 inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-[12px] font-medium cursor-pointer"
          >
            <FilePlus className="h-3.5 w-3.5" /> New Note
          </button>
        </div>
      ) : data && subgraph.nodes.length === 0 && filter.trim() ? (
        <div className="flex h-full flex-col items-center justify-center gap-2.5 text-xs text-[var(--mote-muted)]">
          <Search className="h-6 w-6 opacity-40" />
          <p className="text-[14px] font-medium text-[var(--mote-fg)]">No nodes matching “{filter.trim()}”</p>
          <button
            type="button"
            onClick={() => setFilter('')}
            className="mote-glass-pill mt-1 rounded-full px-3.5 py-1.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
          >
            Clear search
          </button>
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
            hoveredIdRef.current = null;
            setHoveringNode(false);
          }}
          className={`h-full w-full ${hoveringNode ? 'cursor-pointer' : 'cursor-grab active:cursor-grabbing'}`}
        />
      )}
    </div>
  );
}

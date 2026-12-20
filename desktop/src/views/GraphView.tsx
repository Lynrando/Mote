import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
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
import { AlertCircle, ArrowUpRight, ChevronRight, Columns2, FilePlus, Plus, RotateCcw, Search, Share2, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import {
  getWarmGraphCache,
  graphDataFingerprint,
  setWarmGraphCache,
} from '../state/viewWarmCaches';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { QuickCreateMenu } from '../components/QuickCreateMenu';
import { SegmentedGlassPill } from '../components/SegmentedGlassPill';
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

function computeTwoHopNeighborhood(centerId: string, edges: GraphData['edges']): Set<string> {
  const adj = new Map<string, string[]>();
  for (const e of edges) {
    let a = adj.get(e.source);
    if (!a) {
      a = [];
      adj.set(e.source, a);
    }
    a.push(e.target);
    let b = adj.get(e.target);
    if (!b) {
      b = [];
      adj.set(e.target, b);
    }
    b.push(e.source);
  }
  const keep = new Set<string>([centerId]);
  let frontier = [centerId];
  for (let hop = 0; hop < 2; hop++) {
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
    if (frontier.length === 0) break;
  }
  return keep;
}

function matchesGraphQuery(node: { label: string; tags?: string[] }, qLower: string): boolean {
  if (!qLower) return true;
  if (node.label.toLowerCase().includes(qLower)) return true;
  const tagQ = qLower.startsWith('#') ? qLower.slice(1) : qLower;
  if (tagQ && Array.isArray(node.tags)) {
    for (const t of node.tags) {
      if (t.toLowerCase().includes(tagQ)) return true;
    }
  }
  return false;
}

export default function GraphView({ focusId, useGlobalTopbar = false }: { focusId?: string; useGlobalTopbar?: boolean }) {
  const { api, prefs, isDark, splitRoute, sseTick, navigate, toggleSplit, setCommandPaletteOpen, createAndOpenNote } = useWorkspace();
  const apiBase = api.getBaseUrl();
  const cachedGraph = getWarmGraphCache();
  const initialCache = cachedGraph && cachedGraph.apiBase === apiBase ? cachedGraph : null;

  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const [data, setData] = useState<GraphData | null>(() => initialCache?.data ?? null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [hoveringNode, setHoveringNode] = useState(false);
  const [filter, setFilter] = useState('');
  const [activeFocusId, setActiveFocusId] = useState<string | null>(() => focusId ?? null);
  const [scopeMode, setScopeMode] = useState<'all' | 'local'>(() => (focusId ? 'local' : 'all'));
  const [zoomPct, setZoomPct] = useState(() => Math.round((initialCache?.viewport?.zoom ?? 1) * 100));
  const [panned, setPanned] = useState(() => {
    const vp = initialCache?.viewport;
    return Boolean(vp && (Math.abs(vp.x) > 2 || Math.abs(vp.y) > 2));
  });
  const [canvasDim, setCanvasDim] = useState<{ w: number; h: number }>(() => initialCache?.dim ?? { w: 0, h: 0 });
  const [createMenuOpen, setCreateMenuOpen] = useState(false);
  const createMenuRef = useRef<HTMLDivElement | null>(null);

  const nodesRef = useRef<SimNode[]>([]);
  const byIdRef = useRef<Map<string, SimNode>>(new Map());
  const edgesRef = useRef<GraphData['edges']>([]);
  const adjRef = useRef<Map<string, Set<string>>>(new Map());
  const simRef = useRef<Simulation<SimNode, SimLink> | null>(null);
  const vpRef = useRef<{ x: number; y: number; zoom: number }>(
    initialCache?.viewport ? { ...initialCache.viewport } : { x: 0, y: 0, zoom: 1 },
  );
  const hoveredIdRef = useRef<string | null>(null);
  const draggingNodeRef = useRef<SimNode | null>(null);
  const panningRef = useRef<{ startX: number; startY: number; origX: number; origY: number; moved: boolean } | null>(null);
  const renderRef = useRef<() => void>(() => {});
  const dataRef = useRef<GraphData | null>(data);
  dataRef.current = data;
  const dimRef = useRef(canvasDim);
  dimRef.current = canvasDim;
  const isDarkRef = useRef(isDark);
  isDarkRef.current = isDark;
  const filterRef = useRef(filter);
  filterRef.current = filter;
  const activeFocusIdRef = useRef(activeFocusId);
  activeFocusIdRef.current = activeFocusId;
  const lastCenteredFocusRef = useRef<string | null>(null);
  const lastSeenSseTickRef = useRef(sseTick);

  useEffect(() => {
    if (focusId) {
      setActiveFocusId(focusId);
      setScopeMode('local');
      lastCenteredFocusRef.current = null;
    }
  }, [focusId]);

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

  // Cmd+F focuses Graph search; Esc clears/blurs
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        searchInputRef.current?.focus();
        searchInputRef.current?.select();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const persistGraphCache = useCallback(
    (overrideData?: GraphData) => {
      const targetData = overrideData ?? dataRef.current;
      if (!targetData) return;
      const cur = getWarmGraphCache();
      const posMap =
        nodesRef.current.length > 0
          ? new Map(nodesRef.current.map((n) => [n.id, { x: n.x, y: n.y }]))
          : cur && cur.apiBase === apiBase
            ? cur.positions
            : new Map<string, { x: number; y: number }>();
      setWarmGraphCache({
        apiBase,
        data: targetData,
        fingerprint: graphDataFingerprint(targetData),
        positions: posMap,
        dim: dimRef.current.w > 0 ? dimRef.current : cur?.dim ?? { w: 0, h: 0 },
        viewport: { ...vpRef.current },
        stale: false,
      });
    },
    [apiBase],
  );

  const reloadGraph = useCallback(() => {
    setLoadError(null);
    void api
      .getGraph()
      .then((res) => {
        const fp = graphDataFingerprint(res);
        setData((prev) => {
          if (prev && graphDataFingerprint(prev) === fp) return prev;
          return res;
        });
        const curCache = getWarmGraphCache();
        if (curCache && curCache.apiBase === apiBase) {
          curCache.data = res;
          curCache.fingerprint = fp;
          curCache.stale = false;
        } else {
          setWarmGraphCache({
            apiBase,
            data: res,
            fingerprint: fp,
            positions: new Map(),
            dim: dimRef.current,
            viewport: { ...vpRef.current },
            stale: false,
          });
        }
        setLoadError(null);
      })
      .catch((err) => {
        if (!dataRef.current) {
          setLoadError(err instanceof Error ? err.message : 'Failed to load knowledge graph');
        }
      });
  }, [api, apiBase]);

  // Only fetch on mount if there is no warm cache or it was marked stale; revalidate on live SSE updates while mounted
  useEffect(() => {
    const cur = getWarmGraphCache();
    const sseChanged = sseTick !== lastSeenSseTickRef.current;
    lastSeenSseTickRef.current = sseTick;
    if (!cur || cur.apiBase !== apiBase || cur.stale || sseChanged) {
      reloadGraph();
    }
  }, [apiBase, reloadGraph, sseTick]);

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

  const localVisibleIds = useMemo<Set<string> | null>(() => {
    if (!data || scopeMode !== 'local' || !activeFocusId) return null;
    if (!data.nodes.some((n) => n.id === activeFocusId)) return null;
    return computeTwoHopNeighborhood(activeFocusId, data.edges);
  }, [activeFocusId, data, scopeMode]);

  const visibleIdsRef = useRef<Set<string> | null>(localVisibleIds);
  visibleIdsRef.current = localVisibleIds;

  const stats = useMemo(() => {
    if (!data) return { nodes: 0, edges: 0, matches: 0, topMatchId: null as string | null };
    const vis = localVisibleIds;
    const scopedNodes = vis ? data.nodes.filter((n) => vis.has(n.id)) : data.nodes;
    const scopedEdges = vis ? data.edges.filter((e) => vis.has(e.source) && vis.has(e.target)) : data.edges;
    const q = filter.trim().toLowerCase();
    if (!q) return { nodes: scopedNodes.length, edges: scopedEdges.length, matches: scopedNodes.length, topMatchId: null };
    const matched = scopedNodes.filter((n) => matchesGraphQuery(n, q));
    matched.sort((a, b) => b.degree - a.degree || a.label.localeCompare(b.label));
    return {
      nodes: scopedNodes.length,
      edges: scopedEdges.length,
      matches: matched.length,
      topMatchId: matched[0]?.id ?? null,
    };
  }, [data, filter, localVisibleIds]);

  const centerCameraOnNode = useCallback(
    (nodeId: string, minZoom?: number) => {
      const target = byIdRef.current.get(nodeId);
      if (!target) return;
      const nextZoom = minZoom ? Math.max(vpRef.current.zoom, minZoom) : vpRef.current.zoom;
      vpRef.current = {
        zoom: nextZoom,
        x: -target.x * nextZoom,
        y: -target.y * nextZoom,
      };
      setZoomPct(Math.round(nextZoom * 100));
      setPanned(Math.abs(vpRef.current.x) > 2 || Math.abs(vpRef.current.y) > 2);
      persistGraphCache();
      renderRef.current();
    },
    [persistGraphCache],
  );

  // Core Canvas renderer — decoupled from physics simulation so theme/filter/resize/scope redraw in <1ms with 0 force ticks
  const drawGraph = useCallback(() => {
    const canvas = canvasRef.current;
    const cw = dimRef.current.w;
    const ch = dimRef.current.h;
    if (!canvas || cw <= 0 || ch <= 0) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const dpr = window.devicePixelRatio || 1;
    const targetW = Math.round(cw * dpr);
    const targetH = Math.round(ch * dpr);
    if (canvas.width !== targetW || canvas.height !== targetH) {
      canvas.width = targetW;
      canvas.height = targetH;
    }

    const vp = vpRef.current;
    const hoveredId = hoveredIdRef.current;
    const adjMap = adjRef.current;
    const hoveredNeighbors = hoveredId ? adjMap.get(hoveredId) : null;
    const dark = isDarkRef.current;
    const q = filterRef.current.trim().toLowerCase();
    const curFocusId = activeFocusIdRef.current;
    const vis = visibleIdsRef.current;
    const nodes = nodesRef.current;
    const edges = edgesRef.current;
    const byId = byIdRef.current;

    const matchedIds = q ? new Set(nodes.filter((n) => (!vis || vis.has(n.id)) && matchesGraphQuery(n, q)).map((n) => n.id)) : null;

    const nodeColor = (n: SimNode) =>
      n.kind === 'collection' ? '#10b981' : n.kind === 'whiteboard' ? '#8b5cf6' : '#007aff';

    ctx.save();
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, cw, ch);
    ctx.translate(cw / 2 + vp.x, ch / 2 + vp.y);
    ctx.scale(vp.zoom, vp.zoom);

    // Draw edges
    for (const e of edges) {
      if (vis && (!vis.has(e.source) || !vis.has(e.target))) continue;
      const a = byId.get(e.source);
      const b = byId.get(e.target);
      if (!a || !b) continue;
      const isHoverLit = hoveredId ? e.source === hoveredId || e.target === hoveredId : false;
      const isSearchLit = matchedIds ? matchedIds.has(e.source) && matchedIds.has(e.target) : false;
      const isLit = isHoverLit || isSearchLit;
      const isDimmed = Boolean((hoveredId && !isHoverLit) || (matchedIds && !isSearchLit && !isHoverLit));

      ctx.beginPath();
      ctx.moveTo(a.x, a.y);
      ctx.lineTo(b.x, b.y);
      ctx.strokeStyle = isLit
        ? '#007aff'
        : isDimmed
          ? dark ? 'rgba(148,163,184,0.06)' : 'rgba(71,85,105,0.06)'
          : dark ? 'rgba(148,163,184,0.22)' : 'rgba(71,85,105,0.20)';
      ctx.lineWidth = isLit ? 1.8 / vp.zoom : 1 / vp.zoom;
      ctx.stroke();
    }

    // Draw nodes with 1.35px rim stroke + hover/focus/search halo
    const labelFontPx = 11 / Math.max(0.65, Math.min(1.2, vp.zoom));
    ctx.font = `${labelFontPx}px -apple-system, BlinkMacSystemFont, sans-serif`;
    const rimStroke = dark ? 'rgba(15,18,28,0.88)' : 'rgba(255,255,255,0.94)';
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
      if (vis && !vis.has(n.id)) continue;
      const r = Math.min(14, 5.5 + n.degree * 1.1);
      const isHov = hoveredId === n.id;
      const isFocused = Boolean(curFocusId && n.id === curFocusId);
      const isNeighbor = hoveredNeighbors ? hoveredNeighbors.has(n.id) : false;
      const isSearchMatch = matchedIds ? matchedIds.has(n.id) : false;
      const dimmedByHover = Boolean(hoveredId && !isHov && !isNeighbor);
      const dimmedBySearch = Boolean(matchedIds && !isSearchMatch && !isHov);
      const dimmed = dimmedByHover || dimmedBySearch;
      const fill = nodeColor(n);

      if ((isHov || isFocused || isSearchMatch) && !dimmed) {
        ctx.save();
        ctx.globalAlpha = dark ? 0.28 : 0.22;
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

      ctx.globalAlpha = dimmed ? 0.14 : 1;
      ctx.fillStyle = fill;

      ctx.beginPath();
      if (n.kind === 'whiteboard') {
        const s = r * 1.85;
        ctx.roundRect(n.x - s / 2, n.y - s / 2, s, s, 4);
      } else {
        ctx.arc(n.x, n.y, r, 0, Math.PI * 2);
      }
      ctx.fill();

      ctx.strokeStyle = isHov || isFocused || isSearchMatch ? (dark ? '#ffffff' : '#0f172a') : rimStroke;
      ctx.lineWidth = (isHov || isFocused || isSearchMatch ? 1.8 : 1.35) / Math.max(0.5, vp.zoom);
      ctx.stroke();

      const displayLabel = n.label.length > 24 ? `${n.label.slice(0, 23)}…` : n.label;
      labelQueue.push({
        node: n,
        r,
        text: displayLabel,
        priority: (isHov ? 1000 : isFocused ? 800 : isSearchMatch ? 700 : isNeighbor ? 400 : 0) + n.degree * 10,
        dimmed,
        forceShow: isHov || isFocused || isNeighbor || isSearchMatch,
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

    ctx.fillStyle = dark ? '#e2e8f0' : '#1e293b';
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
        ctx.globalAlpha = item.dimmed ? 0.14 : 1;
        ctx.fillText(item.text, item.node.x, drawY);
      }
    }
    ctx.textAlign = 'start';
    ctx.globalAlpha = 1;
    ctx.restore();
  }, []);

  renderRef.current = drawGraph;

  // Physics simulation runs ONLY when graph data changes — never on theme, search, focus, scope toggle, or window resize
  useLayoutEffect(() => {
    if (!data) return;

    const prevPos = new Map(nodesRef.current.map((n) => [n.id, { x: n.x, y: n.y }]));
    const curGraphCache = getWarmGraphCache();
    const cachedPos = curGraphCache && curGraphCache.apiBase === apiBase ? curGraphCache.positions : null;

    const adjMap = new Map<string, Set<string>>();
    for (const e of data.edges) {
      if (!adjMap.has(e.source)) adjMap.set(e.source, new Set());
      if (!adjMap.has(e.target)) adjMap.set(e.target, new Set());
      adjMap.get(e.source)!.add(e.target);
      adjMap.get(e.target)!.add(e.source);
    }
    adjRef.current = adjMap;

    const knownPos = (id: string) => prevPos.get(id) ?? cachedPos?.get(id);
    let restoredCount = 0;

    const nodes: SimNode[] = data.nodes.map((n, i) => {
      const prev = knownPos(n.id);
      if (prev) {
        restoredCount++;
        return { ...n, x: prev.x, y: prev.y, vx: 0, vy: 0 };
      }
      // Incremental spawn: place newly added nodes right beside an existing linked neighbor so clusters stay intact
      const neighbors = adjMap.get(n.id);
      if (neighbors) {
        for (const nbId of neighbors) {
          const nbPos = knownPos(nbId);
          if (nbPos) {
            const ang = ((i * 137.5) % 360) * (Math.PI / 180);
            return { ...n, x: nbPos.x + Math.cos(ang) * 76, y: nbPos.y + Math.sin(ang) * 76, vx: 0, vy: 0 };
          }
        }
      }
      const ang = (i / Math.max(1, data.nodes.length)) * Math.PI * 2;
      const rad = 240 * (0.4 + ((i * 37) % 60) / 100);
      return { ...n, x: Math.cos(ang) * rad, y: Math.sin(ang) * rad, vx: 0, vy: 0 };
    });

    const byId = new Map(nodes.map((n) => [n.id, n]));
    nodesRef.current = nodes;
    byIdRef.current = byId;
    edgesRef.current = data.edges;

    const links: SimLink[] = data.edges.map((e) => ({ source: e.source, target: e.target }));
    const sim = forceSimulation<SimNode>(nodes)
      .force(
        'link',
        forceLink<SimNode, SimLink>(links)
          .id((d) => d.id)
          .distance(155)
          .strength(0.42),
      )
      .force('charge', forceManyBody<SimNode>().strength(-390).distanceMax(520))
      .force('center', forceCenter(0, 16).strength(0.06))
      .force('x', forceX<SimNode>(0).strength(0.04))
      .force('y', forceY<SimNode>(16).strength(0.045))
      .force(
        'collide',
        forceCollide<SimNode>((n) => Math.min(14, 5.5 + n.degree * 1.1) + 52).iterations(4),
      )
      .alphaDecay(0.032)
      .on('tick', () => renderRef.current());

    if (nodes.length === 0 || restoredCount === nodes.length) {
      // 100% restored from warm world coordinates — zero recalculation, zero jitter!
      sim.stop();
    } else if (restoredCount > 0) {
      // Incremental topology change — gently settle new nodes without scrambling existing clusters
      sim.stop();
      sim.tick(24);
      sim.alpha(0.08).restart();
    } else {
      // Cold first-ever open — pre-settle synchronously before first paint
      sim.stop();
      sim.tick(120);
      sim.alpha(0.06).restart();
    }

    simRef.current = sim;

    // Auto-center camera on focusId when arriving from a specific note
    if (focusId && byId.has(focusId) && lastCenteredFocusRef.current !== focusId) {
      lastCenteredFocusRef.current = focusId;
      const target = byId.get(focusId)!;
      const z = Math.max(vpRef.current.zoom, 1.05);
      vpRef.current = { zoom: z, x: -target.x * z, y: -target.y * z };
      setZoomPct(Math.round(z * 100));
      setPanned(Math.abs(vpRef.current.x) > 2 || Math.abs(vpRef.current.y) > 2);
    }

    renderRef.current();
    persistGraphCache(data);

    return () => {
      persistGraphCache(data);
      sim.stop();
      if (simRef.current === sim) simRef.current = null;
    };
  }, [apiBase, data, focusId, persistGraphCache]);

  // Fast <1ms visual-only redraw when viewport size, theme, filter, focus, or local/all scope changes
  useLayoutEffect(() => {
    renderRef.current();
  }, [activeFocusId, canvasDim.h, canvasDim.w, filter, isDark, localVisibleIds]);

  // Smooth MacBook trackpad 2-finger pan + cursor-centered pinch/Cmd-wheel/mouse-wheel zoom (1:1 WhiteboardView)
  useEffect(() => {
    const el = canvasRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const rect = el.getBoundingClientRect();
      const cur = vpRef.current;
      if (e.ctrlKey || e.metaKey || e.deltaMode === 1) {
        const cx = e.clientX - rect.left - rect.width / 2;
        const cy = e.clientY - rect.top - rect.height / 2;
        const factor = Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.08 : 0.004));
        const nextZoom = Math.max(0.25, Math.min(3.5, cur.zoom * factor));
        const ratio = nextZoom / cur.zoom;
        vpRef.current = {
          zoom: nextZoom,
          x: cx - (cx - cur.x) * ratio,
          y: cy - (cy - cur.y) * ratio,
        };
        setZoomPct(Math.round(nextZoom * 100));
      } else {
        vpRef.current = {
          ...cur,
          x: cur.x - e.deltaX,
          y: cur.y - e.deltaY,
        };
      }
      setPanned(Math.abs(vpRef.current.x) > 2 || Math.abs(vpRef.current.y) > 2);
      persistGraphCache();
      renderRef.current();
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  }, [persistGraphCache]);

  const toWorld = (clientX: number, clientY: number) => {
    const rect = canvasRef.current?.getBoundingClientRect();
    const cw = rect?.width ?? dimRef.current.w;
    const ch = rect?.height ?? dimRef.current.h;
    const sx = clientX - (rect?.left ?? 0);
    const sy = clientY - (rect?.top ?? 0);
    const vp = vpRef.current;
    return { x: (sx - cw / 2 - vp.x) / vp.zoom, y: (sy - ch / 2 - vp.y) / vp.zoom };
  };

  const hitNode = (wx: number, wy: number) => {
    const vis = visibleIdsRef.current;
    return nodesRef.current.find(
      (n) =>
        (!vis || vis.has(n.id)) &&
        Math.hypot(n.x - wx, n.y - wy) < Math.max(15, 7 + n.degree) / Math.min(1, vpRef.current.zoom),
    );
  };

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

  const openNode = (node: { id: string; kind: 'note' | 'collection' | 'whiteboard' }, split: boolean) => {
    persistGraphCache();
    if (node.kind === 'note') navigate({ kind: 'note', noteId: node.id }, { split });
    else if (node.kind === 'collection') navigate({ kind: 'collection', collectionId: node.id }, { split });
    else if (node.kind === 'whiteboard') navigate({ kind: 'whiteboard', whiteboardId: node.id }, { split });
  };

  const handlePointerUp = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const dragged = draggingNodeRef.current;
    const pan = panningRef.current;
    if (dragged) {
      dragged.fx = null;
      dragged.fy = null;
      if (pan?.moved) {
        simRef.current?.alphaTarget(0);
        persistGraphCache();
      }
    } else if (pan?.moved) {
      persistGraphCache();
    }
    draggingNodeRef.current = null;
    panningRef.current = null;
    if (dragged && pan && !pan.moved) {
      if (e.altKey) {
        setActiveFocusId(dragged.id);
        setScopeMode('local');
        centerCameraOnNode(dragged.id, 1.05);
        return;
      }
      openNode(dragged, e.metaKey || e.ctrlKey);
    }
  };

  const resetView = () => {
    vpRef.current = { x: 0, y: 0, zoom: 1 };
    setZoomPct(100);
    setPanned(false);
    persistGraphCache();
    renderRef.current();
  };

  const isCameraMoved = zoomPct !== 100 || panned;
  const focusedNode = useMemo(
    () => (activeFocusId && data ? data.nodes.find((n) => n.id === activeFocusId) ?? null : null),
    [activeFocusId, data],
  );

  return (
    <div className="mote-fade-in relative h-full w-full overflow-hidden">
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

      {/* Calm floating glass search pill + optional All | Local (2-hop) focus switch */}
      <div
        className={`absolute left-1/2 z-20 flex max-w-[calc(100vw-32px)] -translate-x-1/2 items-center gap-2 ${
          useGlobalTopbar ? 'top-[68px]' : 'top-3.5'
        }`}
      >
        <div className="mote-glass-pill mote-glass-input flex h-[36px] w-[min(280px,calc(100vw-32px))] items-center gap-2 rounded-full px-3.5 text-[12.5px]">
          <Search className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-muted)]" />
          <input
            ref={searchInputRef}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                if (filter) setFilter('');
                else e.currentTarget.blur();
              } else if (e.key === 'Enter' && stats.topMatchId) {
                e.preventDefault();
                const node = byIdRef.current.get(stats.topMatchId);
                if (node) {
                  if (e.metaKey || e.ctrlKey) {
                    openNode(node, true);
                  } else {
                    setActiveFocusId(node.id);
                    centerCameraOnNode(node.id, 1.15);
                  }
                }
              }
            }}
            placeholder="Search nodes or #tags…"
            aria-label="Search graph nodes"
            className="min-w-0 flex-1 bg-transparent text-[12.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/75"
          />
          {filter.trim() && (
            <span className="shrink-0 text-[11px] tabular-nums text-[var(--mote-muted)]">
              {stats.matches}
            </span>
          )}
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

        {activeFocusId && focusedNode && (
          <div className="flex shrink-0 items-center gap-1">
            <SegmentedGlassPill
              ariaLabel="Graph scope"
              value={scopeMode}
              onChange={(next) => {
                setScopeMode(next);
                if (next === 'local') centerCameraOnNode(activeFocusId, 1.05);
              }}
              heightClass="h-[36px]"
              defaultButtonClass="px-3 text-[12px]"
              options={[
                { id: 'all', label: 'All' },
                { id: 'local', label: 'Local' },
              ]}
            />
            <div className="mote-glass-pill inline-flex h-[36px] max-w-[196px] items-center rounded-full p-[3px] text-[11.5px]">
              <button
                type="button"
                title={`Open ${focusedNode.label}`}
                aria-label={`Open ${focusedNode.label}`}
                onClick={(e) => openNode(focusedNode, e.metaKey || e.ctrlKey)}
                className="inline-flex h-full min-w-0 items-center gap-1 rounded-full px-2.5 text-[var(--mote-fg)] transition-colors hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <span className="truncate">{focusedNode.label}</span>
                <ArrowUpRight className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
              </button>
              <span className="h-[14px] w-[0.75px] shrink-0 bg-[var(--mote-border-strong)]" />
              <button
                type="button"
                title={`Clear focus (${focusedNode.label})`}
                aria-label="Clear focused node"
                onClick={() => {
                  setActiveFocusId(null);
                  setScopeMode('all');
                }}
                className="inline-flex h-[28px] w-[28px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <X className="h-3 w-3" />
              </button>
            </div>
          </div>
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
          {stats.nodes} nodes · {stats.edges} links · {zoomPct}%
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
      ) : (
        <canvas
          ref={canvasRef}
          data-mote-graph="true"
          data-theme={isDark ? 'dark' : 'light'}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={handlePointerUp}
          onPointerLeave={() => {
            draggingNodeRef.current = null;
            panningRef.current = null;
            hoveredIdRef.current = null;
            setHoveringNode(false);
            renderRef.current();
          }}
          className={`h-full w-full ${hoveringNode ? 'cursor-pointer' : 'cursor-grab active:cursor-grabbing'}`}
        />
      )}
    </div>
  );
}

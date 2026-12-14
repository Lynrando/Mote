import React, { useEffect, useRef, useState } from 'react';
import { useWorkspace } from '../state/useWorkspace';
import type { GraphData } from '../types/mote';

interface SimNode {
  id: string;
  kind: 'note' | 'collection' | 'whiteboard';
  label: string;
  degree: number;
  x: number;
  y: number;
  vx: number;
  vy: number;
}

export default function GraphView() {
  const { api, isDark, navigate } = useWorkspace();
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const [data, setData] = useState<GraphData | null>(null);
  const [filter, setFilter] = useState('');
  const nodesRef = useRef<SimNode[]>([]);

  useEffect(() => {
    void api.getGraph().then(setData).catch(() => {});
  }, [api]);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !data) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const dpr = window.devicePixelRatio || 1;
    const resize = () => {
      canvas.width = canvas.clientWidth * dpr;
      canvas.height = canvas.clientHeight * dpr;
    };
    resize();

    const q = filter.trim().toLowerCase();
    const filteredNodes = q ? data.nodes.filter((n) => n.label.toLowerCase().includes(q)) : data.nodes;
    const nodeSet = new Set(filteredNodes.map((n) => n.id));
    const edges = data.edges.filter((e) => nodeSet.has(e.source) && nodeSet.has(e.target));

    const w = canvas.clientWidth;
    const h = canvas.clientHeight;
    const nodes: SimNode[] = filteredNodes.map((n, i) => {
      const ang = (i / Math.max(1, filteredNodes.length)) * Math.PI * 2;
      const rad = Math.min(w, h) * 0.28 * (0.4 + ((i * 37) % 60) / 100);
      return { ...n, x: w / 2 + Math.cos(ang) * rad, y: h / 2 + Math.sin(ang) * rad, vx: 0, vy: 0 };
    });
    const byId = new Map(nodes.map((n) => [n.id, n]));
    nodesRef.current = nodes;

    let rafId = 0;
    let tick = 0;

    const step = () => {
      // Gentle force-directed layout settling over 180 frames then halting to save CPU/battery!
      if (tick < 180) {
        for (let i = 0; i < nodes.length; i++) {
          const a = nodes[i];
          a.vx += (w / 2 - a.x) * 0.002;
          a.vy += (h / 2 - a.y) * 0.002;
          for (let j = i + 1; j < nodes.length; j++) {
            const b = nodes[j];
            const dx = a.x - b.x;
            const dy = a.y - b.y;
            const d2 = Math.max(40, dx * dx + dy * dy);
            const f = 900 / d2;
            const inv = 1 / Math.sqrt(d2);
            a.vx += dx * inv * f;
            a.vy += dy * inv * f;
            b.vx -= dx * inv * f;
            b.vy -= dy * inv * f;
          }
        }
        for (const e of edges) {
          const a = byId.get(e.source);
          const b = byId.get(e.target);
          if (!a || !b) continue;
          const dx = b.x - a.x;
          const dy = b.y - a.y;
          a.vx += dx * 0.012;
          a.vy += dy * 0.012;
          b.vx -= dx * 0.012;
          b.vy -= dy * 0.012;
        }
        for (const n of nodes) {
          n.vx *= 0.84;
          n.vy *= 0.84;
          n.x += n.vx;
          n.y += n.vy;
        }
        tick++;
      }

      ctx.save();
      ctx.scale(dpr, dpr);
      ctx.clearRect(0, 0, w, h);

      ctx.strokeStyle = isDark ? 'rgba(148,163,184,0.22)' : 'rgba(71,85,105,0.2)';
      ctx.lineWidth = 1;
      for (const e of edges) {
        const a = byId.get(e.source);
        const b = byId.get(e.target);
        if (!a || !b) continue;
        ctx.beginPath();
        ctx.moveTo(a.x, a.y);
        ctx.lineTo(b.x, b.y);
        ctx.stroke();
      }

      ctx.font = '11px -apple-system, sans-serif';
      for (const n of nodes) {
        const r = Math.min(13, 5 + n.degree * 1.1);
        ctx.beginPath();
        ctx.arc(n.x, n.y, r, 0, Math.PI * 2);
        ctx.fillStyle =
          n.kind === 'collection' ? '#6366f1' : n.kind === 'whiteboard' ? '#10b981' : '#007aff';
        ctx.fill();
        ctx.fillStyle = isDark ? '#cbd5e1' : '#334155';
        ctx.fillText(n.label.slice(0, 22), n.x + r + 5, n.y + 4);
      }
      ctx.restore();

      if (tick < 180) {
        rafId = requestAnimationFrame(step);
      }
    };

    rafId = requestAnimationFrame(step);
    return () => cancelAnimationFrame(rafId);
  }, [data, filter, isDark]);

  const handleClick = (e: React.MouseEvent<HTMLCanvasElement>) => {
    const rect = canvasRef.current?.getBoundingClientRect();
    if (!rect) return;
    const x = e.clientX - rect.left;
    const y = e.clientY - rect.top;
    const hit = nodesRef.current.find((n) => Math.hypot(n.x - x, n.y - y) < 16);
    if (!hit) return;
    if (hit.kind === 'note') navigate({ kind: 'note', noteId: hit.id });
    else if (hit.kind === 'collection') navigate({ kind: 'collection', collectionId: hit.id });
    else if (hit.kind === 'whiteboard') navigate({ kind: 'whiteboard', whiteboardId: hit.id });
  };

  return (
    <div className="relative h-full w-full overflow-hidden">
      <div className="mote-chrome absolute top-4 left-4 z-10 flex items-center gap-3 rounded-xl border px-3.5 py-2 text-xs shadow-md">
        <span className="font-semibold">Knowledge Graph</span>
        <span className="text-[var(--mote-muted)]">
          {data?.nodes.length ?? 0} nodes · {data?.edges.length ?? 0} links
        </span>
        <input
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          placeholder="Filter nodes…"
          className="w-40 rounded-lg border border-[var(--mote-border)] bg-transparent px-2 py-0.5 outline-none"
        />
      </div>
      <canvas ref={canvasRef} onClick={handleClick} className="h-full w-full cursor-pointer" />
    </div>
  );
}

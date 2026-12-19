import { useEffect, type MutableRefObject } from 'react';
import type { MoteApiClient } from '../api/client';
import type { AppRoute, NoteDetail, WorkspaceSnapshot } from '../types/mote';

function percentile(arr: number[], p: number): number {
  if (arr.length === 0) return 0;
  const sorted = [...arr].sort((a, b) => a - b);
  const idx = Math.min(sorted.length - 1, Math.floor((p / 100) * sorted.length));
  return Number(sorted[idx].toFixed(2));
}

/**
 * Exposes `window.__moteBench` for automated real-Electron perf benchmarking (`MOTE_BENCH_OUT`).
 */
export function useWorkspaceBenchmarkBridge({
  apiRef,
  noteCacheRef,
  route,
  workspace,
  navigate,
}: {
  apiRef: MutableRefObject<MoteApiClient>;
  noteCacheRef: MutableRefObject<Map<string, NoteDetail>>;
  route: AppRoute;
  workspace: WorkspaceSnapshot | null;
  navigate: (next: AppRoute, opts?: { split?: boolean }) => void;
}): void {
  useEffect(() => {
    window.__moteBench = {
      navigate: (r) => navigate(r),
      getState: () => ({
        route,
        noteCount: workspace?.notes.filter((n) => !n.deleted_at).length ?? 0,
        collectionCount: workspace?.databases.filter((d) => !d.deleted_at).length ?? 0,
        whiteboardCount: workspace?.whiteboards.filter((w) => !w.deleted_at && !w.is_embedded).length ?? 0,
      }),
      measureScroll: async (selector = '[data-mote-scroll="primary"]', steps = 120) => {
        const el = document.querySelector<HTMLElement>(selector) || document.documentElement;
        const maxScroll = Math.max(400, el.scrollHeight - el.clientHeight);
        const frameDeltas: number[] = [];
        const start = performance.now();
        let prev = start;
        el.scrollTop = 0;

        for (let i = 1; i <= steps; i++) {
          await new Promise<void>((resolve) => {
            requestAnimationFrame((ts) => {
              frameDeltas.push(ts - prev);
              prev = ts;
              const progress = i <= steps / 2 ? i / (steps / 2) : (steps - i) / (steps / 2);
              el.scrollTop = Math.round(progress * maxScroll);
              resolve();
            });
          });
        }
        const durationMs = performance.now() - start;
        return {
          frames: frameDeltas.length,
          durationMs: Number(durationMs.toFixed(1)),
          avgFps: Number(((frameDeltas.length / durationMs) * 1000).toFixed(1)),
          p50FrameMs: percentile(frameDeltas, 50),
          p95FrameMs: percentile(frameDeltas, 95),
          p99FrameMs: percentile(frameDeltas, 99),
          droppedFramesOver16ms: frameDeltas.filter((d) => d > 16.7).length,
          droppedFramesOver33ms: frameDeltas.filter((d) => d > 33.3).length,
        };
      },
      measureCanvasPan: async (steps = 90) => {
        const svg = document.querySelector<SVGSVGElement>('svg');
        const frameDeltas: number[] = [];
        let last = performance.now();
        const start = last;
        for (let i = 0; i < steps; i++) {
          await new Promise<void>((resolve) => {
            requestAnimationFrame((now) => {
              frameDeltas.push(now - last);
              last = now;
              if (svg) {
                const zoomStep = i % 15 === 0;
                svg.dispatchEvent(
                  new WheelEvent('wheel', {
                    deltaX: zoomStep ? 0 : 14,
                    deltaY: zoomStep ? -18 : 8,
                    ctrlKey: zoomStep,
                    clientX: 480,
                    clientY: 360,
                    cancelable: true,
                    bubbles: true,
                  }),
                );
              }
              resolve();
            });
          });
        }
        const durationMs = performance.now() - start;
        return {
          frames: frameDeltas.length,
          durationMs: Number(durationMs.toFixed(1)),
          avgFps: Number(((frameDeltas.length / durationMs) * 1000).toFixed(1)),
          p50FrameMs: percentile(frameDeltas, 50),
          p95FrameMs: percentile(frameDeltas, 95),
          p99FrameMs: percentile(frameDeltas, 99),
          droppedFramesOver16ms: frameDeltas.filter((d) => d > 16.7).length,
          droppedFramesOver33ms: frameDeltas.filter((d) => d > 33.3).length,
        };
      },
      measureNoteSwitches: async (noteIds) => {
        const runPass = async (ids: string[]) => {
          const times: number[] = [];
          for (const id of ids) {
            const t0 = performance.now();
            navigate({ kind: 'note', noteId: id });
            for (let frame = 0; frame < 60; frame++) {
              await new Promise<void>((r) => requestAnimationFrame(() => r()));
              const activeEl = document.querySelector<HTMLElement>('[data-active-note-id]');
              if (activeEl?.dataset.activeNoteId === id) break;
            }
            times.push(performance.now() - t0);
          }
          const avg = times.reduce((a, b) => a + b, 0) / Math.max(1, times.length);
          return {
            count: times.length,
            avgMs: Number(avg.toFixed(2)),
            p50Ms: percentile(times, 50),
            p95Ms: percentile(times, 95),
          };
        };

        // Pass 1: Cold uncached switches (clear LRU so every switch fetches over loopback HTTP)
        noteCacheRef.current.clear();
        const cold = await runPass(noteIds);
        // Pass 2: Warm switches (LRU / hover-prefetched hit — zero HTTP wait)
        const warm = await runPass([...noteIds].reverse());
        return {
          ...cold,
          warmAvgMs: warm.avgMs,
          warmP50Ms: warm.p50Ms,
          warmP95Ms: warm.p95Ms,
        };
      },
      measureTyping: async (chars = 60) => {
        const editorEl = document.querySelector<HTMLElement>('.ProseMirror');
        const times: number[] = [];
        if (editorEl) {
          editorEl.focus();
          for (let i = 0; i < chars; i++) {
            const t0 = performance.now();
            document.execCommand('insertText', false, i % 10 === 9 ? ' ' : 'a');
            await new Promise<void>((r) => requestAnimationFrame(() => r()));
            times.push(performance.now() - t0);
          }
        }
        const avg = times.reduce((a, b) => a + b, 0) / Math.max(1, times.length);
        return {
          chars: times.length,
          avgInputToPaintMs: Number(avg.toFixed(2)),
          p95InputToPaintMs: percentile(times, 95),
        };
      },
      measureSearch: async (queries) => {
        const times: number[] = [];
        for (const q of queries) {
          const t0 = performance.now();
          await apiRef.current.search(q, { mode: 'hybrid', limit: 20 });
          times.push(performance.now() - t0);
        }
        const avg = times.reduce((a, b) => a + b, 0) / Math.max(1, times.length);
        return {
          queries: times.length,
          avgMs: Number(avg.toFixed(2)),
          p95Ms: percentile(times, 95),
        };
      },
    };
  }, [apiRef, navigate, noteCacheRef, route, workspace]);
}

import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ExternalLink, FileText, Lock, Maximize2, Minimize2 } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import {
  getWarmWhiteboard,
  setWarmWhiteboard,
} from '../state/viewWarmCaches';
import type { WhiteboardArrowBinding, WhiteboardElement, WhiteboardPoint, WhiteboardScene } from '../types/mote';
import {
  EMPTY_SCENE,
  alignElements,
  autoLayoutElements,
  buildArrowheadPath,
  buildConnectorPath,
  distributeElements,
  findNearestAnchor,
  getCachedPenPath,
  getElementAnchorPoint,
  getElementBounds,
  getSelectionBounds,
  hitTestElement,
  isConnectable,
  isLikelyMermaidSource,
  measureApproxTextWidth,
  parseScene,
  rectsIntersect,
  resolveCanvasFill,
  resolveCanvasStroke,
  resolveElementTextColor,
  resolveStickyStroke,
  syncBoundConnectors,
  wrapSvgText,
  type AlignMode,
  type AnchorSide,
  type CanvasTool,
  type RectBox,
} from './whiteboard/canvasEngine';
import {
  CanvasBottomDock,
  CanvasContextMenu,
  CanvasTopChrome,
  CanvasZoomPill,
  ImportMermaidModal,
  PresentationPill,
  SelectionMiniBar,
} from './whiteboard/CanvasChrome';
import { NoteCardPickerModal } from './whiteboard/NoteCardPickerModal';

type ResizeHandle = 'nw' | 'n' | 'ne' | 'e' | 'se' | 's' | 'sw' | 'w';

interface SnapGuide {
  axis: 'x' | 'y';
  pos: number;
}

export default function WhiteboardView({
  whiteboardId,
  inModal = false,
  useGlobalTopbar = false,
  onCloseModal,
  flushRef,
}: {
  whiteboardId: string;
  inModal?: boolean;
  useGlobalTopbar?: boolean;
  onCloseModal?: () => void;
  flushRef?: React.MutableRefObject<(() => Promise<void>) | null>;
}) {
  const { api, workspace, isDark, pushToast, navigate, refreshWorkspace, subscribeChangeEvents } = useWorkspace();
  const apiBase = api.getBaseUrl();
  const initialWb = useMemo(() => {
    const cached = getWarmWhiteboard(apiBase, whiteboardId);
    if (cached) {
      return {
        title: cached.title || 'Untitled Canvas',
        pinned: Boolean(cached.pinned),
        hiddenAt: cached.hidden_at ?? null,
        scene: parseScene(cached.scene_json),
        fromCache: true,
      };
    }
    const summary = workspace?.whiteboards.find((w) => w.id === whiteboardId);
    return {
      title: summary?.title || 'Untitled Canvas',
      pinned: Boolean(summary?.pinned),
      hiddenAt: summary?.hidden_at ?? null,
      scene: EMPTY_SCENE,
      fromCache: false,
    };
    // Hydrate initial state synchronously on mount for this whiteboardId
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [whiteboardId]);

  const [title, setTitle] = useState(() => initialWb.title);
  const [pinned, setPinned] = useState(() => initialWb.pinned);
  const [hiddenAt, setHiddenAt] = useState<number | null>(() => initialWb.hiddenAt);
  const [scene, setScene] = useState<WhiteboardScene>(() => initialWb.scene);
  const [tool, setTool] = useState<CanvasTool>('select');
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [editingId, setEditingId] = useState<string | null>(null);
  const [undoStack, setUndoStack] = useState<WhiteboardScene[]>([]);
  const [redoStack, setRedoStack] = useState<WhiteboardScene[]>([]);
  const [presentIdx, setPresentIdx] = useState<number | null>(null);
  const [canvasSize, setCanvasSize] = useState({ w: 1280, h: 800 });
  const [canvasMeasured, setCanvasMeasured] = useState(false);
  const [snapToGrid, setSnapToGrid] = useState(false);
  const [spaceHeld, setSpaceHeld] = useState(false);
  const [marquee, setMarquee] = useState<RectBox | null>(null);
  const [snapGuides, setSnapGuides] = useState<SnapGuide[]>([]);
  const [hoverAnchor, setHoverAnchor] = useState<{ elementId: string; anchor: AnchorSide; point: WhiteboardPoint } | null>(null);
  const [contextMenu, setContextMenu] = useState<{ x: number; y: number } | null>(null);
  const [notePickerOpen, setNotePickerOpen] = useState(false);
  const [mermaidModalOpen, setMermaidModalOpen] = useState(false);
  const [canvasHelpOpen, setCanvasHelpOpen] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);

  const svgRef = useRef<SVGSVGElement | null>(null);
  const viewportGRef = useRef<SVGGElement | null>(null);
  const gridPatternRef = useRef<SVGPatternElement | null>(null);
  const zoomLabelRef = useRef<HTMLSpanElement | null>(null);
  const imageInputRef = useRef<HTMLInputElement | null>(null);
  const clipboardRef = useRef<WhiteboardElement[]>([]);
  const viewportRef = useRef(scene.viewport);
  const panRafRef = useRef<number | null>(null);
  const wheelCommitTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const sceneRef = useRef(scene);
  sceneRef.current = scene;
  const titleRef = useRef(title);
  titleRef.current = title;
  const dirtyRef = useRef(false);
  const lastLocalSaveAtRef = useRef(0);
  const editingIdRef = useRef<string | null>(null);
  editingIdRef.current = editingId;
  const needsInitialFitRef = useRef(
    initialWb.fromCache &&
      initialWb.scene.elements.length > 0 &&
      initialWb.scene.viewport.x === 0 &&
      initialWb.scene.viewport.y === 0 &&
      initialWb.scene.viewport.zoom === 1,
  );
  const preDragSceneRef = useRef<WhiteboardScene | null>(null);
  const erasedAnyRef = useRef(false);

  const dragRef = useRef<{
    mode: 'pan' | 'move' | 'draw' | 'pen' | 'arrow' | 'quickConnect' | 'marquee' | 'resize' | 'endpoint' | 'erase';
    pointerId?: number;
    startX: number;
    startY: number;
    origX: number;
    origY: number;
    targetId?: string;
    sourceElementId?: string;
    sourceAnchor?: AnchorSide;
    quickConnectMoved?: boolean;
    handle?: ResizeHandle;
    endpointWhich?: 'start' | 'end';
    origBounds?: RectBox;
    origPositions?: Map<string, { x: number; y: number; start?: WhiteboardPoint; end?: WhiteboardPoint }>;
  } | null>(null);

  const capturePointer = (pointerId: number) => {
    try {
      svgRef.current?.setPointerCapture(pointerId);
    } catch {
      // ignore synthetic events
    }
  };

  const releasePointer = (pointerId?: number) => {
    if (pointerId === undefined) return;
    try {
      if (svgRef.current?.hasPointerCapture(pointerId)) {
        svgRef.current.releasePointerCapture(pointerId);
      }
    } catch {
      // ignore
    }
  };

  const activeFolders = useMemo(
    () => (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden),
    [workspace?.folders],
  );

  useEffect(() => {
    viewportRef.current = scene.viewport;
  }, [scene.viewport]);

  // Measure SVG viewport size for culling
  useEffect(() => {
    const el = svgRef.current;
    if (!el) return;
    const measure = () => {
      const r = el.getBoundingClientRect();
      if (r.width > 0 && r.height > 0) {
        setCanvasSize({ w: r.width, h: r.height });
        setCanvasMeasured(true);
      }
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Direct rAF DOM update for 60Hz/120Hz pan/zoom with ZERO React re-renders during gesture
  const scheduleViewportDomSync = useCallback(() => {
    if (panRafRef.current !== null) return;
    panRafRef.current = requestAnimationFrame(() => {
      panRafRef.current = null;
      const vp = viewportRef.current;
      if (viewportGRef.current) {
        viewportGRef.current.setAttribute('transform', `translate(${vp.x}, ${vp.y}) scale(${vp.zoom})`);
      }
      if (gridPatternRef.current) {
        let step = 16 * vp.zoom;
        while (step < 16) step *= 2;
        while (step >= 32) step /= 2;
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

  const vpAnimRafRef = useRef<number | null>(null);
  const cancelViewportAnim = useCallback(() => {
    if (vpAnimRafRef.current !== null) {
      cancelAnimationFrame(vpAnimRafRef.current);
      vpAnimRafRef.current = null;
    }
  }, []);

  // Smooth 120fps direct-DOM camera glide for zoom buttons, Fit-to-Canvas & Presentation slides;
  // immediately interruptible by any trackpad wheel or drag gesture (0ms lag).
  const animateViewportTo = useCallback(
    (target: { x: number; y: number; zoom: number }, durationMs = 280) => {
      cancelViewportAnim();
      const reduceMotion =
        typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
      const from = { ...viewportRef.current };
      if (reduceMotion || durationMs <= 0) {
        viewportRef.current = target;
        scheduleViewportDomSync();
        commitViewportToReact();
        return;
      }
      const start = performance.now();
      const step = (now: number) => {
        const t = Math.min(1, (now - start) / durationMs);
        // Apple exponential deceleration spring: 73% travel in first 70ms, silky asymptotic settle tail
        const ease = 1 - Math.pow(1 - t, 4.5);
        viewportRef.current = {
          x: from.x + (target.x - from.x) * ease,
          y: from.y + (target.y - from.y) * ease,
          zoom: from.zoom + (target.zoom - from.zoom) * ease,
        };
        scheduleViewportDomSync();
        if (t < 1) {
          vpAnimRafRef.current = requestAnimationFrame(step);
        } else {
          vpAnimRafRef.current = null;
          viewportRef.current = target;
          scheduleViewportDomSync();
          commitViewportToReact();
        }
      };
      vpAnimRafRef.current = requestAnimationFrame(step);
    },
    [cancelViewportAnim, commitViewportToReact, scheduleViewportDomSync],
  );

  const zoomAroundCenter = useCallback(
    (nextZoomRaw: number) => {
      const cur = viewportRef.current;
      const nextZoom = Math.max(0.15, Math.min(4, nextZoomRaw));
      const cx = canvasSize.w / 2;
      const cy = canvasSize.h / 2;
      const ratio = nextZoom / Math.max(0.01, cur.zoom);
      animateViewportTo(
        {
          zoom: nextZoom,
          x: cx - (cx - cur.x) * ratio,
          y: cy - (cy - cur.y) * ratio,
        },
        165,
      );
    },
    [animateViewportTo, canvasSize.h, canvasSize.w],
  );

  useEffect(() => {
    return () => {
      if (panRafRef.current !== null) cancelAnimationFrame(panRafRef.current);
      if (vpAnimRafRef.current !== null) cancelAnimationFrame(vpAnimRafRef.current);
      if (wheelCommitTimerRef.current) clearTimeout(wheelCommitTimerRef.current);
    };
  }, []);

  // Non-passive native wheel listener for smooth trackpad pan & cursor-centered pinch/zoom
  useEffect(() => {
    const el = svgRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      cancelViewportAnim();
      const cur = viewportRef.current;
      if (e.ctrlKey || e.metaKey) {
        const factor = Math.exp(-e.deltaY * 0.004);
        const nextZoom = Math.max(0.15, Math.min(4, cur.zoom * factor));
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
  }, [cancelViewportAnim, commitViewportToReact, scheduleViewportDomSync]);

  const flushSaveNow = useCallback(async () => {
    if (saveTimerRef.current) {
      clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
    if (!dirtyRef.current) return;
    dirtyRef.current = false;
    lastLocalSaveAtRef.current = Date.now();
    try {
      const saved = await api.updateWhiteboard(whiteboardId, {
        title: titleRef.current,
        scene_json: sceneRef.current,
      });
      lastLocalSaveAtRef.current = Date.now();
      setWarmWhiteboard(apiBase, saved);
    } catch (err) {
      dirtyRef.current = true;
      pushToast({ kind: 'error', message: `Couldn't save canvas: ${err instanceof Error ? err.message : String(err)}` });
    }
  }, [api, apiBase, pushToast, whiteboardId]);

  useEffect(() => {
    if (!flushRef) return;
    flushRef.current = flushSaveNow;
    return () => {
      flushRef.current = null;
    };
  }, [flushRef, flushSaveNow]);

  const loadWhiteboard = useCallback(async () => {
    try {
      const wb = await api.getWhiteboard(whiteboardId);
      setWarmWhiteboard(apiBase, wb);
      if (dirtyRef.current) return;
      setTitle(wb.title || 'Untitled Canvas');
      setPinned(Boolean(wb.pinned));
      setHiddenAt(wb.hidden_at ?? null);
      const parsed = parseScene(wb.scene_json);
      setScene(parsed);
      sceneRef.current = parsed;
      setLoadError(null);
      dirtyRef.current = false;
      needsInitialFitRef.current =
        parsed.elements.length > 0 &&
        parsed.viewport.x === 0 &&
        parsed.viewport.y === 0 &&
        parsed.viewport.zoom === 1;
    } catch (err) {
      if (!getWarmWhiteboard(apiBase, whiteboardId)) {
        setLoadError(err instanceof Error ? err.message : 'Failed to load canvas');
      }
    }
  }, [api, apiBase, whiteboardId]);

  // Live-sync remote whiteboard updates via SSE while preserving local pan/zoom viewport
  useEffect(() => {
    if (!subscribeChangeEvents) return;
    let reloadTimer: ReturnType<typeof setTimeout> | null = null;
    let reloadSeq = 0;

    const unsub = subscribeChangeEvents((ev) => {
      const relevant =
        (ev.entity === 'whiteboard' && ev.id === whiteboardId) ||
        (ev.entity === 'workspace' && ev.action === 'sync');
      if (!relevant) return;
      if (dirtyRef.current || editingIdRef.current || dragRef.current) return;
      if (Date.now() - lastLocalSaveAtRef.current < 1500) return;

      if (reloadTimer) clearTimeout(reloadTimer);
      reloadTimer = setTimeout(() => {
        reloadTimer = null;
        if (dirtyRef.current || editingIdRef.current || dragRef.current) return;
        if (Date.now() - lastLocalSaveAtRef.current < 1500) return;
        const seq = ++reloadSeq;
        void api
          .getWhiteboard(whiteboardId)
          .then((wb) => {
            if (seq !== reloadSeq) return;
            if (dirtyRef.current || editingIdRef.current || dragRef.current) return;
            if (Date.now() - lastLocalSaveAtRef.current < 1500) return;
            setWarmWhiteboard(apiBase, wb);
            if (wb.title !== titleRef.current) setTitle(wb.title || 'Untitled Canvas');
            setPinned(Boolean(wb.pinned));
            setHiddenAt(wb.hidden_at ?? null);
            const parsed = parseScene(wb.scene_json);
            const curElems = JSON.stringify(sceneRef.current.elements);
            const nextElems = JSON.stringify(parsed.elements);
            if (curElems !== nextElems) {
              const merged: WhiteboardScene = {
                ...parsed,
                viewport: viewportRef.current,
              };
              setScene(merged);
              sceneRef.current = merged;
            }
          })
          .catch(() => {});
      }, 80);
    });

    return () => {
      unsub();
      if (reloadTimer) clearTimeout(reloadTimer);
    };
  }, [api, apiBase, subscribeChangeEvents, whiteboardId]);

  useEffect(() => {
    void loadWhiteboard();
    const flushIfDirty = () => {
      if (dirtyRef.current) {
        void flushSaveNow();
      } else if (saveTimerRef.current) {
        clearTimeout(saveTimerRef.current);
        saveTimerRef.current = null;
      }
    };
    const onVis = () => {
      if (document.visibilityState === 'hidden') flushIfDirty();
    };
    window.addEventListener('beforeunload', flushIfDirty);
    document.addEventListener('visibilitychange', onVis);
    const offCmd = window.moteDesktop?.onWindowCommand((cmd) => {
      if (cmd === 'window-hidden') flushIfDirty();
    });
    return () => {
      window.removeEventListener('beforeunload', flushIfDirty);
      document.removeEventListener('visibilitychange', onVis);
      offCmd?.();
      flushIfDirty();
    };
  }, [flushSaveNow, loadWhiteboard]);

  const scheduleSave = useCallback(
    (nextScene: WhiteboardScene, nextTitle?: string) => {
      sceneRef.current = nextScene;
      if (nextTitle !== undefined) titleRef.current = nextTitle;
      dirtyRef.current = true;
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      saveTimerRef.current = setTimeout(() => {
        saveTimerRef.current = null;
        void flushSaveNow();
      }, 380);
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

  const snapVal = (v: number) => (snapToGrid ? Math.round(v / 16) * 16 : v);

  const clientToWorld = (clientX: number, clientY: number): WhiteboardPoint => {
    const rect = svgRef.current?.getBoundingClientRect();
    const sx = clientX - (rect?.left ?? 0);
    const sy = clientY - (rect?.top ?? 0);
    const vp = viewportRef.current;
    return {
      x: (sx - vp.x) / vp.zoom,
      y: (sy - vp.y) / vp.zoom,
    };
  };

  const getViewportCenterWorld = (): WhiteboardPoint => {
    const vp = viewportRef.current;
    return {
      x: (canvasSize.w / 2 - vp.x) / vp.zoom,
      y: (canvasSize.h / 2 - vp.y) / vp.zoom,
    };
  };

  // Selection helpers
  const selectedElements = useMemo(
    () => scene.elements.filter((e) => selectedIds.has(e.id)),
    [scene.elements, selectedIds],
  );
  const singleSelected = selectedElements.length === 1 ? selectedElements[0] : null;
  const frames = useMemo(() => scene.elements.filter((e) => e.type === 'frame'), [scene.elements]);
  const attachedNoteIds = useMemo(
    () =>
      new Set(
        scene.elements
          .filter((e) => (e.type === 'noteCard' || e.type === 'notecard') && e.noteId)
          .map((e) => e.noteId!),
      ),
    [scene.elements],
  );

  // Actions on selection
  const patchSelected = useCallback(
    (patch: Partial<WhiteboardElement>) => {
      if (selectedIds.size === 0) return;
      commitScene((prev) => ({
        ...prev,
        elements: syncBoundConnectors(
          prev.elements.map((el) => (selectedIds.has(el.id) ? { ...el, ...patch } : el)),
        ),
      }));
    },
    [commitScene, selectedIds],
  );

  const deleteSelected = useCallback(() => {
    if (selectedIds.size === 0) return;
    const prev = sceneRef.current;
    const toRemove = prev.elements.filter((el) => selectedIds.has(el.id) && !el.locked);
    if (toRemove.length === 0) {
      pushToast({ kind: 'info', message: 'Selected elements are locked' });
      return;
    }
    const delSet = new Set(toRemove.map((e) => e.id));
    // Detach any NoteCards cleanly on backend too
    for (const el of toRemove) {
      if ((el.type === 'noteCard' || el.type === 'notecard') && el.noteId) {
        void api.detachNoteFromWhiteboard(whiteboardId, el.noteId).catch(() => {});
      }
    }
    commitScene((p) => ({
      ...p,
      elements: p.elements.filter((el) => !delSet.has(el.id)),
    }));
    setSelectedIds(new Set());
    pushToast({
      kind: 'undo',
      message: toRemove.length === 1 ? 'Deleted element' : `Deleted ${toRemove.length} elements`,
      onUndo: () => {
        setScene(prev);
        scheduleSave(prev);
      },
    });
  }, [api, commitScene, pushToast, scheduleSave, selectedIds, whiteboardId]);

  const duplicateSelected = useCallback(() => {
    if (selectedIds.size === 0) return;
    const copies: WhiteboardElement[] = [];
    const newIds = new Set<string>();
    const groupRemap = new Map<string, string>();
    for (const el of sceneRef.current.elements) {
      if (!selectedIds.has(el.id)) continue;
      const newId = `el_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`;
      newIds.add(newId);
      let nextGroup = el.groupId;
      if (nextGroup) {
        if (!groupRemap.has(nextGroup)) groupRemap.set(nextGroup, `grp_${Date.now()}_${Math.random().toString(36).slice(2, 5)}`);
        nextGroup = groupRemap.get(nextGroup);
      }
      copies.push({
        ...JSON.parse(JSON.stringify(el)),
        id: newId,
        groupId: nextGroup,
        locked: false,
        x: el.x + 28,
        y: el.y + 28,
        startPoint: el.startPoint ? { x: el.startPoint.x + 28, y: el.startPoint.y + 28 } : undefined,
        endPoint: el.endPoint ? { x: el.endPoint.x + 28, y: el.endPoint.y + 28 } : undefined,
        startBinding: null,
        endBinding: null,
      });
    }
    if (copies.length === 0) return;
    commitScene((prev) => ({ ...prev, elements: [...prev.elements, ...copies] }));
    setSelectedIds(newIds);
  }, [commitScene, selectedIds]);

  const copySelected = useCallback(() => {
    const items = sceneRef.current.elements.filter((e) => selectedIds.has(e.id));
    if (items.length === 0) return;
    clipboardRef.current = JSON.parse(JSON.stringify(items));
    void navigator.clipboard?.writeText('__MOTE_CANVAS_CLIPBOARD__').catch(() => {});
    pushToast({ kind: 'info', message: `Copied ${items.length} element${items.length === 1 ? '' : 's'}` });
  }, [pushToast, selectedIds]);

  const pasteClipboard = useCallback(() => {
    if (clipboardRef.current.length === 0) return;
    const newIds = new Set<string>();
    const pasted: WhiteboardElement[] = clipboardRef.current.map((el) => {
      const id = `el_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`;
      newIds.add(id);
      return {
        ...JSON.parse(JSON.stringify(el)),
        id,
        locked: false,
        x: el.x + 36,
        y: el.y + 36,
        startPoint: el.startPoint ? { x: el.startPoint.x + 36, y: el.startPoint.y + 36 } : undefined,
        endPoint: el.endPoint ? { x: el.endPoint.x + 36, y: el.endPoint.y + 36 } : undefined,
        startBinding: null,
        endBinding: null,
      };
    });
    clipboardRef.current = pasted;
    commitScene((prev) => ({ ...prev, elements: [...prev.elements, ...pasted] }));
    setSelectedIds(newIds);
  }, [commitScene]);

  const groupSelected = useCallback(() => {
    if (selectedIds.size < 2) return;
    const gid = `grp_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
    patchSelected({ groupId: gid });
  }, [patchSelected, selectedIds.size]);

  const ungroupSelected = useCallback(() => {
    if (selectedIds.size === 0) return;
    patchSelected({ groupId: undefined });
  }, [patchSelected, selectedIds.size]);

  const toggleLockSelected = useCallback(() => {
    if (selectedIds.size === 0) return;
    const allLocked = selectedElements.every((e) => Boolean(e.locked));
    patchSelected({ locked: !allLocked });
  }, [patchSelected, selectedElements, selectedIds.size]);

  const bringToFront = useCallback(() => {
    if (selectedIds.size === 0) return;
    commitScene((prev) => {
      const keep = prev.elements.filter((e) => !selectedIds.has(e.id));
      const top = prev.elements.filter((e) => selectedIds.has(e.id));
      return { ...prev, elements: [...keep, ...top] };
    });
  }, [commitScene, selectedIds]);

  const sendToBack = useCallback(() => {
    if (selectedIds.size === 0) return;
    commitScene((prev) => {
      const bot = prev.elements.filter((e) => selectedIds.has(e.id));
      const rest = prev.elements.filter((e) => !selectedIds.has(e.id));
      return { ...prev, elements: [...bot, ...rest] };
    });
  }, [commitScene, selectedIds]);

  const runAutoLayout = useCallback(() => {
    const nextEls = autoLayoutElements(sceneRef.current.elements, selectedIds.size >= 2 ? selectedIds : undefined);
    commitScene((prev) => ({ ...prev, elements: nextEls }));
    pushToast({ kind: 'success', message: 'Auto-layout applied' });
  }, [commitScene, pushToast, selectedIds]);

  const fitToCanvas = useCallback(
    (durationMs = 220) => {
      const els = sceneRef.current.elements;
      if (els.length === 0) {
        animateViewportTo({ x: 0, y: 0, zoom: 1 }, durationMs);
        return;
      }
      let minX = Infinity;
      let minY = Infinity;
      let maxX = -Infinity;
      let maxY = -Infinity;
      for (const el of els) {
        const b = getElementBounds(el);
        if (b.x < minX) minX = b.x;
        if (b.y < minY) minY = b.y;
        if (b.x + b.width > maxX) maxX = b.x + b.width;
        if (b.y + b.height > maxY) maxY = b.y + b.height;
      }
      const pad = 88;
      const w = Math.max(100, maxX - minX);
      const h = Math.max(100, maxY - minY);
      const zoom = Math.max(0.2, Math.min(1.5, Math.min((canvasSize.w - pad * 2) / w, (canvasSize.h - pad * 2) / h)));
      animateViewportTo(
        {
          zoom,
          x: canvasSize.w / 2 - (minX + w / 2) * zoom,
          y: canvasSize.h / 2 - (minY + h / 2) * zoom,
        },
        durationMs,
      );
    },
    [animateViewportTo, canvasSize.h, canvasSize.w],
  );

  // Auto-fit fresh/Mermaid-imported scenes once the SVG viewport has measured
  useEffect(() => {
    if (!canvasMeasured || !needsInitialFitRef.current || scene.elements.length === 0) return;
    needsInitialFitRef.current = false;
    fitToCanvas(0);
  }, [canvasMeasured, fitToCanvas, scene.elements.length]);

  const jumpToFrame = useCallback(
    (idx: number) => {
      const f = frames[idx];
      if (!f || !svgRef.current) return;
      const rect = svgRef.current.getBoundingClientRect();
      const zoom = Math.min(rect.width / (f.width + 80), rect.height / (f.height + 80), 2);
      animateViewportTo(
        {
          zoom,
          x: rect.width / 2 - (f.x + f.width / 2) * zoom,
          y: rect.height / 2 - (f.y + f.height / 2) * zoom,
        },
        240,
      );
      setPresentIdx(idx);
      setSelectedIds(new Set());
      setEditingId(null);
    },
    [animateViewportTo, frames],
  );

  // Mindmap Tab (child) & Enter (sibling) flow
  const spawnMindmapNode = useCallback(
    (kind: 'child' | 'sibling') => {
      if (!singleSelected || !isConnectable(singleSelected)) return;
      const parentArrow =
        kind === 'sibling'
          ? sceneRef.current.elements.find(
              (e) => (e.type === 'arrow' || e.type === 'line') && e.endBinding?.elementId === singleSelected.id,
            )
          : null;
      const sourceEl =
        kind === 'sibling' && parentArrow?.startBinding?.elementId
          ? sceneRef.current.elements.find((e) => e.id === parentArrow.startBinding!.elementId) || singleSelected
          : singleSelected;

      const nodeId = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
      const arrowId = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}a`;
      const newW = Math.max(140, singleSelected.width || 160);
      const newH = Math.max(56, singleSelected.height || 64);

      let nx = singleSelected.x + (singleSelected.width || 160) + 100;
      let ny = singleSelected.y;
      if (kind === 'sibling') {
        nx = singleSelected.x;
        ny = singleSelected.y + (singleSelected.height || 64) + 32;
      } else {
        // Stack below any existing children of sourceEl
        const existingChildren = sceneRef.current.elements
          .filter((e) => (e.type === 'arrow' || e.type === 'line') && e.startBinding?.elementId === sourceEl.id && e.endBinding?.elementId)
          .map((e) => sceneRef.current.elements.find((x) => x.id === e.endBinding!.elementId))
          .filter((x): x is WhiteboardElement => Boolean(x));
        if (existingChildren.length > 0) {
          const lowest = Math.max(...existingChildren.map((c) => c.y + (c.height || 64)));
          ny = lowest + 28;
        }
      }

      const newNode: WhiteboardElement = {
        id: nodeId,
        type: singleSelected.type === 'sticky' ? 'sticky' : 'rect',
        x: snapVal(nx),
        y: snapVal(ny),
        width: newW,
        height: newH,
        strokeColor: singleSelected.strokeColor || 'ink',
        fillColor: singleSelected.type === 'sticky' ? '' : singleSelected.fillColor || 'tint-blue',
        tone: singleSelected.type === 'sticky' ? singleSelected.tone || 'sun' : undefined,
        strokeWidth: singleSelected.strokeWidth || 2,
        strokeStyle: 'solid',
        opacity: 1,
        cornerRadius: 10,
        zIndex: sceneRef.current.elements.length,
        text: '',
      };

      const startPt = getElementAnchorPoint(sourceEl, 'right');
      const endPt = getElementAnchorPoint(newNode, 'left');
      const newArrow: WhiteboardElement = {
        id: arrowId,
        type: 'arrow',
        x: Math.min(startPt.x, endPt.x),
        y: Math.min(startPt.y, endPt.y),
        width: Math.abs(endPt.x - startPt.x),
        height: Math.abs(endPt.y - startPt.y),
        strokeColor: 'ink',
        fillColor: 'transparent',
        strokeWidth: 2,
        strokeStyle: 'solid',
        opacity: 1,
        zIndex: sceneRef.current.elements.length + 1,
        startPoint: startPt,
        endPoint: endPt,
        startBinding: { elementId: sourceEl.id, anchor: 'right' },
        endBinding: { elementId: newNode.id, anchor: 'left' },
        routing: 'curved',
        endArrowhead: 'arrow',
      };

      const toAdd = kind === 'sibling' && !parentArrow ? [newNode] : [newNode, newArrow];
      commitScene((prev) => ({ ...prev, elements: [...prev.elements, ...toAdd] }));
      setSelectedIds(new Set([nodeId]));
      setEditingId(nodeId);
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [commitScene, singleSelected, snapToGrid],
  );

  // Image upload helper (for I tool, drop, or paste)
  const insertImageFile = useCallback(
    async (file: File, worldPt?: WhiteboardPoint) => {
      try {
        const up = await api.uploadBlob(file);
        const center = worldPt || getViewportCenterWorld();
        const aspect = up.width && up.height ? up.width / up.height : 1.5;
        const w = Math.min(420, up.width || 320);
        const h = Math.round(w / Math.max(0.25, aspect));
        const id = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
        const imgEl: WhiteboardElement = {
          id,
          type: 'image',
          x: Math.round(center.x - w / 2),
          y: Math.round(center.y - h / 2),
          width: w,
          height: h,
          strokeColor: 'ink',
          fillColor: 'transparent',
          strokeWidth: 0,
          strokeStyle: 'solid',
          opacity: 1,
          zIndex: sceneRef.current.elements.length,
          sha256: up.sha256,
          alt: file.name,
        };
        commitScene((prev) => ({ ...prev, elements: [...prev.elements, imgEl] }));
        setSelectedIds(new Set([id]));
        setTool('select');
      } catch (err) {
        pushToast({ kind: 'error', message: `Image upload failed: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [api, canvasSize.h, canvasSize.w, commitScene, pushToast],
  );

  // Attach NoteCard(s) via Go backend + reload scene cleanly
  const handleAttachNotes = async (noteIds: string[]) => {
    try {
      await flushSaveNow();
      const center = getViewportCenterWorld();
      let latest = null;
      for (let i = 0; i < noteIds.length; i++) {
        latest = await api.attachNoteToWhiteboard(whiteboardId, {
          note_id: noteIds[i],
          x: Math.round(center.x - 120 + i * 36),
          y: Math.round(center.y - 60 + i * 36),
          display_mode: 'compact',
        });
      }
      if (latest) {
        setScene(parseScene(latest.scene_json));
        dirtyRef.current = false;
      }
      await refreshWorkspace();
      pushToast({ kind: 'success', message: `Attached ${noteIds.length} note${noteIds.length === 1 ? '' : 's'} to Canvas` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Attach note failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  // Export SVG / 2x PNG / Mermaid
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
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Export SVG failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleExportPNG = async () => {
    try {
      await flushSaveNow();
      const svgText = await api.exportWhiteboardSvg(whiteboardId, isDark);
      const svgBlob = new Blob([svgText], { type: 'image/svg+xml;charset=utf-8' });
      const url = URL.createObjectURL(svgBlob);
      try {
        const img = new Image();
        await new Promise<void>((resolve, reject) => {
          img.onload = () => resolve();
          img.onerror = () => reject(new Error('Failed to rasterize SVG'));
          img.src = url;
        });
        const scale = 2; // 2× Retina PNG
        const w = Math.max(400, img.naturalWidth || 1200);
        const h = Math.max(300, img.naturalHeight || 800);
        const canvas = document.createElement('canvas');
        canvas.width = w * scale;
        canvas.height = h * scale;
        const ctx = canvas.getContext('2d');
        if (!ctx) throw new Error('Canvas 2D unavailable');
        ctx.fillStyle = isDark ? '#111318' : '#ffffff';
        ctx.fillRect(0, 0, canvas.width, canvas.height);
        ctx.scale(scale, scale);
        ctx.drawImage(img, 0, 0, w, h);
        const pngBlob = await new Promise<Blob | null>((r) => canvas.toBlob(r, 'image/png'));
        if (!pngBlob) throw new Error('PNG encoding failed');
        const bytes = new Uint8Array(await pngBlob.arrayBuffer());
        if (window.moteDesktop) {
          const saved = await window.moteDesktop.saveFile({
            title: 'Export Canvas PNG (2×)',
            defaultPath: `${title.replace(/[/\\:*?"<>|]/g, '_')}.png`,
            content: bytes,
            filters: [{ name: 'PNG Image', extensions: ['png'] }],
          });
          if (saved) pushToast({ kind: 'success', message: 'Exported 2× Retina PNG' });
        }
      } finally {
        URL.revokeObjectURL(url);
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Export PNG failed: ${err instanceof Error ? err.message : String(err)}` });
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

  // Global keyboard shortcuts + Space hold-to-pan + Paste image
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      const inInput = target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable);
      const mod = e.metaKey || e.ctrlKey;

      if (e.code === 'Space' && !inInput && presentIdx === null) {
        setSpaceHeld(true);
      }

      if (e.key === 'Escape') {
        if (e.defaultPrevented) return;
        if (canvasHelpOpen) {
          e.preventDefault();
          setCanvasHelpOpen(false);
          return;
        }
        if (notePickerOpen || mermaidModalOpen) return;
        if (contextMenu) {
          e.preventDefault();
          setContextMenu(null);
          return;
        }
        if (editingId) {
          e.preventDefault();
          setEditingId(null);
          scheduleSave(sceneRef.current);
          return;
        }
        if (inInput && target) {
          e.preventDefault();
          target.blur();
          return;
        }
        if (presentIdx !== null) {
          e.preventDefault();
          setPresentIdx(null);
          return;
        }
        if (selectedIds.size > 0) {
          e.preventDefault();
          setSelectedIds(new Set());
          return;
        }
        if (tool !== 'select') {
          e.preventDefault();
          setTool('select');
          return;
        }
        if (inModal && onCloseModal) {
          e.preventDefault();
          onCloseModal();
          return;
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
        if (frames.length > 0 && (e.key === 'ArrowRight' || e.key === ' ')) {
          e.preventDefault();
          jumpToFrame((presentIdx + 1) % frames.length);
          return;
        }
        if (frames.length > 0 && e.key === 'ArrowLeft') {
          e.preventDefault();
          jumpToFrame((presentIdx - 1 + frames.length) % frames.length);
          return;
        }
        return;
      }

      if (mod && e.key.toLowerCase() === 'z') {
        e.preventDefault();
        if (e.shiftKey) redo();
        else undo();
        return;
      }
      if (mod && e.key.toLowerCase() === 'a') {
        if (e.shiftKey) {
          e.preventDefault();
          runAutoLayout();
        } else {
          e.preventDefault();
          setSelectedIds(new Set(sceneRef.current.elements.map((el) => el.id)));
        }
        return;
      }
      if (mod && e.key.toLowerCase() === 'd') {
        e.preventDefault();
        duplicateSelected();
        return;
      }
      if (mod && e.key.toLowerCase() === 'c' && selectedIds.size > 0) {
        e.preventDefault();
        copySelected();
        return;
      }
      if (mod && e.key.toLowerCase() === 'g') {
        e.preventDefault();
        if (e.shiftKey) ungroupSelected();
        else groupSelected();
        return;
      }
      if (mod && e.shiftKey && e.key.toLowerCase() === 'l') {
        e.preventDefault();
        toggleLockSelected();
        return;
      }
      if (mod && e.key === ']') {
        e.preventDefault();
        bringToFront();
        return;
      }
      if (mod && e.key === '[') {
        e.preventDefault();
        sendToBack();
        return;
      }
      if (mod && e.key === '0') {
        e.preventDefault();
        zoomAroundCenter(1);
        return;
      }
      if (e.shiftKey && e.key === '!') {
        e.preventDefault();
        fitToCanvas();
        return;
      }

      if ((e.key === 'Delete' || e.key === 'Backspace') && selectedIds.size > 0) {
        e.preventDefault();
        deleteSelected();
        return;
      }

      // Mindmap Tab / Enter when a single shape/sticky is selected
      if (e.key === 'Tab' && singleSelected && isConnectable(singleSelected)) {
        e.preventDefault();
        spawnMindmapNode('child');
        return;
      }
      if (e.key === 'Enter' && singleSelected && isConnectable(singleSelected) && !editingId) {
        e.preventDefault();
        spawnMindmapNode('sibling');
        return;
      }

      // Arrow / Shift+Arrow nudge
      if (selectedIds.size > 0 && ['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].includes(e.key)) {
        e.preventDefault();
        const step = e.shiftKey ? 16 : 1;
        const dx = e.key === 'ArrowLeft' ? -step : e.key === 'ArrowRight' ? step : 0;
        const dy = e.key === 'ArrowUp' ? -step : e.key === 'ArrowDown' ? step : 0;
        commitScene((prev) => ({
          ...prev,
          elements: syncBoundConnectors(
            prev.elements.map((el) => {
              if (!selectedIds.has(el.id) || el.locked) return el;
              if (el.type === 'arrow' || el.type === 'line') {
                return {
                  ...el,
                  x: el.x + dx,
                  y: el.y + dy,
                  startPoint: el.startPoint ? { x: el.startPoint.x + dx, y: el.startPoint.y + dy } : undefined,
                  endPoint: el.endPoint ? { x: el.endPoint.x + dx, y: el.endPoint.y + dy } : undefined,
                };
              }
              return { ...el, x: el.x + dx, y: el.y + dy };
            }),
          ),
        }));
        return;
      }

      // Single-letter tool shortcuts & Canvas `?` shortcut sheet
      if (!mod && !e.altKey) {
        if (e.key === '?') {
          e.preventDefault();
          setCanvasHelpOpen((v) => !v);
          return;
        }
        const k = e.key.toLowerCase();
        if (k === 'i') {
          e.preventDefault();
          imageInputRef.current?.click();
          return;
        }
        if (k === 'n') {
          e.preventDefault();
          setNotePickerOpen(true);
          return;
        }
        const toolKeys: Record<string, CanvasTool> = {
          v: 'select',
          h: 'pan',
          r: 'rect',
          o: 'ellipse',
          d: 'diamond',
          a: 'arrow',
          l: 'line',
          p: 'pen',
          e: 'eraser',
          s: 'sticky',
          t: 'text',
          f: 'frame',
        };
        if (toolKeys[k]) {
          e.preventDefault();
          setTool(toolKeys[k]);
        }
      }
    };

    const onKeyUp = (e: KeyboardEvent) => {
      if (e.code === 'Space') setSpaceHeld(false);
    };

    const onPaste = (e: ClipboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) return;
      const files = Array.from(e.clipboardData?.files || []).filter((f) => f.type.startsWith('image/'));
      if (files.length > 0) {
        e.preventDefault();
        for (const f of files) void insertImageFile(f);
        return;
      }
      const text = e.clipboardData?.getData('text/plain')?.trim() || '';
      if ((!text || text === '__MOTE_CANVAS_CLIPBOARD__') && clipboardRef.current.length > 0) {
        e.preventDefault();
        pasteClipboard();
        return;
      }
      if (!text) return;
      e.preventDefault();
      if (isLikelyMermaidSource(text)) {
        const cleaned = text.replace(/^```mermaid\s*\n?/i, '').replace(/```\s*$/, '').trim();
        void (async () => {
          try {
            await flushSaveNow();
            const updated = await api.whiteboardFromMermaid({
              whiteboard_ref: whiteboardId,
              code: cleaned,
              replace: false,
            });
            const parsed = parseScene(updated.scene_json);
            setScene(parsed);
            sceneRef.current = parsed;
            dirtyRef.current = false;
            requestAnimationFrame(() => fitToCanvas(300));
            pushToast({ kind: 'success', message: 'Inserted Mermaid diagram from clipboard' });
          } catch (err) {
            pushToast({ kind: 'error', message: `Mermaid paste failed: ${err instanceof Error ? err.message : String(err)}` });
          }
        })();
        return;
      }
      const center = getViewportCenterWorld();
      const rawLines = text.split('\n');
      const maxLineW = Math.max(...rawLines.map((l) => measureApproxTextWidth(l, 14)), 120);
      const w = Math.min(420, Math.max(140, Math.ceil(maxLineW) + 28));
      const wrappedCount = wrapSvgText(text, w, 14).length;
      const h = Math.max(38, Math.min(360, wrappedCount * 22 + 16));
      const id = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
      const txtEl: WhiteboardElement = {
        id,
        type: 'text',
        x: Math.round(center.x - w / 2),
        y: Math.round(center.y - h / 2),
        width: w,
        height: h,
        strokeColor: 'ink',
        fillColor: 'transparent',
        strokeWidth: 2,
        strokeStyle: 'solid',
        opacity: 1,
        fontSize: 14,
        zIndex: sceneRef.current.elements.length,
        text,
      };
      commitScene((prev) => ({ ...prev, elements: [...prev.elements, txtEl] }));
      setSelectedIds(new Set([id]));
      setTool('select');
    };

    const onWinCmd = (ev: Event) => {
      if ((ev as CustomEvent<string>).detail === 'save') void flushSaveNow();
    };

    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('keyup', onKeyUp);
    window.addEventListener('paste', onPaste);
    window.addEventListener('mote:window-command', onWinCmd);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('keyup', onKeyUp);
      window.removeEventListener('paste', onPaste);
      window.removeEventListener('mote:window-command', onWinCmd);
    };
  }, [
    api,
    bringToFront,
    canvasHelpOpen,
    canvasSize.h,
    canvasSize.w,
    commitScene,
    contextMenu,
    copySelected,
    deleteSelected,
    duplicateSelected,
    editingId,
    fitToCanvas,
    flushSaveNow,
    frames.length,
    groupSelected,
    inModal,
    insertImageFile,
    jumpToFrame,
    mermaidModalOpen,
    notePickerOpen,
    onCloseModal,
    pasteClipboard,
    presentIdx,
    pushToast,
    redo,
    runAutoLayout,
    scheduleSave,
    selectedIds,
    sendToBack,
    singleSelected,
    spawnMindmapNode,
    toggleLockSelected,
    tool,
    undo,
    ungroupSelected,
    whiteboardId,
    zoomAroundCenter,
  ]);

  /* ------------------------------------------------------------------------ */
  /* Pointer Interactions (Pan, Marquee, Move, 8-Way Resize, Bind, Erase, Pen) */
  /* ------------------------------------------------------------------------ */
  const handleCanvasPointerDown = (e: React.PointerEvent<SVGSVGElement>) => {
    setContextMenu(null);
    if (e.button === 2) return;
    cancelViewportAnim();
    if (e.button === 1 || tool === 'pan' || spaceHeld) {
      const vp = viewportRef.current;
      capturePointer(e.pointerId);
      dragRef.current = { mode: 'pan', pointerId: e.pointerId, startX: e.clientX, startY: e.clientY, origX: vp.x, origY: vp.y };
      return;
    }

    const pt = clientToWorld(e.clientX, e.clientY);

    if (tool === 'eraser') {
      preDragSceneRef.current = sceneRef.current;
      erasedAnyRef.current = false;
      capturePointer(e.pointerId);
      dragRef.current = { mode: 'erase', pointerId: e.pointerId, startX: pt.x, startY: pt.y, origX: pt.x, origY: pt.y };
      // Erase immediately at pointer down
      const hit = [...sceneRef.current.elements].reverse().find((el) => !el.locked && hitTestElement(pt, el, 8));
      if (hit) {
        erasedAnyRef.current = true;
        setScene((prev) => ({ ...prev, elements: prev.elements.filter((x) => x.id !== hit.id) }));
      }
      return;
    }

    if (tool === 'select') {
      if (!e.shiftKey) setSelectedIds(new Set());
      setEditingId(null);
      capturePointer(e.pointerId);
      dragRef.current = { mode: 'marquee', pointerId: e.pointerId, startX: pt.x, startY: pt.y, origX: pt.x, origY: pt.y };
      setMarquee({ x: pt.x, y: pt.y, width: 0, height: 0 });
      return;
    }

    if (tool === 'image') {
      imageInputRef.current?.click();
      setTool('select');
      return;
    }
    if (tool === 'noteCard') {
      setNotePickerOpen(true);
      setTool('select');
      return;
    }

    const id = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
    const isConn = tool === 'arrow' || tool === 'line';
    const anchorStart = isConn ? findNearestAnchor(pt, sceneRef.current.elements) : null;
    const sx = anchorStart ? anchorStart.point.x : snapVal(pt.x);
    const sy = anchorStart ? anchorStart.point.y : snapVal(pt.y);

    const base: WhiteboardElement = {
      id,
      type: tool,
      x: sx,
      y: sy,
      width: tool === 'sticky' ? 180 : tool === 'text' ? 160 : 4,
      height: tool === 'sticky' ? 120 : tool === 'text' ? 36 : 4,
      strokeColor: 'ink',
      fillColor: tool === 'sticky' ? '' : tool === 'frame' || isConn || tool === 'pen' || tool === 'text' ? 'transparent' : 'tint-blue',
      tone: tool === 'sticky' ? 'sun' : undefined,
      strokeWidth: 2,
      strokeStyle: 'solid',
      opacity: 1,
      cornerRadius: tool === 'rect' ? 10 : undefined,
      zIndex: scene.elements.length,
      text: '',
      title: tool === 'frame' ? `Slide ${frames.length + 1}` : undefined,
      points: tool === 'pen' ? [[0, 0, e.pressure || 0.5]] : undefined,
      startPoint: isConn ? { x: sx, y: sy } : undefined,
      endPoint: isConn ? { x: sx + 1, y: sy + 1 } : undefined,
      startBinding: anchorStart ? { elementId: anchorStart.elementId, anchor: anchorStart.anchor } : null,
      endBinding: null,
      routing: tool === 'arrow' ? 'curved' : tool === 'line' ? 'straight' : undefined,
      endArrowhead: tool === 'arrow' ? 'arrow' : 'none',
    };

    commitScene((prev) => ({ ...prev, elements: [...prev.elements, base] }));
    setSelectedIds(new Set([id]));

    if (tool === 'text' || tool === 'sticky') {
      setEditingId(id);
      setTool('select');
      return;
    }

    capturePointer(e.pointerId);
    dragRef.current = {
      mode: tool === 'pen' ? 'pen' : isConn ? 'arrow' : 'draw',
      pointerId: e.pointerId,
      startX: sx,
      startY: sy,
      origX: sx,
      origY: sy,
      targetId: id,
    };
  };

  const handleCanvasDoubleClick = (e: React.MouseEvent<SVGSVGElement>) => {
    if (tool !== 'select' || presentIdx !== null) return;
    if ((e.target as Element)?.closest('[data-canvas-el]')) return;
    const pt = clientToWorld(e.clientX, e.clientY);
    const id = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
    const txt: WhiteboardElement = {
      id,
      type: 'text',
      x: snapVal(pt.x - 60),
      y: snapVal(pt.y - 16),
      width: 180,
      height: 36,
      strokeColor: 'ink',
      fillColor: 'transparent',
      strokeWidth: 2,
      strokeStyle: 'solid',
      opacity: 1,
      zIndex: scene.elements.length,
      text: '',
    };
    commitScene((prev) => ({ ...prev, elements: [...prev.elements, txt] }));
    setSelectedIds(new Set([id]));
    setEditingId(id);
  };

  const handleCanvasPointerMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const drag = dragRef.current;
    const pt = clientToWorld(e.clientX, e.clientY);

    // Show live magnetic anchor highlight while hovering with Arrow/Line tool
    if (!drag && (tool === 'arrow' || tool === 'line')) {
      setHoverAnchor(findNearestAnchor(pt, sceneRef.current.elements));
      return;
    }

    if (!drag) return;

    if (drag.mode === 'pan') {
      viewportRef.current = {
        ...viewportRef.current,
        x: drag.origX + (e.clientX - drag.startX),
        y: drag.origY + (e.clientY - drag.startY),
      };
      scheduleViewportDomSync();
      return;
    }

    if (drag.mode === 'marquee') {
      const box: RectBox = {
        x: Math.min(drag.startX, pt.x),
        y: Math.min(drag.startY, pt.y),
        width: Math.abs(pt.x - drag.startX),
        height: Math.abs(pt.y - drag.startY),
      };
      setMarquee(box);
      const hits = new Set<string>();
      for (const el of sceneRef.current.elements) {
        if (rectsIntersect(box, getElementBounds(el))) hits.add(el.id);
      }
      setSelectedIds(hits);
      return;
    }

    if (drag.mode === 'erase') {
      const hit = [...sceneRef.current.elements].reverse().find((el) => !el.locked && hitTestElement(pt, el, 8));
      if (hit) {
        erasedAnyRef.current = true;
        setScene((prev) => ({ ...prev, elements: prev.elements.filter((x) => x.id !== hit.id) }));
      }
      return;
    }

    if (drag.mode === 'move' && drag.origPositions) {
      let dx = pt.x - drag.startX;
      let dy = pt.y - drag.startY;
      if (snapToGrid) {
        dx = Math.round(dx / 16) * 16;
        dy = Math.round(dy / 16) * 16;
      }

      // Smart alignment snap guides for single-item move
      const guides: SnapGuide[] = [];
      if (drag.origPositions.size === 1 && drag.targetId) {
        const orig = drag.origPositions.get(drag.targetId)!;
        const moving = sceneRef.current.elements.find((x) => x.id === drag.targetId);
        if (moving && isConnectable(moving)) {
          const candX = orig.x + dx;
          const candY = orig.y + dy;
          const candCx = candX + (moving.width || 0) / 2;
          const candCy = candY + (moving.height || 0) / 2;
          for (const other of sceneRef.current.elements) {
            if (other.id === drag.targetId || !isConnectable(other)) continue;
            const oCx = other.x + (other.width || 0) / 2;
            const oCy = other.y + (other.height || 0) / 2;
            if (Math.abs(candCx - oCx) < 6) {
              dx = oCx - (moving.width || 0) / 2 - orig.x;
              guides.push({ axis: 'x', pos: oCx });
            } else if (Math.abs(candX - other.x) < 6) {
              dx = other.x - orig.x;
              guides.push({ axis: 'x', pos: other.x });
            }
            if (Math.abs(candCy - oCy) < 6) {
              dy = oCy - (moving.height || 0) / 2 - orig.y;
              guides.push({ axis: 'y', pos: oCy });
            } else if (Math.abs(candY - other.y) < 6) {
              dy = other.y - orig.y;
              guides.push({ axis: 'y', pos: other.y });
            }
          }
        }
      }
      setSnapGuides(guides.slice(0, 2));

      setScene((prev) => ({
        ...prev,
        elements: syncBoundConnectors(
          prev.elements.map((el) => {
            const orig = drag.origPositions?.get(el.id);
            if (!orig || el.locked) return el;
            if (el.type === 'arrow' || el.type === 'line') {
              const startBoundMoving = Boolean(el.startBinding && drag.origPositions?.has(el.startBinding.elementId));
              const endBoundMoving = Boolean(el.endBinding && drag.origPositions?.has(el.endBinding.elementId));
              if (startBoundMoving && endBoundMoving) {
                return el;
              }
              return {
                ...el,
                x: orig.x + dx,
                y: orig.y + dy,
                startPoint: orig.start ? { x: orig.start.x + dx, y: orig.start.y + dy } : undefined,
                endPoint: orig.end ? { x: orig.end.x + dx, y: orig.end.y + dy } : undefined,
                startBinding: startBoundMoving ? el.startBinding : null,
                endBinding: endBoundMoving ? el.endBinding : null,
              };
            }
            return { ...el, x: orig.x + dx, y: orig.y + dy };
          }),
        ),
      }));
      return;
    }

    if (drag.mode === 'resize' && drag.targetId && drag.handle && drag.origBounds) {
      const b = drag.origBounds;
      const dx = pt.x - drag.startX;
      const dy = pt.y - drag.startY;
      let nx = b.x;
      let ny = b.y;
      let nw = b.width;
      let nh = b.height;
      const h = drag.handle;

      if (h.includes('e')) nw = Math.max(24, b.width + dx);
      if (h.includes('s')) nh = Math.max(24, b.height + dy);
      if (h.includes('w')) {
        const clamped = Math.min(b.width - 24, dx);
        nx = b.x + clamped;
        nw = b.width - clamped;
      }
      if (h.includes('n')) {
        const clamped = Math.min(b.height - 24, dy);
        ny = b.y + clamped;
        nh = b.height - clamped;
      }
      if (e.shiftKey && (h.length === 2)) {
        const ratio = b.width / Math.max(1, b.height);
        nh = Math.max(24, nw / ratio);
      }
      if (snapToGrid) {
        nx = Math.round(nx / 16) * 16;
        ny = Math.round(ny / 16) * 16;
        nw = Math.max(32, Math.round(nw / 16) * 16);
        nh = Math.max(32, Math.round(nh / 16) * 16);
      }

      setScene((prev) => ({
        ...prev,
        elements: syncBoundConnectors(
          prev.elements.map((el) => (el.id === drag.targetId ? { ...el, x: nx, y: ny, width: nw, height: nh } : el)),
        ),
      }));
      return;
    }

    if (drag.mode === 'endpoint' && drag.targetId && drag.endpointWhich) {
      const anchor = findNearestAnchor(pt, sceneRef.current.elements, drag.targetId);
      setHoverAnchor(anchor);
      const targetPt = anchor ? anchor.point : { x: snapVal(pt.x), y: snapVal(pt.y) };
      const binding: WhiteboardArrowBinding | null = anchor
        ? { elementId: anchor.elementId, anchor: anchor.anchor }
        : null;
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) => {
          if (el.id !== drag.targetId) return el;
          const sp = drag.endpointWhich === 'start' ? targetPt : el.startPoint || { x: el.x, y: el.y };
          const ep = drag.endpointWhich === 'end' ? targetPt : el.endPoint || { x: el.x + el.width, y: el.y + el.height };
          return {
            ...el,
            x: Math.min(sp.x, ep.x),
            y: Math.min(sp.y, ep.y),
            width: Math.abs(ep.x - sp.x),
            height: Math.abs(ep.y - sp.y),
            startPoint: sp,
            endPoint: ep,
            startBinding: drag.endpointWhich === 'start' ? binding : el.startBinding,
            endBinding: drag.endpointWhich === 'end' ? binding : el.endBinding,
          };
        }),
      }));
      return;
    }

    if (drag.mode === 'draw' && drag.targetId) {
      const wx = snapVal(pt.x);
      const wy = snapVal(pt.y);
      const x = Math.min(drag.startX, wx);
      const y = Math.min(drag.startY, wy);
      const width = Math.max(16, Math.abs(wx - drag.startX));
      const height = Math.max(16, Math.abs(wy - drag.startY));
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) => (el.id === drag.targetId ? { ...el, x, y, width, height } : el)),
      }));
      return;
    }

    if (drag.mode === 'pen' && drag.targetId) {
      // High-sampling pointer coalescing for smooth trackpad/stylus curves
      const coalesced = e.nativeEvent.getCoalescedEvents?.() || [e.nativeEvent];
      const added: Array<[number, number, number]> = [];
      const curEl = sceneRef.current.elements.find((el) => el.id === drag.targetId);
      if (!curEl) return;
      for (const ce of coalesced) {
        const wpt = clientToWorld(ce.clientX, ce.clientY);
        added.push([wpt.x - curEl.x, wpt.y - curEl.y, ce.pressure || 0.5]);
      }
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) =>
          el.id === drag.targetId ? { ...el, points: [...(el.points || []), ...added] } : el,
        ),
      }));
      return;
    }

    if ((drag.mode === 'arrow' || drag.mode === 'quickConnect') && drag.targetId) {
      if (drag.mode === 'quickConnect' && Math.hypot(pt.x - drag.startX, pt.y - drag.startY) > 14) {
        drag.quickConnectMoved = true;
      }
      const anchorPool =
        drag.mode === 'quickConnect' && drag.sourceElementId
          ? sceneRef.current.elements.filter((x) => x.id !== drag.sourceElementId)
          : sceneRef.current.elements;
      const anchor = findNearestAnchor(pt, anchorPool, drag.targetId);
      setHoverAnchor(anchor);
      const endPt = anchor ? anchor.point : { x: snapVal(pt.x), y: snapVal(pt.y) };
      setScene((prev) => ({
        ...prev,
        elements: prev.elements.map((el) =>
          el.id === drag.targetId
            ? {
                ...el,
                x: Math.min(drag.startX, endPt.x),
                y: Math.min(drag.startY, endPt.y),
                width: Math.abs(endPt.x - drag.startX),
                height: Math.abs(endPt.y - drag.startY),
                endPoint: endPt,
                endBinding: anchor ? { elementId: anchor.elementId, anchor: anchor.anchor } : null,
              }
            : el,
        ),
      }));
    }
  };

  const handleCanvasPointerUp = () => {
    if (!dragRef.current) return;
    const drag = dragRef.current;
    const mode = drag.mode;
    releasePointer(drag.pointerId);
    dragRef.current = null;
    setMarquee(null);
    setSnapGuides([]);
    setHoverAnchor(null);

    if (mode === 'pan') {
      commitViewportToReact();
      return;
    }
    if (mode === 'marquee') return;
    if (mode === 'quickConnect' && drag.targetId && drag.sourceElementId && drag.sourceAnchor) {
      const snap = preDragSceneRef.current;
      preDragSceneRef.current = null;
      const curEls = sceneRef.current.elements;
      const arrow = curEls.find((x) => x.id === drag.targetId);
      const src = curEls.find((x) => x.id === drag.sourceElementId);
      if (!arrow || !src) return;
      if (arrow.endBinding) {
        if (snap) {
          setUndoStack((u) => [...u.slice(-39), snap]);
          setRedoStack([]);
        }
        setSelectedIds(new Set([arrow.id]));
        scheduleSave(sceneRef.current);
        return;
      }
      const endPt = arrow.endPoint || { x: drag.startX, y: drag.startY };
      const dist = Math.hypot(endPt.x - drag.startX, endPt.y - drag.startY);
      if (drag.quickConnectMoved && dist < 40) {
        if (snap) setScene(snap);
        return;
      }
      const opp: Record<AnchorSide, AnchorSide> = { top: 'bottom', bottom: 'top', left: 'right', right: 'left', center: 'center' };
      const nw = Math.max(140, src.width || 160);
      const nh = Math.max(56, src.height || 64);
      const gap = 92;
      let nx = endPt.x - nw / 2;
      let ny = endPt.y - nh / 2;
      let targetAnchor: AnchorSide = opp[drag.sourceAnchor];
      if (!drag.quickConnectMoved) {
        if (drag.sourceAnchor === 'right') {
          nx = src.x + (src.width || 160) + gap;
          ny = src.y + ((src.height || 64) - nh) / 2;
        } else if (drag.sourceAnchor === 'left') {
          nx = src.x - gap - nw;
          ny = src.y + ((src.height || 64) - nh) / 2;
        } else if (drag.sourceAnchor === 'bottom') {
          nx = src.x + ((src.width || 160) - nw) / 2;
          ny = src.y + (src.height || 64) + gap;
        } else {
          nx = src.x + ((src.width || 160) - nw) / 2;
          ny = src.y - gap - nh;
        }
        // Avoid overlapping an already-connected sibling node when quick-clicking a port
        const stepHorizontal = drag.sourceAnchor === 'top' || drag.sourceAnchor === 'bottom';
        for (let attempt = 0; attempt < 12; attempt++) {
          const cand: RectBox = { x: nx, y: ny, width: nw, height: nh };
          const overlaps = curEls.some(
            (other) => other.id !== arrow.id && isConnectable(other) && rectsIntersect(cand, getElementBounds(other)),
          );
          if (!overlaps) break;
          if (stepHorizontal) nx += nw + 28;
          else ny += nh + 28;
        }
      } else {
        const ddx = endPt.x - drag.startX;
        const ddy = endPt.y - drag.startY;
        if (Math.abs(ddx) >= Math.abs(ddy)) {
          targetAnchor = ddx >= 0 ? 'left' : 'right';
        } else {
          targetAnchor = ddy >= 0 ? 'top' : 'bottom';
        }
      }
      const nodeId = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
      const newNode: WhiteboardElement = {
        id: nodeId,
        type: src.type === 'sticky' ? 'sticky' : 'rect',
        x: snapVal(Math.round(nx)),
        y: snapVal(Math.round(ny)),
        width: nw,
        height: nh,
        strokeColor: src.strokeColor || 'ink',
        fillColor: src.type === 'sticky' ? '' : src.fillColor || 'tint-blue',
        tone: src.type === 'sticky' ? src.tone || 'sun' : undefined,
        strokeWidth: src.strokeWidth || 2,
        strokeStyle: 'solid',
        opacity: 1,
        cornerRadius: 10,
        zIndex: curEls.length,
        text: '',
      };
      const updatedEls = syncBoundConnectors([
        ...curEls.map((x) =>
          x.id === arrow.id ? { ...x, endBinding: { elementId: nodeId, anchor: targetAnchor } } : x,
        ),
        newNode,
      ]);
      const nextScene: WhiteboardScene = { ...sceneRef.current, elements: updatedEls };
      if (snap) {
        setUndoStack((u) => [...u.slice(-39), snap]);
        setRedoStack([]);
      }
      setScene(nextScene);
      sceneRef.current = nextScene;
      setSelectedIds(new Set([nodeId]));
      setEditingId(nodeId);
      scheduleSave(nextScene);
      return;
    }
    if (mode === 'erase') {
      if (erasedAnyRef.current && preDragSceneRef.current) {
        const snap = preDragSceneRef.current;
        preDragSceneRef.current = null;
        setUndoStack((u) => [...u.slice(-39), snap]);
        setRedoStack([]);
        scheduleSave(sceneRef.current);
        pushToast({
          kind: 'undo',
          message: 'Erased elements',
          onUndo: () => {
            setScene(snap);
            scheduleSave(snap);
          },
        });
      }
      return;
    }
    if ((mode === 'move' || mode === 'resize' || mode === 'endpoint') && preDragSceneRef.current) {
      const snap = preDragSceneRef.current;
      preDragSceneRef.current = null;
      setUndoStack((u) => [...u.slice(-39), snap]);
      setRedoStack([]);
    }
    scheduleSave(sceneRef.current);
    if (tool !== 'pen' && tool !== 'eraser') setTool('select');
  };

  // Start dragging element(s)
  const startMoveElement = (e: React.PointerEvent, el: WhiteboardElement) => {
    if (tool === 'eraser' || tool === 'pan' || spaceHeld) return;
    if (tool !== 'select') return;
    e.stopPropagation();
    setContextMenu(null);

    let nextSel = new Set(selectedIds);
    if (e.shiftKey) {
      if (nextSel.has(el.id)) nextSel.delete(el.id);
      else nextSel.add(el.id);
    } else if (!nextSel.has(el.id)) {
      nextSel = new Set([el.id]);
      if (el.groupId) {
        for (const other of sceneRef.current.elements) {
          if (other.groupId === el.groupId) nextSel.add(other.id);
        }
      }
    }
    setSelectedIds(nextSel);

    if (el.locked) return;

    const pt = clientToWorld(e.clientX, e.clientY);
    const origPositions = new Map<string, { x: number; y: number; start?: WhiteboardPoint; end?: WhiteboardPoint }>();
    const addOrig = (item: WhiteboardElement) => {
      if (item.locked || origPositions.has(item.id)) return;
      origPositions.set(item.id, {
        x: item.x,
        y: item.y,
        start: item.startPoint ? { ...item.startPoint } : undefined,
        end: item.endPoint ? { ...item.endPoint } : undefined,
      });
    };
    const selectedFrames: WhiteboardElement[] = [];
    for (const item of sceneRef.current.elements) {
      if (nextSel.has(item.id) && !item.locked) {
        addOrig(item);
        if (item.type === 'frame') selectedFrames.push(item);
      }
    }
    // Dragging a Frame moves its contained elements along with it (hold Alt to move Frame alone)
    if (selectedFrames.length > 0 && !e.altKey) {
      for (const item of sceneRef.current.elements) {
        if (item.locked || origPositions.has(item.id)) continue;
        const b = getElementBounds(item);
        const cx = b.x + b.width / 2;
        const cy = b.y + b.height / 2;
        for (const f of selectedFrames) {
          const fw = Math.max(f.width, 200);
          const fh = Math.max(f.height, 140);
          if (cx >= f.x && cx <= f.x + fw && cy >= f.y && cy <= f.y + fh) {
            addOrig(item);
            break;
          }
        }
      }
    }
    preDragSceneRef.current = sceneRef.current;
    capturePointer(e.pointerId);
    dragRef.current = {
      mode: 'move',
      pointerId: e.pointerId,
      startX: pt.x,
      startY: pt.y,
      origX: el.x,
      origY: el.y,
      targetId: el.id,
      origPositions,
    };
  };

  // Viewport culling + paint Frames strictly behind all other elements
  const visibleElements = useMemo(() => {
    const vp = scene.viewport;
    const zoom = Math.max(0.15, vp.zoom);
    const pad = 380 / zoom;
    const minX = -vp.x / zoom - pad;
    const minY = -vp.y / zoom - pad;
    const maxX = (canvasSize.w - vp.x) / zoom + pad;
    const maxY = (canvasSize.h - vp.y) / zoom + pad;
    const kept = scene.elements.filter((el) => {
      if (selectedIds.has(el.id) || el.id === editingId || el.type === 'frame') return true;
      const b = getElementBounds(el);
      return b.x + b.width >= minX && b.x <= maxX && b.y + b.height >= minY && b.y <= maxY;
    });
    const bgFrames = kept.filter((e) => e.type === 'frame');
    const fgOthers = kept.filter((e) => e.type !== 'frame');
    return [...bgFrames, ...fgOthers];
  }, [canvasSize.h, canvasSize.w, editingId, scene.elements, scene.viewport, selectedIds]);

  const activeCursor =
    tool === 'pan' || spaceHeld
      ? 'cursor-grab'
      : tool === 'select'
        ? 'cursor-default'
        : tool === 'eraser'
          ? 'cursor-cell'
          : 'cursor-crosshair';

  const resizeHandlesFor = (el: WhiteboardElement): Array<{ h: ResizeHandle; x: number; y: number; cursor: string }> => {
    const b = getElementBounds(el);
    return [
      { h: 'nw', x: b.x, y: b.y, cursor: 'nwse-resize' },
      { h: 'n', x: b.x + b.width / 2, y: b.y, cursor: 'ns-resize' },
      { h: 'ne', x: b.x + b.width, y: b.y, cursor: 'nesw-resize' },
      { h: 'e', x: b.x + b.width, y: b.y + b.height / 2, cursor: 'ew-resize' },
      { h: 'se', x: b.x + b.width, y: b.y + b.height, cursor: 'nwse-resize' },
      { h: 's', x: b.x + b.width / 2, y: b.y + b.height, cursor: 'ns-resize' },
      { h: 'sw', x: b.x, y: b.y + b.height, cursor: 'nesw-resize' },
      { h: 'w', x: b.x, y: b.y + b.height / 2, cursor: 'ew-resize' },
    ];
  };

  return (
    <div
      className="mote-fade-in relative flex h-full w-full flex-col overflow-hidden select-none"
      onDragOver={(e) => {
        if (e.dataTransfer.types.includes('Files')) e.preventDefault();
      }}
      onDrop={(e) => {
        const imgs = Array.from(e.dataTransfer.files || []).filter((f) => f.type.startsWith('image/'));
        if (imgs.length === 0) return;
        e.preventDefault();
        const pt = clientToWorld(e.clientX, e.clientY);
        for (const f of imgs) void insertImageFile(f, pt);
      }}
    >
      {/* Hidden image picker input for Image (I) tool */}
      <input
        ref={imageInputRef}
        type="file"
        accept="image/*"
        className="hidden"
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (f) void insertImageFile(f);
          e.target.value = '';
        }}
      />

      {loadError && (
        <div className="absolute top-16 left-1/2 z-30 flex -translate-x-1/2 items-center gap-3 rounded-xl border border-red-500/35 bg-red-500/12 px-4 py-2 text-xs text-red-600 dark:text-red-400">
          <span>Failed to load canvas: {loadError}</span>
          <button type="button" onClick={() => void loadWhiteboard()} className="underline cursor-pointer">
            Retry
          </button>
        </div>
      )}

      {/* Editing Chrome (hidden during Presentation Mode for an immersive slide experience) */}
      {presentIdx === null && (
        <>
          <CanvasTopChrome
            title={title}
            pinned={pinned}
            hidden={Boolean(hiddenAt)}
            inModal={inModal}
            useGlobalTopbar={useGlobalTopbar}
            folders={activeFolders}
            frameCount={frames.length}
            canUndo={undoStack.length > 0}
            canRedo={redoStack.length > 0}
            onChangeTitle={(next) => {
              setTitle(next);
              scheduleSave(scene, next);
            }}
            onToggleFavorite={async () => {
              const next = !pinned;
              setPinned(next);
              await api.updateWhiteboard(whiteboardId, { pinned: next });
              await refreshWorkspace();
            }}
            onDuplicateCanvas={async () => {
              await flushSaveNow();
              const dup = await api.createWhiteboard({ title: `${title || 'Canvas'} (Copy)` });
              await api.updateWhiteboard(dup.id, { scene_json: sceneRef.current });
              await refreshWorkspace();
              navigate({ kind: 'whiteboard', whiteboardId: dup.id });
              pushToast({ kind: 'success', message: 'Duplicated Canvas' });
            }}
            onMoveToFolder={async (folderId) => {
              await api.updateWhiteboard(whiteboardId, { folder_id: folderId });
              await refreshWorkspace();
              pushToast({ kind: 'success', message: 'Moved Canvas' });
            }}
            onCopyDeepLink={() => {
              void navigator.clipboard.writeText(`mote://board/${whiteboardId}`);
              pushToast({ kind: 'success', message: 'Link copied' });
            }}
            onOpenImportMermaid={() => setMermaidModalOpen(true)}
            onCopyMermaid={() => void handleCopyMermaid()}
            onExportSVG={() => void handleExportSVG()}
            onExportPNG={() => void handleExportPNG()}
            onToggleHidden={async () => {
              const nextHidden = !hiddenAt;
              await api.updateWhiteboard(whiteboardId, { hidden: nextHidden });
              setHiddenAt(nextHidden ? Date.now() : null);
              await refreshWorkspace();
              if (nextHidden) navigate({ kind: 'home' });
              pushToast({
                kind: 'undo',
                message: nextHidden ? 'Moved Canvas to Hidden Space' : 'Restored Canvas from Hidden Space',
                onUndo: async () => {
                  await api.updateWhiteboard(whiteboardId, { hidden: !nextHidden });
                  await refreshWorkspace();
                },
              });
            }}
            onDeleteCanvas={async () => {
              await api.deleteWhiteboard(whiteboardId);
              await refreshWorkspace();
              navigate({ kind: 'home' });
              pushToast({
                kind: 'undo',
                message: `Moved "${title}" to Trash`,
                onUndo: async () => {
                  await api.restoreWhiteboard(whiteboardId);
                  await refreshWorkspace();
                  navigate({ kind: 'whiteboard', whiteboardId });
                },
              });
            }}
            onAutoLayout={runAutoLayout}
            onStartPresent={() => jumpToFrame(0)}
            layoutableCount={scene.elements.filter((e) => e.type !== 'arrow' && e.type !== 'line' && e.type !== 'pen').length}
            onUndo={undo}
            onRedo={redo}
            onCloseModal={
              onCloseModal
                ? () => {
                    void flushSaveNow().finally(() => onCloseModal());
                  }
                : undefined
            }
          />

          <SelectionMiniBar
            selected={selectedElements}
            isDark={isDark}
            topOffset={useGlobalTopbar && !inModal}
            onPatchSelected={patchSelected}
            onAlign={(mode: AlignMode) =>
              commitScene((prev) => ({ ...prev, elements: alignElements(prev.elements, selectedIds, mode) }))
            }
            onDistribute={(axis) =>
              commitScene((prev) => ({ ...prev, elements: distributeElements(prev.elements, selectedIds, axis) }))
            }
            onDuplicate={duplicateSelected}
            onToggleLock={toggleLockSelected}
            onGroup={groupSelected}
            onUngroup={ungroupSelected}
            onDelete={deleteSelected}
            onOpenNote={(nid) => {
              if (inModal && onCloseModal) onCloseModal();
              navigate({ kind: 'note', noteId: nid });
            }}
          />

          <CanvasBottomDock
            tool={tool}
            canUndo={undoStack.length > 0}
            canRedo={redoStack.length > 0}
            onSelectTool={setTool}
            onPickImage={() => imageInputRef.current?.click()}
            onOpenNoteCardPicker={() => setNotePickerOpen(true)}
            onUndo={undo}
            onRedo={redo}
          />

          <CanvasZoomPill
            zoomLabelRef={zoomLabelRef}
            zoomPct={Math.round(scene.viewport.zoom * 100)}
            snapToGrid={snapToGrid}
            helpOpen={canvasHelpOpen}
            onSetHelpOpen={setCanvasHelpOpen}
            onZoomIn={() => zoomAroundCenter(viewportRef.current.zoom * 1.2)}
            onZoomOut={() => zoomAroundCenter(viewportRef.current.zoom / 1.2)}
            onResetZoom={() => zoomAroundCenter(1)}
            onFitToCanvas={() => fitToCanvas(220)}
            onToggleSnap={() => setSnapToGrid((v) => !v)}
          />
        </>
      )}

      {/* Presentation Bottom Pill */}
      {presentIdx !== null && frames[presentIdx] && (
        <PresentationPill
          frameTitle={frames[presentIdx].title || `Slide ${presentIdx + 1}`}
          index={presentIdx}
          total={frames.length}
          onPrev={() => jumpToFrame((presentIdx - 1 + frames.length) % frames.length)}
          onNext={() => jumpToFrame((presentIdx + 1) % frames.length)}
          onExit={() => setPresentIdx(null)}
        />
      )}

      {/* Infinite SVG Canvas */}
      <svg
        ref={svgRef}
        data-mote-canvas="true"
        data-theme={isDark ? 'dark' : 'light'}
        onPointerDown={handleCanvasPointerDown}
        onPointerMove={handleCanvasPointerMove}
        onPointerUp={handleCanvasPointerUp}
        onPointerCancel={handleCanvasPointerUp}
        onDoubleClick={handleCanvasDoubleClick}
        onContextMenu={(e) => {
          e.preventDefault();
          setContextMenu({ x: e.clientX, y: e.clientY });
        }}
        className={`h-full w-full flex-1 ${activeCursor}`}
      >
        <defs>
          {(() => {
            let spacing = 16 * scene.viewport.zoom;
            while (spacing < 16) spacing *= 2;
            while (spacing >= 32) spacing /= 2;
            return (
              <pattern
                ref={gridPatternRef}
                id={`mote-grid-${whiteboardId}`}
                width={spacing}
                height={spacing}
                patternUnits="userSpaceOnUse"
                x={scene.viewport.x % spacing}
                y={scene.viewport.y % spacing}
              >
                <circle cx={1.5} cy={1.5} r={1.25} fill={isDark ? 'rgba(250,250,250,0.12)' : '#e5e5e5'} />
              </pattern>
            );
          })()}
        </defs>

        <rect width="100%" height="100%" fill={`url(#mote-grid-${whiteboardId})`} />

        <g ref={viewportGRef} transform={`translate(${scene.viewport.x}, ${scene.viewport.y}) scale(${scene.viewport.zoom})`}>
          {visibleElements.map((el) => {
            const isSelected = selectedIds.has(el.id);
            const isEditing = editingId === el.id;
            const stroke = resolveCanvasStroke(el.strokeColor, isDark);
            const fill = resolveCanvasFill(el.fillColor, el.tone, el.type === 'sticky', isDark);
            const textColor = resolveElementTextColor(el, isDark);
            const strokeDash = el.strokeStyle === 'dashed' ? '6 4' : undefined;
            const opacity = typeof el.opacity === 'number' ? el.opacity : 1;
            const radius = el.cornerRadius ?? 10;

            return (
              <g
                key={el.id}
                data-canvas-el={el.id}
                opacity={opacity}
                onPointerDown={(e) => startMoveElement(e, el)}
                onDoubleClick={(e) => {
                  e.stopPropagation();
                  if (el.locked) return;
                  if (el.type === 'noteCard' || el.type === 'notecard') {
                    if (el.noteId) {
                      if (inModal && onCloseModal) onCloseModal();
                      navigate({ kind: 'note', noteId: el.noteId });
                    }
                  } else if (el.type !== 'pen' && el.type !== 'image') {
                    setEditingId(el.id);
                  }
                }}
                className={tool === 'select' ? 'cursor-move' : undefined}
              >
                {el.type === 'rect' && (
                  <rect
                    x={el.x}
                    y={el.y}
                    width={Math.max(el.width, 16)}
                    height={Math.max(el.height, 16)}
                    rx={radius}
                    fill={fill}
                    stroke={isSelected ? '#007aff' : stroke}
                    strokeWidth={el.strokeWidth || 2}
                    strokeDasharray={strokeDash}
                  />
                )}

                {el.type === 'ellipse' && (
                  <ellipse
                    cx={el.x + el.width / 2}
                    cy={el.y + el.height / 2}
                    rx={Math.max(el.width / 2, 10)}
                    ry={Math.max(el.height / 2, 10)}
                    fill={fill}
                    stroke={isSelected ? '#007aff' : stroke}
                    strokeWidth={el.strokeWidth || 2}
                    strokeDasharray={strokeDash}
                  />
                )}

                {el.type === 'diamond' && (
                  <polygon
                    points={`${el.x + el.width / 2},${el.y} ${el.x + el.width},${el.y + el.height / 2} ${el.x + el.width / 2},${el.y + el.height} ${el.x},${el.y + el.height / 2}`}
                    fill={fill}
                    stroke={isSelected ? '#007aff' : stroke}
                    strokeWidth={el.strokeWidth || 2}
                    strokeDasharray={strokeDash}
                  />
                )}

                {el.type === 'sticky' && (
                  <rect
                    x={el.x}
                    y={el.y}
                    width={Math.max(el.width, 100)}
                    height={Math.max(el.height, 80)}
                    rx={12}
                    fill={fill}
                    stroke={isSelected ? '#007aff' : resolveStickyStroke(el.tone, isDark)}
                    strokeWidth={isSelected ? 2 : 1.25}
                  />
                )}

                {el.type === 'frame' && (
                  <>
                    <rect
                      x={el.x}
                      y={el.y}
                      width={Math.max(el.width, 200)}
                      height={Math.max(el.height, 140)}
                      rx={14}
                      fill={isDark ? 'rgba(255,255,255,0.03)' : 'rgba(15,23,42,0.03)'}
                      stroke={isSelected ? '#007aff' : isDark ? 'rgba(255,255,255,0.22)' : 'rgba(15,23,42,0.22)'}
                      strokeWidth={1.5}
                      strokeDasharray="6 4"
                    />
                    <text
                      x={el.x + 12}
                      y={el.y - 8}
                      fontSize={12}
                      fontWeight={600}
                      fill={isDark ? '#94a3b8' : '#475569'}
                    >
                      {el.title || 'Frame'}
                    </text>
                  </>
                )}

                {el.type === 'pen' && el.points && (
                  <path d={getCachedPenPath(el)} transform={`translate(${el.x}, ${el.y})`} fill={stroke} />
                )}

                {el.type === 'image' && el.sha256 && (
                  <>
                    <image
                      href={api.blobUrl(el.sha256)}
                      x={el.x}
                      y={el.y}
                      width={Math.max(el.width, 40)}
                      height={Math.max(el.height, 40)}
                      preserveAspectRatio="xMidYMid meet"
                    />
                    {isSelected && (
                      <rect
                        x={el.x}
                        y={el.y}
                        width={Math.max(el.width, 40)}
                        height={Math.max(el.height, 40)}
                        fill="none"
                        stroke="#007aff"
                        strokeWidth={2}
                      />
                    )}
                  </>
                )}

                {(el.type === 'arrow' || el.type === 'line') && (() => {
                  const s = el.startPoint || { x: el.x, y: el.y };
                  const t = el.endPoint || { x: el.x + el.width, y: el.y + el.height };
                  const sw = el.strokeWidth || 2;
                  const connStroke = isSelected ? '#007aff' : stroke;
                  const { d, mid, startDir, endDir } = buildConnectorPath(
                    s,
                    t,
                    el.routing || (el.type === 'arrow' ? 'curved' : 'straight'),
                    el.startBinding?.anchor,
                    el.endBinding?.anchor,
                  );
                  const showStartArrow = el.startArrowhead === 'arrow';
                  const showEndArrow = el.endArrowhead ? el.endArrowhead !== 'none' : el.type === 'arrow';
                  const labelW = el.label ? Math.max(44, Math.ceil(measureApproxTextWidth(el.label, 11)) + 18) : 48;
                  return (
                    <>
                      {/* Wider invisible hit path for effortless clicking */}
                      <path d={d} fill="none" stroke="transparent" strokeWidth={14} />
                      <path
                        d={d}
                        fill="none"
                        stroke={connStroke}
                        strokeWidth={sw}
                        strokeDasharray={strokeDash}
                        strokeLinecap="round"
                        strokeLinejoin="round"
                      />
                      {showStartArrow && (
                        <path
                          d={buildArrowheadPath(s, startDir, sw)}
                          fill="none"
                          stroke={connStroke}
                          strokeWidth={sw}
                          strokeLinecap="round"
                          strokeLinejoin="round"
                        />
                      )}
                      {showEndArrow && (
                        <path
                          d={buildArrowheadPath(t, endDir, sw)}
                          fill="none"
                          stroke={connStroke}
                          strokeWidth={sw}
                          strokeLinecap="round"
                          strokeLinejoin="round"
                        />
                      )}
                      {el.label && !isEditing && (
                        <g transform={`translate(${mid.x}, ${mid.y})`}>
                          <rect
                            x={-labelW / 2}
                            y={-11}
                            width={labelW}
                            height={22}
                            rx={11}
                            fill={isDark ? '#1a1d24' : '#ffffff'}
                            stroke={isDark ? 'rgba(255,255,255,0.16)' : 'rgba(15,23,42,0.14)'}
                          />
                          <text textAnchor="middle" dominantBaseline="central" fontSize={11} fill={textColor}>
                            {el.label}
                          </text>
                        </g>
                      )}
                      {isEditing && (
                        <foreignObject x={mid.x - 80} y={mid.y - 24} width={160} height={48}>
                          <div className="h-full w-full p-[10px]">
                            <input
                              autoFocus
                              value={el.label || ''}
                              onChange={(ev) =>
                                setScene((prev) => ({
                                  ...prev,
                                  elements: prev.elements.map((x) => (x.id === el.id ? { ...x, label: ev.target.value } : x)),
                                }))
                              }
                              onBlur={() => {
                                setEditingId(null);
                                scheduleSave(sceneRef.current);
                              }}
                              onKeyDown={(ev) => {
                                if (ev.key === 'Enter' || ev.key === 'Escape') {
                                  ev.preventDefault();
                                  ev.stopPropagation();
                                  setEditingId(null);
                                  scheduleSave(sceneRef.current);
                                }
                              }}
                              placeholder="Label…"
                              className="mote-field-pill h-full w-full px-2.5 text-center text-xs"
                            />
                          </div>
                        </foreignObject>
                      )}
                    </>
                  );
                })()}

                {/* Interactive NoteCard (Compact & Expanded Modes) */}
                {(el.type === 'noteCard' || el.type === 'notecard') && (() => {
                  const linkedNote = workspace?.notes.find((n) => n.id === el.noteId && !n.deleted_at);
                  const isExpanded = el.displayMode === 'expanded';
                  const w = Math.max(el.width || (isExpanded ? 340 : 240), 180);
                  const h = Math.max(el.height || (isExpanded ? 260 : 112), 84);
                  return (
                    <foreignObject x={el.x} y={el.y} width={w} height={h}>
                      <div
                        className={`flex h-full w-full flex-col overflow-hidden rounded-xl border bg-[var(--mote-surface-solid)] p-3 text-left shadow-md ${
                          isSelected ? 'border-[var(--mote-accent)] ring-2 ring-[var(--mote-accent)]/35' : 'border-[var(--mote-border-strong)]'
                        }`}
                      >
                        <div className="mb-1 flex items-center justify-between gap-1.5">
                          <div className="flex min-w-0 items-center gap-1.5 text-xs font-semibold">
                            <FileText className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />
                            <span className="truncate">{linkedNote?.title || el.title || 'Note'}</span>
                          </div>
                          <div className="flex shrink-0 items-center gap-0.5">
                            <button
                              type="button"
                              title={isExpanded ? 'Compact' : 'Expand'}
                              onPointerDown={(ev) => ev.stopPropagation()}
                              onClick={() =>
                                commitScene((prev) => ({
                                  ...prev,
                                  elements: syncBoundConnectors(
                                    prev.elements.map((x) =>
                                      x.id === el.id
                                        ? {
                                            ...x,
                                            displayMode: isExpanded ? 'compact' : 'expanded',
                                            width: isExpanded ? 240 : 340,
                                            height: isExpanded ? 116 : 260,
                                          }
                                        : x,
                                    ),
                                  ),
                                }))
                              }
                              className="rounded p-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                            >
                              {isExpanded ? <Minimize2 className="h-3 w-3" /> : <Maximize2 className="h-3 w-3" />}
                            </button>
                            {el.noteId && (
                              <button
                                type="button"
                                title="Open Note"
                                onPointerDown={(ev) => ev.stopPropagation()}
                                onClick={() => {
                                  if (inModal && onCloseModal) onCloseModal();
                                  navigate({ kind: 'note', noteId: el.noteId! });
                                }}
                                className="rounded p-0.5 text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                              >
                                <ExternalLink className="h-3 w-3" />
                              </button>
                            )}
                          </div>
                        </div>
                        <p className={`text-[11px] leading-relaxed text-[var(--mote-muted)] ${isExpanded ? 'flex-1 overflow-y-auto whitespace-pre-wrap' : 'line-clamp-3'}`}>
                          {linkedNote?.excerpt || el.excerpt || 'Empty note'}
                        </p>
                        {isExpanded && linkedNote?.tags && linkedNote.tags.length > 0 && (
                          <div className="mt-1.5 flex flex-wrap gap-1 border-t border-[var(--mote-border)] pt-1.5">
                            {linkedNote.tags.slice(0, 4).map((t) => (
                              <span key={t} className="rounded-full bg-[var(--mote-accent-soft)] px-1.5 py-0.2 text-[10px] text-[var(--mote-accent)]">
                                #{t}
                              </span>
                            ))}
                          </div>
                        )}
                      </div>
                    </foreignObject>
                  );
                })()}

                {/* Multi-line Wrapped SVG Text for Shapes / Stickies / Text */}
                {el.type !== 'pen' && el.type !== 'arrow' && el.type !== 'line' && el.type !== 'frame' && el.type !== 'image' && el.type !== 'noteCard' && el.type !== 'notecard' && (
                  isEditing ? (
                    <foreignObject
                      x={el.x + 6}
                      y={el.y + 6}
                      width={Math.max(el.width - 12, 120)}
                      height={Math.max(el.height - 12, 32)}
                    >
                      <div className="flex h-full w-full items-center justify-center p-0.5">
                        <textarea
                          autoFocus
                          value={el.text || ''}
                          onPointerDown={(ev) => ev.stopPropagation()}
                          onChange={(ev) =>
                            setScene((prev) => ({
                              ...prev,
                              elements: prev.elements.map((x) => (x.id === el.id ? { ...x, text: ev.target.value } : x)),
                            }))
                          }
                          onBlur={() => {
                            setEditingId(null);
                            scheduleSave(sceneRef.current);
                          }}
                          onKeyDown={(ev) => {
                            if (ev.key === 'Escape' || ((ev.metaKey || ev.ctrlKey) && ev.key === 'Enter')) {
                              ev.preventDefault();
                              ev.stopPropagation();
                              setEditingId(null);
                              scheduleSave(sceneRef.current);
                            }
                          }}
                          placeholder="Type…"
                          style={{ color: textColor, fontSize: el.fontSize || 14, fieldSizing: 'content' } as React.CSSProperties}
                          className="max-h-full w-full resize-none overflow-hidden bg-transparent text-center leading-snug outline-none"
                        />
                      </div>
                    </foreignObject>
                  ) : el.text ? (() => {
                    const fz = el.fontSize || 14;
                    const boxW = el.type === 'sticky' ? Math.max(el.width, 100) : Math.max(el.width, 80);
                    const boxH = el.type === 'sticky' ? Math.max(el.height, 80) : Math.max(el.height, 36);
                    const lines = wrapSvgText(el.text, Math.max(boxW, 90), fz);
                    const lineH = fz * 1.35;
                    const totalH = lines.length * lineH;
                    const startY = el.y + boxH / 2 - totalH / 2 + lineH * 0.72;
                    return (
                      <text
                        x={el.x + boxW / 2}
                        textAnchor="middle"
                        fontSize={fz}
                        fill={textColor}
                        className="pointer-events-none"
                      >
                        {lines.map((line, i) => (
                          <tspan key={i} x={el.x + boxW / 2} y={startY + i * lineH}>
                            {line || '\u00A0'}
                          </tspan>
                        ))}
                      </text>
                    );
                  })() : null
                )}

                {/* Frame Inline Title Edit */}
                {el.type === 'frame' && isEditing && (
                  <foreignObject x={el.x - 2} y={el.y - 36} width={200} height={44}>
                    <div className="h-full w-full p-[10px]">
                      <input
                        autoFocus
                        value={el.title || ''}
                        onPointerDown={(ev) => ev.stopPropagation()}
                        onChange={(ev) =>
                          setScene((prev) => ({
                            ...prev,
                            elements: prev.elements.map((x) => (x.id === el.id ? { ...x, title: ev.target.value } : x)),
                          }))
                        }
                        onBlur={() => {
                          setEditingId(null);
                          scheduleSave(sceneRef.current);
                        }}
                        onKeyDown={(ev) => {
                          if (ev.key === 'Enter' || ev.key === 'Escape') {
                            ev.preventDefault();
                            ev.stopPropagation();
                            setEditingId(null);
                            scheduleSave(sceneRef.current);
                          }
                        }}
                        className="mote-field-pill h-full w-full px-2.5 text-xs font-semibold"
                      />
                    </div>
                  </foreignObject>
                )}

                {/* Lock Indicator Badge */}
                {el.locked && isSelected && (
                  <foreignObject x={el.x + Math.max(el.width, 40) - 18} y={el.y - 10} width={20} height={20}>
                    <div className="flex h-5 w-5 items-center justify-center rounded-full bg-amber-500 text-white shadow">
                      <Lock className="h-3 w-3" />
                    </div>
                  </foreignObject>
                )}
              </g>
            );
          })}

          {/* Multi-Selection Union Bounding Box */}
          {selectedElements.length >= 2 && presentIdx === null && (() => {
            const sb = getSelectionBounds(scene.elements, selectedIds);
            if (!sb) return null;
            const z = Math.max(0.5, scene.viewport.zoom);
            const pad = 6 / z;
            return (
              <rect
                x={sb.x - pad}
                y={sb.y - pad}
                width={sb.width + pad * 2}
                height={sb.height + pad * 2}
                rx={6 / z}
                fill="rgba(0, 122, 255, 0.03)"
                stroke="#007aff"
                strokeWidth={1.25 / z}
                strokeDasharray="5 4"
                className="pointer-events-none"
              />
            );
          })()}

          {/* 8-Way Resize Handles + 4-Side Quick-Connect Ports for Single Selected Box Element */}
          {singleSelected && !singleSelected.locked && singleSelected.type !== 'arrow' && singleSelected.type !== 'line' && singleSelected.type !== 'pen' && presentIdx === null && (() => {
            const b = getElementBounds(singleSelected);
            const z = Math.max(0.5, scene.viewport.zoom);
            const hs = 8 / Math.max(0.4, scene.viewport.zoom);
            const portOffset = 15 / z;
            const portR = 4.8 / z;
            const showPorts = isConnectable(singleSelected) && !editingId;
            const ports: Array<{ side: AnchorSide; x: number; y: number }> = [
              { side: 'top', x: b.x + b.width / 2, y: b.y - portOffset },
              { side: 'right', x: b.x + b.width + portOffset, y: b.y + b.height / 2 },
              { side: 'bottom', x: b.x + b.width / 2, y: b.y + b.height + portOffset },
              { side: 'left', x: b.x - portOffset, y: b.y + b.height / 2 },
            ];
            return (
              <g>
                <rect
                  x={b.x}
                  y={b.y}
                  width={b.width}
                  height={b.height}
                  fill="none"
                  stroke="#007aff"
                  strokeWidth={1.25 / z}
                  strokeDasharray="4 3"
                  className="pointer-events-none"
                />
                {resizeHandlesFor(singleSelected).map(({ h, x, y, cursor }) => (
                  <rect
                    key={h}
                    x={x - hs / 2}
                    y={y - hs / 2}
                    width={hs}
                    height={hs}
                    rx={2 / z}
                    fill="#ffffff"
                    stroke="#007aff"
                    strokeWidth={1.5 / z}
                    style={{ cursor }}
                    onPointerDown={(ev) => {
                      ev.stopPropagation();
                      const pt = clientToWorld(ev.clientX, ev.clientY);
                      preDragSceneRef.current = sceneRef.current;
                      capturePointer(ev.pointerId);
                      dragRef.current = {
                        mode: 'resize',
                        pointerId: ev.pointerId,
                        startX: pt.x,
                        startY: pt.y,
                        origX: b.x,
                        origY: b.y,
                        targetId: singleSelected.id,
                        handle: h,
                        origBounds: b,
                      };
                    }}
                  />
                ))}
                {showPorts &&
                  ports.map(({ side, x, y }) => (
                    <g
                      key={side}
                      data-quick-connect={side}
                      className="cursor-crosshair"
                      onPointerDown={(ev) => {
                        ev.stopPropagation();
                        const startPt = getElementAnchorPoint(singleSelected, side);
                        const arrowId = `el_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`;
                        const newArrow: WhiteboardElement = {
                          id: arrowId,
                          type: 'arrow',
                          x: startPt.x,
                          y: startPt.y,
                          width: 1,
                          height: 1,
                          strokeColor: 'ink',
                          fillColor: 'transparent',
                          strokeWidth: 2,
                          strokeStyle: 'solid',
                          opacity: 1,
                          zIndex: sceneRef.current.elements.length,
                          startPoint: startPt,
                          endPoint: startPt,
                          startBinding: { elementId: singleSelected.id, anchor: side },
                          endBinding: null,
                          routing: 'curved',
                          endArrowhead: 'arrow',
                        };
                        preDragSceneRef.current = sceneRef.current;
                        setScene((prev) => ({ ...prev, elements: [...prev.elements, newArrow] }));
                        capturePointer(ev.pointerId);
                        dragRef.current = {
                          mode: 'quickConnect',
                          pointerId: ev.pointerId,
                          startX: startPt.x,
                          startY: startPt.y,
                          origX: startPt.x,
                          origY: startPt.y,
                          targetId: arrowId,
                          sourceElementId: singleSelected.id,
                          sourceAnchor: side,
                          quickConnectMoved: false,
                        };
                      }}
                    >
                      <title>Click to add connected node, or drag to connect</title>
                      <circle cx={x} cy={y} r={portR * 2.1} fill="transparent" />
                      <circle
                        cx={x}
                        cy={y}
                        r={portR}
                        fill={isDark ? '#1a2538' : '#eff6ff'}
                        stroke="#007aff"
                        strokeWidth={1.6 / z}
                      />
                    </g>
                  ))}
              </g>
            );
          })()}

          {/* Draggable Start/End Endpoint Handles for Selected Connector */}
          {singleSelected && !singleSelected.locked && (singleSelected.type === 'arrow' || singleSelected.type === 'line') && presentIdx === null && (() => {
            const s = singleSelected.startPoint || { x: singleSelected.x, y: singleSelected.y };
            const t = singleSelected.endPoint || { x: singleSelected.x + singleSelected.width, y: singleSelected.y + singleSelected.height };
            const r = 6 / Math.max(0.5, scene.viewport.zoom);
            return (
              <g>
                {([['start', s], ['end', t]] as const).map(([which, pt]) => (
                  <circle
                    key={which}
                    cx={pt.x}
                    cy={pt.y}
                    r={r}
                    fill="#ffffff"
                    stroke="#007aff"
                    strokeWidth={2 / Math.max(0.5, scene.viewport.zoom)}
                    className="cursor-pointer"
                    onPointerDown={(ev) => {
                      ev.stopPropagation();
                      const wpt = clientToWorld(ev.clientX, ev.clientY);
                      preDragSceneRef.current = sceneRef.current;
                      capturePointer(ev.pointerId);
                      dragRef.current = {
                        mode: 'endpoint',
                        pointerId: ev.pointerId,
                        startX: wpt.x,
                        startY: wpt.y,
                        origX: pt.x,
                        origY: pt.y,
                        targetId: singleSelected.id,
                        endpointWhich: which,
                      };
                    }}
                  />
                ))}
              </g>
            );
          })()}

          {/* Magnetic Anchor Hover Dot */}
          {hoverAnchor && (
            <circle
              cx={hoverAnchor.point.x}
              cy={hoverAnchor.point.y}
              r={7 / Math.max(0.5, scene.viewport.zoom)}
              fill="rgba(0,122,255,0.28)"
              stroke="#007aff"
              strokeWidth={2 / Math.max(0.5, scene.viewport.zoom)}
              className="pointer-events-none"
            />
          )}

          {/* Alignment Snap Guide Lines */}
          {snapGuides.map((g, i) =>
            g.axis === 'x' ? (
              <line
                key={i}
                x1={g.pos}
                y1={-10000}
                x2={g.pos}
                y2={10000}
                stroke="#007aff"
                strokeWidth={1 / Math.max(0.5, scene.viewport.zoom)}
                strokeDasharray="4 4"
                className="pointer-events-none"
              />
            ) : (
              <line
                key={i}
                x1={-10000}
                y1={g.pos}
                x2={10000}
                y2={g.pos}
                stroke="#007aff"
                strokeWidth={1 / Math.max(0.5, scene.viewport.zoom)}
                strokeDasharray="4 4"
                className="pointer-events-none"
              />
            ),
          )}

          {/* Marquee Multi-Selection Box */}
          {marquee && (
            <rect
              x={marquee.x}
              y={marquee.y}
              width={marquee.width}
              height={marquee.height}
              fill="rgba(0, 122, 255, 0.1)"
              stroke="#007aff"
              strokeWidth={1 / Math.max(0.5, scene.viewport.zoom)}
              strokeDasharray="4 3"
              className="pointer-events-none"
            />
          )}
        </g>
      </svg>

      {/* Right-Click Context Menu */}
      {contextMenu && (
        <CanvasContextMenu
          pos={contextMenu}
          hasSelection={selectedIds.size > 0}
          multiSelected={selectedIds.size >= 2}
          hasGroup={selectedElements.some((e) => Boolean(e.groupId))}
          allLocked={selectedElements.length > 0 && selectedElements.every((e) => Boolean(e.locked))}
          hasClipboard={clipboardRef.current.length > 0}
          onCopy={copySelected}
          onPaste={pasteClipboard}
          onDuplicate={duplicateSelected}
          onBringFront={bringToFront}
          onSendBack={sendToBack}
          onGroup={groupSelected}
          onUngroup={ungroupSelected}
          onToggleLock={toggleLockSelected}
          onAutoLayout={runAutoLayout}
          onDelete={deleteSelected}
          onClose={() => setContextMenu(null)}
        />
      )}

      {/* NoteCard Picker Modal */}
      {notePickerOpen && (
        <NoteCardPickerModal
          attachedNoteIds={attachedNoteIds}
          onAttachNotes={handleAttachNotes}
          onCreateAndAttach={async (newTitle) => {
            const created = await api.createNote({ title: newTitle });
            await handleAttachNotes([created.id]);
          }}
          onClose={() => setNotePickerOpen(false)}
        />
      )}

      {/* Import Mermaid Modal */}
      {mermaidModalOpen && (
        <ImportMermaidModal
          onImport={async (code, replace) => {
            await flushSaveNow();
            const updated = await api.whiteboardFromMermaid({
              whiteboard_ref: whiteboardId,
              code,
              replace,
            });
            const parsed = parseScene(updated.scene_json);
            setScene(parsed);
            sceneRef.current = parsed;
            dirtyRef.current = false;
            requestAnimationFrame(() => fitToCanvas(300));
            pushToast({ kind: 'success', message: replace ? 'Replaced canvas with Mermaid diagram' : 'Merged Mermaid diagram into canvas' });
          }}
          onClose={() => setMermaidModalOpen(false)}
        />
      )}
    </div>
  );
}

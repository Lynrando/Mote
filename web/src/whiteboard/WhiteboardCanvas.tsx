import {
  ArrowDownToLine,
  ArrowUpRight,
  ArrowUpToLine,
  ClipboardPaste,
  Copy,
  FilePlus2,
  FileText,
  Folder,
  Grid2x2,
  ImageOff,
  Maximize2,
  Minimize2,
  Minus,
  Plus,
  Trash2,
} from 'lucide-react';
import {
  forwardRef,
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
  type DragEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
} from 'react';
import { DRAG_MIME_FOLDER, DRAG_MIME_NOTE } from '../core/dragMime';
import type { NoteDetail, UploadedBlobResponse } from '../core/types';
import type { EditorContentChange } from '../editor';
import { NoteCardPickerModal } from './NoteCardPickerModal';
import { WhiteboardNoteCard } from './WhiteboardNoteCard';
import {
  WhiteboardPropertyBar,
  type DrawingStyleState,
} from './WhiteboardPropertyBar';
import { WhiteboardToolbar } from './WhiteboardToolbar';
import {
  clampZoom,
  computeAlignmentGuides,
  computeConnectorBounds,
  findNearestAnchor,
  fitViewportToScene,
  getArrowheadPoints,
  getConnectorPath,
  getElementAnchors,
  getElementBounds,
  getElementsInMarquee,
  getPenSvgPath,
  getSelectionBounds,
  hitTestElements,
  isBindableElement,
  normalizePenPoints,
  resizeElement,
  screenToCanvas,
  snapToGrid,
  syncBoundConnectors,
  translateElements,
  zoomAroundPoint,
  type AlignmentGuide,
  type AnchorHit,
  type ResizeHandle,
} from './geometry';
import {
  canRedo,
  canUndo,
  commitHistory,
  createHistory,
  pushHistory,
  redoHistory,
  replacePresent,
  undoHistory,
  type HistoryState,
} from './history';
import {
  NOTE_CARD_COMPACT_HEIGHT,
  NOTE_CARD_COMPACT_WIDTH,
  NOTE_CARD_EXPANDED_DEFAULT_HEIGHT,
  NOTE_CARD_EXPANDED_DEFAULT_WIDTH,
  NOTE_CARD_EXPANDED_MIN_HEIGHT,
  NOTE_CARD_EXPANDED_MIN_WIDTH,
  createEmptyScene,
  generateElementId,
  getStickyStyle,
  resolveFillColor,
  resolveStrokeColor,
  type ConnectorElement,
  type FrameElement,
  type ImageElement,
  type NoteCardDisplayMode,
  type NoteCardElement,
  type PenElement,
  type PenPoint,
  type Point,
  type RectBounds,
  type StickyElement,
  type TextElement,
  type ViewportState,
  type WhiteboardElement,
  type WhiteboardFolderInfo,
  type WhiteboardNoteItem,
  type WhiteboardScene,
  type WhiteboardTheme,
  type WhiteboardTool,
} from './types';

const MAX_FOLDER_DROP_NOTES = 12;

export interface WhiteboardCanvasHandle {
  undo: () => void;
  redo: () => void;
  fitToContent: () => void;
  resetZoom: () => void;
  openNotePicker: (canvasPoint?: Point) => void;
  getScene: () => WhiteboardScene;
  canUndo: boolean;
  canRedo: boolean;
}

export interface WhiteboardCanvasProps {
  whiteboardId: string;
  initialScene: WhiteboardScene;
  externalScene?: WhiteboardScene | null;
  externalVersion?: number;
  notes: WhiteboardNoteItem[];
  folders?: WhiteboardFolderInfo[];
  folderNotesMap?: Map<string, WhiteboardNoteItem[]>;
  attachedNoteIds?: string[];
  readOnly?: boolean;
  onSceneChange?: (scene: WhiteboardScene) => void;
  onHistoryChange?: (status: { canUndo: boolean; canRedo: boolean }) => void;
  onUploadBlob?: (file: File | Blob) => Promise<UploadedBlobResponse>;
  getBlobUrl?: (sha256: string, opts?: { thumb?: 'w400' | 'w800' }) => string;
  onOpenNote?: (noteId: string) => void | Promise<void>;
  fetchNoteDetail?: (noteId: string) => Promise<NoteDetail | null>;
  onUpdateNoteContent?: (noteId: string, change: EditorContentChange) => void;
  onCreateNoteForAttach?: (title?: string) => Promise<WhiteboardNoteItem | null>;
  onNotify?: (message: string, tone?: 'info' | 'success' | 'warning' | 'error') => void;
}

type InteractionState =
  | { kind: 'idle' }
  | { kind: 'pan'; startScreen: Point; startViewport: ViewportState }
  | { kind: 'marquee'; startCanvas: Point; currentCanvas: Point; additive: boolean; baseSelection: Set<string> }
  | {
      kind: 'drag';
      startCanvas: Point;
      baseElements: WhiteboardElement[];
      selectedIds: Set<string>;
      moved: boolean;
    }
  | {
      kind: 'resize';
      elementId: string;
      handle: ResizeHandle;
      startCanvas: Point;
      baseElements: WhiteboardElement[];
      baseElement: WhiteboardElement;
    }
  | {
      kind: 'create-box';
      tool: 'rect' | 'ellipse' | 'diamond' | 'sticky' | 'frame';
      elementId: string;
      startCanvas: Point;
      baseElements: WhiteboardElement[];
      moved: boolean;
    }
  | {
      kind: 'create-connector';
      elementId: string;
      startCanvas: Point;
      baseElements: WhiteboardElement[];
      moved: boolean;
    }
  | {
      kind: 'drag-connector-end';
      elementId: string;
      end: 'start' | 'end';
      baseElements: WhiteboardElement[];
    }
  | {
      kind: 'pen';
      elementId: string;
      absPoints: PenPoint[];
      baseElements: WhiteboardElement[];
    };

const RESIZE_HANDLES: Array<{ handle: ResizeHandle; xPct: number; yPct: number; cursor: string }> = [
  { handle: 'nw', xPct: 0, yPct: 0, cursor: 'nwse-resize' },
  { handle: 'n', xPct: 0.5, yPct: 0, cursor: 'ns-resize' },
  { handle: 'ne', xPct: 1, yPct: 0, cursor: 'nesw-resize' },
  { handle: 'e', xPct: 1, yPct: 0.5, cursor: 'ew-resize' },
  { handle: 'se', xPct: 1, yPct: 1, cursor: 'nwse-resize' },
  { handle: 's', xPct: 0.5, yPct: 1, cursor: 'ns-resize' },
  { handle: 'sw', xPct: 0, yPct: 1, cursor: 'nesw-resize' },
  { handle: 'w', xPct: 0, yPct: 0.5, cursor: 'ew-resize' },
];

function isEditableEventTarget(target: EventTarget | null): boolean {
  const el =
    target instanceof HTMLElement
      ? target
      : target instanceof Node
        ? target.parentElement
        : null;
  if (!el) return false;
  const tag = el.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (el.isContentEditable) return true;
  if (el.getAttribute('contenteditable') === 'true') return true;
  if (el.closest('[contenteditable="true"], [data-wb-overlay="notecard-editor"]')) {
    return true;
  }
  return false;
}

type ContextMenuState =
  | { kind: 'selection'; x: number; y: number }
  | { kind: 'canvas'; x: number; y: number; canvasPt: Point };

function readDocumentTheme(): WhiteboardTheme {
  if (typeof document === 'undefined') return 'light';
  return document.documentElement.classList.contains('dark') ? 'dark' : 'light';
}

export const WhiteboardCanvas = forwardRef<WhiteboardCanvasHandle, WhiteboardCanvasProps>(
  function WhiteboardCanvas(
    {
      whiteboardId,
      initialScene,
      externalScene,
      externalVersion = 0,
      notes,
      folders,
      folderNotesMap,
      attachedNoteIds,
      readOnly = false,
      onSceneChange,
      onHistoryChange,
      onUploadBlob,
      getBlobUrl,
      onOpenNote,
      fetchNoteDetail,
      onUpdateNoteContent,
      onCreateNoteForAttach,
      onNotify,
    },
    ref,
  ) {
    const containerRef = useRef<HTMLDivElement>(null);
    const fileInputRef = useRef<HTMLInputElement>(null);

    const [theme, setTheme] = useState<WhiteboardTheme>(() => readDocumentTheme());
    useEffect(() => {
      if (typeof document === 'undefined' || typeof MutationObserver === 'undefined') return;
      const update = () => setTheme(readDocumentTheme());
      update();
      const obs = new MutationObserver(update);
      obs.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
      return () => obs.disconnect();
    }, []);

    // Elements history stack (up to 100 steps) & viewport state
    const [history, setHistory] = useState<HistoryState<WhiteboardElement[]>>(() =>
      createHistory(initialScene.elements),
    );
    const [viewport, setViewport] = useState<ViewportState>(() => initialScene.viewport);
    const [activeTool, setActiveTool] = useState<WhiteboardTool>('select');
    const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
    const [snapEnabled, setSnapEnabled] = useState(false);
    const [spaceHeld, setSpaceHeld] = useState(false);

    // Inline editing & popovers
    const [editingId, setEditingId] = useState<string | null>(null);
    const [editingDraft, setEditingDraft] = useState('');
    const [notePickerOpen, setNotePickerOpen] = useState(false);
    const [pendingInsertPoint, setPendingInsertPoint] = useState<Point | null>(null);
    const [contextMenu, setContextMenu] = useState<ContextMenuState | null>(null);
    const [dragOverlay, setDragOverlay] = useState<{ kind: 'note' | 'folder' | 'image' } | null>(null);
    const [isInteracting, setIsInteracting] = useState(false);
    const [localNoteExcerpts, setLocalNoteExcerpts] = useState<Record<string, string>>({});
    const compactSizeMemoryRef = useRef<Map<string, { width: number; height: number }>>(new Map());

    // Live interaction guides
    const [marqueeRect, setMarqueeRect] = useState<RectBounds | null>(null);
    const [guides, setGuides] = useState<AlignmentGuide[]>([]);
    const [snapAnchor, setSnapAnchor] = useState<AnchorHit | null>(null);
    const [clipboard, setClipboard] = useState<WhiteboardElement[]>([]);

    // Drawing style defaults
    const [styleState, setStyleState] = useState<DrawingStyleState>({
      strokeColor: 'ink',
      fillColor: 'paper',
      strokeWidth: 2,
      strokeStyle: 'solid',
      opacity: 1,
      fontSize: 15,
      stickyTone: 'sun',
      routing: 'curved',
      endArrowhead: 'arrow',
    });

    const interactionRef = useRef<InteractionState>({ kind: 'idle' });
    const historyRef = useRef(history);
    historyRef.current = history;
    const viewportRef = useRef(viewport);
    viewportRef.current = viewport;
    const selectedIdsRef = useRef(selectedIds);
    selectedIdsRef.current = selectedIds;
    const onSceneChangeRef = useRef(onSceneChange);
    onSceneChangeRef.current = onSceneChange;

    const elements = history.present;
    const elementsById = useMemo(() => {
      const m = new Map<string, WhiteboardElement>();
      for (const el of elements) m.set(el.id, el);
      return m;
    }, [elements]);

    const notesById = useMemo(() => {
      const m = new Map<string, WhiteboardNoteItem>();
      for (const n of notes) m.set(n.id, n);
      return m;
    }, [notes]);

    const foldersById = useMemo(() => {
      const m = new Map<string, WhiteboardFolderInfo>();
      for (const f of folders ?? []) m.set(f.id, f);
      return m;
    }, [folders]);

    const attachedNoteIdSet = useMemo(() => {
      const s = new Set<string>(attachedNoteIds ?? []);
      for (const el of elements) {
        if (el.type === 'noteCard' && el.noteId) {
          s.add(el.noteId);
        }
      }
      return s;
    }, [elements, attachedNoteIds]);

    const selectedElements = useMemo(
      () => elements.filter((el) => selectedIds.has(el.id)),
      [elements, selectedIds],
    );

    const buildSceneSnapshot = useCallback(
      (els: WhiteboardElement[] = historyRef.current.present, vp: ViewportState = viewportRef.current): WhiteboardScene => ({
        version: 1,
        viewport: vp,
        elements: els,
      }),
      [],
    );

    const notifySceneChange = useCallback(
      (els: WhiteboardElement[], vp: ViewportState = viewportRef.current) => {
        onSceneChangeRef.current?.({
          version: 1,
          viewport: vp,
          elements: els,
        });
      },
      [],
    );

    // Reset canvas state when switching to a different whiteboard
    const prevWhiteboardIdRef = useRef(whiteboardId);
    const lastExternalVersionRef = useRef(externalVersion);
    useEffect(() => {
      if (prevWhiteboardIdRef.current !== whiteboardId) {
        prevWhiteboardIdRef.current = whiteboardId;
        lastExternalVersionRef.current = externalVersion;
        const fresh = initialScene ?? createEmptyScene();
        setHistory(createHistory(fresh.elements));
        setViewport(fresh.viewport);
        setSelectedIds(new Set());
        setEditingId(null);
        setContextMenu(null);
        setDragOverlay(null);
        setLocalNoteExcerpts({});
        compactSizeMemoryRef.current.clear();
        setActiveTool('select');
        interactionRef.current = { kind: 'idle' };
      }
    }, [whiteboardId, initialScene, externalVersion]);

    // Apply external SSE scene update cleanly without disrupting active pointer drag
    useEffect(() => {
      if (externalVersion === lastExternalVersionRef.current) return;
      lastExternalVersionRef.current = externalVersion;
      if (!externalScene || interactionRef.current.kind !== 'idle' || editingId) return;
      setHistory(createHistory(externalScene.elements));
      setViewport(externalScene.viewport);
    }, [externalScene, externalVersion, editingId]);

    // Notify parent of undo/redo availability
    const undoAvailable = canUndo(history);
    const redoAvailable = canRedo(history);
    useEffect(() => {
      onHistoryChange?.({ canUndo: undoAvailable, canRedo: redoAvailable });
    }, [undoAvailable, redoAvailable, onHistoryChange]);

    const commitElements = useCallback(
      (nextElements: WhiteboardElement[]) => {
        const synced = syncBoundConnectors(nextElements);
        setHistory((prev) => pushHistory(prev, synced));
        notifySceneChange(synced);
      },
      [notifySceneChange],
    );

    const handleUndo = useCallback(() => {
      if (readOnly) return;
      setEditingId(null);
      setHistory((prev) => {
        if (!canUndo(prev)) return prev;
        const next = undoHistory(prev);
        notifySceneChange(next.present);
        return next;
      });
    }, [readOnly, notifySceneChange]);

    const handleRedo = useCallback(() => {
      if (readOnly) return;
      setEditingId(null);
      setHistory((prev) => {
        if (!canRedo(prev)) return prev;
        const next = redoHistory(prev);
        notifySceneChange(next.present);
        return next;
      });
    }, [readOnly, notifySceneChange]);

    const handleFitToContent = useCallback(() => {
      const el = containerRef.current;
      const w = el?.clientWidth || 960;
      const h = el?.clientHeight || 640;
      const nextVp = fitViewportToScene(historyRef.current.present, w, h, 80);
      setViewport(nextVp);
      notifySceneChange(historyRef.current.present, nextVp);
    }, [notifySceneChange]);

    const handleResetZoom = useCallback(() => {
      const el = containerRef.current;
      const rect = el?.getBoundingClientRect() ?? { left: 0, top: 0, width: 960, height: 640 };
      const center = { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
      const nextVp = zoomAroundPoint(viewportRef.current, 1, center, rect);
      setViewport(nextVp);
      notifySceneChange(historyRef.current.present, nextVp);
    }, [notifySceneChange]);

    const handleZoomBy = useCallback(
      (factor: number) => {
        const el = containerRef.current;
        const rect = el?.getBoundingClientRect() ?? { left: 0, top: 0, width: 960, height: 640 };
        const center = { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
        const nextVp = zoomAroundPoint(
          viewportRef.current,
          clampZoom(viewportRef.current.zoom * factor),
          center,
          rect,
        );
        setViewport(nextVp);
        notifySceneChange(historyRef.current.present, nextVp);
      },
      [notifySceneChange],
    );

    const openNotePicker = useCallback(
      (canvasPoint?: Point) => {
        if (readOnly) return;
        setContextMenu(null);
        setPendingInsertPoint(canvasPoint ?? null);
        setNotePickerOpen(true);
      },
      [readOnly],
    );

    useImperativeHandle(
      ref,
      () => ({
        undo: handleUndo,
        redo: handleRedo,
        fitToContent: handleFitToContent,
        resetZoom: handleResetZoom,
        openNotePicker,
        getScene: () => buildSceneSnapshot(),
        canUndo: undoAvailable,
        canRedo: redoAvailable,
      }),
      [
        handleUndo,
        handleRedo,
        handleFitToContent,
        handleResetZoom,
        openNotePicker,
        buildSceneSnapshot,
        undoAvailable,
        redoAvailable,
      ],
    );

    const getViewportCenterCanvas = useCallback((): Point => {
      const rect = containerRef.current?.getBoundingClientRect() ?? {
        left: 0,
        top: 0,
        width: 960,
        height: 640,
      };
      return screenToCanvas(
        { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 },
        viewportRef.current,
        rect,
      );
    }, []);

    // Commit inline text edit
    const commitInlineEdit = useCallback(
      (overrideDraft?: string) => {
        if (!editingId) return;
        const targetId = editingId;
        const value = overrideDraft !== undefined ? overrideDraft : editingDraft;
        setEditingId(null);

        const curr = historyRef.current.present;
        const target = curr.find((e) => e.id === targetId);
        if (!target) return;

        // Remove blank free text created on click if left empty
        if (target.type === 'text' && !value.trim()) {
          commitElements(curr.filter((e) => e.id !== targetId));
          setSelectedIds(new Set());
          return;
        }

        const next = curr.map((el) => {
          if (el.id !== targetId) return el;
          if (el.type === 'frame') return { ...el, title: value.trim() || '画框' };
          if (el.type === 'arrow' || el.type === 'line') return { ...el, label: value };
          if (
            el.type === 'rect' ||
            el.type === 'ellipse' ||
            el.type === 'diamond' ||
            el.type === 'sticky' ||
            el.type === 'text'
          ) {
            return { ...el, text: value };
          }
          return el;
        });

        commitElements(next);
      },
      [editingId, editingDraft, commitElements],
    );

    const startInlineEdit = useCallback((el: WhiteboardElement) => {
      if (readOnly) return;
      if (el.type === 'frame') {
        setEditingId(el.id);
        setEditingDraft(el.title);
      } else if (el.type === 'arrow' || el.type === 'line') {
        setEditingId(el.id);
        setEditingDraft(el.label ?? '');
      } else if (
        el.type === 'rect' ||
        el.type === 'ellipse' ||
        el.type === 'diamond' ||
        el.type === 'sticky' ||
        el.type === 'text'
      ) {
        setEditingId(el.id);
        setEditingDraft(el.text ?? '');
      }
    }, [readOnly]);

    // Upload image file to CAS (/api/v1/blobs) and drop on canvas
    const uploadAndInsertImage = useCallback(
      async (file: File | Blob, canvasPos?: Point) => {
        if (readOnly) return;
        if (!onUploadBlob) {
          onNotify?.('当前环境暂不支持上传图片', 'warning');
          return;
        }
        try {
          const uploaded = await onUploadBlob(file);
          const rawW = uploaded.width && uploaded.width > 0 ? uploaded.width : 360;
          const rawH = uploaded.height && uploaded.height > 0 ? uploaded.height : 240;
          const scale = Math.min(1, 420 / Math.max(rawW, 1), 360 / Math.max(rawH, 1));
          const width = Math.max(120, Math.round(rawW * scale));
          const height = Math.max(90, Math.round(rawH * scale));
          const center = canvasPos ?? getViewportCenterCanvas();
          const newImg: ImageElement = {
            id: generateElementId('img'),
            type: 'image',
            x: Math.round(center.x - width / 2),
            y: Math.round(center.y - height / 2),
            width,
            height,
            strokeColor: 'ink',
            fillColor: 'transparent',
            strokeWidth: 1,
            strokeStyle: 'solid',
            opacity: 1,
            sha256: uploaded.sha256,
            alt: file instanceof File ? file.name : '图片',
            naturalWidth: rawW,
            naturalHeight: rawH,
          };
          commitElements([...historyRef.current.present, newImg]);
          setSelectedIds(new Set([newImg.id]));
          setActiveTool('select');
          onNotify?.('已插入图片', 'success');
        } catch (err) {
          onNotify?.(
            err instanceof Error ? `图片上传失败：${err.message}` : '图片上传失败',
            'error',
          );
        }
      },
      [readOnly, onUploadBlob, getViewportCenterCanvas, commitElements, onNotify],
    );

    const buildNoteCardElement = useCallback(
      (
        note: WhiteboardNoteItem,
        pos: Point,
        opts?: { displayMode?: NoteCardDisplayMode; centered?: boolean },
      ): NoteCardElement => {
        const displayMode: NoteCardDisplayMode = opts?.displayMode ?? 'compact';
        const width =
          displayMode === 'expanded' ? NOTE_CARD_EXPANDED_DEFAULT_WIDTH : NOTE_CARD_COMPACT_WIDTH;
        const height =
          displayMode === 'expanded'
            ? NOTE_CARD_EXPANDED_DEFAULT_HEIGHT
            : NOTE_CARD_COMPACT_HEIGHT;
        const centered = opts?.centered ?? true;
        const rawX = centered ? pos.x - width / 2 : pos.x;
        const rawY = centered ? pos.y - height / 2 : pos.y;
        return {
          id: generateElementId('note'),
          type: 'noteCard',
          x: Math.round(snapToGrid(rawX, snapEnabled)),
          y: Math.round(snapToGrid(rawY, snapEnabled)),
          width,
          height,
          strokeColor: 'ink',
          fillColor: 'paper',
          strokeWidth: 1,
          strokeStyle: 'solid',
          opacity: 1,
          noteId: note.id,
          title: note.title || '无标题',
          folderPath: note.folderPath,
          excerpt: note.excerpt,
          displayMode,
        };
      },
      [snapEnabled],
    );

    const resolveNonOverlappingCenter = useCallback(
      (baseCenter: Point, width: number, height: number, existing: WhiteboardElement[]): Point => {
        const cards = existing.filter((el) => el.type === 'noteCard');
        if (cards.length === 0) return baseCenter;
        const findBlocker = (cx: number, cy: number) => {
          const left = cx - width / 2;
          const top = cy - height / 2;
          const right = left + width;
          const bottom = top + height;
          return cards.find(
            (c) =>
              left < c.x + c.width - 12 &&
              right > c.x + 12 &&
              top < c.y + c.height - 12 &&
              bottom > c.y + 12,
          );
        };
        const initialBlocker = findBlocker(baseCenter.x, baseCenter.y);
        if (!initialBlocker) {
          return baseCenter;
        }
        // Place cleanly adjacent to the blocking card's actual bounds (handles wider expanded cards!)
        const gap = 24;
        const adjacentCandidates: Point[] = [
          {
            x: initialBlocker.x + initialBlocker.width + gap + width / 2,
            y: baseCenter.y,
          },
          {
            x: baseCenter.x,
            y: initialBlocker.y + initialBlocker.height + gap + height / 2,
          },
          {
            x: initialBlocker.x - gap - width / 2,
            y: baseCenter.y,
          },
          {
            x: baseCenter.x,
            y: initialBlocker.y - gap - height / 2,
          },
        ];
        for (const pt of adjacentCandidates) {
          if (!findBlocker(pt.x, pt.y)) return pt;
        }
        // Fallback: steady diagonal cascade (+36, +36) avoiding exact stacking
        for (let step = 1; step <= 16; step += 1) {
          const cx = baseCenter.x + step * 36;
          const cy = baseCenter.y + step * 36;
          if (!findBlocker(cx, cy)) return { x: cx, y: cy };
        }
        for (let step = 1; step <= 16; step += 1) {
          const cx = baseCenter.x + step * 36;
          const cy = baseCenter.y + step * 36;
          const tooClose = cards.some(
            (c) =>
              Math.abs(c.x - (cx - width / 2)) < 24 &&
              Math.abs(c.y - (cy - height / 2)) < 24,
          );
          if (!tooClose) return { x: cx, y: cy };
        }
        return { x: baseCenter.x + 36, y: baseCenter.y + 36 };
      },
      [],
    );

    // Insert single Mote NoteCard element onto canvas
    const insertNoteCard = useCallback(
      (
        note: WhiteboardNoteItem,
        opts?: { point?: Point; displayMode?: NoteCardDisplayMode },
      ) => {
        const displayMode: NoteCardDisplayMode = opts?.displayMode ?? 'compact';
        const width =
          displayMode === 'expanded' ? NOTE_CARD_EXPANDED_DEFAULT_WIDTH : NOTE_CARD_COMPACT_WIDTH;
        const height =
          displayMode === 'expanded'
            ? NOTE_CARD_EXPANDED_DEFAULT_HEIGHT
            : NOTE_CARD_COMPACT_HEIGHT;
        const explicitPoint = opts?.point ?? pendingInsertPoint;
        const center = explicitPoint
          ? explicitPoint
          : resolveNonOverlappingCenter(
              getViewportCenterCanvas(),
              width,
              height,
              historyRef.current.present,
            );
        const card = buildNoteCardElement(note, center, {
          displayMode,
          centered: true,
        });
        commitElements([...historyRef.current.present, card]);
        setSelectedIds(new Set([card.id]));
        setPendingInsertPoint(null);
        setNotePickerOpen(false);
        setActiveTool('select');
      },
      [
        pendingInsertPoint,
        getViewportCenterCanvas,
        resolveNonOverlappingCenter,
        buildNoteCardElement,
        commitElements,
      ],
    );

    // Insert multiple Mote NoteCards arranged in a clean non-overlapping grid
    const insertMultipleNoteCards = useCallback(
      (pickedNotes: WhiteboardNoteItem[], centerPoint?: Point) => {
        if (pickedNotes.length === 0) return;
        if (pickedNotes.length === 1) {
          insertNoteCard(pickedNotes[0]!, { point: centerPoint });
          return;
        }
        const center = centerPoint ?? pendingInsertPoint ?? getViewportCenterCanvas();
        const cols = Math.min(3, pickedNotes.length);
        const rows = Math.ceil(pickedNotes.length / cols);
        const cardW = NOTE_CARD_COMPACT_WIDTH;
        const cardH = NOTE_CARD_COMPACT_HEIGHT;
        const gapX = 24;
        const gapY = 20;
        const totalW = cols * cardW + (cols - 1) * gapX;
        const totalH = rows * cardH + (rows - 1) * gapY;
        const startX = center.x - totalW / 2;
        const startY = center.y - totalH / 2;

        const cards = pickedNotes.map((note, idx) => {
          const col = idx % cols;
          const row = Math.floor(idx / cols);
          return buildNoteCardElement(
            note,
            {
              x: startX + col * (cardW + gapX),
              y: startY + row * (cardH + gapY),
            },
            { displayMode: 'compact', centered: false },
          );
        });

        commitElements([...historyRef.current.present, ...cards]);
        setSelectedIds(new Set(cards.map((c) => c.id)));
        setPendingInsertPoint(null);
        setNotePickerOpen(false);
        setActiveTool('select');
        onNotify?.(`已附加 ${cards.length} 篇笔记到白板`, 'success');
      },
      [
        pendingInsertPoint,
        getViewportCenterCanvas,
        insertNoteCard,
        buildNoteCardElement,
        commitElements,
        onNotify,
      ],
    );

    // Drop an entire folder onto canvas: creates a named Frame + 2-column grid of active notes (max 12)
    const insertFolderWithNotes = useCallback(
      (folderId: string, dropPoint: Point) => {
        const folderInfo = foldersById.get(folderId);
        const folderName = folderInfo?.name?.trim() || '目录';
        const allFolderNotes =
          folderNotesMap?.get(folderId) ??
          notes.filter((n) => n.folderId === folderId);

        if (allFolderNotes.length === 0) {
          onNotify?.(`目录「${folderName}」内暂无可附加的笔记`, 'info');
          return;
        }

        const truncated = allFolderNotes.length > MAX_FOLDER_DROP_NOTES;
        const picked = allFolderNotes.slice(0, MAX_FOLDER_DROP_NOTES);
        const cols = picked.length === 1 ? 1 : 2;
        const rows = Math.ceil(picked.length / cols);
        const cardW = NOTE_CARD_COMPACT_WIDTH;
        const cardH = NOTE_CARD_COMPACT_HEIGHT;
        const gapX = 24;
        const gapY = 20;
        const padX = 28;
        const padTop = 28;
        const padBottom = 28;

        const frameW = padX * 2 + cols * cardW + (cols - 1) * gapX;
        const frameH = padTop + padBottom + rows * cardH + (rows - 1) * gapY;
        const frameX = Math.round(snapToGrid(dropPoint.x - frameW / 2, snapEnabled));
        const frameY = Math.round(snapToGrid(dropPoint.y - frameH / 2, snapEnabled));

        const frameEl: FrameElement = {
          id: generateElementId('frame'),
          type: 'frame',
          x: frameX,
          y: frameY,
          width: frameW,
          height: frameH,
          strokeColor: 'ink',
          fillColor: 'transparent',
          strokeWidth: 1.5,
          strokeStyle: 'solid',
          opacity: 1,
          title: folderName,
        };

        const cardEls = picked.map((note, idx) => {
          const col = idx % cols;
          const row = Math.floor(idx / cols);
          return buildNoteCardElement(
            note,
            {
              x: frameX + padX + col * (cardW + gapX),
              y: frameY + padTop + row * (cardH + gapY),
            },
            { displayMode: 'compact', centered: false },
          );
        });

        commitElements([...historyRef.current.present, frameEl, ...cardEls]);
        setSelectedIds(new Set([frameEl.id]));
        setActiveTool('select');

        if (truncated) {
          onNotify?.(
            `目录「${folderName}」共 ${allFolderNotes.length} 篇笔记，已铺开前 ${MAX_FOLDER_DROP_NOTES} 篇`,
            'info',
          );
        } else {
          onNotify?.(`已将目录「${folderName}」的 ${picked.length} 篇笔记附加到画布`, 'success');
        }
      },
      [
        foldersById,
        folderNotesMap,
        notes,
        snapEnabled,
        buildNoteCardElement,
        commitElements,
        onNotify,
      ],
    );

    // Create a brand new Mote note and immediately attach it in expanded live mode
    const handleCreateAndAttachNote = useCallback(
      async (rawTitle?: string, targetPoint?: Point): Promise<WhiteboardNoteItem | null> => {
        if (readOnly || !onCreateNoteForAttach) return null;
        setContextMenu(null);
        const created = await onCreateNoteForAttach(rawTitle);
        if (!created) return null;
        insertNoteCard(created, {
          point: targetPoint,
          displayMode: 'expanded',
        });
        onNotify?.(`已新建并附加笔记「${created.title || '无标题'}」`, 'success');
        return created;
      },
      [
        readOnly,
        onCreateNoteForAttach,
        insertNoteCard,
        onNotify,
      ],
    );

    // Pan viewport to an already-attached NoteCard and select it
    const handleFocusAttachedNote = useCallback((noteId: string) => {
      const target = historyRef.current.present.find(
        (el) => el.type === 'noteCard' && el.noteId === noteId,
      );
      if (!target) return;
      const el = containerRef.current;
      const w = el?.clientWidth || 960;
      const h = el?.clientHeight || 640;
      const zoom = viewportRef.current.zoom;
      const cx = target.x + target.width / 2;
      const cy = target.y + target.height / 2;
      setViewport({
        x: w / 2 - cx * zoom,
        y: h / 2 - cy * zoom,
        zoom,
      });
      setSelectedIds(new Set([target.id]));
      setNotePickerOpen(false);
      setPendingInsertPoint(null);
    }, []);

    // Switch NoteCard(s) between compact & expanded modes with size memory and arrow sync
    const applyNoteCardDisplayMode = useCallback(
      (targetIds: Set<string>, forcedMode?: NoteCardDisplayMode) => {
        if (readOnly || targetIds.size === 0) return;
        let changed = false;
        const next = historyRef.current.present.map((el) => {
          if (el.type !== 'noteCard' || !targetIds.has(el.id)) return el;
          const currMode: NoteCardDisplayMode =
            el.displayMode === 'expanded' ? 'expanded' : 'compact';
          const nextMode: NoteCardDisplayMode =
            forcedMode ?? (currMode === 'expanded' ? 'compact' : 'expanded');
          if (nextMode === currMode) return el;
          changed = true;

          if (nextMode === 'expanded') {
            compactSizeMemoryRef.current.set(el.id, {
              width: el.width,
              height: el.height,
            });
            const width =
              el.width < NOTE_CARD_EXPANDED_MIN_WIDTH
                ? NOTE_CARD_EXPANDED_DEFAULT_WIDTH
                : el.width;
            const height =
              el.height < NOTE_CARD_EXPANDED_MIN_HEIGHT
                ? NOTE_CARD_EXPANDED_DEFAULT_HEIGHT
                : el.height;
            return {
              ...el,
              displayMode: 'expanded' as const,
              width,
              height,
            };
          }

          const remembered = compactSizeMemoryRef.current.get(el.id);
          return {
            ...el,
            displayMode: 'compact' as const,
            width: remembered?.width ?? NOTE_CARD_COMPACT_WIDTH,
            height: remembered?.height ?? NOTE_CARD_COMPACT_HEIGHT,
          };
        });

        if (changed) {
          commitElements(next);
        }
      },
      [readOnly, commitElements],
    );

    const handleToggleNoteCardMode = useCallback(
      (elementId: string) => {
        applyNoteCardDisplayMode(new Set([elementId]));
      },
      [applyNoteCardDisplayMode],
    );

    const handleSetSelectedNoteCardMode = useCallback(
      (mode: NoteCardDisplayMode) => {
        applyNoteCardDisplayMode(selectedIdsRef.current, mode);
      },
      [applyNoteCardDisplayMode],
    );

    const handleLocalNoteExcerptUpdate = useCallback((noteId: string, excerpt: string) => {
      setLocalNoteExcerpts((prev) =>
        prev[noteId] === excerpt ? prev : { ...prev, [noteId]: excerpt },
      );
    }, []);

    const handleFocusSelectNoteCard = useCallback((elementId: string) => {
      setContextMenu(null);
      setSelectedIds((prev) =>
        prev.size === 1 && prev.has(elementId) ? prev : new Set([elementId]),
      );
    }, []);

    const handleSelectTool = useCallback(
      (tool: WhiteboardTool) => {
        if (readOnly && tool !== 'select' && tool !== 'hand') return;
        setContextMenu(null);
        if (editingId) commitInlineEdit();
        if (tool === 'image') {
          setPendingInsertPoint(null);
          fileInputRef.current?.click();
          return;
        }
        if (tool === 'noteCard') {
          setPendingInsertPoint(null);
          setNotePickerOpen(true);
          return;
        }
        setActiveTool(tool);
      },
      [readOnly, editingId, commitInlineEdit],
    );

    // Style updates from property bar
    const handleUpdateStyle = useCallback(
      (patch: Partial<DrawingStyleState>) => {
        setStyleState((prev) => ({ ...prev, ...patch }));
        if (selectedIdsRef.current.size === 0 || readOnly) return;

        const next = historyRef.current.present.map((el) => {
          if (!selectedIdsRef.current.has(el.id)) return el;
          const updated = { ...el };
          if (patch.strokeColor !== undefined) updated.strokeColor = patch.strokeColor;
          if (patch.fillColor !== undefined) updated.fillColor = patch.fillColor;
          if (patch.strokeWidth !== undefined) updated.strokeWidth = patch.strokeWidth;
          if (patch.strokeStyle !== undefined) updated.strokeStyle = patch.strokeStyle;
          if (patch.opacity !== undefined) updated.opacity = patch.opacity;
          if (patch.fontSize !== undefined) updated.fontSize = patch.fontSize;
          if (patch.stickyTone !== undefined && updated.type === 'sticky') {
            (updated as StickyElement).tone = patch.stickyTone;
          }
          if (updated.type === 'arrow' || updated.type === 'line') {
            const conn = updated as ConnectorElement;
            if (patch.routing !== undefined) conn.routing = patch.routing;
            if (patch.endArrowhead !== undefined) {
              conn.endArrowhead = patch.endArrowhead;
              conn.type = patch.endArrowhead === 'arrow' ? 'arrow' : 'line';
            }
          }
          return updated;
        });

        commitElements(next);
      },
      [readOnly, commitElements],
    );

    const handleDeleteSelected = useCallback(() => {
      if (readOnly || selectedIdsRef.current.size === 0) return;
      const ids = selectedIdsRef.current;
      const next = historyRef.current.present.filter((el) => !ids.has(el.id));
      commitElements(next);
      setSelectedIds(new Set());
      setContextMenu(null);
    }, [readOnly, commitElements]);

    const cloneElementsWithOffset = useCallback(
      (source: WhiteboardElement[], offset = 24): WhiteboardElement[] => {
        const idMap = new Map<string, string>();
        for (const el of source) {
          idMap.set(el.id, generateElementId(el.type));
        }
        return source.map((el) => {
          const newId = idMap.get(el.id)!;
          if (el.type === 'arrow' || el.type === 'line') {
            const startPoint = { x: el.startPoint.x + offset, y: el.startPoint.y + offset };
            const endPoint = { x: el.endPoint.x + offset, y: el.endPoint.y + offset };
            const startBinding =
              el.startBinding && idMap.has(el.startBinding.elementId)
                ? { ...el.startBinding, elementId: idMap.get(el.startBinding.elementId)! }
                : null;
            const endBinding =
              el.endBinding && idMap.has(el.endBinding.elementId)
                ? { ...el.endBinding, elementId: idMap.get(el.endBinding.elementId)! }
                : null;
            return {
              ...el,
              ...computeConnectorBounds(startPoint, endPoint),
              id: newId,
              startPoint,
              endPoint,
              startBinding,
              endBinding,
            };
          }
          if (el.type === 'pen') {
            return {
              ...el,
              id: newId,
              x: el.x + offset,
              y: el.y + offset,
              points: el.points.map((p) => [...p] as PenPoint),
            };
          }
          return {
            ...el,
            id: newId,
            x: el.x + offset,
            y: el.y + offset,
          };
        });
      },
      [],
    );

    const handleDuplicateSelected = useCallback(() => {
      if (readOnly || selectedIdsRef.current.size === 0) return;
      const picked = historyRef.current.present.filter((el) => selectedIdsRef.current.has(el.id));
      if (picked.length === 0) return;
      const copies = cloneElementsWithOffset(picked, 24);
      commitElements([...historyRef.current.present, ...copies]);
      setSelectedIds(new Set(copies.map((c) => c.id)));
      setContextMenu(null);
    }, [readOnly, cloneElementsWithOffset, commitElements]);

    const handleBringToFront = useCallback(() => {
      if (readOnly || selectedIdsRef.current.size === 0) return;
      const ids = selectedIdsRef.current;
      const curr = historyRef.current.present;
      const rest = curr.filter((el) => !ids.has(el.id));
      const sel = curr.filter((el) => ids.has(el.id));
      commitElements([...rest, ...sel]);
      setContextMenu(null);
    }, [readOnly, commitElements]);

    const handleSendToBack = useCallback(() => {
      if (readOnly || selectedIdsRef.current.size === 0) return;
      const ids = selectedIdsRef.current;
      const curr = historyRef.current.present;
      const sel = curr.filter((el) => ids.has(el.id));
      const rest = curr.filter((el) => !ids.has(el.id));
      commitElements([...sel, ...rest]);
      setContextMenu(null);
    }, [readOnly, commitElements]);

    const handlePasteAtCanvasPoint = useCallback(
      (canvasPt: Point) => {
        if (readOnly || clipboard.length === 0) return;
        const bounds = getSelectionBounds(clipboard);
        const dx = bounds ? canvasPt.x - (bounds.x + bounds.width / 2) : 24;
        const dy = bounds ? canvasPt.y - (bounds.y + bounds.height / 2) : 24;
        const copies = cloneElementsWithOffset(clipboard, 0).map((el) => {
          if (el.type === 'arrow' || el.type === 'line') {
            const startPoint = { x: el.startPoint.x + dx, y: el.startPoint.y + dy };
            const endPoint = { x: el.endPoint.x + dx, y: el.endPoint.y + dy };
            return {
              ...el,
              ...computeConnectorBounds(startPoint, endPoint),
              startPoint,
              endPoint,
            };
          }
          return { ...el, x: el.x + dx, y: el.y + dy };
        });
        commitElements([...historyRef.current.present, ...copies]);
        setSelectedIds(new Set(copies.map((c) => c.id)));
        setContextMenu(null);
      },
      [readOnly, clipboard, cloneElementsWithOffset, commitElements],
    );

    // Non-passive wheel listener for buttery pan & cursor-centered pinch/Cmd+wheel zoom
    useEffect(() => {
      const container = containerRef.current;
      if (!container) return;
      const onWheel = (e: WheelEvent) => {
        const overlayEl =
          e.target instanceof Element ? e.target.closest('[data-wb-overlay]') : null;
        if (overlayEl) {
          // Expanded noteCard editors scroll their own text on regular wheel,
          // while Cmd/Ctrl+wheel still zooms the canvas smoothly.
          const isNoteCardEditor =
            overlayEl.getAttribute('data-wb-overlay') === 'notecard-editor';
          if (!isNoteCardEditor || (!e.ctrlKey && !e.metaKey)) {
            return;
          }
        }
        e.preventDefault();
        const rect = container.getBoundingClientRect();
        if (e.ctrlKey || e.metaKey) {
          const factor = Math.exp(-e.deltaY * 0.0065);
          const nextVp = zoomAroundPoint(
            viewportRef.current,
            viewportRef.current.zoom * factor,
            { x: e.clientX, y: e.clientY },
            rect,
          );
          setViewport(nextVp);
        } else {
          setViewport((prev) => ({
            ...prev,
            x: prev.x - e.deltaX,
            y: prev.y - e.deltaY,
          }));
        }
      };
      container.addEventListener('wheel', onWheel, { passive: false });
      return () => container.removeEventListener('wheel', onWheel);
    }, []);

    // Keyboard shortcuts & clipboard paste (strictly guarded during inline text or input focus)
    useEffect(() => {
      const onKeyDown = (e: KeyboardEvent) => {
        if (e.isComposing || notePickerOpen) return;
        if (editingId || isEditableEventTarget(e.target) || isEditableEventTarget(document.activeElement)) {
          return;
        }

        if (e.code === 'Space' && !e.metaKey && !e.ctrlKey && !e.altKey) {
          e.preventDefault();
          setSpaceHeld(true);
          return;
        }

        const mod = e.metaKey || e.ctrlKey;
        const key = e.key.toLowerCase();

        if (mod && key === 'z') {
          e.preventDefault();
          if (e.shiftKey) handleRedo();
          else handleUndo();
          return;
        }
        if (mod && key === 'y') {
          e.preventDefault();
          handleRedo();
          return;
        }
        if (mod && key === 'a') {
          e.preventDefault();
          setSelectedIds(new Set(historyRef.current.present.map((el) => el.id)));
          return;
        }
        if (mod && key === 'd') {
          e.preventDefault();
          handleDuplicateSelected();
          return;
        }
        if (mod && key === 'c') {
          if (selectedIdsRef.current.size > 0) {
            e.preventDefault();
            const picked = historyRef.current.present.filter((el) =>
              selectedIdsRef.current.has(el.id),
            );
            setClipboard(picked);
            onNotify?.(`已复制 ${picked.length} 个元素`, 'info');
          }
          return;
        }
        if (mod && key === '0') {
          e.preventDefault();
          handleResetZoom();
          return;
        }
        if (mod && (e.key === '=' || e.key === '+')) {
          e.preventDefault();
          handleZoomBy(1.18);
          return;
        }
        if (mod && e.key === '-') {
          e.preventDefault();
          handleZoomBy(1 / 1.18);
          return;
        }
        if (e.shiftKey && !mod && !e.altKey && (e.key === '!' || e.code === 'Digit1')) {
          e.preventDefault();
          handleFitToContent();
          return;
        }
        if ((e.key === 'Delete' || e.key === 'Backspace') && selectedIdsRef.current.size > 0) {
          e.preventDefault();
          handleDeleteSelected();
          return;
        }
        if (e.key === 'Escape') {
          setContextMenu(null);
          setSelectedIds(new Set());
          setActiveTool('select');
          return;
        }

        // Single-key tool shortcuts (strictly no modifier keys)
        if (!mod && !e.altKey && !e.shiftKey) {
          switch (key) {
            case 'v':
              handleSelectTool('select');
              break;
            case 'h':
              handleSelectTool('hand');
              break;
            case 'p':
              handleSelectTool('pen');
              break;
            case 'r':
              handleSelectTool('rect');
              break;
            case 'o':
              handleSelectTool('ellipse');
              break;
            case 'd':
              handleSelectTool('diamond');
              break;
            case 's':
              handleSelectTool('sticky');
              break;
            case 'a':
              handleSelectTool('arrow');
              break;
            case 'l':
              handleSelectTool('line');
              break;
            case 't':
              handleSelectTool('text');
              break;
            case 'f':
              handleSelectTool('frame');
              break;
            case 'i':
              handleSelectTool('image');
              break;
            case 'n':
              handleSelectTool('noteCard');
              break;
          }
        }
      };

      const onKeyUp = (e: KeyboardEvent) => {
        if (e.code === 'Space') {
          setSpaceHeld(false);
        }
      };

      const onPaste = (e: ClipboardEvent) => {
        if (readOnly || notePickerOpen) return;
        if (editingId || isEditableEventTarget(e.target) || isEditableEventTarget(document.activeElement)) {
          return;
        }
        const items = e.clipboardData?.items;
        if (items) {
          for (const item of Array.from(items)) {
            if (item.type.startsWith('image/')) {
              const file = item.getAsFile();
              if (file) {
                e.preventDefault();
                void uploadAndInsertImage(file);
                return;
              }
            }
          }
        }
        if (clipboard.length > 0) {
          e.preventDefault();
          const copies = cloneElementsWithOffset(clipboard, 28);
          commitElements([...historyRef.current.present, ...copies]);
          setSelectedIds(new Set(copies.map((c) => c.id)));
          setClipboard(copies);
        }
      };

      window.addEventListener('keydown', onKeyDown);
      window.addEventListener('keyup', onKeyUp);
      window.addEventListener('paste', onPaste);
      return () => {
        window.removeEventListener('keydown', onKeyDown);
        window.removeEventListener('keyup', onKeyUp);
        window.removeEventListener('paste', onPaste);
      };
    }, [
      readOnly,
      editingId,
      notePickerOpen,
      clipboard,
      handleUndo,
      handleRedo,
      handleDuplicateSelected,
      handleDeleteSelected,
      handleResetZoom,
      handleZoomBy,
      handleFitToContent,
      handleSelectTool,
      uploadAndInsertImage,
      cloneElementsWithOffset,
      commitElements,
      onNotify,
    ]);

    // Dismiss context menu on outside click
    useEffect(() => {
      if (!contextMenu) return;
      const close = () => setContextMenu(null);
      window.addEventListener('mousedown', close);
      return () => window.removeEventListener('mousedown', close);
    }, [contextMenu]);

    // Pointer interaction handlers
    const handleCanvasPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
      if (e.target instanceof Element && e.target.closest('[data-wb-overlay]')) return;
      if (e.button === 2) return; // Context menu handled separately
      setContextMenu(null);
      if (editingId) {
        commitInlineEdit();
      }

      const container = containerRef.current;
      if (!container) return;
      const rect = container.getBoundingClientRect();
      const screenPt = { x: e.clientX, y: e.clientY };
      const canvasPt = screenToCanvas(screenPt, viewportRef.current, rect);

      // Middle click, Space+drag, or Hand tool -> Pan
      if (e.button === 1 || spaceHeld || activeTool === 'hand') {
        e.currentTarget.setPointerCapture?.(e.pointerId);
        interactionRef.current = {
          kind: 'pan',
          startScreen: screenPt,
          startViewport: { ...viewportRef.current },
        };
        return;
      }

      if (e.button !== 0) return;

      // Select tool
      if (activeTool === 'select' || readOnly) {
        const hit = hitTestElements(canvasPt, historyRef.current.present, 8 / viewportRef.current.zoom);
        if (hit) {
          let nextSel: Set<string>;
          if (e.shiftKey) {
            nextSel = new Set(selectedIdsRef.current);
            if (nextSel.has(hit.id)) nextSel.delete(hit.id);
            else nextSel.add(hit.id);
          } else if (selectedIdsRef.current.has(hit.id)) {
            nextSel = new Set(selectedIdsRef.current);
          } else {
            nextSel = new Set([hit.id]);
          }
          setSelectedIds(nextSel);

          if (!readOnly && nextSel.has(hit.id)) {
            e.currentTarget.setPointerCapture?.(e.pointerId);
            setIsInteracting(true);
            interactionRef.current = {
              kind: 'drag',
              startCanvas: canvasPt,
              baseElements: historyRef.current.present,
              selectedIds: nextSel,
              moved: false,
            };
          }
        } else {
          const baseSelection = e.shiftKey ? new Set(selectedIdsRef.current) : new Set<string>();
          if (!e.shiftKey) setSelectedIds(new Set());
          e.currentTarget.setPointerCapture?.(e.pointerId);
          interactionRef.current = {
            kind: 'marquee',
            startCanvas: canvasPt,
            currentCanvas: canvasPt,
            additive: e.shiftKey,
            baseSelection,
          };
          setMarqueeRect({ x: canvasPt.x, y: canvasPt.y, width: 0, height: 0 });
        }
        return;
      }

      // Free text tool: click creates text and opens inline editor immediately
      if (activeTool === 'text') {
        const x = snapToGrid(canvasPt.x, snapEnabled);
        const y = snapToGrid(canvasPt.y, snapEnabled);
        const textEl: TextElement = {
          id: generateElementId('txt'),
          type: 'text',
          x,
          y,
          width: 200,
          height: 36,
          strokeColor: styleState.strokeColor,
          fillColor: 'transparent',
          strokeWidth: 1,
          strokeStyle: 'solid',
          opacity: styleState.opacity,
          fontSize: Math.max(16, styleState.fontSize),
          text: '',
        };
        const next = [...historyRef.current.present, textEl];
        commitElements(next);
        setSelectedIds(new Set([textEl.id]));
        setEditingId(textEl.id);
        setEditingDraft('');
        setActiveTool('select');
        return;
      }

      // Freehand pressure-sensitive pen tool (perfect-freehand)
      if (activeTool === 'pen') {
        e.currentTarget.setPointerCapture?.(e.pointerId);
        const p0: PenPoint = [canvasPt.x, canvasPt.y, e.pressure > 0 ? e.pressure : 0.5];
        const norm = normalizePenPoints([p0]);
        const penEl: PenElement = {
          id: generateElementId('pen'),
          type: 'pen',
          x: norm.x,
          y: norm.y,
          width: norm.width,
          height: norm.height,
          strokeColor: styleState.strokeColor,
          fillColor: 'transparent',
          strokeWidth: styleState.strokeWidth,
          strokeStyle: 'solid',
          opacity: styleState.opacity,
          points: norm.points,
        };
        const baseElements = historyRef.current.present;
        interactionRef.current = {
          kind: 'pen',
          elementId: penEl.id,
          absPoints: [p0],
          baseElements,
        };
        setHistory((prev) => replacePresent(prev, [...baseElements, penEl]));
        return;
      }

      // Connector tool (arrow / line) with live magnetic anchor snapping
      if (activeTool === 'arrow' || activeTool === 'line') {
        e.currentTarget.setPointerCapture?.(e.pointerId);
        const baseElements = historyRef.current.present;
        const anchorHit = findNearestAnchor(canvasPt, baseElements, {
          threshold: 22 / viewportRef.current.zoom,
        });
        const startPt = anchorHit
          ? anchorHit.point
          : {
              x: snapToGrid(canvasPt.x, snapEnabled),
              y: snapToGrid(canvasPt.y, snapEnabled),
            };
        const endArrowhead = activeTool === 'line' ? 'none' : styleState.endArrowhead;
        const conn: ConnectorElement = {
          id: generateElementId(activeTool),
          type: endArrowhead === 'arrow' ? 'arrow' : 'line',
          ...computeConnectorBounds(startPt, startPt),
          strokeColor: styleState.strokeColor,
          fillColor: 'transparent',
          strokeWidth: styleState.strokeWidth,
          strokeStyle: styleState.strokeStyle,
          opacity: styleState.opacity,
          startPoint: startPt,
          endPoint: startPt,
          startBinding: anchorHit
            ? { elementId: anchorHit.elementId, anchor: anchorHit.anchor }
            : null,
          endBinding: null,
          routing: styleState.routing,
          label: '',
          startArrowhead: 'none',
          endArrowhead,
        };
        setSnapAnchor(anchorHit);
        interactionRef.current = {
          kind: 'create-connector',
          elementId: conn.id,
          startCanvas: startPt,
          baseElements,
          moved: false,
        };
        setHistory((prev) => replacePresent(prev, [...baseElements, conn]));
        setSelectedIds(new Set([conn.id]));
        return;
      }

      // Box-like shape tools: rect, ellipse, diamond, sticky, frame
      if (
        activeTool === 'rect' ||
        activeTool === 'ellipse' ||
        activeTool === 'diamond' ||
        activeTool === 'sticky' ||
        activeTool === 'frame'
      ) {
        e.currentTarget.setPointerCapture?.(e.pointerId);
        const sx = snapToGrid(canvasPt.x, snapEnabled);
        const sy = snapToGrid(canvasPt.y, snapEnabled);
        const id = generateElementId(activeTool);
        const baseElements = historyRef.current.present;

        let newEl: WhiteboardElement;
        if (activeTool === 'sticky') {
          newEl = {
            id,
            type: 'sticky',
            x: sx,
            y: sy,
            width: 12,
            height: 12,
            strokeColor: styleState.strokeColor,
            fillColor: 'paper',
            strokeWidth: 1,
            strokeStyle: 'solid',
            opacity: styleState.opacity,
            fontSize: styleState.fontSize,
            tone: styleState.stickyTone,
            text: '',
          };
        } else if (activeTool === 'frame') {
          const frameCount = baseElements.filter((b) => b.type === 'frame').length + 1;
          newEl = {
            id,
            type: 'frame',
            x: sx,
            y: sy,
            width: 12,
            height: 12,
            strokeColor: styleState.strokeColor,
            fillColor: 'transparent',
            strokeWidth: 1.5,
            strokeStyle: 'solid',
            opacity: 1,
            title: `画框 ${frameCount}`,
          } as FrameElement;
        } else {
          newEl = {
            id,
            type: activeTool,
            x: sx,
            y: sy,
            width: 12,
            height: 12,
            strokeColor: styleState.strokeColor,
            fillColor: styleState.fillColor,
            strokeWidth: styleState.strokeWidth,
            strokeStyle: styleState.strokeStyle,
            opacity: styleState.opacity,
            fontSize: styleState.fontSize,
            ...(activeTool === 'rect' ? { cornerRadius: 12 } : {}),
            text: '',
          };
        }

        interactionRef.current = {
          kind: 'create-box',
          tool: activeTool,
          elementId: id,
          startCanvas: { x: sx, y: sy },
          baseElements,
          moved: false,
        };
        setHistory((prev) => replacePresent(prev, [...baseElements, newEl]));
        setSelectedIds(new Set([id]));
      }
    };

    const handleCanvasPointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
      const container = containerRef.current;
      if (!container) return;
      const rect = container.getBoundingClientRect();
      const screenPt = { x: e.clientX, y: e.clientY };
      const canvasPt = screenToCanvas(screenPt, viewportRef.current, rect);
      const inter = interactionRef.current;

      // Show magnetic anchor preview even while hovering in arrow/line mode before press
      if (inter.kind === 'idle') {
        if (activeTool === 'arrow' || activeTool === 'line') {
          const hit = findNearestAnchor(canvasPt, historyRef.current.present, {
            threshold: 22 / viewportRef.current.zoom,
          });
          setSnapAnchor(hit);
        } else if (snapAnchor) {
          setSnapAnchor(null);
        }
        return;
      }

      if (inter.kind === 'pan') {
        setViewport({
          ...inter.startViewport,
          x: inter.startViewport.x + (screenPt.x - inter.startScreen.x),
          y: inter.startViewport.y + (screenPt.y - inter.startScreen.y),
        });
        return;
      }

      if (inter.kind === 'marquee') {
        inter.currentCanvas = canvasPt;
        const x = Math.min(inter.startCanvas.x, canvasPt.x);
        const y = Math.min(inter.startCanvas.y, canvasPt.y);
        const width = Math.abs(canvasPt.x - inter.startCanvas.x);
        const height = Math.abs(canvasPt.y - inter.startCanvas.y);
        const box = { x, y, width, height };
        setMarqueeRect(box);
        const hits = getElementsInMarquee(box, historyRef.current.present);
        const nextSel = new Set(inter.baseSelection);
        for (const h of hits) nextSel.add(h.id);
        setSelectedIds(nextSel);
        return;
      }

      if (inter.kind === 'drag') {
        let dx = canvasPt.x - inter.startCanvas.x;
        let dy = canvasPt.y - inter.startCanvas.y;
        if (!inter.moved && Math.hypot(dx, dy) < 2) return;
        inter.moved = true;

        if (snapEnabled) {
          const selEls = inter.baseElements.filter((el) => inter.selectedIds.has(el.id));
          const b = getSelectionBounds(selEls);
          if (b) {
            dx = snapToGrid(b.x + dx, true) - b.x;
            dy = snapToGrid(b.y + dy, true) - b.y;
          }
          setGuides([]);
        } else {
          // Lightweight magnetic alignment guides against non-selected shapes
          const selEls = inter.baseElements.filter((el) => inter.selectedIds.has(el.id));
          const baseBounds = getSelectionBounds(selEls);
          if (baseBounds) {
            const movedBounds = {
              ...baseBounds,
              x: baseBounds.x + dx,
              y: baseBounds.y + dy,
            };
            const others = inter.baseElements.filter((el) => !inter.selectedIds.has(el.id));
            const align = computeAlignmentGuides(movedBounds, others, 6 / viewportRef.current.zoom);
            dx += align.snapDx;
            dy += align.snapDy;
            setGuides(align.guides);
          }
        }

        const translated = translateElements(inter.baseElements, inter.selectedIds, dx, dy);
        setHistory((prev) => replacePresent(prev, translated));
        return;
      }

      if (inter.kind === 'resize') {
        const delta = {
          x: canvasPt.x - inter.startCanvas.x,
          y: canvasPt.y - inter.startCanvas.y,
        };
        const resized = resizeElement(inter.baseElement, inter.handle, delta, {
          keepAspect: e.shiftKey,
          snap: snapEnabled,
        });
        const next = syncBoundConnectors(
          inter.baseElements.map((el) => (el.id === inter.elementId ? resized : el)),
        );
        setHistory((prev) => replacePresent(prev, next));
        return;
      }

      if (inter.kind === 'create-box') {
        const cx = snapToGrid(canvasPt.x, snapEnabled);
        const cy = snapToGrid(canvasPt.y, snapEnabled);
        let dx = cx - inter.startCanvas.x;
        let dy = cy - inter.startCanvas.y;
        if (Math.hypot(dx, dy) > 4) inter.moved = true;
        if (e.shiftKey) {
          const side = Math.max(Math.abs(dx), Math.abs(dy));
          dx = Math.sign(dx || 1) * side;
          dy = Math.sign(dy || 1) * side;
        }
        const x = Math.min(inter.startCanvas.x, inter.startCanvas.x + dx);
        const y = Math.min(inter.startCanvas.y, inter.startCanvas.y + dy);
        const width = Math.max(12, Math.abs(dx));
        const height = Math.max(12, Math.abs(dy));
        setHistory((prev) =>
          replacePresent(
            prev,
            prev.present.map((el) => (el.id === inter.elementId ? { ...el, x, y, width, height } : el)),
          ),
        );
        return;
      }

      if (inter.kind === 'create-connector') {
        const dist = Math.hypot(canvasPt.x - inter.startCanvas.x, canvasPt.y - inter.startCanvas.y);
        if (dist > 4) inter.moved = true;
        const exclude = new Set([inter.elementId]);
        const anchorHit = findNearestAnchor(canvasPt, inter.baseElements, {
          excludeIds: exclude,
          threshold: 22 / viewportRef.current.zoom,
        });
        setSnapAnchor(anchorHit);
        const endPt = anchorHit
          ? anchorHit.point
          : {
              x: snapToGrid(canvasPt.x, snapEnabled),
              y: snapToGrid(canvasPt.y, snapEnabled),
            };
        setHistory((prev) =>
          replacePresent(
            prev,
            prev.present.map((el) => {
              if (el.id !== inter.elementId || (el.type !== 'arrow' && el.type !== 'line')) return el;
              return {
                ...el,
                ...computeConnectorBounds(el.startPoint, endPt),
                endPoint: endPt,
                endBinding: anchorHit
                  ? { elementId: anchorHit.elementId, anchor: anchorHit.anchor }
                  : null,
              };
            }),
          ),
        );
        return;
      }

      if (inter.kind === 'drag-connector-end') {
        const exclude = new Set([inter.elementId]);
        const anchorHit = findNearestAnchor(canvasPt, inter.baseElements, {
          excludeIds: exclude,
          threshold: 22 / viewportRef.current.zoom,
        });
        setSnapAnchor(anchorHit);
        const nextPt = anchorHit
          ? anchorHit.point
          : {
              x: snapToGrid(canvasPt.x, snapEnabled),
              y: snapToGrid(canvasPt.y, snapEnabled),
            };
        const nextBinding = anchorHit
          ? { elementId: anchorHit.elementId, anchor: anchorHit.anchor }
          : null;
        setHistory((prev) =>
          replacePresent(
            prev,
            prev.present.map((el) => {
              if (el.id !== inter.elementId || (el.type !== 'arrow' && el.type !== 'line')) return el;
              const startPoint = inter.end === 'start' ? nextPt : el.startPoint;
              const endPoint = inter.end === 'end' ? nextPt : el.endPoint;
              return {
                ...el,
                ...computeConnectorBounds(startPoint, endPoint),
                startPoint,
                endPoint,
                startBinding: inter.end === 'start' ? nextBinding : el.startBinding,
                endBinding: inter.end === 'end' ? nextBinding : el.endBinding,
              };
            }),
          ),
        );
        return;
      }

      if (inter.kind === 'pen') {
        const last = inter.absPoints[inter.absPoints.length - 1];
        if (last && Math.hypot(canvasPt.x - last[0], canvasPt.y - last[1]) < 1.5 / viewportRef.current.zoom) {
          return;
        }
        inter.absPoints.push([canvasPt.x, canvasPt.y, e.pressure > 0 ? e.pressure : 0.5]);
        const norm = normalizePenPoints(inter.absPoints);
        setHistory((prev) =>
          replacePresent(
            prev,
            prev.present.map((el) =>
              el.id === inter.elementId && el.type === 'pen'
                ? { ...el, x: norm.x, y: norm.y, width: norm.width, height: norm.height, points: norm.points }
                : el,
            ),
          ),
        );
      }
    };

    const handleCanvasPointerUp = (e: ReactPointerEvent<HTMLDivElement>) => {
      const inter = interactionRef.current;
      if (inter.kind === 'idle') return;
      interactionRef.current = { kind: 'idle' };
      setIsInteracting(false);
      try {
        e.currentTarget.releasePointerCapture?.(e.pointerId);
      } catch {
        // Ignore if capture wasn't active
      }

      setGuides([]);
      setMarqueeRect(null);
      setSnapAnchor(null);

      if (inter.kind === 'pan' || inter.kind === 'marquee') {
        return;
      }

      if (inter.kind === 'drag') {
        if (inter.moved) {
          const finalElements = historyRef.current.present;
          setHistory((prev) => commitHistory(prev, inter.baseElements, finalElements));
          notifySceneChange(finalElements);
        }
        return;
      }

      if (inter.kind === 'resize' || inter.kind === 'drag-connector-end') {
        const finalElements = syncBoundConnectors(historyRef.current.present);
        setHistory((prev) => commitHistory(prev, inter.baseElements, finalElements));
        notifySceneChange(finalElements);
        return;
      }

      if (inter.kind === 'pen') {
        const finalElements = historyRef.current.present;
        setHistory((prev) => commitHistory(prev, inter.baseElements, finalElements));
        notifySceneChange(finalElements);
        return;
      }

      if (inter.kind === 'create-box') {
        let finalElements = historyRef.current.present;
        if (!inter.moved) {
          // Single-click drops a pleasing default-sized element
          const defaultSizes: Record<typeof inter.tool, { w: number; h: number }> = {
            rect: { w: 180, h: 108 },
            ellipse: { w: 160, h: 112 },
            diamond: { w: 150, h: 120 },
            sticky: { w: 196, h: 168 },
            frame: { w: 420, h: 280 },
          };
          const def = defaultSizes[inter.tool];
          finalElements = finalElements.map((el) =>
            el.id === inter.elementId
              ? {
                  ...el,
                  x: Math.round(inter.startCanvas.x - def.w / 2),
                  y: Math.round(inter.startCanvas.y - def.h / 2),
                  width: def.w,
                  height: def.h,
                }
              : el,
          );
        }
        setHistory((prev) => commitHistory(prev, inter.baseElements, finalElements));
        notifySceneChange(finalElements);
        const created = finalElements.find((el) => el.id === inter.elementId);
        setActiveTool('select');
        if (created && created.type === 'sticky') {
          startInlineEdit(created);
        }
        return;
      }

      if (inter.kind === 'create-connector') {
        let finalElements = historyRef.current.present;
        if (!inter.moved) {
          // Single-click creates a default horizontal arrow
          const endPt = { x: inter.startCanvas.x + 140, y: inter.startCanvas.y };
          finalElements = finalElements.map((el) =>
            el.id === inter.elementId && (el.type === 'arrow' || el.type === 'line')
              ? { ...el, ...computeConnectorBounds(el.startPoint, endPt), endPoint: endPt }
              : el,
          );
        }
        finalElements = syncBoundConnectors(finalElements);
        setHistory((prev) => commitHistory(prev, inter.baseElements, finalElements));
        notifySceneChange(finalElements);
        setActiveTool('select');
      }
    };

    const handleStartResize = (
      e: ReactPointerEvent,
      el: WhiteboardElement,
      handle: ResizeHandle,
    ) => {
      if (readOnly) return;
      e.stopPropagation();
      e.preventDefault();
      const rect = containerRef.current?.getBoundingClientRect();
      if (!rect) return;
      containerRef.current?.setPointerCapture?.(e.pointerId);
      setIsInteracting(true);
      interactionRef.current = {
        kind: 'resize',
        elementId: el.id,
        handle,
        startCanvas: screenToCanvas({ x: e.clientX, y: e.clientY }, viewportRef.current, rect),
        baseElements: historyRef.current.present,
        baseElement: el,
      };
    };

    const handleStartConnectorEndDrag = (
      e: ReactPointerEvent,
      conn: ConnectorElement,
      end: 'start' | 'end',
    ) => {
      if (readOnly) return;
      e.stopPropagation();
      e.preventDefault();
      containerRef.current?.setPointerCapture?.(e.pointerId);
      interactionRef.current = {
        kind: 'drag-connector-end',
        elementId: conn.id,
        end,
        baseElements: historyRef.current.present,
      };
    };

    const handleCanvasDoubleClick = (e: ReactMouseEvent<HTMLDivElement>) => {
      if (e.target instanceof Element && e.target.closest('[data-wb-overlay]')) return;
      const rect = containerRef.current?.getBoundingClientRect();
      if (!rect) return;
      const canvasPt = screenToCanvas({ x: e.clientX, y: e.clientY }, viewportRef.current, rect);
      const hit = hitTestElements(canvasPt, historyRef.current.present, 10 / viewportRef.current.zoom);
      if (!hit) return;

      if (hit.type === 'noteCard') {
        void onOpenNote?.(hit.noteId);
        return;
      }
      startInlineEdit(hit);
    };

    const handleCanvasContextMenu = (e: ReactMouseEvent<HTMLDivElement>) => {
      if (e.target instanceof Element && e.target.closest('[data-wb-overlay]')) return;
      if (readOnly) return;
      e.preventDefault();
      const rect = containerRef.current?.getBoundingClientRect();
      if (!rect) return;
      const canvasPt = screenToCanvas({ x: e.clientX, y: e.clientY }, viewportRef.current, rect);
      const hit = hitTestElements(canvasPt, historyRef.current.present, 8 / viewportRef.current.zoom);
      const rawX = e.clientX - rect.left;
      const rawY = e.clientY - rect.top;
      const menuW = 208;
      const menuH = 188;
      const clampedX = Math.max(8, Math.min(rawX, Math.max(8, rect.width - menuW - 8)));
      const clampedY = Math.max(8, Math.min(rawY, Math.max(8, rect.height - menuH - 8)));

      if (hit) {
        if (!selectedIdsRef.current.has(hit.id)) {
          setSelectedIds(new Set([hit.id]));
        }
        setContextMenu({ kind: 'selection', x: clampedX, y: clampedY });
        return;
      }

      setSelectedIds(new Set());
      setContextMenu({ kind: 'canvas', x: clampedX, y: clampedY, canvasPt });
    };

    const handleCanvasDragOver = (e: DragEvent<HTMLDivElement>) => {
      if (readOnly) return;
      const types = Array.from(e.dataTransfer.types || []);
      if (types.includes(DRAG_MIME_NOTE)) {
        e.preventDefault();
        e.dataTransfer.dropEffect = 'copy';
        setDragOverlay((prev) => (prev?.kind === 'note' ? prev : { kind: 'note' }));
      } else if (types.includes(DRAG_MIME_FOLDER)) {
        e.preventDefault();
        e.dataTransfer.dropEffect = 'copy';
        setDragOverlay((prev) => (prev?.kind === 'folder' ? prev : { kind: 'folder' }));
      } else if (types.includes('Files')) {
        e.preventDefault();
        e.dataTransfer.dropEffect = 'copy';
        setDragOverlay((prev) => (prev?.kind === 'image' ? prev : { kind: 'image' }));
      }
    };

    const handleCanvasDragLeave = (e: DragEvent<HTMLDivElement>) => {
      if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
        setDragOverlay(null);
      }
    };

    const handleCanvasDrop = (e: DragEvent<HTMLDivElement>) => {
      setDragOverlay(null);
      if (readOnly) return;
      const rect = containerRef.current?.getBoundingClientRect();
      const hasCoords = Number.isFinite(e.clientX) && Number.isFinite(e.clientY);
      const canvasPt =
        rect && hasCoords
          ? screenToCanvas({ x: e.clientX, y: e.clientY }, viewportRef.current, rect)
          : getViewportCenterCanvas();

      // 1) Dropped a single Mote note from Sidebar / Home / Database
      const droppedNoteId = e.dataTransfer.getData(DRAG_MIME_NOTE);
      if (droppedNoteId) {
        e.preventDefault();
        const note = notesById.get(droppedNoteId);
        if (note) {
          insertNoteCard(note, { point: canvasPt, displayMode: 'compact' });
        } else {
          onNotify?.('未找到要附加的笔记', 'warning');
        }
        return;
      }

      // 2) Dropped an entire folder from Sidebar -> Frame + 2-column grid of active notes
      const droppedFolderId = e.dataTransfer.getData(DRAG_MIME_FOLDER);
      if (droppedFolderId) {
        e.preventDefault();
        insertFolderWithNotes(droppedFolderId, canvasPt);
        return;
      }

      // 3) Dropped image files from desktop
      const files = Array.from(e.dataTransfer.files || []).filter((f) =>
        f.type.startsWith('image/'),
      );
      if (files.length === 0) return;
      e.preventDefault();
      void uploadAndInsertImage(files[0]!, canvasPt);
    };

    // Visual dot-grid background metrics
    const dotStep = Math.max(12, 24 * viewport.zoom);
    const canvasBg = theme === 'dark' ? '#161617' : '#f7f7f8';
    const dotColor = theme === 'dark' ? 'rgba(255, 255, 255, 0.11)' : 'rgba(0, 0, 0, 0.12)';
    const cursorClass =
      spaceHeld || activeTool === 'hand'
        ? interactionRef.current.kind === 'pan'
          ? 'cursor-grabbing'
          : 'cursor-grab'
        : activeTool === 'select'
          ? 'cursor-default'
          : activeTool === 'text'
            ? 'cursor-text'
            : 'cursor-crosshair';

    // Single selected element for resize/connector handles
    const singleSelected =
      selectedElements.length === 1 ? selectedElements[0]! : null;
    const multiBounds =
      selectedElements.length > 1
        ? getSelectionBounds(selectedElements, elementsById)
        : null;

    // Show subtle anchor dots on bindable elements when drawing/re-attaching connectors
    const showAllAnchors =
      activeTool === 'arrow' ||
      activeTool === 'line' ||
      interactionRef.current.kind === 'create-connector' ||
      interactionRef.current.kind === 'drag-connector-end';

    const editingElement = editingId ? elementsById.get(editingId) ?? null : null;

    return (
      <>
      <div
        ref={containerRef}
        data-testid="whiteboard-canvas"
        data-theme={theme}
        onPointerDown={handleCanvasPointerDown}
        onPointerMove={handleCanvasPointerMove}
        onPointerUp={handleCanvasPointerUp}
        onDoubleClick={handleCanvasDoubleClick}
        onContextMenu={handleCanvasContextMenu}
        onDragOver={handleCanvasDragOver}
        onDragLeave={handleCanvasDragLeave}
        onDrop={handleCanvasDrop}
        className={`relative h-full w-full select-none overflow-hidden touch-none ${cursorClass}`}
        style={{
          backgroundColor: canvasBg,
          backgroundImage: `radial-gradient(circle, ${dotColor} 1px, transparent 1px)`,
          backgroundSize: `${dotStep}px ${dotStep}px`,
          backgroundPosition: `${viewport.x}px ${viewport.y}px`,
        }}
      >
        {/* Hidden image file input */}
        <input
          ref={fileInputRef}
          type="file"
          accept="image/*"
          className="hidden"
          onChange={(e) => {
            const file = e.target.files?.[0];
            if (file) void uploadAndInsertImage(file);
            e.target.value = '';
          }}
        />

        {/* Infinite transformed world layer */}
        <div
          className="pointer-events-none absolute left-0 top-0 origin-top-left"
          style={{
            transform: `translate(${viewport.x}px, ${viewport.y}px) scale(${viewport.zoom})`,
          }}
        >
          {elements.map((el, idx) => {
            const zIndex = el.type === 'frame' ? idx + 1 : idx + 10;
            const stroke = resolveStrokeColor(el.strokeColor, theme);
            const fill = resolveFillColor(el.fillColor, theme);
            const dash =
              el.strokeStyle === 'dashed'
                ? `${el.strokeWidth * 3.5} ${el.strokeWidth * 2.5}`
                : undefined;
            const isEditingThis = editingId === el.id;

            if (el.type === 'frame') {
              const borderCol =
                theme === 'dark' ? 'rgba(255,255,255,0.16)' : 'rgba(0,0,0,0.14)';
              const bgCol =
                theme === 'dark' ? 'rgba(255,255,255,0.025)' : 'rgba(0,0,0,0.018)';
              return (
                <div
                  key={el.id}
                  data-wb-id={el.id}
                  style={{
                    position: 'absolute',
                    left: el.x,
                    top: el.y,
                    width: el.width,
                    height: el.height,
                    zIndex,
                    opacity: el.opacity,
                    backgroundColor: bgCol,
                    border: `1.25px ${el.strokeStyle === 'dashed' ? 'dashed' : 'solid'} ${borderCol}`,
                    borderRadius: 14,
                  }}
                >
                  <div
                    className="absolute -top-6 left-0 inline-flex max-w-full items-center truncate rounded-[6px] px-2 py-0.5 text-[11px] font-medium"
                    style={{
                      backgroundColor: theme === 'dark' ? '#242426' : '#ffffff',
                      color: theme === 'dark' ? '#9b9ca0' : '#737477',
                      border: `0.5px solid ${borderCol}`,
                    }}
                  >
                    {!isEditingThis ? el.title || '画框' : '\u00a0'}
                  </div>
                </div>
              );
            }

            if (el.type === 'rect' || el.type === 'ellipse' || el.type === 'diamond') {
              const textColor = theme === 'dark' ? '#ececed' : '#1f2329';
              return (
                <div
                  key={el.id}
                  data-wb-id={el.id}
                  style={{
                    position: 'absolute',
                    left: el.x,
                    top: el.y,
                    width: el.width,
                    height: el.height,
                    zIndex,
                    opacity: el.opacity,
                  }}
                >
                  <svg
                    width={el.width}
                    height={el.height}
                    viewBox={`0 0 ${el.width} ${el.height}`}
                    style={{ overflow: 'visible', display: 'block' }}
                  >
                    {el.type === 'rect' && (
                      <rect
                        x={el.strokeWidth / 2}
                        y={el.strokeWidth / 2}
                        width={Math.max(1, el.width - el.strokeWidth)}
                        height={Math.max(1, el.height - el.strokeWidth)}
                        rx={el.cornerRadius ?? 12}
                        ry={el.cornerRadius ?? 12}
                        fill={fill === 'transparent' ? 'none' : fill}
                        stroke={stroke}
                        strokeWidth={el.strokeWidth}
                        strokeDasharray={dash}
                      />
                    )}
                    {el.type === 'ellipse' && (
                      <ellipse
                        cx={el.width / 2}
                        cy={el.height / 2}
                        rx={Math.max(1, (el.width - el.strokeWidth) / 2)}
                        ry={Math.max(1, (el.height - el.strokeWidth) / 2)}
                        fill={fill === 'transparent' ? 'none' : fill}
                        stroke={stroke}
                        strokeWidth={el.strokeWidth}
                        strokeDasharray={dash}
                      />
                    )}
                    {el.type === 'diamond' && (
                      <polygon
                        points={`${el.width / 2},${el.strokeWidth} ${el.width - el.strokeWidth},${el.height / 2} ${el.width / 2},${el.height - el.strokeWidth} ${el.strokeWidth},${el.height / 2}`}
                        fill={fill === 'transparent' ? 'none' : fill}
                        stroke={stroke}
                        strokeWidth={el.strokeWidth}
                        strokeLinejoin="round"
                        strokeDasharray={dash}
                      />
                    )}
                  </svg>
                  {!isEditingThis && el.text && (
                    <div
                      className="absolute inset-0 flex items-center justify-center overflow-hidden px-3 py-2 text-center leading-snug whitespace-pre-wrap break-words"
                      style={{
                        color: textColor,
                        fontSize: el.fontSize ?? 14,
                      }}
                    >
                      {el.text}
                    </div>
                  )}
                </div>
              );
            }

            if (el.type === 'sticky') {
              const sStyle = getStickyStyle(el.tone, theme);
              return (
                <div
                  key={el.id}
                  data-wb-id={el.id}
                  style={{
                    position: 'absolute',
                    left: el.x,
                    top: el.y,
                    width: el.width,
                    height: el.height,
                    zIndex,
                    opacity: el.opacity,
                    backgroundColor: sStyle.bg,
                    border: `1px solid ${sStyle.border}`,
                    color: sStyle.text,
                    borderRadius: 10,
                    boxShadow:
                      theme === 'dark'
                        ? '0 6px 18px -4px rgba(0,0,0,0.45)'
                        : '0 6px 18px -4px rgba(0,0,0,0.08), 0 1px 2px rgba(0,0,0,0.04)',
                    fontSize: el.fontSize ?? 14,
                  }}
                  className="overflow-hidden p-3.5 leading-relaxed whitespace-pre-wrap break-words"
                >
                  {!isEditingThis ? (
                    el.text || (
                      <span className="opacity-35">双击输入便签…</span>
                    )
                  ) : null}
                </div>
              );
            }

            if (el.type === 'text') {
              return (
                <div
                  key={el.id}
                  data-wb-id={el.id}
                  style={{
                    position: 'absolute',
                    left: el.x,
                    top: el.y,
                    minWidth: el.width,
                    minHeight: el.height,
                    zIndex,
                    opacity: el.opacity,
                    color: stroke,
                    fontSize: el.fontSize ?? 18,
                  }}
                  className="px-1 py-0.5 leading-snug whitespace-pre-wrap break-words"
                >
                  {!isEditingThis ? el.text : null}
                </div>
              );
            }

            if (el.type === 'pen') {
              const d = getPenSvgPath(el.points, el.strokeWidth);
              return (
                <svg
                  key={el.id}
                  data-wb-id={el.id}
                  style={{
                    position: 'absolute',
                    left: el.x,
                    top: el.y,
                    width: Math.max(1, el.width),
                    height: Math.max(1, el.height),
                    overflow: 'visible',
                    zIndex,
                    opacity: el.opacity,
                  }}
                >
                  {d && <path d={d} fill={stroke} />}
                </svg>
              );
            }

            if (el.type === 'arrow' || el.type === 'line') {
              const geom = getConnectorPath(el, elementsById);
              const arrowSize = Math.max(9, el.strokeWidth * 4.2);
              return (
                <div
                  key={el.id}
                  data-wb-id={el.id}
                  style={{ position: 'absolute', left: 0, top: 0, zIndex, opacity: el.opacity }}
                >
                  <svg width={1} height={1} style={{ overflow: 'visible', display: 'block' }}>
                    <path
                      d={geom.d}
                      fill="none"
                      stroke={stroke}
                      strokeWidth={el.strokeWidth}
                      strokeDasharray={dash}
                      strokeLinecap="round"
                      strokeLinejoin="round"
                    />
                    {el.endArrowhead === 'arrow' && (
                      <polyline
                        points={getArrowheadPoints(geom.end, geom.endAngle, arrowSize)}
                        fill="none"
                        stroke={stroke}
                        strokeWidth={el.strokeWidth}
                        strokeLinecap="round"
                        strokeLinejoin="round"
                      />
                    )}
                    {el.startArrowhead === 'arrow' && (
                      <polyline
                        points={getArrowheadPoints(geom.start, geom.startAngle, arrowSize)}
                        fill="none"
                        stroke={stroke}
                        strokeWidth={el.strokeWidth}
                        strokeLinecap="round"
                        strokeLinejoin="round"
                      />
                    )}
                  </svg>
                  {!isEditingThis && el.label && el.label.trim() && (
                    <div
                      className="absolute -translate-x-1/2 -translate-y-1/2 whitespace-nowrap rounded-[6px] px-2 py-0.5 text-[12px]"
                      style={{
                        left: geom.midpoint.x,
                        top: geom.midpoint.y,
                        backgroundColor: theme === 'dark' ? '#232325' : '#ffffff',
                        color: theme === 'dark' ? '#ececed' : '#1f2329',
                        border: `0.5px solid ${theme === 'dark' ? 'rgba(255,255,255,0.14)' : 'rgba(0,0,0,0.10)'}`,
                      }}
                    >
                      {el.label}
                    </div>
                  )}
                </div>
              );
            }

            if (el.type === 'image') {
              const src =
                el.sha256 && getBlobUrl
                  ? getBlobUrl(el.sha256, { thumb: 'w800' })
                  : el.sha256
                    ? `/api/v1/blobs/${encodeURIComponent(el.sha256)}?thumb=w800`
                    : '';
              return (
                <div
                  key={el.id}
                  data-wb-id={el.id}
                  style={{
                    position: 'absolute',
                    left: el.x,
                    top: el.y,
                    width: el.width,
                    height: el.height,
                    zIndex,
                    opacity: el.opacity,
                    borderRadius: 10,
                    boxShadow: 'var(--shadow-paper-card)',
                  }}
                  className="overflow-hidden bg-[var(--bg-paper)]"
                >
                  {src ? (
                    <img
                      src={src}
                      alt={el.alt || '白板图片'}
                      draggable={false}
                      className="h-full w-full object-cover"
                    />
                  ) : (
                    <div className="flex h-full w-full flex-col items-center justify-center gap-1 text-xs text-[var(--text-muted)]">
                      <ImageOff className="h-5 w-5 opacity-60" />
                      <span>图片不可用</span>
                    </div>
                  )}
                </div>
              );
            }

            if (el.type === 'noteCard') {
              return (
                <WhiteboardNoteCard
                  key={el.id}
                  element={el}
                  liveNote={notesById.get(el.noteId)}
                  localExcerpt={localNoteExcerpts[el.noteId]}
                  theme={theme}
                  zIndex={zIndex}
                  readOnly={readOnly}
                  isInteracting={isInteracting}
                  allowInteractiveBody={activeTool === 'select' && !spaceHeld}
                  fetchNoteDetail={fetchNoteDetail}
                  onUpdateNoteContent={onUpdateNoteContent}
                  onLocalExcerptUpdate={handleLocalNoteExcerptUpdate}
                  onUploadBlob={onUploadBlob}
                  getBlobUrl={getBlobUrl}
                  onToggleDisplayMode={handleToggleNoteCardMode}
                  onOpenNote={onOpenNote}
                  onFocusSelect={handleFocusSelectNoteCard}
                />
              );
            }

            return null;
          })}

          {/* Inline Text / Shape / Sticky / Frame / Connector Label Editor */}
          {editingElement && (() => {
            let boxStyle: React.CSSProperties;
            let isCentered = false;
            let fontSize = editingElement.fontSize ?? 14;
            let textColor = theme === 'dark' ? '#ececed' : '#1f2329';

            if (editingElement.type === 'frame') {
              fontSize = 11;
              boxStyle = {
                left: editingElement.x,
                top: editingElement.y - 25,
                width: Math.min(240, Math.max(120, editingElement.width)),
                height: 22,
              };
            } else if (editingElement.type === 'arrow' || editingElement.type === 'line') {
              const geom = getConnectorPath(editingElement, elementsById);
              fontSize = 12;
              isCentered = true;
              boxStyle = {
                left: geom.midpoint.x - 80,
                top: geom.midpoint.y - 14,
                width: 160,
                height: 28,
              };
            } else if (editingElement.type === 'sticky') {
              textColor = getStickyStyle(editingElement.tone, theme).text;
              boxStyle = {
                left: editingElement.x + 12,
                top: editingElement.y + 12,
                width: Math.max(40, editingElement.width - 24),
                height: Math.max(30, editingElement.height - 24),
              };
            } else if (editingElement.type === 'text') {
              textColor = resolveStrokeColor(editingElement.strokeColor, theme);
              fontSize = editingElement.fontSize ?? 18;
              boxStyle = {
                left: editingElement.x,
                top: editingElement.y,
                width: Math.max(180, editingElement.width),
                height: Math.max(36, editingElement.height),
              };
            } else {
              isCentered = true;
              boxStyle = {
                left: editingElement.x + 10,
                top: editingElement.y + 10,
                width: Math.max(40, editingElement.width - 20),
                height: Math.max(28, editingElement.height - 20),
              };
            }

            return (
              <textarea
                autoFocus
                data-wb-overlay="inline-editor"
                data-testid="whiteboard-inline-editor"
                value={editingDraft}
                onChange={(e) => setEditingDraft(e.target.value)}
                onBlur={() => commitInlineEdit()}
                onPointerDown={(e) => e.stopPropagation()}
                onDoubleClick={(e) => e.stopPropagation()}
                onContextMenu={(e) => e.stopPropagation()}
                onKeyDown={(e) => {
                  e.stopPropagation();
                  if (e.key === 'Escape') {
                    e.preventDefault();
                    commitInlineEdit();
                  } else if (
                    e.key === 'Enter' &&
                    !e.shiftKey &&
                    !e.nativeEvent.isComposing &&
                    (editingElement.type === 'frame' ||
                      editingElement.type === 'arrow' ||
                      editingElement.type === 'line')
                  ) {
                    e.preventDefault();
                    commitInlineEdit();
                  }
                }}
                style={{
                  position: 'absolute',
                  ...boxStyle,
                  zIndex: 9998,
                  fontSize,
                  color: textColor,
                  textAlign: isCentered ? 'center' : 'left',
                  backgroundColor:
                    editingElement.type === 'frame' ||
                    editingElement.type === 'arrow' ||
                    editingElement.type === 'line'
                      ? theme === 'dark'
                        ? '#232325'
                        : '#ffffff'
                      : 'transparent',
                }}
                className="pointer-events-auto resize-none rounded-[6px] px-1.5 py-0.5 leading-snug outline-none ring-1 ring-[var(--accent)]"
              />
            );
          })()}

          {/* Selection Overlay, Resize Handles, Magnetic Anchors, Alignment Guides, Marquee */}
          <div style={{ position: 'absolute', left: 0, top: 0, zIndex: 9999 }}>
            <svg width={1} height={1} style={{ overflow: 'visible', display: 'block' }}>
              {/* Alignment guides */}
              {guides.map((g, i) =>
                g.orientation === 'vertical' ? (
                  <line
                    key={`vg-${i}`}
                    x1={g.position}
                    y1={g.start}
                    x2={g.position}
                    y2={g.end}
                    stroke="#336df4"
                    strokeWidth={1 / viewport.zoom}
                    strokeDasharray={`${4 / viewport.zoom} ${3 / viewport.zoom}`}
                  />
                ) : (
                  <line
                    key={`hg-${i}`}
                    x1={g.start}
                    y1={g.position}
                    x2={g.end}
                    y2={g.position}
                    stroke="#336df4"
                    strokeWidth={1 / viewport.zoom}
                    strokeDasharray={`${4 / viewport.zoom} ${3 / viewport.zoom}`}
                  />
                ),
              )}

              {/* Magnetic anchor hints */}
              {showAllAnchors &&
                elements
                  .filter(isBindableElement)
                  .flatMap((el) =>
                    getElementAnchors(el).map((a) => {
                      const isSnapped =
                        snapAnchor?.elementId === el.id && snapAnchor?.anchor === a.anchor;
                      return (
                        <circle
                          key={`anc-${el.id}-${a.anchor}`}
                          cx={a.point.x}
                          cy={a.point.y}
                          r={(isSnapped ? 6 : 3.5) / viewport.zoom}
                          fill={isSnapped ? '#336df4' : '#ffffff'}
                          stroke="#336df4"
                          strokeWidth={1.5 / viewport.zoom}
                          opacity={isSnapped ? 1 : 0.65}
                        />
                      );
                    }),
                  )}

              {/* Marquee box */}
              {marqueeRect && (
                <rect
                  x={marqueeRect.x}
                  y={marqueeRect.y}
                  width={marqueeRect.width}
                  height={marqueeRect.height}
                  fill="rgba(51, 109, 244, 0.08)"
                  stroke="#336df4"
                  strokeWidth={1 / viewport.zoom}
                  strokeDasharray={`${4 / viewport.zoom} ${3 / viewport.zoom}`}
                />
              )}

              {/* Multi-selection outer frame */}
              {multiBounds && (
                <rect
                  x={multiBounds.x - 4 / viewport.zoom}
                  y={multiBounds.y - 4 / viewport.zoom}
                  width={multiBounds.width + 8 / viewport.zoom}
                  height={multiBounds.height + 8 / viewport.zoom}
                  fill="none"
                  stroke="#336df4"
                  strokeWidth={1.25 / viewport.zoom}
                  strokeDasharray={`${4 / viewport.zoom} ${3 / viewport.zoom}`}
                />
              )}

              {/* Individual selected outlines */}
              {selectedElements.map((el) => {
                if (el.type === 'arrow' || el.type === 'line') return null;
                const b = getElementBounds(el, elementsById);
                return (
                  <rect
                    key={`sel-${el.id}`}
                    x={b.x - 2 / viewport.zoom}
                    y={b.y - 2 / viewport.zoom}
                    width={b.width + 4 / viewport.zoom}
                    height={b.height + 4 / viewport.zoom}
                    rx={4 / viewport.zoom}
                    fill="none"
                    stroke="#336df4"
                    strokeWidth={1.5 / viewport.zoom}
                  />
                );
              })}
            </svg>

            {/* 8 Resize Handles for single non-connector element */}
            {!readOnly &&
              singleSelected &&
              singleSelected.type !== 'arrow' &&
              singleSelected.type !== 'line' &&
              !editingId &&
              RESIZE_HANDLES.map(({ handle, xPct, yPct, cursor }) => {
                const size = 9 / viewport.zoom;
                const hx = singleSelected.x + singleSelected.width * xPct;
                const hy = singleSelected.y + singleSelected.height * yPct;
                return (
                  <div
                    key={handle}
                    data-testid={`wb-resize-${handle}`}
                    onPointerDown={(e) => handleStartResize(e, singleSelected, handle)}
                    style={{
                      position: 'absolute',
                      left: hx - size / 2,
                      top: hy - size / 2,
                      width: size,
                      height: size,
                      cursor,
                      borderRadius: 2 / viewport.zoom,
                      backgroundColor: '#ffffff',
                      border: `${1.5 / viewport.zoom}px solid #336df4`,
                    }}
                    className="pointer-events-auto"
                  />
                );
              })}

            {/* Connector endpoint drag handles */}
            {!readOnly &&
              singleSelected &&
              (singleSelected.type === 'arrow' || singleSelected.type === 'line') &&
              (() => {
                const geom = getConnectorPath(singleSelected, elementsById);
                const size = 11 / viewport.zoom;
                return (
                  <>
                    <div
                      data-testid="wb-conn-start-handle"
                      onPointerDown={(e) => handleStartConnectorEndDrag(e, singleSelected, 'start')}
                      style={{
                        position: 'absolute',
                        left: geom.start.x - size / 2,
                        top: geom.start.y - size / 2,
                        width: size,
                        height: size,
                        borderRadius: '999px',
                        cursor: 'grab',
                        backgroundColor: singleSelected.startBinding ? '#336df4' : '#ffffff',
                        border: `${1.75 / viewport.zoom}px solid #336df4`,
                      }}
                      className="pointer-events-auto"
                    />
                    <div
                      data-testid="wb-conn-end-handle"
                      onPointerDown={(e) => handleStartConnectorEndDrag(e, singleSelected, 'end')}
                      style={{
                        position: 'absolute',
                        left: geom.end.x - size / 2,
                        top: geom.end.y - size / 2,
                        width: size,
                        height: size,
                        borderRadius: '999px',
                        cursor: 'grab',
                        backgroundColor: singleSelected.endBinding ? '#336df4' : '#ffffff',
                        border: `${1.75 / viewport.zoom}px solid #336df4`,
                      }}
                      className="pointer-events-auto"
                    />
                  </>
                );
              })()}
          </div>
        </div>

        {/* Quiet Drag & Drop Attach Overlay */}
        {dragOverlay && !readOnly && (
          <div
            data-testid="wb-drop-overlay"
            className="pointer-events-none absolute inset-3 z-30 flex items-end justify-center rounded-[18px] border-2 border-dashed border-[var(--accent)]/55 bg-[var(--accent-soft)]/35 pb-20 transition-opacity"
          >
            <div
              data-testid="wb-drop-hint"
              className="mote-popover inline-flex items-center gap-2 rounded-full px-4 py-2 text-xs font-medium text-[var(--text-primary)] backdrop-blur-md"
            >
              {dragOverlay.kind === 'folder' ? (
                <Folder className="h-3.5 w-3.5 text-[var(--accent)]" />
              ) : (
                <FileText className="h-3.5 w-3.5 text-[var(--accent)]" />
              )}
              <span>
                {dragOverlay.kind === 'folder'
                  ? '松开将目录内笔记附加到此处'
                  : dragOverlay.kind === 'image'
                    ? '松开将图片插入到此处'
                    : '松开将笔记附加到此处'}
              </span>
            </div>
          </div>
        )}

        {/* Quiet Floating Contextual Property Bar (top-center) */}
        {!readOnly && (
          <div
            data-wb-overlay="property-bar"
            onPointerDown={(e) => e.stopPropagation()}
            onDoubleClick={(e) => e.stopPropagation()}
            onContextMenu={(e) => e.stopPropagation()}
            className="pointer-events-none absolute inset-x-0 top-3 z-20 flex justify-center px-3"
          >
            <WhiteboardPropertyBar
              theme={theme}
              activeTool={activeTool}
              selectedElements={selectedElements}
              styleState={styleState}
              onUpdateStyle={handleUpdateStyle}
              onSetNoteCardMode={handleSetSelectedNoteCardMode}
              onOpenSelectedNote={onOpenNote ? (id) => void onOpenNote(id) : undefined}
              onBringToFront={handleBringToFront}
              onSendToBack={handleSendToBack}
              onDuplicate={handleDuplicateSelected}
              onDelete={handleDeleteSelected}
            />
          </div>
        )}

        {/* Quiet Floating Bottom Tool Dock */}
        {!readOnly && (
          <div
            data-wb-overlay="toolbar"
            onPointerDown={(e) => e.stopPropagation()}
            onDoubleClick={(e) => e.stopPropagation()}
            onContextMenu={(e) => e.stopPropagation()}
            className="pointer-events-none absolute inset-x-0 bottom-4 z-20 flex justify-center px-3"
          >
            <WhiteboardToolbar
              activeTool={activeTool}
              onSelectTool={handleSelectTool}
              disabled={readOnly}
            />
          </div>
        )}

        {/* Bottom-Left Quiet Zoom & Grid Snap Capsule */}
        <div
          data-wb-overlay="zoom-capsule"
          data-testid="whiteboard-zoom-capsule"
          onPointerDown={(e) => e.stopPropagation()}
          onDoubleClick={(e) => e.stopPropagation()}
          onContextMenu={(e) => e.stopPropagation()}
          className="pointer-events-auto absolute bottom-4 left-4 z-20 flex items-center gap-0.5 rounded-[12px] bg-[var(--bg-elevated)]/92 px-1.5 py-1 text-xs text-[var(--text-secondary)] backdrop-blur-md"
          style={{ boxShadow: 'var(--shadow-popover)' }}
        >
          <button
            type="button"
            title="缩小 (⌘-)"
            aria-label="缩小画布"
            onClick={() => handleZoomBy(1 / 1.2)}
            className="flex h-7 w-7 items-center justify-center rounded-[8px] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <Minus className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="重置为 100% (⌘0)"
            aria-label="重置缩放为 100%"
            data-testid="wb-zoom-percent"
            onClick={handleResetZoom}
            className="min-w-[44px] rounded-[8px] px-1.5 py-1 text-center font-mono text-[11px] tabular-nums hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            {Math.round(viewport.zoom * 100)}%
          </button>
          <button
            type="button"
            title="放大 (⌘+)"
            aria-label="放大画布"
            onClick={() => handleZoomBy(1.2)}
            className="flex h-7 w-7 items-center justify-center rounded-[8px] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <Plus className="h-3.5 w-3.5" />
          </button>
          <div className="mx-0.5 h-4 w-px bg-[var(--border-subtle)]" />
          <button
            type="button"
            title="适应画布内容 (Shift+1)"
            aria-label="适应画布"
            onClick={handleFitToContent}
            className="flex h-7 w-7 items-center justify-center rounded-[8px] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <Maximize2 className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title={snapEnabled ? '关闭 16px 网格吸附' : '开启 16px 网格吸附'}
            aria-label="网格吸附开关"
            aria-pressed={snapEnabled}
            data-testid="wb-snap-toggle"
            onClick={() => setSnapEnabled((v) => !v)}
            className={`flex h-7 w-7 items-center justify-center rounded-[8px] transition-colors ${
              snapEnabled
                ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
                : 'hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
            }`}
          >
            <Grid2x2 className="h-3.5 w-3.5" />
          </button>
        </div>

        {/* Right-click Quiet Context Menu (Element Selection OR Blank Canvas) */}
        {contextMenu && !readOnly && contextMenu.kind === 'selection' && (
          <div
            role="menu"
            data-wb-overlay="context-menu"
            data-testid="whiteboard-context-menu"
            onPointerDown={(e) => e.stopPropagation()}
            onMouseDown={(e) => e.stopPropagation()}
            onDoubleClick={(e) => e.stopPropagation()}
            onContextMenu={(e) => e.stopPropagation()}
            style={{ left: contextMenu.x, top: contextMenu.y }}
            className="mote-popover absolute z-40 w-44 rounded-[12px] p-1 text-xs"
          >
            {singleSelected?.type === 'noteCard' && (
              <>
                <button
                  type="button"
                  role="menuitem"
                  data-testid="wb-ctx-toggle-notecard"
                  onClick={() => {
                    handleToggleNoteCardMode(singleSelected.id);
                    setContextMenu(null);
                  }}
                  className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  {singleSelected.displayMode === 'expanded' ? (
                    <>
                      <Minimize2 className="h-3.5 w-3.5 opacity-65" />
                      收起为紧凑卡片
                    </>
                  ) : (
                    <>
                      <Maximize2 className="h-3.5 w-3.5 opacity-65" />
                      展开阅读与编辑
                    </>
                  )}
                </button>
                {onOpenNote && (
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      setContextMenu(null);
                      void onOpenNote(singleSelected.noteId);
                    }}
                    className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                  >
                    <ArrowUpRight className="h-3.5 w-3.5 opacity-65" />
                    全屏打开笔记
                  </button>
                )}
                <div className="my-1 border-t border-[var(--border-faint)]" />
              </>
            )}
            <button
              type="button"
              role="menuitem"
              data-testid="wb-ctx-duplicate"
              onClick={handleDuplicateSelected}
              className="flex w-full items-center justify-between rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <span className="flex items-center gap-2">
                <Copy className="h-3.5 w-3.5 opacity-65" />
                创建副本
              </span>
              <span className="font-mono text-[10px] text-[var(--text-muted)]">⌘D</span>
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={handleBringToFront}
              className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <ArrowUpToLine className="h-3.5 w-3.5 opacity-65" />
              置于顶层
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={handleSendToBack}
              className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <ArrowDownToLine className="h-3.5 w-3.5 opacity-65" />
              置于底层
            </button>
            <div className="my-1 border-t border-[var(--border-faint)]" />
            <button
              type="button"
              role="menuitem"
              data-testid="wb-ctx-delete"
              onClick={handleDeleteSelected}
              className="flex w-full items-center justify-between rounded-[8px] px-2.5 py-1.5 text-[var(--danger)] hover:bg-[var(--danger-soft)]"
            >
              <span className="flex items-center gap-2">
                <Trash2 className="h-3.5 w-3.5" />
                删除
              </span>
              <span className="font-mono text-[10px] opacity-75">Del</span>
            </button>
          </div>
        )}

        {contextMenu && !readOnly && contextMenu.kind === 'canvas' && (
          <div
            role="menu"
            data-wb-overlay="context-menu"
            data-testid="whiteboard-canvas-context-menu"
            onPointerDown={(e) => e.stopPropagation()}
            onMouseDown={(e) => e.stopPropagation()}
            onDoubleClick={(e) => e.stopPropagation()}
            onContextMenu={(e) => e.stopPropagation()}
            style={{ left: contextMenu.x, top: contextMenu.y }}
            className="mote-popover absolute z-40 w-52 rounded-[12px] p-1 text-xs"
          >
            <button
              type="button"
              role="menuitem"
              data-testid="wb-ctx-attach-note"
              onClick={() => openNotePicker(contextMenu.canvasPt)}
              className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <FileText className="h-3.5 w-3.5 text-[var(--accent)]" />
              附加已有笔记到此处…
            </button>
            {onCreateNoteForAttach && (
              <button
                type="button"
                role="menuitem"
                data-testid="wb-ctx-create-note"
                onClick={() => void handleCreateAndAttachNote('', contextMenu.canvasPt)}
                className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
              >
                <FilePlus2 className="h-3.5 w-3.5 opacity-70" />
                新建笔记并附加到此处
              </button>
            )}
            {clipboard.length > 0 && (
              <button
                type="button"
                role="menuitem"
                data-testid="wb-ctx-paste"
                onClick={() => handlePasteAtCanvasPoint(contextMenu.canvasPt)}
                className="flex w-full items-center justify-between rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
              >
                <span className="flex items-center gap-2">
                  <ClipboardPaste className="h-3.5 w-3.5 opacity-65" />
                  粘贴
                </span>
                <span className="font-mono text-[10px] text-[var(--text-muted)]">⌘V</span>
              </button>
            )}
            <div className="my-1 border-t border-[var(--border-faint)]" />
            <button
              type="button"
              role="menuitem"
              data-testid="wb-ctx-fit"
              onClick={() => {
                setContextMenu(null);
                handleFitToContent();
              }}
              className="flex w-full items-center justify-between rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
            >
              <span className="flex items-center gap-2">
                <Maximize2 className="h-3.5 w-3.5 opacity-65" />
                适应画布
              </span>
              <span className="font-mono text-[10px] text-[var(--text-muted)]">Shift+1</span>
            </button>
          </div>
        )}
      </div>

      {/* Mote NoteCard Picker Modal rendered cleanly outside canvas event container */}
      <NoteCardPickerModal
        open={notePickerOpen}
        notes={notes}
        attachedNoteIds={attachedNoteIdSet}
        onSelect={(note) => insertNoteCard(note)}
        onSelectMultiple={(picked) => insertMultipleNoteCards(picked)}
        onFocusAttachedNote={handleFocusAttachedNote}
        onCreateNote={
          onCreateNoteForAttach
            ? (title) => handleCreateAndAttachNote(title)
            : undefined
        }
        onClose={() => {
          setNotePickerOpen(false);
          setPendingInsertPoint(null);
        }}
      />
      </>
    );
  },
);

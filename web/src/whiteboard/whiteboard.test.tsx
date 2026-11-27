import { act, cleanup, createEvent, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createRef, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { MoteApi, PatchWhiteboardInput } from '../api/client';
import { WhiteboardEditorModal } from '../components/WhiteboardEditorModal';
import { DRAG_MIME_FOLDER, DRAG_MIME_NOTE, type NoteDetail, type WhiteboardRecord } from '../core';
import { MoteContext, type MoteContextValue } from '../hooks/moteContext';
import { buildWorkspaceData } from '../hooks/useWorkspaceData';
import {
  MAX_HISTORY_STEPS,
  NOTE_CARD_COMPACT_HEIGHT,
  NOTE_CARD_COMPACT_WIDTH,
  NOTE_CARD_EXPANDED_DEFAULT_HEIGHT,
  NOTE_CARD_EXPANDED_DEFAULT_WIDTH,
  WhiteboardCanvas,
  canRedo,
  canUndo,
  clampZoom,
  commitHistory,
  computeAlignmentGuides,
  createEmptyScene,
  createHistory,
  findNearestAnchor,
  fitViewportToScene,
  getConnectorPath,
  getElementsInsideFrame,
  getPenSvgPath,
  hitTestElements,
  normalizePenPoints,
  normalizeScene,
  pushHistory,
  redoHistory,
  replacePresent,
  resizeElement,
  sceneToSvgString,
  sceneToThumbnailSvg,
  screenToCanvas,
  snapToGrid,
  svgToDataUrl,
  syncBoundConnectors,
  translateElements,
  undoHistory,
  zoomAroundPoint,
  type ConnectorElement,
  type FrameElement,
  type NoteCardElement,
  type PenElement,
  type RectElement,
  type StickyElement,
  type WhiteboardCanvasHandle,
  type WhiteboardElement,
  type WhiteboardNoteItem,
  type WhiteboardScene,
} from './index';

afterEach(() => {
  cleanup();
});

function makeRect(id: string, x: number, y: number, w = 160, h = 100, text = ''): RectElement {
  return {
    id,
    type: 'rect',
    x,
    y,
    width: w,
    height: h,
    strokeColor: 'ink',
    fillColor: 'paper',
    strokeWidth: 2,
    strokeStyle: 'solid',
    opacity: 1,
    cornerRadius: 12,
    text,
  };
}

function makeArrow(
  id: string,
  start: { x: number; y: number },
  end: { x: number; y: number },
  overrides: Partial<ConnectorElement> = {},
): ConnectorElement {
  return {
    id,
    type: 'arrow',
    x: Math.min(start.x, end.x),
    y: Math.min(start.y, end.y),
    width: Math.max(1, Math.abs(end.x - start.x)),
    height: Math.max(1, Math.abs(end.y - start.y)),
    strokeColor: 'ink',
    fillColor: 'transparent',
    strokeWidth: 2,
    strokeStyle: 'solid',
    opacity: 1,
    startPoint: start,
    endPoint: end,
    startBinding: null,
    endBinding: null,
    routing: 'straight',
    label: '',
    startArrowhead: 'none',
    endArrowhead: 'arrow',
    ...overrides,
  };
}

describe('Whiteboard Geometry, Anchors & Frame Movement', () => {
  it('converts coordinates, clamps zoom (15%–400%), snaps to 16px grid, and fits viewport', () => {
    const rect = { left: 100, top: 50 };
    const vp = { x: 40, y: 20, zoom: 2 };
    const canvasPt = screenToCanvas({ x: 340, y: 270 }, vp, rect);
    expect(canvasPt).toEqual({ x: 100, y: 100 });

    const zoomed = zoomAroundPoint(vp, 5, { x: 340, y: 270 }, rect);
    expect(zoomed.zoom).toBe(4);
    expect(clampZoom(0.05)).toBe(0.15);
    expect(clampZoom(10)).toBe(4);

    // Cursor canvas point stays anchored after zooming around it
    const afterCanvas = screenToCanvas({ x: 340, y: 270 }, zoomed, rect);
    expect(afterCanvas.x).toBeCloseTo(100, 4);
    expect(afterCanvas.y).toBeCloseTo(100, 4);

    expect(snapToGrid(25, true)).toBe(32);
    expect(snapToGrid(25, false)).toBe(25);

    const fit = fitViewportToScene([makeRect('r1', 200, 300, 200, 100)], 1000, 600);
    expect(fit.zoom).toBeGreaterThanOrEqual(0.15);
    expect(fit.zoom).toBeLessThanOrEqual(1.25);
  });

  it('magnetically snaps connectors to anchors and keeps endpoints synchronized when nodes move or resize', () => {
    const r1 = makeRect('r1', 100, 100, 160, 80, '前端');
    const r2 = makeRect('r2', 420, 100, 160, 80, '后端');

    // Right anchor of r1 is (260, 140), left anchor of r2 is (420, 140)
    const startHit = findNearestAnchor({ x: 256, y: 143 }, [r1, r2], { threshold: 20 });
    expect(startHit?.elementId).toBe('r1');
    expect(startHit?.anchor).toBe('right');
    expect(startHit?.point).toEqual({ x: 260, y: 140 });

    const endHit = findNearestAnchor({ x: 423, y: 138 }, [r1, r2], { threshold: 20 });
    expect(endHit?.elementId).toBe('r2');
    expect(endHit?.anchor).toBe('left');

    const arrow = makeArrow('a1', startHit!.point, endHit!.point, {
      startBinding: { elementId: 'r1', anchor: 'right' },
      endBinding: { elementId: 'r2', anchor: 'left' },
      routing: 'curved',
      label: 'REST API',
    });

    // Moving r2 by (+80, +60) immediately updates arrow's endPoint!
    const moved = translateElements([r1, r2, arrow], new Set(['r2']), 80, 60);
    const updatedArrow = moved.find((e) => e.id === 'a1') as ConnectorElement;
    expect(updatedArrow.startPoint).toEqual({ x: 260, y: 140 });
    expect(updatedArrow.endPoint).toEqual({ x: 500, y: 200 });

    // Curved path generates cubic Bezier (`C`) with valid midpoint
    const byId = new Map(moved.map((e) => [e.id, e]));
    const geom = getConnectorPath(updatedArrow, byId);
    expect(geom.d).toContain('C ');
    expect(geom.midpoint.x).toBeGreaterThan(260);
    expect(geom.midpoint.x).toBeLessThan(500);

    // Deleting r1 clears dangling startBinding safely
    const afterDelete = syncBoundConnectors(moved.filter((e) => e.id !== 'r1'));
    const detachedArrow = afterDelete.find((e) => e.id === 'a1') as ConnectorElement;
    expect(detachedArrow.startBinding).toBeNull();
    expect(detachedArrow.endBinding?.elementId).toBe('r2');
  });

  it('drags frame together with nested elements and updates bound connectors', () => {
    const frame: FrameElement = {
      id: 'f1',
      type: 'frame',
      x: 50,
      y: 50,
      width: 300,
      height: 240,
      strokeColor: 'ink',
      fillColor: 'transparent',
      strokeWidth: 1.5,
      strokeStyle: 'solid',
      opacity: 1,
      title: '核心模块',
    };
    const insideRect = makeRect('inner', 100, 100, 120, 80);
    const outsideRect = makeRect('outer', 500, 100, 120, 80);
    const arrow = makeArrow('conn', { x: 220, y: 140 }, { x: 500, y: 140 }, {
      startBinding: { elementId: 'inner', anchor: 'right' },
      endBinding: { elementId: 'outer', anchor: 'left' },
    });

    expect(getElementsInsideFrame(frame, [frame, insideRect, outsideRect, arrow])).toEqual([
      'inner',
    ]);

    const translated = translateElements(
      [frame, insideRect, outsideRect, arrow],
      new Set(['f1']),
      40,
      25,
    );
    const fAfter = translated.find((e) => e.id === 'f1')!;
    const innerAfter = translated.find((e) => e.id === 'inner')!;
    const outerAfter = translated.find((e) => e.id === 'outer')!;
    const connAfter = translated.find((e) => e.id === 'conn') as ConnectorElement;

    expect(fAfter.x).toBe(90);
    expect(fAfter.y).toBe(75);
    expect(innerAfter.x).toBe(140);
    expect(innerAfter.y).toBe(125);
    expect(outerAfter.x).toBe(500);
    expect(connAfter.startPoint).toEqual({ x: 260, y: 165 });
    expect(connAfter.endPoint).toEqual({ x: 500, y: 140 });
  });

  it('supports 8-handle proportional resize, alignment guides, hit-testing, and perfect-freehand ink paths', () => {
    const r = makeRect('r1', 0, 0, 200, 100);
    const resized = resizeElement(r, 'se', { x: 100, y: 20 }, { keepAspect: true });
    expect(resized.width).toBe(300);
    expect(resized.height).toBeCloseTo(150, 3);

    const r2 = makeRect('r2', 300, 200, 120, 80);
    const align = computeAlignmentGuides({ x: 297, y: 50, width: 120, height: 60 }, [r2], 6);
    expect(align.snapDx).toBe(3);
    expect(align.guides.some((g) => g.orientation === 'vertical' && g.position === 300)).toBe(true);

    const hit = hitTestElements({ x: 350, y: 240 }, [r, r2]);
    expect(hit?.id).toBe('r2');

    // Pressure-sensitive freehand stroke via MIT perfect-freehand
    const norm = normalizePenPoints([
      [10, 10, 0.3],
      [25, 18, 0.7],
      [50, 26, 0.9],
      [80, 20, 0.4],
    ]);
    expect(norm.x).toBe(10);
    expect(norm.y).toBe(10);
    expect(norm.width).toBe(70);
    const pathD = getPenSvgPath(norm.points, 3);
    expect(pathD.startsWith('M ')).toBe(true);
    expect(pathD.endsWith('Z')).toBe(true);
  });
});

describe('Whiteboard Undo/Redo History Stack', () => {
  it('supports undo, redo, gesture commit merging, and enforces 100-step max capacity', () => {
    let h = createHistory<string[]>(['init']);
    expect(canUndo(h)).toBe(false);
    expect(canRedo(h)).toBe(false);

    // Multi-frame drag replaced live, then committed as a single step
    const base = h.present;
    h = replacePresent(h, ['drag-frame-1']);
    h = replacePresent(h, ['drag-frame-2']);
    h = commitHistory(h, base, ['drag-final']);
    expect(h.past).toEqual([['init']]);
    expect(h.present).toEqual(['drag-final']);

    h = undoHistory(h);
    expect(h.present).toEqual(['init']);
    expect(canRedo(h)).toBe(true);

    h = redoHistory(h);
    expect(h.present).toEqual(['drag-final']);

    // Enforce 100-step cap
    for (let i = 0; i < 120; i += 1) {
      h = pushHistory(h, [`step-${i}`]);
    }
    expect(h.past.length).toBe(MAX_HISTORY_STEPS);
    expect(h.present).toEqual(['step-119']);
  });
});

describe('Whiteboard Pure SVG Export & Normalization', () => {
  it('renders all 9 element types safely in light/dark themes and escapes XML/XSS payloads', () => {
    const sticky: StickyElement = {
      id: 'st1',
      type: 'sticky',
      x: 40,
      y: 40,
      width: 180,
      height: 140,
      strokeColor: 'ink',
      fillColor: 'paper',
      strokeWidth: 1,
      strokeStyle: 'solid',
      opacity: 1,
      tone: 'mint',
      text: '<script>alert(1)</script> & 思路便签',
    };
    const pen: PenElement = {
      id: 'pen1',
      type: 'pen',
      x: 60,
      y: 220,
      width: 90,
      height: 40,
      strokeColor: '#336df4',
      fillColor: 'transparent',
      strokeWidth: 3,
      strokeStyle: 'solid',
      opacity: 1,
      points: [
        [0, 0, 0.4],
        [45, 20, 0.8],
        [90, 40, 0.5],
      ],
    };
    const noteCard: NoteCardElement = {
      id: 'nc1',
      type: 'noteCard',
      x: 300,
      y: 40,
      width: 260,
      height: 140,
      strokeColor: 'ink',
      fillColor: 'paper',
      strokeWidth: 1,
      strokeStyle: 'solid',
      opacity: 1,
      noteId: 'n-arch',
      title: '旧标题',
      folderPath: '研发/架构',
      excerpt: '原始摘要',
    };
    const arrow = makeArrow('a1', { x: 220, y: 110 }, { x: 300, y: 110 }, {
      startBinding: { elementId: 'st1', anchor: 'right' },
      endBinding: { elementId: 'nc1', anchor: 'left' },
      routing: 'curved',
      label: '关联',
    });

    const elements: WhiteboardElement[] = [
      makeRect('r1', 40, 300, 140, 80, '网关'),
      { ...makeRect('e1', 220, 300, 120, 80, '服务'), type: 'ellipse' },
      { ...makeRect('d1', 380, 300, 120, 80, '判断'), type: 'diamond' },
      sticky,
      pen,
      noteCard,
      arrow,
    ];
    const scene: WhiteboardScene = {
      version: 1,
      viewport: { x: 0, y: 0, zoom: 1 },
      elements,
    };

    const notesById = new Map<string, WhiteboardNoteItem>([
      [
        'n-arch',
        {
          id: 'n-arch',
          title: '实时更新的架构笔记',
          folderPath: '研发/核心',
          excerpt: '使用本地 SQLite 与 CAS 媒体存储',
          updatedAt: Date.now(),
        },
      ],
    ]);

    const lightSvg = sceneToSvgString(scene, { theme: 'light', notesById });
    expect(lightSvg.startsWith('<svg xmlns="http://www.w3.org/2000/svg"')).toBe(true);
    expect(lightSvg).not.toContain('<script>');
    expect(lightSvg).toContain('&lt;script&gt;alert(1)&lt;/');
    expect(lightSvg).toContain('script&gt; &amp; 思路便签');
    expect(lightSvg).toContain('实时更新的架构笔记');
    expect(lightSvg).toContain('研发/核心');
    expect(lightSvg).toContain('关联');

    const darkSvg = sceneToSvgString(scene, { theme: 'dark', notesById });
    expect(darkSvg).toContain('#161617');
    expect(darkSvg).toContain('#ececed');

    const thumb = sceneToThumbnailSvg(scene, notesById);
    expect(thumb.startsWith('<svg ')).toBe(true);
    expect(svgToDataUrl(thumb).startsWith('data:image/svg+xml;charset=utf-8,')).toBe(true);
    expect(sceneToThumbnailSvg(createEmptyScene())).toBe('');

    // Scene normalization gracefully handles JSON strings and malformed input
    expect(normalizeScene(JSON.stringify(scene)).elements).toHaveLength(elements.length);
    expect(normalizeScene('not-json').elements).toEqual([]);
  });
});

describe('WhiteboardCanvas Interactive Component & Shortcut Guards', () => {
  it('switches tools via single-key shortcuts when idle, suppresses them in inputs, and jumps from NoteCard', () => {
    const onOpenNote = vi.fn();
    const noteCard: NoteCardElement = {
      id: 'nc-1',
      type: 'noteCard',
      x: 120,
      y: 120,
      width: 260,
      height: 140,
      strokeColor: 'ink',
      fillColor: 'paper',
      strokeWidth: 1,
      strokeStyle: 'solid',
      opacity: 1,
      noteId: 'note-42',
      title: '系统架构设计',
      folderPath: '研发',
      excerpt: '无限画布与笔记双向融合',
    };
    const scene: WhiteboardScene = {
      version: 1,
      viewport: { x: 0, y: 0, zoom: 1 },
      elements: [noteCard],
    };

    render(
      <div>
        <input data-testid="external-input" />
        <div style={{ width: 960, height: 640 }}>
          <WhiteboardCanvas
            whiteboardId="wb-1"
            initialScene={scene}
            notes={[
              {
                id: 'note-42',
                title: '系统架构设计',
                folderPath: '研发',
                excerpt: '无限画布与笔记双向融合',
                updatedAt: Date.now(),
              },
            ]}
            onOpenNote={onOpenNote}
          />
        </div>
      </div>,
    );

    // Pressing 'r' switches to rect tool
    fireEvent.keyDown(window, { key: 'r' });
    expect(screen.getByTestId('wb-tool-rect').getAttribute('data-active')).toBe('true');

    // Focus external input -> pressing 'p' MUST NOT switch tool!
    const input = screen.getByTestId('external-input');
    input.focus();
    fireEvent.keyDown(input, { key: 'p' });
    expect(screen.getByTestId('wb-tool-rect').getAttribute('data-active')).toBe('true');
    expect(screen.getByTestId('wb-tool-pen').getAttribute('data-active')).toBe('false');

    // Clicking top-right ↗ button on NoteCard jumps directly to linked Mote note
    fireEvent.click(screen.getByTestId('wb-notecard-jump-note-42'));
    expect(onOpenNote).toHaveBeenCalledWith('note-42');
  });

  it('isolates real pointerDown + click events on toolbar, property bar, context menu, and note picker from canvas capture', () => {
    const sticky: StickyElement = {
      id: 'st-1',
      type: 'sticky',
      x: 100,
      y: 100,
      width: 180,
      height: 150,
      strokeColor: 'ink',
      fillColor: 'paper',
      strokeWidth: 1,
      strokeStyle: 'solid',
      opacity: 1,
      tone: 'sun',
      text: '待评审想法',
    };
    const scene: WhiteboardScene = {
      version: 1,
      viewport: { x: 0, y: 0, zoom: 1 },
      elements: [sticky],
    };

    const { container } = render(
      <div style={{ width: 960, height: 640 }}>
        <WhiteboardCanvas
          whiteboardId="wb-overlay-isolation"
          initialScene={scene}
          notes={[
            {
              id: 'note-7',
              title: '评审纪要',
              folderPath: '产品',
              excerpt: '核心架构结论',
              updatedAt: Date.now(),
            },
          ]}
        />
      </div>,
    );

    const canvas = screen.getByTestId('whiteboard-canvas');
    // Provide predictable bounding rect in jsdom
    vi.spyOn(canvas, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      width: 960,
      height: 640,
      right: 960,
      bottom: 640,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    const countElements = () => container.querySelectorAll('[data-wb-id]').length;
    expect(countElements()).toBe(1);

    // 1) Real pointerDown + click on Rect tool, then Ellipse tool — switches cleanly without creating extra shapes!
    const rectBtn = screen.getByTestId('wb-tool-rect');
    fireEvent.pointerDown(rectBtn, { button: 0, pointerId: 1 });
    fireEvent.click(rectBtn);
    expect(rectBtn.getAttribute('data-active')).toBe('true');
    expect(countElements()).toBe(1);

    const ellipseBtn = screen.getByTestId('wb-tool-ellipse');
    fireEvent.pointerDown(ellipseBtn, { button: 0, pointerId: 2 });
    fireEvent.click(ellipseBtn);
    expect(ellipseBtn.getAttribute('data-active')).toBe('true');
    expect(countElements()).toBe(1);

    // 2) Switch back to Select, select sticky note, click Mint swatch on PropertyBar with pointerDown + click
    const selectBtn = screen.getByTestId('wb-tool-select');
    fireEvent.pointerDown(selectBtn, { button: 0, pointerId: 3 });
    fireEvent.click(selectBtn);

    fireEvent.pointerDown(canvas, { button: 0, clientX: 160, clientY: 160, pointerId: 4 });
    fireEvent.pointerUp(canvas, { button: 0, clientX: 160, clientY: 160, pointerId: 4 });

    const mintSwatch = screen.getByRole('button', { name: '便签色 薄荷' });
    fireEvent.pointerDown(mintSwatch, { button: 0, pointerId: 5 });
    fireEvent.click(mintSwatch);

    const stickyNode = container.querySelector('[data-wb-id="st-1"]') as HTMLElement;
    expect(stickyNode.style.backgroundColor).toBe('rgb(223, 245, 232)'); // #dff5e8 mint
    // Property bar remains open (sticky was NOT deselected by pointerDown!)
    expect(screen.getByTestId('whiteboard-property-bar')).toBeTruthy();

    // 3) Right-click sticky -> pointerDown + mouseDown + click "创建副本" creates a duplicate!
    fireEvent.contextMenu(canvas, { clientX: 160, clientY: 160 });
    const dupItem = screen.getByTestId('wb-ctx-duplicate');
    fireEvent.pointerDown(dupItem, { button: 0, pointerId: 6 });
    fireEvent.mouseDown(dupItem, { button: 0 });
    fireEvent.click(dupItem);
    expect(countElements()).toBe(2);

    // 4) Open NoteCardPickerModal -> pointerDown + click note option inserts NoteCard cleanly!
    const noteCardBtn = screen.getByTestId('wb-tool-noteCard');
    fireEvent.pointerDown(noteCardBtn, { button: 0, pointerId: 7 });
    fireEvent.click(noteCardBtn);
    const noteOption = screen.getByTestId('whiteboard-notecard-option-note-7');
    fireEvent.pointerDown(noteOption, { button: 0, pointerId: 8 });
    fireEvent.click(noteOption);
    expect(screen.getByTestId('wb-notecard-note-7')).toBeTruthy();
    expect(countElements()).toBe(3);
  });

  it('keeps WhiteboardEditorModal canvas mounted and preserves drawn elements across autosave and parent re-renders', async () => {
    let storedWb: WhiteboardRecord = {
      id: 'wb-modal-1',
      folder_id: null,
      title: '内嵌架构图',
      scene_json: { version: 1, viewport: { x: 0, y: 0, zoom: 1 }, elements: [] },
      thumbnail_svg: '',
      pinned: false,
      is_embedded: true,
      element_count: 0,
      created_at: 1000,
      updated_at: 1000,
      deleted_at: null,
    };
    const getWhiteboard = vi.fn(async () => structuredClone(storedWb));
    const patchWhiteboard = vi.fn(async (_id: string, input: PatchWhiteboardInput) => {
      if (input.scene_json) {
        storedWb = {
          ...storedWb,
          scene_json: structuredClone(input.scene_json),
          thumbnail_svg: input.thumbnail_svg ?? storedWb.thumbnail_svg,
          element_count: Array.isArray(input.scene_json.elements)
            ? input.scene_json.elements.length
            : 0,
          updated_at: Date.now(),
        };
      }
      return structuredClone(storedWb);
    });

    const mockApi = {
      baseUrl: '',
      getWhiteboard,
      patchWhiteboard,
      getBlobUrl: (sha: string) => `/api/v1/blobs/${sha}`,
      uploadBlob: vi.fn(),
    } as unknown as MoteApi;

    const ctxValue: MoteContextValue = {
      api: mockApi,
      meta: null,
      desktopSettings: {
        quicknote_hotkey: 'Alt+Space',
        hide_on_close: true,
        auto_localize_images: true,
      },
      refreshDesktopSettings: vi.fn(async () => {}),
      updateDesktopSettings: vi.fn(async (p) => ({
        quicknote_hotkey: p.quicknote_hotkey ?? 'Alt+Space',
        hide_on_close: p.hide_on_close ?? true,
        auto_localize_images: p.auto_localize_images ?? true,
      })),
      isDesktop: false,
      isQuickNote: false,
      refreshWorkspace: vi.fn(async () => {}),
      markLocalNoteWrite: vi.fn(),
      isRecentLocalNoteWrite: () => false,
      markLocalWhiteboardWrite: vi.fn(),
      isRecentLocalWhiteboardWrite: () => false,
      lastEvent: null,
      eventVersion: 0,
      pushToast: vi.fn(),
      dismissToast: vi.fn(),
    };

    const workspace = buildWorkspaceData({
      folders: [],
      databases: [],
      property_definitions: [],
      views: [],
      notes: [],
      property_values: [],
      tags: [],
      templates: [],
      whiteboards: [],
    });

    // Harness intentionally passes fresh inline callbacks & triggers parent re-renders on save!
    function ParentHarness() {
      const [renderTick, setRenderTick] = useState(0);
      const [savedCount, setSavedCount] = useState(0);
      return (
        <MoteContext.Provider value={ctxValue}>
          <button
            type="button"
            data-testid="force-parent-rerender"
            onClick={() => setRenderTick((t) => t + 1)}
          >
            tick:{renderTick}/saved:{savedCount}
          </button>
          <WhiteboardEditorModal
            whiteboardId="wb-modal-1"
            initialTitle={`内嵌架构图-${renderTick}`}
            workspace={workspace}
            onTitleChange={() => {}}
            onSaved={(rec) => setSavedCount(rec.element_count)}
            onClose={() => {}}
          />
        </MoteContext.Provider>
      );
    }

    const { container } = render(<ParentHarness />);
    const canvasBefore = await screen.findByTestId('whiteboard-canvas');
    expect(getWhiteboard).toHaveBeenCalledTimes(1);

    vi.spyOn(canvasBefore, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      width: 960,
      height: 640,
      right: 960,
      bottom: 640,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    // Draw a rectangle via tool dock + canvas pointer gesture
    const rectBtn = screen.getByTestId('wb-tool-rect');
    fireEvent.pointerDown(rectBtn, { button: 0, pointerId: 1 });
    fireEvent.click(rectBtn);
    fireEvent.pointerDown(canvasBefore, { button: 0, clientX: 200, clientY: 200, pointerId: 2 });
    fireEvent.pointerMove(canvasBefore, { button: 0, clientX: 360, clientY: 310, pointerId: 2 });
    fireEvent.pointerUp(canvasBefore, { button: 0, clientX: 360, clientY: 310, pointerId: 2 });

    expect(container.querySelectorAll('[data-wb-id]').length).toBe(1);

    // Force parent re-render while autosave timer is pending
    fireEvent.click(screen.getByTestId('force-parent-rerender'));
    expect(screen.getByTestId('whiteboard-canvas')).toBe(canvasBefore);
    expect(container.querySelectorAll('[data-wb-id]').length).toBe(1);

    // Wait for 600ms debounced autosave to complete and trigger parent setSavedCount re-render
    await waitFor(
      () => {
        expect(patchWhiteboard).toHaveBeenCalledTimes(1);
        expect(screen.getByTestId('force-parent-rerender').textContent).toContain('saved:1');
      },
      { timeout: 2000 },
    );

    // Canvas DOM node MUST be the exact same mounted instance and still hold the drawn element!
    await act(async () => {
      await new Promise((r) => setTimeout(r, 80));
    });
    expect(screen.getByTestId('whiteboard-canvas')).toBe(canvasBefore);
    expect(getWhiteboard).toHaveBeenCalledTimes(1);
    expect(container.querySelectorAll('[data-wb-id]').length).toBe(1);
  });
});

describe('Whiteboard First-Class Note Attachment (Drag & Drop, Compact↔Expanded, Picker & Context Menu)', () => {
  function mockCanvasRect(canvas: HTMLElement) {
    vi.spyOn(canvas, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      width: 960,
      height: 640,
      right: 960,
      bottom: 640,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
  }

  function makeDataTransfer(entries: Record<string, string>) {
    const types = Object.keys(entries);
    return {
      types,
      files: [],
      dropEffect: 'none',
      getData: (mime: string) => entries[mime] ?? '',
    };
  }

  function dispatchDragEvent(
    target: HTMLElement,
    kind: 'dragOver' | 'drop',
    entries: Record<string, string>,
    clientX: number,
    clientY: number,
  ) {
    const dt = makeDataTransfer(entries);
    const ev = createEvent[kind](target);
    Object.defineProperties(ev, {
      dataTransfer: { value: dt },
      clientX: { value: clientX },
      clientY: { value: clientY },
    });
    fireEvent(target, ev);
  }

  it('supports drag-and-drop attach of a single note and an entire folder (with 2-column Frame & 12-note cap)', () => {
    const onNotify = vi.fn();
    const canvasRef = createRef<WhiteboardCanvasHandle>();
    const manyNotes: WhiteboardNoteItem[] = Array.from({ length: 14 }, (_, idx) => ({
      id: `n-${idx + 1}`,
      title: `专题笔记 ${idx + 1}`,
      excerpt: `第 ${idx + 1} 篇内容摘要`,
      folderPath: '架构专题',
      folderId: 'f-arch',
      tags: ['架构', '核心'],
      updatedAt: 1700000000000 + idx * 1000,
    }));
    const folderNotesMap = new Map<string, WhiteboardNoteItem[]>([['f-arch', manyNotes]]);

    render(
      <div style={{ width: 960, height: 640 }}>
        <WhiteboardCanvas
          ref={canvasRef}
          whiteboardId="wb-dnd"
          initialScene={createEmptyScene()}
          notes={manyNotes}
          folders={[{ id: 'f-arch', name: '架构专题', path: '架构专题' }]}
          folderNotesMap={folderNotesMap}
          onNotify={onNotify}
        />
      </div>,
    );

    const canvas = screen.getByTestId('whiteboard-canvas');
    mockCanvasRect(canvas);

    // 1) Drag single note over canvas -> shows Quiet hint pill -> drop inserts 280x160 compact NoteCard
    dispatchDragEvent(canvas, 'dragOver', { [DRAG_MIME_NOTE]: 'n-1' }, 300, 220);
    expect(screen.getByTestId('wb-drop-hint').textContent).toContain('松开将笔记附加到此处');

    dispatchDragEvent(canvas, 'drop', { [DRAG_MIME_NOTE]: 'n-1' }, 300, 220);
    expect(screen.queryByTestId('wb-drop-hint')).toBeNull();

    const sceneAfterNote = canvasRef.current!.getScene();
    expect(sceneAfterNote.elements).toHaveLength(1);
    const droppedCard = sceneAfterNote.elements[0] as NoteCardElement;
    expect(droppedCard.type).toBe('noteCard');
    expect(droppedCard.noteId).toBe('n-1');
    expect(droppedCard.width).toBe(NOTE_CARD_COMPACT_WIDTH);
    expect(droppedCard.height).toBe(NOTE_CARD_COMPACT_HEIGHT);
    expect(droppedCard.x).toBe(300 - NOTE_CARD_COMPACT_WIDTH / 2);
    expect(droppedCard.y).toBe(220 - NOTE_CARD_COMPACT_HEIGHT / 2);

    // 2) Drag entire folder (14 active notes) to open area -> shows folder hint -> drop creates named Frame + 12 NoteCards in 2 cols
    dispatchDragEvent(canvas, 'dragOver', { [DRAG_MIME_FOLDER]: 'f-arch' }, 1400, 600);
    expect(screen.getByTestId('wb-drop-hint').textContent).toContain('松开将目录内笔记附加到此处');

    dispatchDragEvent(canvas, 'drop', { [DRAG_MIME_FOLDER]: 'f-arch' }, 1400, 600);
    const sceneAfterFolder = canvasRef.current!.getScene();
    // 1 previous noteCard + 1 Frame + 12 NoteCards (capped from 14) = 14 elements
    expect(sceneAfterFolder.elements).toHaveLength(14);
    const frame = sceneAfterFolder.elements.find((e) => e.type === 'frame') as FrameElement;
    expect(frame).toBeTruthy();
    expect(frame.title).toBe('架构专题');

    const insideIds = getElementsInsideFrame(frame, sceneAfterFolder.elements);
    expect(insideIds).toHaveLength(12);
    expect(onNotify).toHaveBeenCalledWith(expect.stringContaining('共 14 篇笔记'), 'info');
  });

  it('supports batch multi-select attach, attached badge, and "+ 新建笔记并附加" in NoteCardPickerModal', async () => {
    const canvasRef = createRef<WhiteboardCanvasHandle>();
    const notes: WhiteboardNoteItem[] = [
      {
        id: 'n-existing',
        title: '已有笔记',
        excerpt: '已在画布上的文档',
        folderPath: '研发',
        tags: ['设计'],
        updatedAt: Date.now(),
      },
      {
        id: 'n-2',
        title: '第二篇笔记',
        excerpt: '待批量附加',
        folderPath: '研发',
        updatedAt: Date.now() - 1000,
      },
      {
        id: 'n-3',
        title: '第三篇笔记',
        excerpt: '待批量附加 2',
        folderPath: '产品',
        updatedAt: Date.now() - 2000,
      },
    ];
    const onCreateNoteForAttach = vi.fn(async (title?: string): Promise<WhiteboardNoteItem> => ({
      id: 'n-created',
      title: title || '无标题',
      excerpt: '',
      folderPath: '',
      updatedAt: Date.now(),
    }));

    const existingCard: NoteCardElement = {
      id: 'nc-existing',
      type: 'noteCard',
      x: 40,
      y: 40,
      width: NOTE_CARD_COMPACT_WIDTH,
      height: NOTE_CARD_COMPACT_HEIGHT,
      strokeColor: 'ink',
      fillColor: 'paper',
      strokeWidth: 1,
      strokeStyle: 'solid',
      opacity: 1,
      noteId: 'n-existing',
      title: '已有笔记',
      folderPath: '研发',
      excerpt: '已在画布上的文档',
      displayMode: 'compact',
    };

    render(
      <div style={{ width: 960, height: 640 }}>
        <WhiteboardCanvas
          ref={canvasRef}
          whiteboardId="wb-picker"
          initialScene={{ version: 1, viewport: { x: 0, y: 0, zoom: 1 }, elements: [existingCard] }}
          notes={notes}
          onCreateNoteForAttach={onCreateNoteForAttach}
        />
      </div>,
    );

    // Open picker imperatively (same path as topbar "附加笔记" button)
    act(() => {
      canvasRef.current!.openNotePicker();
    });
    expect(screen.getByTestId('whiteboard-notecard-picker')).toBeTruthy();
    // Already-attached badge is shown for n-existing
    expect(screen.getByTestId('wb-picker-attached-badge-n-existing').textContent).toContain('已附加');

    // Multi-select n-2 and n-3 via checkboxes -> batch attach 2 cards in grid without overlap
    fireEvent.click(screen.getByTestId('whiteboard-notecard-check-n-2'));
    fireEvent.click(screen.getByTestId('whiteboard-notecard-check-n-3'));
    const batchBtn = screen.getByTestId('whiteboard-notecard-batch-attach');
    expect(batchBtn.textContent).toContain('批量附加 2 篇笔记');
    fireEvent.click(batchBtn);

    const afterBatch = canvasRef.current!.getScene().elements.filter((e) => e.type === 'noteCard') as NoteCardElement[];
    expect(afterBatch).toHaveLength(3);
    const c2 = afterBatch.find((c) => c.noteId === 'n-2')!;
    const c3 = afterBatch.find((c) => c.noteId === 'n-3')!;
    expect(c2.x).not.toBe(c3.x); // laid out side-by-side without overlap

    // Re-open picker, type a fresh title, click "+ 新建「...」并附加到白板"
    act(() => {
      canvasRef.current!.openNotePicker();
    });
    const searchInput = screen.getByTestId('whiteboard-notecard-search-input');
    fireEvent.change(searchInput, { target: { value: '全新头脑风暴' } });
    const createBtn = screen.getByTestId('whiteboard-notecard-create-attach');
    expect(createBtn.textContent).toContain('新建「全新头脑风暴」并附加到白板');
    fireEvent.click(createBtn);

    await waitFor(() => {
      expect(onCreateNoteForAttach).toHaveBeenCalledWith('全新头脑风暴');
      const cards = canvasRef.current!.getScene().elements.filter((e) => e.type === 'noteCard') as NoteCardElement[];
      const created = cards.find((c) => c.noteId === 'n-created');
      expect(created).toBeTruthy();
      expect(created?.displayMode).toBe('expanded');
    });
  });

  it('opens blank-canvas right-click context menu to attach existing or create new note at cursor position', async () => {
    const canvasRef = createRef<WhiteboardCanvasHandle>();
    const onCreateNoteForAttach = vi.fn(async (): Promise<WhiteboardNoteItem> => ({
      id: 'n-ctx-new',
      title: '右键新建笔记',
      excerpt: '',
      folderPath: '',
      updatedAt: Date.now(),
    }));
    const notes: WhiteboardNoteItem[] = [
      {
        id: 'n-ctx-existing',
        title: '待附加文档',
        excerpt: '摘要',
        folderPath: '',
        updatedAt: Date.now(),
      },
    ];

    render(
      <div style={{ width: 960, height: 640 }}>
        <WhiteboardCanvas
          ref={canvasRef}
          whiteboardId="wb-blank-ctx"
          initialScene={createEmptyScene()}
          notes={notes}
          onCreateNoteForAttach={onCreateNoteForAttach}
        />
      </div>,
    );

    const canvas = screen.getByTestId('whiteboard-canvas');
    mockCanvasRect(canvas);

    // 1) Right-click blank area -> "附加已有笔记到此处…" -> pick note -> inserted at right-click coordinate!
    fireEvent.contextMenu(canvas, { clientX: 400, clientY: 300 });
    expect(screen.getByTestId('whiteboard-canvas-context-menu')).toBeTruthy();
    fireEvent.click(screen.getByTestId('wb-ctx-attach-note'));
    fireEvent.click(screen.getByTestId('whiteboard-notecard-option-n-ctx-existing'));

    const inserted = canvasRef.current!.getScene().elements[0] as NoteCardElement;
    expect(inserted.noteId).toBe('n-ctx-existing');
    expect(inserted.x).toBe(400 - NOTE_CARD_COMPACT_WIDTH / 2);
    expect(inserted.y).toBe(300 - NOTE_CARD_COMPACT_HEIGHT / 2);

    // 2) Right-click another blank coordinate -> "新建笔记并附加到此处"
    fireEvent.contextMenu(canvas, { clientX: 700, clientY: 450 });
    fireEvent.click(screen.getByTestId('wb-ctx-create-note'));

    await waitFor(() => {
      expect(onCreateNoteForAttach).toHaveBeenCalledTimes(1);
      const cards = canvasRef.current!.getScene().elements as NoteCardElement[];
      const created = cards.find((c) => c.noteId === 'n-ctx-new');
      expect(created).toBeTruthy();
      expect(created?.displayMode).toBe('expanded');
      expect(created?.x).toBe(700 - NOTE_CARD_EXPANDED_DEFAULT_WIDTH / 2);
      expect(created?.y).toBe(450 - NOTE_CARD_EXPANDED_DEFAULT_HEIGHT / 2);
    });
  });

  it('toggles NoteCard compact ↔ expanded with size memory, renders live NoteEditor, isolates events/shortcuts, and exports cleanly', async () => {
    const canvasRef = createRef<WhiteboardCanvasHandle>();
    const onOpenNote = vi.fn();
    const onUpdateNoteContent = vi.fn();
    const fetchNoteDetail = vi.fn(async (noteId: string): Promise<NoteDetail> => ({
      id: noteId,
      folder_id: null,
      database_id: null,
      title: '深度研究笔记',
      excerpt: '初始研究段落',
      plain_text: '初始研究段落',
      content_json: {
        type: 'doc',
        content: [{ type: 'paragraph', content: [{ type: 'text', text: '初始研究段落' }] }],
      },
      cover_blob_hash: '',
      pinned: false,
      tags: ['研究', '架构', '重点', '隐藏第四枚'],
      created_at: 100,
      updated_at: 200,
      deleted_at: null,
    }));

    const noteCard: NoteCardElement = {
      id: 'nc-live-1',
      type: 'noteCard',
      x: 100,
      y: 100,
      width: NOTE_CARD_COMPACT_WIDTH,
      height: NOTE_CARD_COMPACT_HEIGHT,
      strokeColor: 'ink',
      fillColor: 'paper',
      strokeWidth: 1,
      strokeStyle: 'solid',
      opacity: 1,
      noteId: 'note-live',
      title: '深度研究笔记',
      folderPath: '研究/专题',
      excerpt: '初始研究段落',
      displayMode: 'compact',
    };

    const noteItem: WhiteboardNoteItem = {
      id: 'note-live',
      title: '深度研究笔记',
      excerpt: '初始研究段落',
      folderPath: '研究/专题',
      tags: ['研究', '架构', '重点', '隐藏第四枚'],
      updatedAt: 200,
    };

    render(
      <div style={{ width: 960, height: 640 }}>
        <WhiteboardCanvas
          ref={canvasRef}
          whiteboardId="wb-live-card"
          initialScene={{ version: 1, viewport: { x: 0, y: 0, zoom: 1 }, elements: [noteCard] }}
          notes={[noteItem]}
          onOpenNote={onOpenNote}
          fetchNoteDetail={fetchNoteDetail}
          onUpdateNoteContent={onUpdateNoteContent}
        />
      </div>,
    );

    const canvas = screen.getByTestId('whiteboard-canvas');
    mockCanvasRect(canvas);

    // Compact mode renders at most 3 tag micro-badges + "+1"
    expect(screen.getByTestId('wb-notecard-tag-研究')).toBeTruthy();
    expect(screen.getByTestId('wb-notecard-tag-架构')).toBeTruthy();
    expect(screen.getByTestId('wb-notecard-tag-重点')).toBeTruthy();
    expect(screen.queryByTestId('wb-notecard-tag-隐藏第四枚')).toBeNull();

    // 1) Click Expand button -> smoothly expands to 420x360 and loads NoteDetail into real NoteEditor
    fireEvent.click(screen.getByTestId('wb-notecard-toggle-nc-live-1'));
    expect(fetchNoteDetail).toHaveBeenCalledWith('note-live');

    const expandedCard = canvasRef.current!.getScene().elements[0] as NoteCardElement;
    expect(expandedCard.displayMode).toBe('expanded');
    expect(expandedCard.width).toBe(NOTE_CARD_EXPANDED_DEFAULT_WIDTH);
    expect(expandedCard.height).toBe(NOTE_CARD_EXPANDED_DEFAULT_HEIGHT);

    const editorZone = await screen.findByTestId('wb-notecard-editor-note-live');
    await waitFor(() => {
      expect(editorZone.textContent).toContain('初始研究段落');
    });

    // 2) Event isolation: pointerDown + doubleClick inside expanded editor MUST NOT open full note or drag card
    fireEvent.pointerDown(editorZone, { button: 0, clientX: 200, clientY: 220, pointerId: 1 });
    fireEvent.doubleClick(editorZone, { clientX: 200, clientY: 220 });
    expect(onOpenNote).not.toHaveBeenCalled();

    // PropertyBar appears for selected NoteCard with Compact/Expanded toggle & border accent tones
    expect(screen.getByTestId('wb-prop-notecard-compact')).toBeTruthy();
    expect(screen.getByTestId('wb-prop-notecard-expanded')).toBeTruthy();
    expect(screen.getByTestId('wb-prop-notecard-open')).toBeTruthy();

    // 3) Keyboard isolation: typing 'r', 's', 'Delete' inside ProseMirror editor MUST NOT switch tools or delete card!
    const pm = editorZone.querySelector('.mote-prosemirror') as HTMLElement;
    expect(pm).toBeTruthy();
    act(() => {
      pm.focus();
    });
    fireEvent.keyDown(pm, { key: 'r' });
    fireEvent.keyDown(pm, { key: 's' });
    fireEvent.keyDown(pm, { key: 'Delete' });
    expect(screen.getByTestId('wb-tool-select').getAttribute('data-active')).toBe('true');
    expect(canvasRef.current!.getScene().elements).toHaveLength(1);

    // 3b) Editing inside the expanded NoteEditor fires onUpdateNoteContent and updates compact preview
    const pasteEv = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent;
    Object.defineProperty(pasteEv, 'clipboardData', {
      value: {
        getData: (type: string) => (type === 'text/plain' ? ' · 卡片内实时补充' : ''),
        types: ['text/plain'],
        files: [],
        items: [],
      },
    });
    act(() => {
      pm.dispatchEvent(pasteEv);
    });
    await waitFor(() => {
      expect(onUpdateNoteContent).toHaveBeenCalledWith(
        'note-live',
        expect.objectContaining({
          plain_text: expect.stringContaining('卡片内实时补充'),
        }),
      );
    });

    // 4) Wheel isolation: normal wheel over editor does NOT pan/zoom canvas; Cmd+wheel DOES zoom canvas!
    const vpBefore = canvasRef.current!.getScene().viewport;
    fireEvent.wheel(editorZone, { deltaY: 120, clientX: 200, clientY: 220 });
    expect(screen.getByTestId('wb-zoom-percent').textContent).toBe(`${Math.round(vpBefore.zoom * 100)}%`);
    fireEvent.wheel(editorZone, { deltaY: -120, metaKey: true, clientX: 200, clientY: 220 });
    expect(screen.getByTestId('wb-zoom-percent').textContent).not.toBe('100%');

    // 5) Export SVG renders expanded noteCard with tags & clipPath cleanly
    const expandedSvg = sceneToSvgString(canvasRef.current!.getScene(), {
      theme: 'light',
      notesById: new Map([['note-live', noteItem]]),
    });
    expect(expandedSvg).toContain('clipPath');
    expect(expandedSvg).toContain('#研究');
    expect(expandedSvg).toContain('深度研究笔记');

    // 6) Toggle back to compact via PropertyBar -> restores remembered 280x160 size!
    fireEvent.click(screen.getByTestId('wb-prop-notecard-compact'));
    const collapsed = canvasRef.current!.getScene().elements[0] as NoteCardElement;
    expect(collapsed.displayMode).toBe('compact');
    expect(collapsed.width).toBe(NOTE_CARD_COMPACT_WIDTH);
    expect(collapsed.height).toBe(NOTE_CARD_COMPACT_HEIGHT);
  });

  it('passes pointer events through expanded NoteCard body when arrow/drawing/hand tool or Space is active, and auto-offsets overlapping cards on picker attach', async () => {
    const canvasRef = createRef<WhiteboardCanvasHandle>();
    const notes: WhiteboardNoteItem[] = [
      {
        id: 'n-center-1',
        title: '中心卡片 1',
        excerpt: '第一张展开卡',
        folderPath: '',
        updatedAt: Date.now(),
      },
      {
        id: 'n-center-2',
        title: '中心卡片 2',
        excerpt: '第二张避免重叠',
        folderPath: '',
        updatedAt: Date.now() - 1000,
      },
    ];
    const initialExpanded: NoteCardElement = {
      id: 'nc-exp-1',
      type: 'noteCard',
      x: 480 - NOTE_CARD_EXPANDED_DEFAULT_WIDTH / 2,
      y: 320 - NOTE_CARD_EXPANDED_DEFAULT_HEIGHT / 2,
      width: NOTE_CARD_EXPANDED_DEFAULT_WIDTH,
      height: NOTE_CARD_EXPANDED_DEFAULT_HEIGHT,
      strokeColor: 'ink',
      fillColor: 'paper',
      strokeWidth: 1,
      strokeStyle: 'solid',
      opacity: 1,
      noteId: 'n-center-1',
      title: '中心卡片 1',
      folderPath: '',
      excerpt: '第一张展开卡',
      displayMode: 'expanded',
    };

    render(
      <div style={{ width: 960, height: 640 }}>
        <WhiteboardCanvas
          ref={canvasRef}
          whiteboardId="wb-p2-p3"
          initialScene={{ version: 1, viewport: { x: 0, y: 0, zoom: 1 }, elements: [initialExpanded] }}
          notes={notes}
        />
      </div>,
    );

    const canvas = screen.getByTestId('whiteboard-canvas');
    mockCanvasRect(canvas);

    // 1) In 'select' mode, expanded editor is interactive with data-wb-overlay
    const editorZone = screen.getByTestId('wb-notecard-editor-n-center-1');
    expect(editorZone.getAttribute('data-wb-overlay')).toBe('notecard-editor');
    expect(editorZone.className).toContain('pointer-events-auto');

    // Switch to Arrow tool ('a') -> expanded body switches to pointer-events-none so arrows can start right from its edge!
    fireEvent.click(screen.getByTestId('wb-tool-arrow'));
    expect(editorZone.getAttribute('data-wb-overlay')).toBeNull();
    expect(editorZone.className).toContain('pointer-events-none');

    // Start arrow drag from 2px inside the right edge of the expanded card (right anchor is x=690, y=320)
    fireEvent.pointerDown(editorZone, { button: 0, clientX: 688, clientY: 320, pointerId: 11 });
    fireEvent.pointerMove(canvas, { button: 0, clientX: 820, clientY: 320, pointerId: 11 });
    fireEvent.pointerUp(canvas, { button: 0, clientX: 820, clientY: 320, pointerId: 11 });

    const createdArrow = canvasRef.current!
      .getScene()
      .elements.find((el) => el.type === 'arrow') as ConnectorElement | undefined;
    expect(createdArrow).toBeTruthy();
    expect(createdArrow?.startBinding).toEqual({ elementId: 'nc-exp-1', anchor: 'right' });

    // Holding Space in Select mode also disables editor pointer capture for smooth panning
    expect(editorZone.getAttribute('data-wb-overlay')).toBe('notecard-editor');
    fireEvent.keyDown(window, { code: 'Space', key: ' ' });
    expect(editorZone.className).toContain('pointer-events-none');
    fireEvent.keyUp(window, { code: 'Space', key: ' ' });
    expect(editorZone.className).toContain('pointer-events-auto');

    // 2) Attach n-center-2 via picker without explicit drop point -> auto-offsets away from initialExpanded at center!
    act(() => {
      canvasRef.current!.openNotePicker();
    });
    fireEvent.click(screen.getByTestId('whiteboard-notecard-option-n-center-2'));

    const secondCard = canvasRef.current!
      .getScene()
      .elements.find((el) => el.type === 'noteCard' && el.noteId === 'n-center-2') as NoteCardElement;
    expect(secondCard).toBeTruthy();
    // Must not overlap the existing expanded card at viewport center
    const overlaps =
      secondCard.x < initialExpanded.x + initialExpanded.width - 16 &&
      secondCard.x + secondCard.width > initialExpanded.x + 16 &&
      secondCard.y < initialExpanded.y + initialExpanded.height - 16 &&
      secondCard.y + secondCard.height > initialExpanded.y + 16;
    expect(overlaps).toBe(false);
  });
});

import React, { useEffect, useRef, useState } from 'react';
import {
  AlignCenterHorizontal,
  AlignCenterVertical,
  AlignEndHorizontal,
  AlignEndVertical,
  AlignHorizontalSpaceAround,
  AlignStartHorizontal,
  AlignStartVertical,
  AlignVerticalSpaceAround,
  ArrowLeft,
  ArrowRight,
  ArrowUpRight,
  ChevronRight,
  Circle,
  Code,
  Columns2,
  Copy,
  Diamond,
  Download,
  Eraser,
  ExternalLink,
  EyeOff,
  FileImage,
  FileText,
  FolderInput,
  Frame,
  Group,
  Hand,
  HelpCircle,
  Image as ImageIcon,
  LayoutGrid,
  Link2,
  ListTree,
  Lock,
  Maximize2,
  Minimize2,
  Minus,
  MoreHorizontal,
  MousePointer2,
  Pencil,
  Play,
  Plus,
  Redo2,
  Search,
  Shapes,
  Square,
  Star,
  StickyNote,
  Trash2,
  Type,
  Undo2,
  Ungroup,
  Unlock,
  X,
} from 'lucide-react';
import type { FolderInfo, WhiteboardElement } from '../../types/mote';
import { TopbarLeft, TopbarRight } from '../../components/TopbarSlot';
import { QuickCreateMenu } from '../../components/QuickCreateMenu';
import { AnimatedOverlay } from '../../components/AnimatedOverlay';
import { Collapsible } from '../../components/Collapsible';
import { useGlidingIndicator } from '../../hooks/useGlidingIndicator';
import { useWorkspace } from '../../state/useWorkspace';
import { Checkbox } from '../../components/Checkbox';
import { modKey } from '../../utils/format';
import {
  FILL_PALETTE,
  STICKY_TONES,
  STROKE_PALETTE,
  type AlignMode,
  type CanvasTool,
} from './canvasEngine';

/* -------------------------------------------------------------------------- */
/* Top-Left Title & Canvas ⋯ Menu + Top-Right Auto-Layout / Present / Undo    */
/* -------------------------------------------------------------------------- */
export function CanvasTopChrome({
  title,
  pinned,
  hidden,
  inModal,
  useGlobalTopbar = false,
  folders,
  frameCount,
  layoutableCount = 0,
  onChangeTitle,
  onToggleFavorite,
  onDuplicateCanvas,
  onMoveToFolder,
  onCopyDeepLink,
  onOpenImportMermaid,
  onCopyMermaid,
  onExportSVG,
  onExportPNG,
  onToggleHidden,
  onDeleteCanvas,
  onAutoLayout,
  onStartPresent,
  onCloseModal,
}: {
  title: string;
  pinned: boolean;
  hidden: boolean;
  inModal?: boolean;
  useGlobalTopbar?: boolean;
  folders: FolderInfo[];
  frameCount: number;
  layoutableCount?: number;
  canUndo?: boolean;
  canRedo?: boolean;
  onChangeTitle: (next: string) => void;
  onToggleFavorite: () => void;
  onDuplicateCanvas: () => void;
  onMoveToFolder: (folderId: string | null) => void;
  onCopyDeepLink: () => void;
  onOpenImportMermaid: () => void;
  onCopyMermaid: () => void;
  onExportSVG: () => void;
  onExportPNG: () => void;
  onToggleHidden: () => void;
  onDeleteCanvas: () => void;
  onAutoLayout: () => void;
  onStartPresent: () => void;
  onUndo?: () => void;
  onRedo?: () => void;
  onCloseModal?: () => void;
}) {
  const { prefs, navigate, toggleSplit, splitRoute, setCommandPaletteOpen } = useWorkspace();
  const [menuOpen, setMenuOpen] = useState(false);
  const [moveOpen, setMoveOpen] = useState(false);
  const [quickCreateOpen, setQuickCreateOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const quickCreateRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!menuOpen && !quickCreateOpen) return;
    const onDown = (e: MouseEvent) => {
      if (menuOpen && menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuOpen(false);
        setMoveOpen(false);
      }
      if (quickCreateOpen && quickCreateRef.current && !quickCreateRef.current.contains(e.target as Node)) {
        setQuickCreateOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setMenuOpen(false);
        setMoveOpen(false);
        setQuickCreateOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [menuOpen, quickCreateOpen]);

  const act = (fn: () => void) => {
    setMenuOpen(false);
    setMoveOpen(false);
    fn();
  };

  const portalToTopbar = Boolean(useGlobalTopbar && !inModal);

  // Left Pill: Workspace › [board accent icon] [196×26 inline title] (1:1 main/topbar.go)
  const leftControls = (
    <div className="flex items-center gap-1.5 text-[12.5px] text-[var(--mote-muted)]">
      {!inModal && (
        <>
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="shrink-0 hover:text-[var(--mote-fg)] cursor-pointer"
          >
            Workspace
          </button>
          <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
        </>
      )}
      <Shapes className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-accent)]" />
      <input
        value={title}
        onChange={(e) => onChangeTitle(e.target.value)}
        placeholder="Untitled Canvas"
        className="mote-quiet-input h-[26px] w-[196px] bg-transparent px-1.5 text-[12.5px] font-semibold text-[var(--mote-fg)]"
      />
    </div>
  );

  // Right Pill: ONE unified glass pill ([+?] [Search?] [★ Star] [Split View] [⋯ More]) — 1:1 main
  const rightControls = (
    <div className="flex items-center gap-[4px] text-[var(--mote-fg)]">
      {portalToTopbar && prefs.sidebar_collapsed && (
        <>
          <div ref={quickCreateRef} className="relative">
            <button
              type="button"
              title="Create"
              onClick={() => setQuickCreateOpen((v) => !v)}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Plus className="h-[15px] w-[15px]" />
            </button>
            {quickCreateOpen && <QuickCreateMenu onClose={() => setQuickCreateOpen(false)} />}
          </div>
          <button
            type="button"
            title="Search"
            onClick={() => setCommandPaletteOpen(true)}
            className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
          >
            <Search className="h-[14.5px] w-[14.5px]" />
          </button>
        </>
      )}
      {!inModal && (
        <button
          type="button"
          title={pinned ? 'Remove from Favorites' : 'Add to Favorites'}
          onClick={onToggleFavorite}
          className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
            pinned ? 'text-amber-500' : ''
          }`}
        >
          <Star
            key={pinned ? 'starred' : 'unstarred'}
            className={`h-[15.5px] w-[15.5px] ${pinned ? 'mote-icon-pop' : ''}`}
            fill={pinned ? 'currentColor' : 'none'}
          />
        </button>
      )}
      {portalToTopbar && (
        <button
          type="button"
          title="Toggle Split View"
          onClick={toggleSplit}
          className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
            splitRoute ? 'text-[var(--mote-accent)]' : ''
          }`}
        >
          <Columns2 className="h-[15px] w-[15px]" />
        </button>
      )}
      <div ref={menuRef} className="relative">
        <button
          type="button"
          aria-label="Canvas options"
          onClick={() => setMenuOpen((v) => !v)}
          className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
            menuOpen ? 'bg-[var(--mote-wash-active)]' : ''
          }`}
        >
          <MoreHorizontal className="h-4 w-4" />
        </button>
        <AnimatedOverlay
          open={menuOpen}
          className="mote-glass-popover absolute right-0 top-full z-50 mt-2 w-56 rounded-[16px] p-1.5 text-xs"
        >
            <button
              type="button"
              onClick={() => act(onOpenImportMermaid)}
              className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Code className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Import Mermaid…
            </button>
            <button
              type="button"
              onClick={() => act(onCopyMermaid)}
              className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Copy Mermaid (.mmd)
            </button>
            <button
              type="button"
              onClick={() => act(onExportSVG)}
              className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Download className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Export SVG
            </button>
            <button
              type="button"
              onClick={() => act(onExportPNG)}
              className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <FileImage className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Export PNG (2× Retina)
            </button>

            {!inModal && (
              <>
                <div className="my-1 border-t border-[var(--mote-border)]" />
                <button
                  type="button"
                  onClick={() => act(onDuplicateCanvas)}
                  className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Duplicate Canvas
                </button>
                <button
                  type="button"
                  onClick={() => setMoveOpen((v) => !v)}
                  className="flex w-full items-center justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <span className="inline-flex items-center gap-2">
                    <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to…
                  </span>
                  <ChevronRight className={`h-3 w-3 text-[var(--mote-muted)] transition-transform ${moveOpen ? 'rotate-90' : ''}`} />
                </button>
                <Collapsible open={moveOpen}>
                  <div className="my-0.5 ml-4 max-h-32 space-y-0.5 overflow-y-auto border-l border-[var(--mote-border)] pl-2">
                    <button
                      type="button"
                      onClick={() => act(() => onMoveToFolder(null))}
                      className="block w-full truncate rounded px-2 py-1 text-left text-[11px] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                    >
                      Workspace Root
                    </button>
                    {folders.map((f) => (
                      <button
                        key={f.id}
                        type="button"
                        onClick={() => act(() => onMoveToFolder(f.id))}
                        className="block w-full truncate rounded px-2 py-1 text-left text-[11px] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                      >
                        {f.name}
                      </button>
                    ))}
                  </div>
                </Collapsible>
                <button
                  type="button"
                  onClick={() => act(onCopyDeepLink)}
                  className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <Link2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Copy Deep Link
                </button>
                <div className="my-1 border-t border-[var(--mote-border)]" />
                <button
                  type="button"
                  onClick={() => act(onToggleHidden)}
                  className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <EyeOff className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  {hidden ? 'Unhide Canvas' : 'Hide'}
                </button>
                <button
                  type="button"
                  onClick={() => act(onDeleteCanvas)}
                  className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 text-[var(--mote-danger)] hover:bg-red-500/10 cursor-pointer"
                >
                  <Trash2 className="h-3.5 w-3.5" /> Move to Trash
                </button>
              </>
            )}
        </AnimatedOverlay>
      </div>
      {inModal && onCloseModal && (
        <button
          type="button"
          onClick={onCloseModal}
          className="mote-glass-accent ml-1 rounded-full px-3.5 py-1 text-xs font-medium cursor-pointer"
        >
          Done
        </button>
      )}
    </div>
  );

  // Separate Floating Top-Right Canvas Bar (top=76px, right=16px, h=32px, icon-only Auto-layout + Present — 1:1 main)
  const floatingCanvasActions =
    layoutableCount >= 2 || frameCount > 0 ? (
      <div
        className={`mote-glass-pill absolute right-[16px] z-20 flex h-[32px] items-center gap-[2px] rounded-full px-[4px] ${
          portalToTopbar ? 'top-[76px]' : 'top-[52px]'
        }`}
      >
        {layoutableCount >= 2 && (
          <button
            type="button"
            title="Auto-layout (⇧⌘A)"
            onClick={onAutoLayout}
            className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ListTree className="h-[13.5px] w-[13.5px]" />
          </button>
        )}
        {frameCount > 0 && (
          <button
            type="button"
            title="Present frames"
            onClick={onStartPresent}
            className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <Play className="h-[13.5px] w-[13.5px]" />
          </button>
        )}
      </div>
    ) : null;

  if (portalToTopbar) {
    return (
      <>
        <TopbarLeft enabled>
          <div className="mote-glass-pill inline-flex h-[34px] items-center rounded-full px-[12px]">{leftControls}</div>
        </TopbarLeft>
        <TopbarRight enabled>
          <div className="mote-glass-pill inline-flex h-[34px] items-center rounded-full px-[4px]">{rightControls}</div>
        </TopbarRight>
        {floatingCanvasActions}
      </>
    );
  }

  return (
    <>
      <div className="mote-glass-pill absolute top-3 left-3 z-20 rounded-full px-3 py-1">{leftControls}</div>
      <div className="mote-glass-pill absolute top-3 right-3 z-20 rounded-full px-1.5 py-1">{rightControls}</div>
      {floatingCanvasActions}
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Exact 1:1 main Bottom-Centered 44px Tool Dock (5-item Shapes + Undo/Redo)  */
/* -------------------------------------------------------------------------- */
export function CanvasBottomDock({
  tool,
  canUndo = false,
  canRedo = false,
  onSelectTool,
  onPickImage,
  onOpenNoteCardPicker,
  onUndo,
  onRedo,
}: {
  tool: CanvasTool;
  canUndo?: boolean;
  canRedo?: boolean;
  onSelectTool: (t: CanvasTool) => void;
  onPickImage: () => void;
  onOpenNoteCardPicker: () => void;
  onUndo?: () => void;
  onRedo?: () => void;
}) {
  const [shapesOpen, setShapesOpen] = useState(false);
  const shapeRef = useRef<HTMLDivElement | null>(null);
  const isShapeActive = tool === 'rect' || tool === 'ellipse' || tool === 'diamond' || tool === 'line' || tool === 'frame';
  const activeToolSlot = isShapeActive ? 'shapes' : tool;
  const ActiveShapeIcon =
    tool === 'ellipse' ? Circle : tool === 'diamond' ? Diamond : tool === 'line' ? Minus : tool === 'frame' ? Frame : Square;
  const {
    containerRef: dockRef,
    registerItem: setToolBtnRef,
    indicator: dockIndicator,
  } = useGlidingIndicator<string>(activeToolSlot, []);

  useEffect(() => {
    if (!shapesOpen) return;
    const onDown = (e: MouseEvent) => {
      if (shapeRef.current && !shapeRef.current.contains(e.target as Node)) setShapesOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setShapesOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [shapesOpen]);

  const btnCls = (active: boolean) =>
    `mote-pressable relative z-10 inline-flex h-[32px] w-[32px] items-center justify-center rounded-full cursor-pointer ${
      active
        ? dockIndicator
          ? 'text-white'
          : 'mote-glass-accent text-white'
        : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
    }`;

  return (
    <div
      ref={dockRef}
      className="mote-glass-pill absolute bottom-[16px] left-1/2 z-20 flex h-[44px] -translate-x-1/2 items-center gap-[3px] rounded-full px-[8px]"
    >
      {dockIndicator && (
        <span
          aria-hidden="true"
          style={{
            width: `${dockIndicator.width}px`,
            transform: `translate3d(${dockIndicator.left}px, 0, 0)`,
            transition: dockIndicator.animate
              ? 'transform var(--mote-dur-normal) var(--mote-ease-spring), width var(--mote-dur-normal) var(--mote-ease-spring)'
              : 'none',
          }}
          className="mote-glass-accent pointer-events-none absolute top-[calc(50%-16px)] left-0 z-0 h-[32px] rounded-full"
        />
      )}
      <button ref={setToolBtnRef('select')} type="button" title="Select (V)" onClick={() => onSelectTool('select')} className={btnCls(tool === 'select')}>
        <MousePointer2 className="h-[15px] w-[15px]" />
      </button>
      <button ref={setToolBtnRef('pan')} type="button" title="Pan (H / Space)" onClick={() => onSelectTool('pan')} className={btnCls(tool === 'pan')}>
        <Hand className="h-[15px] w-[15px]" />
      </button>

      {/* Consolidated Shapes Popover (5 labeled pills: Rectangle, Ellipse, Diamond, Line, Frame) */}
      <div ref={shapeRef} className="relative z-10">
        <button
          ref={setToolBtnRef('shapes')}
          type="button"
          title="Shapes (R / O / D / L / F)"
          onClick={() => {
            if (!isShapeActive) onSelectTool('rect');
            setShapesOpen((v) => !v);
          }}
          className={btnCls(isShapeActive)}
        >
          <ActiveShapeIcon className={`h-[15px] w-[15px] ${tool === 'line' ? '-rotate-45' : ''}`} />
          <span
            aria-hidden
            className={`pointer-events-none absolute right-[5px] bottom-[5px] h-0 w-0 border-r-[4px] border-b-[4px] border-t-0 border-l-0 border-transparent ${
              isShapeActive ? 'border-r-white/80 border-b-white/80' : 'border-r-current/55 border-b-current/55'
            }`}
          />
        </button>
        <AnimatedOverlay
          open={shapesOpen}
          variant="pop-up"
          className="mote-glass absolute bottom-full left-1/2 mb-[10px] flex h-[38px] -translate-x-1/2 items-center gap-1 rounded-full px-1.5 text-[12px]"
        >
          {(
            [
              ['rect', 'Rectangle', Square],
              ['ellipse', 'Ellipse', Circle],
              ['diamond', 'Diamond', Diamond],
              ['line', 'Line', Minus],
              ['frame', 'Frame', Frame],
            ] as const
          ).map(([t, label, Icon]) => (
            <button
              key={t}
              type="button"
              onClick={() => {
                onSelectTool(t);
                setShapesOpen(false);
              }}
              className={`inline-flex h-[28px] items-center gap-1.5 rounded-full px-2.5 whitespace-nowrap cursor-pointer ${
                tool === t
                  ? 'bg-[var(--mote-accent)] font-medium text-white'
                  : 'text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)]'
              }`}
            >
              <Icon className={`h-3.5 w-3.5 ${t === 'line' ? '-rotate-45' : ''}`} />
              <span>{label}</span>
            </button>
          ))}
        </AnimatedOverlay>
      </div>

      <button ref={setToolBtnRef('arrow')} type="button" title="Connector (A)" onClick={() => onSelectTool('arrow')} className={btnCls(tool === 'arrow')}>
        <ArrowUpRight className="h-[15px] w-[15px]" />
      </button>
      <button ref={setToolBtnRef('pen')} type="button" title="Draw (P)" onClick={() => onSelectTool('pen')} className={btnCls(tool === 'pen')}>
        <Pencil className="h-[15px] w-[15px]" />
      </button>
      <button ref={setToolBtnRef('text')} type="button" title="Text (T)" onClick={() => onSelectTool('text')} className={btnCls(tool === 'text')}>
        <Type className="h-[15px] w-[15px]" />
      </button>
      <button ref={setToolBtnRef('sticky')} type="button" title="Sticky Note (S)" onClick={() => onSelectTool('sticky')} className={btnCls(tool === 'sticky')}>
        <StickyNote className="h-[15px] w-[15px]" />
      </button>
      <button ref={setToolBtnRef('noteCard')} type="button" title="Attach note (N)" onClick={onOpenNoteCardPicker} className={btnCls(tool === 'noteCard')}>
        <FileText className="h-[15px] w-[15px]" />
      </button>
      <button ref={setToolBtnRef('image')} type="button" title="Insert image (I)" onClick={onPickImage} className={btnCls(tool === 'image')}>
        <ImageIcon className="h-[15px] w-[15px]" />
      </button>
      <button ref={setToolBtnRef('eraser')} type="button" title="Eraser (E)" onClick={() => onSelectTool('eraser')} className={btnCls(tool === 'eraser')}>
        <Eraser className="h-[15px] w-[15px]" />
      </button>

      <div className="mx-[4px] h-[20px] w-px bg-[var(--mote-border-strong)]" />

      <button
        type="button"
        title={`Undo (${modKey('CmdOrCtrl+Z')})`}
        disabled={!canUndo}
        onClick={onUndo}
        className="inline-flex h-[32px] w-[32px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] disabled:opacity-30 cursor-pointer"
      >
        <Undo2 className="h-[15px] w-[15px]" />
      </button>
      <button
        type="button"
        title={`Redo (${modKey('CmdOrCtrl+Shift+Z')})`}
        disabled={!canRedo}
        onClick={onRedo}
        className="inline-flex h-[32px] w-[32px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] disabled:opacity-30 cursor-pointer"
      >
        <Redo2 className="h-[15px] w-[15px]" />
      </button>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Contextual Floating Selection Mini-Bar (Visual Swatches & Stroke Bars)     */
/* -------------------------------------------------------------------------- */
export function SelectionMiniBar({
  selected,
  isDark,
  topOffset = false,
  onPatchSelected,
  onAlign,
  onDistribute,
  onDuplicate,
  onToggleLock,
  onGroup,
  onUngroup,
  onDelete,
  onOpenNote,
}: {
  selected: WhiteboardElement[];
  isDark: boolean;
  topOffset?: boolean;
  onPatchSelected: (patch: Partial<WhiteboardElement>) => void;
  onAlign?: (mode: AlignMode) => void;
  onDistribute?: (axis: 'horizontal' | 'vertical') => void;
  onDuplicate: () => void;
  onToggleLock: () => void;
  onGroup: () => void;
  onUngroup: () => void;
  onDelete: () => void;
  onOpenNote: (noteId: string) => void;
}) {
  if (selected.length === 0) return null;
  const primary = selected[0];
  const isSticky = selected.every((e) => e.type === 'sticky');
  const isConnector = selected.every((e) => e.type === 'arrow' || e.type === 'line');
  const isNoteCard = selected.length === 1 && (primary.type === 'noteCard' || primary.type === 'notecard');
  const supportsFontSize = selected.some(
    (e) => e.type === 'rect' || e.type === 'ellipse' || e.type === 'diamond' || e.type === 'sticky' || e.type === 'text',
  );
  const alignableCount = selected.filter((e) => !e.locked && e.type !== 'arrow' && e.type !== 'line').length;
  const hasGroup = selected.some((e) => Boolean(e.groupId));
  const allLocked = selected.every((e) => Boolean(e.locked));

  return (
    <div
      onMouseDown={(e) => e.stopPropagation()}
      className={`mote-glass mote-pop-in absolute left-1/2 z-20 flex max-w-[calc(100%-32px)] -translate-x-1/2 flex-nowrap items-center gap-1 overflow-x-auto rounded-full px-2.5 py-1.5 text-xs whitespace-nowrap ${
        topOffset ? 'top-[68px]' : 'top-14'
      }`}
    >
      {/* NoteCard specific controls */}
      {isNoteCard ? (
        <>
          <button
            type="button"
            onClick={() => {
              const expanded = primary.displayMode === 'expanded';
              onPatchSelected({
                displayMode: expanded ? 'compact' : 'expanded',
                height: expanded ? 120 : 280,
                width: expanded ? 240 : 340,
              });
            }}
            className="inline-flex items-center gap-1 rounded-lg px-2 py-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            {primary.displayMode === 'expanded' ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}
            {primary.displayMode === 'expanded' ? 'Compact' : 'Expand'}
          </button>
          {primary.noteId && (
            <button
              type="button"
              onClick={() => onOpenNote(primary.noteId!)}
              className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <ExternalLink className="h-3.5 w-3.5" /> Open Note
            </button>
          )}
        </>
      ) : (
        <>
          {/* 7 Stroke Color Swatches */}
          {!isSticky && (
            <div className="flex items-center gap-1" title="Stroke color">
              {STROKE_PALETTE.map((c) => (
                <button
                  key={c.id}
                  type="button"
                  title={c.label}
                  onClick={() => onPatchSelected({ strokeColor: c.id })}
                  style={{ background: isDark ? c.dark : c.light }}
                  className={`h-4 w-4 rounded-full border border-black/15 cursor-pointer transition-transform hover:scale-110 ${
                    (primary.strokeColor || 'ink') === c.id ? 'ring-2 ring-[var(--mote-accent)] ring-offset-1' : ''
                  }`}
                />
              ))}
            </div>
          )}

          {/* 5 Sticky Paper Tones OR 8 Fill Swatches */}
          {isSticky ? (
            <div className="flex items-center gap-1" title="Sticky paper tone">
              {STICKY_TONES.map((t) => (
                <button
                  key={t.id}
                  type="button"
                  title={t.label}
                  onClick={() => onPatchSelected({ tone: t.id })}
                  style={{ background: t.dot }}
                  className={`h-4 w-4 rounded-full border border-black/15 cursor-pointer transition-transform hover:scale-110 ${
                    (primary.tone || 'sun') === t.id ? 'ring-2 ring-[var(--mote-accent)] ring-offset-1' : ''
                  }`}
                />
              ))}
            </div>
          ) : !isConnector && primary.type !== 'pen' && primary.type !== 'text' && primary.type !== 'image' ? (
            <>
              <div className="h-4 w-px bg-[var(--mote-border)]" />
              <div className="flex items-center gap-1" title="Fill color">
                {FILL_PALETTE.map((f) => (
                  <button
                    key={f.id}
                    type="button"
                    title={`Fill: ${f.label}`}
                    onClick={() => onPatchSelected({ fillColor: f.id })}
                    style={{ background: f.swatch === 'transparent' ? 'transparent' : f.swatch }}
                    className={`h-4 w-4 rounded border border-[var(--mote-border-strong)] cursor-pointer transition-transform hover:scale-110 ${
                      (primary.fillColor || 'transparent') === f.id ? 'ring-2 ring-[var(--mote-accent)] ring-offset-1' : ''
                    }`}
                  >
                    {f.swatch === 'transparent' && (
                      <span className="block h-full w-full bg-[linear-gradient(45deg,transparent_45%,#ef4444_45%,#ef4444_55%,transparent_55%)]" />
                    )}
                  </button>
                ))}
              </div>
            </>
          ) : null}

          {/* Visual Stroke-Width Bars (UX Principle 1) */}
          {!isSticky && primary.type !== 'text' && primary.type !== 'image' && (
            <>
              <div className="h-4 w-px bg-[var(--mote-border)]" />
              <div className="flex items-center gap-0.5" title="Stroke width">
                {[1, 2, 4, 6].map((w) => (
                  <button
                    key={w}
                    type="button"
                    title={`${w}px`}
                    onClick={() => onPatchSelected({ strokeWidth: w })}
                    className={`flex h-6 w-6 items-center justify-center rounded-md cursor-pointer ${
                      (primary.strokeWidth || 2) === w ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'
                    }`}
                  >
                    <span className="w-3.5 rounded-full bg-current" style={{ height: Math.min(5, Math.max(1, w)) }} />
                  </button>
                ))}
              </div>

              {/* Solid / Dashed visual toggle */}
              <button
                type="button"
                title={primary.strokeStyle === 'dashed' ? 'Solid stroke' : 'Dashed stroke'}
                onClick={() => onPatchSelected({ strokeStyle: primary.strokeStyle === 'dashed' ? 'solid' : 'dashed' })}
                className={`flex h-6 w-7 items-center justify-center rounded-md cursor-pointer ${
                  primary.strokeStyle === 'dashed' ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'
                }`}
              >
                <svg width="16" height="4" viewBox="0 0 16 4">
                  <line
                    x1="0"
                    y1="2"
                    x2="16"
                    y2="2"
                    stroke="currentColor"
                    strokeWidth="2"
                    strokeDasharray={primary.strokeStyle === 'dashed' ? '4 3' : undefined}
                  />
                </svg>
              </button>
            </>
          )}

          {/* Connector Routing & Dual Arrowheads (Start + End) */}
          {isConnector && (
            <>
              <div className="h-4 w-px bg-[var(--mote-border)]" />
              <div className="inline-flex rounded-full bg-[var(--mote-wash-subtle)] p-0.5 text-[10.5px]">
                {(['straight', 'curved', 'orthogonal'] as const).map((r) => (
                  <button
                    key={r}
                    type="button"
                    title={`${r === 'orthogonal' ? 'Elbow' : r} connector`}
                    onClick={() => onPatchSelected({ routing: r })}
                    className={`rounded-full px-2 py-0.5 capitalize cursor-pointer ${
                      (primary.routing || 'curved') === r
                        ? 'bg-[var(--mote-accent-soft)] font-semibold text-[var(--mote-accent)]'
                        : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                    }`}
                  >
                    {r === 'orthogonal' ? 'Elbow' : r}
                  </button>
                ))}
              </div>
              <button
                type="button"
                title="Toggle start arrowhead"
                onClick={() =>
                  onPatchSelected({ startArrowhead: primary.startArrowhead === 'arrow' ? 'none' : 'arrow' })
                }
                className={`rounded-full px-1.5 py-0.5 text-[11px] font-medium cursor-pointer ${
                  primary.startArrowhead === 'arrow'
                    ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                    : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)]'
                }`}
              >
                ←
              </button>
              <button
                type="button"
                title="Toggle end arrowhead"
                onClick={() =>
                  onPatchSelected({
                    endArrowhead: (primary.endArrowhead ?? (primary.type === 'arrow' ? 'arrow' : 'none')) === 'none' ? 'arrow' : 'none',
                  })
                }
                className={`rounded-full px-1.5 py-0.5 text-[11px] font-medium cursor-pointer ${
                  (primary.endArrowhead ?? (primary.type === 'arrow' ? 'arrow' : 'none')) !== 'none'
                    ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                    : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)]'
                }`}
              >
                →
              </button>
            </>
          )}

          {/* Font Size selector for Text / Shapes / Stickies */}
          {supportsFontSize && !isConnector && (
            <>
              <div className="h-4 w-px bg-[var(--mote-border)]" />
              <div className="inline-flex items-center rounded-full bg-[var(--mote-wash-subtle)] p-0.5 text-[10.5px]" title="Font size">
                {(
                  [
                    [12, 'S'],
                    [14, 'M'],
                    [18, 'L'],
                  ] as const
                ).map(([sz, lbl]) => (
                  <button
                    key={sz}
                    type="button"
                    title={`Font size ${sz}px`}
                    onClick={() => onPatchSelected({ fontSize: sz })}
                    className={`rounded-full px-1.5 py-0.5 font-medium cursor-pointer ${
                      (primary.fontSize || 14) === sz
                        ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                        : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                    }`}
                  >
                    {lbl}
                  </button>
                ))}
              </div>
            </>
          )}

          {/* Multi-selection Alignment & Distribution */}
          {alignableCount >= 2 && onAlign && (
            <>
              <div className="h-4 w-px bg-[var(--mote-border)]" />
              <div className="flex items-center gap-0.5">
                <button type="button" title="Align left" onClick={() => onAlign('left')} className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                  <AlignStartVertical className="h-3.5 w-3.5" />
                </button>
                <button type="button" title="Align center horizontally" onClick={() => onAlign('centerX')} className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                  <AlignCenterVertical className="h-3.5 w-3.5" />
                </button>
                <button type="button" title="Align right" onClick={() => onAlign('right')} className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                  <AlignEndVertical className="h-3.5 w-3.5" />
                </button>
                <button type="button" title="Align top" onClick={() => onAlign('top')} className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                  <AlignStartHorizontal className="h-3.5 w-3.5" />
                </button>
                <button type="button" title="Align middle vertically" onClick={() => onAlign('centerY')} className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                  <AlignCenterHorizontal className="h-3.5 w-3.5" />
                </button>
                <button type="button" title="Align bottom" onClick={() => onAlign('bottom')} className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                  <AlignEndHorizontal className="h-3.5 w-3.5" />
                </button>
                {alignableCount >= 3 && onDistribute && (
                  <>
                    <button type="button" title="Distribute horizontally" onClick={() => onDistribute('horizontal')} className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                      <AlignHorizontalSpaceAround className="h-3.5 w-3.5" />
                    </button>
                    <button type="button" title="Distribute vertically" onClick={() => onDistribute('vertical')} className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
                      <AlignVerticalSpaceAround className="h-3.5 w-3.5" />
                    </button>
                  </>
                )}
              </div>
            </>
          )}
        </>
      )}

      <div className="h-4 w-px bg-[var(--mote-border)]" />

      {/* Universal Actions: Duplicate, Group/Ungroup, Lock, Delete */}
      <button type="button" title={`Duplicate (${modKey('CmdOrCtrl+D')})`} onClick={onDuplicate} className="rounded-full p-1 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
        <Copy className="h-3.5 w-3.5" />
      </button>
      {selected.length >= 2 && (
        <button type="button" title={`Group (${modKey('CmdOrCtrl+G')})`} onClick={onGroup} className="rounded-full p-1 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
          <Group className="h-3.5 w-3.5" />
        </button>
      )}
      {hasGroup && (
        <button type="button" title={`Ungroup (${modKey('CmdOrCtrl+Shift+G')})`} onClick={onUngroup} className="rounded-full p-1 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
          <Ungroup className="h-3.5 w-3.5" />
        </button>
      )}
      <button
        type="button"
        title={allLocked ? `Unlock (${modKey('CmdOrCtrl+Shift+L')})` : `Lock (${modKey('CmdOrCtrl+Shift+L')})`}
        onClick={onToggleLock}
        className={`rounded-full p-1 cursor-pointer ${allLocked ? 'bg-amber-500/15 text-amber-600 dark:text-amber-300' : 'hover:bg-[var(--mote-wash-hover)]'}`}
      >
        {allLocked ? <Lock className="h-3.5 w-3.5" /> : <Unlock className="h-3.5 w-3.5" />}
      </button>
      <button
        type="button"
        title="Delete (⌫)"
        onClick={onDelete}
        className="rounded-full p-1 text-red-500 hover:bg-red-500/12 cursor-pointer"
      >
        <Trash2 className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Bottom-Left Zoom, Fit-to-Canvas, Snap-to-Grid & Canvas Shortcuts Popover   */
/* -------------------------------------------------------------------------- */
export function CanvasZoomPill({
  zoomLabelRef,
  zoomPct,
  snapToGrid,
  helpOpen: controlledHelpOpen,
  onSetHelpOpen,
  onZoomIn,
  onZoomOut,
  onResetZoom,
  onFitToCanvas,
  onToggleSnap,
}: {
  zoomLabelRef: React.RefObject<HTMLSpanElement | null>;
  zoomPct: number;
  snapToGrid: boolean;
  helpOpen?: boolean;
  onSetHelpOpen?: (v: boolean) => void;
  onZoomIn: () => void;
  onZoomOut: () => void;
  onResetZoom: () => void;
  onFitToCanvas: () => void;
  onToggleSnap: () => void;
}) {
  const [internalHelpOpen, setInternalHelpOpen] = useState(false);
  const helpOpen = controlledHelpOpen ?? internalHelpOpen;
  const setHelpOpen = (next: boolean) => {
    if (onSetHelpOpen) onSetHelpOpen(next);
    else setInternalHelpOpen(next);
  };
  const helpRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!helpOpen) return;
    const onDown = (e: MouseEvent) => {
      if (helpRef.current && !helpRef.current.contains(e.target as Node)) setHelpOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setHelpOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [helpOpen]);

  return (
    <div className="mote-glass-pill absolute bottom-[16px] left-[18px] z-20 flex h-[32px] items-center gap-[2px] rounded-full px-[4px] text-xs">
      <button type="button" title="Zoom out" onClick={onZoomOut} className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
        <Minus className="h-[13px] w-[13px]" />
      </button>
      <button
        type="button"
        title={`Reset to 100% (${modKey('CmdOrCtrl+0')})`}
        onClick={onResetZoom}
        className="inline-flex h-[24px] min-w-[44px] items-center justify-center rounded-full px-1.5 text-[11.5px] font-medium tabular-nums text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
      >
        <span ref={zoomLabelRef}>{zoomPct}%</span>
      </button>
      <button type="button" title="Zoom in" onClick={onZoomIn} className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
        <Plus className="h-[13px] w-[13px]" />
      </button>
      <div className="mx-0.5 h-3.5 w-px bg-[var(--mote-border)]" />
      <button
        type="button"
        title={`Fit all elements to screen (${modKey('Shift+1')})`}
        onClick={onFitToCanvas}
        className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        <Maximize2 className="h-[13px] w-[13px]" />
      </button>
      <button
        type="button"
        title={snapToGrid ? 'Snap to 16px grid: ON' : 'Snap to 16px grid: OFF'}
        onClick={onToggleSnap}
        className={`inline-flex h-[24px] w-[24px] items-center justify-center rounded-full cursor-pointer ${
          snapToGrid ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
        }`}
      >
        <LayoutGrid className="h-[13px] w-[13px]" />
      </button>
      <div ref={helpRef} className="relative">
        <button
          type="button"
          title="Canvas keyboard shortcuts (?)"
          aria-label="Canvas keyboard shortcuts"
          onClick={() => setHelpOpen(!helpOpen)}
          className={`inline-flex h-[24px] w-[24px] items-center justify-center rounded-full cursor-pointer ${
            helpOpen ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
          }`}
        >
          <HelpCircle className="h-[13.5px] w-[13.5px]" />
        </button>
        <AnimatedOverlay
          open={helpOpen}
          variant="pop-up"
          className="mote-glass-popover absolute bottom-full left-0 mb-2.5 w-64 rounded-[18px] p-3 text-[11px]"
        >
          <div className="mb-2 flex items-center justify-between font-semibold text-[var(--mote-fg)]">
            <span>Canvas Shortcuts</span>
            <button
              type="button"
              aria-label="Close shortcuts"
              onClick={() => setHelpOpen(false)}
              className="inline-flex h-5 w-5 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
          <div className="space-y-1 text-[var(--mote-muted)]">
            {[
              ['V / H / Space', 'Select / Pan / Hold Pan'],
              ['R / O / D', 'Rect / Ellipse / Diamond'],
              ['A / L / P / E', 'Arrow / Line / Pen / Eraser'],
              ['S / T / F / I / N', 'Sticky / Text / Frame / Image / Note'],
              ['Edge Dot', 'Click add node / Drag connect'],
              ['Alt + Drag Frame', 'Move frame without children'],
              ['Tab / Enter', 'Mindmap child / sibling'],
              [`${modKey('CmdOrCtrl+V')}`, 'Paste elements / text / Mermaid'],
              [`${modKey('CmdOrCtrl+D')} / ${modKey('CmdOrCtrl+G')}`, 'Duplicate / Group'],
              [`${modKey('CmdOrCtrl+[')} / ${modKey('CmdOrCtrl+]')}`, 'Send back / Bring front'],
              [`${modKey('CmdOrCtrl+Shift+A')} / ${modKey('CmdOrCtrl+0')}`, 'Auto-Layout / 100%'],
            ].map(([k, d]) => (
              <div key={k} className="flex justify-between gap-2">
                <span className="font-mono text-[var(--mote-fg)]">{k}</span>
                <span className="truncate">{d}</span>
              </div>
            ))}
          </div>
        </AnimatedOverlay>
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Immersive Presentation Bottom Pill                                         */
/* -------------------------------------------------------------------------- */
export function PresentationPill({
  frameTitle,
  index,
  total,
  onPrev,
  onNext,
  onExit,
}: {
  frameTitle: string;
  index: number;
  total: number;
  onPrev: () => void;
  onNext: () => void;
  onExit: () => void;
}) {
  return (
    <div className="mote-glass-pill mote-pop-up fixed bottom-6 left-1/2 z-40 flex -translate-x-1/2 items-center gap-3 rounded-full px-4 py-2 text-xs">
      <button type="button" onClick={onPrev} className="rounded-lg p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
        <ArrowLeft className="h-4 w-4" />
      </button>
      <div className="font-medium">
        <span>{frameTitle || `Slide ${index + 1}`}</span>
        <span className="mx-2 opacity-40">·</span>
        <span className="tabular-nums text-[var(--mote-muted)]">
          {index + 1} / {total}
        </span>
      </div>
      <button type="button" onClick={onNext} className="rounded-lg p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
        <ArrowRight className="h-4 w-4" />
      </button>
      <div className="h-4 w-px bg-[var(--mote-border)]" />
      <button
        type="button"
        onClick={onExit}
        className="rounded-lg px-2 py-0.5 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer"
      >
        Exit (Esc)
      </button>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Right-Click Context Menu                                                   */
/* -------------------------------------------------------------------------- */
export function CanvasContextMenu({
  pos,
  hasSelection,
  multiSelected,
  hasGroup,
  allLocked,
  hasClipboard,
  onDuplicate,
  onCopy,
  onPaste,
  onBringFront,
  onSendBack,
  onGroup,
  onUngroup,
  onToggleLock,
  onAutoLayout,
  onDelete,
  onClose,
}: {
  pos: { x: number; y: number };
  hasSelection: boolean;
  multiSelected: boolean;
  hasGroup: boolean;
  allLocked: boolean;
  hasClipboard: boolean;
  onDuplicate: () => void;
  onCopy: () => void;
  onPaste: () => void;
  onBringFront: () => void;
  onSendBack: () => void;
  onGroup: () => void;
  onUngroup: () => void;
  onToggleLock: () => void;
  onAutoLayout: () => void;
  onDelete: () => void;
  onClose: () => void;
}) {
  const act = (fn: () => void) => {
    fn();
    onClose();
  };
  return (
    <div
      style={{
        top: Math.min(pos.y, window.innerHeight - 280),
        left: Math.min(pos.x, window.innerWidth - 200),
      }}
      onMouseDown={(e) => e.stopPropagation()}
      className="mote-glass-popover mote-pop-in fixed z-50 w-48 rounded-[14px] p-1 text-xs"
    >
      {hasSelection ? (
        <>
          <button type="button" onClick={() => act(onCopy)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
            <span>Copy</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+C')}</span>
          </button>
          <button type="button" onClick={() => act(onDuplicate)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
            <span>Duplicate</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+D')}</span>
          </button>
          <button type="button" onClick={() => act(onBringFront)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
            <span>Bring to front</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+]')}</span>
          </button>
          <button type="button" onClick={() => act(onSendBack)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
            <span>Send to back</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+[')}</span>
          </button>
          {multiSelected && (
            <button type="button" onClick={() => act(onGroup)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
              <span>Group</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+G')}</span>
            </button>
          )}
          {hasGroup && (
            <button type="button" onClick={() => act(onUngroup)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
              <span>Ungroup</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+Shift+G')}</span>
            </button>
          )}
          <button type="button" onClick={() => act(onToggleLock)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
            <span>{allLocked ? 'Unlock' : 'Lock'}</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+Shift+L')}</span>
          </button>
          {multiSelected && (
            <button type="button" onClick={() => act(onAutoLayout)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
              <span>Auto-Layout</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+Shift+A')}</span>
            </button>
          )}
          <div className="my-1 border-t border-[var(--mote-border)]" />
          <button type="button" onClick={() => act(onDelete)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer">
            <span>Delete</span><span className="font-mono text-[10px]">⌫</span>
          </button>
        </>
      ) : (
        <>
          {hasClipboard && (
            <button type="button" onClick={() => act(onPaste)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
              <span>Paste</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+V')}</span>
            </button>
          )}
          <button type="button" onClick={() => act(onAutoLayout)} className="flex w-full justify-between rounded-[10px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer">
            <span>Auto-Layout All</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+Shift+A')}</span>
          </button>
        </>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Import Mermaid Modal (Merge vs Replace)                                    */
/* -------------------------------------------------------------------------- */
const MERMAID_PRESETS: Array<{ label: string; code: string }> = [
  {
    label: 'Flowchart',
    code: 'flowchart LR\n  A[Start] --> B{Decision}\n  B -->|Yes| C[Ship]\n  B -->|No| D[Iterate]',
  },
  {
    label: 'Sequence',
    code: 'sequenceDiagram\n  Client->>Server: Request\n  Server-->>Client: Response',
  },
  {
    label: 'State',
    code: 'stateDiagram-v2\n  [*] --> Draft\n  Draft --> Published\n  Published --> [*]',
  },
];

export function ImportMermaidModal({
  onImport,
  onClose,
}: {
  onImport: (code: string, replace: boolean) => Promise<void>;
  onClose: () => void;
}) {
  const [code, setCode] = useState(MERMAID_PRESETS[0].code);
  const [replace, setReplace] = useState(false);
  const [busy, setBusy] = useState(false);
  const gutterRef = useRef<HTMLDivElement | null>(null);
  const lineCount = Math.max(1, code.split('\n').length);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose]);

  const submit = async () => {
    if (!code.trim() || busy) return;
    setBusy(true);
    try {
      await onImport(code, replace);
      onClose();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mote-scrim mote-fade-in fixed inset-0 z-[80] flex items-center justify-center p-4" onClick={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Import Mermaid Diagram"
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-sheet mote-sheet-in flex max-h-[min(560px,calc(100vh-32px))] w-full max-w-[540px] flex-col overflow-hidden rounded-[24px] p-5 text-xs"
      >
        <div className="mb-3.5 flex shrink-0 items-start justify-between gap-3">
          <div className="flex min-w-0 items-center gap-2.5">
            <span className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
              <Code className="h-4 w-4" />
            </span>
            <div className="min-w-0">
              <div className="text-[14px] font-semibold tracking-[-0.01em] text-[var(--mote-fg)]">
                Import Mermaid Diagram
              </div>
              <div className="mt-0.5 text-[11.5px] text-[var(--mote-muted)]">
                Convert Mermaid syntax directly into editable canvas shapes
              </div>
            </div>
          </div>
          <button
            type="button"
            aria-label="Close modal"
            onClick={onClose}
            className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="mote-code-well mb-3.5 flex min-h-[204px] flex-1 flex-col">
          <div className="flex h-[32px] shrink-0 items-center justify-between gap-2 border-b border-[var(--mote-border)]/75 bg-white/45 px-3.5 dark:bg-white/[0.035]">
            <div className="flex items-center gap-2">
              <span className="rounded-full bg-[var(--mote-accent-soft)] px-2 py-[1px] font-mono text-[10px] font-semibold tracking-wider text-[var(--mote-accent)] uppercase">
                Mermaid
              </span>
              <span className="font-mono text-[10.5px] tabular-nums text-[var(--mote-placeholder)]">
                {lineCount} {lineCount === 1 ? 'line' : 'lines'}
              </span>
            </div>
            <div className="flex items-center gap-1">
              {MERMAID_PRESETS.map((preset) => (
                <button
                  key={preset.label}
                  type="button"
                  onClick={() => setCode(preset.code)}
                  className="rounded-full px-2 py-0.5 text-[11px] font-medium text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  {preset.label}
                </button>
              ))}
            </div>
          </div>

          <div className="flex min-h-0 flex-1">
            <div
              ref={gutterRef}
              aria-hidden="true"
              className="w-[36px] shrink-0 select-none overflow-hidden border-r border-[var(--mote-border)]/55 bg-white/30 py-3 pr-2 text-right font-mono text-[11.5px] leading-[1.65] tabular-nums text-[var(--mote-placeholder)] dark:bg-white/[0.02]"
            >
              {Array.from({ length: Math.max(lineCount, 6) }, (_, i) => (
                <div key={i}>{i + 1}</div>
              ))}
            </div>
            <textarea
              autoFocus
              rows={8}
              spellCheck={false}
              value={code}
              onChange={(e) => setCode(e.target.value)}
              onScroll={(e) => {
                if (gutterRef.current) gutterRef.current.scrollTop = e.currentTarget.scrollTop;
              }}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                  e.preventDefault();
                  void submit();
                } else if (e.key === 'Tab') {
                  e.preventDefault();
                  const target = e.currentTarget;
                  const start = target.selectionStart;
                  const end = target.selectionEnd;
                  const next = `${code.slice(0, start)}  ${code.slice(end)}`;
                  setCode(next);
                  requestAnimationFrame(() => {
                    target.selectionStart = target.selectionEnd = start + 2;
                  });
                }
              }}
              placeholder="flowchart LR&#10;  A[Start] --> B[Finish]"
              className="min-h-[172px] w-full flex-1 resize-none overflow-y-auto bg-transparent px-3.5 py-3 font-mono text-[12.5px] leading-[1.65] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
            />
          </div>
        </div>

        <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 pt-0.5">
          <label className="flex min-w-0 items-center gap-2 text-[12px] text-[var(--mote-fg)] cursor-pointer select-none">
            <Checkbox
              checked={replace}
              onChange={(e) => setReplace(e.target.checked)}
            />
            <span className="truncate">
              Replace existing canvas{' '}
              <span className="text-[var(--mote-muted)]">(unchecked merges)</span>
            </span>
          </label>
          <div className="ml-auto flex shrink-0 items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="mote-glass-btn inline-flex h-[32px] items-center rounded-full px-4 text-[12px] font-medium cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="button"
              disabled={!code.trim() || busy}
              onClick={() => void submit()}
              className="mote-glass-accent inline-flex h-[32px] items-center rounded-full px-4 text-[12px] font-medium disabled:opacity-45 cursor-pointer"
            >
              {busy ? 'Importing…' : replace ? 'Replace Canvas' : 'Merge into Canvas'}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

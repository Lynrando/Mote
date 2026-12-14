import React, { useEffect, useRef, useState } from 'react';
import {
  ArrowLeft,
  ArrowRight,
  ArrowUpRight,
  Circle,
  Code,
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
  Grid2x2,
  Group,
  Hand,
  HelpCircle,
  Image as ImageIcon,
  Link2,
  Lock,
  Maximize2,
  Minimize2,
  Minus,
  MoreHorizontal,
  MousePointer2,
  Network,
  PenTool,
  Play,
  Redo2,
  Square,
  Star,
  StickyNote,
  Trash2,
  Type,
  Undo2,
  Ungroup,
  Unlock,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import type { FolderInfo, WhiteboardElement } from '../../types/mote';
import { TopbarLeft, TopbarRight } from '../../components/TopbarSlot';
import {
  FILL_PALETTE,
  STICKY_TONES,
  STROKE_PALETTE,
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
  canUndo,
  canRedo,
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
  onUndo,
  onRedo,
  onCloseModal,
}: {
  title: string;
  pinned: boolean;
  hidden: boolean;
  inModal?: boolean;
  useGlobalTopbar?: boolean;
  folders: FolderInfo[];
  frameCount: number;
  canUndo: boolean;
  canRedo: boolean;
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
  onUndo: () => void;
  onRedo: () => void;
  onCloseModal?: () => void;
}) {
  const [menuOpen, setMenuOpen] = useState(false);
  const [moveOpen, setMoveOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!menuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuOpen(false);
        setMoveOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setMenuOpen(false);
        setMoveOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [menuOpen]);

  const act = (fn: () => void) => {
    setMenuOpen(false);
    setMoveOpen(false);
    fn();
  };

  const portalToTopbar = Boolean(useGlobalTopbar && !inModal);

  const leftControls = (
    <div className="flex items-center gap-1">
      <input
        value={title}
        onChange={(e) => onChangeTitle(e.target.value)}
        placeholder="Untitled Canvas"
        className="w-40 bg-transparent px-1.5 py-0.5 text-xs font-semibold outline-none focus:rounded focus:bg-[var(--mote-accent-soft)]/50"
      />
      {!inModal && (
        <button
          type="button"
          title={pinned ? 'Remove from Favorites' : 'Add to Favorites'}
          onClick={onToggleFavorite}
          className={`rounded-lg p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${pinned ? 'text-amber-500' : 'text-[var(--mote-muted)]'}`}
        >
          <Star className="h-3.5 w-3.5" fill={pinned ? 'currentColor' : 'none'} />
        </button>
      )}
      <div ref={menuRef} className="relative">
        <button
          type="button"
          aria-label="Canvas options"
          onClick={() => setMenuOpen((v) => !v)}
          className="rounded-lg p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <MoreHorizontal className="h-4 w-4" />
        </button>
        {menuOpen && (
          <div className="mote-glass mote-pop-in absolute left-0 top-full z-50 mt-1.5 w-56 rounded-xl p-1 text-xs shadow-2xl">
            <button
              type="button"
              onClick={() => act(onOpenImportMermaid)}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Code className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Import Mermaid…
            </button>
            <button
              type="button"
              onClick={() => act(onCopyMermaid)}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Copy Mermaid (.mmd)
            </button>
            <button
              type="button"
              onClick={() => act(onExportSVG)}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Download className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Export SVG
            </button>
            <button
              type="button"
              onClick={() => act(onExportPNG)}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <FileImage className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Export PNG (2× Retina)
            </button>

            {!inModal && (
              <>
                <div className="my-1 border-t border-[var(--mote-border)]" />
                <button
                  type="button"
                  onClick={() => act(onDuplicateCanvas)}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Duplicate Canvas
                </button>
                <button
                  type="button"
                  onClick={() => setMoveOpen((v) => !v)}
                  className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  <span className="inline-flex items-center gap-2">
                    <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move to Folder…
                  </span>
                  <span className="text-[10px]">{moveOpen ? '▾' : '▸'}</span>
                </button>
                {moveOpen && (
                  <div className="my-0.5 ml-4 max-h-32 space-y-0.5 overflow-y-auto border-l border-[var(--mote-border)] pl-2">
                    <button
                      type="button"
                      onClick={() => act(() => onMoveToFolder(null))}
                      className="block w-full truncate rounded px-2 py-1 text-left text-[11px] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                    >
                      Workspace Root
                    </button>
                    {folders.map((f) => (
                      <button
                        key={f.id}
                        type="button"
                        onClick={() => act(() => onMoveToFolder(f.id))}
                        className="block w-full truncate rounded px-2 py-1 text-left text-[11px] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                      >
                        {f.name}
                      </button>
                    ))}
                  </div>
                )}
                <button
                  type="button"
                  onClick={() => act(onCopyDeepLink)}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  <Link2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Copy Deep Link
                </button>
                <div className="my-1 border-t border-[var(--mote-border)]" />
                <button
                  type="button"
                  onClick={() => act(onToggleHidden)}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  <EyeOff className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  {hidden ? 'Unhide Canvas' : 'Move to Hidden Space'}
                </button>
                <button
                  type="button"
                  onClick={() => act(onDeleteCanvas)}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
                >
                  <Trash2 className="h-3.5 w-3.5" /> Move to Trash
                </button>
              </>
            )}
          </div>
        )}
      </div>
    </div>
  );

  const rightControls = (
    <div className="flex items-center gap-1 text-xs">
      <button
        type="button"
        title="Undo (⌘Z)"
        disabled={!canUndo}
        onClick={onUndo}
        className="rounded-lg p-1.5 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] disabled:opacity-35 cursor-pointer"
      >
        <Undo2 className="h-3.5 w-3.5" />
      </button>
      <button
        type="button"
        title="Redo (⇧⌘Z)"
        disabled={!canRedo}
        onClick={onRedo}
        className="rounded-lg p-1.5 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] disabled:opacity-35 cursor-pointer"
      >
        <Redo2 className="h-3.5 w-3.5" />
      </button>
      <div className="mx-0.5 h-4 w-px bg-[var(--mote-border)]" />
      <button
        type="button"
        title="Auto-Layout Diagram (⇧⌘A)"
        onClick={onAutoLayout}
        className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        <Network className="h-3.5 w-3.5" />
        <span className="hidden sm:inline">Auto-Layout</span>
      </button>
      {frameCount > 0 && (
        <button
          type="button"
          title="Present Frames"
          onClick={onStartPresent}
          className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 font-medium text-[var(--mote-accent)] hover:opacity-85 cursor-pointer"
        >
          <Play className="h-3.5 w-3.5" />
          Present
        </button>
      )}
      {inModal && onCloseModal && (
        <>
          <div className="mx-0.5 h-4 w-px bg-[var(--mote-border)]" />
          <button
            type="button"
            onClick={onCloseModal}
            className="rounded-lg bg-[var(--mote-accent)] px-3 py-1 font-medium text-white hover:opacity-95 cursor-pointer"
          >
            Done
          </button>
        </>
      )}
    </div>
  );

  if (portalToTopbar) {
    return (
      <>
        <TopbarLeft enabled>
          <div className="mote-glass-pill inline-flex h-[34px] items-center rounded-full px-2.5">{leftControls}</div>
        </TopbarLeft>
        <TopbarRight enabled>
          <div className="mote-glass-pill inline-flex h-[34px] items-center rounded-full px-1.5">{rightControls}</div>
        </TopbarRight>
      </>
    );
  }

  return (
    <>
      <div className="mote-glass-pill absolute top-3 left-3 z-20 rounded-full px-2.5 py-1">{leftControls}</div>
      <div className="mote-glass-pill absolute top-3 right-3 z-20 rounded-full px-2 py-1">{rightControls}</div>
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Calm Bottom-Centered Tool Dock (14 Tools, Shapes Popover)                  */
/* -------------------------------------------------------------------------- */
export function CanvasBottomDock({
  tool,
  onSelectTool,
  onPickImage,
  onOpenNoteCardPicker,
}: {
  tool: CanvasTool;
  onSelectTool: (t: CanvasTool) => void;
  onPickImage: () => void;
  onOpenNoteCardPicker: () => void;
}) {
  const [shapesOpen, setShapesOpen] = useState(false);
  const shapeRef = useRef<HTMLDivElement | null>(null);
  const isShapeActive = tool === 'rect' || tool === 'ellipse' || tool === 'diamond';
  const ActiveShapeIcon = tool === 'ellipse' ? Circle : tool === 'diamond' ? Diamond : Square;

  useEffect(() => {
    if (!shapesOpen) return;
    const onDown = (e: MouseEvent) => {
      if (shapeRef.current && !shapeRef.current.contains(e.target as Node)) setShapesOpen(false);
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [shapesOpen]);

  const btnCls = (active: boolean) =>
    `group/tool relative inline-flex h-8 w-8 items-center justify-center rounded-full transition-colors cursor-pointer ${
      active
        ? 'bg-[var(--mote-accent)] text-white shadow-sm'
        : 'text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)]'
    }`;

  const keyHint = (k: string, active: boolean) => (
    <span
      className={`pointer-events-none absolute right-1 bottom-0.5 font-mono text-[7.5px] leading-none transition-opacity ${
        active ? 'text-white/80 opacity-100' : 'text-[var(--mote-muted)]/75 opacity-0 group-hover/tool:opacity-100'
      }`}
    >
      {k}
    </span>
  );

  return (
    <div className="mote-glass-pill absolute bottom-4 left-1/2 z-20 flex -translate-x-1/2 items-center gap-0.5 rounded-full px-2.5 py-1.5">
      {/* Group 1: Navigation */}
      <button type="button" title="Select (V)" onClick={() => onSelectTool('select')} className={btnCls(tool === 'select')}>
        <MousePointer2 className="h-4 w-4" />
        {keyHint('V', tool === 'select')}
      </button>
      <button type="button" title="Pan (H / Space)" onClick={() => onSelectTool('pan')} className={btnCls(tool === 'pan')}>
        <Hand className="h-4 w-4" />
        {keyHint('H', tool === 'pan')}
      </button>

      <div className="mx-1 h-5 w-px bg-[var(--mote-border-strong)]" />

      {/* Group 2: Shapes & Connectors */}
      <div ref={shapeRef} className="relative">
        <button
          type="button"
          title="Shapes (R / O / D)"
          onClick={() => {
            if (!isShapeActive) onSelectTool('rect');
            setShapesOpen((v) => !v);
          }}
          className={btnCls(isShapeActive)}
        >
          <ActiveShapeIcon className="h-4 w-4" />
          {keyHint(tool === 'ellipse' ? 'O' : tool === 'diamond' ? 'D' : 'R', isShapeActive)}
        </button>
        {shapesOpen && (
          <div className="mote-glass mote-fade-in absolute bottom-full left-1/2 mb-2 flex -translate-x-1/2 items-center gap-1 rounded-xl p-1.5 shadow-2xl">
            {(
              [
                ['rect', 'Rectangle (R)', Square, 'R'],
                ['ellipse', 'Ellipse (O)', Circle, 'O'],
                ['diamond', 'Diamond (D)', Diamond, 'D'],
              ] as const
            ).map(([t, label, Icon, k]) => (
              <button
                key={t}
                type="button"
                title={label}
                onClick={() => {
                  onSelectTool(t);
                  setShapesOpen(false);
                }}
                className={btnCls(tool === t)}
              >
                <Icon className="h-4 w-4" />
                {keyHint(k, tool === t)}
              </button>
            ))}
          </div>
        )}
      </div>

      <button type="button" title="Arrow Connector (A)" onClick={() => onSelectTool('arrow')} className={btnCls(tool === 'arrow')}>
        <ArrowUpRight className="h-4 w-4" />
        {keyHint('A', tool === 'arrow')}
      </button>
      <button type="button" title="Line (L)" onClick={() => onSelectTool('line')} className={btnCls(tool === 'line')}>
        <Minus className="h-4 w-4 -rotate-45" />
        {keyHint('L', tool === 'line')}
      </button>

      <div className="mx-1 h-5 w-px bg-[var(--mote-border-strong)]" />

      {/* Group 3: Draw & Annotate */}
      <button type="button" title="Freehand Pen (P)" onClick={() => onSelectTool('pen')} className={btnCls(tool === 'pen')}>
        <PenTool className="h-4 w-4" />
        {keyHint('P', tool === 'pen')}
      </button>
      <button type="button" title="Eraser (E)" onClick={() => onSelectTool('eraser')} className={btnCls(tool === 'eraser')}>
        <Eraser className="h-4 w-4" />
        {keyHint('E', tool === 'eraser')}
      </button>
      <button type="button" title="Sticky Note (S)" onClick={() => onSelectTool('sticky')} className={btnCls(tool === 'sticky')}>
        <StickyNote className="h-4 w-4" />
        {keyHint('S', tool === 'sticky')}
      </button>
      <button type="button" title="Text (T)" onClick={() => onSelectTool('text')} className={btnCls(tool === 'text')}>
        <Type className="h-4 w-4" />
        {keyHint('T', tool === 'text')}
      </button>
      <button type="button" title="Frame / Slide (F)" onClick={() => onSelectTool('frame')} className={btnCls(tool === 'frame')}>
        <Frame className="h-4 w-4" />
        {keyHint('F', tool === 'frame')}
      </button>

      <div className="mx-1 h-5 w-px bg-[var(--mote-border-strong)]" />

      {/* Group 4: Insert Media & Notes */}
      <button type="button" title="Insert Image (I)" onClick={onPickImage} className={btnCls(tool === 'image')}>
        <ImageIcon className="h-4 w-4" />
        {keyHint('I', tool === 'image')}
      </button>
      <button type="button" title="Attach NoteCard (N)" onClick={onOpenNoteCardPicker} className={btnCls(tool === 'noteCard')}>
        <FileText className="h-4 w-4" />
        {keyHint('N', tool === 'noteCard')}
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
  onPatchSelected,
  onDuplicate,
  onToggleLock,
  onGroup,
  onUngroup,
  onDelete,
  onOpenNote,
}: {
  selected: WhiteboardElement[];
  isDark: boolean;
  onPatchSelected: (patch: Partial<WhiteboardElement>) => void;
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
  const hasGroup = selected.some((e) => Boolean(e.groupId));
  const allLocked = selected.every((e) => Boolean(e.locked));

  return (
    <div
      onMouseDown={(e) => e.stopPropagation()}
      className="mote-glass absolute top-14 left-1/2 z-20 flex max-w-[94vw] -translate-x-1/2 flex-wrap items-center gap-1.5 rounded-2xl px-2.5 py-1.5 text-xs shadow-xl"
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

          {/* Connector Routing & Arrowheads */}
          {isConnector && (
            <>
              <div className="h-4 w-px bg-[var(--mote-border)]" />
              <div className="inline-flex rounded-lg border border-[var(--mote-border)] p-0.5 text-[10px]">
                {(['straight', 'curved', 'orthogonal'] as const).map((r) => (
                  <button
                    key={r}
                    type="button"
                    onClick={() => onPatchSelected({ routing: r })}
                    className={`rounded px-1.5 py-0.5 capitalize cursor-pointer ${
                      (primary.routing || 'curved') === r
                        ? 'bg-[var(--mote-accent-soft)] font-semibold text-[var(--mote-accent)]'
                        : 'text-[var(--mote-muted)]'
                    }`}
                  >
                    {r === 'orthogonal' ? 'Elbow' : r}
                  </button>
                ))}
              </div>
              <button
                type="button"
                title="Toggle end arrowhead"
                onClick={() => onPatchSelected({ endArrowhead: primary.endArrowhead === 'none' ? 'arrow' : 'none' })}
                className={`rounded-md px-1.5 py-0.5 text-[11px] cursor-pointer ${
                  primary.endArrowhead !== 'none' ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'
                }`}
              >
                →
              </button>
            </>
          )}
        </>
      )}

      <div className="h-4 w-px bg-[var(--mote-border)]" />

      {/* Universal Actions: Duplicate, Group/Ungroup, Lock, Delete */}
      <button type="button" title="Duplicate (⌘D)" onClick={onDuplicate} className="rounded-lg p-1 hover:bg-zinc-500/10 cursor-pointer">
        <Copy className="h-3.5 w-3.5" />
      </button>
      {selected.length >= 2 && (
        <button type="button" title="Group (⌘G)" onClick={onGroup} className="rounded-lg p-1 hover:bg-zinc-500/10 cursor-pointer">
          <Group className="h-3.5 w-3.5" />
        </button>
      )}
      {hasGroup && (
        <button type="button" title="Ungroup (⇧⌘G)" onClick={onUngroup} className="rounded-lg p-1 hover:bg-zinc-500/10 cursor-pointer">
          <Ungroup className="h-3.5 w-3.5" />
        </button>
      )}
      <button
        type="button"
        title={allLocked ? 'Unlock (⇧⌘L)' : 'Lock (⇧⌘L)'}
        onClick={onToggleLock}
        className={`rounded-lg p-1 cursor-pointer ${allLocked ? 'bg-amber-500/15 text-amber-600 dark:text-amber-300' : 'hover:bg-zinc-500/10'}`}
      >
        {allLocked ? <Lock className="h-3.5 w-3.5" /> : <Unlock className="h-3.5 w-3.5" />}
      </button>
      <button
        type="button"
        title="Delete (⌫)"
        onClick={onDelete}
        className="rounded-lg p-1 text-red-500 hover:bg-red-500/12 cursor-pointer"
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
  onZoomIn,
  onZoomOut,
  onResetZoom,
  onFitToCanvas,
  onToggleSnap,
}: {
  zoomLabelRef: React.RefObject<HTMLSpanElement | null>;
  zoomPct: number;
  snapToGrid: boolean;
  onZoomIn: () => void;
  onZoomOut: () => void;
  onResetZoom: () => void;
  onFitToCanvas: () => void;
  onToggleSnap: () => void;
}) {
  const [helpOpen, setHelpOpen] = useState(false);

  return (
    <div className="mote-glass-pill absolute bottom-4 left-4 z-20 flex items-center gap-0.5 rounded-full px-2 py-1 text-xs">
      <button type="button" title="Zoom out" onClick={onZoomOut} className="rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
        <ZoomOut className="h-3.5 w-3.5" />
      </button>
      <button
        type="button"
        title="Reset to 100% (⌘0)"
        onClick={onResetZoom}
        className="w-11 rounded py-0.5 text-center font-mono text-[11px] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
      >
        <span ref={zoomLabelRef}>{zoomPct}%</span>
      </button>
      <button type="button" title="Zoom in" onClick={onZoomIn} className="rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
        <ZoomIn className="h-3.5 w-3.5" />
      </button>
      <div className="mx-0.5 h-3.5 w-px bg-[var(--mote-border)]" />
      <button
        type="button"
        title="Fit all elements to screen (⇧1)"
        onClick={onFitToCanvas}
        className="rounded px-1.5 py-0.5 text-[11px] text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        Fit
      </button>
      <button
        type="button"
        title={snapToGrid ? 'Snap to 16px grid: ON' : 'Snap to 16px grid: OFF'}
        onClick={onToggleSnap}
        className={`rounded p-1 cursor-pointer ${
          snapToGrid ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
        }`}
      >
        <Grid2x2 className="h-3.5 w-3.5" />
      </button>
      <div className="relative">
        <button
          type="button"
          title="Canvas keyboard shortcuts"
          onClick={() => setHelpOpen((v) => !v)}
          className="rounded p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <HelpCircle className="h-3.5 w-3.5" />
        </button>
        {helpOpen && (
          <div className="mote-glass absolute bottom-full left-0 mb-2 w-64 rounded-xl p-3 text-[11px] shadow-2xl">
            <div className="mb-2 flex items-center justify-between font-semibold">
              <span>Canvas Shortcuts</span>
              <button type="button" onClick={() => setHelpOpen(false)} className="cursor-pointer"><X className="h-3.5 w-3.5" /></button>
            </div>
            <div className="space-y-1 text-[var(--mote-muted)]">
              {[
                ['V / H / Space', 'Select / Pan / Hold Pan'],
                ['R / O / D', 'Rect / Ellipse / Diamond'],
                ['A / L / P / E', 'Arrow / Line / Pen / Eraser'],
                ['S / T / F / I / N', 'Sticky / Text / Frame / Image / Note'],
                ['Tab / Enter', 'Mindmap child / sibling'],
                ['⌘D / ⌘G / ⇧⌘G', 'Duplicate / Group / Ungroup'],
                ['⌘[ / ⌘] / ⇧⌘L', 'Z-order / Lock element'],
                ['⇧⌘A / ⇧1 / ⌘0', 'Auto-Layout / Fit / 100%'],
              ].map(([k, d]) => (
                <div key={k} className="flex justify-between gap-2">
                  <span className="font-mono text-[var(--mote-fg)]">{k}</span>
                  <span className="truncate">{d}</span>
                </div>
              ))}
            </div>
          </div>
        )}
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
    <div className="mote-glass-pill fixed bottom-6 left-1/2 z-40 flex -translate-x-1/2 items-center gap-3 rounded-full px-4 py-2 text-xs">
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
      className="mote-glass fixed z-50 w-48 rounded-xl p-1 text-xs shadow-2xl"
    >
      {hasSelection ? (
        <>
          <button type="button" onClick={() => act(onCopy)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
            <span>Copy</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘C</span>
          </button>
          <button type="button" onClick={() => act(onDuplicate)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
            <span>Duplicate</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘D</span>
          </button>
          <button type="button" onClick={() => act(onBringFront)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
            <span>Bring to front</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘]</span>
          </button>
          <button type="button" onClick={() => act(onSendBack)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
            <span>Send to back</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘[</span>
          </button>
          {multiSelected && (
            <button type="button" onClick={() => act(onGroup)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
              <span>Group</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘G</span>
            </button>
          )}
          {hasGroup && (
            <button type="button" onClick={() => act(onUngroup)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
              <span>Ungroup</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⇧⌘G</span>
            </button>
          )}
          <button type="button" onClick={() => act(onToggleLock)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
            <span>{allLocked ? 'Unlock' : 'Lock'}</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⇧⌘L</span>
          </button>
          {multiSelected && (
            <button type="button" onClick={() => act(onAutoLayout)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
              <span>Auto-Layout</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⇧⌘A</span>
            </button>
          )}
          <div className="my-1 border-t border-[var(--mote-border)]" />
          <button type="button" onClick={() => act(onDelete)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer">
            <span>Delete</span><span className="font-mono text-[10px]">⌫</span>
          </button>
        </>
      ) : (
        <>
          {hasClipboard && (
            <button type="button" onClick={() => act(onPaste)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
              <span>Paste</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘V</span>
            </button>
          )}
          <button type="button" onClick={() => act(onAutoLayout)} className="flex w-full justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer">
            <span>Auto-Layout All</span><span className="font-mono text-[10px] text-[var(--mote-muted)]">⇧⌘A</span>
          </button>
        </>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Import Mermaid Modal (Merge vs Replace)                                    */
/* -------------------------------------------------------------------------- */
export function ImportMermaidModal({
  onImport,
  onClose,
}: {
  onImport: (code: string, replace: boolean) => Promise<void>;
  onClose: () => void;
}) {
  const [code, setCode] = useState('flowchart LR\n  A[Start] --> B{Decision}\n  B -->|Yes| C[Ship]\n  B -->|No| D[Iterate]');
  const [replace, setReplace] = useState(false);
  const [busy, setBusy] = useState(false);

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

  return (
    <div className="fixed inset-0 z-[80] flex items-center justify-center bg-black/45 p-4 backdrop-blur-[2px]" onClick={onClose}>
      <div onClick={(e) => e.stopPropagation()} className="mote-glass-sheet w-full max-w-lg rounded-[26px] p-5 text-xs">
        <div className="mb-3 flex items-center justify-between">
          <span className="text-sm font-semibold">Import Mermaid Diagram</span>
          <button type="button" onClick={onClose} className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">
            <X className="h-4 w-4" />
          </button>
        </div>
        <textarea
          autoFocus
          rows={8}
          value={code}
          onChange={(e) => setCode(e.target.value)}
          className="mb-3 w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-3 font-mono text-xs outline-none focus:border-[var(--mote-accent)]"
        />
        <label className="mb-4 flex items-center gap-2 cursor-pointer">
          <input
            type="checkbox"
            checked={replace}
            onChange={(e) => setReplace(e.target.checked)}
            className="accent-[var(--mote-accent)]"
          />
          <span>Replace existing canvas elements (unchecked merges into canvas)</span>
        </label>
        <div className="flex justify-end gap-2">
          <button type="button" onClick={onClose} className="rounded-lg px-3 py-1.5 text-[var(--mote-muted)] cursor-pointer">
            Cancel
          </button>
          <button
            type="button"
            disabled={!code.trim() || busy}
            onClick={async () => {
              setBusy(true);
              try {
                await onImport(code, replace);
                onClose();
              } finally {
                setBusy(false);
              }
            }}
            className="rounded-lg bg-[var(--mote-accent)] px-3.5 py-1.5 font-medium text-white disabled:opacity-45 cursor-pointer"
          >
            {busy ? 'Importing…' : replace ? 'Replace Canvas' : 'Merge into Canvas'}
          </button>
        </div>
      </div>
    </div>
  );
}

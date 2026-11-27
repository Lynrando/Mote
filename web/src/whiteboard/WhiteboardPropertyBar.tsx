import {
  ArrowDownToLine,
  ArrowRight,
  ArrowUpRight,
  ArrowUpToLine,
  Copy,
  Maximize2,
  Minimize2,
  Minus,
  Spline,
  Trash2,
} from 'lucide-react';
import {
  FILL_SWATCHES,
  STICKY_TONES,
  STICKY_TONE_LIST,
  STROKE_SWATCHES,
  type ConnectorRouting,
  type NoteCardDisplayMode,
  type NoteCardElement,
  type StickyTone,
  type StrokeStyle,
  type WhiteboardElement,
  type WhiteboardTheme,
  type WhiteboardTool,
} from './types';

export interface DrawingStyleState {
  strokeColor: string;
  fillColor: string;
  strokeWidth: number;
  strokeStyle: StrokeStyle;
  opacity: number;
  fontSize: number;
  stickyTone: StickyTone;
  routing: ConnectorRouting;
  endArrowhead: 'arrow' | 'none';
}

export interface WhiteboardPropertyBarProps {
  theme: WhiteboardTheme;
  activeTool: WhiteboardTool;
  selectedElements: WhiteboardElement[];
  styleState: DrawingStyleState;
  onUpdateStyle: (patch: Partial<DrawingStyleState>) => void;
  onSetNoteCardMode?: (mode: NoteCardDisplayMode) => void;
  onOpenSelectedNote?: (noteId: string) => void;
  onBringToFront: () => void;
  onSendToBack: () => void;
  onDuplicate: () => void;
  onDelete: () => void;
}

const STROKE_WIDTHS = [
  { value: 1.5, label: '细' },
  { value: 2.5, label: '中' },
  { value: 4, label: '粗' },
] as const;

const FONT_SIZES = [12, 14, 16, 20, 28] as const;

const DRAWING_TOOLS = new Set<WhiteboardTool>([
  'pen',
  'rect',
  'ellipse',
  'diamond',
  'sticky',
  'arrow',
  'line',
  'text',
  'frame',
]);

export function WhiteboardPropertyBar({
  theme,
  activeTool,
  selectedElements,
  styleState,
  onUpdateStyle,
  onSetNoteCardMode,
  onOpenSelectedNote,
  onBringToFront,
  onSendToBack,
  onDuplicate,
  onDelete,
}: WhiteboardPropertyBarProps) {
  const hasSelection = selectedElements.length > 0;
  const showForTool = !hasSelection && DRAWING_TOOLS.has(activeTool);

  if (!hasSelection && !showForTool) return null;

  const types = new Set(
    hasSelection ? selectedElements.map((e) => e.type) : [activeTool],
  );

  const isOnlySticky = hasSelection
    ? selectedElements.every((e) => e.type === 'sticky')
    : activeTool === 'sticky';
  const isOnlyNoteCard =
    hasSelection && selectedElements.every((e) => e.type === 'noteCard');
  const hasShape =
    types.has('rect') || types.has('ellipse') || types.has('diamond') || types.has('frame');
  const hasConnector = types.has('arrow') || types.has('line');
  const hasStroke =
    hasShape || hasConnector || types.has('pen') || types.has('text');
  const hasFill = types.has('rect') || types.has('ellipse') || types.has('diamond');
  const hasLineControls = hasShape || hasConnector || types.has('pen');
  const hasDashControl = hasShape || hasConnector;
  const hasText =
    types.has('text') ||
    types.has('sticky') ||
    types.has('rect') ||
    types.has('ellipse') ||
    types.has('diamond');

  const first = selectedElements[0];
  const currentStroke = first?.strokeColor ?? styleState.strokeColor;
  const currentFill = first?.fillColor ?? styleState.fillColor;
  const currentWidth = first?.strokeWidth ?? styleState.strokeWidth;
  const currentStrokeStyle = first?.strokeStyle ?? styleState.strokeStyle;
  const currentOpacity = first?.opacity ?? styleState.opacity;
  const currentFontSize = first?.fontSize ?? styleState.fontSize;
  const currentStickyTone =
    first?.type === 'sticky' ? first.tone : styleState.stickyTone;
  const currentNoteCardMode: NoteCardDisplayMode =
    first?.type === 'noteCard' && first.displayMode === 'expanded'
      ? 'expanded'
      : 'compact';
  const singleNoteCard =
    selectedElements.length === 1 && first?.type === 'noteCard'
      ? (first as NoteCardElement)
      : null;
  const currentRouting: ConnectorRouting =
    first && (first.type === 'arrow' || first.type === 'line')
      ? first.routing
      : styleState.routing;
  const currentEndArrowhead: 'arrow' | 'none' =
    first && (first.type === 'arrow' || first.type === 'line')
      ? first.endArrowhead
      : activeTool === 'line'
        ? 'none'
        : styleState.endArrowhead;

  return (
    <div
      data-testid="whiteboard-property-bar"
      className="pointer-events-auto flex max-w-[calc(100%-24px)] flex-wrap items-center gap-2 rounded-[14px] bg-[var(--bg-elevated)]/94 px-2.5 py-1.5 text-xs backdrop-blur-md"
      style={{ boxShadow: 'var(--shadow-popover)' }}
    >
      {/* NoteCard controls: Compact / Expanded toggle, soft border tones, Open Note */}
      {isOnlyNoteCard && (
        <>
          {onSetNoteCardMode && (
            <div className="flex items-center gap-0.5" role="group" aria-label="笔记卡片形态">
              <button
                type="button"
                data-testid="wb-prop-notecard-compact"
                aria-pressed={currentNoteCardMode === 'compact'}
                onClick={() => onSetNoteCardMode('compact')}
                className={`flex h-6 items-center gap-1 rounded-[7px] px-2 text-[11px] transition-colors ${
                  currentNoteCardMode === 'compact'
                    ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                    : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                <Minimize2 className="h-3 w-3" />
                紧凑
              </button>
              <button
                type="button"
                data-testid="wb-prop-notecard-expanded"
                aria-pressed={currentNoteCardMode === 'expanded'}
                onClick={() => onSetNoteCardMode('expanded')}
                className={`flex h-6 items-center gap-1 rounded-[7px] px-2 text-[11px] transition-colors ${
                  currentNoteCardMode === 'expanded'
                    ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                    : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                <Maximize2 className="h-3 w-3" />
                展开
              </button>
            </div>
          )}

          <div className="h-4 w-px bg-[var(--border-subtle)]" />
          <div className="flex items-center gap-1" role="group" aria-label="卡片边框色调">
            {STROKE_SWATCHES.map((swatch) => {
              const color = theme === 'dark' ? swatch.swatchDark : swatch.swatchLight;
              const label = swatch.value === 'ink' ? '默认' : swatch.label;
              const active = currentStroke === swatch.value;
              return (
                <button
                  key={swatch.value}
                  type="button"
                  title={`边框色调：${label}`}
                  aria-label={`边框色调 ${label}`}
                  onClick={() => onUpdateStyle({ strokeColor: swatch.value })}
                  className={`h-4.5 w-4.5 rounded-full transition-transform hover:scale-110 ${
                    active ? 'ring-2 ring-[var(--accent)] ring-offset-1 ring-offset-[var(--bg-elevated)]' : ''
                  }`}
                  style={{
                    backgroundColor: swatch.value === 'ink'
                      ? theme === 'dark'
                        ? '#52525b'
                        : '#d4d4d8'
                      : color,
                  }}
                />
              );
            })}
          </div>

          {singleNoteCard && onOpenSelectedNote && (
            <>
              <div className="h-4 w-px bg-[var(--border-subtle)]" />
              <button
                type="button"
                data-testid="wb-prop-notecard-open"
                onClick={() => onOpenSelectedNote(singleNoteCard.noteId)}
                className="flex h-6 items-center gap-1 rounded-[7px] px-2 text-[11px] font-medium text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--accent)]"
              >
                <span>打开笔记</span>
                <ArrowUpRight className="h-3 w-3" />
              </button>
            </>
          )}
        </>
      )}

      {/* Sticky note tones */}
      {isOnlySticky && (
        <div className="flex items-center gap-1" role="group" aria-label="便签纸色">
          {STICKY_TONE_LIST.map((tone) => {
            const spec = STICKY_TONES[tone];
            const bg = theme === 'dark' ? spec.darkBg : spec.lightBg;
            const border = theme === 'dark' ? spec.darkBorder : spec.lightBorder;
            const active = currentStickyTone === tone;
            return (
              <button
                key={tone}
                type="button"
                title={spec.label}
                aria-label={`便签色 ${spec.label}`}
                onClick={() => onUpdateStyle({ stickyTone: tone })}
                className={`h-5 w-5 rounded-full transition-transform hover:scale-110 ${
                  active ? 'ring-2 ring-[var(--accent)] ring-offset-1 ring-offset-[var(--bg-elevated)]' : ''
                }`}
                style={{ backgroundColor: bg, border: `1px solid ${border}` }}
              />
            );
          })}
        </div>
      )}

      {/* Stroke / ink color */}
      {hasStroke && !isOnlySticky && !isOnlyNoteCard && (
        <div className="flex items-center gap-1" role="group" aria-label="描边颜色">
          {STROKE_SWATCHES.map((swatch) => {
            const color = theme === 'dark' ? swatch.swatchDark : swatch.swatchLight;
            const active = currentStroke === swatch.value;
            return (
              <button
                key={swatch.value}
                type="button"
                title={`描边：${swatch.label}`}
                aria-label={`描边 ${swatch.label}`}
                onClick={() => onUpdateStyle({ strokeColor: swatch.value })}
                className={`h-4.5 w-4.5 rounded-full transition-transform hover:scale-110 ${
                  active ? 'ring-2 ring-[var(--accent)] ring-offset-1 ring-offset-[var(--bg-elevated)]' : ''
                }`}
                style={{ backgroundColor: color }}
              />
            );
          })}
        </div>
      )}

      {/* Fill color */}
      {hasFill && (
        <>
          <div className="h-4 w-px bg-[var(--border-subtle)]" />
          <div className="flex items-center gap-1" role="group" aria-label="填充色">
            {FILL_SWATCHES.map((swatch) => {
              const color = theme === 'dark' ? swatch.swatchDark : swatch.swatchLight;
              const active = currentFill === swatch.value;
              return (
                <button
                  key={swatch.value}
                  type="button"
                  title={`填充：${swatch.label}`}
                  aria-label={`填充 ${swatch.label}`}
                  onClick={() => onUpdateStyle({ fillColor: swatch.value })}
                  className={`relative h-4.5 w-4.5 rounded-[5px] border border-[var(--border-subtle)] transition-transform hover:scale-110 ${
                    active ? 'ring-2 ring-[var(--accent)] ring-offset-1 ring-offset-[var(--bg-elevated)]' : ''
                  }`}
                  style={{
                    backgroundColor: swatch.value === 'transparent' ? 'transparent' : color,
                  }}
                >
                  {swatch.value === 'transparent' && (
                    <span className="pointer-events-none absolute inset-0 m-auto h-[1px] w-4 -rotate-45 bg-[var(--danger)]/70" />
                  )}
                </button>
              );
            })}
          </div>
        </>
      )}

      {/* Stroke width & dashed style */}
      {hasLineControls && (
        <>
          <div className="h-4 w-px bg-[var(--border-subtle)]" />
          <div className="flex items-center gap-0.5" role="group" aria-label="线宽">
            {STROKE_WIDTHS.map((w) => {
              const active = Math.abs(currentWidth - w.value) < 0.4;
              return (
                <button
                  key={w.value}
                  type="button"
                  title={`线宽：${w.label}`}
                  onClick={() => onUpdateStyle({ strokeWidth: w.value })}
                  className={`flex h-6 w-6 items-center justify-center rounded-[7px] transition-colors ${
                    active
                      ? 'bg-[var(--bg-active)] text-[var(--text-primary)]'
                      : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                  }`}
                >
                  <span
                    className="w-3.5 rounded-full bg-current"
                    style={{ height: `${Math.max(1.5, w.value)}px` }}
                  />
                </button>
              );
            })}
            {hasDashControl && (
              <button
                type="button"
                title={currentStrokeStyle === 'dashed' ? '切换实线' : '切换虚线'}
                aria-label="切换虚实线"
                onClick={() =>
                  onUpdateStyle({
                    strokeStyle: currentStrokeStyle === 'dashed' ? 'solid' : 'dashed',
                  })
                }
                className={`ml-0.5 flex h-6 items-center rounded-[7px] px-1.5 text-[11px] transition-colors ${
                  currentStrokeStyle === 'dashed'
                    ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                    : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                }`}
              >
                {currentStrokeStyle === 'dashed' ? '虚线' : '实线'}
              </button>
            )}
          </div>
        </>
      )}

      {/* Connector routing & arrowhead */}
      {hasConnector && (
        <>
          <div className="h-4 w-px bg-[var(--border-subtle)]" />
          <div className="flex items-center gap-0.5" role="group" aria-label="连线形态">
            <button
              type="button"
              title="直线"
              onClick={() => onUpdateStyle({ routing: 'straight' })}
              className={`flex h-6 items-center gap-1 rounded-[7px] px-1.5 text-[11px] transition-colors ${
                currentRouting === 'straight'
                  ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)]'
              }`}
            >
              <Minus className="h-3 w-3" />
              直线
            </button>
            <button
              type="button"
              title="曲线"
              onClick={() => onUpdateStyle({ routing: 'curved' })}
              className={`flex h-6 items-center gap-1 rounded-[7px] px-1.5 text-[11px] transition-colors ${
                currentRouting === 'curved'
                  ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)]'
              }`}
            >
              <Spline className="h-3 w-3" />
              曲线
            </button>
            <button
              type="button"
              title={currentEndArrowhead === 'arrow' ? '切换无箭头连线' : '显示终点箭头'}
              onClick={() =>
                onUpdateStyle({
                  endArrowhead: currentEndArrowhead === 'arrow' ? 'none' : 'arrow',
                })
              }
              className={`flex h-6 items-center gap-1 rounded-[7px] px-1.5 text-[11px] transition-colors ${
                currentEndArrowhead === 'arrow'
                  ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)]'
              }`}
            >
              <ArrowRight className="h-3 w-3" />
              箭头
            </button>
          </div>
        </>
      )}

      {/* Font size */}
      {hasText && (
        <>
          <div className="h-4 w-px bg-[var(--border-subtle)]" />
          <div className="flex items-center gap-0.5" role="group" aria-label="字号">
            {FONT_SIZES.map((sz) => {
              const active = currentFontSize === sz;
              return (
                <button
                  key={sz}
                  type="button"
                  onClick={() => onUpdateStyle({ fontSize: sz })}
                  className={`flex h-6 min-w-[24px] items-center justify-center rounded-[6px] px-1 text-[11px] tabular-nums transition-colors ${
                    active
                      ? 'bg-[var(--bg-active)] font-medium text-[var(--text-primary)]'
                      : 'text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                  }`}
                >
                  {sz}
                </button>
              );
            })}
          </div>
        </>
      )}

      {/* Opacity & Selection Actions */}
      {hasSelection && (
        <>
          <div className="h-4 w-px bg-[var(--border-subtle)]" />
          <label className="flex items-center gap-1.5 text-[11px] text-[var(--text-muted)]">
            <span>透明</span>
            <input
              type="range"
              min={20}
              max={100}
              step={5}
              value={Math.round(currentOpacity * 100)}
              aria-label="不透明度"
              onChange={(e) => onUpdateStyle({ opacity: Number(e.target.value) / 100 })}
              className="h-1 w-14 accent-[var(--accent)]"
            />
          </label>

          <div className="h-4 w-px bg-[var(--border-subtle)]" />
          <div className="flex items-center gap-0.5">
            <button
              type="button"
              title="置于顶层"
              aria-label="置于顶层"
              onClick={onBringToFront}
              className="flex h-6 w-6 items-center justify-center rounded-[7px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <ArrowUpToLine className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              title="置于底层"
              aria-label="置于底层"
              onClick={onSendToBack}
              className="flex h-6 w-6 items-center justify-center rounded-[7px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <ArrowDownToLine className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              title="创建副本 (⌘D)"
              aria-label="创建副本"
              onClick={onDuplicate}
              className="flex h-6 w-6 items-center justify-center rounded-[7px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Copy className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              title="删除 (Delete)"
              aria-label="删除选中元素"
              onClick={onDelete}
              className="flex h-6 w-6 items-center justify-center rounded-[7px] text-[var(--text-muted)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
            >
              <Trash2 className="h-3.5 w-3.5" />
            </button>
          </div>
        </>
      )}
    </div>
  );
}

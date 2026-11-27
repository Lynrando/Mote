import {
  ArrowUpRight,
  Circle,
  Diamond,
  FileText,
  Frame,
  Hand,
  ImagePlus,
  MousePointer2,
  PenTool,
  Square,
  StickyNote,
  Type,
  type LucideIcon,
} from 'lucide-react';
import type { WhiteboardTool } from './types';

interface ToolItem {
  id: WhiteboardTool;
  label: string;
  shortcut: string;
  icon: LucideIcon;
  dividerBefore?: boolean;
}

const DOCK_TOOLS: readonly ToolItem[] = [
  { id: 'select', label: '选择', shortcut: 'V', icon: MousePointer2 },
  { id: 'hand', label: '抓手平移', shortcut: 'H', icon: Hand },
  { id: 'pen', label: '压感画笔', shortcut: 'P', icon: PenTool, dividerBefore: true },
  { id: 'rect', label: '矩形卡片', shortcut: 'R', icon: Square },
  { id: 'ellipse', label: '椭圆', shortcut: 'O', icon: Circle },
  { id: 'diamond', label: '菱形', shortcut: 'D', icon: Diamond },
  { id: 'sticky', label: '便签', shortcut: 'S', icon: StickyNote },
  { id: 'arrow', label: '智能箭头', shortcut: 'A', icon: ArrowUpRight },
  { id: 'text', label: '自由文本', shortcut: 'T', icon: Type },
  { id: 'frame', label: '分组画框', shortcut: 'F', icon: Frame },
  { id: 'image', label: '插入图片', shortcut: 'I', icon: ImagePlus, dividerBefore: true },
  { id: 'noteCard', label: 'Mote 笔记卡片', shortcut: 'N', icon: FileText },
];

export interface WhiteboardToolbarProps {
  activeTool: WhiteboardTool;
  onSelectTool: (tool: WhiteboardTool) => void;
  disabled?: boolean;
}

export function WhiteboardToolbar({
  activeTool,
  onSelectTool,
  disabled = false,
}: WhiteboardToolbarProps) {
  return (
    <div
      data-testid="whiteboard-dock"
      className="pointer-events-auto flex max-w-[calc(100%-24px)] items-center gap-0.5 overflow-x-auto rounded-[16px] bg-[var(--bg-elevated)]/92 px-1.5 py-1.5 backdrop-blur-md"
      style={{ boxShadow: 'var(--shadow-popover)' }}
      role="toolbar"
      aria-label="白板绘图工具"
    >
      {DOCK_TOOLS.map((item) => {
        const Icon = item.icon;
        const active =
          activeTool === item.id || (item.id === 'arrow' && activeTool === 'line');
        return (
          <div key={item.id} className="flex items-center">
            {item.dividerBefore && (
              <div className="mx-1 h-5 w-px shrink-0 bg-[var(--border-subtle)]" />
            )}
            <button
              type="button"
              disabled={disabled}
              data-testid={`wb-tool-${item.id}`}
              data-active={active ? 'true' : 'false'}
              title={`${item.label} (${item.shortcut})`}
              aria-label={`${item.label} (${item.shortcut})`}
              aria-pressed={active}
              onClick={() => onSelectTool(item.id)}
              className={`group relative flex h-9 w-9 shrink-0 items-center justify-center rounded-[11px] transition-all duration-150 ${
                active
                  ? 'bg-[var(--text-primary)] text-[var(--bg-paper)] shadow-xs'
                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
              }`}
            >
              <Icon className="h-[17px] w-[17px]" strokeWidth={1.75} />
              <span
                className={`pointer-events-none absolute bottom-0.5 right-1 font-mono text-[8.5px] leading-none ${
                  active ? 'text-[var(--bg-paper)]/65' : 'text-[var(--text-muted)]/75'
                }`}
              >
                {item.shortcut}
              </span>
            </button>
          </div>
        );
      })}
    </div>
  );
}

import { Keyboard, X } from 'lucide-react';
import { useEffect, useMemo } from 'react';

export interface ShortcutsModalProps {
  open: boolean;
  onClose: () => void;
  quickNoteHotkey?: string;
}

interface ShortcutItem {
  label: string;
  keys: string[];
  altKeys?: string[];
}

interface ShortcutGroup {
  title: string;
  items: ShortcutItem[];
}

function isMacOS(): boolean {
  if (typeof navigator === 'undefined') return true;
  return /mac|iphone|ipad|ipod/i.test(navigator.platform || navigator.userAgent || '');
}

function splitHotkeyTokens(hotkey: string): string[] {
  return hotkey
    .split('+')
    .map((s) => s.trim())
    .filter(Boolean);
}

function KeyCapGroup({ keys }: { keys: string[] }) {
  return (
    <span className="inline-flex items-center gap-1">
      {keys.map((key, idx) => (
        <kbd key={`${key}-${idx}`} className="mote-kbd">
          {key}
        </kbd>
      ))}
    </span>
  );
}

export function ShortcutsModal({
  open,
  onClose,
  quickNoteHotkey = 'Alt+Space',
}: ShortcutsModalProps) {
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  const { leftGroups, rightGroups } = useMemo<{
    leftGroups: ShortcutGroup[];
    rightGroups: ShortcutGroup[];
  }>(() => {
    const mac = isMacOS();
    const mod = mac ? '⌘' : 'Ctrl';
    const quickTokens = splitHotkeyTokens(quickNoteHotkey || 'Alt+Space');

    const left: ShortcutGroup[] = [
      {
        title: '导航与全局',
        items: [
          { label: '全局搜索与最近打开', keys: [mod, 'K'] },
          { label: '新建空白文档', keys: [mod, 'N'] },
          { label: '导航后退 / 前进', keys: [mod, '['], altKeys: [mod, ']'] },
          { label: '后退 / 前进（备选）', keys: ['Alt', '←'], altKeys: ['Alt', '→'] },
          { label: '收起 / 展开侧栏', keys: [mod, '\\'] },
          { label: '专注写作模式', keys: [mod, '.'] },
          { label: '打开 / 关闭快捷键速查', keys: [mod, '/'] },
          { label: '桌面端随手记窗口', keys: quickTokens },
        ],
      },
      {
        title: '双链与跳转',
        items: [
          { label: '插入文档双链', keys: ['[['] },
          { label: '补全目标文档标题', keys: ['[[笔记#'] },
          { label: '提及文档', keys: ['@'] },
          { label: '平滑跳转并高亮标题', keys: ['点击双链'] },
        ],
      },
      {
        title: '侧栏与目录',
        items: [
          { label: '重命名选中目录', keys: ['F2'] },
          { label: '目录右键快捷菜单', keys: ['右键目录'] },
        ],
      },
      {
        title: '无限白板（Mote Canvas）',
        items: [
          { label: '选择 / 抓手 / 画笔', keys: ['V / H / P'] },
          { label: '矩形 / 椭圆 / 菱形 / 便签', keys: ['R / O / D / S'] },
          { label: '箭头 / 文本 / 画框 / 图片 / 笔记卡', keys: ['A / T / F / I / N'] },
          { label: '平移画布 / 缩放画布', keys: ['Space+拖拽'], altKeys: [mod, '滚轮'] },
          { label: '适应画布内容 / 重置 100%', keys: ['⇧', '1'], altKeys: [mod, '0'] },
          { label: '撤销 / 重做 / 创建副本', keys: [mod, 'Z'], altKeys: [mod, 'D'] },
          { label: '行内编辑文字 / 跳转笔记卡', keys: ['双击元素'] },
          { label: '拖拽侧栏笔记 / 目录附加到白板', keys: ['拖入画布'] },
          { label: '空白处右键附加 / 新建笔记卡', keys: ['右键画布'] },
        ],
      },
    ];

    const right: ShortcutGroup[] = [
      {
        title: '页内查找与替换',
        items: [
          { label: '打开页内查找', keys: [mod, 'F'] },
          {
            label: '打开查找与替换',
            keys: mac ? ['⌘', '⌥', 'F'] : ['Ctrl', 'H'],
          },
          { label: '下一处 / 上一处匹配', keys: ['Enter'], altKeys: ['⇧', 'Enter'] },
          { label: '关闭查找栏', keys: ['Esc'] },
        ],
      },
      {
        title: '富文本与块语法',
        items: [
          { label: '斜杠菜单（支持拼音与模板）', keys: ['/'] },
          { label: '一至四级标题', keys: ['#', 'Space'] },
          { label: '折叠标题（H1–H4）', keys: ['>#', 'Space'] },
          { label: '行内 / 块级数学公式', keys: ['$...$'], altKeys: ['$$'] },
          { label: 'Mermaid 流程图块', keys: ['```mermaid'] },
          { label: '待办 / 引用块', keys: ['[]', 'Space'], altKeys: ['>', 'Space'] },
          { label: '加粗 / 斜体 / 下划线 / 代码', keys: [mod, 'B / I / U / E'] },
        ],
      },
      {
        title: '多栏排版与大纲',
        items: [
          { label: '插入 2 / 3 / 4 栏布局', keys: ['/2col'], altKeys: ['/3col'] },
          { label: '自由调整栏宽', keys: ['拖拽分隔线'] },
          { label: '右侧极淡大纲跳转', keys: ['悬停右侧刻度'] },
        ],
      },
    ];

    return { leftGroups: left, rightGroups: right };
  }, [quickNoteHotkey]);

  if (!open) return null;

  const renderGroup = (group: ShortcutGroup) => (
    <section key={group.title}>
      <h3 className="mb-2 text-[11px] font-medium tracking-wide text-[var(--text-muted)]">
        {group.title}
      </h3>
      <div className="space-y-1.5">
        {group.items.map((item) => (
          <div
            key={item.label}
            className="flex items-center justify-between gap-3 rounded-[8px] px-2 py-1 text-xs transition-colors hover:bg-[var(--bg-subtle)]"
          >
            <span className="text-[var(--text-primary)]">{item.label}</span>
            <span className="flex shrink-0 items-center gap-1.5">
              <KeyCapGroup keys={item.keys} />
              {item.altKeys && (
                <>
                  <span className="text-[10px] text-[var(--text-muted)]">/</span>
                  <KeyCapGroup keys={item.altKeys} />
                </>
              )}
            </span>
          </div>
        ))}
      </div>
    </section>
  );

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[1px]"
      onClick={onClose}
      data-testid="shortcuts-modal-backdrop"
    >
      <div
        role="dialog"
        aria-label="快捷键速查"
        data-testid="shortcuts-modal"
        className="mote-popover flex max-h-[84dvh] w-full max-w-2xl flex-col overflow-hidden rounded-[16px]"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="flex shrink-0 items-center justify-between border-b border-[var(--border-faint)] px-5 py-3.5">
          <div className="flex items-center gap-2">
            <Keyboard className="h-4 w-4 text-[var(--icon-primary)] opacity-70" />
            <h2 className="text-sm font-medium text-[var(--text-primary)]">快捷键速查</h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭快捷键速查"
            className="rounded-[8px] p-1 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Dual-column body */}
        <div className="flex-1 overflow-y-auto px-5 py-4 mote-scroll">
          <div className="grid grid-cols-1 gap-x-8 gap-y-5 md:grid-cols-2">
            <div className="space-y-5">{leftGroups.map(renderGroup)}</div>
            <div className="space-y-5">{rightGroups.map(renderGroup)}</div>
          </div>
        </div>

        {/* Quiet footer */}
        <div className="flex shrink-0 items-center justify-between border-t border-[var(--border-faint)] px-5 py-2.5 text-[11px] text-[var(--text-muted)]">
          <span>支持鼠标侧键前进 / 后退</span>
          <span className="inline-flex items-center gap-1.5">
            按 <kbd className="mote-kbd">Esc</kbd> 关闭
          </span>
        </div>
      </div>
    </div>
  );
}

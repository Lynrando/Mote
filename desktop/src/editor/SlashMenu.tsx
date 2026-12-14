import React, { useEffect, useState } from 'react';
import type { Editor } from '@tiptap/react';
import {
  Code,
  Columns2,
  FileCode,
  Heading1,
  Heading2,
  Heading3,
  Image as ImageIcon,
  Layers,
  List,
  ListOrdered,
  ListTodo,
  MessageSquareQuote,
  Minus,
  Quote,
  Shapes,
  Sigma,
  Table,
} from 'lucide-react';

export interface SlashCommandItem {
  id: string;
  title: string;
  subtitle: string;
  keywords: string[];
  icon: React.ReactNode;
  run: (editor: Editor) => void;
}

export function buildSlashCommands(opts: {
  lastCodeLang?: string;
  onCreateEmbeddedCanvas?: () => void;
  onInsertCollection?: () => void;
}): SlashCommandItem[] {
  const codeLang = opts.lastCodeLang || 'typescript';
  return [
    {
      id: 'h1',
      title: 'Heading 1',
      subtitle: 'Large section title',
      keywords: ['h1', 'heading', 'title', 'bt', 'biaoti', '标题'],
      icon: <Heading1 className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleHeading({ level: 1 }).run(),
    },
    {
      id: 'h2',
      title: 'Heading 2',
      subtitle: 'Medium section title',
      keywords: ['h2', 'heading', 'bt2', '标题'],
      icon: <Heading2 className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleHeading({ level: 2 }).run(),
    },
    {
      id: 'h3',
      title: 'Heading 3',
      subtitle: 'Small section title',
      keywords: ['h3', 'heading', 'bt3', '标题'],
      icon: <Heading3 className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleHeading({ level: 3 }).run(),
    },
    {
      id: 'bullet',
      title: 'Bullet List',
      subtitle: 'Unordered list',
      keywords: ['bullet', 'ul', 'list', 'lb', 'liebiao', '列表'],
      icon: <List className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleBulletList().run(),
    },
    {
      id: 'ordered',
      title: 'Numbered List',
      subtitle: 'Ordered list',
      keywords: ['numbered', 'ol', 'ordered', 'xuhao', '有序'],
      icon: <ListOrdered className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleOrderedList().run(),
    },
    {
      id: 'todo',
      title: 'Task List',
      subtitle: 'Checkboxes & todos',
      keywords: ['todo', 'task', 'check', 'daiban', '待办'],
      icon: <ListTodo className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleTaskList().run(),
    },
    {
      id: 'toggle',
      title: 'Toggle List',
      subtitle: 'Collapsible block',
      keywords: ['toggle', 'collapse', 'details', 'zd', 'zhedie', '折叠'],
      icon: <List className="h-4 w-4" />,
      run: (ed) =>
        ed.chain().focus().insertContent({
          type: 'toggleBlock',
          attrs: { open: true },
          content: [
            { type: 'toggleBlockSummary', content: [{ type: 'text', text: 'Toggle title' }] },
            { type: 'toggleBlockContent', content: [{ type: 'paragraph' }] },
          ],
        }).run(),
    },
    {
      id: 'callout',
      title: 'Callout',
      subtitle: 'Highlighted note box',
      keywords: ['callout', 'tip', 'info', 'ts', 'tishi', '提示'],
      icon: <MessageSquareQuote className="h-4 w-4" />,
      run: (ed) =>
        ed.chain().focus().insertContent({
          type: 'callout',
          attrs: { variant: 'info', emoji: '💡' },
          content: [{ type: 'paragraph' }],
        }).run(),
    },
    {
      id: 'quote',
      title: 'Blockquote',
      subtitle: 'Quoted excerpt',
      keywords: ['quote', 'blockquote', 'yy', 'yinyong', '引用'],
      icon: <Quote className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleBlockquote().run(),
    },
    {
      id: 'code',
      title: 'Code Block',
      subtitle: `Syntax highlighted (${codeLang})`,
      keywords: ['code', 'dm', 'daima', '代码'],
      icon: <Code className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().setCodeBlock({ language: codeLang }).run(),
    },
    {
      id: 'mermaid',
      title: 'Mermaid Diagram',
      subtitle: 'Flowchart, sequence, ER, mindmap',
      keywords: ['mermaid', 'diagram', 'chart', 'lct', 'liuchengtu', '流程图'],
      icon: <Shapes className="h-4 w-4" />,
      run: (ed) =>
        ed.chain().focus().insertContent({
          type: 'codeBlock',
          attrs: { language: 'mermaid' },
          content: [{ type: 'text', text: 'flowchart LR\n  A[Idea] --> B[Mote]\n  B --> C[Action]' }],
        }).run(),
    },
    {
      id: 'html',
      title: 'Live HTML Block',
      subtitle: 'Sandboxed interactive widget',
      keywords: ['html', 'widget', 'dashboard', 'card', '网页'],
      icon: <FileCode className="h-4 w-4" />,
      run: (ed) =>
        ed.chain().focus().insertContent({
          type: 'htmlBlock',
          attrs: {
            html: '<div style="padding:14px;border-radius:10px;background:var(--mote-surface);border:1px solid var(--mote-border)"><strong>Live HTML Block</strong><p style="margin:6px 0 0;font-size:13px;color:var(--mote-muted)">Interactive widget powered by window.mote</p></div>',
            state: '{}',
          },
        }).run(),
    },
    {
      id: 'math',
      title: 'Block Equation',
      subtitle: 'LaTeX math block',
      keywords: ['math', 'latex', 'equation', 'gs', 'gongshi', '公式'],
      icon: <Sigma className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().insertContent({ type: 'blockMath', attrs: { latex: '' } }).run(),
    },
    {
      id: 'table',
      title: 'Table',
      subtitle: '3×3 GFM table',
      keywords: ['table', 'bg', 'biaoge', '表格'],
      icon: <Table className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run(),
    },
    {
      id: 'columns',
      title: '2 Columns',
      subtitle: 'Side-by-side layout',
      keywords: ['columns', 'col', 'fl', 'fenlan', '分栏'],
      icon: <Columns2 className="h-4 w-4" />,
      run: (ed) =>
        ed.chain().focus().insertContent({
          type: 'columnList',
          attrs: { columns: 2 },
          content: [
            { type: 'column', content: [{ type: 'paragraph' }] },
            { type: 'column', content: [{ type: 'paragraph' }] },
          ],
        }).run(),
    },
    {
      id: 'image',
      title: 'Image',
      subtitle: 'Upload local image',
      keywords: ['image', 'img', 'photo', 'tp', 'tupian', '图片'],
      icon: <ImageIcon className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().insertContent({ type: 'moteImage', attrs: { sha256: '' } }).run(),
    },
    {
      id: 'divider',
      title: 'Divider',
      subtitle: 'Horizontal rule',
      keywords: ['divider', 'hr', 'line', 'fgx', '分割线'],
      icon: <Minus className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().setHorizontalRule().run(),
    },
    ...(opts.onCreateEmbeddedCanvas
      ? [
          {
            id: 'canvas',
            title: 'Embedded Canvas',
            subtitle: 'Insert vector whiteboard',
            keywords: ['canvas', 'whiteboard', 'board', 'hb', 'huaban', '画板'],
            icon: <Shapes className="h-4 w-4" />,
            run: () => opts.onCreateEmbeddedCanvas?.(),
          },
        ]
      : []),
    ...(opts.onInsertCollection
      ? [
          {
            id: 'collection',
            title: 'Embedded Collection',
            subtitle: 'Embed a multi-view database',
            keywords: ['collection', 'database', 'db', 'sjk', '集合'],
            icon: <Layers className="h-4 w-4" />,
            run: () => opts.onInsertCollection?.(),
          },
        ]
      : []),
  ];
}

export function SlashCommandPopup({
  query,
  items,
  position,
  onSelect,
  onClose,
}: {
  query: string;
  items: SlashCommandItem[];
  position: { top: number; left: number };
  onSelect: (item: SlashCommandItem) => void;
  onClose: () => void;
}) {
  const q = query.trim().toLowerCase();
  const filtered = q
    ? items.filter(
        (it) =>
          it.title.toLowerCase().includes(q) ||
          it.subtitle.toLowerCase().includes(q) ||
          it.keywords.some((k) => k.includes(q)),
      )
    : items;

  const [sel, setSel] = useState(0);

  useEffect(() => {
    setSel(0);
  }, [q]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setSel((i) => (filtered.length ? (i + 1) % filtered.length : 0));
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        setSel((i) => (filtered.length ? (i - 1 + filtered.length) % filtered.length : 0));
      } else if (e.key === 'Enter' && filtered[sel]) {
        e.preventDefault();
        onSelect(filtered[sel]);
      } else if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [filtered, sel, onSelect, onClose]);

  if (filtered.length === 0) return null;

  return (
    <div
      style={{
        top: Math.min(position.top, window.innerHeight - 320),
        left: Math.min(position.left, window.innerWidth - 280),
      }}
      className="mote-glass fixed z-50 max-h-72 w-64 overflow-y-auto rounded-xl p-1.5 shadow-xl"
    >
      {filtered.map((item, idx) => (
        <button
          key={item.id}
          type="button"
          onMouseDown={(e) => {
            e.preventDefault();
            onSelect(item);
          }}
          className={`flex w-full items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-sm cursor-pointer ${
            idx === sel ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/8'
          }`}
        >
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md border border-[var(--mote-border)] bg-[var(--mote-surface-solid)]">
            {item.icon}
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate font-medium leading-tight">{item.title}</span>
            <span className="block truncate text-[11px] text-[var(--mote-muted)]">{item.subtitle}</span>
          </span>
        </button>
      ))}
    </div>
  );
}

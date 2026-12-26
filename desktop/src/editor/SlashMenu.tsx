import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { Editor, JSONContent } from '@tiptap/react';
import { TextSelection } from '@tiptap/pm/state';
import {
  ChevronRight,
  Code,
  Columns2,
  Columns3,
  FileCode,
  FileText,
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
  Paperclip,
  Pilcrow,
  Quote,
  Shapes,
  Sigma,
  Table,
} from 'lucide-react';

export type SlashSection = 'Basic' | 'Lists & Quotes' | 'Layout & Data' | 'Diagrams & Media';

export interface SlashCommandItem {
  id: string;
  section: SlashSection;
  title: string;
  subtitle: string;
  keywords: string[];
  icon: React.ReactNode;
  run: (editor: Editor) => void;
}

function insertToggleAndFocusSummary(ed: Editor, node: JSONContent) {
  ed.chain().focus().insertContent(node).run();
  const { $from } = ed.state.selection;
  let togglePos = -1;
  for (let d = $from.depth; d > 0; d--) {
    const name = $from.node(d).type.name;
    if (name === 'toggleHeading' || name === 'toggleBlock') {
      togglePos = $from.before(d);
      break;
    }
  }
  if (togglePos < 0 && $from.nodeBefore) {
    const name = $from.nodeBefore.type.name;
    if (name === 'toggleHeading' || name === 'toggleBlock') {
      togglePos = $from.pos - $from.nodeBefore.nodeSize;
    }
  }
  if (togglePos < 0 && $from.depth >= 1 && $from.index(0) > 0) {
    const prev = ed.state.doc.child($from.index(0) - 1);
    if (prev.type.name === 'toggleHeading' || prev.type.name === 'toggleBlock') {
      togglePos = $from.before(1) - prev.nodeSize;
    }
  }
  if (togglePos >= 0) {
    const summaryInner = togglePos + 2;
    const tr = ed.state.tr.setSelection(
      TextSelection.near(ed.state.doc.resolve(Math.min(summaryInner, ed.state.doc.content.size)), 1),
    );
    ed.view.dispatch(tr.scrollIntoView());
  }
}

export function buildSlashCommands(opts: {
  lastCodeLang?: string;
  onCreateEmbeddedCanvas?: () => void;
  onInsertCollection?: () => void;
  onEmbedNote?: () => void;
}): SlashCommandItem[] {
  const codeLang = opts.lastCodeLang || 'typescript';
  return [
    // Basic
    {
      id: 'text',
      section: 'Basic',
      title: 'Text',
      subtitle: 'Plain paragraph',
      keywords: ['p', 'text', 'paragraph', 'wb', 'wenben', '文本', '段落'],
      icon: <Pilcrow className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().setParagraph().run(),
    },
    {
      id: 'h1',
      section: 'Basic',
      title: 'Heading 1',
      subtitle: 'Large section title',
      keywords: ['h1', 'heading', 'title', 'bt', 'biaoti', '标题'],
      icon: <Heading1 className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleHeading({ level: 1 }).run(),
    },
    {
      id: 'h2',
      section: 'Basic',
      title: 'Heading 2',
      subtitle: 'Medium section title',
      keywords: ['h2', 'heading', 'bt2', '标题'],
      icon: <Heading2 className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleHeading({ level: 2 }).run(),
    },
    {
      id: 'h3',
      section: 'Basic',
      title: 'Heading 3',
      subtitle: 'Small section title',
      keywords: ['h3', 'heading', 'bt3', '标题'],
      icon: <Heading3 className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleHeading({ level: 3 }).run(),
    },
    {
      id: 'th1',
      section: 'Basic',
      title: 'Toggle Heading 1',
      subtitle: 'Collapsible H1 section',
      keywords: ['th1', 'toggle', 'heading', 'collapse', '折叠标题'],
      icon: <ChevronRight className="h-4 w-4" />,
      run: (ed) =>
        insertToggleAndFocusSummary(ed, {
          type: 'toggleHeading',
          attrs: { level: 1, open: true },
          content: [
            { type: 'toggleHeadingSummary' },
            { type: 'toggleHeadingContent', content: [{ type: 'paragraph' }] },
          ],
        }),
    },
    {
      id: 'th2',
      section: 'Basic',
      title: 'Toggle Heading 2',
      subtitle: 'Collapsible H2 section',
      keywords: ['th2', 'toggle', 'heading', 'collapse', '折叠标题'],
      icon: <ChevronRight className="h-4 w-4" />,
      run: (ed) =>
        insertToggleAndFocusSummary(ed, {
          type: 'toggleHeading',
          attrs: { level: 2, open: true },
          content: [
            { type: 'toggleHeadingSummary' },
            { type: 'toggleHeadingContent', content: [{ type: 'paragraph' }] },
          ],
        }),
    },
    {
      id: 'th3',
      section: 'Basic',
      title: 'Toggle Heading 3',
      subtitle: 'Collapsible H3 section',
      keywords: ['th3', 'toggle', 'heading', 'collapse', '折叠标题'],
      icon: <ChevronRight className="h-4 w-4" />,
      run: (ed) =>
        insertToggleAndFocusSummary(ed, {
          type: 'toggleHeading',
          attrs: { level: 3, open: true },
          content: [
            { type: 'toggleHeadingSummary' },
            { type: 'toggleHeadingContent', content: [{ type: 'paragraph' }] },
          ],
        }),
    },

    // Lists & Quotes
    {
      id: 'bullet',
      section: 'Lists & Quotes',
      title: 'Bullet List',
      subtitle: 'Unordered list',
      keywords: ['bullet', 'ul', 'list', 'lb', 'liebiao', '列表'],
      icon: <List className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleBulletList().run(),
    },
    {
      id: 'ordered',
      section: 'Lists & Quotes',
      title: 'Numbered List',
      subtitle: 'Ordered list',
      keywords: ['numbered', 'ol', 'ordered', 'xuhao', '有序'],
      icon: <ListOrdered className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleOrderedList().run(),
    },
    {
      id: 'todo',
      section: 'Lists & Quotes',
      title: 'Task List',
      subtitle: 'Checkboxes & todos',
      keywords: ['todo', 'task', 'check', 'daiban', '待办'],
      icon: <ListTodo className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleTaskList().run(),
    },
    {
      id: 'toggle',
      section: 'Lists & Quotes',
      title: 'Toggle List',
      subtitle: 'Collapsible block',
      keywords: ['toggle', 'collapse', 'details', 'zd', 'zhedie', '折叠'],
      icon: <ChevronRight className="h-4 w-4" />,
      run: (ed) =>
        insertToggleAndFocusSummary(ed, {
          type: 'toggleBlock',
          attrs: { open: true },
          content: [
            { type: 'toggleBlockSummary' },
            { type: 'toggleBlockContent', content: [{ type: 'paragraph' }] },
          ],
        }),
    },
    {
      id: 'callout',
      section: 'Lists & Quotes',
      title: 'Callout',
      subtitle: 'Highlighted note box',
      keywords: ['callout', 'tip', 'info', 'ts', 'tishi', '提示'],
      icon: <MessageSquareQuote className="h-4 w-4" />,
      run: (ed) =>
        ed
          .chain()
          .focus()
          .insertContent({
            type: 'callout',
            attrs: { variant: 'info', emoji: '💡' },
            content: [{ type: 'paragraph' }],
          })
          .run(),
    },
    {
      id: 'quote',
      section: 'Lists & Quotes',
      title: 'Blockquote',
      subtitle: 'Quoted excerpt',
      keywords: ['quote', 'blockquote', 'yy', 'yinyong', '引用'],
      icon: <Quote className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().toggleBlockquote().run(),
    },
    {
      id: 'divider',
      section: 'Lists & Quotes',
      title: 'Divider',
      subtitle: 'Horizontal rule',
      keywords: ['divider', 'hr', 'line', 'fgx', '分割线'],
      icon: <Minus className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().setHorizontalRule().run(),
    },

    // Layout & Data
    ...(opts.onInsertCollection
      ? [
          {
            id: 'collection',
            section: 'Layout & Data' as SlashSection,
            title: 'Embedded Collection',
            subtitle: 'Embed a multi-view database',
            keywords: ['collection', 'database', 'db', 'sjk', '集合'],
            icon: <Layers className="h-4 w-4" />,
            run: () => opts.onInsertCollection?.(),
          },
        ]
      : []),
    {
      id: 'table',
      section: 'Layout & Data',
      title: 'Table',
      subtitle: '3×3 GFM table',
      keywords: ['table', 'bg', 'biaoge', '表格'],
      icon: <Table className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run(),
    },
    {
      id: 'columns',
      section: 'Layout & Data',
      title: '2 Columns',
      subtitle: 'Side-by-side layout',
      keywords: ['columns', '2col', 'col', 'fl', 'fenlan', '分栏'],
      icon: <Columns2 className="h-4 w-4" />,
      run: (ed) =>
        ed
          .chain()
          .focus()
          .insertContent({
            type: 'columnList',
            attrs: { columns: 2 },
            content: [
              { type: 'column', content: [{ type: 'paragraph' }] },
              { type: 'column', content: [{ type: 'paragraph' }] },
            ],
          })
          .run(),
    },
    {
      id: 'columns3',
      section: 'Layout & Data',
      title: '3 Columns',
      subtitle: 'Three-column layout',
      keywords: ['3col', 'columns3', 'columns', 'three', 'sanlan', '三栏'],
      icon: <Columns3 className="h-4 w-4" />,
      run: (ed) =>
        ed
          .chain()
          .focus()
          .insertContent({
            type: 'columnList',
            attrs: { columns: 3 },
            content: [
              { type: 'column', content: [{ type: 'paragraph' }] },
              { type: 'column', content: [{ type: 'paragraph' }] },
              { type: 'column', content: [{ type: 'paragraph' }] },
            ],
          })
          .run(),
    },
    {
      id: 'code',
      section: 'Layout & Data',
      title: 'Code Block',
      subtitle: `Syntax highlighted (${codeLang})`,
      keywords: ['code', 'dm', 'daima', '代码'],
      icon: <Code className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().setCodeBlock({ language: codeLang }).run(),
    },
    {
      id: 'math',
      section: 'Layout & Data',
      title: 'Block Equation',
      subtitle: 'LaTeX math block',
      keywords: ['math', 'latex', 'equation', 'gs', 'gongshi', '公式'],
      icon: <Sigma className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().insertContent({ type: 'blockMath', attrs: { latex: '' } }).run(),
    },
    {
      id: 'html',
      section: 'Layout & Data',
      title: 'Live HTML Block',
      subtitle: 'Sandboxed interactive widget',
      keywords: ['html', 'widget', 'dashboard', 'card', '网页'],
      icon: <FileCode className="h-4 w-4" />,
      run: (ed) =>
        ed
          .chain()
          .focus()
          .insertContent({
            type: 'htmlBlock',
            attrs: {
              html: '<div style="padding:14px;border-radius:10px;background:var(--mote-surface);border:1px solid var(--mote-border)"><strong>Live HTML Block</strong><p style="margin:6px 0 0;font-size:13px;color:var(--mote-muted)">Interactive widget powered by window.mote</p></div>',
              state: '{}',
            },
          })
          .run(),
    },

    // Diagrams & Media
    {
      id: 'mermaid',
      section: 'Diagrams & Media',
      title: 'Mermaid Diagram',
      subtitle: 'Split editor & live diagram preview',
      keywords: ['mermaid', 'diagram', 'chart', 'mmd', 'lct', 'liuchengtu', '流程图'],
      icon: <Shapes className="h-4 w-4" />,
      run: (ed) =>
        ed
          .chain()
          .focus()
          .insertContent({
            type: 'codeBlock',
            attrs: { language: 'mermaid', initialMode: 'split' },
            content: [{ type: 'text', text: 'flowchart LR\n  A[Idea] --> B[Mote]\n  B --> C[Action]' }],
          })
          .run(),
    },
    {
      id: 'svg',
      section: 'Diagrams & Media',
      title: 'SVG Diagram',
      subtitle: 'Split editor & live vector SVG preview',
      keywords: ['svg', 'vector', 'diagram', 'graphic', 'shiliangtu', '矢量图', '示意图'],
      icon: <FileCode className="h-4 w-4" />,
      run: (ed) =>
        ed
          .chain()
          .focus()
          .insertContent({
            type: 'codeBlock',
            attrs: { language: 'svg', initialMode: 'split' },
            content: [
              {
                type: 'text',
                text: '<svg viewBox="0 0 420 120" xmlns="http://www.w3.org/2000/svg">\n  <title>SVG Diagram</title>\n  <rect x="16" y="24" width="120" height="72" rx="14" fill="#edf3ff" stroke="#3b82f6" stroke-width="2" />\n  <text x="76" y="65" text-anchor="middle" font-size="14" fill="#1e293b">Input</text>\n  <line x1="136" y1="60" x2="274" y2="60" stroke="#64748b" stroke-width="2" />\n  <polygon points="274,54 286,60 274,66" fill="#64748b" />\n  <rect x="286" y="24" width="118" height="72" rx="14" fill="#eaf7f0" stroke="#10b981" stroke-width="2" />\n  <text x="345" y="65" text-anchor="middle" font-size="14" fill="#1e293b">Output</text>\n</svg>',
              },
            ],
          })
          .run(),
    },
    ...(opts.onCreateEmbeddedCanvas
      ? [
          {
            id: 'canvas',
            section: 'Diagrams & Media' as SlashSection,
            title: 'Embedded Canvas',
            subtitle: 'Insert vector whiteboard',
            keywords: ['canvas', 'whiteboard', 'board', 'hb', 'huaban', '画板'],
            icon: <Shapes className="h-4 w-4" />,
            run: () => opts.onCreateEmbeddedCanvas?.(),
          },
        ]
      : []),
    {
      id: 'image',
      section: 'Diagrams & Media',
      title: 'Image',
      subtitle: 'Upload local image',
      keywords: ['image', 'img', 'photo', 'tp', 'tupian', '图片'],
      icon: <ImageIcon className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().insertContent({ type: 'moteImage', attrs: { sha256: '', autoPick: true } }).run(),
    },
    {
      id: 'file',
      section: 'Diagrams & Media',
      title: 'File / Attachment',
      subtitle: 'Attach PDF, audio, or document',
      keywords: ['file', 'attachment', 'attach', 'pdf', 'fj', 'fujian', '附件'],
      icon: <Paperclip className="h-4 w-4" />,
      run: (ed) => ed.chain().focus().insertContent({ type: 'moteAttachment', attrs: { sha256: '', autoPick: true } }).run(),
    },
    ...(opts.onEmbedNote
      ? [
          {
            id: 'embed',
            section: 'Diagrams & Media' as SlashSection,
            title: 'Embed Note',
            subtitle: 'Embed content from another note',
            keywords: ['embed', 'transclude', 'note', 'qr', 'qianru', '嵌入'],
            icon: <FileText className="h-4 w-4" />,
            run: () => opts.onEmbedNote?.(),
          },
        ]
      : []),
  ];
}

const SECTION_ORDER: SlashSection[] = ['Basic', 'Lists & Quotes', 'Layout & Data', 'Diagrams & Media'];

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

  const filtered = useMemo(() => {
    if (!q) return items;
    const scored = items
      .map((it) => {
        const titleLower = it.title.toLowerCase();
        let score = 0;
        if (it.keywords.some((k) => k === q) || it.id === q) score = 100;
        else if (titleLower.startsWith(q) || it.keywords.some((k) => k.startsWith(q))) score = 70;
        else if (titleLower.includes(q) || it.subtitle.toLowerCase().includes(q) || it.keywords.some((k) => k.includes(q))) score = 40;
        return { it, score };
      })
      .filter((x) => x.score > 0);
    scored.sort((a, b) => b.score - a.score);
    return scored.map((x) => x.it);
  }, [items, q]);

  const [sel, setSel] = useState(0);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);

  useEffect(() => {
    setSel(0);
  }, [q]);

  useEffect(() => {
    itemRefs.current[sel]?.scrollIntoView({ block: 'nearest' });
  }, [sel]);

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

  // Group when unfiltered (or keep section headers cleanly)
  const grouped = useMemo(() => {
    if (q) return [{ section: null as SlashSection | null, entries: filtered.map((item, idx) => ({ item, idx })) }];
    const bySec = new Map<SlashSection, Array<{ item: SlashCommandItem; idx: number }>>();
    filtered.forEach((item, idx) => {
      const arr = bySec.get(item.section) || [];
      arr.push({ item, idx });
      bySec.set(item.section, arr);
    });
    return SECTION_ORDER.filter((s) => bySec.has(s)).map((s) => ({
      section: s as SlashSection | null,
      entries: bySec.get(s)!,
    }));
  }, [filtered, q]);

  if (filtered.length === 0) return null;

  return (
    <div
      style={{
        top: Math.max(66, Math.min(position.top, window.innerHeight - 340)),
        left: Math.max(12, Math.min(position.left, window.innerWidth - 280)),
      }}
      className="mote-glass-popover mote-pop-in fixed z-50 max-h-80 w-68 overflow-y-auto rounded-[16px] p-1.5"
    >
      {grouped.map((g, gIdx) => (
        <div key={g.section ?? 'results'} className={gIdx > 0 ? 'mt-1.5 border-t border-[var(--mote-border)] pt-1.5' : ''}>
          {g.section && (
            <div className="px-2.5 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              {g.section}
            </div>
          )}
          {g.entries.map(({ item, idx }) => (
            <button
              key={item.id}
              ref={(el) => {
                itemRefs.current[idx] = el;
              }}
              type="button"
              data-active={idx === sel ? 'true' : undefined}
              onMouseEnter={() => setSel(idx)}
              onMouseDown={(e) => {
                e.preventDefault();
                onSelect(item);
              }}
              className={`mote-glass-menu-item flex w-full items-center gap-2.5 px-2.5 py-1.5 text-left text-sm cursor-pointer ${
                idx === sel ? 'text-[var(--mote-accent)]' : ''
              }`}
            >
              <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-[9px] bg-[var(--mote-wash-subtle)]">
                {item.icon}
              </span>
              <span className="min-w-0 flex-1">
                <span className="block truncate font-medium leading-tight">{item.title}</span>
                <span className="block truncate text-[11px] text-[var(--mote-muted)]">{item.subtitle}</span>
              </span>
            </button>
          ))}
        </div>
      ))}
    </div>
  );
}

import { Extension, ReactRenderer, type Editor, type JSONContent, type Range } from '@tiptap/react';
import Suggestion, {
  SuggestionPluginKey,
  exitSuggestion,
  type SuggestionProps,
} from '@tiptap/suggestion';
import {
  CheckSquare,
  Code2,
  Columns2,
  Columns3,
  Database,
  FolderInput,
  Hash,
  Heading1,
  Heading2,
  Heading3,
  Heading4,
  ImagePlus,
  LayoutGrid,
  LayoutTemplate,
  Lightbulb,
  Link2,
  List,
  ListCollapse,
  ListOrdered,
  Minus,
  Paperclip,
  PenTool,
  Pilcrow,
  Quote,
  Sigma,
  Table2,
  Workflow,
} from 'lucide-react';
import {
  SlashMenuList,
  type SlashMenuItem,
  type SlashMenuListHandle,
} from '../components/SlashMenu';
import type { EditorTemplateSummary, NoteEditorProps, SlashCommandEvent } from '../types';
import { insertColumns } from './columns';
import { getImeGuardStorage, isEditorComposing } from './imeGuard';
import { insertBlockMath, insertInlineMath } from './math';
import { NoteLinkMentionPluginKey, NoteLinkWikiPluginKey } from './noteLink';
import { setToggleBlock, setToggleHeading } from './toggleHeading';
import { insertWhiteboardBlock } from './whiteboardBlock';

export interface SlashCommandExtensionOptions {
  getNoteId: () => string;
  getOnSlashCommand: () => ((event: SlashCommandEvent) => void) | undefined;
  getOnPickFile: () => ((accept: 'image' | 'any') => void) | undefined;
  getTemplates?: () => EditorTemplateSummary[] | undefined;
  getOnApplyTemplate?: () => ((templateId: string) => void) | undefined;
  getOnInsertTemplate?: () => NoteEditorProps['onInsertTemplate'];
  getOnCreateWhiteboard?: () => NoteEditorProps['onCreateWhiteboard'];
  getOnOpenWhiteboardModal?: () => NoteEditorProps['onOpenWhiteboardModal'];
  getOnNotice?: () => ((message: string) => void) | undefined;
}

export function extractTemplateBlocks(
  raw: Record<string, unknown> | null | undefined,
): JSONContent[] {
  if (!raw || typeof raw !== 'object') return [];
  const doc = raw as JSONContent;
  if (doc.type === 'doc') {
    if (!Array.isArray(doc.content)) return [];
    return doc.content.filter(
      (item): item is JSONContent =>
        Boolean(item) && typeof item === 'object' && typeof item.type === 'string',
    );
  }
  if (typeof doc.type === 'string') {
    return [doc];
  }
  return [];
}

/**
 * Inserts expanded template blocks in place at `targetPos` without overwriting the rest of the note.
 * When `targetPos` sits inside an empty paragraph, replaces that empty paragraph cleanly.
 */
export function insertTemplateBlocksAtPos(
  editor: Editor,
  rawDoc: Record<string, unknown> | null | undefined,
  targetPos?: number,
): boolean {
  if (editor.isDestroyed || !editor.isEditable) return false;
  const blocks = extractTemplateBlocks(rawDoc);
  if (blocks.length === 0) return false;

  const docSize = editor.state.doc.content.size;
  const clampedPos = Math.max(
    0,
    Math.min(targetPos ?? editor.state.selection.from, docSize),
  );

  const $pos = editor.state.doc.resolve(clampedPos);
  const isEmptyPara =
    $pos.depth >= 1 &&
    $pos.parent.type.name === 'paragraph' &&
    $pos.parent.content.size === 0;

  if (isEmptyPara) {
    const blockStart = $pos.before($pos.depth);
    const blockEnd = $pos.after($pos.depth);
    return editor
      .chain()
      .focus()
      .insertContentAt({ from: blockStart, to: blockEnd }, blocks)
      .run();
  }

  return editor.chain().focus().insertContentAt(clampedPos, blocks).run();
}

const DEFAULT_MERMAID_SNIPPET = 'flowchart LR\n  A[开始] --> B[处理]\n  B --> C[完成]';

export function buildSlashMenuItems(deps: SlashCommandExtensionOptions): SlashMenuItem[] {
  const clearSlash = (editor: Editor, range: Range) =>
    editor.chain().focus().deleteRange(range);

  const items: SlashMenuItem[] = [
    // ---- 基础块 ----
    {
      id: 'paragraph',
      title: '正文',
      description: '普通文本段落',
      group: '基础块',
      primaryPinyin: ['zw', 'p'],
      pinyin: ['zw', 'dl', 'zhengwen', 'duanluo'],
      keywords: ['paragraph', 'text', 'normal', '正文', '段落'],
      icon: Pilcrow,
      action: ({ editor, range }) => {
        clearSlash(editor, range).setParagraph().run();
      },
    },
    {
      id: 'heading1',
      title: '一级标题',
      description: '大号章节标题',
      group: '基础块',
      primaryPinyin: ['bt', 'bt1', 'h1'],
      pinyin: ['bt', 'bt1', 'yjbt', 'biaoti'],
      keywords: ['heading', 'h1', 'title', '标题', '一级标题'],
      shortcut: '#',
      previewText: 'H1',
      previewTone: 'heading',
      icon: Heading1,
      action: ({ editor, range }) => {
        clearSlash(editor, range).setNode('heading', { level: 1 }).run();
      },
    },
    {
      id: 'heading2',
      title: '二级标题',
      description: '中号小节标题',
      group: '基础块',
      primaryPinyin: ['bt2', 'h2'],
      pinyin: ['bt', 'bt2', 'ejbt', 'biaoti'],
      keywords: ['heading', 'h2', 'subtitle', '标题', '二级标题'],
      shortcut: '##',
      previewText: 'H2',
      previewTone: 'heading',
      icon: Heading2,
      action: ({ editor, range }) => {
        clearSlash(editor, range).setNode('heading', { level: 2 }).run();
      },
    },
    {
      id: 'heading3',
      title: '三级标题',
      description: '小号子标题',
      group: '基础块',
      primaryPinyin: ['bt3', 'h3'],
      pinyin: ['bt', 'bt3', 'sjbt', 'biaoti'],
      keywords: ['heading', 'h3', '标题', '三级标题'],
      shortcut: '###',
      previewText: 'H3',
      previewTone: 'heading',
      icon: Heading3,
      action: ({ editor, range }) => {
        clearSlash(editor, range).setNode('heading', { level: 3 }).run();
      },
    },
    {
      id: 'heading4',
      title: '四级标题',
      description: '紧凑层级小标题',
      group: '基础块',
      primaryPinyin: ['bt4', 'h4'],
      pinyin: ['bt', 'bt4', 'sjbt', 'sijibiaoti', 'biaoti'],
      keywords: ['heading', 'h4', '标题', '四级标题'],
      shortcut: '####',
      previewText: 'H4',
      previewTone: 'heading',
      icon: Heading4,
      action: ({ editor, range }) => {
        clearSlash(editor, range).setNode('heading', { level: 4 }).run();
      },
    },
    {
      id: 'taskList',
      title: '待办列表',
      description: '可勾选的任务清单',
      group: '基础块',
      primaryPinyin: ['db', 'todo'],
      pinyin: ['db', 'dblb', 'rw', 'daiban'],
      keywords: ['task', 'todo', 'check', 'checkbox', '待办', '任务', '清单'],
      shortcut: '[]',
      icon: CheckSquare,
      action: ({ editor, range }) => {
        clearSlash(editor, range).toggleTaskList().run();
      },
    },
    {
      id: 'bulletList',
      title: '无序列表',
      description: '项目符号列表',
      group: '基础块',
      primaryPinyin: ['wx', 'ul'],
      pinyin: ['wx', 'wxlb', 'lb', 'wuxu'],
      keywords: ['bullet', 'list', 'ul', '无序列表', '列表'],
      shortcut: '-',
      icon: List,
      action: ({ editor, range }) => {
        clearSlash(editor, range).toggleBulletList().run();
      },
    },
    {
      id: 'orderedList',
      title: '有序列表',
      description: '自动编号列表',
      group: '基础块',
      primaryPinyin: ['yx', 'ol'],
      pinyin: ['yx', 'yxlb', 'bh', 'youxu'],
      keywords: ['ordered', 'number', 'ol', 'list', '有序列表', '编号'],
      shortcut: '1.',
      icon: ListOrdered,
      action: ({ editor, range }) => {
        clearSlash(editor, range).toggleOrderedList().run();
      },
    },
    {
      id: 'blockquote',
      title: '引用',
      description: '摘录或补充说明',
      group: '基础块',
      primaryPinyin: ['yy', 'quote'],
      pinyin: ['yy', 'yinyong'],
      keywords: ['quote', 'blockquote', '引用', '摘录'],
      shortcut: '>',
      icon: Quote,
      action: ({ editor, range }) => {
        clearSlash(editor, range).toggleBlockquote().run();
      },
    },

    // ---- 折叠标题 ----
    {
      id: 'toggleHeading1',
      title: '折叠一级标题',
      description: '可展开收起的一级大标题',
      group: '折叠标题',
      primaryPinyin: ['th1', 'zdbt', 'zdbt1'],
      pinyin: ['zdbt', 'zdbt1', 'zd1', 'zhedie', 'zhediebiaoti'],
      keywords: ['toggle', 'toggle heading', 'th1', 'h1', '折叠', '折叠标题', '折叠一级标题'],
      shortcut: '>#',
      previewText: '▸H1',
      previewTone: 'toggle',
      icon: ListCollapse,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        setToggleHeading(editor, 1);
      },
    },
    {
      id: 'toggleHeading2',
      title: '折叠二级标题',
      description: '可展开收起的二级小节标题',
      group: '折叠标题',
      primaryPinyin: ['th2', 'zdbt2'],
      pinyin: ['zdbt', 'zdbt2', 'zd2', 'zhedie', 'zhediebiaoti'],
      keywords: ['toggle', 'toggle heading', 'th2', 'h2', '折叠', '折叠标题', '折叠二级标题'],
      shortcut: '>##',
      previewText: '▸H2',
      previewTone: 'toggle',
      icon: ListCollapse,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        setToggleHeading(editor, 2);
      },
    },
    {
      id: 'toggleHeading3',
      title: '折叠三级标题',
      description: '可展开收起的三级子标题',
      group: '折叠标题',
      primaryPinyin: ['th3', 'zdbt3'],
      pinyin: ['zdbt', 'zdbt3', 'zd3', 'zhedie', 'zhediebiaoti'],
      keywords: ['toggle', 'toggle heading', 'th3', 'h3', '折叠', '折叠标题', '折叠三级标题'],
      shortcut: '>###',
      previewText: '▸H3',
      previewTone: 'toggle',
      icon: ListCollapse,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        setToggleHeading(editor, 3);
      },
    },
    {
      id: 'toggleHeading4',
      title: '折叠四级标题',
      description: '可展开收起的四级紧凑标题',
      group: '折叠标题',
      primaryPinyin: ['th4', 'zdbt4'],
      pinyin: ['zdbt', 'zdbt4', 'zd4', 'zhedie', 'zhediebiaoti'],
      keywords: ['toggle', 'toggle heading', 'th4', 'h4', '折叠', '折叠标题', '折叠四级标题'],
      shortcut: '>####',
      previewText: '▸H4',
      previewTone: 'toggle',
      icon: ListCollapse,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        setToggleHeading(editor, 4);
      },
    },
    {
      id: 'toggleBlock',
      title: '折叠列表',
      description: '可嵌套任意块的折叠分组',
      group: '折叠标题',
      primaryPinyin: ['toggle', 'zdlb', 'zd'],
      pinyin: ['zd', 'zdlb', 'zdk', 'zhedie', 'zhedieliebiao'],
      keywords: ['toggle', 'collapse', 'details', 'accordion', '折叠', '折叠列表', '折叠块'],
      shortcut: '>>',
      previewText: '▸',
      previewTone: 'toggle',
      icon: ListCollapse,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        setToggleBlock(editor);
      },
    },

    // ---- 布局 ----
    {
      id: 'columns2',
      title: '两栏布局',
      description: '创建可拖拽调宽的 2 栏并排排版',
      group: '布局',
      primaryPinyin: ['2col', '2l', 'ml', 'dl'],
      pinyin: ['2col', '2l', 'll', 'ml', 'dl', 'lianglan', 'duolan', 'columns', 'layout'],
      keywords: ['columns', 'column', '2col', '2l', 'layout', '两栏', '双栏', '多栏', '多栏排版', '布局'],
      shortcut: '/2col',
      previewText: '2栏',
      previewTone: 'layout',
      icon: Columns2,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        insertColumns(editor, 2);
      },
    },
    {
      id: 'columns3',
      title: '三栏布局',
      description: '创建可拖拽调宽的 3 栏并排排版',
      group: '布局',
      primaryPinyin: ['3col', '3l'],
      pinyin: ['3col', '3l', 'ml', 'dl', 'sanlan', 'duolan', 'columns', 'layout'],
      keywords: ['columns', 'column', '3col', '3l', 'layout', '三栏', '多栏', '多栏排版', '布局'],
      shortcut: '/3col',
      previewText: '3栏',
      previewTone: 'layout',
      icon: Columns3,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        insertColumns(editor, 3);
      },
    },
    {
      id: 'columns4',
      title: '四栏布局',
      description: '创建可拖拽调宽的 4 栏并排排版',
      group: '布局',
      primaryPinyin: ['4col', '4l'],
      pinyin: ['4col', '4l', 'ml', 'dl', 'silan', 'duolan', 'columns', 'layout'],
      keywords: ['columns', 'column', '4col', '4l', 'layout', '四栏', '多栏', '多栏排版', '布局'],
      shortcut: '/4col',
      previewText: '4栏',
      previewTone: 'layout',
      icon: LayoutGrid,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        insertColumns(editor, 4);
      },
    },

    // ---- 公式与图表 ----
    {
      id: 'inlineMath',
      title: '行内公式',
      description: '嵌入段落中的 KaTeX 数学公式',
      group: '公式与图表',
      primaryPinyin: ['gs', 'hngs', 'latex', 'math'],
      pinyin: ['gs', 'hngs', 'sx', 'gongshi', 'hangnei', 'shuxue'],
      keywords: ['math', 'latex', 'katex', 'inline', 'formula', '公式', '行内公式', '数学'],
      shortcut: '$x$',
      previewText: '∑',
      previewTone: 'math',
      icon: Sigma,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        insertInlineMath(editor, '', { openEditor: true });
      },
    },
    {
      id: 'blockMath',
      title: '块级公式',
      description: '独立居中渲染的 LaTeX 公式块',
      group: '公式与图表',
      primaryPinyin: ['kjs', 'kjgs', 'blockmath'],
      pinyin: ['kjs', 'kjgs', 'gs', 'kuaigongshi', 'gongshi', 'shuxue'],
      keywords: ['math', 'latex', 'katex', 'block', 'equation', 'formula', '公式', '块级公式', '行级公式'],
      shortcut: '$$',
      previewText: '∫x',
      previewTone: 'math',
      icon: Sigma,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        insertBlockMath(editor, '', { openEditor: true });
      },
    },
    {
      id: 'mermaid',
      title: 'Mermaid 图表',
      description: '流程图、时序图与架构图实时预览',
      group: '公式与图表',
      primaryPinyin: ['mermaid', 'lct', 'mmd'],
      pinyin: ['lct', 'tb', 'jgt', 'sxt', 'liuchengtu', 'tubiao'],
      keywords: [
        'mermaid',
        'diagram',
        'flowchart',
        'sequence',
        'chart',
        'graph',
        '图表',
        '流程图',
        '时序图',
        '架构图',
      ],
      shortcut: '```mmd',
      previewTone: 'diagram',
      icon: Workflow,
      action: ({ editor, range }) => {
        clearSlash(editor, range)
          .insertContent({
            type: 'codeBlock',
            attrs: { language: 'mermaid' },
            content: [{ type: 'text', text: DEFAULT_MERMAID_SNIPPET }],
          })
          .run();
      },
    },
    {
      id: 'whiteboard',
      title: '白板',
      description: '嵌入 Mote 无限画布（图形、压感笔、智能箭头与笔记卡片）',
      group: '公式与图表',
      primaryPinyin: ['wb', 'bb', 'board', '白板'],
      pinyin: ['wb', 'bb', 'baiban', 'huaban', 'board', 'whiteboard', 'canvas'],
      keywords: [
        'wb',
        'bb',
        'board',
        'whiteboard',
        'canvas',
        'sketch',
        'draw',
        '白板',
        '画板',
        '无限画布',
      ],
      shortcut: '/wb',
      previewTone: 'diagram',
      icon: PenTool,
      action: ({ editor, range }) => {
        clearSlash(editor, range).setTextSelection(range.from).run();
        const savedPos = Math.max(0, Math.min(range.from, editor.state.doc.content.size));
        const createFn = deps.getOnCreateWhiteboard?.();
        if (createFn) {
          void Promise.resolve(createFn())
            .then((created) => {
              if (!created || editor.isDestroyed) return;
              const inserted = insertWhiteboardBlock(
                editor,
                { whiteboardId: created.id, title: created.title || '未命名白板', height: 360 },
                savedPos,
              );
              if (inserted) {
                deps.getOnOpenWhiteboardModal?.()?.(created.id, {
                  title: created.title || '未命名白板',
                });
              }
            })
            .catch(() => {
              deps.getOnNotice?.()?.('创建白板失败');
            });
          return;
        }
        deps.getOnSlashCommand()?.({
          command: 'whiteboard',
          query: '',
          noteId: deps.getNoteId(),
        });
      },
    },

    // ---- 媒体与高级 ----
    {
      id: 'codeBlock',
      title: '代码块',
      description: '支持语法高亮、Mermaid 与一键复制',
      group: '媒体与高级',
      primaryPinyin: ['dm', 'code'],
      pinyin: ['dm', 'dmk', 'daima'],
      keywords: ['code', 'codeblock', 'pre', 'snippet', '代码', '代码块'],
      shortcut: '```',
      icon: Code2,
      action: ({ editor, range }) => {
        clearSlash(editor, range).setCodeBlock().run();
      },
    },
    {
      id: 'callout',
      title: '提示块 Callout',
      description: '带图标与柔和底色的高亮卡片',
      group: '媒体与高级',
      primaryPinyin: ['ts', 'callout'],
      pinyin: ['ts', 'tsk', 'gl', 'glk', 'tishi'],
      keywords: ['callout', 'tip', 'info', 'warn', 'alert', 'note', '提示', '提示块', '高亮块'],
      shortcut: ':::',
      icon: Lightbulb,
      action: ({ editor, range }) => {
        clearSlash(editor, range).wrapIn('callout', { variant: 'info', emoji: '💡' }).run();
      },
    },
    {
      id: 'table',
      title: '表格',
      description: '极简行列数据表格',
      group: '媒体与高级',
      primaryPinyin: ['bg', 'table'],
      pinyin: ['bg', 'biaoge'],
      keywords: ['table', 'grid', '表格'],
      icon: Table2,
      action: ({ editor, range }) => {
        clearSlash(editor, range).insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run();
      },
    },
    {
      id: 'image',
      title: '图片',
      description: '本地秒显 CAS 图片块',
      group: '媒体与高级',
      primaryPinyin: ['tp', 'img'],
      pinyin: ['tp', 'ct', 'tupian'],
      keywords: ['image', 'img', 'photo', 'picture', '图片', '插图'],
      icon: ImagePlus,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        deps.getOnPickFile()?.('image');
      },
    },
    {
      id: 'attachment',
      title: '附件',
      description: '插入文件卡片并本地离线缓存',
      group: '媒体与高级',
      primaryPinyin: ['fj', 'file'],
      pinyin: ['fj', 'wd', 'fujian', 'wenjian'],
      keywords: ['file', 'attachment', 'upload', '附件', '文件'],
      icon: Paperclip,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        deps.getOnPickFile()?.('any');
      },
    },
    {
      id: 'noteLink',
      title: '双链 / 提及笔记',
      description: '插入 [[双链]] 或 @提及 关联其他笔记',
      group: '媒体与高级',
      primaryPinyin: ['sl', 'link', 'mention', '双链'],
      pinyin: ['sl', 'tj', 'shuanglian', 'tiji', 'biji', 'wikilink'],
      keywords: ['link', 'mention', 'wikilink', 'notelink', '双链', '提及', '笔记', '引用笔记'],
      shortcut: '[[',
      icon: Link2,
      action: ({ editor, range }) => {
        clearSlash(editor, range).run();
        editor.chain().focus().insertContent('[[').run();
      },
    },
    {
      id: 'horizontalRule',
      title: '分割线',
      description: '分隔不同段落主题',
      group: '媒体与高级',
      primaryPinyin: ['fgx', 'hr'],
      pinyin: ['fgx', 'fg', 'fengexian'],
      keywords: ['divider', 'hr', 'line', 'rule', '分割线', '分隔线'],
      shortcut: '---',
      icon: Minus,
      action: ({ editor, range }) => {
        clearSlash(editor, range).setHorizontalRule().run();
      },
    },

    // ---- 操作 ----
    {
      id: 'moveToFolder',
      title: '移入目录',
      description: '将当前笔记归入指定目录',
      group: '操作',
      primaryPinyin: ['f', 'yrml'],
      pinyin: ['f', 'ml', 'yrml', 'mulu'],
      keywords: ['folder', 'move', 'directory', '目录', '移入目录', '文件夹'],
      shortcut: '/f',
      icon: FolderInput,
      action: ({ editor, range, query }) => {
        clearSlash(editor, range).run();
        deps.getOnSlashCommand()?.({
          command: 'folder',
          query,
          noteId: deps.getNoteId(),
        });
      },
    },
    {
      id: 'moveToDatabase',
      title: '移入数据表',
      description: '将当前笔记加入数据表视图',
      group: '操作',
      primaryPinyin: ['sjb'],
      pinyin: ['f', 'sjb', 'yrsjb', 'shujubiao'],
      keywords: ['database', 'table', 'move', '数据表', '移入数据表'],
      shortcut: '/sjb',
      icon: Database,
      action: ({ editor, range, query }) => {
        clearSlash(editor, range).run();
        deps.getOnSlashCommand()?.({
          command: 'database',
          query,
          noteId: deps.getNoteId(),
        });
      },
    },
    {
      id: 'addTag',
      title: '添加标签',
      description: '为当前笔记添加 #标签',
      group: '操作',
      primaryPinyin: ['bq', 'tag'],
      pinyin: ['bq', 'tjbq', 'biaoqian'],
      keywords: ['tag', 'label', '标签', '添加标签'],
      shortcut: '#',
      icon: Hash,
      action: ({ editor, range, query }) => {
        clearSlash(editor, range).run();
        deps.getOnSlashCommand()?.({
          command: 'tag',
          query,
          noteId: deps.getNoteId(),
        });
      },
    },
  ];

  // ---- 模板片段 ----
  const templates = deps.getTemplates?.();
  const onInsertTemplate = deps.getOnInsertTemplate?.();
  const onApplyTemplate = deps.getOnApplyTemplate?.();
  if (templates && templates.length > 0 && (onInsertTemplate || onApplyTemplate)) {
    for (const tpl of templates) {
      items.push({
        id: `template:${tpl.id}`,
        title: tpl.name,
        description:
          tpl.description || (onInsertTemplate ? '在当前位置插入模板片段' : '套用此模板结构'),
        group: '模板片段',
        primaryPinyin: ['mb', 'tpl', 'template'],
        pinyin: ['mb', 'moban', 'tpl', 'pd', 'pianduan', 'template'],
        keywords: ['template', 'tpl', 'snippet', '模板', '模板片段', tpl.name, tpl.description ?? ''].filter(
          Boolean,
        ),
        previewText: tpl.icon || undefined,
        previewTone: 'template',
        icon: LayoutTemplate,
        action: ({ editor, range }) => {
          const insertFn = deps.getOnInsertTemplate?.();
          if (insertFn) {
            clearSlash(editor, range).setTextSelection(range.from).run();
            const savedPos = Math.max(0, Math.min(range.from, editor.state.doc.content.size));
            void Promise.resolve(insertFn(tpl.id))
              .then((rawDoc) => {
                if (editor.isDestroyed) return;
                const inserted = insertTemplateBlocksAtPos(editor, rawDoc, savedPos);
                if (inserted) {
                  deps.getOnNotice?.()?.(`已插入模板「${tpl.name}」`);
                }
              })
              .catch(() => {
                deps.getOnNotice?.()?.('插入模板失败');
              });
            return;
          }
          clearSlash(editor, range).run();
          deps.getOnApplyTemplate?.()?.(tpl.id);
        },
      });
    }
  }

  return items;
}

export function filterSlashMenuItems(items: SlashMenuItem[], rawQuery: string): SlashMenuItem[] {
  const query = rawQuery.trim().toLowerCase();
  if (!query) return items;

  const scored: Array<{ item: SlashMenuItem; score: number; order: number }> = [];

  items.forEach((item, order) => {
    let score = 0;

    if (item.primaryPinyin.includes(query)) {
      score = 120;
    } else if (item.id.toLowerCase() === query || item.pinyin.includes(query)) {
      score = 100;
    } else if (
      item.primaryPinyin.some((p) => p.startsWith(query)) ||
      item.pinyin.some((p) => p.startsWith(query)) ||
      item.keywords.some((k) => k.toLowerCase().startsWith(query)) ||
      item.title.toLowerCase().startsWith(query)
    ) {
      score = 80;
    } else if (
      item.title.toLowerCase().includes(query) ||
      item.description.toLowerCase().includes(query) ||
      item.keywords.some((k) => k.toLowerCase().includes(query)) ||
      item.pinyin.some((p) => p.includes(query))
    ) {
      score = 50;
    }

    if (score > 0) {
      scored.push({ item, score, order });
    }
  });

  scored.sort((a, b) => (b.score !== a.score ? b.score - a.score : a.order - b.order));
  return scored.map((entry) => entry.item);
}

export const SlashCommand = Extension.create<SlashCommandExtensionOptions>({
  name: 'moteSlashCommand',

  addOptions() {
    return {
      getNoteId: () => '',
      getOnSlashCommand: () => undefined,
      getOnPickFile: () => undefined,
      getTemplates: () => undefined,
      getOnApplyTemplate: () => undefined,
      getOnInsertTemplate: () => undefined,
      getOnCreateWhiteboard: () => undefined,
      getOnOpenWhiteboardModal: () => undefined,
      getOnNotice: () => undefined,
    };
  },

  addProseMirrorPlugins() {
    const extension = this;
    const getItems = () =>
      buildSlashMenuItems({
        getNoteId: () => extension.options.getNoteId(),
        getOnSlashCommand: () => extension.options.getOnSlashCommand(),
        getOnPickFile: () => extension.options.getOnPickFile(),
        getTemplates: () => extension.options.getTemplates?.(),
        getOnApplyTemplate: () => extension.options.getOnApplyTemplate?.(),
        getOnInsertTemplate: () => extension.options.getOnInsertTemplate?.(),
        getOnCreateWhiteboard: () => extension.options.getOnCreateWhiteboard?.(),
        getOnOpenWhiteboardModal: () => extension.options.getOnOpenWhiteboardModal?.(),
        getOnNotice: () => extension.options.getOnNotice?.(),
      });

    return [
      Suggestion<SlashMenuItem, SlashMenuItem>({
        pluginKey: SuggestionPluginKey,
        editor: this.editor,
        char: '/',
        allowSpaces: false,
        allowedPrefixes: [' ', '\u00a0'],
        startOfLine: false,
        decorationClass: 'mote-slash-trigger',
        placement: 'bottom-start',
        flip: true,
        dismissOnOutsideClick: true,
        allow: ({ editor, state, range }) => {
          if (!editor.isEditable) return false;
          if (isEditorComposing(editor)) return false;
          const wikiState = NoteLinkWikiPluginKey.getState(state) as
            | { active?: boolean }
            | undefined;
          const mentionState = NoteLinkMentionPluginKey.getState(state) as
            | { active?: boolean }
            | undefined;
          if (wikiState?.active || mentionState?.active) return false;
          const $from = state.doc.resolve(range.from);
          for (let d = $from.depth; d > 0; d -= 1) {
            if ($from.node(d).type.name === 'codeBlock') return false;
          }
          return true;
        },
        shouldShow: ({ editor }) => {
          if (!editor.isEditable) return false;
          if (isEditorComposing(editor)) return false;
          return true;
        },
        items: ({ query }) => filterSlashMenuItems(getItems(), query),
        command: ({ editor, range, props }) => {
          props.action({ editor, range, query: '' });
        },
        render: () => {
          let renderer: ReactRenderer<SlashMenuListHandle> | null = null;
          let unmountPopup: (() => void) | null = null;
          let popupOpen = false;

          const markOpen = (editor: Editor, open: boolean) => {
            if (popupOpen === open) return;
            popupOpen = open;
            const ime = getImeGuardStorage(editor);
            if (ime) {
              ime.activePopupCount = Math.max(0, ime.activePopupCount + (open ? 1 : -1));
            }
          };

          const cleanup = (editor?: Editor) => {
            unmountPopup?.();
            unmountPopup = null;
            renderer?.destroy();
            renderer = null;
            if (editor) markOpen(editor, false);
          };

          return {
            onStart: (props: SuggestionProps<SlashMenuItem, SlashMenuItem>) => {
              if (isEditorComposing(props.editor)) return;
              markOpen(props.editor, true);
              renderer = new ReactRenderer(SlashMenuList, {
                editor: props.editor,
                props: {
                  items: props.items,
                  query: props.query,
                  command: (item: SlashMenuItem) => {
                    item.action({
                      editor: props.editor,
                      range: props.range,
                      query: props.query,
                    });
                  },
                },
                className: 'mote-slash-popup-portal',
              });

              try {
                unmountPopup = props.mount(renderer.element, {
                  onPosition: ({ x, y, placement, strategy }) => {
                    if (!renderer) return;
                    const el = renderer.element;
                    el.style.position = strategy;
                    el.style.left = `${Math.round(x)}px`;
                    el.style.top = `${Math.round(y)}px`;
                    el.setAttribute('data-placement', placement);
                  },
                });
              } catch {
                // Safe fallback for jsdom or detached containers
                document.body.appendChild(renderer.element);
                unmountPopup = () => {
                  renderer?.element.remove();
                };
              }
            },

            onUpdate: (props: SuggestionProps<SlashMenuItem, SlashMenuItem>) => {
              if (!renderer) return;
              renderer.updateProps({
                items: props.items,
                query: props.query,
                command: (item: SlashMenuItem) => {
                  item.action({
                    editor: props.editor,
                    range: props.range,
                    query: props.query,
                  });
                },
              });
            },

            onKeyDown: ({ event, view }) => {
              if (event.isComposing || event.keyCode === 229 || view.composing) {
                return false;
              }
              if (event.key === 'Escape') {
                exitSuggestion(view, SuggestionPluginKey);
                return true;
              }
              return renderer?.ref?.onKeyDown(event) ?? false;
            },

            onExit: (props) => {
              cleanup(props.editor);
            },
          };
        },
      }),
    ];
  },
});

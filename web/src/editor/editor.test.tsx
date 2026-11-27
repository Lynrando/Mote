import { createRef } from 'react';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import Color from '@tiptap/extension-color';
import Highlight from '@tiptap/extension-highlight';
import { TextStyle } from '@tiptap/extension-text-style';
import { Editor, EditorContent, type JSONContent } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NoteEditor } from './NoteEditor';
import { EditorBubbleMenu } from './components/EditorBubbleMenu';
import { SlashMenuList, type SlashMenuListHandle } from './components/SlashMenu';
import {
  CODE_LANGUAGES,
  isMermaidSvgSupported,
  normalizeCodeLanguage,
} from './extensions/codeBlock';
import { createMathExtensions, isValidInlineMathCandidate, renderKatexHtml } from './extensions/math';

const mockMermaidInitialize = vi.fn();
const mockMermaidRender = vi.fn(async (id: string, src: string) => ({
  svg: `<svg id="${id}" data-mermaid-rendered="true"><text>${src.trim()}</text></svg>`,
}));

vi.mock('mermaid', () => ({
  default: {
    initialize: (...args: unknown[]) => mockMermaidInitialize(...args),
    render: (id: string, src: string) => mockMermaidRender(id, src),
  },
}));
import {
  buildSlashMenuItems,
  filterSlashMenuItems,
  insertTemplateBlocksAtPos,
} from './extensions/slashCommand';
import {
  addColumnToList,
  createColumnExtensions,
  equalizeColumns,
  insertColumns,
  unwrapColumnsToSingleColumn,
} from './extensions/columns';
import { sanitizePastedHtml } from './extensions/pasteSanitizer';
import {
  NoteLink,
  NoteLinkMentionPluginKey,
  NoteLinkWikiPluginKey,
  buildHeadingMenuEntries,
  buildNoteLinkMenuEntries,
  clearNoteHeadingsCache,
  filterLinkableNotes,
  parseWikiLinkRaw,
  resolveHeadingModeTarget,
  resolveLinkableNote,
} from './extensions/noteLink';
import { createToggleExtensions } from './extensions/toggleHeading';
import { NoteLinkMenu, type NoteLinkMenuHandle } from './components/NoteLinkMenu';
import { docToMarkdown } from './markdown';
import { extractEditorProjection } from './projection';
import {
  HIGHLIGHT_SWATCHES,
  TEXT_COLOR_SWATCHES,
  type EditorContentChange,
  type LinkableNoteItem,
  type NoteHeadingItem,
  type NoteLinkTarget,
  type UploadedBlobInfo,
} from './types';

const HASH_IMG_1 = 'a'.repeat(64);
const HASH_IMG_2 = 'b'.repeat(64);
const HASH_ATTACH_1 = 'c'.repeat(64);

function pastePlainText(container: HTMLElement, text: string): void {
  const pm = container.querySelector<HTMLElement>('.mote-prosemirror[contenteditable="true"]');
  if (!pm) throw new Error('ProseMirror element not found');
  const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent;
  Object.defineProperty(pasteEvent, 'clipboardData', {
    value: {
      getData: (type: string) => (type === 'text/plain' ? text : ''),
      types: ['text/plain'],
      files: [],
      items: [],
    },
  });
  pm.dispatchEvent(pasteEvent);
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('NoteEditor (Native Tiptap ProseMirror JSON)', () => {
  it('mounts native ProseMirror JSON, emits structured JSON + projection, and supports built-in UndoRedo', async () => {
    const initialDoc: JSONContent = {
      type: 'doc',
      content: [{ type: 'paragraph', content: [{ type: 'text', text: '第一段原生内容' }] }],
    };
    const changes: EditorContentChange[] = [];

    const { container } = render(
      <NoteEditor
        noteId="note-native-1"
        initialContent={initialDoc}
        onContentChange={(c) => changes.push(c)}
      />,
    );

    const paras = container.querySelectorAll('.mote-prosemirror > p');
    expect(paras.length).toBe(1);
    expect(paras[0]?.textContent).toBe('第一段原生内容');

    // Paste additional text and verify onContentChange emits native JSON
    act(() => {
      pastePlainText(container, '追加文本');
    });

    await waitFor(() => {
      expect(changes.length).toBeGreaterThan(0);
      const latest = changes[changes.length - 1]!;
      expect(latest.content_json.type).toBe('doc');
      expect(latest.plain_text).toContain('追加文本');
    });

    // Built-in Tiptap Undo works (no Yjs Collaboration required)
    const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;
    act(() => {
      fireEvent.keyDown(pm, { key: 'z', ctrlKey: true });
    });

    await waitFor(() => {
      expect(pm.textContent).not.toContain('追加文本');
    });
  });

  it('guards CJK IME composition: buffers external SSE content updates and blocks shortcuts while composing', async () => {
    const initialDoc: JSONContent = {
      type: 'doc',
      content: [{ type: 'paragraph', content: [{ type: 'text', text: '初始文本' }] }],
    };
    const externalDoc: JSONContent = {
      type: 'doc',
      content: [
        { type: 'paragraph', content: [{ type: 'text', text: '初始文本' }] },
        { type: 'paragraph', content: [{ type: 'text', text: 'CLI 外部追加段落' }] },
      ],
    };

    const onComposingChange = vi.fn();
    const onSubmitShortcut = vi.fn();
    const onEscape = vi.fn();

    const { container, rerender } = render(
      <NoteEditor
        noteId="note-ime-1"
        initialContent={initialDoc}
        externalContent={initialDoc}
        externalVersion={0}
        compact
        onComposingChange={onComposingChange}
        onSubmitShortcut={onSubmitShortcut}
        onEscape={onEscape}
      />,
    );

    const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;

    // Begin Chinese IME composition
    act(() => {
      fireEvent.compositionStart(pm);
    });
    expect(onComposingChange).toHaveBeenCalledWith(true);

    // External update arrives while composing -> MUST be deferred so candidate window isn't broken
    rerender(
      <NoteEditor
        noteId="note-ime-1"
        initialContent={initialDoc}
        externalContent={externalDoc}
        externalVersion={1}
        compact
        onComposingChange={onComposingChange}
        onSubmitShortcut={onSubmitShortcut}
        onEscape={onEscape}
      />,
    );

    expect(container.textContent).not.toContain('CLI 外部追加段落');

    // Shortcuts must NOT fire while composing
    act(() => {
      fireEvent.keyDown(pm, { key: 'Enter', ctrlKey: true });
      fireEvent.keyDown(pm, { key: 'Escape' });
    });
    expect(onSubmitShortcut).not.toHaveBeenCalled();
    expect(onEscape).not.toHaveBeenCalled();

    // End IME composition -> buffered external update applies seamlessly
    act(() => {
      fireEvent.compositionEnd(pm);
    });

    await waitFor(() => {
      expect(onComposingChange).toHaveBeenLastCalledWith(false);
      expect(container.textContent).toContain('CLI 外部追加段落');
    });

    // Wait for ProseMirror post-composition settle window
    await act(async () => {
      await new Promise((r) => setTimeout(r, 80));
    });

    act(() => {
      fireEvent.keyDown(pm, { key: 'Enter', ctrlKey: true });
      fireEvent.keyDown(pm, { key: 'Escape' });
    });
    expect(onSubmitShortcut).toHaveBeenCalledTimes(1);
    expect(onEscape).toHaveBeenCalledTimes(1);
  });

  it('renders Callout, TaskList, Table, CodeBlock, CAS moteImage (with Lightbox) and moteAttachment', async () => {
    const richDoc: JSONContent = {
      type: 'doc',
      content: [
        { type: 'heading', attrs: { level: 1 }, content: [{ type: 'text', text: '块渲染验收' }] },
        {
          type: 'callout',
          attrs: { variant: 'tip', emoji: '💡' },
          content: [{ type: 'paragraph', content: [{ type: 'text', text: '这是一条重要提示' }] }],
        },
        {
          type: 'taskList',
          content: [
            {
              type: 'taskItem',
              attrs: { checked: true },
              content: [{ type: 'paragraph', content: [{ type: 'text', text: '完成静谧纸面重构' }] }],
            },
          ],
        },
        {
          type: 'table',
          content: [
            {
              type: 'tableRow',
              content: [
                { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: '名称' }] }] },
                { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: '状态' }] }] },
              ],
            },
            {
              type: 'tableRow',
              content: [
                { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Mote' }] }] },
                { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: '就绪' }] }] },
              ],
            },
          ],
        },
        {
          type: 'codeBlock',
          attrs: { language: 'typescript' },
          content: [{ type: 'text', text: 'const answer = 42;' }],
        },
        {
          type: 'moteImage',
          attrs: { sha256: HASH_IMG_1, width: 480, height: 320, caption: '架构示意图' },
        },
        {
          type: 'moteAttachment',
          attrs: {
            sha256: HASH_ATTACH_1,
            filename: 'design-spec.pdf',
            sizeBytes: 20480,
            mimeType: 'application/pdf',
          },
        },
      ],
    };

    const resolveBlobUrl = vi.fn(async (sha: string) => {
      if (sha === HASH_IMG_1) return '/api/v1/blobs/' + HASH_IMG_1;
      return null;
    });

    const { container } = render(
      <NoteEditor noteId="note-blocks-1" initialContent={richDoc} resolveBlobUrl={resolveBlobUrl} />,
    );

    // Callout rendered + variant switch (ReactNodeView mounts portal asynchronously)
    await waitFor(() => {
      const callout = container.querySelector('[data-type="callout"]');
      expect(callout).not.toBeNull();
      expect(callout?.getAttribute('data-variant')).toBe('tip');
    });

    fireEvent.click(screen.getByRole('button', { name: '切换提示块图标与底色' }));
    fireEvent.click(screen.getByRole('button', { name: '注意' }));
    await waitFor(() => {
      expect(container.querySelector('[data-type="callout"]')?.getAttribute('data-variant')).toBe('warn');
    });

    // TaskList checkbox checked
    const checkbox = container.querySelector<HTMLInputElement>(
      'ul[data-type="taskList"] input[type="checkbox"]',
    );
    expect(checkbox?.checked).toBe(true);

    // Table rendered
    expect(container.querySelector('th')?.textContent).toBe('名称');
    expect(container.querySelector('td')?.textContent).toBe('Mote');

    // CodeBlock selector & copy
    const langSelect = screen.getByLabelText('选择代码语言') as HTMLSelectElement;
    expect(langSelect.value).toBe('typescript');
    expect(screen.getByRole('button', { name: '复制代码' })).toBeTruthy();

    // CAS Image resolves & opens Lightbox
    await waitFor(() => {
      const img = container.querySelector<HTMLImageElement>('img.mote-image-img');
      expect(img?.getAttribute('src')).toBe('/api/v1/blobs/' + HASH_IMG_1);
    });
    expect(resolveBlobUrl).toHaveBeenCalledWith(HASH_IMG_1, { thumb: 'w800' });

    fireEvent.click(container.querySelector<HTMLImageElement>('img.mote-image-img')!);
    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: '架构示意图' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: '关闭预览' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '架构示意图' })).toBeNull();
    });

    // CAS Attachment rendered
    expect(container.textContent).toContain('design-spec.pdf');
    expect(container.textContent).toContain('20.0 KB');
  });

  it('uploads pasted images into CAS without persisting blob: URLs into content_json', async () => {
    const uploadedInfo: UploadedBlobInfo = {
      sha256: HASH_IMG_2,
      objectUrl: '/api/v1/blobs/' + HASH_IMG_2,
      mimeType: 'image/png',
      sizeBytes: 1234,
      width: 300,
      height: 200,
    };
    const onUploadBlob = vi.fn(async () => uploadedInfo);
    const changes: EditorContentChange[] = [];

    const { container } = render(
      <NoteEditor
        noteId="note-paste-1"
        onUploadBlob={onUploadBlob}
        onContentChange={(c) => changes.push(c)}
      />,
    );

    const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;
    const pngFile = new File([new Uint8Array([137, 80, 78, 71])], 'shot.png', {
      type: 'image/png',
    });

    const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as Event & {
      clipboardData?: { files: File[]; getData: (type: string) => string; types: string[] };
    };
    Object.defineProperty(pasteEvent, 'clipboardData', {
      value: { files: [pngFile], getData: () => '', types: ['Files'] },
    });

    act(() => {
      pm.dispatchEvent(pasteEvent);
    });

    await waitFor(() => {
      expect(onUploadBlob).toHaveBeenCalledTimes(1);
      const img = container.querySelector<HTMLImageElement>('img.mote-image-img');
      expect(img?.getAttribute('src')).toBe('/api/v1/blobs/' + HASH_IMG_2);
    });

    await waitFor(() => {
      const latest = changes[changes.length - 1];
      expect(latest?.cover_blob_hash).toBe(HASH_IMG_2);
      const serialized = JSON.stringify(latest?.content_json ?? {});
      expect(serialized).toContain(HASH_IMG_2);
      expect(serialized).not.toContain('blob:');
    });
  });

  it('hides DragHandle in compact mode and mounts scoped DragHandle in full mode', async () => {
    const onSubmitShortcut = vi.fn();

    const compactView = render(
      <NoteEditor noteId="note-compact-1" compact onSubmitShortcut={onSubmitShortcut} />,
    );
    expect(compactView.container.querySelector('.mote-drag-handle')).toBeNull();

    const pm = compactView.container.querySelector<HTMLElement>('.mote-prosemirror')!;
    act(() => {
      fireEvent.keyDown(pm, { key: 'Enter', ctrlKey: true });
    });
    expect(onSubmitShortcut).toHaveBeenCalledTimes(1);
    compactView.unmount();

    const fullView = render(<NoteEditor noteId="note-full-1" />);
    await waitFor(() => {
      expect(fullView.container.querySelector('.mote-editor-content .mote-drag-handle')).not.toBeNull();
    });
  });

  it('matches Chinese Pinyin initials in Slash menu and serializes all blocks to Markdown', async () => {
    const items = buildSlashMenuItems({
      getNoteId: () => 'note-slash-1',
      getOnSlashCommand: () => undefined,
      getOnPickFile: () => undefined,
    });

    expect(filterSlashMenuItems(items, 'bt')[0]?.id).toBe('heading1');
    expect(filterSlashMenuItems(items, 'dm')[0]?.id).toBe('codeBlock');
    expect(filterSlashMenuItems(items, 'db')[0]?.id).toBe('taskList');
    expect(filterSlashMenuItems(items, 'ts')[0]?.id).toBe('callout');
    expect(filterSlashMenuItems(items, 'bg')[0]?.id).toBe('table');
    expect(filterSlashMenuItems(items, 'tp')[0]?.id).toBe('image');

    const markdown = docToMarkdown({
      type: 'doc',
      content: [
        { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: 'Mote 概览' }] },
        {
          type: 'paragraph',
          content: [
            { type: 'text', text: '加粗', marks: [{ type: 'bold' }] },
            { type: 'text', text: ' ' },
            { type: 'text', text: 'code()', marks: [{ type: 'code' }] },
          ],
        },
        {
          type: 'callout',
          attrs: { variant: 'tip', emoji: '💡' },
          content: [{ type: 'paragraph', content: [{ type: 'text', text: '保持静谧专注' }] }],
        },
      ],
    });

    expect(markdown).toContain('## Mote 概览');
    expect(markdown).toContain('**加粗** `code()`');
    expect(markdown).toContain('> [!TIP] 💡\n> 保持静谧专注');

    // Cmd+Shift+C copy-as-Markdown
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const { container } = render(
      <NoteEditor
        noteId="note-copy-1"
        initialContent={{
          type: 'doc',
          content: [{ type: 'paragraph', content: [{ type: 'text', text: '一键复制测试' }] }],
        }}
      />,
    );
    const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;
    act(() => {
      fireEvent.keyDown(pm, { key: 'c', ctrlKey: true, shiftKey: true });
    });
    expect(writeText).toHaveBeenCalledWith('一键复制测试');
    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('已复制 Markdown');
    });
  });

  it('does not steal focus on autoFocus when another input is active and normalizes code language aliases', async () => {
    expect(normalizeCodeLanguage('ts')).toBe('typescript');
    expect(normalizeCodeLanguage('js')).toBe('javascript');
    expect(normalizeCodeLanguage('py')).toBe('python');
    expect(normalizeCodeLanguage('sh')).toBe('bash');
    expect(normalizeCodeLanguage('yml')).toBe('yaml');
    expect(normalizeCodeLanguage('md')).toBe('markdown');
    expect(normalizeCodeLanguage('rs')).toBe('rust');
    expect(normalizeCodeLanguage('c++')).toBe('cpp');
    expect(normalizeCodeLanguage('cs')).toBe('csharp');

    const externalHost = render(<input aria-label="新建目录名" />);
    const externalInput = externalHost.getByLabelText('新建目录名');
    externalInput.focus();
    expect(document.activeElement).toBe(externalInput);

    render(<NoteEditor noteId="note-autofocus-guard" autoFocus />);
    await act(async () => {
      await new Promise((r) => setTimeout(r, 40));
    });
    expect(document.activeElement).toBe(externalInput);

    externalInput.blur();
    const { container } = render(<NoteEditor noteId="note-autofocus-ok" autoFocus />);
    const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;
    await waitFor(() => {
      expect(document.activeElement).toBe(pm);
    });
  });

  it('preserves line breaks between paragraphs in excerpt while collapsing horizontal spaces', async () => {
    const changes: EditorContentChange[] = [];
    const doc: JSONContent = {
      type: 'doc',
      content: [
        { type: 'paragraph', content: [{ type: 'text', text: '第一行   随手记录' }] },
        { type: 'paragraph', content: [{ type: 'text', text: '第二行\t补充说明' }] },
      ],
    };

    const { container } = render(
      <NoteEditor
        noteId="note-multiline-excerpt"
        initialContent={doc}
        onContentChange={(c) => changes.push(c)}
      />,
    );

    act(() => {
      pastePlainText(container, '！');
    });

    await waitFor(() => {
      expect(changes.length).toBeGreaterThan(0);
      const latest = changes[changes.length - 1]!;
      expect(latest.excerpt).toContain('\n');
      const lines = latest.excerpt.split('\n');
      expect(lines).toHaveLength(2);
      expect(lines[0]).not.toContain('   ');
      expect(lines[1]).not.toContain('\t');
    });
  });

  it('hides MobileQuickBar on narrow desktop windows and whenever disableMobileBar is set', async () => {
    const origMatchMedia = window.matchMedia;
    const origInnerWidth = window.innerWidth;

    try {
      // Narrow 640px desktop window (pointer is fine, NOT coarse)
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: 640 });
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        value: vi.fn((query: string) => ({ matches: query.includes('max-width') })),
      });

      const desktopView = render(<NoteEditor noteId="note-narrow-desktop" />);
      const desktopPm = desktopView.container.querySelector<HTMLElement>('.mote-prosemirror')!;
      act(() => {
        fireEvent.focus(desktopPm);
      });
      expect(screen.queryByRole('toolbar', { name: '移动端快捷编辑栏' })).toBeNull();
      desktopView.unmount();

      // Coarse touch device with disableMobileBar=true still suppresses bar
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        value: vi.fn((query: string) => ({ matches: query.includes('pointer: coarse') })),
      });

      const disabledView = render(<NoteEditor noteId="note-disabled-bar" disableMobileBar />);
      const disabledPm = disabledView.container.querySelector<HTMLElement>('.mote-prosemirror')!;
      act(() => {
        fireEvent.focus(disabledPm);
      });
      expect(screen.queryByRole('toolbar', { name: '移动端快捷编辑栏' })).toBeNull();
      disabledView.unmount();

      // Genuine touch device without disableMobileBar renders toolbar when focused
      const touchView = render(<NoteEditor noteId="note-touch-bar" />);
      const touchPm = touchView.container.querySelector<HTMLElement>('.mote-prosemirror')!;
      act(() => {
        fireEvent.focus(touchPm);
      });
      expect(await screen.findByRole('toolbar', { name: '移动端快捷编辑栏' })).toBeTruthy();
    } finally {
      Object.defineProperty(window, 'matchMedia', { configurable: true, value: origMatchMedia });
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: origInnerWidth });
    }
  });

  it('supports H4 headings, projection extraction, and Markdown serialization', () => {
    const h4Doc: JSONContent = {
      type: 'doc',
      content: [
        { type: 'heading', attrs: { level: 4 }, content: [{ type: 'text', text: '四级紧凑标题' }] },
        { type: 'paragraph', content: [{ type: 'text', text: '正文补充说明' }] },
      ],
    };

    const { container } = render(<NoteEditor noteId="note-h4-1" initialContent={h4Doc} />);
    const h4 = container.querySelector('.mote-prosemirror h4');
    expect(h4).not.toBeNull();
    expect(h4?.textContent).toBe('四级紧凑标题');

    const md = docToMarkdown(h4Doc);
    expect(md).toBe('#### 四级紧凑标题\n\n正文补充说明');
  });

  it('renders Toggle Heading (H1-H4) and Toggle Block with expand/collapse, Enter auto-expand, Backspace degrade, and nested content', async () => {
    const changes: EditorContentChange[] = [];
    const toggleDoc: JSONContent = {
      type: 'doc',
      content: [
        {
          type: 'toggleHeading',
          attrs: { level: 2, open: true },
          content: [
            {
              type: 'toggleHeadingSummary',
              content: [{ type: 'text', text: '议程与讨论' }],
            },
            {
              type: 'toggleHeadingContent',
              content: [
                { type: 'paragraph', content: [{ type: 'text', text: '核心议题一' }] },
                {
                  type: 'toggleHeading',
                  attrs: { level: 4, open: false },
                  content: [
                    {
                      type: 'toggleHeadingSummary',
                      content: [{ type: 'text', text: '嵌套四级折叠' }],
                    },
                    {
                      type: 'toggleHeadingContent',
                      content: [{ type: 'paragraph', content: [{ type: 'text', text: '深层细节' }] }],
                    },
                  ],
                },
              ],
            },
          ],
        },
        {
          type: 'toggleBlock',
          attrs: { open: false },
          content: [
            { type: 'toggleHeadingSummary', content: [{ type: 'text', text: '普通折叠列表' }] },
            {
              type: 'toggleHeadingContent',
              content: [{ type: 'paragraph', content: [{ type: 'text', text: '隐藏列表项' }] }],
            },
          ],
        },
      ],
    };

    const { container } = render(
      <NoteEditor
        noteId="note-toggle-1"
        initialContent={toggleDoc}
        onContentChange={(c) => changes.push(c)}
      />,
    );

    await waitFor(() => {
      expect(container.querySelector('[data-type="toggleHeading"][data-level="2"]')).not.toBeNull();
      expect(container.querySelector('[data-type="toggleHeading"][data-level="4"]')).not.toBeNull();
      expect(container.querySelector('[data-type="toggleBlock"]')).not.toBeNull();
    });

    // Click top-level Toggle H2 trigger to collapse it
    const collapseBtn = screen.getByRole('button', { name: '折叠内容' });
    expect(collapseBtn.getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(collapseBtn);

    await waitFor(() => {
      const h2Toggle = container.querySelector('[data-type="toggleHeading"][data-level="2"]');
      expect(h2Toggle?.getAttribute('data-open')).toBe('false');
      expect(h2Toggle?.classList.contains('is-collapsed')).toBe(true);
    });

    // Verify change emitted with open: false and projection includes all nested text
    await waitFor(() => {
      const latest = changes[changes.length - 1];
      expect(latest).toBeDefined();
      expect(latest?.plain_text).toContain('议程与讨论');
      expect(latest?.plain_text).toContain('核心议题一');
      expect(latest?.plain_text).toContain('嵌套四级折叠');
      expect(latest?.plain_text).toContain('深层细节');
      expect(latest?.plain_text).toContain('普通折叠列表');
      const firstToggle = latest?.content_json.content?.[0];
      expect(firstToggle?.type).toBe('toggleHeading');
      expect(firstToggle?.attrs?.open).toBe(false);
    });

    // Markdown serialization outputs <details><summary> cleanly without losing nested content
    const md = docToMarkdown(toggleDoc);
    expect(md).toContain('<details open>\n<summary>## 议程与讨论</summary>');
    expect(md).toContain('<details>\n<summary>#### 嵌套四级折叠</summary>');
    expect(md).toContain('<details>\n<summary>普通折叠列表</summary>');
    expect(md).toContain('深层细节');
    expect(md).toContain('隐藏列表项');

    // Test Enter at end of collapsed summary auto-expands, and Backspace on empty summary degrades to paragraph
    const emptyToggleDoc: JSONContent = {
      type: 'doc',
      content: [
        {
          type: 'toggleHeading',
          attrs: { level: 3, open: false },
          content: [
            { type: 'toggleHeadingSummary' },
            {
              type: 'toggleHeadingContent',
              content: [{ type: 'paragraph' }],
            },
          ],
        },
      ],
    };

    const degradeView = render(
      <NoteEditor noteId="note-toggle-kb" initialContent={emptyToggleDoc} />,
    );
    await waitFor(() => {
      expect(degradeView.container.querySelector('[data-type="toggleHeading"]')).not.toBeNull();
    });

    const pm = degradeView.container.querySelector<HTMLElement>('.mote-prosemirror')!;
    // Enter at summary auto-expands the collapsed toggle
    act(() => {
      fireEvent.keyDown(pm, { key: 'Enter' });
    });
    await waitFor(() => {
      expect(
        degradeView.container
          .querySelector('[data-type="toggleHeading"]')
          ?.getAttribute('data-open'),
      ).toBe('true');
    });

    // Fresh empty toggle: Backspace at offset 0 of empty summary degrades cleanly into a paragraph
    degradeView.unmount();
    const backspaceView = render(
      <NoteEditor noteId="note-toggle-bs" initialContent={emptyToggleDoc} />,
    );
    await waitFor(() => {
      expect(backspaceView.container.querySelector('[data-type="toggleHeading"]')).not.toBeNull();
    });
    const pmBs = backspaceView.container.querySelector<HTMLElement>('.mote-prosemirror')!;
    act(() => {
      fireEvent.keyDown(pmBs, { key: 'Backspace' });
    });
    await waitFor(() => {
      expect(backspaceView.container.querySelector('[data-type="toggleHeading"]')).toBeNull();
      expect(backspaceView.container.querySelector('.mote-prosemirror > p')).not.toBeNull();
    });
  });

  it('renders Inline Math and Block Math offline via KaTeX, supports floating popover & block edit mode, and guards currency', async () => {
    // Currency & whitespace candidate guard
    expect(isValidInlineMathCandidate('E=mc^2')).toBe(true);
    expect(isValidInlineMathCandidate('\\alpha + \\beta')).toBe(true);
    expect(isValidInlineMathCandidate('1+1')).toBe(true);
    expect(isValidInlineMathCandidate('100')).toBe(false);
    expect(isValidInlineMathCandidate('12.50')).toBe(false);
    expect(isValidInlineMathCandidate('100 to ')).toBe(false);
    expect(isValidInlineMathCandidate(' x')).toBe(false);
    expect(isValidInlineMathCandidate('x ')).toBe(false);

    // Offline KaTeX render & graceful syntax error
    const okKatex = renderKatexHtml('E = mc^2', false);
    expect(okKatex.error).toBeNull();
    expect(okKatex.html).toContain('katex');

    const badKatex = renderKatexHtml('\\frac{1}', false);
    expect(badKatex.error).not.toBeNull();
    expect(badKatex.html).toBe('');

    const changes: EditorContentChange[] = [];
    const mathDoc: JSONContent = {
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          content: [
            { type: 'text', text: '质能方程 ' },
            { type: 'inlineMath', attrs: { latex: 'E=mc^2' } },
            { type: 'text', text: ' 很经典。' },
          ],
        },
        {
          type: 'blockMath',
          attrs: { latex: '\\sum_{i=1}^{n} i = \\frac{n(n+1)}{2}' },
        },
      ],
    };

    const { container } = render(
      <NoteEditor
        noteId="note-math-1"
        initialContent={mathDoc}
        onContentChange={(c) => changes.push(c)}
      />,
    );

    // Both inline & block KaTeX rendered locally
    await waitFor(() => {
      expect(container.querySelector('.mote-inline-math .katex')).not.toBeNull();
      expect(container.querySelector('.mote-block-math .katex')).not.toBeNull();
    });

    // Click inline math to open floating KaTeX edit popover
    fireEvent.click(container.querySelector<HTMLElement>('.mote-inline-math')!);
    const inlineInput = await screen.findByLabelText('行内公式 LaTeX 源码');
    expect((inlineInput as HTMLInputElement).value).toBe('E=mc^2');

    // Invalid LaTeX shows live syntax error hint without crashing
    fireEvent.change(inlineInput, { target: { value: '\\frac{1}' } });
    expect(await screen.findByRole('alert')).toBeTruthy();

    // Update to valid LaTeX and confirm with Enter
    fireEvent.change(inlineInput, { target: { value: 'a^2 + b^2 = c^2' } });
    fireEvent.keyDown(inlineInput, { key: 'Enter' });

    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '编辑行内公式' })).toBeNull();
      expect(
        container.querySelector('.mote-inline-math')?.getAttribute('data-latex'),
      ).toBe('a^2 + b^2 = c^2');
    });

    // Click block math to enter monospace source + live KaTeX preview mode
    fireEvent.click(container.querySelector<HTMLElement>('.mote-block-math-display')!);
    const blockTextarea = await screen.findByLabelText('块级公式 LaTeX 源码');
    fireEvent.change(blockTextarea, { target: { value: '\\int_0^1 x\\,dx = \\frac{1}{2}' } });
    fireEvent.keyDown(blockTextarea, { key: 'Enter', metaKey: true });

    await waitFor(() => {
      expect(screen.queryByLabelText('块级公式 LaTeX 源码')).toBeNull();
      expect(
        container.querySelector('.mote-block-math')?.getAttribute('data-latex'),
      ).toBe('\\int_0^1 x\\,dx = \\frac{1}{2}');
    });

    // Projection includes both inlineMath & blockMath latex
    await waitFor(() => {
      const latest = changes[changes.length - 1];
      expect(latest?.plain_text).toContain('a^2 + b^2 = c^2');
      expect(latest?.plain_text).toContain('\\int_0^1 x\\,dx = \\frac{1}{2}');
    });

    // Markdown outputs $...$ and $$\n...\n$$
    const md = docToMarkdown(mathDoc);
    expect(md).toContain('质能方程 $E=mc^2$ 很经典。');
    expect(md).toContain('$$\n\\sum_{i=1}^{n} i = \\frac{n(n+1)}{2}\n$$');
  });

  it('supports TextStyle + Color marks and dual-zone Color/Highlight palette constants', () => {
    expect(TEXT_COLOR_SWATCHES).toHaveLength(9);
    expect(HIGHLIGHT_SWATCHES).toHaveLength(6);

    const coloredDoc: JSONContent = {
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          content: [
            {
              type: 'text',
              text: '朱红重点',
              marks: [{ type: 'textStyle', attrs: { color: '#d44c47' } }],
            },
            { type: 'text', text: ' 与 ' },
            {
              type: 'text',
              text: '柔和黄高亮',
              marks: [{ type: 'highlight', attrs: { color: '#fef08a' } }],
            },
          ],
        },
      ],
    };

    const { container } = render(
      <NoteEditor noteId="note-color-1" initialContent={coloredDoc} />,
    );

    const coloredSpan = container.querySelector<HTMLElement>('.mote-prosemirror span[style]');
    expect(coloredSpan).not.toBeNull();
    expect(coloredSpan?.textContent).toBe('朱红重点');
    expect(coloredSpan?.style.color).toBeTruthy();

    const highlightedMark = container.querySelector<HTMLElement>('.mote-prosemirror mark');
    expect(highlightedMark?.textContent).toBe('柔和黄高亮');

    // TextStyle color mark safely passes through docToMarkdown without corrupting Markdown
    const md = docToMarkdown(coloredDoc);
    expect(md).toBe('朱红重点 与 ==柔和黄高亮==');
  });

  it('supports Mermaid code blocks with [预览 | 分栏 | 代码] mode switching and graceful jsdom fallback', async () => {
    expect(CODE_LANGUAGES.some((l) => l.value === 'mermaid' && l.label === 'Mermaid')).toBe(true);
    expect(normalizeCodeLanguage('mermaid')).toBe('mermaid');
    expect(normalizeCodeLanguage('mmd')).toBe('mermaid');

    const mermaidDoc: JSONContent = {
      type: 'doc',
      content: [
        {
          type: 'codeBlock',
          attrs: { language: 'mermaid' },
          content: [{ type: 'text', text: 'graph LR\n  A[想法] --> B[落笔]' }],
        },
      ],
    };

    const { container } = render(
      <NoteEditor noteId="note-mermaid-1" initialContent={mermaidDoc} />,
    );

    // Non-empty Mermaid codeBlock defaults to 'preview' mode
    await waitFor(() => {
      const block = container.querySelector('.mote-code-block--mermaid');
      expect(block).not.toBeNull();
      expect(block?.getAttribute('data-mermaid-mode')).toBe('preview');
    });

    // Code pane is hidden in preview mode, preview pane is visible
    expect(container.querySelector('.mote-code-pre')?.classList.contains('is-hidden')).toBe(true);
    expect(screen.getByTestId('mermaid-preview-pane')).toBeTruthy();

    // Switch to '分栏' (split) mode -> both code and preview visible
    fireEvent.click(screen.getByRole('tab', { name: '分栏' }));
    await waitFor(() => {
      expect(
        container.querySelector('.mote-code-block--mermaid')?.getAttribute('data-mermaid-mode'),
      ).toBe('split');
      expect(container.querySelector('.mote-code-pre')?.classList.contains('is-hidden')).toBe(
        false,
      );
      expect(screen.getByTestId('mermaid-preview-pane')).toBeTruthy();
    });

    // Switch to '代码' (code) mode -> preview pane hidden, code visible
    fireEvent.click(screen.getByRole('tab', { name: '代码' }));
    await waitFor(() => {
      expect(
        container.querySelector('.mote-code-block--mermaid')?.getAttribute('data-mermaid-mode'),
      ).toBe('code');
      expect(screen.queryByTestId('mermaid-preview-pane')).toBeNull();
    });

    // Markdown keeps ```mermaid fence
    expect(docToMarkdown(mermaidDoc)).toBe('```mermaid\ngraph LR\n  A[想法] --> B[落笔]\n```');
  });

  it('detects real browser SVGGraphicsElement.prototype.getBBox without falling back to jsdom when SVGElement.prototype.getBBox is absent', async () => {
    // In default jsdom, Mermaid SVG rendering is unsupported
    expect(isMermaidSvgSupported()).toBe(false);

    const origUA = Object.getOwnPropertyDescriptor(navigator, 'userAgent');
    const origSvgGraphics = Object.getOwnPropertyDescriptor(globalThis, 'SVGGraphicsElement');
    const hadSvgElementGetBBox =
      typeof SVGElement !== 'undefined' &&
      'getBBox' in SVGElement.prototype;

    mockMermaidInitialize.mockClear();
    mockMermaidRender.mockClear();

    try {
      // Simulate real W3C SVG 2 Chrome environment:
      // SVGElement.prototype.getBBox is undefined, while SVGGraphicsElement.prototype.getBBox exists
      expect(hadSvgElementGetBBox).toBe(false);
      Object.defineProperty(navigator, 'userAgent', {
        configurable: true,
        value: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/134.0.0.0 Safari/537.36',
      });
      class FakeSVGGraphicsElement {
        getBBox() {
          return { x: 0, y: 0, width: 120, height: 48 };
        }
      }
      Object.defineProperty(globalThis, 'SVGGraphicsElement', {
        configurable: true,
        writable: true,
        value: FakeSVGGraphicsElement,
      });

      expect(isMermaidSvgSupported()).toBe(true);

      const mermaidDoc: JSONContent = {
        type: 'doc',
        content: [
          {
            type: 'codeBlock',
            attrs: { language: 'mermaid' },
            content: [{ type: 'text', text: 'flowchart LR\n  A[客户端] --> B[服务端]' }],
          },
        ],
      };

      const { container } = render(
        <NoteEditor noteId="note-mermaid-browser-1" initialContent={mermaidDoc} />,
      );

      // Renders real SVG instead of .mote-mermaid-fallback
      await waitFor(() => {
        expect(container.querySelector('.mote-mermaid-fallback')).toBeNull();
        expect(
          container.querySelector('.mote-mermaid-svg-canvas svg[data-mermaid-rendered="true"]'),
        ).not.toBeNull();
      });
      expect(mockMermaidInitialize).toHaveBeenCalledWith(
        expect.objectContaining({ theme: 'default', suppressErrorRendering: true }),
      );

      // Clicking rendered SVG opens the Mermaid zoom lightbox and Escape closes it
      fireEvent.click(container.querySelector<HTMLElement>('.mote-mermaid-svg-canvas')!);
      expect(await screen.findByRole('dialog', { name: 'Mermaid 图表放大预览' })).toBeTruthy();
      fireEvent.keyDown(document, { key: 'Escape' });
      await waitFor(() => {
        expect(screen.queryByRole('dialog', { name: 'Mermaid 图表放大预览' })).toBeNull();
      });

      // Toggling .dark class on documentElement re-renders with dark theme
      act(() => {
        document.documentElement.classList.add('dark');
      });
      await waitFor(() => {
        expect(mockMermaidInitialize).toHaveBeenCalledWith(
          expect.objectContaining({ theme: 'dark' }),
        );
      });
    } finally {
      document.documentElement.classList.remove('dark');
      if (origUA) {
        Object.defineProperty(navigator, 'userAgent', origUA);
      } else {
        delete (navigator as unknown as Record<string, unknown>).userAgent;
      }
      if (origSvgGraphics) {
        Object.defineProperty(globalThis, 'SVGGraphicsElement', origSvgGraphics);
      } else {
        delete (globalThis as unknown as Record<string, unknown>).SVGGraphicsElement;
      }
    }
  });

  it('provides Notion-grade grouped Slash Menu with Chinese/English/Pinyin search, templates, and keyboard navigation', () => {
    const onApplyTemplate = vi.fn();
    const items = buildSlashMenuItems({
      getNoteId: () => 'note-slash-upgraded',
      getOnSlashCommand: () => undefined,
      getOnPickFile: () => undefined,
      getTemplates: () => [
        { id: 'tpl-1', name: '会议纪要', icon: '📝', description: '含议程与待办' },
      ],
      getOnApplyTemplate: () => onApplyTemplate,
    });

    // Verify all 7 required groups exist (including 布局 and 模板片段)
    const groups = Array.from(new Set(items.map((i) => i.group)));
    expect(groups).toEqual([
      '基础块',
      '折叠标题',
      '布局',
      '公式与图表',
      '媒体与高级',
      '操作',
      '模板片段',
    ]);

    // Verify fuzzy & pinyin search coverage for all features (including multi-column & templates)
    expect(filterSlashMenuItems(items, 'h4')[0]?.id).toBe('heading4');
    expect(filterSlashMenuItems(items, 'th1')[0]?.id).toBe('toggleHeading1');
    expect(filterSlashMenuItems(items, 'th2')[0]?.id).toBe('toggleHeading2');
    expect(filterSlashMenuItems(items, 'th3')[0]?.id).toBe('toggleHeading3');
    expect(filterSlashMenuItems(items, 'th4')[0]?.id).toBe('toggleHeading4');
    expect(filterSlashMenuItems(items, 'toggle')[0]?.id).toBe('toggleBlock');
    expect(filterSlashMenuItems(items, 'zdbt')[0]?.id).toBe('toggleHeading1');
    expect(filterSlashMenuItems(items, '2col')[0]?.id).toBe('columns2');
    expect(filterSlashMenuItems(items, '2l')[0]?.id).toBe('columns2');
    expect(filterSlashMenuItems(items, '3col')[0]?.id).toBe('columns3');
    expect(filterSlashMenuItems(items, '3l')[0]?.id).toBe('columns3');
    expect(filterSlashMenuItems(items, '4col')[0]?.id).toBe('columns4');
    expect(filterSlashMenuItems(items, '4l')[0]?.id).toBe('columns4');
    expect(filterSlashMenuItems(items, 'ml')[0]?.id).toBe('columns2');
    expect(filterSlashMenuItems(items, 'gs')[0]?.id).toBe('inlineMath');
    expect(filterSlashMenuItems(items, 'kjs')[0]?.id).toBe('blockMath');
    expect(filterSlashMenuItems(items, 'latex')[0]?.id).toBe('inlineMath');
    expect(filterSlashMenuItems(items, 'mermaid')[0]?.id).toBe('mermaid');
    expect(filterSlashMenuItems(items, 'lct')[0]?.id).toBe('mermaid');
    expect(filterSlashMenuItems(items, 'dm')[0]?.id).toBe('codeBlock');
    expect(filterSlashMenuItems(items, 'bg')[0]?.id).toBe('table');
    expect(filterSlashMenuItems(items, 'ts')[0]?.id).toBe('callout');
    expect(filterSlashMenuItems(items, 'mb')[0]?.id).toBe('template:tpl-1');
    expect(filterSlashMenuItems(items, 'tpl')[0]?.id).toBe('template:tpl-1');

    // Verify shortcut hints
    expect(items.find((i) => i.id === 'heading4')?.shortcut).toBe('####');
    expect(items.find((i) => i.id === 'toggleHeading1')?.shortcut).toBe('>#');
    expect(items.find((i) => i.id === 'blockMath')?.shortcut).toBe('$$');

    // Test interactive SlashMenuList keyboard navigation (ArrowDown / Tab / Enter + IME guard)
    const menuRef = createRef<SlashMenuListHandle>();
    const onCommand = vi.fn();
    const subset = items.slice(0, 4);
    const { container } = render(
      <SlashMenuList ref={menuRef} items={subset} command={onCommand} query="" />,
    );

    // IME composing keydown is ignored
    const composingEvt = new KeyboardEvent('keydown', { key: 'Enter', isComposing: true });
    expect(menuRef.current?.onKeyDown(composingEvt)).toBe(false);
    expect(onCommand).not.toHaveBeenCalled();

    // Tab advances selection from index 0 to index 1
    act(() => {
      menuRef.current?.onKeyDown(new KeyboardEvent('keydown', { key: 'Tab' }));
    });
    const activeOption = container.querySelector('[data-active="true"]');
    expect(activeOption?.getAttribute('data-slash-id')).toBe(subset[1]?.id);

    // Enter invokes command for selected item
    act(() => {
      menuRef.current?.onKeyDown(new KeyboardEvent('keydown', { key: 'Enter' }));
    });
    expect(onCommand).toHaveBeenCalledWith(subset[1]);
  });

  it('triggers Markdown input rules for H4 (#### ), Toggle H1-H4 (># .. >#### ), inline math ($...$ excluding $100$), block math ($$ + Enter), and BubbleMenu color/math actions', async () => {
    const typeChar = (ed: Editor, ch: string) => {
      const { from, to } = ed.state.selection;
      let handled = false;
      ed.view.someProp('handleTextInput', (fn) => {
        if (fn(ed.view, from, to, ch, () => ed.state.tr.insertText(ch, from, to))) {
          handled = true;
          return true;
        }
        return false;
      });
      if (!handled) {
        ed.view.dispatch(ed.state.tr.insertText(ch, from, to));
      }
    };

    const ed = new Editor({
      extensions: [
        StarterKit.configure({ heading: { levels: [1, 2, 3, 4] } }),
        TextStyle,
        Color,
        Highlight.configure({ multicolor: true }),
        ...createToggleExtensions(),
        ...createMathExtensions(),
      ],
      content: { type: 'doc', content: [{ type: 'paragraph' }] },
    });

    try {
      // 1) #### + space -> Heading 4
      for (const ch of '#### ') typeChar(ed, ch);
      expect(ed.getJSON().content?.[0]?.type).toBe('heading');
      expect(ed.getJSON().content?.[0]?.attrs?.level).toBe(4);

      // 2) ># .. >#### + space -> Toggle Heading 1..4
      for (const level of [1, 2, 3, 4] as const) {
        ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
        ed.commands.focus('end');
        for (const ch of `>${'#'.repeat(level)} `) typeChar(ed, ch);
        const first = ed.getJSON().content?.[0];
        expect(first?.type).toBe('toggleHeading');
        expect(first?.attrs?.level).toBe(level);
        expect(first?.attrs?.open).toBe(true);
      }

      // 3) $E=mc^2$ -> inlineMath, while $100$ remains plain text
      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      for (const ch of '公式 $E=mc^2$') typeChar(ed, ch);
      const inlineNodes = (ed.getJSON().content?.[0]?.content ?? []) as JSONContent[];
      expect(
        inlineNodes.some((n) => n.type === 'inlineMath' && n.attrs?.latex === 'E=mc^2'),
      ).toBe(true);

      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      for (const ch of '价格 $100$') typeChar(ed, ch);
      const currencyNodes = ed.getJSON().content?.[0]?.content ?? [];
      expect(currencyNodes.some((n) => n.type === 'inlineMath')).toBe(false);

      // 4) $$ + space -> blockMath
      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      for (const ch of '$$ ') typeChar(ed, ch);
      expect(ed.getJSON().content?.[0]?.type).toBe('blockMath');

      // 5) BubbleMenu A▾ Color & Highlight popover + ∑ convert to inlineMath
      ed.commands.setContent({
        type: 'doc',
        content: [{ type: 'paragraph', content: [{ type: 'text', text: 'x^2+y^2' }] }],
      });

      render(
        <div>
          <EditorBubbleMenu editor={ed} />
          <EditorContent editor={ed} />
        </div>,
      );

      act(() => {
        ed.chain().focus().setTextSelection({ from: 1, to: 8 }).run();
      });

      const colorBtn = await screen.findByRole('button', {
        name: '文字颜色与高亮',
        hidden: true,
      });
      fireEvent.click(colorBtn);
      fireEvent.click(screen.getByRole('button', { name: '文字颜色 朱红', hidden: true }));
      expect(ed.getAttributes('textStyle').color).toBe('#d44c47');

      fireEvent.click(colorBtn);
      fireEvent.click(screen.getByRole('button', { name: '背景高亮 柔和黄', hidden: true }));
      expect(ed.getAttributes('highlight').color).toBe('#fef08a');

      fireEvent.click(screen.getByRole('button', { name: '转为行内公式', hidden: true }));
      const afterMath = (ed.getJSON().content?.[0]?.content ?? []) as JSONContent[];
      expect(
        afterMath.some((n) => n.type === 'inlineMath' && n.attrs?.latex === 'x^2+y^2'),
      ).toBe(true);
    } finally {
      ed.destroy();
    }

    // 6) $$ + Enter inside mounted NoteEditor converts paragraph into blockMath in edit mode
    const { container } = render(
      <NoteEditor
        noteId="note-blockmath-enter"
        initialContent={{
          type: 'doc',
          content: [{ type: 'paragraph', content: [{ type: 'text', text: '$$' }] }],
        }}
      />,
    );
    const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;
    act(() => {
      fireEvent.keyDown(pm, { key: 'Enter' });
    });
    await waitFor(() => {
      expect(container.querySelector('[data-type="blockMath"]')).not.toBeNull();
      expect(screen.getByLabelText('块级公式 LaTeX 源码')).toBeTruthy();
    });
  });

  it('parses & resolves [[...]] InputRule with same-folder priority, folder/title, case-insensitivity, and #heading anchors', () => {
    const typeChar = (ed: Editor, ch: string) => {
      const { from, to } = ed.state.selection;
      let handled = false;
      ed.view.someProp('handleTextInput', (fn) => {
        if (fn(ed.view, from, to, ch, () => ed.state.tr.insertText(ch, from, to))) {
          handled = true;
          return true;
        }
        return false;
      });
      if (!handled) {
        ed.view.dispatch(ed.state.tr.insertText(ch, from, to));
      }
    };

    const notes: LinkableNoteItem[] = [
      {
        id: 'note-other-newer',
        title: 'Design Spec',
        excerpt: '其他目录更新较新的版本',
        folderId: 'folder-product',
        folderPath: '产品',
        updatedAt: 5000,
      },
      {
        id: 'note-same-folder',
        title: 'Design Spec',
        excerpt: '当前研发目录版本',
        folderId: 'folder-eng',
        folderPath: '研发',
        updatedAt: 2000,
      },
      {
        id: 'note-arch',
        title: '架构总览',
        excerpt: '系统核心存储与同步设计',
        folderId: 'folder-eng',
        folderPath: '研发/后端',
        updatedAt: 3000,
      },
    ];

    // Pure parser & resolver checks
    const parsed = parseWikiLinkRaw('研发/后端/架构总览#存储层');
    expect(parsed).toEqual({
      notePath: '研发/后端/架构总览',
      folderHint: '研发/后端',
      title: '架构总览',
      heading: '存储层',
      alias: '',
    });
    expect(resolveLinkableNote(parsed!, notes, 'folder-product')?.id).toBe('note-arch');

    const ed = new Editor({
      extensions: [
        StarterKit,
        NoteLink.configure({
          getNoteId: () => 'note-current',
          getLinkableNotes: () => notes,
          getCurrentFolderId: () => 'folder-eng',
          getOnOpenNoteLink: () => undefined,
          getOnCreateAndLinkNote: () => undefined,
        }),
      ],
      content: { type: 'doc', content: [{ type: 'paragraph' }] },
    });

    try {
      // 1) Case-insensitive [[design spec]] prefers same-folder note despite older updatedAt
      for (const ch of '参考 [[design spec]]') typeChar(ed, ch);
      const nodes1 = (ed.getJSON().content?.[0]?.content ?? []) as JSONContent[];
      const link1 = nodes1.find((n) => n.type === 'noteLink');
      expect(link1?.attrs).toEqual({
        targetId: 'note-same-folder',
        label: 'Design Spec',
        heading: '',
        trigger: 'wikilink',
      });

      // 2) Folder-qualified [[产品/design spec#目标]] selects other folder explicitly + keeps heading
      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      for (const ch of '查看 [[产品/design spec#目标]]') typeChar(ed, ch);
      const nodes2 = (ed.getJSON().content?.[0]?.content ?? []) as JSONContent[];
      const link2 = nodes2.find((n) => n.type === 'noteLink');
      expect(link2?.attrs).toEqual({
        targetId: 'note-other-newer',
        label: 'Design Spec',
        heading: '目标',
        trigger: 'wikilink',
      });

      // 3) Unresolved [[待建笔记#提纲]] sets targetId: null
      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      for (const ch of '[[待建笔记#提纲]]') typeChar(ed, ch);
      const nodes3 = (ed.getJSON().content?.[0]?.content ?? []) as JSONContent[];
      const link3 = nodes3.find((n) => n.type === 'noteLink');
      expect(link3?.attrs).toEqual({
        targetId: null,
        label: '待建笔记',
        heading: '提纲',
        trigger: 'wikilink',
      });

      // 4) Inside codeBlock, [[design spec]] stays plain text
      ed.commands.setContent({
        type: 'doc',
        content: [{ type: 'codeBlock', content: [{ type: 'text', text: '// ' }] }],
      });
      ed.commands.setTextSelection(4);
      for (const ch of '[[design spec]]') typeChar(ed, ch);
      const codeBlockNode = ed.getJSON().content?.[0] as JSONContent | undefined;
      expect(codeBlockNode?.type).toBe('codeBlock');
      expect(codeBlockNode?.content?.[0]?.text).toBe('// [[design spec]]');
    } finally {
      ed.destroy();
    }
  });

  it('guards @ mention trigger against email addresses like a@b.com while activating at line start and after whitespace', () => {
    const notes: LinkableNoteItem[] = [
      {
        id: 'n1',
        title: '会议纪要',
        excerpt: '周会讨论结论',
        folderId: 'f1',
        folderPath: '工作',
        updatedAt: 1000,
      },
    ];

    const ed = new Editor({
      extensions: [
        StarterKit,
        NoteLink.configure({
          getNoteId: () => 'curr',
          getLinkableNotes: () => notes,
          getCurrentFolderId: () => 'f1',
          getOnOpenNoteLink: () => undefined,
          getOnCreateAndLinkNote: () => undefined,
        }),
      ],
      content: { type: 'doc', content: [{ type: 'paragraph' }] },
    });

    try {
      // Email address must NOT trigger mention suggestion
      ed.commands.insertContent('联系 a@b.com');
      const emailState = NoteLinkMentionPluginKey.getState(ed.state) as
        | { active?: boolean }
        | undefined;
      expect(emailState?.active).toBe(false);

      // No space before @ (e.g. 中文@会议) must NOT trigger
      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      ed.commands.insertContent('中文@会议');
      const noSpaceState = NoteLinkMentionPluginKey.getState(ed.state) as
        | { active?: boolean }
        | undefined;
      expect(noSpaceState?.active).toBe(false);

      // Start of line `@会议` triggers mention suggestion
      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      ed.commands.insertContent('@会议');
      const startLineState = NoteLinkMentionPluginKey.getState(ed.state) as
        | { active?: boolean; query?: string }
        | undefined;
      expect(startLineState?.active).toBe(true);
      expect(startLineState?.query).toBe('会议');

      // After whitespace `参考 @会` triggers mention suggestion
      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      ed.commands.insertContent('参考 @会');
      const afterSpaceState = NoteLinkMentionPluginKey.getState(ed.state) as
        | { active?: boolean; query?: string }
        | undefined;
      expect(afterSpaceState?.active).toBe(true);
      expect(afterSpaceState?.query).toBe('会');

      // `[[` triggers wikilink anywhere (including directly after CJK characters without space)
      ed.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      ed.commands.focus('end');
      ed.commands.insertContent('参考[[工作/会议#议程');
      const wikiState = NoteLinkWikiPluginKey.getState(ed.state) as
        | { active?: boolean; query?: string }
        | undefined;
      expect(wikiState?.active).toBe(true);
      expect(wikiState?.query).toBe('工作/会议#议程');
    } finally {
      ed.destroy();
    }
  });

  it('syncs noteLink title live on rename, degrades missing/unresolved links cleanly, shows 250ms hover preview, and fires click callbacks', async () => {
    vi.useFakeTimers();
    try {
      const notesV1: LinkableNoteItem[] = [
        {
          id: 'note-alpha',
          title: '旧架构方案',
          excerpt: '核心数据同步与双链索引架构说明',
          folderId: 'f-eng',
          folderPath: '研发/架构',
          updatedAt: 2000,
        },
        {
          id: 'note-beta',
          title: '即将删除的笔记',
          excerpt: '临时草稿内容',
          folderId: 'f-eng',
          folderPath: '研发',
          updatedAt: 1500,
        },
      ];

      const docWithLinks: JSONContent = {
        type: 'doc',
        content: [
          {
            type: 'paragraph',
            content: [
              { type: 'text', text: '详见 ' },
              {
                type: 'noteLink',
                attrs: {
                  targetId: 'note-alpha',
                  label: '旧架构方案',
                  heading: '索引层',
                  trigger: 'wikilink',
                },
              },
              { type: 'text', text: '、' },
              {
                type: 'noteLink',
                attrs: {
                  targetId: 'note-beta',
                  label: '即将删除的笔记',
                  heading: '',
                  trigger: 'mention',
                },
              },
              { type: 'text', text: ' 与 ' },
              {
                type: 'noteLink',
                attrs: {
                  targetId: null,
                  label: '待建里程碑',
                  heading: 'Q4',
                  trigger: 'wikilink',
                },
              },
            ],
          },
        ],
      };

      const openedTargets: NoteLinkTarget[] = [];
      const onOpenNoteLink = vi.fn((target: NoteLinkTarget) => {
        openedTargets.push(target);
      });

      const { container, rerender } = render(
        <NoteEditor
          noteId="note-host"
          initialContent={docWithLinks}
          linkableNotes={notesV1}
          currentFolderId="f-eng"
          onOpenNoteLink={onOpenNoteLink}
        />,
      );

      // Flush ReactNodeView mount
      await act(async () => {
        vi.advanceTimersByTime(10);
      });

      const links = container.querySelectorAll<HTMLElement>('[data-type="noteLink"]');
      expect(links).toHaveLength(3);
      expect(links[0]?.getAttribute('data-link-state')).toBe('resolved');
      expect(links[0]?.textContent).toContain('旧架构方案');
      expect(links[0]?.textContent).toContain('#索引层');
      expect(links[2]?.getAttribute('data-link-state')).toBe('unresolved');
      expect(links[2]?.textContent).toContain('待建里程碑');

      // Live rename & trash update via linkableNotes prop rerender
      const notesV2: LinkableNoteItem[] = [
        {
          ...notesV1[0]!,
          title: '新架构方案 v2',
        },
        // note-beta removed (moved to Trash)
      ];

      rerender(
        <NoteEditor
          noteId="note-host"
          initialContent={docWithLinks}
          linkableNotes={notesV2}
          currentFolderId="f-eng"
          onOpenNoteLink={onOpenNoteLink}
        />,
      );

      const updatedLinks = container.querySelectorAll<HTMLElement>('[data-type="noteLink"]');
      expect(updatedLinks[0]?.textContent).toContain('新架构方案 v2');
      expect(updatedLinks[0]?.getAttribute('data-link-state')).toBe('resolved');
      expect(updatedLinks[1]?.textContent).toContain('即将删除的笔记');
      expect(updatedLinks[1]?.getAttribute('data-link-state')).toBe('missing');

      // Hover preview appears ONLY after 250ms and hides immediately on mouseLeave
      fireEvent.mouseEnter(updatedLinks[0]!);
      act(() => {
        vi.advanceTimersByTime(200);
      });
      expect(screen.queryByTestId('notelink-preview-card')).toBeNull();

      act(() => {
        vi.advanceTimersByTime(60);
      });
      const previewCard = screen.getByTestId('notelink-preview-card');
      expect(previewCard.textContent).toContain('研发/架构');
      expect(previewCard.textContent).toContain('核心数据同步与双链索引架构说明');

      fireEvent.mouseLeave(updatedLinks[0]!);
      expect(screen.queryByTestId('notelink-preview-card')).toBeNull();

      // Clicking resolved and unresolved links both invoke onOpenNoteLink with latest label & heading
      fireEvent.click(updatedLinks[0]!);
      fireEvent.click(updatedLinks[2]!);
      expect(openedTargets).toEqual([
        { targetId: 'note-alpha', label: '新架构方案 v2', heading: '索引层' },
        { targetId: null, label: '待建里程碑', heading: 'Q4' },
      ]);
    } finally {
      vi.useRealTimers();
    }
  });

  it('ranks same-folder notes first, supports "+ 创建并链接" with real targetId, IME guard, and slash /sl trigger', async () => {
    const notes: LinkableNoteItem[] = [
      {
        id: 'n-other-new',
        title: '迭代计划 A',
        excerpt: '其他目录最新',
        folderId: 'f-other',
        folderPath: '产品',
        updatedAt: 9000,
      },
      {
        id: 'n-same-old',
        title: '迭代计划 B',
        excerpt: '同目录较早',
        folderId: 'f-cur',
        folderPath: '研发',
        updatedAt: 1000,
      },
      {
        id: 'n-same-new',
        title: '迭代计划 C',
        excerpt: '同目录较新',
        folderId: 'f-cur',
        folderPath: '研发',
        updatedAt: 3000,
      },
    ];

    // Verify sorting: same-folder (desc by updatedAt) BEFORE other-folder
    const filtered = filterLinkableNotes(notes, '迭代计划', { currentFolderId: 'f-cur' });
    expect(filtered.items.map((n) => n.id)).toEqual(['n-same-new', 'n-same-old', 'n-other-new']);
    expect(filtered.hasExactMatch).toBe(false);

    // Exact title match hides "+ 创建并链接"
    const exactEntries = buildNoteLinkMenuEntries(notes, '迭代计划 a', {
      currentFolderId: 'f-cur',
      canCreate: true,
    });
    expect(exactEntries.some((e) => e.kind === 'create')).toBe(false);

    // Non-exact query appends "+ 创建并链接"
    const entriesWithCreate = buildNoteLinkMenuEntries(notes, '全新主题', {
      currentFolderId: 'f-cur',
      canCreate: true,
    });
    expect(entriesWithCreate).toEqual([
      { kind: 'create', title: '全新主题', heading: '' },
    ]);

    // NoteLinkMenu keyboard navigation & IME guard
    const menuRef = createRef<NoteLinkMenuHandle>();
    const onSelect = vi.fn();
    render(
      <NoteLinkMenu
        ref={menuRef}
        items={entriesWithCreate}
        query="全新主题"
        trigger="wikilink"
        command={onSelect}
      />,
    );
    expect(screen.getByText('+ 创建并链接 "全新主题"')).toBeTruthy();

    // IME composing Enter is ignored
    expect(
      menuRef.current?.onKeyDown(new KeyboardEvent('keydown', { key: 'Enter', isComposing: true })),
    ).toBe(false);
    expect(onSelect).not.toHaveBeenCalled();

    // Normal Enter selects the create entry
    act(() => {
      menuRef.current?.onKeyDown(new KeyboardEvent('keydown', { key: 'Enter' }));
    });
    expect(onSelect).toHaveBeenCalledWith({ kind: 'create', title: '全新主题', heading: '' });

    // Full integration: "+ 创建并链接" inside live Editor replaces `[[全新主题` with real targetId
    const onCreateAndLinkNote = vi.fn(async (title: string) => ({
      id: 'created-note-99',
      title,
    }));

    const ed = new Editor({
      extensions: [
        StarterKit,
        NoteLink.configure({
          getNoteId: () => 'host-note',
          getLinkableNotes: () => notes,
          getCurrentFolderId: () => 'f-cur',
          getOnOpenNoteLink: () => undefined,
          getOnCreateAndLinkNote: () => onCreateAndLinkNote,
        }),
      ],
      content: { type: 'doc', content: [{ type: 'paragraph' }] },
    });

    const mounted = render(<EditorContent editor={ed} />);

    try {
      act(() => {
        ed.commands.insertContent('参考 [[全新双链目标');
      });

      const createBtn = await screen.findByRole('option', {
        name: /\+ 创建并链接 "全新双链目标"/,
      });
      fireEvent.click(createBtn);

      await waitFor(() => {
        expect(onCreateAndLinkNote).toHaveBeenCalledWith('全新双链目标');
        const inlineNodes = (ed.getJSON().content?.[0]?.content ?? []) as JSONContent[];
        const inserted = inlineNodes.find((n) => n.type === 'noteLink');
        expect(inserted?.attrs).toEqual({
          targetId: 'created-note-99',
          label: '全新双链目标',
          heading: '',
          trigger: 'wikilink',
        });
      });
    } finally {
      mounted.unmount();
      ed.destroy();
    }

    // Slash command `/sl`, `/link`, `/mention`, `/双链` match `noteLink` and its action inserts `[[` to open wiki menu
    const slashItems = buildSlashMenuItems({
      getNoteId: () => 'host-note',
      getOnSlashCommand: () => undefined,
      getOnPickFile: () => undefined,
    });
    expect(filterSlashMenuItems(slashItems, 'sl')[0]?.id).toBe('noteLink');
    expect(filterSlashMenuItems(slashItems, 'link')[0]?.id).toBe('noteLink');
    expect(filterSlashMenuItems(slashItems, 'mention')[0]?.id).toBe('noteLink');
    expect(filterSlashMenuItems(slashItems, '双链')[0]?.id).toBe('noteLink');

    const slashActionEditor = new Editor({
      extensions: [
        StarterKit,
        NoteLink.configure({
          getNoteId: () => 'host-note',
          getLinkableNotes: () => notes,
          getCurrentFolderId: () => 'f-cur',
          getOnOpenNoteLink: () => undefined,
          getOnCreateAndLinkNote: () => undefined,
        }),
      ],
      content: { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: '/sl' }] }] },
    });
    try {
      const noteLinkSlash = slashItems.find((i) => i.id === 'noteLink')!;
      act(() => {
        noteLinkSlash.action({
          editor: slashActionEditor,
          range: { from: 1, to: 4 },
          query: 'sl',
        });
      });
      expect(slashActionEditor.getText()).toBe('[[');
      const wikiAfterSlash = NoteLinkWikiPluginKey.getState(slashActionEditor.state) as
        | { active?: boolean }
        | undefined;
      expect(wikiAfterSlash?.active).toBe(true);
    } finally {
      slashActionEditor.destroy();
    }
  });

  it('auto-expands collapsed toggle headings on scrollToHeading, smooth-scrolls, and applies 1.5s highlight pulse', async () => {
    const scrollIntoViewMock = vi.fn();
    const origScrollIntoView = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scrollIntoViewMock;

    try {
      const docWithCollapsedToggle: JSONContent = {
        type: 'doc',
        content: [
          {
            type: 'toggleHeading',
            attrs: { level: 2, open: false },
            content: [
              { type: 'toggleHeadingSummary', content: [{ type: 'text', text: '架构细节' }] },
              {
                type: 'toggleHeadingContent',
                content: [
                  {
                    type: 'heading',
                    attrs: { level: 3 },
                    content: [{ type: 'text', text: '索引协议' }],
                  },
                  { type: 'paragraph', content: [{ type: 'text', text: 'SQLite FTS 与反链' }] },
                ],
              },
            ],
          },
        ],
      };

      const { container, rerender } = render(
        <NoteEditor
          noteId="note-scroll-1"
          initialContent={docWithCollapsedToggle}
          scrollToHeading="索引协议"
        />,
      );

      await waitFor(() => {
        const toggleEl = container.querySelector('[data-type="toggleHeading"]');
        expect(toggleEl?.getAttribute('data-open')).toBe('true');
        expect(scrollIntoViewMock).toHaveBeenCalledWith({
          behavior: 'smooth',
          block: 'center',
        });
        const h3 = container.querySelector('.mote-prosemirror h3');
        expect(h3?.classList.contains('mote-heading-anchor-highlight')).toBe(true);
      });

      // Also verify direct scrollToHeading targeting a collapsed toggleHeading itself
      scrollIntoViewMock.mockClear();
      rerender(
        <NoteEditor
          noteId="note-scroll-2"
          initialContent={docWithCollapsedToggle}
          scrollToHeading="架构细节"
        />,
      );
      await waitFor(() => {
        const toggleEl = container.querySelector('[data-type="toggleHeading"]');
        expect(toggleEl?.getAttribute('data-open')).toBe('true');
        expect(scrollIntoViewMock).toHaveBeenCalledWith({
          behavior: 'smooth',
          block: 'center',
        });
        const summary = container.querySelector('[data-type="toggleHeadingSummary"]');
        expect(summary?.classList.contains('mote-heading-anchor-highlight')).toBe(true);
      });
    } finally {
      HTMLElement.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it('exports noteLink to [[label]] / [[label#heading]] in Markdown and includes noteLink text in projection', () => {
    const docWithNoteLinks: JSONContent = {
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          content: [
            { type: 'text', text: '参见 ' },
            {
              type: 'noteLink',
              attrs: {
                targetId: 'id-1',
                label: '系统设计',
                heading: '',
                trigger: 'wikilink',
              },
            },
            { type: 'text', text: ' 与 ' },
            {
              type: 'noteLink',
              attrs: {
                targetId: 'id-2',
                label: 'API 规范',
                heading: '认证',
                trigger: 'mention',
              },
            },
          ],
        },
      ],
    };

    const md = docToMarkdown(docWithNoteLinks);
    expect(md).toBe('参见 [[系统设计]] 与 [[API 规范#认证]]');

    const ed = new Editor({
      extensions: [StarterKit, NoteLink],
      content: docWithNoteLinks,
    });
    try {
      const projection = extractEditorProjection(ed.state.doc);
      expect(projection.plain_text).toBe('参见 系统设计 与 API 规范#认证');
      expect(projection.excerpt).toBe('参见 系统设计 与 API 规范#认证');
    } finally {
      ed.destroy();
    }
  });

  it('supports Multi-Column Layout (2–4 cols): create, add column (max 4), drag resize with 15% floor, equalize, unwrap preserving all content, projection & Markdown', async () => {
    // 1) Programmatic schema + commands verification
    const ed = new Editor({
      extensions: [StarterKit, ...createColumnExtensions()],
      content: { type: 'doc', content: [{ type: 'paragraph' }] },
    });

    try {
      expect(insertColumns(ed, 2)).toBe(true);
      const doc2 = ed.getJSON() as JSONContent;
      const colList = doc2.content?.[0];
      expect(colList?.type).toBe('columnList');
      expect(colList?.attrs?.columns).toBe(2);
      expect(colList?.content).toHaveLength(2);
      expect(colList?.content?.[0]?.attrs?.width).toBe(50);
      expect(colList?.content?.[1]?.attrs?.width).toBe(50);

      // Add columns up to 4; 5th attempt returns false
      expect(addColumnToList(ed, 0)).toBe(true);
      const doc3 = ed.getJSON() as JSONContent;
      expect(doc3.content?.[0]?.attrs?.columns).toBe(3);
      expect(doc3.content?.[0]?.content).toHaveLength(3);

      expect(addColumnToList(ed, 0)).toBe(true);
      const doc4 = ed.getJSON() as JSONContent;
      expect(doc4.content?.[0]?.attrs?.columns).toBe(4);
      expect(doc4.content?.[0]?.content).toHaveLength(4);
      expect(doc4.content?.[0]?.content?.[0]?.attrs?.width).toBe(25);

      expect(addColumnToList(ed, 0)).toBe(false);

      // Equalize helper
      expect(equalizeColumns(ed, 0)).toBe(true);
      const docEq = ed.getJSON() as JSONContent;
      expect(docEq.content?.[0]?.content?.map((c) => c.attrs?.width)).toEqual([
        25, 25, 25, 25,
      ]);

      // Unwrap preserves all blocks from every column
      ed.commands.setContent({
        type: 'doc',
        content: [
          {
            type: 'columnList',
            attrs: { columns: 2 },
            content: [
              {
                type: 'column',
                attrs: { width: 40 },
                content: [
                  { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: '左栏标题' }] },
                  { type: 'paragraph', content: [{ type: 'text', text: '左栏段落' }] },
                ],
              },
              {
                type: 'column',
                attrs: { width: 60 },
                content: [{ type: 'paragraph', content: [{ type: 'text', text: '右栏内容' }] }],
              },
            ],
          },
        ],
      });

      expect(unwrapColumnsToSingleColumn(ed, 0)).toBe(true);
      const unwrapped = ed.getJSON() as JSONContent;
      expect(unwrapped.content?.some((n) => n.type === 'columnList')).toBe(false);
      const nonEmptyTypes = (unwrapped.content ?? [])
        .filter((n) => n.type !== 'paragraph' || (n.content && n.content.length > 0))
        .map((n) => n.type);
      expect(nonEmptyTypes).toEqual(['heading', 'paragraph', 'paragraph']);
      expect(ed.getText()).toContain('左栏标题');
      expect(ed.getText()).toContain('左栏段落');
      expect(ed.getText()).toContain('右栏内容');
    } finally {
      ed.destroy();
    }

    // 2) Full mounted NoteEditor interactive toolbar + drag resize + projection & Markdown export
    const colDoc: JSONContent = {
      type: 'doc',
      content: [
        {
          type: 'columnList',
          attrs: { columns: 2 },
          content: [
            {
              type: 'column',
              attrs: { width: 50 },
              content: [
                { type: 'paragraph', content: [{ type: 'text', text: '第一栏要点' }] },
                {
                  type: 'moteImage',
                  attrs: { sha256: HASH_IMG_1, width: 320, height: 180, caption: '栏内配图' },
                },
              ],
            },
            {
              type: 'column',
              attrs: { width: 50 },
              content: [{ type: 'paragraph', content: [{ type: 'text', text: '第二栏结论' }] }],
            },
          ],
        },
      ],
    };

    const changes: EditorContentChange[] = [];
    const { container } = render(
      <NoteEditor
        noteId="note-columns-1"
        initialContent={colDoc}
        onContentChange={(c) => changes.push(c)}
      />,
    );

    await waitFor(() => {
      const colListEl = container.querySelector<HTMLElement>('[data-type="columnList"]');
      expect(colListEl).not.toBeNull();
      expect(colListEl?.getAttribute('data-columns')).toBe('2');
    });

    // Drag divider far right -> clamped so right column stays >= 15%
    const divider = container.querySelector<HTMLElement>('[data-divider-index="0"]');
    expect(divider).not.toBeNull();
    fireEvent.mouseDown(divider!, { clientX: 300 });
    fireEvent.mouseMove(document, { clientX: 900 });
    fireEvent.mouseUp(document);

    await waitFor(() => {
      const latest = changes[changes.length - 1];
      const latestCols = latest?.content_json.content?.[0]?.content ?? [];
      expect(latestCols).toHaveLength(2);
      expect(latestCols[0]?.attrs?.width).toBe(85);
      expect(latestCols[1]?.attrs?.width).toBe(15);
      // Projection traverses into columns for both text and CAS blobs
      expect(latest?.plain_text).toContain('第一栏要点');
      expect(latest?.plain_text).toContain('栏内配图');
      expect(latest?.plain_text).toContain('第二栏结论');
      expect(latest?.cover_blob_hash).toBe(HASH_IMG_1);
      expect(latest?.blob_hashes).toContain(HASH_IMG_1);
    });

    // Click 均分宽度 -> back to 50 / 50
    fireEvent.click(screen.getByRole('button', { name: '均分宽度' }));
    await waitFor(() => {
      const latest = changes[changes.length - 1];
      const latestCols = latest?.content_json.content?.[0]?.content ?? [];
      expect(latestCols[0]?.attrs?.width).toBe(50);
      expect(latestCols[1]?.attrs?.width).toBe(50);
    });

    // Click + 加一栏 twice -> reaches 4 columns and disables button
    fireEvent.click(screen.getByRole('button', { name: '加一栏' }));
    fireEvent.click(screen.getByRole('button', { name: '加一栏' }));
    await waitFor(() => {
      expect(container.querySelector('[data-type="columnList"]')?.getAttribute('data-columns')).toBe(
        '4',
      );
      expect((screen.getByRole('button', { name: '加一栏' }) as HTMLButtonElement).disabled).toBe(
        true,
      );
    });

    // Click 拆分为单栏 -> unwraps without losing content
    fireEvent.click(screen.getByRole('button', { name: '拆分为单栏' }));
    await waitFor(() => {
      expect(container.querySelector('[data-type="columnList"]')).toBeNull();
      expect(container.textContent).toContain('第一栏要点');
      expect(container.textContent).toContain('第二栏结论');
    });

    // Markdown export preserves all column contents in order
    const md = docToMarkdown(colDoc);
    expect(md).toContain('第一栏要点');
    expect(md).toContain(`![栏内配图](assets/${HASH_IMG_1})`);
    expect(md).toContain('第二栏结论');
  });

  it('supports [[note# secondary heading autocomplete with same-folder priority, caching, level badges, filtering, and anchor insertion', async () => {
    clearNoteHeadingsCache();

    const notes: LinkableNoteItem[] = [
      {
        id: 'note-storage-other',
        title: '本地存储设计',
        excerpt: '旧版备份',
        folderId: 'f-archive',
        folderPath: '归档',
        updatedAt: 5000,
      },
      {
        id: 'note-storage-same',
        title: '本地存储设计',
        excerpt: 'SQLite + CAS 核心方案',
        folderId: 'f-arch',
        folderPath: '架构',
        updatedAt: 2000,
      },
    ];

    const headingsByNote: Record<string, NoteHeadingItem[]> = {
      'note-storage-same': [
        { text: '架构总览', level: 1, kind: 'heading' },
        { text: '索引协议与反链', level: 2, kind: 'toggleHeading' },
        { text: 'CAS 附件存储', level: 3, kind: 'heading' },
      ],
      'note-storage-other': [{ text: '归档说明', level: 2, kind: 'heading' }],
    };

    const fetchNoteHeadings = vi.fn(async (id: string) => headingsByNote[id] ?? []);

    // Pure helpers check: same-folder wins without folder hint; folder hint overrides cleanly
    expect(resolveHeadingModeTarget('本地存储设计#索', notes, 'f-arch')?.targetNote.id).toBe(
      'note-storage-same',
    );
    expect(resolveHeadingModeTarget('归档/本地存储设计#', notes, 'f-arch')?.targetNote.id).toBe(
      'note-storage-other',
    );
    const filteredEntries = buildHeadingMenuEntries(
      notes[1]!,
      headingsByNote['note-storage-same']!,
      '索引',
    );
    expect(filteredEntries).toHaveLength(1);

    const ed = new Editor({
      extensions: [
        StarterKit,
        NoteLink.configure({
          getNoteId: () => 'host-note',
          getLinkableNotes: () => notes,
          getCurrentFolderId: () => 'f-arch',
          getOnOpenNoteLink: () => undefined,
          getOnCreateAndLinkNote: () => undefined,
          getFetchNoteHeadings: () => fetchNoteHeadings,
        }),
      ],
      content: { type: 'doc', content: [{ type: 'paragraph' }] },
    });

    const mounted = render(<EditorContent editor={ed} />);

    try {
      // Typing `[[本地存储设计#` enters secondary heading list and fetches headings once
      act(() => {
        ed.commands.insertContent('参考 [[本地存储设计#');
      });

      const headingListbox = await screen.findByRole('listbox', { name: '跳转到标题菜单' });
      expect(headingListbox.textContent).toContain('跳转到标题');

      await waitFor(() => {
        expect(fetchNoteHeadings).toHaveBeenCalledTimes(1);
        expect(fetchNoteHeadings).toHaveBeenCalledWith('note-storage-same');
        expect(screen.getByRole('option', { name: /架构总览/ })).toBeTruthy();
        expect(screen.getByRole('option', { name: /索引协议与反链/ })).toBeTruthy();
      });

      // Toggle heading renders `▸ H2` micro-badge; normal heading renders `H1`
      const toggleOption = screen.getByRole('option', { name: /索引协议与反链/ });
      expect(toggleOption.textContent).toContain('▸ H2');
      expect(toggleOption.getAttribute('data-heading-kind')).toBe('toggleHeading');

      // Typing filter keyword `索` filters via in-memory cache (NO second network call!)
      act(() => {
        ed.commands.insertContent('索');
      });

      await waitFor(() => {
        expect(screen.queryByRole('option', { name: /架构总览/ })).toBeNull();
        expect(screen.getByRole('option', { name: /索引协议与反链/ })).toBeTruthy();
      });
      expect(fetchNoteHeadings).toHaveBeenCalledTimes(1);

      // Selecting the heading inserts precise anchor `noteLink` with targetId + label + heading
      fireEvent.click(screen.getByRole('option', { name: /索引协议与反链/ }));

      await waitFor(() => {
        const inlineNodes = (ed.getJSON().content?.[0]?.content ?? []) as JSONContent[];
        const inserted = inlineNodes.find((n) => n.type === 'noteLink');
        expect(inserted?.attrs).toEqual({
          targetId: 'note-storage-same',
          label: '本地存储设计',
          heading: '索引协议与反链',
          trigger: 'wikilink',
        });
      });
    } finally {
      mounted.unmount();
      ed.destroy();
    }
  });

  it('renders right-edge Floating Tick-Mark TOC for >=2 headings (hidden in compact/showToc=false), expands on hover, and auto-expands collapsed toggle headings on click', async () => {
    const scrollIntoViewMock = vi.fn();
    const origScrollIntoView = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scrollIntoViewMock;

    try {
      const singleHeadingDoc: JSONContent = {
        type: 'doc',
        content: [
          { type: 'heading', attrs: { level: 1 }, content: [{ type: 'text', text: '唯一标题' }] },
        ],
      };

      const multiHeadingDoc: JSONContent = {
        type: 'doc',
        content: [
          { type: 'heading', attrs: { level: 1 }, content: [{ type: 'text', text: '引言概述' }] },
          { type: 'paragraph', content: [{ type: 'text', text: '背景介绍' }] },
          {
            type: 'toggleHeading',
            attrs: { level: 2, open: false },
            content: [
              { type: 'toggleHeadingSummary', content: [{ type: 'text', text: '折叠架构细节' }] },
              {
                type: 'toggleHeadingContent',
                content: [
                  {
                    type: 'heading',
                    attrs: { level: 3 },
                    content: [{ type: 'text', text: '深层索引节点' }],
                  },
                ],
              },
            ],
          },
        ],
      };

      // < 2 headings -> TOC hidden
      const { rerender, container } = render(
        <NoteEditor noteId="toc-1" initialContent={singleHeadingDoc} />,
      );
      expect(screen.queryByTestId('floating-toc')).toBeNull();

      // compact mode -> TOC auto-disabled even with >= 2 headings
      rerender(<NoteEditor noteId="toc-2" initialContent={multiHeadingDoc} compact />);
      expect(screen.queryByTestId('floating-toc')).toBeNull();

      // showToc={false} -> TOC hidden
      rerender(<NoteEditor noteId="toc-3" initialContent={multiHeadingDoc} showToc={false} />);
      expect(screen.queryByTestId('floating-toc')).toBeNull();

      // Full mode with >= 2 headings -> renders tick marks
      rerender(<NoteEditor noteId="toc-4" initialContent={multiHeadingDoc} />);
      const tocNav = await screen.findByTestId('floating-toc');
      const ticks = tocNav.querySelectorAll('.mote-floating-toc-tick');
      expect(ticks).toHaveLength(3);
      expect(ticks[0]?.getAttribute('data-level')).toBe('1');
      expect(ticks[1]?.getAttribute('data-level')).toBe('2');
      expect(ticks[1]?.getAttribute('data-collapsed')).toBe('true');

      // Hover opens expanded TOC card listing all headings with collapsed indicator
      fireEvent.mouseEnter(tocNav);
      const card = await screen.findByTestId('floating-toc-card');
      expect(card.textContent).toContain('引言概述');
      expect(card.textContent).toContain('折叠架构细节');
      expect(card.textContent).toContain('深层索引节点');

      const collapsedBtn = card.querySelector<HTMLButtonElement>('[data-collapsed="true"]');
      expect(collapsedBtn).not.toBeNull();

      // Clicking the collapsed toggle heading auto-expands it, smooth-scrolls, and pulses highlight
      fireEvent.click(collapsedBtn!);
      await waitFor(() => {
        expect(container.querySelector('[data-type="toggleHeading"]')?.getAttribute('data-open')).toBe(
          'true',
        );
        expect(scrollIntoViewMock).toHaveBeenCalledWith({
          behavior: 'smooth',
          block: 'center',
        });
        expect(
          container
            .querySelector('[data-type="toggleHeadingSummary"]')
            ?.classList.contains('mote-heading-anchor-highlight'),
        ).toBe(true);
      });
    } finally {
      HTMLElement.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it('supports in-document Find & Replace (⌘F / ⌘⌥F): highlights matches, auto-expands collapsed toggles on hit, case/regex toggles, single/all replace, and Esc close', async () => {
    const scrollIntoViewMock = vi.fn();
    const origScrollIntoView = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scrollIntoViewMock;

    try {
      const docWithCollapsedMatch: JSONContent = {
        type: 'doc',
        content: [
          { type: 'paragraph', content: [{ type: 'text', text: 'Mote 本地优先，mote 速度极快。' }] },
          {
            type: 'toggleBlock',
            attrs: { open: false },
            content: [
              { type: 'toggleHeadingSummary', content: [{ type: 'text', text: '隐藏备注' }] },
              {
                type: 'toggleHeadingContent',
                content: [
                  {
                    type: 'paragraph',
                    content: [{ type: 'text', text: '折叠里的 MOTE 关键词' }],
                  },
                ],
              },
            ],
          },
        ],
      };

      const onEscape = vi.fn();
      const { container } = render(
        <NoteEditor
          noteId="find-1"
          initialContent={docWithCollapsedMatch}
          onEscape={onEscape}
        />,
      );

      const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;

      // ⌘F opens Find bar
      fireEvent.keyDown(pm, { key: 'f', metaKey: true });
      const findBar = await screen.findByTestId('find-replace-bar');
      expect(findBar).toBeTruthy();
      expect(screen.queryByTestId('find-replace-row')).toBeNull();

      // Search 'mote' (case-insensitive default -> 3 matches)
      const findInput = screen.getByLabelText('查找内容');
      fireEvent.change(findInput, { target: { value: 'mote' } });

      await waitFor(() => {
        expect(screen.getByTestId('find-match-count').textContent).toBe('1 / 3');
        expect(container.querySelectorAll('.mote-find-match')).toHaveLength(3);
        expect(container.querySelectorAll('.mote-find-match.is-active')).toHaveLength(1);
      });

      // Toggle case-sensitive -> only 1 exact lowercase 'mote'
      fireEvent.click(screen.getByRole('button', { name: '区分大小写' }));
      await waitFor(() => {
        expect(screen.getByTestId('find-match-count').textContent).toBe('1 / 1');
      });

      // Turn case-sensitive back off -> 3 matches again, navigate with Enter to 3rd match inside collapsed toggleBlock!
      fireEvent.click(screen.getByRole('button', { name: '区分大小写' }));
      await waitFor(() => {
        expect(screen.getByTestId('find-match-count').textContent).toBe('1 / 3');
      });

      fireEvent.keyDown(findInput, { key: 'Enter' });
      expect(screen.getByTestId('find-match-count').textContent).toBe('2 / 3');

      fireEvent.keyDown(findInput, { key: 'Enter' });
      await waitFor(() => {
        expect(screen.getByTestId('find-match-count').textContent).toBe('3 / 3');
        // Collapsed toggleBlock containing match #3 is automatically expanded!
        expect(container.querySelector('[data-type="toggleBlock"]')?.getAttribute('data-open')).toBe(
          'true',
        );
      });

      // Regex mode + invalid regex gracefully shows error
      fireEvent.click(screen.getByRole('button', { name: '使用正则表达式' }));
      fireEvent.change(findInput, { target: { value: '[unclosed' } });
      await waitFor(() => {
        expect(screen.getByTestId('find-match-count').textContent).toBe('正则有误');
      });
      // Valid regex matches 'Mote' / 'mote' / 'MOTE'
      fireEvent.change(findInput, { target: { value: 'mote' } });
      await waitFor(() => {
        expect(screen.getByTestId('find-match-count').textContent).toBe('1 / 3');
      });

      // ⌘⌥F expands Replace row
      fireEvent.keyDown(pm, { key: 'f', metaKey: true, altKey: true });
      await screen.findByTestId('find-replace-row');

      const replaceInput = screen.getByLabelText('替换为');
      fireEvent.change(replaceInput, { target: { value: 'QuietNotes' } });

      // Single replace replaces match #1, leaving 2 matches
      fireEvent.click(screen.getByRole('button', { name: '替换当前' }));
      await waitFor(() => {
        expect(pm.textContent).toContain('QuietNotes 本地优先');
        expect(screen.getByTestId('find-match-count').textContent).toBe('1 / 2');
      });

      // Replace All replaces remaining 2 occurrences
      fireEvent.click(screen.getByRole('button', { name: '全部替换' }));
      await waitFor(() => {
        expect(pm.textContent).toContain('QuietNotes 本地优先，QuietNotes 速度极快。');
        expect(pm.textContent).toContain('折叠里的 QuietNotes 关键词');
        expect(screen.getByTestId('find-match-count').textContent).toBe('0 / 0');
      });

      // Esc closes Find bar, clears decorations, and does NOT bubble to parent onEscape
      fireEvent.keyDown(findInput, { key: 'Escape' });
      await waitFor(() => {
        expect(screen.queryByTestId('find-replace-bar')).toBeNull();
        expect(container.querySelectorAll('.mote-find-match')).toHaveLength(0);
      });
      expect(onEscape).not.toHaveBeenCalled();
    } finally {
      HTMLElement.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it('inserts expanded template blocks in place via slash menu without overwriting existing note content', async () => {
    const onInsertTemplate = vi.fn(async (_id: string) => ({
      type: 'doc',
      content: [
        { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: '2026-11-27 议程' }] },
        { type: 'paragraph', content: [{ type: 'text', text: '结论与待办' }] },
      ],
    }));

    const items = buildSlashMenuItems({
      getNoteId: () => 'note-tpl-insert',
      getOnSlashCommand: () => undefined,
      getOnPickFile: () => undefined,
      getTemplates: () => [
        { id: 'tpl-meeting', name: '会议纪要', icon: '📝', description: '插入议程与待办' },
      ],
      getOnInsertTemplate: () => onInsertTemplate,
    });

    const tplItem = items.find((i) => i.id === 'template:tpl-meeting');
    expect(tplItem?.group).toBe('模板片段');

    const ed = new Editor({
      extensions: [StarterKit],
      content: {
        type: 'doc',
        content: [
          { type: 'paragraph', content: [{ type: 'text', text: '保留的已有前文' }] },
          { type: 'paragraph', content: [{ type: 'text', text: '/mb' }] },
          { type: 'paragraph', content: [{ type: 'text', text: '保留的已有后文' }] },
        ],
      },
    });

    try {
      // Position range covering `/mb` inside the 2nd paragraph
      const secondParaStart = 1 + '保留的已有前文'.length + 2;
      tplItem!.action({
        editor: ed,
        range: { from: secondParaStart, to: secondParaStart + 3 },
        query: 'mb',
      });

      await waitFor(() => {
        expect(onInsertTemplate).toHaveBeenCalledWith('tpl-meeting');
        const json = ed.getJSON();
        expect(json.content?.map((n) => n.type)).toEqual([
          'paragraph',
          'heading',
          'paragraph',
          'paragraph',
        ]);
        expect(ed.getText()).toContain('保留的已有前文');
        expect(ed.getText()).toContain('2026-11-27 议程');
        expect(ed.getText()).toContain('结论与待办');
        expect(ed.getText()).toContain('保留的已有后文');
      });

      // Also test pure insertTemplateBlocksAtPos safety on null input
      expect(insertTemplateBlocksAtPos(ed, null)).toBe(false);
    } finally {
      ed.destroy();
    }
  });

  it('sanitizes dirty Feishu/Notion/Web pasted HTML and auto-localizes pasted external http(s) images into CAS moteImage nodes', async () => {
    // 1) Pure sanitizer check
    const dirtyHtml = `
      <div class="notion-page-content" style="background-color: rgb(255, 255, 255); font-family: 'PingFang SC'; font-size: 15px; line-height: 2.2;">
        <h2 style="font-family: Arial; color: rgb(31, 35, 41); background-color: #f5f5f5;">清洗后的标题</h2>
        <p style="line-height: 28px; background-color: #ffffff;">
          <span style="font-weight: 700; font-size: 20px; color: #000000;">加粗文字</span>
          <span style="color: #d44c47; background-color: #fafafa;">保留朱红色</span>
          <a href="https://mote.local/docs" style="font-family: monospace;">安全链接</a>
          <a href="javascript:alert(1)">危险链接</a>
        </p>
        <ul>
          <li><input type="checkbox" checked />已完成待办</li>
        </ul>
        <script>window.__xss = 1;</script>
      </div>
    `;

    const { html: cleaned } = sanitizePastedHtml(dirtyHtml);
    expect(cleaned).not.toContain('background-color');
    expect(cleaned).not.toContain('font-family');
    expect(cleaned).not.toContain('font-size');
    expect(cleaned).not.toContain('line-height');
    expect(cleaned).not.toContain('javascript:');
    expect(cleaned).not.toContain('<script');
    expect(cleaned).toContain('<h2>清洗后的标题</h2>');
    expect(cleaned).toContain('<strong>加粗文字</strong>');
    expect(cleaned).toContain('color: #d44c47');
    expect(cleaned).toContain('href="https://mote.local/docs"');
    expect(cleaned).toContain('data-type="taskList"');
    expect(cleaned).toContain('data-checked="true"');

    // 2) Live NoteEditor HTML paste with external https:// image -> auto-localized to CAS moteImage
    const onFetchExternalImage = vi.fn(
      async (_url: string): Promise<UploadedBlobInfo> => ({
        sha256: HASH_IMG_2,
        objectUrl: 'blob:http://localhost/localized-img',
        mimeType: 'image/png',
        sizeBytes: 4096,
        width: 640,
        height: 360,
      }),
    );

    const changes: EditorContentChange[] = [];
    const { container } = render(
      <NoteEditor
        noteId="note-paste-sanitize"
        initialContent={{ type: 'doc', content: [{ type: 'paragraph' }] }}
        onFetchExternalImage={onFetchExternalImage}
        onContentChange={(c) => changes.push(c)}
      />,
    );

    const pm = container.querySelector<HTMLElement>('.mote-prosemirror[contenteditable="true"]')!;
    const htmlWithExternalImg = `
      <p style="font-family: Comic Sans; background-color: #eee;">前文介绍</p>
      <img src="https://cdn.example.com/arch-diagram.png" alt="系统架构图" />
      <p style="font-size: 24px; line-height: 3;">后文总结</p>
    `;

    const pasteEvt = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent;
    Object.defineProperty(pasteEvt, 'clipboardData', {
      value: {
        getData: (type: string) => (type === 'text/html' ? htmlWithExternalImg : ''),
        types: ['text/html'],
        files: [],
        items: [],
      },
    });

    act(() => {
      pm.dispatchEvent(pasteEvt);
    });

    await waitFor(() => {
      expect(onFetchExternalImage).toHaveBeenCalledTimes(1);
      expect(onFetchExternalImage).toHaveBeenCalledWith(
        'https://cdn.example.com/arch-diagram.png',
      );
      const imgBlock = container.querySelector('[data-type="mote-image"]');
      expect(imgBlock?.getAttribute('data-sha256')).toBe(HASH_IMG_2);
    });

    await waitFor(() => {
      const latest = changes[changes.length - 1];
      expect(latest?.plain_text).toContain('前文介绍');
      expect(latest?.plain_text).toContain('系统架构图');
      expect(latest?.plain_text).toContain('后文总结');
      expect(latest?.cover_blob_hash).toBe(HASH_IMG_2);
      expect(latest?.blob_hashes).toEqual([HASH_IMG_2]);
      // Ensure NO external URL leaked into persisted content_json
      expect(JSON.stringify(latest?.content_json)).not.toContain('cdn.example.com');
    });
  });

  it('supports moteWhiteboard Tiptap atomic block, /wb slash aliases, clean Markdown export, and zero projection pollution', async () => {
    // 1) Slash command aliases: /wb, /bb, /board, /白板 all surface the whiteboard block
    const slashItems = buildSlashMenuItems({
      getNoteId: () => 'note-wb',
      getOnSlashCommand: () => undefined,
      getOnPickFile: () => undefined,
    });
    for (const q of ['wb', 'bb', 'board', '白板']) {
      const filtered = filterSlashMenuItems(slashItems, q);
      expect(filtered[0]?.id).toBe('whiteboard');
    }

    // 2) Markdown export & Projection cleanliness
    const docWithWb: JSONContent = {
      type: 'doc',
      content: [
        { type: 'paragraph', content: [{ type: 'text', text: '架构说明正文' }] },
        {
          type: 'moteWhiteboard',
          attrs: { whiteboardId: 'wb-embed-1', title: '系统拓扑图', height: 400 },
        },
        { type: 'paragraph', content: [{ type: 'text', text: '后续计划' }] },
      ],
    };

    const md = docToMarkdown(docWithWb);
    expect(md).toContain('架构说明正文');
    expect(md).toContain('> [白板: 系统拓扑图]');
    expect(md).toContain('后续计划');

    // 3) Mounted NoteEditor renders embedded whiteboard preview card with live SVG, edit button, and clean projection
    const onOpenWhiteboardModal = vi.fn();
    const onExportWhiteboardSvg = vi.fn();
    const changes: EditorContentChange[] = [];
    const previewMap = new Map([
      [
        'wb-embed-1',
        {
          id: 'wb-embed-1',
          title: '系统拓扑图',
          thumbnailSvg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 60"><rect width="80" height="40"/></svg>',
          elementCount: 4,
        },
      ],
    ]);

    const { container } = render(
      <NoteEditor
        noteId="note-with-wb"
        initialContent={docWithWb}
        whiteboardsById={previewMap}
        onOpenWhiteboardModal={onOpenWhiteboardModal}
        onExportWhiteboardSvg={onExportWhiteboardSvg}
        onContentChange={(c) => changes.push(c)}
      />,
    );

    const wbBlock = await screen.findByTestId('embedded-whiteboard-wb-embed-1');
    expect(wbBlock).toBeTruthy();
    expect(wbBlock.textContent).toContain('系统拓扑图');
    expect(wbBlock.textContent).toContain('4 个元素');
    const previewImg = wbBlock.querySelector('img.mote-wb-preview-img') as HTMLImageElement | null;
    expect(previewImg?.src.startsWith('data:image/svg+xml;charset=utf-8,')).toBe(true);

    // Click edit & export actions
    fireEvent.click(screen.getByTestId('wb-block-edit-btn'));
    expect(onOpenWhiteboardModal).toHaveBeenCalledWith(
      'wb-embed-1',
      expect.objectContaining({ title: '系统拓扑图' }),
    );

    fireEvent.click(screen.getByTestId('wb-block-export-btn'));
    expect(onExportWhiteboardSvg).toHaveBeenCalledWith('wb-embed-1', '系统拓扑图');

    // Height toggle updates card height & emits clean projection without polluting excerpt
    fireEvent.click(screen.getByTestId('wb-block-height-btn'));
    await waitFor(() => {
      const latest = changes[changes.length - 1];
      expect(latest).toBeTruthy();
      expect(latest?.plain_text).toBe('架构说明正文\n后续计划');
      expect(latest?.excerpt).not.toContain('wb-embed-1');
      expect(latest?.excerpt).not.toContain('系统拓扑图');
    });

    // Remove button cleanly deletes the block
    fireEvent.click(screen.getByTestId('wb-block-remove-btn'));
    await waitFor(() => {
      expect(container.querySelector('[data-type="mote-whiteboard"]')).toBeNull();
    });
  });
});

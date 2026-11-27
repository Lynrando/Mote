import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { JSONContent } from '@tiptap/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NoteEditor } from './NoteEditor';
import { normalizeCodeLanguage } from './extensions/codeBlock';
import { buildSlashMenuItems, filterSlashMenuItems } from './extensions/slashCommand';
import { docToMarkdown } from './markdown';
import type { EditorContentChange, UploadedBlobInfo } from './types';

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
});

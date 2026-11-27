import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as Y from 'yjs';
import type { RemoteUpdateQueue } from '../sync/yjsManager';
import { NoteEditor } from './NoteEditor';
import { normalizeCodeLanguage } from './extensions/codeBlock';
import { buildSlashMenuItems, filterSlashMenuItems } from './extensions/slashCommand';
import { docToMarkdown } from './markdown';
import type { EditorProjectionUpdate, UploadedBlobInfo } from './types';

const HASH_IMG_1 = 'a'.repeat(64);
const HASH_IMG_2 = 'b'.repeat(64);
const HASH_ATTACH_1 = 'c'.repeat(64);

function createMockRemoteQueue(ydoc: Y.Doc): RemoteUpdateQueue & {
  pauseMock: ReturnType<typeof vi.fn>;
  resumeMock: ReturnType<typeof vi.fn>;
} {
  let paused = false;
  let buffer: Uint8Array[] = [];
  const listeners = new Set<(merged: Uint8Array) => void>();

  const applyBytes = (bytes: Uint8Array) => {
    if (bytes.byteLength === 0) return;
    Y.applyUpdate(ydoc, bytes, 'remote');
    for (const fn of listeners) fn(bytes);
  };

  const pauseMock = vi.fn(() => {
    paused = true;
  });

  const flush = () => {
    if (buffer.length === 0) return;
    const merged = buffer.length === 1 ? buffer[0]! : Y.mergeUpdates(buffer);
    buffer = [];
    applyBytes(merged);
  };

  const resumeMock = vi.fn(() => {
    paused = false;
    flush();
  });

  return {
    pauseMock,
    resumeMock,
    pause: pauseMock,
    resume: resumeMock,
    isPaused: () => paused,
    enqueue: (update: Uint8Array) => {
      if (paused) {
        buffer.push(update);
      } else {
        applyBytes(update);
      }
    },
    flush,
    pendingCount: () => buffer.length,
    onApplied: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
}

function appendParagraph(fragment: Y.XmlFragment, text: string): void {
  const p = new Y.XmlElement('paragraph');
  if (text) {
    const t = new Y.XmlText();
    t.insert(0, text);
    p.insert(0, [t]);
  }
  fragment.insert(fragment.length, [p]);
}

function createXmlEl(
  name: string,
  attrs: Record<string, unknown> = {},
  children: Array<Y.XmlElement | Y.XmlText> = [],
): Y.XmlElement {
  const el = new Y.XmlElement(name);
  for (const [k, v] of Object.entries(attrs)) {
    el.setAttribute(k, v as never);
  }
  if (children.length > 0) {
    el.insert(0, children);
  }
  return el;
}

function appendElement(
  parent: Y.XmlFragment | Y.XmlElement,
  name: string,
  attrs: Record<string, unknown> = {},
  children: Array<Y.XmlElement | Y.XmlText> = [],
): Y.XmlElement {
  const el = createXmlEl(name, attrs, children);
  parent.insert(parent.length, [el]);
  return el;
}

function createText(text: string): Y.XmlText {
  const t = new Y.XmlText();
  t.insert(0, text);
  return t;
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('NoteEditor (M3 Tiptap v3 block editor)', () => {
  it('mounts cleanly and syncs bidirectionally with Yjs without duplicating paragraphs', async () => {
    const docA = new Y.Doc();
    docA.transact(() => {
      appendParagraph(docA.getXmlFragment('content'), '第一段本地内容');
    });

    const docB = new Y.Doc();
    Y.applyUpdate(docB, Y.encodeStateAsUpdate(docA));

    // Wire two-way sync between docA and docB
    docA.on('update', (u, origin) => {
      if (origin !== 'remote') Y.applyUpdate(docB, u, 'remote');
    });
    docB.on('update', (u, origin) => {
      if (origin !== 'remote') Y.applyUpdate(docA, u, 'remote');
    });

    const viewA = render(<NoteEditor noteId="note-sync-1" ydoc={docA} />);
    const viewB = render(<NoteEditor noteId="note-sync-1" ydoc={docB} />);

    // Both editors render existing Yjs content without injecting duplicate paragraphs
    await waitFor(() => {
      const parasA = viewA.container.querySelectorAll('.mote-prosemirror > p');
      const parasB = viewB.container.querySelectorAll('.mote-prosemirror > p');
      expect(parasA.length).toBe(1);
      expect(parasB.length).toBe(1);
      expect(parasA[0]?.textContent).toBe('第一段本地内容');
      expect(parasB[0]?.textContent).toBe('第一段本地内容');
    });

    // Remote peer appends a second paragraph -> reflects in both editors
    act(() => {
      docB.transact(() => {
        appendParagraph(docB.getXmlFragment('content'), '来自另一端的新段落');
      });
    });

    await waitFor(() => {
      expect(viewA.container.textContent).toContain('来自另一端的新段落');
      expect(viewA.container.querySelectorAll('.mote-prosemirror > p').length).toBe(2);
    });

    docA.destroy();
    docB.destroy();
  });

  it('guards CJK IME composition: pauses/resumes remoteUpdateQueue and blocks shortcuts while composing', async () => {
    const ydoc = new Y.Doc();
    ydoc.transact(() => {
      appendParagraph(ydoc.getXmlFragment('content'), '初始文本');
    });

    const remoteQueue = createMockRemoteQueue(ydoc);
    const onComposingChange = vi.fn();
    const onSubmitShortcut = vi.fn();
    const onEscape = vi.fn();

    const { container } = render(
      <NoteEditor
        noteId="note-ime-1"
        ydoc={ydoc}
        remoteUpdateQueue={remoteQueue}
        compact
        onComposingChange={onComposingChange}
        onSubmitShortcut={onSubmitShortcut}
        onEscape={onEscape}
      />,
    );

    const pm = container.querySelector<HTMLElement>('.mote-prosemirror');
    expect(pm).not.toBeNull();

    // Start Chinese IME composition
    act(() => {
      fireEvent.compositionStart(pm!);
    });

    expect(remoteQueue.pauseMock).toHaveBeenCalledTimes(1);
    expect(remoteQueue.isPaused()).toBe(true);
    expect(onComposingChange).toHaveBeenCalledWith(true);

    // Prepare a remote update from another device while user is composing
    const peerDoc = new Y.Doc();
    Y.applyUpdate(peerDoc, Y.encodeStateAsUpdate(ydoc));
    peerDoc.transact(() => {
      appendParagraph(peerDoc.getXmlFragment('content'), '远端并发写入');
    });
    const remoteUpdate = Y.encodeStateAsUpdate(peerDoc, Y.encodeStateVector(ydoc));

    act(() => {
      remoteQueue.enqueue(remoteUpdate);
    });

    // Remote update MUST remain buffered during IME composition (never interrupts candidate window)
    expect(remoteQueue.pendingCount()).toBe(1);
    expect(container.textContent).not.toContain('远端并发写入');

    // Shortcuts must NOT fire while composing
    act(() => {
      fireEvent.keyDown(pm!, { key: 'Enter', ctrlKey: true });
      fireEvent.keyDown(pm!, { key: 'Escape' });
    });
    expect(onSubmitShortcut).not.toHaveBeenCalled();
    expect(onEscape).not.toHaveBeenCalled();

    // End IME composition -> microtask flushes remoteQueue and resumes
    act(() => {
      fireEvent.compositionEnd(pm!);
    });

    await waitFor(() => {
      expect(remoteQueue.resumeMock).toHaveBeenCalledTimes(1);
      expect(remoteQueue.isPaused()).toBe(false);
      expect(remoteQueue.pendingCount()).toBe(0);
      expect(onComposingChange).toHaveBeenLastCalledWith(false);
      expect(container.textContent).toContain('远端并发写入');
    });

    // Wait for ProseMirror's internal ~50ms post-compositionend settle window
    await act(async () => {
      await new Promise((r) => setTimeout(r, 80));
    });

    // After composition settles, Escape & Mod+Enter work normally
    act(() => {
      fireEvent.keyDown(pm!, { key: 'Enter', ctrlKey: true });
      fireEvent.keyDown(pm!, { key: 'Escape' });
    });
    expect(onSubmitShortcut).toHaveBeenCalledTimes(1);
    expect(onEscape).toHaveBeenCalledTimes(1);

    peerDoc.destroy();
    ydoc.destroy();
  });

  it('renders Callout, TaskList, Table, CodeBlock, CAS moteImage (with Lightbox) and moteAttachment', async () => {
    const ydoc = new Y.Doc();
    ydoc.transact(() => {
      const frag = ydoc.getXmlFragment('content');

      appendElement(frag, 'heading', { level: 1 }, [createText('块渲染验收')]);

      // Callout
      const calloutBody = createXmlEl('paragraph', {}, [createText('这是一条重要提示')]);
      appendElement(frag, 'callout', { variant: 'tip', emoji: '💡' }, [calloutBody]);

      // TaskList
      const taskP1 = new Y.XmlElement('paragraph');
      taskP1.insert(0, [createText('完成本地优先架构')]);
      const taskItem1 = new Y.XmlElement('taskItem');
      taskItem1.setAttribute('checked', true as never);
      taskItem1.insert(0, [taskP1]);
      appendElement(frag, 'taskList', {}, [taskItem1]);

      // Table (2x2)
      const th1 = createXmlEl('tableHeader', {}, [createXmlEl('paragraph', {}, [createText('名称')])]);
      const th2 = createXmlEl('tableHeader', {}, [createXmlEl('paragraph', {}, [createText('状态')])]);
      const row1 = createXmlEl('tableRow', {}, [th1, th2]);

      const td1 = createXmlEl('tableCell', {}, [createXmlEl('paragraph', {}, [createText('Mote')])]);
      const td2 = createXmlEl('tableCell', {}, [createXmlEl('paragraph', {}, [createText('就绪')])]);
      const row2 = createXmlEl('tableRow', {}, [td1, td2]);
      appendElement(frag, 'table', {}, [row1, row2]);

      // CodeBlock
      appendElement(frag, 'codeBlock', { language: 'typescript' }, [
        createText('const answer = 42;'),
      ]);

      // CAS Image
      appendElement(frag, 'moteImage', {
        sha256: HASH_IMG_1,
        width: 480,
        height: 320,
        caption: '架构示意图',
      });

      // CAS Attachment
      appendElement(frag, 'moteAttachment', {
        sha256: HASH_ATTACH_1,
        filename: 'design-spec.pdf',
        sizeBytes: 20480,
        mimeType: 'application/pdf',
      });
    });

    const resolveBlobUrl = vi.fn(async (sha: string) => {
      if (sha === HASH_IMG_1) return 'blob:mote-preview-img-1';
      return null;
    });

    const { container } = render(
      <NoteEditor noteId="note-blocks-1" ydoc={ydoc} resolveBlobUrl={resolveBlobUrl} />,
    );

    // Callout rendered + interactive variant switch
    await waitFor(() => {
      const callout = container.querySelector('[data-type="callout"]');
      expect(callout).not.toBeNull();
      expect(callout?.getAttribute('data-variant')).toBe('tip');
      expect(callout?.textContent).toContain('这是一条重要提示');
    });

    const emojiBtn = screen.getByRole('button', { name: '切换提示块图标与底色' });
    fireEvent.click(emojiBtn);
    fireEvent.click(screen.getByRole('button', { name: '注意' }));
    await waitFor(() => {
      const callout = container.querySelector('[data-type="callout"]');
      expect(callout?.getAttribute('data-variant')).toBe('warn');
    });

    // TaskList rendered with checked checkbox
    const checkbox = container.querySelector<HTMLInputElement>(
      'ul[data-type="taskList"] input[type="checkbox"]',
    );
    expect(checkbox).not.toBeNull();
    expect(checkbox?.checked).toBe(true);

    // Table rendered
    expect(container.querySelector('table')).not.toBeNull();
    expect(container.querySelector('th')?.textContent).toBe('名称');
    expect(container.querySelector('td')?.textContent).toBe('Mote');

    // CodeBlock rendered with language selector & copy button
    const langSelect = screen.getByLabelText('选择代码语言') as HTMLSelectElement;
    expect(langSelect.value).toBe('typescript');
    expect(screen.getByRole('button', { name: '复制代码' })).toBeTruthy();

    // CAS Image resolves via resolveBlobUrl and opens Lightbox on click
    await waitFor(() => {
      const img = container.querySelector<HTMLImageElement>('img.mote-image-img');
      expect(img).not.toBeNull();
      expect(img?.getAttribute('src')).toBe('blob:mote-preview-img-1');
    });
    expect(resolveBlobUrl).toHaveBeenCalledWith(HASH_IMG_1, { thumb: 'w800' });

    const imgEl = container.querySelector<HTMLImageElement>('img.mote-image-img')!;
    fireEvent.click(imgEl);
    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: '架构示意图' })).toBeTruthy();
    });
    fireEvent.click(screen.getByRole('button', { name: '关闭预览' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '架构示意图' })).toBeNull();
    });

    // CAS Attachment card rendered
    expect(container.textContent).toContain('design-spec.pdf');
    expect(container.textContent).toContain('20.0 KB');

    ydoc.destroy();
  });

  it('extracts projection metadata (plain_text, excerpt, cover_blob_hash, blob_hashes) accurately', async () => {
    const ydoc = new Y.Doc();
    const projections: EditorProjectionUpdate[] = [];

    render(
      <NoteEditor
        noteId="note-proj-1"
        ydoc={ydoc}
        onProjectionUpdate={(p) => projections.push(p)}
      />,
    );

    act(() => {
      ydoc.transact(() => {
        const frag = ydoc.getXmlFragment('content');
        appendParagraph(frag, '项目周报摘要');
        appendElement(frag, 'moteAttachment', {
          sha256: HASH_ATTACH_1,
          filename: 'report.csv',
          sizeBytes: 512,
          mimeType: 'text/csv',
        });
        appendElement(frag, 'moteImage', {
          sha256: HASH_IMG_1,
          width: 800,
          height: 600,
          caption: '第一张图',
        });
        appendElement(frag, 'moteImage', {
          sha256: HASH_IMG_2,
          width: 640,
          height: 480,
          caption: '第二张图',
        });
      });
    });

    await waitFor(() => {
      expect(projections.length).toBeGreaterThan(0);
      const latest = projections[projections.length - 1]!;
      expect(latest.plain_text).toContain('项目周报摘要');
      expect(latest.plain_text).toContain('第一张图');
      expect(latest.excerpt).toContain('项目周报摘要');
      // cover_blob_hash MUST be the FIRST moteImage, NOT the earlier attachment
      expect(latest.cover_blob_hash).toBe(HASH_IMG_1);
      // blob_hashes MUST include both images and attachment deduplicated
      expect(latest.blob_hashes).toEqual([HASH_ATTACH_1, HASH_IMG_1, HASH_IMG_2]);
    });

    ydoc.destroy();
  });

  it('uploads pasted images into CAS without persisting blob: URLs into Yjs', async () => {
    const ydoc = new Y.Doc();
    const uploadedInfo: UploadedBlobInfo = {
      sha256: HASH_IMG_2,
      objectUrl: 'blob:local-instant-preview',
      mimeType: 'image/png',
      sizeBytes: 1234,
      width: 300,
      height: 200,
    };
    const onUploadBlob = vi.fn(async () => uploadedInfo);

    const { container } = render(
      <NoteEditor noteId="note-paste-1" ydoc={ydoc} onUploadBlob={onUploadBlob} />,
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
      expect(img).not.toBeNull();
      expect(img?.getAttribute('src')).toBe('blob:local-instant-preview');
    });

    // Verify Yjs XML fragment stores sha256 and NEVER stores blob: URL
    const xmlStr = ydoc.getXmlFragment('content').toString();
    expect(xmlStr).toContain(HASH_IMG_2);
    expect(xmlStr).not.toContain('blob:');

    ydoc.destroy();
  });

  it('hides DragHandle in compact mode and submits via Cmd/Ctrl+Enter', async () => {
    const ydoc = new Y.Doc();
    const onSubmitShortcut = vi.fn();

    const compactView = render(
      <NoteEditor
        noteId="note-compact-1"
        ydoc={ydoc}
        compact
        onSubmitShortcut={onSubmitShortcut}
      />,
    );

    expect(compactView.container.querySelector('.mote-drag-handle')).toBeNull();

    const pm = compactView.container.querySelector<HTMLElement>('.mote-prosemirror')!;
    act(() => {
      fireEvent.keyDown(pm, { key: 'Enter', ctrlKey: true });
    });
    expect(onSubmitShortcut).toHaveBeenCalledTimes(1);

    compactView.unmount();

    // Full mode mounts scoped DragHandle inside editor surface
    const fullView = render(<NoteEditor noteId="note-full-1" ydoc={ydoc} />);
    await waitFor(() => {
      expect(fullView.container.querySelector('.mote-editor-content .mote-drag-handle')).not.toBeNull();
    });

    ydoc.destroy();
  });

  it('matches bilingual & Pinyin initials in Slash menu and fires onSlashCommand for /f', () => {
    const onSlashCommand = vi.fn();
    const items = buildSlashMenuItems({
      getNoteId: () => 'note-slash-1',
      getOnSlashCommand: () => onSlashCommand,
      getOnPickFile: () => undefined,
    });

    expect(filterSlashMenuItems(items, 'bt')[0]?.id).toBe('heading1');
    expect(filterSlashMenuItems(items, 'dm')[0]?.id).toBe('codeBlock');
    expect(filterSlashMenuItems(items, 'db')[0]?.id).toBe('taskList');
    expect(filterSlashMenuItems(items, 'ts')[0]?.id).toBe('callout');
    expect(filterSlashMenuItems(items, 'bg')[0]?.id).toBe('table');
    expect(filterSlashMenuItems(items, 'tp')[0]?.id).toBe('image');

    const fMatches = filterSlashMenuItems(items, 'f');
    expect(fMatches.map((m) => m.id).slice(0, 2)).toEqual(['moveToFolder', 'moveToDatabase']);
  });

  it('serializes all blocks & inline styles via docToMarkdown and copies on Cmd+Shift+C', async () => {
    const markdown = docToMarkdown({
      type: 'doc',
      content: [
        {
          type: 'heading',
          attrs: { level: 2 },
          content: [{ type: 'text', text: 'Mote 概览' }],
        },
        {
          type: 'paragraph',
          content: [
            { type: 'text', text: '加粗', marks: [{ type: 'bold' }] },
            { type: 'text', text: ' ' },
            { type: 'text', text: '斜体', marks: [{ type: 'italic' }] },
            { type: 'text', text: ' ' },
            { type: 'text', text: '下划线', marks: [{ type: 'underline' }] },
            { type: 'text', text: ' ' },
            { type: 'text', text: '删除', marks: [{ type: 'strike' }] },
            { type: 'text', text: ' ' },
            { type: 'text', text: 'code()', marks: [{ type: 'code' }] },
            { type: 'text', text: ' ' },
            { type: 'text', text: '重点', marks: [{ type: 'highlight', attrs: { color: '#fef08a' } }] },
            { type: 'text', text: ' ' },
            { type: 'text', text: '官网', marks: [{ type: 'link', attrs: { href: 'https://mote.app' } }] },
          ],
        },
        {
          type: 'taskList',
          content: [
            {
              type: 'taskItem',
              attrs: { checked: true },
              content: [{ type: 'paragraph', content: [{ type: 'text', text: '已完成' }] }],
            },
            {
              type: 'taskItem',
              attrs: { checked: false },
              content: [{ type: 'paragraph', content: [{ type: 'text', text: '待处理' }] }],
            },
          ],
        },
        {
          type: 'callout',
          attrs: { variant: 'tip', emoji: '💡' },
          content: [{ type: 'paragraph', content: [{ type: 'text', text: '保持静谧专注' }] }],
        },
        {
          type: 'codeBlock',
          attrs: { language: 'go' },
          content: [{ type: 'text', text: 'fmt.Println("hi")' }],
        },
        {
          type: 'table',
          content: [
            {
              type: 'tableRow',
              content: [
                { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: '列A' }] }] },
                { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: '列B' }] }] },
              ],
            },
            {
              type: 'tableRow',
              content: [
                { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: '1' }] }] },
                { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'a|b' }] }] },
              ],
            },
          ],
        },
        { type: 'horizontalRule' },
        {
          type: 'moteImage',
          attrs: { sha256: HASH_IMG_1, width: 400, height: 300, caption: '封面图' },
        },
        {
          type: 'moteAttachment',
          attrs: { sha256: HASH_ATTACH_1, filename: 'notes.zip', sizeBytes: 1024, mimeType: 'application/zip' },
        },
      ],
    });

    expect(markdown).toContain('## Mote 概览');
    expect(markdown).toContain('**加粗** *斜体* <u>下划线</u> ~~删除~~ `code()` ==重点== [官网](https://mote.app)');
    expect(markdown).toContain('- [x] 已完成\n- [ ] 待处理');
    expect(markdown).toContain('> [!TIP] 💡\n> 保持静谧专注');
    expect(markdown).toContain('```go\nfmt.Println("hi")\n```');
    expect(markdown).toContain('| 列A | 列B |\n| --- | --- |\n| 1 | a\\|b |');
    expect(markdown).toContain('---');
    expect(markdown).toContain(`![封面图](assets/${HASH_IMG_1})`);
    expect(markdown).toContain(`[notes.zip](assets/${HASH_ATTACH_1})`);

    // Test Cmd+Shift+C shortcut inside live NoteEditor
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const ydoc = new Y.Doc();
    ydoc.transact(() => {
      appendParagraph(ydoc.getXmlFragment('content'), '一键复制测试');
    });

    const { container } = render(<NoteEditor noteId="note-copy-1" ydoc={ydoc} />);
    const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;

    await waitFor(() => {
      expect(pm.textContent).toContain('一键复制测试');
    });

    act(() => {
      fireEvent.keyDown(pm, { key: 'c', ctrlKey: true, shiftKey: true });
    });

    expect(writeText).toHaveBeenCalledWith('一键复制测试');
    await waitFor(() => {
      expect(screen.getByRole('status').textContent).toContain('已复制 Markdown');
    });

    ydoc.destroy();
  });

  it('shows MobileQuickBar above soft keyboard on narrow/touch viewports when focused', async () => {
    const origMatchMedia = window.matchMedia;
    const origVisualViewport = window.visualViewport;
    const vvListeners = new Map<string, Set<EventListener>>();
    const mockVv = {
      height: 500,
      offsetTop: 0,
      addEventListener: (ev: string, fn: EventListener) => {
        const set = vvListeners.get(ev) ?? new Set();
        set.add(fn);
        vvListeners.set(ev, set);
      },
      removeEventListener: (ev: string, fn: EventListener) => {
        vvListeners.get(ev)?.delete(fn);
      },
    };

    Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 });
    Object.defineProperty(window, 'visualViewport', { configurable: true, value: mockVv });
    Object.defineProperty(window, 'matchMedia', {
      configurable: true,
      value: vi.fn().mockReturnValue({ matches: true }),
    });

    const ydoc = new Y.Doc();
    const onSlashCommand = vi.fn();

    try {
      const { container } = render(
        <NoteEditor
          noteId="note-mobile-1"
          ydoc={ydoc}
          onSlashCommand={onSlashCommand}
        />,
      );

      // Hidden before focus
      expect(screen.queryByRole('toolbar', { name: '移动端快捷编辑栏' })).toBeNull();

      const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;
      act(() => {
        fireEvent.focus(pm);
      });

      const bar = await screen.findByRole('toolbar', { name: '移动端快捷编辑栏' });
      expect(bar.style.bottom).toBe('300px');

      // Clicking tag button dispatches onSlashCommand({ command: 'tag', noteId })
      fireEvent.click(screen.getByRole('button', { name: '标签' }));
      expect(onSlashCommand).toHaveBeenCalledWith({ command: 'tag', noteId: 'note-mobile-1' });
    } finally {
      Object.defineProperty(window, 'matchMedia', { configurable: true, value: origMatchMedia });
      Object.defineProperty(window, 'visualViewport', {
        configurable: true,
        value: origVisualViewport,
      });
      ydoc.destroy();
    }
  });

  it('does not steal focus on autoFocus when another input is already focused', async () => {
    const ydoc1 = new Y.Doc();
    const ydoc2 = new Y.Doc();
    const onExternalBlur = vi.fn();

    try {
      // Mount an external input (e.g. sidebar folder-name input) and focus it
      const externalHost = render(
        <input aria-label="新建目录名" onBlur={onExternalBlur} />,
      );
      const externalInput = externalHost.getByLabelText('新建目录名');
      externalInput.focus();
      expect(document.activeElement).toBe(externalInput);

      // Mount <NoteEditor autoFocus /> while externalInput holds focus
      render(<NoteEditor noteId="note-autofocus-guard" ydoc={ydoc1} compact autoFocus />);

      // Wait past requestAnimationFrame ticks
      await act(async () => {
        await new Promise((r) => setTimeout(r, 40));
      });

      expect(document.activeElement).toBe(externalInput);
      expect(onExternalBlur).not.toHaveBeenCalled();

      // When no external input is focused (activeElement is document.body), autoFocus DOES focus editor
      externalInput.blur();
      expect(document.activeElement).toBe(document.body);

      const { container } = render(
        <NoteEditor noteId="note-autofocus-ok" ydoc={ydoc2} compact autoFocus />,
      );
      const pm = container.querySelector<HTMLElement>('.mote-prosemirror')!;

      await waitFor(() => {
        expect(document.activeElement).toBe(pm);
      });
    } finally {
      ydoc1.destroy();
      ydoc2.destroy();
    }
  });

  it('normalizes common short code block language aliases (ts, js, py, sh, yml, md, rs, c++, cs)', async () => {
    expect(normalizeCodeLanguage('ts')).toBe('typescript');
    expect(normalizeCodeLanguage('TS')).toBe('typescript');
    expect(normalizeCodeLanguage('js')).toBe('javascript');
    expect(normalizeCodeLanguage('py')).toBe('python');
    expect(normalizeCodeLanguage('sh')).toBe('bash');
    expect(normalizeCodeLanguage('shell')).toBe('bash');
    expect(normalizeCodeLanguage('zsh')).toBe('bash');
    expect(normalizeCodeLanguage('yml')).toBe('yaml');
    expect(normalizeCodeLanguage('md')).toBe('markdown');
    expect(normalizeCodeLanguage('rs')).toBe('rust');
    expect(normalizeCodeLanguage('c++')).toBe('cpp');
    expect(normalizeCodeLanguage('cs')).toBe('csharp');
    expect(normalizeCodeLanguage('')).toBe('plaintext');

    const ydoc = new Y.Doc();
    try {
      ydoc.transact(() => {
        appendElement(ydoc.getXmlFragment('content'), 'codeBlock', { language: 'ts' }, [
          createText('const x: number = 1;'),
        ]);
      });

      render(<NoteEditor noteId="note-code-alias" ydoc={ydoc} />);
      const select = (await screen.findByLabelText('选择代码语言')) as HTMLSelectElement;
      expect(select.value).toBe('typescript');
    } finally {
      ydoc.destroy();
    }
  });
});

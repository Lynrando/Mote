import fs from 'node:fs';
import path from 'node:path';
import React from 'react';
import { act, cleanup, fireEvent, render } from '@testing-library/react';
import { EditorContent, useEditor, type Editor } from '@tiptap/react';
import { TextSelection } from '@tiptap/pm/state';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { buildMoteEditorExtensions, handleRichEditorPaste } from '../editorCore';
import {
  applyBlockTurnInto,
  BlockHandleMenu,
  buildToggleConversionPlan,
  TURN_INTO_OPTIONS,
} from '../BlockHandleMenu';
import { buildSlashCommands } from '../SlashMenu';
import type { MoteApiClient } from '../../api/client';

if (typeof Range !== 'undefined' && !Range.prototype.getClientRects) {
  Range.prototype.getClientRects = () => ({ length: 0, item: () => null, [Symbol.iterator]: function* () {} } as unknown as DOMRectList);
  Range.prototype.getBoundingClientRect = () => new DOMRect(0, 0, 0, 0);
}

vi.mock('../../state/useWorkspace', () => ({
  useOptionalWorkspace: () => null,
  useWorkspace: () => ({
    pushToast: vi.fn(),
  }),
}));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function TestEditor({
  content,
  onReady,
}: {
  content: Record<string, unknown>;
  onReady?: (editor: Editor) => void;
}) {
  const editor = useEditor({
    extensions: buildMoteEditorExtensions(),
    content,
  });
  React.useEffect(() => {
    if (editor && onReady) onReady(editor);
  }, [editor, onReady]);
  return (
    <div className="mote-prose">
      <EditorContent editor={editor} />
    </div>
  );
}

describe('Toggle collapse interaction and Go/MCP schema compatibility', () => {
  it('collapses and expands toggleBlock, Go-style toggleBlock, and toggleHeading on SVG click and relocates hidden selection', async () => {
    let editorRef: Editor | null = null;
    const { container } = render(
      <TestEditor
        onReady={(ed) => {
          editorRef = ed;
        }}
        content={{
          type: 'doc',
          content: [
            {
              type: 'toggleBlock',
              attrs: { open: true },
              content: [
                { type: 'toggleBlockSummary', content: [{ type: 'text', text: 'UI Toggle' }] },
                { type: 'toggleBlockContent', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hidden body 1' }] }] },
              ],
            },
            {
              type: 'toggleBlock',
              attrs: { open: true },
              content: [
                { type: 'toggleHeadingSummary', content: [{ type: 'text', text: 'Go/MCP Toggle' }] },
                { type: 'toggleHeadingContent', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hidden body 2' }] }] },
              ],
            },
            {
              type: 'toggleHeading',
              attrs: { level: 3, open: true },
              content: [
                { type: 'toggleHeadingSummary', content: [{ type: 'text', text: 'Heading Toggle' }] },
                { type: 'toggleHeadingContent', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hidden body 3' }] }] },
              ],
            },
          ],
        }}
      />,
    );

    await act(async () => {
      await Promise.resolve();
    });
    const wrappers = Array.from(container.querySelectorAll<HTMLElement>('[data-toggle-open]'));
    expect(wrappers).toHaveLength(3);
    for (const w of wrappers) {
      expect(w.getAttribute('data-toggle-open')).toBe('true');
    }

    // Place selection inside the first toggle's hidden body content
    const editor = editorRef!;
    const firstNode = editor.state.doc.child(0);
    const bodyTextPos = 1 + firstNode.child(0).nodeSize + 2;
    act(() => {
      editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, bodyTextPos)));
    });

    // Click the SVG icon inside every toggle button
    for (let i = 0; i < wrappers.length; i++) {
      const btn = wrappers[i].querySelector<HTMLButtonElement>('[data-toggle-trigger="true"]')!;
      const svg = btn.querySelector('svg')!;
      expect(svg.className.baseVal || svg.getAttribute('class') || '').toContain('pointer-events-none');
      await act(async () => {
        fireEvent.mouseDown(svg);
        fireEvent.click(svg);
        await Promise.resolve();
      });
      expect(editor.state.doc.child(i).attrs.open).toBe(false);
      expect(wrappers[i].getAttribute('data-toggle-open')).toBe('false');
      expect(btn.getAttribute('aria-expanded')).toBe('false');
    }

    // Selection must have moved out of collapsed body into summary
    const selFrom = editor.state.selection.from;
    const contentStart = 1 + firstNode.child(0).nodeSize;
    expect(selFrom).toBeLessThan(contentStart);

    // Clicking again re-expands
    const firstBtn = wrappers[0].querySelector<HTMLButtonElement>('[data-toggle-trigger="true"]')!;
    await act(async () => {
      fireEvent.click(firstBtn.querySelector('svg')!);
      await Promise.resolve();
    });
    expect(editor.state.doc.child(0).attrs.open).toBe(true);
    expect(wrappers[0].getAttribute('data-toggle-open')).toBe('true');
    expect(firstBtn.getAttribute('aria-expanded')).toBe('true');
  });
});

describe('buildToggleConversionPlan', () => {
  it('absorbs sibling body blocks under a heading up to the next same/higher-level heading', async () => {
    let editorRef: Editor | null = null;
    render(
      <TestEditor
        onReady={(ed) => {
          editorRef = ed;
        }}
        content={{
          type: 'doc',
          content: [
            { type: 'heading', attrs: { level: 3 }, content: [{ type: 'text', text: '思想延伸', marks: [{ type: 'bold' }] }] },
            {
              type: 'bulletList',
              content: [{ type: 'listItem', content: [{ type: 'paragraph', content: [{ type: 'text', text: '历史同源' }] }] }],
            },
            { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: '下一章' }] },
            { type: 'paragraph', content: [{ type: 'text', text: '下一章正文' }] },
          ],
        }}
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });

    const plan = buildToggleConversionPlan(editorRef!.state.doc, 0);
    expect(plan).not.toBeNull();
    expect(plan!.node.type).toBe('toggleBlock');
    const summary = plan!.node.content![0];
    const body = plan!.node.content![1];
    expect(summary.type).toBe('toggleBlockSummary');
    expect(summary.content?.[0]?.marks?.[0]?.type).toBe('bold');
    expect(body.type).toBe('toggleBlockContent');
    expect(body.content).toHaveLength(1);
    expect(body.content![0].type).toBe('bulletList');

    // Verify applying plan atomically leaves H2 and its body untouched outside
    await act(async () => {
      const newNode = editorRef!.schema.nodeFromJSON(plan!.node);
      editorRef!.view.dispatch(editorRef!.state.tr.replaceWith(plan!.from, plan!.to, newNode));
      await Promise.resolve();
    });
    expect(editorRef!.state.doc.childCount).toBe(3);
    expect(editorRef!.state.doc.child(0).type.name).toBe('toggleBlock');
    expect(editorRef!.state.doc.child(1).type.name).toBe('heading');
    expect(editorRef!.state.doc.child(1).textContent).toBe('下一章');
    expect(editorRef!.state.doc.child(2).type.name).toBe('paragraph');
    expect(editorRef!.state.doc.child(2).textContent).toBe('下一章正文');
  });
});

describe('BlockHandleMenu submenu DOM isolation and mote.css guards', () => {
  it('renders Turn into submenu as a sibling outside the main .mote-glass-popover', async () => {
    const scrollRef = React.createRef<HTMLDivElement>();
    let editorRef: Editor | null = null;

    const { container } = render(
      <div ref={scrollRef} className="relative h-64 w-full">
        <TestEditor
          onReady={(ed) => {
            editorRef = ed;
          }}
          content={{
            type: 'doc',
            content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hello block' }] }],
          }}
        />
        {editorRef && (
          <BlockHandleMenu
            editor={editorRef}
            noteId="n1"
            scrollContainerRef={scrollRef}
            onCommentBlock={vi.fn()}
          />
        )}
      </div>,
    );
    await act(async () => {
      await Promise.resolve();
    });

    // Re-render once editorRef is populated
    expect(editorRef).not.toBeNull();
    const { container: c2 } = render(
      <div ref={scrollRef} className="relative h-64 w-full">
        <div className="ProseMirror">
          <p>Hello block</p>
        </div>
        <BlockHandleMenu
          editor={editorRef}
          noteId="n1"
          scrollContainerRef={scrollRef}
          onCommentBlock={vi.fn()}
        />
      </div>,
    );
    void container;

    const scroller = c2.firstElementChild as HTMLElement;
    const pm = scroller.querySelector('.ProseMirror') as HTMLElement;
    const p = pm.querySelector('p') as HTMLElement;
    vi.spyOn(pm, 'getBoundingClientRect').mockReturnValue({
      x: 40,
      y: 20,
      top: 20,
      left: 40,
      right: 600,
      bottom: 100,
      width: 560,
      height: 80,
      toJSON: () => ({}),
    } as DOMRect);
    vi.spyOn(scroller, 'getBoundingClientRect').mockReturnValue({
      x: 0,
      y: 0,
      top: 0,
      left: 0,
      right: 800,
      bottom: 400,
      width: 800,
      height: 400,
      toJSON: () => ({}),
    } as DOMRect);
    vi.spyOn(p, 'getBoundingClientRect').mockReturnValue({
      x: 40,
      y: 20,
      top: 20,
      left: 40,
      right: 600,
      bottom: 48,
      width: 560,
      height: 28,
      toJSON: () => ({}),
    } as DOMRect);

    fireEvent.mouseMove(scroller, { clientX: 60, clientY: 30 });
    const grip = c2.querySelector<HTMLButtonElement>('button[title*="Drag to reorder"]')!;
    fireEvent.mouseDown(grip, { button: 0, clientY: 30 });
    fireEvent.mouseUp(window);

    const turnIntoBtn = Array.from(c2.querySelectorAll<HTMLButtonElement>('button')).find((b) =>
      b.textContent?.includes('Turn into'),
    )!;
    fireEvent.click(turnIntoBtn);

    const submenu = c2.querySelector<HTMLElement>('[data-mote-turn-into-submenu="true"]')!;
    expect(submenu).not.toBeNull();
    const mainMenuPanel = turnIntoBtn.closest('.mote-glass-popover')!;
    expect(mainMenuPanel.contains(submenu)).toBe(false);
    expect(submenu.parentElement).toBe(mainMenuPanel.parentElement);
    expect(submenu.parentElement!.className).not.toContain('mote-glass-popover');
  });

  it('keeps nested glass opaque fallback and unscoped toggle collapse rules in mote.css', () => {
    const css = fs.readFileSync(path.resolve(__dirname, '../../styles/mote.css'), 'utf8');
    expect(css).toContain('.mote-glass-sidebar, .mote-glass-sidebar-floating, .mote-chrome) .mote-glass-popover');
    expect(css).toContain('background: var(--mote-surface-solid);');
    expect(css).toContain('[data-toggle-open="false"] [data-toggle-content]');
    expect(css).toContain('[data-toggle-open="false"] [data-toggle-block-content]');
    expect(css).toContain('[data-toggle-summary]:empty::before');
  });
});

describe('P0 Editor Trio — native transactions, keyboard flow, table Tab, paste-link & unified Turn into', () => {
  function pressEditorKey(editor: Editor, key: string, extra: Partial<KeyboardEventInit> = {}) {
    fireEvent.keyDown(editor.view.dom, { key, bubbles: true, cancelable: true, ...extra });
  }

  it('preserves native ProseMirror undo history for Move down, Duplicate, Delete and inserts "/" on + click', async () => {
    const scrollRef = React.createRef<HTMLDivElement>();
    let editorRef: Editor | null = null;

    function Harness() {
      const editor = useEditor({
        extensions: buildMoteEditorExtensions(),
        content: {
          type: 'doc',
          content: [
            { type: 'paragraph', content: [{ type: 'text', text: 'First block' }] },
            { type: 'paragraph', content: [{ type: 'text', text: 'Second block' }] },
          ],
        },
      });
      React.useEffect(() => {
        editorRef = editor;
      }, [editor]);
      return (
        <div ref={scrollRef} className="relative h-64 w-full">
          <div className="mote-prose">
            <EditorContent editor={editor} />
          </div>
          <BlockHandleMenu
            editor={editor}
            noteId="n-p0"
            scrollContainerRef={scrollRef}
            onCommentBlock={vi.fn()}
          />
        </div>
      );
    }

    const { container } = render(<Harness />);
    await act(async () => {
      await Promise.resolve();
    });
    const editor = editorRef!;
    const scroller = scrollRef.current!;
    const pm = scroller.querySelector<HTMLElement>('.ProseMirror')!;
    const mockLayout = () => {
      vi.spyOn(scroller, 'getBoundingClientRect').mockReturnValue({
        x: 0,
        y: 0,
        top: 0,
        left: 0,
        right: 800,
        bottom: 400,
        width: 800,
        height: 400,
        toJSON: () => ({}),
      } as DOMRect);
      vi.spyOn(pm, 'getBoundingClientRect').mockReturnValue({
        x: 40,
        y: 20,
        top: 20,
        left: 40,
        right: 600,
        bottom: 200,
        width: 560,
        height: 180,
        toJSON: () => ({}),
      } as DOMRect);
      Array.from(pm.children).forEach((child, i) => {
        vi.spyOn(child as HTMLElement, 'getBoundingClientRect').mockReturnValue({
          x: 40,
          y: 20 + i * 32,
          top: 20 + i * 32,
          left: 40,
          right: 600,
          bottom: 48 + i * 32,
          width: 560,
          height: 28,
          toJSON: () => ({}),
        } as DOMRect);
      });
    };

    const openFirstBlockMenu = () => {
      mockLayout();
      fireEvent.mouseMove(scroller, { clientX: 60, clientY: 30 });
      const grip = container.querySelector<HTMLButtonElement>('button[title*="Drag to reorder"]')!;
      fireEvent.mouseDown(grip, { button: 0, clientY: 30 });
      fireEvent.mouseUp(window);
    };

    // 1. Move down -> native undo restores order
    openFirstBlockMenu();
    const moveDownBtn = Array.from(container.querySelectorAll<HTMLButtonElement>('button')).find((b) =>
      b.textContent?.includes('Move down'),
    )!;
    await act(async () => {
      fireEvent.click(moveDownBtn);
      await Promise.resolve();
    });
    expect(editor.state.doc.child(0).textContent).toBe('Second block');
    expect(editor.state.doc.child(1).textContent).toBe('First block');
    await act(async () => {
      expect(editor.commands.undo()).toBe(true);
      await Promise.resolve();
    });
    expect(editor.state.doc.child(0).textContent).toBe('First block');
    expect(editor.state.doc.child(1).textContent).toBe('Second block');

    // 2. Duplicate -> native undo removes duplicate
    openFirstBlockMenu();
    const dupBtn = Array.from(container.querySelectorAll<HTMLButtonElement>('button')).find((b) =>
      b.textContent?.includes('Duplicate'),
    )!;
    await act(async () => {
      fireEvent.click(dupBtn);
      await Promise.resolve();
    });
    expect(editor.state.doc.childCount).toBe(3);
    expect(editor.state.doc.child(1).textContent).toBe('First block');
    await act(async () => {
      expect(editor.commands.undo()).toBe(true);
      await Promise.resolve();
    });
    expect(editor.state.doc.childCount).toBe(2);

    // 3. Delete -> native undo restores deleted block
    openFirstBlockMenu();
    const delBtn = Array.from(container.querySelectorAll<HTMLButtonElement>('button')).find((b) =>
      b.textContent?.includes('Delete'),
    )!;
    await act(async () => {
      fireEvent.click(delBtn);
      await Promise.resolve();
    });
    expect(editor.state.doc.childCount).toBe(1);
    expect(editor.state.doc.child(0).textContent).toBe('Second block');
    await act(async () => {
      expect(editor.commands.undo()).toBe(true);
      await Promise.resolve();
    });
    expect(editor.state.doc.childCount).toBe(2);
    expect(editor.state.doc.child(0).textContent).toBe('First block');

    // 4. "+" button inserts paragraph with "/" below (and Alt-click inserts above)
    mockLayout();
    fireEvent.mouseMove(scroller, { clientX: 60, clientY: 30 });
    const plusBtn = container.querySelector<HTMLButtonElement>('button[title*="Insert block below"]')!;
    await act(async () => {
      fireEvent.click(plusBtn);
      await Promise.resolve();
    });
    expect(editor.state.doc.childCount).toBe(3);
    expect(editor.state.doc.child(1).textContent).toBe('/');
    expect(editor.state.selection.$from.parent.textContent).toBe('/');
    expect(editor.state.selection.$from.parentOffset).toBe(1);

    mockLayout();
    fireEvent.mouseMove(scroller, { clientX: 60, clientY: 30 });
    const plusBtnAbove = container.querySelector<HTMLButtonElement>('button[title*="Insert block below"]')!;
    await act(async () => {
      fireEvent.click(plusBtnAbove, { altKey: true });
      await Promise.resolve();
    });
    expect(editor.state.doc.child(0).textContent).toBe('/');
  });

  it('inserts empty toggle summaries via SlashMenu and focuses the summary immediately', async () => {
    let editorRef: Editor | null = null;
    render(
      <TestEditor
        onReady={(ed) => {
          editorRef = ed;
        }}
        content={{ type: 'doc', content: [{ type: 'paragraph' }] }}
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });
    const editor = editorRef!;
    const cmds = buildSlashCommands({});
    const toggleCmd = cmds.find((c) => c.id === 'toggle')!;
    const th2Cmd = cmds.find((c) => c.id === 'th2')!;

    await act(async () => {
      toggleCmd.run(editor);
      await Promise.resolve();
    });
    expect(editor.state.doc.textContent).not.toContain('Toggle title');
    expect(editor.state.selection.$from.parent.type.name).toBe('toggleBlockSummary');
    expect(editor.state.selection.$from.parent.textContent).toBe('');

    await act(async () => {
      editor.commands.setContent({ type: 'doc', content: [{ type: 'paragraph' }] });
      th2Cmd.run(editor);
      await Promise.resolve();
    });
    expect(editor.state.doc.textContent).not.toContain('Subsection');
    expect(editor.state.selection.$from.parent.type.name).toBe('toggleHeadingSummary');
    expect(editor.state.selection.$from.parent.textContent).toBe('');
  });

  it('handles Toggle Enter split/open, double-Enter body escape, and Backspace unwrap', async () => {
    let editorRef: Editor | null = null;
    render(
      <TestEditor
        onReady={(ed) => {
          editorRef = ed;
        }}
        content={{
          type: 'doc',
          content: [
            {
              type: 'toggleHeading',
              attrs: { level: 2, open: false },
              content: [
                { type: 'toggleHeadingSummary', content: [{ type: 'text', text: 'TitleTail' }] },
                { type: 'toggleHeadingContent', content: [{ type: 'paragraph' }] },
              ],
            },
          ],
        }}
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });
    const editor = editorRef!;

    // Place caret between "Title" and "Tail" inside collapsed summary -> Enter opens & moves "Tail" into body
    act(() => {
      editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, 2 + 5)));
    });
    await act(async () => {
      pressEditorKey(editor, 'Enter');
      await Promise.resolve();
    });
    const toggleAfterEnter = editor.state.doc.child(0);
    expect(toggleAfterEnter.attrs.open).toBe(true);
    expect(toggleAfterEnter.child(0).textContent).toBe('Title');
    expect(toggleAfterEnter.child(1).childCount).toBe(1);
    expect(toggleAfterEnter.child(1).child(0).textContent).toBe('Tail');
    expect(editor.state.selection.$from.parent.textContent).toBe('Tail');

    // Add a trailing empty paragraph inside toggle content, then press Enter to escape after toggle
    act(() => {
      const contentNode = editor.state.doc.child(0).child(1);
      const endOfBody = 1 + editor.state.doc.child(0).child(0).nodeSize + contentNode.nodeSize - 1;
      const tr = editor.state.tr.insert(endOfBody, editor.schema.nodes.paragraph.create());
      tr.setSelection(TextSelection.create(tr.doc, endOfBody + 1));
      editor.view.dispatch(tr);
    });
    await act(async () => {
      pressEditorKey(editor, 'Enter');
      await Promise.resolve();
    });
    expect(editor.state.doc.childCount).toBe(2);
    expect(editor.state.doc.child(0).type.name).toBe('toggleHeading');
    expect(editor.state.doc.child(0).child(1).childCount).toBe(1);
    expect(editor.state.doc.child(1).type.name).toBe('paragraph');
    expect(editor.state.selection.$from.depth).toBe(1);

    // Backspace at offset 0 of toggleHeading summary unwraps into H2 + body paragraph
    act(() => {
      editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, 2)));
    });
    await act(async () => {
      pressEditorKey(editor, 'Backspace');
      await Promise.resolve();
    });
    expect(editor.state.doc.child(0).type.name).toBe('heading');
    expect(editor.state.doc.child(0).attrs.level).toBe(2);
    expect(editor.state.doc.child(0).textContent).toBe('Title');
    expect(editor.state.doc.child(1).type.name).toBe('paragraph');
    expect(editor.state.doc.child(1).textContent).toBe('Tail');
  });

  it('handles Callout double-Enter escape and Backspace unwrap', async () => {
    let editorRef: Editor | null = null;
    render(
      <TestEditor
        onReady={(ed) => {
          editorRef = ed;
        }}
        content={{
          type: 'doc',
          content: [
            {
              type: 'callout',
              attrs: { variant: 'info', emoji: '💡' },
              content: [
                { type: 'paragraph', content: [{ type: 'text', text: 'Note inside callout' }] },
                { type: 'paragraph' },
              ],
            },
          ],
        }}
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });
    const editor = editorRef!;

    // Caret in trailing empty paragraph inside callout -> Enter escapes to sibling paragraph
    const firstParaSize = editor.state.doc.child(0).child(0).nodeSize;
    act(() => {
      editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, 1 + firstParaSize + 1)));
    });
    await act(async () => {
      pressEditorKey(editor, 'Enter');
      await Promise.resolve();
    });
    expect(editor.state.doc.childCount).toBe(2);
    expect(editor.state.doc.child(0).type.name).toBe('callout');
    expect(editor.state.doc.child(0).childCount).toBe(1);
    expect(editor.state.doc.child(1).type.name).toBe('paragraph');

    // Backspace at offset 0 of callout's first paragraph unwraps callout
    act(() => {
      editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, 2)));
    });
    await act(async () => {
      pressEditorKey(editor, 'Backspace');
      await Promise.resolve();
    });
    expect(editor.state.doc.child(0).type.name).toBe('paragraph');
    expect(editor.state.doc.child(0).textContent).toBe('Note inside callout');
  });

  it('auto-adds a table row on Tab in the last cell and navigates backward on Shift-Tab', async () => {
    let editorRef: Editor | null = null;
    render(
      <TestEditor
        onReady={(ed) => {
          editorRef = ed;
        }}
        content={{
          type: 'doc',
          content: [
            {
              type: 'table',
              content: [
                {
                  type: 'tableRow',
                  content: [
                    { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'A' }] }] },
                    { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'B' }] }] },
                  ],
                },
                {
                  type: 'tableRow',
                  content: [
                    { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: '1' }] }] },
                    { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: '2' }] }] },
                  ],
                },
              ],
            },
          ],
        }}
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });
    const editor = editorRef!;

    // Locate the "2" cell (bottom-right)
    let lastCellPos = -1;
    editor.state.doc.descendants((node, pos) => {
      if (node.isText && node.text === '2') lastCellPos = pos;
    });
    expect(lastCellPos).toBeGreaterThan(0);

    act(() => {
      editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, lastCellPos + 1)));
    });
    expect(editor.state.doc.child(0).childCount).toBe(2);

    await act(async () => {
      pressEditorKey(editor, 'Tab');
      await Promise.resolve();
    });
    expect(editor.state.doc.child(0).childCount).toBe(3);
    // Caret moved into first cell of new row (empty)
    expect(editor.state.selection.$from.parent.textContent).toBe('');

    // Shift-Tab moves back to "2"
    await act(async () => {
      pressEditorKey(editor, 'Tab', { shiftKey: true });
      await Promise.resolve();
    });
    expect(editor.state.selection.$from.parent.textContent).toBe('2');
  });

  it('converts selected text into a hyperlink on paste of a single URL and unifies Turn into options', async () => {
    let editorRef: Editor | null = null;
    render(
      <TestEditor
        onReady={(ed) => {
          editorRef = ed;
        }}
        content={{
          type: 'doc',
          content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Read the spec here' }] }],
        }}
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });
    const editor = editorRef!;

    // Select "spec" (positions 10..14 inside doc: <p> is 0..1, "Read the " is 9 chars -> 10..14)
    act(() => {
      editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, 10, 14)));
    });

    const preventDefault = vi.fn();
    const fakeEvent = {
      preventDefault,
      clipboardData: {
        files: [],
        getData: (type: string) => (type === 'text/plain' ? 'https://example.com/spec' : ''),
      },
    } as unknown as ClipboardEvent;

    const handled = await act(async () =>
      handleRichEditorPaste({
        editor,
        event: fakeEvent,
        api: {} as MoteApiClient,
        autoLocalizeImages: false,
      }),
    );

    expect(handled).toBe(true);
    expect(preventDefault).toHaveBeenCalledTimes(1);
    expect(editor.state.doc.textContent).toBe('Read the spec here');
    expect(editor.getHTML()).toContain('href="https://example.com/spec"');

    // Unified TURN_INTO_OPTIONS + applyBlockTurnInto without explicit blockIndex (BubbleFormattingToolbar path)
    expect(TURN_INTO_OPTIONS.some(([k]) => k === 'toggle')).toBe(true);
    expect(TURN_INTO_OPTIONS.some(([k]) => k === 'callout')).toBe(true);
    await act(async () => {
      applyBlockTurnInto(editor, 'callout');
      await Promise.resolve();
    });
    expect(editor.state.doc.child(0).type.name).toBe('callout');
    expect(editor.state.doc.child(0).textContent).toBe('Read the spec here');
  });

  it('converts only the active inner paragraph when Turn into -> Callout/Toggle runs inside a ColumnList', async () => {
    let editorRef: Editor | null = null;
    render(
      <TestEditor
        onReady={(ed) => {
          editorRef = ed;
        }}
        content={{
          type: 'doc',
          content: [
            {
              type: 'columnList',
              attrs: { columns: 2 },
              content: [
                {
                  type: 'column',
                  content: [
                    { type: 'paragraph', content: [{ type: 'text', text: 'Left first' }] },
                    { type: 'paragraph', content: [{ type: 'text', text: 'Left second' }] },
                  ],
                },
                {
                  type: 'column',
                  content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Right prose' }] }],
                },
              ],
            },
          ],
        }}
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });
    const editor = editorRef!;

    // Select inside "Left first" inside column 0
    let targetPos = -1;
    editor.state.doc.descendants((node, pos) => {
      if (node.isText && node.text === 'Left first') targetPos = pos;
    });
    expect(targetPos).toBeGreaterThan(0);

    act(() => {
      editor.view.dispatch(
        editor.state.tr.setSelection(TextSelection.create(editor.state.doc, targetPos, targetPos + 4)),
      );
    });

    await act(async () => {
      applyBlockTurnInto(editor, 'callout');
      await Promise.resolve();
    });

    // Outer columnList and both columns must remain intact; only the inner paragraph becomes a callout
    expect(editor.state.doc.child(0).type.name).toBe('columnList');
    const col0 = editor.state.doc.child(0).child(0);
    const col1 = editor.state.doc.child(0).child(1);
    expect(col0.childCount).toBe(2);
    expect(col0.child(0).type.name).toBe('callout');
    expect(col0.child(0).textContent).toBe('Left first');
    expect(col0.child(1).type.name).toBe('paragraph');
    expect(col0.child(1).textContent).toBe('Left second');
    expect(col1.textContent).toBe('Right prose');
  });
});

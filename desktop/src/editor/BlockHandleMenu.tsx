import React, { useEffect, useRef, useState } from 'react';
import type { Editor, JSONContent } from '@tiptap/react';
import type { Node as ProseMirrorNode } from '@tiptap/pm/model';
import { TextSelection } from '@tiptap/pm/state';
import {
  ArrowDown,
  ArrowUp,
  Copy,
  GripVertical,
  Link2,
  MessageSquare,
  Plus,
  RefreshCw,
  Trash2,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';

interface HoveredBlock {
  index: number;
  pos: number;
  nodeSize: number;
  top: number;
  left: number;
  blockId: string;
}

export interface ToggleConversionPlan {
  from: number;
  to: number;
  node: JSONContent;
}

export function buildToggleConversionPlan(doc: ProseMirrorNode, blockIndex: number): ToggleConversionPlan | null {
  if (blockIndex < 0 || blockIndex >= doc.childCount) return null;
  let from = 0;
  for (let i = 0; i < blockIndex; i++) {
    from += doc.child(i).nodeSize;
  }
  const node = doc.child(blockIndex);
  if (node.type.name === 'toggleBlock') {
    return null;
  }
  if (node.type.name === 'toggleHeading') {
    const sumContent = node.childCount >= 1 ? (node.child(0).toJSON().content as JSONContent[] | undefined) : undefined;
    const bodyContent = node.childCount >= 2 ? (node.child(1).toJSON().content as JSONContent[] | undefined) : undefined;
    return {
      from,
      to: from + node.nodeSize,
      node: {
        type: 'toggleBlock',
        attrs: { open: node.attrs?.open !== false },
        content: [
          {
            type: 'toggleBlockSummary',
            content: sumContent && sumContent.length > 0 ? sumContent : [{ type: 'text', text: 'Toggle' }],
          },
          {
            type: 'toggleBlockContent',
            content: bodyContent && bodyContent.length > 0 ? bodyContent : [{ type: 'paragraph' }],
          },
        ],
      },
    };
  }
  if (node.type.name === 'heading') {
    const rawContent = node.toJSON().content as JSONContent[] | undefined;
    const summaryContent =
      rawContent && rawContent.length > 0
        ? rawContent
        : node.textContent
          ? [{ type: 'text', text: node.textContent }]
          : [{ type: 'text', text: 'Toggle' }];
    const level = Number(node.attrs?.level || 2);
    let to = from + node.nodeSize;
    const bodyContent: JSONContent[] = [];
    for (let j = blockIndex + 1; j < doc.childCount; j++) {
      const child = doc.child(j);
      if (child.type.name === 'horizontalRule') break;
      if ((child.type.name === 'heading' || child.type.name === 'toggleHeading') && Number(child.attrs?.level || 2) <= level) {
        break;
      }
      bodyContent.push(child.toJSON() as JSONContent);
      to += child.nodeSize;
    }
    return {
      from,
      to,
      node: {
        type: 'toggleBlock',
        attrs: { open: true },
        content: [
          { type: 'toggleBlockSummary', content: summaryContent },
          {
            type: 'toggleBlockContent',
            content: bodyContent.length > 0 ? bodyContent : [{ type: 'paragraph' }],
          },
        ],
      },
    };
  }

  const inlineJson = node.isTextblock ? (node.toJSON().content as JSONContent[] | undefined) : undefined;
  const summaryContent =
    inlineJson && inlineJson.length > 0
      ? inlineJson
      : node.textContent
        ? [{ type: 'text', text: node.textContent }]
        : [{ type: 'text', text: 'Toggle' }];
  return {
    from,
    to: from + node.nodeSize,
    node: {
      type: 'toggleBlock',
      attrs: { open: true },
      content: [
        { type: 'toggleBlockSummary', content: summaryContent },
        { type: 'toggleBlockContent', content: [{ type: 'paragraph' }] },
      ],
    },
  };
}

export const TURN_INTO_OPTIONS = [
  ['paragraph', 'Text'],
  ['h1', 'Heading 1'],
  ['h2', 'Heading 2'],
  ['h3', 'Heading 3'],
  ['bullet', 'Bullet List'],
  ['ordered', 'Numbered List'],
  ['todo', 'Task List'],
  ['toggle', 'Toggle List'],
  ['quote', 'Blockquote'],
  ['callout', 'Callout'],
  ['code', 'Code Block'],
] as const;

export type TurnIntoKind = (typeof TURN_INTO_OPTIONS)[number][0];

function getTopLevelBlockRange(
  doc: ProseMirrorNode,
  index: number,
): { pos: number; end: number; node: ProseMirrorNode } | null {
  if (index < 0 || index >= doc.childCount) return null;
  let pos = 0;
  for (let i = 0; i < index; i++) {
    pos += doc.child(i).nodeSize;
  }
  const node = doc.child(index);
  return { pos, end: pos + node.nodeSize, node };
}

export function applyBlockTurnInto(editor: Editor, kind: TurnIntoKind, blockIndex?: number): void {
  const { $from } = editor.state.selection;
  const isNestedSelection = typeof blockIndex !== 'number' && $from.depth > 1;

  if (isNestedSelection && (kind === 'callout' || kind === 'toggle')) {
    // Operate only on the active inner textblock so parent containers (columnList, toggleBlock, etc.) are never flattened.
    const parentDepth = $from.depth - 1;
    const parentNode = $from.node(parentDepth);
    const indexInParent = $from.index(parentDepth);
    const activeNode = $from.parent;
    const fromPos = $from.before($from.depth);
    const toPos = $from.after($from.depth);

    if (kind === 'callout') {
      for (let d = $from.depth; d > 0; d--) {
        if ($from.node(d).type.name === 'callout') return;
      }
      const inlineJson = activeNode.isTextblock ? (activeNode.toJSON().content as JSONContent[] | undefined) : undefined;
      const calloutNode = editor.schema.nodeFromJSON({
        type: 'callout',
        attrs: { variant: 'info', emoji: '💡' },
        content: [{ type: 'paragraph', content: inlineJson && inlineJson.length > 0 ? inlineJson : undefined }],
      });
      if (!parentNode.canReplaceWith(indexInParent, indexInParent + 1, calloutNode.type)) return;
      const tr = editor.state.tr.replaceWith(fromPos, toPos, calloutNode);
      tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(fromPos + 2, tr.doc.content.size)), 1));
      editor.view.dispatch(tr.scrollIntoView());
      editor.view.focus();
      return;
    }

    const inlineJson = activeNode.isTextblock ? (activeNode.toJSON().content as JSONContent[] | undefined) : undefined;
    const toggleNode = editor.schema.nodeFromJSON({
      type: 'toggleBlock',
      attrs: { open: true },
      content: [
        { type: 'toggleBlockSummary', content: inlineJson && inlineJson.length > 0 ? inlineJson : undefined },
        { type: 'toggleBlockContent', content: [{ type: 'paragraph' }] },
      ],
    });
    if (!parentNode.canReplaceWith(indexInParent, indexInParent + 1, toggleNode.type)) return;
    const tr = editor.state.tr.replaceWith(fromPos, toPos, toggleNode);
    tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(fromPos + 2, tr.doc.content.size)), 1));
    editor.view.dispatch(tr.scrollIntoView());
    editor.view.focus();
    return;
  }

  const idx =
    typeof blockIndex === 'number'
      ? blockIndex
      : $from.depth >= 1
        ? $from.index(0)
        : 0;
  const range = getTopLevelBlockRange(editor.state.doc, idx);
  if (!range) return;

  if (kind === 'callout') {
    if (range.node.type.name === 'callout') return;
    const inlineJson = range.node.isTextblock ? (range.node.toJSON().content as JSONContent[] | undefined) : undefined;
    const paraContent =
      inlineJson && inlineJson.length > 0
        ? inlineJson
        : range.node.textContent
          ? [{ type: 'text', text: range.node.textContent }]
          : undefined;
    const calloutNode = editor.schema.nodeFromJSON({
      type: 'callout',
      attrs: { variant: 'info', emoji: '💡' },
      content: [{ type: 'paragraph', content: paraContent }],
    });
    const tr = editor.state.tr.replaceWith(range.pos, range.end, calloutNode);
    tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(range.pos + 2, tr.doc.content.size)), 1));
    editor.view.dispatch(tr.scrollIntoView());
    editor.view.focus();
    return;
  }

  if (kind === 'toggle') {
    const plan = buildToggleConversionPlan(editor.state.doc, idx);
    if (plan) {
      const newNode = editor.schema.nodeFromJSON(plan.node);
      const tr = editor.state.tr.replaceWith(plan.from, plan.to, newNode);
      tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(plan.from + 2, tr.doc.content.size)), 1));
      editor.view.dispatch(tr.scrollIntoView());
      editor.view.focus();
    }
    return;
  }

  const chain =
    typeof blockIndex === 'number'
      ? editor.chain().focus().setTextSelection(Math.min(range.pos + 1, editor.state.doc.content.size))
      : editor.chain().focus();

  switch (kind) {
    case 'paragraph':
      chain.setParagraph().run();
      break;
    case 'h1':
      chain.setHeading({ level: 1 }).run();
      break;
    case 'h2':
      chain.setHeading({ level: 2 }).run();
      break;
    case 'h3':
      chain.setHeading({ level: 3 }).run();
      break;
    case 'bullet':
      chain.toggleBulletList().run();
      break;
    case 'ordered':
      chain.toggleOrderedList().run();
      break;
    case 'todo':
      chain.toggleTaskList().run();
      break;
    case 'quote':
      chain.toggleBlockquote().run();
      break;
    case 'code':
      chain.setCodeBlock().run();
      break;
  }
}

export function BlockHandleMenu({
  editor,
  noteId,
  scrollContainerRef,
  onCommentBlock,
}: {
  editor: Editor | null;
  noteId: string;
  scrollContainerRef: React.RefObject<HTMLDivElement | null>;
  onCommentBlock: (blockId: string, quote?: string) => void;
}) {
  const { pushToast } = useWorkspace();
  const [hovered, setHovered] = useState<HoveredBlock | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [turnIntoOpen, setTurnIntoOpen] = useState(false);
  const [submenuFlipLeft, setSubmenuFlipLeft] = useState(false);
  const [dropIndicatorTop, setDropIndicatorTop] = useState<number | null>(null);
  const draggingIndexRef = useRef<number | null>(null);
  const dropTargetIndexRef = useRef<number | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);

  const getTopLevelBlocks = () => {
    if (!editor) return [];
    const blocks: Array<{ index: number; pos: number; nodeSize: number; blockId: string; text: string }> = [];
    let pos = 0;
    editor.state.doc.forEach((child, offset, index) => {
      pos = offset;
      blocks.push({
        index,
        pos,
        nodeSize: child.nodeSize,
        blockId: String(child.attrs?.id || `b-${index}`),
        text: child.textContent.slice(0, 120),
      });
    });
    return blocks;
  };

  // Track hovered top-level block relative to scroll container (zero layout jitter!)
  useEffect(() => {
    const scroller = scrollContainerRef.current;
    if (!scroller || !editor) return;

    const onMouseMove = (e: MouseEvent) => {
      if (menuOpen || draggingIndexRef.current !== null) return;
      const pmEl = scroller.querySelector<HTMLElement>('.ProseMirror');
      if (!pmEl) return;
      const pmRect = pmEl.getBoundingClientRect();
      if (e.clientX < pmRect.left - 56 || e.clientX > pmRect.right + 12 || e.clientY < pmRect.top - 4 || e.clientY > pmRect.bottom + 8) {
        setHovered(null);
        return;
      }
      const children = Array.from(pmEl.children) as HTMLElement[];
      const blocks = getTopLevelBlocks();
      const scrollRect = scroller.getBoundingClientRect();
      for (let i = 0; i < children.length && i < blocks.length; i++) {
        const el = children[i];
        const r = el.getBoundingClientRect();
        if (e.clientY >= r.top - 4 && e.clientY <= r.bottom + 4) {
          const b = blocks[i];
          const tag = el.tagName;
          const yOffset =
            tag === 'H1' ? 6 : tag === 'H2' ? 4 : tag === 'H3' ? 3 : 2;
          setHovered({
            index: i,
            pos: b.pos,
            nodeSize: b.nodeSize,
            top: r.top - scrollRect.top + scroller.scrollTop + yOffset,
            left: pmRect.left - scrollRect.left - 37,
            blockId: b.blockId,
          });
          return;
        }
      }
    };

    const onMouseLeave = () => {
      if (!menuOpen && draggingIndexRef.current === null) {
        setHovered(null);
      }
    };

    const onDocUpdate = () => {
      if (!menuOpen && draggingIndexRef.current === null) {
        setHovered(null);
      }
    };

    scroller.addEventListener('mousemove', onMouseMove, { passive: true });
    scroller.addEventListener('mouseleave', onMouseLeave);
    editor.on('update', onDocUpdate);
    return () => {
      scroller.removeEventListener('mousemove', onMouseMove);
      scroller.removeEventListener('mouseleave', onMouseLeave);
      editor.off('update', onDocUpdate);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [editor, menuOpen, scrollContainerRef]);

  // Close menu on outside click or Esc
  useEffect(() => {
    if (!menuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuOpen(false);
        setTurnIntoOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setMenuOpen(false);
        setTurnIntoOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [menuOpen]);

  // Block keyboard shortcuts: Cmd+Shift+Up / Down to move block, Cmd+D to duplicate block
  useEffect(() => {
    if (!editor) return;
    const onKey = (e: KeyboardEvent) => {
      if (!editor.isFocused) return;
      const mod = e.metaKey || e.ctrlKey;
      if (mod && e.shiftKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) {
        const $pos = editor.state.selection.$from;
        if ($pos.depth < 1) return;
        const idx = $pos.index(0);
        e.preventDefault();
        moveBlockByIndex(idx, e.key === 'ArrowUp' ? idx - 1 : idx + 1);
      } else if (mod && !e.shiftKey && e.key.toLowerCase() === 'd') {
        const $pos = editor.state.selection.$from;
        if ($pos.depth < 1) return;
        e.preventDefault();
        duplicateBlockAtIndex($pos.index(0));
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [editor]);

  const moveBlockByIndex = (fromIdx: number, toIdx: number) => {
    if (!editor) return;
    const doc = editor.state.doc;
    if (fromIdx < 0 || fromIdx >= doc.childCount || toIdx < 0 || toIdx >= doc.childCount || fromIdx === toIdx) return;
    const src = getTopLevelBlockRange(doc, fromIdx);
    const dst = getTopLevelBlockRange(doc, toIdx);
    if (!src || !dst) return;
    const tr = editor.state.tr;
    let landingPos: number;
    if (toIdx < fromIdx) {
      tr.delete(src.pos, src.end);
      tr.insert(dst.pos, src.node);
      landingPos = dst.pos + 1;
    } else {
      tr.insert(dst.end, src.node);
      tr.delete(src.pos, src.end);
      landingPos = dst.end - src.node.nodeSize + 1;
    }
    tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(Math.max(1, landingPos), tr.doc.content.size)), 1));
    editor.view.dispatch(tr.scrollIntoView());
    editor.view.focus();
    setMenuOpen(false);
  };

  const duplicateBlockAtIndex = (idx: number) => {
    if (!editor) return;
    const src = getTopLevelBlockRange(editor.state.doc, idx);
    if (!src) return;
    const copy = JSON.parse(JSON.stringify(src.node.toJSON())) as JSONContent;
    if (copy.attrs && typeof copy.attrs === 'object' && 'id' in copy.attrs) {
      copy.attrs.id = '';
    }
    const dupNode = editor.schema.nodeFromJSON(copy);
    const tr = editor.state.tr.insert(src.end, dupNode);
    tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(src.end + 1, tr.doc.content.size)), 1));
    editor.view.dispatch(tr.scrollIntoView());
    editor.view.focus();
    setMenuOpen(false);
  };

  const deleteBlockAtIndex = (idx: number) => {
    if (!editor) return;
    const doc = editor.state.doc;
    const src = getTopLevelBlockRange(doc, idx);
    if (!src) return;
    const deletedJson = JSON.parse(JSON.stringify(src.node.toJSON())) as JSONContent;
    const deletedPos = src.pos;
    const tr = editor.state.tr;
    if (doc.childCount === 1) {
      tr.replaceWith(src.pos, src.end, editor.schema.nodes.paragraph.create());
    } else {
      tr.delete(src.pos, src.end);
    }
    editor.view.dispatch(tr);
    editor.view.focus();
    const docAfterDelete = editor.state.doc;
    setMenuOpen(false);
    setHovered(null);
    pushToast({
      kind: 'undo',
      message: 'Deleted block',
      onUndo: () => {
        if (editor.isDestroyed) return;
        if (editor.state.doc.eq(docAfterDelete) && editor.can().undo()) {
          editor.commands.undo();
          return;
        }
        const restored = editor.schema.nodeFromJSON(deletedJson);
        const pos = Math.min(deletedPos, editor.state.doc.content.size);
        const undoTr = editor.state.tr.insert(pos, restored);
        undoTr.setSelection(TextSelection.near(undoTr.doc.resolve(Math.min(pos + 1, undoTr.doc.content.size)), 1));
        editor.view.dispatch(undoTr.scrollIntoView());
      },
    });
  };

  const insertParagraphAndOpenSlash = (b: HoveredBlock, insertAbove = false) => {
    if (!editor) return;
    const insertPos = insertAbove ? b.pos : b.pos + b.nodeSize;
    const para = editor.schema.nodes.paragraph.create(null, editor.schema.text('/'));
    const tr = editor.state.tr.insert(insertPos, para);
    tr.setSelection(TextSelection.create(tr.doc, insertPos + 2));
    editor.view.dispatch(tr.scrollIntoView());
    editor.view.focus();
    setMenuOpen(false);
  };

  const turnBlockInto = (kind: TurnIntoKind) => {
    if (!editor || !hovered) return;
    applyBlockTurnInto(editor, kind, hovered.index);
    setMenuOpen(false);
    setTurnIntoOpen(false);
  };

  // Drag reorder pointer loop (RAF-batched with global grabbing lock)
  const startDrag = (e: React.MouseEvent, idx: number) => {
    if (e.button !== 0 || !scrollContainerRef.current) return;
    const startY = e.clientY;
    let moved = false;
    let rafId: number | null = null;
    let latestClientY = startY;
    const scroller = scrollContainerRef.current;

    const updateIndicator = () => {
      rafId = null;
      const pmEl = scroller.querySelector<HTMLElement>('.ProseMirror');
      if (!pmEl) return;
      const children = Array.from(pmEl.children) as HTMLElement[];
      const scrollRect = scroller.getBoundingClientRect();
      let bestIdx = children.length - 1;
      let bestTop = 0;
      for (let i = 0; i < children.length; i++) {
        const r = children[i].getBoundingClientRect();
        const mid = (r.top + r.bottom) / 2;
        if (latestClientY < mid) {
          bestIdx = i;
          bestTop = r.top - scrollRect.top + scroller.scrollTop;
          break;
        }
        bestIdx = i;
        bestTop = r.bottom - scrollRect.top + scroller.scrollTop;
      }
      dropTargetIndexRef.current = bestIdx;
      setDropIndicatorTop(bestTop);
    };

    const onMove = (ev: MouseEvent) => {
      latestClientY = ev.clientY;
      if (!moved && Math.abs(ev.clientY - startY) < 6) return;
      if (!moved) {
        moved = true;
        draggingIndexRef.current = idx;
        document.body.classList.add('mote-dragging-block');
      }
      if (rafId === null) {
        rafId = requestAnimationFrame(updateIndicator);
      }
    };

    const onUp = () => {
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
        rafId = null;
      }
      document.body.classList.remove('mote-dragging-block');
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      if (moved && draggingIndexRef.current !== null && dropTargetIndexRef.current !== null) {
        moveBlockByIndex(draggingIndexRef.current, dropTargetIndexRef.current);
      } else {
        setMenuOpen((v) => !v);
      }
      draggingIndexRef.current = null;
      dropTargetIndexRef.current = null;
      setDropIndicatorTop(null);
    };

    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  if (!editor || !hovered) return null;

  const blockCount = editor.state.doc.childCount;

  return (
    <>
      {dropIndicatorTop !== null && (
        <div
          style={{
            transform: `translate3d(0, ${dropIndicatorTop}px, 0)`,
            left: Math.max(24, hovered.left + 44),
          }}
          className="pointer-events-none absolute top-0 right-10 z-30 h-0.5 rounded-full bg-[var(--mote-accent)] transition-transform duration-[70ms] ease-[var(--mote-ease-snappy)]"
        />
      )}

      <div
        style={{ top: hovered.top, left: Math.max(4, hovered.left) }}
        className={`mote-no-print absolute flex items-center gap-[1px] ${menuOpen ? 'z-50' : 'z-20'}`}
      >
        <button
          type="button"
          title="Insert block below (⌥-click above)"
          onMouseDown={(e) => e.preventDefault()}
          onClick={(e) => insertParagraphAndOpenSlash(hovered, e.altKey)}
          className="flex h-[22px] w-[16px] items-center justify-center rounded text-[var(--mote-muted)]/55 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <Plus className="h-[13px] w-[13px]" />
        </button>
        <button
          type="button"
          title="Drag to reorder · Click for actions"
          onMouseDown={(e) => {
            e.preventDefault();
            startDrag(e, hovered.index);
          }}
          className="flex h-[22px] w-[16px] items-center justify-center rounded text-[var(--mote-muted)]/55 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-grab active:cursor-grabbing"
        >
          <GripVertical className="h-[13px] w-[13px]" />
        </button>

        {menuOpen && (
          <div
            ref={menuRef}
            data-mote-child-overlay="true"
            onMouseDown={(e) => e.preventDefault()}
            className={`absolute left-0 top-7 z-50 flex items-start gap-1.5 ${submenuFlipLeft ? 'flex-row-reverse' : ''}`}
          >
            <div className="mote-glass-popover mote-pop-in w-52 shrink-0 rounded-[16px] p-1.5 text-xs">
              <button
                type="button"
                onClick={() => {
                  const next = !turnIntoOpen;
                  if (next && typeof window !== 'undefined') {
                    const rect = menuRef.current?.getBoundingClientRect();
                    setSubmenuFlipLeft(Boolean(rect && rect.left + 208 + 6 + 160 > window.innerWidth - 12));
                  }
                  setTurnIntoOpen(next);
                }}
                className={`flex w-full items-center justify-between rounded-[9px] px-2.5 py-1.5 cursor-pointer ${
                  turnIntoOpen ? 'bg-[var(--mote-wash-hover)]' : 'hover:bg-[var(--mote-wash-hover)]'
                }`}
              >
                <span className="inline-flex items-center gap-2">
                  <RefreshCw className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  Turn into
                </span>
                <span className="text-[10px] text-[var(--mote-muted)]">▸</span>
              </button>

            <button
              type="button"
              disabled={hovered.index <= 0}
              onClick={() => moveBlockByIndex(hovered.index, hovered.index - 1)}
              className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] disabled:opacity-35 cursor-pointer"
            >
              <span className="inline-flex items-center gap-2">
                <ArrowUp className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move up
              </span>
              <span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘⇧↑</span>
            </button>
            <button
              type="button"
              disabled={hovered.index >= blockCount - 1}
              onClick={() => moveBlockByIndex(hovered.index, hovered.index + 1)}
              className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] disabled:opacity-35 cursor-pointer"
            >
              <span className="inline-flex items-center gap-2">
                <ArrowDown className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Move down
              </span>
              <span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘⇧↓</span>
            </button>
            <button
              type="button"
              onClick={() => duplicateBlockAtIndex(hovered.index)}
              className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <span className="inline-flex items-center gap-2">
                <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Duplicate
              </span>
              <span className="font-mono text-[10px] text-[var(--mote-muted)]">⌘D</span>
            </button>
            <button
              type="button"
              onClick={() => {
                void navigator.clipboard.writeText(`mote://note/${noteId}?block=${encodeURIComponent(hovered.blockId)}`);
                pushToast({ kind: 'success', message: 'Block link copied' });
                setMenuOpen(false);
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <Link2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" /> Copy block link
            </button>
            <button
              type="button"
              onClick={() => {
                const node = editor.state.doc.child(hovered.index);
                onCommentBlock(hovered.blockId, node.textContent.slice(0, 120));
                setMenuOpen(false);
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-[var(--mote-amber)] hover:bg-[var(--mote-amber-soft)] cursor-pointer"
            >
              <MessageSquare className="h-3.5 w-3.5" /> Comment
            </button>
            <div className="my-1 border-t border-[var(--mote-border)]" />
            <button
              type="button"
              onClick={() => deleteBlockAtIndex(hovered.index)}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
            >
              <Trash2 className="h-3.5 w-3.5" /> Delete
            </button>
            </div>
            {turnIntoOpen && (
              <div
                data-mote-turn-into-submenu="true"
                className="mote-glass-popover mote-pop-in max-h-[min(360px,calc(100vh-32px))] w-40 shrink-0 overflow-y-auto rounded-[16px] p-1.5 text-xs"
              >
                {TURN_INTO_OPTIONS.map(([k, label]) => (
                  <button
                    key={k}
                    type="button"
                    onClick={() => turnBlockInto(k)}
                    className="block w-full rounded-[9px] px-2.5 py-1.5 text-left hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                  >
                    {label}
                  </button>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </>
  );
}

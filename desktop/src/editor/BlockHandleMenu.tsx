import React, { useEffect, useRef, useState } from 'react';
import type { Editor } from '@tiptap/react';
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
    const count = editor.state.doc.childCount;
    if (fromIdx < 0 || fromIdx >= count || toIdx < 0 || toIdx >= count || fromIdx === toIdx) return;
    const json = editor.getJSON();
    if (!Array.isArray(json.content) || fromIdx >= json.content.length) return;
    const next = [...json.content];
    const [moved] = next.splice(fromIdx, 1);
    next.splice(toIdx, 0, moved);
    editor.commands.setContent({ ...json, content: next });
    setMenuOpen(false);
  };

  const duplicateBlockAtIndex = (idx: number) => {
    if (!editor) return;
    const json = editor.getJSON();
    if (!Array.isArray(json.content) || idx < 0 || idx >= json.content.length) return;
    const copy = JSON.parse(JSON.stringify(json.content[idx]));
    if (copy.attrs && typeof copy.attrs === 'object' && 'id' in copy.attrs) {
      copy.attrs.id = '';
    }
    const next = [...json.content];
    next.splice(idx + 1, 0, copy);
    editor.commands.setContent({ ...json, content: next });
    setMenuOpen(false);
  };

  const deleteBlockAtIndex = (idx: number) => {
    if (!editor) return;
    const prevJson = editor.getJSON();
    if (!Array.isArray(prevJson.content) || idx < 0 || idx >= prevJson.content.length) return;
    const next = prevJson.content.filter((_, i) => i !== idx);
    editor.commands.setContent({ ...prevJson, content: next.length ? next : [{ type: 'paragraph' }] });
    setMenuOpen(false);
    setHovered(null);
    pushToast({
      kind: 'undo',
      message: 'Deleted block',
      onUndo: () => {
        editor.commands.setContent(prevJson);
      },
    });
  };

  const insertParagraphAfter = (b: HoveredBlock) => {
    if (!editor) return;
    const insertPos = b.pos + b.nodeSize;
    editor.chain().focus().insertContentAt(insertPos, { type: 'paragraph' }).setTextSelection(insertPos + 1).run();
    setMenuOpen(false);
  };

  const turnBlockInto = (kind: string) => {
    if (!editor || !hovered) return;
    const pos = hovered.pos + 1;
    const chain = editor.chain().focus().setTextSelection(pos);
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
      case 'callout': {
        const node = editor.state.doc.child(hovered.index);
        const text = node.textContent;
        editor
          .chain()
          .focus()
          .deleteRange({ from: hovered.pos, to: hovered.pos + hovered.nodeSize })
          .insertContentAt(hovered.pos, {
            type: 'callout',
            attrs: { variant: 'info', emoji: '💡' },
            content: [{ type: 'paragraph', content: text ? [{ type: 'text', text }] : undefined }],
          })
          .run();
        break;
      }
      case 'toggle': {
        const node = editor.state.doc.child(hovered.index);
        const text = node.textContent;
        editor
          .chain()
          .focus()
          .deleteRange({ from: hovered.pos, to: hovered.pos + hovered.nodeSize })
          .insertContentAt(hovered.pos, {
            type: 'toggleBlock',
            attrs: { open: true },
            content: [
              { type: 'toggleBlockSummary', content: text ? [{ type: 'text', text }] : [{ type: 'text', text: 'Toggle' }] },
              { type: 'toggleBlockContent', content: [{ type: 'paragraph' }] },
            ],
          })
          .run();
        break;
      }
    }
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
        className="mote-no-print absolute z-20 flex items-center gap-[1px]"
      >
        <button
          type="button"
          title="Insert block below"
          onClick={() => insertParagraphAfter(hovered)}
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
            className="mote-glass-popover mote-pop-in absolute left-0 top-7 z-50 w-52 rounded-[16px] p-1.5 text-xs"
          >
            <div className="relative">
              <button
                type="button"
                onClick={() => setTurnIntoOpen((v) => !v)}
                className="flex w-full items-center justify-between rounded-[9px] px-2.5 py-1.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <span className="inline-flex items-center gap-2">
                  <RefreshCw className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  Turn into
                </span>
                <span className="text-[10px] text-[var(--mote-muted)]">▸</span>
              </button>
              {turnIntoOpen && (
                <div className="mote-glass-popover mote-pop-in absolute left-full top-0 ml-1 w-40 rounded-[16px] p-1.5">
                  {(
                    [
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
                    ] as const
                  ).map(([k, label]) => (
                    <button
                      key={k}
                      type="button"
                      onClick={() => turnBlockInto(k)}
                      className="block w-full rounded-lg px-2.5 py-1 text-left hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                    >
                      {label}
                    </button>
                  ))}
                </div>
              )}
            </div>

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
        )}
      </div>
    </>
  );
}

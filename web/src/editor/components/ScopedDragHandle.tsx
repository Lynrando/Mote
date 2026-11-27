import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { Editor } from '@tiptap/react';
import { DragHandle } from '@tiptap/extension-drag-handle-react';
import type { Node as PMNode } from '@tiptap/pm/model';
import { NodeSelection, TextSelection } from '@tiptap/pm/state';
import {
  ArrowDown,
  ArrowUp,
  CheckSquare,
  Code2,
  CopyPlus,
  GripVertical,
  Heading1,
  Heading2,
  Heading3,
  Heading4,
  Lightbulb,
  List,
  ListCollapse,
  ListOrdered,
  Pilcrow,
  Quote,
  Trash2,
} from 'lucide-react';
import { getImeGuardStorage } from '../extensions/imeGuard';
import { setToggleHeading } from '../extensions/toggleHeading';

interface ScopedDragHandleProps {
  editor: Editor;
}

interface ActiveBlockInfo {
  node: PMNode;
  pos: number;
}

function findTopLevelSiblingBounds(doc: PMNode, targetPos: number) {
  let prevStart = -1;
  let prevNode: PMNode | null = null;
  let currentNode: PMNode | null = null;
  let nextStart = -1;
  let nextNode: PMNode | null = null;

  let offset = 0;
  for (let i = 0; i < doc.childCount; i += 1) {
    const child = doc.child(i);
    if (offset === targetPos) {
      currentNode = child;
      if (i + 1 < doc.childCount) {
        nextStart = offset + child.nodeSize;
        nextNode = doc.child(i + 1);
      }
      break;
    }
    prevStart = offset;
    prevNode = child;
    offset += child.nodeSize;
  }

  return { prevStart, prevNode, currentNode, nextStart, nextNode };
}

export function ScopedDragHandle({ editor }: ScopedDragHandleProps) {
  const [hovered, setHovered] = useState<ActiveBlockInfo | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [menuBlock, setMenuBlock] = useState<ActiveBlockInfo | null>(null);
  const menuContainerRef = useRef<HTMLDivElement>(null);

  const computePositionConfig = useMemo(
    () => ({
      placement: 'left-start' as const,
      strategy: 'absolute' as const,
    }),
    [],
  );

  const closeMenu = useCallback(() => {
    setMenuOpen(false);
    setMenuBlock(null);
    if (!editor.isDestroyed) {
      editor.view.dispatch(editor.state.tr.setMeta('lockDragHandle', false));
    }
  }, [editor]);

  useEffect(() => {
    if (!menuOpen) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;

    const onPointerDown = (e: MouseEvent) => {
      if (menuContainerRef.current && !menuContainerRef.current.contains(e.target as globalThis.Node)) {
        closeMenu();
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        closeMenu();
      }
    };

    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [menuOpen, closeMenu, editor]);

  const handleGripClick = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    if (!hovered) return;
    if (menuOpen) {
      closeMenu();
      return;
    }
    setMenuBlock(hovered);
    setMenuOpen(true);
    editor.view.dispatch(editor.state.tr.setMeta('lockDragHandle', true));
  };

  const focusBlock = (block: ActiveBlockInfo) => {
    const { doc } = editor.state;
    const nodeAtPos = doc.nodeAt(block.pos);
    if (!nodeAtPos) return false;
    const tr = editor.state.tr;
    if (nodeAtPos.isAtom) {
      tr.setSelection(NodeSelection.create(doc, block.pos));
    } else {
      const innerPos = Math.min(block.pos + 1, doc.content.size);
      tr.setSelection(TextSelection.near(doc.resolve(innerPos)));
    }
    editor.view.dispatch(tr);
    editor.commands.focus();
    return true;
  };

  const runTurnInto = (fn: () => void) => {
    if (!menuBlock) return;
    if (focusBlock(menuBlock)) {
      fn();
    }
    closeMenu();
  };

  const handleDuplicate = () => {
    if (!menuBlock) return;
    const { doc } = editor.state;
    const nodeAtPos = doc.nodeAt(menuBlock.pos);
    if (!nodeAtPos) {
      closeMenu();
      return;
    }
    const insertPos = menuBlock.pos + nodeAtPos.nodeSize;
    editor.chain().focus().insertContentAt(insertPos, nodeAtPos.toJSON()).run();
    closeMenu();
  };

  const handleMove = (direction: 'up' | 'down') => {
    if (!menuBlock) return;
    const { doc } = editor.state;
    const { prevStart, prevNode, currentNode, nextStart, nextNode } = findTopLevelSiblingBounds(
      doc,
      menuBlock.pos,
    );
    if (!currentNode) {
      closeMenu();
      return;
    }

    if (direction === 'up' && prevNode && prevStart >= 0) {
      const tr = editor.state.tr;
      const from = prevStart;
      const to = menuBlock.pos + currentNode.nodeSize;
      tr.replaceWith(from, to, [currentNode, prevNode]);
      tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(from + 1, tr.doc.content.size))));
      editor.view.dispatch(tr.scrollIntoView());
    } else if (direction === 'down' && nextNode && nextStart >= 0) {
      const tr = editor.state.tr;
      const from = menuBlock.pos;
      const to = nextStart + nextNode.nodeSize;
      tr.replaceWith(from, to, [nextNode, currentNode]);
      const newPos = from + nextNode.nodeSize;
      tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(newPos + 1, tr.doc.content.size))));
      editor.view.dispatch(tr.scrollIntoView());
    }

    closeMenu();
  };

  const handleDelete = () => {
    if (!menuBlock) return;
    const { doc } = editor.state;
    const nodeAtPos = doc.nodeAt(menuBlock.pos);
    if (!nodeAtPos) {
      closeMenu();
      return;
    }
    const tr = editor.state.tr.delete(menuBlock.pos, menuBlock.pos + nodeAtPos.nodeSize);
    editor.view.dispatch(tr);
    editor.commands.focus();
    closeMenu();
  };

  const canConvert =
    menuBlock != null &&
    !menuBlock.node.isAtom &&
    menuBlock.node.type.name !== 'table' &&
    menuBlock.node.type.name !== 'columnList';

  const siblingBounds = menuBlock
    ? findTopLevelSiblingBounds(editor.state.doc, menuBlock.pos)
    : null;

  return (
    <DragHandle
      editor={editor}
      className="mote-drag-handle"
      computePositionConfig={computePositionConfig}
      onNodeChange={({ node, pos }) => {
        if (menuOpen) return;
        if (node && pos >= 0) {
          setHovered({ node, pos });
        } else {
          setHovered(null);
        }
      }}
      onElementDragStart={() => {
        const ime = getImeGuardStorage(editor);
        if (ime) {
          ime.isInternalDragging = true;
        }
        if (menuOpen) closeMenu();
      }}
      onElementDragEnd={() => {
        const ime = getImeGuardStorage(editor);
        if (ime) {
          ime.isInternalDragging = false;
        }
      }}
    >
      <div className="mote-drag-handle-inner" ref={menuContainerRef}>
        <button
          type="button"
          className={`mote-drag-grip-btn ${menuOpen ? 'is-open' : ''}`}
          aria-label="拖拽重排或打开块菜单"
          aria-expanded={menuOpen}
          title="拖拽移动 · 点击打开块菜单"
          onClick={handleGripClick}
        >
          <GripVertical size={15} strokeWidth={2} />
        </button>

        {menuOpen && menuBlock && (
          <div className="mote-block-menu" role="menu" aria-label="块操作菜单">
            {canConvert && (
              <div className="mote-block-menu-section">
                <div className="mote-block-menu-label">转换为</div>
                <div className="mote-block-turn-grid">
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => runTurnInto(() => editor.chain().focus().setParagraph().run())}
                  >
                    <Pilcrow size={14} /> <span>正文</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => editor.chain().focus().setHeading({ level: 1 }).run())
                    }
                  >
                    <Heading1 size={14} /> <span>标题 1</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => editor.chain().focus().setHeading({ level: 2 }).run())
                    }
                  >
                    <Heading2 size={14} /> <span>标题 2</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => editor.chain().focus().setHeading({ level: 3 }).run())
                    }
                  >
                    <Heading3 size={14} /> <span>标题 3</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => editor.chain().focus().setHeading({ level: 4 }).run())
                    }
                  >
                    <Heading4 size={14} /> <span>标题 4</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => {
                        setToggleHeading(editor, 2);
                      })
                    }
                  >
                    <ListCollapse size={14} /> <span>折叠标题</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => runTurnInto(() => editor.chain().focus().toggleTaskList().run())}
                  >
                    <CheckSquare size={14} /> <span>待办</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => editor.chain().focus().toggleBulletList().run())
                    }
                  >
                    <List size={14} /> <span>无序列表</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => editor.chain().focus().toggleOrderedList().run())
                    }
                  >
                    <ListOrdered size={14} /> <span>有序列表</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => editor.chain().focus().toggleBlockquote().run())
                    }
                  >
                    <Quote size={14} /> <span>引用</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() =>
                        editor.chain().focus().toggleWrap('callout', { variant: 'info', emoji: '💡' }).run(),
                      )
                    }
                  >
                    <Lightbulb size={14} /> <span>提示块</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mote-block-menu-item"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() =>
                      runTurnInto(() => editor.chain().focus().toggleCodeBlock().run())
                    }
                  >
                    <Code2 size={14} /> <span>代码块</span>
                  </button>
                </div>
              </div>
            )}

            <div className="mote-block-menu-section">
              <button
                type="button"
                role="menuitem"
                className="mote-block-menu-item"
                onMouseDown={(e) => e.preventDefault()}
                onClick={handleDuplicate}
              >
                <CopyPlus size={14} /> <span>复制块</span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="mote-block-menu-item"
                disabled={!siblingBounds?.prevNode}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => handleMove('up')}
              >
                <ArrowUp size={14} /> <span>上移</span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="mote-block-menu-item"
                disabled={!siblingBounds?.nextNode}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => handleMove('down')}
              >
                <ArrowDown size={14} /> <span>下移</span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="mote-block-menu-item is-danger"
                onMouseDown={(e) => e.preventDefault()}
                onClick={handleDelete}
              >
                <Trash2 size={14} /> <span>删除</span>
              </button>
            </div>
          </div>
        )}
      </div>
    </DragHandle>
  );
}

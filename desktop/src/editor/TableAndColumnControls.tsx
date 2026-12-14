import React from 'react';
import type { Editor } from '@tiptap/react';
import { Columns2, Minus, Plus, Rows3, Table2, Trash2 } from 'lucide-react';

export function TableAndColumnControls({ editor }: { editor: Editor | null }) {
  if (!editor) return null;

  const inTable = editor.isActive('table');
  const inColumns = editor.isActive('columnList');

  if (!inTable && !inColumns) return null;

  const addColumnToLayout = () => {
    const { $from } = editor.state.selection;
    for (let d = $from.depth; d > 0; d--) {
      const node = $from.node(d);
      if (node.type.name === 'columnList') {
        if (node.childCount >= 4) return;
        const pos = $from.before(d);
        const endPos = pos + node.nodeSize - 1;
        editor
          .chain()
          .focus()
          .command(({ tr }) => {
            tr.setNodeMarkup(pos, undefined, { ...node.attrs, columns: node.childCount + 1 });
            return true;
          })
          .insertContentAt(endPos, { type: 'column', content: [{ type: 'paragraph' }] })
          .run();
        return;
      }
    }
  };

  const removeCurrentColumn = () => {
    const { $from } = editor.state.selection;
    let colListDepth = -1;
    let colDepth = -1;
    for (let d = $from.depth; d > 0; d--) {
      if ($from.node(d).type.name === 'column' && colDepth < 0) colDepth = d;
      if ($from.node(d).type.name === 'columnList') {
        colListDepth = d;
        break;
      }
    }
    if (colListDepth < 0 || colDepth < 0) return;
    const listNode = $from.node(colListDepth);
    if (listNode.childCount <= 2) {
      stackColumnsVertically();
      return;
    }
    const listPos = $from.before(colListDepth);
    const colPos = $from.before(colDepth);
    const colNode = $from.node(colDepth);
    editor
      .chain()
      .focus()
      .command(({ tr }) => {
        tr.delete(colPos, colPos + colNode.nodeSize);
        tr.setNodeMarkup(listPos, undefined, { ...listNode.attrs, columns: listNode.childCount - 1 });
        return true;
      })
      .run();
  };

  const equalizeColumnWidths = () => {
    const { $from } = editor.state.selection;
    for (let d = $from.depth; d > 0; d--) {
      const node = $from.node(d);
      if (node.type.name === 'columnList') {
        const listPos = $from.before(d);
        editor
          .chain()
          .focus()
          .command(({ tr }) => {
            let offset = listPos + 1;
            node.forEach((child) => {
              tr.setNodeMarkup(offset, undefined, { ...child.attrs, width: null });
              offset += child.nodeSize;
            });
            return true;
          })
          .run();
        return;
      }
    }
  };

  const stackColumnsVertically = () => {
    const { $from } = editor.state.selection;
    for (let d = $from.depth; d > 0; d--) {
      const node = $from.node(d);
      if (node.type.name === 'columnList') {
        const listPos = $from.before(d);
        const flat: unknown[] = [];
        node.forEach((col) => {
          col.forEach((child) => {
            flat.push(child.toJSON());
          });
        });
        editor
          .chain()
          .focus()
          .deleteRange({ from: listPos, to: listPos + node.nodeSize })
          .insertContentAt(listPos, flat.length ? (flat as never) : { type: 'paragraph' })
          .run();
        return;
      }
    }
  };

  return (
    <div className="mote-no-print sticky top-2 z-20 mx-auto mb-2 flex w-fit flex-wrap items-center gap-1 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface)] px-2 py-1 text-[11px] shadow-sm">
      {inTable && (
        <>
          <span className="inline-flex items-center gap-1 px-1 font-semibold text-[var(--mote-muted)]">
            <Table2 className="h-3.5 w-3.5" /> Table
          </span>
          <button
            type="button"
            onClick={() => editor.chain().focus().addRowBefore().run()}
            className="rounded-md px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            + Row above
          </button>
          <button
            type="button"
            onClick={() => editor.chain().focus().addRowAfter().run()}
            className="rounded-md px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            + Row below
          </button>
          <button
            type="button"
            onClick={() => editor.chain().focus().deleteRow().run()}
            className="rounded-md px-1.5 py-0.5 hover:bg-red-500/12 hover:text-red-500 cursor-pointer"
          >
            - Row
          </button>
          <div className="h-3.5 w-px bg-[var(--mote-border)]" />
          <button
            type="button"
            onClick={() => editor.chain().focus().addColumnBefore().run()}
            className="rounded-md px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            + Col left
          </button>
          <button
            type="button"
            onClick={() => editor.chain().focus().addColumnAfter().run()}
            className="rounded-md px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            + Col right
          </button>
          <button
            type="button"
            onClick={() => editor.chain().focus().deleteColumn().run()}
            className="rounded-md px-1.5 py-0.5 hover:bg-red-500/12 hover:text-red-500 cursor-pointer"
          >
            - Col
          </button>
          <div className="h-3.5 w-px bg-[var(--mote-border)]" />
          <button
            type="button"
            onClick={() => editor.chain().focus().toggleHeaderRow().run()}
            className="rounded-md px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            Header
          </button>
          <button
            type="button"
            onClick={() => editor.chain().focus().deleteTable().run()}
            className="inline-flex items-center gap-0.5 rounded-md px-1.5 py-0.5 text-red-500 hover:bg-red-500/12 cursor-pointer"
          >
            <Trash2 className="h-3 w-3" /> Delete
          </button>
        </>
      )}

      {inColumns && (
        <>
          {inTable && <div className="mx-1 h-3.5 w-px bg-[var(--mote-border)]" />}
          <span className="inline-flex items-center gap-1 px-1 font-semibold text-[var(--mote-muted)]">
            <Columns2 className="h-3.5 w-3.5" /> Columns
          </span>
          <button
            type="button"
            onClick={addColumnToLayout}
            className="inline-flex items-center gap-0.5 rounded-md px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Plus className="h-3 w-3" /> Column
          </button>
          <button
            type="button"
            onClick={removeCurrentColumn}
            className="inline-flex items-center gap-0.5 rounded-md px-1.5 py-0.5 hover:bg-red-500/12 hover:text-red-500 cursor-pointer"
          >
            <Minus className="h-3 w-3" /> Column
          </button>
          <button
            type="button"
            onClick={equalizeColumnWidths}
            className="rounded-md px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            Equalize
          </button>
          <button
            type="button"
            onClick={stackColumnsVertically}
            className="inline-flex items-center gap-0.5 rounded-md px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Rows3 className="h-3 w-3" /> Stack
          </button>
        </>
      )}
    </div>
  );
}

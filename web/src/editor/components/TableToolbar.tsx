import { useEditorState, type Editor } from '@tiptap/react';
import {
  ArrowDownToLine,
  ArrowRightToLine,
  Columns3,
  Rows3,
  Trash2,
} from 'lucide-react';
import { isEditorComposing } from '../extensions/imeGuard';

interface TableToolbarProps {
  editor: Editor;
}

export function TableToolbar({ editor }: TableToolbarProps) {
  const isInTable = useEditorState({
    editor,
    selector: ({ editor: ed }) =>
      ed.isEditable && !isEditorComposing(ed) && ed.isActive('table'),
  });

  if (!isInTable) return null;

  return (
    <div className="mote-table-toolbar" role="toolbar" aria-label="表格操作">
      <button
        type="button"
        className="mote-table-btn"
        title="在下方插入行"
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => editor.chain().focus().addRowAfter().run()}
      >
        <ArrowDownToLine size={13} />
        <span>+ 行</span>
      </button>
      <button
        type="button"
        className="mote-table-btn"
        title="删除当前行"
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => editor.chain().focus().deleteRow().run()}
      >
        <Rows3 size={13} />
        <span>- 行</span>
      </button>

      <span className="mote-table-sep" aria-hidden="true" />

      <button
        type="button"
        className="mote-table-btn"
        title="在右侧插入列"
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => editor.chain().focus().addColumnAfter().run()}
      >
        <ArrowRightToLine size={13} />
        <span>+ 列</span>
      </button>
      <button
        type="button"
        className="mote-table-btn"
        title="删除当前列"
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => editor.chain().focus().deleteColumn().run()}
      >
        <Columns3 size={13} />
        <span>- 列</span>
      </button>

      <span className="mote-table-sep" aria-hidden="true" />

      <button
        type="button"
        className="mote-table-btn is-danger"
        title="删除表格"
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => editor.chain().focus().deleteTable().run()}
      >
        <Trash2 size={13} />
        <span>删表</span>
      </button>
    </div>
  );
}

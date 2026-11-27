import { useEffect, useState } from 'react';
import { useEditorState, type Editor } from '@tiptap/react';
import {
  CheckSquare,
  Hash,
  Heading,
  ImagePlus,
  IndentDecrease,
  IndentIncrease,
  KeyboardOff,
  List,
  Redo2,
  Slash,
  Undo2,
} from 'lucide-react';
import type { SlashCommandEvent } from '../types';

interface MobileQuickBarProps {
  editor: Editor;
  noteId: string;
  focused: boolean;
  readOnly: boolean;
  onPickImage: () => void;
  onSlashCommand?: (event: SlashCommandEvent) => void;
}

/**
 * Only show the soft-keyboard quick bar on coarse-pointer touch devices
 * so narrow desktop windows and Quick Note floating windows stay serene.
 */
function isTouchViewport(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return window.matchMedia('(pointer: coarse)').matches;
}

export function MobileQuickBar({
  editor,
  noteId,
  focused,
  readOnly,
  onPickImage,
  onSlashCommand,
}: MobileQuickBarProps) {
  const [isTouchDevice, setIsTouchDevice] = useState<boolean>(isTouchViewport);
  const [bottomOffset, setBottomOffset] = useState<number>(0);

  const editorFlags = useEditorState({
    editor,
    selector: ({ editor: ed }) => ({
      headingLevel: ed.isActive('heading', { level: 1 })
        ? 1
        : ed.isActive('heading', { level: 2 })
          ? 2
          : ed.isActive('heading', { level: 3 })
            ? 3
            : ed.isActive('heading', { level: 4 })
              ? 4
              : 0,
      taskList: ed.isActive('taskList'),
      bulletList: ed.isActive('bulletList'),
      canSink:
        ed.can().sinkListItem('taskItem') ||
        ed.can().sinkListItem('listItem') ||
        ed.isActive('codeBlock'),
      canLift: ed.can().liftListItem('taskItem') || ed.can().liftListItem('listItem'),
      canUndo: ed.can().undo(),
      canRedo: ed.can().redo(),
    }),
  });

  useEffect(() => {
    if (typeof window === 'undefined') return;

    const updateViewport = () => {
      setIsTouchDevice(isTouchViewport());
      const vv = window.visualViewport;
      if (vv) {
        const keyboardHeight = Math.max(0, Math.round(window.innerHeight - vv.height - vv.offsetTop));
        setBottomOffset(keyboardHeight);
      } else {
        setBottomOffset(0);
      }
    };

    updateViewport();
    window.addEventListener('resize', updateViewport);
    const vv = window.visualViewport;
    vv?.addEventListener('resize', updateViewport);
    vv?.addEventListener('scroll', updateViewport);

    return () => {
      window.removeEventListener('resize', updateViewport);
      vv?.removeEventListener('resize', updateViewport);
      vv?.removeEventListener('scroll', updateViewport);
    };
  }, []);

  if (!focused || readOnly || !isTouchDevice) {
    return null;
  }

  const cycleHeading = () => {
    const next = editorFlags.headingLevel;
    if (next === 0) {
      editor.chain().focus().setHeading({ level: 1 }).run();
    } else if (next === 1) {
      editor.chain().focus().setHeading({ level: 2 }).run();
    } else if (next === 2) {
      editor.chain().focus().setHeading({ level: 3 }).run();
    } else if (next === 3) {
      editor.chain().focus().setHeading({ level: 4 }).run();
    } else {
      editor.chain().focus().setParagraph().run();
    }
  };

  const handleIndent = () => {
    if (editor.can().sinkListItem('taskItem')) {
      editor.chain().focus().sinkListItem('taskItem').run();
      return;
    }
    if (editor.can().sinkListItem('listItem')) {
      editor.chain().focus().sinkListItem('listItem').run();
      return;
    }
    if (editor.isActive('codeBlock')) {
      editor.chain().focus().insertContent('  ').run();
    }
  };

  const handleOutdent = () => {
    if (editor.can().liftListItem('taskItem')) {
      editor.chain().focus().liftListItem('taskItem').run();
      return;
    }
    if (editor.can().liftListItem('listItem')) {
      editor.chain().focus().liftListItem('listItem').run();
    }
  };

  const handleTag = () => {
    if (onSlashCommand) {
      onSlashCommand({ command: 'tag', noteId });
    } else {
      editor.chain().focus().insertContent('#').run();
    }
  };

  return (
    <div
      className="mote-mobile-quickbar"
      role="toolbar"
      aria-label="移动端快捷编辑栏"
      style={{ bottom: `${bottomOffset}px` }}
    >
      <div className="mote-mobile-quickbar-scroll">
        <button
          type="button"
          className="mote-mqb-btn"
          aria-label="插入块"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => editor.chain().focus().insertContent('/').run()}
        >
          <Slash size={15} />
          <span>插入</span>
        </button>

        <button
          type="button"
          className={`mote-mqb-btn ${editorFlags.headingLevel > 0 ? 'is-active' : ''}`}
          aria-label="切换标题层级"
          onMouseDown={(e) => e.preventDefault()}
          onClick={cycleHeading}
        >
          <Heading size={15} />
          <span>{editorFlags.headingLevel > 0 ? `H${editorFlags.headingLevel}` : '标题'}</span>
        </button>

        <button
          type="button"
          className={`mote-mqb-btn ${editorFlags.taskList ? 'is-active' : ''}`}
          aria-label="待办"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => editor.chain().focus().toggleTaskList().run()}
        >
          <CheckSquare size={15} />
          <span>待办</span>
        </button>

        <button
          type="button"
          className={`mote-mqb-btn ${editorFlags.bulletList ? 'is-active' : ''}`}
          aria-label="列表"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => editor.chain().focus().toggleBulletList().run()}
        >
          <List size={15} />
          <span>列表</span>
        </button>

        <button
          type="button"
          className="mote-mqb-btn"
          aria-label="增加缩进"
          disabled={!editorFlags.canSink}
          onMouseDown={(e) => e.preventDefault()}
          onClick={handleIndent}
        >
          <IndentIncrease size={15} />
        </button>

        <button
          type="button"
          className="mote-mqb-btn"
          aria-label="减少缩进"
          disabled={!editorFlags.canLift}
          onMouseDown={(e) => e.preventDefault()}
          onClick={handleOutdent}
        >
          <IndentDecrease size={15} />
        </button>

        <button
          type="button"
          className="mote-mqb-btn"
          aria-label="插图"
          onMouseDown={(e) => e.preventDefault()}
          onClick={onPickImage}
        >
          <ImagePlus size={15} />
          <span>插图</span>
        </button>

        <button
          type="button"
          className="mote-mqb-btn"
          aria-label="标签"
          onMouseDown={(e) => e.preventDefault()}
          onClick={handleTag}
        >
          <Hash size={15} />
          <span>标签</span>
        </button>

        <button
          type="button"
          className="mote-mqb-btn"
          aria-label="撤销"
          disabled={!editorFlags.canUndo}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => editor.commands.undo()}
        >
          <Undo2 size={15} />
        </button>

        <button
          type="button"
          className="mote-mqb-btn"
          aria-label="重做"
          disabled={!editorFlags.canRedo}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => editor.commands.redo()}
        >
          <Redo2 size={15} />
        </button>
      </div>

      <button
        type="button"
        className="mote-mqb-dismiss"
        aria-label="收起键盘"
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => editor.commands.blur()}
      >
        <KeyboardOff size={16} />
      </button>
    </div>
  );
}

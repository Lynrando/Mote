import { useEffect, useState } from 'react';
import { NodeSelection } from '@tiptap/pm/state';
import { useEditorState, type Editor } from '@tiptap/react';
import { BubbleMenu } from '@tiptap/react/menus';
import {
  Bold,
  Check,
  ChevronDown,
  Code,
  Italic,
  Link2,
  Sigma,
  Strikethrough,
  Underline,
  Unlink,
  X,
} from 'lucide-react';
import { getImeGuardStorage, isEditorComposing } from '../extensions/imeGuard';
import { insertInlineMath } from '../extensions/math';
import { HIGHLIGHT_SWATCHES, TEXT_COLOR_SWATCHES } from '../types';

interface EditorBubbleMenuProps {
  editor: Editor;
}

export function EditorBubbleMenu({ editor }: EditorBubbleMenuProps) {
  const [linkMode, setLinkMode] = useState(false);
  const [linkUrl, setLinkUrl] = useState('');
  const [colorPanelOpen, setColorPanelOpen] = useState(false);

  const marks = useEditorState({
    editor,
    selector: ({ editor: ed }) => ({
      bold: ed.isActive('bold'),
      italic: ed.isActive('italic'),
      underline: ed.isActive('underline'),
      strike: ed.isActive('strike'),
      code: ed.isActive('code'),
      link: ed.isActive('link'),
      linkHref: (ed.getAttributes('link').href as string | undefined) ?? '',
      textColor: (ed.getAttributes('textStyle').color as string | undefined) ?? '',
      highlight: ed.isActive('highlight'),
      highlightColor: (ed.getAttributes('highlight').color as string | undefined) ?? '',
      selectionFrom: ed.state.selection.from,
      selectionTo: ed.state.selection.to,
    }),
  });

  useEffect(() => {
    setLinkMode(false);
    setColorPanelOpen(false);
  }, [marks.selectionFrom, marks.selectionTo]);

  useEffect(() => {
    if (!colorPanelOpen && !linkMode) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setColorPanelOpen(false);
        setLinkMode(false);
        editor.commands.focus();
      }
    };

    document.addEventListener('keydown', handleKeyDown, true);
    return () => {
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
      document.removeEventListener('keydown', handleKeyDown, true);
    };
  }, [colorPanelOpen, linkMode, editor]);

  const openLinkInput = () => {
    setColorPanelOpen(false);
    setLinkUrl(marks.linkHref || 'https://');
    setLinkMode(true);
  };

  const applyLink = () => {
    const trimmed = linkUrl.trim();
    if (!trimmed || trimmed === 'https://' || trimmed === 'http://') {
      editor.chain().focus().extendMarkRange('link').unsetLink().run();
    } else {
      const normalized = /^[a-z][a-z0-9+.-]*:/i.test(trimmed) ? trimmed : `https://${trimmed}`;
      editor.chain().focus().extendMarkRange('link').setLink({ href: normalized }).run();
    }
    setLinkMode(false);
  };

  const convertSelectionToInlineMath = () => {
    const { from, to } = editor.state.selection;
    if (from === to) return;
    const selectedText = editor.state.doc.textBetween(from, to, ' ').trim();
    if (!selectedText) return;
    setColorPanelOpen(false);
    setLinkMode(false);
    editor.chain().focus().deleteRange({ from, to }).run();
    insertInlineMath(editor, selectedText, { openEditor: false });
  };

  const hasColorOrHighlight = Boolean(marks.textColor || marks.highlight);

  return (
    <BubbleMenu
      editor={editor}
      updateDelay={80}
      options={{ placement: 'top', offset: 8 }}
      shouldShow={({ editor: ed, state }) => {
        if (!ed.isEditable) return false;
        if (isEditorComposing(ed)) return false;
        const { selection } = state;
        if (selection.empty) return false;
        if (selection instanceof NodeSelection) return false;
        if (ed.isActive('codeBlock')) return false;
        const selectedText = state.doc.textBetween(selection.from, selection.to, ' ').trim();
        return selectedText.length > 0;
      }}
      className="mote-bubble-menu-root"
    >
      <div className="mote-bubble-menu" role="toolbar" aria-label="文本样式菜单">
        {linkMode ? (
          <form
            className="mote-bubble-link-form"
            onSubmit={(e) => {
              e.preventDefault();
              applyLink();
            }}
          >
            <input
              type="url"
              className="mote-bubble-link-input"
              placeholder="输入链接地址…"
              value={linkUrl}
              autoFocus
              onChange={(e) => setLinkUrl(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') {
                  e.preventDefault();
                  setLinkMode(false);
                  editor.commands.focus();
                }
              }}
            />
            <button
              type="submit"
              className="mote-bubble-btn is-accent"
              aria-label="应用链接"
              onMouseDown={(e) => e.preventDefault()}
            >
              <Check size={14} />
            </button>
            {marks.link && (
              <button
                type="button"
                className="mote-bubble-btn"
                aria-label="移除链接"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  editor.chain().focus().extendMarkRange('link').unsetLink().run();
                  setLinkMode(false);
                }}
              >
                <Unlink size={14} />
              </button>
            )}
            <button
              type="button"
              className="mote-bubble-btn"
              aria-label="取消"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                setLinkMode(false);
                editor.commands.focus();
              }}
            >
              <X size={14} />
            </button>
          </form>
        ) : (
          <div className="mote-bubble-row">
            <button
              type="button"
              className={`mote-bubble-btn ${marks.bold ? 'is-active' : ''}`}
              aria-label="加粗"
              aria-pressed={marks.bold}
              title="加粗 (⌘B)"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => editor.chain().focus().toggleBold().run()}
            >
              <Bold size={14} strokeWidth={2.2} />
            </button>
            <button
              type="button"
              className={`mote-bubble-btn ${marks.italic ? 'is-active' : ''}`}
              aria-label="斜体"
              aria-pressed={marks.italic}
              title="斜体 (⌘I)"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => editor.chain().focus().toggleItalic().run()}
            >
              <Italic size={14} strokeWidth={2} />
            </button>
            <button
              type="button"
              className={`mote-bubble-btn ${marks.underline ? 'is-active' : ''}`}
              aria-label="下划线"
              aria-pressed={marks.underline}
              title="下划线 (⌘U)"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => editor.chain().focus().toggleUnderline().run()}
            >
              <Underline size={14} strokeWidth={2} />
            </button>
            <button
              type="button"
              className={`mote-bubble-btn ${marks.strike ? 'is-active' : ''}`}
              aria-label="删除线"
              aria-pressed={marks.strike}
              title="删除线"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => editor.chain().focus().toggleStrike().run()}
            >
              <Strikethrough size={14} strokeWidth={2} />
            </button>
            <button
              type="button"
              className={`mote-bubble-btn ${marks.code ? 'is-active' : ''}`}
              aria-label="行内代码"
              aria-pressed={marks.code}
              title="行内代码"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => editor.chain().focus().toggleCode().run()}
            >
              <Code size={14} strokeWidth={2} />
            </button>
            <button
              type="button"
              className="mote-bubble-btn"
              aria-label="转为行内公式"
              title="转为行内公式 (∑)"
              onMouseDown={(e) => e.preventDefault()}
              onClick={convertSelectionToInlineMath}
            >
              <Sigma size={14} strokeWidth={2} />
            </button>

            <span className="mote-bubble-sep" aria-hidden="true" />

            <button
              type="button"
              className={`mote-bubble-btn ${marks.link ? 'is-active' : ''}`}
              aria-label="链接"
              aria-pressed={marks.link}
              title="添加链接"
              onMouseDown={(e) => e.preventDefault()}
              onClick={openLinkInput}
            >
              <Link2 size={14} strokeWidth={2} />
            </button>

            <button
              type="button"
              className={`mote-bubble-btn mote-bubble-color-trigger ${
                hasColorOrHighlight || colorPanelOpen ? 'is-active' : ''
              }`}
              aria-label="文字颜色与高亮"
              aria-expanded={colorPanelOpen}
              title="文字颜色与高亮"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => setColorPanelOpen((v) => !v)}
            >
              <span
                className="mote-bubble-color-letter"
                style={{
                  color: marks.textColor || undefined,
                  backgroundColor: marks.highlight && marks.highlightColor ? marks.highlightColor : undefined,
                }}
              >
                A
              </span>
              <ChevronDown size={11} strokeWidth={2.2} className="mote-bubble-color-caret" />
            </button>
          </div>
        )}

        {colorPanelOpen && !linkMode && (
          <div className="mote-bubble-color-popover" role="dialog" aria-label="文字颜色与背景高亮">
            <div className="mote-bubble-color-section">
              <div className="mote-bubble-color-label">文字颜色</div>
              <div className="mote-bubble-color-grid" role="group" aria-label="选择文字颜色">
                {TEXT_COLOR_SWATCHES.map((swatch) => {
                  const isDefault = swatch.color === '';
                  const isSelected = isDefault
                    ? !marks.textColor
                    : marks.textColor.toLowerCase() === swatch.color.toLowerCase();
                  return (
                    <button
                      key={swatch.name}
                      type="button"
                      className={`mote-bubble-ink-btn ${isSelected ? 'is-active' : ''}`}
                      title={`文字：${swatch.label}`}
                      aria-label={`文字颜色 ${swatch.label}`}
                      aria-pressed={isSelected}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => {
                        if (isDefault) {
                          editor.chain().focus().unsetColor().run();
                        } else {
                          editor.chain().focus().setColor(swatch.color).run();
                        }
                        setColorPanelOpen(false);
                      }}
                    >
                      <span
                        className="mote-bubble-ink-chip"
                        style={swatch.color ? { color: swatch.color } : undefined}
                      >
                        A
                      </span>
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="mote-bubble-color-section">
              <div className="mote-bubble-color-label">背景高亮</div>
              <div className="mote-bubble-highlight-row" role="group" aria-label="选择高亮颜色">
                {HIGHLIGHT_SWATCHES.map((swatch) => {
                  const isSelected =
                    marks.highlight &&
                    marks.highlightColor.toLowerCase() === swatch.color.toLowerCase();
                  return (
                    <button
                      key={swatch.name}
                      type="button"
                      className={`mote-bubble-bg-btn ${isSelected ? 'is-active' : ''}`}
                      style={{ backgroundColor: swatch.color }}
                      title={`背景：${swatch.label}`}
                      aria-label={`背景高亮 ${swatch.label}`}
                      aria-pressed={isSelected}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => {
                        editor.chain().focus().toggleHighlight({ color: swatch.color }).run();
                        setColorPanelOpen(false);
                      }}
                    >
                      <span className="mote-bubble-bg-letter" aria-hidden="true">
                        A
                      </span>
                    </button>
                  );
                })}
                <button
                  type="button"
                  className="mote-bubble-bg-clear"
                  title="清除高亮"
                  aria-label="清除高亮"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => {
                    editor.chain().focus().unsetHighlight().run();
                    setColorPanelOpen(false);
                  }}
                >
                  <X size={12} />
                </button>
              </div>
            </div>
          </div>
        )}
      </div>
    </BubbleMenu>
  );
}

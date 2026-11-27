import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import katex from 'katex';
import { TextSelection } from '@tiptap/pm/state';
import {
  InputRule,
  Node,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  mergeAttributes,
  type Editor,
  type ReactNodeViewProps,
} from '@tiptap/react';
import { Check, Trash2, X } from 'lucide-react';
import { getImeGuardStorage, isEditorComposing } from './imeGuard';

interface MathStorage {
  autoOpenNext: boolean;
}

function getMathStorage(editor: Editor, name: 'inlineMath' | 'blockMath'): MathStorage | undefined {
  return (editor.storage as unknown as Record<string, MathStorage | undefined>)[name];
}

export function insertInlineMath(
  editor: Editor,
  latex = '',
  options?: { openEditor?: boolean },
): boolean {
  const storage = getMathStorage(editor, 'inlineMath');
  if (storage) {
    storage.autoOpenNext = options?.openEditor ?? latex.trim().length === 0;
  }
  return editor.commands.insertContent({
    type: 'inlineMath',
    attrs: { latex },
  });
}

export function insertBlockMath(
  editor: Editor,
  latex = '',
  options?: { openEditor?: boolean },
): boolean {
  const storage = getMathStorage(editor, 'blockMath');
  if (storage) {
    storage.autoOpenNext = options?.openEditor ?? latex.trim().length === 0;
  }
  return editor.commands.insertContent({
    type: 'blockMath',
    attrs: { latex },
  });
}

export interface KatexRenderResult {
  html: string;
  error: string | null;
}

/**
 * Pure offline KaTeX renderer. Never throws; returns friendly syntax error hint on invalid LaTeX.
 */
export function renderKatexHtml(latex: string, displayMode: boolean): KatexRenderResult {
  const trimmed = latex.trim();
  if (!trimmed) {
    return { html: '', error: null };
  }
  try {
    const html = katex.renderToString(trimmed, {
      displayMode,
      throwOnError: true,
      strict: 'ignore',
      trust: false,
      output: 'htmlAndMathml',
    });
    return { html, error: null };
  } catch (err) {
    const rawMsg = err instanceof Error ? err.message : '公式语法有误';
    const cleanMsg = rawMsg.replace(/^KaTeX parse error:\s*/i, '').trim() || '公式语法有误';
    return { html: '', error: cleanMsg };
  }
}

/**
 * Validates whether text between `$...$` should trigger inline math.
 * Rejects leading/trailing whitespace and pure numeric / currency expressions like `$100` or `$100 to $200`.
 */
export function isValidInlineMathCandidate(inner: string): boolean {
  if (!inner || inner.length === 0) return false;
  if (/^\s/.test(inner) || /\s$/.test(inner)) return false;
  // Reject pure currency / numbers like $100, $12.50, $1,000
  if (/^\d[\d,.]*$/.test(inner)) return false;
  // Reject currency followed by prose like "$100 to $200" (inner: "100 to ")
  if (/^\d[\d,.]*\s/.test(inner)) return false;
  return true;
}

function isInsideCode(doc: Editor['state']['doc'], pos: number): boolean {
  const safePos = Math.max(0, Math.min(pos, doc.content.size));
  const $pos = doc.resolve(safePos);
  for (let d = $pos.depth; d > 0; d -= 1) {
    if ($pos.node(d).type.name === 'codeBlock') return true;
  }
  return $pos.marks().some((m) => m.type.name === 'code');
}

/* ============================================================================
 * Inline Math NodeView + Floating KaTeX Editor Popover
 * ============================================================================ */

function InlineMathNodeView({
  node,
  updateAttributes,
  deleteNode,
  selected,
  editor,
}: ReactNodeViewProps) {
  const latex = typeof node.attrs.latex === 'string' ? node.attrs.latex : '';
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(latex);
  const [popoverPos, setPopoverPos] = useState<{ top: number; left: number; above: boolean }>({
    top: 0,
    left: 0,
    above: false,
  });

  const anchorRef = useRef<HTMLSpanElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  // Auto-open floating editor right after insertion from Slash Menu
  useEffect(() => {
    const storage = getMathStorage(editor, 'inlineMath');
    if (storage?.autoOpenNext && editor.isEditable) {
      storage.autoOpenNext = false;
      setDraft(latex);
      setEditing(true);
    }
  }, [editor, latex]);

  useEffect(() => {
    if (!editing) {
      setDraft(latex);
    }
  }, [latex, editing]);

  const updatePopoverCoords = useCallback(() => {
    const anchor = anchorRef.current;
    if (!anchor || typeof window === 'undefined') return;
    const rect = anchor.getBoundingClientRect();
    const popWidth = 310;
    const popHeight = 148;
    const vw = window.innerWidth || 1024;
    const vh = window.innerHeight || 768;
    const spaceBelow = vh - rect.bottom;
    const above = spaceBelow < popHeight + 12 && rect.top > popHeight + 12;
    const top = above ? Math.max(8, rect.top - popHeight - 8) : rect.bottom + 8;
    const left = Math.max(8, Math.min(rect.left, vw - popWidth - 8));
    setPopoverPos({ top, left, above });
  }, []);

  useLayoutEffect(() => {
    if (!editing) return;
    updatePopoverCoords();
    const onReposition = () => updatePopoverCoords();
    window.addEventListener('resize', onReposition);
    window.addEventListener('scroll', onReposition, true);
    return () => {
      window.removeEventListener('resize', onReposition);
      window.removeEventListener('scroll', onReposition, true);
    };
  }, [editing, updatePopoverCoords]);

  const commit = useCallback(
    (value: string) => {
      const trimmed = value.trim();
      updateAttributes({ latex: trimmed });
      setEditing(false);
      editor.commands.focus();
    },
    [editor, updateAttributes],
  );

  const cancel = useCallback(() => {
    setDraft(latex);
    setEditing(false);
    editor.commands.focus();
  }, [editor, latex]);

  const handleDelete = useCallback(() => {
    setEditing(false);
    deleteNode();
    editor.commands.focus();
  }, [deleteNode, editor]);

  // Guard Escape & click-outside while floating KaTeX popover is open
  useEffect(() => {
    if (!editing) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;

    const raf = requestAnimationFrame(() => {
      inputRef.current?.focus();
      inputRef.current?.select();
    });

    const handleMouseDown = (e: MouseEvent) => {
      const target = e.target as globalThis.Node | null;
      if (
        popoverRef.current?.contains(target) ||
        anchorRef.current?.contains(target)
      ) {
        return;
      }
      commit(draft);
    };

    document.addEventListener('mousedown', handleMouseDown);
    return () => {
      cancelAnimationFrame(raf);
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
      document.removeEventListener('mousedown', handleMouseDown);
    };
  }, [editing, editor, commit, draft]);

  const displayRendered = useMemo(() => renderKatexHtml(latex, false), [latex]);
  const previewRendered = useMemo(() => renderKatexHtml(draft, false), [draft]);

  return (
    <NodeViewWrapper
      as="span"
      ref={anchorRef}
      className={`mote-inline-math ${selected || editing ? 'is-selected' : ''} ${
        !latex.trim() ? 'is-empty' : ''
      } ${displayRendered.error ? 'has-error' : ''}`}
      data-type="inlineMath"
      data-latex={latex}
      contentEditable={false}
      onClick={(e: React.MouseEvent) => {
        if (!editor.isEditable) return;
        e.preventDefault();
        e.stopPropagation();
        setDraft(latex);
        setEditing(true);
      }}
      role={editor.isEditable ? 'button' : undefined}
      tabIndex={editor.isEditable ? 0 : undefined}
      aria-label={latex ? `行内公式: ${latex}` : '编辑行内公式'}
      onKeyDown={(e: React.KeyboardEvent) => {
        if (!editor.isEditable) return;
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          setDraft(latex);
          setEditing(true);
        }
      }}
    >
      {!latex.trim() ? (
        <span className="mote-inline-math-placeholder">∑ 公式</span>
      ) : displayRendered.error ? (
        <span className="mote-inline-math-error" title={displayRendered.error}>
          {latex}
        </span>
      ) : (
        <span
          className="mote-inline-math-katex"
          dangerouslySetInnerHTML={{ __html: displayRendered.html }}
        />
      )}

      {editing &&
        editor.isEditable &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            ref={popoverRef}
            className={`mote-math-popover ${popoverPos.above ? 'is-above' : 'is-below'}`}
            style={{ top: `${popoverPos.top}px`, left: `${popoverPos.left}px` }}
            role="dialog"
            aria-label="编辑行内公式"
            onMouseDown={(e) => e.stopPropagation()}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mote-math-popover-input-row">
              <input
                ref={inputRef}
                type="text"
                className="mote-math-popover-input"
                aria-label="行内公式 LaTeX 源码"
                placeholder="输入 LaTeX，如 E = mc^2"
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                onKeyDown={(e) => {
                  e.stopPropagation();
                  if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    commit(draft);
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    cancel();
                  }
                }}
              />
            </div>

            <div className="mote-math-popover-preview" aria-live="polite">
              {!draft.trim() ? (
                <span className="mote-math-preview-empty">输入 LaTeX 实时预览</span>
              ) : previewRendered.error ? (
                <span className="mote-math-error-hint" role="alert">
                  语法提示：{previewRendered.error}
                </span>
              ) : (
                <span
                  className="mote-math-preview-katex"
                  dangerouslySetInnerHTML={{ __html: previewRendered.html }}
                />
              )}
            </div>

            <div className="mote-math-popover-footer">
              <button
                type="button"
                className="mote-math-action-btn is-danger"
                aria-label="删除公式"
                onClick={handleDelete}
              >
                <Trash2 size={13} />
                <span>删除</span>
              </button>

              <div className="mote-math-popover-footer-right">
                <button
                  type="button"
                  className="mote-math-action-btn"
                  aria-label="取消编辑公式"
                  onClick={cancel}
                >
                  <X size={13} />
                  <span>取消</span>
                </button>
                <button
                  type="button"
                  className="mote-math-action-btn is-primary"
                  aria-label="确认公式"
                  onClick={() => commit(draft)}
                >
                  <Check size={13} />
                  <span>完成</span>
                </button>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </NodeViewWrapper>
  );
}

export const InlineMath = Node.create<Record<string, never>, MathStorage>({
  name: 'inlineMath',
  group: 'inline',
  inline: true,
  atom: true,
  selectable: true,

  addStorage(): MathStorage {
    return {
      autoOpenNext: false,
    };
  },

  addAttributes() {
    return {
      latex: {
        default: '',
        parseHTML: (el) => el.getAttribute('data-latex') ?? el.textContent ?? '',
        renderHTML: (attrs) => ({
          'data-latex': typeof attrs.latex === 'string' ? attrs.latex : '',
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'span[data-type="inlineMath"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'span',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'inlineMath',
        class: 'mote-inline-math',
      }),
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(InlineMathNodeView);
  },

  addInputRules() {
    const editor = this.editor;
    return [
      new InputRule({
        find: /(?:^|[^$\\])\$([^$\n]+?)\$$/,
        handler: ({ state, range, match }) => {
          if (isEditorComposing(editor)) return null;
          const inner = match[1];
          if (!inner || !isValidInlineMathCandidate(inner)) return null;
          if (isInsideCode(state.doc, range.from)) return null;

          const fullMatch = match[0] ?? '';
          const leadingOffset = fullMatch.startsWith('$') ? 0 : 1;
          const replaceFrom = range.from + leadingOffset;
          const replaceTo = range.to;

          const mathNode = this.type.create({ latex: inner });
          state.tr.replaceWith(replaceFrom, replaceTo, mathNode);
        },
      }),
    ];
  },
});

/* ============================================================================
 * Block Math NodeView (Soft Paper Centered Display + Source/Preview Editor)
 * ============================================================================ */

function BlockMathNodeView({
  node,
  updateAttributes,
  deleteNode,
  selected,
  editor,
  getPos,
}: ReactNodeViewProps) {
  const latex = typeof node.attrs.latex === 'string' ? node.attrs.latex : '';
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(latex);
  const containerRef = useRef<HTMLDivElement>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const storage = getMathStorage(editor, 'blockMath');
    if (storage?.autoOpenNext && editor.isEditable) {
      storage.autoOpenNext = false;
      setDraft(latex);
      setEditing(true);
    }
  }, [editor, latex]);

  useEffect(() => {
    if (!editing) {
      setDraft(latex);
    }
  }, [latex, editing]);

  useEffect(() => {
    if (!editing) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;

    const raf = requestAnimationFrame(() => {
      const ta = textareaRef.current;
      if (ta) {
        ta.focus();
        ta.setSelectionRange(ta.value.length, ta.value.length);
      }
    });

    return () => {
      cancelAnimationFrame(raf);
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
    };
  }, [editing, editor]);

  const commit = useCallback(
    (value: string, moveFocusAfter = false) => {
      const trimmed = value.trim();
      updateAttributes({ latex: trimmed });
      setEditing(false);
      if (moveFocusAfter && !editor.isDestroyed) {
        const pos = typeof getPos === 'function' ? getPos() : undefined;
        if (typeof pos === 'number') {
          const afterPos = Math.min(pos + node.nodeSize, editor.state.doc.content.size);
          const nextNode = editor.state.doc.nodeAt(afterPos);
          if (nextNode) {
            const tr = editor.state.tr.setSelection(
              TextSelection.near(editor.state.doc.resolve(afterPos)),
            );
            editor.view.dispatch(tr.scrollIntoView());
          } else {
            const para = editor.schema.nodes.paragraph;
            if (para) {
              const tr = editor.state.tr.insert(afterPos, para.create());
              tr.setSelection(TextSelection.near(tr.doc.resolve(afterPos + 1)));
              editor.view.dispatch(tr.scrollIntoView());
            }
          }
        }
        editor.commands.focus();
      }
    },
    [editor, getPos, node.nodeSize, updateAttributes],
  );

  const cancel = useCallback(() => {
    setDraft(latex);
    setEditing(false);
    editor.commands.focus();
  }, [editor, latex]);

  const displayRendered = useMemo(() => renderKatexHtml(latex, true), [latex]);
  const previewRendered = useMemo(() => renderKatexHtml(draft, true), [draft]);

  const handleContainerBlur = (e: React.FocusEvent<HTMLDivElement>) => {
    const nextTarget = e.relatedTarget as globalThis.Node | null;
    if (nextTarget && containerRef.current?.contains(nextTarget)) {
      return;
    }
    commit(draft, false);
  };

  return (
    <NodeViewWrapper
      ref={containerRef}
      className={`mote-block-math ${selected ? 'is-selected' : ''} ${
        editing ? 'is-editing' : ''
      } ${!latex.trim() ? 'is-empty' : ''}`}
      data-type="blockMath"
      data-latex={latex}
      contentEditable={false}
    >
      {editing && editor.isEditable ? (
        <div
          className="mote-block-math-editor"
          onBlur={handleContainerBlur}
          onMouseDown={(e) => e.stopPropagation()}
          onClick={(e) => e.stopPropagation()}
        >
          <div className="mote-block-math-bar">
            <span className="mote-block-math-label">LaTeX 块级公式</span>
            <div className="mote-block-math-bar-actions">
              <span className="mote-block-math-hint" aria-hidden="true">
                ⌘↵ 完成
              </span>
              <button
                type="button"
                className="mote-math-action-btn is-danger"
                aria-label="删除块级公式"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  setEditing(false);
                  deleteNode();
                  editor.commands.focus();
                }}
              >
                <Trash2 size={13} />
              </button>
              <button
                type="button"
                className="mote-math-action-btn is-primary"
                aria-label="完成块级公式编辑"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => commit(draft, true)}
              >
                <Check size={13} />
                <span>完成</span>
              </button>
            </div>
          </div>

          <textarea
            ref={textareaRef}
            className="mote-block-math-textarea"
            aria-label="块级公式 LaTeX 源码"
            placeholder="输入 LaTeX 公式，例如：\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}"
            rows={Math.max(2, Math.min(8, draft.split('\n').length + 1))}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              e.stopPropagation();
              if (e.nativeEvent.isComposing || e.keyCode === 229) return;
              if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                commit(draft, true);
              } else if (e.key === 'Escape') {
                e.preventDefault();
                cancel();
              }
            }}
          />

          <div className="mote-block-math-live-preview" aria-live="polite">
            {!draft.trim() ? (
              <span className="mote-math-preview-empty">实时公式预览区</span>
            ) : previewRendered.error ? (
              <span className="mote-math-error-hint" role="alert">
                语法提示：{previewRendered.error}
              </span>
            ) : (
              <div
                className="mote-block-math-katex"
                dangerouslySetInnerHTML={{ __html: previewRendered.html }}
              />
            )}
          </div>
        </div>
      ) : (
        <div
          className="mote-block-math-display"
          role={editor.isEditable ? 'button' : undefined}
          tabIndex={editor.isEditable ? 0 : undefined}
          aria-label={latex ? `块级公式: ${latex}` : '点击输入块级公式'}
          onClick={() => {
            if (!editor.isEditable) return;
            setDraft(latex);
            setEditing(true);
          }}
          onKeyDown={(e) => {
            if (!editor.isEditable) return;
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              setDraft(latex);
              setEditing(true);
            }
          }}
        >
          {!latex.trim() ? (
            <div className="mote-block-math-placeholder">
              <span className="mote-block-math-sigma" aria-hidden="true">
                ∑
              </span>
              <span>点击输入块级 LaTeX 公式</span>
            </div>
          ) : displayRendered.error ? (
            <div className="mote-block-math-error-box">
              <code className="mote-block-math-raw">{latex}</code>
              <span className="mote-math-error-hint">语法提示：{displayRendered.error}</span>
            </div>
          ) : (
            <div
              className="mote-block-math-katex"
              dangerouslySetInnerHTML={{ __html: displayRendered.html }}
            />
          )}

          {editor.isEditable && (
            <span className="mote-block-math-edit-badge" aria-hidden="true">
              编辑
            </span>
          )}
        </div>
      )}
    </NodeViewWrapper>
  );
}

export const BlockMath = Node.create<Record<string, never>, MathStorage>({
  name: 'blockMath',
  group: 'block',
  atom: true,
  selectable: true,

  addStorage(): MathStorage {
    return {
      autoOpenNext: false,
    };
  },

  addAttributes() {
    return {
      latex: {
        default: '',
        parseHTML: (el) => el.getAttribute('data-latex') ?? el.textContent ?? '',
        renderHTML: (attrs) => ({
          'data-latex': typeof attrs.latex === 'string' ? attrs.latex : '',
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="blockMath"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'blockMath',
        class: 'mote-block-math',
      }),
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(BlockMathNodeView);
  },

  addInputRules() {
    const editor = this.editor;
    return [
      new InputRule({
        find: /^\$\$\s$/,
        handler: ({ state, range }) => {
          if (isEditorComposing(editor)) return null;
          const $start = state.doc.resolve(range.from);
          if ($start.parent.type.name !== 'paragraph') return null;

          const blockStart = $start.before($start.depth);
          const blockEnd = $start.after($start.depth);
          this.storage.autoOpenNext = true;
          state.tr.replaceWith(blockStart, blockEnd, this.type.create({ latex: '' }));
        },
      }),
      new InputRule({
        find: /^\$\$([^$\n]+)\$\$$/,
        handler: ({ state, range, match }) => {
          if (isEditorComposing(editor)) return null;
          const latex = match[1]?.trim();
          if (!latex) return null;
          const $start = state.doc.resolve(range.from);
          if ($start.parent.type.name !== 'paragraph') return null;

          const blockStart = $start.before($start.depth);
          const blockEnd = $start.after($start.depth);
          this.storage.autoOpenNext = false;
          state.tr.replaceWith(blockStart, blockEnd, this.type.create({ latex }));
        },
      }),
    ];
  },

  addKeyboardShortcuts() {
    return {
      Enter: () => {
        if (isEditorComposing(this.editor)) return false;
        const { state, view } = this.editor;
        const { selection } = state;
        if (!selection.empty) return false;
        const { $from } = selection;
        if ($from.parent.type.name !== 'paragraph') return false;
        if ($from.parent.textContent.trim() !== '$$') return false;

        const blockStart = $from.before($from.depth);
        const blockEnd = $from.after($from.depth);
        this.storage.autoOpenNext = true;
        const tr = state.tr.replaceWith(blockStart, blockEnd, this.type.create({ latex: '' }));
        view.dispatch(tr.scrollIntoView());
        return true;
      },
    };
  },
});

export function createMathExtensions() {
  return [InlineMath, BlockMath];
}

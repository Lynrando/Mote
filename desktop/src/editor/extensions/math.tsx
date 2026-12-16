import React, { useEffect, useRef, useState } from 'react';
import { InputRule, Node, mergeAttributes, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';
import { useRenderedLatex } from '../../utils/katex';
import { modKey } from '../../utils/format';

function InlineMathView({ node, updateAttributes, editor }: NodeViewProps) {
  const latex = String(node.attrs.latex ?? '');
  const [editing, setEditing] = useState(!latex);
  const [draft, setDraft] = useState(latex);
  const cancelledRef = useRef(false);
  const { html, err } = useRenderedLatex(editing ? draft : latex, false);

  const commit = () => {
    if (cancelledRef.current) {
      cancelledRef.current = false;
      return;
    }
    updateAttributes({ latex: draft.trim() });
    setEditing(false);
  };

  if (editing && editor.isEditable) {
    return (
      <NodeViewWrapper as="span" className="relative inline-flex items-center rounded bg-[var(--mote-accent-soft)] px-1.5 py-0.5 align-baseline">
        <input
          autoFocus
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              commit();
            } else if (e.key === 'Escape') {
              e.preventDefault();
              e.stopPropagation();
              cancelledRef.current = true;
              setDraft(latex);
              setEditing(false);
            }
          }}
          placeholder="E = mc^2"
          className="w-36 bg-transparent font-mono text-xs outline-none"
        />
        {err && (
          <span
            contentEditable={false}
            className="mote-glass pointer-events-none absolute left-0 top-full z-40 mt-1 max-w-xs truncate rounded-md border border-red-500/35 px-2 py-0.5 font-mono text-[10px] text-red-500 shadow"
          >
            {err}
          </span>
        )}
      </NodeViewWrapper>
    );
  }

  return (
    <NodeViewWrapper
      as="span"
      onClick={() => {
        if (editor.isEditable) {
          cancelledRef.current = false;
          setDraft(latex);
          setEditing(true);
        }
      }}
      title={err ? `Math error: ${err}` : 'Click to edit inline equation'}
      className={`mx-0.5 inline-block cursor-pointer rounded px-1 hover:bg-[var(--mote-accent-soft)] ${
        err ? 'border border-red-500/40 bg-red-500/8 text-red-500' : ''
      }`}
    >
      {html ? (
        <span dangerouslySetInnerHTML={{ __html: html }} />
      ) : err ? (
        <span className="font-mono text-xs text-red-500">{latex} (syntax error)</span>
      ) : (
        <span className="font-mono text-xs text-[var(--mote-muted)]">{latex || 'fx'}</span>
      )}
    </NodeViewWrapper>
  );
}

function BlockMathView({ node, updateAttributes, editor }: NodeViewProps) {
  const latex = String(node.attrs.latex ?? '');
  const [editing, setEditing] = useState(!latex);
  const [draft, setDraft] = useState(latex);
  const cancelledRef = useRef(false);
  const { html, err } = useRenderedLatex(editing ? draft : latex, true);

  const commit = () => {
    if (cancelledRef.current) {
      cancelledRef.current = false;
      return;
    }
    updateAttributes({ latex: draft.trim() });
    setEditing(false);
  };

  const cancel = () => {
    cancelledRef.current = true;
    setDraft(latex);
    setEditing(false);
  };

  const isEditing = editing && editor.isEditable;

  return (
    <NodeViewWrapper
      className={`my-3 transition-colors ${
        isEditing
          ? 'mote-card rounded-[18px] !border-[var(--mote-accent)]/35 px-4 py-3 ring-2 ring-[var(--mote-accent)]/10'
          : 'rounded-xl border border-transparent p-3 hover:border-[var(--mote-border)]'
      }`}
      contentEditable={false}
    >
      {isEditing ? (
        <div data-testid="block-math-editor">
          {/* Unified single-surface header: badge left, actions right */}
          <div className="mb-2 flex h-[24px] items-center justify-between gap-2">
            <span className="inline-flex items-center rounded-full bg-[var(--mote-wash-subtle)] px-2 py-0.5 font-mono text-[10.5px] font-medium text-[var(--mote-muted)]">
              LaTeX
            </span>
            <div className="flex items-center gap-1">
              <button
                type="button"
                title="Cancel editing (Esc)"
                onMouseDown={(e) => e.preventDefault()}
                onClick={cancel}
                className="inline-flex h-[24px] items-center rounded-full px-2.5 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                title={`Done (${modKey('CmdOrCtrl+↵')})`}
                onMouseDown={(e) => e.preventDefault()}
                onClick={commit}
                className="inline-flex h-[24px] items-center gap-1 rounded-full bg-[var(--mote-accent)] px-2.5 text-[11.5px] font-medium text-white hover:opacity-92 cursor-pointer"
              >
                <span>Done</span>
                <span className="text-[10px] opacity-80">{modKey('CmdOrCtrl+↵')}</span>
              </button>
            </div>
          </div>

          <textarea
            autoFocus
            rows={2}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onBlur={commit}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                e.preventDefault();
                commit();
              } else if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                cancel();
              }
            }}
            placeholder="\\int_0^\\infty e^{-x^2} dx = \\frac{\\sqrt{\\pi}}{2}"
            className="w-full resize-none bg-transparent p-0 font-mono text-[13px] leading-[1.6] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/55"
          />

          {(err || html) && (
            <div className="mt-2.5 border-t border-[var(--mote-border)]/70 pt-2.5">
              {err ? (
                <div className="rounded-lg bg-red-500/8 px-2.5 py-1.5 font-mono text-xs text-red-500">
                  {err}
                </div>
              ) : (
                <div className="overflow-x-auto py-1 text-center" dangerouslySetInnerHTML={{ __html: html }} />
              )}
            </div>
          )}
        </div>
      ) : (
        <div
          onClick={() => {
            if (editor.isEditable) {
              cancelledRef.current = false;
              setDraft(latex);
              setEditing(true);
            }
          }}
          className="cursor-pointer overflow-x-auto py-1 text-center"
        >
          {html ? (
            <div dangerouslySetInnerHTML={{ __html: html }} />
          ) : err ? (
            <div className="rounded-lg border border-red-500/35 bg-red-500/8 px-3 py-2 font-mono text-xs text-red-500">
              Math error: {err}
            </div>
          ) : (
            <div className="font-mono text-sm text-[var(--mote-muted)]">
              {latex || 'Click to edit equation'}
            </div>
          )}
        </div>
      )}
    </NodeViewWrapper>
  );
}

export const InlineMathExtension = Node.create({
  name: 'inlineMath',
  group: 'inline',
  inline: true,
  atom: true,

  addAttributes() {
    return { latex: { default: '' } };
  },

  parseHTML() {
    return [{ tag: 'span[data-inline-math]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['span', mergeAttributes(HTMLAttributes, { 'data-inline-math': 'true' })];
  },

  addInputRules() {
    return [
      new InputRule({
        find: /(?:^|[^$\\])\$([^$\n]+?)\$$/,
        handler: ({ state, range, match }) => {
          const expr = (match[1] || '').trim();
          if (!expr) return;
          const full = match[0];
          const prefixLen = full.startsWith('$') ? 0 : 1;
          const start = range.from + prefixLen;
          const end = range.to;
          const node = this.type.create({ latex: expr });
          state.tr.replaceWith(start, end, node);
        },
      }),
    ];
  },

  addKeyboardShortcuts() {
    return {
      'Mod-Shift-e': () => {
        const { from, to, empty } = this.editor.state.selection;
        const selected = empty ? '' : this.editor.state.doc.textBetween(from, to, ' ').trim();
        return this.editor
          .chain()
          .focus()
          .deleteRange({ from, to })
          .insertContent({ type: 'inlineMath', attrs: { latex: selected } })
          .run();
      },
    };
  },

  addNodeView() {
    return ReactNodeViewRenderer(InlineMathView);
  },
});

export const BlockMathExtension = Node.create({
  name: 'blockMath',
  group: 'block',
  atom: true,

  addAttributes() {
    return { latex: { default: '' } };
  },

  parseHTML() {
    return [{ tag: 'div[data-block-math]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-block-math': 'true' })];
  },

  addInputRules() {
    return [
      new InputRule({
        find: /^\$\$\s$/,
        handler: ({ state, range }) => {
          const $from = state.doc.resolve(range.from);
          const blockStart = $from.before($from.depth);
          const blockEnd = $from.after($from.depth);
          state.tr.replaceWith(blockStart, blockEnd, this.type.create({ latex: '' }));
        },
      }),
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(BlockMathView);
  },
});

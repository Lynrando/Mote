import React, { useEffect, useRef, useState } from 'react';
import { InputRule, Node, mergeAttributes, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';

let katexLoader: Promise<typeof import('katex')> | null = null;
let katexModule: (typeof import('katex')) | null = null;
const katexHtmlCache = new Map<string, { html: string; err: string | null }>();
const MAX_KATEX_CACHE = 256;

function loadKatex(): Promise<typeof import('katex')> {
  if (!katexLoader) {
    katexLoader = Promise.all([
      import('katex'),
      import('katex/dist/katex.min.css'),
    ]).then(([mod]) => {
      katexModule = mod;
      return mod;
    });
  }
  return katexLoader;
}

function renderLatexSync(latex: string, displayMode: boolean): { html: string; err: string | null } | null {
  const key = `${displayMode ? 'D' : 'I'}:${latex}`;
  const cached = katexHtmlCache.get(key);
  if (cached !== undefined) return cached;
  if (!katexModule) return null;
  const katex = katexModule.default ?? katexModule;
  let result: { html: string; err: string | null };
  try {
    const html = katex.renderToString(latex, {
      displayMode,
      throwOnError: true,
      strict: false,
    });
    result = { html, err: null };
  } catch (e) {
    result = { html: '', err: e instanceof Error ? e.message.replace(/^KaTeX parse error:\s*/i, '') : String(e) };
  }
  if (katexHtmlCache.size >= MAX_KATEX_CACHE) {
    const firstKey = katexHtmlCache.keys().next().value;
    if (firstKey !== undefined) katexHtmlCache.delete(firstKey);
  }
  katexHtmlCache.set(key, result);
  return result;
}

function useRenderedLatex(latex: string, displayMode: boolean): { html: string; err: string | null } {
  const [state, setState] = useState<{ html: string; err: string | null }>(() => {
    if (!latex.trim()) return { html: '', err: null };
    return renderLatexSync(latex, displayMode) ?? { html: '', err: null };
  });

  useEffect(() => {
    let active = true;
    if (!latex.trim()) {
      setState({ html: '', err: null });
      return;
    }
    const sync = renderLatexSync(latex, displayMode);
    if (sync !== null) {
      setState(sync);
      return;
    }
    void loadKatex().then(() => {
      if (!active) return;
      const res = renderLatexSync(latex, displayMode);
      if (res) setState(res);
    });
    return () => {
      active = false;
    };
  }, [latex, displayMode]);

  return state;
}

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

  return (
    <NodeViewWrapper className="my-3 rounded-xl border border-transparent p-3 transition-colors hover:border-[var(--mote-border)]" contentEditable={false}>
      {editing && editor.isEditable ? (
        <div className="space-y-2">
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
                cancelledRef.current = true;
                setDraft(latex);
                setEditing(false);
              }
            }}
            placeholder="\\int_0^\\infty e^{-x^2} dx = \\frac{\\sqrt{\\pi}}{2}"
            className="w-full rounded-lg border border-[var(--mote-border-strong)] bg-[var(--mote-card)] p-2 font-mono text-xs outline-none focus:border-[var(--mote-accent)]"
          />
          <div className="flex items-center justify-between text-xs text-[var(--mote-muted)]">
            <span>LaTeX block equation (⌘↵ or click outside to save · Esc cancels)</span>
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={commit}
              className="rounded-md bg-[var(--mote-accent)] px-2.5 py-1 text-xs font-medium text-white cursor-pointer"
            >
              Done
            </button>
          </div>
          {err ? (
            <div className="rounded-lg border border-red-500/35 bg-red-500/8 px-3 py-1.5 font-mono text-xs text-red-500">
              KaTeX error: {err}
            </div>
          ) : html ? (
            <div className="overflow-x-auto py-2 text-center" dangerouslySetInnerHTML={{ __html: html }} />
          ) : null}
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

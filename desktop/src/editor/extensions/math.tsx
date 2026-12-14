import React, { useEffect, useState } from 'react';
import { Node, mergeAttributes, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';

let katexLoader: Promise<typeof import('katex')> | null = null;
let katexModule: (typeof import('katex')) | null = null;
const katexHtmlCache = new Map<string, string>();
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

function renderLatexSync(latex: string, displayMode: boolean): string | null {
  const key = `${displayMode ? 'D' : 'I'}:${latex}`;
  const cached = katexHtmlCache.get(key);
  if (cached !== undefined) return cached;
  if (!katexModule) return null;
  const katex = katexModule.default ?? katexModule;
  const html = katex.renderToString(latex, {
    displayMode,
    throwOnError: false,
    strict: false,
  });
  if (katexHtmlCache.size >= MAX_KATEX_CACHE) {
    const firstKey = katexHtmlCache.keys().next().value;
    if (firstKey !== undefined) katexHtmlCache.delete(firstKey);
  }
  katexHtmlCache.set(key, html);
  return html;
}

function useRenderedLatex(latex: string, displayMode: boolean): { html: string; err: string | null } {
  const [state, setState] = useState<{ html: string; err: string | null }>(() => {
    if (!latex.trim()) return { html: '', err: null };
    try {
      const syncHtml = renderLatexSync(latex, displayMode);
      return { html: syncHtml ?? '', err: null };
    } catch (e) {
      return { html: '', err: e instanceof Error ? e.message : String(e) };
    }
  });

  useEffect(() => {
    let active = true;
    if (!latex.trim()) {
      setState({ html: '', err: null });
      return;
    }
    try {
      const syncHtml = renderLatexSync(latex, displayMode);
      if (syncHtml !== null) {
        setState({ html: syncHtml, err: null });
        return;
      }
    } catch (e) {
      setState({ html: '', err: e instanceof Error ? e.message : String(e) });
      return;
    }
    void loadKatex().then(() => {
      if (!active) return;
      try {
        const html = renderLatexSync(latex, displayMode) ?? '';
        setState({ html, err: null });
      } catch (e) {
        setState({ html: '', err: e instanceof Error ? e.message : String(e) });
      }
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
  const { html } = useRenderedLatex(latex, false);

  const commit = () => {
    updateAttributes({ latex: draft.trim() });
    setEditing(false);
  };

  if (editing && editor.isEditable) {
    return (
      <NodeViewWrapper as="span" className="inline-flex items-center rounded bg-[var(--mote-accent-soft)] px-1.5 py-0.5 align-baseline">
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
              setDraft(latex);
              setEditing(false);
            }
          }}
          placeholder="E = mc^2"
          className="w-36 bg-transparent font-mono text-xs outline-none"
        />
      </NodeViewWrapper>
    );
  }

  return (
    <NodeViewWrapper
      as="span"
      onClick={() => {
        if (editor.isEditable) {
          setDraft(latex);
          setEditing(true);
        }
      }}
      className="mx-0.5 inline-block cursor-pointer rounded px-1 hover:bg-[var(--mote-accent-soft)]"
    >
      {html ? (
        <span dangerouslySetInnerHTML={{ __html: html }} />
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
  const { html, err } = useRenderedLatex(editing ? draft : latex, true);

  const commit = () => {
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
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                e.preventDefault();
                commit();
              } else if (e.key === 'Escape') {
                e.preventDefault();
                setDraft(latex);
                setEditing(false);
              }
            }}
            placeholder="\\int_0^\\infty e^{-x^2} dx = \\frac{\\sqrt{\\pi}}{2}"
            className="w-full rounded-lg border border-[var(--mote-border-strong)] bg-[var(--mote-card)] p-2 font-mono text-xs outline-none focus:border-[var(--mote-accent)]"
          />
          <div className="flex items-center justify-between text-xs text-[var(--mote-muted)]">
            <span>LaTeX block equation (⌘↵ to save)</span>
            <button
              type="button"
              onClick={commit}
              className="rounded-md bg-[var(--mote-accent)] px-2.5 py-1 text-xs font-medium text-white cursor-pointer"
            >
              Done
            </button>
          </div>
          {html && (
            <div className="overflow-x-auto py-2 text-center" dangerouslySetInnerHTML={{ __html: html }} />
          )}
        </div>
      ) : (
        <div
          onClick={() => {
            if (editor.isEditable) {
              setDraft(latex);
              setEditing(true);
            }
          }}
          className="cursor-pointer overflow-x-auto py-1 text-center"
        >
          {html ? (
            <div dangerouslySetInnerHTML={{ __html: html }} />
          ) : (
            <div className="font-mono text-sm text-[var(--mote-muted)]">
              {err ? `Math error: ${err}` : latex || 'Click to edit equation'}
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

  addNodeView() {
    return ReactNodeViewRenderer(BlockMathView);
  },
});

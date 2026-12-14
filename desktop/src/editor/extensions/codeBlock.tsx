import React, { useEffect, useId, useState } from 'react';
import CodeBlockLowlight from '@tiptap/extension-code-block-lowlight';
import { NodeViewContent, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';
import { common, createLowlight } from 'lowlight';
import { Check, Code, Copy, Eye, Shapes, WrapText } from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';

// Only register common 37 languages (saves ~1.2 MB vs lowlight/all!)
const lowlight = createLowlight(common);

const LANGUAGES = [
  'plaintext', 'typescript', 'javascript', 'go', 'python', 'rust', 'bash', 'json',
  'yaml', 'sql', 'markdown', 'html', 'css', 'c', 'cpp', 'java', 'swift', 'mermaid',
];

let mermaidInitDone = false;
let mermaidPromise: Promise<typeof import('mermaid')> | null = null;
function loadMermaid(dark: boolean): Promise<typeof import('mermaid')> {
  if (!mermaidPromise) {
    mermaidPromise = import('mermaid');
  }
  return mermaidPromise.then((m) => {
    const api = m.default ?? m;
    api.initialize({
      startOnLoad: false,
      theme: dark ? 'dark' : 'default',
      securityLevel: 'strict',
    });
    mermaidInitDone = true;
    return m;
  });
}

function CodeBlockNodeView({ node, updateAttributes }: NodeViewProps) {
  const { api, isDark, navigate, pushToast, updatePrefs } = useWorkspace();
  const language = String(node.attrs.language || 'plaintext');
  const isMermaid = language.toLowerCase() === 'mermaid';
  const [softWrap, setSoftWrap] = useState(true);
  const [copied, setCopied] = useState(false);
  const [showSource, setShowSource] = useState(false);
  const [svgHtml, setSvgHtml] = useState('');
  const [mmErr, setMmErr] = useState<string | null>(null);
  const diagramId = useId().replace(/:/g, '');
  const codeText = node.textContent;

  useEffect(() => {
    if (!isMermaid || !codeText.trim()) {
      setSvgHtml('');
      setMmErr(null);
      return;
    }
    let cancelled = false;
    const timer = setTimeout(() => {
      void loadMermaid(isDark)
        .then(async (mod) => {
          const m = mod.default ?? mod;
          const res = await m.render(`mm_${diagramId}_${Date.now()}`, codeText);
          if (!cancelled) {
            setSvgHtml(res.svg);
            setMmErr(null);
          }
        })
        .catch((err) => {
          if (!cancelled) {
            setMmErr(err instanceof Error ? err.message : String(err));
          }
        });
    }, mermaidInitDone ? 120 : 20);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [isMermaid, codeText, isDark, diagramId]);

  const handleCopy = () => {
    void navigator.clipboard.writeText(codeText);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  const handleConvertToCanvas = async () => {
    try {
      const created = await api.whiteboardFromMermaid({ title: 'Mermaid Diagram', code: codeText });
      pushToast({ kind: 'success', message: 'Converted diagram to editable Canvas' });
      navigate({ kind: 'whiteboard', whiteboardId: created.id });
    } catch (err) {
      pushToast({ kind: 'error', message: `Convert failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  return (
    <NodeViewWrapper className="group relative my-3 overflow-hidden rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)]">
      <div
        contentEditable={false}
        className="flex items-center justify-between border-b border-[var(--mote-border)] px-3 py-1.5 text-xs text-[var(--mote-muted)]"
      >
        <select
          value={language}
          onChange={(e) => {
            const next = e.target.value;
            updateAttributes({ language: next });
            if (next !== 'mermaid' && next !== 'plaintext') {
              void updatePrefs({ last_code_language: next });
            }
          }}
          className="rounded bg-transparent text-xs font-medium text-[var(--mote-muted)] outline-none hover:text-[var(--mote-fg)] cursor-pointer"
        >
          {LANGUAGES.map((l) => (
            <option key={l} value={l}>
              {l}
            </option>
          ))}
        </select>

        <div className="flex items-center gap-1">
          {isMermaid && (
            <>
              <button
                type="button"
                onClick={() => setShowSource((v) => !v)}
                className="inline-flex items-center gap-1 rounded px-2 py-0.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                {showSource ? <Eye className="h-3.5 w-3.5" /> : <Code className="h-3.5 w-3.5" />}
                {showSource ? 'Preview' : 'Source'}
              </button>
              <button
                type="button"
                onClick={() => void handleConvertToCanvas()}
                title="Open in editable Canvas"
                className="inline-flex items-center gap-1 rounded px-2 py-0.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Shapes className="h-3.5 w-3.5" />
                Canvas
              </button>
            </>
          )}
          {!isMermaid && (
            <button
              type="button"
              onClick={() => setSoftWrap((v) => !v)}
              title="Toggle soft wrap"
              className={`rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${softWrap ? 'text-[var(--mote-accent)]' : ''}`}
            >
              <WrapText className="h-3.5 w-3.5" />
            </button>
          )}
          <button
            type="button"
            onClick={handleCopy}
            title="Copy code"
            className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            {copied ? <Check className="h-3.5 w-3.5 text-emerald-500" /> : <Copy className="h-3.5 w-3.5" />}
          </button>
        </div>
      </div>

      {isMermaid && !showSource && (
        <div contentEditable={false} className="overflow-x-auto p-4 text-center">
          {mmErr ? (
            <div className="text-left font-mono text-xs text-red-500">{mmErr}</div>
          ) : svgHtml ? (
            <div className="inline-block max-w-full" dangerouslySetInnerHTML={{ __html: svgHtml }} />
          ) : (
            <div className="text-xs text-[var(--mote-muted)]">Rendering Mermaid diagram…</div>
          )}
        </div>
      )}

      <pre
        className={`m-0 overflow-x-auto p-3.5 font-mono text-[13px] leading-relaxed ${
          softWrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre'
        } ${isMermaid && !showSource ? 'hidden' : 'block'}`}
      >
        <NodeViewContent />
      </pre>
    </NodeViewWrapper>
  );
}

export const MoteCodeBlockExtension = CodeBlockLowlight.extend({
  addNodeView() {
    return ReactNodeViewRenderer(CodeBlockNodeView);
  },
}).configure({
  lowlight,
  defaultLanguage: 'plaintext',
});

import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import CodeBlockLowlight from '@tiptap/extension-code-block-lowlight';
import { TextSelection } from '@tiptap/pm/state';
import {
  NodeViewContent,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  type ReactNodeViewProps,
} from '@tiptap/react';
import { common, createLowlight } from 'lowlight';
import { Check, Code2, Columns2, Copy, Eye, Maximize2, X } from 'lucide-react';
import { getImeGuardStorage, isEditorComposing } from './imeGuard';

export const moteLowlight = createLowlight(common);

export const CODE_LANGUAGES: readonly { value: string; label: string }[] = [
  { value: 'plaintext', label: '纯文本' },
  { value: 'mermaid', label: 'Mermaid' },
  { value: 'typescript', label: 'TypeScript' },
  { value: 'javascript', label: 'JavaScript' },
  { value: 'go', label: 'Go' },
  { value: 'python', label: 'Python' },
  { value: 'rust', label: 'Rust' },
  { value: 'bash', label: 'Bash / Shell' },
  { value: 'json', label: 'JSON' },
  { value: 'sql', label: 'SQL' },
  { value: 'html', label: 'HTML / XML' },
  { value: 'css', label: 'CSS' },
  { value: 'yaml', label: 'YAML' },
  { value: 'markdown', label: 'Markdown' },
  { value: 'c', label: 'C' },
  { value: 'cpp', label: 'C++' },
  { value: 'csharp', label: 'C#' },
  { value: 'java', label: 'Java' },
  { value: 'diff', label: 'Diff' },
] as const;

const CODE_LANGUAGE_ALIASES: Record<string, string> = {
  ts: 'typescript',
  js: 'javascript',
  py: 'python',
  sh: 'bash',
  shell: 'bash',
  zsh: 'bash',
  yml: 'yaml',
  md: 'markdown',
  rs: 'rust',
  'c++': 'cpp',
  cs: 'csharp',
  mmd: 'mermaid',
};

export function normalizeCodeLanguage(raw: unknown): string {
  if (typeof raw !== 'string') return 'plaintext';
  const norm = raw.trim().toLowerCase();
  if (!norm) return 'plaintext';
  return CODE_LANGUAGE_ALIASES[norm] ?? norm;
}

type MermaidViewMode = 'preview' | 'split' | 'code';

let mermaidRenderCounter = 0;
let mermaidRenderQueue: Promise<unknown> = Promise.resolve();

function detectDarkTheme(): boolean {
  if (typeof document === 'undefined') return false;
  const root = document.documentElement;
  return (
    root.classList.contains('dark') ||
    root.getAttribute('data-theme') === 'dark' ||
    Boolean(document.body?.classList.contains('dark'))
  );
}

/**
 * Per W3C SVG 2, real browsers expose `getBBox` on `SVGGraphicsElement.prototype`
 * (and `SVGSVGElement.prototype`), NOT `SVGElement.prototype`.
 */
export function isMermaidSvgSupported(): boolean {
  if (typeof navigator === 'undefined') return false;
  if (/jsdom/i.test(navigator.userAgent ?? '')) return false;
  if (
    typeof SVGGraphicsElement !== 'undefined' &&
    typeof SVGGraphicsElement.prototype?.getBBox === 'function'
  ) {
    return true;
  }
  if (
    typeof SVGSVGElement !== 'undefined' &&
    typeof SVGSVGElement.prototype?.getBBox === 'function'
  ) {
    return true;
  }
  return false;
}

function enqueueMermaidRender<T>(task: () => Promise<T>): Promise<T> {
  const next = mermaidRenderQueue.then(task, task);
  mermaidRenderQueue = next.catch(() => {
    // Keep queue alive after a syntax error
  });
  return next;
}

function cleanupMermaidTempDom(renderId: string): void {
  if (typeof document === 'undefined') return;
  for (const id of [renderId, `d${renderId}`]) {
    const stray = document.getElementById(id);
    if (stray && stray.parentNode === document.body) {
      stray.remove();
    }
  }
}

interface MermaidRenderState {
  svg: string;
  error: string | null;
  unsupported: boolean;
  loading: boolean;
}

function useMermaidDiagram(source: string, enabled: boolean, isDark: boolean): MermaidRenderState {
  const [state, setState] = useState<MermaidRenderState>({
    svg: '',
    error: null,
    unsupported: false,
    loading: false,
  });

  useEffect(() => {
    if (!enabled) return;
    const trimmed = source.trim();
    if (!trimmed) {
      setState({ svg: '', error: null, unsupported: false, loading: false });
      return;
    }

    if (!isMermaidSvgSupported()) {
      setState({ svg: '', error: null, unsupported: true, loading: false });
      return;
    }

    let cancelled = false;
    setState((prev) => ({ ...prev, loading: true, unsupported: false }));

    const timer = setTimeout(() => {
      void enqueueMermaidRender(async () => {
        if (cancelled) return;
        const renderId = `mote-mmd-${++mermaidRenderCounter}`;
        try {
          const mod = await import('mermaid');
          const mermaid = mod.default;
          mermaid.initialize({
            startOnLoad: false,
            securityLevel: 'strict',
            theme: isDark ? 'dark' : 'default',
            suppressErrorRendering: true,
            fontFamily:
              '-apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Noto Sans SC", system-ui, sans-serif',
          });
          const { svg } = await mermaid.render(renderId, trimmed);
          if (!cancelled) {
            setState({ svg, error: null, unsupported: false, loading: false });
          }
        } catch (err) {
          if (!cancelled) {
            const msg =
              err instanceof Error && err.message
                ? err.message.split('\n')[0] || 'Mermaid 语法有误'
                : 'Mermaid 语法有误';
            setState({ svg: '', error: msg, unsupported: false, loading: false });
          }
        } finally {
          cleanupMermaidTempDom(renderId);
        }
      });
    }, 160);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [source, enabled, isDark]);

  return state;
}

function useDocumentDarkTheme(): boolean {
  const [isDark, setIsDark] = useState<boolean>(detectDarkTheme);

  useEffect(() => {
    if (typeof document === 'undefined' || typeof MutationObserver === 'undefined') return;
    const root = document.documentElement;
    const sync = () => setIsDark(detectDarkTheme());
    sync();
    const observer = new MutationObserver(sync);
    observer.observe(root, {
      attributes: true,
      attributeFilter: ['class', 'data-theme'],
    });
    return () => observer.disconnect();
  }, []);

  return isDark;
}

function MermaidLightbox({
  svg,
  onClose,
}: {
  svg: string;
  onClose: () => void;
}) {
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [onClose]);

  if (typeof document === 'undefined') return null;

  return createPortal(
    <div
      className="mote-lightbox-backdrop mote-mermaid-lightbox"
      role="dialog"
      aria-modal="true"
      aria-label="Mermaid 图表放大预览"
      onClick={onClose}
    >
      <div className="mote-lightbox-toolbar" onClick={(e) => e.stopPropagation()}>
        <button
          type="button"
          className="mote-lightbox-btn"
          aria-label="关闭图表预览"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>
      <div
        className="mote-mermaid-lightbox-stage"
        onClick={(e) => e.stopPropagation()}
        dangerouslySetInnerHTML={{ __html: svg }}
      />
    </div>,
    document.body,
  );
}

function CodeBlockNodeView({ node, updateAttributes, editor }: ReactNodeViewProps) {
  const language = normalizeCodeLanguage(node.attrs.language);
  const isMermaid = language === 'mermaid';
  const codeText = node.textContent;
  const [copied, setCopied] = useState(false);
  const [mermaidMode, setMermaidMode] = useState<MermaidViewMode>(() =>
    codeText.trim().length > 0 ? 'preview' : 'split',
  );
  const [zoomed, setZoomed] = useState(false);
  const prevLanguageRef = useRef(language);
  const isDark = useDocumentDarkTheme();

  // When switching an existing block into mermaid language, show preview if non-empty else split
  useEffect(() => {
    if (prevLanguageRef.current !== language) {
      prevLanguageRef.current = language;
      if (language === 'mermaid') {
        setMermaidMode(codeText.trim().length > 0 ? 'preview' : 'split');
      }
    }
  }, [language, codeText]);

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 1600);
    return () => clearTimeout(timer);
  }, [copied]);

  useEffect(() => {
    if (!zoomed) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;
    return () => {
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
    };
  }, [zoomed, editor]);

  const effectiveMermaidMode: MermaidViewMode = !editor.isEditable
    ? codeText.trim().length > 0
      ? 'preview'
      : 'code'
    : mermaidMode;

  const shouldRenderMermaid = isMermaid && effectiveMermaidMode !== 'code';
  const mermaidState = useMermaidDiagram(codeText, shouldRenderMermaid, isDark);

  const handleCopy = () => {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(codeText).catch(() => {
        // Fallback silently if clipboard unavailable
      });
    }
    setCopied(true);
  };

  const hideCodePane = isMermaid && effectiveMermaidMode === 'preview';
  const showPreviewPane = isMermaid && effectiveMermaidMode !== 'code';
  const isSplitMode = isMermaid && effectiveMermaidMode === 'split';

  return (
    <NodeViewWrapper
      className={`mote-code-block ${isMermaid ? 'mote-code-block--mermaid' : ''}`}
      data-language={language}
      data-mermaid-mode={isMermaid ? effectiveMermaidMode : undefined}
    >
      <div className="mote-code-header" contentEditable={false}>
        <div className="mote-code-header-left">
          <select
            className="mote-code-lang-select"
            aria-label="选择代码语言"
            value={CODE_LANGUAGES.some((l) => l.value === language) ? language : 'plaintext'}
            disabled={!editor.isEditable}
            onChange={(e) => updateAttributes({ language: e.target.value })}
          >
            {CODE_LANGUAGES.map((lang) => (
              <option key={lang.value} value={lang.value}>
                {lang.label}
              </option>
            ))}
          </select>

          {isMermaid && editor.isEditable && (
            <div
              className="mote-mermaid-segmented"
              role="tablist"
              aria-label="Mermaid 视图模式"
            >
              <button
                type="button"
                role="tab"
                aria-selected={effectiveMermaidMode === 'preview'}
                className={`mote-mermaid-seg-btn ${
                  effectiveMermaidMode === 'preview' ? 'is-active' : ''
                }`}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setMermaidMode('preview')}
              >
                <Eye size={12} strokeWidth={2} />
                <span>预览</span>
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={effectiveMermaidMode === 'split'}
                className={`mote-mermaid-seg-btn ${
                  effectiveMermaidMode === 'split' ? 'is-active' : ''
                }`}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setMermaidMode('split')}
              >
                <Columns2 size={12} strokeWidth={2} />
                <span>分栏</span>
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={effectiveMermaidMode === 'code'}
                className={`mote-mermaid-seg-btn ${
                  effectiveMermaidMode === 'code' ? 'is-active' : ''
                }`}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setMermaidMode('code')}
              >
                <Code2 size={12} strokeWidth={2} />
                <span>代码</span>
              </button>
            </div>
          )}
        </div>

        <div className="mote-code-actions">
          <span className="mote-code-hint" aria-hidden="true">
            ⌘↵ 跳出
          </span>
          <button
            type="button"
            className={`mote-code-copy-btn ${copied ? 'is-copied' : ''}`}
            aria-label="复制代码"
            onMouseDown={(e) => e.preventDefault()}
            onClick={handleCopy}
          >
            {copied ? <Check size={13} strokeWidth={2.2} /> : <Copy size={13} strokeWidth={1.9} />}
            <span>{copied ? '已复制' : '复制'}</span>
          </button>
        </div>
      </div>

      <div className={`mote-code-body ${isSplitMode ? 'is-split' : ''}`}>
        {/* Keep NodeViewContent mounted at all times so ProseMirror contentDOM stays valid */}
        <pre className={`mote-code-pre ${hideCodePane ? 'is-hidden' : ''}`}>
          <NodeViewContent<'code'> as="code" className={`hljs language-${language}`} />
        </pre>

        {showPreviewPane && (
          <div
            className="mote-mermaid-preview-pane"
            contentEditable={false}
            data-testid="mermaid-preview-pane"
          >
            {!codeText.trim() ? (
              <div className="mote-mermaid-empty">
                输入 Mermaid 语法（如 <code>graph LR; A--&gt;B</code>）实时预览图表
              </div>
            ) : mermaidState.unsupported ? (
              <div className="mote-mermaid-fallback" role="status">
                <span className="mote-mermaid-fallback-title">Mermaid 图表预览</span>
                <pre className="mote-mermaid-fallback-code">{codeText}</pre>
              </div>
            ) : mermaidState.error ? (
              <div className="mote-mermaid-error" role="alert">
                <span className="mote-mermaid-error-title">图表语法有误</span>
                <span className="mote-mermaid-error-msg">{mermaidState.error}</span>
              </div>
            ) : mermaidState.svg ? (
              <div className="mote-mermaid-svg-wrap">
                <div
                  className="mote-mermaid-svg-canvas"
                  role="button"
                  tabIndex={0}
                  aria-label="点击放大查看 Mermaid 图表"
                  onClick={() => setZoomed(true)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      setZoomed(true);
                    }
                  }}
                  dangerouslySetInnerHTML={{ __html: mermaidState.svg }}
                />
                <button
                  type="button"
                  className="mote-mermaid-zoom-btn"
                  aria-label="放大图表"
                  title="放大查看"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => setZoomed(true)}
                >
                  <Maximize2 size={13} />
                </button>
              </div>
            ) : (
              <div className="mote-mermaid-loading">渲染图表中…</div>
            )}
          </div>
        )}
      </div>

      {zoomed && mermaidState.svg && (
        <MermaidLightbox svg={mermaidState.svg} onClose={() => setZoomed(false)} />
      )}
    </NodeViewWrapper>
  );
}

export const MoteCodeBlock = CodeBlockLowlight.extend({
  addNodeView() {
    return ReactNodeViewRenderer(CodeBlockNodeView);
  },

  addKeyboardShortcuts() {
    const parentShortcuts = this.parent?.() ?? {};

    return {
      ...parentShortcuts,
      Tab: () => {
        if (!this.editor.isActive(this.name)) return false;
        if (isEditorComposing(this.editor)) return false;
        return this.editor.commands.insertContent('  ');
      },
      'Shift-Tab': () => {
        if (!this.editor.isActive(this.name)) return false;
        if (isEditorComposing(this.editor)) return false;
        const { state, view } = this.editor;
        const { $from } = state.selection;
        const blockStart = $from.start();
        const textBefore = state.doc.textBetween(blockStart, $from.pos, '\n');
        const lineStartOffset = textBefore.lastIndexOf('\n') + 1;
        const lineStartPos = blockStart + lineStartOffset;
        const linePrefix = state.doc.textBetween(
          lineStartPos,
          Math.min(lineStartPos + 2, state.doc.content.size),
        );
        if (linePrefix.startsWith('  ')) {
          view.dispatch(state.tr.delete(lineStartPos, lineStartPos + 2));
          return true;
        }
        if (linePrefix.startsWith(' ') || linePrefix.startsWith('\t')) {
          view.dispatch(state.tr.delete(lineStartPos, lineStartPos + 1));
          return true;
        }
        return true;
      },
      'Mod-Enter': () => {
        if (!this.editor.isActive(this.name)) return false;
        if (isEditorComposing(this.editor)) return false;
        const { state } = this.editor;
        const { $from } = state.selection;

        let codeDepth = -1;
        for (let d = $from.depth; d > 0; d -= 1) {
          if ($from.node(d).type.name === this.name) {
            codeDepth = d;
            break;
          }
        }
        if (codeDepth < 0) return false;

        const afterPos = $from.after(codeDepth);
        const paragraphType = this.editor.schema.nodes.paragraph;
        if (!paragraphType) return false;

        return this.editor
          .chain()
          .command(({ tr, dispatch }) => {
            if (!dispatch) return true;
            const nextNode = tr.doc.nodeAt(afterPos);
            if (nextNode && nextNode.type.name === 'paragraph' && nextNode.content.size === 0) {
              tr.setSelection(TextSelection.near(tr.doc.resolve(afterPos + 1)));
            } else {
              tr.insert(afterPos, paragraphType.create());
              tr.setSelection(TextSelection.near(tr.doc.resolve(afterPos + 1)));
            }
            tr.scrollIntoView();
            return true;
          })
          .run();
      },
    };
  },
}).configure({
  lowlight: moteLowlight,
  defaultLanguage: 'plaintext',
  enableTabIndentation: true,
  tabSize: 2,
  exitOnTripleEnter: true,
  exitOnArrowDown: true,
  exitOnArrowUp: true,
});

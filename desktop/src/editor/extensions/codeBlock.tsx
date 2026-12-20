import { useEffect, useId, useMemo, useRef, useState } from 'react';
import CodeBlockLowlight from '@tiptap/extension-code-block-lowlight';
import { NodeViewContent, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';
import type { Node as ProseMirrorNode } from '@tiptap/pm/model';
import { Plugin, PluginKey } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import {
  Check,
  ChevronDown,
  Code,
  Columns2,
  Copy,
  Eye,
  Hash,
  Maximize2,
  Search,
  Shapes,
  WrapText,
  X,
} from 'lucide-react';
import { useDocumentDark } from '../../hooks/useDocumentDark';
import { useOptionalWorkspace } from '../../state/useWorkspace';

interface HastNode {
  value?: string;
  properties?: { className?: string[] };
  children?: HastNode[];
}

interface LowlightRuntime {
  highlight: (language: string, value: string) => { children?: HastNode[]; value?: HastNode[] };
  highlightAuto: (value: string) => { children?: HastNode[]; value?: HastNode[] };
  listLanguages: () => string[];
  registered?: (language: string) => boolean;
}

const LOWLIGHT_READY_META = 'moteLowlightReady';
const SKIP_HIGHLIGHT_LANGS = new Set(['plaintext', 'plain', 'txt', 'text', 'mermaid']);

// Dynamically load lowlight + its 37 common grammars ONLY when a document actually contains
// a codeBlock node, keeping ~250 KB of syntax grammars out of editor-core.js and V8 heap.
let loadedLowlight: LowlightRuntime | null = null;
let lowlightLoadPromise: Promise<LowlightRuntime | null> | null = null;

function ensureLowlightGrammars(onReady?: () => void): LowlightRuntime | null {
  if (loadedLowlight) return loadedLowlight;
  if (!lowlightLoadPromise) {
    lowlightLoadPromise = import('lowlight')
      .then(({ common, createLowlight }) => {
        const inst = createLowlight();
        inst.register(common);
        loadedLowlight = inst as unknown as LowlightRuntime;
        return loadedLowlight;
      })
      .catch(() => null);
  }
  if (onReady) {
    void lowlightLoadPromise.then((inst) => {
      if (inst) onReady();
    });
  }
  return null;
}

const stubLowlight: LowlightRuntime = {
  highlight: () => ({ children: [] }),
  highlightAuto: () => ({ children: [] }),
  listLanguages: () => [],
};

function parseHighlightNodes(nodes: HastNode[], className: string[] = []): Array<{ text: string; classes: string[] }> {
  const out: Array<{ text: string; classes: string[] }> = [];
  for (const node of nodes) {
    const classes = node.properties?.className ? [...className, ...node.properties.className] : className;
    if (node.children) {
      out.push(...parseHighlightNodes(node.children, classes));
    } else if (typeof node.value === 'string' && node.value.length > 0) {
      out.push({ text: node.value, classes });
    }
  }
  return out;
}

function docHasCodeBlock(doc: ProseMirrorNode, nodeName: string): boolean {
  let found = false;
  doc.descendants((node) => {
    if (found) return false;
    if (node.type.name === nodeName) {
      found = true;
      return false;
    }
    return true;
  });
  return found;
}

function collectCodeBlocks(doc: ProseMirrorNode, nodeName: string): Array<{ node: ProseMirrorNode; pos: number }> {
  const blocks: Array<{ node: ProseMirrorNode; pos: number }> = [];
  doc.descendants((node, pos) => {
    if (node.type.name === nodeName) {
      blocks.push({ node, pos });
      return false;
    }
    return true;
  });
  return blocks;
}

function buildLowlightDecorations(
  doc: ProseMirrorNode,
  nodeName: string,
  runtime: LowlightRuntime,
  defaultLanguage: string,
): DecorationSet {
  const blocks = collectCodeBlocks(doc, nodeName);
  if (blocks.length === 0) return DecorationSet.empty;

  const decorations: Decoration[] = [];
  const languages = runtime.listLanguages();

  for (const block of blocks) {
    const text = block.node.textContent;
    if (!text) continue;
    const rawLang = String(block.node.attrs.language || defaultLanguage || '').trim().toLowerCase();
    if (SKIP_HIGHLIGHT_LANGS.has(rawLang)) continue;

    let result: { children?: HastNode[]; value?: HastNode[] } | null = null;
    try {
      if (rawLang && (languages.includes(rawLang) || runtime.registered?.(rawLang))) {
        result = runtime.highlight(rawLang, text);
      } else if (!rawLang) {
        result = runtime.highlightAuto(text);
      }
    } catch {
      result = null;
    }
    if (!result) continue;

    const nodes = result.value || result.children || [];
    let from = block.pos + 1;
    for (const seg of parseHighlightNodes(nodes)) {
      const to = from + seg.text.length;
      if (seg.classes.length > 0) {
        decorations.push(Decoration.inline(from, to, { class: seg.classes.join(' ') }));
      }
      from = to;
    }
  }
  return DecorationSet.create(doc, decorations);
}

function createLazyLowlightPlugin(nodeName: string, defaultLanguage: string): Plugin<DecorationSet> {
  const pluginKey = new PluginKey<DecorationSet>('mote-lazy-lowlight');
  return new Plugin<DecorationSet>({
    key: pluginKey,
    view(editorView) {
      const triggerIfNeeded = (doc: ProseMirrorNode) => {
        if (loadedLowlight || !docHasCodeBlock(doc, nodeName)) return;
        ensureLowlightGrammars(() => {
          if (!editorView.isDestroyed) {
            editorView.dispatch(
              editorView.state.tr.setMeta(LOWLIGHT_READY_META, true).setMeta('addToHistory', false),
            );
          }
        });
      };
      triggerIfNeeded(editorView.state.doc);
      return {
        update(view, prevState) {
          if (!loadedLowlight && view.state.doc !== prevState.doc) {
            triggerIfNeeded(view.state.doc);
          }
        },
      };
    },
    state: {
      init: (_, { doc }) =>
        loadedLowlight ? buildLowlightDecorations(doc, nodeName, loadedLowlight, defaultLanguage) : DecorationSet.empty,
      apply: (transaction, decorationSet, oldState, newState) => {
        if (transaction.getMeta(LOWLIGHT_READY_META) && loadedLowlight) {
          return buildLowlightDecorations(transaction.doc, nodeName, loadedLowlight, defaultLanguage);
        }
        if (!transaction.docChanged) return decorationSet;
        if (!loadedLowlight) return DecorationSet.empty;

        const oldNodeName = oldState.selection.$head.parent.type.name;
        const newNodeName = newState.selection.$head.parent.type.name;
        const oldBlocks = collectCodeBlocks(oldState.doc, nodeName);
        const newBlocks = collectCodeBlocks(newState.doc, nodeName);
        if (
          oldNodeName === nodeName ||
          newNodeName === nodeName ||
          newBlocks.length !== oldBlocks.length ||
          transaction.steps.some((step) => {
            const s = step as unknown as { from?: number; to?: number };
            return (
              s.from !== undefined &&
              s.to !== undefined &&
              oldBlocks.some((b) => b.pos >= s.from! && b.pos + b.node.nodeSize <= s.to!)
            );
          })
        ) {
          return buildLowlightDecorations(transaction.doc, nodeName, loadedLowlight, defaultLanguage);
        }
        return decorationSet.map(transaction.mapping, transaction.doc);
      },
    },
    props: {
      decorations(state) {
        return pluginKey.getState(state);
      },
    },
  });
}

interface LanguageOption {
  id: string;
  label: string;
  aliases: string[];
}

const LANGUAGE_OPTIONS: LanguageOption[] = [
  { id: 'plaintext', label: 'Plain Text', aliases: ['txt', 'text', 'plain'] },
  { id: 'typescript', label: 'TypeScript', aliases: ['ts', 'tsx'] },
  { id: 'javascript', label: 'JavaScript', aliases: ['js', 'jsx', 'mjs'] },
  { id: 'go', label: 'Go', aliases: ['golang'] },
  { id: 'python', label: 'Python', aliases: ['py', 'python3'] },
  { id: 'rust', label: 'Rust', aliases: ['rs'] },
  { id: 'bash', label: 'Bash / Shell', aliases: ['sh', 'zsh', 'shell'] },
  { id: 'json', label: 'JSON', aliases: ['jsonc'] },
  { id: 'yaml', label: 'YAML', aliases: ['yml'] },
  { id: 'sql', label: 'SQL', aliases: ['sqlite', 'postgres', 'mysql'] },
  { id: 'markdown', label: 'Markdown', aliases: ['md'] },
  { id: 'html', label: 'HTML / XML', aliases: ['xml', 'svg', 'htm'] },
  { id: 'css', label: 'CSS', aliases: ['scss', 'less'] },
  { id: 'c', label: 'C', aliases: ['h'] },
  { id: 'cpp', label: 'C++', aliases: ['cc', 'cxx', 'hpp'] },
  { id: 'java', label: 'Java', aliases: [] },
  { id: 'kotlin', label: 'Kotlin', aliases: ['kt'] },
  { id: 'swift', label: 'Swift', aliases: [] },
  { id: 'ruby', label: 'Ruby', aliases: ['rb'] },
  { id: 'php', label: 'PHP', aliases: [] },
  { id: 'csharp', label: 'C#', aliases: ['cs', 'dotnet'] },
  { id: 'diff', label: 'Diff', aliases: ['patch'] },
  { id: 'ini', label: 'TOML / INI', aliases: ['toml', 'conf'] },
  { id: 'mermaid', label: 'Mermaid Diagram', aliases: ['mmd', 'diagram', 'flowchart'] },
];

function resolveLanguageId(raw: string): string {
  const lower = raw.trim().toLowerCase();
  if (!lower) return 'plaintext';
  const hit = LANGUAGE_OPTIONS.find((l) => l.id === lower || l.aliases.includes(lower));
  return hit ? hit.id : lower;
}

let mermaidInitDone = false;
let mermaidPromise: Promise<typeof import('mermaid')> | null = null;
let mermaidRenderQueue: Promise<unknown> = Promise.resolve();

function renderMermaidSerialized(id: string, code: string, dark: boolean): Promise<{ svg: string }> {
  if (!mermaidPromise) {
    mermaidPromise = import('mermaid');
  }
  const job = mermaidRenderQueue.then(async () => {
    const m = await mermaidPromise!;
    const api = m.default ?? m;
    api.initialize({
      startOnLoad: false,
      theme: dark ? 'dark' : 'default',
      securityLevel: 'strict',
    });
    mermaidInitDone = true;
    return api.render(id, code);
  });
  mermaidRenderQueue = job.catch(() => {});
  return job;
}

function detectConvertibleMermaid(code: string): { convertible: boolean; title: string } {
  const lines = code
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith('%%'));
  let i = 0;
  if (lines[0] === '---') {
    i = 1;
    while (i < lines.length && lines[i] !== '---') i++;
    i++;
  }
  const header = (lines[i] || '').toLowerCase();
  const titleLine = lines.find((l) => /^title\s+/i.test(l));
  const explicitTitle = titleLine ? titleLine.replace(/^title\s+/i, '').trim() : '';

  if (/^(flowchart|graph)\b/.test(header)) return { convertible: true, title: explicitTitle || 'Flowchart' };
  if (/^sequencediagram\b/.test(header)) return { convertible: true, title: explicitTitle || 'Sequence Diagram' };
  if (/^statediagram(-v2)?\b/.test(header)) return { convertible: true, title: explicitTitle || 'State Diagram' };
  if (/^classdiagram\b/.test(header)) return { convertible: true, title: explicitTitle || 'Class Diagram' };
  if (/^erdiagram\b/.test(header)) return { convertible: true, title: explicitTitle || 'ER Diagram' };
  if (/^mindmap\b/.test(header)) return { convertible: true, title: explicitTitle || 'Mindmap' };
  return { convertible: false, title: explicitTitle || 'Mermaid Diagram' };
}

type MermaidMode = 'split' | 'preview' | 'code';

function CodeBlockNodeView({ node, updateAttributes, editor, getPos }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const docDark = useDocumentDark();
  const isDark = ws ? ws.isDark : docDark;
  const language = resolveLanguageId(String(node.attrs.language || 'plaintext'));
  const isMermaid = language === 'mermaid';
  const showLineNumbers = Boolean(node.attrs.lineNumbers);
  const [softWrap, setSoftWrap] = useState(true);
  const [copied, setCopied] = useState(false);
  const [converting, setConverting] = useState(false);
  const [mermaidMode, setMermaidMode] = useState<MermaidMode>(() =>
    node.attrs.initialMode === 'split' ? 'split' : 'preview',
  );
  const [zoomOpen, setZoomOpen] = useState(false);
  const [langPickerOpen, setLangPickerOpen] = useState(false);
  const [langQuery, setLangQuery] = useState('');
  const [svgHtml, setSvgHtml] = useState('');
  const [renderedTheme, setRenderedTheme] = useState<'light' | 'dark'>(isDark ? 'dark' : 'light');
  const [mmErr, setMmErr] = useState<string | null>(null);
  const lastRenderedCodeRef = useRef<string | null>(null);
  const pickerRef = useRef<HTMLDivElement | null>(null);
  const diagramId = useId().replace(/:/g, '');
  const codeText = node.textContent;
  const lineCount = useMemo(() => Math.max(1, codeText.split('\n').length), [codeText]);

  // Clear one-shot initialMode attr after mount so persisted JSON stays canonical
  useEffect(() => {
    if (node.attrs.initialMode) {
      updateAttributes({ initialMode: null });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Render Mermaid diagram in preview or split mode (0ms on theme flip, 150ms debounced while typing)
  useEffect(() => {
    if (!isMermaid || mermaidMode === 'code' || !codeText.trim()) {
      if (!codeText.trim()) {
        setSvgHtml('');
        setMmErr(null);
        lastRenderedCodeRef.current = null;
      }
      return;
    }
    let cancelled = false;
    const isThemeOnlyUpdate = lastRenderedCodeRef.current === codeText;
    const delayMs = isThemeOnlyUpdate ? 0 : mermaidInitDone ? 150 : 30;
    const targetTheme: 'light' | 'dark' = isDark ? 'dark' : 'light';
    const runRender = () => {
      void renderMermaidSerialized(`mm_${diagramId}_${Date.now()}`, codeText, isDark)
        .then((res) => {
          if (!cancelled) {
            lastRenderedCodeRef.current = codeText;
            setSvgHtml(res.svg);
            setRenderedTheme(targetTheme);
            setMmErr(null);
          }
        })
        .catch((err) => {
          if (!cancelled) {
            setMmErr(err instanceof Error ? err.message : String(err));
          }
        });
    };
    if (delayMs === 0) {
      runRender();
      return () => {
        cancelled = true;
      };
    }
    const timer = setTimeout(runRender, delayMs);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [isMermaid, mermaidMode, codeText, isDark, diagramId]);

  // Dismiss language picker & zoom lightbox on outside click / Esc
  useEffect(() => {
    if (!langPickerOpen && !zoomOpen) return;
    const onDown = (e: MouseEvent) => {
      if (langPickerOpen && pickerRef.current && !pickerRef.current.contains(e.target as Node)) {
        setLangPickerOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (zoomOpen) {
          e.preventDefault();
          e.stopPropagation();
          setZoomOpen(false);
        } else if (langPickerOpen) {
          e.preventDefault();
          e.stopPropagation();
          setLangPickerOpen(false);
        }
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [langPickerOpen, zoomOpen]);

  const filteredLangs = useMemo(() => {
    const q = langQuery.trim().toLowerCase();
    if (!q) return LANGUAGE_OPTIONS;
    return LANGUAGE_OPTIONS.filter(
      (l) =>
        l.id.includes(q) ||
        l.label.toLowerCase().includes(q) ||
        l.aliases.some((a) => a.includes(q)),
    );
  }, [langQuery]);

  const selectLanguage = (next: string) => {
    updateAttributes({ language: next });
    setLangPickerOpen(false);
    setLangQuery('');
    if (next === 'mermaid') {
      setMermaidMode('split');
    } else if (next !== 'plaintext' && ws) {
      void ws.updatePrefs({ last_code_language: next });
    }
  };

  const handleCopy = () => {
    void navigator.clipboard.writeText(codeText);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  const mermaidMeta = useMemo(() => (isMermaid ? detectConvertibleMermaid(codeText) : null), [codeText, isMermaid]);

  // Convert Mermaid in-place to an embedded Canvas node (undoable via Cmd+Z!)
  const handleConvertToCanvas = async () => {
    if (!ws || converting || !codeText.trim()) return;
    if (mermaidMeta && !mermaidMeta.convertible) {
      ws.pushToast({ kind: 'info', message: 'This Mermaid diagram type stays as live Mermaid (Flowchart, Sequence, State, Class, ER, and Mindmap support Canvas conversion).' });
      return;
    }
    setConverting(true);
    try {
      const created = await ws.api.whiteboardFromMermaid({
        title: mermaidMeta?.title || 'Mermaid Diagram',
        code: codeText,
        is_embedded: true,
      });
      await ws.refreshWorkspace();
      const pos = typeof getPos === 'function' ? getPos() : null;
      if (typeof pos === 'number' && editor) {
        editor
          .chain()
          .focus()
          .deleteRange({ from: pos, to: pos + node.nodeSize })
          .insertContentAt(pos, {
            type: 'moteWhiteboard',
            attrs: { whiteboardId: created.id, title: created.title },
          })
          .run();
      }
      ws.pushToast({ kind: 'success', message: 'Converted diagram to editable embedded Canvas' });
    } catch (err) {
      ws.pushToast({ kind: 'error', message: `Convert failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setConverting(false);
    }
  };

  const currentLangLabel = LANGUAGE_OPTIONS.find((l) => l.id === language)?.label ?? language;

  const isBorderlessMermaid = isMermaid && mermaidMode === 'preview';

  return (
    <NodeViewWrapper
      className={`group relative my-2.5 rounded-[12px] transition-colors ${
        isBorderlessMermaid
          ? 'border border-transparent bg-transparent hover:border-[var(--mote-border)]'
          : 'border border-[var(--mote-code-border)] bg-[var(--mote-code-bg)]'
      }`}
    >
      {/* Hover/focus-only floating Liquid Glass corner pill (1:1 backup/mygo-0.1.1 — ZERO permanent header bar or resting watermark!) */}
      <div
        contentEditable={false}
        className={`mote-glass-popover mote-no-print absolute top-2 right-2 z-20 flex items-center gap-0.5 rounded-[18px] p-[3px] text-[11px] text-[var(--mote-muted)] transition-opacity ${
          langPickerOpen ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 group-focus-within:opacity-100'
        }`}
      >
        {/* Searchable language selector */}
        <div ref={pickerRef} className="relative">
          <button
            type="button"
            title="Choose code language"
            onClick={() => {
              setLangQuery('');
              setLangPickerOpen((v) => !v);
            }}
            className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <span>{currentLangLabel}</span>
            <ChevronDown className={`h-3 w-3 opacity-70 transition-transform ${langPickerOpen ? 'rotate-180' : ''}`} />
          </button>

          {langPickerOpen && (
            <div className="mote-glass-popover mote-pop-in absolute right-0 top-full z-40 mt-1 w-52 rounded-[18px] p-2">
              <div className="mote-field-pill mb-1.5 flex h-[28px] items-center gap-1.5 px-2.5">
                <Search className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
                <input
                  autoFocus
                  value={langQuery}
                  onChange={(e) => setLangQuery(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && filteredLangs[0]) {
                      e.preventDefault();
                      selectLanguage(filteredLangs[0].id);
                    }
                  }}
                  placeholder="Language or alias (ts, py…)"
                  className="h-full w-full bg-transparent p-0 text-[11.5px] leading-none text-[var(--mote-fg)] outline-none"
                />
              </div>
              <div className="max-h-52 overflow-y-auto">
                {filteredLangs.map((l) => (
                  <button
                    key={l.id}
                    type="button"
                    onClick={() => selectLanguage(l.id)}
                    className={`flex w-full items-center justify-between rounded-lg px-2 py-1 text-left text-xs cursor-pointer ${
                      l.id === language
                        ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'text-[var(--mote-fg)] hover:bg-zinc-500/10'
                    }`}
                  >
                    <span>{l.label}</span>
                    {l.aliases[0] && (
                      <span className="font-mono text-[10px] text-[var(--mote-muted)]">{l.aliases[0]}</span>
                    )}
                  </button>
                ))}
                {filteredLangs.length === 0 && (
                  <div className="px-2 py-2 text-center text-[11px] text-[var(--mote-muted)]">No matching language</div>
                )}
              </div>
            </div>
          )}
        </div>

        <div className="flex items-center gap-0.5">
          {isMermaid ? (
            <>
              {/* Tri-mode segmented pill integrated seamlessly inside the glass toolbar */}
              <div className="mr-0.5 inline-flex items-center rounded-full bg-[var(--mote-wash-subtle)] p-[2px] text-[11px]">
                {(
                  [
                    ['split', 'Split', Columns2],
                    ['preview', 'Preview', Eye],
                    ['code', 'Code', Code],
                  ] as const
                ).map(([m, label, Icon]) => (
                  <button
                    key={m}
                    type="button"
                    title={`${label} view`}
                    onClick={() => setMermaidMode(m)}
                    className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 transition-colors cursor-pointer ${
                      mermaidMode === m
                        ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                    }`}
                  >
                    <Icon className="h-3 w-3" />
                    {label}
                  </button>
                ))}
              </div>
              {svgHtml && (
                <button
                  type="button"
                  onClick={() => setZoomOpen(true)}
                  title="Zoom diagram"
                  className="rounded p-1 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <Maximize2 className="h-3.5 w-3.5" />
                </button>
              )}
              {ws && mermaidMeta?.convertible && (
                <button
                  type="button"
                  disabled={converting}
                  onClick={() => void handleConvertToCanvas()}
                  title="Convert diagram in-place to editable Canvas"
                  className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] disabled:opacity-50 cursor-pointer"
                >
                  <Shapes className="h-3.5 w-3.5" />
                  {converting ? 'Converting…' : 'Canvas'}
                </button>
              )}
            </>
          ) : (
            <>
              <button
                type="button"
                onClick={() => updateAttributes({ lineNumbers: !showLineNumbers })}
                title="Toggle line numbers"
                className={`rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${
                  showLineNumbers ? 'text-[var(--mote-accent)]' : ''
                }`}
              >
                <Hash className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onClick={() => setSoftWrap((v) => !v)}
                title="Toggle soft wrap"
                className={`rounded p-1 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${
                  softWrap ? 'text-[var(--mote-accent)]' : ''
                }`}
              >
                <WrapText className="h-3.5 w-3.5" />
              </button>
            </>
          )}
          <button
            type="button"
            onClick={handleCopy}
            title="Copy code"
            className="inline-flex items-center gap-1 rounded p-1 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            {copied ? (
              <Check key="copied" className="mote-icon-pop h-3.5 w-3.5 text-emerald-500" />
            ) : (
              <Copy key="copy" className="h-3.5 w-3.5" />
            )}
          </button>
        </div>
      </div>

      {/* Body: Mermaid tri-mode OR standard code block (zero resting watermark — 1:1 backup/mygo-0.1.1) */}
      {isMermaid ? (
        <div className={mermaidMode === 'split' ? 'grid grid-cols-1 divide-y divide-[var(--mote-border)] md:grid-cols-2 md:divide-x md:divide-y-0' : ''}>
          <pre
            className={`m-0 overflow-x-auto px-[14px] py-[12px] font-mono text-[13px] leading-[1.55] whitespace-pre-wrap break-words ${
              mermaidMode === 'preview' ? 'hidden' : 'block'
            }`}
          >
            <NodeViewContent />
          </pre>

          {mermaidMode !== 'code' && (
            <div contentEditable={false} className="flex min-h-[120px] items-center justify-center overflow-x-auto p-4 text-center">
              {mmErr ? (
                <div className="w-full rounded-lg border border-red-500/30 bg-red-500/8 p-2.5 text-left font-mono text-xs text-red-500">
                  {mmErr}
                </div>
              ) : svgHtml ? (
                <div
                  data-mote-mermaid-theme={renderedTheme}
                  onClick={() => setZoomOpen(true)}
                  title="Click to zoom diagram"
                  className="inline-block max-w-full cursor-zoom-in"
                  dangerouslySetInnerHTML={{ __html: svgHtml }}
                />
              ) : (
                <div className="text-xs text-[var(--mote-muted)]">
                  {codeText.trim() ? 'Rendering Mermaid diagram…' : 'Enter Mermaid syntax to preview'}
                </div>
              )}
            </div>
          )}
        </div>
      ) : (
        <div className="flex overflow-x-auto">
          {showLineNumbers && (
            <div
              contentEditable={false}
              aria-hidden="true"
              className="select-none border-r border-[var(--mote-border)] bg-zinc-500/4 py-[12px] pr-2.5 pl-3 text-right font-mono text-[12px] leading-[1.55] text-[var(--mote-muted)]/60"
            >
              {Array.from({ length: lineCount }, (_, i) => (
                <div key={i}>{i + 1}</div>
              ))}
            </div>
          )}
          <pre
            className={`m-0 flex-1 overflow-x-auto px-[14px] py-[12px] font-mono text-[13px] leading-[1.55] ${
              softWrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre'
            }`}
          >
            <NodeViewContent />
          </pre>
        </div>
      )}

      {/* Zoom Lightbox for Mermaid */}
      {zoomOpen && svgHtml && (
        <div
          contentEditable={false}
          className="fixed inset-0 z-[80] flex items-center justify-center bg-black/75 p-6"
          onClick={() => setZoomOpen(false)}
        >
          <button
            type="button"
            aria-label="Close diagram preview"
            onClick={() => setZoomOpen(false)}
            className="absolute top-4 right-4 rounded-full bg-white/15 p-2 text-white hover:bg-white/25 cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
          <div
            onClick={(e) => e.stopPropagation()}
            className="max-h-[90vh] max-w-[92vw] overflow-auto rounded-2xl bg-[var(--mote-surface-solid)] p-6 shadow-2xl"
            dangerouslySetInnerHTML={{ __html: svgHtml }}
          />
        </div>
      )}
    </NodeViewWrapper>
  );
}

export const MoteCodeBlockExtension = CodeBlockLowlight.extend({
  addAttributes() {
    return {
      ...this.parent?.(),
      lineNumbers: { default: false },
      initialMode: { default: null },
    };
  },
  addProseMirrorPlugins() {
    const inherited = (this.parent?.() ?? []).filter(
      (p) => !String((p as unknown as { key?: string }).key || '').startsWith('lowlight'),
    );
    return [...inherited, createLazyLowlightPlugin(this.name, this.options.defaultLanguage || 'plaintext')];
  },
  addNodeView() {
    return ReactNodeViewRenderer(CodeBlockNodeView);
  },
}).configure({
  lowlight: stubLowlight,
  defaultLanguage: 'plaintext',
});

import { useEffect, useState } from 'react';
import CodeBlockLowlight from '@tiptap/extension-code-block-lowlight';
import { TextSelection } from '@tiptap/pm/state';
import {
  NodeViewContent,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  type ReactNodeViewProps,
} from '@tiptap/react';
import { common, createLowlight } from 'lowlight';
import { Check, Copy } from 'lucide-react';
import { isEditorComposing } from './imeGuard';

export const moteLowlight = createLowlight(common);

export const CODE_LANGUAGES: readonly { value: string; label: string }[] = [
  { value: 'plaintext', label: '纯文本' },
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
};

export function normalizeCodeLanguage(raw: unknown): string {
  if (typeof raw !== 'string') return 'plaintext';
  const norm = raw.trim().toLowerCase();
  if (!norm) return 'plaintext';
  return CODE_LANGUAGE_ALIASES[norm] ?? norm;
}

function CodeBlockNodeView({ node, updateAttributes, editor }: ReactNodeViewProps) {
  const language = normalizeCodeLanguage(node.attrs.language);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 1600);
    return () => clearTimeout(timer);
  }, [copied]);

  const handleCopy = () => {
    const codeText = node.textContent;
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(codeText).catch(() => {
        // Fallback silently if clipboard unavailable
      });
    }
    setCopied(true);
  };

  return (
    <NodeViewWrapper className="mote-code-block" data-language={language}>
      <div className="mote-code-header" contentEditable={false}>
        <select
          className="mote-code-lang-select"
          aria-label="选择代码语言"
          value={
            CODE_LANGUAGES.some((l) => l.value === language) ? language : 'plaintext'
          }
          disabled={!editor.isEditable}
          onChange={(e) => updateAttributes({ language: e.target.value })}
        >
          {CODE_LANGUAGES.map((lang) => (
            <option key={lang.value} value={lang.value}>
              {lang.label}
            </option>
          ))}
        </select>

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

      <pre className="mote-code-pre">
        <NodeViewContent<'code'> as="code" className={`hljs language-${language}`} />
      </pre>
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

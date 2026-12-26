import React, { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  Mark,
  Node,
  mergeAttributes,
  NodeViewContent,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  type JSONContent,
  type NodeViewProps,
} from '@tiptap/react';
import { TextSelection } from '@tiptap/pm/state';
import {
  ChevronRight,
  Download,
  ExternalLink,
  Eye,
  FilePlus2,
  FileText,
  FolderOpen,
  Image as ImageIcon,
  Layers,
  Maximize2,
  Paperclip,
  RefreshCw,
  Shapes,
  Trash2,
  X,
} from 'lucide-react';
import { BLOB_URLS_UPDATED_EVENT, MoteApiClient } from '../../api/client';
import { AnimatedOverlay } from '../../components/AnimatedOverlay';
import { useDocumentDark } from '../../hooks/useDocumentDark';
import { useOptionalWorkspace } from '../../state/useWorkspace';

const standaloneApi = new MoteApiClient();
const noop = () => {};
import { adaptSvgForDarkMode } from '../../utils/svg';
import { WhiteboardModal } from '../../views/whiteboard/WhiteboardModal';

/* -------------------------------------------------------------------------- */
/* Inline Comment Mark (preserves { type: "comment", attrs: { threadId } })   */
/* -------------------------------------------------------------------------- */
export const CommentMarkExtension = Mark.create({
  name: 'comment',
  inclusive: false,
  excludes: '',

  addAttributes() {
    return {
      threadId: { default: '' },
    };
  },

  parseHTML() {
    return [{ tag: 'span[data-comment-thread]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'span',
      mergeAttributes(HTMLAttributes, {
        'data-comment-thread': HTMLAttributes.threadId || '',
        class: 'mote-comment-mark',
      }),
      0,
    ];
  },
});

/* -------------------------------------------------------------------------- */
/* Callout (Popover with Variant + 6 Hue Swatches + 8 Quick Emojis)           */
/* -------------------------------------------------------------------------- */
const CALLOUT_STYLES: Record<string, string> = {
  info: 'border-blue-500/30 bg-blue-500/8',
  tip: 'border-emerald-500/30 bg-emerald-500/8',
  warn: 'border-amber-500/30 bg-amber-500/10',
  warning: 'border-amber-500/30 bg-amber-500/10',
  danger: 'border-red-500/30 bg-red-500/8',
  note: 'border-[var(--mote-border-strong)] bg-[var(--mote-card)]',
};

const CALLOUT_HUE_STYLES: Record<string, string> = {
  blue: 'border-blue-500/30 bg-blue-500/8',
  green: 'border-emerald-500/30 bg-emerald-500/8',
  amber: 'border-amber-500/30 bg-amber-500/10',
  rose: 'border-rose-500/30 bg-rose-500/8',
  purple: 'border-purple-500/30 bg-purple-500/8',
  slate: 'border-[var(--mote-border-strong)] bg-[var(--mote-card)]',
};

const CALLOUT_HUE_DOTS: Array<{ id: string; label: string; dot: string }> = [
  { id: 'blue', label: 'Blue', dot: 'bg-blue-500' },
  { id: 'green', label: 'Green', dot: 'bg-emerald-500' },
  { id: 'amber', label: 'Amber', dot: 'bg-amber-500' },
  { id: 'purple', label: 'Purple', dot: 'bg-purple-500' },
  { id: 'rose', label: 'Rose', dot: 'bg-rose-500' },
  { id: 'slate', label: 'Slate', dot: 'bg-slate-400' },
];

const CALLOUT_VARIANTS: Array<{ id: string; label: string; emoji: string }> = [
  { id: 'info', label: 'Info', emoji: '💡' },
  { id: 'tip', label: 'Tip', emoji: '✅' },
  { id: 'warn', label: 'Warn', emoji: '⚠️' },
  { id: 'danger', label: 'Danger', emoji: '🔥' },
  { id: 'note', label: 'Note', emoji: '📝' },
];

const QUICK_CALLOUT_EMOJIS = ['💡', '📝', '✅', '⚠️', '🔥', '📌', '🚀', '🎯'];

function CalloutView({ node, updateAttributes, editor }: NodeViewProps) {
  const variant = String(node.attrs.variant || 'info');
  const hue = String(node.attrs.hue || '');
  const emoji = String(node.attrs.emoji || node.attrs.icon || '💡');
  const styleCls = (hue && CALLOUT_HUE_STYLES[hue]) || CALLOUT_STYLES[variant] || CALLOUT_STYLES.note;
  const [popoverOpen, setPopoverOpen] = useState(false);
  const popRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!popoverOpen) return;
    const onDown = (e: MouseEvent) => {
      if (popRef.current && !popRef.current.contains(e.target as globalThis.Node)) {
        setPopoverOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setPopoverOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [popoverOpen]);

  return (
    <NodeViewWrapper
      data-callout="true"
      className={`relative my-2.5 flex items-start gap-[10px] rounded-[12px] border px-[14px] py-[10px] ${styleCls}`}
    >
      <div ref={popRef} contentEditable={false} className="relative">
        <button
          type="button"
          onClick={() => {
            if (editor.isEditable) setPopoverOpen((v) => !v);
          }}
          title="Customize callout style and icon"
          className="mt-0.5 rounded-md p-0.5 select-none text-[16px] leading-none hover:bg-black/5 dark:hover:bg-white/10 cursor-pointer"
        >
          {emoji}
        </button>

        {popoverOpen && (
          <div className="mote-glass-popover mote-pop-in absolute left-0 top-full z-40 mt-1.5 w-56 rounded-[16px] p-2.5">
            <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Style
            </div>
            <div className="flex flex-wrap gap-1">
              {CALLOUT_VARIANTS.map((v) => {
                const active = !hue && (variant === v.id || (variant === 'warning' && v.id === 'warn'));
                return (
                  <button
                    key={v.id}
                    type="button"
                    onClick={() => {
                      updateAttributes({ variant: v.id, hue: '', emoji: v.emoji });
                    }}
                    className={`rounded-md px-2 py-0.5 text-[11px] font-medium cursor-pointer ${
                      active
                        ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                        : 'text-[var(--mote-fg)] hover:bg-zinc-500/10'
                    }`}
                  >
                    {v.label}
                  </button>
                );
              })}
            </div>

            <div className="mt-2.5 mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Tint
            </div>
            <div className="flex items-center gap-2">
              {CALLOUT_HUE_DOTS.map((h) => (
                <button
                  key={h.id}
                  type="button"
                  title={h.label}
                  onClick={() => updateAttributes({ hue: h.id })}
                  className={`h-5 w-5 rounded-full ${h.dot} transition-transform hover:scale-110 cursor-pointer ${
                    hue === h.id ? 'ring-2 ring-[var(--mote-fg)] ring-offset-2 ring-offset-[var(--mote-surface-solid)]' : ''
                  }`}
                />
              ))}
            </div>

            <div className="mt-2.5 mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Icon
            </div>
            <div className="grid grid-cols-8 gap-1">
              {QUICK_CALLOUT_EMOJIS.map((em) => (
                <button
                  key={em}
                  type="button"
                  onClick={() => {
                    updateAttributes({ emoji: em, icon: em });
                    setPopoverOpen(false);
                  }}
                  className={`flex h-6 w-6 items-center justify-center rounded text-sm hover:bg-[var(--mote-accent-soft)] cursor-pointer ${
                    emoji === em ? 'bg-[var(--mote-accent-soft)]' : ''
                  }`}
                >
                  {em}
                </button>
              ))}
            </div>
          </div>
        )}
      </div>

      <div className="min-w-0 flex-1">
        <NodeViewContent />
      </div>
    </NodeViewWrapper>
  );
}

function escapeContainerTrailingEmptyParagraph(
  editor: NodeViewProps['editor'],
  $from: import('@tiptap/pm/model').ResolvedPos,
  containerDepth: number,
): boolean {
  const paraPos = $from.before($from.depth);
  const paraEnd = $from.after($from.depth);
  const afterContainer = $from.after(containerDepth);
  const tr = editor.state.tr;
  tr.delete(paraPos, paraEnd);
  const mappedAfter = tr.mapping.map(afterContainer);
  const nextSibling = tr.doc.nodeAt(mappedAfter);
  if (!(nextSibling && nextSibling.type.name === 'paragraph' && nextSibling.content.size === 0)) {
    tr.insert(mappedAfter, editor.schema.nodes.paragraph.create());
  }
  tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(mappedAfter + 1, tr.doc.content.size)), 1));
  editor.view.dispatch(tr.scrollIntoView());
  return true;
}

export const CalloutExtension = Node.create({
  name: 'callout',
  group: 'block',
  content: 'block+',
  defining: true,

  addAttributes() {
    return {
      variant: { default: 'info' },
      hue: { default: '' },
      emoji: { default: '💡' },
      icon: { default: '' },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-callout]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-callout': 'true' }), 0];
  },

  addNodeView() {
    return ReactNodeViewRenderer(CalloutView);
  },

  addKeyboardShortcuts() {
    return {
      Enter: () => {
        const { selection } = this.editor.state;
        if (!selection.empty) return false;
        const { $from } = selection;
        let calloutDepth = -1;
        for (let d = $from.depth; d > 0; d--) {
          if ($from.node(d).type.name === 'callout') {
            calloutDepth = d;
            break;
          }
        }
        if (calloutDepth < 0) return false;
        const calloutNode = $from.node(calloutDepth);
        if (
          calloutNode.childCount >= 2 &&
          $from.depth === calloutDepth + 1 &&
          $from.parent.type.name === 'paragraph' &&
          $from.parent.content.size === 0 &&
          $from.index(calloutDepth) === calloutNode.childCount - 1
        ) {
          return escapeContainerTrailingEmptyParagraph(this.editor, $from, calloutDepth);
        }
        return false;
      },
      Backspace: () => {
        const { selection } = this.editor.state;
        if (!selection.empty) return false;
        const { $from } = selection;
        if ($from.parentOffset !== 0) return false;
        let calloutDepth = -1;
        for (let d = $from.depth; d > 0; d--) {
          if ($from.node(d).type.name === 'callout') {
            calloutDepth = d;
            break;
          }
        }
        if (calloutDepth < 0) return false;
        if ($from.depth === calloutDepth + 1 && $from.index(calloutDepth) === 0) {
          const calloutPos = $from.before(calloutDepth);
          const calloutNode = $from.node(calloutDepth);
          const tr = this.editor.state.tr.replaceWith(calloutPos, calloutPos + calloutNode.nodeSize, calloutNode.content);
          tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(calloutPos + 1, tr.doc.content.size)), 1));
          this.editor.view.dispatch(tr.scrollIntoView());
          return true;
        }
        return false;
      },
    };
  },
});

/* -------------------------------------------------------------------------- */
/* Toggle Heading & Toggle Block (matches internal/tiptap schemas)            */
/* -------------------------------------------------------------------------- */
export const ToggleHeadingSummary = Node.create({
  name: 'toggleHeadingSummary',
  content: 'inline*',
  defining: true,
  parseHTML() {
    return [{ tag: 'summary[data-toggle-summary]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return [
      'summary',
      mergeAttributes(HTMLAttributes, {
        'data-toggle-summary': 'true',
        'data-placeholder': 'Toggle heading',
        class: 'list-none cursor-pointer',
      }),
      0,
    ];
  },
});

export const ToggleHeadingContent = Node.create({
  name: 'toggleHeadingContent',
  content: 'block+',
  defining: true,
  parseHTML() {
    return [{ tag: 'div[data-toggle-content]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-toggle-content': 'true', class: 'pt-1' }), 0];
  },
});

function toggleCollapsibleNode(
  editor: NodeViewProps['editor'],
  getPos: NodeViewProps['getPos'],
  updateAttributes: NodeViewProps['updateAttributes'],
  open: boolean,
) {
  const nextOpen = !open;
  const pos = typeof getPos === 'function' ? getPos() : null;
  if (typeof pos === 'number' && editor && !editor.isDestroyed) {
    const curNode = editor.state.doc.nodeAt(pos);
    if (curNode) {
      const tr = editor.state.tr.setNodeMarkup(pos, undefined, { ...curNode.attrs, open: nextOpen });
      if (!nextOpen && curNode.childCount >= 2) {
        const summaryNode = curNode.child(0);
        const contentStart = pos + 1 + summaryNode.nodeSize;
        const contentEnd = pos + curNode.nodeSize - 1;
        const { from, to } = editor.state.selection;
        if ((from >= contentStart && from <= contentEnd) || (to >= contentStart && to <= contentEnd)) {
          const targetPos = Math.min(pos + 2 + summaryNode.content.size, tr.doc.content.size);
          tr.setSelection(TextSelection.near(tr.doc.resolve(targetPos), -1));
        }
      }
      editor.view.dispatch(tr);
      return;
    }
  }
  updateAttributes({ open: nextOpen });
}

function buildToggleKeyboardShortcuts(nodeName: 'toggleHeading' | 'toggleBlock') {
  return function (this: { editor: NodeViewProps['editor'] }) {
    const findToggleDepth = ($pos: import('@tiptap/pm/model').ResolvedPos) => {
      for (let d = $pos.depth; d > 0; d--) {
        if ($pos.node(d).type.name === nodeName) return d;
      }
      return -1;
    };
    const isSummaryName = (name: string) => name === 'toggleHeadingSummary' || name === 'toggleBlockSummary';
    const isContentName = (name: string) => name === 'toggleHeadingContent' || name === 'toggleBlockContent';

    return {
      Enter: () => {
        const { selection } = this.editor.state;
        if (!selection.empty) return false;
        const { $from } = selection;
        const toggleDepth = findToggleDepth($from);
        if (toggleDepth < 0) return false;
        const togglePos = $from.before(toggleDepth);
        const toggleNode = $from.node(toggleDepth);

        // Case 1: Enter inside summary -> ensure open and move caret (plus any trailing text) into toggle body
        if ($from.depth === toggleDepth + 1 && isSummaryName($from.parent.type.name) && toggleNode.childCount >= 2) {
          const summaryNode = toggleNode.child(0);
          const contentNode = toggleNode.child(1);
          const contentStart = togglePos + 1 + summaryNode.nodeSize;
          const summaryEnd = $from.end($from.depth);
          const trailingFragment =
            $from.parentOffset < summaryNode.content.size ? summaryNode.content.cut($from.parentOffset) : null;
          const tr = this.editor.state.tr;
          if (toggleNode.attrs.open === false) {
            tr.setNodeMarkup(togglePos, undefined, { ...toggleNode.attrs, open: true });
          }
          if (trailingFragment && trailingFragment.size > 0) {
            tr.delete($from.pos, summaryEnd);
            const mappedBodyInsert = tr.mapping.map(contentStart + 1);
            const newPara = this.editor.schema.nodes.paragraph.create(null, trailingFragment);
            const onlyEmptyPara =
              contentNode.childCount === 1 &&
              contentNode.firstChild?.type.name === 'paragraph' &&
              contentNode.firstChild.content.size === 0;
            if (onlyEmptyPara && contentNode.firstChild) {
              tr.replaceWith(mappedBodyInsert, mappedBodyInsert + contentNode.firstChild.nodeSize, newPara);
            } else {
              tr.insert(mappedBodyInsert, newPara);
            }
            tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(mappedBodyInsert + 1, tr.doc.content.size)), 1));
          } else {
            const firstBodyChildPos = contentStart + 1;
            tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(firstBodyChildPos, tr.doc.content.size)), 1));
          }
          this.editor.view.dispatch(tr.scrollIntoView());
          return true;
        }

        // Case 2: Double-Enter escape on trailing empty paragraph inside toggle content
        if (
          $from.depth === toggleDepth + 2 &&
          isContentName($from.node(toggleDepth + 1).type.name) &&
          $from.parent.type.name === 'paragraph' &&
          $from.parent.content.size === 0
        ) {
          const contentNode = $from.node(toggleDepth + 1);
          if (contentNode.childCount >= 2 && $from.index(toggleDepth + 1) === contentNode.childCount - 1) {
            return escapeContainerTrailingEmptyParagraph(this.editor, $from, toggleDepth);
          }
        }
        return false;
      },

      Backspace: () => {
        const { selection } = this.editor.state;
        if (!selection.empty) return false;
        const { $from } = selection;
        if ($from.parentOffset !== 0) return false;
        const toggleDepth = findToggleDepth($from);
        if (toggleDepth < 0) return false;
        if ($from.depth !== toggleDepth + 1 || !isSummaryName($from.parent.type.name)) return false;

        const togglePos = $from.before(toggleDepth);
        const toggleNode = $from.node(toggleDepth);
        const summaryNode = toggleNode.childCount >= 1 ? toggleNode.child(0) : null;
        const contentNode = toggleNode.childCount >= 2 ? toggleNode.child(1) : null;

        const replacementNodes = [];
        if (nodeName === 'toggleHeading' && this.editor.schema.nodes.heading) {
          const lvl = Math.max(1, Math.min(3, Number(toggleNode.attrs.level || 2)));
          replacementNodes.push(
            this.editor.schema.nodes.heading.create({ level: lvl }, summaryNode?.content),
          );
        } else {
          replacementNodes.push(this.editor.schema.nodes.paragraph.create(null, summaryNode?.content));
        }

        if (contentNode) {
          const onlyEmptyPara =
            contentNode.childCount === 1 &&
            contentNode.firstChild?.type.name === 'paragraph' &&
            contentNode.firstChild.content.size === 0;
          if (!onlyEmptyPara) {
            contentNode.forEach((child) => {
              replacementNodes.push(child);
            });
          }
        }

        const tr = this.editor.state.tr.replaceWith(
          togglePos,
          togglePos + toggleNode.nodeSize,
          replacementNodes,
        );
        tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(togglePos + 1, tr.doc.content.size)), 1));
        this.editor.view.dispatch(tr.scrollIntoView());
        return true;
      },
    };
  };
}

function toggleStopEvent({ event }: { event: Event }): boolean {
  const target = event.target;
  return target instanceof Element && Boolean(target.closest('[data-toggle-trigger="true"]'));
}

function ToggleHeadingView({ node, editor, getPos, updateAttributes }: NodeViewProps) {
  const open = node.attrs.open !== false;
  const level = Math.max(1, Math.min(3, Number(node.attrs.level || 2)));

  return (
    <NodeViewWrapper
      data-toggle-open={open ? 'true' : 'false'}
      data-toggle-level={String(level)}
      className="mote-toggle-heading my-2 rounded-lg border border-transparent p-1 transition-colors hover:border-[var(--mote-border)]"
    >
      <div className="flex items-start gap-1.5">
        <button
          type="button"
          contentEditable={false}
          data-toggle-trigger="true"
          aria-expanded={open}
          aria-label={open ? 'Collapse section' : 'Expand section'}
          onMouseDown={(e) => {
            e.preventDefault();
            e.stopPropagation();
          }}
          onClick={(e) => {
            e.preventDefault();
            e.stopPropagation();
            toggleCollapsibleNode(editor, getPos, updateAttributes, open);
          }}
          className="mt-1 rounded p-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          <ChevronRight className={`pointer-events-none h-4 w-4 transition-transform ${open ? 'rotate-90' : ''}`} />
        </button>
        <div className="min-w-0 flex-1">
          <NodeViewContent />
        </div>
      </div>
    </NodeViewWrapper>
  );
}

export const ToggleHeadingExtension = Node.create({
  name: 'toggleHeading',
  group: 'block',
  content: '(toggleHeadingSummary | toggleBlockSummary) (toggleHeadingContent | toggleBlockContent)',
  defining: true,

  addAttributes() {
    return {
      level: { default: 2 },
      open: { default: true },
    };
  },

  parseHTML() {
    return [{ tag: 'details[data-toggle-heading]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['details', mergeAttributes(HTMLAttributes, { 'data-toggle-heading': 'true', open: '' }), 0];
  },

  addNodeView() {
    return ReactNodeViewRenderer(ToggleHeadingView, {
      stopEvent: toggleStopEvent,
    });
  },

  addKeyboardShortcuts: buildToggleKeyboardShortcuts('toggleHeading'),
});

export const ToggleBlockSummary = Node.create({
  name: 'toggleBlockSummary',
  content: 'inline*',
  defining: true,
  parseHTML() {
    return [{ tag: 'summary[data-toggle-block-summary]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return [
      'summary',
      mergeAttributes(HTMLAttributes, {
        'data-toggle-block-summary': 'true',
        'data-toggle-summary': 'true',
        'data-placeholder': 'Toggle',
        class: 'list-none font-medium cursor-pointer',
      }),
      0,
    ];
  },
});

export const ToggleBlockContent = Node.create({
  name: 'toggleBlockContent',
  content: 'block+',
  defining: true,
  parseHTML() {
    return [{ tag: 'div[data-toggle-block-content]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-toggle-block-content': 'true', 'data-toggle-content': 'true', class: 'pt-1' }), 0];
  },
});

function ToggleBlockView({ node, editor, getPos, updateAttributes }: NodeViewProps) {
  const open = node.attrs.open !== false;
  return (
    <NodeViewWrapper
      data-toggle-open={open ? 'true' : 'false'}
      className="mote-toggle-block my-1.5 rounded-lg border border-transparent p-1 transition-colors hover:border-[var(--mote-border)]"
    >
      <div className="flex items-start gap-1.5">
        <button
          type="button"
          contentEditable={false}
          data-toggle-trigger="true"
          aria-expanded={open}
          aria-label={open ? 'Collapse section' : 'Expand section'}
          onMouseDown={(e) => {
            e.preventDefault();
            e.stopPropagation();
          }}
          onClick={(e) => {
            e.preventDefault();
            e.stopPropagation();
            toggleCollapsibleNode(editor, getPos, updateAttributes, open);
          }}
          className="mt-0.5 rounded p-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          <ChevronRight className={`pointer-events-none h-4 w-4 transition-transform ${open ? 'rotate-90' : ''}`} />
        </button>
        <div className="min-w-0 flex-1">
          <NodeViewContent />
        </div>
      </div>
    </NodeViewWrapper>
  );
}

export const ToggleBlockExtension = Node.create({
  name: 'toggleBlock',
  group: 'block',
  content: '(toggleBlockSummary | toggleHeadingSummary) (toggleBlockContent | toggleHeadingContent)',
  defining: true,

  addAttributes() {
    return {
      open: { default: true },
    };
  },

  parseHTML() {
    return [{ tag: 'details[data-toggle-block]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['details', mergeAttributes(HTMLAttributes, { 'data-toggle-block': 'true', open: '' }), 0];
  },

  addNodeView() {
    return ReactNodeViewRenderer(ToggleBlockView, {
      stopEvent: toggleStopEvent,
    });
  },

  addKeyboardShortcuts: buildToggleKeyboardShortcuts('toggleBlock'),
});

/* -------------------------------------------------------------------------- */
/* Multi-Column Layouts (columnList + column with draggable resize dividers)  */
/* -------------------------------------------------------------------------- */
export const ColumnExtension = Node.create({
  name: 'column',
  content: 'block+',
  isolating: true,
  addAttributes() {
    return { width: { default: null } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-column]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-mote-column': 'true',
        class: 'min-w-0 rounded-lg border border-transparent p-1 hover:border-[var(--mote-border)]',
      }),
      0,
    ];
  },
});

function ColumnListView({ node, editor, getPos }: NodeViewProps) {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const [draggingDivider, setDraggingDivider] = useState<number | null>(null);

  const count = Math.max(1, node.childCount);
  const rawWidths: number[] = [];
  node.forEach((child) => {
    const w = Number(child.attrs?.width);
    rawWidths.push(Number.isFinite(w) && w > 0 ? w : 0);
  });
  const hasCustom = rawWidths.length === count && rawWidths.every((w) => w > 0);
  const normalized: number[] = hasCustom
    ? (() => {
        const sum = rawWidths.reduce((a, b) => a + b, 0);
        return rawWidths.map((w) => (w / sum) * 100);
      })()
    : Array.from({ length: count }, () => 100 / count);

  const template = normalized.map((pct) => `minmax(0, ${pct.toFixed(2)}fr)`).join(' ');

  // Cumulative boundary percentages for divider handles between column i and i+1
  const dividerLefts: number[] = [];
  let acc = 0;
  for (let i = 0; i < count - 1; i++) {
    acc += normalized[i];
    dividerLefts.push(acc);
  }

  const startResize = (e: React.MouseEvent, dividerIdx: number) => {
    if (!editor.isEditable || !wrapRef.current) return;
    e.preventDefault();
    e.stopPropagation();
    const rect = wrapRef.current.getBoundingClientRect();
    if (rect.width <= 0) return;

    const startX = e.clientX;
    const base = [...normalized];
    setDraggingDivider(dividerIdx);

    const applyWidths = (nextPcts: number[]) => {
      const pos = typeof getPos === 'function' ? getPos() : null;
      if (typeof pos !== 'number') return;
      const curNode = editor.state.doc.nodeAt(pos);
      if (!curNode || curNode.type.name !== 'columnList') return;
      let tr = editor.state.tr;
      let offset = pos + 1;
      curNode.forEach((child, _rel, idx) => {
        const val = Number((nextPcts[idx] ?? 100 / curNode.childCount).toFixed(2));
        tr = tr.setNodeMarkup(offset, undefined, { ...child.attrs, width: val });
        offset += child.nodeSize;
      });
      editor.view.dispatch(tr);
    };

    let latest = [...base];
    let rafId: number | null = null;
    const el = wrapRef.current;
    document.body.classList.add('mote-resizing-col');

    const onMove = (ev: MouseEvent) => {
      const deltaPct = ((ev.clientX - startX) / Math.max(1, rect.width)) * 100;
      const pairSum = base[dividerIdx] + base[dividerIdx + 1];
      const minCol = 15;
      const leftNext = Math.max(minCol, Math.min(pairSum - minCol, base[dividerIdx] + deltaPct));
      const rightNext = pairSum - leftNext;
      const next = [...base];
      next[dividerIdx] = leftNext;
      next[dividerIdx + 1] = rightNext;
      latest = next;
      if (rafId !== null) return;
      rafId = requestAnimationFrame(() => {
        rafId = null;
        if (el) {
          el.style.setProperty('--mote-col-template', latest.map((w) => `${w.toFixed(2)}fr`).join(' '));
          const handles = el.querySelectorAll<HTMLElement>('[data-mote-col-divider]');
          let acc = 0;
          for (let i = 0; i < latest.length - 1; i++) {
            acc += latest[i];
            if (handles[i]) handles[i].style.left = `calc(${acc.toFixed(2)}% - 4px)`;
          }
        }
      });
    };

    const onUp = () => {
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
        rafId = null;
      }
      document.body.classList.remove('mote-resizing-col');
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      setDraggingDivider(null);
      applyWidths(latest);
    };

    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  return (
    <NodeViewWrapper
      ref={wrapRef}
      data-mote-columns="true"
      style={{ '--mote-col-template': template } as React.CSSProperties}
      className="group/cols mote-columns-wrapper relative my-3"
    >
      <NodeViewContent className="mote-columns" />
      {editor.isEditable &&
        dividerLefts.map((leftPct, idx) => (
          <div
            key={idx}
            data-mote-col-divider={idx}
            contentEditable={false}
            title="Drag to resize columns"
            onMouseDown={(e) => startResize(e, idx)}
            style={{ left: `calc(${leftPct.toFixed(2)}% - 4px)` }}
            className={`mote-no-print absolute top-1 bottom-1 z-10 w-2 cursor-col-resize items-center justify-center hidden md:flex ${
              draggingDivider === idx ? 'opacity-100' : 'opacity-0 group-hover/cols:opacity-100'
            } transition-opacity`}
          >
            <span
              className={`h-full w-0.5 rounded-full ${
                draggingDivider === idx ? 'bg-[var(--mote-accent)]' : 'bg-[var(--mote-border-strong)] hover:bg-[var(--mote-accent)]'
              }`}
            />
          </div>
        ))}
    </NodeViewWrapper>
  );
}

export const ColumnListExtension = Node.create({
  name: 'columnList',
  group: 'block',
  content: 'column+',
  addAttributes() {
    return { columns: { default: 2 } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-columns]' }];
  },
  renderHTML({ node, HTMLAttributes }) {
    const widths: number[] = [];
    node.forEach((child) => {
      const w = Number(child.attrs?.width);
      widths.push(Number.isFinite(w) && w > 0 ? w : 0);
    });
    const hasCustomWidths = widths.length >= 2 && widths.every((w) => w > 0);
    const cols = Math.max(2, Math.min(4, Number(node.attrs.columns || node.childCount || 2)));
    const template = hasCustomWidths
      ? widths.map((w) => `minmax(0, ${w}fr)`).join(' ')
      : `repeat(${cols}, minmax(0, 1fr))`;
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-mote-columns': 'true',
        class: 'mote-columns',
        style: `grid-template-columns: ${template}`,
      }),
      0,
    ];
  },
  addNodeView() {
    return ReactNodeViewRenderer(ColumnListView);
  },
});

/* -------------------------------------------------------------------------- */
/* [[Wikilink]] Inline Node                                                   */
/* -------------------------------------------------------------------------- */
function NoteLinkView({ node }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const workspace = ws?.workspace ?? null;
  const navigate = ws?.navigate ?? noop;
  const prefetchNote = ws?.prefetchNote;
  const targetId = node.attrs.targetId as string | null;
  const label = String(node.attrs.label || node.attrs.rawTarget || 'Untitled');
  const heading = String(node.attrs.heading || '');
  const [hovered, setHovered] = useState(false);
  const hoverTimerRef = useRef<number | null>(null);

  const resolved = workspace?.notes.find(
    (n) =>
      !n.deleted_at &&
      ((targetId && n.id === targetId) || n.title.toLowerCase() === label.toLowerCase()),
  );
  const lastResolvedRef = useRef(resolved);
  if (resolved) lastResolvedRef.current = resolved;
  const previewNote = resolved ?? lastResolvedRef.current;

  useEffect(
    () => () => {
      if (hoverTimerRef.current !== null) window.clearTimeout(hoverTimerRef.current);
    },
    [],
  );

  const scheduleHoverOpen = () => {
    if (hoverTimerRef.current !== null) window.clearTimeout(hoverTimerRef.current);
    if (resolved && prefetchNote) void prefetchNote(resolved.id);
    hoverTimerRef.current = window.setTimeout(() => {
      hoverTimerRef.current = null;
      setHovered(true);
    }, 110);
  };

  const scheduleHoverClose = () => {
    if (hoverTimerRef.current !== null) window.clearTimeout(hoverTimerRef.current);
    hoverTimerRef.current = window.setTimeout(() => {
      hoverTimerRef.current = null;
      setHovered(false);
    }, 80);
  };

  return (
    <NodeViewWrapper
      as="span"
      className="relative inline"
      onMouseEnter={scheduleHoverOpen}
      onMouseLeave={scheduleHoverClose}
    >
      <button
        type="button"
        onClick={(e) => {
          e.preventDefault();
          if (resolved) {
            navigate({ kind: 'note', noteId: resolved.id, heading: heading || undefined }, { split: e.metaKey || e.ctrlKey });
          }
        }}
        className={`inline-flex items-center gap-1 rounded-[4px] px-[2px] py-0 align-baseline text-[0.95em] leading-snug font-medium transition-colors cursor-pointer ${
          resolved
            ? 'text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)]/55'
            : 'text-[var(--mote-muted)] underline decoration-dashed underline-offset-2 hover:bg-[var(--mote-wash-hover)]'
        }`}
      >
        <FileText className="h-[12px] w-[12px] shrink-0 opacity-75" />
        <span>{heading ? `${label}#${heading}` : label}</span>
      </button>

      <span contentEditable={false}>
        <AnimatedOverlay
          open={hovered && Boolean(resolved)}
          variant="pop-in"
          className="mote-glass-popover pointer-events-none absolute left-0 top-full z-40 mt-1.5 w-64 rounded-[16px] p-3 text-left"
        >
          {previewNote && (
            <>
              <div className="truncate text-xs font-semibold text-[var(--mote-fg)]">{previewNote.title || 'Untitled'}</div>
              {previewNote.excerpt && (
                <p className="mt-1 line-clamp-3 text-[11px] leading-relaxed text-[var(--mote-muted)]">
                  {previewNote.excerpt}
                </p>
              )}
            </>
          )}
        </AnimatedOverlay>
      </span>
    </NodeViewWrapper>
  );
}

export const NoteLinkExtension = Node.create({
  name: 'noteLink',
  group: 'inline',
  inline: true,
  atom: true,

  addAttributes() {
    return {
      targetId: { default: null },
      label: { default: '' },
      rawTarget: { default: '' },
      heading: { default: '' },
      trigger: { default: 'wikilink' },
    };
  },

  parseHTML() {
    return [{ tag: 'span[data-note-link]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['span', mergeAttributes(HTMLAttributes, { 'data-note-link': 'true' })];
  },

  addNodeView() {
    return ReactNodeViewRenderer(NoteLinkView);
  },
});

const BARE_SHA256_RE = /^[0-9a-f]{64}$/i;
const BLOB_REF_SHA256_RE =
  /^(?:(?:https?:\/\/[^/\s]+)?(?:\/api\/v1\/blobs\/|\/blobs\/[a-z0-9_-]{1,64}\/)|mote-asset:\/\/|(?:\.?\/)?assets\/)([0-9a-f]{64})(?:\.[a-z0-9]+)?$/i;

function extractBlobSha256(raw: unknown): string {
  if (typeof raw !== 'string') return '';
  let s = raw.trim();
  if (!s) return '';
  const qIdx = s.search(/[?#]/);
  if (qIdx >= 0) s = s.slice(0, qIdx);
  s = s.trim();
  if (BARE_SHA256_RE.test(s)) return s.toLowerCase();
  const match = BLOB_REF_SHA256_RE.exec(s);
  return match?.[1] ? match[1].toLowerCase() : '';
}

function isSafeExternalImageUrl(raw: unknown): string {
  if (typeof raw !== 'string') return '';
  const s = raw.trim();
  return /^https?:\/\/\S+$/i.test(s) ? s : '';
}

function useBlobUrlVersion(): number {
  const [version, setVersion] = useState(0);
  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onUpdated = () => setVersion((v) => v + 1);
    window.addEventListener(BLOB_URLS_UPDATED_EVENT, onUpdated);
    return () => window.removeEventListener(BLOB_URLS_UPDATED_EVENT, onUpdated);
  }, []);
  return version;
}

/* -------------------------------------------------------------------------- */
/* moteImage (1-step autoPick, hover pill, error fallback, Esc lightbox)      */
/* -------------------------------------------------------------------------- */
function MoteImageView({ node, updateAttributes, deleteNode, editor }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const api = ws?.api ?? standaloneApi;
  const pushToast = ws?.pushToast ?? noop;
  const blobUrlVersion = useBlobUrlVersion();
  const sha =
    extractBlobSha256(node.attrs.sha256) ||
    extractBlobSha256(node.attrs.src) ||
    extractBlobSha256(node.attrs.url);
  const externalSrc = !sha ? isSafeExternalImageUrl(node.attrs.src) || isSafeExternalImageUrl(node.attrs.url) : '';
  const caption = String(node.attrs.caption || '');
  const [captionDraft, setCaptionDraft] = useState(caption);
  const [lightbox, setLightbox] = useState(false);
  const [imgError, setImgError] = useState(false);
  const [retryKey, setRetryKey] = useState(0);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const autoPickedRef = useRef(false);
  const lastFailedSrcRef = useRef('');

  useEffect(() => {
    setCaptionDraft(caption);
  }, [caption]);

  useEffect(() => {
    setImgError(false);
    setRetryKey(0);
    lastFailedSrcRef.current = '';
  }, [sha, externalSrc]);

  // 1-step upload when inserted via /image
  useEffect(() => {
    if (!sha && !externalSrc && node.attrs.autoPick && !autoPickedRef.current && editor.isEditable) {
      autoPickedRef.current = true;
      updateAttributes({ autoPick: false });
      setTimeout(() => {
        fileInputRef.current?.click();
      }, 20);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Esc closes Lightbox
  useEffect(() => {
    if (!lightbox) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setLightbox(false);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [lightbox]);

  const handleUpload = async (file: File) => {
    try {
      const up = await api.uploadBlob(file);
      setImgError(false);
      setRetryKey(0);
      lastFailedSrcRef.current = '';
      updateAttributes({
        sha256: up.sha256,
        src: '',
        mimeType: up.mime_type,
        width: up.width ?? null,
        height: up.height ?? null,
        autoPick: false,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Image upload failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const hiddenPicker = (
    <input
      ref={fileInputRef}
      type="file"
      accept="image/*"
      className="hidden"
      onChange={(e) => {
        const f = e.target.files?.[0];
        if (f) void handleUpload(f);
        e.target.value = '';
      }}
    />
  );

  // Re-evaluate src whenever blob URLs refresh or retryKey increments.
  void blobUrlVersion;
  const src = sha
    ? retryKey > 0
      ? api.retryBlobUrl(sha, retryKey)
      : api.blobUrl(sha)
    : externalSrc;

  // Automatically recover from an earlier error if a refreshed blob URL became available.
  useEffect(() => {
    if (imgError && src && src !== lastFailedSrcRef.current) {
      setImgError(false);
    }
  }, [imgError, src]);

  if (!sha && !externalSrc) {
    return (
      <NodeViewWrapper className="my-3" contentEditable={false}>
        {hiddenPicker}
        <button
          type="button"
          onClick={() => fileInputRef.current?.click()}
          className="flex w-full cursor-pointer items-center justify-center gap-2 rounded-xl border border-dashed border-[var(--mote-border-strong)] bg-[var(--mote-card)] py-7 text-sm text-[var(--mote-muted)] hover:border-[var(--mote-accent)] hover:text-[var(--mote-fg)]"
        >
          <ImageIcon className="h-4 w-4" />
          <span>Choose an image to upload</span>
        </button>
      </NodeViewWrapper>
    );
  }

  return (
    <NodeViewWrapper className="group relative my-3 text-center" contentEditable={false}>
      {hiddenPicker}

      <div className="relative inline-block max-w-full">
        {/* Hover corner pill (calm at rest, 0pt layout jitter) */}
        <div className="mote-no-print absolute top-2 right-2 z-10 flex items-center gap-1 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface)] px-1.5 py-1 text-[11px] text-[var(--mote-fg)] opacity-0 shadow-md transition-opacity group-hover:opacity-100">
          <button
            type="button"
            title="View full size"
            aria-label="View full size"
            onClick={() => setLightbox(true)}
            className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Maximize2 className="h-3 w-3" />
            Zoom
          </button>
          {editor.isEditable && (
            <>
              <button
                type="button"
                title="Replace image"
                onClick={() => fileInputRef.current?.click()}
                className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
              >
                <RefreshCw className="h-3 w-3" />
                Replace
              </button>
              <button
                type="button"
                title="Delete image"
                onClick={() => deleteNode()}
                className="rounded p-1 text-red-500 hover:bg-red-500/12 cursor-pointer"
              >
                <Trash2 className="h-3 w-3" />
              </button>
            </>
          )}
        </div>

        {imgError ? (
          <div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-red-500/30 bg-red-500/8 px-8 py-6 text-xs text-red-500">
            <span>Image could not be loaded.</span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => {
                  lastFailedSrcRef.current = '';
                  setImgError(false);
                  setRetryKey((k) => k + 1);
                }}
                className="mote-glass-btn rounded-full px-3 py-1 text-[11px] font-medium cursor-pointer"
              >
                Retry
              </button>
              {editor.isEditable && (
                <button
                  type="button"
                  onClick={() => fileInputRef.current?.click()}
                  className="mote-glass-accent rounded-full px-3 py-1 text-[11px] font-medium cursor-pointer"
                >
                  Replace
                </button>
              )}
            </div>
          </div>
        ) : (
          <img
            src={src}
            alt={caption || 'Note image'}
            loading="lazy"
            onError={() => {
              lastFailedSrcRef.current = src;
              setImgError(true);
            }}
            onClick={() => setLightbox(true)}
            className="mx-auto max-h-[520px] max-w-full cursor-zoom-in rounded-xl border border-[var(--mote-border)] object-contain"
          />
        )}
      </div>

      <input
        value={captionDraft}
        onChange={(e) => {
          setCaptionDraft(e.target.value);
          updateAttributes({ caption: e.target.value });
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.preventDefault();
            setCaptionDraft(caption);
            (e.currentTarget as HTMLInputElement).blur();
          } else if (e.key === 'Enter') {
            e.preventDefault();
            (e.currentTarget as HTMLInputElement).blur();
          }
        }}
        placeholder="Add caption…"
        className={`mote-quiet-input mt-1.5 w-full bg-transparent px-2 py-0.5 text-center text-xs text-[var(--mote-muted)] ${
          captionDraft ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 focus:opacity-100'
        }`}
      />

      {lightbox &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            className="mote-fade-in fixed inset-0 z-[80] flex items-center justify-center bg-black/78 p-6"
            onClick={() => setLightbox(false)}
          >
            <button
              type="button"
              aria-label="Close image preview"
              onClick={() => setLightbox(false)}
              className="absolute top-4 right-4 rounded-full bg-white/15 p-2 text-white hover:bg-white/25 cursor-pointer"
            >
              <X className="h-5 w-5" />
            </button>
            <img
              src={src}
              alt={caption}
              onClick={(e) => e.stopPropagation()}
              className="mote-sheet-in max-h-[90vh] max-w-[92vw] rounded-xl object-contain"
            />
          </div>,
          document.body,
        )}
    </NodeViewWrapper>
  );
}

export const MoteImageExtension = Node.create({
  name: 'moteImage',
  group: 'block',
  atom: true,
  draggable: true,
  addAttributes() {
    return {
      sha256: { default: '' },
      src: { default: '' },
      caption: { default: '' },
      width: { default: null },
      height: { default: null },
      mimeType: { default: '' },
      autoPick: { default: false },
    };
  },
  parseHTML() {
    return [{ tag: 'figure[data-mote-image]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['figure', mergeAttributes(HTMLAttributes, { 'data-mote-image': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteImageView);
  },
});

/* -------------------------------------------------------------------------- */
/* moteAttachment (1-step /file upload + in-app PDF/Media Preview + Download) */
/* -------------------------------------------------------------------------- */
function friendlyMimeLabel(mime: string, filename: string): string {
  const m = mime.toLowerCase();
  if (m === 'application/pdf' || filename.toLowerCase().endsWith('.pdf')) return 'PDF';
  if (m.includes('wordprocessingml') || m.includes('msword')) return 'Word';
  if (m.includes('spreadsheetml') || m.includes('excel') || m === 'text/csv') return 'Spreadsheet';
  if (m.includes('presentationml') || m.includes('powerpoint')) return 'Presentation';
  if (m.includes('zip') || m.includes('tar') || m.includes('gzip')) return 'Archive';
  if (m.startsWith('audio/')) return 'Audio';
  if (m.startsWith('video/')) return 'Video';
  if (m.startsWith('image/')) return 'Image';
  if (m.startsWith('text/')) return 'Text';
  const ext = filename.includes('.') ? filename.split('.').pop()?.toUpperCase() : '';
  return ext || 'File';
}

function MoteAttachmentView({ node, updateAttributes, editor }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const api = ws?.api ?? standaloneApi;
  const pushToast = ws?.pushToast ?? noop;
  const blobUrlVersion = useBlobUrlVersion();
  const sha =
    extractBlobSha256(node.attrs.sha256) ||
    extractBlobSha256(node.attrs.src) ||
    extractBlobSha256(node.attrs.url);
  const filename = String(node.attrs.filename || 'Attachment');
  const mime = String(node.attrs.mimeType || '');
  const sizeBytes = Number(node.attrs.sizeBytes || 0);
  void blobUrlVersion;
  const url = sha ? api.blobUrl(sha) : '';
  const lowerMime = mime.toLowerCase();
  const lowerName = filename.toLowerCase();
  const isAudio = lowerMime.startsWith('audio/') || /\.(mp3|wav|m4a|ogg|flac|aac)$/i.test(lowerName);
  const isVideo = lowerMime.startsWith('video/') || /\.(mp4|webm|mov|m4v|ogv)$/i.test(lowerName);
  const isPdf = lowerMime === 'application/pdf' || lowerName.endsWith('.pdf');
  const label = friendlyMimeLabel(mime, filename);
  const [pdfPreviewOpen, setPdfPreviewOpen] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const autoPickedRef = useRef(false);

  useEffect(() => {
    if (!sha && node.attrs.autoPick && !autoPickedRef.current && editor.isEditable) {
      autoPickedRef.current = true;
      updateAttributes({ autoPick: false });
      setTimeout(() => fileInputRef.current?.click(), 20);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!pdfPreviewOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setPdfPreviewOpen(false);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [pdfPreviewOpen]);

  const handleUpload = async (file: File) => {
    try {
      const up = await api.uploadBlob(file);
      updateAttributes({
        sha256: up.sha256,
        src: '',
        filename: file.name,
        mimeType: up.mime_type,
        sizeBytes: up.size_bytes,
        autoPick: false,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Attachment upload failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  if (!sha) {
    return (
      <NodeViewWrapper className="my-2.5" contentEditable={false}>
        <input
          ref={fileInputRef}
          type="file"
          className="hidden"
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) void handleUpload(f);
            e.target.value = '';
          }}
        />
        <button
          type="button"
          onClick={() => fileInputRef.current?.click()}
          className="flex w-full cursor-pointer items-center justify-center gap-2 rounded-xl border border-dashed border-[var(--mote-border-strong)] bg-[var(--mote-card)] py-5 text-sm text-[var(--mote-muted)] hover:border-[var(--mote-accent)] hover:text-[var(--mote-fg)]"
        >
          <Paperclip className="h-4 w-4" />
          <span>Choose a file to attach</span>
        </button>
      </NodeViewWrapper>
    );
  }

  return (
    <NodeViewWrapper className="my-2.5" contentEditable={false}>
      <div className="mote-card flex flex-col gap-2.5 rounded-xl px-4 py-3">
        <div className="flex items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-3">
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
              <Paperclip className="h-4 w-4" />
            </div>
            <div className="min-w-0">
              <div className="truncate text-sm font-medium">{filename}</div>
              <div className="text-xs text-[var(--mote-muted)]">
                {label} {sizeBytes > 0 ? `· ${(sizeBytes / 1024).toFixed(1)} KB` : ''}
              </div>
              {isAudio && url && <audio controls preload="metadata" src={url} className="mt-2 h-8 max-w-xs" />}
            </div>
          </div>
          {sha && (
            <div className="flex shrink-0 items-center gap-1.5">
              {isPdf && url && (
                <button
                  type="button"
                  onClick={() => setPdfPreviewOpen(true)}
                  className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 text-xs font-medium hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  <Eye className="h-3.5 w-3.5" />
                  Preview
                </button>
              )}
              {window.moteDesktop ? (
                <>
                  <button
                    type="button"
                    onClick={async () => {
                      const res = await window.moteDesktop?.openBlob(sha, filename);
                      if (res && !res.ok) pushToast({ kind: 'error', message: res.error || 'Could not open attachment' });
                    }}
                    className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 text-xs font-medium hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                  >
                    <ExternalLink className="h-3.5 w-3.5" />
                    Open
                  </button>
                  <button
                    type="button"
                    title="Reveal in Folder"
                    onClick={async () => {
                      const res = await window.moteDesktop?.revealBlob(sha);
                      if (res && !res.ok) pushToast({ kind: 'error', message: res.error || 'File not found on disk' });
                    }}
                    className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2 py-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <FolderOpen className="h-3.5 w-3.5" />
                  </button>
                </>
              ) : (
                url && (
                  <a
                    href={url}
                    download={filename}
                    className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 text-xs font-medium hover:bg-[var(--mote-accent-soft)]"
                  >
                    <Download className="h-3.5 w-3.5" />
                    Download
                  </a>
                )
              )}
            </div>
          )}
        </div>
        {isVideo && url && (
          <video
            controls
            playsInline
            preload="metadata"
            src={url}
            className="max-h-[420px] w-full rounded-lg border border-[var(--mote-border)] bg-black/85 object-contain"
          />
        )}
      </div>

      {/* In-app PDF Preview Lightbox */}
      {pdfPreviewOpen &&
        url &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            className="mote-fade-in fixed inset-0 z-[80] flex items-center justify-center bg-black/75 p-6"
            onClick={() => setPdfPreviewOpen(false)}
          >
            <div
              onClick={(e) => e.stopPropagation()}
              className="mote-sheet-in flex h-[88vh] w-[min(960px,92vw)] flex-col overflow-hidden rounded-[22px] border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] shadow-2xl"
            >
              <div className="flex items-center justify-between gap-2 border-b border-[var(--mote-border)] px-4 py-2.5">
                <div className="truncate text-sm font-semibold">{filename}</div>
                <div className="flex shrink-0 items-center gap-1.5">
                  <a
                    href={url}
                    target="_blank"
                    rel="noopener noreferrer"
                    title="Open in new tab"
                    className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2 py-1 text-xs font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)]"
                  >
                    <ExternalLink className="h-3.5 w-3.5" />
                    Open
                  </a>
                  <button
                    type="button"
                    aria-label="Close PDF preview"
                    onClick={() => setPdfPreviewOpen(false)}
                    className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <X className="h-4 w-4" />
                  </button>
                </div>
              </div>
              <iframe title={filename} src={url} className="h-full w-full flex-1 border-0 bg-white" />
            </div>
          </div>,
          document.body,
        )}
    </NodeViewWrapper>
  );
}

export const MoteAttachmentExtension = Node.create({
  name: 'moteAttachment',
  group: 'block',
  atom: true,
  addAttributes() {
    return {
      sha256: { default: '' },
      src: { default: '' },
      filename: { default: '' },
      mimeType: { default: '' },
      sizeBytes: { default: 0 },
      autoPick: { default: false },
    };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-attachment]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-attachment': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteAttachmentView);
  },
});

/* -------------------------------------------------------------------------- */
/* Embedded Blocks: moteEmbed (![[Note#Heading]]), moteCollection, Whiteboard */
/* -------------------------------------------------------------------------- */
function extractJsonText(node: JSONContent): string {
  if (typeof node.text === 'string') return node.text;
  if (!Array.isArray(node.content)) return '';
  return node.content.map(extractJsonText).join('');
}

function extractHeadingSectionText(doc: JSONContent | null, headingTarget: string): string | null {
  if (!doc || !Array.isArray(doc.content) || !headingTarget.trim()) return null;
  const want = headingTarget.trim().toLowerCase();
  let capturing = false;
  let startLevel = 6;
  const lines: string[] = [];

  for (const child of doc.content) {
    if (child.type === 'heading') {
      const hText = extractJsonText(child).trim();
      const lvl = Number(child.attrs?.level || 2);
      if (!capturing) {
        if (hText.toLowerCase() === want || hText.toLowerCase().includes(want)) {
          capturing = true;
          startLevel = lvl;
        }
      } else if (lvl <= startLevel) {
        break;
      } else if (hText) {
        lines.push(hText);
      }
    } else if (child.type === 'toggleHeading') {
      const summaryNode = child.content?.[0];
      const hText = summaryNode ? extractJsonText(summaryNode).trim() : '';
      const lvl = Number(child.attrs?.level || 2);
      if (!capturing) {
        if (hText.toLowerCase() === want || hText.toLowerCase().includes(want)) {
          const bodyNode = child.content?.[1];
          return bodyNode ? extractJsonText(bodyNode).trim().slice(0, 480) : '';
        }
      } else if (lvl <= startLevel) {
        break;
      }
    } else if (capturing) {
      const t = extractJsonText(child).trim();
      if (t) lines.push(t);
      if (lines.join('\n').length >= 480) break;
    }
  }
  return capturing ? lines.join('\n').slice(0, 480) : null;
}

function MoteEmbedView({ node, updateAttributes }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const api = ws?.api ?? standaloneApi;
  const workspace = ws?.workspace ?? null;
  const navigate = ws?.navigate ?? noop;
  const pushToast = ws?.pushToast ?? noop;
  const refreshWorkspace = ws?.refreshWorkspace ?? (async () => {});
  const target = String(node.attrs.target || '');
  const targetId = String(node.attrs.targetId || '');
  const heading = String(node.attrs.heading || '');
  const [excerpt, setExcerpt] = useState('');
  const [creating, setCreating] = useState(false);

  const match = workspace?.notes.find(
    (n) => !n.deleted_at && ((targetId && n.id === targetId) || (target && n.title.toLowerCase() === target.toLowerCase())),
  );

  useEffect(() => {
    if (!match) {
      setExcerpt('');
      return;
    }
    let active = true;
    void api
      .getNote(match.id)
      .then((detail) => {
        if (!active) return;
        if (heading) {
          const sec = extractHeadingSectionText(detail.content_json, heading);
          if (sec !== null) {
            setExcerpt(sec || '(Empty section)');
            return;
          }
        }
        setExcerpt(detail.plain_text?.slice(0, 420) || detail.excerpt || '');
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [api, heading, match]);

  const handleCreateMissing = async () => {
    if (creating || !target.trim()) return;
    setCreating(true);
    try {
      const created = await api.createNote({ title: target.trim() });
      await refreshWorkspace();
      updateAttributes({ targetId: created.id, target: created.title });
      pushToast({ kind: 'success', message: `Created and linked "${created.title}"` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Create note failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setCreating(false);
    }
  };

  return (
    <NodeViewWrapper className="my-3" contentEditable={false}>
      <div className="rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] p-3.5 transition-colors hover:border-[var(--mote-accent)]/40">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-xs font-semibold text-[var(--mote-accent)]">
            <FileText className="h-3.5 w-3.5" />
            <span>
              {match?.title || target || 'Embedded Note'}
              {heading ? ` · #${heading}` : ''}
            </span>
          </div>
          {match ? (
            <button
              type="button"
              onClick={(e) =>
                navigate({ kind: 'note', noteId: match.id, heading: heading || undefined }, { split: e.metaKey || e.ctrlKey })
              }
              className="inline-flex items-center gap-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              Open <ExternalLink className="h-3 w-3" />
            </button>
          ) : target.trim() ? (
            <button
              type="button"
              disabled={creating}
              onClick={() => void handleCreateMissing()}
              className="inline-flex items-center gap-1 rounded-md bg-[var(--mote-accent-soft)] px-2 py-0.5 text-xs font-medium text-[var(--mote-accent)] hover:opacity-85 disabled:opacity-50 cursor-pointer"
            >
              <FilePlus2 className="h-3 w-3" />
              {creating ? 'Creating…' : 'Create & link'}
            </button>
          ) : null}
        </div>
        <p className="mt-1.5 whitespace-pre-wrap text-sm leading-relaxed text-[var(--mote-muted)]">
          {excerpt || (match ? 'Empty note' : 'Target note does not exist yet')}
        </p>
      </div>
    </NodeViewWrapper>
  );
}

export const MoteEmbedExtension = Node.create({
  name: 'moteEmbed',
  group: 'block',
  atom: true,
  addAttributes() {
    return { target: { default: '' }, targetId: { default: '' }, heading: { default: '' } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-embed]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-embed': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteEmbedView);
  },
});

const LazyCollectionView = lazy(() => import('../../views/CollectionView'));

function MoteCollectionEmbedView({ node, deleteNode, editor }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const workspace = ws?.workspace ?? null;
  const navigate = ws?.navigate ?? noop;
  const colId = String(node.attrs.collectionId || node.attrs.databaseId || '');
  const col = workspace?.databases.find((d) => !d.deleted_at && d.id === colId);

  if (!col) {
    return (
      <NodeViewWrapper className="my-3" contentEditable={false}>
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/35 bg-amber-500/8 px-4 py-3 text-xs">
          <div className="flex items-center gap-2 text-amber-700 dark:text-amber-300">
            <Layers className="h-4 w-4 shrink-0" />
            <span>
              Embedded Collection “{String(node.attrs.title || colId || 'Unknown')}” was moved to Trash or removed.
            </span>
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={() => navigate({ kind: 'settings', tab: 'trash' })}
              className="rounded-md border border-amber-500/35 px-2.5 py-1 font-medium hover:bg-amber-500/15 cursor-pointer"
            >
              Open Trash
            </button>
            {editor.isEditable && (
              <button
                type="button"
                onClick={() => deleteNode()}
                className="rounded-md px-2 py-1 text-red-500 hover:bg-red-500/10 cursor-pointer"
              >
                Remove block
              </button>
            )}
          </div>
        </div>
      </NodeViewWrapper>
    );
  }

  return (
    <NodeViewWrapper className="my-3" contentEditable={false}>
      <Suspense fallback={<div className="mote-card rounded-2xl p-4 text-xs text-[var(--mote-muted)]">Loading Collection…</div>}>
        <LazyCollectionView collectionId={col.id} embedded />
      </Suspense>
    </NodeViewWrapper>
  );
}

export const MoteCollectionExtension = Node.create({
  name: 'moteCollection',
  group: 'block',
  atom: true,
  addAttributes() {
    return { collectionId: { default: '' }, databaseId: { default: '' }, title: { default: '' } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-collection]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-collection': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteCollectionEmbedView);
  },
});

function MoteWhiteboardEmbedView({ node, deleteNode, editor }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const workspace = ws?.workspace ?? null;
  const docDark = useDocumentDark();
  const isDark = ws ? ws.isDark : docDark;
  const navigate = ws?.navigate ?? noop;
  const wbId = String(node.attrs.whiteboardId || '');
  const wb = workspace?.whiteboards.find((w) => !w.deleted_at && w.id === wbId);
  const [modalOpen, setModalOpen] = useState(false);
  const [previewOpen, setPreviewOpen] = useState(false);

  const adaptedSvg = wb?.thumbnail_svg ? adaptSvgForDarkMode(wb.thumbnail_svg, isDark) : '';

  useEffect(() => {
    if (!previewOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setPreviewOpen(false);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [previewOpen]);

  if (!wb) {
    return (
      <NodeViewWrapper className="my-3" contentEditable={false}>
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/35 bg-amber-500/8 px-4 py-3 text-xs">
          <div className="flex items-center gap-2 text-amber-700 dark:text-amber-300">
            <Shapes className="h-4 w-4 shrink-0" />
            <span>Embedded Canvas “{String(node.attrs.title || wbId || 'Unknown')}” was moved to Trash or removed.</span>
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={() => navigate({ kind: 'settings', tab: 'trash' })}
              className="rounded-md border border-amber-500/35 px-2.5 py-1 font-medium hover:bg-amber-500/15 cursor-pointer"
            >
              Open Trash
            </button>
            {editor.isEditable && (
              <button
                type="button"
                onClick={() => deleteNode()}
                className="rounded-md px-2 py-1 text-red-500 hover:bg-red-500/10 cursor-pointer"
              >
                Remove block
              </button>
            )}
          </div>
        </div>
      </NodeViewWrapper>
    );
  }

  return (
    <NodeViewWrapper className="group relative my-3" contentEditable={false}>
      <div className="mote-card relative overflow-hidden rounded-[18px] transition-colors hover:border-[var(--mote-accent)]/45">
        {/* Unified 38px Header Bar: Title + count left, inline hover actions right (zero border-straddling overlay!) */}
        <div className="flex h-[38px] items-center justify-between gap-2 border-b-[0.5px] border-[var(--mote-border)] px-3.5 text-xs">
          <div className="flex min-w-0 items-center gap-2 font-semibold">
            <Shapes className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />
            <span className="truncate text-[var(--mote-fg)]">{wb.title || String(node.attrs.title || 'Canvas')}</span>
            <span className="shrink-0 text-[11px] font-normal text-[var(--mote-muted)]">
              · {wb.element_count} element{wb.element_count === 1 ? '' : 's'}
            </span>
          </div>

          <div className="mote-no-print flex shrink-0 items-center gap-0.5 text-[11px] opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100">
            <button
              type="button"
              title="Edit Canvas in modal"
              onClick={() => setModalOpen(true)}
              className="inline-flex h-[24px] items-center rounded-full bg-[var(--mote-accent-soft)] px-2.5 font-medium text-[var(--mote-accent)] hover:opacity-90 cursor-pointer"
            >
              Edit Canvas
            </button>
            {adaptedSvg && (
              <button
                type="button"
                title="Preview Canvas fullscreen"
                onClick={() => setPreviewOpen(true)}
                className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Eye className="h-3.5 w-3.5" />
              </button>
            )}
            <button
              type="button"
              title="Open full page"
              onClick={() => navigate({ kind: 'whiteboard', whiteboardId: wb.id })}
              className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <ExternalLink className="h-3.5 w-3.5" />
            </button>
            {editor.isEditable && (
              <button
                type="button"
                title="Remove block"
                onClick={() => deleteNode()}
                className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-red-500 hover:bg-red-500/10 cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
        </div>

        <div
          onClick={() => setModalOpen(true)}
          title="Click to edit Canvas"
          className="flex h-[232px] cursor-pointer items-center justify-center bg-[var(--mote-surface-subtle)]/40 p-4 transition-colors hover:bg-[var(--mote-surface-subtle)]/70"
        >
          {adaptedSvg ? (
            <div
              className="flex h-full w-full items-center justify-center [&>svg]:max-h-full [&>svg]:max-w-full [&>svg]:h-full [&>svg]:w-full"
              dangerouslySetInnerHTML={{ __html: adaptedSvg }}
            />
          ) : (
            <span className="text-xs text-[var(--mote-muted)]">Click to draw on Canvas</span>
          )}
        </div>
      </div>

      {/* In-place 1320×840 Canvas Modal Editor (never ejects user from Note!) */}
      {modalOpen && <WhiteboardModal whiteboardId={wb.id} onClose={() => setModalOpen(false)} />}

      {/* SVG Preview Lightbox */}
      {previewOpen &&
        adaptedSvg &&
        createPortal(
          <div
            className="fixed inset-0 z-[80] flex items-center justify-center bg-black/75 p-6"
            onClick={() => setPreviewOpen(false)}
          >
            <button
              type="button"
              aria-label="Close canvas preview"
              onClick={() => setPreviewOpen(false)}
              className="absolute top-4 right-4 rounded-full bg-white/15 p-2 text-white hover:bg-white/25 cursor-pointer"
            >
              <X className="h-5 w-5" />
            </button>
            <div
              onClick={(e) => e.stopPropagation()}
              className="max-h-[90vh] max-w-[92vw] overflow-auto rounded-2xl bg-[var(--mote-surface-solid)] p-6 shadow-2xl [&>svg]:max-h-[82vh] [&>svg]:w-auto"
              dangerouslySetInnerHTML={{ __html: adaptedSvg }}
            />
          </div>,
          document.body,
        )}
    </NodeViewWrapper>
  );
}

export const MoteWhiteboardExtension = Node.create({
  name: 'moteWhiteboard',
  group: 'block',
  atom: true,
  addAttributes() {
    return { whiteboardId: { default: '' }, title: { default: '' }, height: { default: 280 } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-whiteboard]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-whiteboard': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteWhiteboardEmbedView);
  },
});

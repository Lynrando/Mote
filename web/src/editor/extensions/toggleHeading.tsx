import { useEffect, useState } from 'react';
import type { Fragment, Node as PMNode } from '@tiptap/pm/model';
import { TextSelection } from '@tiptap/pm/state';
import {
  InputRule,
  Node,
  NodeViewContent,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  mergeAttributes,
  type Editor,
  type ReactNodeViewProps,
} from '@tiptap/react';
import type { ToggleHeadingLevel } from '../types';
import { isEditorComposing } from './imeGuard';

function clampToggleLevel(raw: unknown): ToggleHeadingLevel {
  const n = Number(raw);
  if (n === 1 || n === 2 || n === 3 || n === 4) return n;
  return 2;
}

function isToggleNodeName(name: string): boolean {
  return name === 'toggleHeading' || name === 'toggleBlock';
}

function ToggleNodeView({ node, updateAttributes, editor }: ReactNodeViewProps) {
  const isHeading = node.type.name === 'toggleHeading';
  const level = isHeading ? clampToggleLevel(node.attrs.level) : null;
  const attrOpen = node.attrs.open !== false;
  // Allow collapsing/expanding smoothly in readOnly previews without mutating editor doc
  const [readonlyOpen, setReadonlyOpen] = useState(attrOpen);

  useEffect(() => {
    setReadonlyOpen(attrOpen);
  }, [attrOpen]);

  const isOpen = editor.isEditable ? attrOpen : readonlyOpen;

  const handleToggle = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    if (editor.isEditable) {
      updateAttributes({ open: !attrOpen });
    } else {
      setReadonlyOpen((prev) => !prev);
    }
  };

  return (
    <NodeViewWrapper
      className={`mote-toggle ${isHeading && level ? `mote-toggle--h${level}` : 'mote-toggle--block'} ${
        isOpen ? 'is-open' : 'is-collapsed'
      }`}
      data-type={node.type.name}
      data-level={isHeading && level ? String(level) : undefined}
      data-open={isOpen ? 'true' : 'false'}
    >
      <button
        type="button"
        contentEditable={false}
        className="mote-toggle-trigger"
        aria-label={isOpen ? '折叠内容' : '展开内容'}
        aria-expanded={isOpen}
        onMouseDown={(e) => e.preventDefault()}
        onClick={handleToggle}
      >
        <svg
          className="mote-toggle-chevron"
          viewBox="0 0 10 10"
          width="10"
          height="10"
          aria-hidden="true"
        >
          <path d="M2.5 1.5L8 5L2.5 8.5Z" fill="currentColor" />
        </svg>
      </button>

      <NodeViewContent className="mote-toggle-inner" />
    </NodeViewWrapper>
  );
}

function buildToggleNode(
  schema: Editor['state']['schema'],
  nodeName: 'toggleHeading' | 'toggleBlock',
  attrs: Record<string, unknown>,
  summaryContent?: Fragment | PMNode | PMNode[] | null,
): PMNode | null {
  const toggleType = schema.nodes[nodeName];
  const summaryType = schema.nodes.toggleHeadingSummary;
  const contentType = schema.nodes.toggleHeadingContent;
  const paragraphType = schema.nodes.paragraph;
  if (!toggleType || !summaryType || !contentType || !paragraphType) return null;

  const summary = summaryType.create(null, summaryContent ?? undefined);
  const body = contentType.create(null, paragraphType.create());
  return toggleType.create(attrs, [summary, body]);
}

function convertOrInsertToggle(
  editor: Editor,
  nodeName: 'toggleHeading' | 'toggleBlock',
  attrs: Record<string, unknown>,
): boolean {
  const { state, view } = editor;
  const { $from } = state.selection;
  const targetType = state.schema.nodes[nodeName];
  if (!targetType) return false;

  // Already inside a toggleHeadingSummary -> convert its parent toggle in place
  if ($from.parent.type.name === 'toggleHeadingSummary' && $from.depth >= 2) {
    const toggleDepth = $from.depth - 1;
    const toggleNode = $from.node(toggleDepth);
    if (isToggleNodeName(toggleNode.type.name)) {
      const togglePos = $from.before(toggleDepth);
      const tr = state.tr.setNodeMarkup(togglePos, targetType, {
        ...attrs,
        open: toggleNode.attrs.open !== false,
      });
      view.dispatch(tr.scrollIntoView());
      return true;
    }
  }

  // Convert current paragraph / heading textblock into a toggle preserving inline text
  if (
    ($from.parent.type.name === 'paragraph' || $from.parent.type.name === 'heading') &&
    $from.depth >= 1
  ) {
    const parentDepth = $from.depth - 1;
    const parentNode = $from.node(parentDepth);
    const indexInParent = $from.index(parentDepth);
    const blockStart = $from.before($from.depth);
    const blockEnd = $from.after($from.depth);
    const inlineContent = $from.parent.content;
    const toggleNode = buildToggleNode(
      state.schema,
      nodeName,
      attrs,
      inlineContent.size > 0 ? inlineContent : null,
    );
    if (
      toggleNode &&
      parentNode.canReplaceWith(indexInParent, indexInParent + 1, targetType)
    ) {
      const tr = state.tr.replaceWith(blockStart, blockEnd, toggleNode);
      const caretPos = Math.min(blockStart + 2 + inlineContent.size, tr.doc.content.size);
      tr.setSelection(TextSelection.create(tr.doc, caretPos));
      view.dispatch(tr.scrollIntoView());
      return true;
    }
  }

  // Fallback: insert a new toggle node at current selection
  const fallbackNode = buildToggleNode(state.schema, nodeName, attrs);
  if (!fallbackNode) return false;
  const insertPos = state.selection.from;
  const tr = state.tr.replaceSelectionWith(fallbackNode);
  const resolved = tr.doc.resolve(Math.min(insertPos + 2, tr.doc.content.size));
  tr.setSelection(TextSelection.near(resolved));
  view.dispatch(tr.scrollIntoView());
  return true;
}

export function setToggleHeading(editor: Editor, level: ToggleHeadingLevel = 2): boolean {
  return convertOrInsertToggle(editor, 'toggleHeading', {
    level: clampToggleLevel(level),
    open: true,
  });
}

export function setToggleBlock(editor: Editor): boolean {
  return convertOrInsertToggle(editor, 'toggleBlock', { open: true });
}

export function toggleActiveToggleOpen(editor: Editor): boolean {
  const { state, view } = editor;
  const { $from } = state.selection;
  for (let depth = $from.depth; depth > 0; depth -= 1) {
    const node = $from.node(depth);
    if (isToggleNodeName(node.type.name)) {
      const pos = $from.before(depth);
      const tr = state.tr.setNodeMarkup(pos, undefined, {
        ...node.attrs,
        open: node.attrs.open === false,
      });
      view.dispatch(tr);
      return true;
    }
  }
  return false;
}

export const ToggleHeadingSummary = Node.create({
  name: 'toggleHeadingSummary',
  content: 'inline*',
  defining: true,
  isolating: true,

  parseHTML() {
    return [{ tag: 'div[data-type="toggleHeadingSummary"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'toggleHeadingSummary',
        class: 'mote-toggle-summary',
      }),
      0,
    ];
  },
});

export const ToggleHeadingContent = Node.create({
  name: 'toggleHeadingContent',
  content: 'block+',
  defining: true,
  isolating: true,

  parseHTML() {
    return [{ tag: 'div[data-type="toggleHeadingContent"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'toggleHeadingContent',
        class: 'mote-toggle-content',
      }),
      0,
    ];
  },
});

export const ToggleHeading = Node.create({
  name: 'toggleHeading',
  group: 'block',
  content: 'toggleHeadingSummary toggleHeadingContent',
  defining: true,

  addAttributes() {
    return {
      level: {
        default: 2 as ToggleHeadingLevel,
        parseHTML: (el) => clampToggleLevel(el.getAttribute('data-level')),
        renderHTML: (attrs) => ({
          'data-level': String(clampToggleLevel(attrs.level)),
        }),
      },
      open: {
        default: true,
        parseHTML: (el) => el.getAttribute('data-open') !== 'false',
        renderHTML: (attrs) => ({
          'data-open': attrs.open === false ? 'false' : 'true',
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="toggleHeading"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    const level = clampToggleLevel(HTMLAttributes['data-level']);
    const isOpen = HTMLAttributes['data-open'] !== 'false';
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'toggleHeading',
        class: `mote-toggle mote-toggle--h${level} ${isOpen ? 'is-open' : 'is-collapsed'}`,
      }),
      0,
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(ToggleNodeView);
  },

  addInputRules() {
    const editor = this.editor;
    return [
      new InputRule({
        find: /^>(#{1,4})\s$/,
        handler: ({ state, range, match }) => {
          if (isEditorComposing(editor)) return null;
          const hashes = match[1];
          if (!hashes) return null;
          const level = clampToggleLevel(hashes.length);
          const $start = state.doc.resolve(range.from);
          if ($start.parent.type.name !== 'paragraph') return null;

          const blockStart = $start.before($start.depth);
          const blockEnd = $start.after($start.depth);
          const trailingSlice = state.doc.slice(range.to, blockEnd - 1);
          const toggleNode = buildToggleNode(
            state.schema,
            'toggleHeading',
            { level, open: true },
            trailingSlice.content.size > 0 ? trailingSlice.content : null,
          );
          if (!toggleNode) return null;

          const { tr } = state;
          tr.replaceWith(blockStart, blockEnd, toggleNode);
          tr.setSelection(TextSelection.create(tr.doc, blockStart + 2));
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
        const { $from, $to } = selection;

        // 1) Enter inside toggleHeadingSummary: auto-expand and move focus into first block of content
        if ($from.parent.type.name === 'toggleHeadingSummary' && $from.depth >= 2) {
          const toggleDepth = $from.depth - 1;
          const toggleNode = $from.node(toggleDepth);
          if (!isToggleNodeName(toggleNode.type.name)) return false;

          const togglePos = $from.before(toggleDepth);
          const summaryNode = toggleNode.child(0);
          const contentNode = toggleNode.child(1);
          const summaryType = state.schema.nodes.toggleHeadingSummary;
          const contentType = state.schema.nodes.toggleHeadingContent;
          const paragraphType = state.schema.nodes.paragraph;
          if (!summaryType || !contentType || !paragraphType) return false;

          const tr = state.tr;
          const atEndOfSummary =
            selection.empty && $from.parentOffset === summaryNode.content.size;

          if (atEndOfSummary) {
            if (toggleNode.attrs.open === false) {
              tr.setNodeMarkup(togglePos, undefined, {
                ...toggleNode.attrs,
                open: true,
              });
            }
            const contentPos = togglePos + 1 + summaryNode.nodeSize;
            const firstInnerPos = Math.min(contentPos + 1, tr.doc.content.size);
            tr.setSelection(TextSelection.near(tr.doc.resolve(firstInnerPos)));
            view.dispatch(tr.scrollIntoView());
            return true;
          }

          // Cursor in middle of summary: split remaining text into the top of toggleHeadingContent
          const beforeContent = summaryNode.content.cut(0, $from.parentOffset);
          const afterContent =
            $to.parent === $from.parent
              ? summaryNode.content.cut($to.parentOffset)
              : summaryNode.content.cut($from.parentOffset);

          const newSummary = summaryType.create(null, beforeContent);
          const existingChildren: PMNode[] = [];
          contentNode.forEach((child) => existingChildren.push(child));

          const firstChild = existingChildren[0];
          const firstIsEmptyPara =
            existingChildren.length === 1 &&
            firstChild != null &&
            firstChild.type.name === 'paragraph' &&
            firstChild.content.size === 0;

          const nextChildren: PMNode[] =
            afterContent.size > 0
              ? firstIsEmptyPara
                ? [paragraphType.create(null, afterContent)]
                : [paragraphType.create(null, afterContent), ...existingChildren]
              : existingChildren;

          const newContent = contentType.create(null, nextChildren);
          const newToggle = toggleNode.type.create(
            { ...toggleNode.attrs, open: true },
            [newSummary, newContent],
          );

          tr.replaceWith(togglePos, togglePos + toggleNode.nodeSize, newToggle);
          const contentPos = togglePos + 1 + newSummary.nodeSize;
          const firstInnerPos = Math.min(contentPos + 2, tr.doc.content.size);
          tr.setSelection(TextSelection.near(tr.doc.resolve(firstInnerPos)));
          view.dispatch(tr.scrollIntoView());
          return true;
        }

        // 2) Double-Enter on trailing empty paragraph inside toggleHeadingContent exits toggle smoothly
        if (selection.empty) {
          for (let depth = $from.depth; depth > 1; depth -= 1) {
            const ancestor = $from.node(depth);
            if (ancestor.type.name === 'toggleHeadingContent') {
              const toggleDepth = depth - 1;
              const toggleNode = $from.node(toggleDepth);
              if (!isToggleNodeName(toggleNode.type.name)) break;
              const isLastChild = $from.index(depth) === ancestor.childCount - 1;
              const isEmptyPara =
                $from.parent.type.name === 'paragraph' && $from.parent.content.size === 0;
              if (isLastChild && isEmptyPara && ancestor.childCount > 1) {
                const toggleAfterPos = $from.after(toggleDepth);
                const emptyParaFrom = $from.before($from.depth);
                const emptyParaTo = $from.after($from.depth);
                const paragraphType = state.schema.nodes.paragraph;
                if (!paragraphType) return false;

                const tr = state.tr;
                tr.delete(emptyParaFrom, emptyParaTo);
                const mappedAfter = tr.mapping.map(toggleAfterPos);
                const insertPos = Math.min(mappedAfter, tr.doc.content.size);
                tr.insert(insertPos, paragraphType.create());
                tr.setSelection(
                  TextSelection.near(tr.doc.resolve(Math.min(insertPos + 1, tr.doc.content.size))),
                );
                view.dispatch(tr.scrollIntoView());
                return true;
              }
              break;
            }
          }
        }

        return false;
      },

      Backspace: () => {
        if (isEditorComposing(this.editor)) return false;
        const { state, view } = this.editor;
        const { selection } = state;
        if (!selection.empty) return false;
        const { $from } = selection;

        if (
          $from.parent.type.name === 'toggleHeadingSummary' &&
          $from.parentOffset === 0 &&
          $from.depth >= 2
        ) {
          const toggleDepth = $from.depth - 1;
          const toggleNode = $from.node(toggleDepth);
          if (!isToggleNodeName(toggleNode.type.name)) return false;

          const paragraphType = state.schema.nodes.paragraph;
          if (!paragraphType) return false;

          const toggleStart = $from.before(toggleDepth);
          const toggleEnd = $from.after(toggleDepth);
          const summaryNode = toggleNode.child(0);
          const contentNode = toggleNode.child(1);

          // Unwrap toggle gracefully into a normal paragraph (plus any non-empty body blocks)
          const replacementBlocks: PMNode[] = [paragraphType.create(null, summaryNode.content)];
          const contentIsSingleEmptyPara =
            contentNode.childCount === 1 &&
            contentNode.firstChild?.type.name === 'paragraph' &&
            contentNode.firstChild.content.size === 0;

          if (!contentIsSingleEmptyPara) {
            contentNode.forEach((child) => replacementBlocks.push(child));
          }

          const tr = state.tr.replaceWith(toggleStart, toggleEnd, replacementBlocks);
          tr.setSelection(
            TextSelection.create(tr.doc, Math.min(toggleStart + 1, tr.doc.content.size)),
          );
          view.dispatch(tr.scrollIntoView());
          return true;
        }

        return false;
      },

      ArrowDown: () => {
        if (isEditorComposing(this.editor)) return false;
        const { state, view } = this.editor;
        const { selection } = state;
        if (!selection.empty) return false;
        const { $from } = selection;
        if ($from.parent.type.name !== 'toggleHeadingSummary' || $from.depth < 2) return false;

        const toggleDepth = $from.depth - 1;
        const toggleNode = $from.node(toggleDepth);
        if (!isToggleNodeName(toggleNode.type.name) || toggleNode.attrs.open !== false) {
          return false;
        }

        // Skip over collapsed hidden toggleHeadingContent
        const afterToggle = $from.after(toggleDepth);
        if (afterToggle < state.doc.content.size) {
          const tr = state.tr.setSelection(
            TextSelection.near(state.doc.resolve(afterToggle), 1),
          );
          view.dispatch(tr.scrollIntoView());
          return true;
        }
        return true;
      },

      ArrowRight: () => {
        if (isEditorComposing(this.editor)) return false;
        const { state, view } = this.editor;
        const { selection } = state;
        if (!selection.empty) return false;
        const { $from } = selection;
        if (
          $from.parent.type.name !== 'toggleHeadingSummary' ||
          $from.parentOffset !== $from.parent.content.size ||
          $from.depth < 2
        ) {
          return false;
        }

        const toggleDepth = $from.depth - 1;
        const toggleNode = $from.node(toggleDepth);
        if (!isToggleNodeName(toggleNode.type.name) || toggleNode.attrs.open !== false) {
          return false;
        }

        const afterToggle = $from.after(toggleDepth);
        if (afterToggle < state.doc.content.size) {
          const tr = state.tr.setSelection(
            TextSelection.near(state.doc.resolve(afterToggle), 1),
          );
          view.dispatch(tr.scrollIntoView());
          return true;
        }
        return true;
      },

      'Mod-Enter': () => {
        if (isEditorComposing(this.editor)) return false;
        const { $from } = this.editor.state.selection;
        if ($from.parent.type.name === 'toggleHeadingSummary') {
          return toggleActiveToggleOpen(this.editor);
        }
        return false;
      },
    };
  },
});

export const ToggleBlock = Node.create({
  name: 'toggleBlock',
  group: 'block',
  content: 'toggleHeadingSummary toggleHeadingContent',
  defining: true,

  addAttributes() {
    return {
      open: {
        default: true,
        parseHTML: (el) => el.getAttribute('data-open') !== 'false',
        renderHTML: (attrs) => ({
          'data-open': attrs.open === false ? 'false' : 'true',
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="toggleBlock"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    const isOpen = HTMLAttributes['data-open'] !== 'false';
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'toggleBlock',
        class: `mote-toggle mote-toggle--block ${isOpen ? 'is-open' : 'is-collapsed'}`,
      }),
      0,
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(ToggleNodeView);
  },

  addInputRules() {
    const editor = this.editor;
    return [
      new InputRule({
        find: /^>>\s$/,
        handler: ({ state, range }) => {
          if (isEditorComposing(editor)) return null;
          const $start = state.doc.resolve(range.from);
          if ($start.parent.type.name !== 'paragraph') return null;

          const blockStart = $start.before($start.depth);
          const blockEnd = $start.after($start.depth);
          const trailingSlice = state.doc.slice(range.to, blockEnd - 1);
          const toggleNode = buildToggleNode(
            state.schema,
            'toggleBlock',
            { open: true },
            trailingSlice.content.size > 0 ? trailingSlice.content : null,
          );
          if (!toggleNode) return null;

          const { tr } = state;
          tr.replaceWith(blockStart, blockEnd, toggleNode);
          tr.setSelection(TextSelection.create(tr.doc, blockStart + 2));
        },
      }),
    ];
  },
});

export function createToggleExtensions() {
  return [ToggleHeadingSummary, ToggleHeadingContent, ToggleHeading, ToggleBlock];
}

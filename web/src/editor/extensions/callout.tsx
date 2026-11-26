import { useEffect, useRef, useState } from 'react';
import { TextSelection } from '@tiptap/pm/state';
import {
  Node,
  NodeViewContent,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  mergeAttributes,
  wrappingInputRule,
  type ReactNodeViewProps,
} from '@tiptap/react';
import { CALLOUT_VARIANTS, type CalloutVariant } from '../types';
import { getImeGuardStorage, isEditorComposing } from './imeGuard';

const PRESET_EMOJIS = ['💡', 'ℹ️', '⚠️', '📝', '✅', '🔥', '📌', '✨', '❓', '🚀', '📎', '🧠'] as const;

function isCalloutVariant(val: unknown): val is CalloutVariant {
  return val === 'info' || val === 'tip' || val === 'warn' || val === 'note';
}

function CalloutNodeView({ node, updateAttributes, editor }: ReactNodeViewProps) {
  const variant: CalloutVariant = isCalloutVariant(node.attrs.variant) ? node.attrs.variant : 'info';
  const emoji = typeof node.attrs.emoji === 'string' && node.attrs.emoji ? node.attrs.emoji : '💡';
  const [pickerOpen, setPickerOpen] = useState(false);
  const pickerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!pickerOpen) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;

    const handlePointerDown = (e: MouseEvent) => {
      if (pickerRef.current && !pickerRef.current.contains(e.target as globalThis.Node)) {
        setPickerOpen(false);
      }
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        setPickerOpen(false);
      }
    };

    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown, true);
    return () => {
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown, true);
    };
  }, [pickerOpen, editor]);

  const handleSelectVariant = (next: CalloutVariant) => {
    const preset = CALLOUT_VARIANTS.find((v) => v.id === next);
    const currentIsDefault = CALLOUT_VARIANTS.some((v) => v.defaultEmoji === emoji);
    updateAttributes({
      variant: next,
      ...(currentIsDefault && preset ? { emoji: preset.defaultEmoji } : {}),
    });
  };

  return (
    <NodeViewWrapper
      className={`mote-callout mote-callout--${variant}`}
      data-type="callout"
      data-variant={variant}
      data-emoji={emoji}
    >
      <div className="mote-callout-icon-wrap" contentEditable={false} ref={pickerRef}>
        <button
          type="button"
          className="mote-callout-emoji-btn"
          aria-label="切换提示块图标与底色"
          aria-expanded={pickerOpen}
          disabled={!editor.isEditable}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            if (!editor.isEditable) return;
            setPickerOpen((open) => !open);
          }}
        >
          <span aria-hidden="true">{emoji}</span>
        </button>

        {pickerOpen && editor.isEditable && (
          <div className="mote-callout-popover" role="dialog" aria-label="提示块外观">
            <div className="mote-callout-variants">
              {CALLOUT_VARIANTS.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className={`mote-callout-variant-btn mote-callout-variant-btn--${item.id} ${
                    variant === item.id ? 'is-active' : ''
                  }`}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => handleSelectVariant(item.id)}
                >
                  <span className={`mote-callout-swatch mote-callout-swatch--${item.id}`} />
                  <span>{item.label}</span>
                </button>
              ))}
            </div>
            <div className="mote-callout-emoji-grid">
              {PRESET_EMOJIS.map((sym) => (
                <button
                  key={sym}
                  type="button"
                  className={`mote-callout-emoji-choice ${emoji === sym ? 'is-active' : ''}`}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => {
                    updateAttributes({ emoji: sym });
                    setPickerOpen(false);
                  }}
                >
                  {sym}
                </button>
              ))}
            </div>
          </div>
        )}
      </div>

      <NodeViewContent className="mote-callout-body" />
    </NodeViewWrapper>
  );
}

export const Callout = Node.create({
  name: 'callout',
  group: 'block',
  content: 'block+',
  defining: true,

  addAttributes() {
    return {
      variant: {
        default: 'info' as CalloutVariant,
        parseHTML: (el) => {
          const val = el.getAttribute('data-variant');
          return isCalloutVariant(val) ? val : 'info';
        },
        renderHTML: (attrs) => ({
          'data-variant': isCalloutVariant(attrs.variant) ? attrs.variant : 'info',
        }),
      },
      emoji: {
        default: '💡',
        parseHTML: (el) => el.getAttribute('data-emoji') || '💡',
        renderHTML: (attrs) => ({
          'data-emoji': typeof attrs.emoji === 'string' && attrs.emoji ? attrs.emoji : '💡',
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="callout"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'callout',
        class: `mote-callout mote-callout--${HTMLAttributes['data-variant'] ?? 'info'}`,
      }),
      0,
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(CalloutNodeView);
  },

  addKeyboardShortcuts() {
    return {
      Backspace: () => {
        if (isEditorComposing(this.editor)) return false;
        const { selection } = this.editor.state;
        if (!selection.empty) return false;
        const { $from } = selection;
        if ($from.parentOffset !== 0) return false;
        // Check if cursor is at the very beginning of the first child of a callout
        for (let depth = $from.depth; depth > 0; depth -= 1) {
          if ($from.node(depth).type.name === this.name) {
            if ($from.index(depth) === 0 && $from.parent.textContent.length === 0) {
              return this.editor.commands.lift(this.name);
            }
            break;
          }
        }
        return false;
      },
      Enter: () => {
        if (isEditorComposing(this.editor)) return false;
        const { selection } = this.editor.state;
        if (!selection.empty) return false;
        const { $from } = selection;
        // Double-Enter on an empty trailing paragraph inside Callout smoothly exits Callout
        for (let depth = $from.depth; depth > 0; depth -= 1) {
          const ancestor = $from.node(depth);
          if (ancestor.type.name === this.name) {
            const isLastChild = $from.index(depth) === ancestor.childCount - 1;
            const isEmptyPara =
              $from.parent.type.name === 'paragraph' && $from.parent.content.size === 0;
            if (isLastChild && isEmptyPara && ancestor.childCount > 1) {
              const calloutAfterPos = $from.after(depth);
              const emptyParaFrom = $from.before($from.depth);
              const emptyParaTo = $from.after($from.depth);
              const paragraphType = this.editor.schema.nodes.paragraph;
              if (!paragraphType) return false;

              return this.editor
                .chain()
                .command(({ tr, dispatch }) => {
                  if (!dispatch) return true;
                  tr.delete(emptyParaFrom, emptyParaTo);
                  const mappedAfter = tr.mapping.map(calloutAfterPos);
                  const insertPos = Math.min(mappedAfter, tr.doc.content.size);
                  tr.insert(insertPos, paragraphType.create());
                  const resolved = tr.doc.resolve(Math.min(insertPos + 1, tr.doc.content.size));
                  tr.setSelection(TextSelection.near(resolved));
                  return true;
                })
                .run();
            }
            break;
          }
        }
        return false;
      },
    };
  },

  addInputRules() {
    const editor = this.editor;
    return [
      wrappingInputRule({
        find: /^(?::::|!>)\s$/,
        type: this.type,
        getAttributes: () => {
          if (isEditorComposing(editor)) return false;
          return { variant: 'info', emoji: '💡' };
        },
      }),
    ];
  },
});

import { Extension, type Editor } from '@tiptap/react';
import { Plugin, PluginKey } from '@tiptap/pm/state';
import { SuggestionPluginKey } from '@tiptap/suggestion';
import type { RemoteUpdateQueue } from '../../sync/yjsManager';
import { docToMarkdown } from '../markdown';

export interface ImeGuardStorage {
  composing: boolean;
  /** Set by React menus (block menu, lightbox, etc.) so Escape closes them before calling onEscape. */
  activePopupCount: number;
  /** True while an internal DragHandle drag is active (guards against Tiptap v3 #8585 paste rules). */
  isInternalDragging: boolean;
}

export interface ImeGuardOptions {
  getRemoteUpdateQueue: () => RemoteUpdateQueue | undefined;
  getOnComposingChange: () => ((composing: boolean) => void) | undefined;
  getOnSubmitShortcut: () => (() => void) | undefined;
  getOnEscape: () => (() => void) | undefined;
  getOnCopyMarkdown: () => ((markdown: string) => void) | undefined;
  getIsCompact: () => boolean;
}

export function getImeGuardStorage(editor: Editor | null | undefined): ImeGuardStorage | undefined {
  if (!editor) return undefined;
  return (editor.storage as unknown as Record<string, ImeGuardStorage | undefined>).moteImeGuard;
}

export function isEditorComposing(
  editor: Editor | null | undefined,
  event?: Pick<KeyboardEvent, 'isComposing' | 'keyCode'> | null,
): boolean {
  if (event && (event.isComposing || event.keyCode === 229)) {
    return true;
  }
  if (!editor) return false;
  const viewComposing = Boolean((editor.view as { composing?: boolean } | undefined)?.composing);
  const storageComposing = Boolean(getImeGuardStorage(editor)?.composing);
  return viewComposing || storageComposing;
}

export const MoteImeGuardKey = new PluginKey('moteImeGuard');

export const MoteImeGuard = Extension.create<ImeGuardOptions, ImeGuardStorage>({
  name: 'moteImeGuard',
  priority: 950,

  addOptions() {
    return {
      getRemoteUpdateQueue: () => undefined,
      getOnComposingChange: () => undefined,
      getOnSubmitShortcut: () => undefined,
      getOnEscape: () => undefined,
      getOnCopyMarkdown: () => undefined,
      getIsCompact: () => false,
    };
  },

  addStorage(): ImeGuardStorage {
    return {
      composing: false,
      activePopupCount: 0,
      isInternalDragging: false,
    };
  },

  addKeyboardShortcuts() {
    return {
      'Mod-Shift-c': () => {
        if (isEditorComposing(this.editor)) return false;
        const markdown = docToMarkdown(this.editor.state.doc);
        if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
          void navigator.clipboard.writeText(markdown).catch(() => {
            // Clipboard may be unavailable in non-secure contexts; callback still fires
          });
        }
        this.options.getOnCopyMarkdown()?.(markdown);
        return true;
      },
      'Mod-Enter': () => {
        if (isEditorComposing(this.editor)) return false;
        // Let MoteCodeBlock handle Cmd/Ctrl+Enter to smoothly exit code blocks
        if (this.editor.isActive('codeBlock')) return false;
        if (!this.options.getIsCompact()) return false;
        const onSubmit = this.options.getOnSubmitShortcut();
        if (!onSubmit) return false;
        onSubmit();
        return true;
      },
      Escape: () => {
        if (isEditorComposing(this.editor)) return false;
        const suggestionState = SuggestionPluginKey.getState(this.editor.state) as
          | { active?: boolean }
          | undefined;
        if (suggestionState?.active) return false;
        if (this.storage.activePopupCount > 0) return false;
        const onEscape = this.options.getOnEscape();
        if (!onEscape) return false;
        onEscape();
        return true;
      },
    };
  },

  addProseMirrorPlugins() {
    const extension = this;
    let compositionGeneration = 0;

    const handleCompositionStart = () => {
      compositionGeneration += 1;
      if (!extension.storage.composing) {
        extension.storage.composing = true;
        extension.options.getRemoteUpdateQueue()?.pause();
        extension.options.getOnComposingChange()?.(true);
      }
    };

    const handleCompositionEnd = () => {
      const currentGen = compositionGeneration;
      queueMicrotask(() => {
        if (currentGen !== compositionGeneration) return;
        if (!extension.storage.composing) return;
        extension.storage.composing = false;
        extension.options.getRemoteUpdateQueue()?.resume();
        extension.options.getOnComposingChange()?.(false);
      });
    };

    return [
      new Plugin({
        key: MoteImeGuardKey,
        filterTransaction: (tr) => {
          if (extension.storage.composing && tr.getMeta('inputRule')) {
            return false;
          }
          return true;
        },
        props: {
          handleDOMEvents: {
            compositionstart: () => {
              handleCompositionStart();
              return false;
            },
            compositionend: () => {
              handleCompositionEnd();
              return false;
            },
            // Guard internal DragHandle drops from triggering Tiptap PasteRules (#8585)
            drop: (view) => {
              if (extension.storage.isInternalDragging || view.dragging) {
                return false;
              }
              return false;
            },
          },
          // Suppress ProseMirror/Tiptap textInput-driven InputRules if composition flag is still active
          handleTextInput: () => {
            return false;
          },
        },
        view: () => ({
          destroy: () => {
            if (extension.storage.composing) {
              extension.storage.composing = false;
              extension.options.getRemoteUpdateQueue()?.resume();
              extension.options.getOnComposingChange()?.(false);
            }
          },
        }),
      }),
    ];
  },
});

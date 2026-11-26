import { Extension } from '@tiptap/react';
import { TableKit } from '@tiptap/extension-table';
import { isEditorComposing } from './imeGuard';

/**
 * Guard extension layered on top of `@tiptap/extension-table` `TableKit` to:
 * 1. Enforce Mote's simplified table model by disabling cell merging/splitting commands.
 * 2. Guard Tab / Shift-Tab cell navigation during CJK IME composition.
 */
const MoteTableGuard = Extension.create({
  name: 'moteTableGuard',
  priority: 1000,

  addCommands() {
    return {
      mergeCells: () => () => false,
      splitCell: () => () => false,
      mergeOrSplit: () => () => false,
    };
  },

  addKeyboardShortcuts() {
    return {
      Tab: () => {
        if (!this.editor.isActive('table')) return false;
        if (isEditorComposing(this.editor)) return false;
        return this.editor.commands.goToNextCell();
      },
      'Shift-Tab': () => {
        if (!this.editor.isActive('table')) return false;
        if (isEditorComposing(this.editor)) return false;
        return this.editor.commands.goToPreviousCell();
      },
    };
  },
});

export function createMoteTableExtensions() {
  return [
    TableKit.configure({
      table: {
        resizable: false,
        renderWrapper: true,
        allowTableNodeSelection: false,
        HTMLAttributes: {
          class: 'mote-table',
        },
      },
      tableRow: {},
      tableHeader: {},
      tableCell: {},
    }),
    MoteTableGuard,
  ];
}

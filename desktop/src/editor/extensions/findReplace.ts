import { Extension, type Editor } from '@tiptap/react';
import { Plugin, PluginKey, TextSelection } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import type { Node as PMNode } from '@tiptap/pm/model';

export interface FindOptions {
  query: string;
  caseSensitive: boolean;
  wholeWord: boolean;
  useRegex: boolean;
  activeIndex: number;
}

export interface FindMatch {
  from: number;
  to: number;
}

export interface FindPluginState {
  options: FindOptions;
  matches: FindMatch[];
  decorations: DecorationSet;
  regexError: string | null;
}

export const findReplacePluginKey = new PluginKey<FindPluginState>('moteFindReplace');

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function buildRegex(opts: FindOptions): { regex: RegExp | null; error: string | null } {
  const q = opts.query;
  if (!q) return { regex: null, error: null };
  try {
    let pattern = opts.useRegex ? q : escapeRegExp(q);
    if (opts.wholeWord) {
      pattern = `\\b(?:${pattern})\\b`;
    }
    const flags = opts.caseSensitive ? 'g' : 'gi';
    const re = new RegExp(pattern, flags);
    return { regex: re, error: null };
  } catch (err) {
    return { regex: null, error: err instanceof Error ? err.message : 'Invalid regular expression' };
  }
}

function computeMatches(doc: PMNode, opts: FindOptions): { matches: FindMatch[]; decorations: DecorationSet; regexError: string | null } {
  if (!opts.query) {
    return { matches: [], decorations: DecorationSet.empty, regexError: null };
  }
  const { regex, error } = buildRegex(opts);
  if (error || !regex) {
    return { matches: [], decorations: DecorationSet.empty, regexError: error };
  }

  const matches: FindMatch[] = [];
  doc.descendants((node, pos) => {
    if (!node.isTextblock) return true;
    // Build a flat text + position map across inline children so matches spanning bold/italic marks still work
    const chunks: Array<{ text: string; pos: number }> = [];
    let full = '';
    node.forEach((child, offset) => {
      if (child.isText && child.text) {
        chunks.push({ text: child.text, pos: pos + 1 + offset });
        full += child.text;
      } else if (child.isInline) {
        // Inline atom placeholder keeps offsets aligned
        chunks.push({ text: '\ufffc', pos: pos + 1 + offset });
        full += '\ufffc';
      }
    });
    if (!full) return false;

    const indexToDocPos = (charIdx: number): number => {
      let acc = 0;
      for (const ch of chunks) {
        if (charIdx <= acc + ch.text.length) {
          return ch.pos + (charIdx - acc);
        }
        acc += ch.text.length;
      }
      const last = chunks[chunks.length - 1];
      return last ? last.pos + last.text.length : pos + 1;
    };

    regex.lastIndex = 0;
    let m: RegExpExecArray | null;
    while ((m = regex.exec(full)) !== null) {
      if (m[0].length === 0) {
        regex.lastIndex++;
        continue;
      }
      const from = indexToDocPos(m.index);
      const to = indexToDocPos(m.index + m[0].length);
      if (to > from) matches.push({ from, to });
      if (matches.length >= 2000) break;
    }
    return false;
  });

  const safeIdx = matches.length > 0 ? ((opts.activeIndex % matches.length) + matches.length) % matches.length : 0;
  const decos = matches.map((m, i) =>
    Decoration.inline(m.from, m.to, {
      class: i === safeIdx ? 'mote-find-match-active' : 'mote-find-match',
    }),
  );
  return {
    matches,
    decorations: DecorationSet.create(doc, decos),
    regexError: null,
  };
}

export const FindReplaceExtension = Extension.create({
  name: 'moteFindReplace',

  addProseMirrorPlugins() {
    return [
      new Plugin<FindPluginState>({
        key: findReplacePluginKey,
        state: {
          init: () => ({
            options: { query: '', caseSensitive: false, wholeWord: false, useRegex: false, activeIndex: 0 },
            matches: [],
            decorations: DecorationSet.empty,
            regexError: null,
          }),
          apply: (tr, prev) => {
            const meta = tr.getMeta(findReplacePluginKey) as Partial<FindOptions> | undefined;
            const nextOpts = meta ? { ...prev.options, ...meta } : prev.options;
            if (!meta && !tr.docChanged) return prev;
            const { matches, decorations, regexError } = computeMatches(tr.doc, nextOpts);
            const activeIndex = matches.length > 0 ? ((nextOpts.activeIndex % matches.length) + matches.length) % matches.length : 0;
            return {
              options: { ...nextOpts, activeIndex },
              matches,
              decorations,
              regexError,
            };
          },
        },
        props: {
          decorations(state) {
            return findReplacePluginKey.getState(state)?.decorations ?? DecorationSet.empty;
          },
        },
      }),
    ];
  },
});

export function updateFindState(editor: Editor, patch: Partial<FindOptions>): FindPluginState | undefined {
  const tr = editor.state.tr.setMeta(findReplacePluginKey, patch);
  editor.view.dispatch(tr);
  return findReplacePluginKey.getState(editor.state);
}

export function getFindState(editor: Editor | null): FindPluginState | undefined {
  if (!editor) return undefined;
  return findReplacePluginKey.getState(editor.state);
}

export function jumpToFindMatch(editor: Editor, index: number): FindPluginState | undefined {
  const state = updateFindState(editor, { activeIndex: index });
  if (!state || state.matches.length === 0) return state;
  const idx = ((index % state.matches.length) + state.matches.length) % state.matches.length;
  const match = state.matches[idx];
  if (!match) return state;

  // Auto-expand any collapsed toggleHeading or toggleBlock containing this match
  const $pos = editor.state.doc.resolve(match.from);
  let tr = editor.state.tr;
  let expanded = false;
  for (let d = $pos.depth; d > 0; d--) {
    const ancestor = $pos.node(d);
    if ((ancestor.type.name === 'toggleHeading' || ancestor.type.name === 'toggleBlock') && ancestor.attrs.open === false) {
      tr = tr.setNodeMarkup($pos.before(d), undefined, { ...ancestor.attrs, open: true });
      expanded = true;
    }
  }
  tr = tr.setSelection(TextSelection.create(tr.doc, match.from, match.to)).scrollIntoView();
  if (expanded || true) {
    editor.view.dispatch(tr);
  }
  return findReplacePluginKey.getState(editor.state);
}

export function replaceCurrentMatch(editor: Editor, replacement: string): boolean {
  const state = getFindState(editor);
  if (!state || state.matches.length === 0) return false;
  const match = state.matches[state.options.activeIndex];
  if (!match) return false;
  const tr = editor.state.tr.insertText(replacement, match.from, match.to);
  editor.view.dispatch(tr);
  // Advance to next match cleanly
  const nextState = getFindState(editor);
  if (nextState && nextState.matches.length > 0) {
    jumpToFindMatch(editor, state.options.activeIndex % nextState.matches.length);
  }
  return true;
}

export function replaceAllMatches(editor: Editor, replacement: string): number {
  const state = getFindState(editor);
  if (!state || state.matches.length === 0) return 0;
  let tr = editor.state.tr;
  // Replace in reverse document order so earlier positions remain valid (single undoable transaction!)
  for (let i = state.matches.length - 1; i >= 0; i--) {
    const m = state.matches[i];
    tr = tr.insertText(replacement, m.from, m.to);
  }
  editor.view.dispatch(tr);
  return state.matches.length;
}

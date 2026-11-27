import { Extension, type Editor } from '@tiptap/react';
import type { Node as PMNode } from '@tiptap/pm/model';
import { Plugin, PluginKey } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';

export interface FindMatch {
  from: number;
  to: number;
}

export interface FindReplaceState {
  query: string;
  caseSensitive: boolean;
  useRegex: boolean;
  regexError: string | null;
  matches: FindMatch[];
  activeIndex: number;
}

interface FindReplaceMeta {
  type: 'setSearch' | 'setActiveIndex' | 'clear';
  query?: string;
  caseSensitive?: boolean;
  useRegex?: boolean;
  activeIndex?: number;
}

const MAX_MATCHES = 2000;

const EMPTY_FIND_STATE: FindReplaceState = {
  query: '',
  caseSensitive: false,
  useRegex: false,
  regexError: null,
  matches: [],
  activeIndex: -1,
};

export const FindReplacePluginKey = new PluginKey<FindReplaceState>('moteFindReplace');

function escapeRegExp(str: string): string {
  return str.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function buildSearchRegex(
  query: string,
  caseSensitive: boolean,
  useRegex: boolean,
): { regex: RegExp | null; error: string | null } {
  if (!query) return { regex: null, error: null };
  const flags = caseSensitive ? 'g' : 'gi';
  try {
    const pattern = useRegex ? query : escapeRegExp(query);
    return { regex: new RegExp(pattern, flags), error: null };
  } catch {
    return { regex: null, error: '无效的正则表达式' };
  }
}

/**
 * Finds all text matches across every textblock in a ProseMirror document (including collapsed
 * toggles, multi-column blocks, tables, callouts, and code blocks), mapping offsets cleanly
 * around inline atomic nodes (`noteLink`, `inlineMath`, `hardBreak`).
 */
export function findMatchesInDoc(
  doc: PMNode,
  query: string,
  opts: { caseSensitive: boolean; useRegex: boolean },
): { matches: FindMatch[]; regexError: string | null } {
  if (!query) {
    return { matches: [], regexError: null };
  }

  const { regex, error } = buildSearchRegex(query, opts.caseSensitive, opts.useRegex);
  if (error || !regex) {
    return { matches: [], regexError: error };
  }

  const matches: FindMatch[] = [];

  doc.descendants((node, pos) => {
    if (matches.length >= MAX_MATCHES) return false;
    if (!node.isTextblock) return true;

    interface TextSegment {
      strStart: number;
      strEnd: number;
      pmFrom: number;
    }

    const segments: TextSegment[] = [];
    let blockText = '';

    node.forEach((child, offset) => {
      if (child.isText && child.text) {
        const strStart = blockText.length;
        blockText += child.text;
        segments.push({
          strStart,
          strEnd: blockText.length,
          pmFrom: pos + 1 + offset,
        });
      } else {
        // Inline atom boundary so matches never bridge across noteLink / inlineMath / hardBreak
        blockText += '\ufffc';
      }
    });

    if (segments.length === 0) return false;

    const mapStrIndexToPm = (idx: number, isEnd: boolean): number | null => {
      for (const seg of segments) {
        if (isEnd) {
          if (idx > seg.strStart && idx <= seg.strEnd) {
            return seg.pmFrom + (idx - seg.strStart);
          }
        } else if (idx >= seg.strStart && idx < seg.strEnd) {
          return seg.pmFrom + (idx - seg.strStart);
        }
      }
      return null;
    };

    regex.lastIndex = 0;
    let execMatch: RegExpExecArray | null;
    while ((execMatch = regex.exec(blockText)) !== null) {
      if (matches.length >= MAX_MATCHES) break;
      const matchedStr = execMatch[0];
      if (!matchedStr) {
        regex.lastIndex = execMatch.index + 1;
        continue;
      }

      const startIdx = execMatch.index;
      const endIdx = startIdx + matchedStr.length;
      if (matchedStr.includes('\ufffc')) {
        continue;
      }

      const pmFrom = mapStrIndexToPm(startIdx, false);
      const pmTo = mapStrIndexToPm(endIdx, true);
      if (pmFrom !== null && pmTo !== null && pmFrom < pmTo) {
        matches.push({ from: pmFrom, to: pmTo });
      }
    }

    return false;
  });

  return { matches, regexError: null };
}

export function getFindReplaceState(editor: Editor): FindReplaceState {
  if (editor.isDestroyed) return EMPTY_FIND_STATE;
  return FindReplacePluginKey.getState(editor.state) ?? EMPTY_FIND_STATE;
}

/**
 * Expands any collapsed `toggleHeading` / `toggleBlock` ancestors containing `match`
 * and smooth-scrolls the matched range into view.
 */
export function revealAndScrollToMatch(editor: Editor, match: FindMatch): void {
  if (editor.isDestroyed) return;
  const { doc } = editor.state;
  const clampedFrom = Math.max(0, Math.min(match.from, doc.content.size));

  const collapsedToggles: Array<{ pos: number; attrs: Record<string, unknown> }> = [];
  const $resolved = doc.resolve(clampedFrom);
  for (let depth = $resolved.depth; depth > 0; depth -= 1) {
    const ancestor = $resolved.node(depth);
    if (
      (ancestor.type.name === 'toggleHeading' || ancestor.type.name === 'toggleBlock') &&
      ancestor.attrs.open === false
    ) {
      collapsedToggles.push({ pos: $resolved.before(depth), attrs: ancestor.attrs });
    }
  }

  if (collapsedToggles.length > 0) {
    const tr = editor.state.tr.setMeta('addToHistory', false);
    for (const toggle of collapsedToggles) {
      tr.setNodeMarkup(toggle.pos, undefined, {
        ...toggle.attrs,
        open: true,
      });
    }
    editor.view.dispatch(tr);
  }

  const scrollIntoViewNow = () => {
    if (editor.isDestroyed) return;
    const activeEl = editor.view.dom.querySelector<HTMLElement>('.mote-find-match.is-active');
    if (activeEl && typeof activeEl.scrollIntoView === 'function') {
      activeEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
      return;
    }
    try {
      const safePos = Math.max(0, Math.min(match.from, editor.state.doc.content.size));
      const domAt = editor.view.domAtPos(safePos);
      const targetEl =
        domAt.node instanceof HTMLElement ? domAt.node : domAt.node.parentElement;
      if (targetEl && typeof targetEl.scrollIntoView === 'function') {
        targetEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
      }
    } catch {
      // Ignore if DOM position cannot be resolved in detached environments
    }
  };

  if (typeof requestAnimationFrame === 'function') {
    requestAnimationFrame(() => scrollIntoViewNow());
  } else {
    scrollIntoViewNow();
  }
}

export function setFindSearch(
  editor: Editor,
  params: { query: string; caseSensitive: boolean; useRegex: boolean; revealActive?: boolean },
): FindReplaceState {
  if (editor.isDestroyed) return EMPTY_FIND_STATE;
  const tr = editor.state.tr.setMeta('addToHistory', false).setMeta(FindReplacePluginKey, {
    type: 'setSearch',
    query: params.query,
    caseSensitive: params.caseSensitive,
    useRegex: params.useRegex,
  } satisfies FindReplaceMeta);
  editor.view.dispatch(tr);

  const nextState = getFindReplaceState(editor);
  if (params.revealActive !== false && nextState.activeIndex >= 0) {
    const activeMatch = nextState.matches[nextState.activeIndex];
    if (activeMatch) {
      revealAndScrollToMatch(editor, activeMatch);
    }
  }
  return nextState;
}

export function clearFindSearch(editor: Editor): void {
  if (editor.isDestroyed) return;
  const current = getFindReplaceState(editor);
  if (!current.query && current.matches.length === 0) return;
  editor.view.dispatch(
    editor.state.tr
      .setMeta('addToHistory', false)
      .setMeta(FindReplacePluginKey, { type: 'clear' } satisfies FindReplaceMeta),
  );
}

export function navigateFindMatch(editor: Editor, delta: 1 | -1): FindMatch | null {
  if (editor.isDestroyed) return null;
  const current = getFindReplaceState(editor);
  if (current.matches.length === 0) return null;

  const count = current.matches.length;
  const baseIdx = current.activeIndex >= 0 ? current.activeIndex : 0;
  const nextIdx = (baseIdx + delta + count) % count;

  editor.view.dispatch(
    editor.state.tr.setMeta('addToHistory', false).setMeta(FindReplacePluginKey, {
      type: 'setActiveIndex',
      activeIndex: nextIdx,
    } satisfies FindReplaceMeta),
  );

  const activeMatch = current.matches[nextIdx] ?? null;
  if (activeMatch) {
    revealAndScrollToMatch(editor, activeMatch);
  }
  return activeMatch;
}

function computeReplacementText(
  matchedText: string,
  replacement: string,
  state: FindReplaceState,
): string {
  if (!state.useRegex) {
    return replacement;
  }
  const { regex } = buildSearchRegex(state.query, state.caseSensitive, true);
  if (!regex) return replacement;
  return matchedText.replace(regex, replacement);
}

export function replaceCurrentFindMatch(editor: Editor, replacement: string): boolean {
  if (editor.isDestroyed || !editor.isEditable) return false;
  const current = getFindReplaceState(editor);
  if (current.activeIndex < 0 || current.activeIndex >= current.matches.length) {
    return false;
  }

  const target = current.matches[current.activeIndex]!;
  const matchedText = editor.state.doc.textBetween(target.from, target.to);
  const nextText = computeReplacementText(matchedText, replacement, current);

  const tr = editor.state.tr.insertText(nextText, target.from, target.to);
  editor.view.dispatch(tr);

  const after = getFindReplaceState(editor);
  if (after.matches.length > 0) {
    const clampedIdx = Math.min(current.activeIndex, after.matches.length - 1);
    if (after.activeIndex !== clampedIdx) {
      editor.view.dispatch(
        editor.state.tr.setMeta('addToHistory', false).setMeta(FindReplacePluginKey, {
          type: 'setActiveIndex',
          activeIndex: clampedIdx,
        } satisfies FindReplaceMeta),
      );
    }
    const nextMatch = after.matches[clampedIdx];
    if (nextMatch) {
      revealAndScrollToMatch(editor, nextMatch);
    }
  }
  return true;
}

export function replaceAllFindMatches(editor: Editor, replacement: string): number {
  if (editor.isDestroyed || !editor.isEditable) return 0;
  const current = getFindReplaceState(editor);
  if (current.matches.length === 0) return 0;

  const tr = editor.state.tr;
  const count = current.matches.length;
  for (let i = count - 1; i >= 0; i -= 1) {
    const match = current.matches[i]!;
    const matchedText = editor.state.doc.textBetween(match.from, match.to);
    const nextText = computeReplacementText(matchedText, replacement, current);
    tr.insertText(nextText, match.from, match.to);
  }
  editor.view.dispatch(tr);
  return count;
}

export const FindReplace = Extension.create({
  name: 'moteFindReplace',

  addProseMirrorPlugins() {
    return [
      new Plugin<FindReplaceState>({
        key: FindReplacePluginKey,
        state: {
          init: () => EMPTY_FIND_STATE,
          apply: (tr, prev) => {
            const meta = tr.getMeta(FindReplacePluginKey) as FindReplaceMeta | undefined;

            if (meta?.type === 'clear') {
              return EMPTY_FIND_STATE;
            }

            if (meta?.type === 'setSearch') {
              const query = meta.query ?? '';
              const caseSensitive = meta.caseSensitive ?? prev.caseSensitive;
              const useRegex = meta.useRegex ?? prev.useRegex;
              const { matches, regexError } = findMatchesInDoc(tr.doc, query, {
                caseSensitive,
                useRegex,
              });
              const activeIndex = matches.length > 0 ? 0 : -1;
              return {
                query,
                caseSensitive,
                useRegex,
                regexError,
                matches,
                activeIndex,
              };
            }

            if (meta?.type === 'setActiveIndex') {
              if (prev.matches.length === 0) {
                return { ...prev, activeIndex: -1 };
              }
              const idx = Math.max(
                0,
                Math.min(prev.matches.length - 1, meta.activeIndex ?? 0),
              );
              return { ...prev, activeIndex: idx };
            }

            if (tr.docChanged && prev.query) {
              const { matches, regexError } = findMatchesInDoc(tr.doc, prev.query, {
                caseSensitive: prev.caseSensitive,
                useRegex: prev.useRegex,
              });
              const activeIndex =
                matches.length === 0
                  ? -1
                  : Math.max(0, Math.min(prev.activeIndex, matches.length - 1));
              return {
                ...prev,
                regexError,
                matches,
                activeIndex,
              };
            }

            return prev;
          },
        },
        props: {
          decorations: (state) => {
            const findState = FindReplacePluginKey.getState(state);
            if (!findState || findState.matches.length === 0) {
              return null;
            }

            const decos = findState.matches.map((match, idx) =>
              Decoration.inline(match.from, match.to, {
                class:
                  idx === findState.activeIndex
                    ? 'mote-find-match is-active'
                    : 'mote-find-match',
              }),
            );
            return DecorationSet.create(state.doc, decos);
          },
        },
      }),
    ];
  },
});

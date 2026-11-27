import type { Node as PMNode } from '@tiptap/pm/model';
import type { Editor } from '@tiptap/react';
import { HeadingHighlightPluginKey } from './extensions/noteLink';

export const HEADING_HIGHLIGHT_MS = 1500;

export interface DocHeadingEntry {
  pos: number;
  text: string;
  level: number;
  kind: 'heading' | 'toggleHeading';
  open: boolean;
}

export function normalizeHeadingAnchor(raw: string): string {
  return raw.replace(/^#+\s*/, '').replace(/\s+/g, ' ').trim().toLowerCase();
}

/**
 * Extracts all non-empty H1–H4 and Toggle H1–H4 headings from a ProseMirror document in order.
 */
export function extractDocHeadings(doc: PMNode): DocHeadingEntry[] {
  const headings: DocHeadingEntry[] = [];

  doc.descendants((node, pos) => {
    if (node.type.name === 'heading') {
      const text = node.textContent.replace(/\s+/g, ' ').trim();
      if (text) {
        const level = Math.max(1, Math.min(4, Number(node.attrs.level) || 1));
        headings.push({
          pos,
          text,
          level,
          kind: 'heading',
          open: true,
        });
      }
      return false;
    }

    if (node.type.name === 'toggleHeading') {
      const summary = node.firstChild;
      const text = (summary?.textContent ?? '').replace(/\s+/g, ' ').trim();
      const level = Math.max(1, Math.min(4, Number(node.attrs.level) || 2));
      if (text) {
        headings.push({
          pos,
          text,
          level,
          kind: 'toggleHeading',
          open: node.attrs.open !== false,
        });
      }
      // Continue descending into toggleHeadingContent so nested headings also appear
      return true;
    }

    return true;
  });

  return headings;
}

/**
 * Finds the first matching H1–H4 or Toggle Heading matching an anchor string (exact or slug).
 */
export function findHeadingByAnchor(
  doc: PMNode,
  rawAnchor: string,
): { pos: number; isToggle: boolean } | null {
  const wanted = normalizeHeadingAnchor(rawAnchor);
  if (!wanted) return null;

  let exactMatch: { pos: number; isToggle: boolean } | null = null;
  let slugMatch: { pos: number; isToggle: boolean } | null = null;

  doc.descendants((node, pos) => {
    if (exactMatch) return false;
    if (node.type.name === 'heading') {
      const text = normalizeHeadingAnchor(node.textContent);
      if (text === wanted) {
        exactMatch = { pos, isToggle: false };
        return false;
      }
      if (!slugMatch && text.replace(/\s+/g, '-') === wanted) {
        slugMatch = { pos, isToggle: false };
      }
    } else if (node.type.name === 'toggleHeading') {
      const summary = node.firstChild;
      const text = normalizeHeadingAnchor(summary?.textContent ?? '');
      if (text === wanted) {
        exactMatch = { pos, isToggle: true };
        return false;
      }
      if (!slugMatch && text.replace(/\s+/g, '-') === wanted) {
        slugMatch = { pos, isToggle: true };
      }
    }
    return true;
  });

  return exactMatch ?? slugMatch;
}

export function resolveHeadingDomElement(
  editor: Editor,
  pos: number,
  isToggle: boolean,
  wantedText?: string,
): HTMLElement | null {
  if (editor.isDestroyed) return null;
  const wanted = wantedText ? normalizeHeadingAnchor(wantedText) : '';

  if (!isToggle) {
    const rawDom = editor.view.nodeDOM(pos);
    if (rawDom instanceof HTMLElement && /^H[1-4]$/.test(rawDom.tagName)) {
      return rawDom;
    }
    try {
      const domAt = editor.view.domAtPos(Math.min(pos + 1, editor.state.doc.content.size));
      const baseNode = domAt.node;
      if (baseNode instanceof HTMLElement) {
        const child = baseNode.childNodes[domAt.offset];
        if (child instanceof HTMLElement && /^H[1-4]$/.test(child.tagName)) {
          return child;
        }
      }
      const baseEl = baseNode instanceof HTMLElement ? baseNode : baseNode.parentElement;
      const headingEl = baseEl?.closest<HTMLElement>('h1, h2, h3, h4');
      if (headingEl) return headingEl;
    } catch {
      // Fall through to DOM query fallback
    }
    if (wanted) {
      const headings = editor.view.dom.querySelectorAll<HTMLElement>('h1, h2, h3, h4');
      for (const el of headings) {
        const normalized = normalizeHeadingAnchor(el.textContent ?? '');
        if (normalized === wanted || normalized.replace(/\s+/g, '-') === wanted) {
          return el;
        }
      }
    }
    return null;
  }

  const rawDom = editor.view.nodeDOM(pos);
  if (rawDom instanceof HTMLElement) {
    const summary = rawDom.matches('[data-type="toggleHeadingSummary"]')
      ? rawDom
      : rawDom.querySelector<HTMLElement>('[data-type="toggleHeadingSummary"]');
    if (summary) return summary;
  }
  try {
    const domAt = editor.view.domAtPos(Math.min(pos + 2, editor.state.doc.content.size));
    const baseNode = domAt.node;
    const baseEl = baseNode instanceof HTMLElement ? baseNode : baseNode.parentElement;
    const summaryEl = baseEl?.closest<HTMLElement>('[data-type="toggleHeadingSummary"]');
    if (summaryEl) return summaryEl;
  } catch {
    // Fall through to DOM query fallback
  }
  if (wanted) {
    const summaries = editor.view.dom.querySelectorAll<HTMLElement>(
      '[data-type="toggleHeadingSummary"]',
    );
    for (const el of summaries) {
      const normalized = normalizeHeadingAnchor(el.textContent ?? '');
      if (normalized === wanted || normalized.replace(/\s+/g, '-') === wanted) {
        return el;
      }
    }
  }
  return null;
}

const activeHighlightCleanups = new WeakMap<Editor, () => void>();

/**
 * Auto-expands a target toggleHeading (if collapsed) and any collapsed toggle ancestors,
 * applies a 1.5s ProseMirror highlight pulse decoration, and smooth-scrolls the heading into view.
 */
export function scrollToHeadingAtPos(
  editor: Editor,
  pos: number,
  isToggle: boolean,
  wantedText?: string,
): () => void {
  if (editor.isDestroyed) return () => {};

  const prevCleanup = activeHighlightCleanups.get(editor);
  prevCleanup?.();

  const { doc } = editor.state;
  const matchedNode = doc.nodeAt(pos);
  if (!matchedNode) return () => {};

  const collapsedToggles: Array<{ pos: number; attrs: Record<string, unknown> }> = [];

  if (
    isToggle &&
    matchedNode.type.name === 'toggleHeading' &&
    matchedNode.attrs.open === false
  ) {
    collapsedToggles.push({ pos, attrs: matchedNode.attrs });
  }

  const $resolved = doc.resolve(pos);
  for (let depth = $resolved.depth; depth > 0; depth -= 1) {
    const ancestor = $resolved.node(depth);
    if (
      (ancestor.type.name === 'toggleHeading' || ancestor.type.name === 'toggleBlock') &&
      ancestor.attrs.open === false
    ) {
      collapsedToggles.push({ pos: $resolved.before(depth), attrs: ancestor.attrs });
    }
  }

  const highlightRange =
    isToggle && matchedNode.firstChild
      ? { from: pos + 1, to: pos + 1 + matchedNode.firstChild.nodeSize }
      : { from: pos, to: pos + matchedNode.nodeSize };

  const tr = editor.state.tr
    .setMeta('addToHistory', false)
    .setMeta(HeadingHighlightPluginKey, highlightRange);
  for (const toggle of collapsedToggles) {
    tr.setNodeMarkup(toggle.pos, undefined, {
      ...toggle.attrs,
      open: true,
    });
  }
  editor.view.dispatch(tr);

  let raf1 = 0;
  let raf2 = 0;
  let cleared = false;

  const highlightTimer = setTimeout(() => {
    if (!cleared && !editor.isDestroyed) {
      editor.view.dispatch(
        editor.state.tr
          .setMeta('addToHistory', false)
          .setMeta(HeadingHighlightPluginKey, null),
      );
    }
  }, HEADING_HIGHLIGHT_MS);

  const scrollTargetIntoView = (allowRetry: boolean) => {
    if (cleared || editor.isDestroyed) return;
    const targetEl = resolveHeadingDomElement(editor, pos, isToggle, wantedText);
    if (!targetEl) {
      if (allowRetry) {
        raf2 = requestAnimationFrame(() => scrollTargetIntoView(false));
      }
      return;
    }
    if (typeof targetEl.scrollIntoView === 'function') {
      targetEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
  };

  raf1 = requestAnimationFrame(() => scrollTargetIntoView(true));

  const cleanup = () => {
    if (cleared) return;
    cleared = true;
    cancelAnimationFrame(raf1);
    cancelAnimationFrame(raf2);
    clearTimeout(highlightTimer);
    if (activeHighlightCleanups.get(editor) === cleanup) {
      activeHighlightCleanups.delete(editor);
    }
    if (!editor.isDestroyed) {
      editor.view.dispatch(
        editor.state.tr
          .setMeta('addToHistory', false)
          .setMeta(HeadingHighlightPluginKey, null),
      );
    }
  };

  activeHighlightCleanups.set(editor, cleanup);
  return cleanup;
}

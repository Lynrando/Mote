import { Extension, type Editor } from '@tiptap/react';
import { DOMParser as PMDOMParser } from '@tiptap/pm/model';
import { Plugin, PluginKey } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import { cacheBlobPreviewUrl } from '../blobCache';
import { normalizeSha256 } from '../projection';
import type { NoteEditorProps } from '../types';
import { isEditorComposing } from './imeGuard';

export interface PasteSanitizerOptions {
  getOnFetchExternalImage: () => NoteEditorProps['onFetchExternalImage'];
  getOnNotice: () => ((message: string) => void) | undefined;
}

export interface ExtractedExternalImage {
  id: string;
  url: string;
  alt: string;
}

export interface SanitizeHtmlResult {
  html: string;
  externalImages: ExtractedExternalImage[];
}

interface ExternalImgPlaceholderAction {
  add?: { id: string; pos: number; alt: string };
  remove?: { id: string };
}

export const PasteSanitizerPluginKey = new PluginKey<DecorationSet>('motePasteSanitizer');

let externalImgSeq = 0;

function makeSentinel(id: string): string {
  return `__MOTE_EXT_IMG_${id}__`;
}

const PRESERVED_MOTE_DATA_TYPES = new Set([
  'mote-image',
  'mote-attachment',
  'noteLink',
  'callout',
  'toggleHeading',
  'toggleBlock',
  'toggleHeadingSummary',
  'toggleHeadingContent',
  'inlineMath',
  'blockMath',
  'columnList',
  'column',
  'taskList',
  'taskItem',
]);

const PRESERVED_MOTE_DATA_ATTRS = new Set([
  'data-type',
  'data-sha256',
  'data-width',
  'data-height',
  'data-caption',
  'data-filename',
  'data-size-bytes',
  'data-mime-type',
  'data-level',
  'data-open',
  'data-checked',
  'data-variant',
  'data-emoji',
  'data-latex',
  'data-target-id',
  'data-label',
  'data-heading',
  'data-trigger',
  'data-columns',
  'data-language',
  'data-color',
]);

const STRIP_TAGS_SELECTOR =
  'script, style, meta, link, noscript, iframe, object, embed, form, button, select, textarea';

const HTTP_URL_RE = /^https?:\/\//i;
const SAFE_LINK_HREF_RE = /^(?:https?:\/\/|mailto:|#|\/)/i;

function parseRgbChannels(raw: string): [number, number, number, number] | null {
  const s = raw.trim().toLowerCase();

  // #RGB or #RRGGBB
  const hexMatch = s.match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/);
  if (hexMatch) {
    const hex = hexMatch[1]!;
    if (hex.length === 3) {
      return [
        parseInt(hex[0]! + hex[0]!, 16),
        parseInt(hex[1]! + hex[1]!, 16),
        parseInt(hex[2]! + hex[2]!, 16),
        1,
      ];
    }
    return [
      parseInt(hex.slice(0, 2), 16),
      parseInt(hex.slice(2, 4), 16),
      parseInt(hex.slice(4, 6), 16),
      1,
    ];
  }

  // rgb(r, g, b) or rgba(r, g, b, a)
  const rgbMatch = s.match(
    /^rgba?\(\s*([\d.]+)\s*[,\s]\s*([\d.]+)\s*[,\s]\s*([\d.]+)(?:\s*[,/]\s*([\d.]+%?))?\s*\)$/,
  );
  if (rgbMatch) {
    const r = Number(rgbMatch[1]);
    const g = Number(rgbMatch[2]);
    const b = Number(rgbMatch[3]);
    let a = 1;
    if (rgbMatch[4] !== undefined) {
      a = rgbMatch[4].endsWith('%') ? parseFloat(rgbMatch[4]) / 100 : Number(rgbMatch[4]);
    }
    if ([r, g, b, a].every(Number.isFinite)) {
      return [r, g, b, a];
    }
  }

  return null;
}

/**
 * Identifies default page body ink colors (black/near-black/white/transparent/inherit)
 * commonly injected by Feishu, Notion, Google Docs, and dark/light websites so they are
 * stripped while intentional semantic text colors (e.g. `#d44c47`, `#337ea9`, `red`) are kept.
 */
function isDefaultInkColor(rawColor: string): boolean {
  const s = rawColor.trim().toLowerCase();
  if (
    !s ||
    s === 'inherit' ||
    s === 'initial' ||
    s === 'unset' ||
    s === 'currentcolor' ||
    s === 'transparent' ||
    s === 'black' ||
    s === 'white' ||
    s.startsWith('var(')
  ) {
    return true;
  }

  const rgba = parseRgbChannels(s);
  if (!rgba) return false;
  const [r, g, b, a] = rgba;
  if (a <= 0.05) return true;
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const spread = max - min;

  // Near-black neutral ink (e.g. #000, #1f2329, #37352f, #333)
  if (max <= 68 && spread <= 16) return true;
  // Near-white neutral ink copied from dark-mode websites
  if (min >= 232 && spread <= 16) return true;
  return false;
}

function isBlankBackgroundColor(rawBg: string): boolean {
  const s = rawBg.trim().toLowerCase();
  if (
    !s ||
    s === 'transparent' ||
    s === 'none' ||
    s === 'inherit' ||
    s === 'initial' ||
    s === 'unset' ||
    s === 'white' ||
    s.startsWith('var(')
  ) {
    return true;
  }
  const rgba = parseRgbChannels(s);
  if (!rgba) return false;
  const [r, g, b, a] = rgba;
  if (a <= 0.05) return true;
  // Pure/near white background
  if (r >= 248 && g >= 248 && b >= 248) return true;
  return false;
}

function parseStyleDeclarations(styleAttr: string): Array<[string, string]> {
  const result: Array<[string, string]> = [];
  for (const part of styleAttr.split(';')) {
    const colonIdx = part.indexOf(':');
    if (colonIdx === -1) continue;
    const prop = part.slice(0, colonIdx).trim().toLowerCase();
    const val = part
      .slice(colonIdx + 1)
      .replace(/!important\s*$/i, '')
      .trim();
    if (prop && val) {
      result.push([prop, val]);
    }
  }
  return result;
}

function isBoldWeight(val: string): boolean {
  const lower = val.toLowerCase();
  if (lower === 'bold' || lower === 'bolder') return true;
  const num = Number(lower);
  return Number.isFinite(num) && num >= 600;
}

function wrapElementChildren(doc: Document, el: Element, tagName: string): void {
  const wrapper = doc.createElement(tagName);
  while (el.firstChild) {
    wrapper.appendChild(el.firstChild);
  }
  el.appendChild(wrapper);
}

/**
 * Sanitizes rich HTML pasted from webpages, Feishu, Notion, Google Docs, or Word:
 * - Strips junk inline styles (`background-color`, `font-family`, `font-size`, `line-height`,
 *   layout/spacing overrides, default near-black/white text colors, CSS variables)
 * - Preserves semantic headings (H1–H4), lists, task lists, code blocks, tables, bold, italic,
 *   underline, strikethrough, safe links, `<mark>` highlights, and intentional text colors
 * - Optionally extracts external `http(s)://` `<img>` tags into sentinel markers for async CAS localization
 */
export function sanitizePastedHtml(
  html: string,
  opts: { extractExternalImages?: boolean } = {},
): SanitizeHtmlResult {
  if (!html || typeof DOMParser === 'undefined') {
    return { html, externalImages: [] };
  }

  const parsed = new DOMParser().parseFromString(html, 'text/html');
  const body = parsed.body;
  if (!body) {
    return { html, externalImages: [] };
  }

  // 1. Remove dangerous/non-content elements
  body.querySelectorAll(STRIP_TAGS_SELECTOR).forEach((el) => el.remove());

  // 2. Convert Notion / Feishu / GFM checkbox list items into Mote taskList / taskItem
  body.querySelectorAll('input[type="checkbox"]').forEach((checkbox) => {
    const input = checkbox as HTMLInputElement;
    const li = input.closest('li');
    if (li) {
      const checked = input.checked || input.hasAttribute('checked');
      li.setAttribute('data-type', 'taskItem');
      li.setAttribute('data-checked', checked ? 'true' : 'false');
      const ul = li.parentElement;
      if (ul && ul.tagName === 'UL') {
        ul.setAttribute('data-type', 'taskList');
      }
    }
    input.remove();
  });

  // Remove any leftover non-checkbox inputs
  body.querySelectorAll('input').forEach((el) => el.remove());

  // 3. Normalize H5 / H6 down to H4 (Mote heading levels 1..4)
  body.querySelectorAll('h5, h6').forEach((el) => {
    const h4 = parsed.createElement('h4');
    while (el.firstChild) h4.appendChild(el.firstChild);
    el.replaceWith(h4);
  });

  // 4. Normalize legacy <font> tags to <span> while preserving intentional color
  body.querySelectorAll('font').forEach((fontEl) => {
    const span = parsed.createElement('span');
    const colorAttr = fontEl.getAttribute('color');
    if (colorAttr && !isDefaultInkColor(colorAttr)) {
      span.setAttribute('style', `color: ${colorAttr}`);
    }
    while (fontEl.firstChild) span.appendChild(fontEl.firstChild);
    fontEl.replaceWith(span);
  });

  // 5. Handle external <img> elements
  const externalImages: ExtractedExternalImage[] = [];
  body.querySelectorAll('img').forEach((img) => {
    const src = (img.getAttribute('src') ?? '').trim();
    const alt = (img.getAttribute('alt') ?? '').trim();

    if (opts.extractExternalImages && HTTP_URL_RE.test(src)) {
      const id = `ext-img-${++externalImgSeq}`;
      externalImages.push({ id, url: src, alt });
      const sentinelP = parsed.createElement('p');
      sentinelP.textContent = makeSentinel(id);
      img.replaceWith(sentinelP);
    } else {
      img.remove();
    }
  });

  // 6. Sanitize attributes & inline styles across all elements
  const allElements = Array.from(body.querySelectorAll('*'));
  for (const el of allElements) {
    const tag = el.tagName;
    const dataType = el.getAttribute('data-type') ?? '';
    const isMoteNode = PRESERVED_MOTE_DATA_TYPES.has(dataType);

    // Preserve language hint on <pre><code> blocks before stripping class
    if (tag === 'CODE' && el.parentElement?.tagName === 'PRE') {
      const cls = el.getAttribute('class') ?? '';
      const langMatch = cls.match(/(?:^|\s)language-([a-z0-9_+#.-]+)/i);
      if (langMatch) {
        el.setAttribute('class', `language-${langMatch[1]!.toLowerCase()}`);
      } else {
        el.removeAttribute('class');
      }
    } else {
      el.removeAttribute('class');
    }

    // Sanitize links
    if (tag === 'A') {
      const href = (el.getAttribute('href') ?? '').trim();
      if (!href || !SAFE_LINK_HREF_RE.test(href)) {
        el.removeAttribute('href');
      }
    }

    // Parse & clean inline style attribute
    const rawStyle = el.getAttribute('style') ?? '';
    let makeBold = false;
    let makeItalic = false;
    let makeUnderline = false;
    let makeStrike = false;

    if (rawStyle) {
      const keptStyles: string[] = [];
      for (const [prop, val] of parseStyleDeclarations(rawStyle)) {
        if (prop === 'color') {
          if (!isDefaultInkColor(val)) {
            keptStyles.push(`color: ${val}`);
          }
        } else if (prop === 'background-color' && tag === 'MARK') {
          if (!isBlankBackgroundColor(val)) {
            keptStyles.push(`background-color: ${val}`);
          }
        } else if (tag === 'SPAN') {
          if (prop === 'font-weight' && isBoldWeight(val)) {
            makeBold = true;
          } else if (prop === 'font-style' && /^(italic|oblique)/i.test(val)) {
            makeItalic = true;
          } else if (prop === 'text-decoration' || prop === 'text-decoration-line') {
            if (/\bunderline\b/i.test(val)) makeUnderline = true;
            if (/\bline-through\b/i.test(val)) makeStrike = true;
          }
        }
        // All other dirty properties (background-color on non-mark, font-family,
        // font-size, line-height, margin, padding, border, CSS vars, etc.) are dropped.
      }

      if (keptStyles.length > 0) {
        el.setAttribute('style', keptStyles.join('; '));
      } else {
        el.removeAttribute('style');
      }
    }

    // Convert semantic span inline styles (from Google Docs / Feishu) to real semantic tags
    if (tag === 'SPAN') {
      if (makeBold && !el.closest('strong, b')) {
        wrapElementChildren(parsed, el, 'strong');
      }
      if (makeItalic && !el.closest('em, i')) {
        wrapElementChildren(parsed, el, 'em');
      }
      if (makeUnderline && !el.closest('u')) {
        wrapElementChildren(parsed, el, 'u');
      }
      if (makeStrike && !el.closest('s, del, strike')) {
        wrapElementChildren(parsed, el, 's');
      }
    }

    // Strip all disallowed attributes
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (name === 'style') continue;
      if (name === 'href' && tag === 'A') continue;
      if (name === 'class' && tag === 'CODE' && el.parentElement?.tagName === 'PRE') continue;
      if ((name === 'colspan' || name === 'rowspan') && (tag === 'TD' || tag === 'TH')) continue;
      if (name === 'start' && tag === 'OL') continue;
      if (isMoteNode && PRESERVED_MOTE_DATA_ATTRS.has(name)) continue;
      if (name === 'data-color' && tag === 'MARK') continue;
      el.removeAttribute(attr.name);
    }
  }

  return {
    html: body.innerHTML,
    externalImages,
  };
}

/* ============================================================================
 * Async External Image Localization Placeholder & In-Place CAS Replacement
 * ============================================================================ */

function createExternalImagePlaceholderWidget(alt: string): HTMLElement {
  const wrap = document.createElement('div');
  wrap.className = 'mote-upload-placeholder mote-ext-img-placeholder';
  wrap.contentEditable = 'false';

  const badge = document.createElement('div');
  badge.className = 'mote-upload-placeholder-badge';
  badge.textContent = alt ? `正在本地化图片「${alt}」…` : '正在本地化外部图片…';
  wrap.appendChild(badge);
  return wrap;
}

function findExternalPlaceholderPos(editor: Editor, id: string): number | null {
  const decos = PasteSanitizerPluginKey.getState(editor.state);
  if (!decos) return null;
  const found = decos.find(undefined, undefined, (spec) => spec.id === id);
  return found.length > 0 ? found[0]!.from : null;
}

function findSentinelInDoc(
  editor: Editor,
  sentinel: string,
): { from: number; to: number; isWholePara: boolean; paraFrom: number; paraTo: number } | null {
  let found: {
    from: number;
    to: number;
    isWholePara: boolean;
    paraFrom: number;
    paraTo: number;
  } | null = null;

  editor.state.doc.descendants((node, pos) => {
    if (found) return false;
    if (!node.isTextblock) return true;
    const text = node.textContent;
    const idx = text.indexOf(sentinel);
    if (idx === -1) return false;

    const from = pos + 1 + idx;
    const to = from + sentinel.length;
    const isWholePara = node.type.name === 'paragraph' && text.trim() === sentinel;
    found = {
      from,
      to,
      isWholePara,
      paraFrom: pos,
      paraTo: pos + node.nodeSize,
    };
    return false;
  });

  return found;
}

async function localizeExternalImages(
  editor: Editor,
  images: ExtractedExternalImage[],
  options: PasteSanitizerOptions,
): Promise<void> {
  const fetchFn = options.getOnFetchExternalImage();
  if (!fetchFn || editor.isDestroyed) return;

  await Promise.all(
    images.map(async (img) => {
      try {
        const uploaded = await fetchFn(img.url);
        if (editor.isDestroyed) return;

        const targetPos = findExternalPlaceholderPos(editor, img.id);
        editor.view.dispatch(
          editor.state.tr.setMeta('addToHistory', false).setMeta(PasteSanitizerPluginKey, {
            remove: { id: img.id },
          } satisfies ExternalImgPlaceholderAction),
        );

        const sha256 = normalizeSha256(uploaded?.sha256);
        if (!uploaded || !sha256) {
          options.getOnNotice()?.('外部图片转存失败');
          return;
        }

        if (uploaded.objectUrl) {
          cacheBlobPreviewUrl(sha256, uploaded.objectUrl, 'local');
        }

        const insertAt = Math.max(
          0,
          Math.min(targetPos ?? editor.state.selection.from, editor.state.doc.content.size),
        );
        editor
          .chain()
          .focus()
          .insertContentAt(insertAt, {
            type: 'moteImage',
            attrs: {
              sha256,
              width: uploaded.width ?? null,
              height: uploaded.height ?? null,
              caption: img.alt,
            },
          })
          .run();
      } catch {
        if (!editor.isDestroyed) {
          editor.view.dispatch(
            editor.state.tr.setMeta('addToHistory', false).setMeta(PasteSanitizerPluginKey, {
              remove: { id: img.id },
            } satisfies ExternalImgPlaceholderAction),
          );
          options.getOnNotice()?.('外部图片转存失败');
        }
      }
    }),
  );
}

export const PasteSanitizer = Extension.create<PasteSanitizerOptions>({
  name: 'motePasteSanitizer',
  priority: 150,

  addOptions() {
    return {
      getOnFetchExternalImage: () => undefined,
      getOnNotice: () => undefined,
    };
  },

  addProseMirrorPlugins() {
    const editor = this.editor;
    const options = this.options;

    return [
      new Plugin<DecorationSet>({
        key: PasteSanitizerPluginKey,
        state: {
          init: () => DecorationSet.empty,
          apply: (tr, set) => {
            let nextSet = set.map(tr.mapping, tr.doc);
            const action = tr.getMeta(PasteSanitizerPluginKey) as
              | ExternalImgPlaceholderAction
              | undefined;
            if (action?.add) {
              const { id, pos, alt } = action.add;
              const widget = Decoration.widget(
                Math.max(0, Math.min(pos, tr.doc.content.size)),
                () => createExternalImagePlaceholderWidget(alt),
                { id },
              );
              nextSet = nextSet.add(tr.doc, [widget]);
            }
            if (action?.remove) {
              const toRemove = nextSet.find(
                undefined,
                undefined,
                (spec) => spec.id === action.remove!.id,
              );
              nextSet = nextSet.remove(toRemove);
            }
            return nextSet;
          },
        },
        props: {
          decorations: (state) => PasteSanitizerPluginKey.getState(state),

          transformPastedHTML(html) {
            return sanitizePastedHtml(html, { extractExternalImages: false }).html;
          },

          handlePaste(view, event) {
            if (!editor.isEditable || isEditorComposing(editor)) return false;
            // Let MediaPasteDrop handle local clipboard file blobs directly
            const files = event.clipboardData?.files;
            if (files && files.length > 0) return false;

            const html = event.clipboardData?.getData('text/html') ?? '';
            if (!html) return false;

            const fetchFn = options.getOnFetchExternalImage();
            if (!fetchFn || !/<img\b[^>]*\bsrc\s*=\s*["']https?:\/\//i.test(html)) {
              // No external images to localize -> let native ProseMirror flow invoke transformPastedHTML
              return false;
            }

            const { html: cleanHtml, externalImages } = sanitizePastedHtml(html, {
              extractExternalImages: true,
            });
            if (externalImages.length === 0) return false;

            event.preventDefault();

            const wrapper = document.createElement('div');
            wrapper.innerHTML = cleanHtml;
            const slice = PMDOMParser.fromSchema(view.state.schema).parseSlice(wrapper);
            view.dispatch(view.state.tr.replaceSelection(slice).scrollIntoView());

            // Replace every sentinel text with a tracked non-persisted Decoration placeholder
            const tracked: ExtractedExternalImage[] = [];
            for (const img of externalImages) {
              const sentinel = makeSentinel(img.id);
              const loc = findSentinelInDoc(editor, sentinel);
              if (!loc) continue;

              const tr = editor.state.tr.setMeta('addToHistory', false);
              let widgetPos = loc.from;

              if (loc.isWholePara && editor.state.doc.childCount > 1) {
                tr.delete(loc.paraFrom, loc.paraTo);
                widgetPos = loc.paraFrom;
              } else {
                tr.delete(loc.from, loc.to);
                widgetPos = loc.from;
              }

              tr.setMeta(PasteSanitizerPluginKey, {
                add: { id: img.id, pos: widgetPos, alt: img.alt },
              } satisfies ExternalImgPlaceholderAction);
              editor.view.dispatch(tr);
              tracked.push(img);
            }

            if (tracked.length > 0) {
              void localizeExternalImages(editor, tracked, options);
            }

            return true;
          },
        },
      }),
    ];
  },
});

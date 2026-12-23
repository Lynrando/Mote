/* -------------------------------------------------------------------------- */
/* Dark-mode SVG & Perceptual Color Adaptation (1:1 Go whiteboard_elements)   */
/* -------------------------------------------------------------------------- */

export function parseHexRgb(raw: string): [number, number, number] | null {
  const s = raw.trim();
  if (!s.startsWith('#')) return null;
  const hex = s.slice(1);
  if (hex.length === 3 && /^[0-9a-f]{3}$/i.test(hex)) {
    return [
      parseInt(hex[0] + hex[0], 16),
      parseInt(hex[1] + hex[1], 16),
      parseInt(hex[2] + hex[2], 16),
    ];
  }
  if (hex.length === 6 && /^[0-9a-f]{6}$/i.test(hex)) {
    return [
      parseInt(hex.slice(0, 2), 16),
      parseInt(hex.slice(2, 4), 16),
      parseInt(hex.slice(4, 6), 16),
    ];
  }
  return null;
}

export function relativeLuminance(r: number, g: number, b: number): number {
  const toLin = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * toLin(r) + 0.7152 * toLin(g) + 0.0722 * toLin(b);
}

function rgbToHsl(r: number, g: number, b: number): [number, number, number] {
  const rn = r / 255;
  const gn = g / 255;
  const bn = b / 255;
  const max = Math.max(rn, gn, bn);
  const min = Math.min(rn, gn, bn);
  const l = (max + min) / 2;
  if (max === min) return [0, 0, l];
  const d = max - min;
  const s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
  let h = 0;
  if (max === rn) h = ((gn - bn) / d + (gn < bn ? 6 : 0)) / 6;
  else if (max === gn) h = ((bn - rn) / d + 2) / 6;
  else h = ((rn - gn) / d + 4) / 6;
  return [h, s, l];
}

function hslToHex(h: number, s: number, l: number): string {
  const hue2rgb = (p: number, q: number, t: number) => {
    let tt = t;
    if (tt < 0) tt += 1;
    if (tt > 1) tt -= 1;
    if (tt < 1 / 6) return p + (q - p) * 6 * tt;
    if (tt < 1 / 2) return q;
    if (tt < 2 / 3) return p + (q - p) * (2 / 3 - tt) * 6;
    return p;
  };
  let r: number;
  let g: number;
  let b: number;
  if (s === 0) {
    r = g = b = l;
  } else {
    const q = l < 0.5 ? l * (1 + s) : l + s - l * s;
    const p = 2 * l - q;
    r = hue2rgb(p, q, h + 1 / 3);
    g = hue2rgb(p, q, h);
    b = hue2rgb(p, q, h - 1 / 3);
  }
  const toHex = (v: number) =>
    Math.max(0, Math.min(255, Math.round(v * 255)))
      .toString(16)
      .padStart(2, '0');
  return `#${toHex(r)}${toHex(g)}${toHex(b)}`;
}

/**
 * Lifts low-luminance custom hex strokes/text so dark-on-dark connectors,
 * borders, and Mermaid paths remain legible in Dark Mode while preserving hue.
 */
export function adaptStrokeHexForDark(hex: string): string | null {
  const rgb = parseHexRgb(hex);
  if (!rgb) return null;
  const lum = relativeLuminance(rgb[0], rgb[1], rgb[2]);
  if (lum >= 0.16) return null;
  const [h, s, l] = rgbToHsl(rgb[0], rgb[1], rgb[2]);
  if (s < 0.22) {
    return l < 0.22 ? '#e5e7eb' : '#cbd5e1';
  }
  const liftedL = Math.max(0.64, Math.min(0.78, 0.68 + (0.28 - Math.min(0.28, l)) * 0.25));
  const liftedS = Math.max(0.56, Math.min(0.88, s));
  return hslToHex(h, liftedS, liftedL);
}

/**
 * Shifts blindingly light custom hex fills (e.g. Mermaid pastel styles) down
 * to calm, opaque dark-mode surfaces while preserving the original hue.
 */
export function adaptFillHexForDark(hex: string): string | null {
  const rgb = parseHexRgb(hex);
  if (!rgb) return null;
  const lum = relativeLuminance(rgb[0], rgb[1], rgb[2]);
  if (lum <= 0.72) return null;
  const [h, s] = rgbToHsl(rgb[0], rgb[1], rgb[2]);
  if (s < 0.14) return '#23262e';
  const darkS = Math.max(0.22, Math.min(0.42, s * 0.42));
  return hslToHex(h, darkS, 0.20);
}

const DARK_SVG_HEX: Record<string, string> = {
  // Ink & dark text -> crisp light ink (includes Go default #1f2329 & Mermaid #333/#111)
  '#000': '#f1f5f9',
  '#000000': '#f1f5f9',
  '#0a0a0a': '#f1f5f9',
  '#111': '#f1f5f9',
  '#111111': '#f1f5f9',
  '#171717': '#f1f5f9',
  '#18181b': '#f1f5f9',
  '#191919': '#f1f5f9',
  '#1f2329': '#f1f5f9',
  '#1f2225': '#e2e8f0',
  '#1e293b': '#e2e8f0',
  '#111827': '#f1f5f9',
  '#0f172a': '#e2e8f0',
  '#222': '#e5e7eb',
  '#222222': '#e5e7eb',
  '#262626': '#e5e7eb',
  '#27272a': '#e5e7eb',
  '#333': '#e2e8f0',
  '#333333': '#e2e8f0',
  '#334155': '#cbd5e1',
  '#374151': '#cbd5e1',
  '#3f3415': '#f5e7b5',
  '#193b29': '#c5edd6',
  '#1a3454': '#c7e0fc',
  '#4c1d28': '#f7cad3',
  '#332f28': '#e6dfd3',
  '#52525b': '#9ca3af',
  '#6b7280': '#a1a1aa',
  '#737373': '#a1a1aa',
  '#787f8a': '#94a3b8',
  '#64748b': '#94a3b8',
  // Neutral borders & light paper fills
  '#cbd5e1': '#3b4760',
  '#d4d4d8': '#3f485e',
  '#dcdcdc': '#3f485e',
  '#e2e8f0': '#334155',
  '#e4e4e7': '#2d374c',
  '#e5e5e5': '#334155',
  '#f3f4f6': '#242d40',
  '#e8d896': '#5d502b',
  '#b2dfc6': '#315744',
  '#b5d4f5': '#314f73',
  '#efc0c9': '#633743',
  '#dcd5c6': '#4e4941',
  // Canvas FILL_PALETTE + STICKY_TONES + Mermaid/Tailwind pastel fills -> calm dark surfaces
  '#edf3ff': '#1e2c44',
  '#eaf7f0': '#1c3328',
  '#fcf4e3': '#382f1e',
  '#fcecef': '#3a2229',
  '#f3effd': '#2c233f',
  '#f2f3f5': '#283042',
  '#fdf4cf': '#3c341d',
  '#dff5e8': '#1e362a',
  '#e1effd': '#1d2f45',
  '#fce6ea': '#3e222a',
  '#f3efe6': '#312e29',
  '#dbeafe': '#1e3a5f',
  '#eff6ff': '#1a2f4d',
  '#dcfce7': '#163d2d',
  '#ecfdf5': '#143528',
  '#fef3c7': '#473618',
  '#fef9c3': '#453816',
  '#fce7f3': '#4a1d35',
  '#ffe4e6': '#4c1d28',
  '#f3e8ff': '#332254',
  '#ede9fe': '#2d214a',
  '#ececff': '#28264a',
  '#ffffde': '#3c361e',
  '#f4f4f5': '#242d40',
  // Accent strokes lifted for dark contrast
  '#336df4': '#60a5fa',
  '#3b82f6': '#60a5fa',
  '#2563eb': '#60a5fa',
  '#10b981': '#34d399',
  '#16a34a': '#4ade80',
  '#d97706': '#fbbf24',
  '#e11d48': '#fb7185',
  '#dc2626': '#f87171',
  '#7c3aed': '#a78bfa',
};

const DARK_SVG_FILL_PAPER: Record<string, string> = {
  '#ffffff': '#1e273b',
  '#fff': '#1e273b',
  '#fafafa': '#1e273b',
  '#f9f9f9': '#1e273b',
  '#f9fafb': '#1e273b',
  '#f8fafc': '#1e273b',
  '#f8f8f7': '#19191b',
  '#f1f5f9': '#242e42',
};

export function adaptSvgForDarkMode(svg: string, isDark: boolean): string {
  if (!isDark || !svg) return svg;
  const mapColor = (attr: string, hex: string): string | null => {
    const low = hex.toLowerCase();
    const isFill = attr.toLowerCase() === 'fill';
    if (isFill && DARK_SVG_FILL_PAPER[low]) {
      return DARK_SVG_FILL_PAPER[low];
    }
    if (DARK_SVG_HEX[low]) {
      return DARK_SVG_HEX[low];
    }
    return isFill ? adaptFillHexForDark(low) : adaptStrokeHexForDark(low);
  };
  // Single-pass replacement prevents cascading double-mapping (e.g. #1f2329 -> #f1f5f9 -> #242e42).
  return svg
    .replace(
      /(fill|stroke)="(#[0-9a-f]{3,6})"/gi,
      (m, attr: string, hex: string) => {
        const mapped = mapColor(attr, hex);
        return mapped ? `${attr}="${mapped}"` : m;
      },
    )
    .replace(
      /(fill|stroke)(\s*:\s*)(#[0-9a-f]{3,6})\b/gi,
      (m, attr: string, sep: string, hex: string) => {
        const mapped = mapColor(attr, hex);
        return mapped ? `${attr}${sep}${mapped}` : m;
      },
    )
    .replace(/fill="rgba\(\s*255\s*,\s*255\s*,\s*255\s*,\s*[\d.]+\s*\)"/gi, 'fill="rgba(38,44,58,0.42)"')
    .replace(/fill="rgba\(\s*15\s*,\s*23\s*,\s*42\s*,\s*0\.0[68]\s*\)"/gi, 'fill="rgba(0,0,0,0.32)"');
}

/* -------------------------------------------------------------------------- */
/* Strict SVG Sanitization, ID/CSS Scoping & Standalone Markup Detection      */
/* -------------------------------------------------------------------------- */

const SVG_NS = 'http://www.w3.org/2000/svg';
const XLINK_NS = 'http://www.w3.org/1999/xlink';

const ALLOWED_SVG_TAGS = new Set([
  'svg',
  'g',
  'defs',
  'symbol',
  'use',
  'title',
  'desc',
  'path',
  'rect',
  'circle',
  'ellipse',
  'line',
  'polyline',
  'polygon',
  'text',
  'tspan',
  'textpath',
  'lineargradient',
  'radialgradient',
  'stop',
  'pattern',
  'clippath',
  'mask',
  'marker',
  'filter',
  'fegaussianblur',
  'fedropshadow',
  'feoffset',
  'feblend',
  'fecolormatrix',
  'fecomposite',
  'feflood',
  'femerge',
  'femergenode',
  'femorphology',
  'fecomponenttransfer',
  'fefuncr',
  'fefuncg',
  'fefuncb',
  'fefunca',
  'style',
  'switch',
]);

const URL_CHECK_SVG_ATTRS = new Set([
  'fill',
  'stroke',
  'filter',
  'clip-path',
  'mask',
  'marker',
  'marker-start',
  'marker-mid',
  'marker-end',
]);

const CSS_URL_RE = /url\(\s*([^)]*?)\s*\)/gi;
const CSS_IMPORT_RE = /@import\b[^;]*;?/gis;
const CSS_DANGER_TOKEN_RE = /(expression\s*\(|javascript\s*:|vbscript\s*:|-moz-binding\s*:|behavior\s*:)/gi;
const LEADING_XML_DECL_RE = /^\s*(?:<\?xml\b[\s\S]*?\?>|<!doctype\b[^>]*>|<!--[\s\S]*?-->)\s*/i;

export interface SanitizedSvgResult {
  svg: string;
  title: string;
  error: string | null;
}

function stripLeadingSvgProlog(raw: string): string {
  let out = raw.trim();
  while (out) {
    const next = out.replace(LEADING_XML_DECL_RE, '');
    if (next === out) break;
    out = next;
  }
  return out.trim();
}

export function isStandaloneSvgMarkup(raw: string): boolean {
  const cleaned = stripLeadingSvgProlog(raw);
  if (!/^<svg(?:\s|>|\/)/i.test(cleaned)) return false;

  const lower = cleaned.toLowerCase();
  let i = 0;
  let depth = 0;
  let sawOpen = false;
  while (i < cleaned.length) {
    if (cleaned.startsWith('<!--', i)) {
      const end = cleaned.indexOf('-->', i + 4);
      if (end < 0) return false;
      i = end + 3;
      continue;
    }
    if (lower.startsWith('</svg>', i)) {
      if (!sawOpen) return false;
      depth--;
      i += 6;
      if (depth === 0) {
        return cleaned.slice(i).trim() === '';
      }
      continue;
    }
    if (/^<svg(?:\s|>|\/)/i.test(cleaned.slice(i))) {
      sawOpen = true;
      let j = i + 4;
      let quote = '';
      let closed = false;
      while (j < cleaned.length) {
        const ch = cleaned[j];
        if (quote) {
          if (ch === quote) quote = '';
        } else if (ch === '"' || ch === "'") {
          quote = ch;
        } else if (ch === '>') {
          closed = true;
          break;
        }
        j++;
      }
      if (!closed) return false;
      let prev = j - 1;
      while (prev > i && /\s/.test(cleaned[prev])) prev--;
      const selfClosing = cleaned[prev] === '/';
      i = j + 1;
      if (selfClosing) {
        if (depth === 0) {
          return cleaned.slice(i).trim() === '';
        }
      } else {
        depth++;
      }
      continue;
    }
    i++;
  }
  return false;
}

function sanitizeSvgCss(css: string): string {
  return css
    .replace(CSS_IMPORT_RE, '')
    .replace(CSS_DANGER_TOKEN_RE, '')
    .replace(CSS_URL_RE, (full, inner: string) => {
      const target = inner.trim().replace(/^['"]|['"]$/g, '');
      return target.startsWith('#') ? full : 'none';
    });
}

function hasUnsafeSvgUrlRef(val: string): boolean {
  let unsafe = false;
  val.replace(CSS_URL_RE, (_full, inner: string) => {
    const target = inner.trim().replace(/^['"]|['"]$/g, '');
    if (!target.startsWith('#')) {
      unsafe = true;
    }
    return '';
  });
  return unsafe;
}

function rewriteCssIdsAndScopeSelectors(css: string, scopeAttr: string, idSet: Set<string>, scopePrefix: string): string {
  let out = sanitizeSvgCss(css);

  // Rewrite url(#id) references for collected IDs
  out = out.replace(CSS_URL_RE, (full, inner: string) => {
    const quoteMatch = inner.trim().match(/^(['"]?)#([^'"\s)]+)\1$/);
    if (!quoteMatch) return full;
    const [, q, id] = quoteMatch;
    if (!idSet.has(id)) return full;
    return `url(${q}#${scopePrefix}${id}${q})`;
  });

  // Rewrite #id selector tokens for collected IDs outside url(...)
  const rewriteIdTokens = (selector: string): string =>
    selector.replace(/#([A-Za-z_][A-Za-z0-9_-]*)/g, (full, id: string) =>
      idSet.has(id) ? `#${scopePrefix}${id}` : full,
    );

  const scopeCssBlock = (input: string): string => {
    let result = '';
    let i = 0;
    while (i < input.length) {
      const openIdx = input.indexOf('{', i);
      if (openIdx < 0) {
        result += input.slice(i);
        break;
      }
      const prelude = input.slice(i, openIdx).trim();
      let depth = 1;
      let j = openIdx + 1;
      while (j < input.length && depth > 0) {
        if (input[j] === '{') depth++;
        else if (input[j] === '}') depth--;
        j++;
      }
      const body = input.slice(openIdx + 1, Math.max(openIdx + 1, j - 1));
      if (!prelude) {
        result += `{${body}}`;
      } else if (prelude.startsWith('@media') || prelude.startsWith('@supports')) {
        result += `${prelude}{${scopeCssBlock(body)}}`;
      } else if (prelude.startsWith('@')) {
        result += `${prelude}{${body}}`;
      } else {
        const scopedSel = prelude
          .split(',')
          .map((part) => {
            const trimmed = rewriteIdTokens(part.trim());
            if (!trimmed) return '';
            if (trimmed === ':root' || trimmed === 'svg') {
              return scopeAttr;
            }
            if (trimmed.includes(scopeAttr)) return trimmed;
            return `${scopeAttr} ${trimmed}`;
          })
          .filter(Boolean)
          .join(', ');
        result += `${scopedSel}{${body}}`;
      }
      i = j;
    }
    return result;
  };

  // Strip block comments before scoping selectors cleanly
  out = out.replace(/\/\*[\s\S]*?\*\//g, '');
  return scopeCssBlock(out).trim();
}

function rewriteAttrInternalRefs(val: string, idSet: Set<string>, scopePrefix: string, isHref: boolean): string {
  if (isHref) {
    const trimmed = val.trim();
    if (trimmed.startsWith('#')) {
      const target = trimmed.slice(1);
      if (idSet.has(target)) {
        return `#${scopePrefix}${target}`;
      }
    }
    return trimmed;
  }
  return val.replace(CSS_URL_RE, (full, inner: string) => {
    const m = inner.trim().match(/^(['"]?)#([^'"\s)]+)\1$/);
    if (!m) return full;
    const [, q, id] = m;
    if (!idSet.has(id)) return full;
    return `url(${q}#${scopePrefix}${id}${q})`;
  });
}

function sanitizeSvgSubtree(el: Element, isRoot: boolean): void {
  const children = Array.from(el.childNodes);
  for (const child of children) {
    if (child.nodeType === 8 /* COMMENT_NODE */) {
      el.removeChild(child);
      continue;
    }
    if (child.nodeType !== 1 /* ELEMENT_NODE */) {
      continue;
    }
    const childEl = child as Element;
    const lowTag = childEl.localName.toLowerCase();
    if (lowTag === 'a') {
      sanitizeSvgSubtree(childEl, false);
      while (childEl.firstChild) {
        el.insertBefore(childEl.firstChild, childEl);
      }
      el.removeChild(childEl);
      continue;
    }
    if (!ALLOWED_SVG_TAGS.has(lowTag)) {
      el.removeChild(childEl);
      continue;
    }
    sanitizeSvgElementAttrs(childEl, false);
    if (lowTag === 'style') {
      childEl.textContent = sanitizeSvgCss(childEl.textContent || '');
    } else {
      sanitizeSvgSubtree(childEl, false);
    }
  }
  if (isRoot) {
    sanitizeSvgElementAttrs(el, true);
  }
}

function sanitizeSvgElementAttrs(el: Element, isRoot: boolean): void {
  for (const attr of Array.from(el.attributes)) {
    const name = attr.name;
    const low = name.toLowerCase();
    const localLow = (attr.localName || name).toLowerCase();
    if (low.startsWith('on') || low === 'srcdoc' || low === 'formaction') {
      el.removeAttributeNode(attr);
      continue;
    }
    if (low === 'href' || localLow === 'href') {
      if (!attr.value.trim().startsWith('#')) {
        el.removeAttributeNode(attr);
      }
      continue;
    }
    if (low === 'style') {
      const cleaned = sanitizeSvgCss(attr.value).trim();
      if (!cleaned) {
        el.removeAttributeNode(attr);
      } else {
        el.setAttribute('style', cleaned);
      }
      continue;
    }
    if (URL_CHECK_SVG_ATTRS.has(low) && hasUnsafeSvgUrlRef(attr.value)) {
      el.removeAttributeNode(attr);
      continue;
    }
    if (isRoot && low === 'xmlns:xlink') {
      continue;
    }
  }
}

export function sanitizeAndScopeSvg(raw: string, scopePrefix: string): SanitizedSvgResult {
  const cleaned = stripLeadingSvgProlog(raw);
  if (!cleaned) {
    return { svg: '', title: '', error: 'Enter SVG markup to preview' };
  }
  if (typeof DOMParser === 'undefined' || typeof XMLSerializer === 'undefined') {
    return { svg: '', title: '', error: 'SVG parser is unavailable in this environment' };
  }

  const doc = new DOMParser().parseFromString(cleaned, 'image/svg+xml');
  const parseErr = doc.getElementsByTagName('parsererror')[0];
  const root = doc.documentElement;
  if (parseErr || !root || root.localName.toLowerCase() !== 'svg') {
    const msg = parseErr?.textContent?.trim().split('\n')[0] || 'Invalid SVG XML syntax';
    return { svg: '', title: '', error: msg };
  }

  sanitizeSvgSubtree(root, true);

  // Extract optional <title> text
  const titleEl = root.getElementsByTagName('title')[0];
  const title = titleEl?.textContent?.replace(/\s+/g, ' ').trim() || '';

  // Collect all IDs for block-level isolation
  const idSet = new Set<string>();
  const allEls: Element[] = [root, ...Array.from(root.getElementsByTagName('*'))];
  for (const el of allEls) {
    const idVal = el.getAttribute('id');
    if (idVal) idSet.add(idVal);
  }

  const safePrefix = scopePrefix.replace(/[^A-Za-z0-9_-]/g, '_') || 'svg_';
  const scopeAttr = `[data-mote-svg-scope="${safePrefix}"]`;
  root.setAttribute('data-mote-svg-scope', safePrefix);
  root.setAttribute('xmlns', SVG_NS);

  let usesXLink = false;
  for (const el of allEls) {
    const idVal = el.getAttribute('id');
    if (idVal && idSet.has(idVal)) {
      el.setAttribute('id', `${safePrefix}${idVal}`);
    }
    for (const attr of Array.from(el.attributes)) {
      const low = attr.name.toLowerCase();
      const localLow = (attr.localName || attr.name).toLowerCase();
      if (low === 'id' || low === 'data-mote-svg-scope' || low === 'xmlns' || low === 'xmlns:xlink') {
        continue;
      }
      const isHref = localLow === 'href';
      if (isHref && low === 'xlink:href') {
        usesXLink = true;
      }
      const nextVal = rewriteAttrInternalRefs(attr.value, idSet, safePrefix, isHref);
      if (nextVal !== attr.value) {
        if (attr.namespaceURI === XLINK_NS) {
          el.setAttributeNS(XLINK_NS, 'xlink:href', nextVal);
        } else {
          el.setAttribute(attr.name, nextVal);
        }
      }
    }
    if (el.localName.toLowerCase() === 'style' && el.textContent) {
      el.textContent = rewriteCssIdsAndScopeSelectors(el.textContent, scopeAttr, idSet, safePrefix);
    }
  }
  if (usesXLink && !root.getAttribute('xmlns:xlink')) {
    root.setAttribute('xmlns:xlink', XLINK_NS);
  }

  const serialized = new XMLSerializer().serializeToString(root);
  return { svg: serialized, title, error: null };
}

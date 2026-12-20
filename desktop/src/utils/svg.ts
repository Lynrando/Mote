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
  // Single-pass replacement prevents cascading double-mapping (e.g. #1f2329 -> #f1f5f9 -> #242e42).
  return svg
    .replace(
      /(fill|stroke)="(#[0-9a-f]{3,6})"/gi,
      (m, attr: string, hex: string) => {
        const low = hex.toLowerCase();
        const isFill = attr.toLowerCase() === 'fill';
        if (isFill && DARK_SVG_FILL_PAPER[low]) {
          return `${attr}="${DARK_SVG_FILL_PAPER[low]}"`;
        }
        const mapped = DARK_SVG_HEX[low];
        if (mapped) return `${attr}="${mapped}"`;
        const perceptual = isFill ? adaptFillHexForDark(low) : adaptStrokeHexForDark(low);
        return perceptual ? `${attr}="${perceptual}"` : m;
      },
    )
    .replace(/fill="rgba\(\s*255\s*,\s*255\s*,\s*255\s*,\s*[\d.]+\s*\)"/gi, 'fill="rgba(38,44,58,0.42)"')
    .replace(/fill="rgba\(\s*15\s*,\s*23\s*,\s*42\s*,\s*0\.0[68]\s*\)"/gi, 'fill="rgba(0,0,0,0.32)"');
}

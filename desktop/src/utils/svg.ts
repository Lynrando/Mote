/* -------------------------------------------------------------------------- */
/* Dark-mode SVG Thumbnail Adaptation (1:1 mygo-0.1.1 homeWhiteboardDark)     */
/* -------------------------------------------------------------------------- */

const DARK_SVG_HEX: Record<string, string> = {
  // Ink & dark text -> crisp light ink (includes Go default #1f2329!)
  '#000': '#f1f5f9',
  '#000000': '#f1f5f9',
  '#0a0a0a': '#f1f5f9',
  '#171717': '#f1f5f9',
  '#191919': '#f1f5f9',
  '#1f2329': '#f1f5f9',
  '#1f2225': '#e2e8f0',
  '#1e293b': '#e2e8f0',
  '#111827': '#f1f5f9',
  '#0f172a': '#e2e8f0',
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
  // Canvas FILL_PALETTE + STICKY_TONES + Tailwind pastel fills -> calm dark surfaces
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
        if (attr.toLowerCase() === 'fill' && DARK_SVG_FILL_PAPER[low]) {
          return `${attr}="${DARK_SVG_FILL_PAPER[low]}"`;
        }
        const mapped = DARK_SVG_HEX[low];
        return mapped ? `${attr}="${mapped}"` : m;
      },
    )
    .replace(/fill="rgba\(\s*255\s*,\s*255\s*,\s*255\s*,\s*[\d.]+\s*\)"/gi, 'fill="rgba(38,44,58,0.42)"')
    .replace(/fill="rgba\(\s*15\s*,\s*23\s*,\s*42\s*,\s*0\.0[68]\s*\)"/gi, 'fill="rgba(0,0,0,0.32)"');
}

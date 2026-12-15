import { useEffect, useState } from 'react';

let katexLoader: Promise<typeof import('katex')> | null = null;
let katexModule: (typeof import('katex')) | null = null;
const katexHtmlCache = new Map<string, { html: string; err: string | null }>();
const MAX_KATEX_CACHE = 256;

function loadKatex(): Promise<typeof import('katex')> {
  if (!katexLoader) {
    katexLoader = Promise.all([
      import('katex'),
      import('katex/dist/katex.min.css'),
    ]).then(([mod]) => {
      katexModule = mod;
      return mod;
    });
  }
  return katexLoader;
}

function renderLatexSync(latex: string, displayMode: boolean): { html: string; err: string | null } | null {
  const key = `${displayMode ? 'D' : 'I'}:${latex}`;
  const cached = katexHtmlCache.get(key);
  if (cached !== undefined) return cached;
  if (!katexModule) return null;
  const katex = katexModule.default ?? katexModule;
  let result: { html: string; err: string | null };
  try {
    const html = katex.renderToString(latex, {
      displayMode,
      throwOnError: true,
      strict: false,
    });
    result = { html, err: null };
  } catch (e) {
    result = { html: '', err: e instanceof Error ? e.message.replace(/^KaTeX parse error:\s*/i, '') : String(e) };
  }
  if (katexHtmlCache.size >= MAX_KATEX_CACHE) {
    const firstKey = katexHtmlCache.keys().next().value;
    if (firstKey !== undefined) katexHtmlCache.delete(firstKey);
  }
  katexHtmlCache.set(key, result);
  return result;
}

export function useRenderedLatex(latex: string, displayMode: boolean): { html: string; err: string | null } {
  const [state, setState] = useState<{ html: string; err: string | null }>(() => {
    if (!latex.trim()) return { html: '', err: null };
    return renderLatexSync(latex, displayMode) ?? { html: '', err: null };
  });

  useEffect(() => {
    let active = true;
    if (!latex.trim()) {
      setState({ html: '', err: null });
      return;
    }
    const sync = renderLatexSync(latex, displayMode);
    if (sync !== null) {
      setState(sync);
      return;
    }
    void loadKatex().then(() => {
      if (!active) return;
      const res = renderLatexSync(latex, displayMode);
      if (res) setState(res);
    });
    return () => {
      active = false;
    };
  }, [latex, displayMode]);

  return state;
}

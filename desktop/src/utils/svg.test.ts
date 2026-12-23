import { describe, expect, it } from 'vitest';
import { adaptSvgForDarkMode, isStandaloneSvgMarkup, sanitizeAndScopeSvg } from './svg';

describe('isStandaloneSvgMarkup', () => {
  it('detects single-line, multi-line, nested, and xml-prefixed SVG documents', () => {
    expect(isStandaloneSvgMarkup('<svg viewBox="0 0 10 10"><rect width="10" height="10"/></svg>')).toBe(true);
    expect(isStandaloneSvgMarkup('<?xml version="1.0"?>\n<svg viewBox="0 0 20 20">\n  <svg x="2" y="2"></svg>\n</svg>')).toBe(true);
    expect(isStandaloneSvgMarkup('<svg viewBox="0 0 10 10"/>')).toBe(true);
  });

  it('rejects prose containing inline SVG or unclosed SVG', () => {
    expect(isStandaloneSvgMarkup('Here is an icon <svg width="10" height="10"></svg> inline')).toBe(false);
    expect(isStandaloneSvgMarkup('<svg viewBox="0 0 10 10"><rect width="10" height="10"/>')).toBe(false);
    expect(isStandaloneSvgMarkup('plain text')).toBe(false);
  });
});

describe('sanitizeAndScopeSvg', () => {
  it('strips dangerous tags, event attrs, external URLs, and @import while scoping IDs and CSS selectors', () => {
    const raw = `<?xml version="1.0"?>
<svg viewBox="0 0 240 120" onload="alert(1)">
  <title>Architecture   Flow</title>
  <defs><marker id="arrow"><path d="M0,0 L10,5 L0,10 Z"/></marker></defs>
  <style>@import url(https://evil.test/x.css); text { fill: #111111; } #arrow { fill: #333333; }</style>
  <script>alert('xss')</script>
  <foreignObject width="100" height="40"><div>unsafe</div></foreignObject>
  <a href="javascript:alert(1)"><line x1="0" y1="20" x2="100" y2="20" marker-end="url(#arrow)" onclick="bad()"/></a>
  <use href="#arrow"/>
  <use href="https://evil.test/ext.svg#bad"/>
  <rect width="100" height="40" style="fill: #ffffff; background: url(https://evil.test/bg.png);"/>
</svg>`;

    const resA = sanitizeAndScopeSvg(raw, 'blkA_');
    const resB = sanitizeAndScopeSvg(raw, 'blkB_');

    expect(resA.error).toBeNull();
    expect(resA.title).toBe('Architecture Flow');
    expect(resA.svg).not.toMatch(/<script/i);
    expect(resA.svg).not.toMatch(/onload|onclick/i);
    expect(resA.svg).not.toMatch(/foreignObject/i);
    expect(resA.svg).not.toMatch(/javascript:/i);
    expect(resA.svg).not.toMatch(/@import/i);
    expect(resA.svg).not.toMatch(/evil\.test/i);
    expect(resA.svg).not.toMatch(/<a\b/i);

    expect(resA.svg).toContain('id="blkA_arrow"');
    expect(resA.svg).toContain('url(#blkA_arrow)');
    expect(resA.svg).toContain('href="#blkA_arrow"');
    expect(resA.svg).toContain('[data-mote-svg-scope="blkA_"] text');
    expect(resA.svg).toContain('[data-mote-svg-scope="blkA_"] #blkA_arrow');

    expect(resB.svg).toContain('id="blkB_arrow"');
    expect(resB.svg).not.toContain('blkA_arrow');
  });

  it('returns an error on malformed XML', () => {
    const res = sanitizeAndScopeSvg('<svg><rect></svg>', 'bad_');
    expect(res.svg).toBe('');
    expect(res.error).toBeTruthy();
  });
});

describe('adaptSvgForDarkMode', () => {
  it('adapts both SVG presentation attributes and inline CSS fill/stroke hex colors', () => {
    const svg = '<svg><rect fill="#ffffff" stroke="#111111"/><text style="fill: #333333; stroke: #000000;">Hi</text></svg>';
    const dark = adaptSvgForDarkMode(svg, true);
    expect(dark).toContain('fill="#1e273b"');
    expect(dark).toContain('stroke="#f1f5f9"');
    expect(dark).toContain('fill: #e2e8f0');
    expect(dark).toContain('stroke: #f1f5f9');
  });
});

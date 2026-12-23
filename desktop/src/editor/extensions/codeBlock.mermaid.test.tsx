import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  MermaidLightbox,
  computeMermaidFitZoom,
  parseMermaidSvgMetrics,
  prepareMermaidLightboxSvg,
} from './codeBlock';

const WIDE_FLOWCHART_SVG =
  '<svg id="mm_test" width="100%" xmlns="http://www.w3.org/2000/svg" style="max-width: 1126.5px;" viewBox="0 0 1126.5 182" role="graphics-document document"><g><foreignObject width="120" height="40"><div style="max-width: 200px;">Node A</div></foreignObject></g></svg>';

afterEach(() => {
  cleanup();
  document.body.style.overflow = '';
  vi.restoreAllMocks();
});

describe('parseMermaidSvgMetrics', () => {
  it('parses standard viewBox dimensions', () => {
    expect(parseMermaidSvgMetrics(WIDE_FLOWCHART_SVG)).toEqual({ width: 1126.5, height: 182 });
  });

  it('parses negative minX/minY and comma-separated viewBox dimensions', () => {
    const svg = '<svg viewBox="-12.5, -8, 640.25, 320.5" width="100%"></svg>';
    expect(parseMermaidSvgMetrics(svg)).toEqual({ width: 640.25, height: 320.5 });
  });

  it('falls back to explicit numeric width/height when viewBox is absent', () => {
    const svg = '<svg width="520px" height="240" xmlns="http://www.w3.org/2000/svg"></svg>';
    expect(parseMermaidSvgMetrics(svg)).toEqual({ width: 520, height: 240 });
  });

  it('falls back to style max-width when width is percentage and viewBox is absent', () => {
    const svg = '<svg width="100%" style="max-width: 1126.5px;" xmlns="http://www.w3.org/2000/svg"></svg>';
    expect(parseMermaidSvgMetrics(svg)).toEqual({ width: 1126.5, height: 563 });
  });

  it('returns default fallback dimensions for invalid input', () => {
    expect(parseMermaidSvgMetrics('<div>not an svg</div>')).toEqual({ width: 800, height: 450 });
  });
});

describe('prepareMermaidLightboxSvg', () => {
  it('removes max-width on the root svg style, enforces 100% sizing, and preserves inner nodes', () => {
    const out = prepareMermaidLightboxSvg(WIDE_FLOWCHART_SVG, { width: 1126.5, height: 182 });
    const rootMatch = out.match(/<svg\b[^>]*>/i);
    expect(rootMatch).not.toBeNull();
    const rootTag = rootMatch![0];
    expect(rootTag).not.toMatch(/max-width/i);
    expect(rootTag).not.toMatch(/style=""/i);
    expect(rootTag).toContain('width="100%"');
    expect(rootTag).toContain('height="100%"');
    expect(rootTag).toContain('viewBox="0 0 1126.5 182"');
    expect(out).toContain('<foreignObject width="120" height="40"><div style="max-width: 200px;">Node A</div></foreignObject>');
  });

  it('injects viewBox when missing and keeps other style declarations', () => {
    const svg = '<svg width="480" height="240" style="background: transparent; max-width: 480px; color: red;"></svg>';
    const out = prepareMermaidLightboxSvg(svg, { width: 480, height: 240 });
    expect(out).toContain('viewBox="0 0 480 240"');
    expect(out).toContain('width="100%"');
    expect(out).toContain('height="100%"');
    expect(out).toContain('background: transparent');
    expect(out).toContain('color: red');
    expect(out).not.toMatch(/max-width/i);
  });
});

describe('computeMermaidFitZoom', () => {
  it('magnifies a wide flowchart cleanly to fit a desktop stage', () => {
    const zoom = computeMermaidFitZoom({ width: 1126.5, height: 182 }, 1360, 760);
    expect(zoom).toBeGreaterThan(1.1);
    expect(zoom).toBeCloseTo((1360 - 48) / 1126.5, 4);
  });

  it('scales down a very large diagram to fit', () => {
    const zoom = computeMermaidFitZoom({ width: 3200, height: 900 }, 1360, 760);
    expect(zoom).toBeLessThan(0.5);
    expect(zoom).toBeCloseTo((1360 - 48) / 3200, 4);
  });

  it('caps fit zoom for tiny diagrams at 2.5x', () => {
    const zoom = computeMermaidFitZoom({ width: 180, height: 90 }, 1360, 760);
    expect(zoom).toBe(2.5);
  });
});

describe('MermaidLightbox', () => {
  it('portals into document.body, locks body scroll, magnifies wide diagrams, handles zoom/fit/esc, and blocks wheel scroll bleed', () => {
    document.body.style.overflow = 'auto';
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.className && typeof this.className === 'string' && this.className.includes('cursor-grab')) {
        return {
          x: 0,
          y: 0,
          top: 0,
          left: 0,
          right: 1360,
          bottom: 760,
          width: 1360,
          height: 760,
          toJSON: () => ({}),
        } as DOMRect;
      }
      return {
        x: 0,
        y: 0,
        top: 0,
        left: 0,
        right: 0,
        bottom: 0,
        width: 0,
        height: 0,
        toJSON: () => ({}),
      } as DOMRect;
    });

    const onClose = vi.fn();
    const onDownloadSvg = vi.fn();
    const { container, unmount } = render(
      <MermaidLightbox
        svgHtml={WIDE_FLOWCHART_SVG}
        title="Flowchart"
        renderedTheme="light"
        onClose={onClose}
        onDownloadSvg={onDownloadSvg}
      />,
    );

    const dialog = screen.getByRole('dialog', { name: 'Flowchart' });
    expect(container.contains(dialog)).toBe(false);
    expect(document.body.contains(dialog)).toBe(true);
    expect(document.body.style.overflow).toBe('hidden');

    const content = dialog.querySelector('[data-mote-mermaid-stage-content="true"]') as HTMLElement;
    expect(content).not.toBeNull();
    const initialWidth = Number.parseFloat(content.style.width);
    expect(initialWidth).toBeGreaterThan(900);

    const rootSvg = content.querySelector('svg') as SVGElement;
    expect(rootSvg).not.toBeNull();
    expect(rootSvg.getAttribute('style') ?? '').not.toMatch(/max-width/i);

    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    const zoomedInWidth = Number.parseFloat(content.style.width);
    expect(zoomedInWidth).toBeGreaterThan(initialWidth);

    fireEvent.click(screen.getByRole('button', { name: 'Zoom out' }));
    const zoomedOutWidth = Number.parseFloat(content.style.width);
    expect(zoomedOutWidth).toBeLessThan(zoomedInWidth);

    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(Number.parseFloat(content.style.width)).toBeGreaterThan(initialWidth);
    fireEvent.click(screen.getByRole('button', { name: 'Fit diagram to view' }));
    expect(Number.parseFloat(content.style.width)).toBe(initialWidth);

    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(Number.parseFloat(content.style.width)).toBeGreaterThan(initialWidth);
    fireEvent.keyDown(window, { key: '0' });
    expect(Number.parseFloat(content.style.width)).toBe(initialWidth);

    const scrimWheel = new WheelEvent('wheel', { deltaY: 120, bubbles: true, cancelable: true });
    act(() => {
      dialog.dispatchEvent(scrimWheel);
    });
    expect(scrimWheel.defaultPrevented).toBe(true);

    const stage = content.parentElement as HTMLElement;
    const stageWheel = new WheelEvent('wheel', { deltaY: 120, bubbles: true, cancelable: true });
    act(() => {
      stage.dispatchEvent(stageWheel);
    });
    expect(stageWheel.defaultPrevented).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: 'Download SVG' }));
    expect(onDownloadSvg).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);

    unmount();
    expect(document.body.style.overflow).toBe('auto');
  });
});

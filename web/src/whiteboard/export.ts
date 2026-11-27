import { downloadBlobFile } from '../components/ui/utils';
import {
  getArrowheadPoints,
  getConnectorPath,
  getPenSvgPath,
  getSceneBounds,
} from './geometry';
import {
  getStickyStyle,
  resolveFillColor,
  resolveNoteCardAccent,
  resolveStrokeColor,
  type ConnectorElement,
  type WhiteboardElement,
  type WhiteboardNoteItem,
  type WhiteboardScene,
  type WhiteboardTheme,
} from './types';

export interface SceneSvgExportOptions {
  theme?: WhiteboardTheme;
  padding?: number;
  background?: boolean;
  notesById?: Map<string, WhiteboardNoteItem>;
  /** Compact thumbnail mode (omits heavy extras, caps size well under backend 256 KiB limit). */
  thumbnail?: boolean;
}

const FONT_STACK =
  '-apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Noto Sans SC", Inter, system-ui, sans-serif';

export function escapeXml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function estimateCharUnits(ch: string): number {
  const code = ch.charCodeAt(0);
  // CJK & fullwidth characters are ~1.0em; Latin/digits ~0.58em
  return code > 0x2e80 ? 1.0 : 0.58;
}

function wrapTextLines(text: string, maxWidthPx: number, fontSize: number, maxLines = 12): string[] {
  const cleaned = (text || '').replace(/\r\n/g, '\n');
  if (!cleaned) return [];
  const maxUnits = Math.max(2, maxWidthPx / Math.max(8, fontSize));
  const out: string[] = [];

  for (const rawLine of cleaned.split('\n')) {
    if (!rawLine) {
      out.push('');
      if (out.length >= maxLines) break;
      continue;
    }
    let current = '';
    let units = 0;
    for (const ch of Array.from(rawLine)) {
      const w = estimateCharUnits(ch);
      if (current && units + w > maxUnits) {
        out.push(current);
        if (out.length >= maxLines) break;
        current = ch;
        units = w;
      } else {
        current += ch;
        units += w;
      }
    }
    if (out.length >= maxLines) break;
    if (current) out.push(current);
    if (out.length >= maxLines) break;
  }

  return out.slice(0, maxLines);
}

function renderMultilineSvgText(
  lines: string[],
  x: number,
  y: number,
  opts: {
    fontSize: number;
    fill: string;
    anchor?: 'start' | 'middle' | 'end';
    weight?: number;
    lineHeight?: number;
    verticalCenter?: boolean;
  },
): string {
  if (lines.length === 0) return '';
  const lh = opts.lineHeight ?? Math.round(opts.fontSize * 1.42);
  const startY = opts.verticalCenter
    ? y - ((lines.length - 1) * lh) / 2 + opts.fontSize * 0.35
    : y + opts.fontSize * 0.88;
  const anchor = opts.anchor ?? 'start';
  const weight = opts.weight ?? 400;

  const tspans = lines
    .map(
      (line, idx) =>
        `<tspan x="${x.toFixed(1)}" y="${(startY + idx * lh).toFixed(1)}">${escapeXml(line || ' ')}</tspan>`,
    )
    .join('');

  return `<text font-family='${FONT_STACK}' font-size="${opts.fontSize}" font-weight="${weight}" fill="${opts.fill}" text-anchor="${anchor}">${tspans}</text>`;
}

function renderElementSvg(
  el: WhiteboardElement,
  theme: WhiteboardTheme,
  byId: Map<string, WhiteboardElement>,
  notesById?: Map<string, WhiteboardNoteItem>,
): string {
  const stroke = resolveStrokeColor(el.strokeColor, theme);
  const fill = resolveFillColor(el.fillColor, theme);
  const dashAttr =
    el.strokeStyle === 'dashed'
      ? ` stroke-dasharray="${(el.strokeWidth * 3.5).toFixed(1)} ${(el.strokeWidth * 2.5).toFixed(1)}"`
      : '';
  const opacityAttr = el.opacity < 0.999 ? ` opacity="${el.opacity.toFixed(2)}"` : '';
  const textColor = theme === 'dark' ? '#ececed' : '#1f2329';
  const mutedText = theme === 'dark' ? '#9b9ca0' : '#737477';

  switch (el.type) {
    case 'frame': {
      const frameBg = theme === 'dark' ? 'rgba(255,255,255,0.025)' : 'rgba(0,0,0,0.018)';
      const frameBorder = theme === 'dark' ? 'rgba(255,255,255,0.16)' : 'rgba(0,0,0,0.14)';
      const labelText = (el.title || '画框').trim();
      const pillW = Math.min(el.width, Math.max(54, labelText.length * 11 + 18));
      const pillBg = theme === 'dark' ? '#242426' : '#ffffff';
      return [
        `<g${opacityAttr}>`,
        `<rect x="${el.x.toFixed(1)}" y="${el.y.toFixed(1)}" width="${el.width.toFixed(1)}" height="${el.height.toFixed(1)}" rx="14" ry="14" fill="${frameBg}" stroke="${frameBorder}" stroke-width="1.25"${dashAttr}/>`,
        `<rect x="${el.x.toFixed(1)}" y="${(el.y - 24).toFixed(1)}" width="${pillW.toFixed(1)}" height="20" rx="6" ry="6" fill="${pillBg}" stroke="${frameBorder}" stroke-width="0.75"/>`,
        `<text x="${(el.x + 8).toFixed(1)}" y="${(el.y - 10).toFixed(1)}" font-family='${FONT_STACK}' font-size="11" font-weight="500" fill="${mutedText}">${escapeXml(labelText.slice(0, 28))}</text>`,
        '</g>',
      ].join('');
    }

    case 'rect': {
      const r = el.cornerRadius ?? 12;
      const fontSize = el.fontSize ?? 14;
      const lines = el.text ? wrapTextLines(el.text, Math.max(24, el.width - 24), fontSize, 8) : [];
      return [
        `<g${opacityAttr}>`,
        `<rect x="${el.x.toFixed(1)}" y="${el.y.toFixed(1)}" width="${el.width.toFixed(1)}" height="${el.height.toFixed(1)}" rx="${r}" ry="${r}" fill="${fill === 'transparent' ? 'none' : fill}" stroke="${stroke}" stroke-width="${el.strokeWidth}"${dashAttr}/>`,
        lines.length > 0
          ? renderMultilineSvgText(lines, el.x + el.width / 2, el.y + el.height / 2, {
              fontSize,
              fill: textColor,
              anchor: 'middle',
              verticalCenter: true,
            })
          : '',
        '</g>',
      ].join('');
    }

    case 'ellipse': {
      const cx = el.x + el.width / 2;
      const cy = el.y + el.height / 2;
      const rx = el.width / 2;
      const ry = el.height / 2;
      const fontSize = el.fontSize ?? 14;
      const lines = el.text ? wrapTextLines(el.text, Math.max(24, el.width * 0.72), fontSize, 6) : [];
      return [
        `<g${opacityAttr}>`,
        `<ellipse cx="${cx.toFixed(1)}" cy="${cy.toFixed(1)}" rx="${rx.toFixed(1)}" ry="${ry.toFixed(1)}" fill="${fill === 'transparent' ? 'none' : fill}" stroke="${stroke}" stroke-width="${el.strokeWidth}"${dashAttr}/>`,
        lines.length > 0
          ? renderMultilineSvgText(lines, cx, cy, {
              fontSize,
              fill: textColor,
              anchor: 'middle',
              verticalCenter: true,
            })
          : '',
        '</g>',
      ].join('');
    }

    case 'diamond': {
      const cx = el.x + el.width / 2;
      const cy = el.y + el.height / 2;
      const pts = `${cx.toFixed(1)},${el.y.toFixed(1)} ${(el.x + el.width).toFixed(1)},${cy.toFixed(1)} ${cx.toFixed(1)},${(el.y + el.height).toFixed(1)} ${el.x.toFixed(1)},${cy.toFixed(1)}`;
      const fontSize = el.fontSize ?? 14;
      const lines = el.text ? wrapTextLines(el.text, Math.max(24, el.width * 0.58), fontSize, 5) : [];
      return [
        `<g${opacityAttr}>`,
        `<polygon points="${pts}" fill="${fill === 'transparent' ? 'none' : fill}" stroke="${stroke}" stroke-width="${el.strokeWidth}" stroke-linejoin="round"${dashAttr}/>`,
        lines.length > 0
          ? renderMultilineSvgText(lines, cx, cy, {
              fontSize,
              fill: textColor,
              anchor: 'middle',
              verticalCenter: true,
            })
          : '',
        '</g>',
      ].join('');
    }

    case 'sticky': {
      const style = getStickyStyle(el.tone, theme);
      const fontSize = el.fontSize ?? 14;
      const lines = el.text ? wrapTextLines(el.text, Math.max(24, el.width - 28), fontSize, 10) : [];
      return [
        `<g${opacityAttr}>`,
        `<rect x="${(el.x + 1).toFixed(1)}" y="${(el.y + 3).toFixed(1)}" width="${el.width.toFixed(1)}" height="${el.height.toFixed(1)}" rx="10" ry="10" fill="${theme === 'dark' ? 'rgba(0,0,0,0.34)' : 'rgba(0,0,0,0.06)'}"/>`,
        `<rect x="${el.x.toFixed(1)}" y="${el.y.toFixed(1)}" width="${el.width.toFixed(1)}" height="${el.height.toFixed(1)}" rx="10" ry="10" fill="${style.bg}" stroke="${style.border}" stroke-width="1"/>`,
        lines.length > 0
          ? renderMultilineSvgText(lines, el.x + 14, el.y + 14, {
              fontSize,
              fill: style.text,
              anchor: 'start',
            })
          : '',
        '</g>',
      ].join('');
    }

    case 'text': {
      const fontSize = el.fontSize ?? 18;
      const lines = el.text ? wrapTextLines(el.text, Math.max(40, el.width), fontSize, 16) : [];
      return [
        `<g${opacityAttr}>`,
        renderMultilineSvgText(lines, el.x + 4, el.y + 4, {
          fontSize,
          fill: stroke,
          anchor: 'start',
        }),
        '</g>',
      ].join('');
    }

    case 'pen': {
      const d = getPenSvgPath(el.points, el.strokeWidth);
      if (!d) return '';
      return `<g transform="translate(${el.x.toFixed(1)},${el.y.toFixed(1)})"${opacityAttr}><path d="${d}" fill="${stroke}"/></g>`;
    }

    case 'arrow':
    case 'line': {
      const conn = el as ConnectorElement;
      const geom = getConnectorPath(conn, byId);
      const labelBg = theme === 'dark' ? '#1c1c1e' : '#ffffff';
      const labelBorder = theme === 'dark' ? 'rgba(255,255,255,0.14)' : 'rgba(0,0,0,0.10)';
      const parts = [
        `<g${opacityAttr}>`,
        `<path d="${geom.d}" fill="none" stroke="${stroke}" stroke-width="${conn.strokeWidth}" stroke-linecap="round" stroke-linejoin="round"${dashAttr}/>`,
      ];
      if (conn.endArrowhead === 'arrow') {
        const pts = getArrowheadPoints(geom.end, geom.endAngle, Math.max(9, conn.strokeWidth * 4.2));
        parts.push(
          `<polyline points="${pts}" fill="none" stroke="${stroke}" stroke-width="${conn.strokeWidth}" stroke-linecap="round" stroke-linejoin="round"/>`,
        );
      }
      if (conn.startArrowhead === 'arrow') {
        const pts = getArrowheadPoints(
          geom.start,
          geom.startAngle,
          Math.max(9, conn.strokeWidth * 4.2),
        );
        parts.push(
          `<polyline points="${pts}" fill="none" stroke="${stroke}" stroke-width="${conn.strokeWidth}" stroke-linecap="round" stroke-linejoin="round"/>`,
        );
      }
      if (conn.label && conn.label.trim()) {
        const lbl = conn.label.trim().slice(0, 36);
        const pillW = Math.max(36, lbl.length * 10 + 16);
        parts.push(
          `<rect x="${(geom.midpoint.x - pillW / 2).toFixed(1)}" y="${(geom.midpoint.y - 11).toFixed(1)}" width="${pillW.toFixed(1)}" height="22" rx="6" ry="6" fill="${labelBg}" stroke="${labelBorder}" stroke-width="0.75"/>`,
          `<text x="${geom.midpoint.x.toFixed(1)}" y="${(geom.midpoint.y + 4).toFixed(1)}" font-family='${FONT_STACK}' font-size="12" fill="${textColor}" text-anchor="middle">${escapeXml(lbl)}</text>`,
        );
      }
      parts.push('</g>');
      return parts.join('');
    }

    case 'image': {
      const cardBg = theme === 'dark' ? '#242426' : '#f7f7f8';
      const cardBorder = theme === 'dark' ? 'rgba(255,255,255,0.14)' : 'rgba(0,0,0,0.11)';
      const iconColor = theme === 'dark' ? '#71737a' : '#a1a5ad';
      const cx = el.x + el.width / 2;
      const cy = el.y + el.height / 2;
      return [
        `<g${opacityAttr}>`,
        `<rect x="${el.x.toFixed(1)}" y="${el.y.toFixed(1)}" width="${el.width.toFixed(1)}" height="${el.height.toFixed(1)}" rx="10" ry="10" fill="${cardBg}" stroke="${cardBorder}" stroke-width="1"/>`,
        `<circle cx="${(cx - 10).toFixed(1)}" cy="${(cy - 8).toFixed(1)}" r="4.5" fill="${iconColor}"/>`,
        `<path d="M ${(cx - 22).toFixed(1)} ${(cy + 14).toFixed(1)} L ${(cx - 6).toFixed(1)} ${(cy - 2).toFixed(1)} L ${(cx + 5).toFixed(1)} ${(cy + 9).toFixed(1)} L ${(cx + 12).toFixed(1)} ${(cy + 2).toFixed(1)} L ${(cx + 22).toFixed(1)} ${(cy + 14).toFixed(1)} Z" fill="${iconColor}" opacity="0.75"/>`,
        el.alt
          ? `<text x="${cx.toFixed(1)}" y="${(el.y + el.height - 10).toFixed(1)}" font-family='${FONT_STACK}' font-size="11" fill="${mutedText}" text-anchor="middle">${escapeXml(el.alt.slice(0, 26))}</text>`
          : '',
        '</g>',
      ].join('');
    }

    case 'noteCard': {
      const liveNote = notesById?.get(el.noteId);
      const title = (liveNote?.title || el.title || '无标题').trim();
      const folderPath = (liveNote?.folderPath ?? el.folderPath ?? '').trim();
      const tags = (liveNote?.tags ?? []).slice(0, 3);
      const excerpt = (liveNote?.excerpt ?? el.excerpt ?? '').trim();
      const isExpanded = el.displayMode === 'expanded';
      const cardBg = theme === 'dark' ? '#232325' : '#ffffff';
      const headerBg = theme === 'dark' ? 'rgba(255,255,255,0.03)' : 'rgba(0,0,0,0.018)';
      const dividerCol = theme === 'dark' ? 'rgba(255,255,255,0.08)' : 'rgba(0,0,0,0.06)';
      const badgeBg = theme === 'dark' ? 'rgba(255,255,255,0.08)' : 'rgba(0,0,0,0.05)';
      const tagBg = theme === 'dark' ? 'rgba(91,143,249,0.16)' : 'rgba(51,109,244,0.09)';
      const tagText = theme === 'dark' ? '#93c5fd' : '#2563eb';
      const noteAccent = resolveNoteCardAccent(el.strokeColor, theme);
      const safeClipId = `nc-clip-${el.id.replace(/[^a-zA-Z0-9_-]/g, '')}`;

      const titleMaxLines = isExpanded ? 1 : 2;
      const titleLines = wrapTextLines(title, Math.max(48, el.width - 44), 14, titleMaxLines);
      const headerBottomY = el.y + 16 + titleLines.length * 20;

      // Render folder & tag chips horizontally within card bounds
      const metaPills: string[] = [];
      let metaCursorX = el.x + 14;
      const metaY = headerBottomY + (isExpanded ? 10 : 2);
      const maxMetaRight = el.x + el.width - 14;
      let hasMetaRow = false;

      const estimateBadgeWidth = (text: string) => {
        let units = 0;
        for (const ch of Array.from(text)) units += estimateCharUnits(ch);
        return Math.ceil(units * 10) + 14;
      };

      if (folderPath) {
        const label = folderPath.slice(0, 22);
        const w = Math.min(maxMetaRight - metaCursorX, estimateBadgeWidth(label));
        if (w >= 26) {
          hasMetaRow = true;
          metaPills.push(
            `<rect x="${metaCursorX.toFixed(1)}" y="${metaY.toFixed(1)}" width="${w.toFixed(1)}" height="17" rx="5" fill="${badgeBg}"/>`,
            `<text x="${(metaCursorX + 7).toFixed(1)}" y="${(metaY + 12).toFixed(1)}" font-family='${FONT_STACK}' font-size="10" fill="${mutedText}">${escapeXml(label)}</text>`,
          );
          metaCursorX += w + 6;
        }
      }

      for (const rawTag of tags) {
        const label = `#${rawTag.slice(0, 14)}`;
        const w = estimateBadgeWidth(label);
        if (metaCursorX + w > maxMetaRight) break;
        hasMetaRow = true;
        metaPills.push(
          `<rect x="${metaCursorX.toFixed(1)}" y="${metaY.toFixed(1)}" width="${w.toFixed(1)}" height="17" rx="8.5" fill="${tagBg}"/>`,
          `<text x="${(metaCursorX + 7).toFixed(1)}" y="${(metaY + 12).toFixed(1)}" font-family='${FONT_STACK}' font-size="10" fill="${tagText}">${escapeXml(label)}</text>`,
        );
        metaCursorX += w + 5;
      }

      const contentStartY = hasMetaRow
        ? metaY + 25
        : headerBottomY + (isExpanded ? 12 : 8);
      const bodyFontSize = isExpanded ? 12.5 : 12;
      const bodyLineHeight = isExpanded ? 18.5 : 17;
      const availHeight = el.y + el.height - contentStartY - 12;
      const maxExcerptLines = Math.max(
        0,
        Math.min(isExpanded ? 18 : 6, Math.floor(availHeight / bodyLineHeight)),
      );
      const excerptLines =
        excerpt && maxExcerptLines > 0
          ? wrapTextLines(excerpt, Math.max(40, el.width - 28), bodyFontSize, maxExcerptLines)
          : [];

      return [
        `<g${opacityAttr}>`,
        `<defs><clipPath id="${safeClipId}"><rect x="${el.x.toFixed(1)}" y="${el.y.toFixed(1)}" width="${el.width.toFixed(1)}" height="${el.height.toFixed(1)}" rx="12" ry="12"/></clipPath></defs>`,
        `<rect x="${(el.x + 1).toFixed(1)}" y="${(el.y + 3).toFixed(1)}" width="${el.width.toFixed(1)}" height="${el.height.toFixed(1)}" rx="12" ry="12" fill="${theme === 'dark' ? 'rgba(0,0,0,0.34)' : 'rgba(0,0,0,0.05)'}"/>`,
        `<rect x="${el.x.toFixed(1)}" y="${el.y.toFixed(1)}" width="${el.width.toFixed(1)}" height="${el.height.toFixed(1)}" rx="12" ry="12" fill="${cardBg}" stroke="${noteAccent.border}" stroke-width="${noteAccent.isCustom ? '1.5' : '1'}"/>`,
        `<g clip-path="url(#${safeClipId})">`,
        isExpanded
          ? `<rect x="${el.x.toFixed(1)}" y="${el.y.toFixed(1)}" width="${el.width.toFixed(1)}" height="${(headerBottomY - el.y + 4).toFixed(1)}" fill="${headerBg}"/>` +
            `<line x1="${el.x.toFixed(1)}" y1="${(headerBottomY + 4).toFixed(1)}" x2="${(el.x + el.width).toFixed(1)}" y2="${(headerBottomY + 4).toFixed(1)}" stroke="${dividerCol}" stroke-width="1"/>`
          : '',
        `<rect x="${(el.x + 14).toFixed(1)}" y="${(el.y + 14).toFixed(1)}" width="3" height="14" rx="1.5" fill="${noteAccent.accent}"/>`,
        renderMultilineSvgText(titleLines, el.x + 24, el.y + 11, {
          fontSize: 14,
          fill: textColor,
          weight: 600,
          lineHeight: 20,
        }),
        metaPills.join(''),
        excerptLines.length > 0
          ? renderMultilineSvgText(excerptLines, el.x + 14, contentStartY, {
              fontSize: bodyFontSize,
              fill: isExpanded ? textColor : mutedText,
              lineHeight: bodyLineHeight,
            })
          : maxExcerptLines > 0
            ? `<text x="${(el.x + 14).toFixed(1)}" y="${(contentStartY + 12).toFixed(1)}" font-family='${FONT_STACK}' font-size="11" fill="${mutedText}" opacity="0.65">${isExpanded ? '空白笔记' : '点击展开或双击打开笔记'}</text>`
            : '',
        '</g>',
        '</g>',
      ].join('');
    }
  }
}

/**
 * Pure standalone vector SVG export of a WhiteboardScene.
 * Strictly XSS-safe (starts with `<svg xmlns=...`, zero scripts or inline event handlers).
 */
export function sceneToSvgString(
  scene: WhiteboardScene,
  opts: SceneSvgExportOptions = {},
): string {
  const theme: WhiteboardTheme = opts.theme ?? 'light';
  const padding = opts.padding ?? 36;
  const includeBackground = opts.background ?? true;
  const bgColor = theme === 'dark' ? '#161617' : '#f7f7f8';
  const bounds = getSceneBounds(scene.elements);

  if (!bounds || scene.elements.length === 0) {
    const w = 480;
    const h = 300;
    const bgRect = includeBackground
      ? `<rect x="0" y="0" width="${w}" height="${h}" fill="${bgColor}"/>`
      : '';
    return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}">${bgRect}</svg>`;
  }

  const vx = bounds.x - padding;
  const vy = bounds.y - padding;
  const vw = Math.max(80, bounds.width + padding * 2);
  const vh = Math.max(60, bounds.height + padding * 2);

  const byId = new Map<string, WhiteboardElement>();
  for (const el of scene.elements) byId.set(el.id, el);

  // Render frames first so they sit cleanly behind nested content
  const frames = scene.elements.filter((el) => el.type === 'frame');
  const others = scene.elements.filter((el) => el.type !== 'frame');
  const ordered = [...frames, ...others];

  const rendered = ordered
    .map((el) => renderElementSvg(el, theme, byId, opts.notesById))
    .filter(Boolean)
    .join('');

  const bgRect = includeBackground
    ? `<rect x="${vx.toFixed(1)}" y="${vy.toFixed(1)}" width="${vw.toFixed(1)}" height="${vh.toFixed(1)}" fill="${bgColor}"/>`
    : '';

  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${vx.toFixed(1)} ${vy.toFixed(1)} ${vw.toFixed(1)} ${vh.toFixed(1)}" width="${Math.round(vw)}" height="${Math.round(vh)}">${bgRect}${rendered}</svg>`;
}

/**
 * Generates a compact light-surface thumbnail SVG cropped to scene content bounds.
 * Returns `''` when the scene has no elements so cards can render an inviting empty state.
 */
export function sceneToThumbnailSvg(
  scene: WhiteboardScene,
  notesById?: Map<string, WhiteboardNoteItem>,
): string {
  if (scene.elements.length === 0) return '';
  const svg = sceneToSvgString(scene, {
    theme: 'light',
    padding: 28,
    background: false,
    notesById,
    thumbnail: true,
  });
  // Respect backend 256 KiB thumbnail cap with generous headroom
  if (svg.length > 200_000) {
    // Fallback to simplified non-pen summary if huge freehand sketch
    const lightElements = scene.elements.filter((e) => e.type !== 'pen').slice(0, 120);
    if (lightElements.length > 0) {
      return sceneToSvgString(
        { ...scene, elements: lightElements },
        { theme: 'light', padding: 28, background: false, notesById, thumbnail: true },
      ).slice(0, 200_000);
    }
    return '';
  }
  return svg;
}

/**
 * Encodes an SVG string as an isolated `data:image/svg+xml` URL safe for `<img>` rendering.
 */
export function svgToDataUrl(svg: string): string {
  if (!svg || !svg.trim().startsWith('<svg')) return '';
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}

export function exportSceneAsSvgFile(
  scene: WhiteboardScene,
  title: string,
  opts: SceneSvgExportOptions = {},
): void {
  const svg = sceneToSvgString(scene, opts);
  const safeName = `${(title.trim() || '未命名白板').replace(/[\\/:*?"<>|]/g, '_')}.svg`;
  downloadBlobFile(safeName, svg, 'image/svg+xml;charset=utf-8');
}

/**
 * Renders the whiteboard scene to a crisp 2× Retina PNG via an offscreen canvas.
 */
export async function exportSceneAsPngFile(
  scene: WhiteboardScene,
  title: string,
  opts: SceneSvgExportOptions = {},
): Promise<boolean> {
  if (typeof document === 'undefined' || typeof Image === 'undefined') return false;
  const svg = sceneToSvgString(scene, { ...opts, background: true });
  const viewBoxMatch = svg.match(/width="(\d+)"\s+height="(\d+)"/);
  const baseW = viewBoxMatch ? Number(viewBoxMatch[1]) : 960;
  const baseH = viewBoxMatch ? Number(viewBoxMatch[2]) : 600;
  const scale = 2;
  const maxDim = 4096;
  const effectiveScale = Math.min(scale, maxDim / Math.max(baseW, 1), maxDim / Math.max(baseH, 1));
  const canvasW = Math.max(1, Math.round(baseW * effectiveScale));
  const canvasH = Math.max(1, Math.round(baseH * effectiveScale));

  const url = svgToDataUrl(svg);
  if (!url) return false;

  return new Promise<boolean>((resolve) => {
    const img = new Image();
    img.onload = () => {
      try {
        const canvas = document.createElement('canvas');
        canvas.width = canvasW;
        canvas.height = canvasH;
        const ctx = canvas.getContext('2d');
        if (!ctx) {
          resolve(false);
          return;
        }
        ctx.drawImage(img, 0, 0, canvasW, canvasH);
        canvas.toBlob((blob) => {
          if (!blob) {
            resolve(false);
            return;
          }
          const safeName = `${(title.trim() || '未命名白板').replace(/[\\/:*?"<>|]/g, '_')}.png`;
          downloadBlobFile(safeName, blob, 'image/png');
          resolve(true);
        }, 'image/png');
      } catch {
        resolve(false);
      }
    };
    img.onerror = () => resolve(false);
    img.src = url;
  });
}

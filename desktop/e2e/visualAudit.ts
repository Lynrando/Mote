import type { Page } from '@playwright/test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

export interface VisualAuditFrame {
  index: number;
  slug: string;
  file?: string;
  closeupFile?: string;
  altThemeFile?: string;
  altThemeCloseupFile?: string;
  violations: string[];
}

export interface VisualAuditReport {
  generatedAt: string;
  outDir: string;
  totalFrames: number;
  totalViolations: number;
  violations: string[];
  frames: VisualAuditFrame[];
}

export interface VisualAuditOptions {
  settleMs?: number;
  clipSelector?: string;
}

export interface VisualAuditor {
  enabled: boolean;
  outDir: string;
  auditFrame: (targetPage: Page, slug: string, opts?: VisualAuditOptions) => Promise<void>;
  flushReport: () => void;
  getViolations: () => string[];
}

/**
 * Lightweight visual & geometric UX auditor for Electron Playwright E2E.
 *
 * - Always runs fast DOM geometry checks (< 3ms/frame): modal/popover clipping,
 *   single-line input vertical centering, native focus outline / textarea resize
 *   leakage, topbar capsule overlap, and horizontal viewport overflow.
 * - When `MOTE_VISUAL_AUDIT=1` or `MOTE_VISUAL_AUDIT_DIR` is set, also captures
 *   full-window PNG keyframes (and optional close-up element crops) plus a JSON
 *   summary report for human or multimodal visual inspection.
 */
export function createVisualAuditor(): VisualAuditor {
  const enabled =
    process.env.MOTE_VISUAL_AUDIT === '1' ||
    Boolean(process.env.MOTE_VISUAL_AUDIT_DIR && process.env.MOTE_VISUAL_AUDIT_DIR.trim());
  const bothThemes = process.env.MOTE_VISUAL_AUDIT_BOTH_THEMES === '1';
  const outDir = process.env.MOTE_VISUAL_AUDIT_DIR?.trim()
    ? path.resolve(process.env.MOTE_VISUAL_AUDIT_DIR.trim())
    : path.join(os.tmpdir(), 'mote-visual-audit');

  if (enabled) {
    fs.rmSync(outDir, { recursive: true, force: true });
    fs.mkdirSync(outDir, { recursive: true });
  }

  let seq = 0;
  const frames: VisualAuditFrame[] = [];
  const allViolations: string[] = [];

  const auditFrame = async (targetPage: Page, slug: string, opts?: VisualAuditOptions): Promise<void> => {
    const settleMs = opts?.settleMs ?? (enabled ? 180 : 0);
    if (settleMs > 0) {
      await targetPage.waitForTimeout(settleMs);
    }

    const frameViolations = await targetPage.evaluate((frameSlug: string): string[] => {
      const issues: string[] = [];

      const describeEl = (el: Element): string => {
        const tag = el.tagName.toLowerCase();
        const aria = el.getAttribute('aria-label');
        const placeholder = el.getAttribute('placeholder');
        const testId = el.getAttribute('data-testid');
        const txt = (el.textContent || '').replace(/\s+/g, ' ').trim().slice(0, 32);
        return aria || placeholder || testId || txt || tag;
      };

      const isVisible = (el: Element): boolean => {
        if (el.closest('[inert]')) return false;
        const rect = el.getBoundingClientRect();
        if (rect.width <= 0.5 || rect.height <= 0.5) return false;
        let cur: Element | null = el;
        while (cur && cur !== document.documentElement) {
          const cls = typeof cur.className === 'string' ? cur.className : '';
          if (/\bmote-(?:sheet|pop|toast|scrim)-out\b|\bmote-slide-out-right\b/.test(cls)) return false;
          const cs = getComputedStyle(cur);
          if (cs.display === 'none' || cs.visibility === 'hidden') return false;
          if (Number(cs.opacity) < 0.4) return false;
          cur = cur.parentElement;
        }
        return true;
      };

      const hasIntermediateScroll = (child: Element, stopAt: Element): boolean => {
        let cur = child.parentElement;
        while (cur && cur !== stopAt) {
          const cs = getComputedStyle(cur);
          if (
            cs.overflowY === 'auto' ||
            cs.overflowY === 'scroll' ||
            cs.overflowX === 'auto' ||
            cs.overflowX === 'scroll'
          ) {
            return true;
          }
          cur = cur.parentElement;
        }
        return false;
      };

      const vw = window.innerWidth;
      const vh = window.innerHeight;

      // 1. Modal & Popover viewport bounds + non-scrollable control clipping
      const surfaces = Array.from(document.querySelectorAll('.mote-glass-sheet, .mote-glass-popover'));
      for (const box of surfaces) {
        if (!isVisible(box)) continue;
        // Skip nested popovers inside sheets from double-reporting the outer box
        const boxRect = box.getBoundingClientRect();
        if (boxRect.left < -2 || boxRect.top < -2 || boxRect.right > vw + 2 || boxRect.bottom > vh + 2) {
          issues.push(
            `[clipping] ${frameSlug}: overlay "${describeEl(box)}" exceeds viewport (${Math.round(boxRect.left)},${Math.round(boxRect.top)},${Math.round(boxRect.right)},${Math.round(boxRect.bottom)} vs ${vw}x${vh})`,
          );
        }

        const boxCs = getComputedStyle(box);
        const boxAllowsVerticalScroll =
          (boxCs.overflowY === 'auto' || boxCs.overflowY === 'scroll') && box.scrollHeight > box.clientHeight + 2;

        const controls = Array.from(
          box.querySelectorAll('button, input:not([type="file"]):not([type="hidden"]), textarea, select, label'),
        );
        for (const ctrl of controls) {
          if (!isVisible(ctrl)) continue;
          if (hasIntermediateScroll(ctrl, box)) continue;
          const cr = ctrl.getBoundingClientRect();
          const clippedVertically = !boxAllowsVerticalScroll && (cr.top < boxRect.top - 2 || cr.bottom > boxRect.bottom + 2);
          const clippedHorizontally = cr.left < boxRect.left - 2 || cr.right > boxRect.right + 2;
          if (clippedVertically || clippedHorizontally) {
            issues.push(
              `[clipping] ${frameSlug}: control "${describeEl(ctrl)}" clipped by overlay (ctrl bottom=${cr.bottom.toFixed(1)}, box bottom=${boxRect.bottom.toFixed(1)}, ctrl right=${cr.right.toFixed(1)}, box right=${boxRect.right.toFixed(1)})`,
            );
          }
        }
      }

      // 2. Single-line input vertical centering, textarea resize handle & native focus outline
      const fields = Array.from(document.querySelectorAll('input, textarea, select'));
      for (const el of fields) {
        if (!isVisible(el)) continue;
        const cs = getComputedStyle(el);

        if (el === document.activeElement && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA')) {
          const outW = parseFloat(cs.outlineWidth || '0');
          if (cs.outlineStyle !== 'none' && outW > 0) {
            issues.push(
              `[focus-outline] ${frameSlug}: active ${el.tagName.toLowerCase()} "${describeEl(el)}" leaked native outline (${cs.outlineStyle} ${cs.outlineWidth})`,
            );
          }
        }

        if (
          el.tagName === 'TEXTAREA' &&
          el.closest('.mote-field, .mote-focus-card, .mote-glass-sheet, .mote-glass-popover') &&
          cs.resize !== 'none'
        ) {
          issues.push(
            `[textarea-resize] ${frameSlug}: textarea "${describeEl(el)}" has resize=${cs.resize} instead of none`,
          );
        }

        if (el.tagName === 'INPUT') {
          const inp = el as HTMLInputElement;
          if (!['checkbox', 'radio', 'file', 'range', 'color', 'hidden'].includes(inp.type)) {
            const p1 = el.parentElement;
            const p2 = p1?.parentElement ?? null;
            const wrap = [p1, p2].find(
              (p) => p && (p.classList.contains('mote-field') || p.classList.contains('mote-field-pill')),
            );
            if (wrap && wrap !== el) {
              const wr = wrap.getBoundingClientRect();
              const er = el.getBoundingClientRect();
              if (
                wr.height <= 44 &&
                wrap.querySelectorAll('input, textarea, select').length === 1 &&
                !wrap.querySelector('label')
              ) {
                const dy = Math.abs(er.top + er.height / 2 - (wr.top + wr.height / 2));
                if (dy > 2.5) {
                  issues.push(
                    `[input-centering] ${frameSlug}: input "${describeEl(el)}" vertically off-center by ${dy.toFixed(1)}px inside ${Math.round(wr.height)}px wrapper`,
                  );
                }
              }
            }
          }
        }
      }

      // 3. Topbar floating capsule overlap
      const header = document.querySelector('header');
      if (header && isVisible(header)) {
        const rawCapsules = Array.from(header.querySelectorAll('.mote-glass-pill, [role="group"]')).filter((el) => {
          if (!isVisible(el)) return false;
          if (getComputedStyle(el).pointerEvents === 'none') return false;
          return true;
        });
        const topCapsules = rawCapsules.filter(
          (el) => !rawCapsules.some((other) => other !== el && other.contains(el)),
        );
        for (let i = 0; i < topCapsules.length; i++) {
          const a = topCapsules[i];
          const ar = a.getBoundingClientRect();
          for (let j = i + 1; j < topCapsules.length; j++) {
            const b = topCapsules[j];
            const br = b.getBoundingClientRect();
            const sameRow = Math.abs(ar.top + ar.height / 2 - (br.top + br.height / 2)) < 20;
            if (!sameRow) continue;
            const overlapX = Math.min(ar.right, br.right) - Math.max(ar.left, br.left);
            if (overlapX > 2) {
              issues.push(
                `[topbar-overlap] ${frameSlug}: "${describeEl(a)}" overlaps "${describeEl(b)}" by ${overlapX.toFixed(1)}px`,
              );
            }
          }
        }
      }

      // 4. Viewport horizontal overflow
      if (document.documentElement.scrollWidth > vw + 2) {
        issues.push(
          `[viewport-overflow] ${frameSlug}: scrollWidth=${document.documentElement.scrollWidth} > innerWidth=${vw}`,
        );
      }

      // 5. Focused field/input halo clipping inside overflow:hidden / overflow:clip ancestors
      const active = document.activeElement;
      if (active && active instanceof Element && isVisible(active)) {
        const focusHost = active.closest('.mote-field, .mote-field-pill, .mote-glass-input, .mote-code-well');
        if (focusHost && isVisible(focusHost)) {
          const hcs = getComputedStyle(focusHost);
          if (hcs.boxShadow && hcs.boxShadow !== 'none') {
            const hr = focusHost.getBoundingClientRect();
            let cur = focusHost.parentElement;
            while (cur && cur !== document.body && cur !== document.documentElement) {
              const pcs = getComputedStyle(cur);
              const pr = cur.getBoundingClientRect();
              const isFullScreenShell = pr.width >= vw - 4 && pr.height >= vh - 4;
              if (!isFullScreenShell) {
                const clipX =
                  pcs.overflowX === 'hidden' ||
                  pcs.overflowX === 'clip' ||
                  pcs.overflowX === 'auto' ||
                  pcs.overflowX === 'scroll';
                const clipY =
                  pcs.overflowY === 'hidden' ||
                  pcs.overflowY === 'clip' ||
                  (pcs.overflowY === 'auto' && cur.scrollHeight <= cur.clientHeight + 2) ||
                  (pcs.overflowY === 'scroll' && cur.scrollHeight <= cur.clientHeight + 2);
                const minHaloPx = 3;
                if (clipX && (hr.left - pr.left < minHaloPx || pr.right - hr.right < minHaloPx)) {
                  issues.push(
                    `[shadow-clip] ${frameSlug}: focused "${describeEl(active)}" horizontal focus halo clipped by <${cur.tagName.toLowerCase()}> (leftGap=${(hr.left - pr.left).toFixed(1)}px, rightGap=${(pr.right - hr.right).toFixed(1)}px)`,
                  );
                  break;
                }
                if (clipY && (hr.top - pr.top < minHaloPx || pr.bottom - hr.bottom < minHaloPx)) {
                  issues.push(
                    `[shadow-clip] ${frameSlug}: focused "${describeEl(active)}" vertical focus halo clipped by <${cur.tagName.toLowerCase()}> (topGap=${(hr.top - pr.top).toFixed(1)}px, bottomGap=${(pr.bottom - hr.bottom).toFixed(1)}px)`,
                  );
                  break;
                }
              }
              cur = cur.parentElement;
            }
          }
        }
      }

      // 6. Apple HIG concentric corner geometry: never nest a larger radius inside a smaller one
      const outerSelector =
        '.mote-glass-sheet, .mote-glass-popover, .mote-glass-drawer, .mote-glass-sidebar, .mote-card';
      const outerContainers = Array.from(document.querySelectorAll(outerSelector));
      for (const parent of outerContainers) {
        if (!isVisible(parent)) continue;
        const pRect = parent.getBoundingClientRect();
        const pRad = parseFloat(getComputedStyle(parent).borderTopLeftRadius || '0');
        const pIsPill = pRad >= Math.min(pRect.width, pRect.height) / 2 - 1;
        if (pRad < 8 || pIsPill) continue;

        const children = Array.from(
          parent.querySelectorAll('.mote-glass-well, .mote-glass-menu-item, .mote-code-well, [data-mote-card-preview]'),
        );
        for (const child of children) {
          if (!isVisible(child)) continue;
          if (child.parentElement?.closest(outerSelector) !== parent) continue;
          const cRect = child.getBoundingClientRect();
          const cRad = parseFloat(getComputedStyle(child).borderTopLeftRadius || '0');
          const cIsPill = cRad >= Math.min(cRect.width, cRect.height) / 2 - 2;
          if (cRad < 4 || cIsPill) continue;

          const corners = [
            { dx: cRect.left - pRect.left, dy: cRect.top - pRect.top },
            { dx: pRect.right - cRect.right, dy: cRect.top - pRect.top },
            { dx: cRect.left - pRect.left, dy: pRect.bottom - cRect.bottom },
            { dx: pRect.right - cRect.right, dy: pRect.bottom - cRect.bottom },
          ];
          const nearCorner = corners.find((c) => c.dx >= 0 && c.dy >= 0 && c.dx <= 18 && c.dy <= 18);
          if (!nearCorner) continue;

          if (cRad > pRad + 0.5) {
            issues.push(
              `[concentric-radius] ${frameSlug}: child "${describeEl(child)}" radius ${cRad}px exceeds parent radius ${pRad}px`,
            );
            break;
          }
          const minGap = Math.min(nearCorner.dx, nearCorner.dy);
          const maxConcentric = Math.max(8, pRad - minGap + 4);
          if (minGap >= 4 && cRad > maxConcentric + 0.5) {
            issues.push(
              `[concentric-radius] ${frameSlug}: child "${describeEl(child)}" radius ${cRad}px breaks concentricity inside ${pRad}px parent (gap=${minGap.toFixed(1)}px, max=${maxConcentric.toFixed(1)}px)`,
            );
            break;
          }
        }
      }

      // 7. Nested glass legibility: any visible .mote-glass-popover inside a backdrop-filter ancestor
      //    must fall back to an opaque solid background (Chromium disables nested backdrop-filter).
      const parseBgAlpha = (color: string): number => {
        const s = color.trim();
        if (!s || s === 'transparent') return 0;
        const slashMatch = s.match(/\/\s*([\d.]+)(%?)\s*\)$/);
        if (slashMatch) {
          const val = Number(slashMatch[1]);
          return slashMatch[2] === '%' ? val / 100 : val;
        }
        const rgbaMatch = s.match(/^rgba?\(\s*[\d.]+\s*,\s*[\d.]+\s*,\s*[\d.]+\s*(?:,\s*([\d.]+)\s*)?\)$/i);
        if (rgbaMatch) {
          return rgbaMatch[1] !== undefined ? Number(rgbaMatch[1]) : 1;
        }
        return 1;
      };

      const popovers = Array.from(document.querySelectorAll('.mote-glass-popover'));
      for (const pop of popovers) {
        if (!isVisible(pop)) continue;
        let hasBackdropAncestor = false;
        let anc = pop.parentElement;
        while (anc && anc !== document.documentElement) {
          const acs = getComputedStyle(anc);
          const bf =
            acs.backdropFilter ||
            (acs as CSSStyleDeclaration & { webkitBackdropFilter?: string }).webkitBackdropFilter ||
            '';
          if (bf && bf !== 'none') {
            hasBackdropAncestor = true;
            break;
          }
          anc = anc.parentElement;
        }
        if (hasBackdropAncestor) {
          const pcs = getComputedStyle(pop);
          const alpha = parseBgAlpha(pcs.backgroundColor);
          if (pcs.backgroundImage !== 'none' || alpha < 0.95) {
            issues.push(
              `[nested-glass] ${frameSlug}: popover "${describeEl(pop)}" is translucent inside a backdrop-filter ancestor (bgImage=${pcs.backgroundImage}, bgColor=${pcs.backgroundColor})`,
            );
          }
        }
      }

      // 8. Full-viewport modal scrim integrity: fixed .mote-scrim overlays must never be trapped
      //    inside a smaller backdrop-filter/transform ancestor (e.g., sidebar or animated view container).
      const scrims = Array.from(document.querySelectorAll('.mote-scrim'));
      for (const scrim of scrims) {
        if (!isVisible(scrim)) continue;
        const scs = getComputedStyle(scrim);
        if (scs.position !== 'fixed') continue;
        const sr = scrim.getBoundingClientRect();
        if (sr.width < vw - 4 || sr.height < vh - 4 || sr.left > 2 || sr.top > 2) {
          issues.push(
            `[trapped-modal] ${frameSlug}: fixed scrim "${describeEl(scrim)}" trapped at (${Math.round(sr.left)},${Math.round(sr.top)},${Math.round(sr.width)}x${Math.round(sr.height)}) instead of viewport ${vw}x${vh}`,
          );
        }
      }

      return issues;
    }, slug);

    if (frameViolations.length > 0) {
      allViolations.push(...frameViolations);
    }

    seq += 1;
    let file: string | undefined;
    let closeupFile: string | undefined;
    let altThemeFile: string | undefined;
    let altThemeCloseupFile: string | undefined;

    if (enabled) {
      const prefix = String(seq).padStart(2, '0');
      const fullName = `${prefix}-${slug}.png`;
      const fullPath = path.join(outDir, fullName);
      await targetPage.screenshot({ path: fullPath });
      file = fullName;

      if (opts?.clipSelector) {
        try {
          const loc = targetPage.locator(opts.clipSelector).first();
          if (await loc.isVisible()) {
            const cropName = `${prefix}-${slug}-closeup.png`;
            await loc.screenshot({ path: path.join(outDir, cropName) });
            closeupFile = cropName;
          }
        } catch {
          // Best-effort close-up capture; full-window screenshot is already saved.
        }
      }

      if (bothThemes && !slug.endsWith('-light') && !slug.endsWith('-dark')) {
        const wasDark = await targetPage.evaluate(() => {
          const isDark = document.documentElement.classList.contains('dark');
          document.documentElement.classList.toggle('dark', !isDark);
          return isDark;
        });
        try {
          const altLabel = wasDark ? 'light' : 'dark';
          await targetPage.evaluate(
            (expectedTheme: string) =>
              new Promise<void>((resolve) => {
                const start = performance.now();
                const check = () => {
                  const pendingMermaid = Array.from(document.querySelectorAll('[data-mote-mermaid-theme]')).some(
                    (el) => el.getAttribute('data-mote-mermaid-theme') !== expectedTheme,
                  );
                  if (!pendingMermaid || performance.now() - start > 900) {
                    requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
                    return;
                  }
                  setTimeout(check, 25);
                };
                requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(check, 60)));
              }),
            altLabel,
          );
          const altName = `${prefix}-${slug}-${altLabel}.png`;
          await targetPage.screenshot({ path: path.join(outDir, altName) });
          altThemeFile = altName;

          if (opts?.clipSelector) {
            try {
              const loc = targetPage.locator(opts.clipSelector).first();
              if (await loc.isVisible()) {
                const altCropName = `${prefix}-${slug}-${altLabel}-closeup.png`;
                await loc.screenshot({ path: path.join(outDir, altCropName) });
                altThemeCloseupFile = altCropName;
              }
            } catch {
              // Best-effort close-up capture
            }
          }
        } finally {
          await targetPage.evaluate((origDark) => {
            document.documentElement.classList.toggle('dark', origDark);
          }, wasDark);
          await targetPage.evaluate(
            () => new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r()))),
          );
        }
      }
    }

    frames.push({
      index: seq,
      slug,
      file,
      closeupFile,
      altThemeFile,
      altThemeCloseupFile,
      violations: frameViolations,
    });
  };

  const flushReport = (): void => {
    if (!enabled) return;
    const report: VisualAuditReport = {
      generatedAt: new Date().toISOString(),
      outDir,
      totalFrames: frames.length,
      totalViolations: allViolations.length,
      violations: allViolations,
      frames,
    };
    fs.writeFileSync(path.join(outDir, 'audit-report.json'), JSON.stringify(report, null, 2), 'utf8');
  };

  return {
    enabled,
    outDir,
    auditFrame,
    flushReport,
    getViolations: () => [...allViolations],
  };
}
